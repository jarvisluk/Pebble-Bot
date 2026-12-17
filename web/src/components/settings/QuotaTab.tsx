import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type { HarnessQuota, HarnessQuotasResponse, NodeInfo, QuotaBucket, QuotaCreditBalance, ResolvedLang } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { formatClockTimeWithSeconds24, formatShortMonthDayTime24 } from '../../lib/theme';

interface QuotaTabProps {
  active: boolean;
  selfHostId?: string;
  selfDeviceName?: string;
  nodes: NodeInfo[];
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onOpenModels?: () => void;
}

interface QuotaMachineTarget {
  peerId: string;
  name: string;
}

const QUOTA_CACHE_STORAGE_KEY = 'pebble.quotaCache.v1';
let quotaMemoryCache: Record<string, HarnessQuotasResponse> | null = null;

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
  const absMins = Math.max(0, Math.round(diffMs / 60000));
  let rel = '';
  if (diffMs > 0) {
    if (absMins < 60) {
      rel = t('quotaRelMin', { m: absMins });
    } else if (absMins < 1440) {
      const h = Math.floor(absMins / 60);
      const m = absMins % 60;
      rel = m > 0 ? t('quotaRelHourMin', { h, m }) : t('quotaRelHour', { h });
    } else {
      const d = Math.floor(absMins / 1440);
      const h = Math.floor((absMins % 1440) / 60);
      rel = h > 0 ? t('quotaRelDayHour', { d, h }) : t('quotaRelDay', { d });
    }
  }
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

export const QuotaTab: React.FC<QuotaTabProps> = ({ active, selfHostId, selfDeviceName, nodes, lang, onToast, onOpenModels }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [byNode, setByNode] = useState<Record<string, HarnessQuotasResponse>>(() => ({ ...readQuotaCache() }));
  const [nodeErrors, setNodeErrors] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [expandedMap, setExpandedMap] = useState<Record<string, boolean>>({});

  const machines = useMemo<QuotaMachineTarget[]>(() => {
    const byId = new Map<string, QuotaMachineTarget>();
    for (const n of nodes) {
      if (!n.connected || !n.id) continue;
      const key = n.id.toLowerCase();
      if (byId.has(key)) continue;
      byId.set(key, {
        peerId: n.id,
        name: n.name || byNode[n.id]?.peerName || n.id,
      });
    }
    if (selfHostId && !byId.has(selfHostId.toLowerCase())) {
      const selfNode = nodes.find((n) => n.id.toLowerCase() === selfHostId.toLowerCase());
      byId.set(selfHostId.toLowerCase(), {
        peerId: selfHostId,
        name: selfNode?.name || selfDeviceName || byNode[selfHostId]?.peerName || selfHostId,
      });
    }
    return Array.from(byId.values()).sort((a, b) => (a.name || a.peerId).localeCompare(b.name || b.peerId));
  }, [nodes, selfHostId, selfDeviceName, byNode]);

  const loadAll = useCallback(async (fresh = false) => {
    if (machines.length === 0) return;
    const hasAnyCached = machines.some((m) => Boolean(readQuotaCache()[m.peerId]));
    if (fresh) {
      setRefreshing(true);
    } else if (!hasAnyCached) {
      setLoading(true);
    }
    try {
      const results = await Promise.allSettled(
        machines.map(async (m) => {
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
        const m = machines[i];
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
  }, [machines, onToast]);

  useEffect(() => {
    if (!active) return;
    void loadAll(false);
  }, [active, loadAll]);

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
      const err = nodeErrors[m.peerId] || '';
      return {
        machine: m,
        resp,
        liveQuotas,
        issueQuotas,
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

  const statusMeta = (q: HarnessQuota): { label: string; cls: string } => {
    switch (q.status) {
      case 'ok':
        return { label: t('quotaStatusReady'), cls: 'quota-pill ok' };
      case 'needs_login':
        return { label: t('quotaStatusNeedsLogin'), cls: 'quota-pill warn' };
      case 'error':
        return { label: t('quotaStatusError'), cls: 'quota-pill bad' };
      default:
        return { label: t('quotaStatusUnsupported'), cls: 'quota-pill muted' };
    }
  };

  return (
    <div className="quota-page">
      <div className="set-group">
        <div className="quota-toolbar">
          <div className="quota-toolbar-left">
            <p className="quota-intro">{t('quotaIntro')}</p>
            {updatedText && <span className="quota-updated">{t('quotaUpdatedAt', { time: updatedText })}</span>}
          </div>
          <div className="quota-toolbar-acts">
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
                <span className="quota-machine-title">
                  <span className="quota-machine-name">{mv.machine.name}</span>
                </span>
                <span className="quota-machine-badges">
                  {mv.liveQuotas.length > 0 && (
                    <span className="quota-pill ok">{t('quotaLiveCount', { count: mv.liveQuotas.length })}</span>
                  )}
                  {mv.issueQuotas.length > 0 && (
                    <span className="quota-pill warn">{t('quotaIssueCount', { count: mv.issueQuotas.length })}</span>
                  )}
                  {mv.err && (
                    <span className="quota-pill bad">{t('quotaStatusError')}</span>
                  )}
                </span>
              </button>

              {expanded && (
                <div className="quota-machine-body">
                  {mv.err && <div className="quota-error">{mv.err}</div>}
                  {!mv.resp && !mv.err && <div className="quota-empty">{t('quotaLoading')}</div>}

                  {mv.liveQuotas.map((q) => (
                    <div key={q.harnessId} className="quota-engine-block">
                      <div className="quota-card-hd">
                        <div className="quota-card-title">
                          <span className="quota-harness-name">{q.label || q.harnessId}</span>
                          {q.plan && <span className="quota-plan-badge">{q.plan}</span>}
                        </div>
                        <span className="quota-pill ok">{t('quotaStatusReady')}</span>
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
                            {g.buckets.map((b) => {
                              const tone = bucketTone(b);
                              const rem = typeof b.remainingPercent === 'number' ? Math.max(0, Math.min(100, Math.round(b.remainingPercent))) : 0;
                              const resetStr = formatResetTime(b.resetAt, lang, t);
                              return (
                                <div key={b.id || b.label} className="quota-bucket">
                                  <div className="quota-bucket-row">
                                    <span className="quota-bucket-label">{b.label}</span>
                                    <span className={`quota-bucket-val ${tone}`}>
                                      {b.disabled ? t('quotaDisabled') : t('quotaRemaining', { pct: rem })}
                                    </span>
                                  </div>
                                  <div className="quota-bar-track" aria-hidden="true">
                                    <div className={`quota-bar-fill ${tone}`} style={{ width: `${b.disabled ? 0 : rem}%` }} />
                                  </div>
                                  {resetStr && (
                                    <div className="quota-bucket-meta">{t('quotaResetAt', { time: resetStr })}</div>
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
                  ))}

                  {mv.issueQuotas.length > 0 && (
                    <div className="quota-issue-list">
                      {mv.issueQuotas.map((q) => {
                        const st = statusMeta(q);
                        return (
                          <div key={q.harnessId} className="quota-other-row">
                            <div className="quota-other-main">
                              <span className="quota-harness-name">{q.label || q.harnessId}</span>
                              {q.error && q.status === 'error' && <span className="quota-other-err">{q.error}</span>}
                            </div>
                            <span className={st.cls}>{st.label}</span>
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
