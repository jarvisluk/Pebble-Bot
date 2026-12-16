import type { SessionContextConfig } from '../types';

export const DEFAULT_RECENT_MESSAGES = 16;
export const DEFAULT_MIN_ROTATE_TOKENS = 24000;
export const DEFAULT_SEED_MAX_CHARS = 28000;
export const DEFAULT_FALLBACK_TTL_SEC = 300;
export const MIN_CONTEXT_WINDOW_TOKENS = 16_000;
export const MAX_CONTEXT_WINDOW_TOKENS = 4_000_000;
export const DEFAULT_AUTO_COMPACT_THRESHOLD_PCT = 75;
export const MIN_AUTO_COMPACT_THRESHOLD_PCT = 50;
export const MAX_AUTO_COMPACT_THRESHOLD_PCT = 95;

export interface SessionContextSettingsBaseline {
  scAutoRotate: boolean;
  scShowContextStats: boolean;
  scPreExpiryWarmCompact: boolean;
  scRecentMessages: string;
  scMinRotateTokens: string;
  scSeedMaxChars: string;
  scFallbackTtlSec: string;
  scContextWindowTokens: string;
  scAutoCompactThresholdPct: string;
}

export type SessionContextSettingsDraft = SessionContextSettingsBaseline;

export type BuildSessionContextSettingsPatchResult =
  | { ok: true; patch: SessionContextConfig }
  | {
      ok: false;
      errorKey:
        | 'sessionContextRecentRangeErr'
        | 'ctxWindowRangeErr'
        | 'ctxAutoCompactThresholdRangeErr';
    };

function parseStrictInt(raw: string): number {
  if (!/^-?\d+$/.test(raw)) return Number.NaN;
  return Number.parseInt(raw, 10);
}

export function resolveSessionContextBaseline(
  sc?: SessionContextConfig | null,
): SessionContextSettingsBaseline {
  return {
    scAutoRotate: sc?.autoRotate === true,
    scShowContextStats: sc?.showContextStats === true,
    scPreExpiryWarmCompact: sc?.preExpiryWarmCompact !== false,
    scRecentMessages:
      typeof sc?.recentMessages === 'number'
        ? String(sc.recentMessages)
        : String(DEFAULT_RECENT_MESSAGES),
    scMinRotateTokens:
      typeof sc?.minRotateTokens === 'number' && sc.minRotateTokens >= 0
        ? String(sc.minRotateTokens)
        : String(DEFAULT_MIN_ROTATE_TOKENS),
    scSeedMaxChars:
      typeof sc?.seedMaxChars === 'number' && sc.seedMaxChars > 0
        ? String(sc.seedMaxChars)
        : String(DEFAULT_SEED_MAX_CHARS),
    scFallbackTtlSec:
      typeof sc?.fallbackTtlSec === 'number' && sc.fallbackTtlSec > 0
        ? String(sc.fallbackTtlSec)
        : String(DEFAULT_FALLBACK_TTL_SEC),
    scContextWindowTokens:
      typeof sc?.contextWindowTokens === 'number' && sc.contextWindowTokens > 0
        ? String(sc.contextWindowTokens)
        : '',
    scAutoCompactThresholdPct:
      typeof sc?.autoCompactThresholdPct === 'number' && sc.autoCompactThresholdPct > 0
        ? String(sc.autoCompactThresholdPct)
        : String(DEFAULT_AUTO_COMPACT_THRESHOLD_PCT),
  };
}

export function buildSessionContextSettingsPatch(
  baseline: SessionContextSettingsBaseline,
  draft: SessionContextSettingsDraft,
): BuildSessionContextSettingsPatchResult {
  const patch: SessionContextConfig = {};

  if (draft.scAutoRotate !== baseline.scAutoRotate) {
    patch.autoRotate = draft.scAutoRotate;
  }
  if (draft.scShowContextStats !== baseline.scShowContextStats) {
    patch.showContextStats = draft.scShowContextStats;
  }
  if (draft.scPreExpiryWarmCompact !== baseline.scPreExpiryWarmCompact) {
    patch.preExpiryWarmCompact = draft.scPreExpiryWarmCompact;
  }

  const rawRecent = draft.scRecentMessages.trim();
  if (rawRecent !== baseline.scRecentMessages) {
    const parsedRecent = rawRecent === '' ? DEFAULT_RECENT_MESSAGES : parseStrictInt(rawRecent);
    if (!Number.isFinite(parsedRecent) || parsedRecent < 0 || parsedRecent > 100) {
      return { ok: false, errorKey: 'sessionContextRecentRangeErr' };
    }
    if (String(parsedRecent) !== baseline.scRecentMessages) {
      patch.recentMessages = parsedRecent;
    }
  }

  const rawMinTok = draft.scMinRotateTokens.trim();
  if (rawMinTok !== baseline.scMinRotateTokens) {
    const parsedMinTok = Number.parseInt(rawMinTok, 10);
    const nextMinTok =
      Number.isFinite(parsedMinTok) && parsedMinTok >= 0 ? parsedMinTok : DEFAULT_MIN_ROTATE_TOKENS;
    if (String(nextMinTok) !== baseline.scMinRotateTokens) {
      patch.minRotateTokens = nextMinTok;
    }
  }

  const rawSeedMax = draft.scSeedMaxChars.trim();
  if (rawSeedMax !== baseline.scSeedMaxChars) {
    const parsedSeedMax = Number.parseInt(rawSeedMax, 10);
    const nextSeedMax =
      Number.isFinite(parsedSeedMax) && parsedSeedMax > 0 ? parsedSeedMax : DEFAULT_SEED_MAX_CHARS;
    if (String(nextSeedMax) !== baseline.scSeedMaxChars) {
      patch.seedMaxChars = nextSeedMax;
    }
  }

  const rawFallback = draft.scFallbackTtlSec.trim();
  if (rawFallback !== baseline.scFallbackTtlSec) {
    const parsedFallback = Number.parseInt(rawFallback, 10);
    const nextFallback =
      Number.isFinite(parsedFallback) && parsedFallback > 0
        ? parsedFallback
        : DEFAULT_FALLBACK_TTL_SEC;
    if (String(nextFallback) !== baseline.scFallbackTtlSec) {
      patch.fallbackTtlSec = nextFallback;
    }
  }

  const rawWindow = draft.scContextWindowTokens.trim();
  if (rawWindow !== baseline.scContextWindowTokens) {
    let parsedWindow = 0;
    if (rawWindow !== '') {
      parsedWindow = parseStrictInt(rawWindow);
      if (
        !Number.isFinite(parsedWindow) ||
        parsedWindow < MIN_CONTEXT_WINDOW_TOKENS ||
        parsedWindow > MAX_CONTEXT_WINDOW_TOKENS
      ) {
        return { ok: false, errorKey: 'ctxWindowRangeErr' };
      }
    }
    const baseWindow = baseline.scContextWindowTokens === '' ? 0 : Number.parseInt(baseline.scContextWindowTokens, 10);
    if (parsedWindow !== baseWindow) {
      patch.contextWindowTokens = parsedWindow;
    }
  }

  const rawThreshold = draft.scAutoCompactThresholdPct.trim();
  if (rawThreshold !== baseline.scAutoCompactThresholdPct) {
    const parsedThreshold =
      rawThreshold === '' ? DEFAULT_AUTO_COMPACT_THRESHOLD_PCT : parseStrictInt(rawThreshold);
    if (
      !Number.isFinite(parsedThreshold) ||
      parsedThreshold < MIN_AUTO_COMPACT_THRESHOLD_PCT ||
      parsedThreshold > MAX_AUTO_COMPACT_THRESHOLD_PCT
    ) {
      return { ok: false, errorKey: 'ctxAutoCompactThresholdRangeErr' };
    }
    if (String(parsedThreshold) !== baseline.scAutoCompactThresholdPct) {
      patch.autoCompactThresholdPct = parsedThreshold;
    }
  }

  return { ok: true, patch };
}

function isEmptyFieldValue(value: unknown): boolean {
  if (value === undefined || value === null || value === '') return true;
  if (Array.isArray(value)) return value.length === 0;
  if (typeof value === 'object') {
    return Object.keys(value as Record<string, unknown>).length === 0;
  }
  return false;
}

export function buildBotSessionContextPatch(
  existing: SessionContextConfig | null | undefined,
  parsedRecent: number | null,
): { sessionContext?: SessionContextConfig; clearSessionContext?: boolean } {
  const next: Record<string, unknown> = existing ? { ...existing } : {};
  if (parsedRecent === null) {
    delete next.recentMessages;
  } else {
    next.recentMessages = parsedRecent;
  }
  for (const key of Object.keys(next)) {
    if (isEmptyFieldValue(next[key])) {
      delete next[key];
    }
  }
  if (Object.keys(next).length === 0) {
    return { clearSessionContext: true };
  }
  return { sessionContext: next as SessionContextConfig };
}
