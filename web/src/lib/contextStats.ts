import type { BotSessionInfo } from '../types';

export const DEFAULT_CONTEXT_WINDOW_TOKENS = 300_000;

export type ContextFillLevel = 'normal' | 'warn' | 'high';

export interface ContextFillState {
  usedTokens: number;
  windowTokens: number;
  pct: number;
  fillRatio: number;
  level: ContextFillLevel;
}

export function computeContextFillState(
  session?: BotSessionInfo,
  fallbackWindowTokens = DEFAULT_CONTEXT_WINDOW_TOKENS
): ContextFillState | null {
  if (
    !session ||
    typeof session.lastContextTokens !== 'number' ||
    !Number.isFinite(session.lastContextTokens) ||
    !(session.lastContextTokens > 0)
  ) {
    return null;
  }
  const windowTokens =
    typeof session.contextWindowTokens === 'number' &&
    Number.isFinite(session.contextWindowTokens) &&
    session.contextWindowTokens > 0
      ? session.contextWindowTokens
      : typeof fallbackWindowTokens === 'number' &&
          Number.isFinite(fallbackWindowTokens) &&
          fallbackWindowTokens > 0
        ? fallbackWindowTokens
        : DEFAULT_CONTEXT_WINDOW_TOKENS;
  const usedTokens = session.lastContextTokens;
  const ratio = usedTokens / windowTokens;
  const pct = Math.round(ratio * 100);
  const fillRatio = Math.max(0, Math.min(1, ratio));
  const level: ContextFillLevel = pct >= 80 ? 'high' : pct >= 65 ? 'warn' : 'normal';
  return {
    usedTokens,
    windowTokens,
    pct,
    fillRatio,
    level,
  };
}

function trimTrailingZero(s: string): string {
  return s.endsWith('.0') ? s.slice(0, -2) : s;
}

export function formatTokenCount(tokens?: number): string {
  if (typeof tokens !== 'number' || !Number.isFinite(tokens) || tokens <= 0) return '0';
  if (tokens >= 1_000_000) {
    if (tokens >= 100_000_000) return `${Math.round(tokens / 1_000_000)}M`;
    return `${trimTrailingZero((tokens / 1_000_000).toFixed(1))}M`;
  }
  if (tokens >= 99_950) {
    return `${Math.round(tokens / 1_000)}K`;
  }
  if (tokens >= 1_000) {
    return `${trimTrailingZero((tokens / 1_000).toFixed(1))}K`;
  }
  return String(Math.round(tokens));
}

export function formatDurationSec(sec?: number): string {
  const n = Math.max(0, Math.round(typeof sec === 'number' && Number.isFinite(sec) ? sec : 0));
  if (n < 60) return `${n}s`;
  if (n < 3600) {
    const m = Math.floor(n / 60);
    const s = n % 60;
    return s === 0 ? `${m}m` : `${m}m ${s}s`;
  }
  const h = Math.floor(n / 3600);
  const m = Math.floor((n % 3600) / 60);
  return m === 0 ? `${h}h` : `${h}h ${m}m`;
}

export interface CacheThermalState {
  contextTokens: number;
  ttlSec: number;
  elapsedSec: number;
  remainingSec: number;
  isHot: boolean;
  hasTouch: boolean;
}

export function computeCacheThermalState(
  session?: BotSessionInfo,
  fallbackTtlSec = 300,
  nowMs = Date.now()
): CacheThermalState | null {
  if (!session || typeof session.lastContextTokens !== 'number' || session.lastContextTokens <= 0) {
    return null;
  }
  const ttlSec =
    typeof session.effectiveTtlSec === 'number' && session.effectiveTtlSec > 0
      ? session.effectiveTtlSec
      : fallbackTtlSec > 0
        ? fallbackTtlSec
        : 300;
  const touchMs = session.lastCacheTouchAt ? Date.parse(session.lastCacheTouchAt) : NaN;
  const hasTouch = Number.isFinite(touchMs);
  const elapsedSec = hasTouch ? Math.max(0, (nowMs - touchMs) / 1000) : Infinity;
  const isHot = hasTouch && elapsedSec < ttlSec;
  const remainingSec = isHot ? Math.max(0, Math.ceil(ttlSec - elapsedSec)) : 0;
  return {
    contextTokens: session.lastContextTokens,
    ttlSec,
    elapsedSec,
    remainingSec,
    isHot,
    hasTouch,
  };
}

export function pickLatestSession(
  a?: BotSessionInfo,
  b?: BotSessionInfo
): BotSessionInfo | undefined {
  if (!a) return b;
  if (!b) return a;
  const aMs = a.lastCacheTouchAt ? Date.parse(a.lastCacheTouchAt) : NaN;
  const bMs = b.lastCacheTouchAt ? Date.parse(b.lastCacheTouchAt) : NaN;
  if (Number.isFinite(aMs) && Number.isFinite(bMs)) {
    return aMs >= bMs ? a : b;
  }
  if (Number.isFinite(aMs)) return a;
  if (Number.isFinite(bMs)) return b;
  return (a.turnCount || 0) >= (b.turnCount || 0) ? a : b;
}

export function rotationReasonKey(reason?: string): string | null {
  switch (reason) {
    case 'cache_expired':
    case 'cache_rotated':
      return 'ctxReasonCacheExpired';
    case 'cost_optimal_uncertain_zone':
    case 'cost_saving':
      return 'ctxReasonCostOptimal';
    case 'warm_bloat_cost':
      return 'ctxReasonWarmBloat';
    case 'warm_window_limit':
      return 'ctxReasonWarmWindowLimit';
    case 'manual':
      return 'ctxReasonManual';
    case 'auto_compact':
      return 'ctxReasonAutoCompact';
    default:
      return null;
  }
}

export function ttlSourceKey(source?: string): string | null {
  switch (source) {
    case 'response_1h':
      return 'ctxTtlSourceResponse1h';
    case 'manual':
      return 'ctxTtlSourceManual';
    case 'probed':
      return 'ctxTtlSourceProbed';
    case 'learned':
      return 'ctxTtlSourceLearned';
    case 'prior':
      return 'ctxTtlSourcePrior';
    case 'fallback':
      return 'ctxTtlSourceFallback';
    default:
      return null;
  }
}

export function clampPercent(ratio?: number): number | null {
  if (typeof ratio !== 'number' || !Number.isFinite(ratio)) return null;
  return Math.round(Math.max(0, Math.min(1, ratio)) * 100);
}
