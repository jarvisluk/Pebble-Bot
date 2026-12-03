/**
 * Pebble Remote Desktop v2 wire framing, CodecConfig parser, unified 9-state
 * session FSM, transport fallback ladder, and structured error i18n mapping.
 *
 * Self-contained pure TypeScript (no runtime imports, no TS enums) so it runs
 * directly under both Vite/TypeScript and Node native test runner (`node --test`).
 */

export const DESKTOP_V2_VERSION = 0x02;
export const DESKTOP_V2_HEADER_SIZE = 36;

export const DesktopV2MsgType = {
  CodecConfig: 0x01,
  VideoFrame: 0x02,
  StillJPEG: 0x03,
} as const;

export type DesktopV2MsgTypeValue =
  (typeof DesktopV2MsgType)[keyof typeof DesktopV2MsgType];

export const DesktopV2Codec = {
  H264: 0x01,
  HEVC: 0x02,
  JPEG: 0x03,
} as const;

export type DesktopV2CodecValue =
  (typeof DesktopV2Codec)[keyof typeof DesktopV2Codec];

export const DesktopV2Flag = {
  Key: 0x01,
  ConfigChanged: 0x02,
  Discontinuity: 0x04,
  RemoteFallback: 0x08,
  IdleHeartbeat: 0x10,
} as const;

/** Unified cross-client timer & retry constants (docs/remote-desktop-v2.md §6.1). */
export const WS_CONNECT_TIMEOUT_MS = 5_000;
export const FIRST_FRAME_WATCHDOG_MS = 4_000;
export const PING_INTERVAL_MS = 5_000;
export const PONG_TIMEOUT_MS = 15_000;
export const RECONNECT_BACKOFF_MS = [500, 1000, 2000, 4000, 8000] as const;
export const RECONNECT_JITTER_RATIO = 0.2;
export const STREAMING_RESET_BACKOFF_MS = 10_000;
export const FRAME_POLL_TIMEOUT_MS = 10_000;
export const FRAME_POLL_MAX_CONSEC_ERRORS = 2;
export const RECONNECT_TIER_FAIL_THRESHOLD = 3;
export const RECONNECT_TOTAL_FAIL_THRESHOLD = 5;
export const STREAMING_DECODE_FAIL_THRESHOLD = 3;

export type DesktopSessionState =
  | 'disconnected'
  | 'connecting'
  | 'waiting_first_frame'
  | 'streaming'
  | 'reconnecting'
  | 'degraded_polling'
  | 'paused'
  | 'blocked_permission'
  | 'error';

export type DesktopTransportTier =
  | 'v2-hevc'
  | 'v2-h264'
  | 'v2-jpeg'
  | 'v1-hevc'
  | 'v1-h264'
  | 'degraded_polling';

export type DesktopActiveCodec = 'hevc' | 'h264' | 'jpeg' | 'webrtc' | '';

export interface DesktopV2Header {
  ver: number;
  msgType: DesktopV2MsgTypeValue;
  codec: DesktopV2CodecValue;
  flags: number;
  streamEpoch: number;
  reserved: number;
  ptsUs: number;
  ptsUsBigInt: bigint;
  seq: number;
  payloadLen: number;
  width: number;
  height: number;
  logicalW: number;
  logicalH: number;
  logicalX: number;
  logicalY: number;
}

export interface DesktopV2Packet {
  header: DesktopV2Header;
  /** Zero-copy view into the payload bytes following the 36-byte header. */
  payload: Uint8Array;
}

export interface DesktopV2ParamSet {
  nalType: number;
  data: Uint8Array;
}

export interface DesktopV2CodecConfig {
  codecStr: string;
  /** Owned copy of ISO BMFF avcC / hvcC bytes (length 0 when absent). */
  description: Uint8Array;
  /** Convenience field for WebCodecs VideoDecoderConfig.description (undefined when descLen == 0). */
  avcCOrHvcC?: Uint8Array;
  paramSets: DesktopV2ParamSet[];
}

export interface DesktopDisplayMetrics {
  logicalX: number;
  logicalY: number;
  logicalWidth: number;
  logicalHeight: number;
  pixelWidth: number;
  pixelHeight: number;
}

export type DesktopPermissionStatus =
  | 'granted'
  | 'denied'
  | 'not_determined'
  | 'unsupported'
  | string;

export interface DesktopPermissionsState {
  screenRecording?: DesktopPermissionStatus;
  accessibility?: DesktopPermissionStatus;
}

export interface DesktopV2InputEvent {
  kind:
    | 'move'
    | 'down'
    | 'up'
    | 'click'
    | 'double_click'
    | 'right_click'
    | 'wheel'
    | 'keydown'
    | 'keyup'
    | 'key'
    | 'text'
    | 'type';
  nx?: number;
  ny?: number;
  x?: number;
  y?: number;
  button?: 'left' | 'right' | 'middle';
  clickCount?: number;
  dx?: number;
  dy?: number;
  key?: string;
  code?: string;
  shift?: boolean;
  ctrl?: boolean;
  alt?: boolean;
  meta?: boolean;
  text?: string;
  windowId?: string;
  app?: string;
}

export class DesktopV2ProtocolError extends Error {
  code: string;

  constructor(code: string, message: string) {
    super(message);
    this.name = 'DesktopV2ProtocolError';
    this.code = code;
  }
}

const utf8Decoder = new TextDecoder('utf-8', { fatal: true });
const utf8Encoder = new TextEncoder();

function toUint8Array(input: ArrayBuffer | Uint8Array): Uint8Array {
  return input instanceof Uint8Array ? input : new Uint8Array(input);
}

/**
 * Parses the fixed 36-byte big-endian Desktop v2 header (docs/remote-desktop-v2.md §4.1).
 * When `validateTotalLength` is true (default), strictly verifies `bytes.byteLength === 36 + payloadLen`.
 */
export function parseDesktopV2Header(
  input: ArrayBuffer | Uint8Array,
  validateTotalLength = true
): DesktopV2Header {
  const bytes = toUint8Array(input);
  if (bytes.byteLength < DESKTOP_V2_HEADER_SIZE) {
    throw new DesktopV2ProtocolError(
      'truncated_header',
      `v2 frame shorter than ${DESKTOP_V2_HEADER_SIZE} bytes (got ${bytes.byteLength})`
    );
  }
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const ver = view.getUint8(0);
  if (ver !== DESKTOP_V2_VERSION) {
    throw new DesktopV2ProtocolError(
      'invalid_version',
      `unsupported v2 protocol version 0x${ver.toString(16).padStart(2, '0')}`
    );
  }
  const msgType = view.getUint8(1);
  if (
    msgType !== DesktopV2MsgType.CodecConfig &&
    msgType !== DesktopV2MsgType.VideoFrame &&
    msgType !== DesktopV2MsgType.StillJPEG
  ) {
    throw new DesktopV2ProtocolError(
      'invalid_msg_type',
      `unknown v2 msgType 0x${msgType.toString(16).padStart(2, '0')}`
    );
  }
  const codec = view.getUint8(2);
  if (
    codec !== DesktopV2Codec.H264 &&
    codec !== DesktopV2Codec.HEVC &&
    codec !== DesktopV2Codec.JPEG
  ) {
    throw new DesktopV2ProtocolError(
      'invalid_codec',
      `unknown v2 codec 0x${codec.toString(16).padStart(2, '0')}`
    );
  }
  if (
    (msgType === DesktopV2MsgType.StillJPEG && codec !== DesktopV2Codec.JPEG) ||
    (msgType !== DesktopV2MsgType.StillJPEG && codec === DesktopV2Codec.JPEG)
  ) {
    throw new DesktopV2ProtocolError(
      'codec_mismatch',
      `v2 msgType 0x${msgType.toString(16).padStart(2, '0')} incompatible with codec 0x${codec
        .toString(16)
        .padStart(2, '0')}`
    );
  }
  const flags = view.getUint8(3);
  const streamEpoch = view.getUint16(4, false);
  const reserved = view.getUint16(6, false);
  const ptsUsBigInt = view.getBigUint64(8, false);
  const ptsUs = Number(ptsUsBigInt);
  const seq = view.getUint32(16, false);
  const payloadLen = view.getUint32(20, false);
  const width = view.getUint16(24, false);
  const height = view.getUint16(26, false);
  if (width === 0 || height === 0) {
    throw new DesktopV2ProtocolError(
      'invalid_dimensions',
      `v2 frame dimensions must be > 0 (got ${width}x${height})`
    );
  }
  const logicalW = view.getUint16(28, false);
  const logicalH = view.getUint16(30, false);
  const logicalX = view.getInt16(32, false);
  const logicalY = view.getInt16(34, false);

  if (validateTotalLength) {
    const expected = DESKTOP_V2_HEADER_SIZE + payloadLen;
    if (bytes.byteLength < expected) {
      throw new DesktopV2ProtocolError(
        'truncated_payload',
        `v2 frame truncated: expected ${expected} bytes, got ${bytes.byteLength}`
      );
    }
    if (bytes.byteLength > expected) {
      throw new DesktopV2ProtocolError(
        'trailing_bytes',
        `v2 frame has trailing bytes: expected ${expected} bytes, got ${bytes.byteLength}`
      );
    }
  }

  return {
    ver,
    msgType,
    codec,
    flags,
    streamEpoch,
    reserved,
    ptsUs,
    ptsUsBigInt,
    seq,
    payloadLen,
    width,
    height,
    logicalW,
    logicalH,
    logicalX,
    logicalY,
  };
}

/**
 * Parses a complete Desktop v2 binary WebSocket message into its 36-byte header
 * and zero-copy payload subarray.
 */
export function parseDesktopV2Packet(input: ArrayBuffer | Uint8Array): DesktopV2Packet {
  const bytes = toUint8Array(input);
  const header = parseDesktopV2Header(bytes, true);
  const payload = bytes.subarray(DESKTOP_V2_HEADER_SIZE);
  if (header.msgType === DesktopV2MsgType.VideoFrame && !validateAvccAccessUnit(payload)) {
    throw new DesktopV2ProtocolError(
      'invalid_avcc_payload',
      'v2 VideoFrame payload is not a valid 4-byte length-prefixed AVCC/HVCC access unit'
    );
  }
  return { header, payload };
}

/**
 * Parses a `msgType = 0x01` (`CodecConfig`) payload (docs/remote-desktop-v2.md §4.2).
 */
export function parseDesktopV2CodecConfig(input: ArrayBuffer | Uint8Array): DesktopV2CodecConfig {
  const bytes = toUint8Array(input);
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  let off = 0;

  if (off + 1 > bytes.byteLength) {
    throw new DesktopV2ProtocolError('truncated_codec_config', 'missing codecStrLen');
  }
  const codecStrLen = view.getUint8(off);
  off += 1;
  if (codecStrLen === 0 || off + codecStrLen > bytes.byteLength) {
    throw new DesktopV2ProtocolError('invalid_codec_str', 'invalid or truncated codecStr');
  }
  let codecStr: string;
  try {
    codecStr = utf8Decoder.decode(bytes.subarray(off, off + codecStrLen));
  } catch {
    throw new DesktopV2ProtocolError('invalid_codec_str', 'codecStr is not valid UTF-8');
  }
  off += codecStrLen;

  if (off + 2 > bytes.byteLength) {
    throw new DesktopV2ProtocolError('truncated_codec_config', 'missing descLen');
  }
  const descLen = view.getUint16(off, false);
  off += 2;
  if (off + descLen > bytes.byteLength) {
    throw new DesktopV2ProtocolError('truncated_codec_config', 'truncated avcC/hvcC description');
  }
  const description = bytes.slice(off, off + descLen);
  off += descLen;

  if (off + 1 > bytes.byteLength) {
    throw new DesktopV2ProtocolError('truncated_codec_config', 'missing psCount');
  }
  const psCount = view.getUint8(off);
  off += 1;

  const paramSets: DesktopV2ParamSet[] = [];
  for (let i = 0; i < psCount; i++) {
    if (off + 3 > bytes.byteLength) {
      throw new DesktopV2ProtocolError(
        'truncated_codec_config',
        `truncated parameter set header at index ${i}`
      );
    }
    const nalType = view.getUint8(off);
    const nalLen = view.getUint16(off + 1, false);
    off += 3;
    if (off + nalLen > bytes.byteLength) {
      throw new DesktopV2ProtocolError(
        'truncated_codec_config',
        `truncated parameter set data at index ${i}`
      );
    }
    paramSets.push({
      nalType,
      data: bytes.slice(off, off + nalLen),
    });
    off += nalLen;
  }

  if (off !== bytes.byteLength) {
    throw new DesktopV2ProtocolError(
      'trailing_bytes',
      `CodecConfig has ${bytes.byteLength - off} trailing byte(s)`
    );
  }

  return {
    codecStr,
    description,
    avcCOrHvcC: description.byteLength > 0 ? description : undefined,
    paramSets,
  };
}

/**
 * Validates that a `VideoFrame` payload consists of one or more complete
 * 4-byte big-endian length-prefixed AVCC/HVCC NALUs with no truncation or trailing bytes.
 */
export function validateAvccAccessUnit(input: ArrayBuffer | Uint8Array): boolean {
  const bytes = toUint8Array(input);
  if (bytes.byteLength < 5) return false;
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  let off = 0;
  let count = 0;
  while (off < bytes.byteLength) {
    if (off + 4 > bytes.byteLength) return false;
    const nalLen = view.getUint32(off, false);
    off += 4;
    if (nalLen === 0 || off + nalLen > bytes.byteLength) return false;
    off += nalLen;
    count++;
  }
  return count > 0 && off === bytes.byteLength;
}

/** Encodes a `CodecConfig` payload into the exact v2 wire format. */
export function encodeDesktopV2CodecConfig(cfg: {
  codecStr: string;
  description?: Uint8Array;
  paramSets?: DesktopV2ParamSet[];
}): Uint8Array {
  const codecBytes = utf8Encoder.encode(cfg.codecStr);
  const desc = cfg.description ?? new Uint8Array(0);
  const sets = cfg.paramSets ?? [];
  let total = 1 + codecBytes.byteLength + 2 + desc.byteLength + 1;
  for (const ps of sets) {
    total += 3 + ps.data.byteLength;
  }
  const out = new Uint8Array(total);
  const view = new DataView(out.buffer);
  let off = 0;
  view.setUint8(off, codecBytes.byteLength);
  off += 1;
  out.set(codecBytes, off);
  off += codecBytes.byteLength;
  view.setUint16(off, desc.byteLength, false);
  off += 2;
  out.set(desc, off);
  off += desc.byteLength;
  view.setUint8(off, sets.length);
  off += 1;
  for (const ps of sets) {
    view.setUint8(off, ps.nalType);
    view.setUint16(off + 1, ps.data.byteLength, false);
    off += 3;
    out.set(ps.data, off);
    off += ps.data.byteLength;
  }
  return out;
}

/** Encodes a 36-byte Desktop v2 header + payload into a single binary buffer. */
export function encodeDesktopV2Packet(
  header: Omit<DesktopV2Header, 'ver' | 'payloadLen' | 'ptsUsBigInt' | 'reserved'> & {
    ver?: number;
    reserved?: number;
    ptsUsBigInt?: bigint;
  },
  payload: Uint8Array
): Uint8Array {
  const out = new Uint8Array(DESKTOP_V2_HEADER_SIZE + payload.byteLength);
  const view = new DataView(out.buffer);
  view.setUint8(0, header.ver ?? DESKTOP_V2_VERSION);
  view.setUint8(1, header.msgType);
  view.setUint8(2, header.codec);
  view.setUint8(3, header.flags);
  view.setUint16(4, header.streamEpoch, false);
  view.setUint16(6, header.reserved ?? 0, false);
  view.setBigUint64(8, header.ptsUsBigInt ?? BigInt(Math.max(0, Math.trunc(header.ptsUs))), false);
  view.setUint32(16, header.seq, false);
  view.setUint32(20, payload.byteLength, false);
  view.setUint16(24, header.width, false);
  view.setUint16(26, header.height, false);
  view.setUint16(28, header.logicalW, false);
  view.setUint16(30, header.logicalH, false);
  view.setInt16(32, header.logicalX, false);
  view.setInt16(34, header.logicalY, false);
  out.set(payload, DESKTOP_V2_HEADER_SIZE);
  return out;
}

export function codecByteToName(codec: number): DesktopActiveCodec {
  if (codec === DesktopV2Codec.HEVC) return 'hevc';
  if (codec === DesktopV2Codec.H264) return 'h264';
  if (codec === DesktopV2Codec.JPEG) return 'jpeg';
  return '';
}

/**
 * Exact 13 structured error codes from docs/remote-desktop-v2.md Table 4.4.
 */
export const DESKTOP_ERROR_I18N_KEYS: Readonly<Record<string, string>> = {
  screen_recording_denied: 'deskScreenRecordingDenied',
  accessibility_denied: 'deskAccessibilityDenied',
  capture_stalled: 'deskCaptureStalled',
  capture_interrupted: 'deskCaptureInterrupted',
  stream_timeout: 'deskStreamTimeout',
  decoder_failed: 'deskDecoderFailed',
  target_offline: 'deskTargetOffline',
  input_disabled: 'deskInputDisabled',
  input_overloaded: 'deskInputOverloaded',
  too_many_viewers: 'deskTooManyViewers',
  unsupported_slot: 'deskUnsupportedSlot',
  peer_view_disabled: 'deskPeerViewDisabled',
  peer_control_disabled: 'deskPeerControlDisabled',
};

export function desktopErrorCodeToI18nKey(code?: string | null): string | null {
  if (!code) return null;
  const normalized = code.trim().toLowerCase();
  return DESKTOP_ERROR_I18N_KEYS[normalized] ?? null;
}

export function desktopStateToI18nKey(state: DesktopSessionState): string {
  switch (state) {
    case 'connecting':
      return 'deskStateConnecting';
    case 'waiting_first_frame':
      return 'deskStateWaitingFrame';
    case 'reconnecting':
      return 'deskStateReconnecting';
    case 'paused':
      return 'deskStatePaused';
    case 'blocked_permission':
      return 'deskScreenRecordingDenied';
    default:
      return 'deskStateConnecting';
  }
}

export interface LocalTargetCandidate {
  id: string;
  canonicalId?: string;
  local?: boolean;
}

export interface LocalTargetContext {
  selfHostId?: string | null;
  clusterActiveHostId?: string | null;
  targets?: readonly LocalTargetCandidate[];
}

/**
 * Unified canonical local-target detection (docs/remote-desktop-v2.md §6.1).
 * Recognizes `host:<selfHostId>` and `host:<selfHostId>:virtual:*` as local.
 */
export function isLocalDesktopTarget(
  target: string,
  ctx?: LocalTargetContext
): boolean {
  const trimmed = (target || '').trim();
  if (ctx?.targets && ctx.targets.length > 0) {
    const match = ctx.targets.find(
      (item) => item.id === trimmed || (item.canonicalId && item.canonicalId === trimmed)
    );
    if (match && typeof match.local === 'boolean') {
      return match.local;
    }
  }
  if (
    !trimmed ||
    trimmed === 'local' ||
    trimmed.startsWith('virtual:') ||
    trimmed.startsWith('local:virtual:')
  ) {
    return true;
  }
  const hostIds = [ctx?.selfHostId, ctx?.clusterActiveHostId].filter(
    (v): v is string => typeof v === 'string' && v.trim().length > 0
  );
  for (const hid of hostIds) {
    const clean = hid.trim();
    if (trimmed === `host:${clean}` || trimmed.startsWith(`host:${clean}:virtual:`)) {
      return true;
    }
  }
  return false;
}

export interface TransportLadderOptions {
  supportsV2: boolean;
  supportsV2Hevc: boolean;
  supportsV1Ws: boolean;
  supportsV1Hevc: boolean;
  isLocalTarget: boolean;
  hasWebCodecs: boolean;
  clientHwHevc: boolean;
}

/**
 * Builds the ordered fallback ladder matching docs/remote-desktop-v2.md §6.1:
 * - v2 local:  v2-hevc (optional) -> v2-h264 (if WebCodecs) -> v2-jpeg -> degraded_polling
 * - v2 remote: v2-jpeg -> degraded_polling
 * - v1 local:  v1-hevc (optional) -> v1-h264 (if WebCodecs & WS) -> degraded_polling
 * - v1 remote: degraded_polling
 */
export function buildTransportLadder(opts: TransportLadderOptions): DesktopTransportTier[] {
  const tiers: DesktopTransportTier[] = [];
  if (opts.supportsV2) {
    if (opts.isLocalTarget) {
      if (opts.supportsV2Hevc && opts.hasWebCodecs && opts.clientHwHevc) {
        tiers.push('v2-hevc');
      }
      if (opts.hasWebCodecs) {
        tiers.push('v2-h264');
      }
      tiers.push('v2-jpeg');
      tiers.push('degraded_polling');
      return tiers;
    }
    tiers.push('v2-jpeg');
    tiers.push('degraded_polling');
    return tiers;
  }

  if (opts.isLocalTarget && opts.supportsV1Ws && opts.hasWebCodecs) {
    if (opts.supportsV1Hevc && opts.clientHwHevc) {
      tiers.push('v1-hevc');
    }
    tiers.push('v1-h264');
  }
  tiers.push('degraded_polling');
  return tiers;
}

/**
 * Computes reconnect backoff delay from [500, 1000, 2000, 4000, 8000]ms with ±20% jitter.
 */
export function computeReconnectDelayMs(
  backoffIndex: number,
  randomFn: () => number = Math.random
): number {
  const clampedIdx = Math.max(0, Math.min(RECONNECT_BACKOFF_MS.length - 1, Math.trunc(backoffIndex)));
  const base = RECONNECT_BACKOFF_MS[clampedIdx];
  const r = Math.max(0, Math.min(1, randomFn()));
  const factor = 1 + (r * 2 - 1) * RECONNECT_JITTER_RATIO;
  return Math.round(base * factor);
}

const TERMINAL_ERROR_CODES = new Set([
  'target_offline',
  'too_many_viewers',
  'unsupported_slot',
  'peer_view_disabled',
  'asleep',
]);

export interface DesktopSessionSnapshot {
  state: DesktopSessionState;
  attemptId: number;
  tierIndex: number;
  tier: DesktopTransportTier;
  tiers: DesktopTransportTier[];
  reconnectAttempt: number;
  tierReconnectFailures: number;
  backoffIndex: number;
  consecutiveDecodeFailures: number;
  consecutivePollErrors: number;
  errorCode: string;
  errorMessage: string;
  activeCodec: DesktopActiveCodec;
  streamEpoch: number;
  streamingSinceMs: number | null;
  lastReconnectDelayMs: number | null;
}

export type DesktopSessionEvent =
  | { type: 'open'; tiers?: DesktopTransportTier[] }
  | { type: 'close' }
  | { type: 'pause' }
  | { type: 'resume' }
  | { type: 'ws_open'; attemptId: number }
  | {
      type: 'frame_rendered';
      attemptId: number;
      nowMs: number;
      codec?: DesktopActiveCodec;
      streamEpoch?: number;
    }
  | { type: 'permission_denied'; attemptId?: number; code?: string; error?: string }
  | { type: 'connect_timeout'; attemptId: number }
  | { type: 'first_frame_timeout'; attemptId: number }
  | { type: 'decoder_failed'; attemptId: number; error?: string }
  | {
      type: 'ws_error';
      attemptId: number;
      code?: string;
      error?: string;
      retryable?: boolean;
    }
  | { type: 'pong_timeout'; attemptId: number }
  | { type: 'poll_error'; attemptId: number; code?: string; error?: string }
  | { type: 'manual_retry'; tiers?: DesktopTransportTier[] }
  | { type: 'switch_compat' }
  | { type: 'target_state'; state: string; code?: string; error?: string };

export interface DesktopFSMTransition {
  snapshot: DesktopSessionSnapshot;
  changed: boolean;
  /** Suggested action for the runtime controller to execute. */
  effect:
    | 'none'
    | 'start_attempt'
    | 'start_first_frame_watchdog'
    | 'schedule_reconnect'
    | 'request_keyframe'
    | 'stop_streams';
  reconnectDelayMs?: number;
}

/**
 * Pure, deterministic 9-state DesktopSessionState FSM matching docs/remote-desktop-v2.md §6.1.
 * Every asynchronous event carries `attemptId` so stale callbacks from closed sockets/decoders
 * cannot corrupt state or trigger double step-downs.
 */
export class DesktopSessionFSM {
  private snap: DesktopSessionSnapshot;
  private randomFn: () => number;

  constructor(
    initialTiers: DesktopTransportTier[] = ['v2-hevc', 'v2-h264', 'v2-jpeg', 'degraded_polling'],
    randomFn: () => number = Math.random
  ) {
    const safeTiers: DesktopTransportTier[] =
      initialTiers.length > 0 ? [...initialTiers] : ['degraded_polling'];
    this.randomFn = randomFn;
    this.snap = {
      state: 'disconnected',
      attemptId: 0,
      tierIndex: 0,
      tier: safeTiers[0],
      tiers: safeTiers,
      reconnectAttempt: 0,
      tierReconnectFailures: 0,
      backoffIndex: 0,
      consecutiveDecodeFailures: 0,
      consecutivePollErrors: 0,
      errorCode: '',
      errorMessage: '',
      activeCodec: '',
      streamEpoch: 0,
      streamingSinceMs: null,
      lastReconnectDelayMs: null,
    };
  }

  get snapshot(): DesktopSessionSnapshot {
    return { ...this.snap, tiers: [...this.snap.tiers] };
  }

  setTiers(tiers: DesktopTransportTier[]): void {
    const safeTiers: DesktopTransportTier[] = tiers.length > 0 ? [...tiers] : ['degraded_polling'];
    this.snap.tiers = safeTiers;
    if (this.snap.tierIndex >= safeTiers.length) {
      this.snap.tierIndex = 0;
    }
    this.snap.tier = safeTiers[this.snap.tierIndex];
  }

  dispatch(ev: DesktopSessionEvent): DesktopFSMTransition {
    switch (ev.type) {
      case 'open':
      case 'manual_retry': {
        if (ev.tiers && ev.tiers.length > 0) {
          this.snap.tiers = [...ev.tiers];
        }
        const firstTier = this.snap.tiers[0] ?? 'degraded_polling';
        this.snap = {
          ...this.snap,
          state: firstTier === 'degraded_polling' ? 'degraded_polling' : 'connecting',
          attemptId: this.snap.attemptId + 1,
          tierIndex: 0,
          tier: firstTier,
          reconnectAttempt: 0,
          tierReconnectFailures: 0,
          backoffIndex: 0,
          consecutiveDecodeFailures: 0,
          consecutivePollErrors: 0,
          errorCode: '',
          errorMessage: '',
          activeCodec: '',
          streamEpoch: 0,
          streamingSinceMs: null,
          lastReconnectDelayMs: null,
        };
        return { snapshot: this.snapshot, changed: true, effect: 'start_attempt' };
      }

      case 'close': {
        if (this.snap.state === 'disconnected') {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        this.snap = {
          ...this.snap,
          state: 'disconnected',
          attemptId: this.snap.attemptId + 1,
          reconnectAttempt: 0,
          tierReconnectFailures: 0,
          backoffIndex: 0,
          consecutiveDecodeFailures: 0,
          consecutivePollErrors: 0,
          errorCode: '',
          errorMessage: '',
          streamingSinceMs: null,
          lastReconnectDelayMs: null,
        };
        return { snapshot: this.snapshot, changed: true, effect: 'stop_streams' };
      }

      case 'pause': {
        if (
          this.snap.state === 'disconnected' ||
          this.snap.state === 'paused' ||
          this.snap.state === 'blocked_permission' ||
          this.snap.state === 'error'
        ) {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        this.snap = {
          ...this.snap,
          state: 'paused',
          attemptId: this.snap.attemptId + 1,
          streamingSinceMs: null,
          lastReconnectDelayMs: null,
        };
        return { snapshot: this.snapshot, changed: true, effect: 'stop_streams' };
      }

      case 'resume': {
        if (this.snap.state !== 'paused') {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        const curTier = this.snap.tiers[this.snap.tierIndex] ?? this.snap.tiers[0] ?? 'degraded_polling';
        this.snap = {
          ...this.snap,
          state: curTier === 'degraded_polling' ? 'degraded_polling' : 'connecting',
          attemptId: this.snap.attemptId + 1,
          tier: curTier,
          reconnectAttempt: 0,
          tierReconnectFailures: 0,
          consecutiveDecodeFailures: 0,
          consecutivePollErrors: 0,
          errorCode: '',
          errorMessage: '',
          lastReconnectDelayMs: null,
        };
        return { snapshot: this.snapshot, changed: true, effect: 'start_attempt' };
      }

      case 'switch_compat': {
        let compatIdx = this.snap.tiers.indexOf('degraded_polling');
        if (compatIdx < 0) {
          this.snap.tiers = [...this.snap.tiers, 'degraded_polling'];
          compatIdx = this.snap.tiers.length - 1;
        }
        this.snap = {
          ...this.snap,
          state: 'degraded_polling',
          attemptId: this.snap.attemptId + 1,
          tierIndex: compatIdx,
          tier: 'degraded_polling',
          reconnectAttempt: 0,
          tierReconnectFailures: 0,
          consecutiveDecodeFailures: 0,
          consecutivePollErrors: 0,
          errorCode: '',
          errorMessage: '',
          activeCodec: 'jpeg',
          streamingSinceMs: null,
          lastReconnectDelayMs: null,
        };
        return { snapshot: this.snapshot, changed: true, effect: 'start_attempt' };
      }

      case 'ws_open': {
        if (ev.attemptId !== this.snap.attemptId) {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        if (this.snap.state === 'connecting') {
          this.snap = {
            ...this.snap,
            state: 'waiting_first_frame',
            errorCode: '',
            errorMessage: '',
          };
          return {
            snapshot: this.snapshot,
            changed: true,
            effect: 'start_first_frame_watchdog',
          };
        }
        if (this.snap.state === 'reconnecting') {
          return {
            snapshot: this.snapshot,
            changed: false,
            effect: 'start_first_frame_watchdog',
          };
        }
        return { snapshot: this.snapshot, changed: false, effect: 'none' };
      }

      case 'frame_rendered': {
        if (ev.attemptId !== this.snap.attemptId) {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        if (this.snap.state === 'degraded_polling') {
          this.snap = {
            ...this.snap,
            consecutivePollErrors: 0,
            errorCode: '',
            errorMessage: '',
            activeCodec: ev.codec ?? 'jpeg',
          };
          return { snapshot: this.snapshot, changed: true, effect: 'none' };
        }
        if (
          this.snap.state === 'connecting' ||
          this.snap.state === 'waiting_first_frame' ||
          this.snap.state === 'reconnecting'
        ) {
          this.snap = {
            ...this.snap,
            state: 'streaming',
            reconnectAttempt: 0,
            tierReconnectFailures: 0,
            consecutiveDecodeFailures: 0,
            consecutivePollErrors: 0,
            errorCode: '',
            errorMessage: '',
            activeCodec: ev.codec ?? this.snap.activeCodec,
            streamEpoch: ev.streamEpoch ?? this.snap.streamEpoch,
            streamingSinceMs: ev.nowMs,
            lastReconnectDelayMs: null,
          };
          return { snapshot: this.snapshot, changed: true, effect: 'none' };
        }
        if (this.snap.state === 'streaming') {
          let nextBackoffIndex = this.snap.backoffIndex;
          if (
            nextBackoffIndex > 0 &&
            this.snap.streamingSinceMs !== null &&
            ev.nowMs - this.snap.streamingSinceMs >= STREAMING_RESET_BACKOFF_MS
          ) {
            nextBackoffIndex = 0;
          }
          const changed =
            nextBackoffIndex !== this.snap.backoffIndex ||
            this.snap.consecutiveDecodeFailures !== 0 ||
            (ev.codec !== undefined && ev.codec !== this.snap.activeCodec) ||
            (ev.streamEpoch !== undefined && ev.streamEpoch !== this.snap.streamEpoch);
          this.snap = {
            ...this.snap,
            backoffIndex: nextBackoffIndex,
            consecutiveDecodeFailures: 0,
            activeCodec: ev.codec ?? this.snap.activeCodec,
            streamEpoch: ev.streamEpoch ?? this.snap.streamEpoch,
          };
          return { snapshot: this.snapshot, changed, effect: 'none' };
        }
        return { snapshot: this.snapshot, changed: false, effect: 'none' };
      }

      case 'permission_denied': {
        if (ev.attemptId !== undefined && ev.attemptId !== this.snap.attemptId) {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        if (this.snap.state === 'disconnected') {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        this.snap = {
          ...this.snap,
          state: 'blocked_permission',
          attemptId: this.snap.attemptId + 1,
          errorCode: ev.code || 'screen_recording_denied',
          errorMessage: ev.error || '',
          streamingSinceMs: null,
          lastReconnectDelayMs: null,
        };
        return { snapshot: this.snapshot, changed: true, effect: 'stop_streams' };
      }

      case 'target_state': {
        if (this.snap.state === 'disconnected') {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        if (ev.state === 'permission_denied') {
          this.snap = {
            ...this.snap,
            state: 'blocked_permission',
            attemptId: this.snap.attemptId + 1,
            errorCode: ev.code || 'screen_recording_denied',
            errorMessage: ev.error || '',
            streamingSinceMs: null,
            lastReconnectDelayMs: null,
          };
          return { snapshot: this.snapshot, changed: true, effect: 'stop_streams' };
        }
        if (ev.state === 'offline') {
          this.snap = {
            ...this.snap,
            state: 'error',
            attemptId: this.snap.attemptId + 1,
            errorCode: ev.code || 'target_offline',
            errorMessage: ev.error || '',
            streamingSinceMs: null,
            lastReconnectDelayMs: null,
          };
          return { snapshot: this.snapshot, changed: true, effect: 'stop_streams' };
        }
        if (ev.state === 'frozen' || ev.state === 'stopped') {
          this.snap = {
            ...this.snap,
            state: 'error',
            attemptId: this.snap.attemptId + 1,
            errorCode: ev.code || 'asleep',
            errorMessage: ev.error || '',
            streamingSinceMs: null,
            lastReconnectDelayMs: null,
          };
          return { snapshot: this.snapshot, changed: true, effect: 'stop_streams' };
        }
        return { snapshot: this.snapshot, changed: false, effect: 'none' };
      }

      case 'connect_timeout': {
        if (ev.attemptId !== this.snap.attemptId) {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        return this.handleTransportFailure('stream_timeout', '', true);
      }

      case 'first_frame_timeout': {
        if (ev.attemptId !== this.snap.attemptId) {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        return this.handleTransportFailure('stream_timeout', '', true);
      }

      case 'pong_timeout': {
        if (ev.attemptId !== this.snap.attemptId) {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        return this.handleTransportFailure('stream_timeout', '', true);
      }

      case 'decoder_failed': {
        if (ev.attemptId !== this.snap.attemptId) {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        if (this.snap.state === 'streaming') {
          const nextDecodeFails = this.snap.consecutiveDecodeFailures + 1;
          if (nextDecodeFails < STREAMING_DECODE_FAIL_THRESHOLD) {
            this.snap = {
              ...this.snap,
              consecutiveDecodeFailures: nextDecodeFails,
            };
            return { snapshot: this.snapshot, changed: true, effect: 'request_keyframe' };
          }
          return this.enterReconnecting('decoder_failed', ev.error || '');
        }
        return this.handleTransportFailure('decoder_failed', ev.error || '', true);
      }

      case 'ws_error': {
        if (ev.attemptId !== this.snap.attemptId) {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        if (ev.code === 'screen_recording_denied') {
          return this.dispatch({
            type: 'permission_denied',
            attemptId: ev.attemptId,
            code: ev.code,
            error: ev.error,
          });
        }
        const retryable =
          ev.retryable !== false && !(ev.code && TERMINAL_ERROR_CODES.has(ev.code));
        return this.handleTransportFailure(ev.code || '', ev.error || '', retryable);
      }

      case 'poll_error': {
        if (ev.attemptId !== this.snap.attemptId) {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        if (ev.code === 'screen_recording_denied') {
          return this.dispatch({
            type: 'permission_denied',
            attemptId: ev.attemptId,
            code: ev.code,
            error: ev.error,
          });
        }
        if (this.snap.state !== 'degraded_polling') {
          return { snapshot: this.snapshot, changed: false, effect: 'none' };
        }
        const nextErrors = this.snap.consecutivePollErrors + 1;
        if (nextErrors >= FRAME_POLL_MAX_CONSEC_ERRORS) {
          this.snap = {
            ...this.snap,
            state: 'error',
            attemptId: this.snap.attemptId + 1,
            consecutivePollErrors: nextErrors,
            errorCode: ev.code || 'stream_timeout',
            errorMessage: ev.error || '',
            streamingSinceMs: null,
          };
          return { snapshot: this.snapshot, changed: true, effect: 'stop_streams' };
        }
        this.snap = {
          ...this.snap,
          consecutivePollErrors: nextErrors,
          errorCode: ev.code || this.snap.errorCode,
          errorMessage: ev.error || this.snap.errorMessage,
        };
        return { snapshot: this.snapshot, changed: true, effect: 'none' };
      }
    }
  }

  private handleTransportFailure(
    code: string,
    error: string,
    retryable: boolean
  ): DesktopFSMTransition {
    if (
      this.snap.state === 'disconnected' ||
      this.snap.state === 'paused' ||
      this.snap.state === 'blocked_permission' ||
      this.snap.state === 'error'
    ) {
      return { snapshot: this.snapshot, changed: false, effect: 'none' };
    }

    if (!retryable) {
      this.snap = {
        ...this.snap,
        state: 'error',
        attemptId: this.snap.attemptId + 1,
        errorCode: code || 'stream_timeout',
        errorMessage: error,
        streamingSinceMs: null,
        lastReconnectDelayMs: null,
      };
      return { snapshot: this.snapshot, changed: true, effect: 'stop_streams' };
    }

    if (this.snap.state === 'streaming') {
      return this.enterReconnecting(code, error);
    }

    if (this.snap.state === 'reconnecting') {
      const nextTotal = this.snap.reconnectAttempt + 1;
      const nextTierFails = this.snap.tierReconnectFailures + 1;
      if (nextTotal >= RECONNECT_TOTAL_FAIL_THRESHOLD) {
        this.snap = {
          ...this.snap,
          state: 'error',
          attemptId: this.snap.attemptId + 1,
          reconnectAttempt: nextTotal,
          tierReconnectFailures: nextTierFails,
          errorCode: code || 'stream_timeout',
          errorMessage: error,
          streamingSinceMs: null,
          lastReconnectDelayMs: null,
        };
        return { snapshot: this.snapshot, changed: true, effect: 'stop_streams' };
      }
      if (
        nextTierFails >= RECONNECT_TIER_FAIL_THRESHOLD &&
        this.snap.tierIndex + 1 < this.snap.tiers.length
      ) {
        return this.stepDownTier(code, error, nextTotal);
      }
      const delayMs = computeReconnectDelayMs(this.snap.backoffIndex, this.randomFn);
      this.snap = {
        ...this.snap,
        state: 'reconnecting',
        attemptId: this.snap.attemptId + 1,
        reconnectAttempt: nextTotal,
        tierReconnectFailures: nextTierFails,
        backoffIndex: Math.min(RECONNECT_BACKOFF_MS.length - 1, this.snap.backoffIndex + 1),
        errorCode: code,
        errorMessage: error,
        lastReconnectDelayMs: delayMs,
      };
      return {
        snapshot: this.snapshot,
        changed: true,
        effect: 'schedule_reconnect',
        reconnectDelayMs: delayMs,
      };
    }

    // connecting or waiting_first_frame -> immediately step down to next tier
    return this.stepDownTier(code, error, this.snap.reconnectAttempt);
  }

  private enterReconnecting(code: string, error: string): DesktopFSMTransition {
    const delayMs = computeReconnectDelayMs(this.snap.backoffIndex, this.randomFn);
    this.snap = {
      ...this.snap,
      state: 'reconnecting',
      attemptId: this.snap.attemptId + 1,
      reconnectAttempt: 0,
      tierReconnectFailures: 0,
      backoffIndex: Math.min(RECONNECT_BACKOFF_MS.length - 1, this.snap.backoffIndex + 1),
      consecutiveDecodeFailures: 0,
      errorCode: code,
      errorMessage: error,
      streamingSinceMs: null,
      lastReconnectDelayMs: delayMs,
    };
    return {
      snapshot: this.snapshot,
      changed: true,
      effect: 'schedule_reconnect',
      reconnectDelayMs: delayMs,
    };
  }

  private stepDownTier(
    code: string,
    error: string,
    reconnectAttempt: number
  ): DesktopFSMTransition {
    const nextIdx = this.snap.tierIndex + 1;
    if (nextIdx >= this.snap.tiers.length) {
      this.snap = {
        ...this.snap,
        state: 'error',
        attemptId: this.snap.attemptId + 1,
        reconnectAttempt,
        errorCode: code || 'stream_timeout',
        errorMessage: error,
        streamingSinceMs: null,
        lastReconnectDelayMs: null,
      };
      return { snapshot: this.snapshot, changed: true, effect: 'stop_streams' };
    }
    const nextTier = this.snap.tiers[nextIdx];
    this.snap = {
      ...this.snap,
      state: nextTier === 'degraded_polling' ? 'degraded_polling' : 'connecting',
      attemptId: this.snap.attemptId + 1,
      tierIndex: nextIdx,
      tier: nextTier,
      reconnectAttempt,
      tierReconnectFailures: 0,
      consecutiveDecodeFailures: 0,
      consecutivePollErrors: 0,
      errorCode: code,
      errorMessage: error,
      streamingSinceMs: null,
      lastReconnectDelayMs: null,
    };
    return { snapshot: this.snapshot, changed: true, effect: 'start_attempt' };
  }
}
