import '../../styles/features/chat-model-menu.css';
import React, { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import type { BotPermissionModeValue, BotStatus, HarnessInfo, ModelOptionDescriptor, ResolvedLang, SettingsData } from '../../types';
import {
  clampBotPermissionModeSelection,
  clampPermissionMode,
  ensureThinkingOptionDescriptors,
  formatFollowGlobalSummary,
  formatThinkingLevelLabel,
  harnessSupportsNativeSandbox,
  isThinkingOptionId,
  modelOptionsEqual,
  normalizeModelOptionsMap,
  preserveThinkingOptionForHarness,
  resolveActiveThinkingMatch,
  resolveActiveThinkingOption,
  resolveEffectiveBotHarness,
  resolveEffectiveHarnessDefaultModel,
  resolveExplicitBotHarness,
  resolveExplicitBotModel,
  resolveExplicitBotPermissionMode,
  resolveGlobalPermissionMode,
  resolveHarnessModelOptions,
  resolveHarnessPermissionModes,
  resolveMatchedOptionChoiceValue,
  resolveModelOptionChoices,
} from '../../lib/composerModel';
import { installedHarnesses as getInstalledHarnesses } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { UnifiedModelMenu } from '../UnifiedModelMenu';

export interface BotRuntimePatch {
  harness?: string;
  model?: string;
  modelOptions?: Record<string, string>;
  permissionMode?: BotPermissionModeValue;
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
  allowFollowGlobalPermMode?: boolean;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onUpdateBotRuntime: (botId: string, patch: BotRuntimePatch) => Promise<boolean>;
  onClose: () => void;
}

const EMPTY_MODEL_NAMES: Record<string, Record<string, string>> = {};

export const ChatSettingsPopover: React.FC<ChatSettingsPopoverProps> = ({
  open,
  activeBot,
  settings,
  harnesses,
  models,
  modelNames = EMPTY_MODEL_NAMES,
  lang,
  anchorRef,
  allowWorkspaceSandbox = true,
  allowFollowGlobalPermMode = true,
  onLoadModels,
  onUpdateBotRuntime,
  onClose,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const permSelectId = useId();
  const sandboxCheckId = useId();
  const optIdPrefix = useId();
  const popRef = useRef<HTMLDivElement | null>(null);
  const mountedRef = useRef(true);
  const userTouchedDraftRef = useRef(false);
  const effectiveHarnesses = harnesses ?? settings?.harnesses;

  const installed = useMemo(() => getInstalledHarnesses(settings), [settings]);
  const allowFollowGlobalHarness = allowFollowGlobalPermMode;
  const origHarness = allowFollowGlobalHarness
    ? resolveExplicitBotHarness(activeBot)
    : (activeBot.harness || settings?.defaultHarness || installed[0]?.id || '').trim();
  const origEffectiveHarness =
    resolveEffectiveBotHarness(activeBot, settings) || installed[0]?.id || '';
  const origModel = resolveExplicitBotModel(activeBot);
  const origModes = useMemo(
    () => resolveHarnessPermissionModes(origEffectiveHarness, effectiveHarnesses),
    [origEffectiveHarness, effectiveHarnesses]
  );
  const origPermMode: BotPermissionModeValue = allowFollowGlobalPermMode
    ? clampBotPermissionModeSelection(resolveExplicitBotPermissionMode(activeBot), origModes)
    : clampPermissionMode(activeBot.permissionMode, origModes);

  const [draftHarness, setDraftHarness] = useState(origHarness);
  const [draftModel, setDraftModel] = useState(origModel);
  const [draftModelOptions, setDraftModelOptions] = useState<Record<string, string>>(() =>
    normalizeModelOptionsMap(activeBot.modelOptions)
  );
  const [draftPermMode, setDraftPermMode] = useState<BotPermissionModeValue>(() => origPermMode);
  const [draftWorkspaceSandbox, setDraftWorkspaceSandbox] = useState(() => Boolean(activeBot.workspaceSandbox));
  const [saving, setSaving] = useState(false);

  const draftHarnessRef = useRef(draftHarness);
  draftHarnessRef.current = draftHarness;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (!open) return;
    userTouchedDraftRef.current = false;
    draftHarnessRef.current = origHarness;
    setDraftHarness(origHarness);
    setDraftModel(origModel);
    setDraftModelOptions(normalizeModelOptionsMap(activeBot.modelOptions));
    setDraftPermMode(origPermMode);
    setDraftWorkspaceSandbox(Boolean(activeBot.workspaceSandbox));
    setSaving(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, activeBot.id]);

  // Respect late origHarness/origModel/origPermMode updates while open before user interaction,
  // without clobbering edits once the user interacts.
  useEffect(() => {
    if (!open || userTouchedDraftRef.current) return;
    draftHarnessRef.current = origHarness;
    setDraftHarness((prev) => (prev === origHarness ? prev : origHarness));
    setDraftModel((prev) => (prev === origModel ? prev : origModel));
    setDraftPermMode((prev) => (prev === origPermMode ? prev : origPermMode));
  }, [open, origHarness, origModel, origPermMode]);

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

  const orderedHarnesses = useMemo<HarnessInfo[]>(() => {
    const all = effectiveHarnesses || [];
    const avail = all.filter((h) => h.installed === true);
    const out: HarnessInfo[] = [];
    const seen = new Set<string>();
    const topHarnessId = origHarness || origEffectiveHarness;
    if (topHarnessId) {
      const top = all.find((h) => h.id === topHarnessId) || { id: topHarnessId, label: topHarnessId, installed: true };
      out.push(top);
      seen.add(top.id);
    }
    for (const h of avail) {
      if (!seen.has(h.id)) {
        seen.add(h.id);
        out.push(h);
      }
    }
    return out;
  }, [effectiveHarnesses, origHarness, origEffectiveHarness]);

  const effectiveDraftHarness =
    draftHarness || (settings?.defaultHarness || '').trim() || origEffectiveHarness;

  const globalFollowSummary = useMemo(
    () => formatFollowGlobalSummary(settings, models, modelNames, t),
    [settings, models, modelNames, t]
  );

  const draftAvailableModes = useMemo(
    () => resolveHarnessPermissionModes(effectiveDraftHarness, effectiveHarnesses),
    [effectiveDraftHarness, effectiveHarnesses]
  );
  const draftSandboxSupported = useMemo(
    () => harnessSupportsNativeSandbox(effectiveDraftHarness, effectiveHarnesses),
    [effectiveDraftHarness, effectiveHarnesses]
  );
  const draftOptionDescriptors = useMemo(
    () => ensureThinkingOptionDescriptors(resolveHarnessModelOptions(effectiveDraftHarness, effectiveHarnesses)),
    [effectiveDraftHarness, effectiveHarnesses]
  );

  const effectiveFallbackDefaultModel = useMemo(
    () =>
      resolveEffectiveHarnessDefaultModel(
        effectiveDraftHarness,
        settings,
        effectiveDraftHarness === origEffectiveHarness ? activeBot.model || '' : ''
      ),
    [effectiveDraftHarness, origEffectiveHarness, activeBot.model, settings]
  );

  const hasSuffixThinkingVariants = useMemo(
    () =>
      Boolean(
        resolveActiveThinkingMatch({
          draftHarness: effectiveDraftHarness,
          draftModel,
          harnesses: orderedHarnesses,
          allowDefault: true,
          unifiedHarnessMode: true,
          defaultRowModel: effectiveFallbackDefaultModel,
          settings,
          models,
          modelNames,
        })
      ),
    [effectiveDraftHarness, draftModel, orderedHarnesses, effectiveFallbackDefaultModel, settings, models, modelNames]
  );

  const handleDraftChange = useCallback(
    (nextHarness: string, nextModel: string) => {
      userTouchedDraftRef.current = true;
      const cleanHarness = nextHarness.trim();
      const cleanModel = nextModel.trim();
      setDraftModel(cleanModel);
      if (cleanHarness === draftHarnessRef.current) return;
      draftHarnessRef.current = cleanHarness;
      setDraftHarness(cleanHarness);
      const resolvedNextH = cleanHarness || (settings?.defaultHarness || '').trim() || origEffectiveHarness;
      const nextModes = resolveHarnessPermissionModes(resolvedNextH, effectiveHarnesses);
      setDraftPermMode((cur) =>
        allowFollowGlobalPermMode
          ? clampBotPermissionModeSelection(cur, nextModes)
          : clampPermissionMode(cur, nextModes)
      );
      if (!harnessSupportsNativeSandbox(resolvedNextH, effectiveHarnesses)) {
        setDraftWorkspaceSandbox(false);
      }
      setDraftModelOptions((prev) => preserveThinkingOptionForHarness(prev, resolvedNextH, effectiveHarnesses));
    },
    [allowFollowGlobalPermMode, effectiveHarnesses, origEffectiveHarness, settings?.defaultHarness]
  );

  const handleConfirm = async (nextHarness: string, nextModel: string) => {
    if (saving) return;
    const cleanNextH = nextHarness.trim();
    const cleanNextM = nextModel.trim();
    const resolvedNextH = cleanNextH || (settings?.defaultHarness || '').trim() || origEffectiveHarness;
    const nextModes = resolveHarnessPermissionModes(resolvedNextH, effectiveHarnesses);
    const nextPerm: BotPermissionModeValue = allowFollowGlobalPermMode
      ? clampBotPermissionModeSelection(draftPermMode, nextModes)
      : clampPermissionMode(draftPermMode, nextModes);
    const nextOpts = normalizeModelOptionsMap(draftModelOptions);
    const origOpts = normalizeModelOptionsMap(activeBot.modelOptions);
    const patch: BotRuntimePatch = {};
    if (cleanNextH !== origHarness) {
      patch.harness = cleanNextH;
    }
    if (cleanNextM !== origModel) {
      patch.model = cleanNextM;
    }
    if (
      (cleanNextH !== origHarness && Object.keys(nextOpts).length > 0) ||
      (cleanNextH === origHarness && !modelOptionsEqual(nextOpts, origOpts))
    ) {
      patch.modelOptions = nextOpts;
    }
    if (nextPerm !== origPermMode) {
      patch.permissionMode = nextPerm;
    }
    if (allowWorkspaceSandbox) {
      const origSandbox = Boolean(activeBot.workspaceSandbox);
      const nextSandbox = harnessSupportsNativeSandbox(resolvedNextH, effectiveHarnesses) ? draftWorkspaceSandbox : false;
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

  const visibleOptionDescriptors = draftOptionDescriptors.filter(
    (opt) => !(hasSuffixThinkingVariants && isThinkingOptionId(opt.id))
  );

  const extraOptions =
    visibleOptionDescriptors.length > 0 || draftAvailableModes.length > 1 || allowWorkspaceSandbox ? (
      <>
        {visibleOptionDescriptors.map((opt: ModelOptionDescriptor) => {
          const ctrlId = `${optIdPrefix}-${opt.id}`;
          const keyName = `modelOption_${opt.id}`;
          const translated = t(keyName);
          const optLabel = translated !== keyName ? translated : isThinkingOptionId(opt.id) ? t('thinkingLevel') : opt.label || opt.id;
          if (opt.kind === 'boolean') {
            const checked = (draftModelOptions[opt.id] || '').toLowerCase() === 'true';
            return (
              <div key={opt.id} className="cset-opt-row">
                <label htmlFor={ctrlId} className="cset-opt-lbl">
                  {optLabel}
                </label>
                <input
                  id={ctrlId}
                  type="checkbox"
                  className="cset-opt-check"
                  checked={checked}
                  disabled={saving}
                  onChange={(e) =>
                    setDraftModelOptions((prev) => {
                      const next = { ...prev };
                      if (e.target.checked) next[opt.id] = 'true';
                      else delete next[opt.id];
                      return next;
                    })
                  }
                />
              </div>
            );
          }
          const rawCurVal = draftModelOptions[opt.id] || '';
          const thinkingOpt = isThinkingOptionId(opt.id);
          const choices = resolveModelOptionChoices(opt);
          const curVal = resolveMatchedOptionChoiceValue(rawCurVal, choices, thinkingOpt);
          const hasCurValInChoices = !curVal || choices.some((c) => c.value === curVal);
          return (
            <div key={opt.id} className="cset-opt-row">
              <label htmlFor={ctrlId} className="cset-opt-lbl">
                {optLabel}
              </label>
              <select
                id={ctrlId}
                className="cset-opt-sel"
                value={curVal}
                disabled={saving}
                onChange={(e) =>
                  setDraftModelOptions((prev) => {
                    const next = { ...prev };
                    if (e.target.value) next[opt.id] = e.target.value;
                    else delete next[opt.id];
                    return next;
                  })
                }
              >
                <option value="">{t('defaultModelLabel')}</option>
                {!hasCurValInChoices && (
                  <option value={curVal}>
                    {thinkingOpt ? formatThinkingLevelLabel(curVal, t) : curVal}
                  </option>
                )}
                {choices.map((c) => (
                  <option key={c.value} value={c.value}>
                    {thinkingOpt ? formatThinkingLevelLabel(c.value, t, c.label) : c.label || c.value}
                  </option>
                ))}
              </select>
            </div>
          );
        })}
        {draftAvailableModes.length > 1 && (() => {
          const draftGlobalPermMode = resolveGlobalPermissionMode(settings, draftAvailableModes, activeBot.permissionMode);
          return (
            <div className="cset-opt-row">
              <label htmlFor={permSelectId} className="cset-opt-lbl">
                {t('permMode')}
              </label>
              <select
                id={permSelectId}
                className="cset-opt-sel"
                value={draftPermMode}
                disabled={saving}
                onChange={(e) => {
                  userTouchedDraftRef.current = true;
                  setDraftPermMode(e.target.value as BotPermissionModeValue);
                }}
              >
                {allowFollowGlobalPermMode && (
                  <option value="">
                    {t('permModeFollowGlobal', { mode: t(`permMode_${draftGlobalPermMode}`) })}
                  </option>
                )}
                {draftAvailableModes.map((m) => (
                  <option key={m} value={m}>
                    {t(`permMode_${m}`)}
                  </option>
                ))}
              </select>
            </div>
          );
        })()}
        {allowWorkspaceSandbox && (
          <div className="cset-opt-col">
            <div className="cset-opt-row">
              <label htmlFor={sandboxCheckId} className={`cset-opt-lbl${!draftSandboxSupported ? ' disabled' : ''}`}>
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
              {draftSandboxSupported ? t('botWorkspaceSandboxHint') : t('botWorkspaceSandboxUnsupported')}
            </div>
          </div>
        )}
      </>
    ) : null;

  return (
    <div className="cset-layer" role="presentation">
      <div
        className="cset-backdrop"
        aria-hidden="true"
        onClick={() => {
          if (!saving) onClose();
        }}
      />
      <UnifiedModelMenu
        key={activeBot.id}
        title={t('chatSettings')}
        harnesses={orderedHarnesses}
        selectedHarness={origHarness}
        selectedModel={origModel}
        settings={settings}
        models={models}
        modelNames={modelNames}
        lang={lang}
        unifiedHarnessMode
        allowFollowParent={allowFollowGlobalHarness}
        followParentLabel={t('followGlobalDefault')}
        followParentSub={globalFollowSummary}
        allowDefault
        defaultRowModel={effectiveFallbackDefaultModel}
        saving={saving}
        preferredThinkingLevel={resolveActiveThinkingOption(draftModelOptions, draftOptionDescriptors)}
        headerOptions={extraOptions}
        onDraftChange={handleDraftChange}
        onConfirm={(h, m) => void handleConfirm(h, m)}
        onClose={onClose}
        onLoadModels={onLoadModels}
        popRef={popRef}
        testIdPrefix="chatSettings"
      />
    </div>
  );
};
