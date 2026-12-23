package services

// SUB-11 宿主并行调度测试：tasks[] 形态的派发/等齐/汇总契约。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"aliang.one/nursorgate/app/agentcore"
)

// 三任务并行 + 一支失败：fake 上游按请求体里的 task 文本区分，第二路回 503
// 让重试链耗尽失败（bridge 对上游失败回 IsError），其余两路正常文本。
func TestOrchestrateParallelWithOneFailure(t *testing.T) {
	setTestAgentHome(t)
	writeSubagentDef(t, os.Getenv("HOME"), "researcher.md",
		"---\nname: researcher\ndescription: 调研任务\n---\n你是调研员。")
	m := newAgentAIManager()
	m.coreJournal = newAgentCoreJournal(t.TempDir())
	run := agentAIRun{sessionID: "s-orch", projectPath: t.TempDir(), model: "glm-5.2"}

	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		// 按请求体区分：包含 FAIL_MARKER 的那路子 run 回 503。
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		body := string(buf[:n])
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(body, "FAIL_MARKER") {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"message":"upstream overloaded","type":"overloaded_error"},"type":"error"}`))
			return
		}
		_, _ = w.Write([]byte(agentCoreTextTurn("子任务完成", "")))
	}))
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	defer srv.Close()

	client := agentcore.NewClient(agentCoreBaseURL())
	mirror := &agentCoreSubagentMirror{
		registry:  newAgentAISubagentRegistry(),
		activity:  &agentAIActivity{},
		sessionID: "s-orch",
		messageID: "msg-orch",
	}
	env := &agentcore.ToolEnv{ProjectPath: t.TempDir()}
	approve := func(_ context.Context, _ agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
		return agentcore.ApprovalResponse{Approved: true}, nil
	}
	router := m.agentCoreSubagentTaskTool(run, client, env, approve, nil, nil, mirror, newAgentCoreSubagentControlWithLimit(2), nil)
	if router == nil {
		t.Fatal("router 不应为 nil")
	}
	res := router.Execute(context.Background(), map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{"subagent_type": "researcher", "task": "调研 A"},
			map[string]interface{}{"subagent_type": "researcher", "task": "FAIL_MARKER 注定失败"},
			map[string]interface{}{"subagent_type": "researcher", "task": "调研 C"},
		},
	}, env)
	if res.IsError {
		t.Fatalf("整体不应 IsError(一支失败不中断其余): %s", res.Content)
	}
	out := res.Content
	for _, marker := range []string{"并行调度汇总", "共 3 项", "完成 2", "失败 1", "调研 A", "调研 C", "FAIL_MARKER"} {
		if !strings.Contains(out, marker) {
			t.Fatalf("汇总报告缺 %q:\n%s", marker, out)
		}
	}
}

// tasks[] 与单 task 形态互斥。
func TestOrchestrateRejectsMixedForms(t *testing.T) {
	setTestAgentHome(t)
	m := newAgentAIManager()
	run := agentAIRun{sessionID: "s-mix", projectPath: t.TempDir(), model: "glm-5.2"}
	router := m.agentCoreSubagentTaskTool(run, nil, nil, nil, nil, nil, nil, nil, nil)
	if router == nil {
		t.Fatal("router 不应为 nil")
	}
	res := router.Execute(context.Background(), map[string]interface{}{
		"subagent_type": "researcher", "task": "单任务",
		"tasks": []interface{}{map[string]interface{}{"subagent_type": "researcher", "task": "x"}},
	}, nil)
	if !res.IsError || !strings.Contains(res.Content, "互斥") {
		t.Fatalf("混用应报错: %+v", res)
	}
}

// 校验：空数组 / 缺字段 / 未知类型 → 整批拒收。
func TestOrchestrateValidation(t *testing.T) {
	setTestAgentHome(t)
	m := newAgentAIManager()
	run := agentAIRun{sessionID: "s-val", projectPath: t.TempDir(), model: "glm-5.2"}
	router := m.agentCoreSubagentTaskTool(run, nil, nil, nil, nil, nil, nil, nil, nil)
	cases := []struct {
		name string
		in   map[string]interface{}
		want string
	}{
		{"空数组", map[string]interface{}{"tasks": []interface{}{}}, "不能为空"},
		{"缺 task", map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"subagent_type": "researcher"}}}, "缺 subagent_type 或 task"},
		{"未知类型", map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"subagent_type": "nope", "task": "x"}}}, "未知子 agent 类型"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := router.Execute(context.Background(), tc.in, nil)
			if !res.IsError || !strings.Contains(res.Content, tc.want) {
				t.Fatalf("%s: want err containing %q, got %+v", tc.name, tc.want, res)
			}
		})
	}
}
