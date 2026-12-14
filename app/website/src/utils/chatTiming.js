import { toRaw } from 'vue';

/**
 * 客户端上屏时序(SYNC-02):测「agent 产出 → 网页可见」的端到端延迟,上报
 * PhoneServer 聚合。验收口径:首段/后续文字的 P95 ≤ 500ms。
 *
 * 两个时刻:
 *  - 产出:ai.delta 帧上的 agent_emitted_at_ms(墙钟,epoch ms)。
 *  - 可见:Vue 把这段文字插进 DOM 之后的时刻。网页有真实的 DOM 插入点
 *    (ChatMarkdown 的 onMounted/updated),比 RN 的 rAF 更贴近「用户看见」。
 *
 * 时钟口径:两端都是墙钟,可直接相减。跨设备时钟有偏差,但这是唯一的端到端
 * 口径,与 SYNC-01 服务端已用的 agent_emitted_at_ms 同源。
 *
 * 采样策略:每个 run 只测首段一次;后续文字每 run 最多 5 次;只测可见标签页
 * (document.hidden 时的上屏时刻没有意义)。
 *
 * 首段与后续文字都经 **DOM 确认** 才上报:收帧时登记样本,ChatMarkdown 把内容
 * 写进 DOM 后(noteChatTextDomCommit)才结算。此前后续文字在收帧时就上报,量的是
 * 「产出 → 浏览器收到」;首段量的是「产出 → 可见」——同一张表两种口径,P95 不可比
 * (2026-12-14 修)。
 *
 * 上报 best-effort:发不出去、服务端拒收都不影响任何用户可见行为。
 */

const validRunId = /^[a-zA-Z0-9_-]{1,160}$/;
const samples = new WeakMap();
// 后续文字的待确认样本(按登记序):收帧登记,DOM 确认时依次结算上报。
const pendingSubsequent = [];
let lastMeasuredRun;
let sender;
const SUBSEQUENT_PER_RUN = 5;
const subsequentCount = new Map();
// 待确认队列上限:DOM 确认停滞(标签页隐藏/组件未挂)时不能无界堆积,超限丢最旧。
const PENDING_SUBSEQUENT_CAP = 32;

/** 注入上行通道(utils 不反向依赖 transport)。 */
export function configureChatTimingSender(next) {
  sender = next;
}

export function noteChatFirstText(message, frame, receivedAt) {
  if (!Number.isFinite(receivedAt) || document.hidden ||
      typeof frame.run_id !== 'string' || !validRunId.test(frame.run_id) ||
      frame.run_id === lastMeasuredRun || !Number.isSafeInteger(frame.event_seq) ||
      frame.event_seq <= 0 || !Number.isSafeInteger(frame.agent_emitted_at_ms) ||
      frame.agent_emitted_at_ms <= 0 || typeof frame.delta !== 'string' || !frame.delta.trim() ||
      (frame.channel != null && frame.channel !== 'assistant' && frame.channel !== 'stdout')) return;
  const key = toRaw(message);
  if (samples.get(key)?.runId === frame.run_id) return;
  samples.set(key, {
    runId: frame.run_id,
    eventSeq: frame.event_seq,
    receivedAt,
    sessionId: frame.session_id,
    messageId: frame.message_id,
    emittedAtMs: frame.agent_emitted_at_ms,
  });
}

export function noteChatTextDomCommit(message) {
  const key = toRaw(message);
  const sample = samples.get(key);
  if (sample) {
    samples.delete(key);
    const elapsed = performance.now() - sample.receivedAt;
    if (!(document.hidden || elapsed < 0 || elapsed > 30_000 || lastMeasuredRun === sample.runId)) {
      lastMeasuredRun = sample.runId;
      // 保留原有的本地取证行(与既有 [PERF] 口径一致),额外上报服务端。
      console.log(`[PERF] ai-first-text run=${sample.runId} event_seq=${sample.eventSeq} receive_to_dom_ms=${Math.round(elapsed)}`);
      report('first_text', sample);
    }
  }
  // 后续文字:此刻 DOM 里已有它们,逐个结算(与首段同口径「产出 → 可见」)。
  flushSubsequent();
}

function flushSubsequent() {
  if (!pendingSubsequent.length) return;
  if (document.hidden) {
    // 隐藏页的上屏时刻没有意义:丢弃这批(不结算),后续新样本仍会登记。
    pendingSubsequent.length = 0;
    return;
  }
  const batch = pendingSubsequent.splice(0, pendingSubsequent.length);
  for (const sample of batch) {
    report('subsequent_text', sample);
  }
}

/** 后续文字:每 run 最多采样 5 次,避免长回答刷爆上报。只登记,结算在
 *  noteChatTextDomCommit(DOM 确认)——量的是「产出 → 可见」。 */
export function noteChatSubsequentText(frame) {
  if (document.hidden ||
      typeof frame.run_id !== 'string' || !validRunId.test(frame.run_id) ||
      !Number.isSafeInteger(frame.agent_emitted_at_ms) || frame.agent_emitted_at_ms <= 0 ||
      typeof frame.delta !== 'string' || !frame.delta.trim() ||
      (frame.channel != null && frame.channel !== 'assistant' && frame.channel !== 'stdout')) return;
  const count = subsequentCount.get(frame.run_id) ?? 0;
  if (count >= SUBSEQUENT_PER_RUN) return;
  subsequentCount.set(frame.run_id, count + 1);
  if (pendingSubsequent.length >= PENDING_SUBSEQUENT_CAP) pendingSubsequent.shift();
  pendingSubsequent.push({
    sessionId: frame.session_id,
    messageId: frame.message_id,
    runId: frame.run_id,
    emittedAtMs: frame.agent_emitted_at_ms,
  });
}

function report(kind, sample) {
  if (!sender) return;
  const latency = Date.now() - sample.emittedAtMs;
  if (latency < 0 || latency > 3_600_000) return;
  try {
    sender({
      type: 'client.timing',
      session_id: sample.sessionId,
      run_id: sample.runId,
      message_id: sample.messageId,
      kind,
      latency_ms: Math.round(latency),
    });
  } catch {
    /* best-effort */
  }
}

export function __resetChatTimingForTests() {
  lastMeasuredRun = undefined;
  sender = undefined;
  subsequentCount.clear();
  pendingSubsequent.length = 0;
}
