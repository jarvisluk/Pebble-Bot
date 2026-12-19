import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ClusterStatus, HarnessQuota, HarnessQuotasResponse, NodeInfo, QuotaBucket, QuotaCreditBalance, ResolvedLang } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { formatClockTimeWithSeconds24, formatShortMonthDayTime24 } from '../../lib/theme';

interface QuotaTabProps {
  active: boolean;
  selfHostId?: string;
  selfDeviceName?: string;
  nodes: NodeInfo[];
  clusterRefreshSeq?: number;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onOpenModels?: () => void;
}

interface QuotaMachineTarget {
  peerId: string;
  name: string;
}

interface QuotaAnalytics {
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

interface QuotaChartSample {
  frac: number;
  valuePct: number;
  uniformPct: number;
  isProjected: boolean;
  timeMs: number;
}

function sampleQuotaAnalytics(a: QuotaAnalytics, rawFrac: number): QuotaChartSample {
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
        for (let i = 1; i < pts.length; i += 1) {
          const prev = pts[i - 1];
          const cur = pts[i];
          if (f <= cur.x) {
            const span = cur.x - prev.x;
            const t = span > 0.00001 ? (f - prev.x) / span : 0;
            value = prev.y + (cur.y - prev.y) * t;
            break;
          }
        }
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

const QUOTA_CACHE_STORAGE_KEY = 'pebble.quotaCache.v1';
const QUOTA_HIDE_ACCOUNTS_STORAGE_KEY = 'pebble.quotaHideAccounts.v1';
const QUOTA_MASK_ALPHABET = 'abcdefghjkmnpqrstuvwxyz23456789';
let quotaMemoryCache: Record<string, HarnessQuotasResponse> | null = null;

function readHideAccountsPref(): boolean {
  try {
    return window.localStorage.getItem(QUOTA_HIDE_ACCOUNTS_STORAGE_KEY) === '1';
  } catch {
    return false;
  }
}

function writeHideAccountsPref(hidden: boolean): void {
  try {
    window.localStorage.setItem(QUOTA_HIDE_ACCOUNTS_STORAGE_KEY, hidden ? '1' : '0');
  } catch {
    // ignore storage quota errors
  }
}

function randomMaskSalt(): number {
  try {
    const buf = new Uint32Array(1);
    window.crypto.getRandomValues(buf);
    return buf[0] || 1;
  } catch {
    return (Math.floor(Math.random() * 0xffffffff) >>> 0) || 1;
  }
}

function scrambleQuotaAccount(raw: string, salt: number): string {
  let state = (salt ^ 0x9e3779b9) >>> 0;
  for (let i = 0; i < raw.length; i += 1) {
    state = Math.imul(state ^ raw.charCodeAt(i), 0x01000193) >>> 0;
  }
  let out = '';
  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i];
    if (ch === '@' || ch === '.' || /\s/.test(ch)) {
      out += ch;
      continue;
    }
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    const lower = ch.toLowerCase();
    let idx = state % QUOTA_MASK_ALPHABET.length;
    if (QUOTA_MASK_ALPHABET[idx] === lower) {
      idx = (idx + 1) % QUOTA_MASK_ALPHABET.length;
    }
    out += QUOTA_MASK_ALPHABET[idx];
  }
  return out;
}

function readQuotaCache(): Record<string, HarnessQuotasResponse> {
  if (quotaMemoryCache) return quotaMemoryCache;
  try {
    const raw = window.localStorage.getItem(QUOTA_CACHE_STORAGE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw) as Record<string, HarnessQuotasResponse>;
      if (parsed && typeof parsed === 'object') {
        quotaMemoryCache = parsed;
        return parsed;
      }
    }
  } catch {
    // ignore storage errors
  }
  quotaMemoryCache = {};
  return quotaMemoryCache;
}

function writeQuotaCache(next: Record<string, HarnessQuotasResponse>): void {
  quotaMemoryCache = next;
  try {
    window.localStorage.setItem(QUOTA_CACHE_STORAGE_KEY, JSON.stringify(next));
  } catch {
    // ignore storage quota errors
  }
}

function formatDurationShort(minsInput: number, t: (k: string, vars?: Record<string, string | number>) => string): string {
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

function formatResetTime(iso: string | undefined, lang: ResolvedLang, t: (k: string, vars?: Record<string, string | number>) => string): string {
  if (!iso) return '';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return '';
  const diffMs = dt.getTime() - Date.now();
  const rel = diffMs > 0 ? formatDurationShort(diffMs / 60000, t) : '';
  const formatted = formatShortMonthDayTime24(dt, lang);
  return rel ? `${rel} · ${formatted}` : formatted;
}

function formatCredits(c: QuotaCreditBalance, t: (k: string) => string): string {
  if (c.unlimited) return t('quotaUnlimited');
  const cur = c.currency ? `${c.currency} ` : '';
  if (typeof c.used === 'number' && typeof c.limit === 'number') {
    return `${cur}${c.used.toFixed(2)} / ${c.limit.toFixed(2)}`;
  }
  if (typeof c.balance === 'number') {
    return `${cur}${c.balance.toFixed(2)}`;
  }
  if (c.displayValue) return c.displayValue;
  return '—';
}

function formatUsd(v: number): string {
  if (v >= 100) return `$${Math.round(v)}`;
  if (v >= 10) return `$${v.toFixed(0)}`;
  return `$${v.toFixed(1)}`;
}

function inferWindowMinutes(b: QuotaBucket): number {
  if (typeof b.windowMinutes === 'number' && b.windowMinutes > 0) return b.windowMinutes;
  const w = (b.window || '').toLowerCase().trim();
  const l = (b.label || '').toLowerCase().trim();
  if (w === '5h' || w === '5_hour' || l.includes('5-hour') || l.includes('five hour')) return 300;
  if (w === 'weekly' || w === '7d' || l.includes('weekly') || l.includes('7-day')) return 10080;
  if (w === 'monthly' || w === '30d' || l.includes('monthly')) return 43200;
  if (w === 'daily' || w === '24h' || l.includes('daily')) return 1440;
  return 10080;
}

function estimateWindowApiRefUsd(harnessId: string, plan: string | undefined, groupName: string, windowMinutes: number): number {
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

function computeBucketAnalytics(
  b: QuotaBucket,
  harnessId: string,
  plan: string | undefined,
  groupName: string,
  t: (k: string, vars?: Record<string, string | number>) => string,
): QuotaAnalytics | null {
  if (b.disabled || typeof b.remainingPercent !== 'number') return null;
  const rem = Math.max(0, Math.min(100, b.remainingPercent));
  const used = Math.max(0, Math.min(100, 100 - rem));
  const windowMinutes = inferWindowMinutes(b);
  const windowMs = windowMinutes * 60000;
  const nowMs = Date.now();

  let cycleEndMs = nowMs + windowMs * 0.5;
  if (b.resetAt) {
    const parsed = Date.parse(b.resetAt);
    if (!Number.isNaN(parsed)) cycleEndMs = parsed;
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
  if (Array.isArray(b.history) && b.history.length > 0) {
    for (const h of b.history) {
      const ts = Date.parse(h.ts);
      if (Number.isNaN(ts)) continue;
      const fx = Math.max(0.005, Math.min(elapsedFrac, (ts - cycleStartMs) / windowMs));
      const fy = Math.max(0, Math.min(100, h.remainingPercent));
      const prev = pts[pts.length - 1];
      if (fx - prev.x >= 0.005 || Math.abs(fy - prev.y) >= 0.5) {
        pts.push({ x: fx, y: fy });
      }
    }
  }
  const last = pts[pts.length - 1];
  if (Math.abs(elapsedFrac - last.x) > 0.005 || Math.abs(rem - last.y) > 0.2) {
    pts.push({ x: elapsedFrac, y: rem });
  } else {
    pts[pts.length - 1] = { x: elapsedFrac, y: rem };
  }

  return {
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
}

function bucketTone(b: QuotaBucket): 'disabled' | 'low' | 'warn' | 'ok' {
  if (b.disabled) return 'disabled';
  const rem = typeof b.remainingPercent === 'number' ? b.remainingPercent : 100;
  if (rem <= 10) return 'low';
  if (rem <= 30) return 'warn';
  return 'ok';
}

const PebbleMark: React.FC<{ className?: string }> = ({ className }) => (
  <svg className={className} viewBox="0 0 20 16" width="14" height="11" aria-hidden="true">
    <path
      d="M10.4 1.2C15.1 1.2 18.8 3.9 18.8 8.3C18.8 12.6 15.2 14.9 9.7 14.9C4.4 14.9 1.2 12.3 1.2 8.2C1.2 3.8 5.2 1.2 10.4 1.2Z"
      fill="currentColor"
    />
  </svg>
);

interface BucketChartProps {
  analytics: QuotaAnalytics;
  tone: 'disabled' | 'low' | 'warn' | 'ok';
  lang: ResolvedLang;
  t: (k: string, vars?: Record<string, string | number>) => string;
}

const QuotaBurnChart: React.FC<BucketChartProps> = ({ analytics, tone, lang, t }) => {
  const [hoverFrac, setHoverFrac] = useState<number | null>(null);
  const w = 320;
  const h = 120;
  const padT = 8;
  const padB = 8;
  const plotH = h - padT - padB;

  const toX = (f: number) => Math.max(0, Math.min(1, f)) * w;
  const toY = (pct: number) => padT + (1 - Math.max(0, Math.min(100, pct)) / 100) * plotH;
  const toYPct = (pct: number) => (toY(pct) / h) * 100;

  const linePath = analytics.points
    .map((pt, i) => `${i === 0 ? 'M' : 'L'}${toX(pt.x).toFixed(1)},${toY(pt.y).toFixed(1)}`)
    .join(' ');
  const lastPt = analytics.points[analytics.points.length - 1];
  const areaPath = `${linePath} L${toX(lastPt.x).toFixed(1)},${toY(0).toFixed(1)} L${toX(0).toFixed(1)},${toY(0).toFixed(1)} Z`;

  const projEndX = toX(analytics.depleteFrac);
  const projEndY = analytics.willExhaustEarly
    ? toY(0)
    : toY(Math.max(0, 100 - (analytics.used / Math.max(0.02, analytics.elapsedFrac))));

  const sample = hoverFrac !== null ? sampleQuotaAnalytics(analytics, hoverFrac) : null;
  const sampleTimeStr = sample ? formatShortMonthDayTime24(new Date(sample.timeMs), lang) : '';
  const samplePct = sample ? Math.round(sample.valuePct) : 0;
  const samplePace = sample ? Math.round(sample.uniformPct) : 0;
  const activeTone = sample && sample.isProjected && analytics.willExhaustEarly ? 'warn' : tone;

  const updatePointer = (e: React.PointerEvent<HTMLDivElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    if (rect.width <= 0) return;
    const f = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    setHoverFrac(f);
  };

  const nowLabelPct = Math.max(12, Math.min(88, analytics.elapsedFrac * 100));

  return (
    <div className="quota-chart-inner">
      <div className="quota-chart-head">
        <div className="quota-chart-legend">
          <span className={`quota-legend-item ${tone}`}>
            <span className={`quota-legend-swatch solid ${tone}`} aria-hidden="true" />
            {t('quotaChartActual')}
          </span>
          <span className="quota-legend-item uniform">
            <span className="quota-legend-swatch dashed" aria-hidden="true" />
            {t('quotaChartUniform')}
          </span>
        </div>
        <div className="quota-chart-readout">
          {sample ? (
            <span className={`quota-chart-sample ${activeTone}`}>
              {`${sampleTimeStr} · ${sample.isProjected ? t('quotaChartEstPct', { pct: samplePct }) : `${samplePct}%`} · ${t('quotaChartPacePct', { pct: samplePace })}`}
            </span>
          ) : (
            <span className="quota-chart-hover-hint">{t('quotaChartHoverHint')}</span>
          )}
        </div>
      </div>

      <div className="quota-chart-body">
        <div className="quota-chart-yaxis" aria-hidden="true">
          <span>100%</span>
          <span>50%</span>
          <span>0%</span>
        </div>
        <div
          className="quota-chart-plot"
          onPointerEnter={updatePointer}
          onPointerMove={updatePointer}
          onPointerDown={updatePointer}
          onPointerLeave={() => setHoverFrac(null)}
          onPointerCancel={() => setHoverFrac(null)}
        >
          <svg className="quota-chart-svg" viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" role="img" aria-label={t('quotaChartActual')}>
            <line className="quota-chart-grid" vectorEffect="non-scaling-stroke" x1={0} y1={toY(100)} x2={w} y2={toY(100)} />
            <line className="quota-chart-grid" vectorEffect="non-scaling-stroke" x1={0} y1={toY(50)} x2={w} y2={toY(50)} />
            <line className="quota-chart-axis" vectorEffect="non-scaling-stroke" x1={0} y1={toY(0)} x2={w} y2={toY(0)} />
            <line className="quota-chart-now" vectorEffect="non-scaling-stroke" x1={toX(analytics.elapsedFrac)} y1={toY(100)} x2={toX(analytics.elapsedFrac)} y2={toY(0)} />
            <line className="quota-chart-uniform" vectorEffect="non-scaling-stroke" x1={toX(0)} y1={toY(100)} x2={toX(1)} y2={toY(0)} />
            {analytics.rem > 0.5 && analytics.elapsedFrac < 0.99 && (
              <line
                className={`quota-chart-proj ${analytics.willExhaustEarly ? 'warn' : tone}`}
                vectorEffect="non-scaling-stroke"
                x1={toX(lastPt.x)}
                y1={toY(lastPt.y)}
                x2={projEndX}
                y2={projEndY}
              />
            )}
            <path className={`quota-chart-area ${tone}`} d={areaPath} />
            <path className={`quota-chart-line ${tone}`} vectorEffect="non-scaling-stroke" d={linePath} />
          </svg>

          <span
            className={`quota-chart-marker ${tone}`}
            style={{ left: `${lastPt.x * 100}%`, top: `${toYPct(lastPt.y)}%` }}
            aria-hidden="true"
          />
          {analytics.willExhaustEarly && analytics.rem > 0.5 && (
            <span
              className="quota-chart-marker deplete"
              style={{ left: `${analytics.depleteFrac * 100}%`, top: `${toYPct(0)}%` }}
              aria-hidden="true"
            />
          )}

          {sample && (
            <>
              <span
                className="quota-chart-crosshair"
                style={{ left: `${sample.frac * 100}%` }}
                aria-hidden="true"
              />
              <span
                className="quota-chart-marker pace"
                style={{ left: `${sample.frac * 100}%`, top: `${toYPct(sample.uniformPct)}%` }}
                aria-hidden="true"
              />
              <span
                className={`quota-chart-marker active ${activeTone}`}
                style={{ left: `${sample.frac * 100}%`, top: `${toYPct(sample.valuePct)}%` }}
                aria-hidden="true"
              />
            </>
          )}
        </div>
      </div>

      <div className="quota-chart-ticks">
        <span>{t('quotaChartStart')}</span>
        <span className="quota-chart-tick-now" style={{ left: `${nowLabelPct}%` }}>{t('quotaChartNow')}</span>
        <span>{t('quotaChartReset')}</span>
      </div>
    </div>
  );
};

export const QuotaTab: React.FC<QuotaTabProps> = ({ active, selfHostId, selfDeviceName, nodes, clusterRefreshSeq = 0, lang, onToast, onOpenModels }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [byNode, setByNode] = useState<Record<string, HarnessQuotasResponse>>(() => ({ ...readQuotaCache() }));
  const [clusterStatus, setClusterStatus] = useState<ClusterStatus | null>(null);
  const [nodeErrors, setNodeErrors] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [expandedMap, setExpandedMap] = useState<Record<string, boolean>>({});
  const [pinnedBuckets, setPinnedBuckets] = useState<Record<string, boolean>>({});
  const [hideAccounts, setHideAccounts] = useState<boolean>(() => readHideAccountsPref());
  const [maskSalt, setMaskSalt] = useState<number>(() => randomMaskSalt());

  const toggleHideAccounts = useCallback(() => {
    setHideAccounts((prev) => {
      const next = !prev;
      if (next) setMaskSalt(randomMaskSalt());
      writeHideAccountsPref(next);
      return next;
    });
  }, []);

  const renderAccount = useCallback((raw: string) => (hideAccounts ? scrambleQuotaAccount(raw, maskSalt) : raw), [hideAccounts, maskSalt]);

  useEffect(() => {
    if (!active) return;
    let cancelled = false;
    void api<ClusterStatus>('/api/cluster/status')
      .then((st) => {
        if (!cancelled) setClusterStatus(st);
      })
      .catch(() => {
        // ignore cluster status probe failures; fallback to nodes + selfHostId
      });
    return () => {
      cancelled = true;
    };
  }, [active, clusterRefreshSeq]);

  const buildMachines = useCallback(
    (cs: ClusterStatus | null): QuotaMachineTarget[] => {
      const byId = new Map<string, QuotaMachineTarget>();
      const appendTarget = (rawId: string | undefined, rawName: string | undefined) => {
        const id = (rawId || '').trim();
        if (!id) return;
        const key = id.toLowerCase();
        if (byId.has(key)) return;
        const name = (rawName || '').trim() || byNode[id]?.peerName || id;
        byId.set(key, { peerId: id, name });
      };
      for (const peer of cs?.peers || []) {
        if (!peer.online || peer.isClientDevice || peer.scheduleMode === 'client_only') continue;
        appendTarget(peer.id, peer.name);
      }
      for (const host of cs?.hosts || []) {
        if (!host.online || host.priorityTier === 'client_only') continue;
        appendTarget(host.hostId, host.name);
      }
      for (const n of nodes) {
        if (!n.connected || !n.id) continue;
        appendTarget(n.id, n.name);
      }
      if (selfHostId && !byId.has(selfHostId.toLowerCase())) {
        const selfHost = cs?.hosts?.find((h) => h.hostId.toLowerCase() === selfHostId.toLowerCase());
        const selfPeer = cs?.peers?.find((p) => p.id.toLowerCase() === selfHostId.toLowerCase());
        const selfNode = nodes.find((n) => n.id.toLowerCase() === selfHostId.toLowerCase());
        appendTarget(selfHostId, selfHost?.name || selfPeer?.name || selfNode?.name || selfDeviceName || byNode[selfHostId]?.peerName || selfHostId);
      }
      return Array.from(byId.values()).sort((a, b) => (a.name || a.peerId).localeCompare(b.name || b.peerId));
    },
    [nodes, selfHostId, selfDeviceName, byNode],
  );

  const machines = useMemo<QuotaMachineTarget[]>(() => buildMachines(clusterStatus), [buildMachines, clusterStatus]);

  const loadAll = useCallback(async (fresh = false) => {
    let effectiveCluster = clusterStatus;
    if (fresh) {
      try {
        effectiveCluster = await api<ClusterStatus>('/api/cluster/status');
        setClusterStatus(effectiveCluster);
      } catch {
        // keep last known clusterStatus
      }
    }
    const targets = buildMachines(effectiveCluster);
    if (targets.length === 0) return;
    const hasAnyCached = targets.some((m) => Boolean(readQuotaCache()[m.peerId]));
    if (fresh) {
      setRefreshing(true);
    } else if (!hasAnyCached) {
      setLoading(true);
    }
    try {
      const results = await Promise.allSettled(
        targets.map(async (m) => {
          const params = new URLSearchParams();
          if (fresh) params.set('fresh', '1');
          params.set('peerId', m.peerId);
          const resp = await api<HarnessQuotasResponse>(`/api/harnesses/quota?${params.toString()}`);
          return { machine: m, resp };
        }),
      );
      const nextCache: Record<string, HarnessQuotasResponse> = { ...readQuotaCache() };
      const nextErrors: Record<string, string> = {};
      let firstErr = '';
      for (let i = 0; i < results.length; i += 1) {
        const res = results[i];
        const m = targets[i];
        if (res.status === 'fulfilled') {
          nextCache[m.peerId] = res.value.resp;
        } else {
          const msg = res.reason instanceof Error ? res.reason.message : String(res.reason);
          if (msg !== 'unauthorized') {
            nextErrors[m.peerId] = msg;
            if (!firstErr) firstErr = msg;
          }
        }
      }
      writeQuotaCache(nextCache);
      setByNode(nextCache);
      setNodeErrors(nextErrors);
      if (fresh && firstErr) {
        onToast(firstErr);
      }
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  }, [buildMachines, clusterStatus, onToast]);

  const machinesSig = useMemo(() => machines.map((m) => m.peerId).join(','), [machines]);
  const loadAllRef = useRef(loadAll);
  loadAllRef.current = loadAll;

  useEffect(() => {
    if (!active || !machinesSig) return;
    void loadAllRef.current(false);
  }, [active, machinesSig]);

  const latestFetchedAt = useMemo(() => {
    let best = '';
    let bestMs = 0;
    for (const m of machines) {
      const ts = byNode[m.peerId]?.fetchedAt;
      if (!ts) continue;
      const ms = Date.parse(ts);
      if (!Number.isNaN(ms) && ms > bestMs) {
        bestMs = ms;
        best = ts;
      }
    }
    return best;
  }, [machines, byNode]);

  const updatedText = useMemo(() => {
    if (!latestFetchedAt) return '';
    const dt = new Date(latestFetchedAt);
    if (Number.isNaN(dt.getTime())) return '';
    return formatClockTimeWithSeconds24(dt, lang);
  }, [latestFetchedAt, lang]);

  const machineViews = useMemo(() => {
    return machines.map((m) => {
      const resp = byNode[m.peerId];
      const quotas = resp?.quotas || [];
      const liveQuotas = quotas.filter((q) => q.installed && q.status === 'ok');
      const issueQuotas = quotas.filter((q) => q.installed && (q.status === 'needs_login' || q.status === 'error'));
      const accounts = Array.from(
        new Set(
          liveQuotas
            .map((q) => (q.account || '').trim())
            .filter(Boolean),
        ),
      );
      const err = nodeErrors[m.peerId] || '';
      return {
        machine: m,
        resp,
        liveQuotas,
        issueQuotas,
        accounts,
        err,
        hasContent: liveQuotas.length > 0 || issueQuotas.length > 0 || Boolean(err),
      };
    });
  }, [machines, byNode, nodeErrors]);

  const visibleMachines = useMemo(() => {
    return machineViews.filter((mv) => mv.hasContent || !mv.resp);
  }, [machineViews]);

  const allLoadedEmpty = useMemo(() => {
    return !loading && machineViews.length > 0 && machineViews.every((mv) => Boolean(mv.resp) && !mv.hasContent);
  }, [loading, machineViews]);

  const firstPeerId = visibleMachines[0]?.machine.peerId || machines[0]?.peerId || '';

  const isExpanded = useCallback((m: QuotaMachineTarget): boolean => {
    if (Object.prototype.hasOwnProperty.call(expandedMap, m.peerId)) {
      return Boolean(expandedMap[m.peerId]);
    }
    return m.peerId === firstPeerId;
  }, [expandedMap, firstPeerId]);

  const toggleMachine = useCallback((m: QuotaMachineTarget) => {
    setExpandedMap((prev) => {
      const cur = Object.prototype.hasOwnProperty.call(prev, m.peerId) ? Boolean(prev[m.peerId]) : m.peerId === firstPeerId;
      return { ...prev, [m.peerId]: !cur };
    });
  }, [firstPeerId]);

  const toggleBucketPin = useCallback((key: string) => {
    setPinnedBuckets((prev) => ({ ...prev, [key]: !prev[key] }));
  }, []);

  const statusMeta = (q: HarnessQuota): { label: string; tone: 'ok' | 'warn' | 'bad' | 'muted' } => {
    switch (q.status) {
      case 'ok':
        return { label: t('quotaStatusReady'), tone: 'ok' };
      case 'needs_login':
        return { label: t('quotaStatusNeedsLogin'), tone: 'warn' };
      case 'error':
        return { label: t('quotaStatusError'), tone: 'bad' };
      default:
        return { label: t('quotaStatusUnsupported'), tone: 'muted' };
    }
  };

  return (
    <div className="quota-page">
      <div className="set-group">
        <div className="quota-toolbar">
          <div className="quota-toolbar-left">
            <p className="quota-intro">{t('quotaIntro')}</p>
            <div className="quota-toolbar-sub">
              {updatedText && <span className="quota-updated">{t('quotaUpdatedAt', { time: updatedText })}</span>}
              <span className="quota-hint">{t('quotaChartToggleHint')}</span>
            </div>
          </div>
          <div className="quota-toolbar-acts">
            <button
              type="button"
              className="btn quota-icon-btn"
              aria-label={t(hideAccounts ? 'quotaShowAccounts' : 'quotaHideAccounts')}
              aria-pressed={hideAccounts}
              title={t(hideAccounts ? 'quotaShowAccounts' : 'quotaHideAccounts')}
              onClick={toggleHideAccounts}
            >
              {hideAccounts ? (
                <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7Z" />
                  <circle cx="12" cy="12" r="3" />
                </svg>
              ) : (
                <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="M9.88 9.88A3 3 0 0 0 14.12 14.12" />
                  <path d="M10.73 5.08A10.43 10.43 0 0 1 12 5c6.5 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68" />
                  <path d="M6.61 6.61A13.53 13.53 0 0 0 2 12s3.5 7 10 7a9.74 9.74 0 0 0 5.39-1.61" />
                  <line x1="2" y1="2" x2="22" y2="22" />
                </svg>
              )}
            </button>
            <button
              type="button"
              className="btn"
              disabled={loading || refreshing}
              onClick={() => void loadAll(true)}
            >
              {refreshing ? t('quotaRefreshing') : t('quotaRefresh')}
            </button>
          </div>
        </div>
      </div>

      {loading && visibleMachines.every((mv) => !mv.resp) && (
        <div className="set-group">
          <div className="set-card">
            <div className="quota-empty">{t('quotaLoading')}</div>
          </div>
        </div>
      )}

      {allLoadedEmpty && (
        <div className="set-group">
          <div className="set-card">
            <div className="quota-empty">{t('quotaEmpty')}</div>
            {onOpenModels && (
              <div className="quota-empty-acts">
                <button type="button" className="btn" onClick={onOpenModels}>
                  {t('quotaOpenModels')}
                </button>
              </div>
            )}
          </div>
        </div>
      )}

      {!allLoadedEmpty && visibleMachines.map((mv) => {
        if (!mv.resp && loading) return null;
        const expanded = isExpanded(mv.machine);
        return (
          <div key={mv.machine.peerId} className="set-group quota-machine-group">
            <div className="set-card quota-machine-card">
              <button
                type="button"
                className="quota-machine-hd"
                aria-expanded={expanded}
                onClick={() => toggleMachine(mv.machine)}
              >
                <span className={`quota-machine-chev${expanded ? ' open' : ''}`} aria-hidden="true">
                  <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M6 4l4 4-4 4" />
                  </svg>
                </span>
                <PebbleMark className="quota-pebble-mark" />
                <span className="quota-machine-title">
                  <span className="quota-machine-name">{mv.machine.name}</span>
                  {mv.accounts.length > 0 && (
                    <span
                      className={`quota-machine-accounts${hideAccounts ? ' is-masked' : ''}`}
                      aria-label={hideAccounts ? t('quotaAccountHidden') : undefined}
                    >
                      {mv.accounts.map((acct) => renderAccount(acct)).join(' · ')}
                    </span>
                  )}
                </span>
                <span className="quota-machine-statuses">
                  {mv.liveQuotas.length > 0 && (
                    <span className="quota-status ok">
                      <span className="quota-status-dot" aria-hidden="true" />
                      {t('quotaLiveCount', { count: mv.liveQuotas.length })}
                    </span>
                  )}
                  {mv.issueQuotas.length > 0 && (
                    <span className="quota-status warn">
                      <span className="quota-status-dot" aria-hidden="true" />
                      {t('quotaIssueCount', { count: mv.issueQuotas.length })}
                    </span>
                  )}
                  {mv.err && (
                    <span className="quota-status bad">
                      <span className="quota-status-dot" aria-hidden="true" />
                      {t('quotaStatusError')}
                    </span>
                  )}
                </span>
              </button>

              {expanded && (
                <div className="quota-machine-body">
                  {mv.err && <div className="quota-error">{mv.err}</div>}
                  {!mv.resp && !mv.err && <div className="quota-empty">{t('quotaLoading')}</div>}

                  {mv.liveQuotas.map((q) => {
                    const accountText = (q.account || '').trim();
                    return (
                      <div key={q.harnessId} className="quota-engine-block">
                        <div className="quota-card-hd">
                          <div className="quota-card-title">
                            <span className="quota-harness-name">{q.label || q.harnessId}</span>
                            {q.plan && <span className="quota-plan-text">{q.plan}</span>}
                            {accountText && (
                              <span
                                className={`quota-account-text${hideAccounts ? ' is-masked' : ''}`}
                                title={hideAccounts ? t('quotaAccountHidden') : `${t('quotaAccountLabel')}: ${accountText}`}
                                aria-label={hideAccounts ? t('quotaAccountHidden') : undefined}
                              >
                                {renderAccount(accountText)}
                              </span>
                            )}
                          </div>
                          <span className="quota-status ok">
                            <span className="quota-status-dot" aria-hidden="true" />
                            {t('quotaStatusReady')}
                          </span>
                        </div>

                        {(q.groups || []).map((g, gi) => (
                          <div key={g.id || `${q.harnessId}-g-${gi}`} className="quota-group">
                            {(q.groups!.length > 1 || g.description) && (
                              <div className="quota-group-hd">
                                <span className="quota-group-name">{g.name}</span>
                                {g.description && <span className="quota-group-desc">{g.description}</span>}
                              </div>
                            )}

                            <div className="quota-buckets">
                              {g.buckets.map((b, bi) => {
                                const tone = bucketTone(b);
                                const rem = typeof b.remainingPercent === 'number' ? Math.max(0, Math.min(100, Math.round(b.remainingPercent))) : 0;
                                const resetText = formatResetTime(b.resetAt, lang, t);
                                const analytics = computeBucketAnalytics(b, q.harnessId, q.plan, g.name, t);
                                const bucketKey = `${mv.machine.peerId}:${q.harnessId}:${g.id || gi}:${b.id || bi}`;
                                const chartOpen = Boolean(analytics) && Boolean(pinnedBuckets[bucketKey]);
                                return (
                                  <div
                                    key={b.id || `${q.harnessId}-b-${bi}`}
                                    className={`quota-bucket${analytics ? ' has-chart' : ''}${chartOpen ? ' is-open' : ''}`}
                                  >
                                    {analytics ? (
                                      <button
                                        type="button"
                                        className="quota-bucket-hit"
                                        aria-expanded={chartOpen}
                                        onClick={() => toggleBucketPin(bucketKey)}
                                      >
                                        <span className="quota-bucket-row">
                                          <span className="quota-bucket-label">{b.label}</span>
                                          <span className="quota-bucket-val-wrap">
                                            <span className={`quota-bucket-val ${tone}`}>
                                              {t('quotaRemaining', { pct: rem })}
                                            </span>
                                            <span className={`quota-bucket-chev${chartOpen ? ' open' : ''}`} aria-hidden="true">
                                              <svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
                                                <path d="M6 4l4 4-4 4" />
                                              </svg>
                                            </span>
                                          </span>
                                        </span>
                                        <span className="quota-bar-track" aria-hidden="true">
                                          <span
                                            className={`quota-bar-fill ${tone}`}
                                            style={{ width: `${rem}%` }}
                                          />
                                        </span>
                                        <span className="quota-bucket-meta-row">
                                          <span className="quota-bucket-meta">
                                            {resetText ? t('quotaResetAt', { time: resetText }) : ''}
                                          </span>
                                          <span className="quota-bucket-summary">
                                            {`${analytics.depleteEtaText} · ${t('quotaApiEstimate', { amount: formatUsd(analytics.apiProjectedUsd) })}`}
                                          </span>
                                        </span>
                                      </button>
                                    ) : (
                                      <div className="quota-bucket-static">
                                        <div className="quota-bucket-row">
                                          <span className="quota-bucket-label">{b.label}</span>
                                          <span className={`quota-bucket-val ${tone}`}>
                                            {b.disabled ? t('quotaDisabled') : t('quotaRemaining', { pct: rem })}
                                          </span>
                                        </div>
                                        <div className="quota-bar-track" aria-hidden="true">
                                          <div
                                            className={`quota-bar-fill ${tone}`}
                                            style={{ width: `${b.disabled ? 0 : rem}%` }}
                                          />
                                        </div>
                                        {resetText && (
                                          <div className="quota-bucket-meta">{t('quotaResetAt', { time: resetText })}</div>
                                        )}
                                      </div>
                                    )}

                                    {analytics && (
                                      <div className={`quota-chart-collapse${chartOpen ? ' open' : ''}`} data-pebble-motion="">
                                        <div className="quota-chart-clip">
                                          <QuotaBurnChart analytics={analytics} tone={tone} lang={lang} t={t} />
                                        </div>
                                      </div>
                                    )}
                                  </div>
                                );
                              })}
                            </div>
                          </div>
                        ))}

                        {q.credits && (
                          <div className="quota-credits-row">
                            <span className="quota-credits-label">{t('quotaCreditsLabel')}</span>
                            <span className="quota-credits-val">{formatCredits(q.credits, t)}</span>
                          </div>
                        )}
                      </div>
                    );
                  })}

                  {mv.issueQuotas.length > 0 && (
                    <div className="quota-issue-list">
                      {mv.issueQuotas.map((q) => {
                        const meta = statusMeta(q);
                        return (
                          <div key={q.harnessId} className="quota-other-row">
                            <div className="quota-other-main">
                              <span className="quota-harness-name">{q.label || q.harnessId}</span>
                              {q.account && (
                                <span
                                  className={`quota-account-text${hideAccounts ? ' is-masked' : ''}`}
                                  aria-label={hideAccounts ? t('quotaAccountHidden') : undefined}
                                >
                                  {renderAccount(q.account)}
                                </span>
                              )}
                              {q.status === 'error' && q.error && <span className="quota-other-err">{q.error}</span>}
                            </div>
                            <span className={`quota-status ${meta.tone}`}>
                              <span className="quota-status-dot" aria-hidden="true" />
                              {meta.label}
                            </span>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              )}
            </div>
          </div>
        );
      })}
    </div>
  );
};
