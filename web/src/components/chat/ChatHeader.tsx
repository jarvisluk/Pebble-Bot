import React, { Suspense, lazy, useId, useState, useSyncExternalStore } from 'react'; import type { ActiveDesktopTarget, BotStatus, BotTask, DesktopTarget, NodeInfo, ResolvedLang, ResolvedUIMode, TakeoverRequest } from '../../types'; import { ensureI18nNamespaces, translate } from '../../lib/i18n'; import { pebbleMoodFor, type PebbleMood } from '../../lib/pebbleAvatar'; import { buildChatTakeoverBannerModel, resolveTakeoverDeviceName, resolveTakeoverTarget, selectChatBannerTakeover, type SubBotHeaderSummary } from '../../lib/tasks'; import { BotAvatar } from '../BotAvatar'; const StageBotSwitcher = lazy(() => Promise.all([import('../stage/StageBotSwitcher'), ensureI18nNamespaces(['desktop'])]).then(([m]) => ({ default: m.StageBotSwitcher })));
const NARROW_TAKEOVER_QUERY = '(max-width: 820px)';
function subscribeNarrowViewport(cb: () => void): () => void {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return () => {};
  const mq = window.matchMedia(NARROW_TAKEOVER_QUERY);
  mq.addEventListener('change', cb);
  return () => mq.removeEventListener('change', cb);
}
function getNarrowViewportSnapshot(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return window.matchMedia(NARROW_TAKEOVER_QUERY).matches;
}
interface ChatHeaderProps { inDesktopSidebar: boolean; bots: BotStatus[]; activeBot?: BotStatus; tasks?: BotTask[]; takeovers: TakeoverRequest[]; desktopTargets?: DesktopTarget[]; nodes?: NodeInfo[]; selfDeviceName?: string; activeDeskTarget?: ActiveDesktopTarget; deskOpen: boolean; hasUnreadLatestStage?: boolean; subBotSummary?: SubBotHeaderSummary; lang: ResolvedLang; resolvedUiMode?: ResolvedUIMode; onOpenMenu: () => void; onToggleDesktop: () => void; onOpenStage?: () => void; onOpenDesktopTarget: (target: string, botId?: string) => void; onSwitchBackLocal?: () => void; onResolveTakeover: (to: TakeoverRequest, opts?: { cancelled?: boolean }) => void; detailOpen?: boolean; onOpenDetail: () => void; onOpenBotInfo?: () => void; onSelectBot?: (id: string) => void; onCloseDesktopChat?: () => void; onBackFromDesktop?: () => void; searchOpen?: boolean; onToggleSearch?: () => void; }
const ChatHeaderInner: React.FC<ChatHeaderProps> = ({ inDesktopSidebar, bots, activeBot, tasks, takeovers, desktopTargets, nodes, selfDeviceName, activeDeskTarget, deskOpen, hasUnreadLatestStage = false, subBotSummary, lang, onOpenMenu, onToggleDesktop, onOpenStage, onOpenDesktopTarget, onSwitchBackLocal, onResolveTakeover, detailOpen = false, onOpenDetail, onOpenBotInfo, onSelectBot, onCloseDesktopChat, onBackFromDesktop, searchOpen = false, onToggleSearch }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const uid = useId(); const [expandedTakeoverId, setExpandedTakeoverId] = useState<string | null>(null); const narrowViewport = useSyncExternalStore(subscribeNarrowViewport, getNarrowViewportSnapshot, () => false); const compactTakeover = inDesktopSidebar || narrowViewport; const firstTakeover = selectChatBannerTakeover(takeovers, activeBot?.id); const firstTakeoverTask = firstTakeover?.taskId ? tasks?.find((tk) => tk.id === firstTakeover.taskId) : undefined; const firstTakeoverTarget = firstTakeover ? resolveTakeoverTarget(firstTakeover, firstTakeoverTask) : 'local'; const firstTakeoverDevice = firstTakeover ? resolveTakeoverDeviceName(firstTakeover, firstTakeoverTask, desktopTargets, nodes, selfDeviceName) : ''; const firstTakeoverExpanded = Boolean(firstTakeover && expandedTakeoverId === firstTakeover.id); const takeoverModel = firstTakeover ? buildChatTakeoverBannerModel({ titleBase: t('takeoverTitle'), deviceName: firstTakeoverDevice, botName: firstTakeover.botName, takeoverBotId: firstTakeover.botId, activeBotId: activeBot?.id, reason: firstTakeover.reason, compact: compactTakeover, expanded: firstTakeoverExpanded }) : null; const latestTitle = activeBot?.latestStage?.title || activeBot?.latestStage?.path || ''; const stageLabel = latestTitle ? t('stageLatestTab', { title: latestTitle }) : t('stageOpenWorkspace');
  const hdSubBusy = (subBotSummary?.runningCount ?? 0) + (subBotSummary?.blockedCount ?? 0);
  const hdSubWait = (subBotSummary?.blockedCount ?? 0) > 0;
  const hdBusy = Boolean(activeBot?.busy || activeBot?.compacting);
  const hdMood: PebbleMood = hdSubWait ? 'wait' : activeBot?.compacting ? 'think' : activeBot?.busy ? pebbleMoodFor(activeBot.liveTurn?.lastTool, '', false) : '';
  const toggleTakeoverExpanded = () => {
    if (!firstTakeover) return;
    setExpandedTakeoverId((cur) => (cur === firstTakeover.id ? null : firstTakeover.id));
  };
  const renderTakeoverActions = (includeCancel: boolean, extraClass?: string) => (
    <div className={`to-banner-acts${extraClass ? ` ${extraClass}` : ''}`}>
      {includeCancel && (
        <button type="button" id={inDesktopSidebar ? `${uid}-toBannerCancel` : 'toBannerCancel'} className="btn ghost" onClick={() => { if (!firstTakeover) return; setExpandedTakeoverId(null); onResolveTakeover(firstTakeover, { cancelled: true }); }}>{t('cancel')}</button>
      )}
      <button type="button" id={inDesktopSidebar ? `${uid}-toBannerResolve` : 'toBannerResolve'} className="btn" onClick={() => { if (!firstTakeover) return; onResolveTakeover(firstTakeover); }}>{t('resumeShort')}</button>
      <button type="button" id={inDesktopSidebar ? `${uid}-toBannerOpen` : 'toBannerOpen'} className="btn takeover-primary" onClick={() => { if (!firstTakeover) return; onOpenDesktopTarget(firstTakeoverTarget, firstTakeover.botId); }}>{t('subBotHandleAction')}</button>
    </div>
  );
  return (
    <>
    <div className="chat-hd">
      {!inDesktopSidebar && (<button id="menuBtn" type="button" className="ghost menu" aria-label={t('expandSide')} title={t('expandSideTitle')} onClick={onOpenMenu}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round"><path d="M4 7h16M4 12h16M4 17h10" /></svg></button>)}
      {inDesktopSidebar && (<div className="stage-side-nav">{onBackFromDesktop && (<button type="button" className="stage-icon-btn" title={t('backToChat')} aria-label={t('backToChat')} onClick={onBackFromDesktop}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M15 18l-6-6 6-6" /></svg></button>)} {onCloseDesktopChat && (<button type="button" className="stage-icon-btn stage-chat-btn on" title={t('deskChatSidebarTitle')} aria-label={t('deskChatSidebarTitle')} onClick={onCloseDesktopChat}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round"><rect x="3" y="4" width="18" height="16" rx="4" /><path d="M9 4v16" /></svg></button>)}</div>)}
      {inDesktopSidebar && bots.length > 0 && onSelectBot ? (<div className="who"><Suspense fallback={null}><StageBotSwitcher bots={bots} activeBotId={activeBot?.id || ''} lang={lang} onSelectBot={onSelectBot} variant="sidebar" buttonId="deskChatBotSel" /></Suspense></div>) : !inDesktopSidebar && activeBot && onOpenBotInfo ? (<button type="button" id="hdBotBtn" className="hd-bot-trigger" onClick={onOpenBotInfo} title={t('botFullInfo')} aria-label={`${activeBot.name} · ${t('botFullInfo')}`}><span id="hdAv"><BotAvatar id={activeBot.id} bots={bots} busy={hdBusy} mood={hdMood} subBotBusyCount={hdSubBusy} subBotWaiting={hdSubWait} /></span><span className="who"><h1 id="hdName">{activeBot.name}</h1>{activeBot.tag ? <span className="bot-tag">{activeBot.tag}</span> : null}</span><svg className="hd-bot-chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="m9 18 6-6-6-6" /></svg></button>) : (<><div id={inDesktopSidebar ? undefined : 'hdAv'}>{activeBot ? <BotAvatar id={activeBot.id} bots={bots} busy={hdBusy} mood={hdMood} subBotBusyCount={hdSubBusy} subBotWaiting={hdSubWait} /> : null}</div><div className="who"><h1 id={inDesktopSidebar ? undefined : 'hdName'}>{activeBot ? activeBot.name : 'Pebble'}</h1>{activeBot?.tag ? <span className="bot-tag">{activeBot.tag}</span> : null}</div></>)}
      <div className="hd-acts">
        {inDesktopSidebar ? (<button id="deskChatCloseBtn" type="button" className="ghost stage-drawer-close" aria-label={t('close')} title={t('close')} onClick={onCloseDesktopChat}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round"><path d="M6 6l12 12M18 6 6 18" /></svg></button>) : (
          <>
            {onToggleSearch && (<button id="chatSearchBtn" type="button" className={`ghost${searchOpen ? ' active' : ''}`} aria-label={t('chatSearch')} aria-pressed={searchOpen} title={t('chatSearch')} disabled={!activeBot} onClick={onToggleSearch}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg></button>)}
            {onOpenStage && (() => {
              const blockedCount = subBotSummary?.blockedCount ?? 0; const runningCount = subBotSummary?.runningCount ?? 0; const hasBlocked = blockedCount > 0; const hasRunning = !hasBlocked && runningCount > 0; const liveClass = hasBlocked ? ' hd-stage-live is-warn' : hasRunning ? ' hd-stage-live is-run' : ''; const liveAria = hasBlocked ? `${stageLabel} · ${t('subBotBlockedCount', { n: blockedCount })}` : hasRunning ? `${stageLabel} · ${t('subBotRunningCount', { n: runningCount })}` : stageLabel;
              return (<button id="stageBtn" type="button" className={`ghost${hasUnreadLatestStage && !liveClass ? ' has-badge' : ''}${liveClass}`} aria-label={liveAria} title={liveAria} disabled={!activeBot} onClick={onOpenStage}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round"><rect x="3" y="4" width="18" height="16" rx="3" /><path d="M3 9h18" /></svg>{hasBlocked && (<span className="hd-stage-pill"><span className="task-dot pulse warn" aria-hidden="true" /><span>{t('subBotBlockedCount', { n: blockedCount })}</span></span>)} {hasRunning && (<span className="hd-stage-pill"><span className="task-dot pulse" aria-hidden="true" /><span>{runningCount}</span></span>)}<span className="stage-dot" hidden={!hasUnreadLatestStage || Boolean(liveClass)} /></button>);
            })()}
            <button id="deskBtn" type="button" className={`ghost${deskOpen ? ' active' : ''}`} aria-label={t('remoteDesktop')} title={t('remoteDesktopTitle')} onClick={onToggleDesktop}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round"><rect x="2" y="4" width="20" height="14" rx="2.5" /><path d="M8 21h8M12 18v3" /></svg><span id="deskDot" className="desk-dot" hidden={takeovers.length === 0} /></button>
            <button id="detailBtn" type="button" className={`ghost${detailOpen ? ' active' : ''}`} aria-label={t('botSidebar')} aria-expanded={detailOpen} title={t('botSidebar')} disabled={!activeBot} onClick={onOpenDetail}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round"><rect x="3" y="4" width="18" height="16" rx="3" /><path d="M15 4v16" /></svg></button>
          </>
        )}
      </div>
    </div>

    {!inDesktopSidebar && activeDeskTarget?.temporary && (<div className="to-banner temp-target"><span className="to-banner-txt">{t('tempDesktopBanner', { name: activeDeskTarget.name || activeDeskTarget.target })}</span><div className="to-banner-acts"><button type="button" className="btn" onClick={() => onOpenDesktopTarget(activeDeskTarget.target, activeBot?.id)}>{t('openDesktop')}</button>{onSwitchBackLocal && (<button type="button" className="btn" onClick={onSwitchBackLocal}>{t('switchBackLocal')}</button>)}</div></div>)}

    {firstTakeover && takeoverModel && (
      <div id={inDesktopSidebar ? `${uid}-takeoverBanner` : 'takeoverBanner'} className={`to-banner is-takeover${takeoverModel.showExpandedDetails ? ' expanded' : ''}${compactTakeover ? ' is-compact' : ''}`}>
        <div className="to-banner-row">
          {takeoverModel.canExpand ? (
            <button
              type="button"
              className="to-banner-trigger"
              aria-expanded={takeoverModel.showExpandedDetails}
              aria-label={`${takeoverModel.wideTitle} · ${t(takeoverModel.showExpandedDetails ? 'collapse' : 'expand')}`}
              title={takeoverModel.wideTitle}
              onClick={toggleTakeoverExpanded}
            >
              <svg className="to-banner-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M18 11V6a2 2 0 0 0-4 0v4" /><path d="M14 10V4a2 2 0 0 0-4 0v6" /><path d="M10 10.5V6a2 2 0 0 0-4 0v8" /><path d="M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.9-5.7-2.8L3.4 14a2 2 0 0 1 3.1-2.5L6 12" /></svg>
              <span className={`to-banner-title${takeoverModel.showExpandedDetails ? ' is-expanded' : ''}`}>{takeoverModel.headerTitle}</span>
              <svg className={`to-banner-chev${takeoverModel.showExpandedDetails ? ' is-open' : ''}`} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6" /></svg>
            </button>
          ) : (
            <div className="to-banner-head">
              <svg className="to-banner-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M18 11V6a2 2 0 0 0-4 0v4" /><path d="M14 10V4a2 2 0 0 0-4 0v6" /><path d="M10 10.5V6a2 2 0 0 0-4 0v8" /><path d="M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.9-5.7-2.8L3.4 14a2 2 0 0 1 3.1-2.5L6 12" /></svg>
              <span className="to-banner-title">{takeoverModel.headerTitle}</span>
            </div>
          )}
          {takeoverModel.showHeaderActions && renderTakeoverActions(takeoverModel.showHeaderCancel)}
        </div>
        {takeoverModel.showExpandedDetails && (
          <>
            {(takeoverModel.showExpandedDeviceInfo || takeoverModel.showReason) && (
              <div className="to-banner-detail">
                {takeoverModel.showExpandedDeviceInfo && (
                  <div className="to-banner-device">{takeoverModel.deviceInfo}</div>
                )}
                {takeoverModel.showReason && (
                  <div id={inDesktopSidebar ? `${uid}-takeoverBannerText` : 'takeoverBannerText'} className="to-banner-reason">
                    {takeoverModel.reason}
                  </div>
                )}
              </div>
            )}
            {takeoverModel.showExpandedActions && renderTakeoverActions(true, 'to-banner-acts-expanded')}
          </>
        )}
      </div>
    )}
    </>
  );
};
export const ChatHeader = React.memo(ChatHeaderInner);
