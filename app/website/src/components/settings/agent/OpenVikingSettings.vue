<template>
  <!-- OpenViking 跨设备记忆(Phase2 spec §7.7 + 批次 1 spec §5.6)。范式照
       PeerMCPSettings 两段式:①emit 让父页持久化 customer.openviking;②apply 端点
       带同一份载荷立即对齐三处(不等下个 boot)。三态=托管/BYO/关。
       状态区一律取 status.*(运行态),不取未保存的表单态;首个命中。
       删除云端记忆按钮按 status.* 显隐:仅「已启用且卡片为自带」时隐藏(与 Go 侧
       的拒绝条件一致);关闭态下它是唯一的删除通道,不能藏。 -->
  <div class="flex h-full flex-col rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-background-dark">
    <div class="flex items-start gap-3">
      <div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
        <span class="material-symbols-outlined">psychology</span>
      </div>
      <div class="min-w-0 flex-1">
        <div class="flex items-center gap-2">
          <h2 class="text-base font-bold text-slate-900 dark:text-white">{{ t('openViking_title') }}</h2>
          <!-- 「平台托管」徽标仅在托管模式渲染(自带模式挂着它就是假话) -->
          <span
            v-if="status.mode === 'managed'"
            class="rounded bg-primary/10 px-1.5 py-0.5 text-[10px] font-bold text-primary"
            data-testid="openviking-managed-badge"
          >{{ t('openViking_managed') }}</span>
        </div>
        <p class="mt-1 text-xs leading-5 text-slate-500 dark:text-slate-400">{{ t('openViking_description') }}</p>
      </div>
    </div>

    <!-- 三态接入模式 -->
    <fieldset class="mt-5 border-y border-slate-100 py-3 dark:border-slate-800" data-testid="openviking-mode">
      <legend class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ t('openViking_mode') }}</legend>
      <label
        v-for="opt in modeOptions"
        :key="opt.value"
        class="mt-2 flex min-h-9 cursor-pointer items-center gap-2.5 text-sm text-slate-700 dark:text-slate-200"
      >
        <input
          type="radio"
          name="openviking-mode"
          :data-testid="'openviking-mode-' + opt.value"
          class="h-4 w-4 shrink-0 border-slate-300 text-primary focus:ring-primary/20 dark:border-slate-600 dark:bg-slate-900"
          :checked="form.mode === opt.value"
          :disabled="loading || saving"
          @change="form.mode = opt.value"
        />
        <span class="min-w-0">
          <span class="block text-xs font-semibold">{{ t(opt.labelKey) }}</span>
          <span class="mt-0.5 block text-[11px] leading-4 text-slate-500 dark:text-slate-400">{{ t(opt.descKey) }}</span>
        </span>
      </label>
    </fieldset>

    <!-- BYO 字段(仅自带模式) -->
    <template v-if="form.mode === 'byo'">
      <label class="flex min-h-11 flex-col justify-center gap-1 border-b border-slate-100 py-3 dark:border-slate-800">
        <span class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ t('openViking_endpoint') }}</span>
        <input
          v-model.trim="form.byoEndpoint"
          type="text"
          data-testid="openviking-endpoint"
          :placeholder="t('openViking_endpointPlaceholder')"
          class="h-9 rounded-lg border border-slate-200 px-2.5 text-xs text-slate-800 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
          :disabled="loading || saving"
        />
      </label>
      <label class="flex min-h-11 flex-col justify-center gap-1 border-b border-slate-100 py-3 dark:border-slate-800">
        <span class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ t('openViking_apiKey') }}</span>
        <input
          v-model.trim="form.byoApiKey"
          type="password"
          data-testid="openviking-api-key"
          autocomplete="off"
          class="h-9 rounded-lg border border-slate-200 px-2.5 text-xs text-slate-800 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
          :disabled="loading || saving"
        />
        <span class="text-[11px] leading-4 text-slate-500 dark:text-slate-400">{{ t('openViking_apiKeyHint') }}</span>
      </label>
    </template>

    <!-- 状态区(spec §5.6 状态表:自上而下首个命中,一律取 status.*) -->
    <div class="mt-3 flex flex-wrap items-center gap-2 text-[11px]" data-testid="openviking-status" aria-live="polite">
      <span
        class="inline-flex items-center gap-1 rounded px-2 py-0.5 font-bold"
        :class="statusView.light.className"
        data-testid="openviking-state"
      >{{ t(statusView.light.key, statusView.light.params) }}</span>
      <!-- 「已暂停」是独立徽标,不占状态行:叠加在 ok / partial / 探测中 / 服务不可达各行 -->
      <template v-if="statusView.paused">
        <span
          class="rounded bg-slate-200 px-2 py-0.5 font-bold text-slate-700 dark:bg-slate-600/40 dark:text-slate-200"
          data-testid="openviking-paused-badge"
        >{{ t('openViking_pausedBadge') }}</span>
        <span class="text-slate-500 dark:text-slate-400">{{ t('openViking_memorySwitchOffNote') }}</span>
      </template>
      <span
        v-for="line in statusView.aux"
        :key="line"
        class="break-words text-slate-500 dark:text-slate-400"
        data-testid="openviking-status-aux"
      >{{ line }}</span>
      <span
        v-if="statusView.captureStats"
        class="break-words text-slate-500 dark:text-slate-400"
        data-testid="openviking-capture-stats"
      >{{ statusView.captureStats }}</span>
      <button
        v-if="statusView.retry"
        type="button"
        class="rounded border border-slate-200 px-2 py-0.5 font-bold text-slate-600 hover:border-primary/40 hover:bg-primary/5 disabled:opacity-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-primary/10"
        data-testid="openviking-retry"
        :disabled="applying"
        @click="retry"
      >{{ t('openViking_retry') }}</button>
      <template v-if="statusView.takeOver">
        <button
          type="button"
          class="rounded bg-amber-50 px-2 py-0.5 font-bold text-amber-700 hover:bg-amber-100 disabled:opacity-50 dark:bg-amber-900/30 dark:text-amber-300 dark:hover:bg-amber-900/50"
          data-testid="openviking-takeover"
          :disabled="isDirty || applying"
          @click="takeOver"
        >{{ t('openViking_takeOver') }}</button>
        <span
          v-if="isDirty"
          class="text-slate-500 dark:text-slate-400"
          data-testid="openviking-takeover-dirty-hint"
        >{{ t('openViking_takeOverDirtyHint') }}</span>
      </template>
      <span v-if="statusError" class="w-full break-words text-amber-600 dark:text-amber-400">{{ statusError }}</span>
    </div>

    <!-- 云端记忆全量删除(spec 2026-11-27 §6.3 + 批次 1 §5.6):仅「已启用且卡片
         为自带」时隐藏;提示与按钮互斥、共用同一个条件——托管态与关闭态都不出现
         这句提示。两击确认。 -->
    <div v-if="openVikingPurgeAvailable(status)" class="mt-3" data-testid="openviking-purge">
      <button v-if="!purgeConfirming" type="button" class="text-[11px] font-medium text-slate-500 hover:text-red-600 dark:text-slate-400 dark:hover:text-red-400" data-testid="openviking-purge-start" @click="purgeConfirming = true">
        {{ t('openViking_purge') }}
      </button>
      <template v-else>
        <span class="mr-2 text-[11px] text-slate-500 dark:text-slate-400">{{ t('openViking_purgeHint') }}</span>
        <!-- in-flight 双禁用:确认防连点;取消防请求途中把确认 UI 藏掉(请求仍继续) -->
        <button type="button" class="mr-2 rounded bg-red-600 px-2 py-1 text-[11px] font-bold text-white hover:bg-red-500 disabled:opacity-50 disabled:hover:bg-red-600" data-testid="openviking-purge-confirm" :disabled="purging" @click="purge">
          {{ t('openViking_purgeConfirm') }}
        </button>
        <button type="button" class="text-[11px] text-slate-400 hover:text-slate-600 disabled:opacity-50 disabled:hover:text-slate-400" data-testid="openviking-purge-cancel" :disabled="purging" @click="purgeConfirming = false">
          {{ t('sys_cancel') }}
        </button>
      </template>
      <span v-if="purgeOk" class="mt-1 block text-[11px] text-emerald-600" data-testid="openviking-purge-ok">{{ t('openViking_purgeSuccess') }}</span>
    </div>
    <span v-else class="mt-3 block text-[11px] text-slate-400 dark:text-slate-500" data-testid="openviking-purge-byo-hint">
      {{ t('openViking_purgeByoHint') }}
    </span>

    <button
      type="button"
      data-testid="openviking-save"
      class="mt-auto inline-flex h-11 self-end items-center gap-1.5 rounded-lg bg-primary px-4 text-xs font-bold text-white transition-colors hover:bg-primary/90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/30 disabled:opacity-50"
      :disabled="loading || saving"
      @click="save"
    >
      {{ saving ? t('openViking_saving') : t('openViking_save') }}
    </button>
  </div>
</template>

<script>
import { useI18n } from '../../../i18n';
import { showErrorDialog } from '../../../composables/useErrorDialog';
import { getOpenVikingStatus, applyOpenVikingNow, purgeOpenViking } from '../../../services/agentApi';

const MODE_OPTIONS = [
  { value: 'managed', labelKey: 'openViking_modeManaged', descKey: 'openViking_modeManagedDesc' },
  { value: 'byo', labelKey: 'openViking_modeByo', descKey: 'openViking_modeByoDesc' },
  { value: 'off', labelKey: 'openViking_modeOff', descKey: 'openViking_modeOffDesc' },
];

const LIGHT = {
  gray: 'bg-slate-100 text-slate-500 dark:bg-slate-700/40 dark:text-slate-400',
  red: 'bg-red-50 text-red-600 dark:bg-red-900/30 dark:text-red-300',
  amber: 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300',
  green: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300',
};

// apply 之后追加的延迟刷新间隔:取回异步拨测的结果(拨测 5 秒超时,必须异步)。
const DELAYED_STATUS_REFRESH_MS = 6000;

// 状态区初始值:wiring_state 为空串 = 尚未加载(等价旧 runtime 的渲染,不冒进)。
function emptyStatus() {
  return {
    enabled: false,
    mode: '',
    registered: false,
    probe_healthy: false,
    probe_fails: 0,
    byo_detected: false,
    byo_surface: '',
    wiring_state: '',
    last_attempt_at: '',
    last_ok_at: '',
    last_error: '',
    memory_enabled: true,
    capture_paused_by_memory: false,
    capture_ok: 0,
    capture_failed: 0,
    capture_unproductive: 0,
    capture_last_at: '',
    capture_last_error: '',
    capture_last_outcome: '',
  };
}

function str(v) {
  return typeof v === 'string' ? v : '';
}

// 删除云端记忆按钮可见性:仅当 status.enabled && status.mode === 'byo' 时隐藏
// (与 Go 侧 byo_not_supported 的拒绝条件一致)。按 status.* 而不是表单态——
// 关闭态下该按钮是唯一的删除通道,不能因为「保存模式为自带」而藏掉。
export function openVikingPurgeAvailable(status) {
  return !(status && status.enabled && status.mode === 'byo');
}

export default {
  name: 'OpenVikingSettings',
  setup() {
    const { t } = useI18n();
    return { t };
  },
  props: {
    config: { type: Object, default: () => ({}) },
    loading: { type: Boolean, default: false },
    saving: { type: Boolean, default: false },
    error: { type: String, default: '' },
    successMessage: { type: String, default: '' }
  },
  emits: ['save'],
  data() {
    const initial = this.formFromConfig(this.config);
    return {
      form: initial,
      // off 态下记住最近的非 off 模式:回开不丢 BYO 输入
      lastOnMode: initial.mode === 'off' ? 'managed' : initial.mode,
      status: emptyStatus(),
      statusError: '',
      applying: false,
      purgeConfirming: false,
      purging: false,
      purgeOk: false,
      purgeOkTimer: null,
      delayedStatusTimer: null
    };
  },
  computed: {
    modeOptions() {
      return MODE_OPTIONS;
    },
    // 表单有未保存修改:接管按钮禁用的依据(接管按「已保存」的配置改写三处)。
    isDirty() {
      const saved = this.formFromConfig(this.config);
      return saved.mode !== this.form.mode
        || saved.byoEndpoint !== this.form.byoEndpoint
        || saved.byoApiKey !== this.form.byoApiKey;
    },
    // 状态区(spec §5.6 状态表,自上而下首个命中;一律取 status.*)。
    statusView() {
      const s = this.status;
      const view = {
        light: { key: 'openViking_stateProbing', className: LIGHT.gray, params: {} },
        aux: [],
        captureStats: '',
        retry: false,
        takeOver: false,
        paused: false,
      };
      const light = (key, tone, params = {}) => ({ key, className: LIGHT[tone], params });
      // 旧 runtime(无 wiring_state 字段):状态卡显示「需升级 agent」,接管按钮不出现
      if (!s.wiring_state) {
        view.light = light('openViking_stateLegacy', 'gray');
        return view;
      }
      if (!s.enabled) {
        if (s.last_error) {
          // 红:已关闭(清理未完成)
          view.light = light('openViking_stateOffDirty', 'red');
          view.aux.push(s.last_error);
          view.retry = true;
        } else {
          view.light = light('openViking_statusOff', 'gray');
        }
        return view;
      }
      switch (s.wiring_state) {
        case 'byo':
          view.light = light('openViking_stateByo', 'amber');
          view.aux.push(this.t(s.byo_surface === 'registry' ? 'openViking_byoRegistryNote' : 'openViking_byoClaudeNote'));
          view.takeOver = true;
          break;
        case 'idle':
          view.light = light('openViking_stateIdle', 'gray');
          view.retry = true;
          break;
        case 'failed':
          view.light = light('openViking_stateFailed', 'red');
          // Go 侧 failed / partial 必有原因;万一为空不留空的辅助说明行。
          if (s.last_error) {
            view.aux.push(s.last_error);
          }
          if (s.last_attempt_at) {
            view.aux.push(this.t('openViking_attemptAt', { time: s.last_attempt_at }));
          }
          view.retry = true;
          break;
        case 'partial':
          view.light = light('openViking_statePartial', 'amber');
          if (s.last_error) {
            view.aux.push(s.last_error);
          }
          view.retry = true;
          // claude 提示态叠加 codex 块同步失败时结果也是 partial:未改写提示与
          // 接管入口在这一态同样要有(与 byo 行、ok 行同口径)。
          if (s.byo_surface) {
            view.aux.push(this.t(s.byo_surface === 'registry' ? 'openViking_byoRegistryNote' : 'openViking_byoClaudeNote'));
            view.takeOver = true;
          }
          break;
        case 'ok':
          if (Number(s.probe_fails) >= 3) {
            view.light = light('openViking_stateUnreachable', 'red', { count: Number(s.probe_fails) });
            view.captureStats = this.captureStatsText();
          } else if (!s.probe_healthy) {
            view.light = light('openViking_stateProbing', 'gray');
            view.captureStats = this.captureStatsText();
          } else {
            view.light = light('openViking_stateWired', 'green');
            if (s.last_ok_at) {
              view.aux.push(this.t('openViking_wiredAt', { time: s.last_ok_at }));
            }
            view.captureStats = this.captureStatsText();
          }
          if (s.byo_surface === 'claude') {
            view.aux.push(this.t('openViking_byoClaudeNote'));
            view.takeOver = true;
          }
          if (s.last_error) {
            view.aux.push(this.t('openViking_refreshFailed', { error: s.last_error }));
          }
          if (s.capture_last_outcome === 'unproductive') {
            view.aux.push(this.t('openViking_captureUnproductive'));
          }
          break;
        default:
          view.light = light('openViking_stateProbing', 'gray');
          break;
      }
      // 「已暂停」徽标:叠加在 ok(含探测中 / 服务不可达)与 partial 行
      view.paused = !!s.capture_paused_by_memory && (s.wiring_state === 'ok' || s.wiring_state === 'partial');
      return view;
    }
  },
  watch: {
    // 父页持久化失败走全局弹窗(2026-11-17 定案)
    error: {
      immediate: true,
      handler(next) {
        if (next) {
          showErrorDialog(next);
        }
      }
    },
    config: {
      deep: true,
      handler(nextConfig) {
        this.form = this.formFromConfig(nextConfig);
        if (this.form.mode !== 'off') {
          this.lastOnMode = this.form.mode;
        }
      }
    }
  },
  mounted() {
    this.loadStatus();
  },
  beforeUnmount() {
    if (this.delayedStatusTimer) clearTimeout(this.delayedStatusTimer);
    if (this.purgeOkTimer) clearTimeout(this.purgeOkTimer);
  },
  methods: {
    // 模板可见性:裸 <script> 导出模板解析不到,必须经 methods 暴露
    openVikingPurgeAvailable,
    formFromConfig(cfg) {
      const ov = cfg?.openviking || {};
      // 显式 false 才视为关(后端契约默认开,2026-11-26 与 types.go 翻转同步);
      // 未配置段/未设 enabled 一律镜像后端默认开。mode 缺省按 managed。
      const enabled = ov.enabled !== false;
      const rawMode = typeof ov.mode === 'string' && ov.mode.trim() ? ov.mode.trim().toLowerCase() : 'managed';
      const mode = !enabled ? 'off' : (rawMode === 'byo' ? 'byo' : 'managed');
      return {
        mode,
        byoEndpoint: typeof ov.endpoint === 'string' ? ov.endpoint.trim() : '',
        byoApiKey: typeof ov.api_key === 'string' ? ov.api_key.trim() : ''
      };
    },
    // 沉淀统计 =「本次运行以来已沉淀 N 次 · 失败 M 次 · 未产出 K 次 · 最近 <时间>」;
    // capture_last_error 非空时并列显示。计数与时间只存 runtime 进程内存,重启归零。
    captureStatsText() {
      const s = this.status;
      let text = this.t('openViking_captureStats', {
        ok: Number(s.capture_ok) || 0,
        failed: Number(s.capture_failed) || 0,
        unproductive: Number(s.capture_unproductive) || 0,
      });
      if (s.capture_last_at) {
        text += ` · ${this.t('openViking_captureLastAt', { time: s.capture_last_at })}`;
      }
      if (s.capture_last_error) {
        text += ` · ${this.t('openViking_captureLastFailed', { error: s.capture_last_error })}`;
      }
      return text;
    },
    async loadStatus() {
      this.statusError = '';
      try {
        const data = await getOpenVikingStatus();
        this.status = {
          enabled: !!data?.enabled,
          mode: str(data?.mode),
          registered: !!data?.registered,
          probe_healthy: !!data?.probe_healthy,
          probe_fails: Number(data?.probe_fails) || 0,
          byo_detected: !!data?.byo_detected,
          byo_surface: str(data?.byo_surface),
          wiring_state: str(data?.wiring_state),
          last_attempt_at: str(data?.last_attempt_at),
          last_ok_at: str(data?.last_ok_at),
          last_error: str(data?.last_error),
          memory_enabled: data?.memory_enabled !== false,
          capture_paused_by_memory: !!data?.capture_paused_by_memory,
          capture_ok: Number(data?.capture_ok) || 0,
          capture_failed: Number(data?.capture_failed) || 0,
          capture_unproductive: Number(data?.capture_unproductive) || 0,
          capture_last_at: str(data?.capture_last_at),
          capture_last_error: str(data?.capture_last_error),
          capture_last_outcome: str(data?.capture_last_outcome),
        };
      } catch (e) {
        // 状态读失败不弹窗(卡主流程是保存);行内黄字透出真实原因。
        this.statusError = (e instanceof Error && e.message) || String(e || '');
      }
    },
    // apply 之后的状态刷新:立即一次 + 6 秒后再一次(取回异步拨测的结果)。
    async refreshStatusAfterApply() {
      await this.loadStatus();
      if (this.delayedStatusTimer) clearTimeout(this.delayedStatusTimer);
      this.delayedStatusTimer = setTimeout(() => {
        this.delayedStatusTimer = null;
        this.loadStatus();
      }, DELAYED_STATUS_REFRESH_MS);
    },
    applyErrorMessage(e) {
      return `${this.t('openViking_applyFailed')}:${(e instanceof Error && e.message) || String(e || '')}`;
    },
    buildPayload() {
      const on = this.form.mode !== 'off';
      return {
        enabled: on,
        // off 保留最近非 off 模式:回开不丢 BYO 输入(前端便利;保存恒显式落
        // enabled 布尔,后端 nil=默认开语义不受影响)
        mode: this.form.mode === 'off' ? this.lastOnMode : this.form.mode,
        endpoint: on && this.form.mode === 'byo' ? this.form.byoEndpoint : '',
        api_key: on && this.form.mode === 'byo' ? this.form.byoApiKey : ''
      };
    },
    async save() {
      if (this.form.mode === 'byo' && !this.form.byoApiKey) {
        showErrorDialog(this.t('openViking_byoKeyRequired'));
        return;
      }
      const payload = this.buildPayload();
      this.$emit('save', { ...(this.config || {}), openviking: payload });
      this.applying = true;
      try {
        // 载荷即真相:runtime 内存配置是启动快照,带上刚保存的段才立即生效。
        await applyOpenVikingNow({ openviking: payload });
      } catch (e) {
        // 持久化成功但 apply 失败要红显(runtime 三处可能仍是旧状态);partial /
        // byo 是 200,不弹红框,由状态区的琥珀色呈现。
        showErrorDialog(this.applyErrorMessage(e));
      } finally {
        this.applying = false;
      }
      // 无论 apply 成败都刷新状态:失败原因(状态已记录)靠刷新渲染出来。
      await this.refreshStatusAfterApply();
    },
    // 「重试」不带载荷:runtime 内存配置与每次保存同步,即当前已保存配置。
    // 失败不弹窗——原因由状态区红显(apply 返回 500 时状态已记录)。
    async retry() {
      if (this.applying) return;
      this.applying = true;
      try {
        await applyOpenVikingNow();
      } catch (e) {
        // 原因在状态区,不另弹窗
      } finally {
        this.applying = false;
      }
      await this.refreshStatusAfterApply();
    },
    // 「接管自带配置」:跳过 BYO 判定,按当前已保存的接入模式改写三处。表单有
    // 未保存修改时不执行(按钮已禁用,这里再拦一道)。
    async takeOver() {
      if (this.isDirty) {
        showErrorDialog(this.t('openViking_takeOverDirtyHint'));
        return;
      }
      if (!window.confirm(this.t('openViking_takeOverConfirm'))) return;
      this.applying = true;
      try {
        await applyOpenVikingNow({ take_over: true });
      } catch (e) {
        showErrorDialog(this.applyErrorMessage(e));
      } finally {
        this.applying = false;
      }
      await this.refreshStatusAfterApply();
    },
    // 云端记忆全量删除(唯一用户侧删除通道;关闭态仍可用——关闭只停上传,
    // 云端已存数据靠本按钮清除)。成功走行内绿字,不弹窗。purge 之后刷新状态;
    // runtime 侧 purge 成功会唤醒自愈循环重新接线。
    async purge() {
      if (this.purging) return;
      this.purging = true;
      try {
        await purgeOpenViking();
        this.purgeConfirming = false;
        this.purgeOk = true;
        // 先掐旧定时器再挂新的:3 秒窗内连续两次 purge,旧句柄不会提前掐掉
        // 第二次的成功提示
        if (this.purgeOkTimer) clearTimeout(this.purgeOkTimer);
        this.purgeOkTimer = setTimeout(() => { this.purgeOk = false; }, 3000);
        await this.loadStatus();
      } catch (e) {
        showErrorDialog(`${this.t('openViking_purgeFailed')}:${(e instanceof Error && e.message) || String(e || '')}`);
      } finally {
        this.purging = false;
      }
    }
  }
};
</script>
