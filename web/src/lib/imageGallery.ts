import type { ChatMessage, MessageMedia, PendingAttachment } from '../types';
import { mediaThumbUrl } from './api.ts';
import { isForwardableChatMessage } from './chatOutbox.ts';

export type ImageSourceKind = 'message_media' | 'markdown_inline' | 'composer_staged';

export interface ImageGalleryItem {
  id: string;
  sourceKind: ImageSourceKind;
  url: string;
  thumbUrl?: string;
  fileName: string;
  mimeType?: string;
  alt?: string;
  mediaId?: string;
  messageId?: string;
  canForward: boolean;
  localFile?: File;
}

export interface GalleryOffset {
  x: number;
  y: number;
}

export const IMAGE_FILE_EXTENSIONS = new Set([
  'png',
  'jpg',
  'jpeg',
  'gif',
  'webp',
  'bmp',
  'avif',
  'heic',
  'heif',
  'ico',
  'svg',
]);

export const MIN_ZOOM_SCALE = 1;
export const MAX_ZOOM_SCALE = 5;
export const DOUBLE_TAP_ZOOM_SCALE = 2.5;

function extractFileExt(raw?: string): string {
  if (!raw) return '';
  const stripped = raw.split('?')[0].split('#')[0].trim();
  const slash = Math.max(stripped.lastIndexOf('/'), stripped.lastIndexOf('\\'));
  const base = slash >= 0 ? stripped.slice(slash + 1) : stripped;
  const dot = base.lastIndexOf('.');
  if (dot <= 0 || dot === base.length - 1) return '';
  return base.slice(dot + 1).toLowerCase();
}

export function isPreviewableImageMedia(
  m: Pick<MessageMedia, 'kind' | 'mimeType' | 'name' | 'url' | 'id'> | null | undefined,
): boolean {
  if (!m) return false;
  if (m.kind === 'image') return true;
  const mime = (m.mimeType || '').split(';')[0].trim().toLowerCase();
  if (mime.startsWith('image/')) return true;
  const candidates = [m.name, m.url, m.id];
  for (const raw of candidates) {
    const ext = extractFileExt(raw);
    if (ext && IMAGE_FILE_EXTENSIONS.has(ext)) return true;
  }
  return false;
}

export function isSafeMarkdownImageUrl(url: string): boolean {
  const trimmed = url.trim();
  if (!trimmed) return false;
  const lower = trimmed.toLowerCase();
  if (lower.startsWith('http://') || lower.startsWith('https://')) return true;
  if (trimmed.startsWith('/api/media/') && !trimmed.includes('..')) return true;
  return false;
}

export interface ExtractedMarkdownImage {
  url: string;
  alt: string;
}

export function extractMarkdownImages(text: string): ExtractedMarkdownImage[] {
  if (!text || !text.includes('![')) return [];
  const out: ExtractedMarkdownImage[] = [];
  const lines = text.split(/\r?\n/);
  let inFence = false;
  let fenceChar = '';
  let fenceLen = 0;

  for (const line of lines) {
    const trimmed = line.trimStart();
    if (!inFence) {
      const m = /^(`{3,}|~{3,})/.exec(trimmed);
      if (m) {
        inFence = true;
        fenceChar = m[1][0];
        fenceLen = m[1].length;
        continue;
      }
    } else {
      let count = 0;
      while (count < trimmed.length && trimmed[count] === fenceChar) count += 1;
      if (count >= fenceLen && trimmed.slice(count).trim() === '') {
        inFence = false;
      }
      continue;
    }

    let i = 0;
    const n = line.length;
    while (i < n) {
      if (line[i] === '`') {
        let ticks = 0;
        while (i + ticks < n && line[i + ticks] === '`') ticks += 1;
        const marker = '`'.repeat(ticks);
        const end = line.indexOf(marker, i + ticks);
        i = end !== -1 ? end + ticks : i + ticks;
        continue;
      }
      if (line[i] === '!' && i + 1 < n && line[i + 1] === '[') {
        const closeBracket = line.indexOf(']', i + 2);
        if (closeBracket !== -1 && closeBracket + 1 < n && line[closeBracket + 1] === '(') {
          let depth = 0;
          let closeParen = -1;
          for (let k = closeBracket + 1; k < n; k += 1) {
            if (line[k] === '\\' && k + 1 < n) {
              k += 1;
              continue;
            }
            if (line[k] === '(') depth += 1;
            else if (line[k] === ')') {
              depth -= 1;
              if (depth === 0) {
                closeParen = k;
                break;
              }
            }
          }
          if (closeParen !== -1) {
            const alt = line.slice(i + 2, closeBracket).trim();
            let rawTarget = line.slice(closeBracket + 2, closeParen).trim();
            rawTarget = rawTarget.replace(/\s+(?:"[^"]*"|'[^']*')\s*$/, '').trim();
            if (rawTarget.startsWith('<') && rawTarget.endsWith('>')) {
              rawTarget = rawTarget.slice(1, -1).trim();
            }
            if (isSafeMarkdownImageUrl(rawTarget)) {
              out.push({ url: rawTarget, alt });
            }
            i = closeParen + 1;
            continue;
          }
        }
      }
      i += 1;
    }
  }
  return out;
}

export function deriveImageFileName(url: string, name?: string, fallback = 'image'): string {
  const cleanName = (name || '').trim();
  if (cleanName) return cleanName;
  const stripped = (url || '').split('?')[0].split('#')[0];
  const slash = stripped.lastIndexOf('/');
  const seg = slash >= 0 ? stripped.slice(slash + 1) : stripped;
  if (seg && seg !== 'media') {
    try {
      const decoded = decodeURIComponent(seg);
      if (decoded.trim()) return decoded.trim();
    } catch {
      return seg;
    }
  }
  return fallback;
}

export function galleryItemFromMedia(
  media: MessageMedia,
  opts?: { messageId?: string; canForward?: boolean; index?: number; fallbackName?: string },
): ImageGalleryItem {
  const url = (media.url || '').trim();
  const messageId = opts?.messageId;
  const keyPart = media.id || String(opts?.index ?? 0);
  const id = messageId ? `media:${messageId}:${keyPart}` : `media:${keyPart}`;
  const thumbUrl = url.startsWith('/api/media/') ? mediaThumbUrl(url, 480) : undefined;
  return {
    id,
    sourceKind: 'message_media',
    url,
    thumbUrl,
    fileName: deriveImageFileName(url, media.name, opts?.fallbackName || 'image'),
    mimeType: media.mimeType,
    alt: media.alt || media.name,
    mediaId: media.id || undefined,
    messageId,
    canForward: Boolean(opts?.canForward && messageId),
  };
}

export function buildChatImageGallery(
  messages: ChatMessage[],
  opts?: { allowForward?: boolean; fallbackName?: string },
): ImageGalleryItem[] {
  const out: ImageGalleryItem[] = [];
  const allowForward = Boolean(opts?.allowForward);
  const fallbackName = opts?.fallbackName || 'image';

  for (const msg of messages) {
    const canForward = allowForward && isForwardableChatMessage(msg);
    if (msg.media && msg.media.length > 0) {
      for (let i = 0; i < msg.media.length; i += 1) {
        const m = msg.media[i];
        if (!isPreviewableImageMedia(m) || !m.url) continue;
        out.push(galleryItemFromMedia(m, { messageId: msg.id, canForward, index: i, fallbackName }));
      }
    }
    if (msg.text && msg.text.includes('![')) {
      const mdImgs = extractMarkdownImages(msg.text);
      for (let i = 0; i < mdImgs.length; i += 1) {
        const img = mdImgs[i];
        out.push({
          id: `md:${msg.id}:${i}`,
          sourceKind: 'markdown_inline',
          url: img.url,
          thumbUrl: img.url.startsWith('/api/media/') ? mediaThumbUrl(img.url, 480) : undefined,
          fileName: deriveImageFileName(img.url, undefined, img.alt || fallbackName),
          alt: img.alt || undefined,
          messageId: msg.id,
          canForward,
        });
      }
    }
  }
  return out;
}

export function buildTaskStreamImageGallery(
  items: ReadonlyArray<{ id: string; kind: string; text?: string; media?: MessageMedia[] }>,
  fallbackName = 'image',
): ImageGalleryItem[] {
  const out: ImageGalleryItem[] = [];
  for (const item of items) {
    if (item.kind !== 'user' && item.kind !== 'assistant') continue;
    if (item.media && item.media.length > 0) {
      for (let i = 0; i < item.media.length; i += 1) {
        const m = item.media[i];
        if (!isPreviewableImageMedia(m) || !m.url) continue;
        out.push(galleryItemFromMedia(m, { messageId: item.id, canForward: false, index: i, fallbackName }));
      }
    }
    if (item.text && item.text.includes('![')) {
      const mdImgs = extractMarkdownImages(item.text);
      for (let i = 0; i < mdImgs.length; i += 1) {
        const img = mdImgs[i];
        out.push({
          id: `md:${item.id}:${i}`,
          sourceKind: 'markdown_inline',
          url: img.url,
          thumbUrl: img.url.startsWith('/api/media/') ? mediaThumbUrl(img.url, 480) : undefined,
          fileName: deriveImageFileName(img.url, undefined, img.alt || fallbackName),
          alt: img.alt || undefined,
          messageId: item.id,
          canForward: false,
        });
      }
    }
  }
  return out;
}

export function buildStagedImageGallery(
  attachments: PendingAttachment[],
  fallbackName = 'image',
): ImageGalleryItem[] {
  const out: ImageGalleryItem[] = [];
  for (const att of attachments) {
    const url = (att.previewUrl || att.media?.url || '').trim();
    if (!url) continue;
    const isImg =
      att.kind === 'image' ||
      isPreviewableImageMedia({
        id: att.media?.id || att.id,
        kind: att.media?.kind || att.kind,
        name: att.name,
        mimeType: att.mimeType || att.media?.mimeType || att.file?.type,
        url,
      });
    if (!isImg) continue;
    out.push({
      id: `staged:${att.id}`,
      sourceKind: 'composer_staged',
      url,
      fileName: deriveImageFileName(url, att.name, fallbackName),
      mimeType: att.mimeType || att.media?.mimeType || att.file?.type,
      alt: att.name,
      mediaId: att.media?.id,
      canForward: false,
      localFile: att.file,
    });
  }
  return out;
}

export function findGalleryIndexByMedia(
  items: ImageGalleryItem[],
  media: MessageMedia,
  messageId?: string,
): number {
  if (items.length === 0) return -1;
  if (messageId && media.id) {
    const exact = items.findIndex((it) => it.messageId === messageId && it.mediaId === media.id);
    if (exact >= 0) return exact;
  }
  if (media.id) {
    const byId = items.findIndex((it) => it.mediaId === media.id);
    if (byId >= 0) return byId;
  }
  if (messageId && media.url) {
    const byMsgUrl = items.findIndex((it) => it.messageId === messageId && it.url === media.url);
    if (byMsgUrl >= 0) return byMsgUrl;
  }
  if (media.url) {
    const byUrl = items.findIndex((it) => it.url === media.url);
    if (byUrl >= 0) return byUrl;
  }
  return -1;
}

export function findGalleryIndexByUrl(
  items: ImageGalleryItem[],
  url: string,
  messageId?: string,
): number {
  if (items.length === 0 || !url) return -1;
  if (messageId) {
    const exact = items.findIndex((it) => it.messageId === messageId && it.url === url);
    if (exact >= 0) return exact;
  }
  return items.findIndex((it) => it.url === url);
}

export function clampZoomScale(scale: number, min = MIN_ZOOM_SCALE, max = MAX_ZOOM_SCALE): number {
  if (!Number.isFinite(scale)) return min;
  return Math.min(max, Math.max(min, scale));
}

export function clampPanOffset(
  offset: GalleryOffset,
  scale: number,
  viewportW: number,
  viewportH: number,
  contentW: number,
  contentH: number,
): GalleryOffset {
  if (scale <= 1 || viewportW <= 0 || viewportH <= 0 || contentW <= 0 || contentH <= 0) {
    return { x: 0, y: 0 };
  }
  const maxX = Math.max(0, (contentW * scale - viewportW) / 2);
  const maxY = Math.max(0, (contentH * scale - viewportH) / 2);
  return {
    x: Math.min(maxX, Math.max(-maxX, offset.x)),
    y: Math.min(maxY, Math.max(-maxY, offset.y)),
  };
}

export function buildDownloadHref(item: Pick<ImageGalleryItem, 'url' | 'fileName'>): string {
  const url = item.url.trim();
  if (url.startsWith('/api/media/')) {
    const sep = url.includes('?') ? '&' : '?';
    return `${url}${sep}download=1&name=${encodeURIComponent(item.fileName || 'image')}`;
  }
  return url;
}

export function canShareGalleryImage(): boolean {
  return typeof navigator !== 'undefined' && typeof navigator.share === 'function';
}

function triggerAnchorDownload(href: string, fileName: string): void {
  const a = document.createElement('a');
  a.href = href;
  a.download = fileName || 'image';
  a.rel = 'noopener noreferrer';
  document.body.appendChild(a);
  a.click();
  a.remove();
}

async function fetchImageBlob(item: ImageGalleryItem): Promise<Blob> {
  if (item.localFile) return item.localFile;
  const isSameOrigin = item.url.startsWith('/') || item.url.startsWith('blob:') || item.url.startsWith('data:');
  const res = await fetch(item.url, { credentials: isSameOrigin ? 'same-origin' : 'omit' });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.blob();
}

async function blobToPngBlob(blob: Blob): Promise<Blob> {
  if (blob.type === 'image/png') return blob;
  const imgUrl = URL.createObjectURL(blob);
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.onload = () => resolve(el);
      el.onerror = () => reject(new Error('decode_failed'));
      el.src = imgUrl;
    });
    const canvas = document.createElement('canvas');
    canvas.width = img.naturalWidth || img.width || 1;
    canvas.height = img.naturalHeight || img.height || 1;
    const ctx = canvas.getContext('2d');
    if (!ctx) throw new Error('canvas_unavailable');
    ctx.drawImage(img, 0, 0);
    return await new Promise<Blob>((resolve, reject) => {
      canvas.toBlob((out) => (out ? resolve(out) : reject(new Error('encode_failed'))), 'image/png');
    });
  } finally {
    URL.revokeObjectURL(imgUrl);
  }
}

export async function downloadGalleryImage(item: ImageGalleryItem): Promise<void> {
  if (item.localFile) {
    const objUrl = URL.createObjectURL(item.localFile);
    try {
      triggerAnchorDownload(objUrl, item.fileName);
    } finally {
      window.setTimeout(() => URL.revokeObjectURL(objUrl), 2000);
    }
    return;
  }
  if (item.url.startsWith('/api/media/') || item.url.startsWith('blob:') || item.url.startsWith('data:')) {
    triggerAnchorDownload(buildDownloadHref(item), item.fileName);
    return;
  }
  try {
    const blob = await fetchImageBlob(item);
    const objUrl = URL.createObjectURL(blob);
    try {
      triggerAnchorDownload(objUrl, item.fileName);
    } finally {
      window.setTimeout(() => URL.revokeObjectURL(objUrl), 2000);
    }
  } catch {
    window.open(item.url, '_blank', 'noopener,noreferrer');
  }
}

export async function copyGalleryImage(item: ImageGalleryItem): Promise<void> {
  if (typeof navigator === 'undefined' || !navigator.clipboard?.write || typeof ClipboardItem === 'undefined') {
    throw new Error('clipboard_unsupported');
  }
  const pngPromise = fetchImageBlob(item).then(blobToPngBlob);
  await navigator.clipboard.write([new ClipboardItem({ 'image/png': pngPromise })]);
}

export async function shareGalleryImage(item: ImageGalleryItem): Promise<'shared' | 'cancelled'> {
  if (!canShareGalleryImage()) {
    throw new Error('share_unsupported');
  }
  try {
    const blob = await fetchImageBlob(item).catch(() => null);
    if (blob && typeof File !== 'undefined') {
      const file = new File([blob], item.fileName || 'image.png', {
        type: blob.type || item.mimeType || 'image/png',
      });
      if (typeof navigator.canShare === 'function' && navigator.canShare({ files: [file] })) {
        await navigator.share({ files: [file], title: item.fileName });
        return 'shared';
      }
    }
    const shareUrl = item.url.startsWith('/') ? new URL(item.url, window.location.origin).toString() : item.url;
    await navigator.share({ title: item.fileName, url: shareUrl });
    return 'shared';
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') {
      return 'cancelled';
    }
    throw err;
  }
}
