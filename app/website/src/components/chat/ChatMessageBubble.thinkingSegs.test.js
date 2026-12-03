// thinking 分段渲染(2026-12-03):气泡把 thinkingSegs[{id,text,textStart}]
// 按锚点插进正文对应位置——「思考A→正文1→思考B→正文2」渲染为
// details(思考A) / md(正文1) / details(思考B) / md(正文2) 的 DOM 序,
// 不再全部粘在顶部一块。无分段时退旧布局(单 details + 单 md)。
import { afterEach, describe, expect, it, vi } from 'vitest';

vi.mock('../../i18n', () => ({ useI18n: () => ({ t: (k) => k }) }));

import { createApp, h } from 'vue';
import ChatMessageBubble from './ChatMessageBubble.vue';

const mountedApps = [];

function mountBubble(msg) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({ render: () => h(ChatMessageBubble, { msg }) });
  app.mount(el);
  mountedApps.push({ app, el });
  return el;
}

afterEach(() => {
  while (mountedApps.length) {
    const { app, el } = mountedApps.pop();
    app.unmount();
    el.remove();
  }
});

// 根 div 内的可见块序:details=思考, .chat-md=正文段
function blockSequence(el) {
  const root = el.querySelector('.flex.gap-2\\.5 > div.rounded-2xl');
  return [...root.children]
    .filter((n) => !(n.tagName === 'SPAN' && n.classList.contains('chat-caret')))
    .map((n) => (n.tagName === 'DETAILS' ? 'thinking' : (n.querySelector?.('.chat-md') ? 'text' : 'other')));
}

describe('ChatMessageBubble thinking 分段渲染', () => {
  it('思考→正文→再思考:两段思考按锚点插进正文之间', () => {
    const el = mountBubble({
      role: 'assistant', status: 'running', ts: 1,
      content: '正文一正文二',
      thinking: '想A想B',
      thinkingSegs: [
        { id: 'tb0', text: '想A', textStart: 0 },
        { id: 'tb1', text: '想B', textStart: 3 },
      ],
    });
    expect(blockSequence(el)).toEqual(['thinking', 'text', 'thinking', 'text']);
    const details = el.querySelectorAll('details');
    expect(details[0].textContent).toContain('想A');
    expect(details[1].textContent).toContain('想B');
    const mds = el.querySelectorAll('.chat-md');
    expect(mds[0].textContent.trim()).toBe('正文一');
    expect(mds[1].textContent.trim()).toBe('正文二');
  });

  it('无分段:退旧布局(单 details 在上 + 单 md 在下)', () => {
    const el = mountBubble({
      role: 'assistant', status: 'done', ts: 1,
      content: '回答', thinking: '想法',
    });
    expect(blockSequence(el)).toEqual(['thinking', 'text']);
    expect(el.querySelector('.chat-md').textContent.trim()).toBe('回答');
  });

  it('锚点失序:整组退旧布局,不撕裂正文', () => {
    const el = mountBubble({
      role: 'assistant', status: 'done', ts: 1,
      content: '回答', thinking: '想',
      thinkingSegs: [
        { id: 'tb1', text: '想2', textStart: 0 },
        { id: 'tb0', text: '想1', textStart: 5 },
      ],
    });
    expect(blockSequence(el)).toEqual(['thinking', 'text']);
    expect(el.querySelector('.chat-md').textContent.trim()).toBe('回答');
  });

  it('锚点越界(textStart>正文长):退旧布局', () => {
    const el = mountBubble({
      role: 'assistant', status: 'done', ts: 1,
      content: '回答', thinking: '想',
      thinkingSegs: [{ id: 'tb0', text: '想', textStart: 99 }],
    });
    expect(blockSequence(el)).toEqual(['thinking', 'text']);
  });

  it('思考锚点插进未闭合代码围栏中间:整组退旧布局,围栏不撕裂', () => {
    // content 的 ``` 计数为 1(未闭合),思考锚点落在围栏内部
    const el = mountBubble({
      role: 'assistant', status: 'done', ts: 1,
      content: '```js\nconsole.log(1)', thinking: '想',
      thinkingSegs: [{ id: 'tb1', text: '想', textStart: 8 }],
    });
    expect(blockSequence(el)).toEqual(['thinking', 'text']);
    expect(el.querySelector('.chat-md').textContent.trim()).toContain('console.log(1)');
  });

  it('reactive 流式突变:store 增 seg/长正文,布局原位重算', async () => {
    const { reactive, nextTick } = await import('vue');
    const msg = reactive({
      role: 'assistant', status: 'running', ts: 1,
      content: '答一', thinking: '想A',
      thinkingSegs: [{ id: 'tb0', text: '想A', textStart: 0 }],
    });
    const el = mountBubble(msg);
    // 初始:单段@0 → 旧布局(等价旧形态,保 timing)
    expect(blockSequence(el)).toEqual(['thinking', 'text']);
    // 流式中新思考段追加在正文之后(第二回合 msg_2/tb0)
    msg.thinkingSegs.push({ id: 'tb1', text: '想B', textStart: 2 });
    msg.thinking += '想B';
    await nextTick();
    expect(blockSequence(el)).toEqual(['thinking', 'text', 'thinking']);
    const details = el.querySelectorAll('details');
    expect(details[1].textContent).toContain('想B');
    // 正文继续增长,末段 text 兜住
    msg.content += '答二';
    await nextTick();
    const mds = el.querySelectorAll('.chat-md');
    expect(mds[mds.length - 1].textContent.trim()).toBe('答二');
    expect(blockSequence(el)).toEqual(['thinking', 'text', 'thinking', 'text']);
  });
});
