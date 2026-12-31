import '../../styles/features/chat-collab.css';
import React, { useMemo, useState, useSyncExternalStore } from 'react';
import type { BotStatus, ChatMessage, MessageMedia, ResolvedLang, StageRef } from '../../types';
import { getSelectionTextInContainer, shouldToggleBubbleOnBodyClick } from '../../lib/chatBubbleCollapse';
import { stripCollabWrapper } from '../../lib/chatTimeline';
import { translate } from '../../lib/i18n';
import { renderMarkdownHtml } from '../../lib/markdown';
import { getSyntaxHighlighterVersion, subscribeSyntaxHighlighter } from '../../lib/syntaxHighlightLoader';
import { botColor, botThemeVars, formatClockTime, formatDurationMs } from '../../lib/theme';
import { BotAvatar } from '../BotAvatar';
import { MessageAttachments } from './MessageAttachments';

const NOOP_HL_SUBSCRIBE = () => () => {};
const ZERO_HL_VERSION = () => 0;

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

export interface CollabInlineBodyProps {
  activeBotId: string;
  activeBotName: string;
  peerId: string;
  peerName: string;
  bots: BotStatus[];
  items: ChatMessage[];
  canUseTerminal: boolean;
  lang: ResolvedLang;
  onPreviewImage: (media: MessageMedia) => void;
  onPreviewTextAttachment?: (media: MessageMedia) => void;
  onOpenStageRef?: (ref: StageRef) => void;
}

const CollabInlineBodyInner: React.FC<CollabInlineBodyProps> = ({
  activeBotId,
  activeBotName,
  peerId,
  peerName,
  bots,
  items,
  canUseTerminal,
  lang,
  onPreviewImage,
  onPreviewTextAttachment,
  onOpenStageRef,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [copiedId, setCopiedId] = useState<string | null>(null);

  const hasFencedCode = useMemo(
    () => items.some((m) => Boolean(m.text && (m.text.includes('```') || m.text.includes('~~~')))),
    [items],
  );
  const hlVer = useSyncExternalStore(
    hasFencedCode ? subscribeSyntaxHighlighter : NOOP_HL_SUBSCRIBE,
    hasFencedCode ? getSyntaxHighlighterVersion : ZERO_HL_VERSION,
    hasFencedCode ? getSyntaxHighlighterVersion : ZERO_HL_VERSION,
  );

  const preparedItems = useMemo(() => {
    void hlVer;
    const copyLabel = translate(lang, 'copy');
    const mdLabels = {
      details: translate(lang, 'mdDetails'),
      image: translate(lang, 'mdImage'),
      run: canUseTerminal ? translate(lang, 'terminalRun') : undefined,
    };
    return items.map((m) => {
      const out = m.role === 'bot_out';
      const senderId = out ? activeBotId : peerId;
      const senderName = out ? activeBotName : peerName;
      const targetName = out ? peerName : activeBotName;
      const senderColor = senderId ? botColor(senderId, bots) : undefined;
      const stripped = m.text ? stripCollabWrapper(m.text) : '';
      const displayText = stripped || (m.text ? m.text.trim() : '');
      const collapsible = isLongCollabBody(displayText);
      const meta = [
        formatClockTime(m.createdAt),
        m.durationMs ? formatDurationMs(m.durationMs) : '',
        m.costUsd ? `$${Number(m.costUsd).toFixed(4)}` : '',
      ]
        .filter(Boolean)
        .join(' · ');
      const renderedHtml = displayText ? renderMarkdownHtml(displayText, copyLabel, mdLabels) : '';
      return {
        m,
        out,
        senderId,
        senderName,
        targetName,
        senderColor,
        displayText,
        collapsible,
        meta,
        renderedHtml,
      };
    });
  }, [items, activeBotId, activeBotName, peerId, peerName, bots, canUseTerminal, lang, hlVer]);

  const handleCopy = (id: string, text: string) => {
    if (!text) return;
    void navigator.clipboard?.writeText(text).then(() => {
      setCopiedId(id);
      window.setTimeout(() => {
        setCopiedId((cur) => (cur === id ? null : cur));
      }, 1400);
    });
  };

  const handleToggleBody = (id: string, e: React.MouseEvent<HTMLDivElement>) => {
    const selectionText =
      typeof window !== 'undefined'
        ? getSelectionTextInContainer(window.getSelection(), e.currentTarget)
        : '';
    if (
      !shouldToggleBubbleOnBodyClick({
        target: e.target as (EventTarget & { closest?: (s: string) => Element | null; parentElement?: Element | null }) | null,
        defaultPrevented: e.defaultPrevented,
        selectionText,
        hasModifierKey: e.metaKey || e.ctrlKey || e.altKey || e.shiftKey,
      })
    ) {
      return;
    }
    setExpandedIds((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  return (
    <div className="collab-inline-body">
      {preparedItems.map(({ m, out, senderId, senderName, targetName, senderColor, displayText, collapsible, meta, renderedHtml }) => {
        const expanded = Boolean(expandedIds[m.id]);
        const clamped = collapsible && !expanded;
        return (
          <article
            key={m.id}
            className={`collab-entry${out ? ' is-out' : ' is-in'}`}
            data-mid={m.id}
            data-msg-role={m.role}
            data-bot-scope={senderColor ? '' : undefined}
            style={senderColor ? botThemeVars(senderColor) : undefined}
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
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                        <path d="M5 13l4 4L19 7" />
                      </svg>
                    ) : (
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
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
                    onClick={collapsible ? (e) => handleToggleBody(m.id, e) : undefined}
                    dangerouslySetInnerHTML={{ __html: renderedHtml }}
                  />
                ) : null}
                <MessageAttachments
                  media={m.media}
                  lang={lang}
                  onPreviewImage={onPreviewImage}
                  onPreviewTextAttachment={onPreviewTextAttachment}
                  onOpenFileInStage={
                    onOpenStageRef
                      ? (f) => onOpenStageRef({ id: `media:${f.id}`, kind: 'file', title: f.name || f.id, path: f.name || f.id, url: f.url })
                      : undefined
                  }
                />
                {collapsible ? (
                  <button
                    type="button"
                    className="collab-toggle-btn"
                    onClick={() => setExpandedIds((prev) => ({ ...prev, [m.id]: !prev[m.id] }))}
                  >
                    <span>{t(expanded ? 'collabShowLess' : 'collabShowMore')}</span>
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      {expanded ? <path d="M18 15l-6-6-6 6" /> : <path d="M6 9l6 6 6-6" />}
                    </svg>
                  </button>
                ) : null}
              </div>
            </div>
          </article>
        );
      })}
    </div>
  );
};

export const CollabInlineBody = React.memo(CollabInlineBodyInner);
