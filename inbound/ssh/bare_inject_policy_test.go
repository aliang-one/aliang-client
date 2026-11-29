// bare_inject_policy_test.go — bare direct-tcpip 目标 ACL(NET-01 ①的相邻缺口):
// mesh-exit 侧 2026-11-24 审计已把「转发端代拨本机回环」的字面量与 localhost
// 在 Accept 前封死(mesh_inject.go),bare 形态却漏封——bare 的 direct-tcpip 通道
// Accept 前无任何目标校验,injectBareStream 后 handler 对回环目标走
// RouteDirect=网关代拨,56431/56433 看到的来源是 127.0.0.1,击穿 295c0031
// 「回环即信任」的管理面边界。本文件镜像 mesh 侧既有测试风格:
//   - 字面量(127.0.0.0/8、::1、localhost、链路本地、未指定)在 Accept 前拒绝;
//   - 能解析到回环的域名由 injectBareStream 第二道闸拒绝(Accept 已过,
//     以「不进管线」观测);
//   - 公网与局域网目标不受影响。
package ssh

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	M "aliang.one/nursorgate/inbound/tun/metadata"
	"aliang.one/nursorgate/processor/config"

	gossh "golang.org/x/crypto/ssh"
)

func TestBareDirectTCPIPDestinationPolicy(t *testing.T) {
	// 每个子用例独立通道:被拒用例不消费,若共用会串读到上一用例的 Metadata
	// (bare 注入异步,Accept 后才进管线)。curMetaCh 由闭包读取,子用例串行赋值。
	var curMetaCh chan *M.Metadata
	swapTCPHandler(t, func(ctx context.Context, conn net.Conn, md *M.Metadata) error {
		if curMetaCh != nil {
			curMetaCh <- md
		}
		return nil
	})

	cases := []struct {
		name       string
		host       string
		port       uint32
		wantAccept bool
	}{
		{"AI base-URL 形态(127.0.0.1:56432)放行——与 mesh 同一放行面", "127.0.0.1", config.DefaultHTTPProxyPort, true},
		{"AI base-URL 形态(localhost:56432)放行", "localhost", config.DefaultHTTPProxyPort, true},
		{"IPv6 回环的 AI base-URL 形态放行", "::1", config.DefaultHTTPProxyPort, true},
		{"回环管理 API(127.0.0.1:56431)被拒", "127.0.0.1", 56431, false},
		{"回环 agent runtime(127.0.0.1:56433)被拒", "127.0.0.1", 56433, false},
		{"回环任意其它端口被拒", "127.0.0.1", 9, false},
		{"127.0.0.0/8 非首地址被拒", "127.0.0.2", 56431, false},
		{"localhost 的非 56432 端口被拒", "localhost", 56431, false},
		{"IPv6 回环其它端口被拒", "::1", 56431, false},
		{"IPv4-mapped 回环其它端口被拒", "::ffff:127.0.0.1", 56431, false},
		{"链路本地(元数据服务等)被拒", "169.254.169.254", 80, false},
		{"未指定地址被拒", "0.0.0.0", 80, false},
		{"公网 IP 放行", "8.8.8.8", 443, true},
		{"局域网目标放行", "192.168.1.5", 80, true},
		// 域名目标:Accept 由第一道字面量闸放行(非回环字面量);能否进管线取决于
		// 第二道闸的解析结果——沙箱无外网 DNS,解析失败即不进管线(与拨不通同
		// 义),故本用例只断言「Accept 前放行」,不要求注入。
		{"公网域名 Accept 前放行(解析交第二道闸)", "example.com", 443, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			metaCh := make(chan *M.Metadata, 1)
			curMetaCh = metaCh
			t.Cleanup(func() { curMetaCh = nil })
			s := NewServer(RunConfig{}, "")
			extra := gossh.Marshal(directTCPIPMsg{Addr: tc.host, Port: tc.port, OriginAddr: "10.255.255.1", OriginPort: 0})
			nc := &fakeNewChannel{chType: channelDirectTCPIP, extra: extra}
			driveServeChannels(t, s, bareTestPerms(), nc)

			if !tc.wantAccept {
				if !nc.rejected || nc.accepted {
					t.Fatal("disallowed target must be rejected before Accept")
				}
				if nc.reason != gossh.Prohibited {
					t.Fatalf("reject reason = %v, want %v", nc.reason, gossh.Prohibited)
				}
				if !strings.Contains(nc.message, "target not allowed") {
					t.Fatalf("reject message %q must say target not allowed", nc.message)
				}
				select {
				case <-metaCh:
					t.Fatal("disallowed target must never reach the pipeline")
				default:
				}
				return
			}
			if nc.rejected || !nc.accepted {
				t.Fatalf("allowed target must be accepted, rejected=%v msg=%q", nc.rejected, nc.message)
			}
			if tc.host == "example.com" {
				// 见上:域名解析环境相关(沙箱无外网 DNS 解析失败即不进管线),
				// 此处只钉 Accept 前放行。但必须等注入协程收尾再返回:
				// injectBareStream 异步解析域名,可 listen 环境下几十毫秒即解析
				// 成功并调全局管线 handler——若此时子用例已返回、handler 已被
				// 下一个用例换掉,这条迟到的流会污染别人的 metaCh(独立复验坐实:
				// TestBareDirectTCPIPRejectsHostnameResolvingToLoopback 全包跑
				// 时正是被这里泄漏的 example.com:443 打 FAIL)。收尾信号取
				// acceptEnd 的 EOF:injectBareStream 退出时 defer ch.Close() 关
				// 服务端侧管道,客户端侧即读到 EOF——解析成功与否都会走到。
				waitAcceptedChannelClosed(t, nc)
				return
			}
			md := waitInjected(t, metaCh)
			if md.HostName != tc.host || md.DstPort != uint16(tc.port) {
				t.Fatalf("injected target = %s:%d, want %s:%d", md.HostName, md.DstPort, tc.host, tc.port)
			}
		})
	}
}

// TestBareDirectTCPIPRejectsHostnameResolvingToLoopback 钉住第二道闸:
// 「localhost」的等价域名(本测试用 127.0.0.1 的 nip.io 形态,沙箱无外网 DNS
// 时退化为解析失败同样不进管线)在 injectBareStream 解析后拒绝,不进管线。
// 用 localhost 本身作样本:它既是字面量闸的放行例外(仅 56432),也是第二道闸
// 必须拦截的「解析到回环」样本——端口 56431 即被字面量闸拦下,这里改用
// 第二道闸专属路径:fakeNewChannel 接受后直接调 injectBareStream。
func TestBareDirectTCPIPRejectsHostnameResolvingToLoopback(t *testing.T) {
	metaCh := make(chan *M.Metadata, 1)
	swapTCPHandler(t, func(ctx context.Context, conn net.Conn, md *M.Metadata) error {
		metaCh <- md
		return nil
	})

	// 直接驱动 injectBareStream(Accept 已过,模拟仅第二道闸在场的路径):
	// 目标 localhost:56431 解析到回环 → 必须拒绝、不进管线。
	server, client := net.Pipe()
	defer func() { _ = client.Close() }()
	payload := gossh.Marshal(directTCPIPMsg{Addr: "localhost", Port: 56431, OriginAddr: "10.255.255.1", OriginPort: 0})
	done := make(chan struct{})
	go func() {
		defer close(done)
		injectBareStream(context.Background(), &pipeChannel{Conn: server}, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 40001}, payload)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("injectBareStream must return promptly after refusing a loopback-resolving hostname")
	}
	select {
	case <-metaCh:
		t.Fatal("hostname resolving to loopback must never reach the pipeline")
	case <-time.After(300 * time.Millisecond):
	}
}

// bareTestPerms 构造 bare form 的认证 Permissions。
func bareTestPerms() *gossh.Permissions {
	return &gossh.Permissions{Extensions: map[string]string{extIngressForm: FormBare}}
}

// waitAcceptedChannelClosed 等已 Accept 通道的注入协程收尾:injectBareStream
// 退出时 defer ch.Close() 关服务端侧管道,driveServeChannels 替身的客户端侧
// (acceptEnd)随之读到 EOF。用在「不关心是否进管线、只钉 Accept 前放行」
// 的用例返回之前——把异步注入协程钉在本用例生命周期内,避免它迟到的
// 全局 handler 调用泄漏到后续用例(用例间状态污染)。
func waitAcceptedChannelClosed(t *testing.T, nc *fakeNewChannel) {
	t.Helper()
	if nc.acceptEnd == nil {
		t.Fatal("accepted fake channel must have a client-side pipe end")
	}
	_ = nc.acceptEnd.SetReadDeadline(time.Now().Add(bareInjectedHostVetTimeout + 2*time.Second))
	buf := make([]byte, 1)
	for {
		if _, err := nc.acceptEnd.Read(buf); err != nil {
			return // EOF/ErrClosedPipe:注入协程已退出并关通道
		}
	}
}
