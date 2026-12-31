import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'; import { createPortal } from 'react-dom'; import type { BotStatus, BotTask, ChatMessage, PendingApproval, PendingQuestion, PendingSecretRequest, ResolvedLang, TakeoverRequest } from '../types'; import { isUnsupportedCapabilityError, searchGlobalMessages } from '../lib/api'; import { botDraftKey } from '../lib/chatDrafts'; import { CHAT_SEARCH_MAX_CHARS, GLOBAL_SEARCH_LIMIT, splitHighlight, type HistoryHit } from '../lib/chatSearch'; import { clearActiveComposerAttachmentDrag, getActiveComposerAttachmentDrag, isComposerAttachmentDrag, subscribeComposerAttachmentDrag, type ComposerAttachmentDragPayload } from '../lib/composerAttachmentActions'; import type { LiveTurnState } from '../lib/liveTurn'; import { useSidebarLiveTurns } from '../lib/liveTurnStore'; import { useTaskToolsMap } from '../lib/taskStreamStore'; import { prefersReducedMotion } from '../lib/reducedMotion'; import { createBotGroup, dissolveBotGroup, groupIdForBot, loadBotListLayout, moveBotToGroup, pinnedIdsEqual, renameBotGroup, reorderManualBot, reorderManualGroup, reorderPinnedBots, resolveBotList, saveBotListLayout, setPinnedIds, setSortMode, toggleBotGroupCollapsed, togglePinBot, type BotGroup, type BotListLayoutState } from '../lib/botListLayout'; import { translate } from '../lib/i18n'; import { pebbleMoodFor, type PebbleMood } from '../lib/pebbleAvatar'; import { isCrossBotTask, isSubBotBlocked, isSubBotRunning, subBotHeaderSummary, subBotLabel } from '../lib/tasks'; import { botColor, formatShortTime, plainPreviewText } from '../lib/theme'; import { BotAvatar } from './BotAvatar'; const EMPTY_BOTS: BotStatus[] = []; const EMPTY_TASKS: BotTask[] = []; const EMPTY_TIMESTAMPS: Record<string, string> = {}; const EMPTY_MANUAL_UNREAD: Record<string, boolean> = {}; const PINNED_MIGRATED_KEY = 'bothub.pinnedBotsMigrated'; type DragPayload = | { kind: 'pinned'; id: string; } | { kind: 'bot'; id: string; } | { kind: 'group'; id: string; };
type ContextMenuState = | { kind: 'bot'; bot: BotStatus; pinned: boolean; x: number; y: number; } | { kind: 'group'; group: BotGroup; x: number; y: number; }; type GroupModalState = | { mode: 'create'; initialBotId: string | null; } | { mode: 'rename'; groupId: string; initialName: string; }; type GlobalSearchState = | { status: 'idle'; } | { status: 'loading'; query: string; } | { status: 'done'; query: string; hits: HistoryHit[]; hasMore: boolean; nextBefore?: string; loadingMore?: boolean; } | { status: 'error'; query: string; }; interface SidebarBotListProps { bots: BotStatus[]; activeBotId: string | null; lastMessages: Record<string, ChatMessage>; unread: Record<string, number>; manualUnread?: Record<string, boolean>; toolUse: Record<string, string>; liveTurns?: Record<string, Pick<LiveTurnState, 'lastTool' | 'interimKind'>>; tasksMap?: Record<string, BotTask[]>; taskToolMap?: Record<string, string>; takeovers: TakeoverRequest[]; approvals: PendingApproval[]; questions: PendingQuestion[]; secrets: PendingSecretRequest[]; filter: string; lang: ResolvedLang; connecting: boolean; connError: string; canGlobalSearch?: boolean; filterInputRef: React.RefObject<HTMLInputElement | null>; onFilterChange: (v: string) => void; onSelectBot: (id: string) => void; onSelectSearchHit?: (botId: string, messageId: string) => void; onGlobalSearchUnsupported?: () => void; onToggleUnread?: (id: string) => void; onDropComposerAttachment?: (targetBotId: string, payload: ComposerAttachmentDragPayload, mode: 'move' | 'copy') => void; serverPinnedBots?: string[]; serverPinnedBotsUpdatedAt?: string; settingsLoaded?: boolean; pinnedSyncInFlight?: boolean; onSyncPinnedBots?: (pinnedIds: string[]) => void; banners?: React.ReactNode; }
interface SidebarBotRowProps { bot: BotStatus; color: string; selected: boolean; pinned: boolean; lastMsg?: ChatMessage; unreadCount: number; isManualUnread: boolean; tool: string; interimKind?: string; botTasks: BotTask[]; activeSubTool: string; hasTakeover: boolean; hasApproval: boolean; hasSecret: boolean; hasQuestion: boolean; isDragging: boolean; isAttDropTarget: boolean; dragKind: 'pinned' | 'bot' | null; lang: ResolvedLang; onSelectBot: (id: string) => void; onOpenBotMenu: (e: React.MouseEvent, bot: BotStatus, pinned: boolean) => void; onDragStartRow: (e: React.DragEvent, kind: 'pinned' | 'bot', id: string) => void; onDragOverRow: (e: React.DragEvent, kind: 'pinned' | 'bot' | null, id: string) => void; onDragLeaveRow: (e: React.DragEvent, id: string) => void; onDropRow: (e: React.DragEvent, id: string) => void; onDragEndRow: () => void; }
const SidebarBotRow = React.memo<SidebarBotRowProps>(
  ({ bot: b, color, selected, pinned, lastMsg: m, unreadCount, isManualUnread, tool, interimKind, botTasks, activeSubTool, hasTakeover, hasApproval, hasSecret, hasQuestion, isDragging, isAttDropTarget, dragKind, lang, onSelectBot, onOpenBotMenu, onDragStartRow, onDragOverRow, onDragLeaveRow, onDropRow, onDragEndRow }) => {
    const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const plainText = useMemo(() => (m?.text ? plainPreviewText(m.text, lang) : ''), [m?.id, m?.text, lang]); const shortTime = useMemo(() => formatShortTime(m?.createdAt, lang), [m?.id, m?.createdAt, lang]); const unreadDot = unreadCount > 0 ? <span className="unread-badge" aria-label={`${t('unreadMessages')}: ${unreadCount}`}>{unreadCount > 99 ? '99+' : unreadCount}</span> : isManualUnread ? <span className="unread-dot" aria-label={t('unreadMessages')} /> : null;
    const subSummary = useMemo(() => subBotHeaderSummary(botTasks), [botTasks]);
    const subBotBusyCount = subSummary.runningCount + subSummary.blockedCount;
    const subBotWaiting = subSummary.blockedCount > 0;
    const parentWaiting = hasTakeover || hasSecret || hasApproval || hasQuestion;
    const parentWorking = Boolean(b.busy || b.compacting);
    const avatarMood: PebbleMood = parentWaiting || subBotWaiting ? 'wait' : b.compacting ? 'think' : b.busy ? pebbleMoodFor(tool, interimKind, false) : '';
    let previewNode: React.ReactNode;
    if (hasTakeover) {
      previewNode = (<div className="pv run"><span>{t('takeoverWaitingBadge')}</span>{unreadDot}</div>);
    } else if (hasSecret) {
      previewNode = (<div className="pv run"><span>{t('secretWaitingBadge')}</span>{unreadDot}</div>);
    } else if (hasApproval) {
      previewNode = (<div className="pv run"><span>{t('approvalWaitingBadge')}</span>{unreadDot}</div>);
    } else if (hasQuestion) {
      previewNode = (<div className="pv run"><span>{t('questionWaitingBadge')}</span>{unreadDot}</div>);
    } else if (subBotWaiting) {
      const blockedFirst = botTasks.find((tk) => !isCrossBotTask(tk) && isSubBotBlocked(tk.status, tk.stalledAt));
      const blockedText = subSummary.blockedCount === 1 && blockedFirst ? `${subBotLabel(blockedFirst)} · ${t('subBotBlockedCount', { n: 1 })}` : t('subBotBlockedCount', { n: subSummary.blockedCount });
      previewNode = (<div className="pv run"><span>{blockedText}</span>{unreadDot}</div>);
    } else if (parentWorking) {
      const baseText = b.compacting ? t('compactingContext') : tool ? t('callingTool', { tool }) : t('processing');
      const fullText = subSummary.runningCount > 0 ? `${baseText} · ${t('subBotRunningCount', { n: subSummary.runningCount })}` : baseText;
      previewNode = (<div className="pv run"><span>{fullText}</span>{unreadDot}</div>);
    } else if (subSummary.runningCount > 0) {
      const runningFirst = botTasks.find((tk) => !isCrossBotTask(tk) && isSubBotRunning(tk.status));
      const subText = subSummary.runningCount === 1 && runningFirst ? (activeSubTool ? `${subBotLabel(runningFirst)} · ${activeSubTool}` : `${subBotLabel(runningFirst)} · ${t('processing')}`) : t('subBotRunningCount', { n: subSummary.runningCount });
      previewNode = (<div className="pv run"><span>{subText}</span>{unreadDot}</div>);
    } else if ((b.routineErrorCount || 0) > 0) {
      previewNode = (<div className="pv err"><span>{t('rtBannerErrors', { n: b.routineErrorCount || 0 })}</span>{unreadDot}</div>);
    } else if (unreadCount === 0 && !isManualUnread && (b.pendingWakeups || []).some((w) => !w.status || w.status === 'pending')) {
      const pendingWakeupCount = (b.pendingWakeups || []).filter((w) => !w.status || w.status === 'pending').length;
      previewNode = (<div className="pv empty"><span>{t('wakeupSidebarPending', { n: pendingWakeupCount })}</span></div>);
    } else if (!m) {
      previewNode = (<div className="pv empty"><span>{b.description || t('noMessages')}</span>{unreadDot}</div>);
    } else {
      const who = m.role === 'user' ? t('youPrefix') : m.role === 'bot_out' ? `→ ${(m.to || '').replace(/^bot:/, '')}: ` : ''; const att = m.media && m.media.length > 0 ? m.media[0] : null; const attPreview = att ? att.kind === 'file' || (att.kind !== 'image' && att.mimeType && !att.mimeType.startsWith('image/')) ? `[${t('fileAltFallback')}] ${att.name || ''}`.trim() : `[${t('imageAltFallback')}]` : ''; const cardPreview = m.role === 'card' && m.card ? `${t('cardPreviewPrefix')}${m.card.title}`.trim() : ''; const stagePreview = m.role === 'stage' && m.stage ? m.stage.title || m.stage.path || (m.stage.kind === 'desktop' ? t('stageDesktopTab') : m.stage.kind === 'files' ? t('stageFilesTab') : m.stage.kind) : ''; const basePreview = cardPreview || stagePreview || plainText || attPreview; const previewTxt = m.role === 'agent_reply' ? basePreview ? t('agentReplyPreview', { text: basePreview }) : t('agentReplyLabel') : basePreview; previewNode = (<div className="pv"><span>{who} {previewTxt}</span>{unreadDot}</div>);
    }
    const flipKey = pinned ? `pinned:${b.id}` : `bot:${b.id}`; return (<button type="button" className={`item${selected ? ' on' : ''}${isDragging ? ' is-dragging' : ''}${isAttDropTarget ? ' is-att-drop-target' : ''}`} data-bot={b.id} data-flip-key={flipKey} title={b.description || b.name} draggable={Boolean(dragKind)} onClick={() => onSelectBot(b.id)} onContextMenu={(e) => onOpenBotMenu(e, b, pinned)} onDragStart={(e) => { if (dragKind) onDragStartRow(e, dragKind, b.id); }} onDragOver={(e) => onDragOverRow(e, dragKind, b.id)} onDragLeave={(e) => onDragLeaveRow(e, b.id)} onDrop={(e) => onDropRow(e, b.id)} onDragEnd={onDragEndRow}><BotAvatar id={b.id} bots={EMPTY_BOTS} avatar={b.avatar} color={color} busy={parentWorking} mood={avatarMood} subBotBusyCount={subBotBusyCount} subBotWaiting={subBotWaiting} /><div className="txt"><div className="nm"><div className="nm-main"><span className="nm-text">{b.name}</span>{b.tag ? <span className="bot-tag">{b.tag}</span> : null}</div><time>{shortTime}</time></div>{previewNode}</div></button>);
  }
);
const SidebarBotListInner: React.FC<SidebarBotListProps> = ({ bots, activeBotId, lastMessages, unread, manualUnread = EMPTY_MANUAL_UNREAD, toolUse, liveTurns, tasksMap, taskToolMap, takeovers, approvals, questions, secrets, filter, lang, connecting, connError, canGlobalSearch = false, filterInputRef, onFilterChange, onSelectBot, onSelectSearchHit, onGlobalSearchUnsupported, onToggleUnread, onDropComposerAttachment, serverPinnedBots, serverPinnedBotsUpdatedAt, settingsLoaded = false, pinnedSyncInFlight = false, onSyncPinnedBots, banners }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]); const storeLiveTurns = useSidebarLiveTurns(); const effectiveLiveTurns = liveTurns ?? storeLiveTurns; const storeTaskTools = useTaskToolsMap(); const effectiveTaskToolMap = taskToolMap ?? storeTaskTools; const [layout, setLayout] = useState<BotListLayoutState>(() => loadBotListLayout()); const layoutRef = useRef(layout); layoutRef.current = layout; const [globalSearch, setGlobalSearch] = useState<GlobalSearchState>({ status: 'idle' }); const globalSearchMoreCtrlRef = useRef<AbortController | null>(null); const [sortMenuOpen, setSortMenuOpen] = useState(false); const [sortMenuPos, setSortMenuPos] = useState<{ left: number; top: number } | null>(null); const [ctxMenu, setCtxMenu] = useState<ContextMenuState | null>(null); const [ctxMenuPos, setCtxMenuPos] = useState<{ left: number; top: number } | null>(null); const [groupModal, setGroupModal] = useState<GroupModalState | null>(null); const [groupNameDraft, setGroupNameDraft] = useState(''); const [dragging, setDragging] = useState<DragPayload | null>(null); const draggingRef = useRef<DragPayload | null>(null); draggingRef.current = dragging; const [dropGroupId, setDropGroupId] = useState<string | null>(null); const [attDropBotId, setAttDropBotId] = useState<string | null>(null); const sortWrapRef = useRef<HTMLDivElement | null>(null); const sortMenuRef = useRef<HTMLDivElement | null>(null); const ctxMenuRef = useRef<HTMLDivElement | null>(null); const listRef = useRef<HTMLElement | null>(null); const modalInputRef = useRef<HTMLInputElement | null>(null); const prevRectsRef = useRef<Map<string, number> | null>(null); const allBotIds = useMemo(() => bots.map((b) => b.id), [bots]);
  useEffect(() => {
    const unsub = subscribeComposerAttachmentDrag((payload) => {
      if (!payload) setAttDropBotId(null);
    });
    const onWinDragEnd = () => setAttDropBotId(null);
    window.addEventListener('dragend', onWinDragEnd);
    return () => {
      unsub();
      window.removeEventListener('dragend', onWinDragEnd);
    };
  }, []);
  const botById = useMemo(() => { const map = new Map<string, BotStatus>(); for (const b of bots) map.set(b.id, b); return map; }, [bots]);
  const trimmedFilter = filter.trim();
  useEffect(() => {
    globalSearchMoreCtrlRef.current?.abort();
    globalSearchMoreCtrlRef.current = null;
    if (!canGlobalSearch || !trimmedFilter) {
      setGlobalSearch({ status: 'idle' });
      return;
    }
    const ctrl = new AbortController();
    const timer = window.setTimeout(() => {
      setGlobalSearch({ status: 'loading', query: trimmedFilter });
      void searchGlobalMessages(trimmedFilter, { limit: GLOBAL_SEARCH_LIMIT, maxChars: CHAT_SEARCH_MAX_CHARS, signal: ctrl.signal })
        .then((res) => {
          if (ctrl.signal.aborted) return;
          setGlobalSearch({ status: 'done', query: trimmedFilter, hits: res.hits, hasMore: res.hasMore, nextBefore: res.nextBefore });
        })
        .catch((err) => {
          if (ctrl.signal.aborted) return;
          if (isUnsupportedCapabilityError(err)) {
            onGlobalSearchUnsupported?.();
            setGlobalSearch({ status: 'idle' });
            return;
          }
          setGlobalSearch({ status: 'error', query: trimmedFilter });
        });
    }, 220);
    return () => {
      window.clearTimeout(timer);
      ctrl.abort();
    };
  }, [canGlobalSearch, trimmedFilter, onGlobalSearchUnsupported]);
  const handleLoadMoreGlobalSearch = useCallback(() => {
    if (globalSearch.status !== 'done' || !globalSearch.hasMore || !globalSearch.nextBefore || globalSearch.loadingMore) return;
    globalSearchMoreCtrlRef.current?.abort();
    const ctrl = new AbortController();
    globalSearchMoreCtrlRef.current = ctrl;
    const targetQuery = globalSearch.query;
    const beforeCursor = globalSearch.nextBefore;
    setGlobalSearch((prev) => (prev.status === 'done' && prev.query === targetQuery ? { ...prev, loadingMore: true } : prev));
    void searchGlobalMessages(targetQuery, { before: beforeCursor, limit: GLOBAL_SEARCH_LIMIT, maxChars: CHAT_SEARCH_MAX_CHARS, signal: ctrl.signal })
      .then((res) => {
        if (ctrl.signal.aborted) return;
        setGlobalSearch((prev) => {
          if (prev.status !== 'done' || prev.query !== targetQuery) return prev;
          const seen = new Set(prev.hits.map((h) => h.messageId));
          const extra = res.hits.filter((h) => !seen.has(h.messageId));
          return {
            ...prev,
            hits: [...prev.hits, ...extra],
            hasMore: res.hasMore && extra.length > 0,
            nextBefore: res.nextBefore,
            loadingMore: false,
          };
        });
      })
      .catch(() => {
        if (ctrl.signal.aborted) return;
        setGlobalSearch((prev) => (prev.status === 'done' && prev.query === targetQuery ? { ...prev, loadingMore: false } : prev));
      });
  }, [globalSearch]);
  const needsTimestamps = layout.sortMode === 'recent' || Boolean(filter.trim());
  const lastTimestamps = useMemo(() => { if (!needsTimestamps) return EMPTY_TIMESTAMPS; const out: Record<string, string> = {}; for (const [k, v] of Object.entries(lastMessages)) { if (v?.createdAt) out[k] = v.createdAt; } return out; }, [needsTimestamps, lastMessages]); const resolved = useMemo(() => resolveBotList(layout, bots, lastTimestamps, filter), [layout, bots, lastTimestamps, filter]); const captureRects = useCallback(() => { if (prefersReducedMotion()) { prevRectsRef.current = null; return; } const root = listRef.current; if (!root) return; const map = new Map<string, number>(); root.querySelectorAll<HTMLElement>('[data-flip-key]').forEach((el) => { const k = el.dataset.flipKey; if (k) map.set(k, el.getBoundingClientRect().top); }); prevRectsRef.current = map; }, []);
  useLayoutEffect(() => { const prev = prevRectsRef.current; prevRectsRef.current = null; if (!prev || !listRef.current) return; const nodes = listRef.current.querySelectorAll<HTMLElement>('[data-flip-key]'); nodes.forEach((el) => { const k = el.dataset.flipKey; if (!k) return; const oldTop = prev.get(k); if (oldTop === undefined) return; const deltaY = oldTop - el.getBoundingClientRect().top; if (Math.abs(deltaY) < 1) return; el.animate([{ transform: `translateY(${deltaY}px)` }, { transform: 'translateY(0)' }], { duration: 220, easing: 'cubic-bezier(0.22, 1, 0.36, 1)' }); }); }, [layout]); const mutateLayout = useCallback((fn: (prev: BotListLayoutState) => BotListLayoutState, animate = true) => { const prev = layoutRef.current; const next = fn(prev); if (next === prev) return; if (animate) captureRects(); layoutRef.current = next; saveBotListLayout(next); setLayout(next); if (!pinnedIdsEqual(prev.pinnedIds, next.pinnedIds)) { onSyncPinnedBots?.(next.pinnedIds); } }, [captureRects, onSyncPinnedBots]);
  useEffect(() => { if (!settingsLoaded || pinnedSyncInFlight) return; if (serverPinnedBotsUpdatedAt) { try { localStorage.setItem(PINNED_MIGRATED_KEY, '1'); } catch {} const serverPinned = Array.isArray(serverPinnedBots) ? serverPinnedBots : []; const prev = layoutRef.current; const next = setPinnedIds(prev, serverPinned); if (next !== prev) { captureRects(); layoutRef.current = next; saveBotListLayout(next); setLayout(next); } return; } if (bots.length === 0) return; let migrated = false; try { migrated = localStorage.getItem(PINNED_MIGRATED_KEY) === '1'; } catch {} if (migrated) return; try { localStorage.setItem(PINNED_MIGRATED_KEY, '1'); } catch {} const validSet = new Set(bots.map((b) => b.id)); const seed = layoutRef.current.pinnedIds.filter((id) => validSet.has(id)); if (seed.length > 0) { onSyncPinnedBots?.(seed); } }, [bots, captureRects, onSyncPinnedBots, pinnedSyncInFlight, serverPinnedBots, serverPinnedBotsUpdatedAt, settingsLoaded]);
  useEffect(() => { if (!sortMenuOpen) { setSortMenuPos(null); return; } const onPointerDown = (e: PointerEvent) => { const target = e.target as Node; if (!sortWrapRef.current?.contains(target) && !sortMenuRef.current?.contains(target)) setSortMenuOpen(false); }; const onKeyDown = (e: KeyboardEvent) => { if (e.key === 'Escape') setSortMenuOpen(false); }; const onClose = () => setSortMenuOpen(false); document.addEventListener('pointerdown', onPointerDown); document.addEventListener('keydown', onKeyDown); window.addEventListener('resize', onClose); return () => { document.removeEventListener('pointerdown', onPointerDown); document.removeEventListener('keydown', onKeyDown); window.removeEventListener('resize', onClose); }; }, [sortMenuOpen]);
  useLayoutEffect(() => {
    if (!sortMenuOpen) return;
    const anchor = sortWrapRef.current;
    if (!anchor) return;
    const anchorRect = anchor.getBoundingClientRect();
    const menuRect = sortMenuRef.current?.getBoundingClientRect();
    const menuW = menuRect?.width || 172;
    const menuH = menuRect?.height || 132;
    const margin = 8;
    const left = Math.max(margin, Math.min(anchorRect.right - menuW, window.innerWidth - menuW - margin));
    const top = Math.max(margin, Math.min(anchorRect.bottom + 6, window.innerHeight - menuH - margin));
    setSortMenuPos((prev) => (prev && prev.left === left && prev.top === top ? prev : { left, top }));
  }, [sortMenuOpen, lang]);
  useEffect(() => { if (!ctxMenu) { setCtxMenuPos(null); return; } const onPointerDown = (e: PointerEvent) => { if (!ctxMenuRef.current?.contains(e.target as Node)) setCtxMenu(null); }; const onKeyDown = (e: KeyboardEvent) => { if (e.key === 'Escape') setCtxMenu(null); }; const onScroll = (e: Event) => { if (ctxMenuRef.current?.contains(e.target as Node)) return; setCtxMenu(null); }; const onResize = () => setCtxMenu(null); document.addEventListener('pointerdown', onPointerDown); document.addEventListener('keydown', onKeyDown); window.addEventListener('scroll', onScroll, true); window.addEventListener('resize', onResize); return () => { document.removeEventListener('pointerdown', onPointerDown); document.removeEventListener('keydown', onKeyDown); window.removeEventListener('scroll', onScroll, true); window.removeEventListener('resize', onResize); }; }, [ctxMenu]);
  useLayoutEffect(() => {
    if (!ctxMenu) return;
    const el = ctxMenuRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const margin = 8;
    const left = Math.max(margin, Math.min(ctxMenu.x, window.innerWidth - rect.width - margin));
    const top = Math.max(margin, Math.min(ctxMenu.y, window.innerHeight - rect.height - margin));
    setCtxMenuPos((prev) => (prev && prev.left === left && prev.top === top ? prev : { left, top }));
  }, [ctxMenu, layout.groups.length]);
  useEffect(() => { if (groupModal) { requestAnimationFrame(() => modalInputRef.current?.focus()); } }, [groupModal]); const openCreateGroupModal = (initialBotId: string | null = null) => { setGroupNameDraft(''); setGroupModal({ mode: 'create', initialBotId }); setSortMenuOpen(false); setCtxMenu(null); }; const openRenameGroupModal = (group: BotGroup) => { setGroupNameDraft(group.name); setGroupModal({ mode: 'rename', groupId: group.id, initialName: group.name }); setCtxMenu(null); }; const submitGroupModal = (e: React.FormEvent) => { e.preventDefault(); if (!groupModal) return; const trimmed = groupNameDraft.trim(); if (!trimmed) return; if (groupModal.mode === 'create') { mutateLayout((prev) => createBotGroup(prev, trimmed, allBotIds, groupModal.initialBotId).state); } else { mutateLayout((prev) => renameBotGroup(prev, groupModal.groupId, trimmed), false); } setGroupModal(null); setGroupNameDraft(''); }; const takeoverBotIds = useMemo(() => new Set(takeovers.map((x) => x.botId)), [takeovers]);
  const approvalBotIds = useMemo(() => new Set(approvals.map((x) => x.botId)), [approvals]); const secretBotIds = useMemo(() => new Set(secrets.map((x) => x.botId)), [secrets]); const questionBotIds = useMemo(() => new Set(questions.map((x) => x.botId)), [questions]); const groupHasAttention = (members: BotStatus[]) => { for (const m of members) { if (takeoverBotIds.has(m.id) || secretBotIds.has(m.id) || approvalBotIds.has(m.id) || questionBotIds.has(m.id) || m.busy || m.compacting) { return true; } const sub = subBotHeaderSummary(tasksMap?.[m.id] || EMPTY_TASKS); if (sub.runningCount > 0 || sub.blockedCount > 0) { return true; } } return false; }; const groupHasUnread = (members: BotStatus[]) => members.some((m) => (unread[m.id] || 0) > 0 || Boolean(manualUnread[m.id])); const openContextMenu = useCallback((e: React.MouseEvent, next: ContextMenuState) => { e.preventDefault(); e.stopPropagation(); const menuW = 196; const menuH = 220; const x = Math.max(8, Math.min(e.clientX, window.innerWidth - menuW - 8)); const y = Math.max(8, Math.min(e.clientY, window.innerHeight - menuH - 8)); setCtxMenuPos({ left: x, top: y }); setCtxMenu({ ...next, x: e.clientX, y: e.clientY }); }, []);
  const handleOpenBotMenu = useCallback((e: React.MouseEvent, bot: BotStatus, pinned: boolean) => { openContextMenu(e, { kind: 'bot', bot, pinned, x: 0, y: 0 }); }, [openContextMenu]); const handleDragStartRow = useCallback((e: React.DragEvent, kind: 'pinned' | 'bot', id: string) => { setDragging({ kind, id }); setDropGroupId(null); e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', `${kind}:${id}`); }, []);
  const handleDragOverRow = useCallback((e: React.DragEvent, kind: 'pinned' | 'bot' | null, id: string) => {
    if (onDropComposerAttachment && isComposerAttachmentDrag(e.dataTransfer)) {
      const attDrag = getActiveComposerAttachmentDrag();
      const targetKey = botDraftKey(id);
      if (attDrag && attDrag.sourceBotId !== id && attDrag.sourceDraftKey !== targetKey) {
        e.preventDefault();
        e.stopPropagation();
        try {
          e.dataTransfer.dropEffect = e.altKey ? 'copy' : 'move';
        } catch {}
        setAttDropBotId((cur) => (cur === id ? cur : id));
      } else {
        setAttDropBotId((cur) => (cur === id ? null : cur));
      }
      return;
    }
    const curDrag = draggingRef.current; if (!curDrag || !kind) return; e.preventDefault(); e.dataTransfer.dropEffect = 'move'; if (curDrag.kind === 'pinned' && kind === 'pinned' && curDrag.id !== id) { setDropGroupId(null); mutateLayout((prev) => reorderPinnedBots(prev, curDrag.id, id, allBotIds)); } else if (curDrag.kind === 'bot' && kind === 'bot' && curDrag.id !== id) { setDropGroupId(null); mutateLayout((prev) => reorderManualBot(prev, curDrag.id, id, allBotIds)); } else if (curDrag.kind === 'group' && kind === 'bot') { setDropGroupId(null); mutateLayout((prev) => { const ownerGid = groupIdForBot(prev, id); const target = ownerGid ? ({ type: 'group', id: ownerGid } as const) : ({ type: 'bot', id } as const); return reorderManualGroup(prev, curDrag.id, target, allBotIds); }); }
  }, [allBotIds, mutateLayout, onDropComposerAttachment]);
  const handleDragLeaveRow = useCallback((e: React.DragEvent, id: string) => {
    const related = e.relatedTarget as Node | null;
    if (related && e.currentTarget.contains(related)) return;
    setAttDropBotId((cur) => (cur === id ? null : cur));
  }, []);
  const handleDropRow = useCallback((e: React.DragEvent, id: string) => {
    if (onDropComposerAttachment && isComposerAttachmentDrag(e.dataTransfer)) {
      e.preventDefault();
      e.stopPropagation();
      setAttDropBotId(null);
      const attDrag = getActiveComposerAttachmentDrag();
      const targetKey = botDraftKey(id);
      if (attDrag && attDrag.sourceBotId !== id && attDrag.sourceDraftKey !== targetKey) {
        onDropComposerAttachment(id, attDrag, e.altKey ? 'copy' : 'move');
      }
      clearActiveComposerAttachmentDrag();
      return;
    }
    e.preventDefault(); setDragging(null); setDropGroupId(null);
  }, [onDropComposerAttachment]);
  const handleDragEndRow = useCallback(() => { setDragging(null); setDropGroupId(null); setAttDropBotId(null); }, []);
  const pinnedIdSet = useMemo(() => new Set(layout.pinnedIds), [layout.pinnedIds]);
  const renderBotRow = (b: BotStatus, pinned: boolean, dragKind: 'pinned' | 'bot' | null) => {
    const flipKey = pinned ? `pinned:${b.id}` : `bot:${b.id}`;
    const liveTurn = effectiveLiveTurns[b.id];
    const botTasks = tasksMap?.[b.id] || EMPTY_TASKS;
    let activeSubTool = '';
    if (effectiveTaskToolMap && botTasks.length > 0) {
      for (let i = 0; i < botTasks.length; i += 1) {
        if (!isCrossBotTask(botTasks[i]) && isSubBotRunning(botTasks[i].status)) {
          activeSubTool = effectiveTaskToolMap[botTasks[i].id] || '';
          break;
        }
      }
    }
    return (<SidebarBotRow key={flipKey} bot={b} color={botColor(b.id, bots)} selected={b.id === activeBotId} pinned={pinned} lastMsg={lastMessages[b.id]} unreadCount={unread[b.id] || 0} isManualUnread={Boolean(manualUnread[b.id])} tool={toolUse[b.id] || liveTurn?.lastTool || b.liveTurn?.lastTool || ''} interimKind={liveTurn?.interimKind} botTasks={botTasks} activeSubTool={activeSubTool} hasTakeover={takeoverBotIds.has(b.id)} hasApproval={approvalBotIds.has(b.id)} hasSecret={secretBotIds.has(b.id)} hasQuestion={questionBotIds.has(b.id)} isDragging={Boolean(dragging && dragKind && dragging.kind === dragKind && dragging.id === b.id)} isAttDropTarget={attDropBotId === b.id} dragKind={dragKind} lang={lang} onSelectBot={onSelectBot} onOpenBotMenu={handleOpenBotMenu} onDragStartRow={handleDragStartRow} onDragOverRow={handleDragOverRow} onDragLeaveRow={handleDragLeaveRow} onDropRow={handleDropRow} onDragEndRow={handleDragEndRow} />);
  };
  const firstMatchId = resolved.isSearching ? resolved.searchResults[0]?.id : resolved.pinned[0]?.id || resolved.recentUnpinned[0]?.id;
  return (
    <>
      <div className="search-row">
        <label className="search"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg><input ref={filterInputRef} id="filter" placeholder={t(canGlobalSearch ? 'searchBotAndMessages' : 'searchBot')} autoComplete="off" value={filter} onChange={(e) => onFilterChange(e.target.value)} onKeyDown={(e) => { if (e.key === 'Escape' && filter) { e.stopPropagation(); onFilterChange(''); } else if (e.key === 'Enter' && firstMatchId) { onSelectBot(firstMatchId); } }} />{filter && (<button type="button" className="search-clear" aria-label={t('clear')} title={t('clear')} onClick={() => { onFilterChange(''); filterInputRef.current?.focus(); }}>×</button>)}</label>
        <div className="sort-wrap" ref={sortWrapRef}>
          <button type="button" className={`ghost sort-btn${layout.sortMode === 'manual' ? ' on' : ''}`} aria-label={t('sortBots')} aria-haspopup="menu" aria-expanded={sortMenuOpen} title={t('sortBots')} onClick={() => setSortMenuOpen((v) => !v)}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round"><path d="M8 6v12m0-12-3 3m3-3 3 3" /><path d="M16 18V6m0 12-3-3m3 3 3-3" /></svg></button>
        </div>
      </div>

      {sortMenuOpen && typeof document !== 'undefined' && createPortal(
        <div
          ref={sortMenuRef}
          className="side-sort-menu"
          role="menu"
          style={sortMenuPos ? { left: `${sortMenuPos.left}px`, top: `${sortMenuPos.top}px` } : undefined}
        >
          <button type="button" className="side-ft-menu-item" role="menuitemradio" aria-checked={layout.sortMode === 'recent'} onClick={() => { mutateLayout((prev) => setSortMode(prev, 'recent')); setSortMenuOpen(false); }}><span className="side-menu-lbl">{t('sortByRecent')}</span>{layout.sortMode === 'recent' && (<svg className="side-menu-chk" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round"><path d="m5 12 5 5L20 7" /></svg>)}</button>
          <button type="button" className="side-ft-menu-item" role="menuitemradio" aria-checked={layout.sortMode === 'manual'} onClick={() => { mutateLayout((prev) => setSortMode(prev, 'manual')); setSortMenuOpen(false); }}><span className="side-menu-lbl">{t('sortManual')}</span>{layout.sortMode === 'manual' && (<svg className="side-menu-chk" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round"><path d="m5 12 5 5L20 7" /></svg>)}</button>
          <div className="side-ft-menu-sep" role="separator" />
          <button type="button" className="side-ft-menu-item" role="menuitem" onClick={() => openCreateGroupModal(null)}><span className="side-menu-lbl">{t('botGroupNew')}</span></button>
        </div>,
        document.body
      )}

      <nav id="bots" className="list" ref={listRef}>
        {banners}
        {resolved.isSearching ? (
          canGlobalSearch ? (
            <>
              {resolved.searchResults.length > 0 && (
                <>
                  <div className="side-search-sec">{t('searchSectionBots')}</div>
                  {resolved.searchResults.map((b) => renderBotRow(b, pinnedIdSet.has(b.id), null))}
                </>
              )}
              <div className="side-search-sec">{t('searchSectionMessages')}</div>
              {globalSearch.status === 'loading' ? (
                <div className="side-search-status" role="status" aria-live="polite">
                  <span className="cset-spin" aria-hidden="true" />
                  <span>{t('loadingEllipsis')}</span>
                </div>
              ) : globalSearch.status === 'error' ? (
                <div className="none">{t('chatSearchFailed')}</div>
              ) : globalSearch.status === 'done' && globalSearch.hits.length === 0 ? (
                <div className="none">{t('chatSearchNoResults')}</div>
              ) : globalSearch.status === 'done' ? (
                <>
                  {globalSearch.hits.map((h) => {
                    const hitBotId = (h.botId || '').trim();
                    const hitBot = hitBotId ? botById.get(hitBotId) : undefined;
                    const botName = hitBot?.name || hitBotId || 'Bot';
                    const color = hitBot ? botColor(hitBot.id, bots) : undefined;
                    const senderSub = h.role === 'user' ? t('chatSearchYou') : '';
                    return (
                      <button
                        key={`${hitBotId}:${h.messageId}`}
                        type="button"
                        className="global-search-hit"
                        data-testid="sidebar.globalSearchHit"
                        onClick={() => {
                          if (hitBotId) {
                            if (onSelectSearchHit) onSelectSearchHit(hitBotId, h.messageId);
                            else onSelectBot(hitBotId);
                          }
                        }}
                      >
                        {hitBot ? <BotAvatar id={hitBot.id} bots={EMPTY_BOTS} avatar={hitBot.avatar} color={color} /> : null}
                        <div className="gsh-body">
                          <div className="gsh-top">
                            <span className="gsh-bot">{botName}</span>
                            {senderSub ? <span className="gsh-role">· {senderSub}</span> : null}
                            <time>{formatShortTime(h.createdAt, lang)}</time>
                          </div>
                          <div className="gsh-excerpt">
                            {splitHighlight(h.excerpt, globalSearch.query).map((seg, idx) =>
                              seg.hit ? <mark key={idx}>{seg.text}</mark> : <React.Fragment key={idx}>{seg.text}</React.Fragment>
                            )}
                          </div>
                        </div>
                      </button>
                    );
                  })}
                  {globalSearch.hasMore && globalSearch.nextBefore && (
                    <button
                      type="button"
                      className="side-search-more"
                      disabled={Boolean(globalSearch.loadingMore)}
                      onClick={handleLoadMoreGlobalSearch}
                    >
                      {globalSearch.loadingMore ? t('loadingEllipsis') : t('searchLoadMore')}
                    </button>
                  )}
                </>
              ) : null}
            </>
          ) : resolved.searchResults.length === 0 ? (
            <div className="none">{t('noMatchedBots')}</div>
          ) : (
            resolved.searchResults.map((b) => renderBotRow(b, pinnedIdSet.has(b.id), null))
          )
        ) : resolved.isEmpty ? (!connecting && !connError ? (<div className="none">{t('noBotsYetSide')}</div>) : null) : (
          <>
            {resolved.pinned.map((b) => renderBotRow(b, true, resolved.pinned.length > 1 ? 'pinned' : null))}
            {resolved.showPinnedDivider && <div className="bot-pin-divider" role="separator" />}
            {layout.sortMode === 'recent'
              ? resolved.recentUnpinned.map((b) => renderBotRow(b, false, null))
              : resolved.manualItems.map((entry) => {
                  if (entry.kind === 'bot') { return renderBotRow(entry.bot, false, 'bot'); } const { group, members } = entry; const hasAttention = groupHasAttention(members); const hasUnread = groupHasUnread(members); const isGroupDragging = dragging?.kind === 'group' && dragging.id === group.id; const isGroupTarget = dropGroupId === group.id;
                  return (
                    <React.Fragment key={`group:${group.id}`}>
                      <button
                        type="button" className={`bot-group-hd${group.collapsed ? ' is-collapsed' : ''}${isGroupDragging ? ' is-dragging' : ''}${isGroupTarget ? ' is-drop-target' : ''}`} data-flip-key={`group:${group.id}`} aria-expanded={!group.collapsed} aria-label={`${group.name}, ${t(group.collapsed ? 'botGroupExpand' : 'botGroupCollapse')}`} draggable onClick={() => mutateLayout((prev) => toggleBotGroupCollapsed(prev, group.id))} onContextMenu={(e) => openContextMenu(e, { kind: 'group', group, x: 0, y: 0 })} onDragStart={(e) => { setDragging({ kind: 'group', id: group.id }); setDropGroupId(null); e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', `group:${group.id}`); }} onDragOver={(e) => { if (!dragging) return; e.preventDefault(); e.dataTransfer.dropEffect = 'move'; if (dragging.kind === 'bot') { setDropGroupId(group.id); } else if (dragging.kind === 'group' && dragging.id !== group.id) { setDropGroupId(null); mutateLayout((prev) => reorderManualGroup(prev, dragging.id, { type: 'group', id: group.id }, allBotIds)); } }}
                        onDragLeave={() => { if (dropGroupId === group.id) setDropGroupId(null); }} onDrop={(e) => { e.preventDefault(); if (dragging?.kind === 'bot') { mutateLayout((prev) => moveBotToGroup(prev, dragging.id, group.id, allBotIds)); } setDragging(null); setDropGroupId(null); }} onDragEnd={() => { setDragging(null); setDropGroupId(null); }}
                      >
                        <svg className="bot-group-chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round"><path d="m9 6 6 6-6 6" /></svg>
                        <span className="bot-group-name">{group.name}</span>
                        {group.collapsed && members.length > 0 && <span className="bot-group-cnt">{members.length}</span>}
                        {group.collapsed && hasAttention && <i className="bot-group-dot busy" aria-hidden="true" />}
                        {group.collapsed && !hasAttention && hasUnread && <i className="bot-group-dot unread" aria-hidden="true" />}
                      </button>
                      {!group.collapsed && (members.length === 0 ? (<div className={`bot-group-empty${isGroupTarget ? ' is-drop-target' : ''}`} onDragOver={(e) => { if (dragging?.kind === 'bot') { e.preventDefault(); setDropGroupId(group.id); } }} onDragLeave={() => { if (dropGroupId === group.id) setDropGroupId(null); }} onDrop={(e) => { e.preventDefault(); if (dragging?.kind === 'bot') { mutateLayout((prev) => moveBotToGroup(prev, dragging.id, group.id, allBotIds)); } setDragging(null); setDropGroupId(null); }}>{t('botGroupEmptyHint')}</div>) : (members.map((member) => renderBotRow(member, false, 'bot'))))}
                    </React.Fragment>
                  );
                })}
          </>
        )}
      </nav>

      {ctxMenu && typeof document !== 'undefined' && createPortal(
        <div
          ref={ctxMenuRef}
          className="side-ctx-menu"
          role="menu"
          style={{ left: `${ctxMenuPos?.left ?? ctxMenu.x}px`, top: `${ctxMenuPos?.top ?? ctxMenu.y}px` }}
        >
          {ctxMenu.kind === 'bot' ? (
            <>
              <button type="button" className="side-ft-menu-item" role="menuitem" onClick={() => { mutateLayout((prev) => togglePinBot(prev, ctxMenu.bot.id)); setCtxMenu(null); }}><span className="side-menu-lbl">{t(ctxMenu.pinned ? 'unpinBot' : 'pinBot')}</span></button>
              {onToggleUnread && (<button type="button" className="side-ft-menu-item" role="menuitem" onClick={() => { onToggleUnread(ctxMenu.bot.id); setCtxMenu(null); }}><span className="side-menu-lbl">{t((unread[ctxMenu.bot.id] || 0) > 0 || manualUnread[ctxMenu.bot.id] ? 'markRead' : 'markUnread')}</span></button>)}
              <div className="side-ft-menu-sep" role="separator" />
              {layout.groups.map((g) => { const isInGroup = !ctxMenu.pinned && groupIdForBot(layout, ctxMenu.bot.id) === g.id; return (<button key={g.id} type="button" className="side-ft-menu-item" role="menuitem" onClick={() => { mutateLayout((prev) => moveBotToGroup(prev, ctxMenu.bot.id, g.id, allBotIds)); setCtxMenu(null); }}><span className="side-menu-lbl">{g.name}</span>{isInGroup && (<svg className="side-menu-chk" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round"><path d="m5 12 5 5L20 7" /></svg>)}</button>); })}
              {groupIdForBot(layout, ctxMenu.bot.id) && (<button type="button" className="side-ft-menu-item" role="menuitem" onClick={() => { mutateLayout((prev) => moveBotToGroup(prev, ctxMenu.bot.id, null, allBotIds)); setCtxMenu(null); }}><span className="side-menu-lbl">{t('botGroupRemoveFrom')}</span></button>)}
              <button type="button" className="side-ft-menu-item" role="menuitem" onClick={() => openCreateGroupModal(ctxMenu.bot.id)}><span className="side-menu-lbl">{t('botGroupNew')}</span></button>
            </>
          ) : (<><button type="button" className="side-ft-menu-item" role="menuitem" onClick={() => openRenameGroupModal(ctxMenu.group)}><span className="side-menu-lbl">{t('botGroupRename')}</span></button><button type="button" className="side-ft-menu-item" role="menuitem" onClick={() => { mutateLayout((prev) => dissolveBotGroup(prev, ctxMenu.group.id)); setCtxMenu(null); }}><span className="side-menu-lbl">{t('botGroupDissolve')}</span></button></>)}
        </div>,
        document.body
      )}

      {groupModal && typeof document !== 'undefined' && createPortal(
        <div className="dlg-wrap open" role="dialog" aria-modal="true" aria-labelledby="botGroupModalTitle" onClick={(e) => { if (e.target === e.currentTarget) setGroupModal(null); }}><form className="dlg bot-group-dlg" onSubmit={submitGroupModal}><h3 id="botGroupModalTitle">{t(groupModal.mode === 'create' ? 'botGroupNew' : 'botGroupRename')}</h3><input ref={modalInputRef} type="text" className="bot-group-input" aria-label={t('botGroupNamePh')} placeholder={t('botGroupNamePh')} value={groupNameDraft} onChange={(e) => setGroupNameDraft(e.target.value)} /><div className="dlg-acts"><button type="button" className="btn" onClick={() => setGroupModal(null)}>{t('cancel')}</button><button type="submit" className="btn go" disabled={!groupNameDraft.trim()}>{t(groupModal.mode === 'create' ? 'create' : 'save')}</button></div></form></div>,
        document.body
      )}
    </>
  );
};
export const SidebarBotList = React.memo(SidebarBotListInner);
