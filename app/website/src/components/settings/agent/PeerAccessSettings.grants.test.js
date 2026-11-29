// peer_grants 仪表盘 API 客户端与组件形状测试(Phase 2 互传语义统一,
// 2026-11-29)。grants 管理区挂 PeerAccessSettings 尾部;仓内无 @vue/test-utils,
// 挂载/断言手法照 PeerAccessSettings.test.js(createApp+jsdom,agentApi 全 mock,
// i18n mock t 原样回键)。

import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../../../i18n', () => ({ useI18n: () => ({ t: (k) => k }) }));
vi.mock('../../../composables/useErrorDialog', () => ({ showErrorDialog: vi.fn() }));

vi.mock('../../../services/agentApi', () => ({
  getPeerMCPStatus: vi.fn(async () => ({ targets: [] })),
  setPeerMCPRegistration: vi.fn(async () => ({ targets: [] })),
  getPeerDeviceGates: vi.fn(),
  setPeerDeviceGates: vi.fn(),
  getPeerGrants: vi.fn(),
  putPeerGrant: vi.fn(),
  revokePeerGrant: vi.fn(),
  getPeerDevices: vi.fn(),
}));

import { createApp, h } from 'vue';
import PeerAccessSettings from './PeerAccessSettings.vue';
import { showErrorDialog } from '../../../composables/useErrorDialog';
import {
  getPeerDeviceGates,
  getPeerGrants,
  putPeerGrant,
  revokePeerGrant,
  getPeerDevices
} from '../../../services/agentApi';

const baseProps = { config: { peer_mcp: { enable: true } } };

async function flush(rounds = 10) {
  for (let i = 0; i < rounds; i += 1) {
    await Promise.resolve();
    // Vue 的响应式 DOM 更新走微任务队列的下一拍,穿插 setTimeout 确保渲染 flush。
    await new Promise((r) => setTimeout(r, 0));
  }
}

function mountComp(props = {}) {
  const el = document.createElement('div');
  const app = createApp({ render: () => h(PeerAccessSettings, { ...baseProps, ...props }) });
  app.mount(el);
  return el;
}

beforeEach(() => {
  getPeerDeviceGates.mockReset();
  getPeerGrants.mockReset();
  putPeerGrant.mockReset();
  revokePeerGrant.mockReset();
  getPeerDevices.mockReset();
  vi.mocked(showErrorDialog).mockClear();
});

describe('peer grants 管理区', () => {
  it('读成功 → 渲染 caller 行,transfer 勾选如实反映 scopes', async () => {
    getPeerDeviceGates.mockResolvedValue({ peer_exec_enabled: true, peer_fetch_enabled: true });
    getPeerGrants.mockResolvedValue({
      device_id: 'dev-1',
      grants: [{ caller_device_id: 'dev-a', scopes: ['exec', 'transfer'], granted_at: '2026-11-29T00:00:00Z' }]
    });
    getPeerDevices.mockResolvedValue({ devices: [{ id: 'dev-a', name: 'Mac-A' }] });
    const el = mountComp();
    await flush();
    expect(getPeerGrants).toHaveBeenCalledTimes(1);
    const box = el.querySelector('input[data-testid="peer-grant-scope-transfer-dev-a"]');
    expect(box).toBeTruthy();
    expect(box.checked).toBe(true);
    const fetchBox = el.querySelector('input[data-testid="peer-grant-scope-fetch-dev-a"]');
    expect(fetchBox.checked).toBe(false);
  });

  it('grants 读失败 → 管理区置灰不假装空列表,弹窗报错', async () => {
    getPeerDeviceGates.mockResolvedValue({ peer_exec_enabled: true, peer_fetch_enabled: true });
    getPeerGrants.mockRejectedValue(new Error('503 database_unavailable'));
    const el = mountComp();
    await flush();
    expect(showErrorDialog).toHaveBeenCalledWith(expect.stringContaining('peerGrants_loadFailed'));
    expect(el.querySelector('input[data-testid="peer-grant-scope-transfer-dev-a"]')).toBeNull();
  });

  it('勾 transfer scope → PUT caller+三 scope 形状', async () => {
    getPeerDeviceGates.mockResolvedValue({ peer_exec_enabled: true, peer_fetch_enabled: true });
    getPeerGrants.mockResolvedValue({ device_id: 'dev-1', grants: [{ caller_device_id: 'dev-a', scopes: ['exec'] }] });
    getPeerDevices.mockResolvedValue({ devices: [{ id: 'dev-a', name: 'Mac-A' }] });
    putPeerGrant.mockResolvedValue({ device_id: 'dev-1', caller_device_id: 'dev-a', scopes: ['exec', 'transfer'] });
    const el = mountComp();
    await flush();
    const box = el.querySelector('input[data-testid="peer-grant-scope-transfer-dev-a"]');
    box.checked = true;
    box.dispatchEvent(new Event('change'));
    await flush();
    expect(putPeerGrant).toHaveBeenCalledWith('dev-a', ['exec', 'transfer']);
  });

  it('撤销 caller → 确认后 DELETE,行消失', async () => {
    getPeerDeviceGates.mockResolvedValue({ peer_exec_enabled: true, peer_fetch_enabled: true });
    getPeerGrants.mockResolvedValue({ device_id: 'dev-1', grants: [{ caller_device_id: 'dev-a', scopes: ['exec'] }] });
    getPeerDevices.mockResolvedValue({ devices: [{ id: 'dev-a', name: 'Mac-A' }] });
    revokePeerGrant.mockResolvedValue({ device_id: 'dev-1', caller_device_id: 'dev-a', revoked: true });
    const el = mountComp();
    await flush();
    el.querySelector('button[data-testid="peer-grant-revoke-dev-a"]').click();
    await flush();
    expect(revokePeerGrant).toHaveBeenCalledWith('dev-a');
    expect(el.querySelector('input[data-testid="peer-grant-scope-transfer-dev-a"]')).toBeNull();
  });
});
