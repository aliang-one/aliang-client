// 远程协助观看页鼠标叠加层单元测试(P2 修复批 F1)。
// 几何真实性受限 jsdom(1479 绿测放行过一版坏几何的前科,见 assistPageMirror
// 头注)——本模块刻意零几何换算(left/top 直写,缩放交给 wrapper transform),
// 所以 style 值断言在这里是充分的。
import { describe, it, expect } from 'vitest';
import {
  createMouseTrackState,
  trackRrMouse,
  createMouseOverlay,
} from '../assistMouseOverlay';

describe('trackRrMouse 状态机', () => {
  it('MouseMove(source 1)更新 x/y,down 不动', () => {
    const s = createMouseTrackState();
    expect(trackRrMouse({ type: 3, data: { source: 1, x: 120, y: 80 } }, s)).toBe(true);
    expect(s).toEqual({ x: 120, y: 80, down: false });
  });

  it('MouseInteraction(source 2)Down(2)置 down,Up(3)清 down', () => {
    const s = createMouseTrackState();
    trackRrMouse({ type: 3, data: { source: 2, type: 2, x: 10, y: 20, id: 1 } }, s);
    expect(s.down).toBe(true);
    expect(s.x).toBe(10);
    trackRrMouse({ type: 3, data: { source: 2, type: 3, x: 12, y: 22, id: 1 } }, s);
    expect(s.down).toBe(false);
    expect(s.x).toBe(12);
  });

  it('TouchMove(source 3)也更新位置', () => {
    const s = createMouseTrackState();
    expect(trackRrMouse({ type: 3, data: { source: 3, x: 5, y: 6, id: 2 } }, s)).toBe(true);
    expect(s.x).toBe(5);
  });

  it('无关 source(0=Mutation/4=resize)不改变状态且返回 false', () => {
    const s = createMouseTrackState();
    const before = { ...s };
    expect(trackRrMouse({ type: 3, data: { source: 0, texts: [] } }, s)).toBe(false);
    expect(trackRrMouse({ type: 3, data: { source: 4, width: 100, height: 50 } }, s)).toBe(false);
    expect(s).toEqual(before);
  });

  it('非增量事件(type≠3)/缺坐标/缺 state 一律 false', () => {
    const s = createMouseTrackState();
    expect(trackRrMouse({ type: 2, data: { node: {} } }, s)).toBe(false);
    expect(trackRrMouse({ type: 3, data: { source: 1 } }, s)).toBe(false);
    expect(trackRrMouse(null, s)).toBe(false);
    expect(trackRrMouse({ type: 3, data: { source: 1, x: 1, y: 2 } }, null)).toBe(false);
  });
});

describe('createMouseOverlay DOM 手柄', () => {
  it('update 直写 left/top(RAW 坐标,缩放归 wrapper transform)+ 显示', () => {
    const ov = createMouseOverlay();
    document.body.appendChild(ov.el);
    ov.update(320, 240, false);
    expect(ov.el.style.left).toBe('320px');
    expect(ov.el.style.top).toBe('240px');
    expect(ov.el.style.display).toBe('block');
    ov.dispose();
    expect(ov.el.isConnected).toBe(false);
  });

  it('按下态翻转只改 boxShadow 一次语义(切换才改)', () => {
    const ov = createMouseOverlay();
    document.body.appendChild(ov.el);
    ov.update(1, 1, false);
    const idleShadow = ov.el.style.boxShadow;
    ov.update(2, 2, true);
    expect(ov.el.style.boxShadow).not.toBe(idleShadow);
    // 保持 true:不变
    const downShadow = ov.el.style.boxShadow;
    ov.update(3, 3, true);
    expect(ov.el.style.boxShadow).toBe(downShadow);
    ov.dispose();
  });

  it('setVisible 显隐切换,dispose 幂等', () => {
    const ov = createMouseOverlay();
    document.body.appendChild(ov.el);
    ov.setVisible(false);
    expect(ov.el.style.display).toBe('none');
    ov.setVisible(true);
    expect(ov.el.style.display).toBe('block');
    ov.dispose();
    ov.dispose(); // 幂等
    expect(ov.el.isConnected).toBe(false);
  });
});
