// mesh 生产装配(Task 14,design docs/mesh-forwarding-network-design.md):
// 本文件收口三条装配线——
//
//   - egress 委托 peer 源(egress.SetPeerSource):出口链路下一跳
//     (config.MeshDelegateNextHop:开关开 ∧ next_hop 指向已钉扎 peer)装配
//     ExitClient,不满足 → nil(egress 纯直连)。闭包读调用时刻的配置,
//     保存即生效,不缓存快照。
//   - tcp 本机节点标识缝(tcp.SetMeshSelfIDSource):via 防环链的追加与
//     判定要本机 device_id(与 inbound/ssh LocalNodeID 同源同值)。
//   - TUN DNS 代转发对端源(tunnel.T().SetMeshDNSForwardPeerSource):规则
//     驱动(routing.MeshDNSForwardTarget 10s memo 取首条启用 dns,mesh:<id>
//     规则),装配 ExitClient 交给 TUN 单例消费(2026-11-12 接线,SPEC §9)。
//     peer 无 LAN 地址(relay-only)→ nil fail-open 走本机 DNS(TUN DNS 恒
//     ClassCustom、PikoTransport 拒 custom——载体层不可达,绝不激活后
//     SERVFAIL 风暴)。
//   - LAN beacon 生命周期:mesh 总开关(层配置存在且 EffectiveEnabled)开 →
//     beacon Start 后 SetDefault(广播统一口 56432);关 → 收摊。帧协议
//     接收面已退役(SPEC §13.1),本装配只剩发现候选面。config 无变更回调机制
//     (SetGlobalConfig 是 config 层咽喉,不能反向 import app 层),用低频
//     轮询对账——mesh 发现本就是最终一致(beacon 3s 周期广播),5s 反应延迟
//     无损语义。
//
// 进程归属:装配由 cmd/core.go(core 进程)驱动——mesh 数据面(56432
// AI 出口、TUN、SSH 入口)全部在 core 进程,
// user agent runtime 不装配(双进程同装会抢 56440 beacon 并广播双 beacon)。
package tunnel

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aliang.one/nursorgate/app/mesh/lanbeacon"
	"aliang.one/nursorgate/common/cache"
	"aliang.one/nursorgate/common/logger"
	sshin "aliang.one/nursorgate/inbound/ssh"
	tuntun "aliang.one/nursorgate/inbound/tun/tunnel"
	meshproxy "aliang.one/nursorgate/outbound/proxy/mesh"
	auth "aliang.one/nursorgate/processor/auth"
	"aliang.one/nursorgate/processor/config"
	"aliang.one/nursorgate/processor/egress"
	"aliang.one/nursorgate/processor/routing"
	"aliang.one/nursorgate/processor/tcp"
	gossh "golang.org/x/crypto/ssh"
)

// DefaultMeshLANPort 已退役:LAN 载体 TCP 监听收编进 56432 统一入口
// (spec §6.5),承载口见 MeshLANPort。原 56441 专用监听口不再存在。

// meshLANPollInterval 装配对账轮询周期(测试经 startMeshLANAssembly 缩短)。
const meshLANPollInterval = 5 * time.Second

// meshPunchDialForAssembly 装配缝共用的打洞拨号取值(mesh-udp-punch
// Task 12):开关读调用时刻配置(闭包逐调用回读,保存即生效,不缓存
// 快照——与本文件既有装配哲学一致)+缝读接线态。合取口径与 types.go
// ValidateMeshDependency 注记一致:运行期装配门=mesh 总开关∧punch 开关∧
// 缝接线。第二返回值即 PeerSpec.Punch 位(位与 dial 同源:位=载体实际
// 进切片的完整事实,任一翻转都翻装配结果)。
func meshPunchDialForAssembly(mesh *config.MeshConfig) (meshproxy.PunchDialFunc, bool) {
	if !mesh.EffectiveEnabled() || !mesh.EffectivePunchEnabled() {
		return nil, false
	}
	dial := tcp.MeshPunchDialFromSource()
	return dial, dial != nil
}

// egressPeer 从当前全局配置装配 egress 出口链路下一跳 peer:开关开且
// next_hop 指向已钉扎 peer(config.MeshDelegateNextHop,含 SSH 依赖降级与
// 总开关判定)才成立,否则 nil(egress 纯直连)。ExitClient 每次调用重建
// ——委托触发频率=平台调用粒度,构造期解析私钥开销可接受。LANAddrs 逐项
// 过滤空白后拷贝(不共享配置切片),Relay 缺省放行,PikoDial 取 manager 的
// dialMeshEndpoint(每次拨号读当前 proxy url/token)。
func (m *Manager) egressPeer() meshproxy.Dialer {
	return EgressPeerFromConfig(m.dialMeshEndpoint, meshPunchDialForAssembly)
}

// EgressPeerFromConfig 按当前配置构造出口委托对端(egress.SetPeerSource 的
// 生产源)。包级导出:user-agent 进程没有 tunnel.Manager,但它的远程 WS 也
// 要走委托门(NET-02 优化 D),用 nil/nil 调用得到 LAN-only 的 ExitClient
// (udp/piko 载体需要 Manager 的 dialer,user-agent 不装配——LAN 是搭桥场景
// 唯一保证的第一跳,relay-only peer 在 user-agent 进程里按不可达处理)。
func EgressPeerFromConfig(pikoDial meshproxy.PikoDialFunc, punchDialFor func(*config.MeshConfig) (meshproxy.PunchDialFunc, bool)) meshproxy.Dialer {
	cfg := config.GetGlobalConfig()
	if cfg == nil || cfg.Customer == nil {
		return nil
	}
	peer, ok := cfg.MeshDelegateNextHop()
	if !ok {
		return nil
	}
	meshCfg := cfg.Customer.Mesh
	deviceID := strings.TrimSpace(peer.DeviceID)
	lanAddrs := make([]string, 0, len(peer.LANAddrs))
	for _, addr := range peer.LANAddrs {
		if addr = strings.TrimSpace(addr); addr != "" {
			lanAddrs = append(lanAddrs, addr)
		}
	}
	// 任务 10b 打通半:手填为空时从 beacon 候选增补(指纹与钉扎精确相等才
	// 采纳;三闸语义见 augmentLANAddrsFromBeacon)。手填非空则原样返回。
	if len(lanAddrs) == 0 {
		lanAddrs = augmentLANAddrsFromBeacon(deviceID, strings.TrimSpace(peer.HostKey))
	}
	spec := meshproxy.PeerSpec{
		DeviceID: deviceID,
		LANAddrs: lanAddrs,
		HostKey:  strings.TrimSpace(peer.HostKey),
		SSHUser:  "mesh",
		Relay:    peer.Relay == nil || *peer.Relay,
	}
	// 打洞载体接线(Task 12):Punch 位与 dial 同源派生,与 tcp 工厂同口径。

	var punchDial meshproxy.PunchDialFunc
	var punchWired bool
	if punchDialFor != nil {
		punchDial, punchWired = punchDialFor(meshCfg)
	}
	spec.Punch = punchWired
	client, err := meshproxy.NewExitClient(spec, meshCfg.PrivateKey, meshCfg.KeyPassphrase, pikoDial, punchDial)
	if err != nil {
		logger.Info(fmt.Sprintf("[MESH-LAN] egress delegate peer %s unavailable: %v", deviceID, err))
		return nil
	}
	return client
}

// meshDNSForwardPeer TUN UDP/53 DNS 代转发对端(规则驱动,SPEC §9/§6 层1):
// routing.MeshDNSForwardTarget(10s 原子 memo)取首条启用 dns,mesh:<id>
// 规则的 peer,装配 ExitClient 交给 tunnel.T() 消费(udp.go 门控:对端非 nil
// 才走 mesh)。构建频率=每 DNS 交换一次,但交换本身一次完整 SSH 握手(百毫
// 秒量级),构造期解析私钥可忽略——不做缓存,配置热更即时生效。
//
// 激活按载体可用性过滤(编译期/运行期分层):A3 放行 relay-only peer 进
// 编译(meshDNSForwardTargetFromSnapshot 不再因空 LANAddrs 关闭),但 TUN
// DNS 恒 ClassCustom、PikoTransport.Admit 拒 custom——relay-only peer 在
// 载体层不可达。peer 无 LAN 地址 → 返回 nil → fail-open 走本机 DNS,绝不
// 激活后让查询 SERVFAIL 风暴。ssh 关闭时规则本就不编译(design 降级链),
// 私钥/钉扎缺失由编译期能力闸(meshForwardAvailable)与构造失败双层兜底。
func (m *Manager) meshDNSForwardPeer() meshproxy.Dialer {
	deviceID, _, ok := routing.MeshDNSForwardTarget()
	if !ok {
		return nil
	}
	cfg := config.GetGlobalConfig()
	if cfg == nil || cfg.Customer == nil || cfg.Customer.Mesh == nil {
		return nil
	}
	mesh := cfg.Customer.Mesh
	if strings.TrimSpace(mesh.PrivateKey) == "" {
		return nil
	}
	var entry *config.MeshPeer
	for i := range mesh.Peers {
		if strings.TrimSpace(mesh.Peers[i].DeviceID) == deviceID {
			entry = &mesh.Peers[i]
			break
		}
	}
	if entry == nil {
		return nil // 编译→拨出窗口内 peer 被移除:fail-open
	}
	addrs := make([]string, 0, len(entry.LANAddrs))
	for _, addr := range entry.LANAddrs {
		if addr = strings.TrimSpace(addr); addr != "" {
			addrs = append(addrs, addr)
		}
	}
	// 任务 10b 打通半(与 egressPeer 同闸):手填为空时 beacon 增补。
	if len(addrs) == 0 {
		addrs = augmentLANAddrsFromBeacon(deviceID, strings.TrimSpace(entry.HostKey))
	}
	// 载体可用性过滤(P2 评审修:先增补后判空——原闸在增补之前,relay-only
	// peer(空 LANAddrs)在快照处就早退,beacon 增补在此路径是死代码):
	// 增补后仍空 = relay-only = custom 不可达,fail-open。
	if len(addrs) == 0 {
		return nil
	}
	spec := meshproxy.PeerSpec{
		DeviceID: deviceID,
		LANAddrs: addrs,
		HostKey:  strings.TrimSpace(entry.HostKey),
		SSHUser:  "mesh",
		Relay:    entry.Relay == nil || *entry.Relay,
	}
	// 打洞载体接线(Task 12,全类别含 custom——DNS 代转发可走 udp 直连;
	// relay-only peer 已被上方 lanAddrs 过滤挡在打洞之前)。
	punchDial, punchWired := meshPunchDialForAssembly(mesh)
	spec.Punch = punchWired
	client, err := meshproxy.NewExitClient(spec, mesh.PrivateKey, mesh.KeyPassphrase, m.dialMeshEndpoint, punchDial)
	if err != nil {
		logger.Info(fmt.Sprintf("[MESH-LAN] dns forward peer %s unavailable: %v", deviceID, err))
		return nil
	}
	return client
}

// ---------------------------------------------------------------------------
// LAN 载体 + lanbeacon 生命周期装配(进程级单例)
// ---------------------------------------------------------------------------

var meshLAN struct {
	mu         sync.Mutex
	started    bool          // 装配器(轮询 goroutine)是否存活
	stop       chan struct{} // started 置位前写入,goroutine 启动后只读
	interval   time.Duration // 对账周期(生产 5s,测试缩短)
	beaconPort int           // beacon 广播端口(生产 DefaultBeaconPort)

	running bool              // 当前生效态(mesh 总开关)
	beacon  *lanbeacon.Beacon // Start 失败时为未启动实例(Stop 幂等安全)
}

// StartMeshLANAssembly 生产装配入口(core 进程 boot 调用;幂等)。deviceID
// 提供器解析常驻设备身份(identity 文件),调用时必须已可返回非空值。
func StartMeshLANAssembly(deviceID func() string) {
	startMeshLANAssembly(deviceID, meshLANPollInterval, lanbeacon.DefaultBeaconPort)
}

// startMeshLANAssembly 测试可缩周期/换 beacon 端口的装配本体。
func startMeshLANAssembly(deviceID func() string, interval time.Duration, beaconPort int) {
	meshLAN.mu.Lock()
	if meshLAN.started {
		meshLAN.mu.Unlock()
		return
	}
	meshLAN.started = true
	meshLAN.interval = interval
	meshLAN.beaconPort = beaconPort
	meshLAN.stop = make(chan struct{})
	stop := meshLAN.stop
	meshLAN.mu.Unlock()

	reconcileMeshLAN(deviceID)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				reconcileMeshLAN(deviceID)
			case <-stop:
				return
			}
		}
	}()
}

// StopMeshLANAssembly 收摊装配器与全部生效资源(生产 shutdown/测试归位;
// 幂等)。
func StopMeshLANAssembly() {
	meshLAN.mu.Lock()
	defer meshLAN.mu.Unlock()
	if !meshLAN.started {
		return
	}
	meshLAN.started = false
	close(meshLAN.stop)
	meshLAN.stop = nil
	teardownMeshLANLocked()
}

// reconcileMeshLAN 对账期望态与生效态(轮询与首次装配共用)。
func reconcileMeshLAN(deviceID func() string) {
	desired := meshLANDesired(deviceID)
	meshLAN.mu.Lock()
	defer meshLAN.mu.Unlock()
	if desired == meshLAN.running {
		return
	}
	if desired {
		startMeshLANLocked(deviceID)
	} else {
		teardownMeshLANLocked()
	}
}

// meshLANDesired 期望态:总开关开且 deviceID 可得。总开关走 EffectiveEnabled
// 的 nil 语义(nil=默认开):customer.mesh 整块缺失即「默认开」,与 /api/mesh/status
// 对同一配置报 enable=true 同口径。此前这里对 Mesh==nil 单独早退——状态面说
// 开、装配面不跑,未配置设备永久停在「开关开而 beacon_running=false」的假绿。
func meshLANDesired(deviceID func() string) bool {
	if deviceID == nil || strings.TrimSpace(deviceID()) == "" {
		return false
	}
	cfg := config.GetGlobalConfig()
	if cfg == nil || cfg.Customer == nil {
		return false
	}
	return cfg.Customer.Mesh.EffectiveEnabled()
}

// startMeshLANLocked 起口(meshLAN.mu 保护):beacon 广播统一口 56432 作为
// LAN 承载口(LAN 帧接收面已收编进统一入口分派,spec §6.5,本装配只剩发现
// 候选面)。beacon Start 失败保持 running=false,下个对账周期重试(UDP 端口
// 被占属环境态,重试有意义);帧接收不依赖 beacon——统一口分派独立生效。
func startMeshLANLocked(deviceID func() string) {
	selfID := strings.TrimSpace(deviceID())
	beacon := lanbeacon.NewBeacon(selfID, config.DefaultHTTPProxyPort, meshLAN.beaconPort)
	// 任务 10b:广播指纹源=本机 ssh_ingress host key 的 SHA256 指纹(读盘,
	// 不触发生成——生成职责单一归 ingress Server.Start;未配置/缺文件=空串,
	// 候选诚实降级为「仅展示不可钉扎」)。core 进程同体持有 beacon 与 SSH
	// 入口,读盘路径双进程无歧义。
	beacon.SetFingerprintProvider(ingressHostKeyFingerprint)
	// 同账号判定源(自动组网批次):本机登录账号 ID 哈希。未登录/无 ID=空串
	// →ingest 维持旧版全收兼容;登录态下跨账号广播在候选入口即丢弃。
	beacon.SetAccountHashProvider(meshAccountHashProvider)
	// mesh 公钥行 + 广播签名源(自动组网批次):以 config private_key 解析
	// 出公钥行/签名(私钥缺席=恒空,广播退化为旧版形状——自动组网不晋升,
	// 发现面照常)。读取/签名成本与指纹读盘同量级,锁外调用。
	beacon.SetMeshPubKeyProvider(meshPubKeyLineProvider)
	beacon.SetPayloadSigner(func(f lanbeacon.BeaconSignFields) string {
		pem := meshIdentityPEM()
		if pem == "" {
			return ""
		}
		// 签名失败静默降级为不带 Sig(旧版形状,自动组网不晋升)——不做
		// 失败日志(私钥持久性坏配会每 3s 刷屏);可观测面已有 lan_peers。
		sig, err := lanbeacon.SignBeaconFields(pem, f)
		if err != nil {
			return ""
		}
		return sig
	})
	if berr := beacon.Start(context.Background()); berr != nil {
		logger.Info(fmt.Sprintf("[MESH-LAN] assembly start failed (candidates unavailable, will retry): %v", berr))
		return
	}
	lanbeacon.SetDefault(beacon)
	meshLAN.beacon = beacon
	meshLAN.running = true
	logger.Info(fmt.Sprintf("[MESH-LAN] assembly started (carrier=%d beacon_port=%d)", config.DefaultHTTPProxyPort, meshLAN.beaconPort))
}

// ingressHostKeyFingerprint 读本机 ssh_ingress host key 的 SHA256 指纹
// (只读,不生成、不写盘——双进程并发命中缺失文件时不得各自换钥,见
// sshin.ReadHostKeyInfo 注释)。ssh_ingress 未配置/文件缺失 → 空串(beacon
// 指纹诚实降级,候选不供钉扎)。
func ingressHostKeyFingerprint() string {
	dir, err := cache.GetCacheSubdir("ssh")
	if err != nil {
		return ""
	}
	info, err := sshin.ReadHostKeyInfo(filepath.Join(dir, sshin.IngressHostKeyFileName))
	if err != nil {
		return ""
	}
	return info.Fingerprint
}

// meshAccountHashProvider 同账号判定源:本机登录账号 ID 的 sha256 截断
// (lanbeacon.AccountHashFromID 形态)。GetCurrentUserInfoOrLoad=内存优先
// SQLite 兜底(离线重启后凭持久化账号仍可同账号判定);未登录/无 ID →
// 空串,ingest 侧按「本方无哈希=全收兼容」处理,不引入登录前置到发现面。
// ⚠️ 3s 负缓存:未登录态每次调用实查 SQLite(广播 3s+ingest 每包),busy
// LAN 会打满 DB——登出/登录态切换的感知延迟 ≤3s 可接受。
var (
	meshAccountHashMu   sync.Mutex
	meshAccountHashMemo string
	meshAccountHashAt   time.Time
)

// MeshAccountHash 导出形态:本机登录账号哈希(sha256 截断,未登录为空)。
// 搭桥请求接收端(handlers.BridgeAcceptor)用它判「同账号自动批准」。
func MeshAccountHash() string { return meshAccountHashProvider() }

// MeshIdentity 导出形态:本机 mesh 身份 (私钥 PEM, 公钥 authorized_keys 行)。
// 搭桥请求发起端(services.BridgeClient)用它签请求帧。任一为空=未配置。
func MeshIdentity() (privPEM, pubLine string) {
	return meshIdentityPEM(), meshPubKeyLineProvider()
}

func meshAccountHashProvider() string {
	meshAccountHashMu.Lock()
	defer meshAccountHashMu.Unlock()
	if !meshAccountHashAt.IsZero() && time.Since(meshAccountHashAt) < 3*time.Second {
		return meshAccountHashMemo
	}
	h := ""
	if u := auth.GetCurrentUserInfoOrLoad(); u != nil && u.ID != 0 {
		h = lanbeacon.AccountHashFromID(u.ID)
	}
	meshAccountHashMemo = h
	meshAccountHashAt = time.Now()
	return h
}

// meshIdentityPEM 当前生效的 mesh 身份私钥 PEM(config 手填权威;空=未配
// 置,自动组网相关 provider 诚实降级为恒空——v1 不做缓存钥自动生成)。
func meshIdentityPEM() string {
	cfg := config.GetGlobalConfig()
	if cfg == nil || cfg.Customer == nil || cfg.Customer.Mesh == nil {
		return ""
	}
	return strings.TrimSpace(cfg.Customer.Mesh.PrivateKey)
}

// meshPubKeyLineProvider mesh 公钥行(authorized_keys 单行):由身份私钥
// 解析派生(gossh.MarshalAuthorizedKey;ed25519 锚定在签名侧强制)。
func meshPubKeyLineProvider() string {
	pem := meshIdentityPEM()
	if pem == "" {
		return ""
	}
	signer, err := gossh.ParsePrivateKey([]byte(pem))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(gossh.MarshalAuthorizedKey(signer.PublicKey())))
}

// augmentLANAddrsFromBeacon 任务 10b 打通半:「beacon 候选→本地决策→直连」
// 的 addr 增补。语义三闸:
//  1. 用户手填恒权威:配置已有 LANAddrs → 原样返回(发现只补空白,不覆盖)。
//  2. 指纹精确匹配才采纳:候选 CertFingerprint 必须与 peer 已钉扎 HostKey
//     完全相等(「SHA256:…」形态)——钉扎是用户显式动作(手填/一键添加),
//     beacon 只是 addr 来源;指纹不符/候选无指纹/peer 未钉扎 → 一律不采纳
//     (no-TOFU 延续:发现永不喂给未钉扎 peer)。
//  3. 真闸在握手:beacon 是明文 UDP,攻击者可重播伪造「device_id+addr+
//     对端指纹」三元组——指纹匹配只是路由提示过滤,身份绑定由 SSH 握手的
//     host key 核验兜底(持不了对端私钥即握手必败,fail-closed)。
//
// 回环地址剔除(候选来自同机回环时不可作 peer 拨号地址);返回 nil = 无增补。
func augmentLANAddrsFromBeacon(deviceID, pinnedHostKey string) []string {
	if strings.TrimSpace(pinnedHostKey) == "" || !strings.HasPrefix(pinnedHostKey, "SHA256:") {
		return nil // 未钉扎/钉扎形态不符:发现永不喂给不可核验的 peer
	}
	beacon := lanbeacon.Default()
	if beacon == nil {
		return nil
	}
	addrs := make([]string, 0, 2)
	for _, cand := range beacon.Candidates() {
		if cand.DeviceID != deviceID || cand.Addr == "" || cand.CertFingerprint != pinnedHostKey {
			continue
		}
		if host, _, err := net.SplitHostPort(cand.Addr); err == nil {
			if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
				continue
			}
		}
		addrs = append(addrs, cand.Addr)
	}
	if len(addrs) == 0 {
		return nil // 无增补(nil 语义,调用方保留原状)
	}
	return addrs
}

// meshRosterLookup roster 回查缝(自动组网批次):app/tunnel 不能 import
// app/http/services(反向成环,agent_service.go 先例),roster 缓存住在
// services 层——boot 由 cmd 注入(services.MeshRosterEntryFor),atomic
// 值存函数引用(meshSelfIDSource 同款先例)。nil=未接线=回查恒 false
// (fail-closed,自动组网不生效)。
var meshRosterLookup atomic.Value // func(deviceID string) (pubLine, fp string, ok bool)

// SetMeshRosterLookup 注入 roster 回查缝(boot 接线;幂等覆盖)。
func SetMeshRosterLookup(fn func(deviceID string) (pubLine, fp string, ok bool)) {
	meshRosterLookup.Store(fn)
}

func meshRosterFor(deviceID string) (pubLine, fp string, ok bool) {
	fn, _ := meshRosterLookup.Load().(func(string) (string, string, bool))
	if fn == nil {
		return "", "", false
	}
	return fn(deviceID)
}

// WireMeshAutoPeerProbe boot 接线(自动组网批次):config 探针 → beacon
// 同账号自动表。幂等覆盖;两个 boot 形态(start/core)各调一次。
// ⚠️ 信任闸(评审 major 收口):①customer.mesh.auto_peers 让渡开关默认
// 关,闭包内认证期活读;②平台 roster 核验(带外权威,经 meshRosterLookup
// 缝):beacon 自报的公钥行/指纹必须与 roster 绑定精确相等——自签顶替/
// 伪造 beacon 因不在 roster 而全拒(HostKey 取 roster 权威值,不取 beacon
// 自报)。
func WireMeshAutoPeerProbe(rosterLookup func(deviceID string) (pubLine, fp string, ok bool)) {
	SetMeshRosterLookup(rosterLookup)
	config.SetMeshAutoPeerProbe(func(deviceID string) (config.MeshAutoPeerView, bool) {
		if cfg := config.GetGlobalConfig(); cfg == nil || cfg.Customer == nil || !cfg.Customer.Mesh.EffectiveAutoPeers() {
			return config.MeshAutoPeerView{}, false
		}
		pubLine, rosterFp, rok := meshRosterFor(deviceID)
		if !rok {
			logger.Info(fmt.Sprintf("[MESH-AUTO] roster miss device=%s", deviceID))
			return config.MeshAutoPeerView{}, false
		}
		matched := false
		for _, ap := range lanbeacon.AutoPeers() {
			if ap.DeviceID != deviceID {
				continue
			}
			if strings.TrimSpace(ap.MeshPubKey) != pubLine || ap.HostKey != rosterFp {
				logger.Info(fmt.Sprintf("[MESH-AUTO] mismatch device=%s beacon_pub=%.24s.. roster_pub=%.24s.. beacon_fp=%s roster_fp=%s",
					deviceID, strings.TrimSpace(ap.MeshPubKey), pubLine, ap.HostKey, rosterFp))
				continue // beacon 自报与 roster 不一致:拒(fail-closed)
			}
			matched = true
			return config.MeshAutoPeerView{
				DeviceID: ap.DeviceID,
				LANAddrs: autoPeerLANAddrs(ap),
				HostKey:  rosterFp, // 权威值(roster),非 beacon 自报
			}, true
		}
		if !matched {
			logger.Info(fmt.Sprintf("[MESH-AUTO] beacon has no entry for device=%s", deviceID))
		}
		return config.MeshAutoPeerView{}, false
	})
}

// autoPeerLANAddrs 自动 peer 的可拨地址:beacon 自报的 SSH 入口口优先
// (SSHPort>0,LanPeerCandidate.SSHPort 注释口径「peers.lan_addrs 用它」),
// carrier 口兜底——start 形态的对端 56432 未监听,只拨 carrier 口必败
// (NET-03 验收①真机复现:222.1 SSH 入口在 56442,beacon addr 是 56432)。
// ExitClient 按序逐个试,两口相同去重。
func autoPeerLANAddrs(ap lanbeacon.AutoPeer) []string {
	if ap.SSHPort <= 0 {
		return []string{ap.Addr}
	}
	host, _, err := net.SplitHostPort(ap.Addr)
	if err != nil {
		return []string{ap.Addr}
	}
	sshAddr := net.JoinHostPort(host, fmt.Sprintf("%d", ap.SSHPort))
	if sshAddr == ap.Addr {
		return []string{ap.Addr}
	}
	return []string{sshAddr, ap.Addr}
}

// teardownMeshLANLocked 收摊(meshLAN.mu 保护):beacon 先 Stop 再清 Default。
// 本装配只收发现候选面——转发面走 SSH 入口(HandleIngressConn→form 矩阵,
// SPEC §8),其开关语义归入口自身,不归本装配管。
func teardownMeshLANLocked() {
	if meshLAN.beacon != nil {
		meshLAN.beacon.Stop()
		meshLAN.beacon = nil
	}
	lanbeacon.SetDefault(nil)
	wasRunning := meshLAN.running
	meshLAN.running = false
	if wasRunning {
		logger.Info(fmt.Sprintf("[MESH-LAN] assembly stopped"))
	}
}

// MeshLANPort LAN 载体承载口(常量统一口 56432);/api/mesh/status 消费
// (手填对端地址须知道本机端口)。独立监听退役后承载口不再随装配态变化
// (0=未装配的旧语义随之失效):端口是静态拓扑事实,「此刻可不可达」由
// 代理运行态决定(D4),两者不再混在一个字段里。
func MeshLANPort() int {
	return config.DefaultHTTPProxyPort
}

// MeshLANRunning mesh LAN 装配当前生效态;/api/mesh/status 运行态真值消费
// (D2 假绿治理,访问器形态对齐 MeshLANPort)。running 是装配器对账后的
// 生效态,与配置开关解耦——开关开而 running=false 即假绿现场本身。
func MeshLANRunning() bool {
	meshLAN.mu.Lock()
	defer meshLAN.mu.Unlock()
	return meshLAN.running
}

// WireMeshAssemblySeams validateConfig 装配接线点的导出形态(2026-11-19
// 0.196 登录死锁根治):委托门开时,平台自身流量(登录刷新/资料/更新)必须
// 经链上下一跳,而本接线的原唯一触发点(validateConfig←Configure)由平台
// 下发隧道配置驱动——凭据恢复要刷新,刷新要出口,出口要接线,接线要
// Configure,Configure 要凭据:四环互扣。接线本身只是注册读实时配置的闭包
// (注册≠拨号,幂等),core boot 提前接线零副作用;Configure 侧重接线保持
// 原样(幂等,不漂移)。selfID 用提供器形态(boot 时身份可能未就绪,与
// StartMeshLANAssembly 的懒解析同款纪律)。
func (m *Manager) WireMeshAssemblySeams(selfID func() string) {
	tcp.SetMeshSelfIDSource(selfID)
	egress.SetPeerSource(m.egressPeer)
	// TUN DNS 代转发(tunnel.T() 进程级单例,engine.go SetDialer 同款接法):
	// 规则驱动,fn 内部每调用读 memo 化的门控结果,重复接线幂等。
	tuntun.T().SetMeshDNSForwardPeerSource(m.meshDNSForwardPeer)
}

// WireUserAgentEgressPeer 给 user-agent 进程接 egress 委托对端源(NET-02
// 优化 D 的 user-agent 半边)。此前只有 core/start 经 WireMeshAssemblySeams
// 接线;user-agent 进程的远程 WS 也走 egress.PlatformDialContext,peer 源为
// nil 时委托门 fail-loud「peer source unavailable」——真机(2026-12-04):core
// 的 REST 经 B 通,user-agent 的 WS 每 2s 一次 dial_failed。
//
// LAN-only:piko/udp 载体的 dialer 需要 Manager,user-agent 不装配;搭桥场景
// 第一跳保证是 LAN,relay-only peer 在 user-agent 进程里按不可达处理。
func WireUserAgentEgressPeer() {
	egress.SetPeerSource(func() meshproxy.Dialer {
		return EgressPeerFromConfig(nil, nil)
	})
}
