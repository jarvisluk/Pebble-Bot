import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ClusterStatus, HarnessQuotasResponse, NodeInfo, QuotaBucket, QuotaCreditBalance, ResolvedLang } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { formatClockTimeWithSeconds24, formatShortMonthDayTime24 } from '../../lib/theme';
import {
  computeBucketAnalytics,
  formatDurationShort,
  formatUsd,
  sampleQuotaAnalytics,
  type QuotaAnalytics,
} from '../../lib/quotaAnalytics';
import { buildQuotaAccountView, type QuotaMachineInput } from '../../lib/quotaDedup';
import { ContextStatsCard } from './ContextStatsCard';
import { QuotaAlertsCard } from './QuotaAlertsCard';

export type QuotaSubTab = 'buckets' | 'stats';

interface QuotaTabProps {
  active: boolean;
  embedded?: boolean;
  subTab?: QuotaSubTab;
  onSubTabChange?: (sub: QuotaSubTab) => void;
  selfHostId?: string;
  selfDeviceName?: string;
  nodes: NodeInfo[];
  clusterRefreshSeq?: number;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onOpenModels?: () => void;
  onOpenNotifications?: () => void;
}

interface QuotaMachineTarget {
  peerId: string;
  name: string;
  offline: boolean;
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

function bucketTone(b: QuotaBucket): 'disabled' | 'low' | 'warn' | 'ok' {
  if (b.disabled) return 'disabled';
  const rem = typeof b.remainingPercent === 'number' ? b.remainingPercent : 100;
  if (rem <= 10) return 'low';
  if (rem <= 30) return 'warn';
  return 'ok';
}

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

export const QuotaTab: React.FC<QuotaTabProps> = ({ active, embedded = false, subTab: controlledSubTab, onSubTabChange, selfHostId, selfDeviceName, nodes, clusterRefreshSeq = 0, lang, onToast, onOpenModels, onOpenNotifications }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [localSubTab, setLocalSubTab] = useState<QuotaSubTab>('buckets');
  const subTab = controlledSubTab ?? localSubTab;
  const setSubTab = (next: QuotaSubTab) => {
    setLocalSubTab(next);
    onSubTabChange?.(next);
  };
  const [byNode, setByNode] = useState<Record<string, HarnessQuotasResponse>>(() => ({ ...readQuotaCache() }));
  const [clusterStatus, setClusterStatus] = useState<ClusterStatus | null>(null);
  const [nodeErrors, setNodeErrors] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [issuesExpanded, setIssuesExpanded] = useState(false);
  const [pinnedBuckets, setPinnedBuckets] = useState<Record<string, boolean>>({});
  const [alertAliases, setAlertAliases] = useState<Record<string, string>>({});
  const [alertAliasesLoaded, setAlertAliasesLoaded] = useState(false);
  const [hideAccounts, setHideAccounts] = useState<boolean>(() => readHideAccountsPref());
  const [maskSalt, setMaskSalt] = useState<number>(() => randomMaskSalt());

  const handleAccountAliasesChange = useCallback((next: Record<string, string>) => {
    setAlertAliases(next);
    setAlertAliasesLoaded(true);
  }, []);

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
      const appendTarget = (rawId: string | undefined, rawName: string | undefined, offline: boolean) => {
        const id = (rawId || '').trim();
        if (!id) return;
        const key = id.toLowerCase();
        const existing = byId.get(key);
        if (existing) {
          if (existing.offline && !offline) {
            byId.set(key, { ...existing, offline: false });
          }
          return;
        }
        const name = (rawName || '').trim() || byNode[id]?.peerName || id;
        byId.set(key, { peerId: id, name, offline });
      };
      // Pass 1: online machines first so dual-reported entries always mark online.
      for (const peer of cs?.peers || []) {
        if (!peer.online || peer.isClientDevice || peer.scheduleMode === 'client_only') continue;
        appendTarget(peer.id, peer.name, false);
      }
      for (const host of cs?.hosts || []) {
        if (!host.online || host.priorityTier === 'client_only') continue;
        appendTarget(host.hostId, host.name, false);
      }
      for (const n of nodes) {
        if (!n.connected || !n.id) continue;
        appendTarget(n.id, n.name, false);
      }
      if (selfHostId && !byId.has(selfHostId.toLowerCase())) {
        const selfHost = cs?.hosts?.find((h) => h.hostId.toLowerCase() === selfHostId.toLowerCase());
        const selfPeer = cs?.peers?.find((p) => p.id.toLowerCase() === selfHostId.toLowerCase());
        const selfNode = nodes.find((n) => n.id.toLowerCase() === selfHostId.toLowerCase());
        appendTarget(selfHostId, selfHost?.name || selfPeer?.name || selfNode?.name || selfDeviceName || byNode[selfHostId]?.peerName || selfHostId, false);
      }
      // Pass 2: offline hosts/peers so accounts bound to offline hosts remain visible (greyed out).
      for (const peer of cs?.peers || []) {
        if (peer.online || peer.isClientDevice || peer.scheduleMode === 'client_only') continue;
        appendTarget(peer.id, peer.name, true);
      }
      for (const host of cs?.hosts || []) {
        if (host.online || host.priorityTier === 'client_only') continue;
        appendTarget(host.hostId, host.name, true);
      }
      for (const n of nodes) {
        if (n.connected || !n.id) continue;
        appendTarget(n.id, n.name, true);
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
    const allTargets = buildMachines(effectiveCluster);
    const targets = allTargets.filter((m) => !m.offline);
    if (targets.length === 0) return;
    const hasAnyCached = allTargets.some((m) => Boolean(readQuotaCache()[m.peerId]));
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

  const machinesSig = useMemo(() => machines.map((m) => `${m.peerId}:${m.offline ? '0' : '1'}`).join(','), [machines]);
  const loadAllRef = useRef(loadAll);
  loadAllRef.current = loadAll;

  useEffect(() => {
    if (!active || !machinesSig) return;
    void loadAllRef.current(false);
  }, [active, machinesSig]);

  const effectiveAccountAliases = useMemo<Record<string, string>>(() => {
    if (alertAliasesLoaded) return alertAliases;
    const merged: Record<string, string> = {};
    for (const m of machines) {
      const respAliases = byNode[m.peerId]?.accountAliases;
      if (respAliases) {
        Object.assign(merged, respAliases);
      }
    }
    return merged;
  }, [alertAliases, alertAliasesLoaded, machines, byNode]);

  const accountView = useMemo(() => {
    const inputs: QuotaMachineInput[] = machines.map((m) => ({
      peerId: m.peerId,
      name: m.name,
      offline: m.offline,
      resp: byNode[m.peerId],
      error: m.offline ? undefined : nodeErrors[m.peerId],
    }));
    return buildQuotaAccountView(inputs, effectiveAccountAliases);
  }, [machines, byNode, nodeErrors, effectiveAccountAliases]);

  const updatedText = useMemo(() => {
    if (!accountView.latestFetchedAt) return '';
    const dt = new Date(accountView.latestFetchedAt);
    if (Number.isNaN(dt.getTime())) return '';
    return formatClockTimeWithSeconds24(dt, lang);
  }, [accountView.latestFetchedAt, lang]);

  const toggleBucketPin = useCallback((key: string) => {
    setPinnedBuckets((prev) => ({ ...prev, [key]: !prev[key] }));
  }, []);

  const issueStatusMeta = (status: string): { label: string; tone: 'ok' | 'warn' | 'bad' | 'muted' } => {
    switch (status) {
      case 'ok':
        return { label: t('quotaStatusReady'), tone: 'ok' };
      case 'needs_login':
        return { label: t('quotaStatusNeedsLogin'), tone: 'warn' };
      case 'error':
      case 'node_error':
        return { label: t('quotaStatusError'), tone: 'bad' };
      default:
        return { label: t('quotaStatusUnsupported'), tone: 'muted' };
    }
  };

  return (
    <div className="quota-page">
      {!embedded && (
        <div className="set-sub-bar" role="tablist" aria-label={t('tabQuota')}>
          <button
            type="button"
            id="sQuotaSubBuckets"
            role="tab"
            aria-selected={subTab === 'buckets'}
            className={`set-sub-btn${subTab === 'buckets' ? ' on' : ''}`}
            onClick={() => setSubTab('buckets')}
          >
            {t('quotaSubBuckets')}
          </button>
          <button
            type="button"
            id="sQuotaSubStats"
            role="tab"
            aria-selected={subTab === 'stats'}
            className={`set-sub-btn${subTab === 'stats' ? ' on' : ''}`}
            onClick={() => setSubTab('stats')}
          >
            {t('quotaSubStats')}
          </button>
        </div>
      )}

      {!embedded && subTab === 'stats' ? (
        <ContextStatsCard active={active && subTab === 'stats'} lang={lang} />
      ) : (
        <>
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

      <QuotaAlertsCard
        lang={lang}
        aliasTargets={accountView.aliasTargets}
        onAccountAliasesChange={handleAccountAliasesChange}
        onToast={onToast}
        onOpenNotifications={onOpenNotifications}
      />

      {loading && accountView.cards.length === 0 && accountView.bottomIssues.length === 0 && (
        <div className="set-group">
          <div className="set-card">
            <div className="quota-empty">{t('quotaLoading')}</div>
          </div>
        </div>
      )}

      {!loading && accountView.allLoadedEmpty && (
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

      {accountView.cards.map((card) => {
        const q = card.quota;
        const sharedNames = card.devices.map((d) => d.peerName).join(', ');
        const isHostOffline = Boolean(card.allOffline);
        const offlineHostLabel = (card.offlineHostNames || []).join(', ');
        return (
          <div key={card.key} className="set-group quota-account-group">
            <div className={`set-card quota-account-card${isHostOffline ? ' is-host-offline' : ''}`}>
              <div className="quota-card-hd">
                <div className="quota-card-title">
                  <span className="quota-harness-name">{card.label}</span>
                  {card.plan && <span className="quota-plan-text">{card.plan}</span>}
                  {card.accountDisplay && (
                    <span
                      className={`quota-account-text${hideAccounts && card.maskableAccount ? ' is-masked' : ''}`}
                      title={hideAccounts && card.maskableAccount ? t('quotaAccountHidden') : `${t('quotaAccountLabel')}: ${card.accountDisplay}`}
                      aria-label={hideAccounts && card.maskableAccount ? t('quotaAccountHidden') : undefined}
                    >
                      {card.maskableAccount ? renderAccount(card.accountDisplay) : card.accountDisplay}
                    </span>
                  )}
                  {!card.accountDisplay && card.sourceHostName && (
                    <span className="quota-source-host">{card.sourceHostName}</span>
                  )}
                </div>
                <div className="quota-card-meta">
                  {card.devices.length > 1 && (
                    <span
                      className="quota-shared-badge"
                      title={t('quotaSharedDevicesTooltip', { devices: sharedNames })}
                    >
                      {t('quotaSharedDevices', { count: card.devices.length })}
                    </span>
                  )}
                  {isHostOffline ? (
                    <span className="quota-status muted" title={offlineHostLabel}>
                      <span className="quota-status-dot" aria-hidden="true" />
                      {t('quotaHostOffline', { host: offlineHostLabel })}
                    </span>
                  ) : (
                    <span className="quota-status ok">
                      <span className="quota-status-dot" aria-hidden="true" />
                      {t('quotaStatusReady')}
                    </span>
                  )}
                </div>
              </div>

              {(q.groups || []).map((g, gi) => (
                <div key={g.id || `${card.key}-g-${gi}`} className="quota-group">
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
                      const analytics = computeBucketAnalytics(b, card.harnessId, card.plan, g.name, t);
                      const bucketKey = `${card.key}:${g.id || gi}:${b.id || bi}`;
                      const chartOpen = Boolean(analytics) && Boolean(pinnedBuckets[bucketKey]);
                      return (
                        <div
                          key={b.id || `${card.key}-b-${bi}`}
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

              {card.partialIssues.length > 0 && (
                <div className="quota-partial-issues">
                  {card.partialIssues.map((issue, idx) => {
                    const meta = issueStatusMeta(issue.status);
                    return (
                      <div key={`${issue.peerId}:${issue.harnessId}:${idx}`} className="quota-partial-issue-row">
                        <span className="quota-partial-issue-main">
                          <span className={`quota-status-dot quota-dot-${meta.tone}`} aria-hidden="true" />
                          <span className="quota-partial-issue-host">{issue.peerName}</span>
                          {issue.status === 'error' && issue.error && (
                            <span className="quota-partial-issue-err">{issue.error}</span>
                          )}
                        </span>
                        <span className={`quota-status ${meta.tone}`}>{meta.label}</span>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>
        );
      })}

      {accountView.bottomIssues.length > 0 && (
        <div className="set-group quota-issues-group">
          <div className="set-card quota-issues-card">
            <button
              type="button"
              className="quota-issues-hd"
              aria-expanded={issuesExpanded}
              onClick={() => setIssuesExpanded((prev) => !prev)}
            >
              <span className="quota-issues-summary">
                <span
                  className={`quota-status-dot quota-dot-${accountView.bottomIssuesSummary.allNeedsLogin ? 'warn' : 'bad'}`}
                  aria-hidden="true"
                />
                <span className="quota-issues-summary-text">
                  {t(
                    accountView.bottomIssuesSummary.allNeedsLogin
                      ? 'quotaIssuesNeedsLoginSummary'
                      : 'quotaIssuesSummary',
                    { count: accountView.bottomIssuesSummary.uniqueDeviceCount },
                  )}
                </span>
              </span>
              <span className="quota-issues-toggle">
                <span>{t(issuesExpanded ? 'quotaIssuesHide' : 'quotaIssuesShow')}</span>
                <span className={`quota-issues-chev${issuesExpanded ? ' open' : ''}`} aria-hidden="true">
                  <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M6 4l4 4-4 4" />
                  </svg>
                </span>
              </span>
            </button>

            {issuesExpanded && (
              <div className="quota-issues-body">
                {accountView.bottomIssues.map((issue, idx) => {
                  const meta = issueStatusMeta(issue.status);
                  return (
                    <div key={`${issue.peerId}:${issue.harnessId || 'node'}:${idx}`} className="quota-issue-row">
                      <div className="quota-other-main">
                        <div className="quota-issue-title-row">
                          <span className="quota-issue-host">{issue.peerName}</span>
                          {issue.harnessLabel && (
                            <span className="quota-issue-engine">{issue.harnessLabel}</span>
                          )}
                        </div>
                        {issue.account && (
                          <span
                            className={`quota-account-text${hideAccounts ? ' is-masked' : ''}`}
                            aria-label={hideAccounts ? t('quotaAccountHidden') : undefined}
                          >
                            {renderAccount(issue.account)}
                          </span>
                        )}
                        {issue.error && <span className="quota-other-err">{issue.error}</span>}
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
        </div>
      )}
        </>
      )}
    </div>
  );
};
