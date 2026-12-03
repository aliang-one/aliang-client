package services

import (
	"errors"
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

// IPC 不可达 / core 拒绝 → 返回错误(调用方只 Warn,不阻塞 boot)。
func TestRequestCoreAuthSyncBootFailures(t *testing.T) {
	orig := newCoreAuthSyncClient
	t.Cleanup(func() { newCoreAuthSyncClient = orig })

	newCoreAuthSyncClient = func() (coreAuthSyncSender, error) { return nil, errors.New("dial: no such file") }
	if err := (&AgentService{}).requestCoreAuthSyncBoot(); err == nil {
		t.Fatal("ipc unreachable must surface an error")
	}

	newCoreAuthSyncClient = func() (coreAuthSyncSender, error) {
		return &stubSyncClient{resp: &ipc.Response{OK: false, Error: "boom"}}, nil
	}
	if err := (&AgentService{}).requestCoreAuthSyncBoot(); err == nil {
		t.Fatal("core rejection must surface an error")
	}
}
