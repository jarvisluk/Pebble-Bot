import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  ConfirmOptions,
  ResolvedLang,
  SessionContextConfig,
  SettingsData,
} from '../../types';
import { api } from '../../lib/api';
import { DEFAULT_CONTEXT_WINDOW_TOKENS, formatTokenCount } from '../../lib/contextStats';
import { translate } from '../../lib/i18n';
import { CacheWindowsCard, type CacheProbeEvent } from './CacheWindowsCard';
import { ContextStatsCard } from './ContextStatsCard';
import { HarnessEvalCard } from './HarnessEvalCard';

export type ContextSubTab = 'policy' | 'diagnostics';

interface ContextTabProps {
  active: boolean;
  subTab: ContextSubTab;
  onSubTabChange: (sub: ContextSubTab) => void;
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

const DEFAULT_RECENT_MESSAGES = 16;
const DEFAULT_MIN_ROTATE_TOKENS = 24000;
const DEFAULT_SEED_MAX_CHARS = 28000;
const DEFAULT_FALLBACK_TTL_SEC = 300;
const MIN_CONTEXT_WINDOW_TOKENS = 16_000;
const MAX_CONTEXT_WINDOW_TOKENS = 4_000_000;
const DEFAULT_AUTO_COMPACT_THRESHOLD_PCT = 75;
const MIN_AUTO_COMPACT_THRESHOLD_PCT = 50;
const MAX_AUTO_COMPACT_THRESHOLD_PCT = 95;
const DEFAULT_AUTO_COMPACT_HARNESSES = ['agy'];

function normalizeHarnessList(list?: string[]): string[] {
  if (!Array.isArray(list)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of list) {
    const norm = item.trim().toLowerCase();
    if (!norm || seen.has(norm)) continue;
    seen.add(norm);
    out.push(norm);
  }
  return out;
}

function sameHarnessList(a: string[], b: string[]): boolean {
  const na = normalizeHarnessList(a);
  const nb = normalizeHarnessList(b);
  if (na.length !== nb.length) return false;
  const setB = new Set(nb);
  return na.every((item) => setB.has(item));
}

function parseStrictInt(raw: string): number {
  if (!/^-?\d+$/.test(raw)) return NaN;
  return Number.parseInt(raw, 10);
}

export const ContextTab: React.FC<ContextTabProps> = ({
  active,
  subTab,
  onSubTabChange,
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
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const [scAutoRotate, setScAutoRotate] = useState(false);
  const [scWarmBloatRotate, setScWarmBloatRotate] = useState(false);
  const [scShowContextStats, setScShowContextStats] = useState(false);
  const [scRecentMessages, setScRecentMessages] = useState(String(DEFAULT_RECENT_MESSAGES));
  const [scMinRotateTokens, setScMinRotateTokens] = useState(String(DEFAULT_MIN_ROTATE_TOKENS));
  const [scSeedMaxChars, setScSeedMaxChars] = useState(String(DEFAULT_SEED_MAX_CHARS));
  const [scFallbackTtlSec, setScFallbackTtlSec] = useState(String(DEFAULT_FALLBACK_TTL_SEC));
  const [scContextWindowTokens, setScContextWindowTokens] = useState('');
  const [scAutoCompact, setScAutoCompact] = useState(false);
  const [scAutoCompactThresholdPct, setScAutoCompactThresholdPct] = useState(
    String(DEFAULT_AUTO_COMPACT_THRESHOLD_PCT)
  );
  const [scAutoCompactHarnesses, setScAutoCompactHarnesses] = useState<string[]>([
    ...DEFAULT_AUTO_COMPACT_HARNESSES,
  ]);
  const [touchedFields, setTouchedFields] = useState({
    scAutoRotate: false,
    scWarmBloatRotate: false,
    scShowContextStats: false,
    scRecentMessages: false,
    scMinRotateTokens: false,
    scSeedMaxChars: false,
    scFallbackTtlSec: false,
    scContextWindowTokens: false,
    scAutoCompact: false,
    scAutoCompactThresholdPct: false,
    scAutoCompactHarnesses: false,
  });
  const [err, setErr] = useState('');

  const baseline = useMemo(() => {
    const sc = settings?.sessionContext;
    return {
      scAutoRotate: sc?.autoRotate === true,
      scWarmBloatRotate: sc?.warmBloatRotate === true,
      scShowContextStats: sc?.showContextStats === true,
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
      scAutoCompact: sc?.autoCompact === true,
      scAutoCompactThresholdPct:
        typeof sc?.autoCompactThresholdPct === 'number' && sc.autoCompactThresholdPct > 0
          ? String(sc.autoCompactThresholdPct)
          : String(DEFAULT_AUTO_COMPACT_THRESHOLD_PCT),
      scAutoCompactHarnesses: Array.isArray(sc?.autoCompactHarnesses)
        ? normalizeHarnessList(sc.autoCompactHarnesses)
        : [...DEFAULT_AUTO_COMPACT_HARNESSES],
    };
  }, [settings]);

  const harnessOptions = useMemo(() => {
    const list = settings?.harnesses || [];
    const hasCompactFlag = list.some((h) => typeof h.supportsCompact === 'boolean');
    const labelsById = new Map<string, string>();
    const seen = new Set<string>();
    const opts: Array<{ id: string; label: string }> = [];
    for (const h of list) {
      const id = h.id.trim().toLowerCase();
      if (!id) continue;
      labelsById.set(id, h.label || h.id);
      if (hasCompactFlag && h.supportsCompact !== true) continue;
      if (seen.has(id)) continue;
      seen.add(id);
      opts.push({ id, label: h.label || h.id });
    }
    for (const id of [...baseline.scAutoCompactHarnesses, ...scAutoCompactHarnesses]) {
      const norm = id.trim().toLowerCase();
      if (!norm || seen.has(norm)) continue;
      seen.add(norm);
      opts.push({ id: norm, label: labelsById.get(norm) || norm });
    }
    if (opts.length === 0) {
      opts.push({ id: 'agy', label: 'agy' });
    }
    return opts;
  }, [settings?.harnesses, baseline.scAutoCompactHarnesses, scAutoCompactHarnesses]);

  const previewThresholdTokens = useMemo(() => {
    const parsedWin = parseStrictInt(scContextWindowTokens.trim());
    const win =
      Number.isFinite(parsedWin) &&
      parsedWin >= MIN_CONTEXT_WINDOW_TOKENS &&
      parsedWin <= MAX_CONTEXT_WINDOW_TOKENS
        ? parsedWin
        : DEFAULT_CONTEXT_WINDOW_TOKENS;
    const parsedPct = parseStrictInt(scAutoCompactThresholdPct.trim());
    const pct =
      Number.isFinite(parsedPct) &&
      parsedPct >= MIN_AUTO_COMPACT_THRESHOLD_PCT &&
      parsedPct <= MAX_AUTO_COMPACT_THRESHOLD_PCT
        ? parsedPct
        : DEFAULT_AUTO_COMPACT_THRESHOLD_PCT;
    return Math.round((win * pct) / 100);
  }, [scContextWindowTokens, scAutoCompactThresholdPct]);

  const isDirty = useMemo(() => {
    if (!settings) return false;
    if (touchedFields.scAutoRotate && scAutoRotate !== baseline.scAutoRotate) return true;
    if (touchedFields.scWarmBloatRotate && scWarmBloatRotate !== baseline.scWarmBloatRotate) return true;
    if (touchedFields.scShowContextStats && scShowContextStats !== baseline.scShowContextStats) return true;
    if (touchedFields.scRecentMessages && scRecentMessages.trim() !== baseline.scRecentMessages) return true;
    if (touchedFields.scMinRotateTokens && scMinRotateTokens.trim() !== baseline.scMinRotateTokens) return true;
    if (touchedFields.scSeedMaxChars && scSeedMaxChars.trim() !== baseline.scSeedMaxChars) return true;
    if (touchedFields.scFallbackTtlSec && scFallbackTtlSec.trim() !== baseline.scFallbackTtlSec) return true;
    if (
      touchedFields.scContextWindowTokens &&
      scContextWindowTokens.trim() !== baseline.scContextWindowTokens
    ) {
      return true;
    }
    if (touchedFields.scAutoCompact && scAutoCompact !== baseline.scAutoCompact) return true;
    if (
      touchedFields.scAutoCompactThresholdPct &&
      scAutoCompactThresholdPct.trim() !== baseline.scAutoCompactThresholdPct
    ) {
      return true;
    }
    if (
      touchedFields.scAutoCompactHarnesses &&
      !sameHarnessList(scAutoCompactHarnesses, baseline.scAutoCompactHarnesses)
    ) {
      return true;
    }
    return false;
  }, [
    settings,
    touchedFields,
    scAutoRotate,
    scWarmBloatRotate,
    scShowContextStats,
    scRecentMessages,
    scMinRotateTokens,
    scSeedMaxChars,
    scFallbackTtlSec,
    scContextWindowTokens,
    scAutoCompact,
    scAutoCompactThresholdPct,
    scAutoCompactHarnesses,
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
      scWarmBloatRotate: false,
      scShowContextStats: false,
      scRecentMessages: false,
      scMinRotateTokens: false,
      scSeedMaxChars: false,
      scFallbackTtlSec: false,
      scContextWindowTokens: false,
      scAutoCompact: false,
      scAutoCompactThresholdPct: false,
      scAutoCompactHarnesses: false,
    });
    setScAutoRotate(baseline.scAutoRotate);
    setScWarmBloatRotate(baseline.scWarmBloatRotate);
    setScShowContextStats(baseline.scShowContextStats);
    setScRecentMessages(baseline.scRecentMessages);
    setScMinRotateTokens(baseline.scMinRotateTokens);
    setScSeedMaxChars(baseline.scSeedMaxChars);
    setScFallbackTtlSec(baseline.scFallbackTtlSec);
    setScContextWindowTokens(baseline.scContextWindowTokens);
    setScAutoCompact(baseline.scAutoCompact);
    setScAutoCompactThresholdPct(baseline.scAutoCompactThresholdPct);
    setScAutoCompactHarnesses(baseline.scAutoCompactHarnesses);
    setErr('');
  }, [baseline]);

  useEffect(() => {
    if (!settings) return;
    if (!touchedFields.scAutoRotate) setScAutoRotate(baseline.scAutoRotate);
    if (!touchedFields.scWarmBloatRotate) setScWarmBloatRotate(baseline.scWarmBloatRotate);
    if (!touchedFields.scShowContextStats) setScShowContextStats(baseline.scShowContextStats);
    if (!touchedFields.scRecentMessages) setScRecentMessages(baseline.scRecentMessages);
    if (!touchedFields.scMinRotateTokens) setScMinRotateTokens(baseline.scMinRotateTokens);
    if (!touchedFields.scSeedMaxChars) setScSeedMaxChars(baseline.scSeedMaxChars);
    if (!touchedFields.scFallbackTtlSec) setScFallbackTtlSec(baseline.scFallbackTtlSec);
    if (!touchedFields.scContextWindowTokens) {
      setScContextWindowTokens(baseline.scContextWindowTokens);
    }
    if (!touchedFields.scAutoCompact) setScAutoCompact(baseline.scAutoCompact);
    if (!touchedFields.scAutoCompactThresholdPct) {
      setScAutoCompactThresholdPct(baseline.scAutoCompactThresholdPct);
    }
    if (!touchedFields.scAutoCompactHarnesses) {
      setScAutoCompactHarnesses(baseline.scAutoCompactHarnesses);
    }
  }, [settings, baseline, touchedFields]);

  useEffect(() => {
    if (!active) return;
    onPreloadAllModels(settings?.harnesses);
  }, [active, settings?.harnesses, onPreloadAllModels]);

  const toggleCompactHarness = useCallback((id: string) => {
    const norm = id.trim().toLowerCase();
    if (!norm) return;
    setTouchedFields((prev) => ({ ...prev, scAutoCompactHarnesses: true }));
    setScAutoCompactHarnesses((prev) => {
      const normalized = normalizeHarnessList(prev);
      return normalized.includes(norm)
        ? normalized.filter((item) => item !== norm)
        : [...normalized, norm];
    });
  }, []);

  const saveAll = useCallback(async (): Promise<boolean> => {
    onSavingChange(true);
    setErr('');
    try {
      const scChanged =
        scAutoRotate !== baseline.scAutoRotate ||
        scWarmBloatRotate !== baseline.scWarmBloatRotate ||
        scShowContextStats !== baseline.scShowContextStats ||
        scRecentMessages.trim() !== baseline.scRecentMessages ||
        scMinRotateTokens.trim() !== baseline.scMinRotateTokens ||
        scSeedMaxChars.trim() !== baseline.scSeedMaxChars ||
        scFallbackTtlSec.trim() !== baseline.scFallbackTtlSec ||
        scContextWindowTokens.trim() !== baseline.scContextWindowTokens ||
        scAutoCompact !== baseline.scAutoCompact ||
        scAutoCompactThresholdPct.trim() !== baseline.scAutoCompactThresholdPct ||
        !sameHarnessList(scAutoCompactHarnesses, baseline.scAutoCompactHarnesses);

      if (scChanged) {
        const rawRecent = scRecentMessages.trim();
        const parsedRecent = rawRecent === '' ? DEFAULT_RECENT_MESSAGES : parseStrictInt(rawRecent);
        if (!Number.isFinite(parsedRecent) || parsedRecent < 0 || parsedRecent > 100) {
          const msg = t('sessionContextRecentRangeErr');
          setErr(msg);
          onToast(msg);
          return false;
        }
        const rawWindow = scContextWindowTokens.trim();
        let parsedWindow = 0;
        if (rawWindow !== '') {
          parsedWindow = parseStrictInt(rawWindow);
          if (
            !Number.isFinite(parsedWindow) ||
            parsedWindow < MIN_CONTEXT_WINDOW_TOKENS ||
            parsedWindow > MAX_CONTEXT_WINDOW_TOKENS
          ) {
            const msg = t('ctxWindowRangeErr');
            setErr(msg);
            onToast(msg);
            return false;
          }
        }
        const rawThreshold = scAutoCompactThresholdPct.trim();
        const parsedThreshold =
          rawThreshold === '' ? DEFAULT_AUTO_COMPACT_THRESHOLD_PCT : parseStrictInt(rawThreshold);
        if (
          !Number.isFinite(parsedThreshold) ||
          parsedThreshold < MIN_AUTO_COMPACT_THRESHOLD_PCT ||
          parsedThreshold > MAX_AUTO_COMPACT_THRESHOLD_PCT
        ) {
          const msg = t('ctxAutoCompactThresholdRangeErr');
          setErr(msg);
          onToast(msg);
          return false;
        }
        const parsedMinTok = Number.parseInt(scMinRotateTokens.trim(), 10);
        const parsedSeedMax = Number.parseInt(scSeedMaxChars.trim(), 10);
        const parsedFallback = Number.parseInt(scFallbackTtlSec.trim(), 10);
        const scPayload: SessionContextConfig = {
          autoRotate: scAutoRotate,
          warmBloatRotate: scWarmBloatRotate,
          showContextStats: scShowContextStats,
          recentMessages: parsedRecent,
          minRotateTokens:
            Number.isFinite(parsedMinTok) && parsedMinTok >= 0 ? parsedMinTok : DEFAULT_MIN_ROTATE_TOKENS,
          seedMaxChars:
            Number.isFinite(parsedSeedMax) && parsedSeedMax > 0 ? parsedSeedMax : DEFAULT_SEED_MAX_CHARS,
          fallbackTtlSec:
            Number.isFinite(parsedFallback) && parsedFallback > 0 ? parsedFallback : DEFAULT_FALLBACK_TTL_SEC,
          contextWindowTokens: parsedWindow,
          autoCompact: scAutoCompact,
          autoCompactThresholdPct: parsedThreshold,
          autoCompactHarnesses: normalizeHarnessList(scAutoCompactHarnesses),
        };
        const next = await api<SettingsData>('/api/settings', {
          method: 'PUT',
          body: { sessionContext: scPayload },
        });
        onSettingsUpdated(next);
      }

      setTouchedFields({
        scAutoRotate: false,
        scWarmBloatRotate: false,
        scShowContextStats: false,
        scRecentMessages: false,
        scMinRotateTokens: false,
        scSeedMaxChars: false,
        scFallbackTtlSec: false,
        scContextWindowTokens: false,
        scAutoCompact: false,
        scAutoCompactThresholdPct: false,
        scAutoCompactHarnesses: false,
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
    scWarmBloatRotate,
    scShowContextStats,
    scRecentMessages,
    scMinRotateTokens,
    scSeedMaxChars,
    scFallbackTtlSec,
    scContextWindowTokens,
    scAutoCompact,
    scAutoCompactThresholdPct,
    scAutoCompactHarnesses,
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

  const showDiagnostics = subTab === 'diagnostics';

  return (
    <div id="sTabContext" className="tab-pane tab-anim">
      <div className="set-sub-bar" role="tablist" aria-label={t('tabContext')}>
        <button
          type="button"
          id="sCtxSubPolicy"
          role="tab"
          aria-selected={subTab === 'policy'}
          className={`set-sub-btn${subTab === 'policy' ? ' on' : ''}`}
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

      {showDiagnostics && (
        <>
          <HarnessEvalCard active={active && showDiagnostics} settings={settings} lang={lang} />
          <ContextStatsCard active={active && showDiagnostics} lang={lang} />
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
        </>
      )}

      {!showDiagnostics && (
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

        <div className="mem-toggle-row">
          <label htmlFor="sCtxAutoCompact">{t('ctxAutoCompactLabel')}</label>
          <button
            type="button"
            id="sCtxAutoCompact"
            role="switch"
            aria-checked={scAutoCompact}
            className={`sw${scAutoCompact ? ' on' : ''}`}
            onClick={() => {
              setTouchedFields((prev) => ({ ...prev, scAutoCompact: true }));
              setScAutoCompact((v) => !v);
            }}
          />
        </div>
        <div className="hint">{t('ctxAutoCompactHint')}</div>

        {scAutoCompact && (
          <div className="set-stack">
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
              {t('ctxAutoCompactThresholdHint', {
                tokens: formatTokenCount(previewThresholdTokens),
              })}
            </div>

            <div className="fld">
              <label>{t('ctxAutoCompactHarnessesLabel')}</label>
              <div id="sCtxAutoCompactHarnesses" className="perms">
                {harnessOptions.map((opt) => {
                  const checked = scAutoCompactHarnesses.includes(opt.id);
                  return (
                    <label key={opt.id} className="perm">
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={() => toggleCompactHarness(opt.id)}
                      />
                      <span>{opt.label}</span>
                    </label>
                  );
                })}
              </div>
            </div>
            <div className="hint">{t('ctxAutoCompactHarnessesHint')}</div>
          </div>
        )}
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
            onClick={() => {
              setTouchedFields((prev) => ({ ...prev, scAutoRotate: true }));
              setScAutoRotate((v) => !v);
            }}
          />
        </div>
        <div className="mem-toggle-row">
          <label htmlFor="sCtxWarmBloatRotate">{t('ctxWarmBloatRotateLabel')}</label>
          <button
            type="button"
            id="sCtxWarmBloatRotate"
            role="switch"
            aria-checked={scWarmBloatRotate}
            className={`sw${scWarmBloatRotate ? ' on' : ''}`}
            onClick={() => {
              setTouchedFields((prev) => ({ ...prev, scWarmBloatRotate: true }));
              setScWarmBloatRotate((v) => !v);
            }}
          />
        </div>
        <div className="hint">{t('ctxWarmBloatRotateHint')}</div>
        <div className="mem-toggle-row">
          <label htmlFor="sCtxShowStats">{t('sessionContextShowStats')}</label>
          <button
            type="button"
            id="sCtxShowStats"
            role="switch"
            aria-checked={scShowContextStats}
            className={`sw${scShowContextStats ? ' on' : ''}`}
            onClick={() => {
              setTouchedFields((prev) => ({ ...prev, scShowContextStats: true }));
              setScShowContextStats((v) => !v);
            }}
          />
        </div>
        <div className="hint">{t('sessionContextShowStatsHint')}</div>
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
      </section>
        </>
      )}

      {err && (
        <div id="contextSettingsErr" className="msg-err">
          {err}
        </div>
      )}
    </div>
  );
};
