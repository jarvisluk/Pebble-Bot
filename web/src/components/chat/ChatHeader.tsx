import React, { useId } from 'react';
import type {
  ActiveDesktopTarget,
  BotStatus,
  ResolvedLang,
  TakeoverRequest,
} from '../../types';
import { translate } from '../../lib/i18n';
import type { SubBotHeaderSummary } from '../../lib/tasks';
import { BotAvatar } from '../BotAvatar';
import { StageBotSwitcher } from '../stage/StageBotSwitcher';

interface ChatHeaderProps {
  inDesktopSidebar: boolean;
  bots: BotStatus[];
  activeBot?: BotStatus;
  takeovers: TakeoverRequest[];
  activeDeskTarget?: ActiveDesktopTarget;
  deskOpen: boolean;
  hasUnreadLatestStage?: boolean;
  subBotSummary?: SubBotHeaderSummary;
  lang: ResolvedLang;
  onOpenMenu: () => void;
  onToggleDesktop: () => void;
  onOpenStage?: () => void;
  onOpenDesktopTarget: (target: string, botId?: string) => void;
  onSwitchBackLocal?: () => void;
  onResolveTakeover: (to: TakeoverRequest) => void;
  detailOpen?: boolean;
  onOpenDetail: () => void;
  onSelectBot?: (id: string) => void;
  onCloseDesktopChat?: () => void;
  searchOpen?: boolean;
  onToggleSearch?: () => void;
}

export const ChatHeader: React.FC<ChatHeaderProps> = ({
  inDesktopSidebar,
  bots,
  activeBot,
  takeovers,
  activeDeskTarget,
  deskOpen,
  hasUnreadLatestStage = false,
  subBotSummary,
  lang,
  onOpenMenu,
  onToggleDesktop,
  onOpenStage,
  onOpenDesktopTarget,
  onSwitchBackLocal,
  onResolveTakeover,
  detailOpen = false,
  onOpenDetail,
  onSelectBot,
  onCloseDesktopChat,
  searchOpen = false,
  onToggleSearch,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const uid = useId();
  const firstTakeover = takeovers[0] || null;
  const latestTitle = activeBot?.latestStage?.title || activeBot?.latestStage?.path || '';
  const stageLabel = latestTitle ? t('stageLatestTab', { title: latestTitle }) : t('stageOpenWorkspace');

  return (
    <>
    <div className="chat-hd">
      {!inDesktopSidebar && (
        <button
          id="menuBtn"
          type="button"
          className="ghost menu"
          aria-label={t('expandSide')}
          title={t('expandSideTitle')}
          onClick={onOpenMenu}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
            <path d="M4 7h16M4 12h16M4 17h10" />
          </svg>
        </button>
      )}
      {inDesktopSidebar && bots.length > 0 && onSelectBot ? (
        <div className="who">
          <StageBotSwitcher
            bots={bots}
            activeBotId={activeBot?.id || ''}
            lang={lang}
            onSelectBot={onSelectBot}
            variant="sidebar"
            buttonId="deskChatBotSel"
          />
        </div>
      ) : (
        <>
          <div id={inDesktopSidebar ? undefined : 'hdAv'}>
            {activeBot ? <BotAvatar id={activeBot.id} bots={bots} /> : null}
          </div>
          <div className="who">
            <h1 id={inDesktopSidebar ? undefined : 'hdName'}>{activeBot ? activeBot.name : 'Pebble'}</h1>
          </div>
        </>
      )}
      <div className="hd-acts">
        {inDesktopSidebar ? (
          <button
            id="deskChatCloseBtn"
            type="button"
            className="ghost"
            aria-label={t('close')}
            title={t('close')}
            onClick={onCloseDesktopChat}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
              <path d="M6 6l12 12M18 6 6 18" />
            </svg>
          </button>
        ) : (
          <>
            {onToggleSearch && (
              <button
                id="chatSearchBtn"
                type="button"
                className={`ghost${searchOpen ? ' active' : ''}`}
                aria-label={t('chatSearch')}
                aria-pressed={searchOpen}
                title={t('chatSearch')}
                disabled={!activeBot}
                onClick={onToggleSearch}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round">
                  <circle cx="11" cy="11" r="7" />
                  <path d="m20 20-3.5-3.5" />
                </svg>
              </button>
            )}
            {onOpenStage && (() => {
              const blockedCount = subBotSummary?.blockedCount ?? 0;
              const runningCount = subBotSummary?.runningCount ?? 0;
              const hasBlocked = blockedCount > 0;
              const hasRunning = !hasBlocked && runningCount > 0;
              const liveClass = hasBlocked
                ? ' hd-stage-live is-warn'
                : hasRunning
                  ? ' hd-stage-live is-run'
                  : '';
              const liveAria = hasBlocked
                ? `${stageLabel} · ${t('subBotBlockedCount', { n: blockedCount })}`
                : hasRunning
                  ? `${stageLabel} · ${t('subBotRunningCount', { n: runningCount })}`
                  : stageLabel;
              return (
                <button
                  id="stageBtn"
                  type="button"
                  className={`ghost${hasUnreadLatestStage && !liveClass ? ' has-badge' : ''}${liveClass}`}
                  aria-label={liveAria}
                  title={liveAria}
                  disabled={!activeBot}
                  onClick={onOpenStage}
                >
                  <svg
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="1.9"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  >
                    <rect x="3" y="4" width="18" height="16" rx="3" />
                    <path d="M3 9h18" />
                  </svg>
                  {hasBlocked && (
                    <span className="hd-stage-pill">
                      <span className="task-dot pulse warn" aria-hidden="true" />
                      <span>{t('subBotBlockedCount', { n: blockedCount })}</span>
                    </span>
                  )}
                  {hasRunning && (
                    <span className="hd-stage-pill">
                      <span className="task-dot pulse" aria-hidden="true" />
                      <span>{runningCount}</span>
                    </span>
                  )}
                  <span className="stage-dot" hidden={!hasUnreadLatestStage || Boolean(liveClass)} />
                </button>
              );
            })()}
            <button
              id="deskBtn"
              type="button"
              className={`ghost${deskOpen ? ' active' : ''}`}
              aria-label={t('remoteDesktop')}
              title={t('remoteDesktop')}
              onClick={onToggleDesktop}
            >
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.9"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <rect x="2" y="4" width="20" height="14" rx="2.5" />
                <path d="M8 21h8M12 18v3" />
              </svg>
              <span id="deskDot" className="desk-dot" hidden={takeovers.length === 0} />
            </button>
            <button
              id="detailBtn"
              type="button"
              className={`ghost${detailOpen ? ' active' : ''}`}
              aria-label={t('details')}
              aria-expanded={detailOpen}
              title={t('details')}
              disabled={!activeBot}
              onClick={onOpenDetail}
            >
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.9"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
                <path d="M14 3v5h5M9 13h6M9 17h4" />
              </svg>
            </button>
          </>
        )}
      </div>
    </div>

    {!inDesktopSidebar && activeDeskTarget?.temporary && (
      <div className="to-banner temp-target">
        <span className="to-banner-txt">
          {t('tempDesktopBanner', {
            name: activeDeskTarget.name || activeDeskTarget.target,
          })}
        </span>
        <div className="to-banner-acts">
          <button
            type="button"
            className="btn"
            onClick={() => onOpenDesktopTarget(activeDeskTarget.target, activeBot?.id)}
          >
            {t('openDesktop')}
          </button>
          {onSwitchBackLocal && (
            <button type="button" className="btn" onClick={onSwitchBackLocal}>
              {t('switchBackLocal')}
            </button>
          )}
        </div>
      </div>
    )}

    {firstTakeover && (
      <div id={inDesktopSidebar ? `${uid}-takeoverBanner` : 'takeoverBanner'} className="to-banner">
        <span id={inDesktopSidebar ? `${uid}-takeoverBannerText` : 'takeoverBannerText'} className="to-banner-txt">
          {t('takeoverBanner', {
            bot: firstTakeover.botName || firstTakeover.botId || 'Bot',
            target: firstTakeover.target === 'local' ? t('localHost') : firstTakeover.target,
            reason: firstTakeover.reason,
          })}
        </span>
        <div className="to-banner-acts">
          <button
            type="button"
            id={inDesktopSidebar ? `${uid}-toBannerOpen` : 'toBannerOpen'}
            className="btn"
            onClick={() => onOpenDesktopTarget(firstTakeover.target || 'local', firstTakeover.botId)}
          >
            {t('openDesktop')}
          </button>
          <button
            type="button"
            id={inDesktopSidebar ? `${uid}-toBannerResolve` : 'toBannerResolve'}
            className="btn go"
            onClick={() => onResolveTakeover(firstTakeover)}
          >
            {t('resumeAI')}
          </button>
        </div>
      </div>
    )}
    </>
  );
};
