import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  BackgroundModelProvider,
  BackgroundModelTestResult,
  ResolvedLang,
  SettingsData,
} from '../../types';
import { api } from '../../lib/api';
import { installedHarnesses as getInstalledHarnesses, isHarnessAvailableInMesh } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { ModelPickerField } from '../ModelPickerField';

interface VoicePolishDraft {
  provider: BackgroundModelProvider;
  harness: string;
  model: string;
  baseUrl: string;
  apiKey: string;
  clearApiKey: boolean;
}

interface VoiceTabProps {
  active: boolean;
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
  onOpenModelsSettings?: () => void;
  onDirtyChange?: (dirty: boolean) => void;
  saveRef?: React.MutableRefObject<(() => Promise<boolean>) | null>;
  resetRef?: React.MutableRefObject<(() => void) | null>;
}

const EMPTY_DRAFT: VoicePolishDraft = {
  provider: 'harness',
  harness: '',
  model: '',
  baseUrl: '',
  apiKey: '',
  clearApiKey: false,
};

function buildPayload(draft: VoicePolishDraft): Record<string, unknown> {
  const body: Record<string, unknown> = {
    provider: draft.provider,
    harness: draft.provider === 'harness' ? draft.harness.trim() : '',
    model: draft.model.trim(),
    baseUrl: draft.provider === 'openai' ? draft.baseUrl.trim() : '',
  };
  if (draft.provider === 'openai') {
    if (draft.clearApiKey) {
      body.clearApiKey = true;
    } else if (draft.apiKey.trim()) {
      body.apiKey = draft.apiKey.trim();
    }
  } else if (draft.clearApiKey) {
    body.clearApiKey = true;
  }
  return body;
}

export const VoiceTab: React.FC<VoiceTabProps> = ({
  active,
  settings,
  models,
  modelNames = {},
  lang,
  onToast,
  onSettingsUpdated,
  onLoadModels,
  onOpenModelsSettings,
  onDirtyChange,
  saveRef,
  resetRef,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  const installedHarnesses = useMemo(() => getInstalledHarnesses(settings), [settings]);
  const defaultHarness = settings?.defaultHarness || installedHarnesses[0]?.id || '';

  const baseline = useMemo(() => {
    const cfg = settings?.voicePolishModel;
    const isDedicated = Boolean(cfg && (cfg.inheritsBackground === false || (cfg.configured && cfg.inheritsBackground !== true)));
    const draft: VoicePolishDraft = {
      provider: cfg?.provider === 'openai' ? 'openai' : 'harness',
      harness: (cfg?.harness || '').trim(),
      model: (cfg?.model || '').trim(),
      baseUrl: (cfg?.baseUrl || '').trim(),
      apiKey: '',
      clearApiKey: false,
    };
    return { isDedicated, draft };
  }, [settings?.voicePolishModel]);

  const [mode, setMode] = useState<'followBg' | 'dedicated'>(() => (baseline.isDedicated ? 'dedicated' : 'followBg'));
  const [draft, setDraft] = useState<VoicePolishDraft>(() => ({ ...baseline.draft }));
  const [touched, setTouched] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testMsg, setTestMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [err, setErr] = useState('');

  useEffect(() => {
    if (!settings || touched) return;
    setMode(baseline.isDedicated ? 'dedicated' : 'followBg');
    setDraft({ ...baseline.draft });
  }, [settings, baseline, touched]);

  useEffect(() => {
    if (!active) return;
    for (const h of settings?.harnesses || []) {
      if (isHarnessAvailableInMesh(h)) void onLoadModels(h.id, false);
    }
  }, [active, settings?.harnesses, onLoadModels]);

  const savedCfg = settings?.voicePolishModel;
  const hasSavedKey = Boolean(savedCfg?.hasApiKey) && !draft.clearApiKey;
  const hasAnyDedicatedValue =
    draft.provider === 'openai'
      ? Boolean(draft.baseUrl.trim() || draft.model.trim() || draft.apiKey.trim() || hasSavedKey)
      : Boolean(draft.harness.trim() || draft.model.trim());

  const isOpenAIDirty = useMemo(() => {
    if (!settings || !touched || mode !== 'dedicated' || draft.provider !== 'openai') return false;
    return (
      draft.provider !== baseline.draft.provider ||
      draft.model.trim() !== baseline.draft.model ||
      draft.baseUrl.trim() !== baseline.draft.baseUrl ||
      Boolean(draft.apiKey.trim()) ||
      draft.clearApiKey
    );
  }, [settings, touched, mode, draft, baseline.draft]);

  useEffect(() => {
    onDirtyChange?.(isOpenAIDirty);
  }, [isOpenAIDirty, onDirtyChange]);

  const saveVoicePolish = useCallback(
    async (nextDraft: VoicePolishDraft): Promise<boolean> => {
      setSaving(true);
      setErr('');
      try {
        const updated = await api<SettingsData>('/api/settings', {
          method: 'PATCH',
          body: { voicePolishModel: buildPayload(nextDraft) },
        });
        onSettingsUpdated(updated);
        setTouched(false);
        return true;
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          setErr(e.message);
        }
        return false;
      } finally {
        setSaving(false);
      }
    },
    [onSettingsUpdated],
  );

  const clearToFollowBg = useCallback(async () => {
    setMode('followBg');
    setDraft({ ...EMPTY_DRAFT });
    setTouched(false);
    setTestMsg(null);
    setErr('');
    await saveVoicePolish({ ...EMPTY_DRAFT, clearApiKey: true });
  }, [saveVoicePolish]);

  const saveCurrentOpenAI = useCallback(async (): Promise<boolean> => {
    const ok = await saveVoicePolish(draft);
    if (ok) onToast(t('saved'));
    return ok;
  }, [draft, saveVoicePolish, onToast, t]);

  const resetForm = useCallback(() => {
    setTouched(false);
    setErr('');
    setTestMsg(null);
    setMode(baseline.isDedicated ? 'dedicated' : 'followBg');
    setDraft({ ...baseline.draft });
  }, [baseline]);

  useEffect(() => {
    if (saveRef) saveRef.current = saveCurrentOpenAI;
    if (resetRef) resetRef.current = resetForm;
    return () => {
      if (saveRef) saveRef.current = null;
      if (resetRef) resetRef.current = null;
    };
  }, [saveRef, resetRef, saveCurrentOpenAI, resetForm]);

  const updateDraft = (patch: Partial<VoicePolishDraft>) => {
    setTouched(true);
    setTestMsg(null);
    setErr('');
    setDraft((prev) => ({ ...prev, ...patch }));
  };

  const runTest = async () => {
    setTesting(true);
    setTestMsg(null);
    setErr('');
    try {
      const res = await api<BackgroundModelTestResult>('/api/settings/voice-polish-model/test', {
        method: 'POST',
        body: buildPayload(draft),
      });
      if (res.ok) {
        const msg = t('voicePolishTestOk', { ms: res.latencyMs ?? 0 });
        setTestMsg({ ok: true, text: msg });
        onToast(msg);
      } else {
        setTestMsg({ ok: false, text: t('voicePolishTestFailed', { err: res.error || 'unknown error' }) });
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setTestMsg({ ok: false, text: t('voicePolishTestFailed', { err: e.message }) });
      }
    } finally {
      setTesting(false);
    }
  };

  const bgLabel = (settings?.backgroundModel?.effectiveLabel || '').trim();

  return (
    <div id="sTabVoice" className="tab-pane tab-anim">
      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('voicePolishModeLabel')}</h2>
        </div>

        <section id="sVoicePolishCard" className="set-card">
          <div className="set-sub-bar" role="radiogroup" aria-label={t('voicePolishModeLabel')}>
            <button
              type="button"
              id="sVoicePolishFollowBg"
              role="radio"
              aria-checked={mode === 'followBg'}
              className={`set-sub-btn${mode === 'followBg' ? ' on' : ''}`}
              disabled={saving}
              onClick={() => {
                if (mode !== 'followBg') {
                  void clearToFollowBg();
                }
              }}
            >
              {t('voicePolishModeFollowBg')}
            </button>
            <button
              type="button"
              id="sVoicePolishDedicated"
              role="radio"
              aria-checked={mode === 'dedicated'}
              className={`set-sub-btn${mode === 'dedicated' ? ' on' : ''}`}
              disabled={saving}
              onClick={() => {
                if (mode !== 'dedicated') {
                  setMode('dedicated');
                  setTouched(true);
                  setTestMsg(null);
                  setErr('');
                }
              }}
            >
              {t('voicePolishModeDedicated')}
            </button>
          </div>

          {mode === 'followBg' ? (
            <div className="bg-model-summary">
              <div className="bg-model-summary-meta">
                <span className={`bg-model-summary-val${bgLabel ? '' : ' muted'}`}>
                  {bgLabel
                    ? t('voicePolishFollowSummary', { label: bgLabel })
                    : t('voicePolishFollowUnconfigured')}
                </span>
              </div>
              {!bgLabel && onOpenModelsSettings && (
                <button type="button" className="mp" onClick={onOpenModelsSettings}>
                  {t('bgModelOpenModelsSettings')}
                </button>
              )}
            </div>
          ) : (
            <div className="set-stack">
              <div className="set-card-desc">{t('voicePolishDedicatedDesc')}</div>

              <div className="set-sub-bar" role="radiogroup" aria-label={t('bgModelProvider')}>
                <button
                  type="button"
                  id="sVoicePolishProviderHarness"
                  role="radio"
                  aria-checked={draft.provider === 'harness'}
                  className={`set-sub-btn${draft.provider === 'harness' ? ' on' : ''}`}
                  onClick={() => {
                    if (draft.provider !== 'harness') updateDraft({ provider: 'harness' });
                  }}
                >
                  {t('bgModelProviderHarness')}
                </button>
                <button
                  type="button"
                  id="sVoicePolishProviderOpenAI"
                  role="radio"
                  aria-checked={draft.provider === 'openai'}
                  className={`set-sub-btn${draft.provider === 'openai' ? ' on' : ''}`}
                  onClick={() => {
                    if (draft.provider !== 'openai') updateDraft({ provider: 'openai' });
                  }}
                >
                  {t('bgModelProviderOpenAI')}
                </button>
              </div>

              {draft.provider === 'harness' ? (
                <div className="fld">
                  <label htmlFor="sVoicePolishModel">{t('bgModelModel')}</label>
                  <ModelPickerField
                    id="sVoicePolishModel"
                    title={t('bgModelModel')}
                    value={draft.model}
                    harness={draft.harness}
                    harnesses={installedHarnesses}
                    settings={settings}
                    defaultHarness={defaultHarness}
                    models={models}
                    modelNames={modelNames}
                    lang={lang}
                    placeholder={t('bgModelModelPh')}
                    defaultRowModel=""
                    allowFollowParent
                    followParentLabel={t('bgModelHarnessAuto')}
                    disabled={installedHarnesses.length === 0}
                    onChangeHarnessModel={(nextH, nextM) => {
                      const next: VoicePolishDraft = { ...draft, provider: 'harness', harness: nextH, model: nextM };
                      setDraft(next);
                      setTestMsg(null);
                      setErr('');
                      if (nextH) void onLoadModels(nextH);
                      void saveVoicePolish(next);
                    }}
                    onLoadModels={onLoadModels}
                  />
                </div>
              ) : (
                <div className="set-stack">
                  <div className="two">
                    <div className="fld">
                      <label htmlFor="sVoicePolishBaseUrl">{t('bgModelBaseUrl')}</label>
                      <input
                        id="sVoicePolishBaseUrl"
                        className="mono"
                        spellCheck={false}
                        placeholder={t('bgModelBaseUrlPh')}
                        value={draft.baseUrl}
                        onChange={(e) => updateDraft({ baseUrl: e.target.value })}
                      />
                    </div>
                    <div className="fld">
                      <label htmlFor="sVoicePolishOpenAIModel">{t('bgModelModel')}</label>
                      <input
                        id="sVoicePolishOpenAIModel"
                        className="mono"
                        spellCheck={false}
                        placeholder={t('bgModelOpenAIModelPh')}
                        value={draft.model}
                        onChange={(e) => updateDraft({ model: e.target.value })}
                      />
                    </div>
                  </div>
                  <div className="fld">
                    <label htmlFor="sVoicePolishApiKey">{t('bgModelApiKey')}</label>
                    <div className="bg-model-key-row">
                      <input
                        id="sVoicePolishApiKey"
                        type="password"
                        className="mono"
                        autoComplete="off"
                        placeholder={hasSavedKey ? t('bgModelApiKeySetPh') : t('bgModelApiKeyPh')}
                        value={draft.apiKey}
                        onChange={(e) => updateDraft({ apiKey: e.target.value, clearApiKey: false })}
                      />
                      {hasSavedKey && (
                        <button type="button" className="mp" onClick={() => updateDraft({ apiKey: '', clearApiKey: true })}>
                          {t('bgModelApiKeyClear')}
                        </button>
                      )}
                    </div>
                  </div>
                </div>
              )}

              <div className="bg-model-actions">
                {draft.provider === 'openai' && (
                  <button
                    type="button"
                    id="sVoicePolishSaveBtn"
                    className="mp go"
                    disabled={!isOpenAIDirty || saving}
                    onClick={() => void saveCurrentOpenAI()}
                  >
                    {saving ? t('saving') : t('save')}
                  </button>
                )}
                <button
                  type="button"
                  id="sVoicePolishTestBtn"
                  className="mp"
                  disabled={testing || !hasAnyDedicatedValue}
                  onClick={() => void runTest()}
                >
                  {testing ? t('voicePolishTesting') : t('voicePolishTestBtn')}
                </button>
                <button
                  type="button"
                  id="sVoicePolishClearBtn"
                  className="mp"
                  disabled={testing || saving}
                  onClick={() => void clearToFollowBg()}
                >
                  {t('voicePolishClearBtn')}
                </button>
              </div>

              {err && <div className="err">{err}</div>}
              {testMsg && <div className={testMsg.ok ? 'bg-model-test-ok' : 'err'}>{testMsg.text}</div>}
            </div>
          )}
        </section>

        <div className="set-group-ft">{t('voicePolishDesc')}</div>
      </div>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('voiceWebLocalNoteTitle')}</h2>
        </div>
        <section className="set-card">
          <div className="set-card-desc">{t('voiceWebLocalNoteDesc')}</div>
        </section>
      </div>
    </div>
  );
};
