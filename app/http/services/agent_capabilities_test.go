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
	if len(report.Providers) != len(agentMatrixProviderOrder) {
		t.Fatalf("应给出 %d 个内核, got %d", len(agentMatrixProviderOrder), len(report.Providers))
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
	// DEBT-11:仅检测上报 / 远程执行被拒的内核必须诚实声明——整体不可用、全部
	// 能力 ✗、原因点名「不支持发起对话」;装没装 CLI 不改变这个结论。
	for _, id := range []string{"opencode", "gemini", "pi"} {
		pc, ok := byID[id]
		if !ok {
			t.Fatalf("%s 应登记在矩阵中", id)
		}
		if pc.Available {
			t.Fatalf("%s 不应可用(检测到也不能发起对话)", id)
		}
		if !strings.Contains(pc.UnavailableReason, "发起对话") || !strings.Contains(pc.UnavailableReason, "仅检测上报") {
			t.Fatalf("%s 不可用原因应说明仅检测上报 / 不能发起对话, got %q", id, pc.UnavailableReason)
		}
		if pc.DisplayName == "" || pc.DisplayName == "AI" {
			t.Fatalf("%s 显示名不应回落 AI, got %q", id, pc.DisplayName)
		}
		for key, cap := range pc.Capabilities {
			if cap.Supported {
				t.Fatalf("%s/%s 不应登记为支持(内核整体不可发起)", id, key)
			}
			if !strings.Contains(cap.Reason, "发起对话") {
				t.Fatalf("%s/%s 原因应与内核不可用原因同源, got %q", id, key, cap.Reason)
			}
		}
	}
	// 可发起对话的内核可用性不受「仅检测上报」表影响。
	if !byID["claudecode"].Available && !strings.Contains(byID["claudecode"].UnavailableReason, "claude") {
		t.Fatalf("claudecode 不可用原因应点名 CLI, got %q", byID["claudecode"].UnavailableReason)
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
	if pc, ok := svc.AgentProviderCapabilities("Open-Code"); !ok || pc.Provider != "opencode" || pc.Available {
		t.Fatalf("别名 Open-Code 应归一到 opencode 且不可用, got %+v ok=%v", pc, ok)
	}
	if pc, ok := svc.AgentProviderCapabilities("gemini-cli"); !ok || pc.Provider != "gemini" || pc.Available {
		t.Fatalf("别名 gemini-cli 应归一到 gemini 且不可用, got %+v ok=%v", pc, ok)
	}
	if pc, ok := svc.AgentProviderCapabilities("pi"); !ok || pc.Provider != "pi" || pc.Available {
		t.Fatalf("pi 应登记且不可用, got %+v ok=%v", pc, ok)
	}
	if _, ok := svc.AgentProviderCapabilities(""); ok {
		t.Fatal("空 provider 不应命中")
	}
	if _, ok := svc.AgentProviderCapabilities("cursor"); ok {
		t.Fatal("未登记 provider 不应命中")
	}
	// 外部 CLI 内核不可用时给安装提示原因。
	pc, _ := svc.AgentProviderCapabilities("codex")
	if !pc.Available && !strings.Contains(pc.UnavailableReason, "codex") {
		t.Fatalf("不可用原因应点名 CLI, got %q", pc.UnavailableReason)
	}
}
