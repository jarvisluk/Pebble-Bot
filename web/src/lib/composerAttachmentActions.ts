import type { MessageMedia, PendingAttachment } from '../types';
import { botDraftKey, chatDraftStore, type ChatDraftStore } from './chatDrafts.ts';
import { insertImageTokens, removeImageTokenFromDraft } from './inlineImages.ts';

export const COMPOSER_ATT_DRAG_MIME = 'application/x-pebble-composer-attachment';
export const ATT_LONG_PRESS_MS = 480;
export const ATT_LONG_PRESS_MOVE_TOLERANCE_PX = 10;
export const ATT_LONG_PRESS_CLICK_SUPPRESS_MS = 450;

const EXT_TO_IMAGE_MIME: Record<string, string> = {
  png: 'image/png',
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  webp: 'image/webp',
  gif: 'image/gif',
  bmp: 'image/bmp',
  avif: 'image/avif',
  heic: 'image/heic',
  heif: 'image/heif',
  svg: 'image/svg+xml',
  ico: 'image/x-icon',
};

export function normalizeImageMime(rawMime?: string, fileName?: string): string {
  const cleaned = (rawMime || '').split(';')[0].trim().toLowerCase();
  if (cleaned === 'image/jpg') return 'image/jpeg';
  if (cleaned.startsWith('image/')) return cleaned;
  const name = (fileName || '').split('?')[0].split('#')[0].trim();
  const dot = name.lastIndexOf('.');
  if (dot > 0 && dot < name.length - 1) {
    const ext = name.slice(dot + 1).toLowerCase();
    if (EXT_TO_IMAGE_MIME[ext]) return EXT_TO_IMAGE_MIME[ext];
  }
  return 'image/png';
}

export interface ClipboardItemConstructorLike {
  new (items: Record<string, Blob | PromiseLike<Blob>>): ClipboardItem;
  supports?: (type: string) => boolean;
}

export interface CopyImageDeps {
  clipboard?: { write?: (items: ClipboardItem[]) => Promise<void> } | null;
  ClipboardItemCtor?: ClipboardItemConstructorLike;
  fetchFn?: typeof fetch;
  convertToPng?: (blob: Blob) => Promise<Blob>;
}

export async function resolveAttachmentImageBlob(
  att: Pick<PendingAttachment, 'file' | 'media' | 'previewUrl' | 'mimeType' | 'name'>,
  fetchFn: typeof fetch = fetch,
): Promise<{ blob: Blob; mimeType: string }> {
  if (att.file) {
    const mimeType = normalizeImageMime(att.file.type || att.mimeType || att.media?.mimeType, att.name || att.file.name);
    return { blob: att.file, mimeType };
  }
  const url = (att.media?.url || att.previewUrl || '').trim();
  if (!url) {
    throw new Error('image_source_unavailable');
  }
  const isSameOrigin = url.startsWith('/') || url.startsWith('blob:') || url.startsWith('data:');
  const res = await fetchFn(url, { credentials: isSameOrigin ? 'same-origin' : 'omit' });
  if (!res.ok) {
    throw new Error(`HTTP ${res.status}`);
  }
  const blob = await res.blob();
  const mimeType = normalizeImageMime(blob.type || att.mimeType || att.media?.mimeType, att.name);
  return { blob, mimeType };
}

export async function convertBlobToPng(blob: Blob): Promise<Blob> {
  if (normalizeImageMime(blob.type) === 'image/png' && blob.type.toLowerCase().startsWith('image/png')) {
    return blob;
  }
  if (typeof document === 'undefined') {
    throw new Error('canvas_unavailable');
  }
  if (typeof createImageBitmap === 'function') {
    try {
      const bitmap = await createImageBitmap(blob);
      try {
        const canvas = document.createElement('canvas');
        canvas.width = bitmap.width || 1;
        canvas.height = bitmap.height || 1;
        const ctx = canvas.getContext('2d');
        if (!ctx) throw new Error('canvas_unavailable');
        ctx.drawImage(bitmap, 0, 0);
        return await new Promise<Blob>((resolve, reject) => {
          canvas.toBlob((out) => (out ? resolve(out) : reject(new Error('encode_failed'))), 'image/png');
        });
      } finally {
        bitmap.close?.();
      }
    } catch {
      // Fall through to HTMLImageElement decode path (e.g. SVG or WebKit quirks).
    }
  }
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

export interface CopyImageResult {
  mimeWritten: string;
  convertedToPng: boolean;
}

export async function copyAttachmentImage(
  att: Pick<PendingAttachment, 'file' | 'media' | 'previewUrl' | 'mimeType' | 'name'>,
  deps?: CopyImageDeps,
): Promise<CopyImageResult> {
  const clipboard =
    deps?.clipboard !== undefined
      ? deps.clipboard
      : typeof navigator !== 'undefined'
        ? navigator.clipboard
        : null;
  const ClipboardItemCtor =
    deps?.ClipboardItemCtor ??
    (typeof ClipboardItem !== 'undefined'
      ? (ClipboardItem as unknown as ClipboardItemConstructorLike)
      : undefined);

  if (!clipboard || typeof clipboard.write !== 'function' || !ClipboardItemCtor) {
    throw new Error('clipboard_unsupported');
  }

  const fetchFn = deps?.fetchFn ?? fetch;
  const toPng = deps?.convertToPng ?? convertBlobToPng;
  const { blob, mimeType } = await resolveAttachmentImageBlob(att, fetchFn);

  const supportsOriginal =
    mimeType === 'image/png' ||
    typeof ClipboardItemCtor.supports !== 'function' ||
    ClipboardItemCtor.supports(mimeType);

  if (supportsOriginal) {
    try {
      const item = new ClipboardItemCtor({ [mimeType]: blob });
      await clipboard.write([item]);
      return { mimeWritten: mimeType, convertedToPng: false };
    } catch (err) {
      if (mimeType === 'image/png') {
        throw err;
      }
      // Browser rejected non-PNG MIME (e.g. image/jpeg or image/webp): fall back to lossless PNG.
    }
  }

  const pngBlob = await toPng(blob);
  const pngItem = new ClipboardItemCtor({ 'image/png': pngBlob });
  await clipboard.write([pngItem]);
  return { mimeWritten: 'image/png', convertedToPng: true };
}

export async function cutAttachmentImage(
  att: Pick<PendingAttachment, 'id' | 'file' | 'media' | 'previewUrl' | 'mimeType' | 'name'>,
  onRemove: (id: string) => void,
  deps?: CopyImageDeps,
): Promise<CopyImageResult> {
  const res = await copyAttachmentImage(att, deps);
  onRemove(att.id);
  return res;
}

export interface AttachmentKeyEventLike {
  key: string;
  metaKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
  shiftKey?: boolean;
  isComposing?: boolean;
}

export interface AttachmentShortcutContext {
  hasFocusedImageAttachment: boolean;
  targetIsEditable?: boolean;
  activeElementIsEditable?: boolean;
  selectedText?: string;
}

export function resolveComposerAttachmentKeyAction(
  e: AttachmentKeyEventLike,
  ctx: AttachmentShortcutContext,
): 'copy' | 'cut' | null {
  if (!ctx.hasFocusedImageAttachment) return null;
  if (e.isComposing) return null;
  if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return null;
  if (ctx.targetIsEditable || ctx.activeElementIsEditable) return null;
  if ((ctx.selectedText || '').length > 0) return null;
  const lower = (e.key || '').toLowerCase();
  if (lower === 'c') return 'copy';
  if (lower === 'x') return 'cut';
  return null;
}

export interface LongPressTrackerDeps {
  delayMs?: number;
  moveTolerancePx?: number;
  clickSuppressMs?: number;
  setTimer?: (fn: () => void, ms: number) => number;
  clearTimer?: (id: number) => void;
  now?: () => number;
}

export interface AttachmentLongPressTracker {
  start: (attId: string, x: number, y: number, onTrigger: (attId: string, x: number, y: number) => void) => void;
  move: (x: number, y: number) => void;
  end: () => boolean;
  cancel: () => void;
  shouldSuppressClick: (attId: string) => boolean;
}

export function createAttachmentLongPressTracker(deps?: LongPressTrackerDeps): AttachmentLongPressTracker {
  const delayMs = deps?.delayMs ?? ATT_LONG_PRESS_MS;
  const moveTolerancePx = deps?.moveTolerancePx ?? ATT_LONG_PRESS_MOVE_TOLERANCE_PX;
  const clickSuppressMs = deps?.clickSuppressMs ?? ATT_LONG_PRESS_CLICK_SUPPRESS_MS;
  const setTimer = deps?.setTimer ?? ((fn, ms) => window.setTimeout(fn, ms));
  const clearTimer = deps?.clearTimer ?? ((id) => window.clearTimeout(id));
  const now = deps?.now ?? (() => Date.now());

  let timerId: number | null = null;
  let pending: { attId: string; x: number; y: number; triggered: boolean } | null = null;
  let lastTriggered: { attId: string; at: number } | null = null;

  const clearPendingTimer = () => {
    if (timerId !== null) {
      clearTimer(timerId);
      timerId = null;
    }
  };

  return {
    start(attId, x, y, onTrigger) {
      clearPendingTimer();
      pending = { attId, x, y, triggered: false };
      timerId = setTimer(() => {
        timerId = null;
        if (!pending || pending.attId !== attId) return;
        pending.triggered = true;
        lastTriggered = { attId, at: now() };
        onTrigger(attId, pending.x, pending.y);
      }, delayMs);
    },
    move(x, y) {
      if (!pending || pending.triggered) return;
      if (Math.hypot(x - pending.x, y - pending.y) > moveTolerancePx) {
        clearPendingTimer();
        pending = null;
      }
    },
    end() {
      clearPendingTimer();
      const triggered = Boolean(pending?.triggered);
      pending = null;
      return triggered;
    },
    cancel() {
      clearPendingTimer();
      pending = null;
    },
    shouldSuppressClick(attId) {
      if (!lastTriggered || lastTriggered.attId !== attId) return false;
      const elapsed = now() - lastTriggered.at;
      lastTriggered = null;
      return elapsed >= 0 && elapsed <= clickSuppressMs;
    },
  };
}

export interface ComposerAttachmentDragPayload {
  attachmentId: string;
  sourceDraftKey: string;
  sourceBotId?: string;
  attachment: PendingAttachment;
  onRemoveSource?: (id: string) => void;
}

let activeComposerDrag: ComposerAttachmentDragPayload | null = null;
const dragListeners = new Set<(payload: ComposerAttachmentDragPayload | null) => void>();

function notifyComposerDrag(): void {
  for (const fn of dragListeners) {
    fn(activeComposerDrag);
  }
}

export function setActiveComposerAttachmentDrag(payload: ComposerAttachmentDragPayload): void {
  activeComposerDrag = payload;
  notifyComposerDrag();
}

export function getActiveComposerAttachmentDrag(): ComposerAttachmentDragPayload | null {
  return activeComposerDrag;
}

export function clearActiveComposerAttachmentDrag(attachmentId?: string): void {
  if (!activeComposerDrag) return;
  if (attachmentId && activeComposerDrag.attachmentId !== attachmentId) return;
  activeComposerDrag = null;
  notifyComposerDrag();
}

export function subscribeComposerAttachmentDrag(
  listener: (payload: ComposerAttachmentDragPayload | null) => void,
): () => void {
  dragListeners.add(listener);
  return () => {
    dragListeners.delete(listener);
  };
}

export function isComposerAttachmentDrag(dt?: DataTransfer | null): boolean {
  if (activeComposerDrag !== null) return true;
  if (!dt?.types) return false;
  const rawTypes = dt.types as unknown;
  if (typeof (rawTypes as { contains?: (s: string) => boolean }).contains === 'function') {
    if ((rawTypes as { contains: (s: string) => boolean }).contains(COMPOSER_ATT_DRAG_MIME)) return true;
  }
  try {
    return Array.from(rawTypes as ArrayLike<string>).includes(COMPOSER_ATT_DRAG_MIME);
  } catch {
    return false;
  }
}

function escapeHtmlAttr(val: string): string {
  return val
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

function resolveExternalImageUrl(
  att: Pick<PendingAttachment, 'media' | 'previewUrl'>,
  origin?: string,
): string {
  const mediaUrl = (att.media?.url || '').trim();
  if (mediaUrl) {
    if (mediaUrl.startsWith('/') && origin) {
      try {
        return new URL(mediaUrl, origin).toString();
      } catch {
        return mediaUrl;
      }
    }
    return mediaUrl;
  }
  return (att.previewUrl || '').trim();
}

export interface DataTransferLike {
  effectAllowed?: string;
  setData: (format: string, data: string) => void;
  items?: { add?: (file: File) => unknown } | null;
}

export function populateComposerImageDragTransfer(
  dt: DataTransferLike | null | undefined,
  payload: ComposerAttachmentDragPayload,
  opts?: { origin?: string },
): void {
  if (!dt) return;
  try {
    dt.effectAllowed = 'copyMove';
  } catch {}
  try {
    dt.setData(
      COMPOSER_ATT_DRAG_MIME,
      JSON.stringify({
        attachmentId: payload.attachmentId,
        sourceDraftKey: payload.sourceDraftKey,
        sourceBotId: payload.sourceBotId || '',
        name: payload.attachment.name,
      }),
    );
  } catch {}

  const att = payload.attachment;
  const mime = normalizeImageMime(att.mimeType || att.file?.type || att.media?.mimeType, att.name);
  const origin =
    opts?.origin ??
    (typeof window !== 'undefined' && window.location?.origin ? window.location.origin : undefined);
  const externalUrl = resolveExternalImageUrl(att, origin);
  const safeName = (att.name || 'image.png').replace(/[:\r\n]/g, '_');

  if (externalUrl) {
    try {
      dt.setData('DownloadURL', `${mime}:${safeName}:${externalUrl}`);
    } catch {}
    try {
      dt.setData('text/uri-list', externalUrl);
    } catch {}
    try {
      dt.setData('text/html', `<img src="${escapeHtmlAttr(externalUrl)}" alt="${escapeHtmlAttr(att.name || 'image')}">`);
    } catch {}
  }

  if (att.file && dt.items && typeof dt.items.add === 'function') {
    try {
      dt.items.add(att.file);
    } catch {}
  }
}

export interface TransferComposerImageParams {
  payload: ComposerAttachmentDragPayload;
  targetBotId: string;
  mode: 'move' | 'copy';
  store?: ChatDraftStore;
  generateId?: () => string;
  createPreviewUrl?: (file: File) => string;
  revokePreviewUrl?: (url: string) => void;
  uploadForTarget?: (
    targetBotId: string,
    file: File,
    onProgress: (pct: number) => void,
  ) => Promise<{ media: MessageMedia }>;
  formatError?: (err: unknown) => string;
  deleteSourceStaged?: (botId: string, mediaId: string) => void;
  fetchFallbackFile?: (att: PendingAttachment) => Promise<File | null>;
}

export type TransferComposerImageResult =
  | { transferred: false; reason: 'same_bot' | 'invalid_target' | 'missing_source' }
  | { transferred: true; mode: 'move' | 'copy'; targetBotId: string; targetDraftKey: string; attachmentId: string };

export function transferComposerImageToBotDraft(
  params: TransferComposerImageParams,
): TransferComposerImageResult {
  const { payload, targetBotId, mode } = params;
  const targetDraftKey = botDraftKey(targetBotId);
  if (!targetDraftKey) {
    return { transferred: false, reason: 'invalid_target' };
  }
  if (targetDraftKey === payload.sourceDraftKey || (payload.sourceBotId && payload.sourceBotId === targetBotId)) {
    return { transferred: false, reason: 'same_bot' };
  }

  const store = params.store ?? chatDraftStore;
  const sourceList = store.getAttachments(payload.sourceDraftKey);
  const currentSourceAtt = sourceList.find((a) => a.id === payload.attachmentId);
  if (!currentSourceAtt) {
    return { transferred: false, reason: 'missing_source' };
  }

  const generateId =
    params.generateId ??
    (() => `tmp_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`);
  const createPreviewUrl =
    params.createPreviewUrl ??
    ((file: File) => (typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function' ? URL.createObjectURL(file) : ''));
  const revokePreviewUrl =
    params.revokePreviewUrl ??
    ((url: string) => {
      if (typeof URL !== 'undefined' && typeof URL.revokeObjectURL === 'function') URL.revokeObjectURL(url);
    });

  const targetAttId = generateId();
  const file = currentSourceAtt.file;
  const mimeType = normalizeImageMime(
    currentSourceAtt.mimeType || file?.type || currentSourceAtt.media?.mimeType,
    currentSourceAtt.name,
  );
  const nextPreviewUrl = file
    ? createPreviewUrl(file) || currentSourceAtt.media?.url || undefined
    : currentSourceAtt.media?.url || currentSourceAtt.previewUrl;

  const existingTargetImages = store.getAttachments(targetDraftKey).filter((a) => a.kind === 'image').length;
  const existingTargetText = store.getText(targetDraftKey);
  const { nextDraft } = insertImageTokens(existingTargetText, existingTargetText.length, existingTargetImages + 1, 1);

  const startUploadForFile = (uploadFile: File) => {
    if (!params.uploadForTarget) return undefined;
    const p = params.uploadForTarget(targetBotId, uploadFile, (pct) => {
      store.setAttachments(targetDraftKey, (prev) =>
        prev.map((a) => (a.id === targetAttId ? { ...a, progress: pct } : a)),
      );
    });
    void p
      .then((res) => {
        store.setAttachments(targetDraftKey, (prev) =>
          prev.map((a) =>
            a.id === targetAttId
              ? {
                  ...a,
                  media: res.media,
                  name: res.media.name || a.name,
                  kind: res.media.kind === 'image' ? 'image' : 'file',
                  uploading: false,
                  progress: 100,
                  error: undefined,
                  uploadPromise: undefined,
                }
              : a,
          ),
        );
      })
      .catch((err) => {
        store.setAttachments(targetDraftKey, (prev) =>
          prev.map((a) =>
            a.id === targetAttId
              ? {
                  ...a,
                  uploading: false,
                  progress: undefined,
                  uploadPromise: undefined,
                  error: params.formatError ? params.formatError(err) : (err instanceof Error ? err.message : 'Upload failed'),
                }
              : a,
          ),
        );
      });
    return p;
  };

  const uploadPromise = file ? startUploadForFile(file) : undefined;
  const targetAttachment: PendingAttachment = {
    id: targetAttId,
    name: currentSourceAtt.name,
    kind: 'image',
    previewUrl: nextPreviewUrl,
    uploading: Boolean(uploadPromise || (!file && params.fetchFallbackFile && params.uploadForTarget)),
    progress: uploadPromise ? 0 : undefined,
    file,
    mimeType,
    uploadPromise,
  };

  store.setAttachments(targetDraftKey, (prev) => [...prev, targetAttachment]);
  store.setText(targetDraftKey, nextDraft);

  if (!file && params.fetchFallbackFile && params.uploadForTarget) {
    void params
      .fetchFallbackFile(currentSourceAtt)
      .then((fetchedFile) => {
        if (!fetchedFile) {
          store.setAttachments(targetDraftKey, (prev) =>
            prev.map((a) => (a.id === targetAttId ? { ...a, uploading: false, progress: undefined } : a)),
          );
          return;
        }
        const fetchedPreview = createPreviewUrl(fetchedFile);
        const p = startUploadForFile(fetchedFile);
        store.setAttachments(targetDraftKey, (prev) =>
          prev.map((a) =>
            a.id === targetAttId
              ? {
                  ...a,
                  file: fetchedFile,
                  previewUrl: fetchedPreview || a.previewUrl,
                  uploading: Boolean(p),
                  progress: p ? 0 : undefined,
                  uploadPromise: p,
                }
              : a,
          ),
        );
      })
      .catch((err) => {
        store.setAttachments(targetDraftKey, (prev) =>
          prev.map((a) =>
            a.id === targetAttId
              ? {
                  ...a,
                  uploading: false,
                  progress: undefined,
                  error: params.formatError ? params.formatError(err) : (err instanceof Error ? err.message : 'Upload failed'),
                }
              : a,
          ),
        );
      });
  }

  if (mode === 'move') {
    if (payload.onRemoveSource) {
      payload.onRemoveSource(payload.attachmentId);
    } else {
      const sourceImages = sourceList.filter((a) => a.kind === 'image');
      const removedIdx = sourceImages.findIndex((a) => a.id === payload.attachmentId) + 1;
      if (removedIdx > 0) {
        store.setText(payload.sourceDraftKey, (prev) => removeImageTokenFromDraft(prev, removedIdx));
      }
      if (currentSourceAtt.media?.id && payload.sourceBotId && params.deleteSourceStaged) {
        params.deleteSourceStaged(payload.sourceBotId, currentSourceAtt.media.id);
      }
      store.setAttachments(payload.sourceDraftKey, (prev) => {
        const found = prev.find((a) => a.id === payload.attachmentId);
        if (found?.previewUrl && found.previewUrl !== nextPreviewUrl) {
          revokePreviewUrl(found.previewUrl);
        }
        return prev.filter((a) => a.id !== payload.attachmentId);
      });
    }
  }

  return {
    transferred: true,
    mode,
    targetBotId,
    targetDraftKey,
    attachmentId: targetAttId,
  };
}
