import React, { useState } from 'react';
import type { QueuedItem, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';

interface QueuedTrayProps {
  items: QueuedItem[];
  queuedCount?: number;
  queueHeld?: boolean;
  running?: boolean;
  supportsSteer?: boolean;
  lang: ResolvedLang;
  inDesktopSidebar?: boolean;
  onResume?: () => Promise<void>;
  onSteerItem?: (itemId: number) => Promise<void>;
  onEditItem?: (itemId: number, text: string) => Promise<void>;
  onDeleteItem?: (itemId: number) => Promise<void>;
}

const MAX_COLLAPSED = 3;

export const QueuedTray: React.FC<QueuedTrayProps> = ({
  items,
  queuedCount = 0,
  queueHeld = false,
  running = false,
  supportsSteer = false,
  lang,
  inDesktopSidebar = false,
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

  const count = items.length > 0 ? items.length : queuedCount;
  if (count <= 0 && !queueHeld) return null;

  if (items.length === 0) {
    return (
      <div className="composer-status-row">
        <span
          className="composer-queued-pill"
          role="status"
          aria-live="polite"
          data-testid={inDesktopSidebar ? undefined : 'chat.composer.queued'}
        >
          <span className="composer-queued-dot" aria-hidden="true" />
          <span>{t('queueCount', { n: count })}</span>
        </span>
      </div>
    );
  }

  const visible = expanded ? items : items.slice(0, MAX_COLLAPSED);
  const hiddenCount = Math.max(0, items.length - visible.length);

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

  const handleResume = async () => {
    if (!onResume || resuming) return;
    setResuming(true);
    try {
      await onResume();
    } finally {
      setResuming(false);
    }
  };

  return (
    <div
      className={`queue-tray${queueHeld ? ' is-held' : ''}`}
      role="region"
      aria-label={t('queueCount', { n: items.length })}
      data-testid={inDesktopSidebar ? undefined : 'chat.composer.queueTray'}
    >
      <div className="queue-tray-hd">
        <span className="queue-tray-title">
          <span className={`queue-tray-dot${queueHeld ? ' held' : ''}`} aria-hidden="true" />
          <span>{queueHeld ? t('queuePaused') : t('queueCount', { n: items.length })}</span>
          {queueHeld && items.length > 0 && (
            <span className="queue-tray-sub">· {t('queueCount', { n: items.length })}</span>
          )}
        </span>
        <div className="queue-tray-hd-actions">
          {items.length > MAX_COLLAPSED && (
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

      <div className="queue-tray-list">
        {visible.map((item) => {
          const isEditing = editingId === item.id;
          const isBusy = busyId === item.id;
          const steerLabel =
            running && !supportsSteer ? t('sendSteerQueuedFront') : t('queueSteerNow');
          return (
            <div key={item.id} className="queue-tray-row">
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
                <>
                  <div className="queue-tray-text-wrap">
                    {item.mode === 'queued_front' && (
                      <span className="queue-tray-badge">{t('queueFrontBadge')}</span>
                    )}
                    <span className="queue-tray-text" title={item.text}>
                      {item.text || (item.mediaCount ? `[${item.mediaCount}]` : '')}
                    </span>
                  </div>
                  <div className="queue-tray-actions">
                    {onSteerItem && (
                      <button
                        type="button"
                        className="queue-tray-act"
                        disabled={isBusy}
                        aria-label={steerLabel}
                        title={steerLabel}
                        onClick={() => void runAction(item.id, onSteerItem)}
                      >
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                          <path d="M12 19V5M5 12l7-7 7 7" />
                        </svg>
                      </button>
                    )}
                    {onEditItem && (
                      <button
                        type="button"
                        className="queue-tray-act"
                        disabled={isBusy}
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
                        disabled={isBusy}
                        aria-label={t('queueDelete')}
                        title={t('queueDelete')}
                        onClick={() => void runAction(item.id, onDeleteItem)}
                      >
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                          <path d="M18 6L6 18M6 6l12 12" />
                        </svg>
                      </button>
                    )}
                  </div>
                </>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
};
