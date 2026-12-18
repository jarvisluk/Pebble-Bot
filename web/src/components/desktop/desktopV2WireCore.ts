// GENERATED FROM pebble-kit/sdk/web/desktopV2WireCore.ts
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-web-desktop.sh to update.

/**
 * Canonical Desktop V2 (PBV2) Binary Wire Protocol Core
 * Byte-for-byte compatible with pebble-kit/desktop/v2/wire.go.
 *
 * Shared across bot-hub and pebble-remote-desktop web clients via
 * pebble-kit/scripts/sync-web-desktop.sh.
 */

export const V2_WIRE_VERSION = 0x02;
export const V2_HEADER_LEN = 36;

export const MSG_CODEC_CONFIG = 0x01;
export const MSG_VIDEO_FRAME = 0x02;
export const MSG_STILL_JPEG = 0x03;

export const CODEC_H264 = 0x01;
export const CODEC_HEVC = 0x02;
export const CODEC_JPEG = 0x03;

export const FLAG_KEY = 0x01;
export const FLAG_CONFIG_CHANGED = 0x02;
export const FLAG_DISCONTINUITY = 0x04;
export const FLAG_REMOTE_FALLBACK = 0x08;
export const FLAG_IDLE_HEARTBEAT = 0x10;

// Structured constant aliases matching bot-hub web naming conventions.
export const DESKTOP_V2_VERSION = V2_WIRE_VERSION;
export const DESKTOP_V2_HEADER_SIZE = V2_HEADER_LEN;

export const DesktopV2MsgType = {
  CodecConfig: MSG_CODEC_CONFIG,
  VideoFrame: MSG_VIDEO_FRAME,
  StillJPEG: MSG_STILL_JPEG,
} as const;
export type DesktopV2MsgTypeValue =
  (typeof DesktopV2MsgType)[keyof typeof DesktopV2MsgType];

export const DesktopV2Codec = {
  H264: CODEC_H264,
  HEVC: CODEC_HEVC,
  JPEG: CODEC_JPEG,
} as const;
export type DesktopV2CodecValue =
  (typeof DesktopV2Codec)[keyof typeof DesktopV2Codec];

export const DesktopV2Flag = {
  Key: FLAG_KEY,
  ConfigChanged: FLAG_CONFIG_CHANGED,
  Discontinuity: FLAG_DISCONTINUITY,
  RemoteFallback: FLAG_REMOTE_FALLBACK,
  IdleHeartbeat: FLAG_IDLE_HEARTBEAT,
} as const;

export const DesktopV2ErrorCode = {
  ScreenRecordingDenied: 'screen_recording_denied',
  AccessibilityDenied: 'accessibility_denied',
  CaptureStalled: 'capture_stalled',
  CaptureInterrupted: 'capture_interrupted',
  StreamTimeout: 'stream_timeout',
  DecoderFailed: 'decoder_failed',
  TargetOffline: 'target_offline',
  InputDisabled: 'input_disabled',
  InputOverloaded: 'input_overloaded',
  TooManyViewers: 'too_many_viewers',
  UnsupportedSlot: 'unsupported_slot',
  PeerViewDisabled: 'peer_view_disabled',
  PeerControlDisabled: 'peer_control_disabled',
  SelfControlBlocked: 'self_control_blocked',
  AudioUnavailable: 'audio_unavailable',
  ControlHeld: 'control_held',
} as const;
export type DesktopV2ErrorCodeValue =
  (typeof DesktopV2ErrorCode)[keyof typeof DesktopV2ErrorCode];

export type PreferredCodec = 'hevc' | 'h264' | 'jpeg';
export type DesktopActiveCodec = 'hevc' | 'h264' | 'jpeg' | '';

export interface V2FrameHeader {
  version: number;
  msgType: number;
  codec: number;
  flags: number;
  streamEpoch: number;
  ptsUs: number;
  seq: number;
  payloadLen: number;
  width: number;
  height: number;
  logicalW: number;
  logicalH: number;
  logicalX: number;
  logicalY: number;
}

export interface V2CodecConfig {
  codecStr: string;
  description: Uint8Array;
}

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
  payload: Uint8Array;
}

export interface DesktopV2ParamSet {
  nalType: number;
  data: Uint8Array;
}

export interface DesktopV2CodecConfig {
  codecStr: string;
  description: Uint8Array;
  avcCOrHvcC?: Uint8Array;
  paramSets: DesktopV2ParamSet[];
}

export class DesktopV2ProtocolError extends Error {
  code: string;
  constructor(code: string, message: string) {
    super(message);
    this.name = 'DesktopV2ProtocolError';
    this.code = code;
  }
}

const utf8DecoderLenient = new TextDecoder();
const utf8DecoderFatal = new TextDecoder('utf-8', { fatal: true });
const utf8Encoder = new TextEncoder();

function toUint8Array(input: ArrayBuffer | Uint8Array): Uint8Array {
  return input instanceof Uint8Array ? input : new Uint8Array(input);
}

export function createV2FrameHeader(): V2FrameHeader {
  return {
    version: 0,
    msgType: 0,
    codec: 0,
    flags: 0,
    streamEpoch: 0,
    ptsUs: 0,
    seq: 0,
    payloadLen: 0,
    width: 0,
    height: 0,
    logicalW: 0,
    logicalH: 0,
    logicalX: 0,
    logicalY: 0,
  };
}

/**
 * Zero-allocation hot-path parser for 36-byte big-endian Desktop V2 binary frames.
 * Populates `out` in place and returns a zero-copy Uint8Array subarray for the payload,
 * avoiding per-frame DataView, header object, and wrapper object allocations.
 */
export function parseV2FrameInto(
  buf: ArrayBuffer | Uint8Array,
  out: V2FrameHeader
): Uint8Array | null {
  const bytes = toUint8Array(buf);
  const byteLength = bytes.byteLength;
  if (byteLength < V2_HEADER_LEN) return null;
  const version = bytes[0];
  if (version !== V2_WIRE_VERSION) return null;

  out.version = version;
  out.msgType = bytes[1];
  out.codec = bytes[2];
  out.flags = bytes[3];
  out.streamEpoch = (bytes[4] << 8) | bytes[5];
  // [6..7] reserved
  const ptsHi =
    ((bytes[8] << 24) | (bytes[9] << 16) | (bytes[10] << 8) | bytes[11]) >>> 0;
  const ptsLo =
    ((bytes[12] << 24) | (bytes[13] << 16) | (bytes[14] << 8) | bytes[15]) >>> 0;
  out.ptsUs = ptsHi * 4294967296 + ptsLo;
  out.seq =
    ((bytes[16] << 24) | (bytes[17] << 16) | (bytes[18] << 8) | bytes[19]) >>> 0;
  const payloadLen =
    ((bytes[20] << 24) | (bytes[21] << 16) | (bytes[22] << 8) | bytes[23]) >>> 0;
  out.payloadLen = payloadLen;
  out.width = (bytes[24] << 8) | bytes[25];
  out.height = (bytes[26] << 8) | bytes[27];
  out.logicalW = (bytes[28] << 8) | bytes[29];
  out.logicalH = (bytes[30] << 8) | bytes[31];
  out.logicalX = (((bytes[32] << 8) | bytes[33]) << 16) >> 16;
  out.logicalY = (((bytes[34] << 8) | bytes[35]) << 16) >> 16;

  const payloadEnd =
    byteLength < V2_HEADER_LEN + payloadLen
      ? byteLength
      : V2_HEADER_LEN + payloadLen;
  return bytes.subarray(V2_HEADER_LEN, payloadEnd);
}

export function parseV2Frame(
  buf: ArrayBuffer | Uint8Array
): { header: V2FrameHeader; payload: Uint8Array } | null {
  const header = createV2FrameHeader();
  const payload = parseV2FrameInto(buf, header);
  if (!payload) return null;
  return { header, payload };
}

/**
 * Zero-copy view parser for V2 CodecConfig payloads.
 * Returns a Uint8Array subarray pointing into `payload` for `description`.
 */
export function parseV2CodecConfigView(
  payload: Uint8Array
): V2CodecConfig | null {
  if (payload.byteLength < 4) return null;
  let off = 0;
  const codecStrLen = payload[off++];
  if (codecStrLen === 0 || off + codecStrLen + 2 > payload.byteLength) {
    return null;
  }

  const codecStr = utf8DecoderLenient.decode(
    payload.subarray(off, off + codecStrLen)
  );
  off += codecStrLen;

  const descLen = (payload[off] << 8) | payload[off + 1];
  off += 2;
  if (off + descLen > payload.byteLength) return null;

  const description = payload.subarray(off, off + descLen);
  return { codecStr, description };
}

export function parseV2CodecConfig(payload: Uint8Array): V2CodecConfig | null {
  const view = parseV2CodecConfigView(payload);
  if (!view) return null;
  return {
    codecStr: view.codecStr,
    description: view.description.slice(),
  };
}

/**
 * Validates that a buffer is a well-formed 4-byte length-prefixed AVCC/HVCC access unit.
 */
export function validateAvccAccessUnit(
  input: ArrayBuffer | Uint8Array
): boolean {
  const bytes = toUint8Array(input);
  const len = bytes.byteLength;
  if (len < 5) return false;
  let off = 0;
  let count = 0;
  while (off < len) {
    if (off + 4 > len) return false;
    const nalLen =
      ((bytes[off] << 24) |
        (bytes[off + 1] << 16) |
        (bytes[off + 2] << 8) |
        bytes[off + 3]) >>>
      0;
    off += 4;
    if (nalLen === 0 || off + nalLen > len) return false;
    off += nalLen;
    count++;
  }
  return count > 0 && off === len;
}

/**
 * Strict throwing header parser with full field validation and BigInt PTS.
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
  const ver = bytes[0];
  if (ver !== DESKTOP_V2_VERSION) {
    throw new DesktopV2ProtocolError(
      'invalid_version',
      `unsupported v2 protocol version 0x${ver.toString(16).padStart(2, '0')}`
    );
  }
  const msgType = bytes[1];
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
  const codec = bytes[2];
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
      `v2 msgType 0x${msgType.toString(16).padStart(2, '0')} incompatible with codec 0x${codec.toString(16).padStart(2, '0')}`
    );
  }
  const flags = bytes[3];
  const streamEpoch = (bytes[4] << 8) | bytes[5];
  const reserved = (bytes[6] << 8) | bytes[7];
  const ptsHi =
    ((bytes[8] << 24) | (bytes[9] << 16) | (bytes[10] << 8) | bytes[11]) >>> 0;
  const ptsLo =
    ((bytes[12] << 24) | (bytes[13] << 16) | (bytes[14] << 8) | bytes[15]) >>> 0;
  const ptsUsBigInt = (BigInt(ptsHi) << 32n) | BigInt(ptsLo);
  const ptsUs = ptsHi * 4294967296 + ptsLo;
  const seq =
    ((bytes[16] << 24) | (bytes[17] << 16) | (bytes[18] << 8) | bytes[19]) >>> 0;
  const payloadLen =
    ((bytes[20] << 24) | (bytes[21] << 16) | (bytes[22] << 8) | bytes[23]) >>> 0;
  const width = (bytes[24] << 8) | bytes[25];
  const height = (bytes[26] << 8) | bytes[27];
  if (width === 0 || height === 0) {
    throw new DesktopV2ProtocolError(
      'invalid_dimensions',
      `v2 frame dimensions must be > 0 (got ${width}x${height})`
    );
  }
  const logicalW = (bytes[28] << 8) | bytes[29];
  const logicalH = (bytes[30] << 8) | bytes[31];
  const rawLX = (bytes[32] << 8) | bytes[33];
  const logicalX = rawLX >= 0x8000 ? rawLX - 0x10000 : rawLX;
  const rawLY = (bytes[34] << 8) | bytes[35];
  const logicalY = rawLY >= 0x8000 ? rawLY - 0x10000 : rawLY;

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

export function parseDesktopV2Packet(
  input: ArrayBuffer | Uint8Array
): DesktopV2Packet {
  const bytes = toUint8Array(input);
  const header = parseDesktopV2Header(bytes, true);
  const payload = bytes.subarray(DESKTOP_V2_HEADER_SIZE);
  if (
    header.msgType === DesktopV2MsgType.VideoFrame &&
    !validateAvccAccessUnit(payload)
  ) {
    throw new DesktopV2ProtocolError(
      'invalid_avcc_payload',
      'v2 VideoFrame payload is not a valid 4-byte length-prefixed AVCC/HVCC access unit'
    );
  }
  return { header, payload };
}

export function parseDesktopV2CodecConfig(
  input: ArrayBuffer | Uint8Array
): DesktopV2CodecConfig {
  const bytes = toUint8Array(input);
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  let off = 0;
  if (off + 1 > bytes.byteLength) {
    throw new DesktopV2ProtocolError(
      'truncated_codec_config',
      'missing codecStrLen'
    );
  }
  const codecStrLen = view.getUint8(off);
  off += 1;
  if (codecStrLen === 0 || off + codecStrLen > bytes.byteLength) {
    throw new DesktopV2ProtocolError(
      'invalid_codec_str',
      'invalid or truncated codecStr'
    );
  }
  let codecStr: string;
  try {
    codecStr = utf8DecoderFatal.decode(
      bytes.subarray(off, off + codecStrLen)
    );
  } catch {
    throw new DesktopV2ProtocolError(
      'invalid_codec_str',
      'codecStr is not valid UTF-8'
    );
  }
  off += codecStrLen;
  if (off + 2 > bytes.byteLength) {
    throw new DesktopV2ProtocolError(
      'truncated_codec_config',
      'missing descLen'
    );
  }
  const descLen = view.getUint16(off, false);
  off += 2;
  if (off + descLen > bytes.byteLength) {
    throw new DesktopV2ProtocolError(
      'truncated_codec_config',
      'truncated avcC/hvcC description'
    );
  }
  const description = bytes.slice(off, off + descLen);
  off += descLen;
  if (off + 1 > bytes.byteLength) {
    throw new DesktopV2ProtocolError(
      'truncated_codec_config',
      'missing psCount'
    );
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
    paramSets.push({ nalType, data: bytes.slice(off, off + nalLen) });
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

export function encodeDesktopV2Packet(
  header: Omit<
    DesktopV2Header,
    'ver' | 'payloadLen' | 'ptsUsBigInt' | 'reserved'
  > & { ver?: number; reserved?: number; ptsUsBigInt?: bigint },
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
  view.setBigUint64(
    8,
    header.ptsUsBigInt ?? BigInt(Math.max(0, Math.trunc(header.ptsUs))),
    false
  );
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
  self_control_blocked: 'deskSelfControlBlocked',
  audio_unavailable: 'deskAudioUnavailable',
  control_held: 'deskControlHeld',
};

export function desktopErrorCodeToI18nKey(code?: string | null): string | null {
  if (!code) return null;
  const normalized = code.trim().toLowerCase();
  return DESKTOP_ERROR_I18N_KEYS[normalized] ?? null;
}

export const TERMINAL_V2_ERROR_CODES: ReadonlySet<string> = new Set([
  'target_offline',
  'too_many_viewers',
  'unsupported_slot',
  'peer_view_disabled',
  'self_control_blocked',
  'asleep',
]);

export function isTerminalV2Error(code?: string | null): boolean {
  if (!code) return false;
  return TERMINAL_V2_ERROR_CODES.has(code.trim().toLowerCase());
}
