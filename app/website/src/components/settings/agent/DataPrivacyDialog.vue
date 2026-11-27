<template>
  <div v-if="open" class="fixed inset-0 z-50 flex items-center justify-center p-4" data-testid="data-privacy-dialog">
    <!-- 独立背板:面板为兄弟节点,面板内拖选文本松手不会误触 @click.self 关闭。 -->
    <div class="absolute inset-0 bg-black/40" @click.self="$emit('close')"></div>
    <div class="relative flex max-h-[80vh] w-full max-w-lg flex-col overflow-hidden rounded-xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-background-dark">
      <!-- 头部钉在滚动区外:长文案滚动时 ✕ 始终可见(对齐 TutorialDocsModal/CertManagementModal)。 -->
      <div class="flex items-center justify-between border-b border-slate-100 px-6 py-4 dark:border-slate-800">
        <h2 class="text-base font-bold text-slate-900 dark:text-white">{{ t('dataPrivacy_title') }}</h2>
        <button
          type="button"
          class="inline-flex size-10 shrink-0 items-center justify-center rounded-full text-slate-400 hover:text-slate-600 focus-visible:ring-2 focus-visible:ring-primary"
          :aria-label="t('guide_close')"
          data-testid="data-privacy-close"
          @click="$emit('close')"
        >✕</button>
      </div>
      <div class="overflow-y-auto p-6">
        <section v-for="sec in sections" :key="sec.titleKey" class="mb-4">
          <h3 class="text-sm font-bold text-slate-800 dark:text-slate-100">{{ t(sec.titleKey) }}</h3>
          <p class="mt-1 text-xs leading-5 text-slate-500 dark:text-slate-400">{{ t(sec.bodyKey) }}</p>
        </section>
        <section class="mt-6 border-t border-slate-100 pt-4 dark:border-slate-800">
          <h3 class="text-sm font-bold text-slate-800 dark:text-slate-100">{{ t('dataPrivacy_policy_title') }}</h3>
          <p class="mt-1 text-xs leading-5 text-slate-500 dark:text-slate-400">{{ t('dataPrivacy_policy_body') }}</p>
        </section>
      </div>
    </div>
  </div>
</template>

<script>
import { useI18n } from '../../../i18n';

// 数据与隐私常驻知情弹层(spec 2026-11-27 §6.1):零弹窗触达纪律——只从
// SettingsPage 页脚「隐私」链接进入,绝不主动弹出。
export default {
  name: 'DataPrivacyDialog',
  props: { open: { type: Boolean, default: false } },
  emits: ['close'],
  setup() {
    const { t } = useI18n();
    const sections = [
      { titleKey: 'dataPrivacy_memory_title', bodyKey: 'dataPrivacy_memory_body' },
      { titleKey: 'dataPrivacy_devices_title', bodyKey: 'dataPrivacy_devices_body' },
      { titleKey: 'dataPrivacy_delete_title', bodyKey: 'dataPrivacy_delete_body' },
    ];
    return { t, sections };
  },
};
</script>
