import type { ActiveDesktopTarget, AttachProjectRequest, BotReadPayload, BotStatus, BotTask, BotTaskEvent, BotUpdate, CacheProbeJob, CacheWindowsResponse, ChatMessage, CheckoutProjectRequest, ClusterJoinPreviewRequest, ClusterJoinPreviewResponse, ClusterJoinRequest, ClusterJoinResponse, ComposerPredictionTriggerResponse, ConfigRollbackResult, ConfigSnapshotCreateResp, ConfigSnapshotDiff, ConfigSnapshotStatus, ContextStatsSummary, CreateBotRequest, CreateProjectRequest, DesktopTarget, HostSettingsData, HostSettingsPatch, IntranetCreateSessionResponse, IntranetForwardView, IntranetServicesResponse, LocalEmbedStatus, MentionCandidate, MeshStatus, MessageMedia, MessagePageResult, MessageReplyTo, NodeInfo, PendingApproval, PendingQuestion, PendingSecretRequest, PresencePutRequest, PriorityTier, ProjectCheckoutResult, ProjectDiffResult, ProjectLogResponse, ProjectStatus, ProjectSummary, ProjectSyncResponse, Ripple, RipplePost, RoutineItem, ServerInfo, SettingsData, SlashCommandItem, SpawnTaskRequest, SyncProjectRequest, TailcatStatus, TailscaleStatus, TakeoverRequest, TaskDiffResult, TaskLandResult, TaskRollbackResult, TerminalSession, TerminalTarget, HandbackTerminalResponse, UpdateProjectRequest, UpdateStatus, VoicePolishResult, VoiceTranscribeResult, WorkspaceFileContent, WorkspaceListResult } from '../types'; import { globalSearchPath, type HistorySearchResult } from './chatSearch.ts'; export const CLIENT_PROTOCOL = 2; const CONTROL_CHARS_RE = /[\u0000-\u001f\u007f]/; const HTTPS_PREFIX_RE = /^https:\/\//i; const UNLANDED_ERR_RE = /unlanded|force=true/i; const DEFAULT_GET_HEADERS: Readonly<Record<string, string>> = Object.freeze({ 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web', 'X-Pebble-App': 'pebble' }); const DEFAULT_JSON_HEADERS: Readonly<Record<string, string>> = Object.freeze({ 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web', 'X-Pebble-App': 'pebble', 'Content-Type': 'application/json' });
const SAFE_HTTPS_URL_CACHE_MAX = 256;
const safeHttpsUrlCache = new Map<string, string>();

function hasHttpsPrefixAndNoControlChars(s: string): boolean {
  const len = s.length;
  if (len < 9) return false;
  if (
    (s.charCodeAt(0) | 32) !== 104 || // h
    (s.charCodeAt(1) | 32) !== 116 || // t
    (s.charCodeAt(2) | 32) !== 116 || // t
    (s.charCodeAt(3) | 32) !== 112 || // p
    (s.charCodeAt(4) | 32) !== 115 || // s
    s.charCodeAt(5) !== 58 || // :
    s.charCodeAt(6) !== 47 || // /
    s.charCodeAt(7) !== 47 // /
  ) {
    return false;
  }
  for (let i = 8; i < len; i += 1) {
    const c = s.charCodeAt(i);
    if (c <= 0x1f || c === 0x7f) return false;
  }
  return true;
}

export function safeHttpsUrl(raw?: string | null): string {
  if (!raw) return '';
  const s = raw.charCodeAt(0) <= 32 || raw.charCodeAt(raw.length - 1) <= 32 ? raw.trim() : raw;
  if (!s) return '';
  const cacheable = s.length <= 1024;
  if (cacheable) {
    const cached = safeHttpsUrlCache.get(s);
    if (cached !== undefined) return cached;
  }
  let out = '';
  if (hasHttpsPrefixAndNoControlChars(s)) {
    try {
      const u = new URL(s);
      if (u.protocol === 'https:' && u.hostname && !u.username && !u.password) {
        out = u.toString();
      }
    } catch {
      out = '';
    }
  }
  if (cacheable) {
    if (safeHttpsUrlCache.size >= SAFE_HTTPS_URL_CACHE_MAX) {
      safeHttpsUrlCache.clear();
    }
    safeHttpsUrlCache.set(s, out);
  }
  return out;
}

function isSimpleCanonicalQueryWithoutProto(q: string): boolean {
  const len = q.length;
  if (len === 0) return false;
  let pos = 0;
  while (pos < len) {
    let amp = q.indexOf('&', pos);
    if (amp < 0) amp = len;
    if (amp === pos) return false; // empty segment like && or leading/trailing &
    let eq = -1;
    for (let i = pos; i < amp; i += 1) {
      const c = q.charCodeAt(i);
      if (c === 61 && eq < 0) {
        eq = i;
        continue;
      }
      // Safe canonical URLSearchParams characters (excluding % and + which could normalize)
      const ok =
        (c >= 97 && c <= 122) || // a-z
        (c >= 65 && c <= 90) || // A-Z
        (c >= 48 && c <= 57) || // 0-9
        c === 45 || // -
        c === 95 || // _
        c === 46 || // .
        c === 42; // *
      if (!ok) return false;
    }
    if (eq < 0) return false; // bare key without '=' gets '=' appended by URLSearchParams
    if (eq - pos === 5 && q.startsWith('proto', pos)) return false;
    pos = amp + 1;
  }
  return true;
}

export function withProtocolQuery(rawUrl: string, protocol: number = CLIENT_PROTOCOL): string {
  const hashIdx = rawUrl.indexOf('#');
  const base = hashIdx >= 0 ? rawUrl.slice(0, hashIdx) : rawUrl;
  const hash = hashIdx >= 0 ? rawUrl.slice(hashIdx) : '';
  const queryIdx = base.indexOf('?');
  if (queryIdx < 0) {
    return `${base}?proto=${protocol}${hash}`;
  }
  const pathPart = base.slice(0, queryIdx);
  const queryPart = base.slice(queryIdx + 1);
  if (queryPart.length === 0) {
    return `${pathPart}?proto=${protocol}${hash}`;
  }
  if (isSimpleCanonicalQueryWithoutProto(queryPart)) {
    return `${base}&proto=${protocol}${hash}`;
  }
  const params = new URLSearchParams(queryPart);
  params.set('proto', String(protocol));
  return `${pathPart}?${params.toString()}${hash}`;
} export const SEND_MESSAGE_TIMEOUT_MS = 20_000;
export const ERR_CODE_AUTH_REVOKED = 'auth_revoked';
export const ERR_CODE_PEER_TOKEN_MISMATCH = 'peer_token_mismatch';
export const ERR_CODE_TUNNEL_TRANSIENT = 'tunnel_transient';
export const ERR_CODE_TUNNEL_TIMEOUT = 'tunnel_timeout';
export const ERR_CODE_TUNNEL_UNREACHABLE = 'tunnel_unreachable';
export const ERR_CODE_TUNNEL_RELAY_FAILED = 'tunnel_relay_failed';
export const ERR_CODE_TUNNEL_BAD_GATEWAY = 'tunnel_bad_gateway';
export const ERR_CODE_WARM_ROUTE_AMBIGUOUS = 'warm_route_ambiguous';
export const ERR_CODE_MESSAGE_TOO_LARGE = 'message_too_large';
export const HEADER_PEBBLE_ERROR_CODE = 'X-Pebble-Error-Code';
export const HEADER_PEBBLE_PEER_ID = 'X-Pebble-Peer-Id';
export const HEADER_IDEMPOTENCY_KEY = 'Idempotency-Key';
export const HEADER_OWNER_PIN = 'X-Pebble-Owner-PIN';
export const ERR_CODE_OWNER_AUTH_CANCELLED = 'owner_auth_cancelled';
export const ERR_CODE_OWNER_AUTH_TIMEOUT = 'owner_auth_timeout';
export const ERR_CODE_OWNER_AUTH_FAILED = 'owner_auth_failed';
export const ERR_CODE_OWNER_AUTH_UNAVAILABLE = 'owner_auth_unavailable';
export const ERR_CODE_OWNER_AUTH_LOCKED = 'owner_auth_locked';
export const ERR_CODE_OWNER_AUTH_PIN_REQUIRED = 'owner_auth_pin_required';
export const ERR_CODE_OWNER_AUTH_INVALID_PIN = 'owner_auth_invalid_pin';
export const ERR_CODE_OWNER_AUTH_DEVICE_VERIFICATION_REQUIRED = 'owner_auth_device_verification_required';
export const ERR_CODE_OWNER_AUTH_UNTRUSTED_CALLER = 'owner_auth_untrusted_caller';
export interface APIErrorDetails { conflicts?: string[]; files?: string[]; branch?: string; missingMediaIds?: string[]; peerId?: string; retryable?: boolean; retryAfterSec?: number; detail?: string; payload?: unknown; }
export class APIError extends Error {
  status: number; code?: string; detail?: string; peerId?: string; retryable?: boolean; retryAfterSec?: number; requiredCapability?: string; minProtocol?: number; conflicts?: string[]; files?: string[]; branch?: string; missingMediaIds?: string[]; payload?: unknown;
  constructor(message: string, status: number, code?: string, requiredCapability?: string, minProtocol?: number, details?: APIErrorDetails) {
    super(message);
    this.name = 'APIError';
    this.status = status;
    this.code = code;
    this.detail = details?.detail;
    this.peerId = details?.peerId;
    this.retryable = details?.retryable;
    this.retryAfterSec = details?.retryAfterSec;
    this.requiredCapability = requiredCapability;
    this.minProtocol = minProtocol;
    this.conflicts = details?.conflicts;
    this.files = details?.files;
    this.branch = details?.branch;
    this.missingMediaIds = details?.missingMediaIds;
    this.payload = details?.payload;
  }
}
function parseStringArray(value: unknown): string[] | undefined { if (!Array.isArray(value)) return undefined; return value.filter((item): item is string => typeof item === 'string'); }
function readHeader(headers: Headers | Record<string, string> | null | undefined, name: string): string | undefined {
  if (!headers) return undefined;
  if (typeof (headers as Headers).get === 'function') {
    const v = (headers as Headers).get(name) || (headers as Headers).get(name.toLowerCase());
    return v && v.trim() ? v.trim() : undefined;
  }
  const rec = headers as Record<string, string>;
  const direct = rec[name] ?? rec[name.toLowerCase()];
  return typeof direct === 'string' && direct.trim() ? direct.trim() : undefined;
}
function normalizeErrorCode(raw?: string): string | undefined {
  if (!raw) return undefined;
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  if (trimmed === 'peer_unauthorized') return ERR_CODE_PEER_TOKEN_MISMATCH;
  return trimmed;
}
export function buildAPIError(status: number, data: unknown, headers?: Headers | Record<string, string> | null): APIError {
  const obj = data && typeof data === 'object' && !Array.isArray(data) ? (data as Record<string, unknown>) : null;
  const message = obj && typeof obj.error === 'string' && obj.error.trim() ? obj.error : `HTTP ${status}`;
  const headerCode = normalizeErrorCode(readHeader(headers, HEADER_PEBBLE_ERROR_CODE));
  const bodyCode = normalizeErrorCode(obj && typeof obj.code === 'string' ? obj.code : undefined);
  const code = headerCode || bodyCode;
  const detail = obj && typeof obj.detail === 'string' && obj.detail.trim() ? obj.detail.trim() : undefined;
  const peerId = readHeader(headers, HEADER_PEBBLE_PEER_ID) || (obj && typeof obj.peerId === 'string' && obj.peerId.trim() ? obj.peerId.trim() : undefined);
  const retryable = obj && typeof obj.retryable === 'boolean' ? obj.retryable : (code === ERR_CODE_PEER_TOKEN_MISMATCH || code === ERR_CODE_TUNNEL_TRANSIENT || code === ERR_CODE_TUNNEL_TIMEOUT || code === ERR_CODE_TUNNEL_UNREACHABLE || code === ERR_CODE_TUNNEL_RELAY_FAILED || code === ERR_CODE_TUNNEL_BAD_GATEWAY ? true : (code === ERR_CODE_AUTH_REVOKED || code === ERR_CODE_WARM_ROUTE_AMBIGUOUS) ? false : undefined);
  const requiredCapability = obj && typeof obj.requiredCapability === 'string' ? obj.requiredCapability : undefined;
  const minProtocol = obj && typeof obj.minProtocol === 'number' ? obj.minProtocol : undefined;
  const conflicts = obj ? parseStringArray(obj.conflicts) : undefined;
  const files = obj ? parseStringArray(obj.files) : undefined;
  const branch = obj && typeof obj.branch === 'string' && obj.branch ? obj.branch : undefined;
  const missingMediaIds = obj ? parseStringArray(obj.missingMediaIds) : undefined;
  const rawRetryAfterBody = obj && typeof obj.retryAfterSec === 'number' && Number.isFinite(obj.retryAfterSec) && obj.retryAfterSec > 0 ? Math.ceil(obj.retryAfterSec) : undefined;
  const rawRetryAfterHdr = readHeader(headers, 'Retry-After');
  const parsedRetryAfterHdr = rawRetryAfterHdr && /^\d+$/.test(rawRetryAfterHdr) ? Number.parseInt(rawRetryAfterHdr, 10) : undefined;
  const retryAfterSec = rawRetryAfterBody ?? (parsedRetryAfterHdr && parsedRetryAfterHdr > 0 ? parsedRetryAfterHdr : undefined);
  return new APIError(message, status, code, requiredCapability, minProtocol, { conflicts, files, branch, missingMediaIds, peerId, retryable, retryAfterSec, detail, payload: data });
}
export function isAuthRevokedError(err: unknown): boolean {
  if (!(err instanceof APIError)) return false;
  if (err.code === ERR_CODE_AUTH_REVOKED) return true;
  if (err.code === ERR_CODE_PEER_TOKEN_MISMATCH || err.code === ERR_CODE_TUNNEL_TRANSIENT) return false;
  // legacy-compat: older backends return 401 with no structured code or legacy invalid_token/missing_token
  return err.status === 401 && (!err.code || err.code === 'unauthorized' || err.code === 'invalid_token' || err.code === 'missing_token');
}
export function isPeerTokenMismatchError(err: unknown): boolean {
  return err instanceof APIError && (err.code === ERR_CODE_PEER_TOKEN_MISMATCH || err.code === 'peer_unauthorized');
}
export function isIdempotentRequest(method: string, opts?: { idempotencyKey?: string; clientMsgId?: string; body?: unknown }): boolean {
  const upper = (method || 'GET').toUpperCase();
  if (upper === 'GET' || upper === 'HEAD' || upper === 'PUT' || upper === 'DELETE') return true;
  if (upper === 'POST') {
    if (opts?.idempotencyKey && opts.idempotencyKey.trim()) return true;
    if (opts?.clientMsgId && opts.clientMsgId.trim()) return true;
    if (opts?.body && typeof opts.body === 'object' && !Array.isArray(opts.body)) {
      const cid = (opts.body as Record<string, unknown>).clientMsgId;
      if (typeof cid === 'string' && cid.trim()) return true;
    }
  }
  return false;
}
export function isAttachmentExpiredError(err: unknown): err is APIError { return (err instanceof APIError && (err.status === 410 || err.code === 'attachment_expired')); } export function isLandConflictError(err: unknown): err is APIError { return (err instanceof APIError && (err.code === 'land_conflict' || (err.status === 409 && Array.isArray(err.conflicts) && err.conflicts.length > 0))); } export function isWorktreeUnlandedError(err: unknown): boolean { if (err instanceof APIError && err.code === 'worktree_unlanded_changes') { return true; } return err instanceof Error && UNLANDED_ERR_RE.test(err.message); } export function isUnsupportedCapabilityError(err: unknown): boolean { return (err instanceof APIError && (err.status === 404 || err.status === 405 || err.status === 501 || err.code === 'capability_unsupported')); }
export type ConnectionErrorI18nKey = 'netTimeout' | 'netRelayFailed' | 'netTunnelUnavailable' | 'netUnreachable';
const RAW_RACE_CHAIN_RE = /\b(?:mdns|lan|wan|cgnat|tailcat|relay):|all tunnel race candidates failed|no dialable tunnel candidates|no valid tunnel race candidates|host health probe (?:failed|timed out)|tailcat dial udp|tailcat: server unreachable/i;
const RAW_TIMEOUT_RE = /context deadline exceeded|i\/o timeout|timed out|\betimedout\b/i;
const RAW_NETWORK_RE = /failed to fetch|networkerror|load failed|network error|connection reset by peer|broken pipe|unexpected eof|connection refused|no route to host|network is unreachable|\beconnrefused\b/i;
export function classifyConnectionErrorKey(err: unknown): ConnectionErrorI18nKey | null {
  if (err instanceof APIError) {
    switch (err.code) {
      case ERR_CODE_TUNNEL_TIMEOUT:
      case 'upload_timeout':
        return 'netTimeout';
      case ERR_CODE_TUNNEL_RELAY_FAILED:
        return 'netRelayFailed';
      case ERR_CODE_TUNNEL_TRANSIENT:
      case ERR_CODE_TUNNEL_UNREACHABLE:
        return 'netTunnelUnavailable';
      case ERR_CODE_TUNNEL_BAD_GATEWAY:
      case 'upload_interrupted':
        return 'netUnreachable';
      default:
        break;
    }
    if (err.status === 408 || err.status === 504) return 'netTimeout';
    if (err.status === 502 || err.status === 503 || err.status === 0) return 'netTunnelUnavailable';
  }
  if (err instanceof TypeError) {
    return 'netTunnelUnavailable';
  }
  if (err instanceof Error) {
    const msg = (err.message || '').trim();
    if (!msg) return null;
    if (RAW_RACE_CHAIN_RE.test(msg)) {
      if (/\b(?:relay|tailcat):/i.test(msg) && !RAW_TIMEOUT_RE.test(msg)) {
        return 'netRelayFailed';
      }
      return 'netTunnelUnavailable';
    }
    if (RAW_TIMEOUT_RE.test(msg)) return 'netTimeout';
    if (RAW_NETWORK_RE.test(msg)) return 'netTunnelUnavailable';
  }
  return null;
}
export function formatConnectionError(err: unknown, t: (key: string, vars?: Record<string, string | number>) => string): string {
  const key = classifyConnectionErrorKey(err);
  if (key) return t(key);
  if (err instanceof Error && err.message && err.message !== 'unauthorized') {
    return err.message;
  }
  return t('netTunnelUnavailable');
}
import { apiErrorCodeToI18nKey } from './localizedNotice.ts';
import type { LocalizedNotice } from '../types';

export function formatAPIError(err: unknown, t: (key: string, vars?: Record<string, string | number>) => string, fallbackKey = 'opFailed'): string {
  if (err instanceof APIError && err.code) {
    const codeKey = apiErrorCodeToI18nKey(err.code);
    if (codeKey) return t(codeKey);
  }
  const connKey = classifyConnectionErrorKey(err);
  if (connKey) return t(connKey);
  if (err instanceof Error && err.message && err.message !== 'unauthorized') {
    return err.message;
  }
  return t(fallbackKey);
}
export function formatSendError(err: unknown, t: (key: string, vars?: Record<string, string | number>) => string): string {
  if (err instanceof APIError && err.code) {
    const codeKey = apiErrorCodeToI18nKey(err.code);
    if (codeKey) return t(codeKey);
  }
  const connKey = classifyConnectionErrorKey(err);
  if (connKey) {
    return t(connKey);
  }
  if (err instanceof Error && err.message && err.message !== 'unauthorized') {
    return err.message;
  }
  return t('msgSendFailed');
} let unauthorizedHandler: (() => void) | null = null; export function setUnauthorizedHandler(fn: (() => void) | null): void { unauthorizedHandler = fn; }
export type ApiErrorReporter = (level: 'warn' | 'error', message: string, fields?: Record<string, string>) => void;
let apiErrorReporter: ApiErrorReporter | null = null;
export function setApiErrorReporter(fn: ApiErrorReporter | null): void { apiErrorReporter = fn; }
function isAbortError(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false;
  return (err as { name?: unknown }).name === 'AbortError';
}
function reportApiFailure(method: string, path: string, status?: number, err?: unknown, detail?: string): void {
  if (!apiErrorReporter) return;
  if (isAbortError(err)) return;
  if (status === 401 || status === 304) return;
  const cleanPath = path.split('?')[0];
  if (cleanPath === '/api/debug/logs' || cleanPath.startsWith('/api/debug/logs/')) return;
  const upperMethod = (method || 'GET').toUpperCase();
  if (typeof status === 'number') {
    const level: 'warn' | 'error' = status >= 500 ? 'error' : 'warn';
    const suffix = detail && detail.trim() ? ` (${detail.trim().slice(0, 160)})` : '';
    apiErrorReporter(level, `${upperMethod} ${cleanPath} -> HTTP ${status}${suffix}`, { method: upperMethod, path: cleanPath, status: String(status) });
    return;
  }
  const msg = err instanceof Error ? err.message : String(err ?? 'network error');
  apiErrorReporter('error', `${upperMethod} ${cleanPath} network error: ${msg.slice(0, 160)}`, { method: upperMethod, path: cleanPath });
}
import { isLoopbackHostname } from '../components/desktop/desktopTarget.ts';

let inFlightLoopbackCookieRefresh: Promise<boolean> | null = null;
const DESKTOP_AUTH_REFRESH_TIMEOUT_MS = 4_000;

interface WailsDesktopAuthWindow {
  __pebbleDesktopShell?: boolean;
  __pebbleWinShell?: boolean;
  __bothubMacShell?: boolean;
  __pebbleWailsReadySent?: boolean;
  __pebbleDesktopAuthDone?: (ok: boolean) => void;
  _wails?: { invoke?: (msg: string) => void };
  chrome?: { webview?: { postMessage?: (msg: string) => void } };
  webkit?: { messageHandlers?: { external?: { postMessage?: (msg: string) => void } } };
  wails?: { Events?: { Emit?: (name: string) => void } };
}

function isLoopbackWindowOrigin(): boolean {
  if (typeof window === 'undefined' || !window.location) return false;
  return isLoopbackHostname(window.location.hostname);
}

function hasWailsDesktopAuthBridge(): boolean {
  if (typeof window === 'undefined') return false;
  const w = window as unknown as WailsDesktopAuthWindow;
  const hasEmitter =
    typeof w._wails?.invoke === 'function' ||
    typeof w.chrome?.webview?.postMessage === 'function' ||
    typeof w.webkit?.messageHandlers?.external?.postMessage === 'function' ||
    typeof w.wails?.Events?.Emit === 'function';
  return hasEmitter && Boolean(w.__pebbleDesktopShell || w.__pebbleWinShell || w.__bothubMacShell || w._wails || w.chrome?.webview);
}

function emitWailsDesktopMessage(msg: string, eventName?: string): boolean {
  if (typeof window === 'undefined') return false;
  const w = window as unknown as WailsDesktopAuthWindow;
  try {
    if (typeof w._wails?.invoke === 'function') {
      w._wails.invoke(msg);
      return true;
    }
    if (typeof w.chrome?.webview?.postMessage === 'function') {
      w.chrome.webview.postMessage(msg);
      return true;
    }
    if (typeof w.webkit?.messageHandlers?.external?.postMessage === 'function') {
      w.webkit.messageHandlers.external.postMessage(msg);
      return true;
    }
    if (eventName && typeof w.wails?.Events?.Emit === 'function') {
      w.wails.Events.Emit(eventName);
      return true;
    }
  } catch {}
  return false;
}

function requestDesktopShellAuthRefresh(): Promise<boolean> {
  if (typeof window === 'undefined') return Promise.resolve(false);
  const w = window as unknown as WailsDesktopAuthWindow;
  return new Promise<boolean>((resolve) => {
    let settled = false;
    const prevCb = w.__pebbleDesktopAuthDone;
    const finish = (ok: boolean) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (w.__pebbleDesktopAuthDone === onDone) {
        if (prevCb) {
          w.__pebbleDesktopAuthDone = prevCb;
        } else {
          delete w.__pebbleDesktopAuthDone;
        }
      }
      resolve(ok);
    };
    const onDone = (ok: boolean) => {
      finish(Boolean(ok));
    };
    const timer = setTimeout(() => finish(false), DESKTOP_AUTH_REFRESH_TIMEOUT_MS);
    w.__pebbleDesktopAuthDone = onDone;
    if (!w.__pebbleWailsReadySent) {
      w.__pebbleWailsReadySent = true;
      emitWailsDesktopMessage('wails:runtime:ready');
    }
    if (!emitWailsDesktopMessage('wails:event:emit:pebble:desktop:auth-refresh', 'pebble:desktop:auth-refresh')) {
      finish(false);
    }
  });
}

async function refreshLoopbackSessionCookie(): Promise<boolean> {
  if (!isLoopbackWindowOrigin()) return false;
  if (!inFlightLoopbackCookieRefresh) {
    if (hasWailsDesktopAuthBridge()) {
      inFlightLoopbackCookieRefresh = requestDesktopShellAuthRefresh()
        .catch(() => false)
        .finally(() => {
          inFlightLoopbackCookieRefresh = null;
        });
    } else {
      inFlightLoopbackCookieRefresh = fetch('/', {
        method: 'GET',
        cache: 'no-store',
        credentials: 'same-origin',
      })
        .then((res) => res.ok)
        .catch(() => false)
        .finally(() => {
          inFlightLoopbackCookieRefresh = null;
        });
    }
  }
  return inFlightLoopbackCookieRefresh;
}

export async function checkAuthStatus(): Promise<'ok' | 'unauthorized' | 'reconnect' | 'error'> {
  try {
    let res = await fetch('/api/bots', { method: 'GET', headers: DEFAULT_GET_HEADERS as Record<string, string> });
    if (res.status === 401 && isLoopbackWindowOrigin()) {
      if (await refreshLoopbackSessionCookie()) {
        res = await fetch('/api/bots', { method: 'GET', headers: DEFAULT_GET_HEADERS as Record<string, string> });
      }
    }
    if (res.status === 401) {
      let data: unknown = undefined;
      try { data = await res.json(); } catch { data = undefined; }
      const err = buildAPIError(401, data, res.headers);
      if (isPeerTokenMismatchError(err) || err.code === ERR_CODE_TUNNEL_TRANSIENT) {
        void runSilentReconnectOnce();
        return 'reconnect';
      }
      unauthorizedHandler?.();
      return 'unauthorized';
    }
    return res.ok ? 'ok' : 'error';
  } catch {
    return 'error';
  }
}
let silentReconnectDepth = 0;
let silentReconnectWaiters: Array<() => void> = [];
let silentReconnectHandler: (() => Promise<void>) | null = null;
let endpointIdentityProvider: (() => string) | null = null;
let inFlightSilentReconnect: Promise<boolean> | null = null;

export function setSilentReconnectHandler(fn: (() => Promise<void>) | null): void {
  silentReconnectHandler = fn;
  inFlightSilentReconnect = null;
}

export function setEndpointIdentityProvider(fn: (() => string) | null): void {
  endpointIdentityProvider = fn;
}

export function beginSilentReconnectGate(): void {
  silentReconnectDepth += 1;
}

export function endSilentReconnectGate(): void {
  if (silentReconnectDepth > 0) silentReconnectDepth -= 1;
  if (silentReconnectDepth === 0 && silentReconnectWaiters.length > 0) {
    const waiters = silentReconnectWaiters;
    silentReconnectWaiters = [];
    for (const wake of waiters) wake();
  }
}

export async function runSilentReconnectOnce(): Promise<boolean> {
  if (!silentReconnectHandler) return false;
  if (!inFlightSilentReconnect) {
    beginSilentReconnectGate();
    inFlightSilentReconnect = Promise.resolve()
      .then(() => silentReconnectHandler!())
      .then(() => true)
      .catch(() => false)
      .finally(() => {
        inFlightSilentReconnect = null;
        endSilentReconnectGate();
      });
  }
  return inFlightSilentReconnect;
}

export async function waitForSilentReconnectIfNeeded(timeoutMs = 7_000): Promise<void> {
  if (silentReconnectDepth <= 0) return;
  await new Promise<void>((resolve) => {
    let settled = false;
    const done = () => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      resolve();
    };
    const timer = setTimeout(() => {
      silentReconnectWaiters = silentReconnectWaiters.filter((w) => w !== done);
      done();
    }, Math.max(0, timeoutMs));
    silentReconnectWaiters.push(done);
  });
}

function isGateBypassPath(cleanPath: string): boolean {
  return cleanPath === '/api/healthz' || cleanPath === '/api/health' || cleanPath === '/api/login' || cleanPath === '/healthz';
}

async function fetchWithUnifiedMiddleware(
  path: string,
  method: string,
  makeInit: () => RequestInit,
  opts: { bypassGate?: boolean; idempotencyKey?: string; clientMsgId?: string; body?: unknown; signal?: AbortSignal; retryDelayMs?: number } = {},
): Promise<{ res: Response; data: unknown; parsedBody: boolean }> {
  const cleanPath = path.split('?')[0];
  const bypassGate = Boolean(opts.bypassGate) || isGateBypassPath(cleanPath);
  const canRetry = !bypassGate && isIdempotentRequest(method, opts);
  const allowCrossHostRetry = (method || 'GET').toUpperCase() !== 'POST';
  for (let attempt = 0; attempt < 2; attempt += 1) {
    if (!bypassGate) {
      await waitForSilentReconnectIfNeeded();
    }
    const endpointBefore = endpointIdentityProvider ? endpointIdentityProvider() : '';
    let res: Response;
    try {
      res = await fetch(path, makeInit());
    } catch (err) {
      if (attempt === 0 && canRetry && !isAbortError(err) && !opts.signal?.aborted && silentReconnectHandler) {
        await runSilentReconnectOnce();
        const endpointAfter = endpointIdentityProvider ? endpointIdentityProvider() : '';
        if (allowCrossHostRetry || endpointBefore === endpointAfter) {
          continue;
        }
      }
      reportApiFailure(method, path, undefined, err);
      throw err;
    }
    if (res.status === 401 && cleanPath !== '/api/login' && isLoopbackWindowOrigin()) {
      if (await refreshLoopbackSessionCookie()) {
        try {
          res = await fetch(path, makeInit());
        } catch (err) {
          reportApiFailure(method, path, undefined, err);
          throw err;
        }
      }
    }
    if (res.status === 401 && cleanPath !== '/api/login') {
      let data: unknown = undefined;
      try { data = await res.json(); } catch { data = undefined; }
      const apiErr = buildAPIError(401, data, res.headers);
      if (isPeerTokenMismatchError(apiErr) || apiErr.code === ERR_CODE_TUNNEL_TRANSIENT) {
        if (!bypassGate && attempt === 0 && !opts.signal?.aborted) {
          if (silentReconnectHandler) {
            await runSilentReconnectOnce();
          } else if (canRetry && opts.retryDelayMs !== undefined) {
            await sleepWithSignal(opts.retryDelayMs, opts.signal);
          }
          const endpointAfter = endpointIdentityProvider ? endpointIdentityProvider() : '';
          if (canRetry && (allowCrossHostRetry || isPeerTokenMismatchError(apiErr) || endpointBefore === endpointAfter)) continue;
        }
        throw apiErr;
      }
      unauthorizedHandler?.();
      throw apiErr;
    }
    if (!res.ok && res.status !== 304) {
      let data: unknown = undefined;
      try { data = await res.json(); } catch { data = undefined; }
      const apiErr = buildAPIError(res.status, data, res.headers);
      if (attempt === 0 && canRetry && !opts.signal?.aborted && isRetryableTunnelError(apiErr)) {
        if (silentReconnectHandler) {
          await runSilentReconnectOnce();
        } else {
          await sleepWithSignal(opts.retryDelayMs ?? 500, opts.signal);
        }
        const endpointAfter = endpointIdentityProvider ? endpointIdentityProvider() : '';
        if (allowCrossHostRetry || endpointBefore === endpointAfter) continue;
      }
      reportApiFailure(method, path, res.status, undefined, apiErr.message);
      throw apiErr;
    }
    return { res, data: undefined, parsedBody: false };
  }
  throw new APIError('request failed', 0);
}

export async function api<T = unknown>(path: string, opts: { method?: string; body?: unknown; headers?: Record<string, string>; signal?: AbortSignal; bypassGate?: boolean; idempotencyKey?: string; retryDelayMs?: number; } = {}): Promise<T> {
  const method = opts.method || 'GET';
  const bodyObj = opts.body && typeof opts.body === 'object' && !Array.isArray(opts.body) ? (opts.body as Record<string, unknown>) : null;
  const clientMsgId = bodyObj && typeof bodyObj.clientMsgId === 'string' && bodyObj.clientMsgId.trim() ? bodyObj.clientMsgId.trim() : undefined;
  const effectiveIdemKey = opts.idempotencyKey?.trim() || clientMsgId;
  const baseHeaders = (opts.body !== undefined ? DEFAULT_JSON_HEADERS : DEFAULT_GET_HEADERS) as Record<string, string>;
  const hasCustomHeaders = Boolean(opts.headers && Object.keys(opts.headers).length > 0);
  const headers: Record<string, string> = hasCustomHeaders || effectiveIdemKey
    ? {
        ...baseHeaders,
        ...(opts.headers || {}),
        ...(effectiveIdemKey ? { [HEADER_IDEMPOTENCY_KEY]: effectiveIdemKey } : {}),
      }
    : baseHeaders;
  const bodyStr = opts.body !== undefined ? JSON.stringify(opts.body) : undefined;
  const { res } = await fetchWithUnifiedMiddleware(
    path,
    method,
    () => ({ method: opts.method, headers, signal: opts.signal, body: bodyStr }),
    { bypassGate: opts.bypassGate, idempotencyKey: effectiveIdemKey, clientMsgId, body: opts.body, signal: opts.signal, retryDelayMs: opts.retryDelayMs },
  );
  let data: unknown = undefined;
  try { data = await res.json(); } catch { data = undefined; }
  return (data ?? {}) as T;
} export type FetchBotMessagesResult = | { notModified: true; etag: string; } | { notModified: false; messages: ChatMessage[]; etag: string; delta?: boolean; hasMoreBefore?: boolean; hasMoreAfter?: boolean; oldestId?: string; newestId?: string; };
export interface BootstrapResp {
  bots?: BotStatus[];
  server?: ServerInfo;
  botPreviewsIncluded?: boolean;
  tasksByBot?: Record<string, BotTask[]>;
  ripplesByBot?: Record<string, Ripple[]>;
  settings?: SettingsData;
  nodes?: NodeInfo[];
  takeovers?: TakeoverRequest[];
  desktopTargets?: { targets?: DesktopTarget[]; activeTarget?: ActiveDesktopTarget; };
  questions?: PendingQuestion[];
  secrets?: PendingSecretRequest[];
  approvals?: PendingApproval[];
  activeBotId?: string;
  activeMessages?: ChatMessage[];
  activeMessagesEtag?: string;
  activeMessagesNotModified?: boolean;
  activeMessagesDelta?: boolean;
  activeMessagesHasMoreBefore?: boolean;
  eventSeq?: number;
  eventCursor?: string;
}
export async function fetchBootstrap(opts: { activeBot?: string; messagesLimit?: number; activeBotEtag?: string; activeBotAfterId?: string; } = {}): Promise<BootstrapResp> {
  const qs = new URLSearchParams();
  if (opts.activeBot) {
    qs.set('activeBot', opts.activeBot);
    qs.set('messagesLimit', String(opts.messagesLimit ?? 200));
    if (opts.activeBotEtag) qs.set('activeBotEtag', opts.activeBotEtag);
    if (opts.activeBotAfterId) qs.set('activeBotAfterId', opts.activeBotAfterId);
  }
  const q = qs.toString();
  return api<BootstrapResp>(`/api/bootstrap${q ? `?${q}` : ''}`);
}
export async function fetchBotMessages(
  botId: string, opts: { limit?: number; etag?: string; afterId?: string; signal?: AbortSignal; } = {}
): Promise<FetchBotMessagesResult> {
  const limit = opts.limit ?? 200; const afterPart = opts.afterId && opts.etag ? `&afterId=${encodeURIComponent(opts.afterId)}` : ''; const path = `/api/bots/${encodeURIComponent(botId)}/messages?limit=${limit}${afterPart}`; const headers: Record<string, string> = { 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web' }; if (opts.etag) { headers['If-None-Match'] = opts.etag; }
  const { res } = await fetchWithUnifiedMiddleware(path, 'GET', () => ({ method: 'GET', headers, cache: 'no-store', signal: opts.signal }), { signal: opts.signal });
  const responseEtag = res.headers?.get?.('ETag') || res.headers?.get?.('etag') || ''; if (res.status === 304) { return { notModified: true, etag: responseEtag || opts.etag || '' }; } let data: unknown = undefined; try { data = await res.json(); } catch { data = undefined; } const obj = data && typeof data === 'object' && !Array.isArray(data) ? (data as { messages?: ChatMessage[]; delta?: boolean; hasMoreBefore?: boolean; hasMoreAfter?: boolean; oldestId?: string; newestId?: string; }) : {}; return { notModified: false, messages: Array.isArray(obj.messages) ? obj.messages : [], etag: responseEtag, delta: obj.delta === true, hasMoreBefore: typeof obj.hasMoreBefore === 'boolean' ? obj.hasMoreBefore : undefined, hasMoreAfter: typeof obj.hasMoreAfter === 'boolean' ? obj.hasMoreAfter : undefined, oldestId: typeof obj.oldestId === 'string' ? obj.oldestId : undefined, newestId: typeof obj.newestId === 'string' ? obj.newestId : undefined };
}
export async function fetchBotMessagesPage(
  botId: string,
  opts: { beforeId?: string; afterId?: string; direction?: 'before' | 'after'; aroundId?: string; limit?: number; before?: number; after?: number; signal?: AbortSignal; } = {}
): Promise<MessagePageResult> {
  const qs = new URLSearchParams();
  if (opts.aroundId) {
    qs.set('aroundId', opts.aroundId);
    if (opts.before && opts.before > 0) qs.set('before', String(opts.before));
    if (opts.after && opts.after > 0) qs.set('after', String(opts.after));
  } else if (opts.beforeId) {
    qs.set('beforeId', opts.beforeId);
    if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit));
  } else if (opts.afterId) {
    qs.set('afterId', opts.afterId);
    qs.set('direction', opts.direction || 'after');
    if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit));
  } else if (opts.limit && opts.limit > 0) {
    qs.set('limit', String(opts.limit));
  }
  const q = qs.toString();
  const data = await api<Partial<MessagePageResult>>(`/api/bots/${encodeURIComponent(botId)}/messages${q ? `?${q}` : ''}`, { signal: opts.signal });
  return {
    messages: Array.isArray(data.messages) ? data.messages : [],
    hasMoreBefore: Boolean(data.hasMoreBefore),
    hasMoreAfter: Boolean(data.hasMoreAfter),
    oldestId: typeof data.oldestId === 'string' ? data.oldestId : undefined,
    newestId: typeof data.newestId === 'string' ? data.newestId : undefined,
    anchorFound: typeof data.anchorFound === 'boolean' ? data.anchorFound : undefined,
  };
}
export async function markBotRead(
  botId: string,
  body?: { lastReadMsgId?: string; lastReadAt?: string; unread?: boolean; },
  opts?: { signal?: AbortSignal; }
): Promise<BotReadPayload> {
  return api<BotReadPayload>(`/api/bots/${encodeURIComponent(botId)}/read`, {
    method: 'PUT',
    body: body ?? {},
    signal: opts?.signal,
  });
}
export async function reportPresence(
  req: PresencePutRequest,
  opts?: { keepalive?: boolean; signal?: AbortSignal; }
): Promise<void> {
  if (opts?.keepalive) {
    try {
      await fetch('/api/presence', {
        method: 'PUT',
        headers: DEFAULT_JSON_HEADERS as Record<string, string>,
        body: JSON.stringify(req),
        keepalive: true,
        credentials: 'same-origin',
      });
    } catch {}
    return;
  }
  await api<{ ok?: boolean }>('/api/presence', { method: 'PUT', body: req, signal: opts?.signal });
}
export async function searchGlobalMessages(
  query: string,
  opts?: { botId?: string; before?: string; limit?: number; maxChars?: number; signal?: AbortSignal; }
): Promise<HistorySearchResult> {
  const data = await api<Partial<HistorySearchResult>>(globalSearchPath(query, opts), { signal: opts?.signal });
  return {
    query: typeof data.query === 'string' ? data.query : query,
    total: typeof data.total === 'number' ? data.total : 0,
    returned: typeof data.returned === 'number' ? data.returned : (Array.isArray(data.hits) ? data.hits.length : 0),
    hasMore: Boolean(data.hasMore),
    nextBefore: typeof data.nextBefore === 'string' ? data.nextBefore : undefined,
    hits: Array.isArray(data.hits) ? data.hits : [],
  };
}
 const BOT_COMMANDS_TTL_MS = 15_000; interface BotCommandsCacheEntry { commands: SlashCommandItem[]; etag: string; expiresAt: number; } const botCommandsCache = new Map<string, BotCommandsCacheEntry>(); const botCommandsInFlight = new Map<string, Promise<SlashCommandItem[]>>(); export function clearBotCommandsCache(botId?: string): void { if (!botId) { botCommandsCache.clear(); botCommandsInFlight.clear(); return; } botCommandsCache.delete(botId); botCommandsInFlight.delete(botId); }
export async function fetchBotCommands(
  botId: string, opts: { force?: boolean; } = {}
): Promise<SlashCommandItem[]> {
  if (!botId) return []; const now = Date.now(); const cached = botCommandsCache.get(botId); if (!opts.force && cached && now < cached.expiresAt) { return cached.commands; } const inflight = !opts.force ? botCommandsInFlight.get(botId) : undefined; if (inflight) { return inflight; }
  const req = (async () => {
    const path = `/api/bots/${encodeURIComponent(botId)}/commands`; const headers: Record<string, string> = { 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web' }; if (!opts.force && cached?.etag) { headers['If-None-Match'] = cached.etag; }
    const { res } = await fetchWithUnifiedMiddleware(path, 'GET', () => ({ method: 'GET', headers, cache: 'no-store' }));
    const responseEtag = res.headers?.get?.('ETag') || res.headers?.get?.('etag') || ''; if (res.status === 304 && cached) { const refreshed: BotCommandsCacheEntry = { commands: cached.commands, etag: responseEtag || cached.etag, expiresAt: Date.now() + BOT_COMMANDS_TTL_MS }; botCommandsCache.set(botId, refreshed); return refreshed.commands; } let data: unknown = undefined; try { data = await res.json(); } catch { data = undefined; } const obj = data && typeof data === 'object' && !Array.isArray(data) ? (data as { commands?: SlashCommandItem[]; }) : {};
    const commands = Array.isArray(obj.commands) ? obj.commands : []; botCommandsCache.set(botId, { commands, etag: responseEtag, expiresAt: Date.now() + BOT_COMMANDS_TTL_MS }); return commands;
  })().finally(() => { if (botCommandsInFlight.get(botId) === req) { botCommandsInFlight.delete(botId); } });
  botCommandsInFlight.set(botId, req); return req;
}
export async function fetchBotMentions(botId: string, query: string, limit = 30): Promise<MentionCandidate[]> { const data = await api<{ items?: MentionCandidate[]; }>(`/api/bots/${encodeURIComponent(botId)}/mentions?q=${encodeURIComponent(query)}&limit=${limit}`); return data.items || []; }
const CHUNKED_UPLOAD_THRESHOLD_BYTES = 2 * 1024 * 1024;
const CHUNK_FALLBACK_MIN_BYTES = 256 * 1024;
const DEFAULT_UPLOAD_CHUNK_BYTES = 1 * 1024 * 1024;
const UPLOAD_SINGLE_TIMEOUT_MS = 120_000;
const UPLOAD_CHUNK_TIMEOUT_MS = 90_000;
const UPLOAD_META_TIMEOUT_MS = 30_000;
const UPLOAD_DEFAULT_MAX_ATTEMPTS = 4;
const UPLOAD_RETRY_BASE_DELAY_MS = 800;
const UPLOAD_RETRY_MAX_DELAY_MS = 5_000;
const RETRYABLE_UPLOAD_CODES = new Set(['upload_interrupted', 'upload_timeout', ERR_CODE_TUNNEL_BAD_GATEWAY, ERR_CODE_TUNNEL_TIMEOUT, ERR_CODE_TUNNEL_TRANSIENT, ERR_CODE_TUNNEL_UNREACHABLE, ERR_CODE_TUNNEL_RELAY_FAILED, ERR_CODE_PEER_TOKEN_MISMATCH]);
const RETRYABLE_TUNNEL_CODES = new Set([ERR_CODE_TUNNEL_BAD_GATEWAY, ERR_CODE_TUNNEL_TIMEOUT, ERR_CODE_TUNNEL_TRANSIENT, ERR_CODE_TUNNEL_UNREACHABLE, ERR_CODE_TUNNEL_RELAY_FAILED, ERR_CODE_PEER_TOKEN_MISMATCH]);
export interface UploadAttachmentOptions { signal?: AbortSignal; onProgress?: (pct: number) => void; chunkThresholdBytes?: number; skipDedup?: boolean; timeoutMs?: number; maxAttempts?: number; retryBaseDelayMs?: number; forceChunked?: boolean; }
export type UploadAttachmentResult = { media: MessageMedia; workspacePath?: string; deduplicated?: boolean; };
export function mediaThumbUrl(rawUrl: string, size = 480): string { if (!rawUrl || !rawUrl.startsWith('/api/media/')) return rawUrl; const sep = rawUrl.includes('?') ? '&' : '?'; return `${rawUrl}${sep}thumb=${size}`; }
export async function fetchMediaText(mediaUrl: string, signal?: AbortSignal): Promise<{ text: string; size: number; mimeType: string; }> {
  const clean = (mediaUrl || '').trim();
  if (!clean.startsWith('/api/media/')) {
    throw new APIError('invalid media url', 400);
  }
  await waitForSilentReconnectIfNeeded();
  const reqInit: RequestInit = { method: 'GET', headers: DEFAULT_GET_HEADERS as Record<string, string>, credentials: 'same-origin', signal };
  let res: Response;
  try {
    res = await fetch(clean, reqInit);
  } catch (err) {
    reportApiFailure('GET', clean, undefined, err);
    throw err;
  }
  if (res.status === 401 && isLoopbackWindowOrigin()) {
    if (await refreshLoopbackSessionCookie()) {
      res = await fetch(clean, reqInit);
    }
  }
  if (res.status === 401) {
    unauthorizedHandler?.();
    throw new APIError('unauthorized', 401);
  }
  if (!res.ok) {
    let data: unknown = undefined;
    try { data = await res.json(); } catch { data = undefined; }
    const apiErr = buildAPIError(res.status, data);
    reportApiFailure('GET', clean, res.status, undefined, apiErr.message);
    throw apiErr;
  }
  const buf = await res.arrayBuffer();
  const text = new TextDecoder('utf-8', { fatal: false }).decode(buf);
  const mimeType = res.headers.get('Content-Type') || 'text/plain; charset=utf-8';
  return { text, size: buf.byteLength, mimeType };
}
export function isRetryableUploadError(err: unknown): boolean {
  if (isAbortError(err)) return false;
  if (err instanceof APIError) {
    if (err.code && RETRYABLE_UPLOAD_CODES.has(err.code)) return true;
    if (err.status === 0 || err.status === 408 || err.status === 429) return true;
    if (err.status >= 500 && err.status < 600) return true;
    return false;
  }
  return err instanceof Error;
}
export function isRetryableTunnelError(err: unknown): boolean {
  if (isAbortError(err)) return false;
  if (err instanceof APIError) {
    if (err.code === ERR_CODE_WARM_ROUTE_AMBIGUOUS || err.code === ERR_CODE_AUTH_REVOKED) return false;
    if (err.code && RETRYABLE_TUNNEL_CODES.has(err.code)) return true;
    return err.status === 502 || err.status === 504;
  }
  return err instanceof Error;
}
function uploadBackoffMs(attempt: number, baseDelayMs: number): number {
  const base = Math.max(0, baseDelayMs);
  if (base === 0) return 0;
  const exp = Math.min(UPLOAD_RETRY_MAX_DELAY_MS, base * Math.pow(2, attempt));
  const jitter = Math.round(exp * (0.15 * Math.random()));
  return exp + jitter;
}
function sleepWithSignal(ms: number, signal?: AbortSignal): Promise<void> {
  if (signal?.aborted) return Promise.reject(new DOMException('Upload aborted', 'AbortError'));
  if (ms <= 0) return Promise.resolve();
  return new Promise((resolve, reject) => {
    const onAbort = () => { clearTimeout(timer); reject(new DOMException('Upload aborted', 'AbortError')); };
    const timer = setTimeout(() => { signal?.removeEventListener('abort', onAbort); resolve(); }, ms);
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}
export function createAttemptSignal(outerSignal: AbortSignal | undefined, timeoutMs: number): { signal: AbortSignal; timedOut: () => boolean; cleanup: () => void; } {
  const ctrl = new AbortController();
  let didTimeout = false;
  const onOuterAbort = () => { ctrl.abort(outerSignal?.reason); };
  if (outerSignal) {
    if (outerSignal.aborted) { ctrl.abort(outerSignal.reason); }
    else { outerSignal.addEventListener('abort', onOuterAbort, { once: true }); }
  }
  const timer = timeoutMs > 0 ? setTimeout(() => { didTimeout = true; ctrl.abort(new DOMException('Upload timed out', 'TimeoutError')); }, timeoutMs) : null;
  return {
    signal: ctrl.signal,
    timedOut: () => didTimeout,
    cleanup: () => { if (timer !== null) clearTimeout(timer); outerSignal?.removeEventListener('abort', onOuterAbort); },
  };
}
export async function handleUpload401Response(res: Response): Promise<never> {
  let data: unknown = undefined;
  try { data = await res.json(); } catch { data = undefined; }
  const apiErr = buildAPIError(401, data, res.headers);
  if (isPeerTokenMismatchError(apiErr) || apiErr.code === ERR_CODE_TUNNEL_TRANSIENT) {
    await runSilentReconnectOnce();
    throw apiErr;
  }
  unauthorizedHandler?.();
  throw apiErr;
}
export async function fetchWithLoopbackAuthRetry(path: string, makeInit: () => RequestInit): Promise<Response> {
  await waitForSilentReconnectIfNeeded();
  let res = await fetch(path, makeInit());
  if (res.status === 401 && isLoopbackWindowOrigin()) {
    if (await refreshLoopbackSessionCookie()) {
      res = await fetch(path, makeInit());
    }
  }
  return res;
}
async function computeFileSHA256Hex(file: File): Promise<string | null> { try { const subtle = typeof globalThis !== 'undefined' ? globalThis.crypto?.subtle : undefined; if (!subtle || typeof file.arrayBuffer !== 'function') return null; const buf = await file.arrayBuffer(); const digest = await subtle.digest('SHA-256', buf); const arr = new Uint8Array(digest); let out = ''; for (let i = 0; i < arr.length; i++) { out += arr[i].toString(16).padStart(2, '0'); } return out; } catch { return null; } }
export async function deleteStagedAttachment(botId: string, attachmentId: string): Promise<void> { if (!botId || !attachmentId) return; try { await fetchWithLoopbackAuthRetry(`/api/bots/${encodeURIComponent(botId)}/attachments/${encodeURIComponent(attachmentId)}`, () => ({ method: 'DELETE', headers: { 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web' } })); } catch {} }
async function tryCheckAttachmentHash(botId: string, file: File, sha256Hex: string | null, signal?: AbortSignal): Promise<UploadAttachmentResult | null> {
  if (!sha256Hex) return null;
  const attempt = createAttemptSignal(signal, 15_000);
  try {
    const chkRes = await fetchWithLoopbackAuthRetry(`/api/bots/${encodeURIComponent(botId)}/attachments/check`, () => ({ method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web' }, body: JSON.stringify({ sha256: sha256Hex, filename: file.name || 'file', size: file.size }), signal: attempt.signal }));
    if (!chkRes.ok) return null;
    const chkData = (await chkRes.json().catch(() => null)) as { hit?: boolean; attachment?: UploadAttachmentResult; } | null;
    if (chkData?.hit && chkData.attachment?.media?.id) return chkData.attachment;
    return null;
  } catch (err) {
    if (signal?.aborted) throw err;
    return null;
  } finally {
    attempt.cleanup();
  }
}
async function runWithUploadRetry<T>(
  opts: UploadAttachmentOptions | undefined,
  fn: (attemptIndex: number) => Promise<T>,
  onBeforeRetry?: (attemptIndex: number, err: unknown) => Promise<T | null>
): Promise<T> {
  const maxAttempts = Math.max(1, opts?.maxAttempts ?? UPLOAD_DEFAULT_MAX_ATTEMPTS);
  const baseDelayMs = opts?.retryBaseDelayMs ?? UPLOAD_RETRY_BASE_DELAY_MS;
  let lastErr: unknown;
  for (let attempt = 0; attempt < maxAttempts; attempt += 1) {
    if (opts?.signal?.aborted) throw new DOMException('Upload aborted', 'AbortError');
    try {
      return await fn(attempt);
    } catch (err) {
      lastErr = err;
      if (attempt + 1 >= maxAttempts || !isRetryableUploadError(err)) throw err;
      if (onBeforeRetry) {
        const recovered = await onBeforeRetry(attempt, err);
        if (recovered !== null) return recovered;
      }
      await sleepWithSignal(uploadBackoffMs(attempt, baseDelayMs), opts?.signal);
    }
  }
  throw lastErr;
}
async function uploadBotAttachmentChunked(
  botId: string, file: File, sha256Hex: string | null, opts: UploadAttachmentOptions
): Promise<UploadAttachmentResult> {
  const base = `/api/bots/${encodeURIComponent(botId)}/attachments/uploads`;
  const chunkTimeoutMs = opts.timeoutMs ?? UPLOAD_CHUNK_TIMEOUT_MS;
  const metaTimeoutMs = Math.max(UPLOAD_META_TIMEOUT_MS, Math.min(chunkTimeoutMs, 60_000));
  const maxAttempts = Math.max(1, opts.maxAttempts ?? UPLOAD_DEFAULT_MAX_ATTEMPTS);
  const baseDelayMs = opts.retryBaseDelayMs ?? UPLOAD_RETRY_BASE_DELAY_MS;
  let sessionRestarts = 0;
  for (;;) {
    const initData = await runWithUploadRetry(opts, async () => {
      const attemptSig = createAttemptSignal(opts.signal, metaTimeoutMs);
      try {
        const initRes = await fetchWithLoopbackAuthRetry(base, () => ({ method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web' }, body: JSON.stringify({ filename: file.name || 'file', size: file.size, sha256: sha256Hex || undefined }), signal: attemptSig.signal }));
        if (initRes.status === 401) await handleUpload401Response(initRes);
        const parsed = (await initRes.json().catch(() => ({}))) as { uploadId?: string; chunkSize?: number; error?: string; code?: string; };
        if (!initRes.ok || !parsed.uploadId) throw buildAPIError(initRes.status, parsed, initRes.headers);
        return parsed as { uploadId: string; chunkSize?: number; };
      } catch (err) {
        if (attemptSig.timedOut()) throw new APIError('upload timed out', 408, 'upload_timeout');
        throw err;
      } finally {
        attemptSig.cleanup();
      }
    });
    const uploadId = initData.uploadId;
    const chunkSize = Math.max(256 * 1024, initData.chunkSize || DEFAULT_UPLOAD_CHUNK_BYTES);
    let offset = 0;
    let restartSession = false;
    const abortRemote = () => { void fetchWithLoopbackAuthRetry(`${base}/${encodeURIComponent(uploadId)}`, () => ({ method: 'DELETE', headers: { 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web' } })).catch(() => {}); };
    try {
      while (offset < file.size) {
        if (opts.signal?.aborted) { abortRemote(); throw new DOMException('Upload aborted', 'AbortError'); }
        const end = Math.min(file.size, offset + chunkSize);
        const slice = file.slice(offset, end);
        let chunkCommitted = false;
        let lastChunkErr: unknown;
        for (let attempt = 0; attempt < maxAttempts; attempt += 1) {
          if (opts.signal?.aborted) { abortRemote(); throw new DOMException('Upload aborted', 'AbortError'); }
          const attemptSig = createAttemptSignal(opts.signal, chunkTimeoutMs);
          try {
            const putRes = await fetchWithLoopbackAuthRetry(`${base}/${encodeURIComponent(uploadId)}?offset=${offset}`, () => ({ method: 'PUT', headers: { 'Content-Type': 'application/octet-stream', 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web' }, body: slice, signal: attemptSig.signal }));
            if (putRes.status === 401) await handleUpload401Response(putRes);
            if (putRes.status === 409) {
              const errData = (await putRes.json().catch(() => undefined)) as { receivedBytes?: unknown; error?: string; code?: string; } | undefined;
              const serverOff = errData && typeof errData.receivedBytes === 'number' ? errData.receivedBytes : NaN;
              if (Number.isFinite(serverOff) && serverOff >= 0 && serverOff <= file.size && serverOff !== offset) {
                offset = serverOff;
                opts.onProgress?.(Math.min(99, Math.round((offset / file.size) * 100)));
                chunkCommitted = true;
                break;
              }
              throw buildAPIError(putRes.status, errData);
            }
            if (putRes.status === 404 && sessionRestarts < 1) {
              sessionRestarts += 1;
              restartSession = true;
              break;
            }
            if (!putRes.ok) {
              const errData = await putRes.json().catch(() => undefined);
              throw buildAPIError(putRes.status, errData);
            }
            const putData = (await putRes.json().catch(() => null)) as { receivedBytes?: unknown; } | null;
            offset = typeof putData?.receivedBytes === 'number' && putData.receivedBytes >= end && putData.receivedBytes <= file.size ? putData.receivedBytes : end;
            opts.onProgress?.(Math.min(99, Math.round((offset / file.size) * 100)));
            chunkCommitted = true;
            break;
          } catch (err) {
            const normalized = attemptSig.timedOut() ? new APIError('upload timed out', 408, 'upload_timeout') : err;
            lastChunkErr = normalized;
            if (attempt + 1 >= maxAttempts || !isRetryableUploadError(normalized)) throw normalized;
            await sleepWithSignal(uploadBackoffMs(attempt, baseDelayMs), opts.signal);
          } finally {
            attemptSig.cleanup();
          }
        }
        if (restartSession) break;
        if (!chunkCommitted) throw lastChunkErr;
      }
      if (restartSession) continue;
      const compRes = await runWithUploadRetry(
        opts,
        async () => {
          const attemptSig = createAttemptSignal(opts.signal, Math.max(UPLOAD_SINGLE_TIMEOUT_MS, chunkTimeoutMs));
          try {
            const res = await fetchWithLoopbackAuthRetry(`${base}/${encodeURIComponent(uploadId)}/complete`, () => ({ method: 'POST', headers: { 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web' }, signal: attemptSig.signal }));
            if (res.status === 401) await handleUpload401Response(res);
            const compData = await res.json().catch(() => undefined);
            if (!res.ok) throw buildAPIError(res.status, compData, res.headers);
            return (compData ?? {}) as UploadAttachmentResult;
          } catch (err) {
            if (attemptSig.timedOut()) throw new APIError('upload timed out', 408, 'upload_timeout');
            throw err;
          } finally {
            attemptSig.cleanup();
          }
        },
        async () => tryCheckAttachmentHash(botId, file, sha256Hex, opts.signal)
      );
      opts.onProgress?.(100);
      return compRes;
    } catch (err) {
      if (opts.signal?.aborted) { abortRemote(); }
      else if (sha256Hex && isRetryableUploadError(err)) {
        const hit = await tryCheckAttachmentHash(botId, file, sha256Hex, opts.signal).catch(() => null);
        if (hit) { opts.onProgress?.(100); return hit; }
      }
      throw err;
    }
  }
}
function uploadBotAttachmentXHRRequest(
  botId: string, file: File, opts: UploadAttachmentOptions
): Promise<{ unauthorized: true; error: APIError; } | { unauthorized: false; result: UploadAttachmentResult; }> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest(); const form = new FormData(); form.append('file', file); const onAbort = () => { try { xhr.abort(); } catch {} }; if (opts.signal) { if (opts.signal.aborted) { reject(new DOMException('Upload aborted', 'AbortError')); return; } opts.signal.addEventListener('abort', onAbort, { once: true }); } xhr.open('POST', `/api/bots/${encodeURIComponent(botId)}/attachments`, true); xhr.timeout = opts.timeoutMs ?? UPLOAD_SINGLE_TIMEOUT_MS; xhr.setRequestHeader('X-Pebble-Protocol', String(CLIENT_PROTOCOL)); xhr.setRequestHeader('X-Pebble-Client', 'web'); xhr.upload.onprogress = (ev) => { if (ev.lengthComputable && ev.total > 0) { opts.onProgress?.(Math.min(99, Math.round((ev.loaded / ev.total) * 100))); } };
    xhr.onload = () => {
      opts.signal?.removeEventListener('abort', onAbort);
      let data: unknown = undefined; try { data = JSON.parse(xhr.responseText); } catch { data = undefined; }
      const xhrHeaders: Record<string, string> = {};
      if (typeof xhr.getResponseHeader === 'function') {
        const ec = xhr.getResponseHeader(HEADER_PEBBLE_ERROR_CODE);
        const pid = xhr.getResponseHeader(HEADER_PEBBLE_PEER_ID);
        if (ec) xhrHeaders[HEADER_PEBBLE_ERROR_CODE] = ec;
        if (pid) xhrHeaders[HEADER_PEBBLE_PEER_ID] = pid;
      }
      if (xhr.status === 401) { resolve({ unauthorized: true, error: buildAPIError(401, data, xhrHeaders) }); return; }
      if (xhr.status < 200 || xhr.status >= 300) { reject(buildAPIError(xhr.status, data, xhrHeaders)); return; }
      opts.onProgress?.(100); resolve({ unauthorized: false, result: (data ?? {}) as UploadAttachmentResult });
    }; xhr.ontimeout = () => { opts.signal?.removeEventListener('abort', onAbort); reject(new APIError('upload timed out', 408, 'upload_timeout')); }; xhr.onerror = () => { opts.signal?.removeEventListener('abort', onAbort); reject(new APIError('network error', 0, 'upload_interrupted')); }; xhr.onabort = () => { opts.signal?.removeEventListener('abort', onAbort); reject(new DOMException('Upload aborted', 'AbortError')); }; xhr.send(form);
  });
}
async function uploadBotAttachmentXHR(
  botId: string, file: File, opts: UploadAttachmentOptions
): Promise<UploadAttachmentResult> {
  await waitForSilentReconnectIfNeeded();
  let res = await uploadBotAttachmentXHRRequest(botId, file, opts);
  if (res.unauthorized && isLoopbackWindowOrigin()) {
    if (await refreshLoopbackSessionCookie()) {
      res = await uploadBotAttachmentXHRRequest(botId, file, opts);
    }
  }
  if (res.unauthorized) {
    if (isPeerTokenMismatchError(res.error) || res.error.code === ERR_CODE_TUNNEL_TRANSIENT) {
      await runSilentReconnectOnce();
      throw res.error;
    }
    unauthorizedHandler?.();
    throw res.error;
  }
  return res.result;
}
async function uploadBotAttachmentFetch(
  botId: string, file: File, opts?: UploadAttachmentOptions
): Promise<UploadAttachmentResult> {
  const attemptSig = createAttemptSignal(opts?.signal, opts?.timeoutMs ?? UPLOAD_SINGLE_TIMEOUT_MS);
  try {
    const res = await fetchWithLoopbackAuthRetry(`/api/bots/${encodeURIComponent(botId)}/attachments`, () => {
      const form = new FormData();
      form.append('file', file);
      return { method: 'POST', headers: { 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web' }, body: form, signal: attemptSig.signal };
    });
    if (res.status === 401) await handleUpload401Response(res);
    let data: unknown = undefined; try { data = await res.json(); } catch { data = undefined; }
    if (!res.ok) throw buildAPIError(res.status, data, res.headers);
    opts?.onProgress?.(100);
    return (data ?? {}) as UploadAttachmentResult;
  } catch (err) {
    if (attemptSig.timedOut()) throw new APIError('upload timed out', 408, 'upload_timeout');
    throw err;
  } finally {
    attemptSig.cleanup();
  }
}
export async function uploadBotAttachment(
  botId: string, file: File, opts?: UploadAttachmentOptions
): Promise<UploadAttachmentResult> {
  const path = `/api/bots/${encodeURIComponent(botId)}/attachments`;
  const hasOpts = Boolean(opts);
  const useBrowserExtras = hasOpts && typeof XMLHttpRequest !== 'undefined';
  const effectiveOpts: UploadAttachmentOptions = opts ?? {};
  let sha256Hex: string | null = null;
  if ((useBrowserExtras || opts?.forceChunked) && !opts?.skipDedup && file.size > 0) {
    sha256Hex = await computeFileSHA256Hex(file);
    if (opts?.signal?.aborted) throw new DOMException('Upload aborted', 'AbortError');
    const hit = await tryCheckAttachmentHash(botId, file, sha256Hex, opts?.signal);
    if (hit) { opts?.onProgress?.(100); return hit; }
  }
  const chunkThreshold = opts?.chunkThresholdBytes ?? CHUNKED_UPLOAD_THRESHOLD_BYTES;
  try {
    if (opts?.forceChunked || (useBrowserExtras && file.size > chunkThreshold)) {
      return await uploadBotAttachmentChunked(botId, file, sha256Hex, effectiveOpts);
    }
    const maxAttempts = Math.max(1, effectiveOpts.maxAttempts ?? UPLOAD_DEFAULT_MAX_ATTEMPTS);
    const baseDelayMs = effectiveOpts.retryBaseDelayMs ?? UPLOAD_RETRY_BASE_DELAY_MS;
    let lastErr: unknown;
    for (let attempt = 0; attempt < maxAttempts; attempt += 1) {
      if (effectiveOpts.signal?.aborted) throw new DOMException('Upload aborted', 'AbortError');
      try {
        return useBrowserExtras ? await uploadBotAttachmentXHR(botId, file, effectiveOpts) : await uploadBotAttachmentFetch(botId, file, effectiveOpts);
      } catch (err) {
        lastErr = err;
        if (attempt + 1 >= maxAttempts || !isRetryableUploadError(err)) throw err;
        if (!sha256Hex && !effectiveOpts.skipDedup && file.size > 0) {
          sha256Hex = await computeFileSHA256Hex(file);
        }
        const hit = await tryCheckAttachmentHash(botId, file, sha256Hex, effectiveOpts.signal);
        if (hit) { effectiveOpts.onProgress?.(100); return hit; }
        await sleepWithSignal(uploadBackoffMs(attempt, baseDelayMs), effectiveOpts.signal);
        if (file.size > CHUNK_FALLBACK_MIN_BYTES && typeof file.slice === 'function') {
          return await uploadBotAttachmentChunked(botId, file, sha256Hex, effectiveOpts);
        }
      }
    }
    throw lastErr;
  } catch (err) {
    if (!isAbortError(err)) {
      const status = err instanceof APIError ? err.status : undefined;
      reportApiFailure('POST', path, status, err instanceof APIError ? undefined : err, err instanceof APIError ? err.message : undefined);
    }
    throw err;
  }
}
export function withPeerQuery(path: string, peerId?: string): string {
  const clean = (peerId || '').trim();
  if (!clean) return path;
  const sep = path.includes('?') ? '&' : '?';
  return `${path}${sep}peerId=${encodeURIComponent(clean)}`;
}
export async function fetchHostSettings(peerId?: string): Promise<HostSettingsData> {
  return api<HostSettingsData>(withPeerQuery('/api/host/settings', peerId));
}
export async function patchHostSettings(patch: HostSettingsPatch, peerId?: string): Promise<HostSettingsData> {
  return api<HostSettingsData>(withPeerQuery('/api/host/settings', peerId), { method: 'PATCH', body: patch });
}
export async function fetchTailcat(peerId?: string, opts?: { reveal?: boolean }): Promise<TailcatStatus> {
  const base = opts?.reveal ? '/api/tailcat?reveal=1' : '/api/tailcat';
  return api<TailcatStatus>(withPeerQuery(base, peerId));
}
export async function saveTailcat(body: Record<string, unknown>, peerId?: string): Promise<TailcatStatus> {
  return api<TailcatStatus>(withPeerQuery('/api/tailcat', peerId), { method: 'POST', body });
}
export function tailcatQrUrl(peerId?: string): string {
  return withPeerQuery('/api/tailcat/qr', peerId);
}
export async function fetchTailscale(peerId?: string): Promise<TailscaleStatus> {
  return api<TailscaleStatus>(withPeerQuery('/api/tailscale', peerId));
}
export async function saveTailscale(body: Record<string, unknown>, peerId?: string): Promise<TailscaleStatus> {
  return api<TailscaleStatus>(withPeerQuery('/api/tailscale', peerId), { method: 'POST', body });
}
export function tailscaleQrUrl(peerId?: string): string {
  return withPeerQuery('/api/tailscale/qr', peerId);
}
export async function fetchUpdateStatus(peerId?: string): Promise<UpdateStatus> { return api<UpdateStatus>(withPeerQuery('/api/update', peerId)); }
export async function checkUpdate(peerId?: string): Promise<UpdateStatus> { return api<UpdateStatus>(withPeerQuery('/api/update/check', peerId), { method: 'POST', body: {} }); }
export const checkForUpdates = checkUpdate;
export async function saveUpdateConfig(patch: { autoCheck?: boolean; autoApply?: boolean; autoFollowPeers?: boolean; interval?: string; channel?: string; proxy?: string; }, peerId?: string): Promise<UpdateStatus> { return api<UpdateStatus>(withPeerQuery('/api/update/config', peerId), { method: 'PATCH', body: patch }); }
export async function applyUpdate(opts: { version?: string; channel?: string; proxy?: string; mode?: 'graceful' | 'immediate'; drainTimeoutSec?: number; fromPeer?: string; } = {}, peerId?: string): Promise<UpdateStatus> { return api<UpdateStatus>(withPeerQuery('/api/update/apply', peerId), { method: 'POST', body: opts }); }
export async function cancelUpdate(peerId?: string): Promise<UpdateStatus> { return api<UpdateStatus>(withPeerQuery('/api/update/cancel', peerId), { method: 'POST', body: {} }); }
export async function restartUpdateNow(peerId?: string): Promise<UpdateStatus> { return api<UpdateStatus>(withPeerQuery('/api/update/restart-now', peerId), { method: 'POST', body: {} }); }
export async function fetchNodes(): Promise<NodeInfo[]> { const data = await api<{ nodes?: NodeInfo[]; }>('/api/nodes'); return data.nodes || []; }
export async function patchNodePriority(nodeId: string, patch: { priorityTier?: PriorityTier | string; priorityWeight?: number; permissions?: string[]; maxPermissionMode?: string; }): Promise<NodeInfo> { return api<NodeInfo>(`/api/nodes/${encodeURIComponent(nodeId)}`, { method: 'PATCH', body: patch }); }
export async function updateLocalNodeSettings(patch: { priorityTier?: PriorityTier | string; priorityWeight?: number; permissions?: string[]; maxPermissionMode?: string; }): Promise<SettingsData> { return api<SettingsData>('/api/settings', { method: 'PUT', body: { node: patch } }); }
export async function fetchIntranetServices(force = false, peerId?: string): Promise<IntranetServicesResponse> { return api<IntranetServicesResponse>(withPeerQuery(`/api/intranet/services${force ? '?force=1' : ''}`, peerId)); }
export async function fetchIntranetForwards(peerId?: string): Promise<IntranetForwardView[]> { const res = await fetchIntranetServices(false, peerId); return res.forwards || []; }
export async function fetchBotTasks(botId: string, opts: { kind?: string; status?: string; limit?: number; } = {}): Promise<BotTask[]> { const qs = new URLSearchParams(); if (opts.kind) qs.set('kind', opts.kind); if (opts.status) qs.set('status', opts.status); if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit)); const q = qs.toString(); const data = await api<{ tasks?: BotTask[]; }>(`/api/bots/${encodeURIComponent(botId)}/tasks${q ? `?${q}` : ''}`); return data.tasks || []; }
export async function spawnBotTask(botId: string, req: SpawnTaskRequest): Promise<BotTask> { return api<BotTask>(`/api/bots/${encodeURIComponent(botId)}/tasks`, { method: 'POST', body: req }); }
export interface SendBotMessageRequest {
  message: string;
  source?: string;
  async?: boolean;
  mediaIds?: string[];
  mode?: 'steer' | 'queue';
  replyTo?: MessageReplyTo | null;
  clientMsgId?: string;
}
export interface SendBotMessageResponse {
  async?: boolean;
  accepted?: boolean;
  text?: string;
  notice?: LocalizedNotice;
  messageId?: string;
  clientMsgId?: string;
  appliedMode?: string;
  queueItemId?: number;
  deduplicated?: boolean;
}
export function generateClientMsgId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `cmsg_${crypto.randomUUID().toLowerCase()}`;
  }
  return `cmsg_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 10)}`;
}
export async function sendBotMessage(
  botId: string,
  req: SendBotMessageRequest,
  opts: { timeoutMs?: number; signal?: AbortSignal; retryDelayMs?: number } = {},
): Promise<SendBotMessageResponse> {
  const effectiveClientMsgId = req.clientMsgId?.trim() || generateClientMsgId();
  const body: Record<string, unknown> = {
    message: req.message,
    source: req.source ?? 'web',
    async: req.async ?? true,
    clientMsgId: effectiveClientMsgId,
  };
  if (req.mediaIds && req.mediaIds.length > 0) body.mediaIds = req.mediaIds;
  if (req.mode) body.mode = req.mode;
  if (req.replyTo && req.replyTo.messageId) body.replyTo = req.replyTo;
  const timeoutMs = opts.timeoutMs ?? SEND_MESSAGE_TIMEOUT_MS;
  const attempt = createAttemptSignal(opts.signal, timeoutMs);
  try {
    return await api<SendBotMessageResponse>(`/api/bots/${encodeURIComponent(botId)}/message`, {
      method: 'POST',
      body,
      idempotencyKey: effectiveClientMsgId,
      retryDelayMs: opts.retryDelayMs,
      signal: attempt.signal,
    });
  } catch (err) {
    if (attempt.timedOut()) {
      throw new APIError('Request timed out', 408, 'send_timeout');
    }
    throw err;
  } finally {
    attempt.cleanup();
  }
}
export interface ForwardBotMessageRequest {
  targetBotId: string;
  note?: string;
  mediaIds?: string[];
  source?: string;
  async?: boolean;
  mode?: 'steer' | 'queue';
  clientMsgId?: string;
}
export interface ForwardBotMessageResponse {
  ok?: boolean;
  async?: boolean;
  accepted?: boolean;
  targetBotId?: string;
  messageId?: string;
  clientMsgId?: string;
  appliedMode?: string;
  queueItemId?: number;
  mediaCount?: number;
  deduplicated?: boolean;
  forwardedFrom?: import('../types').MessageForwardedFrom;
}
 export async function deleteBotQueueItem(botId: string, itemId: number): Promise<void> { await api(`/api/bots/${encodeURIComponent(botId)}/queue/${itemId}`, { method: 'DELETE' }); } export async function updateBotQueueItem(botId: string, itemId: number, text: string): Promise<void> { await api(`/api/bots/${encodeURIComponent(botId)}/queue/${itemId}`, { method: 'PATCH', body: { text } }); }
export async function steerBotQueueItem(botId: string, itemId: number): Promise<{ appliedMode?: string; queueItemId?: number; messageId?: string; }> { return api(`/api/bots/${encodeURIComponent(botId)}/queue/${itemId}/steer`, { method: 'POST' }); } export async function resumeBotQueue(botId: string): Promise<void> { await api(`/api/bots/${encodeURIComponent(botId)}/queue/resume`, { method: 'POST' }); } export async function fetchBotRipples(botId: string, opts: { status?: string; limit?: number; } = {}): Promise<Ripple[]> { const qs = new URLSearchParams(); if (opts.status) qs.set('status', opts.status); if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit)); const q = qs.toString(); const data = await api<{ ripples?: Ripple[]; }>(`/api/bots/${encodeURIComponent(botId)}/ripples${q ? `?${q}` : ''}`); return data.ripples || []; } export async function createRipple(botId: string, req: { title?: string; goal: string; maxTurns?: number; workdir?: string; targetBranch?: string; setupCmd?: string; }): Promise<Ripple> { return api<Ripple>(`/api/bots/${encodeURIComponent(botId)}/ripples`, { method: 'POST', body: req }); } export async function updateRipple(rippleId: string, patch: { title?: string; goal?: string; status?: string; summary?: string; cleanupWorktrees?: boolean; }): Promise<Ripple> { return api<Ripple>(`/api/ripples/${encodeURIComponent(rippleId)}`, { method: 'PATCH', body: patch }); } export async function switchRippleMemberModel(rippleId: string, alias: string, req: { harness?: string; model?: string; reason?: string; resume?: boolean; }): Promise<BotTask> { return api<BotTask>(`/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/model`, { method: 'POST', body: req }); } export async function retireRippleMember(rippleId: string, alias: string, force = false): Promise<BotTask> { return api<BotTask>(`/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/retire`, { method: 'POST', body: { force: Boolean(force) } }); } export async function listTerminalTargets(): Promise<TerminalTarget[]> { const res = await api<{ targets?: TerminalTarget[]; }>('/api/terminals/targets'); return res.targets || []; } export async function listBotTerminals(botId: string): Promise<TerminalSession[]> { const res = await api<{ terminals?: TerminalSession[]; }>(`/api/bots/${encodeURIComponent(botId)}/terminals`); return res.terminals || []; } export async function createBotTerminal(botId: string, req: { taskId?: string; title?: string; target?: string; cwd?: string; cols?: number; rows?: number; command?: string; } = {}): Promise<TerminalSession> { const res = await api<{ terminal: TerminalSession; }>(`/api/bots/${encodeURIComponent(botId)}/terminals`, { method: 'POST', body: req }); return res.terminal; }
export async function runBotTerminalCommand(botId: string, req: { command: string; terminalId?: string; taskId?: string; target?: string; cols?: number; rows?: number; }): Promise<TerminalSession> { const res = await api<{ terminal: TerminalSession; }>(`/api/bots/${encodeURIComponent(botId)}/terminals/run`, { method: 'POST', body: req }); return res.terminal; } export async function deleteTerminal(termId: string): Promise<void> { await api(`/api/terminals/${encodeURIComponent(termId)}`, { method: 'DELETE' }); } export async function fetchRoutinePreflight(botId: string, routineId: string): Promise<import('../types').RuntimePreflightResult> { return api<import('../types').RuntimePreflightResult>(`/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(routineId)}/preflight`); }
export async function fetchLocalEmbedStatus(peerId?: string): Promise<LocalEmbedStatus> { return api<LocalEmbedStatus>(withPeerQuery('/api/memory/local-embed', peerId)); }
export async function installLocalEmbed(body: { modelId: string; mirrorUrl?: string; activate?: boolean; }, peerId?: string): Promise<LocalEmbedStatus> {
  const payload: { modelId: string; mirrorUrl?: string; activate: boolean; } = { modelId: body.modelId, activate: body.activate ?? true };
  if (body.mirrorUrl?.trim()) payload.mirrorUrl = body.mirrorUrl.trim();
  return api<LocalEmbedStatus>(withPeerQuery('/api/memory/local-embed/install', peerId), { method: 'POST', body: payload });
}
export async function cancelLocalEmbed(peerId?: string): Promise<{ ok?: boolean; cancelled?: boolean; status: LocalEmbedStatus; }> {
  return api<{ ok?: boolean; cancelled?: boolean; status: LocalEmbedStatus; }>(withPeerQuery('/api/memory/local-embed/cancel', peerId), { method: 'POST', body: {} });
}
export async function uninstallLocalEmbed(body: { modelId?: string; removeRuntime?: boolean; }, peerId?: string): Promise<LocalEmbedStatus> {
  return api<LocalEmbedStatus>(withPeerQuery('/api/memory/local-embed/uninstall', peerId), { method: 'POST', body });
}
export async function stopLocalEmbed(peerId?: string): Promise<{ ok?: boolean; stopped?: boolean; status: LocalEmbedStatus; }> {
  return api<{ ok?: boolean; stopped?: boolean; status: LocalEmbedStatus; }>(withPeerQuery('/api/memory/local-embed/stop', peerId), { method: 'POST', body: {} });
}
export async function fetchLocalASRStatus(peerId?: string): Promise<import('../types').LocalASRStatus> {
  return api<import('../types').LocalASRStatus>(withPeerQuery('/api/voice/local-asr', peerId));
}
export async function installLocalASR(body: { modelId: string; mirrorUrl?: string; activate?: boolean; }, peerId?: string): Promise<import('../types').LocalASRStatus> {
  const payload: { modelId: string; mirrorUrl?: string; activate: boolean; } = { modelId: body.modelId, activate: body.activate ?? true };
  if (body.mirrorUrl?.trim()) payload.mirrorUrl = body.mirrorUrl.trim();
  return api<import('../types').LocalASRStatus>(withPeerQuery('/api/voice/local-asr/install', peerId), { method: 'POST', body: payload });
}
export async function cancelLocalASR(peerId?: string): Promise<{ ok?: boolean; cancelled?: boolean; status: import('../types').LocalASRStatus; }> {
  return api<{ ok?: boolean; cancelled?: boolean; status: import('../types').LocalASRStatus; }>(withPeerQuery('/api/voice/local-asr/cancel', peerId), { method: 'POST', body: {} });
}
export async function uninstallLocalASR(body: { modelId?: string; removeRuntime?: boolean; }, peerId?: string): Promise<import('../types').LocalASRStatus> {
  return api<import('../types').LocalASRStatus>(withPeerQuery('/api/voice/local-asr/uninstall', peerId), { method: 'POST', body });
}
export async function stopLocalASR(peerId?: string): Promise<{ ok?: boolean; stopped?: boolean; status: import('../types').LocalASRStatus; }> {
  return api<{ ok?: boolean; stopped?: boolean; status: import('../types').LocalASRStatus; }>(withPeerQuery('/api/voice/local-asr/stop', peerId), { method: 'POST', body: {} });
}
export async function fetchConfigSnapshots(limit = 20, peerId?: string): Promise<ConfigSnapshotStatus> {
  return api<ConfigSnapshotStatus>(withPeerQuery(`/api/config/snapshots?limit=${Math.max(1, limit)}`, peerId));
}
export async function createConfigSnapshot(note = '', peerId?: string): Promise<ConfigSnapshotCreateResp> {
  return api<ConfigSnapshotCreateResp>(withPeerQuery('/api/config/snapshots', peerId), { method: 'POST', body: { note } });
}
export async function diffConfigSnapshot(rev: string, peerId?: string): Promise<ConfigSnapshotDiff> {
  return api<ConfigSnapshotDiff>(withPeerQuery(`/api/config/snapshots/${encodeURIComponent(rev)}/diff`, peerId));
}
export async function rollbackConfigSnapshot(rev: string, opts: { dryRun?: boolean } = { dryRun: false }, peerId?: string): Promise<ConfigRollbackResult> {
  return api<ConfigRollbackResult>(withPeerQuery(`/api/config/snapshots/${encodeURIComponent(rev)}/rollback`, peerId), { method: 'POST', body: { dryRun: Boolean(opts.dryRun) } });
}
export async function fetchWorkloads(botId?: string): Promise<import('../types').WorkloadLease[]> { const qs = botId ? `?botId=${encodeURIComponent(botId)}` : ''; const d = await api<{ workloads?: import('../types').WorkloadLease[] }>(`/api/workloads${qs}`); return d.workloads || []; }
export async function listWakeups(opts: { targetKind?: 'bot' | 'task'; targetId?: string; status?: string; } = {}): Promise<import('../types').DeferredWakeup[]> { const qs = new URLSearchParams(); if (opts.targetKind) qs.set('targetKind', opts.targetKind); if (opts.targetId) qs.set('targetId', opts.targetId); if (opts.status) qs.set('status', opts.status); const q = qs.toString(); const data = await api<{ wakeups?: import('../types').DeferredWakeup[]; }>(`/api/wakeups${q ? `?${q}` : ''}`); return data.wakeups || []; }
export async function fireWakeupNow(id: string): Promise<{ wakeup: import('../types').DeferredWakeup; }> { return api<{ wakeup: import('../types').DeferredWakeup; }>(`/api/wakeups/${encodeURIComponent(id)}/fire`, { method: 'POST' }); }
export async function cancelWakeup(id: string): Promise<{ ok: boolean; id: string; }> { return api<{ ok: boolean; id: string; }>(`/api/wakeups/${encodeURIComponent(id)}`, { method: 'DELETE' }); }

export interface ContextReceipt {
  id: number;
  ownerKind: string;
  ownerId: string;
  botId: string;
  sessionId?: string;
  turn: number;
  harness: string;
  prefixHash?: string;
  warmCacheHit: number;
  coldReason?: string;
  receiptJson: string;
  createdAt: string;
}

export interface CompactionBlock {
  id: string;
  botId: string;
  sessionId: string;
  tier: number;
  topic: string;
  goal?: string;
  summary: string;
  confirmedDecisions?: string[];
  keyFiles?: string[];
  activeErrors?: string[];
  openTasks?: string[];
  fromMsgId?: string;
  toMsgId?: string;
  msgCount: number;
  tokenBefore: number;
  tokenAfter: number;
  childBlockIds?: string[];
  supersededBy?: string;
  createdAt: string;
}

export interface ContextStatusResponse {
  botId: string;
  sessionId: string;
  harness: string;
  compactionMode: string;
  contextTokens: number;
  estimatedGrowthTokens: number;
  contextWindowTokens: number;
  softThresholdTokens: number;
  hardThresholdTokens: number;
  gateState: string;
  activeBlocks: CompactionBlock[];
  lastReceipt?: ContextReceipt | null;
  queueHeld?: boolean;
}

export interface ExpandedMessageIndex {
  index: number;
  messageId: string;
  role: string;
  createdAt: string;
  startLine: number;
  endLine: number;
}

export interface ExpandCompactedBlockResponse {
  block: CompactionBlock;
  mode: string;
  filePath?: string;
  totalMessages: number;
  returnedMessages: number;
  lineIndex?: ExpandedMessageIndex[];
  messages?: ChatMessage[];
  truncated?: boolean;
}





export async function getTaskContextReceipt(taskId: string): Promise<ContextReceipt | null> {
  const res = await api<ContextReceipt | null>(`/api/tasks/${encodeURIComponent(taskId)}/context-receipt`);
  return res ?? null;
}

export async function clearBotComposerPrediction(
  botId: string,
): Promise<{ ok?: boolean; botId?: string; epoch?: number }> {
  return api<{ ok?: boolean; botId?: string; epoch?: number }>(
    `/api/bots/${encodeURIComponent(botId)}/composer-prediction/clear`,
    { method: 'POST' },
  );
}

export async function triggerBotComposerPrediction(
  botId: string,
  opts?: { sessionId?: string; signal?: AbortSignal },
): Promise<ComposerPredictionTriggerResponse> {
  const sid = (opts?.sessionId || '').trim();
  return api<ComposerPredictionTriggerResponse>(
    `/api/bots/${encodeURIComponent(botId)}/composer-prediction/trigger`,
    {
      method: 'POST',
      body: sid ? { sessionId: sid } : {},
      signal: opts?.signal,
    },
  );
}


