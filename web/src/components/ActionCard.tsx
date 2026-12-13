import React, { useEffect, useState } from 'react';
import type { ChatCard, ChatCardAction, HarnessInfo, ResolvedLang, SettingsData } from '../types';
import { translate } from '../lib/i18n';
import {
  ActionCardSettings,
  buildInitialSettingValues,
  formatAppliedSettingsSummary,
} from './ActionCardSettings';

interface ActionCardProps {
  card: ChatCard;
  lang: ResolvedLang;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onRespond?: (
    cardId: string,
    actionId: string,
    selectedOption?: string,
    values?: Record<string, unknown>
  ) => Promise<void>;
}

function statusLabelKey(status: string, isSettings: boolean): string {
  switch (status) {
    case 'confirmed':
      return isSettings ? 'cardStatusApplied' : 'cardStatusConfirmed';
    case 'dismissed':
      return 'cardStatusDismissed';
    case 'failed':
      return 'cardStatusFailed';
    default:
      return 'cardStatusPending';
  }
}

function actionBtnClass(style?: string): string {
  switch (style) {
    case 'primary':
      return 'btn go ac-btn ac-btn-primary';
    case 'danger':
      return 'btn ac-btn ac-btn-danger';
    default:
      return 'btn ac-btn ac-btn-ghost';
  }
}

function resolveActionLabel(act: ChatCardAction, t: (k: string) => string): string {
  const lbl = act.label.trim();
  if (act.kind === 'apply_settings' && lbl === 'Apply') return t('cardApplyAction');
  if (act.kind === 'dismiss' && lbl === 'Dismiss') return t('cardDismissAction');
  return lbl;
}

export const ActionCard: React.FC<ActionCardProps> = ({
  card,
  lang,
  settings,
  harnesses,
  models,
  modelNames,
  onLoadModels,
  onRespond,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const options = card.options || [];
  const fields = card.fields || [];
  const settingsItems = card.settings || [];
  const actions = card.actions || [];
  const initialOpt = card.selectedOption || options[0]?.id || '';
  const isSettingsCard = card.kind === 'settings' || settingsItems.length > 0;

  const [selectedOpt, setSelectedOpt] = useState<string>(initialOpt);
  const [draftValues, setDraftValues] = useState<Record<string, unknown>>(() =>
    buildInitialSettingValues(settingsItems)
  );
  const [submittingActionId, setSubmittingActionId] = useState<string | null>(null);
  const [localError, setLocalError] = useState<string>('');

  useEffect(() => {
    setSelectedOpt(card.selectedOption || (card.options?.[0]?.id ?? ''));
    setDraftValues(buildInitialSettingValues(card.settings || []));
    setLocalError('');
  }, [card.id, card.selectedOption, card.status, card.errorText]);

  const isTerminal = card.status === 'confirmed' || card.status === 'dismissed';
  const busy = submittingActionId !== null;
  const effectiveError = localError || (card.status === 'failed' ? card.errorText || '' : '');
  const explicitBadge = card.badge?.trim() || '';

  const handleAction = async (act: ChatCardAction) => {
    if (!onRespond || busy || isTerminal) return;
    setLocalError('');
    setSubmittingActionId(act.id);
    try {
      const sendValues = act.kind === 'apply_settings' && settingsItems.length > 0 ? draftValues : undefined;
      await onRespond(card.id, act.id, options.length > 0 ? selectedOpt : undefined, sendValues);
    } catch (e) {
      setLocalError(e instanceof Error ? e.message : String(e));
    } finally {
      setSubmittingActionId(null);
    }
  };

  if (card.kind === 'secret_receipt') {
    const statusKey =
      card.resolvedActionId === 'saved'
        ? 'secretReceiptSaved'
        : card.resolvedActionId === 'declined'
          ? 'secretReceiptDeclined'
          : card.resolvedActionId === 'takeover_requested'
            ? 'secretReceiptTakeover'
            : card.resolvedActionId === 'timed_out'
              ? 'secretReceiptTimedOut'
              : 'secretReceiptCancelled';
    const dotClass = card.resolvedActionId === 'saved' ? 'confirmed' : 'dismissed';
    return (
      <div className="ac-card is-terminal sc-receipt" role="region" aria-label={card.title}>
        <div className="ac-term-hd">
          <span className={`ac-dot ${dotClass}`} aria-hidden="true" />
          <span className="ac-term-title">{card.title}</span>
          {card.badge ? <span className="sc-receipt-badge">{card.badge}</span> : null}
          <span className={`ac-term-status ${dotClass}`}>{t(statusKey)}</span>
        </div>
      </div>
    );
  }

  if (isTerminal) {
    const settingsDetail =
      card.status === 'confirmed' && settingsItems.length > 0
        ? formatAppliedSettingsSummary(settingsItems, lang, settings, harnesses)
        : '';
    const detail =
      card.status === 'confirmed'
        ? (settingsDetail || card.resultSummary || card.resolvedLabel || '').trim()
        : '';
    return (
      <div className="ac-card is-terminal" role="region" aria-label={card.title}>
        <div className="ac-term-hd">
          <span className={`ac-dot ${card.status}`} aria-hidden="true" />
          <span className="ac-term-title">{card.title}</span>
          <span className={`ac-term-status ${card.status}`}>{t(statusLabelKey(card.status, isSettingsCard))}</span>
        </div>
        {detail ? <div className="ac-term-detail">{detail}</div> : null}
      </div>
    );
  }

  return (
    <div className="ac-card" role="region" aria-label={card.title}>
      {explicitBadge ? <div className="ac-eyebrow">{explicitBadge}</div> : null}

      <div className="ac-hd">
        <h4 className="ac-title">{card.title}</h4>
        {card.status === 'failed' ? (
          <span className="ac-status failed">
            <span className="ac-status-dot" aria-hidden="true" />
            {t('cardStatusFailed')}
          </span>
        ) : null}
      </div>

      {card.description ? <p className="ac-desc">{card.description}</p> : null}

      {fields.length > 0 ? (
        <dl className="ac-fields">
          {fields.map((field, idx) => (
            <div key={`${field.label}-${idx}`} className="ac-field-row">
              <dt className="ac-field-lbl">{field.label}</dt>
              <dd className={`ac-field-val${field.mono ? ' mono' : ''}`}>{field.value}</dd>
            </div>
          ))}
        </dl>
      ) : null}

      {settingsItems.length > 0 ? (
        <ActionCardSettings
          items={settingsItems}
          values={draftValues}
          disabled={busy}
          lang={lang}
          settings={settings}
          harnesses={harnesses}
          models={models}
          modelNames={modelNames}
          onLoadModels={onLoadModels}
          onChange={(slot, nextVal) => {
            setDraftValues((prev) => ({ ...prev, [slot]: nextVal }));
            if (localError) setLocalError('');
          }}
        />
      ) : null}

      {options.length > 0 ? (
        <div className="ac-opts" role="radiogroup" aria-label={card.title}>
          {options.map((opt) => {
            const checked = selectedOpt === opt.id;
            return (
              <button
                key={opt.id}
                type="button"
                role="radio"
                aria-checked={checked}
                disabled={busy}
                className={`ac-opt${checked ? ' on' : ''}`}
                onClick={() => {
                  setSelectedOpt(opt.id);
                  if (localError) setLocalError('');
                }}
              >
                <span className="ac-opt-radio" aria-hidden="true">
                  <span className="ac-opt-dot" />
                </span>
                <span className="ac-opt-main">
                  <span className="ac-opt-top">
                    <span className="ac-opt-lbl">{opt.label}</span>
                    {opt.badge ? <span className="ac-opt-badge">{opt.badge}</span> : null}
                  </span>
                  {opt.description ? <span className="ac-opt-desc">{opt.description}</span> : null}
                </span>
              </button>
            );
          })}
        </div>
      ) : null}

      {effectiveError ? (
        <div className="ac-err" role="alert">
          <div className="ac-err-main">{`${t('cardFailedPrefix')}${effectiveError}`}</div>
          <div className="ac-err-hint">{t('cardRetryHint')}</div>
        </div>
      ) : null}

      {actions.length > 0 ? (
        <div className="ac-acts">
          {actions.map((act) => {
            const isThisBusy = submittingActionId === act.id;
            return (
              <button
                key={act.id}
                type="button"
                disabled={busy || !onRespond}
                className={actionBtnClass(act.style)}
                onClick={() => void handleAction(act)}
              >
                {isThisBusy ? t('cardSubmitting') : resolveActionLabel(act, t)}
              </button>
            );
          })}
        </div>
      ) : null}
    </div>
  );
};
