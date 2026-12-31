import React, { useId } from 'react';
import type { ResolvedLang } from '../types';
import { translate } from '../lib/i18n';
import {
  ROUTINE_TEMPLATES,
  resolveRoutineTemplateDraft,
  type RoutineTemplateDraft,
  type RoutineTemplateId,
} from '../lib/routineTemplates';

export interface RoutineTemplateStripProps {
  lang: ResolvedLang;
  selectedId: RoutineTemplateId | '';
  disabled?: boolean;
  onSelect: (draft: RoutineTemplateDraft) => void;
}

export const RoutineTemplateStrip: React.FC<RoutineTemplateStripProps> = ({
  lang,
  selectedId,
  disabled = false,
  onSelect,
}) => {
  const labelId = useId();
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  return (
    <div className="rt-tpl-strip" role="group" aria-labelledby={labelId}>
      <span id={labelId} className="rt-tpl-label">
        {t('rtTplSectionTitle')}
      </span>
      <div className="rt-tpl-row">
        {ROUTINE_TEMPLATES.map((tpl) => {
          const name = t(tpl.nameKey);
          const summary = t(tpl.summaryKey);
          const selected = selectedId === tpl.id;
          return (
            <button
              key={tpl.id}
              type="button"
              className={`rt-tpl-chip${selected ? ' on' : ''}`}
              aria-pressed={selected}
              disabled={disabled}
              title={summary}
              onClick={() => {
                const draft = resolveRoutineTemplateDraft(tpl.id, lang);
                if (draft) onSelect(draft);
              }}
            >
              <span className="rt-tpl-title">{name}</span>
              <span className="rt-tpl-desc">{summary}</span>
              <span className="rt-tpl-cron">{tpl.cron}</span>
            </button>
          );
        })}
      </div>
    </div>
  );
};
