package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	services "aliang.one/nursorgate/app/http/services"
)

// HandlePeerTransferFile(Phase 3 统一互传入口)的本地形状预检:
// 「二选一、缺省侧=本机」契约在本地拦——both/neither 都直接 400,不烧一次
// 到云端的网络往返;source_path 必填同拦。授权/掩蔽/能力位全在服务端。
func TestHandlePeerTransferFileRequiresExactlyOneEndpoint(t *testing.T) {
	t.Setenv(services.AgentRuntimeEnv, "1") // proxyIfNeeded 直通(见 agent_ai_mcp_handler_test 头注)
	h := NewAgentHandler(nil)

	post := func(body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/agent/peer/transfer-file", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:55555"
		h.HandlePeerTransferFile(rr, req)
		return rr
	}

	if rr := post(`{"source_device_id":"a","target_device_id":"b","source_path":"/x"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("both endpoints set must 400, got %d body=%.200s", rr.Code, rr.Body.String())
	}
	if rr := post(`{"source_path":"/x"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("neither endpoint set must 400, got %d body=%.200s", rr.Code, rr.Body.String())
	}
	if rr := post(`{"target_device_id":"b"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("missing source_path must 400, got %d body=%.200s", rr.Code, rr.Body.String())
	}
	if rr := post(`{not-json}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("bad json must 400, got %d", rr.Code)
	}
}
