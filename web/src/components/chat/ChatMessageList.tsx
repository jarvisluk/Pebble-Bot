import React, { Suspense, lazy, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  BotTask,
  ChatMessage,
  DeferredWakeup,
  DesktopTarget,
  HarnessInfo,
  NodeInfo,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  QueuedItem,
  ResolvedLang,
  ResolvedUIMode,
  Ripple,
  SecretRespondPayload,
  SettingsData,
  StageRef,
  TakeoverRequest,
  UpdateStatus,
} from '../../types';
import { ensureI18nNamespaces, translate } from '../../lib/i18n';
import { bubbleExpandStore, useExpandedLongBubbles } from '../../lib/bubbleExpandStore';
import type { LiveTurnState } from '../../lib/liveTurn';
import { useLiveTurn, useLiveTurnMeta, type LiveTurnMeta } from '../../lib/liveTurnStore';
import { useTaskToolsMap } from '../../lib/taskStreamStore';
import { prefersReducedMotion } from '../../lib/reducedMotion';
import { botColor, formatStamp, parseIsoMs } from '../../lib/theme';
import {
  computeDisplayableAgentReplyFlags,
  computeUserMessageStatusesFromEntries,
  computeVisibleUserStatusFlags,
  filterUnpersistedQueuedItems,
  filterUserQueuedItems,
  findLiveTurnInsertIndex,
  groupTimelineOverlays,
  liveTurnHasOutput,
  resolveCollabGroupStatus,
  resolveUserMessageStatusGroupKey,
  type CollabGroupStatus,
  type TimelineEntry,
  type TimelineOverlayItem,
} from '../../lib/chatTimeline';
import {
  findBackgroundActivityGroupForMessage,
  groupBackgroundActivityStream,
  isBackgroundActivityExpanded,
  toggleBackgroundActivityExpanded,
  type ChatDisplayEntry,
  type ChatStreamInputItem,
} from '../../lib/chatBackgroundActivity';
import {
  DEFAULT_VIRTUAL_GAP_PX,
  MAIN_MIN_VIRTUALIZE_COUNT,
  SIDEBAR_MIN_VIRTUALIZE_COUNT,
  buildPrefixOffsets,
  computeHeightChangeScrollDelta,
  computeJumpScrollTop,
  computeVirtualWindow,
  estimateVirtualItemHeightRaw,
  findIndexAtOffset,
  updatePrefixOffsetsFrom,
} from '../../lib/chatVirtualWindow';
import {
  LIVE_TURN_ITEM_META,
  classifyBgActivityMeta,
  classifyOverlayMeta,
  classifyTimelineEntryMeta,
  extraGapPxForTier,
  resolveChatGapTier,
  type ChatGapTier,
  type ChatStreamItemMeta,
  type ChatVisualTier,
} from '../../lib/chatSpacing';
import { computePrependScrollTop, type BotPaginationState } from '../../lib/chatPagination';
const ApprovalCard = lazy(() =>
  import('../ApprovalCard').then((m) => ({ default: m.ApprovalCard }))
);
import { UpgradeInlineStatusCard } from '../UpgradeStatusBar';
import { isUpgradeApplying } from '../../lib/workspaceAuth';
import { BotAvatar } from '../BotAvatar';
const QuestionCard = lazy(() =>
  import('../QuestionCard').then((m) => ({ default: m.QuestionCard }))
);
const SecretRequestCard = lazy(() =>
  Promise.all([import('../SecretRequestCard'), ensureI18nNamespaces(['vault'])]).then(([m]) => ({ default: m.SecretRequestCard }))
);
import { isCrossBotTask, isSubBotLive, isSubBotRunning, resolveSubtaskMessageOrigin, type SubtaskMessageOrigin } from '../../lib/tasks';
const loadLiveTurnCard = () => import('./LiveTurnCard').then((m) => ({ default: m.LiveTurnCard }));
const LiveTurnCard = lazy(loadLiveTurnCard);
import type { MessageContextMenuState } from './MessageContextMenu';
const MessageContextMenu = lazy(() =>
  import('./MessageContextMenu').then((m) => ({ default: m.MessageContextMenu }))
);
import { BackgroundActivityRow } from './BackgroundActivityRow';
import { CollabRow, MessageRow } from './MessageRow';
const QueuedTray = lazy(() =>
  Promise.all([import('./QueuedTray'), ensureI18nNamespaces(['settings'])]).then(([m]) => ({ default: m.QueuedTray }))
);
const SubBotCard = lazy(() =>
  Promise.all([import('./SubBotCard'), ensureI18nNamespaces(['tasks'])]).then(([m]) => ({ default: m.SubBotCard }))
);
import { useSearchHighlight } from './useSearchHighlight';

const EMPTY_TASKS: BotTask[] = [];
const EMPTY_TASKS_MAP: Record<string, BotTask[]> = {};
const EMPTY_RIPPLES: Ripple[] = [];
const EMPTY_TASK_TOOL_MAP: Record<string, string> = {};
const EMPTY_QUEUED_ITEMS: QueuedItem[] = [];
const EMPTY_WAKEUPS: DeferredWakeup[] = [];
const EMPTY_OVERLAY_PLAN = {
  byRenderIndex: new Map<number, never[]>(),
  trailing: [] as never[],
};

export type { TimelineEntry };

interface ChatMessageListProps {
  scrollRef: React.RefObject<HTMLDivElement | null>;
  visible?: boolean;
  onScroll?: () => void;
  onLayoutSettled?: () => void;
  inDesktopSidebar: boolean;
  bots: BotStatus[];
  botsById?: Record<string, BotStatus>;
  activeBot?: BotStatus;
  messages: ChatMessage[];
  messagesLoading?: boolean;
  showSyncIndicator?: boolean;
  pagination?: BotPaginationState;
  unreadDividerMsgId?: string | null;
  serverSupportsLiveTurnAnchor?: boolean;
  tasks?: BotTask[];
  tasksMap?: Record<string, BotTask[]>;
  ripples?: Ripple[];
  taskToolMap?: Record<string, string>;
  takeovers?: TakeoverRequest[];
  desktopTargets?: DesktopTarget[];
  nodes?: NodeInfo[];
  selfDeviceName?: string;
  timelineItems: TimelineEntry[];
  seenIds: Set<string>;
  approvals: PendingApproval[];
  questions: PendingQuestion[];
  secrets: PendingSecretRequest[];
  updateStatus?: UpdateStatus | null;
  onRestartUpdateNow?: () => Promise<void>;
  onCancelUpdate?: () => Promise<void>;
  resolvedUiMode?: ResolvedUIMode;
  liveTurn?: LiveTurnState;
  canUseTerminal?: boolean;
  lang: ResolvedLang;
  onOpenCreate: () => void;
  onOpenCollab?: (peerId: string) => void;
  onOpenStageRef?: (ref: StageRef) => void;
  onOpenDesktopTarget?: (target: string, botId?: string) => void;
  onInspectTask?: (taskId: string) => void;
  onInspectRipple?: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
  onPreviewImage: (media: import('../../types').MessageMedia) => void;
  onPreviewTextAttachment?: (media: import('../../types').MessageMedia) => void;
  pinnedPaths?: ReadonlySet<string>;
  onTogglePinAttachment?: (file: import('../../types').MessageMedia, isPinned: boolean) => void;
  onReplyMessage?: (msg: ChatMessage, quote?: string) => void;
  onForwardMessage?: (msg: ChatMessage) => void;
  onStartMultiSelect?: (msg: ChatMessage) => void;
  onOpenMergedForward?: (msg: ChatMessage) => void;
  multiSelectMode?: boolean;
  selectedMessageIds?: ReadonlySet<string>;
  onToggleSelectMessage?: (msg: ChatMessage, shiftKey: boolean) => void;
  onRetryFailedMessage?: (msg: ChatMessage) => void;
  onDeleteFailedMessage?: (msg: ChatMessage) => void;
  onJumpToMessage?: (messageId: string) => void;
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
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  jumpRequest?: { id: string; seq: number; align?: 'center' | 'start'; flash?: boolean } | null;
  searchQuery?: string;
  queuedItems?: QueuedItem[];
  queuedCount?: number;
  queueHeld?: boolean;
  onResumeQueue?: () => Promise<void>;
  onSteerQueueItem?: (itemId: number) => Promise<{ appliedMode?: string } | void>;
  onEditQueueItem?: (itemId: number, text: string) => Promise<void>;
  onDeleteQueueItem?: (itemId: number) => Promise<void>;
  wakeups?: DeferredWakeup[];
  onFireWakeup?: (id: string) => Promise<void>;
  onCancelWakeup?: (id: string) => Promise<void>;
  onJumpWakeupTarget?: (kind: string, id: string) => void;
}

interface RenderEntry {
  entry: TimelineEntry;
  key: string;
  vrole: 'me' | 'bot' | 'sys';
  origIdx: number;
}

interface LiveTurnSlotProps {
  botId?: string;
  liveTurnOverride?: LiveTurnState;
  bots: BotStatus[];
  waiting: boolean;
  showThinking: boolean;
  lang: ResolvedLang;
  expanded: boolean;
  onToggle: () => void;
}

const LiveTurnSlot: React.FC<LiveTurnSlotProps> = React.memo(({
  botId,
  liveTurnOverride,
  bots,
  waiting,
  showThinking,
  lang,
  expanded,
  onToggle,
}) => {
  useEffect(() => {
    const win = window as Window & {
      requestIdleCallback?: (cb: () => void, opts?: { timeout?: number }) => number;
      cancelIdleCallback?: (id: number) => void;
    };
    if (typeof win.requestIdleCallback === 'function') {
      const id = win.requestIdleCallback(() => {
        void loadLiveTurnCard();
      }, { timeout: 2500 });
      return () => { win.cancelIdleCallback?.(id); };
    }
    const timer = window.setTimeout(() => {
      void loadLiveTurnCard();
    }, 800);
    return () => { window.clearTimeout(timer); };
  }, []);
  const storeLiveTurn = useLiveTurn(liveTurnOverride ? undefined : botId);
  const resolved = liveTurnOverride ?? storeLiveTurn;
  if (!resolved) return null;
  return (
    <Suspense fallback={null}>
      <LiveTurnCard
        liveTurn={resolved}
        botId={botId}
        bots={bots}
        waiting={waiting}
        showThinking={showThinking}
        lang={lang}
        expanded={expanded}
        onToggle={onToggle}
      />
    </Suspense>
  );
});

const ChatMessageListInner: React.FC<ChatMessageListProps> = ({
  scrollRef,
  visible = true,
  onScroll,
  onLayoutSettled,
  inDesktopSidebar,
  bots,
  botsById,
  activeBot,
  messages,
  messagesLoading = false,
  showSyncIndicator = false,
  pagination,
  unreadDividerMsgId = null,
  serverSupportsLiveTurnAnchor = false,
  tasks = EMPTY_TASKS,
  tasksMap = EMPTY_TASKS_MAP,
  ripples = EMPTY_RIPPLES,
  taskToolMap,
  takeovers,
  desktopTargets,
  nodes,
  selfDeviceName,
  timelineItems,
  seenIds,
  approvals,
  questions,
  secrets,
  resolvedUiMode,
  liveTurn,
  canUseTerminal = false,
  lang,
  onOpenCreate,
  onOpenCollab,
  onOpenStageRef,
  onOpenDesktopTarget,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
  onPreviewImage,
  onPreviewTextAttachment,
  pinnedPaths,
  onTogglePinAttachment,
  onReplyMessage,
  onForwardMessage,
  onStartMultiSelect,
  onOpenMergedForward,
  multiSelectMode = false,
  selectedMessageIds,
  onToggleSelectMessage,
  onRetryFailedMessage,
  onDeleteFailedMessage,
  onJumpToMessage,
  onReplyApproval,
  updateStatus,
  onRestartUpdateNow,
  onCancelUpdate,
  onRespondCard,
  onSelectNextStep,
  onReplyQuestion,
  onRespondSecret,
  settings,
  harnesses,
  models,
  modelNames,
  onLoadModels,
  jumpRequest,
  searchQuery = '',
  queuedItems = EMPTY_QUEUED_ITEMS,
  queuedCount = 0,
  queueHeld = false,
  onResumeQueue,
  onSteerQueueItem,
  onEditQueueItem,
  onDeleteQueueItem,
  wakeups = EMPTY_WAKEUPS,
  onFireWakeup,
  onCancelWakeup,
  onJumpWakeupTarget,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const minVirtualizeCount = inDesktopSidebar ? SIDEBAR_MIN_VIRTUALIZE_COUNT : MAIN_MIN_VIRTUALIZE_COUNT;
  const [expandedTurns, setExpandedTurns] = useState<Record<string, boolean>>({});
  const [expandedReplies, setExpandedReplies] = useState<Record<string, boolean>>({});
  const [expandedCollabs, setExpandedCollabs] = useState<Record<string, boolean>>({});
  const [expandedBgGroups, setExpandedBgGroups] = useState<Record<string, boolean>>({});
  const expandedLongBubbles = useExpandedLongBubbles();
  const bgGroupKeyByCollabIdRef = useRef<Map<string, string>>(new Map());
  const [ctxMenu, setCtxMenu] = useState<MessageContextMenuState | null>(null);
  const [pinnedIndex, setPinnedIndex] = useState<number | null>(null);
  const [measureRev, setMeasureRev] = useState(0);
  const [scrollState, setScrollState] = useState<{ scrollTop: number; viewportHeight: number; atBottom: boolean }>({
    scrollTop: 0,
    viewportHeight: 720,
    atBottom: true,
  });

  const threadRef = useRef<HTMLDivElement>(null);
  const lastFlashedElRef = useRef<HTMLElement | null>(null);
  const heightCacheRef = useRef<Map<string, number>>(new Map());
  const overlayHeightCacheRef = useRef<Map<string, number>>(new Map());
  const observedElsRef = useRef<Map<string, HTMLDivElement>>(new Map());
  const elMetaRef = useRef<WeakMap<Element, { kind: 'row' | 'overlay'; key: string; idx: number }>>(new WeakMap());
  const roRef = useRef<ResizeObserver | null>(null);
  const measureRafRef = useRef(0);
  const scrollSyncRafRef = useRef(0);
  const scrollStateRef = useRef(scrollState);
  scrollStateRef.current = scrollState;

  const seamlessFinalIdsRef = useRef<Set<string>>(new Set());
  const pendingCarryoverRef = useRef<{ botId: string; sessionId?: string; turn?: number; prevCount: number } | null>(
    null
  );
  const prevLiveRef = useRef<{
    botId: string;
    turnId: string;
    sessionId?: string;
    turn?: number;
    hasVisibleOutput: boolean;
    prevCount: number;
    prevLastAssistantId?: string;
  } | null>(null);

  const storeLiveMeta = useLiveTurnMeta(liveTurn ? undefined : activeBot?.id);
  const searchLiveTurn = useLiveTurn(searchQuery && !liveTurn ? activeBot?.id : undefined);
  const storeTaskToolMap = useTaskToolsMap();
  const effectiveTaskToolMap = taskToolMap ?? storeTaskToolMap;
  const liveMeta = useMemo<LiveTurnMeta | undefined>(() => {
    if (!liveTurn) return storeLiveMeta;
    return {
      turnId: liveTurn.turnId || '',
      sessionId: liveTurn.sessionId,
      turn: liveTurn.turn,
      startedAt: liveTurn.startedAt ?? 0,
      afterMessageId: liveTurn.afterMessageId,
      hasOutput: liveTurnHasOutput(liveTurn),
    };
  }, [liveTurn, storeLiveMeta]);
  const liveKey = liveMeta ? liveMeta.turnId || `${activeBot?.id || ''}:live` : '';
  const liveExpanded = Boolean(liveKey && expandedTurns[liveKey]);
  const handleToggleLiveTurn = useCallback(() => {
    if (!liveKey) return;
    setExpandedTurns((prev) => ({ ...prev, [liveKey]: !prev[liveKey] }));
  }, [liveKey]);
  const handleToggleReply = useCallback((id: string) => {
    heightCacheRef.current.delete(id);
    setExpandedReplies((prev) => ({ ...prev, [id]: !prev[id] }));
    setMeasureRev((v) => v + 1);
  }, []);
  const handleToggleCollab = useCallback((id: string) => {
    heightCacheRef.current.delete(id);
    const parentBgKey = bgGroupKeyByCollabIdRef.current.get(id);
    if (parentBgKey) {
      heightCacheRef.current.delete(parentBgKey);
    }
    setExpandedCollabs((prev) => ({ ...prev, [id]: !prev[id] }));
    setMeasureRev((v) => v + 1);
  }, []);
  const handleToggleBgGroup = useCallback((groupKey: string) => {
    heightCacheRef.current.delete(groupKey);
    setExpandedBgGroups((prev) => toggleBackgroundActivityExpanded(prev, groupKey));
    setMeasureRev((v) => v + 1);
  }, []);
  const handleToggleLongBubble = useCallback((id: string) => {
    heightCacheRef.current.delete(id);
    bubbleExpandStore.toggle(id);
    setMeasureRev((v) => v + 1);
  }, []);

  const prevExpandedLongBubblesRef = useRef(expandedLongBubbles);
  if (prevExpandedLongBubblesRef.current !== expandedLongBubbles) {
    const prev = prevExpandedLongBubblesRef.current;
    const cache = heightCacheRef.current;
    for (const k in expandedLongBubbles) {
      if (Boolean(prev[k]) !== Boolean(expandedLongBubbles[k])) {
        cache.delete(k);
      }
    }
    for (const k in prev) {
      if (Boolean(prev[k]) !== Boolean(expandedLongBubbles[k])) {
        cache.delete(k);
      }
    }
    prevExpandedLongBubblesRef.current = expandedLongBubbles;
  }

  useEffect(() => {
    heightCacheRef.current.clear();
    overlayHeightCacheRef.current.clear();
    setExpandedCollabs({});
    setExpandedBgGroups({});
    setPinnedIndex(null);
    const sc = scrollRef.current;
    const nextState = {
      scrollTop: sc?.scrollTop ?? 0,
      viewportHeight: sc?.clientHeight || 720,
      atBottom: true,
    };
    scrollStateRef.current = nextState;
    setScrollState(nextState);
  }, [activeBot?.id, scrollRef]);

  const showToolsFlag = !resolvedUiMode || Boolean(resolvedUiMode.chatFlags?.tools ?? true);
  const showThinkingFlag = !resolvedUiMode || Boolean(resolvedUiMode.chatFlags?.thinking ?? true);
  const showSubagentsFlag = !resolvedUiMode || Boolean(resolvedUiMode.chatFlags?.subagents ?? true);
  const isDetachedHistory = Boolean(pagination?.hasMoreAfter);

  const taskById = useMemo(() => {
    const map = new Map<string, BotTask>();
    for (const tk of tasks) map.set(tk.id, tk);
    return map;
  }, [tasks]);
  const rippleById = useMemo(() => {
    const map = new Map<string, Ripple>();
    for (const rp of ripples) map.set(rp.id, rp);
    return map;
  }, [ripples]);
  const botById = useMemo(() => {
    const map = new Map<string, BotStatus>();
    for (const b of bots) map.set(b.id, b);
    return map;
  }, [bots]);

  const { baseRenderEntries, collabEntries, lastCollabIdByPeer } = useMemo(() => {
    const len = timelineItems.length;
    if (len === 0) {
      return {
        baseRenderEntries: [] as RenderEntry[],
        collabEntries: [] as Array<Extract<TimelineEntry, { kind: 'collab' }>>,
        lastCollabIdByPeer: new Map<string, string>(),
      };
    }
    let hasAgentReply = false;
    for (let i = 0; i < len; i += 1) {
      const entry = timelineItems[i];
      if (entry.kind === 'msg' && entry.msg.role === 'agent_reply') {
        hasAgentReply = true;
        break;
      }
    }
    const agentReplyFlags = hasAgentReply ? computeDisplayableAgentReplyFlags(timelineItems) : null;
    const out: RenderEntry[] = [];
    const collabs: Array<Extract<TimelineEntry, { kind: 'collab' }>> = [];
    const lastByPeer = new Map<string, string>();
    for (let i = 0; i < len; i += 1) {
      const entry = timelineItems[i];
      if (
        entry.kind === 'msg' &&
        (entry.msg.role === 'internal' ||
          (entry.msg.role === 'agent_reply' && agentReplyFlags?.[i] !== 1))
      ) {
        continue;
      }
      if (entry.kind === 'collab') {
        collabs.push(entry);
        lastByPeer.set(entry.peerId, entry.id);
      }
      const key =
        entry.kind === 'collab'
          ? entry.id
          : entry.msg.role === 'user' && entry.msg.clientMsgId
            ? entry.msg.clientMsgId
            : entry.msg.id;
      const vrole: 'me' | 'bot' | 'sys' =
        entry.kind === 'collab'
          ? 'bot'
          : entry.msg.role === 'user'
            ? 'me'
            : entry.msg.role === 'assistant' ||
                entry.msg.role === 'agent_reply' ||
                entry.msg.role === 'stage' ||
                entry.msg.role === 'card' ||
                Boolean(entry.msg.card)
              ? 'bot'
              : 'sys';
      out.push({ entry, key, vrole, origIdx: i });
    }
    return { baseRenderEntries: out, collabEntries: collabs, lastCollabIdByPeer: lastByPeer };
  }, [timelineItems]);

  const collabStatusById = useMemo(() => {
    const map = new Map<string, CollabGroupStatus>();
    if (collabEntries.length === 0) return map;
    const botId = activeBot?.id || '';
    const lookup = botsById ?? botById;
    for (let i = 0; i < collabEntries.length; i += 1) {
      const entry = collabEntries[i];
      const isLast = lastCollabIdByPeer.get(entry.peerId) === entry.id;
      map.set(entry.id, resolveCollabGroupStatus(botId, entry, isLast, tasksMap, lookup));
    }
    return map;
  }, [activeBot?.id, collabEntries, lastCollabIdByPeer, tasksMap, botsById, botById]);

  const prevPrependTrackRef = useRef<{
    botId: string;
    firstKey: string;
    count: number;
    scrollHeight: number;
    scrollTop: number;
  }>({ botId: '', firstKey: '', count: 0, scrollHeight: 0, scrollTop: 0 });

  const messagesIndex = useMemo(() => {
    const stageTaskIds = new Set<string>();
    const msgById = new Map<string, ChatMessage>();
    let hasNonInternal = false;
    for (let i = 0; i < messages.length; i += 1) {
      const m = messages[i];
      msgById.set(m.id, m);
      if (!hasNonInternal && m.role !== 'internal') {
        hasNonInternal = true;
      }
      if (m.role === 'stage' && m.stage?.kind === 'task' && m.stage.taskId) {
        stageTaskIds.add(m.stage.taskId);
      }
    }
    return { stageTaskIds, msgById, hasNonInternal };
  }, [messages]);
  const { stageTaskIds, msgById } = messagesIndex;
  const trailingLiveTasks = useMemo(
    () => tasks.filter((tk) => !tk.rippleId && !isCrossBotTask(tk) && isSubBotLive(tk.status, tk.stalledAt) && !stageTaskIds.has(tk.id)),
    [tasks, stageTaskIds]
  );
  const userQueuedItems = useMemo(
    () => filterUnpersistedQueuedItems(filterUserQueuedItems(queuedItems), messages),
    [queuedItems, messages]
  );
  const effectiveQueuedCount =
    queuedItems.length === 0
      ? Math.max(0, Math.floor((queuedCount || activeBot?.queued || 0) || 0))
      : userQueuedItems.length;
  const hasInlineLive = Boolean(liveMeta && !activeBot?.compacting);
  const hasInlineFallbackBusy = Boolean(!hasInlineLive && !activeBot?.compacting && activeBot?.busy);
  const liveSessionId = liveMeta?.sessionId;
  const liveTurnNum = liveMeta?.turn;
  const liveStartedAt = liveMeta?.startedAt ?? 0;
  const liveAfterMessageId = liveMeta?.afterMessageId;
  const liveInsertIdx = useMemo(() => {
    if (hasInlineLive) {
      return findLiveTurnInsertIndex(
        timelineItems,
        liveSessionId,
        liveTurnNum,
        effectiveQueuedCount,
        liveStartedAt,
        liveAfterMessageId,
        { deterministicAnchor: serverSupportsLiveTurnAnchor },
      );
    }
    return timelineItems.length;
  }, [hasInlineLive, liveSessionId, liveTurnNum, effectiveQueuedCount, liveStartedAt, liveAfterMessageId, serverSupportsLiveTurnAnchor, timelineItems]);

  const liveMeasureKey = hasInlineLive
    ? `live:${liveKey}`
    : hasInlineFallbackBusy && activeBot
      ? `live-fallback:${activeBot.id}`
      : '';

  type WebOverlayPayload =
    | { kind: 'approval'; approval: PendingApproval }
    | { kind: 'question'; question: PendingQuestion }
    | { kind: 'secret'; secret: PendingSecretRequest };

  const seenOverlayTaskIdsRef = useRef<Set<string>>(new Set());
  useEffect(() => {
    seenOverlayTaskIdsRef.current.clear();
  }, [activeBot?.id]);

  const baseUnreadDividerIdx = useMemo(() => {
    if (!unreadDividerMsgId || baseRenderEntries.length === 0) return -1;
    for (let i = 0; i < baseRenderEntries.length; i += 1) {
      const entry = baseRenderEntries[i].entry;
      if (entry.kind === 'msg') {
        if (entry.msg.id === unreadDividerMsgId) return i;
      } else if (entry.items.some((it) => it.id === unreadDividerMsgId)) {
        return i;
      }
    }
    return -1;
  }, [baseRenderEntries, unreadDividerMsgId]);

  const mappedBaseLiveInsertIdx = useMemo(() => {
    let lo = 0;
    let hi = baseRenderEntries.length;
    while (lo < hi) {
      const mid = (lo + hi) >>> 1;
      if (baseRenderEntries[mid].origIdx < liveInsertIdx) {
        lo = mid + 1;
      } else {
        hi = mid;
      }
    }
    return lo;
  }, [baseRenderEntries, liveInsertIdx]);

  const blockingOverlayItems = useMemo(() => {
    if (approvals.length === 0 && questions.length === 0 && secrets.length === 0) {
      return [] as Array<TimelineOverlayItem<WebOverlayPayload>>;
    }
    const items: Array<TimelineOverlayItem<WebOverlayPayload>> = [];
    for (const apr of approvals) {
      items.push({ key: `apr-${apr.id}`, createdAt: apr.createdAt, isBlockingPrompt: true, payload: { kind: 'approval', approval: apr } });
    }
    for (const q of questions) {
      items.push({ key: `q-${q.id}`, createdAt: q.createdAt, isBlockingPrompt: true, payload: { kind: 'question', question: q } });
    }
    for (const sec of secrets) {
      items.push({ key: `sec-${sec.id}`, createdAt: sec.createdAt, isBlockingPrompt: true, payload: { kind: 'secret', secret: sec } });
    }
    return items;
  }, [approvals, questions, secrets]);

  const baseBlockingOverlayPlan = useMemo(() => {
    if (blockingOverlayItems.length === 0) {
      return EMPTY_OVERLAY_PLAN as {
        byRenderIndex: Map<number, Array<TimelineOverlayItem<WebOverlayPayload>>>;
        trailing: Array<TimelineOverlayItem<WebOverlayPayload>>;
      };
    }
    return groupTimelineOverlays(timelineItems, baseRenderEntries, 0, blockingOverlayItems);
  }, [timelineItems, baseRenderEntries, blockingOverlayItems]);

  const baseLiveTaskOverlayPlan = useMemo(() => {
    if (isDetachedHistory || trailingLiveTasks.length === 0) {
      return EMPTY_OVERLAY_PLAN as {
        byRenderIndex: Map<number, Array<TimelineOverlayItem<BotTask>>>;
        trailing: Array<TimelineOverlayItem<BotTask>>;
      };
    }
    const items: Array<TimelineOverlayItem<BotTask>> = [];
    for (const tk of trailingLiveTasks) {
      seenOverlayTaskIdsRef.current.add(tk.id);
      items.push({ key: `live-task-${tk.id}`, createdAt: tk.createdAt, isBlockingPrompt: false, payload: tk });
    }
    return groupTimelineOverlays(timelineItems, baseRenderEntries, 0, items);
  }, [isDetachedHistory, trailingLiveTasks, timelineItems, baseRenderEntries]);

  const renderEntries = useMemo<ChatDisplayEntry[]>(() => {
    if (baseRenderEntries.length === 0 && baseLiveTaskOverlayPlan.trailing.length === 0) {
      return [];
    }
    const flatItems: ChatStreamInputItem[] = [];
    const boundaryBeforeIndices = new Set<number>();
    const hasLive = Boolean(liveMeasureKey && !isDetachedHistory);

    for (let i = 0; i < baseRenderEntries.length; i += 1) {
      const hasBoundaryHere =
        i === baseUnreadDividerIdx ||
        (hasLive && (i === mappedBaseLiveInsertIdx || (i === 0 && mappedBaseLiveInsertIdx < 0))) ||
        (!isDetachedHistory && (baseBlockingOverlayPlan.byRenderIndex.get(i)?.length ?? 0) > 0);
      if (hasBoundaryHere) {
        boundaryBeforeIndices.add(flatItems.length);
      }
      const anchoredTasks = baseLiveTaskOverlayPlan.byRenderIndex.get(i);
      if (anchoredTasks && anchoredTasks.length > 0) {
        const slotOrigIdx = baseRenderEntries[i].origIdx;
        for (let k = 0; k < anchoredTasks.length; k += 1) {
          const tk = anchoredTasks[k].payload;
          flatItems.push({
            kind: 'live_task',
            task: tk,
            key: `live-task-${tk.id}`,
            vrole: 'bot',
            origIdx: slotOrigIdx,
          });
        }
      }
      const base = baseRenderEntries[i];
      flatItems.push({
        kind: 'entry',
        entry: base.entry,
        key: base.key,
        vrole: base.vrole,
        origIdx: base.origIdx,
      });
    }

    if (baseLiveTaskOverlayPlan.trailing.length > 0) {
      const hasTrailingBoundary =
        (hasLive && mappedBaseLiveInsertIdx >= baseRenderEntries.length) ||
        (!isDetachedHistory && Boolean(activeBot?.compacting));
      if (hasTrailingBoundary) {
        boundaryBeforeIndices.add(flatItems.length);
      }
      const tailOrigIdx = timelineItems.length;
      for (let k = 0; k < baseLiveTaskOverlayPlan.trailing.length; k += 1) {
        const tk = baseLiveTaskOverlayPlan.trailing[k].payload;
        flatItems.push({
          kind: 'live_task',
          task: tk,
          key: `live-task-${tk.id}`,
          vrole: 'bot',
          origIdx: tailOrigIdx,
        });
      }
    }

    return groupBackgroundActivityStream(flatItems, {
      taskById,
      rippleById,
      collabStatusById,
      showTools: showToolsFlag,
      showSubagents: showSubagentsFlag,
      boundaryBeforeIndices,
    });
  }, [
    baseRenderEntries,
    baseLiveTaskOverlayPlan,
    baseBlockingOverlayPlan,
    baseUnreadDividerIdx,
    mappedBaseLiveInsertIdx,
    liveMeasureKey,
    isDetachedHistory,
    activeBot?.compacting,
    timelineItems.length,
    taskById,
    rippleById,
    collabStatusById,
    showToolsFlag,
    showSubagentsFlag,
  ]);

  const renderEntriesMeta = useMemo(() => {
    const len = renderEntries.length;
    const bgGroupKeyByCollabId = new Map<string, string>();
    const showStampFlags = new Array<boolean>(len);
    let unreadDividerRenderIdx = -1;
    let prevTs = 0;
    for (let i = 0; i < len; i += 1) {
      const item = renderEntries[i];
      if (item.kind === 'bg_activity') {
        for (let k = 0; k < item.items.length; k += 1) {
          const child = item.items[k].item;
          if (child.kind === 'entry' && child.entry.kind === 'collab') {
            bgGroupKeyByCollabId.set(child.entry.id, item.key);
          }
        }
        if (unreadDividerRenderIdx === -1 && unreadDividerMsgId && item.messageIds.includes(unreadDividerMsgId)) {
          unreadDividerRenderIdx = i;
        }
      } else if (unreadDividerRenderIdx === -1 && unreadDividerMsgId && item.kind === 'entry') {
        const entry = item.entry;
        if (entry.kind === 'msg') {
          if (entry.msg.id === unreadDividerMsgId) {
            unreadDividerRenderIdx = i;
          }
        } else if (entry.items.some((it) => it.id === unreadDividerMsgId)) {
          unreadDividerRenderIdx = i;
        }
      }
      const stampSource =
        item.kind === 'bg_activity'
          ? item.createdAt
          : item.kind === 'live_task'
            ? item.task.createdAt
            : item.entry.kind === 'collab'
              ? item.entry.createdAt
              : item.entry.msg.createdAt;
      const ts = parseIsoMs(stampSource) || 0;
      showStampFlags[i] = !prevTs || ts - prevTs > 300000;
      prevTs = ts;
    }
    return { bgGroupKeyByCollabId, showStampFlags, unreadDividerRenderIdx };
  }, [renderEntries, unreadDividerMsgId]);
  const { bgGroupKeyByCollabId, showStampFlags, unreadDividerRenderIdx } = renderEntriesMeta;
  bgGroupKeyByCollabIdRef.current = bgGroupKeyByCollabId;

  const mappedLiveInsertIdx = useMemo(() => {
    let lo = 0;
    let hi = renderEntries.length;
    while (lo < hi) {
      const mid = (lo + hi) >>> 1;
      if (renderEntries[mid].origIdx < liveInsertIdx) {
        lo = mid + 1;
      } else {
        hi = mid;
      }
    }
    return lo;
  }, [renderEntries, liveInsertIdx]);

  const rawOverlayPlan = useMemo(() => {
    if (blockingOverlayItems.length === 0) {
      return EMPTY_OVERLAY_PLAN as {
        byRenderIndex: Map<number, Array<TimelineOverlayItem<WebOverlayPayload>>>;
        trailing: Array<TimelineOverlayItem<WebOverlayPayload>>;
      };
    }
    return groupTimelineOverlays(timelineItems, renderEntries, 0, blockingOverlayItems);
  }, [timelineItems, renderEntries, blockingOverlayItems]);

  const spacingPlan = useMemo(() => {
    const len = renderEntries.length;
    const rowGaps = new Array<ChatGapTier>(len);
    const rowTiers = new Array<ChatVisualTier>(len);
    const liveGapByIdx = new Map<number, ChatGapTier>();
    const overlayMetaByKey = new Map<string, { gap: ChatGapTier; tier: ChatVisualTier }>();
    const isDetached = Boolean(pagination?.hasMoreAfter);
    const hasLive = Boolean(liveMeasureKey && !isDetached);
    let prevMeta: ChatStreamItemMeta | null = null;
    for (let i = 0; i < len; i += 1) {
      let hasBreakBefore = i === unreadDividerRenderIdx;
      const hasLiveHere = hasLive && (i === mappedLiveInsertIdx || (i === 0 && mappedLiveInsertIdx < 0));
      if (hasLiveHere) {
        liveGapByIdx.set(i, resolveChatGapTier(prevMeta, LIVE_TURN_ITEM_META, hasBreakBefore));
        prevMeta = LIVE_TURN_ITEM_META;
        hasBreakBefore = false;
      }
      const anchored = isDetached ? undefined : rawOverlayPlan.byRenderIndex.get(i);
      if (anchored && anchored.length > 0) {
        for (let k = 0; k < anchored.length; k += 1) {
          const ov = anchored[k];
          const ovMeta = classifyOverlayMeta(ov.payload.kind);
          overlayMetaByKey.set(ov.key, {
            gap: resolveChatGapTier(prevMeta, ovMeta, hasBreakBefore),
            tier: ovMeta.tier,
          });
          prevMeta = ovMeta;
          hasBreakBefore = false;
        }
      }
      const item = renderEntries[i];
      let entryMeta: ChatStreamItemMeta;
      if (item.kind === 'bg_activity') {
        const firstChild = item.items[0]?.item;
        const firstMsg =
          firstChild?.kind === 'entry'
            ? firstChild.entry.kind === 'collab'
              ? firstChild.entry.items[0]
              : firstChild.entry.msg
            : undefined;
        entryMeta = classifyBgActivityMeta(firstMsg?.turn, firstMsg?.sessionId);
      } else if (item.kind === 'live_task') {
        entryMeta = classifyOverlayMeta('task', item.task);
      } else {
        entryMeta = classifyTimelineEntryMeta(item.entry, taskById, rippleById);
      }
      rowTiers[i] = entryMeta.tier;
      rowGaps[i] = resolveChatGapTier(prevMeta, entryMeta, hasBreakBefore || showStampFlags[i]);
      prevMeta = entryMeta;
    }
    let trailingLiveGap: ChatGapTier = 'tight';
    if (hasLive && mappedLiveInsertIdx >= len) {
      trailingLiveGap = resolveChatGapTier(prevMeta, LIVE_TURN_ITEM_META, false);
      prevMeta = LIVE_TURN_ITEM_META;
    }
    if (!isDetached && activeBot?.compacting) {
      prevMeta = LIVE_TURN_ITEM_META;
    }
    const trailingOverlays = !isDetached
      ? rawOverlayPlan.trailing.map((ov) => {
          const ovMeta = classifyOverlayMeta(ov.payload.kind);
          const gap = resolveChatGapTier(prevMeta, ovMeta, false);
          prevMeta = ovMeta;
          return { gap, tier: ovMeta.tier };
        })
      : [];
    return { rowGaps, rowTiers, liveGapByIdx, overlayMetaByKey, trailingLiveGap, trailingOverlays };
  }, [renderEntries, taskById, rippleById, showStampFlags, unreadDividerRenderIdx, rawOverlayPlan, liveMeasureKey, mappedLiveInsertIdx, pagination?.hasMoreAfter, activeBot?.compacting]);

  const { itemHeights, rowBaseHeights } = useMemo(() => {
    void measureRev;
    const cache = heightCacheRef.current;
    const ovCache = overlayHeightCacheRef.current;
    const out = new Array<number>(renderEntries.length);
    const baseOut = new Array<number>(renderEntries.length);
    for (let i = 0; i < renderEntries.length; i += 1) {
      const item = renderEntries[i];
      let baseH: number;
      const measured = cache.get(item.key);
      if (measured !== undefined && measured > 0) {
        baseH = measured;
      } else {
        const extraGap = extraGapPxForTier(spacingPlan.rowGaps[i] ?? 'tight');
        if (item.kind === 'bg_activity') {
          const expanded = isBackgroundActivityExpanded(expandedBgGroups, item.key);
          baseH =
            (expanded
              ? 48 + item.items.length * 56 + (showStampFlags[i] ? 34 : 0)
              : 36 + (showStampFlags[i] ? 34 : 0)) + extraGap;
        } else if (item.kind === 'live_task') {
          baseH = 96 + (showStampFlags[i] ? 34 : 0) + extraGap;
        } else if (item.entry.kind === 'collab') {
          baseH =
            (expandedCollabs[item.key]
              ? 44 + item.entry.items.length * 88 + (showStampFlags[i] ? 34 : 0)
              : estimateVirtualItemHeightRaw(true, undefined, 0, 0, false, showStampFlags[i])) + extraGap;
        } else {
          const m = item.entry.msg;
          const promotedOverlayH =
            m.role === 'stage' && m.stage?.kind === 'task' && m.stage.taskId
              ? cache.get(`live-task-${m.stage.taskId}`) ?? ovCache.get(`live-task-${m.stage.taskId}`)
              : undefined;
          if (promotedOverlayH !== undefined && promotedOverlayH > 0) {
            baseH = promotedOverlayH + (showStampFlags[i] ? 34 : 0) + extraGap;
          } else {
            baseH =
              estimateVirtualItemHeightRaw(
                false,
                m.role,
                m.text?.length || 0,
                m.media?.length || 0,
                m.role === 'agent_reply' ? Boolean(expandedReplies[m.id]) : false,
                showStampFlags[i],
                m.role === 'assistant' || m.role === 'user' ? Boolean(expandedLongBubbles[item.key]) : false
              ) + extraGap;
          }
        }
      }
      baseOut[i] = baseH;
      let totalH = baseH;
      const anchored = rawOverlayPlan.byRenderIndex.get(i);
      if (anchored && anchored.length > 0) {
        for (let k = 0; k < anchored.length; k += 1) {
          const ovKey = anchored[k].key;
          const ovMetaGap = spacingPlan.overlayMetaByKey.get(ovKey)?.gap ?? 'tight';
          const ovH = ovCache.get(ovKey) ?? (96 + extraGapPxForTier(ovMetaGap));
          totalH += ovH + DEFAULT_VIRTUAL_GAP_PX;
        }
      }
      if (liveMeasureKey && (i === mappedLiveInsertIdx || (i === 0 && mappedLiveInsertIdx < 0))) {
        const liveGap = spacingPlan.liveGapByIdx.get(i) ?? 'tight';
        const liveH = ovCache.get(liveMeasureKey) ?? (64 + extraGapPxForTier(liveGap));
        totalH += liveH + DEFAULT_VIRTUAL_GAP_PX;
      }
      if (i === unreadDividerRenderIdx) {
        totalH += 36 + DEFAULT_VIRTUAL_GAP_PX;
      }
      out[i] = totalH;
    }
    return { itemHeights: out, rowBaseHeights: baseOut };
  }, [renderEntries, showStampFlags, expandedReplies, expandedCollabs, expandedBgGroups, expandedLongBubbles, rawOverlayPlan, liveMeasureKey, mappedLiveInsertIdx, unreadDividerRenderIdx, measureRev, spacingPlan]);

  const itemHeightsRef = useRef(itemHeights);
  const rowBaseHeightsRef = useRef(rowBaseHeights);
  const prevPrefixInputRef = useRef<{ heights: number[]; offsets: Float64Array } | null>(null);
  itemHeightsRef.current = itemHeights;
  rowBaseHeightsRef.current = rowBaseHeights;

  const prefixOffsets = useMemo(() => {
    const prev = prevPrefixInputRef.current;
    if (prev && prev.heights.length === itemHeights.length) {
      let firstDiff = itemHeights.length;
      for (let i = 0; i < itemHeights.length; i += 1) {
        if (prev.heights[i] !== itemHeights[i]) {
          firstDiff = i;
          break;
        }
      }
      const next = updatePrefixOffsetsFrom(prev.offsets, itemHeights, firstDiff);
      prevPrefixInputRef.current = { heights: itemHeights, offsets: next };
      return next;
    }
    const next = buildPrefixOffsets(itemHeights);
    prevPrefixInputRef.current = { heights: itemHeights, offsets: next };
    return next;
  }, [itemHeights]);

  const virtualWindow = useMemo(
    () =>
      computeVirtualWindow({
        heights: itemHeights,
        offsets: prefixOffsets,
        scrollTop: scrollState.scrollTop,
        viewportHeight: scrollState.viewportHeight,
        minVirtualizeCount,
        forceAll: Boolean(searchQuery.trim()),
        anchorBottom: scrollState.atBottom,
        pinnedIndex,
      }),
    [itemHeights, prefixOffsets, scrollState.scrollTop, scrollState.viewportHeight, scrollState.atBottom, minVirtualizeCount, searchQuery, pinnedIndex]
  );

  const virtualWindowRef = useRef(virtualWindow);
  virtualWindowRef.current = virtualWindow;

  useEffect(() => {
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver((entries) => {
      const sc = scrollRef.current;
      const cache = heightCacheRef.current;
      const ovCache = overlayHeightCacheRef.current;
      const baseHeights = rowBaseHeightsRef.current;
      const win = virtualWindowRef.current;
      const distFromBottom = sc ? sc.scrollHeight - sc.scrollTop - sc.clientHeight : 0;
      const stickToBottom = !sc || distFromBottom < 96;
      const firstVisibleIdx = sc ? findIndexAtOffset(win.offsets, sc.scrollTop) : 0;

      let anyChanged = false;
      let scrollDelta = 0;

      for (const entry of entries) {
        const el = entry.target as HTMLElement;
        const meta = elMetaRef.current.get(el);
        if (!meta) continue;
        const boxH = entry.borderBoxSize?.[0]?.blockSize ?? entry.contentRect?.height ?? 0;
        const measured = Math.round(boxH > 0 ? boxH : el.getBoundingClientRect().height);
        if (measured <= 0) continue;
        const targetCache = meta.kind === 'overlay' ? ovCache : cache;
        const fallbackPrev =
          meta.kind === 'overlay'
            ? (meta.key.startsWith('live:') || meta.key.startsWith('live-fallback:') ? 64 : 96)
            : (baseHeights[meta.idx] ?? measured);
        const prev = targetCache.get(meta.key) ?? fallbackPrev;
        if (Math.abs(measured - prev) >= 1) {
          targetCache.set(meta.key, measured);
          anyChanged = true;
          scrollDelta += computeHeightChangeScrollDelta({
            itemIndex: meta.idx,
            firstVisibleIndex: firstVisibleIdx,
            prevHeight: prev,
            nextHeight: measured,
            stickToBottom,
          });
        }
      }

      if (sc && Math.abs(scrollDelta) >= 1) {
        sc.scrollTop = Math.max(0, sc.scrollTop + scrollDelta);
      }

      if (anyChanged && !measureRafRef.current) {
        measureRafRef.current = window.requestAnimationFrame(() => {
          measureRafRef.current = 0;
          setMeasureRev((v) => v + 1);
        });
      }
    });
    roRef.current = ro;
    for (const el of observedElsRef.current.values()) {
      ro.observe(el);
    }
    return () => {
      ro.disconnect();
      roRef.current = null;
      if (measureRafRef.current) {
        window.cancelAnimationFrame(measureRafRef.current);
        measureRafRef.current = 0;
      }
    };
  }, [scrollRef]);

  useEffect(() => {
    const sc = scrollRef.current;
    if (!sc || typeof ResizeObserver === 'undefined') return;
    const syncVp = () => {
      if (sc.clientHeight <= 0) return;
      const vh = sc.clientHeight;
      if (Math.abs(vh - scrollStateRef.current.viewportHeight) >= 8) {
        setScrollState((prev) => ({ ...prev, viewportHeight: vh }));
      }
    };
    syncVp();
    const ro = new ResizeObserver(syncVp);
    ro.observe(sc);
    return () => ro.disconnect();
  }, [scrollRef, activeBot?.id]);

  const wasListVisibleRef = useRef(visible);
  useLayoutEffect(() => {
    const prevVisible = wasListVisibleRef.current;
    wasListVisibleRef.current = visible;
    if (!visible || prevVisible) return;
    const resyncAfterVisible = () => {
      const sc = scrollRef.current;
      if (!sc || sc.clientHeight <= 0) return;
      const top = sc.scrollTop;
      const vh = sc.clientHeight;
      const atBottom = sc.scrollHeight - top - vh < 96;
      const nextState = { scrollTop: top, viewportHeight: vh, atBottom };
      scrollStateRef.current = nextState;
      setScrollState(nextState);
      setMeasureRev((v) => v + 1);
    };
    resyncAfterVisible();
    const rafId = window.requestAnimationFrame(resyncAfterVisible);
    return () => window.cancelAnimationFrame(rafId);
  }, [visible, activeBot?.id, scrollRef]);

  useEffect(() => {
    return () => {
      if (scrollSyncRafRef.current) {
        window.cancelAnimationFrame(scrollSyncRafRef.current);
        scrollSyncRafRef.current = 0;
      }
    };
  }, []);

  const bindMeasuredRef = useCallback((kind: 'row' | 'overlay', key: string, idx: number, el: HTMLDivElement | null) => {
    const obsKey = `${kind}:${key}`;
    const prevEl = observedElsRef.current.get(obsKey);
    if (prevEl && prevEl !== el) {
      roRef.current?.unobserve(prevEl);
      observedElsRef.current.delete(obsKey);
    }
    if (el) {
      elMetaRef.current.set(el, { kind, key, idx });
      if (prevEl !== el) {
        observedElsRef.current.set(obsKey, el);
        roRef.current?.observe(el);
      }
    }
  }, []);

  const itemRefCallbacksRef = useRef<Map<string, { idx: number; cb: (el: HTMLDivElement | null) => void }>>(new Map());
  const getMeasuredRefCallback = useCallback((kind: 'row' | 'overlay', key: string, idx: number) => {
    const obsKey = `${kind}:${key}`;
    const existing = itemRefCallbacksRef.current.get(obsKey);
    if (existing) {
      existing.idx = idx;
      const curEl = observedElsRef.current.get(obsKey);
      if (curEl) {
        const meta = elMetaRef.current.get(curEl);
        if (meta && meta.idx !== idx) {
          meta.idx = idx;
        }
      }
      return existing.cb;
    }
    const created = {
      idx,
      cb: (el: HTMLDivElement | null) => {
        bindMeasuredRef(kind, key, created.idx, el);
        if (!el) {
          itemRefCallbacksRef.current.delete(obsKey);
        }
      },
    };
    itemRefCallbacksRef.current.set(obsKey, created);
    return created.cb;
  }, [bindMeasuredRef]);
  const getItemRefCallback = useCallback(
    (key: string, idx: number) => getMeasuredRefCallback('row', key, idx),
    [getMeasuredRefCallback]
  );
  const getOverlayRefCallback = useCallback(
    (key: string, idx: number) => getMeasuredRefCallback('overlay', key, idx),
    [getMeasuredRefCallback]
  );

  const handleListScroll = useCallback(() => {
    const scImmediate = scrollRef.current;
    if (scImmediate) {
      prevPrependTrackRef.current.scrollTop = scImmediate.scrollTop;
      prevPrependTrackRef.current.scrollHeight = scImmediate.scrollHeight;
    }
    onScroll?.();
    if (scrollSyncRafRef.current) return;
    scrollSyncRafRef.current = window.requestAnimationFrame(() => {
      scrollSyncRafRef.current = 0;
      const sc = scrollRef.current;
      if (!sc || sc.clientHeight <= 0) return;
      const top = sc.scrollTop;
      const vh = sc.clientHeight;
      const atBottom = sc.scrollHeight - top - vh < 96;
      const prev = scrollStateRef.current;
      if (
        atBottom !== prev.atBottom ||
        Math.abs(top - prev.scrollTop) >= 24 ||
        Math.abs(vh - prev.viewportHeight) >= 8
      ) {
        setScrollState({ scrollTop: top, viewportHeight: vh, atBottom });
      }
    });
  }, [onScroll, scrollRef]);

  useSearchHighlight(threadRef, searchQuery, [
    messages,
    expandedReplies,
    expandedCollabs,
    expandedBgGroups,
    virtualWindow.startIndex,
    virtualWindow.endIndex,
    searchQuery ? (liveTurn?.text ?? searchLiveTurn?.text ?? '') : '',
  ]);

  useEffect(() => {
    if (!jumpRequest) return;
    const { id, align = 'center', flash = true } = jumpRequest;
    const target = messages.find((m) => m.id === id);
    const containingBgGroup = flash ? findBackgroundActivityGroupForMessage(renderEntries, id) : null;
    if (containingBgGroup) {
      heightCacheRef.current.delete(containingBgGroup.key);
      setExpandedBgGroups((prev) =>
        prev[containingBgGroup.key] ? prev : { ...prev, [containingBgGroup.key]: true }
      );
    }
    if (flash && target?.role === 'agent_reply') {
      setExpandedReplies((prev) => (prev[id] ? prev : { ...prev, [id]: true }));
    } else if (flash && (target?.role === 'bot_out' || target?.role === 'bot_in')) {
      const collabEntry = baseRenderEntries.find(
        ({ entry }) => entry.kind === 'collab' && entry.items.some((item) => item.id === id)
      );
      if (collabEntry) {
        heightCacheRef.current.delete(collabEntry.key);
        setExpandedCollabs((prev) => (prev[collabEntry.key] ? prev : { ...prev, [collabEntry.key]: true }));
      }
    }
    const targetRenderIdx = renderEntries.findIndex((item) => {
      if (item.kind === 'bg_activity') return item.messageIds.includes(id);
      if (item.kind !== 'entry') return false;
      return item.entry.kind === 'msg'
        ? item.entry.msg.id === id
        : item.entry.items.some((it) => it.id === id);
    });
    let didPin = false;
    if (targetRenderIdx >= 0) {
      const win = virtualWindowRef.current;
      const sc = scrollRef.current;
      if (targetRenderIdx < win.startIndex || targetRenderIdx >= win.endIndex) {
        didPin = true;
        setPinnedIndex(targetRenderIdx);
        if (sc) {
          const jumpTop = align === 'start'
            ? (win.offsets[targetRenderIdx] ?? 0)
            : computeJumpScrollTop(win.offsets, itemHeightsRef.current, targetRenderIdx, sc.clientHeight);
          sc.scrollTop = jumpTop;
          setScrollState({ scrollTop: jumpTop, viewportHeight: sc.clientHeight || 720, atBottom: false });
        }
      }
    }
    let raf2 = 0;
    let timer = 0;
    const raf1 = window.requestAnimationFrame(() => {
      raf2 = window.requestAnimationFrame(() => {
        const sc = scrollRef.current;
        if (!sc) return;
        const sel = CSS.escape(id);
        const targetDivider = !flash && align === 'start' && unreadDividerMsgId === id
          ? sc.querySelector<HTMLElement>('[data-testid="chat.unreadDivider"]')
          : null;
        const el = targetDivider || sc.querySelector<HTMLElement>(`[data-mid="${sel}"], [data-mids~="${sel}"]`);
        if (!el) return;
        const reduce = prefersReducedMotion();
        el.scrollIntoView({ block: align === 'start' ? 'start' : 'center', behavior: !flash || reduce ? 'auto' : 'smooth' });
        if (flash) {
          if (lastFlashedElRef.current && lastFlashedElRef.current !== el) {
            lastFlashedElRef.current.classList.remove('hit-flash');
          }
          el.classList.remove('hit-flash');
          void el.offsetWidth;
          el.classList.add('hit-flash');
          lastFlashedElRef.current = el;
          timer = window.setTimeout(() => {
            el.classList.remove('hit-flash');
            if (lastFlashedElRef.current === el) lastFlashedElRef.current = null;
          }, 1700);
        }
        if (didPin) setPinnedIndex(null);
      });
    });
    return () => {
      window.cancelAnimationFrame(raf1);
      window.cancelAnimationFrame(raf2);
      window.clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jumpRequest?.seq]);

  useEffect(() => {
    const botId = activeBot?.id || '';
    const prev = prevLiveRef.current;
    if (liveMeta && botId) {
      const sameLive = Boolean(prev && prev.botId === botId && prev.turnId === liveKey);
      let latestAssistantId: string | undefined;
      if (!sameLive) {
        for (let i = messages.length - 1; i >= 0; i -= 1) {
          if (messages[i].role === 'assistant') {
            latestAssistantId = messages[i].id;
            break;
          }
        }
      }
      const hasVisibleOutput = liveMeta.hasOutput;
      prevLiveRef.current = {
        botId,
        turnId: liveKey,
        sessionId: liveMeta.sessionId,
        turn: liveMeta.turn,
        hasVisibleOutput,
        prevCount: sameLive && prev ? prev.prevCount : messages.length,
        prevLastAssistantId: sameLive && prev ? prev.prevLastAssistantId : latestAssistantId,
      };
      if (expandedTurns[liveKey]) {
        pendingCarryoverRef.current = {
          botId,
          sessionId: liveMeta.sessionId,
          turn: liveMeta.turn,
          prevCount: messages.length,
        };
      } else {
        pendingCarryoverRef.current = null;
      }
    } else if (prev && (!botId || prev.botId !== botId)) {
      prevLiveRef.current = null;
      pendingCarryoverRef.current = null;
    } else if (prev && !liveMeta) {
      if (prev.hasVisibleOutput && !activeBot?.compacting) {
        let matchedFinal: ChatMessage | undefined;
        for (let i = messages.length - 1; i >= 0; i -= 1) {
          const m = messages[i];
          if (m.role === 'system' || m.role === 'context_rotation') break;
          if (m.role === 'assistant') {
            if (m.id === prev.prevLastAssistantId) break;
            const sameTurn =
              typeof prev.turn === 'number' &&
              prev.turn > 0 &&
              m.turn === prev.turn &&
              (!prev.sessionId || m.sessionId === prev.sessionId);
            if (
              sameTurn ||
              (i >= prev.prevCount && (!prev.sessionId || !m.sessionId || m.sessionId === prev.sessionId))
            ) {
              matchedFinal = m;
            }
            break;
          }
        }
        if (matchedFinal) {
          seamlessFinalIdsRef.current.add(matchedFinal.id);
        }
        onLayoutSettled?.();
      }
      prevLiveRef.current = null;
    }
  }, [activeBot?.id, activeBot?.compacting, liveMeta, liveKey, expandedTurns, messages, onLayoutSettled]);

  useEffect(() => {
    const carry = pendingCarryoverRef.current;
    if (!carry || carry.botId !== activeBot?.id) return;
    for (let i = messages.length - 1; i >= 0; i -= 1) {
      const m = messages[i];
      if (m.role !== 'agent_reply' || !m.id) continue;
      const matchesTurn =
        Boolean(carry.sessionId && typeof carry.turn === 'number' && carry.turn > 0) &&
        m.sessionId === carry.sessionId &&
        m.turn === carry.turn;
      const isNewlyAppended = !liveMeta && i >= carry.prevCount;
      if (matchesTurn || isNewlyAppended) {
        setExpandedReplies((prev) => (prev[m.id] ? prev : { ...prev, [m.id]: true }));
        pendingCarryoverRef.current = null;
        break;
      }
      if (i < carry.prevCount) break;
    }
  }, [activeBot?.id, messages, liveMeta]);

  const hasLiveTurn = Boolean(liveMeta);
  const syncSeamlessFinalId = useMemo(() => {
    const prev = prevLiveRef.current;
    const botId = activeBot?.id || '';
    if (!prev || prev.botId !== botId || !prev.hasVisibleOutput || activeBot?.compacting) return undefined;
    if (hasLiveTurn && prev.turnId === liveKey) return undefined;
    for (let i = messages.length - 1; i >= 0; i -= 1) {
      const m = messages[i];
      if (m.role === 'system' || m.role === 'context_rotation') break;
      if (m.role === 'assistant') {
        if (m.id === prev.prevLastAssistantId) break;
        const sameTurn =
          typeof prev.turn === 'number' &&
          prev.turn > 0 &&
          m.turn === prev.turn &&
          (!prev.sessionId || m.sessionId === prev.sessionId);
        if (
          sameTurn ||
          (i >= prev.prevCount && (!prev.sessionId || !m.sessionId || m.sessionId === prev.sessionId))
        ) {
          return m.id;
        }
        break;
      }
    }
    return undefined;
  }, [activeBot?.id, activeBot?.compacting, hasLiveTurn, liveKey, messages]);

  const hasVisibleMessages = trailingLiveTasks.length > 0 || messagesIndex.hasNonInternal;
  const botBusy = Boolean(activeBot?.busy || activeBot?.compacting || liveMeta);
  const latestActiveAssistantId = useMemo(() => {
    if (botBusy) return null;
    for (let i = timelineItems.length - 1; i >= 0; i -= 1) {
      const entry = timelineItems[i];
      if (entry.kind !== 'msg') continue;
      if (entry.msg.role === 'user') return null;
      if (entry.msg.role === 'assistant') return entry.msg.id;
    }
    return null;
  }, [botBusy, timelineItems]);
  const liveStatusSession = (liveMeta?.sessionId || '').trim();
  const liveStatusTurn = liveMeta?.turn ?? 0;
  const liveStatusAfterId = (liveMeta?.afterMessageId || '').trim();
  const hasLiveStatusMeta = Boolean(liveMeta && !activeBot?.compacting);
  const userMessageStatuses = useMemo(
    () =>
      computeUserMessageStatusesFromEntries(timelineItems, {
        botBusy: Boolean(activeBot?.busy || liveMeta),
        botCompacting: Boolean(activeBot?.compacting),
        liveTurn: hasLiveStatusMeta
          ? { sessionId: liveStatusSession, turn: liveStatusTurn, afterMessageId: liveStatusAfterId }
          : null,
      }),
    [timelineItems, activeBot?.busy, activeBot?.compacting, liveMeta, hasLiveStatusMeta, liveStatusSession, liveStatusTurn, liveStatusAfterId]
  );
  const hasInlineLiveSeparator = hasInlineLive || (hasInlineFallbackBusy && Boolean(activeBot));
  const showUserStatusFlags = useMemo(
    () =>
      computeVisibleUserStatusFlags(renderEntries.length, (idx) => {
        const item = renderEntries[idx];
        const hasOverlayBefore = (rawOverlayPlan.byRenderIndex.get(idx)?.length ?? 0) > 0;
        const hasLiveBefore =
          hasInlineLiveSeparator &&
          (idx === mappedLiveInsertIdx || (idx === 0 && mappedLiveInsertIdx < 0));
        if (item.kind !== 'entry' || item.entry.kind !== 'msg') {
          return {
            isUser: false,
            hasSeparatorBefore: hasOverlayBefore || hasLiveBefore || showStampFlags[idx],
          };
        }
        const m = item.entry.msg;
        if (m.role === 'agent_reply' && !showToolsFlag) {
          const isLegacyTextOnly = (!m.tools || !m.tools.some(Boolean)) && Boolean(m.text && m.text.trim());
          if (!isLegacyTextOnly) {
            return {
              isUser: false,
              hidden: true,
              hasSeparatorBefore: hasOverlayBefore || hasLiveBefore,
            };
          }
        }
        if (m.role === 'stage' && m.stage && !showSubagentsFlag) {
          const isSubCard =
            (m.stage.kind === 'task' && Boolean(m.stage.taskId)) ||
            (m.stage.kind === 'ripple' && Boolean(m.stage.rippleId));
          if (isSubCard) {
            return {
              isUser: false,
              hidden: true,
              hasSeparatorBefore: hasOverlayBefore || hasLiveBefore,
            };
          }
        }
        const hasSepBefore = hasOverlayBefore || hasLiveBefore || showStampFlags[idx];
        if (m.role !== 'user') {
          return { isUser: false, hasSeparatorBefore: hasSepBefore };
        }
        if (m.sendStatus === 'failed') {
          return { isUser: true, alwaysShow: true, hasSeparatorBefore: hasSepBefore };
        }
        return {
          isUser: true,
          statusKey: resolveUserMessageStatusGroupKey(m.sendStatus, m.appliedMode, userMessageStatuses.get(m.id)),
          hasSeparatorBefore: hasSepBefore,
        };
      }),
    [
      renderEntries,
      rawOverlayPlan,
      hasInlineLiveSeparator,
      mappedLiveInsertIdx,
      showStampFlags,
      showToolsFlag,
      showSubagentsFlag,
      userMessageStatuses,
    ]
  );

  const overlayPlan = useMemo(() => {
    const minIdx = virtualWindow.startIndex;
    if (minIdx <= 0 || rawOverlayPlan.byRenderIndex.size === 0) {
      return rawOverlayPlan;
    }
    let needsClamp = false;
    for (const slot of rawOverlayPlan.byRenderIndex.keys()) {
      if (slot < minIdx) {
        needsClamp = true;
        break;
      }
    }
    if (!needsClamp) return rawOverlayPlan;
    const byRenderIndex = new Map<number, Array<TimelineOverlayItem<WebOverlayPayload>>>();
    for (const [slot, items] of rawOverlayPlan.byRenderIndex.entries()) {
      if (slot >= minIdx) {
        const existing = byRenderIndex.get(slot);
        if (existing) existing.push(...items);
        else byRenderIndex.set(slot, [...items]);
      } else {
        for (const it of items) {
          if (!it.isBlockingPrompt) continue;
          const existing = byRenderIndex.get(minIdx);
          if (existing) existing.push(it);
          else byRenderIndex.set(minIdx, [it]);
        }
      }
    }
    return { byRenderIndex, trailing: rawOverlayPlan.trailing };
  }, [rawOverlayPlan, virtualWindow.startIndex]);

  const renderOverlayItem = (overlay: TimelineOverlayItem<WebOverlayPayload>) => {
    const p = overlay.payload;
    if (p.kind === 'approval') {
      return (
        <Suspense key={overlay.key} fallback={null}>
          <ApprovalCard approval={p.approval} lang={lang} onReply={onReplyApproval} />
        </Suspense>
      );
    }
    if (p.kind === 'question') {
      return (
        <Suspense key={overlay.key} fallback={null}>
          <QuestionCard question={p.question} lang={lang} onReply={onReplyQuestion} />
        </Suspense>
      );
    }
    return (
      <Suspense key={overlay.key} fallback={null}>
        <SecretRequestCard
          request={p.secret}
          bots={bots}
          lang={lang}
          showTaskOrigin
          onInspectTask={onInspectTask}
          onRespond={onRespondSecret}
        />
      </Suspense>
    );
  };

  const waitingHuman = approvals.length > 0 || questions.length > 0 || secrets.length > 0;

  const liveTurnEl = hasInlineLive ? (
    <LiveTurnSlot
      key={liveKey}
      botId={activeBot?.id}
      liveTurnOverride={liveTurn}
      bots={bots}
      waiting={waitingHuman}
      showThinking={showThinkingFlag}
      lang={lang}
      expanded={liveExpanded}
      onToggle={handleToggleLiveTurn}
    />
  ) : hasInlineFallbackBusy && activeBot ? (
    <div className="live">
      <BotAvatar id={activeBot.id} bots={bots} mood={waitingHuman ? 'wait' : 'think'} />
      <span className="shimmer">{t('processing')}</span>
    </div>
  ) : null;

  const activeBotColor = useMemo(() => (activeBot ? botColor(activeBot.id, bots) : undefined), [activeBot, bots]);

  const visibleRenderEntries = useMemo(
    () => renderEntries.slice(virtualWindow.startIndex, virtualWindow.endIndex),
    [renderEntries, virtualWindow.startIndex, virtualWindow.endIndex]
  );

  // Preserve scroll position stably when older messages are prepended at the top
  useLayoutEffect(() => {
    const sc = scrollRef.current;
    const botId = activeBot?.id || '';
    const firstKey = renderEntries[0]?.key || '';
    const count = renderEntries.length;
    const prev = prevPrependTrackRef.current;
    if (
      sc &&
      botId &&
      prev.botId === botId &&
      prev.firstKey &&
      prev.firstKey !== firstKey &&
      count > prev.count
    ) {
      let anchorMovedDown = false;
      for (let i = 1; i < Math.min(count, prev.count + 200); i += 1) {
        if (renderEntries[i]?.key === prev.firstKey) {
          anchorMovedDown = true;
          break;
        }
      }
      if (anchorMovedDown) {
        const nextTop = computePrependScrollTop(prev.scrollTop, prev.scrollHeight, sc.scrollHeight);
        if (Math.abs(nextTop - sc.scrollTop) >= 1) {
          sc.scrollTop = nextTop;
          const nextState = {
            scrollTop: nextTop,
            viewportHeight: sc.clientHeight || scrollStateRef.current.viewportHeight || 720,
            atBottom: false,
          };
          scrollStateRef.current = nextState;
          setScrollState(nextState);
        }
      }
    }
    prevPrependTrackRef.current = {
      botId,
      firstKey,
      count,
      scrollHeight: sc?.scrollHeight ?? 0,
      scrollTop: sc?.scrollTop ?? 0,
    };
  }, [activeBot?.id, renderEntries, scrollRef]);

  // Keep scroll pinned to bottom if new messages arrive while anchored at bottom
  useLayoutEffect(() => {
    const sc = scrollRef.current;
    if (!sc || !scrollStateRef.current.atBottom || pagination?.hasMoreAfter) return;
    if (sc.scrollHeight - sc.scrollTop - sc.clientHeight < 96) {
      sc.scrollTop = sc.scrollHeight;
    }
  }, [virtualWindow.startIndex, virtualWindow.endIndex, pagination?.hasMoreAfter, scrollRef]);

  const handleThreadContextMenu = useCallback(
    (e: React.MouseEvent<HTMLDivElement>) => {
      if (multiSelectMode) return;
      if (!onReplyMessage && !onForwardMessage && !onStartMultiSelect && !onRetryFailedMessage && !onDeleteFailedMessage && !onInspectTask && !onOpenStageRef) return;
      const target = e.target as HTMLElement | null;
      if (!target || target.closest('a, input, textarea, button, pre, code')) return;
      const rowEl = target.closest('[data-mid]') as HTMLElement | null;
      if (!rowEl) return;
      const mid = rowEl.getAttribute('data-mid') || '';
      const msg = msgById.get(mid);
      if (!msg || !['user', 'assistant', 'agent_reply'].includes(msg.role)) return;
      let selectedText = '';
      const sel = window.getSelection();
      if (sel && !sel.isCollapsed) {
        const anchorNode = sel.anchorNode;
        const focusNode = sel.focusNode;
        if (anchorNode && focusNode && rowEl.contains(anchorNode) && rowEl.contains(focusNode)) {
          selectedText = sel.toString().trim();
        }
      }
      if ((msg.sendStatus === 'sending' || msg.sendStatus === 'accepted_queued') && !(selectedText || msg.text || '').trim()) return;
      e.preventDefault();
      setCtxMenu({ msg, x: e.clientX, y: e.clientY, selectedText });
    },
    [msgById, multiSelectMode, onDeleteFailedMessage, onForwardMessage, onInspectTask, onOpenStageRef, onReplyMessage, onRetryFailedMessage, onStartMultiSelect]
  );

  const handleCloseCtxMenu = useCallback(() => setCtxMenu(null), []);
  const handleCopyText = useCallback((text: string) => {
    if (!text) return;
    void navigator.clipboard?.writeText(text).catch(() => {});
  }, []);
  const handleViewSubsession = useCallback(
    (origin: SubtaskMessageOrigin) => {
      if (onInspectTask) onInspectTask(origin.taskId);
      else onOpenStageRef?.(origin.stageRef);
    },
    [onInspectTask, onOpenStageRef]
  );
  const ctxMenuSubtaskOrigin = useMemo(() => {
    if (!ctxMenu) return null;
    const tid = ctxMenu.msg.stage?.taskId;
    return resolveSubtaskMessageOrigin(ctxMenu.msg, tid ? taskById.get(tid) : undefined);
  }, [ctxMenu, taskById]);

  const showTrailingLive = Boolean(!isDetachedHistory && liveTurnEl && mappedLiveInsertIdx >= virtualWindow.endIndex);

  return (
    <div ref={scrollRef} id={inDesktopSidebar ? undefined : 'scroll'} className="scroll" onScroll={handleListScroll}>
      <div
        ref={threadRef}
        id={inDesktopSidebar ? undefined : 'thread'}
        className="thread"
        onContextMenu={handleThreadContextMenu}
      >
        {!activeBot ? (
          <div className="hello">
            <h2>{t('emptyBotsTitle')}</h2>
            <p>{t('emptyBotsDesc')}</p>
            <div className="sugs">
              <button type="button" className="sug p" onClick={onOpenCreate}>
                <b>{t('createBotBtn')}</b>
                <span>{t('createBotBtnSub')}</span>
              </button>
            </div>
          </div>
        ) : !hasVisibleMessages &&
          !activeBot.busy &&
          !activeBot.compacting &&
          !liveMeta &&
          userQueuedItems.length === 0 &&
          effectiveQueuedCount <= 0 &&
          approvals.length === 0 &&
          questions.length === 0 &&
          secrets.length === 0 &&
          !queueHeld &&
          !wakeups.some((w) => !w.status || w.status === 'pending') ? (
          messagesLoading || Boolean(pagination?.loadingAround) ? (
            showSyncIndicator || Boolean(pagination?.loadingAround) ? (
              <div className="hello chat-loading" role="status" aria-live="polite">
                <span className="cset-spin" aria-hidden="true" />
                <span>{t('loading')}</span>
              </div>
            ) : (
              <div className="hello chat-loading" aria-hidden="true" />
            )
          ) : (
            <div className="hello">
              <BotAvatar id={activeBot.id} bots={bots} />
              <div className="hello-title">
                <h2>{activeBot.name}</h2>
                {activeBot.tag ? <span className="bot-tag">{activeBot.tag}</span> : null}
              </div>
              <p>{activeBot.description || activeBot.workspace}</p>
            </div>
          )
        ) : (
          <>
            {pagination?.loadingBefore && (
              <div className="chat-history-loader" role="status" aria-live="polite" data-testid="chat.loadingOlder">
                <span className="cset-spin" aria-hidden="true" />
                <span>{t('chatLoadingOlder')}</span>
              </div>
            )}
            {virtualWindow.topSpacerPx > 0 && (
              <div className="chat-virt-spacer" style={{ height: virtualWindow.topSpacerPx }} aria-hidden="true" />
            )}
            {visibleRenderEntries.map((item, localIdx) => {
              const globalIdx = virtualWindow.startIndex + localIdx;
              const unreadDividerBefore =
                globalIdx === unreadDividerRenderIdx ? (
                  <div className="unread-divider" role="separator" aria-label={t('chatUnreadDivider')} data-testid="chat.unreadDivider">
                    <span className="unread-divider-pill">{t('chatUnreadDivider')}</span>
                  </div>
                ) : null;
              const anchoredOverlays = isDetachedHistory ? undefined : overlayPlan.byRenderIndex.get(globalIdx);
              const overlaysBefore =
                anchoredOverlays && anchoredOverlays.length > 0
                  ? anchoredOverlays.map((ov) => {
                      const ovMeta = spacingPlan.overlayMetaByKey.get(ov.key);
                      return (
                        <div
                          key={ov.key}
                          className="chat-virt-item"
                          data-gap={ovMeta?.gap ?? 'normal'}
                          data-tier={ovMeta?.tier}
                          ref={getOverlayRefCallback(ov.key, globalIdx)}
                        >
                          {renderOverlayItem(ov)}
                        </div>
                      );
                    })
                  : null;
              const liveBefore =
                !isDetachedHistory &&
                liveTurnEl &&
                (globalIdx === mappedLiveInsertIdx ||
                  (localIdx === 0 && virtualWindow.startIndex === 0 && mappedLiveInsertIdx < 0))
                  ? (
                      <div
                        className="chat-virt-item"
                        data-gap={spacingPlan.liveGapByIdx.get(globalIdx) ?? 'normal'}
                        data-tier="L3"
                        ref={liveMeasureKey ? getOverlayRefCallback(liveMeasureKey, globalIdx) : undefined}
                      >
                        {liveTurnEl}
                      </div>
                    )
                  : null;
              const showStamp = showStampFlags[globalIdx];
              const rowGap = spacingPlan.rowGaps[globalIdx] ?? 'tight';
              const rowTier = spacingPlan.rowTiers[globalIdx];

              if (item.kind === 'bg_activity') {
                const freshClass = item.messageIds.some((mid) => !seenIds.has(mid)) ? ' fresh' : '';
                return (
                  <React.Fragment key={item.key}>
                    {unreadDividerBefore}
                    {liveBefore}
                    {overlaysBefore}
                    <div
                      className="chat-virt-item"
                      data-vrole={item.vrole}
                      data-gap={rowGap}
                      data-tier={rowTier}
                      ref={getItemRefCallback(item.key, globalIdx)}
                    >
                      <BackgroundActivityRow
                        group={item}
                        expanded={isBackgroundActivityExpanded(expandedBgGroups, item.key)}
                        showStamp={showStamp}
                        freshClass={freshClass}
                        activeBotId={activeBot.id}
                        activeBotName={activeBot.name || activeBot.id}
                        activeBotColor={activeBotColor}
                        bots={bots}
                        botsById={botsById}
                        botById={botById}
                        taskById={taskById}
                        rippleById={rippleById}
                        collabStatusById={collabStatusById}
                        expandedCollabs={expandedCollabs}
                        tasks={tasks}
                        taskToolMap={effectiveTaskToolMap}
                        takeovers={takeovers}
                        desktopTargets={desktopTargets}
                        nodes={nodes}
                        selfDeviceName={selfDeviceName}
                        resolvedUiMode={resolvedUiMode}
                        canUseTerminal={canUseTerminal}
                        lang={lang}
                        onToggleGroup={handleToggleBgGroup}
                        onToggleCollab={handleToggleCollab}
                        onToggleReply={handleToggleReply}
                        onPreviewImage={onPreviewImage}
                        onPreviewTextAttachment={onPreviewTextAttachment}
                        onOpenStageRef={onOpenStageRef}
                        onOpenDesktopTarget={onOpenDesktopTarget}
                        onInspectTask={onInspectTask}
                        onInspectRipple={onInspectRipple}
                        onCloseRipple={onCloseRipple}
                      />
                    </div>
                  </React.Fragment>
                );
              }

              if (item.kind === 'live_task') {
                const liveTaskStamp = showStamp && item.task.createdAt ? formatStamp(item.task.createdAt, lang) : '';
                return (
                  <React.Fragment key={item.key}>
                    {unreadDividerBefore}
                    {liveBefore}
                    {overlaysBefore}
                    <div
                      className="chat-virt-item"
                      data-vrole={item.vrole}
                      data-gap={rowGap}
                      data-tier={rowTier}
                      ref={getItemRefCallback(item.key, globalIdx)}
                    >
                      {liveTaskStamp ? <div className="stamp">{liveTaskStamp}</div> : null}
                      <div className="msg bot stage-jump-row">
                        <Suspense fallback={null}>
                          <SubBotCard
                            botId={activeBot.id}
                            bots={bots}
                            task={item.task}
                            tasks={EMPTY_TASKS}
                            takeovers={takeovers}
                            desktopTargets={desktopTargets}
                            nodes={nodes}
                            selfDeviceName={selfDeviceName}
                            liveTool={effectiveTaskToolMap[item.task.id] || ''}
                            lang={lang}
                            onOpenDesktopTarget={onOpenDesktopTarget}
                            onInspectTask={onInspectTask}
                            onInspectRipple={onInspectRipple}
                          />
                        </Suspense>
                      </div>
                    </div>
                  </React.Fragment>
                );
              }

              const entry = item.entry;
              if (entry.kind === 'collab') {
                const peerBot = botsById ? botsById[entry.peerId] : botById.get(entry.peerId);
                const peerName = peerBot?.name || entry.peerId || 'Bot';
                const freshClass = entry.items.some((it) => !seenIds.has(it.id)) ? ' fresh' : '';
                const midsAttr = entry.items.map((it) => it.id).join(' ');
                const collabStatus = collabStatusById.get(entry.id) ?? 'completed';
                return (
                  <React.Fragment key={item.key}>
                    {unreadDividerBefore}
                    {liveBefore}
                    {overlaysBefore}
                    <div
                      className="chat-virt-item"
                      data-vrole={item.vrole}
                      data-gap={rowGap}
                      data-tier={rowTier}
                      ref={getItemRefCallback(item.key, globalIdx)}
                    >
                      <CollabRow
                        id={entry.id}
                        activeBotId={activeBot.id}
                        activeBotName={activeBot.name || activeBot.id}
                        peerId={entry.peerId}
                        peerName={peerName}
                        bots={bots}
                        items={entry.items}
                        midsAttr={midsAttr}
                        status={collabStatus}
                        expanded={Boolean(expandedCollabs[entry.id])}
                        createdAt={entry.createdAt}
                        showStamp={showStamp}
                        freshClass={freshClass}
                        canUseTerminal={canUseTerminal}
                        lang={lang}
                        onToggle={handleToggleCollab}
                        onPreviewImage={onPreviewImage}
                        onPreviewTextAttachment={onPreviewTextAttachment}
                        onOpenStageRef={onOpenStageRef}
                      />
                    </div>
                  </React.Fragment>
                );
              }

              const m = entry.msg;
              const isStageRow = m.role === 'stage' && Boolean(m.stage);
              const isCardRow = Boolean(m.card && (m.role === 'card' || m.role === 'bot_out' || m.role === 'bot_in'));
              const isSubStageRow =
                isStageRow &&
                ((m.stage!.kind === 'task' && Boolean(m.stage!.taskId)) ||
                  (m.stage!.kind === 'ripple' && Boolean(m.stage!.rippleId)));
              const isRippleStageRow = isSubStageRow && m.stage!.kind === 'ripple';
              const isSubtaskAssistant = m.role === 'assistant' && m.stage?.kind === 'task' && Boolean(m.stage.taskId);
              const stageTask = (isSubStageRow || isSubtaskAssistant) && m.stage?.taskId ? taskById.get(m.stage.taskId) : undefined;
              const promotedFromOverlay = Boolean(isSubStageRow && m.stage?.taskId && seenOverlayTaskIdsRef.current.has(m.stage.taskId));
              const freshClass =
                m.id === syncSeamlessFinalId || seamlessFinalIdsRef.current.has(m.id) || seenIds.has(m.id) || promotedFromOverlay
                  ? ''
                  : ' fresh';
              const stageLiveTool = !isRippleStageRow && isSubStageRow && m.stage?.taskId && stageTask && isSubBotRunning(stageTask.status)
                ? (effectiveTaskToolMap[m.stage.taskId] || '')
                : undefined;
              const hasNextSteps = m.role === 'assistant' && Boolean(m.nextSteps);
              const isLatestActiveAssistant = hasNextSteps && m.id === latestActiveAssistantId;
              const forwardedBotName = m.forwardedFrom
                ? (botById.get(m.forwardedFrom.botId)?.name || m.forwardedFrom.botName || m.forwardedFrom.botId)
                : undefined;

              return (
                <React.Fragment key={item.key}>
                  {unreadDividerBefore}
                  {liveBefore}
                  {overlaysBefore}
                  <div
                    className="chat-virt-item"
                    data-vrole={item.vrole}
                    data-gap={rowGap}
                    data-tier={rowTier}
                    ref={getItemRefCallback(item.key, globalIdx)}
                  >
                    <MessageRow
                      msg={m}
                      showStamp={showStamp}
                      freshClass={freshClass}
                      activeBotId={activeBot.id}
                      activeBotName={activeBot.name}
                      activeBotColor={activeBotColor}
                      resolvedUiMode={resolvedUiMode}
                      canUseTerminal={canUseTerminal}
                      lang={lang}
                      isReplyOpen={m.role === 'agent_reply' ? Boolean(expandedReplies[m.id]) : false}
                      isBubbleExpanded={m.role === 'assistant' || m.role === 'user' ? Boolean(expandedLongBubbles[item.key]) : false}
                      onToggleBubbleExpand={handleToggleLongBubble}
                      userStatus={m.role === 'user' ? userMessageStatuses.get(m.id) : undefined}
                      showUserStatus={m.role === 'user' ? showUserStatusFlags[globalIdx] : undefined}
                      onToggleReply={handleToggleReply}
                      onPreviewImage={onPreviewImage}
                      onPreviewTextAttachment={onPreviewTextAttachment}
                      pinnedPaths={pinnedPaths}
                      onTogglePinAttachment={onTogglePinAttachment}
                      onReplyMessage={onReplyMessage}
                      onForwardMessage={onForwardMessage}
                      onStartMultiSelect={onStartMultiSelect}
                      onOpenMergedForward={onOpenMergedForward}
                      multiSelectMode={multiSelectMode}
                      isSelected={Boolean(multiSelectMode && selectedMessageIds?.has(m.id))}
                      onToggleSelect={onToggleSelectMessage}
                      onRetryFailedMessage={onRetryFailedMessage}
                      onJumpToMessage={onJumpToMessage}
                      onOpenStageRef={onOpenStageRef}
                      onOpenDesktopTarget={isSubStageRow ? onOpenDesktopTarget : undefined}
                      bots={isSubStageRow ? bots : undefined}
                      forwardedBotName={forwardedBotName}
                      stageTask={stageTask}
                      stageRipple={isSubStageRow && m.stage?.rippleId ? rippleById.get(m.stage.rippleId) : undefined}
                      tasks={isRippleStageRow ? tasks : undefined}
                      takeovers={isSubStageRow ? takeovers : undefined}
                      desktopTargets={isSubStageRow ? desktopTargets : undefined}
                      nodes={isSubStageRow ? nodes : undefined}
                      selfDeviceName={isSubStageRow ? selfDeviceName : undefined}
                      taskToolMap={isRippleStageRow ? effectiveTaskToolMap : undefined}
                      stageLiveTool={stageLiveTool}
                      onInspectTask={isSubStageRow ? onInspectTask : undefined}
                      onInspectRipple={isSubStageRow ? onInspectRipple : undefined}
                      onCloseRipple={isSubStageRow ? onCloseRipple : undefined}
                      onRespondCard={isCardRow ? onRespondCard : undefined}
                      isLatestActiveAssistant={isLatestActiveAssistant}
                      onSelectNextStep={hasNextSteps ? onSelectNextStep : undefined}
                      settings={isCardRow ? settings : undefined}
                      harnesses={isCardRow || Boolean(m.modelFallback) ? harnesses : undefined}
                      models={isCardRow || Boolean(m.modelFallback) ? models : undefined}
                      modelNames={isCardRow || Boolean(m.modelFallback) ? modelNames : undefined}
                      onLoadModels={isCardRow ? onLoadModels : undefined}
                    />
                  </div>
                </React.Fragment>
              );
            })}
            {virtualWindow.bottomSpacerPx > 0 && (
              <div className="chat-virt-spacer" style={{ height: virtualWindow.bottomSpacerPx }} aria-hidden="true" />
            )}
            {pagination?.loadingAfter && (
              <div className="chat-history-loader" role="status" aria-live="polite" data-testid="chat.loadingNewer">
                <span className="cset-spin" aria-hidden="true" />
                <span>{t('chatLoadingNewer')}</span>
              </div>
            )}
            {showTrailingLive ? (
              <div className="chat-virt-item" data-gap={spacingPlan.trailingLiveGap} data-tier="L3">
                {liveTurnEl}
              </div>
            ) : null}
            {!isDetachedHistory && activeBot.compacting && (
              <div className="live">
                <BotAvatar id={activeBot.id} bots={bots} />
                <span className="shimmer">{t('compactingContext')}</span>
              </div>
            )}
            {!isDetachedHistory &&
              overlayPlan.trailing.map((ov, idx) => {
                const ovMeta = spacingPlan.trailingOverlays[idx];
                return (
                  <div
                    key={ov.key}
                    className="chat-virt-item"
                    data-gap={ovMeta?.gap ?? 'normal'}
                    data-tier={ovMeta?.tier}
                  >
                    {renderOverlayItem(ov)}
                  </div>
                );
              })}
            {!isDetachedHistory &&
              updateStatus &&
              isUpgradeApplying(updateStatus) &&
              Boolean(updateStatus.approvalBotId && updateStatus.approvalBotId === activeBot.id) && (
                <div className="chat-virt-item" data-gap="normal" data-tier="L3">
                  <UpgradeInlineStatusCard
                    status={updateStatus}
                    lang={lang}
                    onRestartNow={onRestartUpdateNow}
                    onCancel={onCancelUpdate}
                  />
                </div>
              )}
            {!isDetachedHistory && (userQueuedItems.length > 0 || effectiveQueuedCount > 0 || queueHeld || wakeups.length > 0) && (
              <Suspense fallback={null}>
                <QueuedTray
                  items={userQueuedItems}
                  queuedCount={effectiveQueuedCount}
                  queueHeld={queueHeld}
                  running={Boolean(activeBot.busy || activeBot.compacting)}
                  supportsSteer={Boolean(activeBot.supportsSteer)}
                  lang={lang}
                  inDesktopSidebar={inDesktopSidebar}
                  onResume={onResumeQueue}
                  onSteerItem={onSteerQueueItem}
                  onEditItem={onEditQueueItem}
                  onDeleteItem={onDeleteQueueItem}
                  wakeups={wakeups}
                  onFireWakeup={onFireWakeup}
                  onCancelWakeup={onCancelWakeup}
                  onJumpTarget={onJumpWakeupTarget}
                />
              </Suspense>
            )}
          </>
        )}
      </div>
      {(onReplyMessage || onForwardMessage || onStartMultiSelect || onRetryFailedMessage || onDeleteFailedMessage || onInspectTask || onOpenStageRef) && ctxMenu && (
        <Suspense fallback={null}>
          <MessageContextMenu
            menu={ctxMenu}
            lang={lang}
            subtaskOrigin={ctxMenuSubtaskOrigin}
            onReply={onReplyMessage}
            onForward={onForwardMessage}
            onSelectMessage={onStartMultiSelect}
            onRetryFailed={onRetryFailedMessage}
            onDeleteFailed={onDeleteFailedMessage}
            onViewSubsession={onInspectTask || onOpenStageRef ? handleViewSubsession : undefined}
            onCopy={handleCopyText}
            onClose={handleCloseCtxMenu}
          />
        </Suspense>
      )}
    </div>
  );
};

export const ChatMessageList = React.memo(ChatMessageListInner);
