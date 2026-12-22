// SYNC-13 / 快赢 #8:空闲连接周期探针的判定谓词。纯函数,不触达 composable。
import { describe, it, expect } from 'vitest';
import {
  shouldIdleProbeAiSocket,
  AI_SOCKET_IDLE_PROBE_MS,
} from './useAliangChat';

describe('shouldIdleProbeAiSocket', () => {
  it('socket OPEN 且空闲满阈值才探;空闲不足 / 非 OPEN / 已 dispose 都不探', () => {
    expect(shouldIdleProbeAiSocket({ disposed: false, readyState: 1, idleMs: AI_SOCKET_IDLE_PROBE_MS })).toBe(true);
    expect(shouldIdleProbeAiSocket({ disposed: false, readyState: 1, idleMs: AI_SOCKET_IDLE_PROBE_MS - 1 })).toBe(false);
    // CONNECTING(0)/CLOSING(2)/CLOSED(3)/无 socket:交给 onclose/建连路径,不探
    for (const readyState of [0, 2, 3, undefined]) {
      expect(shouldIdleProbeAiSocket({ disposed: false, readyState, idleMs: 10 * AI_SOCKET_IDLE_PROBE_MS })).toBe(false);
    }
    expect(shouldIdleProbeAiSocket({ disposed: true, readyState: 1, idleMs: 10 * AI_SOCKET_IDLE_PROBE_MS })).toBe(false);
  });

  it('idleMs 非有限数(刚挂载、从未收帧)视为不探,不会一上来就打 ping', () => {
    expect(shouldIdleProbeAiSocket({ disposed: false, readyState: 1, idleMs: NaN })).toBe(false);
    expect(shouldIdleProbeAiSocket({ disposed: false, readyState: 1, idleMs: undefined })).toBe(false);
  });
});
