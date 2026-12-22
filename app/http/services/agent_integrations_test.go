package services

// 「MCP 与技能」聚合的单元测试：全部用 t.TempDir 假家目录，绝不碰真机
// ~/.claude / ~/.codex（memory 教训：fixture 写真机家目录会污染开发者
// 仪表盘与真实 CLI 配置）。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aliang.one/nursorgate/processor/config"
)

// writeIntegrationsHome 在假家目录里铺一份最小可用的配置：
//   - ~/.claude.json: 两个 MCP server —— stdio（内核可注入）与 http+headers（v1 跳过）
//   - ~/.codex/config.toml: 一个 codex stdio server（不进内核，恒 not_collected）
//   - ~/.claude/skills/demo/SKILL.md: 一条 user 域 skill
func writeIntegrationsHome(t *testing.T, home string) {
	t.Helper()
	// 注意 URL query 的脱敏阈值是「值长 > 24」才打码（mcpURLQueryRedactMinLen，
	// 短值视为非密钥）——这里故意用一个 40 字符的 token 验证真实契约。
	claudeJSON := `{
  "mcpServers": {
    "shell": {"command": "npx", "args": ["-y", "shell-mcp"], "env": {"SECRET_TOKEN": "super-secret-value"}},
    "remote": {"type": "http", "url": "https://api.example.com/mcp?token=leaked-token-0123456789abcdefghij", "headers": {"Authorization": "Bearer leaked-bearer"}}
  }
}`
	writeIntegrationsFile(t, filepath.Join(home, ".claude.json"), claudeJSON)

	codexToml := "[mcp_servers.docs]\ncommand = \"docs-mcp\"\nargs = [\"--serve\"]\n"
	writeIntegrationsFile(t, filepath.Join(home, ".codex", "config.toml"), codexToml)

	skillMd := "---\nname: demo-skill\ndescription: 演示技能\n---\n\n正文\n"
	writeIntegrationsFile(t, filepath.Join(home, ".claude", "skills", "demo", "SKILL.md"), skillMd)
}

func writeIntegrationsFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestCollectAgentIntegrationsMergesAndMarksKernelState(t *testing.T) {
	home := t.TempDir()
	writeIntegrationsHome(t, home)

	report := collectAgentIntegrations(home)

	byName := map[string]AgentIntegrationMCPServer{}
	for _, srv := range report.MCPServers {
		byName[srv.Name] = srv
	}

	// 1) stdio server：内核采集得到 → injected
	shell, ok := byName["shell"]
	if !ok {
		t.Fatalf("缺少 shell 条目: %+v", report.MCPServers)
	}
	if shell.KernelState != agentIntegrationKernelInjected {
		t.Fatalf("shell 应为 injected，实际 %q", shell.KernelState)
	}
	if shell.Transport != "stdio" {
		t.Fatalf("shell transport 应为 stdio，实际 %q", shell.Transport)
	}
	if shell.ToolPrefix != "mcp__shell__" {
		t.Fatalf("tool_prefix 错误: %q", shell.ToolPrefix)
	}

	// 2) http + 自定义 headers：内核采集到 → injected（2026-11-14 起 headers
	// 由内核 RoundTripper 注入，skipped_headers 状态已随预筛拆除）
	remote, ok := byName["remote"]
	if !ok {
		t.Fatalf("缺少 remote 条目: %+v", report.MCPServers)
	}
	if remote.KernelState != agentIntegrationKernelInjected {
		t.Fatalf("remote 应为 injected，实际 %q", remote.KernelState)
	}

	// 3) codex 配置不进内核 → not_collected
	docs, ok := byName["docs"]
	if !ok {
		t.Fatalf("缺少 docs 条目: %+v", report.MCPServers)
	}
	if docs.KernelState != agentIntegrationKernelNotCollected {
		t.Fatalf("docs 应为 not_collected，实际 %q", docs.KernelState)
	}
	if docs.Source == "" || !strings.Contains(docs.Source, "config") {
		t.Fatalf("docs 来源应含 config，实际 %q", docs.Source)
	}

	// 注入态排前面（排序契约）
	if report.MCPServers[0].KernelState != agentIntegrationKernelInjected {
		t.Fatalf("首条应为 injected，实际 %q", report.MCPServers[0].KernelState)
	}

	// Notes 非空（边界说明必须给用户看到）
	if len(report.Notes) == 0 {
		t.Fatal("Notes 不应为空")
	}
}

func TestCollectAgentIntegrationsRedactsSecrets(t *testing.T) {
	home := t.TempDir()
	writeIntegrationsHome(t, home)

	report := collectAgentIntegrations(home)
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	payload := string(raw)
	// env 值出不去、headers 值出不去、URL query 里的 token 被打码。
	for _, leaked := range []string{"super-secret-value", "leaked-bearer"} {
		if strings.Contains(payload, leaked) {
			t.Fatalf("报告泄漏了敏感值 %q: %s", leaked, payload)
		}
	}
	if strings.Contains(payload, "leaked-token-0123456789abcdefghij") {
		t.Fatalf("URL query 长 token 未打码: %s", payload)
	}
}

func TestCollectAgentIntegrationsSkills(t *testing.T) {
	home := t.TempDir()
	writeIntegrationsHome(t, home)

	report := collectAgentIntegrations(home)
	if len(report.Skills) != 1 {
		t.Fatalf("应扫到 1 条 user 域 skill，实际 %d: %+v", len(report.Skills), report.Skills)
	}
	skill := report.Skills[0]
	if skill.Name != "demo-skill" {
		t.Fatalf("skill 名应取自 frontmatter，实际 %q", skill.Name)
	}
	if skill.Scope != "user" {
		t.Fatalf("scope 应为 user，实际 %q", skill.Scope)
	}
	// 2026-10-31：内核已支持技能注入（agent_ai_agentcore_skills.go），
	// kernel_supported 改为反映全局开关。默认开启 ⇒ 应为 true；关掉总闸时
	// 应为 false。这里用默认配置断言「开着」这一态。
	if !skill.KernelSupported {
		t.Fatal("默认（skills_enabled 未配置）时 kernel_supported 应为 true——内核已支持技能注入")
	}
}

func TestCollectAgentIntegrationsEmptyHome(t *testing.T) {
	// 空家目录：不 panic，两个列表都空，Notes 仍给（用户需要知道为什么空）。
	report := collectAgentIntegrations(t.TempDir())
	if len(report.MCPServers) != 0 || len(report.Skills) != 0 {
		t.Fatalf("空家目录应无条目: %+v", report)
	}
	if len(report.Notes) == 0 {
		t.Fatal("空家目录下 Notes 仍应说明边界")
	}

	// home 为空串：直接返回空报告，不 panic。
	if empty := collectAgentIntegrations(""); len(empty.MCPServers) != 0 || len(empty.Skills) != 0 {
		t.Fatalf("空 home 应返回空报告: %+v", empty)
	}
}

// TestCollectAgentIntegrationsMasterOffMarksDisabled MCP 全局总闸显式关闭时，
// 内核采集面内的条目必须标 disabled（与内核建连前 gate 一致），而不是继续
// 说「已注入」。2026-10-31 验收缺陷：此前 kernel_state 只看采集成员资格，
// 不看总闸——「面板说注入而内核不连」正是本次一致性修法要消灭的误导。
func TestCollectAgentIntegrationsMasterOffMarksDisabled(t *testing.T) {
	home := t.TempDir()
	writeIntegrationsHome(t, home)

	old := config.GetGlobalConfig()
	fals := false
	next := &config.Config{Customer: &config.CustomerConfig{
		AgentCore: &config.AgentCoreTuningConfig{MCPEnabled: &fals},
	}}
	t.Cleanup(func() { config.SetGlobalConfig(old) })
	config.SetGlobalConfig(next)

	report := collectAgentIntegrations(home)
	byName := map[string]AgentIntegrationMCPServer{}
	for _, srv := range report.MCPServers {
		byName[srv.Name] = srv
	}
	// 总闸关闭压过一切：stdio 条目与 http+headers 条目都不再连。
	if got := byName["shell"].KernelState; got != agentIntegrationKernelDisabled {
		t.Fatalf("shell 应为 disabled, got %q", got)
	}
	if got := byName["remote"].KernelState; got != agentIntegrationKernelDisabled {
		t.Fatalf("remote 应为 disabled(总闸压过 headers 注入), got %q", got)
	}
	// codex 条目本就不在内核采集面内，仍是 not_collected。
	if got := byName["docs"].KernelState; got != agentIntegrationKernelNotCollected {
		t.Fatalf("docs 应保持 not_collected, got %q", got)
	}
}

// OpenViking 三条 Note(批次 1 spec §5.10、§8「integrations」):未接线(原因空时用
// 兜底文案)/ 自带未接管 / 记忆总闸暂停;对齐良好且未暂停时一条都不出现。
func TestCollectAgentIntegrationsOpenVikingNotes(t *testing.T) {
	home := t.TempDir()
	useOpenVikingHome(t, home)
	openVikingIsolated(t)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k", Endpoint: "https://cfg.example/mcp"})
	has := func(notes []string, sub string) bool {
		for _, n := range notes {
			if strings.Contains(n, sub) {
				return true
			}
		}
		return false
	}

	// 默认开、从未尝试、注册表无条目:idle + 兜底文案
	notes := collectAgentIntegrations(home).Notes
	if !has(notes, "OpenViking 未接线：尚未完成接线") {
		t.Fatalf("未接线且原因为空应用兜底文案: %v", notes)
	}

	// 失败带原因
	openVikingRecordAttempt(openVikingResultFailed, "", "managed 铸 key 未就绪:未登录,等待登录后重试", time.Now())
	notes = collectAgentIntegrations(home).Notes
	if !has(notes, "OpenViking 未接线：managed 铸 key 未就绪") {
		t.Fatalf("未接线应带出原因: %v", notes)
	}

	// 自带未接管:替换旧的「接入模式手工切换」提示
	openVikingRecordAttempt(openVikingResultBYO, openVikingBYOClaude, "", time.Now())
	notes = collectAgentIntegrations(home).Notes
	if !has(notes, "检测到自带 OpenViking 配置，平台未接管；可在 OpenViking 卡接管。") {
		t.Fatalf("BYO 提示应指向卡片接管出口: %v", notes)
	}
	if has(notes, "接入模式") || has(notes, "OpenViking 未接线") {
		t.Fatalf("旧 BYO 提示须移除,BYO 态不另出未接线: %v", notes)
	}

	// 对齐良好:三条都不出现
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://cfg.example/mcp", ManagedBy: openVikingManagedBy,
	}); err != nil {
		t.Fatal(err)
	}
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now())
	notes = collectAgentIntegrations(home).Notes
	if has(notes, "OpenViking 未接线") || has(notes, "自带 OpenViking") || has(notes, "OpenViking 已暂停") {
		t.Fatalf("对齐良好且未暂停时不得出现这三条: %v", notes)
	}

	// 记忆总闸关闭:已暂停
	prev := agentCoreMemoryEnabledFn
	t.Cleanup(func() { agentCoreMemoryEnabledFn = prev })
	agentCoreMemoryEnabledFn = func() bool { return false }
	notes = collectAgentIntegrations(home).Notes
	if !has(notes, "OpenViking 已暂停：记忆总开关关闭。") {
		t.Fatalf("总闸关闭应提示已暂停: %v", notes)
	}
}

// exclude 清单(批次 1 spec §5.9):privacy_resolve 把 {{ov_privacy:…}} 占位符解析成
// 真实 API key 或 token,不应暴露给模型。exclude 只作用于 agentcore 的消费侧。
func TestOpenVikingExcludeToolsContainPrivacyResolve(t *testing.T) {
	for _, tool := range openVikingExcludeTools {
		if tool == "privacy_resolve" {
			return
		}
	}
	t.Fatalf("privacy_resolve 必须在 exclude 清单内: %v", openVikingExcludeTools)
}
