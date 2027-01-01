import { useEffect, useState } from 'react';

export interface SharedSecondTickEnv {
  now: () => number;
  setInterval: (cb: () => void, ms: number) => number;
  clearInterval: (id: number) => void;
  isHidden: () => boolean;
  addVisibilityListener: (cb: () => void) => void;
  removeVisibilityListener: (cb: () => void) => void;
}

export interface SharedSecondTickClock {
  subscribe: (listener: () => void) => () => void;
  getSnapshot: () => number;
  getSubscriberCount: () => number;
  isRunning: () => boolean;
}

export function createSharedSecondTickClock(
  env: SharedSecondTickEnv,
  intervalMs = 1000,
): SharedSecondTickClock {
  const listeners = new Set<() => void>();
  let currentMs = env.now();
  let timerId: number | null = null;
  let visibilityAttached = false;

  const notify = () => {
    currentMs = env.now();
    for (const cb of listeners) {
      cb();
    }
  };

  const stopTimer = () => {
    if (timerId !== null) {
      env.clearInterval(timerId);
      timerId = null;
    }
  };

  const startTimer = () => {
    if (timerId !== null || listeners.size === 0 || env.isHidden()) return;
    timerId = env.setInterval(() => {
      if (env.isHidden()) {
        stopTimer();
        return;
      }
      notify();
    }, intervalMs);
  };

  const handleVisibilityChange = () => {
    if (env.isHidden()) {
      stopTimer();
      return;
    }
    if (listeners.size > 0) {
      notify();
      startTimer();
    }
  };

  const attachVisibility = () => {
    if (visibilityAttached) return;
    visibilityAttached = true;
    env.addVisibilityListener(handleVisibilityChange);
  };

  const detachVisibility = () => {
    if (!visibilityAttached) return;
    visibilityAttached = false;
    env.removeVisibilityListener(handleVisibilityChange);
  };

  return {
    subscribe(listener: () => void) {
      if (listeners.size === 0) {
        currentMs = env.now();
      }
      listeners.add(listener);
      attachVisibility();
      startTimer();
      return () => {
        if (!listeners.delete(listener)) return;
        if (listeners.size === 0) {
          stopTimer();
          detachVisibility();
        }
      };
    },
    getSnapshot() {
      return currentMs;
    },
    getSubscriberCount() {
      return listeners.size;
    },
    isRunning() {
      return timerId !== null;
    },
  };
}

let defaultClock: SharedSecondTickClock | null = null;

function getDefaultClock(): SharedSecondTickClock {
  if (defaultClock) return defaultClock;
  defaultClock = createSharedSecondTickClock({
    now: () => Date.now(),
    setInterval: (cb, ms) => window.setInterval(cb, ms),
    clearInterval: (id) => window.clearInterval(id),
    isHidden: () => typeof document !== 'undefined' && Boolean(document.hidden),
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
  });
  return defaultClock;
}

export function subscribeSharedSecondTick(listener: () => void): () => void {
  if (typeof window === 'undefined') {
    return () => {};
  }
  return getDefaultClock().subscribe(listener);
}

export function useSharedSecondTick(enabled: boolean): number {
  const [nowMs, setNowMs] = useState(() => Date.now());
  useEffect(() => {
    if (!enabled) return;
    setNowMs(Date.now());
    const clock = getDefaultClock();
    return clock.subscribe(() => {
      setNowMs(clock.getSnapshot());
    });
  }, [enabled]);
  return nowMs;
}
