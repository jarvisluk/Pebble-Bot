import React, { useEffect, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  BotTask,
  ChatMessage,
  DesktopTarget,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  ResolvedLang,
  Ripple,
  SettingsTab,
  TakeoverRequest,
} from '../types';
import { safeHttpsUrl } from '../lib/api';
import { translate } from '../lib/i18n';
import { formatShortTime, plainPreviewText } from '../lib/theme';
import {
  isSubBotRunning,
  subBotAvatarSeed,
  subBotLabel,
  taskStatusTone,
  visibleSubBotsForSidebar,
} from '../lib/tasks';
import type { ViewDir, ViewState } from '../lib/useViewTransition';
import { BotAvatar } from './BotAvatar';
import { isSelfControlDesktopTarget } from './desktop/desktopV2Protocol';
import { StageIcon } from './stage/StageIcon';

interface SidebarProps {
  open: boolean;
  view: 'chat' | 'settings';
  chatViewState: ViewState;
  settingsViewState: ViewState;
  viewDir: ViewDir;
  viewAnim: boolean;
  settingsTab: SettingsTab;
  bots: BotStatus[];
  activeBotId: string | null;
  tasksMap: Record<string, BotTask[]>;
  ripplesMap: Record<string, Ripple[]>;
  taskToolMap: Record<string, string>;
  activeStageTaskId?: string;
  activeStageRippleId?: string;
  lastMessages: Record<string, ChatMessage>;
  unread: Record<string, number>;
  toolUse: Record<string, string>;
  takeovers: TakeoverRequest[];
  approvals: PendingApproval[];
  questions: PendingQuestion[];
  secrets: PendingSecretRequest[];
  filter: string;
  lang: ResolvedLang;
  deskOpen?: boolean;
  desktopTargets?: DesktopTarget[];
  selfHostId?: string;
  clientSameHost?: boolean;
  connecting?: boolean;
  connError?: string;
  onRetryConnect?: () => void;
  compatNotice?: { required: boolean; text: string } | null;
  updateNotice?: { version: string; url: string; text: string } | null;
  filterInputRef: React.RefObject<HTMLInputElement | null>;
  onFilterChange: (v: string) => void;
  onDismissCompatNotice?: () => void;
  onDismissUpdateNotice?: () => void;
  onSelectBot: (id: string) => void;
  onSelectSubBot: (botId: string, task: BotTask) => void;
  onSelectRipple: (botId: string, ripple: Ripple) => void;
  onCloseRipple?: (botId: string, rippleId: string) => void | Promise<void>;
  onOpenCreate: () => void;
  onCollapse: () => void;
  onOpenDesktop: () => void;
  onOpenStandaloneDesktop?: (target: string) => void;
  onOpenStandaloneDesktopGrid?: () => void;
  onToggleSettings: () => void;
  onOpenRoutines: () => void;
  onBackToChat: () => void;
  onSwitchSettingsTab: (tab: SettingsTab) => void;
}

export const Sidebar: React.FC<SidebarProps> = ({
  open,
  view,
  chatViewState,
  settingsViewState,
  viewDir,
  viewAnim,
  settingsTab,
  bots,
  activeBotId,
  tasksMap,
  ripplesMap,
  taskToolMap,
  activeStageTaskId = '',
  activeStageRippleId = '',
  lastMessages,
  unread,
  toolUse,
  takeovers,
  approvals,
  questions,
  secrets,
  filter,
  lang,
  deskOpen = false,
  desktopTargets = [],
  selfHostId = '',
  clientSameHost,
  connecting = false,
  connError = '',
  onRetryConnect,
  compatNotice,
  updateNotice,
  filterInputRef,
  onFilterChange,
  onDismissCompatNotice,
  onDismissUpdateNotice,
  onSelectBot,
  onSelectSubBot,
  onSelectRipple,
  onCloseRipple,
  onOpenCreate,
  onCollapse,
  onOpenDesktop,
  onOpenStandaloneDesktop,
  onOpenStandaloneDesktopGrid,
  onToggleSettings,
  onOpenRoutines,
  onBackToChat,
  onSwitchSettingsTab,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const safeUpdateUrl = safeHttpsUrl(updateNotice?.url);
  const totalRoutineErrors = bots.reduce((sum, b) => sum + (b.routineErrorCount || 0), 0);
  const [collapsedTree, setCollapsedTree] = useState<Record<string, boolean>>({});
  const [closingRipples, setClosingRipples] = useState<Record<string, boolean>>({});
  const [deskMenuOpen, setDeskMenuOpen] = useState(false);
  const deskMenuWrapRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!deskMenuOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      if (!deskMenuWrapRef.current?.contains(e.target as Node)) {
        setDeskMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setDeskMenuOpen(false);
      }
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [deskMenuOpen]);

  const takeoverTargetSet = useMemo(() => {
    const s = new Set<string>();
    for (const item of takeovers) {
      s.add((item.target || '').trim() || 'local');
    }
    return s;
  }, [takeovers]);

  const sortedDesktopTargets = useMemo(() => {
    return [...desktopTargets].sort((a, b) => {
      const aTake = takeoverTargetSet.has(a.id) ? 1 : 0;
      const bTake = takeoverTargetSet.has(b.id) ? 1 : 0;
      if (aTake !== bTake) return bTake - aTake;
      const aSelf = isSelfControlDesktopTarget(a.id, { selfHostId, clientSameHost, targets: desktopTargets }) ? 1 : 0;
      const bSelf = isSelfControlDesktopTarget(b.id, { selfHostId, clientSameHost, targets: desktopTargets }) ? 1 : 0;
      return aSelf - bSelf;
    });
  }, [clientSameHost, desktopTargets, selfHostId, takeoverTargetSet]);
  const q = filter.toLowerCase();
  const filteredBots = bots.filter(
    (b) => !q || `${b.name} ${b.tag || ''} ${b.id} ${b.description || ''}`.toLowerCase().includes(q)
  );

  return (
    <aside id="side" className={`side${open ? ' open' : ''}`}>
      <div className="view-deck">
        <div
          id="sideChat"
          className="side-pane view-pane"
          hidden={chatViewState === 'hidden'}
          aria-hidden={chatViewState !== 'active'}
          data-view-state={chatViewState}
          data-view-dir={viewDir}
          data-view-anim={viewAnim ? '1' : '0'}
        >
        <div className="side-hd">
          <h2>
            Bots<span id="botCount">{bots.length || ''}</span>
          </h2>
          <div className="side-acts">
            <button
              id="openCreate"
              type="button"
              className="ghost"
              aria-label={t('newBot')}
              title={t('newBot')}
              onClick={onOpenCreate}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round">
                <path d="M12 5v14M5 12h14" />
              </svg>
            </button>
            <button
              id="collapseSideBtn"
              type="button"
              className="ghost"
              aria-label={t('collapseSide')}
              title={t('collapseSideTitle')}
              onClick={onCollapse}
            >
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.9"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <rect x="3" y="4" width="18" height="16" rx="4" />
                <path d="M9 4v16" />
              </svg>
            </button>
          </div>
        </div>
        <label className="search">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
            <circle cx="11" cy="11" r="7" />
            <path d="m20 20-3.5-3.5" />
          </svg>
          <input
            ref={filterInputRef}
            id="filter"
            placeholder={t('searchBot')}
            autoComplete="off"
            value={filter}
            onChange={(e) => onFilterChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape' && filter) {
                e.stopPropagation();
                onFilterChange('');
              } else if (e.key === 'Enter' && filteredBots[0]) {
                onSelectBot(filteredBots[0].id);
              }
            }}
          />
        </label>
        <nav id="bots" className="list">
          {(connecting || connError) && (
            <div className={`note compat-note${connError ? ' compat-note-warn' : ''}`} data-testid="connection-banner">
              <div className="compat-note-row">
                <span>
                  {connError
                    ? connError === 'failed'
                      ? t('offline')
                      : connError
                    : t('desktopSetupStarting')}
                </span>
                {connError && onRetryConnect && (
                  <button type="button" className="mp" onClick={onRetryConnect}>
                    {t('retryConnect')}
                  </button>
                )}
              </div>
            </div>
          )}
          {compatNotice && (
            <div className={`note compat-note${compatNotice.required ? ' compat-note-warn' : ''}`}>
              <div className="compat-note-row">
                <span>{compatNotice.text}</span>
                {!compatNotice.required && onDismissCompatNotice && (
                  <button type="button" className="mp" onClick={onDismissCompatNotice}>
                    {t('dismiss')}
                  </button>
                )}
              </div>
            </div>
          )}
          {updateNotice && (
            <div className="note compat-note">
              <div className="compat-note-row">
                <span>{updateNotice.text}</span>
                <div className="row-inline-sm">
                  {safeUpdateUrl && (
                    <a
                      className="mp go"
                      href={safeUpdateUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      {t('updateBannerView')}
                    </a>
                  )}
                  {onDismissUpdateNotice && (
                    <button type="button" className="mp" onClick={onDismissUpdateNotice}>
                      {t('dismiss')}
                    </button>
                  )}
                </div>
              </div>
            </div>
          )}
          {totalRoutineErrors > 0 && (
            <div className="note compat-note compat-note-warn" data-testid="routine-errors-banner">
              <div className="compat-note-row">
                <span>{t('rtBannerErrors', { n: totalRoutineErrors })}</span>
                <button type="button" className="mp" onClick={onOpenRoutines}>
                  {t('updateBannerView')}
                </button>
              </div>
            </div>
          )}
          {filteredBots.length === 0 ? (
            q || (!connecting && !connError) ? (
              <div className="none">{q ? t('noMatchedBots') : t('noBotsYetSide')}</div>
            ) : null
          ) : (
            filteredBots.map((b) => {
              const count = unread[b.id] || 0;
              const unreadDot = count > 0 ? <i className="unread-dot" role="img" aria-label={t('unreadMessages')} /> : null;
              const m = lastMessages[b.id];
              const tool = toolUse[b.id] || b.liveTurn?.lastTool || '';
              const hasTakeover = takeovers.some((item) => item.botId === b.id);
              const hasApproval = approvals.some((item) => item.botId === b.id);
              const hasSecret = secrets.some((item) => item.botId === b.id);
              const hasQuestion = questions.some((item) => item.botId === b.id);
              let previewNode: React.ReactNode;
              if (hasTakeover) {
                previewNode = (
                  <div className="pv run">
                    <span>{t('takeoverWaitingBadge')}</span>
                    {unreadDot}
                  </div>
                );
              } else if (hasSecret) {
                previewNode = (
                  <div className="pv run">
                    <span>{t('secretWaitingBadge')}</span>
                    {unreadDot}
                  </div>
                );
              } else if (hasApproval) {
                previewNode = (
                  <div className="pv run">
                    <span>{t('approvalWaitingBadge')}</span>
                    {unreadDot}
                  </div>
                );
              } else if (hasQuestion) {
                previewNode = (
                  <div className="pv run">
                    <span>{t('questionWaitingBadge')}</span>
                    {unreadDot}
                  </div>
                );
              } else if (b.compacting || b.busy) {
                previewNode = (
                  <div className="pv run">
                    <span>
                      {b.compacting
                        ? t('compactingContext')
                        : tool
                          ? t('callingTool', { tool })
                          : t('processing')}
                    </span>
                    {unreadDot}
                  </div>
                );
              } else if ((b.routineErrorCount || 0) > 0) {
                previewNode = (
                  <div className="pv err">
                    <span>{t('rtBannerErrors', { n: b.routineErrorCount || 0 })}</span>
                    {unreadDot}
                  </div>
                );
              } else if (!m) {
                previewNode = (
                  <div className="pv empty">
                    <span>{b.description || t('noMessages')}</span>
                    {unreadDot}
                  </div>
                );
              } else {
                const who =
                  m.role === 'user'
                    ? t('youPrefix')
                    : m.role === 'bot_out'
                      ? `→ ${(m.to || '').replace(/^bot:/, '')}: `
                      : '';
                const att = m.media && m.media.length > 0 ? m.media[0] : null;
                const attPreview = att
                  ? att.kind === 'file' || (att.kind !== 'image' && att.mimeType && !att.mimeType.startsWith('image/'))
                    ? `[${t('fileAltFallback')}] ${att.name || ''}`.trim()
                    : `[${t('imageAltFallback')}]`
                  : '';
                const cardPreview =
                  m.role === 'card' && m.card
                    ? `${t('cardPreviewPrefix')}${m.card.title}`.trim()
                    : '';
                const stagePreview =
                  m.role === 'stage' && m.stage
                    ? m.stage.title ||
                      m.stage.path ||
                      (m.stage.kind === 'desktop'
                        ? t('stageDesktopTab')
                        : m.stage.kind === 'files'
                          ? t('stageFilesTab')
                          : m.stage.kind)
                    : '';
                const basePreview = cardPreview || stagePreview || plainPreviewText(m.text, lang) || attPreview;
                const previewTxt =
                  m.role === 'agent_reply'
                    ? basePreview
                      ? t('agentReplyPreview', { text: basePreview })
                      : t('agentReplyLabel')
                    : basePreview;
                previewNode = (
                  <div className="pv">
                    <span>
                      {who}
                      {previewTxt}
                    </span>
                    {unreadDot}
                  </div>
                );
              }

              const botTasks = tasksMap[b.id] || [];
              const botRipples = ripplesMap[b.id] || [];
              const tree = visibleSubBotsForSidebar(botTasks, botRipples);
              const totalSubCount =
                tree.standalone.length +
                tree.activeRipples.reduce((sum, rp) => {
                  if (tree.idleRippleIds.has(rp.id)) return sum + 1;
                  return sum + (tree.tasksByRipple[rp.id]?.length || rp.members?.length || 1);
                }, 0);
              const hasTree = tree.activeRipples.length > 0 || tree.standalone.length > 0;
              const isExpanded = hasTree && !collapsedTree[b.id];
              const parentSelected =
                b.id === activeBotId && !activeStageTaskId && !activeStageRippleId;

              const renderSubBotRow = (tk: BotTask) => {
                const running = isSubBotRunning(tk.status);
                const tone = taskStatusTone(tk.status);
                const sKey = `taskStatus_${tk.status}`;
                const sLbl = translate(lang, sKey) === sKey ? tk.status : t(sKey);
                const liveTool = taskToolMap[tk.id] || '';
                const subSelected = activeStageTaskId === tk.id;
                const statusLine = liveTool && running ? t('taskRunningTool', { tool: liveTool }) : sLbl;
                return (
                  <button
                    key={tk.id}
                    type="button"
                    className={`sub-item${subSelected ? ' on' : ''}`}
                    title={tk.title || subBotLabel(tk)}
                    onClick={() => onSelectSubBot(b.id, tk)}
                  >
                    <BotAvatar id={subBotAvatarSeed(tk)} bots={bots} busy={running} subBot parentBotId={b.id} />
                    <div className="sub-txt">
                      <div className="sub-nm">
                        <span>{subBotLabel(tk)}</span>
                        {tk.role && <em className="sub-role">{tk.role}</em>}
                      </div>
                      <div className={`sub-pv ${tone}`}>
                        <span className="sub-dot" />
                        <span>{statusLine}</span>
                      </div>
                    </div>
                  </button>
                );
              };

              return (
                <div key={b.id} className="bot-tree-group">
                  <div className={`item-wrap${parentSelected ? ' on' : ''}${hasTree ? ' has-tree' : ''}`}>
                    <button
                      type="button"
                      className={`item${parentSelected ? ' on' : ''}`}
                      data-bot={b.id}
                      title={b.description || b.name}
                      onClick={() => onSelectBot(b.id)}
                    >
                      <BotAvatar id={b.id} bots={bots} busy={Boolean(b.busy || b.compacting)} />
                      <div className="txt">
                        <div className="nm">
                          <div className="nm-main">
                            <span className="nm-text">{b.name}</span>
                            {b.tag ? <span className="bot-tag">{b.tag}</span> : null}
                          </div>
                          <time>{formatShortTime(m?.createdAt, lang)}</time>
                        </div>
                        {previewNode}
                      </div>
                    </button>
                    {hasTree && (
                      <button
                        type="button"
                        className={`tree-toggle${isExpanded ? ' open' : ''}`}
                        aria-expanded={isExpanded}
                        aria-label={isExpanded ? t('subBotCollapse') : t('subBotExpand')}
                        title={isExpanded ? t('subBotCollapse') : t('subBotExpand')}
                        onClick={(e) => {
                          e.stopPropagation();
                          setCollapsedTree((prev) => ({ ...prev, [b.id]: !prev[b.id] }));
                        }}
                      >
                        {totalSubCount > 0 && <span className="tree-cnt">{totalSubCount}</span>}
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
                          <path d="m9 18 6-6-6-6" />
                        </svg>
                      </button>
                    )}
                  </div>

                  {isExpanded && (
                    <div className="side-tree" role="group" aria-label={b.name}>
                      {tree.activeRipples.map((rp) => {
                        const members =
                          tree.tasksByRipple[rp.id] && tree.tasksByRipple[rp.id].length > 0
                            ? tree.tasksByRipple[rp.id]
                            : rp.members || [];
                        const rpSelected = activeStageRippleId === rp.id;
                        const isIdle = tree.idleRippleIds.has(rp.id);
                        if (isIdle) {
                          const isClosing = Boolean(closingRipples[rp.id]);
                          return (
                            <div key={rp.id} className={`sub-ripple-idle-row${rpSelected ? ' on' : ''}`}>
                              <button
                                type="button"
                                className="sub-item is-ripple is-idle"
                                title={rp.title || rp.id}
                                onClick={() => onSelectRipple(b.id, rp)}
                              >
                                <span className="sub-ripple-ico">
                                  <StageIcon kind="ripple" />
                                </span>
                                <div className="sub-txt">
                                  <div className="sub-nm">
                                    <span>{rp.title || rp.id}</span>
                                  </div>
                                  <div className="sub-pv">
                                    <span>{t('subBotIdleBadge')}</span>
                                    {members.length > 0 && (
                                      <span>· {t('subBotIdleMembersHint', { n: members.length })}</span>
                                    )}
                                  </div>
                                </div>
                              </button>
                              {onCloseRipple && (
                                <button
                                  type="button"
                                  className="sub-ripple-end-btn"
                                  disabled={isClosing}
                                  onClick={async () => {
                                    if (isClosing) return;
                                    setClosingRipples((prev) => ({ ...prev, [rp.id]: true }));
                                    try {
                                      await onCloseRipple(b.id, rp.id);
                                    } finally {
                                      setClosingRipples((prev) => {
                                        const next = { ...prev };
                                        delete next[rp.id];
                                        return next;
                                      });
                                    }
                                  }}
                                >
                                  {t('subBotEndAction')}
                                </button>
                              )}
                            </div>
                          );
                        }
                        return (
                          <React.Fragment key={rp.id}>
                            <button
                              type="button"
                              className={`sub-item is-ripple${rpSelected ? ' on' : ''}`}
                              title={rp.title || rp.id}
                              onClick={() => onSelectRipple(b.id, rp)}
                            >
                              <span className="sub-ripple-ico">
                                <StageIcon kind="ripple" />
                              </span>
                              <div className="sub-txt">
                                <div className="sub-nm">
                                  <span>{rp.title || rp.id}</span>
                                  <span className="sub-ripple-cnt">
                                    {rp.activeCount || 0}/{members.length}
                                  </span>
                                </div>
                              </div>
                            </button>
                            {members.map(renderSubBotRow)}
                          </React.Fragment>
                        );
                      })}
                      {tree.standalone.map(renderSubBotRow)}
                    </div>
                  )}
                </div>
              );
            })
          )}
        </nav>
      </div>

      <div
        id="sideSettings"
        className="side-pane view-pane"
        hidden={settingsViewState === 'hidden'}
        aria-hidden={settingsViewState !== 'active'}
        data-view-state={settingsViewState}
        data-view-dir={viewDir}
        data-view-anim={viewAnim ? '1' : '0'}
      >
        <div className="side-hd">
          <h2>{t('settings')}</h2>
        </div>
        <button type="button" id="settingsBack" className="snav-item snav-back" onClick={onBackToChat}>
          <svg
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeLinejoin="round"
          >
            <path d="M15 18l-6-6 6-6" />
          </svg>
          <span>{t('backToChat')}</span>
        </button>
        <nav id="settingsTabs" className="list" role="tablist" aria-label={t('settingsTabs')}>
          <div className="snav-group">{t('settingsGroupApp')}</div>
          <button
            type="button"
            className={`snav-item${settingsTab === 'general' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'general'}
            data-stab="general"
            onClick={() => onSwitchSettingsTab('general')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <path d="M4 7h16M4 17h16M9 5v4M15 15v4" />
            </svg>
            <span>{t('tabGeneral')}</span>
          </button>
          <div className="snav-group">{t('settingsGroupAgent')}</div>
          <button
            type="button"
            className={`snav-item${settingsTab === 'models' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'models'}
            data-stab="models"
            onClick={() => onSwitchSettingsTab('models')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <path d="M12 2 2 7l10 5 10-5-10-5z" />
              <path d="m2 12 10 5 10-5" />
              <path d="m2 17 10 5 10-5" />
            </svg>
            <span>{t('tabModels')}</span>
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'context' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'context'}
            data-stab="context"
            onClick={() => onSwitchSettingsTab('context')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <path d="M3 12a9 9 0 0 1 15-6.7L21 8" />
              <path d="M21 3v5h-5" />
              <path d="M21 12a9 9 0 0 1-15 6.7L3 16" />
              <path d="M8 16H3v5" />
            </svg>
            <span>{t('tabContext')}</span>
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'memory' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'memory'}
            data-stab="memory"
            onClick={() => onSwitchSettingsTab('memory')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H19a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H6.5a1 1 0 0 1 0-5H20" />
            </svg>
            <span>{t('tabMemory')}</span>
          </button>
          <div className="snav-group">{t('settingsGroupWorkspace')}</div>
          <button
            type="button"
            className={`snav-item${settingsTab === 'projects' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'projects'}
            data-stab="projects"
            onClick={() => onSwitchSettingsTab('projects')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <circle cx="6" cy="6" r="2.5" />
              <circle cx="6" cy="18" r="2.5" />
              <circle cx="18" cy="8" r="2.5" />
              <path d="M6 8.5v7" />
              <path d="M18 10.5c0 4-3 5.5-9.5 5.5" />
            </svg>
            <span>{t('tabProjects')}</span>
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'routines' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'routines'}
            data-stab="routines"
            onClick={() => onSwitchSettingsTab('routines')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <circle cx="12" cy="12" r="9" />
              <path d="M12 7v5l3 2" />
            </svg>
            <span>{t('tabRoutines')}</span>
            {totalRoutineErrors > 0 && <span className="mp bad snav-badge">{totalRoutineErrors}</span>}
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'desktop' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'desktop'}
            data-stab="desktop"
            onClick={() => onSwitchSettingsTab('desktop')}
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
            <span>{t('tabDesktop')}</span>
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'remote' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'remote'}
            data-stab="remote"
            onClick={() => onSwitchSettingsTab('remote')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <circle cx="12" cy="12" r="9" />
              <path d="M3.6 9h16.8M3.6 15h16.8" />
              <path d="M12 3a14.5 14.5 0 0 0 0 18 14.5 14.5 0 0 0 0-18z" />
            </svg>
            <span>{t('tabRemote')}</span>
          </button>
        </nav>
      </div>
      </div>

      <div className="side-ft">
        <div className="side-ft-wrap" ref={deskMenuWrapRef}>
          <button
            type="button"
            id="openDesktopBtn"
            className={`side-ft-btn primary${deskOpen || deskMenuOpen ? ' active' : ''}`}
            aria-label={t('remoteDesktop')}
            title={t('remoteDesktopTitle')}
            aria-haspopup={sortedDesktopTargets.length > 1 ? 'menu' : undefined}
            aria-expanded={sortedDesktopTargets.length > 1 ? deskMenuOpen : undefined}
            disabled={connecting || Boolean(connError)}
            onClick={() => {
              if (sortedDesktopTargets.length > 1 && onOpenStandaloneDesktop && onOpenStandaloneDesktopGrid) {
                setDeskMenuOpen((v) => !v);
              } else {
                onOpenDesktop();
              }
            }}
          >
            <span className="side-ft-ico">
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
              <span className="desk-dot" hidden={takeovers.length === 0} />
            </span>
            <span className="side-ft-lbl">{t('remoteDesktop')}</span>
          </button>
          {deskMenuOpen && sortedDesktopTargets.length > 1 && (
            <div className="side-ft-menu" role="menu" aria-label={t('remoteDesktop')}>
              {sortedDesktopTargets.map((tr) => {
                const rawName = (tr.name || '').trim();
                const baseLabel =
                  rawName && rawName !== 'This Device'
                    ? rawName
                    : tr.id === 'local'
                      ? t('localDesktopName')
                      : tr.id;
                const isSelf = isSelfControlDesktopTarget(tr.id, {
                  selfHostId,
                  clientSameHost,
                  targets: desktopTargets,
                });
                const label = isSelf ? `${baseLabel} (${t('deskSelfControlTag')})` : baseLabel;
                const hasTakeover = takeoverTargetSet.has(tr.id);
                return (
                  <button
                    key={tr.id}
                    type="button"
                    role="menuitem"
                    className="side-ft-menu-item"
                    onClick={() => {
                      setDeskMenuOpen(false);
                      onOpenStandaloneDesktop?.(tr.id);
                    }}
                  >
                    <span className="side-ft-ico">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                        <rect x="2" y="4" width="20" height="14" rx="2.5" />
                        <path d="M8 21h8M12 18v3" />
                      </svg>
                      {hasTakeover && <span className="desk-dot" />}
                    </span>
                    <span className="side-ft-lbl">{label}</span>
                  </button>
                );
              })}
              <div className="side-ft-menu-sep" role="separator" />
              <button
                type="button"
                role="menuitem"
                className="side-ft-menu-item"
                onClick={() => {
                  setDeskMenuOpen(false);
                  onOpenStandaloneDesktopGrid?.();
                }}
              >
                <span className="side-ft-ico">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                    <rect x="3" y="3" width="7.5" height="7.5" rx="1.8" />
                    <rect x="13.5" y="3" width="7.5" height="7.5" rx="1.8" />
                    <rect x="3" y="13.5" width="7.5" height="7.5" rx="1.8" />
                    <rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.8" />
                  </svg>
                </span>
                <span className="side-ft-lbl">{t('stageAllScreens')}</span>
              </button>
            </div>
          )}
        </div>
        <button
          type="button"
          id="settingsBtn"
          className={`side-ft-btn${view === 'settings' ? ' active' : ''}`}
          aria-label={t('settings')}
          title={t('settingsTitle')}
          onClick={onToggleSettings}
        >
          <span className="side-ft-ico">
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <circle cx="12" cy="12" r="3" />
              <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
            </svg>
          </span>
          <span className="side-ft-lbl">{t('settings')}</span>
        </button>
      </div>
    </aside>
  );
};
