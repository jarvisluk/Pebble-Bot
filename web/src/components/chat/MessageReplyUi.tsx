import React from 'react'; import type { BotStatus, ChatMessage, MessageReplyTo, PendingForward, ResolvedLang } from '../../types'; import { buildForwardPreviewSnippet, isMergedPendingForward } from '../../lib/forwardMessage'; import { translate } from '../../lib/i18n'; export type { MessageContextMenuState } from './MessageContextMenu'; export function resolveReplySender(reply: MessageReplyTo, botName: string, lang: ResolvedLang): string { const explicit = (reply.senderName || '').trim(); if (explicit) return explicit; const role = (reply.role || '').toLowerCase(); if (role === 'user') return translate(lang, 'msgSenderYou'); return botName || 'Bot'; }
export function buildMessageReplyTarget(msg: ChatMessage, botName: string, lang: ResolvedLang, bots?: BotStatus[], quote?: string): MessageReplyTo { const trimmedQuote = (quote || '').trim(); let sender = botName || 'Bot'; if (msg.role === 'user') { sender = translate(lang, 'msgSenderYou'); } else if (msg.role === 'bot_in' || msg.role === 'bot_out') { const raw = (msg.role === 'bot_out' ? msg.to : msg.from) || ''; const peerId = raw.startsWith('bot:') ? raw.slice(4) : raw; sender = bots?.find((b) => b.id === peerId)?.name || peerId || sender; } const source = trimmedQuote || msg.text || ''; const excerpt = buildForwardPreviewSnippet(source, 200); return { messageId: msg.id, role: msg.role, senderName: sender, excerpt, ...(trimmedQuote ? { quote: trimmedQuote } : {}) }; } interface MessageReplyReferenceProps { reply: MessageReplyTo; botName: string; lang: ResolvedLang; onUserBubble?: boolean; onJump?: (messageId: string) => void; }
export const MessageReplyReference: React.FC<MessageReplyReferenceProps> = ({ reply, botName, lang, onUserBubble = false, onJump }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const sender = resolveReplySender(reply, botName, lang); const snippet = (reply.quote || reply.excerpt || '').trim() || t('msgRepliedAttachment'); const cls = `msg-reply-ref${onUserBubble ? ' is-me' : ''}`; if (onJump) { return (<button type="button" className={cls} onClick={(e) => { e.stopPropagation(); onJump(reply.messageId); }} aria-label={`${t('msgJumpToReplied')}: ${sender}`} title={t('msgJumpToReplied')}><span className="msg-reply-ref-bar" aria-hidden="true" /><span className="msg-reply-ref-body"><span className="msg-reply-ref-sender">{sender}</span><span className="msg-reply-ref-text">{snippet}</span></span></button>); } return (<div className={cls}><span className="msg-reply-ref-bar" aria-hidden="true" /><span className="msg-reply-ref-body"><span className="msg-reply-ref-sender">{sender}</span><span className="msg-reply-ref-text">{snippet}</span></span></div>);
};
interface ComposerReplyBarProps { reply: MessageReplyTo; botName: string; lang: ResolvedLang; onCancel: () => void; }
export const ComposerReplyBar: React.FC<ComposerReplyBarProps> = ({ reply, botName, lang, onCancel }) => { const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const sender = resolveReplySender(reply, botName, lang); const snippet = (reply.quote || reply.excerpt || '').trim() || t('msgRepliedAttachment'); return (<div className="composer-reply-bar" data-testid="chat.composer.replyPreview"><span className="composer-reply-accent" aria-hidden="true" /><div className="composer-reply-body"><div className="composer-reply-title">{t('msgReplyingTo', { sender })}</div><div className="composer-reply-excerpt">{snippet}</div></div><button type="button" className="composer-reply-close" aria-label={t('msgCancelReply')} title={t('msgCancelReply')} onClick={onCancel}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M18 6 6 18M6 6l12 12" /></svg></button></div>); };
interface ComposerForwardBarProps { forward: PendingForward; lang: ResolvedLang; onCancel: () => void; }
export const ComposerForwardBar: React.FC<ComposerForwardBarProps> = ({ forward, lang, onCancel }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const isMerged = isMergedPendingForward(forward);
  const itemCount = forward.items?.length ?? forward.messageIds?.length ?? 1;
  const snippet = buildForwardPreviewSnippet(forward.text, 180) || t('msgForwardAttachmentOnly');
  const attCount = forward.media?.length ?? 0;
  const titleLabel = isMerged
    ? t('msgMergedForwardingFrom', { bot: forward.sourceBotName, count: itemCount })
    : t('msgForwardingFrom', { bot: forward.sourceBotName });
  return (
    <div className="composer-reply-bar is-forward" data-testid="chat.composer.forwardPreview">
      <span className="composer-reply-accent" aria-hidden="true" />
      <div className="composer-reply-body">
        <div className="composer-reply-title is-forward">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <polyline points="15 17 20 12 15 7" />
            <path d="M4 18v-2a4 4 0 0 1 4-4h12" />
          </svg>
          <span>{titleLabel}</span>
          {attCount > 0 ? <span className="composer-fwd-meta">· {t('msgForwardAttachments', { count: attCount })}</span> : null}
        </div>
        <div className="composer-reply-excerpt">{snippet}</div>
      </div>
      <button type="button" className="composer-reply-close" aria-label={t('msgForwardCancel')} title={t('msgForwardCancel')} onClick={onCancel}>
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M18 6 6 18M6 6l12 12" />
        </svg>
      </button>
    </div>
  );
};
