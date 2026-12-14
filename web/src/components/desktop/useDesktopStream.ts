import { useCallback, useEffect, useRef, useState } from 'react';
import type React from 'react';
import type {
  ActiveDesktopTarget,
  DesktopFrame,
  DesktopHostStatus,
  DesktopTarget,
  DesktopWindow,
  ScreenState,
  TakeoverRequest,
} from '../../types';
import { api, APIError, isUnsupportedCapabilityError } from '../../lib/api';
import { diagLogger } from '../../lib/diagnosticsLogger';
import {
  DesktopSessionFSM,
  FRAME_POLL_TIMEOUT_MS,
  buildTransportLadder,
  isLocalDesktopTarget,
  type DesktopActiveCodec,
  type DesktopFSMTransition,
  type DesktopSessionSnapshot,
  type DesktopTransportTier,
} from './desktopV2Protocol';
import {
  connectDesktopV1VideoWs,
  connectDesktopV2VideoWs,
  detectClientHwHevc,
  type DesktopMode,
  type DesktopVideoWsHandle,
} from './wsH264Client';

export type DesktopTransportMode = 'v2-ws' | 'v1-ws' | 'polling' | 'idle';

export interface UseDesktopStreamOpts {
  open: boolean;
  target: string;
  supportsV2: boolean;
  supportsV2HEVC: boolean;
  supportsV2RemoteVideo?: boolean;
  supportsWS: boolean;
  supportsHEVC: boolean;
  selfHostId?: string;
  viewOnly?: boolean;
  openRef: React.MutableRefObject<boolean>;
  targetRef: React.MutableRefObject<string>;
  selectedWindowIdRef: React.MutableRefObject<string>;
  targetsRef: React.MutableRefObject<DesktopTarget[]>;
  streamGenRef: React.MutableRefObject<number>;
  statsTimerRef: React.MutableRefObject<number | null>;
  frameTimerRef: React.MutableRefObject<number | null>;
  frameAbortRef: React.MutableRefObject<AbortController | null>;
  wheelTimerRef: React.MutableRefObject<number | null>;
  wheelAccRef: React.MutableRefObject<{ dx: number; dy: number }>;
  wsRef: React.MutableRefObject<WebSocket | null>;
  decoderRef: React.MutableRefObject<VideoDecoder | null>;
  canvasRef: React.RefObject<HTMLCanvasElement | null>;
  frameRef: React.MutableRefObject<DesktopFrame | null>;
  hostStatusRef: React.MutableRefObject<DesktopHostStatus | null>;
  setTargets: (items: DesktopTarget[]) => void;
  setWindows: (items: DesktopWindow[]) => void;
  setFps: React.Dispatch<React.SetStateAction<number>>;
  setRtt: (v: number) => void;
  setResLabel: (s: string) => void;
  setActivePreset: (s: string) => void;
  setBitrateKbps: (v: number) => void;
  setLiveBitrateKbps?: (v: number) => void;
  setScreen: (s: ScreenState) => void;
  setHostStatus: (s: DesktopHostStatus | null) => void;
  setInstallCmdHint: (s: string) => void;
  onUnsupportedCap?: (cap: string) => void;
  onChangeTarget: (target: string) => void;
  onActiveTargetSync?: (active: ActiveDesktopTarget) => void;
  onTakeoversChange: (items: TakeoverRequest[]) => void;
  t: (k: string, vars?: Record<string, string | number>) => string;
}

function deriveLegacyMode(
  snap: DesktopSessionSnapshot,
  transport: DesktopTransportMode
): DesktopMode {
  if (snap.state === 'disconnected') return 'idle';
  if (snap.state === 'blocked_permission') return 'error';
  if (snap.state === 'error') {
    return snap.errorCode === 'asleep' ? 'sleeping' : 'error';
  }
  if (snap.state === 'degraded_polling') return 'frame';
  if (snap.state === 'streaming' || snap.state === 'reconnecting' || snap.state === 'paused') {
    if (transport === 'polling') return 'frame';
    return 'ws-h264';
  }
  return 'connecting';
}

export function useDesktopStream(opts: UseDesktopStreamOpts) {
  const {
    open,
    target,
    supportsV2,
    supportsV2HEVC,
    supportsV2RemoteVideo = false,
    supportsWS,
    supportsHEVC,
    selfHostId = '',
    viewOnly = false,
    openRef,
    targetRef,
    selectedWindowIdRef,
    targetsRef,
    streamGenRef,
    statsTimerRef,
    frameTimerRef,
    frameAbortRef,
    wheelTimerRef,
    wheelAccRef,
    wsRef,
    decoderRef,
    canvasRef,
    frameRef,
    hostStatusRef,
    setTargets,
    setWindows,
    setFps,
    setRtt,
    setResLabel,
    setActivePreset,
    setBitrateKbps,
    setLiveBitrateKbps,
    setScreen,
    setHostStatus,
    setInstallCmdHint,
    onUnsupportedCap,
    onChangeTarget,
    onActiveTargetSync,
    onTakeoversChange,
  } = opts;

  const fsmRef = useRef<DesktopSessionFSM>(new DesktopSessionFSM());
  const [session, setSession] = useState<DesktopSessionSnapshot>(() => fsmRef.current.snapshot);
  const [transportMode, setTransportMode] = useState<DesktopTransportMode>('idle');
  const [hasRenderedFrame, setHasRenderedFrame] = useState(false);

  const transportModeRef = useRef<DesktopTransportMode>('idle');
  const modeRef = useRef<DesktopMode>('idle');
  const videoHandleRef = useRef<DesktopVideoWsHandle | null>(null);
  const reconnectTimerRef = useRef<number | null>(null);
  const suspendedByHiddenRef = useRef(false);
  const v2DisabledForSessionRef = useRef(false);

  const capsRef = useRef({
    supportsV2,
    supportsV2HEVC,
    supportsV2RemoteVideo,
    supportsWS,
    supportsHEVC,
    selfHostId,
    viewOnly,
  });
  capsRef.current = {
    supportsV2,
    supportsV2HEVC,
    supportsV2RemoteVideo,
    supportsWS,
    supportsHEVC,
    selfHostId,
    viewOnly,
  };

  const onUnsupportedCapRef = useRef(onUnsupportedCap);
  const onChangeTargetRef = useRef(onChangeTarget);
  const onActiveTargetSyncRef = useRef(onActiveTargetSync);
  const onTakeoversChangeRef = useRef(onTakeoversChange);
  onUnsupportedCapRef.current = onUnsupportedCap;
  onChangeTargetRef.current = onChangeTarget;
  onActiveTargetSyncRef.current = onActiveTargetSync;
  onTakeoversChangeRef.current = onTakeoversChange;

  const syncSnapshot = useCallback(
    (snap: DesktopSessionSnapshot, nextTransport?: DesktopTransportMode) => {
      if (nextTransport !== undefined) {
        transportModeRef.current = nextTransport;
        setTransportMode(nextTransport);
      }
      modeRef.current = deriveLegacyMode(snap, transportModeRef.current);
      setSession(snap);
    },
    []
  );

  const stopActiveTransports = useCallback((clearFrameBounds = false) => {
    streamGenRef.current += 1;
    if (reconnectTimerRef.current !== null) {
      window.clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
    if (statsTimerRef.current !== null) {
      window.clearInterval(statsTimerRef.current);
      statsTimerRef.current = null;
    }
    if (frameTimerRef.current !== null) {
      window.clearTimeout(frameTimerRef.current);
      frameTimerRef.current = null;
    }
    if (frameAbortRef.current) {
      try {
        frameAbortRef.current.abort();
      } catch {}
      frameAbortRef.current = null;
    }
    if (wheelTimerRef.current !== null) {
      window.clearTimeout(wheelTimerRef.current);
      wheelTimerRef.current = null;
      wheelAccRef.current = { dx: 0, dy: 0 };
    }
    if (videoHandleRef.current) {
      try {
        videoHandleRef.current.close();
      } catch {}
      videoHandleRef.current = null;
    }
    if (wsRef.current) {
      try {
        wsRef.current.onopen = null;
        wsRef.current.onclose = null;
        wsRef.current.onerror = null;
        wsRef.current.onmessage = null;
        wsRef.current.close();
      } catch {}
      wsRef.current = null;
    }
    if (decoderRef.current) {
      try {
        if (decoderRef.current.state !== 'closed') decoderRef.current.close();
      } catch {}
      decoderRef.current = null;
    }
    if (clearFrameBounds) {
      frameRef.current = null;
    }
    setLiveBitrateKbps?.(0);
  }, [setLiveBitrateKbps]);

  const stopStreams = useCallback(() => {
    stopActiveTransports(false);
  }, [stopActiveTransports]);

  const computeLadder = useCallback(async (forceDisableV2 = false): Promise<DesktopTransportTier[]> => {
    const caps = capsRef.current;
    const hasWebCodecs = typeof VideoDecoder !== 'undefined';
    const useV2 = caps.supportsV2 && !v2DisabledForSessionRef.current && !forceDisableV2;
    const isLocal = isLocalDesktopTarget(targetRef.current, {
      selfHostId: caps.selfHostId,
      targets: targetsRef.current,
    });
    const allowRemoteVideo = Boolean(caps.supportsV2RemoteVideo);
    const wantHevcProbe =
      (isLocal || (useV2 && allowRemoteVideo)) &&
      hasWebCodecs &&
      (useV2 ? caps.supportsV2HEVC : caps.supportsWS && caps.supportsHEVC);
    const clientHwHevc = wantHevcProbe ? await detectClientHwHevc() : false;
    return buildTransportLadder({
      supportsV2: useV2,
      supportsV2Hevc: caps.supportsV2HEVC,
      supportsV1Ws: caps.supportsWS,
      supportsV1Hevc: caps.supportsHEVC,
      isLocalTarget: isLocal,
      hasWebCodecs,
      clientHwHevc,
      supportsV2RemoteVideo: allowRemoteVideo,
    });
  }, []);

  const refreshTargets = useCallback(async () => {
    try {
      const d = await api<{
        targets?: DesktopTarget[];
        activeTarget?: ActiveDesktopTarget;
        takeovers?: TakeoverRequest[];
      }>('/api/desktop/targets');
      const list = d.targets || [];
      targetsRef.current = list;
      setTargets(list);
      if (d.activeTarget && onActiveTargetSyncRef.current) {
        onActiveTargetSyncRef.current(d.activeTarget);
      } else if (list.length > 0 && !list.some((tr) => tr.id === targetRef.current)) {
        onChangeTargetRef.current(list[0].id);
      }
      if (d.takeovers) onTakeoversChangeRef.current(d.takeovers);
    } catch {}
  }, []);

  const refreshWindows = useCallback(async () => {
    try {
      const d = await api<{ windows?: DesktopWindow[] }>(
        `/api/desktop/windows?target=${encodeURIComponent(targetRef.current)}`
      );
      setWindows(d.windows || []);
    } catch {
      setWindows([]);
    }
  }, []);

  const executeTransitionRef = useRef<(tr: DesktopFSMTransition) => void>(() => {});

  const startHttpFramePolling = useCallback(
    (attemptId: number) => {
      if (!openRef.current) return;
      stopActiveTransports(false);
      const gen = ++streamGenRef.current;
      setActivePreset('');
      setBitrateKbps(0);
      setLiveBitrateKbps?.(0);
      transportModeRef.current = 'polling';
      setTransportMode('polling');
      modeRef.current = deriveLegacyMode(fsmRef.current.snapshot, 'polling');

      let frameCount = 0;
      let bytesInWindow = 0;
      let hadPollFrame = false;

      statsTimerRef.current = window.setInterval(() => {
        if (gen !== streamGenRef.current || (document.hidden && !document.hasFocus())) return;
        const next = frameCount;
        frameCount = 0;
        const measuredKbps = Math.round((bytesInWindow * 8) / 1000);
        bytesInWindow = 0;
        setFps((prev) => (prev === next ? prev : next));
        setLiveBitrateKbps?.(measuredKbps);
      }, 1000);

      const drawFrame = (fr: DesktopFrame): Promise<void> =>
        new Promise((resolve, reject) => {
          if (!fr.jpegBase64) {
            resolve();
            return;
          }
          const img = new Image();
          img.onload = () => {
            if (!openRef.current || gen !== streamGenRef.current) {
              resolve();
              return;
            }
            const w = img.naturalWidth || fr.imageWidth || 1280;
            const h = img.naturalHeight || fr.imageHeight || 720;
            const canvas = canvasRef.current;
            if (canvas) {
              if (canvas.width !== w || canvas.height !== h) {
                canvas.width = w;
                canvas.height = h;
              }
              const ctx = canvas.getContext('2d');
              ctx?.drawImage(img, 0, 0, canvas.width, canvas.height);
            }
            frameRef.current = {
              ...fr,
              imageWidth: w,
              imageHeight: h,
              logicalX: fr.logicalX || 0,
              logicalY: fr.logicalY || 0,
              logicalWidth: fr.logicalWidth || 1440,
              logicalHeight: fr.logicalHeight || 900,
            };
            setResLabel(`${w}×${h}`);
            resolve();
          };
          img.onerror = () => reject(new Error('frame decode failed'));
          img.src = `data:image/jpeg;base64,${fr.jpegBase64}`;
        });

      const tick = async () => {
        if (
          !openRef.current ||
          gen !== streamGenRef.current ||
          fsmRef.current.snapshot.attemptId !== attemptId
        ) {
          return;
        }
        if (hadPollFrame && document.hidden && !document.hasFocus()) {
          frameTimerRef.current = window.setTimeout(() => void tick(), 1000);
          return;
        }

        const ctrl = new AbortController();
        frameAbortRef.current = ctrl;
        let manualTimeoutFired = false;
        let fallbackTimeoutId: number | null = null;
        let reqSignal: AbortSignal = ctrl.signal;
        if (
          typeof AbortSignal !== 'undefined' &&
          typeof AbortSignal.timeout === 'function' &&
          typeof AbortSignal.any === 'function'
        ) {
          reqSignal = AbortSignal.any([ctrl.signal, AbortSignal.timeout(FRAME_POLL_TIMEOUT_MS)]);
        } else {
          fallbackTimeoutId = window.setTimeout(() => {
            manualTimeoutFired = true;
            ctrl.abort();
          }, FRAME_POLL_TIMEOUT_MS);
        }

        const t0 = performance.now();
        let failed = false;
        try {
          const viewOnlyQs = capsRef.current.viewOnly ? '&viewOnly=1' : '';
          const qs = `target=${encodeURIComponent(targetRef.current)}&windowId=${encodeURIComponent(
            selectedWindowIdRef.current
          )}&maxDim=1280&quality=72${viewOnlyQs}`;
          const fr = await api<DesktopFrame>(`/api/desktop/frame?${qs}`, {
            signal: reqSignal,
          });
          if (fallbackTimeoutId !== null) window.clearTimeout(fallbackTimeoutId);
          if (
            !openRef.current ||
            gen !== streamGenRef.current ||
            fsmRef.current.snapshot.attemptId !== attemptId
          ) {
            return;
          }
          await drawFrame(fr);
          if (
            !openRef.current ||
            gen !== streamGenRef.current ||
            fsmRef.current.snapshot.attemptId !== attemptId
          ) {
            return;
          }
          frameCount += 1;
          if (fr.jpegBase64) {
            bytesInWindow += Math.floor((fr.jpegBase64.length * 3) / 4);
          }
          hadPollFrame = true;
          setHasRenderedFrame(true);
          setRtt(Math.round(performance.now() - t0));
          const tr = fsmRef.current.dispatch({
            type: 'frame_rendered',
            attemptId,
            nowMs: Date.now(),
            codec: 'jpeg',
          });
          executeTransitionRef.current(tr);
        } catch (err) {
          if (fallbackTimeoutId !== null) window.clearTimeout(fallbackTimeoutId);
          if (
            !openRef.current ||
            gen !== streamGenRef.current ||
            fsmRef.current.snapshot.attemptId !== attemptId
          ) {
            return;
          }
          if (ctrl.signal.aborted && !manualTimeoutFired) {
            return;
          }
          failed = true;
          const isTimeout =
            manualTimeoutFired ||
            (err instanceof DOMException && err.name === 'TimeoutError') ||
            (err instanceof Error && err.name === 'TimeoutError');
          const code =
            err instanceof APIError && err.code
              ? err.code
              : isTimeout
                ? 'stream_timeout'
                : 'stream_timeout';
          const message = err instanceof Error ? err.message : '';
          const tr = fsmRef.current.dispatch({
            type: 'poll_error',
            attemptId,
            code,
            error: message,
          });
          executeTransitionRef.current(tr);
          if (tr.snapshot.state !== 'degraded_polling') {
            return;
          }
        } finally {
          if (frameAbortRef.current === ctrl) frameAbortRef.current = null;
        }
        if (
          !openRef.current ||
          gen !== streamGenRef.current ||
          fsmRef.current.snapshot.attemptId !== attemptId
        ) {
          return;
        }
        const elapsed = performance.now() - t0;
        const delay = failed ? 1200 : Math.max(120, Math.round(350 - elapsed));
        frameTimerRef.current = window.setTimeout(() => void tick(), delay);
      };

      void tick();
    },
    [stopActiveTransports]
  );

  const launchTierAttempt = useCallback(
    (attemptId: number, tier: DesktopTransportTier) => {
      if (!openRef.current || document.hidden) return;
      if (fsmRef.current.snapshot.attemptId !== attemptId) return;

      if (tier === 'degraded_polling') {
        startHttpFramePolling(attemptId);
        return;
      }

      stopActiveTransports(false);

      if (tier === 'v2-hevc' || tier === 'v2-h264' || tier === 'v2-jpeg') {
        const codec = tier === 'v2-hevc' ? 'hevc' : tier === 'v2-h264' ? 'h264' : 'jpeg';
        transportModeRef.current = 'v2-ws';
        setTransportMode('v2-ws');
        modeRef.current = deriveLegacyMode(fsmRef.current.snapshot, 'v2-ws');

        videoHandleRef.current = connectDesktopV2VideoWs({
          attemptId,
          target: targetRef.current,
          codec,
          preset: 'auto',
          viewOnly: capsRef.current.viewOnly,
          canvasRef,
          frameRef,
          wsRef,
          decoderRef,
          setFps,
          setRtt,
          setResLabel,
          setActivePreset,
          setBitrateKbps,
          setLiveBitrateKbps,
          onOpen: (aid) => {
            const tr = fsmRef.current.dispatch({ type: 'ws_open', attemptId: aid });
            executeTransitionRef.current(tr);
          },
          onFrameRendered: (aid, renderedCodec, streamEpoch) => {
            setHasRenderedFrame(true);
            const tr = fsmRef.current.dispatch({
              type: 'frame_rendered',
              attemptId: aid,
              nowMs: Date.now(),
              codec: renderedCodec,
              streamEpoch,
            });
            executeTransitionRef.current(tr);
          },
          onConnectTimeout: (aid) => {
            const tr = fsmRef.current.dispatch({ type: 'connect_timeout', attemptId: aid });
            executeTransitionRef.current(tr);
          },
          onFirstFrameTimeout: (aid) => {
            const tr = fsmRef.current.dispatch({ type: 'first_frame_timeout', attemptId: aid });
            executeTransitionRef.current(tr);
          },
          onPongTimeout: (aid) => {
            const tr = fsmRef.current.dispatch({ type: 'pong_timeout', attemptId: aid });
            executeTransitionRef.current(tr);
          },
          onDecoderFailed: (aid, error) => {
            const tr = fsmRef.current.dispatch({
              type: 'decoder_failed',
              attemptId: aid,
              error,
            });
            executeTransitionRef.current(tr);
            return tr.effect === 'request_keyframe' ? 'request_keyframe' : 'handled';
          },
          onError: (aid, code, error, retryable) => {
            if (code === 'capability_unsupported' || !capsRef.current.supportsV2) {
              if (code === 'capability_unsupported') {
                v2DisabledForSessionRef.current = true;
                onUnsupportedCapRef.current?.('desktop.v2');
              }
              void computeLadder(true).then((v1Tiers) => {
                if (!openRef.current || fsmRef.current.snapshot.attemptId !== aid) return;
                const tr = fsmRef.current.dispatch({ type: 'open', tiers: v1Tiers });
                executeTransitionRef.current(tr);
              });
              return;
            }
            const tr = fsmRef.current.dispatch({
              type: 'ws_error',
              attemptId: aid,
              code,
              error,
              retryable,
            });
            executeTransitionRef.current(tr);
          },
          onTargetState: (aid, state, code, error) => {
            if (fsmRef.current.snapshot.attemptId !== aid) return;
            const tr = fsmRef.current.dispatch({
              type: 'target_state',
              state,
              code,
              error,
            });
            executeTransitionRef.current(tr);
          },
          onUnsupportedCap: (cap) => {
            if (cap === 'desktop.v2') {
              v2DisabledForSessionRef.current = true;
            }
            onUnsupportedCapRef.current?.(cap);
          },
        });
        return;
      }

      const v1Codec = tier === 'v1-hevc' ? 'hevc' : 'h264';
      transportModeRef.current = 'v1-ws';
      setTransportMode('v1-ws');
      modeRef.current = deriveLegacyMode(fsmRef.current.snapshot, 'v1-ws');

      videoHandleRef.current = connectDesktopV1VideoWs({
        attemptId,
        target: targetRef.current,
        codec: v1Codec,
        viewOnly: capsRef.current.viewOnly,
        canvasRef,
        frameRef,
        wsRef,
        decoderRef,
        setFps,
        setResLabel,
        setActivePreset,
        setBitrateKbps,
        setLiveBitrateKbps,
        onOpen: (aid) => {
          const tr = fsmRef.current.dispatch({ type: 'ws_open', attemptId: aid });
          executeTransitionRef.current(tr);
        },
        onFrameRendered: (aid, renderedCodec) => {
          setHasRenderedFrame(true);
          const tr = fsmRef.current.dispatch({
            type: 'frame_rendered',
            attemptId: aid,
            nowMs: Date.now(),
            codec: renderedCodec,
          });
          executeTransitionRef.current(tr);
        },
        onConnectTimeout: (aid) => {
          const tr = fsmRef.current.dispatch({ type: 'connect_timeout', attemptId: aid });
          executeTransitionRef.current(tr);
        },
        onFirstFrameTimeout: (aid) => {
          const tr = fsmRef.current.dispatch({ type: 'first_frame_timeout', attemptId: aid });
          executeTransitionRef.current(tr);
        },
        onDecoderFailed: (aid, error) => {
          const tr = fsmRef.current.dispatch({
            type: 'decoder_failed',
            attemptId: aid,
            error,
          });
          executeTransitionRef.current(tr);
          return tr.effect === 'request_keyframe' ? 'request_keyframe' : 'handled';
        },
        onError: (aid, code, error, retryable) => {
          const tr = fsmRef.current.dispatch({
            type: 'ws_error',
            attemptId: aid,
            code,
            error,
            retryable,
          });
          executeTransitionRef.current(tr);
        },
        onTargetState: (aid, state, code, error) => {
          if (fsmRef.current.snapshot.attemptId !== aid) return;
          const tr = fsmRef.current.dispatch({
            type: 'target_state',
            state,
            code,
            error,
          });
          executeTransitionRef.current(tr);
        },
        onUnsupportedCap: (cap) => onUnsupportedCapRef.current?.(cap),
      });
    },
    [computeLadder, startHttpFramePolling, stopActiveTransports]
  );

  executeTransitionRef.current = (tr: DesktopFSMTransition) => {
    syncSnapshot(tr.snapshot);
    switch (tr.effect) {
      case 'stop_streams':
        stopActiveTransports(false);
        setFps(0);
        break;
      case 'start_attempt':
        launchTierAttempt(tr.snapshot.attemptId, tr.snapshot.tier);
        break;
      case 'schedule_reconnect': {
        stopActiveTransports(false);
        setFps(0);
        const aid = tr.snapshot.attemptId;
        const tier = tr.snapshot.tier;
        const delay = tr.reconnectDelayMs ?? 1000;
        reconnectTimerRef.current = window.setTimeout(() => {
          reconnectTimerRef.current = null;
          if (!openRef.current || document.hidden) return;
          if (fsmRef.current.snapshot.attemptId !== aid) return;
          launchTierAttempt(aid, tier);
        }, delay);
        break;
      }
      case 'none':
      case 'start_first_frame_watchdog':
      case 'request_keyframe':
        break;
    }
  };

  const fetchHostStateBackground = useCallback(async (runTarget: string) => {
    try {
      const st = await api<{
        status?: DesktopHostStatus;
        screen?: ScreenState;
        takeovers?: TakeoverRequest[];
      }>(`/api/desktop/state?target=${encodeURIComponent(runTarget)}`);
      if (!openRef.current || targetRef.current !== runTarget) return;
      hostStatusRef.current = st.status || null;
      setHostStatus(st.status || null);
      setInstallCmdHint(st.status?.installCommand || '');
      if (st.screen) {
        setScreen(st.screen);
      }
      if (st.takeovers) onTakeoversChangeRef.current(st.takeovers);
      if (st.status?.screenRecording === 'denied') {
        const tr = fsmRef.current.dispatch({
          type: 'permission_denied',
          code: 'screen_recording_denied',
        });
        executeTransitionRef.current(tr);
      } else if (st.status && st.status.supported === false && st.status.installable) {
        const tr = fsmRef.current.dispatch({
          type: 'ws_error',
          attemptId: fsmRef.current.snapshot.attemptId,
          code: 'missing_deps',
          error: (st.status.missingDeps || []).join(', ') || 'Xvfb, openbox',
          retryable: false,
        });
        executeTransitionRef.current(tr);
      } else if (
        st.status?.virtual &&
        (st.status.powerState === 'frozen' || st.status.powerState === 'stopped')
      ) {
        const tr = fsmRef.current.dispatch({
          type: 'target_state',
          state: st.status.powerState,
          code: 'asleep',
        });
        executeTransitionRef.current(tr);
      }
    } catch (err) {
      if (!openRef.current || targetRef.current !== runTarget) return;
      if (isUnsupportedCapabilityError(err)) return;
    }
  }, []);

  const startStream = useCallback(async () => {
    stopActiveTransports(false);
    if (!openRef.current) return;
    if (document.hidden) {
      suspendedByHiddenRef.current = true;
      setFps(0);
      const tr = fsmRef.current.dispatch({ type: 'pause' });
      syncSnapshot(tr.snapshot);
      return;
    }
    suspendedByHiddenRef.current = false;
    const runTarget = targetRef.current;

    void refreshTargets();
    void refreshWindows();
    void fetchHostStateBackground(runTarget);

    const tiers = await computeLadder(false);
    if (!openRef.current || targetRef.current !== runTarget || document.hidden) return;

    const tr = fsmRef.current.dispatch({ type: 'open', tiers });
    executeTransitionRef.current(tr);
  }, [
    computeLadder,
    fetchHostStateBackground,
    refreshTargets,
    refreshWindows,
    stopActiveTransports,
    syncSnapshot,
  ]);

  const manualRetry = useCallback(async () => {
    if (!openRef.current) return;
    const tiers = await computeLadder(false);
    if (!openRef.current) return;
    void fetchHostStateBackground(targetRef.current);
    const tr = fsmRef.current.dispatch({ type: 'manual_retry', tiers });
    executeTransitionRef.current(tr);
  }, [computeLadder, fetchHostStateBackground]);

  const switchToCompatMode = useCallback(() => {
    if (!openRef.current) return;
    const tr = fsmRef.current.dispatch({ type: 'switch_compat' });
    executeTransitionRef.current(tr);
  }, []);

  const pauseStream = useCallback(() => {
    videoHandleRef.current?.sendPause();
    const tr = fsmRef.current.dispatch({ type: 'pause' });
    executeTransitionRef.current(tr);
  }, []);

  const resumeStream = useCallback(() => {
    if (!openRef.current) return;
    const tr = fsmRef.current.dispatch({ type: 'resume' });
    if (tr.changed) {
      executeTransitionRef.current(tr);
    } else {
      void manualRetry();
    }
  }, [manualRetry]);

  const markSleeping = useCallback(() => {
    const tr = fsmRef.current.dispatch({
      type: 'target_state',
      state: 'frozen',
      code: 'asleep',
    });
    executeTransitionRef.current(tr);
  }, []);

  const notifyTargetState = useCallback((state: string, code?: string, error?: string) => {
    if (!openRef.current) return;
    const clean = state.trim().toLowerCase();
    const curSnap = fsmRef.current.snapshot;
    diagLogger.log(
      clean === 'live' ? 'info' : 'warn',
      'desktop',
      'control target_state',
      {
        target: targetRef.current,
        state: clean,
        code: code || '',
        fsmState: curSnap.state,
        error: error || '',
      },
    );
    if (clean === 'offline' && curSnap.state === 'streaming') {
      return;
    }
    if (clean === 'live' && curSnap.state === 'error' && curSnap.errorCode === 'target_offline') {
      void manualRetry();
      return;
    }
    const tr = fsmRef.current.dispatch({
      type: 'target_state',
      state,
      code,
      error,
    });
    if (tr.changed) {
      executeTransitionRef.current(tr);
    }
  }, [manualRetry]);

  const notifyScreenRecordingDenied = useCallback((error?: string) => {
    if (!openRef.current) return;
    const tr = fsmRef.current.dispatch({
      type: 'permission_denied',
      code: 'screen_recording_denied',
      error,
    });
    if (tr.changed) {
      executeTransitionRef.current(tr);
    }
  }, []);

  useEffect(() => {
    if (!open) {
      suspendedByHiddenRef.current = false;
      setHasRenderedFrame(false);
      stopActiveTransports(true);
      const tr = fsmRef.current.dispatch({ type: 'close' });
      syncSnapshot(tr.snapshot, 'idle');
      setFps(0);
      setRtt(0);
      return;
    }
    setHasRenderedFrame(false);
    setFps(0);
    setRtt(0);
    setActivePreset('');
    setBitrateKbps(0);
    if (document.hidden) {
      suspendedByHiddenRef.current = true;
      return;
    }
    void startStream();
    return () => {
      stopActiveTransports(false);
    };
  }, [open, target, viewOnly]);

  useEffect(() => {
    if (!open) {
      suspendedByHiddenRef.current = false;
      return;
    }
    const onVisibility = () => {
      if (!openRef.current) return;
      if (document.hidden) {
        const st = fsmRef.current.snapshot.state;
        if (
          st === 'connecting' ||
          st === 'waiting_first_frame' ||
          st === 'streaming' ||
          st === 'reconnecting' ||
          st === 'degraded_polling'
        ) {
          suspendedByHiddenRef.current = true;
          videoHandleRef.current?.sendPause();
          const tr = fsmRef.current.dispatch({ type: 'pause' });
          executeTransitionRef.current(tr);
        }
      } else {
        const wasSuspended = suspendedByHiddenRef.current;
        suspendedByHiddenRef.current = false;
        if (fsmRef.current.snapshot.state === 'paused') {
          const tr = fsmRef.current.dispatch({ type: 'resume' });
          executeTransitionRef.current(tr);
        } else if (wasSuspended && fsmRef.current.snapshot.state === 'disconnected') {
          void startStream();
        }
      }
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => document.removeEventListener('visibilitychange', onVisibility);
  }, [open]);

  const mode = deriveLegacyMode(session, transportMode);

  return {
    session,
    transportMode,
    hasRenderedFrame,
    mode,
    modeRef,
    stopStreams,
    refreshTargets,
    refreshWindows,
    startStream,
    manualRetry,
    switchToCompatMode,
    pauseStream,
    resumeStream,
    markSleeping,
    notifyTargetState,
    notifyScreenRecordingDenied,
  };
}
