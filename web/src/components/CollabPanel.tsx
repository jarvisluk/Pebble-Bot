import '../styles/features/chat-collab.css';
import React, { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react'; import type { BotStatus, ChatMessage, MessageMedia, ResolvedLang } from '../types'; import { fetchCollabMessages } from '../lib/apiExtra'; import { getSelectionTextInContainer, shouldToggleBubbleOnBodyClick } from '../lib/chatBubbleCollapse'; import { translate } from '../lib/i18n'; import { buildChatImageGallery, deriveImageFileName, findGalleryIndexByMedia, findGalleryIndexByUrl, galleryItemFromMedia, type ImageGalleryItem } from '../lib/imageGallery'; import { renderMarkdownHtml } from '../lib/markdown'; import { shallowPropsEqual } from '../lib/reactMemo'; import { botColor, botThemeVars, formatClockTime, formatDurationMs, formatStamp, parseIsoMs } from '../lib/theme'; import { BotAvatar } from './BotAvatar'; import { MessageAttachments } from './ChatView'; const ImageLightbox = lazy(() => import('./chat/ImageLightbox').then((m) => ({ default: m.ImageLightbox }))); const TextAttachmentPreviewModal = lazy(() => import('./chat/TextAttachmentPreviewModal').then((m) => ({ default: m.TextAttachmentPreviewModal }))); interface CollabPanelProps { open: boolean; bot: BotStatus | undefined; peerId: string | null; bots: BotStatus[]; liveMessages: ChatMessage[]; lang: ResolvedLang; onClose: () => void; onOpenFileInStage?: (file: MessageMedia) => void; } function cleanCollabDisplayText(raw: string): string { const trimmed = raw.trim(); if (!trimmed.startsWith('[')) return trimmed; const nl = trimmed.indexOf('\n'); if (nl < 0) return trimmed; const header = trimmed.slice(0, nl); if ((header.startsWith('[Message from bot:') || header.startsWith('[Async reply from bot:')) && header.endsWith(']')) { const rest = trimmed.slice(nl + 1).trim(); if (rest) return rest; } return trimmed; } function isLongCollabBody(text: string): boolean { if (text.length > 260) return true; let lines = 0; for (let i = 0; i < text.length; i += 1) { if (text.charCodeAt(i) === 10) { lines += 1; if (lines >= 6) return true; } } return false; }
const CollabPanelInner: React.FC<CollabPanelProps> = ({ open, bot, peerId, bots, liveMessages, lang, onClose, onOpenFileInStage }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const [history, setHistory] = useState<ChatMessage[]>([]); const [loading, setLoading] = useState(false); const [lightboxState, setLightboxState] = useState<{ items: ImageGalleryItem[]; index: number } | null>(null); const [previewText, setPreviewText] = useState<MessageMedia | null>(null); const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({}); const [copiedId, setCopiedId] = useState<string | null>(null); const bodyRef = useRef<HTMLDivElement>(null); const lastPeerIdRef = useRef<string | null>(null); if (peerId) lastPeerIdRef.current = peerId; const displayPeerId = peerId ?? lastPeerIdRef.current; const botId = bot?.id || ''; const peerBot = useMemo(() => bots.find((b) => b.id === displayPeerId), [bots, displayPeerId]); const botLabel = bot?.name || botId; const peerLabel = peerBot?.name || displayPeerId || ''; useEffect(() => { if (!open || !botId || !peerId) { return; } let cancelled = false; setLoading(true); fetchCollabMessages<ChatMessage>(botId, peerId, 200) .then((list) => { if (!cancelled) { setHistory(list); } }) .catch(() => { if (!cancelled) { setHistory([]); } }) .finally(() => { if (!cancelled) { setLoading(false); } }); return () => { cancelled = true; }; }, [open, botId, peerId]); useEffect(() => { if (!open) { setLightboxState(null); setPreviewText(null); setExpandedIds({}); setCopiedId(null); } }, [open]);
  const items = useMemo(() => { if (!displayPeerId) return []; const peerTag = `bot:${displayPeerId}`; const map = new Map<string, ChatMessage>(); for (const m of history) { map.set(m.id, m); } for (const m of liveMessages) { if ((m.role === 'bot_out' || m.role === 'bot_in') && (m.from === peerTag || m.to === peerTag)) { map.set(m.id, m); } } return Array.from(map.values()).sort((a, b) => { const ta = parseIsoMs(a.createdAt) || 0; const tb = parseIsoMs(b.createdAt) || 0; return ta - tb; }); }, [history, liveMessages, displayPeerId]);
  const preparedItems = useMemo(() => {
    const copyLabel = translate(lang, 'copy');
    const mdLabels = { details: translate(lang, 'mdDetails'), image: translate(lang, 'mdImage') };
    let lastTs = 0;
    return items.map((m) => {
      const ts = parseIsoMs(m.createdAt) || 0;
      let stampLabel = '';
      if (!lastTs || ts - lastTs > 300000) {
        stampLabel = formatStamp(m.createdAt, lang);
      }
      lastTs = ts;
      const out = m.role === 'bot_out';
      const senderId = out ? botId : displayPeerId || '';
      const senderName = out ? botLabel : peerLabel;
      const targetName = out ? peerLabel : botLabel;
      const senderColor = senderId ? botColor(senderId, bots) : undefined;
      const displayText = m.text ? cleanCollabDisplayText(m.text) : '';
      const collapsible = isLongCollabBody(displayText);
      const meta = [formatClockTime(m.createdAt), m.durationMs ? formatDurationMs(m.durationMs) : '', m.costUsd ? `$${Number(m.costUsd).toFixed(4)}` : ''].filter(Boolean).join(' · ');
      const renderedHtml = displayText ? renderMarkdownHtml(displayText, copyLabel, mdLabels) : '';
      return { m, stampLabel, out, senderId, senderName, targetName, senderColor, displayText, collapsible, meta, renderedHtml };
    });
  }, [items, bots, botId, botLabel, displayPeerId, peerLabel, lang]);
  useEffect(() => { if (open && items.length > 2 && bodyRef.current) { bodyRef.current.scrollTop = bodyRef.current.scrollHeight; } }, [open, items.length]); const botAccentStyle = useMemo<React.CSSProperties | undefined>(() => { if (!bot) return undefined; return botThemeVars(botColor(bot.id, bots)); }, [bot, bots]); const handleCopy = (id: string, text: string) => { if (!text) return; void navigator.clipboard?.writeText(text).then(() => { setCopiedId(id); window.setTimeout(() => { setCopiedId((cur) => (cur === id ? null : cur)); }, 1400); }); };
  const itemsRef = useRef(items);
  itemsRef.current = items;
  const buildCurrentGallery = useCallback(
    () => buildChatImageGallery(itemsRef.current, { allowForward: false, fallbackName: translate(lang, 'imageAltFallback') }),
    [lang],
  );
  const handlePreviewImage = useCallback((img: MessageMedia) => {
    const gallery = buildCurrentGallery();
    const idx = findGalleryIndexByMedia(gallery, img);
    if (idx >= 0) {
      setLightboxState({ items: gallery, index: idx });
      return;
    }
    setLightboxState({ items: [galleryItemFromMedia(img, { fallbackName: translate(lang, 'imageAltFallback') })], index: 0 });
  }, [buildCurrentGallery, lang]);
  const handleCollabBodyClick = useCallback((e: React.MouseEvent<HTMLDivElement>) => {
    const imgEl = (e.target as HTMLElement | null)?.closest<HTMLImageElement>('img.md-img');
    if (!imgEl) return;
    const src = imgEl.getAttribute('src') || imgEl.src || '';
    if (!src) return;
    e.preventDefault();
    e.stopPropagation();
    const gallery = buildCurrentGallery();
    const idx = findGalleryIndexByUrl(gallery, src);
    if (idx >= 0) {
      setLightboxState({ items: gallery, index: idx });
      return;
    }
    const alt = imgEl.getAttribute('alt') || '';
    setLightboxState({
      items: [{
        id: `md:collab:${src}`,
        sourceKind: 'markdown_inline',
        url: src,
        fileName: deriveImageFileName(src, undefined, alt || translate(lang, 'imageAltFallback')),
        alt: alt || undefined,
        canForward: false,
      }],
      index: 0,
    });
  }, [buildCurrentGallery, lang]);
  const handleToggleCollabBody = (id: string, e: React.MouseEvent<HTMLDivElement>) => {
    const selectionText = typeof window !== 'undefined' ? getSelectionTextInContainer(window.getSelection(), e.currentTarget) : '';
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
    <>
      <aside id="collabPanel" className={`panel collab-panel${open ? ' open' : ''}`} aria-hidden={!open} data-bot-scope={botAccentStyle ? '' : undefined} style={botAccentStyle}>
        <div className="panel-hd"><div className="collab-hd-title">{displayPeerId ? <BotAvatar id={displayPeerId} bots={bots} /> : null}<h2>{displayPeerId ? `${botLabel} ↔ ${peerLabel}` : ''}</h2>{items.length > 0 ? (<span className="collab-hd-count">{t('collabCount', { count: items.length })}</span>) : null}</div><button type="button" className="ghost" aria-label={t('close')} onClick={onClose}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round"><path d="M6 6l12 12M18 6 6 18" /></svg></button></div>

        <div ref={bodyRef} className="panel-b collab-body" onClick={handleCollabBodyClick}>
          {loading && items.length === 0 ? (<div className="collab-empty">{t('loading')}</div>) : items.length === 0 ? (<div className="collab-empty">{t('collabEmpty')}</div>) : (
            <div className="collab-list">
              {preparedItems.map(({ m, stampLabel, out, senderId, senderName, targetName, senderColor, displayText, collapsible, meta, renderedHtml }) => {
                const expanded = Boolean(expandedIds[m.id]); const clamped = collapsible && !expanded;
                return (
                  <React.Fragment key={m.id}>
                    {stampLabel ? <div className="collab-stamp">{stampLabel}</div> : null}
                    <article className={`collab-entry${out ? ' is-out' : ' is-in'}`} data-bot-scope={senderColor ? '' : undefined} style={senderColor ? botThemeVars(senderColor) : undefined}>
                      <header className="collab-entry-hd"><div className="collab-entry-who"><BotAvatar id={senderId} bots={bots} /><span className="collab-entry-sender">{senderName}</span><span className="collab-entry-target">→ {targetName}</span></div><div className="collab-entry-meta">{meta ? <span className="collab-entry-time">{meta}</span> : null} {displayText ? (<button type="button" className={`collab-copy-btn${copiedId === m.id ? ' ok' : ''}`} aria-label={t(copiedId === m.id ? 'copied' : 'copy')} title={t(copiedId === m.id ? 'copied' : 'copy')} onClick={() => handleCopy(m.id, displayText)}>{copiedId === m.id ? (<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round"><path d="M5 13l4 4L19 7" /></svg>) : (<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round"><rect x="9" y="9" width="11" height="11" rx="2" /><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" /></svg>)}</button>) : null}</div></header>
                      <div className="collab-entry-row"><span className="collab-entry-rail" aria-hidden="true" /><div className="collab-entry-card">{displayText ? (<div className={`collab-entry-body md${clamped ? ' is-clamped' : ''}`} onClick={collapsible ? (e) => handleToggleCollabBody(m.id, e) : undefined} dangerouslySetInnerHTML={{ __html: renderedHtml }} />) : null}<MessageAttachments media={m.media} lang={lang} onPreviewImage={handlePreviewImage} onPreviewTextAttachment={setPreviewText} onOpenFileInStage={onOpenFileInStage} />{collapsible ? (<button type="button" className="collab-toggle-btn" onClick={() => setExpandedIds((prev) => ({ ...prev, [m.id]: !prev[m.id] })) }><span>{t(expanded ? 'collabShowLess' : 'collabShowMore')}</span><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">{expanded ? <path d="M18 15l-6-6-6 6" /> : <path d="M6 9l6 6 6-6" />}</svg></button>) : null}</div></div>
                    </article>
                  </React.Fragment>
                );
              })}
            </div>
          )}
        </div>
      </aside>

      {previewText && (<Suspense fallback={null}><TextAttachmentPreviewModal target={{ kind: 'media', media: previewText }} lang={lang} onClose={() => setPreviewText(null)} /></Suspense>)}
      {lightboxState && (<Suspense fallback={null}><ImageLightbox items={lightboxState.items} initialIndex={lightboxState.index} lang={lang} onClose={() => setLightboxState(null)} /></Suspense>)}
    </>
  );
};
export const CollabPanel = React.memo(CollabPanelInner, (prev, next) => { if (!prev.open && !next.open) return true; if (prev.open !== next.open) return false; return shallowPropsEqual(prev, next); });
