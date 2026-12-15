import React, { useMemo } from 'react';
import type { ResolvedLang, SettingsData } from '../types';
import { formatCompactModelSummary, resolveRoutineModelContext } from '../lib/composerModel';
import { harnessDisplayLabel, installedHarnesses } from '../lib/harnesses';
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
    () => resolveRoutineModelContext({ routineHarness: harness, botHarness, botModel, settings }),
    [harness, botHarness, botModel, settings]
  );
  const followBotLabel = botHarnessLabel
    ? t('rtHarnessFollowBot', { harness: botHarnessLabel })
    : t('rtHarnessFollowBotPlain');
  const followBotSub = useMemo(() => {
    if (!resolvedDefaultModel) return '';
    return formatCompactModelSummary(resolvedDefaultModel, models[effectiveHarness], modelNames[effectiveHarness], t);
  }, [resolvedDefaultModel, models, effectiveHarness, modelNames, t]);

  return (
    <div className="fld">
      <label htmlFor={`${idPrefix}Model`}>
        {t('model')} <em>{t('rtOptional')}</em>
      </label>
      <ModelPickerField
        id={`${idPrefix}Model`}
        title={t('model')}
        value={model}
        harness={harness.trim()}
        harnesses={installed}
        settings={settings}
        defaultHarness={botHarness.trim() || settings?.defaultHarness || ''}
        models={models}
        modelNames={modelNames}
        lang={lang}
        placeholder={isFollowingBot ? t('rtModelPh') : t('rtModelHarnessPh')}
        resolvedDefaultModel={resolvedDefaultModel}
        allowFollowParent
        followParentLabel={followBotLabel}
        followParentSub={followBotSub}
        onChangeHarnessModel={(nextH, nextM) => {
          onHarnessChange(nextH);
          onModelChange(nextM);
          const targetLoadHarness = nextH.trim() || botHarness.trim() || settings?.defaultHarness?.trim() || '';
          if (targetLoadHarness) {
            void onLoadModels?.(targetLoadHarness);
          }
        }}
        onLoadModels={onLoadModels}
      />
    </div>
  );
};
