package tunnel

// mesh 生产装配接线测试(Task 14,2026-11-12 出口链路改造):egress 委托
// peer 源(SetPeerSource,next_hop 驱动)+ tcp 本机节点标识缝
// (SetMeshSelfIDSource,via 防环链身份)的接线断言、delegate peer 装配、
// LAN 载体+beacon 生命周期。

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"testing"
	"time"

	"aliang.one/nursorgate/app/mesh/lanbeacon"
	M "aliang.one/nursorgate/inbound/tun/metadata"
	tuntun "aliang.one/nursorgate/inbound/tun/tunnel"
	"aliang.one/nursorgate/outbound/meshproto"
	meshproxy "aliang.one/nursorgate/outbound/proxy/mesh"
	"aliang.one/nursorgate/processor/config"
	"aliang.one/nursorgate/processor/egress"
	"aliang.one/nursorgate/processor/routing"
	"aliang.one/nursorgate/processor/tcp"
	gossh "golang.org/x/crypto/ssh"
)

// restoreMeshAssemblySeams validateConfig 现在写 egress/tcp 全局缝
// (中继拨号/selfID/peerSource),触达装配面的测试结束后全部清空归位
// (同 restoreMeshTransportDialSeam 的纪律:缝已原子化,归位并发安全)。
func restoreMeshAssemblySeams(t *testing.T) {
	t.Helper()
	restoreMeshTransportDialSeam(t)
	t.Cleanup(func() {
		egress.SetPeerSource(nil)
		tcp.SetMeshSelfIDSource(nil)
	})
}

// TestSelfIDSeamWiredFromManager 本机节点标识缝接线钉子:validateConfig
// 装配后,tcp 侧读到的 device_id 必须等于配置 DeviceID(与 inbound/ssh
// LocalNodeID 同源同值)——漏接该缝,via 防环链会因「无身份」整体 fail-closed,
// 委托能力静默消失,本测试红。
func TestSelfIDSeamWiredFromManager(t *testing.T) {
	restoreMeshAssemblySeams(t)
	manager := NewManager(nil)

	testConfig := validTestConfig(t)
	if _, _, err := manager.validateConfig(testConfig); err != nil {
		t.Fatal(err)
	}

	if got := tcp.MeshSelfIDForTest(); got != testConfig.DeviceID {
		t.Fatalf("tcp selfID = %q, want %q(validateConfig 接线)", got, testConfig.DeviceID)
	}
}

// TestEgressPeerSourceAssemblesFirstPeer 生产 peer 源装配:validateConfig 后
// egress 读到当前全局配置 Peers[0] 装配的 ExitClient(决策 #4:消费面走
// mesh.Dialer 接口,类型断言钉住具体形态);mesh 未配置/SSH 依赖降级/关/
// 空 peers → nil(纯直连)。快照不缓存:换配即生效。
func TestEgressPeerSourceAssemblesFirstPeer(t *testing.T) {
	restoreMeshAssemblySeams(t)
	manager := NewManager(nil)
	testConfig := validTestConfig(t)
	if _, _, err := manager.validateConfig(testConfig); err != nil {
		t.Fatal(err)
	}

	restoreConfig := swapGlobalMeshConfig(t, &config.MeshConfig{
		PrivateKey: meshAssemblyTestKeyPEM(t),
		Peers:      []config.MeshPeer{{DeviceID: "dev-b", LANAddrs: []string{"192.168.1.20:56432"}, HostKey: "SHA256:AAAA"}},
		Fallback:   &config.MeshFallbackConfig{Enable: boolPtr(true), NextHop: "dev-b"},
	})
	defer restoreConfig()

	peer := egress.PeerSourceForTest()
	if peer == nil {
		t.Fatal("配置 peers[0] 后 peer 源应返回 ExitClient")
	}
	if _, ok := peer.(*meshproxy.ExitClient); !ok {
		t.Fatalf("peer 类型 = %T, want *meshproxy.ExitClient(决策 #4 承载形态)", peer)
	}

	// 换配(mesh 总开关显式关)即时生效:下一次读取返回 nil。
	restoreConfig2 := swapGlobalMeshConfig(t, &config.MeshConfig{
		Enable:     boolPtr(false),
		PrivateKey: meshAssemblyTestKeyPEM(t),
		Peers:      []config.MeshPeer{{DeviceID: "dev-b", HostKey: "SHA256:AAAA"}},
	})
	defer restoreConfig2()
	if peer := egress.PeerSourceForTest(); peer != nil {
		t.Fatalf("总开关关后 peer 源应返回 nil, got %+v", peer)
	}
}

// TestWireMeshAssemblySeamsBootWiring 启动接线钉子(2026-11-19 0.196 登录
// 死锁根治):不经 validateConfig/Configure 直接 boot 接线后,egress peer
// 源与本机节点标识缝即必须可用——委托门开的机器在「隧道配置永不达」的
// 登录死锁下也必须有出口,登录刷新才能走链完成恢复。
func TestWireMeshAssemblySeamsBootWiring(t *testing.T) {
	restoreMeshAssemblySeams(t)
	manager := NewManager(nil)

	restoreConfig := swapGlobalMeshConfig(t, &config.MeshConfig{
		PrivateKey: meshAssemblyTestKeyPEM(t),
		Peers:      []config.MeshPeer{{DeviceID: "dev-b", LANAddrs: []string{"192.168.1.20:56432"}, HostKey: "SHA256:AAAA"}},
		Fallback:   &config.MeshFallbackConfig{Enable: boolPtr(true), NextHop: "dev-b"},
	})
	defer restoreConfig()

	manager.WireMeshAssemblySeams(func() string { return "dev-self" })

	peer := egress.PeerSourceForTest()
	if peer == nil {
		t.Fatal("boot 接线后 peer 源必须可用(无需 validateConfig/Configure)")
	}
	if _, ok := peer.(*meshproxy.ExitClient); !ok {
		t.Fatalf("peer 类型 = %T, want *meshproxy.ExitClient(决策 #4 承载形态)", peer)
	}
	if got := tcp.MeshSelfIDForTest(); got != "dev-self" {
		t.Fatalf("tcp selfID = %q, want dev-self", got)
	}
}

// TestManagerEgressPeerAssemblyNilCases egressPeer 装配的 nil 分支单元钉:
// 未配置/开关关(无 Fallback)/next_hop 不指向 peer/peer 未钉扎/缺身份私钥
// → nil(纯直连)。
func TestManagerEgressPeerAssemblyNilCases(t *testing.T) {
	restoreMeshAssemblySeams(t)
	manager := NewManager(nil)
	if _, _, err := manager.validateConfig(validTestConfig(t)); err != nil {
		t.Fatal(err)
	}
	keyPEM := meshAssemblyTestKeyPEM(t)
	toggle := &config.MeshFallbackConfig{Enable: boolPtr(true), NextHop: "dev-b"}
	pinned := func() []config.MeshPeer {
		return []config.MeshPeer{{DeviceID: "dev-b", LANAddrs: []string{"192.168.1.20:56432"}, HostKey: "SHA256:AAAA"}}
	}

	cases := []struct {
		name string
		mesh *config.MeshConfig
	}{
		{"未配置(nil)", nil},
		{"开关关(无 Fallback)", &config.MeshConfig{PrivateKey: keyPEM, Peers: pinned()}},
		{"next_hop 不指向 peer", &config.MeshConfig{PrivateKey: keyPEM, Peers: pinned(), Fallback: &config.MeshFallbackConfig{Enable: boolPtr(true), NextHop: "dev-x"}}},
		{"peer 未钉扎", &config.MeshConfig{PrivateKey: keyPEM, Peers: []config.MeshPeer{{DeviceID: "dev-b"}}, Fallback: toggle}},
		{"缺身份私钥", &config.MeshConfig{Peers: pinned(), Fallback: toggle}},
	}
	for _, tc := range cases {
		restore := swapGlobalMeshConfig(t, tc.mesh)
		if peer := manager.egressPeer(); peer != nil {
			t.Fatalf("%s: egressPeer = %+v, want nil", tc.name, peer)
		}
		restore()
	}
}

// TestManagerEgressPeerAssemblyFields 装配字段钉:返回 *ExitClient(决策 #4)、
// LANAddrs 过滤空白项后拷贝、PikoDial 为 manager 的 dialMeshEndpoint
// (proxy url 未配置时错误链含 errMeshRelayUnavailable——中继载体「不可用」
// 软失败契约,证明闭包确为 manager 侧接线而非空置)。
func TestManagerEgressPeerAssemblyFields(t *testing.T) {
	restoreMeshAssemblySeams(t)
	manager := NewManager(nil)
	testConfig := validTestConfig(t)
	if _, _, err := manager.validateConfig(testConfig); err != nil {
		t.Fatal(err)
	}

	// LAN 首地址拨「监听即关」的回环端口:connection refused 即时失败(确定性,
	// 不依赖 TEST-NET 的路由环境差异——某些环境 TEST-NET 会连上黑洞直致 10s
	// 握手超时),随后中继载体分支触发软失败(self 类别中继准入)。
	closedLn, lnErr := net.Listen("tcp", "127.0.0.1:0")
	if lnErr != nil {
		t.Fatal(lnErr)
	}
	closedAddr := closedLn.Addr().String()
	_ = closedLn.Close()
	restore := swapGlobalMeshConfig(t, &config.MeshConfig{
		PrivateKey: meshAssemblyTestKeyPEM(t),
		Peers: []config.MeshPeer{{
			DeviceID: "dev-b",
			LANAddrs: []string{closedAddr, "  "},
			HostKey:  "SHA256:AAAA",
		}},
		Fallback: &config.MeshFallbackConfig{Enable: boolPtr(true), NextHop: "dev-b"},
	})
	defer restore()

	peer, ok := manager.egressPeer().(*meshproxy.ExitClient)
	if !ok || peer == nil {
		t.Fatalf("egressPeer = %T, want *meshproxy.ExitClient", manager.egressPeer())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ctx = meshproxy.WithClass(ctx, meshproto.ClassSelf)
	_, err := peer.DialContext(ctx, &M.Metadata{HostName: "probe.invalid", DstPort: 443})
	if err == nil {
		t.Fatal("proxy url 未配置时拨号应失败")
	}
	if !errors.Is(err, errMeshRelayUnavailable) {
		t.Fatalf("错误链应含 errMeshRelayUnavailable(证明 PikoDial=manager 接线): %v", err)
	}
}

// TestMeshLANAssemblyLifecycle beacon 生命周期(LAN 帧接收面已收编统一口,
// spec §6.5,装配只剩发现候选面):总开关开 → beacon 注册 Default 且广播
// 统一口 56432;关 → Default 清空;再开 → 重起(beacon Stop 后用全新实例
// Start,避免改已启动实例字段)。MeshLANPort 是常量承载口,不再作运行态
// 观测(0=未装配旧语义随独立监听退役失效)。
func TestMeshLANAssemblyLifecycle(t *testing.T) {
	t.Cleanup(StopMeshLANAssembly)
	StopMeshLANAssembly()

	deviceID := func() string { return "dev-lan-a" }
	interval := 15 * time.Millisecond
	beaconPort := pickFreeUDPForAssembly(t)
	// 期望态「关」用显式 false 表达:mesh 块缺失=默认开、装配即起(见
	// TestMeshLANAssemblyUnconfiguredMeshDefaultsOn),不能再拿「未配置」当关。
	restoreOffInit := swapGlobalMeshConfig(t, &config.MeshConfig{Enable: boolPtr(false)})
	defer restoreOffInit()
	startMeshLANAssembly(deviceID, interval, beaconPort)

	// MeshLANPort 收敛为常量统一口:与装配态无关的静态拓扑事实。
	if got := MeshLANPort(); got != config.DefaultHTTPProxyPort {
		t.Fatalf("MeshLANPort = %d, want 统一口 %d", got, config.DefaultHTTPProxyPort)
	}

	// 总开关显式关 → beacon 不启动。
	if lanbeacon.Default() != nil {
		t.Fatal("总开关显式关时 lanbeacon.Default 应为 nil")
	}

	restore := swapGlobalMeshConfig(t, &config.MeshConfig{})
	defer restore()
	waitForMeshLAN(t, true)

	beacon := lanbeacon.Default()
	if beacon == nil {
		t.Fatal("mesh 开后 lanbeacon.Default 应非 nil")
	}
	if got := beacon.MeshPort(); got != config.DefaultHTTPProxyPort {
		t.Fatalf("beacon 广播端口 = %d, want 统一口 %d", got, config.DefaultHTTPProxyPort)
	}

	// 关:下个 tick 收摊。
	restoreOff := swapGlobalMeshConfig(t, &config.MeshConfig{Enable: boolPtr(false)})
	waitForMeshLAN(t, false)
	if lanbeacon.Default() != nil {
		t.Fatal("总开关关后 lanbeacon.Default 应为 nil")
	}
	restoreOff() // 恢复为「开」

	// 再开:重起(全新 beacon 实例)。
	waitForMeshLAN(t, true)
	if lanbeacon.Default() == nil {
		t.Fatal("再开后应重起 beacon")
	}
	StopMeshLANAssembly()
	if lanbeacon.Default() != nil {
		t.Fatalf("Stop 后应收摊: default=%v", lanbeacon.Default())
	}
}

// ===== 测试基建 =====

// swapGlobalMeshConfig 换配全局 customer.mesh(返回恢复函数;恢复测试外的
// 全局配置原样,避免抹掉其他用例的换配)。SSH 入口显式开:egressPeer 的
// 生效门切到 MeshEffectivelyEnabled(SPEC §10.3)后,不补则所有换配被依赖
// 降级误吞;被测的关闸条件(总开关/peers/私钥)在各用例内自持。
func swapGlobalMeshConfig(t *testing.T, mesh *config.MeshConfig) func() {
	t.Helper()
	prev := config.GetGlobalConfig()
	config.SetGlobalConfig(&config.Config{Customer: &config.CustomerConfig{
		Mesh:       mesh,
		SSHIngress: &config.SSHIngressConfig{Enable: boolPtr(true)},
	}})
	return func() { config.SetGlobalConfig(prev) }
}

// meshAssemblyTestKeyPEM 生成一把真 ed25519 测试身份(ExitClient 构造期
// SignerFromPEM 解析,格式非法即装配失败;每用例新钥互不串味)。
func meshAssemblyTestKeyPEM(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519: %v", err)
	}
	block, err := gossh.MarshalPrivateKey(priv, "mesh-assembly-test")
	if err != nil {
		t.Fatalf("marshal private key: %v", err)
	}
	return string(pem.EncodeToMemory(block))
}

func boolPtr(b bool) *bool { return &b }

// waitForMeshLAN 按装配期望态轮询(2s 上限):running 对应 beacon 注册态。
func waitForMeshLAN(t *testing.T, wantRunning bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		running := lanbeacon.Default() != nil
		if running == wantRunning {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("mesh LAN 装配未达到期望态 running=%t", wantRunning)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// pickFreeUDPForAssembly 选空闲 UDP 端口给测试 beacon(bind 竞态由 Start 失败
// 兜底路径收口,不重试)。
func pickFreeUDPForAssembly(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatalf("pick udp: %v", err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

// meshDNSForwardPeerForTest DNS 代转发装配矩阵的全局配置脚手架:规则串 +
// peers → SetGlobalConfig + memo 重置(热更即时生效路径的断言前提)。
func meshDNSForwardPeerForTest(t *testing.T, proxyRules []string, privateKey string, peers ...config.MeshPeer) {
	t.Helper()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)
	config.SetGlobalConfig(&config.Config{
		Customer: &config.CustomerConfig{
			ProxyRules: proxyRules,
			SSHIngress: &config.SSHIngressConfig{Enable: boolPtr(true)},
			Mesh: &config.MeshConfig{
				PrivateKey: privateKey,
				Peers:      peers,
			},
		},
	})
	routing.ResetMeshDNSForwardMemo()
}

// TestMeshDNSForwardPeer DNS 代转发对端装配矩阵(SPEC §9 接线,2026-11-12):
// 规则驱动 + 载体可用性分层——relay-only peer 编译放行(meshDNSForwardTarget
// 不再因空 LANAddrs 关闭)但运行期 fail-open(TUN DNS 恒 ClassCustom、
// PikoTransport 拒 custom,激活后只会 SERVFAIL 风暴),绝不带病上岗。
func TestMeshDNSForwardPeer(t *testing.T) {
	dnsPeer := func(mutation func(*config.MeshPeer)) config.MeshPeer {
		p := config.MeshPeer{
			DeviceID: "dev-b",
			LANAddrs: []string{"192.168.1.20:56432"},
			HostKey:  "SHA256:test",
		}
		if mutation != nil {
			mutation(&p)
		}
		return p
	}

	t.Run("dns 规则+载体可用 peer → ExitClient", func(t *testing.T) {
		meshDNSForwardPeerForTest(t, []string{"dns,mesh:dev-b"},
			meshAssemblyTestKeyPEM(t), dnsPeer(nil))
		m := NewManager(nil)
		if m.meshDNSForwardPeer() == nil {
			t.Fatal("dns 规则 + 载体可用 peer 应装配出 ExitClient")
		}
	})

	t.Run("无 dns 规则 → nil fail-open", func(t *testing.T) {
		meshDNSForwardPeerForTest(t, []string{"domains,x.com"},
			meshAssemblyTestKeyPEM(t), dnsPeer(nil))
		m := NewManager(nil)
		if m.meshDNSForwardPeer() != nil {
			t.Fatal("无 dns 规则不应激活代转发(直连透传)")
		}
	})

	t.Run("relay-only peer → nil fail-open(载体分层)", func(t *testing.T) {
		// 编译放行(规则可见)但运行期不可达:custom 禁中继,激活后只会
		// SERVFAIL 风暴——装配层按载体可用性拦下。
		meshDNSForwardPeerForTest(t, []string{"dns,mesh:dev-b"},
			meshAssemblyTestKeyPEM(t), dnsPeer(func(p *config.MeshPeer) {
				p.LANAddrs = nil
				p.Relay = boolPtr(true)
			}))
		m := NewManager(nil)
		if m.meshDNSForwardPeer() != nil {
			t.Fatal("relay-only peer 无 LAN 载体,应 fail-open 不激活")
		}
	})

	t.Run("缺私钥 → nil", func(t *testing.T) {
		meshDNSForwardPeerForTest(t, []string{"dns,mesh:dev-b"}, "", dnsPeer(nil))
		m := NewManager(nil)
		if m.meshDNSForwardPeer() != nil {
			t.Fatal("缺节点身份私钥不应装配出口")
		}
	})

	t.Run("peer 缺钉扎 → 编译期能力闸拦下 → nil", func(t *testing.T) {
		// meshForwardAvailable 对未钉扎 peer 判能力不成立,dns 规则不编译。
		meshDNSForwardPeerForTest(t, []string{"dns,mesh:dev-b"},
			meshAssemblyTestKeyPEM(t), dnsPeer(func(p *config.MeshPeer) { p.HostKey = "" }))
		m := NewManager(nil)
		if m.meshDNSForwardPeer() != nil {
			t.Fatal("未钉扎 peer 的 dns 规则不应编译/激活")
		}
	})

	t.Run("接线冒烟:WireMeshAssemblySeams 后隧道缝走同一装配", func(t *testing.T) {
		meshDNSForwardPeerForTest(t, []string{"dns,mesh:dev-b"},
			meshAssemblyTestKeyPEM(t), dnsPeer(nil))
		m := NewManager(nil)
		restoreMeshAssemblySeams(t)
		m.WireMeshAssemblySeams(func() string { return "dev_test" })

		// 读缝钉线(MeshDNSForwardPeerSourceForTest):断言接线真的把
		// meshDNSForwardPeer 放进了隧道缝——删掉 wireMeshAssemblySeams 里的
		// SetMeshDNSForwardPeerSource 行本子测必红;再经缝回读断言装配产物。
		wired := tuntun.T().MeshDNSForwardPeerSourceForTest()
		if wired == nil {
			t.Fatal("接线后隧道缝应持有 DNS 代转发提供器")
		}
		if wired() == nil {
			t.Fatal("缝回读应返回与 meshDNSForwardPeer 同源的装配产物")
		}
		if m.meshDNSForwardPeer() == nil {
			t.Fatal("接线后装配仍应可用")
		}
	})
}

// swapTunnelPunchDialSeam 覆写 punch 拨号注入缝(processor/tcp 平行缝)并
// 收摊清空(app/tunnel 测试进程不链 services 写方,清空即归位)。
func swapTunnelPunchDialSeam(t *testing.T, fn func() meshproxy.PunchDialFunc) {
	t.Helper()
	tcp.SetMeshPunchDialSource(fn)
	t.Cleanup(func() { tcp.SetMeshPunchDialSource(nil) })
}

// tunnelPunchDialStub 恒失败的打洞拨号器(装配矩阵只断言载体进没进切片,
// 不真拨)。
func tunnelPunchDialStub() meshproxy.PunchDialFunc {
	return func(_ context.Context, _ string) (net.Conn, error) {
		return nil, errors.New("tunnel punch stub unavailable")
	}
}

// tunnelPunchDialWired 缝接线态的提供器(返回非 nil 拨号器)。
func tunnelPunchDialWired() func() meshproxy.PunchDialFunc {
	return func() meshproxy.PunchDialFunc { return tunnelPunchDialStub() }
}

// assemblyPeerNames 装配产物的载体观测面(非 *ExitClient 直接判负)。
func assemblyPeerNames(t *testing.T, peer meshproxy.Dialer) []string {
	t.Helper()
	client, ok := peer.(*meshproxy.ExitClient)
	if !ok || client == nil {
		t.Fatalf("装配产物应为 *ExitClient, got %T", peer)
	}
	return client.TransportNames()
}

// TestAssemblySeamsPunchThreeStates egressPeer/meshDNSForwardPeer 两装配缝
// 的 punch 同款三态(mesh-udp-punch Task 12):开关开+缝接线 → udp 进切片;
// 开关关 → 无 udp;开关开+缝未接线 → 哨兵语义(无 udp 不炸)。闭包读调用
// 时刻配置(保存即生效,不缓存快照)与缝,装配哲学与既有缝一致。
func TestAssemblySeamsPunchThreeStates(t *testing.T) {
	keyPEM := meshAssemblyTestKeyPEM(t)
	egressPeers := func(punch *bool) *config.MeshConfig {
		return &config.MeshConfig{
			PrivateKey:  keyPEM,
			PunchEnable: punch,
			Peers: []config.MeshPeer{{
				DeviceID: "dev-b",
				LANAddrs: []string{"192.168.1.20:56432"},
				HostKey:  "SHA256:AAAA",
			}},
			// 出口链路 toggle(f5cd14c7 起是 egressPeer 取 peer 源的硬门):
			// Enable+next_hop 钉到 peers[0],缺了整条装配恒 nil——本用例断言
			// 的是 punch 三态,不是 toggle 门,夹具须先满足门再谈载体矩阵。
			Fallback: &config.MeshFallbackConfig{Enable: boolPtr(true), NextHop: "dev-b"},
		}
	}

	t.Run("egressPeer: 开+接线→udp进切片", func(t *testing.T) {
		restore := swapGlobalMeshConfig(t, egressPeers(boolPtr(true)))
		defer restore()
		swapTunnelPunchDialSeam(t, tunnelPunchDialWired())
		m := NewManager(nil)
		names := assemblyPeerNames(t, m.egressPeer())
		if !containsStringTunnel(names, "udp") {
			t.Fatalf("punch 开+接线 egress 装配应含 udp, got %v", names)
		}
	})

	t.Run("egressPeer: 关→无udp", func(t *testing.T) {
		restore := swapGlobalMeshConfig(t, egressPeers(boolPtr(false)))
		defer restore()
		swapTunnelPunchDialSeam(t, tunnelPunchDialWired())
		m := NewManager(nil)
		if containsStringTunnel(assemblyPeerNames(t, m.egressPeer()), "udp") {
			t.Fatal("punch 关时 egress 装配不应含 udp")
		}
	})

	t.Run("egressPeer: 开+未接线→哨兵无udp", func(t *testing.T) {
		restore := swapGlobalMeshConfig(t, egressPeers(boolPtr(true)))
		defer restore()
		swapTunnelPunchDialSeam(t, nil)
		m := NewManager(nil)
		if containsStringTunnel(assemblyPeerNames(t, m.egressPeer()), "udp") {
			t.Fatal("缝未接线时 egress 装配不应含 udp(哨兵语义)")
		}
	})

	dnsPeer := config.MeshPeer{
		DeviceID: "dev-b",
		LANAddrs: []string{"192.168.1.20:56432"},
		HostKey:  "SHA256:AAAA",
	}

	t.Run("meshDNSForwardPeer: 开+接线→udp进切片", func(t *testing.T) {
		meshDNSForwardPeerForTest(t, []string{"dns,mesh:dev-b"}, keyPEM, dnsPeer)
		swapTunnelPunchDialSeam(t, tunnelPunchDialWired())
		// meshDNSForwardPeerForTest 不带 punch 位:就地补开(同一全局配置对象)。
		cfg := config.GetGlobalConfig()
		cfg.Customer.Mesh.PunchEnable = boolPtr(true)
		m := NewManager(nil)
		names := assemblyPeerNames(t, m.meshDNSForwardPeer())
		if !containsStringTunnel(names, "udp") {
			t.Fatalf("punch 开+接线 DNS 代转发装配应含 udp, got %v", names)
		}
	})

	t.Run("meshDNSForwardPeer: 关→无udp", func(t *testing.T) {
		meshDNSForwardPeerForTest(t, []string{"dns,mesh:dev-b"}, keyPEM, dnsPeer)
		swapTunnelPunchDialSeam(t, tunnelPunchDialWired())
		cfg := config.GetGlobalConfig()
		cfg.Customer.Mesh.PunchEnable = boolPtr(false)
		m := NewManager(nil)
		if containsStringTunnel(assemblyPeerNames(t, m.meshDNSForwardPeer()), "udp") {
			t.Fatal("punch 关时 DNS 代转发装配不应含 udp")
		}
	})

	t.Run("meshDNSForwardPeer: 开+未接线→哨兵无udp", func(t *testing.T) {
		meshDNSForwardPeerForTest(t, []string{"dns,mesh:dev-b"}, keyPEM, dnsPeer)
		swapTunnelPunchDialSeam(t, nil)
		cfg := config.GetGlobalConfig()
		cfg.Customer.Mesh.PunchEnable = boolPtr(true)
		m := NewManager(nil)
		if containsStringTunnel(assemblyPeerNames(t, m.meshDNSForwardPeer()), "udp") {
			t.Fatal("缝未接线时 DNS 代转发装配不应含 udp(哨兵语义)")
		}
	})
}

// containsStringTunnel 切片含子串判定的包内小助手(与 processor/tcp 侧
// 同名异包,测试文件不跨包共享夹具的既有约定)。
func containsStringTunnel(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// TestMeshLANRunningReflectsAssembly 生效态真值(D2):未装配恒 false;
// 装配起后 true;Stop 后 false。正向段镜像 TestMeshLANAssemblyLifecycle
// 的配置形态,只在测试内起停,不留全局态。
func TestMeshLANRunningReflectsAssembly(t *testing.T) {
	t.Cleanup(StopMeshLANAssembly)
	StopMeshLANAssembly() // 归位:防其他用例遗留装配态污染「未装配」前提
	if MeshLANRunning() {
		t.Fatal("未装配时 MeshLANRunning() 应为 false")
	}

	// —— 正向段:镜像 TestMeshLANAssemblyLifecycle 的配置启用形态 ——
	deviceID := func() string { return "dev-lan-running" }
	interval := 15 * time.Millisecond
	beaconPort := pickFreeUDPForAssembly(t)
	// 期望态「关」用显式 false 表达(mesh 块缺失=默认开,装配即起,见
	// TestMeshLANAssemblyUnconfiguredMeshDefaultsOn)。
	restoreOff := swapGlobalMeshConfig(t, &config.MeshConfig{Enable: boolPtr(false)})
	defer restoreOff()
	startMeshLANAssembly(deviceID, interval, beaconPort)

	// 装配器在跑但期望态 false → 生效态仍 false。
	if MeshLANRunning() {
		t.Fatal("总开关显式关时 MeshLANRunning() 应为 false")
	}

	// Mesh 开(镜像该测试的启用形态:空 MeshConfig 即生效开关开)→ 下个
	// 对账周期起 beacon,running 翻真。
	restore := swapGlobalMeshConfig(t, &config.MeshConfig{})
	defer restore()
	waitForMeshLAN(t, true)
	if !MeshLANRunning() {
		t.Fatal("装配起后 MeshLANRunning() 应为 true")
	}

	// 显式 Stop 收摊:生效态归 false(与 beacon 注销同一锁段,读侧必见)。
	StopMeshLANAssembly()
	if MeshLANRunning() {
		t.Fatal("StopMeshLANAssembly 后 MeshLANRunning() 应为 false")
	}
}

// TestMeshLANAssemblyUnconfiguredMeshDefaultsOn 总开关「nil=默认开」的运行面
// 对齐(假绿治理收尾):customer.mesh 整块缺失(Mesh==nil,用户从未触及 mesh 的
// 合法态)时,状态面按默认开报 enable=true(/api/mesh/status 结构体初值 +
// MeshConfig.EffectiveEnabled 的 nil 语义);装配器必须同一口径——起后 beacon
// 真起。此前 meshLANDesired 的 Mesh==nil 早退让全量未配置设备永久停在
// 「enable=true 而 beacon_running=false」(设计稿定义的装配假绿现场本身),
// LAN 发现候选面对它们从未存在。
func TestMeshLANAssemblyUnconfiguredMeshDefaultsOn(t *testing.T) {
	t.Cleanup(StopMeshLANAssembly)
	StopMeshLANAssembly()

	restore := swapGlobalMeshConfig(t, nil) // customer.mesh 整块缺失
	defer restore()

	deviceID := func() string { return "dev-lan-unconfigured" }
	interval := 15 * time.Millisecond
	beaconPort := pickFreeUDPForAssembly(t)
	startMeshLANAssembly(deviceID, interval, beaconPort)

	waitForMeshLAN(t, true)
	if !MeshLANRunning() {
		t.Fatal("mesh 块缺失(默认开)装配起后 MeshLANRunning() 应为 true")
	}

	// 只有显式 false 才关(与 EffectiveEnabled 同口径):下个对账周期收摊。
	restoreOff := swapGlobalMeshConfig(t, &config.MeshConfig{Enable: boolPtr(false)})
	defer restoreOff()
	waitForMeshLAN(t, false)
	if MeshLANRunning() {
		t.Fatal("显式 enable=false 后 MeshLANRunning() 应为 false")
	}
}

// TestAutoPeerLANAddrsPrefersSSHIngress 自动 peer 的可拨地址:beacon 自报
// 的 ssh_port(SSH 入口)优先,carrier 口(addr)兜底——NET-03 验收①真机复现:
// 222.1 是 start 形态 56432 未监听,只拨 carrier 口必败,SSH 入口在 56442。
func TestAutoPeerLANAddrsPrefersSSHIngress(t *testing.T) {
	cases := []struct {
		name string
		ap   lanbeacon.AutoPeer
		want []string
	}{
		{
			name: "SSH 入口优先,carrier 兜底",
			ap:   lanbeacon.AutoPeer{Addr: "172.16.222.1:56432", SSHPort: 56442},
			want: []string{"172.16.222.1:56442", "172.16.222.1:56432"},
		},
		{
			name: "对端未广播 ssh_port 只用 carrier 口",
			ap:   lanbeacon.AutoPeer{Addr: "172.16.222.1:56432"},
			want: []string{"172.16.222.1:56432"},
		},
		{
			name: "两口相同去重",
			ap:   lanbeacon.AutoPeer{Addr: "172.16.222.1:56442", SSHPort: 56442},
			want: []string{"172.16.222.1:56442"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := autoPeerLANAddrs(tc.ap)
			if len(got) != len(tc.want) {
				t.Fatalf("autoPeerLANAddrs() = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("autoPeerLANAddrs()[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}
