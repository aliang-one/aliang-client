package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	services "aliang.one/nursorgate/app/http/services"
)

// HandlePeerGrants(Phase 2 互传语义统一)形状预检:PUT scopes 空数组本地 400
// (服务端 zod min(1),不烧网络往返);caller_device_id 必填;DELETE 必须带 caller;
// 非 GET/PUT/DELETE 真实 405。
func TestHandlePeerGrantsShapeValidation(t *testing.T) {
	t.Setenv(services.AgentRuntimeEnv, "1") // proxyIfNeeded 直通(见 agent_ai_mcp_handler_test 头注)
	h := NewAgentHandler(nil)

	do := func(method, target, body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:55555"
		h.HandlePeerGrants(rr, req)
		return rr
	}

	if rr := do(http.MethodPut, "/api/agent/peer/grants", `{"caller_device_id":"a","scopes":[]}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("empty scopes must 400, got %d", rr.Code)
	}
	if rr := do(http.MethodPut, "/api/agent/peer/grants", `{"scopes":["exec"]}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("missing caller must 400, got %d", rr.Code)
	}
	if rr := do(http.MethodDelete, "/api/agent/peer/grants", ``); rr.Code != http.StatusBadRequest {
		t.Fatalf("DELETE without caller query must 400, got %d", rr.Code)
	}
	if rr := do(http.MethodPatch, "/api/agent/peer/grants", `{}`); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PATCH must be real 405, got %d", rr.Code)
	}
}
