import React from 'react';
import type { MessageMedia, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import { mediaThumbUrl } from '../../lib/api';
import { isPendingOutboxMediaId } from '../../lib/chatOutbox';
import { isPreviewableImageMedia } from '../../lib/imageGallery';
import { splitUserTextWithImageRefs } from '../../lib/inlineImages';
import { isPreviewableTextAttachment } from '../../lib/pastedTextAttachment';

export function isImageMedia(m: MessageMedia): boolean {
  return isPreviewableImageMedia(m);
}

export function isHtmlAttachment(m: MessageMedia): boolean {
  if (isImageMedia(m)) return false;
  const cleanId = (m.id || '').trim();
  const cleanUrl = (m.url || '').trim();
  if (!cleanId || isPendingOutboxMediaId(cleanId) || !cleanUrl.startsWith('/api/media/')) return false;
  const mimeBase = (m.mimeType || '').split(';')[0].trim().toLowerCase();
  if (mimeBase === 'text/html' || mimeBase === 'application/xhtml+xml') return true;
  const candidates = [m.name || '', cleanUrl.split('?')[0], cleanId];
  return candidates.some((raw) => /\.(html|htm|xhtml)$/i.test(raw.trim()));
}

export function isXlsxAttachment(m: MessageMedia): boolean {
  if (isImageMedia(m)) return false;
  const cleanId = (m.id || '').trim();
  const cleanUrl = (m.url || '').trim();
  if (!cleanId || isPendingOutboxMediaId(cleanId) || !cleanUrl.startsWith('/api/media/')) return false;
  const mimeBase = (m.mimeType || '').split(';')[0].trim().toLowerCase();
  if (
    mimeBase === 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet' ||
    mimeBase === 'application/vnd.ms-excel.sheet.macroenabled.12'
  ) {
    return true;
  }
  const candidates = [m.name || '', cleanUrl.split('?')[0], cleanId];
  return candidates.some((raw) => /\.xlsx$/i.test(raw.trim()));
}

export function formatFileSize(bytes?: number): string {
  if (!bytes || bytes <= 0) return '';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export const UserImageThumbs: React.FC<{
  media?: MessageMedia[];
  lang: ResolvedLang;
  align?: 'start' | 'end';
  onPreviewImage: (img: MessageMedia) => void;
}> = ({ media, lang, align = 'end', onPreviewImage }) => {
  const images = (media || []).filter(isImageMedia);
  if (images.length === 0) return null;
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  return (
    <div className={`user-img-thumbs ${align}`}>
      {images.map((img, idx) => {
        const refLabel = t('inlineImageRef', { n: idx + 1 });
        const src = img.url ? mediaThumbUrl(img.url, 320) : '';
        return (
          <button
            key={idx}
            type="button"
            className="user-img-thumb"
            title={img.name ? `${refLabel} · ${img.name}` : refLabel}
            aria-label={refLabel}
            disabled={!src}
            onClick={() => {
              if (src) onPreviewImage(img);
            }}
          >
            {src ? (
              <img src={src} alt={img.alt || img.name || refLabel} loading="lazy" />
            ) : (
              <span className="user-img-placeholder" aria-hidden="true" />
            )}
            <span className="user-img-badge">#{idx + 1}</span>
          </button>
        );
      })}
    </div>
  );
};

export const UserMessageText: React.FC<{
  text: string;
  media?: MessageMedia[];
  lang: ResolvedLang;
  onPreviewImage: (img: MessageMedia) => void;
}> = ({ text, media, lang, onPreviewImage }) => {
  const images = (media || []).filter(isImageMedia);
  const segments = splitUserTextWithImageRefs(text, images);
  if (segments.length === 0) return null;
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  return (
    <div className="inline-img-text">
      {segments.map((seg, i) => {
        if (seg.kind === 'text') {
          return <React.Fragment key={`t-${i}`}>{seg.value}</React.Fragment>;
        }
        const label = t('inlineImageRef', { n: seg.index });
        return (
          <button
            key={`img-${seg.index}-${i}`}
            type="button"
            className="inline-img-link"
            title={seg.media.name || label}
            onClick={() => {
              if (seg.media.url) onPreviewImage(seg.media);
            }}
          >
            {label}
          </button>
        );
      })}
    </div>
  );
};

export const MessageAttachments: React.FC<{
  media?: MessageMedia[];
  hideImages?: boolean;
  standalone?: boolean;
  align?: 'start' | 'end';
  lang: ResolvedLang;
  pinnedPaths?: ReadonlySet<string>;
  onPreviewImage: (img: MessageMedia) => void;
  onPreviewTextAttachment?: (file: MessageMedia) => void;
  onOpenFileInStage?: (file: MessageMedia) => void;
  onTogglePinAttachment?: (file: MessageMedia, isPinned: boolean) => void;
}> = ({
  media,
  hideImages = false,
  standalone = false,
  align = 'start',
  lang,
  pinnedPaths,
  onPreviewImage,
  onPreviewTextAttachment,
  onOpenFileInStage,
  onTogglePinAttachment,
}) => {
  if (!media || media.length === 0) return null;
  const t = (k: string) => translate(lang, k);
  const images = hideImages ? [] : media.filter(isImageMedia);
  const files = media.filter((m) => !isImageMedia(m));
  if (images.length === 0 && files.length === 0) return null;
  const thumbSize = standalone && images.length === 1 ? 640 : 480;

  return (
    <>
      {images.length > 0 && (
        <div
          className={`msg-media${images.length === 1 ? ' single' : ''}${standalone ? ` is-standalone is-${align}` : ''}`}
        >
          {images.map((img) => (
            <button key={img.id} type="button" className="msg-img-btn" onClick={() => onPreviewImage(img)}>
              <img
                className="msg-img"
                src={mediaThumbUrl(img.url, thumbSize)}
                alt={img.alt || img.name || t('imageAltFallback')}
                loading="lazy"
              />
            </button>
          ))}
        </div>
      )}
      {files.length > 0 && (
        <div className="msg-files">
          {files.map((f, idx) => {
            const name = f.name || f.id || t('fileAltFallback');
            const sizeStr = formatFileSize(f.size);
            const pending = !f.url || isPendingOutboxMediaId(f.id);
            const previewableText = isPreviewableTextAttachment(f);
            const isXlsx = isXlsxAttachment(f);
            const isHtml = isHtmlAttachment(f);
            const wsPath = (f.workspacePath || '').trim();
            const isPinned = Boolean(
              pinnedPaths &&
                ((wsPath && pinnedPaths.has(wsPath)) ||
                  (name && pinnedPaths.has(`artifacts/${name}`)))
            );

            let cardEl: React.ReactNode;
            if (pending) {
              if (onPreviewTextAttachment && previewableText && f.localBlobKey) {
                cardEl = (
                  <button
                    type="button"
                    className="msg-file-card is-pending-previewable"
                    title={t('attachmentPreview')}
                    onClick={() => onPreviewTextAttachment(f)}
                  >
                    <svg className="msg-file-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
                      <path d="M14 3v5h5" />
                    </svg>
                    <span className="msg-file-meta">
                      <span className="msg-file-name">{name}</span>
                      {sizeStr ? <span className="msg-file-size">{sizeStr}</span> : null}
                    </span>
                    <svg className="msg-file-dl" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6Z" />
                      <circle cx="12" cy="12" r="2.5" />
                    </svg>
                  </button>
                );
              } else {
                cardEl = (
                  <div className="msg-file-card is-pending" aria-disabled="true">
                    <svg className="msg-file-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
                      <path d="M14 3v5h5" />
                    </svg>
                    <span className="msg-file-meta">
                      <span className="msg-file-name">{name}</span>
                      {sizeStr ? <span className="msg-file-size">{sizeStr}</span> : null}
                    </span>
                  </div>
                );
              }
            } else if (onOpenFileInStage && (isHtml || isXlsx)) {
              cardEl = (
                <button
                  type="button"
                  className="msg-file-card"
                  title={t('stageOpenAction')}
                  onClick={() => onOpenFileInStage(f)}
                >
                  {isXlsx ? (
                    <svg className="msg-file-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <rect x="3" y="3" width="18" height="18" rx="2" />
                      <path d="M3 9h18M3 15h18M9 3v18" />
                    </svg>
                  ) : (
                    <svg className="msg-file-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <polyline points="16 18 22 12 16 6" />
                      <polyline points="8 6 2 12 8 18" />
                    </svg>
                  )}
                  <span className="msg-file-meta">
                    <span className="msg-file-name">{name}</span>
                    {sizeStr ? <span className="msg-file-size">{sizeStr}</span> : null}
                  </span>
                  <svg className="msg-file-dl" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M7 17 17 7M8 7h9v9" />
                  </svg>
                </button>
              );
            } else if (onPreviewTextAttachment && previewableText) {
              cardEl = (
                <button
                  type="button"
                  className="msg-file-card"
                  title={t('attachmentPreview')}
                  onClick={() => onPreviewTextAttachment(f)}
                >
                  <svg className="msg-file-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
                    <path d="M14 3v5h5" />
                  </svg>
                  <span className="msg-file-meta">
                    <span className="msg-file-name">{name}</span>
                    {sizeStr ? <span className="msg-file-size">{sizeStr}</span> : null}
                  </span>
                  <svg className="msg-file-dl" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6Z" />
                    <circle cx="12" cy="12" r="2.5" />
                  </svg>
                </button>
              );
            } else if (isPreviewableImageMedia(f) && f.url) {
              cardEl = (
                <button
                  type="button"
                  className="msg-file-card"
                  title={t('imgPreviewTitle')}
                  onClick={() => onPreviewImage(f)}
                >
                  <svg className="msg-file-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <rect x="3" y="3" width="18" height="18" rx="2" />
                    <circle cx="8.5" cy="8.5" r="1.5" />
                    <path d="m21 15-5-5L5 21" />
                  </svg>
                  <span className="msg-file-meta">
                    <span className="msg-file-name">{name}</span>
                    {sizeStr ? <span className="msg-file-size">{sizeStr}</span> : null}
                  </span>
                  <svg className="msg-file-dl" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6Z" />
                    <circle cx="12" cy="12" r="2.5" />
                  </svg>
                </button>
              );
            } else {
              const href = `${f.url}?download=1&name=${encodeURIComponent(name)}`;
              cardEl = (
                <a className="msg-file-card" href={href} download={name} title={t('downloadFile')}>
                  <svg className="msg-file-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
                    <path d="M14 3v5h5" />
                  </svg>
                  <span className="msg-file-meta">
                    <span className="msg-file-name">{name}</span>
                    {sizeStr ? <span className="msg-file-size">{sizeStr}</span> : null}
                  </span>
                  <svg className="msg-file-dl" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M12 4v12m0 0-4-4m4 4 4-4M4 20h16" />
                  </svg>
                </a>
              );
            }

            if (!pending && onTogglePinAttachment && f.id) {
              return (
                <div key={f.id || `f-${idx}`} className="msg-file-row">
                  {cardEl}
                  <button
                    type="button"
                    className={`msg-file-pin${isPinned ? ' active' : ''}`}
                    aria-label={isPinned ? t('unpinArtifact') : t('pinToWorkspace')}
                    title={isPinned ? t('unpinArtifact') : t('pinToWorkspace')}
                    onClick={() => onTogglePinAttachment(f, isPinned)}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M12 17v5" />
                      <path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z" />
                    </svg>
                  </button>
                </div>
              );
            }
            return <React.Fragment key={f.id || `f-${idx}`}>{cardEl}</React.Fragment>;
          })}
        </div>
      )}
    </>
  );
};
