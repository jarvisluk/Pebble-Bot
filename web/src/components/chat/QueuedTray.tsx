import '../../styles/features/tasks.css';
import '../../styles/features/chat-queue-tray.css';
import '../../styles/features/chat-wakeup.css';
import React, { useEffect, useMemo, useRef, useState } from 'react';
import type { DeferredWakeup, QueuedItem, QueuedItemKind, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import { filterUserQueuedItems, isQueuedItemInHandoff } from '../../lib/chatTimeline';
import { parseIsoMs } from '../../lib/theme';
import { MessageReplyReference } from './MessageReplyUi';

interface QueuedTrayProps {
  items: QueuedItem[];
  queuedCount?: number;
  queueHeld?: boolean;
  running?: boolean;
  supportsSteer?: boolean;
  lang: ResolvedLang;
  inDesktopSidebar?: boolean;
  variant?: 'chat' | 'subbot';
  wakeups?: DeferredWakeup[];
  onResume?: () => Promise<void>;
  onSteerItem?: (itemId: number) => Promise<{ appliedMode?: string } | void>;
  onEditItem?: (itemId: number, text: string) => Promise<void>;
  onDeleteItem?: (itemId: number) => Promise<void>;
  onFireWakeup?: (id: string) => Promise<void>;
  onCancelWakeup?: (id: string) => Promise<void>;
  onJumpTarget?: (kind: string, id: string) => void;
}

const MAX_COLLAPSED = 3;
export const QUEUE_REVEAL_DELAY_MS = 0;
const SUMMARY_REVEAL_DELAY_MS = 180;
const EMPTY_WAKEUPS: DeferredWakeup[] = [];

function formatWakeupCountdown(iso: string, nowMs: number): string | null {
  const targetMs = parseIsoMs(iso);
  if (!targetMs) return null;
  const diffSec = Math.ceil((targetMs - nowMs) / 1000);
  if (diffSec <= 0) return null;
  const h = Math.floor(diffSec / 3600);
  const m = Math.floor((diffSec % 3600) / 60);
  const s = diffSec % 60;
  const pad = (n: number) => String(n).padStart(2, '0');
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`;
}

function formatTimeoutMinutes(iso: string, nowMs: number): number | null {
  const targetMs = parseIsoMs(iso);
  if (!targetMs) return null;
  const diffMs = targetMs - nowMs;
  if (diffMs <= 0) return 0;
  return Math.max(1, Math.ceil(diffMs / 60000));
}

export function resolveQueuedItemMeta(
  item: QueuedItem,
  t: (k: string, vars?: Record<string, string | number>) => string
): { kind: QueuedItemKind; isUser: boolean; editable: boolean; sourceLabel: string } {
  let kind: QueuedItemKind = (item.kind || '').trim();
  if (!kind) {
    const src = (item.source || '').trim().toLowerCase();
    if (item.fromBotId || src.startsWith('bot:') || src.startsWith('bot_reply:')) {
      kind = 'bot';
    } else if (src === 'task' || src.startsWith('task:')) {
      kind = 'task';
    } else if (src === 'ripple' || src.startsWith('ripple:')) {
      kind = 'ripple';
    } else if (src === 'routine' || src.startsWith('routine:')) {
      kind = 'routine';
    } else if (
      src === 'system' ||
      src.startsWith('system:') ||
      src === 'card' ||
      src.startsWith('card:') ||
      src === 'terminal' ||
      src.startsWith('terminal:') ||
      src === 'webhook' ||
      src === 'auto_compact'
    ) {
      kind = 'system';
    } else {
      kind = 'user';
    }
  }
  const isUser = kind === 'user';
  const editable = typeof item.editable === 'boolean' ? item.editable : isUser;
  let sourceLabel = '';
  if (kind === 'task') {
    sourceLabel = t('queueKindTask');
  } else if (kind === 'bot') {
    const botRef =
      item.fromBotId ||
      (item.source?.startsWith('bot:') ? item.source.slice(4) : '') ||
      (item.source?.startsWith('bot_reply:') ? item.source.slice(10) : '');
    sourceLabel = botRef ? t('queueKindBot', { bot: botRef }) : t('queueKindBotGeneric');
  } else if (kind === 'routine') {
    sourceLabel = t('queueKindRoutine');
  } else if (kind === 'ripple') {
    sourceLabel = t('queueKindRipple');
  } else if (kind === 'system') {
    sourceLabel = t('queueKindSystem');
  }
  return { kind, isUser, editable, sourceLabel };
}

export const QueuedTray: React.FC<QueuedTrayProps> = ({
  items,
  queuedCount = 0,
  queueHeld = false,
  running = false,
  supportsSteer = false,
  lang,
  inDesktopSidebar = false,
  variant = 'chat',
  wakeups = EMPTY_WAKEUPS,
  onResume,
  onSteerItem,
  onEditItem,
  onDeleteItem,
  onFireWakeup,
  onCancelWakeup,
  onJumpTarget,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [expanded, setExpanded] = useState(false);
  const [editingId, setEditingId] = useState<number | null>(null);
  const [editText, setEditText] = useState('');
  const [busyId, setBusyId] = useState<number | null>(null);
  const [handoffIds, setHandoffIds] = useState<Set<number>>(() => new Set());
  const [busyWakeupId, setBusyWakeupId] = useState<string | null>(null);
  const [resuming, setResuming] = useState(false);
  const [revealedIds, setRevealedIds] = useState<Set<number>>(() => new Set());
  const [summaryRevealed, setSummaryRevealed] = useState(false);
  const revealedIdsRef = useRef<Set<number>>(new Set());
  const revealTimersRef = useRef<Map<number, number>>(new Map());

  const pendingWakeups = useMemo(
    () => wakeups.filter((w) => !w.status || w.status === 'pending'),
    [wakeups]
  );

  const hasTimedWakeup = useMemo(
    () => pendingWakeups.some((w) => Boolean(w.fireAt || w.timeoutAt)),
    [pendingWakeups]
  );

  const [nowMs, setNowMs] = useState(() => Date.now());
  useEffect(() => {
    if (!hasTimedWakeup) return;
    setNowMs(Date.now());
    const tick = () => {
      if (!document.hidden) setNowMs(Date.now());
    };
    const id = window.setInterval(tick, 1000);
    document.addEventListener('visibilitychange', tick);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', tick);
    };
  }, [hasTimedWakeup]);

  const userItems = useMemo(() => filterUserQueuedItems(items), [items]);
  const effectiveQueuedCount = items.length === 0 ? Math.max(0, Math.floor(queuedCount || 0)) : userItems.length;

  // Reveal all user queued items immediately (0ms) so there is never a 180ms black hole
  // between outbox handoff and QueuedTray appearance.
  useEffect(() => {
    const timers = revealTimersRef.current;
    for (const timerId of timers.values()) {
      window.clearTimeout(timerId);
    }
    timers.clear();
    const activeIds = new Set(userItems.map((item) => item.id));
    let changed = activeIds.size !== revealedIdsRef.current.size;
    if (!changed) {
      for (const id of activeIds) {
        if (!revealedIdsRef.current.has(id)) {
          changed = true;
          break;
        }
      }
    }
    if (changed) {
      revealedIdsRef.current = activeIds;
      setRevealedIds(activeIds);
    }
    setHandoffIds((prev) => {
      if (prev.size === 0) return prev;
      let removed = false;
      const next = new Set<number>();
      for (const id of prev) {
        if (activeIds.has(id)) next.add(id);
        else removed = true;
      }
      return removed ? next : prev;
    });
    if (editingId !== null) {
      const editingItem = userItems.find((it) => it.id === editingId);
      if (!editingItem || isQueuedItemInHandoff(editingItem, handoffIds)) {
        setEditingId(null);
        setEditText('');
      }
    }
  }, [userItems, queueHeld, editingId, handoffIds]);

  useEffect(() => {
    return () => {
      for (const timerId of revealTimersRef.current.values()) {
        window.clearTimeout(timerId);
      }
      revealTimersRef.current.clear();
    };
  }, []);

  useEffect(() => {
    if (queueHeld || userItems.length > 0 || effectiveQueuedCount <= 0) {
      setSummaryRevealed(false);
      return;
    }
    const timerId = window.setTimeout(() => {
      setSummaryRevealed(true);
    }, SUMMARY_REVEAL_DELAY_MS);
    return () => window.clearTimeout(timerId);
  }, [queueHeld, userItems.length, effectiveQueuedCount]);

  const shownItems = userItems;
  const showSummaryOnly = userItems.length === 0 && (queueHeld || (effectiveQueuedCount > 0 && summaryRevealed));
  const count = shownItems.length > 0 ? shownItems.length : effectiveQueuedCount;

  if (!queueHeld && shownItems.length === 0 && !showSummaryOnly && pendingWakeups.length === 0) {
    return null;
  }

  const visible = expanded ? shownItems : shownItems.slice(0, MAX_COLLAPSED);
  const hiddenCount = Math.max(0, shownItems.length - visible.length);

  const startEdit = (item: QueuedItem) => {
    if (isQueuedItemInHandoff(item, handoffIds)) return;
    setEditingId(item.id);
    setEditText(item.text);
  };
  const cancelEdit = () => {
    setEditingId(null);
    setEditText('');
  };
  const commitEdit = async (itemId: number) => {
    const trimmed = editText.trim();
    if (!trimmed || !onEditItem || handoffIds.has(itemId)) return;
    setBusyId(itemId);
    try {
      await onEditItem(itemId, trimmed);
      setEditingId(null);
      setEditText('');
    } finally {
      setBusyId(null);
    }
  };
  const markHandoff = (itemId: number) => {
    setHandoffIds((prev) => {
      if (prev.has(itemId)) return prev;
      const next = new Set(prev);
      next.add(itemId);
      return next;
    });
    setEditingId((cur) => {
      if (cur === itemId) {
        setEditText('');
        return null;
      }
      return cur;
    });
  };
  const clearHandoff = (itemId: number) => {
    setHandoffIds((prev) => {
      if (!prev.has(itemId)) return prev;
      const next = new Set(prev);
      next.delete(itemId);
      return next;
    });
  };
  const runSteerAction = async (item: QueuedItem) => {
    if (!onSteerItem || busyId === item.id || isQueuedItemInHandoff(item, handoffIds)) return;
    markHandoff(item.id);
    setBusyId(item.id);
    try {
      const res = await onSteerItem(item.id);
      if (res && res.appliedMode === 'queued_front') {
        clearHandoff(item.id);
      }
    } catch {
      clearHandoff(item.id);
    } finally {
      setBusyId((cur) => (cur === item.id ? null : cur));
    }
  };
  const runDeleteAction = async (item: QueuedItem) => {
    if (!onDeleteItem || busyId === item.id || isQueuedItemInHandoff(item, handoffIds)) return;
    markHandoff(item.id);
    setBusyId(item.id);
    try {
      await onDeleteItem(item.id);
    } catch {
      clearHandoff(item.id);
    } finally {
      setBusyId((cur) => (cur === item.id ? null : cur));
    }
  };
  const runWakeupAction = async (wakeupId: string, fn?: (id: string) => Promise<void>) => {
    if (!fn || busyWakeupId === wakeupId) return;
    setBusyWakeupId(wakeupId);
    try {
      await fn(wakeupId);
    } finally {
      setBusyWakeupId(null);
    }
  };
  async function handleResume() {
    if (!onResume || resuming) return;
    setResuming(true);
    try {
      await onResume();
    } finally {
      setResuming(false);
    }
  }

  const renderActions = (
    item: QueuedItem,
    editable: boolean,
    isBusy: boolean,
    isHandoff: boolean,
    steerLabel: string
  ) => {
    if (isHandoff) return null;
    return (
      <div className="queued-msg-actions">
        {onSteerItem && (
          <button
            type="button"
            className="queue-tray-act"
            disabled={isBusy || isHandoff}
            aria-label={steerLabel}
            title={steerLabel}
            onClick={() => void runSteerAction(item)}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M12 19V5M5 12l7-7 7 7" />
            </svg>
          </button>
        )}
        {editable && onEditItem && (
          <button
            type="button"
            className="queue-tray-act"
            disabled={isBusy || isHandoff}
            aria-label={t('queueEdit')}
            title={t('queueEdit')}
            onClick={() => startEdit(item)}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M12 20h9" />
              <path d="M16.5 3.5a2.121 2.121 0 1 1 3 3L7 19l-4 1 1-4L16.5 3.5z" />
            </svg>
          </button>
        )}
        {onDeleteItem && (
          <button
            type="button"
            className="queue-tray-act danger"
            disabled={isBusy || isHandoff}
            aria-label={t('queueDelete')}
            title={t('queueDelete')}
            onClick={() => void runDeleteAction(item)}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M18 6L6 18M6 6l12 12" />
            </svg>
          </button>
        )}
      </div>
    );
  };

  const renderWakeupActions = (w: DeferredWakeup, isBusy: boolean) => (
    <div className="queued-msg-actions">
      {onFireWakeup && (
        <button
          type="button"
          className="queue-tray-act"
          disabled={isBusy}
          aria-label={t('wakeupFireNow')}
          title={t('wakeupFireNow')}
          onClick={() => void runWakeupAction(w.id, onFireWakeup)}
        >
          <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
            <path d="M8 6.5v11l9-5.5-9-5.5z" />
          </svg>
        </button>
      )}
      {onCancelWakeup && (
        <button
          type="button"
          className="queue-tray-act danger"
          disabled={isBusy}
          aria-label={t('wakeupCancel')}
          title={t('wakeupCancel')}
          onClick={() => void runWakeupAction(w.id, onCancelWakeup)}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M18 6L6 18M6 6l12 12" />
          </svg>
        </button>
      )}
    </div>
  );

  const renderWakeupHeader = (w: DeferredWakeup) => {
    const targets = w.waitTargets || [];
    const hasDeps = targets.length > 0;
    const timeoutMins = w.timeoutAt ? formatTimeoutMinutes(w.timeoutAt, nowMs) : null;

    if (hasDeps) {
      if (targets.length === 1) {
        const target = targets[0];
        const targetName = target.label || target.id;
        const singleLabel = t('wakeupWaitSingle', { name: targetName });
        return (
          <div className="queued-sys-hd wakeup-hd">
            <svg className="wakeup-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <circle cx="12" cy="12" r="9" />
              <path d="M12 7v5l3 2" />
            </svg>
            {onJumpTarget ? (
              <button
                type="button"
                className="wakeup-target-link"
                onClick={() => onJumpTarget(target.kind, target.id)}
              >
                {singleLabel}
              </button>
            ) : (
              <span>{singleLabel}</span>
            )}
            {timeoutMins !== null && timeoutMins > 0 && (
              <>
                <span className="queued-meta-sep">·</span>
                <span className="wakeup-countdown">{t('wakeupTimeoutShort', { m: timeoutMins })}</span>
              </>
            )}
          </div>
        );
      }

      const doneCount = targets.filter((item) => item.done).length;
      const summaryLabel =
        w.waitMode === 'any'
          ? t('wakeupWaitMultiAny', { n: targets.length, done: doneCount })
          : t('wakeupWaitMultiAll', { n: targets.length, done: doneCount });
      return (
        <div className="wakeup-hd-stack">
          <div className="queued-sys-hd wakeup-hd">
            <svg className="wakeup-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <circle cx="12" cy="12" r="9" />
              <path d="M12 7v5l3 2" />
            </svg>
            <span className="wakeup-countdown">{summaryLabel}</span>
            {timeoutMins !== null && timeoutMins > 0 && (
              <>
                <span className="queued-meta-sep">·</span>
                <span className="wakeup-countdown">{t('wakeupTimeoutShort', { m: timeoutMins })}</span>
              </>
            )}
          </div>
          {onJumpTarget && (
            <div className="wakeup-target-links">
              {targets.map((target, idx) => (
                <React.Fragment key={`${target.kind}:${target.id}`}>
                  {idx > 0 && <span className="queued-meta-sep">·</span>}
                  <button
                    type="button"
                    className={`wakeup-target-link${target.done ? ' is-done' : ''}`}
                    onClick={() => onJumpTarget(target.kind, target.id)}
                  >
                    {target.label || target.id}
                  </button>
                </React.Fragment>
              ))}
            </div>
          )}
        </div>
      );
    }

    const remaining = w.fireAt ? formatWakeupCountdown(w.fireAt, nowMs) : null;
    const timerLabel = remaining
      ? t('wakeupTimerRemaining', { time: remaining })
      : t('wakeupReadyQueued');
    return (
      <div className="queued-sys-hd wakeup-hd">
        <svg className="wakeup-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <circle cx="12" cy="12" r="9" />
          <path d="M12 7v5l3 2" />
        </svg>
        <span className="wakeup-countdown">{timerLabel}</span>
      </div>
    );
  };

  const regionCount = Math.max(count, shownItems.length) + pendingWakeups.length;

  return (
    <div
      className={`queued-stream${variant === 'subbot' ? ' is-subbot' : ''}`}
      role="region"
      aria-label={t('queueCount', { n: regionCount })}
      data-testid={inDesktopSidebar ? undefined : 'chat.composer.queueTray'}
    >
      {shownItems.length === 0 && showSummaryOnly && (
        <div className={`queued-held-bar${queueHeld ? ' is-held' : ''}`}>
          <span className="queued-held-title">
            <span className="queue-tray-dot" aria-hidden="true" />
            <span>{queueHeld ? t('queuePaused') : t('queueCount', { n: count })}</span>
          </span>
          {queueHeld && onResume && (
            <button
              type="button"
              className="queue-tray-resume"
              disabled={resuming}
              onClick={() => void handleResume()}
            >
              {t('sendResume')}
            </button>
          )}
        </div>
      )}

      {shownItems.length > 0 && (queueHeld || shownItems.length > MAX_COLLAPSED) && (
        <div className={`queued-held-bar${queueHeld ? ' is-held' : ''}`}>
          <span className="queued-held-title">
            <span className="queue-tray-dot" aria-hidden="true" />
            <span>{queueHeld ? t('queuePaused') : t('queueCount', { n: shownItems.length })}</span>
            {queueHeld && <span className="queue-tray-sub">· {t('queueCount', { n: shownItems.length })}</span>}
          </span>
          <div className="queue-tray-hd-actions">
            {shownItems.length > MAX_COLLAPSED && (
              <button type="button" className="queue-tray-link" onClick={() => setExpanded((v) => !v)}>
                {expanded ? t('queueCollapse') : t('queueShowMore', { n: hiddenCount })}
              </button>
            )}
            {queueHeld && onResume && (
              <button
                type="button"
                className="queue-tray-resume"
                disabled={resuming}
                onClick={() => void handleResume()}
              >
                {t('sendResume')}
              </button>
            )}
          </div>
        </div>
      )}

      {visible.map((item) => {
        const meta = resolveQueuedItemMeta(item, t);
        const isHandoff = isQueuedItemInHandoff(item, handoffIds);
        const isEditing = !isHandoff && meta.editable && editingId === item.id;
        const isBusy = busyId === item.id;
        const steerLabel = running && !supportsSteer ? t('sendSteerQueuedFront') : t('queueSteerNow');
        const displayText = item.text || (item.mediaCount ? `[${item.mediaCount}]` : '');
        const statusLabel = item.mode === 'queued_front' ? t('msgStatusQueuedFront') : t('queueItemQueued');
        if (variant === 'subbot') {
          return (
            <div key={item.id} className={`queued-sub-card${meta.isUser ? ' is-user' : ' is-sys'}`}>
              <div className="queued-sub-hd">
                <span className="queued-meta-label">
                  <span className="queue-tray-dot" aria-hidden="true" />
                  <span>{meta.isUser ? t('subBotYou') : meta.sourceLabel}</span>
                  <span className="queued-meta-sep">·</span>
                  <span>{statusLabel}</span>
                </span>
                {!isEditing && renderActions(item, meta.editable, isBusy, isHandoff, steerLabel)}
              </div>
              {isEditing ? (
                <div className="queue-tray-edit">
                  <input
                    type="text"
                    className="queue-tray-edit-input"
                    value={editText}
                    autoFocus
                    aria-label={t('queueEditing')}
                    onChange={(e) => setEditText(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                        e.preventDefault();
                        void commitEdit(item.id);
                      } else if (e.key === 'Escape') {
                        e.preventDefault();
                        cancelEdit();
                      }
                    }}
                  />
                  <button type="button" className="queue-tray-edit-btn primary" disabled={isBusy || !editText.trim()} onClick={() => void commitEdit(item.id)}>
                    {t('queueSaveEdit')}
                  </button>
                  <button type="button" className="queue-tray-edit-btn" disabled={isBusy} onClick={cancelEdit}>
                    {t('queueCancelEdit')}
                  </button>
                </div>
              ) : (
                <div className="queued-bubble-text" title={displayText}>{displayText}</div>
              )}
            </div>
          );
        }
        const sideCls = meta.isUser ? 'me' : 'bot';
        return (
          <div key={item.id} className={`msg ${sideCls} queued-msg`} data-queued-kind={meta.kind}>
            <div className={`bubble ${meta.isUser ? 'is-queued-user' : 'is-queued-sys'}`}>
              {!meta.isUser && (
                <div className="queued-sys-hd">
                  <span className="queue-tray-dot" aria-hidden="true" />
                  <span>{meta.sourceLabel}</span>
                </div>
              )}
              {item.replyTo && (
                <MessageReplyReference reply={item.replyTo} botName={meta.sourceLabel} lang={lang} onUserBubble={meta.isUser} />
              )}
              {isEditing ? (
                <div className="queue-tray-edit">
                  <input
                    type="text"
                    className="queue-tray-edit-input"
                    value={editText}
                    autoFocus
                    aria-label={t('queueEditing')}
                    onChange={(e) => setEditText(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                        e.preventDefault();
                        void commitEdit(item.id);
                      } else if (e.key === 'Escape') {
                        e.preventDefault();
                        cancelEdit();
                      }
                    }}
                  />
                  <button type="button" className="queue-tray-edit-btn primary" disabled={isBusy || !editText.trim()} onClick={() => void commitEdit(item.id)}>
                    {t('queueSaveEdit')}
                  </button>
                  <button type="button" className="queue-tray-edit-btn" disabled={isBusy} onClick={cancelEdit}>
                    {t('queueCancelEdit')}
                  </button>
                </div>
              ) : (
                <div className="queued-bubble-text" title={displayText}>{displayText}</div>
              )}
            </div>
            {!isEditing && (
              <div className={`queued-msg-foot${meta.isUser ? '' : ' is-sys'}`}>
                <span className="queued-meta-label">
                  {meta.isUser && <span className="queue-tray-dot" aria-hidden="true" />}
                  <span>{statusLabel}</span>
                </span>
                {renderActions(item, meta.editable, isBusy, isHandoff, steerLabel)}
              </div>
            )}
          </div>
        );
      })}

      {pendingWakeups.map((w) => {
        const isBusy = busyWakeupId === w.id;
        if (variant === 'subbot') {
          return (
            <div key={`wakeup-${w.id}`} className="queued-sub-card is-sys is-wakeup" data-wakeup-id={w.id}>
              <div className="queued-sub-hd">
                {renderWakeupHeader(w)}
                {renderWakeupActions(w, isBusy)}
              </div>
              <div className="queued-bubble-text" title={w.prompt}>{w.prompt}</div>
            </div>
          );
        }
        return (
          <div key={`wakeup-${w.id}`} className="msg bot queued-msg wakeup-msg" data-wakeup-id={w.id}>
            <div className="bubble is-queued-sys is-wakeup">
              {renderWakeupHeader(w)}
              <div className="queued-bubble-text" title={w.prompt}>{w.prompt}</div>
            </div>
            <div className="queued-msg-foot is-sys">
              {renderWakeupActions(w, isBusy)}
            </div>
          </div>
        );
      })}
    </div>
  );
};
