---
name: aliang-troubleshooting
description: 本 agent 自身出问题时的排障入口(Aliang Agent,用户也称 aliangcode)：进程活性自检、状态接口、日志位置,以及症状到排查入口的对照。用户说 agent 不工作、装不上 MCP、连不上设备,或你准备说「我做不到」之前,先读本文。
---
<!-- managed-by: aliang-agent-docs -->

# aliang-troubleshooting:本 agent 的排障入口

> 本文档由 Aliang Agent 随版本安装,手工修改会在下次启动被覆盖。
> 代码锚点:`app/agentruntime/server.go`(user-agent 的路由表与启动顺序)、`app/http/routes/routes.go`(core 的路由表)、`internal/runtimepath/runtimepath.go`(数据与日志目录)、`app/agentruntime/manager.go` 的 `openAgentLogWriter`(user-agent 日志)、`common/logger/config.go` 的 `DefaultLogConfig`(core 日志文件)、`app/http/services/agent_integrations.go`(集成报告)、`app/http/services/agent_service.go` 的 `Status`(agent 状态)。

## 0. 铁律:说自己做不到之前先查这里

「做不到」「没有这个功能」之前,先按本文查一遍状态接口与对应指南。多数「做不到」其实是:总闸关着、门禁没开、指南没读到、或进程没起来。

## 1. 进程与端口

| 端口 | 归属 | 探活 |
|---|---|---|
| 56431 | core(仪表盘与管理面,SYSTEM / root 身份) | `GET http://127.0.0.1:56431/api/health` |
| 56433 | user-agent(跑 AI 会话、MCP 注册表、设备互访的本机口) | `GET http://127.0.0.1:56433/api/agent/status` |
| 56432 | 统一入口(HTTP 代理、SSH 入口与组网 LAN 载体共用,按协议分派) | 不用 HTTP 探活 |
| 56430 | 守卫口 | 探活别打,也不要当仪表盘 |
| 56440 | 组网 beacon 的 UDP 广播口 | — |

自检顺序(固定,勿跳步):

1. 两个端口各发一次短超时探活(如 2 秒)。两个都超时 = 机器上的服务整体没起;只有 56433 超时 = user-agent 进程没起或已退出,此时会话、MCP 注册、设备互访全部不可用,先解决进程问题,不做配置修复。
2. 56433 活着:读 `GET http://127.0.0.1:56433/api/agent/status` 的返回,看设备身份、连接状态与启用状态。
3. 需要判断服务安装形态时看 `GET http://127.0.0.1:56431/api/system/service/status`。

## 2. 状态接口(全部只读)

| 想知道什么 | 接口 |
|---|---|
| user-agent 是否在线、设备身份、启用与连接状态 | `GET http://127.0.0.1:56433/api/agent/status` |
| 本机 MCP 与技能清单,以及对 AliangCode 内核是否生效 | `GET http://127.0.0.1:56433/api/agent/integrations` |
| 正在运行的会话与终端 | `GET http://127.0.0.1:56433/api/agent/runtime-sessions` |
| OpenViking 接线状态与沉淀计数 | `GET http://127.0.0.1:56433/api/agent/openviking/status` |
| 整体运行概况 | `GET http://127.0.0.1:56431/api/status/summary` |
| 组网聚合诊断 | `GET http://127.0.0.1:56431/api/mesh/diag` |
| 本机内核能力矩阵(可发起/仅检测) | `GET http://127.0.0.1:56431/api/agent/capabilities` |

- `integrations` 读取失败、提示「设备 agent 可能未运行」时,回到第 1 节判进程存活,不要在死进程上做配置修复。
- 仪表盘所在的 core(56431)上的 `/api/agent/*` 多数走透传(`status` / `integrations` / `openviking/status` / `peer/gates` / `assist/gates` 等),真值在 user-agent(56433)。user-agent 没起时,经 56431 会看到三种形态,都是进程问题,不是配置问题:`status` 回 `status=offline`、`runtime.online=false` 的离线占位;走透传的其余接口回错误信封,消息「User agent process is not running」、业务码 201(HTTP 状态码按现有映射不是 503,判据认消息不认状态码);`runtime-sessions` / `sessions` 回 200 的空清单(`ai_conversations`、`terminals`、`sessions` 为空数组),不要当成「没有运行中的会话」。`capabilities` 由 core 本地回答、不依赖 user-agent,user-agent 没起也照常返回。

## 3. 日志

| 日志 | 位置 | 说明 |
|---|---|---|
| user-agent 进程日志 | `~/.aliang/agent/agent.log`(轮转;兜底 `agent-fallback.log`) | AI 会话、MCP 建连、技能安装、设备互访都在这里 |
| core 日志 | 仪表盘「日志」页(内存缓冲);文件在 cache 目录的 `logs/` 下,名为 `aliang_core.log`(用户态即 `~/.aliang/logs/`) | 缓冲入口:`GET http://127.0.0.1:56431/api/logs?limit=500`;调级别:`POST http://127.0.0.1:56431/api/logs/level` |
| 会话日志 | `~/.aliang/ai-sessions/<session_id>.jsonl` | 见 `aliang-sessions` |

- 服务形态(SYSTEM / root 守护进程)下 core 的 cache 目录落到 `internal/runtimepath` 的 `CoreDataDir`(环境变量 `ALIANG_DATA_DIR` 可覆盖),`aliang_core.log` 随之不在 `~/.aliang`;进程的标准输出/错误另由 `CoreLogDir`(`ALIANG_LOG_DIR` 可覆盖)承接。
- user-agent 进程按登录用户的家目录工作(spawn 时剔除上述环境变量),`agent.log` 与 `ai-sessions/` 不受服务形态影响。
- 排查时按关键字过滤(如 `[AGENT-BOOT]`、`product-skills`、`agentcore-mcp`),不要整包倾倒日志;日志里可能含路径与标识,引用时只取相关行。

## 4. 症状 → 排查入口

| 症状 | 先查 | 再读 |
|---|---|---|
| 「设备 agent 可能未运行」 | 第 1 节探活;56433 是否在听 | — |
| 想装 MCP、装了没生效、工具没出现 | `integrations` 里该 server 的 `kernel_state`(已注入内核 / 已关总闸 / 未采集) | `aliang-mcp` |
| 技能没出现、产品指南读不到 | `integrations` 技能段各项的 `kernel_supported`(技能总闸关闭时为 false,面板显示「内核暂不支持」);`~/.claude/skills/aliang-*` 是否存在 | `aliang-settings` 第 3、6 节 |
| 设置保存后不生效 | 先分清是哪张卡:设备互访、OpenViking、「记忆」三张卡保存即生效;MCP 总闸、技能总闸、内核调优等要等 user-agent 重启 | `aliang-settings` 第 2 节 |
| 记忆不工作 | `memory_enabled` 现值;OpenViking 看 `openviking/status` 的状态与计数 | `aliang-settings` 第 5 节 |
| 模型不回复、限流、端点报错 | 对端点发一次测试:`POST http://127.0.0.1:56431/api/endpoints/<id>/test` | `aliang-settings` 第 7 节 |
| 会话不在清单里、续接失败、线程忙 | `runtime-sessions` 与会话详情 | `aliang-sessions` |
| 跨设备执行被拒、传输失败 | 对端门禁与授权;`GET http://127.0.0.1:56433/api/agent/peer/gates` | `aliang-connectivity` 第 2、3 节 |
| 组网不通、LAN 发现不到、打洞失败 | `GET http://127.0.0.1:56431/api/mesh/status` 三真值 | `mesh-runbook` 第 ① 节 |
| 远程协助发起不了 | 协助总开关:`GET http://127.0.0.1:56433/api/agent/assist/gates` | `aliang-connectivity` 第 6 节 |
| SSH 连不上本机 | 56432 是否在听;`customer.ssh_ingress` 是否启用、是否有 key | `aliang-connectivity` 第 5 节 |

## 5. 回答用户的纪律

- 先给结论与证据(哪个接口返回了什么),再给动作;动作分清「用户在界面上点」与「你可以代做」。
- 配置面的写操作(改开关、改门禁、改组网配置)由用户决定;你负责取证与说明。
- 查完仍无法解决时,如实说明查了什么、卡在哪一步,并给出日志里相关的行,不编造原因。
