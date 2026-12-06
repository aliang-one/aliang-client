// SUB-20:派发消息下方的子 agent 聚合条。摘要由 ChatMessageList 按 msg.id 从
// subagentsByMessage 取出下传;只有 assistant 且 total>0 才渲染,各计数按词分开。
import { afterEach, describe, expect, it, vi } from 'vitest';

vi.mock('../../i18n', () => ({ useI18n: () => ({ t: (k, p) => (p ? `${k}:${JSON.stringify(p)}` : k) }) }));

import { createApp, h } from 'vue';
import ChatMessageBubble from './ChatMessageBubble.vue';

const mountedApps = [];

function mountBubble(props) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({ render: () => h(ChatMessageBubble, props) });
  app.mount(el);
  mountedApps.push({ app, el });
  return el;
}

describe('ChatMessageBubble 子 agent 聚合条', () => {
  afterEach(() => {
    while (mountedApps.length) {
      const { app, el } = mountedApps.pop();
      app.unmount();
      el.remove();
    }
  });

  it('assistant 带摘要 → 渲染「派了 N 个」与各计数;计数为 0 的项不渲染', () => {
    const el = mountBubble({
      msg: { id: 'm1', role: 'assistant', status: 'done', content: '派发中', ts: Date.now() },
      subagentSummary: { total: 3, running: 1, queued: 0, completed: 1, failed: 1, interrupted: 0 },
    });
    const strip = el.querySelector('[data-testid="chat-subagent-dispatch-strip"]');
    expect(strip).toBeTruthy();
    expect(strip.textContent).toContain('chat_subagentDispatched:{"n":3}');
    expect(strip.textContent).toContain('chat_subagentEntryRunning:{"n":1}');
    expect(strip.textContent).toContain('chat_subagentEntryDone:{"n":1}');
    expect(strip.textContent).toContain('chat_subagentEntryFailed:{"n":1}');
    expect(strip.textContent).not.toContain('chat_subagentEntryQueued');
    expect(strip.textContent).not.toContain('chat_subagentEntryInterrupted');
  });

  it('无摘要 / total=0 / user 消息 → 不渲染聚合条', () => {
    const noSummary = mountBubble({
      msg: { id: 'm1', role: 'assistant', status: 'done', content: 'x', ts: Date.now() },
      subagentSummary: null,
    });
    expect(noSummary.querySelector('[data-testid="chat-subagent-dispatch-strip"]')).toBeNull();
    const zero = mountBubble({
      msg: { id: 'm1', role: 'assistant', status: 'done', content: 'x', ts: Date.now() },
      subagentSummary: { total: 0, running: 0, queued: 0, completed: 0, failed: 0, interrupted: 0 },
    });
    expect(zero.querySelector('[data-testid="chat-subagent-dispatch-strip"]')).toBeNull();
    const user = mountBubble({
      msg: { id: 'm1', role: 'user', status: 'done', content: 'x', ts: Date.now() },
      subagentSummary: { total: 2, running: 2, queued: 0, completed: 0, failed: 0, interrupted: 0 },
    });
    expect(user.querySelector('[data-testid="chat-subagent-dispatch-strip"]')).toBeNull();
  });
});
