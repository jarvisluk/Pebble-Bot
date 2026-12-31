// GENERATED FROM pebble-kit/sdk/web/desktopInputCoalescer.ts
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-web-desktop.sh to update.

/**
 * Shared Web/Wails Adaptive Desktop Pointer Input Coalescer
 *
 * Reusable across bot-hub/web and pebble-remote-desktop/web:
 * - Leading-edge immediate send when `now - lastSentAt >= intervalMs` (zero initial lag)
 * - Adaptive cadence: 8ms (125Hz) while dragging (`buttons !== 0`), 16ms (60Hz) while hovering
 * - Trailing timer flush so the final pointer coordinate is never lost when motion stops
 * - Immediate flush on button-mask transitions (down/up) and stylus/pen bypass
 * - Supports both absolute normalized coordinates (`nx`, `ny`) and relative deltas (`relative: true`, summing `dx`/`dy`)
 */

export interface DesktopPointerMoveSample {
  /** Normalized X coordinate in [0, 1] (for absolute moves). */
  nx?: number;
  /** Normalized Y coordinate in [0, 1] (for absolute moves). */
  ny?: number;
  /** Bitmask of currently held mouse buttons (0 = hover, non-zero = drag). */
  buttons?: number;
  /** True for relative trackpad/pointer-lock deltas. */
  relative?: boolean;
  /** Relative horizontal delta (summed while coalesced). */
  dx?: number;
  /** Relative vertical delta (summed while coalesced). */
  dy?: number;
  /** Optional stylus/pen bypass flag for immediate zero-coalesce dispatch. */
  isStylus?: boolean;
}

export interface DesktopInputCoalescerOptions {
  /** Cadence in ms while dragging (`buttons !== 0`). Default: 8 (125Hz). */
  dragIntervalMs?: number;
  /** Cadence in ms while hovering (`buttons === 0`). Default: 16 (60Hz). */
  hoverIntervalMs?: number;
  /** Callback invoked whenever a move sample should be transmitted immediately or on trailing flush. */
  onEmit: (sample: DesktopPointerMoveSample) => void;
  /** High-resolution clock source (ms). Defaults to `performance.now`. */
  now?: () => number;
  /** Optional custom timer scheduler (for deterministic tests). Defaults to `globalThis.setTimeout`. */
  schedule?: (fn: () => void, delayMs: number) => unknown;
  /** Optional custom timer cancellation (for deterministic tests). Defaults to `globalThis.clearTimeout`. */
  cancel?: (handle: unknown) => void;
}

export interface DesktopInputCoalescer {
  /**
   * Submits a pointer move sample.
   * Sends immediately on leading edge (`now - lastSentAt >= intervalMs`), button transition,
   * or stylus bypass; otherwise coalesces and schedules a trailing flush timer.
   * Returns `true` if emitted synchronously, `false` if coalesced for trailing flush.
   */
  enqueue(sample: DesktopPointerMoveSample): boolean;
  /**
   * Immediately flushes any pending coalesced coordinate (e.g. right before sending
   * `mouse_down` or `mouse_up` so button clicks always land on the exact final coordinate).
   * Returns `true` if a pending sample was emitted.
   */
  flush(): boolean;
  /**
   * Records a button transition (`mouse_down` / `mouse_up`), immediately flushing any
   * pending move sample first and updating the tracked button bitmask.
   */
  onButtonTransition(nextButtons: number): boolean;
  /** Returns whether a coalesced sample is currently awaiting trailing flush. */
  hasPending(): boolean;
  /** Resets all coalescer state and cancels any scheduled trailing timer. */
  reset(): void;
  /** Cancels any pending trailing timer and clears queued state. */
  dispose(): void;
}

export const DEFAULT_DRAG_INTERVAL_MS = 8;
export const DEFAULT_HOVER_INTERVAL_MS = 16;

export function createDesktopInputCoalescer(
  options: DesktopInputCoalescerOptions
): DesktopInputCoalescer {
  const dragIntervalMs = Math.max(1, options.dragIntervalMs ?? DEFAULT_DRAG_INTERVAL_MS);
  const hoverIntervalMs = Math.max(1, options.hoverIntervalMs ?? DEFAULT_HOVER_INTERVAL_MS);
  const nowFn = options.now ?? (() => performance.now());
  const scheduleFn =
    options.schedule ?? ((fn: () => void, delayMs: number) => globalThis.setTimeout(fn, delayMs));
  const cancelFn =
    options.cancel ??
    ((handle: unknown) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>));

  let lastSentAt = -Infinity;
  let lastSentButtons: number | undefined;
  let pending: DesktopPointerMoveSample | null = null;
  let timerHandle: unknown = null;

  function intervalFor(buttons: number | undefined): number {
    return (buttons ?? 0) !== 0 ? dragIntervalMs : hoverIntervalMs;
  }

  function clearTimer(): void {
    if (timerHandle !== null) {
      cancelFn(timerHandle);
      timerHandle = null;
    }
  }

  function emitNow(sample: DesktopPointerMoveSample, now: number): void {
    clearTimer();
    pending = null;
    lastSentAt = now;
    lastSentButtons = sample.buttons;
    options.onEmit(sample);
  }

  function flush(): boolean {
    if (!pending) {
      clearTimer();
      return false;
    }
    const toSend = pending;
    emitNow(toSend, nowFn());
    return true;
  }

  function scheduleTrailing(now: number, buttons: number | undefined): void {
    if (timerHandle !== null) return;
    const minInterval = intervalFor(buttons);
    const elapsed = now - lastSentAt;
    const delay = Math.max(0, minInterval - elapsed);
    timerHandle = scheduleFn(() => {
      timerHandle = null;
      if (pending) {
        const toSend = pending;
        emitNow(toSend, nowFn());
      }
    }, delay);
  }

  function enqueue(sample: DesktopPointerMoveSample): boolean {
    const now = nowFn();
    const curButtons = sample.buttons;
    const buttonTransitioned =
      (curButtons !== undefined &&
        lastSentButtons !== undefined &&
        curButtons !== lastSentButtons) ||
      (curButtons !== undefined &&
        pending !== null &&
        pending.buttons !== undefined &&
        curButtons !== pending.buttons);
    const minInterval = intervalFor(curButtons);

    if (
      sample.isStylus ||
      buttonTransitioned ||
      (now - lastSentAt >= minInterval && pending === null)
    ) {
      emitNow(sample, now);
      return true;
    }

    if (sample.relative && pending && pending.relative) {
      pending.dx = (pending.dx ?? 0) + (sample.dx ?? 0);
      pending.dy = (pending.dy ?? 0) + (sample.dy ?? 0);
      pending.buttons = sample.buttons;
      pending.isStylus = sample.isStylus;
    } else if (pending !== null) {
      pending.nx = sample.nx;
      pending.ny = sample.ny;
      pending.dx = sample.dx;
      pending.dy = sample.dy;
      pending.relative = sample.relative;
      pending.buttons = sample.buttons;
      pending.isStylus = sample.isStylus;
    } else {
      pending = { ...sample };
    }
    scheduleTrailing(now, curButtons);
    return false;
  }

  function onButtonTransition(nextButtons: number): boolean {
    const flushed = flush();
    lastSentButtons = nextButtons;
    return flushed;
  }

  function reset(): void {
    clearTimer();
    pending = null;
    lastSentAt = -Infinity;
    lastSentButtons = undefined;
  }

  return {
    enqueue,
    flush,
    onButtonTransition,
    hasPending: () => pending !== null,
    reset,
    dispose: reset,
  };
}

// ---------------------------------------------------------------------------
// Desktop Trackpad Pinch / Magnify Classifier & Phase Lifecycle Controller
// ---------------------------------------------------------------------------

/**
 * Pinch gesture routing mode for desktop canvases:
 * - `'remote_gestures'` (default on desktop Web/Wails): two-finger trackpad pinch
 *   forwards directly to the remote host instead of zooming the local canvas.
 * - `'local_zoom'`: zooms the local viewport (used on touchscreens or explicit opt-in).
 */
export type DesktopGestureMode = 'remote_gestures' | 'local_zoom';

export const DEFAULT_DESKTOP_GESTURE_MODE: DesktopGestureMode = 'remote_gestures';

export type DesktopWheelAction = 'remote_pinch' | 'viewport_zoom' | 'remote_scroll';

export type DesktopPinchPhase = 'began' | 'changed' | 'ended' | 'cancelled';

export interface ClassifyDesktopWheelOptions {
  /** Browser `WheelEvent.ctrlKey` (true for synthetic trackpad pinch-to-zoom AND physical Ctrl+wheel). */
  ctrlKey: boolean;
  /** True when the user is physically holding the Ctrl key on the keyboard. */
  physicalCtrlHeld?: boolean;
  altKey?: boolean;
  metaKey?: boolean;
  /** `WheelEvent.deltaMode` (`0` = DOM_DELTA_PIXEL). */
  deltaMode?: number;
  /** Explicit gesture routing mode; defaults to `'remote_gestures'` on desktop, `'local_zoom'` on touch devices. */
  gestureMode?: DesktopGestureMode;
  /** True on touchscreen mobile/tablet layouts where pinch should default to local viewport zoom. */
  isTouchDevice?: boolean;
}

/**
 * Classifies a DOM `wheel` event on the remote desktop canvas:
 * - Synthetic trackpad pinch (`ctrlKey && !physicalCtrlHeld && !altKey && !metaKey && deltaMode === 0`):
 *   routes to `'remote_pinch'` by default on desktop (or `'viewport_zoom'` when explicitly set to `'local_zoom'`).
 * - Physical `Ctrl + Wheel` (`physicalCtrlHeld === true`) or regular scroll:
 *   routes to `'remote_scroll'` (with modifier flags forwarded to the remote host).
 *
 * Callers MUST attach the DOM `wheel` listener with `{ passive: false }` and call
 * `event.preventDefault()` so the local browser / WebView2 does not zoom the page.
 */
export function classifyDesktopWheelEvent(opts: ClassifyDesktopWheelOptions): DesktopWheelAction {
  const deltaMode = opts.deltaMode ?? 0;
  if (
    opts.ctrlKey &&
    !opts.physicalCtrlHeld &&
    !opts.altKey &&
    !opts.metaKey &&
    deltaMode === 0
  ) {
    const effectiveMode: DesktopGestureMode =
      opts.gestureMode ?? (opts.isTouchDevice ? 'local_zoom' : DEFAULT_DESKTOP_GESTURE_MODE);
    return effectiveMode === 'local_zoom' ? 'viewport_zoom' : 'remote_pinch';
  }
  return 'remote_scroll';
}

/**
 * Converts a browser trackpad pinch `WheelEvent.deltaY` (when `ctrlKey === true`)
 * into a smooth incremental multiplicative scale factor (`> 1.0` zooms in, `< 1.0` zooms out).
 */
export function computePinchScaleFromWheelDelta(deltaY: number): number {
  if (!Number.isFinite(deltaY) || deltaY === 0) return 1;
  const clamped = Math.max(-120, Math.min(120, deltaY));
  return Math.max(0.1, Math.min(10.0, Math.exp(-clamped * 0.01)));
}

export interface DesktopPinchSample {
  scale: number;
  phase: DesktopPinchPhase;
  nx?: number;
  ny?: number;
}

export interface DesktopPinchControllerOptions {
  /** Idle timeout (ms) after the last `wheel` pinch frame before emitting `phase: 'ended'`. Default: 140. */
  endDelayMs?: number;
  /** Invoked for each remote pinch gesture frame (`began`, `changed`, `ended`, `cancelled`). */
  onEmit: (sample: DesktopPinchSample) => void;
  /** Optional custom timer scheduler (for deterministic tests). Defaults to `globalThis.setTimeout`. */
  schedule?: (fn: () => void, delayMs: number) => unknown;
  /** Optional custom timer cancellation (for deterministic tests). Defaults to `globalThis.clearTimeout`. */
  cancel?: (handle: unknown) => void;
}

export interface DesktopPinchController {
  /**
   * Handles a browser/WebView2 synthetic pinch `wheel` frame (`ctrlKey === true`).
   * Emits `began` on the first frame, `changed` on subsequent frames, and arms a
   * trailing idle timer to emit `ended`. Returns `true` if a sample was emitted.
   */
  handleWheelPinch(deltaY: number, coords?: { nx: number; ny: number }): boolean;
  /**
   * Handles Safari/WebKit `gesturestart`/`gesturechange`/`gestureend` events,
   * converting cumulative `event.scale` into incremental per-frame scale factors.
   */
  handleSafariGesture(
    phase: 'began' | 'changed' | 'ended',
    cumulativeScale: number,
    coords?: { nx: number; ny: number }
  ): boolean;
  /** Immediately terminates an active pinch gesture (call on blur, pointerdown, non-pinch scroll, or disconnect). */
  end(phase?: 'ended' | 'cancelled'): boolean;
  /** Returns whether a remote pinch gesture is currently active. */
  isActive(): boolean;
  /** Cancels timers and clears state without emitting an end frame. */
  reset(): void;
  /** Disposes timers and clears state. */
  dispose(): void;
}

export const DEFAULT_PINCH_END_DELAY_MS = 140;

export function createDesktopPinchController(
  options: DesktopPinchControllerOptions
): DesktopPinchController {
  const endDelayMs = Math.max(16, options.endDelayMs ?? DEFAULT_PINCH_END_DELAY_MS);
  const scheduleFn =
    options.schedule ?? ((fn: () => void, delayMs: number) => globalThis.setTimeout(fn, delayMs));
  const cancelFn =
    options.cancel ??
    ((handle: unknown) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>));

  let active = false;
  let lastCoords: { nx: number; ny: number } | undefined;
  let lastSafariScale = 1.0;
  let endTimer: unknown = null;

  function clearEndTimer(): void {
    if (endTimer !== null) {
      cancelFn(endTimer);
      endTimer = null;
    }
  }

  function sanitizeCoords(coords?: { nx: number; ny: number }): { nx: number; ny: number } | undefined {
    if (!coords || !Number.isFinite(coords.nx) || !Number.isFinite(coords.ny)) return undefined;
    return {
      nx: Math.max(0, Math.min(1, coords.nx)),
      ny: Math.max(0, Math.min(1, coords.ny)),
    };
  }

  function emit(scale: number, phase: DesktopPinchPhase, coords?: { nx: number; ny: number }): void {
    const sample: DesktopPinchSample = { scale, phase };
    if (coords) {
      sample.nx = coords.nx;
      sample.ny = coords.ny;
    }
    options.onEmit(sample);
  }

  function armEndTimer(): void {
    clearEndTimer();
    endTimer = scheduleFn(() => {
      endTimer = null;
      if (!active) return;
      active = false;
      const coords = lastCoords;
      lastCoords = undefined;
      emit(1.0, 'ended', coords);
    }, endDelayMs);
  }

  function handleWheelPinch(deltaY: number, coords?: { nx: number; ny: number }): boolean {
    const scale = computePinchScaleFromWheelDelta(deltaY);
    if (scale === 1) return false;
    const clean = sanitizeCoords(coords) ?? lastCoords;
    lastCoords = clean;
    const phase: DesktopPinchPhase = active ? 'changed' : 'began';
    active = true;
    emit(scale, phase, clean);
    armEndTimer();
    return true;
  }

  function handleSafariGesture(
    phase: 'began' | 'changed' | 'ended',
    cumulativeScale: number,
    coords?: { nx: number; ny: number }
  ): boolean {
    clearEndTimer();
    const clean = sanitizeCoords(coords) ?? lastCoords;
    lastCoords = clean;
    const safeScale = Number.isFinite(cumulativeScale) && cumulativeScale > 0 ? cumulativeScale : 1.0;

    if (phase === 'began') {
      active = true;
      lastSafariScale = safeScale;
      emit(1.0, 'began', clean);
      return true;
    }
    if (phase === 'ended') {
      if (!active) return false;
      active = false;
      lastSafariScale = 1.0;
      lastCoords = undefined;
      emit(1.0, 'ended', clean);
      return true;
    }
    const prev = lastSafariScale > 0 ? lastSafariScale : 1.0;
    const step = Math.max(0.1, Math.min(10.0, safeScale / prev));
    lastSafariScale = safeScale;
    const outPhase: DesktopPinchPhase = active ? 'changed' : 'began';
    active = true;
    emit(step, outPhase, clean);
    return true;
  }

  function end(phase: 'ended' | 'cancelled' = 'ended'): boolean {
    clearEndTimer();
    if (!active) return false;
    active = false;
    lastSafariScale = 1.0;
    const coords = lastCoords;
    lastCoords = undefined;
    emit(1.0, phase, coords);
    return true;
  }

  function reset(): void {
    clearEndTimer();
    active = false;
    lastSafariScale = 1.0;
    lastCoords = undefined;
  }

  return {
    handleWheelPinch,
    handleSafariGesture,
    end,
    isActive: () => active,
    reset,
    dispose: reset,
  };
}

// ---------------------------------------------------------------------------
// Desktop Wheel Event Classifier & Normalizer (Discrete Mouse vs Trackpad)
// ---------------------------------------------------------------------------

export interface WheelEventLike {
  deltaX: number;
  deltaY: number;
  /** `0` = DOM_DELTA_PIXEL, `1` = DOM_DELTA_LINE, `2` = DOM_DELTA_PAGE */
  deltaMode?: number;
  /** Non-standard Chromium/WebKit horizontal wheelDelta (±120 per discrete notch). */
  wheelDeltaX?: number;
  /** Non-standard Chromium/WebKit vertical wheelDelta (±120 per discrete notch). */
  wheelDeltaY?: number;
  /** Non-standard Chromium/WebKit wheelDelta (±120 per discrete notch). */
  wheelDelta?: number;
  shiftKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
  metaKey?: boolean;
}

export interface NormalizedWheelScroll {
  dx: number;
  dy: number;
  scrollUnit: 'pixel' | 'line';
  /** True for discrete mouse-wheel ticks that should be dispatched immediately without coalescing. */
  immediate: boolean;
  shift: boolean;
  ctrl: boolean;
  alt: boolean;
  meta: boolean;
}

const DISCRETE_WHEEL_LINES_PER_NOTCH = 3;

function isCoarseDiscreteNotchPixelStep(v: number): boolean {
  if (v === 0 || !Number.isInteger(v)) return false;
  const absV = Math.abs(v);
  return absV % 100 === 0 || absV % 120 === 0;
}

function discreteNotchesFromWheelDelta(rawDelta: number, wd: number | undefined): number {
  if (rawDelta === 0 || wd === undefined || !Number.isFinite(wd) || wd === 0) return 0;
  const absWd = Math.abs(wd);
  // On macOS Chrome trackpads, wheelDelta === -delta * 3 (e.g. deltaY=40, wheelDeltaY=-120).
  // Real Windows/Linux discrete wheels report ±120 multiples with non-3x pixel deltas (e.g. 100, 120, 53).
  if (absWd >= 120 && absWd % 120 === 0 && Math.abs(rawDelta * 3) !== absWd) {
    return Math.sign(rawDelta) * Math.max(1, Math.round(absWd / 120));
  }
  return 0;
}

function discreteNotchesFromCoarseDelta(rawDelta: number): number {
  if (!isCoarseDiscreteNotchPixelStep(rawDelta)) return 0;
  const absV = Math.abs(rawDelta);
  const step = absV % 120 === 0 ? 120 : 100;
  return Math.sign(rawDelta) * Math.max(1, Math.round(absV / step));
}

/**
 * Classifies and normalizes a DOM `WheelEvent` into Web-direction deltas (`+dx` right, `+dy` down)
 * with explicit `scrollUnit` (`'line'` vs `'pixel'`):
 * - `deltaMode === 1` (`DOM_DELTA_LINE`): forwarded directly as `'line'` without multiplying by 16.
 * - Windows/Chromium discrete wheel steps (`±100`/`±120` multiples or `wheelDelta` multiples of `±120`):
 *   converted to discrete `'line'` ticks with `immediate: true` (bypassing scroll coalescing).
 * - Pure horizontal discrete scroll with `shiftKey` (`dx !== 0 && dy === 0`): strips `shift` so
 *   macOS AppKit does not transpose horizontal scroll a second time.
 * - Fine-grained trackpad deltas: preserved as `'pixel'` with `immediate: false`.
 */
export function classifyAndNormalizeWheel(e: WheelEventLike): NormalizedWheelScroll | null {
  const rawDx = Number.isFinite(e.deltaX) ? e.deltaX : 0;
  const rawDy = Number.isFinite(e.deltaY) ? e.deltaY : 0;
  if (rawDx === 0 && rawDy === 0) return null;

  const deltaMode = e.deltaMode ?? 0;
  let dx = rawDx;
  let dy = rawDy;
  let scrollUnit: 'pixel' | 'line' = 'pixel';
  let immediate = false;

  if (deltaMode === 1) {
    scrollUnit = 'line';
    immediate = true;
  } else if (deltaMode === 2) {
    scrollUnit = 'line';
    immediate = true;
    dx = rawDx * 24;
    dy = rawDy * 24;
  } else {
    const singleAxis = rawDx === 0 || rawDy === 0;
    if (singleAxis) {
      const wdX = e.wheelDeltaX ?? (rawDx !== 0 && rawDy === 0 ? e.wheelDelta : undefined);
      const wdY = e.wheelDeltaY ?? (rawDy !== 0 && rawDx === 0 ? e.wheelDelta : undefined);
      const notchesX =
        discreteNotchesFromWheelDelta(rawDx, wdX) || discreteNotchesFromCoarseDelta(rawDx);
      const notchesY =
        discreteNotchesFromWheelDelta(rawDy, wdY) || discreteNotchesFromCoarseDelta(rawDy);
      if (notchesX !== 0 || notchesY !== 0) {
        scrollUnit = 'line';
        immediate = true;
        dx = notchesX * DISCRETE_WHEEL_LINES_PER_NOTCH;
        dy = notchesY * DISCRETE_WHEEL_LINES_PER_NOTCH;
      }
    }
  }

  const shift = Boolean(e.shiftKey) && !(scrollUnit === 'line' && dx !== 0 && dy === 0);
  return {
    dx,
    dy,
    scrollUnit,
    immediate,
    shift,
    ctrl: Boolean(e.ctrlKey),
    alt: Boolean(e.altKey),
    meta: Boolean(e.metaKey),
  };
}
