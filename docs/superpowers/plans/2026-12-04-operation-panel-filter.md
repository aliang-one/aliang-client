# 任务活动抽屉过滤器 chip 化 + 帧处理/时长修复批 — 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (inline, 本批夜间自主执行) 实现本计划。步骤用 `- [ ]` 跟踪。
> **提交纪律:** 仓库铁律「非用户明示不 commit」——本计划所有 commit 步骤**不执行**,改动留工作区,由用户晨起审阅后明示提交。

**Goal:** 按 r3 spec 重排「任务活动」抽屉过滤器区为 chip 一行制(本会话可关闭 chip),并用批量合并消除 SSE 零变化帧的重渲染、修时长格式化不进位小时、清 selectedId 残留。

**Architecture:** 纯函数层(`utils/operationActivity.js`)新增 `mergeOperationSnapshot`(快照整表替换+零变化短路)与 `operationDurationLabel`(进位时长),全量单测钉住;composable 换用批量函数(保留坏帧早退守卫);`OperationPanel.vue` 模板 chip 化 + script 小修;i18n 增 7 键删 3 键;组件测试新建(带 dialog stub),e2e 补 1 冒烟。

**Tech Stack:** Vue 3 `<script setup>` + Tailwind(既有 min-h-* 尺度)、vitest(jsdom,裸 createApp+h 挂载风格,镜像 ChatInfoDrawer.test.js)、Playwright(chrome channel,复用 chatStub 的 `__operationSource` 钩子)。

**Spec:** `docs/superpowers/specs/2026-12-04-operation-panel-filter-redesign-design.md`(r3,已过两轮评审)

**Worktree:** `.worktrees/operation-panel-filter`(分支 `feat/operation-panel-filter`,基线 301fb211,基线 vitest 135 文件/1634 用例全绿)

---

### Task 1: `mergeOperationSnapshot` 纯函数(TDD)

**Files:**
- Test: `app/website/src/utils/__tests__/operationActivity.test.js`(追加 describe 块)
- Modify: `app/website/src/utils/operationActivity.js`(文件末尾追加 + 头注释补记)

- [x] **Step 1: 写失败测试**(追加到文件末尾,复用既有 `frame`/`seed` 工厂)

```js
describe('mergeOperationSnapshot(快照整表替换 + 零变化短路)', () => {
  it('非数组 operations 原样返回 state(防御直接调用者)', () => {
    const state = seed(frame());
    expect(mergeOperationSnapshot(state, undefined)).toBe(state);
    expect(mergeOperationSnapshot(state, 'junk')).toBe(state);
  });

  it('state 非 Map(null/undefined/脏值)以空账为基,产出新 Map', () => {
    for (const state of [null, undefined, 42]) {
      const out = mergeOperationSnapshot(state, [frame()]);
      expect(out).toBeInstanceOf(Map);
      expect(out.size).toBe(1);
    }
  });

  it('空快照 + 空账 → 原引用;空快照 + 非空账 → 新空 Map(列表清空同现状)', () => {
    const empty = new Map();
    expect(mergeOperationSnapshot(empty, [])).toBe(empty);
    const state = seed(frame());
    const out = mergeOperationSnapshot(state, []);
    expect(out).not.toBe(state);
    expect(out.size).toBe(0);
  });

  it('全旧行(内容不变)→ 原引用,零响应式', () => {
    const state = seed(frame({ revision: 2 }));
    const out = mergeOperationSnapshot(state, [frame({ revision: 2 })]);
    expect(out).toBe(state);
  });

  it('单行 revision 升级 → 新 Map;未变行同引用,原 Map 不动', () => {
    const state = seed(frame({ revision: 1, phase: 'running' }), frame({ operation_id: 'op-2', revision: 1 }));
    const out = mergeOperationSnapshot(state, [frame({ revision: 2, phase: 'waiting' }), frame({ operation_id: 'op-2', revision: 1 })]);
    expect(out).not.toBe(state);
    expect(out.get('op-1')).toMatchObject({ revision: 2, phase: 'waiting' });
    expect(out.get('op-2')).toBe(state.get('op-2'));
    expect(state.get('op-1')).toMatchObject({ revision: 1 });
  });

  it('快照缺行 → 该行删除(快照替换语义,服务端 prune 传导)', () => {
    const state = seed(frame(), frame({ operation_id: 'op-2' }));
    const out = mergeOperationSnapshot(state, [frame()]);
    expect(out.size).toBe(1);
    expect(out.has('op-2')).toBe(false);
  });

  it('终态钉死:快照行翻活跃被拒收,行保持旧引用;为唯一变更时整体原引用', () => {
    const state = seed(frame({ revision: 3, phase: 'completed' }));
    const out = mergeOperationSnapshot(state, [frame({ revision: 4, phase: 'running' })]);
    expect(out).toBe(state);
    expect(out.get('op-1')).toMatchObject({ phase: 'completed', revision: 3 });
  });

  it('同帧重复 operation_id 按累积账单调合并(帧内 revision 递增生效)', () => {
    const state = new Map();
    const out = mergeOperationSnapshot(state, [
      frame({ revision: 1, phase: 'running' }),
      frame({ revision: 2, phase: 'waiting' }),
    ]);
    expect(out.size).toBe(1);
    expect(out.get('op-1')).toMatchObject({ revision: 2, phase: 'waiting' });
  });

  it('同帧重复 id 帧内倒退不生效(revision 不单调拒收)', () => {
    const out = mergeOperationSnapshot(new Map(), [
      frame({ revision: 2, phase: 'running' }),
      frame({ revision: 1, phase: 'queued' }),
    ]);
    expect(out.get('op-1')).toMatchObject({ revision: 2, phase: 'running' });
  });

  it('坏帧跳过:已有行保持,无行不入账,不污染账本', () => {
    const state = seed(frame({ revision: 2 }));
    const out = mergeOperationSnapshot(state, [frame({ revision: 2 }), { operation_id: 'bad' }]);
    expect(out.size).toBe(1);
    expect(out).toBe(state);
  });
});
```

测试顶部 import 行补 `mergeOperationSnapshot, operationDurationLabel`(Task 2 用)。

- [x] **Step 2: 跑测试确认失败**

Run: `cd app/website && npx vitest run src/utils/__tests__/operationActivity.test.js`
Expected: FAIL(mergeOperationSnapshot is not a function / not exported)

- [x] **Step 3: 最小实现**(追加到 `operationActivity.js` 末尾,头注释不变量清单补一行)

```js
// 快照批量归账:与 onmessage 现状同义的快照整表替换——产出账本只含本帧
// 快照行,不在快照中的存量行删除(服务端 7 天 prune/400 截断由此传导);
// 逐条复用 mergeOperation 三不变量,同一快照内重复 operation_id 按累积账
// 单调合并。零变化短路:候选与 state 同尺寸且逐键同引用 → 返回原引用,
// 零响应式触发(15s 心跳全量快照不再打醒全列表)。
export function mergeOperationSnapshot(state, rawOperations) {
  if (!Array.isArray(rawOperations)) return state;
  const base = state instanceof Map ? state : null;
  const next = new Map();
  for (const raw of rawOperations) {
    const id = raw && typeof raw === 'object' && !Array.isArray(raw) ? raw.operation_id : undefined;
    const prev = (typeof id === 'string' && id)
      ? (next.get(id) ?? (base ? base.get(id) : undefined))
      : undefined;
    const merged = mergeOperation(prev ? new Map([[prev.operation_id, prev]]) : new Map(), raw);
    for (const [key, value] of merged) next.set(key, value);
  }
  if (base && next.size === base.size) {
    let identical = true;
    for (const [key, value] of next) {
      if (base.get(key) !== value) { identical = false; break; }
    }
    if (identical) return state;
  }
  return next;
}
```

- [x] **Step 4: 跑测试确认通过**(同 Step 2 命令,Expected: 全绿)

---

### Task 2: `operationDurationLabel` 纯函数(TDD)

**Files:** 同 Task 1 两文件。

- [x] **Step 1: 写失败测试**

```js
describe('operationDurationLabel(秒进位:秒/分/时,非有限负值 null)', () => {
  const t = (key, params = {}) => ({
    operation_duration_seconds: `${params.value} sec`,
    operation_duration_minutes: `${params.value} min`,
    operation_duration_hours: `${params.value} hr ${params.extra} min`,
    operation_duration_hours_exact: `${params.value} hr`,
  }[key] ?? key);

  it('秒档(<60,含小数向上取整;59.5 规整为 60 落分档)', () => {
    expect(operationDurationLabel(45, t)).toBe('45 sec');
    expect(operationDurationLabel(0, t)).toBe('0 sec');
    expect(operationDurationLabel(59.5, t)).toBe('1 min');
  });

  it('分档(<1h,分钟向上取整)', () => {
    expect(operationDurationLabel(90, t)).toBe('2 min');
    expect(operationDurationLabel(3540, t)).toBe('59 min');
  });

  it('时档(≥1h:小时 floor + 余分钟 floor,余 0 走整小时键)', () => {
    expect(operationDurationLabel(3661, t)).toBe('1 hr 1 min');
    expect(operationDurationLabel(3900, t)).toBe('1 hr 5 min');
    expect(operationDurationLabel(3600, t)).toBe('1 hr');
    expect(operationDurationLabel(7200, t)).toBe('2 hr');
  });

  it('非有限/负值 → null(调用方隐藏 ETA 行)', () => {
    expect(operationDurationLabel(-1, t)).toBeNull();
    expect(operationDurationLabel(NaN, t)).toBeNull();
    expect(operationDurationLabel(Infinity, t)).toBeNull();
  });
});
```

- [x] **Step 2: 跑测试确认失败**(同 Task 1 命令)

- [x] **Step 3: 最小实现**

```js
// ETA/时长人话:非有限或负 → null(渲染层隐藏该行);秒先 ceil 规整再分支,
// <60s→秒文案,<1h→分钟向上取整,≥1h→小时 floor + 余分钟 floor(余 0 走
// 整小时键)。接 i18n 模板键,替代 Intl unit 样式(62 分钟不进位小时那族)。
export function operationDurationLabel(seconds, t) {
  if (!Number.isFinite(seconds) || seconds < 0) return null;
  const s = Math.ceil(seconds);
  if (s < 60) return t('operation_duration_seconds', { value: s });
  if (s < 3600) return t('operation_duration_minutes', { value: Math.ceil(s / 60) });
  const hours = Math.floor(s / 3600);
  const extra = Math.floor((s % 3600) / 60);
  return extra === 0
    ? t('operation_duration_hours_exact', { value: hours })
    : t('operation_duration_hours', { value: hours, extra });
}
```

- [x] **Step 4: 跑测试确认通过**

---

### Task 3: composable 换用批量函数

**Files:**
- Modify: `app/website/src/composables/useOperationActivity.js`(全量重写,onmessage 收敛为批量调用;JSON-parse try/catch 与 `Array.isArray` 早退守卫**保留在 composable**,先于 util 调用——坏帧不触碰 connected/syncedAt)

- [x] **Step 1: 改写**(import 换 `mergeOperationSnapshot`,onmessage 循环体 5 行 → 1 行)

```js
source.onmessage = (event) => {
  let snapshot;
  try { snapshot = JSON.parse(event.data); } catch { return; }
  if (!Array.isArray(snapshot?.operations)) return;
  // 快照批量归账:零变化帧返回原引用,不触发任何响应式(spec §②)。
  rows.value = mergeOperationSnapshot(rows.value, snapshot.operations);
  connected.value = snapshot.connected === true;
  syncedAt.value = typeof snapshot.synced_at === 'string' ? snapshot.synced_at : '';
};
```

(`isActiveOperation` 仍被 activeCount 用,import 保留。)

- [x] **Step 2: 验证**: `npx vitest run src/utils/__tests__/operationActivity.test.js` 全绿 + 全量 vitest(此时 OperationPanel 未改,e2e 语义不变)。

---

### Task 4: i18n 键增删

**Files:**
- Modify: `app/website/src/i18n/zh.js`、`app/website/src/i18n/en.js`

- [x] **Step 1: zh.js** — 删 `operation_all`/`operation_allTypes`/`operation_allDevices` 三行;在 `operation_finished` 后插入:

```js
  operation_allShort: "全部",
  operation_sessionChip: "本会话",
  operation_clearSessionFilter: "清除会话筛选",
```

在 `operation_elapsed` 后插入四键:

```js
  operation_duration_seconds: "{value} 秒",
  operation_duration_minutes: "{value} 分钟",
  operation_duration_hours: "{value} 小时 {extra} 分钟",
  operation_duration_hours_exact: "{value} 小时",
```

- [x] **Step 2: en.js** — 同位删除三键,插入:

```js
  operation_allShort: "All",
  operation_sessionChip: "This session",
  operation_clearSessionFilter: "Clear session filter",
```

```js
  operation_duration_seconds: "{value} sec",
  operation_duration_minutes: "{value} min",
  operation_duration_hours: "{value} hr {extra} min",
  operation_duration_hours_exact: "{value} hr",
```

- [x] **Step 3: 全仓 grep 断言无残留引用**:`grep -rn "operation_all'\|operation_allTypes\|operation_allDevices" app/website/src --include='*.vue' --include='*.js' | grep -v i18n` → 空(OperationPanel 的旧引用在 Task 5 一并消除;此步先跑会在 OperationPanel 命中——**故本步在 Task 5 之后复跑**,此处仅加键)。

---

### Task 5: OperationPanel.vue 模板 chip 化 + script 小修

**Files:**
- Modify: `app/website/src/components/chat/OperationPanel.vue`

- [x] **Step 1: 过滤器块替换**(模板 24-42 行区)。结构:chip 容器 `flex flex-wrap gap-1.5`;每个 chip = `<label class="flex min-h-9 items-center gap-1 rounded-full border border-slate-300 bg-slate-100 px-2.5 dark:border-slate-600 dark:bg-slate-800">` 内含 `text-xs text-slate-500 dark:text-slate-400` 前缀 span(键:operation_statusFilter/typeFilter/deviceFilter,不新增键)+ 透明 select(`bg-transparent text-sm`,保留各自 aria-label,首选项 `operation_allShort`);「本会话」chip = `bg-primary/10 text-primary` 胶囊 span(`data-testid="chat-operation-session-chip"`)内文字 span(operation_sessionChip)+ 独立关闭按钮(aria-label=operation_clearSessionFilter,图标 `material-symbols-outlined close` aria-hidden,`@click="sessionId = ''; source = ''"`);「查看详情」入口移到 chip 行下方独立行(`v-if="sessionId && source === 'subagent'"`,`@click="emit('open-subagents')"`);旧「全部任务」链接删除。

- [x] **Step 2: 列表行加 testid**:`data-testid="chat-operation-item"` 加在列表 button 上(e2e role 查询不受影响)。

- [x] **Step 3: script 小修**:
  - import 加 `operationDurationLabel`(换掉本地 `durationLabel`;ETA 经 `selectedEtaLabel` computed——`selected.value?.eta_seconds != null ? operationDurationLabel(eta, t) : null`,模板 `v-if="selectedEtaLabel !== null"`,落实 spec §③「null 时调用方隐藏」契约,plan 评审 minor#4);
  - `deviceLabel` 改预计算 Map:`const deviceNames = computed(() => { const m = new Map(); for (const row of props.operations) { if (row.source_device_id && row.source_device_name && !m.has(row.source_device_id)) m.set(row.source_device_id, row.source_device_name); } return m; });` `const deviceLabel = id => deviceNames.value.get(id) ?? id;`
  - 选中残留清理:`watch(selected, value => { if (!value && selectedId.value) selectedId.value = ''; });`(import 加 `watch`;spec 写 watchEffect,评审判定 watch 行为等价且更精准,留 watch)。

- [x] **Step 4: 复跑 Task 4 Step 3 的 grep 断言**(此时应空)。

---

### Task 6: 组件测试(新建,TDD 补行为断言)

**Files:**
- Create: `app/website/src/components/chat/OperationPanel.test.js`

- [x] **Step 1: 文件骨架**(镜像 ChatInfoDrawer.test.js 风格 + **dialog stub**——jsdom 无 showModal/close,不 stub 会在 onMounted 抛 TypeError):

```js
import { beforeAll, describe, it, expect, vi } from 'vitest';
import { createApp, h, nextTick } from 'vue';
import OperationPanel from './OperationPanel.vue';

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = vi.fn();
  HTMLDialogElement.prototype.close = vi.fn();
});

const ts = '2026-11-25T10:00:00Z';
const task = { operation_id: 'op_1', title: 'Build assets', source_kind: 'ai_progress',
  phase: 'running', revision: 1, updated_at: ts, source_device_id: 'dev_a', source_device_name: 'Mac',
  started_at: ts, eta_seconds: 3661, rate: 2.5 };
const task2 = { operation_id: 'op_2', title: 'Upload logs', source_kind: 'transfer',
  phase: 'completed', revision: 1, updated_at: ts, source_device_id: 'dev_b', source_device_name: '0.196' };

async function mountPanel(props = {}) {
  const events = [];
  const el = document.createElement('div');
  const app = createApp({
    render: () => h(OperationPanel, {
      operations: [], connected: true, syncedAt: '', canOpenSession: () => false,
      initialSessionId: '', initialSource: '',
      ...props,
      onClose: () => events.push('close'),
      onOpenSession: () => events.push('open-session'),
      onOpenSubagents: () => events.push('open-subagents'),
    }),
  });
  app.mount(el);
  await nextTick();
  return { el, events, app };
}

const row = (el, title) => [...el.querySelectorAll('[data-testid="chat-operation-item"]')]
  .find(node => node.textContent.includes(title));
```

- [x] **Step 2: 用例**

1. **chip 渲染**:mount 单设备 `[task]` → `select[aria-label="Status"]` 与 `select[aria-label="Task type"]` 各 1,`select[aria-label="Device"]` 0;状态首选项文本 "All"(`option[value="all"]`)。
2. **双设备出 Device chip**:`[task, task2]` → 3 个 select;任务类型首选项 "All"。
3. **本会话 chip**:`initialSessionId: 's1'` + 两行数据(task 带 `session_id:'s1'`,task2 不带)→ 点击前 `rows(el).length===1`(过滤生效);chip 存在、清除按钮 aria-label "Clear session filter";点击 → chip 消失、`rows(el).length===2`(**列表恢复全量**,plan 评审 minor#3)、`events` 为空(纯本地状态不上抛)。
4. **无 sessionId 无 chip**:默认 mount → session chip 不存在。
5. **ETA 进位**:`[task]` → 点击 "Build assets" 行 → 详情区文本含 "1 hr 1 min"(operation_eta 模板拼出 "About 1 hr 1 min remaining")。
6. **选中残留清理**:`[task, task2]` → 点 "Build assets" 行(aria-pressed=true) → 状态 select 置 'finished'(设 value + dispatchEvent(new Event('change')) + nextTick) → 详情卸载;置回 'all' → 行可见但 aria-pressed='false'(不复活)。
7. **子agent入口**:`initialSessionId:'s1', initialSource:'subagent'` → "View details" 按钮渲染;点击 → `events` 含 'open-subagents'。

- [x] **Step 3: 跑绿**:`npx vitest run src/components/chat/OperationPanel.test.js`

---

### Task 7: e2e 冒烟补用例

**Files:**
- Modify: `app/website/tests/e2e/operation-panel.spec.js`

- [x] **Step 1: 加 pushSnapshot 助手 + 用例**(快照替换语义:Device chip 要出现必须**单帧推两行**,逐条推会删前一行):

```js
async function pushSnapshot(page, operations) {
  await page.evaluate(rows => window.__operationSource.onmessage({
    data: JSON.stringify({ connected: true, operations: rows }),
  }), operations);
}

test('filter chips render and a second device adds the device chip', async ({ page }) => {
  await push(page, { ...task, source_device_id: 'dev_a', source_device_name: 'Mac' });
  await page.getByTestId('chat-operation-entry').last().click();
  const drawer = page.getByTestId('chat-operation-panel');
  await expect(drawer.getByRole('combobox', { name: 'Status' })).toBeVisible();
  await expect(drawer.getByRole('combobox', { name: 'Task type' })).toBeVisible();
  await expect(drawer.getByRole('combobox', { name: 'Device' })).toHaveCount(0);
  await pushSnapshot(page, [
    { ...task, source_device_id: 'dev_a', source_device_name: 'Mac', revision: 2 },
    { operation_id: 'op_2', title: 'Upload logs', source_kind: 'transfer',
      phase: 'completed', revision: 1, updated_at: timestamp,
      source_device_id: 'dev_b', source_device_name: '0.196' },
  ]);
  await expect(drawer.getByRole('combobox', { name: 'Device' })).toBeVisible();
});
```

- [x] **Step 2: 跑 e2e 专项**:`npx playwright test tests/e2e/operation-panel.spec.js`(既有 5 用例 + 新 1 用例全绿;webServer 自动起 vite dev @4174)。

---

### Task 8: 全量验证收口

- [x] **Step 1:** `npx vitest run`(全绿,基线 1634 + 新增约 20 用例)
- [x] **Step 2:** `npm run build`(vite build 绿,含 go:embed 前置产物检查——本批不触 embed,build 绿即可)
- [x] **Step 3:** `npx playwright test tests/e2e/operation-panel.spec.js` 复跑
- [x] **Step 4:** `git status` 清点改动文件;**不 commit**(铁律),晨间战报列清单待用户明示
