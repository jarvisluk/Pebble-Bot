import React, { useState } from 'react';
import type {
  BackgroundModelProvider,
  BackgroundModelTestResult,
  HarnessInfo,
  ResolvedLang,
  SettingsData,
} from '../../types';
import { api } from '../../lib/api';
import { harnessSelectionLabel } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { ModelPickerField } from '../ModelPickerField';

export interface BackgroundModelDraft {
  provider: BackgroundModelProvider;
  harness: string;
  model: string;
  baseUrl: string;
  apiKey: string;
  clearApiKey: boolean;
}

interface BackgroundModelCardProps {
  settings: SettingsData | null;
  draft: BackgroundModelDraft;
  installedHarnesses: HarnessInfo[];
  defaultHarness: string;
  models: Record<string, string[]>;
  modelNames: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  onChange: (next: BackgroundModelDraft) => void;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
  onToast: (msg: string) => void;
}

export const BackgroundModelCard: React.FC<BackgroundModelCardProps> = ({
  settings,
  draft,
  installedHarnesses,
  defaultHarness,
  models,
  modelNames,
  lang,
  onChange,
  onLoadModels,
  onToast,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [testing, setTesting] = useState(false);
  const [testMsg, setTestMsg] = useState<{ ok: boolean; text: string } | null>(null);

  const savedCfg = settings?.backgroundModel;
  const hasSavedKey = Boolean(savedCfg?.hasApiKey) && !draft.clearApiKey;
  const effectiveHarness = draft.harness || defaultHarness;
  const hasAnyValue =
    draft.provider === 'openai'
      ? Boolean(draft.baseUrl.trim() || draft.model.trim() || draft.apiKey.trim() || hasSavedKey)
      : Boolean(draft.harness.trim() || draft.model.trim());

  const update = (patch: Partial<BackgroundModelDraft>) => {
    setTestMsg(null);
    onChange({ ...draft, ...patch });
  };

  const runTest = async () => {
    setTesting(true);
    setTestMsg(null);
    try {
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
      }
      const res = await api<BackgroundModelTestResult>('/api/settings/background-model/test', {
        method: 'POST',
        body,
      });
      if (res.ok) {
        const msg = t('bgModelTestOk', { ms: res.latencyMs ?? 0 });
        setTestMsg({ ok: true, text: msg });
        onToast(msg);
      } else {
        const msg = t('bgModelTestFailed', { err: res.error || 'unknown error' });
        setTestMsg({ ok: false, text: msg });
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setTestMsg({ ok: false, text: t('bgModelTestFailed', { err: e.message }) });
      }
    } finally {
      setTesting(false);
    }
  };

  const clearAll = () => {
    setTestMsg(null);
    onChange({
      provider: 'harness',
      harness: '',
      model: '',
      baseUrl: '',
      apiKey: '',
      clearApiKey: true,
    });
  };

  return (
    <div className="set-group">
      <div className="set-group-hd">
        <h2>{t('bgModelSection')}</h2>
      </div>

      <section id="sBgModelCard" className="set-card">
        <div className="set-sub-bar" role="radiogroup" aria-label={t('bgModelProvider')}>
          <button
            type="button"
            id="sBgProviderHarness"
            role="radio"
            aria-checked={draft.provider === 'harness'}
            className={`set-sub-btn${draft.provider === 'harness' ? ' on' : ''}`}
            onClick={() => {
              if (draft.provider !== 'harness') update({ provider: 'harness' });
            }}
          >
            {t('bgModelProviderHarness')}
          </button>
          <button
            type="button"
            id="sBgProviderOpenAI"
            role="radio"
            aria-checked={draft.provider === 'openai'}
            className={`set-sub-btn${draft.provider === 'openai' ? ' on' : ''}`}
            onClick={() => {
              if (draft.provider !== 'openai') update({ provider: 'openai' });
            }}
          >
            {t('bgModelProviderOpenAI')}
          </button>
        </div>

        {savedCfg?.legacyDreamModel && (
          <div className="set-card-desc">{t('bgModelLegacyHint')}</div>
        )}

        {draft.provider === 'harness' ? (
          <div className="two">
            <div className="fld">
              <label htmlFor="sBgHarness">{t('bgModelHarness')}</label>
              <select
                id="sBgHarness"
                value={draft.harness}
                disabled={installedHarnesses.length === 0}
                onChange={(e) => {
                  const nextH = e.target.value;
                  update({ harness: nextH, model: '' });
                  if (nextH) void onLoadModels(nextH);
                }}
              >
                <option value="">{t('bgModelHarnessAuto')}</option>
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
              </select>
            </div>
            <div className="fld">
              <label htmlFor="sBgModel">{t('bgModelModel')}</label>
              <ModelPickerField
                id="sBgModel"
                title={t('bgModelModel')}
                value={draft.model}
                onChange={(nextVal) => update({ model: nextVal })}
                harness={effectiveHarness}
                harnesses={settings?.harnesses}
                models={models}
                modelNames={modelNames}
                lang={lang}
                placeholder={t('bgModelModelPh')}
                defaultRowModel=""
                onLoadModels={onLoadModels}
              />
            </div>
          </div>
        ) : (
          <div className="set-stack">
            <div className="two">
              <div className="fld">
                <label htmlFor="sBgBaseUrl">{t('bgModelBaseUrl')}</label>
                <input
                  id="sBgBaseUrl"
                  className="mono"
                  spellCheck={false}
                  placeholder={t('bgModelBaseUrlPh')}
                  value={draft.baseUrl}
                  onChange={(e) => update({ baseUrl: e.target.value })}
                />
              </div>
              <div className="fld">
                <label htmlFor="sBgOpenAIModel">{t('bgModelModel')}</label>
                <input
                  id="sBgOpenAIModel"
                  className="mono"
                  spellCheck={false}
                  placeholder={t('bgModelOpenAIModelPh')}
                  value={draft.model}
                  onChange={(e) => update({ model: e.target.value })}
                />
              </div>
            </div>
            <div className="fld">
              <label htmlFor="sBgApiKey">{t('bgModelApiKey')}</label>
              <div className="bg-model-key-row">
                <input
                  id="sBgApiKey"
                  type="password"
                  className="mono"
                  autoComplete="off"
                  placeholder={hasSavedKey ? t('bgModelApiKeySetPh') : t('bgModelApiKeyPh')}
                  value={draft.apiKey}
                  onChange={(e) => update({ apiKey: e.target.value, clearApiKey: false })}
                />
                {hasSavedKey && (
                  <button
                    type="button"
                    className="mp"
                    onClick={() => update({ apiKey: '', clearApiKey: true })}
                  >
                    {t('bgModelApiKeyClear')}
                  </button>
                )}
              </div>
            </div>
          </div>
        )}

        <div className="bg-model-actions">
          <button
            type="button"
            id="sBgTestBtn"
            className="mp"
            disabled={testing || !hasAnyValue}
            onClick={() => void runTest()}
          >
            {testing ? t('bgModelTesting') : t('bgModelTestBtn')}
          </button>
          {hasAnyValue && (
            <button type="button" id="sBgClearBtn" className="mp" onClick={clearAll}>
              {t('bgModelClearBtn')}
            </button>
          )}
          {testMsg && (
            <span className={testMsg.ok ? 'bg-model-test-ok' : 'msg-err'}>{testMsg.text}</span>
          )}
        </div>
      </section>
      <p className="set-group-ft">{t('bgModelDesc')}</p>
    </div>
  );
};
