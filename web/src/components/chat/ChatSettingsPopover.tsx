import React, { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  HarnessInfo,
  PermissionMode,
  ResolvedLang,
  SettingsData,
} from '../../types';
import {
  clampPermissionMode,
  findGroupedModel,
  formatCompactModelSummary,
  formatModelDisplayName,
  groupModelVariants,
  harnessSupportsNativeSandbox,
  pickModelVariant,
  resolveExplicitBotModel,
  resolveGroupDisplayName,
  resolveHarnessDefaultModel,
  resolveHarnessPermissionModes,
  splitModelRoutePrefix,
  type GroupedModel,
} from '../../lib/composerModel';
import { installedHarnesses as getInstalledHarnesses } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { HarnessIcon } from '../HarnessIcon';

export interface BotRuntimePatch {
  harness?: string;
  model?: string;
  permissionMode?: PermissionMode;
  workspaceSandbox?: boolean;
}

interface ChatSettingsPopoverProps {
  open: boolean;
  activeBot: BotStatus;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  anchorRef: React.RefObject<HTMLButtonElement | null>;
  allowWorkspaceSandbox?: boolean;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onUpdateBotRuntime: (botId: string, patch: BotRuntimePatch) => Promise<boolean>;
  onClose: () => void;
}

export const ChatSettingsPopover: React.FC<ChatSettingsPopoverProps> = ({
  open,
  activeBot,
  settings,
  harnesses,
  models,
  modelNames = {},
  lang,
  anchorRef,
  allowWorkspaceSandbox = true,
  onLoadModels,
  onUpdateBotRuntime,
  onClose,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const permSelectId = useId();
  const thinkingSelectId = useId();
  const sandboxCheckId = useId();
  const popRef = useRef<HTMLDivElement | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const mountedRef = useRef(true);

  const effectiveHarnesses = harnesses ?? settings?.harnesses;

  const [primaryHarness, setPrimaryHarness] = useState('');
  const [draftHarness, setDraftHarness] = useState('');
  const [draftModel, setDraftModel] = useState('');
  const [draftPermMode, setDraftPermMode] = useState<PermissionMode>('auto');
  const [draftWorkspaceSandbox, setDraftWorkspaceSandbox] = useState(false);
  const [query, setQuery] = useState('');
  const [expandedHarnesses, setExpandedHarnesses] = useState<Set<string>>(() => new Set());
  const [loadingMap, setLoadingMap] = useState<Record<string, boolean>>({});
  const [saving, setSaving] = useState(false);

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
    if (!open) return;
    const installed = getInstalledHarnesses(settings);
    const origHarness =
      activeBot.harness || settings?.defaultHarness || installed[0]?.id || '';
    const origModel = resolveExplicitBotModel(activeBot);
    const origModes = resolveHarnessPermissionModes(origHarness, effectiveHarnesses);
    const origPerm = clampPermissionMode(activeBot.permissionMode, origModes);

    setPrimaryHarness(origHarness);
    setDraftHarness(origHarness);
    setDraftModel(origModel);
    setDraftPermMode(origPerm);
    setDraftWorkspaceSandbox(Boolean(activeBot.workspaceSandbox));
    setQuery('');
    setExpandedHarnesses(new Set(origHarness ? [origHarness] : []));
    setSaving(false);

    if (origHarness && (!models[origHarness] || models[origHarness].length === 0)) {
      void triggerLoadModels(origHarness, false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, activeBot.id]);

  useEffect(() => {
    if (!open) return;

    const onMouseDown = (e: MouseEvent) => {
      if (saving) return;
      const target = e.target as Node | null;
      if (!target) return;
      if (popRef.current?.contains(target)) return;
      if (anchorRef.current?.contains(target)) return;
      onClose();
    };

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        if (!saving) onClose();
      }
    };

    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open, saving, anchorRef, onClose]);

  const { primaryEntry, otherEntries } = useMemo(() => {
    const all = effectiveHarnesses || [];
    const installed = all.filter((h) => h.installed === true);
    const topId = primaryHarness || activeBot.harness || settings?.defaultHarness || installed[0]?.id || '';
    const topEntry: HarnessInfo | null = topId
      ? all.find((h) => h.id === topId) || { id: topId, label: topId }
      : null;
    const others = installed.filter((h) => h.id !== topEntry?.id);
    return { primaryEntry: topEntry, otherEntries: others };
  }, [effectiveHarnesses, primaryHarness, activeBot.harness, settings?.defaultHarness]);

  const draftAvailableModes = useMemo(
    () => resolveHarnessPermissionModes(draftHarness, effectiveHarnesses),
    [draftHarness, effectiveHarnesses]
  );
  const draftSandboxSupported = useMemo(
    () => harnessSupportsNativeSandbox(draftHarness, effectiveHarnesses),
    [draftHarness, effectiveHarnesses]
  );

  const selectHarnessModel = (harnessId: string, modelId: string) => {
    setDraftHarness(harnessId);
    setDraftModel(modelId);
    if (harnessId !== draftHarness) {
      const nextModes = resolveHarnessPermissionModes(harnessId, effectiveHarnesses);
      setDraftPermMode((cur) => clampPermissionMode(cur, nextModes));
      if (!harnessSupportsNativeSandbox(harnessId, effectiveHarnesses)) {
        setDraftWorkspaceSandbox(false);
      }
    }
  };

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

  const handleConfirm = async () => {
    if (saving) return;
    const installed = getInstalledHarnesses(settings);
    const origHarness =
      activeBot.harness || settings?.defaultHarness || installed[0]?.id || '';
    const origModel = resolveExplicitBotModel(activeBot);
    const origModes = resolveHarnessPermissionModes(origHarness, effectiveHarnesses);
    const origPerm = clampPermissionMode(activeBot.permissionMode, origModes);

    const nextHarness = draftHarness.trim();
    const nextModel = draftModel.trim();
    const nextModes = resolveHarnessPermissionModes(nextHarness, effectiveHarnesses);
    const nextPerm = clampPermissionMode(draftPermMode, nextModes);

    const patch: BotRuntimePatch = {};
    if (nextHarness && nextHarness !== origHarness) {
      patch.harness = nextHarness;
    }
    if (nextModel !== origModel) {
      patch.model = nextModel;
    }
    if (nextPerm !== origPerm) {
      patch.permissionMode = nextPerm;
    }
    if (allowWorkspaceSandbox) {
      const origSandbox = Boolean(activeBot.workspaceSandbox);
      const nextSandbox = draftSandboxSupported ? draftWorkspaceSandbox : false;
      if (nextSandbox !== origSandbox) {
        patch.workspaceSandbox = nextSandbox;
      }
    }

    if (Object.keys(patch).length === 0) {
      onClose();
      return;
    }

    setSaving(true);
    try {
      const ok = await onUpdateBotRuntime(activeBot.id, patch);
      if (ok && mountedRef.current) {
        onClose();
      }
    } finally {
      if (mountedRef.current) {
        setSaving(false);
      }
    }
  };

  if (!open) return null;

  const trimmedQuery = query.trim();
  const lowerQuery = trimmedQuery.toLowerCase();

  const draftGroups = groupModelVariants(models[draftHarness] || []);
  const draftNames = modelNames[draftHarness];
  const effectiveDraftModel = draftModel || resolveHarnessDefaultModel(draftHarness, settings);
  const activeThinkingMatch = findGroupedModel(draftGroups, effectiveDraftModel);
  const thinkingGroup = activeThinkingMatch?.group.hasVariants ? activeThinkingMatch.group : null;
  const activeThinkingVariant = activeThinkingMatch?.group.hasVariants
    ? activeThinkingMatch.variant
    : null;

  const exactMatchInDraft =
    !trimmedQuery ||
    draftGroups.some(
      (g) =>
        g.id.toLowerCase() === lowerQuery ||
        resolveGroupDisplayName(g, draftNames).toLowerCase() === lowerQuery ||
        g.variants.some((v) => v.modelId.toLowerCase() === lowerQuery)
    ) ||
    draftModel.toLowerCase() === lowerQuery;
  const showCustomModelOption = Boolean(trimmedQuery && !exactMatchInDraft && draftHarness);
  const customOptionRenderedInPrimary =
    showCustomModelOption && primaryEntry?.id === draftHarness;
  const customOptionRenderedInOther =
    showCustomModelOption &&
    otherEntries.some((h) => h.id === draftHarness && expandedHarnesses.has(h.id));

  const renderCheckmark = (checked: boolean) => (
    <span className="cset-check" aria-hidden="true">
      {checked ? (
        <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round">
          <path d="M3.5 8.5L6.5 11.5L12.5 4.8" />
        </svg>
      ) : null}
    </span>
  );

  const renderModelList = (h: HarnessInfo, includeCustomRow: boolean) => {
    const hNames = modelNames[h.id];
    const groupedBase = groupModelVariants(models[h.id] || []);
    const groupedWithSelected: GroupedModel[] =
      draftHarness === h.id && draftModel && !findGroupedModel(groupedBase, draftModel)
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

    const resolvedDefRaw = resolveHarnessDefaultModel(h.id, settings);
    const resolvedDefDisplay = resolvedDefRaw
      ? formatCompactModelSummary(resolvedDefRaw, models[h.id], hNames, t)
      : '';
    const defaultLabel = t('defaultModelLabel');
    const showDefaultRow =
      !lowerQuery ||
      defaultLabel.toLowerCase().includes(lowerQuery) ||
      'default'.includes(lowerQuery) ||
      resolvedDefRaw.toLowerCase().includes(lowerQuery) ||
      resolvedDefDisplay.toLowerCase().includes(lowerQuery);

    const isLoading = Boolean(loadingMap[h.id]);
    const isDefaultSelected = draftHarness === h.id && draftModel === '';

    return (
      <div className="cset-list" role="listbox" aria-label={h.label || h.id}>
        {showDefaultRow && (
          <button
            type="button"
            role="option"
            aria-selected={isDefaultSelected}
            className={`cset-row${isDefaultSelected ? ' sel' : ''}`}
            onClick={() => selectHarnessModel(h.id, '')}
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
          const selected =
            draftHarness === h.id &&
            Boolean(draftModel) &&
            (draftModel === group.id || group.variants.some((v) => v.modelId === draftModel));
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
              onClick={() =>
                selectHarnessModel(
                  h.id,
                  pickModelVariant(group, activeThinkingVariant?.level, trimmedQuery)
                )
              }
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

        {!isLoading && !showDefaultRow && filteredGroups.length === 0 && (
          <div className="cset-hint">{t('noMatchingModels')}</div>
        )}

        {includeCustomRow && (
          <button
            type="button"
            role="option"
            aria-selected={draftHarness === h.id && draftModel === trimmedQuery}
            className={`cset-row cset-row-custom${draftHarness === h.id && draftModel === trimmedQuery ? ' sel' : ''}`}
            onClick={() => selectHarnessModel(h.id, trimmedQuery)}
          >
            <span className="cset-row-name">
              {t('useCustomModel', { model: trimmedQuery })}
            </span>
            {renderCheckmark(draftHarness === h.id && draftModel === trimmedQuery)}
          </button>
        )}
      </div>
    );
  };

  return (
    <div className="cset-layer" role="presentation">
      <div
        className="cset-backdrop"
        aria-hidden="true"
        onClick={() => {
          if (!saving) onClose();
        }}
      />
      <div
        ref={popRef}
        className="cset-pop"
        role="dialog"
        aria-label={t('chatSettings')}
      >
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
          <h3 className="cset-title">{t('chatSettings')}</h3>
          <button
            type="button"
            data-testid="chatSettings.done"
            className={`cset-confirm-btn${saving ? ' loading' : ''}`}
            aria-label={t('save')}
            title={t('save')}
            aria-busy={saving}
            disabled={saving}
            onClick={() => void handleConfirm()}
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
          {(Boolean(thinkingGroup) || draftAvailableModes.length > 1 || allowWorkspaceSandbox) && (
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
                    onChange={(e) => setDraftModel(e.target.value)}
                  >
                    {thinkingGroup.variants.map((v) => (
                      <option key={v.modelId} value={v.modelId}>
                        {v.level ? t(`thinkingLevel_${v.level}`) : t('defaultModelLabel')}
                      </option>
                    ))}
                  </select>
                </div>
              )}
              {draftAvailableModes.length > 1 && (
                <div className="cset-opt-row">
                  <label htmlFor={permSelectId} className="cset-opt-lbl">
                    {t('permMode')}
                  </label>
                  <select
                    id={permSelectId}
                    className="cset-opt-sel"
                    value={draftPermMode}
                    disabled={saving}
                    onChange={(e) => setDraftPermMode(e.target.value as PermissionMode)}
                  >
                    {draftAvailableModes.map((m) => (
                      <option key={m} value={m}>
                        {t(`permMode_${m}`)}
                      </option>
                    ))}
                  </select>
                </div>
              )}
              {allowWorkspaceSandbox && (
                <div className="cset-opt-col">
                  <div className="cset-opt-row">
                    <label
                      htmlFor={sandboxCheckId}
                      className={`cset-opt-lbl${!draftSandboxSupported ? ' disabled' : ''}`}
                    >
                      {t('botWorkspaceSandbox')}
                    </label>
                    <input
                      id={sandboxCheckId}
                      type="checkbox"
                      className="cset-opt-check"
                      checked={draftSandboxSupported && draftWorkspaceSandbox}
                      disabled={!draftSandboxSupported || saving}
                      onChange={(e) => setDraftWorkspaceSandbox(e.target.checked)}
                    />
                  </div>
                  <div className="cset-opt-hint">
                    {draftSandboxSupported
                      ? t('botWorkspaceSandboxHint')
                      : t('botWorkspaceSandboxUnsupported')}
                  </div>
                </div>
              )}
            </div>
          )}

          {primaryEntry && (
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
              {renderModelList(primaryEntry, customOptionRenderedInPrimary)}
            </div>
          )}

          {otherEntries.length > 0 && (
            <div className="cset-others">
              {otherEntries.map((h) => {
                const isExpanded = expandedHarnesses.has(h.id);
                const knownCount =
                  models[h.id] !== undefined ? groupModelVariants(models[h.id]).length : undefined;
                const isSelectedHarness = draftHarness === h.id;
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
                    {isExpanded &&
                      renderModelList(
                        h,
                        showCustomModelOption && draftHarness === h.id
                      )}
                  </div>
                );
              })}
            </div>
          )}

          {showCustomModelOption && !customOptionRenderedInPrimary && !customOptionRenderedInOther && (
            <div className="cset-list">
              <button
                type="button"
                className={`cset-row cset-row-custom${draftModel === trimmedQuery ? ' sel' : ''}`}
                onClick={() => selectHarnessModel(draftHarness, trimmedQuery)}
              >
                <span className="cset-row-name">
                  {t('useCustomModel', { model: trimmedQuery })}
                </span>
                {renderCheckmark(draftModel === trimmedQuery)}
              </button>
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
              data-testid="chatSettings.search"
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
    </div>
  );
};
