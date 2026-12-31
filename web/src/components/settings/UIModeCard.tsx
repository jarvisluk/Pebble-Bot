import React, { useState } from 'react';
import type { ChatDetailFlag, ChatDetailLevel, ConfirmOptions, NodeInfo, ResolvedLang, ResolvedUIMode, UIModeConfig } from '../../types';
import { translate } from '../../lib/i18n';
import {
  ALL_CHAT_DETAIL_LEVELS,
  CHAT_DETAIL_FLAG_META,
  CHAT_DETAIL_LEVEL_META,
  clearLocalChatDetail,
  saveLocalChatDetail,
} from '../../lib/uiMode';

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
  const activeLevelIdx = Math.max(0, ALL_CHAT_DETAIL_LEVELS.indexOf(resolved.chatDetail));
  const activeLevelMeta = CHAT_DETAIL_LEVEL_META[activeLevelIdx] || CHAT_DETAIL_LEVEL_META[1];
  const baseGlobalUpdatedAt = (resolved.globalUpdatedAt || uiMode?.updatedAt || '').trim();

  const handleSelectChatDetail = (level: ChatDetailLevel) => {
    saveLocalChatDetail({
      chatDetail: level,
      baseGlobalUpdatedAt,
    });
    onToast(t('settingsSavedToast'));
  };

  const handleToggleChatFlag = (flag: ChatDetailFlag) => {
    const nextFlags: Record<ChatDetailFlag, boolean> = {
      ...resolved.chatFlags,
      [flag]: !resolved.chatFlags[flag],
    };
    saveLocalChatDetail({
      chatDetail: resolved.chatDetail,
      chatFlags: nextFlags,
      baseGlobalUpdatedAt,
    });
    onToast(t('settingsSavedToast'));
  };

  const handleFollowGlobal = () => {
    clearLocalChatDetail();
    onToast(t('chatDetailFollowGlobalToast'));
  };

  const handleSyncAllNodes = () => {
    const targetNodes = nodes.filter((n) => n.id && overrideMap[n.id]);
    const diffNames = targetNodes.map((n) => n.name || n.id).join(', ');
    const run = async () => {
      setBusy(true);
      try {
        await onSaveUIMode({
          ...(uiMode || {}),
          chatDetail: resolved.chatDetail,
          chatFlags: resolved.chatCustom ? { ...resolved.chatFlags } : {},
          nodeOverrides: {},
          explicitlyChosen: true,
          legacyAutoDetected: false,
        });
        clearLocalChatDetail();
        onToast(t('chatDetailSyncAllDoneToast'));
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
        <h2>{t('chatDetailSection')}</h2>
      </div>
      <section className="set-card set-card-rows">
        <div className="chat-detail-slider-block">
          <div className="chat-detail-head">
            <div className="set-row-main">
              <span className="set-row-lbl">{t('chatDetailSection')}</span>
              <span className="set-row-sub">{t('chatDetailSubtitle')}</span>
            </div>
            <div className="row-inline-sm">
              {resolved.isLocalOverride && (
                <span className="chat-detail-custom-pill" data-testid="chat-detail-local-badge">
                  {t('chatDetailLocalOverriddenTag')}
                </span>
              )}
              {resolved.chatCustom && (
                <span className="chat-detail-custom-pill">{t('chatDetailCustomTag')}</span>
              )}
            </div>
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
                if (next) handleSelectChatDetail(next);
              }}
            />
            <div className="chat-detail-stops">
              {CHAT_DETAIL_LEVEL_META.map((item, idx) => (
                <button
                  key={item.id}
                  type="button"
                  disabled={busy}
                  className={`chat-detail-stop${idx === activeLevelIdx ? ' active' : ''}`}
                  onClick={() => handleSelectChatDetail(item.id)}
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
                  onClick={() => handleToggleChatFlag(item.id)}
                />
              </div>
            </div>
          );
        })}

        <div className="set-row">
          <div className="set-row-main">
            <span className="set-row-lbl">{t('chatDetailSyncAllBtn')}</span>
            <span className="set-row-sub">{t('uiModeSyncAllDesc')}</span>
          </div>
          <div className="set-row-ctrl">
            {resolved.isLocalOverride && (
              <button
                type="button"
                id="sChatDetailFollowGlobal"
                className="mp"
                disabled={busy}
                onClick={handleFollowGlobal}
              >
                {t('chatDetailFollowGlobalBtn')}
              </button>
            )}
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
      </section>
      <p className="set-group-ft">{t('chatDetailLocalScopeHint')}</p>
    </div>
  );
};
