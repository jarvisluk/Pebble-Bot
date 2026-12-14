export interface DesktopViewportState {
  scale: number;
  offsetX: number;
  offsetY: number;
}

export interface DesktopStickyModifiers {
  ctrl: boolean;
  alt: boolean;
  meta: boolean;
  shift: boolean;
}

export const VIEWPORT_MIN_SCALE = 1;
export const VIEWPORT_MAX_SCALE = 4;
export const VIEWPORT_SNAP_THRESHOLD = 1.03;

export const INITIAL_VIEWPORT: DesktopViewportState = {
  scale: 1,
  offsetX: 0,
  offsetY: 0,
};

export const INITIAL_STICKY_MODS: DesktopStickyModifiers = {
  ctrl: false,
  alt: false,
  meta: false,
  shift: false,
};

export function isViewportZoomed(vp: DesktopViewportState): boolean {
  return vp.scale > 1.01;
}

export function clampViewport(
  vp: DesktopViewportState,
  boxW: number,
  boxH: number
): DesktopViewportState {
  const s = Math.min(Math.max(vp.scale, VIEWPORT_MIN_SCALE), VIEWPORT_MAX_SCALE);
  if (s <= 1.001 || boxW <= 0 || boxH <= 0) {
    return INITIAL_VIEWPORT;
  }
  const maxX = Math.max(0, (boxW * (s - 1)) / 2);
  const maxY = Math.max(0, (boxH * (s - 1)) / 2);
  return {
    scale: s,
    offsetX: Math.min(Math.max(vp.offsetX, -maxX), maxX),
    offsetY: Math.min(Math.max(vp.offsetY, -maxY), maxY),
  };
}

export function applyViewportZoom(
  vp: DesktopViewportState,
  factor: number,
  anchorX: number,
  anchorY: number,
  panDx: number,
  panDy: number,
  boxW: number,
  boxH: number
): DesktopViewportState {
  if (!Number.isFinite(factor) || factor <= 0 || boxW <= 0 || boxH <= 0) {
    return clampViewport(vp, boxW, boxH);
  }
  const oldScale = Math.max(VIEWPORT_MIN_SCALE, vp.scale);
  const nextScale = Math.min(Math.max(oldScale * factor, VIEWPORT_MIN_SCALE), VIEWPORT_MAX_SCALE);
  if (nextScale <= 1.001) {
    return INITIAL_VIEWPORT;
  }
  const cx = boxW / 2;
  const cy = boxH / 2;
  const contentX = cx + (anchorX - cx - vp.offsetX) / oldScale;
  const contentY = cy + (anchorY - cy - vp.offsetY) / oldScale;
  const newAnchorX = anchorX + panDx;
  const newAnchorY = anchorY + panDy;
  return clampViewport(
    {
      scale: nextScale,
      offsetX: newAnchorX - cx - (contentX - cx) * nextScale,
      offsetY: newAnchorY - cy - (contentY - cy) * nextScale,
    },
    boxW,
    boxH
  );
}

export function applyViewportPan(
  vp: DesktopViewportState,
  dx: number,
  dy: number,
  boxW: number,
  boxH: number
): DesktopViewportState {
  if (!isViewportZoomed(vp)) return INITIAL_VIEWPORT;
  return clampViewport(
    {
      scale: vp.scale,
      offsetX: vp.offsetX + dx,
      offsetY: vp.offsetY + dy,
    },
    boxW,
    boxH
  );
}

export function snapViewportAfterGesture(
  vp: DesktopViewportState,
  boxW: number,
  boxH: number
): DesktopViewportState {
  if (vp.scale < VIEWPORT_SNAP_THRESHOLD) {
    return INITIAL_VIEWPORT;
  }
  return clampViewport(vp, boxW, boxH);
}

export function hasAnyStickyModifier(mods: DesktopStickyModifiers): boolean {
  return mods.ctrl || mods.alt || mods.meta || mods.shift;
}

export function extractShortcutKeyDelta(
  oldText: string,
  newText: string
): { key: string; code: string } | null {
  if (newText.length !== oldText.length + 1 || !newText.startsWith(oldText)) {
    return null;
  }
  const ch = newText[newText.length - 1].toLowerCase();
  if (ch >= 'a' && ch <= 'z') {
    return { key: ch, code: `Key${ch.toUpperCase()}` };
  }
  if (ch >= '0' && ch <= '9') {
    return { key: ch, code: `Digit${ch}` };
  }
  return null;
}

export type TwoFingerGestureKind = 'pending' | 'pinch' | 'scroll';
export type SingleFingerMoveAction = 'viewport_pan' | 'mouse_drag' | 'ignore';

export const TWO_FINGER_PINCH_THRESHOLD_PX = 14;
export const TWO_FINGER_SCROLL_THRESHOLD_PX = 10;
export const TWO_FINGER_RIGHT_CLICK_MAX_MS = 400;
export const LONG_PRESS_DRAG_DELAY_MS = 400;
export const TWO_FINGER_WHEEL_SCALE = 1.8;
export const TWO_FINGER_MAX_WHEEL_DELTA = 120;

export function classifyTwoFingerGesture(
  distChange: number,
  panTotal: number,
  pinchThreshold = TWO_FINGER_PINCH_THRESHOLD_PX,
  scrollThreshold = TWO_FINGER_SCROLL_THRESHOLD_PX
): TwoFingerGestureKind {
  if (distChange >= pinchThreshold && distChange > panTotal * 0.75) {
    return 'pinch';
  }
  if (panTotal >= scrollThreshold) {
    return 'scroll';
  }
  return 'pending';
}

export function isTwoFingerRightClickTap(durationMs: number): boolean {
  return durationMs >= 0 && durationMs <= TWO_FINGER_RIGHT_CLICK_MAX_MS;
}

export function computeTwoFingerWheelDelta(
  panDx: number,
  panDy: number,
  scaleFactor = TWO_FINGER_WHEEL_SCALE,
  maxAbs = TWO_FINGER_MAX_WHEEL_DELTA
): { dx: number; dy: number } {
  const clamp = (v: number) => Math.max(-maxAbs, Math.min(maxAbs, v));
  return {
    dx: clamp(-panDx * scaleFactor),
    dy: clamp(-panDy * scaleFactor),
  };
}

export function classifySingleFingerDirectMove(
  isZoomed: boolean,
  readOnly: boolean,
  longPressDragActive: boolean
): SingleFingerMoveAction {
  if (longPressDragActive) {
    return readOnly ? 'ignore' : 'mouse_drag';
  }
  if (isZoomed) {
    return 'viewport_pan';
  }
  return readOnly ? 'ignore' : 'mouse_drag';
}

export function formatDesktopFps(fps: number, live: boolean): string {
  if (!live) return '—';
  return `${Math.max(0, Math.round(fps))} fps`;
}

export function formatDesktopBitrate(kbps: number, live: boolean): string {
  if (!live) return '—';
  const clamped = Math.max(0, Math.round(kbps));
  if (clamped >= 1000) {
    return `${(clamped / 1000).toFixed(1)} Mbps`;
  }
  return `${clamped} kbps`;
}
