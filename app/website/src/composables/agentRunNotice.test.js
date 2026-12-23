// ai.run.notice code → 文案映射（2026-12-20 codex 远程遥控批 §4.7）。
// 网页对 notice 是封闭白名单：未知 code 返回 '' 调用方整帧忽略。agent 新发的
// 4 个 codex_queued_* / codex_remote_turn_irreversible 不加映射会在网页端静默
// 蒸发（远程回合最长 30 分钟只见转圈）。映射抽成纯函数以便单测，composable 一行调用。
import { describe, expect, it } from 'vitest';
import { agentRunNoticeText, AI_RUN_NOTICE_CODES } from './agentRunNotice';
import zh from '../i18n/zh';
import en from '../i18n/en';

const t = (key) => key; // 回显 key，断言映射到哪个 i18n 键

describe('agentRunNoticeText', () => {
  it('maps the four codex remote-queue notices', () => {
    expect(agentRunNoticeText('codex_queued_remote', t)).toBe('chat_noticeCodexQueuedRemote');
    expect(agentRunNoticeText('codex_queued_behind_turn', t)).toBe('chat_noticeCodexQueuedBehindTurn');
    expect(agentRunNoticeText('codex_queued_unconsumed', t)).toBe('chat_noticeCodexQueuedUnconsumed');
    expect(agentRunNoticeText('codex_remote_turn_irreversible', t)).toBe('chat_noticeCodexRemoteTurnIrreversible');
  });

  it('keeps the four pre-existing codes (incl. SYNC-12 tui_waiting_in_terminal, merged at rebase)', () => {
    expect(agentRunNoticeText('resume_missing', t)).toBe('chat_noticeResumeMissing');
    expect(agentRunNoticeText('history_restore_failed', t)).toBe('chat_noticeHistoryRestoreFailed');
    expect(agentRunNoticeText('tool_timeout', t)).toBe('chat_noticeToolTimeout');
    expect(agentRunNoticeText('tui_waiting_in_terminal', t)).toBe('chat_noticeTuiWaitingInTerminal');
  });

  it('returns empty string for unknown codes (forward compat)', () => {
    expect(agentRunNoticeText('codex_queued_timeout', t)).toBe(''); // 这是 ai.error 的 error_code，不是 notice
    expect(agentRunNoticeText('some_future_code', t)).toBe('');
    expect(agentRunNoticeText(undefined, t)).toBe('');
    expect(agentRunNoticeText('', t)).toBe('');
  });

  it('does not resolve prototype-chain names or non-strings (hasOwn guard)', () => {
    // 评审 2026-12-21：NOTICE_KEYS[code] 走 Object.prototype，"constructor" 会取到
    // 函数而非 undefined——agent 只发白名单常量所以不可达，但白名单就该是封闭的。
    expect(agentRunNoticeText('constructor', t)).toBe('');
    expect(agentRunNoticeText('toString', t)).toBe('');
    expect(agentRunNoticeText('__proto__', t)).toBe('');
    expect(agentRunNoticeText(42, t)).toBe('');
    expect(agentRunNoticeText(null, t)).toBe('');
  });

  it('exposes the full whitelist as i18n keys (completeness checks grep these in zh/en.js)', () => {
    expect([...AI_RUN_NOTICE_CODES].sort()).toEqual(
      [
        'chat_noticeResumeMissing', 'chat_noticeHistoryRestoreFailed', 'chat_noticeToolTimeout',
        'chat_noticeTuiWaitingInTerminal',
        'chat_noticeCodexQueuedRemote', 'chat_noticeCodexQueuedBehindTurn',
        'chat_noticeCodexQueuedUnconsumed', 'chat_noticeCodexRemoteTurnIrreversible',
      ].sort(),
    );
  });

  // 从 origin/master 的 useAliangChat.runNotice.test.js 并入（2026-12-21 rebase）：
  // 直接查 zh/en 字典，比「源码里包含 key:」的字符串检查强——每个已登记 code 两边
  // 都必须有非空文案，缺键会把 code 原样显示给用户。
  it('every registered code has non-empty copy in BOTH zh and en dictionaries', () => {
    for (const key of AI_RUN_NOTICE_CODES) {
      expect(zh[key], `${key} zh`).toEqual(expect.any(String));
      expect(zh[key].length, `${key} zh`).toBeGreaterThan(0);
      expect(en[key], `${key} en`).toEqual(expect.any(String));
      expect(en[key].length, `${key} en`).toBeGreaterThan(0);
    }
  });

  it('tui_waiting_in_terminal copy points at the terminal', () => {
    expect(zh.chat_noticeTuiWaitingInTerminal).toContain('终端');
  });
});
