import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type {
  ActiveDesktopTarget,
  BotStatus,
  BotTask,
  ChatMessage,
  HarnessInfo,
  MessageMedia,
  NodeInfo,
  PendingApproval,
  PendingAttachment,
  PendingQuestion,
  PendingSecretRequest,
  PermissionMode,
  ResolvedLang,
  Ripple,
  SecretRespondPayload,
  SettingsData,
  StageRef,
  TakeoverRequest,
} from '../types';
import {
  deleteBotQueueItem,
  deleteStagedAttachment,
  resumeBotQueue,
  steerBotQueueItem,
  updateBotQueueItem,
  uploadBotAttachment,
} from '../lib/api';
import { orderMessagesForDisplay } from '../lib/chatTimeline';
import { countNewSince, shouldFollowHistorySync } from '../lib/chatSearch';
import { botDraftKey, chatDraftStore } from '../lib/chatDrafts';
import { useChatDraft, useDraftAttachments } from '../hooks/useChatDraft';
import { clampPermissionMode, resolveHarnessPermissionModes } from '../lib/composerModel';
import { DEFAULT_CONTEXT_WINDOW_TOKENS } from '../lib/contextStats';
import type { HashRouteScrollRequest } from '../lib/hashRoute';
import { translate } from '../lib/i18n';
import { insertImageTokens, removeImageTokenFromDraft } from '../lib/inlineImages';
import type { LiveTurnState } from '../lib/liveTurn';
import {
  extractClipboardFiles,
  extractDroppedFilesAsync,
  hasTransferFiles,
  isEditableTarget,
  isImageFile,
} from '../lib/composerFiles';
import { botColor, contrastText } from '../lib/theme';
import type { ViewDir, ViewState } from '../lib/useViewTransition';

import { ChatComposer } from './chat/ChatComposer';
import type { BotRuntimePatch } from './chat/ChatSettingsPopover';
import { ChatHeader } from './chat/ChatHeader';
import { ChatMessageList, type TimelineEntry } from './chat/ChatMessageList';
import { ChatSearchBar } from './chat/ChatSearchBar';
import { TaskStrip } from './chat/TaskStrip';
import { subBotHeaderSummary } from '../lib/tasks';
import { isImageMedia, formatFileSize, MessageAttachments } from './chat/MessageAttachments';
import { useChatAutocomplete } from './chat/useChatAutocomplete';

export { isImageMedia, formatFileSize, MessageAttachments };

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
  onSendMessage: (text: string, mediaIds?: string[], mode?: 'steer' | 'queue') => Promise<boolean | void>;
  onInterrupt: () => Promise<void>;
}

export const ChatView: React.FC<ChatViewProps> = ({
  hidden,
  viewState,
  viewDir,
  viewAnim,
  bots,
  activeBot,
  messages,
  messageSyncSeq = 0,
  messagesLoading = false,
  tasks = [],
  ripples = [],
  taskToolMap = {},
  nodes = [],
  seenIds,
  toolName,
  liveTurnMap = {},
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
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const draftKey = botDraftKey(activeBot?.id);
  const [draft, setDraft] = useChatDraft(draftKey);
  const [cursorPos, setCursorPos] = useState(0);
  const [attachments, setAttachments] = useDraftAttachments(draftKey);
  const [dragging, setDragging] = useState(false);
  const dragDepthRef = useRef(0);
  const {
    acRef,
    acContext,
    filteredCommands,
    mentionItems,
    acOpen,
    acIndex,
    setAcIndex,
    setAcDismissed,
    applySlashCommand,
    applyMention,
  } = useChatAutocomplete({
    botId: activeBot?.id,
    draft,
    cursorPos,
    inputRef,
    setDraft,
    setCursorPos,
  });
  const [previewImg, setPreviewImg] = useState<MessageMedia | null>(null);
  const [sendingByBot, setSendingByBot] = useState<Record<string, number>>({});
  const sending = Boolean(activeBot?.id && (sendingByBot[activeBot.id] ?? 0) > 0);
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
  const fileInputRef = useRef<HTMLInputElement>(null);
  const attachmentsRef = useRef<PendingAttachment[]>(attachments);
  const uploadControllersRef = useRef<Map<string, AbortController>>(new Map());
  const activeBotIdRef = useRef<string | undefined>(activeBot?.id);
  const prevScrolledBotIdRef = useRef<string | undefined>(undefined);
  const prevLastMsgIdRef = useRef<string | undefined>(undefined);
  const mountedRef = useRef(true);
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

  attachmentsRef.current = attachments;
  activeBotIdRef.current = activeBot?.id;

  const acListLen = acContext?.kind === 'slash' ? filteredCommands.length : mentionItems.length;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    setCursorPos(chatDraftStore.getText(botDraftKey(activeBot?.id)).length);
    setAcDismissed(false);
    setPreviewImg(null);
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
  }, [activeBot?.id, cancelJumpToBottom]);

  useEffect(() => {
    if (!messagesLoading) {
      setShowSyncIndicator(false);
      return;
    }
    const timer = window.setTimeout(() => {
      setShowSyncIndicator(true);
    }, 120);
    return () => window.clearTimeout(timer);
  }, [activeBot?.id, messagesLoading]);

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
  }, [activeBot?.id, cancelJumpToBottom]);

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

  const jumpToLatest = () => {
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
        handleScrollContainer();
      }, 650);
    } else if (typeof sc.scrollTo === 'function') {
      sc.scrollTo({ top: sc.scrollHeight, behavior: 'auto' });
    } else {
      sc.scrollTop = sc.scrollHeight;
    }
  };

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

  const botAccentStyle: React.CSSProperties | undefined = activeBot
    ? ({
        '--bot-accent': botColor(activeBot.id, bots),
        '--bot-accent-text': contrastText(botColor(activeBot.id, bots)),
      } as React.CSSProperties)
    : undefined;

  useEffect(() => {
    const onDocClick = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (!acRef.current?.contains(target) && !inputRef.current?.contains(target)) {
        setAcDismissed(true);
      }
    };
    document.addEventListener('click', onDocClick);
    return () => document.removeEventListener('click', onDocClick);
  }, [acRef, inputRef, setAcDismissed]);

  useLayoutEffect(() => {
    const ta = inputRef.current;
    if (!ta) return;
    ta.style.height = 'auto';
    if (draft) {
      ta.style.height = `${Math.min(ta.scrollHeight, 200)}px`;
    }
  }, [draft, inputRef]);

  useLayoutEffect(() => {
    const el = composerWrapRef.current;
    const col = chatColRef.current;
    if (!el || !col) return;
    let prevH = 0;
    const sync = () => {
      const h = Math.ceil(el.getBoundingClientRect().height);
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

  const liveTurn = activeBot?.id ? liveTurnMap[activeBot.id] : undefined;
  const handleScrollContainer = useCallback(() => {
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
    const composerH = composerWrapRef.current?.offsetHeight ?? 0;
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

  useEffect(() => {
    const sc = scrollRef.current;
    if (!sc || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => {
      if (stickToBottomRef.current && Date.now() > suppressAutoBottomUntilRef.current && !jumpingToBottomRef.current) {
        sc.scrollTop = sc.scrollHeight;
        lastScrollHeightRef.current = sc.scrollHeight;
      }
      handleScrollContainer();
    });
    ro.observe(sc);
    if (sc.firstElementChild) {
      ro.observe(sc.firstElementChild);
    }
    return () => ro.disconnect();
  }, [activeBot?.id, handleScrollContainer]);

  useEffect(() => {
    if (!scrollRequest || (hidden && !inDesktopSidebar)) return;
    if (scrollRequest.botId !== activeBot?.id) return;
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
      handleScrollContainer();
      settleTimer = window.setTimeout(() => {
        handleScrollContainer();
      }, 360);
    });
    return () => {
      window.cancelAnimationFrame(rafId);
      if (settleTimer) window.clearTimeout(settleTimer);
    };
  }, [scrollRequest, activeBot?.id, hidden, inDesktopSidebar, handleScrollContainer]);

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
    const switchedBot = prevScrolledBotIdRef.current !== activeBot?.id;
    prevScrolledBotIdRef.current = activeBot?.id;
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
    if (isNewUserMsg) {
      stickToBottomRef.current = true;
      userScrolledAwayRef.current = false;
    }
    const hasTopScrollReq = Boolean(
      scrollRequest && scrollRequest.botId === activeBot?.id && scrollRequest.position === 'top'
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
      handleScrollContainer();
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
    activeBot?.id,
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
    handleScrollContainer,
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

  const switchMode = async (next: PermissionMode) => {
    if (!activeBot || !onChangePermissionMode || next === currentMode || modeBusy) return;
    setModeBusy(true);
    try {
      await onChangePermissionMode(activeBot.id, next);
    } finally {
      setModeBusy(false);
    }
  };


  const handleUploadFiles = (fileList: FileList | File[]) => {
    const botId = activeBot?.id;
    if (!botId) return;
    const files = Array.from(fileList);
    if (files.length === 0) return;
    const existingImages = attachments.filter((a) => a.kind === 'image').length;
    const addedImages = files.filter((f) => isImageFile(f)).length;
    if (addedImages > 0) {
      const pos = inputRef.current?.selectionStart ?? cursorPos;
      const { nextDraft, nextCursor } = insertImageTokens(draft, pos, existingImages + 1, addedImages);
      setDraft(nextDraft);
      setCursorPos(nextCursor);
      window.requestAnimationFrame(() => {
        const ta = inputRef.current;
        if (ta) {
          ta.focus();
          ta.setSelectionRange(nextCursor, nextCursor);
        }
      });
    }
    const startSingleUpload = (localId: string, file: File, targetBotId: string) => {
      const prevCtrl = uploadControllersRef.current.get(localId);
      if (prevCtrl) prevCtrl.abort();
      const ctrl = new AbortController();
      uploadControllersRef.current.set(localId, ctrl);
      void uploadBotAttachment(targetBotId, file, {
        signal: ctrl.signal,
        onProgress: (pct) => {
          if (!mountedRef.current || activeBotIdRef.current !== targetBotId) return;
          setAttachments((prev) =>
            prev.map((a) => (a.id === localId ? { ...a, progress: pct } : a))
          );
        },
      })
        .then((res) => {
          uploadControllersRef.current.delete(localId);
          if (!mountedRef.current || activeBotIdRef.current !== targetBotId) return;
          setAttachments((prev) =>
            prev.map((a) =>
              a.id === localId
                ? {
                    ...a,
                    media: res.media,
                    name: res.media.name || a.name,
                    kind: res.media.kind === 'image' ? 'image' : 'file',
                    uploading: false,
                    progress: 100,
                    error: undefined,
                  }
                : a
            )
          );
        })
        .catch((err) => {
          uploadControllersRef.current.delete(localId);
          if (ctrl.signal.aborted) return;
          if (!mountedRef.current || activeBotIdRef.current !== targetBotId) return;
          setAttachments((prev) =>
            prev.map((a) =>
              a.id === localId
                ? {
                    ...a,
                    uploading: false,
                    progress: undefined,
                    error: err instanceof Error ? err.message : t('uploadFailed'),
                  }
                : a
            )
          );
        });
    };

    for (const file of files) {
      const localId = `tmp_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;
      const isImg = isImageFile(file);
      const previewUrl = isImg ? URL.createObjectURL(file) : undefined;
      setAttachments((prev) => [
        ...prev,
        {
          id: localId,
          name: file.name || 'file',
          kind: isImg ? 'image' : 'file',
          previewUrl,
          uploading: true,
          progress: 0,
          file,
        },
      ]);
      startSingleUpload(localId, file, botId);
    }
  };

  const retryAttachment = (id: string) => {
    if (!activeBot) return;
    const target = attachments.find((a) => a.id === id);
    if (!target?.file) return;
    const botId = activeBot.id;
    const file = target.file;
    setAttachments((prev) =>
      prev.map((a) =>
        a.id === id ? { ...a, uploading: true, progress: 0, error: undefined } : a
      )
    );
    const prevCtrl = uploadControllersRef.current.get(id);
    if (prevCtrl) prevCtrl.abort();
    const ctrl = new AbortController();
    uploadControllersRef.current.set(id, ctrl);
    void uploadBotAttachment(botId, file, {
      signal: ctrl.signal,
      onProgress: (pct) => {
        if (!mountedRef.current || activeBotIdRef.current !== botId) return;
        setAttachments((prev) =>
          prev.map((a) => (a.id === id ? { ...a, progress: pct } : a))
        );
      },
    })
      .then((res) => {
        uploadControllersRef.current.delete(id);
        if (!mountedRef.current || activeBotIdRef.current !== botId) return;
        setAttachments((prev) =>
          prev.map((a) =>
            a.id === id
              ? {
                  ...a,
                  media: res.media,
                  name: res.media.name || a.name,
                  kind: res.media.kind === 'image' ? 'image' : 'file',
                  uploading: false,
                  progress: 100,
                  error: undefined,
                }
              : a
          )
        );
      })
      .catch((err) => {
        uploadControllersRef.current.delete(id);
        if (ctrl.signal.aborted) return;
        if (!mountedRef.current || activeBotIdRef.current !== botId) return;
        setAttachments((prev) =>
          prev.map((a) =>
            a.id === id
              ? {
                  ...a,
                  uploading: false,
                  progress: undefined,
                  error: err instanceof Error ? err.message : t('uploadFailed'),
                }
              : a
          )
        );
      });
  };

  const removeAttachment = (id: string) => {
    const ctrl = uploadControllersRef.current.get(id);
    if (ctrl) {
      ctrl.abort();
      uploadControllersRef.current.delete(id);
    }
    const target = attachments.find((a) => a.id === id);
    if (target?.media?.id && activeBot) {
      void deleteStagedAttachment(activeBot.id, target.media.id);
    }
    if (target?.kind === 'image') {
      const imgList = attachments.filter((a) => a.kind === 'image');
      const removedIdx = imgList.findIndex((a) => a.id === id) + 1;
      if (removedIdx > 0) {
        setDraft((prev) => removeImageTokenFromDraft(prev, removedIdx));
      }
    }
    setAttachments((prev) => {
      const found = prev.find((a) => a.id === id);
      if (found?.previewUrl) URL.revokeObjectURL(found.previewUrl);
      return prev.filter((a) => a.id !== id);
    });
  };

  const readyAttachments = attachments.filter((a) => a.media?.id && !a.uploading && !a.error);
  const readyMediaIds = readyAttachments.map((a) => a.media!.id);
  const hasUploading = attachments.some((a) => a.uploading);
  const hasContent = Boolean(draft.trim()) || readyMediaIds.length > 0;
  const stopMode = Boolean(activeBot?.busy || activeBot?.compacting) && !hasContent;
  const canSend = stopMode || (hasContent && !hasUploading && !sending && Boolean(activeBot));

  const handleSend = async (mode?: 'steer' | 'queue') => {
    if (stopMode) {
      await onInterrupt();
      return;
    }
    const rawDraft = draft;
    const text = rawDraft.trim();
    if ((!text && readyMediaIds.length === 0) || hasUploading || sending || !activeBot) return;
    const sendBotId = activeBot.id;
    const sentMediaIds = [...readyMediaIds];
    const sentAttIds = new Set(readyAttachments.map((a) => a.id));
    const optimisticCleared = activeBotIdRef.current === sendBotId;
    stickToBottomRef.current = true;
    if (awayBaselineRef.current) {
      awayBaselineRef.current = null;
      setAwayFromBottom(false);
    }
    if (optimisticCleared) {
      setDraft('');
      setCursorPos(0);
      setAcDismissed(false);
    }
    setSendingByBot((prev) => ({ ...prev, [sendBotId]: (prev[sendBotId] ?? 0) + 1 }));
    let ok = false;
    try {
      const res = await onSendMessage(text, sentMediaIds, mode);
      ok = res !== false;
    } catch {
      ok = false;
    } finally {
      if (mountedRef.current) {
        setSendingByBot((prev) => {
          const nextCount = (prev[sendBotId] ?? 1) - 1;
          if (nextCount <= 0) {
            if (!(sendBotId in prev)) return prev;
            const next = { ...prev };
            delete next[sendBotId];
            return next;
          }
          return { ...prev, [sendBotId]: nextCount };
        });
      }
    }
    if (!mountedRef.current || activeBotIdRef.current !== sendBotId) return;
    if (!ok) {
      if (optimisticCleared) {
        setDraft((cur) => (cur === '' ? rawDraft : cur));
      }
      return;
    }
    setAttachments((prev) => {
      const kept: PendingAttachment[] = [];
      for (const a of prev) {
        if (sentAttIds.has(a.id)) {
          if (a.previewUrl) URL.revokeObjectURL(a.previewUrl);
        } else {
          kept.push(a);
        }
      }
      return kept;
    });
  };

  useEffect(() => {
    if (!pendingInsert || !pendingInsert.text) return;
    if (pendingInsert.botId && pendingInsert.botId !== activeBot?.id) return;
    setDraft((prev) => {
      const needsSpace = prev.length > 0 && !/\s$/.test(prev);
      return prev + (needsSpace ? ' ' : '') + pendingInsert.text;
    });
    onConsumePendingInsert?.(pendingInsert.seq);
    window.requestAnimationFrame(() => inputRef.current?.focus());
  }, [pendingInsert?.seq, activeBot?.id]);


  const handleUploadFilesRef = useRef(handleUploadFiles);
  handleUploadFilesRef.current = handleUploadFiles;

  useEffect(() => {
    if (hidden || !activeBot?.id) return;
    if (!inDesktopSidebar && deskOpen) return;
    const onDocPaste = (e: ClipboardEvent) => {
      if (e.defaultPrevented) return;
      const active = document.activeElement;
      if (active === inputRef.current) return;
      if (isEditableTarget(active) || isEditableTarget(e.target)) return;
      if (document.querySelector('.dlg-wrap.open, .img-lightbox, .panel.open')) return;
      if (inDesktopSidebar) {
        const inSideChat = active instanceof Element && Boolean(active.closest('#deskChatSide'));
        const hasVisibleSubchat = Boolean(document.querySelector('.stage-body .subchat-shell'));
        if (!inSideChat && hasVisibleSubchat) return;
      }
      const files = extractClipboardFiles(e);
      if (files.length > 0) {
        e.preventDefault();
        handleUploadFilesRef.current(files);
      }
    };
    document.addEventListener('paste', onDocPaste);
    return () => document.removeEventListener('paste', onDocPaste);
  }, [hidden, activeBot?.id, inDesktopSidebar, deskOpen, inputRef]);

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
                handleUploadFiles(files);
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
            queuedItems={activeBot?.queuedItems ?? []}
            queuedCount={activeBot?.queued ?? 0}
            queueHeld={Boolean(activeBot?.queueHeld)}
            onResumeQueue={
              activeBot
                ? async () => {
                    await resumeBotQueue(activeBot.id);
                  }
                : undefined
            }
            onSteerQueueItem={
              activeBot
                ? async (itemId) => {
                    await steerBotQueueItem(activeBot.id, itemId);
                  }
                : undefined
            }
            onEditQueueItem={
              activeBot
                ? async (itemId, text) => {
                    await updateBotQueueItem(activeBot.id, itemId, text);
                  }
                : undefined
            }
            onDeleteQueueItem={
              activeBot
                ? async (itemId) => {
                    await deleteBotQueueItem(activeBot.id, itemId);
                  }
                : undefined
            }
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

          <ChatComposer
            topDock={
              !inDesktopSidebar && activeBot && onInspectTask ? (
                <TaskStrip
                  bots={bots}
                  tasks={tasks}
                  lang={lang}
                  onInspectTask={onInspectTask}
                />
              ) : null
            }
            running={Boolean(activeBot?.busy || activeBot?.compacting)}
            supportsSteer={Boolean(activeBot?.supportsSteer)}
            queueHeld={Boolean(activeBot?.queueHeld)}
            queuedCount={activeBot?.queued ?? 0}
            queuedItems={activeBot?.queuedItems ?? []}
            defaultRunningSendMode={settings?.defaultRunningSendMode}
            onResumeQueue={
              activeBot
                ? async () => {
                    await resumeBotQueue(activeBot.id);
                  }
                : undefined
            }
            onSteerQueueItem={
              activeBot
                ? async (itemId) => {
                    await steerBotQueueItem(activeBot.id, itemId);
                  }
                : undefined
            }
            onEditQueueItem={
              activeBot
                ? async (itemId, text) => {
                    await updateBotQueueItem(activeBot.id, itemId, text);
                  }
                : undefined
            }
            onDeleteQueueItem={
              activeBot
                ? async (itemId) => {
                    await deleteBotQueueItem(activeBot.id, itemId);
                  }
                : undefined
            }
            composerWrapRef={composerWrapRef}
            fileInputRef={fileInputRef}
            inputRef={inputRef}
            acRef={acRef}
            inDesktopSidebar={inDesktopSidebar}
            activeBot={activeBot}
            settings={settings}
            harnesses={effectiveHarnesses}
            models={models}
            modelNames={modelNames}
            lang={lang}
            draft={draft}
            dragging={dragging}
            showContextStats={effectiveShowContextStats}
            fallbackCacheTtlSec={effectiveFallbackCacheTtlSec}
            contextWindowTokens={effectiveContextWindowTokens}
            attachments={attachments}
            canSend={canSend}
            stopMode={stopMode}
            availableModes={availableModes}
            currentMode={currentMode}
            modeBusy={modeBusy}
            acContext={acContext}
            acOpen={acOpen}
            acIndex={acIndex}
            acListLen={acListLen}
            canChangeMode={Boolean(onChangePermissionMode)}
            filteredCommands={filteredCommands}
            mentionItems={mentionItems}
            onSetDraft={setDraft}
            onSetCursorPos={setCursorPos}
            onSetDragging={setDragging}
            onSetAcDismissed={setAcDismissed}
            onSetAcIndex={setAcIndex}
            onUploadFiles={handleUploadFiles}
            onRemoveAttachment={removeAttachment}
            onRetryAttachment={retryAttachment}
            onSend={handleSend}
            onSwitchMode={switchMode}
            onLoadModels={onLoadModels}
            onUpdateBotRuntime={onUpdateBotRuntime}
            onApplySlashCommand={applySlashCommand}
            onApplyMention={applyMention}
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
