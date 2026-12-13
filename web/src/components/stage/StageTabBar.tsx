import React from 'react';
import type { BotStatus, ResolvedLang, StageTab, TakeoverRequest } from '../../types';
import { translate } from '../../lib/i18n';
import type { GridLayoutMode } from '../desktop/DesktopGridPane';
import { StageBotSwitcher } from './StageBotSwitcher';
import { StageIcon } from './StageIcon';

interface StageTabBarProps {
  tabs: StageTab[];
  activeTabId: string;
  chatOpen: boolean;
  bots: BotStatus[];
  activeBotId: string;
  lang: ResolvedLang;
  takeovers?: TakeoverRequest[];
  showGridLayout?: boolean;
  gridLayout?: GridLayoutMode;
  onChangeGridLayout?: (mode: GridLayoutMode) => void;
  onBack: () => void;
  onToggleChat: () => void;
  onSelectBot: (id: string) => void;
  onSelectTab: (id: string) => void;
  onCloseTab: (id: string) => void;
  onNewTab: () => void;
}

export const StageTabBar: React.FC<StageTabBarProps> = ({
  tabs,
  activeTabId,
  chatOpen,
  bots,
  activeBotId,
  lang,
  takeovers = [],
  showGridLayout = false,
  gridLayout = 'grid',
  onChangeGridLayout,
  onBack,
  onToggleChat,
  onSelectBot,
  onSelectTab,
  onCloseTab,
  onNewTab,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  return (
    <header className="stage-topbar">
      <div className="stage-topbar-left">
        <div className="stage-topbar-nav">
          <button
            type="button"
            className="stage-icon-btn"
            title={t('backToChat')}
            aria-label={t('backToChat')}
            onClick={onBack}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <path d="M15 18l-6-6 6-6" />
            </svg>
          </button>

          <button
            type="button"
            className={`stage-icon-btn stage-chat-btn${chatOpen ? ' on' : ''}`}
            title={t('deskChatSidebarTitle')}
            aria-label={t('deskChatSidebarTitle')}
            onClick={onToggleChat}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
              <rect x="3" y="4" width="18" height="16" rx="4" />
              <path d="M9 4v16" />
            </svg>
          </button>

          {bots.length > 0 && (
            <StageBotSwitcher
              bots={bots}
              activeBotId={activeBotId}
              lang={lang}
              onSelectBot={onSelectBot}
            />
          )}

          <span className="stage-topbar-sep" aria-hidden="true" />
        </div>

        <nav className="stage-tab-strip" aria-label={t('stageTabsAria')}>
          {tabs.map((tab, idx) => {
            const active = tab.id === activeTabId;
            const nextActive = idx + 1 < tabs.length && tabs[idx + 1].id === activeTabId;
            const hasAlert =
              tab.kind === 'desktop' &&
              Boolean(tab.target) &&
              takeovers.some((to) => to.target === tab.target);
            return (
              <React.Fragment key={tab.id}>
                <div
                  className={`stage-tab-pill${active ? ' active' : ''}`}
                  title={tab.subtitle || tab.title}
                >
                  <button
                    type="button"
                    className="stage-tab-main"
                    onClick={() => onSelectTab(tab.id)}
                  >
                    <StageIcon kind={tab.kind} className="stage-tab-ico" />
                    <span className="stage-tab-title">{tab.title}</span>
                    {hasAlert && <span className="stage-tab-dot alert" aria-hidden="true" />}
                  </button>
                  {tab.closable !== false && (
                    <button
                      type="button"
                      className="stage-tab-close"
                      aria-label={t('stageCloseTab')}
                      title={t('stageCloseTab')}
                      onClick={(e) => {
                        e.stopPropagation();
                        onCloseTab(tab.id);
                      }}
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round">
                        <path d="M7 7l10 10M17 7 7 17" />
                      </svg>
                    </button>
                  )}
                </div>
                {idx < tabs.length - 1 && !active && !nextActive && (
                  <span className="stage-tab-sep" aria-hidden="true" />
                )}
              </React.Fragment>
            );
          })}
          <button
            type="button"
            className="stage-tab-add"
            title={t('stageOpenNewTab')}
            aria-label={t('stageOpenNewTab')}
            onClick={onNewTab}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round">
              <path d="M12 5v14M5 12h14" />
            </svg>
          </button>
        </nav>
      </div>

      {showGridLayout && onChangeGridLayout && (
        <div className="stage-topbar-right">
          <div className="stage-layout-seg" role="group" aria-label={t('stageAllScreens')}>
            <button
              type="button"
              className={gridLayout === 'grid' ? 'on' : ''}
              title={t('stageGridLayout')}
              aria-label={t('stageGridLayout')}
              onClick={() => onChangeGridLayout('grid')}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <rect x="3" y="3" width="7" height="7" rx="1.5" />
                <rect x="14" y="3" width="7" height="7" rx="1.5" />
                <rect x="3" y="14" width="7" height="7" rx="1.5" />
                <rect x="14" y="14" width="7" height="7" rx="1.5" />
              </svg>
            </button>
            <button
              type="button"
              className={gridLayout === 'split' ? 'on' : ''}
              title={t('stageSplitLayout')}
              aria-label={t('stageSplitLayout')}
              onClick={() => onChangeGridLayout('split')}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <rect x="3" y="4" width="8" height="16" rx="1.5" />
                <rect x="13" y="4" width="8" height="16" rx="1.5" />
              </svg>
            </button>
          </div>
        </div>
      )}
    </header>
  );
};
