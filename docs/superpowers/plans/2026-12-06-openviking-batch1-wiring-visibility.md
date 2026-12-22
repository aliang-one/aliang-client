# OpenViking 批次 1:接线修复 + 可见性 + 开关一致性 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 OpenViking 的「默认开启」等于「在工作」——接线失败自动补齐、卡片如实可见、开关保存即生效、沉淀只在服务端真正受理时计数、用户自带配置不被静默接管或删除,并把隐私披露与「删除云端记忆」一并带上线。

**Architecture:** 接线改为「准备(不持锁)→ 落盘(持注册表进程内锁)」两段式,由一个 ctx 驱动、依赖全部可注入的自愈循环驱动(退避 30s→10m;外部唤醒归零退避,周期 ticker 的唤醒只在等待态生效);接线状态由「注册表现状(每次实时读)+ 最近一次尝试记录」经纯函数推导,经 status 的只增字段透出;apply 请求体携带刚保存的配置段并同步进 runtime 内存(载荷即真相);capture 只走本平台接线的注册表条目,并按响应判定表分类计数。所有权判定的依据是注册表条目上新增的归属标记 `managed_by` 与指纹 `claude_key_sha256`。

**Tech Stack:** Go(services / handlers / agentruntime,`go test`,同包单测直接调未导出函数);Vue 3 选项式 SFC + Vitest(`createApp` + jsdom,仓内无 @vue/test-utils);i18n(zh / en 键集相等测试)。

---

## 执行记录与勘误(2026-12-13 至 12-15)

**执行结果**:分支 `feat/openviking-batch1-wiring`,基线 `origin/master` `d5513e3c`,终态 `82ca1c0f`,共 22 个提交:`02219ae3`(并入 `feat/data-privacy-disclosure`)→ Task 0–9 的检查点与评审修订 → `abc18e55`、`fb24f08b` 两笔评审收口 → `82ca1c0f`(peer MCP 同步纳入互斥)。每个任务过了规格符合性评审与代码质量评审;Task 10 全量回归本批范围全绿;整体终审通过。与 `origin/master` 合并预检零冲突。**2026-12-22 经站长明示(「先提交+本地合并」)已合入本地 `master`**:合并提交 `280fb0f3`(`--no-ff`);**未 push**。

**本地 `master` 的现状(推送前须知)**:合并发生在主工作树里当时检出的 `master` 上——它停在 `4a5b1c25`(2026-12-05),带着 2 个从未推送的旧本地提交(`9090daa2`、`4a5b1c25`),且落后 `origin/master` 几十个提交;主工作树里另有别的会话未提交的改动(`app/website/src/stores/auth.js`、`auth.test.js`,未触碰)。推送前需要先把 `origin/master` 合进本地 `master`,并先处理掉那处未提交改动与 2 个旧本地提交。

**执行方式与下文不同之处**:Task 0–4 的检查点由子代理按授权提交(并产生了三笔评审修订提交);Task 5 起子代理不再做 git 提交,评审对着未提交 diff 做,评审通过后由主会话提交。

**评审抓到并已修的问题**:Task 3 所有权判定的 ① 路(`bearer(claude) == bearer(reg)`)未校验 `regOurs`,在「接管」与自带模式下会把用户自有条目误判成本平台写的(Critical);Task 4 一条用例实际空过、准备失败未持锁复核配置快照、损坏注册表会触发 codex 同步;收口提交里的几处 Minor(两条写时复制同步互斥、自愈循环被取代后重武装、capture 计数 nil 守与 defer 解锁、BYO 日志只记 host)。

**执行中确认的预存问题(不是本批引入,未动)**:

1. `/api/agent/capabilities` 只注册在 core 侧(`routes.go:433`,RUN-08 的提交),`TestAgentRouteParityBetweenCoreAndUserAgent` 在基线上就红。
2. `TestReapOrphanedHostedTrees` 在 macOS 26.2 上确定性失败:`ps -axwwE` 读不到 `/bin/bash`、`/bin/sleep` 等平台二进制的环境变量,RUN-03 的清理器在 Mac 上因此扫不到托管树。
3. `TestZombieStoppedRunRevokesResumePoint` 约 50% 偶发(RUN 批)。

**评审留下、未处理的边界**:关闭态清理时 `~/.claude.json` 瞬时读失败仍会删注册表条目→指纹丢失→本平台写的 claude 条目永久保留(按 spec 字面;建议那种情况下本轮先不删注册表);脱敏规则 6 不认单引号赋值、规则 4 误伤「Bearer 下划线词」;把 peer MCP 的同步也纳入 `runtimeConfigSwapMu`(要改本计划清单之外的 `agent_peer_mcp.go`)——2026-12-22 经站长同意后已提交 `82ca1c0f`,压测用例相应从两条同步扩到三条。

**合并后在本地 `master` 上复跑 services 整包时多出的失败(均非本批引入)**:`TestSSHIngressReconcileStartsAndStops`、`TestSSHIngressReconcileStartFailureDoesNotBlockCommit`、`TestReconcileSSHIngressFromConfigBootRestore` 三条绑死默认专用口 `127.0.0.1:56442`,而本机安装的 aliang agent 现在占着这个口(`bind: address already in use`;`lsof` 无权限看不到该进程,`netstat` 可见属主 `aliang`)——在批次 2 的工作树里同样失败,属环境问题,这三个用例应该改用空闲端口。

**装机验收(文末)未执行**;执行前须 PhoneServer 的 purge 修复先部署。

## 执行前置

- **在独立 git worktree 中执行**,基于 `origin/master`(`9aea333b`;本地 `master` 仍停在 `4a5b1c25`,**不要**从本地 `master` 开分支)。主工作树有并行会话的未提交改动,**不要**在主工作树上做本批的任何修改。
- **产生提交的 git 操作一律需要站长明示**(本仓铁律:未经站长明示绝不执行 `git commit`;merge 同理)。计划中这类步骤单独标「需站长确认」,并以「提交检查点」收尾,不直接提交。全计划里需要站长确认的 git 操作共三类:① Task 0.3 并入隐私分支的合并提交(未获明示则整个计划停在这一步,后续任务都依赖并入后的文件);② Task 0–9 每个任务末尾的提交检查点(可逐个提交,也可按站长指示合并成更少的提交);③ 全部验证通过后把分支 `feat/openviking-batch1-wiring` 合入 master(不在本计划内自动执行)。只建分支的 `git worktree add`(Task 0.1)不产生提交,不需要确认。
- **行号约定**:本计划的行号原为 master HEAD(`4a5b1c25`)的行号;下列跨文件导航已按 `origin/master`(`9aea333b`)校正,其余行号一律以函数名定位。Task 0 并入隐私分支后,同文件的行号会偏移:`app/http/services/agent_openviking.go` 文件头多一行 import、文件末尾多 85 行(`OpenVikingStatus` 一段 330–358 → 331–359,`openvikingPurgeRemote` 在并入后第 400–418 行);`app/http/handlers/agent_handler.go` 文件头多一行 import(`HandleOpenVikingApply` 在 origin/master 1084–1099 → 并入后 1085–1100);`app/http/routes/routes.go` 第 338 行后多 4 行(`GET /api/agent/memory/projects` 446 → 450);`app/agentruntime/server.go` boot 挂点 `StartLocalServer` 115–119(不随隐私分支变化),OpenViking 路由注释 296–300 → 296–302 并多一行路由(`GET /api/agent/memory/projects` 332 → 335;`RunForeground` 里 RUN-03 / RUN-01 的改动保持不动);`app/http/services/agent_service.go` 的 `SyncNowWithUserContext` 里 `authChanged` 分支 1064–1072(不随隐私分支变化)。**执行时一律以函数名 / 注释锚点定位,行号只用于导航。**
- **代码来源与验证记录**:计划内的全部代码取自一份验证副本(master HEAD 与 `feat/data-privacy-disclosure` 的合并树 `15c073df`;同一合并在 `origin/master` 上实测为 `68762e8b`、零冲突,不含并行会话的未提交改动),并按本计划的任务顺序逐任务验证过「`go build ./...` + `go vet` + 该任务的测试通过」,且每个任务的测试都先在未实现时跑出失败、实现后转绿。最终态额外跑过:`go vet ./...` 0 报错;`app/http/services` 全量测试通过(约 247 秒);`app/http/handlers`、`app/agentruntime`、`app/http/routes`、`processor/config` 测试通过;前端全量 vitest 通过(origin/master 基线约 145 文件 / 1724 用例,叠加本批后约 148 文件 / 1780 用例)、`vite build` 通过;自愈循环与尝试相关用例在 `-race -count=15` 下无竞态、无偶发。若执行时基线已不同(并行会话的改动已合入),以函数名定位,不要机械按行号。
- **环境**:Go ≥ 1.26.11(`go.mod` 锁工具链);Node 22 与 `app/website/node_modules`。`go test ./app/http/services/` 依赖 `app/website/dist` 存在(`app/embed.go` 的 `//go:embed all:website/dist`),而 `dist` 与 `node_modules` 都在 `.gitignore` 里——新 worktree 里必须先 `npm ci && npm run build` 一次,否则编译直接报 `pattern all:website/dist: no matching files found`。
- **测试纪律**:`services` 包的测试与被测代码同包(`package services`),可直接调未导出函数;包内测试禁 `t.Parallel`(大量 swap 全局态:配置、家目录注入点、唤醒落点)。
- **Go 测试命令**:`go test ./app/http/services/ -run <正则> -count=1`(services 包全量约 4 分钟,只在 Task 10 跑)。每条用例数断言用 `-v 2>&1 | grep -c '^--- PASS'`(只数顶层用例,不含子用例)。
- **gofmt 范围**:仓内 `app/http/services` 在 origin/master 上本就有 11 个预存的格式漂移文件(与本批无关),所以 gofmt 检查**限定在本批触碰的文件**上,命令见各任务与 Task 10;不要对 `app/http/services/agent_integrations.go` 整文件执行 `gofmt -w`(它是预存漂移文件之一,整文件格式化会混入大量无关 diff)。例外:本批会修改的 `app/http/services/agent_service.go` 在 origin/master 第 559–563 行有 4 行预存的字段对齐漂移——Task 5 改完它之后对该文件执行一次 `gofmt -w app/http/services/agent_service.go`(只有 4 行对齐,无语义变化),这样 Task 10 的 gofmt 门禁对它才是干净的。
- **origin/master 的预存红(不是本批引入,不要在本批分支里修)**:`/api/agent/capabilities` 只注册在 core 侧(`app/http/routes/routes.go:433`,并行会话 RUN-08 的提交 34941abc),既没注册到 `app/agentruntime/server.go`,也没登记进 `app/agentruntime/route_parity_test.go` 的 `routeParityExceptions`——所以 `go test ./app/agentruntime/` 在 origin/master 基线上就会因 `TestAgentRouteParityBetweenCoreAndUserAgent` 失败。Task 5、Task 6 与 Task 10 跑到这个包时:确认红的**只有**这一条、且失败信息指向 `/api/agent/capabilities`,就视为预存红,如实汇报并继续;其余任何失败都是本批的问题。
- **注释风格**:仓内注释是中文、解释「为什么」而不是「做什么」,新代码照此。
- **spec**:`docs/superpowers/specs/2026-12-06-openviking-batch1-wiring-visibility-design.md`(未跟踪文件,在主工作树里;worktree 里没有,需要时回主工作树路径读)。本计划覆盖其 alianggate 部分(§5.1–§5.7、§5.9、§5.10、§8 的 Go / vitest 两节);PhoneServer 部分由另一份计划负责。

## 文件结构清单

| 文件(相对仓根) | 动作 | 职责 | 任务 |
|---|---|---|---|
| `app/http/services/agent_mcp_registry.go` | Modify | 条目结构体与 PUT 请求 DTO 增 `managed_by`、`claude_key_sha256`;`aliangMCPEntryToMap` 同增输出;PUT 入口清零标记、保留指纹现值;注册表 IO 增「路径直取」形态;新增原始条目读 `aliangMCPRawEntryAt` | 1 |
| `app/http/services/agent_ai_claude_policy.go` | Modify | claude 档 MCP 载荷剥离上述两个字段 | 1 |
| `app/http/services/agent_openviking_registry_schema_test.go` | Create | schema 往返、PUT 两条路径、claude 载荷与 codex 块不含归属字段 | 1 |
| `app/http/services/agent_openviking_wiring_state.go` | Create | 尝试结果记录与全局序号、`oursReg` 判定、`wiring_state` 纯函数推导、capture 计数、`OpenVikingStatus` 契约与组装 | 2 |
| `app/http/services/agent_openviking_wiring_state_test.go` | Create | 判定表逐行、快照实时读注册表、status 契约、复位助手 | 2 |
| `app/http/services/agent_openviking_ownership.go` | Create | 所有权判定纯函数:`bearer()`、`oursClaude` ①②、清理归属、写计划 `openVikingDecide` | 3 |
| `app/http/services/agent_openviking_ownership_test.go` | Create | 上述纯函数的表驱动用例 | 3 |
| `app/http/services/agent_openviking.go` | Modify(Task 4 整体重写;Task 0/2/5/6 小改) | 两段式接线尝试、清理、指纹对齐与推进、接管、留痕日志、managed 凭据、purge、apply 载荷 | 0,2,4,5,6 |
| `app/http/services/agent_openviking_test.go` | Modify(Task 4 整体重写) | 既有用例改指两段式新入口并显式注入哑凭据 | 4 |
| `app/http/services/agent_openviking_attempt_test.go` | Create | 两段式 / 所有权 / 指纹 / 清理的文件级用例与测试夹具 | 4 |
| `app/http/services/agent_openviking_purge_test.go` | Modify(隐私分支带入) | 追加基址回归钉;一处夹具改用尝试记录 | 0,4 |
| `app/http/services/agent_openviking_heal.go` | Create | 自愈循环、带类别的唤醒槽、日志判定纯函数、周期 ticker 唤醒条件、`StartOpenVikingHeal` | 5 |
| `app/http/services/agent_openviking_heal_test.go` | Create | 假时钟驱动的循环用例(含真实拨测函数的防自激回归) | 5 |
| `app/http/services/agent_openviking_capture.go` | Modify(Task 5 两处小改;Task 7 整体重写) | 只认本平台条目、响应判定表、计数、记忆总闸、401/403 唤醒、周期拨测入口 | 5,7 |
| `app/http/services/agent_openviking_capture_test.go` | Modify(Task 7 整体重写) | 传输条件、判定表逐行、总闸、拨测 | 7 |
| `app/http/services/agent_openviking_redact.go` | Create | 上云前脱敏规则表(六条,表驱动) | 7 |
| `app/http/services/agent_openviking_redact_test.go` | Create | 剥离三项与脱敏表每条规则的应命中 / 不应命中 | 7 |
| `app/http/services/agent_memory_apply.go` | Create | 记忆总开关 apply 的 runtime 内存同步 | 6 |
| `app/http/services/agent_openviking_apply_test.go` | Create | 请求体分类、指针交换、take_over、结果映射、唤醒与异步拨测 | 6 |
| `app/http/services/agent_memory_apply_test.go` | Create | 三态与空指针安全 | 6 |
| `app/http/handlers/agent_openviking_apply_handler_test.go` | Create | handler 层 405 / 400 与 core 侧代理 | 6 |
| `app/http/handlers/agent_handler.go` | Modify | `HandleOpenVikingApply` 解码载荷;新增 `HandleAgentMemoryApply` | 6 |
| `app/http/routes/routes.go` | Modify | 注册 `POST /api/agent/memory/apply` | 6 |
| `app/agentruntime/server.go` | Modify | boot 挂点换成 `StartOpenVikingHeal`;注册记忆开关 apply | 5,6 |
| `app/http/services/agent_service.go` | Modify | 登录后的补跑改为唤醒 | 5 |
| `app/http/services/agent_integrations.go` | Modify | BYO 读点改记录;追加三条 Note | 4,9 |
| `app/http/services/agent_integrations_test.go` | Modify | 追加三条 Note 与 exclude 的用例 | 9 |
| `app/website/src/services/agentApi.js` | Modify | `applyOpenVikingNow(payload)`;新增 `applyAgentMemorySettings` | 8 |
| `app/website/src/services/agentApi.openviking.test.js` | Create | 请求体成形 | 8 |
| `app/website/src/components/settings/agent/OpenVikingSettings.vue` | Modify(整体重写) | 状态表、已暂停徽标、托管徽标、删除按钮成对提示、保存带载荷、重试、接管、延迟刷新 | 8 |
| `app/website/src/components/settings/agent/OpenVikingSettings.test.js` | Modify(整体重写) | 上述渲染与交互的挂载用例 | 8 |
| `app/website/src/components/settings/AgentMemorySettings.vue` | Modify | 开关 apply 与 `applied` 事件 | 8 |
| `app/website/src/components/settings/AgentMemorySettings.test.js` | Modify | mock agentApi;apply 三态与失败用例 | 8 |
| `app/website/src/components/settings/agent/AgentPage.vue` | Modify | 模板 ref 与跨卡刷新 | 8 |
| `app/website/src/components/settings/agent/AgentPage.test.js` | Create | 跨卡刷新 | 8 |
| `app/website/src/i18n/zh.js`、`app/website/src/i18n/en.js` | Modify | 新增 25 键、退役 6 键、修订 4 条文案 | 8 |
| 隐私分支带入(不改动) | Merge | `DataPrivacyDialog.vue` 及其测试、`SettingsPage.vue`、purge 的 handler / 路由 / service | 0 |

## 任务总览

| Task | 名称 | 独立验证点(spec §8) | spec |
|---|---|---|---|
| 0 | 工作区准备与隐私批并入 | purge 基址回归钉先红后绿;分支 8 个 purge 用例保持通过 | §5.7 |
| 1 | 注册表 schema:`managed_by` 与 `claude_key_sha256` | 往返保留;PUT 两条路径清零标记保留指纹;claude 载荷与 codex 块不含 | §5.5 |
| 2 | 接线状态:记录、推导与 status 新字段 | 判定表逐行;注册表实时读;status 字段语义 | §5.2 |
| 3 | 所有权判定纯函数 | `bearer()`、`oursClaude` ①②、清理归属、写计划矩阵 | §5.5 |
| 4 | 两段式接线尝试、清理与接管 | 锁外取凭据、被取代、快速失败、读不到 claude 的矩阵、指纹维护、清理、接管 | §5.1、§5.5 |
| 5 | 自愈循环与唤醒 | 退避阶梯、两类唤醒、去重、合并、日志判定、panic 兜底、真实拨测防自激 | §5.1 |
| 6 | apply 载荷与记忆开关 apply | 请求体分类表、指针交换、take_over、结果映射、core 侧代理 | §5.3 |
| 7 | capture:条目归属、响应判定、总闸、上云前处理 | 不发请求的条件、判定表逐行、总闸、脱敏表 | §5.4 |
| 8 | 前端 | 状态表每行、徽标、删除按钮成对提示、保存 / 重试 / 接管、跨卡刷新、i18n | §5.6 |
| 9 | exclude 清单与 integrations 三条 Note | `privacy_resolve` 在清单内;三条 Note 的出现与不出现 | §5.9、§5.10 |
| 10 | 全量回归 | Go 全量、vet、gofmt;前端全量与构建 | §8 |

## 目标与测试要求的追溯

| spec 目标 | 落在哪些任务 |
|---|---|
| G1 开启后未接线自动补齐(最长退避 10 分钟);卡片能看到失败原因并可手动重试;状态反映接线真实情况 | Task 2(状态推导与 status 字段)、Task 4(两段式尝试与结果记录)、Task 5(自愈循环与唤醒)、Task 6(apply 供重试)、Task 8(状态表、重试按钮)、Task 9(integrations Note) |
| G2 OpenViking 卡与「记忆」卡保存后立即在 runtime 生效 | Task 6(apply 载荷同步、记忆开关 apply、双注册路由)、Task 8(保存带载荷、开关 apply 与跨卡刷新) |
| G3 `capture committed` 只在服务端真正受理时出现;失败与「未产出」可见、可计数 | Task 2(capture_* 计数与 status 字段)、Task 7(响应判定表、总闸、401/403 唤醒)、Task 8(沉淀统计与未产出提示) |
| G4 「记忆」总开关显式关闭 = 不向 OpenViking 上传;接线保留 | Task 6(总闸值同步到 runtime)、Task 7(`openvikingCaptureAsync` 在起 goroutine 前读 seam,为 false 时直接返回;接线不受总闸影响) |
| G5 用户自有条目不被静默接管 / 删除 / 用于沉淀;本平台条目随 key 轮换或删除身份后自愈;任何「未接管」状态有显式接管出口 | Task 1(归属标记与指纹)、Task 3(所有权纯函数)、Task 4(BYO 按模式区分、指纹对齐与推进、清理只删本平台条目、接管)、Task 7(capture 只走本平台条目)、Task 8(接管按钮) |
| G6 隐私披露文案、「数据与隐私」弹层、「删除云端记忆」上线;删除后账号自动重新接线 | Task 0(并入隐私分支、purge 基址修复)、Task 5(purge 成功后唤醒)、Task 8(披露文案写明四件事、删除按钮显隐与成对提示) |

| spec §8 测试组 | 对应任务(各任务末尾有逐条的用例对照表) |
|---|---|
| 自愈循环 | Task 5 |
| 两段式尝试 | Task 4 |
| 状态推导、status | Task 2 |
| apply、记忆开关 apply | Task 6 |
| capture 条件、capture 判定、上云前处理 | Task 7 |
| 所有权(托管态 / 卡片自带态)、指纹与轮换、清理、归属标记与指纹 | Task 1、Task 3、Task 4 |
| 既有用例改写 | Task 4(`agent_openviking_test.go`) |
| exclude、integrations | Task 9 |
| purge(基址回归钉、成功后唤醒) | Task 0、Task 5 |
| vitest(alianggate) | Task 8 |

### Task 0: 工作区准备与隐私批并入

把 `feat/data-privacy-disclosure`(6 提交、13 文件,对 master 零文本冲突)并入工作分支,并修掉分支里的必修项:purge 的基址拨错了面。隐私分支带入了卡片「删除云端记忆」按钮、`DataPrivacyDialog.vue`、页脚「隐私」链接激活、`agentApi.js` 的 purge 调用,以及 `agent_openviking.go` 末尾的 purge 段——后续任务的 `agent_openviking.go` 整体重写以「并入之后」的文件为底。

**Files:**
- Create:git worktree `<仓根>/../alianggate-ovb1`,分支 `feat/openviking-batch1-wiring`
- Modify:`app/http/services/agent_openviking.go` —— 函数 `openvikingPurgeRemote`(HEAD 上不存在;并入分支后位于文件末尾 purge 段,合并树第 400–418 行)
- Modify:`app/http/services/agent_openviking_purge_test.go`(并入分支带入;文件末尾追加一个用例,import 块加一行)
- Merge 带入、不改动:`app/website/src/components/settings/agent/DataPrivacyDialog.vue`、`DataPrivacyDialog.test.js`、`app/website/src/components/SettingsPage.vue`、`app/website/src/services/agentApi.js`(`purgeOpenViking`)、`app/website/src/components/settings/agent/OpenVikingSettings.vue`、`OpenVikingSettings.test.js`、`app/website/src/i18n/{zh,en}.js`、`app/http/handlers/agent_handler.go`(`HandleOpenVikingPurge`)、`app/http/routes/routes.go`、`app/agentruntime/server.go`

**步骤:**

- [ ] 0.1 建独立 worktree(只建分支,不产生提交):

```bash
cd /Users/mac/MyProgram/GoProgram/nursor/alianggate
git status --short            # 确认主工作树现状;本批不在主工作树上做
git worktree add -b feat/openviking-batch1-wiring ../alianggate-ovb1 origin/master
cd ../alianggate-ovb1
git log --oneline -1
```

预期最后一行:`9aea333b 文档:§9.56 DEBT-11——能力矩阵诚实声明 OpenCode/Gemini/Pi「仅检测上报、不能发起对话」(真机 v1.1.252)`(若 origin/master 又已前进,以当时 HEAD 为基线,后面一律按函数名定位)。

- [ ] 0.2 只读预检合并无冲突:

```bash
git merge-tree --write-tree origin/master feat/data-privacy-disclosure
```

预期:只输出一个树哈希(在 origin/master 上实测为 `68762e8b81b1137c5986ff166f7aa14ef7570092`),其后没有任何 `CONFLICT` 行。

- [ ] 0.3 **需站长确认**——并入隐私分支(产生一个合并提交)。向站长出示拟用的合并信息,获明示后执行:

```bash
git merge --no-ff feat/data-privacy-disclosure -m "$(cat <<'EOF'
合并:feat/data-privacy-disclosure——隐私披露文案、数据与隐私弹层与删除云端记忆入口

OpenViking 批次 1 的前置(spec §5.7):披露文案、「数据与隐私」弹层、页脚
「隐私」链接激活、OpenViking 卡「删除云端记忆」(两击确认)与 agent 端 purge
端点随本批上线。对 master 零文本冲突(git merge-tree 已验证)。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
git log --oneline -3
test -f app/http/services/agent_openviking_purge_test.go && echo merged
```

预期:`git log` 首行是合并提交,其下可见 `b6c272d4 打磨:purge 按钮确认态…`;最后一行输出 `merged`。未获明示则停在此处并汇报,不要继续(后续任务都依赖并入后的文件)。

- [ ] 0.4 前端依赖与 embed 目录(`go test` 编译 services 包需要 `app/website/dist` 存在):

```bash
cd app/website && npm ci && npm run build
ls dist/index.html
cd ../..
```

预期:`npm run build` 末尾 `✓ built in …`;`ls` 输出 `dist/index.html`。

- [ ] 0.5 基线自检(并入后的树应当是绿的):

```bash
go build ./...
go test ./app/http/services/ -run 'TestOpenVikingPurge' -count=1
```

预期:`go build` 无输出(链接器的 `ld: warning: ignoring duplicate libraries` 可忽略);测试输出 `ok  	aliang.one/nursorgate/app/http/services	<耗时>`,顶层用例 8 个(`-v 2>&1 | grep -c '^--- PASS'` 为 8)。

- [ ] 0.6 **先写失败测试**。打开 `app/http/services/agent_openviking_purge_test.go`,把 import 块改为:

````go
import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aliang.one/nursorgate/processor/config"
)
````

然后在文件末尾追加:

````go
// 2026-12-06 基址回归钉(批次 1 spec §5.7 必修):purge 与 credential 同在
// PhoneServer 的 agent 面,原样合并隐私分支时拨的是 APIBaseURL(官网 Go 后端没有
// 该路由),删除按钮必 404。错误信息须指向 agent_server。
func TestOpenVikingPurgeDialsAgentServerNotAPIServer(t *testing.T) {
	old := config.GetGlobalConfig()
	config.SetGlobalConfig(&config.Config{
		Core: &config.CoreConfig{
			APIServer:   "https://backend.example.invalid",     // 被打到这里=回归
			AgentServer: "https://agentserver.example.invalid", // 拨不出去=真值在错误信息里
		},
	})
	t.Cleanup(func() { config.SetGlobalConfig(old) })

	err := openvikingPurgeRemote()
	if err == nil {
		t.Fatal("不可达端点必须返回错误")
	}
	if strings.Contains(err.Error(), "backend.example.invalid") {
		t.Fatalf("purge 调用不得拨 api_server(官网后端无此路由): %v", err)
	}
	if !strings.Contains(err.Error(), "agentserver.example.invalid") {
		t.Fatalf("purge 调用应拨 agent_server: %v", err)
	}
}

````

- [ ] 0.7 跑一遍确认失败:

```bash
go test ./app/http/services/ -run 'TestOpenVikingPurgeDialsAgentServerNotAPIServer' -count=1
```

预期:

```text
--- FAIL: TestOpenVikingPurgeDialsAgentServerNotAPIServer (0.01s)
    agent_openviking_purge_test.go:162: purge 调用不得拨 api_server(官网后端无此路由): 云端 purge 不可达: Post "https://backend.example.invalid/api/agent/openviking/purge": dial tcp: lookup backend.example.invalid: no such host
FAIL
```

(行号以实际为准;关键证据是错误信息里出现的是 `backend.example.invalid`,即被拨的是 api_server。)

- [ ] 0.8 **最小实现**。在 `app/http/services/agent_openviking.go` 里,把函数 `openvikingPurgeRemote` 连同它的注释整体替换为:

````go
// openvikingPurgeRemote 云端调用,契约逐字段照 fetchOpenVikingCredential
// (同文件):URL=<AgentBaseURL>/api/agent/openviking/purge;凭据两级回落
// (转发槽 UserAccessToken → effectiveAgentRegisterAuthHeader);必带
// X-Aliang-Device-ID。云端非 200 原样透传状态码与原因;调用超时(无远端
// 状态码)本地合成 504。基址=AgentBaseURL(批次 1 spec §5.7 必修):purge 与
// credential 同在 PhoneServer 的 agent 面,APIBaseURL 是官网 Go 后端、没有这族
// 路由,拨错基址恒 404。
func openvikingPurgeRemote() error {
	base := strings.TrimRight(strings.TrimSpace(config.GetGlobalConfig().AgentBaseURL()), "/")
	if base == "" {
		return fmt.Errorf("api_server 未配置")
	}
	authHeader := ""
	if tok := strings.TrimSpace(GetSharedAgentService().UserAccessToken()); tok != "" {
		authHeader = "Bearer " + tok
	} else if h := effectiveAgentRegisterAuthHeader(""); h != "" {
		authHeader = h
	}
	deviceID := strings.TrimSpace(GetSharedAgentService().currentDeviceID())
	return openvikingPurgeCall(base, authHeader, deviceID)
}

````

改动只有两处实质内容:注释里的基址说明,以及 `config.GetGlobalConfig().APIBaseURL()` → `config.GetGlobalConfig().AgentBaseURL()`。purge 与 credential 同在 PhoneServer 的 agent 面,`APIBaseURL()` 是官网 Go 后端,没有这族路由。

- [ ] 0.9 跑测试确认通过:

```bash
gofmt -l app/http/services/agent_openviking.go app/http/services/agent_openviking_purge_test.go
go test ./app/http/services/ -run 'TestOpenVikingPurge' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'TestOpenVikingPurge' -count=1
```

预期:gofmt 无输出;计数 `9`;最后一行 `ok  	aliang.one/nursorgate/app/http/services	<耗时>`。(追加到文件末尾的用例块与原文件最后一个 `}` 之间要留一个空行;若 `gofmt -l` 列出了 `agent_openviking_purge_test.go`,先补这个空行再重跑。)

- [ ] 0.10 提交检查点(**不是** `git commit`)。本任务涉及文件:`app/http/services/agent_openviking.go`、`app/http/services/agent_openviking_purge_test.go`(合并提交本身已在 0.3 经确认落下)。拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add app/http/services/agent_openviking.go app/http/services/agent_openviking_purge_test.go
git commit -m "$(cat <<'EOF'
修复:OpenViking purge 基址改拨 AgentBaseURL——与 credential 同在 PhoneServer agent 面

隐私分支的 openvikingPurgeRemote 拨的是 APIBaseURL(官网 Go 后端),purge 端点
在 PhoneServer 的 agent 面,原样合并后「删除云端记忆」必 404(OpenViking 批次 1
spec §5.7 必修)。补基址回归钉,断言错误信息指向 agent_server。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**(上面两条命令在获明示前不要执行。)

### Task 1: 注册表 schema——`managed_by` 与 `claude_key_sha256`

注册表条目加两个可选字段,作为后续所有权判定的依据:`managed_by` 是归属标记(OpenViking 接线写入的条目带 `"openviking"`),`claude_key_sha256` 是「本平台写进 `~/.claude.json` 条目的 Authorization 头值」的 SHA-256。HTTP PUT 是用户入口,对这两个字段都不信任客户端:标记一律清零(用户经注册表页编辑即视为接管了该条目;注册表页的编辑与启停都会把原始条目回传,不能靠表单丢字段),指纹保留既有条目上的现值。同时把注册表文件的读写拆出「路径直取」形态,供 Task 4 的接线经注入的路径读写。

**Files:**
- Modify:`app/http/services/agent_mcp_registry.go` —— `aliangMCPServerEntry`(HEAD 第 50–62 行)、`loadAliangMCPRegistryRoot`(第 71–88 行)、`aliangMCPEntryToMap` 与 `saveAliangMCPRegistryRoot`(第 219–272 行)、`upsertAliangMCPServerForTest` 与 `deleteAliangMCPServerForTest`(第 274–321 行)、`AliangMCPServerRequest`(第 584–604 行)、`UpsertAliangMCPServer`(第 637–657 行)
- Modify:`app/http/services/agent_ai_claude_policy.go` —— 函数 `claudeTierMCPArgs` 里的剥离循环(HEAD 第 224–235 行)
- Test:`app/http/services/agent_openviking_registry_schema_test.go`(新建)

**步骤:**

- [ ] 1.1 **先写失败测试**。新建 `app/http/services/agent_openviking_registry_schema_test.go`,内容如下:

````go
package services

// 归属标记(managed_by)与指纹(claude_key_sha256)的注册表 schema 单测
// (OpenViking 批次 1 spec §5.5「注册表 schema 增量」、§8「归属标记与指纹」)。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readRegistryServerRaw 读注册表里某条目的原始 map(未经任何归一)。
func readRegistryServerRaw(t *testing.T, home, name string) map[string]interface{} {
	t.Helper()
	root, existed, err := loadAliangMCPRegistryRoot(home)
	if err != nil || !existed {
		t.Fatalf("load registry: existed=%v err=%v", existed, err)
	}
	servers, _ := root["servers"].(map[string]interface{})
	raw, ok := servers[name].(map[string]interface{})
	if !ok {
		t.Fatalf("条目 %s 不存在或非对象: %#v", name, servers[name])
	}
	return raw
}

// 写入口带上两个字段 → 落盘往返保留,强类型读通道与原始条目读都能取回。
func TestAliangMCPServerEntryRoundTripKeepsOwnershipFields(t *testing.T) {
	home := t.TempDir()
	if err := upsertAliangMCPServerForTest(home, "openviking", aliangMCPServerEntry{
		Type: "http", URL: "https://ov.example/mcp", ManagedBy: "openviking", ClaudeKeySha256: "fp-123",
	}); err != nil {
		t.Fatal(err)
	}
	raw := readRegistryServerRaw(t, home, "openviking")
	if raw["managed_by"] != "openviking" || raw["claude_key_sha256"] != "fp-123" {
		t.Fatalf("归属字段必须随条目落盘: %#v", raw)
	}
	typed := aliangMCPEnabledEntries(home)["openviking"]
	if typed.ManagedBy != "openviking" || typed.ClaudeKeySha256 != "fp-123" {
		t.Fatalf("强类型读通道必须取回归属字段: %+v", typed)
	}
	got, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), "openviking")
	if err != nil || !existed || got == nil || got.ManagedBy != "openviking" || got.ClaudeKeySha256 != "fp-123" {
		t.Fatalf("原始条目读必须取回归属字段: existed=%v got=%+v err=%v", existed, got, err)
	}
}

// 原始条目读:已停用的条目照样读得出(归属判定不能只看启用条目);类型不符的
// 字段留零值、其余照收;条目不存在与文件缺失都不报错。
func TestAliangMCPRawEntryAtReadsDisabledAndMalformed(t *testing.T) {
	home := t.TempDir()
	writeRegistryFile(t, home, `{"version":1,"servers":{
	  "openviking":{"type":"http","url":"https://ov.example/mcp","enabled":false,"managed_by":"openviking","claude_key_sha256":"fp-x"},
	  "broken":{"type":"http","url":"https://b.example/mcp","enabled":"yes","managed_by":"openviking"}}}`)
	got, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), "openviking")
	if err != nil || !existed || got == nil {
		t.Fatalf("停用条目必须读得出: existed=%v got=%+v err=%v", existed, got, err)
	}
	if got.enabled() {
		t.Fatal("enabled=false 必须如实反映")
	}
	if got.ManagedBy != "openviking" || got.ClaudeKeySha256 != "fp-x" || got.URL != "https://ov.example/mcp" {
		t.Fatalf("停用条目字段不符: %+v", got)
	}
	broken, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), "broken")
	if err != nil || !existed || broken == nil {
		t.Fatalf("畸形条目按 best-effort 读: existed=%v got=%+v err=%v", existed, broken, err)
	}
	if broken.URL != "https://b.example/mcp" || broken.ManagedBy != "openviking" {
		t.Fatalf("畸形条目的合法字段必须照收: %+v", broken)
	}
	if _, existed, err = aliangMCPRawEntryAt(aliangMCPRegistryPath(home), "ghost"); err != nil || existed {
		t.Fatalf("不存在的条目: existed=%v err=%v", existed, err)
	}
	if _, existed, err = aliangMCPRawEntryAt(filepath.Join(t.TempDir(), ".aliang", "mcp.json"), "openviking"); err != nil || existed {
		t.Fatalf("文件缺失按不存在处理: existed=%v err=%v", existed, err)
	}
}

// PUT 不信任客户端(两种路径都验):编辑(改 URL)与启停(enabled=false)后
// managed_by 被清零;claude_key_sha256 保留既有条目上的现值,请求体里的值被忽略。
func TestUpsertAliangMCPServerPUTKeepsFingerprintClearsManagedBy(t *testing.T) {
	seed := func(t *testing.T) string {
		home := t.TempDir()
		old := mcpRegistryHome
		mcpRegistryHome = func() string { return home }
		t.Cleanup(func() { mcpRegistryHome = old })
		writeRegistryFile(t, home, `{"version":1,"servers":{"openviking":{"type":"http",
		  "url":"https://ov.example/mcp","headers":{"Authorization":"Bearer k1"},
		  "managed_by":"openviking","claude_key_sha256":"fp-existing"}}}`)
		return home
	}
	spoof := func() AliangMCPServerRequest {
		return AliangMCPServerRequest{
			Type: "http", URL: "https://ov.example/mcp", Headers: map[string]string{"Authorization": "Bearer k1"},
			ManagedBy: "openviking", ClaudeKeySha256: "fp-spoofed",
		}
	}

	// 编辑路径
	home := seed(t)
	req := spoof()
	req.URL = "https://ov.example/other"
	if res := (&AgentService{}).UpsertAliangMCPServer("openviking", req); res.RegistryErr != "" {
		t.Fatalf("PUT 编辑失败: %s", res.RegistryErr)
	}
	raw := readRegistryServerRaw(t, home, "openviking")
	if _, has := raw["managed_by"]; has {
		t.Fatalf("PUT 后 managed_by 必须被清零: %#v", raw)
	}
	if raw["claude_key_sha256"] != "fp-existing" {
		t.Fatalf("PUT 必须保留既有指纹、忽略请求体里的值: %#v", raw)
	}

	// 启停路径(注册表页把原始条目原样回传 + enabled=false)
	home2 := seed(t)
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home2 }
	t.Cleanup(func() { mcpRegistryHome = old })
	req2 := spoof()
	disabled := false
	req2.Enabled = &disabled
	if res := (&AgentService{}).UpsertAliangMCPServer("openviking", req2); res.RegistryErr != "" {
		t.Fatalf("PUT 启停失败: %s", res.RegistryErr)
	}
	raw2 := readRegistryServerRaw(t, home2, "openviking")
	if _, has := raw2["managed_by"]; has {
		t.Fatalf("启停后 managed_by 必须被清零: %#v", raw2)
	}
	if raw2["claude_key_sha256"] != "fp-existing" {
		t.Fatalf("启停后指纹必须保留现值: %#v", raw2)
	}

	// 新增条目(无既有)不得凭请求体带入指纹
	home3 := t.TempDir()
	old3 := mcpRegistryHome
	mcpRegistryHome = func() string { return home3 }
	t.Cleanup(func() { mcpRegistryHome = old3 })
	if res := (&AgentService{}).UpsertAliangMCPServer("openviking", spoof()); res.RegistryErr != "" {
		t.Fatalf("PUT 新增失败: %s", res.RegistryErr)
	}
	raw3 := readRegistryServerRaw(t, home3, "openviking")
	if _, has := raw3["managed_by"]; has {
		t.Fatalf("新增条目不得带入 managed_by: %#v", raw3)
	}
	if _, has := raw3["claude_key_sha256"]; has {
		t.Fatalf("新增条目不得带入指纹: %#v", raw3)
	}
}

// claude 档 MCP 配置(合并产物)不含这两个字段。
func TestClaudeTierMCPArgsStripsOwnershipFields(t *testing.T) {
	home := t.TempDir()
	swapClaudeTierHome(t, home)
	_ = upsertAliangMCPServerForTest(home, "openviking", aliangMCPServerEntry{
		Type: "http", URL: "https://ov.example/mcp",
		Headers:   map[string]string{"Authorization": "Bearer k1"},
		ManagedBy: "openviking", ClaudeKeySha256: "fp-x",
	})
	policy := agentAIClaudeRemotePolicy{projectMCPTrusted: false}
	flags, cleanup, err := claudeTierMCPArgs(policy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	servers := claudeTierPayloadServerNames(t, flags, cleanup)
	entry := servers["openviking"]
	if entry == nil || entry["url"] != "https://ov.example/mcp" {
		t.Fatalf("payload 必须含注册表条目: %#v", servers)
	}
	if _, has := entry["managed_by"]; has {
		t.Fatalf("managed_by 不得进 claude 载荷: %v", entry)
	}
	if _, has := entry["claude_key_sha256"]; has {
		t.Fatalf("claude_key_sha256 不得进 claude 载荷: %v", entry)
	}
	if _, has := entry["headers"]; !has {
		t.Fatalf("基础字段必须保留: %v", entry)
	}
}

// codex 托管块只输出 url / headers / command / args / env。
func TestCodexManagedBlockOmitsOwnershipFields(t *testing.T) {
	home := t.TempDir()
	if err := upsertAliangMCPServerForTest(home, "openviking", aliangMCPServerEntry{
		Type: "http", URL: "https://ov.example/mcp",
		Headers:         map[string]string{"Authorization": "Bearer k1"},
		ManagedBy:       "openviking",
		ClaudeKeySha256: "fp-x",
	}); err != nil {
		t.Fatal(err)
	}
	if err := applyAliangMCPCodexSyncForTest(home); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	ct := string(raw)
	if strings.Contains(ct, "managed_by") || strings.Contains(ct, "claude_key_sha256") {
		t.Fatalf("codex 托管块不得携带归属字段: %s", ct)
	}
	if !strings.Contains(ct, `[mcp_servers.aliang-mcp-openviking]`) || !strings.Contains(ct, "https://ov.example/mcp") {
		t.Fatalf("codex 托管块基础输出缺失: %s", ct)
	}
}

````

- [ ] 1.2 跑一遍确认失败:

```bash
go test ./app/http/services/ -run 'TestAliangMCPServerEntryRoundTripKeepsOwnershipFields|TestAliangMCPRawEntryAtReadsDisabledAndMalformed|TestUpsertAliangMCPServerPUTKeepsFingerprintClearsManagedBy|TestClaudeTierMCPArgsStripsOwnershipFields|TestCodexManagedBlockOmitsOwnershipFields' -count=1
```

预期:`FAIL … [build failed]`,编译错误里包含 `unknown field ManagedBy in struct literal`、`unknown field ClaudeKeySha256 in struct literal` 与 `undefined: aliangMCPRawEntryAt`。

- [ ] 1.3 **写实现**。在 `app/http/services/agent_mcp_registry.go` 里按原位置做六处整段替换(每处都是「连同注释、直到下一个函数的注释之前」整段换掉):

  (a) 条目结构体——从注释 `// aliangMCPServerEntry 一条注册表条目(写通道强类型形态)。` 到 `func (e aliangMCPServerEntry) enabled()` 这一行:

````go
// aliangMCPServerEntry 一条注册表条目(写通道强类型形态)。
type aliangMCPServerEntry struct {
	Type    string            `json:"type,omitempty"`    // ""|stdio|http|sse
	Command string            `json:"command,omitempty"` // stdio 必填
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"` // http/sse 必填
	Headers map[string]string `json:"headers,omitempty"`
	Enabled *bool             `json:"enabled,omitempty"` // nil=启用
	// IncludeTools/ExcludeTools 消费侧(agentcore)过滤名单;claude 载荷剥除。
	IncludeTools []string `json:"include_tools,omitempty"`
	ExcludeTools []string `json:"exclude_tools,omitempty"`
	// ManagedBy 归属标记(OpenViking 批次 1 spec §5.5):本平台接线写入的条目带
	// "openviking"。HTTP PUT 一律清零——用户经注册表页编辑即视为接管了该条目;
	// 唯一设置入口是 OpenViking 接线。claude 载荷剥除(与 include/exclude 同处)。
	ManagedBy string `json:"managed_by,omitempty"`
	// ClaudeKeySha256 记录「本平台写进 ~/.claude.json 条目的 Authorization 头值」
	// 的 SHA-256——跨重启成立的归属证据。HTTP PUT 忽略请求体里的值、保留既有
	// 条目上的现值(用户改注册表条目不改变「本平台写过 claude 条目」这一事实)。
	ClaudeKeySha256 string `json:"claude_key_sha256,omitempty"`
}

func (e aliangMCPServerEntry) enabled() bool { return e.Enabled == nil || *e.Enabled }

````

  (b) 读整文件——从注释 `// loadAliangMCPRegistryRoot 读注册表整文件为通用 map` 到 `aliangMCPEntryUsable` 的注释之前:

````go
// loadAliangMCPRegistryRoot 读注册表整文件为通用 map(UseNumber 保数字字面量,
// 未知顶层键/未知 server 字段全量保留供往返)。文件缺失返回 existed=false。
func loadAliangMCPRegistryRoot(home string) (root map[string]interface{}, existed bool, err error) {
	return loadAliangMCPRegistryRootAt(aliangMCPRegistryPath(home))
}

// loadAliangMCPRegistryRootAt 路径直取形态:OpenViking 接线经注入的路径读写注册表
// (spec §5.1「注册表与 claude 路径都做成可替换的注入点」),语义与 home 形态相同。
func loadAliangMCPRegistryRootAt(path string) (root map[string]interface{}, existed bool, err error) {
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read %s: %w", path, readErr)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return nil, false, fmt.Errorf("parse %s: %w", path, err)
	}
	return root, true, nil
}

````

  (c) 结构体转 map 与落盘——从注释 `// aliangMCPEntryToMap 结构体→注册表 map 形态` 到 `upsertAliangMCPServerForTest` 的注释之前:

````go
// aliangMCPEntryToMap 结构体→注册表 map 形态(仅非零字段;Enabled 仅显式非 nil
// 时落盘)。type 与校验同口径归一(TrimSpace+ToLower)后落盘,防把 "HTTP" 等
// 非规范字节冻进注册表。数字字段不存在于本结构,无 UseNumber 需求。
func aliangMCPEntryToMap(e aliangMCPServerEntry) map[string]interface{} {
	out := map[string]interface{}{}
	if typ := strings.ToLower(strings.TrimSpace(e.Type)); typ != "" {
		out["type"] = typ
	}
	if e.Command != "" {
		out["command"] = e.Command
	}
	if len(e.Args) > 0 {
		out["args"] = e.Args
	}
	if len(e.Env) > 0 {
		out["env"] = e.Env
	}
	if e.URL != "" {
		out["url"] = e.URL
	}
	if len(e.Headers) > 0 {
		out["headers"] = e.Headers
	}
	if norm := normalizeAgentCoreMCPToolList(e.IncludeTools); len(norm) > 0 {
		out["include_tools"] = norm
	}
	if norm := normalizeAgentCoreMCPToolList(e.ExcludeTools); len(norm) > 0 {
		out["exclude_tools"] = norm
	}
	// 归属标记与指纹随条目往返(读侧靠它判 oursReg;PUT 路径已在入口定值)。
	if e.ManagedBy != "" {
		out["managed_by"] = e.ManagedBy
	}
	if e.ClaudeKeySha256 != "" {
		out["claude_key_sha256"] = e.ClaudeKeySha256
	}
	if e.Enabled != nil {
		out["enabled"] = *e.Enabled
	}
	return out
}

// saveAliangMCPRegistryRoot 全量往返落盘:SetEscapeHTML(false)+缩进 2 +
// tmp+rename 原子写 + 内容未变幂等跳写。目录不存在自动创建。
func saveAliangMCPRegistryRoot(home string, root map[string]interface{}) error {
	return saveAliangMCPRegistryRootAt(aliangMCPRegistryPath(home), root)
}

// saveAliangMCPRegistryRootAt 路径直取形态(同 loadAliangMCPRegistryRootAt)。
func saveAliangMCPRegistryRootAt(path string, root map[string]interface{}) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, buf.Bytes()) {
		return nil // 幂等跳写
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	return writePeerMCPFileAtomic(path, buf.Bytes())
}

````

  (d) 写 / 删条目与原始条目读——从注释 `// upsertAliangMCPServerForTest 校验→全量往返→原子写` 到 `aliangMCPEnabledEntries` 的注释之前:

````go
// upsertAliangMCPServerForTest 校验→全量往返→原子写(home 注入,测试与
// service 层共用本体)。version 键缺失时补 1,已有值(含更高版本)原样保留。
func upsertAliangMCPServerForTest(home, name string, entry aliangMCPServerEntry) error {
	return upsertAliangMCPServerAt(aliangMCPRegistryPath(home), name, entry)
}

// upsertAliangMCPServerAt 路径直取形态(同 loadAliangMCPRegistryRootAt)。
func upsertAliangMCPServerAt(path, name string, entry aliangMCPServerEntry) error {
	if err := validateAliangMCPEntry(name, entry); err != nil {
		return err
	}
	root, existed, err := loadAliangMCPRegistryRootAt(path)
	if err != nil {
		return err // 坏文件不静默覆盖,让用户先修
	}
	if !existed {
		root = map[string]interface{}{"version": json.Number(fmt.Sprint(aliangMCPRegistryVersion)), "servers": map[string]interface{}{}}
	}
	if _, has := root["version"]; !has {
		root["version"] = json.Number(fmt.Sprint(aliangMCPRegistryVersion))
	}
	servers, _ := root["servers"].(map[string]interface{})
	if servers == nil {
		servers = map[string]interface{}{}
		root["servers"] = servers
	}
	if _, existed := servers[name]; !existed {
		// 只数现存键,与读通道的 enabled/畸形口径无关:写通道上限按条目数防呆
		names := 0
		for range servers {
			names++
		}
		if names >= aliangMCPServerMaxCount {
			return fmt.Errorf("注册表条目数已达上限 %d", aliangMCPServerMaxCount)
		}
	}
	servers[name] = aliangMCPEntryToMap(entry)
	return saveAliangMCPRegistryRootAt(path, root)
}

// deleteAliangMCPServerForTest 删条目;返回是否存在。
func deleteAliangMCPServerForTest(home, name string) (bool, error) {
	return deleteAliangMCPServerAt(aliangMCPRegistryPath(home), name)
}

// deleteAliangMCPServerAt 路径直取形态(同 loadAliangMCPRegistryRootAt)。
func deleteAliangMCPServerAt(path, name string) (bool, error) {
	root, existed, err := loadAliangMCPRegistryRootAt(path)
	if err != nil || !existed {
		return false, err
	}
	servers, _ := root["servers"].(map[string]interface{})
	if _, ok := servers[name]; !ok {
		return false, nil
	}
	delete(servers, name)
	return true, saveAliangMCPRegistryRootAt(path, root)
}

// aliangMCPRawEntryAt 读一条原始注册表条目(含已停用的;不经只回启用条目的
// aliangMCPEnabledEntries)。existed=false 表示条目不存在;文件缺失按不存在处理。
// 类型不符的字段留零值、其余照收(json.Unmarshal 的 best-effort 语义)——归属判定
// 只依赖 managed_by / url / headers / enabled,畸形字段不该让整条读不出。
func aliangMCPRawEntryAt(path, name string) (entry *aliangMCPServerEntry, existed bool, err error) {
	root, existed, err := loadAliangMCPRegistryRootAt(path)
	if err != nil || !existed {
		return nil, false, err
	}
	servers, _ := root["servers"].(map[string]interface{})
	raw, ok := servers[name]
	if !ok {
		return nil, false, nil
	}
	if raw == nil {
		return &aliangMCPServerEntry{}, true, nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, false, fmt.Errorf("serialize entry %s: %w", name, err)
	}
	var e aliangMCPServerEntry
	_ = json.Unmarshal(b, &e)
	return &e, true, nil
}

````

  (e) PUT 请求 DTO——从注释 `// AliangMCPServerRequest 是 PUT 通道的请求形态` 到 `AliangMCPSyncResult` 的注释之前(包含紧随其后的结构体转换护栏注释与 `entry()` 方法;DTO 字段必须与 `aliangMCPServerEntry` 逐一同名同型同序,结构体转换 `aliangMCPServerEntry(r)` 才合法——两个新字段加在两侧的相同位置):

````go
// AliangMCPServerRequest 是 PUT 通道的请求形态(handler DTO)。
type AliangMCPServerRequest struct {
	Type    string            `json:"type"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Enabled *bool             `json:"enabled"`
	// IncludeTools/ExcludeTools 消费侧(agentcore)过滤名单;claude 载荷剥除。
	// 与 aliangMCPServerEntry 同名同型同序(结构体转换护栏见下)。
	IncludeTools []string `json:"include_tools"`
	ExcludeTools []string `json:"exclude_tools"`
	// ManagedBy/ClaudeKeySha256 仅为结构体转换而存在(spec §5.5):PUT 入口不信任
	// 客户端传来的值——前者清零、后者换成既有条目上的现值(UpsertAliangMCPServer)。
	ManagedBy       string `json:"managed_by"`
	ClaudeKeySha256 string `json:"claude_key_sha256"`
}

// entry 字段必须与 aliangMCPServerEntry 逐一同名同型同序,结构体转换才是合法
// 的——将来任一侧字段漂移会在编译期炸(这正是想要的护栏),别用删转换改写
// 逐字段拷贝的方式「修」,那会静默吞掉新字段的透传。
func (r AliangMCPServerRequest) entry() aliangMCPServerEntry {
	return aliangMCPServerEntry(r)
}

````

  (f) PUT 入口——从注释 `// UpsertAliangMCPServer PUT 语义:新增或整体替换。` 到 `DeleteAliangMCPServer` 的注释之前:

````go
// UpsertAliangMCPServer PUT 语义:新增或整体替换。归属字段不信任客户端
// (OpenViking 批次 1 spec §5.5):managed_by 一律清零——用户经注册表页编辑即
// 视为接管了该条目(注册表页的编辑与启停都会把原始条目回传,不能靠表单丢
// 字段);claude_key_sha256 保留既有条目上的现值——它记录的是「本平台写进
// ~/.claude.json 的那把 key」这一事实,用户改注册表条目不改变这个事实。
func (s *AgentService) UpsertAliangMCPServer(name string, req AliangMCPServerRequest) AliangMCPSyncResult {
	aliangMCPRegistryMu.Lock()
	defer aliangMCPRegistryMu.Unlock()
	res := AliangMCPSyncResult{}
	home := mcpRegistryHome()
	if home == "" {
		res.RegistryErr = "agent home unavailable"
		return res
	}
	entry := req.entry()
	entry.ManagedBy = ""
	if existing, ok, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), name); err != nil {
		res.RegistryErr = err.Error()
		return res
	} else if ok {
		entry.ClaudeKeySha256 = existing.ClaudeKeySha256
	} else {
		entry.ClaudeKeySha256 = ""
	}
	if err := upsertAliangMCPServerForTest(home, name, entry); err != nil {
		res.RegistryErr = err.Error()
		return res
	}
	if err := applyAliangMCPCodexSyncForTest(home); err != nil {
		res.CodexSync = AliangMCPCodexSync{OK: false, Error: err.Error()}
		return res
	}
	res.CodexSync = AliangMCPCodexSync{OK: true}
	return res
}

````

- [ ] 1.4 在 `app/http/services/agent_ai_claude_policy.go` 的 `claudeTierMCPArgs` 里,把剥离循环(HEAD 第 224–235 行):

````go
	// claude 载荷剥离(spec §5.1 条目6):include/exclude 是 agentcore 消费侧
	// 专属语义,claude CLI 载荷不携带。剥在合并产物上;硬约束:不得剔在
	// readAliangMCPRegistryInto 本体——agentcore 消费侧走同一合并函数,
	// 剔了整个特性失效。
	for _, v := range merged {
		entry, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		delete(entry, "include_tools")
		delete(entry, "exclude_tools")
	}

````

  整段替换为(硬约束不变:剥在合并产物上,不得剔在 `readAliangMCPRegistryInto` 本体——agentcore 消费侧走同一合并函数):

````go
	// claude 载荷剥离(spec §5.1 条目6):include/exclude 是 agentcore 消费侧
	// 专属语义,claude CLI 载荷不携带。剥在合并产物上;硬约束:不得剔在
	// readAliangMCPRegistryInto 本体——agentcore 消费侧走同一合并函数,
	// 剔了整个特性失效。
	for _, v := range merged {
		entry, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		delete(entry, "include_tools")
		delete(entry, "exclude_tools")
		// 归属标记与指纹是注册表的内部记账(OpenViking 批次 1 spec §5.5),同样
		// 不进 claude 载荷——claude CLI 不认这两个键,带出去只是噪声。
		delete(entry, "managed_by")
		delete(entry, "claude_key_sha256")
	}

````

- [ ] 1.5 跑测试确认通过:

```bash
gofmt -l app/http/services/agent_mcp_registry.go app/http/services/agent_ai_claude_policy.go app/http/services/agent_openviking_registry_schema_test.go
go test ./app/http/services/ -run 'TestAliangMCPServerEntryRoundTripKeepsOwnershipFields|TestAliangMCPRawEntryAtReadsDisabledAndMalformed|TestUpsertAliangMCPServerPUTKeepsFingerprintClearsManagedBy|TestClaudeTierMCPArgsStripsOwnershipFields|TestCodexManagedBlockOmitsOwnershipFields' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|AliangMCP|ClaudeTierMCP' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|AliangMCP|ClaudeTierMCP' -count=1
```

预期:gofmt 无输出;第一个计数 `5`;第二个计数 `60`(既有注册表、claude 载荷与 OpenViking 用例不受影响);最后一行 `ok  	aliang.one/nursorgate/app/http/services	<耗时>`。

- [ ] 1.6 提交检查点。涉及文件:`app/http/services/agent_mcp_registry.go`、`app/http/services/agent_ai_claude_policy.go`、`app/http/services/agent_openviking_registry_schema_test.go`。拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add app/http/services/agent_mcp_registry.go app/http/services/agent_ai_claude_policy.go app/http/services/agent_openviking_registry_schema_test.go
git commit -m "$(cat <<'EOF'
新增:MCP 注册表条目归属标记与指纹字段——PUT 清零 managed_by、保留 claude_key_sha256

OpenViking 批次 1 spec §5.5:注册表条目加 managed_by(本平台接线写入的条目带
"openviking")与 claude_key_sha256(写进 ~/.claude.json 条目的 Authorization 头值
的哈希,跨重启成立的归属证据)。HTTP PUT 对两者都不信任客户端:标记一律清零
(用户经注册表页编辑即视为接管),指纹保留既有条目现值。aliangMCPEntryToMap
同增输出;claude 档 MCP 载荷在合并产物上剥离这两个字段;注册表 IO 拆出路径直取
形态并新增原始条目读(含已停用条目),供后续接线的可注入路径使用。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 2: 接线状态——尝试记录、`wiring_state` 推导与 status 新字段

接线状态不能直接取最近一次尝试的成败:条目被用户从 MCP 页删掉后,卡片会停在过期的绿;反过来重刷 key 时的瞬时失败会把一条其实还好的接线翻红。所以状态由一个纯函数从「注册表现状(每次实时读文件)+ 最近一次尝试的记录」推导,经 `GET /api/agent/openviking/status` 的只增字段透出。本任务只建记录、推导与 status 契约;写记录的接线尝试在 Task 4,读记录发唤醒的循环在 Task 5。本任务结束时 `byo_detected` 仍读旧的 `openVikingByoDetected`(旧接线代码还在写它),Task 4 换成从记录推导。

**Files:**
- Create:`app/http/services/agent_openviking_wiring_state.go`
- Test:`app/http/services/agent_openviking_wiring_state_test.go`(新建)
- Modify:`app/http/services/agent_openviking.go` —— 删除 `OpenVikingStatus` 类型与 `(s *AgentService) OpenVikingStatus()` 方法(HEAD 第 330–358 行;并入隐私分支后为第 331–359 行),它们搬到新文件

**步骤:**

- [ ] 2.1 **先写失败测试**。新建 `app/http/services/agent_openviking_wiring_state_test.go`:

````go
package services

// OpenViking 接线状态推导与 status 契约(批次 1 spec §5.2、§8「状态推导」「status」)。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"aliang.one/nursorgate/processor/config"
)

// useOpenVikingHome 把 status / capture 的注册表读取指到假家目录(swap 期间禁并行)。
func useOpenVikingHome(t *testing.T, home string) {
	t.Helper()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
}

// alignedSnap 一条「已启用、注册表已对齐、最近一次 ok」的基线快照。
func alignedSnap() openVikingWiringSnapshot {
	return openVikingWiringSnapshot{
		enabled: true, regExists: true, regEnabled: true, regOurs: true, regAligned: true,
		result: openVikingResultOK, lastAttemptAt: "2026-12-06T00:00:00Z", lastOKAt: "2026-12-06T00:00:00Z",
	}
}

// §5.2 判定表逐行,外加两条交叉:未对齐×最近成功落 failed、已对齐×最近失败落 ok。
func TestDeriveOpenVikingWiringStateTable(t *testing.T) {
	cases := []struct {
		name string
		mut  func(s openVikingWiringSnapshot) openVikingWiringSnapshot
		want string
	}{
		{"未启用 → off", func(s openVikingWiringSnapshot) openVikingWiringSnapshot { s.enabled = false; return s }, openVikingWiringOff},
		{"未对齐 + byo_surface 非空 → byo", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.regAligned = false
			s.byoSurface = openVikingBYORegistry
			return s
		}, openVikingWiringBYO},
		{"未对齐 + 从未尝试 → idle", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.regAligned = false
			s.lastAttemptAt = ""
			s.result = ""
			return s
		}, openVikingWiringIdle},
		{"未对齐 + 最近尝试成功 → failed", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.regAligned = false
			return s
		}, openVikingWiringFailed},
		{"已对齐 + 最近 partial → partial", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.result = openVikingResultPartial
			return s
		}, openVikingWiringPartial},
		{"已对齐 + 最近失败 → ok", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.result = openVikingResultFailed
			s.lastError = "credential endpoint status 503"
			return s
		}, openVikingWiringOK},
		{"已对齐 + ok → ok", func(s openVikingWiringSnapshot) openVikingWiringSnapshot { return s }, openVikingWiringOK},
		{"已对齐 + claude 提示态(byo_surface=claude) → ok", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.byoSurface = openVikingBYOClaude
			return s
		}, openVikingWiringOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := deriveOpenVikingWiringState(tc.mut(alignedSnap())); got != tc.want {
				t.Fatalf("wiring_state = %q, want %q", got, tc.want)
			}
		})
	}
}

// 快照组装:注册表现状实时读——条目缺失 / 停用 / 外来都判未对齐;目标端点回退到
// 配置端点;最近成功端点优先于配置端点。
func TestOpenVikingLoadWiringSnapshotReadsRegistryLive(t *testing.T) {
	openVikingResetWiringStateForTest()
	t.Cleanup(openVikingResetWiringStateForTest)
	home := t.TempDir()
	useOpenVikingHome(t, home)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k", Endpoint: "https://cfg.example/mcp"})

	// 无条目
	snap := openVikingLoadWiringSnapshot(home)
	if snap.regExists || snap.regAligned {
		t.Fatalf("无条目不得判对齐: %+v", snap)
	}

	// 本平台条目且 URL 等于配置端点 → 对齐
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://cfg.example/mcp", ManagedBy: openVikingManagedBy,
	}); err != nil {
		t.Fatal(err)
	}
	snap = openVikingLoadWiringSnapshot(home)
	if !snap.regAligned || !snap.regOurs {
		t.Fatalf("带标记且 URL 等于配置端点必须对齐: %+v", snap)
	}

	// 停用 → 未对齐(条目还在,registered 口径照旧如实)
	disabled := false
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://cfg.example/mcp", ManagedBy: openVikingManagedBy, Enabled: &disabled,
	}); err != nil {
		t.Fatal(err)
	}
	snap = openVikingLoadWiringSnapshot(home)
	if snap.regAligned || !snap.regExists || snap.regEnabled {
		t.Fatalf("停用条目必须判未对齐且如实报告存在: %+v", snap)
	}

	// 外来条目(指向别处、无标记)→ 未对齐、非本平台
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://mine.example/mcp",
	}); err != nil {
		t.Fatal(err)
	}
	snap = openVikingLoadWiringSnapshot(home)
	if snap.regAligned || snap.regOurs {
		t.Fatalf("外来条目不得判本平台/对齐: %+v", snap)
	}

	// 存量无标记条目指向目标端点 → 本平台;目标端点优先取最近成功端点
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now())
	openVikingRecordEndpoint("https://minted.example/mcp")
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://minted.example/mcp",
	}); err != nil {
		t.Fatal(err)
	}
	snap = openVikingLoadWiringSnapshot(home)
	if !snap.regOurs || !snap.regAligned {
		t.Fatalf("无标记但指向目标端点的存量条目必须按本平台对齐: %+v", snap)
	}
}

// 归属判定纯函数:标记优先;别的标记值不是本平台;无标记看 URL(平台默认入口 /
// 目标端点);stdio 外来条目(URL 空)不是本平台。
func TestOpenVikingRegistryEntryOurs(t *testing.T) {
	if !openVikingRegistryEntryOurs(&aliangMCPServerEntry{URL: "x", ManagedBy: openVikingManagedBy}, "https://t/mcp") {
		t.Fatal("带标记必须是本平台")
	}
	if openVikingRegistryEntryOurs(&aliangMCPServerEntry{URL: "x", ManagedBy: "someone-else"}, "https://t/mcp") {
		t.Fatal("别的标记值不是本平台")
	}
	if !openVikingRegistryEntryOurs(&aliangMCPServerEntry{URL: config.OpenVikingDefaultEndpoint}, "") {
		t.Fatal("无标记指向平台默认入口必须是本平台(存量条目)")
	}
	if !openVikingRegistryEntryOurs(&aliangMCPServerEntry{URL: "https://minted.example/mcp"}, "https://minted.example/mcp") {
		t.Fatal("无标记指向目标端点必须是本平台")
	}
	if openVikingRegistryEntryOurs(&aliangMCPServerEntry{Command: "npx"}, "https://minted.example/mcp") {
		t.Fatal("stdio 外来条目不是本平台")
	}
	if openVikingRegistryEntryOurs(nil, "https://t/mcp") {
		t.Fatal("nil 不是本平台")
	}
}

// 记录生命周期 + status 契约:新字段齐全;last_error 在 ok/byo/off 时清空;last_ok_at
// 在 claude 提示态下更新、在 byo 下不更新;从 failed 切到关闭并清理成功后是灰
// 「已关闭」而不是红。
func TestOpenVikingStatusContract(t *testing.T) {
	openVikingResetWiringStateForTest()
	t.Cleanup(openVikingResetWiringStateForTest)
	home := t.TempDir()
	useOpenVikingHome(t, home)
	now := time.Date(2026, 12, 6, 1, 2, 3, 0, time.UTC)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k", Endpoint: "https://cfg.example/mcp"})

	// 从未尝试且注册表无条目:idle,last_* 全空
	st := openVikingBuildStatus(home)
	if st.WiringState != openVikingWiringIdle || st.LastAttemptAt != "" || st.LastOKAt != "" || st.LastError != "" {
		t.Fatalf("从未尝试的状态不符: %+v", st)
	}
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://cfg.example/mcp", ManagedBy: openVikingManagedBy,
	}); err != nil {
		t.Fatal(err)
	}

	// failed → 原因入 last_error;随后 byo → 清空原因、不更新 last_ok_at
	openVikingRecordAttempt(openVikingResultFailed, "", "managed 铸 key 未就绪:boom", now)
	if st = openVikingBuildStatus(home); st.LastError != "managed 铸 key 未就绪:boom" {
		t.Fatalf("failed 的原因必须透出: %+v", st)
	}
	openVikingRecordAttempt(openVikingResultBYO, openVikingBYORegistry, "", now.Add(time.Second))
	if st = openVikingBuildStatus(home); st.LastError != "" || st.LastOKAt != "" {
		t.Fatalf("byo 必须清空 last_error 且不更新 last_ok_at: %+v", st)
	}

	// ok(claude 提示态):byo_surface=claude,last_ok_at 更新,state 仍 ok
	openVikingRecordAttempt(openVikingResultOK, openVikingBYOClaude, "", now.Add(2*time.Second))
	st = openVikingBuildStatus(home)
	if st.WiringState != openVikingWiringOK || st.ByoSurface != openVikingBYOClaude {
		t.Fatalf("claude 提示态必须是 ok 且带 byo_surface=claude: %+v", st)
	}
	if st.LastOKAt != now.Add(2*time.Second).Format(time.RFC3339) || st.LastAttemptAt != st.LastOKAt {
		t.Fatalf("claude 提示态必须更新 last_ok_at: %+v", st)
	}

	// failed 后关闭并清理成功:off + last_error 清空
	openVikingRecordAttempt(openVikingResultFailed, "", "boom", now.Add(3*time.Second))
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	openVikingRecordAttempt(openVikingResultOff, "", "", now.Add(4*time.Second))
	st = openVikingBuildStatus(home)
	if st.WiringState != openVikingWiringOff || st.LastError != "" {
		t.Fatalf("关闭并清理成功必须是灰「已关闭」: %+v", st)
	}

	// 未对齐且原因为空 → 固定提示
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k", Endpoint: "https://cfg.example/mcp"})
	openVikingRecordAttempt(openVikingResultOK, "", "", now.Add(5*time.Second))
	if _, err := deleteAliangMCPServerForTest(home, openVikingManagedServerName); err != nil {
		t.Fatal(err)
	}
	st = openVikingBuildStatus(home)
	if st.WiringState != openVikingWiringFailed || st.LastError != openVikingStaleRegistryError {
		t.Fatalf("条目被删后必须 failed 并带固定提示: %+v", st)
	}
	if st.Registered {
		t.Fatalf("registered 必须如实反映条目缺失: %+v", st)
	}
}

// status JSON:既有字段与新增字段全部序列化;capture_paused_by_memory = enabled &&
// !memory_enabled;计数原样透出。
func TestOpenVikingStatusJSONAndMemoryGate(t *testing.T) {
	openVikingResetWiringStateForTest()
	t.Cleanup(openVikingResetWiringStateForTest)
	home := t.TempDir()
	useOpenVikingHome(t, home)

	prev := agentCoreMemoryEnabledFn
	t.Cleanup(func() { agentCoreMemoryEnabledFn = prev })

	openVikingCaptureMu.Lock()
	openVikingCaptureRec = openVikingCaptureStats{ok: 3, failed: 1, unproductive: 2, lastAt: "2026-12-06T00:00:01Z", lastOutcome: openVikingCaptureUnproductive}
	openVikingCaptureMu.Unlock()

	agentCoreMemoryEnabledFn = func() bool { return false }
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true)})
	st := openVikingBuildStatus(home)
	if !st.CapturePausedByMemory || st.MemoryEnabled {
		t.Fatalf("总闸关闭且启用时必须暂停: %+v", st)
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"enabled", "mode", "endpoint", "registered", "probe_healthy", "probe_fails", "byo_detected",
		"wiring_state", "byo_surface", "last_attempt_at", "last_ok_at", "last_error",
		"memory_enabled", "capture_paused_by_memory", "capture_ok", "capture_failed", "capture_unproductive",
		"capture_last_at", "capture_last_error", "capture_last_outcome",
	} {
		if !strings.Contains(string(raw), `"`+key+`":`) {
			t.Fatalf("status 缺字段 %s: %s", key, raw)
		}
	}

	agentCoreMemoryEnabledFn = func() bool { return true }
	st = openVikingBuildStatus(home)
	if st.CapturePausedByMemory || !st.MemoryEnabled {
		t.Fatalf("总闸开启不得暂停: %+v", st)
	}
	if st.CaptureOK != 3 || st.CaptureFailed != 1 || st.CaptureUnproductive != 2 || st.CaptureLastOutcome != openVikingCaptureUnproductive {
		t.Fatalf("capture 计数必须原样透出: %+v", st)
	}

	// 未启用时不叫暂停(总闸只对启用态有意义)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	agentCoreMemoryEnabledFn = func() bool { return false }
	if st = openVikingBuildStatus(home); st.CapturePausedByMemory {
		t.Fatalf("未启用不得标暂停: %+v", st)
	}
}

// 复位助手:接线记录、全局序号、capture 计数一并归零;每次记录推进序号(自愈循环
// 的去重参照)。
func TestOpenVikingResetWiringStateForTest(t *testing.T) {
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now())
	openVikingCaptureMu.Lock()
	openVikingCaptureRec = openVikingCaptureStats{ok: 9}
	openVikingCaptureMu.Unlock()
	openVikingResetWiringStateForTest()
	if rec := openVikingRecordLoad(); rec != (openVikingWiringRecord{}) {
		t.Fatalf("接线记录必须归零: %+v", rec)
	}
	if openVikingAttemptSeq.Load() != 0 {
		t.Fatalf("全局序号必须归零: %d", openVikingAttemptSeq.Load())
	}
	if cap := openVikingCaptureStatsSnapshot(); cap != (openVikingCaptureStats{}) {
		t.Fatalf("capture 计数必须归零: %+v", cap)
	}
	openVikingRecordAttempt(openVikingResultFailed, "", "x", time.Now())
	if openVikingAttemptSeq.Load() != 1 {
		t.Fatalf("每次记录必须推进序号: %d", openVikingAttemptSeq.Load())
	}
}

````

- [ ] 2.2 跑一遍确认失败:

```bash
go test ./app/http/services/ -run 'TestDeriveOpenVikingWiringState|TestOpenVikingLoadWiringSnapshot|TestOpenVikingRegistryEntryOurs|TestOpenVikingStatus|TestOpenVikingResetWiringStateForTest' -count=1
```

预期:`FAIL … [build failed]`,编译错误包含 `undefined: openVikingResetWiringStateForTest`、`undefined: openVikingWiringSnapshot`、`undefined: openVikingManagedBy` 等。

- [ ] 2.3 **写实现**。新建 `app/http/services/agent_openviking_wiring_state.go`:

````go
package services

// OpenViking 接线状态(批次 1 spec §5.2):尝试结果的进程内记录 + wiring_state
// 纯函数推导 + status 契约组装。
//
// 为什么状态要由纯函数「注册表现状(实时)+ 最近一次尝试结果」推导,而不是直接
// 取最近一次尝试的成败:条目被用户从 MCP 页删掉后,卡片会停在过期的绿;反过来
// 重刷 key 时的瞬时失败(credential 端点不可达)会把一条其实还好的接线翻红。
// 两头都错,所以注册表对齐与否每次实时读文件,尝试结果只决定「未对齐时是 idle
// 还是 failed」「已对齐时是否 partial」。

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aliang.one/nursorgate/processor/config"
)

// 一次接线尝试的结果,五种(spec §5.1):
//   - ok:三处按规则处理完毕(含 claude 留给用户的提示态);
//   - partial:注册表已处理(已写或本就对齐),但 claude 条目或 codex 块未能处理;
//   - failed:准备失败 / 落盘段写注册表失败 / 托管非接管且读不到 claude 条目而
//     reg 不存在 / 清理出错(前三者没有文件被改动);
//   - byo:命中 BYO 且注册表未对齐;
//   - off:未启用,清理完成。
type openVikingAttemptResult string

const (
	openVikingResultOK      openVikingAttemptResult = "ok"
	openVikingResultPartial openVikingAttemptResult = "partial"
	openVikingResultFailed  openVikingAttemptResult = "failed"
	openVikingResultBYO     openVikingAttemptResult = "byo"
	openVikingResultOff     openVikingAttemptResult = "off"
)

// wiring_state 六态(spec §5.2 判定表)。
const (
	openVikingWiringOff     = "off"
	openVikingWiringIdle    = "idle"
	openVikingWiringOK      = "ok"
	openVikingWiringPartial = "partial"
	openVikingWiringFailed  = "failed"
	openVikingWiringBYO     = "byo"
)

// byo_surface 两个落点:注册表条目 / claude.json 条目。
const (
	openVikingBYORegistry = "registry"
	openVikingBYOClaude   = "claude"
)

// openVikingManagedBy 归属标记值(spec §5.5):OpenViking 接线写入的注册表条目带它。
const openVikingManagedBy = "openviking"

// openVikingStaleRegistryError 注册表未对齐而 last_error 为空时的固定提示
// (典型成因:接线成功后条目被从 MCP 页删除/停用/改动)。
const openVikingStaleRegistryError = "注册表条目缺失或已被改动,等待重试"

// openVikingWiringRecord 进程生命周期内最近一次接线尝试的记录。计数与时间只存
// 进程内存,重启归零,UI 文案标注「本次运行以来」。
type openVikingWiringRecord struct {
	result        openVikingAttemptResult // "" = 从未尝试
	lastAttemptAt string                  // RFC3339 UTC,空 = 未尝试
	lastOKAt      string                  // 空 = 从未成功;结果为 byo/off 时不更新
	lastError     string                  // 结果为 ok/byo/off 时清空
	byoSurface    string                  // 每次尝试从头重算:命中即置位,不命中即清空
	lastEndpoint  string                  // 目标端点:最近一次准备段成功拿到的端点
}

var (
	openVikingWiringMu  sync.Mutex
	openVikingWiringRec openVikingWiringRecord

	// openVikingAttemptSeq 全局尝试序号 S(spec §5.1 第 6 条的去重参照):每记录
	// 一次尝试结果加一。apply、自愈循环、登录唤醒各自触发的尝试共用同一个序号,
	// 循环据此知道「期间有没有别的尝试完成过」。
	openVikingAttemptSeq atomic.Uint64
)

// openVikingRecordLoad 读记录快照(值拷贝)。
func openVikingRecordLoad() openVikingWiringRecord {
	openVikingWiringMu.Lock()
	defer openVikingWiringMu.Unlock()
	return openVikingWiringRec
}

// openVikingRecordAttempt 记录一次尝试的结果并推进全局序号。byoSurface 每次
// 从头重算(调用方传本次的值,未命中传空)。byo 命中不算失败:更新 last_attempt_at、
// 清空 last_error;last_ok_at 只在结果 ok(含 claude 提示态)时更新。
func openVikingRecordAttempt(res openVikingAttemptResult, byoSurface, errMsg string, now time.Time) {
	openVikingWiringMu.Lock()
	defer openVikingWiringMu.Unlock()
	rec := openVikingWiringRec
	rec.result = res
	rec.lastAttemptAt = now.UTC().Format(time.RFC3339)
	rec.byoSurface = byoSurface
	switch res {
	case openVikingResultOK:
		rec.lastOKAt = rec.lastAttemptAt
		rec.lastError = ""
	case openVikingResultBYO, openVikingResultOff:
		rec.lastError = ""
	default:
		rec.lastError = errMsg
	}
	openVikingWiringRec = rec
	openVikingAttemptSeq.Add(1)
}

// openVikingRecordEndpoint 记下目标端点(准备段成功拿到端点时调用)。
func openVikingRecordEndpoint(endpoint string) {
	if endpoint == "" {
		return
	}
	openVikingWiringMu.Lock()
	openVikingWiringRec.lastEndpoint = endpoint
	openVikingWiringMu.Unlock()
}

// openVikingResetWiringStateForTest 测试用状态复位(spec §5.1 第 9 条):接线记录、
// 全局序号、capture 计数一并归零。包内测试禁 t.Parallel(swap 全局态)。
func openVikingResetWiringStateForTest() {
	openVikingWiringMu.Lock()
	openVikingWiringRec = openVikingWiringRecord{}
	openVikingWiringMu.Unlock()
	openVikingAttemptSeq.Store(0)
	openVikingCaptureMu.Lock()
	openVikingCaptureRec = openVikingCaptureStats{}
	openVikingCaptureMu.Unlock()
}

// ---------------------------------------------------------------------------
// 注册表条目归属(spec §5.5)
// ---------------------------------------------------------------------------

// openVikingRegistryEntryOurs 注册表条目是否本平台的(oursReg):带归属标记;或无
// 标记但 URL 等于平台默认入口 / 目标端点(存量条目——v1.1.180+ 写过的注册表没有
// 标记,按真值处理)。带别的标记值不是本平台的。URL 按 trim 后比较。
func openVikingRegistryEntryOurs(reg *aliangMCPServerEntry, targetEndpoint string) bool {
	if reg == nil {
		return false
	}
	marker := strings.TrimSpace(reg.ManagedBy)
	if marker == openVikingManagedBy {
		return true
	}
	if marker != "" {
		return false
	}
	url := strings.TrimSpace(reg.URL)
	return url == config.OpenVikingDefaultEndpoint ||
		(targetEndpoint != "" && url == strings.TrimSpace(targetEndpoint))
}

// openVikingRegistryAligned 注册表是否已对齐(spec §3):存在、启用、属于本平台、
// 且 URL 等于目标端点。
func openVikingRegistryAligned(reg *aliangMCPServerEntry, targetEndpoint string) bool {
	if reg == nil || !reg.enabled() || !openVikingRegistryEntryOurs(reg, targetEndpoint) {
		return false
	}
	return strings.TrimSpace(reg.URL) == strings.TrimSpace(targetEndpoint)
}

// ---------------------------------------------------------------------------
// wiring_state 推导
// ---------------------------------------------------------------------------

// openVikingWiringSnapshot 推导输入(spec §5.2):注册表现状每次实时读。
type openVikingWiringSnapshot struct {
	enabled       bool
	regExists     bool
	regEnabled    bool
	regOurs       bool
	regAligned    bool
	result        openVikingAttemptResult
	byoSurface    string
	lastAttemptAt string
	lastOKAt      string
	lastError     string
}

// openVikingTargetEndpoint 目标端点(spec §3):最近一次成功拿到的端点,没有则取
// 配置端点。
func openVikingTargetEndpoint(cfg *config.Config, lastEndpoint string) string {
	if ep := strings.TrimSpace(lastEndpoint); ep != "" {
		return ep
	}
	return cfg.EffectiveOpenVikingEndpoint()
}

// openVikingLoadWiringSnapshot 组装推导输入:记录取进程内存,注册表条目现读文件。
// 注册表读不出(坏文件)按「条目不存在」处理——读不出就无法证明对齐。
func openVikingLoadWiringSnapshot(home string) openVikingWiringSnapshot {
	cfg := config.GetGlobalConfig()
	rec := openVikingRecordLoad()
	snap := openVikingWiringSnapshot{
		enabled:       cfg.EffectiveOpenVikingEnabled(),
		result:        rec.result,
		byoSurface:    rec.byoSurface,
		lastAttemptAt: rec.lastAttemptAt,
		lastOKAt:      rec.lastOKAt,
		lastError:     rec.lastError,
	}
	target := openVikingTargetEndpoint(cfg, rec.lastEndpoint)
	reg, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), openVikingManagedServerName)
	if err != nil || !existed {
		return snap
	}
	snap.regExists = true
	snap.regEnabled = reg.enabled()
	snap.regOurs = openVikingRegistryEntryOurs(reg, target)
	snap.regAligned = openVikingRegistryAligned(reg, target)
	return snap
}

// deriveOpenVikingWiringState §5.2 判定表(按序,首个命中)——纯函数,可单测:
//
//	1 未启用                                   → off
//	2 byo_surface 非空且注册表未对齐              → byo
//	3 注册表未对齐:从未尝试 → idle,否则 → failed
//	4 注册表已对齐且最近一次尝试为 partial        → partial
//	5 注册表已对齐                              → ok
//
// 注册表未对齐时永远不会是 ok / partial;已对齐时即使最近一次尝试失败(例如重刷
// key 时 credential 端点不可达)状态仍是 ok,last_error 作为提示显示。
func deriveOpenVikingWiringState(s openVikingWiringSnapshot) string {
	switch {
	case !s.enabled:
		return openVikingWiringOff
	case s.byoSurface != "" && !s.regAligned:
		return openVikingWiringBYO
	case !s.regAligned:
		if s.lastAttemptAt == "" {
			return openVikingWiringIdle
		}
		return openVikingWiringFailed
	case s.result == openVikingResultPartial:
		return openVikingWiringPartial
	default:
		return openVikingWiringOK
	}
}

// ---------------------------------------------------------------------------
// capture 计数(spec §5.2:进程生命周期内的真受理/失败/未产出)
// ---------------------------------------------------------------------------

// capture 分类三种:accepted / failed / unproductive(空 = 尚无)。
const (
	openVikingCaptureAccepted     = "accepted"
	openVikingCaptureFailed       = "failed"
	openVikingCaptureUnproductive = "unproductive"
)

type openVikingCaptureStats struct {
	ok           int64
	failed       int64
	unproductive int64
	lastAt       string
	lastError    string
	lastOutcome  string
}

var (
	openVikingCaptureMu  sync.Mutex
	openVikingCaptureRec openVikingCaptureStats
)

// openVikingCaptureStatsSnapshot 读计数快照(值拷贝)。
func openVikingCaptureStatsSnapshot() openVikingCaptureStats {
	openVikingCaptureMu.Lock()
	defer openVikingCaptureMu.Unlock()
	return openVikingCaptureRec
}

// ---------------------------------------------------------------------------
// status 契约
// ---------------------------------------------------------------------------

// OpenVikingStatus 仪表盘卡读点(spec §5.2)。既有字段(enabled … byo_detected)
// 只增不改;新增字段如下。计数与时间只存进程内存,重启归零。
type OpenVikingStatus struct {
	Enabled      bool   `json:"enabled"`
	Mode         string `json:"mode"`
	Endpoint     string `json:"endpoint"`
	Registered   bool   `json:"registered"`
	ProbeHealthy bool   `json:"probe_healthy"`
	ProbeFails   int32  `json:"probe_fails"`
	ByoDetected  bool   `json:"byo_detected"`

	WiringState           string `json:"wiring_state"`
	ByoSurface            string `json:"byo_surface"`
	LastAttemptAt         string `json:"last_attempt_at"`
	LastOKAt              string `json:"last_ok_at"`
	LastError             string `json:"last_error"`
	MemoryEnabled         bool   `json:"memory_enabled"`
	CapturePausedByMemory bool   `json:"capture_paused_by_memory"`
	CaptureOK             int64  `json:"capture_ok"`
	CaptureFailed         int64  `json:"capture_failed"`
	CaptureUnproductive   int64  `json:"capture_unproductive"`
	CaptureLastAt         string `json:"capture_last_at"`
	CaptureLastError      string `json:"capture_last_error"`
	CaptureLastOutcome    string `json:"capture_last_outcome"`
}

// OpenVikingStatus 组装卡读点(只读,不加锁;注册表读与写路径的容差同 peer 家族)。
func (s *AgentService) OpenVikingStatus() OpenVikingStatus {
	return openVikingBuildStatus(mcpRegistryHome())
}

// openVikingBuildStatus status 组装本体(home 注入)。wiring_state 每次由注册表
// 现状 + 尝试记录现推;codex 与 claude 的对齐度取最近一次尝试的记录,不在这里
// 解析 ~/.claude.json。
func openVikingBuildStatus(home string) OpenVikingStatus {
	cfg := config.GetGlobalConfig()
	snap := openVikingLoadWiringSnapshot(home)
	cap := openVikingCaptureStatsSnapshot()
	memoryEnabled := agentCoreMemoryEnabledFn()
	st := OpenVikingStatus{
		Enabled:               snap.enabled,
		Mode:                  cfg.EffectiveOpenVikingMode(),
		Endpoint:              cfg.EffectiveOpenVikingEndpoint(),
		Registered:            snap.regExists && snap.regEnabled,
		ProbeHealthy:          OpenVikingProbeHealthy(),
		ProbeFails:            OpenVikingProbeConsecutiveFails(),
		ByoDetected:           openVikingByoDetected.Load(),
		WiringState:           deriveOpenVikingWiringState(snap),
		ByoSurface:            snap.byoSurface,
		LastAttemptAt:         snap.lastAttemptAt,
		LastOKAt:              snap.lastOKAt,
		LastError:             snap.lastError,
		MemoryEnabled:         memoryEnabled,
		CapturePausedByMemory: snap.enabled && !memoryEnabled,
		CaptureOK:             cap.ok,
		CaptureFailed:         cap.failed,
		CaptureUnproductive:   cap.unproductive,
		CaptureLastAt:         cap.lastAt,
		CaptureLastError:      cap.lastError,
		CaptureLastOutcome:    cap.lastOutcome,
	}
	// 注册表未对齐而原因为空:给固定提示,卡片不至于只有一个光秃秃的「未接线」。
	if st.WiringState == openVikingWiringFailed && st.LastError == "" {
		st.LastError = openVikingStaleRegistryError
	}
	return st
}

````

- [ ] 2.4 把 `agent_openviking.go` 里的旧 status 实现搬走。删除下面这一整段(HEAD 第 330–358 行):

````go
// OpenVikingStatus 仪表盘卡读点(spec §7.7):配置态+注册态+拨测态一次取齐。
type OpenVikingStatus struct {
	Enabled      bool   `json:"enabled"`
	Mode         string `json:"mode"`
	Endpoint     string `json:"endpoint"`
	Registered   bool   `json:"registered"`
	ProbeHealthy bool   `json:"probe_healthy"`
	ProbeFails   int32  `json:"probe_fails"`
	ByoDetected  bool   `json:"byo_detected"`
}

// OpenVikingStatus 组装卡读点(只读,不加锁;注册表读与写路径的容差同 peer 家族)。
func (s *AgentService) OpenVikingStatus() OpenVikingStatus {
	cfg := config.GetGlobalConfig()
	st := OpenVikingStatus{
		Enabled:      cfg.EffectiveOpenVikingEnabled(),
		Mode:         cfg.EffectiveOpenVikingMode(),
		Endpoint:     cfg.EffectiveOpenVikingEndpoint(),
		ProbeHealthy: OpenVikingProbeHealthy(),
		ProbeFails:   OpenVikingProbeConsecutiveFails(),
		ByoDetected:  openVikingByoDetected.Load(),
	}
	for name, e := range aliangMCPEnabledEntries(mcpRegistryHome()) {
		if name == openVikingManagedServerName && e.enabled() {
			st.Registered = true
		}
	}
	return st
}

````

  原位置只留一行注释:

```go
// OpenVikingStatus 类型与组装本体见 agent_openviking_wiring_state.go(批次 1 spec §5.2)。
```

- [ ] 2.5 跑测试确认通过:

```bash
gofmt -l app/http/services/agent_openviking_wiring_state.go app/http/services/agent_openviking_wiring_state_test.go app/http/services/agent_openviking.go
go test ./app/http/services/ -run 'TestDeriveOpenVikingWiringState|TestOpenVikingLoadWiringSnapshot|TestOpenVikingRegistryEntryOurs|TestOpenVikingStatus|TestOpenVikingResetWiringStateForTest' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|AliangMCP|ClaudeTierMCP' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|AliangMCP|ClaudeTierMCP' -count=1
```

预期:gofmt 无输出;第一个计数 `6`;第二个计数 `66`;最后一行 `ok  	aliang.one/nursorgate/app/http/services	<耗时>`。

- [ ] 2.6 提交检查点。涉及文件:`app/http/services/agent_openviking_wiring_state.go`、`app/http/services/agent_openviking_wiring_state_test.go`、`app/http/services/agent_openviking.go`。拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add app/http/services/agent_openviking_wiring_state.go app/http/services/agent_openviking_wiring_state_test.go app/http/services/agent_openviking.go
git commit -m "$(cat <<'EOF'
新增:OpenViking 接线状态推导与 status 新字段——注册表现状加最近尝试记录,wiring_state 六态

OpenViking 批次 1 spec §5.2:接线状态由纯函数从「注册表现状(每次实时读)+
最近一次尝试记录」推导,off/idle/ok/partial/failed/byo 六态;注册表未对齐时永
远不会是 ok 或 partial,已对齐时即使最近一次尝试失败仍是 ok。status 只增字段:
wiring_state、byo_surface、last_attempt_at、last_ok_at、last_error、memory_enabled、
capture_paused_by_memory 与 capture_* 计数(进程内存,重启归零)。记录里带全局
尝试序号,供自愈循环去重。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 3: 所有权判定纯函数

把 spec §5.5 的归属规则做成不碰文件的纯函数:输入是注册表条目、claude.json 条目(或读取错误)与卡片模式,输出是一张「写计划」。落盘编排(读文件、持锁、写盘)在 Task 4,这里先把规则本身用表驱动用例钉死。

规则要点(逐条对应 spec):
- `bearer(x)` = `Authorization` 头的值,头名不区分大小写、去首尾空白,整串比较。
- claude 条目是本平台的(`oursClaude`)需 bearer 非空且满足 ① `bearer(claude) == bearer(reg)` 或 ② `sha256hex(bearer(claude)) == reg.claude_key_sha256`;与期望条目逐字节相同(`sameClaude`)= 无冲突。
- 托管:注册表外来条目 → BYO(registry),三处都不写;claude 冲突时 `reg` 不存在 → 也不写,`reg` 是本平台 → 注册表与 codex 照写、claude 留提示;读不到 claude 条目时 `reg` 不存在 → 不写任何文件记失败,`reg` 外来 → 记 byo,`reg` 本平台 → 注册表照写、claude 记部分完成。
- 卡片自带:注册表无条件跟随卡片真值;claude 不存在 → 写、相同 → 幂等、ours → 改写、否则不动并置提示。
- 接管:跳过全部 BYO 判定。

**Files:**
- Create:`app/http/services/agent_openviking_ownership.go`
- Test:`app/http/services/agent_openviking_ownership_test.go`(新建;复用 Task 4 之前的既有函数 `claudeEntryEqual`、`openVikingClaudeEntry`)

**步骤:**

- [ ] 3.1 **先写失败测试**。新建 `app/http/services/agent_openviking_ownership_test.go`:

````go
package services

// OpenViking 所有权判定的纯函数单测(批次 1 spec §5.5「归属判定」「非 force 时的
// 规则」、§8「指纹与轮换」的纯函数部分)。

import (
	"errors"
	"testing"

	"aliang.one/nursorgate/processor/config"
)

// openVikingTestReg 测试用注册表条目。
func openVikingTestReg(url, bearer, managedBy, fingerprint string) *aliangMCPServerEntry {
	return &aliangMCPServerEntry{
		Type: "http", URL: url, ManagedBy: managedBy, ClaudeKeySha256: fingerprint,
		Headers: map[string]string{"Authorization": bearer},
	}
}

// openVikingTestClaude 测试用 claude.json 条目(bearer 可空=无 Authorization 头)。
func openVikingTestClaude(url, bearer string) map[string]interface{} {
	e := map[string]interface{}{"type": "http", "url": url}
	if bearer != "" {
		e["headers"] = map[string]interface{}{"Authorization": bearer}
	}
	return e
}

// bearer(x):头名不区分大小写、去首尾空白;非字符串值按空处理;claude 与注册表同口径。
func TestOpenVikingBearerExtraction(t *testing.T) {
	if got := openVikingBearerOfHeaders(map[string]string{"authorization": "  Bearer k1  "}); got != "Bearer k1" {
		t.Fatalf("头名不区分大小写且去空白: %q", got)
	}
	if got := openVikingBearerOfHeaders(map[string]string{"X-Other": "v"}); got != "" {
		t.Fatalf("无 Authorization 头必须是空: %q", got)
	}
	if got := openVikingClaudeBearer(map[string]interface{}{"headers": map[string]interface{}{"AUTHORIZATION": "Bearer c1"}}); got != "Bearer c1" {
		t.Fatalf("claude 条目同口径: %q", got)
	}
	if got := openVikingClaudeBearer(map[string]interface{}{"headers": map[string]interface{}{"Authorization": 42}}); got != "" {
		t.Fatalf("非字符串头值按空: %q", got)
	}
	if got := openVikingClaudeBearer(map[string]interface{}{"type": "http"}); got != "" {
		t.Fatalf("无 headers 必须是空: %q", got)
	}
	if got := openVikingClaudeBearer(nil); got != "" {
		t.Fatalf("nil 条目必须是空: %q", got)
	}
}

// sha256hex 已知向量(与命令行 shasum 对齐)。
func TestOpenVikingSHA256Hex(t *testing.T) {
	if got := openVikingSHA256Hex("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("sha256hex(abc) 不符: %s", got)
	}
}

// oursClaude 的 ①② 两路:① bearer 相等;② 哈希等于指纹;bearer 为空 / reg 不存在 /
// 指纹为空一律不成立。
func TestOpenVikingClaudeOwnedStrict(t *testing.T) {
	reg := openVikingTestReg("https://p.example/mcp", "Bearer new-key", openVikingManagedBy, openVikingSHA256Hex("Bearer old-key"))
	if !openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", "Bearer new-key"), reg) {
		t.Fatal("① 注册表与 claude 同 key 必须成立")
	}
	if !openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", "Bearer old-key"), reg) {
		t.Fatal("② claude 还停在旧 key(哈希等于指纹)必须成立")
	}
	if openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", "Bearer other"), reg) {
		t.Fatal("既不同 key 又不匹配指纹不是本平台的")
	}
	if openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", ""), reg) {
		t.Fatal("bearer 为空不得成立")
	}
	if openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", "Bearer x"), nil) {
		t.Fatal("reg 不存在不得成立")
	}
	noFp := openVikingTestReg("https://p.example/mcp", "Bearer new-key", openVikingManagedBy, "")
	if openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", "Bearer old-key"), noFp) {
		t.Fatal("指纹为空时 ② 不得成立")
	}
}

// 关闭态清理的 claude 归属:①② 两路各一例;不带 Authorization 头的用户条目在
// 对照值为空时绝不被判成本平台的。
func TestOpenVikingClaudeOwnedForCleanup(t *testing.T) {
	ours := openVikingTestReg("https://p.example/mcp", "Bearer k1", openVikingManagedBy, "")
	if !openVikingClaudeOwnedForCleanup(openVikingTestClaude("https://p.example/mcp", "Bearer k1"), ours, "https://p.example/mcp") {
		t.Fatal("① 同 key 必须成立")
	}
	withFp := openVikingTestReg("https://p.example/mcp", "Bearer new", openVikingManagedBy, openVikingSHA256Hex("Bearer old"))
	if !openVikingClaudeOwnedForCleanup(openVikingTestClaude("https://p.example/mcp", "Bearer old"), withFp, "https://p.example/mcp") {
		t.Fatal("② 指纹匹配必须成立")
	}
	// 不带 Authorization 头的用户条目 + 注册表也无对照值:"" == "" 不得成立
	noAuth := openVikingTestReg("https://p.example/mcp", "", openVikingManagedBy, "")
	if openVikingClaudeOwnedForCleanup(openVikingTestClaude("https://mine.example/mcp", ""), noAuth, "https://p.example/mcp") {
		t.Fatal("空 bearer 不得被判成本平台写入")
	}
	// 注册表外来:即使 bearer 相同也不是本平台的归属证据
	foreign := openVikingTestReg("https://mine.example/mcp", "Bearer k1", "", "")
	if openVikingClaudeOwnedForCleanup(openVikingTestClaude("https://mine.example/mcp", "Bearer k1"), foreign, "https://p.example/mcp") {
		t.Fatal("注册表条目非本平台时不得成立")
	}
	if openVikingClaudeOwnedForCleanup(nil, ours, "https://p.example/mcp") {
		t.Fatal("claude 不存在不得成立")
	}
}

// 存量无标记条目的识别:无标记且指向平台入口/目标端点。
func TestOpenVikingRegistryAdoptLegacy(t *testing.T) {
	if !openVikingRegistryAdoptLegacy(openVikingTestReg(config.OpenVikingDefaultEndpoint, "Bearer k", "", ""), "") {
		t.Fatal("无标记指向平台默认入口 = 存量条目")
	}
	if openVikingRegistryAdoptLegacy(openVikingTestReg("https://p.example/mcp", "Bearer k", openVikingManagedBy, ""), "https://p.example/mcp") {
		t.Fatal("带标记的不是存量待认领条目")
	}
	if openVikingRegistryAdoptLegacy(nil, "") {
		t.Fatal("条目不存在")
	}
}

// 规则表逐行(纯函数形态)。
func TestOpenVikingDecideTable(t *testing.T) {
	platform := "https://p.example/mcp"
	desired := openVikingClaudeEntry(platform, "Bearer new")
	readErr := errors.New("parse /x/.claude.json: invalid character")
	cases := []struct {
		name string
		in   openVikingDecideInput
		want openVikingWritePlan
	}{
		// —— 托管 ——
		{"托管/全新(无条目)→ 三处都写", openVikingDecideInput{mode: "managed", desired: desired},
			openVikingWritePlan{writeReg: true, writeClaude: true, fingerprintConfirmed: true}},
		{"托管/reg 外来(stdio 形态)→ BYO(registry),三处都不写", openVikingDecideInput{mode: "managed", desired: desired,
			reg: &aliangMCPServerEntry{Command: "npx"}},
			openVikingWritePlan{byoSurface: openVikingBYORegistry}},
		{"托管/reg 外来且 claude 读不到 → 仍是 BYO(registry)", openVikingDecideInput{mode: "managed", desired: desired,
			reg: openVikingTestReg("https://mine.example/mcp", "Bearer m", "", ""), claudeReadErr: readErr},
			openVikingWritePlan{byoSurface: openVikingBYORegistry}},
		{"托管/只在 claude.json 自建、reg 不存在 → 三处都不写,置 claude 提示", openVikingDecideInput{mode: "managed", desired: desired,
			claude: openVikingTestClaude("https://mine.example/mcp", "Bearer mine")},
			openVikingWritePlan{byoSurface: openVikingBYOClaude}},
		{"托管/claude 读不到且 reg 不存在 → 不写任何文件,记失败", openVikingDecideInput{mode: "managed", desired: desired,
			claudeReadErr: readErr},
			openVikingWritePlan{failed: "x"}},
		{"托管/claude 读不到、reg 是本平台 → 注册表照写,claude 记部分完成", openVikingDecideInput{mode: "managed", desired: desired,
			reg: openVikingTestReg(platform, "Bearer new", openVikingManagedBy, ""), claudeReadErr: readErr},
			openVikingWritePlan{writeReg: true, claudeReadErr: readErr}},
		{"托管/存量设备(reg 本平台 + claude 手工 key)→ claude 不动置提示,注册表照写", openVikingDecideInput{mode: "managed", desired: desired,
			reg:    openVikingTestReg(platform, "Bearer old", openVikingManagedBy, ""),
			claude: openVikingTestClaude("https://mine.example/mcp", "Bearer hand")},
			openVikingWritePlan{writeReg: true, byoSurface: openVikingBYOClaude}},
		{"托管/claude 与期望逐字节相同 → 幂等路径,归属已确认", openVikingDecideInput{mode: "managed", desired: desired,
			claude: openVikingClaudeEntry(platform, "Bearer new")},
			openVikingWritePlan{writeReg: true, writeClaude: true, fingerprintConfirmed: true}},
		{"托管/claude 停在旧 key(②)→ 改写,归属已确认", openVikingDecideInput{mode: "managed", desired: desired,
			reg:    openVikingTestReg(platform, "Bearer new", openVikingManagedBy, openVikingSHA256Hex("Bearer old")),
			claude: openVikingTestClaude(platform, "Bearer old")},
			openVikingWritePlan{writeReg: true, writeClaude: true, fingerprintConfirmed: true}},
		// —— 卡片自带 ——
		{"自带/reg 外来 → 无条件覆盖注册表", openVikingDecideInput{mode: "byo", desired: desired,
			reg: openVikingTestReg("https://mine.example/mcp", "Bearer m", "", "")},
			openVikingWritePlan{writeReg: true, writeClaude: true, fingerprintConfirmed: true}},
		{"自带/claude 用户自有且与卡片不一致 → 不动置提示,注册表照写", openVikingDecideInput{mode: "byo", desired: desired,
			claude: openVikingTestClaude("https://mine.example/mcp", "Bearer mine")},
			openVikingWritePlan{writeReg: true, byoSurface: openVikingBYOClaude}},
		{"自带/claude 读不到 → 注册表照写,claude 记部分完成", openVikingDecideInput{mode: "byo", desired: desired,
			claudeReadErr: readErr},
			openVikingWritePlan{writeReg: true, claudeReadErr: readErr}},
		// —— 接管 ——
		{"接管/claude 用户自有 → 跳过 BYO,三处都写", openVikingDecideInput{mode: "managed", takeOver: true, desired: desired,
			claude: openVikingTestClaude("https://mine.example/mcp", "Bearer mine")},
			openVikingWritePlan{writeReg: true, writeClaude: true}},
		{"接管/reg 外来 → 跳过 BYO(registry)", openVikingDecideInput{mode: "managed", takeOver: true, desired: desired,
			reg: openVikingTestReg("https://mine.example/mcp", "Bearer m", "", "")},
			openVikingWritePlan{writeReg: true, writeClaude: true}},
		{"接管/claude 读不到 → 注册表照写,记部分完成", openVikingDecideInput{mode: "managed", takeOver: true, desired: desired,
			claudeReadErr: readErr},
			openVikingWritePlan{writeReg: true, claudeReadErr: readErr}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := openVikingDecide(tc.in)
			if tc.want.failed != "" {
				if got.failed == "" || got.writeReg || got.writeClaude {
					t.Fatalf("必须不写任何文件并记失败: %+v", got)
				}
				return
			}
			if got.writeReg != tc.want.writeReg || got.writeClaude != tc.want.writeClaude ||
				got.byoSurface != tc.want.byoSurface || got.fingerprintConfirmed != tc.want.fingerprintConfirmed ||
				(got.claudeReadErr == nil) != (tc.want.claudeReadErr == nil) || got.failed != "" {
				t.Fatalf("计划不符:\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

````

- [ ] 3.2 跑一遍确认失败:

```bash
go test ./app/http/services/ -run 'TestOpenVikingBearerExtraction|TestOpenVikingSHA256Hex|TestOpenVikingClaudeOwnedStrict|TestOpenVikingClaudeOwnedForCleanup|TestOpenVikingRegistryAdoptLegacy|TestOpenVikingDecideTable' -count=1
```

预期:`FAIL … [build failed]`,编译错误包含 `undefined: openVikingBearerOfHeaders`、`undefined: openVikingSHA256Hex`、`undefined: openVikingClaudeOwnedStrict`、`undefined: openVikingDecide`、`undefined: openVikingWritePlan` 等。

- [ ] 3.3 **写实现**。新建 `app/http/services/agent_openviking_ownership.go`:

````go
package services

// OpenViking 所有权与 BYO 判定的纯函数部分(批次 1 spec §5.5)。不碰文件:输入是
// 注册表条目、claude.json 条目与卡片模式,输出是一张「写计划」。落盘编排在
// agent_openviking.go(openVikingCommit),那里才读文件、持锁、写盘。
//
// 为什么归属要看标记与指纹而不是 URL 形态:URL 形态分不清「用户手写了一条指向
// 平台入口的条目」与「本平台写的条目」——按形态判是此前误删用户条目的根因。

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"aliang.one/nursorgate/processor/config"
)

// openVikingSHA256Hex sha256hex(v):指纹 = 写进 claude.json 条目的 Authorization
// 头值的 SHA-256。
func openVikingSHA256Hex(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

// openVikingBearerOfHeaders 从头表取 Authorization 头值:头名不区分大小写、去首尾
// 空白;没有则空串。
func openVikingBearerOfHeaders(headers map[string]string) string {
	for k, v := range headers {
		if strings.EqualFold(strings.TrimSpace(k), "Authorization") {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// openVikingRegBearer bearer(reg)。
func openVikingRegBearer(reg *aliangMCPServerEntry) string {
	if reg == nil {
		return ""
	}
	return openVikingBearerOfHeaders(reg.Headers)
}

// openVikingClaudeBearer bearer(claude):claude.json 条目的 headers.Authorization。
func openVikingClaudeBearer(claude map[string]interface{}) string {
	if claude == nil {
		return ""
	}
	headers, _ := claude["headers"].(map[string]interface{})
	for k, v := range headers {
		if strings.EqualFold(strings.TrimSpace(k), "Authorization") {
			s, _ := v.(string)
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// openVikingClaudeOwnedStrict oursClaude 的 ①② 两路(spec §5.5):claude 条目存在、
// bearer 非空,且
//   - ① bearer(claude) == bearer(reg):注册表与 claude 都已写到同一把 key 的稳态;
//   - ② sha256hex(bearer(claude)) == reg.claude_key_sha256:注册表已换新 key、
//     claude 还停在旧 key 的窗口(跨重启成立)。
//
// 与期望条目逐字节相同(sameClaude)不算在这里——它是「无冲突」,由调用方单独判。
func openVikingClaudeOwnedStrict(claude map[string]interface{}, reg *aliangMCPServerEntry) bool {
	if claude == nil || reg == nil {
		return false
	}
	b := openVikingClaudeBearer(claude)
	if b == "" {
		return false
	}
	if rb := openVikingRegBearer(reg); rb != "" && b == rb {
		return true
	}
	return reg.ClaudeKeySha256 != "" && openVikingSHA256Hex(b) == reg.ClaudeKeySha256
}

// openVikingClaudeOwnedForCleanup 关闭态清理用的 claude 归属(spec §5.5 清理伪码):
// reg 存在且 oursReg、bearer(claude) 非空、对照值非空,并且(① 或 ②)。两个子句
// 都带非空条件——不带 Authorization 头的用户条目不能被 "" == "" 误判成本平台的。
func openVikingClaudeOwnedForCleanup(claude map[string]interface{}, reg *aliangMCPServerEntry, targetEndpoint string) bool {
	if !openVikingRegistryEntryOurs(reg, targetEndpoint) {
		return false
	}
	b := openVikingClaudeBearer(claude)
	if b == "" {
		return false
	}
	if rb := openVikingRegBearer(reg); rb != "" && b == rb {
		return true
	}
	return reg.ClaudeKeySha256 != "" && openVikingSHA256Hex(b) == reg.ClaudeKeySha256
}

// openVikingRegistryAdoptLegacy 存量无标记条目是否按本平台处理(改写时打 Info):
// 无标记但 URL 等于平台默认入口或目标端点。
func openVikingRegistryAdoptLegacy(reg *aliangMCPServerEntry, targetEndpoint string) bool {
	return reg != nil && strings.TrimSpace(reg.ManagedBy) == "" && openVikingRegistryEntryOurs(reg, targetEndpoint)
}

// openVikingDecideInput 写计划的输入。
type openVikingDecideInput struct {
	mode           string                 // config.OpenVikingModeManaged | config.OpenVikingModeBYO(卡片模式)
	takeOver       bool                   // 接管:跳过全部 BYO 判定(只有 apply 入口可带)
	reg            *aliangMCPServerEntry  // 注册表当前条目(含已停用);nil = 不存在
	targetEndpoint string                 // 目标端点(oursReg 的无标记兜底要用)
	claude         map[string]interface{} // claude.json 当前条目;nil = 不存在
	claudeReadErr  error                  // 非 nil = 读取或解析失败(此时 claude 不可信)
	desired        map[string]interface{} // 期望的 claude 条目
}

// openVikingWritePlan 一次落盘的写计划(spec §5.5 两张规则表的产物)。
type openVikingWritePlan struct {
	// writeReg 整条替换注册表条目(含归属标记)。
	writeReg bool
	// writeClaude 写 claude 条目。
	writeClaude bool
	// byoSurface:""=无;"registry"=BYO(registry)(三处都不写);"claude"=claude 侧
	// 留给用户的提示态。
	byoSurface string
	// claudeReadErr 非空 = claude 条目读不到:注册表照写,claude 侧记「部分完成」。
	claudeReadErr error
	// fingerprintConfirmed = claude 归属已确认(①② 或与期望逐字节相同):写注册表
	// 时指纹对齐到 sha256hex(bearer(claude));否则保留 reg 既有条目上的指纹现值
	// (reg 不存在则为空)——整条替换的写入口必须显式带上现值,否则一次换 key 撞上
	// claude.json 不可读,指纹就丢了。
	fingerprintConfirmed bool
	// failed 非空 = 不写任何文件、记失败。
	failed string
}

// openVikingDecide 所有权判定(spec §5.5「非 force 时的规则」+ 接管)。纯函数。
//
// 规则速查(mode × reg × claude):
//   - 接管:跳过全部 BYO 判定,三处按当前已保存的卡片配置写。
//   - 卡片自带:注册表与 codex 无条件跟随卡片真值;claude 不存在→写、与期望相同→
//     幂等、ours→改写,否则(用户自有且与卡片不一致)不动并置 claude 提示。
//   - 托管①:reg 存在且非 oursReg → BYO(registry),停下,三处都不写。
//   - 托管②:claude 冲突且 reg 不存在 → 注册表也不写(保住自建用户不被接管);
//     reg 是 oursReg → 注册表与 codex 照写(刷新 key,不是劫持),claude 置提示。
//   - 托管③:其余按真值写(带归属标记)。
//   - 读不到 claude 条目:托管非接管按 reg 分三种(不存在→不写任何文件记失败 /
//     非本平台→byo / 本平台→注册表照写、claude 记部分完成);卡片自带与接管照写
//     注册表,claude 侧记部分完成。
func openVikingDecide(in openVikingDecideInput) openVikingWritePlan {
	regOurs := openVikingRegistryEntryOurs(in.reg, in.targetEndpoint)
	claudeReadable := in.claudeReadErr == nil
	same := claudeReadable && in.claude != nil && claudeEntryEqual(in.claude, in.desired)
	confirmed := same || (claudeReadable && openVikingClaudeOwnedStrict(in.claude, in.reg))

	// 接管:跳过全部 BYO 判定,三处按当前已保存的卡片配置写。
	if in.takeOver {
		return openVikingWritePlan{
			writeReg:             true,
			writeClaude:          claudeReadable,
			claudeReadErr:        in.claudeReadErr,
			fingerprintConfirmed: confirmed,
		}
	}

	if in.mode == config.OpenVikingModeBYO {
		// 卡片自带:注册表与 codex 无条件跟随卡片真值;claude 冲突只留提示,不算失败。
		plan := openVikingWritePlan{writeReg: true}
		switch {
		case !claudeReadable:
			plan.claudeReadErr = in.claudeReadErr
		case in.claude == nil || confirmed:
			plan.writeClaude = true
			plan.fingerprintConfirmed = true
		default:
			plan.byoSurface = openVikingBYOClaude
		}
		return plan
	}

	// 托管 ①:外来注册表条目 = BYO(registry),停下,三处都不写。
	if in.reg != nil && !regOurs {
		return openVikingWritePlan{byoSurface: openVikingBYORegistry}
	}
	if !claudeReadable {
		// 所有权判定阶段读不到 claude 条目:reg 不存在时无法判断用户是否自建,
		// 先写注册表等于静默接管——不写任何文件,记失败。reg 是本平台的(非本平台
		// 的已在上面返回)则注册表与 codex 照写,claude 侧记部分完成。
		if in.reg == nil {
			return openVikingWritePlan{failed: "读取 ~/.claude.json 的 openviking 条目失败,无法判断是否已有自带配置;为避免静默接管,本次未写入任何文件"}
		}
		return openVikingWritePlan{writeReg: true, claudeReadErr: in.claudeReadErr}
	}
	plan := openVikingWritePlan{writeReg: true}
	switch {
	case in.claude == nil || confirmed:
		plan.writeClaude = true
		plan.fingerprintConfirmed = true
	case in.reg == nil:
		// 托管 ②:只在 ~/.claude.json 自建、注册表无条目 → 注册表也不写(保住自建用户不被接管)。
		return openVikingWritePlan{byoSurface: openVikingBYOClaude}
	default:
		// reg 是 oursReg:claude 冲突只拦 claude.json 一处,注册表与 codex 照写(刷新 key)。
		plan.byoSurface = openVikingBYOClaude
	}
	return plan
}

````

- [ ] 3.4 跑测试确认通过:

```bash
gofmt -l app/http/services/agent_openviking_ownership.go app/http/services/agent_openviking_ownership_test.go
go test ./app/http/services/ -run 'TestOpenVikingBearerExtraction|TestOpenVikingSHA256Hex|TestOpenVikingClaudeOwnedStrict|TestOpenVikingClaudeOwnedForCleanup|TestOpenVikingRegistryAdoptLegacy|TestOpenVikingDecideTable' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|AliangMCP|ClaudeTierMCP' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|AliangMCP|ClaudeTierMCP' -count=1
```

预期:gofmt 无输出;第一个计数 `6`;第二个计数 `72`;最后一行 `ok  	aliang.one/nursorgate/app/http/services	<耗时>`。

- [ ] 3.5 提交检查点。涉及文件:`app/http/services/agent_openviking_ownership.go`、`app/http/services/agent_openviking_ownership_test.go`。拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add app/http/services/agent_openviking_ownership.go app/http/services/agent_openviking_ownership_test.go
git commit -m "$(cat <<'EOF'
新增:OpenViking 所有权判定纯函数——oursReg/oursClaude/写计划/清理归属

OpenViking 批次 1 spec §5.5:注册表条目靠归属标记判 oursReg;claude 条目靠
Bearer 指纹判 oursClaude(① 与注册表条目同 key;② 哈希等于注册表条目记录的指纹,
跨重启成立)。openVikingDecide 按卡片模式 × reg × claude 产出写计划,含「读不到
claude 条目」的完整矩阵与接管分支;关闭态清理用的归属判定两个子句都带非空条件,
不带 Authorization 头的用户条目不会被 "" == "" 误删。不碰文件,表驱动单测钉死。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 4: 两段式接线尝试、所有权落盘、指纹、接管与关闭态清理

`agent_openviking.go` 整体重写。一次接线尝试分两段:**准备(不持锁)**——记配置快照、取凭据与目标端点(managed 调 credential 端点,最长 10 秒;两个凭据来源都为空时不发请求);**落盘(持注册表进程内锁)**——复核配置段(变了 = 被取代,放弃本次)→ 所有权判定(Task 3 的 `openVikingDecide`)→ 写注册表 → 写 claude 条目(需要时,成功后推进指纹)→ codex 块同步。结果五种:`ok` / `partial` / `failed` / `byo` / `off`,每次记录结果时全局序号加一。关闭态清理改为「先 claude 后注册表、只删本平台的」。

本任务退役了一批旧符号:`openVikingByoDetected`、`openVikingLooksOurs`、`ensureOpenVikingLocked`、`applyOpenVikingRegistrationLocked`、`applyOpenVikingClaudeEntry`、`cleanupOpenVikingClaude`、`cleanupOpenViking`,以及旧签名的 `fetchOpenVikingCredential(cfg)`。`EnsureOpenVikingMatchesConfig` 与 `EnsureOpenVikingMatchesConfigForTest` 暂时保留为薄封装(boot 与登录挂点还在用),Task 5 替换挂点后删除。

**Files:**
- Modify:`app/http/services/agent_openviking.go` —— **整体替换**为下面的内容(保留文件末尾 purge 段,其中基址已在 Task 0 修正)
- Modify:`app/http/services/agent_openviking_test.go` —— **整体替换**(既有用例改指两段式新入口)
- Create:`app/http/services/agent_openviking_attempt_test.go` —— 两段式 / 所有权 / 指纹 / 清理的文件级用例与测试夹具
- Modify:`app/http/services/agent_openviking_wiring_state.go` —— `openVikingBuildStatus` 里 `ByoDetected:` 一行
- Modify:`app/http/services/agent_integrations.go` —— `openVikingIntegrationsView` 里 `byo :=` 一行
- Modify:`app/http/services/agent_openviking_purge_test.go` —— `TestOpenVikingPurgeGateByoDetectedDoesNotBlock` 的夹具

**步骤:**

- [ ] 4.1 **先写失败测试(一)**。把 `app/http/services/agent_openviking_test.go` 整体替换为:

````go
package services

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"aliang.one/nursorgate/processor/config"
)

func setOpenVikingGlobal(t *testing.T, ov *config.OpenVikingConfig) {
	t.Helper()
	old := config.GetGlobalConfig()
	customer := &config.CustomerConfig{}
	if ov != nil {
		customer.OpenViking = ov
	}
	config.SetGlobalConfig(&config.Config{Customer: customer})
	t.Cleanup(func() { config.SetGlobalConfig(old) })
}

func readOpenVikingClaudeRaw(t *testing.T, home string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func writeOpenVikingClaudeRaw(t *testing.T, home, content string) {
	t.Helper()
	path := filepath.Join(home, ".claude.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func openVikingClaudeEntryFrom(t *testing.T, home string) (map[string]interface{}, bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		MCPServers map[string]map[string]interface{} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	e, ok := root.MCPServers["openviking"]
	return e, ok
}

// 默认开(2026-11-26 产品拍板):enabled 未设=整层开。managed 模式两个凭据来源
// 都为空 → 不发请求、以「managed 铸 key 未就绪」记失败,三处都不落(不静默半
// 接线)。批次 1 起走两段式新入口并显式把凭据置空(磁盘回落最终会读真实会话库,
// 登录过的开发机上不置空就会真发请求)。
func TestOpenVikingEnabledByDefaultManagedSkips(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingGlobal(t, nil)
	h := newOpenVikingHarness(home)
	h.deps.forwardedAuth = func() string { return "" }
	h.deps.diskAuth = func() string { return "" }
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "managed 铸 key 未就绪") {
		t.Fatalf("默认开+managed 未就绪必须返回跳过语义错误: %+v", out)
	}
	if h.fetchCount() != 0 {
		t.Fatalf("无凭据不得发请求: %d", h.fetchCount())
	}
	if _, err := os.Stat(filepath.Join(home, ".aliang", "mcp.json")); !os.IsNotExist(err) {
		t.Fatalf("铸 key 未就绪不得创建注册表文件: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("铸 key 未就绪不得创建 claude.json: %v", err)
	}
}

// 显式 false=整层关:无既有条目 → 三处都不落(清理对齐为幂等 no-op)。
func TestOpenVikingExplicitlyDisabledCreatesNothing(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".aliang", "mcp.json")); !os.IsNotExist(err) {
		t.Fatalf("显式关不得创建注册表文件: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("显式关不得创建 claude.json: %v", err)
	}
}

// 显式关 + 外来 claude 条目(不带 Authorization 头)→ 保留不劫持。
func TestOpenVikingDisabledKeepsForeignClaudeEntry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	foreign := `{"mcpServers":{"openviking":{"type":"http","url":"https://my-own.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`
	writeOpenVikingClaudeRaw(t, home, foreign)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != foreign {
		t.Fatalf("外来条目必须原样保留:\nwant=%s\ngot=%s", foreign, got)
	}
}

// 卡片自带开启:注册表条目(http+Bearer+管理面裁剪+归属标记)、codex 托管块
// (headers inline 透传)、claude 条目三处齐落。
func TestOpenVikingBYORegistersAllThreeSurfaces(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "https://ov.example.com/mcp", "sk-test-123")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	// 注册表:条目形态+exclude_tools+归属标记
	root, _, err := loadAliangMCPRegistryRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	servers, _ := root["servers"].(map[string]interface{})
	raw, err := json.Marshal(servers["openviking"])
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Type         string            `json:"type"`
		URL          string            `json:"url"`
		Headers      map[string]string `json:"headers"`
		ExcludeTools []string          `json:"exclude_tools"`
		ManagedBy    string            `json:"managed_by"`
	}
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Type != "http" || entry.URL != "https://ov.example.com/mcp" ||
		entry.Headers["Authorization"] != "Bearer sk-test-123" {
		t.Fatalf("注册表条目形态不符: %s", raw)
	}
	if len(entry.ExcludeTools) != len(openVikingExcludeTools) {
		t.Fatalf("exclude_tools 管理面裁剪缺失: %v", entry.ExcludeTools)
	}
	if entry.ManagedBy != openVikingManagedBy {
		t.Fatalf("接线写入的条目必须带归属标记: %s", raw)
	}
	// codex 托管块:inline http_headers(§7.6 透传),无子表头形态
	codex, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	ct := string(codex)
	if !strings.Contains(ct, "[mcp_servers.aliang-mcp-openviking]") ||
		!strings.Contains(ct, `http_headers = {"Authorization" = "Bearer sk-test-123"}`) ||
		strings.Contains(ct, "[mcp_servers.aliang-mcp-openviking.http_headers]") {
		t.Fatalf("codex 托管块形态不符: %s", ct)
	}
	// claude 条目
	e, ok := openVikingClaudeEntryFrom(t, home)
	if !ok || e["url"] != "https://ov.example.com/mcp" {
		t.Fatalf("claude 条目缺失或形态不符: %v", e)
	}
}

// 幂等:二次 ensure 不改写任何面。
func TestOpenVikingEnsureIdempotent(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "https://ov.example.com/mcp", "k1")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	claudeBefore := readOpenVikingClaudeRaw(t, home)
	codexBefore, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != claudeBefore {
		t.Fatalf("claude.json 必须幂等:\nbefore=%s\ngot=%s", claudeBefore, got)
	}
	if got, _ := os.ReadFile(filepath.Join(home, ".codex", "config.toml")); !bytes.Equal(codexBefore, got) {
		t.Fatalf("codex config 必须幂等")
	}
}

// 卡片自带态 + claude 既有同名条目内容不同(用户自有)→ 不动并置提示;注册表与
// codex 块仍按真值。
func TestOpenVikingBYOForeignClaudeEntryKept(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	foreign := `{"other":1,"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`
	writeOpenVikingClaudeRaw(t, home, foreign)
	setOpenVikingCard(t, "https://ov.example.com/mcp", "k1")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	e, ok := openVikingClaudeEntryFrom(t, home)
	if !ok || e["url"] != "https://mine.example/mcp" {
		t.Fatalf("BYO claude 条目必须原样保留: %v", e)
	}
	raw, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"other":1`) {
		t.Fatalf("claude.json 其余顶层键必须原样保留: %s", raw)
	}
	// 注册表与 codex 块仍按真值落
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); err != nil {
		t.Fatalf("codex 托管块必须落: %v", err)
	}
	// 新语义:提示态落 byo_surface=claude,结果 ok(不算失败)
	rec := openVikingRecordLoad()
	if rec.byoSurface != openVikingBYOClaude || rec.result != openVikingResultOK || rec.lastError != "" {
		t.Fatalf("卡片自带态用户自有 claude 条目应落提示态: %+v", rec)
	}
}

// 关闭:本平台三面齐拆;外来 claude 条目保留。
func TestOpenVikingDisableRemovesOwnedSurfaces(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "", "k1")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if _, ok := openVikingClaudeEntryFrom(t, home); !ok {
		t.Fatal("前置:开启后 claude 条目应存在")
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if _, ok := openVikingClaudeEntryFrom(t, home); ok {
		t.Fatal("关闭后 claude 条目必须移除")
	}
	// codex 托管块摘除后文件可能残留为空壳(同步器只摘块不删文件),断言内容
	codexRaw, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(codexRaw), "aliang-mcp-openviking") {
		t.Fatalf("关闭后 codex 托管块必须摘除: %s", codexRaw)
	}
	root, _, err := loadAliangMCPRegistryRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	if servers, _ := root["servers"].(map[string]interface{}); len(servers) != 0 {
		t.Fatalf("关闭后注册表必须空: %v", servers)
	}
}

// 关闭 + 外来条目(不带 Authorization 头,对照值为空)→ 绝不被删。
func TestOpenVikingDisableKeepsForeignClaudeEntry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	foreign := `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp"}}}`
	writeOpenVikingClaudeRaw(t, home, foreign)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != foreign {
		t.Fatalf("外来条目必须原样保留:\nwant=%s\ngot=%s", foreign, got)
	}
}

// setOpenVikingManagedWithAgentServer 托管配置(默认端点)+ 指定 agent_server。
func setOpenVikingManagedWithAgentServer(t *testing.T, agentServer string) {
	t.Helper()
	old := config.GetGlobalConfig()
	config.SetGlobalConfig(&config.Config{
		Core:     &config.CoreConfig{AgentServer: agentServer},
		Customer: &config.CustomerConfig{OpenViking: &config.OpenVikingConfig{Enabled: boolPtr(true)}},
	})
	t.Cleanup(func() { config.SetGlobalConfig(old) })
}

// managed 模式:agent_server 未配置 → 诚实报错走跳过语义,三处不落(凭据阶段的
// 错误前缀不变;显式注入哑凭据)。
func TestOpenVikingManagedSkipsWhenEndpointUnset(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManagedWithAgentServer(t, "")
	h := newOpenVikingHarness(home)
	h.deps.fetchCredential = fetchOpenVikingCredential
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "managed 铸 key 未就绪") {
		t.Fatalf("managed 未就绪必须返回跳过语义错误: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("准备失败不得写 claude.json: %v", err)
	}
}

// managed 全链(spec §7.1):铸 key 端点受理 → 三面按签发 key/endpoint 落齐。
// 要求真拨通 httptest 铸 key 端点。
func TestOpenVikingManagedMintsViaCredentialEndpoint(t *testing.T) {
	openVikingIsolated(t)
	var gotAuth atomic.Value
	credSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization"))
		if r.Method != http.MethodPost || r.URL.Path != "/api/agent/openviking/credential" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","endpoint":"https://ov-minted.example/mcp","api_key":"sk-ov-minted"}`))
	}))
	defer credSrv.Close()
	home := t.TempDir()
	setOpenVikingManagedWithAgentServer(t, credSrv.URL)
	h := newOpenVikingHarness(home)
	h.deps.fetchCredential = fetchOpenVikingCredential
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK {
		t.Fatalf("managed 全链必须 ok: %+v", out)
	}
	// 签发 endpoint 覆盖配置缺省(凭据签发方是真值)
	e, ok := openVikingClaudeEntryFrom(t, home)
	if !ok || e["url"] != "https://ov-minted.example/mcp" {
		t.Fatalf("claude 条目应使用签发 endpoint: %v", e)
	}
	root, _, err := loadAliangMCPRegistryRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	servers, _ := root["servers"].(map[string]interface{})
	raw, _ := json.Marshal(servers["openviking"])
	if !strings.Contains(string(raw), "sk-ov-minted") {
		t.Fatalf("注册表应持有签发 key: %s", raw)
	}
	// 设备 JWT 附带契约:注入的哑凭据原样成为 Bearer
	if s, _ := gotAuth.Load().(string); s != "Bearer dummy-token" {
		t.Fatalf("认证头必须来自注入的凭据来源: %q", s)
	}
}

// 2026-12-04 基址缺陷回归钉:credential 调用必须走 AgentBaseURL
// (PhoneServer 面),不得回落 APIBaseURL(官网 Go 后端没有该路由,拨错
// 恒 404——172.16.0.112/LQ 客户机 core log 实锤)。
func TestOpenVikingCredentialDialsAgentServerNotAPIServer(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManagedWithAgentServer(t, "https://agentserver.example.invalid") // 拨不出去=真值在错误信息里
	old := config.GetGlobalConfig()
	next := *old
	next.Core = &config.CoreConfig{
		APIServer:   "https://backend.example.invalid", // 被打到这里=回归
		AgentServer: "https://agentserver.example.invalid",
	}
	config.SetGlobalConfig(&next)
	h := newOpenVikingHarness(home)
	h.deps.fetchCredential = fetchOpenVikingCredential
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed {
		t.Fatalf("不可达端点必须返回跳过语义错误: %+v", out)
	}
	if strings.Contains(out.Err, "backend.example.invalid") {
		t.Fatalf("credential 调用不得拨 api_server(官网后端无此路由): %v", out.Err)
	}
	if !strings.Contains(out.Err, "agentserver.example.invalid") {
		t.Fatalf("credential 调用应拨 agent_server: %v", out.Err)
	}
}

// 生效助手:默认开(2026-11-26 翻转)、显式 false 才关、端点缺省回落、mode
// 归一(未知值按 managed)。
func TestEffectiveOpenVikingHelpers(t *testing.T) {
	var nilCfg *config.Config
	if !nilCfg.EffectiveOpenVikingEnabled() {
		t.Fatal("nil config 必须默认开")
	}
	if ep := nilCfg.EffectiveOpenVikingEndpoint(); ep != config.OpenVikingDefaultEndpoint {
		t.Fatalf("nil config 端点必须回落平台默认: %q", ep)
	}
	setOpenVikingGlobal(t, nil)
	cfg := config.GetGlobalConfig()
	if !cfg.EffectiveOpenVikingEnabled() {
		t.Fatal("Enabled 缺省必须开")
	}
	if ep := cfg.EffectiveOpenVikingEndpoint(); ep != config.OpenVikingDefaultEndpoint {
		t.Fatalf("段缺省端点必须回落平台默认: %q", ep)
	}
	if m := cfg.EffectiveOpenVikingMode(); m != "managed" {
		t.Fatalf("缺省 mode 必须 managed, got %q", m)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	cfg = config.GetGlobalConfig()
	if cfg.EffectiveOpenVikingEnabled() {
		t.Fatal("显式 false 必须关")
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "BYO"})
	cfg = config.GetGlobalConfig()
	if !cfg.EffectiveOpenVikingEnabled() {
		t.Fatal("显式开启必须生效")
	}
	if m := cfg.EffectiveOpenVikingMode(); m != "byo" {
		t.Fatalf("mode 大小写归一失败: %q", m)
	}
	if ep := cfg.EffectiveOpenVikingEndpoint(); ep != config.OpenVikingDefaultEndpoint {
		t.Fatalf("端点缺省回落失败: %q", ep)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "wat", Endpoint: "  https://x/mcp  "})
	cfg = config.GetGlobalConfig()
	if m := cfg.EffectiveOpenVikingMode(); m != "managed" {
		t.Fatalf("未知 mode 必须按 managed: %q", m)
	}
	if ep := cfg.EffectiveOpenVikingEndpoint(); ep != "https://x/mcp" {
		t.Fatalf("端点必须 trim: %q", ep)
	}
}

// deepMerge 专项回归(§11.2-8):patch 只带 openviking.enabled 不丢
// endpoint/api_key/mode 现值(缺键 preserve)。
func TestCustomerDeepMergePreservesOpenVikingFields(t *testing.T) {
	base := map[string]interface{}{
		"openviking": map[string]interface{}{
			"enabled":  false,
			"endpoint": "https://ov.example.com/mcp",
			"mode":     "byo",
			"api_key":  "sk-keep",
		},
	}
	patch := map[string]interface{}{
		"openviking": map[string]interface{}{"enabled": true},
	}
	merged := deepMergeJSONObjects(base, patch)
	ov, _ := merged["openviking"].(map[string]interface{})
	if ov == nil {
		t.Fatal("openviking 段丢失")
	}
	if v, _ := ov["enabled"].(bool); !v {
		t.Fatalf("enabled 应翻真: %v", ov)
	}
	if ov["endpoint"] != "https://ov.example.com/mcp" || ov["api_key"] != "sk-keep" || ov["mode"] != "byo" {
		t.Fatalf("缺键必须 preserve: %v", ov)
	}
}

// BYO 提示态落 byo_surface,status 的 byo_detected 与之一致。
func TestOpenVikingBYOSurfaceFlaggedInStatus(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	useOpenVikingHome(t, home)
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp"}}}`)
	setOpenVikingCard(t, "https://ov.example.com/mcp", "k1")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	rec := openVikingRecordLoad()
	if rec.byoSurface != openVikingBYOClaude {
		t.Fatalf("用户自有 claude 条目必须落 byo_surface=claude: %+v", rec)
	}
	st := openVikingBuildStatus(home)
	if st.ByoDetected != (st.ByoSurface != "") || st.ByoSurface != openVikingBYOClaude {
		t.Fatalf("byo_detected 必须与 byo_surface 一致: %+v", st)
	}
	if st.WiringState != openVikingWiringOK {
		t.Fatalf("提示态(注册表已对齐)的 wiring_state 必须是 ok: %+v", st)
	}
}

// capture 触发门(§7.3「MCP 建连健康」):拨测判死(连败≥阈值)时静默不上传。
func TestOpenVikingCaptureGatedByProbeHealth(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	setOpenVikingRegistryEntry(t, home, srv.URL, nil)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	openVikingProbeFails.Store(int32(openVikingProbeFailMax)) // 判死态
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("拨测判死不得上传, got %d", got)
	}
	openVikingProbeFails.Store(0) // 复位,恢复后应续流
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 1 {
		t.Fatalf("恢复后应续流, got %d", got)
	}
}

````

  要点:四个 managed 用例(`TestOpenVikingEnabledByDefaultManagedSkips`、`TestOpenVikingManagedSkipsWhenEndpointUnset`、`TestOpenVikingCredentialDialsAgentServerNotAPIServer`、`TestOpenVikingManagedMintsViaCredentialEndpoint`)改指两段式新入口 `openVikingAttempt` 并**显式注入哑凭据**;`TestOpenVikingCredentialDialsAgentServerNotAPIServer` 的断言改为错误信息含被拨的 `agentserver.example.invalid`;`TestOpenVikingBYOForeignClaudeEntryKept` 是卡片自带态用例,保留并补 `byo_surface` 断言;原 `TestOpenVikingByoDetectionFlag` 由 `TestOpenVikingBYOSurfaceFlaggedInStatus` 取代。

- [ ] 4.2 **先写失败测试(二)**。新建 `app/http/services/agent_openviking_attempt_test.go`:

````go
package services

// 两段式接线尝试、所有权、指纹与清理的文件级用例(批次 1 spec §5.1/§5.5、§8
// 「两段式尝试」「所有权」「指纹与轮换」「清理」)。全部用 t.TempDir 假家目录。

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aliang.one/nursorgate/processor/config"
)

// openVikingIsolated 全局态隔离:接线记录归零。目标端点(lastEndpoint)与
// byo_surface 都是进程级状态,上一条用例的残留会改变本条用例的归属判定。
func openVikingIsolated(t *testing.T) {
	t.Helper()
	openVikingResetWiringStateForTest()
	t.Cleanup(openVikingResetWiringStateForTest)
}

// setOpenVikingManaged 托管模式配置(平台默认端点)。
func setOpenVikingManaged(t *testing.T) {
	t.Helper()
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true)})
}

// setOpenVikingCard 卡片自带配置。
func setOpenVikingCard(t *testing.T, endpoint, apiKey string) {
	t.Helper()
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", Endpoint: endpoint, APIKey: apiKey})
}

// openVikingHarness 假依赖:哑凭据 + 可编程的 credential 端点 + 日志捕获。
type openVikingHarness struct {
	deps     openVikingWiringDeps
	mu       sync.Mutex
	infos    []string
	warns    []string
	fetches  int
	key      string
	endpoint string
	fetchErr error
	onFetch  func()
}

// newOpenVikingHarness 默认哑凭据(managed 用例显式注入),端点指向假签发方。
func newOpenVikingHarness(home string) *openVikingHarness {
	h := &openVikingHarness{key: "k1", endpoint: "https://minted.example/mcp"}
	h.deps = openVikingWiringDeps{
		forwardedAuth: func() string { return "Bearer dummy-token" },
		diskAuth:      func() string { return "" },
		deviceID:      func() string { return "dev-test" },
		fetchCredential: func(_ *config.Config, _, _ string) (string, string, error) {
			h.mu.Lock()
			h.fetches++
			h.mu.Unlock()
			if h.onFetch != nil {
				h.onFetch()
			}
			return h.key, h.endpoint, h.fetchErr
		},
		registryPath: aliangMCPRegistryPath,
		claudePath:   func(home string) string { return filepath.Join(home, ".claude.json") },
		info:         func(msg string) { h.mu.Lock(); h.infos = append(h.infos, msg); h.mu.Unlock() },
		warn:         func(msg string) { h.mu.Lock(); h.warns = append(h.warns, msg); h.mu.Unlock() },
		now:          time.Now,
	}
	return h
}

func (h *openVikingHarness) fetchCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.fetches
}

func (h *openVikingHarness) infoContaining(sub string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.infos {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

func (h *openVikingHarness) warnContaining(sub string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.warns {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

// ensureOpenVikingOnceForTest 默认依赖下的单次接线(home 注入):failed / partial
// 返回原因,ok / byo / off 返回 nil。
func ensureOpenVikingOnceForTest(home string) error {
	out := openVikingAttempt(home, openVikingDefaultDeps(), false)
	if out.Superseded {
		return nil
	}
	return out.errForCaller()
}

// openVikingRegEntry 读假家目录注册表的 openviking 条目(nil=不存在)。
func openVikingRegEntry(t *testing.T, home string) *aliangMCPServerEntry {
	t.Helper()
	e, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), openVikingManagedServerName)
	if err != nil || !existed {
		return nil
	}
	return e
}

// openVikingClaudeBearerOf 读假家目录 claude.json 条目的 bearer(""=无条目或无头)。
func openVikingClaudeBearerOf(t *testing.T, home string) string {
	t.Helper()
	claude, err := readOpenVikingClaudeEntryAt(filepath.Join(home, ".claude.json"))
	if err != nil || claude == nil {
		return ""
	}
	return openVikingClaudeBearer(claude)
}

// blockClaudePath 把 claude 路径指到读不出的位置(父路径是普通文件 → ENOTDIR)。
// 不靠目录权限:root 无视权限,那样写的用例在容器里会假绿或假红。
func blockClaudePath(h *openVikingHarness, home string) {
	blocker := filepath.Join(home, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		panic(err)
	}
	h.deps.claudePath = func(home string) string { return filepath.Join(home, "blocker", ".claude.json") }
}

func restoreClaudePath(h *openVikingHarness) {
	h.deps.claudePath = func(home string) string { return filepath.Join(home, ".claude.json") }
}

func writeCodexConfigRaw(t *testing.T, home, content string) {
	t.Helper()
	path := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ---------------------------------------------------------------------------
// 两段式:锁、被取代、快速失败
// ---------------------------------------------------------------------------

// credential 调用在注册表锁外:用会阻塞的假端点断言尝试期间未持注册表锁。
func TestOpenVikingAttemptCredentialOutsideRegistryLock(t *testing.T) {
	openVikingIsolated(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"endpoint":"https://minted.example/mcp","api_key":"sk-1"}`))
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(releaseFn) // Cleanup 按 LIFO 执行:先放行 handler,再关 server

	home := t.TempDir()
	setOpenVikingManagedWithAgentServer(t, srv.URL)
	h := newOpenVikingHarness(home)
	h.deps.fetchCredential = fetchOpenVikingCredential
	done := make(chan openVikingAttemptOutcome, 1)
	go func() { done <- openVikingAttempt(home, h.deps, false) }()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("credential 端点没有被调用")
	}
	if !aliangMCPRegistryMu.TryLock() {
		t.Fatal("credential 调用期间不得持注册表锁(自愈循环每次失败尝试会占锁约 10 秒)")
	}
	aliangMCPRegistryMu.Unlock()
	releaseFn()
	select {
	case out := <-done:
		if out.Result != openVikingResultOK {
			t.Fatalf("放行后尝试必须 ok: %+v", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("尝试没有结束")
	}
}

// 准备与落盘之间 OpenViking 配置段变化 → 放弃本次:不计结果、不打日志、不写
// 文件;无关配置段的变化(记忆开关 apply 换了 Config 指针)不算被取代。
func TestOpenVikingAttemptSupersededWhenOpenVikingConfigChanged(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	h.onFetch = func() {
		setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "x", Endpoint: "https://changed.example/mcp"})
	}
	out := openVikingAttempt(home, h.deps, false)
	if !out.Superseded {
		t.Fatalf("配置段已变必须判被取代: %+v", out)
	}
	if _, err := os.Stat(aliangMCPRegistryPath(home)); !os.IsNotExist(err) {
		t.Fatalf("被取代的尝试不得写文件: %v", err)
	}
	if openVikingAttemptSeq.Load() != 0 || openVikingRecordLoad() != (openVikingWiringRecord{}) {
		t.Fatalf("被取代的尝试不计结果: seq=%d rec=%+v", openVikingAttemptSeq.Load(), openVikingRecordLoad())
	}
	if len(h.infos) != 0 || len(h.warns) != 0 {
		t.Fatalf("被取代的尝试不打日志: %v %v", h.infos, h.warns)
	}

	// 无关段变化:同一段 OpenViking 配置换了个 Config 指针 + 记忆开关翻转
	h2 := newOpenVikingHarness(home)
	h2.onFetch = func() {
		old := config.GetGlobalConfig()
		next := *old
		next.Customer = &config.CustomerConfig{
			OpenViking: &config.OpenVikingConfig{Enabled: boolPtr(true)},
			AgentCore:  &config.AgentCoreTuningConfig{MemoryEnabled: boolPtr(false)},
		}
		config.SetGlobalConfig(&next)
	}
	out = openVikingAttempt(home, h2.deps, false)
	if out.Superseded || out.Result != openVikingResultOK {
		t.Fatalf("无关配置段的变化不算被取代: %+v", out)
	}
}

// 两个凭据来源都为空时不发请求直接失败;agent 家目录不可得同样记失败。
func TestOpenVikingAttemptFastFailWithoutCredentialsOrHome(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	h.deps.forwardedAuth = func() string { return "" }
	h.deps.diskAuth = func() string { return "" }
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "managed 铸 key 未就绪:未登录") {
		t.Fatalf("无凭据必须以未登录记失败: %+v", out)
	}
	if h.fetchCount() != 0 {
		t.Fatalf("无凭据不得发请求: %d", h.fetchCount())
	}
	if rec := openVikingRecordLoad(); rec.result != openVikingResultFailed || rec.lastError == "" {
		t.Fatalf("准备失败必须入记录: %+v", rec)
	}

	h2 := newOpenVikingHarness(home)
	out = openVikingAttempt("", h2.deps, false)
	if out.Result != openVikingResultFailed || out.Err != "agent home unavailable" {
		t.Fatalf("家目录不可得必须记失败: %+v", out)
	}
	if h2.fetchCount() != 0 {
		t.Fatalf("家目录不可得不得发请求: %d", h2.fetchCount())
	}
}

// 落盘段写注册表失败 → failed,没有文件被改动(读得到、写不进:注册表条目数到上限)。
func TestOpenVikingAttemptRegistryWriteFailureIsFailed(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	for i := 0; i < aliangMCPServerMaxCount; i++ {
		name := fmt.Sprintf("srv-%02d", i)
		if err := upsertAliangMCPServerForTest(home, name, aliangMCPServerEntry{Command: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "写 MCP 注册表失败") {
		t.Fatalf("写注册表失败必须 failed: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("写注册表失败后不得继续写 claude.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("写注册表失败后不得继续写 codex 块: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 所有权判定阶段读不到 claude 条目:模式 × reg 矩阵
// ---------------------------------------------------------------------------

func TestOpenVikingAttemptClaudeUnreadableMatrix(t *testing.T) {
	seedReg := func(t *testing.T, home string, e aliangMCPServerEntry) {
		t.Helper()
		if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, e); err != nil {
			t.Fatal(err)
		}
	}
	oursReg := func() aliangMCPServerEntry {
		return aliangMCPServerEntry{
			Type: "http", URL: "https://minted.example/mcp", ManagedBy: openVikingManagedBy,
			Headers: map[string]string{"Authorization": "Bearer k0"},
		}
	}
	foreignReg := func() aliangMCPServerEntry {
		return aliangMCPServerEntry{Type: "http", URL: "https://mine.example/mcp"}
	}
	cases := []struct {
		name      string
		setup     func(t *testing.T, home string, h *openVikingHarness)
		takeOver  bool
		wantRes   openVikingAttemptResult
		wantReg   string // ""=注册表不得存在;"k2"=必须是新 key
		wantBYO   string
		wantClaud string // 期望 Err 含该子串
	}{
		{"托管/非接管/reg 不存在 → 不写任何文件、记失败", func(t *testing.T, home string, h *openVikingHarness) {
			setOpenVikingManaged(t)
		}, false, openVikingResultFailed, "", "", "未写入任何文件"},
		{"托管/非接管/reg 外来 → 记 byo", func(t *testing.T, home string, h *openVikingHarness) {
			setOpenVikingManaged(t)
			seedReg(t, home, foreignReg())
		}, false, openVikingResultBYO, "mine", openVikingBYORegistry, ""},
		{"托管/非接管/reg 是本平台 → 注册表照写(新 key)、claude 记部分完成、byo_surface 为空", func(t *testing.T, home string, h *openVikingHarness) {
			setOpenVikingManaged(t)
			seedReg(t, home, oursReg())
		}, false, openVikingResultPartial, "k2", "", "claude 条目未能处理"},
		{"卡片自带 → 注册表照写、claude 记部分完成", func(t *testing.T, home string, h *openVikingHarness) {
			setOpenVikingCard(t, "https://card.example/mcp", "ck")
		}, false, openVikingResultPartial, "ck", "", "claude 条目未能处理"},
		{"接管 → 注册表照写、claude 记部分完成", func(t *testing.T, home string, h *openVikingHarness) {
			setOpenVikingManaged(t)
		}, true, openVikingResultPartial, "k2", "", "claude 条目未能处理"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			openVikingIsolated(t)
			home := t.TempDir()
			h := newOpenVikingHarness(home)
			h.key = "k2"
			tc.setup(t, home, h)
			blockClaudePath(h, home)
			out := openVikingAttempt(home, h.deps, tc.takeOver)
			if out.Result != tc.wantRes || out.ByoSurface != tc.wantBYO {
				t.Fatalf("结果不符: %+v (want %s/%q)", out, tc.wantRes, tc.wantBYO)
			}
			if tc.wantClaud != "" && !strings.Contains(out.Err, tc.wantClaud) {
				t.Fatalf("原因应含 %q: %q", tc.wantClaud, out.Err)
			}
			reg := openVikingRegEntry(t, home)
			switch tc.wantReg {
			case "":
				if reg != nil {
					t.Fatalf("不得写注册表: %+v", reg)
				}
				if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); !os.IsNotExist(err) {
					t.Fatalf("不得写 codex 块: %v", err)
				}
			case "k2", "ck":
				if reg == nil || openVikingRegBearer(reg) != "Bearer "+tc.wantReg || reg.ManagedBy != openVikingManagedBy {
					t.Fatalf("注册表必须已按新 key 写入: %+v", reg)
				}
			default:
				if reg == nil || reg.URL != "https://mine.example/mcp" {
					t.Fatalf("外来注册表条目必须原样保留: %+v", reg)
				}
			}
			if tc.wantRes == openVikingResultFailed && out.Err != "" {
				if rec := openVikingRecordLoad(); rec.lastError != out.Err {
					t.Fatalf("失败原因必须入记录: %+v", rec)
				}
			}
		})
	}
}

// claude.json 不可解析与读不到同款:托管非接管且 reg 不存在 → 不写任何文件。
func TestOpenVikingAttemptClaudeUnparseableIsFailed(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":`)
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "未写入任何文件") {
		t.Fatalf("claude.json 不可解析且 reg 不存在必须 failed: %+v", out)
	}
	if openVikingRegEntry(t, home) != nil {
		t.Fatal("不得写注册表")
	}
}

// ---------------------------------------------------------------------------
// 注册表已处理之后的失败:不回滚注册表,记部分完成,codex 照常同步
// ---------------------------------------------------------------------------

// claude 条目写失败:注册表已落新 key 与归属标记,codex 块照常同步,结果 partial。
func TestOpenVikingAttemptClaudeWriteFailurePartialNoRollback(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	h.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error {
		return errors.New("disk full")
	}
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultPartial || !strings.Contains(out.Err, "claude 条目写入失败(disk full)") {
		t.Fatalf("claude 写失败必须 partial 并带原因: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || openVikingRegBearer(reg) != "Bearer k1" || reg.ManagedBy != openVikingManagedBy {
		t.Fatalf("claude 写失败不得回滚注册表: %+v", reg)
	}
	codexRaw, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil || !strings.Contains(string(codexRaw), "aliang-mcp-openviking") {
		t.Fatalf("claude 写失败后 codex 块照常同步: %v %s", err, codexRaw)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("写失败的 claude.json 不得出现: %v", err)
	}
}

// codex 块同步失败:注册表与 claude 已写,不回滚,结果 partial 带原因。
func TestOpenVikingAttemptCodexFailurePartialNoRollback(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeCodexConfigRaw(t, home, "[mcp_servers.\"aliang-mcp-openviking\"]\ncommand = \"old\"\n") // 非规范表头 → 同步器拒写
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultPartial || !strings.Contains(out.Err, "codex 块同步失败") {
		t.Fatalf("codex 失败必须 partial 并带原因: %+v", out)
	}
	if reg := openVikingRegEntry(t, home); reg == nil || openVikingRegBearer(reg) != "Bearer k1" {
		t.Fatalf("codex 失败不得回滚注册表: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k1" {
		t.Fatalf("codex 失败不得回滚 claude 条目: %q", got)
	}
}

// ---------------------------------------------------------------------------
// 指纹维护
// ---------------------------------------------------------------------------

// 首次创建 claude 条目后指纹即等于所写 key 的哈希;换 key 时 claude 更新、指纹跟进。
func TestOpenVikingFingerprintFirstCreateAndRotation(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("首次接线必须 ok: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("首次创建 claude 条目后指纹必须等于所写 key 的哈希: %+v", reg)
	}
	h.key = "k2"
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("换 key 必须 ok: %+v", out)
	}
	reg = openVikingRegEntry(t, home)
	if openVikingRegBearer(reg) != "Bearer k2" || openVikingClaudeBearerOf(t, home) != "Bearer k2" {
		t.Fatalf("key 轮换后注册表与 claude 都必须是新 key")
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k2") {
		t.Fatalf("claude 写成功后指纹必须推进: %s", reg.ClaudeKeySha256)
	}
}

// 换 key 时写注册表不推进指纹,claude 写成功后才推进:claude 写失败一次 → 注册表
// 已是新 key、指纹仍是旧 key 的哈希、claude 还是旧 key → 恢复后的下次尝试 ② 成立
// 并改写 claude。
func TestOpenVikingFingerprintNotAdvancedWhenClaudeWriteFails(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:首次接线必须 ok: %+v", out)
	}
	h.key = "k2"
	h.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error { return errors.New("disk full") }
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultPartial {
		t.Fatalf("claude 写失败必须 partial: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if openVikingRegBearer(reg) != "Bearer k2" || reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("写注册表不推进指纹: reg=%+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k1" {
		t.Fatalf("claude 应仍是旧 key: %q", got)
	}
	h.deps.writeClaudeEntryFn = nil
	out = openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK {
		t.Fatalf("恢复后 ② 成立应改写 claude 并转 ok: %+v", out)
	}
	reg = openVikingRegEntry(t, home)
	if openVikingClaudeBearerOf(t, home) != "Bearer k2" || reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k2") {
		t.Fatalf("恢复后 claude 必须改写、指纹必须推进: claude=%q reg=%+v", openVikingClaudeBearerOf(t, home), reg)
	}
}

// 推进指纹的第二次小写失败 → partial;下一次尝试 ① 成立,把指纹补正后转 ok;
// 之后再换 key 加 claude 写失败一次,仍能改写 claude(陈旧指纹已被纠正)。
func TestOpenVikingFingerprintAdvanceFailureThenCorrected(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:首次接线必须 ok: %+v", out)
	}
	h.key = "k2"
	h.deps.advanceFingerprintFn = func(string, string) error { return errors.New("registry locked") }
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultPartial || !strings.Contains(out.Err, "指纹推进失败(registry locked)") {
		t.Fatalf("推进失败必须 partial 并带原因: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if openVikingRegBearer(reg) != "Bearer k2" || openVikingClaudeBearerOf(t, home) != "Bearer k2" {
		t.Fatalf("推进失败不回滚 claude 与注册表: reg=%+v", reg)
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("推进失败后指纹仍是旧值(陈旧指纹): %s", reg.ClaudeKeySha256)
	}
	h.deps.advanceFingerprintFn = nil
	if out = openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("陈旧指纹纠正后必须 ok: %+v", out)
	}
	reg = openVikingRegEntry(t, home)
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k2") {
		t.Fatalf("① 成立时指纹必须被对齐: %s", reg.ClaudeKeySha256)
	}
	// 再换 k3,claude 写失败一次:② 靠刚纠正的指纹认出 claude 条目
	h.key = "k3"
	h.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error { return errors.New("disk full") }
	if out = openVikingAttempt(home, h.deps, false); out.Result != openVikingResultPartial {
		t.Fatalf("claude 写失败必须 partial: %+v", out)
	}
	h.deps.writeClaudeEntryFn = nil
	if out = openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("仍能改写 claude: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k3" {
		t.Fatalf("claude 必须改写到 k3: %q", got)
	}
}

// 归属未确认时保留指纹:换 key 时 claude.json 不可读 → 注册表换新 key 且指纹
// 仍是旧 key 的哈希 → 恢复可读后的下次尝试 ② 成立并改写 claude。
func TestOpenVikingFingerprintPreservedWhenClaudeUnconfirmed(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:首次接线必须 ok: %+v", out)
	}
	h.key = "k2"
	blockClaudePath(h, home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultPartial {
		t.Fatalf("claude 不可读必须 partial: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if openVikingRegBearer(reg) != "Bearer k2" || reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("归属未确认时注册表换新 key 且指纹保留现值: %+v", reg)
	}
	restoreClaudePath(h)
	out = openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || openVikingClaudeBearerOf(t, home) != "Bearer k2" {
		t.Fatalf("恢复可读后 ② 成立并改写 claude: %+v claude=%q", out, openVikingClaudeBearerOf(t, home))
	}
}

// 跨重启的轮换自愈:claude 条目由上一进程写入 + 换 key + claude 写失败一次 →
// 模拟重启后的下次尝试仍改写 claude,随后关闭态清理能删除(①)。
func TestOpenVikingRotationSurvivesRestart(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:上一进程接线必须 ok: %+v", out)
	}
	// 模拟重启:进程内存归零,磁盘文件还在
	openVikingResetWiringStateForTest()
	h = newOpenVikingHarness(home)
	h.key = "k2"
	h.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error { return errors.New("disk full") }
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultPartial {
		t.Fatalf("重启后换 key + claude 写失败必须 partial: %+v", out)
	}
	h.deps.writeClaudeEntryFn = nil
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("重启后的下次尝试仍须改写 claude: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k2" {
		t.Fatalf("claude 必须改写到 k2: %q", got)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOff {
		t.Fatalf("关闭清理必须 off: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "" {
		t.Fatalf("关闭态清理必须能删除 claude 条目: %q", got)
	}
	if openVikingRegEntry(t, home) != nil {
		t.Fatal("关闭态清理必须删除注册表条目")
	}
}

// 接管:改写用户自有的 claude 条目后同样推进指纹,byo_surface 清空。
func TestOpenVikingTakeOverAdvancesFingerprint(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultBYO || out.ByoSurface != openVikingBYOClaude {
		t.Fatalf("前置:非接管应落 BYO(claude): %+v", out)
	}
	if h.infoContaining("已按接管意图") {
		t.Fatal("普通尝试不得打接管日志")
	}
	out := openVikingAttempt(home, h.deps, true)
	if out.Result != openVikingResultOK || out.ByoSurface != "" {
		t.Fatalf("接管必须 ok 且清空 byo_surface: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k1" || openVikingRegBearer(reg) != "Bearer k1" {
		t.Fatalf("接管必须三处改写: claude=%q reg=%+v", got, reg)
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("接管改写后指纹必须推进: %s", reg.ClaudeKeySha256)
	}
	if !h.infoContaining("已按接管意图") {
		t.Fatalf("接管必须留痕: %v", h.infos)
	}
	if rec := openVikingRecordLoad(); rec.byoSurface != "" {
		t.Fatalf("接管后记录的 byo_surface 必须为空: %+v", rec)
	}
}

// ---------------------------------------------------------------------------
// 所有权(托管态)
// ---------------------------------------------------------------------------

// 默认托管态下的自建用户不被劫持:只在 ~/.claude.json 配了 OpenViking、注册表
// 无条目 → byo_surface=claude 且三处都不动。
func TestOpenVikingManagedClaudeOnlySelfHostedIsBYO(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	foreign := `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`
	writeOpenVikingClaudeRaw(t, home, foreign)
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultBYO || out.ByoSurface != openVikingBYOClaude {
		t.Fatalf("只在 claude.json 自建 → BYO(claude): %+v", out)
	}
	if openVikingRegEntry(t, home) != nil {
		t.Fatal("注册表不得被接管")
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("codex 块不得落: %v", err)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != foreign {
		t.Fatalf("claude 条目必须原样保留:\nwant=%s\ngot=%s", foreign, got)
	}
	if rec := openVikingRecordLoad(); rec.lastError != "" || rec.lastOKAt != "" || rec.lastAttemptAt == "" {
		t.Fatalf("BYO 命中不算失败:更新 last_attempt_at、清空 last_error、不更新 last_ok_at: %+v", rec)
	}
}

// 存量设备形态(注册表平台形态无标记 + claude 手工 key):claude 不动,注册表与
// codex 照写并补归属标记(打 Info),结果 ok 带提示态;key 轮换后注册表跟随刷新。
func TestOpenVikingManagedLegacyDeviceKeepsClaudeRewritesRegistry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://my.example/mcp","headers":{"Authorization":"Bearer handwritten"}}}}`)
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://minted.example/mcp",
		Headers: map[string]string{"Authorization": "Bearer old-platform-key"},
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || out.ByoSurface != openVikingBYOClaude {
		t.Fatalf("存量设备形态应 ok 并带提示态: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || openVikingRegBearer(reg) != "Bearer k1" || reg.ManagedBy != openVikingManagedBy {
		t.Fatalf("注册表必须照写并补标记: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer handwritten" {
		t.Fatalf("claude 手工条目不得改写: %q", got)
	}
	if reg.ClaudeKeySha256 != "" {
		t.Fatalf("claude 归属未确认时指纹保持现值(此处原本为空): %q", reg.ClaudeKeySha256)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); err != nil {
		t.Fatalf("codex 块必须照写: %v", err)
	}
	if !h.infoContaining("无归属标记") {
		t.Fatalf("存量条目补标记必须打 Info: %v", h.infos)
	}
	// key 轮换:注册表跟随刷新,claude 仍不动
	h.key = "k2"
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("轮换必须 ok: %+v", out)
	}
	if reg := openVikingRegEntry(t, home); openVikingRegBearer(reg) != "Bearer k2" {
		t.Fatalf("轮换后注册表必须是新 key: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer handwritten" {
		t.Fatalf("轮换不得改写 claude 手工条目: %q", got)
	}
}

// 注册表外来条目(http 指向别处 / stdio 形态)→ BYO(registry),三处都不写。
func TestOpenVikingManagedForeignRegistryIsBYORegistry(t *testing.T) {
	for name, reg := range map[string]aliangMCPServerEntry{
		"http 指向别处": {Type: "http", URL: "https://mine.example/mcp", Headers: map[string]string{"Authorization": "Bearer mine"}},
		"stdio 形态":  {Command: "npx", Args: []string{"-y", "my-ov"}},
	} {
		t.Run(name, func(t *testing.T) {
			openVikingIsolated(t)
			home := t.TempDir()
			if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, reg); err != nil {
				t.Fatal(err)
			}
			before := readRegistryServerRaw(t, home, openVikingManagedServerName)
			setOpenVikingManaged(t)
			h := newOpenVikingHarness(home)
			out := openVikingAttempt(home, h.deps, false)
			if out.Result != openVikingResultBYO || out.ByoSurface != openVikingBYORegistry {
				t.Fatalf("外来注册表条目 → BYO(registry): %+v", out)
			}
			after := readRegistryServerRaw(t, home, openVikingManagedServerName)
			if fmt.Sprint(before) != fmt.Sprint(after) {
				t.Fatalf("外来条目必须原样保留:\nbefore=%v\nafter=%v", before, after)
			}
			if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
				t.Fatalf("BYO(registry) 不得写 claude.json: %v", err)
			}
		})
	}
}

// 恢复一条被用户在 MCP 注册表页停用的条目(启停后标记丢失,但 URL 仍是平台入口)
// → 按真值恢复并打 Warn。
func TestOpenVikingRestoresDisabledRegistryEntryWithWarn(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	disabled := false
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://minted.example/mcp", Enabled: &disabled,
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK {
		t.Fatalf("停用的平台条目必须恢复: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || !reg.enabled() || reg.ManagedBy != openVikingManagedBy {
		t.Fatalf("条目必须恢复启用并补标记: %+v", reg)
	}
	if !h.warnContaining("已被停用") {
		t.Fatalf("恢复被停用的条目必须打 Warn: %v", h.warns)
	}
}

// ---------------------------------------------------------------------------
// 所有权(卡片自带态)
// ---------------------------------------------------------------------------

// claude 与期望相同 → 幂等(claude.json 字节不变)且注册表照写。
func TestOpenVikingCardBYOSameClaudeIdempotent(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "https://card.example/mcp", "ck")
	writeOpenVikingClaudeRaw(t, home, "{\n  \"mcpServers\": {\n    \"openviking\": {\n      \"type\": \"http\",\n      \"url\": \"https://card.example/mcp\",\n      \"headers\": {\n        \"Authorization\": \"Bearer ck\"\n      }\n    }\n  }\n}")
	before := readOpenVikingClaudeRaw(t, home)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || out.ByoSurface != "" {
		t.Fatalf("claude 与卡片相同必须幂等: %+v", out)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != before {
		t.Fatalf("claude.json 必须逐字节不变:\nbefore=%s\ngot=%s", before, got)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || openVikingRegBearer(reg) != "Bearer ck" || reg.ManagedBy != openVikingManagedBy {
		t.Fatalf("注册表必须照写: %+v", reg)
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer ck") {
		t.Fatalf("与期望逐字节相同 = 归属已确认,指纹对齐: %q", reg.ClaudeKeySha256)
	}
}

// claude 用户自有且与卡片不一致 → 不动并置提示(不算失败),注册表照写。
func TestOpenVikingCardBYOUserClaudeKeptWithHint(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	foreign := `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`
	writeOpenVikingClaudeRaw(t, home, foreign)
	setOpenVikingCard(t, "https://card.example/mcp", "ck")
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || out.ByoSurface != openVikingBYOClaude {
		t.Fatalf("用户自有 claude 不算失败,接线继续: %+v", out)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != foreign {
		t.Fatalf("用户自有 claude 条目必须原样保留:\nwant=%s\ngot=%s", foreign, got)
	}
	if reg := openVikingRegEntry(t, home); reg == nil || openVikingRegBearer(reg) != "Bearer ck" {
		t.Fatalf("注册表必须照写: %+v", reg)
	}
}

// 卡片换 key → 注册表跟随卡片;claude 是本平台的(①)时一并改写。
func TestOpenVikingCardBYOKeyRotationUpdatesRegistry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "https://card.example/mcp", "ck1")
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:首次接线必须 ok: %+v", out)
	}
	setOpenVikingCard(t, "https://card.example/mcp", "ck2")
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("卡片换 key 必须 ok: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if openVikingRegBearer(reg) != "Bearer ck2" || openVikingClaudeBearerOf(t, home) != "Bearer ck2" {
		t.Fatalf("卡片换 key 后注册表跟随、本平台的 claude 条目一并改写: reg=%+v claude=%q", reg, openVikingClaudeBearerOf(t, home))
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer ck2") {
		t.Fatalf("指纹必须推进: %s", reg.ClaudeKeySha256)
	}
}

// 卡片自带切回托管:注册表条目带标记 → oursReg → 按托管真值改写为平台入口;
// claude 条目若是用户自有则留提示。
func TestOpenVikingCardBYOToManagedRewritesRegistry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
	setOpenVikingCard(t, "https://card.example/mcp", "ck")
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:卡片自带接线必须 ok: %+v", out)
	}
	setOpenVikingManaged(t)
	h.key = "platform-key"
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || out.ByoSurface != openVikingBYOClaude {
		t.Fatalf("切回托管必须 ok(claude 用户自有留提示): %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || reg.URL != "https://minted.example/mcp" || openVikingRegBearer(reg) != "Bearer platform-key" {
		t.Fatalf("切回托管后注册表必须改写为平台入口与托管 key: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer mine" {
		t.Fatalf("用户自有 claude 条目留提示不改写: %q", got)
	}
}

// 启停后标记丢失(MCP 页的启停会清零 managed_by)再切回托管:URL 不是平台入口
// → BYO(registry),卡片琥珀「未接管」;点一次接管即恢复。
func TestOpenVikingMarkerLostThenManagedIsBYORegistryUntilTakeOver(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "https://card.example/mcp", "ck")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	disabled := false
	// MCP 页启停:原始条目回传 + enabled=false → managed_by 被清零
	if res := (&AgentService{}).UpsertAliangMCPServer(openVikingManagedServerName, AliangMCPServerRequest{
		Type: "http", URL: "https://card.example/mcp", Headers: map[string]string{"Authorization": "Bearer ck"}, Enabled: &disabled,
	}); res.RegistryErr != "" {
		t.Fatalf("模拟 MCP 页启停失败: %s", res.RegistryErr)
	}
	if res := (&AgentService{}).UpsertAliangMCPServer(openVikingManagedServerName, AliangMCPServerRequest{
		Type: "http", URL: "https://card.example/mcp", Headers: map[string]string{"Authorization": "Bearer ck"},
	}); res.RegistryErr != "" {
		t.Fatalf("模拟 MCP 页启用失败: %s", res.RegistryErr)
	}
	if reg := openVikingRegEntry(t, home); reg == nil || reg.ManagedBy != "" {
		t.Fatalf("前置:启停后标记应已丢失: %+v", reg)
	}

	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	h.key = "platform-key"
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultBYO || out.ByoSurface != openVikingBYORegistry {
		t.Fatalf("标记丢失后切回托管 → BYO(registry): %+v", out)
	}
	if reg := openVikingRegEntry(t, home); openVikingRegBearer(reg) != "Bearer ck" {
		t.Fatalf("BYO(registry) 不得改写注册表: %+v", reg)
	}
	out = openVikingAttempt(home, h.deps, true)
	if out.Result != openVikingResultOK || out.ByoSurface != "" {
		t.Fatalf("接管后恢复: %+v", out)
	}
	if reg := openVikingRegEntry(t, home); reg.URL != "https://minted.example/mcp" || reg.ManagedBy != openVikingManagedBy {
		t.Fatalf("接管必须按托管真值改写并补标记: %+v", reg)
	}
}

// 卡片自带覆盖无标记的外来条目时打 Info。
func TestOpenVikingCardBYOOverwritesForeignRegistryWithInfo(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://mine.example/mcp",
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingCard(t, "https://card.example/mcp", "ck")
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK {
		t.Fatalf("卡片自带必须无条件写: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || reg.URL != "https://card.example/mcp" {
		t.Fatalf("注册表必须跟随卡片真值: %+v", reg)
	}
	if !h.infoContaining("覆盖注册表既有条目") {
		t.Fatalf("覆盖无标记的外来条目必须打 Info: %v", h.infos)
	}
}

// ---------------------------------------------------------------------------
// 关闭态清理
// ---------------------------------------------------------------------------

// 先 claude 后注册表:claude 停在旧 key(只有指纹能证明归属)时仍能被删——若先删
// 注册表,指纹随之丢失,claude 就删不掉了。①② 两路各一例。
func TestOpenVikingCleanupClaudeBeforeRegistry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:首次接线必须 ok: %+v", out)
	}
	// 制造「注册表已换 k2、claude 还停在 k1」:只有 ② 能证明 claude 是本平台的
	h.key = "k2"
	h.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error { return errors.New("disk full") }
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultPartial {
		t.Fatalf("前置:换 key + claude 写失败必须 partial: %+v", out)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	h.deps.writeClaudeEntryFn = nil
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOff {
		t.Fatalf("清理必须 off: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "" {
		t.Fatalf("② 成立的 claude 条目必须被删(先 claude 后注册表): %q", got)
	}
	if openVikingRegEntry(t, home) != nil {
		t.Fatal("oursReg 的注册表条目必须被删")
	}
}

// 只删 oursReg 的注册表条目;外来注册表条目与外来 claude 条目保留并有 Warn 日志。
func TestOpenVikingCleanupKeepsForeignSurfacesWithLogs(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://mine.example/mcp",
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOff {
		t.Fatalf("外来条目保留不算失败: %+v", out)
	}
	if reg := openVikingRegEntry(t, home); reg == nil || reg.URL != "https://mine.example/mcp" {
		t.Fatalf("外来注册表条目必须保留: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer mine" {
		t.Fatalf("外来 claude 条目必须保留: %q", got)
	}
	if !h.warnContaining("非平台接线,已保留") || !h.warnContaining("非本平台写入,已保留") {
		t.Fatalf("保留外来条目必须有 Warn: %v", h.warns)
	}
}

// 注册表条目缺失(指纹随之丢失)而 claude.json 留着本平台写的条目:归属无法证明,
// 保留并 Warn(已知局限,如实可见)。
func TestOpenVikingCleanupRegistryMissingKeepsClaude(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://minted.example/mcp","headers":{"Authorization":"Bearer k1"}}}}`)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOff {
		t.Fatalf("清理必须 off: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k1" {
		t.Fatalf("注册表条目缺失时归属无法证明,claude 条目保留: %q", got)
	}
	if !h.warnContaining("非本平台写入,已保留") {
		t.Fatalf("保留必须有 Warn: %v", h.warns)
	}
}

// 清除 byo_surface;清理出错时 last_error 非空、清理成功时清空。
func TestOpenVikingCleanupClearsBYOAndReportsErrors(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	openVikingRecordAttempt(openVikingResultBYO, openVikingBYOClaude, "", time.Now())
	writeCodexConfigRaw(t, home, "[mcp_servers.\"aliang-mcp-openviking\"]\ncommand = \"old\"\n") // 非规范表头 → codex 同步失败
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "清理未完成") {
		t.Fatalf("清理出错必须 failed: %+v", out)
	}
	rec := openVikingRecordLoad()
	if rec.lastError == "" {
		t.Fatalf("清理出错时 last_error 必须非空: %+v", rec)
	}
	// 修好 codex 配置后重试:幂等清理补齐 → off,last_error 清空,byo_surface 清空
	if err := os.Remove(filepath.Join(home, ".codex", "config.toml")); err != nil {
		t.Fatal(err)
	}
	out = openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOff {
		t.Fatalf("修好后重试必须 off: %+v", out)
	}
	rec = openVikingRecordLoad()
	if rec.lastError != "" || rec.byoSurface != "" || rec.result != openVikingResultOff {
		t.Fatalf("清理成功后 last_error 与 byo_surface 必须清空: %+v", rec)
	}
}

````

  这个文件同时提供后续任务复用的测试夹具:`openVikingIsolated`(全局态复位)、`newOpenVikingHarness`(哑凭据 + 可编程 credential 端点 + 日志捕获的假依赖)、`ensureOpenVikingOnceForTest`(默认依赖下的单次接线)、`blockClaudePath`(把 claude 路径指到读不出的位置——不靠目录权限,root 下权限失效)。

- [ ] 4.3 跑一遍确认失败:

```bash
go test ./app/http/services/ -run 'OpenViking|EffectiveOpenViking|CustomerDeepMergePreservesOpenViking' -count=1
```

预期:`FAIL … [build failed]`,编译错误包含 `undefined: openVikingWiringDeps`、`undefined: openVikingAttempt`、`undefined: openVikingDefaultDeps`、`undefined: openVikingAttemptOutcome`、`undefined: readOpenVikingClaudeEntryAt` 等。

- [ ] 4.4 **写实现(一)**。把 `app/http/services/agent_openviking.go` **整体替换**为下面的内容(文件头注释一并改写,描述旧行为的 `applyOpenVikingClaudeEntry` 注释随函数退役):

````go
package services

// OpenViking 跨设备记忆面接线(批次 1 spec §5.1/§5.5)。
//
// 一次接线尝试分两段:
//   - 准备(不持锁):记配置快照、取凭据与目标端点(managed 调 credential 端点,
//     最长 10 秒)。准备阶段的任何错误都没有动过文件。
//   - 落盘(持注册表进程内锁):复核配置段(变了=被取代,放弃本次)→ 所有权判定
//     → 写注册表 → 写 claude 条目(需要时,成功后推进指纹)→ codex 块同步。
//
// 把 credential 调用移出注册表锁的原因:此前持锁期间做最长 10 秒的 HTTP,自愈循环
// 每次失败尝试都占锁约 10 秒,期间 MCP 注册表页的保存只能排队。
//
// 三处对齐:统一 MCP 注册表条目(http + Bearer + 管理面 excludeTools + 归属标记)、
// ~/.claude.json 顶层 mcpServers 条目、codex 托管块(经注册表同步器)。
//
// 纪律:注册表是 capture 与 AliangCode 工具面的真值——claude 条目或 codex 块写
// 失败都不回滚注册表,记「部分完成」;归属判定阶段读不到 claude 条目而 reg 不
// 存在时不写任何文件(先写注册表等于静默接管)。绝不阻断 boot / 登录 / run。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/config"
)

const (
	// openVikingManagedServerName 注册表与 claude.json 的条目名。非 aliang-
	// 前缀:同套注册表同步器落 codex 托管块时自动冠 aliang-mcp- 前缀。
	openVikingManagedServerName = "openviking"
	// openVikingCredentialTimeout managed 铸 key 端点单次超时;apply 的同步段
	// 最坏耗时=它加本地文件写,须低于 core→runtime 代理的 12 秒。
	openVikingCredentialTimeout = 10 * time.Second
)

// openVikingExcludeTools 管理面裁剪清单(spec §5.9):USER 角色 key 服务端本
// 就调不动 manage 类动作,注册表再裁一层=双保险防误触。privacy_resolve 把
// {{ov_privacy:…}} 占位符解析成真实 API key 或 token,不应暴露给模型。
var openVikingExcludeTools = []string{
	"list_users", "list_groups", "get_acl", "set_acl", "privacy_tree", "privacy_upsert",
	"privacy_resolve",
}

// ---------------------------------------------------------------------------
// 可注入依赖
// ---------------------------------------------------------------------------

// openVikingWiringDeps 一次接线尝试的可注入依赖(spec §5.1「可注入依赖」)。
// 生产用 openVikingDefaultDeps();测试按需替换。做成注入点的原因:磁盘回落最终
// 会读真实会话库(~/.aliang/aliang.data),登录过 agent 的开发机上凭据非空,
// 「无凭据不发请求」的用例在那类机器上无法把两个来源同时置空;managed 路径的
// 用例则要显式注入哑凭据。
type openVikingWiringDeps struct {
	// forwardedAuth 转发凭据槽(user-agent 内存里最新鲜):返回 Authorization
	// 头值,空=无。
	forwardedAuth func() string
	// diskAuth 磁盘态 auth store 回落:返回 Authorization 头值,空=无。
	diskAuth func() string
	// deviceID credential 端点必带的设备身份(X-Aliang-Device-ID)。
	deviceID func() string
	// fetchCredential managed 铸 key 端点调用(测试换桩)。
	fetchCredential func(cfg *config.Config, authHeader, deviceID string) (apiKey, endpoint string, err error)
	// registryPath / claudePath 注册表与 claude.json 的落盘路径(测试指向故障形态)。
	registryPath func(home string) string
	claudePath   func(home string) string
	// writeClaudeEntryFn / advanceFingerprintFn 可选覆盖(nil=生产实现):测试
	// 用来制造「注册表已写之后」的失败形态——目录权限在 root 下失效,靠权限造
	// 不出确定的写失败。
	writeClaudeEntryFn   func(path string, desired map[string]interface{}) error
	advanceFingerprintFn func(regPath, fingerprint string) error
	// info / warn 日志出口(测试捕获,断言「其余保留并有日志」一类契约)。
	info func(msg string)
	warn func(msg string)
	now  func() time.Time
}

// writeClaude 条目写入(默认实现可被 deps 覆盖)。
func (d openVikingWiringDeps) writeClaude(path string, desired map[string]interface{}) error {
	if d.writeClaudeEntryFn != nil {
		return d.writeClaudeEntryFn(path, desired)
	}
	return writeOpenVikingClaudeEntryAt(path, desired)
}

// advanceFingerprint 指纹推进(默认实现可被 deps 覆盖)。
func (d openVikingWiringDeps) advanceFingerprint(regPath, fingerprint string) error {
	if d.advanceFingerprintFn != nil {
		return d.advanceFingerprintFn(regPath, fingerprint)
	}
	return openVikingAdvanceFingerprint(regPath, fingerprint)
}

// openVikingDefaultDeps 生产依赖。
func openVikingDefaultDeps() openVikingWiringDeps {
	return openVikingWiringDeps{
		forwardedAuth: func() string {
			tok := strings.TrimSpace(GetSharedAgentService().UserAccessToken())
			if tok == "" {
				return ""
			}
			return "Bearer " + tok
		},
		diskAuth:        func() string { return strings.TrimSpace(effectiveAgentRegisterAuthHeader("")) },
		deviceID:        func() string { return strings.TrimSpace(GetSharedAgentService().currentDeviceID()) },
		fetchCredential: fetchOpenVikingCredential,
		registryPath:    aliangMCPRegistryPath,
		claudePath:      func(home string) string { return filepath.Join(home, ".claude.json") },
		info:            func(msg string) { logger.Info(msg) },
		warn:            func(msg string) { logger.Warn(msg) },
		now:             time.Now,
	}
}

// ---------------------------------------------------------------------------
// 两段式接线尝试
// ---------------------------------------------------------------------------

// openVikingAttemptOutcome 一次接线尝试的结论。
type openVikingAttemptOutcome struct {
	// Superseded:准备与落盘之间 OpenViking 配置段已变,放弃本次——不计结果、
	// 不打日志(spec §5.1 落盘段第 1 条)。
	Superseded bool
	Result     openVikingAttemptResult
	ByoSurface string
	// Err:结果为 failed / partial 时的原因(不含 api_key)。
	Err string
}

// errForCaller 供旧式 `error` 返回面使用:failed / partial 才是错误。
func (o openVikingAttemptOutcome) errForCaller() error {
	if o.Result == openVikingResultFailed || o.Result == openVikingResultPartial {
		return errors.New(o.Err)
	}
	return nil
}

// openVikingPrepared 准备段产物。
type openVikingPrepared struct {
	// snapshot 准备时刻的 OpenViking 配置段深拷贝(nil=段缺省),落盘段据此复核。
	snapshot *config.OpenVikingConfig
	enabled  bool
	mode     string
	// endpoint 目标端点:managed 取 credential 响应里的(空则配置回落),卡片自带
	// 取卡片配置里的。
	endpoint string
	apiKey   string
}

// openVikingAttempt 一次接线尝试(两段式)。home 为 agent 家目录;takeOver 仅
// apply 入口可带(boot、登录路径永不带)。
func openVikingAttempt(home string, d openVikingWiringDeps, takeOver bool) openVikingAttemptOutcome {
	p, err := openVikingPrepare(home, d)
	if err != nil {
		out := openVikingAttemptOutcome{Result: openVikingResultFailed, Err: err.Error()}
		openVikingRecordAttempt(openVikingResultFailed, "", out.Err, d.now())
		return out
	}
	// 注册表写 API 同款互斥:落盘段是注册表的第三个写入口(HTTP PUT/DELETE/本
	// 接线),读-改-写重叠会丢更新(原子写只防撕裂不防丢失)。credential 调用已在锁外。
	aliangMCPRegistryMu.Lock()
	defer aliangMCPRegistryMu.Unlock()
	if !openVikingConfigUnchanged(p.snapshot) {
		return openVikingAttemptOutcome{Superseded: true}
	}
	if p.enabled {
		// 目标端点=最近一次成功拿到的端点(spec §3):wiring_state 的对齐判定要用。
		// 放在被取代判定之后:被取代的尝试不计结果,端点也不算数。
		openVikingRecordEndpoint(p.endpoint)
	}
	out := openVikingCommit(home, d, p, takeOver)
	openVikingRecordAttempt(out.Result, out.ByoSurface, out.Err, d.now())
	return out
}

// openVikingPrepare 准备段(不持锁)。返回的 error 一律意味着「准备失败,没有
// 文件被改动」。
func openVikingPrepare(home string, d openVikingWiringDeps) (openVikingPrepared, error) {
	cfg := config.GetGlobalConfig()
	p := openVikingPrepared{snapshot: deepCopyOpenVikingConfig(openVikingConfigSection(cfg))}
	if home == "" {
		return p, errors.New("agent home unavailable")
	}
	if !cfg.EffectiveOpenVikingEnabled() {
		return p, nil // 关闭:落盘段走清理
	}
	p.enabled = true
	p.mode = cfg.EffectiveOpenVikingMode()
	p.endpoint = cfg.EffectiveOpenVikingEndpoint()
	switch p.mode {
	case config.OpenVikingModeBYO:
		p.apiKey = strings.TrimSpace(openVikingConfigSection(cfg).APIKey)
		if p.apiKey == "" {
			return p, errors.New("byo 模式 api_key 为空:补齐后重试")
		}
	default:
		// 两个凭据来源都为空时不发请求:未登录的设备每次 boot/登录都会走到这里,
		// 空手拨号只会在服务端留下 401。错误前缀沿用既有口径(测试据此断言)。
		authHeader := strings.TrimSpace(d.forwardedAuth())
		if authHeader == "" {
			authHeader = strings.TrimSpace(d.diskAuth())
		}
		if authHeader == "" {
			return p, errors.New("managed 铸 key 未就绪:未登录,等待登录后重试")
		}
		key, endpoint, err := d.fetchCredential(cfg, authHeader, strings.TrimSpace(d.deviceID()))
		if err != nil {
			return p, fmt.Errorf("managed 铸 key 未就绪:%w", err)
		}
		p.apiKey = key
		p.endpoint = endpoint
	}
	return p, nil
}

// openVikingConfigSection 当前配置的 OpenViking 段(nil 安全)。
func openVikingConfigSection(cfg *config.Config) *config.OpenVikingConfig {
	if cfg == nil || cfg.Customer == nil {
		return nil
	}
	return cfg.Customer.OpenViking
}

// deepCopyOpenVikingConfig 配置段深拷贝(快照不与后续换指针的配置共享内存)。
func deepCopyOpenVikingConfig(ov *config.OpenVikingConfig) *config.OpenVikingConfig {
	if ov == nil {
		return nil
	}
	out := *ov
	if ov.Enabled != nil {
		v := *ov.Enabled
		out.Enabled = &v
	}
	return &out
}

// openVikingConfigUnchanged 落盘段复核:当前配置段与准备段快照深比较。只比
// OpenViking 段——记忆开关 apply 等无关配置段的指针交换不算被取代。
func openVikingConfigUnchanged(snapshot *config.OpenVikingConfig) bool {
	return openVikingConfigEqual(snapshot, openVikingConfigSection(config.GetGlobalConfig()))
}

// openVikingConfigEqual 两段配置是否相同(nil 与零值段等价:全是默认)。
func openVikingConfigEqual(a, b *config.OpenVikingConfig) bool {
	norm := func(ov *config.OpenVikingConfig) config.OpenVikingConfig {
		if ov == nil {
			return config.OpenVikingConfig{}
		}
		return *deepCopyOpenVikingConfig(ov)
	}
	x, y := norm(a), norm(b)
	x.Enabled, y.Enabled = nil, nil
	if x != y { // Enabled 之外都是值类型字符串
		return false
	}
	switch {
	case (a == nil || a.Enabled == nil) && (b == nil || b.Enabled == nil):
		return true
	case a == nil || a.Enabled == nil || b == nil || b.Enabled == nil:
		return false
	}
	return *a.Enabled == *b.Enabled
}

// openVikingCommit 落盘段(调用方必须已持 aliangMCPRegistryMu)。
func openVikingCommit(home string, d openVikingWiringDeps, p openVikingPrepared, takeOver bool) openVikingAttemptOutcome {
	failed := func(msg string) openVikingAttemptOutcome {
		return openVikingAttemptOutcome{Result: openVikingResultFailed, Err: msg}
	}
	if !p.enabled {
		if err := openVikingCleanup(home, d); err != nil {
			return failed("清理未完成: " + err.Error())
		}
		return openVikingAttemptOutcome{Result: openVikingResultOff}
	}

	regPath := d.registryPath(home)
	claudePath := d.claudePath(home)
	reg, _, err := aliangMCPRawEntryAt(regPath, openVikingManagedServerName)
	if err != nil {
		return failed("读取 MCP 注册表失败: " + err.Error())
	}
	claude, claudeErr := readOpenVikingClaudeEntryAt(claudePath)
	desired := openVikingClaudeEntry(p.endpoint, p.apiKey)
	plan := openVikingDecide(openVikingDecideInput{
		mode: p.mode, takeOver: takeOver, reg: reg, targetEndpoint: p.endpoint,
		claude: claude, claudeReadErr: claudeErr, desired: desired,
	})
	if plan.failed != "" {
		return failed(plan.failed + ": " + claudeErr.Error())
	}
	if plan.byoSurface == openVikingBYORegistry {
		d.info(fmt.Sprintf("openviking: 检测到注册表自带条目(url=%s),平台未接管;可在 OpenViking 卡接管", strings.TrimSpace(reg.URL)))
		return openVikingAttemptOutcome{Result: openVikingResultBYO, ByoSurface: openVikingBYORegistry}
	}
	if !plan.writeReg {
		// 托管 + claude 冲突 + 注册表无本平台条目:只在 ~/.claude.json 自建的用户不被接管。
		d.info("openviking: 检测到 ~/.claude.json 自带条目且注册表无本平台条目,平台未接管;可在 OpenViking 卡接管")
		return openVikingAttemptOutcome{Result: openVikingResultBYO, ByoSurface: openVikingBYOClaude}
	}
	openVikingLogAdoptions(d, p, reg, claude, plan, takeOver)

	// 注册表:整条替换。指纹按对齐规则取值——归属已确认就对齐到 bearer(claude)
	// (缺失或不等都写,陈旧指纹最迟在下一次尝试被纠正);归属未获确认(claude 读
	// 不到、判定为外来、不存在)而注册表仍要写时,保留 reg 既有条目上的现值。
	entry := openVikingRegistryEntry(p.endpoint, p.apiKey)
	switch {
	case plan.fingerprintConfirmed:
		entry.ClaudeKeySha256 = openVikingSHA256Hex(openVikingClaudeBearer(claude))
	case reg != nil:
		entry.ClaudeKeySha256 = reg.ClaudeKeySha256
	}
	if err := upsertAliangMCPServerAt(regPath, openVikingManagedServerName, entry); err != nil {
		return failed("写 MCP 注册表失败: " + err.Error())
	}

	// 注册表已处理:之后任何失败都不回滚它,记「部分完成」。BYO 命中不算失败。
	var partial []string
	if plan.claudeReadErr != nil {
		partial = append(partial, "claude 条目未能处理("+plan.claudeReadErr.Error()+")")
	} else if plan.writeClaude {
		if err := d.writeClaude(claudePath, desired); err != nil {
			partial = append(partial, "claude 条目写入失败("+err.Error()+")")
		} else if err := d.advanceFingerprint(regPath, openVikingSHA256Hex("Bearer "+p.apiKey)); err != nil {
			// 指纹未推进:不回滚 claude,codex 照常同步;下一次尝试 ① 成立时补正后转 ok。
			partial = append(partial, "注册表指纹推进失败("+err.Error()+")")
		}
	}
	if err := applyAliangMCPCodexSyncForTest(home); err != nil {
		partial = append(partial, "codex 块同步失败("+err.Error()+")")
	}
	if len(partial) > 0 {
		return openVikingAttemptOutcome{Result: openVikingResultPartial, ByoSurface: plan.byoSurface, Err: strings.Join(partial, "; ")}
	}
	return openVikingAttemptOutcome{Result: openVikingResultOK, ByoSurface: plan.byoSurface}
}

// openVikingLogAdoptions 改写时必须留痕的四种情形(spec §5.5):接管、卡片自带
// 覆盖外来条目、存量无标记条目补标记、手工接线条目被改写为托管 key;外加恢复
// 一条被用户在 MCP 注册表页停用的条目(Warn——想停用请走 OpenViking 卡)。
func openVikingLogAdoptions(d openVikingWiringDeps, p openVikingPrepared, reg *aliangMCPServerEntry, claude map[string]interface{}, plan openVikingWritePlan, takeOver bool) {
	if takeOver {
		d.info("openviking: 已按接管意图改写三处(跳过 BYO 判定)")
	}
	regOurs := openVikingRegistryEntryOurs(reg, p.endpoint)
	if p.mode == config.OpenVikingModeBYO && reg != nil && !regOurs {
		d.info("openviking: 卡片自带模式按卡片真值覆盖注册表既有条目")
	}
	if openVikingRegistryAdoptLegacy(reg, p.endpoint) {
		if plan.writeClaude && openVikingClaudeOwnedStrict(claude, reg) && openVikingClaudeBearer(claude) != "Bearer "+p.apiKey {
			d.info("openviking: 已接管手工条目(注册表与 ~/.claude.json 同一把手工 key):三处改写为平台托管 key")
		} else {
			d.info("openviking: 注册表存量条目无归属标记,按本平台处理,已补归属标记")
		}
	}
	if reg != nil && regOurs && !reg.enabled() {
		d.warn("openviking: 注册表中的 openviking 条目已被停用,按配置恢复(想停用请在 OpenViking 卡选择关闭)")
	}
}

// openVikingAdvanceFingerprint 把注册表条目的指纹推进为所写 key 的哈希——每次
// 成功写入 claude 条目(首次创建、换 key、接管)之后,同一把锁内的第二次小写。
// 推进放在 claude 写成功之后而不是写注册表时:对齐规则取的是当前 claude 条目
// 的哈希,② 靠它认出还停在旧 key 的 claude 条目。
func openVikingAdvanceFingerprint(regPath, fingerprint string) error {
	root, existed, err := loadAliangMCPRegistryRootAt(regPath)
	if err != nil {
		return err
	}
	if !existed {
		return fmt.Errorf("注册表文件不存在")
	}
	servers, _ := root["servers"].(map[string]interface{})
	raw, ok := servers[openVikingManagedServerName].(map[string]interface{})
	if !ok {
		return fmt.Errorf("注册表条目 %s 不存在", openVikingManagedServerName)
	}
	raw["claude_key_sha256"] = fingerprint
	return saveAliangMCPRegistryRootAt(regPath, root)
}

// ---------------------------------------------------------------------------
// 关闭态清理
// ---------------------------------------------------------------------------

// openVikingCleanup 未启用时的清理(spec §5.5 伪码)。先 claude 后注册表——判断
// claude 归属时指纹还在;只删本平台的。任何一步出错都不中断后续步骤:已完成的
// 清理步骤不回滚,重试按幂等清理补齐;返回第一个错误。
func openVikingCleanup(home string, d openVikingWiringDeps) error {
	regPath := d.registryPath(home)
	claudePath := d.claudePath(home)
	var firstErr error
	note := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}

	reg, _, err := aliangMCPRawEntryAt(regPath, openVikingManagedServerName)
	if err != nil {
		note(fmt.Errorf("读取 MCP 注册表失败: %w", err))
	}
	target := openVikingTargetEndpoint(config.GetGlobalConfig(), openVikingRecordLoad().lastEndpoint)
	claude, claudeErr := readOpenVikingClaudeEntryAt(claudePath)
	switch {
	case claudeErr != nil:
		note(fmt.Errorf("读取 claude 条目失败,已保留: %w", claudeErr))
	case claude != nil:
		if openVikingClaudeOwnedForCleanup(claude, reg, target) {
			if _, err := removeOpenVikingClaudeEntryAt(claudePath); err != nil {
				note(fmt.Errorf("移除 claude 条目失败: %w", err))
			} else {
				d.info("openviking: 已移除本平台写入的 ~/.claude.json 条目(未启用)")
			}
		} else {
			// 含 bearer 为空、对照值为空的情形:不带 Authorization 头的用户条目不能被
			// "" == "" 误删。
			d.warn("openviking: ~/.claude.json 的 openviking 条目非本平台写入,已保留")
		}
	}
	if reg != nil {
		if openVikingRegistryEntryOurs(reg, target) {
			if _, err := deleteAliangMCPServerAt(regPath, openVikingManagedServerName); err != nil {
				note(fmt.Errorf("移除注册表条目失败: %w", err))
			} else {
				d.info("openviking: 已移除本平台接线的注册表条目(未启用)")
			}
		} else {
			d.warn("openviking: 注册表中的 openviking 条目非平台接线,已保留")
		}
	}
	// codex 块重算(幂等)
	if err := applyAliangMCPCodexSyncForTest(home); err != nil {
		note(fmt.Errorf("codex 块同步失败: %w", err))
	}
	return firstErr
}

// ---------------------------------------------------------------------------
// 条目形态与 claude.json 读写
// ---------------------------------------------------------------------------

// openVikingRegistryEntry 注册表条目形态:http + Bearer + 管理面裁剪 + 归属标记。
// ExcludeTools 消费侧(agentcore)过滤,claude 载荷剥除。
func openVikingRegistryEntry(endpoint, apiKey string) aliangMCPServerEntry {
	return aliangMCPServerEntry{
		Type:         "http",
		URL:          endpoint,
		Headers:      map[string]string{"Authorization": "Bearer " + apiKey},
		ExcludeTools: append([]string(nil), openVikingExcludeTools...),
		ManagedBy:    openVikingManagedBy,
	}
}

// openVikingClaudeEntry claude.json 条目形态(http 型,与注册表同源)。
func openVikingClaudeEntry(endpoint, apiKey string) map[string]interface{} {
	return map[string]interface{}{
		"type": "http",
		"url":  endpoint,
		"headers": map[string]interface{}{
			"Authorization": "Bearer " + apiKey,
		},
	}
}

// readOpenVikingClaudeRoot 读 ~/.claude.json 整文件(UseNumber 保数字字面量,未知
// 顶层键全量保留供往返)。文件缺失返回 (nil, nil);文档字面 null 归一为空对象。
func readOpenVikingClaudeRoot(path string) (map[string]interface{}, error) {
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		root := map[string]interface{}{}
		if err := dec.Decode(&root); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if root == nil {
			root = map[string]interface{}{}
		}
		return root, nil
	case os.IsNotExist(err):
		return nil, nil
	default:
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
}

// readOpenVikingClaudeEntryAt 读 ~/.claude.json 的 openviking 条目。文件缺失或
// 条目不存在都返回 (nil, nil);读取或解析失败返回 error。
func readOpenVikingClaudeEntryAt(path string) (map[string]interface{}, error) {
	root, err := readOpenVikingClaudeRoot(path)
	if err != nil || root == nil {
		return nil, err
	}
	servers, _ := root["mcpServers"].(map[string]interface{})
	if servers == nil {
		return nil, nil
	}
	m, _ := servers[openVikingManagedServerName].(map[string]interface{})
	return m, nil
}

// writeOpenVikingClaudeEntryAt 写 claude 条目;与现值逐字节相同=幂等跳写。
func writeOpenVikingClaudeEntryAt(path string, desired map[string]interface{}) error {
	root, err := readOpenVikingClaudeRoot(path)
	if err != nil {
		return err
	}
	if root == nil {
		root = map[string]interface{}{}
	}
	servers, _ := root["mcpServers"].(map[string]interface{})
	if servers == nil {
		servers = map[string]interface{}{}
		root["mcpServers"] = servers
	}
	if cur, ok := servers[openVikingManagedServerName]; ok && claudeEntryEqual(cur, desired) {
		return nil // 幂等
	}
	servers[openVikingManagedServerName] = desired
	return writeOpenVikingClaudeConfig(path, root)
}

// removeOpenVikingClaudeEntryAt 移除 claude 条目;返回是否真的移除。
func removeOpenVikingClaudeEntryAt(path string) (bool, error) {
	root, err := readOpenVikingClaudeRoot(path)
	if err != nil || root == nil {
		return false, err
	}
	servers, _ := root["mcpServers"].(map[string]interface{})
	if servers == nil {
		return false, nil
	}
	if _, ok := servers[openVikingManagedServerName]; !ok {
		return false, nil
	}
	delete(servers, openVikingManagedServerName)
	return true, writeOpenVikingClaudeConfig(path, root)
}

// writeOpenVikingClaudeConfig 全量往返原子写(SetEscapeHTML(false) 防转义改写
// 用户字节;内容未变幂等跳写)。
func writeOpenVikingClaudeConfig(path string, root map[string]interface{}) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, buf.Bytes()) {
		return nil // 幂等跳写
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	return writePeerMCPFileAtomic(path, buf.Bytes())
}

// claudeEntryEqual 深比较:统一走 JSON 字节(UseNumber 数字字面量原样保留,
// map 键序由 encoding/json 确定性排序),序列化形态差异不构成差异。
func claudeEntryEqual(a interface{}, b map[string]interface{}) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(ab) == string(bb)
}

// EnsureOpenVikingMatchesConfig 单次接线(agentHome 注入),只 Warn 不阻断。
func EnsureOpenVikingMatchesConfig() {
	if err := EnsureOpenVikingMatchesConfigForTest(agentHome()); err != nil {
		logger.Warn(fmt.Sprintf("openviking: startup heal failed (不阻断 boot,修复后下次启动补齐): %v", err))
	}
}

// EnsureOpenVikingMatchesConfigForTest home 可注入的单次接线;failed / partial
// 返回原因,ok / byo / off 返回 nil。
func EnsureOpenVikingMatchesConfigForTest(home string) error {
	out := openVikingAttempt(home, openVikingDefaultDeps(), false)
	if out.Superseded {
		return nil
	}
	return out.errForCaller()
}

// ApplyOpenVikingNow 显式 apply(spec §6 双通道之「显式 apply 端点」):开关切换
// 后不必等下个 boot,保存即对齐三处。失败原因原样上抛(HTTP 层转 500 透出)。
func (s *AgentService) ApplyOpenVikingNow() error {
	out := openVikingAttempt(agentHome(), openVikingDefaultDeps(), false)
	if out.Superseded {
		return nil
	}
	return out.errForCaller()
}

// ---------------------------------------------------------------------------
// managed 凭据
// ---------------------------------------------------------------------------

// fetchOpenVikingCredential managed 模式凭据获取:POST
// <AgentBaseURL>/api/agent/openviking/credential,携带设备 agent JWT(与
// /api/agent/status 同契约)→ {endpoint, api_key}(spec §7.1 lazy-mint)。
// 基址=AgentBaseURL(2026-12-04 缺陷修复):credential/purge 端点实现在
// PhoneServer(modules/routes/auth.ts,requireAgentIdentity 与 /api/agent/
// status 同族),与 mesh-identity/roster 同一批 agent 面路由;APIBaseURL 是
// 官网 Go 后端,没有这族路由——拨错基址恒 404(客户机 172.16.0.112 实锤:
// core log 「credential endpoint status 404」自 11-29 起每次 boot)。响应
// endpoint 非空时优先(凭据签发方是真值);任何失败都返回 error,由调用
// 方记一次失败,绝不阻断启动。
func fetchOpenVikingCredential(cfg *config.Config, authHeader, deviceID string) (apiKey, endpoint string, err error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.AgentBaseURL()), "/")
	if base == "" {
		return "", "", fmt.Errorf("agent_server 未配置")
	}
	url := base + "/api/agent/openviking/credential"
	client := &http.Client{Timeout: openVikingCredentialTimeout}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, nil)
	if err != nil {
		return "", "", err
	}
	// 凭据与身份头必须与注册路径同源(2026-11-26 默认开翻转对抗评审两个
	// critical 的修复):①转发凭据槽优先(user-agent 内存里最新鲜),回落磁盘态
	// auth store——boot 时刻转发槽尚空(owner 就绪后才推送),只读转发槽=首装/
	// 首登周期铸 key 必 401;②credential 端点走 requireAgentIdentity
	// (requestDeviceId),裸 Authorization 缺 X-Aliang-Device-ID 必 400
	// device_id_required。来源选取在 openVikingPrepare(两个来源都为空时不发请求)。
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	if deviceID != "" {
		req.Header.Set("X-Aliang-Device-ID", deviceID)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("call %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("credential endpoint status %d", resp.StatusCode)
	}
	var body struct {
		Endpoint string `json:"endpoint"`
		APIKey   string `json:"api_key"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", "", fmt.Errorf("decode credential response: %w", err)
	}
	if strings.TrimSpace(body.APIKey) == "" {
		return "", "", fmt.Errorf("credential endpoint returned empty api_key")
	}
	if ep := strings.TrimSpace(body.Endpoint); ep != "" {
		endpoint = ep
	} else {
		endpoint = cfg.EffectiveOpenVikingEndpoint()
	}
	return body.APIKey, endpoint, nil
}

// ---------------------------------------------------------------------------
// 云端记忆全量删除(spec 2026-11-27 数据与隐私 §6.3)。评审修定的门禁语义:
// 仅 BYO 激活态拒绝;关闭态/托管态一律放行——关闭后 OV 注册条目已被 cleanup
// 清除,若按 registered 门禁会把按钮锁死在唯一需要它的时刻。purge 触碰的
// 永远只是平台托管数据,byo_surface 非空(managed 配置但某处留有用户自有条目)
// 不构成拒绝理由。
// ---------------------------------------------------------------------------

// openvikingPurgeTimeout 云端 purge 单次超时。var 非 const:测试注入短超时。
var openvikingPurgeTimeout = 10 * time.Second

// openvikingPurgeRemoteImpl 远端调用注入点(测试换桩)。
var openvikingPurgeRemoteImpl = openvikingPurgeRemote

// OpenVikingPurgeStatusError 携带 HTTP 状态码的 purge 失败(handler 据此用
// common.SendError 直写状态码响应;common.Error 会把 code 经
// ErrorCodeToHTTPStatus 映射,default 分支全落 500,破坏透传契约)。
type OpenVikingPurgeStatusError struct {
	Status int
	Text   string
}

func (e *OpenVikingPurgeStatusError) Error() string { return e.Text }

// OpenVikingPurge 门禁 + 远端调用。
func (s *AgentService) OpenVikingPurge() error {
	cfg := config.GetGlobalConfig()
	if cfg.EffectiveOpenVikingEnabled() && cfg.EffectiveOpenVikingMode() == config.OpenVikingModeBYO {
		return &OpenVikingPurgeStatusError{Status: http.StatusBadRequest, Text: "byo_not_supported"}
	}
	return openvikingPurgeRemoteImpl()
}

// openvikingPurgeRemote 云端调用,契约逐字段照 fetchOpenVikingCredential
// (同文件):URL=<AgentBaseURL>/api/agent/openviking/purge;凭据两级回落
// (转发槽 UserAccessToken → effectiveAgentRegisterAuthHeader);必带
// X-Aliang-Device-ID。云端非 200 原样透传状态码与原因;调用超时(无远端
// 状态码)本地合成 504。
func openvikingPurgeRemote() error {
	base := strings.TrimRight(strings.TrimSpace(config.GetGlobalConfig().AgentBaseURL()), "/")
	if base == "" {
		return fmt.Errorf("agent_server 未配置")
	}
	authHeader := ""
	if tok := strings.TrimSpace(GetSharedAgentService().UserAccessToken()); tok != "" {
		authHeader = "Bearer " + tok
	} else if h := effectiveAgentRegisterAuthHeader(""); h != "" {
		authHeader = h
	}
	deviceID := strings.TrimSpace(GetSharedAgentService().currentDeviceID())
	return openvikingPurgeCall(base, authHeader, deviceID)
}

// openvikingPurgeCall purge 传输本体(base 可注入,测试指向 httptest)。
func openvikingPurgeCall(base, authHeader, deviceID string) error {
	url := base + "/api/agent/openviking/purge"
	client := &http.Client{Timeout: openvikingPurgeTimeout}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, nil)
	if err != nil {
		return err
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	if deviceID != "" {
		req.Header.Set("X-Aliang-Device-ID", deviceID)
	}
	resp, err := client.Do(req)
	if err != nil {
		// 超时/连不上:无远端状态码 → 本地合成 504(spec §7)。
		return &OpenVikingPurgeStatusError{Status: http.StatusGatewayTimeout, Text: fmt.Sprintf("云端 purge 不可达: %v", err)}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusOK {
		text := strings.TrimSpace(string(body))
		if text == "" {
			text = fmt.Sprintf("云端 purge 失败 status=%d", resp.StatusCode)
		}
		return &OpenVikingPurgeStatusError{Status: resp.StatusCode, Text: text}
	}
	return nil
}

````

  说明:文件里的 `openVikingExcludeTools` 已含 `privacy_resolve`(spec §5.9 的一行改动,用例在 Task 9);purge 段来自隐私分支,基址已是 `AgentBaseURL()`。

- [ ] 4.5 **写实现(二)**。`openVikingByoDetected` 已退役,两处读点改读尝试记录:

  `app/http/services/agent_openviking_wiring_state.go`,函数 `openVikingBuildStatus` 里:

```go
		ByoDetected:           openVikingByoDetected.Load(),
```

  改为(`byo_detected` 等于 `byo_surface` 非空):

```go
		ByoDetected:           snap.byoSurface != "",
```

  `app/http/services/agent_integrations.go`,函数 `openVikingIntegrationsView` 里:

```go
	byo := openVikingByoDetected.Load()
```

  改为:

```go
	byo := openVikingRecordLoad().byoSurface != ""
```

- [ ] 4.6 **写实现(三)**。`app/http/services/agent_openviking_purge_test.go` 里分支带入的用例引用了已退役的 `openVikingByoDetected`。把 `TestOpenVikingPurgeGateByoDetectedDoesNotBlock` 整个函数:

````go
// spec §10.3:byo_detected(managed 配置但注册表留有用户自有条目)不设闸——
// purge 只清平台托管数据,与用户自有部署无关。
func TestOpenVikingPurgeGateByoDetectedDoesNotBlock(t *testing.T) {
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "managed"})
	openVikingByoDetected.Store(true)
	t.Cleanup(func() { openVikingByoDetected.Store(false) })
	old := openvikingPurgeRemoteImpl
	called := false
	openvikingPurgeRemoteImpl = func() error { called = true; return nil }
	t.Cleanup(func() { openvikingPurgeRemoteImpl = old })
	if err := GetSharedAgentService().OpenVikingPurge(); err != nil {
		t.Fatalf("byo_detected must not gate, got %v", err)
	}
	if !called {
		t.Fatal("byo_detected must reach remote")
	}
}

````

  替换为(断言不变,只把夹具改成写一条 BYO 记录):

````go
// spec §10.3:byo_surface 非空(managed 配置但某处留有用户自有条目)不设闸——
// purge 只清平台托管数据,与用户自有部署无关。
func TestOpenVikingPurgeGateByoDetectedDoesNotBlock(t *testing.T) {
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "managed"})
	openVikingResetWiringStateForTest()
	t.Cleanup(openVikingResetWiringStateForTest)
	openVikingRecordAttempt(openVikingResultBYO, openVikingBYORegistry, "", time.Now())
	old := openvikingPurgeRemoteImpl
	called := false
	openvikingPurgeRemoteImpl = func() error { called = true; return nil }
	t.Cleanup(func() { openvikingPurgeRemoteImpl = old })
	if err := GetSharedAgentService().OpenVikingPurge(); err != nil {
		t.Fatalf("byo_detected must not gate, got %v", err)
	}
	if !called {
		t.Fatal("byo_detected must reach remote")
	}
}

````

- [ ] 4.7 跑测试确认通过:

```bash
gofmt -l app/http/services/agent_openviking.go app/http/services/agent_openviking_test.go app/http/services/agent_openviking_attempt_test.go app/http/services/agent_openviking_wiring_state.go app/http/services/agent_openviking_purge_test.go
go vet ./app/http/services/
go test ./app/http/services/ -run 'OpenViking|EffectiveOpenViking|CustomerDeepMergePreservesOpenViking|AliangMCP|ClaudeTierMCP' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|EffectiveOpenViking|CustomerDeepMergePreservesOpenViking|AliangMCP|ClaudeTierMCP' -count=1
go test ./app/http/services/ -race -count=3 -run 'OpenVikingAttempt|OpenVikingFingerprint|OpenVikingCleanup|OpenVikingTakeOver|OpenVikingManaged|OpenVikingCard|OpenVikingRotation|OpenVikingRestoresDisabled|OpenVikingMarkerLost'
```

预期:gofmt 无输出;vet 无输出;计数 `100`;`ok  	aliang.one/nursorgate/app/http/services	<耗时>`;`-race` 那条同样 `ok`(无 `DATA RACE`)。`app/http/services/agent_integrations.go` 是预存格式漂移文件,不参与 gofmt 检查。

- [ ] 4.8 对照 spec §8 自查(用例名 ↔ 要求),缺一不可:

| spec §8 要求 | 用例 |
|---|---|
| credential 在锁外调用(会阻塞的假端点断言未持锁) | `TestOpenVikingAttemptCredentialOutsideRegistryLock` |
| 准备与落盘之间配置段变化放弃本次;无关段变化不算 | `TestOpenVikingAttemptSupersededWhenOpenVikingConfigChanged` |
| 两个凭据来源都为空不发请求;家目录不可得记失败 | `TestOpenVikingAttemptFastFailWithoutCredentialsOrHome` |
| 所有权判定阶段 claude.json 不可读 / 不可解析的模式 × `reg` 矩阵 | `TestOpenVikingAttemptClaudeUnreadableMatrix`、`TestOpenVikingAttemptClaudeUnparseableIsFailed` |
| 注册表已处理之后 claude 读写失败不回滚、codex 照常同步 | `TestOpenVikingAttemptClaudeWriteFailurePartialNoRollback` |
| codex 块失败记部分完成、不回滚 | `TestOpenVikingAttemptCodexFailurePartialNoRollback` |
| 写注册表失败 → failed,无文件被改动 | `TestOpenVikingAttemptRegistryWriteFailureIsFailed` |
| 换 key 时写注册表不推进指纹,claude 写成功后才推进 | `TestOpenVikingFingerprintNotAdvancedWhenClaudeWriteFails` |
| 推进失败记部分完成,下一次尝试 ① 成立时补正后转 ok | `TestOpenVikingFingerprintAdvanceFailureThenCorrected` |
| 归属未确认时保留指纹;恢复可读后 ② 成立并改写 | `TestOpenVikingFingerprintPreservedWhenClaudeUnconfirmed` |
| 首次创建 claude 条目后指纹等于所写 key 的哈希;接管改写后同样推进 | `TestOpenVikingFingerprintFirstCreateAndRotation`、`TestOpenVikingTakeOverAdvancesFingerprint` |
| 陈旧指纹纠正;之后再换 key 加 claude 写失败一次仍能改写 | `TestOpenVikingFingerprintAdvanceFailureThenCorrected` |
| 跨重启的轮换自愈,随后关闭态清理能删除 | `TestOpenVikingRotationSurvivesRestart` |
| 所有权(托管态)四条 | `TestOpenVikingManagedClaudeOnlySelfHostedIsBYO`、`TestOpenVikingManagedLegacyDeviceKeepsClaudeRewritesRegistry`、`TestOpenVikingManagedForeignRegistryIsBYORegistry`、`TestOpenVikingRestoresDisabledRegistryEntryWithWarn` |
| 所有权(卡片自带态)五条 | `TestOpenVikingCardBYOSameClaudeIdempotent`、`TestOpenVikingCardBYOUserClaudeKeptWithHint`、`TestOpenVikingCardBYOKeyRotationUpdatesRegistry`、`TestOpenVikingCardBYOToManagedRewritesRegistry`、`TestOpenVikingMarkerLostThenManagedIsBYORegistryUntilTakeOver`、`TestOpenVikingCardBYOOverwritesForeignRegistryWithInfo` |
| 清理:先 claude 后注册表;只删 `oursReg`;只删归属成立的 claude(①② 各一例);空 bearer 绝不被删;注册表条目缺失时 claude 保留;清除 `byo_surface`;出错 `last_error` 非空 | `TestOpenVikingCleanupClaudeBeforeRegistry`、`TestOpenVikingCleanupKeepsForeignSurfacesWithLogs`、`TestOpenVikingCleanupRegistryMissingKeepsClaude`、`TestOpenVikingCleanupClearsBYOAndReportsErrors`、`TestOpenVikingDisableKeepsForeignClaudeEntry`、`TestOpenVikingClaudeOwnedForCleanup` |
| 既有用例改写(四个 managed 用例显式注入哑凭据,凭据阶段错误前缀不变) | `agent_openviking_test.go` |

- [ ] 4.9 提交检查点。涉及文件:`app/http/services/agent_openviking.go`、`agent_openviking_test.go`、`agent_openviking_attempt_test.go`、`agent_openviking_wiring_state.go`、`agent_integrations.go`、`agent_openviking_purge_test.go`。拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add app/http/services/agent_openviking.go app/http/services/agent_openviking_test.go app/http/services/agent_openviking_attempt_test.go app/http/services/agent_openviking_wiring_state.go app/http/services/agent_integrations.go app/http/services/agent_openviking_purge_test.go
git commit -m "$(cat <<'EOF'
重写:OpenViking 两段式接线尝试——凭据调用移出注册表锁,BYO 按模式区分,指纹跨重启自愈

OpenViking 批次 1 spec §5.1/§5.5。准备段不持锁取凭据与目标端点(两个凭据来源
都为空时不发请求),落盘段持注册表锁复核配置段(变了即被取代,放弃本次)后做
所有权判定。注册表靠归属标记判 oursReg;claude 条目靠 Bearer 指纹判归属,指纹落
在注册表条目上跨重启成立:写注册表时按对齐规则取值,claude 写成功后才推进。
BYO 按卡片模式区分:托管态下注册表外来条目或只在 ~/.claude.json 自建的用户不被
接管;claude 冲突只拦 claude.json 一处,注册表与 codex 是否写由注册表条目自身归属
决定。claude 条目或 codex 块写失败不回滚注册表,记「部分完成」。关闭态清理先
claude 后注册表、只删本平台的条目。exclude 清单补 privacy_resolve。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 5: 自愈循环与唤醒

接线失败后此前永不重试且零可见。本任务加一个进程级的自愈循环:立即尝试一次;结果 `ok` / `byo` / `off` 进入等待,`failed` / `partial` 按 30s、1m、2m、5m、10m 退避(之后恒为 10m)。唤醒分两类——**外部唤醒**(登录、apply、purge 成功、capture 401/403)归零退避并立即重试;**周期 ticker 的唤醒**(拨测循环每 10 分钟一轮:已启用但注册表未对齐,或已对齐且距 `last_ok_at` 超过 24 小时的低频凭据复核)只在循环处于等待态时触发尝试,退避中忽略——否则持续失败的设备每个周期都被归零,阶梯永远走不到 10 分钟档。尝试后的拨测与 apply 后的异步拨测不发任何唤醒(防自激成环)。唤醒非阻塞,槽容量 1 且带类别;距上一次尝试不足 5 秒的唤醒延后执行;被唤醒时按全局尝试序号去重(apply 自己刚做过就只归零退避)。循环体每一轮整体包 `recover`。

测试全部只跑循环本体 `openVikingHealLoop`、用 ctx 取消结束,**不调用 `Start*`**(后台循环不得与测试里的家目录替换并发)。时钟与定时器是假的,每轮处理完有同步点,逐步确定性驱动。

**Files:**
- Create:`app/http/services/agent_openviking_heal.go`
- Test:`app/http/services/agent_openviking_heal_test.go`(新建)
- Modify:`app/http/services/agent_openviking.go` —— 三处:删除 `EnsureOpenVikingMatchesConfig` 与 `EnsureOpenVikingMatchesConfigForTest`,换成 `openVikingAttemptOnce`;`ApplyOpenVikingNow` 改调它;`OpenVikingPurge` 成功后发外部唤醒
- Modify:`app/http/services/agent_openviking_capture.go` —— `StartOpenVikingProbe` 的循环体改调 `openvikingPeriodicTick`;`openvikingProbeTick` 的注释
- Modify:`app/http/services/agent_service.go` —— 函数 `SyncNowWithUserContext` 里 `authChanged` 分支(origin/master 第 1064–1072 行;并入隐私分支后不变)
- Modify:`app/agentruntime/server.go` —— 函数 `StartLocalServer` 的 boot 挂点(origin/master 第 115–119 行;并入隐私分支后行号不变)

**步骤:**

- [ ] 5.1 **先写失败测试**。新建 `app/http/services/agent_openviking_heal_test.go`:

````go
package services

// OpenViking 自愈循环与唤醒(批次 1 spec §5.1、§8「自愈循环」)。测试只跑循环本体
// openVikingHealLoop、用 ctx 取消结束,不调用 Start*(后台循环不得与测试里的家目录
// 替换并发)。时钟与定时器全是假的:时间只在 advance 时前进,每轮处理完有同步点,
// 逐步确定性驱动,不靠 sleep 猜。

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aliang.one/nursorgate/processor/config"
)

// openVikingFakeClock 假时钟:after 登记定时器,advance 推进并触发到点的定时器。
type openVikingFakeClock struct {
	mu     sync.Mutex
	t      time.Time
	timers []*openVikingFakeTimer
}

type openVikingFakeTimer struct {
	clock *openVikingFakeClock
	at    time.Time
	ch    chan time.Time
}

func newOpenVikingFakeClock() *openVikingFakeClock {
	return &openVikingFakeClock{t: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)}
}

func (c *openVikingFakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *openVikingFakeClock) newTimer(d time.Duration) openVikingHealTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	tm := &openVikingFakeTimer{clock: c, at: c.t.Add(d), ch: make(chan time.Time, 1)}
	c.timers = append(c.timers, tm)
	return tm
}

func (tm *openVikingFakeTimer) C() <-chan time.Time { return tm.ch }

// Stop 从假时钟摘除:被循环丢弃的定时器不再出现在 pending() 里。
func (tm *openVikingFakeTimer) Stop() bool {
	c := tm.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.timers[:0]
	for _, x := range c.timers {
		if x != tm {
			kept = append(kept, x)
		}
	}
	c.timers = kept
	return true
}

// advance 推进时钟,触发所有到点的定时器,返回触发数。
func (c *openVikingFakeClock) advance(d time.Duration) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
	fired := 0
	var keep []*openVikingFakeTimer
	for _, tm := range c.timers {
		if !tm.at.After(c.t) {
			tm.ch <- tm.at
			fired++
		} else {
			keep = append(keep, tm)
		}
	}
	c.timers = keep
	return fired
}

// pending 未触发定时器的触发时刻(升序)。
func (c *openVikingFakeClock) pending() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]time.Time, 0, len(c.timers))
	for _, tm := range c.timers {
		out = append(out, tm.at)
	}
	sortTimes(out)
	return out
}

func sortTimes(ts []time.Time) {
	for i := 1; i < len(ts); i++ {
		for j := i; j > 0 && ts[j].Before(ts[j-1]); j-- {
			ts[j], ts[j-1] = ts[j-1], ts[j]
		}
	}
}

// openVikingHealStep 脚本的一步:本次尝试的结论 + 尝试后接线状态(日志判定用)。
type openVikingHealStep struct {
	attempt    openVikingHealAttempt
	stateAfter string
	panicIt    bool
}

// openVikingHealHarness 循环测试夹具:脚本化的尝试函数、假时钟、自建唤醒槽、
// 每轮同步点、日志捕获。
type openVikingHealHarness struct {
	deps   openVikingHealDeps
	clock  *openVikingFakeClock
	slot   *openVikingWakeSlot
	rounds chan struct{}
	mu     sync.Mutex
	calls  int
	times  []time.Time
	script []openVikingHealStep
	rec    openVikingHealAttempt
	state  string
	infos  []string
	warns  []string
	errs   []string
}

func newOpenVikingHealHarness(steps ...openVikingHealStep) *openVikingHealHarness {
	h := &openVikingHealHarness{
		clock:  newOpenVikingFakeClock(),
		slot:   newOpenVikingWakeSlot(),
		rounds: make(chan struct{}, 64),
		script: steps,
		state:  "idle",
	}
	h.deps = openVikingHealDeps{
		attempt: func() openVikingHealAttempt {
			h.mu.Lock()
			h.calls++
			n := h.calls
			h.times = append(h.times, h.clock.now())
			step := openVikingHealStep{}
			if len(h.script) > 0 {
				if n-1 >= len(h.script) {
					n = len(h.script) // 脚本耗尽后重复最后一步
				}
				step = h.script[n-1]
			}
			h.rec = step.attempt
			if step.stateAfter != "" {
				h.state = step.stateAfter
			}
			h.mu.Unlock()
			if step.panicIt {
				panic("attempt exploded")
			}
			return step.attempt
		},
		probe:    func() {},
		stateFn:  func() string { h.mu.Lock(); defer h.mu.Unlock(); return h.state },
		recFn:    func() openVikingHealAttempt { h.mu.Lock(); defer h.mu.Unlock(); return h.rec },
		slot:     h.slot,
		backoffs: openVikingHealBackoffs,
		minGap:   openVikingHealMinGap,
		newTimer: h.clock.newTimer,
		now:      h.clock.now,
		onRound: func() {
			select {
			case h.rounds <- struct{}{}:
			default:
			}
		},
		info:     func(msg string) { h.mu.Lock(); h.infos = append(h.infos, msg); h.mu.Unlock() },
		warn:     func(msg string) { h.mu.Lock(); h.warns = append(h.warns, msg); h.mu.Unlock() },
		errorLog: func(msg string) { h.mu.Lock(); h.errs = append(h.errs, msg); h.mu.Unlock() },
	}
	return h
}

func (h *openVikingHealHarness) callCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}

// startOpenVikingHealLoop 起循环;测试结束取消 ctx 并等它退出。
func startOpenVikingHealLoop(t *testing.T, h *openVikingHealHarness) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		openVikingHealLoop(ctx, h.deps)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("自愈循环没有随 ctx 取消退出")
		}
	})
}

// waitRound 等循环处理完一轮(每轮末尾的同步点)。
func (h *openVikingHealHarness) waitRound(t *testing.T) {
	t.Helper()
	select {
	case <-h.rounds:
	case <-time.After(5 * time.Second):
		t.Fatal("循环没有处理事件(5s)")
	}
}

// wakeAndStep 放一个唤醒并等循环处理完。
func (h *openVikingHealHarness) wakeAndStep(t *testing.T, kind openVikingWakeKind) {
	t.Helper()
	h.slot.put(openVikingWake{kind: kind})
	h.waitRound(t)
}

// advanceAndStep 推进假时钟;有定时器到点就等循环处理完,返回到点数。
func (h *openVikingHealHarness) advanceAndStep(t *testing.T, d time.Duration) int {
	t.Helper()
	fired := h.clock.advance(d)
	for i := 0; i < fired; i++ {
		h.waitRound(t)
	}
	return fired
}

func failedStep(err string) openVikingHealStep {
	return openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultFailed, err: err}, stateAfter: openVikingWiringFailed}
}

// 首试即成不再重试:ok 之后没有定时器、不再尝试。
func TestOpenVikingHealLoopFirstSuccessWaits(t *testing.T) {
	h := newOpenVikingHealHarness(openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK})
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	if h.callCount() != 1 {
		t.Fatalf("首试应恰好一次: %d", h.callCount())
	}
	if len(h.clock.pending()) != 0 {
		t.Fatalf("ok 之后不得有退避定时器: %v", h.clock.pending())
	}
	if h.advanceAndStep(t, openVikingHealBackoffs[len(openVikingHealBackoffs)-1]) != 0 {
		t.Fatal("ok 之后不得再有轮次")
	}
	if h.callCount() != 1 {
		t.Fatalf("ok 之后不得重试: %d", h.callCount())
	}
	// 状态翻转一条 Info
	if len(h.infos) != 1 || !strings.Contains(h.infos[0], "接线状态 idle → ok") {
		t.Fatalf("状态翻转应打一条 Info: %v", h.infos)
	}
}

// failed 与 partial 逐档退避;到顶后恒为最后一档。
func TestOpenVikingHealLoopBackoffLadder(t *testing.T) {
	h := newOpenVikingHealHarness(
		failedStep("a"),
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultPartial, err: "a"}, stateAfter: openVikingWiringPartial},
		failedStep("a"),
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultPartial, err: "a"}, stateAfter: openVikingWiringPartial},
		failedStep("a"), failedStep("a"), failedStep("a"),
	)
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	want := []time.Duration{30 * time.Second, 90 * time.Second, 210 * time.Second, 510 * time.Second, 1110 * time.Second, 1710 * time.Second}
	prev := time.Duration(0)
	for i, at := range want {
		if fired := h.advanceAndStep(t, at-prev-time.Second); fired != 0 {
			t.Fatalf("第 %d 档未到点不得触发: %d", i+1, fired)
		}
		if fired := h.advanceAndStep(t, time.Second); fired != 1 {
			t.Fatalf("第 %d 档到点应恰好触发一次: %d", i+1, fired)
		}
		prev = at
		if h.callCount() != i+2 {
			t.Fatalf("第 %d 次重试应已发生: calls=%d", i+1, h.callCount())
		}
		if !h.times[i+1].Equal(t0.Add(at)) {
			t.Fatalf("第 %d 次重试时刻不符: got %v want %v", i+1, h.times[i+1], t0.Add(at))
		}
	}
	pend := h.clock.pending()
	if len(pend) != 1 || !pend[0].Equal(t0.Add(1710*time.Second+10*time.Minute)) {
		t.Fatalf("到顶后应恒为 10 分钟档: %v", pend)
	}
}

// ok / byo / off 都进入等待(无退避定时器)。
func TestOpenVikingHealLoopWaitingStates(t *testing.T) {
	cases := map[string]openVikingHealStep{
		"ok":  {attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		"byo": {attempt: openVikingHealAttempt{result: openVikingResultBYO, byoSurface: openVikingBYORegistry}, stateAfter: openVikingWiringBYO},
		"off": {attempt: openVikingHealAttempt{result: openVikingResultOff}, stateAfter: openVikingWiringOff},
	}
	for name, step := range cases {
		t.Run(name, func(t *testing.T) {
			h := newOpenVikingHealHarness(step)
			startOpenVikingHealLoop(t, h)
			h.waitRound(t)
			if len(h.clock.pending()) != 0 {
				t.Fatalf("%s 应进入等待,不得有退避定时器: %v", name, h.clock.pending())
			}
			if h.advanceAndStep(t, time.Hour) != 0 {
				t.Fatalf("%s 之后不得再有轮次", name)
			}
		})
	}
}

// BYO 命中不算失败:无退避、无 Warn,一条说明哪一处的 Info;off 的日志是「已按
// 配置移除托管条目」。
func TestOpenVikingHealLoopBYOAndOffLogs(t *testing.T) {
	h := newOpenVikingHealHarness(openVikingHealStep{
		attempt: openVikingHealAttempt{result: openVikingResultBYO, byoSurface: openVikingBYOClaude}, stateAfter: openVikingWiringBYO,
	})
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	if len(h.warns) != 0 || len(h.clock.pending()) != 0 {
		t.Fatalf("BYO 命中不算失败: warns=%v pending=%v", h.warns, h.clock.pending())
	}
	if len(h.infos) != 1 || !strings.Contains(h.infos[0], "→ byo(claude 条目为自带配置,平台未接管)") {
		t.Fatalf("进入 BYO 态应打一条说明是哪一处的 Info: %v", h.infos)
	}

	h2 := newOpenVikingHealHarness(openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOff}, stateAfter: openVikingWiringOff})
	startOpenVikingHealLoop(t, h2)
	h2.waitRound(t)
	if len(h2.infos) != 1 || !strings.Contains(h2.infos[0], "已按配置移除托管条目") {
		t.Fatalf("off 的日志应是「已按配置移除托管条目」: %v", h2.infos)
	}
}

// 等待中被唤醒立即尝试(距上一次尝试不足最短间隔则延后到满间隔执行,不丢弃)。
func TestOpenVikingHealLoopWakeWhileWaiting(t *testing.T) {
	h := newOpenVikingHealHarness(
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
	)
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	// 刚尝试完就来唤醒:延后到满最短间隔
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 1 {
		t.Fatalf("最短间隔内的唤醒应延后,不得立即尝试: calls=%d", h.callCount())
	}
	if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealMinGap)) {
		t.Fatalf("延后执行的定时器应在满最短间隔时到点: %v", pend)
	}
	h.advanceAndStep(t, openVikingHealMinGap)
	if h.callCount() != 2 {
		t.Fatalf("延后的唤醒到点应执行: calls=%d", h.callCount())
	}
	// 已过最短间隔的唤醒:立即尝试
	h.advanceAndStep(t, openVikingHealMinGap)
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 3 {
		t.Fatalf("过了最短间隔的唤醒应立即尝试: calls=%d", h.callCount())
	}
}

// 外部唤醒归零退避:退避中被外部唤醒命中 → 立即重试,再失败后从第一档重新起算。
func TestOpenVikingHealLoopExternalWakeResetsBackoff(t *testing.T) {
	h := newOpenVikingHealHarness(failedStep("a"), failedStep("a"))
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	h.advanceAndStep(t, openVikingHealMinGap) // 过最短间隔(未到 30s 档)
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 2 || !h.times[1].Equal(t0.Add(openVikingHealMinGap)) {
		t.Fatalf("外部唤醒应立即重试: calls=%d times=%v", h.callCount(), h.times)
	}
	pend := h.clock.pending()
	if len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealMinGap+openVikingHealBackoffs[0])) {
		t.Fatalf("外部唤醒应把退避归零(回到第一档): %v", pend)
	}
}

// 退避中收到周期 ticker 的唤醒:不重试,档位与下次尝试时刻不变。
func TestOpenVikingHealLoopTickerWakeIgnoredInBackoff(t *testing.T) {
	h := newOpenVikingHealHarness(failedStep("a"), failedStep("a"), failedStep("a"))
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	h.advanceAndStep(t, openVikingHealMinGap)
	for i := 0; i < 3; i++ {
		h.wakeAndStep(t, openVikingWakeTicker)
	}
	if h.callCount() != 1 {
		t.Fatalf("退避中的 ticker 唤醒不得触发尝试: calls=%d", h.callCount())
	}
	if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealBackoffs[0])) {
		t.Fatalf("ticker 唤醒不得改变下次尝试时刻: %v", pend)
	}
	h.advanceAndStep(t, openVikingHealBackoffs[0]-openVikingHealMinGap)
	if h.callCount() != 2 {
		t.Fatalf("退避到点应照常重试: calls=%d", h.callCount())
	}
	// 再失败后升到第二档(没有被归零)
	if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealBackoffs[0]+openVikingHealBackoffs[1])) {
		t.Fatalf("档位应照常推进: %v", pend)
	}
	h.wakeAndStep(t, openVikingWakeTicker)
	if h.callCount() != 2 {
		t.Fatalf("仍在退避中,ticker 唤醒继续忽略: calls=%d", h.callCount())
	}
}

// 持续失败 30 分钟内的尝试次数不超过纯退避阶梯的次数(防 ticker 归零回归):
// 每分钟来一次 ticker 唤醒,次数必须与没有唤醒时完全相同。
func TestOpenVikingHealLoopTickerDoesNotResetBackoffOver30Min(t *testing.T) {
	h := newOpenVikingHealHarness(failedStep("a"))
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	// 先过最短间隔,之后的 ticker 唤醒都走「立即判定」路径
	h.advanceAndStep(t, openVikingHealMinGap)
	for min := 1; min <= 30; min++ {
		h.wakeAndStep(t, openVikingWakeTicker)
		h.advanceAndStep(t, time.Minute)
	}
	// 纯阶梯(首试在 0):30s、1m30s、3m30s、8m30s、18m30s、28m30s → 共 7 次
	if h.callCount() != 7 {
		t.Fatalf("30 分钟内尝试次数应为纯退避阶梯的 7 次, got %d(times=%v)", h.callCount(), h.times)
	}
}

// 去重:apply 的唤醒被消费后(只归零退避),其后一次 capture 401 的唤醒仍触发尝试。
func TestOpenVikingHealLoopDedupeConsumesOnce(t *testing.T) {
	openVikingIsolated(t)
	h := newOpenVikingHealHarness(
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
	)
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	h.advanceAndStep(t, openVikingHealMinGap)
	// 模拟 apply:它自己做过一次尝试并记录(全局序号前进),然后发出唤醒
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now())
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 1 {
		t.Fatalf("apply 的唤醒应只归零退避,不重复尝试: calls=%d", h.callCount())
	}
	// capture 401 的唤醒:照常触发尝试
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 2 {
		t.Fatalf("其后的唤醒仍应触发尝试: calls=%d", h.callCount())
	}
}

// 去重后重新读状态决定等待还是继续退避:apply 的尝试失败 → 循环按记录转入退避
// (第一档),不重复尝试。
func TestOpenVikingHealLoopDedupeRereadsState(t *testing.T) {
	openVikingIsolated(t)
	h := newOpenVikingHealHarness(openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK})
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	h.advanceAndStep(t, openVikingHealMinGap)
	openVikingRecordAttempt(openVikingResultFailed, "", "apply failed", time.Now())
	h.mu.Lock()
	h.rec = openVikingHealAttempt{result: openVikingResultFailed, err: "apply failed"}
	h.mu.Unlock()
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 1 {
		t.Fatalf("去重跳过不得重复尝试: calls=%d", h.callCount())
	}
	pend := h.clock.pending()
	if len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealMinGap+openVikingHealBackoffs[0])) {
		t.Fatalf("读到失败结果后应进入退避(第一档): %v", pend)
	}
}

// 最短间隔内的唤醒延后执行;执行前再做一次去重与类别判断:延后期间别的尝试已
// 失败(进入退避态)的 ticker 唤醒被丢弃,不执行。
func TestOpenVikingHealLoopDelayedTickerRejudged(t *testing.T) {
	openVikingIsolated(t)
	h := newOpenVikingHealHarness(openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK})
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	h.wakeAndStep(t, openVikingWakeTicker) // 最短间隔内 → 延后
	if h.callCount() != 1 {
		t.Fatalf("延后的唤醒不得立即执行: calls=%d", h.callCount())
	}
	// 延后期间:别的尝试失败并记录(全局序号前进)
	openVikingRecordAttempt(openVikingResultFailed, "", "apply failed", time.Now())
	h.mu.Lock()
	h.rec = openVikingHealAttempt{result: openVikingResultFailed, err: "apply failed"}
	h.mu.Unlock()
	h.advanceAndStep(t, openVikingHealMinGap)
	if h.callCount() != 1 {
		t.Fatalf("延后期间已进入退避态的 ticker 唤醒应被丢弃: calls=%d", h.callCount())
	}
	pend := h.clock.pending()
	if len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealMinGap+openVikingHealBackoffs[0])) {
		t.Fatalf("丢弃后循环应处于退避(第一档): %v", pend)
	}
}

// 唤醒槽的合并:外部唤醒顶替已排队的 ticker 唤醒;ticker 唤醒不顶替外部唤醒(丢弃)。
func TestOpenVikingWakeSlotMerge(t *testing.T) {
	s := newOpenVikingWakeSlot()
	s.put(openVikingWake{kind: openVikingWakeTicker})
	s.put(openVikingWake{kind: openVikingWakeExternal})
	if w, ok := s.take(); !ok || w.kind != openVikingWakeExternal {
		t.Fatalf("外部唤醒应顶替已排队的 ticker 唤醒: ok=%v kind=%v", ok, w.kind)
	}
	if _, ok := s.take(); ok {
		t.Fatal("槽取空后不得再有唤醒")
	}
	s.put(openVikingWake{kind: openVikingWakeExternal})
	s.put(openVikingWake{kind: openVikingWakeTicker})
	if w, ok := s.take(); !ok || w.kind != openVikingWakeExternal {
		t.Fatalf("ticker 唤醒不得顶替外部唤醒: ok=%v kind=%v", ok, w.kind)
	}
	if _, ok := s.take(); ok {
		t.Fatal("被丢弃的 ticker 唤醒不得残留")
	}
	s.put(openVikingWake{kind: openVikingWakeExternal})
	s.put(openVikingWake{kind: openVikingWakeExternal}) // 非阻塞:连放两次不卡
	if w, ok := s.take(); !ok || w.kind != openVikingWakeExternal {
		t.Fatalf("连放两次外部唤醒应合并为一个: ok=%v kind=%v", ok, w.kind)
	}
	if _, ok := s.take(); ok {
		t.Fatal("合并后只剩一个")
	}
}

// 低频凭据复核(等待态):距 last_ok_at 超过 24 小时的 ticker 唤醒触发一次尝试;
// 判定纯函数:last_ok_at 为空不触发。
func TestOpenVikingHealLoopLowFrequencyRecheck(t *testing.T) {
	h := newOpenVikingHealHarness(
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
	)
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	h.advanceAndStep(t, openVikingHealMinGap)
	h.wakeAndStep(t, openVikingWakeTicker) // 等待态:ticker 唤醒触发尝试
	if h.callCount() != 2 {
		t.Fatalf("等待态下 ticker 唤醒应触发尝试: calls=%d", h.callCount())
	}

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	aligned := openVikingWiringSnapshot{enabled: true, regAligned: true, lastOKAt: now.Add(-25 * time.Hour).Format(time.RFC3339)}
	if !openVikingTickerWakeDue(aligned, now) {
		t.Fatal("距 last_ok_at 超过 24 小时应触发复核")
	}
	aligned.lastOKAt = now.Add(-23 * time.Hour).Format(time.RFC3339)
	if openVikingTickerWakeDue(aligned, now) {
		t.Fatal("未到 24 小时不得触发复核")
	}
	aligned.lastOKAt = ""
	if openVikingTickerWakeDue(aligned, now) {
		t.Fatal("last_ok_at 为空不得触发复核")
	}
	if openVikingTickerWakeDue(openVikingWiringSnapshot{enabled: true, regAligned: false}, now) != true {
		t.Fatal("已启用但未对齐应触发")
	}
	if openVikingTickerWakeDue(openVikingWiringSnapshot{enabled: false, regAligned: false}, now) {
		t.Fatal("未启用不得触发")
	}
}

// 用真实拨测函数跑一轮「尝试失败 → 尝试后拨测」:不产生唤醒,退避照常推进
// (防自激回归);对照组:周期 ticker 在同一状态下会发出未对齐唤醒。
func TestOpenVikingHealLoopRealProbeDoesNotWake(t *testing.T) {
	openVikingIsolated(t)
	oldSink := openVikingHealWakeSink
	openVikingHealWakeSink = newOpenVikingWakeSlot()
	t.Cleanup(func() { openVikingHealWakeSink = oldSink })
	home := t.TempDir()
	useOpenVikingHome(t, home)
	setOpenVikingManaged(t) // 已启用、注册表无条目 = 未对齐

	h := newOpenVikingHealHarness(failedStep("managed 铸 key 未就绪:boom"))
	h.deps.probe = openvikingProbeTick // 真实拨测函数
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	if h.callCount() != 1 {
		t.Fatalf("首试应恰好一次: %d", h.callCount())
	}
	if _, ok := openVikingHealWakeSink.take(); ok {
		t.Fatal("尝试后的真实拨测不得发任何唤醒(会与重试成环)")
	}
	t0 := h.clock.now()
	if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealBackoffs[0])) {
		t.Fatalf("退避应照常推进(第一档): %v", pend)
	}
	// 对照:周期 ticker 在同一状态下发未对齐唤醒——证明探测本身能发现唤醒
	openvikingPeriodicTick()
	if w, ok := openVikingHealWakeSink.take(); !ok || w.kind != openVikingWakeTicker {
		t.Fatal("周期 ticker 在未对齐时应发出 ticker 唤醒(对照组)")
	}
}

// 周期 ticker 的低频凭据复核:已对齐且 last_ok_at 超过 24 小时 → 唤醒;未超或
// last_ok_at 为空 → 不发。
func TestOpenVikingPeriodicTickRecheck(t *testing.T) {
	openVikingIsolated(t)
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer healthy.Close()
	oldSink := openVikingHealWakeSink
	openVikingHealWakeSink = newOpenVikingWakeSlot()
	t.Cleanup(func() { openVikingHealWakeSink = oldSink })
	home := t.TempDir()
	useOpenVikingHome(t, home)
	setOpenVikingCard(t, healthy.URL, "k") // 卡片端点=健康端点 → 条目对齐
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: healthy.URL, ManagedBy: openVikingManagedBy,
	}); err != nil {
		t.Fatal(err)
	}

	// last_ok_at 为空:不发
	openvikingPeriodicTick()
	if _, ok := openVikingHealWakeSink.take(); ok {
		t.Fatal("last_ok_at 为空不得发复核唤醒")
	}
	// 刚成功过:不发
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now())
	openvikingPeriodicTick()
	if _, ok := openVikingHealWakeSink.take(); ok {
		t.Fatal("刚成功过不得发复核唤醒")
	}
	// 超过 24 小时:发 ticker 唤醒
	openVikingResetWiringStateForTest()
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now().Add(-25*time.Hour))
	openVikingRecordEndpoint(healthy.URL)
	openvikingPeriodicTick()
	w, ok := openVikingHealWakeSink.take()
	if !ok || w.kind != openVikingWakeTicker {
		t.Fatal("距 last_ok_at 超过 24 小时应发 ticker 唤醒")
	}
}

// 日志判定纯函数:状态翻转才打、原因变化才打、到顶打一次。
func TestDecideOpenVikingHealLogs(t *testing.T) {
	cases := []struct {
		name       string
		prev, new  openVikingAttemptResult
		prevState  string
		newState   string
		prevErr    string
		newErr     string
		justCapped bool
		wantState  bool
		wantWarn   bool
		wantCap    bool
	}{
		{"首次失败", "", openVikingResultFailed, "idle", "failed", "", "a", false, true, true, false},
		{"同原因重试静默", openVikingResultFailed, openVikingResultFailed, "failed", "failed", "a", "a", false, false, false, false},
		{"原因变化", openVikingResultFailed, openVikingResultFailed, "failed", "failed", "a", "b", false, false, true, false},
		{"退避首次到顶", openVikingResultFailed, openVikingResultFailed, "failed", "failed", "a", "a", true, false, true, true},
		{"已到顶后同原因静默", openVikingResultFailed, openVikingResultFailed, "failed", "failed", "a", "a", false, false, false, false},
		{"partial 也算失败", openVikingResultOK, openVikingResultPartial, "ok", "partial", "", "p", false, true, true, false},
		{"已对齐×最近失败:状态不变但首次失败要打", openVikingResultOK, openVikingResultFailed, "ok", "ok", "", "x", false, false, true, false},
		{"成功只打状态翻转", openVikingResultFailed, openVikingResultOK, "failed", "ok", "a", "", false, true, false, false},
		{"成功且状态不变:全静默", openVikingResultOK, openVikingResultOK, "ok", "ok", "", "", false, false, false, false},
		{"off 打状态翻转", openVikingResultFailed, openVikingResultOff, "failed", "off", "a", "", false, true, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := decideOpenVikingHealLogs(tc.prev, tc.new, tc.prevState, tc.newState, tc.prevErr, tc.newErr, tc.justCapped)
			if got.stateChanged != tc.wantState || got.warnFailure != tc.wantWarn || got.capReached != tc.wantCap {
				t.Fatalf("判定不符: got %+v want state=%v warn=%v cap=%v", got, tc.wantState, tc.wantWarn, tc.wantCap)
			}
		})
	}
}

// 循环日志:首次失败 Warn、同原因静默、到顶 Warn 一次、原因变化 Warn;状态翻转 Info。
func TestOpenVikingHealLoopLogCadence(t *testing.T) {
	h := newOpenVikingHealHarness(
		failedStep("a"), failedStep("a"), failedStep("a"), failedStep("a"),
		failedStep("b"), failedStep("b"),
	)
	h.deps.backoffs = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}
	startOpenVikingHealLoop(t, h)
	h.waitRound(t) // ① 首次失败:Warn + Info(idle → failed)
	if len(h.warns) != 1 || !strings.Contains(h.warns[0], "将在 30s 后重试") {
		t.Fatalf("首次失败应 Warn 并带重试间隔: %v", h.warns)
	}
	if len(h.infos) != 1 || !strings.Contains(h.infos[0], "接线状态 idle → failed") {
		t.Fatalf("状态翻转应 Info: %v", h.infos)
	}
	h.advanceAndStep(t, 30*time.Second) // ② 同原因:静默
	if len(h.warns) != 1 {
		t.Fatalf("同原因重试应静默: %v", h.warns)
	}
	h.advanceAndStep(t, time.Minute) // ③ 到顶:Warn 一次
	if len(h.warns) != 2 || !strings.Contains(h.warns[1], "退避已到顶") {
		t.Fatalf("退避首次到顶应 Warn 一次: %v", h.warns)
	}
	h.advanceAndStep(t, 2*time.Minute) // ④ 到顶后同原因:静默
	if len(h.warns) != 2 {
		t.Fatalf("到顶后同原因重试应静默: %v", h.warns)
	}
	h.advanceAndStep(t, 2*time.Minute) // ⑤ 原因变化:Warn
	if len(h.warns) != 3 || !strings.Contains(h.warns[2], "b") {
		t.Fatalf("原因变化应 Warn: %v", h.warns)
	}
	if len(h.infos) != 1 {
		t.Fatalf("状态未翻转不得再打 Info: %v", h.infos)
	}
}

// 循环体 panic 被兜住并继续下一轮,不让进程崩溃:尝试函数 panic 按失败处理(记
// Error、走退避);尝试之外的 panic(如拨测)由整轮的 recover 兜住,按最长档退避
// (防热循环),之后照常。
func TestOpenVikingHealLoopRecoversPanic(t *testing.T) {
	t.Run("尝试函数 panic", func(t *testing.T) {
		h := newOpenVikingHealHarness(
			openVikingHealStep{panicIt: true},
			openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		)
		startOpenVikingHealLoop(t, h)
		h.waitRound(t)
		if len(h.errs) == 0 || !strings.Contains(h.errs[0], "panic recovered") {
			t.Fatalf("panic 应记 Error: %v", h.errs)
		}
		if len(h.warns) != 1 || !strings.Contains(h.warns[0], "attempt exploded") {
			t.Fatalf("尝试 panic 应按失败记一次 Warn: %v", h.warns)
		}
		t0 := h.clock.now()
		if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealBackoffs[0])) {
			t.Fatalf("尝试 panic 后应按失败走第一档退避: %v", pend)
		}
		h.advanceAndStep(t, openVikingHealBackoffs[0])
		if h.callCount() != 2 {
			t.Fatalf("panic 后应继续下一轮: calls=%d", h.callCount())
		}
		if len(h.clock.pending()) != 0 {
			t.Fatalf("恢复 ok 后应进入等待: %v", h.clock.pending())
		}
	})
	t.Run("尝试之外的 panic", func(t *testing.T) {
		h := newOpenVikingHealHarness(
			openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
			openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		)
		probes := 0
		h.deps.probe = func() {
			probes++
			if probes == 1 {
				panic("probe exploded")
			}
		}
		startOpenVikingHealLoop(t, h)
		h.waitRound(t)
		if len(h.errs) == 0 || !strings.Contains(h.errs[len(h.errs)-1], "heal loop panic recovered") {
			t.Fatalf("整轮 recover 应记 Error: %v", h.errs)
		}
		t0 := h.clock.now()
		if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealBackoffs[len(openVikingHealBackoffs)-1])) {
			t.Fatalf("整轮 panic 后应按最长档退避(防热循环): %v", pend)
		}
		h.advanceAndStep(t, openVikingHealBackoffs[len(openVikingHealBackoffs)-1])
		if h.callCount() != 2 {
			t.Fatalf("整轮 panic 后应继续下一轮: calls=%d", h.callCount())
		}
	})
}

// purge 成功后唤醒自愈循环;失败不唤醒。
func TestOpenVikingPurgeSuccessWakesHeal(t *testing.T) {
	oldSink := openVikingHealWakeSink
	openVikingHealWakeSink = newOpenVikingWakeSlot()
	t.Cleanup(func() { openVikingHealWakeSink = oldSink })
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "managed"})
	old := openvikingPurgeRemoteImpl
	t.Cleanup(func() { openvikingPurgeRemoteImpl = old })

	openvikingPurgeRemoteImpl = func() error { return nil }
	if err := GetSharedAgentService().OpenVikingPurge(); err != nil {
		t.Fatal(err)
	}
	if w, ok := openVikingHealWakeSink.take(); !ok || w.kind != openVikingWakeExternal {
		t.Fatal("purge 成功后应发外部唤醒")
	}

	openvikingPurgeRemoteImpl = func() error { return errors.New("cloud down") }
	if err := GetSharedAgentService().OpenVikingPurge(); err == nil {
		t.Fatal("前置:purge 失败应返回错误")
	}
	if _, ok := openVikingHealWakeSink.take(); ok {
		t.Fatal("purge 失败不得唤醒")
	}
}

````

  夹具:`openVikingFakeClock`(假时钟:`newTimer` 登记定时器、`advance` 推进并触发、`pending` 列未触发的定时器)与 `openVikingHealHarness`(脚本化的尝试函数、自建唤醒槽、每轮同步点 `waitRound`、日志捕获)。

- [ ] 5.2 跑一遍确认失败:

```bash
go test ./app/http/services/ -run 'OpenVikingHealLoop|OpenVikingWakeSlotMerge|DecideOpenVikingHealLogs|OpenVikingPeriodicTickRecheck|OpenVikingPurgeSuccessWakesHeal' -count=1
```

预期:`FAIL … [build failed]`,编译错误包含 `undefined: openVikingHealLoop`、`undefined: openVikingHealDeps`、`undefined: newOpenVikingWakeSlot`、`undefined: openVikingHealBackoffs`、`undefined: openVikingHealTimer`、`undefined: openVikingHealWakeSink`、`undefined: openvikingPeriodicTick` 等。

- [ ] 5.3 **写实现(一)**。新建 `app/http/services/agent_openviking_heal.go`:

````go
package services

// OpenViking 自愈循环与唤醒(批次 1 spec §5.1)。
//
// 为什么要有循环:此前 ensure 只在 boot、登录补跑、重存卡片三处触发,失败只 Warn、
// 成功零日志;长驻进程失败一次即长期空转(站长机 47 次 credential 404、0 次写入)。
//
// 循环规则(全部在 openVikingHealLoop 内,可注入依赖、ctx 驱动、测试只跑循环本体):
//   - 立即尝试一次;之后每次尝试结束拨测一次(只更新状态,不发唤醒);
//   - 结果 ok / byo / off → 等待唤醒;failed / partial → 按阶梯退避重试;
//   - 外部唤醒(boot/登录/apply/purge/capture 401·403)归零退避、立即重试;周期
//     ticker 的唤醒只在等待态触发尝试,退避中忽略——否则持续失败的设备每个周期都
//     被归零,阶梯永远走不到 10 分钟档;
//   - 尝试后的拨测与 apply 后的异步拨测不发任何唤醒——否则「失败 → 拨测发现未
//     对齐 → 唤醒 → 重试」成环;
//   - 唤醒非阻塞,待处理槽容量 1 且带类别;距上一次尝试不足最短间隔的唤醒延后
//     执行,执行前再按类别与循环状态重判;
//   - 去重:被唤醒时若期间有别的尝试完成过(apply 自己刚做过),只归零退避,不重复
//     尝试;
//   - 日志只在状态翻转 / 首次失败 / 原因变化 / 退避首次到顶时产生(纯函数判定);
//   - 循环体每一轮整体包 recover:panic 记 Error 后继续下一轮,不让 runtime 崩溃。

import (
	"context"
	"fmt"
	"sync"
	"time"

	"aliang.one/nursorgate/common/logger"
)

// 退避阶梯(之后恒为最后一档)与两次尝试之间的最短间隔、低频凭据复核周期。
var (
	openVikingHealBackoffs = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}
	openVikingHealMinGap   = 5 * time.Second
	openVikingHealRecheck  = 24 * time.Hour
)

// openVikingWakeKind 唤醒类别:外部唤醒归零退避;周期 ticker 的唤醒只在等待态生效。
type openVikingWakeKind int

const (
	openVikingWakeExternal openVikingWakeKind = iota + 1
	openVikingWakeTicker
)

type openVikingWake struct {
	kind openVikingWakeKind
}

// openVikingHealTimer 循环用的定时器抽象:生产=time.Timer,测试=假时钟定时器。
// 需要可 Stop:丢弃一个不再需要的定时器时真停掉,而不是让它到点后落进没人听的
// 通道(测试要据此断言「下次尝试时刻不变」)。
type openVikingHealTimer interface {
	C() <-chan time.Time
	Stop() bool
}

// openVikingRealTimer time.Timer 的接口包装。
type openVikingRealTimer struct{ t *time.Timer }

func (r openVikingRealTimer) C() <-chan time.Time { return r.t.C }
func (r openVikingRealTimer) Stop() bool          { return r.t.Stop() }

// openVikingWakeSlot 待处理唤醒槽:非阻塞,容量 1。合并规则——外部唤醒可以顶替
// 槽里已排队的 ticker 唤醒;ticker 唤醒不顶替外部唤醒(丢弃)。
type openVikingWakeSlot struct {
	mu      sync.Mutex
	pending *openVikingWake
	notify  chan struct{}
}

func newOpenVikingWakeSlot() *openVikingWakeSlot {
	return &openVikingWakeSlot{notify: make(chan struct{}, 1)}
}

func (s *openVikingWakeSlot) put(w openVikingWake) {
	s.mu.Lock()
	if s.pending != nil && s.pending.kind == openVikingWakeExternal && w.kind == openVikingWakeTicker {
		s.mu.Unlock()
		return
	}
	s.pending = &w
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// take 取空槽(循环被唤醒时先取空,再判类别与循环状态)。
func (s *openVikingWakeSlot) take() (openVikingWake, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		return openVikingWake{}, false
	}
	w := *s.pending
	s.pending = nil
	return w, true
}

func (s *openVikingWakeSlot) notifyCh() <-chan struct{} { return s.notify }

// openVikingHealWakeSink 唤醒落点:生产=进程级槽;测试换成自建槽(「用真实拨测
// 函数跑一轮」的用例要能断言真实拨测不产生唤醒)。
var openVikingHealWakeSink = newOpenVikingWakeSlot()

// wakeOpenVikingHeal 唤醒自愈循环(非阻塞)。外部唤醒五处:boot、登录、apply、
// purge 成功、capture 收到 401 或 403;周期 ticker 用 openVikingWakeTicker。
func wakeOpenVikingHeal(kind openVikingWakeKind) {
	openVikingHealWakeSink.put(openVikingWake{kind: kind})
}

// openVikingHealAttempt 循环眼里的一次尝试结论。result 为空 = 未产生结果(被
// 取代),循环状态保持不变。
type openVikingHealAttempt struct {
	result     openVikingAttemptResult
	byoSurface string
	err        string
}

func (a openVikingHealAttempt) waiting() bool {
	return a.result == openVikingResultOK || a.result == openVikingResultBYO || a.result == openVikingResultOff
}

// openVikingHealDeps 循环的可注入依赖(spec §5.1 第 9 条)。
type openVikingHealDeps struct {
	// attempt 执行一次接线尝试并返回其结论。
	attempt func() openVikingHealAttempt
	// probe 尝试后的拨测(只更新状态;生产=openvikingProbeTick,不含唤醒)。
	probe func()
	// stateFn 当前 wiring_state(日志判定「状态翻转」用)。
	stateFn func() string
	// recFn 重读共享记录(去重跳过后据此决定等待还是继续退避)。
	recFn func() openVikingHealAttempt
	// slot 唤醒槽。
	slot *openVikingWakeSlot
	// backoffs 退避阶梯;minGap 两次尝试之间的最短间隔。
	backoffs []time.Duration
	minGap   time.Duration
	// newTimer 定时器(生产=time.NewTimer);now 时钟。
	newTimer func(d time.Duration) openVikingHealTimer
	now      func() time.Time
	// onRound 每轮处理完毕的回调(测试同步点;生产为 nil)。
	onRound  func()
	info     func(msg string)
	warn     func(msg string)
	errorLog func(msg string)
}

// openVikingHealDepsForProduction 生产依赖。
func openVikingHealDepsForProduction() openVikingHealDeps {
	rec := func() openVikingHealAttempt {
		r := openVikingRecordLoad()
		return openVikingHealAttempt{result: r.result, byoSurface: r.byoSurface, err: r.lastError}
	}
	return openVikingHealDeps{
		attempt: func() openVikingHealAttempt {
			if out := openVikingAttemptOnce(false); out.Superseded {
				return openVikingHealAttempt{} // 被取代:未产生结果
			}
			return rec()
		},
		probe:    openvikingProbeTick,
		stateFn:  func() string { return deriveOpenVikingWiringState(openVikingLoadWiringSnapshot(mcpRegistryHome())) },
		recFn:    rec,
		slot:     openVikingHealWakeSink,
		backoffs: openVikingHealBackoffs,
		minGap:   openVikingHealMinGap,
		newTimer: func(d time.Duration) openVikingHealTimer { return openVikingRealTimer{t: time.NewTimer(d)} },
		now:      time.Now,
		info:     func(msg string) { logger.Info(msg) },
		warn:     func(msg string) { logger.Warn(msg) },
		errorLog: func(msg string) { logger.Error(msg) },
	}
}

var openVikingHealStart sync.Once

// StartOpenVikingHeal 启动自愈循环(进程级一次;boot 挂点 agentruntime/server.go,
// 替换此前对单次接线的直接调用)。Start* 只负责拉起,循环本体是 ctx 驱动的
// openVikingHealLoop——测试只跑循环本体并用 ctx 取消结束,不调用本函数(后台
// 循环不得与测试里的家目录替换并发)。
func StartOpenVikingHeal() {
	openVikingHealStart.Do(func() {
		go openVikingHealLoop(context.Background(), openVikingHealDepsForProduction())
	})
}

// openVikingHealRun 循环的可变状态。
type openVikingHealRun struct {
	d openVikingHealDeps
	// started:首试是否已做(首试不等唤醒)。
	started bool
	// waiting:最近结果为 ok / byo / off,处于等待态。
	waiting bool
	// backoffIdx 当前退避档(-1 = 未在退避中);backoffTimer/backoffAt 退避定时器
	// 与应触发时刻。
	backoffIdx   int
	backoffTimer openVikingHealTimer
	backoffAt    time.Time
	// delayed/delayTimer:距上一次尝试不足最短间隔而延后执行的唤醒。
	delayed       *openVikingWake
	delayTimer    openVikingHealTimer
	lastAttemptAt time.Time
	// processed 已处理到的尝试序号 P(去重参照)。
	processed uint64
	// 日志记忆:上一轮的结果 / 原因 / 接线状态,以及本退避周期是否已打到顶日志。
	prevResult openVikingAttemptResult
	prevErr    string
	prevState  string
	capLogged  bool
}

// openVikingHealLoop 循环本体。ctx 取消即退出。
func openVikingHealLoop(ctx context.Context, d openVikingHealDeps) {
	r := &openVikingHealRun{d: d, backoffIdx: -1, processed: openVikingAttemptSeq.Load()}
	r.prevState = r.safeState()
	for {
		keepGoing := true
		func() {
			// 整轮包 recover:panic 记 Error 后继续下一轮,不能让 runtime 进程崩溃。
			defer func() {
				if rec := recover(); rec != nil {
					d.errorLog(fmt.Sprintf("openviking: heal loop panic recovered(继续下一轮): %v", rec))
					r.panicBackoff()
				}
				r.settled() // 每轮结束的同步点(panic 轮也算一轮)
			}()
			keepGoing = r.round(ctx)
		}()
		if !keepGoing {
			return
		}
	}
}

// safeState 读接线状态。循环初始化在 round 之外、没有整轮 recover 兜底,判定用
// 的辅助读点自己兜一层,不容许 panic 拖垮 goroutine。
func (r *openVikingHealRun) safeState() (s string) {
	defer func() {
		if rec := recover(); rec != nil {
			r.d.errorLog(fmt.Sprintf("openviking: heal state read panic recovered: %v", rec))
			s = ""
		}
	}()
	return r.d.stateFn()
}

// round 一轮:首试 / 处理一次唤醒或定时器。返回 false = ctx 已取消。
func (r *openVikingHealRun) round(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	if !r.started {
		r.started = true
		r.doAttempt()
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-r.d.slot.notifyCh():
		if w, ok := r.d.slot.take(); ok {
			r.onWake(w)
		}
	case <-chOf(r.backoffTimer):
		r.backoffTimer = nil
		r.doAttempt()
	case <-chOf(r.delayTimer):
		r.delayTimer = nil
		w := *r.delayed
		r.delayed = nil
		r.executeWake(w)
	}
	return true
}

// chOf 定时器通道(nil 安全:select 里 nil 通道永久阻塞,等于没有这个定时器)。
func chOf(t openVikingHealTimer) <-chan time.Time {
	if t == nil {
		return nil
	}
	return t.C()
}

// stopTimer 停掉并丢弃一个定时器。
func stopTimer(t openVikingHealTimer) {
	if t != nil {
		t.Stop()
	}
}

func (r *openVikingHealRun) settled() {
	if r.d.onRound != nil {
		r.d.onRound()
	}
}

// doAttempt 执行一次尝试:P 置为当前全局序号 S;尝试后的拨测只更新状态,不发
// 唤醒;再按结果决定等待还是退避。
func (r *openVikingHealRun) doAttempt() {
	// 开尝试前丢弃槽里排队的 ticker 唤醒:它们描述的是尝试前的注册表现状,
	// 本次尝试结束后周期 ticker 自然会再评估。外部唤醒不是过期信息,放回去。
	for {
		w, ok := r.d.slot.take()
		if !ok {
			break
		}
		if w.kind == openVikingWakeExternal {
			r.d.slot.put(w)
			break
		}
	}
	a := openVikingHealAttempt{}
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				r.d.errorLog(fmt.Sprintf("openviking: heal attempt panic recovered: %v", rec))
				a = openVikingHealAttempt{result: openVikingResultFailed, err: fmt.Sprintf("panic: %v", rec)}
			}
		}()
		a = r.d.attempt()
	}()
	r.processed = openVikingAttemptSeq.Load()
	r.lastAttemptAt = r.d.now()
	r.d.probe()
	r.applyResult(a)
}

// applyResult 按结果进入等待或退避,并产出日志。
func (r *openVikingHealRun) applyResult(a openVikingHealAttempt) {
	now := r.d.now()
	stopTimer(r.backoffTimer)
	r.backoffTimer = nil
	switch {
	case a.result == "":
		// 未产生结果(被取代):状态保持;退避中的按原定时刻重新武装。
		if !r.waiting && r.backoffIdx >= 0 {
			r.armBackoffUntil(r.backoffAt)
		}
		return
	case a.waiting():
		r.waiting = true
		r.backoffIdx = -1
		r.capLogged = false
	default:
		r.waiting = false
		if r.backoffIdx < len(r.d.backoffs)-1 {
			r.backoffIdx++
		}
		r.armBackoffUntil(now.Add(r.d.backoffs[r.backoffIdx]))
	}
	r.emitLogs(a)
	r.prevResult, r.prevErr = a.result, a.err
}

func (r *openVikingHealRun) armBackoffUntil(t time.Time) {
	stopTimer(r.backoffTimer)
	d := t.Sub(r.d.now())
	if d < time.Millisecond {
		d = time.Millisecond
	}
	r.backoffAt = t
	r.backoffTimer = r.d.newTimer(d)
}

// clearBackoff 退避归零(档位、定时器、到顶日志记忆)。之后若再失败,从第一档
// 重新起算——外部唤醒「归零退避、立即重试」靠它。
func (r *openVikingHealRun) clearBackoff() {
	stopTimer(r.backoffTimer)
	r.backoffTimer = nil
	r.capLogged = false
	r.backoffIdx = -1
}

// scheduleFirstBackoff 归零后仍处退避态(去重跳过、读到的是别人的失败结果):
// 从第一档起算,由退避重试补回。
func (r *openVikingHealRun) scheduleFirstBackoff() {
	r.backoffIdx = 0
	r.armBackoffUntil(r.d.now().Add(r.d.backoffs[0]))
}

// panicBackoff 兜底:一轮 panic 后按最长档退避,防 panic 成热循环。
func (r *openVikingHealRun) panicBackoff() {
	r.started = true
	if r.backoffTimer == nil {
		r.backoffTimer = r.d.newTimer(r.d.backoffs[len(r.d.backoffs)-1])
	}
}

// onWake 收到唤醒:距上一次尝试不足最短间隔则延后到满间隔执行(不丢弃,外部
// 唤醒不被 ticker 顶替);否则立即处理。
func (r *openVikingHealRun) onWake(w openVikingWake) {
	gap := r.lastAttemptAt.Add(r.d.minGap).Sub(r.d.now())
	if gap <= 0 {
		r.executeWake(w)
		return
	}
	if r.delayed != nil && r.delayed.kind == openVikingWakeExternal && w.kind == openVikingWakeTicker {
		return
	}
	stopTimer(r.delayTimer)
	r.delayed = &w
	r.delayTimer = r.d.newTimer(gap)
}

// executeWake 真正执行一次唤醒前后的判定。
func (r *openVikingHealRun) executeWake(w openVikingWake) {
	// 按类别与当时的循环状态重判:ticker 唤醒此刻仍处退避态则丢弃,档位与下次
	// 尝试时刻都不动。
	if w.kind == openVikingWakeTicker && !r.waiting {
		return
	}
	// 去重:期间有别的尝试完成过(例如 apply 自己刚做过)→ P 置为 S,只归零退避,
	// 不重复尝试——这次唤醒到此为止;按记录的最新结果重新读状态,决定等待还是
	// 继续退避。
	if s := openVikingAttemptSeq.Load(); s > r.processed {
		r.processed = s
		if a := r.d.recFn(); a.result != "" {
			r.waiting = a.waiting()
		}
		r.clearBackoff()
		if !r.waiting {
			r.scheduleFirstBackoff()
		}
		return
	}
	r.clearBackoff()
	r.doAttempt()
}

// openVikingHealLogDecision 一次尝试结束后该打哪些日志(纯函数判定)。
type openVikingHealLogDecision struct {
	// stateChanged 接线状态翻转 → 一条 Info。
	stateChanged bool
	// warnFailure 失败要打 Warn:首次失败 / 失败原因变化 / 退避首次到顶。
	warnFailure bool
	// capReached 本次把退避打到了顶档(且本周期还没为此打过日志)。
	capReached bool
}

// decideOpenVikingHealLogs 日志判定纯函数(spec §5.1 第 7 条):
//   - 接线状态变化 → Info;
//   - 失败(failed / partial)仅在首次失败、原因变化、退避首次到顶时 Warn,其余
//     重试静默、只更新时间。
//
// 「首次失败」看的是上一轮的尝试结果而不是接线状态:注册表已对齐时重刷 key
// 连续失败,接线状态一直是 ok,若按状态判就会每次都算「首次」。
func decideOpenVikingHealLogs(prevResult, newResult openVikingAttemptResult, prevState, newState, prevErr, newErr string, justCapped bool) openVikingHealLogDecision {
	d := openVikingHealLogDecision{stateChanged: prevState != newState}
	failing := newResult == openVikingResultFailed || newResult == openVikingResultPartial
	wasFailing := prevResult == openVikingResultFailed || prevResult == openVikingResultPartial
	d.capReached = failing && justCapped
	d.warnFailure = failing && (!wasFailing || prevErr != newErr || d.capReached)
	return d
}

// emitLogs 由纯函数判定后输出;off 的日志是「已按配置移除托管条目」,进入 BYO 态
// 说明是哪一处、为什么没动。
func (r *openVikingHealRun) emitLogs(a openVikingHealAttempt) {
	newState := r.safeState()
	justCapped := !a.waiting() && a.result != "" && r.backoffIdx == len(r.d.backoffs)-1 && !r.capLogged
	dec := decideOpenVikingHealLogs(r.prevResult, a.result, r.prevState, newState, r.prevErr, a.err, justCapped)
	if dec.capReached {
		r.capLogged = true
	}
	if dec.stateChanged {
		switch newState {
		case openVikingWiringOff:
			r.d.info(fmt.Sprintf("openviking: 接线状态 %s → off(已按配置移除托管条目)", r.prevState))
		case openVikingWiringBYO:
			r.d.info(fmt.Sprintf("openviking: 接线状态 %s → byo(%s 条目为自带配置,平台未接管)", r.prevState, a.byoSurface))
		default:
			r.d.info(fmt.Sprintf("openviking: 接线状态 %s → %s", r.prevState, newState))
		}
	}
	if dec.warnFailure {
		if dec.capReached {
			r.d.warn(fmt.Sprintf("openviking: 接线持续失败且退避已到顶,之后每 %s 重试一次: %s", r.d.backoffs[len(r.d.backoffs)-1], a.err))
		} else {
			r.d.warn(fmt.Sprintf("openviking: 接线未完成(%s): %s;将在 %s 后重试", a.result, a.err, r.d.backoffs[r.backoffIdx]))
		}
	}
	r.prevState = newState
}

// openVikingTickerWakeDue 周期 ticker 的两个唤醒条件(spec §5.1 第 4 条),纯函数:
//   - ① 已启用但注册表未对齐(条目被从 MCP 页删除、停用或改动);
//   - ② 已启用、注册表已对齐、last_ok_at 非空且已超过复核周期(低频凭据复核,
//     让被吊销的 key 在没有对话的设备上一天内自愈)。
func openVikingTickerWakeDue(snap openVikingWiringSnapshot, now time.Time) bool {
	if !snap.enabled {
		return false
	}
	if !snap.regAligned {
		return true
	}
	if snap.lastOKAt == "" {
		return false
	}
	lastOK, err := time.Parse(time.RFC3339, snap.lastOKAt)
	return err == nil && now.Sub(lastOK) > openVikingHealRecheck
}

// openvikingPeriodicTick 周期 ticker 的一轮(含 boot 首探):先拨测(只更新状态),
// 再按两个条件发 ticker 唤醒。「未对齐唤醒」只从这里发出——尝试后的拨测与
// apply 后的异步拨测走 openvikingProbeTick,不带唤醒,防自激。
func openvikingPeriodicTick() {
	openvikingProbeTick()
	if openVikingTickerWakeDue(openVikingLoadWiringSnapshot(mcpRegistryHome()), time.Now()) {
		wakeOpenVikingHeal(openVikingWakeTicker)
	}
}

````

- [ ] 5.4 **写实现(二)**:`app/http/services/agent_openviking.go` 三处。

  (a) 把 Task 4 留下的两个薄封装(从注释 `// EnsureOpenVikingMatchesConfig 单次接线` 到 `ApplyOpenVikingNow` 的注释之前):

````go
// EnsureOpenVikingMatchesConfig 单次接线(agentHome 注入),只 Warn 不阻断。
func EnsureOpenVikingMatchesConfig() {
	if err := EnsureOpenVikingMatchesConfigForTest(agentHome()); err != nil {
		logger.Warn(fmt.Sprintf("openviking: startup heal failed (不阻断 boot,修复后下次启动补齐): %v", err))
	}
}

// EnsureOpenVikingMatchesConfigForTest home 可注入的单次接线;failed / partial
// 返回原因,ok / byo / off 返回 nil。
func EnsureOpenVikingMatchesConfigForTest(home string) error {
	out := openVikingAttempt(home, openVikingDefaultDeps(), false)
	if out.Superseded {
		return nil
	}
	return out.errForCaller()
}

````

  整段替换为生产入口:

````go
// openVikingAttemptOnce 生产入口:生产依赖 + agentHome(自愈循环与 apply 共用)。
func openVikingAttemptOnce(takeOver bool) openVikingAttemptOutcome {
	return openVikingAttempt(agentHome(), openVikingDefaultDeps(), takeOver)
}

````

  (b) 函数 `ApplyOpenVikingNow` 里的这一行:

```go
	out := openVikingAttempt(agentHome(), openVikingDefaultDeps(), false)
```

  改为:

```go
	out := openVikingAttemptOnce(false)
```

  (c) 函数 `OpenVikingPurge`(purge 成功后唤醒自愈循环——托管模式重新取 credential 拿到新 key,三处改写):

````go
// OpenVikingPurge 门禁 + 远端调用。
func (s *AgentService) OpenVikingPurge() error {
	cfg := config.GetGlobalConfig()
	if cfg.EffectiveOpenVikingEnabled() && cfg.EffectiveOpenVikingMode() == config.OpenVikingModeBYO {
		return &OpenVikingPurgeStatusError{Status: http.StatusBadRequest, Text: "byo_not_supported"}
	}
	if err := openvikingPurgeRemoteImpl(); err != nil {
		return err
	}
	// purge 成功后唤醒自愈循环(spec §5.1 外部唤醒之一):托管模式重新取
	// credential 拿到新 key,三处改写。
	wakeOpenVikingHeal(openVikingWakeExternal)
	return nil
}

````

- [ ] 5.5 **写实现(三)**:`app/http/services/agent_openviking_capture.go` 两处。

  (a) 把 `StartOpenVikingProbe`(HEAD 第 186–199 行,连同注释):

````go
// StartOpenVikingProbe 启动拨测循环(boot 挂点;进程级一次)。首探即时(不等
// 首个 10m tick——否则前 10 分钟卡面恒「未探测」,审计批补)。
func StartOpenVikingProbe() {
	openVikingProbeStart.Do(func() {
		go func() {
			openvikingProbeTick()
			ticker := time.NewTicker(openVikingProbeInterval)
			defer ticker.Stop()
			for range ticker.C {
				openvikingProbeTick()
			}
		}()
	})
}

````

  整段替换为:

````go
// StartOpenVikingProbe 启动拨测循环(boot 挂点;进程级一次)。首探即时(不等
// 首个 10m tick——否则前 10 分钟卡面恒「未探测」,审计批补)。
func StartOpenVikingProbe() {
	openVikingProbeStart.Do(func() {
		go func() {
			openvikingPeriodicTick() // boot 首探:拨测 + 周期 ticker 的唤醒条件
			ticker := time.NewTicker(openVikingProbeInterval)
			defer ticker.Stop()
			for range ticker.C {
				openvikingPeriodicTick()
			}
		}()
	})
}

````

  (b) 函数 `openvikingProbeTick` 上方的一行注释:

````go
// openvikingProbeTick 单轮拨测(测试注入点):未启用/无条目 → 状态复位跳过。

````

  替换为:

````go
// openvikingProbeTick 单轮拨测(测试注入点):未启用/无条目 → 状态复位跳过。
// 只更新状态,不发唤醒——自愈循环每次尝试之后与 apply 的异步拨测都调它;唤醒
// 条件只在 openvikingPeriodicTick(周期 ticker)里评估,防「失败 → 拨测发现未
// 对齐 → 唤醒 → 重试」自激成环。

````

- [ ] 5.6 **写实现(四)**:`app/http/services/agent_service.go`,函数 `SyncNowWithUserContext`。把 `authChanged` 分支(origin/master 第 1064–1072 行):

````go
	if authChanged {
		s.PushSessionRefresh()
		// OpenViking 托管接线补跑(2026-11-26 默认开翻转):boot 挂点
		// (agentruntime/server.go)早于 owner 推送凭据,user-agent 首个登录
		// 周期内 boot ensure 必然空手而归;凭据落地后补一次,「出厂即接线」
		// 才对从未手动保存过卡片的设备成立。只 Warn 不阻断 sync;幂等
		// (ensure 注册表对齐,managed 铸 key lazy-mint 铸一次存一次)。
		go EnsureOpenVikingMatchesConfig()
	}

````

  整段替换为(登录后的补跑改为唤醒):

````go
	if authChanged {
		s.PushSessionRefresh()
		// OpenViking 托管接线补跑(2026-11-26 默认开翻转):boot 挂点早于 owner
		// 推送凭据,首个登录周期内 boot 首试必然空手而归;凭据落地后唤醒自愈
		// 循环立即重试(批次 1 spec §5.1:补跑改为唤醒,归零退避)。非阻塞,不
		// 阻断 sync;幂等。
		wakeOpenVikingHeal(openVikingWakeExternal)
	}

````

- [ ] 5.7 **写实现(五)**:`app/agentruntime/server.go` 两处。

  (a) 函数 `StartLocalServer` 的 boot 挂点(origin/master 第 115–119 行;并入隐私分支后行号不变):

````go
	// OpenViking 跨设备记忆面自愈(spec Phase2 §7.2):按 customer.openviking
	// 对齐注册表+claude.json+codex 托管块。默认开(2026-11-26 产品拍板;
	// 显式 false=清理对齐);managed 凭据端点未就绪时按增强层失败语义跳过
	// 本 boot。只 Warn 不阻断启动。
	services.EnsureOpenVikingMatchesConfig()

````

  整段替换为:

````go
	// OpenViking 跨设备记忆面自愈(批次 1 spec §5.1):独立退避循环,首试即做,
	// 失败按 30s→10m 退避重试,登录/apply/purge/capture 401 唤醒立即重试。此前
	// 是 boot 单次 ensure——失败一次即长期空转。循环体自带 recover,不阻断启动。
	services.StartOpenVikingHeal()

````

  (b) 函数 `registerAgentRoutes` 里 OpenViking 路由的注释(origin/master 第 297 行是单行写法;并入隐私分支后改写成两行,在第 297–298 行——以并入后的两行形态为准)——原注释还写着本批退役的 `EnsureOpenVikingMatchesConfig`:

````go
	// §7.5/§7.7):状态/拨测/对齐真身住本 runtime(boot 处
	// StartOpenVikingProbe/EnsureOpenVikingMatchesConfig 在此),core routes.go

````

  替换为:

````go
	// §7.5/§7.7):状态/拨测/对齐真身住本 runtime(boot 处 StartOpenVikingProbe/
	// StartOpenVikingHeal 在此),core routes.go

````

- [ ] 5.8 跑测试确认通过:

```bash
gofmt -l app/http/services/agent_openviking_heal.go app/http/services/agent_openviking_heal_test.go app/http/services/agent_openviking.go app/http/services/agent_openviking_capture.go app/http/services/agent_service.go app/agentruntime/server.go
go vet ./app/http/services/ ./app/agentruntime/
go test ./app/http/services/ -run 'OpenVikingHealLoop|OpenVikingWakeSlotMerge|DecideOpenVikingHealLogs|OpenVikingPeriodicTickRecheck|OpenVikingPurgeSuccessWakesHeal' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|EffectiveOpenViking|CustomerDeepMergePreservesOpenViking|AliangMCP|ClaudeTierMCP' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|EffectiveOpenViking|CustomerDeepMergePreservesOpenViking|AliangMCP|ClaudeTierMCP' -count=1
go test ./app/agentruntime/ -count=1
go test ./app/http/services/ -race -count=15 -run 'OpenVikingHealLoop|OpenVikingWakeSlotMerge|OpenVikingPeriodicTickRecheck|OpenVikingPurgeSuccessWakesHeal'
```

预期:gofmt 无输出(`agent_service.go` 的 4 行预存漂移按执行前置「gofmt 范围」用 `gofmt -w app/http/services/agent_service.go` 一并理顺);vet 无输出;第一个计数 `19`;第二个计数 `119`;两条 `ok  	aliang.one/nursorgate/app/http/services	<耗时>`;`./app/agentruntime/` 仅允许 origin/master 预存红 `TestAgentRouteParityBetweenCoreAndUserAgent`(`/api/agent/capabilities`,见执行前置);`-race -count=15` 那条同样 `ok`。

- [ ] 5.9 对照 spec §8「自愈循环」自查:

| spec §8 要求 | 用例 |
|---|---|
| 首试即成不再重试 | `TestOpenVikingHealLoopFirstSuccessWaits` |
| `failed` 与 `partial` 逐档退避(到顶后恒为最后一档) | `TestOpenVikingHealLoopBackoffLadder` |
| `ok` / `byo` / `off` 进入等待 | `TestOpenVikingHealLoopWaitingStates` |
| 等待中被唤醒立即尝试(最短间隔内延后到满间隔) | `TestOpenVikingHealLoopWakeWhileWaiting` |
| 外部唤醒归零退避 | `TestOpenVikingHealLoopExternalWakeResetsBackoff` |
| 退避中收到 ticker 唤醒不重试、档位与下次尝试时刻不变 | `TestOpenVikingHealLoopTickerWakeIgnoredInBackoff` |
| 持续失败 30 分钟内尝试次数不超过纯退避阶梯 | `TestOpenVikingHealLoopTickerDoesNotResetBackoffOver30Min` |
| 低频凭据复核:等待态下距 `last_ok_at` 超过 24 小时触发;`last_ok_at` 为空不触发 | `TestOpenVikingHealLoopLowFrequencyRecheck`、`TestOpenVikingPeriodicTickRecheck` |
| 最短间隔内的唤醒延后、执行前再判去重与类别(延后期间进入退避态的 ticker 唤醒被丢弃) | `TestOpenVikingHealLoopDelayedTickerRejudged` |
| 唤醒槽合并:外部顶替 ticker,ticker 不顶替外部 | `TestOpenVikingWakeSlotMerge` |
| 去重:apply 的唤醒被消费后,其后一次 capture 401 的唤醒仍触发尝试 | `TestOpenVikingHealLoopDedupeConsumesOnce`、`TestOpenVikingHealLoopDedupeRereadsState` |
| 用真实拨测函数跑「尝试失败 → 尝试后拨测」,断言不产生唤醒、退避照常推进 | `TestOpenVikingHealLoopRealProbeDoesNotWake` |
| BYO 命中不算失败 | `TestOpenVikingHealLoopBYOAndOffLogs` |
| 日志判定纯函数(状态翻转才打、原因变化才打、到顶打一次) | `DecideOpenVikingHealLogs` 的 `TestDecideOpenVikingHealLogs`、循环级 `TestOpenVikingHealLoopLogCadence` |
| 循环体 panic 被兜住并继续下一轮 | `TestOpenVikingHealLoopRecoversPanic` |
| purge 成功后唤醒 | `TestOpenVikingPurgeSuccessWakesHeal` |

- [ ] 5.10 提交检查点。涉及文件:`app/http/services/agent_openviking_heal.go`、`agent_openviking_heal_test.go`、`agent_openviking.go`、`agent_openviking_capture.go`、`agent_service.go`、`app/agentruntime/server.go`。拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add app/http/services/agent_openviking_heal.go app/http/services/agent_openviking_heal_test.go app/http/services/agent_openviking.go app/http/services/agent_openviking_capture.go app/http/services/agent_service.go app/agentruntime/server.go
git commit -m "$(cat <<'EOF'
新增:OpenViking 自愈循环与唤醒——退避 30s 到 10 分钟,外部唤醒归零,周期 ticker 仅等待态生效

OpenViking 批次 1 spec §5.1。此前 ensure 只在 boot、登录补跑、重存卡片三处触发,
失败只 Warn,长驻进程失败一次即长期空转。循环 ctx 驱动、依赖全可注入:立即首试,
failed/partial 按阶梯退避;外部唤醒(登录/apply/purge/capture 401)归零退避立即
重试,周期 ticker 的唤醒(未对齐、距 last_ok_at 超 24 小时的低频凭据复核)只在
等待态触发,防持续失败的设备退避被周期性归零。尝试后的拨测只更新状态不发唤醒,
防自激成环;唤醒带类别、槽容量 1、按全局尝试序号去重;日志只在状态翻转/首次失败/
原因变化/退避到顶时产生。boot 挂点由单次 ensure 换成 StartOpenVikingHeal,登录补跑
改为唤醒;purge 成功后唤醒。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 6: apply 载荷与记忆开关 apply

卡片开关此前保存后只在 core 进程更新内存,runtime 进程的配置是启动快照,而 OpenViking apply 端点不带载荷——切模式或关闭要等 agent 重启。本任务让 apply 的请求体携带刚保存的配置段(载荷即真相),runtime 同步进本进程内存后再接线;并新增「记忆」总开关的 apply 端点,挂在 `AgentHandler` 上经代理转发到 runtime(capture 在 runtime;无状态的 `AgentMemoryHandler` 没有代理面,core 会本地应答)。

**(a) `POST /api/agent/openviking/apply` 请求体分类(spec §5.3):**

| 请求体 | 行为 |
|---|---|
| 缺失、空、EOF、`{}`、`{"openviking": null}`、`{"openviking": {}}` | 旧行为:读 runtime 内存配置,**不得 400**(core 与 agent 可能混版;空对象也归这一类,免得把卡片自带用户的 runtime 意外切成默认托管) |
| `{"openviking": {...}}`(至少一个字段) | 载荷即真相:`mode` 去空白、不区分大小写归一为 `managed` / `byo`,空串按 `managed`,其它值 400;`enabled` 缺省按「默认开」;深拷贝后同步进内存 |
| `{"take_over": true}`,可同时带 `openviking` 段 | 先判「未启用」(按载荷与内存配置合成后的有效值),未启用则 400 且不动内存;通过后同步内存(若有),再按同步后的配置接线并跳过 BYO 判定 |
| 非法 JSON | 400 |

处理顺序:同步内存 → 同步执行一次接线尝试并记录结果 → 发出唤醒(循环按去重规则只归零退避)→ **异步**拨测一次(只更新状态)→ 返回与 GET status 相同的结构。结果 `failed` → HTTP 500 + 原因;`partial` / `byo` → 200,卡片琥珀。

**(b) `POST /api/agent/memory/apply`**:请求体 `{"memory_enabled": false}`。`true` / `false` → runtime 内存中 `Customer.AgentCore.MemoryEnabled` 置为该值(三层浅拷贝后换指针);缺省或 `null` → 不改内存值(「跟随默认」无法清除已落盘的显式值,此时改内存会漂移);返回 `{memory_enabled_effective: bool}`;runtime 与 core 代理双注册。

**Files:**
- Modify:`app/http/services/agent_openviking.go` —— 两处:`openVikingAttemptOnce` 一段、函数 `ApplyOpenVikingNow`
- Create:`app/http/services/agent_memory_apply.go`
- Test:`app/http/services/agent_openviking_apply_test.go`、`app/http/services/agent_memory_apply_test.go`、`app/http/handlers/agent_openviking_apply_handler_test.go`(三个新建)
- Modify:`app/http/handlers/agent_handler.go` —— 函数 `HandleOpenVikingApply`(origin/master 第 1084–1099 行;并入隐私分支后为第 1085–1100 行),并在其后新增 `HandleAgentMemoryApply`
- Modify:`app/http/routes/routes.go` —— `register("GET /api/agent/memory/projects", …)`(origin/master 第 446 行;并入隐私分支后为第 450 行)之后
- Modify:`app/agentruntime/server.go` —— `mux.HandleFunc("GET /api/agent/memory/projects", …)`(origin/master 第 332 行;并入隐私分支后为第 335 行)之后

**步骤:**

- [ ] 6.1 **先写失败测试(一)**。新建 `app/http/services/agent_openviking_apply_test.go`:

````go
package services

// OpenViking apply 载荷与记忆开关 apply(批次 1 spec §5.3、§8「apply」「记忆开关
// apply」)。

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"aliang.one/nursorgate/processor/config"
)

// openVikingApplyIsolated apply 用例夹具:假家目录、不出网的生产依赖、唤醒与
// 异步拨测落点换成可观测的桩。
type openVikingApplyIsolated struct {
	home   string
	h      *openVikingHarness
	slot   *openVikingWakeSlot
	probes int
	mu     sync.Mutex
}

func setupOpenVikingApply(t *testing.T) *openVikingApplyIsolated {
	t.Helper()
	openVikingIsolated(t)
	a := &openVikingApplyIsolated{home: t.TempDir(), slot: newOpenVikingWakeSlot()}
	useOpenVikingHome(t, a.home)
	a.h = newOpenVikingHarness(a.home)
	oldDeps := openVikingProdDeps
	openVikingProdDeps = a.h.deps
	oldSink := openVikingHealWakeSink
	openVikingHealWakeSink = a.slot
	oldProbe := openVikingApplyAsyncProbe
	openVikingApplyAsyncProbe = func() { a.mu.Lock(); a.probes++; a.mu.Unlock() }
	t.Cleanup(func() {
		openVikingProdDeps = oldDeps
		openVikingHealWakeSink = oldSink
		openVikingApplyAsyncProbe = oldProbe
	})
	return a
}

func (a *openVikingApplyIsolated) probeCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.probes
}

// 请求体分类表逐行。
func TestDecodeOpenVikingApplyBodyTable(t *testing.T) {
	legacy := func(name, body string) {
		t.Run(name, func(t *testing.T) {
			req, err := DecodeOpenVikingApplyBody([]byte(body))
			if err != nil {
				t.Fatalf("不得 400: %v", err)
			}
			if req.OpenViking != nil {
				t.Fatalf("应归入无载荷(旧行为): %+v", req)
			}
		})
	}
	legacy("空字节串(缺失)", "")
	legacy("EOF/纯空白", "  \n\t")
	legacy("空对象", `{}`)
	legacy("null 段", `{"openviking": null}`)
	legacy("空段", `{"openviking": {}}`)
	legacy("段内只有空值字段", `{"openviking": {"mode": "", "endpoint": "", "api_key": ""}}`)

	t.Run("带字段的段=载荷", func(t *testing.T) {
		req, err := DecodeOpenVikingApplyBody([]byte(`{"openviking": {"enabled": false, "mode": "byo", "endpoint": " https://x/mcp ", "api_key": "k"}}`))
		if err != nil {
			t.Fatal(err)
		}
		ov := req.OpenViking
		if ov == nil || ov.Enabled == nil || *ov.Enabled || ov.Mode != config.OpenVikingModeBYO || ov.APIKey != "k" {
			t.Fatalf("载荷不符: %+v", ov)
		}
	})
	t.Run("mode 归一:空串按 managed、大小写不敏感、去空白", func(t *testing.T) {
		for in, want := range map[string]string{"": "managed", "  ByO ": "byo", "MANAGED": "managed"} {
			// 段里再带一个字段,才算「至少一个字段」的载荷(全零值段归无载荷)
			req, err := DecodeOpenVikingApplyBody([]byte(`{"openviking": {"enabled": true, "mode": "` + in + `"}}`))
			if err != nil || req.OpenViking == nil || req.OpenViking.Mode != want {
				t.Fatalf("mode %q 归一不符: req=%+v err=%v", in, req, err)
			}
		}
	})
	t.Run("非法 mode 400", func(t *testing.T) {
		_, err := DecodeOpenVikingApplyBody([]byte(`{"openviking": {"mode": "wat"}}`))
		var ae *OpenVikingApplyError
		if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
			t.Fatalf("非法 mode 必须 400: %v", err)
		}
	})
	t.Run("非法 JSON 400", func(t *testing.T) {
		_, err := DecodeOpenVikingApplyBody([]byte(`{"openviking": `))
		var ae *OpenVikingApplyError
		if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
			t.Fatalf("非法 JSON 必须 400: %v", err)
		}
	})
	t.Run("载荷与 take_over 同时出现", func(t *testing.T) {
		req, err := DecodeOpenVikingApplyBody([]byte(`{"take_over": true, "openviking": {"enabled": true}}`))
		if err != nil || !req.TakeOver || req.OpenViking == nil {
			t.Fatalf("应同时保留: %+v err=%v", req, err)
		}
	})
	t.Run("只有 take_over", func(t *testing.T) {
		req, err := DecodeOpenVikingApplyBody([]byte(`{"take_over": true}`))
		if err != nil || !req.TakeOver || req.OpenViking != nil {
			t.Fatalf("应只有接管意图: %+v err=%v", req, err)
		}
	})
}

// 带载荷:runtime 以其为准并同步进内存(指针交换,旧指针不被改),接线按载荷落。
func TestApplyOpenVikingNowPayloadIsTruth(t *testing.T) {
	a := setupOpenVikingApply(t)
	setOpenVikingManaged(t) // 内存里是托管;载荷切成卡片自带
	old := config.GetGlobalConfig()
	st, err := GetSharedAgentService().ApplyOpenVikingNow([]byte(`{"openviking": {"enabled": true, "mode": "byo", "endpoint": "https://card.example/mcp", "api_key": "card-key"}}`))
	if err != nil {
		t.Fatalf("apply 应成功: %v", err)
	}
	if st.WiringState != openVikingWiringOK || st.Mode != "byo" {
		t.Fatalf("接线应按载荷完成: %+v", st)
	}
	cur := config.GetGlobalConfig()
	if cur == old {
		t.Fatal("带载荷必须换 Config 指针")
	}
	if ov := openVikingConfigSection(cur); ov == nil || ov.Mode != "byo" || ov.APIKey != "card-key" || ov.Enabled == nil || !*ov.Enabled {
		t.Fatalf("内存配置必须已同步为载荷: %+v", ov)
	}
	if ov := openVikingConfigSection(old); ov == nil || ov.Mode != "" {
		t.Fatalf("旧指针不得被改: %+v", ov)
	}
	if a.h.fetchCount() != 0 {
		t.Fatalf("载荷是卡片自带,不得调 credential 端点: %d", a.h.fetchCount())
	}
	reg := openVikingRegEntry(t, a.home)
	if reg == nil || reg.URL != "https://card.example/mcp" || openVikingRegBearer(reg) != "Bearer card-key" {
		t.Fatalf("三处应按载荷写: %+v", reg)
	}
	if a.probeCount() != 1 {
		t.Fatalf("apply 后应异步拨测一次: %d", a.probeCount())
	}
	if w, ok := a.slot.take(); !ok || w.kind != openVikingWakeExternal {
		t.Fatal("apply 后应发外部唤醒(循环按去重规则只归零退避)")
	}
}

// 不带载荷(空体 / {} / null 段 / 空段)→ 旧行为:读 runtime 内存配置,不动内存指针。
func TestApplyOpenVikingNowLegacyBodyUsesMemoryConfig(t *testing.T) {
	for name, body := range map[string]string{
		"空体": "", "空对象": `{}`, "null 段": `{"openviking": null}`, "空段": `{"openviking": {}}`,
	} {
		t.Run(name, func(t *testing.T) {
			a := setupOpenVikingApply(t)
			setOpenVikingCard(t, "https://memory.example/mcp", "memory-key")
			old := config.GetGlobalConfig()
			st, err := GetSharedAgentService().ApplyOpenVikingNow([]byte(body))
			if err != nil {
				t.Fatalf("不得 400: %v", err)
			}
			if config.GetGlobalConfig() != old {
				t.Fatal("无载荷不得动内存")
			}
			if st.WiringState != openVikingWiringOK {
				t.Fatalf("应按内存配置接线: %+v", st)
			}
			if reg := openVikingRegEntry(t, a.home); reg == nil || openVikingRegBearer(reg) != "Bearer memory-key" {
				t.Fatalf("应使用 runtime 内存配置: %+v", reg)
			}
		})
	}
}

// take_over:先同步载荷再接管,三处改写并清除 byo_surface;未启用时 400 且不动内存。
func TestApplyOpenVikingNowTakeOver(t *testing.T) {
	a := setupOpenVikingApply(t)
	writeOpenVikingClaudeRaw(t, a.home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
	setOpenVikingManaged(t)
	if _, err := GetSharedAgentService().ApplyOpenVikingNow(nil); err != nil {
		t.Fatal(err)
	}
	if rec := openVikingRecordLoad(); rec.byoSurface != openVikingBYOClaude {
		t.Fatalf("前置:应落 BYO(claude): %+v", rec)
	}
	st, err := GetSharedAgentService().ApplyOpenVikingNow([]byte(`{"take_over": true, "openviking": {"enabled": true, "mode": "byo", "endpoint": "https://card.example/mcp", "api_key": "card-key"}}`))
	if err != nil {
		t.Fatalf("接管应成功: %v", err)
	}
	if st.ByoSurface != "" || st.WiringState != openVikingWiringOK || st.Mode != "byo" {
		t.Fatalf("接管必须清除提示态并接线: %+v", st)
	}
	reg := openVikingRegEntry(t, a.home)
	if got := openVikingClaudeBearerOf(t, a.home); got != "Bearer card-key" || openVikingRegBearer(reg) != "Bearer card-key" {
		t.Fatalf("接管必须按同步后的配置改写三处: claude=%q reg=%+v", got, reg)
	}
}

func TestApplyOpenVikingNowTakeOverDisabledBadRequest(t *testing.T) {
	// 载荷配未启用:400,且不动内存(不留半应用状态)
	a := setupOpenVikingApply(t)
	setOpenVikingCard(t, "https://memory.example/mcp", "memory-key")
	old := config.GetGlobalConfig()
	_, err := GetSharedAgentService().ApplyOpenVikingNow([]byte(`{"take_over": true, "openviking": {"enabled": false, "mode": "byo", "api_key": "x"}}`))
	var ae *OpenVikingApplyError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
		t.Fatalf("take_over 配未启用载荷必须 400: %v", err)
	}
	if config.GetGlobalConfig() != old {
		t.Fatal("400 时不得动内存")
	}
	if openVikingRegEntry(t, a.home) != nil {
		t.Fatal("400 时不得接线")
	}

	// 无载荷 + 内存未启用:同样 400
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	old = config.GetGlobalConfig()
	_, err = GetSharedAgentService().ApplyOpenVikingNow([]byte(`{"take_over": true}`))
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
		t.Fatalf("未启用时 take_over 必须 400: %v", err)
	}
	if config.GetGlobalConfig() != old {
		t.Fatal("400 时不得动内存")
	}
}

// 结果映射:partial / byo 不算错误(200);failed 返回 500 错误且状态已记录;被取代
// 按无结果处理。
func TestApplyOpenVikingNowResultMapping(t *testing.T) {
	// failed:注册表条目数到上限 → 500,状态已记录
	a := setupOpenVikingApply(t)
	for i := 0; i < aliangMCPServerMaxCount; i++ { // 注册表条目数到上限 → 写不进
		if err := upsertAliangMCPServerForTest(a.home, fmt.Sprintf("srv-%02d", i), aliangMCPServerEntry{Command: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	setOpenVikingCard(t, "https://card.example/mcp", "k")
	_, err := GetSharedAgentService().ApplyOpenVikingNow(nil)
	var ae *OpenVikingApplyError
	if !errors.As(err, &ae) || ae.Status != http.StatusInternalServerError || ae.Text == "" {
		t.Fatalf("failed 必须 500 + 原因: %v", err)
	}
	if rec := openVikingRecordLoad(); rec.result != openVikingResultFailed || rec.lastError == "" {
		t.Fatalf("failed 的状态必须已记录: %+v", rec)
	}

	// byo:200
	a2 := setupOpenVikingApply(t)
	writeOpenVikingClaudeRaw(t, a2.home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
	setOpenVikingManaged(t)
	st, err := GetSharedAgentService().ApplyOpenVikingNow(nil)
	if err != nil || st.WiringState != openVikingWiringBYO {
		t.Fatalf("byo 仍返回 200: st=%+v err=%v", st, err)
	}

	// partial:200
	a3 := setupOpenVikingApply(t)
	writeCodexConfigRaw(t, a3.home, "[mcp_servers.\"aliang-mcp-openviking\"]\ncommand = \"old\"\n")
	setOpenVikingCard(t, "https://card.example/mcp", "k")
	st, err = GetSharedAgentService().ApplyOpenVikingNow(nil)
	if err != nil || st.WiringState != openVikingWiringPartial {
		t.Fatalf("partial 仍返回 200: st=%+v err=%v", st, err)
	}
}

// 接线结果 failed 时错误里不得带 api_key。
func TestApplyOpenVikingNowErrorOmitsAPIKey(t *testing.T) {
	a := setupOpenVikingApply(t)
	blockClaudePath(a.h, a.home)  // 托管 + 读不到 claude + reg 不存在 → failed(没有任何文件被改动)
	openVikingProdDeps = a.h.deps // 夹具持的是 deps 的值拷贝:改字段后要重新挂上去
	a.h.key = "secret-key-value"
	setOpenVikingManaged(t)
	_, err := GetSharedAgentService().ApplyOpenVikingNow(nil)
	if err == nil {
		t.Fatal("前置:此处应为 failed")
	}
	if strings.Contains(err.Error(), "secret-key-value") {
		t.Fatalf("失败原因不得含 api_key: %v", err)
	}
	if rec := openVikingRecordLoad(); strings.Contains(rec.lastError, "secret-key-value") {
		t.Fatalf("记录的 last_error 不得含 api_key: %+v", rec)
	}
}

````

  夹具 `setupOpenVikingApply` 把生产依赖换成不出网的假依赖(`openVikingProdDeps`)、把唤醒落点与 apply 后的异步拨测换成可观测的桩——默认依赖的磁盘回落会读真实会话库,测试里真跑会拨真端点;异步拨测若真起 goroutine,会与测试里的家目录替换并发。

- [ ] 6.2 **先写失败测试(二)**。新建 `app/http/services/agent_memory_apply_test.go` 与 `app/http/handlers/agent_openviking_apply_handler_test.go`:

````go
package services

// 记忆总开关 apply(批次 1 spec §5.3(b)、§8「记忆开关 apply」)。

import (
	"testing"

	"aliang.one/nursorgate/processor/config"
)

// 三态:true / false 置值;nil(缺省或 null)不改内存值。三层浅拷贝后换指针,旧指针
// 不被改;AgentCore 为 nil 时空指针安全。
func TestApplyAgentMemoryEnabledTriState(t *testing.T) {
	old := config.GetGlobalConfig()
	t.Cleanup(func() { config.SetGlobalConfig(old) })
	svc := &AgentService{}

	// 内存配置没有 AgentCore 段:apply true 不得 panic
	config.SetGlobalConfig(&config.Config{Customer: &config.CustomerConfig{}})
	before := config.GetGlobalConfig()
	if !svc.ApplyAgentMemoryEnabled(boolPtr(true)) {
		t.Fatal("apply true 后有效值必须为 true")
	}
	if config.GetGlobalConfig() == before || openVikingConfigSection(before) != nil {
		t.Fatalf("apply 必须换指针且不改旧指针")
	}
	if before.Customer.AgentCore != nil {
		t.Fatal("旧指针的 AgentCore 不得被改")
	}

	// false
	if svc.ApplyAgentMemoryEnabled(boolPtr(false)) {
		t.Fatal("apply false 后有效值必须为 false")
	}
	cur := config.GetGlobalConfig()
	if cur.Customer == nil || cur.Customer.AgentCore == nil || cur.Customer.AgentCore.MemoryEnabled == nil || *cur.Customer.AgentCore.MemoryEnabled {
		t.Fatalf("Customer.AgentCore.MemoryEnabled 必须已置 false: %+v", cur.Customer.AgentCore)
	}

	// nil:不改
	frozen := config.GetGlobalConfig()
	if svc.ApplyAgentMemoryEnabled(nil) {
		t.Fatal("nil 不改内存值,有效值应仍为 false")
	}
	if config.GetGlobalConfig() != frozen {
		t.Fatal("nil 不得换指针")
	}

	// 其余 AgentCore 字段随浅拷贝保留
	withTuning := &config.Config{Customer: &config.CustomerConfig{AgentCore: &config.AgentCoreTuningConfig{SubagentMaxParallel: 4}}}
	config.SetGlobalConfig(withTuning)
	svc.ApplyAgentMemoryEnabled(boolPtr(true))
	if got := config.GetGlobalConfig().Customer.AgentCore; got.SubagentMaxParallel != 4 || got.MemoryEnabled == nil || !*got.MemoryEnabled {
		t.Fatalf("浅拷贝必须保留其余调优字段: %+v", got)
	}
	if withTuning.Customer.AgentCore.MemoryEnabled != nil {
		t.Fatal("旧指针不得被改")
	}
	// Customer 的其余段也保留
	config.SetGlobalConfig(&config.Config{Customer: &config.CustomerConfig{OpenViking: &config.OpenVikingConfig{Enabled: boolPtr(false)}}})
	svc.ApplyAgentMemoryEnabled(boolPtr(false))
	if ov := openVikingConfigSection(config.GetGlobalConfig()); ov == nil || ov.Enabled == nil || *ov.Enabled {
		t.Fatalf("浅拷贝必须保留 Customer 其余段: %+v", ov)
	}
}

````

````go
package handlers

// OpenViking apply 与记忆开关 apply 的 handler 层纪律(OpenViking 批次 1 spec
// §5.3、§8「apply」「记忆开关 apply」)。
//
// 全部用例要么 t.Setenv(AgentRuntimeEnv,"1") 让 proxyIfNeeded 直通(且只走
// 400/405 关卡,绝不落到真接线——handlers 包 stub 不了 services 的家目录与
// 依赖),要么把 config.DefaultUserAgentAddr 换成 httptest stub(agent_ai_mcp_
// handler_test.go 同款护栏,防打到本机活体 agent)。

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aliang.one/nursorgate/app/http/services"
	"aliang.one/nursorgate/processor/config"
)

func TestHandleOpenVikingApplyMethodNotAllowed(t *testing.T) {
	t.Setenv(services.AgentRuntimeEnv, "1")
	h := &AgentHandler{}
	req := httptest.NewRequest(http.MethodGet, "/api/agent/openviking/apply", nil)
	rec := httptest.NewRecorder()
	h.HandleOpenVikingApply(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("code = %d, want 405; body=%s", rec.Code, rec.Body.String())
	}
}

// 载荷非法 → 400(非法 JSON / 非法 mode / take_over 配未启用),都不落到接线。
func TestHandleOpenVikingApplyBadRequest(t *testing.T) {
	t.Setenv(services.AgentRuntimeEnv, "1")
	h := &AgentHandler{}
	cases := map[string]struct {
		body    string
		disable bool
	}{
		"非法 JSON":        {body: `{"openviking": `},
		"非法 mode":        {body: `{"openviking": {"mode": "wat"}}`},
		"take_over 配未启用": {body: `{"take_over": true, "openviking": {"enabled": false}}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			old := config.GetGlobalConfig()
			t.Cleanup(func() { config.SetGlobalConfig(old) })
			if tc.disable {
				config.SetGlobalConfig(&config.Config{Customer: &config.CustomerConfig{OpenViking: &config.OpenVikingConfig{Enabled: new(bool)}}})
			}
			req := httptest.NewRequest(http.MethodPost, "/api/agent/openviking/apply", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			h.HandleOpenVikingApply(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("code = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestHandleAgentMemoryApplyMethodNotAllowed(t *testing.T) {
	t.Setenv(services.AgentRuntimeEnv, "1")
	h := &AgentHandler{}
	req := httptest.NewRequest(http.MethodGet, "/api/agent/memory/apply", nil)
	rec := httptest.NewRecorder()
	h.HandleAgentMemoryApply(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("code = %d, want 405; body=%s", rec.Code, rec.Body.String())
	}
}

// TestHandleAgentMemoryApplyProxiesToRuntime 钉 core 侧代理:记忆开关 apply 挂在
// AgentHandler 上,非 runtime 进程必须把请求(path/method/body 原样)转发到
// config.DefaultUserAgentAddr,并把 stub 响应原样回给调用方——不挂无状态的
// AgentMemoryHandler 正是为了这一点(它没有代理面,core 会本地应答,runtime 不变)。
func TestHandleAgentMemoryApplyProxiesToRuntime(t *testing.T) {
	t.Setenv(services.AgentRuntimeEnv, "0")

	type captured struct {
		method string
		path   string
		body   string
	}
	got := make(chan captured, 1)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- captured{method: r.Method, path: r.URL.Path, body: string(body)}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{"memory_enabled_effective":false}}`))
	}))
	defer stub.Close()

	orig := config.DefaultUserAgentAddr
	config.DefaultUserAgentAddr = strings.TrimPrefix(stub.URL, "http://")
	t.Cleanup(func() { config.DefaultUserAgentAddr = orig })

	h := &AgentHandler{client: &http.Client{}}
	req := httptest.NewRequest(http.MethodPost, "/api/agent/memory/apply", strings.NewReader(`{"memory_enabled":false}`))
	rec := httptest.NewRecorder()
	h.HandleAgentMemoryApply(rec, req)

	select {
	case c := <-got:
		if c.method != http.MethodPost || c.path != "/api/agent/memory/apply" {
			t.Fatalf("转发 method/path 不符: %+v", c)
		}
		if c.body != `{"memory_enabled":false}` {
			t.Fatalf("转发 body 丢了原文: %s", c.body)
		}
	default:
		t.Fatal("请求没有被转发到 stub(core 侧本地应答了)")
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"memory_enabled_effective":false`) {
		t.Fatalf("stub 响应没有原样回到调用方: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

````

  handler 层用例的纪律:要么 `t.Setenv(services.AgentRuntimeEnv, "1")` 让 `proxyIfNeeded` 直通且只走 400/405 关卡,要么把 `config.DefaultUserAgentAddr` 换成 httptest stub——绝不能让测试打到本机活体 agent。

- [ ] 6.3 跑一遍确认失败:

```bash
go test ./app/http/services/ -run 'TestDecodeOpenVikingApplyBody|TestApplyOpenVikingNow|TestApplyAgentMemoryEnabled' -count=1
go test ./app/http/handlers/ -run 'TestHandleOpenVikingApply|TestHandleAgentMemoryApply' -count=1
```

预期:两条都是 `FAIL … [build failed]`。services 的编译错误包含 `undefined: openVikingProdDeps`、`undefined: openVikingApplyAsyncProbe`、`undefined: DecodeOpenVikingApplyBody`、`undefined: OpenVikingApplyError`、`too many arguments in call to GetSharedAgentService().ApplyOpenVikingNow`、`svc.ApplyAgentMemoryEnabled undefined`;handlers 的包含 `h.HandleAgentMemoryApply undefined (type *AgentHandler has no field or method HandleAgentMemoryApply)`。

- [ ] 6.4 **写实现(一)**:`app/http/services/agent_openviking.go` 两处。

  (a) 把 Task 5 的生产入口一段(从注释 `// openVikingAttemptOnce 生产入口` 到 `ApplyOpenVikingNow` 的注释之前):

````go
// openVikingAttemptOnce 生产入口:生产依赖 + agentHome(自愈循环与 apply 共用)。
func openVikingAttemptOnce(takeOver bool) openVikingAttemptOutcome {
	return openVikingAttempt(agentHome(), openVikingDefaultDeps(), takeOver)
}

````

  整段替换为(生产依赖改成变量形态供测试替换;home 取 `mcpRegistryHome()`——生产即 `agentHome`,测试 swap 它以免写开发者真实家目录):

````go
// openVikingProdDeps 生产依赖(自愈循环与 apply 共用)。变量形态仅供测试换成
// 不出网的假依赖——默认依赖的磁盘回落会读真实会话库,测试里真跑会拨真端点。
var openVikingProdDeps = openVikingDefaultDeps()

// openVikingAttemptOnce 生产入口:生产依赖 + 注册表 home(自愈循环与 apply 共用)。
// home 取 mcpRegistryHome()(生产=agentHome,与 MCP 注册表 API 同一个家目录;
// 测试 swap 它,避免写开发者真实家目录)。
func openVikingAttemptOnce(takeOver bool) openVikingAttemptOutcome {
	return openVikingAttempt(mcpRegistryHome(), openVikingProdDeps, takeOver)
}

````

  (b) 把函数 `ApplyOpenVikingNow`(连同注释,到下一段分隔注释 `// managed 凭据` 之前):

````go
// ApplyOpenVikingNow 显式 apply(spec §6 双通道之「显式 apply 端点」):开关切换
// 后不必等下个 boot,保存即对齐三处。失败原因原样上抛(HTTP 层转 500 透出)。
func (s *AgentService) ApplyOpenVikingNow() error {
	out := openVikingAttemptOnce(false)
	if out.Superseded {
		return nil
	}
	return out.errForCaller()
}

````

  整段替换为请求体解码、内存同步与新的 `ApplyOpenVikingNow(body []byte) (OpenVikingStatus, error)`:

````go
// OpenVikingApplyMaxBytes apply 请求体上限(载荷只有一个配置段,防呆)。
const OpenVikingApplyMaxBytes = 1 << 20

// OpenVikingApplyRequest POST /api/agent/openviking/apply 的请求体(spec §5.3)。
type OpenVikingApplyRequest struct {
	OpenViking *config.OpenVikingConfig `json:"openviking"`
	TakeOver   bool                     `json:"take_over"`
}

// OpenVikingApplyError apply 的错误分类,handler 据此定 HTTP 状态:StatusBadRequest
// = 载荷非法或 take_over 配未启用;StatusInternalServerError = 接线结果 failed。
type OpenVikingApplyError struct {
	Status int
	Text   string
}

func (e *OpenVikingApplyError) Error() string { return e.Text }

// DecodeOpenVikingApplyBody 请求体分类(spec §5.3 表):
//   - 缺失、空、EOF、{}、{"openviking": null}、{"openviking": {}} → 无载荷
//     (OpenViking == nil):旧行为,读 runtime 内存配置。不得 400——core 与 agent
//     可能混版,旧前端不带载荷;空对象也归这一类,免得把卡片自带用户的 runtime
//     意外切成默认托管;
//   - {"openviking": {...}}(至少一个字段)→ 载荷即真相:mode 去空白、不区分大小写
//     归一为 managed / byo,空串按 managed,其它值 400;enabled 缺省按「默认开」
//     (与持久化语义一致,nil 即是);
//   - 非法 JSON → 400。
func DecodeOpenVikingApplyBody(body []byte) (OpenVikingApplyRequest, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return OpenVikingApplyRequest{}, nil
	}
	var req OpenVikingApplyRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return OpenVikingApplyRequest{}, &OpenVikingApplyError{Status: http.StatusBadRequest, Text: "Invalid request body: " + err.Error()}
	}
	if req.OpenViking == nil || *req.OpenViking == (config.OpenVikingConfig{}) {
		req.OpenViking = nil // 无载荷:空对象等价于不带
		return req, nil
	}
	mode := strings.ToLower(strings.TrimSpace(req.OpenViking.Mode))
	if mode == "" {
		mode = config.OpenVikingModeManaged
	}
	if mode != config.OpenVikingModeManaged && mode != config.OpenVikingModeBYO {
		return OpenVikingApplyRequest{}, &OpenVikingApplyError{
			Status: http.StatusBadRequest,
			Text:   fmt.Sprintf("Invalid openviking.mode: %q (须为 managed 或 byo)", req.OpenViking.Mode),
		}
	}
	req.OpenViking.Mode = mode
	return req, nil
}

// syncOpenVikingConfigInMemory 把载荷同步进本进程内存全局配置(载荷即真相):
// runtime 的配置快照只在启动时加载,不同步则切模式或关闭要等 agent 重启。
// GetGlobalConfig 返回共享裸指针且读取方无锁读——不能就地改字段,必须浅拷贝
// Config、浅拷贝 CustomerConfig、在拷贝上设深拷贝后的 OpenViking(含 Enabled
// 指针),再 SetGlobalConfig 换指针(与 syncPeerMCPConfigInMemory 同纪律)。
func syncOpenVikingConfigInMemory(ov *config.OpenVikingConfig) {
	old := config.GetGlobalConfig()
	if old == nil {
		return
	}
	next := *old
	next.Customer = &config.CustomerConfig{}
	if old.Customer != nil {
		*next.Customer = *old.Customer
	}
	next.Customer.OpenViking = deepCopyOpenVikingConfig(ov)
	config.SetGlobalConfig(&next)
}

// openVikingApplyAsyncProbe apply 之后的异步拨测出口(生产=起 goroutine 跑一次
// 只更新状态的拨测;测试换成同步记录,避免后台 goroutine 与家目录替换并发)。
var openVikingApplyAsyncProbe = func() { go openvikingProbeTick() }

// ApplyOpenVikingNow 显式 apply(spec §5.3):body 为请求体原文(可为空)。处理
// 顺序:同步内存(有载荷时)→ 同步执行一次接线尝试并记录结果 → 发出唤醒(按
// §5.1 的去重规则只归零退避)→ 异步拨测一次(只更新状态,不发唤醒)→ 返回与
// GET status 相同的结构。结果为 failed 时返回 StatusInternalServerError 的错误
// (配置已持久化,不回滚);partial / byo 仍算成功,由卡片用琥珀色呈现。
func (s *AgentService) ApplyOpenVikingNow(body []byte) (OpenVikingStatus, error) {
	req, err := DecodeOpenVikingApplyBody(body)
	if err != nil {
		return OpenVikingStatus{}, err
	}
	if req.TakeOver {
		// 先判「未启用」:按载荷(若有)与内存配置合成后的有效值;未启用则 400,
		// 且此时还没动内存(不留半应用状态)。
		next := req.OpenViking
		if next == nil {
			next = openVikingConfigSection(config.GetGlobalConfig())
		}
		enabled := next == nil || next.Enabled == nil || *next.Enabled
		if !enabled {
			return OpenVikingStatus{}, &OpenVikingApplyError{
				Status: http.StatusBadRequest,
				Text:   "take_over 要求 OpenViking 已启用:请先在卡片选择托管或自带并保存",
			}
		}
	}
	if req.OpenViking != nil {
		syncOpenVikingConfigInMemory(req.OpenViking)
	}
	out := openVikingAttemptOnce(req.TakeOver)
	// 唤醒自愈循环:apply 自己刚做过尝试(全局序号已前进),循环按去重规则只
	// 归零退避、不重复尝试。被取代的尝试没有结果,循环会照常补做。
	wakeOpenVikingHeal(openVikingWakeExternal)
	openVikingApplyAsyncProbe()
	st := openVikingBuildStatus(mcpRegistryHome())
	if !out.Superseded && out.Result == openVikingResultFailed {
		return st, &OpenVikingApplyError{Status: http.StatusInternalServerError, Text: out.Err}
	}
	return st, nil
}

````

- [ ] 6.5 **写实现(二)**。新建 `app/http/services/agent_memory_apply.go`:

````go
package services

// 「记忆」总开关的运行期 apply(OpenViking 批次 1 spec §5.3(b))。
//
// 为什么需要:customer 配置保存后只在 core 进程更新内存,runtime(user-agent)
// 进程的全局配置只在启动时加载,没有运行期重载。capture 在 runtime——不把开关
// 同步过去,关「记忆」拦不住 OpenViking 上传,要等 agent 重启才生效。
//
// 语义:null / 缺省不改内存值:三态里的「跟随默认」在前端是「从 patch 删键」,
// 持久层的 deep-merge 无法清除已落盘的显式值(开关 hint 已如实声明);此时若改
// 内存,会出现「本次运行开、重启后又关」的漂移。

import (
	"aliang.one/nursorgate/processor/config"
)

// ApplyAgentMemoryEnabled 把记忆总闸同步进 runtime 内存:enabled 为 true / false
// 时 Customer.AgentCore.MemoryEnabled 置为该值(Config、CustomerConfig、AgentCore
// 三层都浅拷贝后换指针,理由同 syncPeerMCPConfigInMemory);nil 不改。返回同步
// 后的有效值(nil 与 true 等价,见 EffectiveAgentCoreMemoryEnabled)。
func (s *AgentService) ApplyAgentMemoryEnabled(enabled *bool) bool {
	if enabled != nil {
		syncAgentCoreMemoryEnabledInMemory(*enabled)
	}
	return config.GetGlobalConfig().EffectiveAgentCoreMemoryEnabled()
}

func syncAgentCoreMemoryEnabledInMemory(v bool) {
	old := config.GetGlobalConfig()
	if old == nil {
		return
	}
	next := *old
	next.Customer = &config.CustomerConfig{}
	if old.Customer != nil {
		*next.Customer = *old.Customer
	}
	agentCore := &config.AgentCoreTuningConfig{}
	if old.Customer != nil && old.Customer.AgentCore != nil {
		*agentCore = *old.Customer.AgentCore
	}
	agentCore.MemoryEnabled = &v
	next.Customer.AgentCore = agentCore
	config.SetGlobalConfig(&next)
}

````

- [ ] 6.6 **写实现(三)**:`app/http/handlers/agent_handler.go`。把函数 `HandleOpenVikingApply`(连同注释):

````go
// HandleOpenVikingApply POST 显式 apply(spec §6 双通道):开关切换后即对齐
// 三处,不必等下个 boot。失败原因原样透出(spec 诚实回显)。
func (h *AgentHandler) HandleOpenVikingApply(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := h.service.ApplyOpenVikingNow(); err != nil {
		common.Error(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	common.Success(w, h.service.OpenVikingStatus())
}

````

  整段替换为下面两个函数(新函数紧跟在 `HandleOpenVikingApply` 之后、分支带入的 `HandleOpenVikingPurge` 之前;文件头的 `"errors"` import 由隐私分支带入,无需再加):

````go
// HandleOpenVikingApply POST 显式 apply(批次 1 spec §5.3):开关切换后即对齐三处,
// 不必等下个 boot。请求体可选:带 openviking 段=载荷即真相(同步进 runtime 内存
// 后接线),带 take_over=跳过 BYO 判定;不带=读 runtime 内存配置(混版兼容)。
// 载荷非法 400;接线结果 failed 500 + 原因(状态已记录,前端刷新照常渲染);
// partial / byo 仍 200,卡片琥珀呈现。
func (h *AgentHandler) HandleOpenVikingApply(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, services.OpenVikingApplyMaxBytes))
	if err != nil {
		common.ErrorBadRequest(w, "Invalid request body", nil)
		return
	}
	status, err := h.service.ApplyOpenVikingNow(body)
	if err != nil {
		var ae *services.OpenVikingApplyError
		if errors.As(err, &ae) && ae.Status == http.StatusBadRequest {
			common.ErrorBadRequest(w, ae.Text, nil)
			return
		}
		common.Error(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	common.Success(w, status)
}

// HandleAgentMemoryApply POST /api/agent/memory/apply(批次 1 spec §5.3(b)):把
// 「记忆」总开关同步进 runtime 内存。必须挂在 AgentHandler 上经 proxyIfNeeded
// 转发到 runtime,不挂无状态的 AgentMemoryHandler——它没有代理面,core 侧会
// 直接本地应答,只改 core 进程的内存,而 capture 在 runtime。
func (h *AgentHandler) HandleAgentMemoryApply(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, agentCoreMemoryRequestMaxBytes)
	var body struct {
		MemoryEnabled *bool `json:"memory_enabled"`
	}
	if err := common.DecodeRequest(r, &body); err != nil {
		common.ErrorBadRequest(w, "Invalid request body", nil)
		return
	}
	common.Success(w, map[string]interface{}{
		"memory_enabled_effective": h.service.ApplyAgentMemoryEnabled(body.MemoryEnabled),
	})
}

````

- [ ] 6.7 **写实现(四)**:双注册(缺任一侧 = 404)。`app/http/routes/routes.go` 把这一行:

````go
	register("GET /api/agent/memory/projects", h.Memory.HandleMemoryProjects, http.MethodGet)

````

  替换为:

````go
	register("GET /api/agent/memory/projects", h.Memory.HandleMemoryProjects, http.MethodGet)
	// 记忆总开关 apply(OpenViking 批次 1 spec §5.3(b)):必须挂 AgentHandler 经
	// proxyIfNeeded 落到 runtime(capture 在 runtime);双注册另一处 agentruntime
	// server.go(缺任一侧=404)。
	register("POST /api/agent/memory/apply", h.Agent.HandleAgentMemoryApply, http.MethodPost)

````

  `app/agentruntime/server.go` 把这一行:

````go
	mux.HandleFunc("GET /api/agent/memory/projects", agentMemoryHandler.HandleMemoryProjects)

````

  替换为:

````go
	mux.HandleFunc("GET /api/agent/memory/projects", agentMemoryHandler.HandleMemoryProjects)
	// 记忆总开关 apply(OpenViking 批次 1 spec §5.3(b)):真身在本 runtime(capture
	// 在此读总闸),挂 AgentHandler;core routes.go 侧同名注册只做 proxy 透传。
	mux.HandleFunc("POST /api/agent/memory/apply", agentHandler.HandleAgentMemoryApply)

````

- [ ] 6.8 跑测试确认通过:

```bash
gofmt -l app/http/services/agent_openviking.go app/http/services/agent_memory_apply.go app/http/services/agent_openviking_apply_test.go app/http/services/agent_memory_apply_test.go app/http/handlers/agent_handler.go app/http/handlers/agent_openviking_apply_handler_test.go app/http/routes/routes.go app/agentruntime/server.go
go vet ./app/http/services/ ./app/http/handlers/ ./app/http/routes/ ./app/agentruntime/
go test ./app/http/services/ -run 'TestDecodeOpenVikingApplyBody|TestApplyOpenVikingNow|TestApplyAgentMemoryEnabled' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|EffectiveOpenViking|CustomerDeepMergePreservesOpenViking|AliangMCP|ClaudeTierMCP' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|EffectiveOpenViking|CustomerDeepMergePreservesOpenViking|AliangMCP|ClaudeTierMCP' -count=1
go test ./app/http/handlers/ ./app/http/routes/ ./app/agentruntime/ -count=1
```

预期:gofmt 无输出;vet 无输出;第一个计数 `8`;第二个计数 `126`;`ok  	aliang.one/nursorgate/app/http/services	<耗时>`;handlers 与 routes 为 `ok`,`./app/agentruntime/` 仅允许 origin/master 预存红 `TestAgentRouteParityBetweenCoreAndUserAgent` 报 `/api/agent/capabilities`(确认本批新增的记忆 apply 路由不在缺失列表里)。

- [ ] 6.9 对照 spec §8「apply」「记忆开关 apply」自查:

| spec §8 要求 | 用例 |
|---|---|
| 请求体分类表逐行 | `TestDecodeOpenVikingApplyBodyTable`、`TestApplyOpenVikingNowLegacyBodyUsesMemoryConfig` |
| 带载荷时指针交换且旧指针不被改 | `TestApplyOpenVikingNowPayloadIsTruth` |
| `take_over` 覆盖三处并清除标志;载荷与 `take_over` 同时出现 | `TestApplyOpenVikingNowTakeOver` |
| 未启用时 `take_over` 400 且内存配置不变 | `TestApplyOpenVikingNowTakeOverDisabledBadRequest` |
| `partial` 与 `byo` 返回 200、`failed` 返回 500 且状态已记录 | `TestApplyOpenVikingNowResultMapping` |
| apply 发出唤醒、其后异步拨测一次 | `TestApplyOpenVikingNowPayloadIsTruth`(断言唤醒与拨测次数) |
| 失败原因不含 api_key | `TestApplyOpenVikingNowErrorOmitsAPIKey` |
| 记忆开关 apply:`true` / `false` / `null` 三态;`AgentCore` 为 nil 时空指针安全 | `TestApplyAgentMemoryEnabledTriState` |
| 记忆开关 apply 经 `AgentHandler` 转发到 runtime(断言 core 侧代理、不本地应答) | `TestHandleAgentMemoryApplyProxiesToRuntime` |
| apply 载荷非法 400 | `TestHandleOpenVikingApplyBadRequest` |

- [ ] 6.10 提交检查点。涉及文件:`app/http/services/agent_openviking.go`、`agent_memory_apply.go`、`agent_openviking_apply_test.go`、`agent_memory_apply_test.go`、`app/http/handlers/agent_handler.go`、`agent_openviking_apply_handler_test.go`、`app/http/routes/routes.go`、`app/agentruntime/server.go`。拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add app/http/services/agent_openviking.go app/http/services/agent_memory_apply.go app/http/services/agent_openviking_apply_test.go app/http/services/agent_memory_apply_test.go app/http/handlers/agent_handler.go app/http/handlers/agent_openviking_apply_handler_test.go app/http/routes/routes.go app/agentruntime/server.go
git commit -m "$(cat <<'EOF'
新增:OpenViking apply 载荷同步与记忆总开关 apply——保存即生效,无需重启 agent

OpenViking 批次 1 spec §5.3。apply 请求体可选:带 openviking 段=载荷即真相,runtime
浅拷贝 Config/CustomerConfig 后换指针同步进内存(与 peer_mcp 同纪律)再接线;带
take_over=跳过 BYO 判定,配未启用载荷时 400 且不动内存;空体/空对象归旧行为,混版
兼容不 400。failed 返回 500 加原因,partial/byo 返回 200 由卡片琥珀呈现。新增
POST /api/agent/memory/apply 把「记忆」总开关同步进 runtime(capture 在 runtime),
挂 AgentHandler 经代理转发,runtime 与 core 双注册。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 7: capture——只走本平台条目、响应判定、记忆总闸、上云前处理

四件事:

- **(a) 只用本平台接线的条目。** capture 从注册表取传输参数时只使用 `oursReg` 的条目(带归属标记,或无标记但 URL 等于平台默认入口 / 目标端点——升级前写入的存量条目没有标记,必须继续可用)。BYO(registry) 态(注册表里是用户手写的、指向别处的条目)不沉淀:卡片写着「未接管」,对话就不能被发往一个卡片没有确认过的服务。
- **(b) 响应判定。** 此前 `openvikingRememberPost` 只判 HTTP 200,而上游的 JSON-RPC error、`result.isError`、「Nothing was committed」同样是 200。改造后按判定表分类:`accepted` / `failed` / `unproductive`,分别计入 `capture_ok` / `capture_failed` / `capture_unproductive`;401 与 403 另发外部唤醒。
- **(c) 记忆总闸。** 仓内纪律:seam 只在调用方 goroutine 读一次存局部变量,detached goroutine 内一律用捕获的局部值(测试用 `t.Cleanup` 还原 seam,goroutine 内直接读在 `-race` 下成批报竞态)。`openvikingCaptureAsync` 在起 goroutine **之前**读 `agentCoreMemoryEnabledFn()`,为 false 时整个 capture 直接返回(静默,非错误)。接线不受总闸影响。
- **(d) 上云前处理。** 剥 `<openviking-context …>` 块(接受任意属性、忽略大小写,含未闭合首段)→ 剥 `aliang-options` 围栏块(闭合形态复用 `aliangOptionsBlockRe`,未闭合形态复用 `extractUnclosedAgentAIOptionBlocks` 所用的识别方式)→ 剥附件位置清单(自 `Attachments available for this request:` 起到下一个空行;内联的文本附件正文保留)→ 密钥脱敏(六条规则,表驱动)→ 既有的去空白与 32K rune 截断。函数签名带出脱敏命中数,日志记 `redacted=N`。

脱敏规则表(按序执行;规则 4、6 只替换值段、保留名称;长度按 rune 计;RE2 没有前瞻,「含数字或不少于 20 个 rune」在 Go 侧作后谓词):

| 序 | 规则 |
|---|---|
| 1 | PEM 私钥块(闭合的;`-----BEGIN CERTIFICATE-----` 与未闭合的不剥) |
| 2 | 已知前缀 token(左词界 + 最小长度):`sk-`、`ghp|gho|ghu|ghs|ghr_`、`github_pat_`、`AKIA`、`LTAI`、`AKID`、`xox[abprs]-`、`AIza`、`glpat-` |
| 3 | JWT 三段式(只有前两段不命中) |
| 4 | `Bearer <值>` 与 `Authorization: Basic <值>`(值不少于 16 字符;占位符 `Bearer <token>` 不命中) |
| 5 | URL 内嵌口令(`scheme://用户:口令@`;`postgres://u@h/db` 不命中) |
| 6 | 赋值形态(名称按 `_` / `-` 分段后至少一段属于 {secret, token, password, passwd, key};值无空白、不少于 8 个 rune,且含数字或不少于 20 个 rune);覆盖 `API_KEY=…`、`"api_key": "…"`、`X-Api-Key: …` |

**Files:**
- Modify:`app/http/services/agent_openviking_capture.go` —— **整体替换**(保留 Task 5 已改的 `StartOpenVikingProbe` 与 `openvikingProbeTick` 注释;新内容里已包含)
- Modify:`app/http/services/agent_openviking_capture_test.go` —— **整体替换**
- Create:`app/http/services/agent_openviking_redact.go`
- Test:`app/http/services/agent_openviking_redact_test.go`(新建)

**步骤:**

- [ ] 7.1 **先写失败测试(一)**。把 `app/http/services/agent_openviking_capture_test.go` 整体替换为:

````go
package services

// OpenViking capture 的传输、响应判定与总闸(批次 1 spec §5.4、§8「capture 条件」
// 「capture 判定」)。正文整备(剥 UI 产物 / 脱敏)的用例在 agent_openviking_redact_test.go。

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"aliang.one/nursorgate/processor/config"
)

// —— capture 传输:httptest 假 MCP 端点 ——

type ovCaptureServer struct {
	mu       sync.Mutex
	auth     string
	calls    int32
	lastBody map[string]interface{}
}

func startOpenVikingCaptureStub(t *testing.T) (*ovCaptureServer, *httptest.Server) {
	t.Helper()
	st := &ovCaptureServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&st.calls, 1)
		st.mu.Lock()
		st.auth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		_ = json.Unmarshal(raw, &body)
		st.lastBody = body
		st.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
	}))
	t.Cleanup(srv.Close)
	return st, srv
}

// setOpenVikingRegistryEntry 在假家目录注册表落一条本平台接线的 openviking 条目
// (带归属标记;无标记且 URL 指向 httptest 的条目按新规则不是 oursReg,capture 不发)。
func setOpenVikingRegistryEntry(t *testing.T, home, endpoint string, headers map[string]string) {
	t.Helper()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: endpoint, Headers: headers, ManagedBy: openVikingManagedBy,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenVikingCaptureRunPostsRemember(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	setOpenVikingRegistryEntry(t, home, srv.URL, map[string]string{"Authorization": "Bearer sk-ov-test"})
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "unused-by-registry"})

	openvikingCaptureRun(context.Background(), "sess-1", "用户的问题", "助手的回答")
	if got := atomic.LoadInt32(&st.calls); got != 1 {
		t.Fatalf("应恰好一次上传, got %d", got)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.auth != "Bearer sk-ov-test" {
		t.Fatalf("Bearer 必须来自注册表条目: %q", st.auth)
	}
	params, _ := st.lastBody["params"].(map[string]interface{})
	if params["name"] != "remember" {
		t.Fatalf("必须调 remember 工具: %v", params)
	}
	args, _ := params["arguments"].(map[string]interface{})
	msgs, _ := args["messages"].([]interface{})
	if len(msgs) != 2 {
		t.Fatalf("应两条消息, got %d", len(msgs))
	}
	m0, _ := msgs[0].(map[string]interface{})
	m1, _ := msgs[1].(map[string]interface{})
	if m0["role"] != "user" || m0["content"] != "用户的问题" ||
		m1["role"] != "assistant" || m1["content"] != "助手的回答" {
		t.Fatalf("消息形态不符: %v %v", m0, m1)
	}
	// 真受理:capture_ok 加一
	cap := openVikingCaptureStatsSnapshot()
	if cap.ok != 1 || cap.lastOutcome != openVikingCaptureAccepted || cap.lastAt == "" {
		t.Fatalf("真受理应记 capture_ok: %+v", cap)
	}
}

func TestOpenVikingCaptureDisabledSilent(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	setOpenVikingRegistryEntry(t, home, srv.URL, nil)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)}) // 显式关
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("显式关闭不得上传, got %d", got)
	}
}

func TestOpenVikingCaptureMissingRegistrySilent(t *testing.T) {
	openVikingIsolated(t)
	st, _ := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("注册表无条目不得上传, got %d", got)
	}
}

// BYO(registry) 态:注册表里是用户手写的、指向别处的条目(无归属标记,URL 也不是
// 平台入口)→ 不是本平台接线的条目,不沉淀。
func TestOpenVikingCaptureSkipsForeignRegistryEntry(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer user-own"},
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("BYO(registry) 态不得上传, got %d", got)
	}
	if cap := openVikingCaptureStatsSnapshot(); cap != (openVikingCaptureStats{}) {
		t.Fatalf("不发请求时各计数不变: %+v", cap)
	}
}

// 升级前写入的存量条目(无归属标记)但指向平台默认入口:仍是本平台的,照常沉淀。
func TestOpenVikingCaptureUsesLegacyUnmarkedPlatformEntry(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	// 目标端点取最近一次成功拿到的端点:这里让「目标端点」= httptest 地址
	openVikingRecordEndpoint(srv.URL)
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer legacy"},
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 1 {
		t.Fatalf("存量平台形态条目应照常沉淀, got %d", got)
	}
}

func TestOpenVikingCaptureEmptyContentSilent(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	setOpenVikingRegistryEntry(t, home, srv.URL, nil)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	openvikingCaptureRun(context.Background(), "s", "  ", "")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("双空正文不得上传, got %d", got)
	}
}

// 记忆总闸(G4 的离线回归钉):调用方 goroutine 读到 seam 为 false 时不发请求、各
// 计数不变;经包装函数(返回完成信号)断言。
func TestOpenVikingCaptureMemoryGate(t *testing.T) {
	openVikingIsolated(t)
	st, srv := startOpenVikingCaptureStub(t)
	home := t.TempDir()
	setOpenVikingRegistryEntry(t, home, srv.URL, map[string]string{"Authorization": "Bearer k"})
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})

	<-openvikingCaptureAsyncDone(false, "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("总闸关闭不得上传, got %d", got)
	}
	if cap := openVikingCaptureStatsSnapshot(); cap != (openVikingCaptureStats{}) {
		t.Fatalf("总闸关闭时各计数不变: %+v", cap)
	}
	<-openvikingCaptureAsyncDone(true, "s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 1 {
		t.Fatalf("总闸开启照常上传, got %d", got)
	}

	// 包装函数本体:seam 为 false 时同步返回(不发请求、不起 goroutine)。
	prev := agentCoreMemoryEnabledFn
	t.Cleanup(func() { agentCoreMemoryEnabledFn = prev })
	agentCoreMemoryEnabledFn = func() bool { return false }
	atomic.StoreInt32(&st.calls, 0)
	openvikingCaptureAsync("s", "u", "a")
	if got := atomic.LoadInt32(&st.calls); got != 0 {
		t.Fatalf("seam 为 false 时 openvikingCaptureAsync 不得上传, got %d", got)
	}
}

// —— 响应判定表(spec §5.4(b)) ——

// startOpenVikingVerdictStub 可编程应答的假端点。
func startOpenVikingVerdictStub(t *testing.T, status int, contentType, body string) (*int32, *httptest.Server) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &calls, srv
}

const ovSSEAccepted = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}}\n\n"

func TestOpenVikingRememberPostVerdictTable(t *testing.T) {
	oldSink := openVikingHealWakeSink
	openVikingHealWakeSink = newOpenVikingWakeSlot()
	t.Cleanup(func() { openVikingHealWakeSink = oldSink })

	cases := []struct {
		name      string
		status    int
		ct, body  string
		closed    bool   // 端点已关(传输错误)
		want      string // 期望分类
		wantErr   string // last_error 应含
		wantNoErr string // last_error 不得含
		wantWake  bool
	}{
		{"传输错误(连不上)", 0, "", "", true, openVikingCaptureFailed, "post ", "", false},
		{"非 200", http.StatusInternalServerError, "application/json", "boom", false, openVikingCaptureFailed, "remember status 500", "", false},
		{"401 触发唤醒", http.StatusUnauthorized, "application/json", "", false, openVikingCaptureFailed, "remember status 401", "", true},
		{"403 触发唤醒", http.StatusForbidden, "application/json", "", false, openVikingCaptureFailed, "remember status 403", "", true},
		{"JSON-RPC error 对象", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"quota exceeded"}}`, false, openVikingCaptureFailed, "quota exceeded", "", false},
		{"JSON-RPC error 无 message 的兜底文案", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"error":{"code":-32001}}`, false, openVikingCaptureFailed, "服务端返回 JSON-RPC error -32001", "", false},
		{"isError 带说明", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"agent not found"}]}}`, false, openVikingCaptureFailed, "agent not found", "", false},
		{"isError 无说明的兜底文案", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[]}}`, false, openVikingCaptureFailed, "服务端返回 isError 且无说明", "", false},
		{"isError 说明截 200 字符", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"` + strings.Repeat("x", 300) + `"}]}}`, false, openVikingCaptureFailed, strings.Repeat("x", 200), strings.Repeat("x", 201), false},
		{"SSE 受理", http.StatusOK, "text/event-stream", ovSSEAccepted, false, openVikingCaptureAccepted, "", "", false},
		{"SSE 里的 error 对象", http.StatusOK, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"error\":{\"code\":1,\"message\":\"sse boom\"}}\n\n", false, openVikingCaptureFailed, "sse boom", "", false},
		{"SSE 里的 isError", http.StatusOK, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"isError\":true,\"content\":[{\"type\":\"text\",\"text\":\"sse fail\"}]}}\n\n", false, openVikingCaptureFailed, "sse fail", "", false},
		{"SSE 里的未产出", http.StatusOK, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"Nothing was committed: no new information\"}]}}\n\n", false, openVikingCaptureUnproductive, "", "", false},
		{"Nothing was committed → 未产出", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"Nothing was committed: no new information"}]}}`, false, openVikingCaptureUnproductive, "", "", false},
		{"受理", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`, false, openVikingCaptureAccepted, "", "", false},
		{"200 声明 JSON 实为 SSE", http.StatusOK, "", ovSSEAccepted, false, openVikingCaptureAccepted, "", "", false},
		{"响应体无法解析", http.StatusOK, "application/json", `not json at all`, false, openVikingCaptureFailed, "响应体无法解析", "", false},
		{"既无 result 也无 error", http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1}`, false, openVikingCaptureFailed, "响应体无法解析", "", false},
		{"SSE 里 id 不匹配", http.StatusOK, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[]}}\n\n", false, openVikingCaptureFailed, "响应体无法解析", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			openVikingIsolated(t)
			calls, srv := startOpenVikingVerdictStub(t, tc.status, tc.ct, tc.body)
			if tc.closed {
				srv.Close()
			}
			home := t.TempDir()
			setOpenVikingRegistryEntry(t, home, srv.URL, map[string]string{"Authorization": "Bearer k"})
			setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
			openvikingCaptureRun(context.Background(), "sess", "u", "a")
			if got := atomic.LoadInt32(calls); got != 1 && !tc.closed {
				t.Fatalf("应恰好一次上传, got %d", got)
			}
			cap := openVikingCaptureStatsSnapshot()
			if cap.lastOutcome != tc.want {
				t.Fatalf("分类不符: %+v want %s", cap, tc.want)
			}
			switch tc.want {
			case openVikingCaptureAccepted:
				if cap.ok != 1 || cap.failed != 0 || cap.unproductive != 0 || cap.lastAt == "" || cap.lastError != "" {
					t.Fatalf("受理计数不符: %+v", cap)
				}
			case openVikingCaptureUnproductive:
				if cap.unproductive != 1 || cap.ok != 0 || cap.failed != 0 || cap.lastError != "" {
					t.Fatalf("未产出计数不符: %+v", cap)
				}
			default:
				if cap.failed != 1 || cap.ok != 0 || cap.unproductive != 0 {
					t.Fatalf("失败计数不符: %+v", cap)
				}
				if tc.wantErr != "" && !strings.Contains(cap.lastError, tc.wantErr) {
					t.Fatalf("last_error 应含 %q: %q", tc.wantErr, cap.lastError)
				}
				if tc.wantNoErr != "" && strings.Contains(cap.lastError, tc.wantNoErr) {
					t.Fatalf("isError 说明应截 200 字符: %q", cap.lastError)
				}
			}
			_, woke := openVikingHealWakeSink.take()
			if woke != tc.wantWake {
				t.Fatalf("唤醒不符: woke=%v want=%v", woke, tc.wantWake)
			}
		})
	}
}

// —— §7.5 拨测 ——

func TestOpenVikingProbeHealthURL(t *testing.T) {
	if got := openvikingProbeHealthURL("https://openviking.aliang.xin/mcp"); got != "https://openviking.aliang.xin/health" {
		t.Fatalf("健康端点推导不符: %q", got)
	}
	if got := openvikingProbeHealthURL("https://ov.example/mcp/"); got != "https://ov.example/health" {
		t.Fatalf("尾斜杠形态推导不符: %q", got)
	}
	if got := openvikingProbeHealthURL(""); got != "" {
		t.Fatalf("空入口必须空推导: %q", got)
	}
}

func TestOpenVikingProbeTickTransitions(t *testing.T) {
	openVikingIsolated(t)
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer healthy.Close()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer broken.Close()

	openVikingProbeFails.Store(0)
	openVikingProbeOK.Store(false)

	// 显式关:复位跳过
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	openvikingProbeTick()
	if openVikingProbeOK.Load() {
		t.Fatal("显式关闭不得置健康")
	}

	// 启用+健康:置健康、清零
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	setOpenVikingRegistryEntry(t, t.TempDir(), healthy.URL, nil)
	openvikingProbeTick()
	if !openVikingProbeOK.Load() || openVikingProbeFails.Load() != 0 {
		t.Fatalf("健康探针状态不符: ok=%v fails=%d", openVikingProbeOK.Load(), openVikingProbeFails.Load())
	}

	// 连续失败:计数爬升,第 3 次置不可达
	setOpenVikingRegistryEntry(t, t.TempDir(), broken.URL, nil)
	for i := 1; i <= openVikingProbeFailMax; i++ {
		openvikingProbeTick()
		if int(openVikingProbeFails.Load()) != i {
			t.Fatalf("失败计数不符: want %d got %d", i, openVikingProbeFails.Load())
		}
		if openVikingProbeOK.Load() {
			t.Fatal("失败期不得置健康")
		}
	}

	// 恢复:清零置健康
	setOpenVikingRegistryEntry(t, t.TempDir(), healthy.URL, nil)
	openvikingProbeTick()
	if !openVikingProbeOK.Load() || openVikingProbeFails.Load() != 0 {
		t.Fatalf("恢复后状态不符: ok=%v fails=%d", openVikingProbeOK.Load(), openVikingProbeFails.Load())
	}
}

// 计数序列:受理 → 失败 → 未产出,验证「未产出时 ok/failed/last_error 都不变」与
// 「成功后 last_error 清空」。
func TestOpenVikingCaptureStatsSequence(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k"})
	point := func(url string) {
		if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
			Type: "http", URL: url, ManagedBy: openVikingManagedBy,
		}); err != nil {
			t.Fatal(err)
		}
	}

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
	}))
	defer okSrv.Close()
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer badSrv.Close()
	noopSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"Nothing was committed"}]}}`))
	}))
	defer noopSrv.Close()

	point(okSrv.URL)
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	if cap := openVikingCaptureStatsSnapshot(); cap.ok != 1 || cap.lastError != "" {
		t.Fatalf("受理: %+v", cap)
	}
	point(badSrv.URL)
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	cap := openVikingCaptureStatsSnapshot()
	if cap.ok != 1 || cap.failed != 1 || cap.lastError == "" || cap.lastOutcome != openVikingCaptureFailed {
		t.Fatalf("失败: %+v", cap)
	}
	point(noopSrv.URL)
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	cap = openVikingCaptureStatsSnapshot()
	if cap.ok != 1 || cap.failed != 1 || cap.unproductive != 1 || cap.lastError == "" || cap.lastOutcome != openVikingCaptureUnproductive {
		t.Fatalf("未产出不改 ok/failed/last_error: %+v", cap)
	}
	point(okSrv.URL)
	openvikingCaptureRun(context.Background(), "s", "u", "a")
	cap = openVikingCaptureStatsSnapshot()
	if cap.ok != 2 || cap.lastError != "" || cap.lastOutcome != openVikingCaptureAccepted {
		t.Fatalf("再次受理清空 last_error: %+v", cap)
	}
}

````

  要点:夹具 `setOpenVikingRegistryEntry` 写出的条目补上 `ManagedBy: "openviking"`(否则按新规则不是 `oursReg`,`TestOpenVikingCaptureRunPostsRemember` 与 `TestOpenVikingCaptureGatedByProbeHealth` 会因 capture 不发请求而失败);`openvikingCaptureRun` 不再返回 error(结论全部进 `capture_*` 计数),调用处同步改。

- [ ] 7.2 **先写失败测试(二)**。新建 `app/http/services/agent_openviking_redact_test.go`(既有的 `TestOpenVikingCaptureContentSanitize` 随签名变更同步改,并搬到这里):

````go
package services

// OpenViking capture 上云前处理(批次 1 spec §5.4(d)):剥 UI 产物与脱敏规则表。

import (
	"strings"
	"testing"
)

// 剥离三项:带属性/大小写任意的 context 块(含未闭合)、闭合与未闭合的 options
// 围栏、附件位置清单;截断与去空白照旧。
func TestOpenVikingCaptureContentSanitize(t *testing.T) {
	// 完整标记块剥离
	got, _ := openvikingCaptureContent("前文\n<openviking-context>注入内容</openviking-context>\n后文")
	if got != "前文\n\n后文" {
		t.Fatalf("标记块剥离不符: %q", got)
	}
	// 带属性、大小写任意的 context 块
	got, _ = openvikingCaptureContent("前<OPENVIKING-CONTEXT session=\"s1\" limit=\"5\">注入</openviking-context>后")
	if got != "前后" {
		t.Fatalf("带属性的标记块必须剥: %q", got)
	}
	// 未闭合首段(拼接截断形态)也要剥干净
	if got, _ = openvikingCaptureContent("<openviking-context>泄漏尾"); got != "" {
		t.Fatalf("未闭合标记块必须剥空: %q", got)
	}
	// 纯空白 → 空
	if got, _ = openvikingCaptureContent("  \n\t "); got != "" {
		t.Fatalf("纯空白必须归空: %q", got)
	}
	// 截断带标记
	long := strings.Repeat("x", openVikingCaptureMaxContent+100)
	got, _ = openvikingCaptureContent(long)
	if len(got) != openVikingCaptureMaxContent+len("\n…[截断]") {
		t.Fatalf("截断长度不符: %d", len(got))
	}
	if !strings.HasSuffix(got, "…[截断]") {
		t.Fatal("截断必须带标记")
	}
}

func TestOpenVikingCaptureContentStripsUIArtifacts(t *testing.T) {
	// 闭合的 aliang-options 围栏(给手机的方案卡片)
	closed := "先给结论\n```aliang-options\n{\"options\":[{\"id\":\"a\",\"label\":\"A\"}]}\n```\n完了"
	if got, _ := openvikingCaptureContent(closed); got != "先给结论\n\n完了" {
		t.Fatalf("闭合围栏必须剥: %q", got)
	}
	// 未闭合的围栏:从开标签起到文末整段剥除
	unclosed := "先给结论\n```aliang-options\n{\"options\":[{\"id\":\"a\",\"label\":\"A\"}]}"
	if got, _ := openvikingCaptureContent(unclosed); got != "先给结论" {
		t.Fatalf("未闭合围栏必须剥到文末: %q", got)
	}
	// 有闭合行的围栏后面的普通代码块不误伤
	mixed := "```aliang-options\n{}\n```\n说明\n```go\nfmt.Println(1)\n```"
	if got, _ := openvikingCaptureContent(mixed); !strings.Contains(got, "fmt.Println(1)") {
		t.Fatalf("普通代码块不得被剥: %q", got)
	}
	// 附件位置清单:标记行起到下一个空行;之后的内联文本附件正文保留
	withAtt := "请看附件\n\nAttachments available for this request:\n- a.pdf: /Users/me/a.pdf\n- b.png: https://x/b.png\n\nAttachment \"c.txt\" (text):\n```正文保留```"
	got, _ := openvikingCaptureContent(withAtt)
	if strings.Contains(got, "Attachments available") || strings.Contains(got, "/Users/me/a.pdf") || strings.Contains(got, "https://x/b.png") {
		t.Fatalf("附件位置清单必须剥: %q", got)
	}
	if !strings.Contains(got, "请看附件") || !strings.Contains(got, "正文保留") {
		t.Fatalf("清单前后的用户内容必须保留: %q", got)
	}
}

// §5.4 脱敏表每条规则的应命中与不应命中(含 JSON 形态与连字符头名)。
func TestOpenVikingRedactRules(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string // 期望输出("!" 前缀=只断言不含该子串)
		hits int
	}{
		// 1 PEM 私钥块
		{"PEM 私钥块", "key:\n-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----\nend", "key:\n" + openVikingRedactPlaceholder + "\nend", 1},
		{"CERTIFICATE 不剥", "-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----", "-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----", 0},
		{"未闭合的 PEM 不剥", "-----BEGIN PRIVATE KEY-----\nabc", "-----BEGIN PRIVATE KEY-----\nabc", 0},
		// 2 已知前缀 token
		{"sk- token", "用 sk-abcdefghijklmnopqrstuvwxyz0123 调用", "用 " + openVikingRedactPlaceholder + " 调用", 1},
		{"ghp token", "ghp_" + strings.Repeat("a", 24), openVikingRedactPlaceholder, 1},
		{"github_pat", "github_pat_" + strings.Repeat("A", 22), openVikingRedactPlaceholder, 1},
		{"AKIA", "AKIAIOSFODNN7EXAMPLE", openVikingRedactPlaceholder, 1},
		{"LTAI", "LTAI5tABCDEFGHIJ12", openVikingRedactPlaceholder, 1},
		{"AKID", "AKIDABCDEFGHIJKLM", openVikingRedactPlaceholder, 1},
		{"xox", "xoxb-123456789012-abcdefgh", openVikingRedactPlaceholder, 1},
		{"AIza", "AIza" + strings.Repeat("0", 35), openVikingRedactPlaceholder, 1},
		{"glpat", "glpat-" + strings.Repeat("x", 20), openVikingRedactPlaceholder, 1},
		{"sk-learn 不命中", "用 sk-learn 建模", "用 sk-learn 建模", 0},
		{"前面没有词界不命中", "task-12345678901234567890", "task-12345678901234567890", 0},
		// 3 JWT 三段式
		{"JWT", "Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk", "Bearer " + openVikingRedactPlaceholder, 1},
		{"只有前两段不命中", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0", 0},
		// 4 Bearer / Basic(只替换值,保留名称;值不少于 16 字符)
		{"Bearer 值", "Authorization: Bearer abcdefghijklmnop1234", "Authorization: Bearer " + openVikingRedactPlaceholder, 1},
		{"Basic 值", "Authorization: Basic dXNlcjpwYXNzd29yZA==", "Authorization: Basic " + openVikingRedactPlaceholder, 1},
		{"Bearer 占位符不命中", "请求头形如 Bearer <token>", "请求头形如 Bearer <token>", 0},
		{"Bearer 短值不命中", "Bearer abc", "Bearer abc", 0},
		// 5 URL 内嵌口令
		{"URL 口令", "postgres://user:secretpw@host:5432/db", "postgres://user:" + openVikingRedactPlaceholder + "@host:5432/db", 1},
		{"URL 无口令不命中", "postgres://u@h/db", "postgres://u@h/db", 0},
		{"URL 带端口不命中", "http://example.com:8080/path", "http://example.com:8080/path", 0},
		// 6 赋值形态
		{"API_KEY=", "API_KEY=abcdefgh12345678", "API_KEY=" + openVikingRedactPlaceholder, 1},
		{"JSON 形态", `{"api_key": "abcdefgh12345678", "n": 1}`, `{"api_key": "` + openVikingRedactPlaceholder + `", "n": 1}`, 1},
		{"连字符头名", "X-Api-Key: abcdefgh12345678", "X-Api-Key: " + openVikingRedactPlaceholder, 1},
		{"password: 带空格", "password: abcdefgh12345678", "password: " + openVikingRedactPlaceholder, 1},
		{"tokenizer 不命中", "tokenizer=cl100k_base", "tokenizer=cl100k_base", 0},
		{"MAX_TOKENS 值不足 8 且 tokens 不属于集合", "MAX_TOKENS=4096", "MAX_TOKENS=4096", 0},
		{"token_count 值不足 8", "token_count=1234", "token_count=1234", 0},
		{"password 无数字且不足 20 rune", "password: 请从环境变量读取后再登录", "password: 请从环境变量读取后再登录", 0},
		{"长值无数字也命中(不少于 20 rune)", "secret=" + strings.Repeat("a", 22), "secret=" + openVikingRedactPlaceholder, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, hits := openVikingRedactSecrets(tc.in)
			if got != tc.want {
				t.Fatalf("输出不符:\n in=%q\ngot=%q\nwant=%q", tc.in, got, tc.want)
			}
			if hits != tc.hits {
				t.Fatalf("命中数不符: got %d want %d", hits, tc.hits)
			}
		})
	}
}

// 多处命中累加;整备函数的第二个返回值是脱敏命中数。
func TestOpenVikingRedactCount(t *testing.T) {
	in := "key sk-abcdefghijklmnopqrstuvwxyz01 and API_KEY=abcdefgh12345678 and a JWT eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk end"
	got, hits := openVikingRedactSecrets(in)
	if hits != 3 || strings.Count(got, openVikingRedactPlaceholder) != 3 {
		t.Fatalf("应命中 3 处: hits=%d got=%q", hits, got)
	}
	content, redacted := openvikingCaptureContent("说明 API_KEY=abcdefgh12345678 完")
	if redacted != 1 || strings.Contains(content, "abcdefgh12345678") {
		t.Fatalf("整备函数应返回脱敏命中数: redacted=%d content=%q", redacted, content)
	}
}

````

- [ ] 7.3 跑一遍确认失败:

```bash
go test ./app/http/services/ -run 'TestOpenVikingCaptureContent|TestOpenVikingRedact|TestOpenVikingRememberPostVerdictTable|TestOpenVikingCapture|TestOpenVikingProbe' -count=1
```

预期:`FAIL … [build failed]`,编译错误包含 `assignment mismatch: 2 variables but openvikingCaptureContent returns 1 value`、`undefined: openVikingRedactSecrets`、`undefined: openvikingCaptureAsyncDone`。

- [ ] 7.4 **写实现(一)**。新建 `app/http/services/agent_openviking_redact.go`:

````go
package services

// OpenViking capture 上云前处理的密钥脱敏(批次 1 spec §5.4(d) 规则表)。
//
// 范围刻意收窄:只做高精度密钥形态,不做广义 PII 识别——误杀率高,且 capture 的
// 内容形态将在批次 4 重做。规则表驱动,易增删;单测对每条规则的「应命中 / 不应
// 命中」各至少一例(agent_openviking_redact_test.go)。
//
// 实现约束:RE2 没有前瞻,「含数字或不少于 20 个 rune」这类条件在 Go 侧作后谓词
// (pred)实现;长度一律按 rune 计;规则 4、6 只替换值段、保留名称。

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// openVikingRedactPlaceholder 脱敏替换串(不含任何可被后续规则再次命中的形态)。
const openVikingRedactPlaceholder = "[REDACTED]"

// openVikingSecretNameSegments 规则 6 的名称段集合(小写比较)。
var openVikingSecretNameSegments = map[string]bool{
	"secret": true, "token": true, "password": true, "passwd": true, "key": true,
}

// openVikingRedactRule 一条脱敏规则。
type openVikingRedactRule struct {
	name string
	re   *regexp.Regexp
	// valueGroup 作为「值」被替换的捕获组(1 起;0=整个匹配)。
	valueGroup int
	// pred 后谓词:入参是全部捕获组(0=整个匹配),返回 false = 本次匹配不算命中。
	pred func(groups []string) bool
}

// openVikingHasDigitOrLong 规则 6 的值条件:含数字,或不少于 20 个 rune。
func openVikingHasDigitOrLong(v string) bool {
	if utf8.RuneCountInString(v) >= 20 {
		return true
	}
	return strings.ContainsFunc(v, func(r rune) bool { return r >= '0' && r <= '9' })
}

// openVikingSecretName 名称按 `_` 与 `-` 分段后是否有属于集合的段。
func openVikingSecretName(name string) bool {
	for _, seg := range strings.FieldsFunc(name, func(r rune) bool { return r == '_' || r == '-' }) {
		if openVikingSecretNameSegments[strings.ToLower(seg)] {
			return true
		}
	}
	return false
}

// openVikingRedactRules 规则表(按序执行,spec §5.4(d)):
//  1. PEM 私钥块(闭合的;未闭合的不剥);
//  2. 已知前缀 token(左词界 + 最小长度);
//  3. JWT 三段式;
//  4. Bearer <值> 与 Authorization: Basic <值>(值不少于 16 字符,只替换值);
//  5. URL 内嵌口令(scheme://用户:口令@ 的口令段);
//  6. 赋值形态(名称段属于集合、值无空白且不少于 8 个 rune 并满足「含数字或
//     不少于 20 个 rune」,只替换值)。同时覆盖 API_KEY=…、"api_key": "…"(JSON)
//     与 X-Api-Key: …(连字符头名)。
var openVikingRedactRules = []openVikingRedactRule{
	{
		name: "pem_private_key",
		re:   regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
	},
	{
		name: "known_token",
		re: regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{20,}|(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|` +
			`AKIA[0-9A-Z]{16}|LTAI[A-Za-z0-9]{12,}|AKID[A-Za-z0-9]{13,}|xox[abprs]-[A-Za-z0-9-]{10,}|` +
			`AIza[0-9A-Za-z_-]{35}|glpat-[A-Za-z0-9_-]{20,})`),
	},
	{
		name: "jwt",
		re:   regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
	},
	{
		name:       "bearer_basic",
		re:         regexp.MustCompile(`(?i)(Bearer|Authorization[ \t]*:[ \t]*Basic)[ \t]+([A-Za-z0-9._~+/-]+=*)`),
		valueGroup: 2,
		pred:       func(groups []string) bool { return utf8.RuneCountInString(groups[2]) >= 16 },
	},
	{
		name:       "url_password",
		re:         regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s:@/]+:)([^\s@/]+)@`),
		valueGroup: 2,
	},
	{
		name:       "assignment",
		re:         regexp.MustCompile(`([A-Za-z0-9][A-Za-z0-9_-]*)("?[ \t]*[=:][ \t]*"?)([^\s"']+)`),
		valueGroup: 3,
		pred: func(groups []string) bool {
			value := groups[3]
			if utf8.RuneCountInString(value) < 8 {
				return false
			}
			return openVikingSecretName(groups[1]) && openVikingHasDigitOrLong(value)
		},
	},
}

// openVikingApplyRedactRule 应用一条规则,返回处理后的文本与命中数。
func openVikingApplyRedactRule(s string, rule openVikingRedactRule) (string, int) {
	matches := rule.re.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s, 0
	}
	var b strings.Builder
	last, hits := 0, 0
	for _, m := range matches {
		vs, ve := m[0], m[1]
		groups := make([]string, len(m)/2)
		for i := range groups {
			if m[2*i] < 0 {
				groups[i] = ""
				continue
			}
			groups[i] = s[m[2*i]:m[2*i+1]]
		}
		if rule.valueGroup > 0 {
			if len(m) < 2*rule.valueGroup+2 || m[2*rule.valueGroup] < 0 {
				continue
			}
			vs, ve = m[2*rule.valueGroup], m[2*rule.valueGroup+1]
		}
		if rule.pred != nil && !rule.pred(groups) {
			continue
		}
		b.WriteString(s[last:vs])
		b.WriteString(openVikingRedactPlaceholder)
		last = ve
		hits++
	}
	if hits == 0 {
		return s, 0
	}
	b.WriteString(s[last:])
	return b.String(), hits
}

// openVikingRedactSecrets 按规则表顺序脱敏,返回处理后的文本与总命中数。
func openVikingRedactSecrets(s string) (string, int) {
	total := 0
	for _, rule := range openVikingRedactRules {
		var n int
		s, n = openVikingApplyRedactRule(s, rule)
		total += n
	}
	return s, total
}

````

- [ ] 7.5 **写实现(二)**。把 `app/http/services/agent_openviking_capture.go` 整体替换为:

````go
package services

// OpenViking 会话 capture(Phase2 spec §7.3 + 批次 1 spec §5.4):成功回合收尾旁路,
// 把本回合的用户消息与助手正文沉淀到 OpenViking(remember 受理 → 服务端
// Compress→Archive→Memory Extraction 全后台)。
//
// 纪律(与记忆抽取旁路同族):
//   - detached + 60s 超时 + recover,任何失败只 Warn 绝不影响 run;
//   - 仅成功回合(调用点在 agentAIRunSideEffectsAllowed 分支内),中断/
//     stopped/失败/僵尸迟返回不捕获——被丢弃的输出没有沉淀价值;
//   - 转录只取用户消息与助手正文:tool/approval/end 记录(env/headers 值
//     红线家族)与 thinking 内部推理不进 capture;
//   - <openviking-context> 标记块剥离防自吞(官方插件教训:recall 注入的
//     内容回灌会自我强化)。
//
// 传输:只使用注册表中本平台接线(oursReg)的 openviking 条目。BYO(registry) 态
// (注册表里是用户手写的、指向别处的条目)不沉淀——卡片写着「未接管」,对话就
// 不能被发往一个卡片没有确认过的服务。条目缺失/未启用/非本平台 = 静默跳过。
//
// 「写入成功」不再只看 HTTP 200:上游的 JSON-RPC error、result.isError、
// 「Nothing was committed」同样是 200,一律按 §5.4 的响应判定表分类计数——
// `capture committed` 只在服务端真正受理时出现。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/config"
)

const (
	// openVikingCaptureTimeout 单次 capture 上传超时(spec §7.3:60s)。
	openVikingCaptureTimeout = 60 * time.Second
	// openVikingCaptureMaxContent 单条消息正文的截断上限(助手正文可能很长;
	// 记忆抽取吃的是要点,不是全文)。
	openVikingCaptureMaxContent = 32 * 1024
	// openVikingCaptureMaxResponse 响应体读取上限(防异常服务端把内存拖垮)。
	openVikingCaptureMaxResponse = 1 << 20
	// openVikingJSONRPCID remember 请求的 JSON-RPC id;SSE 响应按它匹配。
	openVikingJSONRPCID = 1
	// openVikingUnproductivePrefix 上游 v0.5.5「未产出」文案
	// (openviking/server/mcp_endpoint.py);上游改文案会退化为「受理」,已知。
	openVikingUnproductivePrefix = "Nothing was committed"
)

// openVikingContextBlockRe recall 注入标记块:接受任意属性、忽略大小写,含未闭合
// 首段(防拼接截断漏剥)。
var openVikingContextBlockRe = regexp.MustCompile(`(?is)<openviking-context\b[^>]*>.*?</openviking-context>|<openviking-context\b[^>]*>.*$`)

// openVikingAttachmentListRe 附件位置清单(agent_ai_tool.go 的
// agentAIAttachmentPromptSuffix 拼进提示的 UI 产物):自标记行起,到下一个空行
// 为止。其中是本机路径与 URL;内联的文本附件正文保留(属用户内容)。标记前的
// 空行一并吃掉,免得留下三四个连续换行。
var openVikingAttachmentListRe = regexp.MustCompile(`(?m)(?:\n\n|\n)?Attachments available for this request:\n(?:[^\n]+\n?)*`)

// openVikingProbeState §7.5 拨测状态:连续失败计数 + 当前健康位,由仪表盘卡
// (§7.7)与 integrations 报告(§7.5)消费。
var (
	openVikingProbeFails atomic.Int32
	openVikingProbeOK    atomic.Bool
)

// OpenVikingProbeHealthy 拨测读点:最近一次探针是否健康(未跑过=false)。
func OpenVikingProbeHealthy() bool { return openVikingProbeOK.Load() }

// OpenVikingProbeConsecutiveFails 拨测读点:当前连续失败次数。
func OpenVikingProbeConsecutiveFails() int32 { return openVikingProbeFails.Load() }

// openvikingCaptureAsync 成功回合收尾旁路入口(调用点 agent_ai_agentcore.go
// 成功分支,与 agentCoreMemoryExtractAsync 相邻)。userText/assistantOutput
// 任一非空才上传;内部全兜底,绝不 panic 外泄。
//
// 记忆总闸(spec §5.4(c)):seam 只在调用方 goroutine 读一次存局部值再传入——
// 测试会用 t.Cleanup 还原 seam,detached goroutine 内直接读在 -race 下成批报
// 竞态(仓内纪律,见 agentCoreMemoryExtractAsync)。为 false 时整个 capture 直接
// 返回(静默,非错误);接线不受总闸影响。
func openvikingCaptureAsync(sessionID, userText, assistantOutput string) {
	_ = openvikingCaptureAsyncDone(agentCoreMemoryEnabledFn(), sessionID, userText, assistantOutput)
}

// openvikingCaptureAsyncDone openvikingCaptureAsync 的可测本体:总闸值由调用方
// 传入,返回完成信号(goroutine 末尾 close;早退路径同步 close),测试用它替代
// sleep/轮询建立 happens-before。
func openvikingCaptureAsyncDone(memoryEnabled bool, sessionID, userText, assistantOutput string) chan struct{} {
	done := make(chan struct{})
	if !memoryEnabled {
		close(done)
		return done
	}
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				logger.Warn(fmt.Sprintf("openviking: capture panic recovered session=%s err=%v", sessionID, r))
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), openVikingCaptureTimeout)
		defer cancel()
		// 任何失败都只记录(openVikingRecordCapture 记计数 + Warn),绝不影响 run。
		openvikingCaptureRun(ctx, sessionID, userText, assistantOutput)
	}()
	return done
}

// openvikingCaptureRun capture 同步本体(测试注入点)。失败不返回 error——结论
// 全部进 capture_* 计数与 capture_last_error(卡片消费),调用方无需再处理。
func openvikingCaptureRun(ctx context.Context, sessionID, userText, assistantOutput string) {
	if !config.GetGlobalConfig().EffectiveOpenVikingEnabled() {
		return // 未启用:静默,非错误
	}
	if OpenVikingProbeConsecutiveFails() >= openVikingProbeFailMax {
		// spec §7.3 触发门「MCP 建连健康」:拨测判死(连续失败≥阈值)时静默
		// 跳过,恢复后自动续流。未跑过首探时(fails=0)不拦。
		return
	}
	endpoint, headers, ok := openvikingTransportFromRegistry()
	if !ok {
		return // 注册表无本平台条目(未接线/已卸载/BYO registry 未接管):静默
	}
	var messages []map[string]interface{}
	redacted := 0
	if c, n := openvikingCaptureContent(userText); c != "" {
		messages = append(messages, map[string]interface{}{"role": "user", "content": c})
		redacted += n
	}
	if c, n := openvikingCaptureContent(assistantOutput); c != "" {
		messages = append(messages, map[string]interface{}{"role": "assistant", "content": c})
		redacted += n
	}
	if len(messages) == 0 {
		return
	}
	res := openvikingRememberPost(ctx, endpoint, headers, messages)
	openVikingRecordCapture(sessionID, len(messages), redacted, res)
}

// openVikingRecordCapture 把一次 capture 的结论记进计数(spec §5.2 字段语义):
//   - accepted:capture_ok 加一、记 capture_last_at、分类 accepted、清空
//     capture_last_error,Info `capture committed`;
//   - unproductive:capture_unproductive 加一、分类 unproductive,Warn 一条;
//     capture_ok、capture_failed、capture_last_error 都不变;
//   - failed:capture_failed 加一、记 capture_last_error、分类 failed,Warn。
//
// 401 与 403 另发外部唤醒:托管 key 被吊销(purge 后)时,下一次 capture 就能
// 触发重新接线。日志里的 redacted=N 是上云前脱敏的命中数。
func openVikingRecordCapture(sessionID string, msgs, redacted int, res openVikingRememberResult) {
	tail := fmt.Sprintf("session=%s msgs=%d redacted=%d", sessionID, msgs, redacted)
	openVikingCaptureMu.Lock()
	rec := openVikingCaptureRec
	switch res.outcome {
	case openVikingCaptureUnproductive:
		rec.unproductive++
		rec.lastOutcome = openVikingCaptureUnproductive
	case openVikingCaptureAccepted:
		rec.ok++
		rec.lastAt = time.Now().UTC().Format(time.RFC3339)
		rec.lastOutcome = openVikingCaptureAccepted
		rec.lastError = ""
	default:
		rec.failed++
		rec.lastOutcome = openVikingCaptureFailed
		rec.lastError = res.err.Error()
	}
	openVikingCaptureRec = rec
	openVikingCaptureMu.Unlock()

	switch res.outcome {
	case openVikingCaptureUnproductive:
		logger.Warn(fmt.Sprintf("openviking: capture unproductive(服务端回复未产出记忆) %s", tail))
	case openVikingCaptureAccepted:
		logger.Info(fmt.Sprintf("openviking: capture committed %s", tail))
	default:
		logger.Warn(fmt.Sprintf("openviking: capture failed %s err=%v", tail, res.err))
	}
	if res.status == http.StatusUnauthorized || res.status == http.StatusForbidden {
		wakeOpenVikingHeal(openVikingWakeExternal)
	}
}

// openVikingStripUnclosedOptionsFence 剥未闭合的 aliang-options 围栏(识别方式与
// extractUnclosedAgentAIOptionBlocks 同源):开标签之后不再出现任何闭合行(```)
// 的块,从开标签起到文末整段剥除。
func openVikingStripUnclosedOptionsFence(s string) string {
	tag := agentAIOptionFenceTag
	searchFrom := 0
	for {
		idx := strings.Index(s[searchFrom:], tag)
		if idx < 0 {
			return s
		}
		idx += searchFrom
		if !strings.Contains(s[idx+len(tag):], "\n```") {
			return s[:idx]
		}
		searchFrom = idx + len(tag)
	}
}

// openvikingCaptureContent 单条消息正文整备(spec §5.4(d),按序执行):
//  1. 剥 <openviking-context …> 块(任意属性、忽略大小写,含未闭合首段);
//  2. 剥 aliang-options 围栏块(闭合与未闭合;给手机的方案卡片用的 UI 产物);
//  3. 剥附件位置清单;
//  4. 密钥脱敏(规则表见 agent_openviking_redact.go);
//  5. 去空白、按上限截断(带截断标记,不静默丢尾)。
//
// 截断按 rune 边界切——按字节切会拦腰断 UTF-8,把非法字节序列上送服务端。
// 第二个返回值是脱敏命中数。
func openvikingCaptureContent(s string) (string, int) {
	s = openVikingContextBlockRe.ReplaceAllString(s, "")
	s = aliangOptionsBlockRe.ReplaceAllString(s, "")
	s = openVikingStripUnclosedOptionsFence(s)
	s = openVikingAttachmentListRe.ReplaceAllString(s, "")
	s, redacted := openVikingRedactSecrets(s)
	s = strings.TrimSpace(s)
	if s == "" {
		return "", redacted
	}
	runes := 0
	for i := range s {
		if runes == openVikingCaptureMaxContent {
			return s[:i] + "\n…[截断]", redacted
		}
		runes++
	}
	return s, redacted
}

// openvikingTransportFromRegistry 从统一注册表取 openviking 条目的传输参数——
// 只认本平台接线的条目(spec §5.4(a))。BYO(registry) 态不沉淀;归属按 §5.5 的
// oursReg 判(带标记,或无标记但 URL 等于平台默认入口/目标端点——升级前写入的
// 存量条目没有标记,必须继续可用)。
func openvikingTransportFromRegistry() (string, map[string]string, bool) {
	home := mcpRegistryHome()
	reg, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), openVikingManagedServerName)
	if err != nil || !existed || !reg.enabled() || strings.TrimSpace(reg.URL) == "" {
		return "", nil, false
	}
	target := openVikingTargetEndpoint(config.GetGlobalConfig(), openVikingRecordLoad().lastEndpoint)
	if !openVikingRegistryEntryOurs(reg, target) {
		return "", nil, false
	}
	return reg.URL, reg.Headers, true
}

// openVikingRememberResult 一次 remember 调用的结论。
type openVikingRememberResult struct {
	outcome string // openVikingCaptureAccepted / Failed / Unproductive
	err     error  // failed 的原因
	status  int    // HTTP 状态码(401/403 触发唤醒);传输错误为 0
}

// openVikingJSONRPCResponse JSON-RPC 响应的最小解码形态。
type openVikingJSONRPCResponse struct {
	ID    interface{} `json:"id"`
	Error *struct {
		Code    int         `json:"code"`
		Message string      `json:"message"`
		Data    interface{} `json:"data"`
	} `json:"error"`
	Result *struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"result"`
}

// openVikingFirstResultText result.content 里第一段有文本的 content(去首尾空白)。
func (v openVikingJSONRPCResponse) openVikingFirstResultText() string {
	if v.Result == nil {
		return ""
	}
	for _, c := range v.Result.Content {
		if t := strings.TrimSpace(c.Text); t != "" {
			return t
		}
	}
	return ""
}

// openVikingFailText 取 result.content[0].text 前 200 字符;没有文本时用固定文案。
func (v openVikingJSONRPCResponse) openVikingFailText() string {
	if v.Result != nil && len(v.Result.Content) > 0 {
		if t := strings.TrimSpace(v.Result.Content[0].Text); t != "" {
			r := []rune(t)
			if len(r) > 200 {
				r = r[:200]
			}
			return string(r)
		}
	}
	return "服务端返回 isError 且无说明"
}

// openVikingJudgeResponse 对一个 JSON-RPC 响应按 §5.4 判定表的「error 对象 /
// isError / Nothing was committed / 受理」四行分类(传输与非 200 两行在调用处)。
func openVikingJudgeResponse(v openVikingJSONRPCResponse) openVikingRememberResult {
	switch {
	case v.Error != nil:
		msg := strings.TrimSpace(v.Error.Message)
		if msg == "" {
			msg = fmt.Sprintf("服务端返回 JSON-RPC error %d", v.Error.Code)
		}
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("remember rejected: %s", msg), status: http.StatusOK}
	case v.Result != nil && v.Result.IsError:
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("remember isError: %s", v.openVikingFailText()), status: http.StatusOK}
	case strings.HasPrefix(v.openVikingFirstResultText(), openVikingUnproductivePrefix):
		return openVikingRememberResult{outcome: openVikingCaptureUnproductive, status: http.StatusOK}
	case v.Result != nil:
		return openVikingRememberResult{outcome: openVikingCaptureAccepted, status: http.StatusOK}
	default:
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("响应体无法解析: 既无 result 也无 error"), status: http.StatusOK}
	}
}

// openVikingDecodeJSONRPC 解一个 JSON-RPC 响应对象;id 与本次请求不匹配返回 false。
func openVikingDecodeJSONRPC(raw []byte) (openVikingJSONRPCResponse, bool) {
	var v openVikingJSONRPCResponse
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return v, false
	}
	return v, fmt.Sprint(v.ID) == fmt.Sprint(openVikingJSONRPCID)
}

// openVikingResponseFromSSE 从 text/event-stream 里取 `data:` 行中 id 匹配的
// JSON-RPC 响应。
func openVikingResponseFromSSE(raw []byte) (openVikingJSONRPCResponse, bool) {
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		if v, ok := openVikingDecodeJSONRPC([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:")))); ok {
			return v, true
		}
	}
	return openVikingJSONRPCResponse{}, false
}

// openvikingRememberPost MCP JSON-RPC tools/call remember,按 §5.4 响应判定表
// 分类(spec §5.4(b))。请求头维持 `Accept: application/json, text/event-stream`;
// 响应体读取上限 1 MiB。
//
//	传输错误(超时、连不上) → 失败;非 200 → 失败(401/403 另发唤醒);
//	200 application/json 的 JSON-RPC error 对象 / isError → 失败;
//	200 text/event-stream:取 data: 行里 id 匹配的响应再按同样规则判;
//	200 受理但 result 文本以 Nothing was committed 开头 → 未产出;
//	200 能解析出 result 且不属于以上各条 → 受理;200 无法解析 → 失败(保守)。
func openvikingRememberPost(ctx context.Context, endpoint string, headers map[string]string, messages []map[string]interface{}) openVikingRememberResult {
	payload := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      openVikingJSONRPCID,
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name":      "remember",
			"arguments": map[string]interface{}{"messages": messages},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("post %s: %w", endpoint, err)}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, openVikingCaptureMaxResponse))
	if resp.StatusCode != http.StatusOK {
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("remember status %d", resp.StatusCode), status: resp.StatusCode}
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	var v openVikingJSONRPCResponse
	var ok bool
	switch {
	case strings.Contains(ct, "text/event-stream"):
		v, ok = openVikingResponseFromSSE(raw)
	default:
		// 声明是 JSON(或没声明):先按整块 JSON 解;解不出再按 SSE 试——有的
		// 服务端在 200 上回 SSE 却不声明事件流类型。
		if v, ok = openVikingDecodeJSONRPC(raw); !ok {
			v, ok = openVikingResponseFromSSE(raw)
		}
	}
	if !ok {
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("响应体无法解析"), status: resp.StatusCode}
	}
	return openVikingJudgeResponse(v)
}

// ---------------------------------------------------------------------------
// §7.5 观测拨测:每 10 分钟轻探 /health;连续 3 次失败置「不可达」(edge 触发
// Warn 一次)。不做自动关停——静默降级是特性,但要可见。
// ---------------------------------------------------------------------------

const (
	openVikingProbeInterval = 10 * time.Minute
	openVikingProbeTimeout  = 5 * time.Second
	openVikingProbeFailMax  = 3
)

var openVikingProbeStart sync.Once

// StartOpenVikingProbe 启动拨测循环(boot 挂点;进程级一次)。首探即时(不等
// 首个 10m tick——否则前 10 分钟卡面恒「未探测」,审计批补)。每轮走
// openvikingPeriodicTick:拨测 + 周期 ticker 的唤醒条件。
func StartOpenVikingProbe() {
	openVikingProbeStart.Do(func() {
		go func() {
			openvikingPeriodicTick()
			ticker := time.NewTicker(openVikingProbeInterval)
			defer ticker.Stop()
			for range ticker.C {
				openvikingPeriodicTick()
			}
		}()
	})
}

// openvikingProbeHealthURL 由 MCP 入口推导健康端点:去尾斜杠、剥 /mcp 后缀、
// 拼 /health(顺序不可换,否则尾斜杠形态剥不掉后缀)。
func openvikingProbeHealthURL(endpoint string) string {
	base := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	base = strings.TrimSuffix(base, "/mcp")
	if base == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + "/health"
}

// openvikingProbeTick 单轮拨测(测试注入点):未启用/无本平台条目 → 状态复位跳过。
// 只更新状态,不发唤醒——自愈循环每次尝试之后与 apply 的异步拨测都调它;唤醒
// 条件只在 openvikingPeriodicTick(周期 ticker)里评估,防「失败 → 拨测发现未
// 对齐 → 唤醒 → 重试」自激成环。
func openvikingProbeTick() {
	if !config.GetGlobalConfig().EffectiveOpenVikingEnabled() {
		openVikingProbeFails.Store(0)
		openVikingProbeOK.Store(false)
		return
	}
	endpoint, _, ok := openvikingTransportFromRegistry()
	if !ok {
		openVikingProbeFails.Store(0)
		openVikingProbeOK.Store(false)
		return
	}
	healthURL := openvikingProbeHealthURL(endpoint)
	if healthURL == "" {
		return
	}
	client := &http.Client{Timeout: openVikingProbeTimeout}
	resp, err := client.Get(healthURL)
	if err == nil {
		resp.Body.Close()
	}
	healthy := err == nil && resp != nil && resp.StatusCode == http.StatusOK
	if healthy {
		if openVikingProbeFails.Load() >= openVikingProbeFailMax {
			logger.Info("openviking: probe recovered (连续失败后恢复)")
		}
		openVikingProbeFails.Store(0)
		openVikingProbeOK.Store(true)
		return
	}
	fails := openVikingProbeFails.Add(1)
	openVikingProbeOK.Store(false)
	if fails == openVikingProbeFailMax {
		logger.Warn(fmt.Sprintf("openviking: probe unreachable (连续 %d 次失败,仪表盘置红;不做自动关停)", fails))
	}
}

````

- [ ] 7.6 跑测试确认通过:

```bash
gofmt -l app/http/services/agent_openviking_capture.go app/http/services/agent_openviking_capture_test.go app/http/services/agent_openviking_redact.go app/http/services/agent_openviking_redact_test.go
go vet ./app/http/services/
go test ./app/http/services/ -run 'TestOpenVikingCaptureContent|TestOpenVikingRedact|TestOpenVikingRememberPostVerdictTable|TestOpenVikingCapture|TestOpenVikingProbe' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|EffectiveOpenViking|CustomerDeepMergePreservesOpenViking|AliangMCP|ClaudeTierMCP' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'OpenViking|EffectiveOpenViking|CustomerDeepMergePreservesOpenViking|AliangMCP|ClaudeTierMCP' -count=1
go test ./app/http/services/ -race -count=5 -run 'OpenVikingCapture|OpenVikingRememberPostVerdictTable|OpenVikingHealLoopRealProbeDoesNotWake|OpenVikingPeriodicTickRecheck'
```

预期:gofmt 无输出;vet 无输出;第一个计数 `16`;第二个计数 `134`;`ok  	aliang.one/nursorgate/app/http/services	<耗时>`;`-race` 那条同样 `ok`(相关测试无竞态)。

- [ ] 7.7 对照 spec §8「capture 条件」「capture 判定」「上云前处理」自查:

| spec §8 要求 | 用例 |
|---|---|
| 注册表条目不是 `oursReg`(BYO(registry) 态)时不发请求 | `TestOpenVikingCaptureSkipsForeignRegistryEntry` |
| 既有夹具补 `ManagedBy` | `setOpenVikingRegistryEntry`(夹具) |
| 存量无标记平台条目仍沉淀 | `TestOpenVikingCaptureUsesLegacyUnmarkedPlatformEntry` |
| §5.4 判定表逐行(传输错误、非 200、401/403、error 对象与兜底文案、isError 与兜底文案与 200 字符截断、SSE 四态、`Nothing was committed`、受理、不可解析体、id 不匹配) | `TestOpenVikingRememberPostVerdictTable` |
| 401/403 触发唤醒 | 同上(`401 触发唤醒`、`403 触发唤醒` 两行) |
| 记忆总闸:调用方 goroutine 读到 seam 为 false 时不发请求、各计数不变(经包装函数断言) | `TestOpenVikingCaptureMemoryGate` |
| `-race` 下相关测试无竞态 | 7.6 最后一条命令 |
| 带属性的 context 块、闭合与未闭合的 options 围栏、附件清单 | `TestOpenVikingCaptureContentSanitize`、`TestOpenVikingCaptureContentStripsUIArtifacts` |
| 脱敏表每条规则的应命中与不应命中(含 JSON 形态与连字符头名);`redacted=N` | `TestOpenVikingRedactRules`、`TestOpenVikingRedactCount` |

- [ ] 7.8 提交检查点。涉及文件:`app/http/services/agent_openviking_capture.go`、`agent_openviking_capture_test.go`、`agent_openviking_redact.go`、`agent_openviking_redact_test.go`。拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add app/http/services/agent_openviking_capture.go app/http/services/agent_openviking_capture_test.go app/http/services/agent_openviking_redact.go app/http/services/agent_openviking_redact_test.go
git commit -m "$(cat <<'EOF'
重写:OpenViking capture——只走本平台条目,响应判定表计数,记忆总闸,上云前脱敏

OpenViking 批次 1 spec §5.4。capture 只使用注册表中本平台接线的条目,BYO(registry)
态不沉淀。写入成功不再只看 HTTP 200:JSON-RPC error、result.isError、「Nothing was
committed」同样是 200,按判定表分类为 accepted/failed/unproductive 并计数,
capture committed 只在服务端真正受理时出现;401/403 另发唤醒。记忆总闸的 seam 在
调用方 goroutine 读一次后传入,关闭时整个 capture 静默返回。上云前剥 context 块、
aliang-options 围栏与附件位置清单,并按六条高精度规则脱敏密钥(表驱动,日志记
redacted=N)。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 8: 前端——OpenViking 卡状态区、跨卡刷新与 i18n

卡片的状态渲染自上而下首个命中,**一律取 `status.*`(运行态),不取未保存的表单态**(spec §5.6 状态表):

| 条件 | 灯 | 主文案(i18n 键) | 辅助 |
|---|---|---|---|
| status 无 `wiring_state` 字段(旧 runtime) | 灰 | 需升级 agent 后才能显示接线状态 | — |
| `!enabled && last_error` | 红 | 已关闭(清理未完成) | `last_error` + 重试 |
| `!enabled` | 灰 | 已关闭 | — |
| `wiring_state == byo` | 琥珀 | 检测到自带配置,未接管 | 按 `byo_surface` 措辞 + 接管自带配置 |
| `wiring_state == idle` | 灰 | 未探测 | 重试 |
| `wiring_state == failed` | 红 | 未接线 | `last_error` + 上次尝试时间 + 重试 |
| `wiring_state == partial` | 琥珀 | 已接线(部分未完成) | `last_error` + 重试 |
| `wiring_state == ok` 且 `probe_fails ≥ 3` | 红 | 服务不可达(连续 N 次失败) | 沉淀统计 |
| `wiring_state == ok` 且 `!probe_healthy` | 灰 | 探测中 / 连接不稳 | 沉淀统计 |
| `wiring_state == ok` | 绿 | 已接线 | 接线于 `<last_ok_at>` + 沉淀统计;`byo_surface == claude` 时附「自带条目未改写」+ 接管按钮;`last_error` 非空时显示「最近一次刷新失败」;`capture_last_outcome == unproductive` 时显示「最近一次服务端未产出记忆」 |

(旧 runtime 的判断排在最前:没有 `wiring_state` 字段就不可能命中后面的行。)其余要点:「已暂停」是独立徽标(`capture_paused_by_memory` 为真时叠加在 ok / partial / 探测中 / 服务不可达行);「平台托管」徽标仅在 `status.mode === 'managed'` 时渲染;删除按钮仅当 `status.enabled && status.mode === 'byo'` 时隐藏,与成对的「BYO 请自行管理」提示互斥、共用同一个条件;保存先 `$emit('save')`,随即 `applyOpenVikingNow({ openviking: payload })`,成败都刷新状态;「重试」不带载荷;「接管」在 `enabled && byo_surface` 非空时显示,表单有未保存修改时禁用并提示,二次确认后 `applyOpenVikingNow({ take_over: true })`;apply 之后追加一次 6 秒后的延迟刷新(取回异步拨测结果);「记忆」卡 apply 成功后 emit `applied`,父组件 `AgentPage` 调 OpenViking 卡的 `loadStatus()`(模板 ref)。

**Files:**
- Modify:`app/website/src/services/agentApi.js` —— 函数 `applyOpenVikingNow`(origin/master 第 144–146 行;并入隐私分支后第 144–146 行不变)与其后新增 `applyAgentMemorySettings`
- Test:`app/website/src/services/agentApi.openviking.test.js`(新建)
- Modify:`app/website/src/i18n/zh.js`、`app/website/src/i18n/en.js` —— 各五处
- Modify:`app/website/src/components/settings/agent/OpenVikingSettings.vue` —— **整体替换**(并入隐私分支带来的 purge 按钮逻辑已并入新内容)
- Modify:`app/website/src/components/settings/agent/OpenVikingSettings.test.js` —— **整体替换**
- Modify:`app/website/src/components/settings/AgentMemorySettings.vue` —— import、`emits` / `data`、函数 `onSwitchChange`(HEAD 第 366–376 行)
- Modify:`app/website/src/components/settings/AgentMemorySettings.test.js` —— mock、import、`mountComp`、`beforeEach`,并追加两个用例
- Modify:`app/website/src/components/settings/agent/AgentPage.vue` —— 模板里 `OpenVikingSettings` 与 `AgentMemorySettings` 两个标签、`methods`
- Test:`app/website/src/components/settings/agent/AgentPage.test.js`(新建)

**步骤(全部在 `app/website` 目录下执行 vitest 命令):**

- [ ] 8.1 **先写失败测试**。新建 `src/services/agentApi.openviking.test.js`(卡片测试 mock 了 agentApi,请求体成形的逻辑只能在这里验):

````js
import { afterEach, describe, expect, it, vi } from 'vitest';

// OpenViking apply 载荷 shaping 与记忆开关 apply(OpenViking 批次 1 spec §5.3):
// 这里锁住「什么情况下带请求体、带什么」——卡片测试 mock 了 agentApi,载荷成形
// 的逻辑只能在这里验。
vi.mock('../stores/auth', () => ({ syncUnauthenticatedAuthState: vi.fn() }));
vi.mock('./authFailure', () => ({ handleAuthenticationFailure: vi.fn() }));
vi.mock('./assistPrefix', () => ({ assistPrefix: () => '' }));

import { applyAgentMemorySettings, applyOpenVikingNow } from './agentApi';

const fetchMock = vi.fn(async () => ({
  ok: true,
  status: 200,
  json: async () => ({ code: 0, data: { wiring_state: 'ok' } }),
}));

function lastCall() {
  const [url, init] = fetchMock.mock.calls.at(-1);
  return { url, method: init.method, body: typeof init.body === 'string' ? JSON.parse(init.body) : undefined };
}

describe('applyOpenVikingNow 载荷成形(spec §5.3 请求体分类)', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockClear();
  });

  it('不传:不带请求体(「重试」=读 runtime 内存配置)', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyOpenVikingNow();
    expect(lastCall()).toEqual({ url: '/api/agent/openviking/apply', method: 'POST', body: undefined });
  });

  it('{ openviking: {...} }:载荷即真相,原样作为 openviking 段', async () => {
    vi.stubGlobal('fetch', fetchMock);
    const section = { enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'k' };
    await applyOpenVikingNow({ openviking: section });
    expect(lastCall().body).toEqual({ openviking: section });
  });

  it('{ take_over: true }:只带接管意图,不带配置段', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyOpenVikingNow({ take_over: true });
    expect(lastCall().body).toEqual({ take_over: true });
  });

  it('载荷与接管同时出现:两样都带', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyOpenVikingNow({ take_over: true, openviking: { enabled: true } });
    expect(lastCall().body).toEqual({ take_over: true, openviking: { enabled: true } });
  });

  it('空段 / take_over 非 true:归入不带载荷', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyOpenVikingNow({ openviking: {} });
    expect(lastCall().body).toBeUndefined();
    await applyOpenVikingNow({ openviking: {}, take_over: false });
    expect(lastCall().body).toBeUndefined();
  });

  it('失败结果(HTTP 500 信封)抛错,由卡片红显', async () => {
    vi.stubGlobal('fetch', fetchMock);
    fetchMock.mockResolvedValueOnce({ ok: false, status: 500, json: async () => ({ code: 500, msg: 'managed 铸 key 未就绪' }) });
    await expect(applyOpenVikingNow()).rejects.toThrow('managed 铸 key 未就绪');
  });
});

describe('applyAgentMemorySettings(spec §5.3(b))', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockClear();
  });

  it('POST /api/agent/memory/apply,body 为 {memory_enabled}', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyAgentMemorySettings({ memory_enabled: false });
    expect(lastCall()).toEqual({ url: '/api/agent/memory/apply', method: 'POST', body: { memory_enabled: false } });
    await applyAgentMemorySettings({ memory_enabled: true });
    expect(lastCall().body).toEqual({ memory_enabled: true });
  });

  it('缺省 / null:Go 侧一律不改内存值(缺省键被 JSON 省略,null 原样发送)', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyAgentMemorySettings();
    expect(lastCall().body).toEqual({});
    await applyAgentMemorySettings({ memory_enabled: null });
    expect(lastCall().body).toEqual({ memory_enabled: null });
  });
});

````

- [ ] 8.2 跑一遍确认失败:

```bash
npx vitest run src/services/agentApi.openviking.test.js
```

预期:`Tests  … failed`。失败原因指向 `applyAgentMemorySettings`(模块 `./agentApi` 还没有这个导出),以及带载荷的 `applyOpenVikingNow` 没有发送请求体的断言失败。

- [ ] 8.3 **写实现**。`src/services/agentApi.js`,把函数 `applyOpenVikingNow`:

```js
export async function applyOpenVikingNow() {
  return request('/api/agent/openviking/apply', { method: 'POST' });
}

```

  整段替换为:

```js
// 显式 apply(批次 1 spec §5.3),payload 可选:
//   - 不传:不带请求体,runtime 读自己的内存配置(「重试」;旧前端/混版兼容);
//   - { openviking: {...} }:载荷即真相,runtime 同步进内存后接线(保存);
//   - { take_over: true }:跳过 BYO 判定,按已保存配置对齐三处(接管自带配置),
//     可与 openviking 段同时出现。
// 空段不发送:{"openviking": {}} 在 Go 侧等价于不带载荷,留着只会误导读代码的人。
// failed → HTTP 500(抛错,状态已记录,调用方照常刷新把原因渲染出来);partial /
// byo → 200,卡片用琥珀色呈现。
export async function applyOpenVikingNow(payload) {
  const section = payload && typeof payload.openviking === 'object' && payload.openviking !== null
    ? payload.openviking
    : null;
  const hasSection = !!section && Object.keys(section).length > 0;
  const hasTakeOver = !!payload && payload.take_over === true;
  if (!hasSection && !hasTakeOver) {
    return request('/api/agent/openviking/apply', { method: 'POST' });
  }
  const body = {};
  if (hasSection) body.openviking = section;
  if (hasTakeOver) body.take_over = true;
  return request('/api/agent/openviking/apply', {
    method: 'POST',
    body: JSON.stringify(body),
  });
}

// 「记忆」总开关 apply(批次 1 spec §5.3(b)):经 core 代理到 runtime 同步内存
// (capture 在 runtime)。只有选「开启」或「关闭」时才调;null / 缺省不改内存值。
export async function applyAgentMemorySettings({ memory_enabled: memoryEnabled } = {}) {
  return request('/api/agent/memory/apply', {
    method: 'POST',
    body: JSON.stringify({ memory_enabled: memoryEnabled }),
  });
}

```

- [ ] 8.4 跑测试确认通过:

```bash
npx vitest run src/services/agentApi.openviking.test.js
```

预期:`✓ src/services/agentApi.openviking.test.js (8 tests)`,`Tests  8 passed (8)`。

- [ ] 8.5 **i18n(必须先于组件,键集相等测试才过)**。(行号提示:origin/master 上 `openViking_*` 段整体下移 24 行——zh.js 的 `openViking_description` 在 813、`openViking_statusHealthy…notRegistered` 在 825–831、`agent_memory_switch_hint` 在 1755;en.js 对应 813、825–831、1753。old 片段逐字成立,按键名定位。)`src/i18n/zh.js` 五处替换:

  (1) 卡片描述(写实):

```js
  openViking_description: '默认开启（托管模式）：每轮对话的用户消息与助手回复会在回合成功后自动上传至云端记忆库，跨设备检索共享；记忆提取由模型服务处理。选择「关闭」并保存即停止上传并移除托管条目（云端已存数据保留，可用「删除云端记忆」清除）。',

```

  替换为:

```js
  openViking_description: '默认开启（托管模式）：当 MCP 注册表里由平台接线了 openviking 条目时，开启记忆后 AliangCode 内核的对话会沉淀到该条目指向的服务；受「记忆」总开关控制。选择「关闭」并保存即移除托管条目（云端已存数据保留，可用「删除云端记忆」清除）。详见「数据与隐私」。',

```

  (2) 状态文案块——删除退役键 `openViking_statusUnknown`、`openViking_statusHealthy`、`openViking_statusFailing`、`openViking_registered`、`openViking_notRegistered`、`openViking_byoHint`,新增 24 个键(`openViking_statusOff`「已关闭」保留,灰「已关闭」行沿用):

```js
  openViking_statusHealthy: '连接正常',
  openViking_statusFailing: '连续失败 ≥3 次',
  openViking_statusUnknown: '未探测',
  openViking_statusOff: '已关闭',
  openViking_registered: '已注册',
  openViking_byoHint: '检测到自有 OpenViking 配置,平台未接管',
  openViking_notRegistered: '未注册',

```

  替换为:

```js
  openViking_statusOff: '已关闭',
  // 接线状态(OpenViking 批次 1 spec §5.6 状态表;一律取运行态 status.*)
  openViking_stateIdle: '未探测',
  openViking_stateByo: '检测到自带配置,未接管',
  openViking_stateFailed: '未接线',
  openViking_statePartial: '已接线(部分未完成)',
  openViking_stateWired: '已接线',
  openViking_stateProbing: '探测中 / 连接不稳',
  openViking_stateUnreachable: '服务不可达(连续 {count} 次失败)',
  openViking_stateOffDirty: '已关闭(清理未完成)',
  openViking_stateLegacy: '需升级 agent 后才能显示接线状态',
  openViking_pausedBadge: '已暂停',
  openViking_memorySwitchOffNote: '「记忆」总开关已关闭',
  openViking_wiredAt: '接线于 {time}',
  openViking_attemptAt: '上次尝试 {time}',
  openViking_retry: '重试',
  openViking_byoRegistryNote: 'MCP 注册表中的 openviking 条目为自带配置,平台未改写',
  openViking_byoClaudeNote: '「~/.claude.json」中的自带条目未改写',
  openViking_takeOver: '接管自带配置',
  openViking_takeOverDirtyHint: '表单有未保存修改,请先保存再接管',
  openViking_takeOverConfirm: '将按当前已保存的接入模式改写三处(MCP 注册表、~/.claude.json、codex 配置),覆盖其中的自带 openviking 条目。确定接管吗?',
  openViking_captureStats: '本次运行以来已沉淀 {ok} 次 · 失败 {failed} 次 · 未产出 {unproductive} 次',
  openViking_captureLastAt: '最近 {time}',
  openViking_captureLastFailed: '最近一次失败:{error}',
  openViking_captureUnproductive: '最近一次服务端未产出记忆',
  openViking_refreshFailed: '最近一次刷新失败:{error}',

```

  (3) 「记忆」开关 hint(补「关闭后同样不会沉淀到 OpenViking」),并新增 apply 失败文案键:

```js
  agent_memory_switch_hint: '关闭后内核不提取也不注入记忆；手动管理不受影响。显式值落盘后，选回「跟随默认」不会清除它。',

```

  替换为:

```js
  agent_memory_switch_hint: '关闭后内核不提取也不注入记忆,同样不会沉淀到 OpenViking;手动管理不受影响。显式值落盘后,选回「跟随默认」不会清除它。',
  agent_memory_apply_failed: '记忆开关未能立即生效(配置已保存,重启 agent 后生效):{error}',

```

  (4) 隐私弹层「对话记忆」一段(写明:默认开;只有 AliangCode(agentcore)内核的对话会被自动上传,claude 与 codex 内核不会;关闭「记忆」总开关即停止上传):

```js
  dataPrivacy_memory_body: '默认开启（托管模式）：每轮对话的用户消息与助手回复，在回合成功后自动上传至运营方云端记忆库（openviking.aliang.xin），用于跨设备记忆检索；记忆提取处理会经过运营方配置的模型服务（含第三方大模型供应商）。工具调用记录与模型内部推理不在上传范围。关闭本功能即停止上传，已存数据保留至你主动删除（关闭不会删除）；若运营方终止本服务，将按届时公布的迁移/删除政策处理。',

```

  替换为:

```js
  dataPrivacy_memory_body: '默认开启（托管模式）：只有 AliangCode（agentcore）内核的对话会被自动上传——每轮对话的用户消息与助手回复，在回合成功后上传至运营方云端记忆库（openviking.aliang.xin），用于跨设备记忆检索；claude 与 codex 内核的对话不会上传。记忆提取处理会经过运营方配置的模型服务（含第三方大模型供应商）。工具调用记录与模型内部推理不在上传范围。关闭设置页「记忆」总开关即停止上传；关闭 OpenViking 卡只移除接线，已存数据保留至你主动删除（关闭不会删除）。若运营方终止本服务，将按届时公布的迁移/删除政策处理。',

```

  (5) 隐私弹层「删除」一段(写明:「删除云端记忆」会删除账户在 OpenViking 的全部记忆,已升级的设备随后自动建立新的空身份继续沉淀——有对话的在下一轮之后,其余最迟约一天;未启用与未接管的除外;卡片自带模式不支持云端删除):

```js
  dataPrivacy_delete_body: '你可在「设置 → OpenViking 卡 → 删除云端记忆」一键清除全部云端记忆，该操作不可恢复且作用于你账户的所有设备（BYO 模式请在你的部署中自行管理）。',

```

  替换为:

```js
  dataPrivacy_delete_body: '你可在「设置 → OpenViking 卡 → 删除云端记忆」一键清除全部云端记忆，该操作不可恢复且作用于你账户的所有设备（卡片自带模式不支持云端删除，请在你的部署中自行管理）。删除后，已升级到本版的设备会自动建立新的空身份继续沉淀：有对话的在下一轮之后，其余最迟约一天；未启用与未接管的设备除外。',

```

  `src/i18n/en.js` 同样五处,英文文案:

  (1)

```js
  openViking_description: 'On by default (managed mode): each turn\'s user message and assistant reply are automatically uploaded to the cloud memory store after the turn succeeds, and shared across devices; memory extraction is handled by the model service. Choosing "Off" and saving stops uploads and removes the managed entries (cloud data already stored is kept; use "Delete cloud memories" to clear it).',

```

  替换为:

```js
  openViking_description: 'On by default (managed mode): when the platform has wired an openviking entry in the MCP registry, conversations on the AliangCode kernel are captured to the service that entry points to once memory is on; controlled by the "Memory" master switch. Choosing "Off" and saving removes the managed entries (cloud data already stored is kept; use "Delete cloud memories" to clear it). See "Data & Privacy".',

```

  (2)

```js
  openViking_statusHealthy: 'Healthy',
  openViking_statusFailing: 'Failing ≥3 in a row',
  openViking_statusUnknown: 'Not probed',
  openViking_statusOff: 'Off',
  openViking_registered: 'Registered',
  openViking_byoHint: 'Own OpenViking config detected — not managed by the platform',
  openViking_notRegistered: 'Not registered',

```

  替换为:

```js
  openViking_statusOff: 'Off',
  // Wiring state (OpenViking batch 1 spec §5.6 state table; always from runtime status.*)
  openViking_stateIdle: 'Not probed',
  openViking_stateByo: 'Self-hosted config detected, not taken over',
  openViking_stateFailed: 'Not wired',
  openViking_statePartial: 'Wired (partially incomplete)',
  openViking_stateWired: 'Wired',
  openViking_stateProbing: 'Probing / unstable connection',
  openViking_stateUnreachable: 'Service unreachable ({count} consecutive failures)',
  openViking_stateOffDirty: 'Off (cleanup incomplete)',
  openViking_stateLegacy: 'Upgrade the agent to show wiring state',
  openViking_pausedBadge: 'Paused',
  openViking_memorySwitchOffNote: 'The "Memory" master switch is off',
  openViking_wiredAt: 'Wired at {time}',
  openViking_attemptAt: 'Last attempt {time}',
  openViking_retry: 'Retry',
  openViking_byoRegistryNote: 'The openviking entry in the MCP registry is self-hosted and was left untouched',
  openViking_byoClaudeNote: 'The self-hosted entry in "~/.claude.json" was left untouched',
  openViking_takeOver: 'Take over self-hosted config',
  openViking_takeOverDirtyHint: 'You have unsaved changes; save before taking over',
  openViking_takeOverConfirm: 'This rewrites all three places (MCP registry, ~/.claude.json, codex config) per the saved access mode, overwriting the self-hosted openviking entries. Take over?',
  openViking_captureStats: 'Since this run: {ok} captured · {failed} failed · {unproductive} unproductive',
  openViking_captureLastAt: 'last {time}',
  openViking_captureLastFailed: 'last failure: {error}',
  openViking_captureUnproductive: 'The last capture produced no memory on the server',
  openViking_refreshFailed: 'Last refresh failed: {error}',

```

  (3)

```js
  agent_memory_switch_hint: 'When off, the kernel neither extracts nor injects memories; manual management is unaffected. An already-saved explicit value is not cleared by switching back to follow default.',

```

  替换为:

```js
  agent_memory_switch_hint: 'When off, the kernel neither extracts nor injects memories, and nothing is captured to OpenViking either; manual management is unaffected. An already-saved explicit value is not cleared by switching back to follow default.',
  agent_memory_apply_failed: 'The memory switch did not take effect immediately (config saved; takes effect after the agent restarts): {error}',

```

  (4) 隐私弹层「对话记忆」一段:

```js
  dataPrivacy_memory_body: 'On by default (managed mode): for each conversation turn, your user message and the assistant reply are automatically uploaded to the operator\'s cloud memory store (openviking.aliang.xin) after the turn succeeds, for cross-device memory retrieval; memory extraction is processed through model services configured by the operator (including third-party LLM providers). Tool call records and internal model reasoning are not uploaded. Turning this off stops future uploads; already stored data is kept until you delete it (turning off does not delete). If the operator discontinues the service, it will be handled under the migration/deletion policy published at that time.',

```

  替换为:

```js
  dataPrivacy_memory_body: 'On by default (managed mode): only conversations on the AliangCode (agentcore) kernel are automatically uploaded — for each turn, the user message and the assistant reply are sent to the operator\'s cloud memory store (openviking.aliang.xin) after the turn succeeds, for cross-device memory retrieval; conversations on the claude and codex kernels are not uploaded. Memory extraction is processed through model services configured by the operator (including third-party LLM providers). Tool call records and internal model reasoning are not uploaded. Turning off the "Memory" master switch in Settings stops uploads; turning the OpenViking card off only removes the wiring, and stored data is kept until you delete it (turning off does not delete). If the operator discontinues the service, it will be handled under the migration/deletion policy published at that time.',

```

  (5) 隐私弹层「删除」一段:

```js
  dataPrivacy_delete_body: 'You can clear all cloud memory with one click under Settings → OpenViking card → Delete cloud memory. This action is irreversible and applies to every device on your account (in BYO mode, manage this yourself in your own deployment).',

```

  替换为:

```js
  dataPrivacy_delete_body: 'You can clear all cloud memory with one click under Settings → OpenViking card → Delete cloud memory. This action is irreversible and applies to every device on your account (cloud deletion is not supported in BYO card mode; manage it in your own deployment). Afterwards, devices already upgraded to this version automatically create a new empty identity and keep capturing: after the next turn if there are conversations, otherwise within about a day; devices that are disabled or not taken over are excluded.',

```

- [ ] 8.6 跑 i18n 与隐私弹层测试:

```bash
npx vitest run src/i18n/i18n.test.js src/components/settings/agent/DataPrivacyDialog.test.js
```

预期:`Tests  5 passed (5)`(i18n 2 + 隐私弹层 3)。

- [ ] 8.7 **先写失败测试**。把 `src/components/settings/agent/OpenVikingSettings.test.js` 整体替换为(保留隐私分支带入的透传链用例,把 purge 谓词用例改成按 `status` 判定,新增状态表 / 徽标 / 保存 / 重试 / 接管的挂载用例):

````js
// OpenVikingSettings 测试(2026-11-26 默认开翻转随批;2026-11-27 数据与隐私批增补
// purge 谓词;OpenViking 批次 1 spec §5.6/§8「vitest」重写状态区并补挂载用例)。
// 钉四组:
// ① 透传链:卡片载荷经 buildCustomerSavePatch 必须产出 openviking diff(翻转
//    前白名单漏键,保存 200 但永不落盘——Phase2 预存缺口,对抗评审坐实);
//    GET 回显 normalizeOpenVikingConfig 对后端 customer.openviking 段原样透出
//    (缺键=不挂键,后端 nil=默认开;非布尔 enabled 不进 patch 不清用户配置);
// ② 状态表每一行的渲染、「已暂停」徽标的叠加与条件、「平台托管」徽标;
// ③ 保存带载荷且 apply 失败后仍刷新状态;partial 不弹红框;重试不带载荷;接管;
// ④ purge 可见性谓词 openVikingPurgeAvailable:仅 BYO 激活态隐藏删除按钮,
//    关闭态/托管态一律可用(spec §5.6——关闭只停上传,云端已存数据靠按钮清)。
//
// 挂载用 createApp + jsdom 手法(仓内无 @vue/test-utils)。i18n 与 agentApi 必须
// mock:前者避免 locale 依赖,后者阻止 mounted 的真实网络请求。断言走 i18n 键名
// (mock t 原样回键,插值参数尾随拼接),不硬编码文案。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../../../i18n', () => ({
  useI18n: () => ({
    t: (k, params = {}) => (params && Object.keys(params).length ? `${k} ${Object.values(params).join(' ')}` : k),
  }),
}));

vi.mock('../../../composables/useErrorDialog', () => ({
  showErrorDialog: vi.fn(),
}));

vi.mock('../../../services/agentApi', () => ({
  getOpenVikingStatus: vi.fn(),
  applyOpenVikingNow: vi.fn(),
  purgeOpenViking: vi.fn(),
}));

import { createApp, h } from 'vue';
import { buildCustomerSavePatch } from '../../SettingsPage.vue';
import { normalizeOpenVikingConfig } from '../../../utils/agentCoreSettings';
import OpenVikingSettings, { openVikingPurgeAvailable } from './OpenVikingSettings.vue';
import { showErrorDialog } from '../../../composables/useErrorDialog';
import { getOpenVikingStatus, applyOpenVikingNow } from '../../../services/agentApi';

describe('SettingsPage openviking 透传链(卡片载荷→提交 patch)', () => {
  it('OpenVikingSettings 卡片载荷产出 openviking diff(关闭:enabled:false+保留 mode)', () => {
    // 卡片 off 态 save():{enabled:false, mode:'managed', endpoint:'', api_key:''}
    const patch = buildCustomerSavePatch(
      { openviking: { enabled: false, mode: 'managed', endpoint: '', api_key: '' } },
      {}
    );
    expect(patch.openviking).toEqual({ enabled: false, mode: 'managed' });
  });

  it('BYO 载荷四键全量 diff(managed→byo+endpoint+api_key)', () => {
    const patch = buildCustomerSavePatch(
      { openviking: { enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'sk-x' } },
      { openviking: { enabled: false, mode: 'managed' } }
    );
    expect(patch.openviking).toEqual({
      enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'sk-x'
    });
  });

  it('其余卡载荷(代理三段)不得把 openviking 段归零(父层合并兜底)', () => {
    const current = {
      proxy: { enable: true, type: 'ssh', server: 'old:22' },
      openviking: { enabled: false, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'sk-x' }
    };
    const patch = buildCustomerSavePatch(
      { proxy: { enable: true, type: 'http', server: 'new:8080' }, ai_rules: {}, proxy_rules: [] },
      current
    );
    expect(patch.openviking).toBeUndefined();
    expect(patch.proxy.server).toBe('new:8080');
  });

  it('GET 回显形态白名单透传:已知段原样出、缺段/异形=undefined(不挂键)', () => {
    expect(normalizeOpenVikingConfig({
      enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'k'
    })).toEqual({
      enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'k'
    });
    expect(normalizeOpenVikingConfig(undefined)).toBeUndefined();
    // mode 空白不产出(enabled 空缺时全空段不进 patch,后端 nil=默认开)
    expect(normalizeOpenVikingConfig({ mode: '  ' })).toBeUndefined();
  });

  it('非布尔 enabled / 未知形态不进 patch(三态;不清用户配置)', () => {
    expect(normalizeOpenVikingConfig({ enabled: 'yes' })).toBeUndefined();
    expect(normalizeOpenVikingConfig(null)).toBeUndefined();
    expect(normalizeOpenVikingConfig({ mode: 'managed' })).toEqual({ mode: 'managed' });
  });
});

describe('openVikingPurgeAvailable(spec §5.6:仅 status.enabled && status.mode === byo 时隐藏)', () => {
  it('BYO 激活态隐藏', () => {
    expect(openVikingPurgeAvailable({ enabled: true, mode: 'byo' })).toBe(false);
  });
  it('关闭态可用(唯一删除通道)——即使保存模式为自带', () => {
    expect(openVikingPurgeAvailable({ enabled: false, mode: 'byo' })).toBe(true);
  });
  it('托管态可用', () => {
    expect(openVikingPurgeAvailable({ enabled: true, mode: 'managed' })).toBe(true);
  });
});

// —— 挂载用例 ——

// statusFixture 仪表盘卡读点全集(OpenVikingStatus 契约),默认是一条「已接线」的绿。
function statusFixture(over = {}) {
  return {
    enabled: true,
    mode: 'managed',
    registered: true,
    probe_healthy: true,
    probe_fails: 0,
    byo_detected: false,
    byo_surface: '',
    wiring_state: 'ok',
    last_attempt_at: '',
    last_ok_at: '2026-12-06T00:00:00Z',
    last_error: '',
    memory_enabled: true,
    capture_paused_by_memory: false,
    capture_ok: 0,
    capture_failed: 0,
    capture_unproductive: 0,
    capture_last_at: '',
    capture_last_error: '',
    capture_last_outcome: '',
    ...over,
  };
}

// 微任务冲刷 + 一个宏任务兜底:mounted → loadStatus 的 await 链要在断言前落定。
async function flush(rounds = 12) {
  for (let i = 0; i < rounds; i += 1) await Promise.resolve();
  await new Promise((resolve) => setTimeout(resolve, 0));
}

const mountedApps = [];

function mountCard(config = { openviking: { enabled: true, mode: 'managed' } }, listeners = {}) {
  const el = document.createElement('div');
  const app = createApp({
    render: () => h(OpenVikingSettings, { config, loading: false, saving: false, ...listeners }),
  });
  app.mount(el);
  mountedApps.push(app);
  return el;
}

function stateText(el) {
  const node = el.querySelector('[data-testid="openviking-state"]');
  return node ? node.textContent.replace(/\s+/g, ' ').trim() : '';
}

function auxTexts(el) {
  return [...el.querySelectorAll('[data-testid="openviking-status-aux"]')].map((n) => n.textContent.trim());
}

function statusAreaText(el) {
  const node = el.querySelector('[data-testid="openviking-status"]');
  return node ? node.textContent.replace(/\s+/g, ' ').trim() : '';
}

function click(el, testid) {
  const node = el.querySelector(`[data-testid="${testid}"]`);
  if (!node) throw new Error(`missing node ${testid}`);
  node.click();
}

function setRadio(el, value) {
  const input = el.querySelector(`[data-testid="openviking-mode-${value}"]`);
  if (!input) throw new Error(`missing radio ${value}`);
  input.checked = true;
  input.dispatchEvent(new Event('change'));
}

function setInput(el, testid, value) {
  const input = el.querySelector(`[data-testid="${testid}"]`);
  if (!input) throw new Error(`missing input ${testid}`);
  input.value = value;
  input.dispatchEvent(new Event('input'));
}

beforeEach(() => {
  vi.mocked(getOpenVikingStatus).mockReset();
  vi.mocked(applyOpenVikingNow).mockReset();
  vi.mocked(showErrorDialog).mockClear();
  vi.stubGlobal('confirm', vi.fn(() => true));
});

afterEach(() => {
  // 卸载全部挂载实例:清掉 apply 之后 6 秒延迟刷新的定时器
  while (mountedApps.length) mountedApps.pop().unmount();
  vi.unstubAllGlobals();
});

describe('OpenVikingSettings 状态表(spec §5.6,自上而下首个命中,一律取 status.*)', () => {
  const rows = [
    { name: '已关闭+清理未完成 → 红', over: { enabled: false, wiring_state: 'off', last_error: '清理未完成: x' }, state: 'openViking_stateOffDirty', tone: 'bg-red-50', aux: ['清理未完成: x'], retry: true },
    { name: '已关闭 → 灰', over: { enabled: false, wiring_state: 'off' }, state: 'openViking_statusOff', tone: 'bg-slate-100', retry: false },
    { name: 'byo(registry) → 琥珀+接管', over: { wiring_state: 'byo', byo_surface: 'registry' }, state: 'openViking_stateByo', tone: 'bg-amber-50', aux: ['openViking_byoRegistryNote'], retry: false, takeOver: true },
    { name: 'byo(claude) → 琥珀+接管', over: { wiring_state: 'byo', byo_surface: 'claude' }, state: 'openViking_stateByo', tone: 'bg-amber-50', aux: ['openViking_byoClaudeNote'], takeOver: true },
    { name: 'idle → 灰+重试', over: { wiring_state: 'idle' }, state: 'openViking_stateIdle', tone: 'bg-slate-100', retry: true },
    { name: 'failed → 红+原因+上次尝试+重试', over: { wiring_state: 'failed', last_error: 'managed 铸 key 未就绪', last_attempt_at: '2026-12-06T01:00:00Z' }, state: 'openViking_stateFailed', tone: 'bg-red-50', aux: ['managed 铸 key 未就绪', 'openViking_attemptAt 2026-12-06T01:00:00Z'], retry: true },
    { name: 'partial → 琥珀+原因+重试', over: { wiring_state: 'partial', last_error: 'claude 条目写入失败' }, state: 'openViking_statePartial', tone: 'bg-amber-50', aux: ['claude 条目写入失败'], retry: true },
    { name: 'partial+claude 提示态 → 琥珀+原因+未改写提示+接管', over: { wiring_state: 'partial', last_error: 'codex 块同步失败', byo_surface: 'claude' }, state: 'openViking_statePartial', tone: 'bg-amber-50', aux: ['codex 块同步失败', 'openViking_byoClaudeNote'], retry: true, takeOver: true },
    { name: 'ok 且连败≥3 → 红服务不可达', over: { probe_fails: 3, probe_healthy: false }, state: 'openViking_stateUnreachable 3', tone: 'bg-red-50', stats: true },
    { name: 'ok 且未健康 → 灰探测中', over: { probe_healthy: false }, state: 'openViking_stateProbing', tone: 'bg-slate-100', stats: true },
    { name: 'ok → 绿已接线+接线于+沉淀统计', over: {}, state: 'openViking_stateWired', tone: 'bg-emerald-100', aux: ['openViking_wiredAt 2026-12-06T00:00:00Z'], stats: true },
    { name: 'ok+claude 提示态 → 绿+未改写提示+接管', over: { byo_surface: 'claude' }, state: 'openViking_stateWired', aux: ['openViking_byoClaudeNote'], takeOver: true, stats: true },
    { name: 'ok+last_error → 最近一次刷新失败', over: { last_error: 'credential endpoint status 503' }, state: 'openViking_stateWired', aux: ['openViking_refreshFailed credential endpoint status 503'], stats: true },
    { name: 'ok+未产出 → 最近一次服务端未产出记忆', over: { capture_last_outcome: 'unproductive' }, state: 'openViking_stateWired', aux: ['openViking_captureUnproductive'], stats: true },
    { name: '旧 runtime(无 wiring_state)→ 灰需升级,无重试无接管', over: { wiring_state: '' }, state: 'openViking_stateLegacy', tone: 'bg-slate-100', retry: false, takeOver: false },
  ];
  for (const row of rows) {
    it(row.name, async () => {
      getOpenVikingStatus.mockResolvedValue(statusFixture(row.over));
      const el = mountCard();
      await flush();
      const text = stateText(el);
      if (row.tone) {
        const node = el.querySelector('[data-testid="openviking-state"]');
        expect(node.className).toContain(row.tone);
      }
      if (row.state === 'openViking_stateUnreachable 3') {
        expect(text).toBe('openViking_stateUnreachable 3');
      } else {
        expect(text).toBe(row.state);
      }
      for (const a of row.aux || []) expect(auxTexts(el)).toContain(a);
      expect(!!el.querySelector('[data-testid="openviking-retry"]')).toBe(!!row.retry);
      expect(!!el.querySelector('[data-testid="openviking-takeover"]')).toBe(!!row.takeOver);
      expect(!!el.querySelector('[data-testid="openviking-capture-stats"]')).toBe(!!row.stats);
    });
  }

  it('沉淀统计渲染计数与最近时间,失败原因并列', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({
      capture_ok: 5, capture_failed: 2, capture_unproductive: 1,
      capture_last_at: '2026-12-06T02:00:00Z', capture_last_error: 'remember status 502',
    }));
    const el = mountCard();
    await flush();
    const stats = el.querySelector('[data-testid="openviking-capture-stats"]').textContent;
    expect(stats).toContain('openViking_captureStats 5 2 1');
    expect(stats).toContain('openViking_captureLastAt 2026-12-06T02:00:00Z');
    expect(stats).toContain('openViking_captureLastFailed remember status 502');
  });

  it('「平台托管」徽标仅在托管模式渲染', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ mode: 'managed' }));
    let el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-managed-badge"]')).not.toBeNull();
    getOpenVikingStatus.mockResolvedValue(statusFixture({ mode: 'byo' }));
    el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-managed-badge"]')).toBeNull();
  });
});

describe('「已暂停」独立徽标', () => {
  const overlayRows = [
    { name: '绿 ok', over: {} },
    { name: 'partial', over: { wiring_state: 'partial', last_error: 'x' } },
    { name: '探测中', over: { probe_healthy: false } },
    { name: '服务不可达', over: { probe_fails: 3, probe_healthy: false } },
  ];
  for (const row of overlayRows) {
    it(`叠加在「${row.name}」行`, async () => {
      getOpenVikingStatus.mockResolvedValue(statusFixture({ ...row.over, capture_paused_by_memory: true }));
      const el = mountCard();
      await flush();
      expect(el.querySelector('[data-testid="openviking-paused-badge"]').textContent).toBe('openViking_pausedBadge');
      expect(statusAreaText(el)).toContain('openViking_memorySwitchOffNote');
    });
  }
  const noOverlayRows = [
    { name: 'byo', over: { wiring_state: 'byo', byo_surface: 'registry' } },
    { name: 'failed', over: { wiring_state: 'failed', last_error: 'x' } },
    { name: 'idle', over: { wiring_state: 'idle' } },
    { name: '已关闭', over: { enabled: false, wiring_state: 'off' } },
  ];
  for (const row of noOverlayRows) {
    it(`不叠加在「${row.name}」行`, async () => {
      getOpenVikingStatus.mockResolvedValue(statusFixture({ ...row.over, capture_paused_by_memory: true }));
      const el = mountCard();
      await flush();
      expect(el.querySelector('[data-testid="openviking-paused-badge"]')).toBeNull();
    });
  }
  it('徽标条件:capture_paused_by_memory 为假时不显示(即使别处看着像暂停)', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ capture_paused_by_memory: false, memory_enabled: true }));
    const el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-paused-badge"]')).toBeNull();
  });
});

describe('删除云端记忆按钮与成对提示', () => {
  it('关闭态但保存模式为自带:按钮仍可见,提示不出现', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ enabled: false, mode: 'byo', wiring_state: 'off' }));
    const el = mountCard({ openviking: { enabled: false, mode: 'byo' } });
    await flush();
    expect(el.querySelector('[data-testid="openviking-purge"]')).not.toBeNull();
    expect(el.querySelector('[data-testid="openviking-purge-byo-hint"]')).toBeNull();
  });
  it('已启用且卡片为自带:按钮隐藏,只出现成对提示', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ enabled: true, mode: 'byo', wiring_state: 'ok' }));
    const el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-purge"]')).toBeNull();
    expect(el.querySelector('[data-testid="openviking-purge-byo-hint"]').textContent).toContain('openViking_purgeByoHint');
  });
  it('托管态:按钮可见,提示不出现', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ enabled: true, mode: 'managed' }));
    const el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-purge"]')).not.toBeNull();
    expect(el.querySelector('[data-testid="openviking-purge-byo-hint"]')).toBeNull();
  });
});

describe('保存 / 重试 / 接管', () => {
  it('保存:先 emit save,随即带同一份载荷 apply;apply 失败后仍刷新状态并红显', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture());
    applyOpenVikingNow.mockRejectedValue(new Error('managed 铸 key 未就绪:未登录,等待登录后重试'));
    const onSave = vi.fn();
    const el = mountCard({ openviking: { enabled: true, mode: 'managed' } }, { onSave });
    await flush();
    expect(getOpenVikingStatus).toHaveBeenCalledTimes(1); // mounted
    setRadio(el, 'byo');
    await nextTickFlush();
    setInput(el, 'openviking-endpoint', 'https://ov.example/mcp');
    setInput(el, 'openviking-api-key', 'sk-x');
    click(el, 'openviking-save');
    await flush();
    const payload = { enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'sk-x' };
    // 载荷 = {...config, openviking: payload}(父层合并兜底形态)
    expect(onSave).toHaveBeenCalledWith({ openviking: payload });
    expect(applyOpenVikingNow).toHaveBeenCalledWith({ openviking: payload });
    expect(showErrorDialog).toHaveBeenCalledWith('openViking_applyFailed:managed 铸 key 未就绪:未登录,等待登录后重试');
    // 无论 apply 成败都刷新状态:mounted 一次 + 保存后一次
    expect(getOpenVikingStatus).toHaveBeenCalledTimes(2);
  });
  it('partial 不弹红框(apply 返回 200)', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture());
    applyOpenVikingNow.mockResolvedValue(statusFixture({ wiring_state: 'partial' }));
    const el = mountCard();
    await flush();
    setRadio(el, 'off');
    await nextTickFlush();
    click(el, 'openviking-save');
    await flush();
    expect(showErrorDialog).not.toHaveBeenCalled();
    expect(getOpenVikingStatus).toHaveBeenCalledTimes(2);
  });
  it('重试:不带载荷', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ wiring_state: 'failed', last_error: 'x' }));
    applyOpenVikingNow.mockResolvedValue(statusFixture());
    const el = mountCard();
    await flush();
    click(el, 'openviking-retry');
    await flush();
    expect(applyOpenVikingNow).toHaveBeenCalledWith();
    expect(getOpenVikingStatus).toHaveBeenCalledTimes(2);
  });
  it('接管按钮的出现条件:enabled 且 byo_surface 非空', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ wiring_state: 'byo', byo_surface: 'registry' }));
    let el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-takeover"]')).not.toBeNull();
    getOpenVikingStatus.mockResolvedValue(statusFixture({ wiring_state: 'ok' }));
    el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-takeover"]')).toBeNull();
  });
  it('表单未保存时禁用并提示先保存', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ wiring_state: 'byo', byo_surface: 'claude' }));
    const el = mountCard();
    await flush();
    const btn = el.querySelector('[data-testid="openviking-takeover"]');
    expect(btn.disabled).toBe(false); // 表单与已保存配置一致
    setRadio(el, 'byo');
    await nextTickFlush();
    expect(btn.disabled).toBe(true);
    expect(el.querySelector('[data-testid="openviking-takeover-dirty-hint"]').textContent).toContain('openViking_takeOverDirtyHint');
  });
  it('二次确认后才带 take_over 调 apply,随后刷新状态', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ wiring_state: 'byo', byo_surface: 'claude' }));
    applyOpenVikingNow.mockResolvedValue(statusFixture());
    const el = mountCard();
    await flush();
    window.confirm.mockReturnValueOnce(false);
    click(el, 'openviking-takeover');
    await flush();
    expect(applyOpenVikingNow).not.toHaveBeenCalled();
    expect(window.confirm).toHaveBeenCalledWith('openViking_takeOverConfirm');
    window.confirm.mockReturnValueOnce(true);
    click(el, 'openviking-takeover');
    await flush();
    expect(applyOpenVikingNow).toHaveBeenCalledWith({ take_over: true });
    // 取消那一次不刷新;确认后刷新一次:mounted 1 + 接管后 1
    expect(getOpenVikingStatus).toHaveBeenCalledTimes(2);
  });
});

async function nextTickFlush() {
  await flush(4);
}

````

- [ ] 8.8 跑一遍确认失败:

```bash
npx vitest run src/components/settings/agent/OpenVikingSettings.test.js
```

预期:`Tests  … failed`(状态表各行、徽标、保存带载荷、重试不带载荷、接管等用例失败)。

- [ ] 8.9 **写实现**。把 `src/components/settings/agent/OpenVikingSettings.vue` 整体替换为:

````vue
<template>
  <!-- OpenViking 跨设备记忆(Phase2 spec §7.7 + 批次 1 spec §5.6)。范式照
       PeerMCPSettings 两段式:①emit 让父页持久化 customer.openviking;②apply 端点
       带同一份载荷立即对齐三处(不等下个 boot)。三态=托管/BYO/关。
       状态区一律取 status.*(运行态),不取未保存的表单态;首个命中。
       删除云端记忆按钮按 status.* 显隐:仅「已启用且卡片为自带」时隐藏(与 Go 侧
       的拒绝条件一致);关闭态下它是唯一的删除通道,不能藏。 -->
  <div class="flex h-full flex-col rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-background-dark">
    <div class="flex items-start gap-3">
      <div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
        <span class="material-symbols-outlined">psychology</span>
      </div>
      <div class="min-w-0 flex-1">
        <div class="flex items-center gap-2">
          <h2 class="text-base font-bold text-slate-900 dark:text-white">{{ t('openViking_title') }}</h2>
          <!-- 「平台托管」徽标仅在托管模式渲染(自带模式挂着它就是假话) -->
          <span
            v-if="status.mode === 'managed'"
            class="rounded bg-primary/10 px-1.5 py-0.5 text-[10px] font-bold text-primary"
            data-testid="openviking-managed-badge"
          >{{ t('openViking_managed') }}</span>
        </div>
        <p class="mt-1 text-xs leading-5 text-slate-500 dark:text-slate-400">{{ t('openViking_description') }}</p>
      </div>
    </div>

    <!-- 三态接入模式 -->
    <fieldset class="mt-5 border-y border-slate-100 py-3 dark:border-slate-800" data-testid="openviking-mode">
      <legend class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ t('openViking_mode') }}</legend>
      <label
        v-for="opt in modeOptions"
        :key="opt.value"
        class="mt-2 flex min-h-9 cursor-pointer items-center gap-2.5 text-sm text-slate-700 dark:text-slate-200"
      >
        <input
          type="radio"
          name="openviking-mode"
          :data-testid="'openviking-mode-' + opt.value"
          class="h-4 w-4 shrink-0 border-slate-300 text-primary focus:ring-primary/20 dark:border-slate-600 dark:bg-slate-900"
          :checked="form.mode === opt.value"
          :disabled="loading || saving"
          @change="form.mode = opt.value"
        />
        <span class="min-w-0">
          <span class="block text-xs font-semibold">{{ t(opt.labelKey) }}</span>
          <span class="mt-0.5 block text-[11px] leading-4 text-slate-500 dark:text-slate-400">{{ t(opt.descKey) }}</span>
        </span>
      </label>
    </fieldset>

    <!-- BYO 字段(仅自带模式) -->
    <template v-if="form.mode === 'byo'">
      <label class="flex min-h-11 flex-col justify-center gap-1 border-b border-slate-100 py-3 dark:border-slate-800">
        <span class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ t('openViking_endpoint') }}</span>
        <input
          v-model.trim="form.byoEndpoint"
          type="text"
          data-testid="openviking-endpoint"
          :placeholder="t('openViking_endpointPlaceholder')"
          class="h-9 rounded-lg border border-slate-200 px-2.5 text-xs text-slate-800 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
          :disabled="loading || saving"
        />
      </label>
      <label class="flex min-h-11 flex-col justify-center gap-1 border-b border-slate-100 py-3 dark:border-slate-800">
        <span class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ t('openViking_apiKey') }}</span>
        <input
          v-model.trim="form.byoApiKey"
          type="password"
          data-testid="openviking-api-key"
          autocomplete="off"
          class="h-9 rounded-lg border border-slate-200 px-2.5 text-xs text-slate-800 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
          :disabled="loading || saving"
        />
        <span class="text-[11px] leading-4 text-slate-500 dark:text-slate-400">{{ t('openViking_apiKeyHint') }}</span>
      </label>
    </template>

    <!-- 状态区(spec §5.6 状态表:自上而下首个命中,一律取 status.*) -->
    <div class="mt-3 flex flex-wrap items-center gap-2 text-[11px]" data-testid="openviking-status" aria-live="polite">
      <span
        class="inline-flex items-center gap-1 rounded px-2 py-0.5 font-bold"
        :class="statusView.light.className"
        data-testid="openviking-state"
      >{{ t(statusView.light.key, statusView.light.params) }}</span>
      <!-- 「已暂停」是独立徽标,不占状态行:叠加在 ok / partial / 探测中 / 服务不可达各行 -->
      <template v-if="statusView.paused">
        <span
          class="rounded bg-slate-200 px-2 py-0.5 font-bold text-slate-700 dark:bg-slate-600/40 dark:text-slate-200"
          data-testid="openviking-paused-badge"
        >{{ t('openViking_pausedBadge') }}</span>
        <span class="text-slate-500 dark:text-slate-400">{{ t('openViking_memorySwitchOffNote') }}</span>
      </template>
      <span
        v-for="line in statusView.aux"
        :key="line"
        class="break-words text-slate-500 dark:text-slate-400"
        data-testid="openviking-status-aux"
      >{{ line }}</span>
      <span
        v-if="statusView.captureStats"
        class="break-words text-slate-500 dark:text-slate-400"
        data-testid="openviking-capture-stats"
      >{{ statusView.captureStats }}</span>
      <button
        v-if="statusView.retry"
        type="button"
        class="rounded border border-slate-200 px-2 py-0.5 font-bold text-slate-600 hover:border-primary/40 hover:bg-primary/5 disabled:opacity-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-primary/10"
        data-testid="openviking-retry"
        :disabled="applying"
        @click="retry"
      >{{ t('openViking_retry') }}</button>
      <template v-if="statusView.takeOver">
        <button
          type="button"
          class="rounded bg-amber-50 px-2 py-0.5 font-bold text-amber-700 hover:bg-amber-100 disabled:opacity-50 dark:bg-amber-900/30 dark:text-amber-300 dark:hover:bg-amber-900/50"
          data-testid="openviking-takeover"
          :disabled="isDirty || applying"
          @click="takeOver"
        >{{ t('openViking_takeOver') }}</button>
        <span
          v-if="isDirty"
          class="text-slate-500 dark:text-slate-400"
          data-testid="openviking-takeover-dirty-hint"
        >{{ t('openViking_takeOverDirtyHint') }}</span>
      </template>
      <span v-if="statusError" class="w-full break-words text-amber-600 dark:text-amber-400">{{ statusError }}</span>
    </div>

    <!-- 云端记忆全量删除(spec 2026-11-27 §6.3 + 批次 1 §5.6):仅「已启用且卡片
         为自带」时隐藏;提示与按钮互斥、共用同一个条件——托管态与关闭态都不出现
         这句提示。两击确认。 -->
    <div v-if="openVikingPurgeAvailable(status)" class="mt-3" data-testid="openviking-purge">
      <button v-if="!purgeConfirming" type="button" class="text-[11px] font-medium text-slate-500 hover:text-red-600 dark:text-slate-400 dark:hover:text-red-400" data-testid="openviking-purge-start" @click="purgeConfirming = true">
        {{ t('openViking_purge') }}
      </button>
      <template v-else>
        <span class="mr-2 text-[11px] text-slate-500 dark:text-slate-400">{{ t('openViking_purgeHint') }}</span>
        <!-- in-flight 双禁用:确认防连点;取消防请求途中把确认 UI 藏掉(请求仍继续) -->
        <button type="button" class="mr-2 rounded bg-red-600 px-2 py-1 text-[11px] font-bold text-white hover:bg-red-500 disabled:opacity-50 disabled:hover:bg-red-600" data-testid="openviking-purge-confirm" :disabled="purging" @click="purge">
          {{ t('openViking_purgeConfirm') }}
        </button>
        <button type="button" class="text-[11px] text-slate-400 hover:text-slate-600 disabled:opacity-50 disabled:hover:text-slate-400" data-testid="openviking-purge-cancel" :disabled="purging" @click="purgeConfirming = false">
          {{ t('sys_cancel') }}
        </button>
      </template>
      <span v-if="purgeOk" class="mt-1 block text-[11px] text-emerald-600" data-testid="openviking-purge-ok">{{ t('openViking_purgeSuccess') }}</span>
    </div>
    <span v-else class="mt-3 block text-[11px] text-slate-400 dark:text-slate-500" data-testid="openviking-purge-byo-hint">
      {{ t('openViking_purgeByoHint') }}
    </span>

    <button
      type="button"
      data-testid="openviking-save"
      class="mt-auto inline-flex h-11 self-end items-center gap-1.5 rounded-lg bg-primary px-4 text-xs font-bold text-white transition-colors hover:bg-primary/90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/30 disabled:opacity-50"
      :disabled="loading || saving"
      @click="save"
    >
      {{ saving ? t('openViking_saving') : t('openViking_save') }}
    </button>
  </div>
</template>

<script>
import { useI18n } from '../../../i18n';
import { showErrorDialog } from '../../../composables/useErrorDialog';
import { getOpenVikingStatus, applyOpenVikingNow, purgeOpenViking } from '../../../services/agentApi';

const MODE_OPTIONS = [
  { value: 'managed', labelKey: 'openViking_modeManaged', descKey: 'openViking_modeManagedDesc' },
  { value: 'byo', labelKey: 'openViking_modeByo', descKey: 'openViking_modeByoDesc' },
  { value: 'off', labelKey: 'openViking_modeOff', descKey: 'openViking_modeOffDesc' },
];

const LIGHT = {
  gray: 'bg-slate-100 text-slate-500 dark:bg-slate-700/40 dark:text-slate-400',
  red: 'bg-red-50 text-red-600 dark:bg-red-900/30 dark:text-red-300',
  amber: 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300',
  green: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300',
};

// apply 之后追加的延迟刷新间隔:取回异步拨测的结果(拨测 5 秒超时,必须异步)。
const DELAYED_STATUS_REFRESH_MS = 6000;

// 状态区初始值:wiring_state 为空串 = 尚未加载(等价旧 runtime 的渲染,不冒进)。
function emptyStatus() {
  return {
    enabled: false,
    mode: '',
    registered: false,
    probe_healthy: false,
    probe_fails: 0,
    byo_detected: false,
    byo_surface: '',
    wiring_state: '',
    last_attempt_at: '',
    last_ok_at: '',
    last_error: '',
    memory_enabled: true,
    capture_paused_by_memory: false,
    capture_ok: 0,
    capture_failed: 0,
    capture_unproductive: 0,
    capture_last_at: '',
    capture_last_error: '',
    capture_last_outcome: '',
  };
}

function str(v) {
  return typeof v === 'string' ? v : '';
}

// 删除云端记忆按钮可见性:仅当 status.enabled && status.mode === 'byo' 时隐藏
// (与 Go 侧 byo_not_supported 的拒绝条件一致)。按 status.* 而不是表单态——
// 关闭态下该按钮是唯一的删除通道,不能因为「保存模式为自带」而藏掉。
export function openVikingPurgeAvailable(status) {
  return !(status && status.enabled && status.mode === 'byo');
}

export default {
  name: 'OpenVikingSettings',
  setup() {
    const { t } = useI18n();
    return { t };
  },
  props: {
    config: { type: Object, default: () => ({}) },
    loading: { type: Boolean, default: false },
    saving: { type: Boolean, default: false },
    error: { type: String, default: '' },
    successMessage: { type: String, default: '' }
  },
  emits: ['save'],
  data() {
    const initial = this.formFromConfig(this.config);
    return {
      form: initial,
      // off 态下记住最近的非 off 模式:回开不丢 BYO 输入
      lastOnMode: initial.mode === 'off' ? 'managed' : initial.mode,
      status: emptyStatus(),
      statusError: '',
      applying: false,
      purgeConfirming: false,
      purging: false,
      purgeOk: false,
      purgeOkTimer: null,
      delayedStatusTimer: null
    };
  },
  computed: {
    modeOptions() {
      return MODE_OPTIONS;
    },
    // 表单有未保存修改:接管按钮禁用的依据(接管按「已保存」的配置改写三处)。
    isDirty() {
      const saved = this.formFromConfig(this.config);
      return saved.mode !== this.form.mode
        || saved.byoEndpoint !== this.form.byoEndpoint
        || saved.byoApiKey !== this.form.byoApiKey;
    },
    // 状态区(spec §5.6 状态表,自上而下首个命中;一律取 status.*)。
    statusView() {
      const s = this.status;
      const view = {
        light: { key: 'openViking_stateProbing', className: LIGHT.gray, params: {} },
        aux: [],
        captureStats: '',
        retry: false,
        takeOver: false,
        paused: false,
      };
      const light = (key, tone, params = {}) => ({ key, className: LIGHT[tone], params });
      // 旧 runtime(无 wiring_state 字段):状态卡显示「需升级 agent」,接管按钮不出现
      if (!s.wiring_state) {
        view.light = light('openViking_stateLegacy', 'gray');
        return view;
      }
      if (!s.enabled) {
        if (s.last_error) {
          // 红:已关闭(清理未完成)
          view.light = light('openViking_stateOffDirty', 'red');
          view.aux.push(s.last_error);
          view.retry = true;
        } else {
          view.light = light('openViking_statusOff', 'gray');
        }
        return view;
      }
      switch (s.wiring_state) {
        case 'byo':
          view.light = light('openViking_stateByo', 'amber');
          view.aux.push(this.t(s.byo_surface === 'registry' ? 'openViking_byoRegistryNote' : 'openViking_byoClaudeNote'));
          view.takeOver = true;
          break;
        case 'idle':
          view.light = light('openViking_stateIdle', 'gray');
          view.retry = true;
          break;
        case 'failed':
          view.light = light('openViking_stateFailed', 'red');
          view.aux.push(s.last_error);
          if (s.last_attempt_at) {
            view.aux.push(this.t('openViking_attemptAt', { time: s.last_attempt_at }));
          }
          view.retry = true;
          break;
        case 'partial':
          view.light = light('openViking_statePartial', 'amber');
          view.aux.push(s.last_error);
          view.retry = true;
          // claude 提示态叠加 codex 块同步失败时结果也是 partial:未改写提示与
          // 接管入口在这一态同样要有(与 byo 行、ok 行同口径)。
          if (s.byo_surface) {
            view.aux.push(this.t(s.byo_surface === 'registry' ? 'openViking_byoRegistryNote' : 'openViking_byoClaudeNote'));
            view.takeOver = true;
          }
          break;
        case 'ok':
          if (Number(s.probe_fails) >= 3) {
            view.light = light('openViking_stateUnreachable', 'red', { count: Number(s.probe_fails) });
            view.captureStats = this.captureStatsText();
          } else if (!s.probe_healthy) {
            view.light = light('openViking_stateProbing', 'gray');
            view.captureStats = this.captureStatsText();
          } else {
            view.light = light('openViking_stateWired', 'green');
            if (s.last_ok_at) {
              view.aux.push(this.t('openViking_wiredAt', { time: s.last_ok_at }));
            }
            view.captureStats = this.captureStatsText();
          }
          if (s.byo_surface === 'claude') {
            view.aux.push(this.t('openViking_byoClaudeNote'));
            view.takeOver = true;
          }
          if (s.last_error) {
            view.aux.push(this.t('openViking_refreshFailed', { error: s.last_error }));
          }
          if (s.capture_last_outcome === 'unproductive') {
            view.aux.push(this.t('openViking_captureUnproductive'));
          }
          break;
        default:
          view.light = light('openViking_stateProbing', 'gray');
          break;
      }
      // 「已暂停」徽标:叠加在 ok(含探测中 / 服务不可达)与 partial 行
      view.paused = !!s.capture_paused_by_memory && (s.wiring_state === 'ok' || s.wiring_state === 'partial');
      return view;
    }
  },
  watch: {
    // 父页持久化失败走全局弹窗(2026-11-17 定案)
    error: {
      immediate: true,
      handler(next) {
        if (next) {
          showErrorDialog(next);
        }
      }
    },
    config: {
      deep: true,
      handler(nextConfig) {
        this.form = this.formFromConfig(nextConfig);
        if (this.form.mode !== 'off') {
          this.lastOnMode = this.form.mode;
        }
      }
    }
  },
  mounted() {
    this.loadStatus();
  },
  beforeUnmount() {
    if (this.delayedStatusTimer) clearTimeout(this.delayedStatusTimer);
    if (this.purgeOkTimer) clearTimeout(this.purgeOkTimer);
  },
  methods: {
    // 模板可见性:裸 <script> 导出模板解析不到,必须经 methods 暴露
    openVikingPurgeAvailable,
    formFromConfig(cfg) {
      const ov = cfg?.openviking || {};
      // 显式 false 才视为关(后端契约默认开,2026-11-26 与 types.go 翻转同步);
      // 未配置段/未设 enabled 一律镜像后端默认开。mode 缺省按 managed。
      const enabled = ov.enabled !== false;
      const rawMode = typeof ov.mode === 'string' && ov.mode.trim() ? ov.mode.trim().toLowerCase() : 'managed';
      const mode = !enabled ? 'off' : (rawMode === 'byo' ? 'byo' : 'managed');
      return {
        mode,
        byoEndpoint: typeof ov.endpoint === 'string' ? ov.endpoint.trim() : '',
        byoApiKey: typeof ov.api_key === 'string' ? ov.api_key.trim() : ''
      };
    },
    // 沉淀统计 =「本次运行以来已沉淀 N 次 · 失败 M 次 · 未产出 K 次 · 最近 <时间>」;
    // capture_last_error 非空时并列显示。计数与时间只存 runtime 进程内存,重启归零。
    captureStatsText() {
      const s = this.status;
      let text = this.t('openViking_captureStats', {
        ok: Number(s.capture_ok) || 0,
        failed: Number(s.capture_failed) || 0,
        unproductive: Number(s.capture_unproductive) || 0,
      });
      if (s.capture_last_at) {
        text += ` · ${this.t('openViking_captureLastAt', { time: s.capture_last_at })}`;
      }
      if (s.capture_last_error) {
        text += ` · ${this.t('openViking_captureLastFailed', { error: s.capture_last_error })}`;
      }
      return text;
    },
    async loadStatus() {
      this.statusError = '';
      try {
        const data = await getOpenVikingStatus();
        this.status = {
          enabled: !!data?.enabled,
          mode: str(data?.mode),
          registered: !!data?.registered,
          probe_healthy: !!data?.probe_healthy,
          probe_fails: Number(data?.probe_fails) || 0,
          byo_detected: !!data?.byo_detected,
          byo_surface: str(data?.byo_surface),
          wiring_state: str(data?.wiring_state),
          last_attempt_at: str(data?.last_attempt_at),
          last_ok_at: str(data?.last_ok_at),
          last_error: str(data?.last_error),
          memory_enabled: data?.memory_enabled !== false,
          capture_paused_by_memory: !!data?.capture_paused_by_memory,
          capture_ok: Number(data?.capture_ok) || 0,
          capture_failed: Number(data?.capture_failed) || 0,
          capture_unproductive: Number(data?.capture_unproductive) || 0,
          capture_last_at: str(data?.capture_last_at),
          capture_last_error: str(data?.capture_last_error),
          capture_last_outcome: str(data?.capture_last_outcome),
        };
      } catch (e) {
        // 状态读失败不弹窗(卡主流程是保存);行内黄字透出真实原因。
        this.statusError = (e instanceof Error && e.message) || String(e || '');
      }
    },
    // apply 之后的状态刷新:立即一次 + 6 秒后再一次(取回异步拨测的结果)。
    async refreshStatusAfterApply() {
      await this.loadStatus();
      if (this.delayedStatusTimer) clearTimeout(this.delayedStatusTimer);
      this.delayedStatusTimer = setTimeout(() => {
        this.delayedStatusTimer = null;
        this.loadStatus();
      }, DELAYED_STATUS_REFRESH_MS);
    },
    applyErrorMessage(e) {
      return `${this.t('openViking_applyFailed')}:${(e instanceof Error && e.message) || String(e || '')}`;
    },
    buildPayload() {
      const on = this.form.mode !== 'off';
      return {
        enabled: on,
        // off 保留最近非 off 模式:回开不丢 BYO 输入(前端便利;保存恒显式落
        // enabled 布尔,后端 nil=默认开语义不受影响)
        mode: this.form.mode === 'off' ? this.lastOnMode : this.form.mode,
        endpoint: on && this.form.mode === 'byo' ? this.form.byoEndpoint : '',
        api_key: on && this.form.mode === 'byo' ? this.form.byoApiKey : ''
      };
    },
    async save() {
      if (this.form.mode === 'byo' && !this.form.byoApiKey) {
        showErrorDialog(this.t('openViking_byoKeyRequired'));
        return;
      }
      const payload = this.buildPayload();
      this.$emit('save', { ...(this.config || {}), openviking: payload });
      this.applying = true;
      try {
        // 载荷即真相:runtime 内存配置是启动快照,带上刚保存的段才立即生效。
        await applyOpenVikingNow({ openviking: payload });
      } catch (e) {
        // 持久化成功但 apply 失败要红显(runtime 三处可能仍是旧状态);partial /
        // byo 是 200,不弹红框,由状态区的琥珀色呈现。
        showErrorDialog(this.applyErrorMessage(e));
      } finally {
        this.applying = false;
      }
      // 无论 apply 成败都刷新状态:失败原因(状态已记录)靠刷新渲染出来。
      await this.refreshStatusAfterApply();
    },
    // 「重试」不带载荷:runtime 内存配置与每次保存同步,即当前已保存配置。
    // 失败不弹窗——原因由状态区红显(apply 返回 500 时状态已记录)。
    async retry() {
      if (this.applying) return;
      this.applying = true;
      try {
        await applyOpenVikingNow();
      } catch (e) {
        // 原因在状态区,不另弹窗
      } finally {
        this.applying = false;
      }
      await this.refreshStatusAfterApply();
    },
    // 「接管自带配置」:跳过 BYO 判定,按当前已保存的接入模式改写三处。表单有
    // 未保存修改时不执行(按钮已禁用,这里再拦一道)。
    async takeOver() {
      if (this.isDirty) {
        showErrorDialog(this.t('openViking_takeOverDirtyHint'));
        return;
      }
      if (!window.confirm(this.t('openViking_takeOverConfirm'))) return;
      this.applying = true;
      try {
        await applyOpenVikingNow({ take_over: true });
      } catch (e) {
        showErrorDialog(this.applyErrorMessage(e));
      } finally {
        this.applying = false;
      }
      await this.refreshStatusAfterApply();
    },
    // 云端记忆全量删除(唯一用户侧删除通道;关闭态仍可用——关闭只停上传,
    // 云端已存数据靠本按钮清除)。成功走行内绿字,不弹窗。purge 之后刷新状态;
    // runtime 侧 purge 成功会唤醒自愈循环重新接线。
    async purge() {
      if (this.purging) return;
      this.purging = true;
      try {
        await purgeOpenViking();
        this.purgeConfirming = false;
        this.purgeOk = true;
        // 先掐旧定时器再挂新的:3 秒窗内连续两次 purge,旧句柄不会提前掐掉
        // 第二次的成功提示
        if (this.purgeOkTimer) clearTimeout(this.purgeOkTimer);
        this.purgeOkTimer = setTimeout(() => { this.purgeOk = false; }, 3000);
        await this.loadStatus();
      } catch (e) {
        showErrorDialog(`${this.t('openViking_purgeFailed')}:${(e instanceof Error && e.message) || String(e || '')}`);
      } finally {
        this.purging = false;
      }
    }
  }
};
</script>

````

  实现要点:计算属性 `statusView` 按上面的状态表自上而下判定,返回灯(`light`)、辅助行(`aux`)、沉淀统计(`captureStats`)以及重试 / 接管 / 暂停三个开关;`isDirty` 比较表单与已保存配置;`refreshStatusAfterApply` 立即刷新并挂 6 秒的延迟刷新(`beforeUnmount` 清定时器);`openVikingPurgeAvailable(status)` 导出供单测。

- [ ] 8.10 跑测试确认通过:

```bash
npx vitest run src/components/settings/agent/OpenVikingSettings.test.js
```

预期:`Tests  43 passed (43)`(含「partial+claude 提示态」一行)。

- [ ] 8.11 **先写失败测试**。`src/components/settings/AgentMemorySettings.test.js` 四处改、一处加:

  (a) 在 `useErrorDialog` 的 mock 之后加入 agentApi 的 mock:

```js
vi.mock('../../composables/useErrorDialog', () => ({
  showErrorDialog: vi.fn(),
}));

```

  替换为:

```js
vi.mock('../../composables/useErrorDialog', () => ({
  showErrorDialog: vi.fn(),
}));

// 「记忆」总开关的运行期 apply(OpenViking 批次 1 spec §5.3(b)):组件经 agentApi
// 调 /api/agent/memory/apply,必须 mock(记忆 CRUD 本卡仍走裸 fetch)。
vi.mock('../../services/agentApi', () => ({
  applyAgentMemorySettings: vi.fn(),
}));

```

  (b) import:

```js
import AgentMemorySettings, {
  MEMORY_CONTENT_CAP,
  capMemoryContent,
  formatMemoryTime,
  memoryChoiceFromConfig,
} from './AgentMemorySettings.vue';
import { showErrorDialog } from '../../composables/useErrorDialog';

```

  替换为:

```js
import AgentMemorySettings, {
  MEMORY_CONTENT_CAP,
  capMemoryContent,
  formatMemoryTime,
  memoryChoiceFromConfig,
} from './AgentMemorySettings.vue';
import { showErrorDialog } from '../../composables/useErrorDialog';
import { applyAgentMemorySettings } from '../../services/agentApi';

```

  (c) `mountComp`(多挂一个 `onApplied` 监听并返回):

```js
function mountComp(config = {}) {
  const el = document.createElement('div');
  const onSave = vi.fn();
  const app = createApp({
    render: () => h(AgentMemorySettings, { config, onSave }),
  });
  app.mount(el);
  return { el, onSave };
}

```

  替换为:

```js
function mountComp(config = {}) {
  const el = document.createElement('div');
  const onSave = vi.fn();
  const onApplied = vi.fn();
  const app = createApp({
    render: () => h(AgentMemorySettings, { config, onSave, onApplied }),
  });
  app.mount(el);
  return { el, onSave, onApplied };
}

```

  (d) `beforeEach`:

```js
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(showErrorDialog).mockClear();
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
    mockMemoryEndpoints();
  });

```

  替换为:

```js
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(showErrorDialog).mockClear();
    vi.mocked(applyAgentMemorySettings).mockReset();
    vi.mocked(applyAgentMemorySettings).mockResolvedValue({ memory_enabled_effective: true });
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
    mockMemoryEndpoints();
  });

```

  (e) 在 `it('删除走确认…` 之前插入两个用例:

```js
  it('开关 apply：选开启/关闭时调 apply 并 emit applied，选跟随默认不调（spec §5.3(b)）', async () => {
    // 选「关闭」:先 emit save,再 apply({memory_enabled:false}),成功后 emit applied
    const off = mountComp({ agentcore: { memory_enabled: true } });
    await flush();
    setSelect(off.el, 'memory-switch', 'off');
    await flush();
    expect(off.onSave.mock.calls.at(-1)[0].agentcore.memory_enabled).toBe(false);
    expect(applyAgentMemorySettings).toHaveBeenCalledWith({ memory_enabled: false });
    expect(off.onApplied).toHaveBeenCalledWith({ memory_enabled_effective: true });
    expect(showErrorDialog).not.toHaveBeenCalled();

    // 选「开启」
    const on = mountComp({ agentcore: { memory_enabled: false } });
    await flush();
    setSelect(on.el, 'memory-switch', 'on');
    await flush();
    expect(applyAgentMemorySettings).toHaveBeenLastCalledWith({ memory_enabled: true });
    expect(on.onApplied).toHaveBeenCalledTimes(1);

    // 选「跟随默认」:只 emit save,不调 apply(null 不改内存值,避免运行期与重启后漂移)
    const follow = mountComp({ agentcore: { memory_enabled: false } });
    await flush();
    const callsBefore = applyAgentMemorySettings.mock.calls.length;
    setSelect(follow.el, 'memory-switch', 'follow');
    await flush();
    expect(follow.onSave).toHaveBeenCalledTimes(1);
    expect(applyAgentMemorySettings.mock.calls.length).toBe(callsBefore);
    expect(follow.onApplied).not.toHaveBeenCalled();
  });

  it('开关 apply 失败走全局报错弹窗,不回滚已保存的配置(旧 runtime 404 同样只报错)', async () => {
    applyAgentMemorySettings.mockRejectedValue(new Error('Request failed with HTTP 404'));
    const comp = mountComp({ agentcore: { memory_enabled: true } });
    await flush();
    setSelect(comp.el, 'memory-switch', 'off');
    await flush();
    expect(comp.onSave).toHaveBeenCalledTimes(1); // 配置已保存,不回滚
    expect(showErrorDialog).toHaveBeenCalledWith('agent_memory_apply_failed Request failed with HTTP 404');
    expect(comp.onApplied).not.toHaveBeenCalled();
    expect(comp.el.querySelector('[data-testid="memory-switch"]').value).toBe('off');
  });

```

- [ ] 8.12 跑一遍确认失败:

```bash
npx vitest run src/components/settings/AgentMemorySettings.test.js
```

预期:`Tests  … failed`(「开关 apply」用例失败:`applyAgentMemorySettings` 没被调用;「apply 失败」用例失败)。

- [ ] 8.13 **写实现**。`src/components/settings/AgentMemorySettings.vue` 三处:

  (a) import:

```js
import { assistPrefix } from '../../services/assistPrefix';

```

  替换为:

```js
import { assistPrefix } from '../../services/assistPrefix';
import { applyAgentMemorySettings } from '../../services/agentApi';

```

  (b) `emits` 加 `applied`,`data` 里多一个 `memoryApplying`(从 `emits:` 到 `watch:` 之前整段):

```js
  emits: ['save'],
  data() {
    return {
      memoryChoice: memoryChoiceFromConfig(this.config?.agentcore?.memory_enabled),
      projects: [],
      selectedProject: '',
      memories: [],
      listLoading: false,
      loadError: '',
      formOpen: false,
      form: { content: '' },
      formError: '',
      editingId: null,
      editContent: '',
      editError: '',
      working: false,
      actionError: '',
    };
  },
  computed: {
    contentCap() {
      return MEMORY_CONTENT_CAP;
    },
    selectedProjectCount() {
      const hit = this.projects.find((project) => project && project.project === this.selectedProject);
      // 下拉清单与列表分别拉取，短暂不一致时以列表实长兜底。
      return hit ? hit.count : this.memories.length;
    },
  },

```

  替换为:

```js
  emits: ['save', 'applied'],
  data() {
    return {
      memoryChoice: memoryChoiceFromConfig(this.config?.agentcore?.memory_enabled),
      memoryApplying: false,
      projects: [],
      selectedProject: '',
      memories: [],
      listLoading: false,
      loadError: '',
      formOpen: false,
      form: { content: '' },
      formError: '',
      editingId: null,
      editContent: '',
      editError: '',
      working: false,
      actionError: '',
    };
  },
  computed: {
    contentCap() {
      return MEMORY_CONTENT_CAP;
    },
    selectedProjectCount() {
      const hit = this.projects.find((project) => project && project.project === this.selectedProject);
      // 下拉清单与列表分别拉取，短暂不一致时以列表实长兜底。
      return hit ? hit.count : this.memories.length;
    },
  },

```

  (c) `onSwitchChange`(选「开启」或「关闭」时才调 apply,选「跟随默认」不调;成功 emit `applied`;失败走全局报错弹窗,不回滚已保存的配置):

```js
    onSwitchChange() {
      const nextAgentcore = { ...(this.config?.agentcore || {}) };
      if (this.memoryChoice === 'follow') {
        // 缺键不进 patch（归一层三态契约）；后端 deep-merge 对 null 跳过，
        // 已落盘显式值经 UI 无法清除——开关 hint 文案已如实声明。
        delete nextAgentcore.memory_enabled;
      } else {
        nextAgentcore.memory_enabled = this.memoryChoice === 'on';
      }
      this.$emit('save', { ...(this.config || {}), agentcore: nextAgentcore });
    },

```

  替换为:

```js
    onSwitchChange() {
      const nextAgentcore = { ...(this.config?.agentcore || {}) };
      // null = 「跟随默认」:不调 apply(持久层清不掉已落盘的显式值,此时改内存
      // 会出现「本次运行开、重启后又关」的漂移)。
      let memoryEnabled = null;
      if (this.memoryChoice === 'follow') {
        // 缺键不进 patch（归一层三态契约）；后端 deep-merge 对 null 跳过，
        // 已落盘显式值经 UI 无法清除——开关 hint 文案已如实声明。
        delete nextAgentcore.memory_enabled;
      } else {
        memoryEnabled = this.memoryChoice === 'on';
        nextAgentcore.memory_enabled = memoryEnabled;
      }
      this.$emit('save', { ...(this.config || {}), agentcore: nextAgentcore });
      if (memoryEnabled === null) return;
      this.applyMemorySwitch(memoryEnabled);
    },
    // 「记忆」总开关的运行期 apply(OpenViking 批次 1 spec §5.3(b)):customer 配置
    // 保存后只在 core 进程更新内存,而 OpenViking capture 在 runtime 进程——不把
    // 开关同步过去,关「记忆」拦不住上传,要等 agent 重启才生效。端点经 core 代理
    // 落到 runtime。失败走全局报错弹窗,不回滚已保存的配置;旧 runtime 返回 404
    // 时同样只报错不阻断。成功后 emit applied,父页据此刷新 OpenViking 卡。
    async applyMemorySwitch(memoryEnabled) {
      this.memoryApplying = true;
      try {
        const data = await applyAgentMemorySettings({ memory_enabled: memoryEnabled });
        this.$emit('applied', { memory_enabled_effective: !!(data && data.memory_enabled_effective) });
      } catch (err) {
        showErrorDialog(this.t('agent_memory_apply_failed', { error: (err instanceof Error && err.message) || String(err || '') }));
      } finally {
        this.memoryApplying = false;
      }
    },

```

- [ ] 8.14 跑测试确认通过:

```bash
npx vitest run src/components/settings/AgentMemorySettings.test.js
```

预期:`Tests  13 passed (13)`。

- [ ] 8.15 **先写失败测试**。新建 `src/components/settings/agent/AgentPage.test.js`:

````js
// AgentPage 跨卡刷新(OpenViking 批次 1 spec §5.6):「记忆」卡开关 apply 成功后
// emit applied,父组件收到后调用 OpenViking 卡的 loadStatus()(模板 ref)。
//
// AgentPage 聚合了十几张各自取数的卡,整页挂载要 mock 一堆无关依赖;这里直接测
// 事件处理方法(注入假的 this.$refs),再用源码钉住模板上的事件接线与 ref——
// 方法对了但模板没接上,同样是「验收第 4 步因卡片不刷新必不过」。
import { describe, expect, it, vi } from 'vitest';

vi.mock('../../../composables/useNavigation', () => ({ useNavigation: () => ({ agentSubTab: { value: 'records' } }) }));
vi.mock('../../../stores/auth', () => ({ useAuthStore: () => ({ isAuthenticated: { value: true } }) }));
vi.mock('../../../i18n', () => ({ useI18n: () => ({ t: (k) => k }) }));

import AgentPage from './AgentPage.vue';
import source from './AgentPage.vue?raw';

describe('AgentPage 跨卡刷新', () => {
  it('收到 applied 后调用 OpenViking 卡的 loadStatus()', () => {
    const loadStatus = vi.fn();
    AgentPage.methods.onMemoryApplied.call({ $refs: { openVikingCard: { loadStatus } } });
    expect(loadStatus).toHaveBeenCalledTimes(1);
  });

  it('卡片不在 DOM(未登录占位 / 子 tab 未激活)时安全无操作', () => {
    expect(() => AgentPage.methods.onMemoryApplied.call({ $refs: {} })).not.toThrow();
    expect(() => AgentPage.methods.onMemoryApplied.call({ $refs: { openVikingCard: {} } })).not.toThrow();
  });

  it('模板接线:OpenViking 卡带 ref,记忆卡的 applied 事件接到 onMemoryApplied', () => {
    const openVikingTag = source.match(/<OpenVikingSettings[\s\S]*?\/>/)[0];
    expect(openVikingTag).toContain('ref="openVikingCard"');
    const memoryTag = source.match(/<AgentMemorySettings[\s\S]*?\/>/)[0];
    expect(memoryTag).toContain('@applied="onMemoryApplied"');
  });
});

````

- [ ] 8.16 跑一遍确认失败:

```bash
npx vitest run src/components/settings/agent/AgentPage.test.js
```

预期:`Tests  … failed`(`AgentPage.methods.onMemoryApplied` 还不存在,报 `Cannot read properties of undefined (reading 'call')`;模板接线断言同样失败)。

- [ ] 8.17 **写实现**。`src/components/settings/agent/AgentPage.vue` 三处:

  (a) `OpenVikingSettings` 标签加模板 ref:

```vue
            <OpenVikingSettings
              :config="config"
              :loading="loading"
              :saving="saving"
              :error="error"
              :success-message="successMessage"
              @save="emitSave"
            />

```

  替换为:

```vue
            <OpenVikingSettings
              ref="openVikingCard"
              :config="config"
              :loading="loading"
              :saving="saving"
              :error="error"
              :success-message="successMessage"
              @save="emitSave"
            />

```

  (b) `AgentMemorySettings` 标签接 `applied`:

```vue
            <AgentMemorySettings
              :config="config"
              :loading="loading"
              :saving="saving"
              :error="error"
              :success-message="successMessage"
              @save="emitSave"
            />

```

  替换为:

```vue
            <AgentMemorySettings
              :config="config"
              :loading="loading"
              :saving="saving"
              :error="error"
              :success-message="successMessage"
              @save="emitSave"
              @applied="onMemoryApplied"
            />

```

  (c) `methods`:

```js
  methods: {
    emitSave(payload) {
      this.$emit('save', payload);
    }
  }
};

```

  替换为:

```js
  methods: {
    emitSave(payload) {
      this.$emit('save', payload);
    },
    // 跨卡刷新(OpenViking 批次 1 spec §5.6):「记忆」卡的开关 apply 成功后刷新
    // OpenViking 卡的状态——「已暂停」徽标取自 OpenViking status 里的记忆总闸
    // 现值,不刷新的话卡片要等到下一次保存或重进页面才翻。不做轮询。
    onMemoryApplied() {
      const card = this.$refs.openVikingCard;
      if (card && typeof card.loadStatus === 'function') {
        card.loadStatus();
      }
    }
  }
};

```

- [ ] 8.18 跑测试确认通过,并把本任务涉及的前端用例一起跑一遍:

```bash
npx vitest run src/components/settings/agent/AgentPage.test.js
npx vitest run src/services/agentApi.openviking.test.js src/components/settings/agent/OpenVikingSettings.test.js src/components/settings/AgentMemorySettings.test.js src/components/settings/agent/AgentPage.test.js src/components/settings/agent/DataPrivacyDialog.test.js src/i18n/i18n.test.js
```

预期:第一条 `Tests  3 passed (3)`;第二条 `Test Files  6 passed (6)`、`Tests  72 passed (72)`。

- [ ] 8.19 对照 spec §8「vitest(alianggate)」自查:

| spec §8 要求 | 用例(`OpenVikingSettings.test.js`,除另注) |
|---|---|
| 卡片状态表每一行的渲染 | `OpenVikingSettings 状态表` 的 14 行表驱动 |
| 「已暂停」徽标在各行的叠加;徽标条件 | `「已暂停」独立徽标` 的 4 行叠加 + 4 行不叠加 + 条件 |
| 徽标条件(「平台托管」仅托管模式) | `「平台托管」徽标仅在托管模式渲染` |
| 删除按钮在「关闭态但保存模式为自带」时仍可见 | `关闭态但保存模式为自带:按钮仍可见,提示不出现` |
| 成对的「BYO 请自行管理」提示只在 `status.enabled && status.mode === 'byo'` 时出现 | `已启用且卡片为自带:按钮隐藏,只出现成对提示`、`托管态:按钮可见,提示不出现` |
| 保存调用带载荷且 apply 失败后仍刷新状态 | `保存:先 emit save,随即带同一份载荷 apply;apply 失败后仍刷新状态并红显` |
| `partial` 不弹红框 | `partial 不弹红框(apply 返回 200)` |
| 重试不带载荷 | `重试:不带载荷` |
| 接管按钮的出现条件、表单未保存时禁用、二次确认 | `接管按钮的出现条件…`、`表单未保存时禁用并提示先保存`、`二次确认后才带 take_over 调 apply…` |
| 「记忆」卡选开启或关闭时调 apply 并 emit `applied`、选跟随默认不调 | `AgentMemorySettings.test.js` 的 `开关 apply:…` |
| 父组件收到 `applied` 后刷新 OpenViking 卡 | `AgentPage.test.js` |
| 旧 runtime(无 `wiring_state`)的渲染 | 状态表最后一行 |
| `i18n.test.js` 的 zh / en 键集相等 | `src/i18n/i18n.test.js` |
| 请求体成形(spec §5.3) | `agentApi.openviking.test.js` |

- [ ] 8.20 提交检查点。涉及文件:`app/website/src/services/agentApi.js`、`agentApi.openviking.test.js`、`src/components/settings/agent/OpenVikingSettings.vue`、`OpenVikingSettings.test.js`、`src/components/settings/AgentMemorySettings.vue`、`AgentMemorySettings.test.js`、`src/components/settings/agent/AgentPage.vue`、`AgentPage.test.js`、`src/i18n/zh.js`、`src/i18n/en.js`。拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add app/website/src/services/agentApi.js app/website/src/services/agentApi.openviking.test.js app/website/src/components/settings/agent/OpenVikingSettings.vue app/website/src/components/settings/agent/OpenVikingSettings.test.js app/website/src/components/settings/AgentMemorySettings.vue app/website/src/components/settings/AgentMemorySettings.test.js app/website/src/components/settings/agent/AgentPage.vue app/website/src/components/settings/agent/AgentPage.test.js app/website/src/i18n/zh.js app/website/src/i18n/en.js
git commit -m "$(cat <<'EOF'
重写:OpenViking 卡状态区与跨卡刷新——接线状态表、已暂停徽标、重试与接管,记忆开关 apply

OpenViking 批次 1 spec §5.6/§5.3。状态区一律取运行态 status.*:未探测/未接线/
已接线/部分未完成/自带未接管/探测中/服务不可达/已关闭(清理未完成)/需升级 agent,
首个命中;「已暂停」独立徽标叠加,「平台托管」徽标仅托管模式渲染;删除云端记忆
按钮仅「已启用且卡片为自带」时隐藏,与成对提示互斥。保存带同一份载荷 apply(载荷
即真相,保存即生效),成败都刷新;重试不带载荷;接管自带配置带二次确认;apply 后
追加 6 秒延迟刷新取回异步拨测。「记忆」卡选开启/关闭时调 apply 并 emit applied,
父页据此刷新 OpenViking 卡。i18n 新增 25 键、退役 6 键,描述与隐私文案写实。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 9: integrations 报告三条 Note 与 exclude 清单用例

`openVikingExcludeTools` 增 `privacy_resolve` 的一行改动已随 Task 4 的 `agent_openviking.go` 落地(该工具把 `{{ov_privacy:…}}` 占位符解析成真实 API key 或 token,不应暴露给模型;exclude 只作用于 agentcore 的消费侧,claude 与 codex 内核仍会看到它)。本任务补它的用例,并给 integrations 报告追加三条 Note:此前默认开但未接线时该节照常输出、却没有任何 Note。

**Files:**
- Modify:`app/http/services/agent_integrations.go` —— 函数 `collectAgentIntegrations` 里 `if ov := openVikingIntegrationsView(); ov != nil { … }` 这一块(HEAD 第 118–126 行)
- Test:`app/http/services/agent_integrations_test.go` —— import 块加 `"time"`;文件末尾追加两个用例

**步骤:**

- [ ] 9.1 **先写失败测试**。`app/http/services/agent_integrations_test.go` 的 import 块改为:

```go
import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aliang.one/nursorgate/processor/config"
)
```

  文件末尾追加:

````go
// OpenViking 三条 Note(批次 1 spec §5.10、§8「integrations」):未接线(原因空时用
// 兜底文案)/ 自带未接管 / 记忆总闸暂停;对齐良好且未暂停时一条都不出现。
func TestCollectAgentIntegrationsOpenVikingNotes(t *testing.T) {
	home := t.TempDir()
	useOpenVikingHome(t, home)
	openVikingIsolated(t)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k", Endpoint: "https://cfg.example/mcp"})
	has := func(notes []string, sub string) bool {
		for _, n := range notes {
			if strings.Contains(n, sub) {
				return true
			}
		}
		return false
	}

	// 默认开、从未尝试、注册表无条目:idle + 兜底文案
	notes := collectAgentIntegrations(home).Notes
	if !has(notes, "OpenViking 未接线：尚未完成接线") {
		t.Fatalf("未接线且原因为空应用兜底文案: %v", notes)
	}

	// 失败带原因
	openVikingRecordAttempt(openVikingResultFailed, "", "managed 铸 key 未就绪:未登录,等待登录后重试", time.Now())
	notes = collectAgentIntegrations(home).Notes
	if !has(notes, "OpenViking 未接线：managed 铸 key 未就绪") {
		t.Fatalf("未接线应带出原因: %v", notes)
	}

	// 自带未接管:替换旧的「接入模式手工切换」提示
	openVikingRecordAttempt(openVikingResultBYO, openVikingBYOClaude, "", time.Now())
	notes = collectAgentIntegrations(home).Notes
	if !has(notes, "检测到自带 OpenViking 配置，平台未接管；可在 OpenViking 卡接管。") {
		t.Fatalf("BYO 提示应指向卡片接管出口: %v", notes)
	}
	if has(notes, "接入模式") || has(notes, "OpenViking 未接线") {
		t.Fatalf("旧 BYO 提示须移除,BYO 态不另出未接线: %v", notes)
	}

	// 对齐良好:三条都不出现
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://cfg.example/mcp", ManagedBy: openVikingManagedBy,
	}); err != nil {
		t.Fatal(err)
	}
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now())
	notes = collectAgentIntegrations(home).Notes
	if has(notes, "OpenViking 未接线") || has(notes, "自带 OpenViking") || has(notes, "OpenViking 已暂停") {
		t.Fatalf("对齐良好且未暂停时不得出现这三条: %v", notes)
	}

	// 记忆总闸关闭:已暂停
	prev := agentCoreMemoryEnabledFn
	t.Cleanup(func() { agentCoreMemoryEnabledFn = prev })
	agentCoreMemoryEnabledFn = func() bool { return false }
	notes = collectAgentIntegrations(home).Notes
	if !has(notes, "OpenViking 已暂停：记忆总开关关闭。") {
		t.Fatalf("总闸关闭应提示已暂停: %v", notes)
	}
}

// exclude 清单(批次 1 spec §5.9):privacy_resolve 把 {{ov_privacy:…}} 占位符解析成
// 真实 API key 或 token,不应暴露给模型。exclude 只作用于 agentcore 的消费侧。
func TestOpenVikingExcludeToolsContainPrivacyResolve(t *testing.T) {
	for _, tool := range openVikingExcludeTools {
		if tool == "privacy_resolve" {
			return
		}
	}
	t.Fatalf("privacy_resolve 必须在 exclude 清单内: %v", openVikingExcludeTools)
}

````

- [ ] 9.2 跑一遍确认失败:

```bash
go test ./app/http/services/ -run 'TestCollectAgentIntegrationsOpenVikingNotes|TestOpenVikingExcludeToolsContainPrivacyResolve' -count=1
```

预期:`--- FAIL: TestCollectAgentIntegrationsOpenVikingNotes`(首条断言 `未接线且原因为空应用兜底文案: […]` 失败——Notes 里还没有这一条);`TestOpenVikingExcludeToolsContainPrivacyResolve` 通过(Task 4 已落地)。

- [ ] 9.3 **写实现**。`app/http/services/agent_integrations.go`,把 `collectAgentIntegrations` 里的 OpenViking 块:

````go
	// OpenViking 面(Phase2 §7.5/§7.2):拨测不可达/BYO 未接管在此可见——
	// spec「必做」观测通道,审计批补齐。
	if ov := openVikingIntegrationsView(); ov != nil {
		report.OpenViking = ov
		if ov.ProbeFails >= openVikingProbeFailMax {
			report.Notes = append(report.Notes, fmt.Sprintf("OpenViking 不可达：拨测连续 %d 次失败（不自动关停）。", ov.ProbeFails))
		}
		if ov.ByoDetected {
			report.Notes = append(report.Notes, "检测到用户自有 OpenViking 配置，平台未接管；可在「接入模式」手工切换。")
		}
	}

````

  整段替换为(三条 Note 的条件:`enabled && wiring_state ∈ {failed, idle}` 且 `byo_surface` 为空 → 「OpenViking 未接线:<last_error>」,原因为空用「尚未完成接线」;`byo_surface` 非空 → 「检测到自带 OpenViking 配置,平台未接管;可在 OpenViking 卡接管」,替换旧的 BYO Note;`capture_paused_by_memory` → 「OpenViking 已暂停:记忆总开关关闭。」):

````go
	// OpenViking 面(Phase2 §7.5/§7.2):拨测不可达/BYO 未接管在此可见——
	// spec「必做」观测通道,审计批补齐。
	if ov := openVikingIntegrationsView(); ov != nil {
		report.OpenViking = ov
		if ov.ProbeFails >= openVikingProbeFailMax {
			report.Notes = append(report.Notes, fmt.Sprintf("OpenViking 不可达：拨测连续 %d 次失败（不自动关停）。", ov.ProbeFails))
		}
		// 批次 1 spec §5.10 三条:默认开但未接线时此前该节照常输出、却没有任何
		// Note;BYO 提示改为指向卡片的接管出口;记忆总闸关闭时写明已暂停。
		st := openVikingBuildStatus(home)
		switch {
		case st.ByoSurface != "":
			report.Notes = append(report.Notes, "检测到自带 OpenViking 配置，平台未接管；可在 OpenViking 卡接管。")
		case st.Enabled && (st.WiringState == openVikingWiringFailed || st.WiringState == openVikingWiringIdle):
			reason := st.LastError
			if reason == "" {
				reason = "尚未完成接线"
			}
			report.Notes = append(report.Notes, "OpenViking 未接线："+reason)
		}
		if st.CapturePausedByMemory {
			report.Notes = append(report.Notes, "OpenViking 已暂停：记忆总开关关闭。")
		}
	}

````

- [ ] 9.4 跑测试确认通过:

```bash
gofmt -l app/http/services/agent_integrations_test.go
go test ./app/http/services/ -run 'TestCollectAgentIntegrations|TestOpenVikingExcludeToolsContainPrivacyResolve' -count=1 -v 2>&1 | grep -c '^--- PASS'
go test ./app/http/services/ -run 'TestCollectAgentIntegrations|TestOpenVikingExcludeToolsContainPrivacyResolve' -count=1
```

预期:gofmt 无输出;第一个计数 `7`;`ok  	aliang.one/nursorgate/app/http/services	<耗时>`。(追加到 `agent_integrations_test.go` 末尾的用例块与原文件最后一个 `}` 之间要留一个空行,否则 `gofmt -l` 会列出它——先补空行再重跑。`agent_integrations.go` 是预存格式漂移文件,不对它跑 gofmt;本任务只在其现有函数体内改了一段,不引入新的格式问题。)

- [ ] 9.5 提交检查点。涉及文件:`app/http/services/agent_integrations.go`、`app/http/services/agent_integrations_test.go`。拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add app/http/services/agent_integrations.go app/http/services/agent_integrations_test.go
git commit -m "$(cat <<'EOF'
新增:integrations 报告 OpenViking 三条 Note——未接线/自带未接管/已暂停

OpenViking 批次 1 spec §5.10。此前默认开但未接线时该节照常输出、却没有任何 Note。
追加:已启用且接线状态为 failed/idle 时给出「OpenViking 未接线」加原因(原因为空用
「尚未完成接线」);byo_surface 非空时提示未接管并把出口指向 OpenViking 卡的接管按钮
(替换旧的「接入模式手工切换」);记忆总闸关闭时写明「已暂停」。并补 exclude 清单含
privacy_resolve 的用例(spec §5.9)。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 10: 全量回归

本任务不改代码,只做整仓级验证。写计划时按本计划顺序在验证副本上得到的结果写在每条命令后面;耗时随机器变化,用例数随基线变化,以「全部通过」为准。

**Files:** 无(只读验证)

**步骤:**

- [ ] 10.1 Go 编译、vet 与本批触碰文件的 gofmt:

```bash
go build ./...
go vet ./...
gofmt -l app/http/services/agent_openviking.go app/http/services/agent_openviking_wiring_state.go app/http/services/agent_openviking_ownership.go app/http/services/agent_openviking_heal.go app/http/services/agent_openviking_capture.go app/http/services/agent_openviking_redact.go app/http/services/agent_memory_apply.go app/http/services/agent_mcp_registry.go app/http/services/agent_ai_claude_policy.go app/http/services/agent_service.go app/http/services/agent_openviking_registry_schema_test.go app/http/services/agent_openviking_wiring_state_test.go app/http/services/agent_openviking_ownership_test.go app/http/services/agent_openviking_attempt_test.go app/http/services/agent_openviking_heal_test.go app/http/services/agent_openviking_apply_test.go app/http/services/agent_memory_apply_test.go app/http/services/agent_openviking_capture_test.go app/http/services/agent_openviking_redact_test.go app/http/services/agent_openviking_test.go app/http/services/agent_openviking_purge_test.go app/http/services/agent_integrations_test.go app/http/handlers/agent_handler.go app/http/handlers/agent_openviking_apply_handler_test.go app/http/routes/routes.go app/agentruntime/server.go
```

预期:`go build` 无输出(链接器的 `ld: warning: ignoring duplicate libraries: '-lobjc'` 是预存的 macOS 链接噪声,可忽略);`go vet` 无输出;gofmt 无输出。

- [ ] 10.2 services 包全量(约 4–5 分钟,只在这里跑):

```bash
go test ./app/http/services/ -count=1
```

预期:`ok  	aliang.one/nursorgate/app/http/services	<约 250s>`。

- [ ] 10.3 其余受影响的包(含路由双侧一致性护栏 `TestAgentRouteParityBetweenCoreAndUserAgent` 与 boot 接线审计):

```bash
go test ./app/http/handlers/ ./app/http/routes/ ./app/agentruntime/ ./processor/config/ ./cmd/ -count=1
```

预期:handlers、routes、processor/config、cmd 四行 `ok`;`app/agentruntime` 仅允许 origin/master 预存红 `TestAgentRouteParityBetweenCoreAndUserAgent` 报 `/api/agent/capabilities`(无本批引入的失败);`cmd/aliang` 为 `[no test files]`。

- [ ] 10.4 OpenViking 相关用例在竞态检测器下反复跑:

```bash
go test ./app/http/services/ -race -count=5 -run 'OpenViking|AliangMCP|ClaudeTierMCP|TestCollectAgentIntegrations|TestApplyOpenVikingNow|TestApplyAgentMemoryEnabled|TestDecodeOpenVikingApplyBody'
```

预期:`ok`,输出中没有 `DATA RACE`。

- [ ] 10.5 前端全量与构建(在 `app/website` 下):

```bash
cd app/website
npm test
npm run build
cd ../..
```

预期:`npm test` 末尾 `Test Files  148 passed (148)`、`Tests  1780 passed (1780)`(按 origin/master 基线估算;以全部通过为准);`npm run build` 末尾 `✓ built in …`。

- [ ] 10.6 提交检查点:本任务不改动任何文件,没有新的提交。向站长汇报已验证状态与 Task 0–9 的提交检查点清单,**等站长明示**后再逐个提交(或按站长指示合并成更少的提交);未获明示则停在已验证状态。`feat/openviking-batch1-wiring` 分支合入 master 同样**需站长确认**,不在本计划内自动执行。

## 给站长的待确认事项

以下是 spec 的歧义、或 spec 与代码事实有出入的地方。计划里都已给出处理,请拍板或知悉:

1. **全量 `gofmt -l` 在 origin/master 上本就非空。** `app/http/services` 有 11 个预存的格式漂移文件(`agent_hello_delta.go`、`agent_integrations.go`、`agent_inventory.go`、`agent_remote_ws_tools_test.go`、`agent_terminal_env_registry.go`、`agent_terminal_env_windows.go`、`endpoint_service_test.go`、`mesh_bridge_client.go`、`agent_ai_options.go`、`customer_config_service.go`,以及 `agent_service.go`——后者本批会改,按执行前置「gofmt 范围」一条在 Task 5 用 `gofmt -w` 顺带理顺),与「gofmt -l 输出必须为空」的要求冲突。**建议**:gofmt 检查限定在本批触碰的文件上(计划已如此写);预存漂移不在本批修,尤其不要对 `agent_integrations.go` 整文件 `gofmt -w`,会混入大量无关 diff。
2. **spec §5.6 的 i18n 键清单缺一个键。** §5.3(b) 要求记忆开关 apply 失败「走全局报错弹窗」,但新增键清单里没有对应文案。**建议**:采纳计划里新增的 `agent_memory_apply_failed`(zh / en 各一条)。
3. **apply 请求体「全零值段」的归类未写明。** 分类表只列了 `{"openviking": {}}`;像 `{"openviking": {"mode": ""}}` 这种有键但全为零值的段,计划按「无载荷(旧行为)」处理,理由与空对象一致——免得把卡片自带用户的 runtime 意外切成默认托管。前端保存恒显式带 `enabled`,不会发出这种段。**建议**:维持;若希望「有键即载荷」,改 `DecodeOpenVikingApplyBody` 里的一处判定并补一条表驱动用例即可。
4. **boot 算不算一次「外部唤醒」。** §5.1 把 boot 列在外部唤醒五处里,但循环规则第 1 条已是「立即尝试一次」。计划没有在 boot 另发唤醒——多发一次只会在 5 秒最短间隔后再触发一次冗余尝试。**建议**:维持。
5. **BYO(registry) 态下周期 ticker 每 10 分钟触发一次尝试。** 这是 spec 的直接结果(该态下注册表恒未对齐);managed 模式下每次尝试含一次 credential 调用。spec 未要求在准备段前置短路,计划照 spec 实现。**建议**:维持,不在本批优化;若在意,后续批次可在准备段加一次不持锁的注册表预读短路。
6. **「重试」失败是否弹红框,spec 未写。** §5.6 只对保存写了「失败红显沿用现有弹窗」。计划:保存失败弹窗;重试与接管失败时原因由状态区红显(apply 返回 500 时状态已记录),重试不另弹窗,接管(用户主动的破坏性操作)仍弹窗。**建议**:维持;要统一成全部弹窗只需改 `retry()` 一处。
7. **`openViking_statusOff` 不在新增清单也不在退役清单。** 计划让灰「已关闭」行沿用这个既有键(文案「已关闭」)。**建议**:维持。
8. **拨测(probe)读哪些条目,spec 只约束了 capture。** 计划让拨测与 capture 共用「只认本平台条目」的传输函数,BYO(registry) 态下拨测状态复位(卡片该态本就显示琥珀 BYO,不看探测)。**建议**:维持。
9. **分支既有用例的夹具改了一处。** `TestOpenVikingPurgeGateByoDetectedDoesNotBlock` 原先置位 `openVikingByoDetected`;该符号在本批退役,计划把夹具改成写一条 BYO 尝试记录,断言不变。spec 要求的「8 个测试保持通过」成立。**建议**:知悉即可。
10. **status 既有字段语义不变。** `registered` 仍是「存在启用的 openviking 条目(不论归属)」,`endpoint` 仍是配置端点(只增不改);对齐判定只看新增的 `wiring_state`。**建议**:知悉即可。
11. **判定表的两处细化。** 「200,响应体无法解析 → 失败」:对「声明 JSON 实为 SSE」做了兼容(先按 JSON 解,解不出再按 SSE 解);`{"jsonrpc":"2.0","id":1}` 这种既无 `result` 也无 `error` 的响应按「无法解析」归失败(保守)。**建议**:维持。
12. **两台手工接线过的 Windows 设备(spec §5.5)。** 「实施前先在两台设备上只读核对注册表现值,并备份 `~/.aliang/mcp.json` 与 `~/.claude.json`」是装机前的运维动作,不在本计划内自动执行。**建议**:整包装机前完成核对与备份;本批上线后这两台设备的注册表与 claude 条目会被改写为托管 key(日志有一条「已接管手工条目」的 Info),原手工 key 无处可寻。
13. **提交署名行。** 计划里拟用的提交信息按仓内 `CLAUDE.md` 的署名格式书写;执行时以当时 `CLAUDE.md` 的规定为准。
14. **发布顺序(非代码,提醒)。** PhoneServer 的 purge 改动必须先部署(线上的 purge 路由仍是会打死账号的那版),agent 再出包;详见 spec §5.8 / §9,PhoneServer 部分由另一份计划负责。

## 全量回归

在 worktree 根目录执行(Go),随后在 `app/website` 执行(前端)。全部应当通过;任何一条不过都不要进入提交检查点。

```bash
# Go:编译 / vet / 本批触碰文件的 gofmt
go build ./...
go vet ./...
gofmt -l app/http/services/agent_openviking.go app/http/services/agent_openviking_wiring_state.go app/http/services/agent_openviking_ownership.go app/http/services/agent_openviking_heal.go app/http/services/agent_openviking_capture.go app/http/services/agent_openviking_redact.go app/http/services/agent_memory_apply.go app/http/services/agent_mcp_registry.go app/http/services/agent_ai_claude_policy.go app/http/services/agent_service.go app/http/services/agent_openviking_registry_schema_test.go app/http/services/agent_openviking_wiring_state_test.go app/http/services/agent_openviking_ownership_test.go app/http/services/agent_openviking_attempt_test.go app/http/services/agent_openviking_heal_test.go app/http/services/agent_openviking_apply_test.go app/http/services/agent_memory_apply_test.go app/http/services/agent_openviking_capture_test.go app/http/services/agent_openviking_redact_test.go app/http/services/agent_openviking_test.go app/http/services/agent_openviking_purge_test.go app/http/services/agent_integrations_test.go app/http/handlers/agent_handler.go app/http/handlers/agent_openviking_apply_handler_test.go app/http/routes/routes.go app/agentruntime/server.go

# Go:services 包全量(约 4–5 分钟)
go test ./app/http/services/ -count=1

# Go:其余受影响的包 + 路由双侧一致性 + boot 接线审计
go test ./app/http/handlers/ ./app/http/routes/ ./app/agentruntime/ ./processor/config/ ./cmd/ -count=1

# Go:OpenViking 相关用例在竞态检测器下反复跑
go test ./app/http/services/ -race -count=5 -run 'OpenViking|AliangMCP|ClaudeTierMCP|TestCollectAgentIntegrations|TestApplyOpenVikingNow|TestApplyAgentMemoryEnabled|TestDecodeOpenVikingApplyBody'

# 前端:全量测试与构建
cd app/website && npm test && npm run build
```

预期:

| 命令 | 预期输出 |
|---|---|
| `go build ./...` | 无输出(`ld: warning: ignoring duplicate libraries: '-lobjc'` 为预存链接噪声) |
| `go vet ./...` | 无输出 |
| `gofmt -l …` | 无输出 |
| `go test ./app/http/services/ -count=1` | `ok  	aliang.one/nursorgate/app/http/services	<约 250s>` |
| `go test ./app/http/handlers/ ./app/http/routes/ ./app/agentruntime/ ./processor/config/ ./cmd/ -count=1` | `ok` × 4(handlers、routes、config、cmd);agentruntime 仅允许预存红 `/api/agent/capabilities`;`cmd/aliang [no test files]` |
| `go test ./app/http/services/ -race -count=5 -run …` | `ok`,无 `DATA RACE` |
| `npm test` | `Test Files  148 passed (148)`、`Tests  1780 passed (1780)`(按 origin/master 基线估算) |
| `npm run build` | `✓ built in …` |

(写计划时上述命令在验证副本的最终态上全部通过:services 全量 246.967s。)

## 装机验收(手工,不在本计划内自动执行)

**前置(非代码)**:PhoneServer 的 purge 改动先部署(线上的 purge 路由仍是会打死账号的那版),agent 再出包;PhoneServer 需带 `OPENVIKING_ROOT_KEY`(缺了 purge 返回 503),`OPENVIKING_ADMIN_BASE` 有缺省值。装机验收第 6 步之前先确认。另按 spec §5.5 完成两台手工接线过的 Windows 设备的只读核对与两个文件的备份。站长 Mac 整包安装(前后端齐;安装期间全机代理、TUN、mesh 与 56432 入口中断 1–2 分钟),时机由站长定。

验收清单(spec §8「装机验收」,原样):

1. 卡片由「未探测 / 未注册」变为绿「已接线」,日志有一条状态翻转的 Info。
2. 在仪表盘用 aliangcode 跑一轮对话 → 卡片「已沉淀 1 次」,服务端对应用户新增一条 mcp-store 会话。
3. 卡片切「关闭」保存 → 注册表条目与 `~/.claude.json` 条目消失(无需重启);切回「托管」→ 恢复。
4. 「记忆」卡选「关闭」→ OpenViking 卡随即显示「已暂停」;再跑一轮 → `capture_ok` 不增、服务端无新会话;选回「开启」→ 恢复。
5. 只让 OpenViking 入口不可达(例如临时把 `openviking.aliang.xin` 解析到黑洞地址;LLM 通道保持可用)→ 期间一轮对话 `capture_failed` 加一、卡片显示原因;恢复后下一轮重新受理。
6. 「删除云端记忆」→ 服务端原用户身份进入删除;随后再跑一轮对话 → capture 以新身份重新受理(`capture_ok` 加一),服务端出现新一代用户 id;**同账号另一台已升级到本版的设备**在其下一次 capture 后自动恢复。
