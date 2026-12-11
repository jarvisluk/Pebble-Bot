// Clipboard / drag-drop file extraction helpers for the chat composer.
// Pure DOM logic, unit-testable with stub events.

const IMAGE_EXTENSIONS = new Set([
  'png',
  'jpg',
  'jpeg',
  'gif',
  'webp',
  'bmp',
  'svg',
  'avif',
  'heic',
  'heif',
]);

const MIME_TO_EXT: Record<string, string> = {
  'image/png': 'png',
  'image/jpeg': 'jpg',
  'image/jpg': 'jpg',
  'image/gif': 'gif',
  'image/webp': 'webp',
  'image/bmp': 'bmp',
  'image/svg+xml': 'svg',
  'image/avif': 'avif',
  'image/heic': 'heic',
  'image/heif': 'heif',
  'application/pdf': 'pdf',
  'text/plain': 'txt',
};

export function isImageFile(file: File): boolean {
  if (file.type && file.type.startsWith('image/')) return true;
  const name = file.name || '';
  const dot = name.lastIndexOf('.');
  if (dot < 0 || dot === name.length - 1) return false;
  return IMAGE_EXTENSIONS.has(name.slice(dot + 1).toLowerCase());
}

/** Returns true when a DragEvent's DataTransfer carries files (handles DOMStringList & items). */
export function hasTransferFiles(dt: DataTransfer | null | undefined): boolean {
  if (!dt) return false;
  const rawTypes = dt.types as unknown;
  if (rawTypes) {
    if (typeof (rawTypes as { contains?: (s: string) => boolean }).contains === 'function') {
      if ((rawTypes as { contains: (s: string) => boolean }).contains('Files')) return true;
    }
    try {
      const arr = Array.from(rawTypes as ArrayLike<string>);
      if (arr.includes('Files') || arr.includes('public.file-url') || arr.includes('application/x-moz-file')) {
        return true;
      }
    } catch {}
  }
  if (dt.items) {
    for (let i = 0; i < dt.items.length; i++) {
      if (dt.items[i]?.kind === 'file') return true;
    }
  }
  return Boolean(dt.files && dt.files.length > 0);
}

/** True when focus is currently inside another editable element or blocking overlay. */
export function isEditableTarget(el: EventTarget | null): boolean {
  if (!el || typeof el !== 'object') return false;
  const node = el as HTMLElement;
  const tag = typeof node.tagName === 'string' ? node.tagName.toUpperCase() : '';
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  if (node.isContentEditable) return true;
  if (typeof node.closest === 'function') {
    if (node.closest('[contenteditable="true"], [contenteditable=""], .dlg-wrap.open, .img-lightbox')) {
      return true;
    }
  }
  return false;
}

function filesFromDataTransferItems(items: DataTransferItemList | null | undefined): File[] {
  if (!items) return [];
  const out: File[] = [];
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if (item.kind !== 'file') continue;
    const file = item.getAsFile?.();
    if (file) out.push(file);
  }
  return out;
}

function filesFromDataTransferFiles(files: FileList | null | undefined): File[] {
  return files ? Array.from(files) : [];
}

function extractDataTransferFiles(dt: DataTransfer | null | undefined): File[] {
  if (!dt) return [];
  const fromItems = filesFromDataTransferItems(dt.items);
  if (fromItems.length > 0) return fromItems;
  return filesFromDataTransferFiles(dt.files);
}

function fileKey(file: File): string {
  return `${file.name}\u0000${file.size}\u0000${file.lastModified ?? 0}`;
}

function extensionForBlob(file: File): string {
  const mime = (file.type || '').toLowerCase().split(';')[0].trim();
  if (mime && MIME_TO_EXT[mime]) return MIME_TO_EXT[mime];
  if (mime.startsWith('image/')) {
    const sub = mime.slice('image/'.length).replace(/[^a-z0-9]/g, '');
    if (sub) return sub;
    return 'png';
  }
  return 'bin';
}

/** Dedup identical entries and give unnamed blobs stable unique names. */
export function dedupeAndNameFiles(files: File[]): File[] {
  const seen = new Set<string>();
  const usedNames = new Set<string>();
  const out: File[] = [];
  const ts = Date.now();
  let unnamedCounter = 0;
  for (const file of files) {
    // Unnamed blobs have no distinguishing metadata; track them by identity.
    const key = file.name ? fileKey(file) : `blob\u0000${out.length + unnamedCounter}`;
    if (seen.has(key)) continue;
    seen.add(key);
    let name = file.name || '';
    if (!name) {
      unnamedCounter += 1;
      const ext = extensionForBlob(file);
      const prefix = isImageFile(file) ? 'image' : 'file';
      name = `${prefix}-${ts}-${unnamedCounter}.${ext}`;
    }
    if (usedNames.has(name)) {
      const dot = name.lastIndexOf('.');
      const base = dot > 0 ? name.slice(0, dot) : name;
      const ext = dot > 0 ? name.slice(dot) : '';
      let n = 2;
      while (usedNames.has(`${base}-${n}${ext}`)) n++;
      name = `${base}-${n}${ext}`;
    }
    usedNames.add(name);
    out.push(
      name === file.name
        ? file
        : new File([file], name, { type: file.type, lastModified: file.lastModified })
    );
  }
  return out;
}

/** Extract files from a paste event's clipboardData (items first, files fallback). */
export function extractClipboardFiles(e: ClipboardEvent): File[] {
  const dt = e.clipboardData;
  if (!dt) return [];
  return dedupeAndNameFiles(extractDataTransferFiles(dt));
}

/** Extract files from a drop event's dataTransfer (files first, items fallback). */
export function extractDroppedFiles(e: DragEvent): File[] {
  const dt = e.dataTransfer;
  if (!dt) return [];
  if (dt.files && dt.files.length > 0) return dedupeAndNameFiles(filesFromDataTransferFiles(dt.files));
  return dedupeAndNameFiles(extractDataTransferFiles(dt));
}
