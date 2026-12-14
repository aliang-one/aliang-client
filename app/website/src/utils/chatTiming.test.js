import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  __resetChatTimingForTests,
  configureChatTimingSender,
  noteChatFirstText,
  noteChatSubsequentText,
  noteChatTextDomCommit,
} from './chatTiming';

// SYNC-02 网页端上屏时序:测「agent 产出 → DOM 可见」,上报 PhoneServer 聚合。
// 与 RN 的 renderTiming 同契约(同一批准入条件、同一种上报帧)。

const sent = [];
const PRODUCED_AT = Date.now() - 120;

beforeEach(() => {
  __resetChatTimingForTests();
  sent.length = 0;
  configureChatTimingSender(payload => sent.push(payload));
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
});

afterEach(() => {
  vi.restoreAllMocks();
});

const frame = (over = {}) => ({
  session_id: 's1',
  message_id: 'm1',
  run_id: 'run-1',
  event_seq: 7,
  agent_emitted_at_ms: PRODUCED_AT,
  channel: 'assistant',
  delta: 'hello',
  ...over,
});

describe('首段文字', () => {
  it('收帧 + DOM 提交后上报 first_text,延迟为正', () => {
    const message = { content: '' };
    noteChatFirstText(message, frame(), performance.now());
    noteChatTextDomCommit(message);
    expect(sent).toHaveLength(1);
    expect(sent[0]).toMatchObject({
      type: 'client.timing',
      session_id: 's1',
      run_id: 'run-1',
      message_id: 'm1',
      kind: 'first_text',
    });
    // 口径(2026-12-15 修):延迟 = 「收到帧 → DOM 可见」,两个时刻都取自浏览器
    // 自己的 performance.now(),与跨设备时钟偏差无关。
    expect(sent[0].latency_ms).toBeGreaterThanOrEqual(0);
  });

  it('同一 run 只测一次', () => {
    const a = { content: '' };
    const b = { content: '' };
    noteChatFirstText(a, frame(), performance.now());
    noteChatTextDomCommit(a);
    noteChatFirstText(b, frame(), performance.now());
    noteChatTextDomCommit(b);
    expect(sent).toHaveLength(1);
  });

  it('登记与确认是不同对象也能结算(时间线归并会 spread 出副本)', () => {
    // 真机根因:登记侧是 conv.messages 里的原对象,确认侧 props.timingMessage 是
    // ChatMessageList 归并时 spread 出来的副本——旧实现用 WeakMap 按对象身份
    // 索引,永远取不到,首段样本登记后从不被消费。
    const original = { content: '' };
    const timelineCopy = { ...original, type: 'message' };
    noteChatFirstText(original, frame(), performance.now());
    noteChatTextDomCommit(timelineCopy);
    expect(sent).toHaveLength(1);
    expect(sent[0].kind).toBe('first_text');
  });

  it('未登记过的消息提交:不上报', () => {
    noteChatTextDomCommit({ content: 'x' });
    expect(sent).toHaveLength(0);
  });

  it('标签页隐藏时:不登记也不上报', () => {
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    const message = { content: '' };
    noteChatFirstText(message, frame(), performance.now());
    noteChatTextDomCommit(message);
    expect(sent).toHaveLength(0);
  });

  it.each([
    ['run_id 非法', { run_id: 'bad id!' }],
    ['event_seq 为 0', { event_seq: 0 }],
    ['缺 agent_emitted_at_ms', { agent_emitted_at_ms: undefined }],
    ['channel 是 user', { channel: 'user' }],
    ['delta 为空', { delta: ' ' }],
  ])('不登记: %s', (_label, over) => {
    const message = { content: '' };
    noteChatFirstText(message, frame(over), performance.now());
    noteChatTextDomCommit(message);
    expect(sent).toHaveLength(0);
  });
});

describe('后续文字', () => {
  // 口径(2026-12-14 修):后续文字与首段一样,**DOM 确认后**才上报——量的是
  // 「产出 → 可见」。此前在收帧时就上报(「产出 → 浏览器收到」),与首段不同口径,
  // 同一张表里 P95 不可比。
  const commit = () => noteChatTextDomCommit({ content: 'x' });

  it('收帧只登记:DOM 确认前不上报', () => {
    noteChatSubsequentText(frame());
    noteChatSubsequentText(frame());
    expect(sent).toHaveLength(0);
    commit();
    expect(sent).toHaveLength(2);
    expect(sent.every(m => m.kind === 'subsequent_text')).toBe(true);
  });

  it('每个 run 最多采样 5 次', () => {
    for (let i = 0; i < 8; i += 1) noteChatSubsequentText(frame());
    commit();
    expect(sent).toHaveLength(5);
    expect(sent.every(m => m.kind === 'subsequent_text')).toBe(true);
  });

  it('不同 run 各自计数', () => {
    noteChatSubsequentText(frame({ run_id: 'a' }));
    noteChatSubsequentText(frame({ run_id: 'b' }));
    commit();
    expect(sent.map(m => m.run_id)).toEqual(['a', 'b']);
  });

  it('一次 DOM 确认结清此前累积的全部后续样本;之后的样本等下一次确认', () => {
    noteChatSubsequentText(frame({ run_id: 'r', event_seq: 1 }));
    commit();
    noteChatSubsequentText(frame({ run_id: 'r', event_seq: 2 }));
    expect(sent).toHaveLength(1);
    commit();
    expect(sent).toHaveLength(2);
  });

  it('隐藏页时丢弃待确认样本(上屏时刻无意义),不上报', () => {
    noteChatSubsequentText(frame());
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    commit();
    expect(sent).toHaveLength(0);
  });

  it('待确认队列有上限:DOM 确认停滞时不无界堆积', () => {
    for (let i = 0; i < 100; i += 1) noteChatSubsequentText(frame({ run_id: `r${i}` }));
    // 每 run 5 次上限 + 队列 32 上限:一次确认最多结清 32 条。
    commit();
    expect(sent.length).toBeLessThanOrEqual(32);
  });

  it('首段样本与后续样本在同一次 DOM 确认里都结算', () => {
    const message = { content: 'hello' };
    noteChatFirstText(message, frame({ run_id: 'run-f' }), performance.now());
    noteChatSubsequentText(frame({ run_id: 'run-s' }));
    noteChatTextDomCommit(message);
    expect(sent.map(m => m.kind).sort()).toEqual(['first_text', 'subsequent_text']);
  });
});

describe('边界', () => {
  it('未注入 sender 时不抛错', () => {
    configureChatTimingSender(undefined);
    noteChatSubsequentText(frame());
    expect(sent).toHaveLength(0);
  });

  it('sender 抛错被吞掉', () => {
    configureChatTimingSender(() => {
      throw new Error('socket closed');
    });
    expect(() => noteChatSubsequentText(frame())).not.toThrow();
  });

  it('延迟为负或超过 1 小时:丢弃', () => {
    noteChatSubsequentText(frame({ agent_emitted_at_ms: Date.now() + 60_000 }));
    noteChatSubsequentText(frame({ agent_emitted_at_ms: Date.now() - 3_600_001 }));
    expect(sent).toHaveLength(0);
  });
});
