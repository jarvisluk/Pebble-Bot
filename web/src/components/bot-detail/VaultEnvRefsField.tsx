import React, { useMemo } from 'react';
import type { ResolvedLang, VaultItemSummary } from '../../types';
import { translate } from '../../lib/i18n';

export function normalizeEnvRefs(refs?: readonly string[]): string[] {
  if (!refs || refs.length === 0) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of refs) {
    const v = raw.trim();
    if (!v || seen.has(v)) continue;
    seen.add(v);
    out.push(v);
  }
  return out;
}

export function areEnvRefsEqual(a?: readonly string[], b?: readonly string[]): boolean {
  const na = normalizeEnvRefs(a);
  const nb = normalizeEnvRefs(b);
  if (na.length !== nb.length) return false;
  for (let i = 0; i < na.length; i += 1) {
    if (na[i] !== nb[i]) return false;
  }
  return true;
}

interface VaultEnvRefsFieldProps {
  selectedRefs: string[];
  vaultItems: VaultItemSummary[];
  lang: ResolvedLang;
  disabled?: boolean;
  onChange: (next: string[]) => void;
}

export const VaultEnvRefsField: React.FC<VaultEnvRefsFieldProps> = ({
  selectedRefs,
  vaultItems,
  lang,
  disabled = false,
  onChange,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const normalized = useMemo(() => normalizeEnvRefs(selectedRefs), [selectedRefs]);
  const selectedSet = useMemo(() => new Set(normalized), [normalized]);
  const items = useMemo(() => {
    const list: Array<{ ref: string; title: string; detail: string }> = [];
    const seen = new Set<string>();
    for (const item of vaultItems) {
      if (item.kind !== 'system_key' || item.subkind !== 'api_env') continue;
      const id = (item.id || '').trim();
      if (!id || seen.has(id)) continue;
      seen.add(id);
      const keys = (item.envKeys || []).filter(Boolean).join(', ');
      list.push({ ref: id, title: item.title || id, detail: keys });
    }
    for (const ref of normalized) {
      if (!seen.has(ref)) {
        seen.add(ref);
        list.push({ ref, title: ref, detail: '' });
      }
    }
    return list;
  }, [vaultItems, normalized]);

  const toggle = (ref: string, checked: boolean) => {
    const next = normalized.filter((v) => v !== ref);
    if (checked) next.push(ref);
    onChange(next);
  };

  return (
    <div className="bot-proj-box">
      <div className="bot-proj-hint">{t('envRefsHint')}</div>
      {items.length === 0 ? (
        <div className="bot-proj-empty">{t('envRefsEmpty')}</div>
      ) : (
        <div className="bot-proj-list">
          {items.map((item) => (
            <label key={item.ref} className="bot-proj-item">
              <input
                type="checkbox"
                checked={selectedSet.has(item.ref)}
                disabled={disabled}
                onChange={(e) => toggle(item.ref, e.target.checked)}
              />
              <span className="bot-proj-item-main">
                <span className="bot-proj-item-name">{item.title}</span>
                {item.detail && item.detail !== item.title && (
                  <span className="bot-proj-item-id">{item.detail}</span>
                )}
              </span>
            </label>
          ))}
        </div>
      )}
    </div>
  );
};

interface VaultEnvRefsSectionProps {
  selectedRefs: string[];
  vaultItems: VaultItemSummary[];
  lang: ResolvedLang;
  disabled?: boolean;
  onChange: (next: string[]) => void;
}

export const VaultEnvRefsSection: React.FC<VaultEnvRefsSectionProps> = ({
  selectedRefs,
  vaultItems,
  lang,
  disabled = false,
  onChange,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const count = normalizeEnvRefs(selectedRefs).length;
  return (
    <div id="pVaultEnvRefs" className="bot-proj-sec">
      <div className="sec row-between">
        <span>{t('envRefsLabel')}</span>
        {count > 0 && <span className="mp">{t('envRefsCount', { n: count })}</span>}
      </div>
      <VaultEnvRefsField
        selectedRefs={selectedRefs}
        vaultItems={vaultItems}
        lang={lang}
        disabled={disabled}
        onChange={onChange}
      />
    </div>
  );
};
