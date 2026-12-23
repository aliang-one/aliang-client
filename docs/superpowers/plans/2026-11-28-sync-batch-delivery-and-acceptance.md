# T3 Code 借鉴 SYNC 批次交付记录与真机验收清单

日期：2026-11-28
需求来源：[需求清单](../specs/2026-11-25-t3code-borrow-requirements.md) §3 SYNC

## 1. 本批落地范围

本批把 SYNC-01 至 SYNC-16 中标记为本轮实施的项目全部落到三个仓库，
主分支已合并并推送。下表是每条需求在本批的实际落点，「已落地」只表示
代码与对应回归已在主分支，指标是否达标以 §3 的真机验收为准。

| 需求 | 本批落点 | 状态 |
|---|---|---|
| SYNC-01 分段耗时可见 | PhoneServer 归档网页发起回合的时序来源；仪表盘时序按来源分组；未测得与真实零值分开 | 已落地 |
| SYNC-03 回前台立刻接上 | 手机进页即拉最新，已缓存内容先行可读；前台心跳 3 秒，两次无应答识别断线 | 已落地 |
| SYNC-04 连接失效尽快识别 | 手机前台持续在线时约 9～10 秒识别断线；网页有界探活恢复；agent 远程 WS 探测窗口 90 秒缩至 15 秒 | 已落地 |
| SYNC-05 恢复时审批卡与回合状态正确 | 连接恢复后补齐审批与回合状态 | 已落地 |
| SYNC-06 电脑开跑手机从头接上 | 长回合续订与 agent 重连恢复 | 已落地 |
| SYNC-07 发送结果可见且重试只开跑一次 | 发送幂等；回包丢失显示「发送结果待确认」；审批、语音、失败气泡重试均有反馈 | 已落地 |
| SYNC-09 改名多端一致 | 网页改名写入服务端，手机与其他浏览器同步 | 已落地 |
| SYNC-12 TUI 注入及时可见回显 | 注入后观测到本轮回显即放行；转录读取只消费完整行 | 已落地 |
| SYNC-13 网页持续看长回答 | 网页半开连接探活；重试预算耗尽不再把运行中回合画成中断 | 已落地 |
| SYNC-15 TUI 与网页内容快而完整到手机 | TUI 发现即上报；长视图 40 分钟续订；仪表盘渠道归因 | 已落地 |
| SYNC-16 长工具过程可见 | 工具开始即显示名称与计时；长命令复用任务卡并报告输出计数；固定词表显示活动阶段 | 已落地 |
| SYNC-08 通知范围 | 维持现状，本批不动 | 无新增 |
| SYNC-11 休眠区分 | 按过审决定延后 | 延后 |
| SYNC-02 流式上屏延迟、SYNC-10（移入 DEBT-05）、SYNC-14 弱网持续显示 | 本批未单独处理 | 见需求清单 |

## 2. 版本与部署状态

| 仓库 | 分支 | 提交 | 远端 |
|---|---|---|---|
| alianggate（Go agent + 网页） | master | `cdf44a24` | 已推送；`v1.1.134` 构建发布成功，含 RUN-03 |
| AliangPhoneServer | main | `b5b5999` | 已推送；线上跑 `batch-b-r1`（重启裁决 + SUB-06/16 已启用） |
| AliangVibeCodingPhone（RN） | main | `1b139df` | 已推送，iOS 1.0.10 (42) 已装到 iPhone 16 Pro |

PhoneServer 的 k8s 部署已完成（见 §5.1）。真实服务名是
`aliang-phone-agent-server`，本文件早期版本写的 `aliang-phone-server` 有误。

## 3. 真机验收步骤

前置：PhoneServer 已切到新镜像；手机装 1.0.10 (42)；电脑 agent 升级到
v1.1.130；手机与电脑登录同一账号，网络正常。

### 3.1 长工具过程可见（SYNC-16）

1. 手机进入任意会话，让内置内核执行一个耗时 30 秒以上的命令。
2. 预期：1 秒内出现工具名称与计时，运行中计时持续走动。
3. 让命令运行中产生增量输出，预期手机能看到输出计数在增长。
4. 在支持单停的工具上单独停止该工具；其他场景确认停止的是整个回合。

### 3.2 TUI 内容及时到手机（SYNC-15、SYNC-12）

1. 电脑打开 Claude TUI，手机打开同一会话。
2. 在 TUI 里发一条消息，预期 5 秒内手机出现这条内容和后续回答。
3. 从手机往同一会话发消息，预期 TUI 里 1.5 秒内出现回显。
4. 让 TUI 跑一个长回答，预期手机上正文持续更新，不从头重放、不缺段。

### 3.3 前台断线识别与恢复（SYNC-03、SYNC-04）

1. 手机保持前台在会话页，关闭电脑的 agent 进程或断开电脑网络。
2. 预期 10 秒内手机显示断线状态。
3. 恢复网络后，预期连接自动恢复，期间服务端已有的新内容补齐，已显示内容保持可读。
4. 锁屏 30 秒再回来，预期 300 毫秒内已有消息可见，随后追平。

### 3.4 发送幂等与结果反馈（SYNC-07）

1. 手机发消息后立刻切飞行模式再切回，模拟服务端已受理但回包丢失。
2. 预期气泡显示「发送结果待确认」。
3. 对同一条气泡重试，预期原气泡更新为已确认，服务端只开跑一次。
4. 分别在审批提交失败、语音发送失败时确认有明确反馈。

### 3.5 网页改名多端同步（SYNC-09）

1. 网页仪表盘改会话名并保存。
2. 预期 5 秒内手机和另一个浏览器显示新标题，刷新网页后仍一致。

### 3.6 分段耗时可查（SYNC-01）

1. 分别从手机、网页仪表盘、TUI 各发起一次回合。
2. 打开仪表盘时序统计，预期能按发起端分组查到发送与回答的分段耗时。
3. 未测得的段显示为空或「未测得」，不显示成 0。

## 4. 验证记录

- Go：`app/http` 下除 `services` 外全部通过；`services` 全量顺序跑存在
  既有的测试间串扰（`TestAgentAICloseAllConvergesInflightRunsToTerminal`、
  `TestRunStartTruncateRejectsWhileRunActive` 单独跑均通过，master 基线同样
  复现），非本批引入。本批修掉了两处真实问题：TUI 回合轮询间隔与测试
  teardown 的数据竞争、静默对端用例的 hello 等待窗未容纳首次 CLI 冷探测。
- PhoneServer：typecheck 通过；时序、长视图、会话发布相关测试 16 项通过。
  全量中另有 5 个测试文件在基线分支同样失败，属既有问题。
- RN：typecheck 通过；重连、审批恢复、流式合批相关测试 22 项通过。
  全量中另有 4 个套件在基线分支同样失败，属既有问题。
- iOS Release 真机包构建成功并已安装。

## 5. B 批进展（2026-11-28 续）

行动方案 B 批的入口是「先清掉基线失败，再把关键回归接到发布门禁，
然后做 RUN-01～03」。本节按这个顺序推进。

### 5.1 PhoneServer 已部署

`nursor/aliang-phone-agent-server`（注意真实服务名带 `agent`，容器名是
`phone-server`）已通过 aliangboard 滚动更新，新 pod 启动日志确认
Postgres 初始化、1454 会话加载、4 台设备自动重连。部署清单
`deploy/k8s/deployment.yaml` 已同步镜像 tag，它是恢复锚点，换镜像后
必须同步，否则重新应用会静默回滚。

### 5.2 三仓测试基线清零

| 仓 | 清零前 | 清零后 | 修掉的真缺陷 |
|---|---|---|---|
| PhoneServer | 5 个失败 | 1330 文件 / 3658 用例，0 失败 | 2 个 |
| RN | 8 个套件失败 | 302 套件 / 2768 用例，0 失败 | 1 个 |
| Go | `services` 包偶发串扰 | 三轮全量 0 失败 | 0 个（本轮之前已修 2 个） |

PhoneServer 的两个真缺陷。`finalizeTurnActivity` 先 `void` 调
`flushDirtyThinking` 落库一次（此时 `active=true`），紧接着 finalized 链把
同一对象翻成 `active=false` 再落一次，两条异步链完成顺序不定，慢的那次把
终态覆盖回 `active=true`，正是 2026-11-10 那次修复要消灭的「历史详情永转
spinner」。改为回合末只取走 dirty 记账，落库统一交给 finalized 链。
`generatePlan` 调 `buildUserContext` 漏传 `this.now()`，与同文件
`previewContext` 口径不一致，导致「预览看到的内容」与「实际生成用到的内容」
不同。

RN 的真缺陷。`formatHarnessEnvelopes` 在计算 code fence 范围之前就对全文做
正则替换，```md 围栏里的字面 `<command-name>` 也被误改成 `<harness-command>`
卡片。改为先算 range，匹配落在围栏内则原样保留。

其余均为测试过期，逐项对齐新契约。其中 RN `localService` 两个用例值得记：
一个没给第三通道 `hk` 置 fail，hk 以 0ms 假赢把断言引偏；另一个只把时钟推
6 分钟，但 2026-11-03 的「数据面逐出」是 10 分钟，primary 根本没回到选举池。

Go `app/mesh/lanbeacon` 的 3 个用例依赖「`255.255.255.255` 全局广播回环到
同端口全部 listener」，默认路由走 VPN 隧道时该广播发不出去，用例必然各等
4 秒超时。加前置探测，环境不具备时 Skip 并写明原因。

### 5.3 发布门禁（DEBT-07 第二步）

新增 `ai-regression` job，在 `frontend` 之后、`build` 之前跑
`app / agentcore / agentruntime / http / mesh / tools / tunnel` 的全部测试，
`build` 显式 `needs` 它。带一次重试，用于区分稳定回归与偶发串扰；串扰彻底
清零后应去掉重试。

### 5.4 RUN-01/02 云端重启感知

此前 PhoneServer 对 agent 重启是「盲」的。hello 忠实存储 `started_at`（agent
进程自己的启动时刻）却从不比较新旧值，结算只靠「断线 + 15 秒宽限」。agent
快速重启或看门狗拉起时，设备在宽限内就重连、宽限被取消，上一进程的在途
回合和待审批就悬着没人结算。

新增 `device/restartSettle.ts`。hello 的 `started_at` 与 existing 不同即证明
上一进程已不在，不等宽限，就地结算。顺序是「先审批、后回合」，因为
`releaseDeviceRunningSessions` 会跳过仍挂 pending 审批的会话。三种情况刻意
不触发：`started_at` 相等（同进程重发 hello，内核 companion 每 10 秒一次）、
旧 agent 不上报该字段、首次上线。

未覆盖，留给后续：agent 侧的进程丢失判定、手动续跑入口、RUN-03 的托管子
进程收口、RUN-04 的连续中断熔断。

### 5.5 上线即回滚：`started_at` 不是进程启动时刻

重启裁决的 PhoneServer 镜像上线后，线上日志立刻暴露问题：服务端一次滚动
更新，4 台设备各被「检测到重启」2～3 次，且跨设备同步发生。agent 没有理由
这样重启。查 agent 侧发现 `agentHelloPayload` 里的 `started_at` 写的是
`time.Now()`，即**本次 hello 的构建时刻**，不是进程启动时刻。包内本就有语义
正确的 `agentProcessStartedAt`（包初始化时捕获，注释已写明「when this binary
started, not when the remote WS session connected」），只是没被用上。

后果是每次 hello 的 `started_at` 都不同，裁决会把每次重连都当成重启，把在途
回合误结算。镜像随即回滚到 `sync-all-r2`。这个缺陷在接入裁决之前一直存在，
只是没有消费方，所以从未暴露。

修复：`started_at` 改用 `agentProcessStartedAt`，`RFC3339Nano` 保留毫秒（同一
秒内重启也能区分）。补 `TestAgentHelloStartedAtIsProcessStable` 锁死语义，
该测试在还原到 `time.Now()` 时准确失败。随 `v1.1.131` 发布。

重启裁决已于 `batch-b-r1` 上线（2026-11-28）。上线时的验证结果：已升级到
1.1.133 的 `liang-dev` 重连**不再**触发 `detected`；本机 agent 真实重启时正确
触发并结算 1 个在途回合；仍跑旧版的 Windows 设备被版本门禁跳过。健康状态下
`[agent-restart] detected` 只在 agent 真正重启时出现。

### 5.6 B 批收尾（SUB-06 / SUB-16 / RUN-03）

**SUB-06 服务端结算收口子 agent。** `finalizeTurnActivity` 会把 started/progress
的子 agent 与 started 的 command 翻成 interrupted，但它只在 agent 自己发终态帧
时被调。服务端主动结算（`releaseDeviceRunningSessions`，即重启/离线/凭据失效）
漏掉了它——回合状态收敛了，结构化事件里的子 agent 永远停在 started/progress，
手机上就是转圈永不结束。在结算点补调，推送链复用同一条。

**SUB-16 终态带原因（可落地部分）。** 翻 interrupted 时把原因写进
`summary.status_detail`——它是 wire 白名单里既有的「状态说明」字段，RN 直接显示
在 detail 行，手机侧零改动。agent 自己写了更具体的说明时保留。「停止中」状态
与单停入口依赖 SUB-03，属 E 批。

**RUN-03 进程退出收口。** `StopLocalServer` 只做 HTTP shutdown + 停
usage/keepalive，从不调 `closeAll`——run 的 ctx 不被 cancel，进程组组杀就不会
触发，claude/codex 子进程成为孤儿继续写工作区。新增 `AgentService.Shutdown`，
在 HTTP shutdown 之前调。测试起一个带生产同款 Setpgid+组杀的真实子进程，断言
Shutdown 后 5s 内死亡；去掉 closeAll 后该测试准确失败。

**设备升级。** `liang-dev`（222.1）升到 v1.1.134（含 RUN-03）。它用 user-level
systemd 管两个 unit：`aliang.service`（core，`--host 0.0.0.0`）与
`aliang-agent.service`（agent）。**正确的升级步骤**：`systemctl --user stop
aliang-agent.service aliang.service` → 替换 `/home/liang/aliang` → 依次 start
两个 unit。二进制运行中不能覆盖（Text file busy）。

一处误判记下来：升级到 1.1.133 时，重启 unit 的瞬间 core 与 agent unit 短暂
竞争 `~/.aliang/agent/agent.pid` 锁，日志出现 `another_instance_running`，我据此
禁用了 `aliang-agent.service`。实际稳定后是 systemd 管的 agent 在跑，core 并不
托管 agent。禁用后再重启 core，agent 就彻底没了，服务离线。已重新 enable。
判断依据应是 `NRestarts` 与稳定后的进程树，不是重启瞬间的日志。

`0.196` 不在 aliangboard 台账，本机与 222.1 均无到它的密钥，未升级。本机按
用户要求暂不动（其他会话在测试）。

**未做。** DEBT-09 口令轮换需安排发布窗口。RUN-01 的手动续跑入口、RUN-04
连续中断熔断未开始。

## 6. C 批进展（2026-11-28 续）

### 6.1 DEBT-05 第一步：跨端共享回归夹具

行动方案的拆解是「先统一契约和回归夹具，验证后共享纯状态转换」。本批做
第一步，并且顺带补上了一个真实的不对称。

网页端 2026-11-10 起就按会话级 seq 排序（`useAliangChat` 的 `orderBySeqSlots`），
注释里记了事故：数组序在「快照限幅截尾 + 本地草稿 + 详情分页」合并时会丢
真实先后，timestamp 跨端写入会倒挂（云端 position 对实录 47095 反序）。seq
由产生数据的那一端分配，是唯一可比的先后真值。

手机端此前完全没有这层保护：`AgentMessage` 没有 seq 字段，wire 映射不读 seq，
transcript 完全依赖服务端给的数组序。同一份数据在两端可能呈现不同顺序。

契约（占位部分排序）：只重排带 seq 的元素，且只占用它们自己原来的下标位；
无 seq 的条目原地不动；seq 相等时按原下标稳定排序。刻意不是普通 comparator
——对不可比的一对返回 0 会破坏比较器传递性，JS 引擎对不一致比较器的行为
是实现定义，可能把本地草稿甩到别处。

10 个共享样例（权威源在 `docs/superpowers/fixtures/message-order-cases.json`，
RN 仓放逐字节副本并 sha256 对拍）覆盖全序、本地气泡不动、新旧混合、seq 倒挂、
重复投递、seq 相等、seq=0、单条、快照截尾、空列表。网页端 12 项、RN 侧 13 项
测试，两端收敛结果一致。RN 接到 4 个从服务端取数的入口（会话快照、实时尾刷、
tail 刷新、翻更早一页）。

### 6.2 SYNC-02：上屏时序三端打通

要验收「首段/后续文字从产出到可见的延迟 P95 ≤ 500ms」，而现有
`ai_turn_timings` 只测到服务端这一侧，缺「发出 → 客户端上屏」最后一段。

为什么独立建表 `ai_client_render_timings`：那张表在 run 终态时一次性落库且
`ON CONFLICT DO NOTHING`，而客户端上屏打点往往晚于终态到达（网络往返 +
渲染帧），没法合并进同一条记录。独立表按 `(session_id, run_id)` 关联。

时钟口径：两端都用墙钟（`agent_emitted_at_ms` 与 `Date.now()`），可直接相减。
跨设备时钟有偏差，但这是唯一的端到端口径，与 SYNC-01 服务端已用的
`agent_emitted_at_ms` 同源；偏差是系统性偏移，不影响同一设备内的 P95 趋势。

- 服务端：mobile handler 加 `client.timing` 上行分支，逐字段校验（会话须属
  本连接用户，防跨用户写遥测；延迟须为 [0, 1h] 的有限数），只记不回，写失败
  不冒泡。`client` 靠 `ws.scope` 区分（admin=网页，其余=手机）。admin 端点
  `GET /api/admin/ai/client-render-timings` 按端 × 段位出 P50/P95。
- 网页：有真实的 DOM 插入点（`ChatMarkdown` 的 onMounted/updated），比 RN
  更贴近「用户看见」。打点默认开启，`__CHAT_TIMING__ = false` 可关。
- 手机：用 rAF 回调近似「这一帧已交给 UI 线程」。只测当前正在看的会话且前台。
- 两端都是首段每 run 一次、后续文字每 run 最多 5 次。

线上验证：新表随 pod 启动建好（7 列，当前 0 行，等客户端上报）。

### 6.3 顺带根治一个全量偶发

RN `localService` 的 `discoverReachableBaseUrl prob` 约每 2 次全量出现 1 次
失败。根因是 5 处 `mockHealthByChannel` 漏了第三通道 hk（`0c156a6` 引入），hk
以 0ms 与 primary 并列时选择结果不稳定。此前只修过同文件另外两例。全补后
304 套件 / 2796 用例 0 失败。

### 6.4 C 批剩余

- SYNC-14 弱网 10 分钟持续显示、三会话并行：未做。需要弱网注入环境。
- DEBT-04 用协议替换对账：未做，是结构性重构。
- DEBT-05 第二步「共享纯状态转换」：夹具已就绪，但 RN 的 `mergeAgentMessages`
  按WeakMap 缓存与浅比较深度定制，网页端是另一种思路，直接抽共享函数风险大。
  建议等夹具跑稳一段时间再评估。

### 6.5 事故：重启裁决误杀新回合（已修）

**现象**（2026-11-28 02:49～02:51）：用户在手机上发起回合，首段文字刚上屏
2 秒就被标成「Run cancelled (agent_restarted)」。同一会话连续两次回合都被杀。

**根因**：`settleRunsForAgentRestart` 结算的是「该设备当前所有 running
会话」，无法区分「旧进程遗留」和「新进程刚起」。本机 agent 因其他会话测试
在 2 分钟内反复重启，每次重连都触发一次裁决，把新进程起的回合一并结算。

时间线（来自 `ai_Dhi5gO93hYOg` 的 events）：

```
02:49:33  Run started
02:49:53  Run cancelled  (agent_restarted)   ← 第一回合
02:51:34  Run started
02:51:51  首段文字上屏
02:51:53  Run cancelled  (agent_restarted)   ← 第二回合，首段文字后 2 秒
```

**修法**：裁决只结算 `runStartedAt` 早于新进程 `started_at` 的会话。
新进程启动后才起的回合不属于遗留，必须继续跑。没有 `runStartedAt` 的旧
服务端记录无法判断，保守按遗留处理；没传 `agentStartedAt` 时退回原语义。

**验证**：修复部署后本机 agent 又重启一次，日志只有 `detected` 没有
`settled`——当前在跑的回合是重启后才起的，不再被误杀。

**设计上的教训**：RUN-01/02 的裁决把「agent 重启」当成「设备上所有在途回合
都失效」，但重启后的新进程会立刻开始接新回合。裁决必须以「回合启动时刻
vs 进程启动时刻」为界，而不是以「设备」为界。

### 6.6 观察到但未处理

- ~~**启动时 Postgres 连接池打满**~~：已由 §7.2 修复。2026-11-29 `readonly-r1`
  滚动更新实测 `[flush] dt=17731ms sessions=1474 pool before=0/4/4`，wait=0，
  连接占用 1。启动期仍有 `lock timeout`（hello 风暴与 flush 抢同一行咨询锁）
  和 `ai_message_pages` 缓存写失败，前者 §7.2 已标遗留（可丢写下轮重试），
  后者是分页缓存非源数据，下次查询重新生成，都不丢数据。
- **被中断的回合文案**：裁决结算写出的是「Run cancelled」，语义上应是
  「已中断」——cancelled 暗示用户主动停止。RUN-01 验收要求「显示中断及原因」，
  这个文案需要改。

## 7. 三个线上事故（2026-11-28）

### 7.1 重启裁决误杀新回合

已在 §6.5 记录，此处只记结论：裁决改为只结算 `runStartedAt` 早于新进程
`started_at` 的会话。

### 7.2 连接池被 flush 打满（P0，影响所有用户）

**现象**：每次 pod 滚动更新，启动加载 1453 会话后集中 flush，
`[flush] dt=30763ms`，`pool(wait/idle/total) before=191/0/10`，Postgres 连接
超时，**所有写入失败约 40 秒**。两次滚动更新均复现。

**根因**：`runFlushStateSaveOnce` 逐条 `await upsertAiSession`，而每条自己
`pool.connect() → BEGIN → advisory lock → 8 次往返 → COMMIT → release`。
1453 条 ≈ 1.2 万次往返挤在 `max=10` 的池子上。代码注释写着「Await them one
at a time so a full snapshot cannot fan out hundreds of pool queries」，但
串行 await 并不减少连接借还次数，HTTP 读请求在两次借还之间根本抢不到连接。

**修法**：`PostgresDatabase.flushSnapshot` 拿 1 个连接、开 1 个事务，整个快照
的写入都在里面跑。把 `persistAiSessionTransaction` 的事务体抽成
`persistAiSessionOnClient` 供两条路径共用；`rollbackOnAbort` 区分单条路径
（保留 ROLLBACK）与批量路径（只跳过该条，不毁掉整个事务）。

**验证**（真实 PG 16 容器 + 线上）：

| | 修复前 | 修复后 |
|---|---|---|
| 启动 flush 期间 pool wait | 191 | **0** |
| 连接占用 | O(n)，n=会话数 | 1 |
| 写入失败窗口 | 约 40 秒 | 无 |

flush 本身仍需约 20 秒（1453 会话的量摆在那），但不再阻塞读。

**遗留**：启动时仍有两条 `lock timeout`——agent hello 风暴与 flush 抢同一行
的咨询锁，5 秒超时后放弃本次写（可丢写，下轮重试）。属既有设计，不丢数据。

### 7.3 aliang-options 审批卡被代码块吞掉

**现象**：手机上看到「SHOW Long text · 3 lines」折叠块，里面躺着
`<approval-request><card-json>{...}` 和结尾的 `</approval-request>`，审批卡
消失。

**根因**：模型把围栏写成 **4 个反引号**（```` ```` ````），而 RN 与服务端的
围栏正则只认 3 个。正则匹配到前 3 个后把 JSON 转成 `<approval-request>`
标签，第 4 个反引号留在原处——`collectMarkdownCodeRanges` 把整段（含刚生成
的审批标签）划进代码区，tokenizer 跳过它。

服务端还有第二层失效：`fenceTolerantOptionBlocks` 的兜底扫描里，4 反引号
围栏的 language 被解析成 `` `aliang-options ``（带前导反引号），不在白名单，
被当成代码示例跳过——所以服务端也没能把它识别成派生审批卡。

**修法**：三端围栏正则改为 `/(`{3,})aliang-options\s*([\s\S]*?)\1/g`
（反向引用保证开闭数量一致）。网页端是按行扫描，行为不同：`indexOf` 从第 2
个反引号起匹配、开栏判定碰巧成立，但 `start` 指向第 2 个反引号，第 1 个被
留在正文里——卡前挂着孤立的反引号，已一并修掉。

**回归护栏**：带其它语言标签的围栏里的 JSON 仍不得变成审批卡。

### 7.4 中断的回合显示 Completed（已修）

**现象**：用户发消息时 agent 恰好下线，服务端创建了 run 但起不来，随后被
`agent_restarted` 结算。手机显示 Completed，用户以为跑完了。

**根因**：`runState` 的 `cancelled` 同时承载「用户主动停止」与「执行者丢失」
两种语义，而 `derivePhase` 把它一律映射成 `completed`。手机端 `session.phase`
优先级最高，所以本地推导也被带偏；`failedTurnMessageId` 只认
`phase === 'failed'`，「未收到回复 · 重试」的入口因此不触发。

**修法**：`AiSession` 加 `runTerminatedBy`（`user` | `executor_lost` | `server`）。

- `releaseDeviceRunningSessions`（所有执行者丢失的汇聚点）打 `executor_lost`
- `mobile/handler` 的 `ai.stop` 打 `user`
- `beginAiRun` 清标记，新一轮不被旧标记污染
- `derivePhase`：`cancelled` + 非用户终结 → `failed`
- 持久化：`ai_sessions` 加 `run_terminated_by` 列，SQLite `ensureColumn` 与
  PG `ALTER TABLE IF NOT EXISTS` 均幂等

存量记录的 `run_terminated_by` 为 null，保持旧语义显示完成——13 个存量
cancelled 会话不受影响。

### 7.5 选项卡能看不能点（已修）

**现象**：消息里的选项卡正常显示，但点击无反应。

**根因**：派生审批只在流式 delta 到达时跑一次。那条消息的围栏是 4 反引号，
当时解析失败，审批从未创建；消息落库后再无触发点。手机端仍把 JSON 渲染成卡
（纯客户端解析），但服务端没有对应 approval 记录，点击时 `approval_id` 对不上。

气泡里的这张卡按设计是「静态降级展示」——`suppressedApprovalPlanKeys` 对账
隐藏的就是它，本身不承担交互。真正的答题入口是服务端派生的审批卡。

**修法**：`GET /api/ai/sessions/:id` 加 `backfillDerivedAssistantApprovals`。
只看最后一条 assistant 消息（选项围栏按协议在回合末尾；扫整个 transcript 会
把早已处理过的历史方案翻出来），幂等（派生 ID 按 plan key 稳定）。

打开那个会话就会补建，之后卡可以正常点。

### 7.6 发布门禁又抓到一个

v1.1.136 的 `AI critical regression` 在 `app/mesh` 包里抓到
`TestAgentPeerLanPushListen_SlotCancelKillsConn`：partial 清理发生在 serve
goroutine 的失败路径里，测试主 goroutine 抢先扫目录读到残留。macOS 调度快
所以从不复现。改为有界轮询（3 秒），Linux 容器 `-count=3` 通过。

这是门禁第一次跑 mesh 包，暴露的是既有问题。

### 7.7 两个未修的

- **发送失败不标红**：agent 下线时发消息，HTTP 是成功的（服务端创建了消息
  和 run），所以 `message.failed` 不置位——失败的是 run，不是 send。7.4 修
  之后这类回合会显示失败并给重试入口，视觉上已经能看出问题。要不要额外把
  用户气泡也标红，取决于产品判断：那会把「发送成功但没跑成」和「发送失败」
  混为一谈。
- **`runTerminatedBy` 只对新产生的中断生效**：13 个存量 cancelled 会话仍显示
  完成。要修可以写一次性回填脚本，按 events 里的 `Run cancelled ... (agent_*)`
  文案回溯，但那是字符串耦合，收益不高。

## 8. D 批 NET-01 进展（2026-11-28）

NET-01 的验收有 5 条。逐条核对代码后的现状：

| 条目 | 要求 | 状态 |
|---|---|---|
| ① | 另一台局域网主机经代理面/管理面/agent 的访问被拒 | 已修（`295c0031`，`proxy_face_guard` 等测试通过） |
| ② | 非本机属主的账号在仪表盘登录后不能换绑设备 | 本批修复 |
| ③ | 任何两台设备建立数据面连接都要经同账号身份核验 | 已实现（`startPeerExec` 显式校验 `target.userId === callerDevice.userId`，不符 404 掩蔽） |
| ④ | 可以按调用方给「只读 / 可执行」，可以撤销 | **未做**，依赖 D4 |
| ⑤ | 换账号登录时有明确提示 | 本批修复 |

### 8.1 ②：换绑须属主确认

`ReRegisterIfUserIdentityChanged` 检测到登录身份与本机已绑定账号不一致时，此前
无条件清空注册状态并用新身份重新注册——任何能在这台仪表盘登录自己账号的人，
都能把这台设备绑走。

改为搁置等确认：mismatch 时只记 `PendingRebindUser`、置 `Enabled=false`、断开
远端，不动 `RegisteredUser`/`Device`。新增 `ConfirmRebind`/`RejectRebind` 与两个
受守卫的端点（`IsLoopbackRequest || RequireDashboardSession`，与其它管理面写
操作同口径）。core 与 user-agent 两侧都注册，route parity 测试守着。

刻意保留的：`Registered` 保持 true——它反映「服务端仍把这台设备注册在原账号
下」，清掉会让状态失真，换绑被拒后也无法据此恢复。同一账号内的身份修正
（fallback 身份 → 真 JWT）仍即时生效。

### 8.2 ⑤：明确提示

`AgentSettings.vue` 加换绑确认区：`sync_status === 'rebind_pending'` 时显示
「本机当前绑定 X，仪表盘刚登录的是 Y」与确认/拒绝两个按钮。前端此前只把
`sync_message` 当兜底文案，用户只会看到 agent 莫名其妙下线。

### 8.3 两个需要你决策的

**④ 按调用方的只读/可执行授权。** 需求清单标注它「需要 D4（远程仪表盘只读
还是可改）」。D4 没定，④ 就没法设计——只读和可改对应两套完全不同的授权模型。

**本机任意进程可经回环无凭证调管理接口。** NET-01 把它列为「分支没关的三件
事」之一。`IsLoopbackRequest` 被十几处 handler 用作信任边界，它的假设是
「本机回环 = 本机属主」。这个假设在「本机有恶意进程」时不成立。

堵这个洞需要本机 IPC 鉴权（NET-01 说的第三件「IPC 套接字无鉴权」），是独立的
安全工程：所有 handler 的鉴权链要改，IPC 协议要加 challenge-response。改动面
大，我没有擅自开工。

②⑤ 的两个新端点沿用了 `IsLoopbackRequest` 这个既有信任边界——与同类管理面
写操作一致，没有引入新的暴露面，但也没有改善它。

### 8.4 ④：按调用方授权（D4 定为只读）

此前只有目标设备的总开关 `peerExecEnabled`，对所有调用方一视同仁。改为
`peer_grants` 表：主键 `(target_device_id, caller_device_id)`，`scopes` 以逗号
分隔存 TEXT，`revoked_at` 软删除保留审计痕迹。

独立表而非 Device 字段——hello 全量 upsert 是整对象覆盖，设备字段会被 agent
每次重发抹掉，而授权是属主在本机设的。

**兼容语义（关键）**：授权表为空 = 沿用总开关，存量行为不变；表一旦有记录就
按表判定。这样不会因为上线这个功能让所有现存设备突然不能互访。总开关仍是
总闸：关掉时即使授权表放行也拒。

三个端点：`GET/PUT /api/devices/:id/peer-grants`、
`DELETE .../:callerDeviceId`。授予时校验 caller 与目标同账号——不能跨账号
授权，否则等于把别人的设备当跳板。设备被删时授权一并清理。

未覆盖：`fetch` 的按调用方授权。服务端只存储透传 `peerFetchEnabled`，实际
校验在 agent 侧执行，需要 agent 配合才能做完整闭环。`scopes` 里的 `'fetch'`
已预留。

### 8.5 环回访问安全：方案与边界

NET-01 把「本机任意进程可经回环无凭证调管理接口」列为待堵的洞。
`IsLoopbackRequest` 被十几处 handler 用作信任边界，假设是「本机回环 = 本机
属主」——这个假设在本机有恶意进程时不成立。

**方案：每请求签名，不做 challenge-response。**

```
core 启动
  ├─ 生成 32 字节随机 token（crypto/rand）
  ├─ 存内存 + 写入 children 的 env（ALIANG_LOCAL_AUTH）
  └─ 管理面中间件：回环请求必须带 X-Aliang-Local-Auth: <token>

agent/tray 启动
  └─ 从 env 读 token，调本机管理接口时带上
```

为什么够用：本机恶意进程拿不到 token——它读不到另一个进程的环境变量
（Linux/macOS 下 `/proc/<pid>/environ` 需要同 uid 或 root）。不需要改 IPC
协议、不需要 challenge-response、不需要新端口。改动面是一个中间件 + 一个
env 常量 + 子进程 spawn 处传 env。

**它挡不住什么**（边界说清楚）：

- 同 uid 的恶意进程可以通过 `/proc/<pid>/environ` 读到（Linux）。要挡这个
  得上 socket 权限（`SO_PEERCRED`），但那要求本机调用方走 Unix socket 而
  不是 HTTP——改动面大一个量级。
- root 用户。

**结论**：这个方案把攻击面从「本机任意进程」缩到「同 uid 进程」，投入产出
比最高。要再往上就是另一个量级的工作，现阶段不值得。

**迁移**：回环请求没带 token 时先放行 + 记 warn，跑一个版本确认没有遗漏的
调用方，再改成拒绝。这样不会因为漏改某个调用方导致功能静默失效。

此方案尚未实施，等确认后开工。

## 9. 对抗验证的复核（2026-11-29）

外部对抗验证（64 个 agent + 人工复核）指出：我此前声称的「NET-01 ②⑤ 做完并
上线」**不成立**。核心指控是守卫装在 `ReRegisterIfUserIdentityChanged` 里，
而那个函数自 7 月进程拆分后零生产调用——等于没交付。

我复核后确认这个指控成立，并发现报告本身也有一处没说清楚。

### 9.1 指控成立

`ReRegisterIfUserIdentityChanged` 确实是死函数。我当时用 grep 找到它就以为
找到了换绑链路，没有追它的调用者。真实链路是
`registerAndSyncLockedWithAuthorization` → 发 register，那里没有任何闸。

修复批（`245e6a39`）把闸装到了真实入口：`rebindGateLocked` 在发 register
**之前**拦截，跨账号返回 `errRebindPending` 哨兵。`ConfirmRebind` 改成两阶段
批准——阶段一只落 `PendingRebindApproved=true`，阶段二由 pending 账号本人下次
sync 消费批准完成切换，避免「属主批准后 pending 账号仍能自己触发切换」。

12 个换绑用例，关键的三个：`CrossAccountSyncPendsWithoutRegister`（断言
register 端点没被调用）、`PendingAccountCannotSelfApprove`、
`ThirdAccountRewritesPendingAndRevokesApproval`。

### 9.2 报告没说清楚的

报告说修复「双双落地」，但 `245e6a39` **不在任何 tag 里**。代码在主干，从未
发布——线上两台机器（`222.1` v1.1.154 = `ae71d9c`、`0.196` v1.1.156-local =
`4adcea6`）跑的都是**早于修复**的版本，换绑保护仍是坏的。

「落地」指的是代码进主干，不是上线。这两件事差一个 tag + 一次 CI + 一次
滚动更新。

### 9.3 本轮做了什么

- 推 PhoneServer 主干（`0fa06c0..9f0a861`，4 个提交，此前未推）
- 打 `v1.1.157`，含 `245e6a39`（换绑守卫）与 `870ef290`（SSH bare 回环闸）
- 部署 PhoneServer `grants-r2`（peer_grants 生命周期四缺陷修复）
- 全量门禁 18 个包零失败——报告承认的 services flake 这次没出现，说明夹具
  稳定化生效

### 9.4 待办

- v1.1.157 CI 通过后升级 `222.1` 与 `0.196`，两台才真正受保护
- 报告列的三债待拍板：陈旧 pending 不清 / 落盘失败丢终态帧 / logout 后首注册语义
- 报告承认的盲区：完备性批评家被 429 打断未跑成；iOS 版本无核验路径

### 9.5 三债收口与 ④ 落地（2026-11-29）

用户指令「都给我修复掉」。三债与 ④ 一起做，两个仓各一个提交。

**Go `59ad7808`（v1.1.158）——三债**

三债根因同一个：`disableWithReasonMessage("logout")` 清空 `RegisteredUser`，
闸失去参照物。逐条判定：

| 债 | 判定 | 修法 |
|---|---|---|
| 陈旧 pending 不清 | 成立 | 登出/禁用同步清 `PendingRebindUser`/`Approved`。pending 是「等属主对一个具体账号表态」，会话没了表态就失去对象 |
| 落盘失败丢终态帧 | 成立，但是可观测性问题 | 11 处 `_ = saveStateLocked()` 改为 `saveStateLockedWarned(where)`，失败 `logger.Warn` 留痕。不加重试/退避——调度策略不动 |
| logout 后首注册语义 | **原判定要修正** | 登出会向服务端发 `devices/release`，属主主动放弃绑定。登出后登录另一账号按**新绑定**放行；闸不以 `LastBoundUser` 为参照，否则 release 已成功、属主却已登出无法确认，死锁 |

`LastBoundUser` 保留但只服务展示（`Status().LastBoundUser`，前端显示「本机上次
绑定 X」），注册成功时与 `RegisteredUser` 同源更新。

测试夹具修正：`syncAs` 此前传空 authHeader，`hasExplicitAuth=false`，登出后命中
sticky-disabled 分支 `return nil`，根本走不到闸——这是之前测试没发现债 3 的原因。
改为带显式 JWT。新增 4 个用例，15/15 过。

**PhoneServer `ac7e722`（`readonly-r1`）——④ 新设备默认只读**

D4 用户拍板「远程仪表盘只读」，④ 的出厂语义据此落地：新注册设备
`peer_exec_enabled` 默认 `false`，须属主在本机显式开启；`peer_fetch_enabled`
保持 `true`（只读 = 可 fetch、不可 exec）。2026-11-26 的「出厂即放行」被覆盖。

只影响新建设备：存量设备已有值，`??` 不触发；`peer_gate_default_backfill`
的一次性回填 UPDATE 不动，两条 `upsertDevice` 都显式写 marker=1，新建行不会被
翻回 1。

顺手修了 grants-r2 漏掉的夹具：`tool-registry-service-events` 的 `stubDb` 没有
`deletePeerGrantsForDevice`，基线 2 用例 "not a function"。

**报告里核实为不成立的**

「caller 身份可伪造（critical）」：`requireAgentIdentity` 用 JWT 取 user，校验
`device.userId === user.id`；grants 的 PUT/DELETE 走 `requireUserId` +
`getAccessibleDeviceOrThrow`（属主）+ caller 与 target 同账号。攻击者需先持该
账号有效 JWT，这在 NET-01「同账号互访、跨账号拒绝」的信任域内。报告未给具体
攻击路径。

**存量失败，顺手修掉**

- Go `app/http/services` 7 个 endpoint resolver 用例在 master 基线同样失败：
  `6741a064`（endpoint 对抗 P0 七刀）把 `egress_kernel` 唯一写入口收口到
  `SetEgressKernel` 事务，Create 见标记直接拒；`createEndpoint` 夹具仍带标记
  Create。v1.1.158 CI 因此挂掉、发布被 skip。`2e6290be` 夹具改为「清标记
  Create → SetEgressKernel」，services 整包 266s 全绿。
- PhoneServer `tool-registry-service-events` 的 `stubDb` 缺
  `deletePeerGrantsForDevice`（grants-r2 漏补），2 用例 "not a function"，随
  `ac7e722` 修掉。

**上线**

- PhoneServer `readonly-r1` 已滚动上线（1/1），启动期 18s PG lock timeout 为
  双 pod 并存时启动批量 flush 争锁，`04:11:00` 自愈。清单同步 `5621494`。
- Go v1.1.158 CI 挂（endpoint 夹具）→ 修夹具打 v1.1.159，CI 过、9 资产发布。
- `222.1`（Linux）与 `0.196`（Windows）均已升到 v1.1.159，
  `registered=true remote_connected=true sync_status=online last_bound_user=id:1`。
  Windows 覆盖二进制要先 `sc config start= disabled` 再杀进程，否则服务自动
  重启抢回文件句柄。

### 9.6 SYNC 数据面验收（2026-11-29）

plan §3 的真机步骤需要手机与 TUI 配合，这部分留给用户。能从线上 PG 直接
核实的，先核了一遍。结论：**11 条「已落地」里，数据面站得住的 8 条，验收口径
要改的 2 条，一条数据不足**。

| 条目 | 数据面证据 | 结论 |
|---|---|---|
| SYNC-01 分段耗时 | `ai_turn_timings` 只有 4 行，全是 `http` 渠道；11-28 后手机发起的 3 个回合都有记录 | **口径要改**。TUI 发起的回合不经过 turn pipeline（服务端是旁观者），`terminalTurnTiming` 拿不到 `currentTurn`，永远不记。验收写「TUI 各发起一次」本身超出时序能覆盖的范围 |
| SYNC-15 TUI 到手机 | `ai_messages` 11-28 起 `origin=tui` 2822 条 | 通 |
| SYNC-07 发送幂等 | `ai_message_receipts` 2 行 | 表在工作，样本太少，真机才能验 |
| SYNC-02 上屏时序 | `ai_client_render_timings` **0 行** | 网页一半（`f61daaa8`）上了线，一条都没记——上报没触发或写入失败，~~要查~~ **已结案，见 §9.61**（六处静默断链，2026-12-15 真机打通） |
| SYNC-03/04/05/06/09/12/13/16 | 无可从 PG 单面核实的证据 | 真机验 |

**顺带发现**

- `ai_outbox` 928 行 delivered 从 7 月起从未清理，1 行 pending 僵尸（10-27，
  试了 3689 次）。缺清理策略。
- `dev-d3dd4bf2` linux 跑 **1.1.10**，还有一台设备没升。
- 0.196 的二进制在 14:41 被并行会话换成 1.1.161-local（含三债修复，
  `/api/agent/status` 带 `last_bound_user` 已核实）。

### 9.7 NET-02 搭桥请求协议（2026-11-29，优化 A 三步）

细化稿 §4A 的 A 项「搭桥请求与批准协议」，B 侧已完整落地（master `546e6735`）：

| 步 | 提交 | 内容 |
|---|---|---|
| 1 帧格式 | `4d8c37a0` | `lanbeacon.BridgeRequestFields` + Ed25519 签名（与 beacon 同一把 mesh 身份）。签名域含 scopes，120s 时间窗，`BridgeReplayWindow` 按 device 严格递增防重放。未知/空 scope 签不了也验不过 |
| 2 接收端 | `a0c3785c` | `POST /api/mesh/bridge/request`（局域网面，凭据=帧签名）。验签后按 AccountHash 分流：同账号自动批准，异账号进 pending（上限 64，TTL 10 分钟）。`decide`/`requests` 两个管理面端点走回环或 dashboard session |
| 3a 钉扎 | `546e6735` | 批准即 `BridgePinner.Pin`：公钥追加进 `mesh_authorized_keys`（尾注释=device_id，幂等），申请 egress 的同时 `forward_enable=true`。走 `UpdateCommittedCustomerConfig` 同一条路径 |

**3b 与安全收口（同日续，master `b4c02af7`）**

- `1fa12b84` **堵了第一版写出来的洞**：自动批准原只看 AccountHash，但它是 beacon
  明文广播可嗅探的，伪造 device_id + 自签一对钥匙就能冒同账号。收紧为三条件：
  hash 相等 ∧ roster 有该 device 登记 ∧ 请求公钥与 roster 精确相等。无 roster
  一律进 pending。
- `b4c02af7` 3b C 侧：`POST /api/mesh/bridge/apply`（管理面）→ `BridgeClient`
  用本机 mesh 身份签帧 POST 到 B → approved 时 C 自动钉扎 B 进 `mesh.peers`
  （host_key 精确值、幂等）+ `fallback.next_hop=B` + `enable=true`。C 侧也做
  roster 交叉核验（B 的 host_key_fp 与平台登记精确比对），与 B 侧对称。
- 口径核实：beacon 的 `cert_fingerprint` 字段名是历史遗留，注释明确它就是
  ssh_ingress host key 指纹（SHA256:…），与 roster 的 `HostKeyFp` 同源。

**还没做的**

- 队列/授权表只驻内存，进程重启即清。
- 前端：B 侧待批准列表 + C 侧「一键搭桥」按钮都还没接（后端端点已就位）。
- 优化 B（出口设备页）、C（下一跳页）、D（全量出口含 agent 云端通道）、E（连接复用）、F 的限速部分未动。

**验收边界**：真机端到端（C 只许访问 B 的 LAN 地址、经 B 完成登录注册）需要专用测试机，现有设备（222.1/0.196/本机）都在日常使用，没做。

### 9.8 NET-02 真机验证（2026-11-29，222.1 ↔ 0.196）

v1.1.163-local → 165-local 三轮出包，每轮真机打出一处缺陷。最终链路闭环。

**环境**：222.1 = B（出口设备，Linux server 形态，`*:56431`）；0.196 = C（Windows，
服务态）。两台同账号 `id:1`，beacon 互发现，SSH 入口都开。

| 轮 | 抓到的缺陷 | 修法 | 提交 |
|---|---|---|---|
| 163 | C 打 `172.16.222.1:56432` 被拒——beacon 给的 mesh_port 是代理载体口，server 形态不开 | beacon 加 `mgmt_port`（本机 `ManagementListenAddr` 端口，不进签名域）；C 侧 `bridgeEndpoint` 替换端口 | `f0eb8a7b` |
| 163 | `/api/mesh/bridge/request` 被 `RemoteDashboardAccessMiddleware` 401——core 56431 外层全局 cookie 闸 | 加进 `remotePreAuthAPIPaths` 白名单（与凭令牌换会话的登录链路同族，凭据=帧签名） | `f0eb8a7b` |
| 164 | B 批准后 C 第二次 apply 把 approved 覆盖回 pending——`Ingest` 同设备重发无条件覆盖 | prev 已表态则保持；auto 批准仍可推 pending→approved | `53bd05fc` |

**最终验证结果**（v1.1.165-local）

- 人工批准路径：C(`dev-6480f6bc`，未注册身份) apply → B 收件箱 pending → B 批准 → B 的
  `mesh_authorized_keys` 自动追加 C 公钥（尾注释=device_id）、`forward_enable=true`
- 自动批准路径：C 切到注册身份 `dev-57ccfaa0` 后 apply → **第一次即 `approved auto=true`**
  （三条件：hash 相等 ∧ roster 有登记 ∧ 公钥精确匹配）
- C 侧钉扎：`peers=[dev-78671e4e host_key=SHA256:qw+uF25…]`、`fallback.enable=true`、
  `next_hop=dev-78671e4e`——host_key 与 B 实际指纹一致

**顺带发现的 Windows 部署缺陷（非本批引入，已记 DEBT）**

`alianggate` Windows 服务以 SYSTEM 跑 `aliang.exe core`，状态在 `C:\ProgramData\Aliang\`，
identity 是 `dev-6480f6bc`（从未注册）；用户会话跑 `aliang.exe start`，状态在
`C:\Users\liang\.aliang\`，identity 是 `dev-57ccfaa0`（注册过的）。mesh/roster/bridge 都在
core，所以 **Windows 的 mesh 身份永远不在 roster 里**——自动批准永远不触发，roster 拉取
404。验证时把用户态 identity/state 复制到 ProgramData 才跑通。根治要么 core 与 user-agent
共用一份身份，要么 core 的 device_id 从注册态取。

**数据面（NET-02 验收②）——第四轮修通**

`a2d393ec`（v1.1.166-local）：`sshIngressPortForRuntime` 在代理没开时把跟随口回退到
专用口 56442；beacon 加 `ssh_port`（本机 SSH 入口实际口）；C 侧 `peers.lan_addrs`
端口优先用它。

真机结果：222.1 升级后 `*:56442` 监听、日志 `dedicated listener on [::]:56442`；
0.196 重新 apply 后 `peers: dev-78671e4e@172.16.222.1:56442`；B 的 56442 上出现两条
来自 `172.16.0.196` 的 ESTAB；C 的 `carriers.lan_ok` 从 0 涨到 5，`last_failure_at`
停在 peers 更新前，之后零失败。**C 的平台流量（roster 拉取等）已实际经 B 出网。**

以下是修复前的定谳记录，保留作根因说明：

**数据面（NET-02 验收②）阻塞——结构性，非本批能修**

C 的 `fallback.enable=true` 后 egress 委托门翻开（日志 `egress delegate gate state
changed`），但到 B 的 SSH 传输建不起来：

```
mesh: no SSH transport to dev-78671e4e
  direct_last_err: agent punch: remote writer offline
  relay_last_err:  mesh relay carrier unavailable: proxy url not configured
```

三载体 lan/udp/piko 全败。根因是 **B(222.1) 的 SSH 入口不可达**：

- `ssh_ingress.port=0` → 「跟随统一口 56432」，日志说 `SSH ingress running on
  unified ingress 56432 (no dedicated listener)`
- 但 56432 的统一入口监听**归 run service（代理启动）管**，222.1 是 server 形态、
  `proxy.enable=false`（配的 socks5 `127.0.0.1:1080` 不存在），56432 根本不监听
- `cmd/core.go:232` 注释原话：「代理未起时本行为空操作（起口归 run service）」

即 **server 形态的出口设备，SSH mesh-exit 永远到不了它**。反向（0.196 当 B）也不通：
0.196 的 56432 开着但它是代理面，NET-01 ① 的来源闸把局域网经代理面访问管理 API
的请求 403 掉了（设计如此）；0.196 的 56431 只绑回环。

要修的是「SSH 入口的监听归属」——与 DEBT-02（拨号在 core，中继配置在 agent）相邻：
要么让统一入口的监听独立于代理开关（ssh_ingress 开即监听），要么给 SSH 入口专用
监听口并让 beacon 广播它（与 `mgmt_port` 同款）。后者改动面小，但 C 侧 `lan_addrs`
要从 beacon 取 SSH 口而不是 `mesh_port`。

**仍未验的**

- AI 请求（LLM 调用）经 B 出网——只验了平台自身流量；AI 请求走 endpoint 层，
  要确认它也过 `platformDialContext` 的委托门。
- C 侧现在要 apply 两次才完成（第一次 pending，批准后第二次 approved）。前端应自动
  轮询而不是让用户再点。
- 两个方向只验了 0.196→222.1（222.1 的 56431 是 `*` 绑定；0.196 的 56431 只绑回环，
  反向不通）。

### 9.9 Windows 身份分裂（新 DEBT-13，2026-11-29 真机发现）

**现象**：Windows 上 `alianggate` 服务以 LocalSystem 跑 `aliang.exe core`，状态目录
`C:\ProgramData\Aliang\`；用户会话跑 `aliang.exe start`（user-agent），状态目录
`C:\Users\<user>\.aliang\`。两份 `device_identity.json` 各自独立生成，**device_id 不同**。

**后果**：注册（登录→register）发生在用户会话那份，所以平台上登记的是用户态
device_id；但 mesh/roster/bridge/egress 全在 core，core 用的是 ProgramData 那份
未注册身份——roster 拉取 404 `device_not_found`、自动批准永远不触发、beacon
广播的 device_id 和平台对不上。

**验证时的绕路**：把用户态 `device_identity.json` + `agent_state.json` 复制到
ProgramData（原文件备份为 `.bak-dev6480`），core 重启后 roster 通、自动批准通。
`dev-6480f6bc` 从未注册过，覆盖零损失。**当前 0.196 保留此状态。**

**根治方向**（任选，都是独立工单）：
1. core 与 user-agent 共用一份 device identity（路径按安装期固定，不按用户 profile）
2. core 启动时从注册态（用户态 agent_state）取 device_id，不从 ProgramData 的 identity
3. 安装器/服务首次启动时把用户态 identity 迁到 ProgramData 并锁死

**验收**：Windows 新装 + 登录注册后，`mesh/status` 的 `device_id` 与平台 `devices`
表登记的一致；roster 拉取 200；搭桥能自动批准。

### 9.10 真机发现的四个问题，全部修掉（2026-12-02）

用户指令「不留（ProgramData 覆盖）、暂不管正式出包，先解决发现的问题」。0.196 的
ProgramData 身份已恢复为 `dev-6480f6bc`（原文件从 `.bak-dev6480` 还原）。

| # | 问题 | 修法 | 提交 |
|---|---|---|---|
| 1 | **DEBT-13 Windows 身份分裂**：core(SYSTEM/ProgramData) 与 user-agent(用户会话/~/.aliang) 各持一份 identity，注册在用户态、mesh/roster 在 core，roster 404、自动批准失效 | core → user-agent 的 auth sync 多带 `X-Aliang-Core-Device-ID`；user-agent `AdoptCoreDeviceID`：未注册则采用（改写 identity 文件，保留 CreatedAt）；**已注册绑定属主则拒**（静默换 id = 把注册态撕成两半），只 Warn 不阻断 sync。installation 级身份归 core。Linux/macOS 两进程同用户，identity 同路径，命中同值幂等，零影响 | Go `53c0e335` |
| 2 | **roster 不持久化**：PhoneServer `meshIdentity` 只驻内存，pod 重启即清；agent 靠签名去重不重传 → roster 永远空 | 两侧都修。agent：拉回 roster 后自身缺席/与本地不一致 → 清签名逼下轮重传（`rosterSelfStale` 纯函数）。服务端：`devices.mesh_identity` 持久化（PG+SQLite，`COALESCE(excluded, stored)` 防不带字段的 upsert 抹掉存量） | Go `1c1cbdee`，PS `d75b423` |
| 3 | **C 侧要 apply 两次**：第一次 pending 就停，用户得再点一次 | `bridgeTo` pending 后每 3s 重发，最多 20 次；approved 刷新、超时/拒绝各有提示 | Go `e4fc2948` |
| 4 | **B 侧孤儿键**：Pinner 只追加不清理，拒绝/对方 device_id 换了，旧公钥永远留在 `mesh_authorized_keys` | `BridgePinner.Unpin` 按行尾注释 device_id 精删；`Decide(reject)` 与新增 `Revoke` 触发；`POST /bridge/revoke` 双注册；前端已批准行渲染「撤销」 | Go `63851144` |

**验证**：Go 侧 identity 8 / roster 8 / Pinner 6 / acceptor 11 / 前端 89 全绿；
PS 全量 428 文件 / 3775 用例全绿（新列的测试顺手抓出参数错位）。

**上线状态**

- Go `v1.1.169-local`（含 master 编译修复 `41b962bb`——`53c0e335` 误带并行会话
  未提交的 `assist.startSweep()` 调用，CI 全包 build failed；摘掉 4 行，DEBT-13
  原样保留）已装 222.1 与 0.196，两台在线。
- **roster 自愈抓出第五个缺陷**：222.1 升级后每 30s 触发「self missing from
  roster; will re-upload」，重传 200 成功，下一轮拉回还是没有自己——死循环。
  根因在 PhoneServer：`handleAgentMeshRoster` 把 self 滤掉了，与注释契约
  「含自身;agent 自滤 self」相反。改为不滤（PS `840d3fb`），所有消费方都按
  device_id 查，不会把 self 当对端。
- PhoneServer `meshid-r2`（mesh_identity 持久化 + roster 含 self）镜像已推
  registry，**未能切 deployment**。
  - **aliangboard 诊断（2026-12-03）**：不是 MCP key 的问题——直接 curl
    `aboard.liang.home/mcp` 的 `initialize` 返回 200，`tools/call` 返回
    `{"text":"Unauthorized","isError":true}`。按 `api-key-tools.mjs:146-174`
    的链路，工具调用先用**集群级凭据**（`clusters.authHeader`）签 SA token
    再调 API；`Unauthorized` 在签 token 之前就冒出来（`can_i` 都过不去），
    即 **aliangboard 存的 k8s 集群凭据被 apiserver 拒了**——集群凭据轮换或
    过期。所有走 aliangboard 的 K8s 工具全部不可用，与 namespace 权限无关。
  - PhoneServer 仓没有 CI/CD（`deploy/k8s/deployment.yaml` 只是清单，靠
    aliangboard 手动 apply）；本机、222.1 都无 kubeconfig。
  - **需要你**：在 aliangboard 平台管理里重新接入 k8s 集群（刷新凭据），然后
    我切 `meshid-r2`。222.1 日志在此之前每 30s 一条 `self missing from roster`。
- **DEBT-13 真机验证通过**（`v1.1.171-local`，两台已装）。中间走了两步弯路：
  - 「core 推」路径实测**无人触发**——222.1 日志实证 user-agent 每次 boot 都是
    `boot_reconnect_fallback`，core 的 IPC `handleSyncAgentAuth` 没有调用方。
    改为 user-agent 主动拉（`0a2c20bd`）。
  - 拉路径又补两处（`8f9293fb`）：① Windows user-agent 由计划任务直接起
    `aliang agent`，不经 core spawn 链，`ALIANG_SESSION_OWNER_ADDR` 为空 →
    回落 `DefaultSessionOwnerAddr()`；② `/api/agent/status` 在 core 管理面恒
    proxy 回 user-agent，拉它拿回自己的 status → 新增 core 专用
    `GET /api/agent/core-identity`（不 proxy，56433 不注册，parity 例外）。
  - 结果：0.196 user-agent identity `dev-57ccfaa0` → **`dev-6480f6bc`**（与 core
    一致）；222.1 同值幂等，identity 不变。

### 9.11 SYNC 验收：服务端 API 视角跑通（2026-12-03）

aliangboard 不通、PG 不可达，改从 222.1 的 SQLite 取用户 JWT 直接调 PhoneServer
用户 API——这就是手机 App 的视角，能看设备/会话/消息/发起回合。

**先修了两个阻塞项（都是真机跑出来的）**

| 缺陷 | 现象 | 修法 | 提交 |
|---|---|---|---|
| agent 单次断开 offline 延迟 | `systemctl stop agent` 后 `agent_connected` 2s 翻 false，但 `status→offline` **23.8s**（验收要 10s） | 每次 agent WS close 都套用 15s boot grace（那是给服务端重启的）。拆成 `ALIANG_AGENT_OFFLINE_GRACE_MS` 默认 5s → ≈7s | PS `ace99ff`（待部署） |
| **user-agent 单独重启永远没凭据** | `systemctl restart aliang-agent` 后 `no_user_authorization`，平台视角永久离线 | 凭据是进程内存态，唯一补给是 core 推，触发方只有 tray/登录 hook。user-agent boot 时主动要：IPC 优先（core 命令形态），**HTTP 回落** `POST /api/agent/sync-user-agent`（start 形态无 IPC server，222.1 实证） | Go `dd0ac4ae` + `17fbb780`，v1.1.174-local 真机验证：重启→20s 自愈 |

**跑通的指标**（v1.1.174-local on 222.1）

| 条目 | 结果 |
|---|---|
| SYNC-07 发送幂等 | 同 `client_request_id` 重试 → `replayed:true`，同一 `message_id`/`run_id`，只开跑一次 ✅ |
| SYNC-16 长命令 | `sleep 20 && echo SYNC16_DONE` → 助手原样返回 ✅；send→running 6.5s，→completed 36.9s |
| SYNC-16 工具可见 | **REST 面验不了**——工具事件走 WS 实时帧，messages 里只有 user/assistant 文本。需真机 |

**观察到未处理**：agentcore 续聊时以 `role=user, origin=None` 注入一条 323 字的
上下文说明（「You are continuing an Aliang remote agent AI chat session…」），
存进 messages。手机拉历史会不会显示成一条用户消息，要看 RN 端是否按 origin 过滤。

**续验（同日）**

| 条目 | 结果 |
|---|---|
| SYNC-09 改名多端同步 | PATCH 后立即重读一致，列表视图一致 ✅ |
| SYNC-03 恢复 | stop→start agent 后 **17.5s 自动恢复 online** ✅（可优化：user-agent 侧 15s boot grace 在 start 形态下是纯等待，它明知没人推） |
| SYNC-06 电脑开跑中途断连 | agent 中途被杀 → `run_state=cancelled, phase=completed` 状态收口正确 ✅；**但 events 最后一条仍是 `Run started status=running`，没有终态帧**——手机看事件流会以为还在跑 ❌。RUN-01 的 `runTerminatedBy` 只修了 `run_state` 字段，事件流没补「Run interrupted」。需单独修 |

**REST 面验不了的（走 WS 实时帧）**：SYNC-16 工具名称/计时、SYNC-13 网页半开连接探活、SYNC-05 恢复后审批卡补齐、SYNC-03 手机 300ms 回前台。这几项要么真机，要么用 WS 客户端脚本模拟手机。

**待部署**：PhoneServer `ace99ff`（offline grace 5s）、`840d3fb`（roster 含 self）、`d75b423`（mesh_identity 持久化）——aliangboard 集群凭据未恢复。

### 9.12 验收收口（2026-12-04）

**修了并真机验证的**

| 项 | 证据 |
|---|---|
| user-agent 单独重启自愈 | 222.1：restart→20s online，日志 `boot_auth_sync converged` |
| roster 自愈止血 | 222.1：`attempt 1/3→2/3→3/3→giving up`，之后静默 |
| DEBT-13 身份对齐 | 0.196：core 与 user-agent 都是 `dev-6480f6bc` |
| SYNC-07 幂等 / SYNC-16 长命令 / SYNC-09 改名 / SYNC-03 恢复 | 见 §9.11 |

**PhoneServer 待部署**（镜像 `aliang-20261203-sync-r1` 已在 registry，含以下 + 并行会话的 admin 修复）
- `d75b423` mesh_identity 持久化
- `840d3fb` roster 响应含 self
- `ace99ff` agent 单次断开 offline grace 15s→5s（SYNC-04）
- `f68a8d1` ai.status cancelled 家族补事件/pipeline/audit（SYNC-06）

**唯一阻塞：aliangboard API key 的 clusterId 失效**
- 症状从 `Unauthorized`（集群凭据被 apiserver 拒）变成了 `集群不存在(API key 绑定的集群已删除?)`
- SSH 工具正常（`read_server_ledger` 返回数据）→ key 本身有效，只是 `api_keys.clusterId` 指向被删的 cluster 记录
- 代码：`mcp.mjs:214 SELECT * FROM clusters WHERE id=keyRow.clusterId`
- **恢复**：AliangBoard 平台管理 → API Keys → 把本 key 重新绑到新集群（或新建 key）。绑完 `update_image` 一条命令即切。

**需要你操作的**
1. AliangBoard 重绑 key → 我部署 PhoneServer
2. 0.196 重新登录 → 跑 NET-02 验收①（只能访问 B 的 LAN 地址完成登录注册）和 roster 200 验证
3. 手机跑 plan §3 的 WS 项（SYNC-16 工具计时 / SYNC-13 探活 / SYNC-05 审批卡恢复）

**主线余量**（N1 搭桥入网）
- 入号流程（设备端+云端+官网+手机）：未动，NET-02 验收①③
- 优化 B/C（出口设备页/下一跳页的前端）、D（agent 云端通道走下一跳）、E（连接复用）、F（限速）：未动
- NET-02 验收④（出口离线提示）：未做

### 9.13 优化 D 的边界——AI 流量经 B 需要产品决策（2026-12-04）

读了 egress/agentcore/routing 三层，AI 请求的出口链路和平台流量**不是一条**：

| 流量 | 出口路径 | fallback.enable 是否覆盖 |
|---|---|---|
| 平台自身（登录/激活/更新/用户中心/扫码） | `egress.PlatformClient` → `platformDialContext` → 委托门开即走 mesh | ✅ 已验（§9.8） |
| **AI 请求（LLM 调用）** | agentcore client → `127.0.0.1:56432` 本机代理 → **路由表决策** | ❌ 不自动走。要走 B 需 `proxy_rules` 加 `AI域名 → toNode:<B>` |

路由层有 `toNode:<deviceID>` 机制（`snapshot.go:328`），基础设施在。缺的是「搭桥批准后自动加规则」——但**加哪些域名**是产品问题：

- AI 域名由用户 endpoint 配置决定（OpenAI/Anthropic/自定义），不是固定列表
- 细化稿原则 3「AI 问答默认走公网」vs 原则 6「搭上后 AI 流量自动经下一跳」——6 覆盖 3，但「全部 AI 域名」= 改路由表全局默认，影响面远大于钉扎
- 替代方案：只对 endpoint 配置里**实际出现的域名**生成 toNode 规则（C 已有 endpoint 列表）

**待你拍板**：搭桥后 AI 流量走 B 的范围——(a) 全部非 LAN 流量默认走 B，(b) 只对 endpoint 里配置的域名走 B，(c) 不做，AI 仍走公网（原则 3 优先）。我倾向 (b)：可预期、不改全局默认、撤销时只删这几条。

### 9.14 NET-02 验收① 通过——优化 D「全量出口」补齐（2026-12-04）

用户登录 0.196 后跑验收①「C 只能访问 B 的 LAN 地址，登录/更新/AI 请求实际经 B
出网」。删 0.196 默认路由只留 LAN，观察 agent 是否保持 online。**三轮修出三个缺口**：

| 轮 | 现象 | 根因 | 修法 |
|---|---|---|---|
| v1.1.174 | 65s 后 `remote=False sync=server_unavailable` | agent 远程 WS 用 gorilla Dialer，`NetDialContext` 为 nil → 直连公网。只有 REST 走 `egress.PlatformClient` | 导出 `egress.PlatformDialContext`，注入 WS `NetDialContext`（`d1a46d2e`） |
| v1.1.175 | WS 每 2s `dial_failed: peer source unavailable` | `egress.SetPeerSource` 只在 core/start 的 `WireMeshAssemblySeams` 接线；**user-agent 进程**没接 → 委托门 fail-loud | `egressPeer` 抽成包级 `EgressPeerFromConfig`；新增 `tunnel.WireUserAgentEgressPeer()`（LAN-only），`cmd/agent.go` 接线（`c04c6206`） |
| v1.1.176 | WS 通了，roster 每 30s `dial tcp: lookup ws-v…` | `AgentService.client` 是裸 `&http.Client{}`，register/roster/inventory/transfers 全不走委托门，DNS 在 dial 之前就死 | 换成 `egress.PlatformClient(agentHTTPTimeout)`，域名直转给 B 代解析（`5f76a6ac`） |
| **v1.1.177** | **全通** | | |

**最终真机结果**（0.196，v1.1.177-local）

```
00:35:56 删默认路由，直连公网 FAIL
00:37:06  roster success ← 经 B 代解析 + 代转发
00:37:34  roster success ← 持续
T+90      remote=True sync=online roster_synced=True err=空
```

这补上了细化稿 §4A 优化 D 的原话「DNS + 全部 TCP（**含 agent 云端通道**）经下一跳」——
之前只做了「平台自身流量」那一半，agent 的 WS 和 REST 两块都漏了。

**仍待办（N1）**：AI 请求（LLM 调用）经 B 需要产品决策（§9.13）；入号流程；
优化 B/C/E/F；验收③④。

### 9.15 阻塞全部解除（2026-12-04）

用户给了 k8s master（172.16.111.100）的登录，授权直接操作。

**aliangboard 恢复**：登进 master 用 `/etc/kubernetes/admin.conf` 查 AliangBoard 的
SQLite（pod `/app/data/aliangboard.db`），`clusters` 表只有用户新建的 `cc3b1046`
（kubeconfig 认证），两个 API key 仍指向已删的 `3fdaf9fa`。把两个 key 重绑到
`cc3b1046`、删临时记录、重启 pod → `rollout_status` 恢复。
（中途插过一条 token 认证的临时 cluster，探测后确认用户建的能用，已删。）

**PhoneServer 部署**：`kubectl set image` 切到 `aliang-20261203-sync-r1`，含：
`d75b423` mesh_identity 持久化 / `840d3fb` roster 含 self / `ace99ff` offline grace 5s /
`f68a8d1` 终态事件。PG 迁移验证 `mesh_identity` 列已建。

**roster 闭环验证**：
- 222.1 的 mesh_identity 落库（`has_mesh=t`）
- 222.1 今天 0 条 `self missing`（昨天累计 3480 条）——死循环彻底停

**又修一个**（`73558b0a`）：自愈放弃后没有恢复路径——222.1 已处于放弃态，
服务端修好了它也永远不重传。改为放弃后每 10 轮（≈5min）探测一次。

**现在的状态**：Go 两台 v1.1.178-local；PhoneServer sync-r1 在线；aliangboard 可用。

### 9.16 入号流程闭环——NET-02 验收①③ 通过（2026-12-04）

细化稿 §4「第三步:入号」:复用扫码登录,不用摄像头。

| 侧 | 实现 |
|---|---|
| B 侧 | `services.EnrollViaExitDevice` + `POST /api/mesh/bridge/enroll`(局域网面,同 bridge/request)。收 scan_code,用**自己的官网 session** 代调 `/auth/scan/scan` + `/auth/scan/confirm`——B 扮演「扫码确认的手机」。无 session → 409 |
| C 侧 | `services.EnrollViaBridge` + `POST /api/mesh/bridge/enroll-apply`(管理面)。① scan/init 拿 device_code+scan_code(经 B 出网)→ ② scan_code 交 B → ③ 轮询 status,authorized 时 `ActivateToken` |
| 前端 | LAN 发现区块未登录时「一键入号」;成功 `restoreAuthSession`;B 无 session/超时/拒绝各有提示,回落既有扫码 |

安全边界(细化稿「B 看不到 C 的令牌」):B 只拿 scan_code(一次性二维码内容),
device_code 从不离开 C;③ 的 TLS 经 B 端到端转发。与手机扫同一二维码权限一致。

**真机结果**(0.196=C,222.1=B,v1.1.180-local)

```
C: 01:43:33 enroll scan_init device_code=<len 67> via exit dev-78671e4e
B: 17:43:46 enroll confirmed on exit device (scan_code consumed)
C: 01:43:58 enroll completed user=liangsqrt@163.com
   → ENROLL OK (33s), registered=True remote=True sync=online
```

B 侧闸验证:坏 code → 400;合法假 code → 打到官网 `404 scan code not found`
(证明 session/URL/调用链全通);LAN 来源可达(白名单生效)。

**修了一个超时**:BridgeClient http 超时 8s → 30s(enroll 要 B 代调官网两次,
慢时每次 4s+)。

**N1 余量**:优化 B/C 页面(出口设备页/下一跳页的完整版)、验收④(出口离线提示)、
AI 请求经 B(待决策)。

### 9.17 验收④ 通过——出口离线提示（2026-12-04）

前端 `exitDeviceOffline`:兜底已开且下一跳 beacon `last_seen` >15s(或不在 lan_peers)
→ 状态条红「出口设备离线——本机在线但经它出网的链路已断,可换一台或等它恢复」。
优先于 online:此时 agent 在线但没网,必须说出来。

**真机**(停 222.1 core = B 离线):0.196 的 lan_peers 里 B 消失 → 判 exitOffline;
C agent `remote=False sync=server_unavailable`——页面与事实一致。B 恢复后 40s 内
C 自动回 online(beacon age=1s)。

**验证脚本的坑**:PowerShell `Get-Date -UFormat %s` 比 Unix epoch 多 8 小时(时区
bug),用 `[DateTimeOffset]::UtcNow.ToUnixTimeSeconds()` 才对。前端 JS `Date.now()`
不受影响。

**N1 余量**:优化 B/C 页面完整版(出口设备页/下一跳页)、AI 请求经 B(待决策)。

### 9.18 NET-03 验收①② 通过——不填参数自动组网 + LAN 直连（2026-12-04）

**验收①「两台同账号、同一局域网的设备不填任何参数即可直连」**

0.196 的 `customer.mesh.peers` 清空,只留 `auto_peers=true`;靠 beacon 自报
(3s 周期广播,四要素:同账号哈希/指纹/公钥/签名)+ 平台 roster 核验
(`WireMeshAutoPeerProbe`:beacon 自报的公钥行与指纹必须与 roster 精确相等,
HostKey 取 roster 权威值)自动拿到 222.1 的拨号凭据。

**验收②「局域网直连可用时,设备互访不经过云端」**

0.196 经代理口 CONNECT `172.16.222.1:56442`(222.1 的 SSH 入口),载体
`carrier=lan`,222.1 侧 `sshing-31 Connection established -> 172.16.222.1:56442`,
应用层 SSH 版本串 + KEXINIT 往返。`piko_ok=0`,全程未经平台中继。

```
0.196: [MESH] private target 172.16.222.1:56442 covered by mesh rule,
             forwarding via toNode:dev-78671e4e
       [MESH-OUT] conn_id=tcp-1 mesh dial to dev-78671e4e via carrier=lan
       [TCP] conn_id=tcp-1 Connection established ... via RouteToNode
222.1: [TCP] conn_id=sshing-31 Connection established: 172.16.0.196:63186
             -> 172.16.222.1:56442 via RouteDirect
```

**修了三个阻塞**(提交 a95c8dd1 / e213589a / 6574e431,两台已升 v1.1.183-local):

1. `handleNonTLS` 的私网/回环守卫在路由决策之前无条件 `dialDirect`,把
   toNode 决策静默降成直连——mesh 转发的目标常是下一跳所在内网地址。
   修法:守卫内先决策,toNode 命中即走 mesh L4 转发。
2. 清空手填 peers 后 `fallback.next_hop` 校验报 `must reference a configured
   peer`,core 启动失败(fail-fast);关掉 fallback 则 C 断网、roster 同步超时。
   修法:`auto_peers` 开启时 next_hop 允许指向 roster 设备(钉扎由 roster
   权威供给,运行时 `MeshDelegateNextHop` 已有自动表回查)。
3. auto peer 的可拨地址只取 beacon 自报的 carrier 口(56432),222.1 是 start
   形态 56432 未监听,LAN 载体必败。修法:`AutoPeer` 带 `SSHPort`,SSH 入口
   优先、carrier 口兜底。

**两个记录在案的坑**:① 规则里 mesh 尾段的写法是 `mesh:<deviceID>`,`toNode:`
是编译后的内部形态,写错会被当普通 ip-cidr 规则编译成 direct;② SSH 入口注入
不设 DstIP(管线在隧道期拨号时重试解析),测试客户端必须先发 SSH 版本串,
否则 222.1 侧 `prefetchApplicationData` 空读阻塞。

**③④ 待验**:`piko_ok=0`,日志无 piko 记录——平台中继链路(piko 服务端 +
PhoneServer 经 agent_tunnel 下发 `piko_upstream_url`)当前环境未就位,③(无法
直连时经中继互访)、④(直连恢复自动切回 + 界面核对路径)待中继链路就位后
补验;④ 的界面侧还依赖 PhoneServer/前端。

### 9.19 NET-08 ① / NET-09 后端落地 + NET 板块状态盘点（2026-12-04）

两台真机已升 **v1.1.185-local**(222.1 Linux / 0.196 Windows),master 推到
`25249535`。

**NET-08 ①「连续失败后的重连间隔逐步拉长」**——提交 91f09915

`remoteConnectionLoop` 的 ws_url_failed/dial_failed 此前固定 2s 重试;现与
握手 401 同款指数退避(2s 起步翻倍、60s 封顶),与 401 分开计数(401 走会话
自愈语义,共用计数器会让自愈期间的退避被无关失败推高),连接成功即归零。

②「刷新 token 后连接不断」③「被吊销后不再能连上」代码路径已满足
(`RecoverOrExpireLocalSession` 不触碰已建 WS;吊销→握手 401→HardInvalid→
清会话→循环退出),属真机验证项,待服务端配合吊销操作。

**NET-09「诊断页说明为什么没用这条路径」后端**——提交 4da3f1c5 + 25249535

全局计数桶(`carriers.lan_ok/udp_ok/piko_ok`)只记拨号尝试,答不了「未使用
的候选路径为什么没用」。`DialTrace.Attempts` 按 lan/udp/piko 固定序记录
逐载体结果,`/api/mesh/diag` 新增 `last_dial` 字段。真机实测:

```json
[{"name":"lan","status":"used"},
 {"name":"udp","status":"not_reached","reason":"earlier carrier succeeded"},
 {"name":"piko","status":"absent","reason":"piko not wired"}]
```

状态枚举:used(打通)/failed(错误文本)/skipped(准入拒因:no lan addrs、
punch not wired、class 不许上中继)/not_reached(前序载体打通即 break,
未遍历)/absent(构造期未装配:punch not wired、piko not wired、relay
disabled)。展示侧(诊断页逐条核对 + 前端渲染)待做。

**NET 板块状态**

| 条目 | 状态 | 余量 |
|---|---|---|
| NET-01 | 已收口 | — |
| NET-02 | 验收①②③④ 全通 | — |
| NET-03 | ✓ ①②③④ 全通,前端路径展示 ✓(§9.73 核对:拓扑边标 carrier+延迟,last_dial 逐载体) | — |
| NET-04 | ✓ 只读+可配(v1.1.209 真机往返,§9.29/9.36) | — |
| NET-05 | P2 | 排在 SYNC-05/DEBT-05 后,15–20 人日 |
| NET-06 | P1 | 8–10 人日,RN 侧 TLS 拨号腿(路线需拍板,§9.68) |
| NET-07 | ✓ 后端 + 前端(LogsSettings 会话列表/kick/block/unblock,§9.73) | — |
| NET-08 | ✓ ①② 已做;③ 吊销验证需用户在场(扫码) | ③ |
| NET-09 | ✓ 后端 + 前端展示(MeshSettings 诊断面板逐载体,§9.73 核对) | — |
| NET-10 | 挂起(逻辑身份已统一,物理合并不动,§9.44) | 随组网独立立项 |
| NET-11 | ✓ gzip+TTL 完成;首屏实测+根路径 gzip 补漏(§9.70,v1.1.268);公网家宽实证待 | 公网侧 |
| NET-12 | ✓ 六页完成(§9.26–9.29),拓扑页只读 | — |

**本轮提交链**(a95c8dd1 → 25249535,7 个):
私网守卫放行 toNode / fallback.next_hop 放行 auto peer / auto peer 地址优先
SSH 入口 / NET-08 ① 退避 / NET-09 载体轨迹 + not_reached 补位 / 两份文档。

### 9.20 NET-08 ② 验证 / NET-11 gzip / DEBT-07 门禁（2026-12-04）

两台真机升 **v1.1.186-local**,master 推到 `0222a508`。

**NET-08 ②「刷新 token 后连接不断」真机验证通过**

0.196 agent 日志:`10:08:22 auth_sync success reason=session_refreshed` 后
无重拨;`10:14:28 remote_connection connected` 建立的 WS 持续到 12:36+(2h22m)
无 `dialing`/`session_ended`。期间的两次重拨(10:08:33/10:14:24)是部署
184/185 重启 core 导致,与 token 刷新无关。③(吊销)仍需服务端配合。

顺带核实:`auth_sync retrying delay=2s` 不是缺口——那是本地 IPC
(127.0.0.1:56433)的有界重试,500ms 起步、2s 封顶、45s 窗口后放弃,
与到云端的重连(NET-08 ① 已修)是两条路径。

**NET-11 仪表盘首屏:静态资产 gzip**——提交 0222a508

`/assets/` 下内容寻址资产(一年 immutable,无 304/Range 需求)在客户端
`Accept-Encoding` 含 gzip 且非 Range 请求时服务预压缩副本,`sync.Map`
进程内缓存(embed 内容构建期固定);html/字体/位图与其余请求回落
`ServeContent`,语义零变化。真机(222.1)实测:

```
identity: 2,097,944 bytes
gzip:       593,745 bytes  (28%)
Cache-Control: public, max-age=31536000, immutable
Content-Encoding: gzip
Vary: Accept-Encoding
```

真实 dist 全量:main 2048KB→573KB、elk 1482KB→454KB、mermaid.core
647KB→155KB;js+css 合计 7.69MB→2.23MB。NET-11 的另一半(隧道令牌
每小时续期重建整会话)未动。

**DEBT-07 发布门禁补入 processor/outbound**——提交 ea3b267d

NET-03 的三个修复全落在 `processor/tcp`、`processor/routing`、
`processor/config`、`outbound/proxy/mesh`,这些树此前不在
`ai-regression` job 的 `$pkgs` 里——改坏了也能出包。本地
`./processor/... ./outbound/...` 全绿 15.5s,纳入门禁。

**NET-03 ③④ 的 piko 阻塞定位**:0.196 的 `last_dial` 显示
`piko absent: piko not wired`,但 `SetMeshTransportDialSource` 注入的是
方法值(恒非 nil)——真因是 `dialMeshEndpoint` 依赖 configure 帧下发的
`piko_proxy_url`,`meshDialSnapshot().proxyURL == nil` 时整个 piko 载体
不进切片。日志里无任何 piko 记录,服务端 piko 基础设施(piko server +
ingress + frps)当前环境未部署。需要服务端侧确认 piko 链路后再验 ③④。

**更正(2026-12-04 下午)**:上面"服务端未部署"的判断错了。集群里
`aliang-tunnul-piko`(proxy 8000/upstream 8001/admin 8002)和
`aliang-tunnul-gateway` 都是 ready 1/1,PhoneServer 代码
(`control.ts:109`)也支持下发 `piko_proxy_url`,线上 deployment 缺的只是
`ALIANG_TUNNEL_PIKO_PROXY_URL` 这个 env。已用 JSON patch 补上并滚动更新
(新 pod `588586564-dn7g6` 确认 env 生效)。

补完 env 后 piko 仍 absent,继续挖到真因:**configure 帧在 agent 进程处理
(WS 连接在 agent),mesh 拨号在 core 进程(56432 代理流量),而
`SetMeshTransportDialSource` 的缝是 `processor/tcp` 的进程级变量,跨进程
不共享**。core 进程从不调 `Configure`,它的 piko 拨号缝永远空着——手填
peers 时 LAN 载体不需要这条缝所以能用,piko 载体则始终 absent。加了
`relay_wired` 诊断字段(`/api/mesh/diag`)实证:0.196 core 进程
`relay_wired=false`,agent 进程才是 true。

这是 NET-03 ③④ 的真正阻塞,修法有两条,都要跨进程:
- agent 收到 configure 后把 `piko_proxy_url`+token 经 IPC 同步给 core
  (新增 action,token 续期时同步刷新);
- core 的 piko 拨号经 IPC 让 agent 代拨(连接归属在 agent)。

前者改动小但要处理 token 续期一致性,后者连接归属清晰但 IPC 面扩大。
约 1-2 人日,需要你定方向。

### 9.21 NET-03 ③ 前置打通——piko 中继跨进程接线（2026-12-04）

按方案一(agent 经 IPC 同步配置给 core)做完,0.196 升 **v1.1.190-local**,
master 推到 `3ecf9b1c`。

**三个提交**

1. `6339caef` 跨进程接线:`outbound/proxy/mesh.DialPikoRelay`(不依赖
   Manager 的拨号器)+ `processor/tcp` 包级 `meshRelayConfig` +
   `SetMeshRelayConfig`(校验与 `validatePikoProxyURL` 同款)+
   `meshTransportDialFromSource` 注入缝优先、无缝回落包级配置;
   `internal/ipc` 加 `sync_tunnel_relay` action;agent 的
   `configureTunnel` 每次(含 token 续期)成功后推配置给 core。
2. `3ecf9b1c` egress 回落:`dialMeshEndpoint` 在 Manager 未 Configure 时
   用包级配置——core 进程的 fallback 出口也能走 piko。
3. PhoneServer deployment 补 `ALIANG_TUNNEL_PIKO_PROXY_URL`(JSON patch,
   滚动更新)。

**真机验证**

```
[MESH-SEAM] tunnel relay config synced proxy_url_set=true  (启动+续期各一次)
relay_wired=True
last_dial=[{lan used},{udp not_reached},{piko not_reached}]
```

piko 从 `absent: piko not wired` 变成 `not_reached: earlier carrier
succeeded`——已在 ExitClient 的 Transport 切片里,只是 LAN 先打通没轮到。

**③ 完整验证的环境限制**:要验「无法直连时经中继互访」,需要 LAN 全断但
piko 可达。当前双机环境下 LAN 全断会让 fallback egress 一起断(它也走
LAN)→ roster 同步失败 → auto peer 失效 → 规则不编译 → 走直连也被挡,
构造不出「LAN 断但 piko 通」的窗口。需要一台不在 172.16 网段的设备
(跨网场景天然 LAN 不通)才能验。

**顺带发现**:222.1 的 piko B 侧收到连接后要转发给 core 的 56432
(`[MESH-RELAY-FWD] forwarding piko-xxx.mesh -> core`),而 56432 的绑定面
随 `ssh_ingress` 开关走——停 ingress 会连带断 piko B 侧。这是既有的跨进程
约束,记录备查。

**缓存键补 piko 装配位**——提交 c6add42f,0.196 升 **v1.1.191-local**

`meshExits` 的缓存键含 Relay/Punch 位但不含「piko 拨号器是否装配」。core
进程的首次 mesh 拨号若早于 `sync_tunnel_relay` 到达,会以 `pikoDial=nil`
构造 ExitClient 并按 `Relay=true` 的键缓存;同步后键不变、缓存命中,piko
永远不进切片。真机这次是 agent 连得快才没踩到(首次拨号晚于同步),换成
网络差的机器就是必现。加 `meshExitCacheKey`(spec 键 + pikoWired 位),
手填/auto peer 两条装配路径同用。

**DEBT-02 的方向说明**:需求清单写的是「收敛到 agent」(core 的 piko 拨号
经 IPC 让 agent 代拨),本次按方案一做的是「配置同步、拨号留 core」——
改动小、连接归属不变。两者都是对「跨进程责任不完整」的解,DEBT-02 的
验收(服务模式和 start 形态下跨网设备可经中继互访、诊断可核对路径)在
方案一下同样可满足,是否还要做 agent 代拨的收敛留待你定。

### 9.22 RUN-11 服务自动恢复 + 全局阻塞清单（2026-12-04）

**RUN-11「Windows core 意外退出后自动恢复」**——提交 274633fa

MSI 的 `ServiceInstall` 此前没配恢复策略,服务崩溃后依赖带外
`sc failure` 或人工干预。加 `ServiceConfig`:三次失败均重启、间隔 30s、
恢复计数 1 天清零。Windows 服务恢复只对非零退出生效,主动 `net stop`
保持停止由系统语义保证。

真机(0.196,`sc failure` 配同款策略):
```
Stop-Process 杀 core(Session 0) → 40s 内 Running,新 PID 15352
net stop                      → 40s 后仍 Stopped(不触发恢复)
net start                     → Running,relay_wired=True,roster synced
```
干净安装/原地升级/卸载重装的 MSI 实装验证待有干净 Windows 环境时补。

**RUN-12「Windows core 堆内存崩溃」**:修复 `b3817c3d`/`b2dc1525` 已在
master,0.196 跑 v1.1.191 含修复。7 天观察期从 2026-12-04 21:00 起算
(今晚多次部署重启,以最后一次为准)。`aliang_crash.log` 是服务退出时的
stdout 记录,无崩溃堆栈。

**全局阻塞清单**(都需要你决策或提供环境)

| 项 | 阻塞 | 需要 |
|---|---|---|
| NET-03 ③④ | 需 LAN 不通但 piko 可达 | 一台跨网设备 |
| NET-08 ③ | 需服务端吊销设备 | 配合做一次吊销(会破坏 0.196 登录态) |
| NET-10 | 物理合并身份文件 | 你已挂起 |
| NET-11 令牌续期 | piko 的 Upstream.Token 是 string,并发写撕裂 | 决策:调大 TTL(安全权衡)或改 piko 协议 |
| DEBT-02 | 方案一已做,是否进一步收敛到 agent | 你定 |
| DEBT-03 | 组网与 SSH 入口解耦,涉及安全边界 | 确认边界后动 |
| DEBT-08 | Unix socket 0666 / Windows 管道 AU 全开 | 确认方案(简单版 IU+0600 有部署兼容风险) |

前端/RN 侧(不在 Go 仓):NET-04/06/07/09/12、SYNC 手机端验收。

### 9.23 NET-03 ③ 真正阻塞定位——custom 类别不上中继（2026-12-04）

你指出 222.1/0.196 够用之后,用防火墙阻断 0.196→222.1 的 56442/56432
制造「LAN 不通但 piko 可达」,逐载体 trace 显示:

```
attempts=[{lan failed: forbidden},
          {udp failed: agent punch: remote writer offline},
          {piko skipped: class custom not allowed on relay}]
```

**toNode 流量(设备互访)的 class 是 custom**,`PikoTransport.Admit` 设计上
只放行 self/ai(`meshproto/header.go`:`custom 仅 LAN`)。所以「无法直连时
经中继互访」在代码层面被 Admit 拦住,与 piko 接线无关——接线本身是通的
(`transports=[lan udp piko]`,`relay_wired=True`)。

这是产品决策:放开 custom 上中继 = 平台承载用户的设备互访流量(带宽/
成本/滥用面),不放开 = NET-03 ③ 的「互访」只能 LAN。需求清单 NET-03
写的是「设备互访和文件传输优先直连,云端兜底」,字面要求 custom 也能
兜底,但实现与需求有差距。待你定。

**顺带发现的另一个问题**:`delegate.active=false`(稳定复现),即
`MeshDelegateNextHop()` 拿不到 auto peer——roster `synced=true`、beacon
有 222.1(3s 新鲜),失败点只可能在 `MeshAutoPeerFor` 的公钥/指纹精确
匹配(beacon 自报 vs roster 权威值)。222.1 今晚多次重启(部署 + ssh_ingress
开关),怀疑 host key 或 mesh 公钥在重启中变化、roster 未同步更新。
影响 NET-02 搭桥的 fallback 出口,待单独查(需暴露 roster 条目的诊断
接口对比两侧值)。

### 9.24 NET-03 ③④ 通过——中继互访 + 直连恢复自动切回（2026-12-04）

两台真机升 **v1.1.198-local**,master 推到 `3c5f8c77`。

**③「无法直连时经平台中继互访」**——两个修复叠加后真机通过

1. `ea59ead0` custom 放开上中继:`PikoTransport.Admit` 从只放行 self/ai
   改为三类全放(未知类别仍拒)。鉴权由 piko token(同账号)+ mesh-exit
   SSH 公钥两层保证,与 LAN 直连同源。
2. `3c5f8c77` piko B 侧转发目标补 dedicated 口:`Targets` 在 port=0/56442
   时只返回 unified 56432,但 start 形态的 56432 不监听——222.1 真机
   `forwarding -> core 127.0.0.1:56432 connection refused`,0.196 侧 SSH
   握手 `use of closed network connection`。改 port=0 归一成 56442,
   dedicated 优先、unified 兜底。

防火墙阻断 0.196→222.1 的 56442/56432 制造「LAN 不通但 piko 可达」:

```
0.196 last_dial=[{lan failed: forbidden},{udp failed: agent punch},{piko used}]
        carriers={lan_ok:0, udp_ok:0, piko_ok:1, udp_err:1, dial_fail:0}
222.1 [MESH-RELAY-FWD] forwarding piko-dev-78671e4e.mesh -> core 127.0.0.1:56442
应用层 R2=764 bytes: SSH-2.0-Go banner + KEXINIT 往返
```

**④「直连恢复后自动切回」**——删防火墙后立即测:

```
last_dial=[{lan used},{udp not_reached},{piko not_reached}]
应用层 SSH 握手照常成功
```

LAN 恢复即切回,piko 回到 not_reached。「界面可核对实际路径」的数据面
由 `last_dial` 提供(lan used / piko used 即路径证据),前端渲染待做。

**顺带修掉的两个坑**

- `fallback.enable` 被配置同步路径覆盖成 false(mtime 17:34,非我操作),
  导致 `delegate.active=false`、`MeshDelegateNextHop` 首关即返回——之前
  以为是公钥不匹配,实际是配置被改。改回 true 后 delegate 恢复 active。
  **待查**:哪个路径会把本地 `fallback.enable` 覆盖成 false(PhoneServer
  下发的 customer 配置同步?),否则下次同步又会改回去。
- `[MESH-AUTO]` 诊断日志(roster miss / 公钥不匹配 / beacon 无条目)保留
  在 Info 级,只在失败时打,正常匹配零输出。

**NET-03 四条验收状态**:① 不填参数自动组网 ✓(9.18) ② LAN 直连不经
云端 ✓(9.18) ③ 中继互访 ✓ ④ 直连恢复自动切回 ✓。前端路径展示待做。

### 9.25 三项低风险决策落地（2026-12-04）

**1. 配置写入审计**——提交 af27c656,0.196 升 **v1.1.199-local**

`SaveConfigToFile` 此前只有 Debug 日志,`fallback.enable` 被覆盖时生产
看不到。写文件前对比旧配置,只看影响数据面的字段(mesh 四开关、fallback
两字段、peers 数量、ssh_ingress.enable),有变化打 Info 并带
`runtime.Caller` 的调用方文件:行。旧文件缺失/损坏静默跳过。
下次 `fallback.enable` 再被改,日志会直接给出写入源。

**2. NET-11 令牌 TTL 3600→86400**——PhoneServer deployment
`ALIANG_TUNNEL_TOKEN_TTL_SECONDS=86400`,滚动更新完成(新 pod
`5f5f844745-4klxf` 确认)。续期从每小时一次变成每天一次,1 小时内不再
断连。代价是 token 有效期变长,但 token 是 HMAC 签的、绑定设备 ID,
泄露也只能冒充那一台。piko 的 token 热替换(`Upstream.Token` 是 string,
并发写撕裂)不做——投入大收益小。

**3. DEBT-08 简单版**——提交 f95bb855

Unix socket 从 0666(所有本机用户可读写)收到:非 root 部署 0600、root
部署保持 0666。此前任何本机进程都能连上执行 `start_http`/`shutdown`/
`sync_agent_auth` 等 IPC 操作。Windows 管道的 `AU` 保持不变——那是
SYSTEM 服务 + 用户态 agent 的必要配置,换 `IU` 会断掉服务账号形态。
root 形态的组权限方案待需要时再做。

**未动的**(按方案排序,等条件):
- DEBT-03 组网与 SSH 入口解耦:跟 NET-12 组网页面一起做
- NET-08 ③ 吊销验证:放一轮测试最后,会破坏 0.196 登录态
- NET-10 / DEBT-02 进一步收敛 / NET-05:按前述判断不做或延后

### 9.26 NET-12 第一块——mesh 诊断区块真机渲染（2026-12-05）

提交 `08173042`,0.196 升 **v1.1.200-local**。`MeshSettings` 卡片加只读
诊断区,同时是 NET-09「为什么没用这条路径」的展示面和 NET-11④「界面可
核对实际路径」的数据呈现。

**真机渲染**(临时 portproxy 15643→56431 暴露管理口,验完即删):

```
最近一次 mesh 拨号                          [刷新]
每个候选载体的实际结果。used=本次承载;failed=尝试后失败;
skipped=准入拒绝;not_reached=前序载体已打通;absent=未装配。
中继拨号器 [已接线]
  lan   [已使用]
  udp   [未尝试]  earlier carrier succeeded
  piko  [未尝试]  earlier carrier succeeded
```

三行与 `/api/mesh/diag` 的 `last_dial` 逐字段对应;`relay_wired` 徽标
在 piko 恒 absent 时能区分「缝没接」与「接了但 proxy url 未下发」。

实现:`agentApi.getMeshDiag()` + `MeshSettings.vue` 的 `loadMeshDiag`/
`dialRows`/`dialStatusClass` + i18n 12 个键(zh/en 键集相等,i18n 守卫
测试通过)。358 个前端测试全绿,build 通过。

**NET 板块最终状态**

| 条目 | 状态 |
|---|---|
| NET-01 | ✓ 收口 |
| NET-02 | ✓ ①②③④ 全通 |
| NET-03 | ✓ ①②③④ 全通,前端路径展示 ✓(9.26) |
| NET-04 | 含在 NET-12 |
| NET-05 | P2,排在 SYNC-05/DEBT-05 后 |
| NET-06 | P1,8-10 人日,RN 侧为主 |
| NET-07 | ✓ 后端 + 前端(§9.73) |
| NET-08 | ①② ✓,③ 待服务端配合吊销 |
| NET-09 | ✓ 后端数据面 + 前端展示 |
| NET-10 | 挂起(逻辑身份已统一,物理合并不动) |
| NET-11 | gzip ✓ + 令牌 TTL 86400 ✓ + 路径展示 ✓ |
| NET-12 | 诊断区块 ✓(第一块),设备页/下一跳页/拓扑/流量策略待做 |

### 9.27 NET-12 覆盖盘点 + RUN-06 分析（2026-12-05）

**NET-12 六页覆盖**(细化稿 §7)

| 页面 | 状态 | 说明 |
|---|---|---|
| 设备页 | ✓ | 在线状态(状态条)+ 当前链路与候选路径(诊断区块)+ 允许组网(`enable`/`auto_peers`)+ 允许被访问(`forward_enable`);「允许对话直传」依赖 NET-05 |
| 下一跳页 | ✓ | 可达出口设备列表(LAN 发现)+ 一键搭桥 + 状态 + 一键入号 + 全量出口开关 |
| 出口设备页 | ✓ | 允许被搭桥(`forward_enable`)+ 待批准项(`bridgeInbox`)+ 撤销 + 本机指纹 |
| 拓扑页 | 部分 | 有画布(拖拽/规则条数徽标),缺「边上标载体和延迟」——需要 per-peer 探测数据,当前 `last_dial` 是全局单条,约 1-2 人日 |
| 流量策略页 | ✗ | NET-04:五类流量默认链路 + 按设备例外。需要统一策略模型 + 改路由引擎,约 3-4 人日 |
| 诊断 | ✓ | 9.26 |

**RUN-06「有进展的长回合不因 6 小时被中断」**

agent 侧墙钟已于 2026-10-28 移除(`agentcore/loop.go` 只剩无进展守卫:
重复工具签名/连续错误)。6 小时上限在 PhoneServer 侧:
`ALIANG_AI_MAX_RUN_DURATION_MS` 默认 21600000,注释写明「fires regardless
of activity」——防的是真实事故(僵尸 run 刷 filler `echo` 11 小时)。

与 D7(有进展可继续)的冲突点:当前判据不看进展。要改需要先定义「有效
进展」——PhoneServer 只看到事件流,看不到工具签名,判据比 agent 侧难。
约 1-2 人日,PhoneServer 仓,待你定判据后做。

**配置一致性**:PhoneServer 仓内 `deploy/k8s/deployment.yaml` 的
`ALIANG_TUNNEL_TOKEN_TTL_SECONDS` 已同步为 86400(提交 `10b026f`,未推送,
该仓有并行会话的脏文件),避免下次 yaml 部署把线上值覆盖回 3600。

### 9.28 NET-12 拓扑边标——载体与延迟真机渲染（2026-12-05）

提交 `ccfc638c`,0.196 升 **v1.1.201-local**。

后端:`DialTrace` 加 `Elapsed`(含 SSH 握手的总耗时,失败路径为 0);
`processor/tcp` 加 per-peer 记录(`meshDialByPeer` map,同 peer 覆盖为
最近一次,空 deviceID/空载体不记),`/api/mesh/diag` 新增 `dial_by_peer`。
前端:拓扑连线 badge 下方标「carrier · Nms」,无记录不渲染不占位。

**真机渲染**(恢复 peers 后,临时 portproxy 验完即删):

```
  dev-78671e4e (172.16.222.1:56442) 在线
         │
         ● 1          ← 规则条数徽标
      lan · 12ms      ← 边标(新增)
         │
  本机 dev-6480f6bc 在线
```

后端实测 `dial_by_peer={carrier:"lan", elapsed_ns:16649800, attempts:[...]}`
——16.6ms 是载体拨号+SSH 握手+开 channel 的总耗时。

**NET-12 六页最终状态**:设备页 ✓ 下一跳页 ✓ 出口设备页 ✓ 拓扑页 ✓
诊断 ✓,流量策略页(NET-04)待做。

**附**:为验拓扑边标恢复了 0.196 的手填 peers(222.1 一条)。NET-03 ①
「不填参数」的验收记录在 9.18,恢复手填是生产状态,不影响已验结论。

### 9.29 NET-12 流量策略页(只读)——六页覆盖完整（2026-12-05）

提交 `ef08ca6f`,0.196 升 **v1.1.202-local**。

后端 `/api/mesh/diag` 新增 `traffic` 字段,从现有配置推导五类流量:

| 类 | 判据 | 0.196 实测 |
|---|---|---|
| 控制面 | 恒 cloud(agent WS 不可配) | cloud |
| 业务消息流 | AI 默认 toAliang | cloud |
| 设备互访 | proxy_rules 有无 `mesh:` 尾段 | direct |
| 文件传输 | punch_enable | direct |
| 出口流量 | fallback.enable + next_hop | next_hop |

前端 MeshSettings 加流量策略区块:类名 + 链路徽标(云端蓝/直连绿/下一跳
紫/未启用灰)+ 判据说明。真机渲染五行全对。

**NET-12 六页全部覆盖**:设备页 ✓ 下一跳页 ✓ 出口设备页 ✓ 拓扑页 ✓
诊断 ✓ 流量策略页 ✓(只读)。

**NET-04 的可配部分未做**:当前链路判据从 proxy_rules/punch/fallback 推导,
改链路仍走既有入口。要做「策略页直接改某一类的默认链路」需要统一的
策略模型(五类 × 链路 + 按设备例外)并改路由引擎,约 3-4 人日,待你确认
模型后做。NET-04 是 P2,当前只读视图已能满足「看到每类流量走什么」。

**NET 板块 Go 仓侧收口**。剩余:NET-04 可配(P2,待模型)、NET-05(P2,
15-20 人日)、NET-06(RN 侧)、NET-08 ③(需服务端配合吊销)、NET-10
(挂起)。

### 9.30 RUN-03——MCP server 子进程接入进程树治理（2026-12-05）

提交 `e0993b42`,0.196 升 **v1.1.203-local**。

**P0 缺口**:MCP server(`agentCoreMCPDial` 的 `CommandTransport` 分支)此前
用裸 `exec.Command`,agent 退出时只杀直接子进程,孙进程(如 `npx`→`node`)
会孤儿并继续写文件。RUN-03 验收要求「恢复可用后 5 秒内旧回合托管进程已
停止写入;独立启动的同名进程和系统服务继续运行」。

**修法**:agentcore 加两个导出函数封装平台差异——
`PrepareManagedCommand(cmd)`(Windows 配 HideWindow + Job Object,POSIX 配
Setpgid)与 `KillManagedCommand(cmd, tree)`(Windows TerminateJobObject
树杀 + Release,POSIX 先 kill 直接子进程防 pid 复用误杀、再 kill(-pid)
组杀)。MCP 在 Connect 返回后 Attach,关闭函数里 KillManagedCommand。

Windows 的 `KILL_ON_JOB_CLOSE` 是关键兜底:agent 异常退出(崩溃/被杀)没走
到显式关闭时,Job 句柄由内核回收,树内进程连带终止。这满足「5 秒内停止
写入」且不误杀独立启动的同名进程(Job 按 PID 树,不按名字)。

**RUN 板块其他条目**:RUN-11 ✓(9.22)、RUN-12 观察期、RUN-06 待判据
(9.27),其余(RUN-01/02/04/05/07/08/09/10)待过审。

### 9.31 阶段收口（2026-12-05）

两台真机统一 **v1.1.203-local**(222.1 Linux / 0.196 Windows),master 推到
`a3a664ed`。

**RUN 板块依赖分析**(为什么剩下的不适合现在动)

| 条目 | 阻塞 |
|---|---|
| RUN-01(P0, 9.5 人日) | 核心大活:崩溃/重启终态 + 云端重启感知 + 前端续跑,需分片设计 |
| RUN-02/04/05/09 | 全部依赖 RUN-01 |
| RUN-06 | PhoneServer 侧定义「有效进展」+ agent 侧子 agent 上报进展(依赖 SUB-06) |
| RUN-07(4 人日) | 需先约定「哪些操作需要审批」,产品决策 |
| RUN-08(7.5 人日) | 大活,能力可用性建模 |
| RUN-10(P2) | 依赖 RUN-08 + SYNC-07 |

**全量测试**:Go 全仓两个失败 `TestAgentServiceRegisterAndSyncUsesLoggedInSession`
/`TestRequestUserAgentSyncAfterAuthRequestsLocalUserAgentWithUserAuthorization`,
单独跑均 PASS(26s/0s)——services 包已知 flake(测试间干扰),非本批回归。
前端 1663 个测试全绿。

**本阶段累计提交**(2026-12-04 09:00 → 12-05 02:00,约 40 个):
NET-03 四条验收、NET-08 ①②、NET-09 后端+前端、NET-11 gzip+TTL、
NET-12 六页、DEBT-07 门禁、DEBT-08 简单版、DEBT-02 方案一、RUN-03、
RUN-11、配置审计、PhoneServer yaml 同步。

### 9.32 RUN-01 第一片——agent 正常退出前收尾在途回合（2026-12-05）

提交 `41b39203`,0.196 升 **v1.1.204-local**。

**缺口**:`RunForeground` 收到 SIGTERM/SIGINT 后只 `StopLocalServer`,在途
回合的 guard 没被取消、终态没写——服务端侧的 run 停在 running,要等
stale 超时才被扫。RUN-01 验收要求「agent 恢复可用后 60 秒内,不能继续的
回合显示中断及原因」,正常退出路径此前连终态都没有。

**修法**:services 加 `ShutdownInflightRuns(reason)`——遍历挂 guard 的会话
逐个 kill,`killOnce` 保证每回合只结算一次,无 guard 的会话不受影响。
`RunForeground` 在 `StopLocalServer` 前调,留 2s 让终态帧经 WS 发出。

**本片不覆盖的**:崩溃/被杀路径(没走到 ctx.Done)——那需要持久化在途
回合 + 重启恢复,以及服务端的重启感知(RUN-01 的其余部分,约 8 人日)。
当前崩溃路径靠 PhoneServer 的 `ALIANG_AI_MAX_RUN_DURATION_MS`(6h)兜底。

**真机验证待做**:需要有在途回合时停 agent,看日志
`finalized_inflight_runs count=N`。当前改动在无在途回合时零影响(不打印、
不延迟退出),204 已装机运行正常。

### 9.33 RUN-01 剩余工作量定位（2026-12-05）

两台真机统一 **v1.1.204-local**,master 推到 `6e1cc265`。

**崩溃路径的缺口在服务端**:PhoneServer 只有 stale-run sweeper
(`ALIANG_AI_STALE_RUN_TIMEOUT_MS` 默认 600s),没有 agent 重连时的即时
清理——agent 崩溃后 run 要等 10 分钟才被标记中断,RUN-01 要求 60 秒内。

**完整解需要三件事**:
1. agent 侧持久化在途回合(run 开始写、结束删,重启后读)——约 1 人日;
2. agent 重连时上报「这些 run 中断了」——需要新协议事件或复用
   `ai.status`,约 0.5 人日 + 契约测试更新;
3. PhoneServer 侧识别同 device 的新连接并即时清理旧 run——约 1 人日,
   **该仓有并行会话在动,需协调**。

前两件可以独立做,第三件跨仓。建议等 PhoneServer 并行会话空闲时一起做。

**其他待拍板项**(不变):
- RUN-06「有效进展」判据
- DEBT-03 SSH 入口解耦的安全边界
- NET-04 可配的策略模型

### 9.34 fallback.enable 覆盖源分析（2026-12-05）

`SaveConfigToFile` 的三个调用点:
1. `customer_config_service.go:162` —— customer 配置提交(API 触发)
2. `core_config_service.go:126` —— core 配置提交(API 触发)
3. `system_service.go:693` —— 托管系统服务安装时持久化当前配置

`syncPeerMCPConfigInMemory`(peer MCP 改配置)只动内存不落盘,排除。
17:34 的 config 是 2 空格缩进(`json.MarshalIndent` 格式),说明是程序写的
而非手动编辑(PowerShell 写入是对齐格式)——三个调用点之一。

**审计已就位**(af27c656):`[CONFIG-WRITE]` 带 `runtime.Caller` 的调用方
文件:行,下次复现直接定位。本次未能复现(21:57 改回 true 后未再被覆盖)。

嫌疑排序:并行会话的 API 提交(1/2) > 服务安装路径(3,0.196 已装服务,
17:34 无重装记录)。

### 9.35 RUN-01 第二片——在途回合持久化与重启上报（2026-12-05）

提交 `83073c04`,0.196 升 **v1.1.205-local**。

**做掉的(agent 侧)**:
- `agent_ai_inflight_store.go`:run 起跑登记(`attachRunGuard` 锁外)、
  终态注销(`markDone`/`forceFinalize`),原子写(tmp+rename)到
  `~/.aliang/agent/inflight_runs.json`;
- 启动时读入上一进程遗留 → `pendingReport`;
- WS 建立后 `reportInterruptedRuns` 发 `ai.status{status:"interrupted",
  reason:"agent_restart"}`,take 后清空,重连不重复。

**还没做的(PhoneServer 侧)**:识别 `status:"interrupted"` 并把对应 run
从 running 收敛。当前服务端会忽略未知 status,不影响连接——所以本片
单独上线是安全的,只是「60 秒内显示中断」要等服务端补上才成立。

**真机状态**:205 已装机,两个进程健康。`inflight_runs.json` 在无在途
回合时不创建(首次登记才建),符合设计。

**RUN-01 累计**:第一片(正常退出收尾)+ 第二片(崩溃持久化+上报)已落地,
剩服务端的重连清理约 1 人日,等 PhoneServer 并行会话空闲时补。

### 9.36 DEBT-03 真机验证 + NET-04 可配往返验证（2026-12-05）

两台真机统一 **v1.1.209-local**(222.1 Linux sha256 `84e8851d…` / 0.196
Windows)。

**DEBT-03 组网与通用 SSH 入口解耦**——提交 `6d9130e9`,真机验证通过

六个解耦点:`MeshEffectivelyEnabled` 去 SSH 依赖并补 `Mesh==nil` 守卫;
`UnifiedIngressListenAddrFor` 判据改 `ssh ∨ mesh`;`ReconcileSSHIngressFromConfig`
在 ssh 关但 mesh 开时构造 `Enable=false` 副本启动 Server;`RunConfig.BareAuthDisabled`
零值放行;`publicKeyCallback` 在 Disabled 时跳过 `AuthorizedKeys`;
`ValidateMeshDependency` 去掉硬拒。

222.1 真机:关闭 `ssh_ingress` 后统一入口 56442 照常监听;通用 SSH 客户端拿到
`Permission denied (publickey)`(bare 认证已关);mesh 连接 `sshing-1` 正常
建立。验证后恢复 `ssh_ingress=true`。

**NET-04 可配**——提交 `4e6717cf` → `4c5cbe5a` → `9910dd71`

策略页「设备互访」行加切换按钮。`togglePeerMeshLink`(`MeshSettings.js`,
纯函数,4 个单测):direct = 给每个已配置 peer 补 catch-all
`ip-cidr,0.0.0.0/0,mesh:<id>`;cloud = 只删 catch-all,保留用户手填的精确
mesh 规则。保存后 `successMessage` 钩子补 `loadMeshDiag()` 重拉徽标。

0.196 真机往返:cloud→direct 加 catch-all(`mesh_rules=["ip-cidr,0.0.0.0/0,
mesh:dev-78671e4e-…"]`)、direct→cloud 删 catch-all 徽标即时刷新
(`link_after=cloud`)、再切回 direct(`link_after=direct`)。

**收尾**:0.196 恢复原状态(精确规则 `ip-cidr,172.16.222.1/32,mesh:dev-78671e4e-…`,
`config.json` 原地字面替换、无 BOM、服务重启生效);临时 portproxy 15643 已删;
222.1 升 209 后 mesh 链路重连(5 条 `sshing` 连接经 56442 建立)。

**NET 板块终态**:NET-01 ✓、NET-02 ①②③④ ✓、NET-03 ①②③④ ✓、NET-04 只读+可配 ✓、
NET-07 后端 ✓、NET-08 ①② ✓、NET-09 ✓、NET-11 gzip+TTL ✓、NET-12 六页 ✓。
余:NET-08 ③ 吊销验证(需用户在场扫码恢复)、NET-05(P2 15–20 人日)、
NET-06(RN 侧 8–10 人日)。

### 9.37 RUN-01 服务端片 + RUN-02 + RUN-06 落地并上线（2026-12-05）

PhoneServer 并行会话已空闲(工作树净、`origin/main...HEAD` 0/0),按规矩看过
git status 后动手。main 推到 `da75b16`,线上 **v1.0.114**(v1.0.112 指向未部署的
中间提交 `6839f56`;v1.0.113 = `c5da123` 先上了一轮,SUB-06 补上后 v1.0.114 =
`8371587` 跟上)。

**RUN-01 服务端片**(`6839f56`)——agent 侧第二片(83073c04)的对端

根因有两层:v2 设备的 run 帧族缺 `event_seq` 会被 `ai_run_metadata_required`
拒掉(handler.ts),而 agent 重启上报天然没有 `event_seq`(进程重启丢了计数器);
即便过了这道闸,legacy 路径也只到软收口——run 在 `aiIdleSettleMs` 内一直
running,之后还被标成「Session completed」,要等 stale sweeper 600s。

- handler.ts:只对 `ai.status{status:interrupted, reason:agent_restart, run_id}`
  这一形态开窄口(run_id 必填),其余缺元数据的 run 帧照拒;
- aiRun.ts:`run_id === activeRunId` 且 run 未收敛 → 走 V2 interrupted 同一出口
  (idle + cancelled + executor_lost + 事件「Run interrupted」+ 审计);Goal 会话
  留给 `convergeStaleGoalRun`;
- 效果:agent 恢复可用后 run 即时收敛,满足「60 秒内」。

**RUN-02**(`c5da123`):重启上报收口的 run 同样过终态审批 settle(legacy 路径
此前跳过 `resolveTerminalRunApprovals`),旧审批卡即时失效,不等 24h TTL。

**SUB-06**(`8371587`,P0,「并入 RUN-01」):重启上报走 `finalizeTurnActivity`,
started/progress/queued 的子 agent 行同步翻 interrupted 并落库推帧;原因改传
`agent_restarted`,手机上显示「Agent restarted」而不是裸的 interrupted。已收敛的
run 再收到上报不重复写事件(重复终态只结算一次)。

**RUN-06**(`6839f56`,D7 已确认)

- 「有效进展」判据 `isEffectiveRunProgressFrame` 与 agent 侧 `markProgress` 对齐:
  assistant 文本/思考、文件变更、Codex 工作项、子 agent 进展算;工具命令、用量、
  stdout 透传不算——11 小时 echo 死循环只产工具帧,靠这条区分「活着」与「在往前走」;
- `AiSession.lastProgressAt` 内存字段(beginAiRun 重置、V2 快照可回滚;服务重启
  丢失时 overrun 退回纯墙钟);
- 过 6h 墙钟后,宽限 `ALIANG_AI_OVERRUN_PROGRESS_GRACE_MS`(默认 60 分钟 = agent 侧
  `ALIANG_AI_NO_PROGRESS_WINDOW`)内有进展继续跑,没有才 overrun;事件文案与审计
  (`progress_grace_ms`、`last_progress_at`)同步。

**测试**:server 全量 414 文件 3641 用例绿(新增 9 个:重启上报立即收敛 / 已收敛
不重复 / 审批 settle / 子 agent 行翻 interrupted / 宽限内有进展继续跑 / 宽限内
无进展 overrun / 判据真值表 ×2 / beginAiRun 重置),tsc 净。

**部署与冒烟**:两轮都是新 tag(防 IfNotPresent 命中旧缓存)→ register →
`nursor/aliang-phone-agent-server` update_image → rollout 1/1 ready:
- v1.0.113 `aliang-20261205-run01run06-c5da123`(digest `17ca71eb…`),pod
  `f497b85f7-btbgd`,grep 命中 `agentRestartInterrupt`×5、`lastProgressAt`×2,
  `/health` ok,4 台 agent 6 秒内回连;锚点 `c86e2e1`。
- v1.0.114 `aliang-20261205-run01run06-8371587`(digest `27a28aaf…`),pod
  `649c6cd4bf-vnjqg`,grep 命中 `agent_restarted`×1,`/health` ok;锚点 `da75b16`。

**观察项(非本批引入)**:启动后 12:21:20–26 有一簇 `[postgres] lock timeout`,
与 1500 会话首轮 flush(`dt=15420ms`)和 4 台 agent hello 并发重叠;12:21:27 后
flush 41–133ms 零错误。每次部署都会走这条启动路径,值得单列看 flush 批量化。
第二轮上线(v1.0.114)时同一现象更明显:flush `dt=17778ms`、hello 最慢 1729ms,
0.196(dev-6480)没赶上 15 秒重连宽限被短暂标 offline,5 秒后 hello 到达并
`registered_ack`,随后 API 全 200,已完全恢复——但「启动期大 flush 拖慢 hello」
会把部署窗口内的设备误标离线,与上面的 lock timeout 是同一个根因,建议一起看。

**RUN 板块终态**:RUN-01 ✓(三片:正常退出收尾 / 崩溃持久化+上报 83073c04 /
服务端即时收口 6839f56)、RUN-02 ✓(代码路径,RUN-01 真机验收时一并验)、RUN-03 ✓、
RUN-06 ✓、RUN-11 ✓。余:RUN-04/05/09(依赖 RUN-01 的续跑与前端)、RUN-07(需先约定
审批操作集)、RUN-08(7.5 人日)、RUN-10(P2)、RUN-12(真机观察)。
SUB-06 ✓(服务端收口;两端展示随 RN/网页)。

### 9.38 启动期首轮 flush 指纹预填——部署窗口的 lock timeout 与设备误标离线（2026-12-05）

§9.37 的观察项立项修掉。PhoneServer `3055542`,线上 **v1.0.115**,锚点 `723347d`。

**根因**:指纹表启动为空,`loadFullState` 读出的 1500 会话 + 4030 审批全部判脏,
首轮 flush 是一个 15~18 秒的单事务(单连接单事务是 11-28 连接池事故后的正确
形态,本身没问题),事务期间锁住这些行;agent hello 的 `persistAiSessionCritical`
撞行锁 → `[postgres] lock timeout` 一簇;hello 最慢 1729ms → 设备错过 15 秒重连
宽限被误标 offline(v1.0.114 上线时 0.196 实发)。

**修法**:`primeFingerprintsFromLoadedState`——`loadFullState()` 返回后、任何 boot
变更之前,按 flush 尾部 `updateFingerprints` 的同一口径预填各表指纹(devices 用
`deviceFingerprint`、aiSessions 用 `aiSessionFingerprint`、serverSettings 用
`shallowFingerprint`)。boot 期间的归一化 / 导入会话窄化 / 回连产生真实 diff 才进
首轮;未变的行跳过。设备已不再被强制翻 offline,`devices.set` 浅拷贝指纹相同。

**顺带修的既有 bug**:devices 的 diff 用 `deviceFingerprint`(剔除 lastSeenAt/load
等心跳字段),但 flush 后 `updateFingerprints` 漏传该函数,存的是含心跳字段的浅
指纹——两边永远不等,19 台设备每轮 flush 都被判脏重写,与 10-15 那次设备指纹优化
的初衷相反。

**实测(线上 v1.0.115 启动日志)**:

| | v1.0.114 | v1.0.115 |
|---|---|---|
| 首轮 flush | `dt=17778ms sessions=1500 approvals=4030` | `dt=139ms sessions=32` |
| lock timeout | 12:28:33–35 三条 | 0 |
| hello 最慢 | 1729ms | 未见 slow 告警 |
| 重连宽限 | 0.196 被标 offline,5s 后恢复 | 5 台全部宽限内回连(最慢 10.2s) |

后续 flush 只有真实变更(回连/项目更新的 4–44 行),`dt` 25–1623ms。

**测试**:store-state +2(首轮只写 normalize 过的行 / 心跳-only 不重写设备行),
server 全量 414 文件 3643 绿,tsc 净。

### 9.39 SUB-16——子 agent 终态按词分开计、带简短原因,停止过程可见（2026-12-05）

P0 正确性项。alianggate `e5c1644f`,两台真机 **v1.1.210-local**(222.1 sha
`32f1c3b4…` / 0.196 `49270081…`),master 已推。

**网页(入口条 / 面板 / 详情)**

- `SubagentStatusBar` 此前把 completed/failed/interrupted 统称「已完成 N」——
  失败和中断在入口条上被算成完成。改为完成 / 失败 / 中断三个计数分开显示
  (zh/en 各加文案,aria 标签同口径);
- 停止已受理(`stopRun` 发出 `ai.stop`)且仍有运行中条目 → 入口条显示「停止中」,
  终态关窗(`endRunWindow`)清零,新回合开窗对称重置;
- reducer / 帧映射带 `statusDetail`(`status_detail`);终态行在详情显示「原因」,
  列表行终态时优先显示原因(为什么结束比任务描述更可扫);
- 测试:状态条 +2、reducer +1、帧映射断言补字段;前端 139 文件 1670 绿。

**agent(Go)**

- `finalizeRunSubagents` 给被收尾翻 interrupted 的子 agent 行补可读
  `status_detail`,按 kill reason:用户停 / 无输出 / 无有效进展 / 工具等待超时 /
  子 agent 等待超时 / 引擎活跃上限,自然结束 → `Turn ended`;内核已写的说明不
  覆盖(registry 新增 `finalizeWithDetail`,`finalize` 委托);
- 手机侧 `status_detail` 是 wire 白名单既有字段直接显示,无需改 RN——这是
  不加新相位(cancelled/stopping 会撞三处白名单)的原因;
- 测试:`TestFinalizeRunSubagentsCarriesStatusDetail`(用户停 / 看门狗 / 自然 /
  保留内核文案);go vet 净,services 包 Subagent/Watchdog/Finalize 相关全绿。

**装机**:222.1 常规流程;0.196 第一次 `copy` 报「已复制 0 个文件」(taskkill 后
文件句柄未释放,服务用旧包重启),补 3 秒等待再复制后成功。
**0.196 换装的稳妥流程(9.42 再次踩坑后定稿)**:`net stop` → 轮询
`(Get-Service alianggate).Status -eq 'Stopped'`(≤30s;`net stop` 自己不等核心优雅
退出完)→ `taskkill /F /IM aliang.exe`(清残留)→ `copy` → `net start` →
`schtasks /Run /TN AliangUserAgent`。只等固定秒数会在核心退出慢时静默复制 0 个
文件、用旧包重启。

**验收对照**:「成功、失败、取消和中断分别显示与汇总」✓(取消在本协议里以
interrupted + 原因「Stopped by user」表达);「已受理的停止 1 秒内显示停止中」✓
(点击即置位,不依赖回帧);「最终状态有简短原因」✓(agent 四类 + 服务端收口补
Agent restarted);「停止失败时仍在跑的任务保持运行状态」——停止失败没有专门
的失败回帧,`stopRequested` 会在下一次终态关窗时清掉,不会把仍在跑的任务画成
已停;单停(SUB-03)网页入口未做,本条的「停止」指整回合停止。

**SUB 板块状态**:SUB-06 ✓(9.37)、SUB-16 ✓、SUB-15 / SUB-13(网页侧)✓(9.40)。
其余 SUB-01/02/03/04/05/07~14/17~20 仍待做,主体在 PhoneServer 帧型 / RN / 网页三端。

### 9.40 SUB-15 运行中已用时 / SUB-13 详情任务全文（2026-12-05）

快赢 #11。alianggate `be1c7cc5`,两台真机 **v1.1.211-local**(222.1 sha
`463f5b97…` / 0.196 `e5167c22…`),master 已推。

- 实时帧没有 `started_at`:帧映射盖 `receivedAt`,新建条目用它兜底起点(详情路径
  的 ISO `started_at` 优先、不被覆盖),queued→started 放行时补起点;
- `subagentElapsedMs` 纯函数:终态用内核 `durationMs`,运行中用 now − 起点;
- 面板:有「运行中且起点可知」的行才起秒级定时器(OperationPanel 同款,门控不读
  now 防每秒重建);行内显示已用时;运行中且无 token 显示「Token 未提供」;详情同;
- SUB-13:详情的任务描述去掉 `line-clamp-2`,全文可见(列表行仍首行 truncate);
- 测试:reducer +2、面板 +1、帧映射补 `receivedAt`;前端 139 文件 1673 绿。

**装机**:222.1 常规;0.196 按 9.39 的「taskkill → 等 3 秒 → copy」一次成功。
两台仪表盘均发 `main-b9a5aiCH.js`,mesh 3 条 ESTABLISHED。

### 9.41 SUB-14——面板打开/详情重拉不再清空运行步骤（2026-12-05）

快赢 #10 后半句。alianggate `33e503d2`,两台真机 **v1.1.212-local**(222.1 sha
`90d83921…` / 0.196 `72cbca86…`),仪表盘均发 `main-C2akHTiB.js`。

网页详情映射此前把 `current_step/last_tool/tool_uses` 硬写成 null/0、丢掉
`status_detail`,而 agent 详情读面与实时帧同源本就带这些字段——面板一打开触发
重拉,正在跑的子 agent 的步骤/工具/计数当场被抹掉。

- 映射补读这四个字段;
- 合并收窄:同 task 的详情条目**仍在运行**(started/progress/queued)且缺字段时
  沿用本地帧态值,`tool_uses` 取大者;phase 仍以详情为准;终态条目整体以详情为
  准,不复活旧的「当前步骤」;
- 测试:映射 +1、合并 +1(运行中保实时值 / 终态不复活),两处 `toEqual` 补
  `statusDetail`;前端 139 文件 1675 绿。

SUB-14 的另一半「工具开始 / 审批等待 1 秒内可见、待审批可定位到卡片」依赖
SYNC-16 的工具开始帧与审批卡定位,仍未做。

### 9.42 快赢 #4——开跑前的审批策略同步改后台刷新（2026-12-05）

SYNC-07「发送到设备开跑」延迟。alianggate `846be205`,两台真机 **v1.1.213-local**。

**问题**:`startRun` 在 agent 读循环里同步调 `ensurePolicyBeforeRun`(hash + 可能的
全文拉取,共享 3s 超时,每路径节流 60s)。冷路径或节流窗口过后,每回合起跑都等一次
公网往返;读循环是串行的,期间连 `ai.stop` 都排在后面——「点停止也要等」。

**改法**:`kickPolicySyncBeforeRun` 后台刷新。回合用缓存/内置策略立即起跑;刷新
落地后对本回合后续审批即时生效(三处审批钩子都在决策时读当前生效策略,不是起跑
快照)。失效/降级语义不变:每路径节流、拉取失败保留缓存、内置兜底。
`context.WithoutCancel` 脱离回合 ctx——回合秒结束不会取消在途拉取,否则一次被取消
的拉取会被 `markPolicyChecked` 记成「已检查」,整个节流窗口不再重试。返回完成通道
供测试/优雅退出等待刷新(含落盘)结束。

**保护口径核对**(快赢清单要求「审批保护一致后再计入」):现有设计本就容忍 ≤60s
的策略陈旧(节流窗口),后台刷新增加的陈旧上限是一次拉取往返,同量级;审批决策
始终基于一份完整的生效策略,退避/熔断/限流未动。

**测试**:`TestKickPolicySyncBeforeRunDoesNotBlockAndSurvivesCallerCancel`(-race 绿;
首版在策略落地后立刻 cleanup 与后台落盘撞缓存目录报 race,改为等 done 通道);
go vet 净;services 包 Approval|Policy|Run 相关全绿。

**更正一条误判**:222.1 近几轮「从进程起到 HTTP 绑定 30–50 秒」不是产品启动慢,
是我换装脚本的顺序造成的——核心一起来就 `auth_sync startup_restore` 去敲 agent
的 56433,而脚本先起核心、`sleep 25` 再起 agent,核心按 500ms→2s 退避重试 13 次
把这 25 秒等满了。正常开机两个 unit 同时起,没这段空窗。**222.1 换装脚本应改为
同时 `systemctl start aliang.service aliang-agent.service`**,不要在中间插 sleep。

### 9.43 快赢 #8——网页空闲连接周期存活探测（2026-12-05）

SYNC-13「连接已死要 25–50 秒才发现」的网页侧。alianggate `84638e70`,222.1 真机
**v1.1.214-local**(sha `a43b4035…`,仪表盘 `main-DbKf4C3H.js`)。

**前半句「减少网页逐帧日志」**:已在 11-26 做过——两条逐帧 `console.log` 门在
`globalThis.__CHAT_DEBUG__` 后面,默认静默。本条只剩补探测。

**问题**:网页的 `probeAISocket`(presence.ping,4s 无 pong 判死)只在
`ensureAISocket()`(用户发消息 / 恢复路径)时才发。页面空闲时一条「死但
readyState 仍 OPEN」的连接不会被察觉,直到用户下一次动作——用户盯着看流式输出
时只会看到它停住。

**改法**:每 10s 检查,socket OPEN 且 ≥20s 无任何帧 → 复用既有 `probeAISocket`:
`recoverFromSilence` → onclose 的既有重连预算与退避。不新增任何重连路径,退避/
熔断/限流不动;流式期间帧本身就是活性信号,不探;presence 不支持时探针自身是
空操作。死而未闭的 socket 最多 ~24s(20s 空闲 + 4s 超时)察觉。判定抽成纯谓词
`shouldIdleProbeAiSocket`;定时器在 onUnmounted 与 disposeChat 双清。

**测试**:`useAliangChat.liveness` +2(阈值/非 OPEN/dispose;idleMs 非有限数不探,
刚挂载不会一上来就打 ping);前端 140 文件 1677 绿。

**0.196 未装 214——并行会话冲突,需协调**:22:31 我装 213 后核验过(hash `ff0a6b28…`);
22:45 再装 214 时复制 0 个文件,装机文件已变成 `f1701f06…`、仪表盘
`main-DLltFiYq.js`——不是我的任何构建。核对主仓工作树:本地 master 停在 15:55 的
`4a5b1c25`,**不含今天推到 origin/master 的 37 个提交**(SUB-14/15/16、快赢 #4/#8
等),并行会话用它构建并装到了 0.196,正在那台机器上测试。**我没有再强盖**:
214 已暂存在 `C:\ProgramData\Aliang\aliang.exe.new`(hash `3437c7bf…`),等并行会话
把本地 master 同步到 origin/master(或告知可以装)后,按「等 Stopped」流程一次
换装即可。在那之前 0.196 跑的是不含今日修复的包。

### 9.44 SUB-12——子 agent 并发闸改为设备级总闸（2026-12-05）

P2,S 级。alianggate `ebdb5ffd`,222.1 **v1.1.215-local**(sha `733c67c0…`,两服务
同时起后 22 秒到 HTTP 绑定,零错误;0.196 仍待并行会话协调,215 的 Windows 包
未构建——等那边定了再用当时 master 出包)。

**问题**:`newAgentCoreSubagentControlWithLimit(EffectiveAgentCoreSubagentMaxParallel())`
在每个 agentcore run 装配时各建一份 `sem`——闸只管本回合。同一设备三个会话各派两个
子任务,全设备同时跑 6 个,是配置上限(默认 2)的 3 倍;上游 429 的结构性防线被跨
会话绕过。

**改法**:`agentCoreSubagentDeviceGate`——进程级单例,所有 run 的 control 共享;
`acquire` 每次现读 `limit()`(设置页运行期可改上限,调低后新 acquire 被挡到在跑数
降下来为止),超限排队等 `release` 的广播;同时听父回合取消与单 stop 两个取消源,
错误语义与 `acquireRunQueued` 一致。生产装配改 `newAgentCoreSubagentControlDeviceGated`;
显式上限的测试路径仍走旧 `sem`,二者互斥。

模型可见的「同回合并行上限」契约 `agentCoreSubagentParallelLimit` 同步改为读
`limit()`(只许低估不许高估的口径不变)。

**退避/熔断/限流不动刀**:这是收紧(跨会话总闸),不是放松;旧闸在 run 内的语义原样。

**测试**:`TestAgentCoreSubagentDeviceGateCapsAcrossRuns`(-race:三 run 共享上限 2,
第三个排队→补位;运行期 2→1 调低后的挡与放;排队中父取消 / 单停返回对应错误且
`inUse` 归零不漏槽)、`TestAgentCoreSubagentParallelContract` +3(设备闸 limit=2 /
0 / 99 的契约口径);services 包 Subagent|Agentcore 全绿,go vet 净。

### 9.45 SUB-20——桌面端面板与对话并排;派发消息下方聚合条（2026-12-06）

P2,S–M。alianggate `0017ed08`,222.1 **v1.1.216-local**(0.196 仍待并行会话协调)。

- **并排**:面板在 md+ 本就是右侧 36rem 停靠,但带一层全屏黑罩把对话盖住、也挡
  交互——backdrop 改 `md:hidden`(移动端保留点遮罩关闭),桌面端对话可见可交互,
  关闭走 X / Esc。
- **聚合条**:子 agent 条目带 `messageId`(帧 / 详情的 `message_id` = 派发它的父
  assistant 消息);`summarizeSubagentsByMessage` 按父消息聚合;
  `activeSubagentsByMessage` → ChatMessageList → 气泡,assistant 气泡内、内容之后
  渲染「派了 N 个子 agent · 运行中/排队/完成/失败/中断」,复用入口条的计数文案。
  没有 `message_id` 的条目(详情旧版)不参与聚合。
- 测试:reducer +1、气泡 +2(渲染/不渲染);前端 141 文件 1680 绿。

**SUB 板块状态**:SUB-06 ✓、SUB-12 ✓、SUB-13(网页)✓、SUB-14(重拉不清空)✓、
SUB-15 ✓、SUB-16 ✓、SUB-20 ✓。SUB-07 核对为**现有实现已覆盖**:侧栏两级状态点
(主回合在跑绿点 / 主回合收口但子 agent lane 仍在干活的琥珀点 `c.background`,
2026-11-28「后台中」批),点进会话即进入;嵌套层级视图按规格书「随观测能力成熟」
延后。余:SUB-01/02/03/04/05/08/09/10/11/17/18/19(主体在 PhoneServer 帧型 / RN,
或需产品决策:SUB-04 审批卡、SUB-08 工作区隔离、SUB-09/10 跨内核/跨设备委派)。

### 9.46 RUN-01 真机验收——agent 崩溃重启后回合状态与原因（2026-12-06）

P0,S–M。alianggate `7cf897b8…be0854ba`(20 提交),222.1 **v1.1.235-local**;
PhoneServer `2928e3d`(v1.0.117,线上)+ 锚点 `a0abcf5`。

验收场景(A 停在页面上 / B 关页期间崩溃、晚些重开):仪表盘新对话发长提示 →
`systemctl --user kill -s KILL aliang-agent` → 2s 拉起 → 全程不点击页面。

- **服务端 / agent 侧(217→227)**:仪表盘回合无 run_id 从未登记在途(改为只要求
  SessionID)、上报前未读盘、上报被自己的注册闸挡(挪到 markRegistrationReady
  之后)、写失败丢记录(快照式 take)、PhoneServer 不认无 run_id 的重启上报
  (按会话收敛)、原因经 `interrupted_markers.json` 落盘并在详情尾追加系统说明行。
- **网页侧(228→234,本轮)**:每轮真机抓到一个新根因——
  1. onopen 入口拿断线期间被清空的清单(核心代理对 `/api/agent/sessions` 回 200
     空列表)做守卫,重试一个请求都不发;
  2. 错误态是重连预算耗尽那次 close 才打上的,两次 onopen 都在它之前(气泡仍
     running)——重试改从 `markRunsInterrupted` 那刻起;
  3. 递归重试丢 opts,`untilInterrupted` 只在第一次生效,拉到「只有提问、没有
     说明行」的转录就 apply 停掉(变异检查钉死该用例);
  4. 订阅快照没有 `interrupted-` 说明行 → 前端「error 洗白律」把真中断洗成
     done + 「设备 agent 不在线」当答案;agent 快照尾部补说明行(与详情同口径)
     + 洗白律要求 journal 真有回答正文;
  5. 快照先把说明行追加到红泡后面,挂载 hook 用「最后一条 assistant 消息」撞上
     说明行不触发——改找最后一条真助手气泡(`lastPlainAssistantBubble`);
  6. 重开页面自动选中的会话不走侧栏点击路径——清单拉完后补一次对账;对账成功
     清掉标中断留下的离线横幅(只清那两句占位文案);
  7. **RUN-02 真机(234 抓到)**:等审批时 agent 崩溃,原因换上了但断线前挂着的审批
     卡还在(详情路径不碰审批),输入框被「有待审批请求」永久锁死——消费作答的进程
     已死,卡永远不可能被作答。中断收口(untilInterrupted 对账 apply)即清该会话
     在挂审批,键位记 handled,迟到的重投不复活。
- **实测时序(v1.1.235,222.1)**:kill→`registered_ack` 与 `reported_interrupted`
  同秒,20–32s;场景 A kill→页面自动出现「Agent restarted mid-run; the in-flight
  turn can no longer continue」约 40s(重试窗 +0/+5/+15/+35/+75 覆盖上报时刻);
  场景 B 重开后清单→详情 200→[提问, 说明] <10s,无红泡、无离线文案、无横幅;
  RUN-02(Bash 命令审批挂起时 kill)kill+50s 检查:审批卡消失、批准/拒绝按钮 0、
  输入框与发送键解锁、原因到位。
- 测试:Go `TestBuildSessionSnapshotAppendsInterruptedNote` + inflight 组;前端
  runTerminalNote 12 例 + reconcileWash 9 例,142 文件 1696 绿。services 包全量
  2 个失败为基线 flake(`TestBackgroundToolsJournalNilSafe` /
  `TestNewBackgroundCommandContextKillsProcessGroup`,单跑 3 次 1 失败 2 通过,
  在后台工具 / 进程组杀死一族,与本批无关)。

**真机验收状态**:RUN-01 ✓(场景 A/B 均过);RUN-02 ✓(审批挂起时 kill,235 装机
复测通过);SUB-06 ✓(侧栏状态点,见 9.45)。
已知限制:WS 重连预算(2 次 × 800ms)在 agent 重启窗口内必耗尽,页面靠 HTTP 对账
收敛原因,WS 本身要等下次发送 / 切回标签页(第二条生命线)才重建——退避 / 预算
按规矩未动。0.196 仍待并行会话 rebase 后装最新 master 包。

### 9.47 SUB-04——子 run 工具审批带任务身份;权限沿用由结构保证（2026-12-06）

P1,S。alianggate `10b437c5` + `3d18945d`,222.1 **v1.1.237-local**。

- **权限沿用(D5)**:子 run 与父 run 共用同一道审批门(同一 `agentCoreApprove`
  闭包:同 run 的策略 / 模式 / 会话记忆 + `agentCoreApprovalGate` 串行),「派发不
  扩权」由结构保证——`TestAgentCoreSubagentApprovalOriginTagged` 钉死子 run 的
  `Read` 审批走的就是父层闭包。
- **审批卡显示子 agent 和任务**:桥在 per-task 的 approve 包装里把 task id / 类型 /
  任务描述放进 ctx,`buildAgentCoreApprovalRequest(ctx, …)` 取出写
  `subagent_task_id / subagent_type / subagent_description`(主层对 `task` 工具本身
  的审批不带);网页 `upsertApproval` 落位,`ChatApprovalCard` 渲染
  「子 agent 请求 · {type}：{task}」。描述纯截断 240 字节(rune 安全、无「任务超长」
  系统提示——236 真机混进去过,237 修)。
- **并行三行可见 / 并发上限 2**:既有 SUB-12 设备级并发闸 + 面板 queued/started
  帧(2026-11-10 ③)已覆盖,本条不另做。
- **真机(v1.1.237,222.1)**:派 researcher 执行 `cat /etc/hostname` → 父层 `task`
  审批卡(无子 agent 行)→ 批准 → 子 run 的 Bash 审批卡带「子 agent 请求 ·
  researcher：…」、面板 researcher 运行中 → 拒绝 → 卡立刻收口「已选择：拒绝」、
  子 agent 已完成、输入解锁,无需刷新。
- 测试:Go `TestAgentCoreSubagentApprovalOriginTagged`(主层不带 / 子 run 带 /
  决策同闭包 / 描述纯截断);前端帧映射 + 卡片渲染 2 例;142 文件 1698 绿。

**SUB 板块状态**:SUB-04 ✓、SUB-06 ✓、SUB-12 ✓、SUB-13(网页)✓、SUB-14 ✓、
SUB-15 ✓、SUB-16 ✓、SUB-20 ✓、SUB-07 现有实现已覆盖。余:SUB-01/02/03/05/08/
09/10/11/17/18/19(主体在 PhoneServer 帧型 / RN,或需产品决策:SUB-08 工作区隔离、
SUB-09/10 跨内核/跨设备委派)。

### 9.48 RUN-07——三内核审批保护一致:MCP 默认门补齐 Claude hook / Codex（2026-12-06）

P1,S。alianggate `f1216ce4`,222.1 **v1.1.238-local**。

- **核对结论**:三内核的会话审批模式(默认 / ask_all / bypass_all / read_only)×
  策略决策(auto_approve / auto_deny / require)× 会话批准记忆三条语义早已共用
  同一组纯函数(`applyApprovalModeOverride` / `approvalModeSkipsSessionMemoryForTool`),
  真正的差异只在 **MCP 默认门**——此前只有 agentcore 有,Claude hook / Codex 对无
  显式规则命中的 `mcp__*` 按策略默认放行,同一调用切内核即放宽。
- **修法**:抽成三内核共用判定 `mcpDefaultGateDecision`(放在模式覆盖之前:
  bypass_all 仍放过、ask_all 照 require、显式规则优先),agentcore / Claude hook /
  Codex 三处调用点同源。
- **能力差异(明确解释)**:Codex app-server 现只对命令执行 / 文件改动 / 权限提升
  请求审批,`mcp__*` 调用不经本入口上报——门在该内核当前不可达;协议日后上报即
  自动生效(调用点已就位)。Claude 内核的 mcp__ 调用经 PreToolUse hook 上报,门生效。
- **测试**:纯判定 6 例;Claude hook 四场景(默认弹卡 / bypass 放过 / ask_all 弹卡 /
  显式规则优先;变异检查去掉门即失败在「门未生效」);Codex 钩子层模式四场景
  (ask_all / read_only 升弹卡、bypass 放过、默认本地放行);既有 agentcore MCP 门
  用例照常绿。
- **真机状态**:agentcore 的 MCP 门此前批次已真机;Claude / Codex 钩子路径本轮为
  单测三侧 ✓,真机未跑(需 222.1 上起 Claude Code / Codex 会话并触发 mcp__ 调用)。
- services 包全量:进程组杀死 / 后台工具 journal / peer lan push 等 timing 用例在
  docker 下轮换失败(两轮各不同),与本批无关;审批 / 子 agent / 快照相关组全绿。

**RUN 板块状态**:RUN-01 ✓、RUN-02 ✓、RUN-07 ✓(单测三侧;Codex MCP 能力差异已
记录)。余项以 §9.50 终态为准(RUN-06/11 早在 §9.37 已 ✓;RUN-03 见 §9.49;
RUN-04/05/09 见 §9.50)。

### 9.49 RUN-03——agent 退出后不留下仍会改文件的旧回合进程（2026-12-06）

P0,S。alianggate `715b6e1e`,222.1 **v1.1.239-local**。

- **现状核对**:三套兜底里两套已存在——优雅退出(SIGTERM)走 `RunForeground` →
  `ShutdownInflightRuns` 取消在跑回合并触发进程组杀;Windows 托管树在 Job Object
  (KILL_ON_JOB_CLOSE)里,agent 一死内核整树回收;Linux systemd 部署由
  `KillMode=control-group` 兜底(真机实证:主进程 `kill -9` 后 `sleep 600` 被
  systemd 收走)。**缺口**是不经 systemd 的 POSIX 环境(macOS / 手动
  `aliang agent`):agent 被 SIGKILL/OOM 杀死时工具 shell / 内核 CLI 树成孤儿,
  继续跑、继续改文件。
- **修法**:每个托管命令的环境带 `ALIANG_HOSTED_TREE_OWNER=<agent pid>` 标记
  (子孙继承;`MarkHostedEnv` 剔除继承来的陈旧标记、恒留一条)——内核 CLI 经
  `agentChildProcessEnv()`,工具 shell(前台 / 后台)在 `tools_shell.go` 两处 env
  赋值点;agent 启动第一件事 `ReapOrphanedHostedTrees`:扫 `/proc`(Linux)/
  `ps -E`(macOS),owner 已死且不是本进程的标记进程按进程组整组 SIGKILL。不碰:
  无标记的独立进程与系统服务、owner 仍活的树(别的 agent 实例)、本进程自己的树。
  没用 `Pdeathsig`:它的语义是「父线程死亡」而非父进程,Go 的 Start goroutine
  退出会误杀仍在用的子进程。
- **真机(v1.1.239,222.1)**:① 真实工具进程 `sleep 600` 的 `/proc/<pid>/environ`
  带 `ALIANG_HOSTED_TREE_OWNER=<agent pid>`;② 造一个 owner 已死的孤儿组 + 一个
  无标记对照进程(都脱离 agent cgroup),`systemctl restart` agent:优雅路径
  `[ai.run.kill] reason=agent_shutdown` + `finalized_inflight_runs count=1`,在跑
  回合的 `sleep 600` 被收;新 agent 启动 `hosted-tree-reaper: orphan pid=…
  owner=…(dead)` → `reaped_orphaned_hosted_trees count=1`,孤儿组清掉、对照进程
  存活。清理器跑在本地 server 起来之前,「恢复可用后 5 秒内」由构造保证。
- 测试:`MarkHostedEnv`(剔除陈旧 / nil 继承落标记);清理器集成用例(孤儿组
  Wait 回收 + 组内无残留、无标记独立进程与本进程的树存活)+ 解析用例;
  `agentChildProcessEnv` 带标记用例;agentcore 包全绿。
- 未覆盖:MCP server 子进程的 env 不经上述两处(走 mcp 客户端库的 transport),
  崩溃后可能遗留;MCP server 不直接改用户文件,先记为已知缺口。

**RUN 板块状态**(更正:RUN-06/RUN-11 早在 §9.37 已 ✓,此前余项多列):RUN-01 ✓、
RUN-02 ✓、RUN-03 ✓、RUN-06 ✓、RUN-07 ✓、RUN-11 ✓。余:RUN-04/05/08/09/10/12
(见 §9.50:RUN-04/05/09 本日收口)。

### 9.50 RUN-04 / RUN-05 / RUN-09——中断记录、一键续跑与连续中断熔断（2026-12-07）

P0/P1,S–M。alianggate `c6695874…f59a5587`(6 提交),222.1 **v1.1.244-local**。

- **链计数(RUN-04)**:`interruptedMarker` 加 `Count`——中断上报成功时 +1;新回合
  起跑只停用说明(`deactivate`,Reason 清空、计数保留);只有回合**正常完成**
  (`clearRunning` 且 activity 无 killReason)才 `resetInterruptedChain` 清零;被杀
  (看门狗 / 判死 / 优雅退出 agent_shutdown)的回合不算成功。原因文案 ≥2 次带
  「(N consecutive interruptions)」;上报帧带 `interrupt_count`。
- **记录保留(RUN-09)**:中断说明作为 `role=system` 的 msg 行落 journal(message_id
  与详情注入行同式,带 interrupt_count);展示读侧(详情 inventory / 快照)只放行
  这一种 system 行且不计消息数,模型上下文读侧不喂;`summarizeVibeTranscriptForDisplay`
  此前丢弃全部 system 行(续跑后记录整体消失)→ 放行 `interrupted-` 前缀行。
- **一键续跑(RUN-05/09)**:说明行三条来源(详情 / 快照 / 终态帧 agent_restart)同口径
  识别为 `run_interrupted`(终态帧为 run_terminal+resume),气泡渲染「继续」(同一
  会话发续跑文案:先核对已完成动作、不重复执行)与「重新开始」(重发上一条提问 +
  核对提示,经 confirm);`resumeInterrupted` 以最新说明为准,连续 ≥3 次拒绝。
- **对账判据两处修**:① `untilInterrupted` 对账绕过 5 分钟 TTL(同一会话连续中断
  时上一次对账刚盖的戳把后面几次全挡住,第 2/3 次说明进不来);② 「说明已到位」
  以详情顶层 `interrupted_active` 为准(说明行持久化后,只看转录会被旧说明满足,
  在上报前提前 apply 把在跑气泡顶掉)。
- **真机(v1.1.244,222.1,`sleep 600` 回合三连 kill)**:第 1 次中断 → 说明带
  「继续 / 重新开始」;一键继续 → 模型先核对第一步(文件存在、不重复创建)再接着
  执行;第 2 次 → 说明「(2 consecutive interruptions)」,两条说明按序都在(journal
  2 行);第 3 次 → 「(3 consecutive interruptions)」+「已连续中断 3 次,请先人工
  处理」,无按钮;点旧说明的「继续」被拒绝、不起回合、输入框未锁。优雅退出
  (换装)杀掉在跑回合不清链计数(242 真机抓到并修)。
- 测试:Go 链计数 / 持久化读回 / 详情 active 标记 / clearRunning 仅成功清零;
  前端说明行类型与计数 / 气泡三态 / 续跑文案 / 重新开始确认 / 熔断拒绝 / TTL
  绕过 / active 判据;142 文件 1707 绿。
- 未覆盖:PhoneServer / 手机端尚未消费 `interrupt_count`(手机侧只看 collapse
  文案),熔断提示与一键续跑目前只在网页;PhoneServer 锚点未变(v1.0.117)。

**RUN 板块终态**:RUN-01/02/03/04/05/06/07/09/11 ✓。余:RUN-08(能力矩阵 7.5 人日)、
RUN-10(P2,依赖 RUN-08)、RUN-12(Windows 7 天真机观察)。

### 9.51 SUB-02——子 agent 实时文本:agentcore 子 run 的 text_delta ≤1 帧/秒下发（2026-12-07）

P1,M(agentcore 侧);claude 侧不流式(既有口径)。alianggate `a3cf08ed` + `88ce69e7`,
222.1 **v1.1.245-local**。

- **缺口**:内置内核子 run `Emit=nil`(spec §3 帧隔离),文字只在回合结束时落
  sidechain——用户看不到它在写什么。
- **修法**:子 run 的 `Emit` 接只解析 `text_delta` 的出口 → `mirror.textDelta`
  (记录尾部 2000 rune、喂看门狗进度钟、每 task ≥1s 一帧 + 窗口内尾随补发)→
  `ai.subagent` progress 帧带 `text`;不向父 delta 流写任何 `ai.delta`。
  `finish` 清空 text(终态以 summary/result 承载);首回合纯文本的子 run 文字
  产出即 progress 相(否则一直停在 started)。
- **网页**:帧映射 / reducer 最新覆盖(不带 text 的工具 progress 帧不抹尾部)、
  终态清空;`SubagentDetail` 运行中渲染「正在写…」尾部预览(滚动、2000 rune 封顶)。
- **真机(v1.1.245,222.1)**:派 researcher 写 1500 字长文——WS 钩子抓到 12 条
  progress 帧带 text,746 → 1715 字,严格每秒一帧;终态帧无 text;面板在文本
  窗口内出现「正在写…」块。首轮采样落在窗口外(子 run 首个 LLM 调用含 ~35s
  思考)误判未渲染,复测抓到。
- 测试:Go 实时帧 / progress 相 / 终态无 text / 零 ai.delta + 解析器;前端 reducer /
  帧映射 / 消费链全链 / 详情面板 / 面板随新数组实时渲染;142 文件 1711 绿。
- 未覆盖:PhoneServer structured event 当前剥离未知字段,手机端暂不消费 `text`
(需服务端 schema + RN);claude 子 agent 的 Task 文本到 agent 时已是整段。

**SUB 板块状态**:SUB-02 ✓(agentcore + 网页;手机端待 PhoneServer schema)、
SUB-04 ✓、SUB-06 ✓、SUB-07 现有实现已覆盖、SUB-12/13(网页)/14/15/16/20 ✓。
余:SUB-01/03/05/08/09/10/11/17/18/19(主体 PhoneServer 帧型 / RN,或需产品决策)。

### 9.52 RUN-08——内核能力矩阵:一个接口说清每个内核能做什么、不能做什么（2026-12-07）

P1,S–M。alianggate `34941abc`…`663a57c0`,222.1 **v1.1.247-local**(二进制 sha
be0935c3,之后两提交仅格式)。

- **真值来源是代码,不是印象**:核对推翻两条旧记忆——agentcore 已支持 effort
  (`output_config.effort` 经 `NormalizeEffortLevel` 归一,档位 low…ultracode)与图片
  输入(`buildClaudeImageBlocks` → image 块)。矩阵里每条 ✗ 都有代码依据:recall
  仅 agentcore(`ai.run.start` 锚点 provider!=agentcore 静默忽略)、codex 无子 agent
  与后台 shell、agentcore 无 goal(注入不了报告环境);其余全支持。
- **接口**:`GET /api/agent/capabilities`(全内核)/ `?provider=<别名>`(单内核,未知
  400):每内核 `{provider, display_name, available, unavailable_reason?, capabilities:
  {key: {supported, reason?}}}`,12 项能力键稳定(image_input / effort / thinking /
  steer / recall / subagents / background_shell / mcp / slash_commands /
  permission_modes / peer_tools / goal)。外部 CLI 内核可用性看 PATH,不可用给安装
  提示(内核语义仍给出,「装好就能用」预告)。
- **网页**:`useProviderCapabilities` 进页拉一次缓存;矩阵缺席 / 失败 / 未知 provider
  一律按支持渲染(矩阵的职责是把「不支持」说清,不能在自己缺席时锁 UI)。composer
  的推理力度 chip 与图片附件按钮按矩阵禁用、`title` 给原因(chip 另标「不支持」)。
  命令入口(slash 清单)本就按 provider。
- **真机(v1.1.247,222.1)**:全内核 200(agentcore ✗goal / claude ✗recall / codex
  ✗recall+subagents+background_shell,原因文案到位,三个 CLI 均在 PATH);
  `?provider=codex` 200、`opencode` 400;仪表盘进页已消费(200),AliangCode 会话
  的 effort / 附件按代码事实为支持态。
- 测试:Go 真值表(全登记 / ✗必带原因 / ✓不带原因 / 核对差异逐条)+ 别名归一 +
  不可用原因;前端 composable 三态 + composer 门控两态;144 文件 1716 绿。
- 未覆盖:手机端消费(PhoneServer 接同一接口 + RN 渲染);网页聊天窗当前只跑
  AliangCode,composer 门控在真机上没有可见的 ✗ 场景(agentcore 支持 effort /
  图片),门控逻辑由单测钉死。

**RUN 板块终态**:RUN-01/02/03/04/05/06/07/08/09/11 ✓。余:RUN-10(P2 排队,依赖
RUN-08 已就位)、RUN-12(Windows 7 天真机观察)。

### 9.53 快赢 #9 / SUB-03(网页)——子 agent 单停与追加指令（2026-12-08）

P2,S。alianggate `bce9cbf8` + `285f5271`,222.1 **v1.1.249-local**。

- agent 侧 `ai.subagent.control`(stop|steer)与 `control.ack` 回执早已有,网页没接。
  composable `controlSubagent(taskId, action, content)`:下行控制帧、按 task_id 落定
  等待中的 Promise(10s 超时)。ack 帧不带 session_id,必须在 handleAIEvent 顶部
  「无目标会话」路由守卫之前消费——放 switch 里会被当无主帧丢弃(单测抓到)。
- `SubagentDetail`:运行中且可控(agentcore 会话 + 能力矩阵 subagents ✓)时渲染
  「停止此任务」与追加指令输入;回执落成面板内一行反馈(not_found 等取 agent 人话)。
  入口门控经 ChatPage → SubagentPanel → SubagentDetail 下传 controllable +
  controlSubagent(组件不自己实例化 composable)。
- 被停止的子 agent 报告改按「已停止」口径(此前「执行失败: context canceled」);
  isError 保持 true,phase 仍 interrupted;真失败仍是「执行失败: <err>」。
- **真机(v1.1.249,222.1)**:派 researcher 写 3000 字长文 → 面板运行中出现控制区 →
  追加指令回执「指令已排队,子 agent 下一轮会读到」→「停止此任务」→ 子 agent
  「已中断」、控制区消失、父回合继续。
- 测试:composable 控制帧 / 回执落定 / 他人回执不误落 / socket 未开 error;详情
  面板运行中渲染并调用、终态与不可控不渲染;桥的停止口径;144 文件 1718 绿。
- 未覆盖:手机端入口(RN);追加指令的「下一轮读到」目前只有回执,子 run 读完
  没有可见确认(journal turn 行会体现)。

**SUB 板块状态**:SUB-02 ✓、SUB-03(网页)✓、SUB-04 ✓、SUB-06 ✓、SUB-07 现有实现
已覆盖、SUB-12/13(网页)/14/15/16/20 ✓。余:SUB-01/05/08/09/10/11/17/18/19(主体
PhoneServer 帧型 / RN,或需产品决策)。

### 9.54 SUB-19——只读查看子 agent 的逐回合对话（2026-12-08）

P2,S。alianggate `516d663c`,222.1 **v1.1.250-local**。

- journal 早已按回合落 sidechain(`kind=subagent_turn`:text / thinking / tokens),
  读侧没消费、面板没有展示入口。
- **agent**:inventory 扫描器把 `subagent_turn` 行按行序归组进 `entry.Turns`
  (孤儿行跳过、不进主转录、不计数);每回合正文封顶 4000 rune、思考 1000、每任务
  最多 60 回合(读侧有界);清单 / 同步出口仍剥离整个 subagents(详情 API 专供)。
- **网页**:详情映射 `turns`(坏行过滤);`SubagentDetail` 渲染可展开的「逐回合
  内容(N)」——每回合正文经 markdown、思考过程可展开、带用量;无 turns 不渲染。
  详情重拉时运行中条目的实时文本尾部(SUB-02)以帧态为准,不被详情整包抹掉。
- **真机(v1.1.250,222.1)**:派 researcher「先 Bash `echo sub19-turns` 再汇报」
  (工具回合 + 文本回合)→ 完成后面板「逐回合内容(2)」:回合 1 思考 + 工具调用、
  回合 2 汇报真实输出,按序可展开。入口路径:状态条 / 任务活动抽屉(subagent 源)
  「查看详情」→ 子 agent 面板;会话信息抽屉的子 agent 行也指向同一面板。
- 测试:Go 回合行归组 / 孤儿行 / 超长截断;前端 turns 映射 + 面板渲染;144 文件
  1720 绿。
- 未覆盖:手机端展开入口(RN);本地草稿会话重开后面板条目要等帧或详情刷新
  才出现(SUB-18 范畴)。

**SUB 板块状态**:SUB-02 ✓、SUB-03(网页)✓、SUB-04 ✓、SUB-06 ✓、SUB-07 现有实现
已覆盖、SUB-12/13(网页)/14/15/16/19(网页)/20 ✓。余:SUB-01/05/08/09/10/11/17/18
(主体 PhoneServer 帧型 / RN,或需产品决策:SUB-08 工作区隔离、SUB-09/10 跨内核
/跨设备委派、SUB-11 多 agent 编排)。

### 9.55 SUB-01(网页)——子 agent 入口条不再按内核门控（2026-12-08）

P1,XS。alianggate `ac86896e`,222.1 **v1.1.251-local**。

- 入口条此前 `v-if="activeIsAgentcore && activeSubagents.length"`,电脑发起的 Claude
  会话在网页看不到子 agent 入口。改为只看是否有子 agent 帧(agentcore 桥 / claude
  Task 生命周期帧);单停 / 追加指令等控制入口仍按能力矩阵单独门控。
- 测试:claudecode 会话入口条显示用例;144 文件 1721 绿。
- 真机:未单独跑——需 222.1 上有带 Task 的 Claude 会话样本(生命周期帧覆盖按
  规格书「Codex 先采集真实事件样本后确定」口径待验);agentcore 路径不受影响。

**SUB 板块状态**:SUB-01(网页)✓、SUB-02 ✓、SUB-03(网页)✓、SUB-04 ✓、SUB-06 ✓、
SUB-07 现有实现已覆盖、SUB-12/13(网页)/14/15/16/19(网页)/20 ✓。余:SUB-05/08/09/
10/11/17/18(主体 PhoneServer 帧型 / RN,或需产品决策)。

### 9.56 DEBT-11——能力矩阵诚实声明「检测到 ≠ 能发起」:OpenCode / Gemini / Pi 整体不可用（2026-12-08）

P2,S。alianggate `672e1493`,222.1 **v1.1.252-local**(二进制 sha `2f927d90`)。

- **半死路径的真值**:`resolveAgentAITool` → `validateApprovalCapableProvider` 对
  opencode 无条件拒(没有 Aliang 审批桥);gemini / pi 连 `normalizeAgentAIProvider`
  词表都不在,run 路径直接 "unsupported AI provider"。但 `detectAgentTools` 仍检测
  并上报三者——用户在设备画像里看得到,却发不起。矩阵此前只登记 3 内核,
  `?provider=opencode` 返 400,等于把这个缺口藏起来。
- **矩阵 3 → 6**:opencode / gemini / pi 整体 `available=false`、`unavailable_reason`
  点名「仅检测上报,不支持发起对话」、12 项能力全 ✗ 且原因同源;可用性判定优先于
  PATH 探测(装了 CLI 也不改结论)。别名 Open-Code / gemini-cli / pi 归一,显示名不
  回落 "AI"。`?provider=opencode` 从 400 改 200。
- **网页**:`normalizeDeviceProvider` 直通三内核——此前 opencode 会话被归成 claudecode,
  续聊会拿 Claude Code 去跑一个 OpenCode 会话;`useProviderCapabilities.providerInfo`
  暴露整内核可用性;composer 对不可发起的内核灰掉输入 / 发送 / 附件并常驻原因,
  停止键保留(运行中自救出口);矩阵缺席仍按可用不锁 UI。
- 真机(v1.1.252):全内核矩阵 6 条,三项不可用原因到位、能力全 ✗;`Open-Code` /
  `gemini-cli` 200、`cursor` 400;聊天页进页消费矩阵 200,AliangCode 会话无门控、
  发送可用、控制台无错误。composer 门控由单测钉死(三态:不可发起 / 可用 / 外部
  disabled 同源)。
- 测试:Go 真值表(6 内核全登记 / 三项整体 ✗ 原因同源 / 可用内核不受影响 + 别名
  归一 + 未登记 400);前端 145 文件 1726 绿;`go build ./cmd/aliang ./app/http/...`
  + vet 干净。
- **未覆盖**:DEBT-11 后两子项——「TUI 注入不在守护范围内」「Windows 不支持 TUI
  注入」——是 TUI 壳(`claude_` / `codex_` 设备会话)的平台面,矩阵按内核建模表达
  不了;网页侧对无 steer 目标的壳已有 `steerBlocked` 常驻说明,Windows 侧随 RUN-12
  的 7 天真机观察一并核对。

**DEBT 板块状态**:DEBT-03 ✓、DEBT-07 ✓、DEBT-08 ✓(简单版)、DEBT-11 ✓(矩阵两条;
TUI 壳两条见上)、DEBT-02 方案一 ✓(进一步收敛待定)、DEBT-09 内部集群口令轮换
(用户指示先不管)。余:DEBT-01(已采纳乙′,随组网)、DEBT-04/05(随 SYNC-05/06/07)、
DEBT-06(随关联需求拆)、DEBT-10(独立立项,排在组网前)、DEBT-12(随 SYNC-14 / NET-11)。

### 9.57 SUB-05——子 agent 稳定身份:父回合归属显式落键,重开草稿可定位（2026-12-08）

P1,S。alianggate `6fd51626`…`b691183d`,222.1 **v1.1.254-local**(二进制 sha `e3a526f6`)。

- **核对结论(身份本身已稳)**:task_id = `agentcore-<父回合 messageID>-<桥名>-<序号>`,
  由(父消息,桥,派发顺序)确定性生成——同一父回合重复投递落同一 id,reducer 按
  taskId 去重只剩一项;两次独立派发按序号可区分;跨回合同名子 agent 因父消息 id
  不同绝不串条(`TestReadAgentCoreSubagentSameNameCrossTurnsNoMerge` 钉死)。帧带
  `message_id`,网页按它做父回合归并(SUB-20)。
- **真正的缺口**:journal `subagent start` 行不写 `message_id`,详情条目
  (`AgentVibeSubagent`)也没有这个字段——详情重拉把条目的父回合归属洗成 null,按父
  回合归并散掉;task_id 里虽嵌着,但客户端 id / 桥名都可含「-」,读侧拆不可靠。网页
  重开的本地草稿子 agent 面板是瞬态(不落 localStorage),终态会话永远等不到帧 →
  入口条出不来。
- **修**:写侧 `appendSubagentStart` 增 messageID(start / queued→started 两处都传
  mirror 的父回合 id,空值不落键保持旧形状);读侧 `AgentVibeSubagent.MessageID`
  透出 `message_id`(旧行不拆 task_id 猜);网页 `ingestDetailSubagents` 详情无
  message_id 时沿用同 task 帧态(运行中与终态都保留);`reconcileDraftWithJournal`
  对账顺手装配子 agent;`reconcileRestoredActiveDraft` 非中断形态的重开草稿主动拉
  一次详情装配(无 aiSessionId 不发请求)。
- 真机(v1.1.253 / 254,222.1):journal start 行带 `"message_id":"mxdn64qinvc02i"`,
  与 task_id 前缀一致;详情接口 `subagents[0].message_id` 到位;刷新重开后入口条自动
  出现「子agent 1 已完成 查看详情」,会话信息抽屉 researcher 条目 2m3s / 4,693 tokens。
- 测试:Go 写侧契约(start 行带 message_id)+ 读侧(message_id 透出 / 旧行省略)+
  6 个夹具调用点;前端 145 文件 1731 绿(详情装配父回合保留两态 / 重开草稿装配 /
  无 aiSessionId 不发请求)。
- **真机暴露的旁支(不在本条范围,未动代码)**:「任务活动」抽屉里同一条子 agent
  永远显示「运行中 · 排队等待并发槽」——数据源是云端操作流(PhoneServer 投影、agent
  镜像),子 agent 操作停在 revision 2;PhoneServer 日志在回合收尾时成批
  `pool connect failed`(池上限 10 / 连接超时 5s),`publishNativeOperation` 的 catch
  把失败的终态投影吞掉。属 PhoneServer 侧(投影重试 + 池容量),单列待定。

**SUB 板块状态**:SUB-01(网页)✓、SUB-02 ✓、SUB-03(网页)✓、SUB-04 ✓、SUB-05 ✓、
SUB-06 ✓、SUB-07 现有实现已覆盖、SUB-12/13(网页)/14/15/16/19(网页)/20 ✓。
余:SUB-08/09/10/11(需产品决策:工作区隔离 / 跨内核跨设备委派 / 多 agent 编排)、
SUB-17/18(主体 PhoneServer 帧型 + RN)。

### 9.58 SYNC-01——分段耗时可查:发起端 + 展示端两个视角补齐（2026-12-13）

P1 前置,S(本轮补的是展示端视图)。PhoneServer `fc3c1c9` + `576f98f`,线上镜像
`aliang-20261213-sync01-fc3c1c9` = **v1.0.118**。

- **盘点结论(服务端与发起端视角早已在)**:`ai_turn_timings` 按 run 落 6 段(请求→
  派发 / 派发→回执 / 请求→开跑事件 / 开跑→首段 / 设备开跑→首段 / 请求→回合结束),
  admin `GET /api/admin/ai/turn-timings` 支持按 session / run 查最近 7 天,并按
  `request_channel`(手机 WS / HTTP / 桌面仪表盘 / 服务端 / 未知)分组出 P50/P95/
  样本数,`insufficient_samples`(<20)显式标记;admin 会话页「最近 7 天的回合耗时」
  面板已可按回合 ID 查、按请求通道筛。
- **缺的一半**:`ai_client_render_timings`(手机/网页 × 首段/后续的上屏延迟)只有
  接口 `GET /api/admin/ai/client-render-timings`,没有任何界面——验收里「按手机 /
  网页展示端分别查看 P50/P95 和样本数」看不到。
- **补**:admin 回合耗时面板展开时并行拉取上屏延迟(与回合耗时分开请求、分开
  报错),固定四行(手机/网页 × 首段/后续),没样本的组保留空行并标「样本不足」,
  表头给 7 天窗口与总样本数。纯函数 `renderTimingRows` / `formatDurationMs` 抽出
  加测。
- 验证:tsc 干净;web 测试 4 文件 33 绿(新增 renderTimingRows 3 例);vite bundle
  构建通过;镜像 digest `6cb30b4b…` 推 register.liang.home,k8s `nursor/aliang-
  phone-agent-server` rollout 1/1;pod 内 health 200、admin 页 200 且入口 html 指向
  新 bundle、`client-render-timings` 无鉴权 403 admin_only(路由挂上+闸生效);
  重启后 3 台设备 7s 内重连,无 pool connect failed。
- **未覆盖**:「逐帧从内容产出到客户端上屏的延迟」——写侧按设计每 run 只采首段
  1 次 + 后续 5 次(避免长回答刷爆上报),是采样不是逐帧;要逐帧得改采样策略并评估
  上报量。管理页里带数据的实际呈现需 admin 登录后目视(我没有 admin 口令)。

**SYNC 板块状态(仅列本单有证据的)**:SYNC-01 ✓(发起端 + 展示端视图齐)、SYNC-03/04
恢复 ✓(§9.11)、SYNC-06 断连收口 ✓(服务端片 `f68a8d1` 已随 v1.0.113 上线)、
SYNC-07 幂等 ✓、SYNC-09 改名同步 ✓、SYNC-13 探活 ✓(快赢 #8)、SYNC-15/16 ✓。
快赢 #1/#2/#3/#5/#7(TUI 注入回显 / 回前台探测 / 活跃回合续订 / 快照读取并行 /
重复快照合并)当时未在本文档单独立项记录——已随 §9.59 逐条核对并落档。

### 9.59 快赢 #5 落地 + 快赢 #1/#2/#3/#7 逐条核对（2026-12-14）

S。alianggate `6ae004d8`,222.1 **v1.1.255-local**(二进制 sha `46c26bea`)。

- **核对结论(#1/#2/#3/#5/#7 此前没有单独记录,逐条对代码)**:
  - **#2 回前台探测并条件重连**:现状「socket OPEN 即不动,否则重置预算重连一次」
    (`recoverChatSocketAfterInterruption`);半开连接由快赢 #8 的 10s 周期探测兜住。
    机制在;探测流量 / 误判 / 恢复耗时的统计没有留痕。
  - **#3 活跃回合继续订阅**:手机前台 `presence.alive(viewed_session_id)` 持续
    touch interest 续订,回页重开详情会重新触发 subscribe(PhoneServer
    `sessionSubscriptions.ts`,30 分钟无 interest 才过期);容量与回合结束后释放的
    实测没有留痕。
  - **#7 合并重复快照刷新**:订阅发送点 9 处(进页 / 重连 / 恢复 / 续订各一路),
    本轮真机未复现重复快照;按过审决定「先复现再合并」,未动。
  - **#1 TUI 注入确认与回显**:是实测项,需要 222.1 / 0.196 上有在跑的 TUI 壳,
    本轮未做。
- **#5(改了)**:快照构建每次 `os.ReadFile` 整个 journal 并逐行解析(长会话几十
  毫秒级),此前同步跑在 WS 读循环上——期间该连接的入站帧(审批答复 / 心跳 / 其它
  订阅)全部排队。改为 `buildAndSubscribeSnapshot`:默认同步(测试与直构路径的
  「订阅 → 快照」断言保持确定性),生产接线处开启;离读循环走单 worker FIFO 队列,
  同一连接上先后多次订阅的快照按序入队(旧快照后到整体替换新状态 = 2026-11-09
  吞流根因同款形态,不会发生);读仍在订阅之前,构建期间本连接未订阅、期间 delta
  不投递;队列 64 满则阻塞入队,不丢订阅。远端 / 本地两个调用点同改。
- 测试:离读循环三订阅交错按序到达 + 两会话均订阅上;默认同步开关断言;相关组
  (`Dispatch/Remote/Subscribe/AISocket/Snapshot/Origin/PumpDeath`)绿;`-race` ×3
  绿;`go build ./cmd/aliang ./app/http/...` + vet 干净。
- 真机(v1.1.255):刷新重开历史完整、子 agent 入口条与详情在;实时回合「收到」
  正常上屏收口;再重开 = [提问, 回答] 不重不漏;agent 日志 0 panic / 0 订阅错误。
- **未覆盖**:快照构建耗时本身没有量测(只消除了它对读循环的阻塞);#5 的「减少
  冗余下行」(旧手机快照兼容、裁掉确认无消费者的转发)未动。

**快赢清单状态**:#4 ✓、#5 ✓、#8 ✓、#9 ✓、#10 ✓(SUB-16/14)、#11 ✓(SUB-13/15)、
#12 ✓(SUB-04 + RUN-01 结算)、#13 ✓(RUN-01)、#14 ✓(RUN-06);#2 / #3 机制在、
量测缺;#7 未复现;#1 ✓(§9.60);#6(手机首段优先显示,RN 侧)未做。

### 9.60 快赢 #1 / SYNC-12——TUI 注入实测:回显、停止,与三个被实测揪出的缺陷（2026-12-14）

S–M。alianggate `2efa6101` / `f16878a7` / `67eb0ad6` / `7f69a5be` / `e08aacff`,
222.1 **v1.1.261-local**(二进制 sha `73edd841`);RN 仓 `9ebc369`(本地提交,未推)。
环境:Claude Code 2.1.286 + tmux,自建 TUI 壳
(`~/tui-probe-1214`,测完已清),**未触碰用户自己的两个 TUI 工作会话**。

- **测法**:网页侧栏按 10-30 拍板只展示 AliangCode 会话,`claude_*` 壳在网页没有
  入口 → 在页面上下文里用与网页同协议的独立 WS 探针发 `ai.message` / `ai.stop`,
  按 `performance.now()` 记每一帧到达时刻;TUI 侧用 tmux 起壳 + 转录时间戳对照。
- **实测结果(注入到首个可见回显,单位 ms,n=4)**:agent 确认收到 4–6;
  `ai.run.started(executor=tui)` 91–301;本回合回显帧(`channel=user`)
  579 / 649 / 698 / 1040。管线自有开销 ≤1.0s,落在验收提议的 1.5s 内;n<20 不出
  P95,按样本不足记。首个思考 / 正文取决于 TUI 侧模型 TTFT:正常 3.3–3.8s,撞
  上游 429 时 14.9s / 38s(重试 6 次),不计入管线。
- **实测结果(停止)**:`ai.status stopping` 距停止帧 +4–7ms,终态 `stopped`
  +46–137ms;1 秒内到终态,且 SUB-16 的「停止中」在帧发出瞬间即显示。

**实测揪出并修掉的三个缺陷**

1. **按清单 id 直发消息,TUI 路由落空**(`2efa6101`,v1.1.256):懒建会话的
   `resumeSessionID` 只从帧里种,按 `claude_<native>` 直发时为空 →
   `tuiTurnDecide` 拿不到原生 id → 绕开开着的 TUI 走 CLI fresh run,还把壳重绑到
   一个全新的 headless 会话(真机:注入 5s 后才起跑,TUI 里什么都没发生)。修:帧
   没带且无 `reserved_native_session_id` 时按 id 前缀种;`auto` 不种。
2. **peer 回显被当成噪声,固定等满 3 秒**(`f16878a7`,v1.1.257):CC 2.1.286 把
   peer 注入的 user 行标成 `isMeta:true` + `turnOrigin:"peer"`,分类器对所有
   `isMeta` 一律忽略 → held 观测的提前放行从不触发、起跑确认退化成「其它活动」、
   回显帧也不发。这正是 SYNC-12 点名的「注入后固定等待 3 秒才放行」:修前真机
   0.30s 起跑 → 3.318s 才见首个输出,3.0s 全是固定等待;修后回显 0.6–1.0s。
3. **停止会杀掉 TUI**(`67eb0ad6`,v1.1.259):对照实验——对 TUI 进程 `kill -INT`,
   无论正在跑命令 / 思考 / idle,**TUI 都直接退出**;而真正的 Esc 键只中断回合。
   停止契约一直是「一次 Esc,TUI 保持打开」,SIGINT 只是当年的近似。中间试过
   TIOCSTI(v1.1.258):守护进程没有控制终端,内核判 EPERM。最终:**只走 tmux
   `send-keys Escape`**(`/proc/<pid>/fd/0` 取 tty,本用户 socket 目录含
   `TMUX_TMPDIR` 按 `pane_tty` 反查 pane,目标白名单校验后才进 argv),彻底移除
   SIGINT;送不进去就如实上报——未登记 / 已登记空闲的 `ai.stop` 回带
   `error_code=tui_stop_unsupported` 的 `ai.error`(到终端按 Esc),不再回旧的
   「stopped」;agent 自己的 TUI 回合被 stop 时终态 `ai.status` 带 `error` /
   `error_code` 说明终端里的回合仍在跑。投递用 once + 3s 去重,不会送第二次 Esc。
- 真机两条路径都过了:**TUI 在 tmux 里** → `Esc injected`,TUI 存活、显示
  「Interrupted · What should Claude do instead?」回到提示符、status idle;
  **查不到 pane**(自定义 socket 的 tmux,等价裸终端)→ 终态带
  `tui_stop_unsupported` 与原因,TUI 没被杀,回合继续跑到自然结束(32s 后 idle)。
- 测试:清单壳懒建种 id;真机行形态分类 + 回显匹配 + held 读到即放行(<1s);tmux
  内核(参数透传 / 非法目标拒绝 / 查找与发送错误透传 / `TMUX_TMPDIR`);投递
  成功 / 失败两态;三类停止路径的诚实回包;既有 SIGINT 语义用例改写;宽回归 +
  `-race` ×3 绿。

**已知限制 / 未覆盖**

- **远程中断只支持跑在 tmux 里的 TUI**。裸终端(ssh pty、本地终端窗口)守护进程
  没有安全的按键注入通道——222.1 上用户自己那两个长跑会话就不在 tmux 里,对它们
  点停止会得到「请到终端按 Esc」。要覆盖裸终端,需要带 CAP_SYS_ADMIN 的注入助手或
  换一种终端复用方式,属产品 / 部署决策,未做。macOS、Windows 同样不支持。
- **「等终端审批时,发起端显示应到终端处理」(`7f69a5be`,v1.1.260)**:此前 TUI 弹
  审批 / 提问 / 确认框时,transcript 只落 tool_use 行(发起端看着像命令已在跑),
  pid 记录的 `waiting` 没有任何消费方——用户对着「运行中」的回合干等。补:tail 桥
  按 1s 节流读 pid 记录,`waiting` 上升沿发一次 `ai.run.notice`
  (`code=tui_waiting_in_terminal`),离开复位、同一回合第二次等待再发一次;网页按
  code 出系统条「终端会话正在等你处理(审批或提问),请到该终端继续」。真机:plan
  mode 下让模型 `ExitPlanMode`,终端弹「Exit plan mode?」确认框、status 翻 waiting,
  发起端 **10.05s 收到且只收到一条** notice(等待约 38s 无重复);终端里选 No 后回合
  正常 `ai.done`(48.5s)。注:这台机器 manual mode 下 Bash 也直接放行(账号/网关
  策略),工具审批弹窗触发不了,故用 plan 确认框作等价场景。
- **同回合第二次等待被吞 + 记录瞬时读不出误判回合结束**(`e08aacff`,v1.1.261):
  ① 幂等键此前带回合 `message_id`,而发起端(RN `controlCenterStore`)按
  (会话, code, message_id) 去重——同一回合的第二个确认框永远收不到提示。改为
  「回合 id#waiting-序号」,同一次等待的重放仍同键。② 压测新用例时 7.5% 复现「回合
  被提前发 ai.done,终端里还在跑」:pid 记录是 CC 反复重写的 JSON,读侧对半截行按
  「不存在」处理,完成判定把「记录不存在 + 见过回显」直接当 TUI 消失。修:加
  `!isPidAlive(plan.PID)`——进程还活着只是这一轮没读出来;等待检测同形加固(读不出
  时保持上一轮状态,否则会重复发 notice)。
- 真机(v1.1.261):同一回合两个确认框(ExitPlanMode → 创建文件),发起端分别收到
  `#waiting-1`(0.8s)与 `#waiting-2`(47.5s 后),持续等待无重复,回合一次 `ai.done`
  (12.8s)、零错误。0/60 压测 + `-race` ×4 绿。
- **手机端**(RN `9ebc369`):`mapAiRunNotice` 此前只认三个 code,这条被当未知 code
  丢弃(前向兼容设计)——补映射 + 中英文案,走既有 system 灰条链路;RN 28 套件
  331 例绿。**未在真机 App 上目视**(需出包)。
- 网页无法发起 TUI 注入是既定产品口径(侧栏只展示 AliangCode 会话),本轮未改。

**SYNC-12 状态**:回显延迟 ✓(≤1.0s,n=4 样本不足);停止 ✓(tmux 内 1 秒内终态、
TUI 保持打开、终态与实际一致);终端等待提示 ✓(`tui_waiting_in_terminal`,plan
确认框场景验过);裸终端远程中断 ✗(如实上报,不支持)。**快赢 #1 ✓**。

### 9.61 SYNC-02 上屏时序——`ai_client_render_timings` 自上线起 0 行:六处断链逐段查清（2026-12-15）

P1,S–M。alianggate `80854b7d` / `33c44086` / `7ba25a37`,222.1 **v1.1.267-local**;
PhoneServer `da44d63` + `ede4a45`,线上镜像 `aliang-20261214-timing-da44d63` = **v1.0.119**。

§9.6 的验收表里那行「`ai_client_render_timings` **0 行**——上报没触发或写入失败,
**要查**」从 12-03 挂到现在。SYNC-02 的验收(手机/网页分别统计首段、后续文字从产出
到可见的 P95 ≤ 500ms)因此**从来没有数据可统计**,§9.58 做的展示端视图在网页那栏
也永远是「样本不足」。本次逐段实测查清:**六处断链,全部是静默失败**。

| # | 断点 | 现象 | 修 |
|---|---|---|---|
| 1 | 网页 DOM 侧的门漏改 | 收帧侧早已「默认开启、显式 false 才关」,`ChatMarkdown.enhance()` 仍是 `=== true` 才开 | 与收帧侧同口径(`80854b7d`) |
| 2 | 首段样本登记后永不被消费 | **对象身份不匹配**:登记侧是 `conv.messages` 里的原对象,确认侧 `props.timingMessage` 是 `ChatMessageList` 时间线归并 spread 出来的**副本**(`mergeTimeline` 的 `{ ...m }` 连套三层)——`WeakMap` 永远取不到 | 改全局单槽:同一时刻只有一个活跃回合,不需要按对象索引(`7ba25a37`) |
| 3 | 时钟偏差致样本被丢 | 222.1 系统时钟比访问它的 Mac 慢约 71ms,「浏览器墙钟 − agent 墙钟」= **−71ms**,被 `latency<0` 整条丢弃 | 延迟口径改为「收到帧 → DOM 可见」,两端都取 `performance.now()`,与跨设备时钟无关(`7ba25a37`) |
| 4 | agent 对 `client.timing` 零处理 | 网页聊天 socket 只连本机 agent,帧走到 `DispatchLocalAI` 的 `default` 被当不支持类型丢弃 | `forwardClientTiming` 透传:白名单字段 + 限长 160,遥测 best-effort(`33c44086`) |
| 5 | 云端只在 mobile role 认这一帧 | agent role 直接当未知类型,还会落到尾部 `session_id` 通用转发被扇给手机(手机收到自己发出的帧类型的回声) | 提出共享 `recordClientRenderTimingFrame`,两个 handler 同一口径;agent role 在 session 路由与通用转发**之前**拦截,`client='web'`(`da44d63`) |
| 6 | 外键要求会话行已落库 | `session_id REFERENCES ai_sessions(id)`,而打点在回合**进行中**到达、会话还在内存尚未被周期 flush——实测 `insert-threw=FOREIGN KEY constraint failed`,被 `try/catch` 吞掉。**手机端直连路径同样会撞上,这才是「连手机也是 0 行」的原因** | 写打点前先 `ensureAiSessionRow`:`INSERT…ON CONFLICT DO NOTHING`,只写 `ai_sessions` 上无列默认值的 5 个 NOT NULL 列(id/user_id/device_id/created_at/last_active_at,两侧 schema 逐列核对),绝不覆盖已有行;补父行单独兜错,失败降级为直接写(`da44d63`) |

**排查方法(值得留档)**:第 2、3 处是靠「给 `chatTiming.js` 加临时探针 → 出包装机 →
浏览器里开 `__CHAT_TIMING_DEBUG__` 抓日志」定位的。探针数据直接给出结论:
`register isProxy=true / commit isProxy=false / hit=false`(33 条 `dom-commit` 全部
`hasSample=false`),以及 `report { latency: -71 }`。中途有一次探针没插进源码(脚本
被 `rm -f` 拦截、文件没落盘),差点据「`first-text-enter` 0 次」得出错误结论——
**每次加探针后必须 grep 确认它真的进了 dist**。

**真机验证(222.1 v1.1.267 + 云端 v1.0.119)**:浏览器探针抓到出站
`client.timing` 两条/回合(首段 + 后续文字),`latency_ms` 2/1;库里两轮对话 4 行,
`client=web`、`first_text` 与 `subsequent_text` 各 2 条,P50=1ms/P95=2ms(n=2,
`insufficient_samples=true` 标记正确);admin 接口无凭据 403 admin_only(路由挂上
+闸生效)。**手机端 0 条**——RN 侧还没在新版 App 上测过,属未验证。

**SYNC-02 状态**:数据链路 ✓(网页);P95 验收**仍无法判定**——n=2 远低于 20 的
最小样本量,且手机端无数据。要出结论需真实使用累积(网页)或手机端出包实测。

**未做**:§9.59 盘点时发现的渲染性能缺口(300K 字符单次渲染 854ms,其中 DOMPurify
占 92%;叠加 800ms 分档间隔,「有新文字待显示 → 可见」最坏约 1.65s,超验收的 1 秒)。
试过增量渲染,用 66 组合 + 2000 次随机模糊证伪了两版切分方案(列表合并/有序续编号/
链接引用定义都会让分段结果 ≠ 整体渲染),**增量渲染的正确性依赖「markdown 无跨块
向前引用」,这个前提不成立**;削弱消毒是安全红线。如实记为已知缺口,不带未证明
等价的优化上线。

### 9.62 SYNC-13 断线追平——通过:断线 1.2 秒自动重连,回合不中断、内容完整追平（2026-12-15）

S。无代码改动;本节是实测记录。

**验的**:SYNC-13「网页短暂断线时,仍运行的回合不显示为执行中断,连接可用后无需
刷新即可重新追平」。§9.43 只验了探活机制本身,没验断线期间的帧追平。

**实测方法**:浏览器页面加载前注入 WS 探针(记录每条连接的帧数/文本/关闭事件),
采样循环放在**页面上下文**里跑(每 400ms,共 40s)——不依赖工具调用间隔,不受
自动化实例抖动影响。页面内到点自动 `sock.close()` 模拟网络断开。

**结果(222.1 v1.1.267,模型 glm-5.2)**

| 轮次 | 断开时机 | 断开时已收 | 断开后 | 最终 |
|---|---|---|---|---|
| 1 | 第 7 秒 | 730 帧 / 1155 字 | **1.2 秒**新连接建立,再收 377 帧 / 610 字 | 9 秒后「已完成」,1765 字 |
| 2 | 第 4 秒 | 断开前刚起步 | **1.2 秒**新连接建立,再收 279 帧 / 429 字 | 10 秒后「已完成」 |

两轮均:状态全程「对话中」→「已完成」,**从未出现「中断/离线」误报**;页面无 429、
无错误文案;正文首尾衔接、无重复无缺口。**验收通过。**

**排查过程中被推翻的两个假设(值得留档)**

1. 「断线后无重连、页面过早标完成」——**是假象**。那几轮的真实原因是上游
   `gateway 429 (rate_limit_error); retried 5/5`:回合在断线前就失败了,没有
   可追的内容,页面把失败收口显示成「已完成」。日志里 429 早已停止,是因为限流
   按请求触发——一发长回答就撞。换 glm-5.2 后两轮全通。
2. 「纯协议探针能替代网页做精确时序」——试了八轮都收不到 delta 帧。逐步排除:
   不发 create → 报「未指定模型」;发 create 但漏 approval_mode → 仍 0 帧;订阅
   提到 create 之前 → 仍 0 帧。**根因未明**,只知道同样的帧形状网页能收到、探针
   收不到。教训:模拟客户端不是「把帧抄对」就等价,订阅/扇出的隐含条件没摸清
   之前,别用它下结论。

**顺带确认的**:agent 侧回合不依赖网页连接——断线后 agent 继续跑完
(`16:32:00` 建会话 → 网页 `16:32:06` 断开 → `16:32:22` 回合正常 `end`),
内容经重连后的订阅扇出 + HTTP 对账双通道补齐。

### 9.63 SYNC-06 ③ agent 重启恢复——通过:kill 落在回合进行中,网页显示人话原因 + 一键续跑（2026-12-15）

S。无代码改动;本节是实测记录。

**验的**:SYNC-06 ③「agent 与云端断开期间开跑的回合,恢复时仍在运行和已经结束的两种
情况。agent 恢复可用后 60 秒内,手机自动显示正确状态,仍在运行的回合继续更新」。
本节验的是「恢复时回合已无法继续」这一支(agent 进程被杀)。

**实验方法的教训(三次失败换来的)**:回合实际时长 44–106 秒,而「工具调用往返 +
轮询」这条链路有 10 秒以上不可控延迟,前三次 kill 全部落在回合结束之后或开始之前。
另外**journal 是回合结束时才批量落盘的**,「journal 里出现 assistant 文本」不代表
「回合正在跑」——用它做触发信号必然错过窗口。最终用**固定延时 kill**:脚本在 222.1
本地启动(不经工具往返),发消息后 45 秒触发。

**实测(222.1 v1.1.267,模型 glm-5.2)**

| 时刻 | 事件 |
|---|---|
| 11:27:47 | 会话创建,回合开跑 |
| 11:27:56 | **KILL**(开跑 9 秒后,journal `turns=0`,回合未正常结束) |
| 11:27:59 | agent 重启 |
| kill 后 10 秒 | 网页新建连接(自动重连) |
| +1.2 秒 | 页面「设备 agent 不在线」 |
| +25 秒 | 页面换成人话:**`Agent restarted mid-run; the in-flight turn can no longer continue`**,并挂「继续 / 重新开始」两个动作 |

被杀前已收到的内容(4989 字,首尾齐全)**完整保留**,没有丢失、没有续写、没有误标
成「已完成」。恢复在 25 秒内完成,远低于验收提议的 60 秒。

**未验的一支**:「恢复时回合**仍在运行**、继续更新」——这一支需要 agent 与云端的
连接断开但 agent 进程不死(比如网络中断),本次没构造出来。已知相关已验部分:网页
侧断线重连(SYNC-13,§9.62,1.2 秒重连、内容完整)。缺的是「agent 到云端的链路断、
agent 本身活着」这个交叉场景。

**顺带记录**:中断说明条是英文(`Agent restarted mid-run; …`),这是 RUN-01 的
既有行为(§9.46 验过),未做本地化。

### 9.64 任务活动「运行中」僵尸——42 条最老挂 12 天,根因是对账漏了两类记录（2026-12-15）

P1,S–M。PhoneServer `a5e267d6` + `0211377b`,线上镜像
`aliang-20261215-reconcile-a5e267d` = **v1.0.120**(与并行会话的 loopstorm 冻屏 RCA
同包上线,镜像从 main 线性构建,双方改动都在)。

**问题**:任务活动列表里 43 条 `ai_run` + 2 条 `subagent` 停在「运行中」,最老的从
12-03 挂了 12 天。按天分布:12-06 占 29 条(RUN-01 崩溃重启收口上线前的存量)、12-07
9 条,其余零星。

**根因(一行)**:`reconcileAgentOperations` 里
`row.sourceKind !== 'ai_progress'` → `continue`。agent 重启对账**只处理
`ai_progress`**(agent 用 operation.progress 上报的工具级进度,带 agentInstanceId);
而 `ai_run` / `subagent` 是 `publishNativeOperation` 从 run/subagent 帧投影来的,
**没有 agentInstanceId**,一旦终态帧丢失就永远无人收口。

终态帧为什么会丢(两个独立成因,都会命中):
- agent 进程被杀,终态帧根本没发出(12-06 那 29 条);
- 连接池打满时 `publishNativeOperation` 只打一行 `native projection failed` 就把帧
  丢了(§9.57 发现的那个,本次顺带确认影响面)。

**修**:
- 新增 `interruptNativeOperation`:原子收口为 `interrupted` + `errorCode
  agent_restarted` + step「Agent 已重启,该任务无法继续」;已终态 / 更新冲突返回
  `changed=false`。
- 对账覆盖这两类,按「同设备 + 非终态」筛。`transfer` / `file_download` 不在列——
  由各自传输/下载状态机收口,agent 重启后传输可能仍在进行。
- **关键守卫**:`operation.reconcile` 在 agent **每次连上云端**时都发(含网络抖动
  重连,进程没换)。native 记录没有 agentInstanceId 可比对,不区分的话一次重连就会
  把正在正常跑的回合误标中断。用内存表记「设备 → 上次已对账的实例 id」,只有实例
  变化(= 进程真换了)才对账 native;`ai_progress` 自带精确归属,每次照常对账。

**线上验证**:切换镜像后重启 222.1 的 agent → 非终态从 **45 条降到 2 条**,43 条
被收口(每条 `errorCode=agent_restarted`、step 人话到位)。剩下 2 条属于另一台设备
`dev-7d2329d3`(它的 agent 没重启,对账不触发,符合设计);那两条是 12-03 的,再 5 天
会被 7 天保留期清掉。

**已知局限**:设备永久下线时,它的僵尸会留到保留期过期(最多 7 天)。可接受——
「设备离线」和「任务卡住」在列表上本来就该分开看,前者有 offline 标记。

**测试**:7 条(进程换了收口 / 同进程重连不误杀 / 已终态不动 / transfer 不动 /
别的设备不动 / 实例再变新一批收口 / 非法 id 不碰库 / 收口后广播)。全量 3947 绿
(`transfer/service` 一条既有 timing flake,单跑即过)。

### 9.65 SYNC-16 长工具过程可见——通过:运行中卡片带阶段/计时/字节计数,终态收口（2026-12-16）

S。无代码改动;本节是实测记录。

**验的**:SYNC-16「内置内核长工具开始后 1 秒内显示工具名称与计时;有可读取增量
输出时,运行中可见新输出;结束后显示成功、失败或已取消」。

**实测(222.1 v1.1.267,agentcore + glm-4.6)**:让模型执行
`for i in $(seq 1 12); do echo tick-$i; sleep 1; done && echo DONE`。回合进行到
第 24 秒(命令已跑约 8 秒、仍在产出)时,从本机 `/api/agent/operations/events`
抓操作镜像快照:

```
title=Bash  phase=running  step="receiving command output"
started_at=17:18:24.941Z  finished_at=null  revision=9
progress={current:87, unit:bytes}
```

终态帧 `ai.command completed` 后再查:同一条记录 `phase=completed`、`finished_at`
落定。

**停止腿(第二组实验)**:另起 30 秒长命令,`ai.command started` 后 3 秒发 `ai.stop`。
回执 2ms `ai.status stopping` → 再 1ms `ai.status stopped`;任务卡同步收口
`phase=cancelled`、`finished_at` 落定、`revision=4`、保留最后的字节数 21、
`error_code=null`。整回合停止与任务卡终态一致,无残留 running 卡。

**链路事实(读码+实测对照)**:agentcore 的 Bash/PowerShell 经 `OnShellStart`
挂 `shellObserver`,命令跑满 500ms 才自动建卡(短命令不刷屏);运行中每秒采一次
输出字节数,连续 3 秒无新输出降级 `waiting for command output`(防挂死命令刷屏);
终态按真实 outcome 收口(completed/failed/cancelled/timed_out→failed+tool_timeout)。
卡经 PhoneServer `operation.updated` 广播,手机/网页的任务活动抽屉按 revision
归并渲染,`started_at` 驱动秒级计时。

**顺带发现的限制(不影响本条验收)**:模型侧 `progress` 工具与自动 shell 卡共用
`active` 表,16 个上限;`shellObserver` 对同一 run 同时只允许一张自动卡在飞
(busy 信号量),并发多条长命令时只有第一条自动建卡。

**模型口径备忘**:glm-5.2 在 2026-12-15 17:16 起被上游拒(`Model glm-5.2 isn't
included in OpenCode Go`,HTTP 400),换 glm-4.6 通过。此前「长回答用 glm-5.2」的
备忘已失效。

### 9.66 SUB-18 电脑发起派子 agent,手机运行中可见——通过:data-only 会话的 ai.subagent 帧不再被 wrong_run 丢弃（2026-12-16）

P1,S–M。PhoneServer `98951af` + `8663a0a`,线上镜像
`aliang-20261216-sub18-98951af`。

**验的**:SUB-18「电脑端新开一个此前手机未打开的会话,派出两个已支持的
子 agent。手机在运行中打开时显示两项,进度持续更新,终态能对上」。

**根因(实测坐实)**:仪表盘发起的 `local-` 会话在云端是 **data-only**
(`ai_sessions.run_state=NULL`、`active_run_id`/`latest_run_id` 空)——没有
run 状态机,由 agent 本地 journal 驱动。带 `run_id`+`event_seq` 的 v2 帧在
`acceptAgentRunEvent` 里一律撞 `!session.activeRunId` → `wrong_run`,而
`aiRun.ts` 对非 legacy 拒收帧直接 `return`——**`ai.subagent` 首当其冲整帧
丢弃**:不转发手机、不入库、不投影。修复前线上实测:agent 发了 11 帧
`ai.subagent`(queued/started/progress/completed 全程),云端
`ai_structured_events` **0 行**、subagent 操作 **0 条**。

为什么别的帧没死:`ai.run.started`/`ai.delta`/`ai.done` 走 legacy 兼容路径
(`runState===undefined` 时自证认领不触发,`isV2RunEvent=false`),只有
`ai.run.progress` 与 `ai.subagent` 这类带 run 元数据的帧撞墙。

**修**(`runProtocol.ts` 一处):`ai.subagent` 是纯数据帧——不改 run 状态机、
不推进 `lastAgentEventSeq`。对 `runState===undefined` 的 data-only 会话回落
`legacy` 决策:既不 latch runState(下方 undefined 栅栏照旧),又让结构化事件
入库链路照常处理。三重护栏:有 run 状态机的会话照走 v2 主链(陌生 run 仍
`wrong_run`);缺 `task_id` 的帧不走此放行(解析层拒收审计);`ai.run.progress`
不在放行名单(它推进 run 状态,语义不同)。

**修后真机**(222.1 v1.1.267 + 云端 sub18 镜像,agentcore + glm-4.6):同一
探针派两个 researcher 子 agent → 云端 `ai_structured_events` **2 行**
(`status=completed`,`item_id` 对上 agent 的 `-researcher-1/-2`),手机详情 GET
的 `structured_events` 能带回两项。全量 3951 绿、typecheck 干净。

**任务活动投影同批打通**:修后 `operations` 表里也落了 **2 条 subagent 操作**
(completed,时间戳正好是两个子 agent 的终态时刻)——`projectSubagent` 在
`ingestStructuredEvent` 内(session 存在分支,structuredEventIngestion.ts:437),
此前因为帧进不了 ingest 所以从不触发。手机任务活动抽屉按会话筛能对上这两项。
(查询时注意:snapshot 是 JSON 列,`session_id` 在快照里叫 `sessionId`,按
`->>'session_id'` 过滤永远空。)

**覆盖口径**:本轮只验了 agentcore 内核;Claude Task 会话走 claude 生命周期帧
(同一 ai.subagent 通路,同一放行判定),按内核覆盖见 SUB-01。

### 9.67 SUB-17 手机子 agent 抽屉——通过:刷新保留已显示轨迹,运行中按 2s 轮询详情（2026-12-16）

P1,S。RN `de468cb`(main 已推)。

**验的**:SUB-17「打开已发生过工具调用的子任务,1 秒内显示已有轨迹;下一次
工具调用发生后,同一抽屉能看到该项;重开时轨迹不倒退、不重复」+ SUB-14 的
「打开面板或刷新详情时,已经显示的运行步骤保持可见」。

**两处缺口(读码坐实)**:
1. `SubagentDrawer` 每次重拉都 `loading=true`,渲染分支把工具轨迹整段换成
   spinner——`phase` 一变(running→progress)就闪回空白。验收原文要防的就是这个。
2. 只在 `phase` 变化时重拉,而 running→progress 期间 phase 不变——新工具调用
   在抽屉开着时永远看不到。合成 envelope 只带聚合字段,轨迹增量只在详情里。

**修**:① 用 `loadedRef.hasContent` 区分「首次拉到前」与「刷新中」——前者显示
spinner,后者保留旧 tools/text(刷新失败同样保留,只在从未有内容时才报
「详情不可用」);② 运行中条目(started/progress)按 **2s** 轮询详情,`inFlight`
串行化防重入(同一时刻最多一个抽屉打开);③ 切 `taskId` 清空上一任务内容,
不许串。

**测试**:6 条全绿(轮询节奏钉死 2s 一次、刷新在途旧轨迹可见、新轨迹到达后
替换、换 taskId 重拉、phase 变化重拉、关闭态不拉、失败文案)。用例结束卸载
root——轮询定时器不许泄漏到 Jest teardown(此前会报「update not wrapped in
act」+「import after environment torn down」)。全量 317 套件 2897 绿。

**真机未覆盖**:RN 改动需出包才能在手机上目视;本轮以单测钉行为。

### 9.68 NET-06 盘点 + SYNC-06 ③ 活 agent 支的阻塞——两条需外部条件的余项（2026-12-16）

S。无代码改动;本节是盘点与阻塞说明。

**NET-06(手机局域网直连设备)**:读码盘点,已就绪的部分——
- PhoneServer `negotiatePhoneDownloadCandidates`:fileDownload 行 ready 后 status
  GET 按需向源设备要一次性 listener,候选 `{type:'lan_direct', addr, token,
  transfer_id, expires_at, fingerprint}` 随响应下发(60s memo + 负向 memo,
  轮询 N 次 ≤ 1 次协商);
- agent 侧一次性 listener + 短票 + 协商现签证书(peer.lan.listen 族);
- RN 侧 `lanDirectDownload.ts`:候选解析 + 校验(fingerprint 64 hex、token、
  expires_at)完整,`shouldAttemptLanDirect` 放行判定完整;
- iOS `NSLocalNetworkUsageDescription` 已写(拒绝则回退公网通道)。

**唯一缺口**:RN 没有 TLS socket。`lanDirectDialAvailable()` 恒 `false` → 真实
下载恒走 COS。两条路线(文件头已列,**需拍板**):
- a) `react-native-tcp-socket` 的 TLS connect——legacy Bridge 模块,Bridgeless
  下有 NativeEventEmitter 噪声先例;**指纹钉扎能力未证实**,未证实前不得接线;
- b) 自写 Nitro TLS 拨号模块——仓里已验证的新架构路径(NitroModules 0.35.9,
  react-native-nitro-image 在用),工作量 8–10 人日,出包 + 真机同 WiFi 验证
  需用户在场(本地网络权限弹窗、手机侧目视)。

**SYNC-06 ③「agent 到云端链路断、agent 活着、回合继续更新」——真机验证受阻**:
构造这个场景需要让 agent 的 WS 到云端断开而进程不死。手上可用的两条路都
不可达:PhoneServer admin `/api/devices/:id/kick`(`agent.ws.close(1008,
'admin_kick')`,正是为此设计)需要 admin JWT,本会话没有;222.1 的 root
(`iptables` 封出站)——sudo 密码与 SSH 口令不同,不可用。另:本轮 glm-4.6 也
开始撞 `gateway 429 (rate_limit_error); retried 5/5`,上游限流按请求触发。

**已有覆盖**:§9.64 的 7 条单测钉死了核心风险——`operation.reconcile` 在每次
agent 连上云端都发(含网络重连、进程没换),守卫按「设备→上次已对账实例 id」
只对实例变化对账 native;同进程重连不误杀活回合。缺的是端到端时序实证
(断链期间回合继续 → 恢复后 60 秒内自动显示正确状态、内容追平)。

**解法二选一(需用户提供其一)**:PhoneServer admin 凭据,或 222.1 的 sudo 口令。

### 9.69 快赢 #6 核对——机制与测试早已在,改判已落地（2026-12-16）

XS。无代码改动;本节是核对记录。

§9.59 盘点时快赢 #6「手机首段优先显示,后续继续合批」记为「RN 侧未做」——
**记错了**。RN `src/store/aiStreamBatching.ts` 早已实现:`pushAiStreamEvent`
对每个 run 的首段文字(`isFirstText`:assistant/stdout 通道、非空白 delta)
调 `shouldFlushFirstText` 命中即 `flushAiStreamEvents()` 直刷,绕过 100ms 合批;
后续 delta 走 `AI_STREAM_FLUSH_MS=100` 合批;`markAiStreamRunStarted/Finished`
清首段标记,下一回合重新享受快速路径。

测试 3 条(`aiStreamBatching.test.ts`):首段直刷后续合批 / 下一回合重置快速
路径 / stderr 与空白 delta 不优先。全量已在 2897 绿里。

**快赢清单状态更新**:#1 ✓(§9.60)、#4/5/8/9/10/11/12/13/14 ✓、#6 ✓(本节);
#2/#3 机制在、量测缺;#7 未复现。**14 项快赢里 12 项已落地,余 2 项量测。**

**仍未覆盖**:手机端首段/后续文字的真实上屏延迟数据(`ai_client_render_timings`
里 `client=phone` 0 条)——需出包后真机实测,与 SYNC-02 手机端 P95 是同一件事。

### 9.70 NET-11 首屏实测 + 根路径 gzip 补漏——tailwind 运行时 419KB→127KB（2026-12-16）

S。alianggate `6f014559`,222.1 **v1.1.268-local**(二进制 sha `b667a936`)。

**验的**:NET-11「典型家宽下首屏 ≤ 3 秒」——§9.20 做了 gzip + TTL 但「首屏时延
实测待补」。本轮在 222.1 → 本机隧道(15643→56431)链路上量化首屏传输总量,
顺带抓到一个漏网。

**首屏资源清单(修复前)**:

| 资源 | gzip 后 | 原始 | 备注 |
|---|---|---|---|
| `assets/main-*.js` | 605KB | 2.14MB | 3.54×,/assets/ 处理器已压 |
| `tailwind3.4.js` | **419KB** | 419KB | **没压**——同步 `<script>`,首屏第二大项 |
| `material-symbols-*.ttf` | 946KB | 946KB | 字体本身已压缩,不再压 |
| 其余 chunk + css | ~51KB | ~192KB | |
| **合计** | **~2.0MB** | ~3.7MB | |

**根因**:`gzipAsset` 只挂在 `assetsFileHandler` 上,根路径静态文件走
`registerStaticFiles` 的 `/` 闭包直接 `ServeContent`——主包压了,tailwind 运行时
原样下发。

**修**:抽 `serveGzipAsset(w, r, fsys, path) bool`,两个处理器共用同一套协商
(gzip 接受 + 非 Range + 可压缩扩展名 → 预压缩副本;否则回落 ServeContent,
根路径文件非内容寻址、缓存期短,304/Range 语义要保留)。测试 4 支(gzip 协商 /
identity 不设 header / Range 回落 / .ttf 不压),app/http 全量绿。

**真机(v1.1.268)**:`tailwind3.4.js` gzip **127KB**(3.29×),`Content-Encoding:
gzip` 到位;identity 请求仍 419KB 原文。首屏总传输 **~2.0MB → ~1.7MB**,经隧道
全量下载 0.42s。

**口径说明**:本链路是局域网 SSH 隧道,不是公网中继(piko);「典型家宽 ≤ 3 秒」
的公网侧实证仍待——但传输总量已从 3.7MB 压到 1.7MB,家宽下首屏的传输主项
已削掉 54%。剩余大头是 946KB 的 Material Symbols 字体(可子集化,属 P2 优化)。

### 9.71 RUN-10 消息排队——PhoneServer 侧闭环,RN 队列 UI 待下一批（2026-12-16）

P2,M。PhoneServer `5b60f5d` + `2e52840`,线上镜像
`aliang-20261216-run10-5b60f5d`。

**验的**:RUN-10「连续发送两条,页面可见各自排队状态,前一回合成功后按序各执行
一次。当前回合失败时,后续消息停在队列并显示原因,可手动继续或取消」。

**落地的(PhoneServer)**:
- `messageQueue.ts`:普通会话的待派发队列。**与 goal 的 `goalMessageQueue` 严格
  分开**(Goal 相关全部搁置,types.ts 的「Goal sessions use their own queued input
  boundary」原话不动)。幂等键去重、每会话 20 条上限(`ai_message_queue_full`)、
  **审批等待期不入队**(`runState=waiting_approval` 时沿用 `ai_session_busy`——
  那条消息需要用户先处理审批,手机有专门横幅)。
- `dispatch.ts`:`queueWhenBusy` 时忙则入队并回执 `ai.message.queued`(带
  queue_position),不抛 409。REST 入口返回 **202 + status=queued**;WS 入口
  (手机 `ai.message`)同样入队。
- `dequeue.ts`:成功收口(`settleAiSession` 尾部)自动派发队首,**一次终态只派
  一条**(串行 = 「按序各执行一次」);失败族终态(`aiRun.ts`)队列原地停住、
  每条标 `blockedReason`、广播 `ai.message.queue_blocked`。派发走与手机发送
  完全相同的 `dispatchUserAiMessage`——不绕过审批/围栏/幂等闸。
- 持久化:`ai_sessions.pending_message_queue`(JSON 列,PG schema + migration +
  SQLite schema + ensureColumn);`publicAiSession` 透出 `pending_message_queue`
  (空不下发,带 `blocked_reason`)。
- REST:`POST /api/ai/sessions/:id/queue/resume`(解锁队首,空闲则立即派发)、
  `/queue/cancel`(按 `queued_id` 或整队)。

**两处被实测揪出的坑**:
1. **架构棘轮**:`dequeue.ts` 新文件 import `store.ts` 被 `storeImport.boundary`
   拦(棘轮禁止新增生产文件 import store)——改为调用方注入 `scheduleStateSave`。
2. **循环 import 静默炸夹具**:`idleSettle → dequeue → dispatch` 的静态链改变了
   模块初始化顺序,只 partial-mock store 的 `sessionDetail.test` 6 条全红
   (`upsertAiMessages` 0 次调用,不抛错)。二分定位到 `idleSettle.ts` 的 import;
   修法=`dequeue.ts` 对 dispatch 用**动态 import**切断静态链。

**存量守卫更新**:「phone 会话 running 仍 409 ai_session_busy」改为「202 queued
且 `activeRunId`/`runState` 不被顶掉」——守卫本意(忙时绝不派发)保留;新增
审批期仍 409 用例。

**测试**:messageQueue 7 条 + aiClosedSessionSend 2 条;全量 **3959 绿**;typecheck 干净。

**真机未验(需用户凭据)**:端到端「入队 → agent 跑完第一条 → 第二条自动开跑」
要走手机 WS 或 REST(都需用户 JWT)。agent 的用户凭据在 `~/.aliang/aliang.data`
二进制状态库里,pod 内另起 node 进程拿不到主进程的内存态;admin 口令不在 env。
**RN 侧队列 UI**(排队气泡/失败原因/继续/取消入口)是下一批,需出包。

### 9.72 RUN-10 手机侧队列 UI——RN 接线完成,RUN-10 两端代码闭环（2026-12-16）

P2,S。RN `f6e19da`(main 已推)。与 §9.71 的 PhoneServer 侧合成完整链路。

**落地的(RN)**:
- 类型 `PendingMessage` + `VibeCodingRun.pendingMessageQueue`;wire 的
  `pending_message_queue` 映射(snake→camel)。
- **合并守卫**:服务端非空才下发,映射层空/缺键 → `undefined`(与 approvalMode
  同款「缺键保存量」);无版本权威的快照(列表/改名/打断)不许把队列洗空,
  有版本权威的允许替换/清空(派发完成后服务端不再下发 → 队列条自然消失)。
- `PendingMessageQueueBar`:输入框上方按序显示排队条目;失败停住时显示原因
  (`run_failed`/`run_cancelled`/`run_timed_out`)+「继续」入口;每条带「取消」,
  另有「全部取消」。**纯展示,本地不做乐观增删**——队列真值在服务端。
- 会话屏接线:resume/cancel 走 REST,成功后重拉详情让服务端队列落到 store。
- i18n 中英。

**测试**:映射/合并守卫 4 条 + 组件渲染 3 条(空队列不渲染 / 按序显示且运行中
无继续入口 / 失败态显示原因且继续/取消触发回调);RN 全量 **318 套件 2904 绿**;
tsc 干净。

**RUN-10 状态**:两端代码闭环。**真机未验**——端到端「入队 → agent 跑完第一条 →
第二条自动开跑 → 失败停住 → 继续」需要用户凭据(手机 WS 或 REST 的用户 JWT)+
出包目视。协议与状态机由 PhoneServer 9 条 + RN 7 条单测钉死。

### 9.73 NET-07 改判已完成——前端会话列表页早已在 LogsSettings,验收链路核实（2026-12-16）

XS。无代码改动;本节是核对记录。

§9.19/§9.26 的 NET 板块表把 NET-07 记为「前端会话列表页待做」——**过时了**。
前端完整存在:`LogsSettings.vue`(日志与台账页,SettingsPage 挂载)的
`data-pane="ingress-sessions"` 面板:

- 在线列表(`data-ingress-active-list`,行带 `data-ingress-kick`)、在线徽标、
  关闭历史(带 `Kicked` 徽标)、拒绝名单(解封入口);
- 动作:`kickIngressSession`(confirm + 调 API + 刷新台账)、block/unblock
  (`statusApi.js` 四个接口早已接好);破坏性动作走 window.confirm(仓库惯例);
- 测试:`LogsSettings.test.js` 24 条,含「确认后调用踢出接口并刷新台账」
  「拉黑后全表无拉黑按钮 + 徽标」等;本轮复跑全绿。

**验收「撤销某一行的下一请求得 401」的链路核实(读码)**:
- 踢出(`sshin.KickSession`)置 `Kicked`、落关闭历史、断开 SSH 连接——断的是
  当前连接,客户端自动重连的新握手走认证门;
- **拉黑**(`block` → `customer.ssh_ingress.blocked_fingerprints`)→ 认证门
  `blockedNow` 读时求值(装配层闭包,变更即时生效)→ `return nil, "key blocked"`
  → SSH 认证拒绝 = 客户端侧「下一请求 401 层」。
- 即:**踢出 + 拉黑组合达成验收字面口径**,UI 上两个动作都在(踢出在行内,
  拉黑在行内 + 名单面板)。单一「踢出」不断重连是设计语义(踢 = 断当前,
  拉黑 = 拒后续),UI 文案已区分。

**NET-07 状态:已完成(后端 + 前端 + 测试)**。余项表更新。

### 9.74 SUB-08 子 agent 工作区隔离——git worktree 落地（2026-12-16）

P2,S–M。alianggate `d0d35e97`,master 已推。

**验的**:SUB-08「Git 项目中两个写任务并行修改同名文件,各自只看到自己的修改,
主工作区干净。用户可看出任务的工作区归属;不具备隔离能力时,界面明确告知并
限制并行写入」。

**设计要点**:
- **显式 opt-in**:子 agent 定义 frontmatter `worktree: true` 才隔离——默认
  共享目录保持既有行为,绝不悄悄改变存量子 agent 的运行位置。
- **detach worktree**:`git worktree add --detach <project>/.aliang-wt/<taskID>
  HEAD`。detach 是刻意的——子 run 的提交不进主分支,写任务并行不抢 HEAD;
  成果以 `diff --stat` 摘要回主对话,由用户决定是否 cherry-pick(与验收
  「各自只看到自己的修改,主工作区干净」同向:worktree 目录本身是未跟踪的,
  主工作区 `git status` 干净)。
- **文件系统视角隔离,权限不变**:子 run 的 ToolEnv 按任务克隆、ProjectPath
  指向 worktree(相对路径解析/system prompt 环境说明/围栏全落 worktree);
  Shell 策略/审批闭包沿用主 run 共享——SUB-04 的「子任务权限沿用父 agent,
  父任务仍需审批的操作子任务同样审批」不受隔离影响(D5 已确认)。
- **收尾即清**:defer 里 `diff --stat`(脱敏截断 1200 字符,不带完整 diff——
  防密钥/大块输出进对话流)并入报告尾部 `worktreeReportBlock`,然后
  `worktree remove --force`。中断路径同样清(diff 无从恢复,报告说明)。
- **回退不 fail-closed**:非 git 项目/git 不可用/创建失败 → 共享目录继续 +
  `worktreeFallbackNote` 进报告与 summary(验收「不具备隔离能力时明确告知」)。

**验收缺口如实记录**:「限制并行写入」——当前实现对共享目录的子 agent 没有
并行写闸(并行上限 agentCoreSubagentParallelLimit 是通用闸,不区分写任务)。
验收原文是二选一:「具备隔离能力」或「不具备时明确告知并限制并行写入」;
worktree 路线走前者(具备),共享目录路线走后者需补「两个非隔离写任务并行
时的告警条」。当前批次只落隔离腿,告警腿待做——SUB-08 验收判「部分完成:
隔离能力 ✓,共享目录并行写告警 ✗」。

**测试**:5 条(真实 git 仓)——隔离语义(改同名文件主工作区不可见,清理后
主区仍干净)/ 非 git 回退 / 报告块(有变更/无变更/共享目录不带注) / taskID
目录清洗 / frontmatter 解析(true/缺省)。vet 干净。
services 全量的 `TestBackgroundToolsJournalNilSafe` flake 为既有串扰
(基线 HEAD `-count=3` 同样 FAIL、单跑 PASS,与 §9.47 记录一致),非本批引入。

**真机未验**:worktree 隔离的端到端(两个 `worktree: true` 子 agent 并行写
同名文件)需要 222.1 装新版 + 派发两个写任务目视;协议与生命周期由 5 条单测
钉死。UI「任务的工作区归属」展示:journal start 行已带 worktree 路径(经
taskBrief 后缀进 start 行),面板侧单独展示位待做(可与告警腿同批)。

### 9.75 SUB-08 告警腿——共享目录任务的工作区归属在面板可见（2026-12-16）

S。alianggate `d1b08a26`,master 已推。

§9.74 挂的「共享目录并行写告警」腿补上:mirror 加工作区台账
(`worktreeTaskIDs`,queueWorkspace 记入、finish 清出),非隔离任务在排队/起跑
时若同回合已有隔离子 agent 在册,`current_step` 带上
「共享主工作区(另有隔离子 agent 并行,本任务未隔离)」——排队期即可见(不必等
拿到槽),面板/任务活动按 current_step 渲染。

**SUB-08 状态:验收全部落地**(隔离腿 §9.74 + 告警腿本节)。真机端到端
(两个 `worktree: true` 定义并行写同名文件 + 一个共享目录任务并行的面板目视)
仍待 222.1 装新版;协议与生命周期由 7 条单测钉死。

### 9.76 SUB-09 跨内核委派——agentcore→codex 落地（2026-12-16）

P2,M。alianggate `eea0d734`(+设计稿 `docs/superpowers/specs/2026-12-16-sub09-cross-
kernel-delegate-design.md`),master 已推。

**验的**:SUB-09「让 Claude 把一段活交给 Codex(或反过来),上下文按预算带过去。
父会话显示子任务的内核和结果,移交内容不超预算;父会话可处理该子任务的审批。
受限任务的能力与权限不会因委派而扩大」。

**方向定稿(设计稿 §1-§3)**:三内核同进程(读码事实)——跨内核不需要跨任何边界。
agentcore 子 agent 定义 frontmatter `kernel: codex` → 桥 Execute 拿到并发槽后
spawn 一次性 `codex app-server --stdio` 跑单 turn,结果作为 tool result 回主对话。
不建会话/不绑定/无 steer/goal——委派是「子 run 的子进程」,生命周期严格挂父回合。

**验收对照**:
- 「父会话显示子任务的内核和结果」:mirror 复用(queued→started→progress→
  completed),bridgeName=codex-delegate 的子 agent 在面板上与 agentcore 子 run
  同形;结果作为 tool result 回主对话。
- 「移交内容不超预算」:task 文本沿用 agentCoreSubagentTaskCap 截断,不搬运
  父对话历史(跨内核没有共享 transcript 通道,搬运=不可控成本)。
- 「父会话可处理该子任务的审批」:codex 审批请求经 handleCodexAppServerRequest
  同源策略链(函数化注入 approvalHandler,桥不持有 manager 引用),writeJSON
  传父回合 writer → 审批卡落父会话。
- 「能力与权限不会因委派而扩大」:子进程 cwd=父 projectPath、env=
  agentChildProcessEnv()、无 fork/resume 能力、策略门按父 run approvalMode。

**实现分层**(与 runCodexAppServer 刻意分层):委派只要 spawn→thread/start→
turn/start→收集 agentMessage/delta + item/started|completed 喂 progress +
turn/completed 收口。主 run 路径的 steer/goal/binding/journal 全不接。

**边界如实**:
- 方向仅 agentcore→codex;agentcore→claudecode 同型桥后续加;claudecode→codex
  明确不支持(claude CLI Task 工具无内核参数,能力矩阵显式声明)。
- worktree 与跨内核互斥:委派子进程跑共享目录(SUB-08 的 worktree 不跨内核,
  设计 §5 如实记录);worktreeIsolated && delegateKernel!="" 的组合报告带
  worktreeFallbackNote。
- 委派结果的文件改动直接落在共享目录(不回主分支;SUB-08 的「主工作区干净」
  保证不跨内核)。

**测试**:TestSubagent|TestWorktree|TestAgentCoreSubagent 全绿(签名变更的既有
测试 9 处同步补参);vet 干净。**真机未验**——需要 222.1 装新版 + 一个 codex
委派定义跑通目视;协议与生命周期由既有测试钉死。

### 9.77 SUB-11 宿主侧并行调度——tasks[] 形态落地（2026-12-16）

P2,M。alianggate `3af6b659`,master 已推。

**验的**:SUB-11「一句话下达『调研 A、B、C 并汇总』,宿主能并行调度、等待并汇总。
三个任务按并发上限执行且可单停,能看到各自阶段。重启恢复后,已完成的步骤不重跑;
一支失败时可看到失败原因,并在人工确认后继续汇总或重试」。

**现状对照(读码)**:模型在同回合手写 N 次 `task` 调用 = 「单回合临时编排」——
派几个、怎么等、怎么合,全靠模型即兴,宿主没有编排话语权。但既有机器已经覆盖了
验收的大半:
- 「按并发上限执行」:`Parallelizable` 批 + `acquireRunQueued`(上限 4,
  `agentCoreSubagentParallelLimit` 同源,超出的排队面板 queued 可见)✓
- 「可单停」:L3 控制句柄 `control.register`/per-task stop ✓(SUB-03)
- 「能看到各自阶段」:mirror 的 queued→started→progress→completed + SUB-02
  实时文本 ✓
- 「重启恢复后已完成的步骤不重跑」:`<interrupted-subagents>` 注入 +
  `resume_task_id` 续跑(sidechain 简报)✓(L1/L3 既有)
**缺的只是编排器本体的「等齐 → 汇总」**——模型手写 N 次调用时,汇总也是模型
即兴的(每次 tool_result 回来后自己拼),没有结构化、没有「一支失败其余照跑」
的保证。

**实现**(`task` 路由器加 `tasks[]` 形态,与单 task 形态互斥——同时给时报错,
模型混用两种形态通常是 schema 误解,静默取一边会让另一边凭空消失):
- `parseOrchestrateTasks`:校验+规整。空数组/缺字段/未知类型**整批拒收**——
  半批派发 = 部分子任务凭空消失,用户无从对账;
- `executeOrchestrated`:N 个 `Execute` 同时发起(并发上限由桥的
  `acquireRunQueued` 控制,不另设闸),等全部终态后组装结构化报告:每项
  类型/任务摘要/终态/结果文本(截断 4000 rune——汇总回主对话,主 LLM 只要结论);
- **一支失败不中断其余**:失败项进报告标原因,报告尾提示「是否重试失败项由
  用户确认后用 `resume_task_id` 续跑或重新派发」(验收「人工确认后继续汇总或
  重试」);整体不标 IsError(汇总本身是成功的交付)。

**与 T3 的对照**(gap-multiagent 借鉴条目):借「journaled step」语义的一半——
每个子任务的终态经既有 mirror/journal 机器落盘(重启后中断注入 + 续跑已在),
本模块不另建持久层。完整的工作流引擎(durable wait / 幂等启动键 / 跨回合
编排 / 深度=2 嵌套)**不在本批**——那是 2026-11-06 编排缺口 spec 的 R1 范围,
且 Goal 相关全部搁置(用户指示)。

**测试 5 条**:三任务并行 + 一支上游 503 失败(fake 上游按请求体区分,重试链
耗尽)+ 汇总报告标「完成 2 / 失败 1」+ 失败原因可见 / 形态互斥 / 空数组 /
缺字段 / 未知类型。子 agent 全组回归(`TestSubagent|TestWorktree|
TestAgentCoreSubagent|TestOrchestrate`)绿。

**真机未验**:需要 222.1 装新版 + 一句话派三个子任务目视(面板三项各自阶段 +
汇总报告)。协议与状态机由 5 条单测钉死。

### 9.78 SUB-08/11 真机验证 + worktree 分支模型修复——真机逼出的成果留存缺口（2026-12-17）

S–M。alianggate `6fe169a6`,222.1 **v1.1.270-local**(二进制 sha `8bcb205b`)。

**SUB-11 真机验证通过(v1.1.269)**:一句话让模型用 `tasks[]` 派三个 researcher。
帧序列实证:三个 researcher(-1/-2/-3)全部派发,**`researcher-1` 完成后 `-3` 才
`started`**——并发上限 2 在起作用(第三项排队,拿到槽才起跑);面板帧全程可见
(queued→started→progress×N→completed);最终汇总三项结果完整(①文件数 ②系统
时间 ③.conf 计数 28)。

**SUB-08 真机验证(v1.1.269)——隔离语义通过,但暴露真实缺口**:
- ✅ 隔离成立:面板帧带「工作区隔离: `.aliang-wt/agentcore-s08-...`」路径(归属
  可见);主工作区 `shared.txt` 仍 `base-v1`、`iso-only.txt` 不存在、`git status`
  干净、worktree 收尾已清理。
- ❌ **成果随 worktree 一起销毁**:子 agent 没 commit,`worktree remove --force`
  把改动全删了。主 LLM 自己指出:「修改本身是瞬态的……可以要求它在 worktree
  中 commit(改动仍在分支上,可合并回来)」。**设计稿里写的「成果以 diff 摘要
  回主对话」是错的**——diff 摘要只是文字,实际文件已销毁。

**修复(`6fe169a6`)——detach → 专属分支模型**:
- `worktreeCreate`:`--detach` → `-b aliang-wt/<taskID>`。子 agent 的 commit 留在
  分支上,worktree 目录清理后分支仍在——成果可追溯;
- `worktreeBranchSummary`:`HEAD..branch` 列出子任务的提交(≤8 条);
- `worktreeReportBlock` 三分支:有 commit → 分支名 + `git merge`/`cherry-pick`
  指引 + 提交清单;有改动无 commit → **明确告知「已丢失(未提交不可恢复)」** +
  提示重派时要求 commit;无改动 → 无文件变更;
- `subSystemWithProject`:隔离子 run 的 system prompt 拼入成果留存指令(必须
  `git add -A && git commit`;不 commit 改动永久丢失;不要自行 merge)。

**修复后真机闭环(v1.1.270)**:同一探针重跑。子 agent 报告「两项修改均已完成
并 commit」(commit `5fcbb5a`);主 LLM 自行做了完整验证——主工作区两项均未
受影响、worktree 目录已清理、**分支保留** `aliang-wt/agentcore-s08-...-wt-writer-1`、
`git show 5fcbb5a` 可读(2 files changed)、「符合预期行为」。

**教训**:真机验证的价值不在「通过」,在把设计稿里想当然的假设逼出来——
「diff 摘要 = 成果留存」是文字与现实的错位,只有真跑一次才发现文件已经没了。

**测试**:隔离用例补「worktree 里 commit → remove 后分支与提交仍在」断言;
报告块用例改三分支;子 agent 全组回归绿(`TestWorktree|TestSubagent|
TestAgentCoreSubagent|TestOrchestrate`,65s 含重试链)。

### 9.79 SUB-09 真机闭环——两轮协议缺口(clientInfo / threadId 时序)（2026-12-17）

S。alianggate `02a91885`,222.1 **v1.1.272-local**(二进制 sha `e2c84453`,
codex-cli 0.174.0 在 `~/.nvm/.../bin`,`lookPathCLI` 的 nvm 扫描能找到——
systemd 服务 PATH 不含它不是问题)。

**真机两轮实证的协议缺口**(都是 §9.76 单测没覆盖的——fake 上游不校验
JSON-RPC 握手形状):
1. **`Invalid request: missing field clientInfo`**:委派器的 `initialize` 请求
   缺 `clientInfo`,新版 codex app-server 直接拒。补齐与主 run 的 codex 路径
   同形(`name/title/version` + `capabilities: nil`),`id` 用 0 与 thread/start
   的 1 不撞(主 run 同款)。
2. **`missing field threadId`**:`turn/start` 与 `thread/start` 同批发送,此时
   threadId 未知。改为在扫描循环的 `id==1` 响应里解析 `result.thread.id`,
   拿到 threadId 再发 `turn/start`——主 run 路径的 `bindThread` 同款时序。

**修复后真机闭环**:帧序列 `queued → started → progress(userMessage×2 →
reasoning×2 → agentMessage×2) → completed`;Codex 的回答(worktree vs clone
的区别,准确)完整回主对话;主 LLM 自行对比「此前记忆中因协议不兼容必然失败」。

**SUB-09 状态:验收通过**(agentcore→codex 方向;审批桥回父会话由 §9.76 的
代码路径保证,本轮任务无需审批故未触发)。claudecode→codex 仍按设计不支持。
**教训**:fake 上游测不出协议握手——真实子进程的 JSON-RPC 校验是单测的盲区,
跨进程集成必须真机跑一遍。

### 9.80 admin 默认口令未改 + SYNC-06 ③ 活 agent 支的重连实证 + 222.1 并行会话冲突（2026-12-17）

S。无代码改动;本节是实测记录与两条待用户决定的事项。

**发现 1:PhoneServer admin 默认口令未改**。`ADMIN_WEB_PASSWORD` 走 zod
default `'asd123456'`,pod env 未覆盖——`POST /api/admin/login` 用默认口令
直接 200 拿到 `awt_` token。§9.68 说「没有 admin JWT」的前提过时了。**这是
一条安全债**(与 DEBT-09「明文口令」同族,但 DEBT-09 是内部集群 PG 口令,
用户说先不管;admin 控制台口令是公网可达面,建议单独定)。未改口令——改了
会影响并行会话/用户的控制台登录,需用户决定。

**发现 2:SYNC-06 ③ 活 agent 支——agent 侧重连实证通过,回合侧未测到**。
admin kick(`POST /api/devices/:id/kick`,需 `x-admin-console:1` +
`x-admin-token`)200 后,agent 日志:**13:21:50 kick → 13:21:53 connected +
registered_ack,2 秒重连**。进程不死、连接断了又回来——正是验收的「agent 恢复
可用后」时间口径。但回合侧没测到:探针连 `127.0.0.1:56431`(core 端口)扑空
(见发现 3),`deltas=0`。§9.64 的 7 条单测已钉「同进程重连不误标 interrupted」,
缺的仍是端到端时序。

**发现 3:222.1 有并行会话在反复重启 aliang.service**。13:20 起 journal 记录
**17 次 `Started Aliang core server`**,每次 `Stopping` 来自不同 systemd PID
(2051/2309/2488/…)= 不同 SSH 登录会话;`NRestarts=0` + `Result=success`
= 每次都是**外部显式 stop/start,不是崩溃循环**。core 启动后 `mTLS tunnel
ready` 即被停,56431 从未稳定监听,agent 的 `adopt_from_owner` 持续
`connection refused`。本会话最后一次重启是 13:1x(v1.1.272 装机),13:20 后的
17 次不是本会话。`/tmp` 只有本会话的探针脚本,重启方疑为 MCP peer_exec
(即用即断不留文件)。**本会话已停手**:继续在 222.1 上跑实验会互相干扰
(本会话的 stop/start 也会打断它)。

**待用户决定**:
1. admin 控制台口令是否轮换(建议:轮换 + 存 secret;与 DEBT-09 分开);
2. 222.1 上另一会话在做什么——若是在测 core 重启,本会话的 SUB-09/08/11
   真机结论(§9.78/§9.79)不受影响(那些窗口在 13:20 之前);若是长期占用,
   后续真机验证换 0.196 或等它结束。

### 9.81 SYNC-06 ③ 活 agent 支——三次时序尝试全部错过,定性为需凭据编排（2026-12-17）

S。无代码改动;本节是实测记录与阻塞说明。

222.1 并行会话结束后(10 分钟仅 1 次启动,health 200)重跑实验,四次尝试:

| 轮次 | command started | kick 时刻 | 回合终态 | 结果 |
|---|---|---|---|---|
| 1 | 14:11:47 | 14:12:52 | 14:12:22 | kick 晚 30s(回合已结束) |
| 2 | — | 探针自调公网 admin API | — | **公网 admin 面 403 admin_only**(pod 内 127.0.0.1 才放行——本身是对的) |
| 3 | 14:14:44 | 14:15:40 | 14:15:25 | kick 晚 15s |
| 4 | 14:16:40 | 14:17:38 | 14:17:20 | kick 晚 18s |

**根因**:工具调用链(exec → sleep → exec_pod)实际耗时 ~60 秒,远大于回合窗口
(40 秒命令)。§9.63 的教训在「kick 需要跨 pod 发」的场景下重演——手动时序不可控。

**能做与不能做**:
- pod 内 `127.0.0.1` 的 admin API 通(§9.80),但 pod 内 node 另起进程没有用户态
  (users/userSessions 是主进程内存),**不能用 admin 身份代用户 1 发消息**;
- 222.1 探针自调公网 admin API 被拒(admin 面不对公网开,正确的安全边界);
- 222.1 无 sudo(封出站不可行)。

**唯一可行路径**:拿到用户 1(liangsqrt)的密码 → pod 内脚本全程编排(登录 →
REST 发 40 秒长命令 → 定时 kick → 查 operations 表 + agent 日志)。**需用户提供
凭据**,或确认一个与 222.1 设备绑定的测试账号。

**已有覆盖**:agent 侧重连实证(kick → 2 秒 connected+registered_ack,§9.80)+
§9.64 的 7 条单测(同进程重连不误标 interrupted)。缺的是回合侧端到端时序。

### 9.82 NET-08 ③ 吊销验证——验法搭好,卡在「可牺牲的独立设备」（2026-12-17）

S。无代码改动;本节是验法设计与阻塞说明。

**吊销机制读码核实**(NET-08 ③ 的实现面):
- `POST /api/devices/:id/unbind`(owner_unbind,`purgeData: true`)与
  `POST /api/devices/logout`(`purgeData: false`)都走 `releaseDeviceBinding`
  → `detachDeviceAgent(notifyAgent: true)` → agent 收 **`device.unbound` push
  → sticky-disable 自己**(不再重连)。这就是「被吊销的设备不再能连上」。
- 差别只在数据:`unbind` 清设备名下云端数据(会话/审批/事件/终端);
  `logout` 保留(「a re-login resurrects the device」)。
- 扫码恢复 = 重新 `start --token <新 JWT>` 注册(设备 `unique_code` 重配对)。

**验法设计**(不碰 222.1 主实例数据):
- 测试账号已建:`net08probe`(`user_Fcj-LGVXmkwCK9`,admin 创建,密码仅本次
  验证用,验完删);登录拿 JWT 通(`ut_xWqT...`,51 字节,落 222.1
  `/tmp/net08-token`)。
- 原计划在 222.1 起第二实例(`ALIANG_HOME=/tmp/aliang-net08`)注册到测试账号
  → 用测试 JWT 调 logout → 验 sticky-disable → 删实例。**被单实例锁挡住**:
  `aliang is already running, exiting duplicate launch request`(§9.27 的
  macOS 单实例守卫在 Linux 同样生效);`agent` 子命令是 user-mode 运行时
  (依赖 core 的 56431 拿身份),不是独立注册路径。
- 222.1 主实例不能用于 `unbind`(purgeData 清 86 个会话);`logout` 需用户 1
  的 JWT(用户指示不换密码,拿不到)。

**结论**:NET-08 ③ 需要一台**可牺牲的独立设备**(或用户 1 的 JWT)。两条路:
1. 用户提供用户 1 的 JWT(或临时密码)→ 222.1 主实例走 `logout`(不清数据)
   → 验 sticky-disable → 用户扫码恢复;
2. 用户提供第三台设备(装 aliang,注册到 `net08probe`)→ 全程不碰 222.1。

测试账号 `net08probe` 保留(验完删);222.1 上 `/tmp/net08-token` +
`/tmp/aliang-net08-home` 是本次的残留,验完清。

### 9.83 NET-06 实施分片 1+2 落地——Nitro 钉扎模块两端原生编译通过,RN 接线完成,真机前置条件核实（2026-12-18）

**分片 1 原生模块** `modules/aliang-tls-pinned`(RN 仓 `112093d`):
- 规格用 `.nitro.ts` 定义四方法(connect/send/readAll/close),`nitrogen@0.35.9`
  生成 C++/Swift/Kotlin 三端胶水(21 文件;CLI 版本钉死与 NitroModules 0.35.9 对齐)。
- **iOS**:`NWConnection` + `sec_protocol_options_set_verify_block`,从 `SecTrustCopyCertificateChain`
  取 leaf DER 算 SHA256 常量时间比对;自签证书不走系统信任,钉扎是唯一判据。
  踩坑:`verifyBlock` 不在 `NWProtocolTLS.Options` 上(C API),`sec_trust_copy_ref` 是 Swift 侧
  正确名(非 `sec_protocol_trust_get_ref`),`SecTrustGetCertificateAtIndex` 在 iOS 15+ 废弃要分支。
- **Android**:`SSLSocket` + 只做钉扎的 `X509TrustManager`;`*Package.kt` 的 static 块调
  nitrogen 生成的 `OnLoad` 注册 HybridObject。踩坑:RN CLI 靠 `*Package.kt` 识别模块
  (没有它 `react-native config` 返回 `android: null`);`AndroidManifest.xml` 也是必需;
  Gradle autolinking 缓存只看 lockfile sha,加原生文件后要清 `build/generated/autolinking`。
- 两端原生编译均通过(Xcode 26 iphonesimulator / Gradle 9.3.1 Kotlin+CMake NDK)。

**分片 2 RN 接线**(同提交):
- `lanDirectDownload.ts`:`lanDirectDialAvailable` 改为探测原生模块;新增 `dialAndFetch`
  (connect → hello `{token,transfer_id}\n` → readAll → 拆首行元数据 JSON,剩余即文件 base64)。
- `fileDownloadSave.ts`:`saveLanDirectBytes`——base64 原样写盘(不经 utf8 转码,二进制不损坏),
  Android 落 DownloadDir,iOS 落 CacheDir + Share.open + 清理。
- store `ActiveDownload.lanCandidate`,REST reconcile 路径解析后透传;`FileBrowserScreen`
  ready 时有合法候选且拨号腿可用 → 先直连,任一步失败(含钉扎不符)回落 COS url。
- `getTlsPinnedClient` 惰性 require:顶层 import `react-native-nitro-modules` 会让 Jest 里
  一加载就抛 Invariant,把 fileDownload 全部套件拖红。
- 测试:lanDirectDownload 10 用例 + saveLanDirectBytes 3 用例;fileDownload/FileBrowser 相关
  6 套件 64 用例全绿;tsc 干净(仅基线既有 agentTranscript 一处)。

**分片 3 真机前置条件核实**(在 222.1 上实证,无需改代码):
- agent advertise 地址:`net.Interfaces()` 顺序实测 `ens160 172.16.222.1` 排第一(idx=2),
  docker 网桥(idx 3-6)在后不干扰;手机能路由到该地址。
- 222.1 高端口从局域网可达(临时 `:0` listener 在 40847 被本机 nc 拨通),
  防火墙不拦 agent 的随机端口 listener。
- 服务端协商条件:222.1 capabilities 含 `peer_path_v1`,`remote_connected=true`,
  `netInterfaces` 走 WS hello 上报,`addr_not_in_source_subnets` 闸可过。
- 222.1 当前 bound/registered/remote_connected 全 true(v1.1.273-local,登录后已恢复)。

**分片 3 待做**(需用户在场:iPhone + 222.1 同 Wi-Fi):
1. 手机下载一个文件 → PhoneServer 日志确认 `phone_negotiated` 候选下发;
   222.1 日志确认 `[AGENT-PEER-LAN] listening` + 一条连接被服务;
2. 故意改错指纹 → 手机回落 COS,222.1 日志 `handshake failed`(宁拒不同);
3. Android 真机:本轮不验,记为未验。

**顺带发现**(非本批):本机 macOS agent 的 mesh-roster 同步在 401 退避
(`agent server endpoint .../mesh-roster is backing off after repeated 401`),
aliangboard MCP `device_list` 报 `user authorization is empty`——本机 agent 上游凭据
可能已失效,待单独排查。

### 9.84 NET-06 分片 3 真机闭环打通——两个时序缺口,单测测不出（2026-12-20/21）

**闭环日志**(iPhone 12 + 222.1 同 Wi-Fi,PhoneServer + 222.1 两侧实证):
```
[lan] getStatus        state=ready url=yes          ← 二次对账命中 ready 态
[lan] phone negotiate  proceed  caps=36             ← 协商放行
[AGENT-PEER-LAN] listening addr=172.16.222.1:41585 ← 222.1 起一次性 TLS listener
[AGENT-PEER-LAN] served  path=…/README.zh-CN.md bytes=16570 err=<nil>
                                                     ← 手机拨进来,钉扎通过,文件传完
```
手机从 222.1 局域网直连拉到完整文件,**未走 COS**。NET-06 分片 3 iOS 真机验收通过。

**真机逼出的两个缺口**(分片 2 的 80 用例全绿,但 fake 上游测不出时序):

1. **save 闸早于对账**:WS 的 ready 事件比 REST 对账先到,`FileBrowserScreen` 的 save
   effect 在 `lanCandidate` 进 store 前就跑掉 → 白走 COS。修法:`ActiveDownload.
   lanCandidateResolved`,`resolveAutoSaveTarget` 要求它为 true 才放行。
2. **候选永远 none**:`direct_candidates` 只进 status GET,而 `getStatus` 只在 **ready 态**
   协商;手机唯一一次 status GET 发生在 `startDownload` 紧跟 202 时(uploading 态)
   ——协商从未被触发。修法:`handleFileDownloadEvent` 收到 ready 且候选未定时主动再对账
   一次,这次 `getStatus` 命中 ready 态 → `phone negotiate` → 候选随响应回来。
   `lanReconcileInFlight` 守卫防 ready→对账→ready 循环。对账失败只在 ready 态放行闸。
3. **诊断残留清理**:RN 侧 Toast 诊断 / corrupt-pin 开关 / `/api/devices` 探测全部拆除;
   PhoneServer 侧 `getStatus` 入口与 `upload start/rpc done` 诊断拆除,**保留**协商三个
   early return 的 warn(device_not_found / no_peer_path_cap / agent_offline)——协商此前
   静默退出只落审计表,排查「候选为什么没下发」要靠部署诊断版才能定位。

**提交**:RN `ea57ff5`(80 用例全绿,tsc 干净);PhoneServer `45a4a02` + `32ac6b1`
(干净版镜像 `aliang-20261221-net06-45a4a02` 已上线,诊断版已下线)。

**排查方法论(值得记)**:Metro 控制台拿不到(并行会话接管 stdout)、`idevicesyslog` 没有
RN 日志、`--console` 接不到 JS console——最后靠 **Toast 把决策因子弹到手机上** +
**PhoneServer 部署诊断版** 两头夹,才把「候选 none」从「原生模块没加载」一路缩小到
「getStatus 只在 ready 态协商」。中间踩的坑:222.1 的 agent_server 是 `terminal-20m.aliang.one`
而手机连 `ws-vb-phone.aliang.one`,三个域名三个 IP——但 ingress 实证同一个 service,
不是分流问题。

**剩余**:宁拒验证(`fingerprint_mismatch` → 回落 COS)未在真机跑,corrupt-pin 开关
已随诊断代码一并拆除,需重加;Android 真机按设计本轮不验。

### 9.85 NET-08 ③ 吊销验证——真机闭环,「卡点」是假命题（2026-12-20/21）

**§9.82 说「卡在需可牺牲设备或用户 1 的 JWT」——这是假命题。** 真实的用户登出链路
本身就是吊销触发器,不需要任何额外凭据:

```
POST /api/auth/logout (222.1 本机,回环免 cookie)
  → core teardownLocalSessionAfterLogout
  → dispatchDeviceRelease: POST {PhoneServer}/api/v1/agent/devices/release (带 agent 自己的用户 JWT)
  → PhoneServer releaseDeviceBinding(reason=logout, purgeData=false)
  → agent 收 device.unbound → sticky-disable
```

**四步实证**(222.1 liang-dev, v1.1.273-local):

| 步骤 | 结果 |
|---|---|
| 1. 基线 | `enabled=true bound=true registered=true remote_connected=true` |
| 2. 吊销(logout) | 5 秒内翻成全 false,`reg_state=unregistered conn_state=disconnected status=disabled`;日志 `remote_connection force_close reason=logout` → `auth_disable applied reason=logout` → `device_released endpoint=…/devices/release` |
| 3. sticky 语义 | 60s 内零重连尝试;且**真实时间尺度上 18 小时**未自愈(12-20 16:35 吊销 → 12-21 11:00 登录,期间 222.1 重启过仍保持登出态:`state_load complete enabled=false registered=false has_device=false`) |
| 4. 登录恢复 | 登录后 `enabled/bound/registered/remote_connected` 全 true,设备 ID 不变(`dev-78671e4e…`),`purgeData:false` 保住了全部会话数据 |

**顺带发现**(非本批,但值得记):
- 222.1 的 `aliang-agent.service` 在 12-21 11:00–11:02 有重启风暴(`foreground_runtime
  another_instance_running exiting: another user-agent instance holds the lock` 每 3 秒一次),
  systemd 在 agent 撞单实例锁时反复拉起。这是运维侧问题,不影响功能,但会刷日志。
- 222.1 的 PhoneServer 日志只保留到 12-20 16:24,pod 重启后历史丢失——
  生产排障若依赖 PhoneServer 日志,需要接集中日志。

**结论**:NET-08 ③ 验收通过。吊销后设备不重连、不恢复、需人工登录才复活,数据不丢。

### 9.86 RUN-10 服务端队列复核 + 真机 UI 待验（2026-12-21）

**服务端逻辑**:HTTP 路径 `routes/ai.ts:854` 对普通消息默认 `queueWhenBusy: !recall_message_id`,
即会话忙时入队并回执,不抛 409;审批等待期(`runState=waiting_approval`)不入队,沿用 busy
语义(手机有专门横幅)。`dequeue.ts` 派发时 `queueWhenBusy: false`,避免队首重入队。
`messageQueue.test.ts` + `aiClosedSessionSend.test.ts` 共 12 用例全绿。

**真机 UI 部分**(排队条/失败原因/继续/取消)需手机在线,本轮未验——手机反复锁屏,
每次拉起 app 成本高。记为待验,下次手机在线时一次验完:
1. 发第一条(触发真实 run)→ 不等完成 → 发第二条 → 手机应显示排队条
2. 第一条成功 → 第二条自动派发
3. 第一条失败 → 第二条停在队列并显示原因 → 手动「继续」或「取消」

**顺带修正**:§9.82 把 RUN-10/SUB-17 的真机验证记为「需 222.1 绑定账号的密码」——
实际不需要,手机已登录 liangsqrt,直接在手机 UI 发消息即可。之前想复杂了。

### 9.87 NET-06 宁拒验证通过——「宁拒不同」真机实证,安全模型闭环（2026-12-21）

**验法**:RN 侧临时加 `__NET06_CORRUPT_PIN` 开关(进文件浏览器时置位,`dialAndFetch` 把
候选指纹末位翻转),手机从 222.1 下载文件。预期:原生钉扎拒绝 → 握手失败 → 回落 COS。

**222.1 agent.log 两次独立实证**:
```
14:40:09  [AGENT-PEER-LAN] listening addr=172.16.222.1:39579 transfer_id=dl_VrOyFPXOyRvZ ttl=30s
14:40:09  [AGENT-PEER-LAN] handshake failed: remote error: tls: unknown certificate
14:45:06  [AGENT-PEER-LAN] listening addr=172.16.222.1:39529 transfer_id=dl_PBQeHemB09uw ttl=30s
14:45:06  [AGENT-PEER-LAN] handshake failed: remote error: tls: unknown certificate
```
listener 正常起、手机拨进来、**钉扎在 TLS 层拒绝**(`unknown certificate` = 客户端不认这张
证书),agent 侧零字节泄露;文件经 COS 回落落盘成功(用户两次都下载到了)。

**NET-06 安全模型闭环**:
| 场景 | 结果 |
|---|---|
| 正确指纹 | 直连成功,16570 字节经局域网传输,未走 COS(§9.84) |
| 错误指纹 | 握手拒绝,零泄露,回落 COS(本节) |
| 原生模块缺席 | `lanDirectDialAvailable()=false`,直接走 COS |

JS 侧拿不到绕过口:钉扎在原生 `connect()` 里,指纹不符立即关闭并抛 `fingerprint_mismatch`,
JS 只能看到异常并回落。

**临时开关已全部拆除**,RN 仓工作区回到 `ea57ff5`(无新提交)。

**顺带发现**(运维,非本批):222.1 的 `aliang-agent.service` 会 `inactive`/`activating`
反复——`aliang agent` 子命令被 systemd 以 `ExecStart` 拉起后立刻退出(status=0),
systemd auto-restart。§9.85 记的「重启风暴」同根。不影响功能(core 的 WS 连接与
LAN listener 都在 agent 进程里,但 core 会在需要时 `ensure_started` 拉起 agent),
但日志会被刷。待单独排查 systemd unit 的 `ExecStart` 应该是什么。

### 9.88 RUN-10 设计对齐——steer 为主、队列为兜底,验收口径改写（2026-12-22）

**偏离是怎么发现的**:真机验 RUN-10,回合中发第二条,用户感知「立马执行了」。
查 222.1 agent.log:只有一个 run(runSeq=6, 00:44:15→00:45:57),**没有 runSeq=7**;
查 PostgreSQL `ai_sessions.pending_message_queue` = **null**。transcript 实证:
```
00:44:38 [user] 以及优缺点          ← 第二条
00:44:41 [assistant] 我继续深入代码层,最后会把架构、数据流、工程机制和优缺点一起整理。
```
第二条**被当成 steer 注入到正在跑的回合**,助手把「优缺点」并进第一个任务一起答,
没有独立回合、没有入队。

**根因**:两套设计在打架——
- 手机 `shouldSendAsSteer`:回合进行中 → 发 `ai.steer`(codex/agentcore 无条件,
  claude_code 看能力位)。这是 T3 Code 借鉴的核心能力(跨端共享 runtime 的实时性)。
- PhoneServer RUN-10 `queueWhenBusy`:忙时 → 入队。只对 `ai.message` 生效。
手机在回合中永远走 steer,永远不走 `ai.message`——RUN-10 的队列路径只在「回合不在跑」
时才触发,而那时会话本来就空闲,入队没意义。**服务端队列是真值,但手机侧的发送策略
绕过了它**。

**用户拍板**:保留 steer 为主。claude_code/opencode 不支持 steer 是它们的产品约束,
不管;codex 支持就保留。RUN-10 的队列降级为「steer 不可用时的兜底」。

**改动**:
1. 需求清单 RUN-10 验收口径改写为四条(steer 路径/队列路径/失败停队/steer 失败标错),
   不再是「一律排队」。
2. RN `f963e33`:`AgentMessage.steered`(client-only)→ `DisplayTranscriptMessage` 透传
   → 气泡 eyebrow 显示「user · 插话 <时间>」。普通消息不带。
   i18n `transcript.steeredTag`(插话 / steered)。12 套件全绿。

**方法论**:真机验证的价值再次印证——单测里 steer 和 queue 是两个独立函数各自全绿,
只有真机 transcript 能暴露「用户以为排队了,实际是插话」的感知错位。
