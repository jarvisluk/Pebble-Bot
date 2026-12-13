import React, { useCallback, useEffect, useRef, useState } from 'react';
import type {
  ContextRotationDiagnostic,
  ContextRotationRecord,
  ContextStatsSummary,
  ResolvedLang,
} from '../../types';
import { fetchContextStats } from '../../lib/api';
import {
  clampPercent,
  formatDurationSec,
  formatTokenCount,
  rotationReasonKey,
  ttlSourceKey,
} from '../../lib/contextStats';
import { translate } from '../../lib/i18n';
import { formatShortTime } from '../../lib/theme';

interface ContextStatsCardProps {
  active: boolean;
  lang: ResolvedLang;
}

export const ContextStatsCard: React.FC<ContextStatsCardProps> = ({ active, lang }) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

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

  const loadStats = useCallback(async () => {
    setLoading(true);
    try {
      const data = await fetchContextStats({ days: 30, limit: 20 });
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
    void loadStats();
  }, [active, loadStats]);

  const reasonLabel = (reason?: string): string => {
    const key = rotationReasonKey(reason);
    if (key) return t(key);
    return reason || t('ctxRotCleanStart');
  };

  const formatDiagnostic = (d: ContextRotationDiagnostic): string => {
    const pct = clampPercent(d.rate) ?? 0;
    const count = d.count ?? 0;
    const tokens = formatTokenCount(d.tokens);
    switch (d.code) {
      case 'warm_too_late':
        return t('ctxDiagWarmTooLate', { count, pct });
      case 'premature_rotations':
        return t('ctxDiagPremature', { count });
      case 'missed_cold_turns':
        return t('ctxDiagMissedCold', { count, tokens });
      case 'negative_savings':
        return t('ctxDiagNegativeSavings', { count });
      case 'high_recall_after_rotate':
        return t('ctxDiagHighRecall', { count, pct });
      case 'healthy':
        return t('ctxDiagHealthy');
      default:
        return d.code;
    }
  };

  const hitPct =
    stats && stats.cacheEvalCount > 0 ? clampPercent(stats.totalCacheHitRate) : null;
  const kpiHitRate = hitPct !== null ? `${hitPct}%` : '—';
  const kpiRotations = stats ? String(stats.rotationCount) : '—';
  const kpiAvgCtx =
    stats && stats.avgFirstTurnContextTokens > 0
      ? formatTokenCount(stats.avgFirstTurnContextTokens)
      : '—';
  const kpiSaved = stats
    ? stats.totalSavedTokens > 0
      ? formatTokenCount(stats.totalSavedTokens)
      : stats.totalSavedTokens < 0
        ? `-${formatTokenCount(Math.abs(stats.totalSavedTokens))}`
        : '0'
    : '—';

  const warmActions = stats?.warmActionCount ?? 0;
  const warmLate = stats?.warmTooLateCount ?? 0;
  const warmHitPct = warmActions > 0 ? clampPercent(stats?.warmHitRate) : null;
  const kpiWarmHit = warmHitPct !== null ? `${warmHitPct}%` : '—';
  const missedCold = stats?.missedColdTurns ?? 0;
  const kpiMissedCold = stats
    ? missedCold > 0
      ? `${missedCold} (${formatTokenCount(stats.missedColdTokens)})`
      : '0'
    : '—';
  const prematureCount = stats?.prematureRotationCount ?? 0;
  const kpiPremature = stats ? String(prematureCount) : '—';
  const recallPct =
    stats && stats.rotationCount > 0 ? clampPercent(stats.postRotationRecallRate) : null;
  const kpiPostRecall = recallPct !== null ? `${recallPct}%` : '—';
  const diagnostics: ContextRotationDiagnostic[] = Array.isArray(stats?.diagnostics)
    ? stats.diagnostics
    : [];

  const rotations: ContextRotationRecord[] = Array.isArray(stats?.recentRotations)
    ? stats.recentRotations
    : [];

  return (
    <section id="sContextStatsCard" className="set-card">
      <div className="set-card-hd">
        <h2>{t('ctxStatsTitle')}</h2>
        <button
          type="button"
          id="sContextStatsRefresh"
          className="mp"
          disabled={loading}
          onClick={() => void loadStats()}
        >
          {loading ? t('loading') : t('ctxStatsRefresh')}
        </button>
      </div>
      <p className="set-card-desc">{t('ctxStatsDesc', { days: stats?.days || 30 })}</p>

      <div className="ctx-kpi-grid">
        <div className="ctx-kpi">
          <b className="ctx-kpi-val">{kpiHitRate}</b>
          <span className="ctx-kpi-lbl">{t('ctxStatsKpiHitRate')}</span>
        </div>
        <div className="ctx-kpi">
          <b className="ctx-kpi-val">{kpiRotations}</b>
          <span className="ctx-kpi-lbl">{t('ctxStatsKpiRotations')}</span>
        </div>
        <div className="ctx-kpi">
          <b className="ctx-kpi-val">{kpiAvgCtx}</b>
          <span className="ctx-kpi-lbl">{t('ctxStatsKpiAvgContext')}</span>
        </div>
        <div className="ctx-kpi">
          <b className="ctx-kpi-val">{kpiSaved}</b>
          <span className="ctx-kpi-lbl">{t('ctxStatsKpiSaved')}</span>
        </div>
        <div className="ctx-kpi">
          <b className={`ctx-kpi-val${warmLate > 0 ? ' is-warn' : ''}`}>{kpiWarmHit}</b>
          <span className="ctx-kpi-lbl">{t('ctxStatsKpiWarmHit')}</span>
        </div>
        <div className="ctx-kpi">
          <b className={`ctx-kpi-val${missedCold >= 2 ? ' is-warn' : ''}`}>{kpiMissedCold}</b>
          <span className="ctx-kpi-lbl">{t('ctxStatsKpiMissedCold')}</span>
        </div>
        <div className="ctx-kpi">
          <b className={`ctx-kpi-val${prematureCount > 0 ? ' is-warn' : ''}`}>{kpiPremature}</b>
          <span className="ctx-kpi-lbl">{t('ctxStatsKpiPremature')}</span>
        </div>
        <div className="ctx-kpi">
          <b className="ctx-kpi-val">{kpiPostRecall}</b>
          <span className="ctx-kpi-lbl">{t('ctxStatsKpiPostRecall')}</span>
        </div>
      </div>

      {diagnostics.length > 0 && (
        <div className="ctx-diag-list">
          {diagnostics.map((d) => (
            <div key={d.code} className={`ctx-diag-item is-${d.severity}`}>
              {formatDiagnostic(d)}
            </div>
          ))}
        </div>
      )}

      <div className="set-subsec-hd">
        <h3>{t('ctxStatsRecentTitle')}</h3>
      </div>

      {rotations.length === 0 ? (
        <div className="set-card-desc">
          {loading && !stats ? t('loading') : t('ctxStatsRecentEmpty')}
        </div>
      ) : (
        <div className="ctx-rot-list">
          {rotations.map((r) => {
            const isAutoCompact = r.reason === 'auto_compact';
            const fromText = formatTokenCount(r.prevContextTokens);
            const hasAfter = r.actualFirstTurnContextTokens > 0;
            const tokenRangeText = isAutoCompact
              ? hasAfter
                ? `${fromText} → ${formatTokenCount(r.actualFirstTurnContextTokens)}`
                : fromText
              : `${fromText} → ${hasAfter ? formatTokenCount(r.actualFirstTurnContextTokens) : `~${formatTokenCount(r.estSeedTokens)}`}`;
            const modelMeta = [r.harness, r.model].filter(Boolean).join(' · ');
            const timeText = formatShortTime(r.createdAt, lang);
            const srcKey = ttlSourceKey(r.ttlSource);
            return (
              <div key={r.id} className="ctx-rot-item">
                <div className="ctx-rot-top">
                  <div className="ctx-rot-id-group">
                    <span className="ctx-rot-bot">{r.botId}</span>
                    <span className="mp">{reasonLabel(r.reason)}</span>
                    {r.warmHit === true && <span className="mp ok">{t('ctxRotWarmHit')}</span>}
                    {r.warmHit === false && <span className="mp warn">{t('ctxRotWarmLate')}</span>}
                    {r.recalledAfter && <span className="mp">{t('ctxRotRecalled')}</span>}
                    {srcKey && <span className="mp">{t(srcKey)}</span>}
                  </div>
                  <div className="ctx-rot-nums">
                    <span className="ctx-rot-tokens">{tokenRangeText}</span>
                    {r.savedTokens > 0 && (
                      <span className="mp ctx-rot-saved">
                        -{formatTokenCount(r.savedTokens)}
                      </span>
                    )}
                    {timeText && <span className="ctx-rot-time">{timeText}</span>}
                  </div>
                </div>
                {isAutoCompact ? (
                  modelMeta && (
                    <div className="ctx-rot-meta">
                      <span>{modelMeta}</span>
                    </div>
                  )
                ) : (
                  <div className="ctx-rot-meta">
                    <span>
                      {t('ctxRotIdleTtl', {
                        idle: formatDurationSec(r.idleSec),
                        ttl: formatDurationSec(r.effectiveTtlSec),
                      })}
                    </span>
                    <span>
                      {t('ctxRotSeedMeta', {
                        msgs: r.seedMessages,
                        chars: formatTokenCount(r.seedChars),
                      })}
                    </span>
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
