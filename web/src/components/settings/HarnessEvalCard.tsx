import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  ContextStatsSummary,
  HarnessCacheEval,
  ResolvedLang,
  SettingsData,
} from '../../types';
import { fetchContextStats } from '../../lib/api';
import { clampPercent, formatDurationSec, formatTokenCount } from '../../lib/contextStats';
import { translate } from '../../lib/i18n';

interface HarnessEvalCardProps {
  active: boolean;
  settings: SettingsData | null;
  lang: ResolvedLang;
}

const WINDOW_OPTIONS: Array<{ days: number; key: string }> = [
  { days: 7, key: 'harnessEvalDays7' },
  { days: 30, key: 'harnessEvalDays30' },
  { days: 90, key: 'harnessEvalDays90' },
];

function overallBadgeClass(health: string): string {
  if (health === 'good') return 'mp ok';
  if (health === 'warn') return 'mp warn';
  if (health === 'critical') return 'mp bad';
  return 'mp';
}

function overallBadgeKey(health: string): string {
  if (health === 'good') return 'harnessEvalHealthGood';
  if (health === 'warn') return 'harnessEvalHealthWarn';
  if (health === 'critical') return 'harnessEvalHealthCritical';
  return 'harnessEvalHealthNoData';
}

function startupToneClass(health: string): string {
  if (health === 'good') return 'heval-tone-ok';
  if (health === 'heavy') return 'heval-tone-warn';
  if (health === 'critical') return 'heval-tone-bad';
  return 'heval-tone-mute';
}

function startupLabelKey(health: string): string {
  if (health === 'good') return 'harnessEvalStartupGood';
  if (health === 'heavy') return 'harnessEvalStartupHeavy';
  if (health === 'critical') return 'harnessEvalStartupCritical';
  return 'harnessEvalHealthNoData';
}

function cacheToneClass(health: string): string {
  if (health === 'good') return 'heval-tone-ok';
  if (health === 'low') return 'heval-tone-warn';
  if (health === 'critical') return 'heval-tone-bad';
  return 'heval-tone-mute';
}

function cacheLabelKey(health: string): string {
  if (health === 'good') return 'harnessEvalCacheGood';
  if (health === 'low') return 'harnessEvalCacheLow';
  if (health === 'critical') return 'harnessEvalCacheCritical';
  return 'harnessEvalHealthNoData';
}

function cacheBarClass(health: string): string {
  if (health === 'good') return 'heval-bar-fill is-ok';
  if (health === 'low') return 'heval-bar-fill is-warn';
  if (health === 'critical') return 'heval-bar-fill is-bad';
  return 'heval-bar-fill';
}

export const HarnessEvalCard: React.FC<HarnessEvalCardProps> = ({
  active,
  settings,
  lang,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const [days, setDays] = useState(30);
  const [stats, setStats] = useState<ContextStatsSummary | null>(null);
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState('');
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const loadStats = useCallback(async (targetDays: number) => {
    setLoading(true);
    try {
      const data = await fetchContextStats({ days: targetDays, limit: 20 });
      if (!mountedRef.current) return;
      setStats(data);
      setErr('');
    } catch (e) {
      if (!mountedRef.current) return;
      if (e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      if (mountedRef.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!active) return;
    void loadStats(days);
  }, [active, days, loadStats]);

  const harnessLabels = useMemo(() => {
    const map = new Map<string, string>();
    for (const h of settings?.harnesses || []) {
      map.set(h.id.trim().toLowerCase(), h.label || h.id);
    }
    return map;
  }, [settings]);

  const evals: HarnessCacheEval[] = Array.isArray(stats?.harnessEvaluations)
    ? stats.harnessEvaluations
    : [];

  const platChars = stats?.platformPromptChars ?? 0;
  const platTokens = stats?.platformPromptEstTokens ?? 0;

  return (
    <section id="sHarnessEvalCard" className="set-card">
      <div className="set-card-hd">
        <h2>{t('harnessEvalTitle')}</h2>
        <div className="heval-hd-acts">
          <div className="heval-win-group" role="group" aria-label={t('harnessEvalTitle')}>
            {WINDOW_OPTIONS.map((opt) => (
              <button
                key={opt.days}
                type="button"
                className={days === opt.days ? 'mp go' : 'mp'}
                aria-pressed={days === opt.days}
                disabled={loading && days === opt.days}
                onClick={() => setDays(opt.days)}
              >
                {t(opt.key)}
              </button>
            ))}
          </div>
          <button
            type="button"
            id="sHarnessEvalRefresh"
            className="mp"
            disabled={loading}
            onClick={() => void loadStats(days)}
          >
            {loading ? t('loading') : t('ctxStatsRefresh')}
          </button>
        </div>
      </div>

      <p className="set-card-desc">
        {t('harnessEvalDesc', { days: stats?.days || days })}
      </p>
      {platTokens > 0 && (
        <p className="heval-base-line">
          {t('harnessEvalPlatformBase', {
            tokens: formatTokenCount(platTokens),
            chars: platChars,
          })}
        </p>
      )}

      {evals.length === 0 ? (
        <div className="set-card-desc">
          {loading && !stats ? t('loading') : t('harnessEvalEmpty')}
        </div>
      ) : (
        <div className="heval-list">
          {evals.map((ev) => {
            const label = harnessLabels.get(ev.harness.toLowerCase()) || ev.harness;
            const hasStartup = ev.firstTurnCount > 0 && ev.avgFirstTurnTokens > 0;
            const hasWarm = ev.warmTurnCount > 0;
            const hasPassive = ev.passiveEvalCount > 0;
            const effectiveHitRate = hasWarm ? ev.avgCacheHitRate : hasPassive ? ev.passiveHitRate : -1;
            const hitPct = effectiveHitRate >= 0 ? clampPercent(effectiveHitRate) : null;
            const showHeavyHint = ev.startupHealth === 'heavy' || ev.startupHealth === 'critical';
            const showLowCacheHint = ev.cacheHealth === 'low' || ev.cacheHealth === 'critical';

            return (
              <div key={ev.harness} className="heval-item">
                <div className="heval-item-hd">
                  <div className="heval-item-title">
                    <span className="heval-name">{label}</span>
                    {label.toLowerCase() !== ev.harness.toLowerCase() && (
                      <span className="heval-id">{ev.harness}</span>
                    )}
                  </div>
                  <span className={overallBadgeClass(ev.overallHealth)}>
                    {t(overallBadgeKey(ev.overallHealth))}
                  </span>
                </div>

                <div className="heval-metrics">
                  <div className="heval-metric-box">
                    <div className="heval-metric-top">
                      <span className="heval-metric-lbl">{t('harnessEvalStartupLabel')}</span>
                      <span className={`heval-metric-tag ${startupToneClass(ev.startupHealth)}`}>
                        {t(startupLabelKey(ev.startupHealth))}
                      </span>
                    </div>
                    <b className="heval-metric-val">
                      {hasStartup ? formatTokenCount(ev.avgFirstTurnTokens) : '—'}
                    </b>
                    <div className="heval-metric-meta">
                      {ev.firstTurnCount > 0 && (
                        <span>{t('harnessEvalColdTurns', { n: ev.firstTurnCount })}</span>
                      )}
                      {ev.p90FirstTurnTokens > 0 && ev.p90FirstTurnTokens !== ev.avgFirstTurnTokens && (
                        <span>
                          {t('harnessEvalP90', { tokens: formatTokenCount(ev.p90FirstTurnTokens) })}
                        </span>
                      )}
                      {ev.estBasePromptTokens > 0 && (
                        <span>
                          {t('harnessEvalBase', { tokens: formatTokenCount(ev.estBasePromptTokens) })}
                        </span>
                      )}
                      {ev.avgFirstTurnDurationMs > 0 && (
                        <span>{formatDurationSec(Math.max(1, Math.round(ev.avgFirstTurnDurationMs / 1000)))}</span>
                      )}
                    </div>
                  </div>

                  <div className="heval-metric-box">
                    <div className="heval-metric-top">
                      <span className="heval-metric-lbl">{t('harnessEvalCacheLabel')}</span>
                      <span className={`heval-metric-tag ${cacheToneClass(ev.cacheHealth)}`}>
                        {t(cacheLabelKey(ev.cacheHealth))}
                      </span>
                    </div>
                    <b className="heval-metric-val">{hitPct !== null ? `${hitPct}%` : '—'}</b>
                    {hitPct !== null && (
                      <div className="heval-bar" aria-hidden="true">
                        <div className={cacheBarClass(ev.cacheHealth)} style={{ width: `${hitPct}%` }} />
                      </div>
                    )}
                    <div className="heval-metric-meta">
                      {hasWarm && <span>{t('harnessEvalWarmTurns', { n: ev.warmTurnCount })}</span>}
                      {hasPassive && (
                        <span>
                          {t('harnessEvalPassiveObs', {
                            n: ev.passiveEvalCount,
                            rate: `${clampPercent(ev.passiveHitRate)}%`,
                          })}
                        </span>
                      )}
                      {(ev.totalCacheReadTokens > 0 || ev.totalCacheWriteTokens > 0) && (
                        <span>
                          {t('harnessEvalReadWrite', {
                            read: formatTokenCount(ev.totalCacheReadTokens),
                            write: formatTokenCount(ev.totalCacheWriteTokens),
                          })}
                        </span>
                      )}
                    </div>
                  </div>
                </div>

                {(showHeavyHint || showLowCacheHint) && (
                  <div className="heval-hints">
                    {showHeavyHint && <p className="heval-hint">{t('harnessEvalHintHeavy')}</p>}
                    {showLowCacheHint && <p className="heval-hint">{t('harnessEvalHintLowCache')}</p>}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}

      {err && <div className="msg-err">{err}</div>}
    </section>
  );
};
