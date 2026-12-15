import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  BotTask,
  ChatMessage,
  HarnessInfo,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  QueuedItem,
  ResolvedLang,
  Ripple,
  SecretRespondPayload,
  SettingsData,
  StageRef,
} from '../../types';
import { translate } from '../../lib/i18n';
import type { LiveTurnState } from '../../lib/liveTurn';
import { botColor } from '../../lib/theme';
import { findLiveTurnInsertIndex } from '../../lib/chatTimeline';
import { ApprovalCard } from '../ApprovalCard';
import { BotAvatar } from '../BotAvatar';
import { QuestionCard } from '../QuestionCard';
import { SecretRequestCard } from '../SecretRequestCard';
import { isSubBotLive } from '../../lib/tasks';
import { DepartingInterimVapor, LiveTurnCard, type InterimSnapshot } from './LiveTurnCard';
import { MessageContextMenu, type MessageContextMenuState } from './MessageReplyUi';
import { CollabRow, MessageRow } from './MessageRow';
import { QueuedTray } from './QueuedTray';
import { SubBotCard } from './SubBotCard';
import { useSearchHighlight } from './useSearchHighlight';

const EMPTY_TASKS: BotTask[] = [];
const EMPTY_RIPPLES: Ripple[] = [];
const EMPTY_TASK_TOOL_MAP: Record<string, string> = {};
const EMPTY_QUEUED_ITEMS: QueuedItem[] = [];
const MAIN_INITIAL_VISIBLE_LIMIT = 36;
const SIDEBAR_INITIAL_VISIBLE_LIMIT = 24;
const VISIBLE_STEP = 48;

export type TimelineEntry =
  | { kind: 'msg'; msg: ChatMessage }
  | { kind: 'collab'; id: string; peerId: string; items: ChatMessage[]; createdAt: string };

interface ChatMessageListProps {
  scrollRef: React.RefObject<HTMLDivElement | null>;
  onScroll?: () => void;
  onLayoutSettled?: () => void;
  inDesktopSidebar: boolean;
  bots: BotStatus[];
  activeBot?: BotStatus;
  messages: ChatMessage[];
  messagesLoading?: boolean;
  showSyncIndicator?: boolean;
  tasks?: BotTask[];
  ripples?: Ripple[];
  taskToolMap?: Record<string, string>;
  timelineItems: TimelineEntry[];
  seenIds: Set<string>;
  approvals: PendingApproval[];
  questions: PendingQuestion[];
  secrets: PendingSecretRequest[];
  showContextStats?: boolean;
  liveTurn?: LiveTurnState;
  canUseTerminal?: boolean;
  lang: ResolvedLang;
  onOpenCreate: () => void;
  onOpenCollab?: (peerId: string) => void;
  onOpenStageRef?: (ref: StageRef) => void;
  onInspectTask?: (taskId: string) => void;
  onInspectRipple?: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
  onPreviewImage: (media: import('../../types').MessageMedia) => void;
  onReplyMessage?: (msg: ChatMessage, quote?: string) => void;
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
    values?: Record<string, unknown>
  ) => Promise<void>;
  onReplyQuestion: (id: string, answers: Record<string, unknown>, cancelled: boolean) => Promise<void>;
  onRespondSecret: (id: string, payload: SecretRespondPayload) => Promise<void>;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  jumpRequest?: { id: string; seq: number } | null;
  searchQuery?: string;
  queuedItems?: QueuedItem[];
  queuedCount?: number;
  queueHeld?: boolean;
  onResumeQueue?: () => Promise<void>;
  onSteerQueueItem?: (itemId: number) => Promise<void>;
  onEditQueueItem?: (itemId: number, text: string) => Promise<void>;
  onDeleteQueueItem?: (itemId: number) => Promise<void>;
}

const ChatMessageListInner: React.FC<ChatMessageListProps> = ({
  scrollRef,
  onScroll,
  onLayoutSettled,
  inDesktopSidebar,
  bots,
  activeBot,
  messages,
  messagesLoading = false,
  showSyncIndicator = false,
  tasks = EMPTY_TASKS,
  ripples = EMPTY_RIPPLES,
  taskToolMap = EMPTY_TASK_TOOL_MAP,
  timelineItems,
  seenIds,
  approvals,
  questions,
  secrets,
  showContextStats = false,
  liveTurn,
  canUseTerminal = false,
  lang,
  onOpenCreate,
  onOpenCollab,
  onOpenStageRef,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
  onPreviewImage,
  onReplyMessage,
  onJumpToMessage,
  onReplyApproval,
  onRespondCard,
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
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const initialVisibleLimit = inDesktopSidebar
    ? SIDEBAR_INITIAL_VISIBLE_LIMIT
    : MAIN_INITIAL_VISIBLE_LIMIT;
  const [expandedTurns, setExpandedTurns] = useState<Record<string, boolean>>({});
  const [expandedReplies, setExpandedReplies] = useState<Record<string, boolean>>({});
  const [visibleLimit, setVisibleLimit] = useState(initialVisibleLimit);
  const [ctxMenu, setCtxMenu] = useState<MessageContextMenuState | null>(null);
  const threadRef = useRef<HTMLDivElement>(null);
  const lastFlashedElRef = useRef<HTMLElement | null>(null);
  const pendingTopRestoreRef = useRef<{ scrollHeight: number; scrollTop: number } | null>(null);
  const expandingTopRef = useRef(false);

  useEffect(() => {
    setVisibleLimit(initialVisibleLimit);
    pendingTopRestoreRef.current = null;
    expandingTopRef.current = false;
  }, [activeBot?.id, initialVisibleLimit]);

  const effectiveLimit = searchQuery ? timelineItems.length : visibleLimit;
  const visibleStart = Math.max(0, timelineItems.length - effectiveLimit);
  const hiddenEarlierCount = visibleStart;

  useSearchHighlight(threadRef, searchQuery, [
    messages,
    expandedReplies,
    visibleStart,
    searchQuery ? liveTurn?.text : '',
  ]);

  useEffect(() => {
    if (!jumpRequest) return;
    const { id } = jumpRequest;
    const target = messages.find((m) => m.id === id);
    if (target?.role === 'agent_reply') {
      setExpandedReplies((prev) => (prev[id] ? prev : { ...prev, [id]: true }));
    }
    const targetEntryIdx = timelineItems.findIndex((entry) =>
      entry.kind === 'msg' ? entry.msg.id === id : entry.items.some((item) => item.id === id)
    );
    if (targetEntryIdx >= 0 && targetEntryIdx < timelineItems.length - visibleLimit) {
      setVisibleLimit(Math.min(timelineItems.length, timelineItems.length - targetEntryIdx + 10));
    }
    let raf2 = 0;
    let timer = 0;
    const raf1 = window.requestAnimationFrame(() => {
      raf2 = window.requestAnimationFrame(() => {
        const sc = scrollRef.current;
        if (!sc) return;
        const sel = CSS.escape(id);
        const el = sc.querySelector<HTMLElement>(`[data-mid="${sel}"], [data-mids~="${sel}"]`);
        if (!el) return;
        if (lastFlashedElRef.current && lastFlashedElRef.current !== el) {
          lastFlashedElRef.current.classList.remove('hit-flash');
        }
        const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
        el.scrollIntoView({ block: 'center', behavior: reduce ? 'auto' : 'smooth' });
        el.classList.remove('hit-flash');
        void el.offsetWidth;
        el.classList.add('hit-flash');
        lastFlashedElRef.current = el;
        timer = window.setTimeout(() => {
          el.classList.remove('hit-flash');
          if (lastFlashedElRef.current === el) lastFlashedElRef.current = null;
        }, 1700);
      });
    });
    return () => {
      window.cancelAnimationFrame(raf1);
      window.cancelAnimationFrame(raf2);
      window.clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jumpRequest?.seq]);

  const [departingInterim, setDepartingInterim] = useState<
    (InterimSnapshot & { sessionId?: string; turn?: number; startedAt?: number }) | null
  >(null);
  const [heldFinalMsgId, setHeldFinalMsgId] = useState<string | null>(null);
  const seamlessFinalIdsRef = useRef<Set<string>>(new Set());
  const settledFinalIdsRef = useRef<Set<string>>(new Set());
  const pendingCarryoverRef = useRef<{
    botId: string;
    sessionId?: string;
    turn?: number;
    prevCount: number;
  } | null>(null);
  const prevLiveRef = useRef<{
    botId: string;
    turnId: string;
    sessionId?: string;
    turn?: number;
    startedAt?: number;
    interimText: string;
    interimKind: '' | 'prose' | 'thought';
    plan?: LiveTurnState['plan'];
    lastTool: string;
    prevCount: number;
    prevLastAssistantId?: string;
  } | null>(null);

  const liveKey = liveTurn ? liveTurn.turnId || `${activeBot?.id || ''}:live` : '';
  const liveExpanded = Boolean(liveKey && expandedTurns[liveKey]);

  const handleToggleLiveTurn = useCallback(() => {
    if (!liveKey) return;
    setExpandedTurns((prev) => ({ ...prev, [liveKey]: !prev[liveKey] }));
  }, [liveKey]);

  const handleToggleReply = useCallback((id: string) => {
    setExpandedReplies((prev) => ({ ...prev, [id]: !prev[id] }));
  }, []);

  const expandEarlier = useCallback(() => {
    const sc = scrollRef.current;
    if (sc && !pendingTopRestoreRef.current) {
      pendingTopRestoreRef.current = { scrollHeight: sc.scrollHeight, scrollTop: sc.scrollTop };
    }
    expandingTopRef.current = true;
    setVisibleLimit((prev) => prev + VISIBLE_STEP);
  }, [scrollRef]);

  useLayoutEffect(() => {
    const pending = pendingTopRestoreRef.current;
    const sc = scrollRef.current;
    if (pending && sc) {
      const delta = sc.scrollHeight - pending.scrollHeight;
      if (delta > 0) {
        sc.scrollTop = pending.scrollTop + delta;
      }
      pendingTopRestoreRef.current = null;
    }
    expandingTopRef.current = false;
  }, [visibleStart, scrollRef]);

  const handleListScroll = useCallback(() => {
    onScroll?.();
    const sc = scrollRef.current;
    if (
      sc &&
      hiddenEarlierCount > 0 &&
      !expandingTopRef.current &&
      sc.scrollTop < 160 &&
      sc.scrollHeight > sc.clientHeight + 80
    ) {
      expandEarlier();
    }
  }, [expandEarlier, hiddenEarlierCount, onScroll, scrollRef]);

  useEffect(() => {
    const botId = activeBot?.id || '';
    const prev = prevLiveRef.current;
    if (liveTurn && botId) {
      if (departingInterim) {
        setDepartingInterim(null);
        setHeldFinalMsgId(null);
      }
      const sameLive = Boolean(prev && prev.botId === botId && prev.turnId === liveKey);
      let latestAssistantId: string | undefined;
      for (let i = messages.length - 1; i >= 0; i -= 1) {
        if (messages[i].role === 'assistant') {
          latestAssistantId = messages[i].id;
          break;
        }
      }
      prevLiveRef.current = {
        botId,
        turnId: liveKey,
        sessionId: liveTurn.sessionId,
        turn: liveTurn.turn,
        startedAt: liveTurn.startedAt,
        interimText: liveTurn.interimText,
        interimKind: liveTurn.interimKind,
        plan: liveTurn.plan,
        lastTool: liveTurn.lastTool,
        prevCount: sameLive && prev ? prev.prevCount : messages.length,
        prevLastAssistantId: sameLive && prev ? prev.prevLastAssistantId : latestAssistantId,
      };
      if (expandedTurns[liveKey]) {
        pendingCarryoverRef.current = {
          botId,
          sessionId: liveTurn.sessionId,
          turn: liveTurn.turn,
          prevCount: messages.length,
        };
      } else {
        pendingCarryoverRef.current = null;
      }
    } else if (prev && (!botId || prev.botId !== botId)) {
      prevLiveRef.current = null;
      pendingCarryoverRef.current = null;
      setDepartingInterim(null);
      setHeldFinalMsgId(null);
    } else if (prev && !liveTurn) {
      if (prev.interimText.trim() && !activeBot?.compacting) {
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
        if (prev.interimKind === 'prose' && matchedFinal) {
          seamlessFinalIdsRef.current.add(matchedFinal.id);
          setHeldFinalMsgId(null);
          setDepartingInterim(null);
        } else {
          if (matchedFinal) {
            settledFinalIdsRef.current.add(matchedFinal.id);
          }
          setHeldFinalMsgId(matchedFinal ? matchedFinal.id : null);
          setDepartingInterim({
            key: `${prev.turnId}:${Date.now()}`,
            kind: prev.interimKind,
            text: prev.interimText,
            plan: prev.plan,
            shimmer: prev.lastTool ? t('callingToolEllipsis', { tool: prev.lastTool }) : t('thinking'),
            sessionId: prev.sessionId,
            turn: prev.turn,
            startedAt: prev.startedAt,
          });
        }
      }
      prevLiveRef.current = null;
    }
  }, [activeBot?.id, activeBot?.compacting, liveTurn, liveKey, expandedTurns, messages]);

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
      const isNewlyAppended = !liveTurn && i >= carry.prevCount;
      if (matchesTurn || isNewlyAppended) {
        setExpandedReplies((prev) => (prev[m.id] ? prev : { ...prev, [m.id]: true }));
        pendingCarryoverRef.current = null;
        break;
      }
      if (i < carry.prevCount) break;
    }
  }, [activeBot?.id, messages, liveTurn]);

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

  const stageTaskIds = useMemo(() => {
    const set = new Set<string>();
    for (const m of messages) {
      if (m.role === 'stage' && m.stage?.kind === 'task' && m.stage.taskId) {
        set.add(m.stage.taskId);
      }
    }
    return set;
  }, [messages]);

  const trailingLiveTasks = useMemo(
    () => tasks.filter((tk) => !tk.rippleId && isSubBotLive(tk.status) && !stageTaskIds.has(tk.id)),
    [tasks, stageTaskIds]
  );

  const hasVisibleMessages = useMemo(
    () =>
      trailingLiveTasks.length > 0 ||
      messages.some(
        (m) => m.role !== 'context_rotation' || showContextStats || m.rotation?.reason === 'auto_compact'
      ),
    [messages, showContextStats, trailingLiveTasks.length]
  );

  const effectiveQueuedCount = queuedCount || activeBot?.queued || 0;
  const hasInlineLive = Boolean(liveTurn && !activeBot?.compacting);
  const hasInlineDeparting = Boolean(!hasInlineLive && departingInterim && !activeBot?.compacting);
  const hasInlineFallbackBusy = Boolean(
    !hasInlineLive && !hasInlineDeparting && !activeBot?.compacting && activeBot?.busy
  );

  const liveInsertIdx = useMemo(() => {
    if (hasInlineLive && liveTurn) {
      return findLiveTurnInsertIndex(
        timelineItems,
        liveTurn.sessionId,
        liveTurn.turn,
        0,
        liveTurn.startedAt ?? 0
      );
    }
    if (hasInlineDeparting && departingInterim) {
      return findLiveTurnInsertIndex(
        timelineItems,
        departingInterim.sessionId,
        departingInterim.turn,
        0,
        departingInterim.startedAt ?? 0
      );
    }
    return timelineItems.length;
  }, [hasInlineLive, hasInlineDeparting, liveTurn, departingInterim, timelineItems]);

  const handleDepartingSwap = useCallback(() => {
    setHeldFinalMsgId(null);
    onLayoutSettled?.();
  }, [onLayoutSettled]);

  const handleDepartingDone = useCallback(() => {
    setHeldFinalMsgId(null);
    setDepartingInterim(null);
    onLayoutSettled?.();
  }, [onLayoutSettled]);

  const waitingHuman = approvals.length > 0 || questions.length > 0 || secrets.length > 0;

  const liveTurnEl = hasInlineLive ? (
    <LiveTurnCard
      key={liveKey}
      liveTurn={liveTurn!}
      botId={activeBot?.id}
      bots={bots}
      waiting={waitingHuman}
      lang={lang}
      expanded={liveExpanded}
      onToggle={handleToggleLiveTurn}
    />
  ) : hasInlineDeparting ? (
    <DepartingInterimVapor
      key={departingInterim!.key}
      snapshot={departingInterim!}
      lang={lang}
      onSwap={handleDepartingSwap}
      onDone={handleDepartingDone}
    />
  ) : hasInlineFallbackBusy && activeBot ? (
    <div className="live">
      <BotAvatar id={activeBot.id} bots={bots} mood={waitingHuman ? 'wait' : 'think'} />
      <span className="shimmer">{t('processing')}</span>
    </div>
  ) : null;

  const activeBotColor = useMemo(
    () => (activeBot ? botColor(activeBot.id, bots) : undefined),
    [activeBot, bots]
  );

  const botById = useMemo(() => {
    const map = new Map<string, BotStatus>();
    for (const b of bots) map.set(b.id, b);
    return map;
  }, [bots]);

  const visibleEntries = useMemo(
    () => (visibleStart > 0 ? timelineItems.slice(visibleStart) : timelineItems),
    [timelineItems, visibleStart]
  );

  const visibleShowStamp = useMemo(() => {
    let prevTs = 0;
    if (visibleStart > 0) {
      for (let k = visibleStart - 1; k >= 0; k -= 1) {
        const prevEntry = timelineItems[k];
        if (
          prevEntry.kind === 'msg' &&
          prevEntry.msg.role === 'context_rotation' &&
          !showContextStats &&
          prevEntry.msg.rotation?.reason !== 'auto_compact'
        ) {
          continue;
        }
        const prevSrc = prevEntry.kind === 'collab' ? prevEntry.createdAt : prevEntry.msg.createdAt;
        prevTs = Date.parse(prevSrc) || 0;
        break;
      }
    }
    const flags = new Array<boolean>(visibleEntries.length);
    for (let i = 0; i < visibleEntries.length; i += 1) {
      const entry = visibleEntries[i];
      if (
        entry.kind === 'msg' &&
        entry.msg.role === 'context_rotation' &&
        !showContextStats &&
        entry.msg.rotation?.reason !== 'auto_compact'
      ) {
        flags[i] = false;
        continue;
      }
      const stampSource = entry.kind === 'collab' ? entry.createdAt : entry.msg.createdAt;
      const ts = Date.parse(stampSource) || 0;
      flags[i] = !prevTs || ts - prevTs > 300000;
      prevTs = ts;
    }
    return flags;
  }, [timelineItems, visibleEntries, visibleStart, showContextStats]);

  const msgById = useMemo(() => {
    const map = new Map<string, ChatMessage>();
    for (const m of messages) map.set(m.id, m);
    return map;
  }, [messages]);

  const handleThreadContextMenu = useCallback(
    (e: React.MouseEvent<HTMLDivElement>) => {
      if (!onReplyMessage) return;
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
      e.preventDefault();
      setCtxMenu({ msg, x: e.clientX, y: e.clientY, selectedText });
    },
    [msgById, onReplyMessage]
  );

  const handleCopyText = useCallback((text: string) => {
    if (!text) return;
    void navigator.clipboard?.writeText(text).catch(() => {});
  }, []);

  return (
    <div
      ref={scrollRef}
      id={inDesktopSidebar ? undefined : 'scroll'}
      className="scroll"
      onScroll={handleListScroll}
    >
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
          !liveTurn &&
          queuedItems.length === 0 &&
          queuedCount <= 0 &&
          !queueHeld ? (
          messagesLoading ? (
            <div className="hello chat-loading" role="status" aria-live="polite">
              <span className="cset-spin" aria-hidden="true" />
              <span>{t('loading')}</span>
            </div>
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
            {hiddenEarlierCount > 0 && (
              <div className="chat-earlier-row">
                <button type="button" className="chat-earlier-btn" onClick={expandEarlier}>
                  {t('queueShowMore', { n: hiddenEarlierCount })}
                </button>
              </div>
            )}
            {visibleEntries.map((entry, localIdx) => {
              const globalIdx = visibleStart + localIdx;
              const liveBefore =
                liveTurnEl &&
                (globalIdx === liveInsertIdx || (localIdx === 0 && liveInsertIdx < visibleStart))
                  ? liveTurnEl
                  : null;
              if (
                entry.kind === 'msg' &&
                entry.msg.role === 'context_rotation' &&
                !showContextStats &&
                entry.msg.rotation?.reason !== 'auto_compact'
              ) {
                return liveBefore;
              }
              const showStamp = visibleShowStamp[localIdx];

              if (entry.kind === 'collab') {
                const peerBot = botById.get(entry.peerId);
                const peerName = peerBot?.name || entry.peerId || 'Bot';
                const peerColor = entry.peerId ? botColor(entry.peerId, bots) : undefined;
                const freshClass = entry.items.some((item) => !seenIds.has(item.id)) ? ' fresh' : '';
                const midsAttr = entry.items.map((item) => item.id).join(' ');
                return (
                  <React.Fragment key={entry.id}>
                    {liveBefore}
                    <CollabRow
                      peerId={entry.peerId}
                      peerName={peerName}
                      peerColor={peerColor}
                      peerAvatar={peerBot?.avatar}
                      midsAttr={midsAttr}
                      itemCount={entry.items.length}
                      createdAt={entry.createdAt}
                      showStamp={showStamp}
                      freshClass={freshClass}
                      lang={lang}
                      onOpenCollab={onOpenCollab}
                    />
                  </React.Fragment>
                );
              }

              const m = entry.msg;
              if (m.role === 'assistant' && heldFinalMsgId && m.id === heldFinalMsgId && departingInterim) {
                return liveBefore;
              }
              const freshClass = seamlessFinalIdsRef.current.has(m.id)
                ? ''
                : settledFinalIdsRef.current.has(m.id) && !seenIds.has(m.id)
                  ? ' settled-enter'
                  : seenIds.has(m.id)
                    ? ''
                    : ' fresh';

              const isStageRow = m.role === 'stage' && Boolean(m.stage);
              const isCardRow = m.role === 'card' && Boolean(m.card);
              const isSubStageRow =
                isStageRow &&
                ((m.stage!.kind === 'task' && Boolean(m.stage!.taskId)) ||
                  (m.stage!.kind === 'ripple' && Boolean(m.stage!.rippleId)));
              const hasStageTask = Boolean(
                m.role === 'assistant' &&
                  m.stage?.kind === 'task' &&
                  m.stage.taskId &&
                  stageTaskIds.has(m.stage.taskId)
              );

              return (
                <React.Fragment key={m.id}>
                  {liveBefore}
                  <MessageRow
                    msg={m}
                    showStamp={showStamp}
                    freshClass={freshClass}
                    activeBotId={activeBot.id}
                    activeBotName={activeBot.name}
                    activeBotColor={activeBotColor}
                    showContextStats={showContextStats}
                    canUseTerminal={canUseTerminal}
                    lang={lang}
                    isReplyOpen={m.role === 'agent_reply' ? Boolean(expandedReplies[m.id]) : false}
                    hasStageTask={hasStageTask}
                    onToggleReply={handleToggleReply}
                    onPreviewImage={onPreviewImage}
                    onReplyMessage={onReplyMessage}
                    onJumpToMessage={onJumpToMessage}
                    onOpenStageRef={onOpenStageRef}
                    bots={isSubStageRow ? bots : undefined}
                    stageTask={isSubStageRow && m.stage?.taskId ? taskById.get(m.stage.taskId) : undefined}
                    stageRipple={
                      isSubStageRow && m.stage?.rippleId ? rippleById.get(m.stage.rippleId) : undefined
                    }
                    tasks={isSubStageRow ? tasks : undefined}
                    taskToolMap={isSubStageRow ? taskToolMap : undefined}
                    onInspectTask={isSubStageRow ? onInspectTask : undefined}
                    onInspectRipple={isSubStageRow ? onInspectRipple : undefined}
                    onCloseRipple={isSubStageRow ? onCloseRipple : undefined}
                    onRespondCard={isCardRow ? onRespondCard : undefined}
                    settings={isCardRow ? settings : undefined}
                    harnesses={isCardRow ? harnesses : undefined}
                    models={isCardRow ? models : undefined}
                    modelNames={isCardRow ? modelNames : undefined}
                    onLoadModels={isCardRow ? onLoadModels : undefined}
                  />
                </React.Fragment>
              );
            })}
            {liveTurnEl && liveInsertIdx >= timelineItems.length ? liveTurnEl : null}
            {activeBot.compacting && (
              <div className="live">
                <BotAvatar id={activeBot.id} bots={bots} />
                <span className="shimmer">{t('compactingContext')}</span>
              </div>
            )}
            {trailingLiveTasks.map((tk) => (
              <div key={`live-task-${tk.id}`} className="msg bot stage-jump-row">
                <SubBotCard
                  botId={activeBot.id}
                  bots={bots}
                  task={tk}
                  tasks={tasks}
                  taskToolMap={taskToolMap}
                  lang={lang}
                  onInspectTask={onInspectTask}
                  onInspectRipple={onInspectRipple}
                />
              </div>
            ))}
            {approvals.map((apr) => (
              <ApprovalCard key={apr.id} approval={apr} lang={lang} onReply={onReplyApproval} />
            ))}
            {questions.map((q) => (
              <QuestionCard key={q.id} question={q} lang={lang} onReply={onReplyQuestion} />
            ))}
            {secrets.map((sec) => (
              <SecretRequestCard
                key={sec.id}
                request={sec}
                bots={bots}
                lang={lang}
                showTaskOrigin
                onInspectTask={onInspectTask}
                onRespond={onRespondSecret}
              />
            ))}
            <QueuedTray
              items={queuedItems}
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
            />
            {showSyncIndicator && (
              <div className="chat-sync-row" role="status" aria-live="polite">
                <span className="cset-spin" aria-hidden="true" />
                <span>{t('loading')}</span>
              </div>
            )}
          </>
        )}
      </div>
      {onReplyMessage && (
        <MessageContextMenu
          menu={ctxMenu}
          lang={lang}
          onReply={onReplyMessage}
          onCopy={handleCopyText}
          onClose={() => setCtxMenu(null)}
        />
      )}
    </div>
  );
};

export const ChatMessageList = React.memo(ChatMessageListInner);
