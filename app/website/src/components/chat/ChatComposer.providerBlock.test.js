// DEBT-11:内核整体不可发起(能力矩阵 available=false,如 OpenCode 仅检测上报)→
// 提示条给原因、输入与发送键同源禁用;内核可用 / 矩阵缺席时照常可输入可发送。
import { afterEach, describe, expect, it, vi } from 'vitest';

const capabilityMock = vi.fn();
const providerInfoMock = vi.fn();
vi.mock('../../composables/useProviderCapabilities', () => ({
  useProviderCapabilities: () => ({
    capability: (...args) => capabilityMock(...args),
    providerInfo: (...args) => providerInfoMock(...args),
  }),
}));
vi.mock('../../i18n', () => ({ useI18n: () => ({ t: (k) => k }) }));
vi.mock('../../composables/useAliangChat', () => ({ isComposingEvent: () => false }));

import { createApp, h } from 'vue';
import ChatComposer from './ChatComposer.vue';

const mounted = [];
async function mount(provider) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({ render: () => h(ChatComposer, { modelValue: '', provider, setInputEl: () => {}, addAttachmentFiles: () => {} }) });
  app.mount(el);
  mounted.push({ app, el });
  await Promise.resolve();
  return el;
}

afterEach(() => {
  while (mounted.length) {
    const { app, el } = mounted.pop();
    app.unmount();
    el.remove();
  }
  capabilityMock.mockReset();
  providerInfoMock.mockReset();
});

describe('ChatComposer 内核不可发起门控（DEBT-11）', () => {
  it('OpenCode(矩阵 available=false):提示条给原因,textarea 与发送键禁用', async () => {
    const reason = 'OpenCode 没有 Aliang 审批桥，不支持从手机 / 网页发起对话（仅检测上报）';
    capabilityMock.mockReturnValue({ supported: false, reason });
    providerInfoMock.mockReturnValue({ known: true, available: false, unavailableReason: reason, displayName: 'OpenCode' });
    const el = await mount('opencode');
    const hint = el.querySelector('[data-testid="chat-provider-block-hint"]');
    expect(hint).toBeTruthy();
    expect(hint.textContent).toContain('仅检测上报');
    expect(el.querySelector('textarea').disabled).toBe(true);
    expect(el.querySelector('[data-testid="chat-send-button"]').disabled).toBe(true);
    expect(el.querySelector('[data-testid="chat-attach-button"]').disabled).toBe(true);
  });

  it('内核可用(或矩阵缺席 known=false):无提示条,可输入可发送', async () => {
    capabilityMock.mockReturnValue({ supported: true, reason: '' });
    providerInfoMock.mockReturnValue({ known: false, available: true, unavailableReason: '', displayName: '' });
    const el = await mount('agentcore');
    expect(el.querySelector('[data-testid="chat-provider-block-hint"]')).toBeNull();
    expect(el.querySelector('textarea').disabled).toBe(false);
    expect(el.querySelector('[data-testid="chat-send-button"]').disabled).toBe(false);
  });

  it('外部 disabled(审批硬拦 / 运行中)与内核门控同源:任一为真即禁用', async () => {
    capabilityMock.mockReturnValue({ supported: true, reason: '' });
    providerInfoMock.mockReturnValue({ known: true, available: true, unavailableReason: '', displayName: 'AliangCode' });
    const el = document.createElement('div');
    document.body.appendChild(el);
    const app = createApp({ render: () => h(ChatComposer, { modelValue: '', provider: 'agentcore', disabled: true, setInputEl: () => {} }) });
    app.mount(el);
    mounted.push({ app, el });
    await Promise.resolve();
    expect(el.querySelector('[data-testid="chat-provider-block-hint"]')).toBeNull();
    expect(el.querySelector('textarea').disabled).toBe(true);
    expect(el.querySelector('[data-testid="chat-send-button"]').disabled).toBe(true);
  });
});
