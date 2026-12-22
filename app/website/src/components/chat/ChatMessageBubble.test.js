import { afterEach, describe, expect, it, vi } from 'vitest';

// 钉死 user 气泡复制链路:此前 copyMessage 用可选链裸探 navigator.clipboard,
// http 局域网直连(56431 无 TLS)下 clipboard 不存在,复制静默无效(与
// ChatMarkdown 已有 execCommand 兜底不同口径)。现统一走 utils/clipboard 的
// copyText 兜底;本文件防回退。
vi.mock('../../i18n', () => ({ useI18n: () => ({ t: (k) => k }) }));

import { createApp, h } from 'vue';
import ChatMessageBubble from './ChatMessageBubble.vue';

const flush = async (rounds = 8) => {
  for (let i = 0; i < rounds; i += 1) await Promise.resolve();
};

const mountedApps = [];

function stubClipboard(value) {
  Object.defineProperty(navigator, 'clipboard', { value, configurable: true });
}

function stubExecCommand(impl) {
  Object.defineProperty(document, 'execCommand', { value: impl, configurable: true });
}

function mountBubble(msg) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({ render: () => h(ChatMessageBubble, { msg }) });
  app.mount(el);
  mountedApps.push({ app, el });
  return el;
}

// RUN-05/09:可续跑的中断说明——「继续 / 重新开始」动作;RUN-04:连续 ≥3 次收起
// 动作、显示人工处理提示。run_terminal 只有带 resume(agent_restart 终态帧)才挂动作。
function mountInterrupted(msg) {
  const emitted = [];
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({ render: () => h(ChatMessageBubble, { msg, onResumeInterrupted: (p) => emitted.push(p) }) });
  app.mount(el);
  mountedApps.push({ app, el });
  return { el, emitted };
}

describe('中断说明的续跑动作', () => {
  afterEach(() => {
    while (mountedApps.length) {
      const { app, el } = mountedApps.pop();
      app.unmount();
      el.remove();
    }
  });

  it('run_interrupted 且 <3 次:渲染继续 / 重新开始,点击发出 resume-interrupted', async () => {
    const { el, emitted } = mountInterrupted({
      role: 'assistant', kind: 'system', note: 'run_interrupted', content: 'Agent restarted mid-run',
      interruptCount: 1, status: 'done', ts: 1,
    });
    await flush();
    expect(el.querySelector('[data-testid="chat-run-interrupted-note"]')).not.toBeNull();
    expect(el.querySelector('[data-testid="chat-run-interrupted-manual"]')).toBeNull();
    el.querySelector('[data-testid="chat-run-resume-button"]').click();
    el.querySelector('[data-testid="chat-run-restart-button"]').click();
    await flush();
    expect(emitted).toEqual([{ restart: false }, { restart: true }]);
  });

  it('连续 ≥3 次:不再提供一键续跑,显示人工处理提示', async () => {
    const { el, emitted } = mountInterrupted({
      role: 'assistant', kind: 'system', note: 'run_interrupted', content: 'Agent restarted mid-run (3 consecutive interruptions)',
      interruptCount: 3, status: 'done', ts: 1,
    });
    await flush();
    expect(el.querySelector('[data-testid="chat-run-interrupted-manual"]')).not.toBeNull();
    expect(el.querySelector('[data-testid="chat-run-resume-button"]')).toBeNull();
    expect(el.querySelector('[data-testid="chat-run-restart-button"]')).toBeNull();
    expect(emitted).toEqual([]);
  });

  it('run_terminal 带 resume 挂动作;不带 resume 的普通终态说明不挂', async () => {
    const a = mountInterrupted({ role: 'assistant', kind: 'system', note: 'run_terminal', resume: true, interruptCount: 1, content: 'x', status: 'done', ts: 1 });
    const b = mountInterrupted({ role: 'assistant', kind: 'system', note: 'run_terminal', content: 'y', status: 'done', ts: 1 });
    await flush();
    expect(a.el.querySelector('[data-testid="chat-run-resume-button"]')).not.toBeNull();
    expect(b.el.querySelector('[data-testid="chat-run-resume-button"]')).toBeNull();
    expect(b.el.querySelector('[data-testid="chat-run-interrupted-note"]')).toBeNull();
  });
});

const copyBtn = (el) => el.querySelector('button[aria-label="chat_copyMessage"]');

describe('ChatMessageBubble 复制链路', () => {
  afterEach(() => {
    while (mountedApps.length) {
      const { app, el } = mountedApps.pop();
      app.unmount();
      el.remove();
    }
    try { delete navigator.clipboard; } catch (_) { /* 已不存在 */ }
    try { delete document.execCommand; } catch (_) { /* 已不存在 */ }
  });

  it('回归:http 场景(navigator.clipboard=undefined)点复制走 execCommand 兜底,不再静默无效', async () => {
    stubClipboard(undefined);
    const execCommand = vi.fn(() => true);
    stubExecCommand(execCommand);
    const el = mountBubble({ role: 'user', content: 'bubble text', ts: '2026-11-16T00:00:00Z' });
    const btn = copyBtn(el);
    expect(btn).toBeTruthy();
    btn.click();
    await flush();
    expect(execCommand).toHaveBeenCalledWith('copy');
  });

  it('安全上下文:clipboard.writeText 存在时走 API', async () => {
    const writeText = vi.fn().mockResolvedValue();
    stubClipboard({ writeText });
    const el = mountBubble({ role: 'user', content: 'bubble text', ts: '2026-11-16T00:00:00Z' });
    copyBtn(el).click();
    await flush();
    expect(writeText).toHaveBeenCalledWith('bubble text');
  });

  it('空文本不动作(不写剪贴板不触发兜底)', async () => {
    stubClipboard(undefined);
    const execCommand = vi.fn(() => true);
    stubExecCommand(execCommand);
    const el = mountBubble({ role: 'user', content: '', ts: '2026-11-16T00:00:00Z' });
    copyBtn(el).click();
    await flush();
    expect(execCommand).not.toHaveBeenCalled();
  });

  it('直接显示回合失败原因，并保持上游文本为纯文本', () => {
    const content = '404 model_not_found\n<example>不支持该模型</example>';
    const el = mountBubble({ role: 'assistant', kind: 'system', note: 'turn_failed', content });
    const note = el.querySelector('[data-testid="chat-turn-failed-note"]');
    expect(note.getAttribute('role')).toBe('status');
    expect(note.textContent).toBe(content);
    expect(note.querySelector('example')).toBeNull();
  });
});
