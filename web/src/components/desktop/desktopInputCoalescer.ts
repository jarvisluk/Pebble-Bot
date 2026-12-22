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
