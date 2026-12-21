import React, { useState } from 'react';
import type { ConfirmOptions, NodeInfo, ResolvedLang, ResolvedUIMode, UIModeCategory, UIModeConfig, UIModePreset } from '../../types';
import { translate } from '../../lib/i18n';
import { ALL_UI_MODE_CATEGORIES, UI_MODE_CATEGORY_META } from '../../lib/uiMode';

interface UIModeCardProps {
  lang: ResolvedLang;
  uiMode: UIModeConfig | undefined;
  resolved: ResolvedUIMode;
  selfHostId: string;
  nodes: NodeInfo[];
  onSaveUIMode: (next: UIModeConfig) => Promise<void>;
  onConfirm: (opts: ConfirmOptions) => void;
  onToast: (msg: string) => void;
}

export const UIModeCard: React.FC<UIModeCardProps> = ({
  lang,
  uiMode,
  resolved,
  selfHostId,
  nodes,
  onSaveUIMode,
  onConfirm,
  onToast,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [busy, setBusy] = useState(false);
  const [showCustom, setShowCustom] = useState(false);

  const overrideMap = uiMode?.nodeOverrides || {};
  const overrideCount = Object.keys(overrideMap).length;

  const updateGlobalPreset = async (mode: UIModePreset) => {
    setBusy(true);
    try {
      const next: UIModeConfig = {
        ...(uiMode || {}),
        mode,
        categories: {},
        explicitlyChosen: true,
        legacyAutoDetected: false,
      };
      if (resolved.isOverridden && selfHostId) {
        const nextOv = { ...overrideMap };
        delete nextOv[selfHostId];
        next.nodeOverrides = nextOv;
      }
      await onSaveUIMode(next);
      onToast(mode === 'focus' ? t('uiModeSwitchedFocusToast') : t('uiModeSwitchedDevToast'));
    } finally {
      setBusy(false);
    }
  };

  const toggleCategory = async (cat: UIModeCategory) => {
    const nextVal = !resolved.categories[cat];
    setBusy(true);
    try {
      if (resolved.isOverridden && selfHostId) {
        const curOv = overrideMap[selfHostId] || {};
        await onSaveUIMode({
          ...(uiMode || {}),
          explicitlyChosen: true,
          nodeOverrides: {
            ...overrideMap,
            [selfHostId]: {
              ...curOv,
              categories: { ...(curOv.categories || {}), [cat]: nextVal },
            },
          },
        });
      } else {
        await onSaveUIMode({
          ...(uiMode || {}),
          mode: resolved.mode,
          explicitlyChosen: true,
          categories: { ...(uiMode?.categories || {}), [cat]: nextVal },
        });
      }
    } finally {
      setBusy(false);
    }
  };

  const toggleLocalOverride = async () => {
    if (!selfHostId) return;
    setBusy(true);
    try {
      const nextOv = { ...overrideMap };
      if (resolved.isOverridden) {
        delete nextOv[selfHostId];
      } else {
        nextOv[selfHostId] = {
          mode: resolved.mode,
          categories: { ...resolved.categories },
        };
      }
      await onSaveUIMode({
        ...(uiMode || {}),
        mode: uiMode?.mode || resolved.mode,
        explicitlyChosen: true,
        nodeOverrides: nextOv,
      });
    } finally {
      setBusy(false);
    }
  };

  const handleSyncAllNodes = () => {
    const targetNodes = nodes.filter((n) => n.id && overrideMap[n.id]);
    const diffNames = targetNodes.map((n) => n.name || n.id).join(', ');
    const run = async () => {
      setBusy(true);
      try {
        const cats: Partial<Record<UIModeCategory, boolean>> = {};
        for (const k of ALL_UI_MODE_CATEGORIES) cats[k] = resolved.categories[k];
        await onSaveUIMode({
          mode: resolved.mode,
          categories: cats,
          nodeOverrides: {},
          explicitlyChosen: true,
          legacyAutoDetected: false,
        });
        onToast(t('uiModeSyncAllDoneToast'));
      } finally {
        setBusy(false);
      }
    };
    if (targetNodes.length > 0) {
      onConfirm({
        title: t('uiModeSyncAllConfirmTitle'),
        text: t('uiModeSyncAllConfirmMsg', { count: targetNodes.length, nodes: diffNames }),
        okText: t('uiModeSyncAllConfirmBtn'),
        onOk: () => { void run(); },
      });
    } else {
      void run();
    }
  };

  return (
    <div className="set-group" data-testid="ui-mode-card">
      <div className="set-group-hd">
        <h2>{t('uiModeSection')}</h2>
      </div>
      <section className="set-card set-card-rows">
        <div className="set-row">
          <div className="set-row-main">
            <span className="set-row-lbl">{t('uiModePresetLabel')}</span>
            <span className="set-row-sub">
              {resolved.mode === 'focus' ? t('uiModeFocusDesc') : t('uiModeDevDesc')}
            </span>
          </div>
          <div className="set-row-ctrl">
            <select
              id="sUiModePreset"
              value={resolved.mode}
              disabled={busy}
              onChange={(e) => void updateGlobalPreset(e.target.value as UIModePreset)}
            >
              <option value="focus">{t('uiModeFocus')}</option>
              <option value="developer">{t('uiModeDeveloper')}</option>
            </select>
          </div>
        </div>

        {nodes.length > 1 && selfHostId && (
          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sUiModeLocalOverride" className="set-row-lbl">{t('uiModeLocalOverrideLabel')}</label>
              <span className="set-row-sub">{t('uiModeLocalOverrideDesc')}</span>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                id="sUiModeLocalOverride"
                role="switch"
                aria-checked={resolved.isOverridden}
                className={`sw${resolved.isOverridden ? ' on' : ''}`}
                disabled={busy}
                onClick={() => void toggleLocalOverride()}
              />
            </div>
          </div>
        )}

        {nodes.length > 1 && (
          <div className="set-row">
            <div className="set-row-main">
              <span className="set-row-lbl">{t('uiModeSyncAllLabel')}</span>
              <span className="set-row-sub">
                {overrideCount > 0
                  ? t('uiModeSyncAllOverridesCount', { count: overrideCount })
                  : t('uiModeSyncAllDesc')}
              </span>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                id="sUiModeSyncAll"
                className="mp"
                disabled={busy}
                onClick={handleSyncAllNodes}
              >
                {t('uiModeSyncAllBtn')}
              </button>
            </div>
          </div>
        )}

        <div className="set-row">
          <div className="set-row-main">
            <span className="set-row-lbl">{t('uiModeCustomLabel')}</span>
            <span className="set-row-sub">{t('uiModeCustomDesc')}</span>
          </div>
          <div className="set-row-ctrl">
            <button
              type="button"
              id="sUiModeCustomToggle"
              className="mp"
              onClick={() => setShowCustom((v) => !v)}
            >
              {showCustom ? t('uiModeHideCustom') : t('uiModeShowCustom')}
            </button>
          </div>
        </div>

        {showCustom && UI_MODE_CATEGORY_META.map((item) => {
          const on = Boolean(resolved.categories[item.id]);
          const switchId = `sUiCat_${item.id}`;
          return (
            <div className="set-row" key={item.id}>
              <div className="set-row-main">
                <label htmlFor={switchId} className="set-row-lbl">{t(item.labelKey)}</label>
                <span className="set-row-sub">{t(item.descKey)}</span>
              </div>
              <div className="set-row-ctrl">
                <button
                  type="button"
                  id={switchId}
                  role="switch"
                  aria-checked={on}
                  className={`sw${on ? ' on' : ''}`}
                  disabled={busy}
                  onClick={() => void toggleCategory(item.id)}
                />
              </div>
            </div>
          );
        })}
      </section>
      {resolved.legacyAutoDetected && (
        <p className="set-group-ft">{t('uiModeLegacyHint')}</p>
      )}
    </div>
  );
};
