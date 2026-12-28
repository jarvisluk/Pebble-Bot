import type { ActiveDesktopTarget, AttachProjectRequest, BotStatus, BotTask, BotTaskEvent, BotUpdate, CacheProbeJob, CacheWindowsResponse, ChatMessage, CheckoutProjectRequest, ClusterJoinPreviewRequest, ClusterJoinPreviewResponse, ClusterJoinRequest, ClusterJoinResponse, ContextStatsSummary, CreateBotRequest, CreateProjectRequest, DesktopTarget, IntranetCreateSessionResponse, IntranetForwardView, IntranetServicesResponse, MentionCandidate, MeshStatus, MessageMedia, MessageReplyTo, NodeInfo, PendingApproval, PendingQuestion, PendingSecretRequest, PriorityTier, ProjectCheckoutResult, ProjectDiffResult, ProjectLogResponse, ProjectStatus, ProjectSummary, ProjectSyncResponse, Ripple, RipplePost, RoutineItem, ServerInfo, SettingsData, SlashCommandItem, SpawnTaskRequest, SyncProjectRequest, TakeoverRequest, TaskDiffResult, TaskLandResult, TaskRollbackResult, TerminalSession, TerminalTarget, HandbackTerminalResponse, UpdateProjectRequest, UpdateStatus, VoicePolishResult, VoiceTranscribeResult, WorkspaceFileContent, WorkspaceListResult } from '../types'; export const CLIENT_PROTOCOL = 2; const CONTROL_CHARS_RE = /[\u0000-\u001f\u007f]/; const HTTPS_PREFIX_RE = /^https:\/\//i; const UNLANDED_ERR_RE = /unlanded|force=true/i; const DEFAULT_GET_HEADERS: Readonly<Record<string, string>> = Object.freeze({ 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web', 'X-Pebble-App': 'pebble' }); const DEFAULT_JSON_HEADERS: Readonly<Record<string, string>> = Object.freeze({ 'X-Pebble-Protocol': String(CLIENT_PROTOCOL), 'X-Pebble-Client': 'web', 'X-Pebble-App': 'pebble', 'Content-Type': 'application/json' });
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
export const ERR_CODE_WARM_ROUTE_AMBIGUOUS = 'warm_route_ambiguous';
export const HEADER_PEBBLE_ERROR_CODE = 'X-Pebble-Error-Code';
export const HEADER_PEBBLE_PEER_ID = 'X-Pebble-Peer-Id';
export const HEADER_IDEMPOTENCY_KEY = 'Idempotency-Key';
export interface APIErrorDetails { conflicts?: string[]; files?: string[]; branch?: string; missingMediaIds?: string[]; peerId?: string; retryable?: boolean; payload?: unknown; }
export class APIError extends Error {
  status: number; code?: string; peerId?: string; retryable?: boolean; requiredCapability?: string; minProtocol?: number; conflicts?: string[]; files?: string[]; branch?: string; missingMediaIds?: string[]; payload?: unknown;
  constructor(message: string, status: number, code?: string, requiredCapability?: string, minProtocol?: number, details?: APIErrorDetails) {
    super(message);
    this.name = 'APIError';
    this.status = status;
    this.code = code;
    this.peerId = details?.peerId;
    this.retryable = details?.retryable;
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
  const peerId = readHeader(headers, HEADER_PEBBLE_PEER_ID) || (obj && typeof obj.peerId === 'string' && obj.peerId.trim() ? obj.peerId.trim() : undefined);
  const retryable = obj && typeof obj.retryable === 'boolean' ? obj.retryable : (code === ERR_CODE_PEER_TOKEN_MISMATCH || code === ERR_CODE_TUNNEL_TRANSIENT || code === 'tunnel_bad_gateway' || code === 'tunnel_timeout' ? true : (code === ERR_CODE_AUTH_REVOKED || code === ERR_CODE_WARM_ROUTE_AMBIGUOUS) ? false : undefined);
  const requiredCapability = obj && typeof obj.requiredCapability === 'string' ? obj.requiredCapability : undefined;
  const minProtocol = obj && typeof obj.minProtocol === 'number' ? obj.minProtocol : undefined;
  const conflicts = obj ? parseStringArray(obj.conflicts) : undefined;
  const files = obj ? parseStringArray(obj.files) : undefined;
  const branch = obj && typeof obj.branch === 'string' && obj.branch ? obj.branch : undefined;
  const missingMediaIds = obj ? parseStringArray(obj.missingMediaIds) : undefined;
  return new APIError(message, status, code, requiredCapability, minProtocol, { conflicts, files, branch, missingMediaIds, peerId, retryable, payload: data });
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
export function isAttachmentExpiredError(err: unknown): err is APIError { return (err instanceof APIError && (err.status === 410 || err.code === 'attachment_expired')); } export function isLandConflictError(err: unknown): err is APIError { return (err instanceof APIError && (err.code === 'land_conflict' || (err.status === 409 && Array.isArray(err.conflicts) && err.conflicts.length > 0))); } export function isWorktreeUnlandedError(err: unknown): boolean { if (err instanceof APIError && err.code === 'worktree_unlanded_changes') { return true; } return err instanceof Error && UNLANDED_ERR_RE.test(err.message); } export function isUnsupportedCapabilityError(err: unknown): boolean { return (err instanceof APIError && (err.status === 404 || err.status === 405 || err.status === 501 || err.code === 'capability_unsupported')); } let unauthorizedHandler: (() => void) | null = null; export function setUnauthorizedHandler(fn: (() => void) | null): void { unauthorizedHandler = fn; }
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

function isLoopbackWindowOrigin(): boolean {
  if (typeof window === 'undefined' || !window.location) return false;
  return isLoopbackHostname(window.location.hostname);
}

async function refreshLoopbackSessionCookie(): Promise<boolean> {
  if (!isLoopbackWindowOrigin()) return false;
  if (!inFlightLoopbackCookieRefresh) {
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

export async function api<T = unknown>(path: string, opts: { method?: string; body?: unknown; signal?: AbortSignal; bypassGate?: boolean; idempotencyKey?: string; retryDelayMs?: number; } = {}): Promise<T> {
  const method = opts.method || 'GET';
  const bodyObj = opts.body && typeof opts.body === 'object' && !Array.isArray(opts.body) ? (opts.body as Record<string, unknown>) : null;
  const clientMsgId = bodyObj && typeof bodyObj.clientMsgId === 'string' && bodyObj.clientMsgId.trim() ? bodyObj.clientMsgId.trim() : undefined;
  const effectiveIdemKey = opts.idempotencyKey?.trim() || clientMsgId;
  const baseHeaders = (opts.body !== undefined ? DEFAULT_JSON_HEADERS : DEFAULT_GET_HEADERS) as Record<string, string>;
  const headers: Record<string, string> = effectiveIdemKey ? { ...baseHeaders, [HEADER_IDEMPOTENCY_KEY]: effectiveIdemKey } : baseHeaders;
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
} export type FetchBotMessagesResult = | { notModified: true; etag: string; } | { notModified: false; messages: ChatMessage[]; etag: string; delta?: boolean; };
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
  const responseEtag = res.headers?.get?.('ETag') || res.headers?.get?.('etag') || ''; if (res.status === 304) { return { notModified: true, etag: responseEtag || opts.etag || '' }; } let data: unknown = undefined; try { data = await res.json(); } catch { data = undefined; } const obj = data && typeof data === 'object' && !Array.isArray(data) ? (data as { messages?: ChatMessage[]; delta?: boolean; }) : {}; return { notModified: false, messages: Array.isArray(obj.messages) ? obj.messages : [], etag: responseEtag, delta: obj.delta === true };
}
export async function fetchCollabMessages<T = unknown>(botId: string, peerId: string, limit = 200): Promise<T[]> { const data = await api<{ messages?: T[]; }>(`/api/bots/${encodeURIComponent(botId)}/collab/${encodeURIComponent(peerId)}?limit=${limit}`); return data.messages || []; } const BOT_COMMANDS_TTL_MS = 15_000; interface BotCommandsCacheEntry { commands: SlashCommandItem[]; etag: string; expiresAt: number; } const botCommandsCache = new Map<string, BotCommandsCacheEntry>(); const botCommandsInFlight = new Map<string, Promise<SlashCommandItem[]>>(); export function clearBotCommandsCache(botId?: string): void { if (!botId) { botCommandsCache.clear(); botCommandsInFlight.clear(); return; } botCommandsCache.delete(botId); botCommandsInFlight.delete(botId); }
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
const RETRYABLE_UPLOAD_CODES = new Set(['upload_interrupted', 'upload_timeout', 'tunnel_bad_gateway', 'tunnel_timeout', ERR_CODE_TUNNEL_TRANSIENT, ERR_CODE_PEER_TOKEN_MISMATCH]);
const RETRYABLE_TUNNEL_CODES = new Set(['tunnel_bad_gateway', 'tunnel_timeout', ERR_CODE_TUNNEL_TRANSIENT, ERR_CODE_PEER_TOKEN_MISMATCH]);
export interface UploadAttachmentOptions { signal?: AbortSignal; onProgress?: (pct: number) => void; chunkThresholdBytes?: number; skipDedup?: boolean; timeoutMs?: number; maxAttempts?: number; retryBaseDelayMs?: number; forceChunked?: boolean; }
export type UploadAttachmentResult = { media: MessageMedia; workspacePath?: string; deduplicated?: boolean; };
export function mediaThumbUrl(rawUrl: string, size = 480): string { if (!rawUrl || !rawUrl.startsWith('/api/media/')) return rawUrl; const sep = rawUrl.includes('?') ? '&' : '?'; return `${rawUrl}${sep}thumb=${size}`; }
export async function fetchMediaText(mediaUrl: string, signal?: AbortSignal): Promise<{ text: string; size: number; mimeType: string; }> {
  const clean = (mediaUrl || '').trim();
  if (!clean.startsWith('/api/media/')) {
    throw new APIError('invalid media url', 400);
  }
  await waitForSilentReconnectIfNeeded();
  const reqInit: RequestInit = { method: 'GET', headers: DEFAULT_GET_HEADERS as Record<string, string>, signal };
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
  const mimeType = res.headers.get('Content-Type') || 'text/html; charset=utf-8';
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
function createAttemptSignal(outerSignal: AbortSignal | undefined, timeoutMs: number): { signal: AbortSignal; timedOut: () => boolean; cleanup: () => void; } {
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
async function handleUpload401Response(res: Response): Promise<never> {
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
async function fetchWithLoopbackAuthRetry(path: string, makeInit: () => RequestInit): Promise<Response> {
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
export async function fetchWorkspaceFiles(botId: string, path = '', showHidden = false): Promise<WorkspaceListResult> { const qs = new URLSearchParams(); if (path) qs.set('path', path); if (showHidden) qs.set('showHidden', '1'); const q = qs.toString(); return api<WorkspaceListResult>(`/api/bots/${encodeURIComponent(botId)}/files${q ? `?${q}` : ''}`); } export async function fetchWorkspaceFileContent(botId: string, path: string, maxBytes?: number): Promise<WorkspaceFileContent> { const qs = new URLSearchParams({ path }); if (typeof maxBytes === 'number' && maxBytes > 0) qs.set('maxBytes', String(maxBytes)); return api<WorkspaceFileContent>(`/api/bots/${encodeURIComponent(botId)}/files/content?${qs.toString()}`); } export async function requestWorkspaceFileTicket(botId: string, path: string): Promise<{ ticket: string; path: string; expiresIn: number; }> { return api<{ ticket: string; path: string; expiresIn: number; }>(`/api/bots/${encodeURIComponent(botId)}/files/ticket`, { method: 'POST', body: { path } }); }
export function workspaceFileRawURL(botId: string, path: string, ticket: string, download = false): string { const qs = new URLSearchParams({ path, ticket }); if (download) qs.set('download', '1'); return `/api/bots/${encodeURIComponent(botId)}/files/raw?${qs.toString()}`; } export async function fetchUpdateStatus(): Promise<UpdateStatus> { return api<UpdateStatus>('/api/update'); } export async function checkForUpdates(): Promise<UpdateStatus> { return api<UpdateStatus>('/api/update/check', { method: 'POST', body: {} }); } export async function saveUpdateConfig(patch: { autoCheck?: boolean; autoApply?: boolean; autoFollowPeers?: boolean; interval?: string; channel?: string; proxy?: string; }): Promise<UpdateStatus> { return api<UpdateStatus>('/api/update/config', { method: 'PATCH', body: patch }); } export async function applyUpdate(opts: { version?: string; channel?: string; proxy?: string; drainTimeoutSec?: number; fromPeer?: string; } = {}): Promise<UpdateStatus> { return api<UpdateStatus>('/api/update/apply', { method: 'POST', body: opts }); }
export async function cancelUpdate(): Promise<UpdateStatus> { return api<UpdateStatus>('/api/update/cancel', { method: 'POST', body: {} }); } export async function fetchAllRoutines(bots?: BotStatus[]): Promise<RoutineItem[]> { try { const data = await api<{ routines?: RoutineItem[]; }>('/api/routines'); return data.routines || []; } catch (err) { if (!isUnsupportedCapabilityError(err) || !bots || bots.length === 0) { throw err; } const perBot = await Promise.all(bots.map(async (b) => { try { const d = await api<{ routines?: RoutineItem[]; }>(`/api/bots/${encodeURIComponent(b.id)}/routines`); return (d.routines || []).map((rt) => ({ ...rt, botId: rt.botId || b.id, botName: rt.botName || b.name || b.id })); } catch { return [] as RoutineItem[]; } })); return perBot.flat(); } }
export async function ackRoutineError(botId: string, routineId: string, clear = false): Promise<{ ok?: boolean; routine?: RoutineItem; }> { return api<{ ok?: boolean; routine?: RoutineItem; }>(`/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(routineId)}/ack-error`, { method: 'POST', body: clear ? { clear: true } : {} }); } export async function ackAllRoutineErrors(botId: string): Promise<{ ok?: boolean; acked?: number; }> { return api<{ ok?: boolean; acked?: number; }>(`/api/bots/${encodeURIComponent(botId)}/routines/ack-errors`, { method: 'POST', body: {} }); } export async function fetchNodes(): Promise<NodeInfo[]> { const data = await api<{ nodes?: NodeInfo[]; }>('/api/nodes'); return data.nodes || []; } export async function patchNodePriority(nodeId: string, patch: { priorityTier?: PriorityTier | string; priorityWeight?: number; }): Promise<NodeInfo> { return api<NodeInfo>(`/api/nodes/${encodeURIComponent(nodeId)}`, { method: 'PATCH', body: patch }); } export async function fetchMeshStatus(): Promise<MeshStatus> { return api<MeshStatus>('/api/mesh/status'); }
export async function updateLocalNodeSettings(patch: { priorityTier?: PriorityTier | string; priorityWeight?: number; }): Promise<SettingsData> { return api<SettingsData>('/api/settings', { method: 'PUT', body: { node: patch } }); } export async function updateDesktopSharing(patch: { allowPeerView?: boolean; allowPeerControl?: boolean; }): Promise<SettingsData> { return api<SettingsData>('/api/settings', { method: 'PUT', body: { desktop: patch } }); } export async function updateIntranetSettings(patch: { allowPeerAccess: boolean; }): Promise<SettingsData> { return api<SettingsData>('/api/settings', { method: 'PUT', body: { intranet: patch } }); } export async function fetchIntranetServices(force = false): Promise<IntranetServicesResponse> { return api<IntranetServicesResponse>(`/api/intranet/services${force ? '?force=1' : ''}`); } export async function createIntranetSession(req: { target: string; port: number; url?: string; path?: string; }): Promise<IntranetCreateSessionResponse> { return api<IntranetCreateSessionResponse>('/api/intranet/sessions', { method: 'POST', body: req }); }
export async function upsertIntranetForward(req: { id?: string; name?: string; target: string; remotePort: number; localPort: number; enabled?: boolean; }): Promise<{ forward?: IntranetForwardView; forwards: IntranetForwardView[]; }> { if (req.id) { return api<{ forward?: IntranetForwardView; forwards: IntranetForwardView[]; }>(`/api/intranet/forwards/${encodeURIComponent(req.id)}`, { method: 'PATCH', body: req }); } return api<{ forward?: IntranetForwardView; forwards: IntranetForwardView[]; }>('/api/intranet/forwards', { method: 'POST', body: req }); } export async function deleteIntranetForward(id: string): Promise<{ ok: boolean; forwards: IntranetForwardView[]; }> { return api<{ ok: boolean; forwards: IntranetForwardView[]; }>(`/api/intranet/forwards/${encodeURIComponent(id)}`, { method: 'DELETE' }); } export async function setIntranetPortHidden(port: number, hidden: boolean): Promise<{ ok: boolean; hiddenPorts: number[]; }> { return api<{ ok: boolean; hiddenPorts: number[]; }>('/api/intranet/hidden-ports', { method: 'POST', body: { port, hidden } }); }
export async function reorderMeshDevices(deviceOrder: string[], onDemandDevices?: string[]): Promise<{ ok: boolean; deviceOrder: string[]; onDemandDevices: string[]; updatedAt?: string; }> { return api('/api/mesh/devices/order', { method: 'POST', body: onDemandDevices !== undefined ? { deviceOrder, onDemandDevices } : { deviceOrder } }); } export async function setPeerScheduleMode(peerId: string, mode: 'auto' | 'on_demand'): Promise<{ ok: boolean; deviceOrder: string[]; onDemandDevices: string[]; updatedAt?: string; }> { return api(`/api/mesh/devices/${encodeURIComponent(peerId)}/schedule`, { method: 'POST', body: { mode } }); } export async function leaveMeshNetwork(): Promise<{ ok: boolean; roleState: string; disconnectedPeers?: number; removedSyncPeers?: number; removedNodes?: number; removedMobileClients?: number; revokedInvites?: number; clearedJoinRequests?: number; mesh?: MeshStatus; }> { return api('/api/mesh/leave', { method: 'POST', body: {} }); }
export async function fetchBotTasks(botId: string, opts: { kind?: string; status?: string; limit?: number; } = {}): Promise<BotTask[]> { const qs = new URLSearchParams(); if (opts.kind) qs.set('kind', opts.kind); if (opts.status) qs.set('status', opts.status); if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit)); const q = qs.toString(); const data = await api<{ tasks?: BotTask[]; }>(`/api/bots/${encodeURIComponent(botId)}/tasks${q ? `?${q}` : ''}`); return data.tasks || []; } export async function spawnBotTask(botId: string, req: SpawnTaskRequest): Promise<BotTask> { return api<BotTask>(`/api/bots/${encodeURIComponent(botId)}/tasks`, { method: 'POST', body: req }); } export async function fetchTask(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}`); }
export async function fetchTaskEvents(taskId: string, opts: { afterSeq?: number; limit?: number; excludeChunks?: boolean; } = {}): Promise<BotTaskEvent[]> { const qs = new URLSearchParams(); if (typeof opts.afterSeq === 'number' && opts.afterSeq > 0) { qs.set('afterSeq', String(opts.afterSeq)); } if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit)); if (opts.excludeChunks) qs.set('excludeChunks', '1'); const q = qs.toString(); const data = await api<{ events?: BotTaskEvent[]; }>(`/api/tasks/${encodeURIComponent(taskId)}/events${q ? `?${q}` : ''}`); return data.events || []; }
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
  messageId?: string;
  clientMsgId?: string;
  appliedMode?: string;
  queueItemId?: number;
  deduplicated?: boolean;
}
function generateClientMsgId(): string {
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
export async function forwardBotMessage(
  sourceBotId: string,
  messageId: string,
  req: ForwardBotMessageRequest,
  opts: { timeoutMs?: number; signal?: AbortSignal } = {},
): Promise<ForwardBotMessageResponse> {
  const effectiveClientMsgId = req.clientMsgId?.trim() || generateClientMsgId();
  const body: Record<string, unknown> = {
    targetBotId: req.targetBotId,
    source: req.source ?? 'web',
    async: req.async ?? true,
    clientMsgId: effectiveClientMsgId,
  };
  if (req.note && req.note.trim()) body.note = req.note.trim();
  if (req.mode) body.mode = req.mode;
  const timeoutMs = opts.timeoutMs ?? SEND_MESSAGE_TIMEOUT_MS;
  const attempt = createAttemptSignal(opts.signal, timeoutMs);
  try {
    return await api<ForwardBotMessageResponse>(
      `/api/bots/${encodeURIComponent(sourceBotId)}/messages/${encodeURIComponent(messageId)}/forward`,
      {
        method: 'POST',
        body,
        idempotencyKey: effectiveClientMsgId,
        signal: attempt.signal,
      },
    );
  } catch (err) {
    if (attempt.timedOut()) {
      throw new APIError('Request timed out', 408, 'send_timeout');
    }
    throw err;
  } finally {
    attempt.cleanup();
  }
}
export async function sendToTask(
  taskId: string,
  message: string,
  mediaIds?: string[],
  mode?: 'steer' | 'queue',
  opts: { clientMsgId?: string; timeoutMs?: number; signal?: AbortSignal } = {},
): Promise<BotTask & { appliedMode?: string; queueItemId?: number; deduplicated?: boolean; }> {
  const body: { message: string; mediaIds?: string[]; mode?: string; clientMsgId?: string; } = { message };
  if (mediaIds && mediaIds.length > 0) { body.mediaIds = mediaIds; }
  if (mode) { body.mode = mode; }
  if (opts.clientMsgId) { body.clientMsgId = opts.clientMsgId; }
  const timeoutMs = opts.timeoutMs ?? SEND_MESSAGE_TIMEOUT_MS;
  const attempt = createAttemptSignal(opts.signal, timeoutMs);
  try {
    return await api<BotTask & { appliedMode?: string; queueItemId?: number; deduplicated?: boolean; }>(`/api/tasks/${encodeURIComponent(taskId)}/send`, { method: 'POST', body, signal: attempt.signal });
  } catch (err) {
    if (attempt.timedOut()) {
      throw new APIError('Request timed out', 408, 'send_timeout');
    }
    throw err;
  } finally {
    attempt.cleanup();
  }
} export async function deleteBotQueueItem(botId: string, itemId: number): Promise<void> { await api(`/api/bots/${encodeURIComponent(botId)}/queue/${itemId}`, { method: 'DELETE' }); } export async function updateBotQueueItem(botId: string, itemId: number, text: string): Promise<void> { await api(`/api/bots/${encodeURIComponent(botId)}/queue/${itemId}`, { method: 'PATCH', body: { text } }); }
export async function steerBotQueueItem(botId: string, itemId: number): Promise<{ appliedMode?: string; queueItemId?: number; messageId?: string; }> { return api(`/api/bots/${encodeURIComponent(botId)}/queue/${itemId}/steer`, { method: 'POST' }); } export async function resumeBotQueue(botId: string): Promise<void> { await api(`/api/bots/${encodeURIComponent(botId)}/queue/resume`, { method: 'POST' }); } export async function deleteTaskQueueItem(taskId: string, itemId: number): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/queue/${itemId}`, { method: 'DELETE' }); } export async function updateTaskQueueItem(taskId: string, itemId: number, text: string): Promise<{ task: BotTask; }> { return api<{ task: BotTask; }>(`/api/tasks/${encodeURIComponent(taskId)}/queue/${itemId}`, { method: 'PATCH', body: { text } }); }
export async function steerTaskQueueItem(taskId: string, itemId: number): Promise<BotTask & { appliedMode?: string; }> { return api<BotTask & { appliedMode?: string; }>(`/api/tasks/${encodeURIComponent(taskId)}/queue/${itemId}/steer`, { method: 'POST' }); } export async function resumeTaskQueue(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/queue/resume`, { method: 'POST' }); } export async function updateTask(taskId: string, patch: { harness?: string; model?: string; permissionMode?: string; }): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}`, { method: 'PATCH', body: patch }); } export async function cancelTask(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/cancel`, { method: 'POST' }); } export async function keepWaitingTask(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/keep-waiting`, { method: 'POST' }); } export async function redispatchTask(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/redispatch`, { method: 'POST' }); } export async function resumeTask(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/resume`, { method: 'POST' }); } export async function fetchTaskDiff(taskId: string): Promise<TaskDiffResult> { return api<TaskDiffResult>(`/api/tasks/${encodeURIComponent(taskId)}/diff`); }
export async function rollbackTask(taskId: string, removeWorktree = false): Promise<TaskRollbackResult> { return api<TaskRollbackResult>(`/api/tasks/${encodeURIComponent(taskId)}/rollback`, { method: 'POST', body: { removeWorktree: Boolean(removeWorktree) } }); } export async function landTask(taskId: string, removeWorktree = false): Promise<TaskLandResult> { return api<TaskLandResult>(`/api/tasks/${encodeURIComponent(taskId)}/land`, { method: 'POST', body: { removeWorktree: Boolean(removeWorktree) } }); } export async function fetchBotRipples(botId: string, opts: { status?: string; limit?: number; } = {}): Promise<Ripple[]> { const qs = new URLSearchParams(); if (opts.status) qs.set('status', opts.status); if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit)); const q = qs.toString(); const data = await api<{ ripples?: Ripple[]; }>(`/api/bots/${encodeURIComponent(botId)}/ripples${q ? `?${q}` : ''}`); return data.ripples || []; } export async function fetchRipple(rippleId: string): Promise<Ripple> { return api<Ripple>(`/api/ripples/${encodeURIComponent(rippleId)}`); }
export async function createRipple(botId: string, req: { title?: string; goal: string; maxTurns?: number; workdir?: string; targetBranch?: string; setupCmd?: string; }): Promise<Ripple> { return api<Ripple>(`/api/bots/${encodeURIComponent(botId)}/ripples`, { method: 'POST', body: req }); } export async function updateRipple(rippleId: string, patch: { title?: string; goal?: string; status?: string; summary?: string; cleanupWorktrees?: boolean; }): Promise<Ripple> { return api<Ripple>(`/api/ripples/${encodeURIComponent(rippleId)}`, { method: 'PATCH', body: patch }); } export async function addRippleMembers(rippleId: string, req: { alias: string; role?: string; brief: string; harness?: string; model?: string; isolation?: string; workdir?: string; setupCmd?: string; forkFrom?: string; }): Promise<BotTask[]> { const data = await api<{ members?: BotTask[]; }>(`/api/ripples/${encodeURIComponent(rippleId)}/members`, { method: 'POST', body: req }); return data.members || []; }
export async function fetchRipplePosts(rippleId: string, opts: { afterSeq?: number; limit?: number; member?: string; } = {}): Promise<RipplePost[]> { const qs = new URLSearchParams(); if (typeof opts.afterSeq === 'number' && opts.afterSeq > 0) qs.set('afterSeq', String(opts.afterSeq)); if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit)); if (opts.member) qs.set('member', opts.member); const q = qs.toString(); const data = await api<{ posts?: RipplePost[]; }>(`/api/ripples/${encodeURIComponent(rippleId)}/posts${q ? `?${q}` : ''}`); return data.posts || []; } export async function postRippleBoard(
  rippleId: string,
  req: { body: string; kind?: string; authorKind?: string; authorAlias?: string; mentions?: string[]; },
  opts: { timeoutMs?: number; signal?: AbortSignal } = {},
): Promise<RipplePost> {
  const timeoutMs = opts.timeoutMs ?? SEND_MESSAGE_TIMEOUT_MS;
  const attempt = createAttemptSignal(opts.signal, timeoutMs);
  try {
    return await api<RipplePost>(`/api/ripples/${encodeURIComponent(rippleId)}/posts`, { method: 'POST', body: req, signal: attempt.signal });
  } catch (err) {
    if (attempt.timedOut()) {
      throw new APIError('Request timed out', 408, 'send_timeout');
    }
    throw err;
  } finally {
    attempt.cleanup();
  }
}
export async function switchRippleMemberModel(rippleId: string, alias: string, req: { harness?: string; model?: string; reason?: string; resume?: boolean; }): Promise<BotTask> { return api<BotTask>(`/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/model`, { method: 'POST', body: req }); } export async function landRippleMember(rippleId: string, alias: string, removeWorktree = false): Promise<TaskLandResult> { return api<TaskLandResult>(`/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/land`, { method: 'POST', body: { removeWorktree: Boolean(removeWorktree) } }); } export async function retireRippleMember(rippleId: string, alias: string, force = false): Promise<BotTask> { return api<BotTask>(`/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/retire`, { method: 'POST', body: { force: Boolean(force) } }); } export async function fetchCacheWindows(): Promise<CacheWindowsResponse> { return api<CacheWindowsResponse>('/api/cache-windows'); }
export async function startCacheProbe(req: { harness: string; provider?: string; model: string; botId?: string; }): Promise<CacheProbeJob> { return api<CacheProbeJob>('/api/cache-windows/probe', { method: 'POST', body: req }); } export async function cancelCacheProbe(profileKey: string): Promise<{ cancelled: boolean; }> { return api<{ cancelled: boolean; }>('/api/cache-windows/probe/cancel', { method: 'POST', body: { profileKey } }); } export async function deleteCacheWindowProfile(profileKey: string): Promise<{ deleted: boolean; }> { return api<{ deleted: boolean; }>('/api/cache-windows/profile/delete', { method: 'POST', body: { profileKey } }); }
export async function fetchContextStats(opts: { botId?: string; days?: number; limit?: number; } = {}): Promise<ContextStatsSummary> { const qs = new URLSearchParams(); if (opts.botId) qs.set('botId', opts.botId); if (typeof opts.days === 'number' && opts.days > 0) qs.set('days', String(opts.days)); if (typeof opts.limit === 'number' && opts.limit > 0) qs.set('limit', String(opts.limit)); const q = qs.toString(); return api<ContextStatsSummary>(`/api/context-stats${q ? `?${q}` : ''}`); } export async function fetchDesktopTargets(): Promise<DesktopTarget[]> { const data = await api<{ targets?: DesktopTarget[]; }>('/api/desktop/targets'); return data.targets || []; } export async function fetchProjects(opts: { includeMirror?: boolean; } = {}): Promise<ProjectSummary[]> { const path = opts.includeMirror === false ? '/api/projects' : '/api/projects?include=mirror'; const data = await api<{ projects?: ProjectSummary[]; }>(path); return data.projects || []; } export async function fetchProject(projectId: string): Promise<ProjectSummary> { return api<ProjectSummary>(`/api/projects/${encodeURIComponent(projectId)}`); } export async function createProject(req: CreateProjectRequest): Promise<ProjectSummary> { return api<ProjectSummary>('/api/projects', { method: 'POST', body: req }); }
export async function updateProject(projectId: string, patch: UpdateProjectRequest): Promise<ProjectSummary> { return api<ProjectSummary>(`/api/projects/${encodeURIComponent(projectId)}`, { method: 'PATCH', body: patch }); } export async function deleteProject(projectId: string, opts: { deleteMirror?: boolean; } = {}): Promise<{ deleted?: boolean; ok?: boolean; }> { const qs = new URLSearchParams(); if (opts.deleteMirror) qs.set('deleteMirror', 'true'); const q = qs.toString(); return api<{ deleted?: boolean; ok?: boolean; }>(`/api/projects/${encodeURIComponent(projectId)}${q ? `?${q}` : ''}`, { method: 'DELETE' }); } export async function attachProject(projectId: string, req: AttachProjectRequest): Promise<ProjectSummary> { return api<ProjectSummary>(`/api/projects/${encodeURIComponent(projectId)}/attach`, { method: 'POST', body: req }); } export async function checkoutProject(projectId: string, req: CheckoutProjectRequest): Promise<ProjectCheckoutResult> { return api<ProjectCheckoutResult>(`/api/projects/${encodeURIComponent(projectId)}/checkout`, { method: 'POST', body: req }); }
export async function syncProject(projectId: string, req: SyncProjectRequest = {}): Promise<ProjectSyncResponse> { return api<ProjectSyncResponse>(`/api/projects/${encodeURIComponent(projectId)}/sync`, { method: 'POST', body: req }); } export async function fetchProjectStatus(projectId: string): Promise<ProjectStatus> { return api<ProjectStatus>(`/api/projects/${encodeURIComponent(projectId)}/status`); } export async function fetchProjectLog(projectId: string, ref: string, limit = 20): Promise<ProjectLogResponse> { const qs = new URLSearchParams({ ref }); if (typeof limit === 'number' && limit > 0) qs.set('limit', String(limit)); return api<ProjectLogResponse>(`/api/projects/${encodeURIComponent(projectId)}/log?${qs.toString()}`); }
export async function fetchProjectDiff(projectId: string, fromRef: string, toRef: string, maxBytes?: number): Promise<ProjectDiffResult> { const qs = new URLSearchParams({ from: fromRef, to: toRef }); if (typeof maxBytes === 'number' && maxBytes > 0) qs.set('maxBytes', String(maxBytes)); return api<ProjectDiffResult>(`/api/projects/${encodeURIComponent(projectId)}/diff?${qs.toString()}`); } export async function createBot(req: CreateBotRequest): Promise<BotStatus> { return api<BotStatus>('/api/bots', { method: 'POST', body: req }); } export async function updateBot(botId: string, patch: BotUpdate): Promise<BotStatus> { return api<BotStatus>(`/api/bots/${encodeURIComponent(botId)}`, { method: 'PATCH', body: patch }); } export async function previewClusterJoin(req: ClusterJoinPreviewRequest): Promise<ClusterJoinPreviewResponse> { return api<ClusterJoinPreviewResponse>('/api/cluster/join/preview', { method: 'POST', body: req }); }
export async function executeClusterJoin(req: ClusterJoinRequest): Promise<ClusterJoinResponse> { return api<ClusterJoinResponse>('/api/cluster/join', { method: 'POST', body: req }); } export async function listTerminalTargets(): Promise<TerminalTarget[]> { const res = await api<{ targets?: TerminalTarget[]; }>('/api/terminals/targets'); return res.targets || []; } export async function listBotTerminals(botId: string): Promise<TerminalSession[]> { const res = await api<{ terminals?: TerminalSession[]; }>(`/api/bots/${encodeURIComponent(botId)}/terminals`); return res.terminals || []; } export async function createBotTerminal(botId: string, req: { taskId?: string; title?: string; target?: string; cwd?: string; cols?: number; rows?: number; command?: string; } = {}): Promise<TerminalSession> { const res = await api<{ terminal: TerminalSession; }>(`/api/bots/${encodeURIComponent(botId)}/terminals`, { method: 'POST', body: req }); return res.terminal; }
export async function runBotTerminalCommand(botId: string, req: { command: string; terminalId?: string; taskId?: string; target?: string; cols?: number; rows?: number; }): Promise<TerminalSession> { const res = await api<{ terminal: TerminalSession; }>(`/api/bots/${encodeURIComponent(botId)}/terminals/run`, { method: 'POST', body: req }); return res.terminal; } export async function handbackTerminal(termId: string, req: { selection?: string; note?: string; } = {}): Promise<HandbackTerminalResponse> { return api<HandbackTerminalResponse>(`/api/terminals/${encodeURIComponent(termId)}/handback`, { method: 'POST', body: req }); } export async function deleteTerminal(termId: string): Promise<void> { await api(`/api/terminals/${encodeURIComponent(termId)}`, { method: 'DELETE' }); } export function terminalWSUrl(termId: string): string { const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'; return `${proto}//${window.location.host}/api/terminals/${encodeURIComponent(termId)}/ws?proto=${CLIENT_PROTOCOL}`; }
export async function fetchVaultStatus(): Promise<import('../types').VaultStatus> { return api<import('../types').VaultStatus>('/api/vault/status'); } export async function updateVaultConfig(patch: { externalAgentEnabled?: boolean; sshAgentSockEnabled?: boolean; }): Promise<import('../types').VaultStatus> { return api<import('../types').VaultStatus>('/api/vault/config', { method: 'POST', body: patch }); } export async function installVaultExternalAgent(): Promise<import('../types').VaultInstallAgentResult> { return api<import('../types').VaultInstallAgentResult>('/api/vault/install-agent', { method: 'POST', body: {} }); } export async function fetchVaultItems(kind = '', q = ''): Promise<import('../types').VaultItemSummary[]> { const qs = new URLSearchParams(); if (kind && kind !== 'all') qs.set('kind', kind); if (q.trim()) qs.set('q', q.trim()); const suffix = qs.toString() ? `?${qs.toString()}` : ''; const data = await api<{ items?: import('../types').VaultItemSummary[]; }>(`/api/vault/items${suffix}`); return data.items || []; }
export async function createVaultItem(input: import('../types').VaultUpsertInput): Promise<import('../types').VaultItemSummary> { const data = await api<{ item: import('../types').VaultItemSummary; }>('/api/vault/items', { method: 'POST', body: input }); return data.item; } export async function updateVaultItem(id: string, input: Partial<import('../types').VaultUpsertInput>): Promise<import('../types').VaultItemSummary> { const data = await api<{ item: import('../types').VaultItemSummary; }>(`/api/vault/items/${encodeURIComponent(id)}`, { method: 'PATCH', body: input }); return data.item; } export async function deleteVaultItem(id: string): Promise<void> { await api(`/api/vault/items/${encodeURIComponent(id)}`, { method: 'DELETE' }); } export async function revealVaultItem(id: string): Promise<import('../types').VaultRevealedItem> { return api<import('../types').VaultRevealedItem>(`/api/vault/items/${encodeURIComponent(id)}/reveal`, { method: 'POST', body: {} }); }
export async function importVaultItems(body: import('../types').VaultImportRequest): Promise<import('../types').VaultImportResult> { return api<import('../types').VaultImportResult>('/api/vault/import', { method: 'POST', body }); } export async function exportVaultItems(body: import('../types').VaultExportRequest): Promise<import('../types').VaultExportResult> { return api<import('../types').VaultExportResult>('/api/vault/export', { method: 'POST', body }); } export async function fetchVaultOTP(req: import('../types').VaultOTPRequest): Promise<import('../types').VaultOTPResult> { return api<import('../types').VaultOTPResult>('/api/vault/otp', { method: 'POST', body: req }); }
export async function fetchBotPreflight(botId: string): Promise<import('../types').RuntimePreflightResult> { return api<import('../types').RuntimePreflightResult>(`/api/bots/${encodeURIComponent(botId)}/preflight`); }
export async function runBotBootstrap(botId: string, opts?: { force?: boolean; setupCommand?: string }): Promise<import('../types').RuntimeBootstrapResult> { return api<import('../types').RuntimeBootstrapResult>(`/api/bots/${encodeURIComponent(botId)}/bootstrap`, { method: 'POST', body: opts || {} }); }
export async function fetchRoutinePreflight(botId: string, routineId: string): Promise<import('../types').RuntimePreflightResult> { return api<import('../types').RuntimePreflightResult>(`/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(routineId)}/preflight`); }
export async function fetchWorkloads(botId?: string): Promise<import('../types').WorkloadLease[]> { const qs = botId ? `?botId=${encodeURIComponent(botId)}` : ''; const d = await api<{ workloads?: import('../types').WorkloadLease[] }>(`/api/workloads${qs}`); return d.workloads || []; }
export async function listWakeups(opts: { targetKind?: 'bot' | 'task'; targetId?: string; status?: string; } = {}): Promise<import('../types').DeferredWakeup[]> { const qs = new URLSearchParams(); if (opts.targetKind) qs.set('targetKind', opts.targetKind); if (opts.targetId) qs.set('targetId', opts.targetId); if (opts.status) qs.set('status', opts.status); const q = qs.toString(); const data = await api<{ wakeups?: import('../types').DeferredWakeup[]; }>(`/api/wakeups${q ? `?${q}` : ''}`); return data.wakeups || []; }
export async function createWakeup(req: import('../types').CreateWakeupRequest): Promise<{ wakeup: import('../types').DeferredWakeup; firedImmediately?: boolean; }> { return api<{ wakeup: import('../types').DeferredWakeup; firedImmediately?: boolean; }>('/api/wakeups', { method: 'POST', body: req }); }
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

export async function getBotContextStatus(botId: string): Promise<ContextStatusResponse> {
  return api<ContextStatusResponse>(`/api/bots/${encodeURIComponent(botId)}/context-status`);
}

export async function listBotCompactionBlocks(
  botId: string,
  opts: { activeOnly?: boolean; limit?: number } = {},
): Promise<CompactionBlock[]> {
  const qs = new URLSearchParams();
  if (typeof opts.activeOnly === 'boolean') qs.set('activeOnly', opts.activeOnly ? 'true' : 'false');
  if (typeof opts.limit === 'number' && opts.limit > 0) qs.set('limit', String(opts.limit));
  const q = qs.toString();
  const data = await api<{ blocks?: CompactionBlock[] }>(
    `/api/bots/${encodeURIComponent(botId)}/compaction-blocks${q ? `?${q}` : ''}`,
  );
  return Array.isArray(data.blocks) ? data.blocks : [];
}

export async function expandCompactedBlock(
  botId: string,
  blockId: string,
  opts: { mode?: 'file' | 'inline'; offset?: number; limit?: number; maxChars?: number } = {},
): Promise<ExpandCompactedBlockResponse> {
  return api<ExpandCompactedBlockResponse>(
    `/api/bots/${encodeURIComponent(botId)}/compaction-blocks/${encodeURIComponent(blockId)}/expand`,
    { method: 'POST', body: opts },
  );
}

export async function listBotContextReceipts(
  botId: string,
  opts: { sessionId?: string; limit?: number } = {},
): Promise<ContextReceipt[]> {
  const qs = new URLSearchParams();
  if (opts.sessionId && opts.sessionId.trim()) qs.set('sessionId', opts.sessionId.trim());
  if (typeof opts.limit === 'number' && opts.limit > 0) qs.set('limit', String(opts.limit));
  const q = qs.toString();
  const data = await api<{ receipts?: ContextReceipt[] }>(
    `/api/bots/${encodeURIComponent(botId)}/context-receipts${q ? `?${q}` : ''}`,
  );
  return Array.isArray(data.receipts) ? data.receipts : [];
}

export async function getTaskContextReceipt(taskId: string): Promise<ContextReceipt | null> {
  const res = await api<ContextReceipt | null>(`/api/tasks/${encodeURIComponent(taskId)}/context-receipt`);
  return res ?? null;
}

export async function transcribeVoiceAudio(
  audio: Blob,
  opts: { filename?: string; language?: string; prompt?: string; hotwords?: string[]; signal?: AbortSignal } = {},
): Promise<VoiceTranscribeResult> {
  const attemptSig = createAttemptSignal(opts.signal, 65000);
  try {
    const res = await fetchWithLoopbackAuthRetry('/api/voice/transcribe', () => {
      const form = new FormData();
      form.append('file', audio, opts.filename || 'dictation.wav');
      if (opts.language && opts.language.trim() && opts.language.trim() !== 'auto') {
        form.append('language', opts.language.trim());
      }
      if (opts.prompt && opts.prompt.trim()) {
        form.append('prompt', opts.prompt.trim());
      }
      if (opts.hotwords && opts.hotwords.length > 0) {
        form.append('hotwords', opts.hotwords.join(', '));
      }
      return {
        method: 'POST',
        headers: {
          'X-Pebble-Protocol': String(CLIENT_PROTOCOL),
          'X-Pebble-Client': 'web',
          'X-Pebble-App': 'pebble',
        },
        body: form,
        signal: attemptSig.signal,
      };
    });
    if (res.status === 401) await handleUpload401Response(res);
    let data: unknown = undefined;
    try {
      data = await res.json();
    } catch {
      data = undefined;
    }
    if (!res.ok) throw buildAPIError(res.status, data, res.headers);
    return (data ?? { text: '' }) as VoiceTranscribeResult;
  } catch (err) {
    if (attemptSig.timedOut()) throw new APIError('transcription timed out', 408, 'voice_asr_timeout');
    throw err;
  } finally {
    attemptSig.cleanup();
  }
}

export async function polishVoiceTranscript(
  text: string,
  opts: { language?: string; hotwords?: string[] } = {},
): Promise<VoicePolishResult> {
  return api<VoicePolishResult>('/api/voice/polish', {
    method: 'POST',
    body: {
      text,
      language: opts.language || 'auto',
      hotwords: opts.hotwords || [],
    },
  });
}
