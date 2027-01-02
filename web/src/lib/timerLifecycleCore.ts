export interface TimerLifecycleEnv {
  now: () => number;
  isHidden: () => boolean;
  setInterval: (cb: () => void, ms: number) => number;
  clearInterval: (id: number) => void;
  addVisibilityListener: (cb: () => void) => void;
  removeVisibilityListener: (cb: () => void) => void;
}

export function createBrowserTimerLifecycleEnv(): TimerLifecycleEnv {
  return {
    now: () => Date.now(),
    isHidden: () => typeof document !== 'undefined' && Boolean(document.hidden),
    setInterval: (cb, ms) => window.setInterval(cb, ms),
    clearInterval: (id) => window.clearInterval(id),
    addVisibilityListener: (cb) => {
      if (typeof document !== 'undefined') {
        document.addEventListener('visibilitychange', cb);
      }
    },
    removeVisibilityListener: (cb) => {
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', cb);
      }
    },
  };
}

export interface DeadlineCountdownOptions {
  deadlineMs: number;
  intervalMs?: number;
  env: TimerLifecycleEnv;
  onRemaining: (remainingSeconds: number, nowMs: number) => void;
  onExpire?: (nowMs: number) => void;
}

/**
 * Starts a countdown timer against deadlineMs that:
 * - evaluates immediately and skips scheduling an interval if already expired,
 * - clears its interval and visibility listener immediately once expired,
 * - re-evaluates immediately when the document becomes visible again.
 */
export function startDeadlineCountdown(opts: DeadlineCountdownOptions): () => void {
  const intervalMs = opts.intervalMs ?? 1000;
  let timerId: number | null = null;
  let stopped = false;
  let expiredEmitted = false;
  let listening = false;

  const stop = () => {
    if (stopped) return;
    stopped = true;
    if (timerId !== null) {
      opts.env.clearInterval(timerId);
      timerId = null;
    }
    if (listening) {
      opts.env.removeVisibilityListener(onVisibilityChange);
      listening = false;
    }
  };

  const evaluate = (): boolean => {
    if (stopped) return true;
    const nowMs = opts.env.now();
    const remainingSeconds = Math.max(0, Math.ceil((opts.deadlineMs - nowMs) / 1000));
    opts.onRemaining(remainingSeconds, nowMs);
    if (remainingSeconds <= 0) {
      stop();
      if (!expiredEmitted) {
        expiredEmitted = true;
        opts.onExpire?.(nowMs);
      }
      return true;
    }
    return false;
  };

  const onVisibilityChange = () => {
    if (stopped || opts.env.isHidden()) return;
    evaluate();
  };

  if (evaluate()) {
    return stop;
  }

  timerId = opts.env.setInterval(() => {
    if (opts.env.isHidden()) return;
    evaluate();
  }, intervalMs);
  opts.env.addVisibilityListener(onVisibilityChange);
  listening = true;

  return stop;
}

export interface VisibilityAwarePollOptions {
  intervalMs: number;
  env: TimerLifecycleEnv;
  onPoll: () => void;
}

/**
 * Runs a periodic poll that skips ticks while the document is hidden and
 * triggers an immediate catch-up poll when the document becomes visible again.
 */
export function startVisibilityAwarePoll(opts: VisibilityAwarePollOptions): () => void {
  let stopped = false;
  const onTick = () => {
    if (stopped || opts.env.isHidden()) return;
    opts.onPoll();
  };

  const timerId = opts.env.setInterval(onTick, opts.intervalMs);
  opts.env.addVisibilityListener(onTick);

  return () => {
    if (stopped) return;
    stopped = true;
    opts.env.clearInterval(timerId);
    opts.env.removeVisibilityListener(onTick);
  };
}
