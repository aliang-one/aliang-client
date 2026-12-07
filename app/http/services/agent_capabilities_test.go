package services

import (
	"encoding/json"
	"strings"
	"testing"
)

// RUN-08 能力矩阵真值表钉死:每内核每能力都登记(无「未登记」);每条 ✗ 必带用户
// 可读原因;✓ 不带原因。核对过的差异(recall 仅 agentcore / codex 无子 agent 与
// 后台 shell / agentcore 无 goal)逐条断言——新增内核或能力时此表强制过审。
func TestAgentCapabilitiesMatrixTruthTable(t *testing.T) {
	report := (&AgentService{}).AgentCapabilities()
	if len(report.Providers) != 3 {
		t.Fatalf("应给出 3 个内核, got %d", len(report.Providers))
	}
	for _, pc := range report.Providers {
		if len(pc.Capabilities) != len(agentAllCapabilities) {
			t.Fatalf("%s 能力数 = %d, want %d", pc.Provider, len(pc.Capabilities), len(agentAllCapabilities))
		}
		for key, cap := range pc.Capabilities {
			if strings.Contains(cap.Reason, "未登记") {
				t.Fatalf("%s/%s 未登记能力", pc.Provider, key)
			}
			if !cap.Supported && strings.TrimSpace(cap.Reason) == "" {
				t.Fatalf("%s/%s 不支持必须给原因", pc.Provider, key)
			}
			if cap.Supported && cap.Reason != "" {
				t.Fatalf("%s/%s 支持不应带原因 %q", pc.Provider, key, cap.Reason)
			}
		}
	}
	byID := map[string]AgentProviderCapabilities{}
	for _, pc := range report.Providers {
		byID[pc.Provider] = pc
	}
	// 核对过的差异。
	if byID["agentcore"].Capabilities[AgentCapRecall].Supported != true || byID["claudecode"].Capabilities[AgentCapRecall].Supported || byID["codex"].Capabilities[AgentCapRecall].Supported {
		t.Fatal("撤回重发应仅 agentcore 支持")
	}
	if byID["codex"].Capabilities[AgentCapSubagents].Supported || byID["codex"].Capabilities[AgentCapBackgroundShell].Supported {
		t.Fatal("codex 无子 agent / 后台 shell")
	}
	if byID["agentcore"].Capabilities[AgentCapGoal].Supported {
		t.Fatal("agentcore 不支持 goal")
	}
	// 2026-12-07 核对推翻的旧记忆:agentcore 已支持 effort 与图片输入。
	if !byID["agentcore"].Capabilities[AgentCapEffort].Supported || !byID["agentcore"].Capabilities[AgentCapImageInput].Supported {
		t.Fatal("agentcore 应支持 effort 与图片输入(代码事实:output_config.effort / image 块)")
	}
	if byID["agentcore"].DisplayName != "AliangCode" || !byID["agentcore"].Available {
		t.Fatalf("agentcore 显示名/可用性 = %q/%v", byID["agentcore"].DisplayName, byID["agentcore"].Available)
	}
	// JSON 形状:supported 恒下发,reason 仅不支持时(omitempty)。
	raw, _ := json.Marshal(byID["agentcore"].Capabilities[AgentCapGoal])
	if !strings.Contains(string(raw), `"supported":false`) || !strings.Contains(string(raw), `"reason"`) {
		t.Fatalf("不支持项 JSON = %s", raw)
	}
	raw, _ = json.Marshal(byID["agentcore"].Capabilities[AgentCapEffort])
	if strings.Contains(string(raw), `"reason"`) {
		t.Fatalf("支持项不应带 reason: %s", raw)
	}
}

func TestAgentProviderCapabilitiesLookup(t *testing.T) {
	svc := &AgentService{}
	if pc, ok := svc.AgentProviderCapabilities("claude"); !ok || pc.Provider != "claudecode" {
		t.Fatalf("别名 claude 应归一到 claudecode, got %+v ok=%v", pc, ok)
	}
	if pc, ok := svc.AgentProviderCapabilities("Agent-Core"); !ok || pc.Provider != "agentcore" {
		t.Fatalf("别名 Agent-Core 应归一到 agentcore, got %+v ok=%v", pc, ok)
	}
	if _, ok := svc.AgentProviderCapabilities("opencode"); ok {
		t.Fatal("opencode 未登记在矩阵中,应返回 false")
	}
	if _, ok := svc.AgentProviderCapabilities(""); ok {
		t.Fatal("空 provider 不应命中")
	}
	// 外部 CLI 内核不可用时给安装提示原因。
	pc, _ := svc.AgentProviderCapabilities("codex")
	if !pc.Available && !strings.Contains(pc.UnavailableReason, "codex") {
		t.Fatalf("不可用原因应点名 CLI, got %q", pc.UnavailableReason)
	}
}

