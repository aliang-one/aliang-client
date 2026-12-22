package services

// 「MCP 与技能」只读聚合（2026-10-30）：给仪表盘设置页提供一份设备侧
// MCP server 与 skill 的清单，并标注每一项对 **AliangCode 内核是否真的生效**。
//
// 为什么需要这层：本仓此前只有三条单向链路——①agent_mcp_inventory.go 把
// claude/codex 的 MCP 配置脱敏后随 tools[] 上报（无 HTTP 面、无页面）；
// ②agent_ai_agentcore_mcp.go 把同一批配置注入内核当工具用；③skill 只在
// claude CLI 侧有（slash 枚举）。用户看不到「我配的 MCP 到底有没有被
// AliangCode 用上」。本文件只做聚合与判定，绝不写任何配置文件。
//
// 数据源全部是「读别人的文件」：
//   - MCP: ~/.claude.json 顶层 mcpServers（source=user）、已启用插件的
//     .mcp.json（source=plugin）、~/.codex/config.toml [mcp_servers.*]
//     （source=codex）；脱敏由 agent_mcp_inventory.go 既有函数负责。
//   - Skill: ~/.claude/skills/*/SKILL.md（scope=user）、已启用插件的
//     skills/*/SKILL.md（scope=plugin）。
//
// 已知边界（写进 Notes 让用户看见，而不是静默）：
//   - 内核 MCP 上限 24 server / 128 工具；http/sse 带自定义 headers 的条目
//     自 2026-11-14 起内核已支持（header RoundTripper 注入），不再跳过。
//   - codex 的 MCP 配置**不进内核**（内核只读 claude 侧），因此 codex 条目
//     恒为 not_collected。
//   - agentcore 内核没有 skill 能力（app/agentcore/tools.go 只注册内置 8 个
//     工具、system prompt 无 skill 清单），所以每条 skill 标 kernel_supported=false。
//   - project 域 skill 需要具体项目路径，本页无项目上下文，不列入。

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"aliang.one/nursorgate/app/http/models"

	"aliang.one/nursorgate/processor/config"
)

// MCP 内核注入态。
const (
	// agentIntegrationKernelInjected 内核会把这个 server 注入成工具。
	agentIntegrationKernelInjected = "injected"
	// agentIntegrationKernelDisabled MCP 全局总闸显式关闭——内核一个 server
	// 都不连（agent_ai_agentcore.go 建连前 gate），面板与内核一致标「已关总闸」。
	// 与技能侧 KernelSupported 反映总闸（2026-10-31）是同一类一致性修法。
	agentIntegrationKernelDisabled = "disabled"
	// agentIntegrationKernelNotCollected 不在内核采集面内（如 codex 配置）。
	agentIntegrationKernelNotCollected = "not_collected"
)

// AgentIntegrationMCPServer 是一条 MCP server 的只读视图（脱敏）。
type AgentIntegrationMCPServer struct {
	Name string `json:"name"`
	// Transport 传输形态：stdio | http | sse。
	Transport string `json:"transport"`
	// Source 配置来源：user | plugin | aliang（统一注册表）| codex（多来源合并时逗号分隔）。
	Source string `json:"source"`
	// Command stdio 形态的命令行（可疑 token 已打码）。
	Command string `json:"command,omitempty"`
	// URL http/sse 形态的端点（可疑 query 已打码）。
	URL string `json:"url,omitempty"`
	// KernelState 内核注入态：injected | disabled | not_collected。
	KernelState string `json:"kernel_state"`
	// ToolPrefix 该 server 的工具名前缀（mcp__<name>__）；工具数需连上才知道，
	// 本页不拨号，故不给数字。
	ToolPrefix string `json:"tool_prefix,omitempty"`
}

// AgentIntegrationSkill 是一条 skill 的只读视图。
type AgentIntegrationSkill struct {
	Name        string `json:"name"`
	Scope       string `json:"scope"` // user | plugin
	Description string `json:"description,omitempty"`
	Source      string `json:"source,omitempty"`
	// KernelSupported 恒为 false：agentcore 内核尚无 skill 能力（路线图最后一站，
	// 未开工）。字段保留是为了将来实现后能直接翻真。
	KernelSupported bool `json:"kernel_supported"`
}

// AgentIntegrationOpenViking 是 OpenViking 跨设备记忆面的只读视图(Phase2
// spec §7.5「integrations 报告置不可达」+ §7.2 BYO 未接管提示的通道)。
type AgentIntegrationOpenViking struct {
	Enabled           bool   `json:"enabled"`
	Registered        bool   `json:"registered"`
	ProbeHealthy      bool   `json:"probe_healthy"`
	ProbeFails        int32  `json:"probe_fails"`
	ByoDetected       bool   `json:"byo_detected"`
}

// AgentIntegrationsReport 是「MCP 与技能」页的数据源。
type AgentIntegrationsReport struct {
	MCPServers []AgentIntegrationMCPServer `json:"mcp_servers"`
	Skills     []AgentIntegrationSkill     `json:"skills"`
	// OpenViking 面未启用且无 BYO 检测时省略(不假装绿)。
	OpenViking *AgentIntegrationOpenViking `json:"openviking,omitempty"`
	// Notes 是固定边界说明（上限/跳过规则/未支持项）+ 动态告警(不可达/BYO),
	// 前端直出。
	Notes []string `json:"notes,omitempty"`
}

// collectAgentIntegrations 聚合一份报告内容。home 为待扫描的家目录
// （生产传 agentHome()，测试传 t.TempDir()）。
func collectAgentIntegrations(home string) AgentIntegrationsReport {
	home = strings.TrimSpace(home)
	report := AgentIntegrationsReport{
		MCPServers: collectAgentIntegrationMCPServers(home),
		Skills:     collectAgentIntegrationSkills(home),
		Notes: []string{
			"MCP 工具由内核按需连接：本页只列配置，工具数量需连上该 server 才知道。",
			"内核上限：24 个 MCP server / 128 个工具；http/sse 的自定义 headers 由内核注入。",
			"Codex 的 MCP 配置不进 AliangCode 内核（内核只读 Claude 侧配置），故恒为「未采集」。",
			"AliangCode 内核已支持技能注入与 MCP/技能全局开关（「能力接入」分区）；技能正文按需由模型读取（渐进披露）。",
			"项目级技能需要具体项目上下文，本页不列入。",
		},
	}
	// OpenViking 面(Phase2 §7.5/§7.2):拨测不可达/BYO 未接管在此可见——
	// spec「必做」观测通道,审计批补齐。
	if ov := openVikingIntegrationsView(); ov != nil {
		report.OpenViking = ov
		if ov.ProbeFails >= openVikingProbeFailMax {
			report.Notes = append(report.Notes, fmt.Sprintf("OpenViking 不可达：拨测连续 %d 次失败（不自动关停）。", ov.ProbeFails))
		}
		// 批次 1 spec §5.10 三条:默认开但未接线时此前该节照常输出、却没有任何
		// Note;BYO 提示改为指向卡片的接管出口;记忆总闸关闭时写明已暂停。
		st := openVikingBuildStatus(home)
		switch {
		case st.ByoSurface != "":
			report.Notes = append(report.Notes, "检测到自带 OpenViking 配置，平台未接管；可在 OpenViking 卡接管。")
		case st.Enabled && (st.WiringState == openVikingWiringFailed || st.WiringState == openVikingWiringIdle):
			reason := st.LastError
			if reason == "" {
				reason = "尚未完成接线"
			}
			report.Notes = append(report.Notes, "OpenViking 未接线："+reason)
		}
		if st.CapturePausedByMemory {
			report.Notes = append(report.Notes, "OpenViking 已暂停：记忆总开关关闭。")
		}
	}
	return report
}

// openVikingIntegrationsView 组装 OpenViking 只读视图;整层未启用且无 BYO
// 检测时返回 nil(报告中省略该节)。
func openVikingIntegrationsView() *AgentIntegrationOpenViking {
	cfg := config.GetGlobalConfig()
	byo := openVikingRecordLoad().byoSurface != ""
	registered := false
	for name, e := range aliangMCPEnabledEntries(mcpRegistryHome()) {
		if name == openVikingManagedServerName && e.enabled() {
			registered = true
		}
	}
	if !cfg.EffectiveOpenVikingEnabled() && !byo && !registered {
		return nil
	}
	return &AgentIntegrationOpenViking{
		Enabled:      cfg.EffectiveOpenVikingEnabled(),
		Registered:   registered,
		ProbeHealthy: OpenVikingProbeHealthy(),
		ProbeFails:   OpenVikingProbeConsecutiveFails(),
		ByoDetected:  byo,
	}
}

// collectAgentIntegrationMCPServers 合并 claude（user+plugin）与 codex 两路清单，
// 再用内核原始配置判定注入态。
func collectAgentIntegrationMCPServers(home string) []AgentIntegrationMCPServer {
	if home == "" {
		return nil
	}
	// 内核真正会注入的 server 名单（原始配置，仅用于判态，绝不外泄内容）。
	kernel := agentCoreMCPRawServersIn(home)
	kernelByName := make(map[string]agentCoreMCPRawServer, len(kernel))
	for _, raw := range kernel {
		kernelByName[raw.Name] = raw
	}

	// 按 name 归并多来源（claude user / claude plugin / codex）；同名同源的
	// 只保留一条，来源拼成逗号串。
	merged := make(map[string]*AgentIntegrationMCPServer)
	sources := make(map[string][]string)
	add := func(servers []models.AgentMCPServer) {
		for _, srv := range servers {
			name := strings.TrimSpace(srv.Name)
			if name == "" {
				continue
			}
			entry := merged[name]
			if entry == nil {
				entry = &AgentIntegrationMCPServer{
					Name:        name,
					Transport:   srv.Transport,
					Command:     srv.Command,
					URL:         srv.URL,
					ToolPrefix:  "mcp__" + name + "__",
					KernelState: agentIntegrationKernelNotCollected,
				}
				merged[name] = entry
			}
			if src := strings.TrimSpace(srv.Source); src != "" {
				sources[name] = appendUniqueString(sources[name], src)
			}
		}
	}
	// 注意：这里刻意不用 agentMCPServersFor（它内部固定读 agentHome()），
	// 而是直接调带 home 参数的底层扫描 —— 本函数接受注入的 home，测试才能
	// 用 t.TempDir 隔离（否则会扫真机家目录）。生产入口传的就是 agentHome()，
	// 两条路径读同一批文件、共用同一份 (home+toolID) 解析缓存。
	add(cachedAgentMCPServers(home, "claude", claudeMCPServerInventoryIn))
	add(cachedAgentMCPServers(home, "codex", codexMCPServerInventoryIn))

	out := make([]AgentIntegrationMCPServer, 0, len(merged))
	for name, entry := range merged {
		entry.Source = strings.Join(sources[name], ",")
		if _, ok := kernelByName[name]; ok {
			// MCP 全局总闸显式关闭：内核在建连前就把整个采集清单置空
			// （agent_ai_agentcore.go 的 raws=nil gate），任何 server 都不会连。
			// 面板必须与内核一致标「已关总闸」，不能再说「已注入」。
			if !config.GetGlobalConfig().EffectiveAgentCoreMCPEnabled() {
				entry.KernelState = agentIntegrationKernelDisabled
			} else {
				// http/sse 带自定义 headers 的条目自 2026-11-14 起由内核经
				// header RoundTripper 真正注入（原 skipped_headers 限制已解除，
				// spec §5 Amendment），面板不再保留该状态。
				entry.KernelState = agentIntegrationKernelInjected
			}
		}
		out = append(out, *entry)
	}
	// 稳定顺序：注入的在前，其次按名称。
	sort.Slice(out, func(i, j int) bool {
		ri := kernelStateRank(out[i].KernelState)
		rj := kernelStateRank(out[j].KernelState)
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// collectAgentIntegrationSkills 扫 user 与 plugin 两域 skill。
func collectAgentIntegrationSkills(home string) []AgentIntegrationSkill {
	if home == "" {
		return nil
	}
	homeClaude := filepath.Join(home, ".claude")
	out := make([]AgentIntegrationSkill, 0, 8)
	appendSkills := func(entries []map[string]interface{}) {
		for _, entry := range entries {
			name := strings.TrimSpace(mapString(entry, "name"))
			if name == "" {
				continue
			}
			out = append(out, AgentIntegrationSkill{
				Name:        name,
				Scope:       strings.TrimSpace(mapString(entry, "scope")),
				Description: strings.TrimSpace(mapString(entry, "description")),
				Source:      strings.TrimSpace(mapString(entry, "source")),
				// 2026-10-31：内核已支持技能注入（agent_ai_agentcore_skills.go），
				// 这里改为反映全局开关——关掉总闸时仍标「未生效」，与内核实际
				// 行为一致，避免面板说支持而内核不注入。
				KernelSupported: config.GetGlobalConfig().EffectiveAgentCoreSkillsEnabled(),
			})
		}
	}
	// user 域：~/.claude/skills/*/SKILL.md（与 collectUserSlashCommands 同源调用）
	appendSkills(scanSkillMarkdowns(filepath.Join(homeClaude, "skills"), "user", "user", homeClaude, "", "claude"))
	// plugin 域：已启用插件的 skills/*/SKILL.md
	for _, inst := range enabledUserScopePluginInstallsIn(home) {
		installPath := strings.TrimSpace(inst.installPath)
		if installPath == "" {
			continue
		}
		prefix := ""
		if strings.TrimSpace(inst.pluginName) != "" {
			prefix = inst.pluginName + ":"
		}
		appendSkills(scanSkillMarkdowns(filepath.Join(installPath, "skills"), "plugin", "plugin", installPath, prefix, "claude"))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func kernelStateRank(state string) int {
	switch state {
	case agentIntegrationKernelInjected:
		return 0
	case agentIntegrationKernelDisabled:
		return 1
	default:
		return 2
	}
}

func appendUniqueString(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

func mapString(m map[string]interface{}, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// AgentIntegrations 返回「MCP 与技能」页的只读报告（服务入口）。
func (s *AgentService) AgentIntegrations() AgentIntegrationsReport {
	return collectAgentIntegrations(agentHome())
}
