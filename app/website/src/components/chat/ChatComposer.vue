<template>
  <!-- Input -->
  <div class="border-t border-slate-200 p-4 dark:border-slate-700">
    <!-- steer 阻断提示（Task 4）：壳 running 且无可用 steer 目标
         （claude_/codex_ 壳无 managed id；agentcore 裸 id 已回退 entry.id），
         插话不可能（不发帧、绝不引导重发为普通消息）——常驻说明而非提交后报错。 -->
    <div
      v-if="steerBlocked"
      data-testid="chat-steer-blocked-hint"
      :class="HINT_BAR_CLASS"
    >
      {{ t('chat_steerBlocked') }}
    </div>
    <!-- 审批等待期硬拦提示（Task 10，对齐手机端 spec §C 防顶翻）：活跃会话
         挂着待审批卡时 sendDisabled=true（textarea 与发送键同源禁用），提交新
         消息/插话会顶掉待审批把会话打翻成 failed——常驻说明而非提交后报错。
         与 steer 阻断提示不互斥（running+审批并存可同屏叠加）；停止键不受
         硬拦（审批等待期停止是合法自救）。 -->
    <div
      v-if="approvalBlocked"
      data-testid="chat-approval-block-hint"
      :class="HINT_BAR_CLASS"
    >
      {{ t('chat_approvalBlockHint') }}
    </div>
    <!-- 内核整体不可发起（DEBT-11）：矩阵把该内核判成 available=false（OpenCode /
         Gemini / Pi 仅检测上报，装了 CLI 也不能远程发起）→ 输入与发送键同源禁用，
         原因常驻；停止键不受拦（运行中的自救出口）。矩阵缺席按可用，不锁 UI。 -->
    <div
      v-if="providerBlock"
      data-testid="chat-provider-block-hint"
      :class="HINT_BAR_CLASS"
    >
      {{ providerBlock }}
    </div>
    <!-- 撤回编辑态 banner（Task 13）：截断警告 + 取消出口；编辑态下发送键位
         换「确认重发」（label 由 useAliangChat.sendButtonLabel 单源切换），点击
         经 recall-confirm 走 sendRecall；禁用语义与发送键同源（sendDisabled——
         审批硬拦同样拦住确认重发）。 -->
    <ChatRecallBanner
      v-if="recallActive"
      @cancel="emit('recall-cancel')"
    />
    <div class="flex items-end gap-2">
      <div class="relative min-w-0 flex-1">
        <div
          v-if="slashOpen && slashMatches.length"
          class="absolute bottom-full left-0 z-20 mb-2 max-h-60 w-full overflow-auto rounded-lg border border-slate-200 bg-white shadow-lg dark:border-slate-600 dark:bg-slate-800"
        >
          <button
            v-for="(c, i) in slashMatches"
            :key="c.name"
            type="button"
            class="flex w-full items-baseline gap-2 px-3 py-2 text-left text-sm transition hover:bg-primary/10"
            :class="i === slashIndex ? 'bg-primary/10' : ''"
            @click="emit('slash-apply', c)"
            @mouseenter="emit('slash-index', i)"
          >
            <span class="font-mono font-medium text-primary">/{{ c.name }}</span>
            <span v-if="c.arg_hint" class="font-mono text-xs text-slate-400">{{ c.arg_hint }}</span>
            <span class="truncate text-xs text-slate-500 dark:text-slate-400">{{ c.description }}</span>
          </button>
        </div>
        <!-- 图片附件 chips（spec 2026-11-05-chat-image-pipeline §3.6）：已上传
             待发送的引用，可单独移除；上传中显示状态行（sendDisabled 已含
             uploading 禁发）。 -->
        <div
          v-if="pendingAttachments.length || attachmentUploading"
          class="mb-2 flex flex-wrap items-center gap-2"
          data-testid="chat-attach-chips"
        >
          <span
            v-for="attachment in pendingAttachments"
            :key="attachment.uid || attachment.ref"
            class="flex items-center gap-1 rounded-full border border-slate-200 bg-white px-2.5 py-1 text-xs text-slate-600 dark:border-slate-600 dark:bg-slate-800 dark:text-slate-300"
          >
            <span class="material-symbols-outlined text-[14px] leading-none text-primary">image</span>
            <span class="max-w-[160px] truncate">{{ attachment.name }}</span>
            <button
              type="button"
              :aria-label="t('chat_attachRemove')"
              :title="t('chat_attachRemove')"
              class="flex h-5 w-5 items-center justify-center rounded-full text-slate-400 transition hover:bg-slate-100 hover:text-slate-600 dark:hover:bg-slate-700 dark:hover:text-slate-200"
              @click="emit('remove-attachment', attachment.uid || attachment.ref)"
            >
              <span class="material-symbols-outlined text-[12px] leading-none">close</span>
            </button>
          </span>
          <span v-if="attachmentUploading" class="text-xs text-slate-400">{{ t('chat_attachUploading') }}</span>
        </div>
        <!-- 胶囊容器 + 自增高 textarea（≤6 行 = 144px）+ 动作键内嵌。focus
             环挂在容器 focus-within 上。动作键内嵌（2026-11-04 圆角直角混存
             修复）：等高 pill(16px 圆角)外贴 rounded-lg 按钮读作「圆角胶囊+
             直角方块」；键收进 pill 后全部圆角同族，多行增高时键贴底。 -->
        <div
          class="flex items-end gap-1.5 rounded-2xl border border-slate-200 bg-white p-1.5 pl-2 transition focus-within:border-primary dark:border-slate-600 dark:bg-slate-800"
        >
          <!-- 图片选择按钮（spec §3.6）：隐藏 file input，回形针按钮触发。
               上传动作经函数 prop 交 useAliangChat（session 键与发送同源）。
               min-h-[40px] 全端生效（不随 md 折叠回 0）：空输入时桌面端不再被
               autosize 压成 ~36px 细条（2026-11-04 用户反馈「太矮」）。autosize
               的内联 height 低于 40 时由 CSS min-height 兜底钳制。 -->
          <button
            v-if="addAttachmentFiles"
            type="button"
            data-testid="chat-attach-button"
            :aria-label="t('chat_attachAdd')"
            :title="imageCap.supported ? t('chat_attachAdd') : imageCap.reason"
            :disabled="disabled || !imageCap.supported"
            :data-cap-unsupported="imageCap.supported ? undefined : 'true'"
            class="mb-0.5 flex h-10 shrink-0 items-center justify-center rounded-xl px-1.5 text-slate-400 transition hover:bg-slate-100 hover:text-primary disabled:cursor-not-allowed disabled:opacity-50 md:h-9 dark:hover:bg-slate-700"
            @click="fileInputEl && fileInputEl.click()"
          >
            <span class="material-symbols-outlined text-[18px] leading-none">attach_file</span>
          </button>
          <input
            v-if="addAttachmentFiles"
            :ref="bindFileInputEl"
            type="file"
            class="hidden"
            multiple
            accept="image/png,image/jpeg,image/gif,image/webp"
            :aria-label="t('chat_attachAdd')"
            @change="onFilesPicked"
          />
          <textarea
            :ref="bindInputEl"
            v-model="inputModel"
            rows="1"
            :placeholder="placeholder"
            :disabled="inputDisabled"
            class="chat-composer-field min-h-[36px] min-w-0 w-full flex-1 resize-none bg-transparent px-2 py-2 text-sm text-slate-700 outline-none placeholder:text-slate-400 dark:text-slate-100 dark:placeholder:text-slate-500"
            @input="onInput"
            @keydown="onInputKeydown"
            @blur="closeSlashDeferred"
          ></textarea>
          <!-- 动作槽（Task 9，对齐手机端交替语义）：非 running → 发送键；running
               且输入非空 → 发送键（点击走既有 steer 分流——emit('send') 不变，
               label 沿用 插话中/发送，disabled 沿用 sendDisabled）；running 且输入
               空 → 停止键（emit('stop') 接 ai.stop，目标 id 与 steer 同构）。
               审批等待期 textarea 禁用，带草稿时用户清不了空——放宽让停止键
               成为自救出口；非审批态仍要求空输入（避免误触打断运行中回合）。
               steerBlocked 时停止键整体隐藏：claude_/codex_ 壳无 stop 目标，点了
               静默无帧（同插话阻断根因），blocked 提示条已说明处境——占住键位只会
               制造「可点但无效」的死按钮。移动端 h-10 保 40px 触控底线，桌面 h-9
               与 pill 比例协调。 -->
          <button
            v-if="running && (!hasInput || approvalBlocked) && !steerBlocked"
            type="button"
            data-testid="chat-stop-button"
            class="mb-0.5 flex h-10 shrink-0 items-center gap-1 rounded-xl bg-slate-200 px-3 text-sm font-semibold text-slate-500 transition hover:bg-slate-300 md:h-9 md:px-3.5 dark:bg-slate-700 dark:text-slate-400 dark:hover:bg-slate-600"
            @click="emit('stop')"
          >
            <span class="material-symbols-outlined text-base leading-none">stop_circle</span>
            <span>{{ t('chat_stop') }}</span>
          </button>
          <button
            v-else
            type="button"
            data-testid="chat-send-button"
            class="mb-0.5 h-10 shrink-0 rounded-xl bg-primary px-3.5 text-sm font-semibold text-white transition hover:bg-primary/90 md:h-9 md:px-4"
            :disabled="inputDisabled"
            @click="onSendAction"
          >{{ label }}</button>
        </div>
      </div>
    </div>
    <!-- 工具行 slot(ChatComposerTools 经 ChatPage 注入):权限模式/模型/effort
         chips,学 Cursor/VSCode 挂输入框下缘。 -->
    <slot name="tools"></slot>
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue';
import { useI18n } from '../../i18n';import { isComposingEvent } from '../../composables/useAliangChat';
import { useProviderCapabilities } from '../../composables/useProviderCapabilities';
import ChatRecallBanner from './ChatRecallBanner.vue';

// 自增高上限：144px ≈ 6 行（行高 20px + 上下 padding）。
const TEXTAREA_MAX_HEIGHT = 144;

// 同族提示条（steer 阻断 / 审批硬拦）的公共 class 串：两处提示同一定式，
// 下次加 role="status" 等属性时只改这一处。
const HINT_BAR_CLASS = 'mb-2 rounded-lg border border-slate-200 bg-slate-100 px-3 py-2 text-xs text-slate-500 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300';

const props = defineProps({
  modelValue: { type: String, default: '' },
  disabled: { type: Boolean, default: false },
  // provider:当前会话内核(RUN-08 能力矩阵按内核禁用不支持的控件并给原因)。
  provider: { type: String, default: 'agentcore' },
  label: { type: String, default: '' },
  placeholder: { type: String, default: '' },
  // running（会话级并集判定：本地流式气泡 OR 设备壳清单/快照 running）→
  // 动作槽进入 发送/停止 交替语义（Task 9；门控源与 steer 分流同源）。
  running: { type: Boolean, default: false },
  steerBlocked: { type: Boolean, default: false },
  // 审批等待期硬拦（Task 10）：ChatPage 从 activeApprovals.length>0 接线——
  // true 时渲染提示条；输入/发送键的禁用由 disabled（=sendDisabled）同源承担。
  // 撤回编辑态（Task 13）：true 时渲染截断警告 banner、slash 补全禁用、发送
  // 动作（含 Enter）改发 recall-confirm（状态机与发送链在 useAliangChat）。
  approvalBlocked: { type: Boolean, default: false },
  // 撤回编辑态（Task 13）：banner 挂载 + slash 禁用 + 发送动作分流（见上）。
  recallActive: { type: Boolean, default: false },
  // slash 补全状态由 useAliangChat 持有（命令缓存被帧路由写、open/index 被
  // 输入事件写），本组件经 props 读、事件回写。
  slashOpen: { type: Boolean, default: false },
  slashMatches: { type: Array, default: () => [] },
  slashIndex: { type: Number, default: 0 },
  // 输入框元素交接：createConversation/applySlash 在 nextTick 里 focus（元素
  // 在本组件渲染，焦点驱动仍在 useAliangChat，与拆分前 ref="inputRef" 等价）。
  setInputEl: { type: Function, required: true },
  // 图片附件（spec §3.6）：pending 列表+上传/移除动作由 useAliangChat 持有
  // （session 键与发送同源），经函数 prop 注入（setInputEl 同款惯例）。
  pendingAttachments: { type: Array, default: () => [] },
  attachmentUploading: { type: Boolean, default: false },
  addAttachmentFiles: { type: Function, default: null },
  removePendingAttachment: { type: Function, default: null },
});

// RUN-08:图片附件按内核能力矩阵判定;不支持时按钮禁用、title 给原因。
const imageCap = computed(() => useProviderCapabilities().capability(props.provider, 'image_input'));
// DEBT-11:内核整体不可发起(矩阵 available=false)→ 输入/发送同源禁用并给原因。
const providerBlock = computed(() => {
  const info = useProviderCapabilities().providerInfo(props.provider);
  return info.known && !info.available ? info.unavailableReason : '';
});
const inputDisabled = computed(() => props.disabled || !!providerBlock.value);

const emit = defineEmits([
  'update:modelValue',
  'send',
  // running 且输入空时停止键的点击出口（Task 9）：ChatPage 接 stopRun 发 ai.stop。
  'stop',
  // 撤回编辑态的动作出口（Task 13）：confirm → sendRecall（ChatPage 以活跃
  // 会话落值）；cancel → cancelRecall（恢复进入前草稿）。
  'recall-confirm',
  'recall-cancel',
  'slash-apply',
  'slash-index',
  'slash-close',
  'slash-input',
  // 图片附件（spec §3.6）：移除单个已上传 pending 引用（ChatPage 接
  // removePendingAttachment）。
  'remove-attachment',
]);

const { t } = useI18n();

// 图片附件（spec §3.6）：file input 元素交接（setInputEl 同款函数 prop 惯例
// ——元素在本组件渲染）+ 选中即交 useAliangChat 上传；input value 复位以便
// 同名文件可重复选择。
const fileInputEl = ref(null);

function bindFileInputEl(el) {
  fileInputEl.value = el;
}

function onFilesPicked(event) {
  if (typeof props.addAttachmentFiles === 'function') {
    props.addAttachmentFiles(event.target.files);
  }
  event.target.value = '';
}

// 发送动作分流（Task 13）：编辑态下按钮点击与 Enter 都改发 recall-confirm，
// ChatPage 侧路由到 sendRecall；常规路径原样 emit('send')。
function onSendAction() {
  if (providerBlock.value) return;
  if (props.recallActive) {
    emit('recall-confirm');
    return;
  }
  emit('send');
}

// 输入是否「实义非空」：空白按空判定——与 sendMessage 的 trim 守卫同口径，
// 别让「看似可发、点了无操作」的死发送键占住停止键位。
const hasInput = computed(() => props.modelValue.trim() !== '');

// 经 computed 承接原生 v-model：保留 Vue 对 IME 组合期的守卫语义（组合期间
// 不回写），事件顺序与拆分前一致（v-model 先写值，@input 再做 slash 求值）。
const inputModel = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
});

// 自增高：输入即按内容撑开（auto → min(scrollHeight, 144px)）；发送后
// modelValue 清空，watch 复位单行。scrollHeight ≤ 0（未布局/隐藏期测量）
// 不写内联高度——写 0 会留下 height:0px 残留，靠 CSS min-height 兜底是
// 脆弱形态（2026-11-04 实测 bind 期测出 0 的高度残留）。
function autosize() {
  const el = inputEl;
  if (!el) return;
  el.style.height = 'auto';
  const h = el.scrollHeight;
  if (h > 0) el.style.height = `${Math.min(h, TEXTAREA_MAX_HEIGHT)}px`;
}

function resetHeight() {
  const el = inputEl;
  if (!el) return;
  el.style.height = 'auto';
}

// 函数 ref 双职：本地记录元素（自增高用），同时把元素交接给 useAliangChat
// （焦点驱动权仍在彼处，createConversation/applySlash 的 nextTick focus 不变；
// 卸载时以 null 落值，两侧同步清空）。元素交接即 autosize 的确切可用时机：
// 挂载初值（恢复草稿等）在此同步一次高度。
let inputEl = null;
function bindInputEl(el) {
  inputEl = el;
  props.setInputEl(el);
  if (el) autosize();
}

function onInput() {
  autosize();
  emit('slash-input');
}

// 发送后（或任意清空）复位单行；外部赋值（e2e fill/applySlash 补全）走
// 同一 watcher 同步高度。挂载初值的高度同步由 bindInputEl 交接回调承担
// （元素可用的确切时机）——不设 immediate：setup 期模板 ref 未绑定，
// immediate 只会撞 autosize 空守卫空转。
watch(() => props.modelValue, (v) => {
  if (!v) {
    resetHeight();
    return;
  }
  autosize();
});

// Unified keydown so the popup can intercept arrows/enter/tab/escape before the
// send-on-enter binding fires.
function onInputKeydown(e) {
  // IME 组合期守卫（Task 8 新增，textarea 迁移时顺带补齐——原 input 迁移自
  // 拆分前时代的预存缺口）：组合期 Enter/Esc/方向键归属输入法（确认候选词/
  // 取消组合/选词），不发送、不 preventDefault、不触发 slash 键盘流。
  if (isComposingEvent(e)) return;
  const matches = props.slashMatches;
  if (props.slashOpen && matches.length) {
    if (e.key === 'ArrowDown') {
      emit('slash-index', (props.slashIndex + 1) % matches.length);
      e.preventDefault();
      return;
    }
    if (e.key === 'ArrowUp') {
      emit('slash-index', (props.slashIndex - 1 + matches.length) % matches.length);
      e.preventDefault();
      return;
    }
    if (e.key === 'Enter' || e.key === 'Tab') {
      emit('slash-apply', matches[props.slashIndex] || matches[0]);
      e.preventDefault();
      return;
    }
    if (e.key === 'Escape') {
      emit('slash-close');
      e.preventDefault();
      // 弹层在本输入框内消化,不冒泡:否则事件继续上行使全局 Esc 层(页面
      // 返回层)二次响应,关弹层的同时把聊天页也关掉(旧链的预存双关,
      // ChatPage 兜底 handler 收编进层级栈后由此处 stopPropagation 封口)
      e.stopPropagation();
      return;
    }
  }
  if (e.key === 'Enter') {
    // Shift+Enter 换行（textarea 语义），裸 Enter 发送。
    if (e.shiftKey) return;
    e.preventDefault();
    onSendAction();
  }
}

// Close the popup shortly after the input loses focus so a click on a popup
// item still registers (mousedown fires before blur).
function closeSlashDeferred() {
  setTimeout(() => { emit('slash-close'); }, 150);
}
</script>

<style scoped>
/* 免疫性兜底(2026-11-04「圆角直角混存」实锤):某浏览器层来源(本机 Chrome
   实测 UA 级蓝色 border+ring 挂在 textarea 上,页面 author 规则遍历与 CDP
   getMatchedStylesForNode 双双查无此规则)给聚焦框画出直角,叠在圆角 pill
   里。author !important 在级联中压过 UA/用户层一切声明——这里强制裸形态,
   焦点态由 pill 的 focus-within 统一表达,圆角给 12px 防残留描边露角。 */
.chat-composer-field {
  border: none !important;
  box-shadow: none !important;
  border-radius: 12px !important;
}
</style>
