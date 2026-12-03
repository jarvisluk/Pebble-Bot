import React, { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { HarnessInfo, ResolvedLang } from '../types';
import {
  findGroupedModel,
  formatCompactModelSummary,
  formatModelDisplayName,
  groupModelVariants,
  pickModelVariant,
  resolveCatalogForModel,
  resolveGroupDisplayName,
  splitCompactModelDisplay,
  splitModelRoutePrefix,
  type GroupedModel,
} from '../lib/composerModel';
import { translate } from '../lib/i18n';
import { HarnessIcon } from './HarnessIcon';

export interface ModelPickerFieldProps {
  id?: string;
  title: string;
  value: string;
  onChange: (next: string) => void;
  harness?: string;
  harnesses?: HarnessInfo[];
  defaultHarness?: string;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  placeholder: string;
  resolvedDefaultModel?: string;
  defaultRowModel?: string;
  allowDefault?: boolean;
  dropUp?: boolean;
  loading?: boolean;
  onLoadModels?: (harness: string, force?: boolean) => Promise<unknown>;
  onFocus?: () => void;
}

function orderedGlobalHarnesses(
  harnesses: readonly HarnessInfo[],
  defaultHarness: string,
  models: Readonly<Record<string, readonly string[]>>
): HarnessInfo[] {
  const seen = new Set<string>();
  const out: HarnessInfo[] = [];
  const anyInstalled = harnesses.some((h) => h.installed === true);
  const push = (h?: HarnessInfo) => {
    if (!h || !h.id || seen.has(h.id)) return;
    seen.add(h.id);
    out.push(h);
  };
  const def = harnesses.find((h) => h.id === defaultHarness);
  if (def && (!anyInstalled || def.installed === true)) push(def);
  for (const h of harnesses) {
    if (!anyInstalled || h.installed === true) push(h);
  }
  for (const h of harnesses) {
    if (!anyInstalled || (h.installed === true && (models[h.id]?.length ?? 0) > 0)) push(h);
  }
  return out;
}

interface PopoverCoords {
  left: number;
  width: number;
  top?: number;
  bottom?: number;
  maxHeight: number;
}

export const ModelPickerField: React.FC<ModelPickerFieldProps> = ({
  id,
  title,
  value,
  onChange,
  harness = '',
  harnesses = [],
  defaultHarness = '',
  models,
  modelNames = {},
  lang,
  placeholder,
  resolvedDefaultModel = '',
  defaultRowModel,
  allowDefault = true,
  dropUp = false,
  loading = false,
  onLoadModels,
  onFocus,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const thinkingSelectId = useId();
  const triggerWrapRef = useRef<HTMLDivElement | null>(null);
  const popRef = useRef<HTMLDivElement | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const mountedRef = useRef(true);

  const [open, setOpen] = useState(false);
  const [coords, setCoords] = useState<PopoverCoords | null>(null);
  const [draftHarness, setDraftHarness] = useState('');
  const [draftModel, setDraftModel] = useState('');
  const [query, setQuery] = useState('');
  const [expandedHarnesses, setExpandedHarnesses] = useState<Set<string>>(() => new Set());
  const [loadingMap, setLoadingMap] = useState<Record<string, boolean>>({});

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const trimmedHarness = harness.trim();
  const trimmedValue = value.trim();

  const pickerHarnesses = useMemo<HarnessInfo[]>(() => {
    if (trimmedHarness) {
      const found = harnesses.find((h) => h.id === trimmedHarness);
      return [found || { id: trimmedHarness, label: trimmedHarness, installed: true }];
    }
    return orderedGlobalHarnesses(harnesses, defaultHarness, models);
  }, [trimmedHarness, harnesses, defaultHarness, models]);

  const resolvedCatalog = useMemo(
    () =>
      resolveCatalogForModel(
        trimmedValue,
        trimmedHarness,
        pickerHarnesses,
        models,
        modelNames
      ),
    [trimmedValue, trimmedHarness, pickerHarnesses, models, modelNames]
  );

  const compactDisplay = useMemo(
    () =>
      splitCompactModelDisplay(
        trimmedValue,
        resolvedCatalog.catalog,
        trimmedValue,
        resolvedCatalog.displayNames
      ),
    [trimmedValue, resolvedCatalog]
  );

  const trimmedResolvedDefault = resolvedDefaultModel.trim();
  const defaultPlaceholderText = useMemo(() => {
    if (!trimmedResolvedDefault) return placeholder;
    const defCat = trimmedHarness ? models[trimmedHarness] : resolvedCatalog.catalog;
    const defNames = trimmedHarness ? modelNames[trimmedHarness] : resolvedCatalog.displayNames;
    const summary = formatCompactModelSummary(trimmedResolvedDefault, defCat, defNames, t);
    return summary ? t('defaultModelPh', { model: summary }) : placeholder;
  }, [trimmedResolvedDefault, placeholder, trimmedHarness, models, modelNames, resolvedCatalog, t]);

  const sheetDefaultRaw = (defaultRowModel ?? resolvedDefaultModel).trim();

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

  // Ensure display catalog is loaded for the current harness/model so human-readable name & thinking level resolve.
  useEffect(() => {
    if (!onLoadModels) return;
    if (trimmedHarness) {
      if (!models[trimmedHarness] || models[trimmedHarness].length === 0) {
        void onLoadModels(trimmedHarness, false);
      }
      return;
    }
    const primaryId = defaultHarness || pickerHarnesses[0]?.id || '';
    if (primaryId && (!models[primaryId] || models[primaryId].length === 0)) {
      void onLoadModels(primaryId, false);
    }
    if (trimmedValue) {
      for (const h of pickerHarnesses) {
        if (!models[h.id] || models[h.id].length === 0) {
          void onLoadModels(h.id, false);
        }
      }
    }
  }, [trimmedHarness, trimmedValue, defaultHarness, pickerHarnesses, models, onLoadModels]);

  const updatePosition = useCallback(() => {
    const el = triggerWrapRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const margin = 12;
    const width = Math.min(360, vw - margin * 2);
    let left = rect.left;
    if (left + width > vw - margin) {
      left = rect.right - width;
    }
    left = Math.max(margin, Math.min(left, vw - width - margin));

    const spaceBelow = vh - rect.bottom - margin;
    const spaceAbove = rect.top - margin;
    const placeBelow = (!dropUp && spaceBelow >= 280) || (!dropUp && spaceBelow >= spaceAbove) || (dropUp && spaceAbove < 240 && spaceBelow > spaceAbove);

    if (placeBelow) {
      setCoords({
        left,
        width,
        top: rect.bottom + 6,
        maxHeight: Math.max(220, Math.min(480, spaceBelow - 6)),
      });
    } else {
      setCoords({
        left,
        width,
        bottom: vh - rect.top + 6,
        maxHeight: Math.max(220, Math.min(480, spaceAbove - 6)),
      });
    }
  }, [dropUp]);

  const openPicker = useCallback(() => {
    const targetHarness =
      resolvedCatalog.matchedHarnessId ||
      trimmedHarness ||
      defaultHarness ||
      pickerHarnesses[0]?.id ||
      '';
    setDraftHarness(targetHarness);
    setDraftModel(trimmedValue);
    setQuery('');
    setExpandedHarnesses(new Set(targetHarness ? [targetHarness] : []));
    setOpen(true);
    onFocus?.();
    if (targetHarness && (!models[targetHarness] || models[targetHarness].length === 0)) {
      void triggerLoadModels(targetHarness, false);
    }
  }, [
    resolvedCatalog.matchedHarnessId,
    trimmedHarness,
    defaultHarness,
    pickerHarnesses,
    trimmedValue,
    onFocus,
    models,
    triggerLoadModels,
  ]);

  useLayoutEffect(() => {
    if (!open) return;
    updatePosition();
    const onScrollOrResize = () => updatePosition();
    window.addEventListener('resize', onScrollOrResize);
    window.addEventListener('scroll', onScrollOrResize, true);
    return () => {
      window.removeEventListener('resize', onScrollOrResize);
      window.removeEventListener('scroll', onScrollOrResize, true);
    };
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open) return;
    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (popRef.current?.contains(target)) return;
      if (triggerWrapRef.current?.contains(target)) return;
      setOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open]);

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

  const handleConfirm = () => {
    onChange(draftModel.trim());
    setOpen(false);
  };

  const primaryEntry = pickerHarnesses[0] || null;
  const otherEntries = pickerHarnesses.slice(1);
  const trimmedQuery = query.trim();
  const lowerQuery = trimmedQuery.toLowerCase();

  const activeThinkingMatch = useMemo(() => {
    const target = draftModel || (allowDefault ? sheetDefaultRaw : '');
    if (!target) return null;
    const order = [
      ...(draftHarness ? [draftHarness] : []),
      ...pickerHarnesses.map((h) => h.id).filter((hid) => hid !== draftHarness),
    ];
    for (const hid of order) {
      const groups = groupModelVariants(models[hid] || []);
      const match = findGroupedModel(groups, target);
      if (match && match.group.hasVariants) return match;
    }
    return null;
  }, [draftModel, allowDefault, sheetDefaultRaw, draftHarness, pickerHarnesses, models]);

  const thinkingGroup = activeThinkingMatch?.group || null;
  const activeThinkingVariant = activeThinkingMatch?.variant || null;

  const inAnyCatalog = useMemo(() => {
    if (!draftModel) return false;
    return pickerHarnesses.some((h) =>
      Boolean(findGroupedModel(groupModelVariants(models[h.id] || []), draftModel))
    );
  }, [draftModel, pickerHarnesses, models]);

  const matchesAnyExactCatalog = useMemo(() => {
    if (!trimmedQuery) return true;
    return pickerHarnesses.some((h) => {
      const hNames = modelNames[h.id];
      return groupModelVariants(models[h.id] || []).some(
        (g) =>
          g.id.toLowerCase() === lowerQuery ||
          resolveGroupDisplayName(g, hNames).toLowerCase() === lowerQuery ||
          g.variants.some((v) => v.modelId.toLowerCase() === lowerQuery)
      );
    });
  }, [trimmedQuery, lowerQuery, pickerHarnesses, models, modelNames]);

  const renderCheckmark = (checked: boolean) => (
    <span className="cset-check" aria-hidden="true">
      {checked ? (
        <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round">
          <path d="M3.5 8.5L6.5 11.5L12.5 4.8" />
        </svg>
      ) : null}
    </span>
  );

  const renderModelList = (h: HarnessInfo, isPrimary: boolean) => {
    const rawCatalog = models[h.id] || [];
    const hNames = modelNames[h.id];
    const groupedBase = groupModelVariants(rawCatalog);
    const groupedWithSelected: GroupedModel[] =
      isPrimary && draftModel && !inAnyCatalog
        ? [
            {
              id: draftModel,
              hasVariants: false,
              variants: [{ level: '', modelId: draftModel }],
              defaultModelId: draftModel,
            },
            ...groupedBase,
          ]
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

    const resolvedDefDisplay = sheetDefaultRaw
      ? formatCompactModelSummary(sheetDefaultRaw, rawCatalog, hNames, t)
      : '';
    const defaultLabel = t('defaultModelLabel');
    const showDefaultRow =
      allowDefault &&
      isPrimary &&
      (!lowerQuery ||
        defaultLabel.toLowerCase().includes(lowerQuery) ||
        'default'.includes(lowerQuery) ||
        sheetDefaultRaw.toLowerCase().includes(lowerQuery) ||
        resolvedDefDisplay.toLowerCase().includes(lowerQuery));

    const isLoading = Boolean(loadingMap[h.id]) || (isPrimary && loading);
    const isDefaultSelected = draftModel === '';
    const showCustomRow =
      isPrimary && Boolean(trimmedQuery) && !matchesAnyExactCatalog && draftModel !== trimmedQuery;

    return (
      <div className="cset-list" role="listbox" aria-label={h.label || h.id}>
        {showDefaultRow && (
          <button
            type="button"
            role="option"
            aria-selected={isDefaultSelected}
            className={`cset-row${isDefaultSelected ? ' sel' : ''}`}
            onClick={() => setDraftModel('')}
          >
            <span className="cset-row-name">{defaultLabel}</span>
            {resolvedDefDisplay && (
              <span className="cset-row-sub" title={sheetDefaultRaw}>
                {resolvedDefDisplay}
              </span>
            )}
            {renderCheckmark(isDefaultSelected)}
          </button>
        )}

        {filteredGroups.map((group) => {
          const matchesGroup =
            Boolean(draftModel) &&
            (draftModel === group.id || group.variants.some((v) => v.modelId === draftModel));
          const selected = matchesGroup && (pickerHarnesses.length === 1 || draftHarness === h.id);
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
              onClick={() => {
                setDraftHarness(h.id);
                setDraftModel(pickModelVariant(group, activeThinkingVariant?.level, trimmedQuery));
              }}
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

        {isLoading && filteredGroups.length === 0 && (
          <div className="cset-hint">{t('ubLoadingModels')}</div>
        )}

        {!isLoading && !showDefaultRow && filteredGroups.length === 0 && !showCustomRow && (
          <div className="cset-hint">
            {trimmedQuery ? t('noMatchingModels') : t('ubNoModelsFound')}
          </div>
        )}

        {showCustomRow && (
          <button
            type="button"
            role="option"
            aria-selected={draftModel === trimmedQuery}
            className={`cset-row cset-row-custom${draftModel === trimmedQuery ? ' sel' : ''}`}
            onClick={() => {
              setDraftHarness(h.id);
              setDraftModel(trimmedQuery);
            }}
          >
            <span className="cset-row-name">
              {t('useCustomModel', { model: trimmedQuery })}
            </span>
            {renderCheckmark(draftModel === trimmedQuery)}
          </button>
        )}
      </div>
    );
  };

  const popoverStyle: React.CSSProperties | undefined = coords
    ? {
        left: coords.left,
        width: coords.width,
        ...(coords.top !== undefined ? { top: coords.top } : {}),
        ...(coords.bottom !== undefined ? { bottom: coords.bottom } : {}),
      }
    : undefined;

  return (
    <>
      <div ref={triggerWrapRef} className={`mpick${open ? ' open' : ''}`}>
        <button
          type="button"
          id={id}
          className="mpick-btn"
          aria-haspopup="dialog"
          aria-expanded={open}
          title={trimmedValue || defaultPlaceholderText}
          onClick={() => {
            if (open) setOpen(false);
            else openPicker();
          }}
        >
          {trimmedValue ? (
            <>
              <span className="mpick-label">{compactDisplay.label}</span>
              {compactDisplay.thinkingLevel && (
                <span className="mpick-level">
                  {t(`thinkingLevel_${compactDisplay.thinkingLevel}`)}
                </span>
              )}
            </>
          ) : (
            <span className="mpick-placeholder">{defaultPlaceholderText}</span>
          )}
        </button>

        {trimmedValue && (
          <button
            type="button"
            className="mpick-clear"
            aria-label={t('clear')}
            title={t('clear')}
            onClick={(e) => {
              e.stopPropagation();
              onChange('');
            }}
          >
            ×
          </button>
        )}

        <button
          type="button"
          className="mpick-toggle"
          aria-label={title}
          tabIndex={-1}
          onClick={() => {
            if (open) setOpen(false);
            else openPicker();
          }}
        >
          <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path
              d="M4.5 6.5L8 10l3.5-3.5"
              stroke="currentColor"
              strokeWidth="1.6"
              strokeLinecap="round"
              strokeLinejoin="round"
            />
          </svg>
        </button>
      </div>

      {open &&
        typeof document !== 'undefined' &&
        createPortal(
          <div className="cset-layer cset-layer-portal" style={popoverStyle} role="presentation">
            <div
              className="cset-backdrop"
              aria-hidden="true"
              onClick={() => setOpen(false)}
            />
            <div
              ref={popRef}
              className="cset-pop"
              style={coords ? { maxHeight: coords.maxHeight } : undefined}
              role="dialog"
              aria-label={title}
            >
              <div className="cset-hd">
                <button
                  type="button"
                  className="cset-icon-btn"
                  aria-label={t('cancel')}
                  title={t('cancel')}
                  onClick={() => setOpen(false)}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M18 6L6 18M6 6l12 12" />
                  </svg>
                </button>
                <h3 className="cset-title">{title}</h3>
                <button
                  type="button"
                  data-testid="modelPicker.done"
                  className="cset-confirm-btn"
                  aria-label={t('done')}
                  title={t('done')}
                  onClick={handleConfirm}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M5 13l4 4L19 7" />
                  </svg>
                </button>
              </div>

              <div className="cset-body">
                {thinkingGroup && activeThinkingVariant && (
                  <div className="cset-opt-sec">
                    <div className="cset-opt-row">
                      <label htmlFor={thinkingSelectId} className="cset-opt-lbl">
                        {t('thinkingLevel')}
                      </label>
                      <select
                        id={thinkingSelectId}
                        className="cset-opt-sel"
                        value={activeThinkingVariant.modelId}
                        onChange={(e) => setDraftModel(e.target.value)}
                      >
                        {thinkingGroup.variants.map((v) => (
                          <option key={v.modelId} value={v.modelId}>
                            {v.level ? t(`thinkingLevel_${v.level}`) : t('defaultModelLabel')}
                          </option>
                        ))}
                      </select>
                    </div>
                  </div>
                )}

                {primaryEntry ? (
                  <div className="cset-group">
                    <div className="cset-group-hd is-primary">
                      <div className="cset-group-id">
                        <HarnessIcon id={primaryEntry.id} />
                        <span className="cset-group-name">{primaryEntry.label || primaryEntry.id}</span>
                        {models[primaryEntry.id] !== undefined && (
                          <span className="cset-group-count">
                            {groupModelVariants(models[primaryEntry.id]).length}
                          </span>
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
                        onClick={() => setDraftModel('')}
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
                        onClick={() => setDraftModel(draftModel)}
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
                        onClick={() => setDraftModel(trimmedQuery)}
                      >
                        <span className="cset-row-name">
                          {t('useCustomModel', { model: trimmedQuery })}
                        </span>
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
                      const isSelectedHarness = Boolean(draftModel) && draftHarness === h.id;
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
                              {knownCount !== undefined && (
                                <span className="cset-group-count">{knownCount}</span>
                              )}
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
                    data-testid="modelPicker.search"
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
          </div>,
          document.body
        )}
    </>
  );
};
