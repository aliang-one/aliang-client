package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/app/http/services"
	"aliang.one/nursorgate/common/cache"
	auth "aliang.one/nursorgate/processor/auth"
)

// NET-01 ②:HandleConfirmRebind 的 local 判定——「本机回环且无仪表盘中转」才
// 算属主亲操作;带转发身份(X-Aliang-User-Authorization)的请求走仪表盘中转
// 语义,由 service 按「转发身份==RegisteredUser」判属主。pending 账号本人经
// 仪表盘中转 confirm 必须被拒(403),这是评审坐实的洞。
func newRebindHandlerService(t *testing.T, pendingUser string) *services.AgentService {
	t.Helper()
	t.Setenv("ALIANG_USER_AGENT_RUNTIME", "1") // 本进程即 user-agent,handler 不走代理
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	t.Setenv("ALIANG_CACHE_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	t.Cleanup(auth.ResetAuthPersistenceForTest)
	svc := services.NewAgentService()
	svc.SeedRebindPendingForTest("id:1", pendingUser)
	return svc
}

func postConfirmRebind(h *AgentHandler, remoteAddr, forwardedAuth string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/agent/confirm-rebind", nil)
	req.RemoteAddr = remoteAddr
	if forwardedAuth != "" {
		req.Header.Set(services.AgentForwardedAuthorizationHeader, forwardedAuth)
	}
	h.HandleConfirmRebind(rr, req)
	return rr
}

// 本机回环、无转发 → local=true → 批准。
func TestHandleConfirmRebind_LocalLoopbackApproves(t *testing.T) {
	svc := newRebindHandlerService(t, "id:2")
	h := NewAgentHandler(svc)

	rr := postConfirmRebind(h, "127.0.0.1:55555", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("local confirm status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Data models.AgentStatusResponse `json:"data"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.Data.PendingRebindApproved || resp.Data.PendingRebindUser != "id:2" {
		t.Fatalf("local confirm must approve: approved=%v pending=%q", resp.Data.PendingRebindApproved, resp.Data.PendingRebindUser)
	}
}

// 仪表盘中转 + 转发身份≠属主(pending 账号本人)→ 拒绝 403,pending 不变。
func TestHandleConfirmRebind_ForwardedNonOwnerRefused(t *testing.T) {
	svc := newRebindHandlerService(t, "id:2")
	// 转发身份是 pending 账号本人(id:2):登录态即 id:2。
	if err := auth.SaveUserInfo(&auth.UserInfo{AccessToken: "jwt-attacker", ID: 2, Email: "attacker@example.com"}); err != nil {
		t.Fatalf("SaveUserInfo: %v", err)
	}
	h := NewAgentHandler(svc)

	rr := postConfirmRebind(h, "127.0.0.1:55555", "Bearer jwt-attacker")
	if rr.Code != http.StatusForbidden {
		t.Fatalf("pending account self-confirm via forwarded session must be 403, got %d; body=%s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "owner") {
		t.Fatalf("refusal body should mention owner boundary, got %s", rr.Body.String())
	}
	st := svc.Status()
	if st.PendingRebindApproved {
		t.Fatal("refused confirm must not set approved")
	}
	if st.PendingRebindUser != "id:2" {
		t.Fatalf("refused confirm must keep pending, got %q", st.PendingRebindUser)
	}
}

// 仪表盘中转 + 转发身份==属主(id:1)→ 批准。
func TestHandleConfirmRebind_ForwardedOwnerApproves(t *testing.T) {
	svc := newRebindHandlerService(t, "id:2")
	if err := auth.SaveUserInfo(&auth.UserInfo{AccessToken: "jwt-owner", ID: 1, Email: "owner@example.com"}); err != nil {
		t.Fatalf("SaveUserInfo: %v", err)
	}
	h := NewAgentHandler(svc)

	rr := postConfirmRebind(h, "127.0.0.1:55555", "Bearer jwt-owner")
	if rr.Code != http.StatusOK {
		t.Fatalf("owner confirm via forwarded session status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	if !svc.Status().PendingRebindApproved {
		t.Fatal("owner forwarded confirm must approve")
	}
}
