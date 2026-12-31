import '../../styles/features/chat-msg-ctx.css';
import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { ChatMessage, ResolvedLang } from '../../types';
import { getMessageContextMenuActions, isForwardableChatMessage, type MessageContextMenuActionId } from '../../lib/chatOutbox';
import { translate } from '../../lib/i18n';
import type { SubtaskMessageOrigin } from '../../lib/tasks';

export { getMessageContextMenuActions, type MessageContextMenuActionId };

export interface MessageContextMenuState {
  msg: ChatMessage;
  x: number;
  y: number;
  selectedText: string;
}

interface MessageContextMenuProps {
  menu: MessageContextMenuState | null;
  lang: ResolvedLang;
  subtaskOrigin?: SubtaskMessageOrigin | null;
  onReply?: (msg: ChatMessage, quote?: string) => void;
  onForward?: (msg: ChatMessage) => void;
  onSelectMessage?: (msg: ChatMessage) => void;
  onRetryFailed?: (msg: ChatMessage) => void;
  onDeleteFailed?: (msg: ChatMessage) => void;
  onViewSubsession?: (origin: SubtaskMessageOrigin) => void;
  onCopy: (text: string) => void;
  onClose: () => void;
}

export const MessageContextMenu: React.FC<MessageContextMenuProps> = ({
  menu,
  lang,
  subtaskOrigin,
  onReply,
  onForward,
  onSelectMessage,
  onRetryFailed,
  onDeleteFailed,
  onViewSubsession,
  onCopy,
  onClose,
}) => {
  const menuRef = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null);
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  useEffect(() => {
    if (!menu) {
      setPos(null);
      return;
    }
    const onPointerDown = (e: PointerEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        onClose();
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        onClose();
      }
    };
    const onScroll = () => onClose();
    const onResize = () => onClose();
    window.addEventListener('pointerdown', onPointerDown, true);
    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('resize', onResize);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown, true);
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('resize', onResize);
    };
  }, [menu, onClose]);

  useLayoutEffect(() => {
    if (!menu) return;
    const el = menuRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const margin = 8;
    const nextLeft = Math.max(margin, Math.min(menu.x, window.innerWidth - rect.width - margin));
    const nextTop = Math.max(margin, Math.min(menu.y, window.innerHeight - rect.height - margin));
    setPos((prev) => (prev && prev.left === nextLeft && prev.top === nextTop ? prev : { left: nextLeft, top: nextTop }));
  }, [menu]);

  if (!menu || typeof document === 'undefined') return null;
  const canViewSubsession = Boolean(subtaskOrigin && onViewSubsession);
  const actions = getMessageContextMenuActions(menu.msg, menu.selectedText, {
    canForward: Boolean(onForward) && isForwardableChatMessage(menu.msg),
    canSelect: Boolean(onSelectMessage) && isForwardableChatMessage(menu.msg),
    canViewSubsession,
  });
  if (actions.length === 0) return null;
  const hasViewSubsession = actions.includes('view_subsession') && Boolean(subtaskOrigin && onViewSubsession);
  const hasPrimaryActions = actions.some((a) => a !== 'view_subsession');
  const vw = typeof window !== 'undefined' ? window.innerWidth : 1200;
  const vh = typeof window !== 'undefined' ? window.innerHeight : 800;
  const menuW = hasViewSubsession ? 248 : 196;
  const menuH = actions.length * 40 + (hasViewSubsession ? 28 : 0) + 12;
  const left = pos?.left ?? Math.max(8, Math.min(menu.x, vw - menuW - 8));
  const top = pos?.top ?? Math.max(8, Math.min(menu.y, vh - menuH - 8));
  const copySource = menu.selectedText || menu.msg.text || '';

  return createPortal(
    <div ref={menuRef} className="msg-ctx-menu" role="menu" style={{ left, top }}>
      {actions.includes('retry') && onRetryFailed && (
        <button
          type="button"
          role="menuitem"
          className="msg-ctx-item"
          onClick={() => {
            onRetryFailed(menu.msg);
            onClose();
          }}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M21 12a9 9 0 1 1-2.64-6.36" />
            <polyline points="21 3 21 9 15 9" />
          </svg>
          <span>{t('msgRetrySend')}</span>
        </button>
      )}
      {actions.includes('quote') && onReply && (
        <button
          type="button"
          role="menuitem"
          className="msg-ctx-item"
          onClick={() => {
            onReply(menu.msg, menu.selectedText);
            onClose();
          }}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M3 21c3 0 7-1 7-8V5c0-1.25-.756-2.017-2-2H4c-1.25 0-2 .75-2 1.972V11c0 1.25.75 2 2 2 1 0 1 0 1 1v1c0 1-1 2-2 2s-1 .008-1 1.031V21z" />
            <path d="M15 21c3 0 7-1 7-8V5c0-1.25-.757-2.017-2-2h-4c-1.25 0-2 .75-2 1.972V11c0 1.25.75 2 2 2h.75c0 2.25.25 4-2.75 4v3z" />
          </svg>
          <span>{t('msgQuoteSelection')}</span>
        </button>
      )}
      {actions.includes('reply') && onReply && (
        <button
          type="button"
          role="menuitem"
          className="msg-ctx-item"
          onClick={() => {
            onReply(menu.msg);
            onClose();
          }}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <polyline points="9 17 4 12 9 7" />
            <path d="M20 18v-2a4 4 0 0 0-4-4H4" />
          </svg>
          <span>{t('msgReply')}</span>
        </button>
      )}
      {actions.includes('forward') && onForward && (
        <button
          type="button"
          role="menuitem"
          className="msg-ctx-item"
          onClick={() => {
            onForward(menu.msg);
            onClose();
          }}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <polyline points="15 17 20 12 15 7" />
            <path d="M4 18v-2a4 4 0 0 1 4-4h12" />
          </svg>
          <span>{t('msgForward')}</span>
        </button>
      )}
      {actions.includes('select') && onSelectMessage && (
        <button
          type="button"
          role="menuitem"
          className="msg-ctx-item"
          data-testid="chat.ctx.multiSelect"
          onClick={() => {
            onSelectMessage(menu.msg);
            onClose();
          }}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <circle cx="12" cy="12" r="9" />
            <path d="m9 12 2 2 4-4" />
          </svg>
          <span>{t('msgMultiSelect')}</span>
        </button>
      )}
      {actions.includes('copy') && (
        <button
          type="button"
          role="menuitem"
          className="msg-ctx-item"
          onClick={() => {
            onCopy(copySource);
            onClose();
          }}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <rect width="14" height="14" x="8" y="8" rx="2" ry="2" />
            <path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2" />
          </svg>
          <span>{t('copy')}</span>
        </button>
      )}
      {actions.includes('delete_failed') && onDeleteFailed && (
        <button
          type="button"
          role="menuitem"
          className="msg-ctx-item is-danger"
          onClick={() => {
            onDeleteFailed(menu.msg);
            onClose();
          }}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M3 6h18" />
            <path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6" />
            <path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2" />
          </svg>
          <span>{t('msgDeleteFailed')}</span>
        </button>
      )}
      {hasViewSubsession && subtaskOrigin && onViewSubsession && (
        <>
          {hasPrimaryActions && <div className="msg-ctx-sep" role="separator" />}
          <button
            type="button"
            role="menuitem"
            className="msg-ctx-item is-subtask"
            data-testid="chat.ctx.viewSubsession"
            onClick={() => {
              onViewSubsession(subtaskOrigin);
              onClose();
            }}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <circle cx="6" cy="5.5" r="2.2" />
              <circle cx="18" cy="7.5" r="2.2" />
              <circle cx="6" cy="18.5" r="2.2" />
              <path d="M6 7.8v8.4M18 9.8c0 4.2-3 5.2-12 5.2" />
            </svg>
            <span className="msg-ctx-item-stack">
              <span className="msg-ctx-item-label">{t('msgViewSubsession')}</span>
              {subtaskOrigin.subtitle && (
                <span className="msg-ctx-item-sub">{subtaskOrigin.subtitle}</span>
              )}
            </span>
          </button>
        </>
      )}
    </div>,
    document.body
  );
};
