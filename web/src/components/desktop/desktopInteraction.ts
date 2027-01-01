import type { DesktopMouseButton, DesktopV2InputEvent } from './desktopV2Protocol';
import {
  DEFAULT_DESKTOP_GESTURE_MODE,
  classifyDesktopWheelEvent,
  computePinchScaleFromWheelDelta,
  createDesktopPinchController,
  type DesktopGestureMode,
  type DesktopPinchController,
  type DesktopPinchPhase,
  type DesktopPinchSample,
  type DesktopWheelAction,
} from './desktopInputCoalescer.ts';
export {
  DEFAULT_DESKTOP_GESTURE_MODE,
  classifyDesktopWheelEvent,
  computePinchScaleFromWheelDelta,
  createDesktopPinchController,
};
export type {
  DesktopGestureMode,
  DesktopPinchController,
  DesktopPinchPhase,
  DesktopPinchSample,
  DesktopWheelAction,
};
export interface DesktopViewportState { scale: number; offsetX: number; offsetY: number; } export interface DesktopStickyModifiers { ctrl: boolean; alt: boolean; meta: boolean; shift: boolean; } export const VIEWPORT_MIN_SCALE = 1; export const VIEWPORT_MAX_SCALE = 6; export const VIEWPORT_SNAP_THRESHOLD = 1.03; export const VIEWPORT_ZOOM_STEP = 1.25; export const INITIAL_VIEWPORT: DesktopViewportState = { scale: 1, offsetX: 0, offsetY: 0 }; export const INITIAL_STICKY_MODS: DesktopStickyModifiers = { ctrl: false, alt: false, meta: false, shift: false }; export function isViewportZoomed(vp: DesktopViewportState): boolean { return vp.scale > 1.01; }
export function clampViewport(vp: DesktopViewportState, boxW: number, boxH: number): DesktopViewportState { const s = Math.min(Math.max(vp.scale, VIEWPORT_MIN_SCALE), VIEWPORT_MAX_SCALE); if (s <= 1.001 || boxW <= 0 || boxH <= 0) { return INITIAL_VIEWPORT; } const maxX = Math.max(0, (boxW * (s - 1)) / 2); const maxY = Math.max(0, (boxH * (s - 1)) / 2); const ox = Math.min(Math.max(vp.offsetX, -maxX), maxX); const oy = Math.min(Math.max(vp.offsetY, -maxY), maxY); if (vp.scale === s && vp.offsetX === ox && vp.offsetY === oy) return vp; return { scale: s, offsetX: ox, offsetY: oy }; }
export function applyViewportZoom(vp: DesktopViewportState, factor: number, anchorX: number, anchorY: number, panDx: number, panDy: number, boxW: number, boxH: number): DesktopViewportState { if (!Number.isFinite(factor) || factor <= 0 || boxW <= 0 || boxH <= 0) { return clampViewport(vp, boxW, boxH); } const oldScale = Math.max(VIEWPORT_MIN_SCALE, vp.scale); const nextScale = Math.min(Math.max(oldScale * factor, VIEWPORT_MIN_SCALE), VIEWPORT_MAX_SCALE); if (nextScale <= 1.001) { return INITIAL_VIEWPORT; } const cx = boxW / 2; const cy = boxH / 2; const contentX = cx + (anchorX - cx - vp.offsetX) / oldScale; const contentY = cy + (anchorY - cy - vp.offsetY) / oldScale; const newAnchorX = anchorX + panDx; const newAnchorY = anchorY + panDy; return clampViewport({ scale: nextScale, offsetX: newAnchorX - cx - (contentX - cx) * nextScale, offsetY: newAnchorY - cy - (contentY - cy) * nextScale }, boxW, boxH); }
export function applyViewportPan(vp: DesktopViewportState, dx: number, dy: number, boxW: number, boxH: number): DesktopViewportState { if (!isViewportZoomed(vp)) return INITIAL_VIEWPORT; return clampViewport({ scale: vp.scale, offsetX: vp.offsetX + dx, offsetY: vp.offsetY + dy }, boxW, boxH); } export function snapViewportAfterGesture(vp: DesktopViewportState, boxW: number, boxH: number): DesktopViewportState { if (vp.scale < VIEWPORT_SNAP_THRESHOLD) { return INITIAL_VIEWPORT; } return clampViewport(vp, boxW, boxH); } export function hasAnyStickyModifier(mods: DesktopStickyModifiers): boolean { return mods.ctrl || mods.alt || mods.meta || mods.shift; } export function extractShortcutKeyDelta(oldText: string, newText: string): { key: string; code: string; } | null { if (newText.length !== oldText.length + 1 || !newText.startsWith(oldText)) { return null; } const ch = newText[newText.length - 1].toLowerCase(); if (ch >= 'a' && ch <= 'z') { return { key: ch, code: `Key${ch.toUpperCase()}` }; } if (ch >= '0' && ch <= '9') { return { key: ch, code: `Digit${ch}` }; } return null; } export type TwoFingerGestureKind = 'pending' | 'pinch' | 'scroll'; export type SingleFingerMoveAction = 'viewport_pan' | 'mouse_drag' | 'ignore'; export type TouchLongPressReleaseAction = 'right_click' | 'end_drag' | 'ignore'; export const TWO_FINGER_PINCH_THRESHOLD_PX = 14; export const TWO_FINGER_SCROLL_THRESHOLD_PX = 10; export const TWO_FINGER_RIGHT_CLICK_MAX_MS = 400; export const LONG_PRESS_DRAG_DELAY_MS = 400; export const LONG_PRESS_RIGHT_CLICK_DELAY_MS = 500; export const TAP_DRAG_WINDOW_MS = 320; export const TAP_DRAG_MAX_DIST_PX = 24; export const TWO_FINGER_WHEEL_SCALE = 1.8; export const TWO_FINGER_MAX_WHEEL_DELTA = 120; export const WHEEL_FLUSH_INTERVAL_MS = 16; export const CLICK_CHAIN_MAX_MS = 400; export const CLICK_CHAIN_MAX_DIST_PX = 12; export const DRAG_THRESHOLD_PX = 4;
export function classifyTwoFingerGesture(distChange: number, panTotal: number, pinchThreshold = TWO_FINGER_PINCH_THRESHOLD_PX, scrollThreshold = TWO_FINGER_SCROLL_THRESHOLD_PX): TwoFingerGestureKind { if (distChange >= pinchThreshold && distChange > panTotal * 0.75) { return 'pinch'; } if (panTotal >= scrollThreshold) { return 'scroll'; } return 'pending'; } export function isTwoFingerRightClickTap(durationMs: number): boolean { return durationMs >= 0 && durationMs <= TWO_FINGER_RIGHT_CLICK_MAX_MS; } export function computeTwoFingerWheelDelta(panDx: number, panDy: number, scaleFactor = TWO_FINGER_WHEEL_SCALE, maxAbs = TWO_FINGER_MAX_WHEEL_DELTA): { dx: number; dy: number; } { const clamp = (v: number) => Math.max(-maxAbs, Math.min(maxAbs, v)); return { dx: clamp(-panDx * scaleFactor), dy: clamp(-panDy * scaleFactor) }; } export function classifySingleFingerDirectMove(isZoomed: boolean, readOnly: boolean, longPressDragActive: boolean): SingleFingerMoveAction { if (longPressDragActive) { return readOnly ? 'ignore' : 'mouse_drag'; } if (isZoomed) { return 'viewport_pan'; } return readOnly ? 'ignore' : 'mouse_drag'; } export function classifyTouchLongPressRelease(readOnly: boolean, didMove: boolean): TouchLongPressReleaseAction { if (readOnly) return 'ignore'; return didMove ? 'end_drag' : 'right_click'; } export function formatDesktopFps(fps: number, live: boolean): string { if (!live) return '—'; return `${Math.max(0, Math.round(fps))} fps`; } export function formatDesktopBitrate(kbps: number, live: boolean): string { if (!live) return '—'; const clamped = Math.max(0, Math.round(kbps)); if (clamped >= 1000) { return `${(clamped / 1000).toFixed(1)} Mbps`; } return `${clamped} kbps`; }
export const MOUSE_BUTTON_PRIORITY: readonly DesktopMouseButton[] = ['left', 'right', 'middle', 'back', 'forward'];
export const POINTER_BUTTON_MASK: Readonly<Record<DesktopMouseButton, number>> = { left: 1, right: 2, middle: 4, back: 8, forward: 16 };
export function mapPointerButton(button: number): DesktopMouseButton { switch (button) { case 1: return 'middle'; case 2: return 'right'; case 3: return 'back'; case 4: return 'forward'; default: return 'left'; } }
export function buttonsFromBitmask(buttonsMask: number): DesktopMouseButton[] { const out: DesktopMouseButton[] = []; if (!Number.isFinite(buttonsMask) || buttonsMask <= 0) return out; for (const btn of MOUSE_BUTTON_PRIORITY) { if ((buttonsMask & POINTER_BUTTON_MASK[btn]) !== 0) out.push(btn); } return out; }
const EMPTY_MOUSE_BUTTONS: DesktopMouseButton[] = Object.freeze([]) as unknown as DesktopMouseButton[];
const EMPTY_RECONCILE_RESULT: { newlyPressed: DesktopMouseButton[]; newlyReleased: DesktopMouseButton[]; } = Object.freeze({ newlyPressed: EMPTY_MOUSE_BUTTONS, newlyReleased: EMPTY_MOUSE_BUTTONS });
export function reconcileMouseButtons(held: ReadonlySet<DesktopMouseButton>, buttonsMask: number): { newlyPressed: DesktopMouseButton[]; newlyReleased: DesktopMouseButton[]; } {
  const mask = Number.isFinite(buttonsMask) && buttonsMask > 0 ? buttonsMask : 0;
  if (held.size === 0 && mask === 0) return EMPTY_RECONCILE_RESULT;
  let newlyPressed: DesktopMouseButton[] | null = null;
  let newlyReleased: DesktopMouseButton[] | null = null;
  for (let i = 0; i < MOUSE_BUTTON_PRIORITY.length; i += 1) {
    const btn = MOUSE_BUTTON_PRIORITY[i];
    const isDown = (mask & POINTER_BUTTON_MASK[btn]) !== 0;
    const wasDown = held.has(btn);
    if (isDown && !wasDown) {
      if (!newlyPressed) newlyPressed = [btn];
      else newlyPressed.push(btn);
    } else if (!isDown && wasDown) {
      if (!newlyReleased) newlyReleased = [btn];
      else newlyReleased.push(btn);
    }
  }
  if (!newlyPressed && !newlyReleased) return EMPTY_RECONCILE_RESULT;
  return { newlyPressed: newlyPressed ?? EMPTY_MOUSE_BUTTONS, newlyReleased: newlyReleased ?? EMPTY_MOUSE_BUTTONS };
}
export function getActiveDragButton(held: ReadonlySet<DesktopMouseButton>): DesktopMouseButton | undefined { for (const btn of MOUSE_BUTTON_PRIORITY) { if (held.has(btn)) return btn; } return undefined; }
export interface ClickChainMeta { at: number; x: number; y: number; button: DesktopMouseButton; count: number; }
export function computeNextClickCount(prev: ClickChainMeta, next: { at: number; x: number; y: number; button: DesktopMouseButton; }): { count: number; meta: ClickChainMeta; } { const closeInTime = next.at - prev.at <= CLICK_CHAIN_MAX_MS; const closeInSpace = Math.abs(next.x - prev.x) <= CLICK_CHAIN_MAX_DIST_PX && Math.abs(next.y - prev.y) <= CLICK_CHAIN_MAX_DIST_PX; const count = closeInTime && closeInSpace && prev.button === next.button ? Math.min(3, prev.count + 1) : 1; return { count, meta: { at: next.at, x: next.x, y: next.y, button: next.button, count } }; }
export function isDragMovement(startX: number, startY: number, endX: number, endY: number, threshold = DRAG_THRESHOLD_PX): boolean { if (threshold <= 0) return true; const dx = endX - startX; const dy = endY - startY; return dx * dx + dy * dy >= threshold * threshold; }
export function normalizeWheelDelta(deltaX: number, deltaY: number, deltaMode: number): { dx: number; dy: number; } { const scale = deltaMode === 1 ? 16 : deltaMode === 2 ? 400 : 1; return { dx: (Number.isFinite(deltaX) ? deltaX : 0) * scale, dy: (Number.isFinite(deltaY) ? deltaY : 0) * scale }; }
export type WheelActionKind = DesktopWheelAction;
export function resolveInitialDesktopGestureMode(
  stored: string | null | undefined,
  isTouchDevice = false
): DesktopGestureMode {
  if (stored === 'local_zoom' || stored === 'remote_gestures') return stored;
  return isTouchDevice ? 'local_zoom' : DEFAULT_DESKTOP_GESTURE_MODE;
}
export function classifyWheelAction(opts: {
  ctrlKey: boolean;
  physicalCtrlHeld: boolean;
  altKey?: boolean;
  metaKey?: boolean;
  deltaMode: number;
  gestureMode?: DesktopGestureMode;
  isTouchDevice?: boolean;
}): WheelActionKind {
  return classifyDesktopWheelEvent(opts);
}
export function computeWheelZoomFactor(deltaY: number): number {
  return computePinchScaleFromWheelDelta(deltaY);
}
const TAP_DRAG_MAX_DIST_SQ = TAP_DRAG_MAX_DIST_PX * TAP_DRAG_MAX_DIST_PX;
export function isTapAndDragStart(prevTap: { at: number; x: number; y: number; } | null, x: number, y: number, nowMs: number): boolean { if (!prevTap) return false; const dt = nowMs - prevTap.at; if (dt < 0 || dt > TAP_DRAG_WINDOW_MS) return false; const dx = x - prevTap.x; const dy = y - prevTap.y; return dx * dx + dy * dy <= TAP_DRAG_MAX_DIST_SQ; }
export type RemoteQuickShortcutAction = 'esc' | 'tab' | 'spotlight' | 'switch_window' | 'ctrl_alt_del' | 'lock_screen' | 'copy' | 'paste';
export type DesktopGestureAction = 'space_left' | 'space_right' | 'mission_control' | 'app_expose' | 'swipe_left' | 'swipe_right';
export function buildRemoteGestureEvent(gesture: DesktopGestureAction): DesktopV2InputEvent {
  return { kind: 'gesture', gesture };
}
export function resolveRemoteSpaceShortcut(e: {
  key?: string;
  code?: string;
  ctrlKey?: boolean;
  altKey?: boolean;
  metaKey?: boolean;
  shiftKey?: boolean;
}): DesktopGestureAction | null {
  if (!e.ctrlKey || !e.altKey || !e.metaKey || e.shiftKey) return null;
  const code = e.code || e.key || '';
  if (code === 'ArrowLeft') return 'space_left';
  if (code === 'ArrowRight') return 'space_right';
  if (code === 'ArrowUp') return 'mission_control';
  return null;
}
export function extractPointerStylusFields(e: {
  pointerType?: string;
  pressure?: number;
  tiltX?: number;
  tiltY?: number;
}): {
  pointerType: 'mouse' | 'touch' | 'pen';
  pressure?: number;
  tiltX?: number;
  tiltY?: number;
} {
  const raw = e.pointerType;
  let pointerType: 'mouse' | 'touch' | 'pen';
  if (raw === 'mouse' || raw === 'touch' || raw === 'pen') {
    pointerType = raw;
  } else if (!raw) {
    pointerType = 'mouse';
  } else {
    const rawType = raw.toLowerCase();
    pointerType = rawType === 'pen' ? 'pen' : rawType === 'touch' ? 'touch' : 'mouse';
  }
  const out: {
    pointerType: 'mouse' | 'touch' | 'pen';
    pressure?: number;
    tiltX?: number;
    tiltY?: number;
  } = { pointerType };
  if (typeof e.pressure === 'number' && Number.isFinite(e.pressure)) {
    out.pressure = Math.max(0, Math.min(1, e.pressure));
  }
  if (typeof e.tiltX === 'number' && Number.isFinite(e.tiltX)) {
    out.tiltX = Math.max(-90, Math.min(90, Math.round(e.tiltX)));
  }
  if (typeof e.tiltY === 'number' && Number.isFinite(e.tiltY)) {
    out.tiltY = Math.max(-90, Math.min(90, Math.round(e.tiltY)));
  }
  return out;
}
export function buildRemoteQuickShortcut(action: RemoteQuickShortcutAction, isRemoteMac: boolean): DesktopV2InputEvent { switch (action) { case 'esc': return { kind: 'key', key: 'Escape', code: 'Escape' }; case 'tab': return { kind: 'key', key: 'Tab', code: 'Tab' }; case 'spotlight': return isRemoteMac ? { kind: 'key', key: ' ', code: 'Space', meta: true } : { kind: 'key', key: ' ', code: 'Space', ctrl: true }; case 'switch_window': return isRemoteMac ? { kind: 'key', key: 'Tab', code: 'Tab', meta: true } : { kind: 'key', key: 'Tab', code: 'Tab', alt: true }; case 'ctrl_alt_del': return { kind: 'key', key: 'Delete', code: 'Delete', ctrl: true, alt: true }; case 'lock_screen': return isRemoteMac ? { kind: 'key', key: 'q', code: 'KeyQ', ctrl: true, meta: true } : { kind: 'key', key: 'l', code: 'KeyL', meta: true }; case 'copy': return isRemoteMac ? { kind: 'key', key: 'c', code: 'KeyC', meta: true } : { kind: 'key', key: 'c', code: 'KeyC', ctrl: true }; case 'paste': return isRemoteMac ? { kind: 'key', key: 'v', code: 'KeyV', meta: true } : { kind: 'key', key: 'v', code: 'KeyV', ctrl: true }; } }

export function shouldSuppressOutgoingInput(opts: {
  viewOnly?: boolean;
  selfControl?: boolean;
  inputEnabled?: boolean;
}): boolean {
  return Boolean(opts.viewOnly || opts.selfControl || opts.inputEnabled === false);
}

export function shouldSuppressAutoClipboardPush(opts: {
  viewOnly?: boolean;
  selfControl?: boolean;
  inputEnabled?: boolean;
  autoClipboardSync?: boolean;
}): boolean {
  if (shouldSuppressOutgoingInput(opts)) return true;
  return opts.autoClipboardSync === false;
}

export const EDGE_PAN_MARGIN_PX = 36;
export const EDGE_PAN_MAX_SPEED_PX_PER_SEC = 540;

const ZERO_EDGE_PAN_VELOCITY: { vx: number; vy: number } = Object.freeze({ vx: 0, vy: 0 });
const ZERO_EDGE_PAN_DELTA: { dx: number; dy: number } = Object.freeze({ dx: 0, dy: 0 });

export function computeEdgePanVelocity(
  cursorX: number,
  cursorY: number,
  boxW: number,
  boxH: number,
  marginPx = EDGE_PAN_MARGIN_PX,
  maxSpeedPxPerSec = EDGE_PAN_MAX_SPEED_PX_PER_SEC
): { vx: number; vy: number } {
  if (
    !Number.isFinite(cursorX) ||
    !Number.isFinite(cursorY) ||
    !Number.isFinite(boxW) ||
    !Number.isFinite(boxH) ||
    boxW <= 0 ||
    boxH <= 0 ||
    marginPx <= 0 ||
    maxSpeedPxPerSec <= 0
  ) {
    return ZERO_EDGE_PAN_VELOCITY;
  }
  const effMarginX = Math.min(marginPx, boxW / 2);
  const effMarginY = Math.min(marginPx, boxH / 2);
  let vx = 0;
  if (cursorX < effMarginX) {
    const intensity = Math.min(1, Math.max(0, (effMarginX - cursorX) / effMarginX));
    vx = intensity * maxSpeedPxPerSec;
  } else if (cursorX > boxW - effMarginX) {
    const intensity = Math.min(1, Math.max(0, (cursorX - (boxW - effMarginX)) / effMarginX));
    vx = -intensity * maxSpeedPxPerSec;
  }
  let vy = 0;
  if (cursorY < effMarginY) {
    const intensity = Math.min(1, Math.max(0, (effMarginY - cursorY) / effMarginY));
    vy = intensity * maxSpeedPxPerSec;
  } else if (cursorY > boxH - effMarginY) {
    const intensity = Math.min(1, Math.max(0, (cursorY - (boxH - effMarginY)) / effMarginY));
    vy = -intensity * maxSpeedPxPerSec;
  }
  if (vx === 0 && vy === 0) return ZERO_EDGE_PAN_VELOCITY;
  return { vx, vy };
}

export function computeEdgePanDelta(
  cursorX: number,
  cursorY: number,
  boxW: number,
  boxH: number,
  dtMs: number,
  marginPx = EDGE_PAN_MARGIN_PX,
  maxSpeedPxPerSec = EDGE_PAN_MAX_SPEED_PX_PER_SEC
): { dx: number; dy: number } {
  if (!Number.isFinite(dtMs) || dtMs <= 0) return ZERO_EDGE_PAN_DELTA;
  const clampedDtSec = Math.min(dtMs, 100) / 1000;
  const { vx, vy } = computeEdgePanVelocity(cursorX, cursorY, boxW, boxH, marginPx, maxSpeedPxPerSec);
  if (vx === 0 && vy === 0) return ZERO_EDGE_PAN_DELTA;
  return { dx: vx * clampedDtSec, dy: vy * clampedDtSec };
}

export type DesktopStickyModifierKey = keyof DesktopStickyModifiers;

export const DESKTOP_FUNCTION_KEYS = [
  'F1',
  'F2',
  'F3',
  'F4',
  'F5',
  'F6',
  'F7',
  'F8',
  'F9',
  'F10',
  'F11',
  'F12',
] as const;

export function toggleStickyModifier(
  mods: DesktopStickyModifiers,
  key: DesktopStickyModifierKey
): DesktopStickyModifiers {
  return { ...mods, [key]: !mods[key] };
}

export function clearStickyModifiers(): DesktopStickyModifiers {
  return { ...INITIAL_STICKY_MODS };
}

const NO_STICKY_CONSUME: { active: DesktopStickyModifiers; next: DesktopStickyModifiers } = Object.freeze({
  active: INITIAL_STICKY_MODS,
  next: INITIAL_STICKY_MODS,
});

export function consumeStickyModifiers(mods: DesktopStickyModifiers): {
  active: DesktopStickyModifiers;
  next: DesktopStickyModifiers;
} {
  if (!mods.ctrl && !mods.alt && !mods.meta && !mods.shift) {
    return mods === INITIAL_STICKY_MODS ? NO_STICKY_CONSUME : { active: mods, next: mods };
  }
  return {
    active: { ...mods },
    next: { ...INITIAL_STICKY_MODS },
  };
}

export function applyStickyModifiersToKeyEvent(
  ev: DesktopV2InputEvent,
  mods: DesktopStickyModifiers
): DesktopV2InputEvent {
  if (!mods.ctrl && !mods.alt && !mods.meta && !mods.shift) return ev;
  const next: DesktopV2InputEvent = { ...ev };
  if (mods.ctrl || ev.ctrl) next.ctrl = true;
  if (mods.alt || ev.alt) next.alt = true;
  if (mods.meta || ev.meta) next.meta = true;
  if (mods.shift || ev.shift) next.shift = true;
  return next;
}
