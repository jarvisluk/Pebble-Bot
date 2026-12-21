const IMAGE_EXTENSIONS = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'svg', 'avif', 'heic', 'heif']); const MIME_TO_EXT: Record<string, string> = { 'image/png': 'png', 'image/jpeg': 'jpg', 'image/jpg': 'jpg', 'image/gif': 'gif', 'image/webp': 'webp', 'image/bmp': 'bmp', 'image/svg+xml': 'svg', 'image/avif': 'avif', 'image/heic': 'heic', 'image/heif': 'heif', 'application/pdf': 'pdf', 'text/plain': 'txt' }; export function isImageFile(file: File): boolean { if (file.type && file.type.startsWith('image/')) return true; const name = file.name || ''; const dot = name.lastIndexOf('.'); if (dot < 0 || dot === name.length - 1) return false; return IMAGE_EXTENSIONS.has(name.slice(dot + 1).toLowerCase()); }
export function hasTransferFiles(dt: DataTransfer | null | undefined): boolean { if (!dt) return false; const rawTypes = dt.types as unknown; if (rawTypes) { if (typeof (rawTypes as { contains?: (s: string) => boolean; }).contains === 'function') { if ((rawTypes as { contains: (s: string) => boolean; }).contains('Files')) return true; } try { const arr = Array.from(rawTypes as ArrayLike<string>); if (arr.includes('Files') || arr.includes('public.file-url') || arr.includes('application/x-moz-file')) { return true; } } catch {} } if (dt.items) { for (let i = 0; i < dt.items.length; i++) { if (dt.items[i]?.kind === 'file') return true; } } return Boolean(dt.files && dt.files.length > 0); }
export function isEditableTarget(el: EventTarget | null): boolean { if (!el || typeof el !== 'object') return false; const node = el as HTMLElement; const tag = typeof node.tagName === 'string' ? node.tagName.toUpperCase() : ''; if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true; if (node.isContentEditable) return true; if (typeof node.closest === 'function') { if (node.closest('[contenteditable="true"], [contenteditable=""], .dlg-wrap.open, .img-lightbox')) { return true; } } return false; } function filesFromDataTransferItems(items: DataTransferItemList | null | undefined): File[] { if (!items) return []; const out: File[] = []; for (let i = 0; i < items.length; i++) { const item = items[i]; if (item.kind !== 'file') continue; const file = item.getAsFile?.(); if (file) out.push(file); } return out; } function filesFromDataTransferFiles(files: FileList | null | undefined): File[] { return files ? Array.from(files) : []; }
function extractDataTransferFiles(dt: DataTransfer | null | undefined): File[] { if (!dt) return []; const fromItems = filesFromDataTransferItems(dt.items); if (fromItems.length > 0) return fromItems; return filesFromDataTransferFiles(dt.files); } function fileKey(file: File): string { return `${file.name}\u0000${file.size}\u0000${file.lastModified ?? 0}`; } function extensionForBlob(file: File): string {
  const raw = file.type;
  if (!raw) return 'bin';
  const direct = MIME_TO_EXT[raw];
  if (direct !== undefined) return direct;
  const semi = raw.indexOf(';');
  const mime = (semi >= 0 ? raw.slice(0, semi) : raw).toLowerCase().trim();
  if (mime && MIME_TO_EXT[mime]) return MIME_TO_EXT[mime];
  if (mime.startsWith('image/')) {
    const sub = mime.slice('image/'.length).replace(/[^a-z0-9]/g, '');
    if (sub) return sub;
    return 'png';
  }
  return 'bin';
}
export function dedupeAndNameFiles(files: File[]): File[] {
  const len = files.length;
  if (len === 0) return [];
  const seen = new Set<string>();
  const usedNames = new Set<string>();
  const nextSuffix = new Map<string, number>();
  const out: File[] = [];
  const ts = Date.now();
  let unnamedCounter = 0;
  for (let i = 0; i < len; i += 1) {
    const file = files[i];
    const origName = file.name;
    const key = origName ? fileKey(file) : `blob\u0000${out.length + unnamedCounter}`;
    if (seen.has(key)) continue;
    seen.add(key);
    let name = origName || '';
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
      const stemKey = `${base}\u0000${ext}`;
      let n = nextSuffix.get(stemKey) ?? 2;
      let candidate = `${base}-${n}${ext}`;
      while (usedNames.has(candidate)) {
        n += 1;
        candidate = `${base}-${n}${ext}`;
      }
      nextSuffix.set(stemKey, n + 1);
      name = candidate;
    }
    usedNames.add(name);
    out.push(name === origName ? file : new File([file], name, { type: file.type, lastModified: file.lastModified }));
  }
  return out;
}
export function extractClipboardFiles(e: ClipboardEvent): File[] { const dt = e.clipboardData; if (!dt) return []; return dedupeAndNameFiles(extractDataTransferFiles(dt)); } export function extractDroppedFiles(e: DragEvent): File[] { const dt = e.dataTransfer; if (!dt) return []; if (dt.files && dt.files.length > 0) return dedupeAndNameFiles(filesFromDataTransferFiles(dt.files)); return dedupeAndNameFiles(extractDataTransferFiles(dt)); } interface WebkitEntryLike { isFile: boolean; isDirectory: boolean; name: string; file?: (cb: (f: File) => void, err?: (e: unknown) => void) => void; createReader?: () => { readEntries: (cb: (entries: WebkitEntryLike[]) => void, err?: (e: unknown) => void) => void; }; } const MAX_DROPPED_FOLDER_FILES = 50;
async function collectEntryFiles(entry: WebkitEntryLike, prefix: string, out: File[]): Promise<void> { if (out.length >= MAX_DROPPED_FOLDER_FILES) return; if (entry.isFile && typeof entry.file === 'function') { const file = await new Promise<File | null>((resolve) => { entry.file!((f) => resolve(f), () => resolve(null)); }); if (!file) return; const relName = prefix ? `${prefix}__${file.name}` : file.name; out.push(relName === file.name ? file : new File([file], relName, { type: file.type, lastModified: file.lastModified })); return; } if (entry.isDirectory && typeof entry.createReader === 'function') { const reader = entry.createReader(); const nextPrefix = prefix ? `${prefix}__${entry.name}` : entry.name; while (out.length < MAX_DROPPED_FOLDER_FILES) { const batch = await new Promise<WebkitEntryLike[]>((resolve) => { reader.readEntries((entries) => resolve(entries || []), () => resolve([])); }); if (batch.length === 0) break; for (const child of batch) { if (out.length >= MAX_DROPPED_FOLDER_FILES) break; await collectEntryFiles(child, nextPrefix, out); } } } }
export async function extractDroppedFilesAsync(e: DragEvent): Promise<File[]> { const dt = e.dataTransfer; if (!dt) return []; if (dt.items && dt.items.length > 0) { const entries: WebkitEntryLike[] = []; let hasDirectory = false; for (let i = 0; i < dt.items.length; i++) { const item = dt.items[i] as DataTransferItem & { webkitGetAsEntry?: () => WebkitEntryLike | null; }; if (item.kind !== 'file') continue; const entry = typeof item.webkitGetAsEntry === 'function' ? item.webkitGetAsEntry() : null; if (entry) { if (entry.isDirectory) hasDirectory = true; entries.push(entry); } } if (hasDirectory && entries.length > 0) { const collected: File[] = []; for (const entry of entries) { await collectEntryFiles(entry, '', collected); } if (collected.length > 0) { return dedupeAndNameFiles(collected); } } } return extractDroppedFiles(e); }
