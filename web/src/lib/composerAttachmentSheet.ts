import type { PendingAttachment } from '../types';
import { dedupeAndNameFiles } from './composerFiles.ts';

export const MOBILE_ATTACHMENT_SHEET_MEDIA_QUERY = '(max-width: 820px)';

export type ComposerPlusMode = 'sheet' | 'popover' | 'direct_file';

export type AttachmentSheetGridAction = 'photos' | 'camera' | 'files' | 'wakeup';

export interface StagedMediaThumbnail {
  att: PendingAttachment;
  previewSrc: string;
  imageIndex: number;
}

export interface ClipboardItemLike {
  types: readonly string[];
  getType(type: string): Promise<Blob>;
}

export interface ClipboardLike {
  read?: () => Promise<readonly ClipboardItemLike[]>;
  readText?: () => Promise<string>;
}

export interface NavigatorClipboardLike {
  clipboard?: ClipboardLike | null;
}

export type BrowserClipboardPayload =
  | { kind: 'files'; files: File[] }
  | { kind: 'text'; text: string }
  | { kind: 'empty' };

const PREFERRED_IMAGE_MIMES = [
  'image/png',
  'image/jpeg',
  'image/webp',
  'image/gif',
  'image/avif',
  'image/bmp',
];

export function resolveComposerPlusMode(opts: {
  isNarrowViewport: boolean;
  hasWakeup: boolean;
}): ComposerPlusMode {
  if (opts.isNarrowViewport) return 'sheet';
  return opts.hasWakeup ? 'popover' : 'direct_file';
}

export function resolveAttachmentSheetGridActions(opts: {
  hasWakeup: boolean;
}): AttachmentSheetGridAction[] {
  const actions: AttachmentSheetGridAction[] = ['photos', 'camera', 'files'];
  if (opts.hasWakeup) actions.push('wakeup');
  return actions;
}

export function getStagedMediaThumbnails(
  attachments: readonly PendingAttachment[],
): StagedMediaThumbnail[] {
  const out: StagedMediaThumbnail[] = [];
  let imageIndex = 0;
  for (let i = 0; i < attachments.length; i += 1) {
    const att = attachments[i];
    if (att.kind !== 'image') continue;
    imageIndex += 1;
    const previewSrc = (att.previewUrl || att.media?.url || '').trim();
    if (!previewSrc) continue;
    out.push({ att, previewSrc, imageIndex });
  }
  return out;
}

export function shouldShowStagedMediaStrip(
  attachments: readonly PendingAttachment[],
): boolean {
  return getStagedMediaThumbnails(attachments).length > 0;
}

export function canReadBrowserClipboard(
  nav: NavigatorClipboardLike | undefined = typeof navigator !== 'undefined' ? navigator : undefined,
): boolean {
  const clip = nav?.clipboard;
  if (!clip) return false;
  return typeof clip.read === 'function' || typeof clip.readText === 'function';
}

function pickBestImageMime(types: readonly string[]): string | null {
  for (const preferred of PREFERRED_IMAGE_MIMES) {
    if (types.includes(preferred)) return preferred;
  }
  for (const t of types) {
    if (t.toLowerCase().startsWith('image/')) return t;
  }
  return null;
}

export async function readBrowserClipboardPayload(
  nav: NavigatorClipboardLike | undefined = typeof navigator !== 'undefined' ? navigator : undefined,
): Promise<BrowserClipboardPayload> {
  const clip = nav?.clipboard;
  if (!clip) {
    throw new Error('clipboard_unavailable');
  }

  let readThrew: unknown = null;
  if (typeof clip.read === 'function') {
    try {
      const items = await clip.read();
      const rawFiles: File[] = [];
      let firstText = '';
      for (const item of items) {
        const types = Array.isArray(item.types) ? item.types : Array.from(item.types || []);
        const imgMime = pickBestImageMime(types);
        if (imgMime) {
          const blob = await item.getType(imgMime);
          if (blob && blob.size > 0) {
            rawFiles.push(
              new File([blob], '', {
                type: blob.type || imgMime,
                lastModified: Date.now(),
              }),
            );
          }
          continue;
        }
        if (!firstText && types.includes('text/plain')) {
          const blob = await item.getType('text/plain');
          const txt = await blob.text();
          if (txt) firstText = txt;
        }
      }
      if (rawFiles.length > 0) {
        return { kind: 'files', files: dedupeAndNameFiles(rawFiles) };
      }
      if (firstText) {
        return { kind: 'text', text: firstText };
      }
      return { kind: 'empty' };
    } catch (err) {
      readThrew = err;
    }
  }

  if (typeof clip.readText === 'function') {
    const txt = await clip.readText();
    if (txt) return { kind: 'text', text: txt };
    return { kind: 'empty' };
  }

  if (readThrew) {
    throw readThrew;
  }
  return { kind: 'empty' };
}
