package services

import (
	"strings"
	"time"
)

// RUN-08 能力矩阵:每个内核 × 每项操作给出「支持 / 不支持 + 用户可读原因」。
//
// 真值来源是代码事实,不是印象(2026-12-07 核对推翻了两条旧记忆:agentcore 已支持
// effort——output_config.effort 经 NormalizeEffortLevel 归一;已支持图片输入——
// buildClaudeImageBlocks 走 image 块)。判定散落在各 provider 分支里的问题由此
// 收口:网页 / 手机 / 命令入口消费同一份,切换内核即时反映实际能力;不支持的
// 操作给明确原因。新增能力或内核时在 agentProviderCapabilityTable 登记。
//
// 消费方:网页 composer(禁用不支持的控件 + 原因 tooltip);PhoneServer / 手机
// 经同一接口;slash 命令清单本就按 provider 列(normalizeSlashProvider)。

// 能力键(稳定标识,跨端契约;只增不改名)。
const (
	AgentCapImageInput      = "image_input"      // 图片附件输入
	AgentCapEffort          = "effort"           // 推理力度档位
	AgentCapThinking        = "thinking"         // 思考过程输出
	AgentCapSteer           = "steer"            // 运行中插话
	AgentCapRecall          = "recall"           // 撤回重发(journal 截断锚点)
	AgentCapSubagents       = "subagents"        // 子 agent 派发
	AgentCapBackgroundShell = "background_shell" // 后台 shell 任务
	AgentCapMCP             = "mcp"              // MCP 工具
	AgentCapSlashCommands   = "slash_commands"   // 自定义命令 / 技能清单
	AgentCapPermissionModes = "permission_modes" // 会话级审批模式
	AgentCapPeerTools       = "peer_tools"       // 跨设备互访工具
	AgentCapGoal            = "goal"             // 目标模式(计划预审批执行)
)

// AgentCapability 单项判定:supported=false 时 reason 为用户可读原因。
type AgentCapability struct {
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
}

// AgentProviderCapabilities 单个内核的矩阵。Available=false(外部 CLI 未安装 /
// 不可执行)时 Capabilities 仍给出内核语义,供「装好就能用」的预告;调用方应优先
// 看 Available。
type AgentProviderCapabilities struct {
	Provider          string                     `json:"provider"`
	DisplayName       string                     `json:"display_name"`
	Available         bool                       `json:"available"`
	UnavailableReason string                     `json:"unavailable_reason,omitempty"`
	Capabilities      map[string]AgentCapability `json:"capabilities"`
}

// AgentCapabilitiesReport 全内核矩阵(网页 / 手机同一份)。
type AgentCapabilitiesReport struct {
	Providers   []AgentProviderCapabilities `json:"providers"`
	GeneratedAt string                      `json:"generated_at"`
}

// agentAllCapabilities 矩阵里登记的全部能力键(输出顺序稳定)。
var agentAllCapabilities = []string{
	AgentCapImageInput, AgentCapEffort, AgentCapThinking, AgentCapSteer, AgentCapRecall,
	AgentCapSubagents, AgentCapBackgroundShell, AgentCapMCP, AgentCapSlashCommands,
	AgentCapPermissionModes, AgentCapPeerTools, AgentCapGoal,
}

var (
	agentCapOK = AgentCapability{Supported: true}
	// 不支持原因(用户可读)。
	agentCapReasonNoRecallCodex    = "Codex 会话不支持撤回重发（journal 截断锚点仅 AliangCode 内核）"
	agentCapReasonNoRecallClaude   = "Claude Code 会话不支持撤回重发（journal 截断锚点仅 AliangCode 内核）"
	agentCapReasonNoSubagentsCodex = "Codex 内核没有子 agent 派发能力"
	agentCapReasonNoBgShellCodex   = "Codex 内核没有后台 shell 任务工具"
	agentCapReasonNoGoalAgentcore  = "内置内核不支持目标模式（注入不了目标报告环境）"
)

// agentProviderRemoteUnsupported 「检测到也不能发起对话」的内核 → 用户可读原因。
// 这些内核在能力矩阵里整体不可用:Available=false、全部能力 ✗、原因同一句。
// 真值依据:opencode 被 resolveAgentAITool→validateApprovalCapableProvider 无条件
// 拒绝(没有 Aliang 审批桥);gemini / pi 不在 normalizeAgentAIProvider 词表里,
// run 路径直接 "unsupported AI provider"。detectAgentTools 仍检测并上报它们
// (设备画像),矩阵负责把「能检测到」与「能发起对话」分开说(DEBT-11)。
var agentProviderRemoteUnsupported = map[string]string{
	"opencode": "OpenCode 没有 Aliang 审批桥，不支持从手机 / 网页发起对话（仅检测上报）",
	"gemini":   "Gemini CLI 仅检测上报，不支持发起对话",
	"pi":       "Pi 仅检测上报，不支持发起对话",
}

// agentCapAllUnsupported 整个内核不可用:全部能力键登记为 ✗ 且同一原因
// (矩阵要求每内核每能力都登记,不能留「未登记」)。
func agentCapAllUnsupported(reason string) map[string]AgentCapability {
	out := make(map[string]AgentCapability, len(agentAllCapabilities))
	for _, key := range agentAllCapabilities {
		out[key] = AgentCapability{Reason: reason}
	}
	return out
}

// agentProviderCapabilityTable 内核语义真值表。每条 ✗ 都有代码依据(见各行注释),
// 不得凭印象登记。
var agentProviderCapabilityTable = map[string]map[string]AgentCapability{
	"agentcore": {
		AgentCapImageInput:      agentCapOK, // buildClaudeImageBlocks → image 块
		AgentCapEffort:          agentCapOK, // output_config.effort(NormalizeEffortLevel)
		AgentCapThinking:        agentCapOK,
		AgentCapSteer:           agentCapOK, // coreSteer 排队
		AgentCapRecall:          agentCapOK, // coreJournal.truncateBefore
		AgentCapSubagents:       agentCapOK, // ~/.claude/agents 桥,depth=1
		AgentCapBackgroundShell: agentCapOK, // BashOutput/KillShell 桥
		AgentCapMCP:             agentCapOK, // per-run mcp__* 桥
		AgentCapSlashCommands:   agentCapOK, // 技能 + MCP 条目清单
		AgentCapPermissionModes: agentCapOK, // applyApprovalModeOverride 共用
		AgentCapPeerTools:       agentCapOK, // agentCorePeerTools
		AgentCapGoal:            AgentCapability{Reason: agentCapReasonNoGoalAgentcore},
	},
	"claudecode": {
		AgentCapImageInput:      agentCapOK,
		AgentCapEffort:          agentCapOK, // --effort(probeClaudeEffortLevels 按版本)
		AgentCapThinking:        agentCapOK,
		AgentCapSteer:           agentCapOK,
		AgentCapRecall:          AgentCapability{Reason: agentCapReasonNoRecallClaude}, // ai.run.start 锚点 provider!=agentcore 静默忽略
		AgentCapSubagents:       agentCapOK,                                            // Task 工具原生
		AgentCapBackgroundShell: agentCapOK,                                            // Bash run_in_background 原生
		AgentCapMCP:             agentCapOK,                                            // .claude.json / .mcp.json
		AgentCapSlashCommands:   agentCapOK,                                            // 自定义命令
		AgentCapPermissionModes: agentCapOK,
		AgentCapPeerTools:       agentCapOK, // aliang-mcp-* 托管块
		AgentCapGoal:            agentCapOK,
	},
	"codex": {
		AgentCapImageInput:      agentCapOK,
		AgentCapEffort:          agentCapOK, // 模型名 -<effort> 后缀 → reasoning_effort
		AgentCapThinking:        agentCapOK,
		AgentCapSteer:           agentCapOK, // codexSteer
		AgentCapRecall:          AgentCapability{Reason: agentCapReasonNoRecallCodex},
		AgentCapSubagents:       AgentCapability{Reason: agentCapReasonNoSubagentsCodex},
		AgentCapBackgroundShell: AgentCapability{Reason: agentCapReasonNoBgShellCodex},
		AgentCapMCP:             agentCapOK, // config.toml [mcp_servers.*]
		AgentCapSlashCommands:   agentCapOK, // app-server 命令清单
		AgentCapPermissionModes: agentCapOK,
		AgentCapPeerTools:       agentCapOK,
		AgentCapGoal:            agentCapOK,
	},
	"opencode": agentCapAllUnsupported(agentProviderRemoteUnsupported["opencode"]),
	"gemini":   agentCapAllUnsupported(agentProviderRemoteUnsupported["gemini"]),
	"pi":       agentCapAllUnsupported(agentProviderRemoteUnsupported["pi"]),
}

// agentMatrixProviderOrder 矩阵输出顺序(稳定):可发起对话的内核在前,仅检测
// 上报的在后。
var agentMatrixProviderOrder = []string{"agentcore", "claudecode", "codex", "opencode", "gemini", "pi"}

// AgentProviderCapabilities 单内核矩阵(服务入口)。provider 归一(别名也认);
// 未知 provider 返回 false。
func (s *AgentService) AgentProviderCapabilities(provider string) (AgentProviderCapabilities, bool) {
	return agentProviderCapabilitiesFor(provider)
}

// AgentCapabilities 全内核矩阵(服务入口,网页 / 手机同一份)。
func (s *AgentService) AgentCapabilities() AgentCapabilitiesReport {
	report := AgentCapabilitiesReport{GeneratedAt: time.Now().UTC().Format(time.RFC3339)}
	for _, id := range agentMatrixProviderOrder {
		if pc, ok := agentProviderCapabilitiesFor(id); ok {
			report.Providers = append(report.Providers, pc)
		}
	}
	return report
}

func agentProviderCapabilitiesFor(provider string) (AgentProviderCapabilities, bool) {
	id := normalizeAgentAIProviderID(provider)
	table, ok := agentProviderCapabilityTable[id]
	if !ok {
		return AgentProviderCapabilities{}, false
	}
	out := AgentProviderCapabilities{
		Provider:     id,
		DisplayName:  agentProviderDisplayNameForMatrix(id),
		Capabilities: make(map[string]AgentCapability, len(agentAllCapabilities)),
	}
	for _, key := range agentAllCapabilities {
		cap, ok := table[key]
		if !ok {
			cap = AgentCapability{Reason: "该内核对此操作的能力未登记"}
		}
		out.Capabilities[key] = cap
	}
	// 「检测到也不能发起对话」的内核:整体不可用,原因优先于 PATH 探测
	// (装了 OpenCode / Gemini / Pi 也不会因此就能远程发起)。
	if reason, ok := agentProviderRemoteUnsupported[id]; ok {
		out.Available = false
		out.UnavailableReason = reason
		return out, true
	}
	// 外部 CLI 内核:可用性看二进制是否在 PATH(agentcore 跑在进程内恒可用)。
	if cli := agentExternalCLIName(id); cli != "" {
		if _, err := lookPathCLI(cli); err != nil {
			out.Available = false
			out.UnavailableReason = "未检测到 " + out.DisplayName + " 命令行工具（" + cli + "），请先安装并确认在 PATH 中"
		} else {
			out.Available = true
		}
	} else {
		out.Available = true
	}
	return out, true
}

// agentExternalCLIName 外部 CLI 内核对应的可执行名;agentcore 返回空。
func agentExternalCLIName(provider string) string {
	switch provider {
	case "claudecode":
		return "claude"
	case "codex":
		return "codex"
	}
	return ""
}

// normalizeAgentAIProviderID 把 provider 别名归一到矩阵键。
func normalizeAgentAIProviderID(provider string) string {
	raw := strings.ToLower(strings.TrimSpace(provider))
	// 仅检测上报的内核不在 run 路径词表(normalizeAgentAIProvider)里,矩阵单独认。
	switch raw {
	case "gemini", "gemini-cli", "gemini_cli", "gemini cli":
		return "gemini"
	case "pi":
		return "pi"
	}
	id, err := normalizeAgentAIProvider(provider)
	if err != nil {
		return ""
	}
	switch id {
	case "agentcore", "claudecode", "codex", "opencode":
		return id
	case "claude":
		return "claudecode"
	}
	return ""
}

// agentProviderDisplayNameForMatrix 矩阵里的内核显示名:agentcore 的产品名是
// AliangCode(agentAIProviderDisplayName 对它回落 "AI",那是本地命令回执的既有
// 小缺口,矩阵不沿用)。
func agentProviderDisplayNameForMatrix(provider string) string {
	switch provider {
	case "agentcore":
		return "AliangCode"
	case "gemini":
		return "Gemini CLI"
	case "pi":
		return "Pi"
	}
	return agentAIProviderDisplayName(provider)
}
