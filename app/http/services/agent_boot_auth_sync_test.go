package services

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"aliang.one/nursorgate/internal/ipc"
)

type stubSyncClient struct {
	calls  int
	action string
	resp   *ipc.Response
	err    error
}

func (c *stubSyncClient) Send(action string, _ interface{}) (*ipc.Response, error) {
	c.calls++
	c.action = action
	return c.resp, c.err
}
func (c *stubSyncClient) Close() error { return nil }

// core 应答 OK → 返回 nil,且 action 是 sync_agent_auth、reason=agent_boot。
func TestRequestCoreAuthSyncBootOK(t *testing.T) {
	stub := &stubSyncClient{resp: &ipc.Response{OK: true}}
	orig := newCoreAuthSyncClient
	newCoreAuthSyncClient = func() (coreAuthSyncSender, error) { return stub, nil }
	t.Cleanup(func() { newCoreAuthSyncClient = orig })

	svc := &AgentService{}
	if err := svc.requestCoreAuthSyncBoot(); err != nil {
		t.Fatalf("requestCoreAuthSyncBoot: %v", err)
	}
	if stub.calls != 1 || stub.action != ipc.ActionSyncAgentAuth {
		t.Fatalf("expected one sync_agent_auth call, got calls=%d action=%q", stub.calls, stub.action)
	}
}

// core 没登录态 → handleSyncAgentAuth 返回 skipped(OK=true),这里也应是 nil:
// 「没东西可推」不是错误,boot fallback 保持原有 no_user_authorization 语义。
func TestRequestCoreAuthBootCoreSkippedIsNotError(t *testing.T) {
	stub := &stubSyncClient{resp: &ipc.Response{OK: true}}
	orig := newCoreAuthSyncClient
	newCoreAuthSyncClient = func() (coreAuthSyncSender, error) { return stub, nil }
	t.Cleanup(func() { newCoreAuthSyncClient = orig })
	if err := (&AgentService{}).requestCoreAuthSyncBoot(); err != nil {
		t.Fatalf("skipped must be nil error, got %v", err)
	}
}

// IPC 不可达(start 形态无 socket)→ 回落 HTTP:owner 不可达时才报错。
func TestRequestCoreAuthSyncBootFallsBackToHTTP(t *testing.T) {
	orig := newCoreAuthSyncClient
	newCoreAuthSyncClient = func() (coreAuthSyncSender, error) { return nil, errors.New("dial: no such file") }
	t.Cleanup(func() { newCoreAuthSyncClient = orig })

	// owner 指向死端口 → 两条路径都失败,返回错误(调用方只 Warn)。
	t.Setenv(SessionOwnerAddrEnv, "http://127.0.0.1:1")
	if err := (&AgentService{}).requestCoreAuthSyncBoot(); err == nil {
		t.Fatal("both paths down must surface an error")
	}

	// owner 指向 stub HTTP(200) → 回落成功。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/sync-user-agent" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"synced":true}}`))
	}))
	defer srv.Close()
	t.Setenv(SessionOwnerAddrEnv, srv.URL)
	if err := (&AgentService{}).requestCoreAuthSyncBoot(); err != nil {
		t.Fatalf("http fallback must succeed: %v", err)
	}
}

// core 拒绝(IPC OK=false)→ 返回错误,不再回落(IPC 通了就是 core 的答复)。
func TestRequestCoreAuthSyncBootCoreReject(t *testing.T) {
	orig := newCoreAuthSyncClient
	newCoreAuthSyncClient = func() (coreAuthSyncSender, error) {
		return &stubSyncClient{resp: &ipc.Response{OK: false, Error: "boom"}}, nil
	}
	t.Cleanup(func() { newCoreAuthSyncClient = orig })
	if err := (&AgentService{}).requestCoreAuthSyncBoot(); err == nil {
		t.Fatal("core rejection must surface an error")
	}
}
