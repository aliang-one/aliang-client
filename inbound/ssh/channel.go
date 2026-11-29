package ssh

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"aliang.one/nursorgate/common/logger"
	M "aliang.one/nursorgate/inbound/tun/metadata"
	tcphandler "aliang.one/nursorgate/processor/tcp"

	gossh "golang.org/x/crypto/ssh"
)

// directTCPIPMsg 与 RFC 4254 §7.2 direct-tcpip 通道附加数据同构:
// Addr/Port=转发目标,OriginAddr/OriginPort=客户端自报的原始源四元组。
type directTCPIPMsg struct {
	Addr       string
	Port       uint32
	OriginAddr string
	OriginPort uint32
}

// sshIngressConnCounter 生成注入的 ConnID 序号(sshing-<N>,
// 镜像 inbound/tun 的 tun-<N> 口径;双形态共用同一计数命名空间)。
var sshIngressConnCounter uint64

// bareLiteralTargetAllowed 报告 bare direct-tcpip 的字面量目标是否允许——与
// mesh-exit 侧 meshExitLiteralTargetAllowed 同一放行面(InjectedTargetAllowed:
// 回环仅放行 AI base-URL 形态=56432;链路本地/未指定/组播拒绝;其余放行),
// 措辞与判定同步,避免两形态策略漂移(NET-01 ① 相邻缺口:此前 bare 零校验,
// 对端经 bare direct-tcpip 让网关代连 127.0.0.1:56431 即可改写配置)。
func bareLiteralTargetAllowed(host string, port uint16) bool {
	host = strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if host == "localhost" {
		return tcphandler.InjectedTargetAllowed(netip.MustParseAddr("127.0.0.1"), port)
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return true
	}
	return tcphandler.InjectedTargetAllowed(ip, port)
}

// bareInjectedHostVetTimeout 是 injectBareStream 第二道闸解析域名的上限。
const bareInjectedHostVetTimeout = 5 * time.Second

// vetBareInjectedHost 是 bare direct-tcpip 的第二道目标闸:域名目标解析后
// 逐地址按 InjectedTargetAllowed 校验,任一地址不通过即拒绝(localhost 的
// nip.io 等变体在第一道字面量闸拦不住)。解析失败原样返回错误。本闸只做
// 拒绝判定、不钉 DstIP:注入流维持「DstIP 留空、管线隧道期重解析」的既有
// 口径(TestBareStreamInjectsIntoPipeline 钉住 DstIP 不设);与 mesh 形态按
// MeshInjected 钉地址的做法刻意不同。解析与拨号之间的 DNS 重绑定窗口因此
// 仍存在——这是 bare 形态的既有缺口,不在本闸范围(本闸封的是「目标直接
// 指向/解析到回环」这一已坐实的击穿路径)。
func vetBareInjectedHost(ctx context.Context, host string, port uint16) (netip.Addr, error) {
	// 解析上限:Accept 已过、通道已开,解析不能把对端挂死;超时按「解析失败」
	// 处理(不进管线——解析失败本来也拨不通,与 dialDirect 对 mesh 域名一致)。
	ctx, cancel := context.WithTimeout(ctx, bareInjectedHostVetTimeout)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return netip.Addr{}, err
	}
	var pinned netip.Addr
	for _, a := range addrs {
		ip, ok := netip.AddrFromSlice(a.IP)
		if !ok {
			continue
		}
		ip = ip.WithZone("").Unmap()
		if !tcphandler.InjectedTargetAllowed(ip, port) {
			return netip.Addr{}, fmt.Errorf("bare direct-tcpip target %s resolves to %s (loopback/link-local targets are reserved; only the loopback AI base-URL form is forwarded)", host, ip)
		}
		if !pinned.IsValid() {
			pinned = ip
		}
	}
	if !pinned.IsValid() {
		return netip.Addr{}, fmt.Errorf("resolve bare direct-tcpip target %s: no usable addresses", host)
	}
	return pinned, nil
}

// injectDirectTCPIP 是 direct-tcpip 通道的注入入口(serveChannels 矩阵放行
// bare×direct-tcpip 后唯一到达路径):形态分流已上移 serveChannels(按
// form×channel 矩阵在 Accept 前拒绝,server.go),本函数只负责 bare 裸流
// (形态①)的注入 goroutine 边界——payload 即目标四元组。
//
// goroutine 边界:注入不入 WaitGroup——在途 Handle 靠连接级 ctx 取消+连接
// 拆除有界退出,TestStopWithInflightChannel 钉住。
func injectDirectTCPIP(ctx context.Context, ch gossh.Channel, connRemote net.Addr, payload []byte) {
	go injectBareStream(ctx, ch, connRemote, payload)
}

// injectBareStream 是形态①(裸流)注入路径:解析 direct-tcpip payload →
// 构造 M.Metadata → 喂 processor/tcp 统一管线(路由决策+双向中继)。
// 注意 M=inbound/tun/metadata(processor/tcp/types.go 另有同名 Metadata、
// 无 ConnID,勿混)。
//
// 阻塞语义:Handle 阻塞直到连接结束,本函数须以独立 goroutine 驱动
// (与 drain 协程同边界:不入 WaitGroup);在途 Handle 靠连接级 ctx 取消
// +连接拆除有界退出,TestStopWithInflightChannel 钉住。Handle 返回后
// 通道关闭(接口约定管线侧也会关,defer 双保险,重复 Close 无害)。
func injectBareStream(ctx context.Context, ch gossh.Channel, connRemote net.Addr, payload []byte) {
	defer ch.Close()

	var msg directTCPIPMsg
	if err := gossh.Unmarshal(payload, &msg); err != nil {
		logger.Debug(fmt.Sprintf("SSH ingress direct-tcpip payload unmarshal failed: %v", err))
		return
	}
	if msg.Addr == "" || msg.Port == 0 || msg.Port > 65535 {
		logger.Debug(fmt.Sprintf("SSH ingress direct-tcpip invalid target %s:%d", msg.Addr, msg.Port))
		return
	}
	// 第一道闸(serveChannels,Accept 前)已判字面量/localhost;这里是第二道
	// (NET-01 ① 相邻缺口):域名目标解析后逐地址校验,解析到回环/链路本地即
	// 拒——bare 形态不经 dialDirect 的 MeshInjected 分支,管线不会替我们判。
	// DstIP 维持不设(既有口径:管线在隧道期拨号时重试解析),本闸只做拒绝
	// 判定,不改变注入流的 DstIP 契约(TestBareStreamInjectsIntoPipeline 钉住)。
	if _, vetErr := vetBareInjectedHost(ctx, msg.Addr, uint16(msg.Port)); vetErr != nil {
		logger.Debug(fmt.Sprintf("SSH ingress direct-tcpip target refused target=%s:%d reason=%v",
			msg.Addr, msg.Port, vetErr))
		return
	}

	metadata := &M.Metadata{
		Network: M.TCP, // uint8 iota(metadata 包 0=TCP),非字符串
		ConnID:  fmt.Sprintf("sshing-%d", atomic.AddUint64(&sshIngressConnCounter, 1)),
		// DstIP 不设(IP 字面量目标同样留空):与 inbound/http CONNECT 对
		// 不可解析域名的口径一致——管线在隧道期拨号时重试解析。
		HostName: msg.Addr,
		DstPort:  uint16(msg.Port),
	}
	// 源地址取 SSH 连接层 RemoteAddr:payload 的 Origin 字段是客户端
	// 自报值不可作记账依据;连接层地址才可与限速/统计关联。
	metadata.SrcIP, metadata.SrcPort = netAddrToIPPort(connRemote)

	logger.Debug(fmt.Sprintf("SSH ingress bare stream injected conn_id=%s target=%s:%d",
		metadata.ConnID, metadata.HostName, metadata.DstPort))
	if err := tcphandler.GetHandler().Handle(ctx, newChannelConn(ch, msg), metadata); err != nil {
		logger.Debug(fmt.Sprintf("SSH ingress bare stream conn_id=%s handle: %v", metadata.ConnID, err))
	}
}

// channelConn 把 gossh.Channel 适配成 net.Conn 喂管线:v0.48 的
// gossh.Channel 接口本身无 LocalAddr/RemoteAddr/deadline 方法
// (net.Conn 适配 chanConn 未导出,仅客户端侧 Dial 路径可得),服务端
// 需自配(镜像出口侧 trackedChannel,但无连接池活跃计数诉求)。
// LocalAddr=direct-tcpip 目标、RemoteAddr=客户端自报源,取 payload
// 四元组(仅供管线日志/统计;权威记账用连接层地址,见 injectBareStream)。
// deadline 为 no-op:SSH 通道无 deadline 语义,返回 nil 让 relay 的良性
// 设置不失败——relay 依赖 SetReadDeadline 的「半关闭后不无限等」保护
// 对此入口静默失效,与出口侧已知限制同源
// (docs/superpowers/specs/2026-11-07-ssh-proxy-design.md 已知限制节)。
type channelConn struct {
	gossh.Channel
	local, remote net.Addr
}

func newChannelConn(ch gossh.Channel, msg directTCPIPMsg) *channelConn {
	return &channelConn{
		Channel: ch,
		local:   &net.TCPAddr{IP: net.ParseIP(msg.Addr), Port: int(msg.Port)},
		remote:  &net.TCPAddr{IP: net.ParseIP(msg.OriginAddr), Port: int(msg.OriginPort)},
	}
}

func (c *channelConn) LocalAddr() net.Addr  { return c.local }
func (c *channelConn) RemoteAddr() net.Addr { return c.remote }

func (c *channelConn) SetDeadline(time.Time) error      { return nil }
func (c *channelConn) SetReadDeadline(time.Time) error  { return nil }
func (c *channelConn) SetWriteDeadline(time.Time) error { return nil }

// netAddrToIPPort 把 net.Addr 换成 (netip.Addr, port);失败返回零值
// (源地址是尽力记账语义,管线路由不依赖它)。
func netAddrToIPPort(a net.Addr) (netip.Addr, uint16) {
	if a == nil {
		return netip.Addr{}, 0
	}
	host, portStr, err := net.SplitHostPort(a.String())
	if err != nil {
		return netip.Addr{}, 0
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, 0
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil {
		return netip.Addr{}, 0
	}
	return addr.Unmap(), uint16(port)
}

// WithRemoteLabel 给连接包一层 RemoteAddr 标签(piko 中继载体限速串桶修法,
// SPEC §8.2):yamux 流的 RemoteAddr 探测到底层 websocket 对端(= piko 服
// 务器 IP),所有中继 peer 会共用限速键。包装后 remoteIP(SplitHostPort
// 失败 → 原样返回)按 label 隔离。**label 绝不能含冒号**——"piko:dev-b"
// 会被 SplitHostPort 成功拆分(host="piko"),修法完全失效(调用方以
// "piko-"+device_id 形态构造,TestWithRemoteLabelRateLimitKey 实证陷阱)。
// 已知副作用(测试钉住):netAddrToIPPort 对 label 地址解析失败 → SrcIP/
// SrcPort 归零,peer 真实来源在统计/审计面不可知(SPEC §8.2/§16)。
type remoteLabelAddr struct{ label string }

func (a *remoteLabelAddr) Network() string { return "tcp" }
func (a *remoteLabelAddr) String() string  { return a.label }

type remoteLabelConn struct {
	net.Conn
	addr *remoteLabelAddr
}

func WithRemoteLabel(c net.Conn, label string) net.Conn {
	if c == nil {
		return nil
	}
	return &remoteLabelConn{Conn: c, addr: &remoteLabelAddr{label: label}}
}

func (c *remoteLabelConn) RemoteAddr() net.Addr { return c.addr }
