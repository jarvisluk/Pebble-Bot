import React from 'react';
import type { PriorityTier, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import {
  PRIORITY_TIERS,
  priorityTierDescKey,
  priorityTierLabelKey,
} from '../../lib/nodePriority';

interface LocalPriorityCardProps {
  tier: PriorityTier;
  saving: boolean;
  lang: ResolvedLang;
  onChange: (next: PriorityTier) => void;
}

export const LocalPriorityCard: React.FC<LocalPriorityCardProps> = ({
  tier,
  saving,
  lang,
  onChange,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  return (
    <section className="set-card" id="localPriorityBox">
      <div className="set-row node-prio-row">
        <div className="set-row-main">
          <label htmlFor="localPrioritySelect" className="set-row-lbl">
            {t('nodePriorityLabel')}
          </label>
          <div className="set-row-sub">{t(priorityTierDescKey(tier))}</div>
        </div>
        <div className="set-row-ctrl">
          <select
            id="localPrioritySelect"
            aria-label={t('nodePriorityLabel')}
            value={tier}
            disabled={saving}
            onChange={(e) => onChange(e.target.value as PriorityTier)}
          >
            {PRIORITY_TIERS.map((opt) => (
              <option key={opt} value={opt}>
                {t(priorityTierLabelKey(opt))}
              </option>
            ))}
          </select>
        </div>
      </div>
      <p className="set-card-desc">{t('nodePriorityHint')}</p>
    </section>
  );
};
