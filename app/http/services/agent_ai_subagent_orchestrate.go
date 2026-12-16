package services

// SUB-11 宿主侧并行调度（一句话「调研 A、B、C 并汇总」）：
//
// 模型在同回合手写 N 次 task 调用 = 「单回合临时编排」——派几个、怎么等、
// 怎么合，全靠模型即兴，宿主没有编排话语权。本模块把「等齐 → 汇总」收进
// 宿主：模型给一个 tasks[] 数组（一句话拆解后的 N 个子任务），宿主：
//   1. 按内核并发上限派发（Parallelizable 批闸同源；超出的排队——桥的
//      acquireRunQueued 机器零改动，面板 queued 可见）；
//   2. 等全部终态（一支失败不中断其余——失败原因进报告，由主 LLM/用户
//      决定是否重试，对应验收「一支失败时可看到失败原因，并在人工确认后
//      继续汇总或重试」）；
//   3. 汇总成一份结构化报告作为 tool result 回主对话（每个子任务：
//      类型/任务摘要/终态/结果文本截断）。
//
// 与 T3 的对照：借的是「journaled step」语义的一半——每个子任务的终态经
// 既有 mirror/journal 机器落盘（重启后 <interrupted-subagents> 注入 +
// resume_task_id 续跑已在），本模块不另建持久层。完整的工作流引擎
// （durable wait / 幂等启动键 / 跨回合）不在本批（见 2026-11-06 编排缺口
// spec 的 R1 范围）。
//
// 并发安全：每个子任务的 Execute 走既有桥（各自独立 subCtx/mirror 记录），
// 汇总只在全部返回后组装，无共享可变状态。

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"aliang.one/nursorgate/app/agentcore"
)

// orchestrateReportCap 单条子任务结果进汇总报告的截断（rune 安全）。汇总
// 报告要回主对话，不能把 N 个子任务的全文都塞回去——主 LLM 只需要结论。
const orchestrateReportCap = 4000

// orchestrateTask 是 tasks[] 数组的一项（校验后）。
type orchestrateTask struct {
	SubagentType string
	Task         string
	Model        string
}

// parseOrchestrateTasks 校验并规整 tasks[] 输入。任何一项不合法 → 整批拒收
// （半批派发 = 部分子任务凭空消失，用户无从对账）。
func parseOrchestrateTasks(raw []interface{}) ([]orchestrateTask, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("tasks[] 不能为空")
	}
	out := make([]orchestrateTask, 0, len(raw))
	for i, item := range raw {
		m, ok := item.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("tasks[%d] 不是对象", i)
		}
		typ := strings.TrimSpace(remoteString(m, "subagent_type"))
		task := strings.TrimSpace(remoteString(m, "task"))
		if typ == "" || task == "" {
			return nil, fmt.Errorf("tasks[%d] 缺 subagent_type 或 task", i)
		}
		out = append(out, orchestrateTask{
			SubagentType: typ,
			Task:         truncateAgentCoreSubagentTask(task, agentCoreSubagentTaskCap),
			Model:        strings.TrimSpace(remoteString(m, "model")),
		})
	}
	return out, nil
}

// orchestrateResult 是一个子任务的终态（内部）。
type orchestrateResult struct {
	index       int
	typ         string
	task        string
	text        string
	isErr       bool
	interrupted bool
}

// executeOrchestrated 并行执行 tasks[]，等齐后汇总。并发上限由桥的
// acquireRunQueued 控制（agentCoreSubagentParallelLimit 同源），这里只是
// 把 N 个 Execute 同时发起——内核侧的批并发语义在工具层同样成立。
func (r *agentCoreSubagentTaskRouter) executeOrchestrated(ctx context.Context, raw []interface{}, env *agentcore.ToolEnv) agentcore.ToolResult {
	tasks, err := parseOrchestrateTasks(raw)
	if err != nil {
		return agentcore.ToolResult{Content: "tasks[] 校验失败: " + err.Error(), IsError: true}
	}
	for _, t := range tasks {
		if _, ok := r.bridges[t.SubagentType]; !ok {
			return agentcore.ToolResult{Content: fmt.Sprintf("tasks[] 含未知子 agent 类型 %q。可用类型: %s", t.SubagentType, strings.Join(r.types, ", ")), IsError: true}
		}
	}
	var wg sync.WaitGroup
	results := make([]orchestrateResult, len(tasks))
	for i, t := range tasks {
		wg.Add(1)
		go func(i int, t orchestrateTask) {
			defer wg.Done()
			bridge := r.bridges[t.SubagentType]
			input := map[string]interface{}{
				"subagent_type": t.SubagentType,
				"task":          t.Task,
			}
			if t.Model != "" {
				input["model"] = t.Model
			}
			res := bridge.Execute(ctx, input, env)
			results[i] = orchestrateResult{
				index: i, typ: t.SubagentType, task: t.Task,
				text: res.Content, isErr: res.IsError,
				interrupted: ctx.Err() != nil,
			}
		}(i, t)
	}
	wg.Wait()

	if ctx.Err() != nil {
		return agentcore.ToolResult{Content: "并行调度已随回合停止", IsError: true}
	}

	var b strings.Builder
	failed := 0
	completed := 0
	b.WriteString(fmt.Sprintf("【并行调度汇总】共 %d 项", len(results)))
	for _, res := range results {
		if res.isErr {
			failed++
		} else {
			completed++
		}
	}
	b.WriteString(fmt.Sprintf("（完成 %d / 失败 %d）\n", completed, failed))
	for _, res := range results {
		b.WriteString(fmt.Sprintf("\n## %d. %s\n任务: %s\n", res.index+1, res.typ, truncateAgentText(res.task, 200)))
		if res.isErr {
			b.WriteString("状态: 失败 — " + truncateAgentText(res.text, orchestrateReportCap) + "\n")
		} else {
			b.WriteString("结果: " + truncateAgentText(res.text, orchestrateReportCap) + "\n")
		}
	}
	if failed > 0 {
		b.WriteString("\n（有失败项：其余项不受影响；是否重试失败项请由用户确认后用 task(resume_task_id=...) 续跑或重新派发）")
	}
	return agentcore.ToolResult{Content: b.String()}
}
