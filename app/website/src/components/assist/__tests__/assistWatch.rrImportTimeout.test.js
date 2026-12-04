// 远程协助观看页 F1(审计 major):import 挂死保险丝。
// 动态 import 的 promise 永不落定时,rrwebLoading 停在在途态会同时冻死冷却
// 盖章与缓冲续入重拉两条恢复通道(占位层永久卡死)。修复=ensureRrwebLoading
// race 一条 10s 超时臂,超时落定走与立即失败同款语义:复位在途标记 + 记 5s
// 冷却 + 「超时」专属告警;import 本体的 then/catch 原样保留。
//
// 单文件单测试(与 rrImportFailure/Retry/CapEdge 的分文件约束同一理由,见
// assistWatchHarness.js 头注):本文件的挂死 import 刻意永不放行——这正是
// 审计描述的病灶形态(vitest 2.1.9 对在途 fetch 去重,永不落定的工厂 promise
// 使后续 import 全部拿到同一条在途 promise,工厂不再求值)。恢复路径(挂死
// →放行→模块迟到落定→原序 flush)在 assistWatch.rrImportRecovery.test.js
// 单独成弧。
import { describe, it, expect, vi, beforeEach, afterEach, afterAll } from 'vitest';
import { nextTick } from 'vue';

const mocks = vi.hoisted(() => ({
  termInstances: [],
  ro: { instances: [] },
  replayers: [],
  rrwebImportCalls: 0,
  // 挂死 promise 的放行句柄:本文件正常路径不消费(afterAll 统一放行,
  // 防止永不落定的 fetch 在文件拆除时把「Mock wasn't registered」类拒绝
  // 泄漏成 vitest unhandled rejection)。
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

// 挂死形态:工厂返回永不自行落定的 promise(放行句柄入 mocks.rrwebImportResolvers)。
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

// 文件拆除前放行挂死的工厂 promise(干净模块对象即可,组件已卸载,装模块
// 后无 flush 面):防在途 fetch 跨文件泄漏成 unhandled rejection。
afterAll(() => {
  for (const resolve of mocks.rrwebImportResolvers.splice(0)) {
    resolve({ Replayer: function RrwebAfterAllStub() {} });
  }
});

function timeoutWarnCount(spy) {
  return spy.mock.calls.filter(
    (args) => typeof args[0] === 'string' && args[0].includes('超时'),
  ).length;
}

describe('AssistWatchPage rrweb import 挂死·超时保险丝(F1)', () => {
  it('挂死 10s 超时兜底:失败同款恢复语义(冷却盖章)+ 不重评估工厂 + 冷却内续入不重拉 + 无重试风暴', async () => {
    vi.useFakeTimers();
    const { m, sock } = await mountActive();

    // 底座到达 → import 挂死(工厂求值 1 次)
    send(sock, { type: 'assist.rr.snapshot', session_id: 's1', data: JSON.stringify(rrFullSnap()) });
    await vi.advanceTimersByTimeAsync(0);
    expect(mocks.rrwebImportCalls).toBe(1);
    expect(mocks.replayers.length).toBe(0);
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).not.toBeNull();

    // 10s 无任何落定 → 超时保险丝先行落定,恰好一次:「超时」专属告警 +
    // 失败同款恢复语义(在途标记复位、冷却盖章——盖没盖由下面冷却内续入
    // 不重拉间接钉住);占位层仍在(模块未装),缓冲整段保留
    await vi.advanceTimersByTimeAsync(10000);
    expect(timeoutWarnCount(consoleWarnSpy)).toBe(1);
    expect(mocks.rrwebImportCalls).toBe(1); // 在途 promise 不被重新求值(病灶本体:同一卡死 promise 被 re-chain)
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).not.toBeNull();

    // 冷却内续入(超时戳后 0ms < 5s 冷却):不重拉,缓冲原样增长(无异常)
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrIncremental()) });
    await vi.advanceTimersByTimeAsync(0);
    expect(mocks.rrwebImportCalls).toBe(1);

    // 已 fire 的超时定时器被 catch 臂清除:再走 10s 无二次「超时」告警,
    // (此窗口内无新帧 → 无重拉 → 无新保险丝臂)也无其它告警面
    await vi.advanceTimersByTimeAsync(10000);
    expect(timeoutWarnCount(consoleWarnSpy)).toBe(1);

    // 过 5s 冷却:下一次续入重拉 import(恢复通道重新挂上;vitest 对在途
    // fetch 去重 → 工厂不再求值、promise 仍不落定 → 占位层与缓冲原样)
    send(sock, { type: 'assist.rr.event', session_id: 's1', data: JSON.stringify(rrIncremental()) });
    await vi.advanceTimersByTimeAsync(0);
    await nextTick();
    expect(mocks.rrwebImportCalls).toBe(1);
    expect(mocks.replayers.length).toBe(0);
    expect(m.el.querySelector('[data-testid="assist-watch-page-syncing"]')).not.toBeNull();
    expect(timeoutWarnCount(consoleWarnSpy)).toBe(1);
  });
});
