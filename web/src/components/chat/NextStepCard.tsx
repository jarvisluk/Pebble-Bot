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
      <div className="ns-receipt" role="status">
        <span className="ns-receipt-dot" aria-hidden="true" />
        <span className="ns-receipt-txt">{t('nextStepSelected', { label: selectedLabel })}</span>
      </div>
    );
  }

  if (!isLatestActive || !card.options || card.options.length === 0) {
    return null;
  }

  const busy = submittingId !== null;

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
    <div className="ns-grid" role="group" aria-label={card.title || t('nextStepRecommended')}>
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
            <span className="ns-top">
              <span className="ns-tag">{tagLabel}</span>
              <svg
                className="ns-arrow"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2.2"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <path d="M5 12h14" />
                <path d="m13 6 6 6-6 6" />
              </svg>
            </span>
            <span className="ns-label">{opt.label}</span>
            {opt.description ? <span className="ns-desc">{opt.description}</span> : null}
          </button>
        );
      })}
    </div>
  );
};
