// 远程协助 P1 Task 10:客户端观看页。轻组件测试,仓内手法 = createApp + h
// 挂载 + vi.mock 提升(TerminalPane.test.js / useAssist.test.js 同源):
//   - @xterm/xterm / @xterm/addon-fit 用记录型假体(jsdom 无 canvas,真实
//     xterm 不可用);
//   - services/agentApi 打桩,useAssist 单例用真的——观看页与 composable
//     的接线(connect / frames / assist.end 终态)就是被测面;
//   - WebSocket 用 FakeWebSocket 手动驱动 onopen/onmessage/onclose
//     (useAssist.test.js 同款)。
// 覆盖:waiting / active 渲染、只读 disableStdin、output/replay 逐帧 write、
// 重连清屏续屏(term.clear + 只写新回放)、assist.end 停 WS + 终态横幅 + 原因
// 文案 + 末屏保留、Esc 返回、结束协助双段确认。
// P2 Task 4 扩展:Tab 切换(v-show 双保活)、rrweb Replayer 假体(mock rrweb
// 模块)——rr.snapshot / rr.event(FullSnapshot)引导建 Replayer + startLive、
// rr.event 增量 addEvent、Meta 缺失时合成、assist.nav 重置回占位、坏 JSON
// 跳过不破流、终端流与页面流互不干扰、帧游标跨混合帧族推进不重放。
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, h, nextTick } from 'vue';

const mocks = vi.hoisted(() => ({
  termInstances: [],
  ro: { instances: [] },
  replayers: [],
  rrwebConstructShouldThrow: false,
}));

// xterm 假体:记录 opts/open/write/clear/dispose;read-only 断言取 opts.disableStdin。
vi.mock('@xterm/xterm', () => ({
  Terminal: class {
    constructor(opts) {
      this.opts = opts;
      this.rows = 24;
      this.cols = 80;
      this.written = '';
      this.clearCalls = 0;
      this.disposed = false;
      mocks.termInstances.push(this);
    }
    loadAddon(addon) { this.addon = addon; }
    open(el) { this.openedAt = el; }
    write(data) { this.written += data; }
    clear() { this.clearCalls += 1; this.written = ''; }
    onData(cb) { this.dataCb = cb; return { dispose: () => { this.dataCb = null; } }; }
    dispose() { this.disposed = true; }
  },
}));

vi.mock('@xterm/addon-fit', () => ({
  FitAddon: class {
    constructor() { this.fitCalls = 0; }
    fit() { this.fitCalls += 1; }
  },
}));

// rrweb 假体:记录构造参数(initialEvents/liveMode/root)、startLive/addEvent/
// destroy 调用;liveMode 断言取 config.liveMode。P3 起组件经动态 import 取
// 模块——vi.mock 同样拦截动态 import,假体照旧生效。iframe/wrapper 记录型
// 假体(SetAttribute+style)供尺寸恢复/按宽缩放断言(真实 Replayer 在
// jsdom 下要建 sandboxed iframe + polyfill,记录型假体足矣,与 xterm 同手法)。
// import 失败路径(评审 Fix 1)不在本文件测:mock 模块首次成功求值后按文件
// 缓存,无法再模拟后续失败——该路径在 assistWatch.rrImportFailure.test.js
// 用「先失败后成功」的独立文件形态覆盖。
vi.mock('rrweb', () => ({
  Replayer: class {
    constructor(initialEvents, config) {
      if (mocks.rrwebConstructShouldThrow) {
        throw new Error('mocked construct failure');
      }
      this.initialEvents = initialEvents;
      this.config = config;
      this.added = [];
      this.liveStarted = false;
      this.destroyed = false;
      this.iframe = {
        attrs: {},
        style: {},
        setAttribute(k, v) { this.attrs[k] = v; },
      };
      this.wrapper = document.createElement('div');
      mocks.replayers.push(this);
    }
    startLive(ts) { this.liveStarted = true; this.liveBaseline = ts; }
    addEvent(ev) { this.added.push(ev); }
    destroy() { this.destroyed = true; }
  },
}));

const api = vi.hoisted(() => ({
  getAssistGates: vi.fn(),
  getAssistSession: vi.fn(),
  requestAssist: vi.fn(),
  cancelAssist: vi.fn(),
  endAssist: vi.fn(),
}));
vi.mock('../../../services/agentApi', () => api);

import AssistWatchPage from '../AssistWatchPage.vue';
import { useAssist, resetForTests } from '../../../composables/useAssist';
import { useNavigation } from '../../../composables/useNavigation';
import { useI18n } from '../../../i18n';

class FakeWebSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;
  static instances = [];
  constructor(url) {
    this.url = url;
    this.readyState = FakeWebSocket.CONNECTING;
    FakeWebSocket.instances.push(this);
  }
  send() {}
  close() { this.readyState = FakeWebSocket.CLOSED; }
}

const { t } = useI18n();
const { currentPage } = useNavigation();

function snap(overrides = {}) {
  return { state: '', session_id: '', message: '', ...overrides };
}

let apps = [];

async function mountPage() {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({ render: () => h(AssistWatchPage) });
  app.mount(el);
  await nextTick();
  await nextTick();
  apps.push(app);
  return { el, app, term: mocks.termInstances[mocks.termInstances.length - 1] };
}

function openSock(sock) {
  sock.readyState = FakeWebSocket.OPEN;
  sock.onopen();
}

function send(sock, frame) {
  sock.onmessage({ data: JSON.stringify(frame) });
}

function flushMicro() {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

beforeEach(() => {
  for (const fn of Object.values(api)) fn.mockReset();
  api.getAssistSession.mockResolvedValue(snap());
  resetForTests();
  FakeWebSocket.instances = [];
  globalThis.WebSocket = FakeWebSocket;
  mocks.termInstances.length = 0;
  mocks.ro.instances.length = 0;
  mocks.replayers.length = 0;
  currentPage.value = 'dashboard';
  global.ResizeObserver = class {
    constructor(cb) { this.cb = cb; mocks.ro.instances.push(this); }
    observe(el) { this.el = el; }
    disconnect() { this.disconnected = true; }
  };
});

afterEach(() => {
  vi.useRealTimers();
  for (const app of apps) { try { app.unmount(); } catch (_) { /* noop */ } }
  apps = [];
  resetForTests();
  document.body.innerHTML = '';
  delete global.ResizeObserver;
});

describe('AssistWatchPage 状态渲染', () => {
  it('requested → 等待覆盖层 + 顶栏短标签「等待中」', async () => {
    const a = useAssist();
    a.state.value = 'requested';
    a.sessionId.value = 's1';
    const m = await mountPage();
    const waiting = m.el.querySelector('[data-testid="assist-watch-waiting"]');
    expect(waiting).toBeTruthy();
    // 详细文案在覆盖层(不丢),顶栏只放短标签避免重复
    expect(waiting.textContent).toContain(t('assist_watch_waiting'));
    expect(m.el.querySelector('[data-testid="assist-watch-status"]').textContent).toContain(t('assist_watch_status_waiting'));
  });

  it('active → 「管理员正在操作」指示 + xterm 只读(disableStdin)', async () => {
    const a = useAssist();
    a.state.value = 'active';
    a.sessionId.value = 's1';
    const m = await mountPage();
    expect(m.el.querySelector('[data-testid="assist-watch-status"]').textContent).toContain(t('assist_watch_manager_acting'));
    expect(m.term.opts.disableStdin).toBe(true);
    // 建连 URL 带 session_id
    const sock = FakeWebSocket.instances[FakeWebSocket.instances.length - 1];
    expect(sock.url).toContain('/api/agent/assist/stream');
    expect(sock.url).toContain('session_id=s1');
  });

  it('idle → 「无进行中的协助」+ 不建 WS', async () => {
    const m = await mountPage();
    await flushMicro();
    const none = m.el.querySelector('[data-testid="assist-watch-none"]');
    expect(none).toBeTruthy();
    expect(none.textContent).toContain(t('assist_watch_none'));
    // idle 顶栏不挂状态标签(主体已说明)
    expect(m.el.querySelector('[data-testid="assist-watch-status"]').textContent.trim()).toBe('');
    expect(FakeWebSocket.instances.length).toBe(0);
  });
});

describe('AssistWatchPage 只读 xterm 接帧', () => {
  it('terminal.output / terminal.replay 逐帧按序 write,保留 \\r\\n;非字符串跳过', async () => {
    const a = useAssist();
    a.state.value = 'active';
    a.sessionId.value = 's1';
    const m = await mountPage();
    const sock = FakeWebSocket.instances[FakeWebSocket.instances.length - 1];
    openSock(sock);
    send(sock, { type: 'terminal.replay', data: 'line1\r\n' });
    send(sock, { type: 'terminal.output', data: 'line2\r\n' });
    send(sock, { type: 'terminal.output', data: '' });
    send(sock, { type: 'terminal.output', data: null });
    send(sock, { type: 'terminal.exit' });
    await nextTick();
    expect(m.term.written).toBe('line1\r\nline2\r\n');
  });
});

describe('AssistWatchPage 断线重连续屏', () => {
  it('重开 → term.clear 后只写新回放批(不重放旧帧)', async () => {
    vi.useFakeTimers();
    const a = useAssist();
    a.state.value = 'active';
    a.sessionId.value = 's1';
    const m = await mountPage();
    const sock1 = FakeWebSocket.instances[FakeWebSocket.instances.length - 1];
    openSock(sock1);
    send(sock1, { type: 'terminal.replay', data: 'OLD\r\n' });
    await nextTick();
    expect(m.term.written).toBe('OLD\r\n');

    // 意外断开 → 800ms 后重建(useAssist 重连退避)
    sock1.onclose({ code: 1011 });
    await vi.advanceTimersByTimeAsync(800);
    const sock2 = FakeWebSocket.instances[FakeWebSocket.instances.length - 1];
    expect(sock2).not.toBe(sock1);
    openSock(sock2);
    send(sock2, { type: 'terminal.replay', data: 'NEW\r\n' });
    await nextTick();
    // 清屏一次,且屏幕只剩新回放(旧 OLD 不重放)
    expect(m.term.clearCalls).toBe(1);
    expect(m.term.written).toBe('NEW\r\n');
  });

  it('长等待耗尽重连预算后获批 → state→active 重建连接并接帧(防永久空白)', async () => {
    vi.useFakeTimers();
    // wait 模式轮询保持 requested(避免 2s poll 把状态推走干扰时序)
    api.getAssistSession.mockResolvedValue(snap({ state: 'requested', session_id: 's1' }));
    const a = useAssist();
    a.state.value = 'requested';
    a.sessionId.value = 's1';
    const m = await mountPage();
    // 零流量 → 服务端 90s 读窗关闭等待 WS;预算只在生产性帧归零,三次关闭耗尽
    FakeWebSocket.instances[0].onclose({ code: 1011 });
    await vi.advanceTimersByTimeAsync(800);
    FakeWebSocket.instances[1].onclose({ code: 1011 });
    await vi.advanceTimersByTimeAsync(800);
    FakeWebSocket.instances[2].onclose({ code: 1011 });
    await vi.advanceTimersByTimeAsync(800);
    // B4 慢速档:预算耗尽不再立即新建,但 30s 慢速档兜底——watchStatus 恒
    // 「connecting」(慢速重试挂起),不再有永久 closed 死态。
    expect(a.watchStatus.value).toBe('connecting');
    expect(FakeWebSocket.instances.length).toBe(3); // 快档耗尽,30s 档未到

    // 获批 → 必须新建一条活连接,否则空白终端不可恢复
    a.state.value = 'active';
    await nextTick();
    expect(FakeWebSocket.instances.length).toBe(4);
    const sock = FakeWebSocket.instances[FakeWebSocket.instances.length - 1];
    openSock(sock);
    send(sock, { type: 'terminal.output', data: 'post-approval\r\n' });
    await nextTick();
    expect(m.term.written).toBe('post-approval\r\n');
  });
});

describe('AssistWatchPage assist.end 终态', () => {
  it('assist.end → 停 WS(不复连)+ 终态横幅原因文案 + 末屏内容保留', async () => {
    vi.useFakeTimers();
    const a = useAssist();
    a.state.value = 'active';
    a.sessionId.value = 's1';
    const m = await mountPage();
    const sock = FakeWebSocket.instances[FakeWebSocket.instances.length - 1];
    openSock(sock);
    send(sock, { type: 'terminal.output', data: 'final-output\r\n' });
    await nextTick();
    expect(m.term.written).toBe('final-output\r\n');

    send(sock, { type: 'assist.end', session_id: 's1', reason: 'admin_end' });
    sock.onclose({ code: 1000 });
    await nextTick();
    await vi.advanceTimersByTimeAsync(5000);

    expect(a.state.value).toBe('ended');
    const banner = m.el.querySelector('[data-testid="assist-watch-ended"]');
    expect(banner).toBeTruthy();
    expect(banner.textContent).toContain(t('assist_end_admin'));
    // 不再重连
    expect(FakeWebSocket.instances.length).toBe(1);
    // 终态不清屏:末屏内容仍可见
    expect(m.term.written).toBe('final-output\r\n');
    expect(m.term.clearCalls).toBe(0);
  });

  it('结束协助双段确认:首击只进入确认态,确认后才 POST end', async () => {
    api.endAssist.mockResolvedValue(snap({ state: 'ended', end_reason: 'client_end', session_id: 's1' }));
    const a = useAssist();
    a.state.value = 'active';
    a.sessionId.value = 's1';
    const m = await mountPage();
    // 首击:进入确认态,未发请求
    m.el.querySelector('[data-testid="assist-watch-end"]').click();
    await nextTick();
    expect(api.endAssist).not.toHaveBeenCalled();
    expect(m.el.querySelector('[data-testid="assist-watch-end-confirm"]')).toBeTruthy();
    // 确认:发请求并落终态
    m.el.querySelector('[data-testid="assist-watch-end-confirm"]').click();
    await flushMicro();
    await nextTick();
    expect(api.endAssist).toHaveBeenCalledTimes(1);
    expect(a.state.value).toBe('ended');
    expect(m.el.querySelector('[data-testid="assist-watch-ended"]')).toBeTruthy();
  });

  it('结束失败 → 显示映射原因 + 一次 refresh 从服务端收敛(不再静默)', async () => {
    const err = new Error('nothing to end');
    err.code = 104;
    err.status = 409;
    api.endAssist.mockRejectedValue(err);
    api.getAssistSession.mockResolvedValue(snap({ state: 'ended', end_reason: 'admin_end', session_id: 's1' }));
    const a = useAssist();
    a.state.value = 'active';
    a.sessionId.value = 's1';
    const m = await mountPage();
    m.el.querySelector('[data-testid="assist-watch-end"]').click();
    await nextTick();
    m.el.querySelector('[data-testid="assist-watch-end-confirm"]').click();
    await flushMicro();
    await nextTick();
    await flushMicro();
    const hint = m.el.querySelector('[data-testid="assist-watch-action-error"]');
    expect(hint).toBeTruthy();
    expect(hint.textContent).toContain(t('assist_error_nothing_to_end'));
    // 失败后已拉一次真源(refresh),最终态由服务端收敛而来
    expect(api.getAssistSession).toHaveBeenCalled();
    expect(a.state.value).toBe('ended');
  });
});

describe('AssistWatchPage Esc 返回', () => {
  it('Esc → 返回仪表盘(组件自管 esc 层)', async () => {
    const a = useAssist();
    a.state.value = 'active';
    a.sessionId.value = 's1';
    currentPage.value = 'assist';
    await mountPage();
    const ev = new KeyboardEvent('keydown', { key: 'Escape' });
    window.dispatchEvent(ev);
    await nextTick();
    expect(currentPage.value).toBe('dashboard');
  });
});

// —— P2 Task 4:观看页 Tab + rrweb Replayer ——
// rrweb 事件假体:只带 Replayer 分型所需的最小字段。
let rrTs = 1700000000000;
function rrMeta() {
  rrTs += 1;
  return { type: 4, timestamp: rrTs, data: { href: 'https://x.test/', width: 1000, height: 700 } };
}
function rrFullSnap() {
  rrTs += 1;
  return { type: 2, timestamp: rrTs, data: { node: { type: 0, childNodes: [] }, initialOffset: { top: 0, left: 0 } } };
}
function rrIncremental(source = 0) {
  rrTs += 1;
  return { type: 3, timestamp: rrTs, data: { source, texts: [] } };
}

async function mountActive() {
  const a = useAssist();
  a.state.value = 'active';
  a.sessionId.value = 's1';
  const m = await mountPage();
  const sock = FakeWebSocket.instances[FakeWebSocket.instances.length - 1];
  openSock(sock);
  return { a, m, sock };
}

// P3 懒加载时序:首个底座帧经「动态 import rrweb → flushPendingBoot」异步
// 通道建 Replayer,宏任务 flush 让微任务链(import/.then)排空;模块就绪后
// 的后续底座走同步通道,不再需要 flush(带上无害)。
async function bootFlush() {
  await flushMicro();
  await nextTick();
}

describe('AssistWatchPage P2 Tab 切换', () => {
  it('默认终端 Tab;切换 [页面] 双 pane v-show 保活(节点恒在,仅显隐)', async () => {
    const { m } = await mountActive();
    const termPane = m.el.querySelector('[data-testid="assist-watch-pane-terminal"]');
    const pagePane = m.el.querySelector('[data-testid="assist-watch-pane-page"]');
    expect(termPane).toBeTruthy();
    expect(pagePane).toBeTruthy();
    // 默认终端可见、页面隐藏(v-show)
    expect(termPane.style.display).not.toBe('none');
    expect(pagePane.style.display).toBe('none');
    // 页面 Tab 无快照 → 「等待画面同步」占位(隐藏 pane 里也应有,切过去即见)
    expect(pagePane.querySelector('[data-testid="assist-watch-page-syncing"]').textContent).toContain(t('assist_watch_page_syncing'));

    m.el.querySelector('[data-testid="assist-watch-tab-page"]').click();
    await nextTick();
    expect(pagePane.style.display).not.toBe('none');
    expect(termPane.style.display).toBe('none');
    // 占位可见
    expect(pagePane.querySelector('[data-testid="assist-watch-page-syncing"]').style.display).not.toBe('none');

    m.el.querySelector('[data-testid="assist-watch-tab-terminal"]').click();
    await nextTick();
    expect(termPane.style.display).not.toBe('none');
    expect(pagePane.style.display).toBe('none');
    // xterm host 恒在(保活,不重初始化)
    expect(m.el.querySelector('[data-testid="assist-watch-term-host"]')).toBeTruthy();
    expect(FakeWebSocket.instances.length).toBe(1); // 切 Tab 不动 WS
  });
});

describe('AssistWatchPage P2 rrweb Replayer 接帧', () => {
  it('assist.rr.snapshot → 新建 Replayer([]) liveMode + startLive;快照缺 Meta 时合成注入;占位消失', async () => {
    const { m, sock } = await mountActive();
    const full = rrFullSnap();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(full) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(1);
    const rp = mocks.replayers[0];
    expect(rp.config.liveMode).toBe(true);
    expect(rp.initialEvents).toEqual([]); // live 惯例:空初始化,startLive 后 addEvent
    expect(rp.liveStarted).toBe(true);
    // startLive 未来 baseline 契约(A1 测试网钉死):生产传 Date.now()+1h,
    // 让中继事件全走 rrweb isSync 同步分支实时落地;漏传/过去值会让增量进
    // timer 队列按捕获时距延迟应用(审计「startLive 三伤」缺陷类)。
    expect(rp.liveBaseline).toBeGreaterThan(Date.now());
    // 注入顺序 = [合成 Meta, 快照](Meta 决定 iframe 尺寸,缺了恒 display:none)
    expect(rp.added.length).toBe(2);
    expect(rp.added[0].type).toBe(4);
    expect(rp.added[0].data.width).toBeGreaterThan(0);
    // P3:合成 Meta 的 href 是 about:blank(不伪造成观看页自身 URL)
    expect(rp.added[0].data.href).toBe('about:blank');
    expect(rp.added[1]).toEqual(full);
    // 占位收敛
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).toBeNull();
  });

  it('assist.rr.event:Meta 先缓冲,FullSnapshot 经 rr.event 也能引导建 Replayer(用真 Meta,不合成)', async () => {
    const { sock } = await mountActive();
    const meta = rrMeta();
    const full = rrFullSnap();
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(meta) });
    await nextTick();
    expect(mocks.replayers.length).toBe(0); // Meta 单独到不建(等底座)
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(full) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(1);
    expect(mocks.replayers[0].added).toEqual([meta, full]);
  });

  it('rr.event 增量 → addEvent 依序追加;无 Replayer 时的增量丢弃不建', async () => {
    const { sock } = await mountActive();
    // 无底座:增量直接丢,不建 Replayer
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrIncremental()) });
    await nextTick();
    expect(mocks.replayers.length).toBe(0);
    // 建底座后:增量依序 addEvent
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrIncremental()) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrIncremental(2)) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(1);
    const rp = mocks.replayers[0];
    expect(rp.added.length).toBe(4); // 合成 Meta + 快照 + 2 增量
    expect(rp.added[2].type).toBe(3);
    expect(rp.added[3].data.source).toBe(2);
  });

  it('assist.nav → destroy + 占位回归;其后增量帧静默丢弃;新快照重建新实例', async () => {
    const { m, sock } = await mountActive();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    const rp1 = mocks.replayers[0];
    expect(rp1.destroyed).toBe(false);

    send(sock, { type: 'assist.nav', session_id: 's1', url: 'https://x.test/next' });
    await nextTick();
    expect(rp1.destroyed).toBe(true);
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).not.toBeNull();

    // 导航后 admin 侧重建录制,增量在新快照前到达 = 无底座,丢弃且不建
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrIncremental()) });
    await nextTick();
    expect(mocks.replayers.length).toBe(1);

    // 新快照 → 新 Replayer 实例(旧实例不复活)
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(2);
    expect(mocks.replayers[1].destroyed).toBe(false);
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).toBeNull();
  });

  it('坏 JSON / 无 type 载荷跳过(不抛、不破流),终端流不受 rr 帧影响', async () => {
    const { m, sock } = await mountActive();
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: 'not-json{' });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify({ foo: 1 }) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: 42 });
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: '[[broken' });
    send(sock, { type: 'terminal.output', data: 'alive\r\n' });
    await nextTick();
    expect(mocks.replayers.length).toBe(0); // 残帧不建
    expect(m.term.written).toBe('alive\r\n'); // 终端流照常
    // 走数组形态的快照里混坏元素:有效元素仍被注入
    const good = rrFullSnap();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify([good]) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(1);
    expect(mocks.replayers[0].added[mocks.replayers[0].added.length - 1]).toEqual(good);
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).toBeNull();
  });

  it('帧游标跨混合帧族推进:终端/页面各写各的,互不重放', async () => {
    const { m, sock } = await mountActive();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush(); // 先出懒加载窗口,后续混合序列跑在模块常驻语义下
    send(sock, { type: 'terminal.output', data: 'A\r\n' });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrIncremental()) });
    send(sock, { type: 'terminal.output', data: 'B\r\n' });
    send(sock, { type: 'assist.nav', session_id: 's1', url: 'u' });
    send(sock, { type: 'terminal.output', data: 'C\r\n' });
    await nextTick();
    const rp = mocks.replayers[0];
    // 终端只收 terminal.*(3 帧各一次)
    expect(m.term.written).toBe('A\r\nB\r\nC\r\n');
    // 页面只收 rr.*:合成 Meta + 快照 + 1 增量(nav 已 destroy,不追加)
    expect(rp.added.length).toBe(3);
    expect(rp.added.filter((e) => e.type === 3).length).toBe(1);
    expect(rp.destroyed).toBe(true);
  });

  it('快照后仍可重入:新快照(数组形态含 Meta)重建,旧实例销毁', async () => {
    const { sock } = await mountActive();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(1);
    const meta = rrMeta();
    const full2 = rrFullSnap();
    // 数组形态 + 自带 Meta:不合成、不外插
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify([meta, full2]) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(2);
    expect(mocks.replayers[0].destroyed).toBe(true);
    const rp2 = mocks.replayers[1];
    expect(rp2.added).toEqual([meta, full2]);
  });

  it('新会话(requested)→ 页面镜像重置回占位,不等 nav', async () => {
    const { a, m, sock } = await mountActive();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    expect(mocks.replayers[0].destroyed).toBe(false);

    a.state.value = 'requested';
    await nextTick();
    expect(mocks.replayers[0].destroyed).toBe(true);
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).not.toBeNull();
  });
});

// —— P3:懒加载 + 尺寸恢复 + 按宽缩放 ——

describe('AssistWatchPage P3 rrweb 懒加载', () => {
  it('模块加载窗口内的底座+增量整段缓冲,就绪后按到达序原序注入(零丢帧)', async () => {
    const { sock } = await mountActive();
    // 底座与增量在同一次 send 批里到达(都落在动态 import 的微任务窗口内):
    // 真 Meta + FullSnapshot + 两增量,模块就绪后必须一条不丢、顺序不变。
    const meta = rrMeta();
    const full = rrFullSnap();
    const inc1 = rrIncremental();
    const inc2 = rrIncremental(2);
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(meta) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(full) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(inc1) });
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify([inc2]) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(1);
    expect(mocks.replayers[0].added).toEqual([meta, full, inc1, inc2]);
  });

  it('模块就绪后第二个底座走同步通道重建(缓冲不再截流)', async () => {
    const { sock } = await mountActive();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(1);
    const meta = rrMeta();
    const full2 = rrFullSnap();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify([meta, full2]) });
    await nextTick();
    expect(mocks.replayers.length).toBe(2);
    expect(mocks.replayers[1].added).toEqual([meta, full2]);
  });

  it('加载窗口内 assist.nav → 在途底座随之清空(旧页残影不复活),新快照重新引导', async () => {
    const { m, sock } = await mountActive();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    // nav 落在 import 微任务窗口内:resetPageMirror 连在途底座一起清——旧页
    // 的底座已死,灌它只是给一个马上要销毁的画面续命。
    send(sock, { type: 'assist.nav', session_id: 's1', url: 'u' });
    await bootFlush();
    expect(mocks.replayers.length).toBe(0); // 被清空的在途底座不落地
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).not.toBeNull();

    // 导航后的新快照重新引导建 Replayer(nav 后 admin 侧必重发全量快照)
    const meta = rrMeta();
    const full2 = rrFullSnap();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify([meta, full2]) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(1);
    expect(mocks.replayers[0].added).toEqual([meta, full2]);
  });
});

// ⚠️ jsdom 不跑布局/Paint,transform/clip 的复合几何在本文件测不出(P3 终审
// Critical 即 1479 绿测放行的双重缩放+裁半页)——本块只钉「写了哪些样式值」,
// 真浏览器结构探针(getBoundingClientRect + elementFromPoint + 截图)是本
// 表面改几何时的强制验证步骤。
describe('AssistWatchPage P3 尺寸恢复 + 按宽缩放', () => {
  function stubClientWidth(el, width) {
    Object.defineProperty(el, 'clientWidth', { value: width, configurable: true });
  }

  it('底座注入完成即施加一次:iframe 属性+style 恢复 Meta 尺寸(0×0 塌缩修复本体)', async () => {
    const { m, sock } = await mountActive();
    const meta = rrMeta(); // 1000×700
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(meta) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    const rp = mocks.replayers[0];
    expect(rp.iframe.attrs.width).toBe('1000');
    expect(rp.iframe.attrs.height).toBe('700');
    expect(rp.iframe.style.width).toBe('1000px');
    expect(rp.iframe.style.height).toBe('700px');
  });

  it('Tab 切到 [页面](nextTick 后)重设尺寸并按容器宽缩放;0 宽容器 scale 庇护回 1', async () => {
    const { m, sock } = await mountActive();
    const meta = rrMeta();
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(meta) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    const rp = mocks.replayers[0];

    // jsdom 默认 clientWidth=0(等价 pane 隐藏态):scale 庇护回 1,尺寸恢复
    // 照常执行——塌缩修复不依赖容器量纲。
    m.el.querySelector('[data-testid="assist-watch-tab-page"]').click();
    await nextTick();
    await nextTick();
    expect(rp.wrapper.style.transform).toBe('');
    expect(rp.iframe.style.width).toBe('1000px');

    // 容器有量纲后(真实显示态):按宽缩放生效(transform 在 wrapper 层,
    // 终审 Fix 2 定案几何——mouse/mouseTail/iframe 同坐标系整体缩;wrapper
    // 布局恒 RAW Meta,缩放后布局占位+裁剪边界都在不变换的 sizer 层)
    const host = m.el.querySelector('[data-testid="assist-watch-page-host"]');
    const sizer = m.el.querySelector('[data-testid="assist-watch-page-sizer"]');
    expect(sizer).toBeTruthy();
    stubClientWidth(host, 500);
    m.el.querySelector('[data-testid="assist-watch-tab-terminal"]').click();
    await nextTick();
    m.el.querySelector('[data-testid="assist-watch-tab-page"]').click();
    await nextTick();
    await nextTick();
    expect(rp.wrapper.style.transform).toBe('scale(0.5)');
    expect(rp.wrapper.style.width).toBe('1000px');
    expect(rp.wrapper.style.height).toBe('700px');
    expect(sizer.style.width).toBe('500px');
    expect(sizer.style.height).toBe('350px');
    expect(sizer.style.overflow).toBe('hidden');
  });

  it('页面容器 ResizeObserver 触发 → 重设尺寸+跟随缩放(窗口 resize 同通道)', async () => {
    const { m, sock } = await mountActive();
    const meta = rrMeta();
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(meta) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    const rp = mocks.replayers[0];

    const host = m.el.querySelector('[data-testid="assist-watch-page-host"]');
    stubClientWidth(host, 2000);
    const ro = mocks.ro.instances.find((o) => o.el === host);
    expect(ro).toBeTruthy();
    const sizer = m.el.querySelector('[data-testid="assist-watch-page-sizer"]');
    ro.cb(); // 显隐/窗口变化都会触发 RO 回调
    await nextTick();
    expect(rp.wrapper.style.transform).toBe('scale(2)');
    expect(rp.wrapper.style.width).toBe('1000px'); // 布局恒 RAW Meta
    expect(sizer.style.height).toBe('1400px');
  });

  it('会话中 Meta 更新(admin 侧改了窗口)→ noteMetaDims 刷新 + 立即重施加布局(P3 评审 Fix 3)', async () => {
    const { m, sock } = await mountActive();
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrMeta()) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    const rp = mocks.replayers[0];

    const host = m.el.querySelector('[data-testid="assist-watch-page-host"]');
    stubClientWidth(host, 1000);
    m.el.querySelector('[data-testid="assist-watch-tab-page"]').click();
    await nextTick();
    await nextTick();
    expect(rp.wrapper.style.transform).toBe(''); // 1000/1000=1

    // admin 侧窗口变小 → 新 Meta(500×400):不切 Tab、不 resize 也要立即
    // 重施加(scale=2 + sizer 新缩放尺寸),不留旧缩放比到下一个触发点。
    const meta2 = rrMeta();
    meta2.data.width = 500;
    meta2.data.height = 400;
    const sizer = m.el.querySelector('[data-testid="assist-watch-page-sizer"]');
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(meta2) });
    await nextTick();
    expect(rp.wrapper.style.transform).toBe('scale(2)');
    expect(rp.wrapper.style.width).toBe('500px');
    expect(rp.wrapper.style.height).toBe('400px');
    expect(sizer.style.width).toBe('1000px');
    expect(sizer.style.height).toBe('800px');
    // 新 Meta 尺寸也写进了 iframe(尺寸真源跟随)
    expect(rp.iframe.style.width).toBe('500px');
  });

  it('mousemove 增量 → 自绘指针叠加层位移(F1:rrweb 自带指针 live 下不渲染)', async () => {
    const { m, sock } = await mountActive();
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrMeta()) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    const rp = mocks.replayers[0];
    const overlay = rp.wrapper.querySelector('[data-testid="assist-watch-page-mouse"]');
    expect(overlay).toBeTruthy(); // 构造成功即装配
    expect(overlay.style.display).toBe('none'); // 首个鼠标事件前隐藏

    send(sock, {
      type: 'assist.rr.event', session_id: 's1',
      data: JSON.stringify({ type: 3, timestamp: Date.now(), data: { source: 1, x: 300, y: 200 } }),
    });
    await nextTick();
    // 坐标=录制端文档坐标直写(wrapper transform 承担缩放,零换算)
    expect(overlay.style.left).toBe('300px');
    expect(overlay.style.top).toBe('200px');
    expect(overlay.style.display).toBe('block');

    // 按下态:MouseInteraction Down → boxShadow 切换
    send(sock, {
      type: 'assist.rr.event', session_id: 's1',
      data: JSON.stringify({ type: 3, timestamp: Date.now(), data: { source: 2, type: 2, x: 301, y: 201, id: 1 } }),
    });
    await nextTick();
    expect(overlay.style.left).toBe('301px');
    expect(overlay.style.boxShadow).toContain('rgba(37, 99, 235');
  });

  it('ViewportResize(source 4)→ 尺寸真源第二通道刷新 + 立即重施加布局(F2)', async () => {
    const { m, sock } = await mountActive();
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrMeta()) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    const rp = mocks.replayers[0];

    const host = m.el.querySelector('[data-testid="assist-watch-page-host"]');
    stubClientWidth(host, 1000);
    m.el.querySelector('[data-testid="assist-watch-tab-page"]').click();
    await nextTick();
    await nextTick();
    expect(rp.wrapper.style.transform).toBe(''); // 1000/1000=1

    // rrweb record 对窗口 resize 只发 ViewportResize 增量(type 3 source 4),
    // 不发新 Meta——观看端须认这条通道,否则 admin 改窗口后按旧尺寸缩放变形。
    const sizer = m.el.querySelector('[data-testid="assist-watch-page-sizer"]');
    send(sock, {
      type: 'assist.rr.event', session_id: 's1',
      data: JSON.stringify({ type: 3, timestamp: Date.now(), data: { source: 4, width: 2000, height: 900 } }),
    });
    await nextTick();
    expect(rp.wrapper.style.transform).toBe('scale(0.5)'); // 1000/2000
    expect(rp.wrapper.style.width).toBe('2000px');
    expect(rp.wrapper.style.height).toBe('900px');
    expect(sizer.style.width).toBe('1000px');
    expect(sizer.style.height).toBe('450px');
    expect(rp.iframe.style.width).toBe('2000px'); // 尺寸真源跟随
    // 非正数(残帧)不覆盖旧值——守卫与 Meta 同源
    send(sock, {
      type: 'assist.rr.event', session_id: 's1',
      data: JSON.stringify({ type: 3, timestamp: Date.now(), data: { source: 4, width: 0, height: 0 } }),
    });
    await nextTick();
    expect(rp.wrapper.style.width).toBe('2000px');
  });

  it('Replayer 构造抛异常 → 底座转回在途缓冲,新 FullSnapshot 到达重建成功(F3)', async () => {
    const { m, sock } = await mountActive();
    // 构造异常注入:mocks.rrwebConstructShouldThrow 开关(见 rrweb mock 工厂),
    // 一次性抛错后关闭——模拟畸形底座/瞬时 DOM 约束下 new Replayer 抛。
    mocks.rrwebConstructShouldThrow = true;
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrMeta()) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    expect(mocks.replayers.length).toBe(0); // 构造失败,无 Replayer
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).toBeTruthy(); // 占位仍在
    mocks.rrwebConstructShouldThrow = false;
    // 新底座到齐(Meta+FullSnapshot 同批:snapshot 帧数组载荷 = freshBase
    // 语义,整页导航重建/admin 重发的线上形态)→ 缓冲替换并重建成功。
    send(sock, {
      type: 'assist.rr.snapshot', session_id: 's1',
      data: JSON.stringify([rrMeta(), rrFullSnap()]),
    });
    await bootFlush();
    expect(mocks.replayers.length).toBe(1);
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).toBeNull();
  });

  it('iframe 塌缩残态(style 已被改写)在 Tab 切回时被整体重写回 Meta 尺寸', async () => {
    const { m, sock } = await mountActive();
    const meta = rrMeta();
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(meta) });
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    const rp = mocks.replayers[0];

    // 模拟塌缩残态(live E2E 实证形态):外部把 iframe style 改成 0 尺寸
    rp.iframe.style.width = '0px';
    rp.iframe.style.height = '0px';
    rp.iframe.attrs.width = '0';
    rp.iframe.attrs.height = '0';

    m.el.querySelector('[data-testid="assist-watch-tab-page"]').click();
    await nextTick();
    await nextTick();
    expect(rp.iframe.style.width).toBe('1000px');
    expect(rp.iframe.style.height).toBe('700px');
    expect(rp.iframe.attrs.width).toBe('1000');
    expect(rp.iframe.attrs.height).toBe('700');
  });
});

describe('AssistWatchPage P3 idle 态 Tab 条', () => {
  it('idle → Tab 条隐藏(无会话无 [页面] 可切);active → 恒在', async () => {
    const a = useAssist();
    a.state.value = 'idle';
    const m = await mountPage();
    await flushMicro();
    expect(m.el.querySelector('[data-testid="assist-watch-tab-page"]')).toBeNull();
    expect(m.el.querySelector('[data-testid="assist-watch-tab-terminal"]')).toBeNull();

    a.state.value = 'active';
    await nextTick();
    expect(m.el.querySelector('[data-testid="assist-watch-tab-page"]')).toBeTruthy();
    expect(m.el.querySelector('[data-testid="assist-watch-tab-terminal"]')).toBeTruthy();
  });

  it('正停在 [页面] 时落入 idle → activeTab 拨回 [终端](P3 评审 Fix 4:idle 死角)', async () => {
    const { a, m, sock } = await mountActive();
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await bootFlush();
    m.el.querySelector('[data-testid="assist-watch-tab-page"]').click();
    await nextTick();
    // 前置:确实停在 [页面]
    expect(m.el.querySelector('[data-testid="assist-watch-pane-page"]').style.display).not.toBe('none');

    a.state.value = 'idle';
    await nextTick();
    // Tab 条隐藏后 activeTab 不得停在 page:占位 pane 无页内退路(只剩顶栏返回)
    expect(m.el.querySelector('[data-testid="assist-watch-pane-terminal"]').style.display).not.toBe('none');
    expect(m.el.querySelector('[data-testid="assist-watch-pane-page"]').style.display).toBe('none');
    // idle 覆盖层(「无进行中的协助」)就在可见的终端 pane 上,退路完整
    expect(m.el.querySelector('[data-testid="assist-watch-none"]')).toBeTruthy();
  });
});
