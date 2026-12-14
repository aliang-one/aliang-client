// OpenVikingSettings 测试(2026-11-26 默认开翻转随批;2026-11-27 数据与隐私批增补
// purge 谓词;OpenViking 批次 1 spec §5.6/§8「vitest」重写状态区并补挂载用例)。
// 钉四组:
// ① 透传链:卡片载荷经 buildCustomerSavePatch 必须产出 openviking diff(翻转
//    前白名单漏键,保存 200 但永不落盘——Phase2 预存缺口,对抗评审坐实);
//    GET 回显 normalizeOpenVikingConfig 对后端 customer.openviking 段原样透出
//    (缺键=不挂键,后端 nil=默认开;非布尔 enabled 不进 patch 不清用户配置);
// ② 状态表每一行的渲染、「已暂停」徽标的叠加与条件、「平台托管」徽标;
// ③ 保存带载荷且 apply 失败后仍刷新状态;partial 不弹红框;重试不带载荷;接管;
// ④ purge 可见性谓词 openVikingPurgeAvailable:仅 BYO 激活态隐藏删除按钮,
//    关闭态/托管态一律可用(spec §5.6——关闭只停上传,云端已存数据靠按钮清)。
//
// 挂载用 createApp + jsdom 手法(仓内无 @vue/test-utils)。i18n 与 agentApi 必须
// mock:前者避免 locale 依赖,后者阻止 mounted 的真实网络请求。断言走 i18n 键名
// (mock t 原样回键,插值参数尾随拼接),不硬编码文案。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../../../i18n', () => ({
  useI18n: () => ({
    t: (k, params = {}) => (params && Object.keys(params).length ? `${k} ${Object.values(params).join(' ')}` : k),
  }),
}));

vi.mock('../../../composables/useErrorDialog', () => ({
  showErrorDialog: vi.fn(),
}));

vi.mock('../../../services/agentApi', () => ({
  getOpenVikingStatus: vi.fn(),
  applyOpenVikingNow: vi.fn(),
  purgeOpenViking: vi.fn(),
}));

import { createApp, h } from 'vue';
import { buildCustomerSavePatch } from '../../SettingsPage.vue';
import { normalizeOpenVikingConfig } from '../../../utils/agentCoreSettings';
import OpenVikingSettings, { openVikingPurgeAvailable } from './OpenVikingSettings.vue';
import { showErrorDialog } from '../../../composables/useErrorDialog';
import { getOpenVikingStatus, applyOpenVikingNow } from '../../../services/agentApi';

describe('SettingsPage openviking 透传链(卡片载荷→提交 patch)', () => {
  it('OpenVikingSettings 卡片载荷产出 openviking diff(关闭:enabled:false+保留 mode)', () => {
    // 卡片 off 态 save():{enabled:false, mode:'managed', endpoint:'', api_key:''}
    const patch = buildCustomerSavePatch(
      { openviking: { enabled: false, mode: 'managed', endpoint: '', api_key: '' } },
      {}
    );
    expect(patch.openviking).toEqual({ enabled: false, mode: 'managed' });
  });

  it('BYO 载荷四键全量 diff(managed→byo+endpoint+api_key)', () => {
    const patch = buildCustomerSavePatch(
      { openviking: { enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'sk-x' } },
      { openviking: { enabled: false, mode: 'managed' } }
    );
    expect(patch.openviking).toEqual({
      enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'sk-x'
    });
  });

  it('其余卡载荷(代理三段)不得把 openviking 段归零(父层合并兜底)', () => {
    const current = {
      proxy: { enable: true, type: 'ssh', server: 'old:22' },
      openviking: { enabled: false, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'sk-x' }
    };
    const patch = buildCustomerSavePatch(
      { proxy: { enable: true, type: 'http', server: 'new:8080' }, ai_rules: {}, proxy_rules: [] },
      current
    );
    expect(patch.openviking).toBeUndefined();
    expect(patch.proxy.server).toBe('new:8080');
  });

  it('GET 回显形态白名单透传:已知段原样出、缺段/异形=undefined(不挂键)', () => {
    expect(normalizeOpenVikingConfig({
      enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'k'
    })).toEqual({
      enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'k'
    });
    expect(normalizeOpenVikingConfig(undefined)).toBeUndefined();
    // mode 空白不产出(enabled 空缺时全空段不进 patch,后端 nil=默认开)
    expect(normalizeOpenVikingConfig({ mode: '  ' })).toBeUndefined();
  });

  it('非布尔 enabled / 未知形态不进 patch(三态;不清用户配置)', () => {
    expect(normalizeOpenVikingConfig({ enabled: 'yes' })).toBeUndefined();
    expect(normalizeOpenVikingConfig(null)).toBeUndefined();
    expect(normalizeOpenVikingConfig({ mode: 'managed' })).toEqual({ mode: 'managed' });
  });
});

describe('openVikingPurgeAvailable(spec §5.6:仅 status.enabled && status.mode === byo 时隐藏)', () => {
  it('BYO 激活态隐藏', () => {
    expect(openVikingPurgeAvailable({ enabled: true, mode: 'byo' })).toBe(false);
  });
  it('关闭态可用(唯一删除通道)——即使保存模式为自带', () => {
    expect(openVikingPurgeAvailable({ enabled: false, mode: 'byo' })).toBe(true);
  });
  it('托管态可用', () => {
    expect(openVikingPurgeAvailable({ enabled: true, mode: 'managed' })).toBe(true);
  });
});

// —— 挂载用例 ——

// statusFixture 仪表盘卡读点全集(OpenVikingStatus 契约),默认是一条「已接线」的绿。
function statusFixture(over = {}) {
  return {
    enabled: true,
    mode: 'managed',
    registered: true,
    probe_healthy: true,
    probe_fails: 0,
    byo_detected: false,
    byo_surface: '',
    wiring_state: 'ok',
    last_attempt_at: '',
    last_ok_at: '2026-12-06T00:00:00Z',
    last_error: '',
    memory_enabled: true,
    capture_paused_by_memory: false,
    capture_ok: 0,
    capture_failed: 0,
    capture_unproductive: 0,
    capture_last_at: '',
    capture_last_error: '',
    capture_last_outcome: '',
    ...over,
  };
}

// 微任务冲刷 + 一个宏任务兜底:mounted → loadStatus 的 await 链要在断言前落定。
async function flush(rounds = 12) {
  for (let i = 0; i < rounds; i += 1) await Promise.resolve();
  await new Promise((resolve) => setTimeout(resolve, 0));
}

const mountedApps = [];

function mountCard(config = { openviking: { enabled: true, mode: 'managed' } }, listeners = {}) {
  const el = document.createElement('div');
  const app = createApp({
    render: () => h(OpenVikingSettings, { config, loading: false, saving: false, ...listeners }),
  });
  app.mount(el);
  mountedApps.push(app);
  return el;
}

function stateText(el) {
  const node = el.querySelector('[data-testid="openviking-state"]');
  return node ? node.textContent.replace(/\s+/g, ' ').trim() : '';
}

function auxTexts(el) {
  return [...el.querySelectorAll('[data-testid="openviking-status-aux"]')].map((n) => n.textContent.trim());
}

function statusAreaText(el) {
  const node = el.querySelector('[data-testid="openviking-status"]');
  return node ? node.textContent.replace(/\s+/g, ' ').trim() : '';
}

function click(el, testid) {
  const node = el.querySelector(`[data-testid="${testid}"]`);
  if (!node) throw new Error(`missing node ${testid}`);
  node.click();
}

function setRadio(el, value) {
  const input = el.querySelector(`[data-testid="openviking-mode-${value}"]`);
  if (!input) throw new Error(`missing radio ${value}`);
  input.checked = true;
  input.dispatchEvent(new Event('change'));
}

function setInput(el, testid, value) {
  const input = el.querySelector(`[data-testid="${testid}"]`);
  if (!input) throw new Error(`missing input ${testid}`);
  input.value = value;
  input.dispatchEvent(new Event('input'));
}

beforeEach(() => {
  vi.mocked(getOpenVikingStatus).mockReset();
  vi.mocked(applyOpenVikingNow).mockReset();
  vi.mocked(showErrorDialog).mockClear();
  vi.stubGlobal('confirm', vi.fn(() => true));
});

afterEach(() => {
  // 卸载全部挂载实例:清掉 apply 之后 6 秒延迟刷新的定时器
  while (mountedApps.length) mountedApps.pop().unmount();
  vi.unstubAllGlobals();
});

describe('OpenVikingSettings 状态表(spec §5.6,自上而下首个命中,一律取 status.*)', () => {
  const rows = [
    { name: '已关闭+清理未完成 → 红', over: { enabled: false, wiring_state: 'off', last_error: '清理未完成: x' }, state: 'openViking_stateOffDirty', tone: 'bg-red-50', aux: ['清理未完成: x'], retry: true },
    { name: '已关闭 → 灰', over: { enabled: false, wiring_state: 'off' }, state: 'openViking_statusOff', tone: 'bg-slate-100', retry: false },
    { name: 'byo(registry) → 琥珀+接管', over: { wiring_state: 'byo', byo_surface: 'registry' }, state: 'openViking_stateByo', tone: 'bg-amber-50', aux: ['openViking_byoRegistryNote'], retry: false, takeOver: true },
    { name: 'byo(claude) → 琥珀+接管', over: { wiring_state: 'byo', byo_surface: 'claude' }, state: 'openViking_stateByo', tone: 'bg-amber-50', aux: ['openViking_byoClaudeNote'], takeOver: true },
    { name: 'idle → 灰+重试', over: { wiring_state: 'idle' }, state: 'openViking_stateIdle', tone: 'bg-slate-100', retry: true },
    { name: 'failed → 红+原因+上次尝试+重试', over: { wiring_state: 'failed', last_error: 'managed 铸 key 未就绪', last_attempt_at: '2026-12-06T01:00:00Z' }, state: 'openViking_stateFailed', tone: 'bg-red-50', aux: ['managed 铸 key 未就绪', 'openViking_attemptAt 2026-12-06T01:00:00Z'], retry: true },
    { name: 'partial → 琥珀+原因+重试', over: { wiring_state: 'partial', last_error: 'claude 条目写入失败' }, state: 'openViking_statePartial', tone: 'bg-amber-50', aux: ['claude 条目写入失败'], retry: true },
    { name: 'partial+claude 提示态 → 琥珀+原因+未改写提示+接管', over: { wiring_state: 'partial', last_error: 'codex 块同步失败', byo_surface: 'claude' }, state: 'openViking_statePartial', tone: 'bg-amber-50', aux: ['codex 块同步失败', 'openViking_byoClaudeNote'], retry: true, takeOver: true },
    { name: 'ok 且连败≥3 → 红服务不可达', over: { probe_fails: 3, probe_healthy: false }, state: 'openViking_stateUnreachable 3', tone: 'bg-red-50', stats: true },
    { name: 'ok 且未健康 → 灰探测中', over: { probe_healthy: false }, state: 'openViking_stateProbing', tone: 'bg-slate-100', stats: true },
    { name: 'ok → 绿已接线+接线于+沉淀统计', over: {}, state: 'openViking_stateWired', tone: 'bg-emerald-100', aux: ['openViking_wiredAt 2026-12-06T00:00:00Z'], stats: true },
    { name: 'ok+claude 提示态 → 绿+未改写提示+接管', over: { byo_surface: 'claude' }, state: 'openViking_stateWired', aux: ['openViking_byoClaudeNote'], takeOver: true, stats: true },
    { name: 'ok+last_error → 最近一次刷新失败', over: { last_error: 'credential endpoint status 503' }, state: 'openViking_stateWired', aux: ['openViking_refreshFailed credential endpoint status 503'], stats: true },
    { name: 'ok+未产出 → 最近一次服务端未产出记忆', over: { capture_last_outcome: 'unproductive' }, state: 'openViking_stateWired', aux: ['openViking_captureUnproductive'], stats: true },
    { name: '旧 runtime(无 wiring_state)→ 灰需升级,无重试无接管', over: { wiring_state: '' }, state: 'openViking_stateLegacy', tone: 'bg-slate-100', retry: false, takeOver: false },
  ];
  for (const row of rows) {
    it(row.name, async () => {
      getOpenVikingStatus.mockResolvedValue(statusFixture(row.over));
      const el = mountCard();
      await flush();
      const text = stateText(el);
      if (row.tone) {
        const node = el.querySelector('[data-testid="openviking-state"]');
        expect(node.className).toContain(row.tone);
      }
      if (row.state === 'openViking_stateUnreachable 3') {
        expect(text).toBe('openViking_stateUnreachable 3');
      } else {
        expect(text).toBe(row.state);
      }
      for (const a of row.aux || []) expect(auxTexts(el)).toContain(a);
      expect(!!el.querySelector('[data-testid="openviking-retry"]')).toBe(!!row.retry);
      expect(!!el.querySelector('[data-testid="openviking-takeover"]')).toBe(!!row.takeOver);
      expect(!!el.querySelector('[data-testid="openviking-capture-stats"]')).toBe(!!row.stats);
    });
  }

  it('沉淀统计渲染计数与最近时间,失败原因并列', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({
      capture_ok: 5, capture_failed: 2, capture_unproductive: 1,
      capture_last_at: '2026-12-06T02:00:00Z', capture_last_error: 'remember status 502',
    }));
    const el = mountCard();
    await flush();
    const stats = el.querySelector('[data-testid="openviking-capture-stats"]').textContent;
    expect(stats).toContain('openViking_captureStats 5 2 1');
    expect(stats).toContain('openViking_captureLastAt 2026-12-06T02:00:00Z');
    expect(stats).toContain('openViking_captureLastFailed remember status 502');
  });

  it('「平台托管」徽标仅在托管模式渲染', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ mode: 'managed' }));
    let el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-managed-badge"]')).not.toBeNull();
    getOpenVikingStatus.mockResolvedValue(statusFixture({ mode: 'byo' }));
    el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-managed-badge"]')).toBeNull();
  });
});

describe('「已暂停」独立徽标', () => {
  const overlayRows = [
    { name: '绿 ok', over: {} },
    { name: 'partial', over: { wiring_state: 'partial', last_error: 'x' } },
    { name: '探测中', over: { probe_healthy: false } },
    { name: '服务不可达', over: { probe_fails: 3, probe_healthy: false } },
  ];
  for (const row of overlayRows) {
    it(`叠加在「${row.name}」行`, async () => {
      getOpenVikingStatus.mockResolvedValue(statusFixture({ ...row.over, capture_paused_by_memory: true }));
      const el = mountCard();
      await flush();
      expect(el.querySelector('[data-testid="openviking-paused-badge"]').textContent).toBe('openViking_pausedBadge');
      expect(statusAreaText(el)).toContain('openViking_memorySwitchOffNote');
    });
  }
  const noOverlayRows = [
    { name: 'byo', over: { wiring_state: 'byo', byo_surface: 'registry' } },
    { name: 'failed', over: { wiring_state: 'failed', last_error: 'x' } },
    { name: 'idle', over: { wiring_state: 'idle' } },
    { name: '已关闭', over: { enabled: false, wiring_state: 'off' } },
  ];
  for (const row of noOverlayRows) {
    it(`不叠加在「${row.name}」行`, async () => {
      getOpenVikingStatus.mockResolvedValue(statusFixture({ ...row.over, capture_paused_by_memory: true }));
      const el = mountCard();
      await flush();
      expect(el.querySelector('[data-testid="openviking-paused-badge"]')).toBeNull();
    });
  }
  it('徽标条件:capture_paused_by_memory 为假时不显示(即使别处看着像暂停)', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ capture_paused_by_memory: false, memory_enabled: true }));
    const el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-paused-badge"]')).toBeNull();
  });
});

describe('删除云端记忆按钮与成对提示', () => {
  it('关闭态但保存模式为自带:按钮仍可见,提示不出现', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ enabled: false, mode: 'byo', wiring_state: 'off' }));
    const el = mountCard({ openviking: { enabled: false, mode: 'byo' } });
    await flush();
    expect(el.querySelector('[data-testid="openviking-purge"]')).not.toBeNull();
    expect(el.querySelector('[data-testid="openviking-purge-byo-hint"]')).toBeNull();
  });
  it('已启用且卡片为自带:按钮隐藏,只出现成对提示', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ enabled: true, mode: 'byo', wiring_state: 'ok' }));
    const el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-purge"]')).toBeNull();
    expect(el.querySelector('[data-testid="openviking-purge-byo-hint"]').textContent).toContain('openViking_purgeByoHint');
  });
  it('托管态:按钮可见,提示不出现', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ enabled: true, mode: 'managed' }));
    const el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-purge"]')).not.toBeNull();
    expect(el.querySelector('[data-testid="openviking-purge-byo-hint"]')).toBeNull();
  });
});

describe('保存 / 重试 / 接管', () => {
  it('保存:先 emit save,随即带同一份载荷 apply;apply 失败后仍刷新状态并红显', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture());
    applyOpenVikingNow.mockRejectedValue(new Error('managed 铸 key 未就绪:未登录,等待登录后重试'));
    const onSave = vi.fn();
    const el = mountCard({ openviking: { enabled: true, mode: 'managed' } }, { onSave });
    await flush();
    expect(getOpenVikingStatus).toHaveBeenCalledTimes(1); // mounted
    setRadio(el, 'byo');
    await nextTickFlush();
    setInput(el, 'openviking-endpoint', 'https://ov.example/mcp');
    setInput(el, 'openviking-api-key', 'sk-x');
    click(el, 'openviking-save');
    await flush();
    const payload = { enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'sk-x' };
    // 载荷 = {...config, openviking: payload}(父层合并兜底形态)
    expect(onSave).toHaveBeenCalledWith({ openviking: payload });
    expect(applyOpenVikingNow).toHaveBeenCalledWith({ openviking: payload });
    expect(showErrorDialog).toHaveBeenCalledWith('openViking_applyFailed:managed 铸 key 未就绪:未登录,等待登录后重试');
    // 无论 apply 成败都刷新状态:mounted 一次 + 保存后一次
    expect(getOpenVikingStatus).toHaveBeenCalledTimes(2);
  });
  it('partial 不弹红框(apply 返回 200)', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture());
    applyOpenVikingNow.mockResolvedValue(statusFixture({ wiring_state: 'partial' }));
    const el = mountCard();
    await flush();
    setRadio(el, 'off');
    await nextTickFlush();
    click(el, 'openviking-save');
    await flush();
    expect(showErrorDialog).not.toHaveBeenCalled();
    expect(getOpenVikingStatus).toHaveBeenCalledTimes(2);
  });
  it('重试:不带载荷', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ wiring_state: 'failed', last_error: 'x' }));
    applyOpenVikingNow.mockResolvedValue(statusFixture());
    const el = mountCard();
    await flush();
    click(el, 'openviking-retry');
    await flush();
    expect(applyOpenVikingNow).toHaveBeenCalledWith();
    expect(getOpenVikingStatus).toHaveBeenCalledTimes(2);
  });
  it('接管按钮的出现条件:enabled 且 byo_surface 非空', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ wiring_state: 'byo', byo_surface: 'registry' }));
    let el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-takeover"]')).not.toBeNull();
    getOpenVikingStatus.mockResolvedValue(statusFixture({ wiring_state: 'ok' }));
    el = mountCard();
    await flush();
    expect(el.querySelector('[data-testid="openviking-takeover"]')).toBeNull();
  });
  it('表单未保存时禁用并提示先保存', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ wiring_state: 'byo', byo_surface: 'claude' }));
    const el = mountCard();
    await flush();
    const btn = el.querySelector('[data-testid="openviking-takeover"]');
    expect(btn.disabled).toBe(false); // 表单与已保存配置一致
    setRadio(el, 'byo');
    await nextTickFlush();
    expect(btn.disabled).toBe(true);
    expect(el.querySelector('[data-testid="openviking-takeover-dirty-hint"]').textContent).toContain('openViking_takeOverDirtyHint');
  });
  it('二次确认后才带 take_over 调 apply,随后刷新状态', async () => {
    getOpenVikingStatus.mockResolvedValue(statusFixture({ wiring_state: 'byo', byo_surface: 'claude' }));
    applyOpenVikingNow.mockResolvedValue(statusFixture());
    const el = mountCard();
    await flush();
    window.confirm.mockReturnValueOnce(false);
    click(el, 'openviking-takeover');
    await flush();
    expect(applyOpenVikingNow).not.toHaveBeenCalled();
    expect(window.confirm).toHaveBeenCalledWith('openViking_takeOverConfirm');
    window.confirm.mockReturnValueOnce(true);
    click(el, 'openviking-takeover');
    await flush();
    expect(applyOpenVikingNow).toHaveBeenCalledWith({ take_over: true });
    // 取消那一次不刷新;确认后刷新一次:mounted 1 + 接管后 1
    expect(getOpenVikingStatus).toHaveBeenCalledTimes(2);
  });
});

async function nextTickFlush() {
  await flush(4);
}
