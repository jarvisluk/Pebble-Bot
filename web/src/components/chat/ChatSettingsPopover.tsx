import React, { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import type { BotStatus, HarnessInfo, PermissionMode, ResolvedLang, SettingsData } from '../../types';
import {
  clampPermissionMode,
  harnessSupportsNativeSandbox,
  resolveExplicitBotModel,
  resolveHarnessPermissionModes,
} from '../../lib/composerModel';
import { installedHarnesses as getInstalledHarnesses } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { UnifiedModelMenu } from '../UnifiedModelMenu';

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
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const permSelectId = useId();
  const sandboxCheckId = useId();
  const popRef = useRef<HTMLDivElement | null>(null);
  const mountedRef = useRef(true);
  const effectiveHarnesses = harnesses ?? settings?.harnesses;

  const [draftHarness, setDraftHarness] = useState('');
  const [draftPermMode, setDraftPermMode] = useState<PermissionMode>('auto');
  const [draftWorkspaceSandbox, setDraftWorkspaceSandbox] = useState(false);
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
    setDraftPermMode(clampPermissionMode(activeBot.permissionMode, origModes));
    setDraftWorkspaceSandbox(Boolean(activeBot.workspaceSandbox));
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

  const handleDraftChange = useCallback(
    (nextHarness: string) => {
      if (nextHarness === draftHarness) return;
      setDraftHarness(nextHarness);
      const nextModes = resolveHarnessPermissionModes(nextHarness, effectiveHarnesses);
      setDraftPermMode((cur) => clampPermissionMode(cur, nextModes));
      if (!harnessSupportsNativeSandbox(nextHarness, effectiveHarnesses)) {
        setDraftWorkspaceSandbox(false);
      }
    },
    [draftHarness, effectiveHarnesses]
  );

  const handleConfirm = async (nextHarness: string, nextModel: string) => {
    if (saving) return;
    const origModes = resolveHarnessPermissionModes(origHarness, effectiveHarnesses);
    const origPerm = clampPermissionMode(activeBot.permissionMode, origModes);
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
      const nextSandbox = harnessSupportsNativeSandbox(nextHarness, effectiveHarnesses) ? draftWorkspaceSandbox : false;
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

  const extraOptions =
    draftAvailableModes.length > 1 || allowWorkspaceSandbox ? (
      <>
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
