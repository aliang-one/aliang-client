package services

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"aliang.one/nursorgate/processor/config"
)

func setOpenVikingGlobal(t *testing.T, ov *config.OpenVikingConfig) {
	t.Helper()
	old := config.GetGlobalConfig()
	customer := &config.CustomerConfig{}
	if ov != nil {
		customer.OpenViking = ov
	}
	config.SetGlobalConfig(&config.Config{Customer: customer})
	t.Cleanup(func() { config.SetGlobalConfig(old) })
}

func readOpenVikingClaudeRaw(t *testing.T, home string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func writeOpenVikingClaudeRaw(t *testing.T, home, content string) {
	t.Helper()
	path := filepath.Join(home, ".claude.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func openVikingClaudeEntryFrom(t *testing.T, home string) (map[string]interface{}, bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		MCPServers map[string]map[string]interface{} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	e, ok := root.MCPServers["openviking"]
	return e, ok
}

// 默认开(2026-11-26 产品拍板):enabled 未设=整层开。managed 模式两个凭据来源
// 都为空 → 不发请求、以「managed 铸 key 未就绪」记失败,三处都不落(不静默半
// 接线)。批次 1 起走两段式新入口并显式把凭据置空(磁盘回落最终会读真实会话库,
// 登录过的开发机上不置空就会真发请求)。
func TestOpenVikingEnabledByDefaultManagedSkips(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingGlobal(t, nil)
	h := newOpenVikingHarness(home)
	h.deps.forwardedAuth = func() string { return "" }
	h.deps.diskAuth = func() string { return "" }
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "managed 铸 key 未就绪") {
		t.Fatalf("默认开+managed 未就绪必须返回跳过语义错误: %+v", out)
	}
	if h.fetchCount() != 0 {
		t.Fatalf("无凭据不得发请求: %d", h.fetchCount())
	}
	if _, err := os.Stat(filepath.Join(home, ".aliang", "mcp.json")); !os.IsNotExist(err) {
		t.Fatalf("铸 key 未就绪不得创建注册表文件: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("铸 key 未就绪不得创建 claude.json: %v", err)
	}
}

// 显式 false=整层关:无既有条目 → 三处都不落(清理对齐为幂等 no-op)。
func TestOpenVikingExplicitlyDisabledCreatesNothing(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".aliang", "mcp.json")); !os.IsNotExist(err) {
		t.Fatalf("显式关不得创建注册表文件: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("显式关不得创建 claude.json: %v", err)
	}
}

// 显式关 + 外来 claude 条目 → 保留不劫持。
func TestOpenVikingDisabledKeepsForeignClaudeEntry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	foreign := `{"mcpServers":{"openviking":{"type":"http","url":"https://my-own.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`
	writeOpenVikingClaudeRaw(t, home, foreign)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != foreign {
		t.Fatalf("外来条目必须原样保留:\nwant=%s\ngot=%s", foreign, got)
	}
}

// 卡片自带开启:注册表条目(http+Bearer+管理面裁剪+归属标记)、codex 托管块
// (headers inline 透传)、claude 条目三处齐落。
func TestOpenVikingBYORegistersAllThreeSurfaces(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "https://ov.example.com/mcp", "sk-test-123")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	// 注册表:条目形态+exclude_tools+归属标记
	root, _, err := loadAliangMCPRegistryRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	servers, _ := root["servers"].(map[string]interface{})
	raw, err := json.Marshal(servers["openviking"])
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Type         string            `json:"type"`
		URL          string            `json:"url"`
		Headers      map[string]string `json:"headers"`
		ExcludeTools []string          `json:"exclude_tools"`
		ManagedBy    string            `json:"managed_by"`
	}
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Type != "http" || entry.URL != "https://ov.example.com/mcp" ||
		entry.Headers["Authorization"] != "Bearer sk-test-123" {
		t.Fatalf("注册表条目形态不符: %s", raw)
	}
	if len(entry.ExcludeTools) != len(openVikingExcludeTools) {
		t.Fatalf("exclude_tools 管理面裁剪缺失: %v", entry.ExcludeTools)
	}
	if entry.ManagedBy != openVikingManagedBy {
		t.Fatalf("接线写入的条目必须带归属标记: %s", raw)
	}
	// codex 托管块:inline http_headers(§7.6 透传),无子表头形态
	codex, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	ct := string(codex)
	if !strings.Contains(ct, "[mcp_servers.aliang-mcp-openviking]") ||
		!strings.Contains(ct, `http_headers = {"Authorization" = "Bearer sk-test-123"}`) ||
		strings.Contains(ct, "[mcp_servers.aliang-mcp-openviking.http_headers]") {
		t.Fatalf("codex 托管块形态不符: %s", ct)
	}
	// claude 条目
	e, ok := openVikingClaudeEntryFrom(t, home)
	if !ok || e["url"] != "https://ov.example.com/mcp" {
		t.Fatalf("claude 条目缺失或形态不符: %v", e)
	}
}

// 幂等:二次 ensure 不改写任何面。
func TestOpenVikingEnsureIdempotent(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "https://ov.example.com/mcp", "k1")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	claudeBefore := readOpenVikingClaudeRaw(t, home)
	codexBefore, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != claudeBefore {
		t.Fatalf("claude.json 必须幂等:\nbefore=%s\ngot=%s", claudeBefore, got)
	}
	if got, _ := os.ReadFile(filepath.Join(home, ".codex", "config.toml")); !bytes.Equal(codexBefore, got) {
		t.Fatalf("codex config 必须幂等")
	}
}

// 卡片自带态 + claude 既有同名条目内容不同(用户自有)→ 不动并置提示;注册表与
// codex 块仍按真值。
func TestOpenVikingBYOForeignClaudeEntryKept(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	foreign := `{"other":1,"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`
	writeOpenVikingClaudeRaw(t, home, foreign)
	setOpenVikingCard(t, "https://ov.example.com/mcp", "k1")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	e, ok := openVikingClaudeEntryFrom(t, home)
	if !ok || e["url"] != "https://mine.example/mcp" {
		t.Fatalf("BYO claude 条目必须原样保留: %v", e)
	}
	raw, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"other":1`) {
		t.Fatalf("claude.json 其余顶层键必须原样保留: %s", raw)
	}
	// 注册表与 codex 块仍按真值落
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); err != nil {
		t.Fatalf("codex 托管块必须落: %v", err)
	}
	// 新语义:提示态落 byo_surface=claude,结果 ok(不算失败)
	rec := openVikingRecordLoad()
	if rec.byoSurface != openVikingBYOClaude || rec.result != openVikingResultOK || rec.lastError != "" {
		t.Fatalf("卡片自带态用户自有 claude 条目应落提示态: %+v", rec)
	}
}

// 关闭:本平台三面齐拆;外来 claude 条目保留。
func TestOpenVikingDisableRemovesOwnedSurfaces(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "", "k1")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if _, ok := openVikingClaudeEntryFrom(t, home); !ok {
		t.Fatal("前置:开启后 claude 条目应存在")
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if _, ok := openVikingClaudeEntryFrom(t, home); ok {
		t.Fatal("关闭后 claude 条目必须移除")
	}
	// codex 托管块摘除后文件可能残留为空壳(同步器只摘块不删文件),断言内容
	codexRaw, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(codexRaw), "aliang-mcp-openviking") {
		t.Fatalf("关闭后 codex 托管块必须摘除: %s", codexRaw)
	}
	root, _, err := loadAliangMCPRegistryRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	if servers, _ := root["servers"].(map[string]interface{}); len(servers) != 0 {
		t.Fatalf("关闭后注册表必须空: %v", servers)
	}
}

// 关闭 + 外来条目(不带 Authorization 头,对照值为空)→ 绝不被删。
func TestOpenVikingDisableKeepsForeignClaudeEntry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	foreign := `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp"}}}`
	writeOpenVikingClaudeRaw(t, home, foreign)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != foreign {
		t.Fatalf("外来条目必须原样保留:\nwant=%s\ngot=%s", foreign, got)
	}
}

// setOpenVikingManagedWithAgentServer 托管配置(默认端点)+ 指定 agent_server。
func setOpenVikingManagedWithAgentServer(t *testing.T, agentServer string) {
	t.Helper()
	old := config.GetGlobalConfig()
	config.SetGlobalConfig(&config.Config{
		Core:     &config.CoreConfig{AgentServer: agentServer},
		Customer: &config.CustomerConfig{OpenViking: &config.OpenVikingConfig{Enabled: boolPtr(true)}},
	})
	t.Cleanup(func() { config.SetGlobalConfig(old) })
}

// managed 模式:agent_server 未配置 → 诚实报错走跳过语义,三处不落(凭据阶段的
// 错误前缀不变;显式注入哑凭据)。
func TestOpenVikingManagedSkipsWhenEndpointUnset(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManagedWithAgentServer(t, "")
	h := newOpenVikingHarness(home)
	h.deps.fetchCredential = fetchOpenVikingCredential
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "managed 铸 key 未就绪") {
		t.Fatalf("managed 未就绪必须返回跳过语义错误: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("准备失败不得写 claude.json: %v", err)
	}
}

// managed 全链(spec §7.1):铸 key 端点受理 → 三面按签发 key/endpoint 落齐。
// 要求真拨通 httptest 铸 key 端点。
func TestOpenVikingManagedMintsViaCredentialEndpoint(t *testing.T) {
	openVikingIsolated(t)
	var gotAuth atomic.Value
	var gotDeviceID atomic.Value
	credSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization"))
		gotDeviceID.Store(r.Header.Get("X-Aliang-Device-ID"))
		if r.Method != http.MethodPost || r.URL.Path != "/api/agent/openviking/credential" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","endpoint":"https://ov-minted.example/mcp","api_key":"sk-ov-minted"}`))
	}))
	defer credSrv.Close()
	home := t.TempDir()
	setOpenVikingManagedWithAgentServer(t, credSrv.URL)
	h := newOpenVikingHarness(home)
	h.deps.fetchCredential = fetchOpenVikingCredential
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK {
		t.Fatalf("managed 全链必须 ok: %+v", out)
	}
	// 签发 endpoint 覆盖配置缺省(凭据签发方是真值)
	e, ok := openVikingClaudeEntryFrom(t, home)
	if !ok || e["url"] != "https://ov-minted.example/mcp" {
		t.Fatalf("claude 条目应使用签发 endpoint: %v", e)
	}
	root, _, err := loadAliangMCPRegistryRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	servers, _ := root["servers"].(map[string]interface{})
	raw, _ := json.Marshal(servers["openviking"])
	if !strings.Contains(string(raw), "sk-ov-minted") {
		t.Fatalf("注册表应持有签发 key: %s", raw)
	}
	// 设备 JWT 与设备 ID 附带契约:注入的哑凭据原样成为头值
	if s, _ := gotAuth.Load().(string); s != "Bearer dummy-token" {
		t.Fatalf("认证头必须来自注入的凭据来源: %q", s)
	}
	if s, _ := gotDeviceID.Load().(string); s != "dev-test" {
		t.Fatalf("设备身份头必须来自注入的 deviceID 来源: %q", s)
	}
}

// 2026-12-04 基址缺陷回归钉:credential 调用必须走 AgentBaseURL
// (PhoneServer 面),不得回落 APIBaseURL(官网 Go 后端没有该路由,拨错
// 恒 404——172.16.0.112/LQ 客户机 core log 实锤)。
func TestOpenVikingCredentialDialsAgentServerNotAPIServer(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManagedWithAgentServer(t, "https://agentserver.example.invalid") // 拨不出去=真值在错误信息里
	old := config.GetGlobalConfig()
	next := *old
	next.Core = &config.CoreConfig{
		APIServer:   "https://backend.example.invalid", // 被打到这里=回归
		AgentServer: "https://agentserver.example.invalid",
	}
	config.SetGlobalConfig(&next)
	h := newOpenVikingHarness(home)
	h.deps.fetchCredential = fetchOpenVikingCredential
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed {
		t.Fatalf("不可达端点必须返回跳过语义错误: %+v", out)
	}
	if strings.Contains(out.Err, "backend.example.invalid") {
		t.Fatalf("credential 调用不得拨 api_server(官网后端无此路由): %v", out.Err)
	}
	if !strings.Contains(out.Err, "agentserver.example.invalid") {
		t.Fatalf("credential 调用应拨 agent_server: %v", out.Err)
	}
}

// 生效助手:默认开(2026-11-26 翻转)、显式 false 才关、端点缺省回落、mode
// 归一(未知值按 managed)。
func TestEffectiveOpenVikingHelpers(t *testing.T) {
	var nilCfg *config.Config
	if !nilCfg.EffectiveOpenVikingEnabled() {
		t.Fatal("nil config 必须默认开")
	}
	if ep := nilCfg.EffectiveOpenVikingEndpoint(); ep != config.OpenVikingDefaultEndpoint {
		t.Fatalf("nil config 端点必须回落平台默认: %q", ep)
	}
	setOpenVikingGlobal(t, nil)
	cfg := config.GetGlobalConfig()
	if !cfg.EffectiveOpenVikingEnabled() {
		t.Fatal("Enabled 缺省必须开")
	}
	if ep := cfg.EffectiveOpenVikingEndpoint(); ep != config.OpenVikingDefaultEndpoint {
		t.Fatalf("段缺省端点必须回落平台默认: %q", ep)
	}
	if m := cfg.EffectiveOpenVikingMode(); m != "managed" {
		t.Fatalf("缺省 mode 必须 managed, got %q", m)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	cfg = config.GetGlobalConfig()
	if cfg.EffectiveOpenVikingEnabled() {
		t.Fatal("显式 false 必须关")
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "BYO"})
	cfg = config.GetGlobalConfig()
	if !cfg.EffectiveOpenVikingEnabled() {
		t.Fatal("显式开启必须生效")
	}
	if m := cfg.EffectiveOpenVikingMode(); m != "byo" {
		t.Fatalf("mode 大小写归一失败: %q", m)
	}
	if ep := cfg.EffectiveOpenVikingEndpoint(); ep != config.OpenVikingDefaultEndpoint {
		t.Fatalf("端点缺省回落失败: %q", ep)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "wat", Endpoint: "  https://x/mcp  "})
	cfg = config.GetGlobalConfig()
	if m := cfg.EffectiveOpenVikingMode(); m != "managed" {
		t.Fatalf("未知 mode 必须按 managed: %q", m)
	}
	if ep := cfg.EffectiveOpenVikingEndpoint(); ep != "https://x/mcp" {
		t.Fatalf("端点必须 trim: %q", ep)
	}
}

// deepMerge 专项回归(§11.2-8):patch 只带 openviking.enabled 不丢
// endpoint/api_key/mode 现值(缺键 preserve)。
func TestCustomerDeepMergePreservesOpenVikingFields(t *testing.T) {
	base := map[string]interface{}{
		"openviking": map[string]interface{}{
			"enabled":  false,
			"endpoint": "https://ov.example.com/mcp",
			"mode":     "byo",
			"api_key":  "sk-keep",
		},
	}
	patch := map[string]interface{}{
		"openviking": map[string]interface{}{"enabled": true},
	}
	merged := deepMergeJSONObjects(base, patch)
	ov, _ := merged["openviking"].(map[string]interface{})
	if ov == nil {
		t.Fatal("openviking 段丢失")
	}
	if v, _ := ov["enabled"].(bool); !v {
		t.Fatalf("enabled 应翻真: %v", ov)
	}
	if ov["endpoint"] != "https://ov.example.com/mcp" || ov["api_key"] != "sk-keep" || ov["mode"] != "byo" {
		t.Fatalf("缺键必须 preserve: %v", ov)
	}
}

// BYO 提示态落 byo_surface,status 的 byo_detected 与之一致。
func TestOpenVikingBYOSurfaceFlaggedInStatus(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	useOpenVikingHome(t, home)
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp"}}}`)
	setOpenVikingCard(t, "https://ov.example.com/mcp", "k1")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	rec := openVikingRecordLoad()
	if rec.byoSurface != openVikingBYOClaude {
		t.Fatalf("用户自有 claude 条目必须落 byo_surface=claude: %+v", rec)
	}
	st := openVikingBuildStatus(home)
	if st.ByoDetected != (st.ByoSurface != "") || st.ByoSurface != openVikingBYOClaude {
		t.Fatalf("byo_detected 必须与 byo_surface 一致: %+v", st)
	}
	if st.WiringState != openVikingWiringOK {
		t.Fatalf("提示态(注册表已对齐)的 wiring_state 必须是 ok: %+v", st)
	}
}

// capture 触发门(§7.3「MCP 建连健康」):拨测判死(连败≥阈值)时静默不上传。
func TestOpenVikingCaptureGatedByProbeHealth(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	setOpenVikingRegistryEntry(t, home, srv.URL, nil)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	openVikingProbeFails.Store(int32(openVikingProbeFailMax)) // 判死态
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("拨测判死不得上传, got %d", got)
	}
	openVikingProbeFails.Store(0) // 复位,恢复后应续流
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 1 {
		t.Fatalf("恢复后应续流, got %d", got)
	}
}
