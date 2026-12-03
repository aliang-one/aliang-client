package agentcore

// 模型名 [1m] 上下文后缀契约(2026-12-03 用户拍板):
//  - `[1m]` 是「1M 上下文窗口」的本地约定标签,驱动宿主侧压缩阈值/窗口推导;
//  - 出站(发给 LLM 网关的 JSON body)不得携带该后缀——各云网关不认识这个
//    约定,带着走要么 model_not_found 要么路由错行。宿主内部(journal/日志/UI)
//    仍保留原名标识能力。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// captureModelServer 抓请求体的 model 字段并回一段最小 SSE。
func captureModelServer(t *testing.T, captured *string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		m, _ := body["model"].(string)
		*captured = m
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\",\"model\":\"x\"}}\n\n" +
				"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
				"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n" +
				"data: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
				"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n" +
				"data: [DONE]\n\n"))
	}))
}

func TestStreamStripsContextSuffixTagFromWireModel(t *testing.T) {
	var captured string
	srv := captureModelServer(t, &captured)
	defer srv.Close()

	cfg := &Config{Client: NewClient(srv.URL), Model: "glm-5.3-flash[1m]", MaxTokens: 64}
	if _, err := Run(t.Context(), cfg, []Message{TextMessage("user", "hi")}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if captured != "glm-5.3-flash" {
		t.Fatalf("线上 model = %q, want %q(后缀不得出站)", captured, "glm-5.3-flash")
	}
}

func TestStreamKeepsPlainModelName(t *testing.T) {
	var captured string
	srv := captureModelServer(t, &captured)
	defer srv.Close()

	cfg := &Config{Client: NewClient(srv.URL), Model: "glm-5.3-flash", MaxTokens: 64}
	if _, err := Run(t.Context(), cfg, []Message{TextMessage("user", "hi")}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if captured != "glm-5.3-flash" {
		t.Fatalf("无后缀模型名不得被改动, got %q", captured)
	}
}

func TestStripModelContextSuffixUnit(t *testing.T) {
	cases := []struct{ in, want string }{
		{"glm-5.3-flash[1m]", "glm-5.3-flash"},
		{"glm-5.3-flash[1M]", "glm-5.3-flash"}, // 大小写不敏感
		{"glm-5.3-flash", "glm-5.3-flash"},
		{"", ""},
		{"[1m]", ""}, // 纯标签也剥,空名由上游 model is required 兜底
		{"claude-x[1m]extra", "claude-x[1m]extra"}, // 只剥尾部
	}
	for _, tc := range cases {
		if got := stripModelContextSuffix(tc.in); got != tc.want {
			t.Fatalf("stripModelContextSuffix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCompactSummaryRequestAlsoStripsSuffix(t *testing.T) {
	var captured string
	srv := captureModelServer(t, &captured)
	defer srv.Close()

	cfg := &Config{Client: NewClient(srv.URL), Model: "glm-5.3-flash[1m]", MaxTokens: 64, ContextWindow: 2000}
	// Compact 的摘要请求走同一 client:线上 model 同样不得带后缀。
	// 构造足够大、可切分的历史(摘要前缀 + 保留的尾部),确保摘要请求真的发出
	//(小窗口 2000 → 尾部预算 500,历史约 1.5k 必切分)。
	var history []Message
	for i := 0; i < 6; i++ {
		history = append(history,
			TextMessage("user", strings.Repeat("问", 120)),
			TextMessage("assistant", strings.Repeat("答", 120)))
	}
	_, _, err := Compact(t.Context(), cfg, history, "manual")
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if captured != "glm-5.3-flash" {
		t.Fatalf("摘要请求线上 model = %q, want 无后缀", captured)
	}
}
