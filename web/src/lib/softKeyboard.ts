export const MIN_SOFT_KEYBOARD_HEIGHT_PX = 120;
export const DISMISS_SOFT_KEYBOARD_HEIGHT_PX = 80;

export interface SoftKeyboardSample {
  isCoarsePointer: boolean;
  pageVisible: boolean;
  windowFocused: boolean;
  layoutHeight: number;
  baselineHeight: number;
  visualHeight: number;
  visualOffsetTop: number;
  virtualKeyboardHeight?: number;
  wasOpen: boolean;
}

export interface SoftKeyboardEvalResult {
  open: boolean;
  offsetBottom: number;
}

/**
 * Pure detector for mobile browser on-screen software keyboards across:
 * - iOS / iPadOS Safari (`visualViewport` shrinks while `window.innerHeight` stays fixed)
 * - Android Chrome (`resizes-visual` OR `resizes-content` where `innerHeight` also shrinks
 *   relative to the orientation's observed `baselineHeight`)
 * - Chromium VirtualKeyboard API (`navigator.virtualKeyboard.boundingRect.height`)
 *
 * Ignores desktop browsers, hardware keyboards (no meaningful viewport reduction),
 * iPadOS thin shortcut bars (< 120px), backgrounded tabs, and unfocused windows.
 */
export function evaluateSoftKeyboardMetrics(sample: SoftKeyboardSample): SoftKeyboardEvalResult {
  if (!sample.isCoarsePointer || !sample.pageVisible || !sample.windowFocused) {
    return { open: false, offsetBottom: 0 };
  }

  const vkHeight = Math.max(0, sample.virtualKeyboardHeight ?? 0);
  const layoutDeficit = Math.max(0, sample.layoutHeight - (sample.visualHeight + sample.visualOffsetTop));
  const baselineDeficit = Math.max(0, sample.baselineHeight - (sample.visualHeight + sample.visualOffsetTop));
  const effectiveKeyboardHeight = Math.max(vkHeight, layoutDeficit, baselineDeficit);

  const threshold = sample.wasOpen ? DISMISS_SOFT_KEYBOARD_HEIGHT_PX : MIN_SOFT_KEYBOARD_HEIGHT_PX;
  if (effectiveKeyboardHeight < threshold) {
    return { open: false, offsetBottom: 0 };
  }

  // Only lift fixed/absolute overlays by the unshrunk layout deficit (iOS Safari / resizes-visual).
  // When Android Chrome resizes the layout viewport itself, `layoutDeficit` is ~0 so CSS bottom:0
  // already sits flush above the soft keyboard without double-offsetting.
  const offsetBottom = Math.round(Math.max(vkHeight, layoutDeficit));
  return { open: true, offsetBottom };
}

export interface TouchAccessoryBarVisibilityInput {
  isCoarsePointer: boolean;
  isActive: boolean;
  isReadOnly?: boolean;
  isPageVisible: boolean;
  isSoftKeyboardOpen: boolean;
  isInputFocused: boolean;
}

export function shouldShowTouchAccessoryBar(input: TouchAccessoryBarVisibilityInput): boolean {
  if (!input.isCoarsePointer) return false;
  if (!input.isActive || input.isReadOnly) return false;
  if (!input.isPageVisible) return false;
  return input.isSoftKeyboardOpen && input.isInputFocused;
}
