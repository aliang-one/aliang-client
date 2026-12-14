package services

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"aliang.one/nursorgate/processor/config"
)

// 云端 purge 客户端契约(spec §7):头两级回落+设备 ID;非 200 透传;超时本地合成 504。
func TestOpenVikingPurgeCallSendsAuthAndDeviceHeaders(t *testing.T) {
	var gotAuth, gotDevice string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/openviking/purge" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		gotDevice = r.Header.Get("X-Aliang-Device-ID")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"purged":true}`))
	}))
	defer srv.Close()

	err := openvikingPurgeCall(srv.URL, "Bearer tok123", "dev-1")
	if err != nil {
		t.Fatalf("expect nil, got %v", err)
	}
	if gotAuth != "Bearer tok123" || gotDevice != "dev-1" {
		t.Fatalf("headers missing: auth=%q device=%q", gotAuth, gotDevice)
	}
}

func TestOpenVikingPurgeCallPassthroughNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "openviking unreachable", http.StatusBadGateway)
	}))
	defer srv.Close()

	err := openvikingPurgeCall(srv.URL, "Bearer t", "d")
	pe, ok := err.(*OpenVikingPurgeStatusError)
	if !ok {
		t.Fatalf("expect *OpenVikingPurgeStatusError, got %T %v", err, err)
	}
	if pe.Status != http.StatusBadGateway || pe.Text == "" {
		t.Fatalf("status=%d text=%q", pe.Status, pe.Text)
	}
}

func TestOpenVikingPurgeCallTimeoutSynthesizes504(t *testing.T) {
	old := openvikingPurgeTimeout
	openvikingPurgeTimeout = 50 * time.Millisecond
	t.Cleanup(func() { openvikingPurgeTimeout = old })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	err := openvikingPurgeCall(srv.URL, "", "")
	pe, ok := err.(*OpenVikingPurgeStatusError)
	if !ok || pe.Status != http.StatusGatewayTimeout {
		t.Fatalf("expect 504 synthesized, got %T %v", err, err)
	}
}

// 空响应体失败:Text 兜底非空(dialog 要显原因)。
func TestOpenVikingPurgeCallEmptyBodyError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	err := openvikingPurgeCall(srv.URL, "", "")
	pe, ok := err.(*OpenVikingPurgeStatusError)
	if !ok || pe.Status != http.StatusNotFound || pe.Text == "" {
		t.Fatalf("expect non-empty text, got %#v", pe)
	}
}

// OpenVikingPurge 门禁(spec §6.3 评审修):仅 BYO 激活态 400;关闭态放行。
func TestOpenVikingPurgeGateBYOActiveOnly(t *testing.T) {
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo"})
	called := false
	old := openvikingPurgeRemoteImpl
	openvikingPurgeRemoteImpl = func() error { called = true; return nil }
	t.Cleanup(func() { openvikingPurgeRemoteImpl = old })

	err := GetSharedAgentService().OpenVikingPurge()
	pe, ok := err.(*OpenVikingPurgeStatusError)
	if !ok || pe.Status != http.StatusBadRequest || pe.Text != "byo_not_supported" {
		t.Fatalf("expect 400 byo_not_supported, got %T %v", err, err)
	}
	if called {
		t.Fatal("BYO active must not reach remote")
	}
}

func TestOpenVikingPurgeGateOffStatePasses(t *testing.T) {
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false), Mode: "byo"}) // 关态保留 byo 模式
	called := false
	old := openvikingPurgeRemoteImpl
	openvikingPurgeRemoteImpl = func() error { called = true; return nil }
	t.Cleanup(func() { openvikingPurgeRemoteImpl = old })

	if err := GetSharedAgentService().OpenVikingPurge(); err != nil {
		t.Fatalf("off state must pass gate, got %v", err)
	}
	if !called {
		t.Fatal("off state must reach remote")
	}
}

func TestOpenVikingPurgeGateManagedPasses(t *testing.T) {
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "managed"})
	old := openvikingPurgeRemoteImpl
	openvikingPurgeRemoteImpl = func() error { return nil }
	t.Cleanup(func() { openvikingPurgeRemoteImpl = old })
	if err := GetSharedAgentService().OpenVikingPurge(); err != nil {
		t.Fatalf("managed must pass, got %v", err)
	}
}

// spec §10.3:byo_detected(managed 配置但注册表留有用户自有条目)不设闸——
// purge 只清平台托管数据,与用户自有部署无关。
func TestOpenVikingPurgeGateByoDetectedDoesNotBlock(t *testing.T) {
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "managed"})
	openVikingByoDetected.Store(true)
	t.Cleanup(func() { openVikingByoDetected.Store(false) })
	old := openvikingPurgeRemoteImpl
	called := false
	openvikingPurgeRemoteImpl = func() error { called = true; return nil }
	t.Cleanup(func() { openvikingPurgeRemoteImpl = old })
	if err := GetSharedAgentService().OpenVikingPurge(); err != nil {
		t.Fatalf("byo_detected must not gate, got %v", err)
	}
	if !called {
		t.Fatal("byo_detected must reach remote")
	}
}
