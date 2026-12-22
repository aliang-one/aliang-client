// RUN-08 内核能力矩阵(网页侧):/api/agent/capabilities 一次拉取、模块级缓存;
// composer 等入口按 provider 查单项能力,不支持时禁用控件并展示原因。
//
// 矩阵缺席(旧 agent / 请求失败 / 尚未加载)一律按「支持」渲染——能力矩阵的职责是
// 把「不支持」说清楚,不能在它自己缺席时把 UI 锁死。
import { ref } from 'vue';
import { getAgentCapabilities } from '../services/agentApi';
import { normalizeDeviceProvider } from '../utils/chatSettings';

const providers = ref({}); // provider id → 矩阵条目
const loaded = ref(false);
let inflight = null;

const UNKNOWN_CAPABILITY = Object.freeze({ supported: true, reason: '', known: false, available: true, unavailableReason: '' });

async function loadProviderCapabilities() {
  if (loaded.value) return providers.value;
  if (!inflight) {
    // 经 Promise 包一层:request() 在无 fetch 的环境(测试/老旧浏览器)可能同步抛,
    // 矩阵缺席不得把调用方(ChatPage setup)炸掉。
    inflight = Promise.resolve()
      .then(() => getAgentCapabilities())
      .then((data) => {
        const map = {};
        for (const pc of (Array.isArray(data?.providers) ? data.providers : [])) {
          if (pc && typeof pc.provider === 'string') map[normalizeDeviceProvider(pc.provider)] = pc;
        }
        providers.value = map;
        loaded.value = true;
      })
      .catch(() => { /* 缺席按支持渲染,不阻断 UI */ })
      .finally(() => { inflight = null; });
  }
  await inflight;
  return providers.value;
}

export function useProviderCapabilities() {
  // capability(provider, key):{ supported, reason, known, available, unavailableReason }
  function capability(provider, key) {
    const pc = providers.value[normalizeDeviceProvider(provider)];
    const cap = pc && pc.capabilities ? pc.capabilities[key] : null;
    if (!cap || typeof cap !== 'object') return UNKNOWN_CAPABILITY;
    return {
      supported: cap.supported !== false,
      reason: typeof cap.reason === 'string' ? cap.reason : '',
      known: true,
      available: pc.available !== false,
      unavailableReason: typeof pc.unavailable_reason === 'string' ? pc.unavailable_reason : '',
    };
  }
  // providerInfo(provider):整内核可用性(DEBT-11)。矩阵登记过且 available=false
  // (OpenCode / Gemini / Pi 仅检测上报)→ known + 原因;未登记 / 未加载按可用,
  // 与 capability 同一「缺席不锁 UI」口径。
  function providerInfo(provider) {
    const pc = providers.value[normalizeDeviceProvider(provider)];
    if (!pc || typeof pc !== 'object') {
      return { known: false, available: true, unavailableReason: '', displayName: '' };
    }
    return {
      known: true,
      available: pc.available !== false,
      unavailableReason: typeof pc.unavailable_reason === 'string' ? pc.unavailable_reason : '',
      displayName: typeof pc.display_name === 'string' ? pc.display_name : '',
    };
  }
  return { providers, loaded, loadProviderCapabilities, capability, providerInfo };
}
