package services

import (
	"net/http"
	"net/http/httptest"
	"strings"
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

// spec §10.3:byo_surface 非空(managed 配置但某处留有用户自有条目)不设闸——
// purge 只清平台托管数据,与用户自有部署无关。
func TestOpenVikingPurgeGateByoDetectedDoesNotBlock(t *testing.T) {
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "managed"})
	openVikingResetWiringStateForTest()
	t.Cleanup(openVikingResetWiringStateForTest)
	openVikingRecordAttempt(openVikingResultBYO, openVikingBYORegistry, "", time.Now())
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

// 2026-12-06 基址回归钉(批次 1 spec §5.7 必修):purge 与 credential 同在
// PhoneServer 的 agent 面,原样合并隐私分支时拨的是 APIBaseURL(官网 Go 后端没有
// 该路由),删除按钮必 404。错误信息须指向 agent_server。
func TestOpenVikingPurgeDialsAgentServerNotAPIServer(t *testing.T) {
	old := config.GetGlobalConfig()
	config.SetGlobalConfig(&config.Config{
		Core: &config.CoreConfig{
			APIServer:   "https://backend.example.invalid",     // 被打到这里=回归
			AgentServer: "https://agentserver.example.invalid", // 拨不出去=真值在错误信息里
		},
	})
	t.Cleanup(func() { config.SetGlobalConfig(old) })

	err := openvikingPurgeRemote()
	if err == nil {
		t.Fatal("不可达端点必须返回错误")
	}
	if strings.Contains(err.Error(), "backend.example.invalid") {
		t.Fatalf("purge 调用不得拨 api_server(官网后端无此路由): %v", err)
	}
	if !strings.Contains(err.Error(), "agentserver.example.invalid") {
		t.Fatalf("purge 调用应拨 agent_server: %v", err)
	}
}
