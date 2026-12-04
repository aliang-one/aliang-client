package tcp

import (
	"context"
	"errors"
	"net"
	"testing"

	meshproxy "aliang.one/nursorgate/outbound/proxy/mesh"
)

// resetMeshRelayForTest 测试隔离:两个包级存储清空,注入缝归零。
func resetMeshRelayForTest(t *testing.T) {
	t.Helper()
	SetMeshTransportDialSource(nil)
	if err := SetMeshRelayConfig("", ""); err != nil {
		t.Fatalf("clear relay config: %v", err)
	}
	t.Cleanup(func() {
		SetMeshTransportDialSource(nil)
		_ = SetMeshRelayConfig("", "")
	})
}

// TestSetMeshRelayConfigValidation core 进程的 relay 配置校验:合法 https
// 与回环 http 放行,非法 scheme/带 userinfo 拒绝,空 URL 清除后缝为空。
func TestSetMeshRelayConfigValidation(t *testing.T) {
	resetMeshRelayForTest(t)

	if err := SetMeshRelayConfig("https://tunnel.example.com", "tok"); err != nil {
		t.Fatalf("valid https: %v", err)
	}
	if !MeshTransportWired() {
		t.Fatal("配置后 MeshTransportWired() = false, want true")
	}

	if err := SetMeshRelayConfig("http://127.0.0.1:8000", "tok"); err != nil {
		t.Fatalf("loopback http 应放行: %v", err)
	}

	for _, bad := range []string{"ftp://x.example.com", "https://user:pw@x.example.com", "not a url", "https://x.example.com#frag"} {
		if err := SetMeshRelayConfig(bad, ""); err == nil {
			t.Fatalf("SetMeshRelayConfig(%q) error = nil, want rejected", bad)
		}
	}

	if err := SetMeshRelayConfig("", ""); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if MeshTransportWired() {
		t.Fatal("清除后 MeshTransportWired() = true, want false")
	}
}

// TestMeshTransportDialSourcePrefersInjected 注入缝优先于包级配置:agent
// 进程有隧道,走 Manager.dialMeshEndpoint;core 进程无注入缝才用包级配置。
func TestMeshTransportDialSourcePrefersInjected(t *testing.T) {
	resetMeshRelayForTest(t)

	if err := SetMeshRelayConfig("https://tunnel.example.com", "tok"); err != nil {
		t.Fatalf("relay config: %v", err)
	}
	injected := func(context.Context, string) (net.Conn, error) { return nil, errors.New("injected") }
	SetMeshTransportDialSource(func() meshproxy.PikoDialFunc { return injected })

	got := meshTransportDialFromSource()
	if got == nil {
		t.Fatal("注入缝存在时 dial = nil")
	}
	if _, err := got(context.Background(), "dev-x.mesh"); err == nil || err.Error() != "injected" {
		t.Fatalf("应走注入缝, got err = %v", err)
	}
}

// TestDialPikoRelayNilURL 直接调拨号器的软失败契约:proxy url 未配置时
// 返回 ErrRelayUnavailable(不 panic,不尝试拨号)。
func TestDialPikoRelayNilURL(t *testing.T) {
	if _, err := meshproxy.DialPikoRelay(context.Background(), nil, "tok", "dev-x.mesh"); !errors.Is(err, meshproxy.ErrRelayUnavailable) {
		t.Fatalf("err = %v, want ErrRelayUnavailable", err)
	}
}
