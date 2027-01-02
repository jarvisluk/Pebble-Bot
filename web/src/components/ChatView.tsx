import React, { Suspense, lazy, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'; import type { ActiveDesktopTarget, BotPermissionModeValue, BotStatus, BotTask, ChatMessage, DeferredWakeup, DesktopTarget, HarnessInfo, MessageMedia, MessageReplyTo, NodeInfo, PendingApproval, PendingAttachment, PendingForward, PendingQuestion, PendingSecretRequest, PermissionMode, PrimaryHostOfflineAlert, QueuedItem, ResolvedLang, ResolvedUIMode, Ripple, SecretRespondPayload, SettingsData, StageRef, SystemAlert, TakeoverRequest, ToastAction, UpdateStatus } from '../types'; import { cancelWakeup, deleteBotQueueItem, fireWakeupNow, listWakeups, resumeBotQueue, steerBotQueueItem, updateBotQueueItem } from '../lib/api'; import { chatOutboxStore, isForwardableChatMessage, projectChatMessages } from '../lib/chatOutbox'; import { isMessageLoaded, shouldTriggerLoadNewer, shouldTriggerLoadOlder, type BotPaginationState } from '../lib/chatPagination'; import { findLatestDurableReadTarget, resolveUnreadDividerMessageId, type UnreadDividerSnapshot } from '../lib/chatReadSync'; import { buildCollabTimeline, orderMessagesForDisplay } from '../lib/chatTimeline'; import { countNewSince, firstSyncedNewMessageId, shouldFollowHistorySync } from '../lib/chatSearch'; import { botDraftKey, chatDraftStore } from '../lib/chatDrafts'; import { resolveEffectiveBotPermissionMode, resolveExplicitBotPermissionMode, resolveHarnessPermissionModes } from '../lib/composerModel'; import { DEFAULT_CONTEXT_WINDOW_TOKENS } from '../lib/contextStats'; import type { HashRouteScrollRequest } from '../lib/hashRoute'; import { ensureI18nNamespaces, translate } from '../lib/i18n'; import type { LiveTurnState } from '../lib/liveTurn'; import { useLiveTurn, useLiveTurnMeta } from '../lib/liveTurnStore'; import { prefersReducedMotion } from '../lib/reducedMotion'; import { isComposerAttachmentDrag } from '../lib/composerAttachmentActions'; import { extractDroppedFilesAsync, hasTransferFiles } from '../lib/composerFiles';
import { shallowPropsEqual } from '../lib/reactMemo'; import { botColor, botThemeVars } from '../lib/theme'; import type { ViewDir, ViewState } from '../lib/useViewTransition'; import { ChatComposerController } from './chat/ChatComposerController'; import type { BotRuntimePatch } from './chat/ChatSettingsPopover'; import { ChatHeader } from './chat/ChatHeader'; import { ChatMessageList, type TimelineEntry } from './chat/ChatMessageList'; import { buildMessageReplyTarget } from './chat/MessageReplyUi'; import type { TravelTimezoneConfirmOptions } from './TravelTimezoneBanner'; import { shouldPromptTravelTimezone } from '../lib/timezone'; import { MAX_MULTI_SELECT_MESSAGES, buildMergedPendingForward, buildPendingForward, formatSelectedMessagesForCopy, toggleMultiSelectRange } from '../lib/forwardMessage'; import { buildChatImageGallery, deriveImageFileName, findGalleryIndexByMedia, findGalleryIndexByUrl, galleryItemFromMedia, type ImageGalleryItem } from '../lib/imageGallery'; import { findLatestVisibleMessage, hasPendingInteractionForBot } from '../lib/composerPrediction'; import { isCrossBotTask, subBotHeaderSummary } from '../lib/tasks'; import { isImageMedia, formatFileSize, MessageAttachments } from './chat/MessageAttachments'; const ChatSearchBar = lazy(() => import('./chat/ChatSearchBar').then((m) => ({ default: m.ChatSearchBar }))); const ForwardMessageModal = lazy(() => import('./chat/ForwardMessageModal').then((m) => ({ default: m.ForwardMessageModal }))); const MergedForwardDetailModal = lazy(() => import('./chat/MergedForwardDetailModal').then((m) => ({ default: m.MergedForwardDetailModal }))); const ImageLightbox = lazy(() => import('./chat/ImageLightbox').then((m) => ({ default: m.ImageLightbox }))); const TextAttachmentPreviewModal = lazy(() => import('./chat/TextAttachmentPreviewModal').then((m) => ({ default: m.TextAttachmentPreviewModal }))); const TaskStrip = lazy(() => Promise.all([import('./chat/TaskStrip'), ensureI18nNamespaces(['tasks'])]).then(([m]) => ({ default: m.TaskStrip }))); const WakeupModal = lazy(() => Promise.all([import('./chat/WakeupModal'), ensureI18nNamespaces(['settings'])]).then(([m]) => ({ default: m.WakeupModal }))); const TravelTimezoneBanner = lazy(() => import('./TravelTimezoneBanner').then((m) => ({ default: m.TravelTimezoneBanner }))); const PrimaryHostOfflineBanner = lazy(() => import('./PrimaryHostOfflineBanner').then((m) => ({ default: m.PrimaryHostOfflineBanner }))); const SystemAlertsBanner = lazy(() => import('./SystemAlertsBanner').then((m) => ({ default: m.SystemAlertsBanner }))); export { isImageMedia, formatFileSize, MessageAttachments }; const EMPTY_TASKS: BotTask[] = []; const EMPTY_TASKS_MAP: Record<string, BotTask[]> = {}; const EMPTY_RIPPLES: Ripple[] = []; const EMPTY_TASK_TOOL_MAP: Record<string, string> = {}; const EMPTY_NODES: NodeInfo[] = []; const EMPTY_LIVE_TURN_MAP: Record<string, LiveTurnState> = {}; const EMPTY_QUEUED_ITEMS: QueuedItem[] = []; const EMPTY_WAKEUPS: DeferredWakeup[] = [];
interface ChatViewProps {
  hidden: boolean;
  viewState: ViewState;
  viewDir: ViewDir;
  viewAnim: boolean;
  bots: BotStatus[];
  activeBot: BotStatus | undefined;
  messages: ChatMessage[];
  messageSyncSeq?: number;
  messagesLoading?: boolean;
  serverSupportsClientMsgIDEcho?: boolean;
  serverSupportsLiveTurnAnchor?: boolean;
  serverSupportsPagination?: boolean;
  pagination?: BotPaginationState;
  detachedNewCount?: number;
  unreadDividerSnapshot?: UnreadDividerSnapshot | null;
  externalJumpRequest?: { seq: number; botId: string; messageId: string } | null;
  pageVisible?: boolean;
  onLoadOlderMessages?: (botId: string) => Promise<number>;
  onLoadNewerMessages?: (botId: string) => Promise<number>;
  onLoadMessagesAround?: (botId: string, messageId: string) => Promise<{ found: boolean; detached: boolean }>;
  onJumpToLatestMessages?: (botId: string) => Promise<void>;
  onClearUnreadDivider?: (botId: string) => void;
  onReportBotRead?: (botId: string, target?: { lastReadMsgId?: string; lastReadAt?: string }) => void;
  tasks?: BotTask[];
  tasksMap?: Record<string, BotTask[]>;
  wakeups?: DeferredWakeup[];
  onWakeupsChange?: (targetKind: 'bot' | 'task', targetId: string, wakeups: DeferredWakeup[]) => void;
  ripples?: Ripple[];
  taskToolMap?: Record<string, string>;
  nodes?: NodeInfo[];
  seenIds: Set<string>;
  liveMessageIds?: ReadonlySet<string>;
  toolName?: string;
  liveTurn?: LiveTurnState;
  liveTurnMap?: Record<string, LiveTurnState>;
  takeovers: TakeoverRequest[];
  desktopTargets?: DesktopTarget[];
  selfDeviceName?: string;
  activeDeskTarget?: ActiveDesktopTarget;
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
  deskOpen: boolean;
  canUseTerminal?: boolean;
  hasUnreadLatestStage?: boolean;
  inDesktopSidebar?: boolean;
  lang: ResolvedLang;
  detectedTimezone?: string;
  deviceUtcOffsetSec?: number;
  dismissedTzPairs?: ReadonlySet<string> | null;
  tzSwitching?: boolean;
  onConfirmTravelTz?: (nextTimezone: string, opts: TravelTimezoneConfirmOptions) => void;
  onDismissTravelTz?: (from: string, to: string) => void;
  offlinePrimaryHosts?: PrimaryHostOfflineAlert[];
  onOpenDevicesSettings?: () => void;
  systemAlerts?: SystemAlert[];
  onOpenSystemAlert?: (alert: SystemAlert) => void;
  onDismissSystemAlert?: (alert: SystemAlert) => void;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  scrollRequest?: HashRouteScrollRequest | null;
  pendingInsert?: { seq: number; botId?: string; text: string; } | null;
  onConsumePendingInsert?: (seq: number) => void;
  onOpenMenu: () => void;
  onToggleDesktop: () => void;
  onOpenStage?: () => void;
  onOpenStageRef?: (ref: StageRef) => void;
  pinnedPaths?: ReadonlySet<string>;
  onTogglePinAttachment?: (file: MessageMedia, isPinned: boolean) => void;
  onOpenDesktopTarget: (target: string, botId?: string) => void;
  onSwitchBackLocal?: () => void;
  onResolveTakeover: (to: TakeoverRequest, opts?: { cancelled?: boolean }) => void;
  onReplyApproval: (
    id: string,
    decision: 'allow_once' | 'allow_always' | 'reject',
    optionId?: string,
    reason?: string
  ) => Promise<void>;
  onRespondCard?: (
    cardId: string,
    actionId: string,
    selectedOption?: string,
    values?: Record<string, unknown>,
    itemId?: string
  ) => Promise<void>;
  onSelectNextStep?: (messageId: string, optionId: string) => Promise<boolean>;
  onReplyQuestion: (id: string, answers: Record<string, unknown>, cancelled: boolean) => Promise<void>;
  onRespondSecret: (id: string, payload: SecretRespondPayload) => Promise<void>;
  onChangePermissionMode?: (botId: string, mode: BotPermissionModeValue) => Promise<void>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onUpdateBotRuntime?: (botId: string, patch: BotRuntimePatch) => Promise<boolean>;
  detailOpen?: boolean;
  onOpenDetail: () => void;
  onOpenBotInfo?: () => void;
  onInspectTask?: (taskId: string) => void;
  onInspectRipple?: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
  onOpenCollab?: (peerId: string) => void;
  onOpenCreate: () => void;
  onSelectBot?: (id: string) => void;
  onCloseDesktopChat?: () => void;
  onBackFromDesktop?: () => void;
  onSendMessage: (
    text: string,
    mediaIds?: string[],
    mode?: 'steer' | 'queue',
    replyTo?: MessageReplyTo | null,
    attachments?: PendingAttachment[],
    pendingForward?: PendingForward | null
  ) => Promise<boolean | void>;
  onRetryFailedMessage?: (msg: ChatMessage) => void;
  onDeleteFailedMessage?: (msg: ChatMessage) => void;
  onToast?: (msg: string, action?: ToastAction) => void;
  onInterrupt: () => Promise<void>;
  onDismissComposerPrediction?: (botId: string) => void;
  onOpenModelsSettings?: () => void;
}
const LiveTurnAutoScroll: React.FC<{
  botId?: string;
  enabled: boolean;
  scrollRef: React.RefObject<HTMLDivElement | null>;
  stickToBottomRef: React.MutableRefObject<boolean>;
  userScrolledAwayRef: React.MutableRefObject<boolean>;
  userTouchingRef: React.MutableRefObject<boolean>;
  suppressAutoBottomUntilRef: React.MutableRefObject<number>;
  lastScrollHeightRef: React.MutableRefObject<number>;
  lastObservedScrollTopRef: React.MutableRefObject<number>;
}> = React.memo(({ botId, enabled, scrollRef, stickToBottomRef, userScrolledAwayRef, userTouchingRef, suppressAutoBottomUntilRef, lastScrollHeightRef, lastObservedScrollTopRef }) => {
  const liveTurn = useLiveTurn(enabled ? botId : undefined);
  useLayoutEffect(() => {
    if (!liveTurn || !stickToBottomRef.current || userScrolledAwayRef.current || userTouchingRef.current) return;
    if (Date.now() <= suppressAutoBottomUntilRef.current) return;
    const sc = scrollRef.current;
    if (!sc) return;
    sc.scrollTop = sc.scrollHeight;
    lastScrollHeightRef.current = sc.scrollHeight;
    lastObservedScrollTopRef.current = sc.scrollTop;
  }, [liveTurn, scrollRef, stickToBottomRef, userScrolledAwayRef, userTouchingRef, suppressAutoBottomUntilRef, lastScrollHeightRef, lastObservedScrollTopRef]);
  return null;
});
const ChatViewInner: React.FC<ChatViewProps> = ({
  hidden,
  viewState,
  viewDir,
  viewAnim,
  bots,
  activeBot,
  messages,
  messageSyncSeq = 0,
  messagesLoading = false,
  serverSupportsClientMsgIDEcho = false,
  serverSupportsLiveTurnAnchor = false,
  serverSupportsPagination = false,
  pagination,
  detachedNewCount = 0,
  unreadDividerSnapshot = null,
  externalJumpRequest = null,
  pageVisible = true,
  onLoadOlderMessages,
  onLoadNewerMessages,
  onLoadMessagesAround,
  onJumpToLatestMessages,
  onClearUnreadDivider,
  onReportBotRead,
  tasks = EMPTY_TASKS,
  tasksMap = EMPTY_TASKS_MAP,
  wakeups,
  onWakeupsChange,
  ripples = EMPTY_RIPPLES,
  taskToolMap = EMPTY_TASK_TOOL_MAP,
  nodes = EMPTY_NODES,
  seenIds,
  liveMessageIds,
  toolName,
  liveTurn: liveTurnProp,
  liveTurnMap = EMPTY_LIVE_TURN_MAP,
  takeovers,
  desktopTargets,
  selfDeviceName,
  activeDeskTarget,
  approvals,
  questions,
  secrets,
  settings,
  harnesses,
  models,
  modelNames,
  resolvedUiMode,
  fallbackCacheTtlSec = 300,
  contextWindowTokens = DEFAULT_CONTEXT_WINDOW_TOKENS,
  deskOpen,
  canUseTerminal = false,
  hasUnreadLatestStage = false,
  inDesktopSidebar = false,
  lang,
  detectedTimezone,
  deviceUtcOffsetSec,
  dismissedTzPairs,
  tzSwitching = false,
  onConfirmTravelTz,
  onDismissTravelTz,
  offlinePrimaryHosts,
  onOpenDevicesSettings,
  systemAlerts,
  onOpenSystemAlert,
  onDismissSystemAlert,
  inputRef,
  scrollRequest,
  pendingInsert,
  onConsumePendingInsert,
  onOpenMenu,
  onToggleDesktop,
  onOpenStage,
  onOpenStageRef,
  pinnedPaths,
  onTogglePinAttachment,
  onOpenDesktopTarget,
  onSwitchBackLocal,
  onResolveTakeover,
  onReplyApproval,
  updateStatus,
  onRestartUpdateNow,
  onCancelUpdate,
  onRespondCard,
  onSelectNextStep,
  onReplyQuestion,
  onRespondSecret,
  onChangePermissionMode,
  onLoadModels,
  onUpdateBotRuntime,
  detailOpen = false,
  onOpenDetail,
  onOpenBotInfo,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
  onOpenCollab,
  onOpenCreate,
  onSelectBot,
  onCloseDesktopChat,
  onBackFromDesktop,
  onSendMessage,
  onRetryFailedMessage,
  onDeleteFailedMessage,
  onToast,
  onInterrupt,
  onDismissComposerPrediction,
  onOpenModelsSettings,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const activeBotId = activeBot?.id; const draftKey = botDraftKey(activeBotId); const queuedItems = activeBot?.queuedItems ?? EMPTY_QUEUED_ITEMS; const subscribeBotOutbox = useCallback((cb: () => void) => (activeBotId ? chatOutboxStore.subscribe(`bot:${activeBotId}`, cb) : () => {}), [activeBotId]); const getBotOutboxSnapshot = useCallback(() => (activeBotId ? chatOutboxStore.getBotItems(activeBotId) : chatOutboxStore.getBotItems('')), [activeBotId]); const botOutboxItems = useSyncExternalStore(subscribeBotOutbox, getBotOutboxSnapshot, getBotOutboxSnapshot); const subscribePreviews = useCallback((cb: () => void) => chatOutboxStore.subscribe('previews', cb), []); const getPreviewRev = useCallback(() => chatOutboxStore.getPreviewRevision(), []); const previewRev = useSyncExternalStore(subscribePreviews, getPreviewRev, getPreviewRev); const projectedMessages = useMemo(() => { void previewRev; return projectChatMessages(messages, queuedItems, botOutboxItems, { serverSupportsClientMsgIDEcho }); }, [messages, queuedItems, botOutboxItems, serverSupportsClientMsgIDEcho, previewRev]); useEffect(() => { if (!activeBotId || !activeBot) return; chatOutboxStore.reconcileBotServerQueue(activeBotId, activeBot.queuedItems, { queuedCount: activeBot.queued }); }, [activeBotId, activeBot, activeBot?.queuedItems, activeBot?.queued]); const [dragging, setDragging] = useState(false); const dragDepthRef = useRef(0); const uploadFilesRef = useRef<((files: FileList | File[]) => void) | null>(null); const [lightboxState, setLightboxState] = useState<{ items: ImageGalleryItem[]; index: number } | null>(null); const [previewText, setPreviewText] = useState<MessageMedia | null>(null); const [replyTo, setReplyTo] = useState<MessageReplyTo | null>(null); const [forwardDialog, setForwardDialog] = useState<{ messages: ChatMessage[]; merged: boolean } | null>(null); const [mergedDetailMsg, setMergedDetailMsg] = useState<ChatMessage | null>(null); const [multiSelectMode, setMultiSelectMode] = useState(false); const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set()); const selectAnchorRef = useRef<string | null>(null); const [wakeupModal, setWakeupModal] = useState<{ initialPrompt: string; initialMode: 'dep' | 'timer'; } | null>(null); const scrollRef = useRef<HTMLDivElement>(null); const stickToBottomRef = useRef(true); const userScrolledAwayRef = useRef(false); const userTouchingRef = useRef(false); const lastTouchYRef = useRef<number | null>(null); const lastScrollHeightRef = useRef(0); const appliedScrollSeqRef = useRef(0); const suppressAutoBottomUntilRef = useRef(0); const prevSyncSeqRef = useRef(messageSyncSeq); const [showSyncIndicator, setShowSyncIndicator] = useState(false); const chatColRef = useRef<HTMLDivElement>(null); const composerWrapRef = useRef<HTMLDivElement>(null); const composerHRef = useRef(0);
  const scrollRafRef = useRef(0); const lastObservedScrollTopRef = useRef(0); const savedScrollTopRef = useRef<number | null>(null); const isVisible = !hidden && (inDesktopSidebar || !deskOpen); const wasVisibleRef = useRef(isVisible); const localSendPendingRef = useRef(false); const prevScrolledBotIdRef = useRef<string | undefined>(undefined); const prevLastMsgIdRef = useRef<string | undefined>(undefined); const syncBaselineIdsRef = useRef<Set<string>>(new Set()); const lastLayoutSnapRef = useRef<string>(''); const [searchOpen, setSearchOpen] = useState(false); const [searchQuery, setSearchQuery] = useState(''); const [jumpRequest, setJumpRequest] = useState<{ id: string; seq: number; align?: 'center' | 'start'; flash?: boolean; } | null>(null); const searchInputRef = useRef<HTMLInputElement>(null); const [awayFromBottom, setAwayFromBottom] = useState(false); const awayBaselineRef = useRef<Set<string> | null>(null); const jumpingToBottomRef = useRef(false); const jumpSettleTimerRef = useRef(0); const initialPositionSettledRef = useRef(false); const unreadPositionedBotRef = useRef<string | null>(null); const appliedExternalJumpSeqRef = useRef(0); const activeBotIdLocalRef = useRef<string | undefined>(activeBotId); activeBotIdLocalRef.current = activeBotId; const paginationRef = useRef(pagination); paginationRef.current = pagination; const messagesRef = useRef(projectedMessages); messagesRef.current = projectedMessages; const botsRef = useRef(bots); botsRef.current = bots; const lastSeenMessagesRef = useRef<ChatMessage[] | null>(null); const canSearch = !inDesktopSidebar && Boolean(activeBot); const cancelJumpToBottom = useCallback(() => { jumpingToBottomRef.current = false; if (jumpSettleTimerRef.current) { window.clearTimeout(jumpSettleTimerRef.current); jumpSettleTimerRef.current = 0; } }, []);
  const unreadDividerMsgId = useMemo(
    () => resolveUnreadDividerMessageId(projectedMessages, unreadDividerSnapshot?.botId === activeBotId ? unreadDividerSnapshot : null),
    [projectedMessages, unreadDividerSnapshot, activeBotId]
  );
  const reportCurrentBottomRead = useCallback(() => {
    if (!activeBotId || !onReportBotRead || !isVisible || !pageVisible) return;
    if (paginationRef.current?.hasMoreAfter) return;
    const target = findLatestDurableReadTarget(messagesRef.current);
    onReportBotRead(activeBotId, target ?? undefined);
  }, [activeBotId, isVisible, onReportBotRead, pageVisible]);
  const openSearch = useCallback(() => { setSearchOpen(true); window.requestAnimationFrame(() => { searchInputRef.current?.focus(); searchInputRef.current?.select(); }); }, []); const closeSearch = useCallback(() => { setSearchOpen(false); setSearchQuery(''); window.requestAnimationFrame(() => { document.getElementById('chatSearchBtn')?.focus(); }); }, []); const jumpToMessage = useCallback((id: string) => {
    if (!id) return;
    cancelJumpToBottom();
    stickToBottomRef.current = false;
    userScrolledAwayRef.current = true;
    suppressAutoBottomUntilRef.current = Date.now() + 1200;
    if (isMessageLoaded(messagesRef.current, id)) {
      setJumpRequest((prev) => ({ id, seq: (prev?.seq ?? 0) + 1, align: 'center', flash: true }));
      return;
    }
    const targetBotId = activeBotIdLocalRef.current;
    if (serverSupportsPagination && targetBotId && onLoadMessagesAround) {
      void onLoadMessagesAround(targetBotId, id).then((res) => {
        if (activeBotIdLocalRef.current !== targetBotId) return;
        if (res.found) {
          suppressAutoBottomUntilRef.current = Date.now() + 1200;
          setJumpRequest((prev) => ({ id, seq: (prev?.seq ?? 0) + 1, align: 'center', flash: true }));
        } else {
          onToast?.(translate(lang, 'chatMessageNotFound'));
        }
      });
    } else {
      onToast?.(translate(lang, 'chatSearchNotLoaded'));
    }
  }, [cancelJumpToBottom, lang, onLoadMessagesAround, onToast, serverSupportsPagination]); const handleReplyMessage = useCallback((msg: ChatMessage, quote?: string) => { chatDraftStore.setPendingForward(draftKey, null); setReplyTo(buildMessageReplyTarget(msg, activeBot?.name || 'Bot', lang, botsRef.current, quote)); window.requestAnimationFrame(() => { inputRef.current?.focus(); }); }, [activeBot?.name, draftKey, inputRef, lang]); const exitMultiSelect = useCallback(() => { setMultiSelectMode(false); setSelectedIds(new Set()); selectAnchorRef.current = null; }, []); const handleStartMultiSelect = useCallback((msg: ChatMessage) => { if (!isForwardableChatMessage(msg)) return; setMultiSelectMode(true); setSelectedIds(new Set([msg.id])); selectAnchorRef.current = msg.id; }, []); const handleForwardMessage = useCallback((msg: ChatMessage) => { if (!isForwardableChatMessage(msg)) return; setForwardDialog({ messages: [msg], merged: false }); }, []); const handleSelectForwardTarget = useCallback((targetBot: BotStatus) => { if (!activeBotId || !forwardDialog || forwardDialog.messages.length === 0) return; const sourceName = activeBot?.name || activeBotId; const pending = forwardDialog.merged ? buildMergedPendingForward(activeBotId, sourceName, forwardDialog.messages, translate(lang, 'msgSenderYou'), translate(lang, 'msgForwardAttachmentOnly')) : buildPendingForward(activeBotId, sourceName, forwardDialog.messages[0]); chatDraftStore.setPendingForward(botDraftKey(targetBot.id), pending); setForwardDialog(null); exitMultiSelect(); onSelectBot?.(targetBot.id); window.requestAnimationFrame(() => { inputRef.current?.focus(); }); }, [activeBot?.name, activeBotId, exitMultiSelect, forwardDialog, inputRef, lang, onSelectBot]); useEffect(() => { return () => { if (scrollRafRef.current) { window.cancelAnimationFrame(scrollRafRef.current); scrollRafRef.current = 0; } }; }, []);
  const hasMessages = projectedMessages.length > 0;
  useEffect(() => { setLightboxState(null); setPreviewText(null); setReplyTo(null); setForwardDialog(null); setMergedDetailMsg(null); setMultiSelectMode(false); setSelectedIds(new Set()); selectAnchorRef.current = null; setWakeupModal(null); dragDepthRef.current = 0; setDragging(false); setSearchOpen(false); setSearchQuery(''); setJumpRequest(null); setAwayFromBottom(false); awayBaselineRef.current = null; localSendPendingRef.current = false; userScrolledAwayRef.current = false; stickToBottomRef.current = true; lastScrollHeightRef.current = 0; lastObservedScrollTopRef.current = 0; savedScrollTopRef.current = null; initialPositionSettledRef.current = false; unreadPositionedBotRef.current = null; setShowSyncIndicator(false); cancelJumpToBottom(); }, [activeBotId, cancelJumpToBottom]);
  useEffect(() => { if (!multiSelectMode) return; const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape' && !forwardDialog && !mergedDetailMsg) { e.preventDefault(); exitMultiSelect(); } }; document.addEventListener('keydown', onKey); return () => document.removeEventListener('keydown', onKey); }, [multiSelectMode, forwardDialog, mergedDetailMsg, exitMultiSelect]);
  useEffect(() => {
    if (!externalJumpRequest || !activeBotId || externalJumpRequest.botId !== activeBotId) return;
    if (appliedExternalJumpSeqRef.current === externalJumpRequest.seq) return;
    appliedExternalJumpSeqRef.current = externalJumpRequest.seq;
    initialPositionSettledRef.current = true;
    unreadPositionedBotRef.current = activeBotId;
    jumpToMessage(externalJumpRequest.messageId);
  }, [externalJumpRequest, activeBotId, jumpToMessage]); useEffect(() => { if (!messagesLoading || hasMessages) { setShowSyncIndicator(false); return; } const timer = window.setTimeout(() => { setShowSyncIndicator(true); }, 400); return () => window.clearTimeout(timer); }, [activeBotId, messagesLoading, hasMessages]);
  useEffect(() => {
    const sc = scrollRef.current; if (!sc) return; const onWheel = (e: WheelEvent) => { if (jumpingToBottomRef.current) cancelJumpToBottom(); if (e.deltaY < 0) { stickToBottomRef.current = false; userScrolledAwayRef.current = true; } }; const onTouchStart = (e: TouchEvent) => { if (jumpingToBottomRef.current) cancelJumpToBottom(); userTouchingRef.current = true; lastTouchYRef.current = e.touches[0]?.clientY ?? null; }; const onTouchMove = (e: TouchEvent) => { if (jumpingToBottomRef.current) cancelJumpToBottom(); const curY = e.touches[0]?.clientY; if (typeof curY === 'number') { if (lastTouchYRef.current !== null && curY > lastTouchYRef.current + 2) { stickToBottomRef.current = false; userScrolledAwayRef.current = true; } lastTouchYRef.current = curY; } }; const onTouchEnd = () => { userTouchingRef.current = false; lastTouchYRef.current = null; }; const onPointerDown = () => { if (jumpingToBottomRef.current) cancelJumpToBottom(); }; const onScrollEnd = () => { if (jumpingToBottomRef.current) cancelJumpToBottom(); }; sc.addEventListener('wheel', onWheel, { passive: true });
    sc.addEventListener('touchstart', onTouchStart, { passive: true }); sc.addEventListener('touchmove', onTouchMove, { passive: true }); sc.addEventListener('touchend', onTouchEnd, { passive: true }); sc.addEventListener('touchcancel', onTouchEnd, { passive: true }); sc.addEventListener('pointerdown', onPointerDown, { passive: true }); sc.addEventListener('scrollend', onScrollEnd, { passive: true }); return () => { userTouchingRef.current = false; lastTouchYRef.current = null; sc.removeEventListener('wheel', onWheel); sc.removeEventListener('touchstart', onTouchStart); sc.removeEventListener('touchmove', onTouchMove); sc.removeEventListener('touchend', onTouchEnd); sc.removeEventListener('touchcancel', onTouchEnd); sc.removeEventListener('pointerdown', onPointerDown); sc.removeEventListener('scrollend', onScrollEnd); cancelJumpToBottom(); };
  }, [activeBotId, cancelJumpToBottom]);
  useEffect(() => { if (hidden || !canSearch || deskOpen) return; const onKey = (e: KeyboardEvent) => { if (!(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey || e.key.toLowerCase() !== 'f') return; if (document.querySelector('.dlg-wrap.open, .img-lightbox, .html-preview-overlay, .panel.open, .cset-layer, .ctx-pop-layer, #unboxDlg.open')) return; e.preventDefault(); openSearch(); }; document.addEventListener('keydown', onKey); return () => document.removeEventListener('keydown', onKey); }, [hidden, canSearch, deskOpen, openSearch]); const newSinceAway = useMemo(() => (awayFromBottom ? countNewSince(awayBaselineRef.current, projectedMessages, liveMessageIds) : 0), [awayFromBottom, projectedMessages, liveMessageIds]);
  const flushScrollContainer = useCallback(() => {
    const sc = scrollRef.current; if (!sc || sc.clientHeight <= 0 || sc.scrollHeight <= 0) return; const heightChanged = lastScrollHeightRef.current > 0 && sc.scrollHeight !== lastScrollHeightRef.current; lastScrollHeightRef.current = sc.scrollHeight; lastObservedScrollTopRef.current = sc.scrollTop; savedScrollTopRef.current = sc.scrollTop; const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight; const curPag = paginationRef.current; const isDetached = Boolean(curPag?.hasMoreAfter); if (jumpingToBottomRef.current) { if (dist < 40) cancelJumpToBottom(); return; } if (!isDetached && heightChanged && stickToBottomRef.current && !userTouchingRef.current && Date.now() > suppressAutoBottomUntilRef.current) { sc.scrollTop = sc.scrollHeight; lastObservedScrollTopRef.current = sc.scrollTop; savedScrollTopRef.current = sc.scrollTop; return; } if (Date.now() > suppressAutoBottomUntilRef.current) { const nearBottom = !isDetached && dist < 96; stickToBottomRef.current = nearBottom; if (nearBottom) { userScrolledAwayRef.current = false; reportCurrentBottomRead(); } else if (!heightChanged || userTouchingRef.current) { userScrolledAwayRef.current = true; } } const composerH = composerHRef.current; const visibleH = Math.max(160, sc.clientHeight - composerH); const farThreshold = Math.min(360, Math.max(200, visibleH * 0.45));
    if (dist > farThreshold) { if (!awayBaselineRef.current) { awayBaselineRef.current = new Set(messagesRef.current.map((m) => m.id)); setAwayFromBottom(true); } } else if (dist < 120 && awayBaselineRef.current) { awayBaselineRef.current = null; setAwayFromBottom(false); }
    if (initialPositionSettledRef.current && activeBotIdLocalRef.current && curPag) {
      if (shouldTriggerLoadOlder(sc.scrollTop, curPag.hasMoreBefore, curPag.loadingBefore, curPag.loadingAround)) {
        void onLoadOlderMessages?.(activeBotIdLocalRef.current);
      }
      if (shouldTriggerLoadNewer(sc.scrollTop, sc.clientHeight, sc.scrollHeight, curPag.hasMoreAfter, curPag.loadingAfter, curPag.loadingAround)) {
        void onLoadNewerMessages?.(activeBotIdLocalRef.current);
      }
    }
  }, [cancelJumpToBottom, onLoadNewerMessages, onLoadOlderMessages, reportCurrentBottomRead]);
  const handleScrollContainer = useCallback(() => { const sc = scrollRef.current; if (!sc || sc.clientHeight <= 0 || sc.scrollHeight <= 0) return; if (!jumpingToBottomRef.current) { const prevTop = lastObservedScrollTopRef.current; const curTop = sc.scrollTop; const heightShrank = lastScrollHeightRef.current > 0 && sc.scrollHeight < lastScrollHeightRef.current; const dist = sc.scrollHeight - curTop - sc.clientHeight; if (!heightShrank && curTop < prevTop - 4 && dist >= 96) { stickToBottomRef.current = false; userScrolledAwayRef.current = true; } lastObservedScrollTopRef.current = curTop; savedScrollTopRef.current = curTop; } if (scrollRafRef.current) return; scrollRafRef.current = window.requestAnimationFrame(() => { scrollRafRef.current = 0; flushScrollContainer(); }); }, [flushScrollContainer]);
  const jumpToLatest = useCallback(() => {
    const sc = scrollRef.current;
    cancelJumpToBottom();
    stickToBottomRef.current = true;
    userScrolledAwayRef.current = false;
    suppressAutoBottomUntilRef.current = 0;
    if (awayBaselineRef.current) { awayBaselineRef.current = null; setAwayFromBottom(false); }
    if (paginationRef.current?.hasMoreAfter && activeBotIdLocalRef.current && onJumpToLatestMessages) {
      void onJumpToLatestMessages(activeBotIdLocalRef.current).then(() => {
        const cur = scrollRef.current;
        if (cur) {
          cur.scrollTop = cur.scrollHeight;
          lastScrollHeightRef.current = cur.scrollHeight;
          lastObservedScrollTopRef.current = cur.scrollTop;
        }
        reportCurrentBottomRead();
      });
      return;
    }
    if (!sc) return;
    const reduce = prefersReducedMotion();
    if (!reduce && typeof sc.scrollTo === 'function') {
      jumpingToBottomRef.current = true;
      sc.scrollTo({ top: sc.scrollHeight, behavior: 'smooth' });
      jumpSettleTimerRef.current = window.setTimeout(() => { jumpingToBottomRef.current = false; jumpSettleTimerRef.current = 0; flushScrollContainer(); reportCurrentBottomRead(); }, 650);
    } else if (typeof sc.scrollTo === 'function') {
      sc.scrollTo({ top: sc.scrollHeight, behavior: 'auto' });
      lastScrollHeightRef.current = sc.scrollHeight;
      lastObservedScrollTopRef.current = sc.scrollTop;
      reportCurrentBottomRead();
    } else {
      sc.scrollTop = sc.scrollHeight;
      lastScrollHeightRef.current = sc.scrollHeight;
      lastObservedScrollTopRef.current = sc.scrollTop;
      reportCurrentBottomRead();
    }
  }, [cancelJumpToBottom, flushScrollContainer, onJumpToLatestMessages, reportCurrentBottomRead]);
  useEffect(() => { const clearDrag = () => { if (dragDepthRef.current !== 0) { dragDepthRef.current = 0; setDragging(false); } }; window.addEventListener('dragend', clearDrag); window.addEventListener('drop', clearDrag); return () => { window.removeEventListener('dragend', clearDrag); window.removeEventListener('drop', clearDrag); }; }, []);
  const orderedMessages = useMemo(() => orderMessagesForDisplay(projectedMessages), [projectedMessages]);
  const orderedMessagesRef = useRef(orderedMessages);
  orderedMessagesRef.current = orderedMessages;
  const selectableMessageIds = useMemo(() => {
    const ids: string[] = [];
    for (let i = 0; i < orderedMessages.length; i += 1) {
      if (isForwardableChatMessage(orderedMessages[i])) ids.push(orderedMessages[i].id);
    }
    return ids;
  }, [orderedMessages]);
  const selectableMessageIdsRef = useRef(selectableMessageIds);
  selectableMessageIdsRef.current = selectableMessageIds;
  const selectedMessagesChronological = useMemo(() => {
    if (!multiSelectMode || selectedIds.size === 0) return [] as ChatMessage[];
    return orderedMessages.filter((m) => selectedIds.has(m.id) && isForwardableChatMessage(m));
  }, [multiSelectMode, orderedMessages, selectedIds]);
  const handleToggleSelectMessage = useCallback((msg: ChatMessage, shiftKey: boolean) => {
    if (!isForwardableChatMessage(msg)) return;
    setSelectedIds((prev) => {
      const res = toggleMultiSelectRange(
        selectableMessageIdsRef.current,
        prev,
        msg.id,
        selectAnchorRef.current,
        shiftKey,
        MAX_MULTI_SELECT_MESSAGES,
      );
      selectAnchorRef.current = res.anchorId;
      if (res.hitLimit) {
        onToast?.(translate(lang, 'msgMultiSelectLimit', { max: MAX_MULTI_SELECT_MESSAGES }));
      }
      return res.next;
    });
  }, [lang, onToast]);
  const handleMultiSelectCopy = useCallback(() => {
    if (selectedMessagesChronological.length === 0) return;
    const text = formatSelectedMessagesForCopy(
      selectedMessagesChronological,
      activeBot?.name || activeBotId || 'Bot',
      translate(lang, 'msgSenderYou'),
      translate(lang, 'msgForwardAttachmentOnly'),
    );
    if (!text) return;
    void navigator.clipboard?.writeText(text).catch(() => {});
    onToast?.(translate(lang, 'msgMultiCopied', { count: selectedMessagesChronological.length }));
    exitMultiSelect();
  }, [activeBot?.name, activeBotId, exitMultiSelect, lang, onToast, selectedMessagesChronological]);
  const handleMultiSelectForward = useCallback(() => {
    if (selectedMessagesChronological.length === 0 || botsRef.current.length <= 1) return;
    setForwardDialog({ messages: selectedMessagesChronological, merged: true });
  }, [selectedMessagesChronological]);
  const botsLengthRef = useRef(bots.length);
  botsLengthRef.current = bots.length;
  const buildCurrentGallery = useCallback(
    () =>
      buildChatImageGallery(orderedMessagesRef.current, {
        allowForward: botsLengthRef.current > 1,
        fallbackName: translate(lang, 'imageAltFallback'),
      }),
    [lang],
  );
  const handlePreviewImage = useCallback((img: MessageMedia) => {
    const gallery = buildCurrentGallery();
    const idx = findGalleryIndexByMedia(gallery, img);
    if (idx >= 0) {
      setLightboxState({ items: gallery, index: idx });
      return;
    }
    setLightboxState({ items: [galleryItemFromMedia(img, { fallbackName: translate(lang, 'imageAltFallback') })], index: 0 });
  }, [buildCurrentGallery, lang, multiSelectMode]);
  const handleChatColClick = useCallback((e: React.MouseEvent<HTMLDivElement>) => {
    if (multiSelectMode) return;
    const target = e.target as HTMLElement | null;
    const imgEl = target?.closest<HTMLImageElement>('img.md-img');
    if (!imgEl) return;
    const src = imgEl.getAttribute('src') || imgEl.src || '';
    if (!src) return;
    e.preventDefault();
    e.stopPropagation();
    const msgId = imgEl.closest<HTMLElement>('[data-mid]')?.dataset.mid;
    const gallery = buildCurrentGallery();
    const idx = findGalleryIndexByUrl(gallery, src, msgId);
    if (idx >= 0) {
      setLightboxState({ items: gallery, index: idx });
      return;
    }
    const alt = imgEl.getAttribute('alt') || '';
    const msg = msgId ? orderedMessagesRef.current.find((m) => m.id === msgId) : undefined;
    setLightboxState({
      items: [{
        id: `md:${msgId || 'inline'}:${src}`,
        sourceKind: 'markdown_inline',
        url: src,
        fileName: deriveImageFileName(src, undefined, alt || translate(lang, 'imageAltFallback')),
        alt: alt || undefined,
        messageId: msg?.id,
        canForward: Boolean(botsLengthRef.current > 1 && msg && (msg.role === 'user' || msg.role === 'assistant')),
      }],
      index: 0,
    });
  }, [buildCurrentGallery, lang, multiSelectMode]);
  const handleForwardFromLightbox = useCallback((msgId: string) => {
    const found = orderedMessagesRef.current.find((m) => m.id === msgId);
    if (found) handleForwardMessage(found);
  }, [handleForwardMessage]);
  const botsById = useMemo<Record<string, BotStatus>>(() => { const map: Record<string, BotStatus> = {}; for (let i = 0; i < bots.length; i += 1) { map[bots[i].id] = bots[i]; } return map; }, [bots]);
  const hiddenCrossBotStageTaskIds = useMemo(() => { let set: Set<string> | null = null; for (let i = 0; i < tasks.length; i += 1) { if (isCrossBotTask(tasks[i])) { if (!set) set = new Set<string>(); set.add(tasks[i].id); } } return set; }, [tasks]);
  const timelineItems = useMemo<TimelineEntry[]>(() => buildCollabTimeline(orderedMessages, hiddenCrossBotStageTaskIds ? { hiddenStageTaskIds: hiddenCrossBotStageTaskIds } : undefined), [orderedMessages, hiddenCrossBotStageTaskIds]); const activeBotColor = activeBot ? botColor(activeBot.id, bots) : ''; const botAccentStyle = useMemo<React.CSSProperties | undefined>(() => (activeBotColor ? botThemeVars(activeBotColor) : undefined), [activeBotColor]);
  const syncComposerHeight = useCallback(() => { const el = composerWrapRef.current; const col = chatColRef.current; if (!el || !col) return; const h = Math.ceil(el.getBoundingClientRect().height); if (h === composerHRef.current) return; composerHRef.current = h; const sc = scrollRef.current; col.style.setProperty('--composer-h', `${h}px`); if (stickToBottomRef.current && !userTouchingRef.current && sc && Date.now() > suppressAutoBottomUntilRef.current) { sc.scrollTop = sc.scrollHeight; lastScrollHeightRef.current = sc.scrollHeight; lastObservedScrollTopRef.current = sc.scrollTop; } }, []);
  useLayoutEffect(() => { const el = composerWrapRef.current; const col = chatColRef.current; if (!el || !col) return; syncComposerHeight(); const ro = new ResizeObserver(syncComposerHeight); ro.observe(el); return () => ro.disconnect(); }, [syncComposerHeight, multiSelectMode]); const liveTurnPropResolved = liveTurnProp ?? (activeBotId ? liveTurnMap[activeBotId] : undefined); const storeLiveMeta = useLiveTurnMeta(liveTurnPropResolved ? undefined : activeBotId);
  useEffect(() => { const sc = scrollRef.current; if (!sc || typeof ResizeObserver === 'undefined') return; const ro = new ResizeObserver(() => { if (sc.clientHeight <= 0 || sc.scrollHeight <= 0) return; if (stickToBottomRef.current && Date.now() > suppressAutoBottomUntilRef.current && !jumpingToBottomRef.current) { sc.scrollTop = sc.scrollHeight; lastScrollHeightRef.current = sc.scrollHeight; lastObservedScrollTopRef.current = sc.scrollTop; savedScrollTopRef.current = sc.scrollTop; } flushScrollContainer(); }); ro.observe(sc); if (sc.firstElementChild) { ro.observe(sc.firstElementChild); } return () => ro.disconnect(); }, [activeBotId, flushScrollContainer]);
  useLayoutEffect(() => {
    const prevVisible = wasVisibleRef.current;
    wasVisibleRef.current = isVisible;
    if (!isVisible || prevVisible) return;
    const restoreScroll = () => {
      const sc = scrollRef.current;
      if (!sc || sc.clientHeight <= 0) return;
      if (stickToBottomRef.current && !userScrolledAwayRef.current) {
        sc.scrollTop = sc.scrollHeight;
      } else if (savedScrollTopRef.current !== null) {
        const maxTop = Math.max(0, sc.scrollHeight - sc.clientHeight);
        sc.scrollTop = Math.min(savedScrollTopRef.current, maxTop);
      }
      lastScrollHeightRef.current = sc.scrollHeight;
      lastObservedScrollTopRef.current = sc.scrollTop;
      savedScrollTopRef.current = sc.scrollTop;
      flushScrollContainer();
    };
    restoreScroll();
    const rafId = window.requestAnimationFrame(restoreScroll);
    return () => window.cancelAnimationFrame(rafId);
  }, [isVisible, activeBotId, flushScrollContainer]);
  useEffect(() => {
    const vv = typeof window !== 'undefined' ? window.visualViewport : null;
    if (!vv) return;
    let rafId = 0;
    const onViewportResize = () => {
      if (rafId) return;
      rafId = window.requestAnimationFrame(() => {
        rafId = 0;
        const cur = scrollRef.current;
        if (!cur) return;
        if (stickToBottomRef.current && !userTouchingRef.current && Date.now() > suppressAutoBottomUntilRef.current && !jumpingToBottomRef.current) {
          cur.scrollTop = cur.scrollHeight;
          lastScrollHeightRef.current = cur.scrollHeight;
          lastObservedScrollTopRef.current = cur.scrollTop;
        }
        flushScrollContainer();
      });
    };
    vv.addEventListener('resize', onViewportResize);
    return () => {
      vv.removeEventListener('resize', onViewportResize);
      if (rafId) window.cancelAnimationFrame(rafId);
    };
  }, [activeBotId, flushScrollContainer]);
  useEffect(() => { if (!scrollRequest || (hidden && !inDesktopSidebar)) return; if (scrollRequest.botId !== activeBotId) return; if (appliedScrollSeqRef.current === scrollRequest.seq) return; appliedScrollSeqRef.current = scrollRequest.seq; suppressAutoBottomUntilRef.current = scrollRequest.position === 'top' ? Date.now() + 1000 : 0; stickToBottomRef.current = scrollRequest.position !== 'top'; userScrolledAwayRef.current = scrollRequest.position === 'top'; let settleTimer = 0; const rafId = window.requestAnimationFrame(() => { const sc = scrollRef.current; if (!sc) return; const top = scrollRequest.position === 'top' ? 0 : sc.scrollHeight; const reduce = prefersReducedMotion(); if (typeof sc.scrollTo === 'function') { sc.scrollTo({ top, behavior: reduce ? 'auto' : 'smooth' }); } else { sc.scrollTop = top; } flushScrollContainer(); settleTimer = window.setTimeout(() => { flushScrollContainer(); }, 360); }); return () => { window.cancelAnimationFrame(rafId); if (settleTimer) window.clearTimeout(settleTimer); }; }, [scrollRequest, activeBotId, hidden, inDesktopSidebar, flushScrollContainer]);
  const handleLayoutSettled = useCallback(() => { const sc = scrollRef.current; if (!sc) return; if (stickToBottomRef.current && !userTouchingRef.current && Date.now() > suppressAutoBottomUntilRef.current) { window.requestAnimationFrame(() => { if (scrollRef.current && stickToBottomRef.current && !userTouchingRef.current && Date.now() > suppressAutoBottomUntilRef.current) { scrollRef.current.scrollTop = scrollRef.current.scrollHeight; lastScrollHeightRef.current = scrollRef.current.scrollHeight; lastObservedScrollTopRef.current = scrollRef.current.scrollTop; } }); } }, []);
const pendingWakeups = wakeups ?? activeBot?.pendingWakeups ?? EMPTY_WAKEUPS;
  useLayoutEffect(() => {
    const sc = scrollRef.current; if (!sc) return; const switchedBot = prevScrolledBotIdRef.current !== activeBotId; prevScrolledBotIdRef.current = activeBotId; const syncUpdated = !switchedBot && messageSyncSeq !== prevSyncSeqRef.current; prevSyncSeqRef.current = messageSyncSeq; if (switchedBot) { localSendPendingRef.current = false; stickToBottomRef.current = true; userScrolledAwayRef.current = false; prevLastMsgIdRef.current = undefined; syncBaselineIdsRef.current = new Set(projectedMessages.map((m) => m.id).filter(Boolean)); } else if (!syncUpdated && syncBaselineIdsRef.current.size === 0 && projectedMessages.length > 0) { syncBaselineIdsRef.current = new Set(projectedMessages.map((m) => m.id).filter(Boolean)); } const firstNewId = syncUpdated ? firstSyncedNewMessageId(syncBaselineIdsRef.current, projectedMessages) : null; if (syncUpdated && projectedMessages.length > 0) { syncBaselineIdsRef.current = new Set(projectedMessages.map((m) => m.id).filter(Boolean)); } const lastMsg = projectedMessages.length > 0 ? projectedMessages[projectedMessages.length - 1] : undefined; const isNewUserMsg = Boolean(lastMsg && lastMsg.role === 'user' && lastMsg.id !== prevLastMsgIdRef.current); const isLocalNewUserMsg = isNewUserMsg && (localSendPendingRef.current || !userScrolledAwayRef.current); if (isNewUserMsg) { localSendPendingRef.current = false; } prevLastMsgIdRef.current = lastMsg?.id; const layoutSnap = [activeBotId || '', projectedMessages.length, lastMsg?.id || '', lastMsg?.sendStatus || '', lastMsg?.text?.length ?? 0, lastMsg?.nextSteps?.options?.length ?? 0, lastMsg?.nextSteps?.selectedOptionId || '', messageSyncSeq, showSyncIndicator ? 1 : 0, approvals.length, questions.length, secrets.length, pendingWakeups.length, activeBot?.busy ? 1 : 0, activeBot?.compacting ? 1 : 0, toolName || '', liveTurnPropResolved?.segmentSeq ?? -1, liveTurnPropResolved?.text?.length ?? 0, liveTurnPropResolved?.interimText?.length ?? 0, liveTurnPropResolved?.toolCount ?? 0, liveTurnPropResolved?.steps.length ?? 0, storeLiveMeta?.turnId ?? '', storeLiveMeta?.hasOutput ? 1 : 0].join('|');
    const unchangedLayoutSnap = lastLayoutSnapRef.current === layoutSnap; lastLayoutSnapRef.current = layoutSnap; if (isLocalNewUserMsg) { stickToBottomRef.current = true; userScrolledAwayRef.current = false; } const hasTopScrollReq = Boolean(scrollRequest && scrollRequest.botId === activeBotId && scrollRequest.position === 'top'); const isSearchJumping = Boolean(jumpRequest && jumpRequest.flash !== false); const hasExternalJumpForBot = Boolean(externalJumpRequest && externalJumpRequest.botId === activeBotId && appliedExternalJumpSeqRef.current !== externalJumpRequest.seq);
    const shouldPositionToUnread = Boolean(
      activeBotId &&
      unreadDividerMsgId &&
      unreadPositionedBotRef.current !== activeBotId &&
      !hasTopScrollReq &&
      !isSearchJumping &&
      !hasExternalJumpForBot &&
      !paginationRef.current?.hasMoreAfter
    );
    if (shouldPositionToUnread && activeBotId && unreadDividerMsgId) {
      unreadPositionedBotRef.current = activeBotId;
      initialPositionSettledRef.current = true;
      stickToBottomRef.current = false;
      userScrolledAwayRef.current = false;
      suppressAutoBottomUntilRef.current = Date.now() + 800;
      setJumpRequest((prev) => ({ id: unreadDividerMsgId, seq: (prev?.seq ?? 0) + 1, align: 'start', flash: false }));
      const checkUnreadAtBottomRaf = window.requestAnimationFrame(() => {
        window.requestAnimationFrame(() => {
          const cur = scrollRef.current;
          if (!cur) return;
          if (cur.scrollHeight - cur.scrollTop - cur.clientHeight < 96) {
            reportCurrentBottomRead();
          }
        });
      });
      if (lastSeenMessagesRef.current !== projectedMessages) { lastSeenMessagesRef.current = projectedMessages; projectedMessages.forEach((m) => seenIds.add(m.id)); }
      return () => window.cancelAnimationFrame(checkUnreadAtBottomRaf);
    }
    const shouldSnapSync = syncUpdated && shouldFollowHistorySync(userScrolledAwayRef.current, hasTopScrollReq, isSearchJumping) && !paginationRef.current?.hasMoreAfter; if (shouldSnapSync && firstNewId) { stickToBottomRef.current = false; userScrolledAwayRef.current = false; suppressAutoBottomUntilRef.current = Date.now() + 500; if (awayBaselineRef.current) { awayBaselineRef.current = null; setAwayFromBottom(false); } setJumpRequest((prev) => ({ id: firstNewId, seq: (prev?.seq ?? 0) + 1, align: 'start', flash: false })); if (lastSeenMessagesRef.current !== projectedMessages) { lastSeenMessagesRef.current = projectedMessages; projectedMessages.forEach((m) => seenIds.add(m.id)); } return; } if (shouldSnapSync) { stickToBottomRef.current = true; userScrolledAwayRef.current = false; if (awayBaselineRef.current) { awayBaselineRef.current = null; setAwayFromBottom(false); } } if (!switchedBot && !shouldSnapSync && !isLocalNewUserMsg && unchangedLayoutSnap) { return; } let rafId = 0;
    if (!paginationRef.current?.hasMoreAfter && (switchedBot || shouldSnapSync || isLocalNewUserMsg || (stickToBottomRef.current && !userTouchingRef.current)) && Date.now() > suppressAutoBottomUntilRef.current) { sc.scrollTop = sc.scrollHeight; lastScrollHeightRef.current = sc.scrollHeight; lastObservedScrollTopRef.current = sc.scrollTop; if (projectedMessages.length > 0 || !messagesLoading) { initialPositionSettledRef.current = true; reportCurrentBottomRead(); } if (switchedBot || shouldSnapSync) { rafId = window.requestAnimationFrame(() => { const cur = scrollRef.current; if (cur && stickToBottomRef.current && !userTouchingRef.current && !paginationRef.current?.hasMoreAfter && Date.now() > suppressAutoBottomUntilRef.current) { cur.scrollTop = cur.scrollHeight; lastScrollHeightRef.current = cur.scrollHeight; lastObservedScrollTopRef.current = cur.scrollTop; initialPositionSettledRef.current = true; reportCurrentBottomRead(); } }); } } else { if (projectedMessages.length > 0) initialPositionSettledRef.current = true; flushScrollContainer(); } if (lastSeenMessagesRef.current !== projectedMessages) { lastSeenMessagesRef.current = projectedMessages; if (switchedBot || syncUpdated) { for (let i = 0; i < projectedMessages.length; i += 1) { seenIds.add(projectedMessages[i].id); } } else { for (let i = projectedMessages.length - 1; i >= 0; i -= 1) { const id = projectedMessages[i].id; if (seenIds.has(id)) break; seenIds.add(id); } } } return () => { if (rafId) window.cancelAnimationFrame(rafId); };
  }, [projectedMessages, messageSyncSeq, messagesLoading, showSyncIndicator, approvals.length, questions.length, secrets.length, pendingWakeups.length, activeBotId, activeBot?.busy, activeBot?.compacting, toolName, liveTurnPropResolved?.text, liveTurnPropResolved?.interimText, liveTurnPropResolved?.segmentSeq, liveTurnPropResolved?.toolCount, liveTurnPropResolved?.steps.length, storeLiveMeta, seenIds, scrollRequest, jumpRequest, externalJumpRequest, unreadDividerMsgId, reportCurrentBottomRead, flushScrollContainer]);
  useEffect(() => {
    if (!isVisible || !pageVisible || !activeBotId || paginationRef.current?.hasMoreAfter) return;
    const sc = scrollRef.current;
    if (!sc) return;
    if (sc.scrollHeight - sc.scrollTop - sc.clientHeight < 96) {
      reportCurrentBottomRead();
    }
  }, [isVisible, pageVisible, activeBotId, reportCurrentBottomRead]);
  const effectiveHarnesses = harnesses ?? settings?.harnesses; const availableModes = useMemo<PermissionMode[]>(() => resolveHarnessPermissionModes(activeBot?.harness, effectiveHarnesses), [effectiveHarnesses, activeBot?.harness]); const currentMode: PermissionMode = resolveEffectiveBotPermissionMode(activeBot, settings, availableModes); const [modeBusy, setModeBusy] = useState(false); const switchMode = useCallback(async (next: BotPermissionModeValue) => { if (!activeBotId || !onChangePermissionMode || modeBusy) return; if (next === resolveExplicitBotPermissionMode(activeBot)) return; setModeBusy(true); try { await onChangePermissionMode(activeBotId, next); } finally { setModeBusy(false); } }, [activeBot, activeBotId, modeBusy, onChangePermissionMode]); const handleBeforeSend = useCallback(() => { localSendPendingRef.current = true; stickToBottomRef.current = true; userScrolledAwayRef.current = false; if (awayBaselineRef.current) { awayBaselineRef.current = null; setAwayFromBottom(false); } if (activeBotId) { onClearUnreadDivider?.(activeBotId); if (paginationRef.current?.hasMoreAfter && onJumpToLatestMessages) { void onJumpToLatestMessages(activeBotId); } } }, [activeBotId, onClearUnreadDivider, onJumpToLatestMessages]); const handleSelectNextStep = useCallback(async (messageId: string, optionId: string): Promise<boolean> => { if (!onSelectNextStep) return false; handleBeforeSend(); return onSelectNextStep(messageId, optionId); }, [handleBeforeSend, onSelectNextStep]); const handleResumeQueue = useCallback(async () => { if (!activeBotId) return; await resumeBotQueue(activeBotId); }, [activeBotId]);
  const handleSteerQueueItem = useCallback(async (itemId: number) => {
    if (!activeBotId) return;
    const target = queuedItems.find((q) => q.id === itemId);
    const res = await steerBotQueueItem(activeBotId, itemId);
    if (res?.appliedMode === 'queued_front') {
      chatOutboxStore.updateBotItemByQueueId(activeBotId, itemId, { appliedMode: 'queued_front' }, target?.clientMsgId);
      onToast?.(translate(lang, 'queueDegradedHint'));
    } else {
      chatOutboxStore.markBotItemAcceptedDurablePendingByQueueId(activeBotId, itemId, res?.messageId, target?.clientMsgId);
    }
    return res;
  }, [activeBotId, lang, onToast, queuedItems]);
  const handleEditQueueItem = useCallback(async (itemId: number, text: string) => {
    if (!activeBotId) return;
    const target = queuedItems.find((q) => q.id === itemId);
    await updateBotQueueItem(activeBotId, itemId, text);
    chatOutboxStore.updateBotItemByQueueId(activeBotId, itemId, { text }, target?.clientMsgId);
  }, [activeBotId, queuedItems]);
  const handleDeleteQueueItem = useCallback(async (itemId: number) => {
    if (!activeBotId) return;
    const target = queuedItems.find((q) => q.id === itemId);
    await deleteBotQueueItem(activeBotId, itemId);
    chatOutboxStore.removeBotItemByQueueId(activeBotId, itemId, target?.clientMsgId);
  }, [activeBotId, queuedItems]);
  const handleOpenWakeup = useCallback((initialPrompt: string, initialMode: 'dep' | 'timer' = 'dep') => { if (!activeBotId) return; setWakeupModal({ initialPrompt, initialMode }); }, [activeBotId]);
  const handleFireWakeup = useCallback(async (id: string) => { if (!activeBotId) return; await fireWakeupNow(id); try { const list = await listWakeups({ targetKind: 'bot', targetId: activeBotId, status: 'pending' }); onWakeupsChange?.('bot', activeBotId, list); } catch {} }, [activeBotId, onWakeupsChange]);
  const handleCancelWakeup = useCallback(async (id: string) => { if (!activeBotId) return; await cancelWakeup(id); try { const list = await listWakeups({ targetKind: 'bot', targetId: activeBotId, status: 'pending' }); onWakeupsChange?.('bot', activeBotId, list); } catch {} }, [activeBotId, onWakeupsChange]);
  const handleJumpWakeupTarget = useCallback((kind: string, id: string) => { if (kind === 'task') { onInspectTask?.(id); } else { onSelectBot?.(id); } }, [onInspectTask, onSelectBot]);
  const handleWakeupCreated = useCallback((wakeup: DeferredWakeup, firedImmediately?: boolean) => { if (!activeBotId) return; if (draftKey && wakeupModal?.initialPrompt) { chatDraftStore.setText(draftKey, ''); } if (!firedImmediately) { const next = [...pendingWakeups.filter((w) => w.id !== wakeup.id), wakeup]; onWakeupsChange?.('bot', activeBotId, next); } void listWakeups({ targetKind: 'bot', targetId: activeBotId, status: 'pending' }).then((list) => onWakeupsChange?.('bot', activeBotId, list)).catch(() => {}); }, [activeBotId, draftKey, onWakeupsChange, pendingWakeups, wakeupModal?.initialPrompt]); const effectiveFallbackCacheTtlSec = activeBot?.sessionContext?.fallbackTtlSec && activeBot.sessionContext.fallbackTtlSec > 0 ? activeBot.sessionContext.fallbackTtlSec : fallbackCacheTtlSec; const effectiveContextWindowTokens = activeBot?.sessionContext?.contextWindowTokens && activeBot.sessionContext.contextWindowTokens > 0 ? activeBot.sessionContext.contextWindowTokens : contextWindowTokens; const headerSubBotSummary = useMemo(() => subBotHeaderSummary(tasks), [tasks]);
  const composerTopDock = useMemo(() => !inDesktopSidebar && activeBot && onInspectTask && tasks.length > 0 ? (<Suspense fallback={null}><TaskStrip activeBotId={activeBot.id} bots={bots} tasks={tasks} takeovers={takeovers} desktopTargets={desktopTargets} nodes={nodes} selfDeviceName={selfDeviceName} lang={lang} onInspectTask={onInspectTask} onOpenDesktopTarget={onOpenDesktopTarget} /></Suspense>) : null, [inDesktopSidebar, activeBot, onInspectTask, onOpenDesktopTarget, bots, tasks, takeovers, desktopTargets, nodes, selfDeviceName, lang]); const latestVisibleMessage = useMemo(() => findLatestVisibleMessage(projectedMessages), [projectedMessages]); const hasPendingInteraction = useMemo(() => hasPendingInteractionForBot({ botId: activeBotId, sessionId: activeBot?.session?.id || activeBot?.session?.sessionId, messages: projectedMessages, latestVisibleMessage, approvals, questions, secrets, takeovers }), [activeBotId, activeBot?.session?.id, activeBot?.session?.sessionId, projectedMessages, latestVisibleMessage, approvals, questions, secrets, takeovers]); const handleCancelReply = useCallback(() => setReplyTo(null), []); const handleRestoreReply = useCallback((r: MessageReplyTo) => setReplyTo((cur) => cur ?? r), []);
  return (
    <div id={inDesktopSidebar ? 'deskChatView' : 'chatView'} className={`main-pane${inDesktopSidebar ? ' desk-chat-pane' : ' view-pane'}`} hidden={inDesktopSidebar ? false : hidden} aria-hidden={inDesktopSidebar ? false : viewState !== 'active'} data-view-state={inDesktopSidebar ? 'active' : viewState} data-view-dir={inDesktopSidebar ? undefined : viewDir} data-view-anim={inDesktopSidebar ? '0' : viewAnim ? '1' : '0'} data-bot-scope={botAccentStyle ? '' : undefined} style={botAccentStyle}>
      <ChatHeader resolvedUiMode={resolvedUiMode} inDesktopSidebar={inDesktopSidebar} bots={bots} activeBot={activeBot} tasks={tasks} takeovers={takeovers} desktopTargets={desktopTargets} nodes={nodes} selfDeviceName={selfDeviceName} activeDeskTarget={activeDeskTarget} deskOpen={deskOpen} hasUnreadLatestStage={hasUnreadLatestStage} subBotSummary={headerSubBotSummary} lang={lang} onOpenMenu={onOpenMenu} onToggleDesktop={onToggleDesktop} onOpenStage={onOpenStage} onOpenDesktopTarget={onOpenDesktopTarget} onSwitchBackLocal={onSwitchBackLocal} onResolveTakeover={onResolveTakeover} detailOpen={detailOpen} onOpenDetail={onOpenDetail} onOpenBotInfo={onOpenBotInfo} onSelectBot={onSelectBot} onCloseDesktopChat={onCloseDesktopChat} onBackFromDesktop={onBackFromDesktop} searchOpen={searchOpen} onToggleSearch={canSearch ? (searchOpen ? closeSearch : openSearch) : undefined} />

      {canSearch && searchOpen && activeBot && (<Suspense fallback={null}><ChatSearchBar lang={lang} bots={bots} activeBot={activeBot} messages={projectedMessages} canLoadAround={serverSupportsPagination} inputRef={searchInputRef} onQueryChange={setSearchQuery} onJump={jumpToMessage} onClose={closeSearch} /></Suspense>)}
      {!inDesktopSidebar && offlinePrimaryHosts && offlinePrimaryHosts.length > 0 && (
        <Suspense fallback={null}>
          <PrimaryHostOfflineBanner
            alerts={offlinePrimaryHosts}
            lang={lang}
            onOpenDevices={onOpenDevicesSettings}
          />
        </Suspense>
      )}
      {!inDesktopSidebar && systemAlerts && systemAlerts.length > 0 && (
        <Suspense fallback={null}>
          <SystemAlertsBanner
            alerts={systemAlerts}
            lang={lang}
            onOpenAlert={onOpenSystemAlert}
            onDismissAlert={onDismissSystemAlert}
          />
        </Suspense>
      )}
      {!inDesktopSidebar && onConfirmTravelTz && onDismissTravelTz && shouldPromptTravelTimezone(settings?.defaultTimezone, detectedTimezone, dismissedTzPairs) && (
        <Suspense fallback={null}>
          <TravelTimezoneBanner
            defaultTimezone={settings?.defaultTimezone}
            detectedTimezone={detectedTimezone}
            deviceUtcOffsetSec={deviceUtcOffsetSec}
            routineTimezones={settings?.routineTimezones}
            dismissedPairs={dismissedTzPairs}
            lang={lang}
            saving={tzSwitching}
            onConfirm={onConfirmTravelTz}
            onDismiss={onDismissTravelTz}
          />
        </Suspense>
      )}

      <div className="main-split">
        <div ref={chatColRef} className={`chat-col${dragging ? ' dragging' : ''}`} onClick={handleChatColClick} onDragEnter={(e) => { if (!activeBot || isComposerAttachmentDrag(e.dataTransfer) || !hasTransferFiles(e.dataTransfer)) return; e.preventDefault(); dragDepthRef.current += 1; setDragging(true); }} onDragOver={(e) => { if (!activeBot || isComposerAttachmentDrag(e.dataTransfer) || !hasTransferFiles(e.dataTransfer)) return; e.preventDefault(); try { e.dataTransfer.dropEffect = 'copy'; } catch {} }} onDragLeave={() => { if (dragDepthRef.current <= 0) return; dragDepthRef.current -= 1; if (dragDepthRef.current === 0) setDragging(false); }} onDrop={(e) => { if (!activeBot || isComposerAttachmentDrag(e.dataTransfer) || !hasTransferFiles(e.dataTransfer)) return; e.preventDefault(); dragDepthRef.current = 0; setDragging(false); void extractDroppedFilesAsync(e.nativeEvent).then((files) => { if (files.length > 0) { uploadFilesRef.current?.(files); } }); }}>
          <ChatMessageList
            scrollRef={scrollRef} visible={isVisible} resolvedUiMode={resolvedUiMode} onScroll={handleScrollContainer} onLayoutSettled={handleLayoutSettled} inDesktopSidebar={inDesktopSidebar} bots={bots} botsById={botsById} activeBot={activeBot} messages={projectedMessages} messagesLoading={messagesLoading} showSyncIndicator={showSyncIndicator} pagination={pagination} unreadDividerMsgId={unreadDividerMsgId} serverSupportsLiveTurnAnchor={serverSupportsLiveTurnAnchor} tasks={tasks} tasksMap={tasksMap} ripples={ripples} taskToolMap={taskToolMap} takeovers={takeovers} desktopTargets={desktopTargets} nodes={nodes} selfDeviceName={selfDeviceName} timelineItems={timelineItems} seenIds={seenIds} approvals={approvals} questions={questions} secrets={secrets} updateStatus={updateStatus} onRestartUpdateNow={onRestartUpdateNow} onCancelUpdate={onCancelUpdate} liveTurn={liveTurnPropResolved} canUseTerminal={canUseTerminal} lang={lang} onOpenCreate={onOpenCreate} onOpenCollab={onOpenCollab} onOpenStageRef={onOpenStageRef} onOpenDesktopTarget={onOpenDesktopTarget} onInspectTask={onInspectTask} onInspectRipple={onInspectRipple} onCloseRipple={onCloseRipple} onPreviewImage={handlePreviewImage} onPreviewTextAttachment={setPreviewText} pinnedPaths={pinnedPaths} onTogglePinAttachment={onTogglePinAttachment} onReplyMessage={handleReplyMessage} onForwardMessage={bots.length > 1 ? handleForwardMessage : undefined} onStartMultiSelect={handleStartMultiSelect} onOpenMergedForward={setMergedDetailMsg} multiSelectMode={multiSelectMode} selectedMessageIds={selectedIds} onToggleSelectMessage={handleToggleSelectMessage} onRetryFailedMessage={onRetryFailedMessage} onDeleteFailedMessage={onDeleteFailedMessage} onJumpToMessage={jumpToMessage} onReplyApproval={onReplyApproval} onRespondCard={onRespondCard} onSelectNextStep={onSelectNextStep ? handleSelectNextStep : undefined} onReplyQuestion={onReplyQuestion} onRespondSecret={onRespondSecret} settings={settings} harnesses={harnesses} models={models} modelNames={modelNames} onLoadModels={onLoadModels} jumpRequest={jumpRequest}
            searchQuery={searchOpen ? searchQuery : ''} queuedItems={queuedItems} queuedCount={activeBot?.queued ?? 0} queueHeld={Boolean(activeBot?.queueHeld)} onResumeQueue={activeBotId ? handleResumeQueue : undefined} onSteerQueueItem={activeBotId ? handleSteerQueueItem : undefined} onEditQueueItem={activeBotId ? handleEditQueueItem : undefined} onDeleteQueueItem={activeBotId ? handleDeleteQueueItem : undefined} wakeups={pendingWakeups} onFireWakeup={activeBotId ? handleFireWakeup : undefined} onCancelWakeup={activeBotId ? handleCancelWakeup : undefined} onJumpWakeupTarget={handleJumpWakeupTarget}
          />
          <LiveTurnAutoScroll
            botId={activeBotId}
            enabled={!liveTurnPropResolved && (!hidden || inDesktopSidebar)}
            scrollRef={scrollRef}
            stickToBottomRef={stickToBottomRef}
            userScrolledAwayRef={userScrolledAwayRef}
            userTouchingRef={userTouchingRef}
            suppressAutoBottomUntilRef={suppressAutoBottomUntilRef}
            lastScrollHeightRef={lastScrollHeightRef}
            lastObservedScrollTopRef={lastObservedScrollTopRef}
          />

          {activeBot && (() => {
            const showJumpLatest = awayFromBottom || Boolean(pagination?.hasMoreAfter);
            const jumpBadgeCount = pagination?.hasMoreAfter ? detachedNewCount : newSinceAway;
            return (
              <button type="button" className={`jump-latest${showJumpLatest ? ' show' : ''}`} aria-hidden={!showJumpLatest} tabIndex={showJumpLatest ? 0 : -1} aria-label={jumpBadgeCount > 0 ? t('jumpToLatestNew', { count: jumpBadgeCount }) : t('jumpToLatest')} title={t('jumpToLatest')} onClick={jumpToLatest}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M12 5v14M6 13l6 6 6-6" /></svg>{jumpBadgeCount > 0 && (<span className="jump-latest-badge">{jumpBadgeCount > 99 ? '99+' : jumpBadgeCount}</span>)}</button>
            );
          })()}

          {multiSelectMode ? (
            <div ref={composerWrapRef} className="composer-wrap">
              <div className="multiselect-bar" data-testid="chat.multiselect.bar" role="toolbar" aria-label={t('msgMultiSelect')}>
                <div className="multiselect-bar-left">
                  <button
                    type="button"
                    className="multiselect-bar-btn ghost"
                    data-testid="chat.multiselect.cancel"
                    onClick={exitMultiSelect}
                  >
                    {t('cancel')}
                  </button>
                  <span className="multiselect-bar-count" data-testid="chat.multiselect.count">
                    {t('msgMultiSelectedCount', { count: selectedMessagesChronological.length })}
                  </span>
                </div>
                <div className="multiselect-bar-actions">
                  <button
                    type="button"
                    className="multiselect-bar-btn secondary"
                    data-testid="chat.multiselect.copy"
                    disabled={selectedMessagesChronological.length === 0}
                    onClick={handleMultiSelectCopy}
                  >
                    {t('copy')}
                  </button>
                  <button
                    type="button"
                    className="multiselect-bar-btn primary"
                    data-testid="chat.multiselect.forward"
                    disabled={selectedMessagesChronological.length === 0 || bots.length <= 1}
                    onClick={handleMultiSelectForward}
                  >
                    {t('msgForward')}
                  </button>
                </div>
              </div>
            </div>
          ) : (
            <ChatComposerController
              draftKey={draftKey} resolvedUiMode={resolvedUiMode} scopeId={activeBotId} uploadBotId={activeBotId} acBotId={activeBotId} pasteEnabled={!hidden && Boolean(activeBotId) && (inDesktopSidebar || !deskOpen)} pasteMode="chat" optimisticClear topDock={composerTopDock} latestVisibleMessage={latestVisibleMessage} hasPendingInteraction={hasPendingInteraction} onDismissComposerPrediction={onDismissComposerPrediction} onOpenModelsSettings={onOpenModelsSettings} running={Boolean(activeBot?.busy || activeBot?.compacting)} supportsSteer={Boolean(activeBot?.supportsSteer)} queueHeld={Boolean(activeBot?.queueHeld)} queuedCount={activeBot?.queued ?? 0} queuedItems={queuedItems} defaultRunningSendMode={settings?.defaultRunningSendMode} onResumeQueue={activeBotId ? handleResumeQueue : undefined} onSteerQueueItem={activeBotId ? handleSteerQueueItem : undefined} onEditQueueItem={activeBotId ? handleEditQueueItem : undefined} onDeleteQueueItem={activeBotId ? handleDeleteQueueItem : undefined} onOpenWakeup={activeBotId ? handleOpenWakeup : undefined} composerWrapRef={composerWrapRef} inputRef={inputRef} uploadFilesRef={uploadFilesRef} inDesktopSidebar={inDesktopSidebar} activeBot={activeBot} settings={settings} harnesses={effectiveHarnesses} models={models} modelNames={modelNames} lang={lang} dragging={dragging}
              fallbackCacheTtlSec={effectiveFallbackCacheTtlSec} contextWindowTokens={effectiveContextWindowTokens} availableModes={availableModes} currentMode={currentMode} modeBusy={modeBusy} canChangeMode={Boolean(onChangePermissionMode)} pendingInsert={pendingInsert} onConsumePendingInsert={onConsumePendingInsert} onSetDragging={setDragging} onBeforeSend={handleBeforeSend} onSendMessage={onSendMessage} replyTo={replyTo} onCancelReply={handleCancelReply} onRestoreReply={handleRestoreReply} onInterrupt={onInterrupt} onSwitchMode={switchMode} onLoadModels={onLoadModels} onUpdateBotRuntime={onUpdateBotRuntime} onToast={onToast} onComposerResize={syncComposerHeight}
            />
          )}
          {dragging && (<div className="chat-drop-overlay" aria-hidden="true"><span>{t('dropFilesHint')}</span></div>)}
        </div>
      </div>
      {forwardDialog && activeBotId && (<Suspense fallback={null}><ForwardMessageModal open sourceBotId={activeBotId} sourceBotName={activeBot?.name || activeBotId} messages={forwardDialog.messages} merged={forwardDialog.merged} bots={bots} lang={lang} onClose={() => setForwardDialog(null)} onSelectTarget={handleSelectForwardTarget} /></Suspense>)}
      {mergedDetailMsg && (<Suspense fallback={null}><MergedForwardDetailModal open message={mergedDetailMsg} bots={bots} canUseTerminal={canUseTerminal} lang={lang} onClose={() => setMergedDetailMsg(null)} onCopyAll={(text) => { void navigator.clipboard?.writeText(text).catch(() => {}); onToast?.(t('copied')); }} onPreviewImage={handlePreviewImage} onPreviewTextAttachment={setPreviewText} onOpenStageRef={onOpenStageRef} /></Suspense>)}
      {wakeupModal && activeBotId && (<Suspense fallback={null}><WakeupModal open targetKind="bot" targetId={activeBotId} bots={bots} tasksMap={tasksMap} initialPrompt={wakeupModal.initialPrompt} initialMode={wakeupModal.initialMode} lang={lang} onClose={() => setWakeupModal(null)} onCreated={handleWakeupCreated} /></Suspense>)}
      {previewText && (<Suspense fallback={null}><TextAttachmentPreviewModal target={{ kind: 'media', media: previewText }} lang={lang} onClose={() => setPreviewText(null)} /></Suspense>)}
      {lightboxState && (<Suspense fallback={null}><ImageLightbox items={lightboxState.items} initialIndex={lightboxState.index} lang={lang} onClose={() => setLightboxState(null)} onForwardMessage={bots.length > 1 ? handleForwardFromLightbox : undefined} /></Suspense>)}
    </div>
  );
};
function isChatFrozen(props: ChatViewProps): boolean { return props.hidden || (!props.inDesktopSidebar && props.deskOpen); } export const ChatView = React.memo(ChatViewInner, (prev, next) => { const prevFrozen = isChatFrozen(prev); const nextFrozen = isChatFrozen(next); if (prevFrozen && nextFrozen) return true; if (prevFrozen !== nextFrozen) return false; return shallowPropsEqual(prev, next); });
