import React, { useId, useMemo } from 'react';
import type { ProjectSummary, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';

export type AllowedProjectsMode = 'all' | 'selected';

export function normalizeAllowedProjects(ids?: readonly string[]): string[] {
  if (!ids || ids.length === 0) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of ids) {
    const id = raw.trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  out.sort();
  return out;
}

export function areAllowedProjectsEqual(
  a?: readonly string[],
  b?: readonly string[]
): boolean {
  const na = normalizeAllowedProjects(a);
  const nb = normalizeAllowedProjects(b);
  if (na.length !== nb.length) return false;
  for (let i = 0; i < na.length; i += 1) {
    if (na[i] !== nb[i]) return false;
  }
  return true;
}

export function formatAllowedProjectsSummary(
  mode: AllowedProjectsMode,
  selectedIds: readonly string[],
  t: (k: string, vars?: Record<string, string | number>) => string
): string {
  const normalized = normalizeAllowedProjects(selectedIds);
  if (mode === 'selected' && normalized.length > 0) {
    return t('botAllowedProjectsCount', { n: normalized.length });
  }
  return t('botAllowedProjectsAll');
}

interface BotAllowedProjectsFieldProps {
  mode: AllowedProjectsMode;
  selectedIds: string[];
  projects: ProjectSummary[];
  lang: ResolvedLang;
  disabled?: boolean;
  onChangeMode: (next: AllowedProjectsMode) => void;
  onChangeSelectedIds: (next: string[]) => void;
}

export const BotAllowedProjectsField: React.FC<BotAllowedProjectsFieldProps> = ({
  mode,
  selectedIds,
  projects,
  lang,
  disabled = false,
  onChangeMode,
  onChangeSelectedIds,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const radioName = useId();

  const selectedSet = useMemo(() => new Set(normalizeAllowedProjects(selectedIds)), [selectedIds]);

  const items = useMemo(() => {
    const list: Array<{ id: string; name: string }> = [];
    const seen = new Set<string>();
    for (const p of projects) {
      const id = p.config?.id?.trim();
      if (!id || seen.has(id)) continue;
      seen.add(id);
      list.push({ id, name: p.config.name?.trim() || id });
    }
    for (const id of selectedSet) {
      if (!seen.has(id)) {
        seen.add(id);
        list.push({ id, name: id });
      }
    }
    return list;
  }, [projects, selectedSet]);

  const toggleProject = (projectId: string, checked: boolean) => {
    const next = new Set(selectedSet);
    if (checked) {
      next.add(projectId);
    } else {
      next.delete(projectId);
    }
    onChangeSelectedIds(Array.from(next).sort());
  };

  return (
    <div className="bot-proj-box">
      <div className="bot-proj-radios" role="radiogroup" aria-label={t('botAllowedProjects')}>
        <label className="bot-proj-radio">
          <input
            type="radio"
            name={radioName}
            checked={mode === 'all'}
            disabled={disabled}
            onChange={() => onChangeMode('all')}
          />
          <span>{t('botAllowedProjectsAll')}</span>
        </label>
        <label className="bot-proj-radio">
          <input
            type="radio"
            name={radioName}
            checked={mode === 'selected'}
            disabled={disabled}
            onChange={() => onChangeMode('selected')}
          />
          <span>{t('botAllowedProjectsSelected')}</span>
        </label>
      </div>

      <div className="bot-proj-hint">{t('botAllowedProjectsHint')}</div>

      {mode === 'selected' &&
        (items.length === 0 ? (
          <div className="bot-proj-empty">{t('botAllowedProjectsEmpty')}</div>
        ) : (
          <div className="bot-proj-list">
            {items.map((item) => {
              const checked = selectedSet.has(item.id);
              return (
                <label key={item.id} className="bot-proj-item">
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={disabled}
                    onChange={(e) => toggleProject(item.id, e.target.checked)}
                  />
                  <span className="bot-proj-item-main">
                    <span className="bot-proj-item-name">{item.name}</span>
                    {item.name !== item.id && (
                      <span className="bot-proj-item-id">{item.id}</span>
                    )}
                  </span>
                </label>
              );
            })}
          </div>
        ))}
    </div>
  );
};

interface BotAllowedProjectsSectionProps {
  mode: AllowedProjectsMode;
  selectedIds: string[];
  projects: ProjectSummary[];
  lang: ResolvedLang;
  disabled?: boolean;
  onChangeMode: (next: AllowedProjectsMode) => void;
  onChangeSelectedIds: (next: string[]) => void;
}

export const BotAllowedProjectsSection: React.FC<BotAllowedProjectsSectionProps> = ({
  mode,
  selectedIds,
  projects,
  lang,
  disabled = false,
  onChangeMode,
  onChangeSelectedIds,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const summary = formatAllowedProjectsSummary(mode, selectedIds, t);

  return (
    <div id="pAllowedProjects" className="bot-proj-sec">
      <div className="sec row-between">
        <span>{t('botAllowedProjects')}</span>
        <span className="mp">{summary}</span>
      </div>
      <BotAllowedProjectsField
        mode={mode}
        selectedIds={selectedIds}
        projects={projects}
        lang={lang}
        disabled={disabled}
        onChangeMode={onChangeMode}
        onChangeSelectedIds={onChangeSelectedIds}
      />
    </div>
  );
};
