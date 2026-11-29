package services

// session.history 防重发去重的行为锁（2026-11-30 聊天重复修复）。
//
// 对应 agent_ai_history_dedupe.go 的两道闸：
//  ① 同 messageID 重发 → 吞（journal appendMsg 幂等同口径）；
//  ② 回合路径的相邻同文 → 吞；steer 路径不启用②（连发同文插话是合法模式）。
//
// 因果证明对标 agent_ai_message_identity_test.go：那里锁「不同 id 各落一行」，
// 这里锁「重发帧不再落第二份」。

import (
	"testing"
	"time"
)

func TestAppendUserHistoryDedupesSameMessageID(t *testing.T) {
	m := newAgentAIManager()
	session := &agentAISession{id: "s-dup-id", projectPath: t.TempDir(), provider: "agentcore"}
	m.registerAISessionLocked(session)

	m.mu.Lock()
	first := appendUserHistoryLocked(session, agentAIMessage{Role: "user", MessageID: "m-1", Content: "第一问", CreatedAt: time.Now().UTC()})
	// 换个时间戳/同 id 重发：仍必须吞（幂等不看 CreatedAt）。
	replay := appendUserHistoryLocked(session, agentAIMessage{Role: "user", MessageID: "m-1", Content: "第一问", CreatedAt: time.Now().UTC().Add(time.Second)})
	m.mu.Unlock()

	if !first {
		t.Fatal("首条必须落史")
	}
	if replay {
		t.Fatal("同 message_id 重发必须被吞")
	}
	if n := len(session.history); n != 1 {
		t.Fatalf("history = %d 条, want 1（重发不落第二份）", n)
	}
}

func TestAppendUserHistoryCollapsesAdjacentSameContent(t *testing.T) {
	m := newAgentAIManager()
	session := &agentAISession{id: "s-dup-text", projectPath: t.TempDir(), provider: "agentcore"}
	m.registerAISessionLocked(session)

	m.mu.Lock()
	// 双击发送的重发帧：id 不同（客户端重发常换 id / 缺 id 被铸造），内容相同。
	appendUserHistoryLocked(session, agentAIMessage{Role: "user", MessageID: "m-a", Content: "重复消息", CreatedAt: time.Now().UTC()})
	collapsed := appendUserHistoryLocked(session, agentAIMessage{Role: "user", MessageID: "m-b", Content: "重复消息", CreatedAt: time.Now().UTC()})
	m.mu.Unlock()

	if collapsed {
		t.Fatal("相邻同文的重发帧必须被吞")
	}
	if n := len(session.history); n != 1 {
		t.Fatalf("history = %d 条, want 1", n)
	}

	// assistant 行隔开后，同文 user 再发是新的合法回合——不再吞。
	m.mu.Lock()
	session.history = append(session.history, agentAIMessage{Role: "assistant", MessageID: "assistant_m-a", Content: "回复"})
	ok := appendUserHistoryLocked(session, agentAIMessage{Role: "user", MessageID: "m-c", Content: "重复消息", CreatedAt: time.Now().UTC()})
	m.mu.Unlock()
	if !ok {
		t.Fatal("assistant 隔开后的同文新回合必须放行")
	}
	if n := len(session.history); n != 3 {
		t.Fatalf("history = %d 条, want 3", n)
	}
}

func TestAppendSteerHistoryKeepsConsecutiveSameContent(t *testing.T) {
	m := newAgentAIManager()
	session := &agentAISession{id: "s-steer-dup", projectPath: t.TempDir(), provider: "agentcore"}
	m.registerAISessionLocked(session)

	m.mu.Lock()
	// 「继续」连发两针：合法插话模式，必须两针都落史（不折叠相邻同文）。
	appendSteerHistoryLocked(session, agentAIMessage{Role: "user", MessageID: "st-1", Content: "继续", CreatedAt: time.Now().UTC()})
	kept := appendSteerHistoryLocked(session, agentAIMessage{Role: "user", MessageID: "st-2", Content: "继续", CreatedAt: time.Now().UTC()})
	m.mu.Unlock()

	if !kept {
		t.Fatal("steer 相邻同文必须放行（静默丢插话是事故）")
	}
	if n := len(session.history); n != 2 {
		t.Fatalf("history = %d 条, want 2", n)
	}

	// 同 messageID 的插话重发仍要吞（①号闸对 steer 照常生效）。
	m.mu.Lock()
	replay := appendSteerHistoryLocked(session, agentAIMessage{Role: "user", MessageID: "st-2", Content: "继续", CreatedAt: time.Now().UTC()})
	m.mu.Unlock()
	if replay {
		t.Fatal("同 message_id 的插话重发必须被吞")
	}
	if n := len(session.history); n != 2 {
		t.Fatalf("history = %d 条, want 2", n)
	}
}

// TestRunUserMessageDedupesReplayedTurn 端到端锁 runUserMessage 的吞帧行为：
// 同 id 同文的第二回合不追加历史，但回合照常起跑（幂等吸收不拒回合）。
func TestRunUserMessageDedupesReplayedTurn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home) // 无 pid record → 走 spawn 路径（测试环境必然 spawn 失败）

	m := newAgentAIManager()
	session := &agentAISession{
		id: "sess-dup", projectPath: t.TempDir(), provider: "claude",
		resumeSessionID: "sess-1", mode: "vibe",
	}
	m.registerAISessionLocked(session)
	emitter := m.runEmitter(agentAIRun{runID: "run-1", sessionID: "sess-dup", messageID: "m-1"}, func(any) error { return nil })

	if err := m.runUserMessage(session, "run-1", "m-1", "手机消息", "claude", nil, nil, emitter, nil); err != nil {
		t.Fatalf("runUserMessage error = %v", err)
	}
	// 等首轮把 cancel 挂上（runUserMessage 在锁内同步置位）。
	m.mu.Lock()
	n1 := len(session.history)
	busy := session.cancel != nil
	m.mu.Unlock()
	if n1 != 1 {
		t.Fatalf("首轮 history = %d 条, want 1", n1)
	}
	if !busy {
		t.Fatal("首轮应处于 running（测试环境 spawn 失败前的窗口）")
	}

	// 重发帧：同 runSeq 活跃期单跑守卫先拒（ai.error），历史不变。
	emitter2 := m.runEmitter(agentAIRun{runID: "run-2", sessionID: "sess-dup", messageID: "m-1"}, func(any) error { return nil })
	_ = m.runUserMessage(session, "run-2", "m-1", "手机消息", "claude", nil, nil, emitter2, nil)
	m.mu.Lock()
	n2 := len(session.history)
	m.mu.Unlock()
	if n2 != 1 {
		t.Fatalf("重发回合后 history = %d 条, want 1（活跃期拒绝不落史）", n2)
	}

	// 回合结束后（clearRunning 复位）的重发：去重闸吸收，仍不落第二份。
	m.mu.Lock()
	session.cancel = nil
	session.runSeq++ // 模拟旧 runSeq 失效，clearRunning 已跑过的状态
	m.mu.Unlock()
	emitter3 := m.runEmitter(agentAIRun{runID: "run-3", sessionID: "sess-dup", messageID: "m-1"}, func(any) error { return nil })
	if err := m.runUserMessage(session, "run-3", "m-1", "手机消息", "claude", nil, nil, emitter3, nil); err != nil {
		t.Fatalf("idle 重发回合 error = %v", err)
	}
	m.mu.Lock()
	n3 := len(session.history)
	m.mu.Unlock()
	if n3 != 1 {
		t.Fatalf("idle 重发后 history = %d 条, want 1（防重发去重未生效）", n3)
	}
}
