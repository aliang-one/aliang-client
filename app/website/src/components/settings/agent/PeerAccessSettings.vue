<template>
  <div class="flex flex-col gap-5">
    <!-- PeerMCPSettings 行为零改动，从状态栏页尾「其他」收编至此（设备互访家族
         集中，2026-11-04）。两段式保存链路不变：emit save → AgentPage → SettingsPage。 -->
    <PeerMCPSettings
      :config="config"
      :loading="loading"
      :saving="saving"
      :error="error"
      :success-message="successMessage"
      @save="emitSave"
    />
    <!-- 设备门禁开关（peer_exec_enabled / peer_fetch_enabled）：真值源在服务端
         设备注册表（GET /api/agent/peer/gates 读本机现值），写经
         POST /api/agent/peer/gates 部分更新落库。终值以服务端回显为准；
         读失败置灰不假装默认值；rebind 强制回落 false 如实提示。 -->
    <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-background-dark">
      <div class="space-y-5">
        <div
          v-for="row in gateRows"
          :key="row.key"
          class="flex items-center justify-between gap-3"
        >
          <div class="min-w-0">
            <p class="text-sm font-semibold text-slate-900 dark:text-white">
              {{ t(row.titleKey) }}
            </p>
            <p class="mt-0.5 text-[10px] leading-4 text-slate-500 dark:text-slate-400">
              {{ t(row.descKey) }}
            </p>
          </div>
          <input
            type="checkbox"
            :data-testid="row.testid"
            :aria-label="t(row.titleKey)"
            class="h-4 w-4 shrink-0 rounded border-slate-300 text-primary dark:border-slate-600 dark:bg-slate-900"
            :checked="gates[row.key]"
            :disabled="gatesLoading || gatesSaving || !gatesLoaded"
            @change="onToggleGate(row.key, $event.target.checked)"
          />
        </div>
      </div>
      <p class="mt-3 text-[10px] leading-4 text-slate-500 dark:text-slate-400">
        {{ t('peerGates_rebindHint') }}
      </p>
      <p class="mt-1 text-[10px] leading-4 text-slate-500 dark:text-slate-400">
        {{ t('peerGates_defaultFlipHint') }}
      </p>

      <!-- 按调用方授权管理区(Phase 2 互传语义统一,2026-11-29):grants 读失败
           置灰不假装空列表(与门禁卡同纪律);transfer 基线=拒,勾上才放行 -->
      <div class="mt-5 border-t border-slate-200 pt-4 dark:border-slate-800" data-testid="peer-grants-section">
        <p class="text-sm font-semibold text-slate-900 dark:text-white">{{ t('peerGrants_title') }}</p>
        <p class="mt-0.5 text-[10px] leading-4 text-slate-500 dark:text-slate-400">{{ t('peerGrants_desc') }}</p>
        <p class="mt-1 text-[10px] leading-4 text-slate-500 dark:text-slate-400">{{ t('peerGrants_transferBaselineHint') }}</p>

        <div v-if="grantsRows.length" class="mt-3 space-y-3">
          <div
            v-for="row in grantsRows"
            :key="row.caller_device_id"
            class="flex flex-col gap-2 rounded-lg bg-slate-50 p-3 dark:bg-slate-900/60"
          >
            <div class="flex items-center justify-between gap-3">
              <p class="text-xs font-semibold text-slate-800 dark:text-slate-100">
                {{ row.callerName || row.caller_device_id }}
              </p>
              <button
                type="button"
                :data-testid="`peer-grant-revoke-${row.caller_device_id}`"
                class="text-[11px] text-red-600 hover:underline dark:text-red-400"
                :disabled="grantsSaving"
                @click="onRevokeGrant(row.caller_device_id)"
              >
                {{ t('peerGrants_revoke') }}
              </button>
            </div>
            <div class="flex flex-wrap gap-4">
              <label
                v-for="scope in grantScopes"
                :key="scope.key"
                class="flex items-center gap-1.5"
              >
                <input
                  type="checkbox"
                  :data-testid="`peer-grant-scope-${scope.key}-${row.caller_device_id}`"
                  :aria-label="t(scope.labelKey)"
                  class="h-3.5 w-3.5 rounded border-slate-300 text-primary dark:border-slate-600 dark:bg-slate-900"
                  :checked="row.scopeState[scope.key]"
                  :disabled="!grantsLoaded || grantsSaving"
                  @change="onToggleGrantScope(row.caller_device_id, scope.key, $event.target.checked)"
                />
                <span class="text-[11px] text-slate-600 dark:text-slate-300">{{ t(scope.labelKey) }}</span>
              </label>
            </div>
          </div>
        </div>
        <p v-else-if="grantsLoaded" class="mt-3 text-[11px] text-slate-500 dark:text-slate-400">
          {{ t('peerGrants_empty') }}
        </p>
      </div>
    </div>
  </div>
</template>

<script>
// 注意路径：本组件在 settings/agent/ 下，PeerMCPSettings 在 settings/ 上一级。
import PeerMCPSettings from '../PeerMCPSettings.vue';
import { useI18n } from '../../../i18n';
import { showErrorDialog } from '../../../composables/useErrorDialog';
import {
  getPeerDeviceGates, setPeerDeviceGates,
  getPeerGrants, putPeerGrant, revokePeerGrant, getPeerDevices
} from '../../../services/agentApi';

// 两枚门禁行的静态形状（i18n 键 + testid），键名与服务端契约一致。
const GATE_ROWS = [
  { key: 'peer_exec_enabled', titleKey: 'settings_peerExecTitle', descKey: 'settings_peerExecDesc', testid: 'peer-gate-exec' },
  { key: 'peer_fetch_enabled', titleKey: 'settings_peerTransferTitle', descKey: 'settings_peerTransferDesc', testid: 'peer-gate-fetch' }
];

// grants 三 scope(Phase 2):transfer 基线=拒(写盘同意必须显式 opt-in),exec/
// fetch 面零历史回落设备总开关——横幅文案见 i18n peerGrants_transferBaselineHint。
const GRANT_SCOPES = [
  { key: 'exec', labelKey: 'peerGrants_scopeExec' },
  { key: 'fetch', labelKey: 'peerGrants_scopeFetch' },
  { key: 'transfer', labelKey: 'peerGrants_scopeTransfer' }
];

export default {
  name: 'PeerAccessSettings',
  components: { PeerMCPSettings },
  props: {
    config: { type: Object, default: () => ({}) },
    loading: { type: Boolean, default: false },
    saving: { type: Boolean, default: false },
    error: { type: String, default: '' },
    successMessage: { type: String, default: '' }
  },
  emits: ['save'],
  setup() {
    const { t } = useI18n();
    return { t };
  },
  data() {
    return {
      gateRows: GATE_ROWS,
      grantScopes: GRANT_SCOPES,
      gates: { peer_exec_enabled: false, peer_fetch_enabled: false },
      gatesLoaded: false,
      gatesLoading: false,
      gatesSaving: false,
      gatesError: '',
      // grants 管理区状态:读失败 grantsLoaded 停 false,行不渲染(不假装空列表)。
      grantsRows: [],
      grantsLoaded: false,
      grantsSaving: false,
      callerNames: {}
    };
  },
  mounted() {
    this.loadGates();
    this.loadGrants();
  },
  methods: {
    emitSave(payload) {
      this.$emit('save', payload);
    },
    errorMessage(e) {
      return (e instanceof Error && e.message) || String(e || '');
    },
    async loadGates() {
      this.gatesLoading = true;
      this.gatesError = '';
      try {
        const data = await getPeerDeviceGates();
        this.gates = {
          peer_exec_enabled: !!data?.peer_exec_enabled,
          peer_fetch_enabled: !!data?.peer_fetch_enabled
        };
        this.gatesLoaded = true;
      } catch (e) {
        this.gatesError = `${this.t('peerGates_loadFailed')}:${this.errorMessage(e)}`;
        showErrorDialog(this.gatesError);
      } finally {
        this.gatesLoading = false;
      }
    },
    async onToggleGate(key, checked) {
      // 未读到现值不许盲写（开关此时已因 !gatesLoaded 置灰，此为兜底）。
      if (!this.gatesLoaded) {
        this.gates = { ...this.gates, [key]: false };
        return;
      }
      const prev = this.gates[key];
      // 乐观更新让手感即时；失败回滚到读值，成功以服务端回显为准
      // （防本地乐观值与服务端实际落库漂移）。
      this.gates = { ...this.gates, [key]: checked };
      this.gatesSaving = true;
      this.gatesError = '';
      try {
        const updated = await setPeerDeviceGates({ [key]: checked });
        this.gates = { ...this.gates, [key]: !!updated?.[key] };
      } catch (e) {
        this.gates = { ...this.gates, [key]: prev };
        this.gatesError = `${this.t('peerGates_saveFailed')}:${this.errorMessage(e)}`;
        showErrorDialog(this.gatesError);
      } finally {
        this.gatesSaving = false;
      }
    },
    // --- grants 管理区(Phase 2) ---
    async loadGrants() {
      try {
        const [data, devices] = await Promise.all([getPeerGrants(), getPeerDevices().catch(() => ({ devices: [] }))]);
        const names = {};
        for (const d of devices?.devices ?? []) names[d.id] = d.name;
        this.callerNames = names;
        this.grantsRows = (data?.grants ?? []).map((g) => ({
          caller_device_id: g.caller_device_id,
          callerName: names[g.caller_device_id] || '',
          scopeState: {
            exec: (g.scopes ?? []).includes('exec'),
            fetch: (g.scopes ?? []).includes('fetch'),
            transfer: (g.scopes ?? []).includes('transfer')
          }
        }));
        this.grantsLoaded = true;
      } catch (e) {
        // 读失败保持 grantsLoaded=false:行不渲染,不拿空列表假装「没有授权」。
        this.grantsLoaded = false;
        this.grantsRows = [];
        showErrorDialog(`${this.t('peerGrants_loadFailed')}:${this.errorMessage(e)}`);
      }
    },
    async onToggleGrantScope(caller, scopeKey, checked) {
      if (!this.grantsLoaded) return;
      const row = this.grantsRows.find((r) => r.caller_device_id === caller);
      if (!row) return;
      const prev = row.scopeState[scopeKey];
      const merged = { ...row.scopeState, [scopeKey]: checked };
      const scopes = this.grantScopes.filter((s) => merged[s.key]).map((s) => s.key);
      row.scopeState = merged;
      this.grantsSaving = true;
      try {
        const updated = await putPeerGrant(caller, scopes);
        const serverScopes = updated?.scopes ?? scopes;
        row.scopeState = {
          exec: serverScopes.includes('exec'),
          fetch: serverScopes.includes('fetch'),
          transfer: serverScopes.includes('transfer')
        };
      } catch (e) {
        row.scopeState = { ...row.scopeState, [scopeKey]: prev };
        showErrorDialog(`${this.t('peerGrants_saveFailed')}:${this.errorMessage(e)}`);
      } finally {
        this.grantsSaving = false;
      }
    },
    async onRevokeGrant(caller) {
      const prevRows = this.grantsRows;
      this.grantsRows = this.grantsRows.filter((r) => r.caller_device_id !== caller);
      this.grantsSaving = true;
      try {
        await revokePeerGrant(caller);
      } catch (e) {
        this.grantsRows = prevRows;
        showErrorDialog(`${this.t('peerGrants_saveFailed')}:${this.errorMessage(e)}`);
      } finally {
        this.grantsSaving = false;
      }
    }
  }
};
</script>
