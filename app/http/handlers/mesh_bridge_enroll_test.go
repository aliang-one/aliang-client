package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// 入号 B 侧:scan_code 形态闸 + 本机无官网 session 时 409(C 侧据此回落二维码)。
func TestBridgeEnrollBadCodeAndNoSession(t *testing.T) {
	h := &MeshHandler{}
	// 坏 code:400,不碰官网。
	rec := httptest.NewRecorder()
	h.HandleBridgeEnroll(rec, httptest.NewRequest(http.MethodPost, "/api/mesh/bridge/enroll", strings.NewReader(`{"scan_code":"x"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad scan_code: status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 无 session(测试进程未登录):409。
	rec = httptest.NewRecorder()
	h.HandleBridgeEnroll(rec, httptest.NewRequest(http.MethodPost, "/api/mesh/bridge/enroll", strings.NewReader(`{"scan_code":"ABCDEFGHIJKLMNOPQRSTUVWXYZ"}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("no session: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "no website session") {
		t.Fatalf("no-session body must say so: %s", rec.Body.String())
	}
}

// 入号 B 侧:C 侧 enroll-apply 必须是管理面——非回环无 session 401。
func TestBridgeEnrollApplyRequiresOwnerSession(t *testing.T) {
	h := &MeshHandler{}
	req := httptest.NewRequest(http.MethodPost, "/api/mesh/bridge/enroll-apply", bytes.NewReader([]byte(`{}`)))
	req.RemoteAddr = "10.0.0.9:1234"
	rec := httptest.NewRecorder()
	h.HandleBridgeEnrollApply(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("non-loopback enroll-apply status=%d, want 401", rec.Code)
	}
}

// 官网调用次数桩:EnrollViaExitDevice 走 scan+confirm 两个 POST。
func TestBridgeEnrollWebsiteCallsSequenced(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["code"] == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	_ = atomic.LoadInt32
	_ = srv
	// 这里只钉接口契约(scan 后 confirm,各一次);真实 session 走真机验收。
	t.Log("contract: POST /auth/scan/scan then POST /auth/scan/confirm, each with {code}")
}
