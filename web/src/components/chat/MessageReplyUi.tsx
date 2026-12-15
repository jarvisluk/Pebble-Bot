import React, { useEffect, useRef } from 'react';
import type { BotStatus, ChatMessage, MessageReplyTo, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';

export function resolveReplySender(
  reply: MessageReplyTo,
  botName: string,
  lang: ResolvedLang
): string {
  const explicit = (reply.senderName || '').trim();
  if (explicit) return explicit;
  const role = (reply.role || '').toLowerCase();
  if (role === 'user') return translate(lang, 'msgSenderYou');
  return botName || 'Bot';
}

export function buildMessageReplyTarget(
  msg: ChatMessage,
  botName: string,
  lang: ResolvedLang,
  bots?: BotStatus[],
  quote?: string
): MessageReplyTo {
  const trimmedQuote = (quote || '').trim();
  let sender = botName || 'Bot';
  if (msg.role === 'user') {
    sender = translate(lang, 'msgSenderYou');
  } else if (msg.role === 'bot_in' || msg.role === 'bot_out') {
    const raw = (msg.role === 'bot_out' ? msg.to : msg.from) || '';
    const peerId = raw.startsWith('bot:') ? raw.slice(4) : raw;
    sender = bots?.find((b) => b.id === peerId)?.name || peerId || sender;
  }
  const source = trimmedQuote || msg.text || '';
  const singleLine = source
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean)
    .join(' ');
  const excerpt = singleLine.length > 200 ? `${singleLine.slice(0, 200)}…` : singleLine;
  return {
    messageId: msg.id,
    role: msg.role,
    senderName: sender,
    excerpt,
    ...(trimmedQuote ? { quote: trimmedQuote } : {}),
  };
}

interface MessageReplyReferenceProps {
  reply: MessageReplyTo;
  botName: string;
  lang: ResolvedLang;
  onUserBubble?: boolean;
  onJump?: (messageId: string) => void;
}

export const MessageReplyReference: React.FC<MessageReplyReferenceProps> = ({
  reply,
  botName,
  lang,
  onUserBubble = false,
  onJump,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const sender = resolveReplySender(reply, botName, lang);
  const snippet = (reply.quote || reply.excerpt || '').trim() || t('msgRepliedAttachment');
  const cls = `msg-reply-ref${onUserBubble ? ' is-me' : ''}`;

  if (onJump) {
    return (
      <button
        type="button"
        className={cls}
        onClick={(e) => {
          e.stopPropagation();
          onJump(reply.messageId);
        }}
        aria-label={`${t('msgJumpToReplied')}: ${sender}`}
        title={t('msgJumpToReplied')}
      >
        <span className="msg-reply-ref-bar" aria-hidden="true" />
        <span className="msg-reply-ref-body">
          <span className="msg-reply-ref-sender">{sender}</span>
          <span className="msg-reply-ref-text">{snippet}</span>
        </span>
      </button>
    );
  }

  return (
    <div className={cls}>
      <span className="msg-reply-ref-bar" aria-hidden="true" />
      <span className="msg-reply-ref-body">
        <span className="msg-reply-ref-sender">{sender}</span>
        <span className="msg-reply-ref-text">{snippet}</span>
      </span>
    </div>
  );
};

interface ComposerReplyBarProps {
  reply: MessageReplyTo;
  botName: string;
  lang: ResolvedLang;
  onCancel: () => void;
}

export const ComposerReplyBar: React.FC<ComposerReplyBarProps> = ({
  reply,
  botName,
  lang,
  onCancel,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const sender = resolveReplySender(reply, botName, lang);
  const snippet = (reply.quote || reply.excerpt || '').trim() || t('msgRepliedAttachment');
  return (
    <div className="composer-reply-bar" data-testid="chat.composer.replyPreview">
      <span className="composer-reply-accent" aria-hidden="true" />
      <div className="composer-reply-body">
        <div className="composer-reply-title">{t('msgReplyingTo', { sender })}</div>
        <div className="composer-reply-excerpt">{snippet}</div>
      </div>
      <button
        type="button"
        className="composer-reply-close"
        aria-label={t('msgCancelReply')}
        title={t('msgCancelReply')}
        onClick={onCancel}
      >
        <svg
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="2.2"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M18 6 6 18M6 6l12 12" />
        </svg>
      </button>
    </div>
  );
};

export interface MessageContextMenuState {
  msg: ChatMessage;
  x: number;
  y: number;
  selectedText: string;
}

interface MessageContextMenuProps {
  menu: MessageContextMenuState | null;
  lang: ResolvedLang;
  onReply: (msg: ChatMessage, quote?: string) => void;
  onCopy: (text: string) => void;
  onClose: () => void;
}

export const MessageContextMenu: React.FC<MessageContextMenuProps> = ({
  menu,
  lang,
  onReply,
  onCopy,
  onClose,
}) => {
  const menuRef = useRef<HTMLDivElement>(null);
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  useEffect(() => {
    if (!menu) return;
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
    window.addEventListener('pointerdown', onPointerDown, true);
    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('scroll', onScroll, true);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown, true);
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('scroll', onScroll, true);
    };
  }, [menu, onClose]);

  if (!menu) return null;

  const vw = typeof window !== 'undefined' ? window.innerWidth : 1200;
  const vh = typeof window !== 'undefined' ? window.innerHeight : 800;
  const menuW = 196;
  const menuH = menu.selectedText ? 132 : 92;
  const left = Math.max(8, Math.min(menu.x, vw - menuW - 8));
  const top = Math.max(8, Math.min(menu.y, vh - menuH - 8));
  const copySource = menu.selectedText || menu.msg.text || '';

  return (
    <div
      ref={menuRef}
      className="msg-ctx-menu"
      role="menu"
      style={{ left, top }}
    >
      {menu.selectedText && (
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
      {copySource.trim() && (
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
    </div>
  );
};
