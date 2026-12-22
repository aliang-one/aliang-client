// RUN-08:composer 的推理力度 chip 按内核能力矩阵禁用并给出原因(不支持时);
// 支持时照常可点。
import { afterEach, describe, expect, it, vi } from 'vitest';

const capabilityMock = vi.fn();
vi.mock('../../composables/useProviderCapabilities', () => ({
  useProviderCapabilities: () => ({ capability: (...args) => capabilityMock(...args) }),
}));
vi.mock('../../i18n', () => ({ useI18n: () => ({ t: (k) => k }) }));
// 组件从 composable 模块取审批决策归一纯函数(同 ChatMessageList.cardInline.test 的浅 mock)。
vi.mock('../../composables/useAliangChat', () => ({
  isComposingEvent: () => false,
  normalizeApprovalDecision: (d) => String(d || ''),
  normalizeApprovalDecisions: (v) => (Array.isArray(v) ? v.map(x => String(x)) : []),
}));

import { createApp, h } from 'vue';
import ChatComposerTools from './ChatComposerTools.vue';

const mounted = [];
async function mount() {
  const el = document.createElement('div');
  const app = createApp({ render: () => h(ChatComposerTools, { conversation: { provider: 'agentcore' }, settingsDisabled: false }) });
  app.mount(el);
  mounted.push({ app, el });
  await Promise.resolve();
  return el;
}

describe('ChatComposerTools 能力矩阵门控', () => {
  afterEach(() => {
    while (mounted.length) {
      const { app, el } = mounted.pop();
      app.unmount();
      el.remove();
    }
    capabilityMock.mockReset();
  });

  it('effort 不支持:chip 禁用、标「不支持」、title 给原因', async () => {
    capabilityMock.mockImplementation((_p, key) => (key === 'effort'
      ? { supported: false, reason: '内置内核没有推理力度档位' }
      : { supported: true, reason: '' }));
    const el = await mount();
    const chip = el.querySelector('[data-testid="chat-composer-effort"]');
    expect(chip).toBeTruthy();
    expect(chip.disabled).toBe(true);
    expect(chip.getAttribute('data-cap-unsupported')).toBe('true');
    expect(chip.getAttribute('title')).toBe('内置内核没有推理力度档位');
    expect(chip.textContent).toContain('chat_capUnsupported');
  });

  it('effort 支持:chip 可用、无不支持标记', async () => {
    capabilityMock.mockReturnValue({ supported: true, reason: '' });
    const el = await mount();
    const chip = el.querySelector('[data-testid="chat-composer-effort"]');
    expect(chip.disabled).toBe(false);
    expect(chip.getAttribute('data-cap-unsupported')).toBeNull();
    expect(chip.textContent).not.toContain('chat_capUnsupported');
  });
});
