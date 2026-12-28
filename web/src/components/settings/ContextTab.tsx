import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type { ConfirmOptions, ResolvedLang, SettingsData } from '../../types';
import { api } from '../../lib/api';
import { DEFAULT_CONTEXT_WINDOW_TOKENS, formatTokenCount } from '../../lib/contextStats';
import { translate } from '../../lib/i18n';
import {
  buildSessionContextSettingsPatch,
  DEFAULT_AUTO_COMPACT_THRESHOLD_PCT,
  DEFAULT_FALLBACK_TTL_SEC,
  DEFAULT_MIN_ROTATE_TOKENS,
  DEFAULT_RECENT_MESSAGES,
  DEFAULT_SEED_MAX_CHARS,
  MAX_AUTO_COMPACT_THRESHOLD_PCT,
  MAX_CONTEXT_WINDOW_TOKENS,
  MIN_AUTO_COMPACT_THRESHOLD_PCT,
  MIN_CONTEXT_WINDOW_TOKENS,
  resolveSessionContextBaseline,
} from '../../lib/sessionContextPatch';
import { CacheWindowsCard, type CacheProbeEvent } from './CacheWindowsCard';
import { ContextReceiptsCard } from './ContextReceiptsCard';

export type ContextSubTab = 'policy' | 'diagnostics';

interface ContextTabProps {
  active: boolean;
  subTab: ContextSubTab;
  onSubTabChange: (sub: ContextSubTab) => void;
  showDeveloperSettings: boolean;
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  cacheProbeEvent: CacheProbeEvent | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
  onPreloadAllModels: (list: SettingsData['harnesses'] | undefined, force?: boolean) => void;
  onDirtyChange: (dirty: boolean) => void;
  onSavingChange: (saving: boolean) => void;
  saveRef: React.MutableRefObject<(() => Promise<boolean>) | null>;
  resetRef: React.MutableRefObject<(() => void) | null>;
}

function parseStrictInt(raw: string): number {
  if (!/^-?\d+$/.test(raw)) return NaN;
  return Number.parseInt(raw, 10);
}

export const ContextTab: React.FC<ContextTabProps> = ({
  active,
  subTab,
  onSubTabChange,
  showDeveloperSettings,
  settings,
  models,
  modelNames = {},
  cacheProbeEvent,
  lang,
  onToast,
  onConfirm,
  onSettingsUpdated,
  onLoadModels,
  onPreloadAllModels,
  onDirtyChange,
  onSavingChange,
  saveRef,
  resetRef,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [scAutoRotate, setScAutoRotate] = useState(false);
  const [scPreExpiryWarmCompact, setScPreExpiryWarmCompact] = useState(false);
  const [scShowContextStats, setScShowContextStats] = useState(false);
  const [scRecentMessages, setScRecentMessages] = useState(String(DEFAULT_RECENT_MESSAGES));
  const [scMinRotateTokens, setScMinRotateTokens] = useState(String(DEFAULT_MIN_ROTATE_TOKENS));
  const [scSeedMaxChars, setScSeedMaxChars] = useState(String(DEFAULT_SEED_MAX_CHARS));
  const [scFallbackTtlSec, setScFallbackTtlSec] = useState(String(DEFAULT_FALLBACK_TTL_SEC));
  const [scContextWindowTokens, setScContextWindowTokens] = useState('');
  const [scAutoCompactThresholdPct, setScAutoCompactThresholdPct] = useState(String(DEFAULT_AUTO_COMPACT_THRESHOLD_PCT));
  const [touchedFields, setTouchedFields] = useState({
    scAutoRotate: false,
    scPreExpiryWarmCompact: false,
    scShowContextStats: false,
    scRecentMessages: false,
    scMinRotateTokens: false,
    scSeedMaxChars: false,
    scFallbackTtlSec: false,
    scContextWindowTokens: false,
    scAutoCompactThresholdPct: false,
  });
  const [clearingOverrides, setClearingOverrides] = useState(false);
  const [err, setErr] = useState('');

  const baseline = useMemo(() => resolveSessionContextBaseline(settings?.sessionContext), [settings?.sessionContext]);

  const harnessAutoRotateOverrides = useMemo(() => {
    const map = settings?.sessionContext?.harnessAutoRotate;
    if (!map) return [];
    const labels = new Map<string, string>();
    for (const h of settings?.harnesses || []) {
      if (h?.id) labels.set(h.id, h.label || h.id);
    }
    return Object.entries(map)
      .filter(([id, val]) => Boolean(id.trim()) && typeof val === 'boolean')
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([id, enabled]) => ({ id, label: labels.get(id) || id, enabled }));
  }, [settings?.sessionContext?.harnessAutoRotate, settings?.harnesses]);

  const handleToggleSwitch = useCallback(
    (field: 'autoRotate' | 'preExpiryWarmCompact' | 'showContextStats', nextVal: boolean) => {
      setErr('');
      if (field === 'autoRotate') {
        setScAutoRotate(nextVal);
        setTouchedFields((prev) => ({ ...prev, scAutoRotate: true }));
      } else if (field === 'preExpiryWarmCompact') {
        setScPreExpiryWarmCompact(nextVal);
        setTouchedFields((prev) => ({ ...prev, scPreExpiryWarmCompact: true }));
      } else {
        setScShowContextStats(nextVal);
        setTouchedFields((prev) => ({ ...prev, scShowContextStats: true }));
      }
    },
    [],
  );

  const handleClearHarnessAutoRotateOverride = useCallback(
    async (harnessId?: string) => {
      if (clearingOverrides) return;
      setClearingOverrides(true);
      setErr('');
      try {
        const remaining: Record<string, boolean> = {};
        if (harnessId) {
          for (const item of harnessAutoRotateOverrides) {
            if (item.id !== harnessId) remaining[item.id] = item.enabled;
          }
        }
        let next = await api<SettingsData>('/api/settings', {
          method: 'PUT',
          body: { sessionContext: { harnessAutoRotate: {} } },
        });
        if (Object.keys(remaining).length > 0) {
          next = await api<SettingsData>('/api/settings', {
            method: 'PUT',
            body: { sessionContext: { harnessAutoRotate: remaining } },
          });
        }
        onSettingsUpdated(next);
        onToast(t('saved'));
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          setErr(e.message);
          onToast(e.message);
        }
      } finally {
        setClearingOverrides(false);
      }
    },
    [clearingOverrides, harnessAutoRotateOverrides, onSettingsUpdated, onToast, t],
  );

  const previewThresholdTokens = useMemo(() => {
    const parsedWin = parseStrictInt(scContextWindowTokens.trim());
    const win =
      Number.isFinite(parsedWin) && parsedWin >= MIN_CONTEXT_WINDOW_TOKENS && parsedWin <= MAX_CONTEXT_WINDOW_TOKENS
        ? parsedWin
        : DEFAULT_CONTEXT_WINDOW_TOKENS;
    const parsedPct = parseStrictInt(scAutoCompactThresholdPct.trim());
    const pct =
      Number.isFinite(parsedPct) && parsedPct >= MIN_AUTO_COMPACT_THRESHOLD_PCT && parsedPct <= MAX_AUTO_COMPACT_THRESHOLD_PCT
        ? parsedPct
        : DEFAULT_AUTO_COMPACT_THRESHOLD_PCT;
    return Math.round((win * pct) / 100);
  }, [scContextWindowTokens, scAutoCompactThresholdPct]);

  const isDirty = useMemo(() => {
    if (!settings) return false;
    if (touchedFields.scAutoRotate && scAutoRotate !== baseline.scAutoRotate) return true;
    if (touchedFields.scPreExpiryWarmCompact && scPreExpiryWarmCompact !== baseline.scPreExpiryWarmCompact) return true;
    if (touchedFields.scShowContextStats && scShowContextStats !== baseline.scShowContextStats) return true;
    if (touchedFields.scRecentMessages && scRecentMessages.trim() !== baseline.scRecentMessages) return true;
    if (touchedFields.scMinRotateTokens && scMinRotateTokens.trim() !== baseline.scMinRotateTokens) return true;
    if (touchedFields.scSeedMaxChars && scSeedMaxChars.trim() !== baseline.scSeedMaxChars) return true;
    if (touchedFields.scFallbackTtlSec && scFallbackTtlSec.trim() !== baseline.scFallbackTtlSec) return true;
    if (touchedFields.scContextWindowTokens && scContextWindowTokens.trim() !== baseline.scContextWindowTokens) return true;
    if (touchedFields.scAutoCompactThresholdPct && scAutoCompactThresholdPct.trim() !== baseline.scAutoCompactThresholdPct) return true;
    return false;
  }, [
    settings,
    touchedFields,
    scAutoRotate,
    scPreExpiryWarmCompact,
    scShowContextStats,
    scRecentMessages,
    scMinRotateTokens,
    scSeedMaxChars,
    scFallbackTtlSec,
    scContextWindowTokens,
    scAutoCompactThresholdPct,
    baseline,
  ]);

  useEffect(() => {
    onDirtyChange(isDirty);
  }, [isDirty, onDirtyChange]);

  useEffect(() => {
    return () => {
      onDirtyChange(false);
      onSavingChange(false);
    };
  }, [onDirtyChange, onSavingChange]);

  const resetDrafts = useCallback(() => {
    setTouchedFields({
      scAutoRotate: false,
      scPreExpiryWarmCompact: false,
      scShowContextStats: false,
      scRecentMessages: false,
      scMinRotateTokens: false,
      scSeedMaxChars: false,
      scFallbackTtlSec: false,
      scContextWindowTokens: false,
      scAutoCompactThresholdPct: false,
    });
    setScAutoRotate(baseline.scAutoRotate);
    setScPreExpiryWarmCompact(baseline.scPreExpiryWarmCompact);
    setScShowContextStats(baseline.scShowContextStats);
    setScRecentMessages(baseline.scRecentMessages);
    setScMinRotateTokens(baseline.scMinRotateTokens);
    setScSeedMaxChars(baseline.scSeedMaxChars);
    setScFallbackTtlSec(baseline.scFallbackTtlSec);
    setScContextWindowTokens(baseline.scContextWindowTokens);
    setScAutoCompactThresholdPct(baseline.scAutoCompactThresholdPct);
    setErr('');
  }, [baseline]);

  useEffect(() => {
    if (!settings) return;
    if (!touchedFields.scAutoRotate) setScAutoRotate(baseline.scAutoRotate);
    if (!touchedFields.scPreExpiryWarmCompact) setScPreExpiryWarmCompact(baseline.scPreExpiryWarmCompact);
    if (!touchedFields.scShowContextStats) setScShowContextStats(baseline.scShowContextStats);
    if (!touchedFields.scRecentMessages) setScRecentMessages(baseline.scRecentMessages);
    if (!touchedFields.scMinRotateTokens) setScMinRotateTokens(baseline.scMinRotateTokens);
    if (!touchedFields.scSeedMaxChars) setScSeedMaxChars(baseline.scSeedMaxChars);
    if (!touchedFields.scFallbackTtlSec) setScFallbackTtlSec(baseline.scFallbackTtlSec);
    if (!touchedFields.scContextWindowTokens) setScContextWindowTokens(baseline.scContextWindowTokens);
    if (!touchedFields.scAutoCompactThresholdPct) setScAutoCompactThresholdPct(baseline.scAutoCompactThresholdPct);
  }, [settings, baseline, touchedFields]);

  useEffect(() => {
    if (!active) return;
    onPreloadAllModels(settings?.harnesses);
  }, [active, settings?.harnesses, onPreloadAllModels]);

  const saveAll = useCallback(async (): Promise<boolean> => {
    onSavingChange(true);
    setErr('');
    try {
      const built = buildSessionContextSettingsPatch(baseline, {
        scAutoRotate,
        scShowContextStats,
        scPreExpiryWarmCompact,
        scRecentMessages,
        scMinRotateTokens,
        scSeedMaxChars,
        scFallbackTtlSec,
        scContextWindowTokens,
        scAutoCompactThresholdPct,
      });
      if (!built.ok) {
        const msg = t(built.errorKey);
        setErr(msg);
        onToast(msg);
        return false;
      }
      if (Object.keys(built.patch).length > 0) {
        const next = await api<SettingsData>('/api/settings', {
          method: 'PUT',
          body: { sessionContext: built.patch },
        });
        onSettingsUpdated(next);
      }
      setTouchedFields({
        scAutoRotate: false,
        scPreExpiryWarmCompact: false,
        scShowContextStats: false,
        scRecentMessages: false,
        scMinRotateTokens: false,
        scSeedMaxChars: false,
        scFallbackTtlSec: false,
        scContextWindowTokens: false,
        scAutoCompactThresholdPct: false,
      });
      onToast(t('saved'));
      return true;
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
        onToast(e.message);
      }
      return false;
    } finally {
      onSavingChange(false);
    }
  }, [
    onSavingChange,
    scAutoRotate,
    scPreExpiryWarmCompact,
    scShowContextStats,
    scRecentMessages,
    scMinRotateTokens,
    scSeedMaxChars,
    scFallbackTtlSec,
    scContextWindowTokens,
    scAutoCompactThresholdPct,
    baseline,
    onSettingsUpdated,
    onToast,
    t,
  ]);

  useEffect(() => {
    saveRef.current = saveAll;
    resetRef.current = resetDrafts;
    return () => {
      saveRef.current = null;
      resetRef.current = null;
    };
  }, [saveRef, resetRef, saveAll, resetDrafts]);

  const canShowDiagnosticsSubTab = showDeveloperSettings || subTab === 'diagnostics';
  const showDiagnostics = subTab === 'diagnostics' && canShowDiagnosticsSubTab;

  return (
    <div id="sTabContext" className="tab-pane tab-anim">
      {canShowDiagnosticsSubTab && (
        <div className="set-sub-bar" role="tablist" aria-label={t('tabContext')}>
          <button
            type="button"
            id="sCtxSubPolicy"
            role="tab"
            aria-selected={!showDiagnostics}
            className={`set-sub-btn${!showDiagnostics ? ' on' : ''}`}
            onClick={() => onSubTabChange('policy')}
          >
            {t('ctxSubPolicy')}
          </button>
          <button
            type="button"
            id="sCtxSubDiagnostics"
            role="tab"
            aria-selected={showDiagnostics}
            className={`set-sub-btn${showDiagnostics ? ' on' : ''}`}
            onClick={() => onSubTabChange('diagnostics')}
          >
            {t('ctxSubDiagnostics')}
          </button>
        </div>
      )}

      {showDiagnostics ? (
        <>
          <CacheWindowsCard
            active={active && showDiagnostics}
            settings={settings}
            models={models}
            modelNames={modelNames}
            lang={lang}
            cacheProbeEvent={cacheProbeEvent}
            onToast={onToast}
            onConfirm={onConfirm}
            onLoadModels={onLoadModels}
          />
          <ContextReceiptsCard active={active && showDiagnostics} lang={lang} onToast={onToast} />
        </>
      ) : (
        <>
          <section id="sAutoCompactCard" className="set-card">
            <div className="set-card-hd">
              <h2>{t('ctxWindowAutoCompactTitle')}</h2>
            </div>
            <p className="set-card-desc">{t('ctxWindowAutoCompactDesc')}</p>
            <div className="fld">
              <label htmlFor="sCtxWindowTokens">{t('ctxWindowTokensLabel')}</label>
              <input
                id="sCtxWindowTokens"
                type="number"
                min={MIN_CONTEXT_WINDOW_TOKENS}
                max={MAX_CONTEXT_WINDOW_TOKENS}
                step={10000}
                className="mono"
                placeholder={String(DEFAULT_CONTEXT_WINDOW_TOKENS)}
                value={scContextWindowTokens}
                onChange={(e) => {
                  setTouchedFields((prev) => ({ ...prev, scContextWindowTokens: true }));
                  setScContextWindowTokens(e.target.value);
                }}
              />
            </div>
            <div className="hint">{t('ctxWindowHint')}</div>

            <div className="fld">
              <label htmlFor="sCtxAutoCompactPct">{t('ctxAutoCompactThresholdLabel')}</label>
              <input
                id="sCtxAutoCompactPct"
                type="number"
                min={MIN_AUTO_COMPACT_THRESHOLD_PCT}
                max={MAX_AUTO_COMPACT_THRESHOLD_PCT}
                step={1}
                className="mono"
                placeholder={String(DEFAULT_AUTO_COMPACT_THRESHOLD_PCT)}
                value={scAutoCompactThresholdPct}
                onChange={(e) => {
                  setTouchedFields((prev) => ({ ...prev, scAutoCompactThresholdPct: true }));
                  setScAutoCompactThresholdPct(e.target.value);
                }}
              />
            </div>
            <div className="hint">
              {t('ctxAutoCompactThresholdHint', { tokens: formatTokenCount(previewThresholdTokens) })}
            </div>
          </section>

          <section id="sSessionContextCard" className="set-card">
            <div className="set-card-hd">
              <h2>{t('sessionContextTitle')}</h2>
            </div>
            <p className="set-card-desc">{t('sessionContextDesc')}</p>
            <div className="mem-toggle-row">
              <label htmlFor="sCtxAutoRotate">{t('sessionContextAutoRotate')}</label>
              <button
                type="button"
                id="sCtxAutoRotate"
                role="switch"
                aria-checked={scAutoRotate}
                className={`sw${scAutoRotate ? ' on' : ''}`}
                onClick={() => handleToggleSwitch('autoRotate', !scAutoRotate)}
              />
            </div>
            {harnessAutoRotateOverrides.length > 0 && (
              <div className="ctx-overrides-box" aria-label={t('harnessAutoRotateOverridesLabel')}>
                <div className="ctx-overrides-hd">
                  <span className="ctx-warm-harnesses-lbl">{t('harnessAutoRotateOverridesLabel')}</span>
                  {harnessAutoRotateOverrides.length > 1 && (
                    <button
                      type="button"
                      className="ctx-override-clear-all"
                      disabled={clearingOverrides}
                      onClick={() => {
                        void handleClearHarnessAutoRotateOverride();
                      }}
                    >
                      {t('harnessAutoRotateClearAll')}
                    </button>
                  )}
                </div>
                <div className="ctx-warm-harnesses">
                  {harnessAutoRotateOverrides.map((item) => (
                    <span key={item.id} className="mp ctx-override-chip">
                      <span>
                        {item.label}: {item.enabled ? t('harnessAutoRotateOverrideOn') : t('harnessAutoRotateOverrideOff')}
                      </span>
                      <button
                        type="button"
                        className="ctx-override-clear"
                        disabled={clearingOverrides}
                        title={t('harnessAutoRotateClearOverride')}
                        aria-label={`${t('harnessAutoRotateClearOverride')} ${item.label}`}
                        onClick={() => {
                          void handleClearHarnessAutoRotateOverride(item.id);
                        }}
                      >
                        ×
                      </button>
                    </span>
                  ))}
                </div>
              </div>
            )}
            <div className="mem-toggle-row">
              <label htmlFor="sCtxPreExpiryWarmCompact">{t('sessionContextPreExpiryWarmCompact')}</label>
              <button
                type="button"
                id="sCtxPreExpiryWarmCompact"
                role="switch"
                aria-checked={scPreExpiryWarmCompact}
                className={`sw${scPreExpiryWarmCompact ? ' on' : ''}`}
                onClick={() => handleToggleSwitch('preExpiryWarmCompact', !scPreExpiryWarmCompact)}
              />
            </div>
            <div className="hint">{t('sessionContextPreExpiryWarmCompactDesc')}</div>
            <div className="mem-toggle-row">
              <label htmlFor="sCtxShowStats">{t('sessionContextShowStats')}</label>
              <button
                type="button"
                id="sCtxShowStats"
                role="switch"
                aria-checked={scShowContextStats}
                className={`sw${scShowContextStats ? ' on' : ''}`}
                onClick={() => handleToggleSwitch('showContextStats', !scShowContextStats)}
              />
            </div>
            <div className="hint">{t('sessionContextShowStatsHint')}</div>
            <details className="ctx-advanced">
              <summary>{t('ctxAdvancedSettings')}</summary>
              <div className="ctx-advanced-body">
                <p className="hint">{t('ctxAdvancedSettingsDesc')}</p>
                <div className="two">
                  <div className="fld">
                    <label htmlFor="sCtxRecentMessages">{t('sessionContextRecentMessages')}</label>
                    <input
                      id="sCtxRecentMessages"
                      type="number"
                      min={0}
                      max={100}
                      className="mono"
                      placeholder={String(DEFAULT_RECENT_MESSAGES)}
                      value={scRecentMessages}
                      onChange={(e) => {
                        setTouchedFields((prev) => ({ ...prev, scRecentMessages: true }));
                        setScRecentMessages(e.target.value);
                      }}
                    />
                  </div>
                  <div className="fld">
                    <label htmlFor="sCtxMinRotateTokens">{t('sessionContextMinRotateTokens')}</label>
                    <input
                      id="sCtxMinRotateTokens"
                      type="number"
                      min={0}
                      step={1000}
                      className="mono"
                      placeholder={String(DEFAULT_MIN_ROTATE_TOKENS)}
                      value={scMinRotateTokens}
                      onChange={(e) => {
                        setTouchedFields((prev) => ({ ...prev, scMinRotateTokens: true }));
                        setScMinRotateTokens(e.target.value);
                      }}
                    />
                  </div>
                  <div className="fld">
                    <label htmlFor="sCtxSeedMaxChars">{t('sessionSeedMaxChars')}</label>
                    <input
                      id="sCtxSeedMaxChars"
                      type="number"
                      min={0}
                      step={1000}
                      className="mono"
                      placeholder={String(DEFAULT_SEED_MAX_CHARS)}
                      value={scSeedMaxChars}
                      onChange={(e) => {
                        setTouchedFields((prev) => ({ ...prev, scSeedMaxChars: true }));
                        setScSeedMaxChars(e.target.value);
                      }}
                    />
                  </div>
                  <div className="fld">
                    <label htmlFor="sCtxFallbackTtl">{t('sessionContextFallbackTtlSec')}</label>
                    <input
                      id="sCtxFallbackTtl"
                      type="number"
                      min={30}
                      step={30}
                      className="mono"
                      placeholder={String(DEFAULT_FALLBACK_TTL_SEC)}
                      value={scFallbackTtlSec}
                      onChange={(e) => {
                        setTouchedFields((prev) => ({ ...prev, scFallbackTtlSec: true }));
                        setScFallbackTtlSec(e.target.value);
                      }}
                    />
                  </div>
                </div>
                <div className="hint">{t('sessionContextHint')}</div>
              </div>
            </details>
          </section>
        </>
      )}

      {err && <div id="contextSettingsErr" className="msg-err">{err}</div>}
    </div>
  );
};
