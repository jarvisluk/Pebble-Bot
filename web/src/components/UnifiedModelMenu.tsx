import React, { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import type { HarnessInfo, ResolvedLang, SettingsData } from '../types';
import {
  findGroupedModel,
  formatCompactModelSummary,
  formatModelDisplayName,
  groupModelVariants,
  pickModelVariant,
  resolveGroupDisplayName,
  resolveHarnessDefaultModel,
  splitModelRoutePrefix,
  type GroupedModel,
} from '../lib/composerModel';
import { translate } from '../lib/i18n';
import { HarnessIcon } from './HarnessIcon';

export interface UnifiedModelMenuProps {
  title: string;
  harnesses: HarnessInfo[];
  selectedHarness: string;
  selectedModel: string;
  settings?: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  unifiedHarnessMode?: boolean;
  allowFollowParent?: boolean;
  followParentLabel?: string;
  followParentSub?: string;
  allowDefault?: boolean;
  defaultRowModel?: string;
  loading?: boolean;
  saving?: boolean;
  headerOptions?: React.ReactNode;
  onDraftChange?: (harness: string, model: string) => void;
  onConfirm: (harness: string, model: string) => void;
  onClose: () => void;
  onLoadModels?: (harness: string, force?: boolean) => Promise<unknown>;
  popRef?: React.RefObject<HTMLDivElement | null>;
  popStyle?: React.CSSProperties;
  testIdPrefix?: string;
}

const renderCheckmark = (checked: boolean) => (
  <span className="cset-check" aria-hidden="true">
    {checked ? (
      <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round">
        <path d="M3.5 8.5L6.5 11.5L12.5 4.8" />
      </svg>
    ) : null}
  </span>
);

export const UnifiedModelMenu: React.FC<UnifiedModelMenuProps> = ({
  title,
  harnesses,
  selectedHarness,
  selectedModel,
  settings,
  models,
  modelNames = {},
  lang,
  unifiedHarnessMode = true,
  allowFollowParent = false,
  followParentLabel = '',
  followParentSub = '',
  allowDefault = true,
  defaultRowModel,
  loading = false,
  saving = false,
  headerOptions,
  onDraftChange,
  onConfirm,
  onClose,
  onLoadModels,
  popRef,
  popStyle,
  testIdPrefix = 'modelPicker',
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const thinkingSelectId = useId();
  const searchRef = useRef<HTMLInputElement | null>(null);
  const mountedRef = useRef(true);

  const [draftHarness, setDraftHarness] = useState(selectedHarness.trim());
  const [draftModel, setDraftModel] = useState(selectedModel.trim());
  const [query, setQuery] = useState('');
  const [expandedHarnesses, setExpandedHarnesses] = useState<Set<string>>(() => {
    const initial = selectedHarness.trim() || harnesses[0]?.id || '';
    return new Set(initial ? [initial] : []);
  });
  const [loadingMap, setLoadingMap] = useState<Record<string, boolean>>({});

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const triggerLoadModels = useCallback(
    async (harnessId: string, force = false) => {
      if (!harnessId || !onLoadModels) return;
      if (!force && models[harnessId] && models[harnessId].length > 0) return;
      setLoadingMap((prev) => ({ ...prev, [harnessId]: true }));
      try {
        await onLoadModels(harnessId, force);
      } finally {
        if (mountedRef.current) {
          setLoadingMap((prev) => ({ ...prev, [harnessId]: false }));
        }
      }
    },
    [models, onLoadModels]
  );

  useEffect(() => {
    const target = selectedHarness.trim() || harnesses[0]?.id || '';
    if (target && (!models[target] || models[target].length === 0)) {
      void triggerLoadModels(target, false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const primaryEntry = harnesses[0] || null;
  const otherEntries = harnesses.slice(1);
  const trimmedQuery = query.trim();
  const lowerQuery = trimmedQuery.toLowerCase();

  const updateDraft = useCallback(
    (nextHarness: string, nextModel: string) => {
      setDraftHarness(nextHarness);
      setDraftModel(nextModel);
      onDraftChange?.(nextHarness, nextModel);
    },
    [onDraftChange]
  );

  const toggleHarnessExpand = (harnessId: string) => {
    const willExpand = !expandedHarnesses.has(harnessId);
    setExpandedHarnesses((prev) => {
      const next = new Set(prev);
      if (next.has(harnessId)) next.delete(harnessId);
      else next.add(harnessId);
      return next;
    });
    if (willExpand && (!models[harnessId] || models[harnessId].length === 0)) {
      void triggerLoadModels(harnessId, false);
    }
  };

  const activeThinkingMatch = useMemo(() => {
    const effectiveH = draftHarness || primaryEntry?.id || '';
    const target =
      draftModel ||
      (allowDefault
        ? (defaultRowModel !== undefined ? defaultRowModel : resolveHarnessDefaultModel(effectiveH, settings)).trim()
        : '');
    if (!target) return null;
    const order = [
      ...(effectiveH ? [effectiveH] : []),
      ...harnesses.map((h) => h.id).filter((hid) => hid !== effectiveH),
    ];
    for (const hid of order) {
      const groups = groupModelVariants(models[hid] || []);
      const match = findGroupedModel(groups, target);
      if (match && match.group.hasVariants) return match;
    }
    return null;
  }, [draftHarness, draftModel, primaryEntry, allowDefault, defaultRowModel, settings, harnesses, models]);

  const thinkingGroup = activeThinkingMatch?.group || null;
  const activeThinkingVariant = activeThinkingMatch?.variant || null;

  const inAnyCatalog = useMemo(() => {
    if (!draftModel) return false;
    return harnesses.some((h) => Boolean(findGroupedModel(groupModelVariants(models[h.id] || []), draftModel)));
  }, [draftModel, harnesses, models]);

  const matchesAnyExactCatalog = useMemo(() => {
    if (!trimmedQuery) return true;
    return harnesses.some((h) => {
      const hNames = modelNames[h.id];
      return groupModelVariants(models[h.id] || []).some(
        (g) =>
          g.id.toLowerCase() === lowerQuery ||
          resolveGroupDisplayName(g, hNames).toLowerCase() === lowerQuery ||
          g.variants.some((v) => v.modelId.toLowerCase() === lowerQuery)
      );
    });
  }, [trimmedQuery, lowerQuery, harnesses, models, modelNames]);

  const showFollowRow =
    allowFollowParent &&
    (!lowerQuery ||
      followParentLabel.toLowerCase().includes(lowerQuery) ||
      followParentSub.toLowerCase().includes(lowerQuery) ||
      'auto'.includes(lowerQuery) ||
      'default'.includes(lowerQuery));
  const isFollowSelected = allowFollowParent && draftHarness === '' && draftModel === '';

  const targetCustomHarness = draftHarness || primaryEntry?.id || '';
  const showCustomModelOption = Boolean(trimmedQuery && !matchesAnyExactCatalog && targetCustomHarness);

  const renderModelList = (h: HarnessInfo, isPrimary: boolean) => {
    const rawCatalog = models[h.id] || [];
    const hNames = modelNames[h.id];
    const groupedBase = groupModelVariants(rawCatalog);
    const shouldIncludeSavedCustom =
      Boolean(draftModel) &&
      (unifiedHarnessMode ? draftHarness === h.id && !findGroupedModel(groupedBase, draftModel) : isPrimary && !inAnyCatalog);
    const groupedWithSelected: GroupedModel[] = shouldIncludeSavedCustom
      ? [{ id: draftModel, hasVariants: false, variants: [{ level: '', modelId: draftModel }], defaultModelId: draftModel }, ...groupedBase]
      : groupedBase;
    const filteredGroups = !lowerQuery
      ? groupedWithSelected
      : groupedWithSelected.filter((g) => {
          const display = resolveGroupDisplayName(g, hNames).toLowerCase();
          return (
            g.id.toLowerCase().includes(lowerQuery) ||
            display.includes(lowerQuery) ||
            g.variants.some((v) => v.modelId.toLowerCase().includes(lowerQuery))
          );
        });

    const resolvedDefRaw =
      defaultRowModel !== undefined && !unifiedHarnessMode
        ? defaultRowModel.trim()
        : resolveHarnessDefaultModel(h.id, settings);
    const resolvedDefDisplay = resolvedDefRaw ? formatCompactModelSummary(resolvedDefRaw, rawCatalog, hNames, t) : '';
    const defaultLabel = t('defaultModelLabel');
    const allowDefaultInThisHarness = allowDefault && (unifiedHarnessMode || isPrimary);
    const showDefaultRow =
      allowDefaultInThisHarness &&
      (!lowerQuery ||
        defaultLabel.toLowerCase().includes(lowerQuery) ||
        'default'.includes(lowerQuery) ||
        resolvedDefRaw.toLowerCase().includes(lowerQuery) ||
        resolvedDefDisplay.toLowerCase().includes(lowerQuery));
    const isLoading = Boolean(loadingMap[h.id]) || (isPrimary && loading);
    const isDefaultSelected = unifiedHarnessMode ? draftHarness === h.id && draftModel === '' : draftModel === '';
    const showCustomRow = showCustomModelOption && targetCustomHarness === h.id && draftModel !== trimmedQuery;

    return (
      <div className="cset-list" role="listbox" aria-label={h.label || h.id}>
        {showDefaultRow && (
          <button
            type="button"
            role="option"
            aria-selected={isDefaultSelected}
            className={`cset-row${isDefaultSelected ? ' sel' : ''}`}
            onClick={() => updateDraft(unifiedHarnessMode ? h.id : draftHarness, '')}
          >
            <span className="cset-row-name">{defaultLabel}</span>
            {resolvedDefDisplay && (
              <span className="cset-row-sub" title={resolvedDefRaw}>
                {resolvedDefDisplay}
              </span>
            )}
            {renderCheckmark(isDefaultSelected)}
          </button>
        )}

        {filteredGroups.map((group) => {
          const matchesGroup = Boolean(draftModel) && (draftModel === group.id || group.variants.some((v) => v.modelId === draftModel));
          const selected = matchesGroup && (!unifiedHarnessMode || harnesses.length === 1 || draftHarness === h.id);
          const displayName = resolveGroupDisplayName(group, hNames);
          const { prefix: routePrefix } = splitModelRoutePrefix(group.id);
          return (
            <button
              key={group.id}
              type="button"
              role="option"
              aria-selected={selected}
              className={`cset-row${selected ? ' sel' : ''}`}
              title={group.id}
              onClick={() => updateDraft(h.id, pickModelVariant(group, activeThinkingVariant?.level, trimmedQuery))}
            >
              {routePrefix ? (
                <span className="cset-row-stack">
                  <span className="cset-row-name">{displayName}</span>
                  <span className="cset-row-route">{routePrefix}</span>
                </span>
              ) : (
                <span className="cset-row-name">{displayName}</span>
              )}
              {renderCheckmark(selected)}
            </button>
          );
        })}

        {isLoading && filteredGroups.length === 0 && <div className="cset-hint">{t('ubLoadingModels')}</div>}

        {!isLoading && !showDefaultRow && filteredGroups.length === 0 && !showCustomRow && (
          <div className="cset-hint">{trimmedQuery ? t('noMatchingModels') : t('ubNoModelsFound')}</div>
        )}

        {showCustomRow && (
          <button
            type="button"
            role="option"
            aria-selected={draftHarness === h.id && draftModel === trimmedQuery}
            className={`cset-row cset-row-custom${draftHarness === h.id && draftModel === trimmedQuery ? ' sel' : ''}`}
            onClick={() => updateDraft(h.id, trimmedQuery)}
          >
            <span className="cset-row-name">{t('useCustomModel', { model: trimmedQuery })}</span>
            {renderCheckmark(draftHarness === h.id && draftModel === trimmedQuery)}
          </button>
        )}
      </div>
    );
  };

  return (
    <div ref={popRef} className="cset-pop" style={popStyle} role="dialog" aria-label={title}>
      <div className="cset-hd">
        <button
          type="button"
          className="cset-icon-btn"
          aria-label={t('cancel')}
          title={t('cancel')}
          disabled={saving}
          onClick={onClose}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round">
            <path d="M18 6L6 18M6 6l12 12" />
          </svg>
        </button>
        <h3 className="cset-title">{title}</h3>
        <button
          type="button"
          data-testid={`${testIdPrefix}.done`}
          className={`cset-confirm-btn${saving ? ' loading' : ''}`}
          aria-label={t('done')}
          title={t('done')}
          aria-busy={saving}
          disabled={saving}
          onClick={() => onConfirm(draftHarness.trim(), draftModel.trim())}
        >
          {saving ? (
            <span className="cset-spin" aria-hidden="true" />
          ) : (
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round">
              <path d="M5 13l4 4L19 7" />
            </svg>
          )}
        </button>
      </div>

      <div className="cset-body">
        {(Boolean(thinkingGroup) || Boolean(headerOptions)) && (
          <div className="cset-opt-sec">
            {thinkingGroup && activeThinkingVariant && (
              <div className="cset-opt-row">
                <label htmlFor={thinkingSelectId} className="cset-opt-lbl">
                  {t('thinkingLevel')}
                </label>
                <select
                  id={thinkingSelectId}
                  className="cset-opt-sel"
                  value={activeThinkingVariant.modelId}
                  disabled={saving}
                  onChange={(e) => updateDraft(draftHarness, e.target.value)}
                >
                  {thinkingGroup.variants.map((v) => (
                    <option key={v.modelId} value={v.modelId}>
                      {v.level ? t(`thinkingLevel_${v.level}`) : t('defaultModelLabel')}
                    </option>
                  ))}
                </select>
              </div>
            )}
            {headerOptions}
          </div>
        )}

        {showFollowRow && (
          <div className="cset-list cset-follow-sec" role="listbox" aria-label={followParentLabel}>
            <button
              type="button"
              role="option"
              aria-selected={isFollowSelected}
              className={`cset-row${isFollowSelected ? ' sel' : ''}`}
              onClick={() => updateDraft('', '')}
            >
              <span className="cset-row-name">{followParentLabel}</span>
              {followParentSub && <span className="cset-row-sub">{followParentSub}</span>}
              {renderCheckmark(isFollowSelected)}
            </button>
          </div>
        )}

        {primaryEntry ? (
          <div className="cset-group">
            <div className="cset-group-hd is-primary">
              <div className="cset-group-id">
                <HarnessIcon id={primaryEntry.id} />
                <span className="cset-group-name">{primaryEntry.label || primaryEntry.id}</span>
                {models[primaryEntry.id] !== undefined && (
                  <span className="cset-group-count">{groupModelVariants(models[primaryEntry.id]).length}</span>
                )}
              </div>
              {onLoadModels && (
                <button
                  type="button"
                  className={`cset-refresh-btn${loadingMap[primaryEntry.id] ? ' spinning' : ''}`}
                  aria-label={t('refresh')}
                  title={t('refresh')}
                  disabled={Boolean(loadingMap[primaryEntry.id])}
                  onClick={() => void triggerLoadModels(primaryEntry.id, true)}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M21 12a9 9 0 1 1-2.64-6.36" />
                    <path d="M21 3v6h-6" />
                  </svg>
                </button>
              )}
            </div>
            {renderModelList(primaryEntry, true)}
          </div>
        ) : (
          <div className="cset-list">
            {allowDefault && (
              <button
                type="button"
                role="option"
                aria-selected={draftModel === ''}
                className={`cset-row${draftModel === '' ? ' sel' : ''}`}
                onClick={() => updateDraft(draftHarness, '')}
              >
                <span className="cset-row-name">{t('defaultModelLabel')}</span>
                {renderCheckmark(draftModel === '')}
              </button>
            )}
            {draftModel && (
              <button
                type="button"
                role="option"
                aria-selected
                className="cset-row sel"
                onClick={() => updateDraft(draftHarness, draftModel)}
              >
                <span className="cset-row-name">{formatModelDisplayName(draftModel)}</span>
                {renderCheckmark(true)}
              </button>
            )}
            {trimmedQuery && trimmedQuery !== draftModel ? (
              <button
                type="button"
                role="option"
                aria-selected={false}
                className="cset-row cset-row-custom"
                onClick={() => updateDraft(draftHarness, trimmedQuery)}
              >
                <span className="cset-row-name">{t('useCustomModel', { model: trimmedQuery })}</span>
                {renderCheckmark(false)}
              </button>
            ) : !draftModel ? (
              <div className="cset-hint">{t('ubNoModelsFound')}</div>
            ) : null}
          </div>
        )}

        {otherEntries.length > 0 && (
          <div className="cset-others">
            {otherEntries.map((h) => {
              const hModels = models[h.id] || [];
              const hNames = modelNames[h.id];
              const hGrouped = groupModelVariants(hModels);
              const hasSearchHit =
                Boolean(lowerQuery) &&
                hGrouped.some(
                  (g) =>
                    g.id.toLowerCase().includes(lowerQuery) ||
                    resolveGroupDisplayName(g, hNames).toLowerCase().includes(lowerQuery) ||
                    g.variants.some((v) => v.modelId.toLowerCase().includes(lowerQuery))
                );
              const isExpanded = expandedHarnesses.has(h.id) || hasSearchHit;
              const knownCount = models[h.id] !== undefined ? hGrouped.length : undefined;
              const isSelectedHarness = draftHarness === h.id && (unifiedHarnessMode || Boolean(draftModel));
              return (
                <div key={h.id} className="cset-group cset-group-other">
                  <div className="cset-group-hd-wrap">
                    <button
                      type="button"
                      className={`cset-group-toggle${isSelectedHarness ? ' is-active' : ''}`}
                      aria-expanded={isExpanded}
                      onClick={() => toggleHarnessExpand(h.id)}
                    >
                      <HarnessIcon id={h.id} />
                      <span className="cset-group-name">{h.label || h.id}</span>
                      {knownCount !== undefined && <span className="cset-group-count">{knownCount}</span>}
                      <svg
                        className={`cset-chev${isExpanded ? ' open' : ''}`}
                        viewBox="0 0 16 16"
                        fill="none"
                        stroke="currentColor"
                        strokeWidth="1.8"
                        strokeLinecap="round"
                        strokeLinejoin="round"
                        aria-hidden="true"
                      >
                        <path d="M6 4l4 4-4 4" />
                      </svg>
                    </button>
                    {isExpanded && onLoadModels && (
                      <button
                        type="button"
                        className={`cset-refresh-btn${loadingMap[h.id] ? ' spinning' : ''}`}
                        aria-label={t('refresh')}
                        title={t('refresh')}
                        disabled={Boolean(loadingMap[h.id])}
                        onClick={(e) => {
                          e.stopPropagation();
                          void triggerLoadModels(h.id, true);
                        }}
                      >
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                          <path d="M21 12a9 9 0 1 1-2.64-6.36" />
                          <path d="M21 3v6h-6" />
                        </svg>
                      </button>
                    )}
                  </div>
                  {isExpanded && renderModelList(h, false)}
                </div>
              );
            })}
          </div>
        )}
      </div>

      <div className="cset-foot">
        <div className="cset-search">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <circle cx="11" cy="11" r="7" />
            <path d="M20 20l-3.5-3.5" />
          </svg>
          <input
            ref={searchRef}
            type="text"
            data-testid={`${testIdPrefix}.search`}
            value={query}
            placeholder={t('findModelPh')}
            aria-label={t('findModelPh')}
            spellCheck={false}
            autoComplete="off"
            onChange={(e) => setQuery(e.target.value)}
          />
          {query.length > 0 && (
            <button
              type="button"
              className="cset-search-clear"
              aria-label={t('memClearSearch')}
              onClick={() => {
                setQuery('');
                searchRef.current?.focus();
              }}
            >
              ×
            </button>
          )}
        </div>
      </div>
    </div>
  );
};
