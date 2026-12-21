import React, { useState } from 'react';
import type { UIModePreset } from '../../types';

interface StepUIModeProps {
  t: (k: string, vars?: Record<string, string | number>) => string;
  mode: UIModePreset;
  onSelectMode: (mode: UIModePreset) => void;
  syncAll: boolean;
  onChangeSyncAll: (v: boolean) => void;
  busy: boolean;
}

const FOCUS_TABS = ['tabGeneral', 'tabModels', 'tabMemory', 'tabRemote'] as const;
const DEV_TABS = [
  'tabGeneral',
  'tabModels',
  'tabQuota',
  'tabContext',
  'tabMemory',
  'tabRemote',
  'tabProjects',
  'tabVault',
  'tabRoutines',
  'tabDesktop',
] as const;

export const StepUIMode: React.FC<StepUIModeProps> = ({
  t,
  mode,
  onSelectMode,
  syncAll,
  onChangeSyncAll,
  busy,
}) => {
  const [previewTab, setPreviewTab] = useState<'settings' | 'chat'>('settings');
  const previewTabs = mode === 'developer' ? DEV_TABS : FOCUS_TABS;

  const modes: Array<{
    id: UIModePreset;
    titleKey: string;
    badgeKey: string;
    bodyKey: string;
    summaryKey: string;
  }> = [
    {
      id: 'focus',
      titleKey: 'ubUiModeFocusTitle',
      badgeKey: 'ubUiModeFocusBadge',
      bodyKey: 'ubUiModeFocusBody',
      summaryKey: 'ubUiModeFocusSummary',
    },
    {
      id: 'developer',
      titleKey: 'ubUiModeDevTitle',
      badgeKey: 'ubUiModeDevBadge',
      bodyKey: 'ubUiModeDevBody',
      summaryKey: 'ubUiModeDevSummary',
    },
  ];

  return (
    <div id="ubStepUiMode" className="set-stack">
      <div className="unbox-list" role="radiogroup" aria-label={t('ubUiModeTitle')}>
        {modes.map((item) => {
          const selected = mode === item.id;
          return (
            <div key={item.id} className={`unbox-item${selected ? ' on' : ''}`}>
              <div className="unbox-item-hd">
                <button
                  type="button"
                  role="radio"
                  aria-checked={selected}
                  className="unbox-item-main"
                  disabled={busy}
                  onClick={() => onSelectMode(item.id)}
                >
                  <span className="unbox-item-text">
                    <span className="unbox-item-name">
                      {t(item.titleKey)}{' '}
                      <span className="mp">{t(item.badgeKey)}</span>
                    </span>
                    <span className="unbox-uimode-body">{t(item.bodyKey)}</span>
                    <span className="unbox-item-path">{t(item.summaryKey)}</span>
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
          <div className="unbox-uimode-preview-tabs" role="tablist" aria-label={t('ubUiModePreviewTitle')}>
            <button
              type="button"
              role="tab"
              aria-selected={previewTab === 'settings'}
              className={`mp${previewTab === 'settings' ? ' go' : ''}`}
              onClick={() => setPreviewTab('settings')}
            >
              {t('ubUiModePreviewSettings')}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={previewTab === 'chat'}
              className={`mp${previewTab === 'chat' ? ' go' : ''}`}
              onClick={() => setPreviewTab('chat')}
            >
              {t('ubUiModePreviewChat')}
            </button>
          </div>
        </div>

        {previewTab === 'settings' ? (
          <div className="unbox-uimode-preview-pills">
            {previewTabs.map((key) => (
              <span key={key} className="mp">
                {t(key)}
              </span>
            ))}
          </div>
        ) : (
          <div className="unbox-uimode-chat-mock">
            <div className="unbox-uimode-bubble">
              {mode === 'developer' ? t('ubUiModeDevSummary') : t('ubUiModeFocusSummary')}
            </div>
            <div className="unbox-uimode-foot">
              {mode === 'developer'
                ? '14:32 · 3.4s · 68 tok/s · 12.4K · $0.0082'
                : '14:32'}
            </div>
          </div>
        )}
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
