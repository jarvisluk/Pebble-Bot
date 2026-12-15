import React, { useEffect, useRef, useState } from 'react';
import type { QueuedItem, QueuedItemKind, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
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
  onResume?: () => Promise<void>;
  onSteerItem?: (itemId: number) => Promise<void>;
  onEditItem?: (itemId: number, text: string) => Promise<void>;
  onDeleteItem?: (itemId: number) => Promise<void>;
}

const MAX_COLLAPSED = 3;
export const QUEUE_REVEAL_DELAY_MS = 180;

export function resolveQueuedItemMeta(
  item: QueuedItem,
  t: (k: string, vars?: Record<string, string | number>) => string
): {
  kind: QueuedItemKind;
  isUser: boolean;
  editable: boolean;
  sourceLabel: string;
} {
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
  onResume,
  onSteerItem,
  onEditItem,
  onDeleteItem,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [expanded, setExpanded] = useState(false);
  const [editingId, setEditingId] = useState<number | null>(null);
  const [editText, setEditText] = useState('');
  const [busyId, setBusyId] = useState<number | null>(null);
  const [resuming, setResuming] = useState(false);
  const [revealedIds, setRevealedIds] = useState<Set<number>>(() => new Set());
  const [summaryRevealed, setSummaryRevealed] = useState(false);
  const revealedIdsRef = useRef<Set<number>>(new Set());
  const revealTimersRef = useRef<Map<number, number>>(new Map());

  useEffect(() => {
    const activeIds = new Set(items.map((item) => item.id));
    const timers = revealTimersRef.current;

    for (const [id, timerId] of Array.from(timers.entries())) {
      if (!activeIds.has(id) || queueHeld) {
        window.clearTimeout(timerId);
        timers.delete(id);
      }
    }

    const nextRevealed = new Set<number>();
    let changed = false;
    for (const id of revealedIdsRef.current) {
      if (activeIds.has(id)) {
        nextRevealed.add(id);
      } else {
        changed = true;
      }
    }
    if (queueHeld) {
      for (const id of activeIds) {
        if (!nextRevealed.has(id)) {
          nextRevealed.add(id);
          changed = true;
        }
      }
    }
    if (changed) {
      revealedIdsRef.current = nextRevealed;
      setRevealedIds(nextRevealed);
    }

    if (queueHeld) return;

    for (const item of items) {
      if (revealedIdsRef.current.has(item.id) || timers.has(item.id)) continue;
      const timerId = window.setTimeout(() => {
        timers.delete(item.id);
        if (revealedIdsRef.current.has(item.id)) return;
        const updated = new Set(revealedIdsRef.current);
        updated.add(item.id);
        revealedIdsRef.current = updated;
        setRevealedIds(updated);
      }, QUEUE_REVEAL_DELAY_MS);
      timers.set(item.id, timerId);
    }
  }, [items, queueHeld]);

  useEffect(() => {
    return () => {
      for (const timerId of revealTimersRef.current.values()) {
        window.clearTimeout(timerId);
      }
      revealTimersRef.current.clear();
    };
  }, []);

  useEffect(() => {
    if (queueHeld || items.length > 0 || queuedCount <= 0) {
      setSummaryRevealed(false);
      return;
    }
    const timerId = window.setTimeout(() => {
      setSummaryRevealed(true);
    }, QUEUE_REVEAL_DELAY_MS);
    return () => window.clearTimeout(timerId);
  }, [queueHeld, items.length, queuedCount]);

  const shownItems = queueHeld ? items : items.filter((item) => revealedIds.has(item.id));
  const showSummaryOnly = items.length === 0 && (queueHeld || (queuedCount > 0 && summaryRevealed));
  const count = shownItems.length > 0 ? shownItems.length : queuedCount;
  if (!queueHeld && shownItems.length === 0 && !showSummaryOnly) return null;

  if (shownItems.length === 0) {
    return (
      <div
        className="queued-stream"
        role="region"
        aria-label={t('queueCount', { n: count })}
        data-testid={inDesktopSidebar ? undefined : 'chat.composer.queueTray'}
      >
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
      </div>
    );
  }

  const visible = expanded ? shownItems : shownItems.slice(0, MAX_COLLAPSED);
  const hiddenCount = Math.max(0, shownItems.length - visible.length);

  const startEdit = (item: QueuedItem) => {
    setEditingId(item.id);
    setEditText(item.text);
  };

  const cancelEdit = () => {
    setEditingId(null);
    setEditText('');
  };

  const commitEdit = async (itemId: number) => {
    const trimmed = editText.trim();
    if (!trimmed || !onEditItem) return;
    setBusyId(itemId);
    try {
      await onEditItem(itemId, trimmed);
      setEditingId(null);
      setEditText('');
    } finally {
      setBusyId(null);
    }
  };

  const runAction = async (itemId: number, fn?: (id: number) => Promise<void>) => {
    if (!fn || busyId === itemId) return;
    setBusyId(itemId);
    try {
      await fn(itemId);
    } finally {
      setBusyId(null);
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
    steerLabel: string
  ) => (
    <div className="queued-msg-actions">
      {onSteerItem && (
        <button
          type="button"
          className="queue-tray-act"
          disabled={isBusy}
          aria-label={steerLabel}
          title={steerLabel}
          onClick={() => void runAction(item.id, onSteerItem)}
        >
          <svg
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2.1"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <path d="M12 19V5M5 12l7-7 7 7" />
          </svg>
        </button>
      )}
      {editable && onEditItem && (
        <button
          type="button"
          className="queue-tray-act"
          disabled={isBusy}
          aria-label={t('queueEdit')}
          title={t('queueEdit')}
          onClick={() => startEdit(item)}
        >
          <svg
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <path d="M12 20h9" />
            <path d="M16.5 3.5a2.121 2.121 0 1 1 3 3L7 19l-4 1 1-4L16.5 3.5z" />
          </svg>
        </button>
      )}
      {onDeleteItem && (
        <button
          type="button"
          className="queue-tray-act danger"
          disabled={isBusy}
          aria-label={t('queueDelete')}
          title={t('queueDelete')}
          onClick={() => void runAction(item.id, onDeleteItem)}
        >
          <svg
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2.1"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <path d="M18 6L6 18M6 6l12 12" />
          </svg>
        </button>
      )}
    </div>
  );

  return (
    <div
      className={`queued-stream${variant === 'subbot' ? ' is-subbot' : ''}`}
      role="region"
      aria-label={t('queueCount', { n: shownItems.length })}
      data-testid={inDesktopSidebar ? undefined : 'chat.composer.queueTray'}
    >
      {(queueHeld || shownItems.length > MAX_COLLAPSED) && (
        <div className={`queued-held-bar${queueHeld ? ' is-held' : ''}`}>
          <span className="queued-held-title">
            <span className="queue-tray-dot" aria-hidden="true" />
            <span>{queueHeld ? t('queuePaused') : t('queueCount', { n: shownItems.length })}</span>
            {queueHeld && <span className="queue-tray-sub">· {t('queueCount', { n: shownItems.length })}</span>}
          </span>
          <div className="queue-tray-hd-actions">
            {shownItems.length > MAX_COLLAPSED && (
              <button
                type="button"
                className="queue-tray-link"
                onClick={() => setExpanded((v) => !v)}
              >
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
        const isEditing = meta.editable && editingId === item.id;
        const isBusy = busyId === item.id;
        const steerLabel =
          running && !supportsSteer ? t('sendSteerQueuedFront') : t('queueSteerNow');
        const displayText = item.text || (item.mediaCount ? `[${item.mediaCount}]` : '');
        const statusLabel = item.mode === 'queued_front' ? t('queueFrontBadge') : t('queueItemQueued');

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
                {!isEditing && renderActions(item, meta.editable, isBusy, steerLabel)}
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
                  <button
                    type="button"
                    className="queue-tray-edit-btn primary"
                    disabled={isBusy || !editText.trim()}
                    onClick={() => void commitEdit(item.id)}
                  >
                    {t('queueSaveEdit')}
                  </button>
                  <button
                    type="button"
                    className="queue-tray-edit-btn"
                    disabled={isBusy}
                    onClick={cancelEdit}
                  >
                    {t('queueCancelEdit')}
                  </button>
                </div>
              ) : (
                <div className="queued-bubble-text" title={displayText}>
                  {displayText}
                </div>
              )}
            </div>
          );
        }

        const sideCls = meta.isUser ? 'me' : 'bot';
        return (
          <div
            key={item.id}
            className={`msg ${sideCls} queued-msg`}
            data-queued-kind={meta.kind}
          >
            <div className={`bubble ${meta.isUser ? 'is-queued-user' : 'is-queued-sys'}`}>
              {!meta.isUser && (
                <div className="queued-sys-hd">
                  <span className="queue-tray-dot" aria-hidden="true" />
                  <span>{meta.sourceLabel}</span>
                </div>
              )}
              {item.replyTo && (
                <MessageReplyReference
                  reply={item.replyTo}
                  botName={meta.sourceLabel}
                  lang={lang}
                  onUserBubble={meta.isUser}
                />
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
                  <button
                    type="button"
                    className="queue-tray-edit-btn primary"
                    disabled={isBusy || !editText.trim()}
                    onClick={() => void commitEdit(item.id)}
                  >
                    {t('queueSaveEdit')}
                  </button>
                  <button
                    type="button"
                    className="queue-tray-edit-btn"
                    disabled={isBusy}
                    onClick={cancelEdit}
                  >
                    {t('queueCancelEdit')}
                  </button>
                </div>
              ) : (
                <div className="queued-bubble-text" title={displayText}>
                  {displayText}
                </div>
              )}
            </div>
            {!isEditing && (
              <div className={`queued-msg-foot${meta.isUser ? '' : ' is-sys'}`}>
                <span className="queued-meta-label">
                  {meta.isUser && <span className="queue-tray-dot" aria-hidden="true" />}
                  <span>{statusLabel}</span>
                </span>
                {renderActions(item, meta.editable, isBusy, steerLabel)}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
};
