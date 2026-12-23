package services

// 网页上屏时序打点(client.timing)的透传:只转发白名单字段并限长,遥测 best-effort。
// 这是 ai_client_render_timings 自上线起 0 行的第二处断链(第一处是网页 DOM 侧的门
// 漏改,第三、四处在云端)。

import (
	"strings"
	"testing"
)

func TestForwardClientTimingWhitelistsAndClips(t *testing.T) {
	svc := &AgentService{}
	var got map[string]interface{}
	svc.setCurrentRemoteWriter(func(p interface{}) error {
		got, _ = p.(map[string]interface{})
		return nil
	})
	defer svc.clearCurrentRemoteWriter()

	svc.forwardClientTiming(map[string]interface{}{
		"type":            "client.timing",
		"session_id":      " s1 ",
		"run_id":          strings.Repeat("r", 400),
		"message_id":      "m1",
		"kind":            "first_text",
		"latency_ms":      87.0,
		"evil":            "must-not-forward",
		"__origin_socket": "must-not-forward-either",
	})

	if got["type"] != "client.timing" || got["session_id"] != "s1" || got["message_id"] != "m1" ||
		got["kind"] != "first_text" {
		t.Fatalf("白名单字段透传错: %+v", got)
	}
	if len(got["run_id"].(string)) != clientTimingFieldCap {
		t.Fatalf("run_id 应截断到 %d, got %d", clientTimingFieldCap, len(got["run_id"].(string)))
	}
	if got["latency_ms"] != 87.0 {
		t.Fatalf("latency 应保持 number 类型原样透传, got %#v", got["latency_ms"])
	}
	if _, ok := got["evil"]; ok {
		t.Fatal("非白名单键不得转发")
	}
	if _, ok := got[agentAIOriginSocketField]; ok {
		t.Fatal("__origin_socket 不得转发")
	}
	if len(got) != 6 {
		t.Fatalf("应只转发 6 个白名单键, got %d: %+v", len(got), got)
	}
}

func TestForwardClientTimingNoRemoteWriterIsNoop(t *testing.T) {
	svc := &AgentService{}
	svc.clearCurrentRemoteWriter()
	// 不得 panic、不得阻塞(云端未连接时静默丢弃)。
	svc.forwardClientTiming(map[string]interface{}{"type": "client.timing", "session_id": "s1"})
}

func TestForwardClientTimingNonNumericLatencyDropped(t *testing.T) {
	svc := &AgentService{}
	var got map[string]interface{}
	svc.setCurrentRemoteWriter(func(p interface{}) error {
		got, _ = p.(map[string]interface{})
		return nil
	})
	defer svc.clearCurrentRemoteWriter()

	svc.forwardClientTiming(map[string]interface{}{
		"type": "client.timing", "session_id": "s1", "run_id": "r1",
		"message_id": "m1", "kind": "first_text", "latency_ms": "not-a-number",
	})
	if _, ok := got["latency_ms"]; ok {
		t.Fatalf("非 number 的 latency 不得透传(保持类型契约): %+v", got)
	}
}
