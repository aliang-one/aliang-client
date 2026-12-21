package services

// codex rollout 增量 tail 读器测试(spec §4.2 第 6 条):用 t.TempDir() 造假
// rollout jsonl,不依赖网络与真 codex 二进制。行格式取自 0.177.4 实测样例
// {timestamp,ordinal,type,payload};0.164 桌面版无 ordinal 的老格式单独覆盖。

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	codexTailTestThread = "01a2912d-1e0c-7d12-b184-3cd1cc0d9584"
	codexTailTestTurnA  = "01a2912d-1eb6-70f0-915c-608b970a8089"
	codexTailTestTurnB  = "01a2912d-2eb6-70f0-915c-608b970a8089"
	codexTailTestMsgID  = "msg_0e23bcd7-b0cc-4733-9cc0-624e9ee9baa9"
)

// codexTailLine 拼一行带 ordinal 的 rollout 记录;payload 须是合法 JSON 对象。
func codexTailLine(ordinal int64, typ, payload string) string {
	return `{"timestamp":"2026-12-20T01:59:43.109Z","ordinal":` + strconv.FormatInt(ordinal, 10) +
		`,"type":"` + typ + `","payload":` + payload + `}`
}

func codexTailTaskStarted(turnID string) string {
	return `{"type":"task_started","turn_id":"` + turnID + `","model_context_window":950000}`
}

func codexTailTaskComplete(turnID string) string {
	return `{"type":"task_complete","turn_id":"` + turnID + `","last_agent_message":"done","error":null}`
}

// codexTailTaskFailed 是失败结束的 task_complete(评审实证:error 非 null 时
// last_agent_message 为 null)。
func codexTailTaskFailed(turnID, message string) string {
	return `{"type":"task_complete","turn_id":"` + turnID + `","last_agent_message":null,"error":{"message":"` + message +
		`","codex_error_info":{"http_connection_failed":{"http_status_code":503}}}}`
}

func codexTailTurnAborted(turnID string) string {
	return `{"type":"turn_aborted","turn_id":"` + turnID + `","reason":"interrupted"}`
}

// codexTailAssistant 是 response_item 的 assistant message(帧表里 ai.delta 的唯一来源)。
func codexTailAssistant(text string) string {
	return `{"type":"message","status":"completed","id":"` + codexTailTestMsgID + `","role":"assistant","content":[{"type":"output_text","text":"` +
		text + `","annotations":[]}]}`
}

// codexTailAgentMessageCompleted 是同一条 assistant 消息在 event_msg 侧的双写副本。
func codexTailAgentMessageCompleted(turnID, text string) string {
	return `{"type":"item_completed","thread_id":"` + codexTailTestThread + `","turn_id":"` + turnID +
		`","item":{"type":"AgentMessage","id":"` + codexTailTestMsgID + `","content":[{"type":"Text","text":"` + text + `"}]}}`
}

func codexTailReasoning(id, text string) string {
	return `{"type":"reasoning","id":"` + id + `","summary":[{"type":"summary_text","text":"` + text +
		`"}],"content":null,"encrypted_content":null}`
}

// codexTailItemCompleted 是 item_completed;clientID 为空时不带 client_id 字段
// (0.177.4 queue 消费的 UserMessage 实测就没有该字段)。
func codexTailItemCompleted(turnID, itemType, itemID, clientID string) string {
	item := `{"type":"` + itemType + `","id":"` + itemID + `"`
	if clientID != "" {
		item += `,"client_id":"` + clientID + `"`
	}
	item += `}`
	return `{"type":"item_completed","thread_id":"` + codexTailTestThread + `","turn_id":"` + turnID + `","item":` + item + `}`
}

// appendCodexTail 往 rollout 追加原始字节(可故意只写半行)。
func appendCodexTail(t *testing.T, path, body string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open rollout: %v", err)
	}
	if _, err := f.WriteString(body); err != nil {
		f.Close()
		t.Fatalf("append rollout: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close rollout: %v", err)
	}
}

// writeCodexTail 在临时目录建一个 rollout 文件,每行以 \n 结尾,返回路径。
func writeCodexTail(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout-2026-12-20T09-59-42-"+codexTailTestThread+".jsonl")
	appendCodexTail(t, path, strings.Join(lines, "\n")+"\n")
	return path
}

// pollCodexTail 轮询一次并断言恰得 want 个事件。
func pollCodexTail(t *testing.T, tail *codexRolloutTail, want int) []codexRolloutEvent {
	t.Helper()
	events, err := tail.poll()
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(events) != want {
		t.Fatalf("poll 得到 %d 个事件, want %d: %+v", len(events), want, events)
	}
	return events
}

func TestCodexRolloutTailPoll(t *testing.T) {
	t.Run("首轮三行全回放;追加两行只得新两条;无变化为零", func(t *testing.T) {
		path := writeCodexTail(t,
			codexTailLine(1, "event_msg", codexTailTaskStarted(codexTailTestTurnA)),
			codexTailLine(2, "response_item", codexTailReasoning("rs_1", "先看看")),
			codexTailLine(3, "response_item", codexTailAssistant("第一答")),
		)
		tail := newCodexRolloutTail(path, 0)
		first := pollCodexTail(t, tail, 3)
		wantKinds := []string{"task_started", "reasoning", "assistant_message"}
		for i, ev := range first {
			if ev.Kind != wantKinds[i] || ev.Ordinal != int64(i+1) {
				t.Fatalf("first[%d] = %+v, want kind %q ordinal %d", i, ev, wantKinds[i], i+1)
			}
		}
		appendCodexTail(t, path,
			codexTailLine(4, "event_msg", codexTailItemCompleted(codexTailTestTurnA, "CommandExecution", "cmd_1", ""))+"\n"+
				codexTailLine(5, "event_msg", codexTailTaskComplete(codexTailTestTurnA))+"\n")
		second := pollCodexTail(t, tail, 2)
		if second[0].Kind != "tool_item" || second[0].Ordinal != 4 || second[0].TurnID != codexTailTestTurnA {
			t.Fatalf("second[0] = %+v, want tool_item ordinal 4 of turn A", second[0])
		}
		if second[1].Kind != "task_complete" || second[1].Ordinal != 5 {
			t.Fatalf("second[1] = %+v, want task_complete ordinal 5", second[1])
		}
		pollCodexTail(t, tail, 0)
	})

	t.Run("追加半行 → 零事件;补全 → 一条", func(t *testing.T) {
		path := writeCodexTail(t, codexTailLine(1, "event_msg", codexTailTaskStarted(codexTailTestTurnA)))
		tail := newCodexRolloutTail(path, 0)
		pollCodexTail(t, tail, 1)
		line := codexTailLine(2, "event_msg", codexTailTaskComplete(codexTailTestTurnA)) + "\n"
		appendCodexTail(t, path, line[:len(line)/2])
		pollCodexTail(t, tail, 0)
		appendCodexTail(t, path, line[len(line)/2:])
		events := pollCodexTail(t, tail, 1)
		if events[0].Kind != "task_complete" || events[0].Ordinal != 2 || events[0].TurnID != codexTailTestTurnA {
			t.Fatalf("event = %+v, want task_complete ordinal 2 of turn A", events[0])
		}
	})

	t.Run("UTF-8 char split across polls reassembles", func(t *testing.T) {
		path := writeCodexTail(t, codexTailLine(1, "event_msg", codexTailTaskStarted(codexTailTestTurnA)))
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat rollout: %v", err)
		}
		tail := newCodexRolloutTail(path, info.Size())
		line := codexTailLine(2, "response_item", codexTailReasoning("rs_u8", "先看看")) + "\n"
		// 切在「先」的首字节之后:一个三字节 UTF-8 字符被拆进两次 poll
		cut := strings.Index(line, "先") + 1
		appendCodexTail(t, path, line[:cut])
		pollCodexTail(t, tail, 0)
		appendCodexTail(t, path, line[cut:])
		events := pollCodexTail(t, tail, 1)
		if events[0].Kind != codexRolloutKindReasoning || events[0].Text != "先看看" || events[0].Ordinal != 2 {
			t.Fatalf("event = %+v, want reasoning 先看看 ordinal 2", events[0])
		}
	})

	t.Run("CRLF line ending tolerated", func(t *testing.T) {
		path := writeCodexTail(t, codexTailLine(1, "event_msg", codexTailTaskStarted(codexTailTestTurnA)))
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat rollout: %v", err)
		}
		tail := newCodexRolloutTail(path, info.Size())
		appendCodexTail(t, path, codexTailLine(2, "event_msg", codexTailTaskComplete(codexTailTestTurnA))+"\r\n")
		events := pollCodexTail(t, tail, 1)
		if events[0].Kind != codexRolloutKindTaskComplete || events[0].Ordinal != 2 || events[0].TurnID != codexTailTestTurnA {
			t.Fatalf("event = %+v, want task_complete ordinal 2 of turn A", events[0])
		}
	})

	t.Run("ordinal 重复 → 去重", func(t *testing.T) {
		path := writeCodexTail(t, codexTailLine(7, "event_msg", codexTailTaskStarted(codexTailTestTurnA)))
		tail := newCodexRolloutTail(path, 0)
		pollCodexTail(t, tail, 1)
		// 同 ordinal 再次出现(原地重写):内容不同也不回放
		appendCodexTail(t, path, codexTailLine(7, "event_msg", codexTailTaskStarted(codexTailTestTurnB))+"\n")
		pollCodexTail(t, tail, 0)
		appendCodexTail(t, path, codexTailLine(8, "event_msg", codexTailTaskComplete(codexTailTestTurnA))+"\n")
		events := pollCodexTail(t, tail, 1)
		if events[0].Kind != "task_complete" || events[0].Ordinal != 8 {
			t.Fatalf("event = %+v, want task_complete ordinal 8", events[0])
		}
	})

	t.Run("文件被截断重写 → offset 归零、seen 清空、半行作废,新内容从头回放", func(t *testing.T) {
		path := writeCodexTail(t,
			codexTailLine(1, "event_msg", codexTailTaskStarted(codexTailTestTurnA)),
			codexTailLine(2, "response_item", codexTailAssistant("旧会话的答案,很长很长很长")),
		)
		tail := newCodexRolloutTail(path, 0)
		pollCodexTail(t, tail, 2)
		// 截短前先留一个半行在缓冲里:截断必须把半行缓冲一并作废
		appendCodexTail(t, path, `{"timestamp":"2026-12-20T02:00:00.000Z","ordinal":3,"type":"event_msg","pay`)
		pollCodexTail(t, tail, 0)
		if len(tail.buf) == 0 {
			t.Fatal("前置条件不成立:半行应留在 buf 里")
		}
		fresh := codexTailLine(1, "event_msg", codexTailTaskStarted(codexTailTestTurnB)) + "\n"
		if err := os.WriteFile(path, []byte(fresh), 0o644); err != nil {
			t.Fatalf("rewrite rollout: %v", err)
		}
		events := pollCodexTail(t, tail, 1)
		if events[0].Kind != "task_started" || events[0].TurnID != codexTailTestTurnB {
			t.Fatalf("event = %+v, want task_started of turn B(ordinal 1 重用也不能被旧 seen 吞掉)", events[0])
		}
		if tail.offset != int64(len(fresh)) || len(tail.seen) != 1 || len(tail.buf) != 0 {
			t.Fatalf("重置后状态异常: offset=%d seen=%d buf=%d, want offset=%d seen=1 buf=0", tail.offset, len(tail.seen), len(tail.buf), len(fresh))
		}
	})

	t.Run("截断到空文件 → 重置且无事件,之后新增照常回放", func(t *testing.T) {
		path := writeCodexTail(t, codexTailLine(1, "event_msg", codexTailTaskStarted(codexTailTestTurnA)))
		tail := newCodexRolloutTail(path, 0)
		pollCodexTail(t, tail, 1)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatalf("truncate rollout: %v", err)
		}
		pollCodexTail(t, tail, 0)
		if tail.offset != 0 || len(tail.seen) != 0 {
			t.Fatalf("截断后 offset=%d seen=%d, want 0/0", tail.offset, len(tail.seen))
		}
		appendCodexTail(t, path, codexTailLine(1, "event_msg", codexTailTaskStarted(codexTailTestTurnB))+"\n")
		events := pollCodexTail(t, tail, 1)
		if events[0].Kind != "task_started" || events[0].TurnID != codexTailTestTurnB {
			t.Fatalf("event = %+v, want task_started of turn B", events[0])
		}
	})

	t.Run("item_completed AgentMessage 与 response_item assistant 同 id → 只出一条 assistant_message", func(t *testing.T) {
		path := writeCodexTail(t,
			codexTailLine(11, "event_msg", codexTailAgentMessageCompleted(codexTailTestTurnA, "setup-done")),
			codexTailLine(12, "response_item", codexTailAssistant("setup-done")),
			// reasoning 的双写同样只认 response_item
			codexTailLine(13, "event_msg", codexTailItemCompleted(codexTailTestTurnA, "Reasoning", "rs_1", "")),
			codexTailLine(14, "response_item", codexTailReasoning("rs_1", "想一想")),
		)
		events := pollCodexTail(t, newCodexRolloutTail(path, 0), 2)
		if events[0].Kind != "assistant_message" || events[0].Text != "setup-done" || events[0].Ordinal != 12 {
			t.Fatalf("events[0] = %+v, want assistant_message ordinal 12", events[0])
		}
		if events[1].Kind != "reasoning" || events[1].Text != "想一想" || events[1].Ordinal != 14 {
			t.Fatalf("events[1] = %+v, want reasoning ordinal 14", events[1])
		}
	})

	t.Run("startOffset 非零 → 撞锁前的历史不回放,只看新增", func(t *testing.T) {
		path := writeCodexTail(t,
			codexTailLine(1, "event_msg", codexTailTaskStarted(codexTailTestTurnA)),
			codexTailLine(2, "event_msg", codexTailTaskComplete(codexTailTestTurnA)),
		)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat rollout: %v", err)
		}
		tail := newCodexRolloutTail(path, info.Size())
		pollCodexTail(t, tail, 0)
		appendCodexTail(t, path, codexTailLine(3, "event_msg", codexTailTaskStarted(codexTailTestTurnB))+"\n")
		events := pollCodexTail(t, tail, 1)
		if events[0].Kind != "task_started" || events[0].TurnID != codexTailTestTurnB {
			t.Fatalf("event = %+v, want task_started of turn B", events[0])
		}
	})

	t.Run("startOffset 落在行中间(撞锁时 codex 正写半行) → 残片丢弃", func(t *testing.T) {
		path := writeCodexTail(t,
			codexTailLine(1, "event_msg", codexTailTaskStarted(codexTailTestTurnA)),
			codexTailLine(2, "event_msg", codexTailTaskComplete(codexTailTestTurnA)),
		)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat rollout: %v", err)
		}
		tail := newCodexRolloutTail(path, info.Size()-5)
		pollCodexTail(t, tail, 0)
		appendCodexTail(t, path, codexTailLine(3, "event_msg", codexTailTaskStarted(codexTailTestTurnB))+"\n")
		events := pollCodexTail(t, tail, 1)
		if events[0].Kind != "task_started" || events[0].TurnID != codexTailTestTurnB {
			t.Fatalf("event = %+v, want task_started of turn B", events[0])
		}
	})

	t.Run("无 ordinal 老格式(0.164 桌面版) → 按行序全部回放,不互相去重", func(t *testing.T) {
		path := writeCodexTail(t,
			`{"timestamp":"2026-10-25T15:10:54.512Z","type":"event_msg","payload":{"type":"task_started","turn_id":"external-import-turn-1"}}`,
			`{"timestamp":"2026-10-25T15:10:54.531Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"external-import-turn-1","last_agent_message":null,"started_at":1792936024}}`,
		)
		events := pollCodexTail(t, newCodexRolloutTail(path, 0), 2)
		if events[0].Kind != "task_started" || events[0].Ordinal != 0 {
			t.Fatalf("events[0] = %+v, want task_started ordinal 0", events[0])
		}
		if events[1].Kind != "task_complete" || events[1].Ordinal != 0 {
			t.Fatalf("events[1] = %+v, want task_complete ordinal 0", events[1])
		}
	})

	t.Run("文件不存在 → 返回错误(调用方按瞬态处理)", func(t *testing.T) {
		tail := newCodexRolloutTail(filepath.Join(t.TempDir(), "missing.jsonl"), 0)
		events, err := tail.poll()
		if err == nil || events != nil {
			t.Fatalf("poll = (%v, %v), want error", events, err)
		}
	})
}

// 单行归类:每个用例写一个只含该行的 rollout,poll 一次对照期望事件;
// want.Kind 为空表示该行不产生事件。
func TestCodexRolloutTailParseLine(t *testing.T) {
	tests := []struct {
		name    string
		ordinal int64
		typ     string
		payload string
		raw     string // 非空时整行原样写入(坏行/空行用)
		want    codexRolloutEvent
	}{
		{name: "task_started", ordinal: 1, typ: "event_msg", payload: codexTailTaskStarted(codexTailTestTurnA),
			want: codexRolloutEvent{Ordinal: 1, Kind: "task_started", TurnID: codexTailTestTurnA}},
		{name: "task_complete error null → Error 空", ordinal: 15, typ: "event_msg", payload: codexTailTaskComplete(codexTailTestTurnA),
			want: codexRolloutEvent{Ordinal: 15, Kind: "task_complete", TurnID: codexTailTestTurnA}},
		{name: "task_complete error 非 null → Error=message", ordinal: 15, typ: "event_msg", payload: codexTailTaskFailed(codexTailTestTurnA, "upstream 503"),
			want: codexRolloutEvent{Ordinal: 15, Kind: "task_complete", TurnID: codexTailTestTurnA, Error: "upstream 503"}},
		{name: "turn_aborted", ordinal: 19, typ: "event_msg", payload: codexTailTurnAborted(codexTailTestTurnA),
			want: codexRolloutEvent{Ordinal: 19, Kind: "turn_aborted", TurnID: codexTailTestTurnA}},
		{name: "item_completed UserMessage → client_id", ordinal: 8, typ: "event_msg",
			payload: codexTailItemCompleted(codexTailTestTurnA, "UserMessage", "u_1", "59ba7dac-c054"),
			want:    codexRolloutEvent{Ordinal: 8, Kind: "user_message", TurnID: codexTailTestTurnA, ClientID: "59ba7dac-c054"}},
		{name: "item_completed UserMessage 无 client_id → ClientID 空", ordinal: 8, typ: "event_msg",
			payload: codexTailItemCompleted(codexTailTestTurnA, "UserMessage", "u_1", ""),
			want:    codexRolloutEvent{Ordinal: 8, Kind: "user_message", TurnID: codexTailTestTurnA}},
		{name: "item_completed CommandExecution → tool_item", ordinal: 20, typ: "event_msg",
			payload: codexTailItemCompleted(codexTailTestTurnA, "CommandExecution", "cmd_1", ""),
			want:    codexRolloutEvent{Ordinal: 20, Kind: "tool_item", TurnID: codexTailTestTurnA}},
		{name: "item_completed McpToolCall → tool_item", ordinal: 20, typ: "event_msg",
			payload: codexTailItemCompleted(codexTailTestTurnA, "McpToolCall", "mcp_1", ""),
			want:    codexRolloutEvent{Ordinal: 20, Kind: "tool_item", TurnID: codexTailTestTurnA}},
		{name: "item_completed FileChange → tool_item", ordinal: 20, typ: "event_msg",
			payload: codexTailItemCompleted(codexTailTestTurnA, "FileChange", "fc_1", ""),
			want:    codexRolloutEvent{Ordinal: 20, Kind: "tool_item", TurnID: codexTailTestTurnA}},
		{name: "item_completed WebSearch → tool_item", ordinal: 20, typ: "event_msg",
			payload: codexTailItemCompleted(codexTailTestTurnA, "WebSearch", "ws_1", ""),
			want:    codexRolloutEvent{Ordinal: 20, Kind: "tool_item", TurnID: codexTailTestTurnA}},
		{name: "item_completed 其他类型 → item_completed", ordinal: 20, typ: "event_msg",
			payload: codexTailItemCompleted(codexTailTestTurnA, "CollabAgentToolCall", "collab_1", ""),
			want:    codexRolloutEvent{Ordinal: 20, Kind: "item_completed", TurnID: codexTailTestTurnA}},
		{name: "item_completed AgentMessage → 忽略(双写)", ordinal: 11, typ: "event_msg",
			payload: codexTailAgentMessageCompleted(codexTailTestTurnA, "setup-done")},
		{name: "item_completed Reasoning → 忽略(双写)", ordinal: 13, typ: "event_msg",
			payload: codexTailItemCompleted(codexTailTestTurnA, "Reasoning", "rs_1", "")},
		{name: "item_completed 缺 item → 忽略", ordinal: 21, typ: "event_msg",
			payload: `{"type":"item_completed","turn_id":"` + codexTailTestTurnA + `"}`},
		{name: "response_item assistant 多段 content → 换行拼接", ordinal: 12, typ: "response_item",
			payload: `{"type":"message","id":"m","role":"assistant","content":[{"type":"output_text","text":"第一段"},{"type":"output_text","text":"第二段"}]}`,
			want:    codexRolloutEvent{Ordinal: 12, Kind: "assistant_message", Text: "第一段\n第二段"}},
		{name: "response_item assistant 空正文 → 忽略", ordinal: 12, typ: "response_item",
			payload: `{"type":"message","id":"m","role":"assistant","content":[{"type":"output_text","text":"   "}]}`},
		{name: "response_item user → 忽略", ordinal: 3, typ: "response_item",
			payload: `{"type":"message","id":"m","role":"user","content":[{"type":"input_text","text":"你好"}]}`},
		{name: "response_item reasoning 多段 summary → 换行拼接", ordinal: 10, typ: "response_item",
			payload: `{"type":"reasoning","id":"rs","summary":[{"type":"summary_text","text":"一"},{"type":"summary_text","text":"二"}],"content":null}`,
			want:    codexRolloutEvent{Ordinal: 10, Kind: "reasoning", Text: "一\n二"}},
		{name: "response_item reasoning 空 summary → 忽略", ordinal: 10, typ: "response_item",
			payload: `{"type":"reasoning","id":"rs","summary":[],"content":null}`},
		{name: "session_meta → 忽略", ordinal: 0, typ: "session_meta", payload: `{"id":"x","cli_version":"0.177.4"}`},
		{name: "token_count → 忽略", ordinal: 14, typ: "event_msg", payload: `{"type":"token_count","info":{}}`},
		{name: "坏 JSON → 跳行", raw: `{"timestamp":"x","ordinal":3,"type":"event_msg","payl`},
		{name: "空行 → 跳行", raw: "   "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line := tt.raw
			if line == "" {
				line = codexTailLine(tt.ordinal, tt.typ, tt.payload)
			}
			tail := newCodexRolloutTail(writeCodexTail(t, line), 0)
			want := 0
			if tt.want.Kind != "" {
				want = 1
			}
			events := pollCodexTail(t, tail, want)
			if want == 0 {
				return
			}
			if events[0] != tt.want {
				t.Fatalf("event = %+v, want %+v", events[0], tt.want)
			}
		})
	}
}
