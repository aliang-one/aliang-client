<template>
  <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-background-dark">
    <!-- 远程协助总开关卡(F3,审计 major:后端 POST 早已就绪而前端零 UI 入口,
         remote_assist_enabled 只能 curl 翻)。开关契约照抄 PeerAccessSettings
         门禁行:GET 读本机现值,写失败回滚并以服务端回显为准;读失败置灰
         不拿零值假装读到关。翻成功后顺手刷 useAssist 的 gates 缓存,仪表盘
         入口按钮(DashboardPage 的 gatesEnabled 显隐)不刷新页面即跟着翻。 -->
    <div class="flex items-center justify-between gap-3">
      <div class="min-w-0">
        <p class="text-sm font-semibold text-slate-900 dark:text-white">
          {{ t('assistGates_title') }}
        </p>
        <p class="mt-0.5 text-[10px] leading-4 text-slate-500 dark:text-slate-400">
          {{ t('assistGates_desc') }}
        </p>
      </div>
      <input
        type="checkbox"
        data-testid="assist-gate-enabled"
        :aria-label="t('assistGates_title')"
        class="h-4 w-4 shrink-0 rounded border-slate-300 text-primary dark:border-slate-600 dark:bg-slate-900"
        :checked="gatesEnabled"
        :disabled="gatesLoading || gatesSaving || !gatesLoaded"
        @change="onToggleGate($event.target.checked)"
      />
    </div>
  </div>
</template>

<script>
import { useI18n } from '../../../i18n';
import { showErrorDialog } from '../../../composables/useErrorDialog';
import { useAssist } from '../../../composables/useAssist';
import { getAssistGates, setAssistGates } from '../../../services/agentApi';

export default {
  name: 'AssistGatesSettings',
  setup() {
    const { t } = useI18n();
    return { t };
  },
  data() {
    return {
      gatesEnabled: false,
      gatesLoaded: false,
      gatesLoading: false,
      gatesSaving: false
    };
  },
  mounted() {
    this.loadGates();
  },
  methods: {
    errorMessage(e) {
      return (e instanceof Error && e.message) || String(e || '');
    },
    async loadGates() {
      this.gatesLoading = true;
      try {
        const data = await getAssistGates();
        this.gatesEnabled = !!data?.enabled;
        this.gatesLoaded = true;
      } catch (e) {
        // 读失败保持 gatesLoaded=false:开关置灰,不拿 false 假装读到关
        // (PeerAccessSettings.loadGates 同纪律)。
        showErrorDialog(`${this.t('assistGates_loadFailed')}:${this.errorMessage(e)}`);
      } finally {
        this.gatesLoading = false;
      }
    },
    async onToggleGate(checked) {
      // 未读到现值不许盲写(开关此时已因 !gatesLoaded 置灰,此为兜底)。
      if (!this.gatesLoaded) {
        this.gatesEnabled = false;
        return;
      }
      const prev = this.gatesEnabled;
      // 乐观更新让手感即时;失败回滚到读值,成功以服务端回显为准。
      this.gatesEnabled = checked;
      this.gatesSaving = true;
      try {
        const updated = await setAssistGates(checked);
        this.gatesEnabled = !!updated?.enabled;
        // 刷新 useAssist 的 gates 缓存,仪表盘入口按钮不刷新页面即翻。
        // 只读不写:绝不碰 resetTransient()/reset()(会清在途申请弹窗态)。
        useAssist().checkGates();
      } catch (e) {
        this.gatesEnabled = prev;
        showErrorDialog(`${this.t('assistGates_saveFailed')}:${this.errorMessage(e)}`);
      } finally {
        this.gatesSaving = false;
      }
    }
  }
};
</script>
