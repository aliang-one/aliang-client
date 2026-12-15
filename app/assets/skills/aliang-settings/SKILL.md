---
name: aliang-settings
description: 本 agent 的设置地图(Aliang Agent,用户也称 aliangcode)：各设置卡对应的配置键与生效时机、审批模式、记忆、LLM 端点,以及怎么写一个技能。用户问「怎么关掉记忆」「审批模式是什么意思」时先读本文。
---
<!-- managed-by: aliang-agent-docs -->

# aliang-settings:本 agent 的设置地图

> 本文档由 Aliang Agent 随版本安装,手工修改会在下次启动被覆盖。
> 代码锚点:`processor/config/types.go`(`CustomerConfig`、`AgentCoreTuningConfig` 及各 `Effective*` 取值函数)、`app/http/services/customer_config_service.go`(保存链)、`app/http/services/agent_approval_policy.go`(审批模式)、`app/http/services/agent_ai_agentcore_memory.go`(项目记忆)、`app/http/services/agent_openviking_capture.go`(OpenViking 沉淀与记忆总闸)、`app/http/services/agent_openviking.go` 与 `app/http/services/agent_memory_apply.go`(两张卡的 apply 链)、`app/website/src/components/settings/agent/AgentPage.vue`(设置页结构)。

## 1. 设置在哪里

仪表盘「设置 → Agent」有五个子 tab:记录、用户态 agent、aliangcode、设备互访、远程协助。与「本 agent 自身怎么配」相关的卡与配置键如下(配置文件里的顶层段是 `customer.*`,经 `POST http://127.0.0.1:56431/api/config/customer` 保存):

| 卡片 | 子 tab | 配置键 | 作用范围 |
|---|---|---|---|
| 内核调优 | aliangcode | `customer.agentcore.max_identical_tool_turns` | 仅 AliangCode 内核 |
| MCP 全局开关 | aliangcode | `customer.agentcore.mcp_enabled` | 仅 AliangCode 内核 |
| 技能全局开关 | aliangcode | `customer.agentcore.skills_enabled` | 技能清单注入、产品技能安装、codex 托管块 |
| 记忆 | aliangcode | `customer.agentcore.memory_enabled` | 项目记忆的提取与注入 |
| OpenViking | aliangcode | `customer.openviking`(`enabled`、`mode`、`endpoint`、`api_key`) | 跨设备记忆面 |
| 自定义环境变量 | aliangcode | `customer.custom_env_vars` | 子进程环境 |
| 「MCP 与技能」报告 | 用户态 agent | 只读,不落配置 | — |
| MCP 服务器 | 用户态 agent | `~/.aliang/mcp.json`(不是 `customer.*`) | 见 `aliang-mcp` |
| 内核出网端点 | 系统设置的「LLM 端点管理」 | endpoint 注册表(不是 `customer.*`) | 见第 7 节 |

只能改配置文件、没有设置卡的键:`customer.agentcore.subagent_max_parallel`(全设备共享的子 agent 并发总闸,0 = 默认 2,取值 1–8)、`customer.agentcore.ai_mcp`(agent-as-MCP 的 `ai_run_*` 工具面,默认开)。

## 2. 生效时机(如实告诉用户)

- 设置页保存后,配置写盘并即时更新 **core 进程**(56431)的内存。
- 实际跑对话的是 **user-agent 进程**(56433),它只在启动时读配置,没有运行期重载。所以 MCP 总闸、技能总闸、无进展守卫阈值、子 agent 并发这类开关,要等 user-agent 进程下次启动才对对话生效(进程重启、重新登录或重启机器)。
- 例外(保存即生效):「设备互访」的 peer MCP 卡——apply 请求携带配置段并在 user-agent 进程内同步。
- 例外(保存即生效):OpenViking 卡与「记忆」卡——apply 携带配置段,保存即生效。OpenViking 卡保存后调 `POST http://127.0.0.1:56433/api/agent/openviking/apply`(携带 `openviking` 配置段,同步进 user-agent 进程内存后立即接线;「接管自带配置」按钮额外带 `take_over`);「记忆」卡保存后调 `POST http://127.0.0.1:56433/api/agent/memory/apply`(携带 `memory_enabled`;选「跟随默认」时不调 apply,沿用已落盘的显式值),项目记忆的提取与注入、OpenViking 沉淀都跟着变,不必等重启。
- 内核调优卡的提示写「保存后下一个回合生效」,在 user-agent 与 core 分进程的部署上与上述事实不符,以本节为准。

## 3. 各键的语义

| 键 | 取值 | 说明 |
|---|---|---|
| `max_identical_tool_turns` | 0 或 1–50 | 连续 N 轮发起完全相同的工具调用即判定打转并终止;0 = 内核默认(5) |
| `mcp_enabled` | 三态指针 | `nil` 与 `true` 等价(默认开),显式 `false` 时内核一个 MCP server 都不连;不管 claude / codex |
| `skills_enabled` | 三态指针 | 默认开;关掉后 AliangCode 不注入技能清单,产品技能不再落盘,`~/.codex/AGENTS.md` 里的产品指南托管块被摘除;不管 claude 的原生技能发现 |
| `memory_enabled` | 三态指针 | 默认开;关闭时不提取、不注入项目记忆,但记忆 API 仍可读写(手动管理不受影响);关掉后同样不会沉淀到 OpenViking。显式值落盘后,选回「跟随默认」不会清除它 |
| `subagent_max_parallel` | 0 或 1–8 | 全设备共享的并发总闸(跨所有会话共用);超出上限的子 run 在宿主侧排队,不撞上游并发限额 |

## 4. 审批模式

会话级审批模式三挡,空串 = 跟随策略默认(出处 `agent_approval_policy.go` 的 `applyApprovalModeOverride`):

| 模式 | 效果 |
|---|---|
| 空(默认) | 跟随项目的审批策略判定(项目策略由服务端下发;没下发时用内置 balanced 策略)。默认口径:项目内的文件改写、只读工具与常规开发命令自动放行;危险/破坏性命令(含 `curl`、`wget`)、项目外路径、未命中显式规则的 `mcp__*` 调用与未匹配操作交用户审批 |
| `ask_all` | 每次都问 |
| `bypass_all` | 需要审批的操作一律本地放行;安全护栏(自动拒绝)不越过 |
| `read_only` | 文件改写与命令执行一律交用户拍板,只读工具维持策略判定 |

- 「空」不等于「改文件会先问」:默认口径下三个内核改项目内文件都不弹审批(codex 走自身的 workspace-write 沙箱,AliangCode 与 claude 由 agent 侧策略放行);要「改文件先问」请显式选 `ask_all` 或 `read_only`。
- 三个内核共用同一套 agent 侧策略判定。claude 另有一层 Claude Code 自带的 `permissions.ask`(非 full 信任档位默认含 Bash/Edit/Write/NotebookEdit/mcp__*),那是 fail-closed 的闸:它把这些调用压进 PermissionRequest 钩子,仍由 agent 按同一份策略放行或送审,不是另问用户一遍。
- 模式随会话保存:新建或续聊会话时通过 `approval_mode` 字段下发,并写进会话日志头行,agent 重启后自动恢复。
- 用户在审批卡上选「本会话内始终允许」会形成会话级记忆,同键后续请求不再问。
- Claude Code 内核另有「信任档位」(isolated / sanitized / full),由服务端下发,不在设置页。

## 5. 记忆

**项目记忆(AliangCode 内核)**

- 内容:项目级长期事实。写侧 = 成功回合收尾后异步提取;读侧 = 全量注入 system prompt。
- 存储:`~/.aliang/memory/<项目路径转成的文件名>.json`;每个项目最多 100 条,单条不超过 500 字符,注入预算 6000 字符(超限截最旧)。
- 手工管理:读取与增删走 `GET http://127.0.0.1:56433/api/agent/memory`(列表)、`POST http://127.0.0.1:56433/api/agent/memory`(新增)、`PUT http://127.0.0.1:56433/api/agent/memory/<id>`、`DELETE http://127.0.0.1:56433/api/agent/memory/<id>`、`DELETE http://127.0.0.1:56433/api/agent/memory`(清空)。
- 只有 AliangCode 内核有项目记忆;claude 与 codex 沿用各自的原生会话,不读这份文件。

**OpenViking(跨设备记忆)**

- 默认开启。开启且注册表里由平台接线了 openviking 条目时,AliangCode 内核的成功回合会沉淀到该条目指向的服务。
- 受「记忆」总开关控制:总开关关闭 = 不上传(接线保留,卡片显示「已暂停」)。
- 只有 AliangCode 内核的对话会被自动沉淀;claude 与 codex 内核不会。
- 两种接入模式:平台托管(默认,云端签发 key)与卡片自带(用户填入口与 api key)。托管模式下注册表里若有非本平台写的 openviking 条目(卡片显示「检测到自带配置,未接管」),平台不改写;点「接管自带配置」才按已保存的接入模式改写三处(MCP 注册表、`~/.claude.json`、codex 配置)。
- 接线状态在卡上一字排开,主要有:已接线 / 已接线(部分未完成)/ 未接线 / 检测到自带配置,未接管 / 已暂停,另有未探测、探测中 / 连接不稳、服务不可达、已关闭(清理未完成)、需升级 agent;未接线、未探测、部分未完成、已关闭(清理未完成)这几种未对齐状态下卡上有「重试」。状态可查:`GET http://127.0.0.1:56433/api/agent/openviking/status`。

## 6. 怎么写一个技能

- 位置:`~/.claude/skills/<目录名>/SKILL.md`。可以带同层的参考文件(如 `reference/*.md`),在正文里用相对路径引用。
- `SKILL.md` 的 frontmatter 必须置顶,首行就是 `---`;`name` 与目录名相同;`description` 写成单行的 `key: value`,说清「是什么 + 何时用」——AliangCode 把「名称 + 描述 + 路径」注入 system prompt 的技能清单,模型据此决定读哪个,描述含糊等于技能不可发现。
- 可选 `disable-model-invocation: true`:模型不能自主调用,只能由用户以斜杠命令触发。
- 技能总闸关闭时 AliangCode 不注入任何技能;会话里还可以按名字单独关技能(`disabled_skills`)。
- AliangCode 内核读取技能目录免审批;写技能文件仍走审批。
- 目录名 `aliang-*` 与 `mesh-runbook` 归产品所有:产品技能每次启动都会按内置内容对齐,手工修改会被覆盖。自写技能请用别的目录名。

## 7. LLM 端点

- AliangCode 内核的出网端点由「LLM 端点管理」接管:增删改查走 `GET http://127.0.0.1:56431/api/endpoints`、`POST http://127.0.0.1:56431/api/endpoints`、`PUT http://127.0.0.1:56431/api/endpoints/<id>`、`DELETE http://127.0.0.1:56431/api/endpoints/<id>`,切换用 `POST http://127.0.0.1:56431/api/endpoints/activate`,连不通时先测:`POST http://127.0.0.1:56431/api/endpoints/<id>/test`。
- 同一对话尽量黏住同一个端点;端点不可用或被限流时按策略回落。
- 旧配置键 `customer.agentcore_llm` 已退役:配置了也不会被使用,日志里会有一次性告警。

## 8. 查「到底生效了没有」

`GET http://127.0.0.1:56433/api/agent/integrations` 返回本机 MCP 与技能清单,并标注每一项对 AliangCode 内核是否真的生效(已注入 / 已关总闸 / 未采集)。回答「我配的为什么没用」时先查这里。
