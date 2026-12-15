package services

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Windows .cmd 护栏(与 TestClaudeApprovalHookSettingsArgsFreeOfCmdMetachars 同款,
// 字符集取并集,再加双引号与换行):claude CLI 在 Windows 上经 .cmd shim 由
// cmd.exe 调起,--append-system-prompt 的值走 argv,cmd.exe 对这些字符有特殊含义
// (双引号会翻转引号状态)。任何人往身份块里加这些字符,Windows 链路即断。
func TestProductKnowledgeIdentityPromptWindowsShimSafe(t *testing.T) {
	got := productKnowledgeIdentityPrompt()
	for _, ch := range []byte{'&', '%', '|', '<', '>', '^', '!', '"'} {
		if strings.IndexByte(got, ch) >= 0 {
			t.Errorf("身份块含 cmd.exe 元字符 %q", string(ch))
		}
	}
	if strings.ContainsAny(got, "\r\n") {
		t.Error("身份块必须是单段落,不含换行")
	}
	for i := 0; i < len(got); i++ {
		if got[i] >= utf8.RuneSelf {
			t.Fatalf("身份块必须是纯 ASCII:第 %d 字节 = %#x", i, got[i])
		}
	}
	if n := utf8.RuneCountInString(got); n > productKnowledgeIdentityPromptMaxRunes {
		t.Errorf("身份块 %d rune,超过上限 %d", n, productKnowledgeIdentityPromptMaxRunes)
	}
	// spec §5.2 的四件事都要说到。
	for _, want := range []string{
		"Aliang Agent",
		"aliangcode",
		"AliangCode",
		"not a program to search for",
		"aliang-",
		"SKILL.md",
		"another product's conventions",
		"claude_desktop_config.json",
		"say so plainly instead of guessing",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("身份块缺要素 %q:\n%s", want, got)
		}
	}
	// 内容确定(不依赖任何开关):两次产出逐字节一致,护 prompt cache。
	if again := productKnowledgeIdentityPrompt(); again != got || got != productKnowledgeIdentityPromptText {
		t.Fatal("身份块内容必须确定")
	}
}

// 身份块在前、以单个空格接 option 围栏提示,整值不含换行(spec §4)。
func TestClaudeAppendSystemPromptSingleSpaceJoin(t *testing.T) {
	got := claudeAppendSystemPrompt()
	if want := productKnowledgeIdentityPrompt() + " " + agentAIOptionSystemPrompt; got != want {
		t.Fatalf("整值应为「身份块 + 一个空格 + option 围栏提示」")
	}
	if strings.ContainsAny(got, "\r\n") {
		t.Error("--append-system-prompt 的整值不得含换行")
	}
}

// productKnowledgeAppendSystemPromptValue 取 tool.args 里 --append-system-prompt 的值。
func productKnowledgeAppendSystemPromptValue(t *testing.T, tool *agentAITool) string {
	t.Helper()
	for i := 0; i+1 < len(tool.args); i++ {
		if tool.args[i] == "--append-system-prompt" {
			return tool.args[i+1]
		}
	}
	t.Fatal("args 里没有 --append-system-prompt")
	return ""
}

// 非 goal 路径下,--append-system-prompt 的整值不含换行,且等于新产出函数
// (Windows .cmd 路径:prompt 走 stdin,该值是 args 里的自由文本面)。
func TestClaudeToolAppendSystemPromptNonGoalHasNoNewline(t *testing.T) {
	tool := newClaudeCodeAIToolForOS("windows", "claude", `C:\Users\u\AppData\Roaming\npm\claude.cmd`, "explore only", "", "", "")
	got := productKnowledgeAppendSystemPromptValue(t, tool)
	if got != claudeAppendSystemPrompt() {
		t.Fatalf("--append-system-prompt 的值应为 claudeAppendSystemPrompt()")
	}
	if strings.ContainsAny(got, "\r\n") {
		t.Error("非 goal 路径的整值不得含换行")
	}
}

// goal 路径:身份块在前 → option 围栏提示 → goal 段;各恰好出现一次(没有重复拼接)。
func TestClaudeAppendSystemPromptGoalSuffixOrder(t *testing.T) {
	tool := newClaudeCodeAIToolForOS("windows", "claude", `C:\Users\u\AppData\Roaming\npm\claude.cmd`, "task", "", "", "")
	got := productKnowledgeAppendSystemPromptValue(t, withGoalTaskReportSystemPrompt(tool))

	identity := productKnowledgeIdentityPrompt()
	idIdx := strings.Index(got, identity)
	optIdx := strings.Index(got, agentAIOptionSystemPrompt)
	goalIdx := strings.Index(got, goalTaskReportSystemPrompt)
	if idIdx != 0 || optIdx <= idIdx || goalIdx <= optIdx {
		t.Fatalf("顺序应为 身份块 → option 提示 → goal 段: id=%d opt=%d goal=%d", idIdx, optIdx, goalIdx)
	}
	if got != claudeAppendSystemPrompt()+goalTaskReportSystemPrompt {
		t.Fatalf("goal 段应追加在 claudeAppendSystemPrompt() 之后")
	}
	if strings.Count(got, agentAIOptionSystemPrompt) != 1 || strings.Count(got, goalTaskReportSystemPrompt) != 1 {
		t.Fatal("option 提示与 goal 段各恰好出现一次")
	}
}

// argv 预算(spec §8):按最坏组合断言同一条命令行上的自由文本面总量——
// option 围栏提示 + goal 段 + 身份块 + --settings JSON + 其余固定参数(可执行
// 路径、固定旗标、--plugin-dir、--mcp-config 临时文件路径、--model 等,按约 1K 计)。
// 实测约 5.7K,按身份块硬上限最坏约 6.1K;上限写成 7168(留约 1K 余量,低于
// cmd.exe 的 8191 字符上限)。
func TestClaudeAppendSystemPromptArgvBudget(t *testing.T) {
	const budget = 7168
	const fixedOverhead = 1024
	tool := withGoalTaskReportSystemPrompt(newClaudeCodeAIToolForOS("windows", "claude", `C:\Users\u\AppData\Roaming\npm\claude.cmd`, "task", "sonnet", "high", ""))
	argv := 0
	for _, a := range tool.args {
		argv += len(a) + 1
	}
	// --settings JSON 走生产序列化出口(与 withClaudeApprovalHook 同款),取两种策略的较大者。
	run := agentAIRun{sessionID: "sess-1", messageID: "msg-1", approvalToken: strings.Repeat("ab", 16)}
	settingsMax := 0
	for _, strategy := range []claudeApprovalHookStrategy{claudeApprovalHookPreToolUseCommand, claudeApprovalHookPermissionRequestHTTP} {
		settings, err := claudeApprovalHookSettings(strategy, run)
		if err != nil {
			t.Fatalf("strategy=%s 构建失败: %v", strategy, err)
		}
		raw, err := marshalClaudeApprovalHookSettings(settings)
		if err != nil {
			t.Fatalf("strategy=%s 序列化失败: %v", strategy, err)
		}
		if len(raw) > settingsMax {
			settingsMax = len(raw)
		}
	}
	total := argv + len("--settings") + 1 + settingsMax + fixedOverhead
	t.Logf("argv=%d settings=%d identity=%d total=%d budget=%d", argv, settingsMax, len(productKnowledgeIdentityPrompt()), total, budget)
	if total > budget {
		t.Errorf("最坏组合的命令行预算 %d 超过上限 %d", total, budget)
	}
}

// agentcore:身份块在第一段身份句之后、<env> 之前;同一配置两次产出逐字节一致。
// 主 run 与子 agent 都调 agentCoreSystemPromptWithContext,所以一处断言覆盖两条路径。
func TestAgentCoreSystemPromptCarriesProductKnowledgeIdentity(t *testing.T) {
	dir := t.TempDir()
	prompt := agentCoreSystemPrompt(dir)
	identity := productKnowledgeIdentityPrompt()

	nameIdx := strings.Index(prompt, "You are Aliang Agent")
	idIdx := strings.Index(prompt, identity)
	envIdx := strings.Index(prompt, "<env>")
	if nameIdx < 0 || idIdx < 0 || envIdx < 0 || !(nameIdx < idIdx && idIdx < envIdx) {
		t.Fatalf("身份块应位于第一段身份句之后、<env> 之前: name=%d id=%d env=%d", nameIdx, idIdx, envIdx)
	}
	if strings.Count(prompt, identity) != 1 {
		t.Fatal("身份块只应出现一次")
	}
	// 身份块与首段同属一个段落:两者之间没有空行。
	if head := prompt[nameIdx:idIdx]; strings.Contains(head, "\n\n") {
		t.Fatal("身份块应紧跟第一段身份句(同一段落,单个空格拼接)")
	}
	if again := agentCoreSystemPrompt(dir); again != prompt {
		t.Fatal("同一配置两次产出的 system prompt 应逐字节一致(护 prompt cache)")
	}
	// 既有要素不被挤掉。
	for _, want := range []string{"<env>", "Working directory: " + dir, agentAIOptionSystemPrompt} {
		if !strings.Contains(prompt, want) {
			t.Errorf("system prompt 缺既有要素 %q", want)
		}
	}
}
