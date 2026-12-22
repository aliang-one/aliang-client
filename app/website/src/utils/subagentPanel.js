// 子 agent 状态面板 reducer(spec:ai.subagent 事件聚合)。纯函数,不可变更新,
// 返回新数组引用驱动 Vue 响应式;未知 phase 返回原数组引用避免无谓重渲染。
// 会话归属(sessionId 过滤)由调用方保证,本函数只按 taskId 聚合。

// 终态 phase:定稿后条目冻结——迟到的 progress 帧不得复活条目(否则入口条
// 翻回 active 卡转圈),与 Go 读侧 3e18f3a 的终态守卫对称。
// queued(2026-11-10 ③ 排队可见化):并发闸排队态,算活跃(面板要显示)但不算
// running(入口条计数/转圈只认 running——排队还没跑起来)。
const ACTIVE_PHASES = new Set(['started', 'progress', 'queued']);
const TERMINAL_PHASES = new Set(['completed', 'failed', 'interrupted']);

// 条目形状兜底:输入侧允许字段缺失,输出侧始终补齐整组键,渲染层免判空。
const blankEntry = taskId => ({
  taskId,
  name: taskId,
  description: null,
  phase: 'started',
  currentStep: null,
  lastTool: null,
  toolUses: 0,
  totalTokens: null,
  durationMs: null,
  summary: null,
  statusDetail: null,
  // SUB-02:运行中的实时输出尾部(仅 progress 帧;终态清空,报告以 result/summary 承载)。
  text: null,
  // SUB-19:逐回合输出(详情 API 专供,只读查看入口;帧态条目为空数组)。
  turns: [],
  // SUB-20:派发这批子 agent 的父 assistant 消息 id(帧 message_id),聚合条按它归并。
  messageId: null,
  // SUB-15:运行中已用时的起点。详情路径给 ISO 字符串(started_at),实时帧路径
  // 由调用方盖 receivedAt(数字)兜底——帧里没有 started_at,客户端首次见到
  // 即视为起点(误差 ≤ 一帧)。
  startedAt: null,
});

// 数值字段取大者:progress 帧乱序到达时 toolUses 只进不退,防计数回退。
const maxOr = (current, incoming) => {
  const cur = Number(current);
  const nxt = Number(incoming);
  if (!Number.isFinite(nxt)) return Number.isFinite(cur) ? cur : null;
  if (!Number.isFinite(cur)) return nxt;
  return Math.max(cur, nxt);
};

// 若有值(含 0)则取新值,否则保留旧值:completed 的 durationMs/summary 只在有
// 载荷时覆盖,空帧不清空已定稿数据。
const pickDefined = (current, incoming) => (incoming !== undefined && incoming !== null && incoming !== '' ? incoming : current);

export function applySubagentEvent(subagents, msg) {
  const list = Array.isArray(subagents) ? subagents : [];
  if (!msg || typeof msg !== 'object' || typeof msg.taskId !== 'string' || !msg.taskId) {
    return list;
  }
  const phase = msg.phase;
  const idx = list.findIndex(s => s && s.taskId === msg.taskId);

  // started:无则新建(浅拷贝补齐整组键);queued 条目收到 started = 排队放行,
  // 翻 started 并清排队文案;其余既有条目幂等返回不动。
  if (phase === 'started') {
    if (idx >= 0) {
      // 终态钉死:终态后的迟到 started 帧原样返回,条目不得复活。
      if (TERMINAL_PHASES.has(list[idx].phase)) return list;
      if (list[idx].phase === 'queued') {
        // queued→started(排队放行,2026-11-10 ③):phase 翻 started,排队
        // 文案清掉——起跑后的 current_step 由 progress 帧接管。
        return list.map((s, i) => (i === idx ? {
          ...s,
          phase: 'started',
          currentStep: null,
          startedAt: s.startedAt ?? msg.receivedAt ?? null,
        } : s));
      }
      // 幂等:已有条目的 name/description/进度数据一律不覆盖,零数据变化
      // 按纪律返回原数组引用,不触发无谓响应式。
      return list;
    }
    return [...list, {
      ...blankEntry(msg.taskId),
      name: (typeof msg.subagentType === 'string' && msg.subagentType) ? msg.subagentType : msg.taskId,
      description: msg.description ?? null,
      startedAt: msg.startedAt ?? msg.receivedAt ?? null,
      messageId: msg.messageId ?? null,
    }];
  }

  // queued(2026-11-10 ③ 排队可见化):无则新建(带上排队文案),有则仅更新
  // 文案。终态条目忽略(钉死),已 started/progress 的条目忽略(迟到 queued 帧
  // ——排队放行后起跑态优先)。
  if (phase === 'queued') {
    if (idx >= 0) {
      if (TERMINAL_PHASES.has(list[idx].phase)) return list;
      if (list[idx].phase !== 'queued') return list;
      const step = msg.currentStep ?? null;
      if (!step) return list;
      return list.map((s, i) => (i === idx ? { ...s, currentStep: step } : s));
    }
    return [...list, {
      ...blankEntry(msg.taskId),
      phase: 'queued',
      name: (typeof msg.subagentType === 'string' && msg.subagentType) ? msg.subagentType : msg.taskId,
      description: msg.description ?? null,
      currentStep: msg.currentStep ?? null,
      messageId: msg.messageId ?? null,
    }];
  }

  // progress:未知 taskId 忽略(乱序容错——progress 早于 started 到达时直接丢帧,
  // 后续 started 帧会补建);已知则更新三个进度字段。
  if (phase === 'progress') {
    if (idx < 0) return list;
    // 终态钉死:completed/failed/interrupted 之后的迟到 progress 帧原样返回,
    // 条目不得复活(否则 hasActiveSubagents 翻回 true 卡转圈)。
    if (TERMINAL_PHASES.has(list[idx].phase)) return list;
    return list.map((s, i) => (i === idx ? {
      ...s,
      currentStep: msg.currentStep ?? s.currentStep,
      lastTool: msg.lastTool ?? s.lastTool,
      toolUses: maxOr(s.toolUses, msg.toolUses),
      statusDetail: pickDefined(s.statusDetail, msg.statusDetail),
      text: msg.text ?? s.text,
      phase: 'progress',
    } : s));
  }

  // 终态:未知 taskId 忽略;已知则 phase 定稿,durationMs/summary 有载荷才覆盖。
  if (TERMINAL_PHASES.has(phase)) {
    if (idx < 0) return list;
    return list.map((s, i) => (i === idx ? {
      ...s,
      phase,
      durationMs: pickDefined(s.durationMs, msg.durationMs),
      summary: pickDefined(s.summary, msg.summary),
      // SUB-16:终态带可读原因(agent 的 status_detail:用户停 / 看门狗 / 回合结束;
      // 服务端收口时补的 Agent restarted 等)。
      statusDetail: pickDefined(s.statusDetail, msg.statusDetail),
      text: null, // 终态:实时尾部退场,报告块接管
    } : s));
  }

  // 未知 phase:原数组引用原样返回,不触发响应式。
  return list;
}

// 便捷谓词:存在进行中的子 agent(started/progress)返回 true。
export function hasActiveSubagents(subagents) {
  if (!Array.isArray(subagents)) return false;
  return subagents.some(s => s && ACTIVE_PHASES.has(s.phase));
}

// ---- 呈现层辅助(Task 8 面板/详情共用) ----

// phase → 呈现元数据(i18n 键/图标/色调)。词表真源仍是上方 ACTIVE/TERMINAL
// 集合,这里只补「词 → 展示」映射,面板与详情不各自维护第二份词表。未知
// phase 兜底 running 呈现(reducer 未知帧原样保底的容错口径;入口条计数侧
// 「未知两侧不计」不受影响——本函数只管展示)。
const PHASE_META = {
  queued: { labelKey: 'chat_subagentStatusQueued', icon: 'hourglass_top', tone: 'queued' },
  started: { labelKey: 'chat_subagentStatusRunning', icon: 'progress_activity', tone: 'running' },
  progress: { labelKey: 'chat_subagentStatusRunning', icon: 'progress_activity', tone: 'running' },
  completed: { labelKey: 'chat_subagentStatusCompleted', icon: 'check_circle', tone: 'done' },
  failed: { labelKey: 'chat_subagentStatusFailed', icon: 'cancel', tone: 'failed' },
  interrupted: { labelKey: 'chat_subagentStatusInterrupted', icon: 'pause_circle', tone: 'interrupted' },
};

export function subagentPhaseMeta(phase) {
  return PHASE_META[phase] || PHASE_META.started;
}

// durationMs → 秒呈现:<60s 显示一位小数秒,≥60s 折算分秒。非法/非正值返回
// 空串(渲染层以空串判据隐藏该槽位,不显示「0.0s」假数据)。
export function formatSubagentDuration(ms) {
  const n = Number(ms);
  if (!Number.isFinite(n) || n <= 0) return '';
  const s = n / 1000;
  if (s < 60) return `${s.toFixed(1)}s`;
  return `${Math.floor(s / 60)}m${Math.round(s % 60)}s`;
}

// token 数千分位呈现;非法/非正值返回空串(同上,隐藏槽位)。
export function formatSubagentTokens(tokens) {
  const n = Number(tokens);
  if (!Number.isFinite(n) || n <= 0) return '';
  return n.toLocaleString('en-US');
}

// SUB-15:行内已用时(毫秒,≤0 表示不可显示)。终态用内核报告的 durationMs;
// 运行中用 now - 起点 startedAt(数字时间戳或 ISO 字符串都可)。
export function subagentElapsedMs(subagent, nowMs) {
  if (!subagent) return 0;
  if (TERMINAL_PHASES.has(subagent.phase)) {
    const d = Number(subagent.durationMs);
    return Number.isFinite(d) && d > 0 ? d : 0;
  }
  if (!ACTIVE_PHASES.has(subagent.phase)) return 0;
  const raw = subagent.startedAt;
  const start = typeof raw === 'number' ? raw : Date.parse(typeof raw === 'string' ? raw : '');
  const now = Number(nowMs);
  if (!Number.isFinite(start) || start <= 0 || !Number.isFinite(now)) return 0;
  return Math.max(0, now - start);
}

// SUB-20:按父消息(派发消息)聚合子 agent,供消息下方的聚合条显示「派了几个 /
// 几个在跑 / 几个完了」。没有 messageId 的条目(详情旧版/未知来源)不参与。
// 返回 Map<messageId, {total, running, queued, completed, failed, interrupted}>。
export function summarizeSubagentsByMessage(subagents) {
  const byMessage = new Map();
  for (const s of Array.isArray(subagents) ? subagents : []) {
    if (!s || !s.messageId) continue;
    const cur = byMessage.get(s.messageId) || {
      total: 0, running: 0, queued: 0, completed: 0, failed: 0, interrupted: 0,
    };
    cur.total += 1;
    if (s.phase === 'queued') cur.queued += 1;
    else if (ACTIVE_PHASES.has(s.phase)) cur.running += 1;
    else if (TERMINAL_PHASES.has(s.phase)) cur[s.phase] += 1;
    byMessage.set(s.messageId, cur);
  }
  return byMessage;
}
