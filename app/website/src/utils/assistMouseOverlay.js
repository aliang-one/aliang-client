// 远程协助观看页 rrweb 鼠标指针叠加层(P2 修复批 F1)。
//
// 背景(审计 major:startLive 三伤):rrweb 2.2.2 live 模式下未来 baseline
// 让事件走 isSync 同步分支——mutation 实时落地,但 rrweb 自带指针只挂在
// Flush 事件渲染(moveAndHover),live 从不 emit Flush → 自带指针恒冻在
// (0,0)。moveAndHover/mousePos 均私有,不可 hack——观看页自绘。
//
// 设计:叠加层 div 放进 Replayer 的 wrapper(rrweb 建,RAW Meta 尺寸 + 单层
// scale 变换,见 assistPageMirror.js 头注)——录制端文档坐标直写 left/top,
// wrapper 的 transform 天然完成缩放,本模块零几何换算、零缩放触发点依赖。
// pointer-events:none 不挡镜像交互面(镜像本就无交互);z-index 压过 iframe。

// rrweb IncrementalSnapshot data.source 枚举(Mutation=0,与采集端对齐)。
export const RR_INC_SOURCE_MOUSE_MOVE = 1;
export const RR_INC_SOURCE_MOUSE_INTERACTION = 2;
export const RR_INC_SOURCE_TOUCH_MOVE = 3;

// 轨道状态:{ x, y, down }。录制端文档坐标(px);down=主键按下(点按可视化)。
export function createMouseTrackState() {
  return { x: 0, y: 0, down: false };
}

// trackRrMouse 消费一条 type 3 增量,更新轨道状态(就地,零拷贝)。
// MouseMove(1)/MouseInteraction(2)/TouchMove(3) 携带 data.x/y;Interaction
// 的 data.type 2=MouseDown 置 down、3=MouseUp 清 down。其余 source 不动。
// 返回 true=本事件改变了位置(调用方可据此刷新叠加层)。
export function trackRrMouse(ev, state) {
  if (!ev || ev.type !== 3 || !state) return false;
  const d = ev.data;
  if (!d || typeof d.x !== 'number' || typeof d.y !== 'number') return false;
  if (d.source === RR_INC_SOURCE_MOUSE_MOVE || d.source === RR_INC_SOURCE_TOUCH_MOVE) {
    state.x = d.x;
    state.y = d.y;
    return true;
  }
  if (d.source === RR_INC_SOURCE_MOUSE_INTERACTION) {
    state.x = d.x;
    state.y = d.y;
    if (d.type === 2) state.down = true;
    else if (d.type === 3) state.down = false;
    return true;
  }
  return false;
}

// createMouseOverlay 建叠加层手柄。el 由调用方 append 到 wrapper;坐标即
// 录制端文档坐标(left/top 直写,缩放交给 wrapper transform)。
export function createMouseOverlay() {
  const el = document.createElement('div');
  el.setAttribute('data-testid', 'assist-watch-page-mouse');
  el.style.position = 'absolute';
  el.style.left = '0px';
  el.style.top = '0px';
  el.style.width = '14px';
  el.style.height = '14px';
  el.style.marginLeft = '-2px'; // 指针热点(箭头尖)对准坐标点
  el.style.marginTop = '-2px';
  el.style.borderRadius = '50% 50% 50% 0';
  el.style.transform = 'rotate(-45deg)';
  el.style.background = 'rgba(37, 99, 235, 0.85)';
  el.style.border = '1.5px solid rgba(255, 255, 255, 0.9)';
  el.style.boxShadow = '0 0 0 1px rgba(15, 23, 42, 0.35)';
  el.style.pointerEvents = 'none';
  el.style.zIndex = '2147483000'; // 压过 rrweb 的 iframe 与 mouse-tail 层
  el.style.display = 'none'; // 初始隐藏:首个鼠标事件到达才显示

  let down = false;
  return {
    el,
    // update 同步位置与按下态(按下放大描边,一眼可辨 admin 正在点按)。
    update(x, y, isDown) {
      el.style.left = `${x}px`;
      el.style.top = `${y}px`;
      if (typeof isDown === 'boolean' && isDown !== down) {
        down = isDown;
        el.style.boxShadow = isDown
          ? '0 0 0 4px rgba(37, 99, 235, 0.35)'
          : '0 0 0 1px rgba(15, 23, 42, 0.35)';
      }
      el.style.display = 'block';
    },
    setVisible(visible) {
      el.style.display = visible ? 'block' : 'none';
    },
    dispose() {
      if (el.isConnected) el.remove();
    },
  };
}
