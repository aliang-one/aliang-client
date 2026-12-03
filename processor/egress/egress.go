// Package egress 统一自身流量(登录/扫码/激活/刷新/用量/软件更新)的 HTTP
// 出口。出口链路形态(2026-11-12,替代旧「离线兜底」):开关开
// (customer.mesh.fallback.enable + next_hop 指向已钉扎 peer)时,平台流量
// 常驻经链上下一跳出口(下一跳也开着就继续往前链)——触发无条件,不按
// 本机能否直连平台做限制(离线信号缝已随旧门控移除);下一跳故障时
// 对外流量如实失败、错误回源,不回落 direct(开关=出口完全依赖下一跳,
// 发布说明已写明取舍)。开关关 = 纯直连,与裸 http.Client 在线行为零变化;
// 未配置的设备完全不受影响。
package egress

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	M "aliang.one/nursorgate/inbound/tun/metadata"
	"aliang.one/nursorgate/outbound/meshproto"
	mesh "aliang.one/nursorgate/outbound/proxy/mesh"
	"aliang.one/nursorgate/processor/config"
)

// directDialer direct 轨道拨号器,参数与 http.DefaultTransport 内建拨号器
// 一致(Timeout/KeepAlive 30s):兜底未配置时的在线行为与裸
// http.Client(走 DefaultTransport)逐字节对齐。
var directDialer = &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}

// peerSource mesh peer 注入缝(atomic.Value,同 processor/tcp 的
// meshTransportDialSource 先例):egress 不摸全局单例链,peer 由组装层提供。
// 提供器返回 mesh.Dialer(生产 = ExitClient,app/tunnel egressPeer 从
// customer.mesh.Peers[0] 装配;返回 nil 表示当前无可用 peer)。未注入 =
// 纯 direct。
var peerSource atomic.Value // func() mesh.Dialer

// SetPeerSource 注入 mesh peer 提供器;nil = 清除(回到未接线语义)。
// 并发安全(生产写方为隧道续期路径,读方为每次平台拨号)。
func SetPeerSource(fn func() mesh.Dialer) {
	if fn == nil {
		fn = func() mesh.Dialer { return nil }
	}
	peerSource.Store(fn)
}

func peerFromSource() mesh.Dialer {
	fn, _ := peerSource.Load().(func() mesh.Dialer)
	if fn == nil {
		return nil
	}
	return fn()
}

// PeerSourceForTest 读回注入缝的当前值:生产读方走 peerFromSource;导出
// 仅供 app/tunnel 装配断言测试把「peer 源已接线」从注释升级为测试钉子。
func PeerSourceForTest() mesh.Dialer { return peerFromSource() }

// meshDelegateActive 出口链路门(2026-11-12,替代旧兜底门),逐连接读取:
// config.MeshDelegateNextHop 判定(开关开 ∧ next_hop 指向已钉扎 peer ∧
// mesh 生效依赖满足)。触发为常驻语义——开关即无条件改道,不叠加任何
// 在线/离线信号。
func meshDelegateActive() bool {
	_, ok := config.GetGlobalConfig().MeshDelegateNextHop()
	return ok
}

// delegateLastFailure 委托末次失败记账(fail-visible):platformDialContext
// 两失败分支(下一跳不可达/peer 源未接线)落账;成功路径不清账——末次失败
// 保留到被下一次失败覆盖为止,让「开了开关却没走链」从注释级不可见升级为
// 可查询状态(vm220 死螺旋场景的回源需求)。激活态不落账:Active 是
// meshDelegateActive 配置判定现值,不代表流量真经过链。
type delegateLastFailure struct {
	At  string `json:"at"` // RFC3339
	Err string `json:"err"`
}

// delegateFailureLog 末次失败存储(atomic.Value,同 peerSource 先例;恒存
// 同一具体类型 delegateLastFailure,零值 Load 返回 nil = 无失败记录)。
var delegateFailureLog atomic.Value // delegateLastFailure

// recordDelegateFailure 记一条末次失败(时间 UTC RFC3339,错误取最终包装
// 形态——含 target 上下文,消费方可直接定位哪类目标走链失败)。
func recordDelegateFailure(err error) {
	if err == nil {
		return // 防御:失败分支必有 err,nil 不落账避免脏记录
	}
	delegateFailureLog.Store(delegateLastFailure{
		At:  time.Now().UTC().Format(time.RFC3339),
		Err: err.Error(),
	})
}

// DelegateDiagnostics 出口委托诊断读面(全局维度 v1):Active=出口链路门
// 配置判定现值;LastFailureAt/LastFailureErr=末次委托失败(无失败记录时为
// 空串,成功不清账)。
type DelegateDiagnostics struct {
	Active         bool   `json:"active"`
	LastFailureAt  string `json:"last_failure_at"`
	LastFailureErr string `json:"last_failure_err"`
}

// SnapshotDelegateDiagnostics 取出口委托当前诊断状态(与记账同进程内一致)。
// 注意:计划稿的访问器与类型同名(Go 不允许同名重载),此处以
// SnapshotDelegateDiagnostics 落地——类型名 DelegateDiagnostics 保持不变,
// 与 mesh 包 SnapshotCarrierBuckets/CarrierBucketSnapshot 同款解法。
func SnapshotDelegateDiagnostics() DelegateDiagnostics {
	d := DelegateDiagnostics{Active: meshDelegateActive()}
	if f, ok := delegateFailureLog.Load().(delegateLastFailure); ok {
		d.LastFailureAt = f.At
		d.LastFailureErr = f.Err
	}
	return d
}

// platformDialContext 出口链路判定(2026-11-12):
//
//	开关关/下一跳不合法 → 纯 direct(旧行为零变化);
//	开关开 → mesh 委托(ExitClient.DialContext,WithClass(ClassSelf),
//	  target=域名:端口——域名直转语义:不本地解析,主机名原样进 payload,
//	  末跳代解析);拨号失败如实失败,不回落 direct。
//
// 域名直转的 TLS 语义:mesh 拨出的是到目标 443 的原始 TCP 流,TLS 握手
// 在 http.Transport 层照常发生(SNI=平台域名)——B 侧按其规则处理,链路
// 成立(与注入管线同构),无需特殊处理。
func platformDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if !meshDelegateActive() {
		return directDialer.DialContext(ctx, network, addr)
	}
	peer := peerFromSource()
	if peer == nil {
		// 门开但 peer 源未接线/构造失败:开关语义=出口完全依赖下一跳,
		// 不回落 direct(静默绕链会让「开了开关却没走链」不可见),错误
		// 回源让装配断链立刻暴露(fail-loud);失败同步落账(诊断读面)。
		err := fmt.Errorf("egress: delegate active but peer source unavailable (target=%s)", addr)
		recordDelegateFailure(err)
		return nil, err
	}
	host, portStr := hostPortWithDefault(addr)
	port, _ := strconv.Atoi(portStr) // 拆分失败/非数字时留 0,由 mesh 侧 443 兜底
	conn, err := peer.DialContext(
		mesh.WithClass(ctx, meshproto.ClassSelf),
		&M.Metadata{HostName: host, DstPort: uint16(port)},
	)
	if err != nil {
		// %w 包装在记账前完成:落账错误含 target 上下文,errors.Is 哨兵契约不变。
		err = fmt.Errorf("egress: delegate dial via mesh failed (target=%s): %w", addr, err)
		recordDelegateFailure(err)
		return nil, err
	}
	return conn, nil
}

// PlatformEgressGateActive 读出口委托门现值(导出给配置提交路径做翻转检测:
// 门在拨号时刻逐连接判定,池内既有连接不经过门——配置翻转时须配合
// DrainPlatformConnections 排空池,新拨号才会按新门态改道)。
func PlatformEgressGateActive() bool {
	return meshDelegateActive()
}

// DrainPlatformConnections 清空平台 Transport 的空闲连接池(不拦截使用中
// 连接,在途请求走完后自然回归门控判定)。出口委托门在拨号时刻逐连接读取,
// 池内既有连接复用时门不被咨询——池热期间翻转开关等于没翻(2026-11-19
// 0.196「开关 ON 却不走链」终案实锤:5 条常驻直连持续复用,门从未执行)。
// 配置提交路径检测到门态翻转即调本函数,下一次请求立刻按新门态新拨。
func DrainPlatformConnections() {
	platformTransport.CloseIdleConnections()
}

// hostPortWithDefault 拆 addr 的 host:port;无端口形态按 443 兜底(自身
// 流量主体是平台 https)。http.Transport 恒传带端口的地址(scheme 已折算:
// https→443/http→80),443 兜底仅是防御。
func hostPortWithDefault(addr string) (host, port string) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return addr, "443"
	}
	return host, port
}

// platformTransport 全局共享 Transport(Clone 自 http.DefaultTransport:
// 连接复用/TLS 握手超时/Happy Eyeballs 等语义全部保留),仅覆写 DialContext。
// Proxy 显式保留 ProxyFromEnvironment——既有 env 代理语义(HTTP_PROXY/
// HTTPS_PROXY/NO_PROXY)不变。
var platformTransport = func() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyFromEnvironment
	tr.DialContext = platformDialContext
	return tr
}()

// PlatformDialContext 是 platformDialContext 的导出形态,供非 http.Transport
// 的拨号方使用——agent 的远程 WS(gorilla Dialer.NetDialContext)是独立
// dialer,此前只看 ProxyFromEnvironment,委托门开着也不走下一跳:REST(登录/
// roster)经 B 出去了,WS 长连接仍直连公网,断网即死(2026-12-04 NET-02 验收①
// 真机:删默认路由后 agent 65s 内掉线)。
func PlatformDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return platformDialContext(ctx, network, addr)
}

// PlatformClient 返回自身流量(登录/用量/更新等平台调用)统一出口的
// HTTP 客户端:Timeout 语义与裸 http.Client 一致,由调用方传入;底层
// Transport 共享,出口链路判定见 platformDialContext。
func PlatformClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: platformTransport, Timeout: timeout}
}
