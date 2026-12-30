import '../styles/features/chat-model-menu.css';
import React, { memo, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import type { HarnessInfo, ResolvedLang, SettingsData } from '../types';
import {
  formatCompactModelSummary,
  formatModelDisplayName,
  formatThinkingLevelLabel,
  getModelCatalogIndex,
  pickModelVariant,
  resolveActiveThinkingMatch,
  resolveCatalogForModel,
  resolveEffectiveHarnessDefaultModel,
  resolveHarnessDefaultModel,
  splitModelRoutePrefix,
  type GroupedModel,
  type ModelCatalogIndex,
  type ModelCatalogRow,
  type ThinkingLevel,
} from '../lib/composerModel';
import { translate } from '../lib/i18n';
import { HarnessIcon } from './HarnessIcon';

const INITIAL_VISIBLE_ROWS = 60;
const VISIBLE_ROWS_STEP = 60;
const EMPTY_MODEL_NAMES: Record<string, Record<string, string>> = {};
const EMPTY_CATALOG: readonly string[] = [];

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
  preferredThinkingLevel?: string;
  headerOptions?: React.ReactNode;
  onDraftChange?: (harness: string, model: string) => void;
  onConfirm: (harness: string, model: string) => void;
  onClose: () => void;
  onLoadModels?: (harness: string, force?: boolean) => Promise<unknown>;
  popRef?: React.RefObject<HTMLDivElement | null>;
  popStyle?: React.CSSProperties;
  testIdPrefix?: string;
}

const CheckmarkIcon = (
  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round">
    <path d="M3.5 8.5L6.5 11.5L12.5 4.8" />
  </svg>
);

const renderCheckmark = (checked: boolean) => (
  <span className="cset-check" aria-hidden="true">
    {checked ? CheckmarkIcon : null}
  </span>
);

interface ModelOptionRowProps {
  harnessId: string;
  group: GroupedModel;
  displayName: string;
  routePrefix: string;
  selected: boolean;
  onPick: (harnessId: string, group: GroupedModel) => void;
}

export const ModelOptionRow = memo<ModelOptionRowProps>(({ harnessId, group, displayName, routePrefix, selected, onPick }) => {
  const handleClick = useCallback(() => onPick(harnessId, group), [onPick, harnessId, group]);
  return (
    <button
      type="button"
      role="option"
      aria-selected={selected}
      className={`cset-row${selected ? ' sel' : ''}`}
      title={group.id}
      onClick={handleClick}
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
});

interface HarnessSearchEntry {
  filteredCatalogRows: ModelCatalogRow[];
  hasSearchHit: boolean;
}

interface HarnessDefaultEntry {
  raw: string;
  display: string;
}

export const UnifiedModelMenu: React.FC<UnifiedModelMenuProps> = ({
  title,
  harnesses,
  selectedHarness,
  selectedModel,
  settings,
  models,
  modelNames = EMPTY_MODEL_NAMES,
  lang,
  unifiedHarnessMode = true,
  allowFollowParent = false,
  followParentLabel = '',
  followParentSub = '',
  allowDefault = true,
  defaultRowModel,
  loading = false,
  saving = false,
  preferredThinkingLevel = '',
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
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const didAutoScrollRef = useRef(false);
  const userTouchedDraftRef = useRef(false);
  const autoLoadedHarnessesRef = useRef<Set<string>>(new Set());
  const mountedRef = useRef(true);

  const cleanSelectedHarness = selectedHarness.trim();
  const cleanSelectedModel = selectedModel.trim();

  const resolvedInitialHarness = useMemo(() => {
    if (allowFollowParent && !cleanSelectedHarness && !cleanSelectedModel) return '';
    if (cleanSelectedHarness) return cleanSelectedHarness;
    const resolved = resolveCatalogForModel(cleanSelectedModel, '', harnesses, models, modelNames);
    return resolved.matchedHarnessId || harnesses[0]?.id || '';
  }, [allowFollowParent, cleanSelectedHarness, cleanSelectedModel, harnesses, models, modelNames]);

  const [draftHarness, setDraftHarness] = useState(resolvedInitialHarness);
  const [draftModel, setDraftModel] = useState(cleanSelectedModel);
  const [query, setQuery] = useState('');
  const [expandedHarnesses, setExpandedHarnesses] = useState<Set<string>>(() =>
    resolvedInitialHarness ? new Set([resolvedInitialHarness]) : new Set()
  );
  const [loadingMap, setLoadingMap] = useState<Record<string, boolean>>({});
  const [visibleLimit, setVisibleLimit] = useState(INITIAL_VISIBLE_ROWS);

  const modelsRef = useRef(models);
  modelsRef.current = models;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  // Respect late selectedHarness / selectedModel / async catalog updates before user interaction,
  // while never clobbering user edits once they interact with the draft.
  useEffect(() => {
    if (userTouchedDraftRef.current) return;
    setDraftHarness((prev) => (prev === resolvedInitialHarness ? prev : resolvedInitialHarness));
    setDraftModel((prev) => (prev === cleanSelectedModel ? prev : cleanSelectedModel));
    if (resolvedInitialHarness) {
      setExpandedHarnesses((prev) => {
        if (prev.has(resolvedInitialHarness)) return prev;
        const next = new Set(prev);
        next.add(resolvedInitialHarness);
        return next;
      });
    }
  }, [resolvedInitialHarness, cleanSelectedModel]);

  const triggerLoadModels = useCallback(
    async (harnessId: string, force = false) => {
      if (!harnessId || !onLoadModels) return;
      const cur = modelsRef.current[harnessId];
      if (!force && cur && cur.length > 0) return;
      setLoadingMap((prev) => (prev[harnessId] ? prev : { ...prev, [harnessId]: true }));
      try {
        await onLoadModels(harnessId, force);
      } finally {
        if (mountedRef.current) {
          setLoadingMap((prev) => (!prev[harnessId] ? prev : { ...prev, [harnessId]: false }));
        }
      }
    },
    [onLoadModels]
  );

  useEffect(() => {
    const target = resolvedInitialHarness || harnesses[0]?.id || '';
    if (!target || autoLoadedHarnessesRef.current.has(target)) return;
    autoLoadedHarnessesRef.current.add(target);
    if (!modelsRef.current[target] || modelsRef.current[target].length === 0) {
      void triggerLoadModels(target, false);
    }
  }, [resolvedInitialHarness, harnesses, triggerLoadModels]);

  const primaryEntry = harnesses[0] || null;
  const trimmedQuery = query.trim();
  const lowerQuery = trimmedQuery.toLowerCase();

  // Pre-memoize catalog index per harness so JSX loops and scroll/click renders never re-index.
  const harnessIndices = useMemo(() => {
    const map = new Map<string, ModelCatalogIndex>();
    for (let i = 0; i < harnesses.length; i++) {
      const h = harnesses[i];
      map.set(h.id, getModelCatalogIndex(models[h.id], modelNames[h.id]));
    }
    return map;
  }, [harnesses, models, modelNames]);

  // Pre-memoize search hit flags & filtered catalog rows per harness on query/catalog changes only.
  const harnessSearchState = useMemo(() => {
    const map = new Map<string, HarnessSearchEntry>();
    for (let i = 0; i < harnesses.length; i++) {
      const h = harnesses[i];
      const index = harnessIndices.get(h.id)!;
      if (!lowerQuery) {
        map.set(h.id, { filteredCatalogRows: index.rows, hasSearchHit: false });
      } else {
        const filtered: ModelCatalogRow[] = [];
        for (let j = 0; j < index.rows.length; j++) {
          const row = index.rows[j];
          if (row.searchHaystack.includes(lowerQuery)) {
            filtered.push(row);
          }
        }
        map.set(h.id, { filteredCatalogRows: filtered, hasSearchHit: filtered.length > 0 });
      }
    }
    return map;
  }, [harnesses, harnessIndices, lowerQuery]);

  // Pre-memoize per-harness default model raw ID and compact summary.
  const harnessDefaults = useMemo(() => {
    const map = new Map<string, HarnessDefaultEntry>();
    const cleanFallback = (defaultRowModel ?? '').trim();
    for (let i = 0; i < harnesses.length; i++) {
      const h = harnesses[i];
      const rawCatalog = models[h.id] || EMPTY_CATALOG;
      const hNames = modelNames[h.id];
      const raw =
        defaultRowModel !== undefined && !unifiedHarnessMode
          ? cleanFallback
          : resolveHarnessDefaultModel(h.id, settings);
      const display = raw ? formatCompactModelSummary(raw, rawCatalog, hNames, t) : '';
      map.set(h.id, { raw, display });
    }
    return map;
  }, [harnesses, models, modelNames, unifiedHarnessMode, defaultRowModel, settings, t]);

  const inAnyCatalog = useMemo(() => {
    if (!draftModel) return false;
    for (let i = 0; i < harnesses.length; i++) {
      const index = harnessIndices.get(harnesses[i].id);
      if (index && index.byModelId.has(draftModel)) return true;
    }
    return false;
  }, [draftModel, harnesses, harnessIndices]);

  const matchesAnyExactCatalog = useMemo(() => {
    if (!trimmedQuery) return true;
    for (let i = 0; i < harnesses.length; i++) {
      const index = harnessIndices.get(harnesses[i].id);
      if (index && index.exactLowerNames.has(lowerQuery)) return true;
    }
    return false;
  }, [trimmedQuery, lowerQuery, harnesses, harnessIndices]);

  // Auto-scroll to the selected model row once rendered, including when models load asynchronously
  // or when the selected model lies beyond INITIAL_VISIBLE_ROWS.
  const activeHarnessForScroll = draftHarness || primaryEntry?.id || '';
  const activeCatalogLoaded = Boolean(
    activeHarnessForScroll && models[activeHarnessForScroll] && models[activeHarnessForScroll].length > 0
  );
  const activeHarnessLoading = Boolean(
    (activeHarnessForScroll && loadingMap[activeHarnessForScroll]) ||
      (primaryEntry && activeHarnessForScroll === primaryEntry.id && loading)
  );

  useEffect(() => {
    if (didAutoScrollRef.current || userTouchedDraftRef.current || !draftModel) return;
    // If the active harness catalog is still loading and the model isn't in any loaded catalog yet,
    // wait for the catalog to arrive rather than locking auto-scroll onto the temporary custom row.
    if (activeHarnessLoading && !inAnyCatalog) return;
    const bodyEl = bodyRef.current;
    if (!bodyEl) return;
    const rafId = requestAnimationFrame(() => {
      if (!mountedRef.current || didAutoScrollRef.current || userTouchedDraftRef.current) return;
      const selectedEl = bodyRef.current?.querySelector<HTMLElement>('.cset-row.sel');
      if (!selectedEl) return;
      selectedEl.scrollIntoView({ block: 'nearest' });
      // Lock auto-scroll once the model is in the loaded catalog, or when the catalog is settled.
      if (inAnyCatalog || (activeCatalogLoaded && !activeHarnessLoading) || !onLoadModels) {
        didAutoScrollRef.current = true;
      }
    });
    return () => cancelAnimationFrame(rafId);
  }, [draftModel, activeCatalogLoaded, activeHarnessLoading, inAnyCatalog, expandedHarnesses, visibleLimit, onLoadModels]);

  const updateDraft = useCallback(
    (nextHarness: string, nextModel: string) => {
      userTouchedDraftRef.current = true;
      didAutoScrollRef.current = true;
      setDraftHarness(nextHarness);
      setDraftModel(nextModel);
      onDraftChange?.(nextHarness, nextModel);
    },
    [onDraftChange]
  );

  const toggleHarnessExpand = useCallback(
    (harnessId: string) => {
      setExpandedHarnesses((prev) => {
        const next = new Set(prev);
        if (next.has(harnessId)) {
          next.delete(harnessId);
        } else {
          next.add(harnessId);
          const cur = modelsRef.current[harnessId];
          if (!cur || cur.length === 0) {
            void triggerLoadModels(harnessId, false);
          }
        }
        return next;
      });
    },
    [triggerLoadModels]
  );

  const handleBodyScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
    const el = e.currentTarget;
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 180) {
      setVisibleLimit((prev) => prev + VISIBLE_ROWS_STEP);
    }
  }, []);

  const activeThinkingMatch = useMemo(
    () =>
      resolveActiveThinkingMatch({
        draftHarness,
        draftModel,
        harnesses,
        allowDefault,
        unifiedHarnessMode,
        defaultRowModel,
        settings,
        models,
        modelNames,
      }),
    [draftHarness, draftModel, harnesses, allowDefault, unifiedHarnessMode, defaultRowModel, settings, models, modelNames]
  );

  const thinkingGroup = activeThinkingMatch?.group || null;
  const activeThinkingVariant = activeThinkingMatch?.variant || null;

  const activeThinkingLevelRef = useRef<ThinkingLevel | '' | undefined>(
    activeThinkingVariant?.level || (preferredThinkingLevel.trim().toLowerCase() as ThinkingLevel | '')
  );
  const trimmedQueryRef = useRef(trimmedQuery);
  activeThinkingLevelRef.current =
    activeThinkingVariant?.level || (preferredThinkingLevel.trim().toLowerCase() as ThinkingLevel | '');
  trimmedQueryRef.current = trimmedQuery;

  const handlePickModel = useCallback(
    (harnessId: string, group: GroupedModel) => {
      updateDraft(harnessId, pickModelVariant(group, activeThinkingLevelRef.current, trimmedQueryRef.current));
    },
    [updateDraft]
  );

  const handleConfirmClick = useCallback(() => {
    onConfirm(draftHarness.trim(), draftModel.trim());
  }, [onConfirm, draftHarness, draftModel]);

  const handleFollowClick = useCallback(() => {
    updateDraft('', '');
  }, [updateDraft]);

  const effectiveThinkingHarness = draftHarness || resolvedInitialHarness || primaryEntry?.id || '';
  const handleThinkingChange = useCallback(
    (e: React.ChangeEvent<HTMLSelectElement>) => {
      updateDraft(effectiveThinkingHarness, e.target.value);
    },
    [updateDraft, effectiveThinkingHarness]
  );

  const handleQueryChange = useCallback((e: React.ChangeEvent<HTMLInputElement>) => {
    setQuery(e.target.value);
  }, []);

  const handleClearQuery = useCallback(() => {
    setQuery('');
    searchRef.current?.focus();
  }, []);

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
  const defaultLabel = t('defaultModelLabel');
  const defaultLabelLower = defaultLabel.toLowerCase();

  const renderModelList = (h: HarnessInfo, isPrimary: boolean) => {
    const rawCatalog = models[h.id] || EMPTY_CATALOG;
    const hNames = modelNames[h.id];
    const index = harnessIndices.get(h.id)!;
    const searchEntry = harnessSearchState.get(h.id)!;

    const shouldIncludeSavedCustom =
      Boolean(draftModel) &&
      (unifiedHarnessMode ? draftHarness === h.id && !index.byModelId.has(draftModel) : isPrimary && !inAnyCatalog);

    let filteredRows = searchEntry.filteredCatalogRows;
    if (shouldIncludeSavedCustom) {
      const customDisplay = formatModelDisplayName(draftModel, hNames);
      const customHaystack = `${draftModel}\n${customDisplay}`.toLowerCase();
      if (!lowerQuery || customHaystack.includes(lowerQuery)) {
        const customRow: ModelCatalogRow = {
          group: {
            id: draftModel,
            hasVariants: false,
            variants: [{ level: '', modelId: draftModel }],
            defaultModelId: draftModel,
          },
          displayName: customDisplay,
          routePrefix: splitModelRoutePrefix(draftModel).prefix,
          searchHaystack: customHaystack,
        };
        filteredRows = [customRow, ...filteredRows];
      }
    }

    const baseDefault = harnessDefaults.get(h.id) || { raw: '', display: '' };
    let resolvedDefRaw = baseDefault.raw;
    let resolvedDefDisplay = baseDefault.display;
    if (unifiedHarnessMode && !resolvedDefRaw && defaultRowModel && h.id === draftHarness) {
      resolvedDefRaw = resolveEffectiveHarnessDefaultModel(h.id, settings, defaultRowModel);
      resolvedDefDisplay = resolvedDefRaw ? formatCompactModelSummary(resolvedDefRaw, rawCatalog, hNames, t) : '';
    }

    const allowDefaultInThisHarness = allowDefault && (unifiedHarnessMode || isPrimary);
    const showDefaultRow =
      allowDefaultInThisHarness &&
      (!lowerQuery ||
        defaultLabelLower.includes(lowerQuery) ||
        'default'.includes(lowerQuery) ||
        resolvedDefRaw.toLowerCase().includes(lowerQuery) ||
        resolvedDefDisplay.toLowerCase().includes(lowerQuery));
    const isLoading = Boolean(loadingMap[h.id]) || (isPrimary && loading);
    const isDefaultSelected = unifiedHarnessMode ? draftHarness === h.id && draftModel === '' : draftModel === '';
    const showCustomRow = showCustomModelOption && targetCustomHarness === h.id && draftModel !== trimmedQuery;
    const selectedGroupId =
      (!unifiedHarnessMode || harnesses.length === 1 || draftHarness === h.id) && draftModel
        ? (index.groupIdByModelId.get(draftModel) ?? draftModel)
        : '';

    let effectiveLimit = visibleLimit;
    if (selectedGroupId && filteredRows.length > effectiveLimit) {
      let selIdx = -1;
      if (!lowerQuery && !shouldIncludeSavedCustom) {
        const mappedIdx = index.rowIndexByGroupId.get(selectedGroupId);
        if (mappedIdx !== undefined) selIdx = mappedIdx;
      } else {
        selIdx = filteredRows.findIndex((r) => r.group.id === selectedGroupId);
      }
      if (selIdx >= effectiveLimit) effectiveLimit = selIdx + 20;
    }
    const visibleRows = filteredRows.length > effectiveLimit ? filteredRows.slice(0, effectiveLimit) : filteredRows;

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

        {visibleRows.map((row) => (
          <ModelOptionRow
            key={row.group.id}
            harnessId={h.id}
            group={row.group}
            displayName={row.displayName}
            routePrefix={row.routePrefix}
            selected={Boolean(selectedGroupId) && selectedGroupId === row.group.id}
            onPick={handlePickModel}
          />
        ))}

        {isLoading && filteredRows.length === 0 && <div className="cset-hint">{t('ubLoadingModels')}</div>}

        {!isLoading && !showDefaultRow && filteredRows.length === 0 && !showCustomRow && (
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
          onClick={handleConfirmClick}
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

      <div ref={bodyRef} className="cset-body" onScroll={handleBodyScroll}>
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
                  onChange={handleThinkingChange}
                >
                  {thinkingGroup.variants.map((v) => (
                    <option key={v.modelId} value={v.modelId}>
                      {v.level ? formatThinkingLevelLabel(v.level, t) : defaultLabel}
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
              onClick={handleFollowClick}
            >
              <span className="cset-row-name">{followParentLabel}</span>
              {followParentSub && <span className="cset-row-sub">{followParentSub}</span>}
              {renderCheckmark(isFollowSelected)}
            </button>
          </div>
        )}

        {harnesses.length === 1 && primaryEntry ? (
          <div className="cset-group">
            <div className="cset-group-hd is-primary">
              <div className="cset-group-id">
                <HarnessIcon id={primaryEntry.id} />
                <span className="cset-group-name">{primaryEntry.label || primaryEntry.id}</span>
                {models[primaryEntry.id] !== undefined && (
                  <span className="cset-group-count">{harnessIndices.get(primaryEntry.id)?.rows.length ?? 0}</span>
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
        ) : harnesses.length > 1 ? (
          <div className="cset-others">
            {harnesses.map((h, idx) => {
              const hIndex = harnessIndices.get(h.id)!;
              const hasSearchHit = harnessSearchState.get(h.id)?.hasSearchHit ?? false;
              const isExpanded = expandedHarnesses.has(h.id) || hasSearchHit;
              const knownCount = models[h.id] !== undefined ? hIndex.rows.length : undefined;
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
                  {isExpanded && renderModelList(h, idx === 0)}
                </div>
              );
            })}
          </div>
        ) : (
          <div className="cset-list" role="listbox" aria-label={title}>
            {allowDefault && (
              <button
                type="button"
                role="option"
                aria-selected={draftModel === ''}
                className={`cset-row${draftModel === '' ? ' sel' : ''}`}
                onClick={() => updateDraft(draftHarness, '')}
              >
                <span className="cset-row-name">{defaultLabel}</span>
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
            onChange={handleQueryChange}
          />
          {query.length > 0 && (
            <button
              type="button"
              className="cset-search-clear"
              aria-label={t('memClearSearch')}
              onClick={handleClearQuery}
            >
              ×
            </button>
          )}
        </div>
      </div>
    </div>
  );
};
