// transfer_proxy_route_removed_test.go — 死代理腿拆除护栏(Phase 0 止血)的
// 56433 侧:与 core 侧 routes.go 同构双注册已随端点退役一并移除,两侧必须
// 同时保持「不存在」。详见 routes 包同名测试的完整注释。
package agentruntime

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTransferProxyRouteRemovedAgentRuntime(t *testing.T) {
	mux := http.NewServeMux()
	registerAgentRoutes(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/agent/transfers", nil)
	req.RemoteAddr = "127.0.0.1:55555"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST /api/agent/transfers must be gone (404), got %d body=%s",
			rec.Code, rec.Body.String())
	}
}
