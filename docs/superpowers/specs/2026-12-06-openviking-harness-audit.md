# OpenViking harness 审计:定谳与证据(2026-12-06)

状态:审计完结。改造按 §8 的六个批次推进(顺序已由站长确认),各批次独立 spec → plan → 实施。
关联:`2026-11-17-openviking-integration-phase2.md`(Phase 2 设计)、`2026-11-20-openviking-dogfood-evidence.md`(验收线证据)、`2026-11-27-data-privacy-disclosure-design.md`(尚未合并的隐私批)。

## 0. 摘要

站长的困惑:「我以前以为 OpenViking 就是存放历史记忆的地方,有了它我们就算是实现了 harness,但是目前使用起来感觉还是差得远。」

**定谳:OpenViking 不是 harness,是记忆底座(context database:存储 + 检索 + 服务端抽取)。** harness 的记忆部分,是宿主在生命周期事件上*确定性*执行的闭环——capture → commit → recall + inject → compact。本次集成只接了写侧的一个残形(三内核中的 agentcore、每回合两条纯文本的 `remember`),读侧为零。而更前置的事实是:这条写侧残形在线上基本没有运行过——库是空的。

1. 体感「差得远」的第一因是**从未运行**:站长 dogfood 机自默认开以来 0 次写入,线上 20 天 0 条真实会话。
2. 即便修好写路径,**读侧不补,体感不会有任何变化**:模型在真实工作中自发 recall 的次数是 0,而被 spec 当作替代方案的「工具自助模式」,其前提(引导、审批、工具位)从未配齐。
3. 写侧用错了原语:`remember` 是结论存储,不是会话 capture;MCP 面没有会话写入 / commit 工具,MCP-only 选型把集成锁死在上游定义的最低档。

产品本身已经具备 harness 的骨架(会话生命周期、审批、三路压缩、journal 全轨迹、session-context 注入口、内嵌技能自装通道),缺的是把记忆接进这些已有事件——是接线工作,不是造轮子。

## 1. 问题与方法

- 问题:检查 OpenViking 集成「哪些地方做得不对」,以 agent harness 的记忆闭环为标尺。
- 方法:审计工作流 `wf_5bab51b3-b00`——8 个维度并行审计 → 每个维度一名对抗核查者逐条设法推翻(核证据、搜别处是否已处理、查是否 spec 明文推迟)→ 完整性批判与根因归并。17 个 agent、1436 次工具调用。
- 结果:55 条 findings 存活(P0 14 / P1 30 / P2 11),0 条被推翻,20 条经核查修正,8 条定性为「spec 明文推迟」。上游参照按 `volcengine/OpenViking` tag `v0.5.5`(线上部署版)与 `main@1ba89eaf` 逐行复核 30 项。
- 纪律:全程只读——不改文件、不调用任何 OpenViking 写工具、不对 k8s 做变更操作。
- 各 agent 的完整返回值留档于审计会话的工作流 journal(run id `wf_5bab51b3-b00`)。

## 2. 硬事实

| # | 事实 | 数据 | 出处 |
|---|---|---|---|
| 1 | 线上库(k8s `nursor/openviking`,镜像 `v0.5.5-embed3`,上线 20 天) | 13 会话 / 14 消息 / 26KB,全部为人工冒烟、探针与运维手记;**真实编码会话 0 条**;11-21 → 12-05 连续 15 天零写入 | live-data-1 |
| 2 | 线上抽取失败 | 13 个会话中 4 个留有 `.failed.json`(stage=memory_extraction,均在 11-17 模型路由配置错误期);客户端零感知 | upstream-reference-7 |
| 3 | 经验类记忆 | 各用户 `memories/` 下仅有 soul.md、entities、events、preferences;cases / trajectories / experiences 目录不存在 | live-data-4 |
| 4 | 站长 dogfood 机(2026-11-26 默认开以来) | credential 404 共 47 次;`capture committed` 0 次;在跑二进制构建于 12-03(早于 12-04 的基址修复 889338b3);`~/.aliang/mcp.json` 不存在 | capture-write-1、lifecycle-hooks-2 |
| 5 | 四台在线设备全部留存日志 | 自动 capture 成功共 1 次(2026-12-06 01:41,liang-dev,0 工具调用的纯聊天) | capture-write 事实清单 |
| 6 | 读侧 | 站长本机 5182 份 Claude Code transcript 中 11-22 之后 `mcp__openviking__*` 调用 0 次,真实工作自发 recall 0 次;线上日志抽样 `CallToolRequest` 0 | recall-read-1、live-data-2 |
| 7 | 全舰队 | v1.1.126–v1.1.179(11-27 → 12-04)managed 模式恒 404,默认开全部空转 | ux-observability-privacy-2 |
| 8 | 本地记忆层(当前唯一在工作的记忆) | 4 个项目 105 条(全部自动提取,0 条手动);alianggate 项目 66 条中 46 条进不了 prompt | dual-memory-4 |

## 3. 六个根因(按解释力排序)

### 根因 1 · 闭环只接了一半:读侧为零,而「工具自助」的前提也没配齐

- 三内核的 system prompt 构造处均无 OpenViking 片段(agentcore:`agentCoreSystemPromptWithContext`,`app/http/services/agent_ai_agentcore.go:686`;claude CLI:`--append-system-prompt` 与 `buildAgentAIPrompt`;codex:`thread/start` + `turn/start` input)。
- `app/http/services/agent_openviking_capture.go:44` 剥 `<openviking-context>` 的正则是**孤儿**:全仓无代码生成该块;且只认裸标签,不认上游实际生成的带 `source` 属性形态。
- 无任何 prompt / skill 告诉模型何时该查记忆。上游最低档也是「工具 + 5 个 skill + viking:// 守卫」,本仓只有裸工具。
- 即便模型想查也查不动:`app/http/services/agent_ai_agentcore.go:2790-2793` 对无显式规则命中的 `mcp__*` 工具一律 `require_approval`,只读 `find` 与 `forget` / `write` 同门同待,审批卡标题泛化(`:2857`);`app/http/services/agent_ai_agentcore_mcp.go:32,142,696-700` 的 128 工具 cap 按 server 键字母序填充,满即丢弃后续全部工具且 Warn 不记名(本机日志 42 次「注入 128(cap 128)」,kicad 单 server 即 122 工具)。
- 性质:recall 为 Phase 2 spec §3 明文推迟(理由「避免与 `<memory>` 双份烧 token」);但被当作替代方案的「工具自助模式」前提从未落地,「先验证工具自助模式价值」这一步实际从未被验证,线上数据已给出否定答案。

### 根因 2 · 写原语用错:`remember` 是「结论存储」,不是「会话 capture」

- 每个成功 run 调一次 MCP `remember`,payload 仅 `[末条 user, 助手可见文本]`(`app/http/services/agent_openviking_capture.go:91-98`);`sessionID` 只进日志;tool 调用与结果、thinking、报错、纠正、同会话前几轮全丢。本机实测典型 run 中位 29 次 tool 调用,发出的文本约占工作内容的四分之一。
- 上游语义:`remember` = 新建一次性会话 `mcp-store-<id>` 并立即 commit,官方 skill 明文「Do not mirror routine conversation into it」。capture 应为:含 tool parts 的完整回合 → `POST /api/v1/sessions/{id}/messages/batch` → 压缩前 / 会话结束 / 阈值才 commit。
- v0.5.5 的 MCP 面(27 个工具)没有任何会话写入 / commit 工具;spec §7.3 所写的「session commit 接口」在 MCP 上不存在。
- 后果:experiences / trajectories / cases 线上 0 条(三前提全不满足:无 ToolPart、`server.agent_evolution.enabled` 默认 False、无 case);已出现会误导编码 agent 的错误偏好(一次性指令「写作时不要调用任何工具」被抽成长期 preference)。

### 根因 3 · 三内核只挂了一个,且是流量最小的一支

- capture 唯一调用点 `app/http/services/agent_ai_agentcore.go:2022`;`app/http/services/agent_ai_run_cli.go:439`(claude CLI)与 `app/http/services/agent_ai_codex_proto.go:1344`(codex)收尾只有 `appendAssistantHistory`。
- provider 缺省 `auto` 的解析顺序为 codex app-server → claude CLI → agentcore 兜底;手机来源约占本机成功 run 的 73%,走 auto,结构上不进 agentcore;Goal 的 provider 白名单无 agentcore。本地 `<memory>` 层同样只挂 agentcore。

### 根因 4 · 「默认开」不等于「在工作」:四个环节全是零信号

- capture 三道门(开关关 / 拨测判死 / 注册表无条目)`return nil` 且零日志(`app/http/services/agent_openviking_capture.go:79-90`);ensure 成功零 Info;仅在 boot / 凭据变化 / 重存卡片三处触发,长驻进程失败后不重试。
- `capture committed` 只代表 HTTP 200,响应体从不解析(`:167`)——上游的「Nothing was committed」与 JSON-RPC error 同样是 200。
- 无条目时拨测复位,integrations 报告永不追加「不可达」Note;卡片只有灰色「未探测 / 未注册」。
- 性质:这套「只 Warn 不阻断」纪律定于 opt-in 时代,2026-11-26 默认翻转后未复审。

### 根因 5 · 真正在工作的本地 `<memory>` 自身有问题,且与 OpenViking 互不相通

- `<memory>` 是当前唯一完整闭环,但设备本地、按项目路径、只服务 agentcore。
- 饥饿环:6000 字符预算(`app/http/services/agent_ai_agentcore_memory.go:35`)下 66 条只有约 20 条进 prompt;注入即 touch,头部恒占,被挤出的 46 条永不 touch、不进去重清单、满员时优先被 LRU 淘汰。
- 抽取结果解析 all-or-nothing:模型把 id 输出成字符串,整批 ops 丢弃且不打 err;prompt 未告知 500 字符上限,超限整条丢。
- spec §12「验收线 2 过后拍板切换」的门控因 litellm spend $0 的定价缺口从未有效通过,无人跟进;「共存期来源优先级」零代码。形成死锁:不接 recall 就关不掉 `<memory>`,不关 `<memory>` 就有理由不接 recall。

### 根因 6 · 默认翻转先于告知 / 删除 / 一致性落地

- 文案「默认开启…你的对话与排查知识会沉淀…跨设备检索共享」(`app/website/src/i18n/zh.js:789`)对应实际 0/3 内核读、1/3 内核写。
- 披露 + 删除批停在未合并分支 `feat/data-privacy-disclosure`;其 purge 仍拨 `APIBaseURL`,原样合并会复刻 404。
- 会话级 MCP 勾选、MCP 全局开关、标题为「记忆」的总开关、readOnly 均只管工具注入,不管 capture;手机端无开关;上云前零脱敏,而本地层有「宁漏勿泄」硬规则。
- BYO 两处:仅在 `~/.claude.json` 自建条目的用户会被注册表接管并上送平台入口,UI 却写「平台未接管」(`app/http/services/agent_openviking.go:187-202` + 注册表同名键胜出);关闭态 cleanup 会零日志删除指向平台默认入口的手工条目(`:285-328`)。


## 4. 能力记分卡

批判者以「一个完整的记忆 harness」为标尺逐区评级(absent / partial / present):

- **多内核全量 capture(三内核写入覆盖)** —— *absent*。capture 只挂 agent_ai_agentcore.go:2022 一处;claude CLI(agent_ai_run_cli.go:439)与 codex(agent_ai_codex_proto.go:1344)收尾仅 appendAssistantHistory。缺省 provider=auto 按 codex→claude→agentcore 解析,phone 来源(本机成功 run 的 73%)与 Goal 回合均不进 agentcore,写入覆盖面≈流量里最小的一支。`(findings: capture-write-2, lifecycle-hooks-3, recall-read-4, tool-surface-4)`
- **轨迹级写入(capture 保留工具轨迹/结果/报错)** —— *absent*。已核实 payload 仅 [{user},{assistant}] 两条纯文本(agent_openviking_capture.go:93-98),无 tool parts/thinking/文件改动/报错;文件头 :11-12 是安全动机的整类丢弃而非 spec §7.3 的「含 turn 行+脱敏」。结果是最贴近 harness 的 experiences/trajectories 在协议层就不可能产出。`(findings: capture-write-3, lifecycle-hooks-4, upstream-reference-3, upstream-reference-4)`
- **会话连续性与稳定会话 ID(commit 时机)** —— *absent*。sessionID 只用于日志,请求体无会话标识;每 run 对 MCP remember 新建一次性 mcp-store-&lt;id> 会话并立即 commit,重试/重跑无幂等键,项目/设备维度不进 payload。上游的 session_history、archive overview、context 模式查询扩展与跨回合去重全部用不上。`(findings: capture-write-4, lifecycle-hooks-5, dual-memory-6, upstream-reference-3)`
- **回合前自动 recall 与会话开始注入** —— *absent*。已核实全仓唯一 openviking-context 引用是 agent_openviking_capture.go:44 的剥离正则(孤儿);三内核 system prompt 均无 OpenViking 片段。spec §3 明文推迟,但 v0.5.5 已内置 search(mode=context,max_tokens,dedup_turns),推迟理由「双份烧 token」从未按现成约束评估。本机 5182 份 Claude Code transcript 中 11-22 后 mcp__openviking__* 调用为 0。`(findings: recall-read-1, recall-read-4, lifecycle-hooks-1, upstream-reference-2, tool-surface-3, dual-memory-1)`
- **工具自助模式配齐(skill 引导/viking:// 守卫/审批不拦只读)** —— *absent*。已核实 agent_ai_agentcore.go:2790-2793 对任何无显式规则的 mcp__* 工具一律 require_approval——find/search 与 forget 同门同待,默认模式下每次查记忆都要点手机;零 prompt/skill 告诉模型何时该查;agentcore 工具表按 server 键字母序装至 128 即丢弃后续(mcp.go:138-142,:696-700),重 MCP 机器上 openviking 读工具结构性到不了模型。连上游最低档「工具+skill+守卫」都未达到。`(findings: recall-read-2, tool-surface-1, tool-surface-2, upstream-reference-6, tool-surface-5)`
- **写入可靠性与成功判定(队列/重试/解析响应体)** —— *partial*。有 60s 超时+recover 的 fire-and-forget 骨架与拨测熔断;但已核实 openvikingRememberPost :162-170 只判 HTTP 200 不读 body(capture.go:139 注释「受理即成功」),JSON-RPC error/result.isError/「Nothing was committed」字符串均为 200;无重试/队列/关停排空。无队列那半是 spec §3 明文接受,body 不解析那半是无记录缺陷。`(findings: capture-write-5, upstream-reference-7, live-data-5, ux-observability-privacy-4)`
- **接线与默认开启的真实可达性(ensure 自愈)** —— *partial*。已核实 EffectiveOpenVikingEnabled nil→true(types.go:1027-1033)。ensure/注册表/拨测代码存在,但三道门(开关/拨测判死/注册表无条目)return nil 零日志(capture.go:79-90),ensure 成功零 Info;自愈仅 boot/authChanged/重存卡片 3 处触发无周期重试。站长机 47 次 404、0 次 committed。`(findings: capture-write-1, lifecycle-hooks-2, dual-memory-2, live-data-6, ux-observability-privacy-2)`
- **经验/流程记忆(从执行中蒸馏可迁移经验)** —— *absent*。线上 memories 仅 entities/events/preferences,experience/cases/trajectories 为 0:三道前提(完整 ToolPart、会话 memory_types 含 experiences、服务端 agent_evolution 默认关)全不满足;失败/被纠正回合(capture-write-6)与工具轨迹(capture-write-3)恰是经验的主要来源,全被整类丢弃。`(findings: upstream-reference-4, live-data-4, capture-write-6)`
- **用户画像与反馈回路(显式信号/纠错/删除)** —— *absent*。线上 profile 为 0;无点赞/点踩/「记错了」入口,OpenViking 层无浏览/纠错/删除面;「删除云端记忆」批在未合并分支 feat/data-privacy-disclosure(其 purgeRemote 仍拨 APIBaseURL,原样合并会复刻 404)。唯一纠错通路是口头让 agent 代调 forget(须过审批门,无任何文案披露)。一次性指令已被抽成长期偏好(live-data-3)。`(findings: ux-observability-privacy-6, live-data-3, ux-observability-privacy-1)`
- **与本地 &lt;memory> 层收敛(来源优先级/切换门控)** —— *partial*。本地层是当前唯一完整闭环(每回合抽取→落盘→&lt;memory> 注入,memory.go:420-453 已核实),spec §12 有带门控的融合计划;但「共存期 prompt 标注来源优先级」与切换零代码,门控(验收线 2)因 litellm spend $0 的定价缺口从未有效通过。同钩子双写、两套互斥抽取策略;6000 预算下 66 条仅 ~20 条进 prompt,富者愈富;string id 整批丢弃。`(findings: capture-write-7, dual-memory-3, dual-memory-4, dual-memory-5, lifecycle-hooks-7, recall-read-5)`
- **上下文预算与工具位管理(压缩衔接/128 上限)** —— *partial*。agentcore 有三路压缩,但 OnCompact 不 capture、压缩后无 session-history 指针,recall 块放置位置未约定;已核实 128 工具 cap 按字母序截断且只打一条笼统 Warn 不记被丢 server,本机日志 42 次「注入 128(cap 128)」;isolated 档永不注入 MCP。`(findings: lifecycle-hooks-6, tool-surface-5, tool-surface-6, recall-read-6, dual-memory-4)`
- **可观测性与任务回执(committed 语义/recall 指标)** —— *partial*。有 10 分钟 /health 拨测、integrations 报告、卡片状态灯;但「capture committed」=HTTP 200(已核实 :167-168),线上 4/12 抽取失败本仓零感知,recall 命中/有用性零指标,聊天面无「记忆」语义提示,ensure 成功零日志导致日志里只有失败噪音。`(findings: ux-observability-privacy-4, capture-write-5, upstream-reference-7, live-data-2, live-data-5)`
- **用户可见、可控与隐私(披露/删除/开关一致性)** —— *partial*。已核实 zh.js:787-811 文案「默认开启…你的对话与排查知识会沉淀…跨设备检索共享」与「连接正常」;「平台托管」徽标无条件渲染。capture 上云前零脱敏(:111-125 仅剥标记/Trim/截断),会话级 MCP 勾选/全局 MCP 开关/「记忆」总开关/readOnly 均拦不住上送,手机端无开关,无删除通道,全部用户文档零提及。`(findings: ux-observability-privacy-1, ux-observability-privacy-3, ux-observability-privacy-5, ux-observability-privacy-7, dual-memory-7)`
- **数据面实际内容与检索质量** —— *partial*。服务端上线 20 天,13 会话/14 消息/26KB 全为人工冒烟与运维手记,真实编码会话 0;读侧 CallToolRequest 抽样 0;EnableSparse:false 使检索只剩 dense(bge-small-zh)+standard 分词,骨架文件占用户树 61%。库是空的且没有在累积,任何读侧优化当前都是空转。`(findings: live-data-1, live-data-2, live-data-3, live-data-7)`

批判者给出的 harness 定义:agent harness 层面的记忆系统,是宿主在固定生命周期事件上确定性执行的闭环——capture(把含工具轨迹的完整回合写入稳定会话)→ commit(在压缩/结束/阈值时提交抽取)→ recall+inject(回合前把相关记忆取回并注入上下文,带 session_id、预算与去重)→ compact(压缩后给模型可查的原文指针),「无论模型是否自愿」都会发生;OpenViking 只是这个闭环所需的存储/检索/抽取底座(context database),接上它只等于有了底座,harness 本体是宿主自己跑的那段确定性代码。

## 5. 上游参照基线

上游把集成分三档;「仅 MCP 直连」在 `docs/en/agent-integrations/16-capability-reference.md:17` 的原文是:「Tools only. … There is no automatic recall or capture.」本仓现状落在该档。下面是调研并经逐行复核的参照清单(OV@main = `1ba89eaf`,OV@v0.5.5 = 线上部署 tag):


1. [A·harness 定义] harness=模型之外的全部确定性代码与配置:系统提示、工具/技能/MCP 及其描述、编排逻辑、以及「Hooks/Middleware for deterministic execution (compaction, continuation, lint checks)」(LangChain, https://www.langchain.com/blog/the-anatomy-of-an-agent-harness :「Agent = Model + Harness」「A harness is every piece of code, configuration, and execution logic that isn't the model itself.」);OpenAI 称之为「the core agent loop that orchestrates the interaction between the user, the model, and the tools」,并负责 thread 的创建/恢复/归档与事件历史持久化、上下文压缩(https://openai.com/index/unlocking-the-codex-harness);Anthropic 指出长跑 agent 的关键是跨上下文窗口留下工件(https://www.anthropic.com/engineering/effective-harnesses-for-long-running-agents)。落到记忆上,harness 的职责是在固定生命周期事件上确定性执行 capture(存)→ recall+inject(取并注入)→ compact(压缩续接),「apply regardless of what Claude decides to do」(https://code.claude.com/docs/en/memory)。OpenViking 的自我定位是「context database」(README.md:42-44):存储/检索/抽取底座 + 参照实现;接了它只等于有了底座,闭环要由宿主自己跑。
2. [A·术语对齐] 任务提示里的 episodic/entity/experience/procedural/resource 不是上游术语。上游内建记忆类型为 profile、preferences、entities、events、cases、trajectories、experiences(docs/en/concepts/02-context-types.md:85-93)。本人归纳的对应关系(非上游原文):episodic≈events+会话档案(sessions/&lt;id>/history/archive_NNN);entity≈entities;experience≈experiences;procedural≈skills(+trajectories);resource 是与 memory 并列的 Context Type 而非记忆子类。上游没有名为 session_commit 的工具(见 C)。
3. [B-0·前置:传输/身份/会话ID] 参照实现同时用两条腿——MCP(仅供模型自愿调工具,经 servers/mcp-proxy.mjs 透传服务端 /mcp)与 REST(hooks 用,Authorization: Bearer)。会话 ID=前缀+宿主会话 ID(cc- Claude Code、cx- Codex,16-capability-reference.md:532),子 agent 为 cc-&lt;id>__subagent-&lt;agent_id>;记忆按仓库 origin 派生的 workspace peer 归档(请求头 X-OpenViking-Actor-Peer,:576)。流程阶段固定为 start/prompt/turnEnd/compactSoon/end/compacted/toolCall/toolResult(lib/flow/host.d.mts:8-24),宿主模块只描述事件、不含规则。
4. [B-1·SessionStart] (source=startup/clear/resume/compact;v0.5.5 脚本 session-start.mjs,main 为 lib/flow/start.mjs)读:先回放离线队列 ~/.openviking/pending;读 profile.md、preferences/ 与 entities/ 列表(lib/profile-inject.mjs);GET /api/v1/skills 取技能目录;resume/compact 且 resumeArchiveInject 开(默认关)时 GET /api/v1/sessions/{id}/context?token_budget=N 取 latest_archive_overview。写:只写本地 hook-state(会话锁、profileHash),不写 OpenViking 会话。注入 payload:hookSpecificOutput.additionalContext = &lt;openviking-context source=session-start>,内含 &lt;user-profile uri=viking://user/&lt;space>/memories/profile.md>…&lt;/user-profile>、&lt;available-memories>…&lt;/available-memories>、&lt;available-skills>…&lt;/available-skills>;预算 profileTokenBudget 10000 tok、skillCatalogTokenBudget 1200 tok、Claude Code 整块 ≤9500 bytes;compact/resume 后另加 &lt;openviking-context source=session-history> 指针块(教模型用 session_history 的 search/read/overview 查原文)。幂等:2000ms 内重复 start 只发一次,resume 时 profile 未变不重发。
5. [B-2·UserPromptSubmit] (lib/flow/prompt.mjs + recall-core.mjs)读:POST /api/v1/search/search,body {query:&lt;用户 prompt>, mode:context, purpose:coding, score_threshold:0.35, session_id, query_expansion:auto, dedup_turns:5, 可选 quotas/max_tokens/rewrite};不可用降级 POST /api/v1/search/recall,再降级对 viking://~/memories 与 viking://~/skills 逐源 find 后本地排序。预算:默认 max_tokens 1600、recallTokenBudget 2000、recallLimit 10、minQueryLength 3;coding 配额权重 events1/entities2/preferences1/experiences1/resources3/skills2;Claude Code 该事件总预算 20s。注入 payload:&lt;openviking-context>Relevant context from OpenViking. It is this user's own saved history…(每条带 viking:// URI)&lt;/openviking-context> 经 additionalContext 随 prompt 下发。写:不写 OpenViking,只更新 hook-state(去重键为 eventId 或 500ms 内同文本)。
6. [B-3·PreToolUse] (Read|Glob|Grep|Edit|Write|Bash → stage toolCall,lib/flow/tool.mjs + uri-guard.mjs)纯 payload 函数,不读配置不联网。文件工具路径为 viking:// → 输出 permissionDecision:deny 并提示改用 OpenViking 工具;shell 命令含 viking:// → 放行并附 notice;session_history 调用未带 session 时用 {input:{…, session:&lt;本会话 OV id>}} 补默认值(需 server ≥0.5.7)。
7. [B-4·PostToolUse(Read)] (skill-experience.mjs,默认关)仅当读到的是 skills 目录下的 SKILL.md 时,查 experiences 并以 additionalContext 注入一小块相关经验。
8. [B-5·Stop] (→ stage turnEnd,lib/flow/capture.mjs)读:transcript_path 指向的 JSONL,自游标起增量解码 user/assistant/tool_use/tool_result。写:POST /api/v1/sessions/{id}/messages/batch(≤100 条,会话不存在则隐式创建;404/405 回落逐条 /messages),每条 {role:user|assistant, parts:[{type:text, text} | {type:tool, tool_id, tool_name, tool_status:running|completed|error, tool_input, tool_output}], turn_id?, created_at?, peer_id?}。清洗:剥 &lt;openviking-context …>、&lt;relevant-memor(y|ies)>、&lt;\system-reminder>、digest 块、元数据 fence;丢弃 ack/斜杠命令/过短文本;单条文本上限 captureMaxLength 24000 字,tool 输出上限 1,000,000 字(服务端 >20000 字外置为 tool_output_ref)。提交:Stop 本身不 commit;v0.5.5 在 pending_tokens ≥ commitTokenThreshold(默认 20000)时 POST /api/v1/sessions/{id}/commit {keep_recent_count:0},main 改为首次写入后 PATCH /api/v1/sessions/{id}/config 设 auto_commit_policy。失败:网络错/408/429/5xx/「2xx 但非服务端答案」入盘队列,游标不前进;其它 4xx 不重试;每会话文件锁。
9. [B-6·PreCompact] (→ stage compactSoon)必须同步完成(不 detach),先 capture(最后一条 assistant 可留待下次)再 POST /api/v1/sessions/{id}/commit {keep_recent_count:0}(autoCommitOnCompact 默认开)。commit 两阶段:响应含 task_id 与 archive_uri 只代表 Phase 1 归档完成。v0.5.5 脚本 pre-compact.mjs 仅 commit。
10. [B-7·SessionEnd] (→ stage end,可 detach 到独立进程组)capture 余量 + commit;服务端不可达且属可重试错误时把 commit 入队。v0.5.5 脚本 session-end.mjs 同。
11. [B-8·SubagentStart/SubagentStop] v0.5.5 两个都注册——Start 只落状态文件(派生子会话 ID),Stop 读 agent_transcript_path 把子 agent 全量转录写入独立会话 cc-&lt;id>__subagent-&lt;agent_id> 并立即 commit(游标记录已捕获轮数)。main 移除 Start(hosts/claude-code/host.mjs:141-143:子 agent 内部 hook 不触发,Stop 是唯一能看到它的事件),Stop→stage end + child。skipSubagentSessions 可整体关闭。
12. [B-9·会话间(服务端,无客户端事件)] auto-commit policy 触发提交——main 默认 pending_token_threshold 100000、idle_timeout_seconds 1800(idle 需服务端 memory.session_auto_commit.enabled=true,默认 False);策略字段见 docs/en/api/05-sessions.md:53-57。commit Phase 2 后台:SessionCompressorV3 → ExtractLoop → MemoryUpdater,产出 archive 的 .abstract.md/.overview.md/memory_diff.json/.done。working-memory 摘要(供压缩/恢复后回灌的 archive overview)自 0.5.0 起默认关,需 memory_policy.working_memory.enabled 或 commit 时 enable_working_memory=true(docs/en/guides/working-memory-default-off.md)。
13. [B-10·容错与可观测] 每个事件自行兜底,主流程不因 OpenViking 失败中断(main 已无 /health 预检,v0.5.5 auto-recall.mjs:116 有);单请求 15s 超时、事件级总预算;写成功要求 JSON 体(requireJsonBody);每次 recall 写 ~/.openviking/last-recall.json(latency/count/reason/tokens),每次 capture 写 last-capture.json(sent/queued/failed/pending_tokens/committed),日志 ~/.openviking/logs/cc-hooks.log;随附 ov-memory-doctor、状态栏、/openviking-memory:ov、Source cards。
14. [B-11·OpenClaw(非 Claude harness)对照] examples/openclaw-plugin:插件占据 contextEngine 槽位。before_prompt_build → 每个用户回合 recall 一次,返回 {prependContext:&lt;openviking-context>…}(宿主冻结进该回合以保 prompt cache;plugin/openviking-prompt-recall-hook.ts:49-88)。assemble → getSessionContext(tokenBudget) 组成 [Session History Summary]+活跃消息,systemPromptAddition 带档案指南与 profile。afterTurn/commitTurn → 把新回合(含 tool parts:tool_id/tool_name/tool_input/tool_output/tool_status)写入 OV 会话(services/context-lifecycle-service.ts:1025-1055);pending_tokens ≥ tokenBudget×0.5(128000×0.5)即 commit(wait:false, keepRecentCount 10)。before_reset → commit;compact() → commit(wait:true, retention 0)后用 archive overview 充当摘要(ownsCompaction:true)。session_end 不 commit,无离线队列。
15. [B-12·OpenViking Gateway 对照(beta,零客户端改造)] docs/en/guides/15-gateway.md:模型 API 代理,支持 Anthropic Messages/OpenAI Chat Completions/Responses。每条新 user message → 检索并把 &lt;openviking-context source=gateway-recall> 追加到该消息末尾(等待 ≤2s,之后逐字节回放以保缓存);新会话 → &lt;openviking-context source=gateway-session-start>(soul.md + profile + 记忆/技能目录,4000 tok);回合结束 → 保存到 gateway-… 会话(含客户端 tool 调用与结果),按 100k tokens / idle 1800s 提交;90% 上下文窗口时由同一模型写摘要压缩。局限:看不到工作目录(项目隔离要靠不同 key/用户)、OpenViking 工具调用绕过客户端审批、请求中出现插件注入块或 X-OpenViking-Plugin 头即让位。适用:「the client has no OpenViking plugin … or your own app that calls a model API」。
16. [B-13·Claude Code 自身 harness 对照(非 OpenViking)] https://code.claude.com/docs/en/memory 与 /hooks:每个会话从空上下文开始;CLAUDE.md 每会话加载;auto memory 的 MEMORY.md 索引(前 200 行/25KB)会话开始即加载——确定性注入而非模型自愿,主题文件按需读;记忆分 user/feedback/project/reference 四类,「Claude doesn't save something every session」;hooks 在固定生命周期事件执行,「apply regardless of what Claude decides to do」;压缩后 SessionStart(source=compact)重载指令文件。
17. [B-14·映射到本产品(建议路线,非上游结论)] agentcore=进程内内核,对应上游「Host SDK callbacks run inside the host's process」形态(18-plugin-development.md:68):自带 host 模块把 run 生命周期事件映射为 start/prompt/turnEnd/compactSoon/end 并调用同一流程;Go 侧等价实现=REST 或官方 Go SDK sdk/go 的 BatchAddMessages/CommitSession/UpdateSessionConfig/GetSessionContext/SearchContext(v0.5.5 已具备)。claude CLI 内核=可依赖用户自装官方插件(需共存检测,避免双注入),否则同样由宿主收尾点补写;codex 内核=官方 codex 插件或宿主补写。三条硬规则(16-capability-reference.md:741-743):recall 用 context 模式并带 session_id+dedup_turns;适配器超时不得截断整体 deadline;关停时 commit 或给会话配 auto-commit policy。
18. [C·服务端工具分组] 以 openviking/server/mcp_endpoint.py 的 @mcp.tool 为准:v0.5.5=27、v0.5.6=27、v0.5.7=28(新增 session_history)、main=28。分组(★=仅 ≥0.5.7):检索/浏览 9——find、search、rule_search、read、download、list(函数名 ls)、tree、grep、glob;会话历史 1★——session_history;写 5——remember、write、edit、add_resource、add_skill;删 1——forget;隐私 3——privacy_tree、privacy_resolve、privacy_upsert;外部 MCP 2——find_mcp_tools、invoke_mcp_tool;监听 2——list_watches、cancel_watch;账号/ACL 4——list_users、list_groups、get_acl、set_acl;状态 1——health。要点:find=无会话上下文的快搜;search 可带 session_id 做意图分析;write/edit 只能写 viking://resources、viking://user、viking://agent 下且限定扩展名;MCP 面没有会话写入/commit/读会话上下文的工具——这部分只有 REST /api/v1/sessions/… 或 SDK。
19. [C·remember 与会话 commit 的区别] remember:入参 messages[{role:user|assistant, content}],服务端每次新建一次性会话 mcp-store-&lt;12位hex> 并立即 commit,返回后台抽取 task_id;设计用途是用户明确要求记住的事实/偏好/决定。会话 capture+commit:宿主把完整回合(含 tool parts)持续写入稳定会话,在压缩前/会话结束/阈值时 POST /api/v1/sessions/{id}/commit;一次 commit 对应一个抽取任务;额外获得 session_history、archive overview、context 模式的查询扩展与跨回合去重账本(后两者要求会话里已有消息)。上游 skill 明言日常对话不进 remember,因为「anything discussed at length will be extracted anyway」。
20. [D·记忆类型与所需输入] 类型→默认位置→产出前提:profile→~/memories/profile.md;preferences→~/memories/preferences/;entities→~/memories/entities/;events→~/memories/events/YYYY/MM/DD/(带时间范围)——以上四类只需会话 commit + memory.extraction_enabled;cases→~/memories/cases/——需要任务型对话且 V3 首轮抽出 ≥1 个 case;trajectories→~/memories/trajectories/ 与 experiences→~/memories/experiences/——需要 case + 会话 memory_types 含 experiences(自动带上 cases/trajectories)+ 服务端 server.agent_evolution.enabled(默认 False)+ 完整 ToolPart(experience 的「被读取/被应用」统计依赖提交的会话里保留 read 调用的 ToolPart,自动注入不算);soul.md=静态指令不抽取;Resource/Skill 是并列的 Context Type,经 add_resource/add_skill 进入。一次只含 2 条纯文本的 remember 通常只够出 entities/events。
21. [D·L0/L1/L2 分层] docs/en/concepts/03-context-layers.md:7-12:L0=.abstract.md(目录级摘要,默认 256 字符,供向量检索与粗筛);L1=.overview.md(目录概览,默认 4000 字符,供 rerank 与决定是否读 L2);L2=原文按需加载。会话同样有 .abstract.md/.overview.md,归档在 sessions/&lt;id>/history/archive_NNN/。读取范式=先 L0/L1 定位、再 read L2——这正是自动 recall(给摘要与 URI)+ 模型按需 read 的分工。
22. [查不到/不存在的] ① 上游仓库与文档中没有「seek 工作流」,全树仅命中 DeepSeek Harness(DSH)。② 没有 session_commit 这个 MCP 工具。③ v0.5.5 没有 session_history。④ 以上行号:main 基于 commit 1ba89eaff71753cd426191c6e81bc3c2e20fd0b2,v0.5.5 基于 tag v0.5.5;上游迭代快,以引用时的仓库内容为准。

## 6. 认知模型需要纠正的点

- 「有了 OpenViking 就算实现了 harness」——错在层次:OpenViking 是 context database(存储/检索/抽取底座),harness 的记忆系统是宿主自己跑的确定性闭环 capture→commit→recall+inject→compact。上游把「仅 MCP 直连/工具自助」明确定义为没有自动 recall 与 capture 的最低档,我们连该档都未配齐(无 skill、无守卫、审批拦只读、128 cap 挤出)。
- 「它是存放历史记忆的地方」——当前它连「存放」都没做到:三内核只有 agentcore 一个成功收尾点写,claude CLI/codex/Goal/phone 路线零写入;每个 run 是两条纯文本的 remember,工具轨迹、报错、纠正、文件改动全丢;站长自己的机器自默认开以来 0 次写入,服务端上线 20 天 0 条真实会话。
- 「存了就能用」——存与用是两条独立的路径,我们只接了存的那一半:三内核都没有回合前自动 recall,system prompt 里没有 OpenViking 片段,没有一句话告诉模型何时该查;模型在真实工作中自发 recall 的次数是 0。记忆能否被用上不取决于库里有多少,而取决于宿主是否在固定事件上把它注入上下文。
- 「默认开启 = 已生效」——默认开只是 nil→true(types.go:1027-1033);它后面还有注册表接线、拨测、HTTP 200 三道静默门,任一失败都 return nil 零日志。卡片显示「已开启/连接正常」与「记忆正在沉淀」之间没有因果关系,需要分开看。
- 「capture committed = 记忆落地」——该日志只代表 HTTP 200 受理;响应体从不解析,JSON-RPC error、isError、上游的「Nothing was committed」都是 200;后台抽取另有 31% 失败率本仓零感知。受理、抽取、可检索是三个不同阶段,目前只有第一个阶段有信号,且是假的。
- 「关掉开关就不上传」——会话级 MCP 勾选、MCP 全局开关、名为「记忆」的总开关、readOnly 挡位都只管工具注入,不管宿主侧 capture;唯一闸门是 OpenViking 卡的开关,而手机端连这个开关都没有。
- 「OpenViking 会替代本地 &lt;memory>」——spec §12 写的是「验收线 2 过后拍板切换」,但该验收因定价缺口从未有效通过;现状是两层双写、策略互斥、互不引用,真正每回合自动生效的只有设备本地的 &lt;memory>,而它在 66 条规模下已只装得下约 20 条。
- 「验证过 find 质量 9/10 = 验证了价值」——dogfood 验的是人手调 find 对人工策展文档库的检索质量,既没验「模型会不会自发查」(线上答案为 0),也没验 capture→recall 闭环;spec 把「先验证工具自助模式价值」当延期前提,这一步实际从未被验证。
- 「spec 说与官方插件 9-hook 一一对应」——实际只落地了 Stop/SessionEnd 的 agentcore 宿主旁路,且走的是 remember 而非会话 commit;上游 hooks.json 为 8 个事件,PreCompact/SessionEnd 提交、SessionStart/UserPromptSubmit 注入、SubagentStop、PreToolUse 守卫全部没有对应物。
- 「回合前 recall 要等上游/会很贵」——部署的 v0.5.5 已有 search(mode=context):token 预算、purpose=coding、dedup_turns 跨回合去重,且 stateless HTTP 允许像现有 capture 一样无握手直调;缺的是宿主侧约 50 行调用+注入,不是上游能力。走宿主侧 HTTP 注入还能绕开审批门与 128 工具 cap,三内核全档位一致。
- 「remember 是 capture 接口」——spec 写的是「session commit 接口」,而 MCP 面根本没有会话写入/commit 工具;remember 是一次性会话的结论存储。要拿到 experiences/trajectories、session_history、archive overview、跨回合去重,必须换成 REST(/api/v1/sessions/…)或官方 Go SDK 的 BatchAddMessages+CommitSession,并在压缩/结束/阈值时提交。
- 「升级 = 调参」——按上游成本表,升级起点是把集成升档:agentcore 对应「Host SDK callbacks run inside the host's process」形态(自带 host 模块映射生命周期事件),claude/codex 可走宿主收尾点补写或 Log ingestion 离线导入(官方范式,不依赖插件);Gateway 路线对站长自用 Claude 订阅场景有硬约束(订阅登录不可用)。

## 7. 全量 findings(按维度,经对抗核查)

每条含核查结论:核查确认 / 核查修正(论断已替换为修正后版本)/ 明文推迟 / ⚠️ 未经独立核查。


### 7.1 写路径(capture)

**已核实的现状事实**

1. 唯一自动写入口:openvikingCaptureAsync 全仓只有 1 个调用点 app/http/services/agent_ai_agentcore.go:2022(进程内 agentcore 成功收尾分支,与 agentCoreMemoryExtractAsync :2017 相邻);实现位于 app/http/services/agent_openviking_capture.go:62-171。全仓 Go/TS/Vue/sh/py 及 hooks/插件 grep:'remember'/'session_commit' 的生产者仅此一处;PhoneServer 只有 credential/purge 两条路由(AliangPhoneServer/server/src/modules/openviking/credentialRoutes.ts、purgeRoutes.ts),无服务端会话写入;~/.claude/settings.json 的 5 个 hook(cc-hook + gstack)与仓库 .claude/ 均无 openviking 写入方。模型自愿调 mcp__openviking__remember 是唯一「其它写入方」,仅在已注册设备上可能发生,无法量化。
2. 三内核收尾点对比(原文):(a) agentcore — app/http/services/agent_ai_agentcore.go:2003-2023,`if m.agentAIRunSideEffectsAllowed(run.sessionID, run.runSeq, run.guard) { m.appendAssistantHistory(...)`(:2004)…`m.agentCoreMemoryExtractAsync(run.projectPath, agentCoreModel(run), run.effort, agentCoreLastUserText(messages), assistantOutput)`(:2017)…`openvikingCaptureAsync(run.sessionID, agentCoreLastUserText(messages), assistantOutput)`(:2022);(b) claude CLI — app/http/services/agent_ai_run_cli.go:439 `m.appendAssistantHistory(run.sessionID, run.runSeq, run.messageID, assistantOutput)` 之后直接进 done 帧,无任何记忆写入;(c) codex — app/http/services/agent_ai_codex_proto.go:1344 同样只有 appendAssistantHistory。
3. 内核分流决定谁有资格被 capture:app/http/services/agent_ai_run_state.go:261-288 先判 agentAIUseCodexAppServer(provider 为 codex 或 auto),再判 agentAIUseAgentCoreForRun,否则走 claude/opencode CLI;agent_ai_codex_proto.go:31-33 内核只认显式 'agentcore',:53-61 auto 仅在一个外部 CLI 都没有时兜底,:73-78 goal 回合一律排除;agent_execution_guard.go:584-588 provider 缺省为 'auto'。仪表盘聊天入口显式 provider: 'agentcore'(app/website/src/components/DashboardPage.vue:154,377);Goal 协议固定 provider: 'codex'(AliangPhoneServer/server/src/modules/goal/protocol.ts:76)。
4. payload 精确字段:agent_openviking_capture.go:91-97 只组两条 {role:'user'|'assistant', content:&lt;string>};:140-148 请求体 = {jsonrpc:'2.0', id:1, method:'tools/call', params:{name:'remember', arguments:{messages:[...]}}}。除此之外没有任何字段:sessionID 形参只出现在日志格式串(:66,:72,:104),不进请求体;无 session_id、project path、时间戳、设备/用户标识、tool 调用与结果。用的是 MCP remember(messages only),未用 session_commit。
5. user 侧内容 = 触发本轮 run 的最后一条 user 纯文本(agent_ai_agentcore_memory.go:814-832 agentCoreLastUserText;快照在 agent_ai_agentcore.go:1561 起跑时取,不含中途 steer);有附件时该文本尾部被拼入 'Attachments available for this request:\n- &lt;name>: &lt;本地路径>' 清单与内联文本附件(agent_ai_agentcore.go:795-802 → app/http/services/agent_ai_tool.go:380-395)。同会话此前各轮、system/&lt;memory> 块、initial_context 均不发。
6. assistant 侧内容 = 本 run 全部 'assistant' 通道文本 delta 的顺序拼接(agent_ai_stream.go:257,274 → emitAIDelta :1401-1425 的 capture(text));thinking 走独立 ai.thinking 帧不经 capture(:1086-1100);tool_use/tool_result/文件改动/命令输出不进 capture。openvikingCaptureContent(agent_openviking_capture.go:111-125)只做三件事:剥 &lt;openviking-context> 块(正则 :44;全仓无生成方,仅测试引用,属孤儿防御)、TrimSpace、按 32K rune 截断并加 '…[截断]'(:40);不剥 ```aliang-options 围栏(agent_ai_options.go:86;agent_ai_agentcore.go:2031 的 extractAgentAIOptionBlocks(assistantOutput) 证明围栏就在被上传的同一字符串里)。
7. 本机 transcript 实测(~/.aliang/ai-sessions/*.jsonl,56 文件/46 session,2026-10-27→2026-12-05):成功 run 129 个、error 62、stopped 6;每个成功 run 中位 29 次 tool 调用、24 个 LLM turn;助手可见文本中位 2919 字符(=实际发出量),tool summary 中位 5697(均值 16639)字符未发;118/129 为带工具调用的 agentic run;用户消息中位 22 字符。即典型 run 发出的文本量约占(助手文本+工具摘要)的四分之一,工具结果与 thinking 全丢。
8. 触发门与失败语义:agent_openviking_capture.go:79-90 三道门 —— EffectiveOpenVikingEnabled() 为假、OpenVikingProbeConsecutiveFails() >= 3、注册表无 openviking 条目 —— 全部 `return nil` 且零日志;detached goroutine + 60s 超时(:37,:62-75),失败只 Warn;openvikingRememberPost(:139-171)只判 `resp.StatusCode != http.StatusOK`,响应体从不读取,随后无条件记 'openviking: capture committed'(:104);该文件 grep retry|queue|dedup|backoff|outbox 零命中;每个成功 run 独立发一次,无去重键;单测桩恒回 200(agent_openviking_capture_test.go:53-70),openvikingCaptureAsync 无覆盖测试(codegraph blast radius 标注 no covering tests)。
9. 本机(dogfood 机)当前状态(2026-12-06 只读实测):GET http://127.0.0.1:56433/api/agent/openviking/status → {enabled:true, mode:'managed', endpoint:'https://openviking.aliang.xin/mcp', registered:false, probe_healthy:false, probe_fails:0, byo_detected:false};~/.aliang/mcp.json 不存在;~/.claude.json 顶层 mcpServers 共 15 项无 openviking;device_list 报本机 agent=1.1.150-local;进程 pid 94069 自 2026-12-03 18:40:08 起未重启,二进制(alianggate-background/scripts/build-pkg/payload/Applications/Aliang.app/Contents/MacOS/aliang)mtime 12-03 18:39,早于 agent_openviking.go:101-109 注释所载 2026-12-04 的 AgentBaseURL 修复;自愈只在 boot(app/agentruntime/server.go:109)与 authChanged(app/http/services/agent_service.go:1036-1043)两个时机触发,无周期重试。
10. 本机日志实证(~/.aliang/logs/aliang_core-*.log.gz + aliang_core.log,以及 ~/.aliang/agent/agent.log{,.1,.2,.3},覆盖 2026-11-19→12-06):'openviking: startup heal failed … managed 铸 key 未就绪:跳过本 boot: credential endpoint status 404' 共 47 次(首 2026/11/27 21:30:53,末 2026/12/03 18:40:40,两族日志为同一批事件);'openviking: capture committed' 0 次;'openviking: capture failed' 0 次;openviking 相关的其余行只有 2026-11-20 的 3 行 approval-hook(mcp__openviking__find,手工注册期)。同期 agentcore 内核确在重度使用:'[agentcore] turn usage …' 1057 行,'agentcore-mcp:' 行按日 11/28=33、11/29=128、11/30=32、12/04=146、12/05=127;journal 里 2026-11-26(默认开)以来 18 个成功 run、当前进程启动(12-03 18:40 本地)以来 13 个成功 run(4 个 session)。
11. 其它在线设备只读抽查(peer_exec grep 各自 agent 日志,2026-12-06):LQ(Windows,1.1.181-local)— mcp.json 于 12/05 13:37:51 才写入;heal 失败 26 次(首 2026/12/02 03:24:43,末 2026/12/05 13:37:47,末次已是 status 401);probe unreachable/recovered 各 2 行(12/05 17:17/17:27);committed=0、failed=0;journal 9 个成功 run 全在 2026-12-03(注册前)。liang(Windows,1.1.212-pt-local)— mcp.json 12/04 16:02:57;heal 失败 26 次(2026/11/28 18:48:27→2026/12/05 10:35:52,末次 401,即注册之后普通 boot 仍在失败);committed=0;3 个成功 run 全在 11 月。liang-dev(Linux,1.1.231-local)— mcp.json 12/04 14:07;heal 失败 70 次(末 2026/11/28 01:35:27,404);committed=1,即 '2026/12/06 01:41:02 … openviking: capture committed session=local-mxb60w5o9kgh3r msgs=2',对应 journal(/home/liang/.aliang/ai-sessions/local-mxb60w5o9kgh3r.jsonl)为 dashboard 来源、单 run、0 条 tool 记录、助手文本 8263 字符。合计:四台在线设备全部留存日志里自动 capture 成功 1 次。
12. 观测面现状:OpenVikingStatus(agent_openviking.go:342-358)只输出 enabled/mode/endpoint/registered/probe_healthy/probe_fails/byo_detected,不含「上次自愈失败原因」;integrations 报告只在 ProbeFails>=3 或 ByoDetected 时追加 Notes(agent_integrations.go:116-127),而注册表无条目时 openvikingProbeTick 直接把计数复位(agent_openviking_capture.go:219-224),「不可达」Note 永远不会出现;设置卡在 enabled+未注册态渲染灰色「未探测」与「未注册」(app/website/src/components/settings/agent/OpenVikingSettings.vue:80,139-148;i18n zh.js:803,807)。UI 文案为「默认开启(托管模式):你的对话与排查知识会沉淀到 OpenViking 账户,跨设备检索共享」(app/website/src/i18n/zh.js:789)。
13. 设计 vs 实现:docs/superpowers/specs/2026-11-17-openviking-integration-phase2.md:95-101 §7.3 写明挂点仅在 agentcore、「数据源:~/.aliang/ai-sessions/&lt;sessionID>.jsonl 的 msg/turn 行(现成 transcript)」、「上传:OpenViking session commit 接口」;实际实现是 messages-only remember。:15 自称「与官方 Claude Code 插件 9-hook 生命周期一一对应」(实际 hook 数为 0);:21 把「回合前自动 recall 注入」、:24 把「离线 capture 队列」列为非目标;:35 触发「仅成功回合」;§11.2 验收项「capture:成功会话后服务端 sessions 出现记录」(:162)与「两设备同账号:一端 remember,另一端 find 命中」(:159)均未勾选。dogfood 证据 docs/superpowers/specs/2026-11-20-openviking-dogfood-evidence.md 的 9/10 命中是对 16 份手工灌入 viking://resources/docs/aliang-ops/ 的文档做检索,不涉及自动 capture。TODOS.md:196-210 的 OpenViking 遗留项(卸载语义、AGPL、PS env、vitest、UI 消费、探针清理、spend)不含任何 capture 缺口。
14. 服务端侧只读观察:k8s nursor/openviking(pod openviking-6959dd4447-chfg8,镜像 register.liang.home/library/openviking:v0.5.5-embed3)2026-12-06T03:32–03:45Z 的日志里,真实 MCP 客户端(来源 100.64.1.103,疑为入口代理,推测)每个会话都是 POST /mcp 400 → POST 200(initialize)→ GET /mcp 200(SSE,15-30s)→ POST 202(initialized)→ POST 200(ListToolsRequest),该窗口内 0 个 CallToolRequest;我方 capture 是不带 initialize 的裸 POST tools/call。站长 2026-11-20 的审计备忘(~/.claude/projects/-Users-mac-MyProgram-GoProgram-nursor-alianggate/memory/openviking-audit-20261120-sparse-verdict.md)已坐实「remember 受理即返成功…retry 1/2 后任务静默消亡…无任务状态查询面=调用方全盲」;修复批备忘(openviking-fix-batch-20261120.md)写明放大器仍在、「上游任务状态面缺失是结构性缺口」。
15. 本地记忆层现状:agent_ai_agentcore_memory.go:753-810 每个成功回合用 LLM 抽取 ≤500 字符事实(四类:项目约定/用户偏好/环境事实/踩坑教训,:723-728),按 project path 落 ~/.aliang/memory/&lt;slug>.json,注入 system prompt 的 &lt;memory> 块(预算 6000 字符,:35);本机 4 个项目文件共 105 条(alianggate 66 条)。该层同样只挂在 agentcore 收尾点,且与 OpenViking 之间无任何代码通路。

**核查者对事实的更正**

- Goal provider 引用有误:「Goal 协议固定 provider: 'codex'(AliangPhoneServer/server/src/modules/goal/protocol.ts:76)」不成立。protocol.ts:76 位于 `driver==='hybrid' && provider==='codex'` 条件分支内的 native_goal 块;实际下发为 protocol.ts:54 `provider: input.goal.provider`,白名单 types.ts:3 `GoalProvider = 'codex' | 'claudecode' | 'opencode'`,默认 runtime.ts:368 `normalizeGoalProvider(spec.provider ?? 'claudecode')`。结论(Goal 不走 agentcore)仍成立,依据是 agentcore 不在白名单且 agentAIUseAgentCoreForRun 排除 goal。
- 自愈触发点不是 2 处而是 3 处:除 app/agentruntime/server.go:109(boot)与 app/http/services/agent_service.go:1043(authChanged)外,设置卡保存经 app/http/handlers/agent_handler.go:1075 `ApplyOpenVikingNow()` → agent_openviking.go:362 触发(UI 侧 OpenVikingSettings.vue:219)。无周期重试的判断成立;「进程不重启就永远不补」应为「不重启且不重存卡片就不补」。
- LQ/liang「注册之后普通 boot 仍在失败(401)」是设计内行为,不是修复无效:boot 时刻转发凭据槽为空(agent_openviking.go:120-124 注释「boot 时刻转发槽尚空(owner 就绪后才推送),只读转发槽=首装/首登周期铸 key 必 401」;agent_service.go:1038-1042 注释),随后 authChanged 补跑静默成功——EnsureOpenVikingMatchesConfig 只在失败时 Warn、成功零日志(agent_openviking.go:49-55;全文件仅 5 处 Warn 无 Info)。两台设备 mcp.json 存在即已注册。
- liang-dev 末次 heal 失败时间有误:finding 写「末 2026/11/28 01:35:27,404」,那是 ~/.aliang/agent/agent.log 族的末行(该族 11/28 后停写);活跃的 ~/.aliang/logs/ core 族末次为 2026/12/04 04:46:42 status 404(共 66 条;加 agent 族 4 条 = finder 的 70)。liang-dev 版本 device_list 报 1.1.232-local(finder 写 1.1.231)。
- heal 失败计数口径:LQ/liang 在 agent.log 族分别为 13/15 条,finder 报 26/26 疑为两族日志相加;liang-dev 70=66+4 同理。不影响结论。
- 「openviking: startup heal failed … 两族日志为同一批事件」与「2026-11-20 的 3 行 approval-hook」属实,但须补注:macOS 自带 zcat 不认 .gz 后缀会静默失败,core 族须用 `gunzip -c`(本次复核首次用 zcat 得到假 0)。
- spec :15 原文为「宿主层实现,与官方 Claude Code 插件 9-hook 生命周期一一对应」,spec 本意不是装 hook;「实际 hook 数为 0」属实但属修辞,真正落差是生命周期覆盖面(官方 9 点 vs 实现 1 点 2 条消息)。
- finding-3 deferral_note「代码注释…里都找不到这次缩水的理由」不实:agent_openviking_capture.go:11-12 文件头明写「转录只取用户消息与助手正文:tool/approval/end 记录(env/headers 值红线家族)与 thinking 内部推理不进 capture」,是有记录的安全动机收窄;缺的是 TODOS/spec 变更记录。
- finding-5「非 200(含 MCP 常见的 202)一律算失败」措辞不准:Streamable HTTP 下 tools/call 是 JSON-RPC request,应回 200;202 用于 notification/response,tools/call 回 202 并不常见。status-only 判断本身是代码事实。
- finding-7「两层融合从未被立项」不实:spec §12 风险表(phase2.md:169)明文「与现有 &lt;memory> 层重复沉淀 | 共存期 prompt 标注来源优先级;验收线 2 过后拍板切换(memory_enabled=false 即完成替换且可回滚)」。
- 本机 journal 绝对数与 finding 有差(83 文件/60 session/263 run:success 170·error 84·stopped 6;finding 为 56/46/197:129·62·6),疑 finder 有过滤口径;但比例一致(成功 65%/error 32%/stopped 2.3%),中位数量级一致(tool 21 vs 29、turn 20 vs 24、可见文本 2665 vs 2919、tool summary 4345 vs 5697、user 22 vs 22),结论不受影响。可见文本占(可见+tool summary)实测约 18%,finding「约四分之一」略高。
- 本机 '[agentcore] turn usage' 实测 1447 行(finding 写 1057),量级一致;agentcore-mcp 按日计数与 finding 完全一致。
- 本机 agent 版本 device_list 报 1.1.150-local,与 finding 一致。

#### capture-write-1 · P0 · 核查修正

**三道静默门让「默认开启」在站长机上等于零写入,且所有观测面都没有信号**

- **论断**:三道静默门与观测盲区全部属实:openvikingCaptureRun 在「开关关/拨测连续失败≥3/注册表无条目」三种情况下 `return nil` 且零日志(agent_openviking_capture.go:79-90);未注册时拨测把计数复位(:219-224),integrations 只在 ProbeFails>=3/ByoDetected 加 Notes(agent_integrations.go:116-127),设置卡渲染灰色「未探测/未注册」(OpenVikingSettings.vue:139-148)。站长 dogfood 机自 2026-11-26 默认开以来 enabled=true/registered=false,所有 agentcore 成功回合零写入(committed=0)。需修正两点:①自愈触发点有 3 处而非 2 处——除 boot(app/agentruntime/server.go:109)与 authChanged(agent_service.go:1043)外,设置卡保存会调 ApplyOpenVikingNow(agent_handler.go:1075 → OpenVikingSettings.vue:219),所以「进程不重启就永远不补」应改为「不重启、不重存卡片就永远不补」;②LQ/liang 注册后仍出现的 401 是 boot 时刻转发凭据槽为空的**预期**失败(agent_openviking.go:120-124 注释、agent_service.go:1038-1042 注释),随后 authChanged 路径静默成功——因 ensure 只在失败时 Warn、成功零日志(agent_openviking.go:49-55,全文件仅 Warn 无 Info),所以这些设备**确已注册**(mcp.json 存在),不是修复后仍空手而归。真正未修复的只有 dogfood 机:二进制 mtime 12-03 18:39 早于 12-04 的 AgentBaseURL 修复(agent_openviking.go:101-109),47 次全 404。
- **影响**:站长在自己机器上默认开之后的全部 agentcore 对话一条都没进 OpenViking —— 他体感到的「记忆没用」首先是根本没写进去,其次才轮到读路径。因为零日志、灰色 UI、无告警,这个事实从 11-26 到今天没有任何人知道,排障也无从下手。LQ/liang 两台设备末次自愈失败原因已从 404 变成 401(liang 在 12/04 16:02 注册之后仍持续到 12/05 10:35),说明修复后普通 boot 路径依旧可能空手而归,注册条目只来自个别成功时机;自愈仅 boot 与 authChanged 两处触发,无周期重试,进程不重启就永远不补。
- **定性**:疏漏(无推迟记录)。核查注:P0 成立。finding 把 LQ/liang 的注册后 401 解读为「修复后 boot 路径依旧空手而归」是误读——那是设计内的 boot 空槽失败 + authChanged 静默成功;但这恰恰暴露了 finding 没点明的另一半观测缺口:ensure 成功零日志,导致日志里只有失败噪音、没有一条「已接线」正信号。自愈触发点实为 3 处(含用户重存卡片),「永远不补」措辞过强。credential 404 直到 12-04 才修且站长机未更新,属发布/装机节奏缺口,非刻意推迟。

#### capture-write-2 · P0 · 核查修正

**capture 只挂在进程内 agentcore 一个收尾点:claude CLI / codex / opencode / Goal / auto 路线的回合零写入**

- **论断**:capture 只挂在进程内 agentcore 一个收尾点(agent_ai_agentcore.go:2022),claude CLI(agent_ai_run_cli.go:439)与 codex(agent_ai_codex_proto.go:1344)收尾均只有 appendAssistantHistory;缺省 provider='auto'(agent_execution_guard.go:584-588)按 codex app-server→claude CLI→(都无才)agentcore 解析(agent_ai_run_state.go:261-288,agent_ai_codex_proto.go:20-78),Goal 回合被 agentAIUseAgentCoreForRun 一律排除(:73-78),所以 CLI/codex/Goal/opencode 路线零写入——结论成立。证据需修正:Goal **并非固定 provider:'codex'**——protocol.ts:76 是 `driver==='hybrid' && provider==='codex'` 条件分支里的 native_goal 块;真实下发是 `provider: input.goal.provider`(protocol.ts:54),类型白名单 GoalProvider='codex'|'claudecode'|'opencode'(types.ts:3),默认 'claudecode'(runtime.ts:368 `normalizeGoalProvider(spec.provider ?? 'claudecode')`)。结论不变的原因是 agentcore 根本不在 GoalProvider 白名单内。另:spec :15 原文是「宿主层实现,与官方插件 9-hook 生命周期**一一对应**」,spec 从未打算装 hook,「实际 hook 数为 0」是修辞;真正的落差是「一一对应」名不副实(官方 9 个生命周期点 vs 我们 1 个点 2 条消息)。
- **影响**:写入覆盖面 ≈「显式选了内置内核的会话」。用 codex/claude 的用户即使开关全开、注册成功,OpenViking 也永远收不到他们的会话。站长最有价值的工作发生在 Claude Code 交互会话里(本机由另一套 cc-hook 捕获),对 OpenViking 是完全盲区 ——「跨设备记忆面」实际只覆盖流量里最小的一支。
- **定性**:spec 明文推迟。核查注:挂点选择属 spec §7.3 明文收窄(「挂点:agent_ai_agentcore.go … agentCoreMemoryExtractAsync 调用旁并列」),但 spec §2 目标「成功回合自动沉淀」与 UI 文案「默认开启…你的对话…会沉淀」都不区分内核;另两内核/Goal 零写入既不在 §3 非目标也不在 TODOS.md:196-210。严重度 P0 成立:按本机 journal 口径,真正有资格被 capture 的只是流量里最小的一支。

#### capture-write-3 · P1 · 核查修正

**每次只发「最后一条用户消息 + 助手可见文本」两条消息:工具轨迹、结果、thinking、报错与纠正全丢,与 spec 写的 transcript 数据源不符**

- **论断**:上传内容确为 [{user: 最后一条 user 纯文本+附件路径清单},{assistant: 本 run 全部 assistant 通道文本 delta 拼接}],不含 tool 调用/结果、thinking、文件改动、project path、session id;spec §7.3 :97-98 设计的数据源是 journal msg/turn 行 + headers/env 脱敏,实现缩成 messages-only 且未剥 ```aliang-options 围栏——全部属实。需修正 deferral_note「代码注释里找不到缩水理由」:**理由就写在文件头** agent_openviking_capture.go:11-12「转录只取用户消息与助手正文:tool/approval/end 记录(env/headers 值红线家族)与 thinking 内部推理不进 capture」——这是一条有意识的**安全动机**收窄(tool 记录可能含 env/headers 密钥),偏离了 spec 的「含 turn 行+脱敏」方案,但确实有代码级记录;缺的是 TODOS/spec 变更记录,不是「无理由」。
- **影响**:即便写路径打通,OpenViking 拿到的也只是「用户问了一句(中位 22 字)+ 助手的旁白与总结」;「改了哪些文件、跑了什么命令、踩了什么坑、怎么修好的」这些真正可复用的 harness 记忆全部留在本机 journal 里没人读。多段旁白被无分隔拼接,可读性与可检索性都差。同时把不该发的东西(选项围栏 JSON、本地附件临时路径)原样发了出去。
- **定性**:疏漏(无推迟记录)。核查注:用户面影响成立:即便写路径打通,OpenViking 拿到的是「一句 user(中位 22 字)+ 旁白与结论」。但严重度宜从「无记录的偷工」降为「有代码注释的安全收窄、偏离 spec 且未入遗留账」。真正该追的是:spec 要求的「含 turn 行 + 脱敏」从未实现,而用「整类丢弃」替代,这个取舍没有出现在 TODOS.md:196-210 或 §11.2 验收清单。

#### capture-write-4 · P1 · 核查确认

**每个 run 是一次独立 remember:不带 session id、不去重,10 轮会话在服务端是 10 个互不相关的碎片**

- **论断**:openvikingCaptureRun 收了 sessionID 却只用于打日志,请求体里没有任何会话标识;每个成功 run 单发一次 [user, assistant],同会话前后轮次之间、重试/重跑之间都没有关联键或去重。
- **影响**:多轮会话里第 N 轮的用户话往往是对前文的指代(「就按第二种」「继续」),单独一条 user+assistant 无法自立成义;服务端抽取把每个碎片当独立对话处理(此为推断,需上游维度核实),既浪费抽取配额,也难以沉淀「这个会话最终确立了什么」。Retry/重跑同一提示会重复写入。站长期望的「会话级记忆」在协议层就不成立。
- **定性**:疏漏(无推迟记录)。核查注:成立。spec 用词「session commit 接口」是否特指 OpenViking 的 session_commit 工具无法在本会话核实(Context7 不可用、纪律禁止调写工具),但无论何种解读,「请求体不带任何会话标识、每 run 独立一次、无去重」是代码事实,与 spec 的会话级语义不符。「服务端把每个碎片当独立对话处理」是推断,finding 自己已标注需上游维度核实。

#### capture-write-5 · P1 · 核查修正

**「受理即成功」的 fire-and-forget:响应体从不解析、无重试/队列/回查,capture committed 日志不等于记忆落地**

- **论断**:应拆成两半:①「无重试/无队列/60s 即弃/进程重启丢在途」是 spec §3 :24「离线 capture 队列:下线期间会话静默缺失,接受」与代码注释 :137-138 明文接受的刻意简化(DELIBERATE);②「响应体从不解析、HTTP 200 下的 JSON-RPC error / result.isError 会被记成 capture committed」**不是**刻意设计——spec 与注释都没有说「忽略 MCP 层错误」,受理即成功的前提是受理本身成功,而 MCP 的受理结果就在 body 里,这是无记录的缺陷(CONFIRMED)。另需修正:非 200 判失败本身没问题,但「含 MCP 常见的 202」说法不准——按 Streamable HTTP 语义,tools/call 是 JSON-RPC request,服务端应回 200(JSON 或 SSE);202 是给 notification/response 的,tools/call 回 202 并不「常见」。裸发 tools/call 不带 initialize/不带 Mcp-Session-Id 是代码事实(:139-171 单次 POST);服务端是否接受无法从本机核实,liang-dev 唯一一条 committed 只证明拿到 HTTP 200。
- **影响**:我们唯一能看到的成功信号「committed」只代表「HTTP 200 受理」;后台抽取限速/失败时记忆静默丢失,我方无从得知、不重试、不补写。探针判死后的整段时间、进程升级重启瞬间、以及一切非 200 响应的 capture 都永久缺失。站长自己 11-20 的审计已实锤过一次「受理成功但记忆零变化」。
- **定性**:spec 明文推迟。核查注:P1 成立但定性要拆:无重试/队列那半是明文推迟(spec §3),body 不解析那半是真缺陷且单测桩结构性地测不到它。唯一的生产成功记录是最不代表典型形态的零工具聊天,「生产路径基本未被验证」属实。

#### capture-write-6 · P2 · 明文推迟

**只在「成功回合」写:失败/中断/被用户纠正的回合 —— 踩坑教训的主要来源 —— 一条不进 OpenViking**

- **论断**:capture 调用点位于 agentAIRunSideEffectsAllowed 成功分支;ctx 取消(stopped)、result.IsError、runErr 三条早退路径都在其之前 return。本机 journal 里 34%(68/197)的 run 属于 error/stopped,全部无资格被记住。
- **影响**:调试类会话里最有复用价值的内容(报错原文、试错路径、用户的纠正「不对,应该…」)恰好落在不写入的分支;「某模型在某网关不可用」「某账号限流」这类环境事实同样进不了记忆。这与 UI 文案承诺的「排查知识会沉淀」正相反。
- **定性**:spec 明文推迟。核查注:明文推迟出处:spec §4 决策表 :35 + 代码文件头 :9-10。finding 的批评点(把「有教训的失败」与「噪声」一并丢弃,与 UI 文案「排查知识会沉淀」相悖)成立,属刻意设计的副作用而非疏漏。

#### capture-write-7 · P2 · 核查修正

**本地 &lt;memory> 事实层与 OpenViking 互不相通:真正被验证「记得住」的那层不出设备,跨设备层拿的是未提炼原文**

- **论断**:两套记忆层存在且互不相通、本地层同样只挂 agentcore 收尾点——属实。但「两层融合从未被立项」不实:spec §12 风险表明文记录「与现有 `<memory>` 层重复沉淀 | 共存期 prompt 标注来源优先级;验收线 2 过后拍板切换(`memory_enabled=false` 即完成替换且可回滚)」——这是带门控的融合计划。真实问题是:①验收线 2 在 dogfood 文档里被标为「首次实测账为正」(2026-11-20-openviking-dogfood-evidence.md:3),但该账基于 litellm spend $0 的定价缺口(MEMORY.md:dogfood-acceptance 线 1 条目),门控事实上从未有效通过;②「共存期 prompt 标注来源优先级」与「切换」均未实施、未入 TODOS.md:196-210,门控悬空后无人跟进。
- **影响**:站长在 A 设备上沉淀的 66 条 alianggate 项目事实,换到 B 设备后既不在本地层(设备隔离)也不在 OpenViking(从未上传);反过来 OpenViking 抽取出的记忆也不会回到本地层。两层各自为战,用户感知到的「记忆」是割裂且不可预期的。
- **定性**:疏漏(无推迟记录)。核查注:从「从未立项(oversight)」修正为「已立项但门控失效且无人跟进」。对站长体感的影响判断不变:本地 66 条 alianggate 事实不出设备,OpenViking 又从未写入,跨设备记忆两头落空。

**核查者补充(finder 未提出)**

- ensure 成功零日志,导致「已接线」没有任何正信号:app/http/services/agent_openviking.go:49-55 `EnsureOpenVikingMatchesConfig` 只在 err!=nil 时 Warn,`ensureOpenVikingLocked` 全路径无 Info;叠加 boot 时刻凭据槽必空的设计(agent_openviking.go:120-124),每台已注册健康设备每次 boot 都会打一条 `startup heal failed … 401`,日志里只有噪音没有信号。这是 finding-1 观测盲区的另一半:不仅「未注册」不报,「已注册」也不报。
- capture 出口无任何密钥/PII 脱敏,且默认开+托管模式意味着每台设备都把原始 user/assistant 文本直发 OpenViking:app/http/services/agent_openviking_capture.go:111-125 `openvikingCaptureContent` 只做剥标记块/TrimSpace/截断三件事;spec phase2.md:98 明写「密钥类内容依赖服务端 privacy 机制不强求」。对比本地记忆层有「禁止:密钥/token/密码…宁漏勿泄」的 LLM 硬规则(agent_ai_agentcore_memory.go:725)。调试类对话里 user 粘贴 token/报错原文极常见,这些会原样上行到 https://openviking.aliang.xin/mcp。spec 当初用「tool 记录含 env/headers」为由整类丢弃 tool 行(:11-12),却对真正发出的两条消息不做任何扫描。
- capture 走 `http.DefaultClient`(agent_openviking_capture.go:162)而非专用 client:无独立 transport/代理配置,与进程内其它 DefaultClient 使用者共享连接池与代理环境;仅靠 ctx 60s 兜底超时,client 自身无 Timeout。若 mesh 出口/代理规则对 DefaultTransport 生效,capture 流量会随之改道,与拨测(agent_openviking_capture.go:229 自建 5s client)路径不一致。
- 唯一一条生产 committed(liang-dev 12/06 01:41:02)对应的是 0 tool、8263 字符纯聊天的 dashboard run——生产路径从未在「典型 agentic run」形态上被验证过一次;结合 finding-3(典型 run 可见文本只占约 1/5),即使写路径打通,服务端拿到的也都是最不代表工作内容的样本。
- phone 来源占本机成功 run 的 73%(112/153),PhoneServer 下发 provider 为 `optionalString(message.provider) ?? session.provider`(AliangPhoneServer/server/src/modules/agent/handlers/aiRun.ts:251,264),未设即被 agent 归一为 'auto'(agent_execution_guard.go:584-588)→ 优先 codex app-server/claude CLI → 不进 agentcore → 不被 capture。这是 finding-2 影响面的直接量化依据:仪表盘(DashboardPage.vue:154,377 显式 'agentcore')之外的所有入口在结构上都没有资格被写。
- 拨测循环 `StartOpenVikingProbe` 是进程级 sync.Once(agent_openviking_capture.go:184-199),首探即时、之后每 10 分钟;若设备在进程启动后才完成注册(authChanged 路径),注册后最长 10 分钟内 probe_healthy 仍为 false、UI 显示「未探测」——与真正的不可达态不可区分,且这段时间内 capture 实际可正常发出(fails=0 不拦,:82-86),UI 状态与写路径真实状态脱节。
- 32K rune 截断(agent_openviking_capture.go:40,:119-120)作用于拼接后的整段 assistant 文本,截断点落在多段旁白的任意位置,追加「…[截断]」;本机中位 2665 字符通常不触发,但 finding-3 指出的「多段旁白无分隔拼接」+ 截断叠加,使超长 run 的尾部结论(通常是最有价值的总结)恰好是被截掉的部分。


### 7.2 读路径(recall)

**已核实的现状事实**

1. 【agentcore 读路径=system prompt 全文】app/http/services/agent_ai_agentcore.go:686-729 agentCoreSystemPromptWithContext 只拼五段:身份句(:688-692)+&lt;env>(:701-711)+agentCoreMemoryPromptBlock(projectPath)(:715)+&lt;session-context>(:721-725)+agentAIOptionSystemPrompt(:727);run 侧 :1905 再接 agentCoreSkillsPromptBlock(run)+subagentPrompt。全函数无任何 OpenViking/recall 片段。
2. 【全仓 prompt 文字零 OpenViking】grep -i viking 于 app/ processor/ 全部非测试 .go,命中仅 agent_openviking.go / agent_openviking_capture.go / config types.go:990-1060 / handlers routes / integrations / server.go 挂点;app/assets/skills 仅 mesh-runbook 一个 SKILL.md,无 viking/记忆字样;grep '&lt;openviking-context>' 于 *.go/*.md/*.ts/*.vue/*.json/*.js 全仓只命中 agent_openviking_capture.go(:13 注释、:44 正则、:112 调用)、agent_openviking_capture_test.go:21,26 与 spec 2026-11-17:101——无任何生成方。
3. 【claude CLI 读路径】唯一 system 注入=agent_ai_tool.go:183 `args = append(args, "--append-system-prompt", agentAIOptionSystemPrompt)`(纯 aliang-options 围栏契约,定义在 agent_ai_manager.go:26);goal run 仅在同 flag 末尾拼 goalTaskReportSystemPrompt(agent_goal.go:1887-1904)。用户 prompt=buildAgentAIPrompt(agent_ai_history.go:201-224)把 ≤16 条/64k 字符历史压成 'Conversation:\nUser: …' 文本,无记忆/检索段。产品自己写出的 Claude hooks 只有审批用 PreToolUse(agent_ai_claude_hook.go:85)/PermissionRequest(:68),无 UserPromptSubmit/SessionStart/PreCompact/SessionEnd。子进程 env 仅 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC / CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST / CLAUDE_CODE_SSE_PORT。
4. 【codex 读路径】agent_ai_codex_proto.go:748-772 thread/start params={cwd,approvalPolicy,approvalsReviewer,sandbox,model},:829-847 turn/start params={threadId,clientUserMessageId,input,approvalPolicy,approvalsReviewer,model,effort};input=codexTurnInput(:1388-1402)=run.prompt+附件清单。无 developer/base instructions 字段,无 OpenViking 片段。
5. 【孤儿正则坐实】agent_openviking_capture.go:44 `openVikingContextBlockRe = regexp.MustCompile(`(?s)&lt;openviking-context>.*?&lt;/openviking-context>|&lt;openviking-context>.*$`)`,唯一消费点 :112 openvikingCaptureContent;git log -S 定位引入提交 0829febd(2026-11-20 '新增:OpenViking 跨设备记忆面 Phase2(spec §6-§7.7 全量落地)')。spec 2026-11-17:101 自述为「capture 内容若曾含 recall 注入块,剥标记块」——但 recall 注入块本身从未实现。
6. 【本地 &lt;memory> 层=唯一自动注入的记忆】agent_ai_agentcore_memory.go:419-453 agentCoreMemoryPromptBlock 写 `<memory>\n项目长期记忆…` 块,预算 agentCoreMemoryInjectBudgetChars=6000(:35),单条 ≤500 字符(:28),按 projectPath slug(:78-93)落 ~/.aliang/memory/&lt;slug>.json(:68-74),开关 EffectiveAgentCoreMemoryEnabled(types.go:912-914 默认开);注入点 agent_ai_agentcore.go:715,子 agent 经 agentCoreSystemPrompt 继承(agent_ai_agentcore_subagent.go:258)。设计 docs/superpowers/specs/2026-11-09-agentcore-memory-design.md:28 明列「跨设备记忆同步(PhoneServer 不感知记忆文件)」为非目标。只有 agentcore 内核享有;claude CLI/codex 两内核既无 &lt;memory> 也无 OpenViking 注入。
7. 【OpenViking 对模型的唯一露出=MCP 工具清单】agentcore 经 agentCoreMCPRawServersIn(agent_ai_agentcore_mcp.go:126-177)合并 ~/.claude.json+插件+~/.aliang/mcp.json;claude CLI 经 claudeTierMCPArgs(agent_ai_claude_policy.go:198-255)发 --strict-mcp-config --mcp-config;exclude_tools 仅裁 6 个管理面工具(agent_openviking.go:45-47 list_users/list_groups/get_acl/set_acl/privacy_tree/privacy_upsert),spec :105「保留 21 个数据面工具,占 agentcore 128 工具预算 ~16%」。claude 档位:claudeTierSettingSources(agent_ai_claude_policy.go:44-53)isolated→"" 且 spec :93「isolated 档永不注入」。
8. 【spec 把 recall 列为非目标,且闸门已过期】docs/superpowers/specs/2026-11-17-openviking-integration-phase2.md:21「回合前自动 recall 注入:Phase 2+。先验证工具自助模式价值,避免与现有 &lt;memory> 注入双份烧 token(验收线 §11.1 未过之前不做)」;:173「验收线 2 过后拍板切换(memory_enabled=false 即完成替换)」。dogfood 证据 docs/superpowers/specs/2026-11-20-openviking-dogfood-evidence.md:3 验收线 1 通过 9/10、线 2 为正、线 3 两周时钟自 11-20 起算(12-04 已满)、线 4「待装机后验证」;:13 方法=人工以 find 纯语义无会话上下文盲测。TODOS.md:196-211 遗留账无 recall 条目。
9. 【dogfood 机现状】~/.aliang/mcp.json 不存在;~/.claude.json mcpServers 共 15 个(aliang-peer/aliangboard/blender-mcp/chrome-devtools/codegraph/context7/glm-camp/ida-pro-mcp/kicad/playwright/rea/sequential-thinking/serena/unreal-mcp/vibe_kanban)无 openviking;~/.codex/config.toml 无 openviking。日志 ~/.aliang/agent/agent.log.1/.2 与 ~/.aliang/logs/aliang_core-2026-11-28T01-53-47.692.log.gz / aliang_core-2026-12-03T18-47-43.181.log.gz 自 11-27 21:30 至 12-03 18:40 每次 boot 均 WARN「openviking: startup heal failed … credential endpoint status 404」;当前 ~/.aliang/logs/aliang_core.log 0 条 openviking、519 条 [agentcore]、4 条 agentcore-memory。全部日志里唯一一次 OpenViking 工具调用=2026/11/20 08:39:21 `approval-hook: AUTO-APPROVE by policy rule= tool=mcp__openviking__find session=ai_7HkSWjxn87lx (agentcore, no cloud round-trip)`(~/.aliang/logs/aliang_core-2026-11-24T11-13-30.775.log.gz)。装机 /Applications/Aliang*.app Info.plist CFBundleShortVersionString=1.1.147-local(二进制 11-28)。本地记忆库 ~/.aliang/memory/ 4 个文件,alianggate 项目 66 条/16,780 字符,6000 预算下约 20 条可注入。
10. 【上游官方插件的读路径(对照)】github.com/volcengine/OpenViking examples/agent-hook-plugin/hooks/hooks.json 挂 SessionStart/UserPromptSubmit/PostToolUse(Read)/PreToolUse/Stop/PreCompact/SessionEnd/SubagentStop 全部→scripts/hook.mjs;lib/flow/start.mjs:23 与 lib/recall-core.mjs:466-469 把注入内容包成 `<openviking-context source="…">`;hosts/claude-code/fixtures/emit-prompt.json、emit-start.json 显示经 hookSpecificOutput.additionalContext 送达;hosts/claude-code/README.md:164「what auto-recall added to the prompt, and what Claude searched for and read on its own」;agent-plugins/skills/openviking-memory/SKILL.md:3「Use before work that may depend on what the user or their team said, decided or did before…save it with remember first, then answer」、:29「## Recall: before you work」。README.md:3「recall on each prompt, profile and skill catalog at session start, capture at turn end」。
11. 【三内核「本可以」插 recall 的注入点(已核函数)】agentcore:agentCoreSystemPromptWithContext agent_ai_agentcore.go:686(:715 &lt;memory> 与 :721 &lt;session-context> 之间);agentCoreMessages :752-807(末条 user 文本追加 :796-801 是附件清单先例);会话建立 initial_context(agent_ai_session_flow.go:55-68、:297、:480-553,system 角色入历史首部→agentCoreSystemContextFromHistory :852)。claude CLI:--append-system-prompt agent_ai_tool.go:183(原地改写先例 agent_goal.go:1896-1901);buildAgentAIPrompt agent_ai_history.go:201;产品已有 per-run hook HTTP 端点(agentAIApprovalHookURL,agent_ai_claude_hook.go:61),claudeApprovalHookSettings :60-130 可挂 UserPromptSubmit http hook 回 additionalContext。codex:codexTurnInput agent_ai_codex_proto.go:1389 文本 input(已验证通道);threadParams :748-770 为 thread/start 参数位(instructions 字段名须对 codex app-server schema 另行核验,此处不作断言)。

**核查者对事实的更正**

- 【上游 hooks.json 事件数与入口】examples/agent-hook-plugin/hooks/hooks.json 实为 8 个事件(SessionStart/UserPromptSubmit/PostToolUse(Read)/PreToolUse/Stop/PreCompact/SessionEnd/SubagentStop),非 9;且并非「全部→scripts/hook.mjs」——PostToolUse(Read)→hosts/claude-code/skill-experience.mjs,PreToolUse→scripts/uri-guard.mjs。spec 2026-11-17:15 的「9-hook 生命周期一一对应」口径与上游不符。
- 【README 引用位置】「recall on each prompt, profile and skill catalog at session start, capture at turn end」位于 examples/agent-hook-plugin/README.md:3,不在仓库根 README.md:3(根 README 第 3 行是 `<div align="center">`)。
- 【recall-core 行号与形态】lib/recall-core.mjs 的 RECALL_CONTEXT_TEMPLATE 在 :465-470(非 :466-469),且该模板用裸 `<openviking-context>`;而 lib/flow/start.mjs:23 用带属性形态 `<openviking-context source="…">`——上游两种形态并存,我方正则只认裸形态。
- 【claude 子进程 env】「子进程 env 仅 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC / CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST / CLAUDE_CODE_SSE_PORT」不实:CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST 是产品明确「不得注入」的(app/http/services/agent_ai_claude_policy.go:74 注释;全仓仅该注释与 agent_ai_platform_fallback_test.go 引用);诊断清单实际还含 ANTHROPIC_BASE_URL/ANTHROPIC_AUTH_TOKEN、HTTP(S)_PROXY、ALIANG_CLAUDE_*(agent_ai_diag_env.go:48-60)。结论(无经 env 注入记忆)不受影响。
- 【slash 命令表归属】agent_slash_commands.go:389,393 的 init/memories 属 Codex 内置命令说明表(同表含 "Ask Codex to review your working tree"、"Approve one retry of a recent auto-review denial"),非 Claude CLI 自带命令。
- 【装机与运行进程】/Applications/Aliang.app 1.1.147-local 属实,但当前在跑的 core 是 `/Library/Application Support/one.aliang.aliang/aliang core`(同版本 v1.1.147-local,commit 5d845754,二进制 11-28 16:53,进程 12-02 15:21:41 起)。当前 ~/.aliang/logs/aliang_core.log 0 条 openviking 是因为 12-04 02:47 轮转后进程未再 boot(startup heal 仅 boot 时跑),不代表 heal 已成功。
- 【「全部日志唯一一次 OpenViking 工具调用」范围】仅对 alianggate 自身日志成立。站长本机 ~/.claude/projects 下 5182 份 Claude Code transcript 含 52 个 mcp__openviking__* tool_use(find 10、tree 12、read 6、list 5、health 5、grep 3、remember 1、search 1 等),全部发生在 2026-11-18/11-20/11-22 的审计与探针会话(含「OVPROBE20261120 审计探针」remember),11-22 之后 0 次,真实工作中 0 次自发 find——这反而加强 recall-read-2。
- 【「线 3 时钟已满 → 闸门已过期」】§11.1 为 3/4:L1 过(9/10)、L2 正、L3 时钟到 12-04 已满,但 L4「codex headers 解除后三内核 tools/list 见 21 工具」在 managed 模式下未在任何设备验证(dogfood 机注册表从未有 openviking 条目,证据文档 :43 亦写「待装机后验证」)。「闸门已过期」应改为「闸门部分到期且无人 revisit」。

#### recall-read-1 · P0 · 明文推迟

**三内核均无自动 recall:OpenViking 对模型是只写不读的黑洞**

- **论断**:没有任何内核在回合前/会话开始时把已存记忆取回并注入上下文。agentcore 的 system prompt(agentCoreSystemPromptWithContext)、claude CLI 的 --append-system-prompt 与 buildAgentAIPrompt、codex 的 thread/start+turn/start input,三处全文都没有 OpenViking 片段;读侧完全依赖模型「自愿」调 mcp__openviking__find/search。站长感受「有了 OpenViking 就算实现 harness」的落差,根因就是这一条:harness 的记忆回路=写+读,我们只接了写。
- **影响**:用户在设备 B 问「上次那个 X 怎么定的」,模型上下文里没有 A 设备的任何记忆,除非它碰巧主动 find(而它没有任何理由这么做,见 recall-read-2)。产品层面等于「每回合花 21 个工具位的预算,换一个从不被读的归档库」。这也是验收线 §11.2「两设备同账号:一端 remember,另一端 find 命中」(:159)只能人工演示、无法在真实会话里自然发生的原因。
- **定性**:spec 明文推迟。核查注:刻意推迟成立,出处 spec §3 :21;TODOS.md:196-211 确无 recall 条目。但「闸门已过期」要修正:§11.1 四条里 L1 过(9/10)、L2 正、L3 时钟到 12-04 已满,而 L4「三内核 tools/list 见 21 工具」在 managed 模式下从未在任何设备验证过——dogfood 机注册表从未有 openviking 条目(agent.log.2 43 条+agent.log.1 4 条 404,11-27 21:30:53→12-03 18:40:40;装机仍 v1.1.147-local)。另 memory 记录 11-20 用户豁免的是 §13.1 实施闸门,recall 的 §3 非目标从未被 revisit。对用户体验是 P0 级缺口:11-26 默认开后用户数据在(理论上)上传而读侧为零,且 UI/隐私文案已承诺「跨设备检索共享」(见 missed)。补充强证据:站长本机 ~/.claude/projects 5182 份 Claude Code transcript 中 52 个 mcp__openviking__* tool_use 全部是 11-18/11-20/11-22 的审计/探针会话(OVPROBE20261120),11-22 后 0 次,真实工作中 0 次自发 recall。

#### recall-read-2 · P1 · 核查确认

**连「自愿 find」也没有引导:零 prompt/技能/命令告诉模型何时该 seek**

- **论断**:spec 选的替代方案是「工具自助模式」——不自动注入、靠模型自己调 find/search。但产品没有给模型任何一句「任务开始/规划前先 find」的指令:system prompt 不提、append-system-prompt 不提、app/assets/skills 只有 mesh-runbook、slash 命令表无 seek 类命令。模型对 OpenViking 的全部认知=工具清单里的 21 个 tool description。而上游官方插件即便有 hook 自动 recall,仍额外随插件带 openviking-memory SKILL.md 明示「Recall: before you work」。我们的「自助模式」实际上既没有自动、也没有自助。
- **影响**:dogfood 验收线 1 的 9/10 是人手调 find 测出来的检索质量(证据文档 :13「find(纯语义,无会话上下文,limit 5)」),根本没有测「模型会不会在真实会话里自己想起来去 find」——spec :21 作为延期前提的「先验证工具自助模式价值」这一步从未被验证。现实中模型几乎不会主动查一个没人告诉它存在意义的工具,所以 recall 命中率≈0,「跨设备记忆」卖点在体验上为零。补一段 prompt/技能是所有修复里最便宜的一刀(几行字符串),却完全缺席。
- **定性**:疏漏(无推迟记录)。核查注:spec §3 :21 把「先验证工具自助模式价值」当延期前提,但 dogfood 证据 2026-11-20:13 的 9/10 只验证了 find 的检索质量(人手调用、纯语义),从未验证「模型会不会在真实会话里自发调」——本机 0 次自发 find 正是这项验证的负面结果。没有任何文档把「不给引导」写成有意取舍,属前提未落地的遗漏,CONFIRMED。小修正:agent_slash_commands.go:389,393 的 init/memories 是 Codex 内置命令表(同表含 "Ask Codex to review your working tree"),非 Claude CLI。

#### recall-read-3 · P1 · 明文推迟

**openVikingContextBlockRe 是孤儿:只移植了官方插件 capture 侧的「剥标记」,没移植生成标记的 recall 侧**

- **论断**:agent_openviking_capture.go:44 的正则用于剥离 `<openviking-context>` 注入块防自吞,但全仓没有任何代码生成这个块——它是上游 hook 注入产物的消费者,而我们没有那个 hook。spec :15 宣称 capture 生命周期「与官方 Claude Code 插件 9-hook 生命周期一一对应」,实际只落地了 Stop/SessionEnd 那一半(还是 agentcore-only 的宿主旁路),SessionStart/UserPromptSubmit 这一半为零。这个正则就是「半个生命周期」的物证。
- **影响**:直接危害小(死代码),但它是设计意图与实现落差的最清晰坐标:一旦补上 recall 注入,这个正则立即变为必需(防止注入内容被 capture 回灌自我强化)——说明原设计者预见到了完整的读写闭环,只是读的那一半被 §3 切掉后再没接回来。同时提示未来注入必须沿用它认的标记名 `<openviking-context>`,否则防自吞失效。
- **定性**:spec 明文推迟。核查注:孤儿正则属实,根因就是 §3 的 recall 推迟(spec §7.3 :101 明文「capture 内容若曾含 recall 注入块,剥 &lt;openviking-context> 标记块」),故按刻意推迟计。两点修正:① spec :15「与官方 Claude Code 插件 9-hook 生命周期一一对应」不实——上游 hooks.json 为 8 个事件,且并非全部指向 scripts/hook.mjs(PostToolUse(Read)→hosts/claude-code/skill-experience.mjs,PreToolUse→scripts/uri-guard.mjs);我方实际只对应 Stop/SessionEnd 的 agentcore 宿主旁路。② 更要紧:我方正则只认裸 `<openviking-context>`,不匹配上游 start.mjs:23 实际生成的带属性形态(等价正则实测带 source 属性的块原样保留),「防自吞」对上游主形态失效,详见 missed。

#### recall-read-4 · P1 · 核查修正

**跨设备场景逐步推演:设备 B 实际什么都看不到;且 claude/codex 内核连写都没有,B 无从 recall**

- **论断**:跨设备推演与 dogfood 机「0 内核接线、0 次 capture」成立。但「spec 内部自相矛盾」不成立:§2 :13 的「三内核」限定的是工具面,§2 :15 的 capture 条目未点名内核,§7.3 :97 明文把挂点限定在 agentcore 单点——准确说法是 spec 在 §7.3 把 capture 明文收窄为 agentcore-only,却既未在 §3 非目标声明「claude/codex 不 capture」,也未入 TODOS,且与 :15「9-hook 一一对应」的表述不符,属 spec 级未声明缺口(deferral=明文收窄但未声明为非目标)。
- **影响**:spec §2 :13 目标写的是「三内核:claude/agentcore/codex」,§11.2 :159 把「两设备同账号一端 remember 另一端 find」列为跨设备核心卖点;实际是 1/3 内核写、0/3 内核读、dogfood 机 0 内核接线。用户用 claude CLI 或 codex 时,OpenViking 对他而言完全不存在;用 agentcore 时,它只是一个每次成功回合后悄悄上传两句话的后台进程。
- **定性**:疏漏(无推迟记录)。核查注:dogfood 机 0 接线属接线维度(本机二进制早于 12-04 AgentBaseURL 修复),此处只作场景证据成立。补充:全链 0 次 capture committed,说明 managed 写路径在这台机器上从未成功过一次,「1/3 内核写」在实测上是 0/3。

#### recall-read-5 · P1 · 明文推迟

**与本地 &lt;memory> 层对照:OpenViking 号称要替代的那一层,恰恰缺了让它能替代的读侧**

- **论断**:本地记忆层是完整的闭环:每回合 LLM 抽取(agentCoreMemoryExtractAsync :753)→按项目路径落盘→每回合 system prompt 全量注入(&lt;memory> 块 :419-453,6000 字符)→注入即 touch。它设备本地、路径绑定、不跨设备(design :28 非目标)。OpenViking 被定位为补「跨设备」的那一层(spec §12 :173「验收线 2 过后拍板切换,memory_enabled=false 即完成替换」),却没有读侧——一个只能写、不能回到 prompt 的层,在结构上不可能替换 &lt;memory>。延期理由「避免与 &lt;memory> 双份烧 token」因此成了死锁:只要不接 recall 就永远不能关 &lt;memory>,只要不关 &lt;memory> 就有理由不接 recall。另:本机 alianggate 项目记忆 66 条/16,780 字符,6000 预算下仅约 20 条进 prompt,本地层已饱和,「全量注入够用」的前提在大项目上不成立。
- **影响**:站长把 OpenViking 当「harness 记忆」,但当前真正在充当 harness 记忆的是 &lt;memory>——它不跨设备、不跨项目、只在 agentcore 生效、每回合固定吃最多 6000 字符却不做相关性筛选。OpenViking 的语义检索能力(验收线 1 证明 find 质量 9/10)被白白搁置:既没用来做跨设备 recall,也没用来给 &lt;memory> 做相关性裁剪。
- **定性**:spec 明文推迟。核查注:「切换条件已满足但未执行」属实:spec :173 写「验收线 2 过后拍板切换」,证据 :35 判定为正,属待拍板事项,DELIBERATE_DEFERRAL。补充一层 finder 未点破的结构问题:所谓「全量注入」在实现上并不全量——6000 预算按 last_hit_at 降序截断+注入即 touch,形成「进得了的永远在前、进不了的永不 touch、满 100 时最先被 LRU 淘汰」的饥饿环,且提取去重只对账前 20 条(:29),详见 missed。「死锁」判断成立:不接 recall 就永远关不掉 &lt;memory>,不关 &lt;memory> 就有理由不接 recall。

#### recall-read-6 · P2 · 明文推迟

**只露工具面还有隐性代价:isolated 档连自愿 find 都没有,而 21 个工具位每回合照付**

- **论断**:既然唯一的读路径是「模型自愿调工具」,那工具面是否可见就成了 recall 能否发生的硬前提。但 claude CLI 的 isolated 档按设计永不注入 MCP(claudeTierSettingSources→"",claudeTierMCPArgs 仅在 sanitized/full 生效,spec :93 明写),该档下模型连 find 都调不了;agentcore 侧 21 个数据面工具恒占 128 工具预算的 ~16%(spec :105),每个请求的 tools 定义都带着这 21 个几乎从不被调用的工具。在没有 recall、也没有引导的现状下,这是「付费不使用」:成本确定,收益依赖一个从未发生的自愿行为。
- **影响**:补充说明 recall-read-1/2 的后果在不同档位下不一致:sanitized/full/agentcore 用户是「有工具但没人叫模型用」;isolated 用户是「连工具都没有」。未来设计 recall 注入时必须意识到:走 MCP 工具的读路径受档位与工具预算约束,而走宿主侧 HTTP(如 capture 现在直连端点 :139-171 那样)注入则三内核、全档位一致——后者才是与写路径对称的做法。
- **定性**:spec 明文推迟。核查注:档位边界是 spec §7.2 :93 的明文取舍,工具位占比是 :105 明文接受的成本,故按刻意推迟计;「付费不使用」是 recall-read-1/2 的派生后果。小修正:claude CLI 载荷会剥除 include_tools/exclude_tools(agent_ai_claude_policy.go:230-235),所以 claude 档看到的是 27 个工具而非 21 个(6 个管理面靠服务端 USER 角色拒绝);「恒占 ~16%」仅在 openviking 条目实际接线且建连成功时成立,dogfood 机当前为 0。「走宿主侧 HTTP 注入才能三内核全档位一致」的建议方向正确。

**核查者补充(finder 未提出)**

- [P1] 防自吞正则不匹配上游主形态:app/http/services/agent_openviking_capture.go:44 只匹配裸 `<openviking-context>`;上游 examples/agent-hook-plugin/lib/flow/start.mjs:23 生成 `<openviking-context source="…">`,上游剥除用 `<openviking-context\b[^>]*>`(lib/capture-utils.mjs:684)。用等价正则实测,带 source 属性的块原样保留。一旦按上游形态补 recall 注入,capture 会把注入内容回灌 remember 形成自我强化——现正则在最可能的实现形态下失效。
- [P1] 产品文案与隐私披露向用户承诺了不存在的读侧:app/website/src/i18n/zh.js:789「默认开启(托管模式):你的对话与排查知识会沉淀到 OpenViking 账户,跨设备检索共享」;docs/superpowers/specs/2026-11-27-data-privacy-disclosure-design.md:70 与 :95「用于跨设备记忆检索」。实际 0/3 内核有 recall。用户以隐私(每回合上传用户消息+助手正文)换一个未交付的收益,这正是站长「以为有了 OpenViking 就算实现 harness」预期的产品侧来源。
- [P2] 本地 &lt;memory> 层饥饿环:app/http/services/agent_ai_agentcore_memory.go:35(6000 预算)+:204-209(last_hit_at 降序)+:429-439(预算截断)+:446-451(注入即 touch)+:257-272(满 100 按 recency LRU 淘汰)+:29(dedup 对账只看前 20 条)。本机 alianggate 项目 66 条中 46 条永远进不了 prompt、永不 touch、到 100 条时最先被淘汰,且提取去重看不到它们会持续重复累积——「全量注入够用」(design 2026-11-09:24)在中等项目上已不成立。
- [P2][接线维度,因果为推测] 关闭态清理可能误删用户自有 BYO 条目:app/http/services/agent_openviking.go:273-300 cleanupOpenVikingClaude 在 !owned 且 openVikingLooksOurs(:305-315,只要 type=http 且 url=平台默认入口即判「我们的」)时直接删除;站长 Phase 1 手工注册条目正是 http+默认入口形态(claude CLI MCP 日志实测连 https://openviking.aliang.xin/mcp,最后连接 2026-11-24 02:46,现已消失),而测试 agent_openviking_test.go:98-109 只覆盖「外来 URL」形态。11-26 默认翻转前任何带 Phase 2 代码的构建在 disabled 态 boot 都会静默删掉它(cleanup 删除不打日志,无法从日志坐实)。若属实,dogfood 机唯一的读路径(自愿 find)是被自家 ensure 关掉的,且违反 spec §7.2「不覆盖不劫持」。
- [P3][推测] 记忆层设计以「claude/codex 内核的记忆(各自原生已具备)」为由不给他们 &lt;memory> 注入(docs/superpowers/specs/2026-11-09-agentcore-memory-design.md:27);codex 侧未见任何原生长期记忆注入机制,codex 用户实际是本地记忆与 OpenViking recall 双零,该设计前提对 codex 很可能不成立。


### 7.3 工具面与使用引导

> ⚠️ 本维度的对抗核查者因上游 429 未完成,以下 findings 未经独立核查。其中「审批门拦只读 find」与「128 工具 cap 按字母序截断」两条已另行读码确认(`app/http/services/agent_ai_agentcore.go:2790-2793`、`app/http/services/agent_ai_agentcore_mcp.go:32,142,696-700`)。

**已核实的现状事实**

1. 接线三面:agent_openviking.go:161-179 openVikingRegistryEntry/openVikingClaudeEntry 写 http+Bearer 条目,exclude_tools=[list_users,list_groups,get_acl,set_acl,privacy_tree,privacy_upsert](agent_openviking.go:45-47)
2. 注册表→agentcore 消费:agent_ai_agentcore_mcp.go:126-177 agentCoreMCPRawServersIn 合并 ~/.claude.json + 插件 + ~/.aliang/mcp.json,键按字母排序(agent_ai_agentcore_mcp.go:139-142),server cap=24、tool cap=128、desc cap=500 字节(agent_ai_agentcore_mcp.go:31-34)
3. 注册表→claude CLI 消费:仅 sanitized 档走 claudeTierMCPArgs(agent_ai_claude_policy.go:86-99,198-255);isolated 档 --setting-sources ""(agent_ai_claude_policy.go:44-53)永不注入;spec §7.2 第 93 行明写「isolated 档永不注入」
4. sanitized 档 permissions.ask 默认含 "mcp__*"(agent_ai_claude_policy2.go:102-104):每次 mcp__openviking__* 调用(含只读 find)都进 ask 路径
5. agentcore 侧 MCP 默认门:matchedID 为空的 mcp__* 工具一律改判 require_approval(agent_ai_agentcore.go:2790-2793);内置 balanced 策略无任何 mcp__* 规则(agent_approval_policy.go:1309-1352);仅 bypass_all 模式才降为放行(agent_approval_policy.go:applyApprovalModeOverride)
6. 会话级 disabled_mcp_servers 只在 agentcore 路径生效(agent_ai_agentcore.go:1725-1738);grep 全仓 disabledMCPServers 仅命中 agentcore/journal/session_flow/types,claude CLI(agent_ai_run_cli.go)与 codex(agent_ai_codex_proto.go)零引用
7. 前端聊天页 MCP 面板:ChatSettingsBar.vue:94-126 按原始 server 名平铺复选框,useAliangChat.js:1877-1903 toggleMcpServer 写整份 disabled_mcp_servers;无「平台托管」标识;AgentMCPRegistrySettings.vue 同样无 managed 标记(grep managed|platform|openviking 零命中)
8. 模型可见文本零 OpenViking 指引:agentCoreSystemPromptWithContext(agent_ai_agentcore.go:686-729)只有身份/env/&lt;memory>/&lt;session-context>/option 说明;~/.claude/skills 与 CLAUDE.md grep openviking 零命中
9. 工具描述来自服务端:部署 pod openviking-6959dd4447-chfg8 /app/.venv/.../openviking/server/mcp_endpoint.py 实测 @mcp.tool 共 27 个,docstring 总 16,913 字符,add_resource 单条 4,917 字符;exclude 6 项全部命中,保留 21 项
10. 上游 search 工具带 mode="context"(injection-ready token-budgeted 块)、purpose="coding"、max_tokens、dedup_turns、exclude_uris(mcp_endpoint.py:662-690);remember 只收 messages,每次调用新建 mcp-store-&lt;uuid> 会话,无 session/项目上下文(mcp_endpoint.py:1483-1494)
11. 本机(dogfood 机)线上态:~/.aliang/mcp.json 不存在;~/.claude.json 15 个 mcpServers 无 openviking;~/.codex/config.toml 无 aliang-mcp-openviking;aliang_core 日志 11-27~12-03 每次 boot「managed 铸 key 未就绪: credential endpoint status 404」(~/.aliang/logs/aliang_core-2026-12-03T18-47-43.181.log.gz);当前 core PID 530 自 12-03 起未重启,12-04 后日志零 openviking 行
12. 本机 agentcore 工具预算已饱和:~/.aliang/logs/aliang_core.log 12-05 12:22/12:32/15:50/22:59 四次「注入 128 个 MCP 工具(cap 128)」+「工具超上限截断 cap=128」,已连接 11/19 server
13. capture 写路径仅 agentcore 成功收尾(agent_ai_agentcore.go:2017-2023),payload=[{role:user},{role:assistant}] 两条(agent_openviking_capture.go:91-97);claude CLI(agent_ai_run_cli.go:439)与 codex(agent_ai_codex_proto.go:1344)收尾只有 appendAssistantHistory
14. spec 非目标:docs/superpowers/specs/2026-11-17-openviking-integration-phase2.md:21「回合前自动 recall 注入:Phase 2+。先验证工具自助模式价值」;§7.4 第 105 行「保留 21 个数据面工具,占 agentcore 128 工具预算 ~16%」

#### tool-surface-1 · P0 · ⚠️ 未经独立核查

**记忆读取在两个可达内核上默认弹手机审批,只读 find/search 与写操作同等对待**

- **论断**:模型即使想主动调 openviking 检索记忆,在 agentcore 与 claude sanitized 档上每次调用都会被审批门拦下等用户点手机;bypass_all 之外的记忆读取是「每次问一遍」。工具自助模式(spec 刻意选的路线)在这个门控下等于不可用。
- **影响**:这是「感觉差得远」的直接机制:模型知道有记忆工具(工具表里有),但一调就弹卡,用户在手机上点「允许查自己的记忆」体验荒谬,模型侧也学会了少调。只读 find/search/read/grep/glob/tree/list/health 与 forget/write/set_acl 同门同待,没有读写分级。
- **定性**:疏漏(无推迟记录)

#### tool-surface-2 · P0 · ⚠️ 未经独立核查

**模型可见的任何文本里都没有「何时用 find/search/remember」的指引,全靠工具名与上游英文 docstring 自猜**

- **论断**:agentcore system prompt、CLAUDE.md、技能清单三处零 OpenViking 提及;模型对「有跨设备记忆可查」这件事的唯一信号是工具表里 21 个 mcp__openviking__* 名字和被截到 500 字节的英文描述。没有「开始任务前先 find 一下相关历史」「用户给偏好时 remember」这类行为指令,模型不会自发把记忆检索纳入工作流。
- **影响**:harness 的核心是「让模型在正确时机自动用记忆」,现在等于给了工具没给说明书。模型要么从不调(站长现状),要么随机调;spec §3 把自动 recall 列为非目标、寄望「工具自助模式」,但工具自助的前提——行为指引——也没做,两头落空。
- **定性**:spec 明文推迟

#### tool-surface-3 · P1 · ⚠️ 未经独立核查

**上游已提供 injection-ready 的 search mode=context,我们从未调用;capture 侧的 &lt;openviking-context> 剥离正则成孤儿**

- **论断**:OpenViking 的 search 工具原生支持 mode="context" 返回 token 预算化的注入块,带 purpose="coding"、max_tokens、dedup_turns(跨回合去重)、exclude_uris——这正是 harness 回合前 recall 该用的 API,且 dedup_turns 直接回应了 spec 担心的「双份烧 token」。我们只把它当 21 个普通工具扔给模型,capture 侧预留的 &lt;openviking-context> 剥离逻辑因无人生成该块而永不触发。
- **影响**:升级路径其实已经在服务端躺着:回合前 search(mode=context,purpose=coding,max_tokens=N) → 包成 &lt;openviking-context> 塞 system prompt → capture 正则自然生效。缺的是宿主侧 ~50 行调用+注入。不做这步,OpenViking 永远是「21 个模型自愿调的工具」而非 harness 组件。
- **定性**:spec 明文推迟

#### tool-surface-4 · P1 · ⚠️ 未经独立核查

**三内核只有 agentcore 写 capture;claude CLI 与 codex 只读不写,且 claude 仅 sanitized 档可见**

- **论断**:站长主力内核若是 claude CLI 或 codex,记忆面是「只读半残」:claude CLI/codex 的成功回合从不沉淀到 OpenViking(写路径仅 agentcore.go:2022),但模型仍看到 21 个工具可调(在审批门后)。claude 还是三档位中只有 sanitized 档拿得到——isolated 档永不注入,full 档靠 ~/.claude.json 原生发现(本机无条目=也拿不到)。
- **影响**:「跨设备记忆」的卖点是 anywhere 写 anywhere 读;实际是 agentcore 独家写、claude 半档读、codex 经托管块读(§7.6 解除后)。站长在 claude CLI 里排查一下午,这些会话对 OpenViking 不存在;第二天换 agentcore 问「昨天怎么修的」,find 查不到——「差得远」的体感来源之一。
- **定性**:疏漏(无推迟记录)

#### tool-surface-5 · P1 · ⚠️ 未经独立核查

**本机 agentcore 128 工具预算已饱和,openviking 21 工具一旦注册会按字母序挤掉 playwright/rea/serena 等后半段 server 的全部工具**

- **论断**:agentcore 按 server 键字母序装桥,达 128 即 capped,其后所有 server 静默丢全部工具(只有一条笼统 Warn,不记哪个 server 被丢)。本机 12-05 四次 run 均「注入 128(cap 128)」,预算已满;openviking 字母序在 kicad 之后、playwright 之前,注册后 21 个工具会插队,把 playwright/rea/sequential-thinking/serena/unreal-mcp/vibe_kanban 整段挤出去。spec「占预算 ~16%」是按空载算的。
- **影响**:重 MCP 用户(站长本人)装上 openviking 后会发现 playwright/serena 莫名失效,且日志只说「截断」不说截了谁;反过来若 openviking 排在后段则自己被整个挤掉——「默认开」对这类用户等于随机关掉某个工具包。
- **定性**:疏漏(无推迟记录)

#### tool-surface-6 · P2 · ⚠️ 未经独立核查

**会话级 MCP 面板与注册表 UI 把 openviking 当普通用户条目平铺,无「平台托管/记忆面」标识,用户可无感关掉或删掉**

- **论断**:聊天页「更多 › MCP」面板按原始 server 名平铺 15+ 个复选框,openviking 与 blender/kicad 并列且无任何说明;取消勾选=本会话记忆面整体消失(含 capture 依赖的注册表条目?不——capture 读注册表不读会话开关,但模型工具面归零)。注册表设置页同样无托管标记,DELETE 可删,下次 boot 又被 ensure 加回——用户视角是「删不掉的幽灵条目」。另:该开关只在 agentcore 生效,claude/codex 无视。
- **影响**:站长若曾在聊天页为了减少工具噪音取消过 openviking(或任何一个 MCP),该会话模型侧就完全没有记忆工具,且无任何提示「这是记忆面」;P2 因为不是功能缺陷而是认知陷阱,但对「感觉差得远」的体感有贡献。
- **定性**:疏漏(无推迟记录)

#### tool-surface-7 · P2 · ⚠️ 未经独立核查

**remember 作为工具暴露给模型,与宿主 capture 并行写入且上游每次调用新建独立 session——两条写入流零去重、零限流、零关联**

- **论断**:remember 不在 exclude_tools 里,模型可自愿调;宿主 capture 每成功回合也调一次。上游 remember 只收 messages、每次生成 mcp-store-&lt;uuid> 新会话,不带 session_id/项目路径——同一件事(用户说「记住 X」→ 模型调 remember;回合成功 → capture 再把含「记住 X」的对话整体 remember 一遍)进两次抽取,服务端「decides which memories to create or update」能否合并全靠 VLM。capture 侧也无按 session 的幂等键(Retry 重跑同 messageID 会重复上传)。
- **影响**:数据面后果:重复记忆与「语料重叠」(dogfood 证据 §本批顺带发现 3 已观察到 remember 探针与策展文档竞争 top-3);成本面:VLM 抽取按次计,双流写入翻倍消耗 glm 配额——2026-11-20 审计已坐实 429 静默丢。
- **定性**:spec 明文推迟


### 7.4 双记忆系统

**已核实的现状事实**

1. 本地层存储:`~/.aliang/memory/<slug>.json`,slug=项目路径白名单字符化并截 120 字符(app/http/services/agent_ai_agentcore_memory.go:66-93);进程内单例 store+单把全局锁(:55-60)。
2. 本地层上限:单项目 100 条(agentCoreMemoryCap,agent_ai_agentcore_memory.go:24)、单条 500 字符(:28)、提取对账清单 top20(agentCoreMemoryDedupListCap,:32)、注入预算 6000 字符(:35)、提取输出 max_tokens 4096(:551)。
3. 抽取 prompt agentCoreMemoryExtractSystem(agent_ai_agentcore_memory.go:723-728):只提取「项目约定、用户偏好、环境事实、踩坑教训」四类,禁密钥/一次性任务细节/代码/闲聊,输出 {"ops":[{op:add|update,id,content}]};全文没有单条长度约束。
4. 抽取调用:同端点同模型(effort low→归一 run.effort→无,进程锁存,agent_ai_agentcore_memory.go:578-634);输入=本轮用户文本与助手结论各截 4000 字符(:769)+top20 既有条目清单(:780-787);60s 超时 detached(:793-808);只有失败分支有 Warn,成功路径无日志无指标。
5. 读侧:system prompt `<memory>` 块按 last_hit_at 降序注入,6000 字符预算,遇第一条放不下即 break,注入后异步 touch 刷新 last_hit_at(agent_ai_agentcore_memory.go:419-453);满员按 recency(last_hit_at 回退 created_at)LRU 淘汰(:259-275)。
6. 开关默认开:EffectiveAgentCoreMemoryEnabled nil=true(processor/config/types.go:912-922);字段注释明写「只作用于 agentcore 内核」(types.go:855-858)。
7. 内核覆盖:本地层注入点仅 app/http/services/agent_ai_agentcore.go:715(主 run 与子 agent 共用,子 agent 经 agent_ai_agentcore_subagent.go:258),提取点仅 agent_ai_agentcore.go:2017。claude CLI 收尾 agent_ai_run_cli.go:439 与 codex 收尾 agent_ai_codex_proto.go:1344 都只有 m.appendAssistantHistory,既无本地提取也无 OpenViking capture。
8. OpenViking capture 与本地提取同点相邻触发:openvikingCaptureAsync(run.sessionID, agentCoreLastUserText(messages), assistantOutput)(agent_ai_agentcore.go:2019-2023);MCP 载荷仅 {messages:[user,assistant]}(agent_openviking_capture.go:91-101、:139-148),单条正文截断 32KB(:40),projectPath 不在函数签名内(:62),sessionID 只用于日志(:104)。
9. capture 三个静默跳过条件均 return nil 不留日志:未启用(agent_openviking_capture.go:79-81)、拨测连续失败≥3(:82-86)、注册表无条目(:87-90);只有成功才打 Info(:104)。
10. `<openviking-context>` 剥离正则 openVikingContextBlockRe(agent_openviking_capture.go:43-44)在全仓无生成方(grep 仅命中 capture.go:13 注释与 :44),是孤儿防线。
11. OpenViking 接线:boot 自愈 app/agentruntime/server.go:109(EnsureOpenVikingMatchesConfig)/:112(StartOpenVikingProbe);ensure 写 `~/.aliang/mcp.json`(路径 agent_mcp_registry.go:67-68)+`~/.claude.json`+codex 托管块(agent_openviking.go:51-202);managed 凭据拨 AgentBaseURL()+/api/agent/openviking/credential(:108-157);默认开(types.go:1024-1033)。
12. 工具面:exclude 6 个管理类工具(agent_openviking.go:45-47);spec 自述保留 21 个数据面工具、占 agentcore 128 工具预算约 16%(docs/superpowers/specs/2026-11-17-openviking-integration-phase2.md:105;agentCoreMCPToolCap=128,agent_ai_agentcore_mcp.go:32)。
13. spec 关键约定:回合前自动 recall 注入=非目标(phase2.md:21);「与现有 `<memory>` 层重复沉淀」的缓解=「共存期 prompt 标注来源优先级;验收线 2 过后拍板切换(memory_enabled=false 即完成替换且可回滚)」(:173);实施闸门=四条验收线全过(:36、:180)。
14. 时间线(本地 git log):本地层 5076af14…1f471fb3 于 2026-11-09~11-10 落地;OpenViking Phase2 落地 0829febd 2026-11-20 22:53;默认开翻转 995143a8 2026-11-27 10:13;credential 基址修复 889338b3 2026-12-04 02:07。
15. dogfood 证据口径(docs/superpowers/specs/2026-11-20-openviking-dogfood-evidence.md):验收线 1 的 9/10 基于 16 份手工策展文档(:7-8、:13);验收线 2 成本只算一次性摄取 346,290 tokens,收益为「9 次命中×保守 10k tokens」估算(:32-35);验收线 3 两周时钟自 11-20 起算(:39);验收线 4 三内核回归待装机(:43)。
16. 本机(dogfood 机)线上态:`~/.aliang/mcp.json` 不存在;`~/.claude.json` mcpServers 15 项(aliang-peer/aliangboard/blender-mcp/chrome-devtools/codegraph/context7/glm-camp/ida-pro-mcp/kicad/playwright/rea/sequential-thinking/serena/unreal-mcp/vibe_kanban)无 openviking;~/.aliang/agent/agent.log{,.1,.2,.3} 共 47 行「openviking: startup heal failed … managed 铸 key 未就绪:跳过本 boot: credential endpoint status 404」(11/27×6、11/28×37、12/03×4,末次 2026/12/03 18:40:40)。
17. 本机运行进程:core pid 94066 启动于 2026-12-03 18:40:07,二进制 alianggate-background/scripts/build-pkg/payload/Applications/Aliang.app/Contents/MacOS/aliang mtime 12/03 18:39,早于修复提交 889338b3(12/04 02:07)。
18. 本机本地层数据:~/.aliang/memory/ 4 个项目文件共 105 条,source 全为 extract(0 条手动);alianggate 项目 66 条/16,780 字符(next_id 67,created 最早 2026-11-13、最新 2026-12-05,均长 254);按注入算法重放仅 20 条可入 prompt,46 条被饿死,其中 39 条最近命中时间早于 2026-12-01,入 prompt 的 20 条 last_hit_at 全为 2026-12-05。
19. 本机提取失败日志:7 次「提取输出非合法 JSON(放弃本次)」,其中 3 次摘要把 id 输出成字符串(2026/11/24 15:25:30 id "54";2026/12/05 00:31:44 与 00:52:21 id "19");2 次「提取 add 超限丢弃 len=934」(12/05 12:34:59);1 次「提取调用失败」;满员淘汰 0 次、update 未命中 0 次。
20. 本机会话 journal(~/.aliang/ai-sessions/,83 个 .jsonl):end 记录 261 条(success 171/error 84/stopped 6),头行字段为 kind/created_at/model/project_path/session_id/origin/effort/approval_mode,无内核标识。
21. 线上 OpenViking(k8s nursor,pod openviking-6959dd4447-chfg8):/app/.openviking/data/viking/aliang/user/ 下 5 个身份(1、aliang、claude-code、dev-57ccfaa0、dev-7d2329d3);站长托管身份 user/1(2026-12-04 08:02 建)名下仅 1 个会话 mcp-store-3b6be40871fa(.meta.json: total_message_count=2、commit_count=1、llm_token_usage.total_tokens=15252、memories_extracted total=2)与 2 个记忆文件(preferences/user/写作任务输出方式.md 398B、entities/软件技术/kubernetes.md 3171B)。
22. 线上其余 remember 会话的 llm_token_usage.total_tokens:6501/7685/8238/8736/9076/10127/14235/15799,另有多次 extracted total=0;embedding_token_usage 字段恒为 0,但 vectordb/context/index 的版本时间戳与 capture 同步刷新(2026-12-06 01:42),不能据此判定「无向量」。
23. 上游 v0.5.5 源码:FastMCP(…, stateless_http=True)(openviking/server/mcp_endpoint.py:262-266);remember(messages: list[StoreMessage]) 每次调用新建会话 session_id = f"mcp-store-{uuid…}" 并立即 commit_async,工具描述定位为「Use when the user says 'remember this'…」的主动调用(:1483-1500)。URL https://github.com/volcengine/OpenViking/blob/v0.5.5/openviking/server/mcp_endpoint.py#L1483-L1500
24. 上游 main 文档(新于 v0.5.5,仅作参考):官方 hook 插件默认「每次提问召回相关上下文,随这次提问交给模型」,以 `<openviking-context>` 包裹注入(docs/zh/agent-integrations/16-capability-reference.md:34、:262;examples/agent-hook-plugin/hooks/hooks.json 的 UserPromptSubmit 钩);全部工具定义随每个请求发送,约 3,500 input tokens(docs/zh/guides/06-mcp-integration.md:90)。
25. UI 落点:OpenVikingSettings 与 AgentMemorySettings 同在 aliangcode tab(app/website/src/components/settings/agent/AgentPage.vue:82-89、:108-115),同用 material 图标 psychology(OpenVikingSettings.vue:9、AgentMemorySettings.vue:11);文案在 app/website/src/i18n/zh.js:787-811(openViking_*)与 :1701-1726(agent_memory_*),en.js 同行号。
26. 文案要点:zh.js:789 openViking_description=「默认开启(托管模式):你的对话与排查知识会沉淀到 OpenViking 账户,跨设备检索共享。…」;zh.js:1702 agent_memory_hint=「AliangCode 内核的跨会话记忆:按项目提取与手动维护,注入系统提示。…」;两段都未说明「只有 AliangCode 内核会自动写入」「OpenViking 内容不会自动注入、需模型调用 find/search」以及两卡关系。
27. CLAUDE.md/auto-memory:全仓无生成或维护代码,仅 slash 命令描述(agent_slash_commands.go:423 /init「让 Claude 分析项目并生成 CLAUDE.md」、:389 codex init 生成 AGENTS.md);agentcore system prompt(agent_ai_agentcore.go:686-729)只含 env/`<memory>`/session-context/option prompt,不读 CLAUDE.md 或 AGENTS.md;claude 默认档 sanitized=`--setting-sources user`(agent_ai_claude_policy2.go:80-88、agent_ai_claude_policy.go:39-51);审批层专门为 Claude Code auto-memory 目录开豁免(agent_approval_policy.go:595-602、:627-634、:790-818)。
28. 本机第三套记忆:~/.claude/projects/-Users-mac-MyProgram-GoProgram-nursor-alianggate/memory/ 有 235 个文件,MEMORY.md 16,106 字节/130 行;~/.claude/projects/ 102 个项目目录中 34 个带 memory/;对照 ~/.aliang/memory/ 仅 4 个项目文件。
29. 本地记忆 spec 前提与非目标(docs/superpowers/specs/2026-11-09-agentcore-memory-design.md):「agentcore(AliangCode)是唯一全盲内核:claude CLI 自带 auto-memory、codex 读 AGENTS.md」(:9);非目标含全局级跨项目记忆(:23)、向量检索/embedding「全量注入够用」(:24)、claude/codex 内核记忆「各自原生已具备」(:27)、跨设备记忆同步(:28);:120 称「全量注入…字符预算 6000,超限从尾部截断」,而 :101 自述满库为 5 万字符。
30. 两份 spec 互不引用:2026-11-09-agentcore-memory-design.md 全文无 OpenViking;phase2.md 只在 :21 与 :173 提到现有 `<memory>` 层。
31. OpenViking pod 访问日志尾部(2026-12-06 03:27-03:42 UTC,约 400 行)以健康探测为主,期间 3 次客户端握手(POST /mcp 400 → POST 200 → GET 200 → POST 202 → ListToolsRequest),窗内未见 CallToolRequest;首个 400 的成因在访问日志中不可见,未深究。

**核查者对事实的更正**

- 时间线「本地层 5076af14…1f471fb3 于 2026-11-09~11-10 落地」不精确:git log --reverse -- agent_ai_agentcore_memory.go 显示首落地区间为 5076af14(11-09)…c248b7ff(11-10),含 cbdc3a98/ac56ba0d/fc3b3b9b/4f82685d;1f471fb3 是 2026-11-28 的 endpoint 解析收拢批(顺带改该文件 24 行),不属于首落地。
- 「2 次『提取 add 超限丢弃 len=934』(12/05 12:34:59)」不实:本机日志超限丢弃共 4 次——add len=934(2026/12/05 12:34:59)、add len=514(2026/11/24 14:09:12)、update id=52 len=778(2026/11/25 13:47:04)、update id=57 len=572(2026/11/25 16:37:00)。
- 「站长本机 OpenViking 从未接线」(dual-memory-2 标题/推论)不实:本机 83 个 ~/.aliang/ai-sessions/*.jsonl 中有 mcp__openviking__* 调用 61 次(11/17×59 诊断会话 local-mwl6wqyvv5ysrg;11/19 ai_7lgwZjPS1lDF 1 次 remember;11/20 ai_7HkSWjxn87lx 1 次 find),agentcore 经 agent_ai_agentcore_mcp.go:120-135 读 ~/.claude.json 顶层 mcpServers——即 phase2.md:7 所述 Phase 1 手工条目曾在位;OpenViking 侧 claude-code 身份 7 会话(末次 2026-11-20T06:35)、aliang 身份 5 会话(11/17)。准确表述=托管接线自默认开以来从未成功,手工接线已被摘除。
- 「全部工具定义随每个请求发送,约 3,500 input tokens(docs/zh/guides/06-mcp-integration.md:90)」不可复现:main(最新提交 2026-12-03 ed367d76)与 v0.5.5 两版该文档第 90 行均为 OpenCode 配置段,全文无「3,500」;15-agent-plugins.md / index.md / 16-capability-reference.md 亦未命中。该数字应标为未核实。
- AgentMemorySettings.vue 路径:实际为 app/website/src/components/settings/AgentMemorySettings.vue(不在 settings/agent/ 子目录),:11 psychology 图标属实。
- 「本机运行进程:core pid 94066」措辞:pid 94066 是 build-pkg 路径下无参数的伴生父进程,AI 管理器/openviking ensure 住 pid 94069 `aliang agent`(pidfile=94069,启动 12/03 18:40:08,boot 日志 18:40:40 吻合);另有系统级 /Library/Application Support/one.aliang.aliang/aliang core pid 530(12/02 15:21 起,root 服务,不跑 AI 管理器)。
- dual-memory-6 deferral_note「使用上游的 tags 能力」对部署版本 v0.5.5 不成立:remember(messages)、write(uri,content,…)、search(…) 均无 tags 参数(mcp_endpoint.py:1483/:1519/:662),tags 仅 add_resource 有(:1762);search 的 tags 为 main 分支能力。
- 「phase2.md 只在 :21 与 :173 提到现有 `<memory>` 层」不完整::35(capture 触发「与现有记忆层同纪律」)与 :98(触发门「与现有记忆层同门」)亦提及,只是未用 `<memory>` 字面。
- 引用行号为工作区(含未提交 +142 行 types.go 改动):processor/config/types.go HEAD 对应 MemoryEnabled :740-742、EffectiveAgentCoreMemoryEnabled :798、EffectiveOpenVikingEnabled :911;app/agentruntime/server.go HEAD 对应 :105/:108(工作区 :109/:112)。未提交改动(assistant/MASA 配置段)与 OpenViking/记忆无关。
- Pod 访问日志尾部窗口(2026-12-06 03:27–03:42 UTC)未能复核(日志接口 32KB 截断);可复核的 03:48–04:05 UTC 窗口形态一致:100.64.1.68 每 ~10s GET /health 为主、100.64.1.103 每 10min GET /health(03:52:05/04:02:05,与 agent 端 openVikingProbeInterval=10min 吻合,说明至少一台设备注册表条目在位)、03:59:19 三次 127.0.0.1 POST /mcp 403、04:03:28 一次 GET /mcp 401;ListToolsRequest 细节不在 uvicorn access log 内,无法证实。

#### dual-memory-1 · P0 · 明文推迟

**读写能力错位:能跨设备的层没有自动读路径,有自动读的层不跨设备且只服务 agentcore 内核**

- **论断**:两层名义上按「内核×范围」分工(本地 `<memory>`=agentcore 项目级自动注入;OpenViking=跨设备记忆面),但读侧能力完全不相交。OpenViking 里沉淀的内容只有模型自愿调用 find/search 才会被看到(回合前自动 recall 被 spec 列为非目标),它对模型的常驻形态只是每个请求随工具表下发的约 21 个工具定义;而唯一每回合自动注入的本地层只在 agentcore 内核生效、按本机项目路径存文件、不同步。claude CLI 与 codex 两个内核从产品处得不到任何自动记忆读或写。
- **影响**:「装了 OpenViking 就等于有了 harness 记忆」的预期在产品里不成立:写进 OpenViking 的内容默认对模型不可见,除非它恰好想到去调工具;真正每回合自动生效的只有本机 agentcore 的 `<memory>`。站长在 claude 内核、手机或另一台设备上得到的自动跨会话记忆为零。总判断:两层名义互补,实际是写侧重复(见 dual-memory-3)、读侧互不覆盖、认知上互相稀释(见 dual-memory-7)。
- **定性**:spec 明文推迟。核查注:推迟≠没问题:对用户仍是核心缺口。补充:v0.5.5 已内置 search(mode="context")「injection-ready, token-budgeted context block…cross-turn deduplication」(openviking/server/mcp_endpoint.py:662-693),回合前 recall 并不依赖上游新版本,非目标理由「避免双份烧 token」可用 max_tokens/dedup_turns 约束,从未评估。引用行号为工作区(含未提交改动):types.go HEAD 对应 :740-742(MemoryEnabled)/:798(EffectiveAgentCoreMemoryEnabled)/:911(EffectiveOpenVikingEnabled),server.go HEAD 对应 :105/:108。

#### dual-memory-2 · P0 · 核查修正

**站长本机 OpenViking 从未接线:写路径双重静默,体感里的「记忆」全部来自本地层**

- **论断**:站长本机的托管接线自默认开(11-27)以来从未成功:47 次 credential 404 跳过、在跑二进制(12-03 18:39)早于修复提交 889338b3(12-04 02:07)、~/.aliang/mcp.json 不存在、claude.json 无条目 → capture 每回合静默 no-op 零日志(日志窗 11-26 起 0 条 capture committed);服务端 user/1 仅 1 会话(12-06 01:41 UTC,来源非本机)。此前 Phase 1 手工接线曾在本机在位(11/17–11/20 journal 61 次 mcp__openviking__* 调用),11/20 后被摘除。因此站长自 11-27 起体感到的自动记忆全部来自本地 `<memory>` 层,OpenViking 对站长本机贡献为零——这一定性成立,但「从未接线」应改为「托管接线从未成功、手工接线已被摘除」。
- **影响**:自默认开(11-27)以来,站长每个 agentcore 成功回合都触发两条旁路:本地提取正常落盘,OpenViking capture 全部静默丢弃。站长以为已沉淀到 OpenViking 的对话在服务端并不存在,「跨设备」卖点对站长本人为零;任何基于站长体感的评估,实际只是在评估本地层。
- **定性**:疏漏(无推迟记录)。核查注:P0 对站长机成立;非站长机至少一台注册在位(pod 日志 100.64.1.103 每 10min GET /health,与 openVikingProbeInterval=10min 吻合)。「pid 94066 core」措辞:94066 是伴生父进程,AI 管理器在 pid 94069 `aliang agent`;另有系统级 /Library/Application Support/one.aliang.aliang/aliang core pid 530(12/02 起,root 服务,不跑 AI 管理器)。

#### dual-memory-3 · P1 · 核查确认

**同一钩子双写、两套互不知情的抽取策略:spec 的「共存期来源优先级」与收敛切换零代码痕迹,默认开还先于自家验收闸门**

- **论断**:两条旁路挂在同一个成功收尾点、吃同一份输入(本轮用户文本+助手正文),OpenViking 接线正常时每个 agentcore 成功回合触发两次 LLM 抽取(本机同模型一次+服务端 VLM 一次)。两边抽取策略互不相同且互不引用:本地 prompt 限定四类、禁一次性细节;OpenViking 服务端对两条消息的孤立片段做 entity/preference 抽取。spec §12 写的缓解「共存期 prompt 标注来源优先级」和收敛路径「验收线 2 过后拍板切换 memory_enabled=false」在代码里没有任何痕迹;实际发生的是在自家闸门未过时先落地并默认开。
- **影响**:两层不是互补而是写侧重复、策略互斥:同一回合本地层判定「不值得记」的内容,OpenViking 可能存成百科条目或过度泛化的偏好;本地层沉淀的项目事实 OpenViking 又未必收。成本上每个 agentcore 成功回合付两次抽取(本机侧输入上限约 1.4 万字符:top20 清单实测 5,896 字符+双 4000 字符正文;服务端侧 6.5k–15.8k tokens),读侧却只有本地层自动生效。由于没有任何收敛开关与代码联动,后续想关哪一层都只能整体关停:关 OpenViking 丢跨设备,关 memory_enabled 丢唯一自动注入。
- **定性**:疏漏(无推迟记录)。核查注:「闸门」措辞偏强:phase2.md §4 表把它记为决策,但 §13.1 仍列为未决问题「(建议:是)」,spec 状态行为「待评审拍板」——闸门本身从未被正式追认,实施与默认翻都未回头补记;TODOS.md:196-210 无相关追认。两层抽取策略互斥的定性成立(本地禁「一次性任务细节」,服务端恰把一次性指令存成偏好)。

#### dual-memory-4 · P1 · 核查确认

**本地层「全量注入」名不副实:6000 字符预算只装得下三成,其余条目写了却永远读不到**

- **论断**:注入按 recency 排序、遇第一条放不下即 break,并且只对已注入条目刷 last_hit_at——最近命中的约 20 条每回合被刷新、恒占头部,其余条目永不注入、永不被 touch(富者愈富),满员时优先被 LRU 淘汰。站长本机 alianggate 项目 66 条里 46 条(70%)处于「仪表盘可见、模型不可见」状态;4 个项目共 105 条全部来自自动提取,0 条手动。
- **影响**:记忆卡显示 66 条,模型实际只见过 20 条。用户确认或修正过的旧事实一旦跌出前 20 就等于被删除,随后还会被 LRU 真删——这是「明明记住了却反复踩坑」的直接来源,也让「容量 100 条」在实践中成为一个写多读少的仓库。
- **定性**:疏漏(无推迟记录)。核查注:措辞需精确:「其余条目永不注入、永不被 touch」应限定为「被挤出窗口的旧条目永不回归」——新 add 条目 created_at=now 必进头部(7 条 12-05 last_hit 的饿死条目即顶出实证),窗口并非冻结而是单向流失。非明文推迟:spec 只分别写了「6000 截断」与「注入即 touch」,从未讨论二者叠加的富者愈富反馈;spec:171 测试计划也只测「6000 预算截断」不测饿死。

#### dual-memory-5 · P1 · 核查确认

**本地抽取静默丢批:严格 id int 遇字符串 id 整批丢弃、不记解析错误、prompt 未告知 500 字符上限导致超限整条丢**

- **论断**:提取结果解析是 all-or-nothing:agentCoreMemoryOp.ID 是 int,模型把 id 输出成字符串即 json.Unmarshal 失败,整批 ops(含合法的 add)被丢弃;日志只打 200 字符摘要、不打 err;抽取 prompt 从未告知单条不超过 500 字符,超限条目被整条丢弃而非截断。站长机日志 7 次「非合法 JSON」中 3 次可直接归因于字符串 id,其中对 id 19 的同一修正连续两个回合丢失。成功路径零日志零指标,调用次数与空 ops 率无从得知。
- **影响**:这是唯一实际在工作的记忆层,却在模型输出轻微不合规时整批丢失修正,且丢得不可诊断。配合每个成功回合必付的一次同模型调用,形成「花了钱、丢了数据、查不出」的组合。
- **定性**:疏漏(无推迟记录)。核查注:两处修正:①超限丢弃实为 4 次非「2 次 len=934」——add len=934(12/05 12:34:59)、add len=514(11/24 14:09:12)、update id=52 len=778(11/25 13:47:04)、update id=57 len=572(11/25 16:37:00),说明超限是常态而非偶发;②「对 id 19 的同一修正连续两回合丢失」属实但性质更糟:id 19 现存内容为「steer 恢复委托最终实现细节…」(created 11-13T11:59:20Z,last_hit 11-15),与 update 内容「三端模型洗回 bug」无关——丢掉的是误靶向 update,若字符串 id 解析通过将覆写无关条目(见 missed M2)。日志窗为 agent.log.3～agent.log(≈11/14–12/06),7 次为窗内计数。

#### dual-memory-6 · P1 · 核查确认

**scope 错配:capture 不带项目/设备/会话上下文,remember 每次新建一次性会话,OpenViking 里的事实无项目归属**

- **论断**:本地层按项目路径分文件(天然带项目 scope),OpenViking 按用户(scope=账号 key)。capture 的 remember 载荷只有两条 message,既不含 projectPath 也不带 session_id 或 metadata;上游实现为每次调用新建 mcp-store 会话并立即 commit,抽取器只看到孤立的单回合片段,产出的记忆文件字段里没有项目或设备标签。结果是跨项目事实混进同一用户空间,而 find 没有项目过滤可用。
- **影响**:OpenViking 对「这个项目的约定是什么」类问题给出的是全账户混合结果,既可能串项目,抽取器也缺乏上下文判断「这是项目 A 的临时状态还是长期事实」;换设备后检索到的不是「本项目的记忆」,而是无标签碎片,跨设备卖点进一步打折。
- **定性**:疏漏(无推迟记录)。核查注:deferral_note 中「使用上游的 tags 能力」对 v0.5.5 不成立:v0.5.5 的 remember/write/search 均无 tags 参数(tags 仅 add_resource 有,mcp_endpoint.py:1762/1829);search 的 tags 是 main 分支能力。v0.5.5 可行 scope 手段=正文前缀项目路径,或 find.target_uri(:602-608)配合按项目分 URI 写入。「find 没有项目过滤可用」在效果上成立(有 target_uri 但数据无项目分区可用)。

#### dual-memory-7 · P2 · 核查确认

**用户认知与体系边界:两张同图标的记忆卡互不解释,真正最厚的记忆(Claude Code 原生 auto-memory)游离在两套体系之外**

- **论断**:设置页 aliangcode tab 同时摆「OpenViking 跨设备记忆」和「记忆」两张卡,同一 psychology 图标,文案互不引用:OpenViking 卡说「你的对话与排查知识会沉淀…跨设备检索共享」,却不说只有 AliangCode 内核会 capture,也不说内容不会自动注入;记忆卡只说「AliangCode 内核的跨会话记忆」。产品自身不生成也不维护 CLAUDE.md,agentcore 内核不读 CLAUDE.md,claude 内核默认 sanitized 档不加载 project scope——站长同一项目下最丰富的记忆是 Claude Code 原生 auto-memory,两套产品记忆层都读不到它。
- **影响**:用户无法从界面得知「记忆」是自动生效的项目事实、「OpenViking」是需要模型主动查的跨设备归档,自然把后者当成 harness 本身。产品两套记忆加起来的有效厚度,还不如站长手工用 Claude Code 攒下的原生记忆,而后者既不跨设备,也不被 agentcore 或 OpenViking 复用——这是两层互相稀释的第三重表现。
- **定性**:spec 明文推迟。核查注:判 CONFIRMED 而非原 deferral=deliberate:本条主旨(两张同图标记忆卡互不解释、文案承诺「沉淀/跨设备检索共享」与实际「仅 agentcore 写入、不自动注入」的落差)无任何推迟记录;仅子项「不为 claude/codex 内核另建记忆」是 memory-design.md:27 的非目标;「产品两层都不读 Claude 原生 auto-memory」既非目标也非设计决策,属未审视空白。AgentMemorySettings.vue 路径在 components/settings/(不在 agent/ 子目录)。

**核查者补充(finder 未提出)**

- [P1] 默认关态清理会静默摘除指向平台默认入口的手工/BYO 条目——站长 Phase 1 手工接线极可能即由此丢失:app/http/services/agent_openviking.go:270-281 cleanupOpenViking → :285-314 cleanupOpenVikingClaude(`if !owned && !openVikingLooksOurs(cur) { Warn; return nil }; delete(servers, openVikingManagedServerName)`)→ :317-328 openVikingLooksOurs=`type=="http" && (url==config.OpenVikingDefaultEndpoint || url=="")`。0829febd(2026-11-20 22:53)起 EffectiveOpenVikingEnabled nil=off,每次 boot 都走 cleanupOpenViking(该版 :65-69、:252-295 同逻辑),删除「ours」形态条目时零日志(仅 BYO 保留分支有 Warn)。phase2.md:7 自述 Phase 1 手工注册形态恰为 `~/.claude.json mcpServers.openviking` 指向 https://openviking.aliang.xin/mcp(=OpenVikingDefaultEndpoint,types.go:1009)。时间线吻合:本机 journal mcp__openviking__* 调用止于 11/20,OpenViking 侧 aliang/claude-code 身份会话止于 11/20,现 claude.json 无条目、mcp.json 不存在。违反 spec §2/§7.2「不覆盖不劫持」;等级=代码路径已核实+时间线吻合,日志无痕,人工删除不能完全排除(推测)。
- [P1] 记忆 update 误伤面:app/http/services/agent_ai_agentcore_memory.go:669-689 update 按 id 直接覆写 content+刷新 last_hit_at,不校验目标条目与内容是否相关,也不限定 id 必须出自本轮对账清单(:780-787 只给 top-20)。实证:12/05 00:31:44 与 00:52:21 两次 `"id":"19"` update 内容为「三端模型洗回 bug…」,而 id 19 现存内容是「steer 恢复委托最终实现细节(spec §4.4…)」(created 2026-11-13T11:59:20Z,last_hit 11-15,现属 46 条被饿死条目之一)——本次因字符串 id 解析失败才未覆写;宽松解析修复(建议项)若无 id 白名单约束,会把这类误靶向变成静默覆写无关事实。
- [P2] 对账清单与注入清单是同一 top-20(agent_ai_agentcore_memory.go:780-787 与 :423-439 同源同序):被挤出窗口的 46 条既不注入也不进对账,LLM 只能以 add 重复沉淀(memory-design.md:101 自认「预算外条目不参与对账(只能被 add,残留重复由 LRU 自然收敛)」),与 dual-memory-4 叠加后「容量 100 条」实际是写多读少仓库;本机 update 未命中 0 次、满员淘汰 0 次说明该收敛路径从未被真实行使。
- [P2] 回合前 recall 并不被上游版本阻塞:部署的 v0.5.5 已提供 search(mode="context")——docstring「returns an injection-ready, token-budgeted context block and supports category quotas, purpose presets, detail tiers, cross-turn deduplication, peer scoping, and optional rewriting」(openviking/server/mcp_endpoint.py:662-693,参数 max_tokens/dedup_turns/exclude_uris),且 FastMCP stateless_http=True(:262-266)允许宿主像现有 capture 一样无握手直调。phase2.md:21 的推迟理由「避免与 `<memory>` 双份烧 token」从未按这些现成约束评估。
- [P2] 子 agent 放大效应:agent_ai_agentcore_subagent.go:258 `agentCoreSystemPrompt(b.projectPath)` 使每个子 agent 的 system prompt 各带最多 6000 字符 `<memory>` 块,且每次组装都经 agent_ai_agentcore.go:715→memory.go:441-450 异步 touch 全部 20 条——并行子 agent(默认 2,可配至 8,types.go:1541 agentCoreSubagentMaxParallelDefault)成倍放大 token 成本与「富者愈富」;memory-design.md:109 仅以「prompt 代价小」带过,无实测。
- [P2,跨维度] exclude 清单漏掉 privacy_resolve:agent_openviking.go:45-47 只排除 list_users/list_groups/get_acl/set_acl/privacy_tree/privacy_upsert;v0.5.5 共 27 个 @mcp.tool(mcp_endpoint.py),保留的 21 个「数据面」工具里含 privacy_resolve——docstring「Turn an {{ov_privacy:...}} placeholder into its actual API key or token…Use the returned value in the API's Authorization header」(凭据揭示),以及 forget(_RETRY_SAFE_DESTRUCTIVE)、invoke_mcp_tool(_OPEN_WORLD_DESTRUCTIVE)。本机 11/17 诊断会话 journal 里 agentcore 曾实际调用 mcp__openviking__privacy_resolve×1、forget×6(Phase 1 key 时期)。注入内容若被诱导,可把用户隐私库凭据拉进模型上下文;当前 user/1/privacy 仅 .overview/.abstract,属潜伏面。
- [P3,推测] remember 的 assistant 消息是整 run 全部文本段拼接:agent_ai_agentcore.go:1660-1662 `appendAgentAIHistoryCapture(&output, text)` 收每个文本回调,:1997 `assistantOutput := output.String()`,再原样进 capture.go:95-96 与提取 :769——多工具回合里的过渡叙述(「我先看 X」)与最终结论一并上传/提取,与 capture.go:38-39「记忆抽取吃的是要点,不是全文」的注释意图相悖;未实测噪音占比。


### 7.5 生命周期事件覆盖

**已核实的现状事实**

1. 【范围声明】仓库根=/Users/mac/MyProgram/GoProgram/nursor/alianggate;下文 file:line 均经 Read/grep 逐条核对(只读审计,未改任何文件,未调用任何 OpenViking 写工具)。站长预侦查线索 5 条全部核实成立,并新增 4 条线上事实(见【本机数据】)。
2. 【事件表·boot/凭据落地】位置: /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/agentruntime/server.go:109 `services.EnsureOpenVikingMatchesConfig()`;authChanged 补跑 /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_service.go:1038-1043;仪表盘显式 apply /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/handlers/agent_handler.go:1067-1079。| OV 行为:写(接线=统一 MCP 注册表+~/.claude.json+codex 托管块,不是记忆数据);失败只 Warn 并「跳过本 boot」(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_openviking.go:51-55,85-89),全仓非测试代码仅上述 3 个调用点,无周期重试。| 可挂点:接线成功后可顺带做一次会话级预热。| 参照:无对应事件(接线是前置);上游把写失败放离线队列保留 7 天。
3. 【事件表·会话 create】位置: /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_session_flow.go:15-316——initial_context(:55,:64-71)、is_goal_fork(:56)、resume/source_session_id(:52)、transcript(:59);已有会话分支 `existing.initialContext = initialContext` 无条件覆写(:201),且聊天页每条消息前都重发 create(:123-126 注释)。| OV 行为:无读无写。| 可挂点:会话级上下文槽 `<session-context>`(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:721-725);注意不能把 recall 塞进 initialContext(会被下一次 create 冲掉),应放 per-run 重算的 system prompt。| 参照:SessionStart→一次性注入 `<openviking-context source="session-start">`(用户画像+记忆索引+技能目录),resume 时画像未变不重发。
4. 【事件表·用户提问提交】位置: message() /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_session_flow.go:318-692;prompt 旁路 coordPromptTap(:417-419,未提交的 MASA 模块);runUserMessage /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_run_msg.go:19-109(appendUserHistoryLocked :64-69、buildAgentAIPrompt :73)。| OV 行为:无读。| 可挂点(低成本):① agentCoreMessages 末条 user 前置(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:752-808);② system prompt 槽(与 &lt;memory> 并列);③ LoopHooks.PrepareRequest(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/agentcore/loop.go:87,每次 LLM 调用前);claude CLI 走 per-run `--settings` hooks(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_claude_hook.go:216)加 UserPromptSubmit,回调本机环回端点(先例 /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/agentruntime/server.go:240)。| 参照:UserPromptSubmit→以用户原话调 search(mode=context),结果包成 `<openviking-context>` 经 additionalContext 注入,会话内 5 条消息去重,Claude Code 事件预算 20s。
5. 【事件表·system prompt 组装(agentcore)】位置: agentCoreSystemPromptWithContext /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:686-729 = 基础提示 + &lt;env>(:701-711) + &lt;memory>(:715,本地记忆层) + &lt;session-context>(:721-725) + option 提示(:727);每 run 重算,不随压缩丢失。| OV 行为:无读。| 可挂点:在 &lt;memory> 旁加带预算的 &lt;openviking-context> 槽。| 参照:Hermes/OpenClaw 把记忆放 system prompt 或每次模型调用前;Claude Code 走 UserPromptSubmit。
6. 【事件表·run start】位置: runCLI /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_run_state.go:223-314(codex :261-274 / agentcore :284-288 / claude CLI :290-313);agentcore 入口在门禁全过后落 journal 头行+user 行(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:1575-1583)。| OV 行为:无。| 可挂点:runCLI 是三内核汇聚点,适合放内核无关的读点。| 参照:无独立事件。
7. 【事件表·turn end(agentcore)】位置: LoopHooks.OnTurnEnd /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/agentcore/loop.go:96 → 宿主 /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:2240-2255 → journal appendAssistantTurn(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore_journal.go:727-758,含 text+thinking+tools)。| OV 行为:无写。| 可挂点:已有 journal seq 单调游标(同文件 :1166-1169),适合「按游标增量 capture」而非每回合发请求。| 参照:Every turn end capture——解码宿主 transcript、cursor.capturedTurnCount 增量,工具调用与结果一并进 batch。
8. 【事件表·tool 调用 post(agentcore)】位置: LoopHooks.OnToolCall /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/agentcore/loop.go:140 → /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:2280-2293 → journal appendTool(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore_journal.go:777-796:成功只存 summary,失败才存 ≤2000 rune result);无 pre 钩子,审批走 Approve 回调(agent_ai_agentcore.go:1921-1926)。| OV 行为:无。| 可挂点:capture 应带上工具轨迹;读面可做 PreToolUse 的 viking:// 守卫。| 参照:PreToolUse(Read|Glob|Grep|Edit|Write|Bash) uri-guard + PostToolUse:Read skill-experience;服务端把 >20,000 字符工具输出单独存档。
9. 【事件表·审批】位置: Approve 回调 /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:1921-1926;claude 走 approval-hook HTTP(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/agentruntime/server.go:240 + /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_approval_api.go:27-40);journal approval 行(agent_ai_agentcore_journal.go:1129-1142)。| OV 行为:无。| 可挂点:无记忆价值;但「approval-hook 环回端点+per-run token」是现成的宿主↔内核钩子通道,可复用给记忆钩子。| 参照:无。
10. 【事件表·steer 插话】位置: /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_steer.go:75,:293;内核侧 GetSteeringMessages/GetFollowUpMessages(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:2230-2235)。| OV 行为:无;steer 文本也不进 capture——capture 的 user 文本取 run 前快照的末条 user(agentCoreMessages 调用 :1561 + agentCoreLastUserText /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore_memory.go:814-832)。| 可挂点:每次取 steer 都是一次潜在 recall 时机。| 参照:Hermes 每次模型调用前 recall;共享流只在 prompt 事件 recall。
11. 【事件表·stop/中断/失败】位置: stop() /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_run_msg.go:513;中断收尾 /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:1945-1965(journalPartialAssistant);失败收尾 :1970-1994。| OV 行为:无写(有意,agent_openviking_capture.go:9-10)。| 可挂点:中断前已落的 turn/tool/partial 行都在 journal,可按游标 capture。| 参照:Stop 钩子照常 capture;Kimi 的 Interrupt 等价 SessionEnd 做 capture+commit;只有 kill -9/崩溃才丢。
12. 【事件表·run 成功收尾(agentcore)=唯一 OV 写点】位置: /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:2003-2033:appendAssistantHistory(:2004)+agentCoreMemoryExtractAsync(:2017)+openvikingCaptureAsync(:2022-2023)。| OV 行为:写——MCP tools/call remember,payload 恒为「末条 user 文本 + run 级 assistant 文本」2 条(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_openviking_capture.go:91-97,:139-148),无 session_id/项目路径/时间戳(run.sessionID 只进日志 :66,:72,:104)。| 可挂点:已是写点,问题是粒度与会话身份。| 参照:turn end capture 进同一会话但不在此时 commit;commit 在压缩前/会话结束/自动策略(100,000 pending tokens 或 30 分钟空闲)。
13. 【事件表·子 agent start/finish】位置: /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore_subagent.go:303,:342(start)、:419-422(finish,summary≤200 rune、result 为最终文本≤64KB)、:435(turn)、:446(tool);子 system=agentCoreSystemPrompt(含 &lt;memory>,无 session-context):258;子 run 继承 MCP 工具(含 openviking):683-686。| OV 行为:无写;子 agent 仅可自愿调读工具。| 可挂点:finish 处已有完整 result,可按 task 落子会话。| 参照:SubagentStop→子 agent 独立会话 `cc-<id>__subagent-<agent_id>` capture+commit(仅 Claude Code/OpenCode/DSH 捕获子 agent)。
14. 【事件表·自动压缩/溢出降级(agentcore)】位置: maybeAutoCompact /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/agentcore/loop.go:696-814(阈值窗口 3/4 :721;估算只算 r.history 不含 system :722)、noteContextOverflow :855-923;宿主 OnCompact /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:2263-2273(replaceAgentCoreHistory+journal `/compact(auto)`),钩子在历史已被替换之后才触发(loop.go:803,:811-812);压缩产物=1 条「压缩摘要」user 消息+尾部原文(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/agentcore/compact.go:216-239)。| OV 行为:无。| 可挂点:压缩是 commit 时点,但需在 Compact 之前触发 capture;压缩后补 session_history 指针。| 参照:PreCompact capture+commit(Claude Code 恒在钩子内同步跑);压缩/resume 后发 session-history note。
15. 【事件表·手动 /compact】位置: /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_slash.go:57-84 → handleAgentCoreCompactCommand /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:1015-1136;claude 原生 /compact 原样下发给 CLI(agent_ai_run_msg.go:58 + agent_ai_slash.go:226-237)。| OV 行为:无。| 参照:同上。
16. 【事件表·/clear 会话重置】位置: clearAgentCoreSession /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:988-1000(history=nil、initialContext=""、runSeq=0、journal.resetSessionHistory)。| OV 行为:无。| 可挂点:会话边界=commit 时点。| 参照:Hermes 在 /new、/reset、/resume、/branch 提交。
17. 【事件表·会话关闭】位置: close() /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_approval_flow.go:216-262(delete session+cancel,无任何 flush)。| OV 行为:无。| 可挂点:会话结束=commit 时点(可 detached)。| 参照:SessionEnd→capture 剩余并 commit(detached worker,独立进程组)。
18. 【事件表·goal/task 报告】位置: ai.task(models.AgentEventAITask)、withGoalTaskReportSystemPrompt /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_run_cli.go:96-101;goal fork 会话只读且与主会话写进同一记忆域(成功分支未按 run.readOnly 区分,agent_ai_agentcore.go:2003)。| OV 行为:无。| 参照:SKILL「工作产出硬赢得出的经验→验证后 remember 一次」。
19. 【事件表·claude CLI 成功收尾】位置: /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_run_cli.go:433-476(appendAssistantHistory+谱系标记+option+done)。| OV 行为:无写;本地记忆抽取也无;对话不落 journal;原生转录在 ~/.claude/projects/*/&lt;sid>.jsonl(ccPeerSessionJSONL /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/cc_peer_messaging.go:73-78)。| 可挂点:产品已自装 Claude Code hooks——withClaudeApprovalHook(agent_ai_claude_hook.go:173-218)每 run 注入 `--settings <json>`,hooks 块见 claudeApprovalHookSettings(:60-130,PermissionRequest http 或 PreToolUse command);同一通道可加 SessionStart/UserPromptSubmit/Stop/PreCompact/SessionEnd;默认档 sanitized=`--setting-sources user`(agent_ai_claude_policy2.go:67-83,agent_ai_claude_policy.go:44-53)。注意:headless --print 下各事件是否全触发需真机探测,本仓已有「Claude Code 2.1.x never invokes PermissionRequest hooks in headless --print mode」先例(agent_ai_claude_hook.go:104-105)。| 参照:官方 Claude Code 插件 hooks.json 8 事件全量。
20. 【事件表·codex 成功收尾】位置: /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_codex_proto.go:1341-1359(appendAssistantHistory+done)。| OV 行为:无写;本地记忆抽取也无;压缩由 app-server 自理,本仓无任何 compact 相关处理(grep 为 0)。| 可挂点:codex 托管块只带工具,钩子需 codex 侧 hook 机制或宿主在 turn/start、turn/completed 处补。| 参照:Codex 宿主:SessionEnd(detached)+PreCompact,需 codex≥0.145。
21. 【事件表·event_listeners】位置: /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_listener_store.go:24-47,源=file_tail|process_exit|http_poll|webhook,命中后按 prompt_template 向 target_session_id 注入新回合。| OV 行为:无。| 可挂点:只能触发新回合(多耗一次模型调用),不能在用户自己的回合前 prepend,不适合做 recall;可做「记忆回填/巡检」类任务。| 参照:无。
22. 【OV 当前行为·读面为零】全仓非测试 Go 代码对 openviking 的 tools/call 只有 remember(/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_openviking_capture.go:143);无任何 find/search/session_history 调用;`<openviking-context>` 全仓只有剥离正则(:44)、注释(:13)、单测(capture_test.go:21,:26)与 spec(phase2.md:101)共 4 处,无生成方=孤儿正则。
23. 【OV 当前行为·零引导】在 /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services 非测试 Go 代码里 grep openviking 与 prompt/system/skill/hint 的交集为 0;宿主没有一句话或一个技能告诉模型「动手前先查记忆、得出结论后 remember」。agentcore 技能清单只采 ~/.claude/skills 与已启用插件(agent_ai_agentcore_skills.go:92-96),本机两者都没有 openviking 技能(见【本机数据】)。
24. 【OV 当前行为·静默门】capture 三道静默 return nil:未启用(:79-81)、拨测连续失败≥3(:82-86)、注册表无条目(:87-90)(均在 /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_openviking_capture.go);拨测在无条目时直接「状态复位」(:219-224),面板读点 probe_fails=0/registered=false 而非红灯;Enabled 默认开(/Users/mac/MyProgram/GoProgram/nursor/alianggate/processor/config/types.go:1024-1033)。
25. 【本地记忆层=同单点】agentCoreMemoryExtractAsync 仅 /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:2017;&lt;memory> 注入仅 agentCoreSystemPromptWithContext:715;单条 ≤500 字符(agent_ai_agentcore_memory.go:28)、每项目 ≤100 条(:24)、注入预算 6000 字符(:35),按 last_hit_at 近优排序注入、遇第一条超预算即 break(:419-453,:204-210)。
26. 【会话 journal 行型】/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore_journal.go 落 8 种行:session(:214)/msg(:645)/end(:692,带 diagnostics)/turn(:737,text+thinking+tools)/tool(:784,成功仅 summary)/approval(:1136)/subagent(:810,start|finish)/subagent_turn(:1090);每行带单调 seq 游标(:1166-1169);文件数上限 100 按 mtime 淘汰(:28)。写入口全部位于 agentcore 路径文件+peer/web-terminal/background 工具行;claude CLI 与 codex 的对话回合不落本 journal(agent_ai_run_cli.go/agent_ai_codex_proto.go/agent_ai_run_msg.go/agent_ai_session_flow.go 中 journal.appendUser|appendAssistant|appendEnd 命中 0)。
27. 【本机数据·journal 实况】~/.aliang/ai-sessions/ai_*.jsonl+local-*.jsonl 共 56 个 session:end 行 success 154/error 67/stopped 6(32% 非成功收尾);tool 7373 行、turn 6629 行、user msg 282 行(≈23 个回合/条用户消息);subagent_turn 157 行。实测行形状:turn 行 keys=kind/message_id/role/seq/stop_reason/thinking/tools/ts/turn,tool 行 keys=is_error/kind/seq/summary/tool/ts。
28. 【本机数据·OV 从未接线】~/.aliang/agent/agent.log.1:34957 当前进程 boot 于 2026/12/03 18:40:08;同文件 2026/12/03 18:40:40 `[WARN] openviking: startup heal failed…managed 铸 key 未就绪:跳过本 boot: credential endpoint status 404`;pid 94069 启动于 2026-12-03 18:40:08,二进制来自 alianggate-background/scripts/build-pkg/(早于 agent_openviking.go:101-106 注释所记的 2026-12-04 AgentBaseURL 修复);其后「foreground_runtime starting」计数 0(未重启);ps 仅此一个 agent 进程,监听 127.0.0.1:56433。
29. 【本机数据·接线缺失】~/.aliang/mcp.json 不存在;~/.claude.json 15 个 mcpServers 无 openviking;~/.codex/config.toml 无 openviking;~/.claude/plugins/installed_plugins.json 无 openviking 插件;~/.claude/skills 与 ~/.claude/settings.json 无 openviking。
30. 【本机数据·capture 0 次】~/.aliang/agent/agent.log*+~/.aliang/logs/*.gz 全量 grep:`openviking: capture committed` 0 次;`openviking: startup heal failed` 在 agent.log* 47 次(2026-11-28~12-03,logs/*.gz 另有同族 50 次,最早 11-24);2026-12-04 之后 openviking 日志 0 行;其后 register_sync registered 出现 6 次(12-04 01:17、12-05 16:33/16:35/17:16/19:17 等)但均未触发 heal 重跑(authChanged=false)。结论:站长本机 OpenViking 读 0 次、写 0 次,三内核连工具面都没有。
31. 【本机数据·本地记忆有损】~/.aliang/memory/_Users_mac_MyProgram_GoProgram_nursor_alianggate.json:66 条/16,780 字符,6000 字符预算下仅 25 条可注入(jq 按 :431-436 同款累加口径复算=5977 字符);agent.log*+logs 中 agentcore-memory 失败 16 条:「提取输出非合法 JSON(放弃本次)」7 条(可见样本为 `"id":"19"`/`"id":"54"` 字符串 id,而 agentCoreMemoryOp.ID 为 int,/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore_memory.go:640-644 → json.Unmarshal 失败整批丢弃 :803-806;另 1 条为嵌套错乱 `{"op":"{\"ops\":…`)、「add/update 超限丢弃」8 条、超时 1 条;成功不落日志(无法度量命中率)。
32. 【上游参照·钩子集】volcengine/OpenViking main(2026-12-06 取)examples/agent-hook-plugin/hooks/hooks.json 共 8 事件:SessionStart(timeout 120)/UserPromptSubmit(60)/PostToolUse[matcher Read]/PreToolUse[Read|Glob|Grep|Edit|Write|Bash]/Stop(45)/PreCompact(30)/SessionEnd(30)/SubagentStop(45)。https://github.com/volcengine/OpenViking/blob/main/examples/agent-hook-plugin/hooks/hooks.json
33. 【上游参照·流程】同仓 examples/agent-hook-plugin/DESIGN.md 与 README.md:「recall on each prompt, profile and skill catalog at session start, capture at turn end, commit at a compaction and at session end, with an offline queue for writes the server did not take」;commit.mjs:首写后设置会话 auto-commit 策略 pending_token_threshold=commitTokenThreshold、idle_timeout_seconds=commitIdleSeconds;离线队列 ~/.openviking/pending 在会话开始重放。https://github.com/volcengine/OpenViking/blob/main/examples/agent-hook-plugin/DESIGN.md
34. 【上游参照·能力基线】docs/en/agent-integrations/16-capability-reference.md 基线表(L31-42):Session start 注入画像/记忆索引/技能目录;Every prompt recall(会话感知,5 条消息内不重复);Every turn end capture;会话中由服务端按 100,000 pending tokens 或 30 分钟空闲自动 commit;Before compaction capture+commit;After compaction or resume 告知模型完整会话可用 session_history 查;Session end capture+commit;写失败进本地离线队列保留 7 天。L101:「Long-term memories are extracted from a session only after a commit」。L127:「`remember` creates a one-shot session named `mcp-store-<id>`, adds the messages, and commits it at once… No MCP tool commits the agent's current conversation; that is the job of the automatic hooks」。L343:capture 会剥 `<openviking-context>` 防回灌。L432:子 agent 独立会话 `cc-<id>__subagent-<agent_id>`。https://github.com/volcengine/OpenViking/blob/main/docs/en/agent-integrations/16-capability-reference.md
35. 【上游参照·纯工具模式也要教模型】agent-plugins/README.md L59-61:Agent Plugins 包「automatic conversation capture and automatic pre-prompt recall are out of scope」,并明说「If your harness has a hook system, prefer the dedicated plugin — hook-driven recall and capture cost no tool calls and don't depend on the model choosing to remember」;该包靠 skills/openviking-memory/SKILL.md 教模型「recall at task start + persist via remember/write」,SKILL 明列禁项「Don't save … bulk transcript dumps — store conclusions, not scrollback」。https://github.com/volcengine/OpenViking/blob/main/agent-plugins/README.md ; https://github.com/volcengine/OpenViking/blob/main/agent-plugins/skills/openviking-memory/SKILL.md
36. 【上游参照·增量 capture 实现】examples/agent-hook-plugin/hosts/claude-code/decode.mjs:以 cursor `{ capturedTurnCount }` 解码宿主原生 transcript,tool_result 展平,宿主自造记录(isCompactSummary/isMeta)计数但不发送——即「按游标增量 capture 磁盘转录」。https://github.com/volcengine/OpenViking/blob/main/examples/agent-hook-plugin/hosts/claude-code/decode.mjs
37. 【spec 决策】/Users/mac/MyProgram/GoProgram/nursor/alianggate/docs/superpowers/specs/2026-11-17-openviking-integration-phase2.md:§2 目标写「三内核」(:13)与「会话 capture 生命周期…与官方 Claude Code 插件 9-hook 生命周期一一对应」(:15);§3 非目标:「回合前自动 recall 注入:Phase 2+。先验证工具自助模式价值…(验收线 §11.1 未过之前不做)」(:21)、「离线 capture 队列」(:24);§4:「仅成功回合…有意比官方插件(除 kill -9 全提交)收紧」(:35);§7.3 挂点只写 agentcore 的 agentCoreMemoryExtractAsync 旁、数据源写「journal 的 msg/turn 行」(:97-99);§12:「与现有 &lt;memory> 层重复沉淀…验收线 2 过后拍板切换」(:173)。
38. 【spec 决策·闸门已失效】/Users/mac/MyProgram/GoProgram/nursor/alianggate/docs/superpowers/specs/2026-11-20-openviking-dogfood-evidence.md:验收线 1 于 2026-11-20 通过 9/10(:3,:28),净 token 账为正(:35)——即 §3 recall 非目标的自设前置条件已满足 16 天,无后续排期;且该验收是「手工灌装 16 份策展文档后 find 检索」(:7-9,:13),完全没有验证自动 capture→抽取→召回链路。
39. 【spec 决策·遗留账】/Users/mac/MyProgram/GoProgram/nursor/alianggate/TODOS.md:196-211 的 OpenViking 遗留项全是部署/法务/计费类(ROOT_KEY env、AGPL、litellm 定价等),没有任何一条涉及 recall、三内核 capture、会话 commit。

**核查者对事实的更正**

- 【spec 决策·闸门已失效】不实:§11.1 是四条验收线(phase2.md:151-154),只有线 1 正式通过 9/10(dogfood-evidence.md:28);线 3 两周时钟自 11-20 起算且「是否重置/豁免留用户拍板」(:39);线 4「三内核回归待发布装机后验证」(:43)未闭环;§13.1 闸门口径是「四条全过」(phase2.md:180)。「recall 非目标的自设前置条件已满足 16 天」应改为「闸门从未被正式判定通过,也无人复审 recall 排期」。
- 【本机数据·capture 0 次】结论「站长本机 OpenViking 读 0 次、写 0 次,三内核连工具面都没有」过强:~/.aliang/ai-sessions 的 agentcore journal 在 2026-11-17T21:15Z~2026-11-20T00:39Z 有 61 行 mcp__openviking__* 工具调用(find 3、search 2、read 2、remember 3、write 5、forget 6、list 10 等,分布在 3 个会话),说明手工注册期工具自助模式用过;「读/写 0 次、无工具面」只对当前进程周期(2026-12-03 18:40 boot 之后)与自动 capture(历来 0 次)成立。
- 【本机数据·capture 0 次】`startup heal failed` 在 agent.log* 的时间范围是 2026-11-27 21:30:53~2026-12-03 18:40:40(agent.log.2 43 条 + agent.log.1 4 条),不是 11-28 起;当前进程 boot 时其实有两次失败:agent.log.1:34975(18:40:14,boot ensure)与 :34991(18:40:40,authChanged 补跑),证明补跑挂点触发过同样败于旧二进制。
- 【事件表·用户提问提交/finding-1 证据④】coordPromptTap(agent_ai_session_flow.go:417-419)在 HEAD 不存在(git grep 为 0),是未提交的 MASA 工作区代码(app/http/services/agent_coord_signals.go:59-67,untracked);finding 引用的 server.go:109/:240、message() :318-692 是工作区行号,HEAD 对应 server.go:105/:228、:318-684。
- 【本机数据·本地记忆有损】「6000 字符预算下仅 25 条可注入(5977 字符)」不准:按 listAt 同款排序(last_hit_at 降序、平局 ID 降序)与 agentCoreMemoryPromptBlock 同款预算循环复算为 20 条/5896 字符——id 47–66 共享最新 last_hit_at(2026-12-05T07:50:41Z),第 21 条(id 46,159 字符)在剩余预算 334 时 break;文件 mtime 2026-12-05 15:50:41。
- 【本机数据·本地记忆有损】7 条「提取输出非合法 JSON」的归因:日志只留 200 字摘要,能确定为字符串 id 的只有 3 条(id "19" 两条、id "54" 一条),嵌套错乱 1 条,其余 3 条为 add-only 且摘要截断、原因不可判定;「add/update 超限丢弃」8 条分布在 agent.log* + ~/.aliang/logs(update 4 + add 4),数字成立。
- 【事件表·tool 调用 post(agentcore)】LoopHooks.OnToolCall 的声明在 app/agentcore/loop.go:150(:140 是其注释块);agentcore 确无 pre-tool 钩子,审批走 Config.Approve(agent_ai_agentcore.go:1921-1926)。
- 【事件表·goal/task 报告】「goal fork 会话只读且与主会话写进同一记忆域」需限定:带 goalIdentity 的 goal 回合根本进不了 agentcore(agent_ai_codex_proto.go:62-78),到不了 capture 分支;只有 readOnly=true、goalIdentity 为空且 provider=agentcore 的 fork 会话回合才会走到 agent_ai_agentcore.go:2003 的成功分支(该分支确实不看 run.readOnly)。
- 【spec 决策】§2:13 的「三内核」限定的是「零手工获得 OpenViking 工具面」(MCP 工具接线),不是 capture;capture 目标(:15)未限定内核。据此「§2 三内核目标与 §7.3 单点挂载自相矛盾」不成立,应为「spec 对另两内核的 capture 沉默」。
- 【事件表·自动压缩】「估算只算 r.history 不含 system」只对本地估算成立;阈值判定取 max(本地估算, 上游实测 input_tokens)(loop.go:722-729,:1101),后者含 system prompt,所以 &lt;memory>/&lt;session-context>(以及未来的 recall 块)在上游实测路径下是计入压缩阈值的。
- 【事件表·turn/tool 行型】实测 tool 行除 is_error/kind/seq/summary/tool/ts 外,失败行带 result(≤2000 字符,107/7373 行)、子 agent 工具行带 subagent_task_id;journal 写入口除 agentcore 路径文件外还包括 approval_flow.go、session_approvals.go、slash.go、agent_service.go 的 approval/steer/end 行,但 claude/codex 的对话回合确实不落本 journal。
- 【上游参照·能力基线】remember 并非纯「结论存储工具」:SKILL.md L81 写明接受「the key exchange or a short factual summary」;且 remember 会立即 commit(capability-reference L127),所以逐 run remember 仍会逐 run 触发抽取,丢失的是会话连续性与作用域,不是「从未 commit」。
- 【本机数据·journal 实况】数字成立(56 个 session 头、end success 154/error 67/stopped 6、tool 7373、turn 6629、user msg 282、subagent_turn 157),但「32% 非成功收尾一条不写」需拆开:72 个非成功 run 中 35 个在干活前就失败(模型 404/429/上游不可达),真正干了活却零沉淀的是 37 个,占全部 282 run 的 13.1%。

#### lifecycle-hooks-1 · P0 · 核查修正

**读面为零:整条生命周期里没有任何事件触发 recall,也没人教模型自助查**

- **论断**:产品把 OpenViking 接成「只写不读」成立,但需拆成三件事:(a) 回合前自动 recall 注入=spec §3 明文推迟(phase2.md:21),其自设闸门(§11.1 四条)至今没有正式通过记录,也无人复审排期,等于无限期搁置;(b) spec 所依赖的「工具自助模式」在仓内没有任何引导(系统提示/技能/提示 0 处)——这一半不是推迟,是没有记录的缺口;(c) 在 MCP server 多的开发机上,openviking 的读工具还会被 128 工具上限按字母序挤出(见 missed),所以托管路径下读面从未工作过,只有 2026-11-17~11-20 手工注册期在本机 3 个会话里被模型调用过 61 次。
- **影响**:这是「以为有了 harness、用起来差得远」的结构性根因:记忆即使写进去也不会在任何回合自动回到上下文,用户必须在提示里明说「查一下记忆」才可能触发;当前唯一实际生效的记忆注入是本地 &lt;memory>(6000 字符平铺清单),OpenViking 对日常使用零贡献。
- **定性**:spec 明文推迟。核查注:判定拆分:(a)=DELIBERATE_DEFERRAL(出处 phase2.md:21,闸门更正见上);(b)=CONFIRMED 未记录缺口;原 finding 的「闸门已失效」与「从未被配置成能工作」两处夸大已更正。补充:模型确实能看到 MCP server 自带的 tools/list 描述,缺的是宿主层面的「何时该查」引导。另:server.go/session_flow.go 当前有未提交改动,finding 引用的行号是工作区行号(HEAD 对应 server.go:105/:228,message() :318-684)。

#### lifecycle-hooks-2 · P0 · 核查确认

**站长本机 OpenViking 从未接线:capture 执行 0 次,接线自愈只在 boot/凭据变化时跑且失败后静默到下次重启**

- **论断**:站长 dogfood 机上写路径一次都没执行过:进程 boot 时 managed 铸 key 端点 404 → 自愈「跳过本 boot」→ 注册表无条目 → 此后每个成功回合的 capture 都静默 return nil;进程已连续运行 3 天未重启(且二进制早于 12-04 的 404 修复),既无周期重试也无 run 期可见信号。站长体感的基线其实是「OpenViking 根本没运行」。
- **影响**:「安装即接线、默认开」的承诺在本机从未兑现:三内核连 openviking 工具面都没有,更谈不上记忆。同样的时序(boot 早于凭据就绪、端点 404、任何瞬态失败)会在每台装机上复现——长驻进程等不到「下个 boot」,而 run 期的跳过完全不可见,功能等于永久关闭且无人知晓。
- **定性**:疏漏(无推迟记录)。核查注:三点校准,不动摇结论:(1) 进程实际连续运行约 66 小时(12-03 18:40→12-06 12:30),不是整 3 天。(2) 仪表盘不是完全零可见:卡片会显示灰色「未探测」+「未注册」徽章(OpenVikingSettings.vue:72-86、:138-149;i18n zh.js:803/807),但无红色告警、无「点保存重试」提示;integrations 报告对「enabled+未注册」不加任何 Note(agent_integrations.go:118-126);run 期与日志零信号成立。(3)「不在任何决策记录里」只对一半:站长私有记忆笔记(2026-11-26/27 默认翻转对抗评审挂账,非仓内文档)已记「ensure-skip 在仪表盘零可见」「credential 端点无负缓存」,但没进 TODOS.md/spec,也没修;「长驻 agent 数天不重启+失败后无重试」确无任何记录。根因代码缺陷(APIBaseURL 拨错基址)仓内已修并随 v1.1.180 发布,本条剩余的是结构性问题:ensure 只有 3 个触发点、长驻进程失败后不重试、capture/拨测静默。

#### lifecycle-hooks-3 · P1 · 核查修正

**三内核只有 agentcore 一个写入口:claude CLI 与 codex 的会话零记忆写入(OpenViking 与本地记忆层皆是)**

- **论断**:记忆写入(OpenViking capture 与本地 &lt;memory> 抽取)和 &lt;memory> 注入只挂在 agentcore 一个内核上,claude CLI/codex 内核零记忆读写;spec 对此既未列为非目标也未留决策(§2:13 的「三内核」只指工具面),§2:15 的「9-hook 生命周期一一对应」实际只落了 1 个 hook 等价物;goal 任务因被总闸强制走 CLI(agent_ai_codex_proto.go:62-78),一律运行在无记忆内核上。
- **影响**:用 claude/codex 内核的会话(含 TUI 导入会话、goal 任务)完全不留记忆,跨设备记忆面对 2/3 内核是空话;同一用户在内核之间切换时记忆时有时无,且这种差异对用户完全不可见。
- **定性**:spec 明文推迟。核查注:deferral 标注应从「spec 自相矛盾」改为「spec 沉默」:收窄是有意按 §7.3 单点挂载落地的,但另两内核的缺口没有任何决策记录,按「未记录缺口」处理更准确。

#### lifecycle-hooks-4 · P1 · 核查修正

**写粒度错位:整条生命周期只在 run 成功收尾写一次,payload 仅「末条 user + run 级 assistant 文本」,journal 里现成的 turn/tool/subagent/seq 轨迹一条不取**

- **论断**:capture 粒度是「run 成功收尾」一次性写入:内容=末条 user + 整 run 的 assistant 文本(含中间回合叙述;不含 thinking/工具轨迹/子 agent 产出/steer,其中排除 tool/thinking 是仓内有记录的脱敏决策),非成功收尾一律不写(本机实测 13.1% 的 run 干了活却零沉淀),压缩/会话边界不 commit;spec §7.3 承诺的 journal msg/turn 数据源与逐 turn 捕获未落地且未留豁免记录。
- **影响**:抽取器只能看到「一问一答」,看不到这轮到底做了什么(改了哪些文件、跑过什么命令、子 agent 查到了什么);长任务的过程性知识——恰恰是最值得沉淀的——全丢。被用户手动 stop 但已经改了文件的 run 也完全不沉淀,与「被丢弃的输出没有沉淀价值」的假设不符。
- **定性**:疏漏(无推迟记录)。核查注:deferral 仍属 oversight(逐 turn 粒度与会话边界 commit 无决策记录),但「实现无记录偏离 spec」的措辞过重。另:journal 文件数上限 100 按 mtime 淘汰(journal.go:28),本机 6 周已 66 个会话文件——若按建议改为游标增量读 journal,须赶在淘汰之前。

#### lifecycle-hooks-5 · P1 · 核查确认

**会话身份与 commit 时机缺失:每回合 remember 原始转录 = 每回合一个一次性会话并立即 commit**

- **论断**:capture 调的是 MCP `remember`,而上游语义里 remember 是「建一个名为 mcp-store-&lt;id> 的一次性会话、写入、立即 commit」的结论存储工具;我们把每个回合的原始转录(各 ≤32KB)塞进去,且不带 session_id、不带项目/peer 维度——同一会话的多个回合在服务端互不相干,压缩/会话结束这些真正该 commit 的时点从未被使用。
- **影响**:抽取无法把「这轮接着上轮」串成一条任务线,也谈不上按项目作用域检索(上游按仓库派生 workspace peer 归档);每回合整段转录直接进抽取,token 成本与噪声高而记忆质量低。这是「存了很多但查不出来/不准」的第二层根因(第一层是无 recall)。
- **定性**:未定。核查注:语义校准两点,不改结论:(1) remember 会立即 commit,所以每次 capture 仍会触发抽取,并非「从未 commit」;真正丢的是会话连续性(search 的 session_id/session_history 看不到我们的对话、跨回合任务线无法串起)、项目/peer 作用域、以及压缩/会话结束这些语义时点。上游 L81 也说明 remember 接受「the key exchange or a short factual summary」,不限于纯结论。(2) impact 中「token 成本高/记忆质量低」是推断——本机 capture 0 次,无实测数据;「USER 角色 key 能否直调 POST /api/v1/sessions + /messages/batch + commit」未实测(只读纪律),定修法前须先验证。

#### lifecycle-hooks-6 · P2 · 明文推迟

**上下文压缩与 recall/capture 的相互作用未设计**

- **论断**:agentcore 有完整的三路压缩(75% 阈值自动、上游超限降级、手动 /compact),但 OnCompact 只做 history 回写与 journal 落账:压缩前不 capture、压缩后不告诉模型「完整历史在 OpenViking 可查」;未来 recall 块放哪里也没有约定——放 user 消息会被摘要吞掉或改写并被 capture 回灌,放 system prompt 则安全但每 run 重发且不计入压缩阈值。
- **影响**:一旦按 lifecycle-hooks-1 补上 recall,放置位置不当会让注入内容被压缩摘要改写后又被 capture 回灌(自强化);压缩把早期上下文折叠后,模型也不知道可以去 OpenViking 找回原文——长会话正是最需要记忆的场景,却没有任何衔接。
- **定性**:spec 明文推迟。核查注:一处事实更正:「&lt;memory> 放 system prompt 不计入压缩阈值」只在本地估算路径成立;上游实测 input_tokens 含 system prompt,会进入阈值判定(loop.go:723-729),大 recall 块会推高压缩频率。现状下(run 级 capture、成功才写)压缩本身不会丢成功 run 的文本;本条真正的缺口是「压缩后无 session_history 指针」与 recall 放置约定,两者都依赖先做会话化 capture(见 lifecycle-hooks-5),所以作为随 recall 顺延的已推迟项处理。

#### lifecycle-hooks-7 · P2 · 核查修正

**本地记忆层(当前唯一生效的记忆)与 OpenViking 共用同一单点且抽取有损:string id 整批丢弃、6000 字符预算只注入 25/66**

- **论断**:站长当前能感受到的「记忆」全部来自 agentcore 本地 &lt;memory> 层,与 OpenViking capture 同挂一个成功收尾单点;抽取产物把 id 写成字符串即整批丢弃;6000 字符预算下主项目 66 条里只有最新的 20 条(约 30%)能进上下文,其余 46 条既不再被 touch,也进不了抽取去重清单(同为近优前 20 条,memory.go:32、:782-787),永远无法被更新,只会被 LRU 优先淘汰(:259-275)。
- **影响**:当前体感下限由这一层决定:它是平铺清单而非语义检索、按项目路径隔离无法跨设备、预算固定导致条目越多越挤;抽取失败静默且不可度量。若按 spec 用 OpenViking 读面替换它,必须先补 recall(见 lifecycle-hooks-1),否则关掉这层等于把记忆归零。
- **定性**:疏漏(无推迟记录)。核查注:数字更正后论点反而更强(20/66 而非 25/66)。失败归因需保守:7 条非法 JSON 里只有 3 条能确定为字符串 id。另:66 条中 7 条含「进行中/未提交/待…」这类易逝状态词,违反该层自己的提取规则(memory.go:723-728),属抽取质量问题。

**核查者补充(finder 未提出)**

- [P1] 工具自助读面在 MCP 多的开发机上会被 128 工具上限按字母序挤出,openviking 的 find/search 永远到不了模型:server 按 key 字母序排序(app/http/services/agent_ai_agentcore_mcp.go:138-142 sort.Strings),工具按该序填充至 agentCoreMCPToolCap=128 后全部丢弃(:660-700,agentCoreMCPToolCap 定义 :31-32)。本机 ~/.claude.json 15 个 server 加插件共 19 个,字母序 …chrome-devtools, codegraph, context7, kicad, openviking, playwright…;按各 server tools/list 估算 kicad 之前的 6 个已占约 94 个名额,而 kicad 单 server 就有 122 个工具(100 routed + 22 direct,实测 list_tool_categories),cap 在 kicad 内即被占满。本机日志实证:「注入 128 个 MCP 工具(cap 128)」42 次、「工具超上限截断」42 次(agent.log* 合计)。spec phase2.md:105「保留 21 个数据面工具,占 128 工具预算 ~16%」没考虑其它 server 先占预算。这使 lifecycle-hooks-1 的「零读面」在接线修复后依然成立,除非用户逐会话手动关掉重 server。
- [P2] capture 把 HTTP 200 当成功,响应体从不解析:「capture committed」可能是假阳性——app/http/services/agent_openviking_capture.go:162-170 只判 resp.StatusCode,JSON-RPC error 体、result.isError=true、SSE 错误事件在 MCP Streamable HTTP 下都是 200,却会在 :104 记「capture committed」;单测只覆盖成功体(agent_openviking_capture_test.go:66、:84-116)。另:该路径是无 initialize 握手、无 Mcp-Session-Id 的无状态 tools/call(capture.go:139-162),从未对线上 v0.5.5 实测过(spec §11.2「capture:成功会话后服务端 sessions 出现记录」phase2.md:162 未勾,本机 capture 0 次)——首次真用可能整体不工作,属推测,需实测。
- [P2] 截断方向保头丢尾,长 run 的最终结论被系统性丢弃:本地记忆抽取把整 run 的 assistant 文本截前 4000 rune 并标注为「本轮助手结论」(app/http/services/agent_ai_agentcore_memory.go:769、:792),而 assistantOutput 是全 run 所有回合文本的累计(app/http/services/agent_ai_agentcore.go:1659-1663 → agent_ai_stream.go:257,274 → agent_execution_guard.go:622-634)。本机 journal 实测:154 个成功 run 中 29 个(18.8%)assistant 文本超 4000 字符,11 个(7.1%)最终回合文本的起点已越过截断点,抽取器完全看不到结论。OpenViking capture 同为保头截尾 32K rune(agent_openviking_capture.go:111-125),本机最大 15,560 字符暂未触顶。
- [P2] capture 绕过所有 MCP 层闸门:MCP 全局开关(agent_ai_agentcore.go:1708-1710)、会话级 disabled_mcp_servers(:1725-1738)、readOnly run 的工具剥离(:1711-1721)都只管工具注入;capture 直读注册表(agent_openviking_capture.go:87-90、:128-135),成功分支也不看 run.readOnly(agent_ai_agentcore.go:2003-2023;run_msg.go:118)。结果是:用户在聊天页 MCP 面板关掉 openviking、或关掉 MCP 全局开关,对话仍被上传并抽取进本地记忆;只读 fork 会话(空 goalIdentity、provider=agentcore 时可到 agentcore)同样被写。唯一闸门是 customer.openviking.enabled(spec phase2.md:98 也只定义了这一道),与「关掉即不上传」的用户直觉不一致。
- [P2] cleanup 启发式可能误删用户自有 BYO 条目:app/http/services/agent_openviking.go:285-314 + :317-328——开关为关且注册表无平台条目时,~/.claude.json 里 type=http、url 等于平台默认入口的 openviking 条目被判为「本平台写入形态」而删除;但 Phase 1 手工注册形态正是 http + 平台默认入口(spec phase2.md:7),与 §2:17「不覆盖不劫持」冲突。默认关时期(v1.1.120~翻转前)每次 boot 都会走这条清理路径。本机手工条目何时消失无法证实(最后一条 mcp__openviking__* journal 行在 2026-11-20T00:39:23Z,~/.claude.json 各备份均早于 11-17、都不含 openviking)——是否真发生过属推测,代码路径本身可核验。
- [P3] 本地记忆的去重清单与注入清单是同一批近优前 20 条(agent_ai_agentcore_memory.go:32 agentCoreMemoryDedupListCap=20、:782-787):落在 6000 字符预算窗外的 46 条,抽取器也看不见,永远无法被 update 纠正,只会被 LRU 优先淘汰(:259-275)。本机未观察到近重复(前 160 字符相似度 ≥0.55 的条目对为 0),属结构性风险而非已发生故障。
- [P3] capture/抽取 goroutine 无关停排空:agent_openviking_capture.go:62-75 与 agent_ai_agentcore_memory.go:773-808 都是 detached + 60s 超时,无 WaitGroup、无 shutdown 钩子(对比 journal 是同步写);agent 升级/重启/崩溃窗口内最后一次成功 run 的沉淀直接丢失。spec §3:24 的「离线 capture 队列」非目标只覆盖离线,不覆盖在途丢失。
- [P3] 熔断只看 /health 存活:agent_openviking_capture.go:82-86、:213-248——key 被吊销(401)或 MCP 层故障但 /health 正常时不计数、零退避,每个成功 run 都会打一次并 Warn「capture failed」;remember 自身的失败从不计入拨测计数。站长 2026-11-26/27 默认翻转对抗评审已在私有笔记里挂账(「capture 熔断只看 /health、remember 失败不计数零退避」),但未进 TODOS.md 也未修。
- [P3] 撤回重发不传导到记忆层:ai.session.create / ai.run.start 的 truncate_before_message_id 只截 journal 与 history(app/http/services/agent_ai_session_flow.go:85-116、:886-921),已抽取进本地记忆的事实与已 capture 到 OpenViking 的内容照旧留存;用户「撤回」一段对话后,其中的内容仍可能被下一回合注入或被检索到。
- [P3] 技能/引导落点其实现成:产品已有内嵌技能自装通道(app/embed.go:22-23 MeshRunbookSKILL → app/http/services/mesh_runbook_installer.go:50 EnsureMeshRunbookInstalled → app/agentruntime/server.go:118),本机 ~/.claude/skills/mesh-runbook 已装;把上游 agent-plugins/skills/openviking-memory/SKILL.md 的等价物走同一通道下发,即可零配置补上「动手前先查记忆」的引导(但受上面 128 工具上限约束,引导只对工具未被截断的会话有效)。


### 7.6 用户控制 · 反馈 · 可观测性 · 隐私

**已核实的现状事实**

1. 默认开:processor/config/types.go:1027-1033 EffectiveOpenVikingEnabled() 在 Customer.OpenViking==nil 或 Enabled==nil 时 return true(:990-993 注释「2026-11-26 产品拍板」);默认入口 types.go:1009 OpenVikingDefaultEndpoint = https://openviking.aliang.xin/mcp。翻转提交 995143a8(2026-11-27)含于 21 个非 -local 发布 tag(首个 v1.1.126,最新 v1.1.180)。
2. 写路径唯一调用点:app/http/services/agent_ai_agentcore.go:2019-2023 在成功收尾分支调 openvikingCaptureAsync(run.sessionID, agentCoreLastUserText(messages), assistantOutput);agent_ai_run_cli.go:439 与 agent_ai_codex_proto.go:1344 仅 appendAssistantHistory,两文件 openviking 0 命中(claude CLI/codex 内核不写)。assistantOutput = 助手文本增量累计(agent_ai_agentcore.go:1659-1663,1996-1998)。
3. capture 内容:app/http/services/agent_openviking_capture.go:91-97 只组 user+assistant 两条;:111-125 openVikingCaptureContent 仅剥 &lt;openviking-context>(正则 :44)、TrimSpace、按 32K rune 截断(:40);无任何敏感值脱敏。
4. capture 触发门:capture.go:79-90 = EffectiveOpenVikingEnabled()(:79-81)+ 拨测连续失败&lt;3(:82-86)+ 注册表有 openviking 条目;无条目时 :88-90 `return nil // 注册表无条目(ensure 未接线/已卸载):静默`,零日志。不读会话级/全局 MCP 开关、不读审批模式。
5. 受理即成功:capture.go:139-171 POST MCP tools/call remember,:167-169 只判 resp.StatusCode != 200,响应体不读;成功日志 :104 `openviking: capture committed session=%s msgs=%d`,失败仅 :71-72 Warn(无计数/无退避/无重试)。:137-138 注释自认「受理即成功——抽取在服务端后台跑,429 静默丢的观测缺口属服务端」。
6. 拨测:capture.go:178-248 每 10 分钟(:179)无鉴权 GET &lt;base>/health(:229-234),连续 3 次(:181)失败置红;全文件仅两个状态原子量 :49-50(openVikingProbeFails/openVikingProbeOK)。实测 curl https://openviking.aliang.xin/health → 200 {"status":"ok","healthy":true,"version":"v0.5.5","auth_mode":"api_key"};无鉴权 GET /mcp → 401。
7. 状态面:app/http/services/agent_openviking.go:331-339 OpenVikingStatus{Enabled,Mode,Endpoint,Registered,ProbeHealthy,ProbeFails,ByoDetected}——无 ensure 失败原因、无 capture 计数/最近成功时间;agent_integrations.go:82-88 AgentIntegrationOpenViking 同 5 字段;AgentIntegrationsSettings.vue:222 只取 data.notes(:151-153 直出),openviking 字段未渲染(TODOS.md:209 已记)。
8. ensure 失败语义:agent_openviking.go:85-89 managed 铸 key 失败 return err(「managed 铸 key 未就绪:跳过本 boot」),调用方 :51-55 仅 Warn 一行;status 不携带该错误。
9. 卡片能力:app/website/src/components/settings/agent/OpenVikingSettings.vue:21-42 三态单选、:45-69 BYO endpoint/api_key、:72-86 状态灯(拨测态+注册态+BYO 提示)、:88-96 保存;无列表/浏览/删除;:4-5 注释「数据删除按钮挂起」。对比 AgentMemorySettings.vue:89 逐条 v-for、:138-139 删除、:438 编辑、:457 removeRow(window.confirm)。
10. 卡片文案:app/website/src/i18n/zh.js:787-811(title「OpenViking 跨设备记忆」;:789 description「默认开启（托管模式）：你的对话与排查知识会沉淀到 OpenViking 账户，跨设备检索共享。选择「关闭」并保存即自动移除托管条目。」;:791「托管（推荐）」;:801 statusHealthy「连接正常」;:803「未探测」),en.js:787-811 同;OpenVikingSettings.vue:14 头部「平台托管」徽标无 v-if、无条件渲染。
11. 聊天面:app/website/src 中 openviking 仅出现于设置页 7 个文件(agentCoreSettings.js/SettingsPage.vue/AgentPage.vue/OpenVikingSettings.vue/i18n zh+en/agentApi.js);ChatInfoDrawer.vue 仅 context/egress/failure/guards/runtime/stopReason/subagents/turns 字段;会话 journal 无 openviking 记录(含 openviking 的 Go 文件清单里无任何 journal 文件)。会话级 MCP 面板:zh.js:334-336「MCP 工具（本会话）…取消勾选即本轮起不再注入该 server」,ChatSettingsBar.vue:94-105,utils/chatSettings.js:141-146 下发 disabled_mcp_servers。
12. 内核侧 MCP 三道闸:agent_ai_agentcore.go:1708-1710(全局开关 EffectiveAgentCoreMCPEnabled)、:1711-1721(readOnly run 不注入 MCP)、:1725-1729(会话级 disabledMCPServers 过滤)——都只作用于工具注入,capture 不读其中任何一个。
13. 审批门:agent_ai_agentcore.go:2785-2793 未命中显式规则的 mcp__* 工具一律 decisionRequireApproval;默认审批模式为 ""(agent_approval_policy.go:408-419),bypass_all 才把 require 降为放行(:431-451);writeFamilyAgentAITool(:475-483)不含 MCP。本机日志实证:~/.aliang/logs/aliang_core-2026-11-24T11-13-30.775.log.gz 2026/11/20 08:39:21「approval-hook: MCP default gate require_approval tool=mcp__openviking__find … matched=none」→「MODE-OVERRIDE mode=bypass_all」→「AUTO-APPROVE」。
14. 本地记忆层对比:agent_ai_agentcore_memory.go:723-728 提取「项目约定、用户偏好、环境事实、踩坑教训」四类,:725 硬规则「禁止:密钥/token/密码/内网地址等敏感值宁漏勿泄」,:726 带对账 update op;:769 入参截 4000 rune;:428 注入 system prompt &lt;memory>。agent_ai_agentcore_mcp.go:6-7 红线仅覆盖「server 配置里的 env/headers 值…永不进日志/journal/审批卡」。
15. 隐私批状态:分支 feat/data-privacy-disclosure(worktree /Users/mac/MyProgram/GoProgram/nursor/alianggate-dataprivacy,HEAD b6c272d4 2026-11-27 22:55),6 个提交 d9f5b1ff/7b843dcf/93903351/e45b86b9/d917fd8e/b6c272d4,13 文件 +477/-18,含 DataPrivacyDialog.vue、agent purge 端点与路由(分支版 routes.go:332)、删除按钮、写实文案(dataPrivacy_* / openViking_purge* i18n)。git merge-base --is-ancestor 93903351 对 master/origin/master/v1.1.180 均否;git tag --contains 93903351 为空;git rev-list --left-right --count master...feat/data-privacy-disclosure = 241/6。分支版 agent_openviking.go:401 openvikingPurgeRemote 仍拨 config.APIBaseURL()。实施计划 docs/superpowers/plans/2026-11-27-data-privacy-disclosure.md Task 7(:774-789)的「alianggate agent 构建装机」「验收证据落盘」未勾选。
16. master 现状:app/website/src/components/SettingsPage.vue:309 `<a class="hover:text-primary" href="javascript:void(0)">{{ t('settings_privacy') }}</a>` 死链;app/http/routes/routes.go openviking 仅 status(:327 附近)+apply 两条路由;zh.js:789 旧文案。origin/master 同样无 DataPrivacyDialog.vue、无 purge 路由、旧文案、死链(直接读 origin/master 文件核实)。
17. 云端删除端点已部署:/Users/mac/MyProgram/AiProgram/vibe_on_phone/AliangPhoneServer/server/src/modules/routes/auth.ts:191-192 挂 handleOpenVikingPurge;提交 5138786(2026-11-27 23:06)∈ main/origin/main 及 tag v1.0.113–v1.0.117;k8s ns nursor deployment aliang-phone-agent-server 镜像 register.liang.home/library/aliang-agent-server:aliang-20261206-run01-legacy-2928e3d(commit 2928e3d 含 5138786)。但 alianggate 任何发布 tag/master 都没有调用它的客户端。
18. 删除权限:docs/superpowers/specs/2026-11-17-openviking-integration-phase2.md:136「设备侧 key 为 USER 角色…forget/set_acl 需 manage,USER 调不动」;agent_openviking.go:45-47 openVikingExcludeTools 仅裁 list_users/list_groups/get_acl/set_acl/privacy_tree/privacy_upsert;spec :161 验收项「删除按钮真正按用户域抹除」与 :160-168 全部未勾选;TODOS.md:198-200 仍记「数据删除按钮挂起…待办:拍板」(与隐私 spec §4 已拍板「关闭=保留,删除走显式按钮」不一致)。
19. 本机(dogfood 机)实证:~/.aliang/config.json 的 customer 仅 [ai_rules, proxy, proxy_rules],无 openviking 段(=默认开);~/.aliang/mcp.json 不存在;~/.claude.json 15 个 mcpServers 无 openviking;~/.aliang/logs/aliang_core-2026-11-28T01-53-47.692.log.gz 16 条 + aliang_core-2026-12-03T18-47-43.181.log.gz 31 条「openviking: startup heal failed … credential endpoint status 404」(2026-11-27 21:30:53 → 2026-12-03 18:40:40,共 47 条);全部留存日志(含当前 aliang_core.log)「openviking: capture *」0 条;已装 App 1.1.147-local(/Applications/Aliang.app,二进制 2026-11-28)。
20. managed 链路时序:凭证端点基址修复 889338b3 仅存在于 v1.1.180(2026-12-04,GitHub Latest);v1.1.126–v1.1.179 的 agent 拨 APIBaseURL()(官网 Go 后端)恒 404(agent_openviking.go:98-107 注释留痕)。即默认开后一周 managed 设备全部未接线,v1.1.180 起 boot 才自动铸 key 接线。
21. 手机端:/Users/mac/MyProgram/AiProgram/vibe_on_phone/AliangVibeCodingPhone/src 与 AliangPhoneServer/server/src 对 disabled_mcp_servers / disabled_skills 0 命中;RN 无 openviking/记忆设置界面;AliangVibeCodingPhone/src/utils/agentCommands.ts:31 `{ name: 'memory', … scope: 'builtin', remote: 'unsupported' }`;PhoneServer 出站帧只带 effort/approval_mode/context_window(server/src/modules/ai/agentPublish.ts:115,219,315,362)。手机发起的回合走同一 agentcore 路径(agent_ai_types.go:124-138 origin=phone;capture 调用点无 origin 判定)。Phase2 spec:23「手机端配置卡…另批次」;隐私 spec :24「手机端(RN)说明页:用户拍板仅仪表盘」。
22. 用户文档:README.md / README.zh-CN.md / docs/tutorials/{zh_CN,en}/usage-guide.md 对 openviking 0 命中;官网仓 /Users/mac/MyProgram/GoProgram/nursor/sub2api-aliang 全文 0 命中 openviking,无对应隐私政策文本。
23. dogfood 验收口径:docs/superpowers/specs/2026-11-20-openviking-dogfood-evidence.md:7(16 份人工策展脱敏文档灌入共享域 viking://resources/docs/aliang-ops/)、:13(find 纯语义盲测)、:28(9/10)、:32(litellm spend USD $0.00,定价未配)、:49(remember 探针沉淀的事件记忆与策展文档竞争 top-3)。验证对象是文档库检索,不是自动 capture→recall 闭环。
24. 反馈信号:app/http/routes/routes.go 无 feedback/rating/thumb 类路由;zh.js/en.js 无相关键(grep feedback|点赞|点踩 仅命中 zh.js:1615 agent_disabledFeedback「Agent 模式已关闭。」);ChatMarkdown.vue:76,348-352 的 FEEDBACK_RESET_MS 是复制按钮「已复制」复位。全仓无「用户画像/user profile」类跨项目偏好记忆。
25. 测试覆盖:app/http/services/agent_openviking_capture_test.go 共 7 例(:19,84,118,131,146,161,173),sanitize 用例只测 &lt;openviking-context> 剥离/截断;无「HTTP 200 内含 JSON-RPC error 或 isError:true」「敏感值脱敏」「会话级 MCP 开关/审批模式不影响或影响 capture」用例。

**核查者对事实的更正**

- facts[10]「会话 journal 无 openviking 记录(含 openviking 的 Go 文件清单里无任何 journal 文件)」不实:MCP 调用经 app/http/services/agent_ai_agentcore.go:1739-1741 的 onCall→coreJournal.appendTool 以 kind:"tool" 行落 journal(tool/summary/is_error),本机 ~/.aliang/ai-sessions/ai_7HkSWjxn87lx.jsonl(seq81 mcp__openviking__find)与 local-mwl6wqyvv5ysrg.jsonl(50+ 行)实证;缺的只是 capture 侧记录与「记忆」语义标注。按「文件名含 openviking」反推 journal 无记录的方法不成立。
- facts[20]「已装 App 1.1.147-local(/Applications/Aliang.app,二进制 2026-11-28)」:当前 launchd 实际运行的是 /Users/mac/MyProgram/GoProgram/nursor/alianggate-background/scripts/build-pkg/payload/Applications/Aliang.app(Info.plist 1.1.149-local,二进制 2026-12-03 18:39,feat/session-background-status@6b82c813,PID 94069 于 2026-12-03 18:40:08 启动);/Applications 的 1.1.147-local 不是在跑实例。两者均不含 889338b3,结论不变。
- finding-2 标题「47 次 boot 失败」:是 47 次 ensure 失败——ensure 除 boot 挂点(app/agentruntime/server.go:109)外,还在每次 authChanged 的 sync_now 后补跑(app/http/services/agent_service.go:1038-1043),按日 6/37/4 条显然非 boot 次数。
- facts[18]「提交 5138786 ∈ … tag v1.0.113–v1.0.117」:`git tag --contains 5138786` 实为 v1.0.111–v1.0.117 共 7 个 tag。
- facts[17]「routes.go openviking 仅 status(:327 附近)+apply」:HEAD/工作树实际在 app/http/routes/routes.go:337-338(:327 附近是分支版行号,分支另新增 :332 purge)。
- facts[11]「openviking 仅出现于设置页 7 个文件」:`grep -rli openviking app/website/src` 实为 8 个(另有 OpenVikingSettings.test.js),不影响结论。
- facts[12]「会话级 disabledMCPServers 过滤 :1725-1729」:实际代码块为 app/http/services/agent_ai_agentcore.go:1725-1738。
- facts[16]「计划 Task 7 装机/验收未勾选」作为证据偏弱:docs/superpowers/plans/2026-11-27-data-privacy-disclosure.md Task1-7 的勾选框全部为空(含已提交的 Task1-3,仅 Task 5 侦察项 :654 有 1 个 [x]);未出包的硬证据是 git 祖先关系与二进制 strings 无 purge/dataPrivacy 符号。
- facts[19]/finding-1「spec:136 USER 角色 key 调不动 forget」作为 spec 记载属实,但与本机 journal 相悖:~/.aliang/ai-sessions/local-mwl6wqyvv5ysrg.jsonl 2026-11-17T21:19:18Z、21:20:16Z、21:21:14Z 的 mcp__openviking__forget is_error=false(同 key 的 get_acl is_error=true)——该 Phase-1 key 的角色未核实,引用时应写「spec 记载,实测存疑」。
- facts[13]「agent_ai_agentcore.go:2785-2793 未命中显式规则的 mcp__* 工具一律 decisionRequireApproval」仅在 svc != nil(策略服务在场,生产常态)时生效;svc == nil 时走内置策略且 MCP 默认门不触发(agent_ai_agentcore.go:2779-2783)——结论不变,但表述应加此前置条件。

#### ux-observability-privacy-1 · P0 · 核查确认

**默认上云已随 21 个发布 tag 出货,而「披露+删除」整批搁浅在未合并分支——用户既无如实告知也无删除通道**

- **论断**:2026-11-26 把 OpenViking 翻成出厂默认开(nil=开),自 v1.1.126 起随 21 个发布 tag 出货;配套的「数据与隐私」批(卡片文案写实、「数据与隐私」弹层、「删除云端记忆」按钮、agent 侧 POST /api/agent/openviking/purge)在 11-27 晚于 feat/data-privacy-disclosure 完成全部 6 个提交后从未合并、未出包。已发布版本里用户看到的只有一句「会沉淀到账户」,页脚「隐私」是死链,卡片没有删除按钮;spec 记载 USER 角色 key 调不动 forget。云端 purge 端点已随 PhoneServer 部署上线,却没有任何已发布 agent 能调用它。
- **影响**:每个 agentcore 成功回合的用户文本+助手正文默认离开设备,进入运营方 openviking.aliang.xin 并经第三方 LLM 抽取(隐私 spec:5),而用户①不知上传时机与去向②无法删除③无法浏览。对站长而言这是顺序错误:「默认开」先于「可告知、可删除」落地;合规上是典型的「默认同意 + 无删除通道」(PIPL/GDPR 删除权)。手机-only 用户更完全没有触达面(见 ux-observability-privacy-3)。
- **定性**:疏漏(无推迟记录)。核查注:补充与提醒:(a)「计划 Task 7 未勾选」不能单独作证——整份计划 Task1-7 勾选全空(含已提交的 Task1-3),硬证据是 git 祖先关系+二进制无 purge 符号;(b)分支 openvikingPurgeRemote 仍拨 APIBaseURL()(分支版 agent_openviking.go:401),原样合并会复刻 credential 404,须同改 AgentBaseURL();(c)spec:136「USER 调不动 forget」有本机反证:~/.aliang/ai-sessions/local-mwl6wqyvv5ysrg.jsonl 中 Phase-1 claude-code key 调 mcp__openviking__forget 对 viking://user/claude-code/skills/…(2026-11-17T21:19:18Z)与 viking://resources/aliang-smoke/mcp-probe.md(21:20:16Z)is_error=false,同 key 调 get_acl 失败——该 key 角色未独立核实;(d)「21 个 tag 出货」指默认开代码,managed 实际上送仅自 v1.1.180 起生效(前 20 个 tag 对 managed 用户恒 404,BYO 用户除外),「大规模上传始于修复版」是推断。

#### ux-observability-privacy-2 · P1 · 核查修正

**「默认开」却在真实设备上静默失效,仪表盘零归因——站长自己的机器 47 次 boot 失败、0 次上传**

- **论断**:「默认开」却在真实设备上静默失效,仪表盘零归因——站长自己的机器 47 次 ensure 失败(boot 与凭据落地后的补跑合计,并非 47 次 boot)、留存日志 0 次上传;当前实际在跑的是 alianggate-background worktree 构建的 1.1.149-local(2026-12-03 18:39 构建,分支 feat/session-background-status@6b82c813 不含 889338b3),/Applications 的 1.1.147-local 并非当前 launchd 实例。其余论断(ensure 只 Warn、status 无原因字段、无条目时拨测复位「未探测」、capture 零日志、卡片=托管已选+未探测+未注册)全部成立。
- **影响**:这直接解释了「感觉差得远」:v1.1.126–v1.1.179(11-27→12-04)全舰队 managed 设备的 OpenViking 都没接线——用户以为有记忆,实际零沉淀;站长本机至今仍未接线、从未上传过一回合。同一静默模式今后还会复现(凭证端点任何非 200、BYO key 为空、注册表被清、apply 失败),而产品面永远显示「已开启」。
- **定性**:疏漏(无推迟记录)。核查注:定性:ensure「静默跳过本 boot(Warn)」是 Phase2 spec §7.1(:83)明文失败语义、capture 无条目静默是 capture.go:16-17 文件头设计——两者均定于 opt-in 时代;「默认开但未接线要可见」在 Phase2 spec/隐私 spec/TODOS 0 命中,且 credential 404 缺陷修复前也未入任何账,属翻转后未复审的真实缺陷。ensure 触发点两处:app/agentruntime/server.go:109(boot)与 agent_service.go:1038-1043(authChanged 后补跑),故日志条数≠boot 次数。当前 aliang_core.log(12/04 02:47 起)openviking 0 行=进程自 12/03 18:40 未重启、capture 因无注册表条目静默返回,与代码一致。修复提交 889338b3 message 另证 172.16.0.112/172.16.0.196 同症。

#### ux-observability-privacy-3 · P1 · 核查确认

**用户以为能关的开关都拦不住上送:会话级 MCP 勾选、MCP 全局开关、readOnly、审批门都不管 capture;手机端连开关都没有**

- **论断**:聊天页「MCP 工具（本会话）」取消勾选 openviking、关闭 MCP 全局开关、readOnly run 都只是不把工具注入内核;宿主侧 capture 是独立的 HTTP POST,只看 OpenViking 卡开关 + 拨测 + 注册表。同时 recall(find)默认要过「MCP 默认门」审批,而上送(remember)从不问——读自己的记忆比上传对话管得更严。手机 App/PhoneServer 从不构造 disabled_mcp_servers,手机会话无任何 OpenViking 开关或说明,手机发起的回合同样经 capture 上送。
- **影响**:用户在本会话里明确关掉 OpenViking 后,该会话对话仍被上传——「我关了」与事实不符,是会侵蚀信任的控制错觉;选 read_only/ask_all 审批挡位的用户同样被绕过。只用手机、从不打开仪表盘的用户则连唯一的开关(设置卡)都摸不到,却被默认上传。
- **定性**:疏漏(无推迟记录)。核查注:run.readOnly 实为 goal-fork 派生(agent_ai_session_flow.go:386、agent_ai_run_msg.go:118),与审批挡位 read_only 是两个概念,finding 并列陈述但各自属实。会话级提示文案字面只承诺「不再注入」未承诺「不上传」,字面无假但与用户直觉冲突且无补充说明。手机无配置卡=Phase2 spec:23/隐私 spec:24 明文推迟(定于 opt-in 期,默认翻开后前提已变未复审);会话级/全局开关/审批挡位不拦 capture 在两份 spec 0 讨论,非刻意。

#### ux-observability-privacy-4 · P1 · 核查修正

**观测只有一盏 /health 绿灯:committed=HTTP 200、失败不计数零退避、recall 零指标、聊天面零痕迹**

- **论断**:观测只有一盏 /health 绿灯:committed=HTTP 200、失败不计数零退避、无 recall 命中/有用性等任何聚合指标、capture 在聊天面与会话 journal 零留痕;但「会话 journal 无 openviking 记录」不实——recall/remember 的 MCP 调用会以通用 tool 行落 journal(kind:"tool",tool=mcp__openviking__find/search/remember,含 summary 与 is_error),缺的是「记忆」语义标注、capture 侧记录与聚合指标,而非完全零痕迹。
- **影响**:无法回答「记忆到底存进去了吗、被用上了吗、值不值」——站长觉得「差得远」时,产品拿不出任何数据区分是写失败、抽取失败还是 recall 根本没发生。默认开后全舰队逐 run 打点,任何限流都表现为静默丢记忆,而日志里全是 committed。dogfood 的 9/10 验的是人工策展文档库的检索(dogfood-evidence.md:7,13),不是自动 capture→recall 闭环,等于生产链路从未被度量。
- **定性**:spec 明文推迟。核查注:定性混合:「失败即弃」是 Phase2 spec §4 决策表明文(:35「仅成功回合(detached goroutine,失败即弃)」),拨测只探 /health 且不自动关停是 §7.5(:109)明文——这两点 DELIBERATE;但「受理即成功/429 静默丢」自称「已入审计遗留账」只在代码注释里,TODOS.md/两份 spec 检索「受理即成功|429|退避」0 命中,所谓遗留账不在仓内文档;recall 指标与聊天面「记忆」提示从未出现在任何计划,属遗漏。未核实项:仪表盘/手机是否把 MCP tool_use 渲染成可见工具卡(仅确认 journal 落行与内核流带 tool_use 块 app/agentcore/stream.go:296)。

#### ux-observability-privacy-5 · P1 · 明文推迟

**上云前不做任何敏感值脱敏——与本地记忆层「宁漏勿泄」硬规则形成反差**

- **论断**:capture 把最后一条用户消息与助手正文原文(各至多 32K rune)直接上送,唯一处理是剥 &lt;openviking-context>。用户粘贴的日志/配置、助手在正文里复述的文件内容或环境变量值(例如读 .env 后在回答中引用)会原样进入运营方 OpenViking 并经第三方 LLM 抽取;而只留在本机的本地记忆层反而有「密钥/token/密码/内网地址 宁漏勿泄」的 LLM 硬规则和 4000 rune 入参上限。叠加 ux-observability-privacy-1(不可见、不可删),敏感内容一旦上送即不可挽回。
- **影响**:这是数据最小化的缺口,且方向是反的:越敏感的内容(用户亲自粘贴的凭据、排查时 cat 出来的配置)越可能出现在用户消息与助手正文里。spec 所依赖的「服务端 privacy 机制」在本仓没有任何对接或验证证据。本条中「助手正文可能回显密钥」是基于代码路径的推理(未用真实密钥复现),上传原文这一点是确定的。
- **定性**:spec 明文推迟。核查注:豁免定于 2026-11-17 opt-in 时期(当时 types.go@0829febd:890-892 `return c.effectiveOpenViking() != nil`,nil=关);2026-11-26 翻默认开后未复审,隐私 spec(11-27)全文对「正文脱敏」0 命中——建议按「前提已变」重审而非简单结案。另:「spec 承诺剥离 headers/env 值而实现未做到」略有拔高——该红线针对 MCP server 配置值,capture 结构上不含 tool 记录,配置值只有经助手正文回显才会进入;核心论断(用户/助手原文零脱敏上送)确定成立。「助手正文可能回显密钥」为代码路径推理,finder 已自标未实测。

#### ux-observability-privacy-6 · P2 · 核查修正

**零反馈回路:无显式信号、无纠错通路、无用户画像**

- **论断**:无点赞/点踩/「记错了」任何显式信号入口(前后端均无),无跨项目用户画像,OpenViking 层无产品级浏览/纠错/删除面;但「没有这不对→forget/update 链路」需修正——forget 并未进 excludeTools(agent_openviking.go:45-47),属保留给模型的 21 个数据面工具之一(Phase2 spec:105),用户可口头让 agent 代调 mcp__openviking__forget(须过 MCP 审批门),本机 journal 有成功先例——这是一条未设计、未披露、无 UI 的隐性通路,而非「全无链路」。
- **影响**:记忆系统的质量靠反馈闭环收敛;没有闭环,错误与过期记忆只增不减,用户对「它记得对不对」完全没有抓手,「harness」实际退化为单向日志上传。
- **定性**:疏漏(无推迟记录)。核查注:隐性通路的三重不确定性:①spec:136 称 USER key 调不动 forget,journal 先例用的 Phase-1 claude-code key 角色未核实(同 key get_acl 失败);②每次调用过 MCP 默认门审批(agent_ai_agentcore.go:2790-2793),审批卡标题泛化为「Approve Aliang Agent tool use」(:2857);③无任何文案告诉用户可以这样做。核心论断(无反馈闭环、错误/过期记忆不收敛)成立。

#### ux-observability-privacy-7 · P2 · 核查确认

**文案与 UI 过度承诺:「跨设备记忆」+「连接正常」+ 无条件「平台托管」徽标**

- **论断**:标题与描述让人以为对话会被自动记住并跨设备可用;实际是①recall 不自动(模型需自愿调 find/search,且默认要过 MCP 审批门)②只有 agentcore 内核写入(claude CLI/codex 不写)③「连接正常」只是 /health ④跨设备核心卖点的验收项至今未勾选 ⑤未提上传到运营方服务器与第三方 LLM ⑥未提「关闭不删数据」。另外卡片头部「平台托管」徽标无条件渲染,选 BYO 或关闭时仍显示。全部用户文档对 OpenViking 零提及。
- **影响**:期望与交付的落差本身就是「差得远」的一部分:用户按文案预期「它会记得」,实际得到的是一个需要手动问、默认还要点审批、且在本机可能根本没接线(ux-observability-privacy-2)的检索工具;dogfood 的 9/10 验的是人工策展文档库而非对话记忆(dogfood-evidence.md:7,13)。
- **定性**:疏漏(无推迟记录)。核查注:写实文案(隐私 spec §6.2)已在分支 93903351 完成未合并(分支 zh.js:765);「跨设备记忆」标题、无条件「平台托管」徽标、以及默认翻转未进任何发布说明(v1.1.126 tag 注释只写 Windows 崩溃)均无人记录。补充:v1.1.126–v1.1.179 期间 managed 恒 404,「跨设备检索共享」在那 20 个 tag 里对 managed 用户从未兑现。

**核查者补充(finder 未提出)**

- [P1] 本地「记忆」总开关关不住 OpenViking capture:app/website/src/i18n/zh.js:1701 agent_memory_title「记忆」、:1708「关闭后内核不提取也不注入记忆…」,但 EffectiveAgentCoreMemoryEnabled(processor/config/types.go:914-922)只 gate agentCoreMemoryExtractAsync(app/http/services/agent_ai_agentcore_memory.go:759-761)与 &lt;memory> 注入(:420);紧邻的 openvikingCaptureAsync(app/http/services/agent_ai_agentcore.go:2022-2023)不读它——用户关掉「记忆」卡后对话仍默认上送 OpenViking 并由服务端抽取,是比会话级 MCP 勾选更直接的控制错觉(卡片标题就叫「记忆」)。
- [P1] 仅在 ~/.claude.json 自建的 BYO 用户,在默认开下会被平台接管注册表与 capture,而 UI 却提示「平台未接管」:app/http/services/agent_openviking.go:187-202 先 upsert 注册表(平台入口+managed key)再查 claude.json,:231-237 对不同条目只跳过 claude 侧并置 byo 标志;app/http/services/agent_ai_agentcore_mcp.go:135-137「同名键注册表胜出」→ agentcore 工具面走平台入口;capture.go:128-135 只读注册表→上送到平台入口;卡面/集成报告文案 app/website/src/i18n/zh.js:806 与 app/http/services/agent_integrations.go:124 均写「平台未接管」。与 Phase2 spec:92「已有同名条目且非本平台托管写入→跳过+置报告状态」不符;测试 app/http/services/agent_openviking_test.go:193-194 把「注册表与 codex 块仍按真值」固化为预期。自建部署的用户从未同意把对话交给平台托管面。
- [P2] 「不劫持 BYO」启发式认不出指向平台入口的手工注册:agent_openviking.go:316-328 openVikingLooksOurs 只看 type=http 且 url==OpenVikingDefaultEndpoint;关闭态 cleanupOpenVikingClaude(:308-311)对「非 owned 但 looksOurs」的 ~/.claude.json 条目直接删除且零日志(文案 zh.js:796 只说「托管条目自动移除」)。Phase-1 dogfood 形态(Phase2 spec:7「仅本机手工注册 ~/.claude.json mcpServers.openviking,claude-code 专用 user key」)恰好命中;翻转前 nil=off(types.go@0829febd:890-892)期间每次 boot 都走 cleanup。本机旁证:2026/11/20 08:39 agentcore 仍能调 mcp__openviking__find(~/.aliang/ai-sessions/ai_7HkSWjxn87lx.jsonl seq81),如今 ~/.claude.json 无 openviking 条目且全部留存日志零相关留痕(因果为推测,代码路径确定)。
- [P2] capture 只读注册表、工具注入读三源,「已注册」语义失真:capture.go:128-135 仅取 ~/.aliang/mcp.json;agentCoreMCPRawServersIn(agent_ai_agentcore_mcp.go:126-137)读 ~/.claude.json+插件+注册表;OpenVikingStatus.Registered(agent_openviking.go:352-356)只反映注册表——既不代表 claude CLI full 档经 claude.json 的工具面可用,也不表达「工具在、capture 不在」(agent_openviking.go:231-237 把 BYO 条目保留在 claude 侧「留给用户手工收敛」时正是此态)或反之,状态灯与「已注册」组合无法告诉用户记忆链路到底哪一段在工作。
- [P2] recall 审批卡泛化,用户不知道批的是「查记忆」:agent_ai_agentcore.go:2857 `title := "Approve Aliang Agent tool use"`+MCP 默认门(:2790-2793),默认审批模式 ""(agent_approval_policy.go:408-419)下手机/网页每次 find/search 都弹泛化标题审批卡(除非 accept_for_session,:2822-2829),这是 recall 实际很少发生的直接摩擦之一,两份 spec 均未讨论。
- [P2] 退化 recall 与双记忆层混淆有实证但无观测:~/.aliang/ai-sessions/ai_7HkSWjxn87lx.jsonl seq81(2026-11-20T00:39:23Z)find 被以 query="placeholder query to satisfy tool routing (ignore)"、limit=1 调用;~/.aliang/ai-sessions/ai_7lgwZjPS1lDF.jsonl seq50(2026-11-19T10:59:37Z)模型 thinking「the memory section in system prompt is informational… I don't have a tool to update it directly… I could use mcp__openviking__remember」后自愿调 remember——本地 &lt;memory> 对模型只读,system prompt 仅注入本地块(agent_ai_agentcore.go:713-715),app/agentcore 与 prompt 构造处对 openviking 0 命中,Phase2 spec:173「共存期 prompt 标注来源优先级」未落地;现有指标面无从发现此类质量问题。


### 7.7 上游参照系

**已核实的现状事实**

1. 【版本锚点】下文 OV@main = github.com/volcengine/OpenViking@1ba89eaff71753cd426191c6e81bc3c2e20fd0b2(main HEAD,pushed_at 2026-12-06T03:52Z,晚于 v0.5.7/2026-12-01);OV@v0.5.5 = tag v0.5.5,即线上部署版本。上游 releases:v0.5.7(2026-12-01)、v0.5.6(2026-11-24)、v0.5.5(来源:GitHub API /repos/volcengine/OpenViking 与 /releases)。
2. 【上游·集成档位】OV@main docs/en/agent-integrations/16-capability-reference.md:17 原文:「Tools only. MCP clients, the Agent Plugins package, and the ov CLI let the model, or you, call OpenViking. There is no automatic recall or capture.」;:97「Agent-callable tools … Nothing happens until the model calls one. A plain MCP connection gives you only these.」;:99「Automatic lifecycle behavior runs from host events without the model asking」。v0.5.5 版同义表述在 :15-19。URL: https://github.com/volcengine/OpenViking/blob/1ba89eaff71753cd426191c6e81bc3c2e20fd0b2/docs/en/agent-integrations/16-capability-reference.md
3. 【上游·共享流基线】同文件 :31-42「The shared-flow baseline」共 10 行:Session start 注入 profile/记忆索引/技能目录并回放离线队列;Every prompt 自动 recall(session-aware,5 条消息内不重复);Every turn end capture;会话中由服务端 auto-commit(100,000 pending tokens 或 idle 30 分钟);Before compaction capture+commit;compaction/resume 后告知模型可用 session_history;Session end capture+commit;写失败入本地队列(保 7 天);文件工具碰 viking:// 则拒绝;Always available=全部服务端 MCP 工具+5 个 skill+doctor+共享配置。v0.5.5 版对应表「What runs automatically」中 Claude Code 提交阈值为「At 20,000 pending tokens」(客户端轮询)。
4. 【上游·自建集成成本表】同文件 :689-699:OpenViking gateway=Minutes(recall/capture/commit 由网关代做);Connect over MCP=Minutes(Automatic recall and capture: None; the model calls tools itself;Commits: Only remember, in its own session);HTTP API/SDK=Hours(You build it);Add a shared-flow host=Days(全基线)。:741-743 自建三规则:context-mode recall 带 session_id 与 dedup_turns;适配器超时不得截断共享代码算出的 deadline;关停时 commit 或给会话配 auto-commit policy。v0.5.5 版该表无 gateway 行(:779-786)。
5. 【上游·官方 Claude Code 插件 hooks】OV@v0.5.5 examples/claude-code-memory-plugin/hooks/hooks.json:5-112 注册 9 个事件:SessionStart(session-start.mjs,120s)/UserPromptSubmit(auto-recall.mjs,60s)/PostToolUse:Read(skill-experience.mjs)/PreToolUse:Read|Glob|Grep|Edit|Write|Bash(uri-guard.mjs)/Stop(auto-capture.mjs,45s)/PreCompact(pre-compact.mjs,30s)/SessionEnd(session-end.mjs,30s)/SubagentStart(subagent-start.mjs,10s)/SubagentStop(subagent-stop.mjs,45s)。OV@main 合并为 examples/agent-hook-plugin/hooks/hooks.json:5-101 共 8 个事件(移除 SubagentStart;hosts/claude-code/host.mjs:141-143 注释:「Hooks inside a subagent do not fire; its stop is the only event that sees it」)。URL: https://github.com/volcengine/OpenViking/blob/v0.5.5/examples/claude-code-memory-plugin/hooks/hooks.json
6. 【上游·读路径 payload】OV@main examples/agent-hook-plugin/lib/flow/prompt.mjs:55-67 每个 prompt 调 recallDetailsForPrompt → lib/recall-core.mjs:113-162 构造 body {query, mode:context, purpose:coding, score_threshold:0.35, session_id, query_expansion, dedup_turns:5, 可选 quotas/max_tokens/rewrite} → :506 POST /api/v1/search/search;不可用降级 :627 POST /api/v1/search/recall → 逐源 find(viking://~/memories、viking://~/skills,:15-18);:465-470 注入模板 &lt;openviking-context>Relevant context from OpenViking. It is this user's own saved history…。默认 recallLimit 10 / recallMaxTokens 1600 / recallTokenBudget 2000 / minQueryLength 3 / scoreThreshold 0.35 / autoRecall 默认 true(v0.5.5 scripts/shared/config-schema.mjs:73-91);Claude Code prompt 事件总预算 20s(hosts/claude-code/host.mjs:147)。
7. 【上游·SessionStart 注入】OV@main lib/flow/start.mjs:22-24,33-35,73-103:先 replayAgentPending,再注入 &lt;openviking-context source=session-start>,内含 &lt;user-profile uri=…>、&lt;available-memories>(preferences/entities 索引)、&lt;available-skills>(16-capability-reference.md:273-300;profileTokenBudget 10000 tok,skillCatalogTokenBudget 1200 tok,Claude Code 整块 ≤9500 bytes);compact/resume 后追加 &lt;openviking-context source=session-history> 指针块教模型用 session_history 查原文(lib/session-history-pointer.mjs:21-49)。v0.5.5 等价:examples/claude-code-memory-plugin/scripts/session-start.mjs:191 组包,经 hookSpecificOutput.additionalContext 下发(:57-65)。
8. 【上游·写路径 payload】OV@main lib/flow/capture.mjs:60-75,113-124:transcript 自游标起增量解码 → addAgentMessages → lib/agent-hook-runtime.mjs:284-289 POST /api/v1/sessions/{id}/messages/batch(≤100 条);每条 payload {role, parts:[{type:text, text} | {type:tool, tool_id, tool_name, tool_status, tool_input, tool_output}], turn_id?, created_at?, peer_id?}(lib/capture-utils.mjs:187-206,539-555);清洗剥 &lt;openviking-context …>/&lt;relevant-memor…>/&lt;\system-reminder>(:680-701)。v0.5.5 同形:examples/claude-code-memory-plugin/scripts/auto-capture.mjs:164-187,注释「tool calls/results are dedicated `tool` parts, not inlined into content」。
9. 【上游·remember 语义】OV@v0.5.5 openviking/server/mcp_endpoint.py:1476-1511:remember(messages: list[StoreMessage]),StoreMessage 仅 role 与 content 两个字段;docstring「Use when the user says 'remember this', shares preferences, important facts, or decisions worth persisting.」;实现为 session_id = mcp-store- 前缀加 uuid4().hex[:12] → 逐条 add → 立即 commit_async,返回 task_id。OV@main 16-capability-reference.md:127:「remember creates a one-shot session named mcp-store-&lt;id> … It is the only MCP tool that commits. … No MCP tool commits the agent's current conversation; that is the job of the automatic hooks.」
10. 【上游·skill 明令禁止把日常对话塞进 remember】OV@main examples/agent-hook-plugin/skills/openviking-memory/SKILL.md:36-39「End — the plugin captures and commits the conversation automatically … This is why you rarely need `remember`: anything discussed at length will be extracted anyway.」;:61-63「`remember` — only for what the user explicitly asks to keep … Do not mirror routine conversation into it.」;:27-30「Start — the OpenViking plugin has usually already injected recalled context … (look for an `<openviking-context>` block). Check it before searching」。URL: https://github.com/volcengine/OpenViking/blob/1ba89eaff71753cd426191c6e81bc3c2e20fd0b2/examples/agent-hook-plugin/skills/openviking-memory/SKILL.md
11. 【上游·提交与失败处理】OV@main lib/flow/commit.mjs:14,21-30,37-61:compaction/session end 时 commit {keep_recent_count:0};首次写入后 PATCH /api/v1/sessions/{id}/config 设 auto_commit_policy {pending_token_threshold:100000, message_count_threshold:0, idle_timeout_seconds:1800, keep_recent_count:0, min_commit_interval_seconds:0},「The plugin never checks a threshold itself」;v0.5.5 为客户端轮询 pending_tokens ≥ commitTokenThreshold(默认 20000)即 commit(auto-capture.mjs:406-424;config-schema.mjs:159)。离线队列 ~/.openviking/pending:网络错/408/429/5xx/「2xx 但不是服务端答案」入队,会话开始回放 ≤50 条且保序,保 7 天(examples/agent-hook-plugin/DESIGN.md:15-16;16-capability-reference.md:409-424)。
12. 【上游·服务端 MCP 工具】以 openviking/server/mcp_endpoint.py 的 @mcp.tool 注册为准:v0.5.5=27 个、v0.5.6=27 个、v0.5.7=28 个(新增 session_history)、OV@main=28 个。v0.5.5 清单——检索/浏览:find, search, rule_search, read, download, list(函数名 ls), tree, grep, glob;写:remember, write, edit, add_resource, add_skill;删:forget;隐私:privacy_tree, privacy_resolve, privacy_upsert;外部 MCP:find_mcp_tools, invoke_mcp_tool;监听:list_watches, cancel_watch;账号/ACL:list_users, list_groups, get_acl, set_acl;状态:health。MCP 面没有任何会话写入/commit/读会话上下文的工具(该文件 grep commit 仅命中 :1502,remember 内部);会话能力只在 REST /api/v1/sessions/…(docs/en/api/05-sessions.md:687 get_session_context/:1077 add_message/:1288 batch_add_messages/:1406 commit)或 Go SDK(sdk/go@v0.5.5 sessions.go:60 UpdateSessionConfig/:91 GetSessionContext/:115 AddMessage/:141 BatchAddMessages/:155 CommitSession;retrieval.go:106 SearchContext 含 SessionID/Purpose/DedupTurns)。
13. 【上游·记忆类型与抽取】docs/en/concepts/02-context-types.md:85-93 内建 7 类:profile(~/memories/profile.md)、preferences/、entities/、events/、cases/、trajectories/、experiences/;06-extraction.md:168-174 流程「SessionCompressorV3 → ExtractLoop → MemoryUpdater」,「Trajectory, experience … runs only when that extraction produces at least one case. A session with no case therefore produces none of those execution-derived artifacts.」(v0.5.5 源码 openviking/session/compressor_v3.py:973-975:if not cases 则 return case_count 0);08-session.md:147-149 experiences 需 memory_policy.memory_types 含 experiences 且 agent_evolution.enabled。v0.5.5 默认:openviking_cli/utils/config/agent_evolution_config.py 中 enabled = RuntimeField(default=False);memory_config.py:12-16 SessionAutoCommitConfig.enabled default False;openviking/session/memory_policy.py:81-85 未显式给 experiences 时把 cases/trajectories 从 memory_types 剔除。commit 两阶段:Phase 1 归档返回 task_id,Phase 2 后台写 .abstract.md/.overview.md/memory_diff.json/.done(08-session.md:103-117)。working-memory 摘要自 0.5.0 默认关,需 memory_policy.working_memory.enabled 或 commit 时 enable_working_memory=true(docs/en/guides/working-memory-default-off.md:3-6,50-58)。
14. 【上游·OpenClaw(非 Claude harness)】docs/en/agent-integrations/03-openclaw.md:87-121:插件占据 contextEngine 槽位;before_prompt_build 每回合 recall 一次返回 {prependContext}(examples/openclaw-plugin/plugin/openviking-prompt-recall-hook.ts:49-88);assemble 用 getSessionContext(tokenBudget) 组 [Session History Summary]+活跃消息+systemPromptAddition;afterTurn 把新回合(含 tool parts)写入 OV 会话(services/context-lifecycle-service.ts:1025-1055),pending_tokens ≥ tokenBudget×0.5(128000×0.5)即 commit(:1057-1081);before_reset commit(plugin/openviking-lifecycle-hooks.ts:40-59);compact() commit 后用 archive overview 充当摘要;session_end 不 commit、无离线队列。该页首行现已改为「Recommended: connect through OpenViking Gateway」。
15. 【上游·Gateway(beta)】docs/en/guides/15-gateway.md:7-15:模型 API 代理,「There is no plugin to install and no code or prompt to change」;docs/en/gateway/01-how-it-works.md:27-37 每条新 user message 追加 &lt;openviking-context source=gateway-recall>(等待 ≤2s),:46-84 新会话注入 &lt;openviking-context source=gateway-session-start>(soul+profile+记忆/技能目录,4000 tok),:99-110 回合结束保存到 gateway-… 会话并按 100k tokens/idle 1800s 提交,:121 90% 上下文窗口时压缩;局限 :147-148(看不到工作目录、工具调用无逐次审批);:124-131 请求中出现插件注入块或 X-OpenViking-Plugin 头即让位;适用 :101-106「the client has no OpenViking plugin … or your own app that calls a model API」。
16. 【行业·harness 定义】OpenAI《Unlocking the Codex harness》https://openai.com/index/unlocking-the-codex-harness :harness=「the agent loop and logic that underlies all Codex experiences」「the core agent loop that orchestrates the interaction between the user, the model, and the tools」,职责含 thread 生命周期与持久化(creates, resumes, forks, and archives threads)、配置与鉴权、工具执行与扩展(MCP/skills)、审批、上下文压缩。LangChain《The Anatomy of an Agent Harness》https://www.langchain.com/blog/the-anatomy-of-an-agent-harness :「Agent = Model + Harness」「A harness is every piece of code, configuration, and execution logic that isn't the model itself.」,组件含 System Prompts、Tools/Skills/MCP、编排逻辑、「Hooks/Middleware for deterministic execution (compaction, continuation, lint checks)」、「Harnesses support memory file standards like AGENTS.md which get injected into context on agent start.」。Anthropic《Effective harnesses for long-running agents》https://www.anthropic.com/engineering/effective-harnesses-for-long-running-agents :「each new session begins with no memory of what came before」「compaction isn't sufficient」,靠 progress 文件等工件跨上下文窗口续跑。
17. 【参照·Claude Code 自身 harness】https://code.claude.com/docs/en/memory :每个会话从空上下文开始;CLAUDE.md 每会话加载;auto memory 的 MEMORY.md 索引「the first 200 lines or 25KB … load at session start」(确定性注入而非模型自愿),主题文件按需读;记忆分 user/feedback/project/reference 四类,「Claude doesn't save something every session」;「Hooks execute as shell commands at fixed lifecycle events and apply regardless of what Claude decides to do.」。https://code.claude.com/docs/en/hooks :SessionStart/UserPromptSubmit 的 additionalContext 注入点、PreCompact、SessionEnd、SubagentStop(agent_transcript_path)。
18. 【上游·不存在的概念】全仓库树(9494 条路径)与 docs/en 中「seek」仅命中 DeepSeek Harness(DSH),没有「seek 工作流」;没有名为 session_commit 的工具;OpenViking 自我定位为「context database」(README.md:42-44:「OpenViking is an open-source context database for AI agents — one filesystem for everything an agent knows: knowledge, memory, and skills.」)。
19. 【本仓·写路径】/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/http/services/agent_ai_agentcore.go:2018-2023 成功分支并列调用 agentCoreMemoryExtractAsync 与 openvikingCaptureAsync(run.sessionID, agentCoreLastUserText(messages), assistantOutput);app/http/services/agent_openviking_capture.go:91-101 组 [{role:user, content},{role:assistant, content}] → :139-148 MCP JSON-RPC tools/call name=remember;:104 日志「openviking: capture committed」;:167-170 仅判 HTTP 200;:11-12 注释明确 tool/approval/end 记录不进 capture;:137-138 注释自认「429 静默丢的观测缺口属服务端」。另两内核收尾点 app/http/services/agent_ai_run_cli.go:439、app/http/services/agent_ai_codex_proto.go:1344 仅 appendAssistantHistory。全仓 Go 代码无 /api/v1/sessions、/api/v1/search 调用。
20. 【本仓·读路径与剥离正则】app/ 与 processor/ 下 grep openviking 无任何 prompt/skill/system 提示(相关 Go 文件仅 routes.go、agent_handler.go、agent_service.go、agent_openviking.go、customer_config_service.go、agent_integrations.go、agent_openviking_capture.go、agent_ai_agentcore.go、app/agentruntime/server.go、processor/config/types.go 共 10 个,均为接线/状态/拨测);并行本地记忆层 app/http/services/agent_ai_agentcore_memory.go:28 单条 ≤500 字符、:35 注入预算 6000 字符、:428 &lt;memory> 块进 system prompt。agent_openviking_capture.go:44 的 openVikingContextBlockRe 为 (?s)&lt;openviking-context>.*?&lt;/openviking-context>|&lt;openviking-context>.*$,只匹配无属性形态;上游剥离正则(OV@main lib/capture-utils.mjs:684)以 &lt;openviking-context 开头、用 [^>]*> 允许任意属性并带 gi 标志,且上游实际注入形态带属性:source=session-start(start.mjs:23)、source=session-history(session-history-pointer.mjs:36)、source=gateway-recall(gateway/01-how-it-works.md:32)。
21. 【本仓·设计决策】docs/superpowers/specs/2026-11-17-openviking-integration-phase2.md:21 非目标「回合前自动 recall 注入:Phase 2+。先验证工具自助模式价值,避免与现有 &lt;memory> 注入双份烧 token」;:95-100 §7.3 capture 只挂 agentcore,原文写「上传:OpenViking session commit 接口」;:101 注入标记防回吃引自官方教训;:92 官方 Claude Code 插件共存检测「二选一」;:149-156 §11.1 四条验收线。docs/superpowers/specs/2026-11-20-openviking-dogfood-evidence.md:验收线 1 的 9/10 是人工 find 检索策展文档(viking://resources/docs/aliang-ops/),非 agent 回合内验证。
22. 【本机·接线实测(仅此 dogfood 机)】~/.claude.json 的 mcpServers 15 个、无 openviking 条目;~/.aliang/mcp.json 不存在;~/.openviking/ 不存在(官方插件未装,无 ovcli.conf 与 logs);~/.codex/config.toml 无 openviking——本机三内核当前既无平台注册的 OpenViking 工具面也无官方插件,读写全空;不代表其他设备。
23. 【线上·部署与配置】k8s nursor/deployment openviking 的 image=register.liang.home/library/openviking:v0.5.5-embed3(基于 ghcr.io/volcengine/openviking:v0.5.5),配置经 env OPENVIKING_CONF_CONTENT(secret openviking-ov-conf/conf.json)。pod openviking-6959dd4447-chfg8 内脱敏读取(只打印非敏感键):vlm.provider=litellm、vlm.model=openai/glm-5.3-flash、embedding.dense.provider=local(bge-small-zh-v1.5-f16,512 维)、memory.extraction_enabled=True、memory.version=v2(上游 memory_config.py:150-152 注明该键 deprecated/ignored,恒用 v3);未设置 server.agent_evolution、memory.session_auto_commit、rerank、retrieval.* → 取 v0.5.5 默认(agent_evolution.enabled=False、session_auto_commit.enabled=False、enable_intent=True、apply_rerank_to_context=False)。账户级 agent_evolution 覆盖未核实。
24. 【线上·数据实证】pod 内 /app/.openviking/data/viking/aliang/user/{claude-code,aliang,1}/sessions 共 13 个会话:12 个 mcp-store-* + 1 个 __openviking_resource_reason__,无 cc-/cx-/gateway- 前缀的持久会话;default 账户 0 个会话。12 个 mcp-store 中 11 个仅 1 条消息(单独 user 或 assistant)、1 个 2 条,history/archive_001/messages.jsonl 中 type=tool 的 parts 合计 0。4 个 archive_001 留有 .failed.json(stage=memory_extraction;错误为 litellm 模型路由类:Invalid model name glm-5.3-flash / LLM Provider NOT provided zhipu/glm-5.3-flash / No active subscription deepseek-v4.1-flash;会话 mtime 均为 2026-11-17)。8 个成功者的 memory_diff.json 仅产出 entities/events(1 个含 preferences),adds 合计 12。2026-11-21 之后全库仅新增 1 个会话(user=1,mcp-store-3b6be40871fa,2026-12-06 01:41,2 条消息,产出 1 entities + 1 preferences)。各用户 memories 目录下无 cases/trajectories/experiences。

**核查者对事实的更正**

- B-2 recall body:query_expansion/max_tokens/quotas 并非常驻字段,仅 recallQueryExpansion/recallMaxTokens/recallLimit 显式配置时发送(main examples/agent-hook-plugin/lib/recall-core.mjs:126-139;v0.5.5 scripts/shared/config-schema.mjs:80/:91/:92 均 sendOnlyWhenConfigured:true);无 session_id 时走 /api/v1/search/find(recall-core.mjs:326)。
- B-9 提交阈值:100000/0/1800 是 main 插件 PATCH 到会话上的 policy(lib/flow/commit.mjs:21-30),服务端自身 auto_commit_policy 默认是 150000 pending tokens / 100 messages / 86400s idle / keep_recent_count 0(docs/en/api/05-sessions.md:53-57,v0.5.5 同);v0.5.5 插件不下发 policy(v0.5.5 16-capability-reference.md:336)。
- B-12 Gateway 出处:「插件注入块/X-OpenViking-Plugin 头即让位」在 docs/en/guides/15-gateway.md:122-131,「适用场景」在同文件 :101-106,不在 docs/en/gateway/01-how-it-works.md;后者对应 :27-37/:46-50/:99-110/:121/:131/:147-148。
- finding-6 证据行:16-capability-reference.md:213-219 是删除能力表;5 skill 与 viking:// guard 在 :591,守卫规则在 :602,基线行在 :41。
- B-0 头名:X-OpenViking-Actor-Peer 出自 examples/agent-hook-plugin/lib/ov-http.mjs:33(:31-32 另有 X-OpenViking-Account/X-OpenViking-User);doc :576 只描述 workspace peer 概念。
- 「commit 仅命中 :1502」:grep 在 v0.5.5 mcp_endpoint.py 还命中 :1506,但那是返回文案字符串「Nothing was committed…」,非 commit 调用,结论不变。
- D events 目录:02-context-types.md:90 只写 `~/memories/events/`,YYYY/MM/DD 分层结构未能核实。
- 本仓事实:含 openviking 的 Go 文件为 12 个(多 agent_openviking_test.go、agent_openviking_capture_test.go);/api/v1/sessions 在 Go 中仅见于未跟踪的 app/http/services/agent_coord_live_test.go:73/:89/:104(coord 模块联调测试,非 OpenViking)——「无 OpenViking REST 调用」结论不变。
- 06-extraction.md:168 流程原文为「SessionCompressorV3 → ExtractLoop → MemoryUpdater → SemanticQueue」(调研截到 MemoryUpdater)。
- 版本锚点补全:v0.5.5 published_at=2026-11-13T13:13:11Z;main HEAD 与 pushed_at 与调研一致。
- Claude Code 文档归因:「apply regardless of what Claude decides to do」出自 code.claude.com/docs/en/memory(hooks 页无此句);hooks 页 agent_transcript_path 在抓取内容中被截断,由上游 v0.5.5 subagent-stop.mjs:7/:166 实际读取佐证。
- 【线上·部署与配置】各键(image tag、vlm.provider/model、embedding、memory.extraction_enabled、未设 agent_evolution/session_auto_commit)本次未复核(只读复核了数据目录、失败标记与 memory_diff 类型),维持调研原值待另维度核验。

#### upstream-reference-1 · P0 · 核查确认

**定位错配:OpenViking 只是记忆底座,我们停在「仅工具」最低档——接了 OpenViking ≠ 有了 harness**

- **论断**:上游把集成明确分为三档,「仅 MCP 直连/工具自助」被原文定义为没有自动 recall 与 capture;harness 的本体是宿主在固定生命周期事件上确定性执行的 capture→recall→inject→compact 代码,而不是一个等模型自愿来查的数据库。我们的现状=统一注册表挂 OpenViking MCP 工具 + agentcore 单点 per-turn remember,在上游「Build your own integration」成本表里落在 Connect over MCP 一行(自动行为=None,commit 仅 remember 的一次性会话);共享流基线 10 行里只做到 Every turn end capture 的残形(单内核、纯文本、无 tool parts)和 Always available 里的工具面(无 skill/doctor)。
- **影响**:这解释了站长「以为有了 OpenViking 就算实现了 harness,用起来差得远」:记忆只进不出、三内核里两个内核连进都没有、没有压缩续接;模型能否用上记忆完全取决于它是否自发调 find/search,而又没有任何 skill 引导。升级的起点不是调参,而是把集成升档:agentcore(进程内内核)对应上游「Host SDK callbacks run inside the host's process」形态(自带 host 模块把 run 事件喂给同一流程),或 Go 后端直连 REST/官方 Go SDK,或评估 Gateway。
- **定性**:spec 明文推迟。核查注:deferral=deliberate 有据:spec :21 非目标原文、:149-156 四条验收线;dogfood 证据文档 :13/:28 确为 `find`(纯语义、无会话上下文、limit 5)对 viking://resources/docs/aliang-ops/ 策展文档的 9/10。补充:上游最低档其实是「Agent Plugins package」(工具+skill,:697),我们连该档都未到——与 finding-6 一致。

#### upstream-reference-2 · P0 · 核查确认

**读路径整体缺位:无每回合自动 recall、无会话开始注入;只移植了 &lt;openviking-context> 的「剥离」半边,且比上游窄**

- **论断**:参照实现有两条确定性读路径,我们都没有:(1) UserPromptSubmit → POST /api/v1/search/search(mode=context、purpose=coding、带 session_id、dedup_turns=5、默认 1600 token 预算,失败降级 recall→逐源 find)→ 包成 &lt;openviking-context> 经 additionalContext 注入;(2) SessionStart → &lt;openviking-context source=session-start>(profile + preferences/entities 索引 + 技能目录),以及 compact/resume 后的 session-history 指针块。本仓唯一相关代码是 agent_openviking_capture.go:44 的剥离正则,它只匹配不带属性的 &lt;openviking-context>,对上游真实注入形态(source=session-start / session-history / gateway-recall)不生效。
- **影响**:记忆能否被用上=模型自发调用率,跨会话/跨设备「记得」的体感基本不会出现。潜在缺陷:一旦补上 recall,或用户同时装了官方插件/走 Gateway,现有正则剥不掉带属性的注入块,召回内容会被当作新对话 remember 回去形成自我强化(上游 lib/capture-utils.mjs:672-679 的 sanitizeCapturedText 正是为此而设)。
- **定性**:spec 明文推迟。核查注:deferral 拆分成立:spec:21 推迟 recall;spec:101 只搬剥离半边。正则缺陷可实证:上游注入块均带 source 属性(start.mjs:23、session-history-pointer.mjs:36、gateway/01-how-it-works.md:32),本仓正则对 `<openviking-context source=…>` 不匹配。

#### upstream-reference-3 · P0 · 核查确认

**写路径原语错位:把 remember 当每回合 capture 用——丢工具轨迹、丢会话连续性、每回合触发一次后台抽取;根因是 MCP 面根本没有会话写入/commit 工具**

- **论断**:上游 capture=把完整回合(含 tool 调用与结果的结构化 parts)写入一个跨回合持久的会话(cc-&lt;id> 等),到压缩/会话结束/阈值时才 commit;remember 是一次性会话 mcp-store-&lt;id> 的立即提交,上游 skill 明文「Do not mirror routine conversation into it」。我们对每个成功回合的两条纯文本调一次 remember:没有 ToolPart、没有稳定会话 ID、没有档案,于是 session_history、archive overview、跨回合去重账本、查询扩展(都要求「有消息的会话」)全部用不上,且每个回合都启动一次 LLM 抽取任务。spec §7.3 写的本是「OpenViking session commit 接口」,但 v0.5.5 的 MCP 面没有任何会话工具,经 MCP 唯一能触发 commit 的就是 remember——MCP-only 的传输选型把集成锁死在了最低档。
- **影响**:(1) 记忆库只有零散的 entities/events 片段,没有「做过什么、怎么做的」;(2) 上游是 2 万(v0.5.5)~10 万(main)pending token 才提交一次,我们每回合提交一次,抽取成本与限流暴露被放大,且 remember 的 StoreMessage 只有 role 与 content 两个字段,工具轨迹在协议层就传不进去;(3) 修法不是换工具名而是换通道:Go 后端已持有 endpoint 与凭据(agent_openviking_capture.go:87 openvikingTransportFromRegistry),去掉 /mcp 后缀即 REST 基址,可直接走 BatchAddMessages + 会话 auto-commit policy + commit。
- **定性**:疏漏(无推迟记录)。核查注:修法可行性补充:v0.5.5 服务端已有按 policy 阈值的 message_write auto-commit(session_service.py:757-796),但 v0.5.5 插件不下发 policy(v0.5.5 16-capability-reference.md:336),自建集成须显式设 policy 或自行 commit——见 B-9 更正。spec:100 原文「上传:OpenViking session commit 接口」属实,实现落到 remember 属 oversight 的定性成立。

#### upstream-reference-4 · P1 · 核查确认

**最接近「harness」的经验类记忆(experiences/trajectories)在三道前提上全部不满足,线上实证 0 条**

- **论断**:experiences 是 OpenViking 里「越用越会做事」的部分(可复用执行经验,带 success/failure 结果分布;本人判断这是最贴近站长所想 harness 的能力),但产出链条是:带 ToolPart 的完整任务轨迹 → commit 抽取出至少一个 case → trajectories → experiences;并要求会话 memory_types 含 experiences、服务端 agent_evolution.enabled。我们:capture 丢掉全部工具记录;每回合 2 条文本不足以构成 case;线上 conf 未设置 server.agent_evolution,按 v0.5.5 默认为关。结果全库 memories 只有 entities/events/preferences。
- **影响**:即使补上自动 recall,能召回的也只是实体/事件类事实,不会累积「怎么做」的经验;要做到站长理解的 harness,必须三件事同时改:capture 保留 ToolPart(脱敏从「整类丢弃」改为字段级替换,上游做法是 captureFilters 对 tool_input/tool_output 做替换,lib/capture-utils.mjs:400-455)、改为会话 commit、打开服务端 agent_evolution 并在会话 policy 里声明 experiences。
- **定性**:未定。核查注:「最贴近站长所想 harness」为作者自标判断,无上游原文背书,保留为定性。账户级 agent_evolution 覆盖与集群 conf 各键(image/vlm/embedding/agent_evolution/session_auto_commit)本次均未复核,只读复核了数据目录与失败标记,维持调研原值待另维度核验。

#### upstream-reference-5 · P1 · 核查确认

**生命周期覆盖 1/9:只有 agentcore「成功回合」单点;claude CLI 与 codex 内核零写入;无 PreCompact/SessionEnd/SubagentStop 对应物**

- **论断**:参照把宿主事件成组接到同一流程:v0.5.5 官方 Claude Code 插件 9 个事件,codex 插件 5 个记忆事件;Stop 只负责 capture,提交发生在 PreCompact、SessionEnd 和服务端 auto-commit。我们只有 agentcore 成功分支一处(相当于 Stop 的一半,且走 remember),中断/失败回合不捕获,claude CLI 与 codex 两个内核没有任何写入,子 agent 没有独立会话,没有压缩前提交与会话结束提交,也没有压缩后给模型的 session-history 指针。
- **影响**:三内核里两个内核的对话完全不进 OpenViking;本机(dogfood 机)三个内核当前连工具面都没接上,站长自己的日常使用正是「零记忆」路径。v0.5.5 没有 session_history,即便现在补压缩后指针块也无工具可查,需随升级一并评估。
- **定性**:spec 明文推迟。核查注:deferral=deliberate 有据(spec:92 官方插件共存检测二选一;§7.3 只挂 agentcore),「两头落空无兜底」的判断成立。另:上游还有一条不依赖插件的 Log ingestion 路径可覆盖 claude CLI/codex 转录(见 missed),调研未提。

#### upstream-reference-6 · P1 · 核查修正

**连「工具自助」这最低档也没配齐:裸注册工具,无 skill 教模型何时查、无 viking:// 守卫、无 onboarding**

- **论断**:上游即便在最低档也是「工具 + 5 个 skill + 守卫」:16-capability-reference.md:697 Agent Plugins「Server MCP tools, plus skills that teach the model to use them」;:591 共享流宿主随附 5 skill(openviking-memory/openviking-skills/ov-experience-memory/openviking-rule-search/ov-memory-doctor)与 viking:// guard;:602 守卫规则(文件工具 deny+提示、shell 附 notice);基线行 :41。本仓只写注册表条目,无任何 prompt/skill/system 提示与守卫。
- **影响**:模型面对 21 个数据面工具(spec §7.5,约占 agentcore 128 工具预算 16%)却没有任何使用指引,默认不会主动查;把 viking:// 当文件路径去 Read 会直接失败。被 spec 当作前提去验证的「工具自助模式价值」,实际是在一个缺了 skill 的残缺形态上做的实验。
- **定性**:疏漏(无推迟记录)。核查注:claim 实质成立,仅证据行号引错;oversight 定性成立(spec 通篇只有 exclude_tools 裁剪 :105,无 skill/守卫/onboarding)。

#### upstream-reference-7 · P1 · 核查确认

**写入成功判定过宽且无反馈回路:HTTP 200 即记「capture committed」,无重试/离线队列,不读抽取结果;线上 4/12 抽取失败本仓零感知**

- **论断**:上游对写成功的定义很严:写入要求 JSON 体(requireJsonBody)、区分「2xx 但不是服务端答案」并重试、网络错/408/429/5xx 入盘队列保 7 天、游标只在服务端接受后前进、每次写落 last-capture.json、随附 doctor;而且 commit 成功只代表 Phase 1 归档,Phase 2 抽取是否产出要看 task 与 memory_diff.json。我们只要 HTTP 200 就记日志「capture committed」,不解析 MCP 响应体(JSON-RPC error 或 isError 结果同样是 200),失败只 Warn、无队列;10 分钟一次的 /health 拨测只能说明进程活着。
- **影响**:站长看到仪表盘「已连接/已 capture」却查不到记忆时无从定位:是没发出、被拒、还是后台抽取失败?线上确实有 1/3 的一次性会话在抽取阶段失败(部署期配置迭代所致;2026-12-06 那次成功),而本仓侧没有任何信号。补自动 recall 之前应先补这条回路,否则「召回不到」将无法归因。
- **定性**:spec 明文推迟。核查注:加强证据:v0.5.5 remember 返回纯字符串,「Nothing was committed for memory extraction (reason: …)」(mcp_endpoint.py:1504-1506)同样是 HTTP 200 且非 JSON-RPC error——本仓会记成「capture committed」;JSON-RPC error/isError 分支亦同。deferral=deliberate 有据(:137-138 注释 + spec:97「任何失败只 Warn」纪律),但属已登记债务而非已闭环。

**核查者补充(finder 未提出)**

- Log ingestion 上游离线导入路径(调研全漏):docs/en/agent-integrations/09-log-ingestion.md:3-28、:121-126(v0.5.5 同在;v0.5.5 16-capability-reference.md:844)——`openviking-server ingest` 读 ~/.claude/projects/*/*.jsonl 与 ~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl,adapter→ensure_session→batch add(≤100)→commit,会话 ID import__{harness}__{native_session_id},游标 ~/.openviking/ingest/state.db,默认双关。对本产品 claude CLI/codex 内核「零写入」缺口,这是一条不依赖插件/hook 的官方范式;agentcore 自有 journal(~/.aliang/ai-sessions/&lt;sessionID>.jsonl,spec:99)可照 adapter 自写。
- v0.5.5 服务端阈值 auto-commit 的真实前提:v0.5.5 openviking/service/session_service.py:757-796 `_should_run_auto_commit`(reason=message_write 按 policy 阈值触发)、:179-184 `_new_session_auto_commit_policy`(无 server.user_config_defaults 且 memory.session_auto_commit.enabled=False 时返回 None);docs/en/api/05-sessions.md:59 idle 提交还需服务端开关。finding-3 修法在 v0.5.5 可行,但必须显式下发 policy 或自行 commit。
- remember 的字符串级失败分支:v0.5.5 mcp_endpoint.py:1503-1506「Nothing was committed for memory extraction (reason: …)」以 HTTP 200 返回且非 JSON-RPC error——本仓 agent_openviking_capture.go:167 只判 200 会记「capture committed」,finding-7 的「成功判定过宽」比调研写的更严重。
- remember/write/edit 均标注 _DESTRUCTIVE_TOOL_ANNOTATIONS(readOnlyHint=False,destructiveHint=True,idempotentHint=False;v0.5.5 mcp_endpoint.py:282-287,:1482/:1518)——若 agentcore 审批策略对非只读工具要求确认,模型自发 remember 会被审批卡住(推测,未核本仓内核审批逻辑)。
- Gateway 与纯 MCP 注册兼容、但订阅登录不可用:docs/en/guides/15-gateway.md:131「OpenViking MCP tools alone, without a plugin, do not count. The gateway still adds memory and saves turns」;03-openclaw.md:3「The upstream needs its own provider API key, so a subscription login cannot be used」;15-gateway.md:110「you sign in to Claude Code with a Claude subscription」应选插件。评估 Gateway 路线时这对站长自用 Claude 订阅场景是硬约束。
- recall 无 session_id 即降级:main lib/recall-core.mjs:326 `sessionId ? "/api/v1/search/search" : "/api/v1/search/find"`——稳定会话 ID 不只关系 capture,也决定 recall 能否拿到查询扩展与跨回合去重。
- 上游另有 recall 调参专文 docs/en/agent-integrations/19-recall-tuning.md(存在于 main 树,调研未引用;本次未读内容),后续做 recall 阈值/预算调参时应以此为起点。
- MCP 传输风险(推测,降级):本仓 agent_openviking_capture.go:140-170 向 /mcp 端点裸发 tools/call,不带 initialize/Mcp-Session-Id;线上 12 个 mcp-store 会话证明 v0.5.5 当前接受,但官方插件写路径走 REST 而非裸 MCP tools/call,升级 v0.5.6/0.5.7/main 时需复验。


### 7.8 线上实证

**已核实的现状事实**

1. 【服务端·数据根】pod nursor/openviking-6959dd4447-chfg8(容器 openviking):/app/.openviking/ov.conf storage.workspace="./data"(进程 cwd=/app/.openviking),数据根=/app/.openviking/data;子树 viking/(312 文件 2.0MB)、_system/(queue/queue.db、usage_audit/usage_audit.sqlite3、snapshot)、vectordb/context、bot/。环境变量名(仅列名):OPENVIKING_CONFIG_FILE、OPENVIKING_CLI_CONFIG_FILE、OPENVIKING_CONF_CONTENT(多行,内嵌 vlm api_key,值不录)、OPENVIKING_PUBLIC_BASE_URL、OPENVIKING_PORT、OV_ROOT_KEY。
2. 【服务端·用户树】viking/aliang/user/ 下 5 个用户根:aliang、claude-code、dev-57ccfaa0、dev-7d2329d3、1;另有 viking/default/user/default。类目目录实际存在的只有 memories/{entities,events,preferences}、resources、sessions、privacy、peers、skills、tools;episodes/experience/agent(记忆类)/taxonomy 类目 0 个文件。
3. 【服务端·类目文件数】剔除自动骨架(.overview.md/.abstract.md/soul.md)后:entities 8 个(user/aliang 4、claude-code 3、user/1 1)、events 3 个(均在 claude-code)、preferences 1 个(user/1)、resources/probe 2 个(claude-code);dev-57ccfaa0、dev-7d2329d3、default/default 三个用户根 0 条内容(只有骨架)。全库自动骨架:.overview.md 71、.abstract.md 63、soul.md 6,合计 140 个(用户树共 307 个文件)。
4. 【服务端·会话总量】逐个读 viking/aliang/user/*/sessions/*/.meta.json:共 13 个会话,commit_count 均为 1,total_message_count 合计 14,归档 messages.jsonl 合计 26,097 字节,时间跨 2026-11-17 至 2026-12-06;9 个带 .done,4 个带 .failed.json。12 个是单消息会话(10 条 user 角色、2 条 assistant 角色,79–1765 字符)。
5. 【服务端·会话内容】13 个会话全部是手写冒烟/探针/运维手记,例如 claude-code/sessions/mcp-store-2091b326ff5f/history/archive_001/messages.jsonl:「[OVPROBE20261120 审计探针] 这条记忆用于验证 remember→VLM 抽取链路今日是否仍正常,内容无业务含义」;aliang/sessions/mcp-store-8ffd93197518/…:「alianggate 是 aliang 团队用 Go 语言实现的 AI 网关产品;…」。2026-11-21 至 12-05 零新会话;12-06 唯一会话(user/1/sessions/mcp-store-3b6be40871fa)正文:「请写一篇约 3000 字的短文,介绍 Kubernetes 的调度器、控制器模式与 Operator 原理,直接输出正文,不要调用任何工具,不要提问。」+ 8263 字符助手正文。该会话形态(user+assistant 两条,95 秒前有一组 MCP 握手+tools/list)与产品自动 capture 一致,推测是自动 capture 的唯一一次落地,但内容是模型输出探针而非编码会话(设备侧日志未核实)。
6. 【服务端·抽取物样例】(a) user/1/memories/preferences/user/写作任务输出方式.md:「要求撰写文章/长文时,期望直接输出完整正文,不要调用任何工具,也不要提出反问确认。委托写作时会明确指定篇幅要求(如本次要求约 3000 字)。」(b) user/1/memories/entities/软件技术/kubernetes.md(3171 字节)是通用 K8s 百科式摘要。(c) user/aliang 下同一实体两份:entities/服务/openviking.md 与 entities/软件项目/openviking.md;entities/产品/alianggate.md 与 entities/软件项目/alianggate.md。(d) claude-code 同一条 141 字符探针抽出两个 event:events/2026/11/20/litellm 主密钥轮换与盐值固化.md 与 盐值修复后抽取链路复验.md(source_extraction_id 同为 30866c77…,ranges="0")。profile 类 0 文件。
7. 【服务端·唯一高价值内容是手工的】账户级 viking://resources/docs/aliang-ops/ 下 16 篇运维手册(背景/根因/修法配方,单篇 1.9–3.3KB,合计约 38KB,如 worktree-workflow.md、win-tray-gdi-leak.md),全部写于 2026-11-20 13:03–13:07,此后 16 天零更新;目录 .overview.md 由 SemanticProcessor 自动生成(auto_generate_l1)。
8. 【服务端·配置】/app/.openviking/ov.conf:memory.version=v2、extraction_enabled=true;vlm provider=litellm、model=openai/glm-5.3-flash、temperature 0.0、max_retries 5、api_base=http://litellm.nursor.svc:4000/v1;embedding.dense provider=local、model=bge-small-zh-v1.5-f16、dimension 512;auto_generate_l0/l1=true;server.cors_origins=["*"];无 agent_evolution 配置节。
9. 【服务端·experience 不可产出】归档 meta(/app/.openviking/data/viking/aliang/user/1/sessions/mcp-store-3b6be40871fa/history/archive_001/.meta.json)记 "agent_evolution":{"enabled":false,"skip_reason":"agent_evolution_disabled"},queue_message.memory_policy.memory_types=["entities","events","preferences","profile"]。源码:/app/.venv/lib/python3.13/site-packages/openviking_cli/utils/config/agent_evolution_config.py 中 enabled 默认 False;openviking/session/memory/constants.py:4-10 定义 cases/trajectories/experiences 属 AGENT_EVOLUTION_MEMORY_TYPES;内置模板 viking/aliang/system/memory/memory_templates/builtin/experiences.yaml 定义「Situation/Approach/Why」三段式经验并注明直接注入 agent system prompt。全库 memory_type 实际出现:entities、events、preferences 三种。
10. 【服务端·抽取成本】13 个会话 .meta.json 的 llm_token_usage.total_tokens 合计 95,649;9 个成功提交单次 6,501–15,799(输入 300 字符级的单消息会话也在 6.5K–14K)。最近一次:prompt 10,193 + completion 5,059(reasoning 4,135)=15,252,created 2026-12-06T01:41:02Z,抽取完成 01:42:37Z(约 95 秒)。session meta 的 embedding_token_usage 恒为 0,但 usage_token_hourly 有 embedding 行(11-27、12-03×2、12-04 各 459 tokens;12-06 439+1010)。
11. 【服务端·抽取失败】4/13 在 memory_extraction 阶段失败且标 "skipped": true(.failed.json):aliang/sessions/mcp-store-1caca9b335e7 与 mcp-store-b97734ea9aad 为 litellm 403「No active subscription found for this group」(deepseek-v4.1-flash,11-17);mcp-store-913a341e942d 为「LLM Provider NOT provided … model=zhipu/glm-5.3-flash」(11-17);claude-code/sessions/mcp-store-3935a8070098 为「Invalid model name … model=glm-5.3-flash」(11-20)。11-20 之后的提交均成功。
12. 【服务端·向量】/app/.openviking/data/vectordb/context/index/default/versions/1796521360453696956(2026-12-06T01:42:40Z)/manager_meta.json:ElementCount=123、IndexType flat、Quant int8、Dimension 512、Distance ip;collection 全文索引 content 字段 Tokenizer=standard。当前不存在向量缺失(最近会话写入后 5 秒与 98 秒各有 embedding 计量)。
13. 【服务端·调用审计】/app/.openviking/data/_system/usage_audit/usage_audit.sqlite3 表 request_audit(复制到 /tmp 后只读查询并已删除):窗口 2026-12-01T11:43Z 至 12-06T03:41Z 共 1148 行。/mcp POST 114(200×66、202×25、400×21、401×1、406×1),/mcp GET 22(全 200);404 NOT_FOUND 614(53%,路由 /__unmatched__);admin POST /api/v1/admin/accounts/{account_id}/users 共 7 次(200×3、409×3、401×1)。按身份:__unknown__ 1000、aliang/1 128、default 13、aliang/dev-57ccfaa0 4、aliang/dev-7d2329d3 3。usage_retrieval_hourly 0 行,但该表按 HTTP 检索路由统计(openviking/observability/usage_audit/projection.py:252,295),不覆盖 /mcp 工具调用,不能作为读次数证据。
14. 【服务端·握手串】aliang/1 的 128 个请求里 POST 400 共 20 个(12-05 4 个、12-06 16 个),每个 400 起一组「POST 400(无 session)-POST 200(initialize)-GET /mcp 200(SSE,保持 15–30 秒)-POST 202(initialized)-POST 200(tools/list)」。容器日志两段抽样(03:19:55–03:34:25Z、03:39:02–03:53:42Z,共 4 组握手,日志工具 tail 上限 500 行且 32KB 截断,无法取更早窗口)全部是「Processing request of type … ListToolsRequest」,0 个 CallToolRequest。窗口内唯一 remember 落库为 2026-12-06T01:41:02Z(POST 200,12ms)。12-05 另有约 20 个非握手 POST 200,工具名不可见,且当天无任何数据落盘。
15. 【服务端·铸 key 足迹】request_audit 中 PhoneServer 持 ROOT key 建用户成功 3 次:2026-12-03T17:42:19Z(dev-57ccfaa0)、18:14:50Z(dev-7d2329d3)、2026-12-04T08:02:53Z(user 1);其后无新建。即全库仅 3 个平台用户走过 managed 铸 key,其中 2 个是 dev 身份、1 个是平台用户 id=1(按 slug 规则推断为站长账号)。
16. 【PhoneServer】pod nursor/aliang-phone-agent-server-6ff5b8dc6f-wfvgn(容器 phone-server)环境变量名:OPENVIKING_ACCOUNT、OPENVIKING_ADMIN_BASE、OPENVIKING_MCP_ENDPOINT、OPENVIKING_ROOT_KEY(值不录);/app/data 为空(用 Postgres),容器内无落盘日志,stdout 被 [flush] 噪声占满(500 行约 5 分钟),credential 端点命中数无法从日志统计。源码仓 /Users/mac/MyProgram/AiProgram/vibe_on_phone/AliangPhoneServer @2928e3d:server/src/modules/routes/auth.ts:190 挂 POST /api/agent/openviking/credential;server/src/modules/openviking/credentialRoutes.ts:26-46,162,187 以 ovUserSlug(identity.userId) 按平台用户铸一枚 key;server/src/db/openvikingCredentials.ts 头注释「One row per platform user; minted once … never rotated on read」。
17. 【本机·接线态】/Users/mac/.aliang/mcp.json 不存在;/Users/mac/.claude.json mcpServers 15 个、无 openviking(全文件 0 次出现);/Users/mac/.aliang/config.json 无 openviking 段,按代码默认=开/managed/https://openviking.aliang.xin/mcp(/Users/mac/MyProgram/GoProgram/nursor/alianggate/processor/config/types.go:1009,1027-1033)。仓库内无 .mcp.json。
18. 【本机·进程】PID 530 `aliang core`(2026-12-02 15:21 起,launchd one.aliang.aliang.core);PID 94066 `aliang`(agent,2026-12-03 18:40:07 起,二进制来自 alianggate-background/scripts/build-pkg/payload 的开发构建,lsof 确认写 /Users/mac/.aliang/agent/agent.log);PID 94069 `aliang agent`(写 /Users/mac/.aliang/logs/aliang_core.log)。
19. 【本机·openviking 日志】/Users/mac/.aliang/logs/aliang_core.log(2026-12-04 02:47 至 12-06 12:01)openviking 0 行;/Users/mac/.aliang/agent/agent.log{,.1,.2,.3} 分别 0/4/43/0 行,全部为「openviking: startup heal failed (不阻断 boot…): managed 铸 key 未就绪:跳过本 boot: credential endpoint status 404」;轮转的 aliang_core-2026-11-28T01-53-47.692.log.gz 16 行、aliang_core-2026-12-03T18-47-43.181.log.gz 31 行同款;aliang_core-2026-11-24T11-13-30.775.log.gz 3 行是 2026-11-20 08:39:21 agentcore 调 mcp__openviking__find 的审批放行记录。合计(本地时间):startup heal failed 47 次(2026-11-27 21:30:53 至 12-03 18:40:40)、capture committed 0、probe 0;12-03 18:40:40 之后无任何 openviking 行。
20. 【本机·heal 触发点】/Users/mac/MyProgram/GoProgram/nursor/alianggate/app/agentruntime/server.go:109(boot)与 app/http/services/agent_service.go:1036-1043(SyncNow 中 authChanged 才补跑);成功时不打日志(app/http/services/agent_openviking.go:51-55 仅失败 Warn);capture 取不到注册表条目即静默返回(app/http/services/agent_openviking_capture.go:87-90),成功才打「capture committed」(:104);拨测无条目时静默复位(:219-222)。
21. 【本机·实际在用的记忆层】/Users/mac/.aliang/memory/ 4 个 JSON,memories 合计 105 条(8+20+66+11,单条 164–617 字符),最近更新 2026-12-05 23:00。
22. 【本机·磁盘轨迹】/Users/mac/.aliang/ai-sessions/ 83 个 jsonl、37,972 行、21MB;kind 分布:approval 14804、tool 13760、turn 6629、msg 2297、end 261、subagent_turn 157、session 60、subagent 4;turn 行键含 kind/message_idx/role/seq/stop_reason/ts/turn/tools/thinking/text,tool 行键含 tool/summary/is_error/result;end 状态 success 171、error 84、stopped 6;成功收尾自 2026-11-26 起 18 次、自 12-04 起 13 次。高频工具:Bash 8890、Grep 1305、Read 1012、assist.gates 770、Edit 678。
23. 【本机·工具自助读】83 个轨迹中 mcp__openviking__* 调用共 61 次,59 次集中在 local-mwl6wqyvv5ysrg.jsonl(dogfood 文件):find 3、search 2、remember 3、write 5、edit 1、forget 6、get_acl 5、list 10、tree 4 等;其余真实会话仅 ai_7lgwZjPS1lDF.jsonl、ai_7HkSWjxn87lx.jsonl 各 1 次(11-19/11-20),11-20 之后为 0。
24. 【设计账】/Users/mac/MyProgram/GoProgram/nursor/alianggate/docs/superpowers/specs/2026-11-17-openviking-integration-phase2.md:21 将「回合前自动 recall 注入」列为非目标(Phase 2+,先验证工具自助模式价值);:152 验收线含「净 token 账为正(抽取 VLM 成本 &lt; recall/检索节省的 prompt 成本)」;:190 记「/ready 报 embedding ok 是假绿」。TODOS.md:196-210 的 OpenViking 遗留账没有数据质量、覆盖率、experience 相关条目。

**核查者对事实的更正**

- 【事实3·文件计数】「用户树共 307 个文件」有误:`find viking -path '*/user/*' -type f` = 228;307 近似于不含 viking/_system(2 文件)与 backend_meta.json 的整棵账户树。骨架 140/228 = 61%,非「近半」。另「全库自动骨架…合计 140」中 140 实为用户树口径;整棵 viking/ 的骨架是 .overview.md 86 + .abstract.md 78 + soul.md 6 = 170。
- 【事实6·手册体量】viking://resources/docs/aliang-ops/ 16 篇合计 40,458 字节(≈40.5KB),非「约 38KB」;单篇 1,899–3,296B、「1.9–3.3KB」正确;mtime 2026-11-20T13:03:35Z–13:07:39Z 正确。
- 【事实6·模板三段式】experiences.yaml 的三个段落标题是 Situation / Approach / Reflect(第 28/31/34 行),不是「Situation/Approach/Why」;「why」仅出现在第 4 行描述「what situation triggers it, what approach works, and why」。
- 【事实4·单位混用】单消息会话「79–1765 字符」混了单位:79 是 913a341e942d 的正文字符数(最小);1765 是 3eca8599cad3 的 messages.jsonl 字节数,其正文为 1,048 字符。
- 【事实15·审计窗口】「窗口 2026-12-01T11:43Z 至 12-06T03:41Z 共 1148 行」口径不一:1148 是当前全表行数(max created_at 04:14:28Z);≤03:41:59Z 为 1143 行。差的 5 行全是 __unknown__ 的 404,故 ≤W 口径下 __unknown__=995(非 1000)、404=609(非 614);全表口径下两者分别回到 1000/614,与结论一致。/mcp POST 114(66/25/21/1/1)、GET 22、admin 7 次、aliang/1 128、default 13、dev-57ccfaa0 4、dev-7d2329d3 3 全部精确一致。
- 【事实16·12-05 非握手 POST 200】12-05 aliang/1 共 9 组握手(9 个 202)、28 个 POST 200;按每组 initialize+tools/list=2 的基线,多出的 POST 200 是 10 个(非「约 20 个」),均在带 GET SSE 的组里、耗时 4–40ms、工具名不可见。把 202 之后的全部 POST 200 都算作「非握手」才得 ~19。
- 【事实5·补充观察】12-06 唯一疑似自动 capture 的会话(user/1/sessions/mcp-store-3b6be40871fa),助手正文 8263 字符写的是「分布式一致性:CAP 定理、BASE 理论与共识协议」,与用户所问「Kubernetes 的调度器、控制器模式与 Operator 原理」主题错位——要么模型答非所问、要么 capture 配错了助手输出;服务端数据无法分辨,「唯一一次自动 capture 落地」的判断仍是推测级。
- 【事实2/5·补充】13 个会话中 claude-code/sessions/__openviking_resource_reason__ 是 OpenViking 内部自动生成的「资源删除推理」会话(2026-11-17T21:19:22Z,正文 '## Resource Deletion … viking://resources/aliang-smoke/mcp-probe.md'),不是人工手记,更不是产品 capture——「0 条真实会话」的结论被加强。

#### live-data-1 · P0 · 核查确认

**服务端上线 20 天,OpenViking 里没有一条真实会话记忆**

- **论断**:实例内全部 13 个会话、14 条消息、26KB 原文都是人工冒烟、探针和运维手记;产品自动 capture 落地的真实编码会话为 0;走过 managed 铸 key 的平台用户仅 3 个(2 个 dev 身份 + 站长本人),11-21 至 12-05 整整 15 天零写入。站长「它是存放历史记忆的地方」这个前提在线上并不成立。
- **影响**:读侧再怎么优化(recall、注入、工具描述)在当前库上都是空转,因为没有可回忆的内容;「跨设备记忆面」至今没有第二个真实用户、也没有一条真实任务的数据可用来验证价值。这是「用起来差得远」的第一因,优先级高于任何检索/注入设计。
- **定性**:疏漏(无推迟记录)。核查注:两点加固(不改变结论):(1) 13 个会话里 claude-code/sessions/__openviking_resource_reason__ 是 OpenViking 内部自动生成的「资源删除推理」会话(正文为 '## Resource Deletion … viking://resources/aliang-smoke/mcp-probe.md'),连人工手记都不算;(2) 12-06 唯一疑似自动 capture 的会话,助手正文(8263 字符)写的是「分布式一致性:CAP 定理、BASE 理论与共识协议」,而非用户所问的 K8s 调度器/控制器/Operator——捕获对主题错位,要么模型答非所问、要么 capture 配错了助手输出,仅凭服务端数据无法分辨,建议后续核实设备侧。

#### live-data-2 · P1 · 核查确认

**读侧使用强度约等于零:MCP 每会话握手列工具,但从不调用**

- **论断**:线上流量几乎全是「initialize + tools/list」握手:审计窗口内 aliang/1 的 128 个请求含 20 组握手串,抽样日志 0 个 CallToolRequest;本机 83 个会话轨迹里 find/search 合计 5 次,全部发生在 11-17 至 11-20 的 dogfood 期,此后为 0。spec 押注的「工具自助模式」在线上没有发生。
- **影响**:即使把写入修好,模型也不会主动查记忆,沉淀永远换不回收益;生命周期内写:读约为 13 次写对不超过 5 次真实读。「先验证工具自助模式价值」这条验证线已由线上数据给出否定答案,但没有触发任何路线调整。
- **定性**:spec 明文推迟。核查注:事实层面一处小修正(见 fact_corrections):「12-05 另有约 20 个非握手 POST 200」按我的算法是 10 个(12-05 共 9 组握手/9 个 202,28 个 POST 200 − 9×2 基线 = 10,全部伴随 GET SSE、耗时 4–40ms,工具名不可见);把 202 之后的所有 POST 200 都算作「非握手」才得 ~19–20。不影响「读侧≈0」的结论。写:读比按生命周期:13 次 remember 写 vs 本机可证 5 次 find/search 读,服务端 CallTool 可证为 0(12-06)。

#### live-data-3 · P1 · 核查确认

**抽取物是低值噪声:一次性指令被抽成长期偏好、助手百科知识入库、同一实体跨类目重复**

- **论断**:现有 12 个记忆文件刻画下来就是「用户问 X / 助手答 Y」的情节笔记与百科条目:没有用户画像(profile 0 个),没有流程经验;并已出现会误导编码 agent 的错误偏好和相互竞争的重复实体。
- **影响**:写入修好后,按当前抽取得到的仍是不带用户特征、不可复用的条目;「写作时不要调用任何工具」这类偏好一旦被召回,会直接压制编码 agent 的工具使用。重复实体会在检索结果里自相竞争并稀释排序。数据质量没有任何评审或过滤环节,是纯粹被忽视的一层。
- **定性**:疏漏(无推迟记录)。核查注:无修正。补充:12-06 会话 .meta.json memories_extracted={total:2, memory_write:2},即那条一次性指令被抽成 1 个 preference + 1 个 kubernetes 实体,与文件数对得上。

#### live-data-4 · P1 · 核查确认

**最接近 harness 的经验记忆(experience/cases/trajectories)在本部署根本不可产出**

- **论断**:OpenViking v0.5.5 自带「从执行中蒸馏可迁移经验并注入 agent system prompt」的能力(agent_evolution 阶段的 experiences/cases/trajectories),但本部署该开关是默认关闭且未配置,会话抽取类型只有 entities/events/preferences/profile。库里唯一的流程性知识是 11-20 手工上传的 16 篇运维手册,16 天没更新。
- **影响**:站长期待的「有了它就算实现了 harness」对应的是 OpenViking 的经验蒸馏能力,这部分我们既没开启也没接入;现状等价于「带实体抽取的聊天归档 + 一份 11-20 的手工知识库快照」。同期站长本地 MEMORY.md 新增的数十条踩坑经验没有一条进入 OpenViking,手工快照只会越来越旧。
- **定性**:疏漏(无推迟记录)。核查注:细节修正(见 fact_corrections):experiences.yaml 的三段标题是 Situation / Approach / Reflect(第 28/31/34 行),不是「Why」——「why」只出现在第 4 行描述里;aliang-ops 16 篇合计 40,458B(≈40.5KB)而非 38KB。均不影响结论。另:trajectories.yaml(11,394B)、cases.yaml(4,368B)模板已随镜像落在 builtin/ 下,说明能力是现成的、只是开关未开。

#### live-data-5 · P1 · 核查确认

**成本与失败语义:每次提交固定烧 6.5K–15.8K token,31% 抽取失败只留 .failed.json,客户端「受理即成功」**

- **论断**:写入侧没有闭环:服务端抽取失败只落一个 skipped 标记,客户端只看 HTTP 200 就打「capture committed」;同时每次提交的抽取成本与内容量几乎无关,生命周期 95,649 token 只换来 26KB 原文和 12 个记忆文件,spec 自己的验收线「净 token 账为正」按线上数据差 2–3 个数量级。
- **影响**:「看起来写成功」与「记忆真被抽出来」之间没有任何可观测信号,失败率和成本都无人知晓;按写入修好后的量级(仅站长本机自默认开启以来就有 18 次成功回合)放大,token 成本随回合线性增长,而读回端收益为 0,净账为负。
- **定性**:spec 明文推迟。核查注:无修正。补充观测:服务端失败确实只落 .failed.json,而客户端那条 12-06 remember 在 request_audit 里是 200/11.9ms——「受理即成功」与「抽取是否完成」之间目前没有任何回传通道,与结论一致。31% 为历史值(4 次全是 11-17/11-20 的模型配置错误)的 caveat 也准确。

#### live-data-6 · P1 · 核查确认

**站长本机(dogfood 机)根本没接线,capture 是静默空转:18 次成功回合、21MB 轨迹、0 条 capture**

- **论断**:本机注册表文件与 claude.json 条目都不存在,capture 在取传输参数时直接静默返回;最后一次 heal 尝试停在 2026-12-03 18:40:40(404),此后进程未重启、也没有 authChanged 补跑。默认开启 10 天,本机日志里 capture committed 为 0、拨测为 0。
- **影响**:连开发者自己的机器都无法验证闭环,任何「感觉差得远」都无从定位:实际在起作用的记忆层是 /Users/mac/.aliang/memory/ 的 105 条项目事实(注入 &lt;memory>),而 6629 个回合的完整轨迹无人蒸馏。凭据端点修复后,存量已运行的 agent 没有自动恢复接线的路径。
- **定性**:疏漏(无推迟记录)。核查注:无修正。写路径代码也核过:agent_ai_agentcore.go:2017-2023 确有 openvikingCaptureAsync(run.sessionID, agentCoreLastUserText(messages), assistantOutput),而 agent_ai_run_cli.go:439 与 agent_ai_codex_proto.go:1344 收尾只有 appendAssistantHistory——与预侦查线索一致。

#### live-data-7 · P2 · 核查修正

**(推测级)检索底座与编码记忆的数据形态不匹配:中文小模型向量 + standard 英文分词 + 近半骨架文件**

- **论断**:用户树共 228 个文件(不是 307),其中 140 个是自动骨架,占比 61%(不是「近半」≈46%);307 ≈ 312 − 2(viking/_system)− 1(backend_meta.json)− …,实为不含 _system 的整棵账户树(含 system/memory 模板、账户级 resources),不是用户树。推测级结论的方向不变且被加强。
- **影响**:即使数据开始落地,find/search 对代码类查询(报错信息、函数名、配置键)的召回可能不可靠,模型试几次不命中后就不再使用,进一步压低读侧使用率。影响方向为推断,需用真实编码会话做召回对照后才能定级。
- **定性**:未定。核查注:两条加固证据:(1) 向量索引上一版本 1795791570884918342(11-27)ElementCount=77,12-06 一次仅 2 条消息的提交把索引推到 123(+46)——auto_generate_l0/l1 重生成的骨架文件在索引里占大头,真实内容文件占比比结论写的更低;(2) manager_meta.json EnableSparse:false 而 collection 定义了 sparse_vector 字段——稀疏/BM25 腿是关的,检索只剩 dense(中文小模型)+ standard 分词全文,对代码标识符/路径的召回担忧更成立。仍属未做对照实验的推测,P2 定级恰当。

**核查者补充(finder 未提出)**

- 【安全·本维度未提】/app/.openviking/ov.conf 内嵌 VLM api_key 明文(值为 sk-I… 开头,仅录前 4 字符),文件权限 -rw-r--r--(644),同目录另有 5 份备份 ov.conf.bak-20261117 / .bak-20261118-pre-secretkey / .bak-20261120 / .bak2-20261120 / .bak3-20261120 同为 644 且 mtime 显示均含该键;任何具备 pod exec/read_file 的人(包括本审计用的 aliangboard 工具面)一次 cat 即得 litellm key。证据:pod nursor/openviking-6959dd4447-chfg8 `ls -la /app/.openviking/` + ov.conf vlm 段。建议纳入 live-data 维度并独立于 OpenViking 功能审计处理。
- 【成本·本维度未提】12-06 aliang/1 的 16 组握手(01:33→03:41Z,每 6–8 分钟一组,每组先 400 再 initialize/tools/list)在 2 小时 10 分内全部是零工具调用的纯开销:每次握手都把 27 个 MCP 工具定义拉进上下文,却从未调用;且每组开头固定一个 400,说明客户端每次都在用过期 session-id 重连(每个 run/子进程都新建 MCP 客户端)。证据:request_audit aliang/1 2026-12-06 序列(本审计已逐行列出)。这既是 token 成本也是「读侧≈0」的直接量化。
- 【检索底座·加固 live-data-7】vectordb/context/index/default/versions/1796521360453696956/manager_meta.json 中 EnableSparse:false,而 collection_meta.json 定义了 sparse_vector 字段——稀疏/BM25 腿关闭,检索仅剩 dense(bge-small-zh 512 维 int8 flat)+ standard 分词全文;同文件显示 ElementCount 从上一版(11-27)77 跳到 123(+46),一次 2 条消息提交触发 46 个骨架重索引。
- 【运维·本维度未提】usage_audit.sqlite3 为 WAL 模式:主文件 802,816B 最后 checkpoint 01:54,-wal 4,231,272B 仍增长至 04:14;用 immutable=1 只读打开只能看到 1081 行(陈旧),mode=ro 才看到 1148 行。任何只读主文件的监控/取证会少算近 60 条请求。证据:pod …/data/_system/usage_audit/ `ls -la` + 两种 URI 打开方式行数对比。
- 【本机进程·旁证】ps 实证 PID 530 `aliang core` lstart 2026-12-02 15:21:41、PID 94066 lstart 2026-12-03 18:40:07、PID 94069 18:40:08(均 alianggate-background/scripts/build-pkg/payload 开发构建),与 live-data-6 所述一致;另见 7 个 `aliang mcp` 子进程(最早 12-03 19:48 起)跨多日存活,属 aliang-peer MCP 面的遗留进程,与 OpenViking 无关但值得另案。


## 8. 改造路线(顺序已确认)

| 批 | 目标 | 范围 | 依赖 |
|---|---|---|---|
| ① 接线修复 + 可见性 + 隐私开关一致性 | 让它在真机上跑起来,且看得见 | ensure 周期重试、成功打 Info、失败原因上卡;capture 解析响应体;「记忆」开关管住 capture;BYO 接管与误删两处修正;合并隐私披露 + 删除批(修 purge 基址) | 无 |
| ② 全局产品知识库 | agent 认识自己的平台 | 产品自知识文档统一管理,三内核可得(独立设计) | 无 |
| ③ 读侧 recall | 记忆回到上下文 | 宿主侧 HTTP 直调 `search(mode=context)` 注入三内核;只读 openviking 工具免审批;工具位公平;skill 引导;修剥离正则 | ① |
| ④ 写侧升档 | 轨迹级、会话化写入 | REST 会话 API、tool parts + 字段级脱敏、稳定会话 ID、commit 策略、`agent_evolution` 与 experiences | ①;动手前须验证 USER 角色 key 可调 REST 会话 API |
| ⑤ claude / codex 写覆盖 | 三内核全量 capture | 两个 CLI 内核收尾点补写 journal 轨迹(或参照上游 Log ingestion 范式) | ④ |
| ⑥ 收敛本地记忆层 | 单一记忆体系 | `<memory>` 去留;饥饿环与解析修复 | ③ |

## 9. 局限与未核实项

- `tool-surface` 维度的核查者因上游 429 未完成,该维度 7 条 findings 未经独立核查;其中审批门与 128 工具 cap 两条已另行读码确认。
- 因果为推测的项:站长 Phase 1 手工注册条目被关闭态 cleanup 删除(代码路径确定、时间线吻合、日志无痕);助手正文可能回显密钥(代码路径推理,未以真实密钥复现)。
- 只读纪律下未实测:managed USER 角色 key 能否直调 REST `/api/v1/sessions`、`/messages/batch` 与 commit;无握手裸发 `tools/call` 在 v0.5.6+ 是否仍被接受。
- 行号口径:部分行号为审计时的工作区行号(`app/agentruntime/server.go`、`agent_ai_session_flow.go` 当时有未提交改动);HEAD 对应 `server.go:105`。
- 上游迭代快:v0.5.5 → v0.5.7(新增 `session_history`)→ main;升级服务端版本时 §5 的参照需重新锚定。
- 顺带发现、建议独立于本题尽快处理的安全项:pod 内 `/app/.openviking/ov.conf` 的 VLM key 明文、权限 644,另有 5 份含 key 的备份同权限;exclude 清单漏 `privacy_resolve`(把隐私占位符换成真实 API key 的工具)。

## 10. 参照清单中尚无 finding 覆盖的项

做后续 spec 时应逐项对照,避免沿用与上游对不上的术语(上游没有名为 `session_commit` 的 MCP 工具,也没有「seek 工作流」;内建记忆类型为 profile / preferences / entities / events / cases / trajectories / experiences)。


- [A·术语对齐] 上游内建记忆类型为 profile/preferences/entities/entities/events/cases/trajectories/experiences,任务提示里的 episodic/entity/experience/procedural/resource 并非上游术语(且上游没有名为 session_commit 的 MCP 工具,v0.5.5 亦无 session_history)——无 finding 明确纠正这套术语,后续 spec/验收线若沿用会继续对不上上游 API 面
- [B-0·传输/身份/会话ID] 会话 ID 约定(前缀+宿主会话 ID:cc-/cx-,子 agent 为 cc-&lt;id>__subagent-&lt;agent_id>)与按仓库 origin 派生的 workspace peer 归档(X-OpenViking-Actor-Peer 请求头)——capture-write-4/dual-memory-6 只指出「不带 session id/项目归属」,未映射到上游这两条具体机制
- [B-1·SessionStart] profile.md/preferences/entities 列表注入、GET /api/v1/skills 技能目录、resume/compact 后的 session-history 指针块、profileHash 幂等与 token 预算(profile 10000/skill 1200)——lifecycle-hooks-6 只涉及压缩后指针,其余无 finding 覆盖
- [B-3·PreToolUse] viking:// URI 守卫(文件工具 deny+提示改用 OpenViking 工具、shell 附 notice)——upstream-reference-6 提了一句「无 viking:// 守卫」,但作为独立机制无 finding 展开
- [B-4·PostToolUse(Read) skill-experience] 读到 SKILL.md 时查 experiences 并注入相关经验(默认关)——无任何 finding 覆盖
- [B-8·SubagentStart/SubagentStop] 子 agent 独立会话 cc-&lt;id>__subagent-&lt;agent_id> 全量转录写入并 commit——upstream-reference-5 一句「子 agent 没有独立会话」,verifier missed 里的子 agent 条目讲的是 &lt;memory> 块 token 放大,子 agent 轨迹 capture 无 finding
- [B-9·会话间 auto-commit policy 与 commit 两阶段] pending_token_threshold/idle_timeout、Phase 2 后台 SessionCompressorV3→ExtractLoop→MemoryUpdater、memory_diff.json 回执——verifier missed 有一条「v0.5.5 阈值 auto-commit 的真实前提」,但作为独立能力区(客户端不在场时的提交与回执)无 finding 覆盖
- [B-10·容错与可观测] last-recall.json/last-capture.json、cc-hooks.log、ov-memory-doctor、状态栏、/openviking-memory:ov、Source cards——ux-observability-privacy-4/upstream-reference-7 讲了成功判定与队列,这套上游观测工装无 finding 映射
- [B-11·OpenClaw contextEngine 槽位对照] 宿主冻结 recall 进回合以保 prompt cache、compact 后用 archive overview 充当摘要(ownsCompaction)、pending≥50% 即 commit——lifecycle-hooks-6 涉及压缩衔接但未映射到这个最接近「进程内内核」形态的参照
- [B-12·Gateway 对照] 零客户端改造路线(&lt;openviking-context source=gateway-recall/gateway-session-start>、100k/1800s 提交、90% 窗口压缩)及其局限(看不到工作目录、绕过客户端审批、与订阅登录互斥)——upstream-reference-1 提到「评估 Gateway」,verifier missed 有一条订阅登录约束,但作为候选升级路线无系统评估
- [B-13·Claude Code 自身 harness 对照] MEMORY.md 索引会话开始确定性加载、四类记忆(user/feedback/project/reference)、「不每会话都存」、压缩后重载指令文件——dual-memory-7 只说「两套产品记忆层都读不到它」,其作为「确定性注入而非模型自愿」的范式对照无 finding
- [B-14·映射到本产品的建议路线] 官方 Go SDK(v0.5.5 的 BatchAddMessages/CommitSession/UpdateSessionConfig/GetSessionContext/SearchContext)与「适配器超时不得截断整体 deadline」「关停时 commit 或配 auto-commit policy」两条硬规则——upstream-reference-3 建议走 REST,SDK 路线与硬规则无 finding
- [C·服务端工具分组] exclude 清单应裁掉的破坏性/凭据揭示工具(remember/write/edit 标 destructiveHint、invoke_mcp_tool 为 open-world destructive、privacy_resolve 凭据揭示)——verifier missed 有一条 privacy_resolve 漏网,但「21 个数据面工具里含 5 个写/破坏性工具+2 个外部 MCP 工具」整体无 finding 评估
- [D·L0/L1/L2 分层读取范式] .abstract.md 粗筛→.overview.md rerank→read L2 原文,及「自动 recall 给摘要与 URI、模型按需 read」的分工——live-data-7 触及检索底座,但分层读取范式作为 recall 设计前提无 finding
- 19-recall-tuning.md(recall 阈值/预算调参专文)——本次未读内容,无 finding
- Log ingestion 离线导入路径(openviking-server ingest 读 ~/.claude/projects 与 ~/.codex/sessions,import__{harness}__ 前缀,游标 state.db)——verifier missed 列了,但作为「不依赖插件即可覆盖 claude CLI/codex 零写入」的候选方案无 finding 归入 capture-write-2/lifecycle-hooks-3 的修法
