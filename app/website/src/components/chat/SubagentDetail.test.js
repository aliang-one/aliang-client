// 子agent单条详情（Task 8, spec 2026-11-07-subagent-panel §三）：vitest 组件
// 测试。沿用 SubagentStatusBar.test.js 的 createApp + h 挂载手法；文案经
// useI18n().t 动态取。条目形状 = reducer 条目（详情来源补 result/tools）。
import { beforeEach, describe, it, expect, vi } from 'vitest';
import { createApp, h, nextTick } from 'vue';
import SubagentDetail from './SubagentDetail.vue';
import { useI18n } from '../../i18n';

const { t } = useI18n();

function entry(overrides = {}) {
  return {
    taskId: 'ta_1',
    name: 'Explore',
    description: '搜索改动点',
    phase: 'progress',
    currentStep: '读文件',
    lastTool: 'Read',
    toolUses: 3,
    totalTokens: 1200,
    durationMs: 4200,
    summary: null,
    result: null,
    startedAt: null,
    endedAt: null,
    tools: [
      { tool: 'Bash', summary: 'npm test', isError: false, ts: '' },
      { tool: 'Edit', summary: '写入失败', isError: true, ts: '' },
    ],
    ...overrides,
  };
}

function mount(subagent) {
  const el = document.createElement('div');
  const events = { back: 0, copied: 0 };
  const app = createApp({
    render: () => h(SubagentDetail, {
      subagent,
      onBack: () => { events.back += 1; },
    }),
  });
  app.mount(el);
  return { el, events, app };
}

// 快赢 #9:带控制入口的挂载(controllable + controlSubagent 下传)。
function mountControlled(subagent, control, controllable = true) {
  const el = document.createElement('div');
  const app = createApp({
    render: () => h(SubagentDetail, { subagent, controllable, controlSubagent: control, onBack: () => {} }),
  });
  app.mount(el);
  return { el, app };
}

describe('SubagentDetail', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  // SUB-02:运行中条目带实时文本(≤1s 一帧的尾部)时渲染「正在写」块;终态不渲染。
  it('运行中带实时文本渲染 live 块;终态与无文本不渲染', () => {
    const live = mount(entry({ text: '正在调研第一段结论,接下来核对' }));
    expect(live.el.querySelector('[data-testid="chat-subagent-detail-live"]')?.textContent).toContain('正在调研第一段结论');
    const done = mount(entry({ phase: 'completed', summary: '结论', text: '残留不应显示' }));
    expect(done.el.querySelector('[data-testid="chat-subagent-detail-live"]')).toBeNull();
    const none = mount(entry());
    expect(none.el.querySelector('[data-testid="chat-subagent-detail-live"]')).toBeNull();
  });

  // SUB-19:条目带 turns(详情 API 专供)时渲染可展开的「逐回合内容」,按回合序;
  // 无 turns 不渲染该区。
  it('逐回合内容:有 turns 渲染 N 条(含思考过程折叠);无 turns 不渲染', () => {
    const m = mount(entry({
      phase: 'completed',
      summary: '结论',
      turns: [
        { turn: 1, text: '第一回合正文', thinking: '先想一下', tokens: 120, ts: '' },
        { turn: 2, text: '第二回合正文', thinking: '', tokens: 0, ts: '' },
      ],
    }));
    const section = m.el.querySelector('[data-testid="chat-subagent-detail-turns"]');
    expect(section).not.toBeNull();
    expect(section.querySelectorAll('[data-testid="chat-subagent-detail-turn"]')).toHaveLength(2);
    expect(section.textContent).toContain('第一回合正文');
    expect(section.textContent).toContain('第二回合正文');
    expect(section.textContent).toContain(t('chat_subagentTurnThinking'));
    const none = mount(entry({ phase: 'completed', summary: 'x' }));
    expect(none.el.querySelector('[data-testid="chat-subagent-detail-turns"]')).toBeNull();
  });

  // 快赢 #9 / SUB-03:运行中且可控制时渲染「停止此任务」与追加指令;终态不渲染。
  it('子 agent 单停 / 追加指令:运行中渲染并调用 controlSubagent;终态不渲染', async () => {
    const calls = [];
    const control = vi.fn(async (taskId, action, content) => {
      calls.push({ taskId, action, content });
      return { result: action === 'stop' ? 'stopping' : 'queued', error: '', code: '' };
    });
    const running = mountControlled(entry({ phase: 'progress' }), control);
    expect(running.el.querySelector('[data-testid="chat-subagent-detail-controls"]')).not.toBeNull();
    running.el.querySelector('[data-testid="chat-subagent-stop"]').click();
    await nextTick();
    expect(calls[0]).toEqual({ taskId: 'ta_1', action: 'stop', content: undefined });
    expect(running.el.querySelector('[data-testid="chat-subagent-control-msg"]')?.textContent).toContain(t('chat_subagentStopping'));

    const input = running.el.querySelector('[data-testid="chat-subagent-steer-input"]');
    input.value = '先核对再继续';
    input.dispatchEvent(new Event('input'));
    await nextTick();
    running.el.querySelector('[data-testid="chat-subagent-steer-send"]').click();
    await nextTick();
    expect(calls[1]).toMatchObject({ taskId: 'ta_1', action: 'steer', content: '先核对再继续' });

    const done = mountControlled(entry({ phase: 'completed', summary: 'x' }), control);
    expect(done.el.querySelector('[data-testid="chat-subagent-detail-controls"]')).toBeNull();
    const uncontrollable = mountControlled(entry({ phase: 'progress' }), null, false);
    expect(uncontrollable.el.querySelector('[data-testid="chat-subagent-detail-controls"]')).toBeNull();
    running.app.unmount(); done.app.unmount(); uncontrollable.app.unmount();
  });

  it('状态头：名称/描述/状态徽标/当前步骤/最近工具/工具次数/耗时/token 字段齐全', () => {
    const m = mount(entry());
    expect(m.el.querySelector('[data-testid="chat-subagent-detail-name"]').textContent).toBe('Explore');
    expect(m.el.textContent).toContain('搜索改动点');
    const badge = m.el.querySelector('[data-testid="chat-subagent-detail-status"]');
    expect(badge.textContent).toContain(t('chat_subagentStatusRunning'));
    expect(m.el.querySelector('[data-testid="chat-subagent-detail-step"]').textContent).toContain('读文件');
    expect(m.el.querySelector('[data-testid="chat-subagent-detail-lasttool"]').textContent).toContain('Read');
    expect(m.el.querySelector('[data-testid="chat-subagent-detail-tooluses"]').textContent).toContain('3');
    expect(m.el.querySelector('[data-testid="chat-subagent-detail-duration"]').textContent).toContain('4.2s');
    expect(m.el.querySelector('[data-testid="chat-subagent-detail-tokens"]').textContent).toContain('1,200');
  });

  it('failed 徽标文案与 failed 色调；completed 显示已完成', () => {
    const failed = mount(entry({ phase: 'failed', summary: '上游失联' }));
    const badge = failed.el.querySelector('[data-testid="chat-subagent-detail-status"]');
    expect(badge.textContent).toContain(t('chat_subagentStatusFailed'));
    expect(badge.className).toContain('text-red');
    const done = mount(entry({ phase: 'completed', summary: '全绿' }));
    expect(done.el.querySelector('[data-testid="chat-subagent-detail-status"]').textContent)
      .toContain(t('chat_subagentStatusCompleted'));
  });

  it('工具时间线：条目按序渲染工具名+摘要，is_error 行标红并带独立 testid', () => {
    const m = mount(entry());
    const items = m.el.querySelectorAll('[data-testid="chat-subagent-detail-tool-item"]');
    expect(items).toHaveLength(2);
    expect(items[0].textContent).toContain('Bash');
    expect(items[0].textContent).toContain('npm test');
    expect(items[0].querySelector('[data-testid="chat-subagent-detail-tool-error"]')).toBeNull();
    const errRow = items[1].querySelector('[data-testid="chat-subagent-detail-tool-error"]');
    expect(errRow).toBeTruthy();
    expect(errRow.className).toContain('text-red');
    expect(items[1].textContent).toContain('写入失败');
  });

  it('tools 缺失（WS 实时条目）→ 时间线区显示占位文案', () => {
    const m = mount(entry({ tools: [] }));
    expect(m.el.textContent).toContain(t('chat_subagentNoTools'));
  });

  it('运行中条目：报告区显示占位文案（无 result/summary）', () => {
    const m = mount(entry());
    expect(m.el.textContent).toContain(t('chat_subagentReportPending'));
    expect(m.el.querySelector('[data-testid="chat-subagent-detail-report"]')).toBeNull();
    expect(m.el.querySelector('[data-testid="chat-subagent-detail-copy"]')).toBeNull();
  });

  it('终态条目：result 优先渲染 markdown；缺 result 用 summary 兜底', () => {
    const withResult = mount(entry({ phase: 'completed', result: '## 结论\n**全绿**', summary: '摘要文本' }));
    const report = withResult.el.querySelector('[data-testid="chat-subagent-detail-report"]');
    expect(report.querySelector('h2').textContent).toBe('结论');
    expect(report.querySelector('strong').textContent).toBe('全绿');
    // result 优先，summary 不双份
    expect(withResult.el.textContent).not.toContain('摘要文本');
    const summaryOnly = mount(entry({ phase: 'completed', result: '', summary: '摘要文本' }));
    expect(summaryOnly.el.querySelector('[data-testid="chat-subagent-detail-report"]').textContent)
      .toContain('摘要文本');
  });

  it('复制按钮：写入剪贴板报告全文并给成功反馈（chat_subagentCopied）', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true });
    const m = mount(entry({ phase: 'completed', result: '**结论**\n正文段落', summary: '摘要' }));
    const copy = m.el.querySelector('[data-testid="chat-subagent-detail-copy"]');
    copy.click();
    await Promise.resolve();
    await Promise.resolve();
    await nextTick();
    expect(writeText).toHaveBeenCalledTimes(1);
    expect(writeText.mock.calls[0][0]).toBe('**结论**\n正文段落');
    expect(copy.textContent).toContain(t('chat_subagentCopied'));
  });
});
