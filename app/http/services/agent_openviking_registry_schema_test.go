package services

// 归属标记(managed_by)与指纹(claude_key_sha256)的注册表 schema 单测
// (OpenViking 批次 1 spec §5.5「注册表 schema 增量」、§8「归属标记与指纹」)。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readRegistryServerRaw 读注册表里某条目的原始 map(未经任何归一)。
func readRegistryServerRaw(t *testing.T, home, name string) map[string]interface{} {
	t.Helper()
	root, existed, err := loadAliangMCPRegistryRoot(home)
	if err != nil || !existed {
		t.Fatalf("load registry: existed=%v err=%v", existed, err)
	}
	servers, _ := root["servers"].(map[string]interface{})
	raw, ok := servers[name].(map[string]interface{})
	if !ok {
		t.Fatalf("条目 %s 不存在或非对象: %#v", name, servers[name])
	}
	return raw
}

// 写入口带上两个字段 → 落盘往返保留,强类型读通道与原始条目读都能取回。
func TestAliangMCPServerEntryRoundTripKeepsOwnershipFields(t *testing.T) {
	home := t.TempDir()
	if err := upsertAliangMCPServerForTest(home, "openviking", aliangMCPServerEntry{
		Type: "http", URL: "https://ov.example/mcp", ManagedBy: "openviking", ClaudeKeySha256: "fp-123",
	}); err != nil {
		t.Fatal(err)
	}
	raw := readRegistryServerRaw(t, home, "openviking")
	if raw["managed_by"] != "openviking" || raw["claude_key_sha256"] != "fp-123" {
		t.Fatalf("归属字段必须随条目落盘: %#v", raw)
	}
	typed := aliangMCPEnabledEntries(home)["openviking"]
	if typed.ManagedBy != "openviking" || typed.ClaudeKeySha256 != "fp-123" {
		t.Fatalf("强类型读通道必须取回归属字段: %+v", typed)
	}
	got, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), "openviking")
	if err != nil || !existed || got == nil || got.ManagedBy != "openviking" || got.ClaudeKeySha256 != "fp-123" {
		t.Fatalf("原始条目读必须取回归属字段: existed=%v got=%+v err=%v", existed, got, err)
	}
}

// 原始条目读:已停用的条目照样读得出(归属判定不能只看启用条目);类型不符的
// 字段留零值、其余照收;条目不存在与文件缺失都不报错。
func TestAliangMCPRawEntryAtReadsDisabledAndMalformed(t *testing.T) {
	home := t.TempDir()
	writeRegistryFile(t, home, `{"version":1,"servers":{
	  "openviking":{"type":"http","url":"https://ov.example/mcp","enabled":false,"managed_by":"openviking","claude_key_sha256":"fp-x"},
	  "broken":{"type":"http","url":"https://b.example/mcp","enabled":"yes","managed_by":"openviking"}}}`)
	got, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), "openviking")
	if err != nil || !existed || got == nil {
		t.Fatalf("停用条目必须读得出: existed=%v got=%+v err=%v", existed, got, err)
	}
	if got.enabled() {
		t.Fatal("enabled=false 必须如实反映")
	}
	if got.ManagedBy != "openviking" || got.ClaudeKeySha256 != "fp-x" || got.URL != "https://ov.example/mcp" {
		t.Fatalf("停用条目字段不符: %+v", got)
	}
	broken, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), "broken")
	if err != nil || !existed || broken == nil {
		t.Fatalf("畸形条目按 best-effort 读: existed=%v got=%+v err=%v", existed, broken, err)
	}
	if broken.URL != "https://b.example/mcp" || broken.ManagedBy != "openviking" {
		t.Fatalf("畸形条目的合法字段必须照收: %+v", broken)
	}
	if _, existed, err = aliangMCPRawEntryAt(aliangMCPRegistryPath(home), "ghost"); err != nil || existed {
		t.Fatalf("不存在的条目: existed=%v err=%v", existed, err)
	}
	if _, existed, err = aliangMCPRawEntryAt(filepath.Join(t.TempDir(), ".aliang", "mcp.json"), "openviking"); err != nil || existed {
		t.Fatalf("文件缺失按不存在处理: existed=%v err=%v", existed, err)
	}
}

// PUT 不信任客户端(两种路径都验):编辑(改 URL)与启停(enabled=false)后
// managed_by 被清零;claude_key_sha256 保留既有条目上的现值,请求体里的值被忽略。
func TestUpsertAliangMCPServerPUTKeepsFingerprintClearsManagedBy(t *testing.T) {
	seed := func(t *testing.T) string {
		home := t.TempDir()
		old := mcpRegistryHome
		mcpRegistryHome = func() string { return home }
		t.Cleanup(func() { mcpRegistryHome = old })
		writeRegistryFile(t, home, `{"version":1,"servers":{"openviking":{"type":"http",
		  "url":"https://ov.example/mcp","headers":{"Authorization":"Bearer k1"},
		  "managed_by":"openviking","claude_key_sha256":"fp-existing"}}}`)
		return home
	}
	spoof := func() AliangMCPServerRequest {
		return AliangMCPServerRequest{
			Type: "http", URL: "https://ov.example/mcp", Headers: map[string]string{"Authorization": "Bearer k1"},
			ManagedBy: "openviking", ClaudeKeySha256: "fp-spoofed",
		}
	}

	// 编辑路径
	home := seed(t)
	req := spoof()
	req.URL = "https://ov.example/other"
	if res := (&AgentService{}).UpsertAliangMCPServer("openviking", req); res.RegistryErr != "" {
		t.Fatalf("PUT 编辑失败: %s", res.RegistryErr)
	}
	raw := readRegistryServerRaw(t, home, "openviking")
	if _, has := raw["managed_by"]; has {
		t.Fatalf("PUT 后 managed_by 必须被清零: %#v", raw)
	}
	if raw["claude_key_sha256"] != "fp-existing" {
		t.Fatalf("PUT 必须保留既有指纹、忽略请求体里的值: %#v", raw)
	}

	// 启停路径(注册表页把原始条目原样回传 + enabled=false)
	home2 := seed(t)
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home2 }
	t.Cleanup(func() { mcpRegistryHome = old })
	req2 := spoof()
	disabled := false
	req2.Enabled = &disabled
	if res := (&AgentService{}).UpsertAliangMCPServer("openviking", req2); res.RegistryErr != "" {
		t.Fatalf("PUT 启停失败: %s", res.RegistryErr)
	}
	raw2 := readRegistryServerRaw(t, home2, "openviking")
	if _, has := raw2["managed_by"]; has {
		t.Fatalf("启停后 managed_by 必须被清零: %#v", raw2)
	}
	if raw2["claude_key_sha256"] != "fp-existing" {
		t.Fatalf("启停后指纹必须保留现值: %#v", raw2)
	}

	// 新增条目(无既有)不得凭请求体带入指纹
	home3 := t.TempDir()
	old3 := mcpRegistryHome
	mcpRegistryHome = func() string { return home3 }
	t.Cleanup(func() { mcpRegistryHome = old3 })
	if res := (&AgentService{}).UpsertAliangMCPServer("openviking", spoof()); res.RegistryErr != "" {
		t.Fatalf("PUT 新增失败: %s", res.RegistryErr)
	}
	raw3 := readRegistryServerRaw(t, home3, "openviking")
	if _, has := raw3["managed_by"]; has {
		t.Fatalf("新增条目不得带入 managed_by: %#v", raw3)
	}
	if _, has := raw3["claude_key_sha256"]; has {
		t.Fatalf("新增条目不得带入指纹: %#v", raw3)
	}
}

// claude 档 MCP 配置(合并产物)不含这两个字段。
func TestClaudeTierMCPArgsStripsOwnershipFields(t *testing.T) {
	home := t.TempDir()
	swapClaudeTierHome(t, home)
	_ = upsertAliangMCPServerForTest(home, "openviking", aliangMCPServerEntry{
		Type: "http", URL: "https://ov.example/mcp",
		Headers:   map[string]string{"Authorization": "Bearer k1"},
		ManagedBy: "openviking", ClaudeKeySha256: "fp-x",
	})
	policy := agentAIClaudeRemotePolicy{projectMCPTrusted: false}
	flags, cleanup, err := claudeTierMCPArgs(policy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	servers := claudeTierPayloadServerNames(t, flags, cleanup)
	entry := servers["openviking"]
	if entry == nil || entry["url"] != "https://ov.example/mcp" {
		t.Fatalf("payload 必须含注册表条目: %#v", servers)
	}
	if _, has := entry["managed_by"]; has {
		t.Fatalf("managed_by 不得进 claude 载荷: %v", entry)
	}
	if _, has := entry["claude_key_sha256"]; has {
		t.Fatalf("claude_key_sha256 不得进 claude 载荷: %v", entry)
	}
	if _, has := entry["headers"]; !has {
		t.Fatalf("基础字段必须保留: %v", entry)
	}
}

// codex 托管块只输出 url / headers / command / args / env。
func TestCodexManagedBlockOmitsOwnershipFields(t *testing.T) {
	home := t.TempDir()
	if err := upsertAliangMCPServerForTest(home, "openviking", aliangMCPServerEntry{
		Type: "http", URL: "https://ov.example/mcp",
		Headers:         map[string]string{"Authorization": "Bearer k1"},
		ManagedBy:       "openviking",
		ClaudeKeySha256: "fp-x",
	}); err != nil {
		t.Fatal(err)
	}
	if err := applyAliangMCPCodexSyncForTest(home); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	ct := string(raw)
	if strings.Contains(ct, "managed_by") || strings.Contains(ct, "claude_key_sha256") {
		t.Fatalf("codex 托管块不得携带归属字段: %s", ct)
	}
	if !strings.Contains(ct, `[mcp_servers.aliang-mcp-openviking]`) || !strings.Contains(ct, "https://ov.example/mcp") {
		t.Fatalf("codex 托管块基础输出缺失: %s", ct)
	}
}
