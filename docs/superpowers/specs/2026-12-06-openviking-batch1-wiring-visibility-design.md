# OpenViking 批次 1:接线修复 + 可见性 + 开关一致性(设计,2026-12-06)

状态:设计经 brainstorming 获站长批准(三处拍板:站长 Mac 待本批完成后整包装机;「记忆」开关是全部记忆的总闸;删除链路一并修 PhoneServer)。本版为 spec 三轮完整评审加四轮定向核查(只看每轮修订处;最后一轮三份评审全部通过,仅并入非阻断建议)之后的修订版,处置见文末附录。
所属系列:OpenViking harness 改造六批次之 ①(顺序与范围见 `2026-12-06-openviking-harness-audit.md` §8)。本批只动接线、可见性与开关语义;capture 的内容形态、会话化与读侧分别在批次 4、3。

## 1. 背景与问题

同日审计坐实「默认开启」不等于「在工作」。本批闭合五个缺口:

1. **接线失败后永不重试,且零可见。** ensure 只在 boot、登录(`SyncNowWithUserContext` 里 authChanged 后的补跑)、重存卡片三处触发;失败只 Warn,成功零日志;长驻进程失败一次即长期空转(站长机 47 次 credential 404、0 次写入)。
2. **卡片开关不生效。** customer 配置保存后只在 core 进程更新内存(`app/http/services/customer_config_service.go:192`);runtime(user-agent)进程的全局配置只在启动时加载(`cmd/config.go:226`),没有运行期重载。OpenViking 的 apply 端点不带载荷(`app/website/src/services/agentApi.js:138`、`agent_openviking.go` 的 `ApplyOpenVikingNow`),读的是 runtime 的陈旧快照——切模式或关闭要等 agent 重启。对照先例:peer_mcp 的 apply 携带完整配置段并在 runtime 做内存同步(`app/http/handlers/agent_handler.go:1034-1044` → `SetPeerMCPRegistration`,`app/http/services/agent_peer_mcp.go:479-537`)。
3. **写入成功是假信号。** `openvikingRememberPost` 只判 HTTP 200、不解析响应体(`app/http/services/agent_openviking_capture.go:139-171`);上游的 JSON-RPC error、`result.isError`、「Nothing was committed」同样是 200。
4. **开关与 BYO 语义不实。** 关「记忆」拦不住 OpenViking 上传;只在 `~/.claude.json` 自建条目的用户被注册表静默接管;关闭态 cleanup 会零日志删除指向平台入口的手工条目(`agent_openviking.go` 的 `cleanupOpenVikingClaude` + `openVikingLooksOurs`);key 轮换后 claude.json 永不更新。
5. **「删除云端记忆」是埋着的雷。** 未合并分支 `feat/data-privacy-disclosure` 的 purge 调 Admin API 删除整个 OpenViking 用户身份(PhoneServer `server/src/modules/openviking/purgeRoutes.ts` 的 `handleOpenVikingPurge`),但不动 `openviking_credentials` 表;而 `handleOpenVikingCredential` 只要表里有 key 就原样返回、永不重铸(`credentialRoutes.ts:163-164`)。点一次删除,本机与同账号所有设备的 capture 与工具面持续 401,`/health` 无鉴权所以卡片仍是绿的。披露文案与「数据与隐私」弹层也停在该分支。

## 2. 目标与非目标

**目标(每条可验收):**

- G1 开启后若未接线,agent 无需重启即自动补齐(最长退避 10 分钟);卡片能看到失败原因并可手动重试;卡片状态反映接线的真实情况,而不是最近一次尝试的成败。
- G2 OpenViking 卡与「记忆」卡保存后立即在 runtime 生效,无需重启。
- G3 `capture committed` 只在服务端真正受理时出现;失败与「未产出」可见、可计数。
- G4 「记忆」总开关显式关闭 = 不向 OpenViking 上传。接线保留(后续读侧需要工具面)。
- G5 用户自有的 OpenViking 条目(claude.json 里的、注册表里手写的且不指向平台入口的)不被静默接管、不被静默删除、不被用于沉淀;本平台写入的条目随 key 轮换或删除身份后自愈;任何「未接管」状态都有显式的接管出口。**例外**(如实声明):无归属标记但指向平台入口或目标端点的存量注册表条目按本平台处理,改写时打 Info。
- G6 隐私披露文案、「数据与隐私」弹层、「删除云端记忆」随本批上线;删除后账号能自动重新接线(已升级到本版的设备:有对话的在下一次 capture 后,其余最迟约一天;未启用与未接管的除外。详见 §5.8)。

**非目标:** capture 内容形态(仍是两条纯文本的 `remember`)、会话化、读侧 recall;离线重试队列(Phase 2 spec §3 明文接受);其余 agentcore 开关的重启才生效(平台级既有缺陷,另立小批);pod 内 `ov.conf` 权限收敛(运维项);广义 PII 识别(只做 §5.4 的高精度规则);账号注销时清除 OpenViking 身份(§11)。

## 3. 术语

- **三处**:注册表 `~/.aliang/mcp.json`、codex 托管块(`~/.codex/config.toml`,由注册表派生)、`~/.claude.json` 的 `mcpServers.openviking`。
- **接线(wiring)**:按配置把 openviking 条目对齐到三处的动作及结果。**目标端点** = 最近一次成功拿到的端点(托管:credential 响应里的;卡片自带:卡片配置里的),没有则取配置端点。**注册表已对齐** = 注册表存在启用、属于本平台(§5.5 的 `oursReg`)、且 URL 等于目标端点的 openviking 条目。
- **沉淀(capture)**:成功回合收尾把本回合两条消息发往注册表中**本平台接线的**(`oursReg`)openviking 条目指向的服务;BYO(registry) 态(注册表里是用户手写的条目)不沉淀(§5.4)。
- **记忆总闸**:设置页「记忆」卡的三态开关,落 `customer.agentcore.memory_enabled`;`EffectiveAgentCoreMemoryEnabled`(`processor/config/types.go`)规定 nil 与 true 等价。
- **载荷即真相**:apply 请求体携带刚保存的配置段,runtime 以其为准并同步进本进程内存,不依赖启动快照。
- **归属标记**:注册表条目上的新字段 `managed_by`。OpenViking 接线写入的条目带 `managed_by: "openviking"`。
- **卡片模式**:OpenViking 卡保存的 `mode`:托管(managed)或卡片自带(byo,用户在卡片里显式填写了入口与 api key)。

## 4. 设计决策

| 决策点 | 拍板 | 夆选与否决理由 |
|---|---|---|
| 配置如何到达 runtime | 逐功能载荷同步(apply 带配置段 + runtime 浅拷贝换指针) | 通用机制(core 提交后推送,或 runtime 重载磁盘)更彻底,但跨切面、影响全部 customer.* 开关,且 `customer_config_service.go` 有并行会话在途改动 → 另立小批 |
| 接线状态如何得出 | 纯函数:注册表现状(实时)+ 最近一次尝试结果 | 只看最近一次尝试:条目被删后卡片停在过期的绿;重刷 key 的瞬时失败会把好接线翻红 |
| 自愈触发 | 独立退避循环 + 非阻塞唤醒;「未对齐唤醒」只由 10 分钟周期 ticker 发出 | 搭现成拨测 tick 改动更小,但首屏最长 10 分钟才补接线。让每次尝试后的拨测也发唤醒会自激成 5 秒一次的常驻循环 |
| 注册表条目归属 | 归属标记 `managed_by`;无标记但指向平台默认入口或目标端点的存量条目按本平台处理 | 只看 URL 形态:分不清手写条目;只看 key 指纹:注册表没有可对照的另一份 |
| claude.json 条目归属 | Bearer 指纹,且指纹**落在注册表条目上**(`claude_key_sha256`),跨重启成立:与注册表(本次改写前)条目的 Authorization 相等,或其 SHA-256 等于注册表条目记录的值,即本平台写入;与期望条目逐字节相等视为无冲突 | 只看 URL 形态(现状)是误删根因。指纹放进程内存:稳态下进程从不改写 claude.json(key 未变即幂等跳过),记录恒为空,换 key 时一次写失败就把自家条目永久判成外来 |
| BYO 判定 | 按卡片模式区分,且**claude.json 冲突只拦 claude.json 一处**:注册表与 codex 是否写,由注册表条目自身的归属决定 | 一刀切硬停:存量设备 key 轮换后注册表永久留旧 key,自愈被堵死;一刀切跟随:劫持默认托管态下的自建用户 |
| claude.json 读写失败 | 不回滚注册表:注册表是 capture 与 AliangCode 工具面的真值,保持新 key 可用;claude 侧落提示态,可一键接管 | 回滚注册表:`~/.claude.json` 暂时不可写时,capture 会停在一个可能已失效的旧 key 上,比现状(capture 照常)还差 |
| 写失败是否重试 | 不重试,只如实记录 | 重试与队列是 Phase 2 spec §3 明文接受的非目标 |
| 删除链路 | 一并修 PhoneServer:purge 后凭据行置为待重铸并换新一代用户 id | 只合并文案、延后删除按钮:G6 不成立,雷继续埋着 |
| 上云前脱敏范围 | 仅高精度密钥形态,外加剥离 UI 产物 | 广义 PII 识别误杀率高;capture 形态将在批次 4 重做 |

## 5. 详细设计

### 5.1 接线尝试、自愈循环与唤醒

**一次接线尝试**分两段:

1. **准备(不持锁)。** 记下此刻 OpenViking 配置段的快照(深拷贝 `Customer.OpenViking`,连同「是否启用」的有效值)并读取配置。关闭 → 走清理(§5.5);agent 家目录不可得 → 直接记失败;托管 → 若两个凭据来源(转发凭据槽与磁盘 auth 回落)都为空,不发请求,以「managed 铸 key 未就绪:未登录,等待登录后重试」记失败(沿用现有错误前缀);否则调 credential 端点(10 秒超时)取 key 与端点;卡片自带 → 取卡片配置的 endpoint 与 api_key,缺 key 即失败。准备阶段的任何错误都没有动过文件,记一次失败。「将在 <间隔> 后重试」由循环拼。
2. **落盘(持注册表进程内锁)。** 先复核配置:当前的 OpenViking 配置段与准备段记下的快照深比较,不同即「被取代」——放弃本次,不计结果、不打日志(见下文循环第 6 条)。然后所有权判定(§5.5)→ 写注册表 → 写 claude 条目(需要时)→ codex 块同步。
   - **所有权判定阶段读不到 claude 条目**(读取或解析失败)时:
     - 卡片自带模式与接管(`take_over`)→ 不受影响:注册表与 codex 照 §5.5 写;claude 侧的失败按下一行记「部分完成」。
     - 托管模式、非接管,按 `reg` 分三种:`reg` 不存在 → **不写任何文件,记失败**(此时无法判断用户是否自建,先写注册表等于静默接管);`reg` 存在但不是 `oursReg` → 本就是 BYO(registry),记 `byo`;`reg` 是 `oursReg` → 注册表与 codex 照写(换 key 时保持 capture 用新 key),claude 侧记「部分完成」,`byo_surface` 为空。
   - 注册表已按规则处理(写入,或本就不需要写)之后,**claude 条目的读取、解析或写入失败都不回滚注册表**,记「部分完成」并带上原因;**codex 块同步失败不回滚**,同样记「部分完成」。BYO 命中不算失败。

把 credential 调用移出注册表锁。现状是持锁期间做最长 10 秒的 HTTP,自愈循环每次失败尝试都占锁约 10 秒,期间 apply 只能排队。

**尝试结果**共五种:`ok`(三处按规则处理完毕,包括 claude 留给用户的提示态)、`partial`(注册表已处理——已写或本就对齐——但 claude 条目或 codex 块未能处理)、`failed`(准备失败;落盘段写注册表失败;托管模式、非接管,所有权判定阶段读不到 claude 条目且 `reg` 不存在;或清理出错。前三种情形没有文件被改动;清理出错时已完成的清理步骤不回滚,重试按幂等清理补齐)、`byo`(命中 BYO 且注册表未对齐)、`off`(未启用,清理完成)。每次尝试结束时全局尝试序号加一。

**可注入依赖**:尝试函数的凭据来源(转发槽、磁盘回落)、endpoint 调用、注册表与 claude 路径都做成可替换的注入点。原因:磁盘回落最终会读真实会话库(`~/.aliang/aliang.data`),登录过 agent 的开发机上凭据非空,「无凭据不发请求」的用例在那种机器上无法把两个来源同时置空;managed 路径的既有用例则要显式注入哑凭据。

**自愈循环** `StartOpenVikingHeal()`:进程级一次;循环本体是 ctx 驱动的独立函数,`Start*` 只负责拉起,在 boot 挂点替换对 `EnsureOpenVikingMatchesConfig()` 的直接调用。

1. 立即尝试一次;之后每次尝试结束拨测一次(**这次拨测只更新状态,不发唤醒**)。
2. 结果为 `ok`、`byo` 或 `off` → 等待唤醒。
3. 结果为 `failed` 或 `partial` → 退避 30s、1m、2m、5m、10m(之后恒为 10m)后重试;**被「外部状态已变」的唤醒命中则立即重试并把退避归零**。
4. **唤醒源分两类**:
   - **外部唤醒**(归零退避、立即重试),五处:boot;登录(`SyncNowWithUserContext` 里的补跑改为唤醒);apply;purge 成功;capture 收到 401 或 403。
   - **周期 ticker 唤醒**(`StartOpenVikingProbe` 的定时器,含它的 boot 首探),两种条件:① 已启用但注册表未对齐(条目被从 MCP 页删除、停用或改动);② 已启用、注册表已对齐、且 `last_ok_at` 非空并已超过 24 小时(低频凭据复核,让被吊销的 key 在没有对话的设备上一天内自愈;不以记忆总闸或是否有对话为前提)。**这类唤醒只在循环处于等待态(最近结果为 `ok` / `byo` / `off`)时触发尝试;退避中忽略**——否则持续失败的设备每个周期都被归零,退避阶梯永远走不到 10 分钟档(稳态会变成每 10 分钟约 5 次)。

   尝试后的拨测与 apply 后的异步拨测**不**发任何唤醒——否则「失败 → 拨测发现未对齐 → 唤醒 → 重试」会成环。
5. 唤醒是非阻塞的,待处理槽容量 1,**槽里的唤醒带类别**(外部 / 周期 ticker)。合并规则:外部唤醒可以顶替槽里已排队的 ticker 唤醒;ticker 唤醒不顶替外部唤醒(丢弃);循环被唤醒时先把槽取空,再判类别与循环状态。距上一次尝试不足 5 秒时收到的唤醒延后到满 5 秒执行,不丢弃;真正执行前除去重(第 6 条)外,**再按类别与当时的循环状态重判**——ticker 唤醒此刻仍处退避态则丢弃,不执行。
6. **去重**:循环记一个「已处理到的尝试序号」P,自己每完成一次尝试就把 P 置为当前全局序号 S。被唤醒时若 S 大于 P,说明期间有别的尝试完成过(例如 apply 自己刚做过):把 P 置为 S,只归零退避,不重复尝试——这次唤醒到此为止;之后的唤醒(S 等于 P)照常触发尝试。去重跳过后重新读状态,决定是等待还是继续退避。「被取代」的尝试与去重跳过同款处理,所以活性有界:处于退避态时由退避重试补回,处于等待态时由周期 ticker 补回(最长 10 分钟)。
7. 日志只在状态翻转时产生:接线状态(§5.2)变化时一条 Info;失败仅在「首次失败 / 失败原因变化 / 退避首次到顶」时 Warn,其余重试静默、只更新时间。是否打日志由一个纯函数判定(可单测),循环通过注入的日志函数输出。`off` 的日志是「已按配置移除托管条目」,不是「接线成功」。**恢复一条被用户在 MCP 注册表页停用的条目时打 Warn**(下文有说明)。
8. 循环体每一轮(含唤醒处理)整体包 `recover`:panic 记 Error 后继续下一轮,不能让 runtime 进程崩溃。
9. 测试注入点:尝试函数、拨测函数、睡眠与时钟、日志函数、唤醒通道、凭据来源均可替换;提供测试用的状态复位助手。测试只跑循环本体并用 ctx 取消结束,不调用 `Start*`(后台循环不得与测试里的家目录替换并发)。**至少一条循环用例使用真实的拨测函数**,断言失败尝试之后的拨测不会引起唤醒(防自激回归)。

**一条如实声明的行为变化**:在 MCP 注册表页停用或删除平台的 openviking 条目,现状要等下一次 boot、登录或 apply 才恢复;本批之后最迟 10 分钟内被周期 ticker 发现并恢复(与「同 URL 即按真值改写」一致),恢复时打 Warn。想停用请走 OpenViking 卡。

### 5.2 接线状态与 status 契约

`wiring_state` 由一个纯函数推导,输入是:是否启用、注册表现状(每次实时读注册表条目:存在、是否启用、是否属于本平台、URL)、最近一次尝试结果、`byo_surface`、`last_attempt_at`。按序判定:

| 序 | 条件 | `wiring_state` |
|---|---|---|
| 1 | 未启用 | `off` |
| 2 | `byo_surface` 非空,且注册表未对齐 | `byo` |
| 3 | 注册表未对齐(缺失、停用、不属于本平台,或 URL 不等于目标端点) | 从未尝试 → `idle`;否则 `failed`(`last_error` 为空时给固定提示「注册表条目缺失或已被改动,等待重试」) |
| 4 | 注册表已对齐,最近一次尝试结果为 `partial` | `partial` |
| 5 | 注册表已对齐 | `ok` |

两点说明:注册表未对齐时永远不会是 `ok` 或 `partial`;注册表已对齐时,即使最近一次尝试失败(例如重刷 key 时 credential 端点不可达),状态仍是 `ok`,`last_error` 作为提示显示。codex 与 claude 的对齐度取最近一次尝试的记录,**不**在每次 status 时解析 `~/.claude.json`。

`GET /api/agent/openviking/status` 保留既有字段(enabled、mode、endpoint、registered、probe_healthy、probe_fails、byo_detected),只增不改:

| 字段 | 类型 | 含义 |
|---|---|---|
| `wiring_state` | string | `off` / `idle` / `ok` / `partial` / `failed` / `byo` |
| `byo_surface` | string | 空串;`registry` 或 `claude`,每次尝试从头重算 |
| `last_attempt_at` | string,RFC3339 UTC | 进程生命周期内最近一次接线尝试;空 = 未尝试 |
| `last_ok_at` | string | 最近一次结果为 `ok`(含 claude 提示态);空 = 从未成功。结果为 `byo` 或 `off` 时不更新 |
| `last_error` | string | 最近一次失败、部分完成或清理出错的原因(不含 api_key);结果为 `ok`、`byo` 或 `off` 时清空 |
| `memory_enabled` | bool | 记忆总闸现值 |
| `capture_paused_by_memory` | bool | `enabled && !memory_enabled` |
| `capture_ok` | number | 进程生命周期内 capture 真受理次数 |
| `capture_failed` | number | capture 失败次数 |
| `capture_unproductive` | number | 受理但服务端回复未产出记忆的次数 |
| `capture_last_at` | string | 最近一次真受理时间 |
| `capture_last_error` | string | 最近一次失败原因;成功后清空 |
| `capture_last_outcome` | string | 最近一次 capture 的分类:`accepted` / `failed` / `unproductive`;空 = 尚无 |

计数与时间只存进程内存,重启归零,UI 文案标注「本次运行以来」。`byo_detected` 等于 `byo_surface` 非空。

### 5.3 配置热生效(apply 载荷)

**(a) OpenViking apply** —— `POST /api/agent/openviking/apply`,请求体可选:

| 请求体 | 行为 |
|---|---|
| 缺失、空、EOF、`{}`、`{"openviking": null}`、`{"openviking": {}}` | 旧行为:读 runtime 内存配置。**不得 400**(core 与 agent 可能混版,旧前端不带载荷;空对象也归这一类,免得把卡片自带用户的 runtime 意外切成默认托管) |
| `{"openviking": {...}}`(至少一个字段) | 载荷即真相。`mode` 去空白、不区分大小写归一为 `managed` / `byo`,空串按 `managed`,其它值 400;`enabled` 缺省按「默认开」(与持久化语义一致);深拷贝后同步进内存 |
| `{"take_over": true}`,可同时带 `openviking` 段 | **先判「未启用」**:按载荷(若有)与内存配置合成后的有效值,未启用则 400 且不动内存;通过后按载荷同步内存(若有),再按同步后的配置接线并跳过 BYO 判定 |
| 非法 JSON | 400 |

处理顺序:同步内存(有载荷时:浅拷贝 `Config`、浅拷贝 `CustomerConfig`、在拷贝上设深拷贝后的 `OpenViking`(含 `Enabled *bool`),`SetGlobalConfig` 换指针,与 `syncPeerMCPConfigInMemory` 同纪律)→ 同步执行一次接线尝试并记录结果 → 发出唤醒(按 §5.1 的去重规则只归零退避)→ **异步**拨测一次(只更新状态,不发唤醒)→ 返回与 GET status 相同的结构。

同步部分的最坏耗时是 credential 10 秒加本地文件写,低于 core→runtime 代理的 12 秒超时;拨测(5 秒)因此必须异步。结果为 `failed` 时 HTTP 500 + 失败原因;结果为 `partial` 或 `byo` 时仍返回 200,由卡片用琥珀色呈现。无论哪种,状态都已记录,前端照常刷新把原因渲染出来。

**(b) 记忆开关 apply** —— 新增 `POST /api/agent/memory/apply`,请求体 `{"memory_enabled": false}`。

- 挂在 `AgentHandler` 上,经 `proxyIfNeeded` 转发到 runtime(同 `HandleOpenVikingApply`;该路径原样转发方法与请求体)。**不挂**无状态的 `AgentMemoryHandler`:它没有代理面,core 侧会直接本地应答,只改 core 进程的内存,而 capture 在 runtime。
- `true` / `false` → runtime 内存中 `Customer.AgentCore.MemoryEnabled` 置为该值(`Config`、`CustomerConfig`、`AgentCore` 三层都浅拷贝后换指针)。
- 缺省或 `null` → 不改内存值。原因:三态里的「跟随默认」在前端是「从 patch 删键」,而持久层的 deep-merge 无法清除已落盘的显式值(`AgentMemorySettings.vue` 的开关 hint 已如实声明);此时若改内存,会出现「本次运行开、重启后又关」的漂移。
- 返回 `{memory_enabled_effective: bool}`。双注册(runtime + core 代理),缺任一侧 = 404。
- 调用方:`AgentMemorySettings.vue` 的 `onSwitchChange` 在 `$emit('save', …)` 之后调用,选「开启」或「关闭」时才调,选「跟随默认」不调。失败走全局报错弹窗,不回滚已保存的配置;旧 runtime 返回 404 时同样只报错不阻断。

### 5.4 capture:响应判定、总闸、上云前处理

**(a) 只用本平台接线的条目。** capture 从注册表取传输参数时,只使用 `oursReg` 的条目(§5.5);BYO(registry) 态(注册表里是用户手写的、指向别处的条目)不沉淀——卡片写着「未接管」,对话就不能被发往一个卡片没有确认过的服务。

**(b) 响应判定**(`openvikingRememberPost` 改造;响应体读取上限 1 MiB;请求头维持 `Accept: application/json, text/event-stream`):

| 响应 | 判定 | 动作 |
|---|---|---|
| 传输错误(超时、连不上) | 失败 | 同「非 200」行 |
| 非 200 | 失败 | Warn + `capture_failed` 加一 + 记 `capture_last_error`,分类 `failed`;401 与 403 另发唤醒 |
| 200,`application/json`,JSON-RPC `error` 对象 | 失败 | 同上(不发唤醒),error message 进 `capture_last_error`;message 为空时用固定文案「服务端返回 JSON-RPC error <code>」 |
| 200,JSON,`result.isError == true` | 失败 | 同上,取 `result.content[0].text` 前 200 字符;没有文本时用固定文案「服务端返回 isError 且无说明」 |
| 200,`text/event-stream`:取 `data:` 行中 `id` 匹配的 JSON-RPC 响应,再按上面「error 对象」「isError」两行与下面三行判定 | — | — |
| 200,受理,但 result 文本以 `Nothing was committed` 开头(上游 v0.5.5 `openviking/server/mcp_endpoint.py:1504-1506`;上游若改文案会退化为「受理」,已知) | 未产出 | Warn 一条;`capture_unproductive` 加一;分类 `unproductive`;`capture_ok`、`capture_failed`、`capture_last_error` 都不变 |
| 200,能解析出 result,且不属于上面各条 | 受理 | Info `capture committed` + `capture_ok` 加一 + 记 `capture_last_at`,分类 `accepted`,清空 `capture_last_error` |
| 200,响应体无法解析 | 失败 | Warn + `capture_failed` 加一(保守:不记 committed) |

**(c) 记忆总闸。** 仓内纪律(`app/http/services/agent_ai_agentcore_memory.go`):seam 只在调用方 goroutine 读一次存局部变量,detached goroutine 内一律用捕获的局部值——测试会用 `t.Cleanup` 还原 seam,goroutine 内直接读会在 `-race` 下成批报竞态。因此 `openvikingCaptureAsync` 在**起 goroutine 之前**读 `agentCoreMemoryEnabledFn()` 存局部值并传入;为 false 时整个 capture 直接返回(静默,非错误)。接线不受总闸影响。

**(d) 上云前处理**(`openvikingCaptureContent`,按序执行,之后仍是既有的 TrimSpace 与 32K rune 截断;函数签名带出脱敏命中数,供日志记 `redacted=N`):

1. 剥 `<openviking-context …>` 块:正则改为接受任意属性并忽略大小写(`<openviking-context\b[^>]*>…</openviking-context>`),含未闭合首段。
2. 剥 `aliang-options` 围栏块:闭合形态复用 `aliangOptionsBlockRe`(`app/http/services/agent_ai_options.go`),未闭合形态复用 `extractUnclosedAgentAIOptionBlocks` 所用的识别方式。它是给手机的方案卡片用的 UI 产物。
3. 剥附件位置清单:自 `Attachments available for this request:` 起,到下一个空行为止(`app/http/services/agent_ai_tool.go`)。其中是本机路径与 URL;内联的文本附件正文保留(属用户内容)。
4. 密钥脱敏,按下表顺序执行;**规则 4、6 只替换值段,保留名称**;长度一律按 rune 计;RE2 没有前瞻,「含数字或不少于 20 个 rune」这类条件在 Go 侧作后谓词实现:

| 序 | 规则 | 要点 | 不应命中的例子 |
|---|---|---|---|
| 1 | PEM 私钥块(闭合的;未闭合的不剥) | `-----BEGIN … PRIVATE KEY-----` 至对应的 `END` | `-----BEGIN CERTIFICATE-----` |
| 2 | 已知前缀 token(均要求左词界与最小长度) | `sk-[A-Za-z0-9_-]{20,}`;`(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`;`github_pat_[A-Za-z0-9_]{20,}`;`AKIA[0-9A-Z]{16}`;`LTAI[A-Za-z0-9]{12,}`;`AKID[A-Za-z0-9]{13,}`;`xox[abprs]-[A-Za-z0-9-]{10,}`;`AIza[0-9A-Za-z_-]{35}`;`glpat-[A-Za-z0-9_-]{20,}` | `sk-learn`、`task-12345678901234567890`(前面没有词界) |
| 3 | JWT 三段式 | `eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}` | 只有前两段 |
| 4 | `Bearer <值>` 与 `Authorization: Basic <值>` | 值不少于 16 字符;只替换值 | `Bearer <token>` 这类占位符 |
| 5 | URL 内嵌口令 | `scheme://用户:口令@` 中的口令段 | `postgres://u@h/db`(无口令) |
| 6 | 赋值形态 | 名称是 `[A-Za-z0-9][A-Za-z0-9_-]*`,按 `_` 与 `-` 分段后至少一段属于 {secret, token, password, passwd, key};名称后可跟一个闭引号,再是 `=` 或 `:` 加可选开引号;值不含空白、不少于 8 个 rune,且满足「含数字,或不少于 20 个 rune」;只替换值 | `tokenizer=cl100k_base`(段 tokenizer 不属于集合)、`MAX_TOKENS=4096`(值不足 8,且 tokens 不属于集合)、`token_count=1234`(值不足 8)、`password: 请从环境变量读取后再登录`(无数字且不足 20 个 rune) |

规则 6 同时覆盖 `API_KEY=…`、`"api_key": "…"`(JSON 形态)与 `X-Api-Key: …`(连字符头名)。规则以表驱动实现,单测对每条规则的「应命中 / 不应命中」各至少一例。

### 5.5 所有权、BYO 与接管

**记号。** `reg` = 注册表当前的 openviking 条目(含已停用的;读原始条目,不经只回启用条目的 `aliangMCPEnabledEntries`;读写统一用同一个 home 形参),`claude` = `~/.claude.json` 的 `mcpServers.openviking`,二者都可能不存在。`bearer(x)` = `Authorization` 头的值(头名不区分大小写,去首尾空白)整串比较。

**归属判定:**

- 注册表条目是本平台的(`oursReg`),当 `managed_by == "openviking"`;或无标记但 URL 等于平台默认入口(`config.OpenVikingDefaultEndpoint`)或目标端点(存量条目,改写时补上标记,并打一条 Info)。
- claude 条目是本平台的(`oursClaude`),当 `claude` 存在、它的 `bearer` 非空,且满足下面两条之一:
  - ① `bearer(claude) == bearer(reg)`(**改写前采样**;覆盖「注册表与 claude 都已写到新 key」的稳态,以及「claude 已写成功、指纹还没来得及推进」的窗口);
  - ② `sha256hex(bearer(claude)) == reg.claude_key_sha256`(见下文「指纹的维护」;覆盖「注册表已换新 key、claude 还停在旧 key」的窗口,**跨重启成立**)。
- claude 条目与期望条目逐字节相等(`sameClaude`,现有的 `claudeEntryEqual`)= 无冲突。

**非 force 时的规则:**

| 卡片模式 | 注册表与 codex 块 | claude.json |
|---|---|---|
| 托管(managed) | ① `reg` 存在且非 `oursReg` → **BYO(registry):停下,三处都不写,置 `byo_surface=registry`**。② `claude` 冲突(见右列)时:`reg` 不存在 → 也不写(保住「只在 `~/.claude.json` 自建的用户不被接管」);`reg` 是 `oursReg` → 照写(刷新 key,不是劫持)。③ 其余情况按真值写(带归属标记) | `claude` 存在、非 `oursClaude`、非 `sameClaude` → **不写 claude 条目,置 `byo_surface=claude`**。这条只拦 claude.json 一处。其余情况按真值写 |
| 卡片自带(byo) | **跟随卡片真值,无条件写**(卡片是用户显式交给平台的入口与 key)。覆盖无标记的外来条目时打一条 Info | `claude` 不存在 → 写;`sameClaude` → 幂等;`oursClaude` → 改写;否则(用户自有且与卡片不一致)→ **不动,置 `byo_surface=claude` 作为提示**,不算失败,接线继续 |

逐条推演:

- **默认托管态下的自建用户不被劫持**:只在 `~/.claude.json` 配了自己 OpenViking、注册表无条目的用户,注册表与 capture 都不会被平台接管;agentcore 的工具面继续走他的 claude.json 条目;状态为 `byo`,卡片显示琥珀「检测到自带配置,未接管」。
- **存量设备**(v1.1.180+ 写过注册表、claude.json 留着用户手工 key):注册表是平台形态 → `oursReg`;claude 条目非 ours → 不写 claude,注册表与 codex 照写。接线照常工作;key 轮换或删除身份后注册表跟随刷新;状态为 `ok` 并带提示与接管按钮。
- **卡片自带用户不回退**:claude.json 与卡片逐字节相同 → 幂等;在卡片里换 key → 注册表跟随卡片;两者不一致 → 只留一句提示。
- **卡片自带切回托管**:注册表条目带标记 → `oursReg` → 按托管真值改写,capture 改去平台入口;claude 条目若是用户自有则留提示。**一种落空的情形**:用户曾在本批上线前、或经 MCP 注册表页对这条条目做过启停(PUT 会清零标记),切回托管时注册表条目已无标记且 URL 不是平台入口 → BYO(registry),卡片琥珀「未接管」却挂着「平台托管」徽标——可见,点一次「接管自带配置」即恢复。
- **轮换自愈**:`oursClaude` 成立时 claude 条目随注册表一起改写。

**指纹的维护**(`claude_key_sha256`,即 `sha256hex` of 写进 claude.json 条目的 Authorization 头值):

- **一条对齐规则**:本次尝试只要确认了 claude 条目属于本平台(① 或 ② 成立,或与期望逐字节相同),写注册表时就把指纹对齐为 `sha256hex(bearer(claude))`——缺失或不等都写。稳态下每次尝试都会走到这里,所以陈旧的指纹最迟在下一次尝试被纠正。**归属未获确认时**(claude 条目读不到、判定为外来、或不存在)而注册表仍要写(托管态 `reg` 是本平台的、卡片自带、接管这三种路径),写注册表**保留 `reg` 既有条目上的指纹现值**——不清空、不推进(`reg` 不存在则为空),与 PUT 路径「保留既有条目上的现值」同口径。注册表的写入口是整条替换,新构造的条目必须显式带上这个现值,否则一次换 key 撞上 claude.json 不可读,指纹就丢了。
- **推进**:换 key 时写注册表不推进指纹(对齐规则取的是当前 claude 条目的哈希——② 靠它认出还停在旧 key 的 claude 条目)。**本平台每次成功写入 claude 条目(首次创建、换 key、接管)之后**,都把注册表条目的指纹推进为所写 key 的哈希(同一把锁内的第二次小写)。第二次写失败:不回滚 claude,codex 照常同步,**记「部分完成」并带原因**——下一次尝试时 ① 成立(注册表与 claude 已同为新 key),按对齐规则把指纹补正后转 `ok`。进程在「注册表已写、指纹未推进」之间被杀,结果相同。
- 指纹放在注册表条目上而不是进程内存里:稳态下进程从不改写 claude.json(key 未变即幂等跳过),进程内存的记录永远是空的,覆盖不了「换 key + 一次写失败」。
- **两台手工接线过的 Windows 设备**(注册表与 claude.json 同一把手工 key、指向平台入口):`oursReg`(平台形态)且 `oursClaude` → 三处改写为托管 key,打一条 Info「已接管手工条目」。OpenViking 身份因此从原 per-device 用户切到平台用户,旧用户域的数据仍在服务端,但原手工 key 改写后无处可寻。实施前先在两台设备上只读核对注册表现值,并备份 `~/.aliang/mcp.json` 与 `~/.claude.json`。
- **接管**:`take_over: true` 时跳过全部 BYO 判定,三处按当前已保存的卡片配置写,清除 `byo_surface`。只有 apply 入口可带;boot、登录路径永不带。**接管撞上 claude.json 读不到或写失败**:结果为部分完成,注册表与 codex 已按接管写好;之后的重试不带接管意图、按普通规则处理(claude 条目仍是用户自有 → 落提示态),用户需要在卡片上再点一次接管。
- **claude.json 瞬时故障**:上一次 claude 写失败后,注册表已是新 key、指纹仍停在旧 key,claude 也还是旧 key → 下次尝试 ② 成立 → 照常改写。进程在「注册表已写、claude 未写」之间被杀,结果相同。
- **一条复合故障的已知局限**:指纹陈旧(推进指纹的第二次小写失败)期间 `~/.claude.json` 又持续不可读、且其间再换一次 key,文件恢复后 ① ② 都不成立,本平台的 claude 条目会被判成外来、落提示态——出口是接管按钮。需要三次独立故障叠加,不做额外机制。

**`byo_surface` 生命周期**:每次尝试从头重算(命中即置位,不命中即清空);接管与关闭态清理后为空。命中**不算失败**:更新 `last_attempt_at`、清空 `last_error`;但「注册表是否对齐」仍按 §3 独立判定——BYO(registry) 态下注册表就是未对齐的,周期 ticker 照常能发现用户手写的条目被删。结果为 `byo` 时不更新 `last_ok_at`(claude 提示态的结果是 `ok`,照常更新)。进入 BYO 态时打一条 Info,说明是哪一处、为什么没动。

**关闭态清理**(`cleanupOpenViking`)——**先 claude 后注册表**,这样判断 claude 归属时指纹还在:

```
reg    := 当前注册表条目
claude := ~/.claude.json 条目
若 claude 存在:
   若 reg 存在且 oursReg 且 bearer(claude) 非空 且对照值非空,并且
      (bearer(claude) == bearer(reg) 或 sha256hex(bearer(claude)) == reg.claude_key_sha256)
                                                              → 删除;Info 一条
   否则(含 bearer 为空、对照值为空的情形)                      → 保留;Warn 一条「非本平台写入,已保留」
若 reg 存在且 oursReg      → 删除注册表条目;Info 一条
若 reg 存在且非 oursReg    → 保留;Warn 一条「注册表中的 openviking 条目非平台接线,已保留」
codex 块重算(幂等)
清除 byo_surface;结果记为 off
```

任何一步出错:`last_error` 非空,卡片在关闭态下显示。已知局限:注册表条目已被手动删掉(指纹随之丢失)、而 `~/.claude.json` 里留着本平台写的条目时,归属无法证明,关闭时会保留并 Warn——可手动删除,或先恢复条目再关闭。移除 `openVikingLooksOurs` 的 URL 形态判定。

**注册表 schema 增量**:

- 条目结构体加两个可选字段:`managed_by string`(`json:"managed_by,omitempty"`)与 `claude_key_sha256 string`(`json:"claude_key_sha256,omitempty"`)。请求 DTO 是该结构体的 Go 类型转换,必须同增同名字段才能编译。**HTTP 写入口(PUT)对这两个字段都不信任客户端**:`managed_by` 一律清零(用户经注册表页编辑即视为接管了该条目;注册表页的编辑与启停都会把原始条目回传,不能靠表单丢字段);`claude_key_sha256` 保留既有条目上的现值、忽略请求体里的值(它记录的是「本平台写进 `~/.claude.json` 的那把 key」这一事实,用户改注册表条目不改变这个事实)。OpenViking 接线是唯一设置这两个字段的写入口。
- 注册表读写往返保留这两个字段(`aliangMCPEntryToMap` 同增输出)。claude 档的 MCP 配置是在合并产物上剥 `include_tools` / `exclude_tools` 的(`app/http/services/agent_ai_claude_policy.go`,先例 `TestClaudeTierMCPArgsStripsAgentcoreToolFilters`),这两个字段在同一处加两行剥离。codex 托管块只输出 url / headers / command / args / env,agentcore 侧是带类型的反序列化,两处都不会带上它们。

### 5.6 卡片 UI

**OpenVikingSettings.vue** 的状态渲染(自上而下,首个命中;一律取 `status.*`,不取未保存的表单态):

| 条件 | 灯 | 主文案 | 辅助 |
|---|---|---|---|
| `!enabled && last_error` | 红 | 已关闭(清理未完成) | `last_error` + 「重试」 |
| `!enabled` | 灰 | 已关闭 | — |
| `wiring_state == byo` | 琥珀 | 检测到自带配置,未接管 | 按 `byo_surface` 措辞(注册表条目 / claude.json 条目)+ 「接管自带配置」按钮 |
| `wiring_state == idle` | 灰 | 未探测 | 「重试」 |
| `wiring_state == failed` | 红 | 未接线 | `last_error` + 「上次尝试 <last_attempt_at>」+ 「重试」 |
| `wiring_state == partial` | 琥珀 | 已接线(部分未完成) | `last_error` + 「重试」 |
| `wiring_state == ok` 且 `probe_fails ≥ 3` | 红 | 服务不可达(连续 N 次失败) | 沉淀统计 |
| `wiring_state == ok` 且 `!probe_healthy` | 灰 | 探测中 / 连接不稳 | 沉淀统计 |
| `wiring_state == ok` | 绿 | 已接线 | 「接线于 <last_ok_at>」+ 沉淀统计;`byo_surface == claude` 时附「`~/.claude.json` 中的自带条目未改写」+ 接管按钮;`last_error` 非空时显示「最近一次刷新失败」;`capture_last_outcome == unproductive` 时显示「最近一次服务端未产出记忆」 |
| status 无 `wiring_state` 字段(旧 runtime) | 灰 | 需升级 agent 后才能显示接线状态 | — |

- **「已暂停」是独立徽标**,不占状态行:`capture_paused_by_memory`(即 `status.enabled && !status.memory_enabled`)为真时,在上面 `ok` / `partial` / 探测中 / 服务不可达各行都叠加显示徽标「已暂停」加一句「「记忆」总开关已关闭」;沉淀同时停发。
- 沉淀统计 = 「本次运行以来已沉淀 N 次 · 失败 M 次 · 未产出 K 次 · 最近 <capture_last_at>」;`capture_last_error` 非空时并列显示。
- 「平台托管」徽标仅在 `mode === managed` 时渲染(现状无条件渲染)。隐私分支带入的「删除云端记忆」按钮按 `status.*` 显隐:仅当 `status.enabled && status.mode === 'byo'` 时隐藏(与 Go 侧的拒绝条件一致;关闭态下该按钮是唯一的删除通道,不能藏)。该按钮在分支里带一个成对的 `v-else` 提示「BYO 模式请在你的部署中自行管理数据」——提示与按钮互斥、共用同一个条件(只在 `status.enabled && status.mode === 'byo'` 时显示),托管态与关闭态都不出现这句提示。
- 保存:先 `$emit('save', …)`,随即 `applyOpenVikingNow({ openviking: payload })`,再刷新状态;**无论 apply 成败都刷新状态**,失败红显沿用现有弹窗。
- 「重试」:`applyOpenVikingNow()` 不带载荷(runtime 内存配置与每次保存同步,即当前已保存配置)。
- 「接管自带配置」:当 `enabled && byo_surface` 非空时显示;表单有未保存修改时禁用并提示先保存。二次确认后 `applyOpenVikingNow({ take_over: true })`。确认文案写明将按当前已保存的接入模式改写三处。
- 状态刷新时机:挂载、保存后、重试后、接管后、删除云端记忆后,以及「记忆」卡的开关 apply 成功后(见下)。不做轮询。apply 之后追加一次 6 秒后的延迟刷新,用来取回异步拨测的结果。
- **跨卡刷新**:`AgentMemorySettings` 在 apply 成功后 emit 一个 `applied` 事件;父组件 `AgentPage` 收到后调用 OpenViking 卡的 `loadStatus()`(模板 ref)。

**AgentMemorySettings.vue**:`onSwitchChange` 在 `$emit('save', …)` 之后,选「开启」或「关闭」时调用 `applyAgentMemorySettings({ memory_enabled })`;成功后 emit `applied`。开关 hint 文案补充「关闭后同样不会沉淀到 OpenViking」。

**i18n**(`app/website/src/i18n/zh.js`、`en.js` 双改,遵循既有口径:全角标点、「你」、token 小写):

- 新增:`openViking_stateIdle`、`openViking_stateByo`、`openViking_stateFailed`、`openViking_statePartial`、`openViking_stateWired`、`openViking_stateProbing`、`openViking_stateUnreachable`、`openViking_stateOffDirty`、`openViking_stateLegacy`、`openViking_pausedBadge`、`openViking_memorySwitchOffNote`、`openViking_wiredAt`、`openViking_attemptAt`、`openViking_retry`、`openViking_byoRegistryNote`、`openViking_byoClaudeNote`、`openViking_takeOver`、`openViking_takeOverDirtyHint`、`openViking_takeOverConfirm`、`openViking_captureStats`、`openViking_captureLastAt`、`openViking_captureLastFailed`、`openViking_captureUnproductive`、`openViking_refreshFailed`。
- 退役(随新状态文案替换后删除):`openViking_statusUnknown`、`openViking_statusHealthy`、`openViking_statusFailing`、`openViking_registered`、`openViking_notRegistered`、`openViking_byoHint`。
- 修订:`openViking_description`(写实:默认开;注册表里由平台接线了 openviking 条目时,开启记忆后 AliangCode 内核的对话会沉淀到该条目指向的服务;受「记忆」总开关控制;详见「数据与隐私」)、`agent_memory_switch_hint`、分支带入的 `dataPrivacy_memory_body`。

### 5.7 隐私批合并

- 在批次分支上并入 `feat/data-privacy-disclosure`(b6c272d4,6 提交、13 文件)。对当前 master 零文本冲突(`git merge-tree` 已验证)。
- **必修**:分支里 `openvikingPurgeRemote` 的基址由 `APIBaseURL()` 改为 `AgentBaseURL()`。purge 与 credential 同在 PhoneServer 的 agent 面,原样合并后删除按钮必 404。补回归钉:错误信息须指向 agent_server(仿 `TestOpenVikingCredentialDialsAgentServerNotAPIServer`)。
- purge 成功后前端刷新状态;agent 侧在 purge 成功后唤醒自愈循环(§5.1 的唤醒源之一)。
- 披露文案必须写明四件事:默认开;只有 AliangCode(agentcore)内核的对话会被自动上传,claude 与 codex 内核不会;关闭「记忆」总开关即停止上传;「删除云端记忆」会删除账户在 OpenViking 的全部记忆,已升级的设备随后自动建立新的空身份继续沉淀(有对话的在下一轮之后,其余最迟约一天;未启用与未接管的除外)。卡片自带模式不支持云端删除(沿用分支的 `byo_not_supported`)。
- 带入内容:卡片「删除云端记忆」(两击确认)、`DataPrivacyDialog.vue`、页脚「隐私」死链激活、`agentApi.js` 的 purge 调用、8 个 Go 测试与 2 个 vitest 文件。

### 5.8 PhoneServer 配套:删除后能重新接线

本批含 PhoneServer 仓(`AliangPhoneServer`)的小改动。purge 路由已随 v1.0.113–v1.0.117 在线上,所以**当前生产就是「旧 PhoneServer」**,这部分必须先重新部署,agent 才能出包:

- **purge 路由**(`server/src/modules/openviking/purgeRoutes.ts` 的 `handleOpenVikingPurge`):Admin DELETE 被接受(2xx,或 404 表示已不存在)之后,把该平台的凭据行更新为「待重铸」——以 `WHERE platform_user_id = <本用户> AND ov_user_id = <旧值>` 为条件,把 `api_key` 置空、`ov_user_id` 换成新一代 id。无存量行时维持现状(直接返回已删除)。
- **条件更新影响 0 行**(同账号两台设备并发 purge,后到的那台读到的是旧行):重读该行,分两种情况——
  - 已是「待重铸」状态(`api_key` 为空且 `ov_user_id` 已不是本次读到的旧值):按幂等成功返回,不报错;
  - 期间已被重铸(`api_key` 非空且 `ov_user_id` 已换代):**不得按成功返回**——本次 Admin DELETE 删掉的是旧身份,刚重建的新身份(可能已有新沉淀)还在,用户会误以为云端记忆已清空。返回 409 与明确错误码,提示重试(重试会走正常路径删掉新身份)。
- **新一代用户 id**:旧 id 形如 `<基形>-g<N>` 则取 `<基形>-g<N+1>`,否则取 `<旧 id>-g2`;总长不超过 64,必要时截基形、保后缀。换 id 是为了避开上游异步删除任务的竞态:同一个 id 在删除完成前被重建,可能被稍后执行的删除任务一并删掉。
- **存储层**:`server/src/db/openvikingCredentials.ts` 加条件更新方法,`server/src/database.ts`(sqlite)与 `server/src/postgresDatabase.ts` 两个驱动各实现。`server/src/store.ts` 的 `Store` 类型由 sqlite 驱动的方法面自动派生,不需手工同步(计划阶段确认)。`api_key` 列是 `TEXT NOT NULL`,写空串不需要迁移。
- **credential 路由**:对「有行但 key 为空」这条路径,铸 key 之前先查候选 id 是否已被**别的平台用户**占用——谓词是「`ov_user_id` = 候选 且 `platform_user_id` ≠ 本用户」(现有的 `getOpenVikingCredentialByOvUserId` 是按 `ov_user_id` 的单行查询,`ov_user_id` 上没有唯一约束;不比较 `platform_user_id` 会把本行自己当成占用、或漏判他人,存储层需新增排除本用户的查询);被占用就在内存里把候选 id 再推进一代(最多试 5 次,仍冲突则回落到带哈希后缀的 slug),每个候选(含回落值)都查到无人占用为止,然后对最终的 id 铸 key。**写回是一次带条件的 UPDATE**,推进与写回一步完成、不需要中间落库:`SET ov_user_id = <最终 id>, api_key = <新 key> WHERE platform_user_id = <本用户> AND ov_user_id = <本次读到的行上的 id> AND api_key = ''`(既有的 upsert 是无条件覆盖,会把并发 purge 刚推进的代数写回去)。**影响 0 行**说明期间行被别人动过——另一台设备 purge 推进了代数,或同账号另一台设备并发请求、先到者已写回:丢弃本次铸的 key,重读该行并**重新进入本路由主流程**(已有 key 就原样返回;仍为空就对行上的 id 重铸),重走至多 3 次,超出返回 409 与明确错误码。
- **设备侧**:purge 成功后唤醒自愈循环 → 托管模式重新取 credential → 拿到新 key → 三处改写。同账号的其它**已升级**设备有四条恢复路径:有 capture 发生的(开启记忆且有 AliangCode 对话),旧 key 的下一次 capture 得到 401 → 发唤醒 → 立即重新接线;没有 capture 发生的(没有对话,或「记忆」总闸关闭),由周期 ticker 的低频凭据复核(距 `last_ok_at` 超过 24 小时,§5.1;不以记忆开关为前提)在一天内补上;注册表未对齐的,由周期 ticker 的条件 ① 在 10 分钟内补回;正处退避中的,由退避重试覆盖。只有未启用的设备、以及按设计不接管的 BYO(registry) 用户,才等下一次 boot、登录或 apply。拨测是无鉴权的 `GET /health`,发现不了 key 被吊销;工具调用的 401 没有唤醒点——所以没有 capture 发生的设备,它的 OpenViking 工具面会带着作废 key 直到上述三条路径之一发生。未升级的设备只有 boot、登录或 apply 这一条。上游删除是异步的,重建在删除完成前可能失败,由退避重试覆盖。
- **前置**:PhoneServer 需带 `OPENVIKING_ROOT_KEY`(缺了 purge 返回 503);`OPENVIKING_ADMIN_BASE` 有缺省值。隐私批计划里记过这条部署前置,装机验收第 6 步之前先确认。

### 5.9 exclude 清单

`openVikingExcludeTools` 增加 `privacy_resolve`。该工具把 `{{ov_privacy:…}}` 占位符解析成真实 API key 或 token,不应暴露给模型。exclude 只作用于 agentcore 的消费侧,claude 与 codex 内核仍会看到这个工具(见 §11)。

### 5.10 integrations 报告

现状:`openVikingIntegrationsView` 只在「未启用 && 非 BYO && 未注册」时整体省略;默认开但未接线时该节照常输出,只是没有任何 Note。本批追加三条(Go 侧字符串直出):

- `enabled && wiring_state ∈ {failed, idle}` 且 `byo_surface` 为空 → 「OpenViking 未接线:<last_error>」,原因为空时用「尚未完成接线」;
- `byo_surface` 非空 → 「检测到自带 OpenViking 配置,平台未接管;可在 OpenViking 卡接管」(替换现在那条只在 BYO 时出现的旧 Note);
- `capture_paused_by_memory` → 「OpenViking 已暂停:记忆总开关关闭」。

## 6. 实现落点(文件清单)

**alianggate**

- `app/http/services/agent_openviking.go`:两段式接线尝试、自愈循环与状态推导、apply 载荷同步、所有权与 BYO、清理、status 新字段、exclude 清单;文件头与 `applyOpenVikingClaudeEntry` 处描述旧行为的注释一并改写。
- `app/http/services/agent_mcp_registry.go`:条目结构体与请求 DTO 加 `managed_by` 与 `claude_key_sha256`,PUT 处理(前者清零、后者保留既有值),`aliangMCPEntryToMap` 同增。
- `app/http/services/agent_ai_claude_policy.go`:claude 档 MCP 配置剥离这两个字段。
- `app/http/services/agent_openviking_capture.go`:只使用本平台接线的条目、响应判定与计数、记忆总闸(seam 在调用方 goroutine 读)、上云前处理、401/403 唤醒。
- `app/http/services/agent_integrations.go`:三条 Note。
- `app/http/services/agent_service.go`:登录后的唤醒(`SyncNowWithUserContext`)。
- `app/http/handlers/agent_handler.go`:OpenViking apply 请求体解码;新增记忆开关 apply(挂 `AgentHandler`)。
- `app/agentruntime/server.go`、`app/http/routes/routes.go`:记忆开关 apply 的双注册与 boot 挂点。
- 前端:`app/website/src/services/agentApi.js`、`app/website/src/components/settings/agent/OpenVikingSettings.vue`、`app/website/src/components/settings/AgentMemorySettings.vue`、`app/website/src/components/settings/agent/AgentPage.vue`、`app/website/src/i18n/zh.js`、`app/website/src/i18n/en.js` 及对应 vitest。
- 合并带入:`DataPrivacyDialog.vue`、`SettingsPage.vue`、`agent_openviking_purge_test.go` 等。

**AliangPhoneServer**(`/Users/mac/MyProgram/AiProgram/vibe_on_phone/AliangPhoneServer`)

- `server/src/modules/openviking/purgeRoutes.ts`、`credentialRoutes.ts`;`server/src/db/openvikingCredentials.ts`、`server/src/database.ts`、`server/src/postgresDatabase.ts`;`server/test/openvikingPurgeRoutes.wire.test.ts`(mock db 需补新方法)与 credential 路由测试。

## 7. 错误处理

| 路径 | 行为 |
|---|---|
| 接线失败(自愈循环) | 只记录 + 退避重试;绝不阻断 boot、登录、run(增强层纪律不变);循环体兜 recover |
| 接线失败(apply) | 结果 `failed` → HTTP 500 + 原因;`partial` / `byo` → 200,卡片琥珀;配置已持久化,不回滚 |
| 所有权判定阶段读不到 claude 条目 | 托管模式、非接管:`reg` 不存在 → 结果 `failed`,不写任何文件,卡片红并显示原因;`reg` 存在但非本平台 → 记 `byo`;`reg` 是本平台 → 注册表与 codex 照写,claude 侧记 `partial`。卡片自带模式与 `take_over` → 照常写注册表,claude 侧按下一行处理 |
| 注册表已处理之后 claude 条目读写失败(含推进指纹的第二次小写失败) | 不回滚注册表;结果 `partial`,卡片琥珀并显示原因;claude 侧靠指纹在下次尝试自愈 |
| 接管(`take_over`)撞上 claude.json 读不到或写失败 | 结果 `partial`,注册表与 codex 已按接管写好;之后的重试不带接管意图,claude 条目落提示态,需再点一次接管 |
| 关闭态清理中途出错 | 结果 `failed` 且 `last_error` 非空;已完成的清理步骤不回滚,重试按幂等清理补齐 |
| apply 载荷非法 | 400 |
| capture 任何失败 | 只记录(§5.4),不影响 run |
| purge 失败 | 透传云端状态码与原因;超时本地合成 504(分支既有) |
| 凭据行「标记已删除」失败(PhoneServer) | 返回 500 与明确错误码,不清空任何东西;用户可重试 purge(Admin DELETE 幂等) |
| 记忆开关 apply 失败或旧 runtime 404 | 前端报错弹窗;配置已保存,不回滚 |

## 8. 测试计划

**Go(全部可离线跑)**

- 自愈循环:首试即成不再重试;`failed` 与 `partial` 逐档退避;`ok` / `byo` / `off` 进入等待;等待中被唤醒立即尝试;**外部唤醒归零退避;退避中收到周期 ticker 的唤醒(未对齐、低频凭据复核)不重试、档位与下次尝试时刻不变**;持续失败 30 分钟内的尝试次数不超过纯退避阶梯的次数(防 ticker 归零回归);低频凭据复核:等待态下距 `last_ok_at` 超过 24 小时时由 ticker 触发一次尝试,`last_ok_at` 为空时不触发;最短间隔内的唤醒被延后、执行前再做一次去重与类别判断(**延后期间已进入退避态的 ticker 唤醒被丢弃**);**唤醒槽的合并:外部唤醒顶替已排队的 ticker 唤醒,ticker 唤醒不顶替外部唤醒**;**去重:apply 的唤醒被消费后,其后一次 capture 401 的唤醒仍触发尝试**;**用真实拨测函数跑一轮「尝试失败 → 尝试后拨测」,断言不产生唤醒、退避照常推进**(防自激回归);BYO 命中不算失败;日志判定纯函数(状态翻转才打、原因变化才打、到顶打一次);循环体 panic 被兜住并继续下一轮。
- 两段式尝试:credential 在锁外调用(用会阻塞的假端点断言尝试期间未持注册表锁);准备与落盘之间 OpenViking 配置段变化时放弃本次(无关配置段的变化不算被取代);两个凭据来源都为空时不发请求直接失败;agent 家目录不可得记失败;**所有权判定阶段 `~/.claude.json` 不可读或不可解析**:托管模式非接管且 `reg` 不存在 → 不写任何文件、记失败;`reg` 存在但非本平台 → 记 `byo`;托管模式下 `reg` 是本平台 → 注册表照写(换 key 时已是新 key)、claude 侧记部分完成、`byo_surface` 为空;卡片自带模式与 `take_over` → 注册表照写、claude 侧记部分完成;注册表已处理之后 claude 读写失败不回滚注册表、记部分完成,且 codex 块照常同步;**指纹维护**:换 key 时写注册表不推进 `claude_key_sha256`,claude 写成功后才推进;推进失败记部分完成,下一次尝试在 ① 成立时把指纹补正后转 `ok`;**归属未确认时保留指纹**:换 key 时 claude.json 不可读 → 注册表换新 key 且指纹仍是旧 key 的哈希 → 恢复可读后的下次尝试 ② 成立并改写 claude;**首次创建 claude 条目后指纹即等于所写 key 的哈希;接管改写后同样推进**;**陈旧指纹纠正**:注册表与 claude 同为新 key 而指纹仍停在上一把 → 下一次尝试把它对齐;之后再换 key 加 claude 写失败一次,仍能改写 claude;**跨重启的轮换自愈**:claude 条目由上一进程写入 + 换 key + claude 写失败一次 → 模拟重启后的下次尝试仍改写 claude,随后关闭态清理能删除;codex 块失败记部分完成、不回滚。
- 状态推导:§5.2 判定表逐行,含「注册表未对齐 × 最近尝试成功」落 `failed`、「注册表已对齐 × 最近尝试失败」落 `ok` 且 `last_error` 非空、条目被停用、外来条目、目标端点回退到配置端点。
- status:新字段序列化与语义;`byo_detected` 与 `byo_surface` 一致;`last_ok_at` 在 claude 提示态下更新、在 `byo` 下不更新;`last_error` 在结果 `ok`、`byo` 与 `off` 时清空(从 `failed` / `partial` 切到关闭并清理成功后,卡片是灰「已关闭」而不是红)。
- apply:请求体分类表逐行(空体、`{}`、null 段、空段、带字段的段、mode 空串与大小写、非法 mode、非法 JSON、载荷与 `take_over` 同时出现、`take_over` 配未启用载荷时 400 且内存配置不变);带载荷时指针交换且旧指针不被改;`take_over` 覆盖三处并清除标志;未启用时 `take_over` 400;`partial` 与 `byo` 返回 200、`failed` 返回 500 且状态已记录。
- 记忆开关 apply:经 `AgentHandler` 转发到 runtime(断言 core 侧代理、不本地应答);`true` / `false` / `null` 三态;`AgentCore` 为 nil 时空指针安全。
- capture 条件:注册表条目不是 `oursReg`(BYO(registry) 态)时不发请求。**既有夹具 `setOpenVikingRegistryEntry`(`agent_openviking_capture_test.go`)写出的条目既无 `managed_by`、URL 又指向 httptest,按新规则不是 `oursReg`——给它补上 `ManagedBy: "openviking"`,否则 `TestOpenVikingCaptureRunPostsRemember` 与 `TestOpenVikingCaptureGatedByProbeHealth` 会因 capture 不发请求而失败。**
- capture 判定:§5.4 表逐行,含传输错误、SSE 形态(含其中的 error 对象与 isError)、`Nothing was committed`、上游错误文本为空的兜底文案、不可解析体;401/403 触发唤醒;**记忆总闸:`openvikingCaptureAsync` 在调用方 goroutine 读到 seam 为 false 时不发请求、各计数不变**(G4 的离线回归钉,经包装函数断言);`-race` 下相关测试无竞态。
- 上云前处理:带属性的 context 块、闭合与未闭合的 options 围栏、附件清单;§5.4 脱敏表每条规则的应命中与不应命中各至少一例,含 JSON 形态与连字符头名;`redacted=N`。既有的 `TestOpenVikingCaptureContentSanitize` 随签名变更同步改。
- 所有权(托管态):只写 claude.json → `byo_surface=claude` 且三处都不动;存量设备形态(注册表平台形态 + claude 手工 key)→ claude 不动、注册表与 codex 照写;存量设备形态 + key 轮换 → 注册表跟随刷新、claude 不动;注册表外来条目(含 stdio 形态)→ BYO(registry)。
- 所有权(卡片自带态):claude 与期望相同 → 幂等且注册表照写;claude 用户自有 → 不动并置提示,注册表照写;卡片换 key → 注册表更新;卡片自带切回托管 → 注册表改写为平台入口;启停后标记丢失再切回托管 → BYO(registry),接管后恢复。
- 指纹与轮换:注册表与 claude 同 key → ours 并改写;key 轮换后 claude 更新。
- 清理:先 claude 后注册表;只删 `oursReg` 的注册表条目;只删归属成立的 claude 条目(①② 两路各一例);**不带 Authorization 头的用户条目(`TestOpenVikingDisableKeepsForeignClaudeEntry` 那种形态)在对照值为空时绝不被删**;其余保留并有日志;注册表条目缺失时 claude 条目保留;清除 `byo_surface`;清理出错时 `last_error` 非空、清理成功时清空。
- 归属标记与指纹:接线写入;PUT(编辑与启停两种路径)后 `managed_by` 被清零而 `claude_key_sha256` 保留既有值;claude 档 MCP 配置与 codex 托管块都不含这两个字段。
- 既有用例:`TestOpenVikingBYOForeignClaudeEntryKept` 本身是卡片自带态用例,断言与新语义一致,保留并补 `byo_surface` 断言;另加托管态用例。`TestOpenVikingEnabledByDefaultManagedSkips`、`TestOpenVikingManagedSkipsWhenEndpointUnset`、`TestOpenVikingCredentialDialsAgentServerNotAPIServer`(断言错误信息含被拨的 `agentserver.example.invalid`)、`TestOpenVikingManagedMintsViaCredentialEndpoint`(要求真拨通 httptest 铸 key 端点)四个 managed 用例现在不带凭据,改指两段式的新入口并**显式注入哑凭据**,凭据阶段的错误前缀断言不变。其余既有用例逐条过,行为不变则不动。
- exclude:`privacy_resolve` 在清单内。
- purge:基址回归钉;purge 成功后唤醒;分支既有 8 个测试保持通过。
- integrations:三条 Note 的出现与不出现,含原因为空时的兜底文案。

**PhoneServer vitest**:purge 在 Admin DELETE 接受后把行置为待重铸并换新一代 id(首代 → `-g2`,`-gN` → `-gN+1`,超长截断);Admin DELETE 404 同样置为待重铸;条件更新影响 0 行且行已是待重铸态时按幂等成功;**条件更新影响 0 行且期间已被重铸时返回 409、不按成功返回**;无存量行不变;标记失败时不返回成功;`openvikingPurgeRoutes.wire.test.ts` 的 mock db 与 7 个既有用例随行为变更同步。credential 路由:有行无 key → 对行上的新 id 铸 key 并写回;候选 id 被别的平台用户占用时推进一代(最多 5 次,仍冲突回落哈希后缀 slug)——该用例用真实 sqlite 驱动跑、先插入本行,钉住「本行不构成占用、他人行必被查到」;**写回是一次带条件的 UPDATE(WHERE 带读到的旧 id、SET 带最终 id),用如实执行 WHERE 的 mock 或真实 sqlite 驱动跑**;影响 0 行时重走、至多 3 次,超出返回 409;并发两例:期间被 purge 推进代数;同账号两台设备同时请求、后到者拿到先到者写回的 key、只铸一次。

**vitest(alianggate)**:卡片状态表每一行的渲染;「已暂停」徽标在各行的叠加;徽标条件;删除按钮在「关闭态但保存模式为自带」时仍可见;成对的「BYO 请自行管理」提示只在 `status.enabled && status.mode === 'byo'` 时出现,托管态与关闭态都不出现;保存调用带载荷且 apply 失败后仍刷新状态;`partial` 不弹红框;重试不带载荷;接管按钮的出现条件、表单未保存时禁用、二次确认;「记忆」卡选开启或关闭时调 apply 并 emit `applied`、选跟随默认不调;父组件收到 `applied` 后刷新 OpenViking 卡;旧 runtime(无 `wiring_state`)的渲染;`i18n.test.js` 的 zh / en 键集相等。

**装机验收**(站长 Mac,整包,时机由站长定;PhoneServer 先行部署)

1. 卡片由「未探测 / 未注册」变为绿「已接线」,日志有一条状态翻转的 Info。
2. 在仪表盘用 aliangcode 跑一轮对话 → 卡片「已沉淀 1 次」,服务端对应用户新增一条 mcp-store 会话。
3. 卡片切「关闭」保存 → 注册表条目与 `~/.claude.json` 条目消失(无需重启);切回「托管」→ 恢复。
4. 「记忆」卡选「关闭」→ OpenViking 卡随即显示「已暂停」;再跑一轮 → `capture_ok` 不增、服务端无新会话;选回「开启」→ 恢复。
5. 只让 OpenViking 入口不可达(例如临时把 `openviking.aliang.xin` 解析到黑洞地址;LLM 通道保持可用)→ 期间一轮对话 `capture_failed` 加一、卡片显示原因;恢复后下一轮重新受理。
6. 「删除云端记忆」→ 服务端原用户身份进入删除;随后再跑一轮对话 → capture 以新身份重新受理(`capture_ok` 加一),服务端出现新一代用户 id;**同账号另一台已升级到本版的设备**在其下一次 capture 后自动恢复。

## 9. 生效链与兼容

- Go 与前端改动随正常出包生效;站长 Mac 整包安装(前后端齐;安装期间全机代理、TUN、mesh 与 56432 入口中断 1–2 分钟)。
- **发布顺序**:PhoneServer 的 purge 改动先部署(当前线上的 purge 路由就是会打死账号的那版),agent 再出包。发布说明必须写明顺序。
- **顺序被违反时的恢复**:「新 agent + 旧 PhoneServer」窗口里点过删除的账号,key 会一直 401;但它不是不可恢复的——PhoneServer 升级之后,再点一次「删除云端记忆」即可(新路由把 Admin DELETE 的 404 也视为成功并置为待重铸),下一次自愈拿到新 key。
- **未升级的 agent**(同账号其它设备)在 purge 之后:capture 持续失败,直到下一次 boot、登录或 apply;其间若旧版跑过一次 ensure,会出现「注册表新 key、`~/.claude.json` 旧 key」,升级后按 §5.5 落到 `ok` 加提示态(claude 条目留提示),capture 正常。
- **混版兼容**:status 只增字段,旧前端忽略;apply 缺载荷回落旧行为;新前端对旧 runtime:状态卡显示「需升级 agent」,记忆开关 apply 的 404 只报错不阻断,接管按钮不会出现(旧 runtime 不返回 `byo_surface`)。

## 10. 风险与缓解

| 风险 | 缓解 |
|---|---|
| apply 载荷与已持久化配置不一致(保存失败后仍 apply) | 与 peer_mcp 现状一致:持久化失败由父页红显;apply 让 runtime 立即反映用户意图,重启后以持久化值为准 |
| 记忆开关 apply 与 OpenViking apply 几乎同时到达时,无锁的「读改换指针」有丢更新窗口 | 与 peer_mcp 现状一致;两个请求由用户在不同卡片触发,实际不相交;记为已知 |
| 脱敏误杀正常内容 | 仅高精度规则、词界、按段匹配名称、rune 计长;`redacted=N` 可观测;规则表驱动,易增删 |
| 指纹判定的保守面 | 注册表与 claude 条目相邻写入,指纹正常成立;claude 故障时注册表保持新 key、claude 侧落提示态,可见、可接管 |
| 自愈循环、apply、登录并发接线 | credential 在锁外;落盘段由既有注册表进程内锁串行;持锁后复核 OpenViking 配置段,过期的准备结果被丢弃;接线幂等 |
| 凭据端点长时间不可达、或设备未登录 | 最长 10 分钟一次尝试(周期 ticker 的唤醒在退避中被忽略,不归零);无凭据时不发请求;日志只在原因变化时打;不持锁等网络 |
| 自激重试 | 「未对齐唤醒」只由周期 ticker 发出;用真实拨测函数的回归用例 |
| claude.json 持续不可写 | capture 与 AliangCode 工具面照常(注册表是新 key);Claude Code 里该 server 用旧 key 失效;卡片琥珀提示,修好文件后点接管或等下一次自愈 |
| 「未产出」依赖上游文案 | 上游改文案会退化为「受理」;已知并写入 §5.4 |
| 上游异步删除与新身份重建的竞态 | 换新一代用户 id,不复用被删的 id;重建失败由退避重试覆盖 |
| 未升级设备在 purge 后的表现 | §9 如实写明;披露文案限定「已升级的设备」 |
| 存量条目的无标记兜底只认平台默认入口与目标端点 | 两处与 PhoneServer 的 `OPENVIKING_MCP_ENDPOINT` 一致(现值相同);一旦分叉,无标记的存量条目会落 BYO(registry)——可见,点一次接管即恢复 |
| `app/agentruntime/server.go`、`app/http/routes/routes.go` 有并行会话在途改动 | 在基于当前 master 的新 worktree 内实施;合并时只增路由行,冲突面小 |
| 记忆三态「跟随默认无法清除已落盘值」(既有行为) | 本批不改持久化语义;apply 对 `null` 不改内存,避免运行期与重启后不一致 |
| 两台手工接线过的设备身份切换、原手工 key 无处可寻 | 改写时打 Info;实施前只读核对并备份两个文件 |

## 11. 后续(不在本批)

- 其余 agentcore 开关(MCP 总闸、技能总闸、子 agent 等)重启才生效:建议另立小批做通用热生效。
- 上游任务状态回查,capture 重试与离线队列。
- pod 内 `/app/.openviking/ov.conf` 及 5 份备份含明文 VLM key、权限 644:运维项,需站长单独批准后处理。
- exclude 清单只作用于 agentcore;claude 与 codex 内核仍看得到 `privacy_resolve` 等工具,需要在 claude 载荷与 codex 托管块层面裁剪。
- 连接串口令等更多脱敏形态之外的凭据(如 `curl -u`)、注册表 URL 零校验:留给后续批次。
- 账号注销路径(`server/src/modules/user/`)不清除 `openviking_credentials` 与云端 OpenViking 身份:隐私缺口,另立。

## 附录:评审意见与处置

**第 1 轮**

| 评审意见 | 处置 |
|---|---|
| 状态表缺「已注册但接线部分失败」 | 新增 `wiring_state=partial` 与对应卡片行(§5.2、§5.6) |
| 所有权规则自相矛盾:URL 判定优先于指纹;托管转自带后自家条目被当成用户自建 | BYO 按卡片模式区分;注册表用归属标记判定(§5.5) |
| key 轮换后 claude 写失败,自家条目被永久判成 BYO | claude 归属增加「本进程最近一次写入的 key」;注册表与 claude 相邻写入(§5.1、§5.5) |
| 去掉了 `claudeEntryEqual` 幂等分支,卡片自带用户功能回退 | `sameClaude` 视为无冲突(§5.5) |
| 一刀切硬停让卡片自带用户注册表不写、换 key 不生效 | 卡片自带态注册表与 codex 跟随卡片真值(§5.5) |
| 「改用平台托管」不持久化会回弹、载荷硬编码托管、常见 BYO 态没有出口 | 改为「接管自带配置」:按当前已保存配置对齐三处,不携带配置段、无需再持久化;`enabled && byo_surface` 即显示(§5.5、§5.6) |
| 关闭态清理无条件删注册表条目,与 G5 相悖 | 只删 `oursReg` 的条目,其余保留并 Warn(§5.5) |
| 删除云端记忆会打死账号 | 新增 §5.8:PhoneServer purge 后置为待重铸并换新一代 id;设备侧自愈重接线;§9 补顺序被违反时的恢复步骤 |
| 记忆开关 apply 挂错 handler(core 本地应答,runtime 不变) | 挂 `AgentHandler`,经代理转发(§5.3、§6) |
| 既有用例 `TestOpenVikingBYOForeignClaudeEntryKept` 与新规则相反 | 第 2 轮核实:它是卡片自带态用例,与新语义一致 → 保留并补断言(§8) |
| G4 没有离线测试 | 加回归钉(§8) |
| apply 撞 core→runtime 12 秒代理超时;credential 持锁做 HTTP | credential 移出锁;拨测异步(§5.1、§5.3) |
| apply 被列为唤醒源会重复接线、瞬时失败翻红 | 唤醒去重;状态由现实推导(§5.1、§5.2) |
| 「Nothing was committed」不可见 | 新增 `capture_unproductive`、`capture_last_outcome` 与卡片提示 |
| i18n 键不全、旧键去留不明 | 键清单补全并列明退役键(§5.6) |
| 未闭合 options 围栏的复用写法有歧义 | 分别指明闭合与未闭合的识别方式(§5.4) |
| apply 抛错时跳过状态刷新,原因不显示 | 成败都刷新(§5.6) |
| 关闭态与 BYO 的日志文案、清理失败不可见 | 文案与卡片行补齐(§5.1、§5.6) |
| mode 校验歧义、空体是否 400 | 请求体分类表(§5.3) |
| purge 按钮按表单态显隐;integrations 现状描述不准;两条 Note 无测试 | 改按 `status.*`;更正描述;加测试(§5.6、§5.10、§8) |
| 循环不可测、日志无法断言 | ctx 驱动的循环本体 + 可注入依赖 + 日志判定纯函数(§5.1) |
| `bearer()` 取值细节;读已停用的注册表条目 | 头名不区分大小写整串比较;读原始条目(§5.5) |
| 脱敏规则:`sk-` 子串误伤、`tokenizer` 与「名称含 TOKEN」相抵触、长度口径、漏 URL 口令与 Basic | 规则表(§5.4) |
| 「重试」载荷来源;状态表取运行态还是表单态 | 重试不带载荷;一律取 `status.*`(§5.6) |
| 绿行 BYO 附注措辞不准 | 按 `byo_surface` 分别措辞 |
| 验收第 4 步因卡片不刷新必不过 | 跨卡刷新(§5.6) |
| 缺「探测中」态 | 补灰「探测中 / 连接不稳」行 |
| 唤醒源不足(capture 401/403、条目被从 MCP 页删) | 两处接入唤醒源(§5.1、§5.4) |
| 两台 Windows 设备身份切换不可追溯 | 接管时打 Info;实施前只读核对并备份(§5.5) |
| 混版时记忆开关弹原始 404、接管静默无效 | 旧 runtime 的状态卡与按钮行为明确(§5.6、§9) |
| 记忆总闸应走既有 seam | 改走 `agentCoreMemoryEnabledFn`(§5.4) |
| PhoneServer purge 的 env 前置 | 写入 §5.8 与验收前置 |
| 登录补跑的函数名、`SyncNow` 位置 | 更正为 `SyncNowWithUserContext`(§1、§5.1) |

**第 2 轮**

| 评审意见 | 处置 |
|---|---|
| `partial` 的字面定义把 BYO 提示态误收进去 | 定义收窄;BYO 命中而刻意不动的那处不计入(§5.1、§5.2) |
| 「注册表未对齐 × 最近一次尝试成功」无态可落 | 注册表未对齐恒不为 `ok` / `partial`:`byo_surface` 非空落 `byo`,否则落 `failed`(或 `idle`);tick 唤醒条件改为「未对齐」;目标端点取最近成功值(§3、§5.1、§5.2) |
| 去重规则参照点不明,可能吞掉之后的唤醒 | 以循环自己的上次尝试为参照,外来完成只被第一个看到它的唤醒消费一次;加活性用例(§5.1、§8) |
| codex 失败后是否继续写 claude 未写明,轮换遇 codex 失败会破坏指纹 | 落盘顺序改为注册表 → claude → codex;加断言(§5.1、§8) |
| §5.8 称拨测或工具调用 401 会唤醒,与唤醒源清单不符 | 删去不实表述;purge 唤醒列为第六个唤醒源;未升级设备的表现如实写明(§5.1、§5.8、§9) |
| 托管态 BYO(claude) 连 `oursReg` 的注册表也拒写,轮换与删除后自愈被堵死 | claude 冲突只拦 claude.json 一处;注册表与 codex 是否写由 `reg` 自身归属决定(§4、§5.5) |
| 记忆总闸在 detached goroutine 内读 seam,违反仓内竞态纪律 | 在起 goroutine 之前读 seam 存局部值传入(§5.4、§8) |
| `managed_by`:DTO 会接收客户端值、启停路径回传原始条目;claude 剥离点漏列 | PUT 一律清零;`agent_ai_claude_policy.go` 加剥离并列入文件清单(§5.5、§6) |
| 琥珀 BYO 行无主文案键;两枚旧灯文案键未退役;两个新字段无消费方 | 补 `openViking_stateByo`;退役清单补两键;`last_attempt_at` / `last_ok_at` / `memory_enabled` 在卡片上消费(§5.6) |
| `partial` 时 apply 返回码未写明 | `partial` / `byo` 返回 200,`failed` 返回 500(§5.3、§7) |
| 验收第 5 步断网时 LLM 先失败,跑不出来 | 改为只让 OpenViking 入口不可达(§8) |
| 新一代 id 未做占用检查;标记应为条件更新;驱动文件路径;wire 测试的 mock | 全部写入 §5.8、§6、§8 |
| 准备段读到的配置在落盘段可能过期 | 持锁后复核配置,被取代则放弃(§5.1) |
| 清理先删注册表后删 claude,指纹无从对照 | 改为先 claude 后注册表;注册表条目缺失的局限如实写明(§5.5) |
| `byo_surface` 的事件式措辞可能被实现成结尾清除 | 明写每次尝试从头重算(§5.2、§5.5) |
| 循环规则补三句:off 归等待、短间隔唤醒延后、去重后重读状态;唤醒应非阻塞;循环兜 recover;未登录设备的长退避 | 全部写入 §5.1 |
| capture 表补传输错误行;SSE 行措辞;「未产出」文案的口径 | 补行、改措辞、新增 `capture_last_outcome`(§5.2、§5.4、§5.6) |
| 注册表 BYO 判定要求 URL 非空,stdio 形态的外来条目会被覆写 | 改为「非 `oursReg` 即 BYO」(§5.5) |
| 脱敏不覆盖 JSON 形态与连字符头名;只替换值段;规则顺序;后谓词实现 | 全部写入 §5.4 |
| `{"openviking": {}}` 的归类未写明 | 归入旧行为(§5.3) |
| 验收第 6 步对未升级设备不成立;披露文案需限定 | 限定「已升级的设备」;§9 写明旧版表现(§2、§5.7、§8、§9) |
| 既有 managed 用例直接调 `ensureOpenVikingLocked`,两段式后须改指新入口;回滚后的 codex 重算须用不取锁的入口 | 写入 §5.1、§8(第 3 轮起不再回滚) |
| 在 MCP 页停用平台条目会被自愈恢复 | 如实声明,恢复时打 Warn,并指向 OpenViking 卡(§5.1) |
| exclude 只作用于 agentcore | 写入 §5.9 与 §11 |
| 账号注销不清 OpenViking 身份 | 列入 §11 |

**第 3 轮**(修订处未经第 4 轮评审)

| 评审意见 | 处置 |
|---|---|
| 自愈循环自激:尝试后的拨测发现未对齐 → 唤醒 → 立即重试,退避永不前进 | 「未对齐唤醒」只由 10 分钟周期 ticker 发出;尝试后的拨测与 apply 后的异步拨测只更新状态;加用真实拨测函数的回归用例(§4、§5.1、§5.3、§8、§10) |
| 「无凭据快速失败」会打挂四个不带凭据的 managed 用例,且结果取决于机器是否登录过 | 凭据来源做成尝试函数的可注入依赖;这四个用例显式注入哑凭据;快速失败的错误沿用现有前缀(§5.1、§8) |
| `last_ok_at` 在 claude 提示态下自相矛盾 | 只有限定为结果 `byo` 时不更新;claude 提示态的结果是 `ok`,照常更新(§5.2、§5.5) |
| 暂停行缺 i18n 键 | 补 `openViking_memorySwitchOffNote` 与 `openViking_pausedBadge`(§5.6) |
| 用指针比较判「被取代」会被记忆开关 apply 等无关的配置交换误伤 | 改为只深比较 OpenViking 配置段;被取代与去重跳过同款处理(§5.1) |
| 延后执行的唤醒应再判一次去重;`agentHome()` 为空的结果未定;recover 应包住整轮 | 全部写入 §5.1 |
| claude.json 写失败即回滚注册表会让 capture 停在旧 key,比现状还差 | **取消回滚**:注册表保持新 key,claude 侧落提示态;归属判定增加「本进程最近一次写入的 key」(§4、§5.1、§5.5、§7、§10) |
| BYO(registry) 态下 capture 仍发往用户手写的条目,与「未接管」相悖 | capture 只使用本平台接线的条目(§5.4、§8) |
| 上游错误文本为空时无兜底;SSE 抽出的响应没过 error 与 isError 两行 | 补固定文案;SSE 行改按五行判定(§5.4) |
| `oursReg` 的无标记兜底只认编译期常量,服务端改签发端点后存量条目会被判成外来 | 同时接受「等于目标端点」;分叉风险写入 §10(§5.5) |
| 启停清零标记后再切回托管会落 BYO(registry) | 写进推演清单,可见、一键接管(§5.5) |
| 删除按钮的显隐条件与 Go 侧闸不一致 | 仅当 `status.enabled && status.mode === 'byo'` 时隐藏(§5.6) |
| 条件更新影响 0 行;WHERE 应同时带 `platform_user_id`;占用命中的动作;`Store` 类型自动派生;只有缺 ROOT_KEY 才 503 | 全部写入 §5.8 |
| 载荷与 `take_over` 同时出现未定义 | 先同步再接管(§5.3) |
| 两个 apply 并发的丢更新窗口 | 记入 §10 |
| 「已暂停」只在绿行可见 | 改为独立徽标,多行叠加(§5.6) |
| 三个字段无消费方 | 沉淀统计显示失败与未产出次数;`memory_enabled` 用于暂停徽标(§5.6) |
| 发布顺序被违反时并非「永久 401」 | §9 补恢复步骤,改掉「永久」措辞 |
| 计划按可独立验证的任务组切分,PhoneServer 排前 | 交实施计划处理 |

**定向核查(针对第 3 轮之后的修订)**

| 核查意见 | 处置 |
|---|---|
| claude 归属的补丁「本进程最近一次写入的 key」在它声称覆盖的场景里不成立:稳态下进程从不改写 claude.json,记录恒为空;换 key 加一次写失败就把自家条目永久判成外来,重启也救不回 | 指纹落进注册表条目(`claude_key_sha256`),跨重启成立;写注册表不推进、claude 写成功后推进;① 覆盖推进前的窗口(§4、§5.5、§8) |
| 所有权判定阶段读不到 claude.json、且 `reg` 不是本平台的时,规则会先写注册表——静默接管「只在 claude.json 自建」的用户 | 此时不写任何文件、记失败;「不回滚、记部分完成」只适用于注册表已写之后的 claude 写失败(§5.1) |
| 周期 ticker 的唤醒也归零退避,持续失败的设备稳态变成每 10 分钟约 5 次,10 分钟档永远走不到 | 唤醒分两类:外部唤醒归零;ticker 唤醒只在等待态触发尝试,退避中忽略(§5.1、§10) |
| 关闭态清理的指纹对照没带「非空」条件:不带 Authorization 头的用户条目会被 `"" == ""` 误删 | 两个子句都加非空条件(§5.5、§8) |
| 已升级但「记忆」关闭或没有对话的设备,purge 后不会自动恢复 | 周期 ticker 增加低频凭据复核(距 `last_ok_at` 超过 24 小时);G6、披露文案与 §5.8 如实写明三条恢复路径(§2、§5.1、§5.7、§5.8) |
| `take_over` 配未启用载荷:先同步内存再 400,留下半应用状态 | 未启用判定放在同步之前,400 时不动内存(§5.3、§8) |
| 删除按钮的成对提示「BYO 请自行管理」没跟着改条件 | 与按钮互斥、共用同一条件(§5.6、§8) |
| capture 只认本平台条目后,§3 的沉淀定义、两个 capture 用例的夹具没跟上 | §3 改写;夹具补 `ManagedBy`(§3、§8) |
| 「命中算已对齐」与「注册表是否对齐按 §3 判定」冲突 | 改为「命中不算失败」,对齐与否独立判定(§5.5) |
| `last_error` 在结果 `off` 时没清空,关闭并清理成功后卡片仍红 | `ok` 与 `off` 都清空(§5.2、§8) |
| 「已暂停」徽标文案同义反复、键对不上 | 定为徽标「已暂停」+「「记忆」总开关已关闭」两个键;注明 `capture_paused_by_memory` 的定义(§5.6) |
| PhoneServer:占用检查被写进 purge 的用例;条件更新 0 行且期间已被重铸时结果未定 | 用例归位到 credential 路由;已被重铸时返回 409、不按成功返回(§5.8、§8) |

**第二轮定向核查(针对上一轮修订)**

| 核查意见 | 处置 |
|---|---|
| 「读不到 claude.json 就不写任何文件」没有限定模式:与卡片自带态「无条件写」、接管冲突,还把 BYO(registry) 态从琥珀变成了红且无出口 | 限定为「托管模式、非接管、且 `reg` 不存在」;外来条目照记 `byo`;卡片自带与接管照写注册表(§5.1、§7、§8) |
| 指纹只补空、不纠旧:第二次小写失败留下陈旧指纹,下一次换 key 再遇写失败又判成外来 | 改为一条对齐规则——只要确认 claude 条目属于本平台,写注册表时就把指纹对齐(缺失或不等都写);推进失败记部分完成,下次尝试补正(§5.5、§7、§8) |
| 两类唤醒共用一个容量 1 的槽:外部唤醒可能被先到的 ticker 唤醒挤掉;延后执行的唤醒不重判类别 | 唤醒带类别,外部可顶替 ticker、反之丢弃;延后执行前重判类别与状态;`last_ok_at` 为空不触发低频复核(§5.1、§8) |
| credential 路由的写回是无条件 upsert,会把并发 purge 刚推进的代数写回去 | 写回带条件,影响 0 行则丢弃本次铸的 key 并重走(§5.8、§8) |
| §7、`last_error` 清空口径、恢复路径的措辞、「被取代」后由 ticker 补回的旧说法与正文不一致 | 逐处对齐(§5.1、§5.2、§5.8、§7、§8) |

**第三轮定向核查(针对上一轮修订)**

| 核查意见 | 处置 |
|---|---|
| PhoneServer 条件写回的 WHERE 取了「铸 key 时的 id」(内存里推进过的值),永远匹配不到行,会无限重走 | WHERE 取本次读到的行上的 id,SET 带最终 id,一次 UPDATE 完成;0 行的成因补上「并发请求先到者已写回」,重走重新进入主流程且至多 3 次(§5.8、§8) |
| 「读不到 claude.json」的分支矩阵缺「托管、`reg` 是本平台」这一格(存量设备最常走到);第二分支没限定托管模式 | 写成完整的模式 × `reg` 矩阵;§7、§8 同步补格与用例(§5.1、§7、§8) |
| 归属未确认而注册表仍要写时,指纹带什么没说——整条替换的写入口会把它清空 | 保留 `reg` 既有条目上的指纹现值;推进条件扩成「每次成功写入 claude 条目之后」(§5.5、§8) |
| `partial` / `failed` 的定义没跟上新增的落点 | 定义改写(§5.1) |
| 恢复路径把「未对齐」错归到「等 boot / 登录 / apply」 | 未对齐归周期 ticker 条件 ①,退避中归退避重试;G6 与披露文案补「未启用的除外」(§2、§5.7、§5.8) |

**收尾核查(三份评审全部通过;以下为顺带采纳的非阻断建议)**

| 核查意见 | 处置 |
|---|---|
| `failed` 的定义:第二个落点没带「托管、非接管」限定;漏了「写注册表失败」;「此时没有文件被改动」对清理出错不成立 | 定义改写并分清三种情形(§5.1、§7) |
| 恢复路径实际是四条;「未升级的设备只有最后一条」指代错位;G6 与披露文案的例外漏了「未接管」 | 逐处对齐(§2、§5.7、§5.8) |
| PhoneServer 占用检查不比较 `platform_user_id`,会把本行自己当成占用或漏判他人 | 谓词写明「`ov_user_id` = 候选 且 `platform_user_id` ≠ 本用户」;每个候选都查;用例用真实 sqlite 驱动(§5.8、§8) |
| 接管撞上 claude.json 不可读时,后续重试会静默撤销接管在 claude 侧的效果 | 如实写明:结果部分完成,需再点一次接管(§5.5、§7) |
| 指纹陈旧期间 claude.json 又不可读、且其间再换 key 的复合故障 | 列为已知局限,出口是接管(§5.5) |
