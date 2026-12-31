import '../../styles/features/chat-fwd-modal.css';
import React, { useEffect, useId, useMemo } from 'react';
import type { BotStatus, ChatMessage, MessageMedia, ResolvedLang, StageRef } from '../../types';
import {
  formatSelectedMessagesForCopy,
  resolveForwardedMessageParts,
  resolveMergedItemSpeaker,
} from '../../lib/forwardMessage';
import { translate } from '../../lib/i18n';
import { renderMarkdownHtml } from '../../lib/markdown';
import { formatStamp } from '../../lib/theme';
import { isImageMedia, MessageAttachments, UserImageThumbs } from './MessageAttachments';

export interface MergedForwardDetailModalProps {
  open: boolean;
  message: ChatMessage;
  bots: BotStatus[];
  canUseTerminal?: boolean;
  lang: ResolvedLang;
  onClose: () => void;
  onCopyAll?: (text: string) => void;
  onPreviewImage: (media: MessageMedia) => void;
  onPreviewTextAttachment?: (media: MessageMedia) => void;
  onOpenStageRef?: (ref: StageRef) => void;
}

export const MergedForwardDetailModal: React.FC<MergedForwardDetailModalProps> = ({
  open,
  message,
  bots,
  canUseTerminal = false,
  lang,
  onClose,
  onCopyAll,
  onPreviewImage,
  onPreviewTextAttachment,
  onOpenStageRef,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const titleId = useId();
  const fwd = message.forwardedFrom;
  const parts = useMemo(() => resolveForwardedMessageParts(message), [message]);
  const botLabel = useMemo(() => {
    if (!fwd) return 'Bot';
    return bots.find((b) => b.id === fwd.botId)?.name || fwd.botName || fwd.botId;
  }, [bots, fwd]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [open, onClose]);

  const copyableTranscript = useMemo(() => {
    if (!open || !parts.isMerged) return '';
    return formatSelectedMessagesForCopy(
      parts.mergedItems.map(({ item, media }) => ({
        role: item.role || 'assistant',
        text: item.text || '',
        media,
      })),
      botLabel,
      translate(lang, 'msgSenderYou'),
      translate(lang, 'msgForwardAttachmentOnly'),
    );
  }, [open, parts, botLabel, lang]);

  if (!open || !parts.isMerged) return null;

  const youLabel = t('msgSenderYou');

  return (
    <div
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="dlg merged-fwd-dlg" data-testid="chat.mergedForward.dialog">
        <div className="dlg-h">
          <div className="fwd-dlg-head">
            <h3 id={titleId}>
              {t('msgMergedForwardTitle', { bot: botLabel, count: parts.mergedItems.length })}
            </h3>
          </div>
          {onCopyAll && copyableTranscript ? (
            <button
              type="button"
              className="btn merged-fwd-copy-btn"
              onClick={() => onCopyAll(copyableTranscript)}
            >
              {t('copy')}
            </button>
          ) : null}
          <button
            type="button"
            className="ic-btn"
            aria-label={t('close')}
            title={t('close')}
            onClick={onClose}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M18 6 6 18M6 6l12 12" />
            </svg>
          </button>
        </div>

        <div className="dlg-b merged-fwd-body">
          <div className="merged-fwd-list">
            {parts.mergedItems.map(({ item, media }, idx) => {
              const speaker = resolveMergedItemSpeaker(item, botLabel, youLabel);
              const isUser = (item.role || '').toLowerCase() === 'user';
              const stamp = item.createdAt ? formatStamp(item.createdAt, lang) : '';
              const images = media.filter(isImageMedia);
              const files = media.filter((m) => !isImageMedia(m));
              const text = (item.text || '').trim();
              const html = text
                ? renderMarkdownHtml(text, t('copy'), {
                    details: t('mdDetails'),
                    image: t('mdImage'),
                    run: canUseTerminal ? t('terminalRun') : undefined,
                  })
                : '';
              return (
                <div key={item.messageId || idx} className={`merged-fwd-item${isUser ? ' is-user' : ''}`}>
                  <div className="merged-fwd-item-head">
                    <span className="merged-fwd-item-speaker">{speaker}</span>
                    {stamp ? <span className="merged-fwd-item-time">{stamp}</span> : null}
                  </div>
                  {html ? (
                    <div
                      className="merged-fwd-item-text md-body"
                      dangerouslySetInnerHTML={{ __html: html }}
                    />
                  ) : null}
                  {images.length > 0 ? (
                    <UserImageThumbs media={images} lang={lang} align="start" onPreviewImage={onPreviewImage} />
                  ) : null}
                  {files.length > 0 ? (
                    <MessageAttachments
                      media={files}
                      hideImages
                      lang={lang}
                      onPreviewImage={onPreviewImage}
                      onPreviewTextAttachment={onPreviewTextAttachment}
                      onOpenFileInStage={
                        onOpenStageRef
                          ? (f) => onOpenStageRef({ id: `media:${f.id}`, kind: 'file', title: f.name || f.id, path: f.name || f.id, url: f.url })
                          : undefined
                      }
                    />
                  ) : null}
                </div>
              );
            })}
          </div>
        </div>

        <div className="dlg-f">
          <button type="button" className="btn" onClick={onClose}>
            {t('close')}
          </button>
        </div>
      </div>
    </div>
  );
};
