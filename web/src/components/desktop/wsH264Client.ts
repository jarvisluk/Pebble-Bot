import type React from 'react';
import type { DesktopFrame } from '../../types';
import { withProtocolQuery } from '../../lib/api';
import { diagLogger } from '../../lib/diagnosticsLogger';
import { decodeBase64Bytes } from '../../lib/terminalWriteBatcher';
import {
  DESKTOP_V2_HEADER_SIZE,
  DesktopV2Flag,
  DesktopV2MsgType,
  FIRST_FRAME_WATCHDOG_MS,
  PING_INTERVAL_MS,
  PONG_TIMEOUT_MS,
  WS_CONNECT_TIMEOUT_MS,
  codecByteToName,
  createV2FrameHeader,
  isLocalDesktopTarget,
  parseDesktopV2FrameHot,
  type DesktopActiveCodec,
  type LocalTargetContext,
  type V2FrameHeader,
} from './desktopV2Protocol';
import {
  DesktopCanvasWorkerRegistry,
  extractAvcCodecFromAnnexB,
  type DesktopCanvasWorkerHost,
  type DesktopFrameMetricsPayload,
  type DesktopWorkerToMainMessage,
} from './desktopVideoWorkerProtocol';
import {
  DesktopWorkerPacketScratch,
  V2WebCodecsDecoder,
  encodeQoSFeedback,
  parseVideoErrorFast,
} from './desktopVideoClientCore';
import { DesktopPingRttTracker, parsePongFieldsFast } from './desktopVideoWorkerCore';
import { classifyDesktopV2SocketClose, parseDesktopV2ServerTextError } from './desktopV2WireCore';

export { extractAvcCodecFromAnnexB };

const canvas2dCtxCache = new WeakMap<HTMLCanvasElement, CanvasRenderingContext2D | null>();
function get2dCtx(canvas: HTMLCanvasElement): CanvasRenderingContext2D | null {
  if (!canvas2dCtxCache.has(canvas)) {
    const ctx =
      canvas.getContext('2d', { alpha: false, desynchronized: true }) ||
      canvas.getContext('2d', { alpha: false }) ||
      canvas.getContext('2d');
    canvas2dCtxCache.set(canvas, ctx);
  }
  return canvas2dCtxCache.get(canvas) ?? null;
}

export type DesktopMode = 'idle' | 'connecting' | 'ws-h264' | 'frame' | 'error' | 'sleeping';

function generateDesktopTraceId(): string {
  const bytes = new Uint8Array(4);
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < 4; i++) bytes[i] = Math.floor(Math.random() * 256);
  }
  let hex = '';
  for (let i = 0; i < 4; i++) hex += bytes[i].toString(16).padStart(2, '0');
  return `ds_${hex}`;
}

export function isLocalTarget(tgt: string, ctx?: LocalTargetContext): boolean {
  return isLocalDesktopTarget(tgt, ctx);
}

let cachedClientHwHevc: boolean | null = null;
let cachedV1HevcCodecStr: string | null = null;
let pendingClientHwHevc: Promise<boolean> | null = null;
const cachedDecoderAccelByCodec = new Map<string, HardwareAcceleration>();

const desktopCanvasWorkerRegistry = new DesktopCanvasWorkerRegistry(
  () => new Worker(new URL('./desktopVideoWorker.ts', import.meta.url), { type: 'module' })
);

export function releaseDesktopCanvasWorker(canvas: HTMLCanvasElement | null): void {
  desktopCanvasWorkerRegistry.release(canvas);
}

export function drawJpegBase64ToDesktopCanvas(
  canvas: HTMLCanvasElement | null,
  jpegBase64: string,
  fallbackW: number,
  fallbackH: number
): Promise<{ width: number; height: number }> {
  if (!jpegBase64) {
    return Promise.resolve({ width: fallbackW || 1280, height: fallbackH || 720 });
  }
  const existingHost = desktopCanvasWorkerRegistry.getExisting(canvas);
  if (canvas && existingHost && existingHost.transferred && existingHost.state === 'ready') {
    const bytes = decodeBase64Bytes(jpegBase64);
    const buf = bytes.buffer as ArrayBuffer;
    return existingHost.drawJpegBuffer(buf).then((res) => ({
      width: res.width || fallbackW || 1280,
      height: res.height || fallbackH || 720,
    }));
  }
  if (canvas) {
    desktopCanvasWorkerRegistry.markMainThreadOnly(canvas);
  }
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => {
      const w = img.naturalWidth || fallbackW || 1280;
      const h = img.naturalHeight || fallbackH || 720;
      if (canvas) {
        if (canvas.width !== w || canvas.height !== h) {
          canvas.width = w;
          canvas.height = h;
        }
        const ctx = get2dCtx(canvas);
        ctx?.drawImage(img, 0, 0, canvas.width, canvas.height);
      }
      resolve({ width: w, height: h });
    };
    img.onerror = () => reject(new Error('frame decode failed'));
    img.src = `data:image/jpeg;base64,${jpegBase64}`;
  });
}

export function getCachedClientHwHevc(): boolean | null {
  return cachedClientHwHevc;
}

export async function detectClientHwHevc(): Promise<boolean> {
  if (cachedClientHwHevc !== null) return cachedClientHwHevc;
  if (pendingClientHwHevc) return pendingClientHwHevc;
  if (typeof VideoDecoder === 'undefined') {
    cachedClientHwHevc = false;
    return false;
  }
  pendingClientHwHevc = (async () => {
    const candidates = ['hvc1.1.6.L120.90', 'hev1.1.6.L120.90', 'hvc1.1.6.L150.90'];
    const results = await Promise.all(
      candidates.map(async (codec) => {
        try {
          const sup = await VideoDecoder.isConfigSupported({
            codec,
            hardwareAcceleration: 'prefer-hardware',
            optimizeForLatency: true,
          });
          return sup?.supported ? codec : null;
        } catch {
          return null;
        }
      })
    );
    const matched = results.find((c): c is string => c !== null);
    if (matched) {
      cachedClientHwHevc = true;
      cachedV1HevcCodecStr = matched;
      cachedDecoderAccelByCodec.set(matched, 'prefer-hardware');
      return true;
    }
    cachedClientHwHevc = false;
    return false;
  })().finally(() => {
    pendingClientHwHevc = null;
  });
  return pendingClientHwHevc;
}

if (typeof window !== 'undefined' && typeof VideoDecoder !== 'undefined') {
  void detectClientHwHevc();
}

export interface DesktopVideoWsHandle {
  ws: WebSocket;
  close: () => void;
  requestKeyframe: () => void;
  sendPause: () => void;
  sendResume: () => void;
}

export interface DesktopV2VideoWsOpts {
  attemptId: number;
  target: string;
  codec: 'hevc' | 'h264' | 'jpeg';
  preset?: string;
  targetFps?: number;
  viewOnly?: boolean;
  canvasRef: React.RefObject<HTMLCanvasElement | null>;
  frameRef: React.MutableRefObject<DesktopFrame | null>;
  wsRef: React.MutableRefObject<WebSocket | null>;
  decoderRef: React.MutableRefObject<VideoDecoder | null>;
  setFps: React.Dispatch<React.SetStateAction<number>>;
  setRtt: (v: number) => void;
  setResLabel: (s: string) => void;
  setActivePreset: (s: string) => void;
  setBitrateKbps: (v: number) => void;
  setLiveBitrateKbps?: (v: number) => void;
  onOpen: (attemptId: number) => void;
  onFrameRendered: (
    attemptId: number,
    codec: DesktopActiveCodec,
    streamEpoch: number
  ) => void;
  onConnectTimeout: (attemptId: number) => void;
  onFirstFrameTimeout: (attemptId: number) => void;
  onPongTimeout: (attemptId: number) => void;
  onDecoderFailed: (attemptId: number, error: string) => 'request_keyframe' | 'handled';
  onError: (
    attemptId: number,
    code: string,
    error: string,
    retryable: boolean
  ) => void;
  onTargetState: (
    attemptId: number,
    state: string,
    code?: string,
    error?: string
  ) => void;
  onUnsupportedCap?: (cap: string) => void;
}

interface PendingBufferedFrame {
  header: V2FrameHeader;
  payload: Uint8Array;
}

export function connectDesktopV2VideoWs(opts: DesktopV2VideoWsOpts): DesktopVideoWsHandle {
  const {
    attemptId,
    target,
    codec,
    preset = 'auto',
    targetFps = 0,
    viewOnly = false,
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
    onOpen,
    onFrameRendered,
    onConnectTimeout,
    onFirstFrameTimeout,
    onPongTimeout,
    onDecoderFailed,
    onError,
    onTargetState,
    onUnsupportedCap,
  } = opts;

  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  const viewOnlyQs = viewOnly ? '&viewOnly=1' : '';
  const dpr = Math.max(1, Math.min(3, window.devicePixelRatio || 1));
  const vpW = Math.round((window.innerWidth || 0) * dpr);
  const vpH = Math.round((window.innerHeight || 0) * dpr);
  const maxDimQs =
    vpW > 0 && vpH > 0
      ? `&maxW=${Math.max(640, Math.min(3840, vpW))}&maxH=${Math.max(360, Math.min(2160, vpH))}`
      : '';
  const fpsQs =
    targetFps > 0 ? `&fps=${Math.max(5, Math.min(120, Math.round(targetFps)))}` : '';
  const traceId = generateDesktopTraceId();
  const wsURL = withProtocolQuery(
    `${proto}//${window.location.host}/api/desktop/v2/video/ws?target=${encodeURIComponent(target)}&codec=${encodeURIComponent(codec)}&preset=${encodeURIComponent(preset)}${fpsQs}${maxDimQs}${viewOnlyQs}&trace_id=${encodeURIComponent(traceId)}`
  );
  const ws = new WebSocket(wsURL);
  ws.binaryType = 'arraybuffer';
  wsRef.current = ws;

  let disposed = false;
  let failureLatched = false;
  let opened = false;
  let hadFrame = false;
  let activeEpoch = 0;
  let epochHasFrame = false;
  let lastRawCodecConfig: { header: V2FrameHeader; payload: Uint8Array } | null = null;
  const reusableV2Header: V2FrameHeader = createV2FrameHeader();
  const packetScratch = new DesktopWorkerPacketScratch();
  let v2Decoder: V2WebCodecsDecoder | null = null;
  let configuring = false;
  let configGen = 0;
  let pendingFrames: PendingBufferedFrame[] = [];
  let activeFrameCount = 0;
  let totalActiveFrames = 0;
  let bytesInWindow = 0;
  let droppedFramesWindow = 0;
  let totalDroppedFrames = 0;
  let stallCount = 0;
  let closeReason = 'closed';
  let closeLogged = false;
  let decodeMsSum = 0;
  let decodeMsCount = 0;
  let lastRttMs = 0;
  let lastPongAt = Date.now();
  let lastFrameCodec: DesktopActiveCodec = codec;
  let workerQueueDepth = 0;
  const attemptStartedAt = performance.now();
  let firstFramePerfLogged = false;
  let activeTransport = '';
  let activePresetLabel = preset || 'auto';
  let lastActiveDecodeAt = 0;
  let lastDecodeStallLogAt = 0;
  let jpegBusy = false;
  let pendingJpeg: { buf: Uint8Array<ArrayBuffer>; header: V2FrameHeader } | null = null;
  let lastResLabel = '';

  const canvasEl = canvasRef.current;
  let workerHost: DesktopCanvasWorkerHost | null = desktopCanvasWorkerRegistry.acquire(canvasEl);
  let decodePath: 'probing' | 'worker' | 'main' = workerHost ? 'probing' : 'main';
  let workerSessionId = 0;
  let preInitPackets: ArrayBuffer[] = [];

  let connectTimer: number | null = null;
  let firstFrameTimer: number | null = null;
  let pingTimer: number | null = null;
  let statsTimer: number | null = null;

  const reportFirstFramePerf = (renderedCodec: DesktopActiveCodec) => {
    if (firstFramePerfLogged) return;
    firstFramePerfLogged = true;
    const ms = Math.max(0, Math.round(performance.now() - attemptStartedAt));
    lastActiveDecodeAt = performance.now();
    diagLogger.log(ms >= 1500 ? 'warn' : 'info', 'perf', `video_first_frame (${ms}ms)`, {
      traceId,
      firstFrameMs: String(ms),
      codec: renderedCodec,
      preset: activePresetLabel,
      transport: activeTransport,
      hwDecode: renderedCodec === 'jpeg' ? 'false' : 'true',
      decodePath,
      v2: 'true',
      target,
    });
  };

  const clearTimer = (id: number | null) => {
    if (id !== null) window.clearTimeout(id);
  };
  const clearAllTimers = () => {
    clearTimer(connectTimer);
    connectTimer = null;
    clearTimer(firstFrameTimer);
    firstFrameTimer = null;
    if (pingTimer !== null) {
      window.clearInterval(pingTimer);
      pingTimer = null;
    }
    if (statsTimer !== null) {
      window.clearInterval(statsTimer);
      statsTimer = null;
    }
  };
  const closeDecoder = () => {
    const dec = v2Decoder;
    v2Decoder = null;
    if (dec) {
      const underlying = dec.getDecoder();
      if (decoderRef.current === underlying) {
        decoderRef.current = null;
      }
      dec.close();
    } else {
      decoderRef.current = null;
    }
  };
  const dispose = () => {
    if (disposed) return;
    disposed = true;
    if (!closeLogged && (opened || hadFrame || failureLatched)) {
      closeLogged = true;
      const durationMs = Math.max(0, Math.round(performance.now() - attemptStartedAt));
      diagLogger.log(closeReason === 'closed' ? 'info' : 'warn', 'perf', `desktop_session_close ${closeReason} (${durationMs}ms)`, {
        side: 'client',
        traceId,
        durationMs: String(durationMs),
        reason: closeReason,
        codec: lastFrameCodec,
        activeFrames: String(totalActiveFrames),
        dropped: String(totalDroppedFrames),
        stalls: String(stallCount),
      });
    }
    configGen += 1;
    clearAllTimers();
    pendingFrames = [];
    pendingJpeg = null;
    preInitPackets = [];
    if (workerHost && workerSessionId > 0) {
      workerHost.stopSession(workerSessionId);
      workerSessionId = 0;
    }
    closeDecoder();
    try {
      ws.onopen = null;
      ws.onmessage = null;
      ws.onerror = null;
      ws.onclose = null;
      if (ws.readyState === WebSocket.CONNECTING || ws.readyState === WebSocket.OPEN) {
        ws.close();
      }
    } catch {}
    if (wsRef.current === ws) {
      wsRef.current = null;
    }
  };

  const latchAndCall = (fn: () => void, reason?: string) => {
    if (disposed || failureLatched) return;
    failureLatched = true;
    if (reason) closeReason = reason;
    dispose();
    fn();
  };
  const isRemoteTarget = !isLocalDesktopTarget(target);
  const effectiveFirstFrameWatchdogMs = isRemoteTarget
    ? Math.max(FIRST_FRAME_WATCHDOG_MS, codec === 'jpeg' ? 8_000 : 6_000)
    : FIRST_FRAME_WATCHDOG_MS;
  const armFirstFrameWatchdog = () => {
    clearTimer(firstFrameTimer);
    firstFrameTimer = window.setTimeout(() => {
      firstFrameTimer = null;
      if (!disposed && !failureLatched && (!hadFrame || !epochHasFrame)) {
        latchAndCall(() => onFirstFrameTimeout(attemptId), 'first_frame_timeout');
      }
    }, effectiveFirstFrameWatchdogMs);
  };
  const sendRaw = (payload: string) => {
    if (disposed || ws.readyState !== WebSocket.OPEN) return;
    try {
      ws.send(payload);
    } catch {}
  };
  let lastKeyframeRequestAt = 0;
  const requestKeyframe = () => {
    lastKeyframeRequestAt = performance.now();
    v2Decoder?.markNeedKeyframe();
    if (decodePath === 'worker' && workerHost && workerSessionId > 0) {
      workerHost.post({ type: 'mark_need_keyframe', sessionId: workerSessionId });
    }
    sendRaw('{"type":"keyframe"}');
  };
  const requestKeyframeThrottled = () => {
    const now = performance.now();
    if (lastKeyframeRequestAt > 0 && now - lastKeyframeRequestAt < 1500) return;
    requestKeyframe();
  };

  const updateFrameMetrics = (h: DesktopFrameMetricsPayload) => {
    const prev = frameRef.current;
    const w = h.width || prev?.imageWidth || 0;
    const hPx = h.height || prev?.imageHeight || 0;
    const nextW = w || 1280;
    const nextH = hPx || 720;
    const nextLX = h.logicalW > 0 ? h.logicalX : (prev?.logicalX ?? 0);
    const nextLY = h.logicalH > 0 ? h.logicalY : (prev?.logicalY ?? 0);
    const nextLW = h.logicalW > 0 ? h.logicalW : (prev?.logicalWidth || w || 1440);
    const nextLH = h.logicalH > 0 ? h.logicalH : (prev?.logicalHeight || hPx || 900);
    if (
      !prev ||
      prev.imageWidth !== nextW ||
      prev.imageHeight !== nextH ||
      prev.logicalX !== nextLX ||
      prev.logicalY !== nextLY ||
      prev.logicalWidth !== nextLW ||
      prev.logicalHeight !== nextLH
    ) {
      frameRef.current = {
        jpegBase64: '',
        imageWidth: nextW,
        imageHeight: nextH,
        logicalX: nextLX,
        logicalY: nextLY,
        logicalWidth: nextLW,
        logicalHeight: nextLH,
      };
    }
    if (w > 0 && hPx > 0) {
      const nextLabel = `${w}×${hPx}`;
      if (nextLabel !== lastResLabel) {
        lastResLabel = nextLabel;
        setResLabel(nextLabel);
      }
    }
  };

  const handleDecodeFailure = (errMsg: string) => {
    if (disposed || failureLatched) return;
    closeDecoder();
    if (!hadFrame) {
      latchAndCall(() => onDecoderFailed(attemptId, errMsg));
      return;
    }
    const action = onDecoderFailed(attemptId, errMsg);
    if (action === 'request_keyframe' && !disposed && !failureLatched) {
      if (decodePath === 'worker' && workerHost && workerSessionId > 0) {
        workerHost.post({ type: 'reconfigure_v2', sessionId: workerSessionId });
      } else if (lastRawCodecConfig) {
        void configureFromCodecConfig(lastRawCodecConfig.header, lastRawCodecConfig.payload);
      }
      requestKeyframe();
    } else if (!disposed && !failureLatched) {
      failureLatched = true;
      dispose();
    }
  };

  const ensureV2Decoder = (): V2WebCodecsDecoder => {
    if (v2Decoder) return v2Decoder;
    v2Decoder = new V2WebCodecsDecoder({
      onFrame: (vf, meta) => {
        if (disposed || failureLatched) {
          vf.close();
          return;
        }
        if (meta.decodeMs >= 0) {
          decodeMsSum += meta.decodeMs;
          decodeMsCount += 1;
        }
        const canvas = canvasRef.current;
        if (canvas) {
          const dw = vf.displayWidth || lastRawCodecConfig?.header.width || 0;
          const dh = vf.displayHeight || lastRawCodecConfig?.header.height || 0;
          if (dw > 0 && dh > 0 && (canvas.width !== dw || canvas.height !== dh)) {
            canvas.width = dw;
            canvas.height = dh;
          }
          const ctx = get2dCtx(canvas);
          ctx?.drawImage(vf, 0, 0, canvas.width, canvas.height);
        }
        vf.close();
        if (!meta.isIdle) {
          const nowActive = performance.now();
          if (hadFrame && lastActiveDecodeAt > 0 && nowActive - lastActiveDecodeAt > 250) {
            stallCount += 1;
          }
          lastActiveDecodeAt = nowActive;
          activeFrameCount += 1;
          totalActiveFrames += 1;
        }
        hadFrame = true;
        epochHasFrame = true;
        clearTimer(firstFrameTimer);
        firstFrameTimer = null;
        const renderedCodec = meta.codec || lastFrameCodec;
        reportFirstFramePerf(renderedCodec);
        onFrameRendered(attemptId, renderedCodec, meta.streamEpoch || activeEpoch);
      },
      onError: (reason) => {
        handleDecodeFailure(reason);
      },
      onKeyframeNeeded: () => {
        droppedFramesWindow += 1;
        totalDroppedFrames += 1;
        requestKeyframe();
      },
    });
    return v2Decoder;
  };

  const configureFromCodecConfig = async (header: V2FrameHeader, payload: Uint8Array) => {
    if (disposed || failureLatched) return;
    if (typeof VideoDecoder === 'undefined') {
      latchAndCall(() => onDecoderFailed(attemptId, 'WebCodecs VideoDecoder unavailable'));
      return;
    }
    const myGen = ++configGen;
    configuring = true;
    const dec = ensureV2Decoder();
    const ok = await dec.configure(header, payload);
    if (disposed || failureLatched || myGen !== configGen || v2Decoder !== dec) return;
    configuring = false;
    if (!ok) {
      pendingFrames = [];
      return;
    }
    decoderRef.current = dec.getDecoder();
    const queued = pendingFrames;
    pendingFrames = [];
    for (const item of queued) {
      if (disposed || failureLatched || v2Decoder !== dec) break;
      if (item.header.streamEpoch === activeEpoch) {
        dec.decode(item.header, item.payload);
      }
    }
  };

  const pumpStillJpeg = () => {
    if (disposed || failureLatched || jpegBusy || !pendingJpeg) return;
    const item = pendingJpeg;
    pendingJpeg = null;
    jpegBusy = true;
    const isIdle = (item.header.flags & DesktopV2Flag.IdleHeartbeat) !== 0;
    const t0 = performance.now();
    const blob = new Blob([item.buf], { type: 'image/jpeg' });
    createImageBitmap(blob)
      .then((bmp) => {
        jpegBusy = false;
        if (disposed || failureLatched) {
          bmp.close();
          return;
        }
        const canvas = canvasRef.current;
        if (canvas) {
          if (canvas.width !== bmp.width || canvas.height !== bmp.height) {
            canvas.width = bmp.width;
            canvas.height = bmp.height;
          }
          const ctx = get2dCtx(canvas);
          ctx?.drawImage(bmp, 0, 0, canvas.width, canvas.height);
        }
        bmp.close();
        decodeMsSum += Math.max(0, performance.now() - t0);
        decodeMsCount += 1;
        if (!isIdle) {
          const nowActive = performance.now();
          if (hadFrame && lastActiveDecodeAt > 0 && nowActive - lastActiveDecodeAt > 250) {
            stallCount += 1;
          }
          lastActiveDecodeAt = nowActive;
          activeFrameCount += 1;
          totalActiveFrames += 1;
        }
        hadFrame = true;
        epochHasFrame = true;
        clearTimer(firstFrameTimer);
        firstFrameTimer = null;
        reportFirstFramePerf('jpeg');
        onFrameRendered(attemptId, 'jpeg', item.header.streamEpoch);
        if (pendingJpeg) pumpStillJpeg();
      })
      .catch((err) => {
        jpegBusy = false;
        if (!disposed && !failureLatched) {
          handleDecodeFailure(err instanceof Error ? err.message : 'StillJPEG decode failed');
          if (!disposed && !failureLatched && pendingJpeg) {
            pumpStillJpeg();
          }
        }
      });
  };

  const handleMainThreadV2Packet = (buf: ArrayBuffer) => {
    if (disposed || failureLatched) return;
    let payload: Uint8Array;
    try {
      payload = parseDesktopV2FrameHot(buf, reusableV2Header);
    } catch (err) {
      latchAndCall(() =>
        onError(attemptId, 'decoder_failed', err instanceof Error ? err.message : 'invalid v2 frame', true)
      );
      return;
    }
    const header = reusableV2Header;
    updateFrameMetrics(header);
    if (header.msgType === DesktopV2MsgType.CodecConfig) {
      if (header.streamEpoch > activeEpoch) {
        activeEpoch = header.streamEpoch;
        epochHasFrame = false;
        armFirstFrameWatchdog();
      } else {
        activeEpoch = header.streamEpoch;
      }
      lastFrameCodec = codecByteToName(header.codec) || lastFrameCodec;
      // Zero-alloc synchronous fast path when periodic CodecConfig matches active decoder.
      if (!configuring && v2Decoder?.matchesActiveConfig(header, payload)) {
        return;
      }
      const headerSnapshot: V2FrameHeader = { ...header };
      const payloadCopy = payload.slice();
      lastRawCodecConfig = { header: headerSnapshot, payload: payloadCopy };
      pendingFrames = [];
      void configureFromCodecConfig(headerSnapshot, payloadCopy);
      return;
    }
    if (header.msgType === DesktopV2MsgType.VideoFrame) {
      if (activeEpoch > 0 && header.streamEpoch < activeEpoch) {
        return;
      }
      if (configuring) {
        const isKey = (header.flags & DesktopV2Flag.Key) !== 0;
        const copy = payload.slice();
        const headerSnapshot: V2FrameHeader = { ...header };
        if (isKey) {
          pendingFrames = [{ header: headerSnapshot, payload: copy }];
        } else if (pendingFrames.length > 0 && pendingFrames.length < 16) {
          pendingFrames.push({ header: headerSnapshot, payload: copy });
        }
        return;
      }
      if (!v2Decoder || !v2Decoder.isConfigured()) {
        requestKeyframeThrottled();
        return;
      }
      if ((header.flags & DesktopV2Flag.Key) !== 0) {
        lastKeyframeRequestAt = 0;
      }
      lastFrameCodec = codecByteToName(header.codec) || lastFrameCodec;
      v2Decoder.decode(header, payload);
      return;
    }
    if (header.msgType === DesktopV2MsgType.StillJPEG) {
      const headerSnapshot: V2FrameHeader = { ...header };
      if (headerSnapshot.streamEpoch > activeEpoch) {
        activeEpoch = headerSnapshot.streamEpoch;
      }
      lastFrameCodec = 'jpeg';
      pendingJpeg = { buf: new Uint8Array(buf, DESKTOP_V2_HEADER_SIZE), header: headerSnapshot };
      pumpStillJpeg();
    }
  };

  const handleWorkerMessage = (msg: DesktopWorkerToMainMessage) => {
    if (disposed || failureLatched) return;
    switch (msg.type) {
      case 'frame_metrics':
        updateFrameMetrics(msg.metrics);
        break;
      case 'epoch_changed':
        if (msg.streamEpoch > activeEpoch) {
          activeEpoch = msg.streamEpoch;
          epochHasFrame = false;
          armFirstFrameWatchdog();
        }
        break;
      case 'frame_rendered':
        workerQueueDepth = msg.queueDepth;
        if (msg.decodeMs >= 0) {
          decodeMsSum += msg.decodeMs;
          decodeMsCount += 1;
        }
        if (!msg.isIdle) {
          const nowActive = performance.now();
          if (hadFrame && lastActiveDecodeAt > 0 && nowActive - lastActiveDecodeAt > 250) {
            stallCount += 1;
          }
          lastActiveDecodeAt = nowActive;
          activeFrameCount += 1;
          totalActiveFrames += 1;
        }
        hadFrame = true;
        epochHasFrame = true;
        clearTimer(firstFrameTimer);
        firstFrameTimer = null;
        reportFirstFramePerf(msg.codec || lastFrameCodec);
        onFrameRendered(attemptId, msg.codec || lastFrameCodec, msg.streamEpoch || activeEpoch);
        break;
      case 'request_keyframe':
        if (msg.dropped) {
          droppedFramesWindow += 1;
          totalDroppedFrames += 1;
        }
        sendRaw('{"type":"keyframe"}');
        break;
      case 'decoder_failed':
        handleDecodeFailure(msg.error);
        break;
      case 'protocol_error':
        latchAndCall(() => onError(attemptId, 'decoder_failed', msg.error, true));
        break;
    }
  };

  const fallbackToMainThread = (reason: string) => {
    if (disposed || failureLatched) return;
    const host = workerHost;
    workerHost = null;
    workerSessionId = 0;
    if (host?.transferred) {
      // Canvas control was already transferred off-main-thread; surface decoder failure so FSM recovers.
      latchAndCall(() => onDecoderFailed(attemptId, reason));
      return;
    }
    desktopCanvasWorkerRegistry.markMainThreadOnly(canvasEl);
    decodePath = 'main';
    const queued = preInitPackets;
    preInitPackets = [];
    for (const buf of queued) {
      if (disposed || failureLatched) break;
      handleMainThreadV2Packet(buf);
    }
  };

  if (workerHost) {
    const host = workerHost;
    host.whenReady((ok) => {
      if (disposed || failureLatched) return;
      if (!ok || !host.canHandleCodec(codec) || !host.ensureCanvasTransferred()) {
        fallbackToMainThread('Desktop video worker unavailable for codec');
        return;
      }
      decodePath = 'worker';
      workerSessionId = host.allocSession({
        onMessage: handleWorkerMessage,
        onFallback: fallbackToMainThread,
      });
      host.post({ type: 'start_session', sessionId: workerSessionId, mode: 'v2', codec });
      const queued = preInitPackets;
      preInitPackets = [];
      for (const buf of queued) {
        if (disposed || failureLatched || decodePath !== 'worker') break;
        packetScratch.postV2Packet(host, workerSessionId, buf);
      }
    });
  }

  connectTimer = window.setTimeout(() => {
    connectTimer = null;
    if (!opened) {
      latchAndCall(() => onConnectTimeout(attemptId), 'connect_timeout');
    }
  }, WS_CONNECT_TIMEOUT_MS);

  const pingTracker = new DesktopPingRttTracker();
  ws.onopen = () => {
    if (disposed || failureLatched) {
      dispose();
      return;
    }
    opened = true;
    lastPongAt = Date.now();
    clearTimer(connectTimer);
    connectTimer = null;
    onOpen(attemptId);
    armFirstFrameWatchdog();
    pingTracker.reset();
    sendRaw(pingTracker.nextPing().payload);
    pingTimer = window.setInterval(() => {
      if (disposed || failureLatched || ws.readyState !== WebSocket.OPEN) return;
      const now = Date.now();
      if (now - lastPongAt >= PONG_TIMEOUT_MS) {
        latchAndCall(() => onPongTimeout(attemptId), 'pong_timeout');
        return;
      }
      sendRaw(pingTracker.nextPing().payload);
    }, Math.min(PING_INTERVAL_MS, 2000));
    statsTimer = window.setInterval(() => {
      if (disposed || failureLatched || document.hidden) return;
      const decodedFps = activeFrameCount;
      activeFrameCount = 0;
      const measuredBitrateKbps = Math.round((bytesInWindow * 8) / 1000);
      bytesInWindow = 0;
      const dropped = droppedFramesWindow;
      droppedFramesWindow = 0;
      const avgDecodeMs = decodeMsCount > 0 ? Math.round((decodeMsSum / decodeMsCount) * 10) / 10 : 0;
      decodeMsSum = 0;
      decodeMsCount = 0;
      const qDepth = decodePath === 'worker' ? workerQueueDepth : (v2Decoder?.getQueueSize() ?? 0);
      const nowPerf = performance.now();
      if (decodedFps > 0) {
        lastActiveDecodeAt = nowPerf;
      } else if (hadFrame && lastActiveDecodeAt > 0 && (dropped > 0 || qDepth > 0 || avgDecodeMs >= 250)) {
        const stallMs = Math.max(Math.round(nowPerf - lastActiveDecodeAt), Math.round(avgDecodeMs));
        if (stallMs >= 250 && nowPerf - lastDecodeStallLogAt >= 5000) {
          lastDecodeStallLogAt = nowPerf;
          stallCount += 1;
          diagLogger.log('warn', 'perf', `desktop_decode_stall (${stallMs}ms)`, {
            traceId,
            stallMs: String(stallMs),
            droppedFrames: String(dropped),
            queueDepth: String(qDepth),
            codec: lastFrameCodec,
            transport: activeTransport,
            target,
          });
        }
      }
      setFps((prev) => (prev === decodedFps ? prev : decodedFps));
      setLiveBitrateKbps?.(measuredBitrateKbps);
      if (hadFrame && ws.readyState === WebSocket.OPEN) {
        sendRaw(encodeQoSFeedback(lastRttMs, avgDecodeMs, decodedFps, dropped, qDepth));
      }
    }, 1000);
  };

  ws.onmessage = (ev) => {
    if (disposed || failureLatched) return;
    lastPongAt = Date.now();
    if (typeof ev.data === 'string') {
      if (parsePongFieldsFast(ev.data) !== null) {
        const measured = pingTracker.handlePong(ev.data);
        if (measured !== null) {
          lastRttMs = measured;
          setRtt(measured);
        }
        return;
      }
      if (!ev.data.includes('"code"') && !ev.data.includes('"retryable"')) {
        const fastErr = parseVideoErrorFast(ev.data);
        if (fastErr !== null) {
          diagLogger.log('error', 'desktop', 'video server error', {
            target,
            code: '',
            error: fastErr,
          });
          latchAndCall(() => onError(attemptId, 'stream_timeout', fastErr, true));
          return;
        }
      }
      try {
        const msg = JSON.parse(ev.data) as {
          type?: string;
          streamEpoch?: number;
          codec?: string;
          preset?: string;
          bitrateKbps?: number;
          transportClass?: string;
          state?: string;
          code?: string;
          error?: string;
          retryable?: boolean;
          ts?: number;
        };
        if (msg.type === 'video_ready') {
          if (typeof msg.transportClass === 'string') activeTransport = msg.transportClass;
          if (typeof msg.preset === 'string' && msg.preset) activePresetLabel = msg.preset;
          diagLogger.log('info', 'desktop', 'video_ready', {
            traceId,
            codec: msg.codec || '',
            preset: msg.preset || '',
            transport: msg.transportClass || '',
            target,
          });
          if (typeof msg.preset === 'string') setActivePreset(msg.preset);
          if (typeof msg.bitrateKbps === 'number') setBitrateKbps(msg.bitrateKbps);
          if (msg.codec === 'hevc' || msg.codec === 'h264' || msg.codec === 'jpeg') {
            lastFrameCodec = msg.codec;
          }
          if (typeof msg.streamEpoch === 'number' && msg.streamEpoch > activeEpoch) {
            epochHasFrame = false;
            armFirstFrameWatchdog();
          }
        } else if (msg.type === 'video_qos') {
          if (typeof msg.preset === 'string') setActivePreset(msg.preset);
          if (typeof msg.bitrateKbps === 'number') setBitrateKbps(msg.bitrateKbps);
        } else if (msg.type === 'target_state' && msg.state) {
          diagLogger.log(msg.state === 'live' ? 'info' : 'warn', 'desktop', 'video target_state', {
            target,
            state: msg.state,
            code: msg.code || '',
            error: msg.error || '',
          });
          if (msg.state === 'offline' && hadFrame) {
            return;
          }
          if (
            msg.state === 'permission_denied' ||
            msg.state === 'offline' ||
            msg.state === 'frozen' ||
            msg.state === 'stopped'
          ) {
            latchAndCall(() => onTargetState(attemptId, msg.state!, msg.code, msg.error));
          }
        } else if (msg.type === 'connect_stage') {
          const fatalStage = parseDesktopV2ServerTextError(ev.data);
          if (fatalStage?.isFatal) {
            diagLogger.log('error', 'desktop', 'video connect_stage fatal_error', {
              target,
              code: fatalStage.code,
              error: fatalStage.message,
            });
            latchAndCall(() => onError(attemptId, fatalStage.code, fatalStage.message, false));
          }
        } else if (msg.type === 'error') {
          diagLogger.log('error', 'desktop', 'video server error', {
            target,
            code: msg.code || '',
            error: msg.error || '',
          });
          if (msg.code === 'capability_unsupported') {
            onUnsupportedCap?.('desktop.v2');
          }
          latchAndCall(() =>
            onError(attemptId, msg.code || 'stream_timeout', msg.error || '', msg.retryable !== false)
          );
        } else if (msg.type === 'pong') {
          const measured = pingTracker.handlePong(ev.data);
          if (measured !== null) {
            lastRttMs = measured;
            setRtt(measured);
          }
        }
      } catch {}
      return;
    }
    if (!(ev.data instanceof ArrayBuffer)) return;
    bytesInWindow += ev.data.byteLength;
    if (document.hidden) return;
    if (decodePath === 'worker' && workerHost && workerSessionId > 0) {
      packetScratch.postV2Packet(workerHost, workerSessionId, ev.data);
      return;
    }
    if (decodePath === 'probing') {
      if (preInitPackets.length < 32) {
        preInitPackets.push(ev.data);
      }
      return;
    }
    handleMainThreadV2Packet(ev.data);
  };

  ws.onerror = () => {
    latchAndCall(() => onError(attemptId, '', '', true), 'ws_error');
  };
  ws.onclose = (ev) => {
    const fatalClose = classifyDesktopV2SocketClose(ev.code, ev.reason);
    if (fatalClose) {
      diagLogger.log('error', 'desktop', 'video ws fatal close', {
        traceId,
        target,
        code: fatalClose.code,
        closeCode: String(ev.code),
        error: fatalClose.message,
      });
      latchAndCall(() => onError(attemptId, fatalClose.code, fatalClose.message, false), `error:${fatalClose.code}`);
      return;
    }
    latchAndCall(() => onError(attemptId, '', '', true), 'ws_close');
  };

  return {
    ws,
    close: dispose,
    requestKeyframe,
    sendPause: () => sendRaw('{"type":"pause"}'),
    sendResume: () => sendRaw('{"type":"resume"}'),
  };
}

export interface DesktopV1VideoWsOpts {
  attemptId: number;
  target: string;
  codec: 'hevc' | 'h264';
  viewOnly?: boolean;
  canvasRef: React.RefObject<HTMLCanvasElement | null>;
  frameRef: React.MutableRefObject<DesktopFrame | null>;
  wsRef: React.MutableRefObject<WebSocket | null>;
  decoderRef: React.MutableRefObject<VideoDecoder | null>;
  setFps: React.Dispatch<React.SetStateAction<number>>;
  setResLabel: (s: string) => void;
  setActivePreset: (s: string) => void;
  setBitrateKbps: (v: number) => void;
  setLiveBitrateKbps?: (v: number) => void;
  onOpen: (attemptId: number) => void;
  onFrameRendered: (attemptId: number, codec: DesktopActiveCodec) => void;
  onConnectTimeout: (attemptId: number) => void;
  onFirstFrameTimeout: (attemptId: number) => void;
  onDecoderFailed: (attemptId: number, error: string) => 'request_keyframe' | 'handled';
  onError: (attemptId: number, code: string, error: string, retryable: boolean) => void;
  onTargetState: (attemptId: number, state: string, code?: string, error?: string) => void;
  onUnsupportedCap?: (cap: string) => void;
}

export function connectDesktopV1VideoWs(opts: DesktopV1VideoWsOpts): DesktopVideoWsHandle {
  const {
    attemptId,
    target,
    codec,
    viewOnly = false,
    canvasRef,
    frameRef,
    wsRef,
    decoderRef,
    setFps,
    setResLabel,
    setActivePreset,
    setBitrateKbps,
    setLiveBitrateKbps,
    onOpen,
    onFrameRendered,
    onConnectTimeout,
    onFirstFrameTimeout,
    onDecoderFailed,
    onError,
    onTargetState,
    onUnsupportedCap,
  } = opts;

  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  const viewOnlyQs = viewOnly ? '&viewOnly=1' : '';
  const traceId = generateDesktopTraceId();
  const wsURL = withProtocolQuery(
    `${proto}//${window.location.host}/api/desktop/stream/ws?target=${encodeURIComponent(target)}&codec=${encodeURIComponent(codec)}${viewOnlyQs}&trace_id=${encodeURIComponent(traceId)}`
  );
  const ws = new WebSocket(wsURL);
  ws.binaryType = 'arraybuffer';
  wsRef.current = ws;

  let disposed = false;
  let failureLatched = false;
  let opened = false;
  let hadFrame = false;
  let needKeyframe = true;
  let frameCount = 0;
  let totalActiveFrames = 0;
  const attemptStartedAt = performance.now();
  let closeReason = 'closed';
  let closeLogged = false;
  let bytesInWindow = 0;
  let tsCounter = 0;
  let streamFps = 30;
  let streamCodec: 'h264' | 'hevc' = codec;
  let curCodec = '';
  let curWidth = 0;
  let curHeight = 0;
  let activeDecoder: VideoDecoder | null = null;

  const canvasEl = canvasRef.current;
  let workerHost: DesktopCanvasWorkerHost | null = desktopCanvasWorkerRegistry.acquire(canvasEl);
  let decodePath: 'probing' | 'worker' | 'main' = workerHost ? 'probing' : 'main';
  let workerSessionId = 0;
  let preInitMeta: { width: number; height: number; fps: number; codec: 'hevc' | 'h264' } | null = null;
  let preInitPackets: ArrayBuffer[] = [];
  const v1PacketScratch = new DesktopWorkerPacketScratch();

  let connectTimer: number | null = null;
  let firstFrameTimer: number | null = null;
  let statsTimer: number | null = null;

  const clearAllTimers = () => {
    if (connectTimer !== null) {
      window.clearTimeout(connectTimer);
      connectTimer = null;
    }
    if (firstFrameTimer !== null) {
      window.clearTimeout(firstFrameTimer);
      firstFrameTimer = null;
    }
    if (statsTimer !== null) {
      window.clearInterval(statsTimer);
      statsTimer = null;
    }
  };
  const closeDecoder = () => {
    const dec = activeDecoder;
    activeDecoder = null;
    if (decoderRef.current === dec) decoderRef.current = null;
    if (dec && dec.state !== 'closed') {
      try {
        dec.close();
      } catch {}
    }
  };
  const dispose = () => {
    if (disposed) return;
    disposed = true;
    if (!closeLogged && (opened || hadFrame || failureLatched)) {
      closeLogged = true;
      const durationMs = Math.max(0, Math.round(performance.now() - attemptStartedAt));
      diagLogger.log(closeReason === 'closed' ? 'info' : 'warn', 'perf', `desktop_session_close ${closeReason} (${durationMs}ms)`, {
        side: 'client',
        traceId,
        durationMs: String(durationMs),
        reason: closeReason,
        codec: streamCodec,
        activeFrames: String(totalActiveFrames),
        dropped: '0',
        stalls: '0',
      });
    }
    clearAllTimers();
    preInitMeta = null;
    preInitPackets = [];
    if (workerHost && workerSessionId > 0) {
      workerHost.stopSession(workerSessionId);
      workerSessionId = 0;
    }
    closeDecoder();
    try {
      ws.onopen = null;
      ws.onmessage = null;
      ws.onerror = null;
      ws.onclose = null;
      if (ws.readyState === WebSocket.CONNECTING || ws.readyState === WebSocket.OPEN) {
        ws.close();
      }
    } catch {}
    if (wsRef.current === ws) wsRef.current = null;
  };
  const latchAndCall = (fn: () => void, reason?: string) => {
    if (disposed || failureLatched) return;
    failureLatched = true;
    if (reason) closeReason = reason;
    dispose();
    fn();
  };
  const requestKeyframe = (congested = false) => {
    needKeyframe = true;
    if (decodePath === 'worker' && workerHost && workerSessionId > 0) {
      workerHost.post({ type: 'mark_need_keyframe', sessionId: workerSessionId });
    }
    if (!disposed && ws.readyState === WebSocket.OPEN) {
      try {
        ws.send('{"type":"keyframe"}');
        if (congested) ws.send('{"type":"congestion"}');
      } catch {}
    }
  };
  const handleDecodeFailure = (errMsg: string) => {
    if (disposed || failureLatched) return;
    closeDecoder();
    curCodec = '';
    if (!hadFrame) {
      latchAndCall(() => onDecoderFailed(attemptId, errMsg));
      return;
    }
    const action = onDecoderFailed(attemptId, errMsg);
    if (action === 'request_keyframe' && !disposed && !failureLatched) {
      requestKeyframe();
    } else if (!disposed && !failureLatched) {
      failureLatched = true;
      dispose();
    }
  };

  const ensureDecoder = (width: number, height: number, codecStr?: string) => {
    const fallbackHevc = cachedV1HevcCodecStr || 'hvc1.1.6.L120.90';
    const targetCodec = codecStr || (streamCodec === 'hevc' ? fallbackHevc : curCodec || 'avc1.640033');
    if (
      activeDecoder &&
      activeDecoder.state === 'configured' &&
      curCodec === targetCodec &&
      curWidth === width &&
      curHeight === height
    ) {
      return;
    }
    closeDecoder();
    const dec = new VideoDecoder({
      output: (vf) => {
        if (disposed || activeDecoder !== dec) {
          vf.close();
          return;
        }
        const canvas = canvasRef.current;
        if (canvas) {
          if (canvas.width !== vf.displayWidth || canvas.height !== vf.displayHeight) {
            canvas.width = vf.displayWidth;
            canvas.height = vf.displayHeight;
          }
          const ctx = get2dCtx(canvas);
          ctx?.drawImage(vf, 0, 0, canvas.width, canvas.height);
        }
        vf.close();
        frameCount += 1;
        totalActiveFrames += 1;
        hadFrame = true;
        if (firstFrameTimer !== null) {
          window.clearTimeout(firstFrameTimer);
          firstFrameTimer = null;
        }
        onFrameRendered(attemptId, streamCodec);
      },
      error: (err) => {
        if (disposed || activeDecoder !== dec) return;
        handleDecodeFailure(err instanceof Error ? err.message : 'v1 VideoDecoder error');
      },
    });
    try {
      dec.configure({
        codec: targetCodec,
        codedWidth: width,
        codedHeight: height,
        hardwareAcceleration: 'prefer-hardware',
        optimizeForLatency: true,
      });
    } catch (err) {
      try {
        if (dec.state !== 'closed') dec.close();
      } catch {}
      handleDecodeFailure(err instanceof Error ? err.message : 'v1 codec configure failed');
      return;
    }
    activeDecoder = dec;
    decoderRef.current = dec;
    curCodec = targetCodec;
    curWidth = width;
    curHeight = height;
    needKeyframe = true;
  };

  const handleMainThreadV1Packet = (buf: ArrayBuffer) => {
    if (disposed || failureLatched) return;
    const bytes = new Uint8Array(buf);
    if (bytes.length < 2) return;
    const kind = bytes[0];
    if (kind === 0x11) {
      const blob = new Blob([new Uint8Array(buf, 1)], { type: 'image/jpeg' });
      createImageBitmap(blob)
        .then((bmp) => {
          if (disposed || failureLatched) {
            bmp.close();
            return;
          }
          const canvas = canvasRef.current;
          if (canvas) {
            if (canvas.width !== bmp.width || canvas.height !== bmp.height) {
              canvas.width = bmp.width;
              canvas.height = bmp.height;
            }
            get2dCtx(canvas)?.drawImage(bmp, 0, 0, canvas.width, canvas.height);
          }
          setResLabel(`${bmp.width}×${bmp.height}`);
          bmp.close();
          frameCount += 1;
          totalActiveFrames += 1;
          hadFrame = true;
          if (firstFrameTimer !== null) {
            window.clearTimeout(firstFrameTimer);
            firstFrameTimer = null;
          }
          onFrameRendered(attemptId, 'jpeg');
        })
        .catch(() => {});
      return;
    }
    if (kind !== 0x02 && kind !== 0x03 && kind !== 0x04 && kind !== 0x05) return;
    const isKey = kind === 0x02 || kind === 0x04;
    const isHevcPkt = kind === 0x04 || kind === 0x05;
    if (needKeyframe && !isKey) return;
    const payload = bytes.subarray(1);
    if (isKey) {
      const mw = frameRef.current?.imageWidth || curWidth || 1280;
      const mh = frameRef.current?.imageHeight || curHeight || 720;
      const needsReinit = !activeDecoder || activeDecoder.state !== 'configured';
      if (isHevcPkt) {
        streamCodec = 'hevc';
        if (needsReinit) {
          ensureDecoder(mw, mh);
        }
      } else {
        const spsCodec = extractAvcCodecFromAnnexB(payload);
        if (needsReinit || (spsCodec && spsCodec !== curCodec)) {
          ensureDecoder(mw, mh, spsCodec || undefined);
        }
      }
    }
    const dec = activeDecoder;
    if (!dec || dec.state !== 'configured') return;
    if (!isKey && dec.decodeQueueSize > 3) {
      requestKeyframe(true);
      return;
    }
    needKeyframe = false;
    tsCounter += Math.round(1_000_000 / Math.max(1, streamFps));
    try {
      dec.decode(
        new EncodedVideoChunk({
          type: isKey ? 'key' : 'delta',
          timestamp: tsCounter,
          data: payload,
        })
      );
    } catch (err) {
      handleDecodeFailure(err instanceof Error ? err.message : 'v1 decode threw');
    }
  };

  const handleWorkerMessage = (msg: DesktopWorkerToMainMessage) => {
    if (disposed || failureLatched) return;
    switch (msg.type) {
      case 'frame_rendered':
        if (msg.width && msg.height) {
          setResLabel(`${msg.width}×${msg.height}`);
        }
        frameCount += 1;
        totalActiveFrames += 1;
        hadFrame = true;
        if (firstFrameTimer !== null) {
          window.clearTimeout(firstFrameTimer);
          firstFrameTimer = null;
        }
        onFrameRendered(attemptId, msg.codec || streamCodec);
        break;
      case 'request_keyframe':
        requestKeyframe(Boolean(msg.congested));
        break;
      case 'decoder_failed':
        handleDecodeFailure(msg.error);
        break;
    }
  };

  const fallbackToMainThread = (reason: string) => {
    if (disposed || failureLatched) return;
    const host = workerHost;
    workerHost = null;
    workerSessionId = 0;
    if (host?.transferred) {
      latchAndCall(() => onDecoderFailed(attemptId, reason));
      return;
    }
    desktopCanvasWorkerRegistry.markMainThreadOnly(canvasEl);
    decodePath = 'main';
    if (preInitMeta) {
      ensureDecoder(preInitMeta.width, preInitMeta.height);
      preInitMeta = null;
    }
    const queued = preInitPackets;
    preInitPackets = [];
    for (const buf of queued) {
      if (disposed || failureLatched) break;
      handleMainThreadV1Packet(buf);
    }
  };

  if (workerHost) {
    const host = workerHost;
    host.whenReady((ok) => {
      if (disposed || failureLatched) return;
      if (!ok || !host.canHandleCodec(codec) || !host.ensureCanvasTransferred()) {
        fallbackToMainThread('Desktop video worker unavailable for v1 codec');
        return;
      }
      decodePath = 'worker';
      workerSessionId = host.allocSession({
        onMessage: handleWorkerMessage,
        onFallback: fallbackToMainThread,
      });
      host.post({
        type: 'start_session',
        sessionId: workerSessionId,
        mode: 'v1',
        codec,
        v1HevcCodecStr: cachedV1HevcCodecStr,
      });
      if (preInitMeta) {
        host.post({
          type: 'v1_meta',
          sessionId: workerSessionId,
          ...preInitMeta,
        });
        preInitMeta = null;
      }
      const queued = preInitPackets;
      preInitPackets = [];
      for (const buf of queued) {
        if (disposed || failureLatched || decodePath !== 'worker') break;
        v1PacketScratch.postV1Packet(host, workerSessionId, buf);
      }
    });
  }

  connectTimer = window.setTimeout(() => {
    connectTimer = null;
    if (!opened) {
      latchAndCall(() => onConnectTimeout(attemptId));
    }
  }, WS_CONNECT_TIMEOUT_MS);

  ws.onopen = () => {
    if (disposed || failureLatched) {
      dispose();
      return;
    }
    opened = true;
    if (connectTimer !== null) {
      window.clearTimeout(connectTimer);
      connectTimer = null;
    }
    onOpen(attemptId);
    firstFrameTimer = window.setTimeout(() => {
      firstFrameTimer = null;
      if (!hadFrame) {
        latchAndCall(() => onFirstFrameTimeout(attemptId));
      }
    }, !isLocalDesktopTarget(target) ? Math.max(FIRST_FRAME_WATCHDOG_MS, 6_000) : FIRST_FRAME_WATCHDOG_MS);
    statsTimer = window.setInterval(() => {
      if (disposed || failureLatched || document.hidden) return;
      const next = frameCount;
      frameCount = 0;
      const measuredBitrateKbps = Math.round((bytesInWindow * 8) / 1000);
      bytesInWindow = 0;
      setFps((prev) => (prev === next ? prev : next));
      setLiveBitrateKbps?.(measuredBitrateKbps);
    }, 1000);
  };

  ws.onmessage = (ev) => {
    if (disposed || failureLatched) return;
    if (typeof ev.data === 'string') {
      try {
        const msg = JSON.parse(ev.data) as {
          type?: string;
          codec?: string;
          preset?: string;
          fps?: number;
          bitrateKbps?: number;
          imageWidth?: number;
          imageHeight?: number;
          logicalX?: number;
          logicalY?: number;
          logicalWidth?: number;
          logicalHeight?: number;
          state?: string;
          code?: string;
          error?: string;
        };
        if (msg.type === 'meta') {
          streamFps = msg.fps && msg.fps > 0 ? msg.fps : 30;
          streamCodec = msg.codec === 'hevc' ? 'hevc' : 'h264';
          const w = msg.imageWidth || 1280;
          const h = msg.imageHeight || 720;
          frameRef.current = {
            jpegBase64: '',
            imageWidth: w,
            imageHeight: h,
            logicalX: msg.logicalX || 0,
            logicalY: msg.logicalY || 0,
            logicalWidth: msg.logicalWidth || 1440,
            logicalHeight: msg.logicalHeight || 900,
          };
          if (msg.imageWidth && msg.imageHeight) {
            setResLabel(`${msg.imageWidth}×${msg.imageHeight}`);
          }
          setActivePreset(msg.preset || '');
          setBitrateKbps(msg.bitrateKbps || 0);
          if (decodePath === 'worker' && workerHost && workerSessionId > 0) {
            workerHost.post({
              type: 'v1_meta',
              sessionId: workerSessionId,
              width: w,
              height: h,
              fps: streamFps,
              codec: streamCodec,
            });
          } else if (decodePath === 'probing') {
            preInitMeta = { width: w, height: h, fps: streamFps, codec: streamCodec };
          } else {
            ensureDecoder(w, h);
          }
        } else if (msg.type === 'bitrate') {
          if (typeof msg.preset === 'string') setActivePreset(msg.preset);
          if (typeof msg.bitrateKbps === 'number') setBitrateKbps(msg.bitrateKbps);
        } else if (msg.type === 'target_state' && msg.state) {
          diagLogger.log(msg.state === 'live' ? 'info' : 'warn', 'desktop', 'video target_state', {
            target,
            state: msg.state,
            code: msg.code || '',
            error: msg.error || '',
          });
          if (msg.state === 'offline' && hadFrame) {
            return;
          }
          if (
            msg.state === 'permission_denied' ||
            msg.state === 'offline' ||
            msg.state === 'frozen' ||
            msg.state === 'stopped'
          ) {
            latchAndCall(() => onTargetState(attemptId, msg.state!, msg.code, msg.error));
          }
        } else if (msg.type === 'connect_stage') {
          const fatalStage = parseDesktopV2ServerTextError(ev.data);
          if (fatalStage?.isFatal) {
            diagLogger.log('error', 'desktop', 'video connect_stage fatal_error', {
              target,
              code: fatalStage.code,
              error: fatalStage.message,
            });
            latchAndCall(() => onError(attemptId, fatalStage.code, fatalStage.message, false));
          }
        } else if (msg.type === 'error') {
          diagLogger.log('error', 'desktop', 'video server error', {
            target,
            code: msg.code || '',
            error: msg.error || '',
          });
          if (msg.code === 'capability_unsupported') {
            onUnsupportedCap?.('desktop.ws_h264');
          }
          latchAndCall(() => onError(attemptId, msg.code || '', msg.error || '', true));
        }
      } catch {}
      return;
    }
    if (!(ev.data instanceof ArrayBuffer) || document.hidden) return;
    bytesInWindow += ev.data.byteLength;
    if (decodePath === 'worker' && workerHost && workerSessionId > 0) {
      v1PacketScratch.postV1Packet(workerHost, workerSessionId, ev.data);
      return;
    }
    if (decodePath === 'probing') {
      if (preInitPackets.length < 32) {
        preInitPackets.push(ev.data);
      }
      return;
    }
    handleMainThreadV1Packet(ev.data);
  };

  ws.onerror = () => {
    latchAndCall(() => onError(attemptId, '', '', true), 'ws_error');
  };
  ws.onclose = (ev) => {
    const fatalClose = classifyDesktopV2SocketClose(ev.code, ev.reason);
    if (fatalClose) {
      diagLogger.log('error', 'desktop', 'video ws fatal close', {
        traceId,
        target,
        code: fatalClose.code,
        closeCode: String(ev.code),
        error: fatalClose.message,
      });
      latchAndCall(() => onError(attemptId, fatalClose.code, fatalClose.message, false), `error:${fatalClose.code}`);
      return;
    }
    latchAndCall(() => onError(attemptId, '', '', true), 'ws_close');
  };

  return {
    ws,
    close: dispose,
    requestKeyframe: () => requestKeyframe(false),
    sendPause: () => {},
    sendResume: () => {},
  };
}
