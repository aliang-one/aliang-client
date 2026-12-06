// RUN-01/RUN-09 网页侧(2026-12-06 真机):agent 崩溃重启后,服务端/agent 的终态
// ai.status 带人话原因(e.error)到达时,运行气泡已被 WS 断线标成错误态、或已有
// 正文——此前原因直接丢掉,用户只看到「!」。修正:补一条系统胶囊承载原因,
// 同一原因尾部已存在时不重复(重连重放同帧)。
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

import { useAliangChat } from './useAliangChat';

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

async function mountInterruptedSession() {
  const chat = useAliangChat();
  // 断线后的状态:气泡已被标成错误态、保留已流出的部分正文。
  const conv = {
    id: 'c1',
    title: '',
    provider: 'agentcore',
    model: 'glm-x',
    aiSessionId: 'sess-z',
    running: false,
    runActive: false,
    messages: [
      { role: 'user', content: '问题', status: 'done', ts: 1, messageId: 'm-u1' },
      { role: 'assistant', content: '已流出的部分正文', status: 'error', ts: 2 },
    ],
  };
  chat.conversations.value.push(conv);
  chat.activeId.value = 'c1';
  const stopping = chat.stopRun();
  const sock = lastSock();
  sock.readyState = FakeWebSocket.OPEN;
  sock.onopen();
  await flushMicrotasks();
  await stopping;
  return { chat, conv, sock };
}

function frame(sock, payload) {
  sock.onmessage({ data: JSON.stringify(payload) });
}

describe('终态 ai.status 的人话原因在气泡已关后仍可见', () => {
  beforeEach(() => {
    localStorage.clear();
    FakeWebSocket.instances.length = 0;
    globalThis.WebSocket = FakeWebSocket;
  });

  it('气泡已是错误态且带正文 → 补一条 run_terminal 系统胶囊;重放同帧不重复', async () => {
    const { conv, sock } = await mountInterruptedSession();
    const before = conv.messages.length;
    frame(sock, {
      type: 'ai.status',
      session_id: 'sess-z',
      status: 'interrupted',
      reason: 'agent_restart',
      error: 'Agent restarted mid-run; the in-flight turn can no longer continue',
    });
    await flushMicrotasks();
    expect(conv.messages.length).toBe(before + 1);
    expect(conv.messages.at(-1)).toMatchObject({
      role: 'assistant',
      kind: 'system',
      note: 'run_terminal',
      content: 'Agent restarted mid-run; the in-flight turn can no longer continue',
      status: 'done',
    });
    // 原气泡保持原样(部分正文仍是用户已看到的内容)
    expect(conv.messages[1].status).toBe('error');
    expect(conv.messages[1].content).toBe('已流出的部分正文');

    // 重连重放同一帧:不再追加
    frame(sock, {
      type: 'ai.status',
      session_id: 'sess-z',
      status: 'interrupted',
      reason: 'agent_restart',
      error: 'Agent restarted mid-run; the in-flight turn can no longer continue',
    });
    await flushMicrotasks();
    expect(conv.messages.length).toBe(before + 1);
  });

  it('无 e.error 的终态不补胶囊(避免把状态词当原因)', async () => {
    const { conv, sock } = await mountInterruptedSession();
    const before = conv.messages.length;
    frame(sock, { type: 'ai.status', session_id: 'sess-z', status: 'interrupted' });
    await flushMicrotasks();
    expect(conv.messages.length).toBe(before);
  });
});
