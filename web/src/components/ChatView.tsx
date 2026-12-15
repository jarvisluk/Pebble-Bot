import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type {
  ActiveDesktopTarget,
  BotStatus,
  BotTask,
  ChatMessage,
  HarnessInfo,
  MessageMedia,
  MessageReplyTo,
  NodeInfo,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  PermissionMode,
  QueuedItem,
  ResolvedLang,
  Ripple,
  SecretRespondPayload,
  SettingsData,
  StageRef,
  TakeoverRequest,
} from '../types';
import {
  deleteBotQueueItem,
  resumeBotQueue,
  steerBotQueueItem,
  updateBotQueueItem,
} from '../lib/api';
import { orderMessagesForDisplay } from '../lib/chatTimeline';
import { countNewSince, shouldFollowHistorySync } from '../lib/chatSearch';
import { botDraftKey } from '../lib/chatDrafts';
import { clampPermissionMode, resolveHarnessPermissionModes } from '../lib/composerModel';
import { DEFAULT_CONTEXT_WINDOW_TOKENS } from '../lib/contextStats';
import type { HashRouteScrollRequest } from '../lib/hashRoute';
import { translate } from '../lib/i18n';
import type { LiveTurnState } from '../lib/liveTurn';
import { extractDroppedFilesAsync, hasTransferFiles } from '../lib/composerFiles';
import { shallowPropsEqual } from '../lib/reactMemo';
import { botColor, contrastText } from '../lib/theme';
import type { ViewDir, ViewState } from '../lib/useViewTransition';

import { ChatComposerController } from './chat/ChatComposerController';
import type { BotRuntimePatch } from './chat/ChatSettingsPopover';
import { ChatHeader } from './chat/ChatHeader';
import { ChatMessageList, type TimelineEntry } from './chat/ChatMessageList';
import { buildMessageReplyTarget } from './chat/MessageReplyUi';
import { ChatSearchBar } from './chat/ChatSearchBar';
import { TaskStrip } from './chat/TaskStrip';
import { subBotHeaderSummary } from '../lib/tasks';
import { isImageMedia, formatFileSize, MessageAttachments } from './chat/MessageAttachments';

export { isImageMedia, formatFileSize, MessageAttachments };

const EMPTY_TASKS: BotTask[] = [];
const EMPTY_RIPPLES: Ripple[] = [];
const EMPTY_TASK_TOOL_MAP: Record<string, string> = {};
const EMPTY_NODES: NodeInfo[] = [];
const EMPTY_LIVE_TURN_MAP: Record<string, LiveTurnState> = {};
const EMPTY_QUEUED_ITEMS: QueuedItem[] = [];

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
  tasks?: BotTask[];
  ripples?: Ripple[];
  taskToolMap?: Record<string, string>;
  nodes?: NodeInfo[];
  seenIds: Set<string>;
  toolName?: string;
  liveTurnMap?: Record<string, LiveTurnState>;
  takeovers: TakeoverRequest[];
  activeDeskTarget?: ActiveDesktopTarget;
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
  deskOpen: boolean;
  canUseTerminal?: boolean;
  hasUnreadLatestStage?: boolean;
  inDesktopSidebar?: boolean;
  lang: ResolvedLang;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  scrollRequest?: HashRouteScrollRequest | null;
  pendingInsert?: { seq: number; botId?: string; text: string } | null;
  onConsumePendingInsert?: (seq: number) => void;
  onOpenMenu: () => void;
  onToggleDesktop: () => void;
  onOpenStage?: () => void;
  onOpenStageRef?: (ref: StageRef) => void;
  onOpenDesktopTarget: (target: string, botId?: string) => void;
  onSwitchBackLocal?: () => void;
  onResolveTakeover: (to: TakeoverRequest) => void;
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
  onChangePermissionMode?: (botId: string, mode: PermissionMode) => Promise<void>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onUpdateBotRuntime?: (botId: string, patch: BotRuntimePatch) => Promise<boolean>;
  detailOpen?: boolean;
  onOpenDetail: () => void;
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
    replyTo?: MessageReplyTo | null
  ) => Promise<boolean | void>;
  onInterrupt: () => Promise<void>;
}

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
  tasks = EMPTY_TASKS,
  ripples = EMPTY_RIPPLES,
  taskToolMap = EMPTY_TASK_TOOL_MAP,
  nodes = EMPTY_NODES,
  seenIds,
  toolName,
  liveTurnMap = EMPTY_LIVE_TURN_MAP,
  takeovers,
  activeDeskTarget,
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
  deskOpen,
  canUseTerminal = false,
  hasUnreadLatestStage = false,
  inDesktopSidebar = false,
  lang,
  inputRef,
  scrollRequest,
  pendingInsert,
  onConsumePendingInsert,
  onOpenMenu,
  onToggleDesktop,
  onOpenStage,
  onOpenStageRef,
  onOpenDesktopTarget,
  onSwitchBackLocal,
  onResolveTakeover,
  onReplyApproval,
  onRespondCard,
  onReplyQuestion,
  onRespondSecret,
  onChangePermissionMode,
  onLoadModels,
  onUpdateBotRuntime,
  detailOpen = false,
  onOpenDetail,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
  onOpenCollab,
  onOpenCreate,
  onSelectBot,
  onCloseDesktopChat,
  onBackFromDesktop,
  onSendMessage,
  onInterrupt,
}) => {
  void nodes;
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const activeBotId = activeBot?.id;
  const draftKey = botDraftKey(activeBotId);
  const [dragging, setDragging] = useState(false);
  const dragDepthRef = useRef(0);
  const uploadFilesRef = useRef<((files: FileList | File[]) => void) | null>(null);
  const [previewImg, setPreviewImg] = useState<MessageMedia | null>(null);
  const [replyTo, setReplyTo] = useState<MessageReplyTo | null>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const stickToBottomRef = useRef(true);
  const userScrolledAwayRef = useRef(false);
  const userTouchingRef = useRef(false);
  const lastTouchYRef = useRef<number | null>(null);
  const lastScrollHeightRef = useRef(0);
  const appliedScrollSeqRef = useRef(0);
  const suppressAutoBottomUntilRef = useRef(0);
  const prevSyncSeqRef = useRef(messageSyncSeq);
  const [showSyncIndicator, setShowSyncIndicator] = useState(false);
  const chatColRef = useRef<HTMLDivElement>(null);
  const composerWrapRef = useRef<HTMLDivElement>(null);
  const composerHRef = useRef(0);
  const scrollRafRef = useRef(0);
  const prevScrolledBotIdRef = useRef<string | undefined>(undefined);
  const prevLastMsgIdRef = useRef<string | undefined>(undefined);
  const lastLayoutSnapRef = useRef<string>('');
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const [jumpRequest, setJumpRequest] = useState<{ id: string; seq: number } | null>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const [awayFromBottom, setAwayFromBottom] = useState(false);
  const awayBaselineRef = useRef<Set<string> | null>(null);
  const jumpingToBottomRef = useRef(false);
  const jumpSettleTimerRef = useRef(0);
  const messagesRef = useRef(messages);
  messagesRef.current = messages;
  const canSearch = !inDesktopSidebar && Boolean(activeBot);

  const cancelJumpToBottom = useCallback(() => {
    jumpingToBottomRef.current = false;
    if (jumpSettleTimerRef.current) {
      window.clearTimeout(jumpSettleTimerRef.current);
      jumpSettleTimerRef.current = 0;
    }
  }, []);

  const openSearch = useCallback(() => {
    setSearchOpen(true);
    window.requestAnimationFrame(() => {
      searchInputRef.current?.focus();
      searchInputRef.current?.select();
    });
  }, []);

  const closeSearch = useCallback(() => {
    setSearchOpen(false);
    setSearchQuery('');
    window.requestAnimationFrame(() => {
      document.getElementById('chatSearchBtn')?.focus();
    });
  }, []);

  const jumpToMessage = useCallback(
    (id: string) => {
      cancelJumpToBottom();
      stickToBottomRef.current = false;
      userScrolledAwayRef.current = true;
      suppressAutoBottomUntilRef.current = Date.now() + 1000;
      setJumpRequest((prev) => ({ id, seq: (prev?.seq ?? 0) + 1 }));
    },
    [cancelJumpToBottom]
  );

  const handleReplyMessage = useCallback(
    (msg: ChatMessage, quote?: string) => {
      setReplyTo(buildMessageReplyTarget(msg, activeBot?.name || 'Bot', lang, bots, quote));
      window.requestAnimationFrame(() => {
        inputRef.current?.focus();
      });
    },
    [activeBot?.name, bots, inputRef, lang]
  );

  useEffect(() => {
    return () => {
      if (scrollRafRef.current) {
        window.cancelAnimationFrame(scrollRafRef.current);
        scrollRafRef.current = 0;
      }
    };
  }, []);

  useEffect(() => {
    setPreviewImg(null);
    setReplyTo(null);
    dragDepthRef.current = 0;
    setDragging(false);
    setSearchOpen(false);
    setSearchQuery('');
    setJumpRequest(null);
    setAwayFromBottom(false);
    awayBaselineRef.current = null;
    userScrolledAwayRef.current = false;
    stickToBottomRef.current = true;
    lastScrollHeightRef.current = 0;
    setShowSyncIndicator(false);
    cancelJumpToBottom();
  }, [activeBotId, cancelJumpToBottom]);

  useEffect(() => {
    if (!messagesLoading) {
      setShowSyncIndicator(false);
      return;
    }
    const timer = window.setTimeout(() => {
      setShowSyncIndicator(true);
    }, 120);
    return () => window.clearTimeout(timer);
  }, [activeBotId, messagesLoading]);

  useEffect(() => {
    const sc = scrollRef.current;
    if (!sc) return;
    const onWheel = (e: WheelEvent) => {
      if (jumpingToBottomRef.current) cancelJumpToBottom();
      if (e.deltaY < 0) {
        stickToBottomRef.current = false;
        userScrolledAwayRef.current = true;
      }
    };
    const onTouchStart = (e: TouchEvent) => {
      if (jumpingToBottomRef.current) cancelJumpToBottom();
      userTouchingRef.current = true;
      lastTouchYRef.current = e.touches[0]?.clientY ?? null;
    };
    const onTouchMove = (e: TouchEvent) => {
      if (jumpingToBottomRef.current) cancelJumpToBottom();
      const curY = e.touches[0]?.clientY;
      if (typeof curY === 'number') {
        if (lastTouchYRef.current !== null && curY > lastTouchYRef.current + 2) {
          stickToBottomRef.current = false;
          userScrolledAwayRef.current = true;
        }
        lastTouchYRef.current = curY;
      }
    };
    const onTouchEnd = () => {
      userTouchingRef.current = false;
      lastTouchYRef.current = null;
    };
    const onPointerDown = () => {
      if (jumpingToBottomRef.current) cancelJumpToBottom();
    };
    const onScrollEnd = () => {
      if (jumpingToBottomRef.current) cancelJumpToBottom();
    };
    sc.addEventListener('wheel', onWheel, { passive: true });
    sc.addEventListener('touchstart', onTouchStart, { passive: true });
    sc.addEventListener('touchmove', onTouchMove, { passive: true });
    sc.addEventListener('touchend', onTouchEnd, { passive: true });
    sc.addEventListener('touchcancel', onTouchEnd, { passive: true });
    sc.addEventListener('pointerdown', onPointerDown, { passive: true });
    sc.addEventListener('scrollend', onScrollEnd, { passive: true });
    return () => {
      userTouchingRef.current = false;
      lastTouchYRef.current = null;
      sc.removeEventListener('wheel', onWheel);
      sc.removeEventListener('touchstart', onTouchStart);
      sc.removeEventListener('touchmove', onTouchMove);
      sc.removeEventListener('touchend', onTouchEnd);
      sc.removeEventListener('touchcancel', onTouchEnd);
      sc.removeEventListener('pointerdown', onPointerDown);
      sc.removeEventListener('scrollend', onScrollEnd);
      cancelJumpToBottom();
    };
  }, [activeBotId, cancelJumpToBottom]);

  useEffect(() => {
    if (hidden || !canSearch || deskOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey || e.key.toLowerCase() !== 'f') return;
      if (document.querySelector('.dlg-wrap.open, .img-lightbox, .panel.open, .cset-layer, .ctx-pop-layer, #unboxDlg.open')) return;
      e.preventDefault();
      openSearch();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [hidden, canSearch, deskOpen, openSearch]);

  const newSinceAway = useMemo(
    () => (awayFromBottom ? countNewSince(awayBaselineRef.current, messages) : 0),
    [awayFromBottom, messages]
  );

  const flushScrollContainer = useCallback(() => {
    const sc = scrollRef.current;
    if (!sc) return;
    const heightChanged = lastScrollHeightRef.current > 0 && sc.scrollHeight !== lastScrollHeightRef.current;
    lastScrollHeightRef.current = sc.scrollHeight;
    const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight;
    if (jumpingToBottomRef.current) {
      if (dist < 40) cancelJumpToBottom();
      return;
    }
    if (heightChanged && stickToBottomRef.current && !userTouchingRef.current && Date.now() > suppressAutoBottomUntilRef.current) {
      sc.scrollTop = sc.scrollHeight;
      return;
    }
    if (Date.now() > suppressAutoBottomUntilRef.current) {
      const nearBottom = dist < 96;
      stickToBottomRef.current = nearBottom;
      if (nearBottom) {
        userScrolledAwayRef.current = false;
      } else {
        userScrolledAwayRef.current = true;
      }
    }
    const composerH = composerHRef.current;
    const visibleH = Math.max(160, sc.clientHeight - composerH);
    const farThreshold = Math.min(360, Math.max(200, visibleH * 0.45));
    if (dist > farThreshold) {
      if (!awayBaselineRef.current) {
        awayBaselineRef.current = new Set(messagesRef.current.map((m) => m.id));
        setAwayFromBottom(true);
      }
    } else if (dist < 120 && awayBaselineRef.current) {
      awayBaselineRef.current = null;
      setAwayFromBottom(false);
    }
  }, [cancelJumpToBottom]);

  const handleScrollContainer = useCallback(() => {
    if (scrollRafRef.current) return;
    scrollRafRef.current = window.requestAnimationFrame(() => {
      scrollRafRef.current = 0;
      flushScrollContainer();
    });
  }, [flushScrollContainer]);

  const jumpToLatest = useCallback(() => {
    const sc = scrollRef.current;
    if (!sc) return;
    cancelJumpToBottom();
    stickToBottomRef.current = true;
    userScrolledAwayRef.current = false;
    suppressAutoBottomUntilRef.current = 0;
    if (awayBaselineRef.current) {
      awayBaselineRef.current = null;
      setAwayFromBottom(false);
    }
    const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    if (!reduce && typeof sc.scrollTo === 'function') {
      jumpingToBottomRef.current = true;
      sc.scrollTo({ top: sc.scrollHeight, behavior: 'smooth' });
      jumpSettleTimerRef.current = window.setTimeout(() => {
        jumpingToBottomRef.current = false;
        jumpSettleTimerRef.current = 0;
        flushScrollContainer();
      }, 650);
    } else if (typeof sc.scrollTo === 'function') {
      sc.scrollTo({ top: sc.scrollHeight, behavior: 'auto' });
    } else {
      sc.scrollTop = sc.scrollHeight;
    }
  }, [cancelJumpToBottom, flushScrollContainer]);

  useEffect(() => {
    const clearDrag = () => {
      if (dragDepthRef.current !== 0) {
        dragDepthRef.current = 0;
        setDragging(false);
      }
    };
    window.addEventListener('dragend', clearDrag);
    window.addEventListener('drop', clearDrag);
    return () => {
      window.removeEventListener('dragend', clearDrag);
      window.removeEventListener('drop', clearDrag);
    };
  }, []);

  useEffect(() => {
    if (!previewImg) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        setPreviewImg(null);
      }
    };
    document.addEventListener('keydown', onEsc, true);
    return () => document.removeEventListener('keydown', onEsc, true);
  }, [previewImg]);

  const timelineItems = useMemo(() => {
    const entries: TimelineEntry[] = [];
    for (const m of orderMessagesForDisplay(messages)) {
      if (m.role === 'bot_out' || m.role === 'bot_in') {
        const peerId = (m.role === 'bot_out' ? m.to || '' : m.from || '').replace(/^bot:/, '');
        const last = entries[entries.length - 1];
        if (last && last.kind === 'collab' && last.peerId === peerId) {
          last.items.push(m);
        } else {
          entries.push({
            kind: 'collab',
            id: `collab-${m.id}`,
            peerId,
            items: [m],
            createdAt: m.createdAt,
          });
        }
      } else {
        entries.push({ kind: 'msg', msg: m });
      }
    }
    return entries;
  }, [messages]);

  const botAccentStyle = useMemo<React.CSSProperties | undefined>(() => {
    if (!activeBot) return undefined;
    const c = botColor(activeBot.id, bots);
    return {
      '--bot-accent': c,
      '--bot-accent-text': contrastText(c),
    } as React.CSSProperties;
  }, [activeBot, bots]);

  useLayoutEffect(() => {
    const el = composerWrapRef.current;
    const col = chatColRef.current;
    if (!el || !col) return;
    let prevH = 0;
    const sync = () => {
      const h = Math.ceil(el.getBoundingClientRect().height);
      composerHRef.current = h;
      const sc = scrollRef.current;
      col.style.setProperty('--composer-h', `${h}px`);
      if (h !== prevH && stickToBottomRef.current && !userTouchingRef.current && sc && Date.now() > suppressAutoBottomUntilRef.current) {
        sc.scrollTop = sc.scrollHeight;
      }
      prevH = h;
    };
    sync();
    const ro = new ResizeObserver(sync);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const liveTurn = activeBotId ? liveTurnMap[activeBotId] : undefined;

  useEffect(() => {
    const sc = scrollRef.current;
    if (!sc || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => {
      if (stickToBottomRef.current && Date.now() > suppressAutoBottomUntilRef.current && !jumpingToBottomRef.current) {
        sc.scrollTop = sc.scrollHeight;
        lastScrollHeightRef.current = sc.scrollHeight;
      }
      flushScrollContainer();
    });
    ro.observe(sc);
    if (sc.firstElementChild) {
      ro.observe(sc.firstElementChild);
    }
    return () => ro.disconnect();
  }, [activeBotId, flushScrollContainer]);

  useEffect(() => {
    if (!scrollRequest || (hidden && !inDesktopSidebar)) return;
    if (scrollRequest.botId !== activeBotId) return;
    if (appliedScrollSeqRef.current === scrollRequest.seq) return;
    appliedScrollSeqRef.current = scrollRequest.seq;
    suppressAutoBottomUntilRef.current =
      scrollRequest.position === 'top' ? Date.now() + 1000 : 0;
    stickToBottomRef.current = scrollRequest.position !== 'top';
    userScrolledAwayRef.current = scrollRequest.position === 'top';

    let settleTimer = 0;
    const rafId = window.requestAnimationFrame(() => {
      const sc = scrollRef.current;
      if (!sc) return;
      const top = scrollRequest.position === 'top' ? 0 : sc.scrollHeight;
      const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
      if (typeof sc.scrollTo === 'function') {
        sc.scrollTo({ top, behavior: reduce ? 'auto' : 'smooth' });
      } else {
        sc.scrollTop = top;
      }
      flushScrollContainer();
      settleTimer = window.setTimeout(() => {
        flushScrollContainer();
      }, 360);
    });
    return () => {
      window.cancelAnimationFrame(rafId);
      if (settleTimer) window.clearTimeout(settleTimer);
    };
  }, [scrollRequest, activeBotId, hidden, inDesktopSidebar, flushScrollContainer]);

  const handleLayoutSettled = useCallback(() => {
    const sc = scrollRef.current;
    if (!sc) return;
    if (stickToBottomRef.current && !userTouchingRef.current && Date.now() > suppressAutoBottomUntilRef.current) {
      window.requestAnimationFrame(() => {
        if (scrollRef.current && stickToBottomRef.current && !userTouchingRef.current && Date.now() > suppressAutoBottomUntilRef.current) {
          scrollRef.current.scrollTop = scrollRef.current.scrollHeight;
        }
      });
    }
  }, []);

  useLayoutEffect(() => {
    const sc = scrollRef.current;
    if (!sc) return;
    const switchedBot = prevScrolledBotIdRef.current !== activeBotId;
    prevScrolledBotIdRef.current = activeBotId;
    const syncUpdated = !switchedBot && messageSyncSeq !== prevSyncSeqRef.current;
    prevSyncSeqRef.current = messageSyncSeq;
    if (switchedBot) {
      stickToBottomRef.current = true;
      userScrolledAwayRef.current = false;
      prevLastMsgIdRef.current = undefined;
    }
    const lastMsg = messages.length > 0 ? messages[messages.length - 1] : undefined;
    const isNewUserMsg = Boolean(lastMsg && lastMsg.role === 'user' && lastMsg.id !== prevLastMsgIdRef.current);
    prevLastMsgIdRef.current = lastMsg?.id;
    const layoutSnap = [
      activeBotId || '',
      messages.length,
      lastMsg?.id || '',
      lastMsg?.text?.length ?? 0,
      messageSyncSeq,
      showSyncIndicator ? 1 : 0,
      approvals.length,
      questions.length,
      secrets.length,
      activeBot?.busy ? 1 : 0,
      activeBot?.compacting ? 1 : 0,
      toolName || '',
      liveTurn?.segmentSeq ?? -1,
      liveTurn?.text?.length ?? 0,
      liveTurn?.interimText?.length ?? 0,
      liveTurn?.toolCount ?? 0,
      liveTurn?.steps.length ?? 0,
    ].join('|');
    const unchangedLayoutSnap = lastLayoutSnapRef.current === layoutSnap;
    lastLayoutSnapRef.current = layoutSnap;
    if (isNewUserMsg) {
      stickToBottomRef.current = true;
      userScrolledAwayRef.current = false;
    }
    const hasTopScrollReq = Boolean(
      scrollRequest && scrollRequest.botId === activeBotId && scrollRequest.position === 'top'
    );
    const shouldSnapSync =
      syncUpdated &&
      shouldFollowHistorySync(
        userScrolledAwayRef.current,
        hasTopScrollReq,
        Boolean(jumpRequest)
      );
    if (shouldSnapSync) {
      stickToBottomRef.current = true;
      userScrolledAwayRef.current = false;
      if (awayBaselineRef.current) {
        awayBaselineRef.current = null;
        setAwayFromBottom(false);
      }
    }
    if (!switchedBot && !shouldSnapSync && !isNewUserMsg && unchangedLayoutSnap) {
      return;
    }
    let rafId = 0;
    if (
      (switchedBot || shouldSnapSync || isNewUserMsg || (stickToBottomRef.current && !userTouchingRef.current)) &&
      Date.now() > suppressAutoBottomUntilRef.current
    ) {
      sc.scrollTop = sc.scrollHeight;
      lastScrollHeightRef.current = sc.scrollHeight;
      if (switchedBot || shouldSnapSync) {
        rafId = window.requestAnimationFrame(() => {
          const cur = scrollRef.current;
          if (cur && stickToBottomRef.current && !userTouchingRef.current && Date.now() > suppressAutoBottomUntilRef.current) {
            cur.scrollTop = cur.scrollHeight;
            lastScrollHeightRef.current = cur.scrollHeight;
          }
        });
      }
    } else {
      flushScrollContainer();
    }
    messages.forEach((m) => seenIds.add(m.id));
    return () => {
      if (rafId) window.cancelAnimationFrame(rafId);
    };
  }, [
    messages,
    messageSyncSeq,
    showSyncIndicator,
    approvals.length,
    questions.length,
    secrets.length,
    activeBotId,
    activeBot?.busy,
    activeBot?.compacting,
    toolName,
    liveTurn?.text,
    liveTurn?.interimText,
    liveTurn?.segmentSeq,
    liveTurn?.toolCount,
    liveTurn?.steps.length,
    seenIds,
    scrollRequest,
    jumpRequest,
    flushScrollContainer,
  ]);

  const effectiveHarnesses = harnesses ?? settings?.harnesses;

  const availableModes = useMemo<PermissionMode[]>(
    () => resolveHarnessPermissionModes(activeBot?.harness, effectiveHarnesses),
    [effectiveHarnesses, activeBot?.harness]
  );

  const currentMode: PermissionMode = clampPermissionMode(
    activeBot?.permissionMode,
    availableModes
  );

  const [modeBusy, setModeBusy] = useState(false);

  const switchMode = useCallback(
    async (next: PermissionMode) => {
      if (!activeBotId || !onChangePermissionMode || next === currentMode || modeBusy) return;
      setModeBusy(true);
      try {
        await onChangePermissionMode(activeBotId, next);
      } finally {
        setModeBusy(false);
      }
    },
    [activeBotId, currentMode, modeBusy, onChangePermissionMode]
  );

  const handleBeforeSend = useCallback(() => {
    stickToBottomRef.current = true;
    if (awayBaselineRef.current) {
      awayBaselineRef.current = null;
      setAwayFromBottom(false);
    }
  }, []);

  const handleResumeQueue = useCallback(async () => {
    if (!activeBotId) return;
    await resumeBotQueue(activeBotId);
  }, [activeBotId]);

  const handleSteerQueueItem = useCallback(
    async (itemId: number) => {
      if (!activeBotId) return;
      await steerBotQueueItem(activeBotId, itemId);
    },
    [activeBotId]
  );

  const handleEditQueueItem = useCallback(
    async (itemId: number, text: string) => {
      if (!activeBotId) return;
      await updateBotQueueItem(activeBotId, itemId, text);
    },
    [activeBotId]
  );

  const handleDeleteQueueItem = useCallback(
    async (itemId: number) => {
      if (!activeBotId) return;
      await deleteBotQueueItem(activeBotId, itemId);
    },
    [activeBotId]
  );

  const effectiveShowContextStats =
    activeBot?.sessionContext?.showContextStats ?? showContextStats;
  const effectiveFallbackCacheTtlSec =
    activeBot?.sessionContext?.fallbackTtlSec && activeBot.sessionContext.fallbackTtlSec > 0
      ? activeBot.sessionContext.fallbackTtlSec
      : fallbackCacheTtlSec;
  const effectiveContextWindowTokens =
    activeBot?.sessionContext?.contextWindowTokens &&
    activeBot.sessionContext.contextWindowTokens > 0
      ? activeBot.sessionContext.contextWindowTokens
      : contextWindowTokens;

  const headerSubBotSummary = useMemo(() => subBotHeaderSummary(tasks), [tasks]);
  const queuedItems = activeBot?.queuedItems ?? EMPTY_QUEUED_ITEMS;
  const composerTopDock = useMemo(
    () =>
      !inDesktopSidebar && activeBot && onInspectTask ? (
        <TaskStrip bots={bots} tasks={tasks} lang={lang} onInspectTask={onInspectTask} />
      ) : null,
    [inDesktopSidebar, activeBot, onInspectTask, bots, tasks, lang]
  );

  return (
    <div
      id={inDesktopSidebar ? 'deskChatView' : 'chatView'}
      className={`main-pane${inDesktopSidebar ? ' desk-chat-pane' : ' view-pane'}`}
      hidden={inDesktopSidebar ? false : hidden}
      aria-hidden={inDesktopSidebar ? false : viewState !== 'active'}
      data-view-state={inDesktopSidebar ? 'active' : viewState}
      data-view-dir={inDesktopSidebar ? undefined : viewDir}
      data-view-anim={inDesktopSidebar ? '0' : viewAnim ? '1' : '0'}
      style={botAccentStyle}
    >
      <ChatHeader
        inDesktopSidebar={inDesktopSidebar}
        bots={bots}
        activeBot={activeBot}
        takeovers={takeovers}
        activeDeskTarget={activeDeskTarget}
        deskOpen={deskOpen}
        hasUnreadLatestStage={hasUnreadLatestStage}
        subBotSummary={headerSubBotSummary}
        lang={lang}
        onOpenMenu={onOpenMenu}
        onToggleDesktop={onToggleDesktop}
        onOpenStage={onOpenStage}
        onOpenDesktopTarget={onOpenDesktopTarget}
        onSwitchBackLocal={onSwitchBackLocal}
        onResolveTakeover={onResolveTakeover}
        detailOpen={detailOpen}
        onOpenDetail={onOpenDetail}
        onSelectBot={onSelectBot}
        onCloseDesktopChat={onCloseDesktopChat}
        onBackFromDesktop={onBackFromDesktop}
        searchOpen={searchOpen}
        onToggleSearch={canSearch ? (searchOpen ? closeSearch : openSearch) : undefined}
      />

      {canSearch && searchOpen && activeBot && (
        <ChatSearchBar
          lang={lang}
          bots={bots}
          activeBot={activeBot}
          messages={messages}
          inputRef={searchInputRef}
          onQueryChange={setSearchQuery}
          onJump={jumpToMessage}
          onClose={closeSearch}
        />
      )}

      <div className="main-split">
        <div
          ref={chatColRef}
          className={`chat-col${dragging ? ' dragging' : ''}`}
          onDragEnter={(e) => {
            if (!activeBot || !hasTransferFiles(e.dataTransfer)) return;
            e.preventDefault();
            dragDepthRef.current += 1;
            setDragging(true);
          }}
          onDragOver={(e) => {
            if (!activeBot || !hasTransferFiles(e.dataTransfer)) return;
            e.preventDefault();
            try {
              e.dataTransfer.dropEffect = 'copy';
            } catch {}
          }}
          onDragLeave={() => {
            if (dragDepthRef.current <= 0) return;
            dragDepthRef.current -= 1;
            if (dragDepthRef.current === 0) setDragging(false);
          }}
          onDrop={(e) => {
            if (!activeBot || !hasTransferFiles(e.dataTransfer)) return;
            e.preventDefault();
            dragDepthRef.current = 0;
            setDragging(false);
            void extractDroppedFilesAsync(e.nativeEvent).then((files) => {
              if (files.length > 0) {
                uploadFilesRef.current?.(files);
              }
            });
          }}
        >
          <ChatMessageList
            scrollRef={scrollRef}
            onScroll={handleScrollContainer}
            onLayoutSettled={handleLayoutSettled}
            inDesktopSidebar={inDesktopSidebar}
            bots={bots}
            activeBot={activeBot}
            messages={messages}
            messagesLoading={messagesLoading}
            showSyncIndicator={showSyncIndicator}
            tasks={tasks}
            ripples={ripples}
            taskToolMap={taskToolMap}
            timelineItems={timelineItems}
            seenIds={seenIds}
            approvals={approvals}
            questions={questions}
            secrets={secrets}
            showContextStats={effectiveShowContextStats}
            liveTurn={liveTurn}
            canUseTerminal={canUseTerminal}
            lang={lang}
            onOpenCreate={onOpenCreate}
            onOpenCollab={onOpenCollab}
            onOpenStageRef={onOpenStageRef}
            onInspectTask={onInspectTask}
            onInspectRipple={onInspectRipple}
            onCloseRipple={onCloseRipple}
            onPreviewImage={setPreviewImg}
            onReplyMessage={handleReplyMessage}
            onJumpToMessage={jumpToMessage}
            onReplyApproval={onReplyApproval}
            onRespondCard={onRespondCard}
            onReplyQuestion={onReplyQuestion}
            onRespondSecret={onRespondSecret}
            settings={settings}
            harnesses={harnesses}
            models={models}
            modelNames={modelNames}
            onLoadModels={onLoadModels}
            jumpRequest={jumpRequest}
            searchQuery={searchOpen ? searchQuery : ''}
            queuedItems={queuedItems}
            queuedCount={activeBot?.queued ?? 0}
            queueHeld={Boolean(activeBot?.queueHeld)}
            onResumeQueue={activeBotId ? handleResumeQueue : undefined}
            onSteerQueueItem={activeBotId ? handleSteerQueueItem : undefined}
            onEditQueueItem={activeBotId ? handleEditQueueItem : undefined}
            onDeleteQueueItem={activeBotId ? handleDeleteQueueItem : undefined}
          />

          {activeBot && (
            <button
              type="button"
              className={`jump-latest${awayFromBottom ? ' show' : ''}`}
              aria-hidden={!awayFromBottom}
              tabIndex={awayFromBottom ? 0 : -1}
              aria-label={newSinceAway > 0 ? t('jumpToLatestNew', { count: newSinceAway }) : t('jumpToLatest')}
              title={t('jumpToLatest')}
              onClick={jumpToLatest}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M12 5v14M6 13l6 6 6-6" />
              </svg>
              {newSinceAway > 0 && (
                <span className="jump-latest-badge">{newSinceAway > 99 ? '99+' : newSinceAway}</span>
              )}
            </button>
          )}

          <ChatComposerController
            draftKey={draftKey}
            scopeId={activeBotId}
            uploadBotId={activeBotId}
            acBotId={activeBotId}
            pasteEnabled={!hidden && Boolean(activeBotId) && (inDesktopSidebar || !deskOpen)}
            pasteMode="chat"
            optimisticClear
            topDock={composerTopDock}
            running={Boolean(activeBot?.busy || activeBot?.compacting)}
            supportsSteer={Boolean(activeBot?.supportsSteer)}
            queueHeld={Boolean(activeBot?.queueHeld)}
            queuedCount={activeBot?.queued ?? 0}
            queuedItems={queuedItems}
            defaultRunningSendMode={settings?.defaultRunningSendMode}
            onResumeQueue={activeBotId ? handleResumeQueue : undefined}
            onSteerQueueItem={activeBotId ? handleSteerQueueItem : undefined}
            onEditQueueItem={activeBotId ? handleEditQueueItem : undefined}
            onDeleteQueueItem={activeBotId ? handleDeleteQueueItem : undefined}
            composerWrapRef={composerWrapRef}
            inputRef={inputRef}
            uploadFilesRef={uploadFilesRef}
            inDesktopSidebar={inDesktopSidebar}
            activeBot={activeBot}
            settings={settings}
            harnesses={effectiveHarnesses}
            models={models}
            modelNames={modelNames}
            lang={lang}
            dragging={dragging}
            showContextStats={effectiveShowContextStats}
            fallbackCacheTtlSec={effectiveFallbackCacheTtlSec}
            contextWindowTokens={effectiveContextWindowTokens}
            availableModes={availableModes}
            currentMode={currentMode}
            modeBusy={modeBusy}
            canChangeMode={Boolean(onChangePermissionMode)}
            pendingInsert={pendingInsert}
            onConsumePendingInsert={onConsumePendingInsert}
            onSetDragging={setDragging}
            onBeforeSend={handleBeforeSend}
            onSendMessage={onSendMessage}
            replyTo={replyTo}
            onCancelReply={() => setReplyTo(null)}
            onRestoreReply={(r) => setReplyTo((cur) => cur ?? r)}
            onInterrupt={onInterrupt}
            onSwitchMode={switchMode}
            onLoadModels={onLoadModels}
            onUpdateBotRuntime={onUpdateBotRuntime}
          />
          {dragging && (
            <div className="chat-drop-overlay" aria-hidden="true">
              <span>{t('dropFilesHint')}</span>
            </div>
          )}
        </div>
      </div>
      {previewImg && (
        <div
          className="img-lightbox"
          role="dialog"
          aria-modal="true"
          aria-label={previewImg.alt || previewImg.name || t('imageAltFallback')}
          onClick={() => setPreviewImg(null)}
        >
          <img
            src={previewImg.url}
            alt={previewImg.alt || previewImg.name || t('imageAltFallback')}
            onClick={(e) => e.stopPropagation()}
          />
        </div>
      )}
    </div>
  );
};

function isChatFrozen(props: ChatViewProps): boolean {
  return props.hidden || (!props.inDesktopSidebar && props.deskOpen);
}

export const ChatView = React.memo(ChatViewInner, (prev, next) => {
  const prevFrozen = isChatFrozen(prev);
  const nextFrozen = isChatFrozen(next);
  if (prevFrozen && nextFrozen) return true;
  if (prevFrozen !== nextFrozen) return false;
  return shallowPropsEqual(prev, next);
});
