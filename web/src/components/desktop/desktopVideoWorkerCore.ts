// GENERATED FROM pebble-kit/sdk/web/desktopVideoWorkerCore.ts
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-web-desktop.sh to update.

/**
 * Shared Web/Wails Off-Main-Thread Desktop Video Worker Core & Fast Input Encoders
 *
 * Reusable across bot-hub/web and pebble-remote-desktop/web:
 * - Zero-allocation strict V2 binary frame parser (`parseDesktopV2FrameHot`)
 * - OffscreenCanvas + WebCodecs VideoDecoder (H.264/HEVC) + StillJPEG (`createImageBitmap`)
 *   worker handler (`createDesktopVideoWorkerHandler`) with frame-drop, keyframe-wait,
 *   IDR catch-up, and rolling stats (`decodedFps`, `droppedFrames`, `queueDepth`, `decodeMs`)
 * - Zero-allocation fast-path control JSON encoders and canvas coordinate normalization
 */

import {
  DESKTOP_V2_HEADER_SIZE,
  DesktopV2Codec,
  DesktopV2Flag,
  DesktopV2MsgType,
  codecByteToName,
  createV2FrameHeader,
  parseDesktopV2CodecConfig,
  parseDesktopV2Packet,
  parseV2FrameInto,
  validateAvccAccessUnit,
  type DesktopActiveCodec,
  type DesktopV2CodecConfig,
  type PreferredCodec,
  type V2FrameHeader,
} from './desktopV2WireCore.ts';

// ---------------------------------------------------------------------------
// Zero-allocation V2 hot-path parser
// ---------------------------------------------------------------------------

/**
 * Zero-allocation strict hot-path parser for 60fps+ Desktop V2 frames.
 * Populates `out` in place via `parseV2FrameInto` and enforces the same strict
 * invariants as `parseDesktopV2Packet` (msgType, codec, StillJPEG/JPEG pairing,
 * non-zero dimensions, exact payload length, and AVCC/HVCC NAL framing).
 * On malformed packets it delegates to `parseDesktopV2Packet` to throw the exact
 * `DesktopV2ProtocolError`.
 */
export function parseDesktopV2FrameHot(
  input: ArrayBuffer | Uint8Array,
  out: V2FrameHeader
): Uint8Array {
  const payload = parseV2FrameInto(input, out);
  const byteLength = input.byteLength;
  if (
    payload !== null &&
    (out.msgType === DesktopV2MsgType.VideoFrame ||
      out.msgType === DesktopV2MsgType.CodecConfig ||
      out.msgType === DesktopV2MsgType.StillJPEG) &&
    (out.codec === DesktopV2Codec.H264 ||
      out.codec === DesktopV2Codec.HEVC ||
      out.codec === DesktopV2Codec.JPEG) &&
    (out.msgType === DesktopV2MsgType.StillJPEG) ===
      (out.codec === DesktopV2Codec.JPEG) &&
    out.width > 0 &&
    out.height > 0 &&
    byteLength === DESKTOP_V2_HEADER_SIZE + out.payloadLen &&
    (out.msgType !== DesktopV2MsgType.VideoFrame ||
      validateAvccAccessUnit(payload))
  ) {
    return payload;
  }
  return parseDesktopV2Packet(input).payload;
}

// ---------------------------------------------------------------------------
// Zero-allocation coordinate normalization & fast-path control JSON encoders
// ---------------------------------------------------------------------------

export interface CanvasRectLike {
  left: number;
  top: number;
  width: number;
  height: number;
}

export interface NormalizedPoint {
  x: number;
  y: number;
}

/**
 * Normalizes pointer coordinates against a canvas rect to [0, 1] rounded to 5 decimals
 * into a reusable output object (zero heap allocations on 120Hz mouse_move/wheel hot paths).
 */
export function normalizeCanvasCoordsInto(
  clientX: number,
  clientY: number,
  rect: CanvasRectLike,
  out: NormalizedPoint
): boolean {
  if (!rect.width || !rect.height) return false;
  let x = (clientX - rect.left) / rect.width;
  let y = (clientY - rect.top) / rect.height;
  if (x < 0) x = 0;
  else if (x > 1) x = 1;
  if (y < 0) y = 0;
  else if (y > 1) y = 1;
  out.x = Math.round(x * 100000) / 100000;
  out.y = Math.round(y * 100000) / 100000;
  return true;
}

/**
 * Normalizes pointer coordinates against a canvas rect to [0, 1] rounded to 5 decimals
 * using pure arithmetic (zero string allocations).
 */
export function normalizeCanvasCoords(
  clientX: number,
  clientY: number,
  rect: CanvasRectLike
): NormalizedPoint | null {
  const out: NormalizedPoint = { x: 0, y: 0 };
  return normalizeCanvasCoordsInto(clientX, clientY, rect, out) ? out : null;
}

function escapeJsonStringFast(s: string): string {
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c === 34 || c === 92 || c < 32) {
      return JSON.stringify(s);
    }
  }
  return `"${s}"`;
}

/**
 * Fast-path JSON encoder for high-frequency mouse_move control messages without
 * intermediate object spread or JSON.stringify reflection.
 */
export function encodeMouseMoveControl(id: number, nx: number, ny: number): string {
  return `{"id":${id},"type":"mouse_move","nx":${nx},"ny":${ny}}`;
}

export type DesktopScrollUnit = 'pixel' | 'line';

/**
 * Fast-path JSON encoder for high-frequency mouse_wheel control messages without
 * intermediate object spread or JSON.stringify reflection.
 * Always writes Web-direction deltas to `dx`/`dy` (never legacy `deltaX`/`deltaY`)
 * alongside explicit `scrollUnit` (`"pixel"` or `"line"`).
 */
export function encodeMouseWheelControl(
  id: number,
  nx: number | undefined,
  ny: number | undefined,
  dx: number,
  dy: number,
  scrollUnit: DesktopScrollUnit = 'pixel'
): string {
  const unit: DesktopScrollUnit = scrollUnit === 'line' ? 'line' : 'pixel';
  if (nx !== undefined && ny !== undefined) {
    return `{"id":${id},"type":"mouse_wheel","nx":${encodeJsonNumberFast(nx)},"ny":${encodeJsonNumberFast(ny)},"dx":${encodeJsonNumberFast(dx)},"dy":${encodeJsonNumberFast(dy)},"scrollUnit":"${unit}"}`;
  }
  return `{"id":${id},"type":"mouse_wheel","dx":${encodeJsonNumberFast(dx)},"dy":${encodeJsonNumberFast(dy)},"scrollUnit":"${unit}"}`;
}

/**
 * Fast-path JSON encoder for flat Desktop V2 pinch gesture control messages
 * (`{"id":...,"type":"gesture","gesture":"pinch",...}`).
 */
export function encodePinchGestureControl(
  id: number,
  nx: number | undefined,
  ny: number | undefined,
  scale: number,
  phase?: string
): string {
  let out = `{"id":${id},"type":"gesture","gesture":"pinch"`;
  if (nx !== undefined && ny !== undefined) {
    out += `,"nx":${encodeJsonNumberFast(nx)},"ny":${encodeJsonNumberFast(ny)}`;
  }
  out += `,"scale":${encodeJsonNumberFast(scale)}`;
  if (phase !== undefined && phase !== '') {
    out += `,"phase":${escapeJsonStringFast(phase)}`;
  }
  return out + '}';
}

/**
 * Fast-path JSON encoder for mouse_down / mouse_up control messages without
 * intermediate object spread or JSON.stringify reflection.
 */
export function encodeMouseButtonControl(
  id: number,
  type: 'mouse_down' | 'mouse_up',
  nx: number,
  ny: number,
  button: 'left' | 'middle' | 'right' | 'back' | 'forward'
): string {
  return `{"id":${id},"type":"${type}","nx":${nx},"ny":${ny},"button":"${button}"}`;
}

/**
 * Fast-path JSON encoder for key_down / key_up control messages without
 * intermediate object spread or JSON.stringify reflection on common keys.
 */
export function encodeKeyControl(
  id: number,
  type: 'key_down' | 'key_up',
  key: string,
  code: string,
  shift: boolean,
  ctrl: boolean,
  alt: boolean,
  meta: boolean
): string {
  return `{"id":${id},"type":"${type}","key":${escapeJsonStringFast(key)},"code":${escapeJsonStringFast(code)},"shift":${shift},"ctrl":${ctrl},"alt":${alt},"meta":${meta}}`;
}

/**
 * Fast-path JSON encoder for zero-argument control messages (`release_all`, `clipboard_get`, `lock_screen`)
 * without intermediate object spread or `JSON.stringify`.
 */
export function encodeSimpleControl(id: number, type: string): string {
  return `{"id":${id},"type":${escapeJsonStringFast(type)}}`;
}

/**
 * Fast-path JSON encoder for single-text-payload control messages (`clipboard_set`, `type_text`)
 * without intermediate object spread or `JSON.stringify` reflection on common ASCII strings.
 */
export function encodeTextControl(id: number, type: string, text: string): string {
  return `{"id":${id},"type":${escapeJsonStringFast(type)},"text":${escapeJsonStringFast(text)}}`;
}

/**
 * Fast-path JSON encoder for WebSocket heartbeat `ping` control/video messages.
 * Always carries local `clientTs` (and optional `seq`) alongside legacy `ts` so
 * servers echo `clientTs` back for skew-free same-source RTT calculation.
 */
export function encodePingControl(ts: number, seq?: number, clientTs: number = ts): string {
  let out = `{"type":"ping","ts":${ts}`;
  if (seq !== undefined && seq > 0) {
    out += `,"seq":${seq}`;
  }
  if (clientTs > 0) {
    out += `,"clientTs":${clientTs}`;
  }
  return out + '}';
}

/**
 * Shape of a wrapped Desktop V2 control input event (`{"type":"input","id":...,"event":{...}}`).
 */
export interface WrappedDesktopInputEventLike {
  kind: string;
  nx?: number;
  ny?: number;
  x?: number;
  y?: number;
  button?: string;
  clickCount?: number;
  dx?: number;
  dy?: number;
  scrollUnit?: DesktopScrollUnit;
  relative?: boolean;
  gesture?: string;
  scale?: number;
  phase?: string;
  momentumPhase?: string;
  pressure?: number;
  tiltX?: number;
  tiltY?: number;
  pointerType?: string;
  key?: string;
  code?: string;
  shift?: boolean;
  ctrl?: boolean;
  alt?: boolean;
  meta?: boolean;
  repeat?: boolean;
  text?: string;
  windowId?: string;
  app?: string;
}

function encodeJsonNumberFast(n: number): string {
  return Number.isFinite(n) ? `${n}` : 'null';
}

/**
 * Zero-allocation fast-path JSON encoder for wrapped `mouse_move` input events
 * (`{"type":"input","id":...,"event":{"kind":"move","nx":...,"ny":...}}`).
 */
export function encodeWrappedMouseMoveControl(
  id: number,
  nx: number,
  ny: number,
  pointerType?: string
): string {
  if (pointerType !== undefined) {
    return `{"type":"input","id":${id},"event":{"kind":"move","nx":${encodeJsonNumberFast(nx)},"ny":${encodeJsonNumberFast(ny)},"pointerType":${escapeJsonStringFast(pointerType)}}}`;
  }
  return `{"type":"input","id":${id},"event":{"kind":"move","nx":${encodeJsonNumberFast(nx)},"ny":${encodeJsonNumberFast(ny)}}}`;
}

/**
 * Zero-allocation fast-path JSON encoder for wrapped relative pointer move input events
 * (`{"type":"input","id":...,"event":{"kind":"move","relative":true,"dx":...,"dy":...}}`).
 */
export function encodeWrappedRelativeMoveControl(
  id: number,
  dx: number,
  dy: number,
  pointerType?: string
): string {
  if (pointerType !== undefined) {
    return `{"type":"input","id":${id},"event":{"kind":"move","dx":${encodeJsonNumberFast(dx)},"dy":${encodeJsonNumberFast(dy)},"relative":true,"pointerType":${escapeJsonStringFast(pointerType)}}}`;
  }
  return `{"type":"input","id":${id},"event":{"kind":"move","dx":${encodeJsonNumberFast(dx)},"dy":${encodeJsonNumberFast(dy)},"relative":true}}`;
}

/**
 * Zero-allocation fast-path JSON encoder for wrapped `wheel` input events
 * (`{"type":"input","id":...,"event":{"kind":"wheel",...}}`).
 */
export function encodeWrappedMouseWheelControl(
  id: number,
  dx: number,
  dy: number,
  nx?: number,
  ny?: number,
  scrollUnit?: DesktopScrollUnit,
  phase?: string,
  momentumPhase?: string
): string {
  let out = `{"type":"input","id":${id},"event":{"kind":"wheel"`;
  if (nx !== undefined && ny !== undefined) {
    out += `,"nx":${encodeJsonNumberFast(nx)},"ny":${encodeJsonNumberFast(ny)}`;
  }
  out += `,"dx":${encodeJsonNumberFast(dx)},"dy":${encodeJsonNumberFast(dy)}`;
  if (scrollUnit !== undefined) {
    out += `,"scrollUnit":${escapeJsonStringFast(scrollUnit)}`;
  }
  if (phase !== undefined && phase !== '') {
    out += `,"phase":${escapeJsonStringFast(phase)}`;
  }
  if (momentumPhase !== undefined && momentumPhase !== '') {
    out += `,"momentumPhase":${escapeJsonStringFast(momentumPhase)}`;
  }
  return out + '}}';
}

/**
 * Zero-allocation fast-path JSON encoder for wrapped pinch gesture input events
 * (`{"type":"input","id":...,"event":{"kind":"gesture","gesture":"pinch",...}}`).
 */
export function encodeWrappedPinchGestureControl(
  id: number,
  scale: number,
  nx?: number,
  ny?: number,
  phase?: string
): string {
  let out = `{"type":"input","id":${id},"event":{"kind":"gesture","gesture":"pinch","scale":${encodeJsonNumberFast(scale)}`;
  if (nx !== undefined && ny !== undefined) {
    out += `,"nx":${encodeJsonNumberFast(nx)},"ny":${encodeJsonNumberFast(ny)}`;
  }
  if (phase !== undefined && phase !== '') {
    out += `,"phase":${escapeJsonStringFast(phase)}`;
  }
  return out + '}}';
}

/**
 * Zero-allocation fast-path JSON encoder for wrapped pointer button input events
 * (`down`, `up`, `click`, `double_click`, `right_click`).
 */
export function encodeWrappedMouseButtonControl(
  id: number,
  kind: 'down' | 'up' | 'click' | 'double_click' | 'right_click',
  nx: number,
  ny: number,
  button?: string
): string {
  if (button !== undefined) {
    return `{"type":"input","id":${id},"event":{"kind":"${kind}","nx":${encodeJsonNumberFast(nx)},"ny":${encodeJsonNumberFast(ny)},"button":${escapeJsonStringFast(button)}}}`;
  }
  return `{"type":"input","id":${id},"event":{"kind":"${kind}","nx":${encodeJsonNumberFast(nx)},"ny":${encodeJsonNumberFast(ny)}}}`;
}

/**
 * Zero-allocation fast-path JSON encoder for wrapped keyboard input events
 * (`keydown`, `keyup`, `key`).
 */
export function encodeWrappedKeyControl(
  id: number,
  kind: 'keydown' | 'keyup' | 'key',
  key: string,
  code: string,
  shift = false,
  ctrl = false,
  alt = false,
  meta = false,
  repeat = false
): string {
  let out = `{"type":"input","id":${id},"event":{"kind":"${kind}","key":${escapeJsonStringFast(key)},"code":${escapeJsonStringFast(code)},"shift":${shift},"ctrl":${ctrl},"alt":${alt},"meta":${meta}`;
  if (repeat) out += ',"repeat":true';
  return out + '}}';
}

/**
 * Fast-path JSON encoder for any wrapped Desktop V2 control input envelope
 * (`{"type":"input","id":...,"event":{...}}`), avoiding `JSON.stringify` reflection
 * and intermediate envelope object allocation on 60-120Hz mouse/wheel/key hot paths.
 */
export function encodeWrappedInputEventControl(
  id: number,
  event: WrappedDesktopInputEventLike
): string {
  let out = `{"type":"input","id":${id},"event":{"kind":${escapeJsonStringFast(event.kind)}`;
  if (event.nx !== undefined) out += `,"nx":${encodeJsonNumberFast(event.nx)}`;
  if (event.ny !== undefined) out += `,"ny":${encodeJsonNumberFast(event.ny)}`;
  if (event.x !== undefined) out += `,"x":${encodeJsonNumberFast(event.x)}`;
  if (event.y !== undefined) out += `,"y":${encodeJsonNumberFast(event.y)}`;
  if (event.button !== undefined) out += `,"button":${escapeJsonStringFast(event.button)}`;
  if (event.clickCount !== undefined) out += `,"clickCount":${encodeJsonNumberFast(event.clickCount)}`;
  if (event.dx !== undefined) out += `,"dx":${encodeJsonNumberFast(event.dx)}`;
  if (event.dy !== undefined) out += `,"dy":${encodeJsonNumberFast(event.dy)}`;
  if (event.scrollUnit !== undefined) out += `,"scrollUnit":${escapeJsonStringFast(event.scrollUnit)}`;
  if (event.relative !== undefined) out += `,"relative":${event.relative}`;
  if (event.gesture !== undefined) out += `,"gesture":${escapeJsonStringFast(event.gesture)}`;
  if (event.scale !== undefined) out += `,"scale":${encodeJsonNumberFast(event.scale)}`;
  if (event.phase !== undefined) out += `,"phase":${escapeJsonStringFast(event.phase)}`;
  if (event.momentumPhase !== undefined) out += `,"momentumPhase":${escapeJsonStringFast(event.momentumPhase)}`;
  if (event.pressure !== undefined) out += `,"pressure":${encodeJsonNumberFast(event.pressure)}`;
  if (event.tiltX !== undefined) out += `,"tiltX":${encodeJsonNumberFast(event.tiltX)}`;
  if (event.tiltY !== undefined) out += `,"tiltY":${encodeJsonNumberFast(event.tiltY)}`;
  if (event.pointerType !== undefined) out += `,"pointerType":${escapeJsonStringFast(event.pointerType)}`;
  if (event.key !== undefined) out += `,"key":${escapeJsonStringFast(event.key)}`;
  if (event.code !== undefined) out += `,"code":${escapeJsonStringFast(event.code)}`;
  if (event.shift !== undefined) out += `,"shift":${event.shift}`;
  if (event.ctrl !== undefined) out += `,"ctrl":${event.ctrl}`;
  if (event.alt !== undefined) out += `,"alt":${event.alt}`;
  if (event.meta !== undefined) out += `,"meta":${event.meta}`;
  if (event.repeat !== undefined) out += `,"repeat":${event.repeat}`;
  if (event.text !== undefined) out += `,"text":${escapeJsonStringFast(event.text)}`;
  if (event.windowId !== undefined) out += `,"windowId":${escapeJsonStringFast(event.windowId)}`;
  if (event.app !== undefined) out += `,"app":${escapeJsonStringFast(event.app)}`;
  return out + '}}';
}

function parseJsonUintFieldFast(raw: string, needle: string): number | undefined {
  const idx = raw.indexOf(needle);
  if (idx < 0) return undefined;
  let pos = idx + needle.length;
  const len = raw.length;
  while (pos < len) {
    const c = raw.charCodeAt(pos);
    if (c === 32 || c === 9 || c === 10 || c === 13) {
      pos++;
      continue;
    }
    break;
  }
  if (pos >= len) return undefined;
  const first = raw.charCodeAt(pos);
  if (first < 48 || first > 57) return undefined;
  let val = first - 48;
  pos++;
  while (pos < len) {
    const c = raw.charCodeAt(pos);
    if (c < 48 || c > 57) break;
    val = val * 10 + (c - 48);
    pos++;
  }
  return val;
}

export interface ParsedPongFields {
  seq?: number;
  clientTs?: number;
  serverTs?: number;
}

/**
 * Zero-allocation fast-path parser for `{"type":"pong","ts":...,"seq":...,"clientTs":...}`
 * heartbeat frames, strictly separating server-echoed `clientTs` from host wall-clock `ts`.
 */
export function parsePongFieldsFast(raw: string): ParsedPongFields | null {
  if (!raw.includes('"pong"')) return null;
  if (raw.indexOf('"type":"pong"') === -1 && raw.indexOf('"type": "pong"') === -1) {
    return null;
  }
  const seq = parseJsonUintFieldFast(raw, '"seq":');
  const clientTs = parseJsonUintFieldFast(raw, '"clientTs":');
  const serverTs = parseJsonUintFieldFast(raw, '"ts":');
  return { seq, clientTs, serverTs };
}

/**
 * Zero-allocation fast-path parser for `{"type":"pong","ts":...,"clientTs":...}` heartbeat frames,
 * returning echoed `clientTs` when present (falling back to `ts`, or 0 if neither is numeric),
 * or null for non-pong payloads.
 */
export function parsePongTsFast(raw: string): number | null {
  const parsed = parsePongFieldsFast(raw);
  if (!parsed) return null;
  if (parsed.clientTs !== undefined) return parsed.clientTs;
  if (parsed.serverTs !== undefined) return parsed.serverTs;
  return 0;
}

/**
 * Computes true round-trip latency (ms) from a parsed `pong` frame using same-source local clocks:
 * 1. Echoed `clientTs` (`nowMs - clientTs`) when present (immune to host↔client clock skew).
 * 2. Local `fallbackSentMs` (`nowMs - fallbackSentMs`) only when a legacy server omits `clientTs`.
 * Never subtracts host wall-clock `serverTs` from client time, and returns `null` until a valid
 * sample is measured so UI surfaces display `—`/`--` instead of `0 ms`.
 */
export function computePongRttMs(
  pong: ParsedPongFields,
  nowMs: number,
  fallbackSentMs?: number | null,
  maxPlausibleMs = 60_000
): number | null {
  if (pong.clientTs !== undefined && pong.clientTs > 0) {
    const diff = nowMs - pong.clientTs;
    return Number.isFinite(diff) && diff >= 0 && diff <= maxPlausibleMs ? diff : null;
  }
  if (fallbackSentMs != null && fallbackSentMs > 0) {
    const diff = nowMs - fallbackSentMs;
    return Number.isFinite(diff) && diff >= 0 && diff <= maxPlausibleMs ? diff : null;
  }
  return null;
}

/**
 * Bounded per-connection ping/pong RTT tracker for Web/Wails video & control WebSockets.
 * Supports immediate first ping on open (zero initial delay), monotonic `seq` matching,
 * `clientTs` same-source clock delta, and FIFO fallback for legacy servers without `clientTs`.
 */
export class DesktopPingRttTracker {
  private static readonly MAX_ENTRIES = 64;
  private static readonly MAX_AGE_MS = 30_000;
  private seq = 0;
  private pending = new Map<number, number>();
  private currentRttMs: number | null = null;

  get rttMs(): number | null {
    return this.currentRttMs;
  }

  reset(): void {
    this.seq = 0;
    this.pending.clear();
    this.currentRttMs = null;
  }

  /**
   * Builds the next `ping` payload (including `seq` and `clientTs`) and records its
   * local monotonic send timestamp. Call immediately in `ws.onopen` before scheduling
   * the periodic heartbeat timer.
   */
  nextPing(
    nowMonoMs: number = typeof performance !== 'undefined' ? performance.now() : Date.now(),
    wallMs: number = Date.now()
  ): { seq: number; clientTs: number; payload: string } {
    this.prune(nowMonoMs);
    this.seq += 1;
    const seq = this.seq;
    this.pending.set(seq, nowMonoMs);
    if (this.pending.size > DesktopPingRttTracker.MAX_ENTRIES) {
      const oldestKey = this.pending.keys().next().value;
      if (oldestKey !== undefined) {
        this.pending.delete(oldestKey);
      }
    }
    const clientTs = Math.round(wallMs);
    return {
      seq,
      clientTs,
      payload: encodePingControl(clientTs, seq, clientTs),
    };
  }

  /**
   * Processes an incoming `pong` frame and returns the measured RTT in ms, or `null`
   * if the frame is not a `pong` or yields no valid local-clock sample.
   */
  handlePong(
    raw: string,
    nowMonoMs: number = typeof performance !== 'undefined' ? performance.now() : Date.now(),
    wallMs: number = Date.now()
  ): number | null {
    const pong = parsePongFieldsFast(raw);
    if (!pong) return null;
    this.prune(nowMonoMs);

    let measured: number | null = null;
    if (pong.seq !== undefined && this.pending.has(pong.seq)) {
      const sentMono = this.pending.get(pong.seq)!;
      this.pending.delete(pong.seq);
      const diff = nowMonoMs - sentMono;
      if (Number.isFinite(diff) && diff >= 0 && diff <= 60_000) {
        measured = Math.round(diff);
      }
    } else if (pong.clientTs !== undefined) {
      const diff = computePongRttMs(pong, wallMs);
      if (diff !== null) {
        measured = Math.round(diff);
      }
    } else if (this.pending.size > 0) {
      // Legacy server fallback: FIFO match oldest pending ping using local monotonic clock.
      const oldestKey = this.pending.keys().next().value;
      if (oldestKey !== undefined) {
        const sentMono = this.pending.get(oldestKey)!;
        this.pending.delete(oldestKey);
        const diff = nowMonoMs - sentMono;
        if (Number.isFinite(diff) && diff >= 0 && diff <= 60_000) {
          measured = Math.round(diff);
        }
      }
    }

    if (measured !== null) {
      this.currentRttMs = measured;
    }
    return measured;
  }

  private prune(nowMonoMs: number): void {
    if (this.pending.size === 0) return;
    const cutoff = nowMonoMs - DesktopPingRttTracker.MAX_AGE_MS;
    for (const [k, sent] of this.pending) {
      if (sent < cutoff) {
        this.pending.delete(k);
      } else {
        break;
      }
    }
  }
}

/**
 * Zero-allocation fast-path parser for high-frequency control WS "input_ack" frames.
 * Returns the numeric ackId/id (or -1 if input_ack has no numeric id) when the payload
 * is a pure input_ack, or undefined when callers should fall back to JSON.parse.
 */
export function parseInputAckIdFast(raw: string): number | undefined {
  if (!raw.includes('"input_ack"') || raw.includes('"clipboard_data"')) {
    return undefined;
  }
  const ackId = parseJsonUintFieldFast(raw, '"ackId":');
  if (ackId !== undefined) return ackId;
  const id = parseJsonUintFieldFast(raw, '"id":');
  if (id !== undefined) return id;
  return -1;
}

/**
 * Zero-allocation fast check for string messages arriving on the video WebSocket.
 */
export function isRelevantVideoTextMessage(raw: string): boolean {
  if (raw.length < 10) return false;
  return raw.indexOf('"ready"') !== -1 || raw.indexOf('"error"') !== -1;
}

/**
 * Zero-allocation fast parser for `{"type":"ready","codec":"hevc"|"h264"|"jpeg"}`
 * text messages on the video WebSocket, avoiding `JSON.parse`.
 */
export function parseVideoReadyCodecFast(raw: string): PreferredCodec | null {
  if (raw.indexOf('"ready"') === -1) return null;
  const codecKeyIdx = raw.indexOf('"codec"');
  if (codecKeyIdx < 0) return null;
  let pos = codecKeyIdx + 7;
  const len = raw.length;
  while (pos < len) {
    const c = raw.charCodeAt(pos);
    if (c === 32 || c === 9 || c === 10 || c === 13 || c === 58) {
      pos++;
      continue;
    }
    break;
  }
  if (pos >= len || raw.charCodeAt(pos) !== 34) return null;
  const start = pos + 1;
  const end = raw.indexOf('"', start);
  if (end < 0) return null;
  if (end - start !== 4) return null;
  const rawCodec = raw.slice(start, end);
  if (rawCodec === 'hevc' || rawCodec === 'HEVC') return 'hevc';
  if (rawCodec === 'h264' || rawCodec === 'H264') return 'h264';
  if (rawCodec === 'jpeg' || rawCodec === 'JPEG') return 'jpeg';
  const lower = rawCodec.toLowerCase();
  if (lower === 'hevc' || lower === 'h264' || lower === 'jpeg') return lower;
  return null;
}

/**
 * Wraps JPEG bytes into a Blob without an extra intermediate full-frame Uint8Array copy.
 */
export function createJpegBlob(bytes: Uint8Array): Blob {
  const part: BlobPart =
    bytes.buffer instanceof ArrayBuffer
      ? (bytes as Uint8Array<ArrayBuffer>)
      : new Uint8Array(bytes);
  return new Blob([part], { type: 'image/jpeg' });
}

const HEX_UPPER: readonly string[] = Array.from({ length: 256 }, (_, b) =>
  b.toString(16).padStart(2, '0').toUpperCase()
);

/**
 * Extracts an `avc1.PPCCLL` codec string from an Annex-B H.264 access unit containing an SPS NAL.
 */
export function extractAvcCodecFromAnnexB(data: Uint8Array): string | null {
  const n = data.length;
  let pos = 2;
  while (pos + 4 < n) {
    const oneIdx = data.indexOf(1, pos);
    if (oneIdx === -1 || oneIdx + 4 >= n) return null;
    if (data[oneIdx - 1] === 0 && data[oneIdx - 2] === 0) {
      const start = oneIdx + 1;
      if ((data[start] & 0x1f) === 7) {
        return `avc1.${HEX_UPPER[data[start + 1]]}${HEX_UPPER[data[start + 2]]}${HEX_UPPER[data[start + 3]]}`;
      }
      pos = start + 3;
    } else {
      pos = oneIdx + 1;
    }
  }
  return null;
}

// ---------------------------------------------------------------------------
// Off-main-thread Web Worker + OffscreenCanvas V2/V1 decode & render core
// ---------------------------------------------------------------------------

export interface DesktopWorkerCapabilities {
  hasVideoDecoder: boolean;
  hasCreateImageBitmap: boolean;
  hasOffscreen2d: boolean;
}

export interface DesktopFrameMetricsPayload {
  width: number;
  height: number;
  logicalX: number;
  logicalY: number;
  logicalW: number;
  logicalH: number;
}

export interface DesktopWorkerStats {
  decodedFps: number;
  droppedFrames: number;
  queueDepth: number;
  decodeMs: number;
}

export type MainToDesktopWorkerMessage =
  | { type: 'attach_canvas'; canvas: OffscreenCanvas }
  | {
      type: 'start_session';
      sessionId: number;
      mode: 'v2' | 'v1';
      codec: PreferredCodec;
      v1HevcCodecStr?: string | null;
    }
  | { type: 'stop_session'; sessionId: number }
  | { type: 'v2_packet'; sessionId: number; buf: ArrayBuffer }
  | {
      type: 'v1_meta';
      sessionId: number;
      width: number;
      height: number;
      fps: number;
      codec: 'hevc' | 'h264';
    }
  | { type: 'v1_packet'; sessionId: number; buf: ArrayBuffer }
  | { type: 'mark_need_keyframe'; sessionId: number }
  | { type: 'reconfigure_v2'; sessionId: number }
  | { type: 'draw_jpeg'; reqId: number; buf: ArrayBuffer }
  | { type: 'get_stats'; sessionId?: number };

export type DesktopWorkerToMainMessage =
  | {
      type: 'ready';
      hasVideoDecoder: boolean;
      hasCreateImageBitmap: boolean;
      hasOffscreen2d: boolean;
    }
  | {
      type: 'frame_metrics';
      sessionId: number;
      metrics: DesktopFrameMetricsPayload;
    }
  | { type: 'epoch_changed'; sessionId: number; streamEpoch: number }
  | {
      type: 'frame_rendered';
      sessionId: number;
      codec: DesktopActiveCodec;
      streamEpoch: number;
      isIdle: boolean;
      decodeMs: number;
      queueDepth: number;
      decodedFps: number;
      droppedFrames: number;
      width?: number;
      height?: number;
    }
  | {
      type: 'request_keyframe';
      sessionId: number;
      congested?: boolean;
      dropped?: boolean;
      droppedFrames?: number;
    }
  | { type: 'decoder_failed'; sessionId: number; error: string }
  | { type: 'protocol_error'; sessionId: number; error: string }
  | {
      type: 'draw_jpeg_done';
      reqId: number;
      ok: boolean;
      width?: number;
      height?: number;
      error?: string;
    }
  | {
      type: 'stats';
      sessionId: number;
      decodedFps: number;
      droppedFrames: number;
      queueDepth: number;
      decodeMs: number;
    };

export interface DesktopWorkerScope {
  postMessage(message: DesktopWorkerToMainMessage, transfer?: Transferable[]): void;
  onmessage: ((ev: MessageEvent<MainToDesktopWorkerMessage>) => void) | null;
}

export interface DesktopVideoWorkerHandlerOptions {
  /** Minimum interval between automatic keyframe requests (ms). Default: 150. */
  keyframeRequestThrottleMs?: number;
  /** Maximum bounded backoff interval (ms) after 3+ consecutive PLIs fail to yield an IDR within 500ms. Default: 1500. */
  keyframeRequestMaxBackoffMs?: number;
  /** Maximum VideoDecoder decodeQueueSize before dropping delta frames for IDR catch-up. Default: 3. */
  maxDecodeQueueDepth?: number;
  /** Sliding time window (ms) for computing decodedFps. Default: 1000. */
  statsWindowMs?: number;
  /** Whether to immediately probe capabilities and emit `{ type: 'ready', ... }`. Default: true. */
  autoEmitReady?: boolean;
  /** High-resolution clock source (ms). Defaults to `performance.now`. */
  now?: () => number;
}

export interface DesktopVideoWorkerController {
  handleMessage(msg: MainToDesktopWorkerMessage): void;
  getStats(): DesktopWorkerStats;
  probeCapabilities(): DesktopWorkerCapabilities;
  reset(): void;
  dispose(): void;
}

function bytesEqual(a: Uint8Array | null, b: Uint8Array | null): boolean {
  if (a === b) return true;
  if (!a || !b || a.byteLength !== b.byteLength) return false;
  for (let i = 0; i < a.byteLength; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

/**
 * Probes worker-side WebCodecs VideoDecoder, createImageBitmap, and OffscreenCanvas 2D support.
 */
export function probeDesktopWorkerCapabilities(): DesktopWorkerCapabilities {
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
  return {
    hasVideoDecoder,
    hasCreateImageBitmap,
    hasOffscreen2d,
  };
}

/**
 * Attaches the shared Desktop V2/V1 off-main-thread video decode & OffscreenCanvas render
 * pipeline to a Web Worker scope (`self`), returning a controller for inspection or teardown.
 */
export function createDesktopVideoWorkerHandler(
  scope: DesktopWorkerScope,
  options?: DesktopVideoWorkerHandlerOptions
): DesktopVideoWorkerController {
  const keyframeThrottleMs = options?.keyframeRequestThrottleMs ?? 150;
  const keyframeMaxBackoffMs = Math.max(
    keyframeThrottleMs,
    options?.keyframeRequestMaxBackoffMs ?? 1500
  );
  const maxDecodeQueueDepth = options?.maxDecodeQueueDepth ?? 3;
  const statsWindowMs = Math.max(100, options?.statsWindowMs ?? 1000);
  const nowFn = options?.now ?? (() => performance.now());

  let canvas: OffscreenCanvas | null = null;
  let ctx: OffscreenCanvasRenderingContext2D | null = null;

  let activeSessionId = 0;
  let sessionMode: 'v2' | 'v1' = 'v2';
  let activeEpoch = 0;
  let needKeyframe = true;
  let lastKeyframeRequestAt = 0;
  let consecutivePLIsWithoutIDR = 0;
  let firstPLIAt = 0;
  let configuring = false;
  let configGen = 0;
  let activeDecoder: VideoDecoder | null = null;
  let lastFrameCodec: DesktopActiveCodec = 'h264';
  let lastCodecConfig: {
    header: V2FrameHeader;
    cfg: DesktopV2CodecConfig;
    rawPayload: Uint8Array;
  } | null = null;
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

  // V1 compatibility state
  let v1StreamFps = 30;
  let v1StreamCodec: 'h264' | 'hevc' = 'h264';
  let v1HevcCodecStr = 'hvc1.1.6.L120.90';
  let v1CurCodec = '';
  let v1CurWidth = 0;
  let v1CurHeight = 0;
  let v1TsCounter = 0;

  // Rolling decode stats (zero-allocation fixed-size power-of-2 ring buffer for FPS)
  const FPS_RING_CAPACITY = 256;
  const FPS_RING_MASK = FPS_RING_CAPACITY - 1;
  const fpsTimestamps = new Float64Array(FPS_RING_CAPACITY);
  let fpsHead = 0;
  let fpsCount = 0;
  let droppedFrames = 0;
  let lastDecodeMs = 0;

  const cachedDecoderAccelByCodec = new Map<string, HardwareAcceleration>();
  // Zero-allocation 32-slot parallel typed-array ring for in-flight frame decode timing
  // with O(1) FIFO head tracking on normal in-order decode output.
  const SUB_RING_CAP = 32;
  const SUB_RING_MASK = SUB_RING_CAP - 1;
  const subTs = new Float64Array(SUB_RING_CAP);
  const subT0 = new Float64Array(SUB_RING_CAP);
  const subIdle = new Uint8Array(SUB_RING_CAP);
  const subEpoch = new Uint16Array(SUB_RING_CAP);
  const subCodec: DesktopActiveCodec[] = new Array(SUB_RING_CAP).fill('');
  const subUsed = new Uint8Array(SUB_RING_CAP);
  let subCursor = 0;
  let subHead = 0;

  function recordSubmittedFrame(
    ts: number,
    t0: number,
    idle: boolean,
    epoch: number,
    codec: DesktopActiveCodec
  ): number {
    const slot = subCursor;
    subCursor = (subCursor + 1) & SUB_RING_MASK;
    if (subUsed[slot] === 1 && slot === subHead) {
      subHead = (subHead + 1) & SUB_RING_MASK;
    }
    subTs[slot] = ts;
    subT0[slot] = t0;
    subIdle[slot] = idle ? 1 : 0;
    subEpoch[slot] = epoch & 0xffff;
    subCodec[slot] = codec;
    subUsed[slot] = 1;
    return slot;
  }

  function findSubmittedFrameSlot(ts: number): number {
    // O(1) fast path: most WebCodecs decoders emit frames in FIFO submission order.
    if (subUsed[subHead] === 1 && subTs[subHead] === ts) {
      const hit = subHead;
      subHead = (subHead + 1) & SUB_RING_MASK;
      return hit;
    }
    for (let step = 0; step < SUB_RING_CAP; step++) {
      const idx = (subHead + step) & SUB_RING_MASK;
      if (subUsed[idx] === 1 && subTs[idx] === ts) {
        if (idx === subHead) {
          subHead = (subHead + 1) & SUB_RING_MASK;
        }
        return idx;
      }
    }
    return -1;
  }

  function clearSubmittedFrames(): void {
    subUsed.fill(0);
    subCursor = 0;
    subHead = 0;
  }

  function post(msg: DesktopWorkerToMainMessage): void {
    scope.postMessage(msg);
  }

  function evictStaleFpsTimestamps(now: number): void {
    const cutoff = now - statsWindowMs;
    while (fpsCount > 0 && fpsTimestamps[fpsHead] < cutoff) {
      fpsHead = (fpsHead + 1) & FPS_RING_MASK;
      fpsCount--;
    }
  }

  function recordRenderedFrame(now: number, decodeMs: number): number {
    evictStaleFpsTimestamps(now);
    if (fpsCount === FPS_RING_CAPACITY) {
      fpsHead = (fpsHead + 1) & FPS_RING_MASK;
      fpsCount--;
    }
    const writeIdx = (fpsHead + fpsCount) & FPS_RING_MASK;
    fpsTimestamps[writeIdx] = now;
    fpsCount++;
    lastDecodeMs = decodeMs;
    return Math.round(((fpsCount * 1000) / statsWindowMs) * 10) / 10;
  }

  function computeDecodedFps(now: number): number {
    evictStaleFpsTimestamps(now);
    return Math.round(((fpsCount * 1000) / statsWindowMs) * 10) / 10;
  }

  function getStats(): DesktopWorkerStats {
    return {
      decodedFps: computeDecodedFps(nowFn()),
      droppedFrames,
      queueDepth: activeDecoder?.decodeQueueSize ?? 0,
      decodeMs: lastDecodeMs,
    };
  }

  function closeDecoder(): void {
    const dec = activeDecoder;
    activeDecoder = null;
    if (dec && dec.state !== 'closed') {
      try {
        dec.close();
      } catch {
        // ignore close errors
      }
    }
  }

  function resetSessionState(): void {
    configGen += 1;
    configuring = false;
    activeEpoch = 0;
    needKeyframe = true;
    lastKeyframeRequestAt = 0;
    consecutivePLIsWithoutIDR = 0;
    firstPLIAt = 0;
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
    fpsHead = 0;
    fpsCount = 0;
    droppedFrames = 0;
    lastDecodeMs = 0;
    clearSubmittedFrames();
    closeDecoder();
  }

  let lastDrawnW = 0;
  let lastDrawnH = 0;

  function drawFrameToCanvas(
    source: VideoFrame | ImageBitmap,
    fallbackW = 0,
    fallbackH = 0
  ): void {
    const w =
      'displayWidth' in source
        ? source.displayWidth || fallbackW
        : source.width || fallbackW;
    const h =
      'displayHeight' in source
        ? source.displayHeight || fallbackH
        : source.height || fallbackH;
    lastDrawnW = w;
    lastDrawnH = h;
    if (canvas && ctx && w > 0 && h > 0) {
      if (canvas.width !== w || canvas.height !== h) {
        canvas.width = w;
        canvas.height = h;
      }
      ctx.drawImage(source, 0, 0, canvas.width, canvas.height);
    }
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

  function resetPLIBackoff(): void {
    lastKeyframeRequestAt = 0;
    consecutivePLIsWithoutIDR = 0;
    firstPLIAt = 0;
  }

  function recordPLISent(now: number): void {
    if (consecutivePLIsWithoutIDR === 0) {
      firstPLIAt = now;
    }
    consecutivePLIsWithoutIDR += 1;
    lastKeyframeRequestAt = now;
  }

  function computeEffectivePLIThrottle(now: number): number {
    if (
      consecutivePLIsWithoutIDR >= 3 &&
      firstPLIAt > 0 &&
      now - firstPLIAt >= 500
    ) {
      const shift = Math.min(4, consecutivePLIsWithoutIDR - 2);
      return Math.min(keyframeMaxBackoffMs, keyframeThrottleMs * (1 << shift));
    }
    return keyframeThrottleMs;
  }

  function requestKeyframeThrottled(
    sessionId: number,
    extra?: { dropped?: boolean; congested?: boolean }
  ): void {
    const now = nowFn();
    const effectiveThrottle = computeEffectivePLIThrottle(now);
    if (lastKeyframeRequestAt > 0 && now - lastKeyframeRequestAt < effectiveThrottle) {
      return;
    }
    recordPLISent(now);
    post({
      type: 'request_keyframe',
      sessionId,
      droppedFrames,
      ...extra,
    });
  }

  function submitV2FrameToDecoder(
    sessionId: number,
    header: V2FrameHeader,
    payload: Uint8Array
  ): void {
    if (sessionId !== activeSessionId) return;
    const dec = activeDecoder;
    if (!dec || dec.state !== 'configured') return;
    const isKey = (header.flags & DesktopV2Flag.Key) !== 0;
    const isDiscontinuity = (header.flags & DesktopV2Flag.Discontinuity) !== 0;
    const isIdle = (header.flags & DesktopV2Flag.IdleHeartbeat) !== 0;

    if (isDiscontinuity && !isKey) {
      needKeyframe = true;
    }
    if (needKeyframe && !isKey) {
      droppedFrames += 1;
      requestKeyframeThrottled(sessionId, { dropped: true });
      return;
    }
    if (!isKey && dec.decodeQueueSize > maxDecodeQueueDepth) {
      droppedFrames += 1;
      needKeyframe = true;
      recordPLISent(nowFn());
      post({
        type: 'request_keyframe',
        sessionId,
        dropped: true,
        congested: true,
        droppedFrames,
      });
      return;
    }

    needKeyframe = false;
    if (isKey) resetPLIBackoff();
    const ts = header.ptsUs;
    lastFrameCodec = codecByteToName(header.codec) || lastFrameCodec;
    const subSlot = recordSubmittedFrame(
      ts,
      nowFn(),
      isIdle,
      header.streamEpoch,
      lastFrameCodec
    );
    try {
      dec.decode(
        new EncodedVideoChunk({
          type: isKey ? 'key' : 'delta',
          timestamp: ts,
          data: payload,
        })
      );
    } catch (err) {
      subUsed[subSlot] = 0;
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
      post({
        type: 'decoder_failed',
        sessionId,
        error: 'WebCodecs VideoDecoder unavailable',
      });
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
        const hw = await VideoDecoder.isConfigSupported({
          ...baseCfg,
          hardwareAcceleration: 'prefer-hardware',
        });
        if (hw?.supported) {
          chosenCfg = { ...baseCfg, hardwareAcceleration: 'prefer-hardware' };
          cachedDecoderAccelByCodec.set(cfg.codecStr, 'prefer-hardware');
        }
      } catch {
        // ignore probe error, try fallback
      }
      if (!chosenCfg && sessionId === activeSessionId && myGen === configGen) {
        try {
          const sw = await VideoDecoder.isConfigSupported({
            ...baseCfg,
            hardwareAcceleration: 'no-preference',
          });
          if (sw?.supported) {
            chosenCfg = { ...baseCfg, hardwareAcceleration: 'no-preference' };
            cachedDecoderAccelByCodec.set(cfg.codecStr, 'no-preference');
          }
        } catch {
          // ignore probe error
        }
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
        const now = nowFn();
        const slot = findSubmittedFrameSlot(vf.timestamp);
        let decodeMs = 0;
        let frameCodec: DesktopActiveCodec = lastFrameCodec;
        let frameEpoch = activeEpoch;
        let frameIdle = false;
        if (slot !== -1) {
          subUsed[slot] = 0;
          decodeMs = Math.max(0, now - subT0[slot]);
          frameCodec = subCodec[slot] || lastFrameCodec;
          frameEpoch = subEpoch[slot] || activeEpoch;
          frameIdle = subIdle[slot] === 1;
        }
        drawFrameToCanvas(vf, header.width, header.height);
        vf.close();
        const decodedFps = recordRenderedFrame(now, decodeMs);
        post({
          type: 'frame_rendered',
          sessionId,
          codec: frameCodec,
          streamEpoch: frameEpoch,
          isIdle: frameIdle,
          decodeMs,
          queueDepth: activeDecoder?.decodeQueueSize ?? 0,
          decodedFps,
          droppedFrames,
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
      } catch {
        // ignore close error
      }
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
    const t0 = nowFn();
    const blob = createJpegBlob(item.buf);
    createImageBitmap(blob)
      .then((bmp) => {
        jpegBusy = false;
        if (sessionId !== activeSessionId) {
          bmp.close();
          return;
        }
        drawFrameToCanvas(bmp);
        bmp.close();
        const now = nowFn();
        const decodeMs = Math.max(0, now - t0);
        const decodedFps = recordRenderedFrame(now, decodeMs);
        post({
          type: 'frame_rendered',
          sessionId,
          codec: 'jpeg',
          streamEpoch: item.header.streamEpoch,
          isIdle,
          decodeMs,
          queueDepth: 0,
          decodedFps,
          droppedFrames,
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
      // Fast path: skip redundant reconfigure when periodic identical CodecConfig arrives.
      if (
        !configuring &&
        activeDecoder &&
        activeDecoder.state === 'configured' &&
        lastCodecConfig &&
        lastCodecConfig.header.width === header.width &&
        lastCodecConfig.header.height === header.height &&
        bytesEqual(lastCodecConfig.rawPayload, payload)
      ) {
        if (header.streamEpoch !== activeEpoch) {
          if (header.streamEpoch > activeEpoch) {
            activeEpoch = header.streamEpoch;
            post({ type: 'epoch_changed', sessionId, streamEpoch: activeEpoch });
          } else {
            activeEpoch = header.streamEpoch;
          }
          needKeyframe = true;
        }
        return;
      }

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
      lastCodecConfig = {
        header: headerSnapshot,
        cfg,
        rawPayload: payload.slice(),
      };
      pendingFrames = [];
      void configureV2Decoder(sessionId, headerSnapshot, cfg);
      return;
    }

    if (header.msgType === DesktopV2MsgType.VideoFrame) {
      if (activeEpoch > 0 && header.streamEpoch < activeEpoch) {
        droppedFrames += 1;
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
        } else {
          droppedFrames += 1;
        }
        return;
      }
      if (!activeDecoder || activeDecoder.state !== 'configured') {
        droppedFrames += 1;
        needKeyframe = true;
        requestKeyframeThrottled(sessionId, { dropped: true });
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
      if (pendingJpeg) {
        droppedFrames += 1;
      }
      pendingJpeg = {
        buf: new Uint8Array(buf, DESKTOP_V2_HEADER_SIZE),
        header: headerSnapshot,
      };
      pumpStillJpeg(sessionId);
    }
  }

  function ensureV1Decoder(
    sessionId: number,
    width: number,
    height: number,
    codecStr?: string
  ): void {
    if (sessionId !== activeSessionId) return;
    const targetCodec =
      codecStr || (v1StreamCodec === 'hevc' ? v1HevcCodecStr : v1CurCodec || 'avc1.640033');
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
      post({
        type: 'decoder_failed',
        sessionId,
        error: 'WebCodecs VideoDecoder unavailable',
      });
      return;
    }
    const dec = new VideoDecoder({
      output: (vf) => {
        if (sessionId !== activeSessionId || activeDecoder !== dec) {
          vf.close();
          return;
        }
        const now = nowFn();
        const slot = findSubmittedFrameSlot(vf.timestamp);
        let decodeMs = 0;
        if (slot !== -1) {
          subUsed[slot] = 0;
          const elapsed = now - subT0[slot];
          decodeMs = Number.isFinite(elapsed) && elapsed >= 0 ? elapsed : 0;
        }
        drawFrameToCanvas(vf, width, height);
        vf.close();
        const decodedFps = recordRenderedFrame(now, decodeMs);
        post({
          type: 'frame_rendered',
          sessionId,
          codec: v1StreamCodec,
          streamEpoch: 0,
          isIdle: false,
          decodeMs,
          queueDepth: activeDecoder?.decodeQueueSize ?? 0,
          decodedFps,
          droppedFrames,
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
      } catch {
        // ignore close error
      }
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
      const t0 = nowFn();
      const blob = createJpegBlob(new Uint8Array(buf, 1));
      createImageBitmap(blob)
        .then((bmp) => {
          if (sessionId !== activeSessionId) {
            bmp.close();
            return;
          }
          drawFrameToCanvas(bmp);
          const w = lastDrawnW;
          const h = lastDrawnH;
          bmp.close();
          const now = nowFn();
          const decodeMs = Math.max(0, now - t0);
          const decodedFps = recordRenderedFrame(now, decodeMs);
          post({
            type: 'frame_rendered',
            sessionId,
            codec: 'jpeg',
            streamEpoch: 0,
            isIdle: false,
            decodeMs,
            queueDepth: 0,
            decodedFps,
            droppedFrames,
            width: w,
            height: h,
          });
        })
        .catch(() => {
          // ignore transient v1 JPEG errors
        });
      return;
    }
    if (kind !== 0x02 && kind !== 0x03 && kind !== 0x04 && kind !== 0x05) return;
    const isKey = kind === 0x02 || kind === 0x04;
    const isHevcPkt = kind === 0x04 || kind === 0x05;
    if (needKeyframe && !isKey) {
      droppedFrames += 1;
      requestKeyframeThrottled(sessionId, { dropped: true });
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
    if (!isKey && dec.decodeQueueSize > maxDecodeQueueDepth) {
      droppedFrames += 1;
      needKeyframe = true;
      recordPLISent(nowFn());
      post({
        type: 'request_keyframe',
        sessionId,
        congested: true,
        dropped: true,
        droppedFrames,
      });
      return;
    }
    needKeyframe = false;
    if (isKey) resetPLIBackoff();
    v1TsCounter += Math.round(1_000_000 / Math.max(1, v1StreamFps));
    const subSlot = recordSubmittedFrame(
      v1TsCounter,
      nowFn(),
      false,
      0,
      v1StreamCodec
    );
    try {
      dec.decode(
        new EncodedVideoChunk({
          type: isKey ? 'key' : 'delta',
          timestamp: v1TsCounter,
          data: payload,
        })
      );
    } catch (err) {
      subUsed[subSlot] = 0;
      closeDecoder();
      v1CurCodec = '';
      post({
        type: 'decoder_failed',
        sessionId,
        error: err instanceof Error ? err.message : 'v1 decode threw',
      });
    }
  }

  function handleMessage(msg: MainToDesktopWorkerMessage): void {
    if (!msg || typeof msg !== 'object') return;
    switch (msg.type) {
      case 'attach_canvas': {
        canvas = msg.canvas;
        ctx =
          (canvas.getContext as (id: '2d', opts?: CanvasRenderingContext2DSettings) => OffscreenCanvasRenderingContext2D | null)(
            '2d',
            { alpha: false, desynchronized: true },
          ) ||
          (canvas.getContext as (id: '2d', opts?: CanvasRenderingContext2DSettings) => OffscreenCanvasRenderingContext2D | null)(
            '2d',
            { alpha: false },
          ) ||
          canvas.getContext('2d');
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
          void configureV2Decoder(
            msg.sessionId,
            lastCodecConfig.header,
            lastCodecConfig.cfg
          );
        }
        break;
      }
      case 'draw_jpeg': {
        const blob = createJpegBlob(new Uint8Array(msg.buf));
        createImageBitmap(blob)
          .then((bmp) => {
            drawFrameToCanvas(bmp);
            const w = lastDrawnW;
            const h = lastDrawnH;
            bmp.close();
            post({
              type: 'draw_jpeg_done',
              reqId: msg.reqId,
              ok: true,
              width: w,
              height: h,
            });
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
      case 'get_stats': {
        const stats = getStats();
        post({
          type: 'stats',
          sessionId: msg.sessionId ?? activeSessionId,
          ...stats,
        });
        break;
      }
    }
  }

  scope.onmessage = (ev: MessageEvent<MainToDesktopWorkerMessage>) => {
    handleMessage(ev.data);
  };

  if (options?.autoEmitReady !== false) {
    const caps = probeDesktopWorkerCapabilities();
    post({
      type: 'ready',
      ...caps,
    });
  }

  return {
    handleMessage,
    getStats,
    probeCapabilities: probeDesktopWorkerCapabilities,
    reset: resetSessionState,
    dispose: () => {
      activeSessionId = 0;
      resetSessionState();
      scope.onmessage = null;
      canvas = null;
      ctx = null;
    },
  };
}
