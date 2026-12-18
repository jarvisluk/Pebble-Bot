export const DESKTOP_V2_VERSION = 0x02; export const DESKTOP_V2_HEADER_SIZE = 36; export const DesktopV2MsgType = { CodecConfig: 0x01, VideoFrame: 0x02, StillJPEG: 0x03 } as const; export type DesktopV2MsgTypeValue = (typeof DesktopV2MsgType)[keyof typeof DesktopV2MsgType]; export const DesktopV2Codec = { H264: 0x01, HEVC: 0x02, JPEG: 0x03 } as const; export type DesktopV2CodecValue = (typeof DesktopV2Codec)[keyof typeof DesktopV2Codec]; export const DesktopV2Flag = { Key: 0x01, ConfigChanged: 0x02, Discontinuity: 0x04, RemoteFallback: 0x08, IdleHeartbeat: 0x10 } as const; export const WS_CONNECT_TIMEOUT_MS = 2_500; export const FIRST_FRAME_WATCHDOG_MS = 3_000; export const PING_INTERVAL_MS = 5_000; export const PONG_TIMEOUT_MS = 15_000; export const RECONNECT_BACKOFF_MS = [500, 1000, 2000, 4000, 8000] as const; export const RECONNECT_JITTER_RATIO = 0.2; export const STREAMING_RESET_BACKOFF_MS = 10_000; export const FRAME_POLL_TIMEOUT_MS = 3_000; export const FRAME_POLL_MAX_CONSEC_ERRORS = 2; export const INITIAL_TIER_MAX_RETRIES = 0; export const TRANSIENT_OFFLINE_MAX_RETRIES = 2; export const RECONNECT_TIER_FAIL_THRESHOLD = 3; export const RECONNECT_TOTAL_FAIL_THRESHOLD = 5; export const STREAMING_DECODE_FAIL_THRESHOLD = 3; export type DesktopSessionState = | 'disconnected' | 'connecting' | 'waiting_first_frame' | 'streaming' | 'reconnecting' | 'degraded_polling' | 'paused' | 'blocked_permission' | 'error'; export type DesktopTransportTier = | 'v2-hevc' | 'v2-h264' | 'v2-jpeg' | 'v1-hevc' | 'v1-h264' | 'degraded_polling'; export type DesktopActiveCodec = 'hevc' | 'h264' | 'jpeg' | '';
export interface DesktopV2Header { ver: number; msgType: DesktopV2MsgTypeValue; codec: DesktopV2CodecValue; flags: number; streamEpoch: number; reserved: number; ptsUs: number; ptsUsBigInt: bigint; seq: number; payloadLen: number; width: number; height: number; logicalW: number; logicalH: number; logicalX: number; logicalY: number; } export interface DesktopV2Packet { header: DesktopV2Header; payload: Uint8Array; } export interface DesktopV2ParamSet { nalType: number; data: Uint8Array; } export interface DesktopV2CodecConfig { codecStr: string; description: Uint8Array; avcCOrHvcC?: Uint8Array; paramSets: DesktopV2ParamSet[]; } export interface DesktopDisplayMetrics { logicalX: number; logicalY: number; logicalWidth: number; logicalHeight: number; pixelWidth: number; pixelHeight: number; }
export interface DesktopDisplayInfo { id: string; name?: string; primary?: boolean; width?: number; height?: number; logicalX?: number; logicalY?: number; logicalWidth?: number; logicalHeight?: number; pixelWidth?: number; pixelHeight?: number; scale?: number; }
export interface DesktopClipboardPayload { text?: string; mime?: string; imageBase64?: string; auto?: boolean; }
export type DesktopCursorCss = 'default' | 'pointer' | 'text' | 'grab' | 'grabbing' | 'ew-resize' | 'ns-resize' | 'nesw-resize' | 'nwse-resize' | 'crosshair' | 'not-allowed' | 'wait' | 'move' | 'none';
export type DesktopGestureKind = 'pinch' | 'mission_control' | 'app_expose' | 'swipe_left' | 'swipe_right';
export type DesktopPointerType = 'mouse' | 'touch' | 'pen';
export type DesktopQualityPreset = 'auto' | 'low' | 'medium' | 'high' | 'ultra';
export const DESKTOP_QUALITY_PRESETS: readonly DesktopQualityPreset[] = ['auto', 'low', 'medium', 'high', 'ultra'];
export function normalizeDesktopQualityPreset(raw?: string | null): DesktopQualityPreset {
  const clean = (raw || '').trim().toLowerCase();
  if (clean === 'low' || clean === 'medium' || clean === 'high' || clean === 'ultra') {
    return clean;
  }
  return 'auto';
}
export function buildTypeTextControlMsg(id: number, text: string): { type: 'type_text'; id: number; text: string } {
  return { type: 'type_text', id, text };
}
export function buildReleaseAllControlMsg(id: number): { type: 'release_all'; id: number } {
  return { type: 'release_all', id };
}
export function buildRefreshStreamControlMsg(id: number): { type: 'refresh_stream'; id: number } {
  return { type: 'refresh_stream', id };
}
export type DesktopPermissionStatus = | 'granted' | 'denied' | 'not_determined' | 'unsupported' | string; export interface DesktopPermissionsState { screenRecording?: DesktopPermissionStatus; accessibility?: DesktopPermissionStatus; }
export type DesktopMouseButton = 'left' | 'right' | 'middle' | 'back' | 'forward';
export interface DesktopV2InputEvent { kind: | 'move' | 'down' | 'up' | 'click' | 'double_click' | 'right_click' | 'wheel' | 'keydown' | 'keyup' | 'key' | 'text' | 'type' | 'gesture'; nx?: number; ny?: number; x?: number; y?: number; button?: DesktopMouseButton; clickCount?: number; dx?: number; dy?: number; relative?: boolean; gesture?: DesktopGestureKind | string; scale?: number; pressure?: number; tiltX?: number; tiltY?: number; pointerType?: DesktopPointerType | string; key?: string; code?: string; shift?: boolean; ctrl?: boolean; alt?: boolean; meta?: boolean; repeat?: boolean; text?: string; windowId?: string; app?: string; }
const REMOTE_CURSOR_CSS_MAP: Readonly<Record<string, DesktopCursorCss>> = {
  default: 'default',
  arrow: 'default',
  pointer: 'pointer',
  pointing_hand: 'pointer',
  hand: 'pointer',
  text: 'text',
  ibeam: 'text',
  i_beam: 'text',
  grab: 'grab',
  open_hand: 'grab',
  grabbing: 'grabbing',
  closed_hand: 'grabbing',
  'ew-resize': 'ew-resize',
  resize_ew: 'ew-resize',
  resize_left_right: 'ew-resize',
  'ns-resize': 'ns-resize',
  resize_ns: 'ns-resize',
  resize_up_down: 'ns-resize',
  'nesw-resize': 'nesw-resize',
  resize_nesw: 'nesw-resize',
  'nwse-resize': 'nwse-resize',
  resize_nwse: 'nwse-resize',
  crosshair: 'crosshair',
  'not-allowed': 'not-allowed',
  not_allowed: 'not-allowed',
  forbidden: 'not-allowed',
  wait: 'wait',
  progress: 'wait',
  move: 'move',
  'all-scroll': 'move',
  none: 'none',
  hidden: 'none',
};
export function mapRemoteCursorShapeToCss(shape?: string | null): DesktopCursorCss {
  if (!shape) return 'default';
  const normalized = shape.trim().toLowerCase();
  return REMOTE_CURSOR_CSS_MAP[normalized] ?? 'default';
}
export class DesktopV2ProtocolError extends Error {
  code: string; constructor(code: string, message: string) { super(message); this.name = 'DesktopV2ProtocolError'; this.code = code; }
}
const utf8Decoder = new TextDecoder('utf-8', { fatal: true }); const utf8Encoder = new TextEncoder(); function toUint8Array(input: ArrayBuffer | Uint8Array): Uint8Array { return input instanceof Uint8Array ? input : new Uint8Array(input); }
export function parseDesktopV2Header(
  input: ArrayBuffer | Uint8Array, validateTotalLength = true
): DesktopV2Header {
  const bytes = toUint8Array(input);
  if (bytes.byteLength < DESKTOP_V2_HEADER_SIZE) { throw new DesktopV2ProtocolError('truncated_header', `v2 frame shorter than ${DESKTOP_V2_HEADER_SIZE} bytes (got ${bytes.byteLength})`); }
  const ver = bytes[0]; if (ver !== DESKTOP_V2_VERSION) { throw new DesktopV2ProtocolError('invalid_version', `unsupported v2 protocol version 0x${ver.toString(16).padStart(2, '0')}`); }
  const msgType = bytes[1]; if (msgType !== DesktopV2MsgType.CodecConfig && msgType !== DesktopV2MsgType.VideoFrame && msgType !== DesktopV2MsgType.StillJPEG) { throw new DesktopV2ProtocolError('invalid_msg_type', `unknown v2 msgType 0x${msgType.toString(16).padStart(2, '0')}`); }
  const codec = bytes[2]; if (codec !== DesktopV2Codec.H264 && codec !== DesktopV2Codec.HEVC && codec !== DesktopV2Codec.JPEG) { throw new DesktopV2ProtocolError('invalid_codec', `unknown v2 codec 0x${codec.toString(16).padStart(2, '0')}`); }
  if ((msgType === DesktopV2MsgType.StillJPEG && codec !== DesktopV2Codec.JPEG) || (msgType !== DesktopV2MsgType.StillJPEG && codec === DesktopV2Codec.JPEG)) { throw new DesktopV2ProtocolError('codec_mismatch', `v2 msgType 0x${msgType.toString(16).padStart(2, '0')} incompatible with codec 0x${codec .toString(16) .padStart(2, '0')}`); }
  const flags = bytes[3];
  const streamEpoch = (bytes[4] << 8) | bytes[5];
  const reserved = (bytes[6] << 8) | bytes[7];
  const ptsHi = ((bytes[8] << 24) | (bytes[9] << 16) | (bytes[10] << 8) | bytes[11]) >>> 0;
  const ptsLo = ((bytes[12] << 24) | (bytes[13] << 16) | (bytes[14] << 8) | bytes[15]) >>> 0;
  const ptsUsBigInt = (BigInt(ptsHi) << 32n) | BigInt(ptsLo);
  const ptsUs = ptsHi * 4294967296 + ptsLo;
  const seq = ((bytes[16] << 24) | (bytes[17] << 16) | (bytes[18] << 8) | bytes[19]) >>> 0;
  const payloadLen = ((bytes[20] << 24) | (bytes[21] << 16) | (bytes[22] << 8) | bytes[23]) >>> 0;
  const width = (bytes[24] << 8) | bytes[25];
  const height = (bytes[26] << 8) | bytes[27];
  if (width === 0 || height === 0) { throw new DesktopV2ProtocolError('invalid_dimensions', `v2 frame dimensions must be > 0 (got ${width}x${height})`); }
  const logicalW = (bytes[28] << 8) | bytes[29];
  const logicalH = (bytes[30] << 8) | bytes[31];
  const rawLX = (bytes[32] << 8) | bytes[33];
  const logicalX = rawLX >= 0x8000 ? rawLX - 0x10000 : rawLX;
  const rawLY = (bytes[34] << 8) | bytes[35];
  const logicalY = rawLY >= 0x8000 ? rawLY - 0x10000 : rawLY;
  if (validateTotalLength) { const expected = DESKTOP_V2_HEADER_SIZE + payloadLen; if (bytes.byteLength < expected) { throw new DesktopV2ProtocolError('truncated_payload', `v2 frame truncated: expected ${expected} bytes, got ${bytes.byteLength}`); } if (bytes.byteLength > expected) { throw new DesktopV2ProtocolError('trailing_bytes', `v2 frame has trailing bytes: expected ${expected} bytes, got ${bytes.byteLength}`); } } return { ver, msgType, codec, flags, streamEpoch, reserved, ptsUs, ptsUsBigInt, seq, payloadLen, width, height, logicalW, logicalH, logicalX, logicalY };
}
export function parseDesktopV2Packet(input: ArrayBuffer | Uint8Array): DesktopV2Packet { const bytes = toUint8Array(input); const header = parseDesktopV2Header(bytes, true); const payload = bytes.subarray(DESKTOP_V2_HEADER_SIZE); if (header.msgType === DesktopV2MsgType.VideoFrame && !validateAvccAccessUnit(payload)) { throw new DesktopV2ProtocolError('invalid_avcc_payload', 'v2 VideoFrame payload is not a valid 4-byte length-prefixed AVCC/HVCC access unit'); } return { header, payload }; }
export function parseDesktopV2CodecConfig(input: ArrayBuffer | Uint8Array): DesktopV2CodecConfig {
  const bytes = toUint8Array(input); const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength); let off = 0; if (off + 1 > bytes.byteLength) { throw new DesktopV2ProtocolError('truncated_codec_config', 'missing codecStrLen'); } const codecStrLen = view.getUint8(off); off += 1; if (codecStrLen === 0 || off + codecStrLen > bytes.byteLength) { throw new DesktopV2ProtocolError('invalid_codec_str', 'invalid or truncated codecStr'); } let codecStr: string; try { codecStr = utf8Decoder.decode(bytes.subarray(off, off + codecStrLen)); } catch { throw new DesktopV2ProtocolError('invalid_codec_str', 'codecStr is not valid UTF-8'); } off += codecStrLen; if (off + 2 > bytes.byteLength) { throw new DesktopV2ProtocolError('truncated_codec_config', 'missing descLen'); } const descLen = view.getUint16(off, false); off += 2; if (off + descLen > bytes.byteLength) { throw new DesktopV2ProtocolError('truncated_codec_config', 'truncated avcC/hvcC description'); } const description = bytes.slice(off, off + descLen); off += descLen; if (off + 1 > bytes.byteLength) { throw new DesktopV2ProtocolError('truncated_codec_config', 'missing psCount'); } const psCount = view.getUint8(off); off += 1; const paramSets: DesktopV2ParamSet[] = [];
  for (let i = 0; i < psCount; i++) { if (off + 3 > bytes.byteLength) { throw new DesktopV2ProtocolError('truncated_codec_config', `truncated parameter set header at index ${i}`); } const nalType = view.getUint8(off); const nalLen = view.getUint16(off + 1, false); off += 3; if (off + nalLen > bytes.byteLength) { throw new DesktopV2ProtocolError('truncated_codec_config', `truncated parameter set data at index ${i}`); } paramSets.push({ nalType, data: bytes.slice(off, off + nalLen) }); off += nalLen; } if (off !== bytes.byteLength) { throw new DesktopV2ProtocolError('trailing_bytes', `CodecConfig has ${bytes.byteLength - off} trailing byte(s)`); } return { codecStr, description, avcCOrHvcC: description.byteLength > 0 ? description : undefined, paramSets };
}
export function validateAvccAccessUnit(input: ArrayBuffer | Uint8Array): boolean { const bytes = toUint8Array(input); const len = bytes.byteLength; if (len < 5) return false; let off = 0; let count = 0; while (off < len) { if (off + 4 > len) return false; const nalLen = ((bytes[off] << 24) | (bytes[off + 1] << 16) | (bytes[off + 2] << 8) | bytes[off + 3]) >>> 0; off += 4; if (nalLen === 0 || off + nalLen > len) return false; off += nalLen; count++; } return count > 0 && off === len; }
export function encodeDesktopV2CodecConfig(cfg: { codecStr: string; description?: Uint8Array; paramSets?: DesktopV2ParamSet[]; }): Uint8Array { const codecBytes = utf8Encoder.encode(cfg.codecStr); const desc = cfg.description ?? new Uint8Array(0); const sets = cfg.paramSets ?? []; let total = 1 + codecBytes.byteLength + 2 + desc.byteLength + 1; for (const ps of sets) { total += 3 + ps.data.byteLength; } const out = new Uint8Array(total); const view = new DataView(out.buffer); let off = 0; view.setUint8(off, codecBytes.byteLength); off += 1; out.set(codecBytes, off); off += codecBytes.byteLength; view.setUint16(off, desc.byteLength, false); off += 2; out.set(desc, off); off += desc.byteLength; view.setUint8(off, sets.length); off += 1; for (const ps of sets) { view.setUint8(off, ps.nalType); view.setUint16(off + 1, ps.data.byteLength, false); off += 3; out.set(ps.data, off); off += ps.data.byteLength; } return out; }
export function encodeDesktopV2Packet(header: Omit<DesktopV2Header, 'ver' | 'payloadLen' | 'ptsUsBigInt' | 'reserved'> & { ver?: number; reserved?: number; ptsUsBigInt?: bigint; }, payload: Uint8Array): Uint8Array { const out = new Uint8Array(DESKTOP_V2_HEADER_SIZE + payload.byteLength); const view = new DataView(out.buffer); view.setUint8(0, header.ver ?? DESKTOP_V2_VERSION); view.setUint8(1, header.msgType); view.setUint8(2, header.codec); view.setUint8(3, header.flags); view.setUint16(4, header.streamEpoch, false); view.setUint16(6, header.reserved ?? 0, false); view.setBigUint64(8, header.ptsUsBigInt ?? BigInt(Math.max(0, Math.trunc(header.ptsUs))), false); view.setUint32(16, header.seq, false); view.setUint32(20, payload.byteLength, false); view.setUint16(24, header.width, false); view.setUint16(26, header.height, false); view.setUint16(28, header.logicalW, false); view.setUint16(30, header.logicalH, false); view.setInt16(32, header.logicalX, false); view.setInt16(34, header.logicalY, false); out.set(payload, DESKTOP_V2_HEADER_SIZE); return out; }
export function codecByteToName(codec: number): DesktopActiveCodec { if (codec === DesktopV2Codec.HEVC) return 'hevc'; if (codec === DesktopV2Codec.H264) return 'h264'; if (codec === DesktopV2Codec.JPEG) return 'jpeg'; return ''; } export const DESKTOP_ERROR_I18N_KEYS: Readonly<Record<string, string>> = { screen_recording_denied: 'deskScreenRecordingDenied', accessibility_denied: 'deskAccessibilityDenied', capture_stalled: 'deskCaptureStalled', capture_interrupted: 'deskCaptureInterrupted', stream_timeout: 'deskStreamTimeout', decoder_failed: 'deskDecoderFailed', target_offline: 'deskTargetOffline', input_disabled: 'deskInputDisabled', input_overloaded: 'deskInputOverloaded', too_many_viewers: 'deskTooManyViewers', unsupported_slot: 'deskUnsupportedSlot', peer_view_disabled: 'deskPeerViewDisabled', peer_control_disabled: 'deskPeerControlDisabled', self_control_blocked: 'deskSelfControlBlocked', control_held: 'deskControlHeld' };
export function desktopErrorCodeToI18nKey(code?: string | null): string | null { if (!code) return null; const normalized = code.trim().toLowerCase(); return DESKTOP_ERROR_I18N_KEYS[normalized] ?? null; } export function desktopStateToI18nKey(state: DesktopSessionState): string { switch (state) { case 'connecting': return 'deskStateConnecting'; case 'waiting_first_frame': return 'deskStateWaitingFrame'; case 'reconnecting': return 'deskStateReconnecting'; case 'paused': return 'deskStatePaused'; case 'blocked_permission': return 'deskScreenRecordingDenied'; default: return 'deskStateConnecting'; } } export interface LocalTargetCandidate { id: string; canonicalId?: string; local?: boolean; virtual?: boolean; selfControl?: boolean; } export interface LocalTargetContext { selfHostId?: string | null; clusterActiveHostId?: string | null; targets?: readonly LocalTargetCandidate[]; } export interface SelfControlContext extends LocalTargetContext { clientSameHost?: boolean; hostname?: string | null; userAgent?: string | null; } export function isVirtualDesktopTarget(target: string): boolean { const lower = (target || '').trim().toLowerCase(); return lower.startsWith('virtual:') || lower.includes(':virtual:'); } export function isLoopbackHostname(hostname?: string | null): boolean { const clean = (hostname || '').trim().toLowerCase().replace(/^\[|\]$/g, ''); return (clean === 'localhost' || clean === '::1' || clean === '127.0.0.1' || clean.startsWith('127.')); } export function isMobileBrowserUserAgent(ua?: string | null): boolean { const lower = (ua || '').toLowerCase(); return (lower.includes('iphone') || lower.includes('ipad') || lower.includes('ipod') || lower.includes('android') || lower.includes('mobile')); }
export function isSelfControlDesktopTarget(target: string, ctx?: SelfControlContext): boolean { const trimmed = (target || '').trim(); if (isVirtualDesktopTarget(trimmed)) { return false; } const lookup = trimmed || 'local'; const match = ctx?.targets?.find((item) => item.id === lookup || (item.canonicalId && item.canonicalId === lookup)); if (match?.virtual) { return false; } if (typeof match?.selfControl === 'boolean') { return match.selfControl; } if (!isLocalDesktopTarget(trimmed, ctx)) { return false; } if (typeof ctx?.clientSameHost === 'boolean') { return ctx.clientSameHost; } const ua = ctx?.userAgent ?? (typeof navigator !== 'undefined' ? navigator.userAgent : ''); if (isMobileBrowserUserAgent(ua)) { return false; } const host = ctx?.hostname ?? (typeof window !== 'undefined' ? window.location.hostname : ''); return isLoopbackHostname(host); }
export function isLocalDesktopTarget(target: string, ctx?: LocalTargetContext): boolean { const trimmed = (target || '').trim(); const lookup = trimmed || 'local'; if (ctx?.targets && ctx.targets.length > 0) { const match = ctx.targets.find((item) => item.id === lookup || (item.canonicalId && item.canonicalId === lookup)); if (match && typeof match.local === 'boolean') { return match.local; } } if (!trimmed || trimmed === 'local' || trimmed.startsWith('virtual:') || trimmed.startsWith('local:virtual:')) { return true; } const hostIds = [ctx?.selfHostId, ctx?.clusterActiveHostId].filter((v): v is string => typeof v === 'string' && v.trim().length > 0); for (const hid of hostIds) { const clean = hid.trim(); if (trimmed === `host:${clean}` || trimmed.startsWith(`host:${clean}:virtual:`)) { return true; } } return false; } export function isNodeDesktopTarget(target: string): boolean { return (target || '').trim().toLowerCase().startsWith('node:'); } export interface TransportLadderOptions { supportsV2: boolean; supportsV2Hevc: boolean; supportsV1Ws: boolean; supportsV1Hevc: boolean; isLocalTarget: boolean; hasWebCodecs: boolean; clientHwHevc: boolean; supportsV2RemoteVideo?: boolean; } export function buildTransportLadder(opts: TransportLadderOptions): DesktopTransportTier[] { const tiers: DesktopTransportTier[] = []; if (opts.supportsV2) { if (opts.isLocalTarget || opts.supportsV2RemoteVideo) { if (opts.supportsV2Hevc && opts.hasWebCodecs && opts.clientHwHevc) { tiers.push('v2-hevc'); } if (opts.hasWebCodecs) { tiers.push('v2-h264'); } tiers.push('v2-jpeg'); tiers.push('degraded_polling'); return tiers; } tiers.push('v2-jpeg'); tiers.push('degraded_polling'); return tiers; } if (opts.isLocalTarget && opts.supportsV1Ws && opts.hasWebCodecs) { if (opts.supportsV1Hevc && opts.clientHwHevc) { tiers.push('v1-hevc'); } tiers.push('v1-h264'); } tiers.push('degraded_polling'); return tiers; }
export function computeReconnectDelayMs(backoffIndex: number, randomFn: () => number = Math.random): number { const clampedIdx = Math.max(0, Math.min(RECONNECT_BACKOFF_MS.length - 1, Math.trunc(backoffIndex))); const base = RECONNECT_BACKOFF_MS[clampedIdx]; const r = Math.max(0, Math.min(1, randomFn())); const factor = 1 + (r * 2 - 1) * RECONNECT_JITTER_RATIO; return Math.round(base * factor); } const TERMINAL_ERROR_CODES = new Set(['target_offline', 'too_many_viewers', 'unsupported_slot', 'peer_view_disabled', 'self_control_blocked', 'asleep']); export interface DesktopSessionSnapshot { state: DesktopSessionState; attemptId: number; tierIndex: number; tier: DesktopTransportTier; tiers: DesktopTransportTier[]; initialTierRetries: number; transientOfflineRetries: number; reconnectAttempt: number; tierReconnectFailures: number; backoffIndex: number; consecutiveDecodeFailures: number; consecutivePollErrors: number; errorCode: string; errorMessage: string; activeCodec: DesktopActiveCodec; streamEpoch: number; streamingSinceMs: number | null; lastReconnectDelayMs: number | null; }
export type DesktopSessionEvent = | { type: 'open'; tiers?: DesktopTransportTier[]; } | { type: 'close'; } | { type: 'pause'; } | { type: 'resume'; } | { type: 'ws_open'; attemptId: number; } | { type: 'frame_rendered'; attemptId: number; nowMs: number; codec?: DesktopActiveCodec; streamEpoch?: number; } | { type: 'permission_denied'; attemptId?: number; code?: string; error?: string; } | { type: 'connect_timeout'; attemptId: number; } | { type: 'first_frame_timeout'; attemptId: number; } | { type: 'decoder_failed'; attemptId: number; error?: string; } | { type: 'ws_error'; attemptId: number; code?: string; error?: string; retryable?: boolean; } | { type: 'pong_timeout'; attemptId: number; } | { type: 'poll_error'; attemptId: number; code?: string; error?: string; } | { type: 'manual_retry'; tiers?: DesktopTransportTier[]; } | { type: 'switch_compat'; } | { type: 'target_state'; state: string; code?: string; error?: string; };
export interface DesktopFSMTransition { snapshot: DesktopSessionSnapshot; changed: boolean; effect: | 'none' | 'start_attempt' | 'start_first_frame_watchdog' | 'schedule_reconnect' | 'request_keyframe' | 'stop_streams'; reconnectDelayMs?: number; }
export class DesktopSessionFSM {
  private snap: DesktopSessionSnapshot;
  private randomFn: () => number;
  private cachedUnchangedTransition: DesktopFSMTransition | null = null;
  constructor(initialTiers: DesktopTransportTier[] = ['v2-hevc', 'v2-h264', 'v2-jpeg', 'degraded_polling'], randomFn: () => number = Math.random) {
    const safeTiers: DesktopTransportTier[] = initialTiers.length > 0 ? [...initialTiers] : ['degraded_polling'];
    this.randomFn = randomFn;
    this.snap = { state: 'disconnected', attemptId: 0, tierIndex: 0, tier: safeTiers[0], tiers: safeTiers, initialTierRetries: 0, transientOfflineRetries: 0, reconnectAttempt: 0, tierReconnectFailures: 0, backoffIndex: 0, consecutiveDecodeFailures: 0, consecutivePollErrors: 0, errorCode: '', errorMessage: '', activeCodec: '', streamEpoch: 0, streamingSinceMs: null, lastReconnectDelayMs: null };
  }
  get snapshot(): DesktopSessionSnapshot { return { ...this.snap, tiers: [...this.snap.tiers] }; }
  get currentState(): DesktopSessionState { return this.snap.state; }
  get currentAttemptId(): number { return this.snap.attemptId; }
  private unchangedTransition(): DesktopFSMTransition {
    if (!this.cachedUnchangedTransition) {
      this.cachedUnchangedTransition = { snapshot: this.snapshot, changed: false, effect: 'none' };
    }
    return this.cachedUnchangedTransition;
  }
  private commitSnap(next: DesktopSessionSnapshot, effect: DesktopFSMTransition['effect'], reconnectDelayMs?: number): DesktopFSMTransition {
    this.snap = next;
    this.cachedUnchangedTransition = null;
    return reconnectDelayMs !== undefined
      ? { snapshot: this.snapshot, changed: true, effect, reconnectDelayMs }
      : { snapshot: this.snapshot, changed: true, effect };
  }
  setTiers(tiers: DesktopTransportTier[]): void {
    const safeTiers: DesktopTransportTier[] = tiers.length > 0 ? [...tiers] : ['degraded_polling'];
    this.snap.tiers = safeTiers;
    if (this.snap.tierIndex >= safeTiers.length) { this.snap.tierIndex = 0; }
    this.snap.tier = safeTiers[this.snap.tierIndex];
    this.cachedUnchangedTransition = null;
  }
  dispatch(ev: DesktopSessionEvent): DesktopFSMTransition {
    switch (ev.type) {
      case 'open':
      case 'manual_retry': { if (ev.tiers && ev.tiers.length > 0) { this.snap.tiers = [...ev.tiers]; } const firstTier = this.snap.tiers[0] ?? 'degraded_polling'; return this.commitSnap({ ...this.snap, state: firstTier === 'degraded_polling' ? 'degraded_polling' : 'connecting', attemptId: this.snap.attemptId + 1, tierIndex: 0, tier: firstTier, initialTierRetries: 0, transientOfflineRetries: 0, reconnectAttempt: 0, tierReconnectFailures: 0, backoffIndex: 0, consecutiveDecodeFailures: 0, consecutivePollErrors: 0, errorCode: '', errorMessage: '', activeCodec: '', streamEpoch: 0, streamingSinceMs: null, lastReconnectDelayMs: null }, 'start_attempt'); }
      case 'close': { if (this.snap.state === 'disconnected') { return this.unchangedTransition(); } return this.commitSnap({ ...this.snap, state: 'disconnected', attemptId: this.snap.attemptId + 1, initialTierRetries: 0, transientOfflineRetries: 0, reconnectAttempt: 0, tierReconnectFailures: 0, backoffIndex: 0, consecutiveDecodeFailures: 0, consecutivePollErrors: 0, errorCode: '', errorMessage: '', streamingSinceMs: null, lastReconnectDelayMs: null }, 'stop_streams'); }
      case 'pause': { if (this.snap.state === 'disconnected' || this.snap.state === 'paused' || this.snap.state === 'blocked_permission' || this.snap.state === 'error') { return this.unchangedTransition(); } return this.commitSnap({ ...this.snap, state: 'paused', attemptId: this.snap.attemptId + 1, streamingSinceMs: null, lastReconnectDelayMs: null }, 'stop_streams'); }
      case 'resume': { if (this.snap.state !== 'paused') { return this.unchangedTransition(); } const curTier = this.snap.tiers[this.snap.tierIndex] ?? this.snap.tiers[0] ?? 'degraded_polling'; return this.commitSnap({ ...this.snap, state: curTier === 'degraded_polling' ? 'degraded_polling' : 'connecting', attemptId: this.snap.attemptId + 1, tier: curTier, initialTierRetries: 0, transientOfflineRetries: 0, reconnectAttempt: 0, tierReconnectFailures: 0, consecutiveDecodeFailures: 0, consecutivePollErrors: 0, errorCode: '', errorMessage: '', lastReconnectDelayMs: null }, 'start_attempt'); }
      case 'switch_compat': { let compatIdx = this.snap.tiers.indexOf('degraded_polling'); if (compatIdx < 0) { this.snap.tiers = [...this.snap.tiers, 'degraded_polling']; compatIdx = this.snap.tiers.length - 1; } return this.commitSnap({ ...this.snap, state: 'degraded_polling', attemptId: this.snap.attemptId + 1, tierIndex: compatIdx, tier: 'degraded_polling', initialTierRetries: 0, transientOfflineRetries: 0, reconnectAttempt: 0, tierReconnectFailures: 0, consecutiveDecodeFailures: 0, consecutivePollErrors: 0, errorCode: '', errorMessage: '', activeCodec: 'jpeg', streamingSinceMs: null, lastReconnectDelayMs: null }, 'start_attempt'); }
      case 'ws_open': { if (ev.attemptId !== this.snap.attemptId) { return this.unchangedTransition(); } if (this.snap.state === 'connecting') { return this.commitSnap({ ...this.snap, state: 'waiting_first_frame', errorCode: '', errorMessage: '' }, 'start_first_frame_watchdog'); } if (this.snap.state === 'reconnecting') { return { snapshot: this.snapshot, changed: false, effect: 'start_first_frame_watchdog' }; } return this.unchangedTransition(); }
      case 'frame_rendered': {
        if (ev.attemptId !== this.snap.attemptId) { return this.unchangedTransition(); }
        if (this.snap.state === 'streaming') {
          let nextBackoffIndex = this.snap.backoffIndex;
          if (nextBackoffIndex > 0 && this.snap.streamingSinceMs !== null && ev.nowMs - this.snap.streamingSinceMs >= STREAMING_RESET_BACKOFF_MS) {
            nextBackoffIndex = 0;
          }
          const nextCodec = ev.codec ?? this.snap.activeCodec;
          const nextEpoch = ev.streamEpoch ?? this.snap.streamEpoch;
          if (
            nextBackoffIndex === this.snap.backoffIndex &&
            this.snap.consecutiveDecodeFailures === 0 &&
            nextCodec === this.snap.activeCodec &&
            nextEpoch === this.snap.streamEpoch
          ) {
            return this.unchangedTransition();
          }
          return this.commitSnap({ ...this.snap, backoffIndex: nextBackoffIndex, consecutiveDecodeFailures: 0, activeCodec: nextCodec, streamEpoch: nextEpoch }, 'none');
        }
        if (this.snap.state === 'degraded_polling') { return this.commitSnap({ ...this.snap, transientOfflineRetries: 0, consecutivePollErrors: 0, errorCode: '', errorMessage: '', activeCodec: ev.codec ?? 'jpeg' }, 'none'); }
        if (this.snap.state === 'connecting' || this.snap.state === 'waiting_first_frame' || this.snap.state === 'reconnecting') { return this.commitSnap({ ...this.snap, state: 'streaming', initialTierRetries: 0, transientOfflineRetries: 0, reconnectAttempt: 0, tierReconnectFailures: 0, consecutiveDecodeFailures: 0, consecutivePollErrors: 0, errorCode: '', errorMessage: '', activeCodec: ev.codec ?? this.snap.activeCodec, streamEpoch: ev.streamEpoch ?? this.snap.streamEpoch, streamingSinceMs: ev.nowMs, lastReconnectDelayMs: null }, 'none'); }
        return this.unchangedTransition();
      }
      case 'permission_denied': { if (ev.attemptId !== undefined && ev.attemptId !== this.snap.attemptId) { return this.unchangedTransition(); } if (this.snap.state === 'disconnected') { return this.unchangedTransition(); } return this.commitSnap({ ...this.snap, state: 'blocked_permission', attemptId: this.snap.attemptId + 1, errorCode: ev.code || 'screen_recording_denied', errorMessage: ev.error || '', streamingSinceMs: null, lastReconnectDelayMs: null }, 'stop_streams'); }
      case 'target_state': {
        if (this.snap.state === 'disconnected') { return this.unchangedTransition(); } if (ev.state === 'permission_denied') { return this.commitSnap({ ...this.snap, state: 'blocked_permission', attemptId: this.snap.attemptId + 1, errorCode: ev.code || 'screen_recording_denied', errorMessage: ev.error || '', streamingSinceMs: null, lastReconnectDelayMs: null }, 'stop_streams'); } if (ev.state === 'offline') { if (this.snap.state === 'connecting' || this.snap.state === 'waiting_first_frame' || this.snap.state === 'reconnecting') { return this.handleTransientOffline(ev.code || 'target_offline', ev.error || ''); } return this.commitSnap({ ...this.snap, state: 'error', attemptId: this.snap.attemptId + 1, errorCode: ev.code || 'target_offline', errorMessage: ev.error || '', streamingSinceMs: null, lastReconnectDelayMs: null }, 'stop_streams'); } if (ev.state === 'frozen' || ev.state === 'stopped') { return this.commitSnap({ ...this.snap, state: 'error', attemptId: this.snap.attemptId + 1, errorCode: ev.code || 'asleep', errorMessage: ev.error || '', streamingSinceMs: null, lastReconnectDelayMs: null }, 'stop_streams'); } return this.unchangedTransition();
      }
      case 'connect_timeout': { if (ev.attemptId !== this.snap.attemptId) { return this.unchangedTransition(); } return this.handleTransportFailure('stream_timeout', '', true); }
      case 'first_frame_timeout': { if (ev.attemptId !== this.snap.attemptId) { return this.unchangedTransition(); } return this.handleTransportFailure('stream_timeout', '', true); }
      case 'pong_timeout': { if (ev.attemptId !== this.snap.attemptId) { return this.unchangedTransition(); } return this.handleTransportFailure('stream_timeout', '', true); }
      case 'decoder_failed': { if (ev.attemptId !== this.snap.attemptId) { return this.unchangedTransition(); } if (this.snap.state === 'streaming') { const nextDecodeFails = this.snap.consecutiveDecodeFailures + 1; if (nextDecodeFails < STREAMING_DECODE_FAIL_THRESHOLD) { return this.commitSnap({ ...this.snap, consecutiveDecodeFailures: nextDecodeFails }, 'request_keyframe'); } return this.enterReconnecting('decoder_failed', ev.error || ''); } return this.handleTransportFailure('decoder_failed', ev.error || '', true); }
      case 'ws_error': { if (ev.attemptId !== this.snap.attemptId) { return this.unchangedTransition(); } if (ev.code === 'screen_recording_denied') { return this.dispatch({ type: 'permission_denied', attemptId: ev.attemptId, code: ev.code, error: ev.error }); } if (ev.code === 'target_offline' && (this.snap.state === 'connecting' || this.snap.state === 'waiting_first_frame' || this.snap.state === 'reconnecting')) { return this.handleTransientOffline(ev.code, ev.error || ''); } const retryable = ev.retryable !== false && !(ev.code && TERMINAL_ERROR_CODES.has(ev.code)); return this.handleTransportFailure(ev.code || '', ev.error || '', retryable); }
      case 'poll_error': { if (ev.attemptId !== this.snap.attemptId) { return this.unchangedTransition(); } if (ev.code === 'screen_recording_denied') { return this.dispatch({ type: 'permission_denied', attemptId: ev.attemptId, code: ev.code, error: ev.error }); } if (this.snap.state !== 'degraded_polling') { return this.unchangedTransition(); } const nextErrors = this.snap.consecutivePollErrors + 1; if (nextErrors >= FRAME_POLL_MAX_CONSEC_ERRORS) { return this.commitSnap({ ...this.snap, state: 'error', attemptId: this.snap.attemptId + 1, consecutivePollErrors: nextErrors, errorCode: ev.code || 'stream_timeout', errorMessage: ev.error || '', streamingSinceMs: null }, 'stop_streams'); } return this.commitSnap({ ...this.snap, consecutivePollErrors: nextErrors, errorCode: ev.code || this.snap.errorCode, errorMessage: ev.error || this.snap.errorMessage }, 'none'); }
    }
  }
  private handleTransportFailure(
    code: string, error: string, retryable: boolean
  ): DesktopFSMTransition {
    if (this.snap.state === 'disconnected' || this.snap.state === 'paused' || this.snap.state === 'blocked_permission' || this.snap.state === 'error') { return this.unchangedTransition(); } if (!retryable) { return this.commitSnap({ ...this.snap, state: 'error', attemptId: this.snap.attemptId + 1, errorCode: code || 'stream_timeout', errorMessage: error, streamingSinceMs: null, lastReconnectDelayMs: null }, 'stop_streams'); } if (this.snap.state === 'streaming') { return this.enterReconnecting(code, error); }
    if (this.snap.state === 'reconnecting') {
      const nextTotal = this.snap.reconnectAttempt + 1; const nextTierFails = this.snap.tierReconnectFailures + 1; if (nextTotal >= RECONNECT_TOTAL_FAIL_THRESHOLD) { return this.commitSnap({ ...this.snap, state: 'error', attemptId: this.snap.attemptId + 1, reconnectAttempt: nextTotal, tierReconnectFailures: nextTierFails, errorCode: code || 'stream_timeout', errorMessage: error, streamingSinceMs: null, lastReconnectDelayMs: null }, 'stop_streams'); } if (nextTierFails >= RECONNECT_TIER_FAIL_THRESHOLD && this.snap.tierIndex + 1 < this.snap.tiers.length) { return this.stepDownTier(code, error, nextTotal); } const delayMs = computeReconnectDelayMs(this.snap.backoffIndex, this.randomFn); return this.commitSnap({ ...this.snap, state: 'reconnecting', attemptId: this.snap.attemptId + 1, reconnectAttempt: nextTotal, tierReconnectFailures: nextTierFails, backoffIndex: Math.min(RECONNECT_BACKOFF_MS.length - 1, this.snap.backoffIndex + 1), errorCode: code, errorMessage: error, lastReconnectDelayMs: delayMs }, 'schedule_reconnect', delayMs);
    }
    if (code !== 'decoder_failed' && this.snap.tier !== 'degraded_polling' && this.snap.initialTierRetries < INITIAL_TIER_MAX_RETRIES) {
      return this.commitSnap({ ...this.snap, state: 'connecting', attemptId: this.snap.attemptId + 1, initialTierRetries: this.snap.initialTierRetries + 1, consecutiveDecodeFailures: 0, consecutivePollErrors: 0, errorCode: code, errorMessage: error, streamingSinceMs: null, lastReconnectDelayMs: null }, 'start_attempt');
    }
    return this.stepDownTier(code, error, this.snap.reconnectAttempt);
  }
  private handleTransientOffline(code: string, error: string): DesktopFSMTransition {
    if (this.snap.transientOfflineRetries < TRANSIENT_OFFLINE_MAX_RETRIES) {
      const nextRetries = this.snap.transientOfflineRetries + 1;
      const delayMs = computeReconnectDelayMs(nextRetries - 1, this.randomFn);
      return this.commitSnap({ ...this.snap, state: 'reconnecting', attemptId: this.snap.attemptId + 1, transientOfflineRetries: nextRetries, errorCode: code || 'target_offline', errorMessage: error, streamingSinceMs: null, lastReconnectDelayMs: delayMs }, 'schedule_reconnect', delayMs);
    }
    return this.commitSnap({ ...this.snap, state: 'error', attemptId: this.snap.attemptId + 1, errorCode: code || 'target_offline', errorMessage: error, streamingSinceMs: null, lastReconnectDelayMs: null }, 'stop_streams');
  }
  private enterReconnecting(code: string, error: string): DesktopFSMTransition { const delayMs = computeReconnectDelayMs(this.snap.backoffIndex, this.randomFn); return this.commitSnap({ ...this.snap, state: 'reconnecting', attemptId: this.snap.attemptId + 1, reconnectAttempt: 0, tierReconnectFailures: 0, backoffIndex: Math.min(RECONNECT_BACKOFF_MS.length - 1, this.snap.backoffIndex + 1), consecutiveDecodeFailures: 0, errorCode: code, errorMessage: error, streamingSinceMs: null, lastReconnectDelayMs: delayMs }, 'schedule_reconnect', delayMs); }
  private stepDownTier(code: string, error: string, reconnectAttempt: number): DesktopFSMTransition { const nextIdx = this.snap.tierIndex + 1; if (nextIdx >= this.snap.tiers.length) { return this.commitSnap({ ...this.snap, state: 'error', attemptId: this.snap.attemptId + 1, reconnectAttempt, errorCode: code || 'stream_timeout', errorMessage: error, streamingSinceMs: null, lastReconnectDelayMs: null }, 'stop_streams'); } const nextTier = this.snap.tiers[nextIdx]; return this.commitSnap({ ...this.snap, state: nextTier === 'degraded_polling' ? 'degraded_polling' : 'connecting', attemptId: this.snap.attemptId + 1, tierIndex: nextIdx, tier: nextTier, initialTierRetries: 0, reconnectAttempt, tierReconnectFailures: 0, consecutiveDecodeFailures: 0, consecutivePollErrors: 0, errorCode: code, errorMessage: error, streamingSinceMs: null, lastReconnectDelayMs: null }, 'start_attempt'); }
}
