import { computed, onMounted, onUnmounted, shallowRef, ref } from 'vue';
import { assistPrefix } from '../services/assistPrefix';
import { isActiveOperation, mergeOperationSnapshot } from '../utils/operationActivity';

export function useOperationActivity() {
  const rows = shallowRef(new Map());
  const connected = ref(false);
  const syncedAt = ref('');
  let source;

  onMounted(() => {
    if (typeof EventSource === 'undefined') return;
    // SSE 走 HTTP,同构代理镜像挂载(/assist/service/)下过前缀即可送达。
    source = new EventSource(assistPrefix() + '/api/agent/operations/events');
    source.onmessage = (event) => {
      let snapshot;
      try { snapshot = JSON.parse(event.data); } catch { return; }
      if (!Array.isArray(snapshot?.operations)) return;
      // 快照批量归账:零变化帧返回原引用,不触发任何响应式(spec §②);
      // 坏帧早退守卫保留在此,connected/syncedAt 不被畸形帧触碰。
      rows.value = mergeOperationSnapshot(rows.value, snapshot.operations);
      connected.value = snapshot.connected === true;
      syncedAt.value = typeof snapshot.synced_at === 'string' ? snapshot.synced_at : '';
    };
    source.onerror = () => { connected.value = false; };
  });
  onUnmounted(() => source?.close());

  const operations = computed(() => [...rows.value.values()]);
  const activeCount = computed(() => operations.value.filter(isActiveOperation).length);
  return { operations, activeCount, connected, syncedAt };
}
