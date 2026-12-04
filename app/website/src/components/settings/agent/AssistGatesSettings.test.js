// 远程协助总开关设置卡(F3,审计 major:后端 POST /api/agent/assist/gates
// 早已就绪而前端零 UI 入口)。开关契约=PeerAccessSettings 门禁行同款:
// mount 拉本机现值 / 读失败置灰不假装默认值 / 乐观翻转+服务端回显为准 /
// 写失败回滚+全局报错弹窗;成功后经 useAssist().checkGates() 刷新仪表盘
// 入口显隐。挂载用 createApp + jsdom 手法(仓内无 @vue/test-utils,同
// PeerAccessSettings.test.js);i18n 与 agentApi 必须 mock(前者避免 locale
// 依赖,后者阻止真实网络请求)。断言走 i18n 键名(mock t 原样回键)。
import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../../../i18n', () => ({ useI18n: () => ({ t: (k) => k }) }));

// 报错反馈统一走全局弹窗(2026-11-17 定案)——读/写失败均弹组合文案。
vi.mock('../../../composables/useErrorDialog', () => ({
  showErrorDialog: vi.fn()
}));

// useAssist 是与申请弹窗共享的持久单例:本卡只允许读 checkGates(刷新
// gates 缓存),绝不碰 resetTransient()/reset()(会清在途弹窗态)——mock
// 面只暴露 checkGates,越界调用即 undefined 报错,天然钉死纪律。
const checkGates = vi.fn();

vi.mock('../../../composables/useAssist', () => ({
  useAssist: () => ({ checkGates })
}));

import { createApp, h } from 'vue';
import AssistGatesSettings from './AssistGatesSettings.vue';
import { showErrorDialog } from '../../../composables/useErrorDialog';
import { getAssistGates, setAssistGates } from '../../../services/agentApi';

vi.mock('../../../services/agentApi', () => ({
  getAssistGates: vi.fn(),
  setAssistGates: vi.fn()
}));

// 服务端 /api/agent/assist/gates 的回显形状(handler: {enabled} 现值)。
const gatesData = (enabled) => ({ enabled });

// 微任务冲刷:mounted → loadGates 是 await 链,多轮 Promise.resolve 兜够
// (PeerAccessSettings.test.js 同范式)。
async function flush(rounds = 8) {
  for (let i = 0; i < rounds; i += 1) await Promise.resolve();
}

function mountComp() {
  const el = document.createElement('div');
  const app = createApp({ render: () => h(AssistGatesSettings) });
  app.mount(el);
  return el;
}

function gateBox(el) {
  return el.querySelector('input[data-testid="assist-gate-enabled"]');
}

// jsdom 的 checkbox .click() 会翻 checked 但不派发 change(探针实测),显式
// 派发才进组件 handler——测的是组件行为,不是环境激活语义。
function toggleTo(el, checked) {
  const box = gateBox(el);
  box.checked = checked;
  box.dispatchEvent(new Event('change'));
}

beforeEach(() => {
  getAssistGates.mockReset();
  setAssistGates.mockReset();
  checkGates.mockReset();
  vi.mocked(showErrorDialog).mockClear();
});

describe('AssistGatesSettings 远程协助总开关卡', () => {
  it('mount 拉本机现值并如实回显开关态', async () => {
    getAssistGates.mockResolvedValue(gatesData(true));
    const el = mountComp();
    await flush();
    expect(getAssistGates).toHaveBeenCalledTimes(1);
    expect(gateBox(el).checked).toBe(true);
    expect(gateBox(el).disabled).toBe(false);
    expect(el.textContent).toContain('assistGates_title');
    expect(el.textContent).toContain('assistGates_desc');
  });

  it('翻开关发起 POST 且恒带显式 enabled 键,false 也序列化成键', async () => {
    getAssistGates.mockResolvedValue(gatesData(true));
    setAssistGates.mockResolvedValue(gatesData(false));
    const el = mountComp();
    await flush();
    toggleTo(el, false);
    await flush();
    // 单键契约:载荷恒带显式布尔键 enabled(缺键 400,HandleAssistGates)
    expect(setAssistGates).toHaveBeenCalledTimes(1);
    expect(setAssistGates.mock.calls[0][0]).toBe(false);
    // 终值=服务端回显,不是本地乐观值
    expect(gateBox(el).checked).toBe(false);
    expect(showErrorDialog).not.toHaveBeenCalled();
    // 成功后刷新 useAssist gates 缓存(仪表盘入口显隐联动)
    expect(checkGates).toHaveBeenCalledTimes(1);
  });

  it('写失败走全局报错弹窗并把开关回滚到读值,不触发 checkGates', async () => {
    getAssistGates.mockResolvedValue(gatesData(false));
    setAssistGates.mockRejectedValue(new Error('assist api status 403: disabled'));
    const el = mountComp();
    await flush();
    expect(gateBox(el).checked).toBe(false);
    toggleTo(el, true);
    await flush();
    expect(showErrorDialog).toHaveBeenCalledWith('assistGates_saveFailed:assist api status 403: disabled');
    expect(gateBox(el).checked).toBe(false);
    expect(checkGates).not.toHaveBeenCalled();
  });

  it('读失败走全局报错弹窗且开关置灰(不拿零值假装读到关)', async () => {
    getAssistGates.mockRejectedValue(new Error('assist gates upstream 500'));
    const el = mountComp();
    await flush();
    expect(showErrorDialog).toHaveBeenCalledWith('assistGates_loadFailed:assist gates upstream 500');
    expect(gateBox(el).disabled).toBe(true);
    expect(gateBox(el).checked).toBe(false);
    // 置灰兜底:硬派发 change 也不许盲写(handler 走 !gatesLoaded 早退,
    // 状态回 false 不发起 POST;DOM 的 checked 是上面手动改的,Vue 因响应式
    // 值未变不会回写,故此处只断言「没盲写」这一组件行为,不回读 DOM)
    toggleTo(el, true);
    await flush();
    expect(setAssistGates).not.toHaveBeenCalled();
    expect(gateBox(el).disabled).toBe(true);
  });
});
