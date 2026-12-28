import { useEffect, useState } from 'react';
import { detectDeviceTimezone, detectDeviceUtcOffsetSec } from '../lib/timezone';

export function useDetectedTimezone(): { timezone: string; utcOffsetSec: number } {
  const [state, setState] = useState<{ timezone: string; utcOffsetSec: number }>(() => ({
    timezone: detectDeviceTimezone(),
    utcOffsetSec: detectDeviceUtcOffsetSec(),
  }));

  useEffect(() => {
    const refresh = () => {
      const timezone = detectDeviceTimezone();
      const utcOffsetSec = detectDeviceUtcOffsetSec();
      setState((prev) =>
        prev.timezone === timezone && prev.utcOffsetSec === utcOffsetSec ? prev : { timezone, utcOffsetSec },
      );
    };
    const onVisibility = () => {
      if (typeof document !== 'undefined' && document.visibilityState === 'visible') {
        refresh();
      }
    };
    window.addEventListener('focus', refresh);
    window.addEventListener('pageshow', refresh);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.removeEventListener('focus', refresh);
      window.removeEventListener('pageshow', refresh);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, []);

  return state;
}
