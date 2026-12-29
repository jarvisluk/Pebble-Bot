import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  BotStatus,
  ClusterStatus,
  MeshPeerView,
  PermissionMode,
  ResolvedLang,
  SettingsData,
} from '../../types';
import { api } from '../../lib/api';
import { updateBot } from '../../lib/apiExtra';
import {
  ALL_PERMISSION_MODES,
  buildGlobalDefaultModelPatch,
  clampPermissionMode,
  isBotCustomHarness,
  isBotOverridingGlobalEngineOrModel,
  resolveDefaultModel,
} from '../../lib/composerModel';
import { installedHarnesses as getInstalledHarnesses, isHarnessAvailableInMesh } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { BotAvatar } from '../BotAvatar';
import { ModelPickerField } from '../ModelPickerField';
import { BackgroundModelCard, type BackgroundModelDraft } from './BackgroundModelCard';
import { DeviceHarnessesCard } from './DeviceHarnessesCard';
import { HarnessEvalCard } from './HarnessEvalCard';

export type ModelsSubTab = 'routing' | 'engines';

interface ModelsTabProps {
  active: boolean;
  subTab: ModelsSubTab;
  onSubTabChange: (sub: ModelsSubTab) => void;
  harnessScope: string;
  onHarnessScopeChange: (scope: string) => void;
  showDeveloperSettings: boolean;
  strictHarnessIsolation: boolean;
  onStrictHarnessIsolationChange: (enabled: boolean) => Promise<void>;
  bots: BotStatus[];
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  clusterRefreshSeq?: number;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  onReloadBots: () => Promise<void>;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
  onResetModels?: () => void;
  onOpenDesktopTarget?: (target: string) => void;
  onOpenBotsTab?: () => void;
  onOpenBotSettings?: (botId: string) => void;
  onDirtyChange: (dirty: boolean) => void;
  onSavingChange: (saving: boolean) => void;
  saveRef: React.MutableRefObject<(() => Promise<boolean>) | null>;
  resetRef: React.MutableRefObject<(() => void) | null>;
}

export const ModelsTab: React.FC<ModelsTabProps> = ({
  active,
  subTab,
  onSubTabChange,
  harnessScope,
  onHarnessScopeChange,
  showDeveloperSettings,
  strictHarnessIsolation,
  onStrictHarnessIsolationChange,
  bots,
  settings,
  models,
  modelNames = {},
  clusterRefreshSeq = 0,
  lang,
  onToast,
  onSettingsUpdated,
  onReloadBots,
  onLoadModels,
  onResetModels,
  onOpenDesktopTarget,
  onOpenBotsTab,
  onOpenBotSettings,
  onDirtyChange,
  onSavingChange,
  saveRef,
  resetRef,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [defaultHarness, setDefaultHarness] = useState('');
  const [defaultPermMode, setDefaultPermMode] = useState<PermissionMode>('auto');
  const [coordCanApprove, setCoordCanApprove] = useState(false);
  const [defaultModel, setDefaultModel] = useState('');
  const [subagentHarness, setSubagentHarness] = useState('');
  const [subagentModel, setSubagentModel] = useState('');
  const [resettingBotId, setResettingBotId] = useState('');
  const [bgDraft, setBgDraft] = useState<BackgroundModelDraft>({
    provider: 'harness',
    harness: '',
    model: '',
    baseUrl: '',
    apiKey: '',
    clearApiKey: false,
  });
  const [bgTouched, setBgTouched] = useState(false);
  const [bgSaving, setBgSaving] = useState(false);
  const [meshPeers, setMeshPeers] = useState<MeshPeerView[]>([]);
  const [err, setErr] = useState('');

  const preloadAllModels = useCallback(
    (list: SettingsData['harnesses'] | undefined, force = false) => {
      for (const h of list || []) {
        if (isHarnessAvailableInMesh(h)) void onLoadModels(h.id, force);
      }
    },
    [onLoadModels],
  );

  const baseline = useMemo(() => {
    const installed = getInstalledHarnesses(settings);
    const dh = settings?.defaultHarness || installed[0]?.id || '';
    const dm = (
      settings?.defaultModels?.[dh] ||
      resolveDefaultModel(settings?.defaultModel || '', dh, settings?.defaultHarness || '')
    ).trim();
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
      coordCanApprove: Boolean(settings?.coordinatorCanApprove),
      defaultModel: dm,
      subagentHarness: (settings?.subagentHarness || '').trim(),
      subagentModel: (settings?.subagentModel || '').trim(),
      bg: bgBase,
    };
  }, [settings]);

  useEffect(() => {
    if (!settings) return;
    setDefaultHarness(baseline.defaultHarness);
    setDefaultPermMode(baseline.defaultPermMode);
    setCoordCanApprove(baseline.coordCanApprove);
    setDefaultModel(baseline.defaultModel);
    setSubagentHarness(baseline.subagentHarness);
    setSubagentModel(baseline.subagentModel);
    if (!bgTouched) setBgDraft({ ...baseline.bg });
  }, [settings, baseline, bgTouched]);

  useEffect(() => {
    if (!active) return;
    preloadAllModels(settings?.harnesses);
  }, [active, settings?.harnesses, preloadAllModels]);

  useEffect(() => {
    if (!active || subTab !== 'engines') return;
    let cancelled = false;
    api<ClusterStatus>('/api/cluster/status')
      .then((st) => {
        if (!cancelled) setMeshPeers(st.peers || []);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [active, subTab, clusterRefreshSeq]);

  const isBgOpenAIDirty = useMemo(() => {
    if (!settings || !bgTouched || bgDraft.provider !== 'openai') return false;
    return (
      bgDraft.provider !== baseline.bg.provider ||
      bgDraft.model.trim() !== baseline.bg.model ||
      bgDraft.baseUrl.trim() !== baseline.bg.baseUrl ||
      bgDraft.apiKey.trim() !== '' ||
      bgDraft.clearApiKey
    );
  }, [settings, bgTouched, bgDraft, baseline.bg]);

  useEffect(() => {
    onDirtyChange(isBgOpenAIDirty);
  }, [isBgOpenAIDirty, onDirtyChange]);

  useEffect(() => {
    return () => {
      onDirtyChange(false);
      onSavingChange(false);
    };
  }, [onDirtyChange, onSavingChange]);

  const resetDrafts = useCallback(() => {
    setBgTouched(false);
    setBgDraft({ ...baseline.bg });
    setErr('');
  }, [baseline.bg]);

  const saveSettingsPatch = useCallback(
    async (body: Record<string, unknown>, reloadBots = false): Promise<boolean> => {
      setErr('');
      try {
        const next = await api<SettingsData>('/api/settings', { method: 'PUT', body });
        onSettingsUpdated(next);
        onToast(translate(lang, 'saved'));
        if (reloadBots) await onReloadBots();
        return true;
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          setErr(e.message);
          onToast(e.message);
        }
        return false;
      }
    },
    [lang, onReloadBots, onSettingsUpdated, onToast],
  );

  const saveBackgroundDraft = useCallback(
    async (draft: BackgroundModelDraft): Promise<boolean> => {
      setBgSaving(true);
      onSavingChange(true);
      try {
        const bgBody: Record<string, unknown> = {
          provider: draft.provider,
          harness: draft.provider === 'harness' ? draft.harness.trim() : '',
          model: draft.model.trim(),
          baseUrl: draft.provider === 'openai' ? draft.baseUrl.trim() : '',
        };
        if (draft.clearApiKey) {
          bgBody.clearApiKey = true;
        } else if (draft.provider === 'openai' && draft.apiKey.trim()) {
          bgBody.apiKey = draft.apiKey.trim();
        }
        const ok = await saveSettingsPatch({ backgroundModel: bgBody });
        if (ok) setBgTouched(false);
        return ok;
      } finally {
        setBgSaving(false);
        onSavingChange(false);
      }
    },
    [onSavingChange, saveSettingsPatch],
  );

  const saveOpenAIBg = useCallback(() => saveBackgroundDraft(bgDraft), [bgDraft, saveBackgroundDraft]);

  useEffect(() => {
    saveRef.current = saveOpenAIBg;
    resetRef.current = resetDrafts;
    return () => {
      saveRef.current = null;
      resetRef.current = null;
    };
  }, [saveRef, resetRef, saveOpenAIBg, resetDrafts]);

  const installedHarnesses = getInstalledHarnesses(settings);
  const harnessLabelById = useMemo(() => {
    const map = new Map<string, string>();
    for (const h of settings?.harnesses || []) {
      if (h.id) map.set(h.id, h.label || h.id);
    }
    return map;
  }, [settings?.harnesses]);
  const overriddenBots = useMemo(
    () => bots.filter((b) => isBotOverridingGlobalEngineOrModel(b, settings)),
    [bots, settings],
  );
  const handleResetBotToGlobal = useCallback(
    async (botId: string) => {
      if (resettingBotId) return;
      setResettingBotId(botId);
      setErr('');
      try {
        await updateBot(botId, { harness: '', model: '' });
        await onReloadBots();
        onToast(translate(lang, 'saved'));
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          setErr(e.message);
          onToast(e.message);
        }
      } finally {
        setResettingBotId('');
      }
    },
    [lang, onReloadBots, onToast, resettingBotId],
  );

  return (
    <div id="sTabModels" className="tab-pane tab-anim">
      <div className="set-sub-bar" role="tablist" aria-label={t('tabModels')}>
        <button
          type="button"
          id="sModelsSubRouting"
          role="tab"
          aria-selected={subTab === 'routing'}
          className={`set-sub-btn${subTab === 'routing' ? ' on' : ''}`}
          onClick={() => onSubTabChange('routing')}
        >
          {t('modelsSubRouting')}
        </button>
        <button
          type="button"
          id="sModelsSubEngines"
          role="tab"
          aria-selected={subTab === 'engines'}
          className={`set-sub-btn${subTab === 'engines' ? ' on' : ''}`}
          onClick={() => onSubTabChange('engines')}
        >
          {t('modelsSubEngines')}
        </button>
      </div>

      {subTab === 'routing' ? (
        <>
          <div className="set-group">
            <div className="set-group-hd">
              <h2>{t('globalDefaults')}</h2>
            </div>
            <section className="set-card">
              <div className="fld">
                <label htmlFor="sDefaultModel">
                  {t('defaultModel')} <em>{t('defaultHarnessDesc')}</em>
                </label>
                <ModelPickerField
                  id="sDefaultModel"
                  title={t('defaultModel')}
                  value={defaultModel}
                  harness={defaultHarness}
                  harnesses={settings?.harnesses}
                  settings={settings}
                  models={models}
                  modelNames={modelNames}
                  lang={lang}
                  placeholder={t('globalDefaultPh')}
                  defaultRowModel=""
                  disabled={installedHarnesses.length === 0}
                  onChangeHarnessModel={(nextH, nextM) => {
                    const resolvedH = nextH || defaultHarness;
                    const hChanged = Boolean(resolvedH) && resolvedH !== defaultHarness;
                    const mChanged = nextM !== defaultModel;
                    if (!hChanged && !mChanged) return;
                    if (hChanged) {
                      setDefaultHarness(resolvedH);
                      void onLoadModels(resolvedH);
                    }
                    setDefaultModel(nextM);
                    const body = buildGlobalDefaultModelPatch(resolvedH, nextM);
                    void saveSettingsPatch(body, true);
                  }}
                  onLoadModels={onLoadModels}
                />
                {installedHarnesses.length === 0 && (
                  <div className="set-card-desc mt-4">{t('engineNoInstalled')}</div>
                )}
              </div>
              <div className="fld">
                <label htmlFor="sDefaultPermMode">{t('permDefaultMode')}</label>
                <select
                  id="sDefaultPermMode"
                  value={defaultPermMode}
                  onChange={(e) => {
                    const nextVal = e.target.value as PermissionMode;
                    if (nextVal === defaultPermMode) return;
                    setDefaultPermMode(nextVal);
                    void saveSettingsPatch({ defaultPermissionMode: nextVal }, true);
                  }}
                >
                  {ALL_PERMISSION_MODES.map((m) => (
                    <option key={m} value={m}>
                      {t(`permMode_${m}`)}
                    </option>
                  ))}
                </select>
              </div>
              <div className="mem-toggle-row">
                <label htmlFor="sCoordinatorCanApprove">{t('coordCanApproveLabel')}</label>
                <button
                  type="button"
                  id="sCoordinatorCanApprove"
                  role="switch"
                  aria-checked={coordCanApprove}
                  className={`sw${coordCanApprove ? ' on' : ''}`}
                  onClick={() => {
                    const nextVal = !coordCanApprove;
                    setCoordCanApprove(nextVal);
                    void saveSettingsPatch({ coordinatorCanApprove: nextVal }, true);
                  }}
                />
              </div>
              <div className="set-card-desc">{t('coordCanApproveDesc')}</div>
            </section>
            <p className="set-group-ft">{t('permGlobalModeDesc')}</p>
          </div>

          <div className="set-group">
            <div className="set-group-hd">
              <h2>{t('subagentDefaultTitle')}</h2>
            </div>
            <section className="set-card">
              <div className="fld">
                <label htmlFor="sSubagentModel">{t('subagentDefaultModel')}</label>
                <ModelPickerField
                  id="sSubagentModel"
                  title={t('subagentDefaultModel')}
                  value={subagentModel}
                  harness={subagentHarness || defaultHarness}
                  harnesses={settings?.harnesses}
                  settings={settings}
                  models={models}
                  modelNames={modelNames}
                  lang={lang}
                  placeholder={t('subagentInheritPh')}
                  defaultRowModel=""
                  disabled={installedHarnesses.length === 0}
                  onChangeHarnessModel={(nextH, nextM) => {
                    const resolvedH = nextH || subagentHarness;
                    if (resolvedH === subagentHarness && nextM === subagentModel) return;
                    setSubagentHarness(resolvedH);
                    setSubagentModel(nextM);
                    if (nextH && nextH !== subagentHarness) void onLoadModels(nextH);
                    void saveSettingsPatch({
                      subagentHarness: resolvedH.trim(),
                      subagentModel: nextM.trim(),
                    });
                  }}
                  onLoadModels={onLoadModels}
                />
                {(subagentHarness || subagentModel) && (
                  <div className="mt-4">
                    <button
                      type="button"
                      className="mp"
                      onClick={() => {
                        setSubagentHarness('');
                        setSubagentModel('');
                        void saveSettingsPatch({ subagentHarness: '', subagentModel: '' });
                      }}
                    >
                      {t('clear')}
                    </button>
                  </div>
                )}
              </div>
            </section>
            <p className="set-group-ft">{t('subagentDefaultDesc')}</p>
          </div>

          <BackgroundModelCard
            settings={settings}
            draft={bgDraft}
            installedHarnesses={installedHarnesses}
            defaultHarness={defaultHarness}
            models={models}
            modelNames={modelNames}
            lang={lang}
            dirty={isBgOpenAIDirty}
            saving={bgSaving}
            onSaveOpenAI={saveOpenAIBg}
            onAutoSaveHarness={async (next) => {
              await saveBackgroundDraft(next);
            }}
            onChange={(next) => {
              setBgTouched(next.provider === 'openai');
              setBgDraft(next);
            }}
            onLoadModels={onLoadModels}
            onToast={onToast}
          />

          <div className="set-group">
            <div className="set-group-hd">
              <h2>{t('botModelOverridesSection')}</h2>
            </div>
            <section className="set-card">
              <div className="models-engines-summary">
                <div className="models-engines-copy">
                  <div className="nm">
                    {overriddenBots.length > 0
                      ? t('botModelOverridesCount', { n: overriddenBots.length })
                      : t('botModelOverridesNone')}
                  </div>
                  <div className="set-card-desc mt-4">{t('botOverridesSectionDesc')}</div>
                  {overriddenBots.length > 0 && (
                    <div className="bot-ov-chips">
                      {overriddenBots.slice(0, 8).map((b) => {
                        const customH = isBotCustomHarness(b, settings);
                        const customM = !b.modelInherited && Boolean((b.model || '').trim());
                        const hLbl = b.harness ? harnessLabelById.get(b.harness) || b.harness : '';
                        const summary = [
                          customH ? hLbl || t('botCustomHarnessOverride') : '',
                          customM ? (b.model || '').trim() : '',
                        ]
                          .filter(Boolean)
                          .join(' · ');
                        return (
                          <div key={b.id} className="bot-ov-chip">
                            <button
                              type="button"
                              className="bot-ov-chip-open"
                              onClick={() => {
                                if (onOpenBotSettings) onOpenBotSettings(b.id);
                                else onOpenBotsTab?.();
                              }}
                            >
                              <BotAvatar id={b.id} bots={bots} />
                              <span className="bot-ov-chip-name">{b.name}</span>
                              {summary && <span className="bot-ov-chip-model">{summary}</span>}
                            </button>
                            <button
                              type="button"
                              className="bot-ov-chip-reset"
                              disabled={resettingBotId === b.id}
                              onClick={() => void handleResetBotToGlobal(b.id)}
                            >
                              {t('botResetToGlobal')}
                            </button>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
                {onOpenBotsTab && (
                  <button type="button" id="sManageBotOverrides" className="mp" onClick={onOpenBotsTab}>
                    {t('botModelOverridesManage')}
                  </button>
                )}
              </div>
            </section>
          </div>
        </>
      ) : (
        <>
          <DeviceHarnessesCard
            active={active && subTab === 'engines'}
            peers={meshPeers}
            selectedScope={harnessScope}
            onScopeChange={onHarnessScopeChange}
            settings={settings}
            lang={lang}
            onToast={onToast}
            onSettingsUpdated={onSettingsUpdated}
            onResetModels={onResetModels}
            onOpenDesktopTarget={onOpenDesktopTarget || (() => {})}
          />

          {showDeveloperSettings && (
            <>
              <div className="set-group">
                <div className="set-group-hd">
                  <h2>{t('strictHarnessIsolationLabel')}</h2>
                </div>
                <section className="set-card set-card-rows">
                  <div className="set-row">
                    <div className="set-row-main">
                      <label htmlFor="sStrictHarnessIsolation" className="set-row-lbl">
                        {t('strictHarnessIsolationLabel')}
                      </label>
                      <span className="set-row-sub">{t('strictHarnessIsolationSub')}</span>
                    </div>
                    <div className="set-row-ctrl">
                      <button
                        type="button"
                        id="sStrictHarnessIsolation"
                        role="switch"
                        aria-checked={strictHarnessIsolation}
                        className={`sw${strictHarnessIsolation ? ' on' : ''}`}
                        onClick={() => void onStrictHarnessIsolationChange(!strictHarnessIsolation)}
                      />
                    </div>
                  </div>
                </section>
              </div>

              <HarnessEvalCard active={active && subTab === 'engines'} settings={settings} lang={lang} />
            </>
          )}
        </>
      )}

      {err && <div id="settingsErr" className="msg-err">{err}</div>}
    </div>
  );
};
