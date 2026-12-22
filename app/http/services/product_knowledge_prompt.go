package services

// 产品知识库身份块(spec docs/superpowers/specs/2026-12-06-product-knowledge-agent-docs-design.md §5.2)。
//
// 事故背景(2026-12-03):用户让 agent「给 aliangcode 装 mcp」,模型把 aliangcode
// 当成要去找的程序,16 轮 87 分钟没装成——三个内核都不知道自己是谁,也不知道
// 自身的配置写在哪。身份块常驻 system prompt,只说四件事:你是谁、自身配置在
// aliang-* 产品指南技能里、涉及自身用法先读指南再答、读不到就明说。指南全文
// 按需读取(渐进披露),常驻成本约 300 token。
//
// 硬约束(Windows .cmd 链路):claude CLI 在 Windows 上经 .cmd shim 由 cmd.exe
// 调起,--append-system-prompt 的值走 argv。所以身份块必须是单段落纯 ASCII,
// 不含换行,也不含 & % | < > ^ ! 与双引号(cmd.exe 对它们有特殊含义;双引号会
// 翻转引号状态)。护栏见 TestProductKnowledgeIdentityPromptWindowsShimSafe。
// 内容确定、不依赖任何开关:护 prompt cache;措辞对内核中立,不点名只在某一个
// 内核存在的标签。技能总闸关闭或内核档位拿不到技能时,靠最后一句兜底。

// productKnowledgeIdentityPromptMaxRunes 身份块体积上限(rune)。
const productKnowledgeIdentityPromptMaxRunes = 1200

const productKnowledgeIdentityPromptText = "You are running as Aliang Agent on the user's device. The user may call you aliangcode or AliangCode: that is you, not a program to search for. How this agent itself is configured (MCP servers, skills, settings, approvals, memory, sessions, device-to-device features) is documented in the product guide skills whose names start with aliang-. For any request about using or configuring this agent itself, read the matching guide's SKILL.md first (use your file-reading tool), then answer; do not answer from memory or from another product's conventions (for example, the Claude Desktop file claude_desktop_config.json cannot configure this agent). If no such guide is available in this session or it cannot be read, say so plainly instead of guessing."

// productKnowledgeIdentityPrompt 返回常驻 system prompt 的身份块。
func productKnowledgeIdentityPrompt() string {
	return productKnowledgeIdentityPromptText
}

// claudeAppendSystemPrompt 是 claude CLI --append-system-prompt 的整值:
// 身份块 + 单个空格 + 既有的 option 围栏提示。整值不含换行——空行分隔会让新增
// 内容走一条在 Windows .cmd shim 上没有测试兜底的多行 argv 路径。goal 路径
// (withGoalTaskReportSystemPrompt)只在该现值之后追加 goal 文本,那段文本含
// 换行是既有行为,不在本批护栏内;顺序由 TestClaudeAppendSystemPromptGoalSuffixOrder
// 钉住。
func claudeAppendSystemPrompt() string {
	return productKnowledgeIdentityPrompt() + " " + agentAIOptionSystemPrompt
}
