// RUN-01/RUN-09 网页侧(2026-12-06 真机):agent 崩溃重启后,服务端/agent 的终态
// ai.status 带人话原因(e.error)到达时,运行气泡已被 WS 断线标成错误态、或已有
// 正文——此前原因直接丢掉,用户只看到「!」。修正:补一条系统胶囊承载原因,
// 同一原因尾部已存在时不重复(重连重放同帧)。
import { beforeEach, describe, expect, it, vi } from 'vitest';

const detailMock = vi.fn(async () => ({ transcript: [] }));

vi.mock('../services/agentApi', () => ({
  getAgentIntegrations: vi.fn(),
  // 重试前会刷新设备会话清单;返回含 sess-z 的清单让守卫通过。
  getAgentSessions: vi.fn(async () => ({ sessions: [{ id: 'sess-z', provider: 'agentcore' }] })),
  getAgentSessionDetail: vi.fn((...args) => detailMock(...args)),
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
import { useDeviceSessions } from './useDeviceSessions';
import { getAgentSessionDetail, getAgentSessions } from '../services/agentApi';
import { useI18n } from '../i18n';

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

  it('重连后:清单在断线期间被清空 → 仍进入对账重试(先刷清单再拉详情)', async () => {
    const { chat, conv, sock } = await mountInterruptedSession();
    // 227 真机条件:断线期间 /api/agent/sessions 经核心代理拿到 200 空列表,
    // 清单被清空且不会自动重拉——入口守卫不能再依赖它。
    useDeviceSessions().deviceSessions.value = [];
    conv.deviceLoadedAt = Date.now();
    detailMock.mockClear();
    getAgentSessions.mockClear();

    // 断线 → 重连:composable 的重连排期会建新 socket(FakeWebSocket.instances 增长)。
    sock.readyState = FakeWebSocket.CLOSED;
    sock.onclose({ code: 1006, reason: 'agent_restart' });
    await new Promise(r => setTimeout(r, 1200));
    const sock2 = lastSock();
    if (!sock2 || sock2 === sock) {
      // 重连排期未到(退避),直接用同一 socket 重新 open 也能验证 onopen 分支。
      sock.readyState = FakeWebSocket.CONNECTING;
      sock.onopen();
    } else {
      sock2.readyState = FakeWebSocket.OPEN;
      sock2.onopen();
    }
    await flushMicrotasks();
    await new Promise(r => setTimeout(r, 50));
    // 重试入口先刷新清单,守卫过了,详情已拉过一次。
    expect(getAgentSessions).toHaveBeenCalled();
    expect(getAgentSessionDetail).toHaveBeenCalled();
    expect(getAgentSessionDetail.mock.calls.some(c => String(c[0]) === 'sess-z')).toBe(true);
  });

  it('agent HTTP 先起、原因尚未落 journal → 不 apply、继续重试;说明行落盘后拉进来', async () => {
    const { chat, conv } = await mountInterruptedSession();
    useDeviceSessions().deviceSessions.value.push({ id: 'sess-z', provider: 'agentcore' });
    conv.deviceLoadedAt = 0;
    const reason = 'Agent restarted mid-run; the in-flight turn can no longer continue';
    detailMock.mockReset();
    // 前两次:agent 进程已起(HTTP 通)但上报未成功,journal 里只有提问、没有说明行
    // (第二次必须仍然不 apply——递归重试丢了 opts 就会在这里把提问顶上去并停掉)。
    detailMock.mockResolvedValueOnce({
      transcript: [{ id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' }],
    });
    detailMock.mockResolvedValueOnce({
      transcript: [{ id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' }],
    });
    detailMock.mockResolvedValue({
      transcript: [
        { id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' },
        { id: 'interrupted-dndbmtlcnsv5', role: 'system', content: reason, timestamp: '2026-12-06T03:14:54Z' },
      ],
    });

    chat.reconcileDraftWithJournalRetry(conv, 3, 20, { untilInterrupted: true });
    await new Promise(r => setTimeout(r, 10));
    // 拉到无说明行的详情:错误气泡保留(没被光秃秃的提问顶掉),重试没停。
    expect(detailMock.mock.calls.length).toBe(1);
    expect(conv.messages.at(-1).status).toBe('error');

    await new Promise(r => setTimeout(r, 30));
    expect(detailMock.mock.calls.length).toBe(2);
    expect(conv.messages.at(-1).status).toBe('error');

    await new Promise(r => setTimeout(r, 250));
    expect(detailMock.mock.calls.length).toBe(3);
    const last = conv.messages.at(-1);
    expect(last.kind).toBe('system');
    expect(String(last.content)).toBe(reason);
    expect(conv.messages.some(m => m.status === 'error')).toBe(false);
  });

  it('重开页面:自动选中的错误态草稿补一次对账,原因从 journal 拉进来', async () => {
    const { chat, conv } = await mountInterruptedSession();
    // 重开:清单为空(不进 localStorage),journal 里已有中断说明行。
    useDeviceSessions().deviceSessions.value = [];
    conv.deviceLoadedAt = 0;
    const reason = 'Agent restarted mid-run; the in-flight turn can no longer continue';
    detailMock.mockReset();
    detailMock.mockResolvedValue({
      transcript: [
        { id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' },
        { id: 'interrupted-dndbmtlcnsv5', role: 'system', content: reason, timestamp: '2026-12-06T03:14:54Z' },
      ],
    });

    chat.reconcileRestoredActiveDraft();
    await new Promise(r => setTimeout(r, 60));
    expect(getAgentSessionDetail.mock.calls.some(c => String(c[0]) === 'sess-z')).toBe(true);
    const last = conv.messages.at(-1);
    expect(last.kind).toBe('system');
    expect(String(last.content)).toBe(reason);
    expect(conv.messages.some(m => m.status === 'error')).toBe(false);
  });

  it('重开页面:被旧洗白律翻成 done 的占位文案也触发对账(2026-12-06 真机存量形态)', async () => {
    const { chat, conv } = await mountInterruptedSession();
    // 旧版快照洗白留下的形态:done + 「设备 agent 不在线」当答案,没有任何错误态。
    const offlineText = useI18n().t('chat_agentOffline'); // 测试环境按 navigator.language 取文案
    conv.messages[1] = { role: 'assistant', content: offlineText, status: 'done', ts: 2 };
    useDeviceSessions().deviceSessions.value = [];
    conv.deviceLoadedAt = 0; // 重开:deviceLoadedAt 不进 storage
    const reason = 'Agent restarted mid-run; the in-flight turn can no longer continue';
    detailMock.mockReset();
    detailMock.mockResolvedValue({
      transcript: [
        { id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' },
        { id: 'interrupted-dndbmtlcnsv5', role: 'system', content: reason, timestamp: '2026-12-06T03:14:54Z' },
      ],
    });

    chat.reconcileRestoredActiveDraft();
    await new Promise(r => setTimeout(r, 60));
    const last = conv.messages.at(-1);
    expect(last.kind).toBe('system');
    expect(String(last.content)).toBe(reason);
    expect(conv.messages.some(m => m.content === offlineText)).toBe(false);
  });

  it('重开页面:快照先把说明行追加到红泡后面,hook 仍能找到红泡并对账成 [提问, 说明]', async () => {
    const { chat, conv } = await mountInterruptedSession();
    // 232 真机形态:订阅快照先到 → 红泡(离线文案)后面跟一条 turn_failed 说明行。
    const offlineText = useI18n().t('chat_agentOffline');
    conv.messages[1] = { role: 'assistant', content: offlineText, status: 'error', ts: 2 };
    conv.messages.push({ role: 'assistant', kind: 'system', note: 'turn_failed', content: 'Agent restarted mid-run; the in-flight turn can no longer continue', status: 'done', ts: 3 });
    useDeviceSessions().deviceSessions.value = [];
    conv.deviceLoadedAt = 0;
    const reason = 'Agent restarted mid-run; the in-flight turn can no longer continue';
    detailMock.mockReset();
    detailMock.mockResolvedValue({
      transcript: [
        { id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' },
        { id: 'interrupted-dndbmtlcnsv5', role: 'system', content: reason, timestamp: '2026-12-06T03:14:54Z' },
      ],
    });

    chat.reconcileRestoredActiveDraft();
    await new Promise(r => setTimeout(r, 60));
    expect(getAgentSessionDetail.mock.calls.some(c => String(c[0]) === 'sess-z')).toBe(true);
    expect(conv.messages.map(m => m.role)).toEqual(['user', 'assistant']);
    expect(conv.messages[1].kind).toBe('system');
    expect(conv.messages.some(m => m.status === 'error' || m.content === offlineText)).toBe(false);
  });

  it('中断对账成功后清掉标中断留下的离线横幅;其它错误文案不动', async () => {
    const { chat, conv } = await mountInterruptedSession();
    useDeviceSessions().deviceSessions.value.push({ id: 'sess-z', provider: 'agentcore' });
    conv.deviceLoadedAt = 0;
    const reason = 'Agent restarted mid-run; the in-flight turn can no longer continue';
    detailMock.mockReset();
    detailMock.mockResolvedValue({
      transcript: [
        { id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' },
        { id: 'interrupted-dndbmtlcnsv5', role: 'system', content: reason, timestamp: '2026-12-06T03:14:54Z' },
      ],
    });
    const offlineText = useI18n().t('chat_agentOffline');

    chat.createError.value = offlineText; // markRunsInterrupted 留在设置条上的横幅
    chat.reconcileDraftWithJournalRetry(conv, 2, 20, { untilInterrupted: true });
    await new Promise(r => setTimeout(r, 60));
    expect(conv.messages.at(-1).kind).toBe('system');
    expect(chat.createError.value).toBe('');

    // 其它错误文案(模型必填等)不属于断线占位,对账成功不得抹掉。
    chat.createError.value = '模型必填';
    conv.deviceLoadedAt = 0;
    chat.reconcileDraftWithJournalRetry(conv, 2, 20, { untilInterrupted: true });
    await new Promise(r => setTimeout(r, 60));
    expect(chat.createError.value).toBe('模型必填');
  });

  it('RUN-02:等审批时 agent 崩溃——中断对账成功后清掉在挂审批卡,输入框解锁', async () => {
    const { chat, conv } = await mountInterruptedSession();
    useDeviceSessions().deviceSessions.value.push({ id: 'sess-z', provider: 'agentcore' });
    // 走会话池里的响应式代理:sendApprovalBlocked 是 computed,写 raw 对象不触发。
    const live = chat.conversations.value.find(c => c.id === conv.id);
    live.deviceLoadedAt = 0;
    // 断线前挂着的审批卡(run 已死,永远不可能被作答)。
    live.approvals = [{ key: 'sess-z:ap-1', id: 'ap-1', sessionId: 'sess-z', status: 'pending', title: 'Bash' }];
    expect(chat.sendApprovalBlocked.value).toBe(true);
    const reason = 'Agent restarted mid-run; the in-flight turn can no longer continue';
    detailMock.mockReset();
    detailMock.mockResolvedValue({
      transcript: [
        { id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' },
        { id: 'interrupted-dndbmtlcnsv5', role: 'system', content: reason, timestamp: '2026-12-06T03:14:54Z' },
      ],
    });

    chat.reconcileDraftWithJournalRetry(live, 2, 20, { untilInterrupted: true });
    await new Promise(r => setTimeout(r, 60));
    expect(live.messages.at(-1).kind).toBe('system');
    expect(live.approvals).toHaveLength(0);
    expect(chat.sendApprovalBlocked.value).toBe(false);
    // 迟到的重投不复活(sweepApprovalKey/handledApprovalIds 口径):帧再来也不落卡。
    const sock = lastSock();
    sock.readyState = FakeWebSocket.OPEN;
    frame(sock, { type: 'ai.approval.request', session_id: 'sess-z', approval_id: 'ap-1', status: 'pending', title: 'Bash' });
    await flushMicrotasks();
    expect(live.approvals).toHaveLength(0);
  });

  it('SUB-04:子 run 内工具审批帧带任务身份 → 审批卡字段落位', async () => {
    const { conv, sock } = await mountInterruptedSession();
    frame(sock, {
      type: 'ai.approval.request',
      session_id: 'sess-z',
      approval_id: 'ap-sub-1',
      status: 'pending',
      title: 'Approve Aliang Agent tool use',
      tool_name: 'Read',
      subagent_task_id: 'task-1',
      subagent_type: 'researcher',
      subagent_description: '调研 X',
    });
    await flushMicrotasks();
    const card = conv.approvals.find(a => a.id === 'ap-sub-1');
    expect(card).toMatchObject({
      subagentTaskId: 'task-1',
      subagentType: 'researcher',
      subagentDescription: '调研 X',
    });
  });

  // RUN-05/09:中断说明上一键「继续」——同一会话发续跑文案(带「先核对已完成动作」
  // 提示)接上原上下文;「重新开始」重发上一条提问并经确认;RUN-04:连续 ≥3 次
  // 拒绝一键续跑(返回 false、不建新连接、不发消息)。
  function interruptedConv(id) {
    return {
      id, title: '', provider: 'agentcore', model: 'glm-x', aiSessionId: 'sess-z',
      messages: [
        { role: 'user', content: '原问题', status: 'done', ts: 1, messageId: 'm-u1' },
        { role: 'assistant', kind: 'system', note: 'run_interrupted', content: 'Agent restarted mid-run', interruptCount: 1, status: 'done', ts: 2 },
      ],
      approvals: [], optionCards: [], toolAsks: [],
    };
  }

  async function settleResume(chat, promise) {
    await flushMicrotasks();
    const sock = lastSock();
    sock.readyState = FakeWebSocket.OPEN;
    sock.onopen();
    await flushMicrotasks();
    frame(sock, { type: 'ai.session.created', session_id: 'sess-z' });
    await flushMicrotasks();
    return promise;
  }

  it('RUN-05/09:一键「继续」发续跑文案,接原上下文', async () => {
    const chat = useAliangChat();
    const conv = interruptedConv('c3');
    chat.conversations.value.push(conv);
    chat.activeId.value = 'c3';
    const before = FakeWebSocket.instances.length;
    const ok = await settleResume(chat, chat.resumeInterrupted(conv));
    expect(ok).toBe(true);
    const sock = lastSock();
    expect(FakeWebSocket.instances.length).toBe(before + 1);
    const sent = sock.sent.map(s => JSON.parse(s)).find(p => p.type === 'ai.message');
    const resumeText = useI18n().t('chat_runResumePrompt');
    expect(sent.content).toBe(resumeText);
    // 记录不丢:说明行仍在,续跑提问作为新 user 气泡落在其后。
    expect(conv.messages[1].note).toBe('run_interrupted');
    expect(conv.messages.at(-2)).toMatchObject({ role: 'user', content: resumeText });
  });

  it('RUN-05:「重新开始」经确认后重发上一条提问(带核对提示);取消则不发', async () => {
    const chat = useAliangChat();
    const conv = interruptedConv('c4');
    chat.conversations.value.push(conv);
    chat.activeId.value = 'c4';
    const prevConfirm = globalThis.confirm;
    globalThis.confirm = vi.fn(() => false);
    const before = FakeWebSocket.instances.length;
    expect(await chat.resumeInterrupted(conv, { restart: true })).toBe(false);
    expect(globalThis.confirm).toHaveBeenCalledTimes(1);
    expect(FakeWebSocket.instances.length).toBe(before);

    globalThis.confirm = vi.fn(() => true);
    const ok = await settleResume(chat, chat.resumeInterrupted(conv, { restart: true }));
    globalThis.confirm = prevConfirm;
    expect(ok).toBe(true);
    const sent = lastSock().sent.map(s => JSON.parse(s)).find(p => p.type === 'ai.message');
    expect(sent.content).toContain('原问题');
    expect(sent.content).toContain(useI18n().t('chat_runRestartPrompt', { prompt: '原问题' }));
  });

  it('RUN-04:连续中断 ≥3 次拒绝一键续跑', async () => {
    const chat = useAliangChat();
    const conv = interruptedConv('c5');
    conv.messages[1].interruptCount = 3;
    chat.conversations.value.push(conv);
    chat.activeId.value = 'c5';
    const before = FakeWebSocket.instances.length;
    expect(await chat.resumeInterrupted(conv)).toBe(false);
    expect(await chat.resumeInterrupted(conv, { restart: true })).toBe(false);
    expect(FakeWebSocket.instances.length).toBe(before);
  });

  it('同一会话 5 分钟内再次中断:untilInterrupted 对账绕过 TTL,拉详情让第 N 次说明进来', async () => {
    const { chat, conv } = await mountInterruptedSession();
    useDeviceSessions().deviceSessions.value.push({ id: 'sess-z', provider: 'agentcore' });
    conv.deviceLoadedAt = Date.now(); // 上一次对账刚盖的戳:普通对账会被 5 分钟 TTL 挡住
    const reason = 'Agent restarted mid-run; the in-flight turn can no longer continue (2 consecutive interruptions)';
    detailMock.mockReset();
    detailMock.mockResolvedValue({
      transcript: [
        { id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' },
        { id: 'interrupted-dndbmtlcnsv5', role: 'system', content: reason, timestamp: '2026-12-06T03:14:54Z', interrupt_count: 2 },
      ],
    });

    chat.reconcileDraftWithJournalRetry(conv, 2, 20, { untilInterrupted: true });
    await new Promise(r => setTimeout(r, 60));
    expect(getAgentSessionDetail.mock.calls.some(c => String(c[0]) === 'sess-z')).toBe(true);
    const last = conv.messages.at(-1);
    expect(last).toMatchObject({ kind: 'system', note: 'run_interrupted', interruptCount: 2, content: reason });
  });

  // 快赢 #9 / SUB-03:子 agent 单停 / 追加指令——下行 ai.subagent.control,回执
  // ai.subagent.control.ack 按 task_id 落定;socket 未开直接 error。
  it('controlSubagent:发控制帧,回执落定;socket 未开返回 error', async () => {
    const { chat, conv, sock } = await mountInterruptedSession();
    sock.readyState = FakeWebSocket.CLOSED;
    expect(await chat.controlSubagent('task-1', 'stop')).toMatchObject({ result: 'error' });

    sock.readyState = FakeWebSocket.OPEN;
    const p = chat.controlSubagent('task-1', 'steer', '先核对再继续');
    await flushMicrotasks();
    const sent = sock.sent.map(s => JSON.parse(s)).find(f => f.type === 'ai.subagent.control');
    expect(sent).toMatchObject({ session_id: 'sess-z', task_id: 'task-1', action: 'steer', content: '先核对再继续' });
    frame(sock, { type: 'ai.subagent.control.ack', task_id: 'task-1', result: 'queued' });
    expect(await p).toEqual({ result: 'queued', error: '', code: '' });
    // 无关 task 的回执不落定别人的等待
    const p2 = chat.controlSubagent('task-2', 'stop');
    frame(sock, { type: 'ai.subagent.control.ack', task_id: 'task-9', result: 'stopping' });
    frame(sock, { type: 'ai.subagent.control.ack', task_id: 'task-2', result: 'not_found', error: 'no such live subagent', code: 'task_not_found' });
    expect(await p2).toEqual({ result: 'not_found', error: 'no such live subagent', code: 'task_not_found' });
    expect(conv.messages.length).toBeGreaterThan(0);
  });

  it('转录里有上一轮的持久化说明但 interrupted_active=false(本次中断尚未上报)→ 不 apply;active 后才换上', async () => {
    const { chat, conv } = await mountInterruptedSession();
    useDeviceSessions().deviceSessions.value.push({ id: 'sess-z', provider: 'agentcore' });
    conv.deviceLoadedAt = 0;
    const oldNote = 'Agent restarted mid-run; the in-flight turn can no longer continue';
    const newNote = oldNote + ' (2 consecutive interruptions)';
    detailMock.mockReset();
    // 第 1 次拉到:journal 已有第 1 次的持久化说明,但本次(第 2 次)中断尚未上报。
    detailMock.mockResolvedValueOnce({
      interrupted_active: false,
      interrupted_count: 1,
      transcript: [
        { id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' },
        { id: 'interrupted-old', role: 'system', content: oldNote, timestamp: '2026-12-06T03:14:54Z', interrupt_count: 1 },
      ],
    });
    detailMock.mockResolvedValue({
      interrupted_active: true,
      interrupted_count: 2,
      transcript: [
        { id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:14:13Z' },
        { id: 'interrupted-old', role: 'system', content: oldNote, timestamp: '2026-12-06T03:14:54Z', interrupt_count: 1 },
        { id: 'interrupted-new', role: 'system', content: newNote, timestamp: '2026-12-06T03:15:20Z', interrupt_count: 2 },
      ],
    });

    chat.reconcileDraftWithJournalRetry(conv, 3, 20, { untilInterrupted: true });
    await new Promise(r => setTimeout(r, 10));
    expect(detailMock.mock.calls.length).toBe(1);
    // 旧说明不得被当成本次到位:错误气泡保留、消息列表未被替换。
    expect(conv.messages.at(-1).status).toBe('error');
    expect(conv.messages.some(m => m.content === oldNote)).toBe(false);

    await new Promise(r => setTimeout(r, 120));
    expect(detailMock.mock.calls.length).toBeGreaterThanOrEqual(2);
    expect(conv.messages.at(-1)).toMatchObject({ kind: 'system', note: 'run_interrupted', interruptCount: 2, content: newNote });
  });

  it('重连预算耗尽标中断的同一刻起对账重试:错误气泡被 journal 的中断说明换上', async () => {
    // 229 真机:错误态是预算耗尽那次 close 才打上的,两次 onopen 都在这之前
    // (气泡还是 running)——onopen 入口等不到错误态,重试必须从标中断这刻起。
    const chat = useAliangChat();
    const conv = {
      id: 'c2', title: '', provider: 'agentcore', model: 'glm-x', aiSessionId: 'sess-z',
      messages: [], approvals: [], optionCards: [], toolAsks: [],
    };
    chat.conversations.value.push(conv);
    chat.activeId.value = 'c2';
    useDeviceSessions().deviceSessions.value = [];
    const reason = 'Agent restarted mid-run; the in-flight turn can no longer continue';
    detailMock.mockReset();
    detailMock.mockResolvedValue({
      transcript: [
        { id: 'm-u1', role: 'user', content: '问题', timestamp: '2026-12-06T03:26:59Z' },
        { id: 'interrupted-abc', role: 'system', content: reason, timestamp: '2026-12-06T03:27:37Z' },
      ],
    });

    // 真实发送路径:running 占位 + sending=true。
    chat.inputText.value = '问题';
    const sent = chat.sendMessage();
    await flushMicrotasks();
    let sock = lastSock();
    sock.readyState = FakeWebSocket.OPEN;
    sock.onopen();
    await flushMicrotasks();
    frame(sock, { type: 'ai.session.created', session_id: 'sess-z' });
    await flushMicrotasks();
    await sent;
    expect(conv.messages.at(-1).status).toBe('running');

    // 断线 → 两次重连都被 1011 拒 → 预算耗尽标中断 → 同一刻起对账重试。
    sock.readyState = FakeWebSocket.CLOSED;
    sock.onclose({ code: 1006, reason: '' });
    for (let i = 0; i < 2; i++) {
      await new Promise(r => setTimeout(r, 1000));
      sock = lastSock();
      sock.readyState = FakeWebSocket.OPEN;
      sock.onopen();
      await flushMicrotasks();
      sock.readyState = FakeWebSocket.CLOSED;
      sock.onclose({ code: 1011, reason: 'device agent offline' });
      await flushMicrotasks();
    }
    await new Promise(r => setTimeout(r, 100));
    const last = conv.messages.at(-1);
    expect(last.kind).toBe('system');
    expect(String(last.content)).toBe(reason);
    expect(conv.messages.some(m => m.status === 'error')).toBe(false);
  });

  it('对账拉取失败(agent 未起 → 500)后有界重试,agent 起来后原因被拉进来', async () => {
    const { chat, conv } = await mountInterruptedSession();
    useDeviceSessions().deviceSessions.value.push({ id: 'sess-z', provider: 'agentcore' });
    conv.deviceLoadedAt = 0;
    const reason = 'Agent restarted mid-run; the in-flight turn can no longer continue';
    detailMock.mockReset();
    detailMock.mockRejectedValueOnce(new Error('500 User agent process is not running'));
    detailMock.mockResolvedValue({
      transcript: [
        { role: 'user', content: '问题', timestamp: '2026-12-06T02:41:56Z' },
        { role: 'system', content: reason, timestamp: '2026-12-06T02:42:38Z' },
      ],
    });

    chat.reconcileDraftWithJournalRetry(conv, 3, 20);
    await new Promise(r => setTimeout(r, 400));
    // 第一次失败 → 重试成功 → 原因以系统气泡出现在末尾。
    expect(detailMock.mock.calls.length).toBeGreaterThanOrEqual(2);
    const last = conv.messages.at(-1);
    expect(last.kind).toBe('system');
    expect(String(last.content)).toBe(reason);
    expect(conv.deviceLoadedAt).toBeGreaterThan(0);
  });

  it('重订阅快照把会话重新标成 running(服务端收口前)→ 继续重试,收口后拉进来', async () => {
    const { chat, conv } = await mountInterruptedSession();
    useDeviceSessions().deviceSessions.value.push({ id: 'sess-z', provider: 'agentcore' });
    conv.deviceLoadedAt = 0;
    conv.running = true; // 重订阅快照在服务端收口前把会话标回 running
    const reason = 'Agent restarted mid-run; the in-flight turn can no longer continue';
    detailMock.mockReset();
    detailMock.mockResolvedValue({
        transcript: [
          { role: 'user', content: '问题', timestamp: '2026-12-06T02:50:45Z' },
          { role: 'system', content: reason, timestamp: '2026-12-06T02:51:29Z' },
        ],
    });
    // 服务端收口后快照把 running 翻回 false(独立于详情拉取)。
    setTimeout(() => { conv.running = false; }, 30);

    chat.reconcileDraftWithJournalRetry(conv, 5, 20);
    await new Promise(r => setTimeout(r, 600));
    expect(String(conv.messages.at(-1).content)).toBe(reason);
    expect(conv.messages.at(-1).kind).toBe('system');
  });
});
