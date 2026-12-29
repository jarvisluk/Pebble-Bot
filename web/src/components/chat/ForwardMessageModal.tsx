import '../../styles/features/chat-fwd-modal.css';
import React, { useEffect, useId, useMemo, useRef, useState } from 'react';
import type { BotStatus, ChatMessage, ResolvedLang } from '../../types';
import { forwardBotMessage } from '../../lib/apiExtra';
import { translate } from '../../lib/i18n';
import { BotAvatar } from '../BotAvatar';

export interface ForwardMessageModalProps {
  open: boolean;
  sourceBotId: string;
  message: ChatMessage;
  bots: BotStatus[];
  lang: ResolvedLang;
  onClose: () => void;
  onForwarded: (targetBotId: string, targetBotName: string) => void;
}

function buildPreviewSnippet(text: string): string {
  const singleLine = (text || '')
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean)
    .join(' ');
  return singleLine.length > 220 ? `${singleLine.slice(0, 220)}…` : singleLine;
}

export const ForwardMessageModal: React.FC<ForwardMessageModalProps> = ({
  open,
  sourceBotId,
  message,
  bots,
  lang,
  onClose,
  onForwarded,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const titleId = useId();
  const searchId = useId();
  const noteId = useId();

  const [query, setQuery] = useState('');
  const [selectedBotId, setSelectedBotId] = useState('');
  const [note, setNote] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const searchRef = useRef<HTMLInputElement | null>(null);

  const candidates = useMemo(
    () => bots.filter((b) => b.id !== sourceBotId),
    [bots, sourceBotId],
  );

  const filteredCandidates = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return candidates;
    return candidates.filter((b) => {
      const hay = `${b.name || ''} ${b.id} ${b.tag || ''} ${b.description || ''}`.toLowerCase();
      return hay.includes(q);
    });
  }, [candidates, query]);

  useEffect(() => {
    if (!open) return;
    setQuery('');
    setSelectedBotId(candidates.length === 1 ? candidates[0].id : '');
    setNote('');
    setSubmitting(false);
    setError('');
    const raf = window.requestAnimationFrame(() => {
      searchRef.current?.focus();
    });
    return () => window.cancelAnimationFrame(raf);
  }, [open, message.id, sourceBotId, candidates]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !submitting) {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [open, submitting, onClose]);

  if (!open) return null;

  const previewText = buildPreviewSnippet(message.text);
  const attachmentCount = message.media?.length ?? 0;
  const selectedBot = candidates.find((b) => b.id === selectedBotId);
  const canSubmit = !submitting && Boolean(selectedBot);

  const handleSubmit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!selectedBot || submitting) return;
    setSubmitting(true);
    setError('');
    try {
      await forwardBotMessage(sourceBotId, message.id, {
        targetBotId: selectedBot.id,
        note: note.trim() || undefined,
        source: 'web',
        async: true,
      });
      onForwarded(selectedBot.id, selectedBot.name || selectedBot.id);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setError(t('msgForwardFailed', { err: msg }));
      setSubmitting(false);
    }
  };

  return (
    <div
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      onClick={(e) => {
        if (e.target === e.currentTarget && !submitting) onClose();
      }}
    >
      <form
        className="dlg fwd-dlg"
        data-testid="chat.forward.dialog"
        onSubmit={handleSubmit}
      >
        <div className="dlg-h">
          <div className="fwd-dlg-head">
            <h3 id={titleId}>{t('msgForwardTitle')}</h3>
          </div>
          <button
            type="button"
            className="ic-btn"
            aria-label={t('close')}
            title={t('close')}
            disabled={submitting}
            onClick={onClose}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M18 6 6 18M6 6l12 12" />
            </svg>
          </button>
        </div>

        <div className="dlg-b">
            <div className="fwd-section">
              <div className="fwd-label">{t('msgForwardPreviewLabel')}</div>
              <div className="fwd-preview">
                {previewText ? (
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
            </div>

            <div className="fwd-section">
              <label className="fwd-label" htmlFor={searchId}>{t('msgForwardTargetLabel')}</label>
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
                    disabled={submitting}
                  />
                  {filteredCandidates.length > 0 ? (
                    <div className="fwd-list" role="radiogroup" aria-label={t('msgForwardTargetLabel')}>
                      {filteredCandidates.map((b) => {
                        const sel = b.id === selectedBotId;
                        return (
                          <button
                            key={b.id}
                            type="button"
                            role="radio"
                            aria-checked={sel}
                            className={`fwd-row${sel ? ' sel' : ''}`}
                            disabled={submitting}
                            onClick={() => setSelectedBotId(b.id)}
                          >
                            <BotAvatar id={b.id} bots={bots} className="fwd-row-av" />
                            <span className="fwd-row-main">
                              <span className="fwd-row-name">{b.name || b.id}</span>
                              {b.tag ? <span className="bot-tag">{b.tag}</span> : null}
                            </span>
                            {sel ? (
                              <svg className="fwd-row-check" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                                <path d="M5 13l4.5 4.5L19 8" />
                              </svg>
                            ) : null}
                          </button>
                        );
                      })}
                    </div>
                  ) : (
                    <div className="fwd-empty">{t('msgForwardNoMatches')}</div>
                  )}
                </>
              ) : (
                <div className="fwd-empty">{t('msgForwardNoTargets')}</div>
              )}
            </div>

            <div className="fwd-section">
              <label className="fwd-label" htmlFor={noteId}>{t('msgForwardNoteLabel')}</label>
              <textarea
                id={noteId}
                className="fwd-note"
                rows={2}
                value={note}
                onChange={(e) => setNote(e.target.value)}
                placeholder={t('msgForwardNotePh')}
                disabled={submitting}
              />
            </div>

            {error ? (
              <div className="fwd-err" role="alert">{error}</div>
            ) : null}
          </div>

          <div className="dlg-f">
            <button type="button" className="btn" disabled={submitting} onClick={onClose}>
              {t('cancel')}
            </button>
            <button type="submit" className="btn p" disabled={!canSubmit}>
              {submitting ? t('msgForwardSending') : t('msgForwardConfirm')}
            </button>
          </div>
      </form>
    </div>
  );
};
