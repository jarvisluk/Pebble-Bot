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

export function isImageFile(file: File): boolean {
  if (file.type && file.type.startsWith('image/')) return true;
  const name = file.name || '';
  const dot = name.lastIndexOf('.');
  if (dot < 0 || dot === name.length - 1) return false;
  return IMAGE_EXTENSIONS.has(name.slice(dot + 1).toLowerCase());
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

/** Dedup identical entries and give unnamed blobs stable unique names. */
export function dedupeAndNameFiles(files: File[]): File[] {
  const seen = new Set<string>();
  const usedNames = new Set<string>();
  const out: File[] = [];
  const ts = Date.now();
  let imageCounter = 0;
  for (const file of files) {
    // Unnamed blobs have no distinguishing metadata; track them by identity.
    const key = file.name ? fileKey(file) : `blob\u0000${out.length + imageCounter}`;
    if (seen.has(key)) continue;
    seen.add(key);
    let name = file.name || '';
    if (!name) {
      imageCounter += 1;
      const ext = isImageFile(file) ? 'png' : 'bin';
      name = `image-${ts}-${imageCounter}.${ext}`;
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
    out.push(name === file.name ? file : new File([file], name, { type: file.type, lastModified: file.lastModified }));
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
