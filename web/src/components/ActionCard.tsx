import React, { useEffect, useState } from 'react';
import type { ChatCard, ResolvedLang } from '../types';
import { translate } from '../lib/i18n';

interface ActionCardProps {
  card: ChatCard;
  lang: ResolvedLang;
  onRespond?: (cardId: string, actionId: string, selectedOption?: string) => Promise<void>;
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
  const explicitBadge = card.badge?.trim() || '';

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

  if (isTerminal) {
    const detail = card.status === 'confirmed' ? (card.resultSummary || card.resolvedLabel || '').trim() : '';
    return (
      <div className="ac-card is-terminal" role="region" aria-label={card.title}>
        <div className="ac-term-hd">
          <span className={`ac-dot ${card.status}`} aria-hidden="true" />
          <span className="ac-term-title">{card.title}</span>
          <span className={`ac-term-status ${card.status}`}>{t(statusLabelKey(card.status))}</span>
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
                onClick={() => void handleAction(act.id)}
              >
                {isThisBusy ? t('cardSubmitting') : act.label}
              </button>
            );
          })}
        </div>
      ) : null}
    </div>
  );
};
