import { useCallback, useEffect, useRef, useState } from 'react';
import {
  buildDesktopAudioWsUrl,
  deinterleavePcm16Into,
  parseDesktopAudioFrame,
} from './desktopAudio';

export {
  DESKTOP_AUDIO_CODEC_PCM16LE,
  DESKTOP_AUDIO_HEADER_SIZE,
  DESKTOP_AUDIO_VERSION,
  buildDesktopAudioWsUrl,
  deinterleavePcm16Into,
  deinterleavePcm16ToFloat32,
  encodeDesktopAudioFrame,
  parseDesktopAudioFrame,
  type DesktopAudioFrame,
  type ParseDesktopAudioFrameOptions,
} from './desktopAudio';

export interface UseDesktopAudioOpts {
  open: boolean;
  enabled: boolean;
  target: string;
}

export interface DesktopAudioHandle {
  muted: boolean;
  active: boolean;
  error: string;
  toggleMute: () => void;
  setMuted: (muted: boolean) => void;
  stopAudio: () => void;
}

const TARGET_LEAD_SEC = 0.04;
const MIN_LEAD_SEC = 0.008;
const MAX_LEAD_SEC = 0.35;

export function useDesktopAudio(opts: UseDesktopAudioOpts): DesktopAudioHandle {
  const { open, enabled, target } = opts;
  const [muted, setMutedState] = useState(true);
  const [active, setActive] = useState(false);
  const [error, setError] = useState('');

  const ctxRef = useRef<AudioContext | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const mutedRef = useRef(true);
  const nextPlayTimeRef = useRef(0);
  const channelTargetsRef = useRef<Float32Array[]>([]);

  const stopAudio = useCallback(() => {
    const ws = wsRef.current;
    wsRef.current = null;
    if (ws) {
      try {
        ws.onopen = null;
        ws.onmessage = null;
        ws.onerror = null;
        ws.onclose = null;
        ws.close();
      } catch {}
    }
    nextPlayTimeRef.current = 0;
    if (ctxRef.current && ctxRef.current.state === 'running') {
      void ctxRef.current.suspend().catch(() => {});
    }
  }, []);

  const ensureAudioContext = useCallback((): AudioContext | null => {
    if (typeof window === 'undefined') return null;
    const AudioCtx =
      window.AudioContext ||
      (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (!AudioCtx) return null;
    if (!ctxRef.current || ctxRef.current.state === 'closed') {
      ctxRef.current = new AudioCtx();
      nextPlayTimeRef.current = 0;
    }
    if (ctxRef.current.state === 'suspended') {
      void ctxRef.current.resume().catch(() => {});
    }
    return ctxRef.current;
  }, []);

  const setMuted = useCallback(
    (nextMuted: boolean) => {
      mutedRef.current = nextMuted;
      setError('');
      if (nextMuted) {
        stopAudio();
        setActive(false);
      } else {
        ensureAudioContext();
      }
      setMutedState(nextMuted);
    },
    [ensureAudioContext, stopAudio]
  );

  const toggleMute = useCallback(() => {
    setMuted(!mutedRef.current);
  }, [setMuted]);

  useEffect(() => {
    mutedRef.current = true;
    setMutedState(true);
    setActive(false);
    setError('');
  }, [target]);

  useEffect(() => {
    if (!open || !enabled || muted) {
      if (wsRef.current) {
        try {
          wsRef.current.onopen = null;
          wsRef.current.onmessage = null;
          wsRef.current.onerror = null;
          wsRef.current.onclose = null;
          wsRef.current.close();
        } catch {}
        wsRef.current = null;
      }
      setActive(false);
      nextPlayTimeRef.current = 0;
      if (ctxRef.current && ctxRef.current.state === 'running') {
        void ctxRef.current.suspend().catch(() => {});
      }
      return;
    }

    let disposed = false;
    const ctx = ensureAudioContext();
    if (!ctx) {
      setError('Web Audio API unavailable');
      setMutedState(true);
      return;
    }

    const url = buildDesktopAudioWsUrl(target);
    let ws: WebSocket;
    try {
      ws = new WebSocket(url);
      ws.binaryType = 'arraybuffer';
    } catch {
      setError('Audio connection failed');
      setMutedState(true);
      return;
    }
    wsRef.current = ws;
    nextPlayTimeRef.current = 0;

    const syncAudioPause = () => {
      if (disposed || wsRef.current !== ws || ws.readyState !== WebSocket.OPEN) return;
      if (document.hidden) {
        try {
          ws.send(JSON.stringify({ type: 'pause' }));
        } catch {}
        nextPlayTimeRef.current = 0;
        if (ctxRef.current && ctxRef.current.state === 'running') {
          void ctxRef.current.suspend().catch(() => {});
        }
      } else {
        if (ctxRef.current && ctxRef.current.state === 'suspended') {
          void ctxRef.current.resume().catch(() => {});
        }
        try {
          ws.send(JSON.stringify({ type: 'resume' }));
        } catch {}
      }
    };

    document.addEventListener('visibilitychange', syncAudioPause);

    ws.onopen = () => {
      if (disposed || wsRef.current !== ws) {
        try {
          ws.close();
        } catch {}
        return;
      }
      setActive(true);
      setError('');
      if (document.hidden) {
        syncAudioPause();
      }
    };

    ws.onmessage = (ev) => {
      if (disposed || wsRef.current !== ws) return;
      if (!(ev.data instanceof ArrayBuffer)) return;
      const frame = parseDesktopAudioFrame(ev.data, { zeroCopy: true });
      if (!frame || frame.frameCount <= 0) return;
      const audioCtx = ctxRef.current;
      if (!audioCtx || audioCtx.state === 'closed') return;
      if (audioCtx.state === 'suspended') {
        void audioCtx.resume().catch(() => {});
      }
      try {
        const buf = audioCtx.createBuffer(frame.channels, frame.frameCount, frame.sampleRate);
        const targets = channelTargetsRef.current;
        targets.length = frame.channels;
        for (let ch = 0; ch < frame.channels; ch += 1) {
          targets[ch] = buf.getChannelData(ch);
        }
        deinterleavePcm16Into(frame.samples, frame.channels, targets);
        targets.length = 0;
        const now = audioCtx.currentTime;
        let startAt = nextPlayTimeRef.current;
        if (startAt < now + MIN_LEAD_SEC || startAt > now + MAX_LEAD_SEC) {
          startAt = now + TARGET_LEAD_SEC;
        }
        const src = audioCtx.createBufferSource();
        src.buffer = buf;
        src.connect(audioCtx.destination);
        src.onended = () => {
          src.onended = null;
          try {
            src.disconnect();
          } catch {}
        };
        src.start(startAt);
        nextPlayTimeRef.current = startAt + buf.duration;
      } catch {}
    };

    ws.onerror = () => {
      if (disposed || wsRef.current !== ws) return;
      setActive(false);
      setError('Audio stream unavailable');
    };

    ws.onclose = () => {
      if (disposed || wsRef.current !== ws) return;
      wsRef.current = null;
      setActive(false);
    };

    return () => {
      disposed = true;
      document.removeEventListener('visibilitychange', syncAudioPause);
      try {
        ws.onopen = null;
        ws.onmessage = null;
        ws.onerror = null;
        ws.onclose = null;
        ws.close();
      } catch {}
      if (wsRef.current === ws) {
        wsRef.current = null;
      }
      setActive(false);
      nextPlayTimeRef.current = 0;
    };
  }, [open, enabled, muted, target, ensureAudioContext]);

  useEffect(() => {
    return () => {
      if (ctxRef.current && ctxRef.current.state !== 'closed') {
        void ctxRef.current.close().catch(() => {});
        ctxRef.current = null;
      }
    };
  }, []);

  return { muted, active, error, toggleMute, setMuted, stopAudio };
}
