# SUB-09 跨内核委派——设计取舍（2026-12-16）

需求：让 Claude 把一段活交给 Codex（或反过来），上下文按预算带过去。
验收：父会话显示子任务的内核和结果；移交内容不超预算；父会话可处理该子任务的审批；受限任务的能力与权限不会因委派而扩大。

## 0. 一句话方向

agentcore 子 agent 新增内置桥 `codex-delegate`（frontmatter `kernel: codex`）：Execute 里 spawn 一个 **一次性** `codex app-server --stdio` 子进程，跑单 turn，结果作为 tool result 回主对话。不新建会话、不进 PhoneServer 会话账——它是「子 run 的子进程」，生命周期严格挂在父回合内。

## 1. 读码确立的四个事实（决定方向）

1. **三内核同进程**：agentcore 在进程内跑 loop，claude/codex 是 agent 进程 spawn 的 CLI 子进程。「跨内核」不需要跨任何边界——agentcore 桥直接 `lookPathCLI("codex")` spawn 即可（`runCodexAppServer` 的 spawn 段可提为复用函数）。
2. **审批桥回主对话可行**：codex 的审批请求处理链 `handleCodexAppServerRequest → codexAppServerApprovalResult → requestApproval(ctx, run, writeJSON, req)` 全部吃 `agentAIRun + agentTerminalWriter`。委派 run 传父回合的 `writeJSON` + 父 sessionID → 审批卡落在父会话，用户在父会话处理（验收原文「父会话可处理该子任务的审批」）。策略门（`approvalService` / MCP 默认门 / `applyApprovalModeOverride`）全在 `codexAppServerApprovalResult` 内部，按父 run 的 approvalMode 生效——「权限不因委派扩大」由同一道门保证。
3. **codex 不带 resume 也能跑**：`thread/start`（不带 threadId）即全新线程，`turn/start` 带 prompt。委派是一次性任务，不 resume、不 fork。
4. **镜像/面板机器可白用**：`agentCoreSubagentMirror`（queued→started→progress→completed）吃 `(taskID, bridgeName, description, task)`，与内核无关——codex 委派在面板上的可见性与 agentcore 子 agent 完全一致（SUB-01/02/13/17/18 的面板逻辑零改动）。

## 2. 方向 A（本设计）vs 方向 B

- **A. agentcore 内置 codex-delegate 桥（本设计）**：委派是子 run 的一个工具调用；生命周期 = 父回合；审批/策略/围栏/审批挡位全部经父 run 既有链。范围小、与 SUB-04 的「权限沿用父 agent」天然一致。Claude↔Codex 的另一方向（claudecode 会话派给 codex）是 **CLI 侧能力**，claude CLI 无法在 Task 工具里指内核——该方向列为明确不支持（能力矩阵一句话），不是本批范围。
- **B. PhoneServer 层跨内核会话编排**：把委派做成云端「子会话」。被否——引入新会话边界/审批归属/生命周期收口三套问题，验收要求的是「父会话显示子任务」，方向 B 反而把结果送到别的会话去。

## 3. 关键取舍（已定，不再摇摆）

| 取舍点 | 决定 | 理由 |
|---|---|---|
| 子会话 vs 子进程 | 子进程（一次性 app-server） | 不新建会话边界；验收要「父会话显示」；生命周期挂父回合，RUN-01 的中断收口天然覆盖 |
| 上下文预算 | task 文本截断沿用 `agentCoreSubagentTaskCap`（200 rune brief + 完整 task 截断），**不搬运父对话历史** | 验收「移交内容不超预算」；跨内核没有共享 transcript 的通道，搬运历史=重建上下文=不可控成本。委派给的是「一段活」不是「这段对话」 |
| 审批 | 委派 run 用父回合 writeJSON 发审批卡；codex 策略门按父 run approvalMode | 同一道门（事实 2） |
| 能力不扩大 | codex 子进程 cwd = 父 run projectPath；env = agentChildProcessEnv()；不给 fork/resume 能力；policy 门同源 | 验收「能力与权限不会因委派而扩大」 |
| 内核方向 | 本批仅 agentcore→codex；agentcore→claudecode 同型桥后续加；claudecode→codex 明确不支持（CLI 侧） | 本机实现先行；claude 的 Task 工具无法指内核 |
| 面板 | 复用 agentCoreSubagentMirror，bridgeName="codex-delegate" | 事实 4，零面板改动 |
| 停止 | 子 run ctx 派生父 ctx；control.register 走 L3 单停 | 与 agentcore 子 agent 同语义 |

## 4. 实现清单

1. `agent_ai_subagent_delegate.go`：`codexDelegateRun(ctx, run agentAIRun, task string, writeJSON, progress func(string)) (string, error)`——spawn app-server、thread/start、turn/start、扫事件流收 final text、审批经 handleCodexAppServerRequest 同源链。
2. `agentCoreSubagentBuiltinDefs` 加 `codex-delegate` 定义（frontmatter 语义上 kernel: codex；实现走 def 新字段 `Kernel string`）。
3. 桥 Execute 分叉：`def.Kernel == "codex"` → mirror.start → codexDelegateRun → finish；其余走既有 agentcore 子 run。
4. 能力矩阵：`codex-delegate` 在 claudecode/codex 会话里显式不可用（原因文案）。
5. 测试：fake app-server 脚本（stdin 收 JSONL、stdout 回事件流）验证 spawn/thread/turn/final 收割/审批桥回/取消传播/进度帧。

## 5. 明确不做（本批）

- claudecode→codex 方向（CLI Task 工具无内核参数——能力矩阵显式声明不支持）。
- 跨设备委派（SUB-10，P3，延后）。
- 委派结果的自动合并回主工作区（结果以报告文本回主对话；写文件由 codex 子进程在共享目录完成——SUB-08 的 worktree 隔离不跨内核，如实记录）。
