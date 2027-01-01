import type { BotSessionInfo, ContextRotationRecord } from '../types'; import { parseIsoMs } from './theme.ts'; export const DEFAULT_CONTEXT_WINDOW_TOKENS = 200_000; export type ContextFillLevel = 'normal' | 'warn' | 'high'; export interface ContextFillState { usedTokens: number; windowTokens: number; pct: number; fillRatio: number; level: ContextFillLevel; }
export function computeContextFillState(session?: BotSessionInfo, fallbackWindowTokens = DEFAULT_CONTEXT_WINDOW_TOKENS): ContextFillState | null { if (!session || typeof session.lastContextTokens !== 'number' || !Number.isFinite(session.lastContextTokens) || !(session.lastContextTokens > 0)) { return null; } const windowTokens = typeof session.contextWindowTokens === 'number' && Number.isFinite(session.contextWindowTokens) && session.contextWindowTokens > 0 ? session.contextWindowTokens : typeof fallbackWindowTokens === 'number' && Number.isFinite(fallbackWindowTokens) && fallbackWindowTokens > 0 ? fallbackWindowTokens : DEFAULT_CONTEXT_WINDOW_TOKENS; const usedTokens = session.lastContextTokens; const ratio = usedTokens / windowTokens; const pct = Math.round(ratio * 100); const fillRatio = Math.max(0, Math.min(1, ratio)); const level: ContextFillLevel = pct >= 80 ? 'high' : pct >= 65 ? 'warn' : 'normal'; return { usedTokens, windowTokens, pct, fillRatio, level }; } function trimTrailingZero(s: string): string { return s.endsWith('.0') ? s.slice(0, -2) : s; } export function formatTokenCount(tokens?: number): string { if (typeof tokens !== 'number' || !Number.isFinite(tokens) || tokens <= 0) return '0'; if (tokens >= 1_000_000) { if (tokens >= 100_000_000) return `${Math.round(tokens / 1_000_000)}M`; return `${trimTrailingZero((tokens / 1_000_000).toFixed(1))}M`; } if (tokens >= 99_950) { return `${Math.round(tokens / 1_000)}K`; } if (tokens >= 1_000) { return `${trimTrailingZero((tokens / 1_000).toFixed(1))}K`; } return String(Math.round(tokens)); } export function formatDurationSec(sec?: number): string { const n = Math.max(0, Math.round(typeof sec === 'number' && Number.isFinite(sec) ? sec : 0)); if (n < 60) return `${n}s`; if (n < 3600) { const m = Math.floor(n / 60); const s = n % 60; return s === 0 ? `${m}m` : `${m}m ${s}s`; } const h = Math.floor(n / 3600); const m = Math.floor((n % 3600) / 60); return m === 0 ? `${h}h` : `${h}h ${m}m`; } export interface CacheThermalState { contextTokens: number; ttlSec: number; elapsedSec: number; remainingSec: number; isHot: boolean; hasTouch: boolean; }
export function computeCacheThermalState(session?: BotSessionInfo, fallbackTtlSec = 300, nowMs = Date.now()): CacheThermalState | null { if (!session || typeof session.lastContextTokens !== 'number' || session.lastContextTokens <= 0) { return null; } const ttlSec = typeof session.effectiveTtlSec === 'number' && session.effectiveTtlSec > 0 ? session.effectiveTtlSec : fallbackTtlSec > 0 ? fallbackTtlSec : 300; const touchMs = session.lastCacheTouchAt ? parseIsoMs(session.lastCacheTouchAt) : NaN; const hasTouch = Number.isFinite(touchMs); const elapsedSec = hasTouch ? Math.max(0, (nowMs - touchMs) / 1000) : Infinity; const isHot = hasTouch && elapsedSec < ttlSec; const remainingSec = isHot ? Math.max(0, Math.ceil(ttlSec - elapsedSec)) : 0; return { contextTokens: session.lastContextTokens, ttlSec, elapsedSec, remainingSec, isHot, hasTouch }; }
export function pickLatestSession(a?: BotSessionInfo, b?: BotSessionInfo): BotSessionInfo | undefined { if (!a) return b; if (!b) return a; const aMs = a.lastCacheTouchAt ? parseIsoMs(a.lastCacheTouchAt) : NaN; const bMs = b.lastCacheTouchAt ? parseIsoMs(b.lastCacheTouchAt) : NaN; if (Number.isFinite(aMs) && Number.isFinite(bMs)) { return aMs >= bMs ? a : b; } if (Number.isFinite(aMs)) return a; if (Number.isFinite(bMs)) return b; return (a.turnCount || 0) >= (b.turnCount || 0) ? a : b; } export function rotationReasonKey(reason?: string): string | null { switch (reason) { case 'cache_expired': case 'cache_rotated': return 'ctxReasonCacheExpired'; case 'cost_optimal_uncertain_zone': case 'cost_saving': return 'ctxReasonCostOptimal'; case 'warm_bloat_cost': return 'ctxReasonWarmBloat'; case 'warm_window_limit': return 'ctxReasonWarmWindowLimit'; case 'context_limit_fallback': return 'ctxReasonContextLimitFallback'; case 'manual': return 'ctxReasonManual'; case 'auto_compact': return 'ctxReasonAutoCompact'; case 'checkpoint_session': return 'ctxRotationReason_checkpoint_session'; case 'pebble_compact': return 'ctxRotationReason_pebble_compact'; case 'cold_turn_compact': return 'ctxRotationReason_cold_turn_compact'; case 'model_switched': return 'ctxRotationReason_model_switched'; case 'harness_switched': return 'ctxRotationReason_harness_switched'; case 'cross_host_superseded': return 'ctxRotationReason_cross_host_superseded'; default: return null; } }
export interface RotationDisplayMetrics { fromStr: string; toStr: string; transition: string; savedTokens: number; hasAfter: boolean; isEstimated: boolean; isAutoCompact: boolean; isManual: boolean; isCompactHandoff: boolean; isCrossHostHandoff: boolean; }
export function formatRotationDisplay(rot: ContextRotationRecord): RotationDisplayMetrics {
  const reason = (rot.reason || '').trim().toLowerCase();
  const isAutoCompact = reason === 'auto_compact';
  const isManual = reason === 'manual';
  const isCompactHandoff = reason === 'checkpoint_session' || reason === 'pebble_compact' || reason === 'cold_turn_compact';
  const isCrossHostHandoff = reason === 'cross_host_superseded';
  const prev = rot.prevContextTokens || 0;
  const actual = rot.actualFirstTurnContextTokens || 0;
  const est = rot.estSeedTokens || 0;
  const hasAfter = actual > 0;
  const isEstimated = !isAutoCompact && !isManual && !hasAfter && est > 0;
  const fromStr = formatTokenCount(prev);
  let toStr = '';
  if (isAutoCompact) {
    toStr = hasAfter ? formatTokenCount(actual) : '';
  } else if (hasAfter) {
    toStr = formatTokenCount(actual);
  } else if (isEstimated) {
    toStr = `~${formatTokenCount(est)}`;
  } else {
    toStr = '—';
  }
  let transition = '';
  if (isAutoCompact) {
    transition = hasAfter ? (prev > 0 ? `${fromStr} → ${toStr}` : toStr) : prev > 0 ? fromStr : '';
  } else if (prev > 0) {
    transition = `${fromStr} → ${toStr}`;
  } else if (hasAfter || isEstimated) {
    transition = toStr;
  }
  let savedTokens = 0;
  if (hasAfter) {
    if (isManual) {
      savedTokens = prev > actual ? prev - actual : 0;
    } else if (rot.savedTokens) {
      savedTokens = rot.savedTokens;
    } else if (prev > 0) {
      savedTokens = prev - actual;
    }
  }
  return { fromStr, toStr, transition, savedTokens, hasAfter, isEstimated, isAutoCompact, isManual, isCompactHandoff, isCrossHostHandoff };
}
export function ttlSourceKey(source?: string): string | null { switch (source) { case 'response_1h': return 'ctxTtlSourceResponse1h'; case 'manual': return 'ctxTtlSourceManual'; case 'probed': return 'ctxTtlSourceProbed'; case 'learned': return 'ctxTtlSourceLearned'; case 'prior': return 'ctxTtlSourcePrior'; case 'fallback': return 'ctxTtlSourceFallback'; default: return null; } }
export function coldReasonKey(reason?: string): string | null { switch (reason) { case 'new_session': return 'msgCacheColdNewSession'; case 'implicit_cache_miss': return 'msgCacheColdImplicitMiss'; case 'provider_ttl_expired': return 'msgCacheColdTtlExpired'; case 'cross_host_superseded': return 'msgCacheColdCrossHost'; case 'harness_switched': return 'msgCacheColdHarnessSwitched'; case 'model_switched': return 'msgCacheColdModelSwitched'; case 'auto_rotated': return 'msgCacheColdAutoRotated'; case 'auto_compacted': return 'msgCacheColdAutoCompacted'; case 'resume_failed_fallback': return 'msgCacheColdResumeFailed'; case 'pool_env_digest_changed': return 'msgCacheColdEnvChanged'; case 'proc_idle_reaped': return 'msgCacheColdProcReaped'; case 'missing_runtime_session': return 'msgCacheColdMissingSession'; case 'context_overflow_reset': return 'msgCacheColdOverflowReset'; default: return null; } }
export function clampPercent(ratio?: number): number | null { if (typeof ratio !== 'number' || !Number.isFinite(ratio)) return null; return Math.round(Math.max(0, Math.min(1, ratio)) * 100); }
export function applyContextRotationToSession(session: BotSessionInfo | undefined, rot: ContextRotationRecord | undefined): BotSessionInfo | undefined {
  if (!rot) return session;
  const curId = (session?.id || session?.sessionId || '').trim();
  const oldId = (rot.oldSessionId || '').trim();
  const newId = (rot.newSessionId || '').trim();
  const hasExplicitId = Boolean((session?.id || '').trim());
  if (hasExplicitId && oldId && curId !== oldId && (!newId || curId !== newId)) {
    return session;
  }
  const reason = (rot.reason || '').trim().toLowerCase();
  const actual = rot.actualFirstTurnContextTokens || 0;
  const est = rot.estSeedTokens || 0;
  const switchedSession = Boolean(newId && newId !== oldId);
  if (switchedSession && curId === newId && actual <= 0 && (session?.lastContextTokens || 0) > 0) {
    return session;
  }
  if (actual > 0) {
    return {
      ...session,
      id: newId || session?.id || oldId || undefined,
      sessionId: newId || session?.sessionId || oldId || undefined,
      turnCount: switchedSession ? 1 : session?.turnCount,
      lastContextTokens: actual,
      lastCacheTouchAt: undefined,
    };
  }
  if (reason === 'auto_compact') {
    if (!session) return undefined;
    return {
      ...session,
      lastContextTokens: 0,
      lastCacheTouchAt: undefined,
    };
  }
  if (reason !== 'manual' && est > 0) {
    return {
      ...session,
      id: newId || session?.id || undefined,
      sessionId: newId || session?.sessionId || undefined,
      turnCount: switchedSession ? 0 : session?.turnCount,
      lastContextTokens: est,
      lastCacheTouchAt: undefined,
    };
  }
  if (switchedSession) {
    return {
      ...session,
      id: newId,
      sessionId: newId,
      turnCount: 0,
      lastContextTokens: 0,
      lastCacheTouchAt: undefined,
    };
  }
  return undefined;
}
