import React, { useEffect, useState } from 'react';
import type { ChatCard, ResolvedLang } from '../types';
import { translate } from '../lib/i18n';

interface ActionCardProps {
  card: ChatCard;
  lang: ResolvedLang;
  onRespond?: (cardId: string, actionId: string, selectedOption?: string) => Promise<void>;
}

function statusPillClass(status: string): string {
  switch (status) {
    case 'confirmed':
      return 'ac-status confirmed';
    case 'dismissed':
      return 'ac-status dismissed';
    case 'failed':
      return 'ac-status failed';
    default:
      return 'ac-status pending';
  }
}

function statusLabelKey(status: string): string {
  switch (status) {
    case 'confirmed':
      return 'cardStatusConfirmed';
    case 'dismissed':
      return 'cardStatusDismissed';
    case 'failed':
      return 'cardStatusFailed';
    default:
      return 'cardStatusPending';
  }
}

function kindLabelKey(kind?: string): string {
  switch (kind) {
    case 'choice':
      return 'cardKindChoice';
    case 'config':
      return 'cardKindConfig';
    case 'info':
      return 'cardKindInfo';
    default:
      return 'cardKindConfirm';
  }
}

function actionBtnClass(style?: string): string {
  switch (style) {
    case 'primary':
      return 'btn go ac-btn';
    case 'danger':
      return 'btn bad ac-btn';
    default:
      return 'btn ac-btn';
  }
}

export const ActionCard: React.FC<ActionCardProps> = ({ card, lang, onRespond }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const options = card.options || [];
  const fields = card.fields || [];
  const actions = card.actions || [];
  const initialOpt = card.selectedOption || options[0]?.id || '';

  const [selectedOpt, setSelectedOpt] = useState<string>(initialOpt);
  const [submittingActionId, setSubmittingActionId] = useState<string | null>(null);
  const [localError, setLocalError] = useState<string>('');

  useEffect(() => {
    setSelectedOpt(card.selectedOption || (card.options?.[0]?.id ?? ''));
    setLocalError('');
  }, [card.id, card.selectedOption, card.status, card.errorText]);

  const isTerminal = card.status === 'confirmed' || card.status === 'dismissed';
  const busy = submittingActionId !== null;
  const effectiveError = localError || (card.status === 'failed' ? card.errorText || '' : '');
  const badgeText = card.badge || (card.kind ? t(kindLabelKey(card.kind)) : '');

  const handleAction = async (actionId: string) => {
    if (!onRespond || busy || isTerminal) return;
    setLocalError('');
    setSubmittingActionId(actionId);
    try {
      await onRespond(card.id, actionId, options.length > 0 ? selectedOpt : undefined);
    } catch (e) {
      setLocalError(e instanceof Error ? e.message : String(e));
    } finally {
      setSubmittingActionId(null);
    }
  };

  const summaryText =
    card.status === 'confirmed'
      ? `${t('cardConfirmedPrefix')}${card.resultSummary || card.resolvedLabel || ''}`
      : t('cardDismissedSummary');

  return (
    <div
      className={`ac-card${isTerminal ? ' is-terminal' : ''}`}
      role="region"
      aria-label={card.title}
    >
      <div className="ac-hd">
        <div className="ac-hd-left">
          {badgeText ? <span className="ac-kind">{badgeText}</span> : null}
          <h4 className="ac-title">{card.title}</h4>
        </div>
        <span className={statusPillClass(card.status)}>{t(statusLabelKey(card.status))}</span>
      </div>

      {isTerminal ? (
        <div className={`ac-summary ${card.status}`}>
          <span className="ac-summary-dot" aria-hidden="true" />
          <span className="ac-summary-text">{summaryText}</span>
        </div>
      ) : (
        <>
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
                      {opt.description ? (
                        <span className="ac-opt-desc">{opt.description}</span>
                      ) : null}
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
                    onClick={() => void handleAction(act.id)}
                  >
                    {isThisBusy ? t('cardSubmitting') : act.label}
                  </button>
                );
              })}
            </div>
          ) : null}
        </>
      )}
    </div>
  );
};
