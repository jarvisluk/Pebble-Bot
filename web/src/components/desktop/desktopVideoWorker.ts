import {
  DESKTOP_V2_HEADER_SIZE,
  DesktopV2Flag,
  DesktopV2MsgType,
  codecByteToName,
  createV2FrameHeader,
  parseDesktopV2CodecConfig,
  parseDesktopV2FrameHot,
  type DesktopActiveCodec,
  type DesktopV2CodecConfig,
  type V2FrameHeader,
} from './desktopV2Protocol.ts';
import {
  extractAvcCodecFromAnnexB,
  type DesktopFrameMetricsPayload,
  type DesktopWorkerToMainMessage,
  type MainToDesktopWorkerMessage,
} from './desktopVideoWorkerProtocol.ts';

interface DesktopWorkerScope {
  postMessage(message: DesktopWorkerToMainMessage, transfer?: Transferable[]): void;
  onmessage: ((ev: MessageEvent<MainToDesktopWorkerMessage>) => void) | null;
}

const workerScope = self as unknown as DesktopWorkerScope;

let canvas: OffscreenCanvas | null = null;
let ctx: OffscreenCanvasRenderingContext2D | null = null;

let activeSessionId = 0;
let sessionMode: 'v2' | 'v1' = 'v2';
let activeEpoch = 0;
let needKeyframe = true;
const KEYFRAME_REQUEST_THROTTLE_MS = 1500;
let lastKeyframeRequestAt = 0;
let configuring = false;
let configGen = 0;
let activeDecoder: VideoDecoder | null = null;
let lastFrameCodec: DesktopActiveCodec = 'h264';
let lastCodecConfig: { header: V2FrameHeader; cfg: DesktopV2CodecConfig } | null = null;
let pendingFrames: Array<{ header: V2FrameHeader; payload: Uint8Array }> = [];
let jpegBusy = false;
let pendingJpeg: { buf: Uint8Array<ArrayBuffer>; header: V2FrameHeader } | null = null;
const reusableV2Header: V2FrameHeader = createV2FrameHeader();
let hasLastMetrics = false;
let lastMetricsW = 0;
let lastMetricsH = 0;
let lastMetricsLX = 0;
let lastMetricsLY = 0;
let lastMetricsLW = 0;
let lastMetricsLH = 0;

// V1 state
let v1StreamFps = 30;
let v1StreamCodec: 'h264' | 'hevc' = 'h264';
let v1HevcCodecStr = 'hvc1.1.6.L120.90';
let v1CurCodec = '';
let v1CurWidth = 0;
let v1CurHeight = 0;
let v1TsCounter = 0;

const cachedDecoderAccelByCodec = new Map<string, HardwareAcceleration>();
const submittedAtByTs = new Map<
  number,
  { t0: number; idle: boolean; epoch: number; codec: DesktopActiveCodec }
>();

function post(msg: DesktopWorkerToMainMessage): void {
  workerScope.postMessage(msg);
}

function closeDecoder(): void {
  const dec = activeDecoder;
  activeDecoder = null;
  if (dec && dec.state !== 'closed') {
    try {
      dec.close();
    } catch {}
  }
}

function resetSessionState(): void {
  configGen += 1;
  configuring = false;
  activeEpoch = 0;
  needKeyframe = true;
  lastKeyframeRequestAt = 0;
  lastCodecConfig = null;
  pendingFrames = [];
  jpegBusy = false;
  pendingJpeg = null;
  hasLastMetrics = false;
  lastMetricsW = 0;
  lastMetricsH = 0;
  lastMetricsLX = 0;
  lastMetricsLY = 0;
  lastMetricsLW = 0;
  lastMetricsLH = 0;
  v1CurCodec = '';
  v1CurWidth = 0;
  v1CurHeight = 0;
  v1TsCounter = 0;
  submittedAtByTs.clear();
  closeDecoder();
}

function drawFrameToCanvas(source: VideoFrame | ImageBitmap, fallbackW = 0, fallbackH = 0): { w: number; h: number } {
  const w =
    'displayWidth' in source
      ? source.displayWidth || fallbackW
      : source.width || fallbackW;
  const h =
    'displayHeight' in source
      ? source.displayHeight || fallbackH
      : source.height || fallbackH;
  if (canvas && ctx && w > 0 && h > 0) {
    if (canvas.width !== w || canvas.height !== h) {
      canvas.width = w;
      canvas.height = h;
    }
    ctx.drawImage(source, 0, 0, canvas.width, canvas.height);
  }
  return { w, h };
}

function emitMetricsIfChanged(sessionId: number, h: V2FrameHeader): void {
  if (
    hasLastMetrics &&
    h.width === lastMetricsW &&
    h.height === lastMetricsH &&
    h.logicalX === lastMetricsLX &&
    h.logicalY === lastMetricsLY &&
    h.logicalW === lastMetricsLW &&
    h.logicalH === lastMetricsLH
  ) {
    return;
  }
  hasLastMetrics = true;
  lastMetricsW = h.width;
  lastMetricsH = h.height;
  lastMetricsLX = h.logicalX;
  lastMetricsLY = h.logicalY;
  lastMetricsLW = h.logicalW;
  lastMetricsLH = h.logicalH;
  const metrics: DesktopFrameMetricsPayload = {
    width: h.width,
    height: h.height,
    logicalX: h.logicalX,
    logicalY: h.logicalY,
    logicalW: h.logicalW,
    logicalH: h.logicalH,
  };
  post({ type: 'frame_metrics', sessionId, metrics });
}

function requestKeyframeThrottled(
  sessionId: number,
  extra?: { dropped?: boolean; congested?: boolean }
): void {
  const now = performance.now();
  if (lastKeyframeRequestAt > 0 && now - lastKeyframeRequestAt < KEYFRAME_REQUEST_THROTTLE_MS) {
    return;
  }
  lastKeyframeRequestAt = now;
  post({ type: 'request_keyframe', sessionId, ...extra });
}

function submitV2FrameToDecoder(sessionId: number, header: V2FrameHeader, payload: Uint8Array): void {
  if (sessionId !== activeSessionId) return;
  const dec = activeDecoder;
  if (!dec || dec.state !== 'configured') return;
  const isKey = (header.flags & DesktopV2Flag.Key) !== 0;
  const isIdle = (header.flags & DesktopV2Flag.IdleHeartbeat) !== 0;
  if (needKeyframe && !isKey) {
    requestKeyframeThrottled(sessionId);
    return;
  }
  if (!isKey && dec.decodeQueueSize > 3) {
    needKeyframe = true;
    lastKeyframeRequestAt = performance.now();
    post({ type: 'request_keyframe', sessionId, dropped: true });
    return;
  }
  needKeyframe = false;
  if (isKey) lastKeyframeRequestAt = 0;
  const ts = header.ptsUs;
  lastFrameCodec = codecByteToName(header.codec) || lastFrameCodec;
  if (submittedAtByTs.size > 32) {
    const oldest = submittedAtByTs.keys().next().value;
    if (oldest !== undefined) submittedAtByTs.delete(oldest);
  }
  submittedAtByTs.set(ts, {
    t0: performance.now(),
    idle: isIdle,
    epoch: header.streamEpoch,
    codec: lastFrameCodec,
  });
  try {
    dec.decode(
      new EncodedVideoChunk({
        type: isKey ? 'key' : 'delta',
        timestamp: ts,
        data: payload,
      })
    );
  } catch (err) {
    submittedAtByTs.delete(ts);
    closeDecoder();
    post({
      type: 'decoder_failed',
      sessionId,
      error: err instanceof Error ? err.message : 'decode threw',
    });
  }
}

async function configureV2Decoder(
  sessionId: number,
  header: V2FrameHeader,
  cfg: DesktopV2CodecConfig
): Promise<void> {
  if (sessionId !== activeSessionId) return;
  if (typeof VideoDecoder === 'undefined') {
    post({ type: 'decoder_failed', sessionId, error: 'WebCodecs VideoDecoder unavailable' });
    return;
  }
  const myGen = ++configGen;
  configuring = true;
  closeDecoder();
  const baseCfg: VideoDecoderConfig = {
    codec: cfg.codecStr,
    optimizeForLatency: true,
    ...(header.width > 0 ? { codedWidth: header.width } : {}),
    ...(header.height > 0 ? { codedHeight: header.height } : {}),
    ...(cfg.avcCOrHvcC ? { description: new Uint8Array(cfg.avcCOrHvcC) } : {}),
  };
  let chosenCfg: VideoDecoderConfig | null = null;
  const cachedAccel = cachedDecoderAccelByCodec.get(cfg.codecStr);
  if (cachedAccel) {
    chosenCfg = { ...baseCfg, hardwareAcceleration: cachedAccel };
  } else {
    try {
      const hw = await VideoDecoder.isConfigSupported({ ...baseCfg, hardwareAcceleration: 'prefer-hardware' });
      if (hw?.supported) {
        chosenCfg = { ...baseCfg, hardwareAcceleration: 'prefer-hardware' };
        cachedDecoderAccelByCodec.set(cfg.codecStr, 'prefer-hardware');
      }
    } catch {}
    if (!chosenCfg && sessionId === activeSessionId && myGen === configGen) {
      try {
        const sw = await VideoDecoder.isConfigSupported({ ...baseCfg, hardwareAcceleration: 'no-preference' });
        if (sw?.supported) {
          chosenCfg = { ...baseCfg, hardwareAcceleration: 'no-preference' };
          cachedDecoderAccelByCodec.set(cfg.codecStr, 'no-preference');
        }
      } catch {}
    }
  }
  if (sessionId !== activeSessionId || myGen !== configGen) return;
  if (!chosenCfg) {
    configuring = false;
    pendingFrames = [];
    post({
      type: 'decoder_failed',
      sessionId,
      error: `Unsupported VideoDecoder config: ${cfg.codecStr}`,
    });
    return;
  }

  const dec = new VideoDecoder({
    output: (vf) => {
      if (sessionId !== activeSessionId || activeDecoder !== dec) {
        vf.close();
        return;
      }
      const meta = submittedAtByTs.get(vf.timestamp);
      let decodeMs = 0;
      if (meta) {
        submittedAtByTs.delete(vf.timestamp);
        decodeMs = Math.max(0, performance.now() - meta.t0);
      }
      drawFrameToCanvas(vf, header.width, header.height);
      vf.close();
      post({
        type: 'frame_rendered',
        sessionId,
        codec: meta?.codec || lastFrameCodec,
        streamEpoch: meta?.epoch || activeEpoch,
        isIdle: Boolean(meta?.idle),
        decodeMs,
        queueDepth: activeDecoder?.decodeQueueSize ?? 0,
      });
    },
    error: (err) => {
      if (sessionId !== activeSessionId || activeDecoder !== dec) return;
      cachedDecoderAccelByCodec.delete(cfg.codecStr);
      closeDecoder();
      post({
        type: 'decoder_failed',
        sessionId,
        error: err instanceof Error ? err.message : 'VideoDecoder error',
      });
    },
  });

  try {
    dec.configure(chosenCfg);
  } catch (err) {
    cachedDecoderAccelByCodec.delete(cfg.codecStr);
    try {
      if (dec.state !== 'closed') dec.close();
    } catch {}
    configuring = false;
    pendingFrames = [];
    post({
      type: 'decoder_failed',
      sessionId,
      error: err instanceof Error ? err.message : 'VideoDecoder configure failed',
    });
    return;
  }

  activeDecoder = dec;
  configuring = false;
  needKeyframe = true;
  const queued = pendingFrames;
  pendingFrames = [];
  for (const item of queued) {
    if (sessionId !== activeSessionId || activeDecoder !== dec) break;
    if (item.header.streamEpoch === activeEpoch) {
      submitV2FrameToDecoder(sessionId, item.header, item.payload);
    }
  }
}

function pumpStillJpeg(sessionId: number): void {
  if (sessionId !== activeSessionId || jpegBusy || !pendingJpeg) return;
  const item = pendingJpeg;
  pendingJpeg = null;
  jpegBusy = true;
  const isIdle = (item.header.flags & DesktopV2Flag.IdleHeartbeat) !== 0;
  const t0 = performance.now();
  const blob = new Blob([item.buf], { type: 'image/jpeg' });
  createImageBitmap(blob)
    .then((bmp) => {
      jpegBusy = false;
      if (sessionId !== activeSessionId) {
        bmp.close();
        return;
      }
      drawFrameToCanvas(bmp);
      bmp.close();
      const decodeMs = Math.max(0, performance.now() - t0);
      post({
        type: 'frame_rendered',
        sessionId,
        codec: 'jpeg',
        streamEpoch: item.header.streamEpoch,
        isIdle,
        decodeMs,
        queueDepth: 0,
      });
      if (pendingJpeg) pumpStillJpeg(sessionId);
    })
    .catch((err) => {
      jpegBusy = false;
      if (sessionId === activeSessionId) {
        post({
          type: 'decoder_failed',
          sessionId,
          error: err instanceof Error ? err.message : 'StillJPEG decode failed',
        });
        if (sessionId === activeSessionId && pendingJpeg) {
          pumpStillJpeg(sessionId);
        }
      }
    });
}

function handleV2Packet(sessionId: number, buf: ArrayBuffer): void {
  if (sessionId !== activeSessionId) return;
  let payload: Uint8Array;
  try {
    payload = parseDesktopV2FrameHot(buf, reusableV2Header);
  } catch (err) {
    post({
      type: 'protocol_error',
      sessionId,
      error: err instanceof Error ? err.message : 'invalid v2 frame',
    });
    return;
  }
  const header = reusableV2Header;
  emitMetricsIfChanged(sessionId, header);

  if (header.msgType === DesktopV2MsgType.CodecConfig) {
    let cfg: DesktopV2CodecConfig;
    try {
      cfg = parseDesktopV2CodecConfig(payload);
    } catch (err) {
      post({
        type: 'protocol_error',
        sessionId,
        error: err instanceof Error ? err.message : 'invalid CodecConfig',
      });
      return;
    }
    const headerSnapshot: V2FrameHeader = { ...header };
    if (headerSnapshot.streamEpoch > activeEpoch) {
      activeEpoch = headerSnapshot.streamEpoch;
      post({ type: 'epoch_changed', sessionId, streamEpoch: activeEpoch });
    } else {
      activeEpoch = headerSnapshot.streamEpoch;
    }
    lastFrameCodec = codecByteToName(headerSnapshot.codec) || lastFrameCodec;
    lastCodecConfig = { header: headerSnapshot, cfg };
    pendingFrames = [];
    void configureV2Decoder(sessionId, headerSnapshot, cfg);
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
    if (!activeDecoder || activeDecoder.state !== 'configured') {
      needKeyframe = true;
      post({ type: 'request_keyframe', sessionId });
      return;
    }
    submitV2FrameToDecoder(sessionId, header, payload);
    return;
  }

  if (header.msgType === DesktopV2MsgType.StillJPEG) {
    const headerSnapshot: V2FrameHeader = { ...header };
    if (headerSnapshot.streamEpoch > activeEpoch) {
      activeEpoch = headerSnapshot.streamEpoch;
    }
    lastFrameCodec = 'jpeg';
    pendingJpeg = { buf: new Uint8Array(buf, DESKTOP_V2_HEADER_SIZE), header: headerSnapshot };
    pumpStillJpeg(sessionId);
  }
}

function ensureV1Decoder(sessionId: number, width: number, height: number, codecStr?: string): void {
  if (sessionId !== activeSessionId) return;
  const targetCodec = codecStr || (v1StreamCodec === 'hevc' ? v1HevcCodecStr : v1CurCodec || 'avc1.640033');
  if (
    activeDecoder &&
    activeDecoder.state === 'configured' &&
    v1CurCodec === targetCodec &&
    v1CurWidth === width &&
    v1CurHeight === height
  ) {
    return;
  }
  closeDecoder();
  if (typeof VideoDecoder === 'undefined') {
    post({ type: 'decoder_failed', sessionId, error: 'WebCodecs VideoDecoder unavailable' });
    return;
  }
  const dec = new VideoDecoder({
    output: (vf) => {
      if (sessionId !== activeSessionId || activeDecoder !== dec) {
        vf.close();
        return;
      }
      drawFrameToCanvas(vf, width, height);
      vf.close();
      post({
        type: 'frame_rendered',
        sessionId,
        codec: v1StreamCodec,
        streamEpoch: 0,
        isIdle: false,
        decodeMs: 0,
        queueDepth: activeDecoder?.decodeQueueSize ?? 0,
      });
    },
    error: (err) => {
      if (sessionId !== activeSessionId || activeDecoder !== dec) return;
      closeDecoder();
      v1CurCodec = '';
      post({
        type: 'decoder_failed',
        sessionId,
        error: err instanceof Error ? err.message : 'v1 VideoDecoder error',
      });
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
    v1CurCodec = '';
    post({
      type: 'decoder_failed',
      sessionId,
      error: err instanceof Error ? err.message : 'v1 codec configure failed',
    });
    return;
  }
  activeDecoder = dec;
  v1CurCodec = targetCodec;
  v1CurWidth = width;
  v1CurHeight = height;
  needKeyframe = true;
}

function handleV1Packet(sessionId: number, buf: ArrayBuffer): void {
  if (sessionId !== activeSessionId) return;
  const bytes = new Uint8Array(buf);
  if (bytes.length < 2) return;
  const kind = bytes[0];
  if (kind === 0x11) {
    const blob = new Blob([new Uint8Array(buf, 1)], { type: 'image/jpeg' });
    createImageBitmap(blob)
      .then((bmp) => {
        if (sessionId !== activeSessionId) {
          bmp.close();
          return;
        }
        const { w, h } = drawFrameToCanvas(bmp);
        bmp.close();
        post({
          type: 'frame_rendered',
          sessionId,
          codec: 'jpeg',
          streamEpoch: 0,
          isIdle: false,
          decodeMs: 0,
          queueDepth: 0,
          width: w,
          height: h,
        });
      })
      .catch(() => {});
    return;
  }
  if (kind !== 0x02 && kind !== 0x03 && kind !== 0x04 && kind !== 0x05) return;
  const isKey = kind === 0x02 || kind === 0x04;
  const isHevcPkt = kind === 0x04 || kind === 0x05;
  if (needKeyframe && !isKey) {
    requestKeyframeThrottled(sessionId);
    return;
  }
  const payload = bytes.subarray(1);
  if (isKey) {
    const mw = v1CurWidth || 1280;
    const mh = v1CurHeight || 720;
    const needsReinit = !activeDecoder || activeDecoder.state !== 'configured';
    if (isHevcPkt) {
      v1StreamCodec = 'hevc';
      if (needsReinit) {
        ensureV1Decoder(sessionId, mw, mh);
      }
    } else {
      const spsCodec = extractAvcCodecFromAnnexB(payload);
      if (needsReinit || (spsCodec && spsCodec !== v1CurCodec)) {
        ensureV1Decoder(sessionId, mw, mh, spsCodec || undefined);
      }
    }
  }
  const dec = activeDecoder;
  if (!dec || dec.state !== 'configured') return;
  if (!isKey && dec.decodeQueueSize > 3) {
    needKeyframe = true;
    lastKeyframeRequestAt = performance.now();
    post({ type: 'request_keyframe', sessionId, congested: true });
    return;
  }
  needKeyframe = false;
  if (isKey) lastKeyframeRequestAt = 0;
  v1TsCounter += Math.round(1_000_000 / Math.max(1, v1StreamFps));
  try {
    dec.decode(
      new EncodedVideoChunk({
        type: isKey ? 'key' : 'delta',
        timestamp: v1TsCounter,
        data: payload,
      })
    );
  } catch (err) {
    closeDecoder();
    v1CurCodec = '';
    post({
      type: 'decoder_failed',
      sessionId,
      error: err instanceof Error ? err.message : 'v1 decode threw',
    });
  }
}

workerScope.onmessage = (ev: MessageEvent<MainToDesktopWorkerMessage>) => {
  const msg = ev.data;
  if (!msg || typeof msg !== 'object') return;
  switch (msg.type) {
    case 'attach_canvas': {
      canvas = msg.canvas;
      ctx = canvas.getContext('2d');
      break;
    }
    case 'start_session': {
      resetSessionState();
      activeSessionId = msg.sessionId;
      sessionMode = msg.mode;
      lastFrameCodec = msg.codec;
      if (msg.mode === 'v1') {
        v1StreamCodec = msg.codec === 'hevc' ? 'hevc' : 'h264';
        if (msg.v1HevcCodecStr) v1HevcCodecStr = msg.v1HevcCodecStr;
      }
      break;
    }
    case 'stop_session': {
      if (msg.sessionId === activeSessionId) {
        activeSessionId = 0;
        resetSessionState();
      }
      break;
    }
    case 'v2_packet': {
      if (sessionMode === 'v2') {
        handleV2Packet(msg.sessionId, msg.buf);
      }
      break;
    }
    case 'v1_meta': {
      if (msg.sessionId === activeSessionId && sessionMode === 'v1') {
        v1StreamFps = msg.fps > 0 ? msg.fps : 30;
        v1StreamCodec = msg.codec;
        v1CurWidth = msg.width || 1280;
        v1CurHeight = msg.height || 720;
        ensureV1Decoder(msg.sessionId, v1CurWidth, v1CurHeight);
      }
      break;
    }
    case 'v1_packet': {
      if (sessionMode === 'v1') {
        handleV1Packet(msg.sessionId, msg.buf);
      }
      break;
    }
    case 'mark_need_keyframe': {
      if (msg.sessionId === activeSessionId) {
        needKeyframe = true;
      }
      break;
    }
    case 'reconfigure_v2': {
      if (msg.sessionId === activeSessionId && sessionMode === 'v2' && lastCodecConfig) {
        needKeyframe = true;
        void configureV2Decoder(msg.sessionId, lastCodecConfig.header, lastCodecConfig.cfg);
      }
      break;
    }
    case 'draw_jpeg': {
      const blob = new Blob([msg.buf], { type: 'image/jpeg' });
      createImageBitmap(blob)
        .then((bmp) => {
          const { w, h } = drawFrameToCanvas(bmp);
          bmp.close();
          post({ type: 'draw_jpeg_done', reqId: msg.reqId, ok: true, width: w, height: h });
        })
        .catch((err) => {
          post({
            type: 'draw_jpeg_done',
            reqId: msg.reqId,
            ok: false,
            error: err instanceof Error ? err.message : 'frame decode failed',
          });
        });
      break;
    }
  }
};

// Probe capabilities on startup and notify main thread before any canvas transfer occurs.
const hasVideoDecoder = typeof VideoDecoder !== 'undefined';
const hasCreateImageBitmap = typeof createImageBitmap === 'function';
let hasOffscreen2d = false;
try {
  if (typeof OffscreenCanvas !== 'undefined') {
    const probe = new OffscreenCanvas(1, 1);
    hasOffscreen2d = Boolean(probe.getContext('2d'));
  }
} catch {
  hasOffscreen2d = false;
}

post({
  type: 'ready',
  hasVideoDecoder,
  hasCreateImageBitmap,
  hasOffscreen2d,
});
