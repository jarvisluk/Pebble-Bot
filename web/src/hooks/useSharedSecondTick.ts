import { useEffect, useState } from 'react';
import {
  createSharedSecondTickClock,
  type SharedSecondTickClock,
  type SharedSecondTickEnv,
} from '../lib/sharedSecondTickCore';

export {
  createSharedSecondTickClock,
  type SharedSecondTickClock,
  type SharedSecondTickEnv,
};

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
