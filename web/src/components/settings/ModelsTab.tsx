import React, { useCallback, useEffect, useMemo, useState } from 'react'; import type { BotStatus, PermissionMode, ResolvedLang, SettingsData } from '../../types'; import { api } from '../../lib/api'; import { ALL_PERMISSION_MODES, clampPermissionMode, resolveDefaultModel } from '../../lib/composerModel'; import { harnessSelectionLabel, installedHarnesses as getInstalledHarnesses, isHarnessAvailableInMesh } from '../../lib/harnesses'; import { translate } from '../../lib/i18n'; import { BotAvatar } from '../BotAvatar'; import { ModelPickerField } from '../ModelPickerField'; import { BackgroundModelCard, type BackgroundModelDraft } from './BackgroundModelCard';
interface ModelsTabProps { active: boolean; bots: BotStatus[]; settings: SettingsData | null; models: Record<string, string[]>; modelNames?: Record<string, Record<string, string>>; lang: ResolvedLang; onToast: (msg: string) => void; onSettingsUpdated: (s: SettingsData) => void; onReloadBots: () => Promise<void>; onLoadModels: (harness: string, force?: boolean) => Promise<string[]>; onOpenDevicesTab?: () => void; onDirtyChange: (dirty: boolean) => void; onSavingChange: (saving: boolean) => void; saveRef: React.MutableRefObject<(() => Promise<boolean>) | null>; resetRef: React.MutableRefObject<(() => void) | null>; }
export const ModelsTab: React.FC<ModelsTabProps> = ({ active, bots, settings, models, modelNames = {}, lang, onToast, onSettingsUpdated, onReloadBots, onLoadModels, onOpenDevicesTab, onDirtyChange, onSavingChange, saveRef, resetRef }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const [defaultHarness, setDefaultHarness] = useState(''); const [defaultPermMode, setDefaultPermMode] = useState<PermissionMode>('auto'); const [defaultModel, setDefaultModel] = useState(''); const [subagentHarness, setSubagentHarness] = useState(''); const [subagentModel, setSubagentModel] = useState(''); const [bgDraft, setBgDraft] = useState<BackgroundModelDraft>({ provider: 'harness', harness: '', model: '', baseUrl: '', apiKey: '', clearApiKey: false }); const [botDrafts, setBotDrafts] = useState<Record<string, { harness: string; model: string; subagentHarness: string; subagentModel: string; }>>({}); const [touchedFields, setTouchedFields] = useState({ defaultHarness: false, defaultPermMode: false, defaultModel: false, subagent: false, backgroundModel: false }); const [touchedBots, setTouchedBots] = useState<Set<string>>(() => new Set()); const [err, setErr] = useState(''); const preloadAllModels = useCallback((list: SettingsData['harnesses'] | undefined, force = false) => { for (const h of list || []) { if (isHarnessAvailableInMesh(h)) void onLoadModels(h.id, force); } }, [onLoadModels]);
  const baseline = useMemo(() => { const installed = getInstalledHarnesses(settings); const dh = settings?.defaultHarness || installed[0]?.id || ''; const dm = (settings?.defaultModels?.[dh] || settings?.defaultModel || '').trim(); const botMap: Record<string, { harness: string; model: string; subagentHarness: string; subagentModel: string; }> = {}; for (const b of bots) { botMap[b.id] = { harness: b.harness || dh || '', model: (b.modelInherited ? '' : b.model || '').trim(), subagentHarness: (b.subagentHarness || '').trim(), subagentModel: (b.subagentModel || '').trim() }; } const bgCfg = settings?.backgroundModel; const bgBase: BackgroundModelDraft = { provider: bgCfg?.provider === 'openai' ? 'openai' : 'harness', harness: (bgCfg?.harness || '').trim(), model: (bgCfg?.model || '').trim(), baseUrl: (bgCfg?.baseUrl || '').trim(), apiKey: '', clearApiKey: false }; return { defaultHarness: dh, defaultPermMode: clampPermissionMode(settings?.defaultPermissionMode || 'auto', ALL_PERMISSION_MODES), defaultModel: dm, subagentHarness: (settings?.subagentHarness || '').trim(), subagentModel: (settings?.subagentModel || '').trim(), bg: bgBase, bots: botMap }; }, [settings, bots]);
  const isSubagentDirty = touchedFields.subagent && (subagentHarness.trim() !== baseline.subagentHarness || subagentModel.trim() !== baseline.subagentModel);
  const isBgDirty = touchedFields.backgroundModel && (bgDraft.provider !== baseline.bg.provider || bgDraft.harness.trim() !== baseline.bg.harness || bgDraft.model.trim() !== baseline.bg.model || bgDraft.baseUrl.trim() !== baseline.bg.baseUrl || bgDraft.apiKey.trim() !== '' || bgDraft.clearApiKey); const isDirty = useMemo(() => { if (!settings) return false; if (touchedFields.defaultHarness && defaultHarness !== baseline.defaultHarness) return true; if (touchedFields.defaultPermMode && defaultPermMode !== baseline.defaultPermMode) return true; if (touchedFields.defaultModel && defaultModel.trim() !== baseline.defaultModel) return true; if (isSubagentDirty) return true; if (isBgDirty) return true; for (const b of bots) { if (!touchedBots.has(b.id)) continue; const cur = botDrafts[b.id]; const base = baseline.bots[b.id]; if (!cur || !base) continue; if (cur.harness !== base.harness || cur.model.trim() !== base.model || cur.subagentHarness.trim() !== base.subagentHarness || cur.subagentModel.trim() !== base.subagentModel) return true; } return false; }, [settings, touchedFields, touchedBots, defaultHarness, defaultPermMode, defaultModel, isSubagentDirty, isBgDirty, botDrafts, baseline, bots]); useEffect(() => { onDirtyChange(isDirty); }, [isDirty, onDirtyChange]); useEffect(() => { return () => { onDirtyChange(false); onSavingChange(false); }; }, [onDirtyChange, onSavingChange]); const resetDrafts = useCallback(() => { setTouchedFields({ defaultHarness: false, defaultPermMode: false, defaultModel: false, subagent: false, backgroundModel: false }); setTouchedBots(new Set()); setDefaultHarness(baseline.defaultHarness); setDefaultPermMode(baseline.defaultPermMode); setDefaultModel(baseline.defaultModel); setSubagentHarness(baseline.subagentHarness); setSubagentModel(baseline.subagentModel); setBgDraft({ ...baseline.bg }); setBotDrafts({ ...baseline.bots }); setErr(''); }, [baseline]);
  useEffect(() => { if (!settings) return; if (!touchedFields.defaultHarness) setDefaultHarness(baseline.defaultHarness); if (!touchedFields.defaultPermMode) setDefaultPermMode(baseline.defaultPermMode); if (!touchedFields.defaultModel) setDefaultModel(baseline.defaultModel); if (!touchedFields.subagent) { setSubagentHarness(baseline.subagentHarness); setSubagentModel(baseline.subagentModel); } if (!touchedFields.backgroundModel) setBgDraft({ ...baseline.bg }); }, [settings, baseline, touchedFields]); useEffect(() => { setBotDrafts((prev) => { const next: Record<string, { harness: string; model: string; subagentHarness: string; subagentModel: string; }> = {}; let changed = false; const validIds = new Set(bots.map((b) => b.id)); for (const id of Object.keys(prev)) { if (!validIds.has(id)) changed = true; } for (const b of bots) { if (touchedBots.has(b.id) && prev[b.id]) { next[b.id] = prev[b.id]; continue; } const target = { harness: b.harness || baseline.defaultHarness || '', model: (b.modelInherited ? '' : b.model || '').trim(), subagentHarness: (b.subagentHarness || '').trim(), subagentModel: (b.subagentModel || '').trim() }; const cur = prev[b.id]; if (!cur || cur.harness !== target.harness || cur.model !== target.model || cur.subagentHarness !== target.subagentHarness || cur.subagentModel !== target.subagentModel) changed = true; next[b.id] = target; } return changed ? next : prev; }); }, [bots, touchedBots, baseline.defaultHarness]); useEffect(() => { if (!active) return; preloadAllModels(settings?.harnesses); }, [active, settings?.harnesses, preloadAllModels]);
  const saveAll = useCallback(async (): Promise<boolean> => {
    onSavingChange(true); setErr('');
    try {
      const general = defaultModel.trim(); const harnessChanged = touchedFields.defaultHarness && defaultHarness !== baseline.defaultHarness; const permModeChanged = touchedFields.defaultPermMode && defaultPermMode !== baseline.defaultPermMode; const modelChanged = touchedFields.defaultModel && general !== baseline.defaultModel; const defaultsChanged = harnessChanged || permModeChanged || modelChanged || isSubagentDirty || isBgDirty; let sentModelUpdate = modelChanged;
      if (defaultsChanged) { const body: Record<string, unknown> = {}; if (harnessChanged && defaultHarness) { body.defaultHarness = defaultHarness; } if (permModeChanged) { body.defaultPermissionMode = defaultPermMode; } const hasLegacyOverride = Boolean(settings?.defaultModels?.[defaultHarness]?.trim()); if (hasLegacyOverride && (modelChanged || harnessChanged)) { body.defaultModelsPatch = { [defaultHarness]: '' }; sentModelUpdate = true; } if (modelChanged || body.defaultModelsPatch) { body.defaultModel = general; } if (isSubagentDirty) { body.subagentHarness = subagentHarness.trim(); body.subagentModel = subagentModel.trim(); } if (isBgDirty) { const bgBody: Record<string, unknown> = { provider: bgDraft.provider, harness: bgDraft.provider === 'harness' ? bgDraft.harness.trim() : '', model: bgDraft.model.trim(), baseUrl: bgDraft.provider === 'openai' ? bgDraft.baseUrl.trim() : '' }; if (bgDraft.clearApiKey) { bgBody.clearApiKey = true; } else if (bgDraft.apiKey.trim()) { bgBody.apiKey = bgDraft.apiKey.trim(); } body.backgroundModel = bgBody; } if (Object.keys(body).length > 0) { const next = await api<SettingsData>('/api/settings', { method: 'PUT', body }); onSettingsUpdated(next); } }
      let botUpdated = false; for (const b of bots) { if (!touchedBots.has(b.id)) continue; const draft = botDrafts[b.id]; if (!draft) continue; const cur = (b.modelInherited ? '' : b.model || '').trim(); const curSubH = (b.subagentHarness || '').trim(); const curSubM = (b.subagentModel || '').trim(); const nextSubH = draft.subagentHarness.trim(); const nextSubM = draft.subagentModel.trim(); if (draft.harness === b.harness && draft.model.trim() === cur && nextSubH === curSubH && nextSubM === curSubM) continue; await api(`/api/bots/${encodeURIComponent(b.id)}`, { method: 'PATCH', body: { harness: draft.harness, model: draft.model.trim(), subagentHarness: nextSubH, subagentModel: nextSubM } }); botUpdated = true; } setTouchedFields({ defaultHarness: false, defaultPermMode: false, defaultModel: false, subagent: false, backgroundModel: false }); setTouchedBots(new Set()); onToast(t('saved')); if (botUpdated || sentModelUpdate) { await onReloadBots(); } return true;
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') { setErr(e.message); onToast(e.message); } return false;
    } finally {
      onSavingChange(false);
    }
  }, [onSavingChange, defaultModel, baseline, defaultHarness, defaultPermMode, isSubagentDirty, subagentHarness, subagentModel, isBgDirty, bgDraft, touchedFields, touchedBots, settings?.defaultModels, onSettingsUpdated, bots, botDrafts, onToast, t, onReloadBots]);
  useEffect(() => { saveRef.current = saveAll; resetRef.current = resetDrafts; return () => { saveRef.current = null; resetRef.current = null; }; }, [saveRef, resetRef, saveAll, resetDrafts]); const installedHarnesses = getInstalledHarnesses(settings);
  return (
    <div id="sTabModels" className="tab-pane tab-anim">
      <div className="set-group">
        <div className="set-group-hd"><h2>{t('globalDefaults')}</h2></div>
        <section className="set-card">
          <div className="fld">
            <label htmlFor="sDefaultModel">{t('defaultModel')} <em>{t('defaultHarnessDesc')}</em></label>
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
                const hChanged = Boolean(nextH) && nextH !== defaultHarness;
                const mChanged = nextM !== defaultModel;
                if (!hChanged && !mChanged) return;
                setTouchedFields((prev) => ({
                  ...prev,
                  defaultHarness: prev.defaultHarness || hChanged,
                  defaultModel: prev.defaultModel || mChanged || hChanged,
                }));
                if (hChanged) {
                  setDefaultHarness(nextH);
                  void onLoadModels(nextH);
                }
                setDefaultModel(nextM);
              }}
              onLoadModels={onLoadModels}
            />
            {installedHarnesses.length === 0 && (<div className="set-card-desc mt-4">{t('engineNoInstalled')}</div>)}
          </div>
          <div className="fld"><label>{t('permDefaultMode')}</label><select id="sDefaultPermMode" value={defaultPermMode} onChange={(e) => { const nextVal = e.target.value as PermissionMode; if (nextVal === defaultPermMode) return; setTouchedFields((prev) => ({ ...prev, defaultPermMode: true })); setDefaultPermMode(nextVal); }}>{ALL_PERMISSION_MODES.map((m) => (<option key={m} value={m}>{t(`permMode_${m}`)}</option>))}</select></div>
        </section>
        <p className="set-group-ft">{t('permDefaultModeDesc')}</p>
      </div>

      <div className="set-group">
        <div className="set-group-hd"><h2>{t('subagentDefaultTitle')}</h2></div>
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
                setTouchedFields((prev) => ({ ...prev, subagent: true }));
                setSubagentHarness(nextH || subagentHarness);
                setSubagentModel(nextM);
                if (nextH && nextH !== subagentHarness) void onLoadModels(nextH);
              }}
              onLoadModels={onLoadModels}
            />
            {(subagentHarness || subagentModel) && (
              <div className="mt-4">
                <button type="button" className="mp" onClick={() => { setTouchedFields((prev) => ({ ...prev, subagent: true })); setSubagentHarness(''); setSubagentModel(''); }}>{t('clear')}</button>
              </div>
            )}
          </div>
        </section>
        <p className="set-group-ft">{t('subagentDefaultDesc')}</p>
      </div>

      <BackgroundModelCard settings={settings} draft={bgDraft} installedHarnesses={installedHarnesses} defaultHarness={defaultHarness} models={models} modelNames={modelNames} lang={lang} onChange={(next) => { setTouchedFields((prev) => ({ ...prev, backgroundModel: true })); setBgDraft(next); }} onLoadModels={onLoadModels} onToast={onToast} />

      <div className="set-group">
        <div className="set-group-hd"><h2>{t('botModels')}</h2></div>
        <section className="set-card">
          <div id="sBots" className="rows">
            {bots.length === 0 ? (<div className="sub">{t('noBotsSimple')}</div>) : (
              bots.map((b) => {
                const draft = botDrafts[b.id] || { harness: b.harness || baseline.defaultHarness || '', model: (b.modelInherited ? '' : b.model || '').trim(), subagentHarness: (b.subagentHarness || '').trim(), subagentModel: (b.subagentModel || '').trim() };
                const dm = settings?.defaultModels?.[draft.harness]?.trim() || '';
                const def = dm || resolveDefaultModel(defaultModel.trim(), draft.harness, defaultHarness);
                const hasSubOverride = Boolean(draft.subagentHarness.trim() || draft.subagentModel.trim());
                const effectiveSubHarness = draft.subagentHarness || subagentHarness || draft.harness || defaultHarness;
                const resolvedGlobalSubModel = subagentModel.trim() || '';
                return (
                  <div key={b.id} className="brow-stack">
                    <div className="brow-stack-hd">
                      <BotAvatar id={b.id} bots={bots} />
                      <div className="nm" title={b.id}>{b.name}</div>
                    </div>
                    <div className="brow-stack-fields">
                      <div className="brow-stack-field">
                        <div className="brow-stack-field-hd">
                          <span className="brow-stack-field-lbl">{t('model')}</span>
                        </div>
                        <ModelPickerField
                          title={t('model')}
                          value={draft.model}
                          harness={draft.harness}
                          harnesses={settings?.harnesses}
                          settings={settings}
                          models={models}
                          modelNames={modelNames}
                          lang={lang}
                          placeholder={t('inheritGlobalPh')}
                          resolvedDefaultModel={def}
                          disabled={installedHarnesses.length === 0}
                          onChangeHarnessModel={(nextH, nextM) => {
                            if (nextH === draft.harness && nextM === draft.model) return;
                            setTouchedBots((prev) => new Set(prev).add(b.id));
                            setBotDrafts((prev) => ({ ...prev, [b.id]: { ...draft, harness: nextH || draft.harness, model: nextM } }));
                            if (nextH && nextH !== draft.harness) void onLoadModels(nextH);
                          }}
                          onLoadModels={onLoadModels}
                        />
                      </div>
                      <div className="brow-stack-field">
                        <div className="brow-stack-field-hd">
                          <span className="brow-stack-field-lbl">{t('subagentDefaultModel')}</span>
                          {hasSubOverride && (
                            <button
                              type="button"
                              className="brow-stack-clear"
                              onClick={() => {
                                setTouchedBots((prev) => new Set(prev).add(b.id));
                                setBotDrafts((prev) => ({ ...prev, [b.id]: { ...draft, subagentHarness: '', subagentModel: '' } }));
                              }}
                            >
                              {t('clear')}
                            </button>
                          )}
                        </div>
                        <ModelPickerField
                          title={t('subagentDefaultModel')}
                          value={draft.subagentModel}
                          harness={effectiveSubHarness}
                          harnesses={settings?.harnesses}
                          settings={settings}
                          models={models}
                          modelNames={modelNames}
                          lang={lang}
                          placeholder={t('botSubagentInheritGlobalPh')}
                          resolvedDefaultModel={resolvedGlobalSubModel}
                          defaultRowModel=""
                          disabled={installedHarnesses.length === 0}
                          onChangeHarnessModel={(nextH, nextM) => {
                            const resolvedH = nextH || draft.subagentHarness;
                            if (resolvedH === draft.subagentHarness && nextM === draft.subagentModel) return;
                            setTouchedBots((prev) => new Set(prev).add(b.id));
                            setBotDrafts((prev) => ({ ...prev, [b.id]: { ...draft, subagentHarness: resolvedH, subagentModel: nextM } }));
                            if (nextH && nextH !== draft.subagentHarness) void onLoadModels(nextH);
                          }}
                          onLoadModels={onLoadModels}
                        />
                      </div>
                    </div>
                  </div>
                );
              })
            )}
          </div>
        </section>
        <p className="set-group-ft">{t('botModelsDesc')}</p>
      </div>

      <div className="set-group"><div className="set-group-hd"><h2>{t('enginesTitle')}</h2></div><section className="set-card"><div className="models-engines-summary"><div className="models-engines-copy"><div className="nm">{installedHarnesses.length > 0 ? installedHarnesses.map((h) => h.label).join(' · ') : t('engineNoInstalled')}</div><p className="set-card-desc">{t('engineMeshOverviewIntro')}</p></div>{onOpenDevicesTab && (<button type="button" id="sOpenDeviceHarnesses" className="mp" onClick={onOpenDevicesTab}>{t('engineManageInDevices')}</button>)}</div></section></div>

      {err && (<div id="settingsErr" className="msg-err">{err}</div>)}
    </div>
  );
};
