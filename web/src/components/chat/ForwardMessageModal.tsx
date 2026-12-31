import '../../styles/features/chat-fwd-modal.css';
import React, { useEffect, useId, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { BotStatus, ChatMessage, ResolvedLang } from '../../types';
import {
  getSharedBotLastTimestamps,
  getSharedBotListLayout,
  resolveOrderedBots,
  subscribeBotLastTimestamps,
  subscribeBotListLayout,
  type BotListLayoutState,
} from '../../lib/botListLayout';
import { buildForwardPreviewSnippet } from '../../lib/forwardMessage';
import { translate } from '../../lib/i18n';
import { BotAvatar } from '../BotAvatar';

export interface ForwardMessageModalProps {
  open: boolean;
  sourceBotId: string;
  sourceBotName?: string;
  messages: ChatMessage[];
  merged?: boolean;
  bots: BotStatus[];
  layout?: BotListLayoutState;
  lastTimestamps?: Record<string, string>;
  lang: ResolvedLang;
  onClose: () => void;
  onSelectTarget: (targetBot: BotStatus) => void;
}

export const ForwardMessageModal: React.FC<ForwardMessageModalProps> = ({
  open,
  sourceBotId,
  sourceBotName,
  messages,
  merged = false,
  bots,
  layout,
  lastTimestamps,
  lang,
  onClose,
  onSelectTarget,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const titleId = useId();
  const searchId = useId();

  const [query, setQuery] = useState('');
  const searchRef = useRef<HTMLInputElement | null>(null);
  const firstMsg = messages[0];
  const resolvedSourceName = sourceBotName || bots.find((b) => b.id === sourceBotId)?.name || sourceBotId;

  const sharedLayout = useSyncExternalStore(
    subscribeBotListLayout,
    getSharedBotListLayout,
    getSharedBotListLayout,
  );
  const sharedLastTimestamps = useSyncExternalStore(
    subscribeBotLastTimestamps,
    getSharedBotLastTimestamps,
    getSharedBotLastTimestamps,
  );
  const effectiveLayout = layout ?? sharedLayout;
  const effectiveLastTimestamps = lastTimestamps ?? sharedLastTimestamps;

  const orderedBots = useMemo(() => {
    let ts = effectiveLastTimestamps;
    let mergedTs: Record<string, string> | null = null;
    for (let i = 0; i < bots.length; i += 1) {
      const b = bots[i];
      if (!ts[b.id] && b.lastMessage?.createdAt) {
        if (!mergedTs) mergedTs = { ...ts };
        mergedTs[b.id] = b.lastMessage.createdAt;
      }
    }
    return resolveOrderedBots(effectiveLayout, bots, mergedTs ?? ts, '');
  }, [effectiveLayout, bots, effectiveLastTimestamps]);

  const indexedCandidates = useMemo(
    () =>
      orderedBots
        .filter((b) => b.id !== sourceBotId)
        .map((bot) => ({
          bot,
          hay: `${bot.name || ''} ${bot.id} ${bot.tag || ''} ${bot.description || ''}`.toLowerCase(),
        })),
    [orderedBots, sourceBotId],
  );

  const candidates = useMemo(
    () => indexedCandidates.map((entry) => entry.bot),
    [indexedCandidates],
  );

  const filteredCandidates = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return candidates;
    const out: BotStatus[] = [];
    for (let i = 0; i < indexedCandidates.length; i += 1) {
      if (indexedCandidates[i].hay.includes(q)) {
        out.push(indexedCandidates[i].bot);
      }
    }
    return out;
  }, [candidates, indexedCandidates, query]);

  const previewText = useMemo(
    () => (open && !merged && firstMsg ? buildForwardPreviewSnippet(firstMsg.text) : ''),
    [open, merged, firstMsg],
  );

  const mergedPreviewLines = useMemo(() => {
    if (!open || !merged) return [] as string[];
    const youLabel = translate(lang, 'msgSenderYou');
    const attFallback = translate(lang, 'msgForwardAttachmentOnly');
    const out: string[] = [];
    for (let i = 0; i < messages.length && out.length < 3; i += 1) {
      const m = messages[i];
      const speaker = (m.role || '').toLowerCase() === 'user' ? youLabel : resolvedSourceName;
      const snippet = buildForwardPreviewSnippet(m.text, 90) || (m.media && m.media.length > 0 ? attFallback : '');
      if (snippet) out.push(`${speaker}: ${snippet}`);
    }
    return out;
  }, [open, merged, messages, lang, resolvedSourceName]);

  const resetKey = messages.map((m) => m.id).join(',');
  useEffect(() => {
    if (!open) return;
    setQuery('');
    const raf = window.requestAnimationFrame(() => {
      searchRef.current?.focus();
    });
    return () => window.cancelAnimationFrame(raf);
  }, [open, resetKey, sourceBotId]);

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

  if (!open || messages.length === 0) return null;

  const attachmentCount = messages.reduce((sum, m) => sum + (m.media?.length ?? 0), 0);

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
      <div
        className="dlg fwd-dlg"
        data-testid="chat.forward.dialog"
      >
        <div className="dlg-h">
          <div className="fwd-dlg-head">
            <h3 id={titleId}>{t('msgForwardTargetLabel')}</h3>
          </div>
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

        <div className="dlg-b">
          {(merged || previewText || attachmentCount > 0) && (
            <div className="fwd-preview" data-testid="chat.forward.preview">
              {merged ? (
                <>
                  <div className="fwd-preview-title">
                    {t('msgMergedForwardTitle', { bot: resolvedSourceName, count: messages.length })}
                  </div>
                  {mergedPreviewLines.map((line, idx) => (
                    <div key={idx} className="fwd-preview-line">{line}</div>
                  ))}
                </>
              ) : previewText ? (
                <div className="fwd-preview-text">{previewText}</div>
              ) : null}
              {attachmentCount > 0 ? (
                <div className="fwd-preview-att">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48" />
                  </svg>
                  <span>{t('msgForwardAttachments', { count: attachmentCount })}</span>
                </div>
              ) : null}
            </div>
          )}

          <div className="fwd-section">
            {candidates.length > 0 ? (
              <>
                <input
                  ref={searchRef}
                  id={searchId}
                  type="search"
                  className="fwd-search"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder={t('msgForwardSearchPh')}
                  aria-label={t('msgForwardSearchPh')}
                />
                {filteredCandidates.length > 0 ? (
                  <div className="fwd-list" role="listbox" aria-label={t('msgForwardTargetLabel')}>
                    {filteredCandidates.map((b) => (
                      <button
                        key={b.id}
                        type="button"
                        role="option"
                        aria-selected="false"
                        className="fwd-row"
                        data-testid={`chat.forward.target.${b.id}`}
                        onClick={() => onSelectTarget(b)}
                      >
                        <BotAvatar id={b.id} bots={bots} className="fwd-row-av" />
                        <span className="fwd-row-main">
                          <span className="fwd-row-name">{b.name || b.id}</span>
                          {b.tag ? <span className="bot-tag">{b.tag}</span> : null}
                        </span>
                        <svg className="fwd-row-chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                          <path d="m9 18 6-6-6-6" />
                        </svg>
                      </button>
                    ))}
                  </div>
                ) : (
                  <div className="fwd-empty">{t('msgForwardNoMatches')}</div>
                )}
              </>
            ) : (
              <div className="fwd-empty">{t('msgForwardNoTargets')}</div>
            )}
          </div>
        </div>

        <div className="dlg-f">
          <button type="button" className="btn" onClick={onClose}>
            {t('cancel')}
          </button>
        </div>
      </div>
    </div>
  );
};
