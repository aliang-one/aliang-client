---
name: aliang-sessions
description: 本 agent 的会话机制(Aliang Agent,用户也称 aliangcode)：会话怎么创建、fork、续接与后台运行,子 agent,会话日志位置,以及手机、网页、终端三种入口的差异。用户问会话怎么用、怎么接着之前的会话时先读本文。
---
<!-- managed-by: aliang-agent-docs -->

# aliang-sessions:本 agent 的会话机制

> 本文档由 Aliang Agent 随版本安装,手工修改会在下次启动被覆盖。
> 代码锚点:`app/http/services/agent_ai_session_flow.go`(`create` / `message` / `runStart`)、`app/http/services/agent_ai_agentcore_journal.go`(会话日志)、`app/http/models/agent_protocol.go`(协议帧名)、`app/http/handlers/agent_handler.go` 的 `HandleAIStream`(本机聊天 WebSocket)、`app/http/services/agent_ai_agentcore_subagent.go`(子 agent)。

## 1. 会话跑在哪里

所有对话 run 都在 user-agent 进程(本机口 56433)里执行,不依赖页面是否保持打开。run 跑在进程内,页面断开后 run 继续;页面重新连上后订阅该会话,拿一份快照(已有转录 + 待审批项 + 状态)接着看。

## 2. 三种入口的差异

| 入口 | 通道 | 说明 |
|---|---|---|
| 仪表盘聊天页 | 本机 WebSocket `GET http://127.0.0.1:56433/api/agent/ai/stream` | 页面直连 user-agent 进程;core 角色一律透传到 56433 |
| 手机 | 手机经服务端下发的远程 WS 协议(`ai.session.create`、`ai.message`、`ai.run.start` 等) | 审批卡推到手机;会话清单与状态跨端同步 |
| 终端 | 外部 CLI(Claude Code / Codex)经 `aliang mcp` stdio 接入,用 `ai_run_start` / `ai_run_status` / `ai_run_approve` 工具驱动 | 后端是 `POST http://127.0.0.1:56433/api/agent/ai/mcp/start`、`POST http://127.0.0.1:56433/api/agent/ai/mcp/status`、`POST http://127.0.0.1:56433/api/agent/ai/mcp/approve`;只能驱动和批准它自己创建的会话。两道前置:设备须开启「AI 控制」(服务端下发的 `ai_control_enabled`,关着时调用被 403 拒绝),且 `customer.agentcore.ai_mcp` 未被关掉(见 `aliang-settings` 第 1 节;关掉时 `aliang mcp` 根本不列出 `ai_run_*` 工具) |

可发起对话的内核(provider)三选一:`agentcore`(AliangCode,进程内内核)、`claude`(Claude Code CLI)、`codex`(Codex app-server);OpenCode / Gemini / Pi 仅检测上报,不可发起对话。各内核能力边界(如 agentcore 无 goal、codex 无 subagents/background_shell/recall、claude 无 recall)以能力矩阵为准。模型、推理强度、审批模式、会话级 MCP 与技能开关都是会话级设置。

## 3. 创建会话

`ai.session.create` 的主要字段:`session_id`、`project_path`、`provider`、`model`、`effort`、`approval_mode`、`context_window`、`max_tokens`、`disabled_mcp_servers`、`disabled_skills`、`initial_context`、`surface`、`claude_remote_policy`。协议 v3 的 `ai.run.start` 是「创建 + 发消息」的原子命令。

- `project_path` 必须能解析成有效目录(`~` 会被展开)。`ai.session.create` 解析失败直接回错误;`ai.run.start` 解析失败保留会话原有目录——两者都不会把坏目录写进会话。
- 每条消息前客户端会重发一次 `create`;`model` / `effort` 等字段空值表示沿用既有设置,不会抹掉已保存的值。
- 你在一个会话内部,通常不需要替用户新建会话:新开、fork、切换会话由用户在聊天页或手机上操作。需要了解会话现状时用第 7 节的只读接口。

## 4. fork、续接(resume)与撤回

- **fork**:新建一个会话,把源会话的上下文作为 `initial_context` 带过去,新会话有独立的 `session_id`;goal 任务的 fork 探索会话带 `is_goal_fork`,以只读方式运行。codex 内核另有「复制会话继续」(原生 `thread/fork`)。
- **续接**:带 `resume_session_id` 续接内核原生会话(claude 的 `--resume`、codex 的 `thread/resume`)。AliangCode 内核没有原生转录,agent 重启后从会话日志把历史装回内存。
- **续接目标失效**(原生会话被删):agent 会如实上报 `resume_missing` 一类的非致命提示,不假装成功。
- **撤回重发**:`truncate_before_message_id` 把会话日志截断到某条消息之前并重建历史(仅 AliangCode;有 run 在跑时拒绝)。

## 5. 斜杠命令(本地处理,不起模型回合)

`/clear`、`/model`、`/help`、`/cost`、`/compact`。其它以 `/` 开头的内容按普通用户消息处理(用户自定义命令走技能/命令机制)。`/compact` 在 AliangCode 与 codex 上由本地执行,在 claude 上交给 CLI 自己的 `/compact`。

## 6. 子 agent

- 主 run 可以用 `task` 工具(claude 内核里叫 Task)派发子 agent 并行探索;并发上限由 `customer.agentcore.subagent_max_parallel` 控制(默认 2,全设备跨会话共享总闸)。
- 子 agent 的 run 写进同一个会话日志(`kind=subagent` 与逐回合 `kind=subagent_turn` 行),在会话详情里可以看到轨迹、工具调用与终态。
- 子 agent 里同样带身份说明、技能清单与审批门(子 agent 审批卡携带任务身份)。

## 7. 查询会话(只读)

| 用途 | 接口 |
|---|---|
| 本机全部会话清单 | `GET http://127.0.0.1:56433/api/agent/sessions` |
| 正在 user-agent 进程里执行的会话与终端快照 | `GET http://127.0.0.1:56433/api/agent/runtime-sessions` |
| 单个会话详情(转录、诊断、子 agent) | `GET http://127.0.0.1:56433/api/agent/session?id=<id>` |
| 终端会话的近期输出 | `GET http://127.0.0.1:56433/api/agent/terminal/<sessionId>/scrollback` |
| 本机内核能力矩阵(只读,由 core 直接应答) | `GET http://127.0.0.1:56431/api/agent/capabilities` |

不带端口前缀的写法(如 `GET /api/agent/sessions`)经仪表盘所在的 core(56431)访问时会被透传到同一批接口。

## 8. 会话日志

- AliangCode 会话的持久化记录:`~/.aliang/ai-sessions/<session_id>.jsonl`,每行一条 JSON;首行是会话头(项目路径、模型、推理强度、创建时间、来源、会话级开关、审批模式)。
- claude 与 codex 的转录由各自 CLI 自己保存,日志里只记审计与工具行。
- 日志是尽力而为:任何写失败只告警,不影响对话。agent 家目录解析不到时日志整体停用。
- 异常崩溃或重启收敛:user-agent 启动时会清理上次遗留的孤儿托管进程树;上次进程遗留在途的 run 会以 `status=interrupted`(`reason=agent_restart`)上报,并写成 `interrupted-*` 系统说明行进会话日志(续跑后重开仍可见);连续中断 ≥2 次时,原因文案会带上次数。

## 9. 如实告知用户的边界

- 跨端切换会话:同一会话可以在手机与网页之间来回续聊,内核设置随会话走。
- 一个会话同一时刻只跑一个 run。codex 原生会话仍在别的 Codex 客户端里打开时,续聊会收到「线程忙」,agent 会询问用户:先去关闭原会话再重发,或复制会话继续。
- 会话有上限与淘汰(按活跃度),不是无限保留;需要长期留存的内容应写进项目文件或记忆。
