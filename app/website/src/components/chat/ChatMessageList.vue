<template>
  <!-- Messages：外层 relative 壳承载「回到底部」浮钮（absolute 只相对可视区，
       不随内容滚走），内层才是滚动容器。@scroll 几何判定贴底状态经
       setNearBottom 反向同步给 useAliangChat（自动滚动的守卫源）。 -->
  <div class="relative min-h-0 flex-1">
    <div
      :ref="setContainer"
      class="h-full overflow-y-auto bg-slate-50 dark:bg-slate-800/40"
      @scroll.passive="onScroll"
        @chat-md-img-load="onContentImageLoad"
    >
      <div class="mx-auto w-full max-w-3xl px-4 py-6">
        <!-- deviceLoadError 独立于空态渲染（首页失败 =「空转录 + 错误条」并存） -->
        <div
          v-if="conversation?.deviceLoadError"
          data-testid="device-session-load-error"
          class="mb-3 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-xs text-rose-600 dark:border-rose-800 dark:bg-rose-950/40 dark:text-rose-300"
        >
          <!-- deviceLoadError 只存布尔标记，文案在渲染时走 i18n（随语言切换） -->
          {{ t('chat_deviceSessionLoadFailed') }}
        </div>
        <!-- 品牌空状态（无活跃会话 / 空转录且无插话/审批在挂）：渐变圆徽 + 标题 +
             副文案。空转录但已有审批/插话时不显示 hero（内容列表照常渲染）。 -->
        <div
          v-if="!activeId || (activeMessages.length === 0 && steerItems.length === 0 && approvals.length === 0 && optionCards.length === 0 && toolAsks.length === 0)"
          class="flex min-h-[45vh] flex-col items-center justify-center gap-3 py-10 text-center"
        >
          <div class="flex size-16 items-center justify-center rounded-full bg-gradient-to-br from-primary to-emerald-500 text-white shadow-lg shadow-primary/20">
            <span class="material-symbols-outlined text-3xl">auto_awesome</span>
          </div>
          <p class="text-base font-semibold text-slate-700 dark:text-slate-200">{{ t('chat_heroTitle') }}</p>
          <p class="text-sm text-slate-400">{{ t('chat_startNew') }}</p>
        </div>
        <template v-else>
          <!-- 统一时间线（Task 11）：messages（权威流）与 steerItems（瞬态插话）
               按 ts 升序归并渲染——插话以 user 气泡形态出现在它被发出的时间点，
               不再是消息流外的独立区块。归并纯渲染层：数据结构零变化，steer
               仍不写 messages、不进持久化。key：messageId 分支已随 Task 13 落地
               （本地发送/撤回重发/设备壳转录行均带 id），'m-'+idx 仅兜底无 id 的
               存量旧消息。 -->
          <!-- key 稳定化（症状1修复 2026-11-26）：卡有稳定 key；泡优先
               messageId，其次 seq（跨端合并唯一稳定序真值，补建泡/系统条均
               带）；失败系统条用 failedMessageId+seq/ts（reconcile 中段插入
               时其后无 id 泡不再整体重挂——旧 'm-'+idx 数组序键会连坐重挂，
               代码块折叠态丢失、滚动锚跳动）。 -->
          <template v-for="(item, idx) in timeline" :key="item.key || item.messageId
            || (item.note && item.failedMessageId ? item.failedMessageId + ':note:' + (item.seq || item.ts)
              : (item.seq ? 'm-seq-' + item.seq : 'm-' + idx))">
            <ChatMessageBubble
              v-if="item.type === 'message'"
              :msg="item"
              :now-tick="nowTick"
              :recall-enabled="recallEnabled"
              :hidden-option-ids="hiddenOptionIds"
              :subagent-summary="subagentsByMessage && item.id ? subagentsByMessage.get(item.id) : null"
              @recall="emit('recall', $event)"
              @resume-interrupted="emit('resume-interrupted', item, $event)"
            />
            <!-- 插话气泡（原 Task 4 轻量条融入时间线）：⚡ 徽 + 插话标签 +
                 状态 chip（steerStatusLabel 六态）+ 正文/失败详情。v-else-if
                 显式钉 steer：未来第三种 type 不得静默套用插话气泡形态。 -->
            <div
              v-else-if="item.type === 'steer'"
              data-testid="chat-steer-item"
              class="mb-3 ml-auto w-fit max-w-[85%] rounded-2xl border border-primary/40 bg-primary/5 px-3 py-2 text-xs"
            >
              <div class="flex flex-wrap items-center gap-2">
                <span class="material-symbols-outlined text-sm text-primary">bolt</span>
                <span class="font-semibold text-slate-600 dark:text-slate-200">
                  {{ t('chat_steerLabel') }}
                </span>
                <span
                  data-testid="chat-steer-status"
                  :class="item.status === 'failed' ? 'text-rose-500' : 'font-medium text-primary'"
                >{{ steerStatusLabel(item) }}</span>
              </div>
              <p class="mt-1 whitespace-pre-wrap break-all text-slate-600 dark:text-slate-300">{{ item.content }}</p>
              <p v-if="item.status === 'failed' && item.detail" class="mt-1 text-rose-500">{{ item.detail }}</p>
            </div>
            <!-- 交互卡内联（2026-11-26 症状2修复）：审批/方案/tool_ask 卡
                 归并进时间线跟随所属回合；prop 走 item.ref 引用（作答状态
                 突变必须落回 conv 上的原对象，见 timeline computed 注释）。 -->
            <ChatApprovalCard
              v-else-if="item.type === 'card' && item.cardKind === 'approval'"
              :approval="item.ref"
              :now-tick="nowTick"
              @respond="(decision) => emit('approval-respond', item.ref, decision)"
            />
            <ChatOptionCard
              v-else-if="item.type === 'card'"
              :card="item.ref"
              :now-tick="nowTick"
              @respond="(payload) => emit(item.cardKind === 'toolAsk' ? 'tool-ask-respond' : 'option-respond', item.ref, payload)"
            />
          </template>
        </template>
      </div>
    </div>

    <!-- 回到底部浮钮：仅上翻（非贴底）时出现；徽标 = 上次置底后到达的消息/
         插话/审批数，回底即清零。z 序 60（≤999，不压审批卡上方的全局层）。 -->
    <button
      v-if="!nearBottom"
      type="button"
      class="absolute bottom-24 right-6 z-[60] flex size-10 items-center justify-center rounded-full bg-primary text-white shadow-lg transition hover:bg-primary/90"
      :aria-label="t('chat_scrollToBottom')"
      :title="t('chat_scrollToBottom')"
      @click="jumpToBottom"
    >
      <span class="material-symbols-outlined text-xl">arrow_downward</span>
      <span
        v-if="unseenCount > 0"
        class="absolute -right-1 -top-1 flex min-w-[18px] items-center justify-center rounded-full bg-rose-500 px-1 text-[10px] font-semibold leading-[18px] text-white"
      >{{ unseenCount > 99 ? '99+' : unseenCount }}</span>
    </button>
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue';
import { useI18n } from '../../i18n';
import { mergeTimeline } from '../../utils/chatTimeline';
import ChatMessageBubble from './ChatMessageBubble.vue';
import ChatApprovalCard from './ChatApprovalCard.vue';
import ChatOptionCard from './ChatOptionCard.vue';

const props = defineProps({
  conversation: { type: Object, default: null },
  activeId: { type: String, default: null },
  activeMessages: { type: Array, default: () => [] },
  steerItems: { type: Array, default: () => [] },
  // 已过滤的活跃审批（pending/responding），过滤逻辑在 useAliangChat。
  approvals: { type: Array, default: () => [] },
  // 方案交互卡（Task 14，含 answered 终态折叠卡；作废即被移除），透传渲染。
  optionCards: { type: Array, default: () => [] },
  // tool_ask 提问卡（2026-11-08，与方案卡同构；作废即被移除），透传渲染。
  toolAsks: { type: Array, default: () => [] },
  // 在挂交互卡的 option_id 集合 → 气泡层静态围栏卡防双份（Task 14）。
  hiddenOptionIds: { type: Array, default: () => [] },
  nowTick: { type: Number, default: 0 },
  // SUB-20:按父消息聚合的子 agent 摘要(Map<messageId, summary>,来自
  // useAliangChat.activeSubagentsByMessage);气泡下方聚合条按 msg.id 取用。
  subagentsByMessage: { type: Object, default: null },
  // 滚动容器元素交接：scrollToBottom 由 useAliangChat 在流式增量/转录装载/
  // 发送等时点驱动（与拆分前 ref="messagesContainer" 的字符串 ref 语义等价）。
  setContainer: { type: Function, required: true },
  // 贴底守卫（Task 8）：nearBottom 由 composable 持有（scrollToBottom 的守卫源），
  // 本组件 @scroll 几何判定后经 setNearBottom 反向写回——与 setContainer 同一套
  // 函数-prop 交接模式。
  nearBottom: { type: Boolean, default: true },
  setNearBottom: { type: Function, required: true },
  // 「回到底部」：force 滚动（上翻状态下唯一允许的无条件拽底入口）。
  scrollToBottom: { type: Function, required: true },
});

const emit = defineEmits(['approval-respond', 'option-respond', 'tool-ask-respond', 'recall', 'resume-interrupted']);

const { t } = useI18n();

// 统一渲染时间线（Task 11）：messages + steerItems 按 ts 归并、打 type 标。
// 2026-11-26 症状2：三族交互卡并入归并，按 createdAt/messageId 锚内联到所属
// 回合之后——已选「已选择」折叠卡从此跟随对应气泡，不再钉列表底。
// 卡条目用 wrapper 引用传递（ref 字段持原对象）：respondOption/respondApproval
// 靠对象引用突变 pending→sending→answered/responding 驱动终态渲染，spread
// 副本会让全部状态突变落在副本上（作答终态永不显示、防重复提交失效）——
// 消息泡是纯渲染可安全副本，卡不行。锚定字段（key/messageId/createdAt）提
// 升到 wrapper 层供 mergeTimeline 使用。无 createdAt/messageId 的存量卡退化
// 列表尾（旧钉底兜底）。归并/锚定单测在 chatTimeline.test.js，组件层只钉
// 「卡渲染在时间线内」的接线。
const timeline = computed(() => mergeTimeline(
  props.activeMessages,
  props.steerItems,
  [
    ...props.approvals.map(a => ({
      type: 'card', cardKind: 'approval', key: a.key,
      messageId: a.messageId, createdAt: a.createdAt, ref: a,
    })),
    ...props.optionCards.map(c => ({
      type: 'card', cardKind: 'option', key: c.key,
      messageId: c.messageId, createdAt: c.createdAt, ref: c,
    })),
    ...props.toolAsks.map(k => ({
      type: 'card', cardKind: 'toolAsk', key: k.key,
      messageId: k.messageId, createdAt: k.createdAt, ref: k,
    })),
  ],
));

// 撤回可用门（spec §6 定案）：设备壳会话整体禁用撤回——壳续聊 create 落在
// 新建的 local-* journal，而壳气泡锚点 id 来自原 entry.id journal，truncate
// 锚点未命中是 no-op 非报错 → UI 假成功、上下文静默分叉；待服务端跨 journal
// 锚点解析后解锁（messageId 接线保留，canRecall 纯函数不动，门控收在渲染层）。
const recallEnabled = computed(() => !props.conversation?.deviceSession);

// 未读徽标：非贴底期间到达的消息数（user/assistant 气泡 + 插话条 + 审批卡 +
// 方案交互卡，Task 14 一并计入）。回底（滚动事件判定贴底，或点浮钮）即清零。
const unseenCount = ref(0);

function feedTotal() {
  return props.activeMessages.length + props.steerItems.length + props.approvals.length
    + props.optionCards.length + props.toolAsks.length;
}

watch(feedTotal, (n, o) => {
  if (o === undefined || n <= o) return;
  if (!props.nearBottom) unseenCount.value += n - o;
});

// markdown 图片异步解码撑高内容后的回锚（2026-11-21 审计三批 M6）：
// ChatMarkdown 把 img load 转发成可冒泡的 chat-md-img-load，这里按贴底态
// 决定回底——上翻阅读不被劫持（守卫与 scrollToBottom 既有口径一致）。
function onContentImageLoad() {
  if (props.nearBottom) props.scrollToBottom(false);
}

function onScroll(e) {
  const el = e?.target;
  if (!el) return;
  const near = el.scrollHeight - el.scrollTop - el.clientHeight < 120;
  if (near) unseenCount.value = 0;
  props.setNearBottom(near);
}

// 点击回底：先置回贴底态（浮钮立即消失、守卫解除），force 滚动由
// scrollToBottom 的 nextTick 落地；随后真实 scroll 事件会以几何值再确认一次。
function jumpToBottom() {
  unseenCount.value = 0;
  props.setNearBottom(true);
  props.scrollToBottom(true);
}

function steerStatusLabel(item) {
  switch (item?.status) {
    case 'sent':
      return t('chat_steerSent');
    case 'queued':
      return t('chat_steerQueued');
    case 'applied':
      return t('chat_steerApplied');
    case 'not_running':
      return t('chat_steerNotRunning');
    case 'downgraded':
      // not_running 降级改发成功后的中性终态（内容已转普通消息，不再渲染
      // 「未生效」的误导性失败语气）。
      return t('chat_steerDowngraded');
    case 'unknown':
      // 未知 result（含未来新增值如 held）：中性渲染，不误标失败（评审折叠项）
      return t('chat_steerUnknown', { result: item?.result || t('chat_steerUnknownResult') });
    default:
      return t('chat_steerFailed');
  }
}
</script>
