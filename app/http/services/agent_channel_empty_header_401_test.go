package services

// 空 auth 头的 401 必须进恢复链(2026-12-03 transfer inbox 死循环终案):
// user-agent 进程 auth store 为空时,callAgentServer 带空头发请求,服务端回
// 401 authentication_required。旧逻辑只在「带了头」时才把 401 判成
// agentUserAuthRejectedError,空头发的 401 落成 agentServerStatusError{401}
// ——整条恢复链(转发凭据重试→本地续期→owner 通知)全部短路,transfer
// inbox 每 20-40s 刷一条 401 永不恢复。服务端的 401 就是凭据拒绝,与请求
// 方带没带头无关。

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCallAgentServerEmptyHeader401RetriesWithForwardedCredential(t *testing.T) {
	agentChannelHealthInstance.reset()
	oldWriter := agentChannelAlertWriter
	agentChannelAlertWriter = func(map[string]interface{}) error { return nil }
	t.Cleanup(func() {
		agentChannelAlertWriter = oldWriter
		agentChannelHealthInstance.reset()
	})

	var acceptedHeader atomic.Value
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		// 空头(没带 Authorization)或空值 → 401;只有转发凭据能过。
		if r.Header.Get("Authorization") == "Bearer forwarded-good" {
			acceptedHeader.Store(r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"code":0,"data":{"ok":true}}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"authentication_required"}`))
	}))
	defer srv.Close()

	svc := &AgentService{client: srv.Client()}
	// 场景还原:auth store 空(GetCurrentAuthorizationHeader→"")、转发凭据在。
	svc.storeForwardedCredential("Bearer forwarded-good")
	raw, err := svc.callAgentServerWithAuthorization(http.MethodGet, srv.URL+"/api/transfers/inbox", nil, "")
	if err != nil {
		t.Fatalf("call = %v, want success via forwarded credential", err)
	}
	if len(raw) == 0 {
		t.Fatal("empty response body")
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("upstream calls = %d, want 2 (empty-header 401 then forwarded retry)", got)
	}
	if got := acceptedHeader.Load(); got != "Bearer forwarded-good" {
		t.Fatalf("successful retry used header %v, want forwarded credential", got)
	}
}

func TestCallAgentServerEmptyHeader401IsAuthRejectedWhenNoAlternative(t *testing.T) {
	agentChannelHealthInstance.reset()
	oldWriter := agentChannelAlertWriter
	agentChannelAlertWriter = func(map[string]interface{}) error { return nil }
	t.Cleanup(func() {
		agentChannelAlertWriter = oldWriter
		agentChannelHealthInstance.reset()
	})

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"authentication_required"}`))
	}))
	defer srv.Close()

	oldRefresher := agentChannelRefreshHeader
	agentChannelRefreshHeader = func() (string, error) { return "", errors.New("no session in store") }
	t.Cleanup(func() { agentChannelRefreshHeader = oldRefresher })

	svc := &AgentService{client: srv.Client()}
	// 无转发凭据、续期失败:401 必须以 authRejected 形态暴露(进恢复链),
	// 不得落成普通 status error。
	_, err := svc.callAgentServerWithAuthorization(http.MethodGet, srv.URL, nil, "")
	var rejected agentUserAuthRejectedError
	if !errors.As(err, &rejected) {
		t.Fatalf("err = %T(%v), want agentUserAuthRejectedError", err, err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("upstream calls = %d, want 1 (no alternative credential to retry)", got)
	}
}
