package services

// OpenViking capture 的传输、响应判定与总闸(批次 1 spec §5.4、§8「capture 条件」
// 「capture 判定」)。正文整备(剥 UI 产物 / 脱敏)的用例在 agent_openviking_redact_test.go。

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"aliang.one/nursorgate/processor/config"
)

// —— capture 传输:httptest 假 MCP 端点 ——

type ovCaptureServer struct {
	mu       sync.Mutex
	auth     string
	calls    int32
	lastBody map[string]interface{}
}

func startOpenVikingCaptureStub(t *testing.T) (*ovCaptureServer, *httptest.Server) {
	t.Helper()
	st := &ovCaptureServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&st.calls, 1)
		st.mu.Lock()
		st.auth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		_ = json.Unmarshal(raw, &body)
		st.lastBody = body
		st.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
	}))
	t.Cleanup(srv.Close)
	return st, srv
}

// setOpenVikingRegistryEntry 在假家目录注册表落一条本平台接线的 openviking 条目
// (带归属标记;无标记且 URL 指向 httptest 的条目按新规则不是 oursReg,capture 不发)。
func setOpenVikingRegistryEntry(t *testing.T, home, endpoint string, headers map[string]string) {
	t.Helper()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: endpoint, Headers: headers, ManagedBy: openVikingManagedBy,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenVikingCaptureRunPostsRemember(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	setOpenVikingRegistryEntry(t, home, srv.URL, map[string]string{"Authorization": "Bearer sk-ov-test"})
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "unused-by-registry"})

	openvikingCaptureRun(context.Background(), "sess-1", "用户的问题", "助手的回答")
	if got := atomic.LoadInt32(&st.calls); got != 1 {
		t.Fatalf("应恰好一次上传, got %d", got)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.auth != "Bearer sk-ov-test" {
		t.Fatalf("Bearer 必须来自注册表条目: %q", st.auth)
	}
	params, _ := st.lastBody["params"].(map[string]interface{})
	if params["name"] != "remember" {
		t.Fatalf("必须调 remember 工具: %v", params)
	}
	args, _ := params["arguments"].(map[string]interface{})
	msgs, _ := args["messages"].([]interface{})
	if len(msgs) != 2 {
		t.Fatalf("应两条消息, got %d", len(msgs))
	}
	m0, _ := msgs[0].(map[string]interface{})
	m1, _ := msgs[1].(map[string]interface{})
	if m0["role"] != "user" || m0["content"] != "用户的问题" ||
		m1["role"] != "assistant" || m1["content"] != "助手的回答" {
		t.Fatalf("消息形态不符: %v %v", m0, m1)
	}
	// 真受理:capture_ok 加一
	cap := openVikingCaptureStatsSnapshot()
	if cap.ok != 1 || cap.lastOutcome != openVikingCaptureAccepted || cap.lastAt == "" {
		t.Fatalf("真受理应记 capture_ok: %+v", cap)
	}
}

func TestOpenVikingCaptureDisabledSilent(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	setOpenVikingRegistryEntry(t, home, srv.URL, nil)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)}) // 显式关
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("显式关闭不得上传, got %d", got)
	}
}

func TestOpenVikingCaptureMissingRegistrySilent(t *testing.T) {
	openVikingIsolated(t)
	st, _ := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("注册表无条目不得上传, got %d", got)
	}
}

// BYO(registry) 态:注册表里是用户手写的、指向别处的条目(无归属标记,URL 也不是
// 平台入口)→ 不是本平台接线的条目,不沉淀。
func TestOpenVikingCaptureSkipsForeignRegistryEntry(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer user-own"},
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("BYO(registry) 态不得上传, got %d", got)
	}
	if cap := openVikingCaptureStatsSnapshot(); cap != (openVikingCaptureStats{}) {
		t.Fatalf("不发请求时各计数不变: %+v", cap)
	}
}

// 升级前写入的存量条目(无归属标记)但指向平台默认入口:仍是本平台的,照常沉淀。
func TestOpenVikingCaptureUsesLegacyUnmarkedPlatformEntry(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	// 目标端点取最近一次成功拿到的端点:这里让「目标端点」= httptest 地址
	openVikingRecordEndpoint(srv.URL)
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer legacy"},
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 1 {
		t.Fatalf("存量平台形态条目应照常沉淀, got %d", got)
	}
}

func TestOpenVikingCaptureEmptyContentSilent(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	setOpenVikingRegistryEntry(t, home, srv.URL, nil)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	openvikingCaptureRun(context.Background(), "s", "  ", "")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("双空正文不得上传, got %d", got)
	}
}

// 记忆总闸(G4 的离线回归钉):调用方 goroutine 读到 seam 为 false 时不发请求、各
// 计数不变;经包装函数(返回完成信号)断言。
func TestOpenVikingCaptureMemoryGate(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	setOpenVikingRegistryEntry(t, home, srv.URL, map[string]string{"Authorization": "Bearer k"})
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})

	<-openvikingCaptureAsyncDone(false, "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("总闸关闭不得上传, got %d", got)
	}
	if cap := openVikingCaptureStatsSnapshot(); cap != (openVikingCaptureStats{}) {
		t.Fatalf("总闸关闭时各计数不变: %+v", cap)
	}
	<-openvikingCaptureAsyncDone(true, "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 1 {
		t.Fatalf("总闸开启照常上传, got %d", got)
	}

	// 包装函数本体:seam 为 false 时同步返回(不发请求、不起 goroutine)。
	prev := agentCoreMemoryEnabledFn
	t.Cleanup(func() { agentCoreMemoryEnabledFn = prev })
	agentCoreMemoryEnabledFn = func() bool { return false }
	atomic.StoreInt32(&st.calls, 0)
	openvikingCaptureAsync("s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("seam 为 false 时 openvikingCaptureAsync 不得上传, got %d", got)
	}
}

// —— 响应判定表(spec §5.4(b)) ——

// startOpenVikingVerdictStub 可编程应答的假端点。
func startOpenVikingVerdictStub(t *testing.T, status int, contentType, body string) (*int32, *httptest.Server) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &calls, srv
}

const ovSSEAccepted = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}}\n\n"

func TestOpenVikingRememberPostVerdictTable(t *testing.T) {
	oldSink := openVikingHealWakeSink
	openVikingHealWakeSink = newOpenVikingWakeSlot()
	t.Cleanup(func() { openVikingHealWakeSink = oldSink })

	cases := []struct {
		name      string
		status    int
		ct, body  string
		closed    bool   // 端点已关(传输错误)
		want      string // 期望分类
		wantErr   string // last_error 应含
		wantNoErr string // last_error 不得含
		wantWake  bool
	}{
		{"传输错误(连不上)", 0, "", "", true, openVikingCaptureFailed, "post ", "", false},
		{"非 200", http.StatusInternalServerError, "application/json", "boom", false, openVikingCaptureFailed, "remember status 500", "", false},
		{"401 触发唤醒", http.StatusUnauthorized, "application/json", "", false, openVikingCaptureFailed, "remember status 401", "", true},
		{"403 触发唤醒", http.StatusForbidden, "application/json", "", false, openVikingCaptureFailed, "remember status 403", "", true},
		{"JSON-RPC error 对象", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"quota exceeded"}}`, false, openVikingCaptureFailed, "quota exceeded", "", false},
		{"JSON-RPC error 无 message 的兜底文案", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"error":{"code":-32001}}`, false, openVikingCaptureFailed, "服务端返回 JSON-RPC error -32001", "", false},
		{"isError 带说明", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"agent not found"}]}}`, false, openVikingCaptureFailed, "agent not found", "", false},
		{"isError 无说明的兜底文案", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[]}}`, false, openVikingCaptureFailed, "服务端返回 isError 且无说明", "", false},
		{"isError 说明截 200 字符", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"` + strings.Repeat("x", 300) + `"}]}}`, false, openVikingCaptureFailed, strings.Repeat("x", 200), strings.Repeat("x", 201), false},
		{"SSE 受理", http.StatusOK, "text/event-stream", ovSSEAccepted, false, openVikingCaptureAccepted, "", "", false},
		{"SSE 里的 error 对象", http.StatusOK, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"error\":{\"code\":1,\"message\":\"sse boom\"}}\n\n", false, openVikingCaptureFailed, "sse boom", "", false},
		{"SSE 里的 isError", http.StatusOK, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"isError\":true,\"content\":[{\"type\":\"text\",\"text\":\"sse fail\"}]}}\n\n", false, openVikingCaptureFailed, "sse fail", "", false},
		{"SSE 里的未产出", http.StatusOK, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"Nothing was committed: no new information\"}]}}\n\n", false, openVikingCaptureUnproductive, "", "", false},
		{"Nothing was committed → 未产出", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"Nothing was committed: no new information"}]}}`, false, openVikingCaptureUnproductive, "", "", false},
		{"受理", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`, false, openVikingCaptureAccepted, "", "", false},
		{"200 声明 JSON 实为 SSE", http.StatusOK, "", ovSSEAccepted, false, openVikingCaptureAccepted, "", "", false},
		{"响应体无法解析", http.StatusOK, "application/json", `not json at all`, false, openVikingCaptureFailed, "响应体无法解析", "", false},
		{"既无 result 也无 error", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1}`, false, openVikingCaptureFailed, "响应体无法解析", "", false},
		{"SSE 里 id 不匹配", http.StatusOK, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[]}}\n\n", false, openVikingCaptureFailed, "响应体无法解析", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			openVikingIsolated(t)
			calls, srv := startOpenVikingVerdictStub(t, tc.status, tc.ct, tc.body)
			if tc.closed {
				srv.Close()
			}
			home := t.TempDir()
			setOpenVikingRegistryEntry(t, home, srv.URL, map[string]string{"Authorization": "Bearer k"})
			setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
			openvikingCaptureRun(context.Background(), "sess", "u", "a")
			if got := atomic.LoadInt32(calls); got != 1 && !tc.closed {
				t.Fatalf("应恰好一次上传, got %d", got)
			}
			cap := openVikingCaptureStatsSnapshot()
			if cap.lastOutcome != tc.want {
				t.Fatalf("分类不符: %+v want %s", cap, tc.want)
			}
			switch tc.want {
			case openVikingCaptureAccepted:
				if cap.ok != 1 || cap.failed != 0 || cap.unproductive != 0 || cap.lastAt == "" || cap.lastError != "" {
					t.Fatalf("受理计数不符: %+v", cap)
				}
			case openVikingCaptureUnproductive:
				if cap.unproductive != 1 || cap.ok != 0 || cap.failed != 0 || cap.lastError != "" {
					t.Fatalf("未产出计数不符: %+v", cap)
				}
			default:
				if cap.failed != 1 || cap.ok != 0 || cap.unproductive != 0 {
					t.Fatalf("失败计数不符: %+v", cap)
				}
				if tc.wantErr != "" && !strings.Contains(cap.lastError, tc.wantErr) {
					t.Fatalf("last_error 应含 %q: %q", tc.wantErr, cap.lastError)
				}
				if tc.wantNoErr != "" && strings.Contains(cap.lastError, tc.wantNoErr) {
					t.Fatalf("isError 说明应截 200 字符: %q", cap.lastError)
				}
			}
			_, woke := openVikingHealWakeSink.take()
			if woke != tc.wantWake {
				t.Fatalf("唤醒不符: woke=%v want=%v", woke, tc.wantWake)
			}
		})
	}
}

// —— §7.5 拨测 ——

func TestOpenVikingProbeHealthURL(t *testing.T) {
	if got := openvikingProbeHealthURL("https://openviking.aliang.xin/mcp"); got != "https://openviking.aliang.xin/health" {
		t.Fatalf("健康端点推导不符: %q", got)
	}
	if got := openvikingProbeHealthURL("https://ov.example/mcp/"); got != "https://ov.example/health" {
		t.Fatalf("尾斜杠形态推导不符: %q", got)
	}
	if got := openvikingProbeHealthURL(""); got != "" {
		t.Fatalf("空入口必须空推导: %q", got)
	}
}

func TestOpenVikingProbeTickTransitions(t *testing.T) {
	openVikingIsolated(t)
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer healthy.Close()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer broken.Close()

	openVikingProbeFails.Store(0)
	openVikingProbeOK.Store(false)

	// 显式关:复位跳过
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	openvikingProbeTick()
	if openVikingProbeOK.Load() {
		t.Fatal("显式关闭不得置健康")
	}

	// 启用+健康:置健康、清零
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	setOpenVikingRegistryEntry(t, t.TempDir(), healthy.URL, nil)
	openvikingProbeTick()
	if !openVikingProbeOK.Load() || openVikingProbeFails.Load() != 0 {
		t.Fatalf("健康探针状态不符: ok=%v fails=%d", openVikingProbeOK.Load(), openVikingProbeFails.Load())
	}

	// 连续失败:计数爬升,第 3 次置不可达
	setOpenVikingRegistryEntry(t, t.TempDir(), broken.URL, nil)
	for i := 1; i <= openVikingProbeFailMax; i++ {
		openvikingProbeTick()
		if int(openVikingProbeFails.Load()) != i {
			t.Fatalf("失败计数不符: want %d got %d", i, openVikingProbeFails.Load())
		}
		if openVikingProbeOK.Load() {
			t.Fatal("失败期不得置健康")
		}
	}

	// 恢复:清零置健康
	setOpenVikingRegistryEntry(t, t.TempDir(), healthy.URL, nil)
	openvikingProbeTick()
	if !openVikingProbeOK.Load() || openVikingProbeFails.Load() != 0 {
		t.Fatalf("恢复后状态不符: ok=%v fails=%d", openVikingProbeOK.Load(), openVikingProbeFails.Load())
	}
}

// 计数序列:受理 → 失败 → 未产出,验证「未产出时 ok/failed/last_error 都不变」与
// 「成功后 last_error 清空」。
func TestOpenVikingCaptureStatsSequence(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	point := func(url string) {
		if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
			Type: "http", URL: url, ManagedBy: openVikingManagedBy,
		}); err != nil {
			t.Fatal(err)
		}
	}

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
	}))
	defer okSrv.Close()
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer badSrv.Close()
	noopSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"Nothing was committed"}]}}`))
	}))
	defer noopSrv.Close()

	point(okSrv.URL)
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if cap := openVikingCaptureStatsSnapshot(); cap.ok != 1 || cap.lastError != "" {
		t.Fatalf("受理: %+v", cap)
	}
	point(badSrv.URL)
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	cap := openVikingCaptureStatsSnapshot()
	if cap.ok != 1 || cap.failed != 1 || cap.lastError == "" || cap.lastOutcome != openVikingCaptureFailed {
		t.Fatalf("失败: %+v", cap)
	}
	point(noopSrv.URL)
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	cap = openVikingCaptureStatsSnapshot()
	if cap.ok != 1 || cap.failed != 1 || cap.unproductive != 1 || cap.lastError == "" || cap.lastOutcome != openVikingCaptureUnproductive {
		t.Fatalf("未产出不改 ok/failed/last_error: %+v", cap)
	}
	point(okSrv.URL)
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	cap = openVikingCaptureStatsSnapshot()
	if cap.ok != 2 || cap.lastError != "" || cap.lastOutcome != openVikingCaptureAccepted {
		t.Fatalf("再次受理清空 last_error: %+v", cap)
	}
}

// failed 但没带原因(err 为 nil):计数与状态照常落,不得 panic。当前所有 failed
// 返回路径都带 err,这条防的是后来者新增路径时漏带——nil 解引用会被 goroutine
// 的 recover 吞掉,capture_failed 不增、原因丢失,恰好抵消计数带来的可见性。
func TestOpenVikingRecordCaptureFailedWithoutError(t *testing.T) {
	openVikingIsolated(t)
	openVikingRecordCapture("s", 1, 0, openVikingRememberResult{outcome: openVikingCaptureFailed})
	cap := openVikingCaptureStatsSnapshot()
	if cap.failed != 1 || cap.lastOutcome != openVikingCaptureFailed || cap.lastError != "" {
		t.Fatalf("failed 且无原因: %+v", cap)
	}
}
