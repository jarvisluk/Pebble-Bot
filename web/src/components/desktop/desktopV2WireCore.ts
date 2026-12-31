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
  FFmpegMissing: 'ffmpeg_missing',
  DisplayAsleep: 'display_asleep',
  ScreenLocked: 'screen_locked',
  NoDisplay: 'no_display',
  ControlHeld: 'control_held',
  PermissionDenied: 'permission_denied',
  Unauthorized: 'unauthorized',
  Forbidden: 'forbidden',
  FatalError: 'fatal_error',
  PolicyViolation: 'policy_violation',
} as const;

export const WS_CLOSE_POLICY_VIOLATION = 1008;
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
const EMPTY_U8 = new Uint8Array(0);

const asciiCodeScratch: number[] = [];

/**
 * Fast-path ASCII decoder for short codec strings (e.g. "avc1.640028", "hvc1.1.6.L120.90").
 * Avoids `Uint8Array.subarray()` + `TextDecoder` C++ bridge when all bytes are < 0x80.
 * Returns null if any non-ASCII byte is encountered so callers fall back to `TextDecoder`.
 */
function decodeAsciiFast(bytes: Uint8Array, start: number, len: number): string | null {
  if (len <= 64) {
    let hi = 0;
    for (let i = 0; i < len; i++) {
      const b = bytes[start + i];
      hi |= b;
      asciiCodeScratch[i] = b;
    }
    if (hi >= 0x80) return null;
    asciiCodeScratch.length = len;
    return String.fromCharCode(...asciiCodeScratch);
  }
  return null;
}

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

  const codecStr =
    decodeAsciiFast(payload, off, codecStrLen) ??
    utf8DecoderLenient.decode(payload.subarray(off, off + codecStrLen));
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
  const logicalW = (bytes[28] << 8) | bytes[29];
  const logicalH = (bytes[30] << 8) | bytes[31];
  const rawLX = (bytes[32] << 8) | bytes[33];
  const logicalX = rawLX >= 0x8000 ? rawLX - 0x10000 : rawLX;
  const rawLY = (bytes[34] << 8) | bytes[35];
  const logicalY = rawLY >= 0x8000 ? rawLY - 0x10000 : rawLY;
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
  const totalLen = bytes.byteLength;
  let off = 0;
  if (off + 1 > totalLen) {
    throw new DesktopV2ProtocolError(
      'truncated_codec_config',
      'missing codecStrLen'
    );
  }
  const codecStrLen = bytes[off++];
  if (codecStrLen === 0 || off + codecStrLen > totalLen) {
    throw new DesktopV2ProtocolError(
      'invalid_codec_str',
      'invalid or truncated codecStr'
    );
  }
  let codecStr = decodeAsciiFast(bytes, off, codecStrLen);
  if (codecStr === null) {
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
  }
  off += codecStrLen;
  if (off + 2 > totalLen) {
    throw new DesktopV2ProtocolError(
      'truncated_codec_config',
      'missing descLen'
    );
  }
  const descLen = (bytes[off] << 8) | bytes[off + 1];
  off += 2;
  if (off + descLen > totalLen) {
    throw new DesktopV2ProtocolError(
      'truncated_codec_config',
      'truncated avcC/hvcC description'
    );
  }
  const description = descLen > 0 ? bytes.slice(off, off + descLen) : EMPTY_U8;
  off += descLen;
  if (off + 1 > totalLen) {
    throw new DesktopV2ProtocolError(
      'truncated_codec_config',
      'missing psCount'
    );
  }
  const psCount = bytes[off++];
  const paramSets: DesktopV2ParamSet[] = new Array(psCount);
  for (let i = 0; i < psCount; i++) {
    if (off + 3 > totalLen) {
      throw new DesktopV2ProtocolError(
        'truncated_codec_config',
        `truncated parameter set header at index ${i}`
      );
    }
    const nalType = bytes[off];
    const nalLen = (bytes[off + 1] << 8) | bytes[off + 2];
    off += 3;
    if (off + nalLen > totalLen) {
      throw new DesktopV2ProtocolError(
        'truncated_codec_config',
        `truncated parameter set data at index ${i}`
      );
    }
    paramSets[i] = { nalType, data: bytes.slice(off, off + nalLen) };
    off += nalLen;
  }
  if (off !== totalLen) {
    throw new DesktopV2ProtocolError(
      'trailing_bytes',
      `CodecConfig has ${totalLen - off} trailing byte(s)`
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
  const desc = cfg.description ?? EMPTY_U8;
  const sets = cfg.paramSets ?? [];
  let total = 1 + codecBytes.byteLength + 2 + desc.byteLength + 1;
  for (let i = 0; i < sets.length; i++) {
    total += 3 + sets[i].data.byteLength;
  }
  const out = new Uint8Array(total);
  let off = 0;
  out[off++] = codecBytes.byteLength & 0xff;
  out.set(codecBytes, off);
  off += codecBytes.byteLength;
  const descLen = desc.byteLength;
  out[off++] = (descLen >>> 8) & 0xff;
  out[off++] = descLen & 0xff;
  if (descLen > 0) {
    out.set(desc, off);
    off += descLen;
  }
  out[off++] = sets.length & 0xff;
  for (let i = 0; i < sets.length; i++) {
    const ps = sets[i];
    const nalLen = ps.data.byteLength;
    out[off++] = ps.nalType & 0xff;
    out[off++] = (nalLen >>> 8) & 0xff;
    out[off++] = nalLen & 0xff;
    out.set(ps.data, off);
    off += nalLen;
  }
  return out;
}

/**
 * Zero-allocation packet encoder writing the 36-byte big-endian V2 header + payload
 * directly into `dst` at `offset` (no `DataView` or `BigInt` allocations).
 * Returns total bytes written, or -1 if `dst` does not have enough space.
 */
export function encodeDesktopV2PacketInto(
  header: Omit<
    DesktopV2Header,
    'ver' | 'payloadLen' | 'ptsUsBigInt' | 'reserved'
  > & { ver?: number; reserved?: number; ptsUsBigInt?: bigint },
  payload: Uint8Array,
  dst: Uint8Array,
  offset = 0
): number {
  const payloadLen = payload.byteLength;
  const total = DESKTOP_V2_HEADER_SIZE + payloadLen;
  if (offset < 0 || offset + total > dst.byteLength) return -1;

  dst[offset] = (header.ver ?? DESKTOP_V2_VERSION) & 0xff;
  dst[offset + 1] = header.msgType & 0xff;
  dst[offset + 2] = header.codec & 0xff;
  dst[offset + 3] = header.flags & 0xff;

  const epoch = header.streamEpoch;
  dst[offset + 4] = (epoch >>> 8) & 0xff;
  dst[offset + 5] = epoch & 0xff;

  const reserved = header.reserved ?? 0;
  dst[offset + 6] = (reserved >>> 8) & 0xff;
  dst[offset + 7] = reserved & 0xff;

  let ptsHi: number;
  let ptsLo: number;
  if (header.ptsUsBigInt !== undefined) {
    const big = header.ptsUsBigInt;
    ptsHi = Number((big >> 32n) & 0xffffffffn);
    ptsLo = Number(big & 0xffffffffn);
  } else {
    const pts = header.ptsUs > 0 ? Math.trunc(header.ptsUs) : 0;
    ptsHi = Math.floor(pts / 4294967296) >>> 0;
    ptsLo = pts >>> 0;
  }
  dst[offset + 8] = (ptsHi >>> 24) & 0xff;
  dst[offset + 9] = (ptsHi >>> 16) & 0xff;
  dst[offset + 10] = (ptsHi >>> 8) & 0xff;
  dst[offset + 11] = ptsHi & 0xff;
  dst[offset + 12] = (ptsLo >>> 24) & 0xff;
  dst[offset + 13] = (ptsLo >>> 16) & 0xff;
  dst[offset + 14] = (ptsLo >>> 8) & 0xff;
  dst[offset + 15] = ptsLo & 0xff;

  const seq = header.seq >>> 0;
  dst[offset + 16] = (seq >>> 24) & 0xff;
  dst[offset + 17] = (seq >>> 16) & 0xff;
  dst[offset + 18] = (seq >>> 8) & 0xff;
  dst[offset + 19] = seq & 0xff;

  dst[offset + 20] = (payloadLen >>> 24) & 0xff;
  dst[offset + 21] = (payloadLen >>> 16) & 0xff;
  dst[offset + 22] = (payloadLen >>> 8) & 0xff;
  dst[offset + 23] = payloadLen & 0xff;

  const width = header.width;
  dst[offset + 24] = (width >>> 8) & 0xff;
  dst[offset + 25] = width & 0xff;

  const height = header.height;
  dst[offset + 26] = (height >>> 8) & 0xff;
  dst[offset + 27] = height & 0xff;

  const logicalW = header.logicalW;
  dst[offset + 28] = (logicalW >>> 8) & 0xff;
  dst[offset + 29] = logicalW & 0xff;

  const logicalH = header.logicalH;
  dst[offset + 30] = (logicalH >>> 8) & 0xff;
  dst[offset + 31] = logicalH & 0xff;

  const logicalX = header.logicalX & 0xffff;
  dst[offset + 32] = (logicalX >>> 8) & 0xff;
  dst[offset + 33] = logicalX & 0xff;

  const logicalY = header.logicalY & 0xffff;
  dst[offset + 34] = (logicalY >>> 8) & 0xff;
  dst[offset + 35] = logicalY & 0xff;

  if (payloadLen > 0) {
    dst.set(payload, offset + DESKTOP_V2_HEADER_SIZE);
  }
  return total;
}

export function encodeDesktopV2Packet(
  header: Omit<
    DesktopV2Header,
    'ver' | 'payloadLen' | 'ptsUsBigInt' | 'reserved'
  > & { ver?: number; reserved?: number; ptsUsBigInt?: bigint },
  payload: Uint8Array
): Uint8Array {
  const out = new Uint8Array(DESKTOP_V2_HEADER_SIZE + payload.byteLength);
  encodeDesktopV2PacketInto(header, payload, out, 0);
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
  ffmpeg_missing: 'deskFFmpegMissing',
  display_asleep: 'deskDisplayAsleep',
  screen_locked: 'deskScreenLocked',
  permission_denied: 'deskPermissionDenied',
  no_display: 'deskNoDisplay',
};

export function desktopErrorCodeToI18nKey(code?: string | null): string | null {
  if (!code) return null;
  const direct = DESKTOP_ERROR_I18N_KEYS[code];
  if (direct !== undefined) return direct;
  return DESKTOP_ERROR_I18N_KEYS[code.trim().toLowerCase()] ?? null;
}

export const MAX_DISPLAY_WAKE_RETRIES = 1;

export const TERMINAL_V2_ERROR_CODES: ReadonlySet<string> = new Set([
  'screen_recording_denied',
  'screen_locked',
  'locked',
  'display_asleep',
  'asleep',
  'no_display',
  'target_offline',
  'too_many_viewers',
  'unsupported_slot',
  'peer_view_disabled',
  'self_control_blocked',
  'ffmpeg_missing',
  'permission_denied',
  'unauthorized',
  'forbidden',
  'fatal_error',
  'policy_violation',
  'http_401',
  'http_403',
]);

export const FATAL_V2_ERROR_CODES: ReadonlySet<string> = new Set([
  'screen_recording_denied',
  'permission_denied',
  'screen_locked',
  'locked',
  'display_asleep',
  'asleep',
  'no_display',
  'unsupported_slot',
  'unauthorized',
  'forbidden',
  'fatal_error',
  'target_offline',
  'too_many_viewers',
  'peer_view_disabled',
  'self_control_blocked',
  'ffmpeg_missing',
  'policy_violation',
  'http_401',
  'http_403',
]);

const FATAL_V2_MESSAGE_MARKERS: readonly string[] = [
  'screen_recording_denied',
  'permission_denied',
  'screen_locked',
  'host screen is locked',
  'screen is locked',
  'display_asleep',
  'host display is asleep',
  'display is asleep',
  'virtual screen is asleep',
  'no_display',
  'no active display',
  'unsupported_slot',
  'fatal_error',
  'target_offline',
  'too_many_viewers',
  'peer_view_disabled',
  'self_control_blocked',
  'ffmpeg_missing',
  'ffmpeg is required',
  'declined tccs',
  'screen recording permission',
  'http 401',
  'http 403',
  'status 401',
  'status 403',
  '401 unauthorized',
  '403 forbidden',
  'unauthorized',
  'forbidden',
  'invalid token',
  'authentication required',
];

export interface DesktopV2ParsedVideoError {
  code: string;
  message: string;
  isFatal: boolean;
  isPermissionDenied: boolean;
}

export function isTerminalV2Error(code?: string | null): boolean {
  if (!code) return false;
  if (TERMINAL_V2_ERROR_CODES.has(code)) return true;
  return TERMINAL_V2_ERROR_CODES.has(code.trim().toLowerCase());
}

export function isPermissionDeniedDesktopV2Error(
  code?: string | null,
  message?: string | null
): boolean {
  const cleanCode = (code || '').trim().toLowerCase();
  if (cleanCode === 'screen_recording_denied' || cleanCode === 'permission_denied') {
    return true;
  }
  const lowerMsg = (message || '').trim().toLowerCase();
  return (
    lowerMsg.includes('screen_recording_denied') ||
    lowerMsg.includes('permission_denied') ||
    lowerMsg.includes('declined tccs') ||
    lowerMsg.includes('screen recording permission')
  );
}

export function isScreenLockedDesktopV2Error(
  code?: string | null,
  message?: string | null
): boolean {
  const cleanCode = (code || '').trim().toLowerCase();
  if (cleanCode === 'screen_locked' || cleanCode === 'locked') {
    return true;
  }
  const lowerMsg = (message || '').trim().toLowerCase();
  return (
    lowerMsg.includes('screen_locked') ||
    lowerMsg.includes('host screen is locked') ||
    lowerMsg.includes('screen is locked')
  );
}

export function isDisplayAsleepDesktopV2Error(
  code?: string | null,
  message?: string | null
): boolean {
  const cleanCode = (code || '').trim().toLowerCase();
  if (cleanCode === 'display_asleep' || cleanCode === 'asleep') {
    return true;
  }
  const lowerMsg = (message || '').trim().toLowerCase();
  return (
    lowerMsg.includes('display_asleep') ||
    lowerMsg.includes('host display is asleep') ||
    lowerMsg.includes('display is asleep') ||
    lowerMsg.includes('virtual screen is asleep')
  );
}

export function isNoDisplayDesktopV2Error(
  code?: string | null,
  message?: string | null
): boolean {
  const cleanCode = (code || '').trim().toLowerCase();
  if (cleanCode === 'no_display') {
    return true;
  }
  const lowerMsg = (message || '').trim().toLowerCase();
  return lowerMsg.includes('no_display') || lowerMsg.includes('no active display');
}

/**
 * Returns true only when the error indicates a sleeping display (never locked)
 * and the caller has not exhausted MAX_DISPLAY_WAKE_RETRIES (1 bounded wake attempt).
 */
export function shouldAttemptDisplayWakeRetry(
  code?: string | null,
  message?: string | null,
  priorWakeAttempts = 0
): boolean {
  if (!Number.isFinite(priorWakeAttempts) || priorWakeAttempts < 0 || priorWakeAttempts >= MAX_DISPLAY_WAKE_RETRIES) {
    return false;
  }
  if (isScreenLockedDesktopV2Error(code, message)) {
    return false;
  }
  return isDisplayAsleepDesktopV2Error(code, message);
}

function normalizeCanonicalDesktopV2Code(rawCode?: string | null): string {
  const clean = (rawCode || '').trim().toLowerCase();
  if (clean === 'locked') return 'screen_locked';
  if (clean === 'asleep') return 'display_asleep';
  return clean;
}

export function isHttp401ErrorMessage(message?: string | null): boolean {
  const m = (message || '').trim().toLowerCase();
  if (!m) return false;
  return (
    m.includes('http 401') ||
    m.includes('http_401') ||
    m.includes('status 401') ||
    m.includes('code=401') ||
    m.includes('(401)') ||
    (m.includes('unauthorized') && m.includes('401'))
  );
}

export function isFatalDesktopV2CodeOrMessage(
  code?: string | null,
  message?: string | null
): boolean {
  const cleanCode = (code || '').trim().toLowerCase();
  if (cleanCode && FATAL_V2_ERROR_CODES.has(cleanCode)) return true;
  const lowerMsg = (message || '').trim().toLowerCase();
  if (lowerMsg) {
    for (const marker of FATAL_V2_MESSAGE_MARKERS) {
      if (lowerMsg.includes(marker)) return true;
    }
  }
  return false;
}

export interface DesktopV2ConnectStage {
  stage: string;
  traceId: string;
  detail: string;
  transport: string;
  route: string;
  peerAddr: string;
  elapsedMs: number;
  attempt: number;
  warning: string;
  errorCode: string;
  errorMessage: string;
  permissionRequired: boolean;
  isFatal: boolean;
  isStallWarning: boolean;
  isDecodingPhase: boolean;
}

/**
 * Canonical parser for ANY `connect_stage` JSON frame (progress, `stall_warning`, or `fatal_error`).
 */
export function parseDesktopV2ConnectStage(
  raw: string
): DesktopV2ConnectStage | null {
  if (!raw || !raw.includes('"connect_stage"')) return null;
  let obj: Record<string, unknown>;
  try {
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object') return null;
    obj = parsed as Record<string, unknown>;
  } catch {
    return null;
  }
  const msgType = typeof obj.type === 'string' ? obj.type.trim().toLowerCase() : '';
  if (msgType !== 'connect_stage') return null;
  const pickStr = (...keys: string[]): string => {
    for (const k of keys) {
      const v = obj[k];
      if (typeof v === 'string' && v.trim()) return v.trim();
    }
    return '';
  };
  const stage = pickStr('stage').toLowerCase();
  if (!stage) return null;
  const errorCode = pickStr('errorCode', 'code').toLowerCase();
  const errorMessage = pickStr('error', 'message', 'detail');
  const isFatal = stage === 'fatal_error';
  const permissionRequired =
    obj.permissionRequired === true ||
    (isFatal && isPermissionDeniedDesktopV2Error(errorCode, errorMessage));
  return {
    stage,
    traceId: pickStr('traceId'),
    detail: pickStr('detail'),
    transport: pickStr('transport'),
    route: pickStr('route'),
    peerAddr: pickStr('peerAddr'),
    elapsedMs: typeof obj.elapsedMs === 'number' && Number.isFinite(obj.elapsedMs) ? obj.elapsedMs : 0,
    attempt: typeof obj.attempt === 'number' && Number.isFinite(obj.attempt) ? Math.trunc(obj.attempt) : 0,
    warning: pickStr('warning'),
    errorCode,
    errorMessage,
    permissionRequired,
    isFatal,
    isStallWarning: stage === 'stall_warning',
    isDecodingPhase: stage === 'capture_starting' || stage === 'first_frame_proxied',
  };
}

/**
 * Returns a stable i18n message key for a canonical Desktop V2 error code.
 */
export function desktopV2ErrorMessageKey(code?: string | null): string {
  switch ((code || '').trim().toLowerCase()) {
    case 'screen_recording_denied': return 'desktop_err_screen_recording_denied';
    case 'permission_denied': return 'desktop_err_permission_denied';
    case 'unsupported_slot': return 'desktop_err_unsupported_slot';
    case 'unauthorized':
    case 'http_401': return 'desktop_err_unauthorized';
    case 'forbidden':
    case 'http_403': return 'desktop_err_forbidden';
    case 'target_offline': return 'desktop_err_target_offline';
    case 'too_many_viewers': return 'desktop_err_too_many_viewers';
    case 'peer_view_disabled': return 'desktop_err_peer_view_disabled';
    case 'self_control_blocked': return 'desktop_err_self_control_blocked';
    case 'ffmpeg_missing': return 'desktop_err_ffmpeg_missing';
    case 'display_asleep':
    case 'asleep': return 'desktop_err_display_asleep';
    case 'screen_locked':
    case 'locked': return 'desktop_err_screen_locked';
    case 'no_display': return 'desktop_err_no_display';
    case 'fatal_error': return 'desktop_err_fatal';
    case 'policy_violation': return 'desktop_err_policy_violation';
    default: return 'desktop_err_generic';
  }
}

export function desktopV2HumanReadableError(
  rawMessage?: string | null,
  code?: string | null
): string {
  const trimmedMsg = (rawMessage || '').trim();
  const cleanCode = normalizeCanonicalDesktopV2Code(code);
  if (trimmedMsg && normalizeCanonicalDesktopV2Code(trimmedMsg) !== cleanCode) {
    return trimmedMsg;
  }
  switch (cleanCode) {
    case 'screen_recording_denied':
      return 'Screen Recording permission is required on the remote host.';
    case 'permission_denied':
      return 'Permission denied by the remote host.';
    case 'unsupported_slot':
      return 'Requested desktop display slot is not supported by the remote host.';
    case 'unauthorized':
    case 'http_401':
      return 'Authentication failed or pairing expired. Please re-pair with the remote host.';
    case 'forbidden':
    case 'http_403':
      return 'Access forbidden by the remote host.';
    case 'target_offline':
      return 'Target desktop is offline.';
    case 'too_many_viewers':
      return 'Too many active viewers connected to the remote host.';
    case 'peer_view_disabled':
      return 'Remote desktop viewing is disabled on this host.';
    case 'self_control_blocked':
      return 'Cannot connect a host to itself.';
    case 'ffmpeg_missing':
      return 'FFmpeg is required on this host to enable video streaming.';
    case 'display_asleep':
    case 'asleep':
      return 'Host display is asleep.';
    case 'screen_locked':
    case 'locked':
      return 'Host screen is locked.';
    case 'no_display':
      return 'No active display is available on the remote host.';
    case 'fatal_error':
      return 'Remote desktop stream failed with a fatal error.';
    case 'policy_violation':
      return 'Connection rejected by remote host (policy violation).';
    default:
      if (trimmedMsg) return trimmedMsg;
      if (cleanCode) return cleanCode;
      return 'Desktop stream error';
  }
}

/**
 * Canonical classifier for Desktop V2 video WebSocket JSON text frames
 * (`error`, `connect_stage` with `stage === "fatal_error"`, and `target_state`).
 */
export function parseDesktopV2ServerTextError(
  raw: string
): DesktopV2ParsedVideoError | null {
  if (
    !raw ||
    (!raw.includes('"error"') &&
      !raw.includes('"connect_stage"') &&
      !raw.includes('"target_state"') &&
      !raw.includes('"fatal_error"') &&
      !raw.includes('"permissionRequired"') &&
      !raw.includes('"screen_recording_denied"') &&
      !raw.includes('"screen_locked"') &&
      !raw.includes('"display_asleep"') &&
      !raw.includes('"no_display"'))
  ) {
    return null;
  }
  let obj: Record<string, unknown>;
  try {
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object') return null;
    obj = parsed as Record<string, unknown>;
  } catch {
    return null;
  }
  const msgType = typeof obj.type === 'string' ? obj.type.trim().toLowerCase() : '';
  const pickStr = (...keys: string[]): string => {
    for (const k of keys) {
      const v = obj[k];
      if (typeof v === 'string' && v.trim()) return v.trim();
    }
    return '';
  };

  if (msgType === 'error') {
    const rawCode = normalizeCanonicalDesktopV2Code(pickStr('code', 'errorCode'));
    const rawMessage = pickStr('error', 'message', 'detail');
    const retryable = typeof obj.retryable === 'boolean' ? obj.retryable : undefined;
    const permDenied =
      obj.permissionRequired === true ||
      isPermissionDeniedDesktopV2Error(rawCode, rawMessage);
    const effectiveCode =
      rawCode ||
      (permDenied
        ? 'screen_recording_denied'
        : isScreenLockedDesktopV2Error('', rawMessage)
          ? 'screen_locked'
          : isDisplayAsleepDesktopV2Error('', rawMessage)
            ? 'display_asleep'
            : isNoDisplayDesktopV2Error('', rawMessage)
              ? 'no_display'
              : '');
    const isFatal =
      permDenied ||
      retryable === false ||
      isFatalDesktopV2CodeOrMessage(effectiveCode, rawMessage);
    return {
      code: effectiveCode,
      message: desktopV2HumanReadableError(rawMessage, effectiveCode),
      isFatal,
      isPermissionDenied: permDenied,
    };
  }

  if (msgType === 'connect_stage') {
    const stage = pickStr('stage').toLowerCase();
    if (stage !== 'fatal_error') return null;
    const rawCode = normalizeCanonicalDesktopV2Code(pickStr('errorCode', 'code')) || 'fatal_error';
    const rawMessage = pickStr('error', 'message', 'detail');
    const permDenied =
      obj.permissionRequired === true ||
      isPermissionDeniedDesktopV2Error(rawCode, rawMessage);
    const effectiveCode =
      !rawCode && permDenied ? 'screen_recording_denied' : rawCode || 'fatal_error';
    return {
      code: effectiveCode,
      message: desktopV2HumanReadableError(rawMessage, effectiveCode),
      isFatal: true,
      isPermissionDenied: permDenied,
    };
  }

  if (msgType === 'target_state') {
    const stateStr = pickStr('state').toLowerCase();
    const rawCode = normalizeCanonicalDesktopV2Code(pickStr('code', 'errorCode'));
    const rawMessage = pickStr('error', 'message', 'detail');
    const permDenied =
      obj.permissionRequired === true ||
      stateStr === 'permission_denied' ||
      isPermissionDeniedDesktopV2Error(rawCode, rawMessage);
    const isOffline = stateStr === 'offline';
    const isLocked =
      stateStr === 'locked' ||
      stateStr === 'screen_locked' ||
      isScreenLockedDesktopV2Error(rawCode, rawMessage);
    const isAsleep =
      stateStr === 'asleep' ||
      stateStr === 'display_asleep' ||
      isDisplayAsleepDesktopV2Error(rawCode, rawMessage);
    const isNoDisplay =
      stateStr === 'no_display' || isNoDisplayDesktopV2Error(rawCode, rawMessage);
    if (!permDenied && !isOffline && !isLocked && !isAsleep && !isNoDisplay && !rawCode && !rawMessage) {
      return null;
    }
    const effectiveCode =
      rawCode ||
      (permDenied
        ? 'screen_recording_denied'
        : isLocked
          ? 'screen_locked'
          : isAsleep
            ? 'display_asleep'
            : isNoDisplay
              ? 'no_display'
              : isOffline
                ? 'target_offline'
                : '');
    const retryable = typeof obj.retryable === 'boolean' ? obj.retryable : undefined;
    const isFatal =
      permDenied ||
      isOffline ||
      isLocked ||
      isAsleep ||
      isNoDisplay ||
      retryable === false ||
      isFatalDesktopV2CodeOrMessage(effectiveCode, rawMessage);
    return {
      code: effectiveCode,
      message: desktopV2HumanReadableError(rawMessage, effectiveCode),
      isFatal,
      isPermissionDenied: permDenied,
    };
  }

  return null;
}

/**
 * Canonical classifier for WebSocket close events (e.g. code 1008 Policy Violation or fatal reason).
 */
export function classifyDesktopV2SocketClose(
  closeCode: number,
  reason?: string | null,
  existingErrorMessage?: string | null
): DesktopV2ParsedVideoError | null {
  const trimmed = (reason || '').trim();
  const lower = trimmed.toLowerCase();
  const normalizedReasonCode = normalizeCanonicalDesktopV2Code(lower);
  const existingTrimmed = (existingErrorMessage || '').trim();
  const isPolicyViolation = closeCode === WS_CLOSE_POLICY_VIOLATION;
  const reasonFatal = isFatalDesktopV2CodeOrMessage(normalizedReasonCode, trimmed);
  const existingFatal =
    existingTrimmed.length > 0 && isFatalDesktopV2CodeOrMessage('', existingTrimmed);
  if (!isPolicyViolation && !reasonFatal && !existingFatal) return null;

  const permDenied =
    isPermissionDeniedDesktopV2Error(lower, trimmed) ||
    isPermissionDeniedDesktopV2Error('', existingTrimmed);
  const effectiveCode = permDenied
    ? lower.includes('screen_recording_denied') ||
      existingTrimmed.toLowerCase().includes('screen_recording_denied')
      ? 'screen_recording_denied'
      : 'permission_denied'
    : normalizedReasonCode || (isPolicyViolation ? 'policy_violation' : 'fatal_error');

  const message =
    existingTrimmed && normalizeCanonicalDesktopV2Code(existingTrimmed) !== effectiveCode
      ? existingTrimmed
      : trimmed && normalizeCanonicalDesktopV2Code(trimmed) !== effectiveCode
        ? trimmed
        : isPolicyViolation && !trimmed && !permDenied
          ? `Connection rejected by remote host (${closeCode})`
          : desktopV2HumanReadableError(trimmed, effectiveCode);

  return {
    code: effectiveCode,
    message,
    isFatal: true,
    isPermissionDenied: permDenied,
  };
}

/**
 * Shared loopback hostname check for local-session 401 cookie refresh across Web clients.
 */
export function isLoopbackHostname(hostname?: string | null): boolean {
  const host = (hostname || '').trim().toLowerCase();
  return (
    host === '127.0.0.1' ||
    host === 'localhost' ||
    host === '::1' ||
    host === '[::1]'
  );
}

/**
 * Single-pass zero-JSON.parse fast extractor for V2 video WebSocket text frames
 * (`ready` and `error`), replacing separate scans on the hot path.
 */
export function parseVideoTextMessageFast(
  raw: string
): { kind: 'ready'; codec: PreferredCodec } | { kind: 'error'; error: string } | null {
  const typeIdx = raw.indexOf('"type"');
  if (typeIdx === -1) return null;
  let p = typeIdx + 6;
  const n = raw.length;
  while (p < n && (raw.charCodeAt(p) === 32 || raw.charCodeAt(p) === 9 || raw.charCodeAt(p) === 58)) p++;
  if (p >= n || raw.charCodeAt(p) !== 34) return null;
  p++;
  const typeStart = p;
  while (p < n && raw.charCodeAt(p) !== 34) {
    if (raw.charCodeAt(p) === 92) return null;
    p++;
  }
  if (p >= n) return null;
  const typeLen = p - typeStart;

  if (
    typeLen === 5 &&
    raw.charCodeAt(typeStart) === 114 &&
    raw.charCodeAt(typeStart + 1) === 101 &&
    raw.charCodeAt(typeStart + 2) === 97 &&
    raw.charCodeAt(typeStart + 3) === 100 &&
    raw.charCodeAt(typeStart + 4) === 121
  ) {
    const codecIdx = raw.indexOf('"codec"');
    if (codecIdx === -1) return null;
    let c = codecIdx + 7;
    while (c < n && (raw.charCodeAt(c) === 32 || raw.charCodeAt(c) === 9 || raw.charCodeAt(c) === 58)) c++;
    if (c >= n || raw.charCodeAt(c) !== 34) return null;
    c++;
    const cs = c;
    while (c < n && raw.charCodeAt(c) !== 34) {
      if (raw.charCodeAt(c) === 92) return null;
      c++;
    }
    if (c >= n || c - cs !== 4) return null;
    const c0 = raw.charCodeAt(cs) | 32;
    const c1 = raw.charCodeAt(cs + 1) | 32;
    const c2 = raw.charCodeAt(cs + 2) | 32;
    const c3 = raw.charCodeAt(cs + 3) | 32;
    if (c0 === 104 && c1 === 101 && c2 === 118 && c3 === 99) return { kind: 'ready', codec: 'hevc' };
    if (c0 === 104 && c1 === 50 && c2 === 54 && c3 === 52) return { kind: 'ready', codec: 'h264' };
    if (c0 === 106 && c1 === 112 && c2 === 101 && c3 === 103) return { kind: 'ready', codec: 'jpeg' };
    return null;
  }

  if (
    typeLen === 5 &&
    raw.charCodeAt(typeStart) === 101 &&
    raw.charCodeAt(typeStart + 1) === 114 &&
    raw.charCodeAt(typeStart + 2) === 114 &&
    raw.charCodeAt(typeStart + 3) === 111 &&
    raw.charCodeAt(typeStart + 4) === 114
  ) {
    const errIdx = raw.indexOf('"error":');
    if (errIdx === -1) return null;
    let e = errIdx + 8;
    while (e < n && (raw.charCodeAt(e) === 32 || raw.charCodeAt(e) === 9)) e++;
    if (e >= n || raw.charCodeAt(e) !== 34) return null;
    e++;
    const es = e;
    while (e < n) {
      const ch = raw.charCodeAt(e);
      if (ch === 34) {
        return e > es ? { kind: 'error', error: raw.slice(es, e) } : null;
      }
      if (ch === 92 || ch < 32) return null;
      e++;
    }
    return null;
  }

  return null;
}

/**
 * Zero-JSON.parse fast extractor for `{"type":"error","error":"..."}` messages
 * on the V2 video WebSocket. Returns null for non-error or escaped payloads.
 */
export function parseVideoErrorFast(raw: string): string | null {
  if (raw.indexOf('"type":"error"') === -1) return null;
  const keyIdx = raw.indexOf('"error":');
  if (keyIdx === -1) return null;
  let p = keyIdx + 8;
  const n = raw.length;
  while (p < n && (raw.charCodeAt(p) === 32 || raw.charCodeAt(p) === 9)) p++;
  if (p >= n || raw.charCodeAt(p) !== 34) return null;
  p++;
  const start = p;
  while (p < n) {
    const ch = raw.charCodeAt(p);
    if (ch === 34) {
      return p > start ? raw.slice(start, p) : null;
    }
    if (ch === 92 || ch < 32) return null;
    p++;
  }
  return null;
}

/**
 * Zero-object-spread fast encoder for display switch control messages.
 */
export function encodeDisplaySwitchControl(seqId: number, displayId: string | number): string {
  if (typeof displayId === 'number') {
    return `{"id":${seqId},"type":"switch_display","displayId":${displayId}}`;
  }
  let cleanId = displayId;
  for (let i = 0; i < displayId.length; i++) {
    const c = displayId.charCodeAt(i);
    if (c < 0x20 || c === 34 || c === 92) {
      cleanId = JSON.stringify(displayId).slice(1, -1);
      break;
    }
  }
  return `{"id":${seqId},"type":"switch_display","displayId":"${cleanId}"}`;
}
