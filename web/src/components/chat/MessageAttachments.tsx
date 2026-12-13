import React from 'react';
import type { MessageMedia, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import { mediaThumbUrl } from '../../lib/api';
import { splitUserTextWithImageRefs } from '../../lib/inlineImages';

export function isImageMedia(m: MessageMedia): boolean {
  if (m.kind === 'image') return true;
  if (m.kind === 'file') return false;
  return Boolean(m.mimeType && m.mimeType.startsWith('image/'));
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
        return (
          <button
            key={img.id || `${idx}`}
            type="button"
            className="user-img-thumb"
            title={img.name ? `${refLabel} · ${img.name}` : refLabel}
            aria-label={refLabel}
            onClick={() => onPreviewImage(img)}
          >
            <img
              src={mediaThumbUrl(img.url, 320)}
              alt={img.alt || img.name || refLabel}
              loading="lazy"
            />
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
            onClick={() => onPreviewImage(seg.media)}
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
  lang: ResolvedLang;
  onPreviewImage: (img: MessageMedia) => void;
}> = ({ media, hideImages = false, lang, onPreviewImage }) => {
  if (!media || media.length === 0) return null;
  const t = (k: string) => translate(lang, k);
  const images = hideImages ? [] : media.filter(isImageMedia);
  const files = media.filter((m) => !isImageMedia(m));
  if (images.length === 0 && files.length === 0) return null;

  return (
    <>
      {images.length > 0 && (
        <div className={`msg-media${images.length === 1 ? ' single' : ''}`}>
          {images.map((img) => (
            <button
              key={img.id}
              type="button"
              className="msg-img-btn"
              onClick={() => onPreviewImage(img)}
            >
              <img
                className="msg-img"
                src={mediaThumbUrl(img.url, 480)}
                alt={img.alt || img.name || t('imageAltFallback')}
                loading="lazy"
              />
            </button>
          ))}
        </div>
      )}
      {files.length > 0 && (
        <div className="msg-files">
          {files.map((f) => {
            const name = f.name || f.id || t('fileAltFallback');
            const sizeStr = formatFileSize(f.size);
            const href = `${f.url}?download=1&name=${encodeURIComponent(name)}`;
            return (
              <a
                key={f.id}
                className="msg-file-card"
                href={href}
                download={name}
                title={t('downloadFile')}
              >
                <svg
                  className="msg-file-ico"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.9"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
                  <path d="M14 3v5h5" />
                </svg>
                <span className="msg-file-meta">
                  <span className="msg-file-name">{name}</span>
                  {sizeStr ? <span className="msg-file-size">{sizeStr}</span> : null}
                </span>
                <svg
                  className="msg-file-dl"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <path d="M12 4v12m0 0-4-4m4 4 4-4M4 20h16" />
                </svg>
              </a>
            );
          })}
        </div>
      )}
    </>
  );
};
