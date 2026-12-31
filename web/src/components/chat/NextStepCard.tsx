import '../../styles/features/cards.css';
import React, { useState } from 'react';
import type { NextStepCard as NextStepCardData, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';

export interface NextStepCardProps {
  messageId: string;
  card: NextStepCardData;
  isLatestActive: boolean;
  lang: ResolvedLang;
  onSelect?: (messageId: string, optionId: string) => Promise<boolean>;
}

export const NextStepCard: React.FC<NextStepCardProps> = ({
  messageId,
  card,
  isLatestActive,
  lang,
  onSelect,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [submittingId, setSubmittingId] = useState<string | null>(null);

  if (card.selectedOptionId) {
    const selectedLabel =
      card.selectedLabel ||
      card.options.find((opt) => opt.id === card.selectedOptionId)?.label ||
      card.selectedOptionId;
    return (
      <div className="ns-receipt" role="status" data-tier="L1">
        <svg className="ns-receipt-ico" viewBox="0 0 16 16" fill="none" aria-hidden="true">
          <path d="M3.2 8.4 6.5 11.7 12.8 4.6" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
        <span className="ns-receipt-txt">{t('nextStepSelected', { label: selectedLabel })}</span>
      </div>
    );
  }

  if (!isLatestActive || !card.options || card.options.length === 0) {
    return null;
  }

  const busy = submittingId !== null;
  const heading = (card.title || '').trim() || t('nextStepRecommended');

  const handleSelect = async (optionId: string) => {
    if (!onSelect || busy) return;
    setSubmittingId(optionId);
    try {
      await onSelect(messageId, optionId);
    } finally {
      setSubmittingId(null);
    }
  };

  return (
    <div className="ns-grid" role="group" aria-label={heading} data-tier="L3">
      <div className="ns-head">
        <span>{heading}</span>
      </div>
      <div className="ns-list">
        {card.options.map((opt, idx) => {
          const isPrimary = opt.style === 'primary' || (!opt.style && idx === 0);
          const isSubmittingThis = submittingId === opt.id;
          const tagLabel = isSubmittingThis
            ? t('nextStepSending')
            : isPrimary
              ? t('nextStepRecommended')
              : t('nextStepAlternative');
          return (
            <button
              key={opt.id}
              type="button"
              className={`ns-card${isPrimary ? ' is-primary' : ''}`}
              disabled={busy || !onSelect}
              aria-busy={isSubmittingThis ? 'true' : undefined}
              onClick={() => void handleSelect(opt.id)}
            >
              <span className="ns-ico" aria-hidden="true">
                {isPrimary ? (
                  <svg viewBox="0 0 16 16" fill="none">
                    <path d="M8 2.5 9.5 6.5 13.5 8 9.5 9.5 8 13.5 6.5 9.5 2.5 8 6.5 6.5 8 2.5Z" stroke="currentColor" strokeWidth="1.4" strokeLinejoin="round" />
                  </svg>
                ) : (
                  <svg viewBox="0 0 16 16" fill="none">
                    <path d="M3.5 8h9M9 4.5 12.5 8 9 11.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
                  </svg>
                )}
              </span>
              <span className="ns-copy">
                <span className="ns-label">{opt.label}</span>
                {opt.description ? <span className="ns-desc">{opt.description}</span> : null}
              </span>
              <span className="ns-tail">
                <span className="ns-tag">{tagLabel}</span>
                <svg
                  className="ns-arrow"
                  viewBox="0 0 12 12"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.6"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  aria-hidden="true"
                >
                  <path d="M4.5 2.8 7.8 6l-3.3 3.2" />
                </svg>
              </span>
            </button>
          );
        })}
      </div>
    </div>
  );
};
