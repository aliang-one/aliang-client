// ai.run.notice code → 文案键映射：每个已登记 code 必须在 zh / en 两边都有文案
// （缺键会把 code 原样显示给用户）；未知 code 返回空（协议向后兼容）。
// tui_waiting_in_terminal（SYNC-12）：TUI 在终端里等人处理审批 / 提问。
import { describe, expect, it, vi } from 'vitest';

vi.mock('../services/agentApi', () => ({
  getAgentIntegrations: vi.fn(),
  getAgentSessionDetail: vi.fn(),
  uploadChatAttachment: vi.fn(),
}));

import { agentRunNoticeKey } from './useAliangChat';
import zh from '../i18n/zh';
import en from '../i18n/en';

describe('agentRunNoticeKey', () => {
  it('已登记 code 在 zh / en 两边都有非空文案', () => {
    for (const code of ['resume_missing', 'history_restore_failed', 'tool_timeout', 'tui_waiting_in_terminal']) {
      const key = agentRunNoticeKey(code);
      expect(key, code).toBeTruthy();
      expect(zh[key], `${code} zh`).toEqual(expect.any(String));
      expect(zh[key].length, `${code} zh`).toBeGreaterThan(0);
      expect(en[key], `${code} en`).toEqual(expect.any(String));
      expect(en[key].length, `${code} en`).toBeGreaterThan(0);
    }
  });

  it('TUI 等待审批的提示指向「到该终端处理」', () => {
    const key = agentRunNoticeKey('tui_waiting_in_terminal');
    expect(key).toBe('chat_noticeTuiWaitingInTerminal');
    expect(zh[key]).toContain('终端');
  });

  it('未知 code 返回空（服务端新增 code 不炸旧前端）', () => {
    expect(agentRunNoticeKey('some_future_code')).toBe('');
    expect(agentRunNoticeKey(undefined)).toBe('');
  });
});
