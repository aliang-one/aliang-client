import { afterEach, describe, expect, it, vi } from 'vitest';

// OpenViking apply 载荷 shaping 与记忆开关 apply(OpenViking 批次 1 spec §5.3):
// 这里锁住「什么情况下带请求体、带什么」——卡片测试 mock 了 agentApi,载荷成形
// 的逻辑只能在这里验。
vi.mock('../stores/auth', () => ({ syncUnauthenticatedAuthState: vi.fn() }));
vi.mock('./authFailure', () => ({ handleAuthenticationFailure: vi.fn() }));
vi.mock('./assistPrefix', () => ({ assistPrefix: () => '' }));

import { applyAgentMemorySettings, applyOpenVikingNow } from './agentApi';

const fetchMock = vi.fn(async () => ({
  ok: true,
  status: 200,
  json: async () => ({ code: 0, data: { wiring_state: 'ok' } }),
}));

function lastCall() {
  const [url, init] = fetchMock.mock.calls.at(-1);
  return { url, method: init.method, body: typeof init.body === 'string' ? JSON.parse(init.body) : undefined };
}

describe('applyOpenVikingNow 载荷成形(spec §5.3 请求体分类)', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockClear();
  });

  it('不传:不带请求体(「重试」=读 runtime 内存配置)', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyOpenVikingNow();
    expect(lastCall()).toEqual({ url: '/api/agent/openviking/apply', method: 'POST', body: undefined });
  });

  it('{ openviking: {...} }:载荷即真相,原样作为 openviking 段', async () => {
    vi.stubGlobal('fetch', fetchMock);
    const section = { enabled: true, mode: 'byo', endpoint: 'https://ov.example/mcp', api_key: 'k' };
    await applyOpenVikingNow({ openviking: section });
    expect(lastCall().body).toEqual({ openviking: section });
  });

  it('{ take_over: true }:只带接管意图,不带配置段', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyOpenVikingNow({ take_over: true });
    expect(lastCall().body).toEqual({ take_over: true });
  });

  it('载荷与接管同时出现:两样都带', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyOpenVikingNow({ take_over: true, openviking: { enabled: true } });
    expect(lastCall().body).toEqual({ take_over: true, openviking: { enabled: true } });
  });

  it('空段 / take_over 非 true:归入不带载荷', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyOpenVikingNow({ openviking: {} });
    expect(lastCall().body).toBeUndefined();
    await applyOpenVikingNow({ openviking: {}, take_over: false });
    expect(lastCall().body).toBeUndefined();
  });

  it('失败结果(HTTP 500 信封)抛错,由卡片红显', async () => {
    vi.stubGlobal('fetch', fetchMock);
    fetchMock.mockResolvedValueOnce({ ok: false, status: 500, json: async () => ({ code: 500, msg: 'managed 铸 key 未就绪' }) });
    await expect(applyOpenVikingNow()).rejects.toThrow('managed 铸 key 未就绪');
  });
});

describe('applyAgentMemorySettings(spec §5.3(b))', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockClear();
  });

  it('POST /api/agent/memory/apply,body 为 {memory_enabled}', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyAgentMemorySettings({ memory_enabled: false });
    expect(lastCall()).toEqual({ url: '/api/agent/memory/apply', method: 'POST', body: { memory_enabled: false } });
    await applyAgentMemorySettings({ memory_enabled: true });
    expect(lastCall().body).toEqual({ memory_enabled: true });
  });

  it('缺省 / null:Go 侧一律不改内存值(缺省键被 JSON 省略,null 原样发送)', async () => {
    vi.stubGlobal('fetch', fetchMock);
    await applyAgentMemorySettings();
    expect(lastCall().body).toEqual({});
    await applyAgentMemorySettings({ memory_enabled: null });
    expect(lastCall().body).toEqual({ memory_enabled: null });
  });
});
