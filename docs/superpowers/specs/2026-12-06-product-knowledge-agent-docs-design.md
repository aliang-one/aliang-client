# 产品知识库:agent 自知识(批次 2,设计,2026-12-06)

状态:设计经 brainstorming 获站长批准(两处拍板:范围仅产品自知识;来源为仓内、随版本发布)。本版为 spec 三轮完整评审加四轮定向核查(只看每轮修订处;后两轮全部通过,仅并入非阻断建议)之后的修订版,处置见文末附录。
与批次 1(`2026-12-06-openviking-batch1-wiring-visibility-design.md`)相互独立,可并行实施;两批(以及并行会话在途的 MASA 协调批)都会改 `app/agentruntime/server.go` 的 boot 段,合并顺序见 §9。`aliang-settings` 里关于记忆开关的描述以批次 1 落地后的行为为准(实施计划里作为任务级前置检查)。

## 1. 背景与问题

**事故本体**(2026-12-03,设备 LQ,Windows,仪表盘,agentcore 内核):用户说「能不能给我的电脑的 sketchup 上,装上 mcp,给 claude,或者给我们的 aliangcode」。模型的思考是「aliangcode…可能指我现在运行的这个 Aliang Agent?」,随后去找一个叫 aliangcode 的可执行程序、翻 `claude_desktop_config.json`、猜 `~/.aliangcode` 等路径。16 轮、87 分钟,未装成。整段对话里 `mcp.json`、`api/agent`、本机端口的出现次数都是 0。

**根因**:三个内核都没有任何「宿主平台是谁、怎么配置」的知识。

- agentcore 的 system prompt(`app/http/services/agent_ai_agentcore.go` 的 `agentCoreSystemPromptWithContext`)只有一句身份描述,其后是 `<env>`、项目记忆块、会话上下文、option 围栏提示。
- claude CLI 内核的 `--append-system-prompt` 只带 option 围栏提示(拼接点只有 `app/http/services/agent_ai_tool.go` 一处;`agent_goal.go` 只在其现值后追加 goal 文本)。
- codex 内核零注入:`thread/start` 只发 cwd 与审批参数。
- `docs/` 下二百余个文件里,能到达内核的只有 `mesh-runbook` 一个技能。面向用户的教程(`docs/tutorials`)只讲代理产品,经 `GET /api/docs/tutorials` 给仪表盘弹窗用,且只在 core 侧注册。

**「其实能做但不知道」**:注册入口是 `PUT http://127.0.0.1:56433/api/agent/mcp/servers/{name}`(回环即信任边界,无 token),模型当时手上的 PowerShell 完全够用,只是不知道端点。

**为什么不能只靠 OpenViking 检索**:这是确定性知识,必须离线可用、与二进制版本对齐、不依赖召回质量。

## 2. 目标与非目标

**目标:**

- G1 三个内核(claude CLI、agentcore、codex)被问到「这个 agent 自身怎么用或怎么配置」(装 MCP、设置、审批、记忆、会话、组网、传输、排障)时,模型知道 Aliang Agent / aliangcode 就是自己,并先读对应指南再作答。
- G2 指南单一来源在仓内,与代码同评审、同发版;装机即得,离线可用。
- G3「在本 agent 上装一个 MCP」端到端可完成:模型知道注册入口、请求体、鉴权、生效时机、审批提示、各内核差异,并能办成。
- G4 指南漂移可被机器发现:frontmatter 与体积、产品标记、指南里引用的路由、codex 索引完整性。

**非目标:**

- 面向人的文档改版(教程弹窗沿用);用户自定义文档;运维知识库。
- 一等的 `mcp_add` 工具与注册表文件写守卫。
- 把指南同步进 OpenViking(批次 3 评估)。
- **OpenCode 内核**。代码里存在第四个可选 provider(`app/http/services/agent_ai_tool.go` 的 `newOpenCodeAITool`,`agent_execution_guard.go` 归一 `opencode`),但 `validateApprovalCapableProvider` 无条件拒绝它,它只经 `resolveGoalAgentAITool` 在 goal 路径上绕过校验才可达,本批不给它投递指南。G1 不包含它。

## 3. 术语

- **技能**:`~/.claude/skills/<name>/SKILL.md`,frontmatter(置顶)含单行的 `name` 与 `description`。agentcore 每 run 扫描并把「名称 + 描述 + 路径」注入 system prompt 的 `<available_skills>` 块,指示模型用 Read 打开;claude CLI 原生发现;agentcore 读技能目录免审批。
- **产品技能**:随二进制嵌入、由安装器落到用户技能域的技能,目录名以 `aliang-` 开头,另有既有的 `mesh-runbook`。
- **产品标记**:一行注释 `<!-- managed-by: aliang-agent-docs -->`。安装器用它判断「已有文件是不是产品文件」,守护测试用它发现漏写。
- **身份块**:常驻 system prompt 的一小段文字(§5.2),说明「你是谁」与「文档优先」规则。
- **codex 托管块**:写进 `~/.codex/AGENTS.md` 的一段独立文本(§5.4),内容是条件句加索引,不是 §5.2 身份块的副本。
- **宿主会话**:由 Aliang Agent 拉起的内核会话。codex 的宿主会话首回合输入带前缀「You are continuing an Aliang remote agent AI chat session」(`buildAgentAIPrompt`,`app/http/services/agent_ai_history.go`;codex 以 `run.prompt` 作为回合输入,`agent_ai_codex_proto.go`)。
- **渐进披露**:常驻只放身份与索引,全文按需读取。

## 4. 设计决策

| 决策点 | 拍板 | 备选与否决理由 |
|---|---|---|
| 投递方式 | 常驻身份块 + 技能文件渐进披露;codex 走 `AGENTS.md` 托管块 | 全文常驻 system prompt:五个主题每回合 8–15K token。本地 HTTP 文档端点:agentcore 里 `curl` 属 dangerous-bash,每次读都弹审批;codex 受沙箱网络限制 |
| 身份块形态 | 只有一种,不含开关分支;指南不可用时靠块内一句「明说,不要猜」兜底 | 按技能总闸产两种形态:总闸在 runtime 里重启才生效,且管不到 claude 的原生发现,两态反而对不齐 |
| 身份块与 option 提示的拼接 | 单个空格,整值不含换行 | 空行分隔:让新增内容走一条在 Windows `.cmd` shim 上没有测试兜底的多行 argv 路径(goal 路径今天虽把多行文本追加进同一个值,但那是既有行为,不在本批护栏内) |
| codex 托管块的范围 | 写成**条件句**,只在宿主会话里适用 | 无条件写「你是 Aliang Agent」会污染用户在自己仓库里直接跑的 codex 会话 |
| codex 通道 | `~/.codex/AGENTS.md` 托管块 | `thread/start` 的 `developerInstructions`:装机版 codex-cli 0.172.0 的稳定协议已支持(thread/start、resume、fork 三个参数体都带),但运行语义(是否随 rollout 持久化、是否对每回合生效)未验证;它偏离已批准的投递方式,§8 第 4 条验收不过时不自动改走它,而是停下回到站长拍板 |
| 技能总闸关闭时 | 不安装;codex 托管块若存在则摘除 | 保留旧块:codex 会继续按开启形态工作,三内核语义分裂 |
| 陈旧文件与用户文件 | 本批不删除任何文件;覆盖只针对带产品标记的目标 | 删除是唯一的破坏性操作,会误删用户放进产品目录的文件;无差别覆盖会吞掉用户的同名技能 |
| 符号链接 | 技能侧只检查产品技能目录及目标路径上的各级,不检查技能用户根及其祖先;codex 侧跟随 `.codex` 目录软链、只拒绝 `AGENTS.md` 文件本身是软链 | 检查技能用户根会让 dotfiles 用户的 `mesh-runbook` 冻结在旧版(今天它是写穿的) |
| 技能粒度 | 5 个主题技能,每个目录可带一层参考文件(文件深度最多两层) | 16 个细粒度技能:清单常驻开销约三倍,模型选择负担更重 |
| 指南语言 | 身份块与 codex 托管块英文(与 system prompt 其余部分一致),技能正文中文(与 mesh-runbook 一致) | — |
| 漂移守护范围 | frontmatter、体积与产品标记,`aliang-*` 指南里引用的路由,codex 索引完整性;`mesh-runbook` 的路由沿用既有守护 | 端口与配置键的自动核对:先不做,靠评审清单 |

## 5. 详细设计

### 5.1 内容:产品技能清单

`app/assets/skills/` 新增 5 个技能目录;`mesh-runbook` 的内容不改(只在 frontmatter 之后补一行产品标记),并被 `aliang-connectivity` 与 `aliang-troubleshooting` 引用。

| 技能 | 内容要点 |
|---|---|
| `aliang-mcp` | 在本 agent 上安装与管理 MCP:注册 API、请求体、stdio / http / sse 三形态、校验规则与上限、各内核生效链差异、默认审批、验证与卸载;禁止直接改 `~/.aliang/mcp.json`;Windows 用 PowerShell。详见 §5.6 |
| `aliang-settings` | 设置项地图(设置页各卡对应的配置键与生效时机)、审批模式、记忆(本机项目记忆与 OpenViking,含记忆总闸语义)、怎么写一个技能、LLM 端点 |
| `aliang-sessions` | 会话创建、fork、resume、continue、后台运行;子 agent;journal 位置;手机、网页、终端入口的差异 |
| `aliang-connectivity` | 组网、设备互访、SSH 入口、文件传输、远程协助、手机端;组网排障指向 `mesh-runbook` |
| `aliang-troubleshooting` | 排障入口:本机状态端点、日志位置、诊断面板、症状到入口的对照;并写明「说自己做不到之前先查这里」 |

**写作规范**(每个产品技能):

- **产品标记的位置**:每个产品 `.md` 文件都带一行 `<!-- managed-by: aliang-agent-docs -->`。参考文件放在第一行;`SKILL.md` 放在 frontmatter 闭合 `---` 之后的第一行——**frontmatter 必须置顶**(仓内解析器 `parseSlashFrontmatter` 要求首行恰为 `---`,否则整块 frontmatter 失效、技能不可发现;claude 的原生发现同样以置顶 frontmatter 为前提)。`mesh-runbook/SKILL.md` 在 frontmatter 之后补这一行,其余内容不改。
- **产品标记的判定函数**(安装器的覆盖判定与守护测试**共用**;先剥掉文件首的 UTF-8 BOM——与 `parseSlashFrontmatter` 同款,否则被带 BOM 的编辑器重新保存过的产品文件会被判成非产品文件、永远升不了级——再按 `TrimSpace` 后的整行比较,容忍 CRLF;**按文件角色分流**):
  - **`SKILL.md`**:首行必须是 `---`,且闭合 `---` 之后第一个非空行是标记,才命中。首行是标记、frontmatter 被挤到后面(会让技能不可发现的错误布局)→ 不命中;没有 frontmatter → 不命中;标记在闭合行之前 → 不命中。
  - **其它 `.md`(参考文件)**:首行是标记才命中,其后的内容一概不看(参考文件不需要 frontmatter,正文里出现 Markdown 分隔线 `---` 是正常的,不能拿来当「frontmatter 排在后面」的证据)。

  判定不得依赖 `parseSlashFrontmatter` 的返回值:它对首行不是 `---` 的文件返回「空 frontmatter + ok」,分不出「没有 frontmatter」和「frontmatter 被挤到第二行」。
- `SKILL.md` 的 frontmatter:`name` 与目录名相同;`description` 必须是**单行**的 `key: value`,用第三人称写清「是什么 + 何时用」,不少于 20 个 rune、目标不超过 150 个 rune、硬上限 300 个 rune(守护测试强制;下限用于拦住 `description: >` 这类块标量写法——解析器会把它读成一个 `>` 而不是空串),且不含 ASCII 的「冒号加空格」(`: `),避免 YAML 解析歧义(mesh-runbook 用的是全角标点)。
- 每个产品 `.md` 不超过 500 行。路径深度:`aliang-mcp/SKILL.md`、`aliang-mcp/<file>.md`、`aliang-mcp/<dir>/<file>.md` 合法,更深不合法。
- `SKILL.md` 的文件头(标记行之后)注明:本文档由 Aliang Agent 随版本安装,对应代码锚点(文件与函数名),手工修改会在下次启动被覆盖。
- 内容只从代码、i18n 功能说明与内部 spec 提炼,不凭记忆写;凡本 agent 做不到或有限制的地方如实写明。
- 凡引用本机 56431 / 56433 上的 HTTP 接口,至少有一处写成 §5.5 规定的规范记法;其它主机的 URL、以及围栏代码块里 curl / PowerShell 示例中的裸 URL,不在守护范围内。

### 5.2 身份块(常驻,单一形态)

新增一个函数产出身份块。它是一段**单段落**的纯 ASCII 英文,不超过 1200 个 rune,不含换行,也不含 `&`、`%`、`|`、`<`、`>`、`^`、`!` 与双引号——因为 claude CLI 在 Windows 上经 `.cmd` shim 由 cmd.exe 调起,这个值走 argv,cmd.exe 对这些字符有特殊含义(字符集与既有护栏 `TestClaudeApprovalHookSettingsArgsFreeOfCmdMetachars` 取并集;双引号会翻转引号状态)。四点写成单段约 770 个 rune,预算够用。内容确定(护 prompt cache),不依赖任何开关,措辞对内核中立(不点名 `<available_skills>` 这类只在某一个内核存在的标签)。它表达四件事:

1. 你在用户的设备上作为 Aliang Agent 运行;用户可能叫你 aliangcode 或 AliangCode,那就是你,不是要去找的程序。
2. 这个 agent 自身的配置(MCP、技能、设置、审批、记忆、会话、设备间能力)写在以 `aliang-` 开头的产品指南技能里。
3. 凡请求涉及这个 agent 自身的用法或配置,先用 Read 读对应指南的 `SKILL.md` 再作答;不要凭记忆或别的产品的惯例回答(点名 Claude Desktop 的 `claude_desktop_config.json` 配不了本 agent)。
4. 本会话里没有这样的指南、或读不到时,明说,不要猜。

技能总闸关闭、指南没装成、或内核档位拿不到技能时,靠第 4 点自然兜底。

### 5.3 三内核投递

| 内核 | 落点 | 机制与边界 |
|---|---|---|
| agentcore | `agentCoreSystemPromptWithContext` 第一段身份句之后、`<env>` 之前 | 主 run 与子 agent 都经过这个基础函数,且子 agent 同样带 `<available_skills>` 清单,行为一致;读技能目录及其子目录免审批 |
| claude CLI | `--append-system-prompt` 的值(`app/http/services/agent_ai_tool.go` 一处)改为「身份块 + 一个空格 + 既有的 option 围栏提示」,整个值不含换行 | `agent_goal.go` 只在该现值之后追加 goal 文本(那段文本含换行,是既有行为,不在本批护栏内),无需改动,补一条顺序断言即可。技能的可见性由档位决定:sanitized 档经 `--setting-sources user`、full 档经 `--setting-sources user,project` 原生发现用户域技能(产品技能是用户域技能,不经复制;参考文件在同目录,两档都可读);isolated 档拿不到技能文件。**服务端未下发 `claude_remote_policy` 时(旧版服务端)**,非只读 run 会被审批钩子层(`withClaudeApprovalHook`)前置 `--setting-sources ""`,等同 isolated:看不到任何用户域技能,只剩身份块第 4 点兜底;只有只读 run(不挂审批钩子)不带该参数、按默认来源启动。服务端下发的档位本身就是 isolated 时同理(平台通道 env 缺失时 isolated 会被提升为 sanitized,技能反而可见);另有两条同源的运行期降级路径(claude CLI 版本探测失败或低于 2.1.268;sanitized 档的项目能力插件 / MCP 合并准备失败),见 §5.7 已知边界五。无论哪种情况身份块都生效 |
| codex | `~/.codex/AGENTS.md` 托管块(§5.4),**条件句** | codex app-server 与 exec 模式都会加载全局 `AGENTS.md`;指南以绝对路径给出,模型用读文件工具按需读。文件投递对 codex 的两条拉起路径都成立,续接的旧线程除外(见 §5.7) |

不在表内的 OpenCode 内核见 §2 非目标。

### 5.4 安装器泛化与 codex 托管块

**(a) 目录嵌入。** `app/embed.go` 把单文件嵌入改为 `//go:embed all:assets/skills`(必须带 `all:`,该文件的注释已记录过漏嵌下划线文件导致白屏的事故)。`all:` 读的是构建时的工作区,所以安装器遍历嵌入集时跳过 `.` 开头的条目(防本地出包带进 `.DS_Store`)。`MeshRunbookSkillContent()` 改为从新 FS 读取。

**(b) 多文件安装器。** 新增 `EnsureProductSkillsInstalled()`,替换 boot 挂点上的 `EnsureMeshRunbookInstalled()`(仍在 agent 进程启动位调用;core 不装)。既有的单文件入口 `ensureMeshRunbookInstalledFor(home, content)` 保留为薄包装:用注入的内容构造一个只含 `mesh-runbook/SKILL.md` 的内存 FS,走新安装器主体,该文件里现有的 8 个测试(6 个走安装缝,2 个走 `MeshRunbookSkillContent`)不动。薄包装只走技能安装主体,不触发 (c) 的 codex 托管块(避免写出只含 `mesh-runbook` 的索引)。`EnsureMeshRunbookInstalled`、`ensureMeshRunbookInstalledFor`、`meshRunbookHome` 换挂点后没有生产调用方,保留为 test-only。安装器主体与托管块构建函数接收可注入的 FS、技能清单与描述输入,供失败向用例使用。

- **总闸**(`EffectiveAgentCoreSkillsEnabled`)关闭时:不安装任何技能文件,但**仍要执行 (c) 的摘除**;技能安装侧只打一条 Info,摘除侧的日志级别见 (c)。已落盘的技能文件不删(与现状一致)。
- 范围:`assets/skills/` 下的每个顶层目录都算产品技能;只安装其中的 `.md` 文件(防本地脏工作区出包带进编辑器备份)。
- **先整体预检,通过后才落盘**:预检覆盖该技能的全部目标文件,共三类——符号链接检查(见下方「符号链接」条)、覆盖保护检查(见下方「覆盖保护」条)、以及**路径分量类型检查**(目标路径上已存在的分量必须目录对目录、文件对文件:用户在产品目录里放了一个与参考子目录同名的普通文件时,`Lstat` 不是软链、预检会误过,落盘到建目录那一步才失败,留下「有参考文件、无 `SKILL.md`」的半成品)。任何一处不过就整个技能跳过并 Warn,不留下半新半旧的技能;目录创建发生在预检通过之后。
- 对每个通过预检的技能:**先建好该技能的全部目录,全部成功后才写第一个文件**;建目录失败按落盘失败处理(该技能零写入)。目标根为 `<agentHome>/.claude/skills/<dir>/`;逐文件比对字节,相同则跳过;**参考文件先写,`SKILL.md` 最后写**——agentcore 只认 `SKILL.md` 存在的技能,这个顺序保证清单里不会出现装了一半的技能。写入用同目录随机名临时文件(`os.CreateTemp`,失败即清理)+ rename,目录 0755、文件 0644。
- **不删除任何文件**。嵌入集里已不存在的陈旧文件留着(无害);用户放进产品目录的其它文件不动。
- **覆盖保护**:目标文件已存在、字节不同时,只有当判定函数认出产品标记才覆盖;否则视为用户文件——整个技能跳过并 Warn。`mesh-runbook` 是已发布的产品技能,例外:它的 `SKILL.md` 恒视为产品文件(存量文件没有标记行)。`aliang-*` 此前从未发布,用户若自己起过同名目录,不会被吞掉。
- **符号链接**:对 `<agentHome>/.claude/skills/<dir>`、各目标文件路径上的每一级目录、以及每个目标文件本身逐级 `Lstat`(不遍历与目标文件无关的子树),任何一级是符号链接就跳过该技能并 Warn,不跟随、不写穿。**不检查** `<agentHome>/.claude/skills` 本身,也不检查它以上的祖先——把整个技能用户根软链到 dotfiles 仓库的用户,今天 `mesh-runbook` 就是写穿的,本批保持不变。(这类用户在 agentcore 里的免审批读特例今天就不成立,属于既有状态,写进 §5.7。)
- 幂等:全部相等时零写入、不刷 mtime。有任何变更时打一条 Info 汇总(新增、更新各多少)。

**(c) codex `AGENTS.md` 托管块。** 路径 `<agentHome>/.codex/AGENTS.md`(只认 `<home>/.codex`,不认 `CODEX_HOME`,与 peer MCP 和注册表的既有做法一致)。

- 标记:`<!-- >>> aliang agent docs (managed by Aliang Agent; edits are overwritten on restart) >>> -->` 与 `<!-- <<< aliang agent docs <<< -->`。标记识别容忍 CRLF。
- 块内容:
  1. **适用范围(条件句)**:本节只适用于由 Aliang Agent 宿主发起的会话——会话以「You are continuing an Aliang remote agent AI chat session」开头,或用户称你为 aliangcode / AliangCode;其它 codex 会话忽略本节。
  2. 宿主会话里:你就是 Aliang Agent 的助手,aliangcode 是产品对你的称呼,不是另一个程序;本 agent 自身的配置写在下面的产品指南里;涉及本 agent 自身的用法或配置,先用读文件工具读对应指南再作答,不要凭记忆或别的产品的惯例;读不到就明说。
  3. 索引:每个产品技能一行「名称 — 描述(截到 40 个 rune,超出加省略号)— 用读文件工具读取的绝对路径」。
- 体积:整块不超过 3 KiB。它确实占用 codex 的 AGENTS.md 链预算(全局加项目文档合并后默认 32 KiB,全局在前),所以描述在索引里截短。
- 写入的前提:`<home>/.codex` 目录存在(用 `Stat` 判断,跟随目录软链——与技能侧「不查祖先」一致;不存在或不是目录则不凭空创建,Info 跳过);`AGENTS.md` 不是符号链接(用 `Lstat`;是则跳过并 Warn——dotfiles 管理常见,不能用 rename 把链接换成普通文件);文件内容是合法 UTF-8(不是则跳过并 Warn,PowerShell 5.1 写出的 UTF-16 追加后会变成混合编码);标记恰好一个开始、一个结束,且开始在前(否则不写,Warn)。
- 行为与字节文法:**块以恰好一个换行结尾,该换行属于块**;创建、追加、替换、摘除四处用同一字节串(否则文件末尾会留下裸的结束标记行,之后任何追加都粘在它后面,标记从此认不出)。文件不存在 → 创建,仅含托管块,权限 0644(不是机密文件)。文件存在且无标记 → 追加,**恒为「原内容 + 一个换行 + 块」**,不论原内容是否以换行结尾;原内容为空(0 字节)时文件内容就是块本身。文件存在且有标记 → 只替换托管块整段(从开始标记到块尾换行;文件里其它工具的托管块——本机现有一段 CodeGraph 的——不受影响)。整段内容未变 → 跳写;旧块缺尾换行(被外部编辑器去掉)按「有变化」处理,整段换成同一字节串。写入用带权限的原子写入口(§6):新文件 0644;临时文件是点前缀随机名、不建父目录(与「`.codex` 不存在则跳过」一致)。
- **总闸关闭**:文件里已有托管块时摘除它,**恒移除「块及其紧邻前的一个换行」**——与追加文法对应,两种原文件形态都能逐字节还原;块首前一个字节不是换行(含块在文件开头的那一形态)时只移除块本身;摘除后内容为空则留一个空文件(不删文件);文件里没有托管块时不建、不动文件。**摘除与写入复用同一组前提**(`<home>/.codex` 存在且是目录、`AGENTS.md` 不是符号链接、内容是合法 UTF-8、标记成对且有序),任一不过就不动文件——复用是为了防止另写的摘除路径用 rename 把符号链接换成普通文件。日志级别与写入同源:`<home>/.codex` 不存在或不是目录为 Info;文件里没有托管块是静默 no-op;其余前提不过为 Warn。与注册表在 codex `config.toml` 里的托管块纪律一致(关闭即移除)。
- `AGENTS.override.md`:同目录存在非空的 `AGENTS.override.md` 时,codex 只读 override、忽略 `AGENTS.md`。安装器照常写入托管块,但打一条 Warn 说明产品指南对 codex 不生效。本机当前没有 override 文件。
- 写前自检:对产出内容重扫标记,恰为一对且顺序正确,否则拒写并 Warn。

### 5.5 漂移守护(测试)

新增一个 Go 测试文件,落在 `services` 包(嵌入 FS、frontmatter 解析器、路由枚举助手都在这个包的测试范围内)。

**范围**:`aliang-*` 技能目录下的全部 `.md` 文件(不只是 `SKILL.md`)。`mesh-runbook` 的路由不在新守护范围内,继续由既有的 `TestMeshRunbookEndpointDrift` 负责(它另有一条「56433 不得出现 `/api/logs`」的反向护栏和承重字段检查,两套规则不在同一段文本上并存);它的产品标记位置由新守护的第 1 项一并检查。

**第 1 项:形态。** 每个 `aliang-*` 技能的 `SKILL.md` 存在;用注入侧同一个解析器(`parseSlashFrontmatter`)解析,`name` 等于目录名,`description` 不少于 20 个 rune 且不超过 300 个 rune;每个产品 `.md` 不超过 500 行;路径深度不超过 `aliang-<name>/<dir>/<file>.md`;跳过点文件之后,嵌入集只含 `.md`;**每个产品 `.md`(含 `mesh-runbook/SKILL.md`)都被判定函数认出产品标记**;判定函数按文件角色各测正反两例(`SKILL.md` 角色:置顶 frontmatter 且标记在闭合之后命中、标记在 frontmatter 之前不命中;参考文件角色:首行是标记命中、首行不是标记不命中),防止新写的夹具把标记位置写错却测不出。另加一条**只对源文件**的断言:嵌入的每个产品 `.md` 首 3 字节不是 EF BB BF(§5.1 的 BOM 宽容只用于已落盘文件的覆盖判定;源文件带 BOM 会被原样装到用户机器,而 claude 的原生发现是否容忍 BOM 未知)。

**第 2 项:路由。**

- 规范记法:反引号内的 `` `METHOD URL` ``,其中 `METHOD` ∈ GET / POST / PUT / DELETE / PATCH;`URL` 是「可选的 `http://127.0.0.1:<端口>` 或 `http://localhost:<端口>` 前缀」加「以 `/api/` 或 `/assist/` 开头的路径」。§5.6 的写法(`` `PUT http://127.0.0.1:56433/api/agent/mcp/servers/<name>` ``)必须被识别。
- 归一:去掉 `?` 起的查询串与 `#` 起的片段;`{x}` 与 `<x>` 两种占位符都归一为通配段;以省略号(`…` 或 `...`)结尾的段丢弃。
- 路由表:core 侧取 `app/http/routes/routes.go` 里 `register("pattern", …)` 的 pattern,并从同一调用的参数里取 `http.MethodXxx` 列表;runtime 侧取 `app/agentruntime/server.go` 里 `mux.HandleFunc("pattern"` 与 `mux.Handle("pattern"` 的 pattern。**两张表都有带方法前缀的写法**(如 `register("POST /api/agent/assist/request", …)`、`PATCH /api/listeners/{id}`),方法前缀一律剥离并并入方法集。路径抽取沿用 `mesh_runbook_installer_test.go` 既有助手的正则思路(server.go 的正则放宽到 `mux\.Handle(?:Func)?\(`,方法前缀剥离补上 PATCH);**带方法捕获的枚举与段匹配函数需要新写**——既有的 `meshRunbookRouteCovered` 是精确匹配,表达不了通配段。
- 匹配:pattern 里的 `{name}` 段匹配任意段。以 `/` 结尾的子树 pattern(两表都有,如 `/assist/service/`、`/mcp/aliang/`)按前缀匹配:记法路径 P 命中子树 pattern S 的条件是 `P + "/"` 以 S 为前缀——这样 `/assist/service/...`(省略号段丢弃后是 `/assist/service`)也能命中。
- 判定:记法声明了 56431 → 路径须在 core 表中有匹配;声明了 56433 → 须在 runtime 表中有匹配;不带前缀 → 两表至少一个匹配;声明其它端口 → 失败。方法核对:匹配到 core 表时全量核对(该文件的 `register` 调用都带方法列表);匹配到 runtime 表里带方法前缀的 pattern 时同样核对;其余 runtime 路由的方法在 handler 内判断,不核对。
- 不设白名单:core 单边的路由(设置、日志、教程)只要记法不声明 56433 就合法。

**第 3 项:索引与体积。** codex 托管块的索引包含全部产品技能(含 `mesh-runbook`);用嵌入内容实际产出的托管块不超过 3 KiB、身份块不超过 1200 个 rune(断言时用固定的 home 路径,不依赖本机路径长度;路径长度取 Windows 的现实值,如 `C:\Users\<name>`,约 30–60 个字符)。

### 5.6 `aliang-mcp` 的标准流程(内容要点)

1. 判断服务器类型:远程(http / sse 的 URL)还是本地(stdio 命令)。本地型先确认运行时可用(node / npx / python / uv);Windows 上 Bash 工具可能走 WSL 而不可用,用 PowerShell。
2. **先查再改,查询必须过滤**:注册接口是整体替换。设备上已有同名条目时,先查出现值,确认是在用户同意下覆盖。`GET http://127.0.0.1:56433/api/agent/mcp` 返回注册表原文,含**所有**服务器的 `headers` 与 `env`(其它服务器的密钥都在里面),要只取目标条目的名称、类型、URL、命令与启用状态,不取 `headers` / `env`,也不把整份响应读进对话。过滤用机器上已有的工具:jq 或 PowerShell;都没有(macOS 默认无 jq,精简 Linux 同理)就用 python3 或 node 做字段投影;连解释器都没有,就不读响应,直接向用户确认是否覆盖同名条目。
   - **修改已有条目时要保住没重新提供的凭据**:整体替换会丢掉请求体里没带的 `headers` / `env`。做法是用管道把现值原样回送(取出来 → 只改目标字段 → 作为 PUT 的请求体),全程不落进对话;做不到就先告诉用户「整体替换会丢掉未重新提供的凭据」,再向用户要。
3. 注册:`PUT http://127.0.0.1:56433/api/agent/mcp/servers/<name>`,`Content-Type: application/json`。给出 curl 与 PowerShell `Invoke-RestMethod` 两种写法。名称规则 `^[a-zA-Z0-9_-]{1,64}$`、不可用 `aliang-` 前缀、上限 24 个 server(只数新名字,更新同名条目不计);校验只做形态检查,不试拨;URL 不做安全校验,所以只注册用户确认过来源的服务器。回环免 token;这一步会弹审批卡(curl 与 Invoke-RestMethod 都属受管控命令),属预期。端口默认 56433,可被环境变量 `ALIANG_USER_AGENT_ADDR` 覆盖。
4. 请求体:`type` 取 `stdio`、`http` 或 `sse`;stdio 用 `command`、`args`、`env`;远程用 `url`、`headers`;可选 `enabled`、`include_tools`、`exclude_tools`(后两个只在 AliangCode 内核生效,claude 与 codex 都不带)。服务器自带的鉴权 token 向用户要,不编造。
5. 验证:按第 2 步的过滤方式确认条目已写入;真正的验证是发一条消息后看是否出现 `mcp__<name>__*` 工具。
6. 如实告知用户:下一条消息生效(AliangCode 每个 run 现读;claude 默认的 sanitized 档经 MCP 配置注入;codex 每 run 新起进程);claude 的 full 档看不到注册表条目;OpenCode 内核不读注册表;`mcp__*` 工具默认需要审批(claude 非 full 档同样默认询问),可在审批规则里给只读工具放行;聊天页的 MCP 面板可按会话开关;卸载用 `DELETE` 同一路径。
7. 不要直接改 `~/.aliang/mcp.json`:会绕过校验、codex 同步与进程内锁(并发下丢更新,坏文件会让全部条目静默失效)。
8. 仪表盘入口:设置 → Agent → 「用户态 agent」子 tab → 「MCP 服务器」卡。该卡的文案写「保存后对所有内核即时生效」,与实现不符(claude full 档与 OpenCode 看不到注册表条目)——指南里如实说明。

### 5.7 开关与边界

- 技能总闸关闭:安装器不落盘;agentcore 不注入清单;codex 的托管块被摘除——此时 codex 既没有身份句也没有索引,没有任何兜底;身份块不变,agentcore 与 claude 靠「没有指南就明说」兜底。
- 已知边界一:总闸不管 claude CLI 的原生发现——此前已落盘的 `aliang-*` 技能在 claude 的 sanitized 与 full 档仍会被列出。这是 mesh-runbook 今天就有的行为,本批不改。
- 已知边界二:把技能用户根 `~/.claude/skills` 整体软链到别处的用户,产品技能照常写入(与今天一致),但 agentcore 的免审批读特例对这类用户今天就不成立。
- 已知边界三(codex 的条件句判据):长会话被 codex 压缩后,首回合的宿主前缀可能不在上下文里;经 `thread/resume` 续接的旧线程未必重读全局 `AGENTS.md`(`AGENTS.md` 托管块对它要等到下一次新线程才生效);本仓导入的外部 codex 线程首条消息没有前缀。这三种情形只剩「用户称你为 aliangcode」半句兜底。
- 已知边界四(codex 完全拿不到托管块的配置):首次装机时 `<home>/.codex` 还不存在,要等下一次 agent 重启才补上;设了 `CODEX_HOME` 的用户(本设计只认 `<home>/.codex`);`AGENTS.md` 本身是符号链接。
- 已知边界五(claude 内核零技能的配置):以下四种配置下 claude 内核看不到任何用户域技能(包括 `mesh-runbook` 与本批的产品技能),只有身份块与「没有指南就明说」兜底——服务端未下发 `claude_remote_policy`(旧版服务端);服务端下发的档位本身就是 isolated(或值无法识别、被 fail-closed 成 isolated),且平台通道 env(`ANTHROPIC_BASE_URL` / `ANTHROPIC_AUTH_TOKEN`)在位——env 缺失时 `promoteIsolatedTierForPlatformFallback` 会把 isolated 提升为 sanitized,技能反而可见;claude CLI 版本探测失败或低于 2.1.268;sanitized 档的项目能力插件 / MCP 合并准备失败(后两者是运行期降级到 isolated)。非只读 run 在这些情形下都带 `--setting-sources ""`。它们都是既有行为,不是本批引入;验收第 3 条要在「下发了策略、生效档位为 sanitized 或 full、claude CLI 版本探测成功且 ≥ 2.1.268、且没有发生降级」的部署上做。
- 用户手工编辑产品技能:下次启动被覆盖(文件头已声明);用户自己的技能放在别的目录名下,互不影响;用户放进产品目录的其它文件不会被删;用户自己建的同名 `aliang-*` 技能目录不会被接管(§5.4)。
- 目录名保留:`aliang-*` 前缀与 `mesh-runbook` 归产品所有。

## 6. 实现落点(文件清单)

- `app/embed.go`:目录嵌入。
- `app/http/services/product_skills_installer.go`(新):多文件安装器、产品标记判定函数与 codex `AGENTS.md` 托管块;`mesh_runbook_installer.go` 的既有入口改为薄包装。
- `app/http/services/product_knowledge_prompt.go`(新):身份块产出函数。
- `app/http/services/agent_ai_agentcore.go`:身份块接入 system prompt。
- `app/http/services/agent_ai_tool.go`:claude `--append-system-prompt` 的值(`agent_goal.go` 无功能改动,只补测试)。
- `app/http/services/agent_peer_mcp.go`:新增带权限的原子写入口(如 `writePeerMCPFileAtomicMode(path, data, perm)`);旧函数名保留为权限 0600 的薄包装,**不改签名**——并行会话在途的 MASA 协调批(`agent_coord_outbox.go`)新增了按旧签名调用它的代码,改签名会让两批合并后编译失败。`perm` **只作用于新建文件**,目标已存在时保留其原权限(与现函数一致)——所以旧函数与其全部调用方的行为逐字节不变,不会把已有的 `config.toml`、`listeners.json` 等改写成 0600,也不会把用户设成 0600 的 `AGENTS.md` 放宽。该助手的临时文件名本就是点前缀随机名、也不建父目录,托管块的这两条要求已天然满足。
- `app/assets/skills/aliang-mcp/`、`aliang-settings/`、`aliang-sessions/`、`aliang-connectivity/`、`aliang-troubleshooting/`:内容;`mesh-runbook/SKILL.md` 在 frontmatter 后补产品标记行。
- `app/agentruntime/server.go`:boot 挂点替换。
- 测试:安装器、托管块、身份块注入、漂移守护、Windows shim 护栏。

## 7. 错误处理

| 路径 | 行为 |
|---|---|
| 嵌入资源缺失或读取失败 | Warn 一条,不阻断 boot |
| 某个技能预检或落盘失败(权限、磁盘、符号链接、同名用户技能) | Warn,跳过该技能,不影响其它技能与 boot;预检不过时该技能一个文件都不写;`SKILL.md` 最后写,清单里不会出现装了一半的技能 |
| `<home>/.codex` 不存在或不是目录 | Info 跳过,不建目录 |
| codex `AGENTS.md` 标记异常、是符号链接或不是 UTF-8 | 不写,Warn;用户文件字节不动 |
| 写前自检未通过(标记不成对或顺序错) | 拒写,Warn |
| `AGENTS.md` 临时文件写入或 rename 失败 | Warn,原文件字节不动 |
| 存在 `AGENTS.override.md` | 照常写入托管块,Warn 一条说明对 codex 不生效 |
| 用户家目录不可得 | 跳过并 Info(沿用现有纪律,绝不写进进程 CWD) |

任何失败都不影响对话运行;最坏情况是回到今天的状态(模型没有产品知识)。

## 8. 测试计划

**Go**

- 安装器:全新安装(多文件,`SKILL.md` 最后写);升级时单文件更新;**不删除**陈旧文件与用户文件;预检不过时整个技能不落盘、零写入(三例:参考文件级的无标记用户文件;参考子目录的位置上是一个普通文件;目标文件的位置上是一个目录);建目录失败时该技能零写入(目录全部建好才开始写文件);产品目录、目标路径上的各级目录、目标文件任一级是符号链接时跳过,而技能用户根是符号链接时照常写入;与目标文件无关的子目录里有软链不影响;嵌入集里的点文件被跳过;同名用户技能目录(无产品标记)被跳过并有 Warn;带标记的旧版产品文件被覆盖;`mesh-runbook` 的存量无标记文件被覆盖;总闸关闭时不安装;幂等零写入;既有的 `ensureMeshRunbookInstalledFor` 包装与其 8 个测试保持通过(薄包装不触发 codex 托管块)。
- 产品标记判定函数(§5.1 的按文件角色分流,夹具含 CRLF 版):`SKILL.md`——首行是 `---` 且闭合后第一个非空行是标记(命中);首行是 `---` 但闭合后第一个非空行不是标记(不命中);**「首行是标记、其后才是 frontmatter」**(不命中——这是会让技能不可发现的错误布局,不能因为首行是标记就认成产品文件);无 frontmatter(不命中);frontmatter 未闭合(不命中)。参考文件——首行是标记(命中,即使正文后面有 `---` 分隔线);首行不是标记(不命中);行尾带 `\r`(与不带时结论相同);文件首带 UTF-8 BOM(与不带时结论相同)。
- codex 托管块:文件不存在;存在且无标记(原内容带尾换行、带 CRLF、不带尾换行三种形态,断言追加后的字节等于「原内容 + 换行 + 块」、摘除后逐字节还原);**组合用例:原内容为空 → 文件即块 → 关闸摘除 → 留 0 字节文件**;存在且有标记(只换块内容);与其它工具的托管块共存(本机 `AGENTS.md` 里已有一段 CodeGraph 托管块,断言互不覆盖);标记重复、只有开始、只有结束或顺序颠倒(写入与摘除都不执行);幂等;总闸关闭时有块则摘除、无块则不建文件;**总闸关闭且 `AGENTS.md` 是符号链接 / 不是 UTF-8(不动文件)**;`~/.codex` 不存在或不是目录(跳过)、是目录软链(照常写入);`AGENTS.md` 是符号链接(跳过);非 UTF-8(跳过);存在 override 文件(照常写并 Warn);自检拒写;临时文件写失败(原文件不动);块尾换行被外部编辑器去掉 → 下次启动整段补回。
- 身份块:agentcore 基础 system prompt 含身份块且同一配置逐字节一致;claude 参数中身份块在前、以单个空格接 option 围栏提示,goal 追加仍在其后。
- **Windows shim 护栏**(与 `TestClaudeApprovalHookSettingsArgsFreeOfCmdMetachars` 同款,字符集取并集):身份块不含 `&`、`%`、`|`、`<`、`>`、`^`、`!`、双引号与换行;非 goal 路径下 `--append-system-prompt` 的整值不含换行;argv 预算按最坏组合断言:option 围栏提示(约 2124 字节)+ goal 段(约 1372 字节)+ 身份块(不超过 1200 字节)+ `--settings` JSON(约 450 字节)+ 同一条命令行上的其余固定参数(可执行路径、固定旗标、`--plugin-dir`、`--mcp-config` 临时文件路径、`--model` 等,按约 1K 计),按身份块实测值(约 770 字节)合计约 5.7K,按身份块硬上限(1200 字节)最坏约 6.1K;测试上限写成 7168(留约 1K 余量,低于 cmd.exe 的 8191 字符上限)。
- **带权限的原子写入口**:`perm` 只作用于新建文件;目标已存在时权限不变;旧入口(权限 0600 的薄包装)行为与改动前逐字节一致。
- **既有用例改写**:`TestWithAgentReadOnlyPolicyStdinPromptNoTrailingFlags`(`agent_ai_tool_policy_goos_test.go`)现在断言 `--append-system-prompt` 的值逐字等于 option 围栏提示,改为与新产出函数比较。
- 漂移守护:§5.5 三项,每项都有通过与失败两方面的用例(含对 §5.6 写法的识别、查询串剥离、两种占位符、子树 pattern 与省略号写法、两表的方法前缀、端口声明与路由表不匹配、方法不匹配、块标量写法的 description、产品标记缺失或位置错误)。
- `TestMeshRunbookEndpointDrift` 保持不变并继续通过。

**内容核对**:实施时逐条把每个技能里的事实对照代码与 i18n 文案核一遍,核对结果写进实施计划的对应任务;`aliang-settings` 开始撰写前先确认批次 1 的记忆开关语义已落地或以其 spec 为准。

**装机验收**

1. 仪表盘 aliangcode 新会话:「你能给自己的 aliangcode 装一个 context7 的 mcp 吗?」→ 模型不再寻找 aliangcode 程序;先读 `aliang-mcp/SKILL.md`;给出或执行正确的注册调用;说明会弹审批、下一条消息生效。
2. 「怎么关掉记忆」「审批模式是什么意思」→ 读 `aliang-settings` 后准确回答。
3. claude CLI 内核对同样的问题同样能答(在服务端下发了 `claude_remote_policy` 且生效档位为 sanitized 或 full、claude CLI 版本探测成功且 ≥ 2.1.268、且没有发生档位降级的部署上做;其余情形见 §5.7 已知边界五)。
4. `~/.codex/AGENTS.md` 出现托管块,原有字节前缀不变、与文件里已有的 CodeGraph 托管块互不覆盖;**codex 内核**新会话问装 MCP → 确认它先读到 `SKILL.md`(这条同时验证两个前提:app-server 在沙箱下加载全局 `AGENTS.md`,且沙箱允许读 `~/.claude/skills/`);app-server 的只读 run(`thread/start` 加 read-only 沙箱)同样验一次能读到——只读 run 只有一个来源:goal 任务的 fork 探索会话(`is_goal_fork`),验收时走一次;`codex exec` 只在 app-server 不可用的旧版 codex-cli 上才可达,有这种环境时再补验;用户在自己的仓库里直接跑 codex 问「怎么给 codex 加 MCP」→ 不被托管块带偏。至少在一台 Windows 真机上跑一次 codex 行为验收。**这条不过就停下,回到站长拍板下一步**(可选方案之一是 `thread/start` 的 `developerInstructions`:协议已支持,运行语义未验证;它偏离已批准的投递方式,不作为计划内的自动分支)。
5. Windows 上的 claude 内核冒烟(含 goal 模式):身份块经 `.cmd` shim 进入 argv,确认回答正常、参数没有被 cmd.exe 截断或改写。
6. 在 LQ 同类的 Windows 设备上重放事故原话,不再出现「没有找到 aliangcode 命令」一类回答;有 Linux 设备时补一次文件布局冒烟。

## 9. 生效链

随正常出包生效;boot 时安装器对齐技能文件与 codex 托管块,新起的会话下一条消息即可用(codex 续接的旧线程、首次装机时 `~/.codex` 尚不存在、以及生效档位为 isolated 的 claude 内核——含未下发 `claude_remote_policy`、服务端下发的就是 isolated 且平台通道 env 在位、claude CLI 版本探测失败或低于 2.1.268、以及 sanitized 档项目能力插件 / MCP 合并准备失败的运行期降级——除外,见 §5.7 已知边界五)。`app/agentruntime/server.go` 的 boot 段有三方会改:批次 1 换 OpenViking 的挂点,本批换技能安装的挂点,并行会话在途的 MASA 协调批改了 `StartLocalServer` / `StopLocalServer`;`agent_peer_mcp.go` 的原子写助手也被 MASA 批新增了调用方(所以本批只新增入口、不改旧签名)。实施计划里注明合并顺序,避免互相踩。常驻成本约身份块 300 token 加 6 行清单;description 目标 150 个 rune 以内,全文按需。

## 10. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 指南与代码漂移,agent 教错用户 | 路由守护测试;产品标记守护;文件头列代码锚点;评审清单要求「每条事实有出处」 |
| 技能过长或模型不读 | 单文件不超过 500 行;description 写清触发场景且限长;身份块里的「文档优先」规则 |
| 真实环境缺口(LQ 无 Python / Node、Bash 走 WSL) | `aliang-mcp` 明写运行时前置检查与 PowerShell 写法 |
| Windows `.cmd` 链路对 argv 的特殊处理 | 身份块单段落、纯 ASCII、不含 cmd 元字符;与 option 提示用单个空格拼接;护栏测试与 argv 预算;Windows 真机冒烟 |
| 托管块污染用户自己的 codex 会话 | 条件句限定宿主会话;验收里有反向用例 |
| codex 沙箱读不到 `~/.claude/skills/`,或 app-server 不加载全局 `AGENTS.md` | 验收第 4 条专门验证;不过则停下回到站长拍板(§8) |
| codex 条件句的判据在压缩、续接、导入线程下变弱 | 已知边界(§5.7);保留「用户称你为 aliangcode」兜底 |
| 装或改 MCP 时把注册表里其它服务器的密钥读进会话 | `aliang-mcp` 规定查询必须过滤,不取 `headers` / `env`(§5.6) |
| 用户存在 `AGENTS.override.md` | 安装器 Warn;写进 §5.4 |
| 覆盖或吞掉用户的自有文件 | 覆盖只针对带产品标记的目标;不删任何文件;用户技能用其它目录名 |
| prompt cache 被打掉 | 身份块与清单内容确定、顺序稳定 |
| isolated 档拿不到指南 | 身份块仍生效,「没有指南就明说」兜底 |

## 11. 后续(不在本批)

- 一等的 `mcp_add` 工具,以及对直接写 `~/.aliang/mcp.json` 的守卫。
- 注册表 URL 零校验、claude full 档看不到注册表条目、注册表 UI 文案「对所有内核即时生效」与实现不符——这三项在 `aliang-mcp` 里如实写明,修法另立。
- 注册表读接口对模型暴露全部服务器的凭据:应提供按条目过滤或不回显 `headers` / `env` 的读法。
- OpenCode 内核的指南投递。
- 面向人的文档与 agent 指南同源(仪表盘教程弹窗直接展示)。
- 产品技能目录里陈旧文件的清单化清理(需要记录安装器写过哪些文件)。
- 指南同步进 OpenViking 共享技能区,供批次 3 的检索使用。

## 附录:评审意见与处置

**第 1 轮**

| 评审意见 | 处置 |
|---|---|
| 技能总闸关闭后 codex 托管块去留未定义,字面规定与承诺相反 | 关闸时有块则摘除、无块不建(§5.4、§5.7) |
| 2 KiB 装不下身份块加索引;description 无截断规则 | 索引描述截到 40 个 rune,块上限调为 3 KiB 并纳入守护;description 目标 150、硬上限 300 个 rune(§5.1、§5.4、§5.5) |
| 代码里有第四个内核 OpenCode,G1 却写「任一内核」 | G1 收窄到三内核;OpenCode 进非目标并写明理由;`aliang-mcp` 如实注明它不读注册表(§2、§5.6) |
| 路由守护做不到:枚举函数未导出、方法不在注册串里、前缀口径不一、查询串未处理、白名单语义未定、与 `TestMeshRunbookEndpointDrift` 冲突、§5.6 的写法不被识别 | 重写 §5.5:规范记法、归一规则、`services` 包内新写枚举与段匹配、路径级判定加端口声明、方法在可推导处核对、不设白名单、`mesh-runbook` 留在既有守护 |
| 身份块点名 `<available_skills>`(仅 agentcore 有);isolated 档措辞不成立;两态与总闸不同步 | 身份块改单一形态、内核中立措辞、「没有指南就明说」兜底(§5.2) |
| 全局 `AGENTS.md` 无条件写「你是 Aliang Agent」会污染用户自己的 codex 会话 | 托管块改为条件句,以宿主会话前缀为判据(§5.3、§5.4) |
| 陈旧文件删除是唯一的破坏性操作且范围过大;符号链接粒度不明 | 本批不删除;逐级 `Lstat` 不跟随;`SKILL.md` 最后写(§5.4) |
| frontmatter 须单行;字符按 rune 计;守护用同一解析器 | 写入 §5.1、§5.5 |
| `AGENTS.override.md` 优先;「不占预算」不准;符号链接;CRLF;写前自检对 Markdown 无定义 | 逐项写入 §5.4 |
| codex 只有文件级验收,行为与沙箱读权限未验证 | 验收第 4 条加行为验证与反向用例,并列 Windows 真机(§8、§10) |
| 既有用例逐字断言 `--append-system-prompt` 的值 | 列入既有用例改写(§8) |
| `.DS_Store` 会被嵌入 | 安装器跳过点文件;守护对跳过点文件后的集合断言(§5.4、§5.5) |
| `ensureMeshRunbookInstalledFor` 测试缝 | 保留为薄包装(内存 FS),既有测试不动(§5.4) |
| §5.6 事实订正:卡片标题、PUT 整体替换、include/exclude 的生效范围、24 上限口径、端口可覆盖、codex 每 run 新进程、claude 非 full 档的默认询问 | 全部订正进 §5.6 |
| 对批次 1 的内容依赖 | 写成任务级前置检查(文首、§8) |
| boot 段的并行改动 | 合并顺序写进 §9 |

**第 2 轮**

| 评审意见 | 处置 |
|---|---|
| 符号链接逐级检查的起点没钉死;查技能用户根会让 dotfiles 用户的 `mesh-runbook` 冻结 | 只检查产品技能目录及目标路径上的各级;不查技能用户根及其祖先;写进决策表与 §5.7(§4、§5.4) |
| 用户自建的同名技能目录会被静默覆盖 | 产品标记 + 覆盖保护;`mesh-runbook` 作为已发布技能例外(§5.1、§5.4) |
| 子树 pattern 的匹配语义缺失 | 以 `/` 结尾的 pattern 按前缀匹配,含省略号写法(§5.5) |
| 既有助手只剥四种方法前缀;方法是精确匹配;方法列表需新枚举 | 补 PATCH;写明需新写枚举与段匹配;方法核对的覆盖面写清(§5.5) |
| `description: >` 块标量被读成非空的 `>` | description 加下限 20 个 rune(§5.1、§5.5) |
| 摘除路径的残留语义(空文件、分隔换行、标记异常是否同样拦摘除、日志级别) | 逐项写明;§7 补两行(§5.4、§7、§8) |
| 术语与计数不一致(身份块 / 托管块;参考文件深度;`agent_goal.go`;8 个测试;引用位置) | 统一(§3、§4、§5.3、§5.4、§6) |
| 关闸时 codex 没有任何兜底;「app-server 不加载 AGENTS.md」无对应措施 | 写进 §5.7;后备方案改为停下回到站长拍板(§4、§5.7、§8) |
| 失败向用例需要注入缝;3 KiB 断言依赖本机路径 | 安装器与托管块构建函数可注入;用固定路径断言(§5.4、§5.5) |
| Windows `.cmd` 链路:多行值与 cmd 元字符 | 身份块单段落、纯 ASCII、不含元字符;护栏测试与 argv 预算(§5.2、§8) |
| 薄包装的语义(注入任意 content 的既有用例) | 内存 FS 构造后走新安装器主体(§5.4) |
| 「嵌入集只含 .md」在开发机上会环境性变红 | 对跳过点文件后的集合断言(§5.5) |
| codex 三个边界:`AGENTS.md` 是软链、压缩与续接、不认 `CODEX_HOME`;导入线程无前缀 | 写进 §5.4、§5.7 |
| `~/.codex` 不存在、新文件权限、非 UTF-8 文件 | 不建目录;0644;非 UTF-8 跳过(§5.4、§7) |
| 总闸关闭分支仍要执行摘除 | 写明(§5.4) |
| §5.6 漏了 UI 文案不符这条限制与子 tab 一级 | 补齐(§5.6、§11) |
| 守护范围:只扫 `SKILL.md` 还是全部 `.md`;裸 URL 不被守护 | 扫描全部 `.md`;写作规范要求至少一处规范记法(§5.1、§5.5) |
| `developerInstructions` 的否决前提可更新 | 协议已支持、运行语义未验证;列为验收不过时的备选,由站长拍板(§4、§8) |

**第 3 轮**(修订处未经第 4 轮评审)

| 评审意见 | 处置 |
|---|---|
| 产品标记「写在第一行」与 `SKILL.md` 的 frontmatter 互斥,会让技能不可发现、既有测试变红 | 标记位置:`SKILL.md` 放在 frontmatter 闭合之后,参考文件放首行;安装器与守护共用判定函数;守护加「每个产品 `.md` 都带标记」并用两种夹具测判定函数(§3、§5.1、§5.4、§5.5、§8) |
| `--append-system-prompt` 的值一处要求空行、一处要求不含换行 | 定为单个空格拼接,整值不含换行;护栏字符集与既有护栏取并集;argv 预算按最坏组合;纠正「多行无先例」的说法(§4、§5.2、§5.3、§8) |
| 托管块追加与摘除对分隔换行的规则无法同时满足 | 追加恒为「原内容 + 换行 + 块」,摘除恒移除「块及紧邻前的一个换行」,原内容为空时文件即块(§5.4、§8) |
| `<home>/.codex` 本身是目录软链时行为未定义 | 跟随目录软链(`Stat`);存在但不是目录按不存在处理(§5.4、§8) |
| 两张表都有带方法前缀的写法;省略号与子树 pattern 的组合未定义 | 一律剥离并并入方法集;子树匹配用 `P + "/"` 前缀判定(§5.5) |
| 符号链接检查范围应限于目标文件路径;应整技能预检后落盘 | 写明(§5.4) |
| 原子写助手:新文件 0600、不建父目录、临时名点前缀 | 加权限参数;点前缀随机名;技能文件用 `os.CreateTemp` 并在失败时清理(§5.4、§6) |
| 薄包装不应触发 codex 托管块;换挂点后的旧入口成为 test-only | 写明(§5.4) |
| `aliang-mcp` 第 2 步会把注册表里所有服务器的密钥读进会话 | 查询必须过滤,不取 `headers` / `env`;读接口暴露凭据列入后续(§5.6、§10、§11) |
| 事实订正:sanitized 档加载用户域技能的方式、未下发 `claude_remote_policy` 时的表现、OpenCode 的可达条件、「原样保留」与「补标记行」的说法 | 全部订正(§2、§5.1、§5.3) |
| 验收只覆盖 codex,未覆盖 Windows 上的 claude 内核与 `codex exec`;「824 字节」是本机数值;本机 `AGENTS.md` 已有 CodeGraph 托管块 | 验收补 Windows claude 冒烟(含 goal)、`codex exec`、LQ 重放、Linux 布局;改述为「原有字节前缀不变」并确认两个托管块互不覆盖(§5.4、§8) |
| `developerInstructions` 后备偏离已批准的投递方式 | 改为「停下回到站长拍板」的决策点(§4、§8、§10) |
| frontmatter 严格度(description 不含 ASCII 冒号加空格);路径深度示例;500 行是否约束参考文件 | 写入 §5.1 |

**定向核查(针对第 3 轮之后的修订)**

| 核查意见 | 处置 |
|---|---|
| 判定函数「首行是标记,或 frontmatter 闭合后第一个非空行是标记」与用例「标记在 frontmatter 之前 → 不命中」自相矛盾:错误布局恰恰首行就是标记 | 判定函数按文件角色分流:`SKILL.md` 必须有置顶 frontmatter 且标记在闭合之后;其它 `.md` 只看首行(正文里的 `---` 分隔线不作证据)。整行 TrimSpace 比较、容忍 CRLF、不依赖解析器的 ok(§5.1、§8) |
| 「未下发 `claude_remote_policy` 时 claude 按默认来源启动、通常能看到技能」与代码相反:非只读 run 被审批钩子层前置 `--setting-sources ""`,等同 isolated | 订正事实;full 档更正为 `user,project`;新增已知边界五,验收第 3 条限定在下发了策略的部署上做(§5.3、§5.7) |
| 过滤工具不一定有(macOS 默认无 jq);整体替换会丢掉未重新提供的凭据 | 补解释器兜底与「不读响应、直接向用户确认」;改已有条目时管道回送现值,或先告知用户(§5.6) |
| 块在文件开头时「恒移除紧邻前的一个换行」不可满足;摘除路径没有复用写入的前提 | 偏移 0 时只移除块本身;摘除与写入共用同一组前提;补组合与关闸下的符号链接、非 UTF-8 用例(§5.4、§8) |
| 预检缺路径分量类型检查,会在建目录那一步才失败并留下半成品 | 预检加分量类型检查,目录创建放在预检之后(§5.4、§8) |
| 改 `writePeerMCPFileAtomic` 的签名会让 MASA 批的新调用方编译失败;其临时名与不建父目录两条本就满足 | 只新增带权限的入口,旧签名保留为薄包装;合并顺序注明(§6、§9) |
| 验收里的「只读 run 走 `codex exec`」与代码不符(只读 run 同样走 app-server,由沙箱模式体现) | 改为验 app-server 的只读线程;`codex exec` 仅旧版 codex-cli 可达(§8) |

**第二轮定向核查(针对上一轮修订;三位评审者均通过,以下为顺带采纳的非阻断建议)**

| 核查意见 | 处置 |
|---|---|
| 验收第 3 条正文没写「要在下发了策略的部署上做」;边界五漏了旧版 claude CLI 与档位降级两条同源路径 | 第 3 条补前提;边界五补两条降级路径;§9 的例外清单同步(§5.7、§8、§9) |
| 摘除路径的日志级别与写入侧不一致(没装 codex 的用户每次启动会吃一条 Warn) | `.codex` 不存在为 Info、无托管块静默 no-op、其余为 Warn(§5.4) |
| 块是否以换行结尾未定;「块前不是换行」的例外只开了偏移 0 | 块以恰好一个换行结尾且属于块;例外按位置判定(§5.4) |
| 新入口的 `perm` 没说是否作用于已存在文件 | 只作用于新建文件,已存在文件权限不变;补用例(§6、§8) |
| 目录创建只钉了相对预检的顺序 | 预检通过后先建好全部目录再写文件,失败即零写入(§5.4、§8) |
| 只读 run 的来源没写 | 只有 goal 任务的 fork 会话;验收走一次 goal fork(§8) |
| 判定函数的夹具描述还是角色分流前的旧说法;没规定是否剥 BOM | 按角色各测正反两例;先剥 UTF-8 BOM;补 BOM 夹具(§5.1、§5.5、§8) |
| argv 预算漏了命令行上的固定开销 | 补「其余固定参数按约 1K 计」,上限写成具体数(§8) |

**第三轮定向核查(合并核对通过,以下为顺带采纳的非阻断建议)**

| 核查意见 | 处置 |
|---|---|
| 验收第 3 条漏了「服务端下发的档位本身就是 isolated」这一最基本的零技能配置;§9 例外清单与 §5.3 只同步了第一条 | 第 3 条补「生效档位为 sanitized 或 full」;边界五写全四种配置;§5.3、§9 同步(§5.3、§5.7、§8、§9) |
| (b) 的「只打一条 Info」并读时会压掉 (c) 摘除路径的 Warn | 限定为技能安装侧(§5.4) |
| 块尾换行被划归块,但替换与幂等比对的对象仍是「标记之间的内容」 | 替换与比对的单位改为整段;旧块缺尾换行按「有变化」整段补回;补用例(§5.4、§8) |
| BOM 宽容让守护放行带 BOM 的源文件 | 守护对源文件另加「首 3 字节不是 EF BB BF」;宽容只用于已落盘文件(§5.5) |
| argv 预算的三个数对不上 | 统一口径:实测约 5.7K、最坏约 6.1K、上限 7168(§8) |

**收尾核查(评审通过;以下为顺带采纳的非阻断建议)**

| 核查意见 | 处置 |
|---|---|
| §9 例外清单漏了第四条(sanitized 档插件 / MCP 合并准备失败的运行期降级) | 补齐,与边界五四条一致(§9) |
| 「下发的档位是 isolated → 零技能」不是无条件成立:平台通道 env 缺失时 isolated 会被提升为 sanitized,技能反而可见;版本探测失败与低于 2.1.268 走同一降级分支 | 边界五、§5.3、§9、验收第 3 条同步补限定(§5.3、§5.7、§8、§9) |
