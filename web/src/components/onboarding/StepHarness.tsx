import React, { useEffect, useRef, useState } from 'react';
import type { HarnessInfo, MeshReadyHarnessSummary, ResolvedLang, SettingsData, SetupTaskStatus } from '../../types';
import { api } from '../../lib/api';
import { formatCompactModelSummary } from '../../lib/composerModel';
import { HarnessIcon } from '../HarnessIcon';
import { ModelPickerField } from '../ModelPickerField';

interface StepHarnessProps {
  t: (k: string, vars?: Record<string, string | number>) => string;
  harnesses: HarnessInfo[];
  meshReadyHarnesses?: MeshReadyHarnessSummary[];
  selectedHarness: string;
  onSelectHarness: (id: string) => void;
  defaultModel: string;
  onChangeDefaultModel: (v: string) => void;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  loadingModels: Record<string, boolean>;
  busy: boolean;
  onRecheck: () => void;
  onFetchModels: (harnessId: string, force?: boolean) => Promise<void>;
  onLoadSettings: (fresh?: boolean) => Promise<SettingsData>;
  onResetModels: () => void;
  onToast: (msg: string) => void;
  onError: (msg: string) => void;
}

export const StepHarness: React.FC<StepHarnessProps> = ({
  t,
  harnesses,
  meshReadyHarnesses = [],
  selectedHarness,
  onSelectHarness,
  defaultModel,
  onChangeDefaultModel,
  models,
  modelNames = {},
  lang,
  loadingModels,
  busy,
  onRecheck,
  onFetchModels,
  onLoadSettings,
  onResetModels,
  onToast,
  onError,
}) => {
  const [expandedInstall, setExpandedInstall] = useState<Set<string>>(() => new Set());
  const [showUninstalled, setShowUninstalled] = useState(false);
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [advConfigOpen, setAdvConfigOpen] = useState(false);
  const [installTasks, setInstallTasks] = useState<Record<string, SetupTaskStatus>>({});
  const [loginTasks, setLoginTasks] = useState<Record<string, SetupTaskStatus>>({});
  const [copiedId, setCopiedId] = useState('');

  const setupTimersRef = useRef<Record<string, number>>({});
  const prefetchedRef = useRef<Set<string>>(new Set());
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      for (const tid of Object.values(setupTimersRef.current)) {
        window.clearTimeout(tid);
      }
      setupTimersRef.current = {};
    };
  }, []);

  useEffect(() => {
    const installed = harnesses.filter((h) => h.installed);
    for (const h of installed) {
      if (prefetchedRef.current.has(h.id) || (models[h.id] && models[h.id].length > 0)) continue;
      prefetchedRef.current.add(h.id);
      void onFetchModels(h.id);
    }
  }, [harnesses, models, onFetchModels]);

  const copyText = (text: string, tag: string) => {
    navigator.clipboard?.writeText(text).then(() => {
      setCopiedId(tag);
      setTimeout(() => setCopiedId((cur) => (cur === tag ? '' : cur)), 1200);
    });
  };

  const pollHarnessLogin = async (id: string) => {
    try {
      const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/login`);
      if (!mountedRef.current) return;
      setLoginTasks((prev) => ({ ...prev, [id]: st }));
      if (st.authStatus === 'ready' || st.state === 'done') {
        onResetModels();
        await onLoadSettings(true);
        onSelectHarness(id);
        onToast(t('ubLoginConfirmed'));
        return;
      }
      if (st.state === 'running') {
        setupTimersRef.current[`login:${id}`] = window.setTimeout(() => {
          void pollHarnessLogin(id);
        }, 1500);
      } else if (st.state === 'error' && st.error) {
        onError(st.error);
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') onError(e.message);
    }
  };

  const startHarnessLogin = async (id: string) => {
    onError('');
    try {
      const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/login`, {
        method: 'POST',
      });
      if (!mountedRef.current) return;
      setLoginTasks((prev) => ({ ...prev, [id]: st }));
      if (st.state === 'done' || st.authStatus === 'ready') {
        await onLoadSettings(true);
        onSelectHarness(id);
        onToast(t('ubLoginConfirmed'));
        return;
      }
      if (st.state === 'running') {
        if (setupTimersRef.current[`login:${id}`]) {
          window.clearTimeout(setupTimersRef.current[`login:${id}`]);
        }
        setupTimersRef.current[`login:${id}`] = window.setTimeout(() => {
          void pollHarnessLogin(id);
        }, 1200);
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') onError(e.message);
    }
  };

  const pollHarnessInstall = async (id: string) => {
    try {
      const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/install`);
      if (!mountedRef.current) return;
      setInstallTasks((prev) => ({ ...prev, [id]: st }));
      if (st.state === 'running') {
        setupTimersRef.current[`install:${id}`] = window.setTimeout(() => {
          void pollHarnessInstall(id);
        }, 1200);
        return;
      }
      if (st.state === 'done') {
        onResetModels();
        const fresh = await onLoadSettings(true);
        const h = fresh?.harnesses?.find((item) => item.id === id);
        onSelectHarness(id);
        onToast(`${h?.label || id} ${t('ubInstallDone')}`);
        if (h?.requiresLogin && h.authStatus === 'needs_login') {
          void startHarnessLogin(id);
        }
      } else if (st.state === 'error' && st.error) {
        setExpandedInstall((prev) => new Set(prev).add(id));
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') onError(e.message);
    }
  };

  const startHarnessInstall = async (id: string) => {
    onError('');
    try {
      const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/install`, {
        method: 'POST',
      });
      if (!mountedRef.current) return;
      setInstallTasks((prev) => ({ ...prev, [id]: st }));
      if (st.state === 'running') {
        if (setupTimersRef.current[`install:${id}`]) {
          window.clearTimeout(setupTimersRef.current[`install:${id}`]);
        }
        setupTimersRef.current[`install:${id}`] = window.setTimeout(() => {
          void pollHarnessInstall(id);
        }, 1200);
      } else if (st.state === 'done') {
        onResetModels();
        const fresh = await onLoadSettings(true);
        const h = fresh?.harnesses?.find((item) => item.id === id);
        onSelectHarness(id);
        if (h?.requiresLogin && h.authStatus === 'needs_login') {
          void startHarnessLogin(id);
        }
      } else if (st.state === 'error') {
        setExpandedInstall((prev) => new Set(prev).add(id));
      }
    } catch (e) {
      setExpandedInstall((prev) => new Set(prev).add(id));
      if (e instanceof Error && e.message !== 'unauthorized') {
        setInstallTasks((prev) => ({
          ...prev,
          [id]: { target: id, kind: 'install', state: 'error', error: e.message },
        }));
      }
    }
  };

  const installedHarnesses = harnesses.filter((h) => h.installed);
  const uninstalledHarnesses = harnesses.filter((h) => !h.installed);
  const recommendedUninstalled = uninstalledHarnesses.filter((h) => h.category !== 'advanced');
  const advancedUninstalled = uninstalledHarnesses.filter((h) => h.category === 'advanced');
  const hInfo = harnesses.find((h) => h.id === selectedHarness);
  const hLabel = hInfo?.label || selectedHarness || 'opencode';

  const recommendedId =
    installedHarnesses.find((h) => h.authStatus !== 'needs_login')?.id ||
    installedHarnesses[0]?.id ||
    recommendedUninstalled.find((h) => h.id === 'opencode')?.id ||
    recommendedUninstalled[0]?.id ||
    '';

  const advSummary = defaultModel.trim()
    ? t('ubAdvModelSummaryCustom', {
        model: formatCompactModelSummary(
          defaultModel.trim(),
          models[selectedHarness],
          modelNames[selectedHarness],
          t,
          defaultModel.trim()
        ),
      })
    : t('ubAdvModelSummaryDefault', { label: hLabel });

  const renderHarnessRow = (h: HarnessInfo) => {
    const selected = h.installed && h.id === selectedHarness;
    const isRecommended = h.id === recommendedId;
    const expanded = expandedInstall.has(h.id);
    const rawCmd = (h.install?.command || '').trim();
    const url = h.install?.url || '';
    const isShellCmd = Boolean(rawCmd);
    const cmdText = isShellCmd ? rawCmd : url ? t('ubManualInstall', { name: h.label }) : '';

    const instTask = installTasks[h.id];
    const loginTask = loginTasks[h.id];
    const installing = instTask?.state === 'running';
    const loggingIn = loginTask?.state === 'running';
    const installErr = instTask?.state === 'error' ? instTask.error || t('ubInstallFailed') : '';
    const loginErr = loginTask?.state === 'error' ? loginTask.error || '' : '';
    const needsLogin = Boolean(h.installed && h.authStatus === 'needs_login');

    const lastLog = installing
      ? instTask?.logs?.[instTask.logs.length - 1] || t('ubInstalling')
      : loggingIn
        ? loginTask?.logs?.[loginTask.logs.length - 1] || t('ubLoggingIn')
        : '';

    const descKey = `ubDesc_${h.id}`;
    const translatedDesc = t(descKey);
    const sub = translatedDesc !== descKey ? translatedDesc : h.installed ? t('ubReady') : t('ubNotInstalled');

    const toggleInstall = () => {
      setExpandedInstall((prev) => {
        const next = new Set(prev);
        if (next.has(h.id)) next.delete(h.id);
        else next.add(h.id);
        return next;
      });
    };

    return (
      <div key={h.id} className={`unbox-item${selected ? ' on' : ''}`} data-ub-row={h.id}>
        <div className="unbox-item-hd">
          <button
            type="button"
            className="unbox-item-main unbox-item-main-row"
            onClick={() => {
              if (h.installed) {
                onSelectHarness(h.id);
                onError('');
              } else {
                toggleInstall();
              }
            }}
          >
            <HarnessIcon id={h.id} />
            <span className="unbox-item-text">
              <span className="unbox-item-name">{h.label}</span>
              <span className="unbox-item-path">{lastLog || sub}</span>
            </span>
          </button>
          <div className="unbox-item-acts">
            {h.installed ? (
              <>
                {selected ? (
                  <span className="mp go unbox-selected-pill">
                    <svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" strokeWidth="2.2" aria-hidden="true">
                      <path d="M3.5 8.5l3 3 6-6.5" strokeLinecap="round" strokeLinejoin="round" />
                    </svg>
                    {t('ubSelected')}
                  </span>
                ) : (
                  isRecommended && <span className="mp">{t('ubRecommended')}</span>
                )}
                <span className={`mp${needsLogin ? ' bad' : ' ok'}`}>
                  {needsLogin ? t('ubNeedsLogin') : t('ubReady')}
                </span>
                {needsLogin && (
                  <button
                    type="button"
                    className="mp go"
                    disabled={loggingIn}
                    onClick={() => void startHarnessLogin(h.id)}
                  >
                    {loggingIn ? t('ubLoggingIn') : t('ubConfigBtn')}
                  </button>
                )}
              </>
            ) : h.canAutoInstall ? (
              <>
                {isRecommended && <span className="mp ok">{t('ubRecommended')}</span>}
                <button
                  type="button"
                  className="mp go"
                  disabled={installing}
                  onClick={() => void startHarnessInstall(h.id)}
                >
                  {installing ? t('ubInstalling') : t('ubOneClickInstall')}
                </button>
              </>
            ) : (
              <>
                {isRecommended && <span className="mp ok">{t('ubRecommended')}</span>}
                <button type="button" className="mp go" onClick={toggleInstall}>
                  {expanded ? t('ubHideInstall') : t('ubOneClickInstall')}
                </button>
              </>
            )}
          </div>
        </div>

        {h.installed && needsLogin && (loggingIn || loginTask?.loginUrl || loginErr) && (
          <div className="unbox-install">
            {loginErr && <div className="unbox-item-err">{loginErr}</div>}
            <div className="row-inline row-wrap">
              {loginTask?.loginUrl && (
                <a href={loginTask.loginUrl} target="_blank" rel="noopener noreferrer">
                  {t('ubOpenLoginLink')}
                </a>
              )}
              <button type="button" className="mp" onClick={() => void pollHarnessLogin(h.id)}>
                {t('ubCheckLogin')}
              </button>
            </div>
          </div>
        )}

        {!h.installed && (expanded || installErr) && (
          <div className="unbox-install">
            {installErr && <div className="unbox-item-err">{installErr}</div>}
            {cmdText && (
              <div className="cmd">
                <code>{cmdText}</code>
                {isShellCmd && (
                  <button type="button" onClick={() => copyText(rawCmd, `ub-inst-${h.id}`)}>
                    {copiedId === `ub-inst-${h.id}` ? t('copied') : t('copy')}
                  </button>
                )}
              </div>
            )}
            {url && (
              <a href={url} target="_blank" rel="noopener noreferrer">
                {t('ubViewDocs')}
              </a>
            )}
          </div>
        )}
      </div>
    );
  };

  return (
    <div id="ubStep1" className="set-stack">
      {meshReadyHarnesses.some((m) => m.peers.some((p) => !p.isSelf)) && (
        <div className="note">
          <div className="unbox-fold-info">
            <strong>{t('ubMeshHarnessesReadyTitle')}</strong>
            <span className="set-card-desc">{t('ubMeshHarnessesReadyDesc')}</span>
          </div>
          <div className="row-inline row-wrap">
            {meshReadyHarnesses.map((item) => {
              const peerNames = item.peers
                .filter((p) => !p.isSelf)
                .map((p) => p.name || p.id)
                .join(', ');
              if (!peerNames) return null;
              return (
                <span key={item.id} className="mp ok">
                  {`${item.label} · ${peerNames}`}
                </span>
              );
            })}
          </div>
        </div>
      )}
      {harnesses.length === 0 ? (
        <div className="set-card-hd">
          <span className="set-card-desc">{t('ubNoHarnesses')}</span>
          <button
            type="button"
            id="ubRecheck"
            className="mp"
            disabled={busy}
            onClick={() => {
              prefetchedRef.current.clear();
              onRecheck();
            }}
          >
            {t('ubRecheck')}
          </button>
        </div>
      ) : (
        <>
          <div className="unbox-group-row">
            <div className="unbox-group-hd">{t('ubInstalledGroup')}</div>
            <button
              type="button"
              id="ubRecheck"
              className="mp"
              disabled={busy}
              onClick={() => {
                prefetchedRef.current.clear();
                onRecheck();
              }}
            >
              {t('ubRecheck')}
            </button>
          </div>
          <div id="ubHarnessInstalled" className="unbox-list unbox-full-grid">
            {installedHarnesses.length === 0 ? (
              <div className="set-card-desc unbox-grid-span">{t('ubNoInstalledYet')}</div>
            ) : (
              installedHarnesses.map(renderHarnessRow)
            )}
          </div>

          {uninstalledHarnesses.length > 0 && (
            <>
              {installedHarnesses.length > 0 && (
                <button
                  type="button"
                  id="ubToggleUninstalled"
                  className="link-btn unbox-more-btn"
                  onClick={() => setShowUninstalled((v) => !v)}
                >
                  {showUninstalled
                    ? t('ubHideInstallOther')
                    : t('ubInstallOtherToggle', { n: uninstalledHarnesses.length })}
                </button>
              )}
              {(installedHarnesses.length === 0 || showUninstalled) && (
                <>
                  {installedHarnesses.length > 0 && (
                    <div className="unbox-group-hd">{t('ubAvailableGroup')}</div>
                  )}
                  <div id="ubHarnessAvailable" className="unbox-list unbox-full-grid">
                    {recommendedUninstalled.map(renderHarnessRow)}
                  </div>
                  {advancedUninstalled.length > 0 && (
                    <>
                      <button
                        type="button"
                        className="link-btn unbox-more-btn"
                        onClick={() => setShowAdvanced((v) => !v)}
                      >
                        {showAdvanced ? t('ubHideMoreEngines') : t('ubMoreEngines')}
                      </button>
                      {showAdvanced && (
                        <div className="unbox-list unbox-full-grid">{advancedUninstalled.map(renderHarnessRow)}</div>
                      )}
                    </>
                  )}
                </>
              )}
            </>
          )}

          {(installedHarnesses.length > 0 || hInfo?.installed) && (
            <div className="note unbox-fold">
              <div className="unbox-fold-hd">
                <div className="unbox-fold-info">
                  <strong>{t('ubAdvModelTitle')}</strong>
                  <span className="set-card-desc">{advSummary}</span>
                </div>
                <button
                  type="button"
                  id="ubAdvConfigToggle"
                  className="mp"
                  onClick={() => setAdvConfigOpen((v) => !v)}
                >
                  {advConfigOpen ? t('ubCollapseConfig') : t('ubExpandConfig')}
                </button>
              </div>
              {advConfigOpen && (
                <div className="unbox-fold-body">
                  <div className="fld">
                    <label htmlFor="ubStep1DefaultModel">
                      {t('ubDefaultModelLbl')} <em>{t('ubDefaultModelHint')}</em>
                    </label>
                    <ModelPickerField
                      id="ubStep1DefaultModel"
                      title={t('ubDefaultModelLbl')}
                      value={defaultModel}
                      onChange={onChangeDefaultModel}
                      harness={selectedHarness}
                      harnesses={harnesses}
                      models={models}
                      modelNames={modelNames}
                      lang={lang}
                      loading={Boolean(loadingModels[selectedHarness])}
                      placeholder={t('ubDefaultModelPh')}
                      defaultRowModel=""
                      dropUp
                      onLoadModels={onFetchModels}
                    />
                  </div>
                </div>
              )}
            </div>
          )}
        </>
      )}
    </div>
  );
};
