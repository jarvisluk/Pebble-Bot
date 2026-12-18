// GENERATED FROM pebble-kit/sdk/web/desktopVideoClientCore.ts
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-web-desktop.sh to update.

/**
 * Shared Web/Wails Desktop V2 OffscreenCanvas Worker Client, Main-Thread WebCodecs
 * Hardware Decoder Fallback, WebCodec Capability Probe, and Zero-Alloc Control/QoS Helpers.
 *
 * Reusable across bot-hub/web and pebble-remote-desktop/web.
 */

import {
  FLAG_DISCONTINUITY,
  FLAG_IDLE_HEARTBEAT,
  FLAG_KEY,
  codecByteToName,
  parseV2CodecConfigView,
  type DesktopActiveCodec,
  type PreferredCodec,
  type V2FrameHeader,
} from './desktopV2WireCore.ts';
import type {
  DesktopFrameMetricsPayload,
  DesktopWorkerCapabilities,
  DesktopWorkerStats,
  DesktopWorkerToMainMessage,
  MainToDesktopWorkerMessage,
} from './desktopVideoWorkerCore.ts';

/**
 * Fast-path JSON encoder for V2 video WebSocket `qos_feedback` telemetry messages.
 */
export function encodeQoSFeedback(
  rttMs: number,
  decodeMs: number,
  decodedFps: number,
  droppedFrames: number,
  queueDepth: number
): string {
  const safeRtt = Number.isFinite(rttMs) && rttMs > 0 ? Math.round(rttMs * 10) / 10 : 0;
  const safeDecode = Number.isFinite(decodeMs) && decodeMs > 0 ? Math.round(decodeMs * 10) / 10 : 0;
  const safeFps = Number.isFinite(decodedFps) && decodedFps > 0 ? Math.round(decodedFps * 10) / 10 : 0;
  const safeDrops = Number.isFinite(droppedFrames) && droppedFrames > 0 ? Math.floor(droppedFrames) : 0;
  const safeQueue = Number.isFinite(queueDepth) && queueDepth > 0 ? Math.floor(queueDepth) : 0;
  return `{"type":"qos_feedback","rttMs":${safeRtt},"decodeMs":${safeDecode},"decodedFps":${safeFps},"droppedFrames":${safeDrops},"queueDepth":${safeQueue}}`;
}

/**
 * Zero-JSON.parse fast extractor for `{"type":"error","error":"..."}` messages
 * on the V2 video WebSocket. Returns null for non-error or escaped payloads so
 * callers can fall back to JSON.parse.
 */
export function parseVideoErrorFast(raw: string): string | null {
  if (raw.indexOf('"type":"error"') === -1) return null;
  const keyIdx = raw.indexOf('"error":');
  if (keyIdx === -1) return null;
  let p = keyIdx + 8;
  const n = raw.length;
  while (p < n && (raw.charCodeAt(p) === 32 || raw.charCodeAt(p) === 9)) p++;
  if (p >= n || raw.charCodeAt(p) !== 34) return null; // '"'
  p++;
  const start = p;
  while (p < n) {
    const ch = raw.charCodeAt(p);
    if (ch === 34) {
      return p > start ? raw.slice(start, p) : null;
    }
    if (ch === 92 || ch < 32) return null; // backslash or control char -> fallback
    p++;
  }
  return null;
}

/**
 * Zero-object-spread fast encoder for keyboard shortcut control messages,
 * avoiding `Object.keys(msg)` + `{ id: seqId, ...msg }` + `JSON.stringify`.
 */
export function encodeShortcutControl(
  seqId: number,
  key: string,
  meta = false,
  ctrl = false,
  alt = false,
  shift = false
): string {
  let cleanKey = key;
  for (let i = 0; i < key.length; i++) {
    const c = key.charCodeAt(i);
    if (c < 0x20 || c === 34 || c === 92) {
      cleanKey = JSON.stringify(key).slice(1, -1);
      break;
    }
  }
  let out = `{"id":${seqId},"type":"shortcut","key":"${cleanKey}"`;
  if (meta) out += ',"meta":true';
  if (ctrl) out += ',"ctrl":true';
  if (alt) out += ',"alt":true';
  if (shift) out += ',"shift":true';
  return out + '}';
}

const webCodecProbeCache = new Map<boolean, Promise<PreferredCodec>>();
const webCodecProbeResolved = new Map<boolean, PreferredCodec>();

/**
 * Returns the cached WebCodecs probe result synchronously if already resolved,
 * avoiding any async microtask or VideoDecoder.isConfigSupported IPC delay on reconnect.
 */
export function getCachedWebCodec(hostSupportsHevc: boolean): PreferredCodec | null {
  return webCodecProbeResolved.get(hostSupportsHevc) ?? null;
}

/**
 * Probes browser WebCodecs VideoDecoder support and chooses the best codec
 * given host capabilities (hevc -> h264 -> jpeg). Results are cached per session.
 */
export async function probeBestWebCodec(hostSupportsHevc: boolean): Promise<PreferredCodec> {
  const resolved = webCodecProbeResolved.get(hostSupportsHevc);
  if (resolved) return resolved;

  const inflight = webCodecProbeCache.get(hostSupportsHevc);
  if (inflight) return inflight;

  const promise = (async (): Promise<PreferredCodec> => {
    if (typeof window === 'undefined' || typeof VideoDecoder === 'undefined') {
      return 'jpeg';
    }

    const check = async (codec: string): Promise<boolean> => {
      try {
        const support = await VideoDecoder.isConfigSupported({
          codec,
          optimizeForLatency: true,
          hardwareAcceleration: 'prefer-hardware',
        });
        if (support.supported) return true;
        const fallback = await VideoDecoder.isConfigSupported({
          codec,
          optimizeForLatency: true,
        });
        return Boolean(fallback.supported);
      } catch {
        return false;
      }
    };

    if (hostSupportsHevc) {
      if (await check('hvc1.1.6.L120.90')) return 'hevc';
    }
    if (await check('avc1.640028')) return 'h264';
    if (await check('avc1.42E01F')) return 'h264';
    return 'jpeg';
  })().then((codec) => {
    webCodecProbeResolved.set(hostSupportsHevc, codec);
    return codec;
  });

  webCodecProbeCache.set(hostSupportsHevc, promise);
  return promise;
}

let cachedOffscreenWorkerCtor: unknown = undefined;
let cachedOffscreenWorkerSupport: boolean | null = null;

/**
 * Checks whether the current runtime supports transferring an HTMLCanvasElement
 * to an OffscreenCanvas Web Worker with 2D context + createImageBitmap support.
 * Result is cached per OffscreenCanvas constructor to avoid repeated 2D context probes.
 */
export function supportsOffscreenVideoWorker(): boolean {
  if (
    typeof window === 'undefined' ||
    typeof Worker === 'undefined' ||
    typeof OffscreenCanvas === 'undefined' ||
    typeof createImageBitmap !== 'function' ||
    typeof HTMLCanvasElement === 'undefined' ||
    typeof HTMLCanvasElement.prototype.transferControlToOffscreen !== 'function'
  ) {
    return false;
  }
  if (cachedOffscreenWorkerSupport !== null && cachedOffscreenWorkerCtor === OffscreenCanvas) {
    return cachedOffscreenWorkerSupport;
  }
  try {
    const probe = new OffscreenCanvas(1, 1);
    const supported = Boolean(probe.getContext('2d'));
    cachedOffscreenWorkerCtor = OffscreenCanvas;
    cachedOffscreenWorkerSupport = supported;
    return supported;
  } catch {
    cachedOffscreenWorkerCtor = OffscreenCanvas;
    cachedOffscreenWorkerSupport = false;
    return false;
  }
}

export interface DesktopWorkerPostTarget {
  post(msg: MainToDesktopWorkerMessage, transfer?: Transferable[]): unknown;
}

/**
 * Pre-allocated zero-allocation scratch envelopes for 60-120fps worker `postMessage`
 * ArrayBuffer transfers (`v2_packet`, `v1_packet`, `draw_jpeg`). Buffer references
 * are cleared in `finally` immediately after posting so detached ArrayBuffers are
 * never retained.
 */
export class DesktopWorkerPacketScratch {
  private readonly v2PacketMsg: { type: 'v2_packet'; sessionId: number; buf: ArrayBuffer | null } = {
    type: 'v2_packet',
    sessionId: 0,
    buf: null,
  };
  private readonly v1PacketMsg: { type: 'v1_packet'; sessionId: number; buf: ArrayBuffer | null } = {
    type: 'v1_packet',
    sessionId: 0,
    buf: null,
  };
  private readonly drawJpegMsg: { type: 'draw_jpeg'; reqId: number; buf: ArrayBuffer | null } = {
    type: 'draw_jpeg',
    reqId: 0,
    buf: null,
  };
  private readonly transferList: [Transferable] = [null as unknown as Transferable];

  postV2Packet(target: DesktopWorkerPostTarget, sessionId: number, buf: ArrayBuffer): void {
    const msg = this.v2PacketMsg;
    msg.sessionId = sessionId;
    msg.buf = buf;
    this.transferList[0] = buf;
    try {
      target.post(msg as MainToDesktopWorkerMessage, this.transferList);
    } finally {
      msg.buf = null;
      this.transferList[0] = null as unknown as Transferable;
    }
  }

  postV1Packet(target: DesktopWorkerPostTarget, sessionId: number, buf: ArrayBuffer): void {
    const msg = this.v1PacketMsg;
    msg.sessionId = sessionId;
    msg.buf = buf;
    this.transferList[0] = buf;
    try {
      target.post(msg as MainToDesktopWorkerMessage, this.transferList);
    } finally {
      msg.buf = null;
      this.transferList[0] = null as unknown as Transferable;
    }
  }

  postDrawJpeg(target: DesktopWorkerPostTarget, reqId: number, buf: ArrayBuffer): void {
    const msg = this.drawJpegMsg;
    msg.reqId = reqId;
    msg.buf = buf;
    this.transferList[0] = buf;
    try {
      target.post(msg as MainToDesktopWorkerMessage, this.transferList);
    } finally {
      msg.buf = null;
      this.transferList[0] = null as unknown as Transferable;
    }
  }
}

export interface DesktopWorkerFrameRenderedInfo {
  codec: DesktopActiveCodec;
  streamEpoch: number;
  isIdle: boolean;
  decodeMs: number;
  queueDepth: number;
  decodedFps: number;
  droppedFrames: number;
  width: number;
  height: number;
}

export interface DesktopVideoWorkerCallbacks {
  onFrameRendered?: (info: DesktopWorkerFrameRenderedInfo) => void;
  onMetrics?: (metrics: DesktopFrameMetricsPayload) => void;
  onKeyframeNeeded?: (info: { congested?: boolean; dropped?: boolean; droppedFrames?: number }) => void;
  onDecoderFailed?: (error: string) => void;
  onProtocolError?: (error: string) => void;
  onDrawJpegDone?: (info: { ok: boolean; width?: number; height?: number; error?: string }) => void;
}

/**
 * Off-main-thread Desktop V2 video decoder & OffscreenCanvas renderer client.
 * Owns a single Worker + transferred OffscreenCanvas across reconnects and exposes
 * rolling decoded FPS, dropped frames, queue depth, and decode latency stats.
 */
export class DesktopVideoWorkerClient {
  private worker: Worker | null = null;
  private attached = false;
  private disposed = false;
  private sessionSeq = 0;
  private activeSessionId = 0;
  private drawReqSeq = 0;
  private callbacks: DesktopVideoWorkerCallbacks | null = null;
  private capabilities: DesktopWorkerCapabilities | null = null;
  private readonly createWorker: () => Worker;

  private lastWidth = 0;
  private lastHeight = 0;
  private lastFrameAt = 0;
  private stats: DesktopWorkerStats = {
    decodedFps: 0,
    droppedFrames: 0,
    queueDepth: 0,
    decodeMs: 0,
  };
  // Pre-allocated scratch envelopes for 60fps worker postMessage & frame_rendered callbacks
  // (buffer references are cleared immediately after postMessage so detached ArrayBuffers are never retained).
  private readonly v2PacketMsg: { type: 'v2_packet'; sessionId: number; buf: ArrayBuffer | null } = {
    type: 'v2_packet',
    sessionId: 0,
    buf: null,
  };
  private readonly drawJpegMsg: { type: 'draw_jpeg'; reqId: number; buf: ArrayBuffer | null } = {
    type: 'draw_jpeg',
    reqId: 0,
    buf: null,
  };
  private readonly transferList: [Transferable] = [null as unknown as Transferable];
  private readonly frameRenderedScratch: DesktopWorkerFrameRenderedInfo = {
    codec: 'h264',
    streamEpoch: 0,
    isIdle: false,
    decodeMs: 0,
    queueDepth: 0,
    decodedFps: 0,
    droppedFrames: 0,
    width: 0,
    height: 0,
  };

  constructor(createWorker?: () => Worker) {
    this.createWorker =
      createWorker ??
      (() =>
        new Worker(new URL('./desktopVideoWorker.ts', import.meta.url), {
          type: 'module',
        }));
  }

  attachCanvas(canvas: HTMLCanvasElement): boolean {
    if (this.disposed) return false;
    if (this.attached && this.worker) return true;
    if (!supportsOffscreenVideoWorker()) return false;

    let offscreen: OffscreenCanvas;
    let worker: Worker;
    try {
      worker = this.createWorker();
    } catch {
      return false;
    }

    try {
      offscreen = canvas.transferControlToOffscreen();
    } catch {
      worker.terminate();
      return false;
    }

    this.worker = worker;
    this.attached = true;

    worker.onmessage = (ev: MessageEvent<DesktopWorkerToMainMessage>) => {
      this.handleWorkerMessage(ev.data);
    };
    worker.onerror = (ev: ErrorEvent) => {
      this.callbacks?.onDecoderFailed?.(ev.message || 'Desktop video worker error');
    };

    const msg: MainToDesktopWorkerMessage = { type: 'attach_canvas', canvas: offscreen };
    worker.postMessage(msg, [offscreen]);
    return true;
  }

  isAttached(): boolean {
    return this.attached && !this.disposed && this.worker !== null;
  }

  getCapabilities(): DesktopWorkerCapabilities | null {
    return this.capabilities;
  }

  startSession(codec: PreferredCodec, callbacks: DesktopVideoWorkerCallbacks): number {
    if (!this.worker || this.disposed) return 0;
    const sessionId = ++this.sessionSeq;
    this.activeSessionId = sessionId;
    this.callbacks = callbacks;
    this.lastWidth = 0;
    this.lastHeight = 0;
    this.lastFrameAt = 0;
    this.stats = {
      decodedFps: 0,
      droppedFrames: 0,
      queueDepth: 0,
      decodeMs: 0,
    };
    const msg: MainToDesktopWorkerMessage = {
      type: 'start_session',
      sessionId,
      mode: 'v2',
      codec,
    };
    this.worker.postMessage(msg);
    return sessionId;
  }

  stopSession(): void {
    if (!this.worker || this.disposed) {
      this.activeSessionId = 0;
      this.callbacks = null;
      return;
    }
    if (this.activeSessionId > 0) {
      const msg: MainToDesktopWorkerMessage = {
        type: 'stop_session',
        sessionId: this.activeSessionId,
      };
      this.worker.postMessage(msg);
    }
    this.activeSessionId = 0;
    this.callbacks = null;
  }

  /**
   * Zero-copy transfers an ArrayBuffer containing a PBV2 binary packet to the worker.
   */
  feedV2Packet(buf: ArrayBuffer): void {
    if (!this.worker || this.disposed || this.activeSessionId <= 0 || buf.byteLength === 0) {
      return;
    }
    const msg = this.v2PacketMsg;
    msg.sessionId = this.activeSessionId;
    msg.buf = buf;
    this.transferList[0] = buf;
    try {
      this.worker.postMessage(msg as MainToDesktopWorkerMessage, this.transferList);
    } finally {
      msg.buf = null;
      this.transferList[0] = null as unknown as Transferable;
    }
  }

  /**
   * Zero-copy transfers an ArrayBuffer containing raw JPEG bytes (HTTP fallback or SOI)
   * to the worker for OffscreenCanvas rendering.
   */
  drawJpeg(buf: ArrayBuffer): void {
    if (!this.worker || this.disposed || buf.byteLength === 0) return;
    const msg = this.drawJpegMsg;
    msg.reqId = ++this.drawReqSeq;
    msg.buf = buf;
    this.transferList[0] = buf;
    try {
      this.worker.postMessage(msg as MainToDesktopWorkerMessage, this.transferList);
    } finally {
      msg.buf = null;
      this.transferList[0] = null as unknown as Transferable;
    }
  }

  getStats(): DesktopWorkerStats {
    const now = performance.now();
    const stale = this.lastFrameAt === 0 || now - this.lastFrameAt > 1500;
    return {
      decodedFps: stale ? 0 : this.stats.decodedFps,
      droppedFrames: this.stats.droppedFrames,
      queueDepth: this.stats.queueDepth,
      decodeMs: this.stats.decodeMs,
    };
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.activeSessionId = 0;
    this.callbacks = null;
    const worker = this.worker;
    this.worker = null;
    this.attached = false;
    if (worker) {
      worker.onmessage = null;
      worker.onerror = null;
      worker.terminate();
    }
  }

  private handleWorkerMessage(msg: DesktopWorkerToMainMessage): void {
    if (this.disposed || !msg || typeof msg !== 'object') return;
    switch (msg.type) {
      case 'ready': {
        this.capabilities = {
          hasVideoDecoder: msg.hasVideoDecoder,
          hasCreateImageBitmap: msg.hasCreateImageBitmap,
          hasOffscreen2d: msg.hasOffscreen2d,
        };
        break;
      }
      case 'frame_metrics': {
        if (msg.sessionId !== this.activeSessionId) return;
        this.lastWidth = msg.metrics.width;
        this.lastHeight = msg.metrics.height;
        this.callbacks?.onMetrics?.(msg.metrics);
        break;
      }
      case 'frame_rendered': {
        if (msg.sessionId !== this.activeSessionId) return;
        const w = msg.width ?? this.lastWidth;
        const h = msg.height ?? this.lastHeight;
        if (w > 0) this.lastWidth = w;
        if (h > 0) this.lastHeight = h;
        this.lastFrameAt = performance.now();
        this.stats.decodedFps = msg.decodedFps;
        this.stats.droppedFrames = msg.droppedFrames;
        this.stats.queueDepth = msg.queueDepth;
        this.stats.decodeMs = msg.decodeMs;
        const onFrame = this.callbacks?.onFrameRendered;
        if (onFrame) {
          const info = this.frameRenderedScratch;
          info.codec = msg.codec;
          info.streamEpoch = msg.streamEpoch;
          info.isIdle = msg.isIdle;
          info.decodeMs = msg.decodeMs;
          info.queueDepth = msg.queueDepth;
          info.decodedFps = msg.decodedFps;
          info.droppedFrames = msg.droppedFrames;
          info.width = this.lastWidth;
          info.height = this.lastHeight;
          onFrame(info);
        }
        break;
      }
      case 'request_keyframe': {
        if (msg.sessionId !== this.activeSessionId) return;
        if (typeof msg.droppedFrames === 'number') {
          this.stats.droppedFrames = msg.droppedFrames;
        }
        this.callbacks?.onKeyframeNeeded?.({
          congested: msg.congested,
          dropped: msg.dropped,
          droppedFrames: msg.droppedFrames,
        });
        break;
      }
      case 'decoder_failed': {
        if (msg.sessionId !== this.activeSessionId) return;
        this.callbacks?.onDecoderFailed?.(msg.error);
        break;
      }
      case 'protocol_error': {
        if (msg.sessionId !== this.activeSessionId) return;
        this.callbacks?.onProtocolError?.(msg.error);
        break;
      }
      case 'draw_jpeg_done': {
        if (msg.ok) {
          if (msg.width && msg.width > 0) this.lastWidth = msg.width;
          if (msg.height && msg.height > 0) this.lastHeight = msg.height;
          this.lastFrameAt = performance.now();
        }
        this.callbacks?.onDrawJpegDone?.({
          ok: msg.ok,
          width: msg.width,
          height: msg.height,
          error: msg.error,
        });
        break;
      }
      case 'stats': {
        if (msg.sessionId !== this.activeSessionId) return;
        this.stats.decodedFps = msg.decodedFps;
        this.stats.droppedFrames = msg.droppedFrames;
        this.stats.queueDepth = msg.queueDepth;
        this.stats.decodeMs = msg.decodeMs;
        break;
      }
    }
  }
}

function bytesEqual(a: Uint8Array | null, b: Uint8Array | null): boolean {
  if (a === b) return true;
  if (!a || !b || a.byteLength !== b.byteLength) return false;
  for (let i = 0; i < a.byteLength; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

export interface V2DecodedFrameMeta {
  decodeMs: number;
  isIdle: boolean;
  streamEpoch: number;
  codec: DesktopActiveCodec;
}

export interface WebCodecsCallbacks {
  onFrame: (frame: VideoFrame, meta: V2DecodedFrameMeta) => void;
  onError: (reason: string) => void;
  onDecodeStall?: (gapMs: number, queueSize: number) => void;
  onKeyframeNeeded?: () => void;
}

const FPS_RING_CAPACITY = 256;
const FPS_WINDOW_MS = 1000;

/**
 * Manages a main-thread WebCodecs VideoDecoder lifecycle for Desktop V2 H.264/HEVC streams
 * (used as automatic fallback when OffscreenCanvas Web Worker is unavailable).
 * Automatically awaits a keyframe after configure() or discontinuity, tracks rolling
 * decode stats for QoS feedback, and reports any decode/configuration failure so the
 * caller can smoothly downgrade to JPEG.
 */
export class V2WebCodecsDecoder {
  private decoder: VideoDecoder | null = null;
  private configured = false;
  private activeCodecStr = '';
  private activeWidth = 0;
  private activeHeight = 0;
  private activeDescription: Uint8Array | null = null;
  private lastRawConfigPayload: Uint8Array | null = null;
  private waitingForKey = true;
  private lastEpoch = -1;
  private lastFrameCodec: DesktopActiveCodec = 'h264';
  private closed = false;
  private lastOutputMs = 0;
  private lastStallReportMs = 0;
  private callbacks: WebCodecsCallbacks;

  // Rolling decode stats for QoS feedback (zero-alloc fixed typed rings)
  private readonly fpsTimestamps = new Float64Array(FPS_RING_CAPACITY);
  private fpsHead = 0;
  private fpsCount = 0;
  private droppedFrames = 0;
  private lastDecodeMs = 0;
  private static readonly SUBMITTED_RING_CAPACITY = 32;
  private readonly submittedPts = new Float64Array(V2WebCodecsDecoder.SUBMITTED_RING_CAPACITY);
  private readonly submittedAt = new Float64Array(V2WebCodecsDecoder.SUBMITTED_RING_CAPACITY);
  private readonly submittedIdle = new Uint8Array(V2WebCodecsDecoder.SUBMITTED_RING_CAPACITY);
  private readonly submittedEpoch = new Uint16Array(V2WebCodecsDecoder.SUBMITTED_RING_CAPACITY);
  private readonly submittedCodec: DesktopActiveCodec[] = new Array(
    V2WebCodecsDecoder.SUBMITTED_RING_CAPACITY
  ).fill('');
  private submittedWriteIdx = 0;
  private submittedCount = 0;
  private readonly outputMetaScratch: V2DecodedFrameMeta = {
    decodeMs: 0,
    isIdle: false,
    streamEpoch: 0,
    codec: 'h264',
  };

  constructor(callbacks: WebCodecsCallbacks) {
    this.callbacks = callbacks;
  }

  private recordSubmittedTimestamp(
    ptsUs: number,
    now: number,
    isIdle: boolean,
    epoch: number,
    codec: DesktopActiveCodec
  ): void {
    const cap = V2WebCodecsDecoder.SUBMITTED_RING_CAPACITY;
    const slot = this.submittedWriteIdx;
    this.submittedPts[slot] = ptsUs;
    this.submittedAt[slot] = now;
    this.submittedIdle[slot] = isIdle ? 1 : 0;
    this.submittedEpoch[slot] = epoch & 0xffff;
    this.submittedCodec[slot] = codec;
    this.submittedWriteIdx = (slot + 1) & (cap - 1);
    if (this.submittedCount < cap) {
      this.submittedCount++;
    }
  }

  private takeSubmittedSlot(ptsUs: number): number {
    const count = this.submittedCount;
    if (count === 0) return -1;
    const cap = V2WebCodecsDecoder.SUBMITTED_RING_CAPACITY;
    const mask = cap - 1;
    // Scan backward from most recent to oldest (typically matches within 1-3 frames)
    for (let i = 1; i <= count; i++) {
      const idx = (this.submittedWriteIdx - i) & mask;
      if (this.submittedPts[idx] === ptsUs && this.submittedAt[idx] >= 0) {
        return idx;
      }
    }
    return -1;
  }

  private evictStaleFpsTimestamps(now: number): void {
    const cutoff = now - FPS_WINDOW_MS;
    while (this.fpsCount > 0 && this.fpsTimestamps[this.fpsHead] < cutoff) {
      this.fpsHead = (this.fpsHead + 1) % FPS_RING_CAPACITY;
      this.fpsCount--;
    }
  }

  private recordOutputFrame(now: number, timestamp: number): V2DecodedFrameMeta {
    const meta = this.outputMetaScratch;
    const slot = this.takeSubmittedSlot(timestamp);
    if (slot >= 0) {
      const t0 = this.submittedAt[slot];
      this.submittedAt[slot] = -1;
      const decodeMs = Math.max(0, now - t0);
      this.lastDecodeMs = decodeMs;
      meta.decodeMs = decodeMs;
      meta.isIdle = this.submittedIdle[slot] === 1;
      meta.streamEpoch = this.submittedEpoch[slot];
      meta.codec = this.submittedCodec[slot] || this.lastFrameCodec;
    } else {
      meta.decodeMs = -1;
      meta.isIdle = false;
      meta.streamEpoch = this.lastEpoch > 0 ? this.lastEpoch : 0;
      meta.codec = this.lastFrameCodec;
    }
    this.evictStaleFpsTimestamps(now);
    if (this.fpsCount === FPS_RING_CAPACITY) {
      this.fpsHead = (this.fpsHead + 1) % FPS_RING_CAPACITY;
      this.fpsCount--;
    }
    const writeIdx = (this.fpsHead + this.fpsCount) % FPS_RING_CAPACITY;
    this.fpsTimestamps[writeIdx] = now;
    this.fpsCount++;
    return meta;
  }

  private ensureDecoder(): VideoDecoder | null {
    if (this.closed || typeof VideoDecoder === 'undefined') return null;
    if (this.decoder && this.decoder.state !== 'closed') {
      return this.decoder;
    }
    try {
      this.decoder = new VideoDecoder({
        output: (frame: VideoFrame) => {
          if (this.closed) {
            frame.close();
            return;
          }
          const now = performance.now();
          const meta = this.recordOutputFrame(now, frame.timestamp);
          if (this.lastOutputMs > 0) {
            const gapMs = now - this.lastOutputMs;
            if (gapMs >= 250 && now - this.lastStallReportMs >= 3000) {
              this.lastStallReportMs = now;
              this.callbacks.onDecodeStall?.(Math.round(gapMs), this.decoder?.decodeQueueSize ?? 0);
            }
          }
          this.lastOutputMs = now;
          this.callbacks.onFrame(frame, meta);
        },
        error: (err: DOMException) => {
          if (!this.closed) {
            this.callbacks.onError(err?.message || 'VideoDecoder runtime error');
          }
        },
      });
      return this.decoder;
    } catch (err) {
      this.callbacks.onError(err instanceof Error ? err.message : 'Failed to initialize VideoDecoder');
      return null;
    }
  }

  isConfigured(): boolean {
    return !this.closed && this.configured && this.decoder !== null && this.decoder.state === 'configured';
  }

  getDecoder(): VideoDecoder | null {
    return this.decoder;
  }

  markNeedKeyframe(): void {
    this.waitingForKey = true;
  }

  /**
   * Synchronous zero-allocation fast path for periodic identical MSG_CODEC_CONFIG
   * packets: returns true when the incoming raw payload and header dimensions match
   * the already-configured decoder, updating streamEpoch in place without allocating
   * a Promise, header snapshot, or TextDecoder string.
   */
  matchesActiveConfig(header: V2FrameHeader, payload: Uint8Array): boolean {
    if (
      this.closed ||
      !this.configured ||
      !this.decoder ||
      this.decoder.state !== 'configured' ||
      this.activeWidth !== header.width ||
      this.activeHeight !== header.height ||
      !bytesEqual(this.lastRawConfigPayload, payload)
    ) {
      return false;
    }
    if (header.streamEpoch !== this.lastEpoch) {
      this.lastEpoch = header.streamEpoch;
      this.waitingForKey = true;
    }
    return true;
  }

  async configure(header: V2FrameHeader, payload: Uint8Array): Promise<boolean> {
    if (this.closed) return false;
    const cfg = parseV2CodecConfigView(payload);
    if (!cfg) {
      this.callbacks.onError('Malformed V2 codec config payload');
      return false;
    }

    const decoder = this.ensureDecoder();
    if (!decoder) return false;

    // Fast path: skip redundant description copy, isConfigSupported() IPC, and hardware
    // decoder reset when the incoming codec config matches the already-active configuration.
    if (
      this.configured &&
      decoder.state === 'configured' &&
      this.activeCodecStr === cfg.codecStr &&
      this.activeWidth === header.width &&
      this.activeHeight === header.height &&
      bytesEqual(this.activeDescription, cfg.description)
    ) {
      if (header.streamEpoch !== this.lastEpoch) {
        this.lastEpoch = header.streamEpoch;
        this.waitingForKey = true;
      }
      return true;
    }

    const ownedDescription = cfg.description.slice();
    const baseConfig: VideoDecoderConfig = {
      codec: cfg.codecStr,
      codedWidth: header.width,
      codedHeight: header.height,
      optimizeForLatency: true,
      hardwareAcceleration: 'prefer-hardware',
    };
    if (ownedDescription.byteLength > 0) {
      baseConfig.description = ownedDescription;
    }

    try {
      let chosenConfig = baseConfig;
      const hwCheck = await VideoDecoder.isConfigSupported(baseConfig);
      if (!hwCheck.supported) {
        const swConfig: VideoDecoderConfig = {
          ...baseConfig,
          hardwareAcceleration: 'no-preference',
        };
        const swCheck = await VideoDecoder.isConfigSupported(swConfig);
        if (!swCheck.supported) {
          this.callbacks.onError(`Unsupported WebCodecs config: ${cfg.codecStr}`);
          return false;
        }
        chosenConfig = swConfig;
      }

      if (this.closed) return false;
      decoder.configure(chosenConfig);
      this.configured = true;
      this.activeCodecStr = cfg.codecStr;
      this.activeWidth = header.width;
      this.activeHeight = header.height;
      this.activeDescription = ownedDescription;
      this.lastRawConfigPayload = payload.slice();
      this.lastFrameCodec = codecByteToName(header.codec) || this.lastFrameCodec;
      this.waitingForKey = true;
      this.lastEpoch = header.streamEpoch;
      return true;
    } catch (err) {
      this.callbacks.onError(err instanceof Error ? err.message : 'VideoDecoder configure failed');
      return false;
    }
  }

  decode(header: V2FrameHeader, payload: Uint8Array): void {
    if (this.closed || !this.configured || !this.decoder || this.decoder.state !== 'configured') {
      return;
    }
    if (payload.byteLength === 0) return;

    const isKey = (header.flags & FLAG_KEY) !== 0;
    const isDiscontinuity = (header.flags & FLAG_DISCONTINUITY) !== 0;
    const isIdle = (header.flags & FLAG_IDLE_HEARTBEAT) !== 0;

    if (header.streamEpoch !== this.lastEpoch || isDiscontinuity) {
      this.lastEpoch = header.streamEpoch;
      this.waitingForKey = true;
    }

    if (this.waitingForKey) {
      if (!isKey) {
        this.droppedFrames += 1;
        return;
      }
      this.waitingForKey = false;
    }

    // Drop delta frames if decode queue backs up to keep interactive latency minimal.
    // Once a delta frame is dropped, mark waitingForKey so subsequent orphan P-frames
    // don't corrupt decode or stall until the next IDR, and signal for a keyframe.
    if (!isKey && this.decoder.decodeQueueSize > 3) {
      this.droppedFrames += 1;
      this.waitingForKey = true;
      this.callbacks.onKeyframeNeeded?.();
      return;
    }

    const frameCodec = codecByteToName(header.codec) || this.lastFrameCodec;
    this.lastFrameCodec = frameCodec;
    this.recordSubmittedTimestamp(header.ptsUs, performance.now(), isIdle, header.streamEpoch, frameCodec);

    try {
      const chunk = new EncodedVideoChunk({
        type: isKey ? 'key' : 'delta',
        timestamp: header.ptsUs,
        data: payload,
      });
      this.decoder.decode(chunk);
    } catch (err) {
      const slot = this.takeSubmittedSlot(header.ptsUs);
      if (slot >= 0) this.submittedAt[slot] = -1;
      this.callbacks.onError(err instanceof Error ? err.message : 'VideoDecoder decode failed');
    }
  }

  getQueueSize(): number {
    return this.decoder?.decodeQueueSize ?? 0;
  }

  getStats(): DesktopWorkerStats {
    this.evictStaleFpsTimestamps(performance.now());
    const decodedFps = Math.round(((this.fpsCount * 1000) / FPS_WINDOW_MS) * 10) / 10;
    return {
      decodedFps,
      droppedFrames: this.droppedFrames,
      queueDepth: this.decoder?.decodeQueueSize ?? 0,
      decodeMs: this.lastDecodeMs,
    };
  }

  close(): void {
    this.closed = true;
    this.configured = false;
    this.activeCodecStr = '';
    this.activeWidth = 0;
    this.activeHeight = 0;
    this.activeDescription = null;
    this.lastRawConfigPayload = null;
    this.submittedWriteIdx = 0;
    this.submittedCount = 0;
    const dec = this.decoder;
    this.decoder = null;
    if (dec) {
      queueMicrotask(() => {
        try {
          if (dec.state !== 'closed') {
            dec.close();
          }
        } catch {
          // ignore close errors
        }
      });
    }
  }
}
