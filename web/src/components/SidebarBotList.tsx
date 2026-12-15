import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  ChatMessage,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  ResolvedLang,
  TakeoverRequest,
} from '../types';
import {
  createBotGroup,
  dissolveBotGroup,
  groupIdForBot,
  loadBotListLayout,
  moveBotToGroup,
  pinnedIdsEqual,
  renameBotGroup,
  reorderManualBot,
  reorderManualGroup,
  reorderPinnedBots,
  resolveBotList,
  saveBotListLayout,
  setPinnedIds,
  setSortMode,
  toggleBotGroupCollapsed,
  togglePinBot,
  type BotGroup,
  type BotListLayoutState,
} from '../lib/botListLayout';
import { translate } from '../lib/i18n';
import { botColor, formatShortTime, plainPreviewText } from '../lib/theme';
import { BotAvatar } from './BotAvatar';

const EMPTY_BOTS: BotStatus[] = [];
const PINNED_MIGRATED_KEY = 'bothub.pinnedBotsMigrated';

type DragPayload =
  | { kind: 'pinned'; id: string }
  | { kind: 'bot'; id: string }
  | { kind: 'group'; id: string };

type ContextMenuState =
  | { kind: 'bot'; bot: BotStatus; pinned: boolean; x: number; y: number }
  | { kind: 'group'; group: BotGroup; x: number; y: number };

type GroupModalState =
  | { mode: 'create'; initialBotId: string | null }
  | { mode: 'rename'; groupId: string; initialName: string };

interface SidebarBotListProps {
  bots: BotStatus[];
  activeBotId: string | null;
  lastMessages: Record<string, ChatMessage>;
  unread: Record<string, number>;
  toolUse: Record<string, string>;
  takeovers: TakeoverRequest[];
  approvals: PendingApproval[];
  questions: PendingQuestion[];
  secrets: PendingSecretRequest[];
  filter: string;
  lang: ResolvedLang;
  connecting: boolean;
  connError: string;
  filterInputRef: React.RefObject<HTMLInputElement | null>;
  onFilterChange: (v: string) => void;
  onSelectBot: (id: string) => void;
  serverPinnedBots?: string[];
  serverPinnedBotsUpdatedAt?: string;
  settingsLoaded?: boolean;
  pinnedSyncInFlight?: boolean;
  onSyncPinnedBots?: (pinnedIds: string[]) => void;
  banners?: React.ReactNode;
}

interface SidebarBotRowProps {
  bot: BotStatus;
  color: string;
  selected: boolean;
  pinned: boolean;
  lastMsg?: ChatMessage;
  unreadCount: number;
  tool: string;
  hasTakeover: boolean;
  hasApproval: boolean;
  hasSecret: boolean;
  hasQuestion: boolean;
  isDragging: boolean;
  dragKind: 'pinned' | 'bot' | null;
  lang: ResolvedLang;
  onSelectBot: (id: string) => void;
  onOpenBotMenu: (e: React.MouseEvent, bot: BotStatus, pinned: boolean) => void;
  onDragStartRow: (e: React.DragEvent, kind: 'pinned' | 'bot', id: string) => void;
  onDragOverRow: (e: React.DragEvent, kind: 'pinned' | 'bot', id: string) => void;
  onDropRow: (e: React.DragEvent) => void;
  onDragEndRow: () => void;
}

const SidebarBotRow = React.memo<SidebarBotRowProps>(
  ({
    bot: b,
    color,
    selected,
    pinned,
    lastMsg: m,
    unreadCount,
    tool,
    hasTakeover,
    hasApproval,
    hasSecret,
    hasQuestion,
    isDragging,
    dragKind,
    lang,
    onSelectBot,
    onOpenBotMenu,
    onDragStartRow,
    onDragOverRow,
    onDropRow,
    onDragEndRow,
  }) => {
    const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
    const plainText = useMemo(
      () => (m?.text ? plainPreviewText(m.text, lang) : ''),
      [m?.id, m?.text, lang]
    );
    const shortTime = useMemo(
      () => formatShortTime(m?.createdAt, lang),
      [m?.id, m?.createdAt, lang]
    );

    const unreadDot =
      unreadCount > 0 ? <i className="unread-dot" role="img" aria-label={t('unreadMessages')} /> : null;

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
            {b.compacting ? t('compactingContext') : tool ? t('callingTool', { tool }) : t('processing')}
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
      const cardPreview = m.role === 'card' && m.card ? `${t('cardPreviewPrefix')}${m.card.title}`.trim() : '';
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
      const basePreview = cardPreview || stagePreview || plainText || attPreview;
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

    const flipKey = pinned ? `pinned:${b.id}` : `bot:${b.id}`;

    return (
      <button
        type="button"
        className={`item${selected ? ' on' : ''}${isDragging ? ' is-dragging' : ''}`}
        data-bot={b.id}
        data-flip-key={flipKey}
        title={b.description || b.name}
        draggable={Boolean(dragKind)}
        onClick={() => onSelectBot(b.id)}
        onContextMenu={(e) => onOpenBotMenu(e, b, pinned)}
        onDragStart={(e) => {
          if (dragKind) onDragStartRow(e, dragKind, b.id);
        }}
        onDragOver={(e) => {
          if (dragKind) onDragOverRow(e, dragKind, b.id);
        }}
        onDrop={onDropRow}
        onDragEnd={onDragEndRow}
      >
        <BotAvatar
          id={b.id}
          bots={EMPTY_BOTS}
          avatar={b.avatar}
          color={color}
          busy={Boolean(b.busy || b.compacting)}
        />
        <div className="txt">
          <div className="nm">
            <div className="nm-main">
              <span className="nm-text">{b.name}</span>
              {b.tag ? <span className="bot-tag">{b.tag}</span> : null}
            </div>
            <time>{shortTime}</time>
          </div>
          {previewNode}
        </div>
      </button>
    );
  }
);

const SidebarBotListInner: React.FC<SidebarBotListProps> = ({
  bots,
  activeBotId,
  lastMessages,
  unread,
  toolUse,
  takeovers,
  approvals,
  questions,
  secrets,
  filter,
  lang,
  connecting,
  connError,
  filterInputRef,
  onFilterChange,
  onSelectBot,
  serverPinnedBots,
  serverPinnedBotsUpdatedAt,
  settingsLoaded = false,
  pinnedSyncInFlight = false,
  onSyncPinnedBots,
  banners,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [layout, setLayout] = useState<BotListLayoutState>(() => loadBotListLayout());
  const layoutRef = useRef(layout);
  layoutRef.current = layout;
  const [sortMenuOpen, setSortMenuOpen] = useState(false);
  const [ctxMenu, setCtxMenu] = useState<ContextMenuState | null>(null);
  const [groupModal, setGroupModal] = useState<GroupModalState | null>(null);
  const [groupNameDraft, setGroupNameDraft] = useState('');
  const [dragging, setDragging] = useState<DragPayload | null>(null);
  const draggingRef = useRef<DragPayload | null>(null);
  draggingRef.current = dragging;
  const [dropGroupId, setDropGroupId] = useState<string | null>(null);

  const sortWrapRef = useRef<HTMLDivElement | null>(null);
  const ctxMenuRef = useRef<HTMLDivElement | null>(null);
  const listRef = useRef<HTMLElement | null>(null);
  const modalInputRef = useRef<HTMLInputElement | null>(null);
  const prevRectsRef = useRef<Map<string, number> | null>(null);

  const allBotIds = useMemo(() => bots.map((b) => b.id), [bots]);
  const lastTimestamps = useMemo(() => {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(lastMessages)) {
      if (v?.createdAt) out[k] = v.createdAt;
    }
    return out;
  }, [lastMessages]);

  const resolved = useMemo(
    () => resolveBotList(layout, bots, lastTimestamps, filter),
    [layout, bots, lastTimestamps, filter]
  );

  const captureRects = useCallback(() => {
    if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) {
      prevRectsRef.current = null;
      return;
    }
    const root = listRef.current;
    if (!root) return;
    const map = new Map<string, number>();
    root.querySelectorAll<HTMLElement>('[data-flip-key]').forEach((el) => {
      const k = el.dataset.flipKey;
      if (k) map.set(k, el.getBoundingClientRect().top);
    });
    prevRectsRef.current = map;
  }, []);

  useLayoutEffect(() => {
    const prev = prevRectsRef.current;
    prevRectsRef.current = null;
    if (!prev || !listRef.current) return;
    const nodes = listRef.current.querySelectorAll<HTMLElement>('[data-flip-key]');
    nodes.forEach((el) => {
      const k = el.dataset.flipKey;
      if (!k) return;
      const oldTop = prev.get(k);
      if (oldTop === undefined) return;
      const deltaY = oldTop - el.getBoundingClientRect().top;
      if (Math.abs(deltaY) < 1) return;
      el.animate(
        [{ transform: `translateY(${deltaY}px)` }, { transform: 'translateY(0)' }],
        { duration: 220, easing: 'cubic-bezier(0.22, 1, 0.36, 1)' }
      );
    });
  }, [layout]);

  const mutateLayout = useCallback(
    (fn: (prev: BotListLayoutState) => BotListLayoutState, animate = true) => {
      const prev = layoutRef.current;
      const next = fn(prev);
      if (next === prev) return;
      if (animate) captureRects();
      layoutRef.current = next;
      saveBotListLayout(next);
      setLayout(next);
      if (!pinnedIdsEqual(prev.pinnedIds, next.pinnedIds)) {
        onSyncPinnedBots?.(next.pinnedIds);
      }
    },
    [captureRects, onSyncPinnedBots]
  );

  useEffect(() => {
    if (!settingsLoaded || pinnedSyncInFlight) return;
    if (serverPinnedBotsUpdatedAt) {
      try {
        localStorage.setItem(PINNED_MIGRATED_KEY, '1');
      } catch {}
      const serverPinned = Array.isArray(serverPinnedBots) ? serverPinnedBots : [];
      const prev = layoutRef.current;
      const next = setPinnedIds(prev, serverPinned);
      if (next !== prev) {
        captureRects();
        layoutRef.current = next;
        saveBotListLayout(next);
        setLayout(next);
      }
      return;
    }
    if (bots.length === 0) return;
    let migrated = false;
    try {
      migrated = localStorage.getItem(PINNED_MIGRATED_KEY) === '1';
    } catch {}
    if (migrated) return;
    try {
      localStorage.setItem(PINNED_MIGRATED_KEY, '1');
    } catch {}
    const validSet = new Set(bots.map((b) => b.id));
    const seed = layoutRef.current.pinnedIds.filter((id) => validSet.has(id));
    if (seed.length > 0) {
      onSyncPinnedBots?.(seed);
    }
  }, [
    bots,
    captureRects,
    onSyncPinnedBots,
    pinnedSyncInFlight,
    serverPinnedBots,
    serverPinnedBotsUpdatedAt,
    settingsLoaded,
  ]);

  useEffect(() => {
    if (!sortMenuOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      if (!sortWrapRef.current?.contains(e.target as Node)) setSortMenuOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setSortMenuOpen(false);
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [sortMenuOpen]);

  useEffect(() => {
    if (!ctxMenu) return;
    const onPointerDown = (e: PointerEvent) => {
      if (!ctxMenuRef.current?.contains(e.target as Node)) setCtxMenu(null);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setCtxMenu(null);
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [ctxMenu]);

  useEffect(() => {
    if (groupModal) {
      requestAnimationFrame(() => modalInputRef.current?.focus());
    }
  }, [groupModal]);

  const openCreateGroupModal = (initialBotId: string | null = null) => {
    setGroupNameDraft('');
    setGroupModal({ mode: 'create', initialBotId });
    setSortMenuOpen(false);
    setCtxMenu(null);
  };

  const openRenameGroupModal = (group: BotGroup) => {
    setGroupNameDraft(group.name);
    setGroupModal({ mode: 'rename', groupId: group.id, initialName: group.name });
    setCtxMenu(null);
  };

  const submitGroupModal = (e: React.FormEvent) => {
    e.preventDefault();
    if (!groupModal) return;
    const trimmed = groupNameDraft.trim();
    if (!trimmed) return;
    if (groupModal.mode === 'create') {
      mutateLayout((prev) => createBotGroup(prev, trimmed, allBotIds, groupModal.initialBotId).state);
    } else {
      mutateLayout((prev) => renameBotGroup(prev, groupModal.groupId, trimmed), false);
    }
    setGroupModal(null);
    setGroupNameDraft('');
  };

  const takeoverBotIds = useMemo(() => new Set(takeovers.map((x) => x.botId)), [takeovers]);
  const approvalBotIds = useMemo(() => new Set(approvals.map((x) => x.botId)), [approvals]);
  const secretBotIds = useMemo(() => new Set(secrets.map((x) => x.botId)), [secrets]);
  const questionBotIds = useMemo(() => new Set(questions.map((x) => x.botId)), [questions]);

  const groupHasAttention = (members: BotStatus[]) => {
    for (const m of members) {
      if (
        takeoverBotIds.has(m.id) ||
        secretBotIds.has(m.id) ||
        approvalBotIds.has(m.id) ||
        questionBotIds.has(m.id) ||
        m.busy ||
        m.compacting
      ) {
        return true;
      }
    }
    return false;
  };

  const groupHasUnread = (members: BotStatus[]) => members.some((m) => (unread[m.id] || 0) > 0);

  const openContextMenu = useCallback((e: React.MouseEvent, next: ContextMenuState) => {
    e.preventDefault();
    e.stopPropagation();
    const menuW = 196;
    const menuH = 220;
    const x = Math.min(e.clientX, Math.max(8, window.innerWidth - menuW - 8));
    const y = Math.min(e.clientY, Math.max(8, window.innerHeight - menuH - 8));
    setCtxMenu({ ...next, x, y });
  }, []);

  const handleOpenBotMenu = useCallback(
    (e: React.MouseEvent, bot: BotStatus, pinned: boolean) => {
      openContextMenu(e, { kind: 'bot', bot, pinned, x: 0, y: 0 });
    },
    [openContextMenu]
  );

  const handleDragStartRow = useCallback((e: React.DragEvent, kind: 'pinned' | 'bot', id: string) => {
    setDragging({ kind, id });
    setDropGroupId(null);
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', `${kind}:${id}`);
  }, []);

  const handleDragOverRow = useCallback(
    (e: React.DragEvent, kind: 'pinned' | 'bot', id: string) => {
      const curDrag = draggingRef.current;
      if (!curDrag) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = 'move';
      if (curDrag.kind === 'pinned' && kind === 'pinned' && curDrag.id !== id) {
        setDropGroupId(null);
        mutateLayout((prev) => reorderPinnedBots(prev, curDrag.id, id, allBotIds));
      } else if (curDrag.kind === 'bot' && kind === 'bot' && curDrag.id !== id) {
        setDropGroupId(null);
        mutateLayout((prev) => reorderManualBot(prev, curDrag.id, id, allBotIds));
      } else if (curDrag.kind === 'group' && kind === 'bot') {
        setDropGroupId(null);
        mutateLayout((prev) => {
          const ownerGid = groupIdForBot(prev, id);
          const target = ownerGid
            ? ({ type: 'group', id: ownerGid } as const)
            : ({ type: 'bot', id } as const);
          return reorderManualGroup(prev, curDrag.id, target, allBotIds);
        });
      }
    },
    [allBotIds, mutateLayout]
  );

  const handleDropRow = useCallback((e: React.DragEvent) => {
    e.preventDefault();
    setDragging(null);
    setDropGroupId(null);
  }, []);

  const handleDragEndRow = useCallback(() => {
    setDragging(null);
    setDropGroupId(null);
  }, []);

  const renderBotRow = (b: BotStatus, pinned: boolean, dragKind: 'pinned' | 'bot' | null) => {
    const flipKey = pinned ? `pinned:${b.id}` : `bot:${b.id}`;
    return (
      <SidebarBotRow
        key={flipKey}
        bot={b}
        color={botColor(b.id, bots)}
        selected={b.id === activeBotId}
        pinned={pinned}
        lastMsg={lastMessages[b.id]}
        unreadCount={unread[b.id] || 0}
        tool={toolUse[b.id] || b.liveTurn?.lastTool || ''}
        hasTakeover={takeoverBotIds.has(b.id)}
        hasApproval={approvalBotIds.has(b.id)}
        hasSecret={secretBotIds.has(b.id)}
        hasQuestion={questionBotIds.has(b.id)}
        isDragging={Boolean(dragging && dragKind && dragging.kind === dragKind && dragging.id === b.id)}
        dragKind={dragKind}
        lang={lang}
        onSelectBot={onSelectBot}
        onOpenBotMenu={handleOpenBotMenu}
        onDragStartRow={handleDragStartRow}
        onDragOverRow={handleDragOverRow}
        onDropRow={handleDropRow}
        onDragEndRow={handleDragEndRow}
      />
    );
  };

  const firstMatchId = resolved.isSearching
    ? resolved.searchResults[0]?.id
    : resolved.pinned[0]?.id || resolved.recentUnpinned[0]?.id;

  return (
    <>
      <div className="search-row">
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
              } else if (e.key === 'Enter' && firstMatchId) {
                onSelectBot(firstMatchId);
              }
            }}
          />
        </label>
        <div className="sort-wrap" ref={sortWrapRef}>
          <button
            type="button"
            className={`ghost sort-btn${layout.sortMode === 'manual' ? ' on' : ''}`}
            aria-label={t('sortBots')}
            aria-haspopup="menu"
            aria-expanded={sortMenuOpen}
            title={t('sortBots')}
            onClick={() => setSortMenuOpen((v) => !v)}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
              <path d="M8 6v12m0-12-3 3m3-3 3 3" />
              <path d="M16 18V6m0 12-3-3m3 3 3-3" />
            </svg>
          </button>
          {sortMenuOpen && (
            <div className="side-sort-menu" role="menu">
              <button
                type="button"
                className="side-ft-menu-item"
                role="menuitemradio"
                aria-checked={layout.sortMode === 'recent'}
                onClick={() => {
                  mutateLayout((prev) => setSortMode(prev, 'recent'));
                  setSortMenuOpen(false);
                }}
              >
                <span className="side-menu-lbl">{t('sortByRecent')}</span>
                {layout.sortMode === 'recent' && (
                  <svg className="side-menu-chk" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
                    <path d="m5 12 5 5L20 7" />
                  </svg>
                )}
              </button>
              <button
                type="button"
                className="side-ft-menu-item"
                role="menuitemradio"
                aria-checked={layout.sortMode === 'manual'}
                onClick={() => {
                  mutateLayout((prev) => setSortMode(prev, 'manual'));
                  setSortMenuOpen(false);
                }}
              >
                <span className="side-menu-lbl">{t('sortManual')}</span>
                {layout.sortMode === 'manual' && (
                  <svg className="side-menu-chk" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
                    <path d="m5 12 5 5L20 7" />
                  </svg>
                )}
              </button>
              <div className="side-ft-menu-sep" role="separator" />
              <button
                type="button"
                className="side-ft-menu-item"
                role="menuitem"
                onClick={() => openCreateGroupModal(null)}
              >
                <span className="side-menu-lbl">{t('botGroupNew')}</span>
              </button>
            </div>
          )}
        </div>
      </div>

      <nav id="bots" className="list" ref={listRef}>
        {banners}
        {resolved.isEmpty ? (
          filter.trim() || (!connecting && !connError) ? (
            <div className="none">{filter.trim() ? t('noMatchedBots') : t('noBotsYetSide')}</div>
          ) : null
        ) : resolved.isSearching ? (
          resolved.searchResults.map((b) => renderBotRow(b, layout.pinnedIds.includes(b.id), null))
        ) : (
          <>
            {resolved.pinned.map((b) =>
              renderBotRow(b, true, resolved.pinned.length > 1 ? 'pinned' : null)
            )}
            {resolved.showPinnedDivider && <div className="bot-pin-divider" role="separator" />}
            {layout.sortMode === 'recent'
              ? resolved.recentUnpinned.map((b) => renderBotRow(b, false, null))
              : resolved.manualItems.map((entry) => {
                  if (entry.kind === 'bot') {
                    return renderBotRow(entry.bot, false, 'bot');
                  }
                  const { group, members } = entry;
                  const hasAttention = groupHasAttention(members);
                  const hasUnread = groupHasUnread(members);
                  const isGroupDragging = dragging?.kind === 'group' && dragging.id === group.id;
                  const isGroupTarget = dropGroupId === group.id;
                  return (
                    <React.Fragment key={`group:${group.id}`}>
                      <button
                        type="button"
                        className={`bot-group-hd${group.collapsed ? ' is-collapsed' : ''}${isGroupDragging ? ' is-dragging' : ''}${isGroupTarget ? ' is-drop-target' : ''}`}
                        data-flip-key={`group:${group.id}`}
                        aria-expanded={!group.collapsed}
                        aria-label={`${group.name}, ${t(group.collapsed ? 'botGroupExpand' : 'botGroupCollapse')}`}
                        draggable
                        onClick={() => mutateLayout((prev) => toggleBotGroupCollapsed(prev, group.id))}
                        onContextMenu={(e) => openContextMenu(e, { kind: 'group', group, x: 0, y: 0 })}
                        onDragStart={(e) => {
                          setDragging({ kind: 'group', id: group.id });
                          setDropGroupId(null);
                          e.dataTransfer.effectAllowed = 'move';
                          e.dataTransfer.setData('text/plain', `group:${group.id}`);
                        }}
                        onDragOver={(e) => {
                          if (!dragging) return;
                          e.preventDefault();
                          e.dataTransfer.dropEffect = 'move';
                          if (dragging.kind === 'bot') {
                            setDropGroupId(group.id);
                          } else if (dragging.kind === 'group' && dragging.id !== group.id) {
                            setDropGroupId(null);
                            mutateLayout((prev) => reorderManualGroup(prev, dragging.id, { type: 'group', id: group.id }, allBotIds));
                          }
                        }}
                        onDragLeave={() => {
                          if (dropGroupId === group.id) setDropGroupId(null);
                        }}
                        onDrop={(e) => {
                          e.preventDefault();
                          if (dragging?.kind === 'bot') {
                            mutateLayout((prev) => moveBotToGroup(prev, dragging.id, group.id, allBotIds));
                          }
                          setDragging(null);
                          setDropGroupId(null);
                        }}
                        onDragEnd={() => {
                          setDragging(null);
                          setDropGroupId(null);
                        }}
                      >
                        <svg className="bot-group-chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
                          <path d="m9 6 6 6-6 6" />
                        </svg>
                        <span className="bot-group-name">{group.name}</span>
                        {group.collapsed && members.length > 0 && <span className="bot-group-cnt">{members.length}</span>}
                        {group.collapsed && hasAttention && <i className="bot-group-dot busy" aria-hidden="true" />}
                        {group.collapsed && !hasAttention && hasUnread && <i className="bot-group-dot unread" aria-hidden="true" />}
                      </button>
                      {!group.collapsed &&
                        (members.length === 0 ? (
                          <div
                            className={`bot-group-empty${isGroupTarget ? ' is-drop-target' : ''}`}
                            onDragOver={(e) => {
                              if (dragging?.kind === 'bot') {
                                e.preventDefault();
                                setDropGroupId(group.id);
                              }
                            }}
                            onDragLeave={() => {
                              if (dropGroupId === group.id) setDropGroupId(null);
                            }}
                            onDrop={(e) => {
                              e.preventDefault();
                              if (dragging?.kind === 'bot') {
                                mutateLayout((prev) => moveBotToGroup(prev, dragging.id, group.id, allBotIds));
                              }
                              setDragging(null);
                              setDropGroupId(null);
                            }}
                          >
                            {t('botGroupEmptyHint')}
                          </div>
                        ) : (
                          members.map((member) => renderBotRow(member, false, 'bot'))
                        ))}
                    </React.Fragment>
                  );
                })}
          </>
        )}
      </nav>

      {ctxMenu && (
        <div
          ref={ctxMenuRef}
          className="side-ctx-menu"
          role="menu"
          style={{ left: `${ctxMenu.x}px`, top: `${ctxMenu.y}px` }}
        >
          {ctxMenu.kind === 'bot' ? (
            <>
              <button
                type="button"
                className="side-ft-menu-item"
                role="menuitem"
                onClick={() => {
                  mutateLayout((prev) => togglePinBot(prev, ctxMenu.bot.id));
                  setCtxMenu(null);
                }}
              >
                <span className="side-menu-lbl">{t(ctxMenu.pinned ? 'unpinBot' : 'pinBot')}</span>
              </button>
              <div className="side-ft-menu-sep" role="separator" />
              {layout.groups.map((g) => {
                const isInGroup = !ctxMenu.pinned && groupIdForBot(layout, ctxMenu.bot.id) === g.id;
                return (
                  <button
                    key={g.id}
                    type="button"
                    className="side-ft-menu-item"
                    role="menuitem"
                    onClick={() => {
                      mutateLayout((prev) => moveBotToGroup(prev, ctxMenu.bot.id, g.id, allBotIds));
                      setCtxMenu(null);
                    }}
                  >
                    <span className="side-menu-lbl">{g.name}</span>
                    {isInGroup && (
                      <svg className="side-menu-chk" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
                        <path d="m5 12 5 5L20 7" />
                      </svg>
                    )}
                  </button>
                );
              })}
              {groupIdForBot(layout, ctxMenu.bot.id) && (
                <button
                  type="button"
                  className="side-ft-menu-item"
                  role="menuitem"
                  onClick={() => {
                    mutateLayout((prev) => moveBotToGroup(prev, ctxMenu.bot.id, null, allBotIds));
                    setCtxMenu(null);
                  }}
                >
                  <span className="side-menu-lbl">{t('botGroupRemoveFrom')}</span>
                </button>
              )}
              <button
                type="button"
                className="side-ft-menu-item"
                role="menuitem"
                onClick={() => openCreateGroupModal(ctxMenu.bot.id)}
              >
                <span className="side-menu-lbl">{t('botGroupNew')}</span>
              </button>
            </>
          ) : (
            <>
              <button
                type="button"
                className="side-ft-menu-item"
                role="menuitem"
                onClick={() => openRenameGroupModal(ctxMenu.group)}
              >
                <span className="side-menu-lbl">{t('botGroupRename')}</span>
              </button>
              <button
                type="button"
                className="side-ft-menu-item"
                role="menuitem"
                onClick={() => {
                  mutateLayout((prev) => dissolveBotGroup(prev, ctxMenu.group.id));
                  setCtxMenu(null);
                }}
              >
                <span className="side-menu-lbl">{t('botGroupDissolve')}</span>
              </button>
            </>
          )}
        </div>
      )}

      {groupModal && (
        <div
          className="dlg-wrap"
          role="dialog"
          aria-modal="true"
          aria-labelledby="botGroupModalTitle"
          onClick={(e) => {
            if (e.target === e.currentTarget) setGroupModal(null);
          }}
        >
          <form className="dlg bot-group-dlg" onSubmit={submitGroupModal}>
            <h3 id="botGroupModalTitle">
              {t(groupModal.mode === 'create' ? 'botGroupNew' : 'botGroupRename')}
            </h3>
            <input
              ref={modalInputRef}
              type="text"
              className="bot-group-input"
              aria-label={t('botGroupNamePh')}
              placeholder={t('botGroupNamePh')}
              value={groupNameDraft}
              onChange={(e) => setGroupNameDraft(e.target.value)}
            />
            <div className="dlg-acts">
              <button type="button" className="btn" onClick={() => setGroupModal(null)}>
                {t('cancel')}
              </button>
              <button type="submit" className="btn go" disabled={!groupNameDraft.trim()}>
                {t(groupModal.mode === 'create' ? 'create' : 'save')}
              </button>
            </div>
          </form>
        </div>
      )}
    </>
  );
};

export const SidebarBotList = React.memo(SidebarBotListInner);
