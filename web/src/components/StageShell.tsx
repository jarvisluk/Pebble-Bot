import '../styles/features/stage-shell.css';
import '../styles/features/tasks.css';
import React, { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react'; import type { ActiveDesktopTarget, BotStatus, BotTask, BotTaskEvent, ChatMessage, ConfirmOptions, DeferredWakeup, DesktopTarget, HarnessInfo, MessageMedia, MessageReplyTo, NodeInfo, PendingApproval, PendingAttachment, PendingForward, PendingQuestion, PendingSecretRequest, PinnedArtifact, BotPermissionModeValue, ResolvedLang, ResolvedUIMode, Ripple, ScreenState, SecretRespondPayload, SettingsData, StageRef, StageTab, TakeoverRequest, TerminalSession, TerminalTarget, UpdateStatus } from '../types'; import type { BotPaginationState } from '../lib/chatPagination'; import type { UnreadDividerSnapshot } from '../lib/chatReadSync'; import { DEFAULT_CONTEXT_WINDOW_TOKENS } from '../lib/contextStats'; import type { DesktopFullscreenMode } from '../lib/desktopFullscreen'; import type { HashRouteScrollRequest } from '../lib/hashRoute'; import type { LiveTurnState } from '../lib/liveTurn'; import { ensureI18nNamespaces, translate } from '../lib/i18n'; import { shallowPropsEqual } from '../lib/reactMemo'; import { type BotStageState, createBrowserTab, createDesktopGridTab, createDesktopTab, createFileTab, createFilesTab, createMediaFileTab, createNewTab, createRippleTab, createTaskTab, ensureNonEmptyStageState, isMediaFileTab, parseBrowserTabPortAndPath } from '../lib/stageTabs';
import { botColor, botThemeVars } from '../lib/theme'; import { useTaskChunk, useTaskEventSeq, useTaskLiveEvents, useTaskTool } from '../lib/taskStreamStore'; import { api, listTerminalTargets } from '../lib/api'; import { ChatView } from './ChatView'; import type { BotRuntimePatch } from './chat/ChatSettingsPopover'; import type { GridLayoutMode } from './desktop/DesktopGridPane'; import { StageExtensionPane } from './stage/StageExtensionPane'; import { StageNewTabPane } from './stage/StageNewTabPane'; import { StageTabBar } from './stage/StageTabBar'; const WorkspaceFilesPane = lazy(() => import('./WorkspaceFilesPane').then((m) => ({ default: m.WorkspaceFilesPane }))); const StageFilePreviewPane = lazy(() => Promise.all([import('./stage/StageFilePreviewPane'), ensureI18nNamespaces(['desktop'])]).then(([m]) => ({ default: m.StageFilePreviewPane }))); const StageRipplePane = lazy(() => Promise.all([import('./stage/StageRipplePane'), ensureI18nNamespaces(['stage', 'tasks'])]).then(([m]) => ({ default: m.StageRipplePane }))); const StageTaskPane = lazy(() => Promise.all([import('./stage/StageTaskPane'), ensureI18nNamespaces(['tasks', 'stage', 'settings', 'vault'])]).then(([m]) => ({ default: m.StageTaskPane }))); const DesktopStage = lazy(() => Promise.all([import('./DesktopStage'), ensureI18nNamespaces(['desktop', 'stage'])]).then(([m]) => ({ default: m.DesktopStage }))); const DesktopGridPane = lazy(() => Promise.all([import('./desktop/DesktopGridPane'), ensureI18nNamespaces(['desktop', 'stage'])]).then(([m]) => ({ default: m.DesktopGridPane }))); const StageTerminalPane = lazy(() => Promise.all([import('./stage/StageTerminalPane'), ensureI18nNamespaces(['settings'])]).then(([m]) => ({ default: m.StageTerminalPane }))); const StageBrowserPane = lazy(() => Promise.all([import('./stage/StageBrowserPane'), ensureI18nNamespaces(['cluster', 'stage'])]).then(([m]) => ({ default: m.StageBrowserPane })));
interface StageShellProps {
  authenticated?: boolean;
  deskOpen: boolean;
  deskChatOpen: boolean;
  botStageState?: BotStageState;
  canUseFiles: boolean;
  canUseTerminal?: boolean;
  serverSupportsClientMsgIDEcho?: boolean;
  serverSupportsLiveTurnAnchor?: boolean;
  serverSupportsPagination?: boolean;
  paginationMap?: Record<string, BotPaginationState>;
  detachedNewCountMap?: Record<string, number>;
  unreadDividerSnapshot?: UnreadDividerSnapshot | null;
  externalJumpRequest?: { seq: number; botId: string; messageId: string } | null;
  pageVisible?: boolean;
  onLoadOlderMessages?: (botId: string) => Promise<number>;
  onLoadNewerMessages?: (botId: string) => Promise<number>;
  onLoadMessagesAround?: (botId: string, messageId: string) => Promise<{ found: boolean; detached: boolean }>;
  onJumpToLatestMessages?: (botId: string) => Promise<void>;
  onClearUnreadDivider?: (botId: string) => void;
  onReportBotRead?: (botId: string, target?: { lastReadMsgId?: string; lastReadAt?: string }) => void;
  terminalsMap?: Record<string, TerminalSession>;
  bots: BotStatus[];
  activeBot?: BotStatus;
  activeBotId: string | null;
  msgsMap: Record<string, ChatMessage[]>;
  messageSyncSeqMap?: Record<string, number>;
  loadingMessagesMap?: Record<string, boolean>;
  tasksMap: Record<string, BotTask[]>;
  wakeupsMap?: Record<string, DeferredWakeup[]>;
  onWakeupsChange?: (targetKind: 'bot' | 'task', targetId: string, wakeups: DeferredWakeup[]) => void;
  ripplesMap: Record<string, Ripple[]>;
  taskToolMap?: Record<string, string>;
  taskChunksMap?: Record<string, string>;
  taskEventSeqMap?: Record<string, number>;
  taskLiveEventsMap?: Record<string, BotTaskEvent[]>;
  rippleEventSeqMap: Record<string, number>;
  nodes: NodeInfo[];
  seenIds: Set<string>;
  liveMessageIds?: ReadonlySet<string>;
  toolMap: Record<string, string>;
  liveTurnMap?: Record<string, LiveTurnState>;
  takeovers: TakeoverRequest[];
  desktopTargets?: DesktopTarget[];
  selfDeviceName?: string;
  approvals: PendingApproval[];
  questions: PendingQuestion[];
  secrets: PendingSecretRequest[];
  updateStatus?: UpdateStatus | null;
  onRestartUpdateNow?: () => Promise<void>;
  onCancelUpdate?: () => Promise<void>;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  resolvedUiMode?: ResolvedUIMode;
  fallbackCacheTtlSec?: number;
  contextWindowTokens?: number;
  lang: ResolvedLang;
  deskInputRef: React.RefObject<HTMLTextAreaElement | null>;
  scrollRequest?: HashRouteScrollRequest | null;
  stageInsert: { seq: number; botId: string; text: string; } | null;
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
  pinnedArtifacts?: PinnedArtifact[];
  onTogglePinFile?: (relPath: string, title?: string, currentlyPinned?: boolean) => void;
  onTogglePinAttachment?: (file: MessageMedia, isPinned: boolean) => void;
  onOpenTerminal?: (replaceNew?: boolean, target?: string) => void;
  onSwitchTerminalTarget?: (tabId: string, oldTermId: string, nextTarget: string) => Promise<void>;
  setCollabPeerId: React.Dispatch<React.SetStateAction<string | null>>;
  setCreateOpen: React.Dispatch<React.SetStateAction<boolean>>;
  setStageInsert: React.Dispatch<React.SetStateAction<{ seq: number; botId: string; text: string; } | null>>;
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
    values?: Record<string, unknown>,
    itemId?: string
  ) => Promise<void>;
  handleSelectNextStep: (messageId: string, optionId: string) => Promise<boolean>;
  handleReplyQuestion: (id: string, answers: Record<string, unknown>, cancelled: boolean) => Promise<void>;
  handleRespondSecret: (id: string, payload: SecretRespondPayload) => Promise<void>;
  handleChangePermissionMode: (botId: string, mode: BotPermissionModeValue) => Promise<void>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  handleUpdateBotRuntime?: (botId: string, patch: BotRuntimePatch) => Promise<boolean>;
  handleResolveTakeover: (to: TakeoverRequest, opts?: { cancelled?: boolean }) => Promise<void>;
  handleSendMessage: (
    text: string,
    mediaIds?: string[],
    mode?: 'steer' | 'queue',
    replyTo?: MessageReplyTo | null,
    attachments?: PendingAttachment[],
    pendingForward?: PendingForward | null
  ) => Promise<boolean | void>;
  handleRetryFailedMessage?: (msg: ChatMessage) => void;
  handleDeleteFailedMessage?: (msg: ChatMessage) => void;
  handleInterrupt: () => Promise<void>;
  onInspectTask: (taskId: string) => void;
  onInspectRipple: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
  onOpenPermissions: () => void;
  onOpenDeviceSettings?: (deviceId?: string) => void;
  onDismissComposerPrediction?: (botId: string) => void;
  onOpenModelsSettings?: () => void;
  onOpenLocalPrefs?: () => void;
  showToast: (msg: string, action?: import('../types').ToastAction) => void;
}
const EMPTY_TERMINALS_MAP: Record<string, TerminalSession> = {}; const EMPTY_TASK_LIVE_EVENTS_MAP: Record<string, BotTaskEvent[]> = {}; const EMPTY_MESSAGES: ChatMessage[] = []; const EMPTY_TASKS: BotTask[] = []; const EMPTY_RIPPLES: Ripple[] = []; const EMPTY_APPROVALS: PendingApproval[] = []; const EMPTY_QUESTIONS: PendingQuestion[] = []; const EMPTY_SECRETS: PendingSecretRequest[] = []; const NOOP = () => {};
const StageShellInner: React.FC<StageShellProps> = ({
  authenticated = true,
  deskOpen,
  deskChatOpen,
  botStageState,
  canUseFiles,
  canUseTerminal = false,
  serverSupportsClientMsgIDEcho = false,
  serverSupportsLiveTurnAnchor = false,
  serverSupportsPagination = false,
  paginationMap,
  detachedNewCountMap,
  unreadDividerSnapshot = null,
  externalJumpRequest = null,
  pageVisible = true,
  onLoadOlderMessages,
  onLoadNewerMessages,
  onLoadMessagesAround,
  onJumpToLatestMessages,
  onClearUnreadDivider,
  onReportBotRead,
  terminalsMap = EMPTY_TERMINALS_MAP,
  bots,
  activeBot,
  activeBotId,
  msgsMap,
  messageSyncSeqMap,
  loadingMessagesMap,
  tasksMap,
  wakeupsMap,
  onWakeupsChange,
  ripplesMap,
  taskToolMap,
  taskChunksMap,
  taskEventSeqMap,
  taskLiveEventsMap,
  rippleEventSeqMap,
  nodes,
  seenIds,
  liveMessageIds,
  toolMap,
  liveTurnMap,
  takeovers,
  desktopTargets,
  selfDeviceName,
  approvals,
  questions,
  secrets,
  updateStatus,
  onRestartUpdateNow,
  onCancelUpdate,
  settings,
  harnesses,
  models,
  modelNames,
  resolvedUiMode,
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
  pinnedArtifacts,
  onTogglePinFile,
  onTogglePinAttachment,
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
  handleSelectNextStep,
  handleReplyQuestion,
  handleRespondSecret,
  handleChangePermissionMode,
  onLoadModels,
  handleUpdateBotRuntime,
  handleResolveTakeover,
  handleSendMessage,
  handleRetryFailedMessage,
  handleDeleteFailedMessage,
  handleInterrupt,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
  onOpenPermissions,
  onOpenDeviceSettings,
  onDismissComposerPrediction,
  onOpenModelsSettings,
  onOpenLocalPrefs,
  showToast,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]); const [gridLayout, setGridLayout] = useState<GridLayoutMode>('grid'); const [terminalTargets, setTerminalTargets] = useState<TerminalTarget[]>([]); const [switchingTerminalTabId, setSwitchingTerminalTabId] = useState<string | null>(null); useEffect(() => { if (!deskOpen || !canUseTerminal || !authenticated) return; let alive = true; void listTerminalTargets() .then((list) => { if (alive) setTerminalTargets(list); }) .catch(() => {}); return () => { alive = false; }; }, [deskOpen, canUseTerminal, authenticated, nodes]); const [deskFullscreenMode, setDeskFullscreenMode] = useState<DesktopFullscreenMode>('none'); const [fileFullscreen, setFileFullscreen] = useState(false); const viewerClientIdRef = useRef(`web-${Math.random().toString(36).slice(2, 10)}`); const stageBodyRef = useRef<HTMLDivElement>(null); const appliedStageScrollSeqRef = useRef(0); const hadReportedFocusRef = useRef(false); const authenticatedRef = useRef(authenticated); authenticatedRef.current = authenticated; const stageState = ensureNonEmptyStageState(botStageState, t);
  const activeTab = stageState.tabs.find((x) => x.id === stageState.activeTabId) || stageState.tabs[0]; const hasDesktopTab = stageState.tabs.some((x) => x.kind === 'desktop'); const activeDesktopTarget = (activeTab?.kind === 'desktop' && activeTab.target) || deskTarget || 'local'; const isDesktopPageFullscreen = deskOpen && activeTab?.kind === 'desktop' && deskFullscreenMode === 'page'; const isFileFullscreen = deskOpen && activeTab?.kind === 'file' && fileFullscreen; useEffect(() => { if (!deskOpen || activeTab?.kind !== 'desktop') { setDeskFullscreenMode('none'); } }, [deskOpen, activeTab?.kind]); useEffect(() => { if (!deskOpen || activeTab?.kind !== 'file') { setFileFullscreen(false); } }, [deskOpen, activeTab?.kind, activeTab?.id]); useEffect(() => { if (!isDesktopPageFullscreen && !isFileFullscreen) return; const onKeyDown = (e: KeyboardEvent) => { if (e.key !== 'Escape') return; if (isDesktopPageFullscreen && document.activeElement?.hasAttribute('data-desk-stage')) return; if (document.querySelector('.dlg-wrap.open')) return; e.preventDefault(); e.stopImmediatePropagation(); if (isFileFullscreen) { setFileFullscreen(false); } else { setDeskFullscreenMode('none'); } }; document.addEventListener('keydown', onKeyDown, true); return () => { document.removeEventListener('keydown', onKeyDown, true); }; }, [isDesktopPageFullscreen, isFileFullscreen]);
  useEffect(() => {
    const clientId = viewerClientIdRef.current; if (!authenticated) { hadReportedFocusRef.current = false; return; } const isDesktop = deskOpen && activeTab?.kind === 'desktop'; const isGrid = deskOpen && activeTab?.kind === 'desktop_grid'; if (!isDesktop && !isGrid) { if (hadReportedFocusRef.current) { hadReportedFocusRef.current = false; api('/api/desktop/viewer', { method: 'POST', body: { clientId, clear: true } }).catch(() => {}); } return; } const sendFocus = () => { if (document.hidden) return; hadReportedFocusRef.current = true; const payload = isGrid ? { clientId, botId: activeBotId || '', mode: 'grid', targets: ['local', ...nodes .filter((n) => n.connected && (n.permissions || []).includes('desktop')) .map((n) => n.id)] } : { clientId, botId: activeBotId || '', mode: 'single', target: activeDesktopTarget, name: activeTab?.title || nodes.find((n) => n.id === activeDesktopTarget)?.name || activeDesktopTarget }; api('/api/desktop/viewer', { method: 'POST', body: payload }).catch(() => {}); }; sendFocus(); const timer = window.setInterval(sendFocus, 45_000); const onVisibility = () => { if (!document.hidden) sendFocus(); }; document.addEventListener('visibilitychange', onVisibility); return () => { window.clearInterval(timer); document.removeEventListener('visibilitychange', onVisibility); };
  }, [authenticated, deskOpen, activeTab?.kind, activeTab?.title, activeDesktopTarget, activeBotId, nodes]);
  useEffect(() => { const clientId = viewerClientIdRef.current; return () => { if (hadReportedFocusRef.current && authenticatedRef.current) { hadReportedFocusRef.current = false; api('/api/desktop/viewer', { method: 'POST', body: { clientId, clear: true } }).catch(() => {}); } }; }, []); useEffect(() => { if (!deskOpen || !scrollRequest || scrollRequest.botId !== activeBotId) return; if (appliedStageScrollSeqRef.current === scrollRequest.seq) return; appliedStageScrollSeqRef.current = scrollRequest.seq; const applyStageScroll = () => { const body = stageBodyRef.current; if (!body) return; const sc = body.querySelector<HTMLElement>('.subchat-body, .ripple-feed, .ws-preview-body'); if (!sc) return; const top = scrollRequest.position === 'top' ? 0 : sc.scrollHeight; if (typeof sc.scrollTo === 'function') { sc.scrollTo({ top, behavior: 'smooth' }); } else { sc.scrollTop = top; } }; const rafId = window.requestAnimationFrame(applyStageScroll); const timerId = window.setTimeout(applyStageScroll, 250); return () => { window.cancelAnimationFrame(rafId); window.clearTimeout(timerId); }; }, [deskOpen, activeBotId, scrollRequest]); const activeBotMessages = activeBotId ? msgsMap[activeBotId] || EMPTY_MESSAGES : EMPTY_MESSAGES; const activeBotTasks = activeBotId ? tasksMap[activeBotId] || EMPTY_TASKS : EMPTY_TASKS;
  const activeBotRipples = activeBotId ? ripplesMap[activeBotId] || EMPTY_RIPPLES : EMPTY_RIPPLES; const activeBotApprovals = useMemo(() => { if (!activeBotId || approvals.length === 0) return EMPTY_APPROVALS; const filtered = approvals.filter((a) => a.botId === activeBotId); return filtered.length > 0 ? filtered : EMPTY_APPROVALS; }, [activeBotId, approvals]); const activeBotQuestions = useMemo(() => { if (!activeBotId || questions.length === 0) return EMPTY_QUESTIONS; const filtered = questions.filter((q) => q.botId === activeBotId); return filtered.length > 0 ? filtered : EMPTY_QUESTIONS; }, [activeBotId, questions]); const activeBotSecrets = useMemo(() => { if (!activeBotId || secrets.length === 0) return EMPTY_SECRETS; const filtered = secrets.filter((s) => s.botId === activeBotId); return filtered.length > 0 ? filtered : EMPTY_SECRETS; }, [activeBotId, secrets]); const handleConsumePendingInsert = useCallback((seq: number) => setStageInsert((cur) => (cur?.seq === seq ? null : cur)), [setStageInsert]);
  const handleSideOpenDesktopTarget = useCallback((target: string, targetBotId?: string) => { const resolved = target || 'local'; const cleanBot = (targetBotId || '').trim(); const resolvedBot = cleanBot && bots.some((b) => b.id === cleanBot) ? cleanBot : activeBotId || ''; if (resolvedBot && resolvedBot !== activeBotId) { void selectBot(resolvedBot); } setDeskTarget(resolved); onOpenStageTab(createDesktopTab(translate.bind(null, lang), resolved), false, resolvedBot || undefined); }, [activeBotId, bots, lang, onOpenStageTab, selectBot, setDeskTarget]); const handleSideResolveTakeover = useCallback((to: TakeoverRequest, opts?: { cancelled?: boolean }) => void handleResolveTakeover(to, opts), [handleResolveTakeover]); const handleSideOpenCollab = useCallback((peerId: string) => setCollabPeerId(peerId), [setCollabPeerId]); const handleSideOpenCreate = useCallback(() => { setDeskOpen(false); closeAllOverlays(); setCreateOpen(true); }, [closeAllOverlays, setCreateOpen, setDeskOpen]); const handleSideSelectBot = useCallback((id: string) => void selectBot(id), [selectBot]);
  const handleCloseDesktopChat = useCallback(() => setDeskChatOpen(false), [setDeskChatOpen]);
  const handleBackFromDesktop = useCallback(() => setDeskOpen(false), [setDeskOpen]);
  const activeTaskId = activeTab?.kind === 'task' ? activeTab.taskId || (activeTab.id.startsWith('task:') ? activeTab.id.slice('task:'.length) : activeTab.id) : '';
  const activeTask = useMemo(() => {
    if (!activeTaskId) return null;
    if (activeBotId && tasksMap[activeBotId]) {
      const hit = tasksMap[activeBotId].find((item) => item.id === activeTaskId);
      if (hit) return hit;
    }
    for (const botId in tasksMap) {
      if (botId === activeBotId) continue;
      const list = tasksMap[botId];
      if (!list) continue;
      const hit = list.find((item) => item.id === activeTaskId);
      if (hit) return hit;
    }
    return null;
  }, [activeBotId, activeTaskId, tasksMap]);
  const activeRippleId = activeTab?.kind === 'ripple' ? activeTab.rippleId || (activeTab.id.startsWith('ripple:') ? activeTab.id.slice('ripple:'.length) : activeTab.id) : '';
  const activeRipple = useMemo(() => {
    if (!activeRippleId) return null;
    if (activeBotId && ripplesMap[activeBotId]) {
      const hit = ripplesMap[activeBotId].find((item) => item.id === activeRippleId);
      if (hit) return hit;
    }
    for (const botId in ripplesMap) {
      if (botId === activeBotId) continue;
      const list = ripplesMap[botId];
      if (!list) continue;
      const hit = list.find((item) => item.id === activeRippleId);
      if (hit) return hit;
    }
    return null;
  }, [activeBotId, activeRippleId, ripplesMap]);
  const botAccentStyle = useMemo<React.CSSProperties | undefined>(() => { if (!activeBot) return undefined; return botThemeVars(botColor(activeBot.id, bots)); }, [activeBot, bots]);
  const activeTabIdRef = useRef(activeTab.id); activeTabIdRef.current = activeTab.id;
  const ripplesMapRef = useRef(ripplesMap); ripplesMapRef.current = ripplesMap;
  const botsRef = useRef(bots); botsRef.current = bots;
  const handleToggleDeskChat = useCallback(() => setDeskChatOpen((v) => !v), [setDeskChatOpen]);
  const handleNewStageTab = useCallback(() => onOpenStageTab(createNewTab(t), false), [onOpenStageTab, t]);
  const handleGridOpenScreen = useCallback((target: string, label: string, targetBotId?: string) => { const cleanBot = (targetBotId || '').trim(); const resolvedBot = cleanBot && botsRef.current.some((b) => b.id === cleanBot) ? cleanBot : activeBotId || ''; if (resolvedBot && resolvedBot !== activeBotId) { void selectBot(resolvedBot); } setDeskTarget(target); onOpenStageTab(createDesktopTab(t, target, label), false, resolvedBot || undefined); }, [activeBotId, onOpenStageTab, selectBot, setDeskTarget, t]);
  const handleDesktopChangeTarget = useCallback((next: string) => { setDeskTarget(next); onOpenStageTab(createDesktopTab(t, next), false); }, [onOpenStageTab, setDeskTarget, t]);
  const handleDesktopActiveTargetSync = useCallback((next: ActiveDesktopTarget) => applyActiveDesktopTarget(next), [applyActiveDesktopTarget]);
  const handleOpenFileTab = useCallback((relPath: string) => onOpenStageTab(createFileTab(relPath), false), [onOpenStageTab]);
  const handleOpenMediaFileTab = useCallback((media: import('../types').MessageMedia) => onOpenStageTab(createMediaFileTab(media, activeBotId || undefined), false), [activeBotId, onOpenStageTab]);
  const handleFileQuotePath = useCallback((relPath: string) => { setDeskChatOpen(true); setStageInsert({ seq: Date.now(), botId: activeBotId || '', text: `@${relPath} ` }); }, [activeBotId, setDeskChatOpen, setStageInsert]);
  const handleFileOpenDir = useCallback((dirPath: string) => { const tabId = activeTabIdRef.current; onOpenStageTab(createFilesTab(t, dirPath), false); onCloseStageTab(tabId); }, [onCloseStageTab, onOpenStageTab, t]);
  const handleTaskOpenRipple = useCallback((rid: string) => { const rm = ripplesMapRef.current; let found: Ripple | undefined; if (activeBotId && rm[activeBotId]) { found = rm[activeBotId].find((r) => r.id === rid); } if (!found) { for (const botId in rm) { if (botId === activeBotId) continue; const hit = rm[botId]?.find((r) => r.id === rid); if (hit) { found = hit; break; } } } const rp = found || { id: rid, botId: activeBotId || '' }; onOpenStageTab(createRippleTab(rp, t), false); }, [activeBotId, onOpenStageTab, t]);
  const handleTaskOpenDesktopTarget = useCallback((target: string) => { const resolved = target || 'local'; void selectDesktopTarget(resolved); onOpenStageTab(createDesktopTab(t, resolved), false); }, [onOpenStageTab, selectDesktopTarget, t]);
  const handleRippleOpenMemberTask = useCallback((task: BotTask) => onOpenStageTab(createTaskTab(task, t), false), [onOpenStageTab, t]);
  const pinnedPathSet = useMemo(() => new Set((pinnedArtifacts || []).map((a) => a.path)), [pinnedArtifacts]);
  const handleToggleFileFullscreen = useCallback(() => setFileFullscreen((v) => !v), []);
  return (
    <div id="deskShell" className={`desk-fs-shell stage-shell${deskChatOpen ? ' chat-open' : ''}${isDesktopPageFullscreen ? ' desk-page-fs' : ''}${isFileFullscreen ? ' file-page-fs' : ''}`} data-surface="adaptive" hidden={!deskOpen}>
      <div
        className={`desk-chat-shade${deskChatOpen ? ' open' : ''}`}
        aria-hidden={!deskChatOpen}
        onClick={handleCloseDesktopChat}
      />
      <aside id="deskChatSide" className={`desk-chat-side${deskChatOpen ? ' open' : ' collapsed'}`} aria-hidden={!deskChatOpen}>
        {deskOpen && deskChatOpen && (
          <ChatView
            hidden={false} resolvedUiMode={resolvedUiMode} viewState="active" viewDir="forward" viewAnim={false} bots={bots} activeBot={activeBot} messages={activeBotMessages} messageSyncSeq={activeBotId ? messageSyncSeqMap?.[activeBotId] || 0 : 0} messagesLoading={Boolean(activeBotId && loadingMessagesMap?.[activeBotId])} serverSupportsClientMsgIDEcho={serverSupportsClientMsgIDEcho} serverSupportsLiveTurnAnchor={serverSupportsLiveTurnAnchor} serverSupportsPagination={serverSupportsPagination} pagination={activeBotId ? paginationMap?.[activeBotId] : undefined} detachedNewCount={activeBotId ? detachedNewCountMap?.[activeBotId] || 0 : 0} unreadDividerSnapshot={unreadDividerSnapshot} externalJumpRequest={externalJumpRequest} pageVisible={pageVisible} onLoadOlderMessages={onLoadOlderMessages} onLoadNewerMessages={onLoadNewerMessages} onLoadMessagesAround={onLoadMessagesAround} onJumpToLatestMessages={onJumpToLatestMessages} onClearUnreadDivider={onClearUnreadDivider} onReportBotRead={onReportBotRead} tasks={activeBotTasks} tasksMap={tasksMap} wakeups={activeBotId ? (wakeupsMap?.[`bot:${activeBotId}`] ?? activeBot?.pendingWakeups) : undefined} onWakeupsChange={onWakeupsChange} ripples={activeBotRipples} taskToolMap={taskToolMap} nodes={nodes} seenIds={seenIds} liveMessageIds={liveMessageIds} toolName={activeBotId ? toolMap[activeBotId] : undefined} liveTurn={activeBotId ? liveTurnMap?.[activeBotId] : undefined} takeovers={takeovers} desktopTargets={desktopTargets} selfDeviceName={selfDeviceName} approvals={activeBotApprovals} questions={activeBotQuestions} secrets={activeBotSecrets} updateStatus={updateStatus} onRestartUpdateNow={onRestartUpdateNow} onCancelUpdate={onCancelUpdate} settings={settings} harnesses={harnesses} models={models} modelNames={modelNames} fallbackCacheTtlSec={fallbackCacheTtlSec} contextWindowTokens={contextWindowTokens} deskOpen={deskOpen} canUseTerminal={canUseTerminal} inDesktopSidebar lang={lang} inputRef={deskInputRef} scrollRequest={scrollRequest} pendingInsert={stageInsert} onConsumePendingInsert={handleConsumePendingInsert} onReplyApproval={handleReplyApproval} onRespondCard={handleRespondCard} onSelectNextStep={handleSelectNextStep}
            onReplyQuestion={handleReplyQuestion} onRespondSecret={handleRespondSecret} onChangePermissionMode={handleChangePermissionMode} onLoadModels={onLoadModels} onUpdateBotRuntime={handleUpdateBotRuntime} onOpenMenu={NOOP} onToggleDesktop={NOOP} onOpenDesktopTarget={handleSideOpenDesktopTarget} onOpenStageRef={onOpenStageRef} pinnedPaths={pinnedPathSet} onTogglePinAttachment={onTogglePinAttachment} onResolveTakeover={handleSideResolveTakeover} onOpenDetail={NOOP} onInspectTask={onInspectTask} onInspectRipple={onInspectRipple} onCloseRipple={onCloseRipple} onOpenCollab={handleSideOpenCollab} onOpenCreate={handleSideOpenCreate} onSelectBot={handleSideSelectBot} onCloseDesktopChat={handleCloseDesktopChat} onBackFromDesktop={handleBackFromDesktop} onSendMessage={handleSendMessage} onRetryFailedMessage={handleRetryFailedMessage} onDeleteFailedMessage={handleDeleteFailedMessage} onToast={showToast} onInterrupt={handleInterrupt} onDismissComposerPrediction={onDismissComposerPrediction} onOpenModelsSettings={onOpenModelsSettings}
          />
        )}
      </aside>

      <div className="desk-fs-main" data-bot-scope={botAccentStyle ? '' : undefined} style={botAccentStyle}>
        <StageTabBar tabs={stageState.tabs} activeTabId={activeTab.id} chatOpen={deskChatOpen} bots={bots} activeBotId={activeBotId || ''} lang={lang} takeovers={takeovers} showGridLayout={activeTab.kind === 'desktop_grid'} gridLayout={gridLayout} onChangeGridLayout={setGridLayout} onBack={handleBackFromDesktop} onToggleChat={handleToggleDeskChat} onSelectBot={handleSideSelectBot} onSelectTab={onSelectStageTab} onCloseTab={onCloseStageTab} onNewTab={handleNewStageTab} />

        {deskOpen && (
          <div ref={stageBodyRef} className="stage-body">
            {activeTab.kind === 'desktop_grid' && (<div className="stage-pane-slot"><Suspense fallback={null}><DesktopGridPane active={deskOpen && activeTab.kind === 'desktop_grid'} layout={gridLayout} takeovers={takeovers} lang={lang} selfHostId={selfHostId} clientSameHost={clientSameHost} onTakeoversChange={setTakeovers} onToast={showToast} onOpenScreen={handleGridOpenScreen} /></Suspense></div>)}

            {hasDesktopTab && (
              <div className="stage-pane-slot stage-desktop-slot" hidden={activeTab.kind !== 'desktop'}>
                <Suspense fallback={null}><DesktopStage open={deskOpen && activeTab.kind === 'desktop'} target={activeDesktopTarget} activeDeskTarget={activeDeskTarget} screenUpdateSeq={screenSeq} liveScreen={liveScreen} takeovers={takeovers} chatOpen={deskChatOpen} embeddedInStage fullscreenMode={deskFullscreenMode} activeBotName={activeBot?.name} lang={lang} supportsV2={supportsV2} supportsV2HEVC={supportsV2HEVC} supportsV2RemoteVideo={supportsV2RemoteVideo} supportsWS={supportsWS} supportsHEVC={supportsHEVC} selfHostId={selfHostId} clientSameHost={clientSameHost} onUnsupportedCap={onUnsupportedCap} onFullscreenModeChange={setDeskFullscreenMode} onChangeTarget={handleDesktopChangeTarget} onActiveTargetSync={handleDesktopActiveTargetSync} onTakeoversChange={setTakeovers} onResolveTakeover={handleResolveTakeover} onToggleChat={handleToggleDeskChat} onOpenPermissions={onOpenPermissions} onOpenLocalPrefs={onOpenLocalPrefs} onClose={handleBackFromDesktop} /></Suspense>
              </div>
            )}

            {activeTab.kind === 'new' && (<div className="stage-pane-slot"><StageNewTabPane key={activeBotId || 'new'} canUseFiles={canUseFiles} canUseTerminal={canUseTerminal} tasks={activeBotTasks} ripples={activeBotRipples} nodes={nodes} lang={lang} onOpenTerminal={() => onOpenTerminal?.(true)} onOpenFiles={() => onOpenStageTab(createFilesTab(t), true)} onOpenAllScreens={() => onOpenStageTab(createDesktopGridTab(t), true)} onOpenDesktop={(explicitTarget, label) => { const target = explicitTarget || activeBot?.desktopTarget || activeDeskTarget.target || 'local'; setDeskTarget(target); onOpenStageTab(createDesktopTab(t, target, label), true); }} onOpenBrowser={(opts) => { onOpenStageTab(createBrowserTab({ ...opts, botId: activeBotId || undefined }, t), true); }} onOpenTask={(task) => onOpenStageTab(createTaskTab(task, t), true)} onOpenRipple={(rp) => onOpenStageTab(createRippleTab(rp, t), true)} /></div>)}

            {activeTab.kind === 'files' && canUseFiles && (<div className="stage-pane-slot"><Suspense fallback={null}><WorkspaceFilesPane botId={activeBotId || ''} initialDir={activeTab.path || ''} selectedFilePath="" pinnedArtifacts={pinnedArtifacts} onTogglePinFile={onTogglePinFile} lang={lang} onOpenFileTab={handleOpenFileTab} /></Suspense></div>)}

            {activeTab.kind === 'file' && (isMediaFileTab(activeTab) || canUseFiles) && (<div className="stage-pane-slot"><Suspense fallback={null}><StageFilePreviewPane botId={activeBotId || ''} filePath={activeTab.path || ''} mediaUrl={isMediaFileTab(activeTab) ? activeTab.url : undefined} mediaTitle={isMediaFileTab(activeTab) ? activeTab.title : undefined} isPinned={!isMediaFileTab(activeTab) && Boolean(activeTab.path && pinnedPathSet.has(activeTab.path))} onTogglePin={!isMediaFileTab(activeTab) && onTogglePinFile && activeTab.path ? () => onTogglePinFile(activeTab.path!, activeTab.title, pinnedPathSet.has(activeTab.path!)) : undefined} lang={lang} isFullscreen={isFileFullscreen} onToggleFullscreen={handleToggleFileFullscreen} onQuotePath={handleFileQuotePath} onOpenDir={handleFileOpenDir} onToast={showToast} /></Suspense></div>)}

            {activeTab.kind === 'task' && activeTaskId && (
              <div className="stage-pane-slot">
                <Suspense fallback={null}><StageTaskPaneStreamBridge
                  taskId={activeTaskId}
                  taskToolMap={taskToolMap}
                  taskChunksMap={taskChunksMap}
                  taskEventSeqMap={taskEventSeqMap}
                  taskLiveEventsMap={taskLiveEventsMap}
                  render={(liveTool, liveChunk, liveToolEvents, taskRefreshSeq) => (
                    <StageTaskPane
                      taskId={activeTaskId} task={activeTask} bots={bots} tasksMap={tasksMap} wakeups={wakeupsMap?.[`task:${activeTaskId}`] ?? activeTask?.pendingWakeups} onWakeupsChange={onWakeupsChange} onSelectBot={handleSideSelectBot} onInspectTask={onInspectTask} nodes={nodes} settings={settings} harnesses={harnesses} models={models} modelNames={modelNames} resolvedUiMode={resolvedUiMode} contextWindowTokens={contextWindowTokens} liveTool={liveTool} liveChunk={liveChunk} liveToolEvents={liveToolEvents} taskRefreshSeq={taskRefreshSeq} approvals={approvals} questions={questions} secrets={secrets} takeovers={takeovers} desktopTargets={desktopTargets} selfDeviceName={selfDeviceName} canUseTerminal={canUseTerminal} serverSupportsClientMsgIDEcho={serverSupportsClientMsgIDEcho} lang={lang} onToast={showToast} onConfirm={onConfirm} onTaskUpdated={onTaskUpdated} onRippleUpdated={onRippleUpdated} onOpenRipple={handleTaskOpenRipple} onLoadModels={onLoadModels} onReplyApproval={handleReplyApproval} onReplyQuestion={handleReplyQuestion} onRespondSecret={handleRespondSecret} onResolveTakeover={handleResolveTakeover}
                      onOpenDesktopTarget={handleTaskOpenDesktopTarget}
                      onOpenDeviceSettings={onOpenDeviceSettings}
                      onOpenMediaFile={handleOpenMediaFileTab}
                    />
                  )}
                /></Suspense>
              </div>
            )}

            {activeTab.kind === 'ripple' && activeRippleId && (<div className="stage-pane-slot"><Suspense fallback={null}><StageRipplePane rippleId={activeRippleId} ripple={activeRipple} bots={bots} nodes={nodes} rippleRefreshSeq={rippleEventSeqMap[activeRippleId] || 0} lang={lang} onToast={showToast} onRippleUpdated={onRippleUpdated} onOpenMemberTask={handleRippleOpenMemberTask} /></Suspense></div>)}

            {stageState.tabs .filter((tab) => tab.kind === 'terminal' && tab.terminalId) .map((tab) => (<div key={tab.id} className="stage-pane-slot" hidden={activeTab.id !== tab.id}><Suspense fallback={null}><StageTerminalPane terminalId={tab.terminalId!} session={terminalsMap[tab.terminalId!]} targets={terminalTargets} switchingTarget={switchingTerminalTabId === tab.id} onSelectTarget={ onSwitchTerminalTarget ? (nextTarget) => { if (switchingTerminalTabId) return; setSwitchingTerminalTabId(tab.id); void onSwitchTerminalTarget(tab.id, tab.terminalId!, nextTarget).finally(() => { setSwitchingTerminalTabId((cur) => (cur === tab.id ? null : cur)); }); } : undefined } active={deskOpen && activeTab.id === tab.id} lang={lang} onToast={showToast} /></Suspense></div>))}

            {stageState.tabs .filter((tab) => tab.kind === 'browser' && parseBrowserTabPortAndPath(tab).port > 0) .map((tab) => (<div key={tab.id} className="stage-pane-slot" hidden={activeTab.id !== tab.id}><Suspense fallback={null}><StageBrowserPane tab={tab} active={deskOpen && activeTab.id === tab.id} selfHostId={selfHostId} clientSameHost={clientSameHost} lang={lang} onSwitchService={(next) => { const currentId = tab.id; const nextTab = createBrowserTab({ ...next, botId: activeBotId || undefined }, t); onOpenStageTab(nextTab, false); if (nextTab.id !== currentId) { onCloseStageTab(currentId); } }} onToast={showToast} /></Suspense></div>))}

            {activeTab.kind !== 'new' && activeTab.kind !== 'files' && activeTab.kind !== 'file' && activeTab.kind !== 'desktop' && activeTab.kind !== 'desktop_grid' && activeTab.kind !== 'task' && activeTab.kind !== 'ripple' && activeTab.kind !== 'terminal' && !(activeTab.kind === 'browser' && parseBrowserTabPortAndPath(activeTab).port > 0) && (<div className="stage-pane-slot"><StageExtensionPane tab={activeTab} lang={lang} /></div>)}
          </div>
        )}
      </div>
    </div>
  );
};
interface StageTaskPaneStreamBridgeProps {
  taskId: string;
  taskToolMap?: Record<string, string>;
  taskChunksMap?: Record<string, string>;
  taskEventSeqMap?: Record<string, number>;
  taskLiveEventsMap?: Record<string, BotTaskEvent[]>;
  render: (
    liveTool: string | undefined,
    liveChunk: string,
    liveToolEvents: BotTaskEvent[] | undefined,
    taskRefreshSeq: number,
  ) => React.ReactNode;
}
const StageTaskPaneStreamBridge: React.FC<StageTaskPaneStreamBridgeProps> = ({
  taskId,
  taskToolMap,
  taskChunksMap,
  taskEventSeqMap,
  taskLiveEventsMap,
  render,
}) => {
  const storeTool = useTaskTool(taskId);
  const storeChunk = useTaskChunk(taskId);
  const storeEvents = useTaskLiveEvents(taskId);
  const storeSeq = useTaskEventSeq(taskId);
  const liveTool = taskToolMap ? taskToolMap[taskId] : storeTool || undefined;
  const liveChunk = taskChunksMap ? taskChunksMap[taskId] || '' : storeChunk;
  const liveToolEvents = taskLiveEventsMap ? taskLiveEventsMap[taskId] : storeEvents;
  const taskRefreshSeq = taskEventSeqMap ? taskEventSeqMap[taskId] || 0 : storeSeq;
  return <>{render(liveTool, liveChunk, liveToolEvents, taskRefreshSeq)}</>;
};

export const StageShell = React.memo(StageShellInner, (prev, next) => { if (!prev.deskOpen && !next.deskOpen && prev.authenticated === next.authenticated) return true; if (prev.deskOpen !== next.deskOpen) return false; return shallowPropsEqual(prev, next); });
