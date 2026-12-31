import React from 'react';
import type { ChatDetailLevel } from '../../types';
import { CHAT_DETAIL_LEVEL_META } from '../../lib/uiMode';

interface StepUIModeProps {
  t: (k: string, vars?: Record<string, string | number>) => string;
  chatDetail: ChatDetailLevel;
  onSelectChatDetail: (level: ChatDetailLevel) => void;
  syncAll: boolean;
  onChangeSyncAll: (v: boolean) => void;
  busy: boolean;
}

const PREVIEW_FOOTERS: Record<ChatDetailLevel, string> = {
  minimal: '14:32',
  compact: '14:32 · 3 tools',
  standard: '14:32 · 3.4s · 68 tok/s · 12.4K · 92% cached',
  detailed: '14:32 · 3.4s · 68 tok/s · 12.4K · $0.0082 · cache_hit',
};

export const StepUIMode: React.FC<StepUIModeProps> = ({
  t,
  chatDetail,
  onSelectChatDetail,
  syncAll,
  onChangeSyncAll,
  busy,
}) => {
  const activeMeta = CHAT_DETAIL_LEVEL_META.find((item) => item.id === chatDetail) || CHAT_DETAIL_LEVEL_META[1];

  return (
    <div id="ubStepUiMode" className="set-stack">
      <div className="unbox-list" role="radiogroup" aria-label={t('ubUiModeTitle')}>
        {CHAT_DETAIL_LEVEL_META.map((item) => {
          const selected = chatDetail === item.id;
          return (
            <div key={item.id} className={`unbox-item${selected ? ' on' : ''}`}>
              <div className="unbox-item-hd">
                <button
                  type="button"
                  role="radio"
                  aria-checked={selected}
                  className="unbox-item-main"
                  disabled={busy}
                  onClick={() => onSelectChatDetail(item.id)}
                >
                  <span className="unbox-item-text">
                    <span className="unbox-item-name">
                      {t(item.labelKey)}
                      {item.id === 'compact' && (
                        <>
                          {' '}
                          <span className="mp">{t('ubChatDetailRecommended')}</span>
                        </>
                      )}
                    </span>
                    <span className="unbox-uimode-body">{t(item.descKey)}</span>
                  </span>
                </button>
                <div className="unbox-item-acts">
                  {selected && (
                    <span className="mp go unbox-selected-pill">{t('ubSelected')}</span>
                  )}
                </div>
              </div>
            </div>
          );
        })}
      </div>

      <div className="note unbox-uimode-preview">
        <div className="unbox-uimode-preview-hd">
          <strong>{t('ubUiModePreviewTitle')}</strong>
        </div>
        <div className="unbox-uimode-chat-mock">
          <div className="unbox-uimode-bubble">
            {t(activeMeta.descKey)}
          </div>
          <div className="unbox-uimode-foot">
            {PREVIEW_FOOTERS[chatDetail]}
          </div>
        </div>
      </div>

      <div className="note">
        <div className="set-row">
          <div className="set-row-main">
            <label htmlFor="ubUiModeSyncAll" className="set-row-lbl">
              {syncAll ? t('ubUiModeScopeSyncAll') : t('ubUiModeScopeCurrentOnly')}
            </label>
          </div>
          <div className="set-row-ctrl">
            <button
              type="button"
              id="ubUiModeSyncAll"
              role="switch"
              aria-checked={syncAll}
              className={`sw${syncAll ? ' on' : ''}`}
              disabled={busy}
              onClick={() => onChangeSyncAll(!syncAll)}
            />
          </div>
        </div>
      </div>
    </div>
  );
};
