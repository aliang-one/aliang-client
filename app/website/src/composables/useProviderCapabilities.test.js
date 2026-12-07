// RUN-08 能力矩阵(网页侧):矩阵缺席/未加载按支持渲染;加载后按 provider 查单项,
// 不支持带原因;别名归一;请求失败不抛、不锁 UI。
import { beforeEach, describe, expect, it, vi } from 'vitest';

const getAgentCapabilities = vi.fn();
vi.mock('../services/agentApi', () => ({
  getAgentCapabilities: (...args) => getAgentCapabilities(...args),
}));

// 模块级缓存(loaded/providers)是单例:每个用例 resetModules 后动态 import 拿新实例。
async function fresh() {
  vi.resetModules();
  return import('./useProviderCapabilities');
}

describe('useProviderCapabilities', () => {
  beforeEach(() => {
    getAgentCapabilities.mockReset();
    // 模块级缓存:每个用例前用 resetModules 重载,拿到干净的 loaded/providers。
    vi.resetModules();
  });

  it('未加载 / 缺席 / 未知 provider:一律按支持渲染', async () => {
    const { useProviderCapabilities } = await fresh();
    const { capability, loadProviderCapabilities } = useProviderCapabilities();
    expect(capability('agentcore', 'effort')).toMatchObject({ supported: true, known: false });
    getAgentCapabilities.mockResolvedValue({ providers: [] });
    await loadProviderCapabilities();
    expect(capability('agentcore', 'effort')).toMatchObject({ supported: true, known: false });
    expect(capability('opencode', 'effort').supported).toBe(true);
  });

  it('加载后按 provider 查单项:不支持带原因,支持不带;别名归一;可用性透传', async () => {
    getAgentCapabilities.mockResolvedValue({
      providers: [{
        provider: 'codex',
        display_name: 'Codex',
        available: false,
        unavailable_reason: '未检测到 Codex 命令行工具（codex）',
        capabilities: {
          subagents: { supported: false, reason: 'Codex 内核没有子 agent 派发能力' },
          effort: { supported: true },
        },
      }],
    });
    const { useProviderCapabilities } = await fresh();
    const { capability, loadProviderCapabilities } = useProviderCapabilities();
    await loadProviderCapabilities();
    expect(capability('codex', 'subagents')).toEqual({
      supported: false, reason: 'Codex 内核没有子 agent 派发能力', known: true,
      available: false, unavailableReason: '未检测到 Codex 命令行工具（codex）',
    });
    expect(capability('codex', 'effort')).toMatchObject({ supported: true, known: true, reason: '' });
    // 其它 provider 不在矩阵里:按支持(known=false)
    expect(capability('agentcore', 'subagents')).toMatchObject({ supported: true, known: false });
  });

  it('请求失败:吞掉、不抛、保持「支持」', async () => {
    getAgentCapabilities.mockRejectedValue(new Error('500'));
    const { useProviderCapabilities } = await fresh();
    const { capability, loadProviderCapabilities, loaded } = useProviderCapabilities();
    await expect(loadProviderCapabilities()).resolves.toBeDefined();
    expect(loaded.value).toBe(false);
    expect(capability('agentcore', 'image_input').supported).toBe(true);
  });
});
