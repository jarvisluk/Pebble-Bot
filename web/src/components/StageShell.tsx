import React, { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  ActiveDesktopTarget,
  BotStatus,
  BotTask,
  BotTaskEvent,
  ChatMessage,
  ConfirmOptions,
  HarnessInfo,
  NodeInfo,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  PermissionMode,
  ResolvedLang,
  Ripple,
  ScreenState,
  SecretRespondPayload,
  SettingsData,
  StageRef,
  StageTab,
  TakeoverRequest,
  TerminalSession,
  TerminalTarget,
} from '../types';
import { DEFAULT_CONTEXT_WINDOW_TOKENS } from '../lib/contextStats';
import type { DesktopFullscreenMode } from '../lib/desktopFullscreen';
import type { HashRouteScrollRequest } from '../lib/hashRoute';
import type { LiveTurnState } from '../lib/liveTurn';
import { translate } from '../lib/i18n';
import { shallowPropsEqual } from '../lib/reactMemo';
import {
  type BotStageState,
  createBrowserTab,
  createDesktopGridTab,
  createDesktopTab,
  createFileTab,
  createFilesTab,
  createNewTab,
  createRippleTab,
  createTaskTab,
  ensureNonEmptyStageState,
  parseBrowserTabPortAndPath,
} from '../lib/stageTabs';
import { botColor, contrastText } from '../lib/theme';
import { api, listTerminalTargets } from '../lib/api';
import { ChatView } from './ChatView';
import type { BotRuntimePatch } from './chat/ChatSettingsPopover';
import type { GridLayoutMode } from './desktop/DesktopGridPane';
import { WorkspaceFilesPane } from './WorkspaceFilesPane';
import { StageExtensionPane } from './stage/StageExtensionPane';
import { StageFilePreviewPane } from './stage/StageFilePreviewPane';
import { StageNewTabPane } from './stage/StageNewTabPane';
import { StageRipplePane } from './stage/StageRipplePane';
import { StageTabBar } from './stage/StageTabBar';
import { StageTaskPane } from './stage/StageTaskPane';

const DesktopStage = lazy(() =>
  import('./DesktopStage').then((m) => ({ default: m.DesktopStage })),
);
const DesktopGridPane = lazy(() =>
  import('./desktop/DesktopGridPane').then((m) => ({ default: m.DesktopGridPane })),
);
const StageTerminalPane = lazy(() =>
  import('./stage/StageTerminalPane').then((m) => ({ default: m.StageTerminalPane })),
);
const StageBrowserPane = lazy(() =>
  import('./stage/StageBrowserPane').then((m) => ({ default: m.StageBrowserPane })),
);

interface StageShellProps {
  authenticated?: boolean;
  deskOpen: boolean;
  deskChatOpen: boolean;
  botStageState?: BotStageState;
  canUseFiles: boolean;
  canUseTerminal?: boolean;
  terminalsMap?: Record<string, TerminalSession>;
  bots: BotStatus[];
  activeBot?: BotStatus;
  activeBotId: string | null;
  msgsMap: Record<string, ChatMessage[]>;
  messageSyncSeqMap?: Record<string, number>;
  loadingMessagesMap?: Record<string, boolean>;
  tasksMap: Record<string, BotTask[]>;
  ripplesMap: Record<string, Ripple[]>;
  taskToolMap: Record<string, string>;
  taskChunksMap: Record<string, string>;
  taskEventSeqMap: Record<string, number>;
  taskLiveEventsMap?: Record<string, BotTaskEvent[]>;
  rippleEventSeqMap: Record<string, number>;
  nodes: NodeInfo[];
  seenIds: Set<string>;
  toolMap: Record<string, string>;
  liveTurnMap?: Record<string, LiveTurnState>;
  takeovers: TakeoverRequest[];
  approvals: PendingApproval[];
  questions: PendingQuestion[];
  secrets: PendingSecretRequest[];
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  showContextStats?: boolean;
  fallbackCacheTtlSec?: number;
  contextWindowTokens?: number;
  lang: ResolvedLang;
  deskInputRef: React.RefObject<HTMLTextAreaElement | null>;
  scrollRequest?: HashRouteScrollRequest | null;
  stageInsert: { seq: number; botId: string; text: string } | null;
  deskTarget: string;
  activeDeskTarget: ActiveDesktopTarget;
  screenSeq: number;
  liveScreen: ScreenState | null;
  supportsV2: boolean;
  supportsV2HEVC: boolean;
  supportsV2RemoteVideo?: boolean;
  supportsWS: boolean;
  supportsHEVC: boolean;
  selfHostId?: string;
  clientSameHost?: boolean;
  onUnsupportedCap: (cap: string) => void;
  setDeskOpen: React.Dispatch<React.SetStateAction<boolean>>;
  setDeskChatOpen: React.Dispatch<React.SetStateAction<boolean>>;
  setDeskTarget: React.Dispatch<React.SetStateAction<string>>;
  onSelectStageTab: (tabId: string) => void;
  onCloseStageTab: (tabId: string) => void;
  onOpenStageTab: (tab: StageTab, replaceNew?: boolean, botId?: string) => void;
  onOpenStageRef: (ref: StageRef) => void;
  onOpenTerminal?: (replaceNew?: boolean, target?: string) => void;
  onSwitchTerminalTarget?: (tabId: string, oldTermId: string, nextTarget: string) => Promise<void>;
  setCollabPeerId: React.Dispatch<React.SetStateAction<string | null>>;
  setCreateOpen: React.Dispatch<React.SetStateAction<boolean>>;
  setStageInsert: React.Dispatch<React.SetStateAction<{ seq: number; botId: string; text: string } | null>>;
  setTakeovers: React.Dispatch<React.SetStateAction<TakeoverRequest[]>>;
  onConfirm: React.Dispatch<React.SetStateAction<ConfirmOptions | null>>;
  onTaskUpdated: (task: BotTask) => void;
  onRippleUpdated: (ripple: Ripple) => void;
  closeAllOverlays: () => void;
  selectBot: (id: string) => Promise<void>;
  selectDesktopTarget: (next: string) => Promise<void>;
  applyActiveDesktopTarget: (next: ActiveDesktopTarget, notifyFallback?: boolean) => void;
  handleReplyApproval: (
    id: string,
    decision: 'allow_once' | 'allow_always' | 'reject',
    optionId?: string,
    reason?: string
  ) => Promise<void>;
  handleRespondCard: (
    cardId: string,
    actionId: string,
    selectedOption?: string,
    values?: Record<string, unknown>
  ) => Promise<void>;
  handleReplyQuestion: (id: string, answers: Record<string, unknown>, cancelled: boolean) => Promise<void>;
  handleRespondSecret: (id: string, payload: SecretRespondPayload) => Promise<void>;
  handleChangePermissionMode: (botId: string, mode: PermissionMode) => Promise<void>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  handleUpdateBotRuntime?: (botId: string, patch: BotRuntimePatch) => Promise<boolean>;
  handleResolveTakeover: (to: TakeoverRequest) => Promise<void>;
  handleSendMessage: (text: string, mediaIds?: string[], mode?: 'steer' | 'queue') => Promise<boolean | void>;
  handleInterrupt: () => Promise<void>;
  onInspectTask: (taskId: string) => void;
  onInspectRipple: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
  onOpenPermissions: () => void;
  showToast: (msg: string) => void;
}

const EMPTY_TERMINALS_MAP: Record<string, TerminalSession> = {};
const EMPTY_TASK_LIVE_EVENTS_MAP: Record<string, BotTaskEvent[]> = {};
const EMPTY_MESSAGES: ChatMessage[] = [];
const EMPTY_TASKS: BotTask[] = [];
const EMPTY_RIPPLES: Ripple[] = [];
const EMPTY_APPROVALS: PendingApproval[] = [];
const EMPTY_QUESTIONS: PendingQuestion[] = [];
const EMPTY_SECRETS: PendingSecretRequest[] = [];
const NOOP = () => {};

const StageShellInner: React.FC<StageShellProps> = ({
  authenticated = true,
  deskOpen,
  deskChatOpen,
  botStageState,
  canUseFiles,
  canUseTerminal = false,
  terminalsMap = EMPTY_TERMINALS_MAP,
  bots,
  activeBot,
  activeBotId,
  msgsMap,
  messageSyncSeqMap,
  loadingMessagesMap,
  tasksMap,
  ripplesMap,
  taskToolMap,
  taskChunksMap,
  taskEventSeqMap,
  taskLiveEventsMap = EMPTY_TASK_LIVE_EVENTS_MAP,
  rippleEventSeqMap,
  nodes,
  seenIds,
  toolMap,
  liveTurnMap,
  takeovers,
  approvals,
  questions,
  secrets,
  settings,
  harnesses,
  models,
  modelNames,
  showContextStats = false,
  fallbackCacheTtlSec = 300,
  contextWindowTokens = DEFAULT_CONTEXT_WINDOW_TOKENS,
  lang,
  deskInputRef,
  scrollRequest,
  stageInsert,
  deskTarget,
  activeDeskTarget,
  screenSeq,
  liveScreen,
  supportsV2,
  supportsV2HEVC,
  supportsV2RemoteVideo = false,
  supportsWS,
  supportsHEVC,
  selfHostId,
  clientSameHost,
  onUnsupportedCap,
  setDeskOpen,
  setDeskChatOpen,
  setDeskTarget,
  onSelectStageTab,
  onCloseStageTab,
  onOpenStageTab,
  onOpenStageRef,
  onOpenTerminal,
  onSwitchTerminalTarget,
  setCollabPeerId,
  setCreateOpen,
  setStageInsert,
  setTakeovers,
  onConfirm,
  onTaskUpdated,
  onRippleUpdated,
  closeAllOverlays,
  selectBot,
  selectDesktopTarget,
  applyActiveDesktopTarget,
  handleReplyApproval,
  handleRespondCard,
  handleReplyQuestion,
  handleRespondSecret,
  handleChangePermissionMode,
  onLoadModels,
  handleUpdateBotRuntime,
  handleResolveTakeover,
  handleSendMessage,
  handleInterrupt,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
  onOpenPermissions,
  showToast,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [gridLayout, setGridLayout] = useState<GridLayoutMode>('grid');
  const [terminalTargets, setTerminalTargets] = useState<TerminalTarget[]>([]);
  const [switchingTerminalTabId, setSwitchingTerminalTabId] = useState<string | null>(null);

  useEffect(() => {
    if (!deskOpen || !canUseTerminal || !authenticated) return;
    let alive = true;
    void listTerminalTargets()
      .then((list) => {
        if (alive) setTerminalTargets(list);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [deskOpen, canUseTerminal, authenticated, nodes]);
  const [deskFullscreenMode, setDeskFullscreenMode] = useState<DesktopFullscreenMode>('none');
  const viewerClientIdRef = useRef(`web-${Math.random().toString(36).slice(2, 10)}`);
  const stageBodyRef = useRef<HTMLDivElement>(null);
  const appliedStageScrollSeqRef = useRef(0);
  const hadReportedFocusRef = useRef(false);
  const authenticatedRef = useRef(authenticated);
  authenticatedRef.current = authenticated;

  const stageState = ensureNonEmptyStageState(botStageState, t);
  const activeTab =
    stageState.tabs.find((x) => x.id === stageState.activeTabId) || stageState.tabs[0];
  const hasDesktopTab = stageState.tabs.some((x) => x.kind === 'desktop');
  const activeDesktopTarget =
    (activeTab?.kind === 'desktop' && activeTab.target) || deskTarget || 'local';
  const isDesktopPageFullscreen =
    deskOpen && activeTab?.kind === 'desktop' && deskFullscreenMode === 'page';

  useEffect(() => {
    if (!deskOpen || activeTab?.kind !== 'desktop') {
      setDeskFullscreenMode('none');
    }
  }, [deskOpen, activeTab?.kind]);

  useEffect(() => {
    if (!isDesktopPageFullscreen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      if (document.activeElement?.hasAttribute('data-desk-stage')) return;
      if (document.querySelector('.dlg-wrap.open')) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      setDeskFullscreenMode('none');
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [isDesktopPageFullscreen]);

  useEffect(() => {
    const clientId = viewerClientIdRef.current;
    if (!authenticated) {
      hadReportedFocusRef.current = false;
      return;
    }
    const isDesktop = deskOpen && activeTab?.kind === 'desktop';
    const isGrid = deskOpen && activeTab?.kind === 'desktop_grid';
    if (!isDesktop && !isGrid) {
      if (hadReportedFocusRef.current) {
        hadReportedFocusRef.current = false;
        api('/api/desktop/viewer', {
          method: 'POST',
          body: { clientId, clear: true },
        }).catch(() => {});
      }
      return;
    }
    const sendFocus = () => {
      if (document.hidden) return;
      hadReportedFocusRef.current = true;
      const payload = isGrid
        ? {
            clientId,
            botId: activeBotId || '',
            mode: 'grid',
            targets: [
              'local',
              ...nodes
                .filter((n) => n.connected && (n.permissions || []).includes('desktop'))
                .map((n) => n.id),
            ],
          }
        : {
            clientId,
            botId: activeBotId || '',
            mode: 'single',
            target: activeDesktopTarget,
            name:
              activeTab?.title ||
              nodes.find((n) => n.id === activeDesktopTarget)?.name ||
              activeDesktopTarget,
          };
      api('/api/desktop/viewer', { method: 'POST', body: payload }).catch(() => {});
    };
    sendFocus();
    const timer = window.setInterval(sendFocus, 45_000);
    const onVisibility = () => {
      if (!document.hidden) sendFocus();
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [authenticated, deskOpen, activeTab?.kind, activeTab?.title, activeDesktopTarget, activeBotId, nodes]);

  useEffect(() => {
    const clientId = viewerClientIdRef.current;
    return () => {
      if (hadReportedFocusRef.current && authenticatedRef.current) {
        hadReportedFocusRef.current = false;
        api('/api/desktop/viewer', { method: 'POST', body: { clientId, clear: true } }).catch(() => {});
      }
    };
  }, []);

  useEffect(() => {
    if (!deskOpen || !scrollRequest || scrollRequest.botId !== activeBotId) return;
    if (appliedStageScrollSeqRef.current === scrollRequest.seq) return;
    appliedStageScrollSeqRef.current = scrollRequest.seq;

    const applyStageScroll = () => {
      const body = stageBodyRef.current;
      if (!body) return;
      const sc = body.querySelector<HTMLElement>(
        '.subchat-body, .ripple-feed, .ws-preview-body'
      );
      if (!sc) return;
      const top = scrollRequest.position === 'top' ? 0 : sc.scrollHeight;
      if (typeof sc.scrollTo === 'function') {
        sc.scrollTo({ top, behavior: 'smooth' });
      } else {
        sc.scrollTop = top;
      }
    };

    const rafId = window.requestAnimationFrame(applyStageScroll);
    const timerId = window.setTimeout(applyStageScroll, 250);
    return () => {
      window.cancelAnimationFrame(rafId);
      window.clearTimeout(timerId);
    };
  }, [deskOpen, activeBotId, scrollRequest]);
  const activeBotMessages = activeBotId ? msgsMap[activeBotId] || EMPTY_MESSAGES : EMPTY_MESSAGES;
  const activeBotTasks = activeBotId ? tasksMap[activeBotId] || EMPTY_TASKS : EMPTY_TASKS;
  const activeBotRipples = activeBotId ? ripplesMap[activeBotId] || EMPTY_RIPPLES : EMPTY_RIPPLES;
  const activeBotApprovals = useMemo(() => {
    if (!activeBotId || approvals.length === 0) return EMPTY_APPROVALS;
    const filtered = approvals.filter((a) => a.botId === activeBotId);
    return filtered.length > 0 ? filtered : EMPTY_APPROVALS;
  }, [activeBotId, approvals]);
  const activeBotQuestions = useMemo(() => {
    if (!activeBotId || questions.length === 0) return EMPTY_QUESTIONS;
    const filtered = questions.filter((q) => q.botId === activeBotId);
    return filtered.length > 0 ? filtered : EMPTY_QUESTIONS;
  }, [activeBotId, questions]);
  const activeBotSecrets = useMemo(() => {
    if (!activeBotId || secrets.length === 0) return EMPTY_SECRETS;
    const filtered = secrets.filter((s) => s.botId === activeBotId);
    return filtered.length > 0 ? filtered : EMPTY_SECRETS;
  }, [activeBotId, secrets]);

  const handleConsumePendingInsert = useCallback(
    (seq: number) => setStageInsert((cur) => (cur?.seq === seq ? null : cur)),
    [setStageInsert]
  );
  const handleSideOpenDesktopTarget = useCallback(
    (target: string, targetBotId?: string) => {
      const resolved = target || 'local';
      const cleanBot = (targetBotId || '').trim();
      const resolvedBot =
        cleanBot && bots.some((b) => b.id === cleanBot) ? cleanBot : activeBotId || '';
      if (resolvedBot && resolvedBot !== activeBotId) {
        void selectBot(resolvedBot);
      }
      setDeskTarget(resolved);
      onOpenStageTab(createDesktopTab(translate.bind(null, lang), resolved), false, resolvedBot || undefined);
    },
    [activeBotId, bots, lang, onOpenStageTab, selectBot, setDeskTarget]
  );
  const handleSideResolveTakeover = useCallback(
    (to: TakeoverRequest) => void handleResolveTakeover(to),
    [handleResolveTakeover]
  );
  const handleSideOpenCollab = useCallback(
    (peerId: string) => setCollabPeerId(peerId),
    [setCollabPeerId]
  );
  const handleSideOpenCreate = useCallback(() => {
    setDeskOpen(false);
    closeAllOverlays();
    setCreateOpen(true);
  }, [closeAllOverlays, setCreateOpen, setDeskOpen]);
  const handleSideSelectBot = useCallback((id: string) => void selectBot(id), [selectBot]);
  const handleCloseDesktopChat = useCallback(() => setDeskChatOpen(false), [setDeskChatOpen]);
  const handleBackFromDesktop = useCallback(() => setDeskOpen(false), [setDeskOpen]);
  const activeTaskId =
    activeTab?.kind === 'task'
      ? activeTab.taskId ||
        (activeTab.id.startsWith('task:') ? activeTab.id.slice('task:'.length) : activeTab.id)
      : '';
  const activeTask = activeTaskId
    ? Object.values(tasksMap)
        .flat()
        .find((item) => item.id === activeTaskId) || null
    : null;
  const activeRippleId =
    activeTab?.kind === 'ripple'
      ? activeTab.rippleId ||
        (activeTab.id.startsWith('ripple:') ? activeTab.id.slice('ripple:'.length) : activeTab.id)
      : '';
  const activeRipple = activeRippleId
    ? Object.values(ripplesMap)
        .flat()
        .find((item) => item.id === activeRippleId) || null
    : null;

  const botAccentStyle: React.CSSProperties | undefined = activeBot
    ? ({
        '--bot-accent': botColor(activeBot.id, bots),
        '--bot-accent-text': contrastText(botColor(activeBot.id, bots)),
      } as React.CSSProperties)
    : undefined;

  return (
    <div
      id="deskShell"
      className={`desk-fs-shell stage-shell${deskChatOpen ? ' chat-open' : ''}${isDesktopPageFullscreen ? ' desk-page-fs' : ''}`}
      data-surface="adaptive"
      hidden={!deskOpen}
    >
      {deskChatOpen && (
        <div className="desk-chat-shade" onClick={() => setDeskChatOpen(false)} />
      )}
      <aside id="deskChatSide" className="desk-chat-side" hidden={!deskChatOpen}>
        {deskOpen && deskChatOpen && (
          <ChatView
            hidden={false}
            viewState="active"
            viewDir="forward"
            viewAnim={false}
            bots={bots}
            activeBot={activeBot}
            messages={activeBotMessages}
            messageSyncSeq={activeBotId ? messageSyncSeqMap?.[activeBotId] || 0 : 0}
            messagesLoading={Boolean(activeBotId && loadingMessagesMap?.[activeBotId])}
            tasks={activeBotTasks}
            ripples={activeBotRipples}
            taskToolMap={taskToolMap}
            nodes={nodes}
            seenIds={seenIds}
            toolName={activeBotId ? toolMap[activeBotId] : undefined}
            liveTurnMap={liveTurnMap}
            takeovers={takeovers}
            approvals={activeBotApprovals}
            questions={activeBotQuestions}
            secrets={activeBotSecrets}
            settings={settings}
            harnesses={harnesses}
            models={models}
            modelNames={modelNames}
            showContextStats={showContextStats}
            fallbackCacheTtlSec={fallbackCacheTtlSec}
            contextWindowTokens={contextWindowTokens}
            deskOpen={deskOpen}
            canUseTerminal={canUseTerminal}
            inDesktopSidebar
            lang={lang}
            inputRef={deskInputRef}
            scrollRequest={scrollRequest}
            pendingInsert={stageInsert}
            onConsumePendingInsert={handleConsumePendingInsert}
            onReplyApproval={handleReplyApproval}
            onRespondCard={handleRespondCard}
            onReplyQuestion={handleReplyQuestion}
            onRespondSecret={handleRespondSecret}
            onChangePermissionMode={handleChangePermissionMode}
            onLoadModels={onLoadModels}
            onUpdateBotRuntime={handleUpdateBotRuntime}
            onOpenMenu={NOOP}
            onToggleDesktop={NOOP}
            onOpenDesktopTarget={handleSideOpenDesktopTarget}
            onOpenStageRef={onOpenStageRef}
            onResolveTakeover={handleSideResolveTakeover}
            onOpenDetail={NOOP}
            onInspectTask={onInspectTask}
            onInspectRipple={onInspectRipple}
            onCloseRipple={onCloseRipple}
            onOpenCollab={handleSideOpenCollab}
            onOpenCreate={handleSideOpenCreate}
            onSelectBot={handleSideSelectBot}
            onCloseDesktopChat={handleCloseDesktopChat}
            onBackFromDesktop={handleBackFromDesktop}
            onSendMessage={handleSendMessage}
            onInterrupt={handleInterrupt}
          />
        )}
      </aside>

      <div className="desk-fs-main" style={botAccentStyle}>
        <StageTabBar
          tabs={stageState.tabs}
          activeTabId={activeTab.id}
          chatOpen={deskChatOpen}
          bots={bots}
          activeBotId={activeBotId || ''}
          lang={lang}
          takeovers={takeovers}
          showGridLayout={activeTab.kind === 'desktop_grid'}
          gridLayout={gridLayout}
          onChangeGridLayout={setGridLayout}
          onBack={() => setDeskOpen(false)}
          onToggleChat={() => setDeskChatOpen((v) => !v)}
          onSelectBot={(id) => void selectBot(id)}
          onSelectTab={onSelectStageTab}
          onCloseTab={onCloseStageTab}
          onNewTab={() => onOpenStageTab(createNewTab(t), false)}
        />

        {deskOpen && (
          <div ref={stageBodyRef} className="stage-body">
            {activeTab.kind === 'desktop_grid' && (
              <div className="stage-pane-slot">
                <Suspense fallback={null}>
                  <DesktopGridPane
                    active={deskOpen && activeTab.kind === 'desktop_grid'}
                    layout={gridLayout}
                    takeovers={takeovers}
                    lang={lang}
                    selfHostId={selfHostId}
                    clientSameHost={clientSameHost}
                    onTakeoversChange={setTakeovers}
                    onToast={showToast}
                    onOpenScreen={(target, label, targetBotId) => {
                      const cleanBot = (targetBotId || '').trim();
                      const resolvedBot =
                        cleanBot && bots.some((b) => b.id === cleanBot) ? cleanBot : activeBotId || '';
                      if (resolvedBot && resolvedBot !== activeBotId) {
                        void selectBot(resolvedBot);
                      }
                      setDeskTarget(target);
                      onOpenStageTab(createDesktopTab(t, target, label), false, resolvedBot || undefined);
                    }}
                  />
                </Suspense>
              </div>
            )}

            {hasDesktopTab && (
              <div className="stage-pane-slot stage-desktop-slot" hidden={activeTab.kind !== 'desktop'}>
                <Suspense fallback={null}>
                  <DesktopStage
                  open={deskOpen && activeTab.kind === 'desktop'}
                  target={activeDesktopTarget}
                  activeDeskTarget={activeDeskTarget}
                  screenUpdateSeq={screenSeq}
                  liveScreen={liveScreen}
                  takeovers={takeovers}
                  chatOpen={deskChatOpen}
                  embeddedInStage
                  fullscreenMode={deskFullscreenMode}
                  activeBotName={activeBot?.name}
                  lang={lang}
                  supportsV2={supportsV2}
                  supportsV2HEVC={supportsV2HEVC}
                  supportsV2RemoteVideo={supportsV2RemoteVideo}
                  supportsWS={supportsWS}
                  supportsHEVC={supportsHEVC}
                  selfHostId={selfHostId}
                  clientSameHost={clientSameHost}
                  onUnsupportedCap={onUnsupportedCap}
                  onFullscreenModeChange={setDeskFullscreenMode}
                  onChangeTarget={(next) => {
                    setDeskTarget(next);
                    onOpenStageTab(createDesktopTab(t, next), false);
                  }}
                  onActiveTargetSync={(next) => applyActiveDesktopTarget(next)}
                  onTakeoversChange={setTakeovers}
                  onResolveTakeover={handleResolveTakeover}
                  onToggleChat={() => setDeskChatOpen((v) => !v)}
                  onOpenPermissions={onOpenPermissions}
                  onClose={() => setDeskOpen(false)}
                  />
                </Suspense>
              </div>
            )}

            {activeTab.kind === 'new' && (
              <div className="stage-pane-slot">
                <StageNewTabPane
                  key={activeBotId || 'new'}
                  canUseFiles={canUseFiles}
                  canUseTerminal={canUseTerminal}
                  tasks={activeBotTasks}
                  ripples={activeBotRipples}
                  nodes={nodes}
                  lang={lang}
                  onOpenTerminal={() => onOpenTerminal?.(true)}
                  onOpenFiles={() => onOpenStageTab(createFilesTab(t), true)}
                  onOpenAllScreens={() => onOpenStageTab(createDesktopGridTab(t), true)}
                  onOpenDesktop={(explicitTarget, label) => {
                    const target = explicitTarget || activeBot?.desktopTarget || activeDeskTarget.target || 'local';
                    setDeskTarget(target);
                    onOpenStageTab(createDesktopTab(t, target, label), true);
                  }}
                  onOpenBrowser={(opts) => {
                    onOpenStageTab(
                      createBrowserTab({ ...opts, botId: activeBotId || undefined }, t),
                      true
                    );
                  }}
                  onOpenTask={(task) => onOpenStageTab(createTaskTab(task, t), true)}
                  onOpenRipple={(rp) => onOpenStageTab(createRippleTab(rp, t), true)}
                />
              </div>
            )}

            {activeTab.kind === 'files' && canUseFiles && (
              <div className="stage-pane-slot">
                <WorkspaceFilesPane
                  botId={activeBotId || ''}
                  initialDir={activeTab.path || ''}
                  selectedFilePath=""
                  lang={lang}
                  onOpenFileTab={(relPath) => onOpenStageTab(createFileTab(relPath), false)}
                />
              </div>
            )}

            {activeTab.kind === 'file' && canUseFiles && (
              <div className="stage-pane-slot">
                <StageFilePreviewPane
                  botId={activeBotId || ''}
                  filePath={activeTab.path || ''}
                  lang={lang}
                  onQuotePath={(relPath) => {
                    setDeskChatOpen(true);
                    setStageInsert({ seq: Date.now(), botId: activeBotId || '', text: `@${relPath} ` });
                  }}
                  onOpenDir={(dirPath) => {
                    const tabId = activeTab.id;
                    onOpenStageTab(createFilesTab(t, dirPath), false);
                    onCloseStageTab(tabId);
                  }}
                  onToast={showToast}
                />
              </div>
            )}

            {activeTab.kind === 'task' && activeTaskId && (
              <div className="stage-pane-slot">
                <StageTaskPane
                  taskId={activeTaskId}
                  task={activeTask}
                  bots={bots}
                  nodes={nodes}
                  settings={settings}
                  harnesses={harnesses}
                  models={models}
                  modelNames={modelNames}
                  liveTool={taskToolMap[activeTaskId]}
                  liveChunk={taskChunksMap[activeTaskId] || ''}
                  liveToolEvents={taskLiveEventsMap[activeTaskId]}
                  taskRefreshSeq={taskEventSeqMap[activeTaskId] || 0}
                  approvals={approvals}
                  questions={questions}
                  secrets={secrets}
                  takeovers={takeovers}
                  canUseTerminal={canUseTerminal}
                  lang={lang}
                  onToast={showToast}
                  onConfirm={onConfirm}
                  onTaskUpdated={onTaskUpdated}
                  onRippleUpdated={onRippleUpdated}
                  onOpenRipple={(rid) => {
                    const rp =
                      Object.values(ripplesMap)
                        .flat()
                        .find((r) => r.id === rid) || { id: rid, botId: activeBotId || '' };
                    onOpenStageTab(createRippleTab(rp, t), false);
                  }}
                  onLoadModels={onLoadModels}
                  onReplyApproval={handleReplyApproval}
                  onReplyQuestion={handleReplyQuestion}
                  onRespondSecret={handleRespondSecret}
                  onResolveTakeover={handleResolveTakeover}
                  onOpenDesktopTarget={(target) => {
                    const resolved = target || 'local';
                    void selectDesktopTarget(resolved);
                    onOpenStageTab(createDesktopTab(t, resolved), false);
                  }}
                />
              </div>
            )}

            {activeTab.kind === 'ripple' && activeRippleId && (
              <div className="stage-pane-slot">
                <StageRipplePane
                  rippleId={activeRippleId}
                  ripple={activeRipple}
                  bots={bots}
                  nodes={nodes}
                  rippleRefreshSeq={rippleEventSeqMap[activeRippleId] || 0}
                  lang={lang}
                  onToast={showToast}
                  onRippleUpdated={onRippleUpdated}
                  onOpenMemberTask={(task) => onOpenStageTab(createTaskTab(task, t), false)}
                />
              </div>
            )}

            {stageState.tabs
              .filter((tab) => tab.kind === 'terminal' && tab.terminalId)
              .map((tab) => (
                <div
                  key={tab.id}
                  className="stage-pane-slot"
                  hidden={activeTab.id !== tab.id}
                >
                  <Suspense fallback={null}>
                    <StageTerminalPane
                      terminalId={tab.terminalId!}
                      session={terminalsMap[tab.terminalId!]}
                      targets={terminalTargets}
                      switchingTarget={switchingTerminalTabId === tab.id}
                      onSelectTarget={
                        onSwitchTerminalTarget
                          ? (nextTarget) => {
                              if (switchingTerminalTabId) return;
                              setSwitchingTerminalTabId(tab.id);
                              void onSwitchTerminalTarget(tab.id, tab.terminalId!, nextTarget).finally(() => {
                                setSwitchingTerminalTabId((cur) => (cur === tab.id ? null : cur));
                              });
                            }
                          : undefined
                      }
                      active={deskOpen && activeTab.id === tab.id}
                      lang={lang}
                      onToast={showToast}
                    />
                  </Suspense>
                </div>
              ))}

            {stageState.tabs
              .filter((tab) => tab.kind === 'browser' && parseBrowserTabPortAndPath(tab).port > 0)
              .map((tab) => (
                <div
                  key={tab.id}
                  className="stage-pane-slot"
                  hidden={activeTab.id !== tab.id}
                >
                  <Suspense fallback={null}>
                    <StageBrowserPane
                      tab={tab}
                      active={deskOpen && activeTab.id === tab.id}
                      selfHostId={selfHostId}
                      clientSameHost={clientSameHost}
                      lang={lang}
                      onSwitchService={(next) => {
                        const currentId = tab.id;
                        const nextTab = createBrowserTab(
                          { ...next, botId: activeBotId || undefined },
                          t
                        );
                        onOpenStageTab(nextTab, false);
                        if (nextTab.id !== currentId) {
                          onCloseStageTab(currentId);
                        }
                      }}
                      onToast={showToast}
                    />
                  </Suspense>
                </div>
              ))}

            {activeTab.kind !== 'new' &&
              activeTab.kind !== 'files' &&
              activeTab.kind !== 'file' &&
              activeTab.kind !== 'desktop' &&
              activeTab.kind !== 'desktop_grid' &&
              activeTab.kind !== 'task' &&
              activeTab.kind !== 'ripple' &&
              activeTab.kind !== 'terminal' &&
              !(activeTab.kind === 'browser' && parseBrowserTabPortAndPath(activeTab).port > 0) && (
                <div className="stage-pane-slot">
                  <StageExtensionPane tab={activeTab} lang={lang} />
                </div>
              )}
          </div>
        )}
      </div>
    </div>
  );
};

export const StageShell = React.memo(StageShellInner, (prev, next) => {
  if (!prev.deskOpen && !next.deskOpen && prev.authenticated === next.authenticated) return true;
  if (prev.deskOpen !== next.deskOpen) return false;
  return shallowPropsEqual(prev, next);
});
