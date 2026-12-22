// ChatPage 子agent面板接线（Task 8）轻量集成测试：composable 与重组件全部
// mock 成最小桩，只保留真实链路三件套 SubagentStatusBar → SubagentPanel →
// SubagentDetail。断言：入口条点击→面板开+详情拉取；面板选中→
// subagentWatchingTaskId 置值（M1 重拉钩子激活口径）；面板关闭→watching 清空。
import { beforeEach, describe, it, expect, vi } from 'vitest';

vi.mock('../composables/useAliangChat', async () => {
  const { ref } = await import('vue');
  const activeId = ref('dev1');
  const activeConversation = ref({
    id: 'dev1',
    name: '测试会话',
    provider: 'agentcore',
    aiSessionId: 'sess-1',
    messages: [],
    approvals: [],
    optionCards: [],
  });
  const subagentWatchingTaskId = ref(null);
  const refetchSpy = vi.fn();
  const noopFn = () => {};
  return {
    isComposingEvent: () => false,
    useAliangChat: () => ({
      activeApprovals: ref([]),
      activeConversation,
      activeId,
      activeIsDevice: ref(true),
      activeMessages: ref([]),
      activeOptionCards: ref([]),
      activeRunning: ref(false),
      activeSessionRunning: ref(false),
      activeSteerItems: ref([]),
      activeSubagents: ref([
        { taskId: 'ta_1', name: 'Explore', description: '搜索', phase: 'progress', currentStep: null, lastTool: null, toolUses: 0, totalTokens: null, durationMs: null, summary: null },
        { taskId: 'ta_2', name: 'Reviewer', description: '审查', phase: 'completed', currentStep: null, lastTool: null, toolUses: 0, totalTokens: null, durationMs: 4200, summary: null },
      ]),
      applySessionSettings: noopFn,
      applySlash: noopFn,
      cancelRecall: noopFn,
      cancelRename: noopFn,
      close: noopFn,
      commitContextWindow: noopFn,
      commitMaxTokens: noopFn,
      commitRename: noopFn,
      conversationGroups: ref([]),
      createConversation: noopFn,
      createError: ref(''),
      contextWindowDraft: ref(''),
      deleteConversation: noopFn,
      deviceAvailable: ref(false),
      ensureMcpServersLoaded: () => Promise.resolve(),
      inputPlaceholder: ref(''),
      inputText: ref(''),
      loadRecentProjects: () => Promise.resolve([]),
      maxTokensDraft: ref(''),
      mcpLoadError: ref(''),
      mcpLoaded: ref(false),
      mcpServers: ref([]),
      mergedConversations: ref([]),
      messagesNearBottom: ref(true),
      nowTick: ref(0),
      onSidebarItemClick: noopFn,
      onSlashInput: noopFn,
      recallActive: ref(false),
      renameDraft: ref(''),
      renamingId: ref(null),
      renameSurface: ref('list'),
      respondApproval: noopFn,
      respondOption: noopFn,
      scrollToBottom: noopFn,
      sendMessage: noopFn,
      sendRecall: noopFn,
      sendButtonLabel: ref(''),
      pendingAttachments: ref([]),
      attachmentUploading: ref(false),
      addPendingAttachments: noopFn,
      removePendingAttachment: noopFn,
      sendApprovalBlocked: ref(false),
      sendDisabled: ref(false),
      setInputEl: noopFn,
      setMessagesContainer: noopFn,
      setMessagesNearBottom: noopFn,
      setRenameInput: noopFn,
      showMobileSidebar: ref(false),
      slashIndex: ref(-1),
      slashMatches: ref([]),
      slashOpen: ref(false),
      skills: ref([]),
      startRecall: noopFn,
      startRename: noopFn,
      steerBlocked: ref(false),
      stopRun: noopFn,
      toggleMcpServer: noopFn,
      toggleSkill: noopFn,
      subagentsBySession: {},
      activeHasRunningSubagents: ref(true),
      subagentWatchingTaskId,
      refetchSubagentsForSession: refetchSpy,
    }),
    __test: { subagentWatchingTaskId, refetchSpy, activeConversation, activeId },
  };
});
// 重组件桩化：本测试只关心子agent链路接线，其余聊天子树不装配。
vi.mock('./chat/ChatSidebar.vue', () => ({ default: { render: () => null } }));
vi.mock('./chat/ChatHeader.vue', () => ({ default: { render: () => null } }));
vi.mock('./chat/ChatSettingsBar.vue', () => ({ default: { render: () => null } }));
vi.mock('./chat/ChatMessageList.vue', () => ({ default: { render: () => null } }));
vi.mock('./chat/ChatComposer.vue', () => ({ default: { render: () => null } }));
vi.mock('./chat/ChatComposerTools.vue', () => ({ default: { render: () => null } }));

import { createApp, h, nextTick } from 'vue';
import ChatPage from './ChatPage.vue';
import { __test } from '../composables/useAliangChat';

async function mountPage() {
  const el = document.createElement('div');
  const app = createApp({ render: () => h(ChatPage) });
  app.mount(el);
  await nextTick();
  return { el, app };
}

describe('ChatPage 子agent面板接线（Task 8 / M1）', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    __test.subagentWatchingTaskId.value = null;
  });

  it('入口条点击 → 面板打开 + 以当前会话 aiSessionId 拉详情（只消费 subagents[] 的入口）', async () => {
    const { el } = await mountPage();
    const entry = el.querySelector('button[data-testid="chat-subagent-entry"]');
    expect(entry).toBeTruthy();
    expect(el.querySelector('[data-testid="chat-subagent-panel"]')).toBeNull();
    expect(__test.refetchSpy).not.toHaveBeenCalled();
    entry.click();
    await nextTick();
    expect(el.querySelector('[data-testid="chat-subagent-panel"]')).toBeTruthy();
    expect(__test.refetchSpy).toHaveBeenCalledTimes(1);
    expect(__test.refetchSpy).toHaveBeenCalledWith('sess-1');
  });

  // SUB-01(网页):入口条不再按内核门控——claudecode 会话只要有子 agent 帧同样显示
  //(控制入口另行按能力矩阵门控)。
  it('claudecode 会话有子 agent 帧时入口条同样显示', async () => {
    const prev = __test.activeConversation.value;
    __test.activeConversation.value = { ...prev, provider: 'claudecode' };
    try {
      const { el } = await mountPage();
      expect(el.querySelector('button[data-testid="chat-subagent-entry"]')).toBeTruthy();
    } finally {
      __test.activeConversation.value = prev;
    }
  });

  it('面板打开即自动选中首条 → watchingTaskId 置首条 taskId（M1 watching 激活）', async () => {
    const { el } = await mountPage();
    el.querySelector('button[data-testid="chat-subagent-entry"]').click();
    await nextTick(); // v-if 挂载面板（onMounted 自动选中经一次微任务渲染）
    expect(__test.subagentWatchingTaskId.value).toBe('ta_1');
    // 点击第二行 → watching 跟随选中切换
    const rows = el.querySelectorAll('[data-testid="chat-subagent-panel-item"]');
    rows[1].click();
    await nextTick();
    expect(__test.subagentWatchingTaskId.value).toBe('ta_2');
  });

  it('面板关闭 → watchingTaskId 清空（终态帧重拉钩子随之失活）', async () => {
    const { el } = await mountPage();
    el.querySelector('button[data-testid="chat-subagent-entry"]').click();
    await nextTick(); // v-if 挂载面板（onMounted 自动选中经一次微任务渲染）
    expect(__test.subagentWatchingTaskId.value).toBe('ta_1');
    el.querySelector('[data-testid="chat-subagent-panel-close"]').click();
    await nextTick();
    expect(el.querySelector('[data-testid="chat-subagent-panel"]')).toBeNull();
    expect(__test.subagentWatchingTaskId.value).toBeNull();
  });

  // B9（2026-11-20 审计二批）：面板开着时 Esc 先关面板——未注册层的漏网面板
  // 此前直接命中 page-return 整页退出聊天。层序断言：面板层晚于 page-return
  // 压栈（后激活在顶），Esc 只关面板；页面收口（close）不在本次派发里。
  it('面板开着按 Esc：只关面板，不整页退出', async () => {
    const { el } = await mountPage();
    el.querySelector('button[data-testid="chat-subagent-entry"]').click();
    await nextTick();
    expect(el.querySelector('[data-testid="chat-subagent-panel"]')).toBeTruthy();
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    await nextTick();
    expect(el.querySelector('[data-testid="chat-subagent-panel"]')).toBeNull();
    expect(__test.subagentWatchingTaskId.value).toBeNull();
    // 页面本体还在（ChatPage 未被 page-return 拆走）：入口条仍可再次打开面板
    expect(el.querySelector('button[data-testid="chat-subagent-entry"]')).toBeTruthy();
    el.querySelector('button[data-testid="chat-subagent-entry"]').click();
    await nextTick();
    expect(el.querySelector('[data-testid="chat-subagent-panel"]')).toBeTruthy();
  });

  // D2（2026-11-21 审计四批拍板修）：面板开着切会话——面板显示旧会话的子
  // 代理内容、watchingTaskId 跨会话泄漏。修法：切会话即收面板。
  it('面板开着切换会话：面板收起、watching 清空', async () => {
    const { el } = await mountPage();
    el.querySelector('button[data-testid="chat-subagent-entry"]').click();
    await nextTick();
    expect(el.querySelector('[data-testid="chat-subagent-panel"]')).toBeTruthy();
    expect(__test.subagentWatchingTaskId.value).toBe('ta_1');
    // 切会话（mock 的 activeId 是 ChatPage 消费的同一 ref）
    __test.activeId.value = 'dev2';
    await nextTick();
    await nextTick();
    expect(el.querySelector('[data-testid="chat-subagent-panel"]')).toBeNull();
    expect(__test.subagentWatchingTaskId.value).toBeNull();
  });
});
