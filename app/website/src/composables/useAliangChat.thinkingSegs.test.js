// ai.thinking 分段(2026-12-03 用户报症状):同一 run 内「思考→正文→再思考」
// 此前前端把全部 thinking delta 拼进单一 asst.thinking 字符串(item_id/active
// 收口帧全被丢弃),第二段思考在渲染上粘在第一段底部,看起来像旧思考在继续。
// 修复后:ai.thinking 按 item_id 分段落 thinkingSegs[{id,text,textStart}]
// (textStart=该段开始时的正文长度,交错渲染锚点);无 item_id 的路径
// (opencode/旧帧)退化为单段追加(旧行为);active:false 收口帧不产文本。
import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../services/agentApi', () => ({
  getAgentIntegrations: vi.fn(),
  getAgentSessions: vi.fn(),
  getAgentSessionDetail: vi.fn(),
  uploadChatAttachment: vi.fn(),
}));

vi.mock('../stores/auth', () => ({
  useAuthStore: () => ({ isAuthenticated: { value: true } }),
}));

vi.mock('./useDeviceSessions', async (importOriginal) => {
  const actual = await importOriginal();
  let shared = null;
  return {
    ...actual,
    useDeviceSessions: () => {
      if (!shared) shared = actual.useDeviceSessions();
      return shared;
    },
  };
});

import {
  reconcileLocalSnapshotMessages,
  useAliangChat,
} from './useAliangChat';

class FakeWebSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;
  static instances = [];
  constructor(url) {
    this.url = url;
    this.readyState = FakeWebSocket.CONNECTING;
    this.sent = [];
    FakeWebSocket.instances.push(this);
  }
  send(payload) {
    this.sent.push(payload);
  }
  close() {
    this.readyState = FakeWebSocket.CLOSED;
  }
}

async function flushMicrotasks() {
  for (let i = 0; i < 20; i++) await Promise.resolve();
}

function lastSock() {
  return FakeWebSocket.instances.at(-1);
}

function frame(sock, payload) {
  sock.onmessage({ data: JSON.stringify(payload) });
}

// sendAI 在非 OPEN 时静默丢帧——借临时 running 会话 stopRun 建起 socket
// (ensureAISocket 借道,同 auditBatch1/ownSend 夹具),再切回目标会话。
async function openSocket(chat) {
  const bootstrap = {
    id: 'c0', title: '', provider: 'agentcore', model: 'glm-x', aiSessionId: 'sess-0',
    running: true, runActive: true,
    messages: [{ role: 'assistant', content: '', status: 'running', ts: 0 }],
  };
  chat.conversations.value.push(bootstrap);
  chat.activeId.value = 'c0';
  const stopping = chat.stopRun();
  const sock = lastSock();
  sock.readyState = FakeWebSocket.OPEN;
  sock.onopen();
  await flushMicrotasks();
  await stopping;
  return sock;
}

function makeConv(id, sessionId) {
  return {
    id, title: '', provider: 'agentcore', model: 'glm-x', aiSessionId: sessionId,
    running: false, runActive: false,
    messages: [
      { role: 'user', content: '问题', status: 'done', ts: 1, messageId: 'm-u0' },
      { role: 'assistant', content: '旧回答', status: 'done', ts: 2 },
    ],
  };
}

describe('ai.thinking 分段(item_id 驱动)', () => {
  beforeEach(() => {
    localStorage.clear();
    FakeWebSocket.instances.length = 0;
    globalThis.WebSocket = FakeWebSocket;
  });

  it('T1 思考→正文→再思考:第二段落新分段,textStart 锚在已出正文长度', async () => {
    const chat = useAliangChat();
    const conv = makeConv('c1', 'sess-a');
    chat.conversations.value.push(conv);
    const sock = await openSocket(chat);
    chat.activeId.value = 'c1';

    frame(sock, { type: 'ai.run.started', session_id: 'sess-a', message_id: 'u1' });
    frame(sock, { type: 'ai.thinking', session_id: 'sess-a', message_id: 'assistant_u1', item_id: 'tb0', delta: '思考A' });
    frame(sock, { type: 'ai.delta', session_id: 'sess-a', delta: '回答一' });
    // 块收口帧(active:false 无 delta):不得产生/改变分段
    frame(sock, { type: 'ai.thinking', session_id: 'sess-a', message_id: 'assistant_u1', item_id: 'tb0', active: false });
    frame(sock, { type: 'ai.thinking', session_id: 'sess-a', message_id: 'assistant_u1', item_id: 'tb1', delta: '思考B' });
    frame(sock, { type: 'ai.delta', session_id: 'sess-a', delta: '回答二' });
    await flushMicrotasks();

    const bubble = conv.messages[conv.messages.length - 1];
    expect(bubble.role).toBe('assistant');
    expect(bubble.status).toBe('running');
    expect(bubble.content).toBe('回答一回答二');
    // 分段:两段,各自独立;第二段的 textStart 锚在第一段正文之后
    expect(bubble.thinkingSegs).toHaveLength(2);
    expect(bubble.thinkingSegs[0]).toMatchObject({ id: '1|assistant_u1|tb0', text: '思考A', textStart: 0 });
    expect(bubble.thinkingSegs[1]).toMatchObject({ id: '1|assistant_u1|tb1', text: '思考B', textStart: 3 });
    // 旧字段保持拼接(错误处理 truthiness / 旧渲染兼容)
    expect(bubble.thinking).toBe('思考A思考B');
  });

  it('T1b 跨内核回合同块号(每回合 message_id 归零 tb0):两段独立不并段', async () => {
    // 服务端契约(agent_ai_stream_text_test.go:238):item_id 是「每条 assistant
    // message 内的块号」,块号每回合归零——区分靠 message_id(msg_1/tb0 与
    // msg_2/tb0 是两个不同事件)。这正是用户报症状的主形态:run 内工具环后
    // 模型再思考,ai.run.started 不会再发(turnSeq 不变),只有 message_id 变。
    const chat = useAliangChat();
    const conv = makeConv('c1b', 'sess-c');
    chat.conversations.value.push(conv);
    const sock = await openSocket(chat);
    chat.activeId.value = 'c1b';

    frame(sock, { type: 'ai.run.started', session_id: 'sess-c', message_id: 'u3' });
    // 内核回合 1:思考 tb0 → 正文
    frame(sock, { type: 'ai.thinking', session_id: 'sess-c', message_id: 'msg_1', item_id: 'tb0', delta: '想一轮' });
    frame(sock, { type: 'ai.delta', session_id: 'sess-c', delta: '答一轮' });
    // 工具环后内核回合 2:块号归零,又是 tb0,message_id 换新
    frame(sock, { type: 'ai.thinking', session_id: 'sess-c', message_id: 'msg_2', item_id: 'tb0', delta: '想二轮' });
    frame(sock, { type: 'ai.delta', session_id: 'sess-c', delta: '答二轮' });
    await flushMicrotasks();

    const bubble = conv.messages[conv.messages.length - 1];
    expect(bubble.content).toBe('答一轮答二轮');
    expect(bubble.thinkingSegs).toHaveLength(2);
    expect(bubble.thinkingSegs[0]).toMatchObject({ id: '1|msg_1|tb0', text: '想一轮', textStart: 0 });
    expect(bubble.thinkingSegs[1]).toMatchObject({ id: '1|msg_2|tb0', text: '想二轮', textStart: 3 });
  });

  it('T2 无 item_id 的帧(opencode/旧路径)退化为单段追加', async () => {
    const chat = useAliangChat();
    const conv = makeConv('c2', 'sess-b');
    chat.conversations.value.push(conv);
    const sock = await openSocket(chat);
    chat.activeId.value = 'c2';

    frame(sock, { type: 'ai.run.started', session_id: 'sess-b', message_id: 'u2' });
    frame(sock, { type: 'ai.thinking', session_id: 'sess-b', delta: 'x' });
    frame(sock, { type: 'ai.thinking', session_id: 'sess-b', delta: 'y' });
    await flushMicrotasks();

    const bubble = conv.messages[conv.messages.length - 1];
    expect(bubble.thinkingSegs).toHaveLength(1);
    expect(bubble.thinkingSegs[0]).toMatchObject({ id: '1||', text: 'xy', textStart: 0 });
    expect(bubble.thinking).toBe('xy');
  });

  it('T3 对账整体替换正文时清分段(锚点失配降级为旧布局,不撕裂)', () => {
    const local = [
      { role: 'user', content: '问', messageId: 'm1', provider: 'agentcore', ts: 1 },
      {
        role: 'assistant', content: '答1', status: 'done', ts: 2,
        thinking: '想A想B',
        thinkingSegs: [
          { id: 'tb0', text: '想A', textStart: 0 },
          { id: 'tb1', text: '想B', textStart: 2 },
        ],
      },
    ];
    const rows = [
      { role: 'user', message_id: 'm1', text: '问', ts: '2026-12-03T00:00:00Z' },
      { role: 'assistant', text: '答1\n\njournal 权威全文更长', ts: '2026-12-03T00:00:01Z' },
    ];
    const res = reconcileLocalSnapshotMessages(local, rows, { provider: 'agentcore' });
    expect(res.changed).toBe(true);
    expect(local[1].content).toBe('答1\n\njournal 权威全文更长');
    // 旧 textStart 锚点对新正文失配 → 清分段,渲染退回「思考在上/正文在下」旧布局
    expect(local[1].thinkingSegs).toEqual([]);
    expect(local[1].thinking).toBe('想A想B');
  });
});
