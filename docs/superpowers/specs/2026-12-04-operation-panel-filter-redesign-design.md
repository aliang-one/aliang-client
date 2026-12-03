# 任务活动侧滑抽屉：过滤器排版 A1 + 帧处理/时长修复批 — 设计文档（r2，按 spec 评审修订）

日期：2026-12-04（r3 同日）
仓库：alianggate（本仓）；涉及文件均为 `app/website/` 前端，不触 Go。
评审：spec-document-reviewer 两轮，r1 的 1 major + 8 minor 与 r2 的 5 minor 全部采纳修订（修订处标 ▸r2/▸r3）。

## 背景

用户反馈「任务活动」右侧侧滑抽屉（`OperationPanel.vue`）排版简陋：过滤器区四个控件竖排（蓝色「全部任务」链接 + 状态/类型/设备三个原生 select），且第一个下拉的默认选项文字也叫「全部任务」，与上方链接字面撞车。经浏览器可视化对比，用户选定 **方案 A1（chip 一行制）**。

同时用户怀疑实现有问题。排查坐实两个、排除两个（详见附录）。

## 现状问题清单

1. 过滤器区四个控件竖排占 ~190px（44px 触达高 × 4 + 间距），任务列表被压低；
2. 「全部任务」链接（仅 sessionId 非空时出现）与状态下拉默认选项「全部任务」字面撞车；
3. `useOperationActivity.js` SSE 每帧（15s 全量快照）无条件重建 Map + 替换响应式引用，即使零变化也触发全列表重渲染；逐条 `mergeOperation` 各建一个单条 Map，400 条账本每帧 400 次分配；
4. ▸r2 `OperationPanel.vue` 的 `durationLabel`（162-165 行）用 `Intl.NumberFormat` unit 样式且只在秒/分钟间切换：3661 秒显示「62 分钟」永不进位小时；ETA 超长（≥ ~60000s）才出现「3,661 分钟」式分组数字。zh 环境 `Intl` 还输出带空格的「1 分钟」。修法方向不变：自写进位纯函数；
5. `deviceLabel` 每行渲染线性扫描全列表（O(n²) 渲染）；
6. ▸r3 选中行被筛选隐藏后：右侧详情 section 正确卸载（`selected` 由 `visible` 派生，为 undefined 时渲染占位文案），列表在此期间无任何行呈现选中态（行根本不渲染）——真正的残留是 `selectedId` 保留陈旧 id，且**清除筛选后旧选中静默复活**。本批修复后清除筛选不再恢复旧选中（有意的行为变化，e2e/组件测试按新语义断言）。

## 设计

### ① 过滤器区重排（OperationPanel.vue 模板）

结构（过滤器块在 md:w-60 窄栏内，chip 用 `flex flex-wrap gap-1.5` 换行排布，桌面窄栏约两行、移动端一至两行，总高约 80-96px，较现状省约一半）：

- 每个 chip = 一个胶囊容器（`min-h-9 rounded-full border bg-slate-100 dark:bg-slate-800 px-2.5`）内含：`text-xs text-slate-500` 前缀 span（复用现有键：状态=`operation_statusFilter`、类型=`operation_typeFilter`、设备=`operation_deviceFilter`，**不新增前缀键** ▸r2）+ 无边框透明 select（`text-sm`，带 ▾ 原生箭头，保留各 select 现有 `aria-label`）。
- 三个 select 的默认选项统一换用新键 `operation_allShort`（zh「全部」/ en "All"）——▸r2 避免旧 `operation_all`「全部任务」在下拉里出现；动态选项（类型/设备）文案不变。
- ▸r3 键删除清单：`operation_all`（链接已删 + 状态首选项已换）、`operation_allTypes`/`operation_allDevices`（默认选项换 `operation_allShort` 后无引用，唯一消费点在 OperationPanel.vue:35/:39，全仓 grep 确认无其他引用）三个键从 zh.js/en.js 删除。
- 「全部任务」独立链接按钮删除，改为行内可关闭 chip：胶囊内 `text-xs` 文字 span「本会话」（新键 `operation_sessionChip`：zh「本会话」/ en "This session"）+ 独立图标按钮 ×（`material-symbols-outlined close`，`aria-hidden` 图标，按钮 `aria-label` 用新键 `operation_clearSessionFilter`：zh「清除会话筛选」/ en "Clear session filter"）——▸r2 可读文字与可操作按钮分离，读屏用户两个信息都拿得到。仅 `sessionId` 非空时渲染；点击为纯本地状态（`sessionId=''; source=''`），**不上抛 emit** ▸r2。
- 「查看子agent」入口保留：仅 `sessionId && source==='subagent'` 时渲染，放 chip 行下方独立一行，文案键不变（现有 `chat_subagentEntryView` ▸r2）。
- 样式全部走既有 Tailwind 工具类与 `primary` token，暗色同步适配。

### ② SSE 帧处理批量化（useOperationActivity.js + utils/operationActivity.js）

▸r2 契约修正：现状 onmessage 是**快照整表替换**（新 Map 只含快照行，不在快照里的存量行被删除——服务端 7 天 prune 与 400 条截断由此传导到客户端）。批量化不得改变该语义。

新增导出纯函数 `mergeOperationSnapshot(state, rawOperations)`：

- `rawOperations` 非数组 → 原样返回 `state`；`state` 非 Map → 以空账为基（永不返回非 Map）。
- 逐条走既有 `mergeOperation`（整帧校验 / revision 单调 / 终态钉死三条不变量原样复用）；**同一快照内重复 `operation_id` 按累积 Map 单调合并**（第二条与前一条比较，帧内单调，较现状「各与旧账比较」的杂凑行为更严格；服务端今日不会发重复行，此为契约卫生 ▸r2）。
- 产出候选 Map 只含快照行（不在快照中的存量行删除，同现状）。
- **零变化短路**：候选与 `state` 尺寸相同且逐键引用相同 → 返回 `state` 原引用（零响应式触发；空快照 + 空账 → 原引用；空快照 + 非空账 → 新空 Map，列表清空同现状）。
- `mergeOperation` 返回同引用（无更新/拒收帧）时候选行保持旧引用，全帧无实变更即整体短路。

`useOperationActivity.js` 的 `onmessage` 换用该函数；`connected`/`syncedAt` 赋值保留（ref 同值赋值不触发）。▸r3 composable 层的 JSON-parse try/catch 与 `Array.isArray` **早退守卫保留在 onmessage 内**、先于 util 调用（坏帧不触碰 `connected`/`syncedAt`，与现状一致）；util 自身的非数组守卫保留作为直接调用者的防御。文件头注释补记：批量函数继承三条不变量 + 快照替换（删行）语义。

### ③ 时长格式化（utils/operationActivity.js）

新增导出纯函数 `operationDurationLabel(seconds, t)` ▸r2（边界钉死）：

- 非有限或负数 → `null`（调用方隐藏 ETA 行）。
- 先 `Math.ceil` 规整为整数秒（59.5 → 60），再分支：
  - `< 60`：`operation_duration_seconds`（zh「{value} 秒」/ en "{value} sec"）
  - `< 3600`：分钟向上取整 `Math.ceil(s/60)`：`operation_duration_minutes`（zh「{value} 分钟」/ en "{value} min"）
  - `≥ 3600`：小时 `Math.floor(s/3600)`，余分钟 `Math.floor((s%3600)/60)`；余 0 → `operation_duration_hours_exact`（zh「{value} 小时」/ en "{value} hr"），否则 `operation_duration_hours`（zh「{value} 小时 {extra} 分钟」/ en "{value} hr {extra} min"）

`OperationPanel.vue` 的 `durationLabel` 删除，ETA 渲染处（86 行）换用。

### ④ 小修（OperationPanel.vue script）

- `deviceLabel`：`computed` 预计算 `Map<device_id, device_name>`（取列表中首个带名字的行），渲染 O(1)。
- `watchEffect`：`selectedId` 非空但 `selected` 为 undefined 时清 `selectedId`（被筛选隐藏/被快照删掉的行不再假选中；清除筛选不恢复旧选中——有意行为变化，见清单 #6）。

### 不做（明确排除）

- Go 侧 `agent_operations.go` 排序/prune 不动（核实为安全，见附录）；
- SSE 协议（全量快照推法）不动——改动会在服务端仓，收益/风险比不划算；
- 服务端（AliangPhoneServer）零改动。

## 测试

- `src/utils/__tests__/operationActivity.test.js` 补两组：
  - `mergeOperationSnapshot`：非数组入参→原引用；`state=null`→新 Map ▸r2；空快照+空账→原引用；空快照+非空账→新空 Map；全旧行→原引用；单行 revision 升级→新 Map 且旧行引用不变、未变行同引用；终态行被翻活跃拒收且为唯一变更时整体原引用；快照缺行→该行删除 ▸r2；同帧重复 id 单调合并 ▸r2；坏帧跳过不污染。
  - `operationDurationLabel`：45→"45 sec"；90→"2 min"；59.5→"1 min" ▸r2；3661→"1 hr 1 min"；3600→"1 hr"；-1/NaN→null。
- 新建 `src/components/chat/OperationPanel.test.js`（镜像 ChatInfoDrawer.test.js 风格，en 文案断言；**stub `HTMLDialogElement.prototype.showModal/close`**，jsdom 未实现、不 stub 会在 onMounted 抛 TypeError ▸r2）：
  - 过滤器行渲染 chip（combobox 的 accessible name 断言：Status / Task type；多设备数据时 Device 出现）；
  - 传 `initialSessionId` 时渲染 "This session" chip + 清除按钮（aria-label "Clear session filter"），点击后**本地状态清空、列表恢复全量、无 emit 上抛** ▸r2；
  - 无 sessionId 时不渲染 chip；
  - ETA 用 `operationDurationLabel`（eta_seconds=3661 断言 "1 hr 1 min"）；
  - 选中行被筛选隐藏后选中态清除（清除筛选后不复活 ▸r2）；
  - ▸r3 「查看子agent」入口：`initialSessionId` + `initialSource='subagent'` 挂载时渲染（文案键 `chat_subagentEntryView`），点击断言上抛 `open-subagents` 事件。
- e2e `tests/e2e/operation-panel.spec.js`：既有 5 用例不动（不触及过滤器控件）；▸r2 **新增 1 条冒烟**：开抽屉断言 chip select 存在（role=combobox，name=Status/Task type）；▸r3 **单帧快照推两行**（不同 `source_device_id`，快照替换语义下单帧必须含全部行——逐条推会删前一行），断言 Device chip 出现（`v-if="devices.length > 1"` 满足）。~~「从会话进入→chip 清除」e2e~~ **降级为组件测试覆盖**：生产代码传 sessionId 的唯一路径是 ChatPage.openSubagentPanel（需完整 subagent 会话链），e2e stub 无注入机制、为此加生产钩子不值——chip 行为是纯本地状态、子agent入口的上抛由组件测试断言（见上），理由记录在案。

## 附录：疑点核实记录（不修的原因）

1. **Go 镜像字符串排序**（`agent_operations.go sortedLocked`）：手机服务端全部时间戳出自 `infra/clock.ts now()` = `new Date().toISOString()`（恒定 `YYYY-MM-DDTHH:mm:ss.sssZ` 等长格式）；transfer 侧 `casRow`/`touchTransferUploadProgress` 也全部经 `now()`。等长 ISO-8601 UTC 字典序==时序。唯一例外是 Go prune 的 cutoff 用 Go 侧 `time.RFC3339` 秒级格式，对毫秒级精度有 ±1s 窗口——只影响 prune 边界少留/多留 1 秒内的行，无实际影响。
2. **前端不重排**：服务端 `sortedLocked` 决定性排序（未完结优先 → `updated_at` 降序 → `operation_id` 决胜），前端依赖隐式序安全。

## 视觉记录

浏览器可视化对比存档：`.superpowers/brainstorm/46854-1796315695/`（filter-layout.html 四方案、filter-link-treatment.html 两方案）。用户点选：方案 A（chip 一行制）→ A1（本会话 chip 行内）。

▸r2 落地偏差记录（对 mockup 的两点工程化修正）：chip 高度用 `min-h-9`(36px) 而非 mockup 的 32px（尊重本仓 44px 触达惯例的折中）；「类型/设备」默认选项显示「全部」而非 mockup 的「全部类型/全部设备」（前缀已表义，避免「类型：全部类型」冗余）。
