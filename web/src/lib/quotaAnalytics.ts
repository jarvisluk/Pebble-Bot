import type { QuotaBucket, QuotaHistoryPoint } from '../types';
import { parseIsoMs } from './theme.ts';

export interface QuotaAnalytics {
  rem: number;
  used: number;
  windowMinutes: number;
  cycleStartMs: number;
  windowMs: number;
  elapsedFrac: number;
  uniformRem: number;
  willExhaustEarly: boolean;
  depleteFrac: number;
  depleteEtaText: string;
  apiProjectedUsd: number;
  apiUsedUsd: number;
  points: Array<{ x: number; y: number }>;
}

export interface QuotaChartSample {
  frac: number;
  valuePct: number;
  uniformPct: number;
  isProjected: boolean;
  timeMs: number;
}

const QUOTA_RESET_JUMP_PCT = 1.5;
const FUTURE_CLOCK_SKEW_MS = 5 * 60 * 1000;

export function formatDurationShort(
  minsInput: number,
  t: (k: string, vars?: Record<string, string | number>) => string,
): string {
  const mins = Math.max(1, Math.round(minsInput));
  if (mins < 60) return t('quotaRelMin', { m: mins });
  if (mins < 1440) {
    const h = Math.floor(mins / 60);
    const m = mins % 60;
    return m > 0 ? t('quotaRelHourMin', { h, m }) : t('quotaRelHour', { h });
  }
  const d = Math.floor(mins / 1440);
  const h = Math.floor((mins % 1440) / 60);
  return h > 0 ? t('quotaRelDayHour', { d, h }) : t('quotaRelDay', { d });
}

export function formatUsd(v: number): string {
  if (v >= 100) return `$${Math.round(v)}`;
  if (v >= 10) return `$${v.toFixed(0)}`;
  return `$${v.toFixed(1)}`;
}

export function inferWindowMinutes(b: QuotaBucket): number {
  if (typeof b.windowMinutes === 'number' && b.windowMinutes > 0) return b.windowMinutes;
  const w = (b.window || '').toLowerCase().trim();
  const l = (b.label || '').toLowerCase().trim();
  if (w === '5h' || w === '5_hour' || l.includes('5-hour') || l.includes('five hour')) return 300;
  if (w === 'weekly' || w === '7d' || l.includes('weekly') || l.includes('7-day')) return 10080;
  if (w === 'monthly' || w === '30d' || l.includes('monthly')) return 43200;
  if (w === 'daily' || w === '24h' || l.includes('daily')) return 1440;
  return 10080;
}

export function estimateWindowApiRefUsd(
  harnessId: string,
  plan: string | undefined,
  groupName: string,
  windowMinutes: number,
): number {
  const hid = harnessId.toLowerCase();
  const p = (plan || '').toLowerCase();
  const gn = groupName.toLowerCase();
  if (hid === 'codex') {
    const monthly = p.includes('pro') ? 300 : p.includes('free') ? 15 : 60;
    if (windowMinutes >= 40000) return monthly;
    if (windowMinutes >= 9000) return monthly * 0.25;
    return Math.max(3, monthly * 0.06);
  }
  if (hid === 'agy') {
    const isClaudeOrGpt = gn.includes('claude') || gn.includes('gpt');
    if (windowMinutes >= 9000) return isClaudeOrGpt ? 80 : 60;
    return isClaudeOrGpt ? 20 : 15;
  }
  if (hid === 'claude') {
    return windowMinutes >= 9000 ? 75 : 18;
  }
  if (windowMinutes >= 40000) return 100;
  if (windowMinutes >= 9000) return 50;
  return 12;
}

interface ParsedHistPt {
  tsMs: number;
  pct: number;
}

interface ParsedHistCacheEntry {
  len: number;
  firstTs: string;
  firstPct: number;
  lastTs: string;
  lastPct: number;
  parsed: ParsedHistPt[];
  outOfOrder: boolean;
}

const parsedHistoryCache = new WeakMap<QuotaHistoryPoint[], ParsedHistCacheEntry>();

function getParsedHistory(history: QuotaHistoryPoint[]): ParsedHistPt[] {
  const len = history.length;
  const first = history[0];
  const last = history[len - 1];
  const firstTs = first ? first.ts : '';
  const firstPct = first ? first.remainingPercent : Number.NaN;
  const lastTs = last ? last.ts : '';
  const lastPct = last ? last.remainingPercent : Number.NaN;

  const cached = parsedHistoryCache.get(history);
  if (
    cached &&
    cached.len === len &&
    cached.firstTs === firstTs &&
    cached.firstPct === firstPct &&
    cached.lastTs === lastTs &&
    cached.lastPct === lastPct
  ) {
    return cached.parsed;
  }

  const parsed: ParsedHistPt[] = [];
  let outOfOrder = false;
  for (let i = 0; i < len; i += 1) {
    const h = history[i];
    const tsMs = parseIsoMs(h.ts);
    if (Number.isNaN(tsMs) || typeof h.remainingPercent !== 'number' || Number.isNaN(h.remainingPercent)) {
      continue;
    }
    const pct = Math.max(0, Math.min(100, h.remainingPercent));
    if (parsed.length > 0 && tsMs < parsed[parsed.length - 1].tsMs) {
      outOfOrder = true;
    }
    parsed.push({ tsMs, pct });
  }
  if (outOfOrder) {
    parsed.sort((a, b) => a.tsMs - b.tsMs);
  }
  parsedHistoryCache.set(history, {
    len,
    firstTs,
    firstPct,
    lastTs,
    lastPct,
    parsed,
    outOfOrder,
  });
  return parsed;
}

function sanitizeHistoryForCurrentCycle(
  history: QuotaHistoryPoint[] | undefined,
  rem: number,
): ParsedHistPt[] {
  if (!Array.isArray(history) || history.length === 0) return [];
  const parsed = getParsedHistory(history);
  if (parsed.length === 0) return [];

  let cutIdx = 0;
  let minSinceCut = parsed[0].pct;
  for (let i = 1; i < parsed.length; i += 1) {
    const cur = parsed[i].pct;
    const prev = parsed[i - 1].pct;
    if (cur - prev >= QUOTA_RESET_JUMP_PCT || cur - minSinceCut >= QUOTA_RESET_JUMP_PCT) {
      cutIdx = i;
      minSinceCut = cur;
    } else if (cur < minSinceCut) {
      minSinceCut = cur;
    }
  }
  const sliced = cutIdx === 0 ? parsed : parsed.slice(cutIdx);
  let minHist = sliced[0].pct;
  for (let i = 1; i < sliced.length; i += 1) {
    if (sliced[i].pct < minHist) minHist = sliced[i].pct;
  }
  const lastHist = sliced[sliced.length - 1].pct;
  if (rem - lastHist >= QUOTA_RESET_JUMP_PCT || rem - minHist >= QUOTA_RESET_JUMP_PCT) {
    return [];
  }
  return sliced;
}

interface BucketAnalyticsCacheEntry {
  harnessId: string;
  plan: string | undefined;
  groupName: string;
  t: (k: string, vars?: Record<string, string | number>) => string;
  nowMs: number;
  disabled: boolean | undefined;
  remainingPercent: number | undefined;
  window: string | undefined;
  windowMinutes: number | undefined;
  label: string | undefined;
  resetAt: string | undefined;
  history: QuotaHistoryPoint[] | undefined;
  historyLen: number;
  firstTs: string;
  firstPct: number;
  lastTs: string;
  lastPct: number;
  result: QuotaAnalytics | null;
}

const bucketAnalyticsCache = new WeakMap<QuotaBucket, BucketAnalyticsCacheEntry>();

export function computeBucketAnalytics(
  b: QuotaBucket,
  harnessId: string,
  plan: string | undefined,
  groupName: string,
  t: (k: string, vars?: Record<string, string | number>) => string,
  nowMs: number = Date.now(),
): QuotaAnalytics | null {
  const hist = b.history;
  const histLen = Array.isArray(hist) ? hist.length : -1;
  const firstPt = histLen > 0 ? hist![0] : undefined;
  const lastPt = histLen > 0 ? hist![histLen - 1] : undefined;
  const firstTs = firstPt ? firstPt.ts : '';
  const firstPct = firstPt ? firstPt.remainingPercent : Number.NaN;
  const lastTs = lastPt ? lastPt.ts : '';
  const lastPct = lastPt ? lastPt.remainingPercent : Number.NaN;

  const cached = bucketAnalyticsCache.get(b);
  if (
    cached &&
    cached.nowMs === nowMs &&
    cached.harnessId === harnessId &&
    cached.plan === plan &&
    cached.groupName === groupName &&
    cached.t === t &&
    cached.disabled === b.disabled &&
    cached.remainingPercent === b.remainingPercent &&
    cached.window === b.window &&
    cached.windowMinutes === b.windowMinutes &&
    cached.label === b.label &&
    cached.resetAt === b.resetAt &&
    cached.history === hist &&
    cached.historyLen === histLen &&
    cached.firstTs === firstTs &&
    cached.firstPct === firstPct &&
    cached.lastTs === lastTs &&
    cached.lastPct === lastPct
  ) {
    return cached.result;
  }

  if (b.disabled || typeof b.remainingPercent !== 'number') {
    bucketAnalyticsCache.set(b, {
      harnessId,
      plan,
      groupName,
      t,
      nowMs,
      disabled: b.disabled,
      remainingPercent: b.remainingPercent,
      window: b.window,
      windowMinutes: b.windowMinutes,
      label: b.label,
      resetAt: b.resetAt,
      history: hist,
      historyLen: histLen,
      firstTs,
      firstPct,
      lastTs,
      lastPct,
      result: null,
    });
    return null;
  }
  const rem = Math.max(0, Math.min(100, b.remainingPercent));
  const used = Math.max(0, Math.min(100, 100 - rem));
  const windowMinutes = inferWindowMinutes(b);
  const windowMs = windowMinutes * 60000;

  let cleanHist = sanitizeHistoryForCurrentCycle(hist, rem);
  let hasExplicitReset = false;
  let cycleEndMs = nowMs + windowMs * 0.5;
  if (b.resetAt) {
    const parsed = parseIsoMs(b.resetAt);
    if (!Number.isNaN(parsed)) {
      cycleEndMs = parsed;
      hasExplicitReset = true;
    }
  }
  if (!hasExplicitReset) {
    cleanHist = cleanHist.filter(
      (pt) => pt.tsMs >= nowMs - windowMs && pt.tsMs <= nowMs + FUTURE_CLOCK_SKEW_MS,
    );
    if (rem >= 99.9) {
      // Rolling window has not started counting down yet (100% left, no reset countdown).
      cycleEndMs = nowMs + windowMs;
    } else if (cleanHist.length > 0 && cleanHist[0].tsMs < nowMs) {
      const inferredStart = Math.max(
        nowMs - windowMs,
        Math.min(cleanHist[0].tsMs, nowMs - windowMs * 0.5),
      );
      cycleEndMs = inferredStart + windowMs;
    }
  }
  const cycleStartMs = cycleEndMs - windowMs;
  const elapsedMs = Math.max(windowMs * 0.02, Math.min(windowMs, nowMs - cycleStartMs));
  const elapsedFrac = Math.max(0.02, Math.min(1, elapsedMs / windowMs));
  const remainingCycleMs = Math.max(0, cycleEndMs - nowMs);
  const uniformRem = Math.max(0, Math.min(100, (1 - elapsedFrac) * 100));

  let willExhaustEarly = false;
  let depleteFrac = 1;
  let depleteEtaText = t('quotaChartAmple');

  if (rem <= 0.5) {
    willExhaustEarly = true;
    depleteFrac = elapsedFrac;
    depleteEtaText = t('quotaChartDepleted');
  } else if (used >= 1) {
    const projectedDepleteMs = (rem / used) * elapsedMs;
    const totalBurnFrac = elapsedFrac + projectedDepleteMs / windowMs;
    if (projectedDepleteMs < remainingCycleMs) {
      willExhaustEarly = true;
      depleteFrac = Math.max(elapsedFrac, Math.min(1, totalBurnFrac));
      depleteEtaText = t('quotaChartDepleteIn', { time: formatDurationShort(projectedDepleteMs / 60000, t) });
    } else {
      depleteFrac = 1;
      depleteEtaText = t('quotaChartLastsCycle');
    }
  }

  const refUsd = estimateWindowApiRefUsd(harnessId, plan, groupName, windowMinutes);
  const apiUsedUsd = refUsd * (used / 100);
  const apiProjectedUsd = used >= 1 && elapsedFrac >= 0.02
    ? Math.min(refUsd * 4, apiUsedUsd / elapsedFrac)
    : apiUsedUsd;

  const pts: Array<{ x: number; y: number }> = [{ x: 0, y: 100 }];
  for (const h of cleanHist) {
    if (h.tsMs < cycleStartMs || h.tsMs > nowMs + FUTURE_CLOCK_SKEW_MS) continue;
    const rawFx = (h.tsMs - cycleStartMs) / windowMs;
    if (rawFx < 0) continue;
    const fx = Math.max(0.005, Math.min(elapsedFrac, rawFx));
    const prev = pts[pts.length - 1];
    const fy = Math.min(prev.y, Math.max(rem, h.pct));
    if (fx - prev.x >= 0.005 || Math.abs(fy - prev.y) >= 0.5) {
      pts.push({ x: fx, y: fy });
    }
  }
  const last = pts[pts.length - 1];
  if (pts.length === 1 || Math.abs(elapsedFrac - last.x) > 0.005 || Math.abs(rem - last.y) > 0.2) {
    pts.push({ x: elapsedFrac, y: rem });
  } else {
    pts[pts.length - 1] = { x: elapsedFrac, y: rem };
  }

  const result: QuotaAnalytics = {
    rem,
    used,
    windowMinutes,
    cycleStartMs,
    windowMs,
    elapsedFrac,
    uniformRem,
    willExhaustEarly,
    depleteFrac,
    depleteEtaText,
    apiProjectedUsd,
    apiUsedUsd,
    points: pts,
  };
  bucketAnalyticsCache.set(b, {
    harnessId,
    plan,
    groupName,
    t,
    nowMs,
    disabled: b.disabled,
    remainingPercent: b.remainingPercent,
    window: b.window,
    windowMinutes: b.windowMinutes,
    label: b.label,
    resetAt: b.resetAt,
    history: hist,
    historyLen: histLen,
    firstTs,
    firstPct,
    lastTs,
    lastPct,
    result,
  });
  return result;
}

export function sampleQuotaAnalytics(a: QuotaAnalytics, rawFrac: number): QuotaChartSample {
  const f = Math.max(0, Math.min(1, rawFrac));
  const uniformPct = Math.max(0, Math.min(100, (1 - f) * 100));
  const timeMs = a.cycleStartMs + f * a.windowMs;
  if (f <= a.elapsedFrac + 0.0001) {
    const pts = a.points;
    let value = a.rem;
    if (pts.length > 0) {
      const first = pts[0];
      const last = pts[pts.length - 1];
      if (f <= first.x) {
        value = first.y;
      } else if (f >= last.x) {
        value = last.y;
      } else {
        let lo = 1;
        let hi = pts.length - 1;
        while (lo < hi) {
          const mid = (lo + hi) >>> 1;
          if (pts[mid].x < f) lo = mid + 1;
          else hi = mid;
        }
        const prev = pts[lo - 1];
        const cur = pts[lo];
        const span = cur.x - prev.x;
        const t = span > 0.00001 ? (f - prev.x) / span : 0;
        value = prev.y + (cur.y - prev.y) * t;
      }
    }
    return { frac: f, valuePct: Math.max(0, Math.min(100, value)), uniformPct, isProjected: false, timeMs };
  }
  const last = a.points[a.points.length - 1] || { x: a.elapsedFrac, y: a.rem };
  const projEndX = a.depleteFrac;
  const projEndY = a.willExhaustEarly
    ? 0
    : Math.max(0, 100 - (a.used / Math.max(0.02, a.elapsedFrac)));
  let value = last.y;
  if (a.willExhaustEarly && f >= projEndX) {
    value = 0;
  } else if (projEndX > last.x + 0.0001) {
    const t = Math.max(0, Math.min(1, (f - last.x) / (projEndX - last.x)));
    value = last.y + (projEndY - last.y) * t;
  }
  return { frac: f, valuePct: Math.max(0, Math.min(100, value)), uniformPct, isProjected: true, timeMs };
}
