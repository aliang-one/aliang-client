package services

// AliangCode（agentcore）子 agent：定义采集（~/.claude/agents，CC 格式）+ 桥。
// 设计文档 docs/superpowers/specs/2026-10-27-agentcore-subagents-design.md。
//
// 分层与 MCP 桥同款：内核零改动，宿主把每个定义包成 agentcore.Tool，
// Execute 递归 agentcore.Run 子循环（depth=1：子 registry 不含子 agent 桥）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"aliang.one/nursorgate/app/agentcore"
	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/config"
)

const (
	agentCoreSubagentCap     = 24
	agentCoreSubagentDescCap = 500
	agentCoreSubagentBodyCap = 8 * 1024
	// agentCoreSubagentTaskCap 是 task 入参的字节封顶（rune 安全截断）。超长
	// task 会原样进子 run 首轮请求，上游可能直接 400（2026-11-05 审计盲点 5：
	// 此前只有 TrimSpace 空校验，无上限）。64KB 与 MCP 输出截断同量级。
	agentCoreSubagentTaskCap = 64 * 1024

	// 子 run 回合文本落盘封顶（L2 sidechain）。一轮 assistant 输出通常远小于
	// 此值；thinking 同样封顶，防单行撑爆 journal。留足上下文给中断重派。
	agentCoreSubagentTurnTextCap     = 8 * 1024
	agentCoreSubagentTurnThinkingCap = 4 * 1024
)

// agentCoreSubagentToolCeiling 解析子 agent 桥的内核执行窗口（TimeoutHint）。
// 与 claude 侧子 agent 看门狗共用同一把旋钮 ALIANG_AI_SUBAGENT_WAIT_CEILING
// （默认 6h）：两个内核对「子 agent 最多跑多久」应该是一个语义。显式 "0"
// （关）不产生无上限——回落默认值，内核窗口必须存在（防挂死子 run 拖死父
// run），只是放宽到 6h 档。
func agentCoreSubagentToolCeiling() time.Duration {
	if d := resolveEnvDurationAllowZero("ALIANG_AI_SUBAGENT_WAIT_CEILING", agentAISubagentWaitCeiling); d > 0 {
		return d
	}
	return agentAISubagentWaitCeiling
}

// agentCoreSubagentDef 是一条子 agent 定义。
type agentCoreSubagentDef struct {
	Name           string
	Description    string
	ToolsWhitelist []string // 空=全量
	Model          string
	Body           string // frontmatter 之后的正文（子 run 指令），已截 8KB
	// Worktree SUB-08：frontmatter `worktree: true` 时子 run 在独立 git
	// worktree 中执行（写任务并行互不干扰，主工作区干净）。默认 false =
	// 共享目录（既有行为）。创建失败/非 git 项目回退共享并告知。
	Worktree bool
	// Kernel SUB-09：frontmatter `kernel: codex` 时子 run 经一次性 codex
	// app-server 子进程执行（跨内核委派，设计
	// specs/2026-12-16-sub09-cross-kernel-delegate-design.md）。空/agentcore =
	// 进程内子 run（既有行为）。claudecode 不在本机实现范围（CLI Task 工具
	// 无内核参数，能力矩阵显式声明不支持）。
	Kernel string
}

// agentCoreSubagentFrontmatter 解析单文件。name 缺省回落文件名（经段白名单
// 清洗）；无 frontmatter 的文件不跳过（沿用设备清单语义），全文即指令正文。
func agentCoreSubagentFrontmatter(path, content string) (agentCoreSubagentDef, bool) {
	def := agentCoreSubagentDef{
		Name: sanitizeAgentCoreMCPSegment(strings.TrimSuffix(filepath.Base(path), ".md")),
	}
	hasFrontmatter := false
	rest, ok := strings.CutPrefix(content, "---")
	if ok {
		block, tail, found := strings.Cut(rest, "\n---")
		if found {
			hasFrontmatter = true
			toolsDeclared := false
			for _, line := range strings.Split(block, "\n") {
				key, value, has := strings.Cut(strings.TrimSpace(line), ":")
				if !has {
					continue
				}
				key = strings.TrimSpace(key)
				v := strings.Trim(strings.TrimSpace(value), `"'`)
				if key == "tools" {
					toolsDeclared = true
				}
				if v == "" {
					continue
				}
				switch key {
				case "name":
					def.Name = sanitizeAgentCoreMCPSegment(v)
				case "description":
					def.Description = truncateAgentText(v, agentCoreSubagentDescCap)
				case "model":
					def.Model = v
				case "worktree":
					def.Worktree = v == "true" || v == "1" || v == "yes" || v == "on"
				case "kernel":
					def.Kernel = strings.ToLower(strings.TrimSpace(v))
				case "tools":
					for _, t := range strings.Split(v, ",") {
						if t = strings.TrimSpace(t); t != "" {
							def.ToolsWhitelist = append(def.ToolsWhitelist, t)
						}
					}
				}
			}
			// 行式解析只支持逗号标量（tools: Read, Grep）。YAML 块列表
			// （tools:\n  - Read）与流式（tools: [Read]）会解析出空白名单，
			// 此时语义是「全量放行」——用户写限制却拿到无限制，必须留痕。
			if toolsDeclared && len(def.ToolsWhitelist) == 0 {
				logger.Warn(fmt.Sprintf(
					"agentcore-subagent: tools 字段未解析出白名单(仅支持逗号标量格式),按全量放行 name=%s file=%s",
					def.Name, filepath.Base(path)))
			}
			def.Body = strings.TrimSpace(tail)
		}
	}
	// 只有「确认无 frontmatter」才全文回落。有 frontmatter 但正文为空时
	// Body 保持空串——否则整块 frontmatter 会泄漏进指令文本。
	if !hasFrontmatter {
		def.Body = strings.TrimSpace(content)
	}
	// 字节截断：会在 UTF-8 多字节字符中间劈开（已知限制，与
	// truncateAgentTextBytes 全仓语义一致），Body 下游只做拼接不再解析。
	def.Body = truncateAgentTextBytes(def.Body, agentCoreSubagentBodyCap)
	// sanitize 兜底保证非空（空串回落 "srv"），此守卫实际不可达，防御性保留。
	if strings.TrimSpace(def.Name) == "" {
		return agentCoreSubagentDef{}, false
	}
	return def, true
}

// agentCoreSubagentDefsIn 采集 user 域定义（不递归、cap 24、按文件名排序、
// 畸形跳过）。目录缺失返回 nil。
func agentCoreSubagentDefsIn(home string) []agentCoreSubagentDef {
	if strings.TrimSpace(home) == "" {
		return nil
	}
	dir := filepath.Join(home, ".claude", "agents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var out []agentCoreSubagentDef
	for _, name := range names {
		if len(out) >= agentCoreSubagentCap {
			logger.Warn(fmt.Sprintf("agentcore-subagent: 定义超上限截断 cap=%d", agentCoreSubagentCap))
			break
		}
		path := filepath.Join(dir, name)
		content, err := os.ReadFile(path)
		if err != nil {
			// 留痕：用户会拿「为什么我的 agent 没出现」来问，静默跳过无法排查。
			logger.Warn(fmt.Sprintf("agentcore-subagent: 定义读取失败跳过 file=%s err=%v", name, err))
			continue
		}
		if def, ok := agentCoreSubagentFrontmatter(path, string(content)); ok {
			out = append(out, def)
		}
	}
	return out
}

// agentCoreSubagentBridgeName 工具名消解：避开 reserved（内核 8 规范名）与
// seen（已用名），重名追加 -2/-3。字符清洗复用 MCP 段白名单。
//
// 长度预算：段白名单截 64 + 序号后缀最多 3 字符（"-99"）= 67 < 128（API
// 工具名上限），无需再截。
//
// 与 MCP 桥名空间的隔离：T1 曾设想 seen 表与 MCP 桥命名共用一张，接线时
// 证实不可行——agentCoreMCPServerToolDefs 在自己内部建 seen 且签名不外露。
// 实际防线是「mcp__ 前缀剥除」（见 agentCoreSubagentTools）：MCP 桥名恒为
// mcp__ 前缀，子 agent 原名剥掉 mcp__ 前缀后再消解，两个名空间不可能相交。
func agentCoreSubagentBridgeName(raw string, reserved, seen map[string]bool) string {
	base := sanitizeAgentCoreMCPSegment(raw)
	candidate := base
	for i := 2; reserved[candidate] || seen[candidate]; i++ {
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
	seen[candidate] = true
	return candidate
}

// agentCoreSubagentBridge 把一个子 agent 定义包成内核 agentcore.Tool。
type agentCoreSubagentBridge struct {
	client      *agentcore.Client
	mainModel   string // 主 run 模型（兜底）
	defModel    string // frontmatter model（策略见 agentCoreSubagentModel）
	name        string // 已消解工具名
	description string
	body        string // 定义正文（子 run 指令）
	projectPath string
	// worktreeIsolated SUB-08：frontmatter `worktree: true` 时子 run 在独立
	// git worktree 执行（拿到并发槽后创建，收尾清理+diff 摘要进报告）。
	// false=共享目录（既有行为）。
	worktreeIsolated bool
	// delegateKernel SUB-09：非空（当前仅 "codex"）时子 run 跨内核委派。
	delegateKernel string
	// parentWriter SUB-09：父回合的 wire writer。跨内核委派（codex 子进程）
	// 的审批卡经它落父会话（验收「父会话可处理该子任务的审批」）。nil=无
	// 审批面（审批请求将拒绝）。
	parentWriter agentTerminalWriter
	// delegateRun SUB-09：委派回合的输入快照（父回合只读视图）。codex 子进程
	// 的策略门/projectPath/messageID 语义全部沿用父回合（验收「权限不因委派
	// 而扩大」）——快照而非活引用，父回合推进不影响已派发委派的策略基线。
	delegateRun agentAIRun
	// approvalHandler SUB-09：manager 的审批请求处理链（handleCodexAppServer-
	// Request 的函数化注入——桥不持有 manager 引用，避免把整个 manager 拖进
	// 桥的生命周期；构造期捕获一次）。
	approvalHandler func(ctx context.Context, run agentAIRun, writeJSON agentTerminalWriter, method string, params map[string]interface{}, fileChanges json.RawMessage) (map[string]interface{}, int, error)
	toolsWhitelist  []string
	env             *agentcore.ToolEnv // 主 run 的 ToolEnv（围栏/shell 策略共用）
	approve         func(context.Context, agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error)
	logf            func(string, ...interface{})
	// mcpTools：主 run 已建连的 mcp__ 桥工厂（子 run 继承同一 session，零重复建连）。
	// nil=无 MCP。
	mcpTools func() []agentcore.Tool
	// peerTools：设备互访工具工厂（peer.exec/peer.fetch_file/device_list/
	// device_info/device_note 桥）。nil=不注入。与 MCP 桥同款继承语义——主
	// run 能跨设备，子 agent 也应能（spec 缺口修补：此前子 registry 只装
	// 内置+MCP,主 agent 把跨设备任务 delegate 给子 agent 时子 agent 无从
	// 执行）。桥自带 journal 闭包(绑主 run session),复用实例零额外建连。
	peerTools func() []agentcore.Tool
	// bgTools：后台 shell 查询/终止工具工厂（BashOutput/KillShell 桥）。
	// nil=不注入。与 peerTools 同款继承语义+同款缺口修补口径——子 agent 经
	// 共享 ToolEnv 能用 Bash 的 run_in_background 起后台任务，内核成功文案
	// 指回 BashOutput/KillShell 消费；不注入则子 agent 每次后台启动都撞
	// 死胡同工具调用（2026-11-28 后台 shell 批评审 Important 1）。
	bgTools func() []agentcore.Tool
	// onToolCall：journal 回调——Task 调用本身与（经装饰器的）子 run 内置工具
	// 调用都会触发；nil=不记。
	onToolCall func(tool, summary string, isErr bool, result string)
	// contextWindow：主 run 的上下文窗口。子 run 与主 run 用同一模型、同一
	// 上游配额，窗口必须一致——否则子 run 按 200k 兜底压缩，大窗口会话里
	// 子 agent 反而先撞 prompt too long。
	contextWindow int
	// toolCeiling 是内核单工具窗口的覆盖值（TimeoutHint，2026-11-05 审计
	// 盲点 1）。桥的 Execute 是一整段子 run：默认 10 分钟窗口会把子 run 里
	// 等手机审批（SLA 24h）连坐掐死。取值见 agentCoreSubagentToolCeiling。
	toolCeiling time.Duration
	// skillsBlock 是主 run 同款的技能清单块（agentCoreSkillsPromptBlock 产
	// 出，装配期求值一次；2026-11-05 审计盲点 3——此前只注主 run System，
	// 子 registry 明明有 Read，渐进披露对子 agent 却失效）。空串=无副作用。
	skillsBlock string
	// mirror 是子 run 状态镜像（ai.subagent started/progress/completed|failed，
	// 2026-11-07：手机端此前对 agentcore 派发的子 agent 全程无感知）。nil=不发
	// （宿主未接线/既有测试路径），完全无感。
	mirror *agentCoreSubagentMirror
	// control 是本主 run 的子 agent 控制表（L3，2026-11-09）：per-task 停止与
	// 追加指令。nil=控制面不接线（既有测试路径），桥照常跑——控制是可选能力，
	// 不是子 run 的前置条件。
	control *agentCoreSubagentControl
	// egressRow 是父 run 的单次解析出口行（spec 二期 §5.0/§5.3a，4b 评审遗留
	// 4c 补线）：子 run 与主 run 同一 client 凭据出网，最终失败按同一行落
	// OnRequestError 上报（401/402 锁存、429 冷却、5xx 计数）。nil=父 run 走
	// 继承链或装配期未传行（缺省形态）→ reporter 返回 nil，缝不接——继承链/
	// builtin 流量经 56432 回环代理由路由层观测，宿主再报会双计数。
	egressRow *config.LLMEndpoint
}

// TimeoutHint 覆盖内核默认单工具窗口（agentcore.TimeoutHint）。
func (b *agentCoreSubagentBridge) TimeoutHint() time.Duration { return b.toolCeiling }

// Parallelizable 声明桥可并发（agentcore.Parallelizable）：子 run 各自独立
// 组装 registry/Config，互享状态只有 client（并发安全）/env（只读）/审批闭包
// （agentCoreSubagentTools 已互斥化）/journal（内部带锁）。内核据此把同回合
// 的多个子 agent 并发跑，对齐 claude Task 原生并行。
func (b *agentCoreSubagentBridge) Parallelizable() bool { return true }

// subSystem 组装子 run System prompt：基础提示 + 技能清单 + 定义正文。
// skillsBlock 为空时与历史拼接（prompt + "\n\n" + body）逐字节等价。
func (b *agentCoreSubagentBridge) subSystem() string {
	return b.subSystemWithProject(b.env)
}

// subSystemWithProject SUB-08：system prompt 的项目根与实际执行目录同源——
// worktree 隔离时子 run 的环境说明指向 worktree（否则模型被告知在主目录
// 干活，实际文件在别处）。共享目录路径返回同一串（缓存友好不必要，串拼接
// 便宜）。
func (b *agentCoreSubagentBridge) subSystemWithProject(env *agentcore.ToolEnv) string {
	root := b.projectPath
	if env != nil && strings.TrimSpace(env.ProjectPath) != "" {
		root = env.ProjectPath
	}
	prompt := agentCoreSystemPrompt(root) + b.skillsBlock + "\n\n" + b.body
	if b.worktreeIsolated {
		prompt += worktreeCommitInstruction()
	}
	return prompt
}

// worktreeCommitInstruction SUB-08：隔离子 run 的成果留存指令。worktree 在
// 专属分支 aliang-wt/<taskID> 上，子 agent 的 commit 留在分支（worktree
// 目录清理后分支仍在，报告给出 cherry-pick 指引）；**不 commit 的改动随
// worktree 清理永久丢失**（2026-12-17 真机：主工作区干净但改动全没了）。
// 这段指令拼进子 run system prompt 尾部——只对 worktreeIsolated 的桥生效。
func worktreeCommitInstruction() string {
	return "\n\n[工作区隔离——成果留存]\n" +
		"你正在一个独立的 git worktree 中工作（分支 aliang-wt/<taskID>）。" +
		"完成文件改动后，必须在收尾前用 git add -A && git commit -m \"<简短说明>\" 提交你的改动。" +
		"未提交的改动会随 worktree 清理永久丢失，用户将无法看到你的成果。" +
		"提交后正常报告你改了什么即可——合并回主分支由用户决定，不要自行 merge。"
}

// truncateAgentCoreSubagentTask 把 task 入参封到 maxBytes 字节内（rune 安全：
// 回退到完整 UTF-8 边界，绝不送非法字节序列上游），尾部附截断标记。

// agentCoreSubagentMirror 把 agentcore 子 run 的生命周期镜像成 ai.subagent
// 协议事件——此前该通道是 claude 专属，用户在手机上派 N 个子 agent（实测
// 2026-11-06 派 3 个调研）全程无感知。复用 claude 侧同一套基座：
// run.subagents registry（cap 64/upsert）+ activity.beginSubagent/endSubagent
// （idle 暂停+watchdog subagent ceiling 对 agentcore 子 run 同样生效）+
// agentAISubagentPayload 同款帧形（手机端 SubagentRows 零改动渲染）。帧经
// emit（newAgentCoreEmit 管道，JSON+\n 按行）进 ai 事件流，不进父 delta 流
// （子 run 仍静默 Emit=nil，防帧交错约束不变）。
//
// nil 安全：桥 mirror=nil（宿主未接线/既有测试路径）完全无感。
type agentCoreSubagentMirror struct {
	registry  *agentAISubagentRegistry
	activity  *agentAIActivity
	emit      func([]byte) error
	sessionID string
	messageID string
	seq       atomic.Int64
	// journal 是主 run 的调用记录 journal（nil=不落盘，既有测试路径）。tracked
	// 子 run 的 start/finish/工具行按 task_id 关联落盘，供读侧聚合子 agent 轨迹。
	journal *agentCoreJournal
	// SUB-02 实时文本节流:每个 task ≥agentCoreSubagentTextInterval 一帧,窗口内
	// 的增量合并、尾随补发一次(验收「最长 1 秒可见后续更新」)。
	textMu     sync.Mutex
	textLast   map[string]time.Time
	textTimers map[string]*time.Timer
	// SUB-08 工作区归属台账:taskID → 是否隔离(worktree)。queue 时记入;
	// beginRun 时非隔离任务若发现同回合已有隔离任务在跑/排队,把「共享工作区,
	// 与隔离子 agent 并行」的警示写进 current_step(验收「用户可看出任务的工作
	// 区归属;不具备隔离能力时明确告知」)。终态自然随任务退场,无泄漏面。
	workspaceMu     sync.Mutex
	worktreeTaskIDs map[string]bool
}

// agentCoreSubagentLiveTextCap 实时文本尾部保留的 rune 数——预览用,全文在终态
// result/summary;帧体不随子 run 输出无界增长。
const agentCoreSubagentLiveTextCap = 2000

// agentCoreSubagentTextInterval 实时文本帧的最小间隔(SUB-02 验收 1 秒)。
const agentCoreSubagentTextInterval = time.Second

// start 登记 started。tracked=false 表示 registry 拒收（cap 满），后续
// progress/finish 对该 taskID 静默降级（与 claude 侧 registry 满载 fail-soft
// 同语义——轨迹丢，任务不受影响）。
func (m *agentCoreSubagentMirror) start(bridgeName, description, task string) (string, bool) {
	if m == nil {
		return "", false
	}
	// taskID 含回合 messageID（spec H1）：mirror 每回合新建、seq 归零——裸 id
	// 跨回合重号会让 journal/读侧聚合串线，messageID 段消歧。
	taskID := fmt.Sprintf("agentcore-%s-%s-%d", m.messageID, bridgeName, m.seq.Add(1))
	// registry 以 toolUseID 为主键且非空必填——agentcore 侧没有 CC 的
	// tool_use_id，taskID 兼任（progress/finish 经 taskAliases 解析）。
	record, ok := m.registry.start(taskID, taskID, m.messageID, description, bridgeName, 1, "", false, time.Now())
	if !ok {
		return taskID, false
	}
	if m.journal != nil {
		m.journal.appendSubagentStart(m.sessionID, taskID, bridgeName, description, task, m.messageID)
	}
	m.activity.beginSubagent()
	m.emitRecord(record)
	return taskID, true
}

// queue 排队登记（审计 2026-11-10 ③）：在拿并发槽**之前**占 task_id、登记
// queued 记录并发帧——排队期面板可见（vm129 实测排队 2m31s 零帧=隐身）。
// 不落 journal start 行：读侧不认识 queued 行，且排队期崩溃无 sidechain
// 可丢；started 行在真正起跑（beginRun）时才落。tracked=false（registry
// 拒收）时排队期静默，与 start 的 fail-soft 同口径。
func (m *agentCoreSubagentMirror) queue(bridgeName, description, task string) (string, bool) {
	return m.queueWorkspace(bridgeName, description, task, false)
}

// queueWorkspace SUB-08:isolated=true 的任务记入工作区台账,供 beginRun 的
// 共享目录告警判定。isolated=false(默认)走原 queue 语义。
func (m *agentCoreSubagentMirror) queueWorkspace(bridgeName, description, task string, isolated bool) (string, bool) {
	if m == nil {
		return "", false
	}
	if isolated && m != nil {
		m.workspaceMu.Lock()
		if m.worktreeTaskIDs == nil {
			m.worktreeTaskIDs = map[string]bool{}
		}
		m.workspaceMu.Unlock()
	}
	taskID := fmt.Sprintf("agentcore-%s-%s-%d", m.messageID, bridgeName, m.seq.Add(1))
	record, ok := m.registry.startQueued(taskID, taskID, m.messageID, description, bridgeName, 1, "", false, time.Now())
	if !ok {
		return taskID, false
	}
	if isolated {
		m.workspaceMu.Lock()
		m.worktreeTaskIDs[taskID] = true
		m.workspaceMu.Unlock()
	}
	// SUB-08 告警腿：非隔离（共享目录）任务与隔离子 agent 同回合并行时，把
	// 工作区归属写进 current_step（验收「用户可看出任务的工作区归属」——非
	// 隔离的并行写任务必须能从面板看出「我和谁共享目录」）。
	step := "排队等待并发槽"
	if !isolated && m.hasWorktreeTasksLocked() {
		step += " · 共享主工作区（另有隔离子 agent 并行，本任务未隔离）"
	}
	record.CurrentStep = step
	m.emitRecord(record)
	return taskID, true
}

// hasWorktreeTasksLocked 本回合是否已有隔离子 agent 在册（跑/排队都算——
// 排队中的隔离任务即将持有 worktree，共享目录任务与它并行同样有交织面）。
func (m *agentCoreSubagentMirror) hasWorktreeTasksLocked() bool {
	if m == nil {
		return false
	}
	m.workspaceMu.Lock()
	defer m.workspaceMu.Unlock()
	return len(m.worktreeTaskIDs) > 0
}

// beginRun 拿到并发槽后 queued → started：journal start 行此刻才落（排队期
// 不落，见 queue）、activity 起跑钟此刻开始（排队等待不算子 run 活跃）。
func (m *agentCoreSubagentMirror) beginRun(taskID, bridgeName, description, task string) {
	if m == nil || taskID == "" {
		return
	}
	record, ok := m.registry.beginQueued(taskID, time.Now())
	if !ok {
		return // 未 tracked / 已终态：静默（与 start 的 tracked 短路同口径）
	}
	if m.journal != nil {
		m.journal.appendSubagentStart(m.sessionID, taskID, bridgeName, description, task, m.messageID)
	}
	m.activity.beginSubagent()
	m.emitRecord(record)
}

// abandonQueued 排队期终止（父回合取消 / 排队期被单独 stop）：queued →
// interrupted 终态帧 + registry 收账。只发帧不落 journal——排队期从未落
// start 行，落 finish 会产出「有终态无起点」的孤儿行骗读侧。
func (m *agentCoreSubagentMirror) abandonQueued(taskID, reason string) {
	if m == nil || taskID == "" {
		return
	}
	record, ok := m.registry.abandonQueued(taskID, reason, time.Now())
	if !ok {
		return
	}
	if err := m.emitRecord(record); err != nil {
		// 终态帧没出去（排队期整回合停止/看门狗击杀时 ctx 守卫先关了 emit
		// 管道——与 finish 路径同构的确定性丢失，复核 2026-11-10 P2）：置位
		// 重发标记，finalizeRunSubagents 在 writeJSON 仍活的收尾路径补发。
		m.registry.markTerminalUnsent(taskID)
	}
}

// progress 由子 run 工具调用驱动（current_step/last_tool/tool_uses 进手机
// 状态行），并对齐 claude 侧语义喂 watchdog 进度钟（subagentProgress——子
// run 静默期间主 run 无 delta，不喂钟的话 no-progress 窗口会误杀长任务）。
func (m *agentCoreSubagentMirror) progress(taskID, currentStep, lastTool string, uses int) {
	if m == nil || taskID == "" {
		return
	}
	record, ok := m.registry.progress(taskID, time.Now(), agentAISubagentProgress{
		CurrentStep: currentStep,
		LastTool:    lastTool,
		ToolUses:    uses,
	})
	if !ok {
		return
	}
	m.activity.subagentProgress()
	m.emitRecord(record)
}

// textDelta SUB-02:子 run 的一段实时文本(delta)→ 记录尾部 + 喂看门狗进度钟 +
// 节流发 progress 帧。文字产出也是活性证据(纯文本长输出期间没有工具行)。
func (m *agentCoreSubagentMirror) textDelta(taskID, delta string) {
	if m == nil || taskID == "" || delta == "" {
		return
	}
	record, ok := m.registry.appendText(taskID, delta, agentCoreSubagentLiveTextCap, time.Now())
	if !ok {
		return
	}
	if m.activity != nil {
		m.activity.subagentProgress()
	}
	m.emitTextThrottled(taskID, record)
}

// emitTextThrottled 距上一帧 ≥间隔立刻发;否则合并进窗口,首次进入窗口时起一个
// 定时器在窗口边界补发当时的最新记录(后续 delta 不再重复起定时器)。
func (m *agentCoreSubagentMirror) emitTextThrottled(taskID string, record agentAISubagent) {
	m.textMu.Lock()
	if m.textLast == nil {
		m.textLast = map[string]time.Time{}
		m.textTimers = map[string]*time.Timer{}
	}
	since := time.Since(m.textLast[taskID])
	if since >= agentCoreSubagentTextInterval {
		m.textLast[taskID] = time.Now()
		m.textMu.Unlock()
		_ = m.emitRecord(record)
		return
	}
	if _, pending := m.textTimers[taskID]; pending {
		m.textMu.Unlock()
		return
	}
	wait := agentCoreSubagentTextInterval - since
	m.textTimers[taskID] = time.AfterFunc(wait, func() {
		m.textMu.Lock()
		delete(m.textTimers, taskID)
		m.textLast[taskID] = time.Now()
		m.textMu.Unlock()
		if rec, ok := m.registry.appendText(taskID, "", 0, time.Time{}); ok {
			_ = m.emitRecord(rec)
		}
	})
	m.textMu.Unlock()
}

// agentCoreSubagentTextDelta 从内核 Emit 的 stream_event 帧里取 text_delta 文本
// (只认 text_delta;thinking / tool_use / message 帧一律忽略)。解析失败返回空。
func agentCoreSubagentTextDelta(frame []byte) string {
	var f struct {
		Type  string `json:"type"`
		Event *struct {
			Type  string `json:"type"`
			Delta *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		} `json:"event"`
	}
	if json.Unmarshal(frame, &f) != nil || f.Type != "stream_event" || f.Event == nil ||
		f.Event.Type != "content_block_delta" || f.Event.Delta == nil || f.Event.Delta.Type != "text_delta" {
		return ""
	}
	return f.Event.Delta.Text
}

// finish 登记终态（completed|failed）并配平 activity 计数。summary 截到
// 200 rune——claude 侧 Summary 是短摘要，手机 SubagentRows 只渲染两行；
// 完整最终文本已经在桥的返回值里（64KB 封顶），不重复进帧。
func (m *agentCoreSubagentMirror) finish(bridgeName, taskID, phase, summary string, duration time.Duration, totalTokens int64) {
	if m == nil || taskID == "" {
		return
	}
	// SUB-08:任务退场清工作区台账(幂等;终态后不再参与告警判定)。
	m.workspaceMu.Lock()
	delete(m.worktreeTaskIDs, taskID)
	m.workspaceMu.Unlock()
	// 测量粒度下限：极快子 run（本地回环可亚毫秒）取整后为 0，payload
	// builder 对 0 值省键——手机端就看不到耗时字段了，标 1ms 兜底。
	ms := duration.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	// 先把 usage 写回注册表再 finish（2026-11-17 审计 P2）：finish 返回的是
	// map 值拷贝，旧实现只改拷贝，注册表那份恒为 0——drainUnsentTerminals
	// 补发的终态帧里 total_tokens/duration_ms 恒缺。写回后拷贝与注册表同步。
	m.registry.enrichUsage(taskID, totalTokens, ms)
	record, ok := m.registry.finish(taskID, phase, truncateAgentText(summary, 200), time.Now())
	if ok {
		if record.EndedAt.IsZero() {
			record.EndedAt = time.Now()
		}
		if err := m.emitRecord(record); err != nil {
			// 终态帧没出去(整回合停止/看门狗击杀时 ctx 守卫先关了 emit 管道,
			// 撞上关闭的 io.Pipe 即错):置位重发标记,finalizeRunSubagents 在
			// writeJSON 仍活的收尾路径补发(2026-11-10 审计 CONFIRMED P2)。
			m.registry.markTerminalUnsent(taskID)
		}
		// journal finish 行与帧同生命周期（registry ok 之内）：summary 截
		// 200 rune，result 留子 run 最终文本全文（64KB rune 安全封顶）。裸
		// 字节截断会在切点劈开多字节 rune——journal 是持久化留痕，绝不能
		// 送非法字节序列。
		if m.journal != nil {
			m.journal.appendSubagentFinish(m.sessionID, taskID, phase,
				truncateAgentText(summary, 200),
				truncateAgentCoreMCPOutputRuneSafe(summary, 64*1024),
				totalTokens, ms)
		}
	}
	m.activity.endSubagent()
}

// appendTurnLine 落子 run 的回合输出行（L2 sidechain）。只在本子 agent 被
// tracked（registry 收下）时调用——未 tracked 时不落任何行，与 start/finish/
// tool 三类的 gating 一致（不给面板造无主轨迹）。
func (m *agentCoreSubagentMirror) appendTurnLine(taskID string, turn int, text, thinking string, tokens int) {
	if m == nil || m.journal == nil || taskID == "" {
		return
	}
	m.journal.appendSubagentTurn(m.sessionID, taskID, turn, text, thinking, tokens)
}

// appendToolLine 落子 agent 的工具轨迹行（kind=tool + subagent_task_id）。
// 桥 Execute 的 toolHook 在 tracked 分支用它替代原 b.onToolCall——同一工具
// 调用只落一行（带关联键），读侧按 task_id 聚合，不与主会话工具混流。
// taskID 空串（未 tracked）守卫兜底。
func (m *agentCoreSubagentMirror) appendToolLine(taskID, tool, summary string, isErr bool, result string) {
	if m == nil || m.journal == nil || taskID == "" {
		return
	}
	m.journal.appendSubagentTool(m.sessionID, taskID, tool, summary, isErr, result)
}

// emitRecord 与内核帧同构：JSON+换行（宿主按行读），session_id 由
// agentAISubagentPayload 携带。返回 emit 错误——调用方据此判断帧是否真出去
// 了(emit==nil 是宿主未接线的测试路径,恒 nil)。
func (m *agentCoreSubagentMirror) emitRecord(record agentAISubagent) error {
	if m.emit == nil {
		return nil
	}
	raw, err := json.Marshal(agentAISubagentPayload(m.sessionID, record))
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return m.emit(raw)
}
func truncateAgentCoreSubagentTask(task string, maxBytes int) string {
	if maxBytes <= 0 || len(task) <= maxBytes {
		return task
	}
	cut := task[:maxBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + fmt.Sprintf("\n\n[系统提示：任务超长，已在传输层截断——原始 %d 字节，保留前 %d 字节。请按现有内容执行，勿复述本提示]", len(task), len(cut))
}

// truncateAgentCoreMCPOutputRuneSafe 是 truncateAgentCoreSubagentTask 的去标
// 记版：字节封顶 + 回退 UTF-8 边界（复用同一 rune 回退循环），截断尾巴不带
// 提示标记。journal 的子 agent result 落盘用它——持久化留痕绝不送非法字节
// 序列（裸字节截断会把切点劈进多字节 rune，读侧解析即 U+FFFD 垃圾）。
// maxBytes<=0 或 len(s)<=maxBytes 原样返回。
func truncateAgentCoreMCPOutputRuneSafe(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := s[:maxBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

func (b *agentCoreSubagentBridge) Name() string        { return b.name }
func (b *agentCoreSubagentBridge) Description() string { return b.description }
func (b *agentCoreSubagentBridge) InputSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"task": map[string]interface{}{"type": "string", "description": "交给该子 agent 的任务描述"},
		},
		"required": []interface{}{"task"},
	}
}

// agentCoreSubagentModel 模型策略（spec §6）：定义 model 空/等于主模型 → 沿用；
// glm-* → 采用；其余（claude 系）→ Warn 并回落主模型（网关只路由 glm-*）。
//
// 前缀判断用精确小写字面：网关只认小写 glm-*，"GLM-5.2" 原样发上游只会换来
// model_not_found，不如回落主模型。Warn 频次=每次 Task 调用一条（模型策略在
// Execute 里逐次求值），非每 run 一次。
func agentCoreSubagentModel(defModel, mainModel string) string {
	defModel = strings.TrimSpace(defModel)
	if defModel == "" || defModel == mainModel {
		return mainModel
	}
	if strings.HasPrefix(defModel, "glm-") {
		return defModel
	}
	logger.Warn(fmt.Sprintf("agentcore-subagent: 定义 model %q 非 glm-*，忽略回落主模型 %s", defModel, mainModel))
	return mainModel
}

// subRegistry 组装子 run 工具表：内置工具（遍历 agentcore.DefaultRegistry
// 的 Defs() 派生——内核加新工具自动跟进，frontmatter 白名单生效，规范名
// 精确匹配，白名单未知名忽略+Warn）+ MCP 桥 + peer 设备互访桥（两者自带
// onCall/journal 无需装饰、不受 frontmatter 白名单过滤——白名单语义只对
// 内核内置名生效，与 MCP 既有先例一致）；**不含任何子 agent 桥（depth=1
// 结构保证）**。toolHook 非 nil 时内置工具经装饰器回调（journal+状态镜像
// 组合钩子，由 Execute 组装）；nil=不装饰。
func (b *agentCoreSubagentBridge) subRegistry(mcpTools []agentcore.Tool, toolHook func(tool, summary string, isErr bool, result string)) *agentcore.Registry {
	base := agentcore.DefaultRegistry()
	registry := agentcore.NewRegistry()
	kernelDefs := base.Defs()
	kernelNames := make([]string, 0, len(kernelDefs))
	for _, def := range kernelDefs {
		kernelNames = append(kernelNames, def.Name)
		tool, ok := base.Get(def.Name)
		if !ok {
			continue // 防御：Defs/Get 同源理论上不可达
		}
		if len(b.toolsWhitelist) > 0 && !containsString(b.toolsWhitelist, def.Name) {
			continue
		}
		if toolHook != nil {
			tool = &agentCoreJournalToolDecorator{inner: tool, onCall: toolHook}
		}
		registry.Register(tool)
	}
	for _, w := range b.toolsWhitelist {
		if !containsString(kernelNames, w) {
			logger.Warn(fmt.Sprintf("agentcore-subagent: 白名单未知名忽略 name=%s", w))
		}
	}
	for _, tool := range mcpTools {
		registry.Register(tool)
	}
	if b.peerTools != nil {
		for _, tool := range b.peerTools() {
			registry.Register(tool)
		}
	}
	if b.bgTools != nil {
		for _, tool := range b.bgTools() {
			registry.Register(tool)
		}
	}
	return registry
}

// agentCoreJournalToolDecorator 包装内核工具，把每次调用记 journal tool 行
// （子 run 内置工具的轨迹；MCP 桥自带 onCall 不需要装饰）。
type agentCoreJournalToolDecorator struct {
	inner  agentcore.Tool
	onCall func(tool, summary string, isErr bool, result string)
}

func (d *agentCoreJournalToolDecorator) Name() string        { return d.inner.Name() }
func (d *agentCoreJournalToolDecorator) Description() string { return d.inner.Description() }
func (d *agentCoreJournalToolDecorator) InputSchema() map[string]interface{} {
	return d.inner.InputSchema()
}
func (d *agentCoreJournalToolDecorator) Execute(ctx context.Context, input map[string]interface{}, env *agentcore.ToolEnv) (result agentcore.ToolResult) {
	summary := summarizeAgentCoreMCPInput(input)
	defer func() {
		if rec := recover(); rec != nil {
			result = agentcore.ToolResult{Content: fmt.Sprintf("工具执行崩溃（已兜底）: %v", rec), IsError: true}
			safeOnToolCall(d.onCall, d.inner.Name(), summary, true, result.Content)
		}
	}()
	res := d.inner.Execute(ctx, input, env)
	safeOnToolCall(d.onCall, d.inner.Name(), summary, res.IsError, res.Content)
	return res
}

// safeOnToolCall journal 回调的 panic 不许二次炸、也不许搅了已定的工具结果
// （与 MCP 桥 safeOnCall 同款兜底）；Task 行与装饰器路径统一走它。
func safeOnToolCall(onCall func(tool, summary string, isErr bool, result string), tool, summary string, isErr bool, result string) {
	if onCall == nil {
		return
	}
	defer func() { _ = recover() }()
	onCall(tool, summary, isErr, result)
}

// taskApprove 给子 run 的审批闭包打上任务身份(SUB-04):决策仍是 b.approve——
// 父 run 同一道门(gate 串行、同一 run 的策略/会话记忆),权限严格沿用;只在
// ctx 里带上 task id / 类型 / 任务描述,agentCoreApprove 构造审批请求时取出
// 写进卡片(「哪个子 agent 的哪个任务在等」)。
func (b *agentCoreSubagentBridge) taskApprove(taskID, description string) func(context.Context, agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
	if description != "" {
		// 卡片用:纯 rune 安全截断,不带「任务超长」系统提示(那是发往上游的
		// 任务文本口径,236 真机卡片上混进了这句提示)。
		description = truncateAgentCoreMCPOutputRuneSafe(description, 240)
	}
	return func(ctx context.Context, req agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
		return b.approve(withAgentCoreSubagentApprovalOrigin(ctx, agentCoreSubagentApprovalOrigin{
			TaskID:      taskID,
			Type:        b.name,
			Description: description,
		}), req)
	}
}

// subTextEmitter SUB-02:子 run 的 Emit 出口——只解析 text_delta 转成 mirror 的
// 实时文本(ai.subagent progress 帧,≤1 帧/秒),不向父 delta 流写任何 ai.delta
// (spec §3 的帧隔离约束不变)。mirror 为 nil(未 tracked / 测试裸桥)时不装。
func (b *agentCoreSubagentBridge) subTextEmitter(taskID string) func([]byte) error {
	if b.mirror == nil {
		return nil
	}
	return func(frame []byte) error {
		if text := agentCoreSubagentTextDelta(frame); text != "" {
			b.mirror.textDelta(taskID, text)
		}
		return nil
	}
}

// Execute：递归子 run。ctx 继承（内核单工具窗口由 TimeoutHint 覆盖为
// toolCeiling，默认 6h——不再是 10 分钟，见 agentCoreSubagentToolCeiling）。
// 子 Config 显式置零：Emit=nil（子 run 静默，防帧交错进父管道）。Hooks 只接
// 两个自有通道（OnTurnEnd 落 sidechain、GetSteeringMessages 吃子 run 自己的
// 追加指令队列）——子 run 绝不碰主 run 的插话队列，spec §3 的原始约束成立。
func (b *agentCoreSubagentBridge) Execute(ctx context.Context, input map[string]interface{}, _ *agentcore.ToolEnv) (result agentcore.ToolResult) {
	task, _ := input["task"].(string)
	if strings.TrimSpace(task) == "" {
		return agentcore.ToolResult{Content: "task 参数必填", IsError: true}
	}
	task = truncateAgentCoreSubagentTask(task, agentCoreSubagentTaskCap)
	// 卡片用的任务描述:续跑简报注入前的原文(简报前置说明不是用户派的活)。
	taskDesc := task
	// 续跑简报注入（L3，2026-11-09）：resume_task_id 指向上回合被中断的那个子
	// agent，把它的 sidechain 逐回合进展作为前置说明塞进本轮任务。见
	// subagentSidechainBriefing 的注释——这是「接着干」的诚实降级，不是重放
	// 消息（sidechain 没有 tool_use/tool_result，重放会造出非法历史）。
	// 简报拿不到（旧 journal/没跑完一回合）时静默跳过：普通派发。
	if resumeID, ok := input["resume_task_id"].(string); ok {
		if resumeID = strings.TrimSpace(resumeID); resumeID != "" && b.mirror != nil && b.mirror.journal != nil {
			if briefing := b.mirror.journal.subagentSidechainBriefing(b.mirror.sessionID, resumeID, agentCoreSubagentBriefingMaxChars); briefing != "" {
				task = "【续跑上下文】下面是你上一次尝试同一个任务时已经做过的进展（那次被中断了）。" +
					"请接着它的进度继续，不要从头重做；如果简报里的方向已经过时，以本次任务描述为准。\n\n" +
					briefing + "\n\n【本次任务】\n" + task
				task = truncateAgentCoreSubagentTask(task, agentCoreSubagentTaskCap)
			}
		}
	}
	// 状态镜像：queued（排队）→ started → progress（子 run 工具调用驱动）→
	// completed|failed。终态在 defer 里发（text/isErr 就绪后）。defer 只在
	// tracked 时挂——registry 拒收（cap 满/nil）时不 finish：begin/end 配平靠
	// start 的 tracked 短路保证，孤儿 finish 行还会骗读侧「有终态无起点」。
	// journal 闭包与 progress 组成同一装饰钩子——tracked 时子 run 内置工具
	// 改走 appendToolLine（带 subagent_task_id 关联键），未 tracked 保持
	// b.onToolCall 原样（主会话普通 tool 行）。
	//
	// 排队登记前置（审计 2026-11-10 ③）：task_id 与控制句柄在拿并发槽**之前**
	// 就位——排队期发 queued 帧（面板可见）、句柄可 stop（cancel 掐断排队等
	// 待）。排队期不落 journal start 行；started 行在真正拿到槽的 beginRun
	// 时刻才落。task 截断进 start 行（中断注入数据面）：rune 安全 200 rune，
	// 与 finish summary 同口径——崩溃后主 LLM 仍知道当时派的是什么活。
	taskBrief := truncateAgentText(task, 200)
	subTaskID, tracked := b.mirror.queue(b.name, b.description, taskBrief)
	isErr := false
	text := ""
	var totalTokens int64
	// 子 run 的 ctx 从父 ctx 派生（L3 控制面）：per-task 停止=只 cancel 这一条，
	// 父级取消（整回合停止/超时/watchdog）照旧级联——停止语义只增不减。子 run
	// 收尾后必须归还 cancel（defer 兜底，防 ctx 泄漏）。
	subCtx, subCancel := context.WithCancel(ctx)
	// 控制句柄登记（L3）：外部据此按 task_id 停下来/追加指令。control=nil
	// （测试路径/宿主未接线）时 register 返回 nil，后续都用 nil 安全的空操作。
	// 排队期即登记（③）：排队中 stop=cancel subCtx → 排队等待被打断。
	handle := b.control.register(subTaskID, b.name, subCancel)
	var toolUses atomic.Int64
	var turnCounter atomic.Int64
	// 收尾顺序（defer LIFO）：先跑下面的 finish（要读 subCtx.Err() 判相位），
	// 再跑这里归还 cancel——反了会让「per-task 停止」被判成 completed。
	defer func() {
		if handle != nil {
			b.control.unregister(handle.taskID)
		}
		subCancel()
	}()

	// 并发闸（2026-11-10 vm130 事故）：排队拿槽再起跑。等待听父 ctx 与 subCtx
	// 两个取消源（③：排队可停）。排队终止时发 queued→interrupted 终态帧，
	// 不产出孤儿 journal 行（排队期从未落 start 行）。
	if err := b.control.acquireRunQueued(ctx, subCtx); err != nil {
		if tracked {
			reason := "父回合已结束，排队终止"
			if ctx.Err() == nil && subCtx.Err() != nil {
				reason = "排队中被停止"
			}
			b.mirror.abandonQueued(subTaskID, reason)
		}
		return agentcore.ToolResult{Content: "运行已取消，子 agent 未启动（并发排队中被终止）", IsError: true}
	}
	defer b.control.releaseRun()
	// queued → started：StartedAt 从真正起跑起算（DurationMs=纯执行时长，
	// 不含排队等待）。
	startedAt := time.Now()
	b.mirror.beginRun(subTaskID, b.name, b.description, taskBrief)

	// SUB-09 跨内核委派分叉：kernel: codex 的定义在此进入一次性 codex
	// app-server 子进程（不建会话/不绑定/无 steer/goal）。审批经父回合
	// writeJSON 落父会话（同一道策略门）；进度经 mirror 喂面板；终态经
	// 统一的 finish defer（下面 tracked 块）落台账——面板语义与 agentcore
	// 子 run 完全一致。走完即返回，不走 agentcore 子 run。
	if b.delegateKernel == "codex" {
		uses := 0
		text, err := b.codexDelegateRun(subCtx, b.delegateRun, task, b.parentWriter, func(step string) {
			uses++
			if tracked {
				b.mirror.codexDelegateEmitProgress(subTaskID, step, "codex", uses)
			}
		})
		if tracked {
			finishText := text
			if err != nil {
				finishText = strings.TrimSpace(firstNonEmpty(text, err.Error()))
			}
			if b.worktreeIsolated {
				// 工作区隔离与跨内核互斥（设计 §5）：委派子进程跑在共享目录，
				// 不吃 worktree 分叉——如实告知而非静默混用。
				finishText = strings.TrimSpace(finishText + worktreeFallbackNote())
			}
			phase := "completed"
			if err != nil {
				phase = "failed"
				if subCtx.Err() != nil {
					phase = "interrupted"
				}
			}
			b.mirror.finish(b.name, subTaskID, phase, finishText, time.Since(startedAt), 0)
		}
		if err != nil {
			return agentcore.ToolResult{Content: fmt.Sprintf("codex 委派失败: %v", err), IsError: true}
		}
		return agentcore.ToolResult{Content: text}
	}

	var mcpTools []agentcore.Tool
	if b.mcpTools != nil {
		mcpTools = b.mcpTools()
	}
	if tracked {
		defer func() {
			// 相位判定先取消后错误（2026-11-09 审计）：主回合停止/超时时
			// agentcore.Run 返回的 err 就是 ctx 错，isErr 会被置 true——若先判
			// isErr 会把取消错标 failed，与 claude 侧 finalizeRunSubagents 的
			// live interrupted 口径分裂（面板历史卡 vs 实时卡语义不一致）。
			// 读 subCtx 而不是 ctx（L3）：per-task 停止只 cancel 子 ctx，父 ctx
			// 仍活着——看 ctx 会把「单独停掉这个子 agent」错标 completed。
			// 2026-11-17 审计 P2：cancel 落在 Run 成功返回与 defer 读取之间的
			// 完成窗口时，成果已作为 tool result 交付并被消费——canceled 单独
			// 不足以判 interrupted，必须叠加「run 确实没跑完」（isErr，取消在
			// agentcore.Run 里以 err 形态上浮）或「无产出」。有完整报告的成功
			// 返回恒判 completed，台账与对话不再分裂。
			phase := "completed"
			if subCtx.Err() != nil && isErr {
				phase = "interrupted"
			} else if subCtx.Err() != nil && text == "" {
				// 防御：取消以成功形态返回但零产出——按中断算。
				phase = "interrupted"
			} else if isErr {
				phase = "failed"
			}
			b.mirror.finish(b.name, subTaskID, phase, text, time.Since(startedAt), totalTokens)
		}()
	}
	var toolHook func(tool, summary string, isErr bool, result string)
	if tracked {
		toolHook = func(tool, summary string, isErr bool, result string) {
			b.mirror.appendToolLine(subTaskID, tool, summary, isErr, result)
			n := int(toolUses.Add(1))
			b.mirror.progress(subTaskID, fmt.Sprintf("工具 #%d: %s", n, tool), tool, n)
		}
	} else if b.onToolCall != nil {
		toolHook = b.onToolCall
	}
	// model 覆盖（原生派发面 2026-11-09）：input 显式给 model 时优先于定义
	// frontmatter——派发者按任务选档（claude Task model 参数同语义）；策略
	// 仍走 agentCoreSubagentModel（仅 glm-* 生效，其余回落主模型）。
	defModel := b.defModel
	if v, ok := input["model"].(string); ok {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			defModel = trimmed
		}
	}
	// SUB-08 工作区隔离：`worktree: true` 的定义在拿到并发槽后创建独立
	// git worktree，子 run 的 ToolEnv.ProjectPath 指向它（相对路径解析/
	// system prompt/围栏全部落 worktree）。共享 b.env 的其余字段（Shell
	// 策略/审批/围栏闭包）语义不变——隔离的是文件系统视角，不是权限。
	// 创建失败/非 git 项目回退共享目录 + 报告说明（验收「不具备隔离能力
	// 时明确告知」），绝不 fail-closed 卡死任务。收尾 defer 清理 worktree
	// 并把 diff 摘要并入 text（报告尾部）。
	taskEnv := b.env
	wtPath := ""
	wtNote := ""
	if b.worktreeIsolated && b.delegateKernel == "" {
		if wt, ok := worktreeCreate(b.projectPath, subTaskID); ok {
			wtPath = wt
			clone := *b.env
			clone.ProjectPath = wt
			taskEnv = &clone
			b.mirror.progress(subTaskID, "工作区隔离: "+wt, "", 0)
		} else {
			wtNote = worktreeFallbackNote()
		}
	}
	if wtPath != "" {
		defer func() {
			diffStat := worktreeDiff(b.projectPath, wtPath)
			branch := worktreeBranchOf(wtPath)
			branchCommits := worktreeBranchSummary(b.projectPath, branch)
			if text != "" || diffStat != "" || branchCommits != "" {
				text = strings.TrimSpace(text + worktreeReportBlock(wtPath, diffStat, branch, branchCommits))
			}
			// 清 worktree 目录但保留分支（分支上的 commit 是成果留存面）；
			// worktree remove 只删工作目录与 admin 记录，分支引用不受影响。
			worktreeRemove(b.projectPath, wtPath)
		}()
	} else if wtNote != "" {
		defer func() {
			text = strings.TrimSpace(text + wtNote)
		}()
	}
	cfg := &agentcore.Config{
		Client:  b.client,
		Model:   agentCoreSubagentModel(defModel, b.mainModel),
		System:  b.subSystemWithProject(taskEnv),
		Tools:   b.subRegistry(mcpTools, toolHook),
		Env:     taskEnv,
		Approve: b.taskApprove(subTaskID, taskDesc),
		Logf:    b.logf,
		// 与主 run 同窗口：子 run 的自动压缩阈值跟随会话设置。
		ContextWindow: b.contextWindow,
		// 与主 run 同阈值：子 agent 同样跑 loop，打转守卫口径必须一致
		// （仪表盘 customer.agentcore.max_identical_tool_turns；0 走内核默认）。
		MaxIdenticalToolTurns: config.GetGlobalConfig().EffectiveAgentCoreMaxIdenticalToolTurns(),
		// Emit 只接 text_delta 转实时文本（SUB-02，见 subTextEmitter）：不向父 delta
		// 流写任何 ai.delta——spec §3「子 run 帧不交错进父管道」约束不变,出口只有
		// ai.subagent progress 帧(≤1 帧/秒)。mirror 为 nil(未 tracked)时仍为 nil。
		// Hooks 只接四个：
		//   OnTurnEnd —— 子 run 的每回合 assistant 输出落 sidechain journal
		//     （L2，2026-11-09）：崩溃后成果可查、中断重派能接上下文。
		//   GetSteeringMessages —— per-task 追加指令队列（L3，2026-11-09）。
		//     spec §3 曾以「复用父队列会让子 run 窃走主 run 待插话」为由留
		//     nil；这里用的是**子 run 自己的**独立队列（handle.steer），主 run
		//     的插话队列一个字节都不会被子 run 取走，该约束依然成立。
		//   OnRetry —— 上游重试活性旁路（vm129 审计 2026-11-10）：Emit=nil
		//     把 api_retry 帧一并吞掉，429/慢上游重试链（最坏 ~12-14.5min）
		//     在面板上纯静默=「派完就卡死」的直接机理。经 mirror 发最小
		//     progress（lastTool 传空串——registry 只非空覆盖，不丢既有工具
		//     名），watchdog 进度钟顺带被喂（subagentProgress），stale 判死
		//     不再误伤长重试。
		//   OnRequestError —— 父 run 解析行的失败上报缝（spec 二期 §5.3a，4b
		//     评审遗留 4c 补线）：子 run 与主 run 同一凭据出网，最终失败按同一
		//     行上报；父行走继承链/builtin（egressRow nil/builtin）时缝不接，
		//     该流量由路由层观测，宿主再报会双计数。
		// 四个钩子都只碰 journal/自有队列/registry/上报缝（各自带锁）。OnRetry
		// 另经 mirror 写 ai.subagent 状态帧（与内核帧同一 emit 管道，io.Pipe
		// 串行化保帧原子）——spec §3 约束的是子 run 的 Emit/delta 通道（Emit=
		// nil，见上），该约束不受影响。
		Hooks: agentcore.LoopHooks{
			OnRequestError: agentCoreRequestErrorReporter(b.egressRow),
			OnTurnEnd: func(tr agentcore.TurnResult) {
				if !tracked || b.mirror == nil {
					return
				}
				turnN := int(turnCounter.Add(1))
				tokens := 0
				if tr.Usage != nil {
					tokens = tr.Usage.InputTokens + tr.Usage.OutputTokens
				}
				b.mirror.appendTurnLine(subTaskID, turnN,
					truncateAgentText(tr.Text, agentCoreSubagentTurnTextCap),
					truncateAgentText(tr.Thinking, agentCoreSubagentTurnThinkingCap),
					tokens)
			},
			OnRetry: func(n agentcore.RetryNotice) {
				if !tracked || b.mirror == nil {
					return
				}
				b.mirror.progress(subTaskID,
					fmt.Sprintf("上游重试 #%d（%s）", n.Attempt, agentCoreRetryKindLabel(n)),
					"", int(toolUses.Load()))
			},
			GetSteeringMessages: func() []agentcore.Message {
				if handle == nil {
					return nil
				}
				return handle.steer.drain()
			},
		},
		Emit: b.subTextEmitter(subTaskID),
	}
	res, err := agentcore.Run(subCtx, cfg, []agentcore.Message{{Role: "user", Content: task}})
	if err != nil {
		// 用户 / 控制指令停掉(per-task stop、父 run 停止)不是「执行失败」——报告
		// 文案按停止口径写,phase 仍走 interrupted(isErr 保持 true,248 真机:
		// 面板显示「子 agent 执行失败: context canceled」)。
		if subCtx.Err() != nil && (errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "context canceled")) {
			isErr, text = true, "子 agent 已停止"
		} else {
			isErr, text = true, "子 agent 执行失败: "+err.Error()
		}
	} else if res != nil && res.IsError {
		isErr, text = true, "子 agent 内部错误: "+res.Text
	} else if res != nil {
		text = res.Text
		// 子 run token 用量（对照 claude 侧 progress usage.total_tokens）。
		totalTokens = int64(res.Usage.InputTokens + res.Usage.OutputTokens)
	}
	// Task 调用本身也记 tool 行（spec §7：Task 调用与子 run 内部调用都记）。
	// 时序：这行在子 run 结束后才落（完成时刻），子 run 内部工具行（装饰器）
	// 在先——与 MCP 桥同一机制，journal 里父行永远后于子行。
	safeOnToolCall(b.onToolCall, b.name, summarizeAgentCoreMCPInput(map[string]interface{}{"task": task}), isErr, text)
	return agentcore.ToolResult{Content: truncateAgentCoreMCPOutput(text), IsError: isErr}
}

// agentCoreSubagentReservedNames 是子 agent 桥名必须避开的内核规范名，
// 从 agentcore.DefaultRegistry().Defs() 派生（包初始化时构建一次）——内核
// 未来加第 9 个工具自动跟进，不会留下「手抄清单=旧 8 个」的漂移缺口，也就
// 不会让子 agent 定义悄悄遮蔽新内核工具。测试
// TestAgentCoreSubagentBridgeDepthOne 里的独立硬编码清单是有意的锁死
// （独立清单恰能发现派生源漂移），勿「顺手」统一。
var agentCoreSubagentReservedNames = func() map[string]bool {
	names := map[string]bool{}
	for _, def := range agentcore.DefaultRegistry().Defs() {
		names[def.Name] = true
	}
	return names
}()

// agentCoreSubagentTools 采集 user 域子 agent 定义并包成桥——runAgentCore 的
// 注入口（spec：2026-10-27-agentcore-subagents §3）。
//
// client/env/approve/logf 全部复用主 run 构造好的同一份（调用方 hoist，
// 见 runAgentCore）：子 run 与主 run 同一凭据出网、同一道围栏、同一个审批
// 闭包——审批因此贯穿（子 run 里的 mcp__ 调用同样过默认门）。
// mcpTools 是主 run 已建连的 MCP 桥，交给桥工厂做子 run 继承（同一批
// session，零重复 dial）。readOnly 判定在调用方（mirror MCP 决策）；
// 定义集为空返回 nil（不注入）。
func (m *agentAIManager) agentCoreSubagentTools(run agentAIRun,
	client *agentcore.Client, env *agentcore.ToolEnv,
	approve func(context.Context, agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error),
	logf func(string, ...interface{}),
	mcpTools []agentcore.Tool,
	mirror *agentCoreSubagentMirror,
	control *agentCoreSubagentControl,
	parentWriteJSON agentTerminalWriter,
	egressRow ...*config.LLMEndpoint) []agentcore.Tool {
	router := m.agentCoreSubagentTaskTool(run, client, env, approve, logf, mcpTools, mirror, control, parentWriteJSON, egressRow...)
	if router == nil {
		return nil
	}
	return []agentcore.Tool{router}
}

// agentCoreSubagentBuiltinDefs 内置默认定义（2026-11-09 vm459/vm22 事故根治）：
// 用户定义目录为空/缺名时兜底——此前无定义机器上桥=0、机制块不追加，模型既无
// 派发工具也无机制认知，「装了最新版还是没法派发」。Model 空=沿用主模型（内置
// 定义不绑定具体上游）；用户同名定义优先覆盖（合并语义见 agentCoreSubagentMergedDefs）。
var agentCoreSubagentBuiltinDefs = []agentCoreSubagentDef{
	{
		Name:        "researcher",
		Description: "调研任务——收集资料、对比方案、验证假设、输出结构化结论",
		Body: "你是调研员。针对交给你的任务收集资料并验证假设,输出结构化调研报告(事实/依据/结论)。" +
			"开工先探测可用 shell:Windows 机器通常没有 Bash 工具,Bash 连续报错时立即改用 PowerShell 工具或系统自带只读命令,不要反复重试 Bash。",
	},
}

// agentCoreSubagentMergedDefs 用户域定义 + 内置默认合并：同名用户定义优先
// （用户写了 researcher.md 就用用户的），内置只补缺。
func agentCoreSubagentMergedDefs() []agentCoreSubagentDef {
	defs := agentCoreSubagentDefsIn(agentHome())
	have := make(map[string]bool, len(defs))
	for _, d := range defs {
		have[d.Name] = true
	}
	for _, d := range agentCoreSubagentBuiltinDefs {
		if !have[d.Name] {
			defs = append(defs, d)
		}
	}
	return defs
}

// agentCoreSubagentTaskRouter 原生统一派发面（vm22 反馈 2026-11-09「多 agent
// 支持要原生的」）：claude Task 同款形态——一个 task 工具，subagent_type 选
// 角色、task 派任务、model 可选覆盖；替代此前「N 定义 N 零散工具」。每座桥
// 降为内部引擎（并行/镜像/journal/超时机器零改动），router 只做类型路由。
type agentCoreSubagentTaskRouter struct {
	description  string
	ceiling      time.Duration
	bridges      map[string]*agentCoreSubagentBridge
	types        []string // 稳定序类型名（机制块枚举 + 未知类型报错提示）
	descriptions map[string]string
	// parallelLimit 是模型可见契约上的同回合并行上限——与运行时真实并发同源
	// （构造期取 min(内核并行批闸, cap(闸 sem))，见 agentCoreSubagentParallelLimit）。
	// 0=未设（零值 router/测试路径），机制块读侧回落内核 MaxParallelToolCalls。
	// 审计 2026-11-10：文案硬编码「上限 4」而闸默认 2，模型照 4 派、超出者
	// 排队且排队期不可见——契约必须与运行时同源，两处文本（工具描述 + 机制块）
	// 都从这里取数。
	parallelLimit int
}

func (r *agentCoreSubagentTaskRouter) Name() string        { return "task" }
func (r *agentCoreSubagentTaskRouter) Description() string { return r.description }
func (r *agentCoreSubagentTaskRouter) hasType(t string) bool {
	_, ok := r.bridges[t]
	return ok
}

// TimeoutHint/Parallelizable 必须在 router 上实现：内核执行的是注册进
// registry 的这个工具——单工具窗口（6h，子 run 等审批不被 10min 连坐）与
// 同回合并行批判定都看它，而不是内部桥。
func (r *agentCoreSubagentTaskRouter) TimeoutHint() time.Duration { return r.ceiling }
func (r *agentCoreSubagentTaskRouter) Parallelizable() bool       { return true }

func (r *agentCoreSubagentTaskRouter) InputSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"subagent_type": map[string]interface{}{"type": "string", "description": "要派发的子 agent 类型名（见 system prompt <subagents> 类型清单）"},
			"task":          map[string]interface{}{"type": "string", "description": "交给子 agent 的任务描述（自包含——子 agent 看不到本对话）"},
			"model":         map[string]interface{}{"type": "string", "description": "可选：覆盖子 agent 模型（仅 glm-* 生效，其余回落主模型）"},
			"resume_task_id": map[string]interface{}{
				"type":        "string",
				"description": "可选：续跑一个上一回合被中断的子 agent（填 <interrupted-subagents> 里那条的 task_id）。系统会把它的逐回合进展作为前置简报注入，接着干而不是从头再来",
			},
			// SUB-11 一句话并行调度：tasks 数组形态 = 宿主编排（按并发上限派发
			// → 等齐 → 汇总），替代模型在同回合手写 N 次 task 调用。单 task 形态
			// 的既有语义完全不变（required 仍是 subagent_type+task，tasks 是
			// 额外可选键——两者互斥，同时给时 tasks 优先并报错提示）。
			"tasks": map[string]interface{}{
				"type":        "array",
				"description": "SUB-11：并行调度多个子任务。每项 {subagent_type, task, model?}；宿主按并发上限执行、等全部终态后汇总成一份报告返回。一支失败不中断其余，报告里标失败原因；需要人工决定是否重试",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"subagent_type": map[string]interface{}{"type": "string"},
						"task":          map[string]interface{}{"type": "string"},
						"model":         map[string]interface{}{"type": "string"},
					},
					"required": []interface{}{"subagent_type", "task"},
				},
			},
		},
		"required": []interface{}{"subagent_type", "task"},
	}
}

func (r *agentCoreSubagentTaskRouter) Execute(ctx context.Context, input map[string]interface{}, env *agentcore.ToolEnv) agentcore.ToolResult {
	// SUB-11：tasks[] 形态 = 宿主并行调度（一句话「调研 A、B、C 并汇总」）。
	// 与单 task 形态互斥：tasks 优先；同时给 subagent_type/task 时报错提示
	//（模型把两种形态混用通常是 schema 误解，静默取一边会让另一边凭空消失）。
	if rawTasks, ok := input["tasks"].([]interface{}); ok {
		if strings.TrimSpace(remoteString(input, "task")) != "" {
			return agentcore.ToolResult{Content: "tasks[] 与 subagent_type/task 互斥：多任务并行请只给 tasks[]", IsError: true}
		}
		return r.executeOrchestrated(ctx, rawTasks, env)
	}
	typ, _ := input["subagent_type"].(string)
	typ = strings.TrimSpace(typ)
	if typ == "" {
		return agentcore.ToolResult{Content: "subagent_type 必填。可用类型: " + strings.Join(r.types, ", "), IsError: true}
	}
	b, ok := r.bridges[typ]
	if !ok {
		return agentcore.ToolResult{Content: fmt.Sprintf("未知子 agent 类型 %q。可用类型: %s", typ, strings.Join(r.types, ", ")), IsError: true}
	}
	// input 原样透传：桥自己校验 task 必填、读可选 model 覆盖。
	return b.Execute(ctx, input, env)
}

// egressRow 变参是父 run 的单次解析出口行（spec 二期 §5.3a：子 run 失败按同一
// 行上报）。生产调用方（runAgentCore）必须传；缺省（不传）= 桥行 nil，失败
// 上报缝不接——既有测试/装配期调用无需感知该参数。
func (m *agentAIManager) agentCoreSubagentTaskTool(run agentAIRun,
	client *agentcore.Client, env *agentcore.ToolEnv,
	approve func(context.Context, agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error),
	logf func(string, ...interface{}),
	mcpTools []agentcore.Tool,
	mirror *agentCoreSubagentMirror,
	control *agentCoreSubagentControl,
	parentWriteJSON agentTerminalWriter,
	egressRow ...*config.LLMEndpoint) *agentCoreSubagentTaskRouter {

	var parentEgressRow *config.LLMEndpoint
	if len(egressRow) > 0 {
		parentEgressRow = egressRow[0]
	}
	defs := agentCoreSubagentMergedDefs()
	if len(defs) == 0 {
		return nil
	}
	onToolCall := func(tool, summary string, isErr bool, result string) {
		m.coreJournal.appendTool(run.sessionID, tool, summary, isErr, result)
	}
	// 审批串行由调用方保证：传入的 approve 必须已过 agentCoreApprovalGate
	// （runAgentCore 对 kernelApprove 统一 wrap）——主层（含对桥工具本身的
	// 审批）与子 run 内部工具审批共用同一道门，单卡语义+闭包内 run 字段
	// 无数据竞争（2026-11-06 评审 C4/C8：互斥必须在闭包源头，桥内自包会漏
	// 掉主层）。本函数不再自行包裹。
	// 技能清单块装配期求值一次（与主 run 同源同开关；空串=无副作用）。
	skillsBlock := m.agentCoreSkillsPromptBlock(run)
	var mcpFactory func() []agentcore.Tool
	if len(mcpTools) > 0 {
		mcpFactory = func() []agentcore.Tool { return mcpTools }
	}
	// peer 设备互访桥:与 MCP 桥同款工厂继承。此处自建(agentCorePeerTools 只
	// 依赖 m 与 run,调用方 runAgentCore 无需改签名)——readOnly 判定由调用方
	// 的注入闸保证(子 agent 桥只在 !run.readOnly 时注入,peer 桥随之天然只
	// 出现在非 readOnly run 的子 agent 里)。
	var peerFactory func() []agentcore.Tool
	if peerTools := m.agentCorePeerTools(run); len(peerTools) > 0 {
		peerFactory = func() []agentcore.Tool { return peerTools }
	}
	// 后台 shell 查询/终止桥:与 peer 桥同款工厂继承+同款 readOnly 口径
	// (判定由调用方注入闸保证,子 agent 桥只在 !run.readOnly 时注入)。
	var bgFactory func() []agentcore.Tool
	if bgTools := m.agentCoreBackgroundTools(run); len(bgTools) > 0 {
		bgFactory = func() []agentcore.Tool { return bgTools }
	}
	mainModel := agentCoreModel(run)
	seen := map[string]bool{}
	bridges := make(map[string]*agentCoreSubagentBridge, len(defs))
	types := make([]string, 0, len(defs))
	descriptions := make(map[string]string, len(defs))
	for _, def := range defs {
		// mcp__ 前缀剥除（名空间隔离，见 agentCoreSubagentBridgeName 注释）：
		// 剥到不含前缀为止（"mcp__mcp__x" 也压干净），剥空则由段白名单回落
		// "srv"——绝不产出可能撞 MCP 桥名的名字。
		raw := def.Name
		for strings.HasPrefix(raw, "mcp__") {
			raw = strings.TrimPrefix(raw, "mcp__")
		}
		name := agentCoreSubagentBridgeName(raw, agentCoreSubagentReservedNames, seen)
		desc := def.Description
		if strings.TrimSpace(desc) == "" {
			// 占位引用消解后的类型名（非 def.Name）：原名以 mcp__ 开头的定义
			// 经剥除后可调用名已变，占位若引原名会诱导模型调错工具。
			desc = "子 agent " + name + "（定义未写 description）"
		}
		// 桥描述不再带机制前缀：机制自述统一上收到 task 路由器描述 +
		// <subagents> 机制块（原生派发面 2026-11-09）。桥已不可直接注册，
		// 逐桥前缀只会污染机制块的类型枚举。
		bridges[name] = &agentCoreSubagentBridge{
			client:           client,
			mainModel:        mainModel,
			defModel:         def.Model,
			name:             name,
			description:      desc,
			body:             def.Body,
			projectPath:      run.projectPath,
			worktreeIsolated: def.Worktree,
			delegateKernel:   def.Kernel,
			toolsWhitelist:   def.ToolsWhitelist,
			env:              env,
			approve:          approve,
			logf:             logf,
			mcpTools:         mcpFactory,
			peerTools:        peerFactory,
			bgTools:          bgFactory,
			onToolCall:       onToolCall,
			contextWindow:    run.contextWindow,
			toolCeiling:      agentCoreSubagentToolCeiling(),
			skillsBlock:      skillsBlock,
			mirror:           mirror,
			control:          control,
			egressRow:        parentEgressRow,
			parentWriter:     parentWriteJSON,
			delegateRun:      run,
			approvalHandler:  m.handleCodexAppServerRequest,
		}
		types = append(types, name)
		descriptions[name] = desc
	}
	router := &agentCoreSubagentTaskRouter{
		// 机制前缀上收到统一派发面（原生自述）：模型可见面上必须宣告「这是
		// 子agent」（vm459/vm22 实测：只透传定义 description 时被问「你有
		// 子 agent 功能吗」照实答没有，也不会主动派发）。
		// 并行上限与运行时闸同源（agentCoreSubagentParallelLimit）——vm129
		// 审计 2026-11-10：写死「上限 4」而闸默认 2，多派的子 agent 排队且
		// 排队期不可见，模型照旧上限派发=常态性隐身排队。
		description: fmt.Sprintf("子agent（独立内部线程，完成后报告回主对话）：派发一个子 agent 执行任务并返回其完整报告。"+
			"同回合多次调用并行执行（上限 %d），超出并行的调用会排队等待空位——排队中的子 agent 在面板可见（queued 状态）且可随时停止，不必等放行。subagent_type 从 <subagents> 类型清单中选。",
			agentCoreSubagentParallelLimit(control)),
		ceiling:       agentCoreSubagentToolCeiling(),
		bridges:       bridges,
		types:         types,
		descriptions:  descriptions,
		parallelLimit: agentCoreSubagentParallelLimit(control),
	}
	logger.Info(fmt.Sprintf("agentcore-subagent: 注入 task 路由器（%d 个类型）", len(types)))
	return router
}

// agentCoreSubagentParallelLimit 返回模型可见契约上的同回合并行子 agent 上限
// ——与运行时真实并发同源：内核并行工具批的信号量恒为 MaxParallelToolCalls
// （loop.go executeParallelBatch），子 agent 并发闸在此基础上再收窄，故同回合
// 实际并发 = min(内核上限, cap(闸 sem))；无闸（nil control/测试路径/显式放开）
// 即内核上限。契约只许低估不许高估——高估正是 vm129「文案 4 / 运行时 2」
// 隐身排队的成因（审计 2026-11-10）。
func agentCoreSubagentParallelLimit(control *agentCoreSubagentControl) int {
	limit := agentcore.MaxParallelToolCalls
	if control == nil {
		return limit
	}
	// SUB-12 设备级总闸:上限每次现读(配置运行期可改),同回合实际并发 ≤ 该值。
	if control.gate != nil {
		if control.limit != nil {
			if l := control.limit(); l > 0 && l < limit {
				limit = l
			}
		}
		return limit
	}
	if control != nil && control.sem != nil && cap(control.sem) < limit {
		limit = cap(control.sem)
	}
	return limit
}

// agentCoreRetryKindLabel 把内核 RetryNotice 压成面板状态行里的一小段——
// ErrorKind 已对齐真 claude-code api_retry 的类别词（rate_limit_error 等），
// 直接透传；带状态码时补括号（如 rate_limit_error(429)），连接类失败无码。
func agentCoreRetryKindLabel(n agentcore.RetryNotice) string {
	if n.ErrorStatus > 0 {
		return fmt.Sprintf("%s(%d)", n.ErrorKind, n.ErrorStatus)
	}
	return n.ErrorKind
}

// agentCoreSubagentMechanismSuffix 返回主 run system prompt 的子 agent 机制
// 说明块。router=nil/0 类型返回空串（零副作用拼接）。工具派发面已收成 task
// 路由器（原生形态），机制块负责：宣告并行能力与生命周期归属、点明子 agent
// 看不到主对话（task 必须自包含）、共享工作目录写冲突警告（模型感知盲区，
// 审计 2026-11-09），并逐类型枚举可用角色。
func agentCoreSubagentMechanismSuffix(router *agentCoreSubagentTaskRouter) string {
	if router == nil || len(router.types) == 0 {
		return ""
	}
	// 零值 router（测试路径直构）没有 parallelLimit——回落内核上限，文案恒真。
	limit := router.parallelLimit
	if limit <= 0 {
		limit = agentcore.MaxParallelToolCalls
	}
	var b strings.Builder
	b.WriteString("\n\n<subagents>\n")
	b.WriteString("You can delegate work to subagents (子agent) via the task tool. Each call spawns an ")
	b.WriteString("independent internal Aliang Agent run: a separate conversation thread with its own context ")
	b.WriteString("and tool loop. A subagent does NOT see this conversation — give each task a self-contained ")
	b.WriteString("description with enough context to work alone. Subagents dispatched in the same turn run ")
	b.WriteString(fmt.Sprintf("concurrently (up to %d); excess calls queue until a slot frees. Each subagent's final report is returned as the tool result, and its ", limit))
	b.WriteString("lifecycle is bound to the current turn.\n")
	b.WriteString("Available subagent types (subagent_type):\n")
	for _, t := range router.types {
		fmt.Fprintf(&b, "- %s: %s\n", t, router.descriptions[t])
	}
	b.WriteString("Use subagents for parallel research, codebase exploration, or independent subtasks. ")
	b.WriteString("Parallel subagents share the same working directory — parallelize read-only work; ")
	b.WriteString("keep file-writing tasks sequential or scoped to distinct files.\n")
	b.WriteString("</subagents>")
	return b.String()
}

// agentCoreSubagentInterruptedSuffix 中断注入（L1，feat/subagent-interrupted-injection）：
// 上一回合未终态子 agent 清单进 system prompt——主 LLM 感知中断并可智能重派
// （session-context 通道复用，装配期一次求值）。超 5 条截最老 5 条防膨胀；
// 空清单返回空串零副作用。
func agentCoreSubagentInterruptedSuffix(entries []agentCoreSubagentInterrupted) string {
	if len(entries) == 0 {
		return ""
	}
	if len(entries) > 5 {
		entries = entries[:5]
	}
	var b strings.Builder
	b.WriteString("\n\n<interrupted-subagents>\n")
	b.WriteString("Subagents dispatched by a previous turn of this conversation never returned ")
	b.WriteString("(the run was stopped or the process died). Their partial work was lost — do not ")
	b.WriteString("assume any results from them:\n")
	for _, e := range entries {
		// task_id 必须显示（L3）：主 LLM 只有拿到它才能用 task(resume_task_id=...)
		// 续跑——没有 id 的中断清单只能诱发改写式重派。
		line := fmt.Sprintf("- %s [task_id=%s] (started %s, %d tool calls", e.Name, e.TaskID, e.StartedAt, e.ToolCalls)
		if e.LastTool != "" {
			line += ", last: " + e.LastTool
		}
		line += ")"
		if strings.TrimSpace(e.Task) != "" {
			line += ": task=" + e.Task
		}
		b.WriteString(line + "\n")
		// 最后一轮发言（L2 sidechain）：重派时能接上下文，而不是只知道跑了
		// 几个工具。截短——它只是开头的线索，不是要给主 LLM 读整段。
		if t := strings.TrimSpace(e.LastText); t != "" {
			if len(t) > 300 {
				t = t[:300]
				for len(t) > 0 && !utf8.ValidString(t) {
					t = t[:len(t)-1]
				}
				t += "…"
			}
			b.WriteString("  last output: " + t + "\n")
		}
	}
	b.WriteString("If the work is still needed, continue it with task(resume_task_id=<task_id>, task=<remaining work>) — ")
	b.WriteString("the subagent will receive the previous run's progress as context and pick up where it stopped. ")
	b.WriteString("Or re-dispatch fresh with a self-contained task description if a restart is better. ")
	b.WriteString("Mention the interruption to the user if relevant.\n")
	b.WriteString("</interrupted-subagents>")
	return b.String()
}
