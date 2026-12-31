import '../../styles/features/chat-msg-ctx.css';
import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { PendingAttachment, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';

export interface ComposerAttachmentMenuState {
  att: PendingAttachment;
  x: number;
  y: number;
}

interface ComposerAttachmentMenuProps {
  menu: ComposerAttachmentMenuState | null;
  lang: ResolvedLang;
  onCopy: (att: PendingAttachment) => void;
  onCut: (att: PendingAttachment) => void;
  onClose: () => void;
}

export const ComposerAttachmentMenu: React.FC<ComposerAttachmentMenuProps> = ({
  menu,
  lang,
  onCopy,
  onCut,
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
        e.preventDefault();
        e.stopPropagation();
        onClose();
        return;
      }
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey) {
        const lower = e.key.toLowerCase();
        if (lower === 'c') {
          e.preventDefault();
          e.stopPropagation();
          onCopy(menu.att);
          onClose();
        } else if (lower === 'x') {
          e.preventDefault();
          e.stopPropagation();
          onCut(menu.att);
          onClose();
        }
      }
    };
    const onScroll = () => onClose();
    const onResize = () => onClose();
    window.addEventListener('pointerdown', onPointerDown, true);
    window.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('resize', onResize);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown, true);
      window.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('resize', onResize);
    };
  }, [menu, onClose, onCopy, onCut]);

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

  const vw = typeof window !== 'undefined' ? window.innerWidth : 1200;
  const vh = typeof window !== 'undefined' ? window.innerHeight : 800;
  const left = pos?.left ?? Math.max(8, Math.min(menu.x, vw - 188));
  const top = pos?.top ?? Math.max(8, Math.min(menu.y, vh - 96));

  return createPortal(
    <div
      ref={menuRef}
      className="msg-ctx-menu"
      role="menu"
      aria-label={menu.att.name}
      data-testid="chat.composer.attMenu"
      style={{ left, top }}
    >
      <button
        type="button"
        role="menuitem"
        className="msg-ctx-item"
        data-testid="chat.composer.attMenu.copy"
        onClick={() => {
          onCopy(menu.att);
          onClose();
        }}
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <rect width="14" height="14" x="8" y="8" rx="2" ry="2" />
          <path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2" />
        </svg>
        <span>{t('composerCopyImage')}</span>
      </button>
      <button
        type="button"
        role="menuitem"
        className="msg-ctx-item"
        data-testid="chat.composer.attMenu.cut"
        onClick={() => {
          onCut(menu.att);
          onClose();
        }}
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <circle cx="6" cy="6" r="3" />
          <circle cx="6" cy="18" r="3" />
          <path d="M20 4 8.12 15.88" />
          <path d="M14.47 14.48 20 20" />
          <path d="M8.12 8.12 12 12" />
        </svg>
        <span>{t('composerCutImage')}</span>
      </button>
    </div>,
    document.body,
  );
};
