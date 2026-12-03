import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  CacheProbeJob,
  CacheWindowProfile,
  ConfirmOptions,
  ResolvedLang,
  SettingsData,
} from '../../types';
import {
  cancelCacheProbe,
  deleteCacheWindowProfile,
  fetchCacheWindows,
  startCacheProbe,
} from '../../lib/api';
import { installedHarnesses as getInstalledHarnesses } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { ModelPickerField } from '../ModelPickerField';

export interface CacheProbeEvent {
  seq: number;
  job: CacheProbeJob;
}

interface CacheWindowsCardProps {
  active: boolean;
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  cacheProbeEvent: CacheProbeEvent | null;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
}

const TERMINAL_PHASES = new Set(['done', 'error', 'cancelled']);

function formatDurationSec(sec: number): string {
  const n = Math.max(0, Math.round(sec));
  if (n < 60) return `${n}s`;
  if (n < 3600) {
    const m = Math.floor(n / 60);
    const s = n % 60;
    return s === 0 ? `${m}m` : `${m}m ${s}s`;
  }
  const h = Math.floor(n / 3600);
  const m = Math.floor((n % 3600) / 60);
  return m === 0 ? `${h}h` : `${h}h ${m}m`;
}

function formatBounds(low: number, high: number): string {
  const l = Math.round(low);
  const h = Math.round(high);
  if (l > 0 && h > 0 && h >= l) return `${l}–${h}s`;
  if (l > 0) return `≥${l}s`;
  if (h > 0) return `≤${h}s`;
  return '';
}

function formatProfileWindow(profile: CacheWindowProfile, noCacheText: string): string {
  if (profile.status === 'unsupported') return noCacheText;
  const bounds = formatBounds(profile.lowerBoundSec, profile.upperBoundSec);
  if (profile.estimatedTtlSec > 0) {
    const main = formatDurationSec(profile.estimatedTtlSec);
    const label = profile.status === 'probed' ? main : `~${main}`;
    return bounds ? `${label} (${bounds})` : label;
  }
  return bounds || '—';
}

function formatTargetLabel(provider: string, model: string): string {
  const p = (provider || '').trim();
  const m = (model || '').trim();
  if (p && m) return `${p} / ${m}`;
  return m || p || '—';
}

function statusBadgeClass(status: string): string {
  if (status === 'probed') return 'mp ok';
  if (status === 'learning') return 'mp warn';
  if (status === 'unsupported') return 'mp bad';
  return 'mp';
}

function statusLabelKey(status: string): string {
  if (status === 'probed') return 'cacheStatusProbed';
  if (status === 'learning') return 'cacheStatusLearning';
  if (status === 'unsupported') return 'cacheStatusUnsupported';
  return 'cacheStatusUnknown';
}

export const CacheWindowsCard: React.FC<CacheWindowsCardProps> = ({
  active,
  settings,
  models,
  modelNames = {},
  lang,
  cacheProbeEvent,
  onToast,
  onConfirm,
  onLoadModels,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const installedHarnesses = useMemo(() => getInstalledHarnesses(settings), [settings]);

  const [profiles, setProfiles] = useState<CacheWindowProfile[]>([]);
  const [activeProbes, setActiveProbes] = useState<CacheProbeJob[]>([]);
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState('');

  const [probeHarness, setProbeHarness] = useState('');
  const [probeProvider, setProbeProvider] = useState('');
  const [probeModel, setProbeModel] = useState('');
  const [startingKey, setStartingKey] = useState<string | null>(null);
  const [stoppingKey, setStoppingKey] = useState<string | null>(null);

  const mountedRef = useRef(true);
  const lastEventSeqRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (installedHarnesses.length === 0) {
      setProbeHarness('');
      return;
    }
    if (!probeHarness || !installedHarnesses.some((h) => h.id === probeHarness)) {
      const def = settings?.defaultHarness;
      const preferred =
        def && installedHarnesses.some((h) => h.id === def) ? def : installedHarnesses[0].id;
      setProbeHarness(preferred);
    }
  }, [installedHarnesses, probeHarness, settings?.defaultHarness]);

  const loadCacheWindows = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const res = await fetchCacheWindows();
      if (!mountedRef.current) return;
      setProfiles(Array.isArray(res.profiles) ? res.profiles : []);
      setActiveProbes(Array.isArray(res.activeProbes) ? res.activeProbes : []);
      if (!silent) setErr('');
    } catch (e) {
      if (!mountedRef.current) return;
      if (!silent && e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      if (!silent && mountedRef.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!active) return;
    void loadCacheWindows(false);
  }, [active, loadCacheWindows]);

  useEffect(() => {
    if (!cacheProbeEvent || cacheProbeEvent.seq === lastEventSeqRef.current) return;
    lastEventSeqRef.current = cacheProbeEvent.seq;
    const job = cacheProbeEvent.job;
    if (!job?.profileKey) return;

    if (TERMINAL_PHASES.has(job.phase)) {
      setActiveProbes((prev) => prev.filter((item) => item.profileKey !== job.profileKey));
      if (job.phase === 'error' && job.error) {
        setErr(job.error);
      }
      if (active) {
        void loadCacheWindows(true);
      }
      return;
    }

    setActiveProbes((prev) => {
      const idx = prev.findIndex((item) => item.profileKey === job.profileKey);
      if (idx >= 0) {
        const copy = [...prev];
        copy[idx] = job;
        return copy;
      }
      return [...prev, job];
    });
  }, [cacheProbeEvent, active, loadCacheWindows]);

  useEffect(() => {
    if (!active || activeProbes.length === 0) return;
    const id = window.setInterval(() => {
      if (!document.hidden) void loadCacheWindows(true);
    }, 4000);
    return () => window.clearInterval(id);
  }, [active, activeProbes.length, loadCacheWindows]);

  const activeProbeByKey = useMemo(() => {
    const map = new Map<string, CacheProbeJob>();
    for (const job of activeProbes) {
      map.set(job.profileKey, job);
    }
    return map;
  }, [activeProbes]);

  const harnessLabel = useCallback(
    (id: string) => settings?.harnesses.find((h) => h.id === id)?.label || id,
    [settings?.harnesses]
  );

  const phaseLabel = useCallback(
    (phase: string) => {
      const key = `cacheProbePhase_${phase}`;
      const val = t(key);
      return val !== key ? val : phase;
    },
    [t]
  );

  const triggerProbe = async (harness: string, provider: string, model: string, busyKey: string) => {
    const trimmedModel = model.trim();
    const trimmedProvider = provider.trim();
    if (!harness || !trimmedModel) return;
    setStartingKey(busyKey);
    setErr('');
    try {
      const job = await startCacheProbe({
        harness,
        provider: trimmedProvider || undefined,
        model: trimmedModel,
      });
      if (!mountedRef.current) return;
      if (job?.profileKey && !TERMINAL_PHASES.has(job.phase)) {
        setActiveProbes((prev) => {
          const idx = prev.findIndex((item) => item.profileKey === job.profileKey);
          if (idx >= 0) {
            const copy = [...prev];
            copy[idx] = job;
            return copy;
          }
          return [...prev, job];
        });
      } else {
        void loadCacheWindows(true);
      }
      onToast(t('cacheProbeStarted'));
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      if (mountedRef.current) setStartingKey(null);
    }
  };

  const handleStopProbe = async (profileKey: string) => {
    setStoppingKey(profileKey);
    setErr('');
    try {
      await cancelCacheProbe(profileKey);
      if (!mountedRef.current) return;
      setActiveProbes((prev) => prev.filter((item) => item.profileKey !== profileKey));
      onToast(t('cacheProbeCancelled'));
      void loadCacheWindows(true);
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      if (mountedRef.current) setStoppingKey(null);
    }
  };

  const handleResetProfile = (profile: CacheWindowProfile) => {
    const target = formatTargetLabel(profile.provider, profile.model);
    onConfirm({
      title: t('cacheProfileResetTitle'),
      text: t('cacheProfileResetDesc', { target }),
      okText: t('cacheProfileResetBtn'),
      okClass: 'bad',
      onOk: async () => {
        await deleteCacheWindowProfile(profile.profileKey);
        if (!mountedRef.current) return;
        setProfiles((prev) => prev.filter((item) => item.profileKey !== profile.profileKey));
        onToast(t('cacheProfileResetDone'));
      },
    });
  };

  const handleFormSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    void triggerProbe(probeHarness, probeProvider, probeModel, '__form__');
  };

  return (
    <section id="sCacheWindowsCard" className="set-card">
      <div className="set-card-hd">
        <h2>{t('cacheWindowsTitle')}</h2>
        <button
          type="button"
          id="sCacheWindowsRefresh"
          className="mp"
          disabled={loading}
          onClick={() => void loadCacheWindows(false)}
        >
          {loading ? t('loading') : t('cacheWindowsRefresh')}
        </button>
      </div>

      <div className="note">{t('cacheWindowsNote')}</div>

      {activeProbes.length > 0 && (
        <div className="cw-active-list">
          <div className="cw-probe-hd">{t('cacheProbeActiveTitle')}</div>
          {activeProbes.map((job) => {
            const bounds = formatBounds(job.lowerBoundSec, job.upperBoundSec);
            return (
              <div key={job.profileKey} className="cw-active-row">
                <div className="cw-main">
                  <div className="cw-title-row">
                    <span className="mp">{harnessLabel(job.harness)}</span>
                    <span className="cw-model">{formatTargetLabel(job.provider, job.model)}</span>
                    <span className="mp warn">{phaseLabel(job.phase)}</span>
                  </div>
                  <div className="cw-meta">
                    <span>{t('cacheProbeStep', { n: job.step })}</span>
                    {bounds && (
                      <span className="cw-ttl">{t('cacheProbeBounds', { bounds })}</span>
                    )}
                  </div>
                  {job.message && <div className="cw-probe-msg">{job.message}</div>}
                </div>
                <div className="cw-acts">
                  <button
                    type="button"
                    className="mp bad"
                    disabled={stoppingKey === job.profileKey}
                    onClick={() => void handleStopProbe(job.profileKey)}
                  >
                    {t('cacheProbeStopBtn')}
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}

      {profiles.length === 0 ? (
        <div className="set-card-desc">{loading ? t('loading') : t('cacheWindowsEmpty')}</div>
      ) : (
        <div className="cw-list">
          {profiles.map((profile) => {
            const runningJob = activeProbeByKey.get(profile.profileKey);
            const isStarting = startingKey === profile.profileKey;
            const isStopping = stoppingKey === profile.profileKey;
            return (
              <div key={profile.profileKey} className="cw-row">
                <div className="cw-main">
                  <div className="cw-title-row">
                    <span className="mp">{harnessLabel(profile.harness)}</span>
                    <span className="cw-model">
                      {formatTargetLabel(profile.provider, profile.model)}
                    </span>
                    <span className={statusBadgeClass(profile.status)}>
                      {t(statusLabelKey(profile.status))}
                    </span>
                  </div>
                  <div className="cw-meta">
                    <span className="cw-ttl">
                      {formatProfileWindow(profile, t('cacheWindowNoCache'))}
                    </span>
                    <span>{t('cacheWindowSamples', { n: profile.sampleCount })}</span>
                    {profile.confidence > 0 && (
                      <span>
                        {t('cacheWindowConfidence', {
                          pct: Math.round(profile.confidence * 100),
                        })}
                      </span>
                    )}
                  </div>
                </div>
                <div className="cw-acts">
                  {runningJob ? (
                    <button
                      type="button"
                      className="mp bad"
                      disabled={isStopping}
                      onClick={() => void handleStopProbe(profile.profileKey)}
                    >
                      {t('cacheProbeStopBtn')}
                    </button>
                  ) : (
                    <button
                      type="button"
                      className="mp"
                      disabled={isStarting}
                      onClick={() =>
                        void triggerProbe(
                          profile.harness,
                          profile.provider,
                          profile.model,
                          profile.profileKey
                        )
                      }
                    >
                      {isStarting ? t('cacheProbeStarting') : t('cacheProbeBtn')}
                    </button>
                  )}
                  <button
                    type="button"
                    className="mp"
                    disabled={Boolean(runningJob)}
                    onClick={() => handleResetProfile(profile)}
                  >
                    {t('cacheProfileResetBtn')}
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}

      <form className="cw-probe-form" onSubmit={handleFormSubmit}>
        <div className="cw-probe-hd">{t('cacheProbeFormTitle')}</div>
        <div className="cw-probe-grid">
          <div className="fld">
            <label htmlFor="cwProbeHarness">{t('cacheProbeHarness')}</label>
            <select
              id="cwProbeHarness"
              value={probeHarness}
              disabled={installedHarnesses.length === 0}
              onChange={(e) => {
                const next = e.target.value;
                setProbeHarness(next);
                if (next) void onLoadModels(next);
              }}
            >
              {installedHarnesses.length === 0 ? (
                <option value="">{t('notInstalled')}</option>
              ) : (
                installedHarnesses.map((h) => (
                  <option key={h.id} value={h.id}>
                    {h.label}
                  </option>
                ))
              )}
            </select>
          </div>
          <div className="fld">
            <label htmlFor="cwProbeProvider">{t('cacheProbeProvider')}</label>
            <input
              id="cwProbeProvider"
              className="mono"
              spellCheck={false}
              placeholder={t('cacheProbeProviderPh')}
              value={probeProvider}
              onChange={(e) => setProbeProvider(e.target.value)}
            />
          </div>
          <div className="fld">
            <label htmlFor="cwProbeModel">{t('cacheProbeModel')}</label>
            <ModelPickerField
              id="cwProbeModel"
              title={t('cacheProbeModel')}
              value={probeModel}
              onChange={setProbeModel}
              harness={probeHarness}
              harnesses={settings?.harnesses}
              models={models}
              modelNames={modelNames}
              lang={lang}
              placeholder={t('cacheProbeModelPh')}
              allowDefault={false}
              onLoadModels={onLoadModels}
            />
          </div>
          <button
            type="submit"
            id="cwProbeStart"
            className="btn go"
            disabled={!probeHarness || !probeModel.trim() || startingKey === '__form__'}
          >
            {startingKey === '__form__' ? t('cacheProbeStarting') : t('cacheProbeStartBtn')}
          </button>
        </div>
        <div className="hint">{t('cacheProbeProviderHint')}</div>
      </form>

      {err && <div className="msg-err">{err}</div>}
    </section>
  );
};
