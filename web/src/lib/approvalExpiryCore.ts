export const APPROVAL_EXPIRY_POLL_MS = 15_000;

export interface ApprovalExpiryClockEnv {
  now: () => number;
  isHidden: () => boolean;
  setInterval: (cb: () => void, ms: number) => unknown;
  clearInterval: (id: unknown) => void;
  addVisibilityListener: (cb: () => void) => void;
  removeVisibilityListener: (cb: () => void) => void;
}

export function parseApprovalExpiryMs(expiresAt?: string): number | null {
  if (!expiresAt) return null;
  const expMs = Date.parse(expiresAt);
  return Number.isFinite(expMs) ? expMs : null;
}

export function isApprovalExpiryElapsed(expiresAt: string | undefined, nowMs: number): boolean {
  const expMs = parseApprovalExpiryMs(expiresAt);
  if (expMs === null) return false;
  return nowMs >= expMs;
}

/**
 * Schedules approval expiry countdown updates with:
 * - zero timers/listeners when expiresAt is absent, invalid, or already expired
 * - skip-while-hidden polling + catch-up tick on visibilitychange
 * - automatic teardown once nowMs >= expiresAt
 */
export function startApprovalExpiryClock(opts: {
  expiresAt?: string;
  intervalMs?: number;
  env: ApprovalExpiryClockEnv;
  onTick: (nowMs: number) => void;
}): () => void {
  const expMs = parseApprovalExpiryMs(opts.expiresAt);
  if (expMs === null) {
    return () => {};
  }

  const initialNow = opts.env.now();
  opts.onTick(initialNow);
  if (initialNow >= expMs) {
    return () => {};
  }

  const intervalMs = opts.intervalMs ?? APPROVAL_EXPIRY_POLL_MS;
  let timerId: unknown = null;
  let disposed = false;

  const stop = () => {
    if (disposed) return;
    disposed = true;
    if (timerId !== null) {
      opts.env.clearInterval(timerId);
      timerId = null;
    }
    opts.env.removeVisibilityListener(onVisibilityChange);
  };

  const emitTick = () => {
    if (disposed) return;
    const nowMs = opts.env.now();
    opts.onTick(nowMs);
    if (nowMs >= expMs) {
      stop();
    }
  };

  const onInterval = () => {
    if (opts.env.isHidden()) return;
    emitTick();
  };

  const onVisibilityChange = () => {
    if (opts.env.isHidden()) return;
    emitTick();
  };

  timerId = opts.env.setInterval(onInterval, intervalMs);
  opts.env.addVisibilityListener(onVisibilityChange);
  return stop;
}
