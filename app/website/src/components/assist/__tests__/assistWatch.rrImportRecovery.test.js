// 远程协助观看页 F1(审计 major)恢复弧:挂死 import 的模块迟到落定后,
// 页面镜像按原序 flush 恢复(pageReady 翻真),成功臂无任何错误面。
//
// 单文件单测试(harness 头注同款理由):vi.mock 工厂返回永不自行落定的
// promise 时,vitest 2.1.9 对在途 fetch 去重——所有 import 拿到同一条在途
// promise,放行句柄(resolver)一并落定全部在途 import。放行走真实时钟
// 轮询等待(vitest 的 mock 握手要跨环境事件,须真实事件轮才能走完)。
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { nextTick } from 'vue';

const mocks = vi.hoisted(() => ({
  termInstances: [],
  ro: { instances: [] },
  replayers: [],
  rrwebImportCalls: 0,
  // 挂死 promise 的放行句柄:测试主体 shift() 取出并传入模块对象。
  rrwebImportResolvers: [],
}));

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

// 挂死开局:工厂返回永不自行落定的 promise;测试手动放行成模块对象。
vi.mock('rrweb', () => {
  mocks.rrwebImportCalls += 1;
  return new Promise((resolve) => { mocks.rrwebImportResolvers.push(resolve); });
});

const api = vi.hoisted(() => ({
  getAssistGates: vi.fn(),
  getAssistSession: vi.fn(),
  requestAssist: vi.fn(),
  cancelAssist: vi.fn(),
  endAssist: vi.fn(),
}));
vi.mock('../../../services/agentApi', () => api);

import { resetForTests } from '../../../composables/useAssist';
import {
  FakeWebSocket, currentPage, snap, mountActive, unmountAll, send,
  rrFullSnap, rrIncremental,
} from './assistWatchHarness';

let consoleWarnSpy = null;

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
  consoleWarnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});
});

afterEach(() => {
  vi.useRealTimers();
  consoleWarnSpy.mockRestore();
  consoleWarnSpy = null;
  unmountAll();
  resetForTests();
  document.body.innerHTML = '';
  delete global.ResizeObserver;
});

describe('AssistWatchPage rrweb import 挂死·迟到落定恢复(F1)', () => {
  it('9s 内不误报超时;模块迟到落定按原序 flush 恢复 pageReady;成功臂零错误面且增量继续可用', async () => {
    vi.useFakeTimers();
    const { m, sock } = await mountActive();

    // 底座到达 → import 挂死
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await vi.advanceTimersByTimeAsync(0);
    expect(mocks.rrwebImportCalls).toBe(1);
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).not.toBeNull();

    // 快进到 9s(贴着 10s 阈值内侧):慢管道仍未落定,不得误报超时
    await vi.advanceTimersByTimeAsync(9000);
    expect(consoleWarnSpy.mock.calls.filter(
      (args) => typeof args[0] === 'string' && args[0].includes('超时'),
    ).length).toBe(0);
    expect(mocks.rrwebImportCalls).toBe(1);

    // 管道吐出模块:切回真实时钟放行(vitest mock 握手须真实事件轮),
    // 真实 sleep 轮询等所有在途 import 一起落定 → 装模块 + 原序 flush
    vi.useRealTimers();
    const resolver = mocks.rrwebImportResolvers.shift();
    expect(resolver).toBeTruthy();
    resolver({
      Replayer: class {
        constructor(initialEvents, config) {
          this.initialEvents = initialEvents;
          this.config = config;
          this.added = [];
          this.iframe = { attrs: {}, style: {}, setAttribute() {} };
          this.wrapper = document.createElement('div');
          mocks.replayers.push(this);
        }
        startLive() {}
        addEvent(ev) { this.added.push(ev); }
        destroy() {}
      },
    });
    for (let i = 0; i < 100 && mocks.replayers.length === 0; i += 1) {
      await new Promise((r) => setTimeout(r, 20));
    }
    await nextTick();
    // 缓冲(合成 Meta + 快照)按到达序注入,占位层让位真画面
    expect(mocks.replayers.length).toBe(1);
    const rp = mocks.replayers[0];
    expect(rp.added.length).toBe(2);
    expect(rp.added[0].type).toBe(4);
    expect(rp.added[1].type).toBe(2);
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).toBeNull();

    // 成功臂零错误面:再等 300ms 真实时钟,无「超时」也无任何告警,画面状态不回退
    const warnCountBefore = consoleWarnSpy.mock.calls.length;
    await new Promise((r) => setTimeout(r, 300));
    expect(consoleWarnSpy.mock.calls.length).toBe(warnCountBefore);
    expect(mocks.replayers.length).toBe(1);

    // 恢复后增量照常注入(race 包装不改变成功路径行为)
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrIncremental()) });
    await new Promise((r) => setTimeout(r, 20));
    await nextTick();
    expect(rp.added.length).toBe(3);
    expect(rp.added[2].type).toBe(3);
  });
});
