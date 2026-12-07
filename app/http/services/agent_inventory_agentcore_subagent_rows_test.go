package services

// journal 子agent行读侧测试（spec subagent-panel §二）：kind=subagent
// start/finish 行组装成 Subagents[]，tool 行 subagent_task_id 归组不进主转录。

import (
	"encoding/json"
	"strings"
	"testing"

	"aliang.one/nursorgate/app/http/models"
)

// writeSubagentRowsFixture 造一个含两轮各派一个子agent的 journal：
// user → start A → tool A1 → start B → tool B1 → tool A2 → finish A → finish B → assistant。
func writeSubagentRowsFixture(t *testing.T, sessionID string) string {
	t.Helper()
	return writeCoreJournalRawFixture(t, sessionID,
		`{"kind":"session","session_id":"`+sessionID+`","project_path":"/tmp/p","model":"m","created_at":"2026-11-07T01:00:00Z"}`,
		`{"kind":"msg","role":"user","message_id":"m1","text":"探索一下","ts":"2026-11-07T01:00:04Z"}`,
		`{"kind":"subagent","event":"start","task_id":"agentcore-m1-explorer-1","name":"explorer","description":"探索代码","message_id":"assistant_m1","ts":"2026-11-07T01:00:05Z"}`,
		`{"kind":"tool","subagent_task_id":"agentcore-m1-explorer-1","tool":"Read","summary":"main.go","is_error":false,"ts":"2026-11-07T01:00:06Z"}`,
		`{"kind":"subagent","event":"start","task_id":"agentcore-m2-planner-1","name":"planner","description":"规划方案","message_id":"assistant_m2","ts":"2026-11-07T01:00:07Z"}`,
		`{"kind":"tool","subagent_task_id":"agentcore-m2-planner-1","tool":"Grep","summary":"pattern=foo","is_error":false,"ts":"2026-11-07T01:00:08Z"}`,
		`{"kind":"tool","subagent_task_id":"agentcore-m1-explorer-1","tool":"Bash","summary":"ls","is_error":true,"ts":"2026-11-07T01:00:09Z"}`,
		`{"kind":"subagent","event":"finish","task_id":"agentcore-m1-explorer-1","status":"completed","summary":"探索完成","result":"结论全文","total_tokens":123,"duration_ms":456,"ts":"2026-11-07T01:00:10Z"}`,
		`{"kind":"subagent","event":"finish","task_id":"agentcore-m2-planner-1","status":"failed","summary":"规划失败","result":"失败全文","total_tokens":789,"duration_ms":321,"ts":"2026-11-07T01:00:11Z"}`,
		`{"kind":"msg","role":"assistant","message_id":"a1","text":"回答","ts":"2026-11-07T01:00:12Z"}`,
	)
}

func TestReadAgentCoreSubagentRowsAssemble(t *testing.T) {
	setTestAgentHome(t)
	path := writeSubagentRowsFixture(t, "sess-sub-asm")
	session := readAgentCoreSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: agentVibeTranscriptMaxMessages})
	if len(session.Subagents) != 2 {
		t.Fatalf("Subagents = %d 条, want 2: %+v", len(session.Subagents), session.Subagents)
	}
	a, b := session.Subagents[0], session.Subagents[1]
	// order 切片按行序（=时间序）输出：A 先 start 先排前。
	if a.TaskID != "agentcore-m1-explorer-1" || b.TaskID != "agentcore-m2-planner-1" {
		t.Fatalf("Subagents 顺序错乱: [%+v, %+v]", a, b)
	}
	if a.Status != "completed" || b.Status != "failed" {
		t.Fatalf("Status: %q / %q, want completed / failed", a.Status, b.Status)
	}
	if a.Name != "explorer" || a.Description != "探索代码" {
		t.Fatalf("A start 字段: %+v", a)
	}
	// SUB-05:父回合 message_id 透出到详情条目(与实时帧同源),JSON 带 message_id 键。
	if a.MessageID != "assistant_m1" || b.MessageID != "assistant_m2" {
		t.Fatalf("父回合归属错: %q / %q", a.MessageID, b.MessageID)
	}
	if raw, _ := json.Marshal(a); !strings.Contains(string(raw), `"message_id":"assistant_m1"`) {
		t.Fatalf("详情条目 JSON 应带 message_id: %s", raw)
	}
	if a.Summary != "探索完成" || a.Result != "结论全文" || a.TotalTokens != 123 || a.DurationMs != 456 {
		t.Fatalf("A finish 字段: %+v", a)
	}
	if a.StartedAt != "2026-11-07T01:00:05Z" || a.EndedAt != "2026-11-07T01:00:10Z" {
		t.Fatalf("A 时间戳: %q / %q", a.StartedAt, a.EndedAt)
	}
	if b.Summary != "规划失败" || b.Result != "失败全文" || b.TotalTokens != 789 || b.DurationMs != 321 {
		t.Fatalf("B finish 字段: %+v", b)
	}
	// start+finish 同 task_id 合并为同一实例（读侧按 task_id 键合并是有意语义）。
	if len(a.Tools) != 2 || len(b.Tools) != 1 {
		t.Fatalf("Tools 归组: A=%d B=%d, want 2 / 1", len(a.Tools), len(b.Tools))
	}
	// 工具行按文件序（时间序）归组，IsError 忠实透传。
	if a.Tools[0].Tool != "Read" || a.Tools[0].IsError || a.Tools[0].Ts != "2026-11-07T01:00:06Z" {
		t.Fatalf("A.Tools[0]: %+v", a.Tools[0])
	}
	if a.Tools[1].Tool != "Bash" || !a.Tools[1].IsError || a.Tools[1].Ts != "2026-11-07T01:00:09Z" {
		t.Fatalf("A.Tools[1]: %+v", a.Tools[1])
	}
	if b.Tools[0].Tool != "Grep" || b.Tools[0].IsError || b.Tools[0].Ts != "2026-11-07T01:00:08Z" {
		t.Fatalf("B.Tools[0]: %+v", b.Tools[0])
	}
	// subagent 行与其工具行都不进主转录：只有 user/assistant 两条，Index 连续。
	if session.MessageCount != 2 {
		t.Fatalf("MessageCount = %d, want 2", session.MessageCount)
	}
	if len(session.Transcript) != 2 || session.Transcript[0].Role != "user" || session.Transcript[1].Role != "assistant" {
		t.Fatalf("Transcript = %+v, want 仅 [user, assistant]", session.Transcript)
	}
	for i, msg := range session.Transcript {
		if msg.Index != i {
			t.Fatalf("Transcript[%d].Index = %d, want %d（子agent行不占转录序号）", i, msg.Index, i)
		}
	}
}

// TestReadAgentCoreSubagentTurns SUB-19:kind=subagent_turn 行按行序归组进对应
// entry.Turns(只读查看入口);entry 不存在的回合行跳过;正文按读侧上限截断。
func TestReadAgentCoreSubagentTurns(t *testing.T) {
	setTestAgentHome(t)
	path := writeCoreJournalRawFixture(t, "sess-sub-turns",
		`{"kind":"session","session_id":"sess-sub-turns","project_path":"/tmp/p","model":"m","created_at":"2026-11-07T01:00:00Z"}`,
		`{"kind":"msg","role":"user","message_id":"m1","text":"调研","ts":"2026-11-07T01:00:04Z"}`,
		`{"kind":"subagent_turn","task_id":"orphan-1","turn":1,"text":"无归属的回合","ts":"2026-11-07T01:00:05Z"}`,
		`{"kind":"subagent","event":"start","task_id":"agentcore-m1-researcher-1","name":"researcher","description":"调研","ts":"2026-11-07T01:00:06Z"}`,
		`{"kind":"subagent_turn","task_id":"agentcore-m1-researcher-1","turn":1,"text":"第一回合正文","thinking":"先想一下","tokens":120,"ts":"2026-11-07T01:00:07Z"}`,
		`{"kind":"subagent_turn","task_id":"agentcore-m1-researcher-1","turn":2,"text":"第二回合正文","tokens":80,"ts":"2026-11-07T01:00:08Z"}`,
		`{"kind":"subagent_turn","task_id":"agentcore-m1-researcher-1","turn":3,"text":"`+strings.Repeat("长", 5000)+`","ts":"2026-11-07T01:00:08.5Z"}`,
		`{"kind":"subagent","event":"finish","task_id":"agentcore-m1-researcher-1","status":"completed","summary":"完成","result":"全文","ts":"2026-11-07T01:00:09Z"}`,
		`{"kind":"msg","role":"assistant","message_id":"a1","text":"回答","ts":"2026-11-07T01:00:10Z"}`,
	)
	session := readAgentCoreSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: agentVibeTranscriptMaxMessages})
	if len(session.Subagents) != 1 {
		t.Fatalf("Subagents = %d 条, want 1(孤儿回合行不得建 entry): %+v", len(session.Subagents), session.Subagents)
	}
	turns := session.Subagents[0].Turns
	if len(turns) != 3 || turns[0].Turn != 1 || turns[1].Turn != 2 || turns[2].Turn != 3 {
		t.Fatalf("Turns = %d 条, want 回合 1、2、3 按序", len(turns))
	}
	if turns[0].Text != "第一回合正文" || turns[0].Thinking != "先想一下" || turns[0].Tokens != 120 || turns[0].Ts != "2026-11-07T01:00:07Z" {
		t.Fatalf("回合 1 字段: %+v", turns[0])
	}
	if turns[1].Text != "第二回合正文" || turns[1].Thinking != "" {
		t.Fatalf("回合 2 字段: %+v", turns[1])
	}
	if n := len([]rune(turns[2].Text)); n != agentVibeSubagentTurnTextRunes {
		t.Fatalf("超长回合正文应截到 %d rune, got %d", agentVibeSubagentTurnTextRunes, n)
	}
	// 详情 JSON 带 turns;清单/同步出口剥离整个 subagents(既有语义)。
	raw, _ := json.Marshal(session.Subagents[0])
	if !strings.Contains(string(raw), `"turns"`) {
		t.Fatalf("详情 subagent 应带 turns: %s", raw)
	}
}

func TestReadAgentCoreNoSubagentRowsOldFormat(t *testing.T) {
	setTestAgentHome(t)
	path := writeCoreJournalRawFixture(t, "sess-sub-old",
		`{"kind":"session","session_id":"sess-sub-old","project_path":"/tmp/p","model":"m","created_at":"2026-11-07T01:00:00Z"}`,
		`{"kind":"msg","role":"user","message_id":"u1","text":"旧格式","ts":"2026-11-07T01:00:05Z"}`,
		`{"kind":"msg","role":"assistant","message_id":"a1","text":"旧回答","ts":"2026-11-07T01:00:06Z"}`,
	)
	session := readAgentCoreSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: agentVibeTranscriptMaxMessages})
	if len(session.Subagents) != 0 {
		t.Fatalf("旧格式文件 Subagents = %d 条, want 0: %+v", len(session.Subagents), session.Subagents)
	}
}

func TestReadAgentCoreSubagentSameNameCrossTurnsNoMerge(t *testing.T) {
	setTestAgentHome(t)
	// 同名子agent跨两回合各派一次：task_id 各含各自回合 messageID（写侧保证
	// 唯一），读侧绝不合并。
	path := writeCoreJournalRawFixture(t, "sess-sub-xturn",
		`{"kind":"session","session_id":"sess-sub-xturn","project_path":"/tmp/p","model":"m","created_at":"2026-11-07T01:00:00Z"}`,
		`{"kind":"msg","role":"user","message_id":"m1","text":"第一回合","ts":"2026-11-07T01:00:04Z"}`,
		`{"kind":"subagent","event":"start","task_id":"agentcore-m1-explorer-1","name":"explorer","description":"回合1","ts":"2026-11-07T01:00:05Z"}`,
		`{"kind":"subagent","event":"finish","task_id":"agentcore-m1-explorer-1","status":"completed","summary":"s1","ts":"2026-11-07T01:00:06Z"}`,
		`{"kind":"msg","role":"user","message_id":"m2","text":"第二回合","ts":"2026-11-07T01:00:10Z"}`,
		`{"kind":"subagent","event":"start","task_id":"agentcore-m2-explorer-1","name":"explorer","description":"回合2","ts":"2026-11-07T01:00:11Z"}`,
		`{"kind":"subagent","event":"finish","task_id":"agentcore-m2-explorer-1","status":"failed","summary":"s2","ts":"2026-11-07T01:00:12Z"}`,
	)
	session := readAgentCoreSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: agentVibeTranscriptMaxMessages})
	if len(session.Subagents) != 2 {
		t.Fatalf("同名跨回合 Subagents = %d 条, want 2: %+v", len(session.Subagents), session.Subagents)
	}
	if session.Subagents[0].TaskID == session.Subagents[1].TaskID {
		t.Fatalf("task_id 撞号（跨回合必须唯一）: %q", session.Subagents[0].TaskID)
	}
	if session.Subagents[0].Description != "回合1" || session.Subagents[1].Description != "回合2" {
		t.Fatalf("跨回合实例串扰: %+v", session.Subagents)
	}
	// 旧 journal 行(无 message_id 键):条目省略该键,不拆 task_id 猜。
	if session.Subagents[0].MessageID != "" {
		t.Fatalf("旧行不应凭空补 message_id: %q", session.Subagents[0].MessageID)
	}
	if raw, _ := json.Marshal(session.Subagents[0]); strings.Contains(string(raw), "message_id") {
		t.Fatalf("旧行 JSON 不应带 message_id: %s", raw)
	}
}

// 只有 start 无 finish 的 entry 保持 Status=started（中断/断电场景的面板降级
// 语义）。独立用例,不与跨回合合并测试纠缠。
func TestReadAgentCoreSubagentMissingFinishStaysStarted(t *testing.T) {
	setTestAgentHome(t)
	path := writeCoreJournalRawFixture(t, "sess-sub-nofinish",
		`{"kind":"session","session_id":"sess-sub-nofinish","project_path":"/tmp/p","model":"m","created_at":"2026-11-08T01:00:00Z"}`,
		`{"kind":"msg","role":"user","message_id":"m1","text":"还没完","ts":"2026-11-08T01:00:04Z"}`,
		`{"kind":"subagent","event":"start","task_id":"agentcore-m1-hang-1","name":"hang","description":"未终态","ts":"2026-11-08T01:00:05Z"}`,
	)
	session := readAgentCoreSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: agentVibeTranscriptMaxMessages})
	if len(session.Subagents) != 1 {
		t.Fatalf("Subagents = %d 条, want 1: %+v", len(session.Subagents), session.Subagents)
	}
	e := session.Subagents[0]
	if e.Status != "started" || e.Name != "hang" || e.Description != "未终态" || e.StartedAt != "2026-11-08T01:00:05Z" {
		t.Fatalf("缺 finish 的 entry 应保持 started 且 start 字段齐全: %+v", e)
	}
	if e.EndedAt != "" || e.Summary != "" || e.Result != "" {
		t.Fatalf("缺 finish 的 entry 不得携带终态字段: %+v", e)
	}
}

// 未知 event（旧二进制读新 journal 的常态演进:写侧将来加 progress/note 是
// 自然方向）不得产出 Status/Name 双空的幽灵 entry——entry 创建只发生在
// start/finish 分支内。
func TestReadAgentCoreSubagentUnknownEventNoGhostEntry(t *testing.T) {
	setTestAgentHome(t)
	path := writeCoreJournalRawFixture(t, "sess-sub-unknown",
		`{"kind":"session","session_id":"sess-sub-unknown","project_path":"/tmp/p","model":"m","created_at":"2026-11-08T01:00:00Z"}`,
		`{"kind":"msg","role":"user","message_id":"m1","text":"未来格式","ts":"2026-11-08T01:00:04Z"}`,
		`{"kind":"subagent","event":"progress","task_id":"agentcore-m1-explorer-1","name":"explorer","current_step":"读文件","ts":"2026-11-08T01:00:05Z"}`,
		`{"kind":"subagent","event":"note","task_id":"agentcore-m1-explorer-1","text":"备注","ts":"2026-11-08T01:00:06Z"}`,
		// 归属未知 entry 的工具行:同样静默不落地、不混流主转录
		`{"kind":"tool","subagent_task_id":"agentcore-m1-explorer-1","tool":"Read","summary":"孤儿","ts":"2026-11-08T01:00:07Z"}`,
	)
	session := readAgentCoreSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: agentVibeTranscriptMaxMessages})
	if len(session.Subagents) != 0 {
		t.Fatalf("未知 event 不得产出幽灵 entry: %+v", session.Subagents)
	}
	for _, msg := range session.Transcript {
		if msg.Role == "tool" {
			t.Fatalf("未知 entry 的工具行不得混流进主转录: %+v", msg)
		}
	}
}

// finish 先到的乱序形态（healMergeJournal 搬迁/时钟错位）:终态是更强事实,
// 迟到的 start 回放不得把已定稿 entry 打回 started 或覆写终态字段。
func TestReadAgentCoreSubagentFinishBeforeStartKeepsTerminal(t *testing.T) {
	setTestAgentHome(t)
	path := writeCoreJournalRawFixture(t, "sess-sub-ooo",
		`{"kind":"session","session_id":"sess-sub-ooo","project_path":"/tmp/p","model":"m","created_at":"2026-11-08T01:00:00Z"}`,
		`{"kind":"msg","role":"user","message_id":"m1","text":"乱序","ts":"2026-11-08T01:00:04Z"}`,
		`{"kind":"subagent","event":"finish","task_id":"agentcore-m1-explorer-1","status":"completed","summary":"探索完成","result":"结论全文","total_tokens":123,"duration_ms":456,"ts":"2026-11-08T01:00:05Z"}`,
		`{"kind":"subagent","event":"start","task_id":"agentcore-m1-explorer-1","name":"explorer","description":"探索代码","ts":"2026-11-08T01:00:06Z"}`,
	)
	session := readAgentCoreSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: agentVibeTranscriptMaxMessages})
	if len(session.Subagents) != 1 {
		t.Fatalf("Subagents = %d 条, want 1: %+v", len(session.Subagents), session.Subagents)
	}
	e := session.Subagents[0]
	if e.Status != "completed" || e.Summary != "探索完成" || e.Result != "结论全文" ||
		e.TotalTokens != 123 || e.DurationMs != 456 || e.EndedAt != "2026-11-08T01:00:05Z" {
		t.Fatalf("终态字段被迟到 start 回放覆写: %+v", e)
	}
	if e.StartedAt != "" || e.Name != "" || e.Description != "" {
		t.Fatalf("迟到 start 不得回填 start 侧字段: %+v", e)
	}
}

func TestReadAgentCoreSubagentToolRowsKeptOutOfTranscript(t *testing.T) {
	setTestAgentHome(t)
	path := writeCoreJournalRawFixture(t, "sess-sub-tools",
		`{"kind":"session","session_id":"sess-sub-tools","project_path":"/tmp/p","model":"m","created_at":"2026-11-07T01:00:00Z"}`,
		`{"kind":"msg","role":"user","message_id":"m1","text":"混合工具","ts":"2026-11-07T01:00:04Z"}`,
		`{"kind":"subagent","event":"start","task_id":"agentcore-m1-explorer-1","name":"explorer","description":"d","ts":"2026-11-07T01:00:05Z"}`,
		// 主会话工具行（无 subagent_task_id）：现行为不变，进转录。
		`{"kind":"tool","tool":"Bash","summary":"主工具","is_error":false,"ts":"2026-11-07T01:00:06Z"}`,
		// 子agent工具行 ×2：归组进 entry.Tools，不进转录。
		`{"kind":"tool","subagent_task_id":"agentcore-m1-explorer-1","tool":"Read","summary":"子工具1","is_error":false,"ts":"2026-11-07T01:00:07Z"}`,
		`{"kind":"tool","subagent_task_id":"agentcore-m1-explorer-1","tool":"Grep","summary":"子工具2","is_error":true,"ts":"2026-11-07T01:00:08Z"}`,
		// 未知 task_id 的子agent工具行（start 行写失败的边缘形态）：不进转录也不落地。
		`{"kind":"tool","subagent_task_id":"agentcore-ghost-1","tool":"Write","summary":"孤儿","is_error":false,"ts":"2026-11-07T01:00:09Z"}`,
	)
	session := readAgentCoreSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: agentVibeTranscriptMaxMessages})
	toolMsgs := 0
	for _, msg := range session.Transcript {
		if msg.Role == "tool" {
			toolMsgs++
			if msg.Content != "Bash 主工具" {
				t.Fatalf("主工具行渲染被改: %+v", msg)
			}
		}
	}
	if toolMsgs != 1 {
		t.Fatalf("转录 tool 消息 = %d 条, want 1（子agent工具行不得混流）: %+v", toolMsgs, session.Transcript)
	}
	if len(session.Subagents) != 1 || len(session.Subagents[0].Tools) != 2 {
		t.Fatalf("子agent工具归组: %+v", session.Subagents)
	}
	if session.Subagents[0].Tools[0].Summary != "子工具1" || !session.Subagents[0].Tools[1].IsError {
		t.Fatalf("子agent工具字段: %+v", session.Subagents[0].Tools)
	}
}

// 清单/同步路径剥离（评审 H2）：summarizeAgentVibeSessions 出口必须把
// Subagents 置 nil——详情契约 ≠ 清单契约。
func TestSummarizeAgentVibeSessionsStripsSubagents(t *testing.T) {
	sessions := []models.AgentVibeSession{{
		ID: "sess-strip",
		Subagents: []models.AgentVibeSubagent{{
			TaskID: "agentcore-m1-explorer-1",
			Result: strings.Repeat("x", 64*1024),
		}},
	}}
	summaries := summarizeAgentVibeSessions(sessions)
	if len(summaries) != 1 || summaries[0].Subagents != nil {
		t.Fatalf("清单出口未剥离 Subagents: %+v", summaries)
	}
	blob, err := json.Marshal(summaries)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(blob), `"subagents"`) {
		t.Fatalf("清单序列化不得含 subagents 键: %s", string(blob[:min(len(blob), 200)]))
	}
}
