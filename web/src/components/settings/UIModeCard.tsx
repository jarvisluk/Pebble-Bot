import React, { useState } from 'react';
import type { ChatDetailFlag, ChatDetailLevel, ConfirmOptions, NodeInfo, ResolvedLang, ResolvedUIMode, UIModeConfig, UIModePreset } from '../../types';
import { translate } from '../../lib/i18n';
import { ALL_CHAT_DETAIL_LEVELS, CHAT_DETAIL_FLAG_META, CHAT_DETAIL_LEVEL_META } from '../../lib/uiMode';

interface UIModeCardProps {
  lang: ResolvedLang;
  uiMode: UIModeConfig | undefined;
  resolved: ResolvedUIMode;
  nodes: NodeInfo[];
  onSaveUIMode: (next: UIModeConfig) => Promise<void>;
  onConfirm: (opts: ConfirmOptions) => void;
  onToast: (msg: string) => void;
}

export const UIModeCard: React.FC<UIModeCardProps> = ({
  lang,
  uiMode,
  resolved,
  nodes,
  onSaveUIMode,
  onConfirm,
  onToast,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [busy, setBusy] = useState(false);
  const [showAdvancedChat, setShowAdvancedChat] = useState(false);

  const overrideMap = uiMode?.nodeOverrides || {};
  const overrideCount = Object.keys(overrideMap).length;
  const activeLevelIdx = Math.max(0, ALL_CHAT_DETAIL_LEVELS.indexOf(resolved.chatDetail));
  const activeLevelMeta = CHAT_DETAIL_LEVEL_META[activeLevelIdx] || CHAT_DETAIL_LEVEL_META[1];

  const saveGlobalPatch = async (
    patch: {
      mode?: UIModePreset;
      chatDetail?: ChatDetailLevel;
      chatFlags?: Partial<Record<ChatDetailFlag, boolean>>;
      resetCategories?: boolean;
    },
    toastMsg?: string,
  ) => {
    setBusy(true);
    try {
      await onSaveUIMode({
        ...(uiMode || {}),
        mode: patch.mode !== undefined ? patch.mode : resolved.mode,
        chatDetail: patch.chatDetail !== undefined ? patch.chatDetail : resolved.chatDetail,
        chatFlags: patch.chatFlags !== undefined ? patch.chatFlags : uiMode?.chatFlags,
        ...(patch.resetCategories ? { categories: {} } : {}),
        explicitlyChosen: true,
        legacyAutoDetected: false,
      });
      onToast(toastMsg || t('settingsSavedToast'));
    } finally {
      setBusy(false);
    }
  };

  const handleSelectChatDetail = async (level: ChatDetailLevel) => {
    await saveGlobalPatch({ chatDetail: level, chatFlags: {} });
  };

  const handleToggleChatFlag = async (flag: ChatDetailFlag) => {
    const nextFlags: Record<ChatDetailFlag, boolean> = {
      ...resolved.chatFlags,
      [flag]: !resolved.chatFlags[flag],
    };
    await saveGlobalPatch({ chatDetail: resolved.chatDetail, chatFlags: nextFlags });
  };

  const handleToggleDeveloperSettings = async () => {
    const nextMode: UIModePreset = resolved.showDeveloperSettings ? 'focus' : 'developer';
    await saveGlobalPatch(
      { mode: nextMode, resetCategories: true },
      nextMode === 'developer' ? t('uiModeSwitchedDevToast') : t('uiModeSwitchedFocusToast'),
    );
  };

  const handleSyncAllNodes = () => {
    const targetNodes = nodes.filter((n) => n.id && overrideMap[n.id]);
    const diffNames = targetNodes.map((n) => n.name || n.id).join(', ');
    const run = async () => {
      setBusy(true);
      try {
        await onSaveUIMode({
          mode: resolved.mode,
          chatDetail: resolved.chatDetail,
          chatFlags: resolved.chatCustom ? { ...resolved.chatFlags } : {},
          categories: { ...resolved.categories },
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
    <>
      <div className="set-group" data-testid="ui-mode-card">
        <div className="set-group-hd">
          <h2>{t('chatDetailSection')}</h2>
        </div>
        <section className="set-card set-card-rows">
          <div className="chat-detail-slider-block">
            <div className="chat-detail-head">
              <div className="set-row-main">
                <span className="set-row-lbl">{t('chatDetailSection')}</span>
                <span className="set-row-sub">{t('chatDetailSubtitle')}</span>
              </div>
              {resolved.chatCustom && (
                <span className="chat-detail-custom-pill">{t('chatDetailCustomTag')}</span>
              )}
            </div>
            <div className="chat-detail-slider-wrap">
              <input
                id="sChatDetailSlider"
                type="range"
                min={0}
                max={ALL_CHAT_DETAIL_LEVELS.length - 1}
                step={1}
                value={activeLevelIdx}
                disabled={busy}
                aria-label={t('chatDetailSection')}
                className="chat-detail-range"
                onChange={(e) => {
                  const idx = Number(e.target.value);
                  const next = ALL_CHAT_DETAIL_LEVELS[idx];
                  if (next) void handleSelectChatDetail(next);
                }}
              />
              <div className="chat-detail-stops">
                {CHAT_DETAIL_LEVEL_META.map((item, idx) => (
                  <button
                    key={item.id}
                    type="button"
                    disabled={busy}
                    className={`chat-detail-stop${idx === activeLevelIdx ? ' active' : ''}`}
                    onClick={() => void handleSelectChatDetail(item.id)}
                  >
                    {t(item.labelKey)}
                  </button>
                ))}
              </div>
            </div>
            <p className="chat-detail-summary">
              <strong>{t(activeLevelMeta.labelKey)}:</strong> {t(activeLevelMeta.descKey)}
            </p>
          </div>

          <button
            type="button"
            id="sUiModeCustomToggle"
            className="set-row set-row-toggle"
            aria-expanded={showAdvancedChat}
            onClick={() => setShowAdvancedChat((v) => !v)}
          >
            <div className="set-row-main">
              <span className="set-row-lbl">{t('chatDetailAdvancedToggle')}</span>
            </div>
            <div className="set-row-ctrl set-row-toggle-ctrl">
              <span>{showAdvancedChat ? t('uiModeHideCustom') : t('uiModeShowCustom')}</span>
              <svg
                className={`set-row-chev${showAdvancedChat ? ' open' : ''}`}
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <path d="m6 9 6 6 6-6" />
              </svg>
            </div>
          </button>

          {showAdvancedChat && CHAT_DETAIL_FLAG_META.map((item) => {
            const on = Boolean(resolved.chatFlags[item.id]);
            const switchId = `sChatFlag_${item.id}`;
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
                    onClick={() => void handleToggleChatFlag(item.id)}
                  />
                </div>
              </div>
            );
          })}
        </section>
      </div>

      <div className="set-group" data-testid="settings-exposure-card">
        <div className="set-group-hd">
          <h2>{t('settingsExposureSection')}</h2>
        </div>
        <section className="set-card set-card-rows">
          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sShowDevSettings" className="set-row-lbl">{t('settingsShowDevLabel')}</label>
              <span className="set-row-sub">{t('settingsShowDevDesc')}</span>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                id="sShowDevSettings"
                role="switch"
                aria-checked={resolved.showDeveloperSettings}
                className={`sw${resolved.showDeveloperSettings ? ' on' : ''}`}
                disabled={busy}
                onClick={() => void handleToggleDeveloperSettings()}
              />
            </div>
          </div>

          {overrideCount > 0 && (
            <div className="set-row">
              <div className="set-row-main">
                <span className="set-row-lbl">{t('uiModeSyncAllLabel')}</span>
                <span className="set-row-sub">
                  {t('uiModeSyncAllOverridesCount', { count: overrideCount })}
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
        </section>
        <p className="set-group-ft">
          {resolved.legacyAutoDetected ? `${t('uiModeGlobalSyncedHint')} ${t('uiModeLegacyHint')}` : t('uiModeGlobalSyncedHint')}
        </p>
      </div>
    </>
  );
};
