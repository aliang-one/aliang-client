package services

import "testing"

// TestShutdownInflightRuns agent 退出前收尾在途回合(RUN-01):挂 guard 的
// 会话被 kill 并写原因,无 guard 的会话不受影响;重复调不重复结算
// (killOnce)。
func TestShutdownInflightRuns(t *testing.T) {
	m, _, guard, _ := newGuardTestManager(t)
	// 无 guard 的会话(从未起跑/已结束)不应被计入
	m.sessions["idle-session"] = &agentAISession{id: "idle-session"}

	if n := m.shutdownInflightRuns("agent_shutdown"); n != 1 {
		t.Fatalf("shutdownInflightRuns() = %d, want 1(只有挂 guard 的会话)", n)
	}
	if reason := guard.activity.killReasonOr(""); reason != "agent_shutdown" {
		t.Fatalf("killReason = %q, want agent_shutdown", reason)
	}

	// 幂等:killOnce 保证第二次不重复结算(计数仍为 1,kill 不再触发)
	if n := m.shutdownInflightRuns("agent_shutdown"); n != 1 {
		t.Fatalf("second call = %d, want 1", n)
	}
	if reason := guard.activity.killReasonOr(""); reason != "agent_shutdown" {
		t.Fatalf("killReason 被二次覆写为 %q", reason)
	}
}

// TestShutdownInflightRunsEmpty 没有在途回合时返回 0,不 panic。
func TestShutdownInflightRunsEmpty(t *testing.T) {
	m := newAgentAIManager()
	if n := m.shutdownInflightRuns("agent_shutdown"); n != 0 {
		t.Fatalf("empty manager = %d, want 0", n)
	}
	if n := (*agentAIManager)(nil).shutdownInflightRuns("agent_shutdown"); n != 0 {
		t.Fatalf("nil manager = %d, want 0", n)
	}
}
