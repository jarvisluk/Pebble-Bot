import {
  DESKTOP_ERROR_I18N_KEYS as WIRE_DESKTOP_ERROR_I18N_KEYS,
  DESKTOP_V2_HEADER_SIZE,
  DesktopV2Codec,
  DesktopV2MsgType,
  isTerminalV2Error,
  parseDesktopV2Packet,
  parseV2FrameInto,
  validateAvccAccessUnit,
  type DesktopActiveCodec,
  type V2FrameHeader,
} from './desktopV2WireCore.ts';

export {
  CODEC_H264,
  CODEC_HEVC,
  CODEC_JPEG,
  DESKTOP_V2_HEADER_SIZE,
  DESKTOP_V2_VERSION,
  DesktopV2Codec,
  DesktopV2ErrorCode,
  DesktopV2Flag,
  DesktopV2MsgType,
  DesktopV2ProtocolError,
  FLAG_CONFIG_CHANGED,
  FLAG_DISCONTINUITY,
  FLAG_IDLE_HEARTBEAT,
  FLAG_KEY,
  FLAG_REMOTE_FALLBACK,
  MSG_CODEC_CONFIG,
  MSG_STILL_JPEG,
  MSG_VIDEO_FRAME,
  TERMINAL_V2_ERROR_CODES,
  V2_HEADER_LEN,
  V2_WIRE_VERSION,
  codecByteToName,
  createV2FrameHeader,
  encodeDesktopV2CodecConfig,
  encodeDesktopV2Packet,
  isTerminalV2Error,
  parseDesktopV2CodecConfig,
  parseDesktopV2Header,
  parseDesktopV2Packet,
  parseV2CodecConfig,
  parseV2CodecConfigView,
  parseV2Frame,
  parseV2FrameInto,
  validateAvccAccessUnit,
} from './desktopV2WireCore.ts';

export type {
  DesktopActiveCodec,
  DesktopV2CodecConfig,
  DesktopV2CodecValue,
  DesktopV2ErrorCodeValue,
  DesktopV2Header,
  DesktopV2MsgTypeValue,
  DesktopV2Packet,
  DesktopV2ParamSet,
  PreferredCodec,
  V2CodecConfig,
  V2FrameHeader,
} from './desktopV2WireCore.ts';

const { audio_unavailable: _omittedAudioUnavailable, ...BOTHUB_ERROR_I18N_KEYS } =
  WIRE_DESKTOP_ERROR_I18N_KEYS;
export const DESKTOP_ERROR_I18N_KEYS: Readonly<Record<string, string>> = {
  ...BOTHUB_ERROR_I18N_KEYS,
  ffmpeg_missing: 'deskFFmpegMissing',
};

export function desktopErrorCodeToI18nKey(code: string): string | null {
  const normalized = (code || '').trim().toLowerCase();
  return DESKTOP_ERROR_I18N_KEYS[normalized] ?? null;
}


/**
 * Zero-allocation strict hot-path parser for 60fps Desktop V2 frames.
 * Populates `out` in place via `parseV2FrameInto` and enforces the same strict
 * invariants as `parseDesktopV2Packet` (msgType, codec, StillJPEG/JPEG pairing,
 * non-zero dimensions, and exact payload length). On malformed packets it
 * delegates to `parseDesktopV2Packet` to throw the exact `DesktopV2ProtocolError`.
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

export const WS_CONNECT_TIMEOUT_MS = 2_500;
export const FIRST_FRAME_WATCHDOG_MS = 3_000;
export const PING_INTERVAL_MS = 5_000;
export const PONG_TIMEOUT_MS = 15_000;
export const RECONNECT_BACKOFF_MS = [500, 1000, 2000, 4000, 8000] as const;
export const RECONNECT_JITTER_RATIO = 0.2;
export const STREAMING_RESET_BACKOFF_MS = 10_000;
export const FRAME_POLL_TIMEOUT_MS = 3_000;
export const FRAME_POLL_MAX_CONSEC_ERRORS = 2;
export const INITIAL_TIER_MAX_RETRIES = 0;
export const TRANSIENT_OFFLINE_MAX_RETRIES = 2;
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

export interface DesktopDisplayMetrics {
  logicalX: number;
  logicalY: number;
  logicalWidth: number;
  logicalHeight: number;
  pixelWidth: number;
  pixelHeight: number;
}

export interface DesktopDisplayInfo {
  id: string;
  name?: string;
  primary?: boolean;
  width?: number;
  height?: number;
  logicalX?: number;
  logicalY?: number;
  logicalWidth?: number;
  logicalHeight?: number;
  pixelWidth?: number;
  pixelHeight?: number;
  scale?: number;
}

export interface DesktopClipboardPayload {
  text?: string;
  mime?: string;
  imageBase64?: string;
  auto?: boolean;
}

export type DesktopCursorCss =
  | 'default'
  | 'pointer'
  | 'text'
  | 'grab'
  | 'grabbing'
  | 'ew-resize'
  | 'ns-resize'
  | 'nesw-resize'
  | 'nwse-resize'
  | 'crosshair'
  | 'not-allowed'
  | 'wait'
  | 'move'
  | 'none';

export type DesktopGestureKind =
  | 'pinch'
  | 'mission_control'
  | 'app_expose'
  | 'swipe_left'
  | 'swipe_right';

export type DesktopPointerType = 'mouse' | 'touch' | 'pen';
export type DesktopQualityPreset = 'auto' | 'low' | 'medium' | 'high' | 'ultra';

export const DESKTOP_QUALITY_PRESETS: readonly DesktopQualityPreset[] = [
  'auto',
  'low',
  'medium',
  'high',
  'ultra',
];

export function normalizeDesktopQualityPreset(
  raw?: string | null
): DesktopQualityPreset {
  const clean = (raw || '').trim().toLowerCase();
  if (
    clean === 'low' ||
    clean === 'medium' ||
    clean === 'high' ||
    clean === 'ultra'
  ) {
    return clean;
  }
  return 'auto';
}

export function buildTypeTextControlMsg(
  id: number,
  text: string
): { type: 'type_text'; id: number; text: string } {
  return { type: 'type_text', id, text };
}

export function buildReleaseAllControlMsg(
  id: number
): { type: 'release_all'; id: number } {
  return { type: 'release_all', id };
}

export function buildRefreshStreamControlMsg(
  id: number
): { type: 'refresh_stream'; id: number } {
  return { type: 'refresh_stream', id };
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

export type DesktopMouseButton =
  | 'left'
  | 'right'
  | 'middle'
  | 'back'
  | 'forward';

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
    | 'type'
    | 'gesture';
  nx?: number;
  ny?: number;
  x?: number;
  y?: number;
  button?: DesktopMouseButton;
  buttons?: number;
  buttonsSet?: boolean;
  clickCount?: number;
  dx?: number;
  dy?: number;
  relative?: boolean;
  gesture?: DesktopGestureKind | string;
  scale?: number;
  pressure?: number;
  tiltX?: number;
  tiltY?: number;
  pointerType?: DesktopPointerType | string;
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

export function mapRemoteCursorShapeToCss(
  shape?: string | null
): DesktopCursorCss {
  if (!shape) return 'default';
  const normalized = shape.trim().toLowerCase();
  return REMOTE_CURSOR_CSS_MAP[normalized] ?? 'default';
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
  virtual?: boolean;
  selfControl?: boolean;
}

export interface LocalTargetContext {
  selfHostId?: string | null;
  clusterActiveHostId?: string | null;
  targets?: readonly LocalTargetCandidate[];
}

export interface SelfControlContext extends LocalTargetContext {
  clientSameHost?: boolean;
  hostname?: string | null;
  userAgent?: string | null;
}

export function isVirtualDesktopTarget(target: string): boolean {
  const lower = (target || '').trim().toLowerCase();
  return lower.startsWith('virtual:') || lower.includes(':virtual:');
}

export function isLoopbackHostname(hostname?: string | null): boolean {
  const clean = (hostname || '').trim().toLowerCase().replace(/^\[|\]$/g, '');
  return (
    clean === 'localhost' ||
    clean === '::1' ||
    clean === '127.0.0.1' ||
    clean.startsWith('127.')
  );
}

export function isMobileBrowserUserAgent(ua?: string | null): boolean {
  const lower = (ua || '').toLowerCase();
  return (
    lower.includes('iphone') ||
    lower.includes('ipad') ||
    lower.includes('ipod') ||
    lower.includes('android') ||
    lower.includes('mobile')
  );
}

export function isSelfControlDesktopTarget(
  target: string,
  ctx?: SelfControlContext
): boolean {
  const trimmed = (target || '').trim();
  if (isVirtualDesktopTarget(trimmed)) {
    return false;
  }
  const lookup = trimmed || 'local';
  const match = ctx?.targets?.find(
    (item) => item.id === lookup || (item.canonicalId && item.canonicalId === lookup)
  );
  if (match?.virtual) {
    return false;
  }
  if (typeof match?.selfControl === 'boolean') {
    return match.selfControl;
  }
  if (!isLocalDesktopTarget(trimmed, ctx)) {
    return false;
  }
  if (typeof ctx?.clientSameHost === 'boolean') {
    return ctx.clientSameHost;
  }
  const ua =
    ctx?.userAgent ?? (typeof navigator !== 'undefined' ? navigator.userAgent : '');
  if (isMobileBrowserUserAgent(ua)) {
    return false;
  }
  const host =
    ctx?.hostname ?? (typeof window !== 'undefined' ? window.location.hostname : '');
  return isLoopbackHostname(host);
}

export function isLocalDesktopTarget(
  target: string,
  ctx?: LocalTargetContext
): boolean {
  const trimmed = (target || '').trim();
  const lookup = trimmed || 'local';
  if (ctx?.targets && ctx.targets.length > 0) {
    const match = ctx.targets.find(
      (item) => item.id === lookup || (item.canonicalId && item.canonicalId === lookup)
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

export function isNodeDesktopTarget(target: string): boolean {
  return (target || '').trim().toLowerCase().startsWith('node:');
}

export interface TransportLadderOptions {
  supportsV2: boolean;
  supportsV2Hevc: boolean;
  supportsV1Ws: boolean;
  supportsV1Hevc: boolean;
  isLocalTarget: boolean;
  hasWebCodecs: boolean;
  clientHwHevc: boolean;
  supportsV2RemoteVideo?: boolean;
}

export function buildTransportLadder(
  opts: TransportLadderOptions
): DesktopTransportTier[] {
  const tiers: DesktopTransportTier[] = [];
  if (opts.supportsV2) {
    if (opts.isLocalTarget || opts.supportsV2RemoteVideo) {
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

export function computeReconnectDelayMs(
  backoffIndex: number,
  randomFn: () => number = Math.random
): number {
  const clampedIdx = Math.max(
    0,
    Math.min(RECONNECT_BACKOFF_MS.length - 1, Math.trunc(backoffIndex))
  );
  const base = RECONNECT_BACKOFF_MS[clampedIdx];
  const r = Math.max(0, Math.min(1, randomFn()));
  const factor = 1 + (r * 2 - 1) * RECONNECT_JITTER_RATIO;
  return Math.round(base * factor);
}

export interface DesktopSessionSnapshot {
  state: DesktopSessionState;
  attemptId: number;
  tierIndex: number;
  tier: DesktopTransportTier;
  tiers: DesktopTransportTier[];
  initialTierRetries: number;
  transientOfflineRetries: number;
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
  effect:
    | 'none'
    | 'start_attempt'
    | 'start_first_frame_watchdog'
    | 'schedule_reconnect'
    | 'request_keyframe'
    | 'stop_streams';
  reconnectDelayMs?: number;
}

export class DesktopSessionFSM {
  private snap: DesktopSessionSnapshot;
  private randomFn: () => number;
  private cachedUnchangedTransition: DesktopFSMTransition | null = null;

  constructor(
    initialTiers: DesktopTransportTier[] = [
      'v2-hevc',
      'v2-h264',
      'v2-jpeg',
      'degraded_polling',
    ],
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
      initialTierRetries: 0,
      transientOfflineRetries: 0,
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
  get currentState(): DesktopSessionState {
    return this.snap.state;
  }
  get currentAttemptId(): number {
    return this.snap.attemptId;
  }

  private unchangedTransition(): DesktopFSMTransition {
    if (!this.cachedUnchangedTransition) {
      this.cachedUnchangedTransition = {
        snapshot: this.snapshot,
        changed: false,
        effect: 'none',
      };
    }
    return this.cachedUnchangedTransition;
  }

  private commitSnap(
    next: DesktopSessionSnapshot,
    effect: DesktopFSMTransition['effect'],
    reconnectDelayMs?: number
  ): DesktopFSMTransition {
    this.snap = next;
    this.cachedUnchangedTransition = null;
    return reconnectDelayMs !== undefined
      ? { snapshot: this.snapshot, changed: true, effect, reconnectDelayMs }
      : { snapshot: this.snapshot, changed: true, effect };
  }

  setTiers(tiers: DesktopTransportTier[]): void {
    const safeTiers: DesktopTransportTier[] =
      tiers.length > 0 ? [...tiers] : ['degraded_polling'];
    this.snap.tiers = safeTiers;
    if (this.snap.tierIndex >= safeTiers.length) {
      this.snap.tierIndex = 0;
    }
    this.snap.tier = safeTiers[this.snap.tierIndex];
    this.cachedUnchangedTransition = null;
  }

  dispatch(ev: DesktopSessionEvent): DesktopFSMTransition {
    switch (ev.type) {
      case 'open':
      case 'manual_retry': {
        if (ev.tiers && ev.tiers.length > 0) {
          this.snap.tiers = [...ev.tiers];
        }
        const firstTier = this.snap.tiers[0] ?? 'degraded_polling';
        return this.commitSnap(
          {
            ...this.snap,
            state: firstTier === 'degraded_polling' ? 'degraded_polling' : 'connecting',
            attemptId: this.snap.attemptId + 1,
            tierIndex: 0,
            tier: firstTier,
            initialTierRetries: 0,
            transientOfflineRetries: 0,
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
          },
          'start_attempt'
        );
      }
      case 'close': {
        if (this.snap.state === 'disconnected') {
          return this.unchangedTransition();
        }
        return this.commitSnap(
          {
            ...this.snap,
            state: 'disconnected',
            attemptId: this.snap.attemptId + 1,
            initialTierRetries: 0,
            transientOfflineRetries: 0,
            reconnectAttempt: 0,
            tierReconnectFailures: 0,
            backoffIndex: 0,
            consecutiveDecodeFailures: 0,
            consecutivePollErrors: 0,
            errorCode: '',
            errorMessage: '',
            streamingSinceMs: null,
            lastReconnectDelayMs: null,
          },
          'stop_streams'
        );
      }
      case 'pause': {
        if (
          this.snap.state === 'disconnected' ||
          this.snap.state === 'paused' ||
          this.snap.state === 'blocked_permission' ||
          this.snap.state === 'error'
        ) {
          return this.unchangedTransition();
        }
        return this.commitSnap(
          {
            ...this.snap,
            state: 'paused',
            attemptId: this.snap.attemptId + 1,
            streamingSinceMs: null,
            lastReconnectDelayMs: null,
          },
          'stop_streams'
        );
      }
      case 'resume': {
        if (this.snap.state !== 'paused') {
          return this.unchangedTransition();
        }
        const curTier =
          this.snap.tiers[this.snap.tierIndex] ??
          this.snap.tiers[0] ??
          'degraded_polling';
        return this.commitSnap(
          {
            ...this.snap,
            state: curTier === 'degraded_polling' ? 'degraded_polling' : 'connecting',
            attemptId: this.snap.attemptId + 1,
            tier: curTier,
            initialTierRetries: 0,
            transientOfflineRetries: 0,
            reconnectAttempt: 0,
            tierReconnectFailures: 0,
            consecutiveDecodeFailures: 0,
            consecutivePollErrors: 0,
            errorCode: '',
            errorMessage: '',
            lastReconnectDelayMs: null,
          },
          'start_attempt'
        );
      }
      case 'switch_compat': {
        let compatIdx = this.snap.tiers.indexOf('degraded_polling');
        if (compatIdx < 0) {
          this.snap.tiers = [...this.snap.tiers, 'degraded_polling'];
          compatIdx = this.snap.tiers.length - 1;
        }
        return this.commitSnap(
          {
            ...this.snap,
            state: 'degraded_polling',
            attemptId: this.snap.attemptId + 1,
            tierIndex: compatIdx,
            tier: 'degraded_polling',
            initialTierRetries: 0,
            transientOfflineRetries: 0,
            reconnectAttempt: 0,
            tierReconnectFailures: 0,
            consecutiveDecodeFailures: 0,
            consecutivePollErrors: 0,
            errorCode: '',
            errorMessage: '',
            activeCodec: 'jpeg',
            streamingSinceMs: null,
            lastReconnectDelayMs: null,
          },
          'start_attempt'
        );
      }
      case 'ws_open': {
        if (ev.attemptId !== this.snap.attemptId) {
          return this.unchangedTransition();
        }
        if (this.snap.state === 'connecting') {
          return this.commitSnap(
            { ...this.snap, state: 'waiting_first_frame', errorCode: '', errorMessage: '' },
            'start_first_frame_watchdog'
          );
        }
        if (this.snap.state === 'reconnecting') {
          return {
            snapshot: this.snapshot,
            changed: false,
            effect: 'start_first_frame_watchdog',
          };
        }
        return this.unchangedTransition();
      }
      case 'frame_rendered': {
        if (ev.attemptId !== this.snap.attemptId) {
          return this.unchangedTransition();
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
          return this.commitSnap(
            {
              ...this.snap,
              backoffIndex: nextBackoffIndex,
              consecutiveDecodeFailures: 0,
              activeCodec: nextCodec,
              streamEpoch: nextEpoch,
            },
            'none'
          );
        }
        if (this.snap.state === 'degraded_polling') {
          return this.commitSnap(
            {
              ...this.snap,
              transientOfflineRetries: 0,
              consecutivePollErrors: 0,
              errorCode: '',
              errorMessage: '',
              activeCodec: ev.codec ?? 'jpeg',
            },
            'none'
          );
        }
        if (
          this.snap.state === 'connecting' ||
          this.snap.state === 'waiting_first_frame' ||
          this.snap.state === 'reconnecting'
        ) {
          return this.commitSnap(
            {
              ...this.snap,
              state: 'streaming',
              initialTierRetries: 0,
              transientOfflineRetries: 0,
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
            },
            'none'
          );
        }
        return this.unchangedTransition();
      }
      case 'permission_denied': {
        if (ev.attemptId !== undefined && ev.attemptId !== this.snap.attemptId) {
          return this.unchangedTransition();
        }
        if (this.snap.state === 'disconnected') {
          return this.unchangedTransition();
        }
        return this.commitSnap(
          {
            ...this.snap,
            state: 'blocked_permission',
            attemptId: this.snap.attemptId + 1,
            errorCode: ev.code || 'screen_recording_denied',
            errorMessage: ev.error || '',
            streamingSinceMs: null,
            lastReconnectDelayMs: null,
          },
          'stop_streams'
        );
      }
      case 'target_state': {
        if (this.snap.state === 'disconnected') {
          return this.unchangedTransition();
        }
        if (ev.state === 'permission_denied') {
          return this.commitSnap(
            {
              ...this.snap,
              state: 'blocked_permission',
              attemptId: this.snap.attemptId + 1,
              errorCode: ev.code || 'screen_recording_denied',
              errorMessage: ev.error || '',
              streamingSinceMs: null,
              lastReconnectDelayMs: null,
            },
            'stop_streams'
          );
        }
        if (ev.state === 'offline') {
          if (
            this.snap.state === 'connecting' ||
            this.snap.state === 'waiting_first_frame' ||
            this.snap.state === 'reconnecting'
          ) {
            return this.handleTransientOffline(
              ev.code || 'target_offline',
              ev.error || ''
            );
          }
          return this.commitSnap(
            {
              ...this.snap,
              state: 'error',
              attemptId: this.snap.attemptId + 1,
              errorCode: ev.code || 'target_offline',
              errorMessage: ev.error || '',
              streamingSinceMs: null,
              lastReconnectDelayMs: null,
            },
            'stop_streams'
          );
        }
        if (ev.state === 'frozen' || ev.state === 'stopped') {
          return this.commitSnap(
            {
              ...this.snap,
              state: 'error',
              attemptId: this.snap.attemptId + 1,
              errorCode: ev.code || 'asleep',
              errorMessage: ev.error || '',
              streamingSinceMs: null,
              lastReconnectDelayMs: null,
            },
            'stop_streams'
          );
        }
        return this.unchangedTransition();
      }
      case 'connect_timeout':
      case 'first_frame_timeout':
      case 'pong_timeout': {
        if (ev.attemptId !== this.snap.attemptId) {
          return this.unchangedTransition();
        }
        return this.handleTransportFailure('stream_timeout', '', true);
      }
      case 'decoder_failed': {
        if (ev.attemptId !== this.snap.attemptId) {
          return this.unchangedTransition();
        }
        if (this.snap.state === 'streaming') {
          const nextDecodeFails = this.snap.consecutiveDecodeFailures + 1;
          if (nextDecodeFails < STREAMING_DECODE_FAIL_THRESHOLD) {
            return this.commitSnap(
              { ...this.snap, consecutiveDecodeFailures: nextDecodeFails },
              'request_keyframe'
            );
          }
          return this.enterReconnecting('decoder_failed', ev.error || '');
        }
        return this.handleTransportFailure('decoder_failed', ev.error || '', true);
      }
      case 'ws_error': {
        if (ev.attemptId !== this.snap.attemptId) {
          return this.unchangedTransition();
        }
        if (ev.code === 'screen_recording_denied') {
          return this.dispatch({
            type: 'permission_denied',
            attemptId: ev.attemptId,
            code: ev.code,
            error: ev.error,
          });
        }
        if (
          ev.code === 'target_offline' &&
          (this.snap.state === 'connecting' ||
            this.snap.state === 'waiting_first_frame' ||
            this.snap.state === 'reconnecting')
        ) {
          return this.handleTransientOffline(ev.code, ev.error || '');
        }
        const retryable = ev.retryable !== false && !isTerminalV2Error(ev.code);
        return this.handleTransportFailure(ev.code || '', ev.error || '', retryable);
      }
      case 'poll_error': {
        if (ev.attemptId !== this.snap.attemptId) {
          return this.unchangedTransition();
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
          return this.unchangedTransition();
        }
        const nextErrors = this.snap.consecutivePollErrors + 1;
        if (nextErrors >= FRAME_POLL_MAX_CONSEC_ERRORS) {
          return this.commitSnap(
            {
              ...this.snap,
              state: 'error',
              attemptId: this.snap.attemptId + 1,
              consecutivePollErrors: nextErrors,
              errorCode: ev.code || 'stream_timeout',
              errorMessage: ev.error || '',
              streamingSinceMs: null,
            },
            'stop_streams'
          );
        }
        return this.commitSnap(
          {
            ...this.snap,
            consecutivePollErrors: nextErrors,
            errorCode: ev.code || this.snap.errorCode,
            errorMessage: ev.error || this.snap.errorMessage,
          },
          'none'
        );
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
      return this.unchangedTransition();
    }
    if (!retryable) {
      return this.commitSnap(
        {
          ...this.snap,
          state: 'error',
          attemptId: this.snap.attemptId + 1,
          errorCode: code || 'stream_timeout',
          errorMessage: error,
          streamingSinceMs: null,
          lastReconnectDelayMs: null,
        },
        'stop_streams'
      );
    }
    if (this.snap.state === 'streaming') {
      return this.enterReconnecting(code, error);
    }
    if (this.snap.state === 'reconnecting') {
      const nextTotal = this.snap.reconnectAttempt + 1;
      const nextTierFails = this.snap.tierReconnectFailures + 1;
      if (nextTotal >= RECONNECT_TOTAL_FAIL_THRESHOLD) {
        return this.commitSnap(
          {
            ...this.snap,
            state: 'error',
            attemptId: this.snap.attemptId + 1,
            reconnectAttempt: nextTotal,
            tierReconnectFailures: nextTierFails,
            errorCode: code || 'stream_timeout',
            errorMessage: error,
            streamingSinceMs: null,
            lastReconnectDelayMs: null,
          },
          'stop_streams'
        );
      }
      if (
        nextTierFails >= RECONNECT_TIER_FAIL_THRESHOLD &&
        this.snap.tierIndex + 1 < this.snap.tiers.length
      ) {
        return this.stepDownTier(code, error, nextTotal);
      }
      const delayMs = computeReconnectDelayMs(this.snap.backoffIndex, this.randomFn);
      return this.commitSnap(
        {
          ...this.snap,
          state: 'reconnecting',
          attemptId: this.snap.attemptId + 1,
          reconnectAttempt: nextTotal,
          tierReconnectFailures: nextTierFails,
          backoffIndex: Math.min(
            RECONNECT_BACKOFF_MS.length - 1,
            this.snap.backoffIndex + 1
          ),
          errorCode: code,
          errorMessage: error,
          lastReconnectDelayMs: delayMs,
        },
        'schedule_reconnect',
        delayMs
      );
    }
    if (
      code !== 'decoder_failed' &&
      this.snap.tier !== 'degraded_polling' &&
      this.snap.initialTierRetries < INITIAL_TIER_MAX_RETRIES
    ) {
      return this.commitSnap(
        {
          ...this.snap,
          state: 'connecting',
          attemptId: this.snap.attemptId + 1,
          initialTierRetries: this.snap.initialTierRetries + 1,
          consecutiveDecodeFailures: 0,
          consecutivePollErrors: 0,
          errorCode: code,
          errorMessage: error,
          streamingSinceMs: null,
          lastReconnectDelayMs: null,
        },
        'start_attempt'
      );
    }
    return this.stepDownTier(code, error, this.snap.reconnectAttempt);
  }

  private handleTransientOffline(
    code: string,
    error: string
  ): DesktopFSMTransition {
    if (this.snap.transientOfflineRetries < TRANSIENT_OFFLINE_MAX_RETRIES) {
      const nextRetries = this.snap.transientOfflineRetries + 1;
      const delayMs = computeReconnectDelayMs(nextRetries - 1, this.randomFn);
      return this.commitSnap(
        {
          ...this.snap,
          state: 'reconnecting',
          attemptId: this.snap.attemptId + 1,
          transientOfflineRetries: nextRetries,
          errorCode: code || 'target_offline',
          errorMessage: error,
          streamingSinceMs: null,
          lastReconnectDelayMs: delayMs,
        },
        'schedule_reconnect',
        delayMs
      );
    }
    return this.commitSnap(
      {
        ...this.snap,
        state: 'error',
        attemptId: this.snap.attemptId + 1,
        errorCode: code || 'target_offline',
        errorMessage: error,
        streamingSinceMs: null,
        lastReconnectDelayMs: null,
      },
      'stop_streams'
    );
  }

  private enterReconnecting(code: string, error: string): DesktopFSMTransition {
    const delayMs = computeReconnectDelayMs(this.snap.backoffIndex, this.randomFn);
    return this.commitSnap(
      {
        ...this.snap,
        state: 'reconnecting',
        attemptId: this.snap.attemptId + 1,
        reconnectAttempt: 0,
        tierReconnectFailures: 0,
        backoffIndex: Math.min(
          RECONNECT_BACKOFF_MS.length - 1,
          this.snap.backoffIndex + 1
        ),
        consecutiveDecodeFailures: 0,
        errorCode: code,
        errorMessage: error,
        streamingSinceMs: null,
        lastReconnectDelayMs: delayMs,
      },
      'schedule_reconnect',
      delayMs
    );
  }

  private stepDownTier(
    code: string,
    error: string,
    reconnectAttempt: number
  ): DesktopFSMTransition {
    const nextIdx = this.snap.tierIndex + 1;
    if (nextIdx >= this.snap.tiers.length) {
      return this.commitSnap(
        {
          ...this.snap,
          state: 'error',
          attemptId: this.snap.attemptId + 1,
          reconnectAttempt,
          errorCode: code || 'stream_timeout',
          errorMessage: error,
          streamingSinceMs: null,
          lastReconnectDelayMs: null,
        },
        'stop_streams'
      );
    }
    const nextTier = this.snap.tiers[nextIdx];
    return this.commitSnap(
      {
        ...this.snap,
        state: nextTier === 'degraded_polling' ? 'degraded_polling' : 'connecting',
        attemptId: this.snap.attemptId + 1,
        tierIndex: nextIdx,
        tier: nextTier,
        initialTierRetries: 0,
        reconnectAttempt,
        tierReconnectFailures: 0,
        consecutiveDecodeFailures: 0,
        consecutivePollErrors: 0,
        errorCode: code,
        errorMessage: error,
        streamingSinceMs: null,
        lastReconnectDelayMs: null,
      },
      'start_attempt'
    );
  }
}
