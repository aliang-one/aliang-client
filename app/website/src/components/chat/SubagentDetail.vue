<template>
  <!--
    子agent单条详情（Task 8, spec 2026-11-07-subagent-panel §三）：纯内容组件，
    面板壳（drawer/列表切换/移动端返回键）由 SubagentPanel 承载。三段结构：
    状态头（实时字段）→ 工具时间线（详情 tools[]，is_error 标红）→ 完整报告
    （result 优先 summary 兜底，markdown 走仓内既有 ChatMarkdown 渲染管线）。
    条目形状 = reducer 条目（详情来源补 result/tools；WS 实时条目无
    result/tools，渲染层判空兜底为占位）。
  -->
  <div data-testid="chat-subagent-detail" class="flex min-h-0 flex-1 flex-col">
    <!-- 状态头 -->
    <div class="shrink-0 border-b border-slate-200 px-4 py-3 dark:border-slate-700">
      <div class="flex items-start gap-2">
        <div class="min-w-0 flex-1">
          <p data-testid="chat-subagent-detail-name" class="truncate text-sm font-semibold text-slate-900 dark:text-white">
            {{ subagent?.name || subagent?.taskId || '' }}
          </p>
          <!-- SUB-13:详情显示任务全文(列表行只显示首行,这里不再 clamp) -->
          <p v-if="description" data-testid="chat-subagent-detail-description" class="mt-0.5 break-words text-xs text-slate-500 dark:text-slate-400">
            {{ description }}
          </p>
        </div>
        <span
          data-testid="chat-subagent-detail-status"
          class="flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium"
          :class="toneClass"
        >
          <span class="material-symbols-outlined text-sm leading-none" :class="{ 'animate-spin': meta.tone === 'running' }">{{ meta.icon }}</span>
          {{ t(meta.labelKey) }}
        </span>
      </div>
      <dl class="mt-2 grid grid-cols-2 gap-x-3 gap-y-1 text-xs">
        <div v-if="subagent?.currentStep" data-testid="chat-subagent-detail-step" class="min-w-0">
          <dt class="inline text-slate-400 dark:text-slate-500">{{ t('chat_subagentCurrentStep') }}：</dt>
          <dd class="inline truncate text-slate-700 dark:text-slate-300">{{ subagent.currentStep }}</dd>
        </div>
        <div v-if="subagent?.lastTool" data-testid="chat-subagent-detail-lasttool" class="min-w-0">
          <dt class="inline text-slate-400 dark:text-slate-500">{{ t('chat_subagentLastTool') }}：</dt>
          <dd class="inline text-slate-700 dark:text-slate-300">{{ subagent.lastTool }}</dd>
        </div>
        <div v-if="durationText || elapsedText" data-testid="chat-subagent-detail-duration" class="min-w-0">
          <dt class="inline text-slate-400 dark:text-slate-500">{{ t('chat_subagentDuration') }}：</dt>
          <dd class="inline text-slate-700 dark:text-slate-300">{{ durationText || elapsedText }}</dd>
        </div>
        <div v-if="tokensText || meta.tone === 'running'" data-testid="chat-subagent-detail-tokens" class="min-w-0">
          <dt class="inline text-slate-400 dark:text-slate-500">{{ t('chat_subagentTokens') }}：</dt>
          <dd class="inline text-slate-700 dark:text-slate-300">{{ tokensText || t('chat_subagentTokensUnavailable') }}</dd>
        </div>
        <div v-if="terminalReason" data-testid="chat-subagent-detail-reason" class="col-span-2 min-w-0">
          <dt class="inline text-slate-400 dark:text-slate-500">{{ t('chat_subagentReason') }}：</dt>
          <dd class="inline break-words text-slate-700 dark:text-slate-300">{{ terminalReason }}</dd>
        </div>
        <div v-if="Number(subagent?.toolUses) > 0" data-testid="chat-subagent-detail-tooluses" class="min-w-0">
          <dt class="inline text-slate-400 dark:text-slate-500">{{ t('chat_subagentToolUses') }}：</dt>
          <dd class="inline text-slate-700 dark:text-slate-300">{{ subagent.toolUses }}</dd>
        </div>
      </dl>
    </div>

    <!-- 工具时间线（详情 API 专供字段；WS 实时条目为空 → 占位文案） -->
    <div class="shrink-0 border-b border-slate-200 px-4 py-3 dark:border-slate-700">
      <p class="text-xs font-semibold text-slate-400 uppercase tracking-wider dark:text-slate-500">
        {{ t('chat_subagentTimeline') }}
      </p>
      <ol v-if="tools.length" class="mt-2 space-y-1">
        <li
          v-for="(tool, i) in tools"
          :key="`${tool.ts || ''}-${i}`"
          data-testid="chat-subagent-detail-tool-item"
          class="flex items-start gap-1.5 text-xs leading-relaxed"
          :class="tool.isError ? 'text-red-600 dark:text-red-400' : 'text-slate-700 dark:text-slate-300'"
        >
          <span class="mt-0.5 shrink-0 material-symbols-outlined text-sm leading-none" :class="tool.isError ? 'text-red-500' : 'text-slate-400 dark:text-slate-500'">
            {{ tool.isError ? 'error' : 'build' }}
          </span>
          <span class="min-w-0">
            <span class="font-medium">{{ tool.tool }}</span>
            <span v-if="tool.summary" class="block break-words text-slate-500 dark:text-slate-400">{{ tool.summary }}</span>
            <span
              v-if="tool.isError"
              data-testid="chat-subagent-detail-tool-error"
              class="mt-0.5 block text-[11px] font-medium text-red-600 dark:text-red-400"
            >{{ t('chat_subagentToolError') }}</span>
          </span>
        </li>
      </ol>
      <p v-else class="mt-1 text-xs text-slate-400 dark:text-slate-500">{{ t('chat_subagentNoTools') }}</p>
    </div>

    <!-- SUB-19:逐回合内容(详情 API 专供,journal kind=subagent_turn 行;按回合序,
         只读;每回合正文经 markdown 渲染,思考过程可展开) -->
    <details
      v-if="turns.length"
      data-testid="chat-subagent-detail-turns"
      class="shrink-0 border-b border-slate-200 px-4 py-2 dark:border-slate-700"
    >
      <summary class="cursor-pointer text-xs font-semibold text-slate-400 uppercase tracking-wider dark:text-slate-500">
        {{ t('chat_subagentTurns') }}（{{ turns.length }}）
      </summary>
      <ol class="mt-2 max-h-64 space-y-2 overflow-y-auto">
        <li
          v-for="turn in turns"
          :key="turn.turn"
          data-testid="chat-subagent-detail-turn"
          class="text-xs leading-relaxed text-slate-700 dark:text-slate-300"
        >
          <p class="font-medium text-slate-500 dark:text-slate-400">{{ t('chat_subagentTurnLabel', { n: turn.turn }) }}<span v-if="turn.tokens" class="ml-2 font-normal opacity-70">{{ formatSubagentTokens(turn.tokens) }}</span></p>
          <details v-if="turn.thinking" class="mt-0.5">
            <summary class="cursor-pointer text-[11px] text-slate-400 dark:text-slate-500">{{ t('chat_subagentTurnThinking') }}</summary>
            <p class="mt-0.5 whitespace-pre-wrap break-words text-[11px] text-slate-500 dark:text-slate-400">{{ turn.thinking }}</p>
          </details>
          <div class="chat-subagent-turn-text break-words"><ChatMarkdown :content="turn.text" /></div>
        </li>
      </ol>
    </details>

    <!-- SUB-02:运行中的实时输出(agentcore 子 run text_delta ≤1s 一帧,尾部预览);
         终态清空,下方报告块以 result/summary 接管 -->
    <div
      v-if="liveText"
      data-testid="chat-subagent-detail-live"
      class="shrink-0 border-b border-slate-200 px-4 py-3 dark:border-slate-700"
    >
      <p class="text-xs font-semibold uppercase tracking-wider text-slate-400 dark:text-slate-500">
        <span class="mr-1.5 inline-block h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-500 align-middle"></span>{{ t('chat_subagentLiveText') }}
      </p>
      <div class="mt-1 max-h-40 overflow-y-auto whitespace-pre-wrap break-words text-xs leading-relaxed text-slate-700 dark:text-slate-300">{{ liveText }}</div>
    </div>

    <!-- 完整报告：result 优先（详情 API 专供），summary 兜底；运行中无报告 → 占位 -->
    <div class="min-h-0 flex-1 overflow-y-auto px-4 py-3">
      <div class="flex items-center justify-between gap-2">
        <p class="text-xs font-semibold text-slate-400 uppercase tracking-wider dark:text-slate-500">
          {{ t('chat_subagentReport') }}
        </p>
        <button
          v-if="reportText"
          type="button"
          data-testid="chat-subagent-detail-copy"
          class="flex min-h-[40px] shrink-0 items-center gap-1 rounded px-2 text-xs text-slate-500 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-800"
          :aria-live="copied ? 'polite' : undefined"
          @click="copyReport"
        >
          <span class="material-symbols-outlined text-sm leading-none">content_copy</span>
          {{ copied ? t('chat_subagentCopied') : t('chat_subagentCopyReport') }}
        </button>
      </div>
      <div v-if="reportText" data-testid="chat-subagent-detail-report" class="mt-1">
        <ChatMarkdown :content="reportText" />
      </div>
      <p v-else class="mt-2 text-xs text-slate-400 dark:text-slate-500">{{ t('chat_subagentReportPending') }}</p>
    </div>

    <!-- 快赢 #9 / SUB-03:单停与追加指令(仅运行中、可控制的子 agent;终态不渲染) -->
    <div
      v-if="controllable && controlSubagent && !isTerminal"
      data-testid="chat-subagent-detail-controls"
      class="shrink-0 border-t border-slate-200 px-4 py-2 dark:border-slate-700"
    >
      <div class="flex items-center gap-2">
        <input
          v-model="steerDraft"
          data-testid="chat-subagent-steer-input"
          class="min-h-[36px] min-w-0 flex-1 rounded-lg border border-slate-200 bg-white px-2 py-1 text-xs text-slate-700 outline-none focus:border-primary dark:border-slate-600 dark:bg-slate-800 dark:text-slate-100"
          :placeholder="t('chat_subagentSteerPlaceholder')"
          :disabled="controlBusy"
          @keydown.enter.prevent="sendSteer"
        />
        <button
          type="button"
          data-testid="chat-subagent-steer-send"
          class="min-h-[36px] rounded-lg bg-primary px-2.5 py-1 text-xs font-semibold text-white disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="controlBusy || !steerDraft.trim()"
          @click="sendSteer"
        >{{ t('chat_subagentSteerSend') }}</button>
        <button
          type="button"
          data-testid="chat-subagent-stop"
          class="min-h-[36px] rounded-lg border border-rose-300 bg-white px-2.5 py-1 text-xs font-semibold text-rose-600 disabled:cursor-not-allowed disabled:opacity-60 dark:bg-rose-950/40 dark:text-rose-300"
          :disabled="controlBusy"
          @click="stopTask"
        >{{ t('chat_subagentStopTask') }}</button>
      </div>
      <p
        v-if="controlMsg"
        data-testid="chat-subagent-control-msg"
        class="mt-1 text-[11px] text-slate-500 dark:text-slate-400"
        :class="controlMsgTone === 'error' ? 'text-rose-600 dark:text-rose-400' : ''"
      >{{ controlMsg }}</p>
    </div>
  </div>
</template>

<script setup>
import { computed, onUnmounted, ref } from 'vue';
import { useI18n } from '../../i18n';
import {
  subagentPhaseMeta,
  formatSubagentDuration,
  formatSubagentTokens,
  subagentElapsedMs,
} from '../../utils/subagentPanel';
import ChatMarkdown from './ChatMarkdown.vue';

// 单条详情（纯渲染+复制交互）。tone 色调类集中在 toneClass：
// running=品牌绿脉冲、done=品牌绿静态、failed/interrupted=红/琥珀。
const props = defineProps({
  subagent: { type: Object, default: null },
  now: { type: Number, default: () => Date.now() },
  // controllable:当前会话内核支持子 agent 单停 / 追加指令(能力矩阵 subagents ✓
  // 且为 agentcore 会话;claude Task 无控制通道)。由面板从 ChatPage 下传。
  controllable: { type: Boolean, default: false },
  // controlSubagent(taskId, action, content) → Promise<{result,error,code}>:
  // composable 的发送/回执落定函数,经面板下传(组件不自己实例化 composable)。
  controlSubagent: { type: Function, default: null },
});
defineEmits(['back']);
const { t } = useI18n();

const steerDraft = ref('');
const controlBusy = ref(false);
const controlMsg = ref('');
const controlMsgTone = ref('info');
const isTerminal = computed(() => TERMINAL_PHASES.has(props.subagent?.phase));

// 快赢 #9:停止 / 追加指令的回执落成面板内一行反馈;not_found / not_running 等
// 文案取 agent 的人话原因。
async function stopTask() {
  if (!props.subagent?.taskId || !props.controlSubagent || controlBusy.value) return;
  controlBusy.value = true;
  controlMsgTone.value = 'info';
  controlMsg.value = t('chat_subagentStopping');
  const r = await props.controlSubagent(props.subagent.taskId, 'stop');
  controlBusy.value = false;
  if (r.result !== 'stopping' && r.result !== 'ok') {
    controlMsgTone.value = 'error';
    controlMsg.value = r.error || r.result || 'error';
    return;
  }
  controlMsg.value = t('chat_subagentStopping');
}

async function sendSteer() {
  const content = steerDraft.value.trim();
  if (!content || !props.subagent?.taskId || !props.controlSubagent || controlBusy.value) return;
  controlBusy.value = true;
  controlMsgTone.value = 'info';
  const r = await props.controlSubagent(props.subagent.taskId, 'steer', content);
  controlBusy.value = false;
  if (r.result !== 'queued' && r.result !== 'ok') {
    controlMsgTone.value = 'error';
    controlMsg.value = r.error || r.result || 'error';
    return;
  }
  steerDraft.value = '';
  controlMsg.value = t('chat_subagentSteerQueued');
}

const meta = computed(() => subagentPhaseMeta(props.subagent?.phase));

const toneClass = computed(() => ({
  running: 'bg-primary/10 text-primary',
  queued: 'bg-sky-100 text-sky-600 dark:bg-sky-900/40 dark:text-sky-400',
  done: 'bg-primary/10 text-primary',
  failed: 'bg-red-100 text-red-600 dark:bg-red-900/40 dark:text-red-400',
  interrupted: 'bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-400',
}[meta.value.tone] || 'bg-slate-100 text-slate-500 dark:bg-slate-800 dark:text-slate-400'));

const description = computed(() => {
  const d = props.subagent?.description;
  return typeof d === 'string' && d ? d : '';
});

const durationText = computed(() => formatSubagentDuration(props.subagent?.durationMs));
// SUB-15:运行中显示已用时(起点来自 started_at / 客户端首见时刻);终态以
// durationMs 为准(上方 durationText)。
const elapsedText = computed(() => {
  if (!TERMINAL_PHASES.has(props.subagent?.phase)) {
    return formatSubagentDuration(subagentElapsedMs(props.subagent, props.now));
  }
  return '';
});
const tokensText = computed(() => formatSubagentTokens(props.subagent?.totalTokens));
const tools = computed(() => (Array.isArray(props.subagent?.tools) ? props.subagent.tools : []));
// SUB-19:逐回合输出(只读);详情条目才有,帧态条目为空。
const turns = computed(() => (Array.isArray(props.subagent?.turns) ? props.subagent.turns : []));
// SUB-16:终态带简短原因(agent status_detail:用户停 / 看门狗 / 回合结束;
// 服务端收口补的 Agent restarted 等)。只有终态行显示,运行中的 current_step
// 已由上方「当前步骤」承载。
const TERMINAL_PHASES = new Set(['completed', 'failed', 'interrupted']);
const terminalReason = computed(() => {
  const s = props.subagent;
  if (!s || !TERMINAL_PHASES.has(s.phase)) return '';
  return typeof s.statusDetail === 'string' ? s.statusDetail.trim() : '';
});

// SUB-02:实时输出尾部——仅运行中(非终态)条目;终态 reducer 已清空 text。
const liveText = computed(() => {
  const s = props.subagent;
  if (!s || TERMINAL_PHASES.has(s.phase)) return '';
  return typeof s.text === 'string' ? s.text : '';
});

// 报告文本：result 优先，summary 兜底（completed 静默重拉补齐 result 后此
// computed 随条目引用替换自动刷新——面板按 taskId 换选中对象，不换对象引用）。
const reportText = computed(() => {
  const result = props.subagent?.result;
  if (typeof result === 'string' && result.trim()) return result;
  const summary = props.subagent?.summary;
  return typeof summary === 'string' && summary.trim() ? summary : '';
});

// 复制（http 局域网直连下 navigator.clipboard 不存在，退 execCommand——
// ChatMarkdown 同款兜底）；成功反馈停留后还原，卸载后回灌丢弃。
const COPIED_RESET_MS = 1500;
const copied = ref(false);
let copiedTimer = null;
let disposed = false;

function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) {
    return navigator.clipboard.writeText(text).catch(() => {});
  }
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  document.body.appendChild(ta);
  ta.select();
  try { document.execCommand('copy'); } catch (_) { /* 尽力而为 */ }
  ta.remove();
  return Promise.resolve();
}

function copyReport() {
  const text = reportText.value;
  if (!text) return;
  copyText(text).then(() => {
    if (disposed) return;
    copied.value = true;
    if (copiedTimer) clearTimeout(copiedTimer);
    copiedTimer = setTimeout(() => {
      copiedTimer = null;
      copied.value = false;
    }, COPIED_RESET_MS);
  });
}

onUnmounted(() => {
  disposed = true;
  if (copiedTimer) clearTimeout(copiedTimer);
});
</script>
