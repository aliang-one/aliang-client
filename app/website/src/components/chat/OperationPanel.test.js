// 任务活动抽屉组件测试(spec 2026-12-04-operation-panel-filter §①③④):
// chip 一行制过滤器(前缀 span + 透明 select,aria-label 语义)、「本会话」
// 可关闭 chip(纯本地状态清空,不上抛)、ETA 进位文案(operationDurationLabel)、
// 选中残留清理(筛选隐藏后清 selectedId,清除筛选不复活)、子agent入口上抛。
// 直接 mount 组件,事件经 onXxx 捕获,文案断言走 en(jsdom navigator.language
// 默认 en-US)。⚠️ jsdom 未实现 <dialog> 的 showModal/close,onMounted/
// onBeforeUnmount 会真调它们——不 stub 必抛 TypeError。
import { beforeAll, describe, it, expect, vi } from 'vitest';
import { createApp, h, nextTick, ref } from 'vue';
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

const rows = el => [...el.querySelectorAll('[data-testid="chat-operation-item"]')];
const row = (el, title) => rows(el).find(node => node.textContent.includes(title));
const selectByLabel = (el, label) => el.querySelector(`select[aria-label="${label}"]`);

describe('OperationPanel chip 过滤器行', () => {
  it('单设备:状态/类型两个 chip select,设备 chip 不渲染;首选项文案 All', () => {
    return mountPanel({ operations: [task] }).then(({ el }) => {
      expect(selectByLabel(el, 'Status')).toBeTruthy();
      expect(selectByLabel(el, 'Task type')).toBeTruthy();
      expect(selectByLabel(el, 'Device')).toBeNull();
      expect(selectByLabel(el, 'Status').querySelector('option[value="all"]').textContent).toBe('All');
      expect(selectByLabel(el, 'Task type').querySelector('option[value=""]').textContent).toBe('All');
    });
  });

  it('双设备数据:设备 chip 出现', () => {
    return mountPanel({ operations: [task, task2] }).then(({ el }) => {
      expect(selectByLabel(el, 'Device')).toBeTruthy();
      expect(selectByLabel(el, 'Device').querySelector('option[value="dev_b"]').textContent).toBe('0.196');
    });
  });

  it('本会话 chip:仅 sessionId 非空渲染;点关闭过滤解除列表恢复全量,纯本地状态不上抛', async () => {
    const inSession = { ...task, session_id: 's1' };
    const { el, events } = await mountPanel({ operations: [inSession, task2], initialSessionId: 's1' });
    // session 过滤生效:两行数据只剩本会话行
    expect(rows(el).length).toBe(1);
    const chip = el.querySelector('[data-testid="chat-operation-session-chip"]');
    expect(chip).toBeTruthy();
    expect(chip.textContent).toContain('This session');
    const clear = chip.querySelector('button[aria-label="Clear session filter"]');
    expect(clear).toBeTruthy();
    clear.click();
    await nextTick();
    expect(el.querySelector('[data-testid="chat-operation-session-chip"]')).toBeNull();
    expect(rows(el).length).toBe(2); // 过滤解除,列表恢复全量
    expect(events).toEqual([]); // 纯本地状态,不上抛任何事件
  });

  it('无 sessionId:不渲染本会话 chip', async () => {
    const { el } = await mountPanel({ operations: [task] });
    expect(el.querySelector('[data-testid="chat-operation-session-chip"]')).toBeNull();
  });

  it('子agent入口:initialSource=subagent 时渲染,点击上抛 open-subagents', async () => {
    const { el, events } = await mountPanel({ initialSessionId: 's1', initialSource: 'subagent' });
    const entry = [...el.querySelectorAll('button')].find(node => node.textContent.trim() === 'View details');
    expect(entry).toBeTruthy();
    entry.click();
    await nextTick();
    expect(events).toEqual(['open-subagents']);
  });
});

describe('OperationPanel 详情与选中态', () => {
  it('ETA 用进位时长:3661s → "About 1 hr 1 min remaining"', async () => {
    const { el } = await mountPanel({ operations: [task] });
    row(el, 'Build assets').click();
    await nextTick();
    expect(el.textContent).toContain('About 1 hr 1 min remaining');
  });

  it('选中残留清理:行被筛选隐藏后详情卸载,筛选复原不复活旧选中', async () => {
    const { el } = await mountPanel({ operations: [task, task2] });
    const buildRow = row(el, 'Build assets');
    buildRow.click();
    await nextTick();
    expect(buildRow.getAttribute('aria-pressed')).toBe('true');

    const statusSelect = selectByLabel(el, 'Status');
    statusSelect.value = 'finished';
    statusSelect.dispatchEvent(new Event('change'));
    await nextTick();
    // running 行被筛掉:详情卸载(占位文案),无行呈现选中
    expect(row(el, 'Build assets')).toBeUndefined();
    expect(el.textContent).toContain('Select a task to view its details.');

    statusSelect.value = 'all';
    statusSelect.dispatchEvent(new Event('change'));
    await nextTick();
    expect(row(el, 'Build assets').getAttribute('aria-pressed')).toBe('false');
  });
});

describe('OperationPanel 对抗批 P0 回归', () => {
  // render 闭包读 ref → createApp 的渲染 effect 追踪依赖,快照替换(换数组)
  // 即触发子组件 props 更新——驱动 watch(devices) 残留清理。
  async function mountReactiveOps(initialOps) {
    const ops = ref(initialOps);
    const el = document.createElement('div');
    const app = createApp({
      render: () => h(OperationPanel, {
        operations: ops.value, connected: true, syncedAt: '', canOpenSession: () => false,
        onClose: () => {}, onOpenSession: () => {}, onOpenSubagents: () => {},
      }),
    });
    app.mount(el);
    await nextTick();
    return { el, setOps: async next => { ops.value = next; await nextTick(); } };
  }

  it('设备筛选交互:v-model 生效,选 dev_b 只剩其行', async () => {
    const { el } = await mountPanel({ operations: [task, task2] });
    const deviceSelect = selectByLabel(el, 'Device');
    deviceSelect.value = 'dev_b';
    deviceSelect.dispatchEvent(new Event('change'));
    await nextTick();
    expect(rows(el).length).toBe(1);
    expect(row(el, 'Upload logs')).toBeTruthy();
    expect(row(el, 'Build assets')).toBeUndefined();
  });

  it('设备筛选残留清理:选中设备的行被快照删光后 device 自动清空,列表不死胡同', async () => {
    const { el, setOps } = await mountReactiveOps([task, task2]);
    const deviceSelect = selectByLabel(el, 'Device');
    deviceSelect.value = 'dev_a';
    deviceSelect.dispatchEvent(new Event('change'));
    await nextTick();
    expect(rows(el).length).toBe(1); // 只剩 Build assets(dev_a)

    // 快照替换:dev_a 行被删光,设备集只剩 dev_b → 下拉卸载(min-h-9 chip v-if)
    await setOps([task2]);
    // 修复前:device='dev_a' 残留继续过滤 → 恒空列表且无控件可清(死胡同)
    expect(rows(el).length).toBe(1);
    expect(row(el, 'Upload logs')).toBeTruthy();
    expect(selectByLabel(el, 'Device')).toBeNull(); // 设备 chip 已卸载
  });
});
