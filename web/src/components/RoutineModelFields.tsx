import React, { useMemo } from 'react';
import type { ResolvedLang, SettingsData } from '../types';
import { resolveRoutineModelContext } from '../lib/composerModel';
import {
  harnessDisplayLabel,
  harnessSelectionLabel,
  installedHarnesses,
} from '../lib/harnesses';
import { translate } from '../lib/i18n';
import { ModelPickerField } from './ModelPickerField';

export interface RoutineModelFieldsProps {
  idPrefix: string;
  botHarness: string;
  botModel: string;
  harness: string;
  model: string;
  onHarnessChange: (next: string) => void;
  onModelChange: (next: string) => void;
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<unknown>;
  lang: ResolvedLang;
}

export const RoutineModelFields: React.FC<RoutineModelFieldsProps> = ({
  idPrefix,
  botHarness,
  botModel,
  harness,
  model,
  onHarnessChange,
  onModelChange,
  settings,
  models,
  modelNames = {},
  onLoadModels,
  lang,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const installed = useMemo(() => installedHarnesses(settings), [settings]);
  const botHarnessLabel = harnessDisplayLabel(botHarness, settings);
  const { effectiveHarness, isFollowingBot, resolvedDefaultModel } = useMemo(
    () =>
      resolveRoutineModelContext({
        routineHarness: harness,
        botHarness,
        botModel,
        settings,
      }),
    [harness, botHarness, botModel, settings]
  );

  const followBotLabel = botHarnessLabel
    ? t('rtHarnessFollowBot', { harness: botHarnessLabel })
    : t('rtHarnessFollowBotPlain');

  const trimmedHarness = harness.trim();
  const hasUninstalledSelected =
    Boolean(trimmedHarness) && !installed.some((h) => h.id === trimmedHarness);

  return (
    <div className="two">
      <div className="fld">
        <label htmlFor={`${idPrefix}Harness`}>
          {t('statHarness')} <em>{t('rtOptional')}</em>
        </label>
        <select
          id={`${idPrefix}Harness`}
          value={trimmedHarness}
          onChange={(e) => {
            const nextH = e.target.value;
            if (nextH === trimmedHarness) return;
            onHarnessChange(nextH);
            onModelChange('');
            const targetLoadHarness =
              nextH.trim() || botHarness.trim() || settings?.defaultHarness?.trim() || '';
            if (targetLoadHarness) {
              void onLoadModels?.(targetLoadHarness);
            }
          }}
        >
          <option value="">{followBotLabel}</option>
          {hasUninstalledSelected && (
            <option value={trimmedHarness} disabled>
              {harnessSelectionLabel(trimmedHarness, settings, t('notInstalled'))}
            </option>
          )}
          {installed.map((h) => (
            <option key={h.id} value={h.id}>
              {h.label}
            </option>
          ))}
        </select>
      </div>
      <div className="fld">
        <label htmlFor={`${idPrefix}Model`}>
          {t('model')} <em>{t('rtOptional')}</em>
        </label>
        <ModelPickerField
          id={`${idPrefix}Model`}
          title={t('model')}
          value={model}
          onChange={onModelChange}
          harness={effectiveHarness}
          harnesses={settings?.harnesses}
          models={models}
          modelNames={modelNames}
          lang={lang}
          placeholder={isFollowingBot ? t('rtModelPh') : t('rtModelHarnessPh')}
          resolvedDefaultModel={resolvedDefaultModel}
          onLoadModels={onLoadModels}
        />
      </div>
    </div>
  );
};
