// AgentPage 跨卡刷新(OpenViking 批次 1 spec §5.6):「记忆」卡开关 apply 成功后
// emit applied,父组件收到后调用 OpenViking 卡的 loadStatus()(模板 ref)。
//
// AgentPage 聚合了十几张各自取数的卡,整页挂载要 mock 一堆无关依赖;这里直接测
// 事件处理方法(注入假的 this.$refs),再用源码钉住模板上的事件接线与 ref——
// 方法对了但模板没接上,同样是「验收第 4 步因卡片不刷新必不过」。
import { describe, expect, it, vi } from 'vitest';

vi.mock('../../../composables/useNavigation', () => ({ useNavigation: () => ({ agentSubTab: { value: 'records' } }) }));
vi.mock('../../../stores/auth', () => ({ useAuthStore: () => ({ isAuthenticated: { value: true } }) }));
vi.mock('../../../i18n', () => ({ useI18n: () => ({ t: (k) => k }) }));

import AgentPage from './AgentPage.vue';
import source from './AgentPage.vue?raw';

describe('AgentPage 跨卡刷新', () => {
  it('收到 applied 后调用 OpenViking 卡的 loadStatus()', () => {
    const loadStatus = vi.fn();
    AgentPage.methods.onMemoryApplied.call({ $refs: { openVikingCard: { loadStatus } } });
    expect(loadStatus).toHaveBeenCalledTimes(1);
  });

  it('卡片不在 DOM(未登录占位 / 子 tab 未激活)时安全无操作', () => {
    expect(() => AgentPage.methods.onMemoryApplied.call({ $refs: {} })).not.toThrow();
    expect(() => AgentPage.methods.onMemoryApplied.call({ $refs: { openVikingCard: {} } })).not.toThrow();
  });

  it('模板接线:OpenViking 卡带 ref,记忆卡的 applied 事件接到 onMemoryApplied', () => {
    const openVikingTag = source.match(/<OpenVikingSettings[\s\S]*?\/>/)[0];
    expect(openVikingTag).toContain('ref="openVikingCard"');
    const memoryTag = source.match(/<AgentMemorySettings[\s\S]*?\/>/)[0];
    expect(memoryTag).toContain('@applied="onMemoryApplied"');
  });
});
