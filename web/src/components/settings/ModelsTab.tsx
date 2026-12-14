import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  HarnessInfo,
  PermissionMode,
  ResolvedLang,
  SettingsData,
  SetupTaskStatus,
} from '../../types';
import { api } from '../../lib/api';
import { ALL_PERMISSION_MODES, clampPermissionMode, resolveDefaultModel } from '../../lib/composerModel';
import { harnessSelectionLabel, installedHarnesses as getInstalledHarnesses } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { BotAvatar } from '../BotAvatar';
import { HarnessIcon } from '../HarnessIcon';
import { ModelPickerField } from '../ModelPickerField';
import { BackgroundModelCard, type BackgroundModelDraft } from './BackgroundModelCard';

interface ModelsTabProps {
  active: boolean;
  bots: BotStatus[];
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  onReloadBots: () => Promise<void>;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
  onResetModels: () => void;
  onDirtyChange: (dirty: boolean) => void;
  onSavingChange: (saving: boolean) => void;
  saveRef: React.MutableRefObject<(() => Promise<boolean>) | null>;
  resetRef: React.MutableRefObject<(() => void) | null>;
}

export const ModelsTab: React.FC<ModelsTabProps> = ({
  active,
  bots,
  settings,
  models,
  modelNames = {},
  lang,
  onToast,
  onSettingsUpdated,
  onReloadBots,
  onLoadModels,
  onResetModels,
  onDirtyChange,
  onSavingChange,
  saveRef,
  resetRef,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const [defaultHarness, setDefaultHarness] = useState('');
  const [defaultPermMode, setDefaultPermMode] = useState<PermissionMode>('auto');
  const [defaultModel, setDefaultModel] = useState('');
  const [bgDraft, setBgDraft] = useState<BackgroundModelDraft>({
    provider: 'harness',
    harness: '',
    model: '',
    baseUrl: '',
    apiKey: '',
    clearApiKey: false,
  });
  const [botDrafts, setBotDrafts] = useState<Record<string, { harness: string; model: string }>>({});
  const [touchedFields, setTouchedFields] = useState({
    defaultHarness: false,
    defaultPermMode: false,
    defaultModel: false,
    backgroundModel: false,
  });
  const [touchedBots, setTouchedBots] = useState<Set<string>>(() => new Set());
  const [err, setErr] = useState('');

  const [moreEnginesOpen, setMoreEnginesOpen] = useState(false);
  const [expandedInstall, setExpandedInstall] = useState<Set<string>>(() => new Set());
  const [installTasks, setInstallTasks] = useState<Record<string, SetupTaskStatus>>({});
  const [loginTasks, setLoginTasks] = useState<Record<string, SetupTaskStatus>>({});
  const [rechecking, setRechecking] = useState(false);
  const [copiedKey, setCopiedKey] = useState('');

  const pollTimersRef = useRef<Record<string, number>>({});
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      for (const tid of Object.values(pollTimersRef.current)) {
        window.clearTimeout(tid);
      }
      pollTimersRef.current = {};
    };
  }, []);

  const preloadAllModels = useCallback(
    (list: SettingsData['harnesses'] | undefined, force = false) => {
      for (const h of list || []) {
        if (h.installed === true) void onLoadModels(h.id, force);
      }
    },
    [onLoadModels]
  );

  const baseline = useMemo(() => {
    const installed = getInstalledHarnesses(settings);
    const dh = settings?.defaultHarness || installed[0]?.id || '';
    const dm = (settings?.defaultModels?.[dh] || settings?.defaultModel || '').trim();
    const botMap: Record<string, { harness: string; model: string }> = {};
    for (const b of bots) {
      botMap[b.id] = {
        harness: b.harness || dh || '',
        model: (b.modelInherited ? '' : b.model || '').trim(),
      };
    }
    const bgCfg = settings?.backgroundModel;
    const bgBase: BackgroundModelDraft = {
      provider: bgCfg?.provider === 'openai' ? 'openai' : 'harness',
      harness: (bgCfg?.harness || '').trim(),
      model: (bgCfg?.model || '').trim(),
      baseUrl: (bgCfg?.baseUrl || '').trim(),
      apiKey: '',
      clearApiKey: false,
    };
    return {
      defaultHarness: dh,
      defaultPermMode: clampPermissionMode(settings?.defaultPermissionMode || 'auto', ALL_PERMISSION_MODES),
      defaultModel: dm,
      bg: bgBase,
      bots: botMap,
    };
  }, [settings, bots]);

  const isBgDirty =
    touchedFields.backgroundModel &&
    (bgDraft.provider !== baseline.bg.provider ||
      bgDraft.harness.trim() !== baseline.bg.harness ||
      bgDraft.model.trim() !== baseline.bg.model ||
      bgDraft.baseUrl.trim() !== baseline.bg.baseUrl ||
      bgDraft.apiKey.trim() !== '' ||
      bgDraft.clearApiKey);

  const isDirty = useMemo(() => {
    if (!settings) return false;
    if (touchedFields.defaultHarness && defaultHarness !== baseline.defaultHarness) return true;
    if (touchedFields.defaultPermMode && defaultPermMode !== baseline.defaultPermMode) return true;
    if (touchedFields.defaultModel && defaultModel.trim() !== baseline.defaultModel) return true;
    if (isBgDirty) return true;
    for (const b of bots) {
      if (!touchedBots.has(b.id)) continue;
      const cur = botDrafts[b.id];
      const base = baseline.bots[b.id];
      if (!cur || !base) continue;
      if (cur.harness !== base.harness || cur.model.trim() !== base.model) return true;
    }
    return false;
  }, [
    settings,
    touchedFields,
    touchedBots,
    defaultHarness,
    defaultPermMode,
    defaultModel,
    isBgDirty,
    botDrafts,
    baseline,
    bots,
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
      defaultHarness: false,
      defaultPermMode: false,
      defaultModel: false,
      backgroundModel: false,
    });
    setTouchedBots(new Set());
    setDefaultHarness(baseline.defaultHarness);
    setDefaultPermMode(baseline.defaultPermMode);
    setDefaultModel(baseline.defaultModel);
    setBgDraft({ ...baseline.bg });
    setBotDrafts({ ...baseline.bots });
    setErr('');
  }, [baseline]);

  useEffect(() => {
    if (!settings) return;
    if (!touchedFields.defaultHarness) setDefaultHarness(baseline.defaultHarness);
    if (!touchedFields.defaultPermMode) setDefaultPermMode(baseline.defaultPermMode);
    if (!touchedFields.defaultModel) setDefaultModel(baseline.defaultModel);
    if (!touchedFields.backgroundModel) setBgDraft({ ...baseline.bg });
  }, [settings, baseline, touchedFields]);

  useEffect(() => {
    setBotDrafts((prev) => {
      const next: Record<string, { harness: string; model: string }> = {};
      let changed = false;
      const validIds = new Set(bots.map((b) => b.id));
      for (const id of Object.keys(prev)) {
        if (!validIds.has(id)) changed = true;
      }
      for (const b of bots) {
        if (touchedBots.has(b.id) && prev[b.id]) {
          next[b.id] = prev[b.id];
          continue;
        }
        const target = {
          harness: b.harness || baseline.defaultHarness || '',
          model: (b.modelInherited ? '' : b.model || '').trim(),
        };
        const cur = prev[b.id];
        if (!cur || cur.harness !== target.harness || cur.model !== target.model) changed = true;
        next[b.id] = target;
      }
      return changed ? next : prev;
    });
  }, [bots, touchedBots, baseline.defaultHarness]);

  useEffect(() => {
    if (!active) return;
    preloadAllModels(settings?.harnesses);
  }, [active, settings?.harnesses, preloadAllModels]);

  const saveAll = useCallback(async (): Promise<boolean> => {
    onSavingChange(true);
    setErr('');
    try {
      const general = defaultModel.trim();
      const harnessChanged = touchedFields.defaultHarness && defaultHarness !== baseline.defaultHarness;
      const permModeChanged = touchedFields.defaultPermMode && defaultPermMode !== baseline.defaultPermMode;
      const modelChanged = touchedFields.defaultModel && general !== baseline.defaultModel;
      const defaultsChanged = harnessChanged || permModeChanged || modelChanged || isBgDirty;
      let sentModelUpdate = modelChanged;

      if (defaultsChanged) {
        const body: Record<string, unknown> = {};
        if (harnessChanged && defaultHarness) {
          body.defaultHarness = defaultHarness;
        }
        if (permModeChanged) {
          body.defaultPermissionMode = defaultPermMode;
        }
        const hasLegacyOverride = Boolean(settings?.defaultModels?.[defaultHarness]?.trim());
        if (hasLegacyOverride && (modelChanged || harnessChanged)) {
          body.defaultModelsPatch = { [defaultHarness]: '' };
          sentModelUpdate = true;
        }
        if (modelChanged || body.defaultModelsPatch) {
          body.defaultModel = general;
        }
        if (isBgDirty) {
          const bgBody: Record<string, unknown> = {
            provider: bgDraft.provider,
            harness: bgDraft.provider === 'harness' ? bgDraft.harness.trim() : '',
            model: bgDraft.model.trim(),
            baseUrl: bgDraft.provider === 'openai' ? bgDraft.baseUrl.trim() : '',
          };
          if (bgDraft.clearApiKey) {
            bgBody.clearApiKey = true;
          } else if (bgDraft.apiKey.trim()) {
            bgBody.apiKey = bgDraft.apiKey.trim();
          }
          body.backgroundModel = bgBody;
        }
        if (Object.keys(body).length > 0) {
          const next = await api<SettingsData>('/api/settings', {
            method: 'PUT',
            body,
          });
          onSettingsUpdated(next);
        }
      }
      let botUpdated = false;
      for (const b of bots) {
        if (!touchedBots.has(b.id)) continue;
        const draft = botDrafts[b.id];
        if (!draft) continue;
        const cur = (b.modelInherited ? '' : b.model || '').trim();
        if (draft.harness === b.harness && draft.model.trim() === cur) continue;
        await api(`/api/bots/${encodeURIComponent(b.id)}`, {
          method: 'PATCH',
          body: { harness: draft.harness, model: draft.model.trim() },
        });
        botUpdated = true;
      }
      setTouchedFields({
        defaultHarness: false,
        defaultPermMode: false,
        defaultModel: false,
        backgroundModel: false,
      });
      setTouchedBots(new Set());
      onToast(t('saved'));
      if (botUpdated || sentModelUpdate) {
        await onReloadBots();
      }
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
    defaultModel,
    baseline,
    defaultHarness,
    defaultPermMode,
    isBgDirty,
    bgDraft,
    touchedFields,
    touchedBots,
    settings?.defaultModels,
    onSettingsUpdated,
    bots,
    botDrafts,
    onToast,
    t,
    onReloadBots,
  ]);

  useEffect(() => {
    saveRef.current = saveAll;
    resetRef.current = resetDrafts;
    return () => {
      saveRef.current = null;
      resetRef.current = null;
    };
  }, [saveRef, resetRef, saveAll, resetDrafts]);

  const recheckEnvironment = async () => {
    setRechecking(true);
    setErr('');
    try {
      const fresh = await api<SettingsData>('/api/settings?fresh=1');
      onSettingsUpdated(fresh);
      onResetModels();
      preloadAllModels(fresh.harnesses, true);
      onToast(t('ubRecheckDone'));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
    } finally {
      setRechecking(false);
    }
  };

  const pollHarnessLogin = async (id: string) => {
    try {
      const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/login`);
      if (!mountedRef.current) return;
      setLoginTasks((prev) => ({ ...prev, [id]: st }));
      if (st.authStatus === 'ready' || st.state === 'done') {
        onResetModels();
        const fresh = await api<SettingsData>('/api/settings?fresh=1');
        onSettingsUpdated(fresh);
        preloadAllModels(fresh.harnesses, true);
        onToast(t('engineLoginConfirmed'));
        return;
      }
      if (st.state === 'running') {
        pollTimersRef.current[`login:${id}`] = window.setTimeout(() => void pollHarnessLogin(id), 1500);
      } else if (st.state === 'error' && st.error) {
        setErr(st.error);
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
    }
  };

  const startHarnessLogin = async (id: string) => {
    setErr('');
    try {
      const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/login`, {
        method: 'POST',
      });
      if (!mountedRef.current) return;
      setLoginTasks((prev) => ({ ...prev, [id]: st }));
      if (st.state === 'done' || st.authStatus === 'ready') {
        onResetModels();
        const fresh = await api<SettingsData>('/api/settings?fresh=1');
        onSettingsUpdated(fresh);
        onToast(t('engineLoginConfirmed'));
        return;
      }
      if (st.state === 'running') {
        if (pollTimersRef.current[`login:${id}`]) window.clearTimeout(pollTimersRef.current[`login:${id}`]);
        pollTimersRef.current[`login:${id}`] = window.setTimeout(() => void pollHarnessLogin(id), 1200);
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
    }
  };

  const pollHarnessInstall = async (id: string) => {
    try {
      const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/install`);
      if (!mountedRef.current) return;
      setInstallTasks((prev) => ({ ...prev, [id]: st }));
      if (st.state === 'running') {
        pollTimersRef.current[`install:${id}`] = window.setTimeout(() => void pollHarnessInstall(id), 1200);
        return;
      }
      if (st.state === 'done') {
        onResetModels();
        const fresh = await api<SettingsData>('/api/settings?fresh=1');
        onSettingsUpdated(fresh);
        preloadAllModels(fresh.harnesses, true);
        const h = fresh.harnesses?.find((item) => item.id === id);
        onToast(t('engineInstallDone', { label: h?.label || id }));
        if (h?.requiresLogin && h.authStatus === 'needs_login') {
          void startHarnessLogin(id);
        }
      } else if (st.state === 'error' && st.error) {
        setExpandedInstall((prev) => new Set(prev).add(id));
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
    }
  };

  const startHarnessInstall = async (id: string) => {
    setErr('');
    try {
      const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/install`, {
        method: 'POST',
      });
      if (!mountedRef.current) return;
      setInstallTasks((prev) => ({ ...prev, [id]: st }));
      if (st.state === 'running') {
        if (pollTimersRef.current[`install:${id}`]) window.clearTimeout(pollTimersRef.current[`install:${id}`]);
        pollTimersRef.current[`install:${id}`] = window.setTimeout(() => void pollHarnessInstall(id), 1200);
      } else if (st.state === 'done') {
        onResetModels();
        const fresh = await api<SettingsData>('/api/settings?fresh=1');
        onSettingsUpdated(fresh);
        const h = fresh.harnesses?.find((item) => item.id === id);
        onToast(t('engineInstallDone', { label: h?.label || id }));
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

  const copyText = (text: string, key: string) => {
    navigator.clipboard?.writeText(text).then(() => {
      setCopiedKey(key);
      setTimeout(() => setCopiedKey((cur) => (cur === key ? '' : cur)), 1200);
    });
  };

  const harnesses = settings?.harnesses || [];
  const installedHarnesses = harnesses.filter((h) => h.installed === true);
  const uninstalledHarnesses = harnesses.filter((h) => h.installed !== true);

  const renderInstalledEngine = (h: HarnessInfo) => {
    const loginTask = loginTasks[h.id];
    const loggingIn = loginTask?.state === 'running';
    const needsLogin = h.authStatus === 'needs_login';
    const authReady = h.authStatus === 'ready';
    const loginErr = loginTask?.state === 'error' ? loginTask.error || '' : '';

    return (
      <div key={h.id} className="mp-native-item">
        <div className="mp-hrow">
          <div className="mp-hname-row">
            <HarnessIcon id={h.id} />
            <div className="mp-hname-meta">
              <div className="mp-hname-badges">
                <span className={`harness-dot${authReady ? ' ok' : needsLogin ? ' bad' : ''}`} />
                <span className="nm">{h.label}</span>
                {needsLogin && <span className="mp bad">{t('engineNeedsLogin')}</span>}
              </div>
              <small>{authReady ? t('engineReady') : h.id}</small>
            </div>
          </div>

          {needsLogin && (
            <div className="mp-hacts">
              <button
                type="button"
                className="mp go"
                disabled={loggingIn}
                onClick={() => void startHarnessLogin(h.id)}
              >
                {loggingIn ? t('engineLoggingIn') : t('engineLoginBtn')}
              </button>
            </div>
          )}
        </div>

        {needsLogin && (loggingIn || loginTask?.loginUrl || loginErr) && (
          <div className="unbox-install">
            {loginErr && <div className="msg-err">{loginErr}</div>}
            <div className="row-inline row-wrap">
              {loginTask?.loginUrl && (
                <a href={loginTask.loginUrl} target="_blank" rel="noopener noreferrer" className="mp go">
                  {t('engineOpenLogin')}
                </a>
              )}
              <button type="button" className="mp" onClick={() => void pollHarnessLogin(h.id)}>
                {t('engineCheckLogin')}
              </button>
            </div>
          </div>
        )}
      </div>
    );
  };

  const renderUninstalledEngine = (h: HarnessInfo) => {
    const expanded = expandedInstall.has(h.id);
    const instTask = installTasks[h.id];
    const installing = instTask?.state === 'running';
    const installErr = instTask?.state === 'error' ? instTask.error || t('ubInstallFailed') : '';
    const lastLog = installing ? instTask?.logs?.[instTask.logs.length - 1] || t('engineInstalling') : '';
    const rawCmd = (h.install?.command || '').trim();
    const url = h.install?.url || '';
    const isShellCmd = Boolean(rawCmd);
    const cmdText = isShellCmd ? rawCmd : url ? t('engineManualHint', { name: h.label }) : '';
    const descKey = `ubDesc_${h.id}`;
    const descVal = t(descKey);
    const sub = lastLog || (descVal !== descKey ? descVal : t('ubNotInstalled'));

    const toggleExpand = () => {
      setExpandedInstall((prev) => {
        const next = new Set(prev);
        if (next.has(h.id)) next.delete(h.id);
        else next.add(h.id);
        return next;
      });
    };

    return (
      <div key={h.id} className="engine-uninstalled-row">
        <div className="engine-uninstalled-hd">
          <div className="engine-uninstalled-main">
            <HarnessIcon id={h.id} />
            <div className="mp-hname-meta">
              <span className="nm">{h.label}</span>
              <small>{sub}</small>
            </div>
          </div>
          {h.canAutoInstall ? (
            <button
              type="button"
              className="mp go"
              disabled={installing}
              onClick={() => void startHarnessInstall(h.id)}
            >
              {installing ? t('engineInstalling') : t('engineInstallBtn')}
            </button>
          ) : (
            <button type="button" className="mp" onClick={toggleExpand}>
              {expanded ? t('collapse') : t('engineManualInstall')}
            </button>
          )}
        </div>
        {(expanded || installErr) && (
          <div className="unbox-install">
            {installErr && <div className="msg-err">{installErr}</div>}
            {cmdText && (
              <div className="cmd">
                <code>{cmdText}</code>
                {isShellCmd && (
                  <button type="button" onClick={() => copyText(rawCmd, `eng-inst-${h.id}`)}>
                    {copiedKey === `eng-inst-${h.id}` ? t('copied') : t('copy')}
                  </button>
                )}
              </div>
            )}
            {url && (
              <a href={url} target="_blank" rel="noopener noreferrer">
                {t('engineViewDocs')}
              </a>
            )}
          </div>
        )}
      </div>
    );
  };

  return (
    <div id="sTabModels" className="tab-pane tab-anim">
      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('globalDefaults')}</h2>
        </div>
        <section className="set-card">
          <div className="two">
            <div className="fld">
              <label>
                {t('defaultHarness')} <em>{t('defaultHarnessDesc')}</em>
              </label>
              <select
                id="sDefaultHarness"
                value={defaultHarness}
                disabled={installedHarnesses.length === 0}
                onChange={(e) => {
                  const nextVal = e.target.value;
                  if (nextVal === defaultHarness) return;
                  setTouchedFields((prev) => ({
                    ...prev,
                    defaultHarness: true,
                    defaultModel: defaultModel.trim() ? true : prev.defaultModel,
                  }));
                  setDefaultHarness(nextVal);
                  if (defaultModel.trim()) setDefaultModel('');
                  void onLoadModels(nextVal);
                }}
              >
                {installedHarnesses.length === 0 ? (
                  <option value={defaultHarness}>
                    {defaultHarness ? harnessSelectionLabel(defaultHarness, settings, t('notInstalled')) : t('notInstalled')}
                  </option>
                ) : (
                  <>
                    {defaultHarness && !installedHarnesses.some((h) => h.id === defaultHarness) && (
                      <option value={defaultHarness} disabled>
                        {harnessSelectionLabel(defaultHarness, settings, t('notInstalled'))}
                      </option>
                    )}
                    {installedHarnesses.map((h) => (
                      <option key={h.id} value={h.id}>
                        {h.label}
                      </option>
                    ))}
                  </>
                )}
              </select>
              {installedHarnesses.length === 0 && (
                <div className="set-card-desc mt-4">{t('engineNoInstalled')}</div>
              )}
            </div>
            <div className="fld">
              <label htmlFor="sDefaultModel">
                {t('defaultModel')} <em>{t('globalDefaultPh')}</em>
              </label>
              <ModelPickerField
                id="sDefaultModel"
                title={t('defaultModel')}
                value={defaultModel}
                onChange={(nextVal) => {
                  if (nextVal === defaultModel) return;
                  setTouchedFields((prev) => ({ ...prev, defaultModel: true }));
                  setDefaultModel(nextVal);
                }}
                harness={defaultHarness}
                harnesses={settings?.harnesses}
                models={models}
                modelNames={modelNames}
                lang={lang}
                placeholder={t('globalDefaultPh')}
                defaultRowModel=""
                onLoadModels={onLoadModels}
              />
            </div>
          </div>
          <div className="fld">
            <label>{t('permDefaultMode')}</label>
            <select
              id="sDefaultPermMode"
              value={defaultPermMode}
              onChange={(e) => {
                const nextVal = e.target.value as PermissionMode;
                if (nextVal === defaultPermMode) return;
                setTouchedFields((prev) => ({ ...prev, defaultPermMode: true }));
                setDefaultPermMode(nextVal);
              }}
            >
              {ALL_PERMISSION_MODES.map((m) => (
                <option key={m} value={m}>
                  {t(`permMode_${m}`)}
                </option>
              ))}
            </select>
          </div>
        </section>
        <p className="set-group-ft">{t('permDefaultModeDesc')}</p>
      </div>

      <BackgroundModelCard
        settings={settings}
        draft={bgDraft}
        installedHarnesses={installedHarnesses}
        defaultHarness={defaultHarness}
        models={models}
        modelNames={modelNames}
        lang={lang}
        onChange={(next) => {
          setTouchedFields((prev) => ({ ...prev, backgroundModel: true }));
          setBgDraft(next);
        }}
        onLoadModels={onLoadModels}
        onToast={onToast}
      />

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('botModels')}</h2>
        </div>
        <section className="set-card">
          <div id="sBots" className="rows">
            {bots.length === 0 ? (
              <div className="sub">{t('noBotsSimple')}</div>
            ) : (
              bots.map((b) => {
                const draft = botDrafts[b.id] || {
                  harness: b.harness || baseline.defaultHarness || '',
                  model: (b.modelInherited ? '' : b.model || '').trim(),
                };
                const dm = settings?.defaultModels?.[draft.harness]?.trim() || '';
                const def = dm || resolveDefaultModel(defaultModel.trim(), draft.harness);
                return (
                  <div key={b.id} className="brow">
                    <BotAvatar id={b.id} bots={bots} />
                    <div className="nm" title={b.id}>
                      {b.name}
                    </div>
                    <select
                      aria-label={`${b.name} ${t('harnessBackend')}`}
                      value={draft.harness}
                      disabled={installedHarnesses.length === 0}
                      onChange={(e) => {
                        const h = e.target.value;
                        if (h === draft.harness) return;
                        setTouchedBots((prev) => new Set(prev).add(b.id));
                        setBotDrafts((prev) => ({ ...prev, [b.id]: { harness: h, model: '' } }));
                        void onLoadModels(h);
                      }}
                    >
                      {installedHarnesses.length === 0 ? (
                        <option value={draft.harness}>
                          {draft.harness ? harnessSelectionLabel(draft.harness, settings, t('notInstalled')) : t('notInstalled')}
                        </option>
                      ) : (
                        <>
                          {draft.harness && !installedHarnesses.some((h) => h.id === draft.harness) && (
                            <option value={draft.harness} disabled>
                              {harnessSelectionLabel(draft.harness, settings, t('notInstalled'))}
                            </option>
                          )}
                          {installedHarnesses.map((h) => (
                            <option key={h.id} value={h.id}>
                              {h.label}
                            </option>
                          ))}
                        </>
                      )}
                    </select>
                    <ModelPickerField
                      title={t('model')}
                      value={draft.model}
                      onChange={(nextVal) => {
                        if (nextVal === draft.model) return;
                        setTouchedBots((prev) => new Set(prev).add(b.id));
                        setBotDrafts((prev) => ({ ...prev, [b.id]: { ...draft, model: nextVal } }));
                      }}
                      harness={draft.harness}
                      harnesses={settings?.harnesses}
                      models={models}
                      modelNames={modelNames}
                      lang={lang}
                      placeholder={t('inheritGlobalPh')}
                      resolvedDefaultModel={def}
                      onLoadModels={onLoadModels}
                    />
                  </div>
                );
              })
            )}
          </div>
        </section>
        <p className="set-group-ft">{t('botModelsDesc')}</p>
      </div>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('enginesTitle')}</h2>
          <button
            type="button"
            id="sEnginesRecheck"
            className="mp"
            disabled={rechecking}
            onClick={() => void recheckEnvironment()}
          >
            {rechecking ? t('loading') : t('enginesRecheck')}
          </button>
        </div>
        <section id="sEnginesCard" className="set-card">
          <div id="sEnginesInstalled">
            {installedHarnesses.length === 0 ? (
              <div className="set-card-desc">{t('engineNoInstalled')}</div>
            ) : (
              <div className="harness-group-list">
                {installedHarnesses.map(renderInstalledEngine)}
              </div>
            )}
          </div>
          {uninstalledHarnesses.length > 0 && (
            <>
              <button
                type="button"
                id="sEnginesMoreToggle"
                className="link-btn engine-more-btn"
                onClick={() => setMoreEnginesOpen((v) => !v)}
              >
                {moreEnginesOpen
                  ? t('collapse')
                  : t('enginesMoreAvailable', { n: uninstalledHarnesses.length })}
              </button>
              {moreEnginesOpen && (
                <div id="sEnginesAvailable" className="stack6">
                  {uninstalledHarnesses.map(renderUninstalledEngine)}
                </div>
              )}
            </>
          )}
        </section>
        <p className="set-group-ft">{t('enginesIntro')}</p>
      </div>

      {err && (
        <div id="settingsErr" className="msg-err">
          {err}
        </div>
      )}
    </div>
  );
};
