# 任务活动侧滑抽屉：过滤器排版 A1 + 帧处理/时长修复批 — 设计文档

日期：2026-12-04
仓库：alianggate（本仓）；涉及文件均为 `app/website/` 前端，不触 Go。

## 背景

用户反馈「任务活动」右侧侧滑抽屉（`OperationPanel.vue`）排版简陋：过滤器区四个控件竖排（蓝色「全部任务」链接 + 状态/类型/设备三个原生 select），且第一个下拉的默认选项文字也叫「全部任务」，与上方链接字面撞车。经浏览器可视化对比，用户选定 **方案 A1（chip 一行制）**。

同时用户怀疑实现有问题。排查坐实两个、排除两个（详见附录）。

## 现状问题清单

1. 过滤器区四个控件竖排占 ~160px，任务列表被压低；
2. 「全部任务」链接（仅 sessionId 非空时出现）与状态下拉默认选项「全部任务」字面撞车；
3. `useOperationActivity.js` SSE 每帧（15s 全量快照）无条件重建 Map + 替换响应式引用，即使零变化也触发全列表重渲染；逐条 `mergeOperation` 各建一个单条 Map，400 条账本每帧 400 次分配；
4. `OperationPanel.vue` 的 `durationLabel` 用 `Intl.NumberFormat` unit 样式：3661 秒显示「3,661 分钟」（不进位小时），zh 环境输出带空格的「1 分钟」；
5. `deviceLabel` 每行渲染线性扫描全列表（O(n²) 渲染）；
6. 选中任务被筛选条件隐藏后 `selectedId` 残留，右侧详情假性保留。

## 设计

### ① 过滤器区重排（OperationPanel.vue 模板）

- 三个下拉改为一行 chip 式小号下拉（高 32px、圆角胶囊、浅底），带图标前缀文案：`状态：全部` / `类型：全部类型` / `设备：全部设备`（设备下拉仅多设备时渲染，现状不变）。
- 删除独立「全部任务」链接按钮，改为行内可关闭 chip「**本会话 ×**」：仅 `sessionId` 非空时出现，点击同时清 `sessionId` 与 `source`（保持现链接语义：`@click="sessionId=''; source=''"`）。
- 「查看子agent」入口保留，仅 `sessionId && source==='subagent'` 时出现，放过滤器行下方独立一行（现状逻辑不变，仅位置跟随）。
- i18n：新增 `operation_sessionChip`（zh「本会话」/ en "This session"）、`operation_filterStatus`（zh「状态」——复用现有 `operation_statusFilter`，类型/设备同理复用 `operation_typeFilter`/`operation_deviceFilter`，不新增冗余键）；删除不再被引用的按钮键（若无他处引用）。
- aria：chip 下拉保留 `aria-label`（现有 `operation_statusFilter` 等键）；关闭 chip 用 `aria-label`（新键 `operation_clearSessionFilter`，zh「清除会话筛选」/ en "Clear session filter"）。
- 样式全部走既有 Tailwind 工具类与 `primary` token，暗色模式同步适配（chip 底色 `slate-100`/`dark:slate-800`）。

### ② SSE 帧处理批量化（useOperationActivity.js + utils/operationActivity.js）

新增导出纯函数：

```js
// utils/operationActivity.js
export function mergeOperationSnapshot(state, rawOperations) {
  // 逐条走既有 mergeOperation 不变量（revision 单调 / 终态钉死 / 拒收原样），
  // 任一条目无实际变更则不产生新 Map；全部无变更 → 返回原引用 state。
  // 快照语义：只增改、不删（与现状 onmessage 行为一致——现状也从不删行，
  // 过期靠服务端 7 天 prune + 400 条截断，客户端被动跟随）。
}
```

`useOperationActivity.js` 的 `onmessage` 换用该函数：`rows.value = mergeOperationSnapshot(rows.value, snapshot.operations)`。零变化帧不再触发任何响应式更新。

不变量保持文档注释里的三条（整帧校验 / revision 单调 / 终态钉死），批量版不改语义只改分摊方式：变更集复用同一个新 Map 累积，不再逐条新建单条 Map。

### ③ 时长格式化（utils/operationActivity.js）

新增导出纯函数 `operationDurationLabel(seconds, t)`：

- `< 60s` → `t('operation_duration_seconds', { value })`（zh「{value} 秒」/ en "{value} sec"）
- `< 3600s` → 分钟进位：`t('operation_duration_minutes', { value })`（zh「{value} 分钟」/ en "{value} min"），秒数向上取整到分钟
- `≥ 3600s` → 小时 + 余分钟：`t('operation_duration_hours', { value, extra })`（zh「{value} 小时 {extra} 分钟」/ en "{value} hr {extra} min"）；余 0 分钟时 extra 键传 0，文案端展示「X 小时」单段（zh）/ "X hr"（en）——用两个键 `operation_duration_hours` 与 `operation_duration_hours_exact`（zh「{value} 小时」/ en "{value} hr"）
- 非有限/负数输入返回 null（调用方隐藏 ETA 行）

`OperationPanel.vue` 的 `durationLabel` 删除，ETA 渲染处换用 `operationDurationLabel(selected.eta_seconds, t)`。

### ④ 小修（OperationPanel.vue script）

- `deviceLabel`：`computed` 预计算 `Map<device_id, device_name>`（取列表中首个带名字的行），渲染 O(1)。
- `watchEffect`：当 `selected` 为 undefined 且 `selectedId` 非空时清 `selectedId`（被筛选隐藏/被 prune 掉的行不再假选中）。

### 不做（明确排除）

- Go 侧 `agent_operations.go` 排序/prune 不动（核实为安全，见附录）；
- SSE 协议（全量快照推法）不动——改动会在服务端仓，收益/风险比不划算；
- 服务端（AliangPhoneServer）零改动。

## 测试

- `src/utils/__tests__/operationActivity.test.js`：
  - `mergeOperationSnapshot`：空快照返回原引用；全旧行返回原引用；单行 revision 升级返回新 Map 且旧行不变；终态行被翻活跃拒收；快照缺行不删（既有行保留）；坏帧整条跳过不污染。
  - `operationDurationLabel`：45→「45 sec」；90→「2 min」；3661→「1 hr 1 min」；3600→「1 hr」；-1/NaN→null。
- 新建 `src/components/chat/OperationPanel.test.js`（镜像 ChatInfoDrawer.test.js 风格，en 文案断言）：
  - 过滤器行渲染三个 chip 下拉（aria-label 断言）；
  - 传 `initialSessionId` 时渲染「This session」chip，点击后上抛清空（列表恢复全量）；
  - 无 sessionId 时不渲染 chip；
  - ETA 用 `operationDurationLabel`（传 eta_seconds=3661 断言 "1 hr 1 min"）；
  - 选中行被筛选隐藏后选中态清除。
- e2e `tests/e2e/operation-panel.spec.js`：既有 5 用例不改动（选择器不受影响：行选择器走 role/name，过滤器结构变化不影响）；补 1 用例：从会话进入（stub 传 sessionId）→ chip 出现 → 点击 chip → 全量列表恢复。

## 附录：疑点核实记录（不修的原因）

1. **Go 镜像字符串排序**（`agent_operations.go sortedLocked`）：手机服务端全部时间戳出自 `infra/clock.ts now()` = `new Date().toISOString()`（恒定 `YYYY-MM-DDTHH:mm:ss.sssZ` 等长格式）；transfer 侧 `casRow`/`touchTransferUploadProgress` 也全部经 `now()`。等长 ISO-8601 UTC 字典序==时序。唯一例外是 Go prune 的 cutoff 用 Go 侧 `time.RFC3339` 秒级格式，对毫秒级精度有 ±1s 窗口——只影响 prune 边界少留/多留 1 秒内的行，无实际影响。
2. **前端不重排**：服务端 `sortedLocked` 决定性排序（未完结优先 → `updated_at` 降序 → `operation_id` 决胜），前端依赖隐式序安全。

## 视觉记录

浏览器可视化对比存档：`.superpowers/brainstorm/46854-1796315695/`（filter-layout.html 四方案、filter-link-treatment.html 两方案）。用户点选：方案 A（chip 一行制）→ A1（本会话 chip 行内）。
