import { useEffect, useRef, useState } from 'react';
import { isUnsupportedCapabilityError, reportPresence } from '../lib/api';
import { computeWebPresenceState, PRESENCE_HEARTBEAT_MS } from '../lib/chatReadSync';

export interface UsePresenceOpts {
  enabled: boolean;
  clientId: string;
  deviceId: string;
  activeBotId: string | null;
  view: 'chat' | 'settings';
  loginOpen: boolean;
  unboxOpen: boolean;
  botInfoOpen: boolean;
  standaloneDeskOpen: boolean;
  deskOpen: boolean;
  deskChatOpen: boolean;
  onUnsupported?: () => void;
}

export function usePresence(opts: UsePresenceOpts): { windowFocused: boolean; pageVisible: boolean } {
  const {
    enabled,
    clientId,
    deviceId,
    activeBotId,
    view,
    loginOpen,
    unboxOpen,
    botInfoOpen,
    standaloneDeskOpen,
    deskOpen,
    deskChatOpen,
    onUnsupported,
  } = opts;

  const [windowFocused, setWindowFocused] = useState<boolean>(() =>
    typeof document !== 'undefined' && typeof document.hasFocus === 'function' ? document.hasFocus() : true,
  );
  const [visibilityState, setVisibilityState] = useState<string>(() =>
    typeof document !== 'undefined' ? document.visibilityState || 'visible' : 'visible',
  );

  useEffect(() => {
    if (typeof window === 'undefined' || typeof document === 'undefined') return;
    const onFocus = () => setWindowFocused(true);
    const onBlur = () => setWindowFocused(false);
    const onVisibility = () => {
      const next = document.visibilityState || (document.hidden ? 'hidden' : 'visible');
      setVisibilityState(next);
      if (next === 'visible' && typeof document.hasFocus === 'function') {
        setWindowFocused(document.hasFocus());
      }
    };
    window.addEventListener('focus', onFocus);
    window.addEventListener('blur', onBlur);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.removeEventListener('focus', onFocus);
      window.removeEventListener('blur', onBlur);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, []);

  const presence = computeWebPresenceState({
    visibilityState,
    windowFocused,
    view,
    loginOpen,
    unboxOpen,
    botInfoOpen,
    standaloneDeskOpen,
    deskOpen,
    deskChatOpen,
    activeBotId,
  });

  const lastSentRef = useRef<{ focused: boolean; activeBotId: string } | null>(null);
  const enabledRef = useRef(enabled);
  enabledRef.current = enabled;
  const onUnsupportedRef = useRef(onUnsupported);
  onUnsupportedRef.current = onUnsupported;

  useEffect(() => {
    if (!enabled || !clientId) {
      if (lastSentRef.current?.focused) {
        lastSentRef.current = { focused: false, activeBotId: '' };
        void reportPresence({
          clientId,
          deviceId,
          platform: 'web',
          activeBotId: '',
          focused: false,
        }).catch(() => {});
      }
      return;
    }

    const sendNow = (focused: boolean, botId: string) => {
      lastSentRef.current = { focused, activeBotId: botId };
      void reportPresence({
        clientId,
        deviceId,
        platform: 'web',
        activeBotId: focused ? botId : '',
        focused,
      }).catch((err) => {
        if (isUnsupportedCapabilityError(err)) {
          onUnsupportedRef.current?.();
        }
      });
    };

    const prev = lastSentRef.current;
    if (!prev || prev.focused !== presence.focused || prev.activeBotId !== presence.activeBotId) {
      sendNow(presence.focused, presence.activeBotId);
    }

    if (!presence.focused) return;

    const timer = window.setInterval(() => {
      if (!enabledRef.current) return;
      sendNow(true, presence.activeBotId);
    }, PRESENCE_HEARTBEAT_MS);

    return () => {
      window.clearInterval(timer);
    };
  }, [enabled, clientId, deviceId, presence.focused, presence.activeBotId]);

  useEffect(() => {
    if (typeof window === 'undefined' || !clientId) return;
    const clearPresenceKeepalive = () => {
      if (!enabledRef.current || !lastSentRef.current?.focused) return;
      lastSentRef.current = { focused: false, activeBotId: '' };
      void reportPresence(
        {
          clientId,
          deviceId,
          platform: 'web',
          activeBotId: '',
          focused: false,
        },
        { keepalive: true },
      );
    };
    window.addEventListener('pagehide', clearPresenceKeepalive);
    window.addEventListener('beforeunload', clearPresenceKeepalive);
    return () => {
      window.removeEventListener('pagehide', clearPresenceKeepalive);
      window.removeEventListener('beforeunload', clearPresenceKeepalive);
      clearPresenceKeepalive();
    };
  }, [clientId, deviceId]);

  return {
    windowFocused,
    pageVisible: visibilityState !== 'hidden',
  };
}
