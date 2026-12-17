import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type { HarnessQuota, HarnessQuotasResponse, NodeInfo, QuotaBucket, QuotaCreditBalance, ResolvedLang } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';

interface QuotaTabProps {
  active: boolean;
  selfHostId?: string;
  nodes: NodeInfo[];
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onOpenModels?: () => void;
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
  const formatted = dt.toLocaleString(lang === 'zh-CN' ? 'zh-CN' : 'en-US', {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  });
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

export const QuotaTab: React.FC<QuotaTabProps> = ({ active, selfHostId, nodes, lang, onToast, onOpenModels }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [selectedPeerId, setSelectedPeerId] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [data, setData] = useState<HarnessQuotasResponse | null>(null);
  const [error, setError] = useState('');

  const onlineNodes = useMemo(() => nodes.filter((n) => n.connected || (selfHostId && n.id === selfHostId)), [nodes, selfHostId]);

  const loadQuotas = useCallback(async (fresh = false, peerId = selectedPeerId) => {
    if (fresh) {
      setRefreshing(true);
    } else {
      setLoading(true);
    }
    setError('');
    try {
      const params = new URLSearchParams();
      if (fresh) params.set('fresh', '1');
      if (peerId) params.set('peerId', peerId);
      const qs = params.toString();
      const resp = await api<HarnessQuotasResponse>(`/api/harnesses/quota${qs ? `?${qs}` : ''}`);
      setData(resp);
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      if (msg !== 'unauthorized') {
        setError(msg);
        if (fresh) onToast(msg);
      }
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  }, [selectedPeerId, onToast]);

  useEffect(() => {
    if (!active) return;
    void loadQuotas(false, selectedPeerId);
  }, [active, selectedPeerId, loadQuotas]);

  const quotas = data?.quotas || [];
  const liveQuotas = useMemo(() => quotas.filter((q) => q.installed && q.status === 'ok'), [quotas]);
  const otherInstalled = useMemo(() => quotas.filter((q) => q.installed && q.status !== 'ok'), [quotas]);
  const notInstalledCount = useMemo(() => quotas.filter((q) => !q.installed).length, [quotas]);

  const updatedText = useMemo(() => {
    if (!data?.fetchedAt) return '';
    const dt = new Date(data.fetchedAt);
    if (Number.isNaN(dt.getTime())) return '';
    return dt.toLocaleTimeString(lang === 'zh-CN' ? 'zh-CN' : 'en-US', {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    });
  }, [data?.fetchedAt, lang]);

  const statusMeta = (q: HarnessQuota): { label: string; cls: string } => {
    switch (q.status) {
      case 'ok':
        return { label: t('quotaStatusReady'), cls: 'quota-pill ok' };
      case 'needs_login':
        return { label: t('quotaStatusNeedsLogin'), cls: 'quota-pill warn' };
      case 'api_key':
        return { label: t('quotaStatusApiKey'), cls: 'quota-pill muted' };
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
            {onlineNodes.length > 1 && (
              <select
                className="quota-peer-select"
                aria-label={t('quotaDeviceLabel')}
                value={selectedPeerId}
                onChange={(e) => setSelectedPeerId(e.target.value)}
              >
                {onlineNodes.map((n) => (
                  <option key={n.id} value={selfHostId && n.id === selfHostId ? '' : n.id}>
                    {n.name || n.id}
                  </option>
                ))}
              </select>
            )}
            <button
              type="button"
              className="btn"
              disabled={loading || refreshing}
              onClick={() => void loadQuotas(true, selectedPeerId)}
            >
              {refreshing ? t('quotaRefreshing') : t('quotaRefresh')}
            </button>
          </div>
        </div>
      </div>

      {error && (
        <div className="set-group">
          <div className="set-card">
            <div className="quota-error">{error}</div>
          </div>
        </div>
      )}

      {loading && !data && (
        <div className="set-group">
          <div className="set-card">
            <div className="quota-empty">{t('quotaLoading')}</div>
          </div>
        </div>
      )}

      {!loading && data && liveQuotas.length === 0 && otherInstalled.length === 0 && (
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

      {liveQuotas.length > 0 && (
        <div className="set-group">
          <div className="set-group-title">{t('quotaLiveSection')}</div>
          <div className="quota-cards">
            {liveQuotas.map((q) => (
              <div key={q.harnessId} className="set-card quota-card">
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
          </div>
        </div>
      )}

      {otherInstalled.length > 0 && (
        <div className="set-group">
          <div className="set-group-title">{t('quotaOtherSection')}</div>
          <div className="set-card quota-other-list">
            {otherInstalled.map((q) => {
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
        </div>
      )}

      {notInstalledCount > 0 && (
        <div className="quota-footer">
          <span>{t('quotaNotInstalledCount', { count: notInstalledCount })}</span>
          {onOpenModels && (
            <button type="button" className="quota-link-btn" onClick={onOpenModels}>
              {t('quotaOpenModels')}
            </button>
          )}
        </div>
      )}
    </div>
  );
};
