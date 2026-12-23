// ai.run.notice code → 文案（Task 5 原在 useAliangChat 闭包内；2026-12-20 抽成纯函数
// 以便单测并补齐 codex 远程遥控的 4 个 code）。未知 code 返回空串，调用方忽略
// （协议向后兼容——服务端/agent 新增 code 不炸旧前端）。
//
// 与 RN 端 src/utils/aiRunNotice.ts 的 NOTICE_CODES 同步维护：agent 侧新发 notice
// code 时两端都要加，否则该端整帧丢弃（评审 2026-12-20 CRITICAL：手机 30 分钟只见转圈）。
const NOTICE_KEYS = {
  resume_missing: 'chat_noticeResumeMissing',
  history_restore_failed: 'chat_noticeHistoryRestoreFailed',
  tool_timeout: 'chat_noticeToolTimeout',
  // SYNC-12：TUI 在终端里等人处理审批 / 提问（origin/master 原内联于 useAliangChat，
  // 2026-12-21 rebase 时并入本表，防合并后静默丢失）。
  tui_waiting_in_terminal: 'chat_noticeTuiWaitingInTerminal',
  // codex 远程遥控批：线程被别的客户端（TUI/VS Code/桌面版）持有，消息经 codex 共享
  // 队列投递、回合在持有方跑。四个 code 分别是「已投递等执行」「对方回合结束后执行」
  // 「无人消费已撤回」「回合已在对方执行、停止不可撤回」。
  codex_queued_remote: 'chat_noticeCodexQueuedRemote',
  codex_queued_behind_turn: 'chat_noticeCodexQueuedBehindTurn',
  codex_queued_unconsumed: 'chat_noticeCodexQueuedUnconsumed',
  codex_remote_turn_irreversible: 'chat_noticeCodexRemoteTurnIrreversible',
};

/** 白名单（供 i18n 完整性测试与调试用）。 */
export const AI_RUN_NOTICE_CODES = Object.values(NOTICE_KEYS);

/**
 * @param {string} code ai.run.notice 的 code
 * @param {(key: string) => string} t i18n 翻译函数
 * @returns {string} 文案；未知 code 返回 ''
 */
export function agentRunNoticeText(code, t) {
  // Object.hasOwn 而非 `code in NOTICE_KEYS`：code 若是 "constructor"/"toString" 这类
  // 原型链上的名字，`in` 和下标都会命中，agent 目前只发白名单常量，这里是防御。
  if (typeof code !== 'string' || !Object.hasOwn(NOTICE_KEYS, code)) return '';
  return t(NOTICE_KEYS[code]);
}
