import {
  APIError,
  ERR_CODE_OWNER_AUTH_CANCELLED,
  ERR_CODE_OWNER_AUTH_DEVICE_VERIFICATION_REQUIRED,
  ERR_CODE_OWNER_AUTH_FAILED,
  ERR_CODE_OWNER_AUTH_INVALID_PIN,
  ERR_CODE_OWNER_AUTH_LOCKED,
  ERR_CODE_OWNER_AUTH_PIN_REQUIRED,
  ERR_CODE_OWNER_AUTH_TIMEOUT,
  ERR_CODE_OWNER_AUTH_UNAVAILABLE,
  ERR_CODE_OWNER_AUTH_UNTRUSTED_CALLER,
  HEADER_OWNER_PIN,
} from './api.ts';
import { isLoopbackHostname } from '../components/desktop/desktopTarget.ts';

export {
  ERR_CODE_OWNER_AUTH_CANCELLED,
  ERR_CODE_OWNER_AUTH_DEVICE_VERIFICATION_REQUIRED,
  ERR_CODE_OWNER_AUTH_FAILED,
  ERR_CODE_OWNER_AUTH_INVALID_PIN,
  ERR_CODE_OWNER_AUTH_LOCKED,
  ERR_CODE_OWNER_AUTH_PIN_REQUIRED,
  ERR_CODE_OWNER_AUTH_TIMEOUT,
  ERR_CODE_OWNER_AUTH_UNAVAILABLE,
  ERR_CODE_OWNER_AUTH_UNTRUSTED_CALLER,
  HEADER_OWNER_PIN,
};

/**
 * Slightly exceeds the backend's 45s DefaultLocalOwnerAuthTimeout so backend
 * structured timeouts win normally while guaranteeing the Web UI never hangs
 * indefinitely against older hosts or stalled connections.
 */
export const OWNER_AUTH_CLIENT_TIMEOUT_MS = 50_000;

export type OwnerAuthErrorCode =
  | typeof ERR_CODE_OWNER_AUTH_CANCELLED
  | typeof ERR_CODE_OWNER_AUTH_TIMEOUT
  | typeof ERR_CODE_OWNER_AUTH_FAILED
  | typeof ERR_CODE_OWNER_AUTH_UNAVAILABLE
  | typeof ERR_CODE_OWNER_AUTH_LOCKED
  | typeof ERR_CODE_OWNER_AUTH_PIN_REQUIRED
  | typeof ERR_CODE_OWNER_AUTH_INVALID_PIN
  | typeof ERR_CODE_OWNER_AUTH_DEVICE_VERIFICATION_REQUIRED
  | typeof ERR_CODE_OWNER_AUTH_UNTRUSTED_CALLER;

const OWNER_AUTH_ERROR_CODES: ReadonlySet<string> = new Set<OwnerAuthErrorCode>([
  ERR_CODE_OWNER_AUTH_CANCELLED,
  ERR_CODE_OWNER_AUTH_TIMEOUT,
  ERR_CODE_OWNER_AUTH_FAILED,
  ERR_CODE_OWNER_AUTH_UNAVAILABLE,
  ERR_CODE_OWNER_AUTH_LOCKED,
  ERR_CODE_OWNER_AUTH_PIN_REQUIRED,
  ERR_CODE_OWNER_AUTH_INVALID_PIN,
  ERR_CODE_OWNER_AUTH_DEVICE_VERIFICATION_REQUIRED,
  ERR_CODE_OWNER_AUTH_UNTRUSTED_CALLER,
]);

export type TranslateFn = (key: string, vars?: Record<string, string | number>) => string;

export interface OwnerAuthRequestOptions {
  ownerPin?: string;
  signal?: AbortSignal;
}

export interface OwnerAuthAttemptContext {
  ownerPin?: string;
  headers?: Record<string, string>;
  signal: AbortSignal;
}

export interface OwnerAuthPinModalRequest<T = unknown> {
  title?: string;
  description?: string;
  isRemoteWeb?: boolean;
  onSubmitPin: (pin: string, signal: AbortSignal) => Promise<T>;
}

export type OwnerPinPromptHandler = <T>(
  req: OwnerAuthPinModalRequest<T>,
) => Promise<T>;

let globalPinPromptHandler: OwnerPinPromptHandler | null = null;

export function setOwnerPinPromptHandler(handler: OwnerPinPromptHandler | null): void {
  globalPinPromptHandler = handler;
}

export function getOwnerPinPromptHandler(): OwnerPinPromptHandler | null {
  return globalPinPromptHandler;
}

export function ownerAuthHeaders(ownerPin?: string): Record<string, string> | undefined {
  const clean = (ownerPin || '').trim();
  if (!clean) return undefined;
  return { [HEADER_OWNER_PIN]: clean };
}

export function getOwnerAuthErrorCode(err: unknown): OwnerAuthErrorCode | null {
  if (!err || typeof err !== 'object') return null;
  const code = (err as { code?: unknown }).code;
  if (typeof code === 'string' && OWNER_AUTH_ERROR_CODES.has(code)) {
    return code as OwnerAuthErrorCode;
  }
  return null;
}

export function getOwnerAuthRetryAfterSec(err: unknown): number | undefined {
  if (!err || typeof err !== 'object') return undefined;
  const direct = (err as { retryAfterSec?: unknown }).retryAfterSec;
  if (typeof direct === 'number' && Number.isFinite(direct) && direct > 0) {
    return Math.ceil(direct);
  }
  const payload = (err as { payload?: unknown }).payload;
  if (payload && typeof payload === 'object' && !Array.isArray(payload)) {
    const raw = (payload as Record<string, unknown>).retryAfterSec;
    if (typeof raw === 'number' && Number.isFinite(raw) && raw > 0) {
      return Math.ceil(raw);
    }
  }
  return undefined;
}

export function isOwnerAuthPinRequiredError(err: unknown): boolean {
  return getOwnerAuthErrorCode(err) === ERR_CODE_OWNER_AUTH_PIN_REQUIRED;
}

export function isOwnerAuthInvalidPinError(err: unknown): boolean {
  return getOwnerAuthErrorCode(err) === ERR_CODE_OWNER_AUTH_INVALID_PIN;
}

export function isOwnerAuthLockedError(err: unknown): boolean {
  return getOwnerAuthErrorCode(err) === ERR_CODE_OWNER_AUTH_LOCKED;
}

export function isOwnerAuthPinPromptError(err: unknown): boolean {
  const code = getOwnerAuthErrorCode(err);
  return code === ERR_CODE_OWNER_AUTH_PIN_REQUIRED || code === ERR_CODE_OWNER_AUTH_INVALID_PIN;
}

export function isRemoteWebContext(clientSameHost?: boolean): boolean {
  if (typeof clientSameHost === 'boolean') {
    return !clientSameHost;
  }
  if (typeof window !== 'undefined' && window.location && window.location.hostname) {
    return !isLoopbackHostname(window.location.hostname);
  }
  return false;
}

export function formatOwnerAuthError(
  err: unknown,
  t: TranslateFn,
  opts: { isRemoteWeb?: boolean } = {},
): string {
  const code = getOwnerAuthErrorCode(err);
  switch (code) {
    case ERR_CODE_OWNER_AUTH_CANCELLED:
      return t('ownerAuthCancelled');
    case ERR_CODE_OWNER_AUTH_TIMEOUT:
      return t('ownerAuthTimeout');
    case ERR_CODE_OWNER_AUTH_FAILED:
      return t('ownerAuthFailed');
    case ERR_CODE_OWNER_AUTH_UNAVAILABLE:
      return opts.isRemoteWeb ? t('ownerAuthUnavailableRemote') : t('ownerAuthUnavailable');
    case ERR_CODE_OWNER_AUTH_LOCKED: {
      const sec = getOwnerAuthRetryAfterSec(err);
      if (sec && sec >= 60) {
        return t('ownerAuthLockedMinutes', { minutes: Math.ceil(sec / 60) });
      }
      if (sec && sec > 0) {
        return t('ownerAuthLockedSeconds', { seconds: sec });
      }
      return t('ownerAuthLocked');
    }
    case ERR_CODE_OWNER_AUTH_PIN_REQUIRED:
      return t('ownerAuthPinRequired');
    case ERR_CODE_OWNER_AUTH_INVALID_PIN:
      return t('ownerAuthInvalidPin');
    case ERR_CODE_OWNER_AUTH_DEVICE_VERIFICATION_REQUIRED:
      return t('ownerAuthDeviceVerificationRequired');
    case ERR_CODE_OWNER_AUTH_UNTRUSTED_CALLER:
      return t('ownerAuthUntrustedCaller');
    default:
      break;
  }
  if (err instanceof Error) {
    if (err.message === 'unauthorized') return '';
    return err.message;
  }
  return err ? String(err) : '';
}

function isAbortLikeError(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false;
  return (err as { name?: unknown }).name === 'AbortError';
}

export async function withOwnerAuthTimeout<T>(
  run: (signal: AbortSignal) => Promise<T>,
  opts: { timeoutMs?: number; signal?: AbortSignal } = {},
): Promise<T> {
  const timeoutMs = opts.timeoutMs ?? OWNER_AUTH_CLIENT_TIMEOUT_MS;
  if (opts.signal?.aborted) {
    throw new APIError('owner authentication cancelled', 403, ERR_CODE_OWNER_AUTH_CANCELLED);
  }
  const ctrl = new AbortController();
  let timedOut = false;
  let cancelledByCaller = false;

  const onExternalAbort = () => {
    cancelledByCaller = true;
    ctrl.abort();
  };
  if (opts.signal) {
    opts.signal.addEventListener('abort', onExternalAbort, { once: true });
  }
  const timer =
    timeoutMs > 0
      ? setTimeout(() => {
          timedOut = true;
          ctrl.abort();
        }, timeoutMs)
      : null;

  try {
    return await run(ctrl.signal);
  } catch (err) {
    if (timedOut && (isAbortLikeError(err) || ctrl.signal.aborted)) {
      throw new APIError('owner authentication timed out', 408, ERR_CODE_OWNER_AUTH_TIMEOUT);
    }
    if (cancelledByCaller && (isAbortLikeError(err) || ctrl.signal.aborted)) {
      throw new APIError('owner authentication cancelled', 403, ERR_CODE_OWNER_AUTH_CANCELLED);
    }
    throw err;
  } finally {
    if (timer !== null) clearTimeout(timer);
    if (opts.signal) opts.signal.removeEventListener('abort', onExternalAbort);
  }
}

export interface ExecuteOwnerAuthOptions {
  title?: string;
  description?: string;
  isRemoteWeb?: boolean;
  timeoutMs?: number;
  signal?: AbortSignal;
  promptHandler?: OwnerPinPromptHandler | null;
}

/**
 * Executes a sensitive host endpoint with Plan A owner-auth semantics:
 * 1. Initial attempt runs with bounded client timeout (local OS auth on desktop
 *    Web / Wails, or fast server classification on remote Web).
 * 2. If the server responds with `owner_auth_pin_required` (remote Web or
 *    headless host with host owner PIN configured), opens the PIN fallback
 *    dialog and retries with `X-Pebble-Owner-PIN`.
 * 3. Cancel / timeout / lockout / unavailable never hang and propagate cleanly.
 */
export async function executeWithOwnerAuth<T>(
  run: (ctx: OwnerAuthAttemptContext) => Promise<T>,
  opts: ExecuteOwnerAuthOptions = {},
): Promise<T> {
  const timeoutMs = opts.timeoutMs ?? OWNER_AUTH_CLIENT_TIMEOUT_MS;
  try {
    return await withOwnerAuthTimeout(
      (signal) => run({ ownerPin: undefined, headers: undefined, signal }),
      { timeoutMs, signal: opts.signal },
    );
  } catch (err) {
    if (!isOwnerAuthPinRequiredError(err)) {
      throw err;
    }
    const handler = opts.promptHandler !== undefined ? opts.promptHandler : globalPinPromptHandler;
    if (!handler) {
      throw err;
    }
    return handler<T>({
      title: opts.title,
      description: opts.description,
      isRemoteWeb: opts.isRemoteWeb,
      onSubmitPin: (pin, pinSignal) =>
        withOwnerAuthTimeout(
          (signal) => run({ ownerPin: pin, headers: ownerAuthHeaders(pin), signal }),
          { timeoutMs, signal: pinSignal },
        ),
    });
  }
}
