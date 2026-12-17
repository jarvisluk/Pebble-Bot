import React, { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import type { BotStatus, HarnessInfo, ModelOptionDescriptor, PermissionMode, ResolvedLang, SettingsData } from '../../types';
import {
  clampPermissionMode,
  ensureThinkingOptionDescriptors,
  formatThinkingLevelLabel,
  getModelCatalogIndex,
  harnessSupportsNativeSandbox,
  isThinkingOptionId,
  modelOptionsEqual,
  normalizeModelOptionsMap,
  preserveThinkingOptionForHarness,
  resolveActiveThinkingOption,
  resolveExplicitBotModel,
  resolveHarnessAutoRotate,
  resolveHarnessDefaultModel,
  resolveHarnessModelOptions,
  resolveHarnessPermissionModes,
} from '../../lib/composerModel';
import { installedHarnesses as getInstalledHarnesses } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { UnifiedModelMenu } from '../UnifiedModelMenu';

export interface BotRuntimePatch {
  harness?: string;
  model?: string;
  modelOptions?: Record<string, string>;
  permissionMode?: PermissionMode;
  workspaceSandbox?: boolean;
  harnessAutoRotate?: Record<string, boolean>;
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
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const permSelectId = useId();
  const sandboxCheckId = useId();
  const autoRotateCheckId = useId();
  const optIdPrefix = useId();
  const popRef = useRef<HTMLDivElement | null>(null);
  const mountedRef = useRef(true);
  const effectiveHarnesses = harnesses ?? settings?.harnesses;

  const [draftHarness, setDraftHarness] = useState('');
  const [draftModel, setDraftModel] = useState('');
  const [draftModelOptions, setDraftModelOptions] = useState<Record<string, string>>({});
  const [draftPermMode, setDraftPermMode] = useState<PermissionMode>('auto');
  const [draftWorkspaceSandbox, setDraftWorkspaceSandbox] = useState(false);
  const [draftAutoRotate, setDraftAutoRotate] = useState(false);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const installed = useMemo(() => getInstalledHarnesses(settings), [settings]);
  const origHarness = activeBot.harness || settings?.defaultHarness || installed[0]?.id || '';
  const origModel = resolveExplicitBotModel(activeBot);

  useEffect(() => {
    if (!open) return;
    const origModes = resolveHarnessPermissionModes(origHarness, effectiveHarnesses);
    setDraftHarness(origHarness);
    setDraftModel(origModel);
    setDraftModelOptions(normalizeModelOptionsMap(activeBot.modelOptions));
    setDraftPermMode(clampPermissionMode(activeBot.permissionMode, origModes));
    setDraftWorkspaceSandbox(Boolean(activeBot.workspaceSandbox));
    setDraftAutoRotate(resolveHarnessAutoRotate(origHarness, settings?.sessionContext));
    setSaving(false);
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

  const orderedHarnesses = useMemo<HarnessInfo[]>(() => {
    const all = effectiveHarnesses || [];
    const avail = all.filter((h) => h.installed === true);
    const out: HarnessInfo[] = [];
    const seen = new Set<string>();
    if (origHarness) {
      const top = all.find((h) => h.id === origHarness) || { id: origHarness, label: origHarness, installed: true };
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
  }, [effectiveHarnesses, origHarness]);

  const draftAvailableModes = useMemo(
    () => resolveHarnessPermissionModes(draftHarness, effectiveHarnesses),
    [draftHarness, effectiveHarnesses]
  );
  const draftSandboxSupported = useMemo(
    () => harnessSupportsNativeSandbox(draftHarness, effectiveHarnesses),
    [draftHarness, effectiveHarnesses]
  );
  const draftOptionDescriptors = useMemo(
    () => ensureThinkingOptionDescriptors(resolveHarnessModelOptions(draftHarness, effectiveHarnesses)),
    [draftHarness, effectiveHarnesses]
  );
  const draftHarnessLabel = useMemo(
    () => effectiveHarnesses?.find((h) => h.id === draftHarness)?.label || draftHarness,
    [effectiveHarnesses, draftHarness]
  );

  const hasSuffixThinkingVariants = useMemo(() => {
    const effectiveModel = draftModel || resolveHarnessDefaultModel(draftHarness, settings);
    if (!effectiveModel) return false;
    const match = getModelCatalogIndex(models[draftHarness], modelNames[draftHarness]).byModelId.get(effectiveModel);
    return Boolean(match?.group.hasVariants);
  }, [draftHarness, draftModel, settings, models, modelNames]);

  const handleDraftChange = useCallback(
    (nextHarness: string, nextModel: string) => {
      setDraftModel(nextModel);
      if (nextHarness === draftHarness) return;
      setDraftHarness(nextHarness);
      const nextModes = resolveHarnessPermissionModes(nextHarness, effectiveHarnesses);
      setDraftPermMode((cur) => clampPermissionMode(cur, nextModes));
      if (!harnessSupportsNativeSandbox(nextHarness, effectiveHarnesses)) {
        setDraftWorkspaceSandbox(false);
      }
      setDraftModelOptions((prev) => preserveThinkingOptionForHarness(prev, nextHarness, effectiveHarnesses));
      setDraftAutoRotate(resolveHarnessAutoRotate(nextHarness, settings?.sessionContext));
    },
    [draftHarness, effectiveHarnesses, settings?.sessionContext]
  );

  const handleConfirm = async (nextHarness: string, nextModel: string) => {
    if (saving) return;
    const origModes = resolveHarnessPermissionModes(origHarness, effectiveHarnesses);
    const origPerm = clampPermissionMode(activeBot.permissionMode, origModes);
    const nextModes = resolveHarnessPermissionModes(nextHarness, effectiveHarnesses);
    const nextPerm = clampPermissionMode(draftPermMode, nextModes);
    const nextOpts = normalizeModelOptionsMap(draftModelOptions);
    const origOpts = normalizeModelOptionsMap(activeBot.modelOptions);
    const patch: BotRuntimePatch = {};
    if (nextHarness && nextHarness !== origHarness) {
      patch.harness = nextHarness;
    }
    if (nextModel !== origModel) {
      patch.model = nextModel;
    }
    if (
      (nextHarness !== origHarness && Object.keys(nextOpts).length > 0) ||
      (nextHarness === origHarness && !modelOptionsEqual(nextOpts, origOpts))
    ) {
      patch.modelOptions = nextOpts;
    }
    if (nextPerm !== origPerm) {
      patch.permissionMode = nextPerm;
    }
    if (allowWorkspaceSandbox) {
      const origSandbox = Boolean(activeBot.workspaceSandbox);
      const nextSandbox = harnessSupportsNativeSandbox(nextHarness, effectiveHarnesses) ? draftWorkspaceSandbox : false;
      if (nextSandbox !== origSandbox) {
        patch.workspaceSandbox = nextSandbox;
      }
    }
    if (nextHarness) {
      const origAutoRotate = resolveHarnessAutoRotate(nextHarness, settings?.sessionContext);
      if (draftAutoRotate !== origAutoRotate) {
        patch.harnessAutoRotate = {
          ...(settings?.sessionContext?.harnessAutoRotate || {}),
          [nextHarness]: draftAutoRotate,
        };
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
    visibleOptionDescriptors.length > 0 || draftAvailableModes.length > 1 || allowWorkspaceSandbox || Boolean(draftHarness) ? (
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
          const curVal = draftModelOptions[opt.id] || '';
          const thinkingOpt = isThinkingOptionId(opt.id);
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
                {(opt.choices || []).map((c) => (
                  <option key={c.value} value={c.value}>
                    {thinkingOpt ? formatThinkingLevelLabel(c.value, t) : c.label || c.value}
                  </option>
                ))}
              </select>
            </div>
          );
        })}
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
        {draftHarness && (
          <div className="cset-opt-col">
            <div className="cset-opt-row">
              <label htmlFor={autoRotateCheckId} className="cset-opt-lbl">
                {t('harnessAutoRotate')}
              </label>
              <input
                id={autoRotateCheckId}
                type="checkbox"
                className="cset-opt-check"
                checked={draftAutoRotate}
                disabled={saving}
                onChange={(e) => setDraftAutoRotate(e.target.checked)}
              />
            </div>
            <div className="cset-opt-hint">{t('harnessAutoRotateHint', { harness: draftHarnessLabel })}</div>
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
        key={`${activeBot.id}-${origHarness}-${origModel}`}
        title={t('chatSettings')}
        harnesses={orderedHarnesses}
        selectedHarness={origHarness}
        selectedModel={origModel}
        settings={settings}
        models={models}
        modelNames={modelNames}
        lang={lang}
        unifiedHarnessMode
        allowDefault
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
