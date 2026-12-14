import React, { useEffect, useMemo, useRef, useState } from 'react';
import type { BotStatus, ChatMessage, MessageMedia, ResolvedLang } from '../types';
import { fetchCollabMessages } from '../lib/api';
import { translate } from '../lib/i18n';
import { renderMarkdownHtml } from '../lib/markdown';
import { shallowPropsEqual } from '../lib/reactMemo';
import { botColor, contrastText, formatClockTime, formatDurationMs, formatStamp } from '../lib/theme';
import { BotAvatar } from './BotAvatar';
import { MessageAttachments } from './ChatView';

interface CollabPanelProps {
  open: boolean;
  bot: BotStatus | undefined;
  peerId: string | null;
  bots: BotStatus[];
  liveMessages: ChatMessage[];
  lang: ResolvedLang;
  onClose: () => void;
}

function cleanCollabDisplayText(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed.startsWith('[')) return trimmed;
  const nl = trimmed.indexOf('\n');
  if (nl < 0) return trimmed;
  const header = trimmed.slice(0, nl);
  if ((header.startsWith('[Message from bot:') || header.startsWith('[Async reply from bot:')) && header.endsWith(']')) {
    const rest = trimmed.slice(nl + 1).trim();
    if (rest) return rest;
  }
  return trimmed;
}

function isLongCollabBody(text: string): boolean {
  if (text.length > 260) return true;
  let lines = 0;
  for (let i = 0; i < text.length; i += 1) {
    if (text.charCodeAt(i) === 10) {
      lines += 1;
      if (lines >= 6) return true;
    }
  }
  return false;
}

const CollabPanelInner: React.FC<CollabPanelProps> = ({
  open,
  bot,
  peerId,
  bots,
  liveMessages,
  lang,
  onClose,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [history, setHistory] = useState<ChatMessage[]>([]);
  const [loading, setLoading] = useState(false);
  const [previewImg, setPreviewImg] = useState<MessageMedia | null>(null);
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const lastPeerIdRef = useRef<string | null>(null);
  if (peerId) lastPeerIdRef.current = peerId;
  const displayPeerId = peerId ?? lastPeerIdRef.current;

  const botId = bot?.id || '';
  const peerBot = useMemo(() => bots.find((b) => b.id === displayPeerId), [bots, displayPeerId]);
  const botLabel = bot?.name || botId;
  const peerLabel = peerBot?.name || displayPeerId || '';

  useEffect(() => {
    if (!open || !botId || !peerId) {
      return;
    }
    let cancelled = false;
    setLoading(true);
    fetchCollabMessages<ChatMessage>(botId, peerId, 200)
      .then((list) => {
        if (!cancelled) {
          setHistory(list);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setHistory([]);
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [open, botId, peerId]);

  useEffect(() => {
    if (!open) {
      setPreviewImg(null);
      setExpandedIds({});
      setCopiedId(null);
    }
  }, [open]);

  useEffect(() => {
    if (!previewImg) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setPreviewImg(null);
      }
    };
    document.addEventListener('keydown', onEsc, true);
    return () => document.removeEventListener('keydown', onEsc, true);
  }, [previewImg]);

  const items = useMemo(() => {
    if (!displayPeerId) return [];
    const peerTag = `bot:${displayPeerId}`;
    const map = new Map<string, ChatMessage>();
    for (const m of history) {
      map.set(m.id, m);
    }
    for (const m of liveMessages) {
      if ((m.role === 'bot_out' || m.role === 'bot_in') && (m.from === peerTag || m.to === peerTag)) {
        map.set(m.id, m);
      }
    }
    return Array.from(map.values()).sort((a, b) => {
      const ta = Date.parse(a.createdAt) || 0;
      const tb = Date.parse(b.createdAt) || 0;
      return ta - tb;
    });
  }, [history, liveMessages, displayPeerId]);

  useEffect(() => {
    if (open && items.length > 2 && bodyRef.current) {
      bodyRef.current.scrollTop = bodyRef.current.scrollHeight;
    }
  }, [open, items.length]);

  const botAccentStyle: React.CSSProperties | undefined = bot
    ? ({
        '--bot-accent': botColor(bot.id, bots),
        '--bot-accent-text': contrastText(botColor(bot.id, bots)),
      } as React.CSSProperties)
    : undefined;

  const handleCopy = (id: string, text: string) => {
    if (!text) return;
    void navigator.clipboard?.writeText(text).then(() => {
      setCopiedId(id);
      window.setTimeout(() => {
        setCopiedId((cur) => (cur === id ? null : cur));
      }, 1400);
    });
  };

  let lastTs = 0;

  return (
    <>
      <aside
        id="collabPanel"
        className={`panel collab-panel${open ? ' open' : ''}`}
        aria-hidden={!open}
        style={botAccentStyle}
      >
        <div className="panel-hd">
          <div className="collab-hd-title">
            {displayPeerId ? <BotAvatar id={displayPeerId} bots={bots} /> : null}
            <h2>{displayPeerId ? `${botLabel} ↔ ${peerLabel}` : ''}</h2>
            {items.length > 0 ? (
              <span className="collab-hd-count">{t('collabCount', { count: items.length })}</span>
            ) : null}
          </div>
          <button
            type="button"
            className="ghost"
            aria-label={t('close')}
            onClick={onClose}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round">
              <path d="M6 6l12 12M18 6 6 18" />
            </svg>
          </button>
        </div>

        <div ref={bodyRef} className="panel-b collab-body">
          {loading && items.length === 0 ? (
            <div className="collab-empty">{t('loading')}</div>
          ) : items.length === 0 ? (
            <div className="collab-empty">{t('collabEmpty')}</div>
          ) : (
            <div className="collab-list">
              {items.map((m) => {
                const ts = Date.parse(m.createdAt) || 0;
                let stampEl: React.ReactNode = null;
                if (!lastTs || ts - lastTs > 300000) {
                  const lbl = formatStamp(m.createdAt, lang);
                  if (lbl) stampEl = <div className="collab-stamp">{lbl}</div>;
                }
                lastTs = ts;

                const out = m.role === 'bot_out';
                const senderId = out ? botId : displayPeerId || '';
                const senderName = out ? botLabel : peerLabel;
                const targetName = out ? peerLabel : botLabel;
                const senderColor = senderId ? botColor(senderId, bots) : undefined;
                const displayText = m.text ? cleanCollabDisplayText(m.text) : '';
                const collapsible = isLongCollabBody(displayText);
                const expanded = Boolean(expandedIds[m.id]);
                const clamped = collapsible && !expanded;
                const meta = [
                  formatClockTime(m.createdAt),
                  m.durationMs ? formatDurationMs(m.durationMs) : '',
                  m.costUsd ? `$${Number(m.costUsd).toFixed(4)}` : '',
                ]
                  .filter(Boolean)
                  .join(' · ');

                return (
                  <React.Fragment key={m.id}>
                    {stampEl}
                    <article
                      className={`collab-entry${out ? ' is-out' : ' is-in'}`}
                      style={senderColor ? ({ '--bot-accent': senderColor } as React.CSSProperties) : undefined}
                    >
                      <header className="collab-entry-hd">
                        <div className="collab-entry-who">
                          <BotAvatar id={senderId} bots={bots} />
                          <span className="collab-entry-sender">{senderName}</span>
                          <span className="collab-entry-target">→ {targetName}</span>
                        </div>
                        <div className="collab-entry-meta">
                          {meta ? <span className="collab-entry-time">{meta}</span> : null}
                          {displayText ? (
                            <button
                              type="button"
                              className={`collab-copy-btn${copiedId === m.id ? ' ok' : ''}`}
                              aria-label={t(copiedId === m.id ? 'copied' : 'copy')}
                              title={t(copiedId === m.id ? 'copied' : 'copy')}
                              onClick={() => handleCopy(m.id, displayText)}
                            >
                              {copiedId === m.id ? (
                                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
                                  <path d="M5 13l4 4L19 7" />
                                </svg>
                              ) : (
                                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                                  <rect x="9" y="9" width="11" height="11" rx="2" />
                                  <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
                                </svg>
                              )}
                            </button>
                          ) : null}
                        </div>
                      </header>
                      <div className="collab-entry-row">
                        <span className="collab-entry-rail" aria-hidden="true" />
                        <div className="collab-entry-card">
                          {displayText ? (
                            <div
                              className={`collab-entry-body md${clamped ? ' is-clamped' : ''}`}
                              dangerouslySetInnerHTML={{
                                __html: renderMarkdownHtml(displayText, t('copy'), {
                                  details: t('mdDetails'),
                                  image: t('mdImage'),
                                }),
                              }}
                            />
                          ) : null}
                          <MessageAttachments media={m.media} lang={lang} onPreviewImage={setPreviewImg} />
                          {collapsible ? (
                            <button
                              type="button"
                              className="collab-toggle-btn"
                              onClick={() =>
                                setExpandedIds((prev) => ({
                                  ...prev,
                                  [m.id]: !prev[m.id],
                                }))
                              }
                            >
                              <span>{t(expanded ? 'collabShowLess' : 'collabShowMore')}</span>
                              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                                {expanded ? <path d="M18 15l-6-6-6 6" /> : <path d="M6 9l6 6 6-6" />}
                              </svg>
                            </button>
                          ) : null}
                        </div>
                      </div>
                    </article>
                  </React.Fragment>
                );
              })}
            </div>
          )}
        </div>
      </aside>

      {previewImg && (
        <div
          className="img-lightbox"
          role="dialog"
          aria-modal="true"
          aria-label={previewImg.alt || previewImg.name || t('imageAltFallback')}
          onClick={() => setPreviewImg(null)}
        >
          <img
            src={previewImg.url}
            alt={previewImg.alt || previewImg.name || t('imageAltFallback')}
            onClick={(e) => e.stopPropagation()}
          />
        </div>
      )}
    </>
  );
};

export const CollabPanel = React.memo(CollabPanelInner, (prev, next) => {
  if (!prev.open && !next.open) return true;
  if (prev.open !== next.open) return false;
  return shallowPropsEqual(prev, next);
});
