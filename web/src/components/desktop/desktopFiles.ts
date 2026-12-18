export interface DesktopTransferFile {
  name: string;
  size?: number;
  modTime?: string;
  path?: string;
  isDir?: boolean;
}

export function buildDesktopFileUploadUrl(target: string, proto = 2): string {
  const params = new URLSearchParams({ target, proto: String(proto) });
  return `/api/desktop/v2/files/upload?${params.toString()}`;
}

export function buildDesktopFileListUrl(target: string, proto = 2): string {
  const params = new URLSearchParams({ target, proto: String(proto) });
  return `/api/desktop/v2/files/list?${params.toString()}`;
}

export function buildDesktopFileDownloadUrl(target: string, name: string, proto = 2): string {
  const params = new URLSearchParams({ target, name, proto: String(proto) });
  return `/api/desktop/v2/files/download?${params.toString()}`;
}

export function buildDesktopScreenshotFilename(now: Date = new Date()): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  const stamp = [
    now.getFullYear(),
    pad(now.getMonth() + 1),
    pad(now.getDate()),
  ].join('') + '-' + [pad(now.getHours()), pad(now.getMinutes()), pad(now.getSeconds())].join('');
  return `pebble-desktop-${stamp}.png`;
}

export function formatFileSize(bytes?: number): string {
  if (typeof bytes !== 'number' || !Number.isFinite(bytes) || bytes < 0) return '—';
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

const DATA_URI_BASE64_RE = /^data:[^;]+;base64,/;
const BASE64_WS_RE = /\s+/g;

type Uint8ArrayWithBase64Ctor = Uint8ArrayConstructor & {
  fromBase64?: (b64: string) => Uint8Array;
};

type Uint8ArrayWithToBase64 = Uint8Array & {
  toBase64?: () => string;
};

function stripBase64Prefix(b64: string): string {
  if (b64.length > 5 && b64.charCodeAt(0) === 100 && b64.startsWith('data:')) {
    return b64.replace(DATA_URI_BASE64_RE, '');
  }
  return b64;
}

export function base64ToUint8Array(b64: string): Uint8Array {
  if (!b64) return new Uint8Array(0);
  const stripped = stripBase64Prefix(b64);
  if (!stripped) return new Uint8Array(0);
  const fromBase64 = (Uint8Array as Uint8ArrayWithBase64Ctor).fromBase64;
  if (typeof fromBase64 === 'function') {
    try {
      return fromBase64(stripped);
    } catch {
      // Fall back to regex-cleaned atob / Buffer for non-canonical padding or non-ASCII whitespace
    }
  }
  const clean = stripped.replace(BASE64_WS_RE, '');
  if (!clean) return new Uint8Array(0);
  if (typeof atob === 'function') {
    const bin = atob(clean);
    const len = bin.length;
    const out = new Uint8Array(len);
    for (let i = 0; i < len; i += 1) {
      out[i] = bin.charCodeAt(i);
    }
    return out;
  }
  // Fallback for environments without global atob
  const bufCtor = (globalThis as { Buffer?: { from: (s: string, enc: string) => Uint8Array } }).Buffer;
  if (bufCtor) {
    return new Uint8Array(bufCtor.from(clean, 'base64'));
  }
  return new Uint8Array(0);
}

export function uint8ArrayToBase64(bytes: Uint8Array): string {
  const len = bytes.length;
  if (len === 0) return '';
  const nativeToBase64 = (bytes as Uint8ArrayWithToBase64).toBase64;
  if (typeof nativeToBase64 === 'function') {
    return nativeToBase64.call(bytes);
  }
  if (typeof btoa === 'function') {
    const chunkSize = 0x8000;
    if (len <= chunkSize) {
      return btoa(String.fromCharCode.apply(null, bytes as unknown as number[]));
    }
    const parts: string[] = [];
    for (let i = 0; i < len; i += chunkSize) {
      parts.push(
        String.fromCharCode.apply(
          null,
          bytes.subarray(i, Math.min(i + chunkSize, len)) as unknown as number[]
        )
      );
    }
    return btoa(parts.join(''));
  }
  const bufCtor = (globalThis as { Buffer?: { from: (b: Uint8Array) => { toString: (enc: string) => string } } }).Buffer;
  if (bufCtor) {
    return bufCtor.from(bytes).toString('base64');
  }
  return '';
}

export async function blobToBase64(blob: Blob): Promise<string> {
  const buf = await blob.arrayBuffer();
  return uint8ArrayToBase64(new Uint8Array(buf));
}

export async function listDesktopFiles(target: string): Promise<DesktopTransferFile[]> {
  const res = await fetch(buildDesktopFileListUrl(target), {
    method: 'GET',
    headers: { 'X-Pebble-Protocol': '2', 'X-Pebble-Client': 'web' },
  });
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    try {
      const data = (await res.json()) as { error?: string };
      if (data?.error) msg = data.error;
    } catch {}
    throw new Error(msg);
  }
  const data = (await res.json()) as { files?: DesktopTransferFile[]; items?: DesktopTransferFile[] };
  const list = Array.isArray(data.files) ? data.files : Array.isArray(data.items) ? data.items : [];
  return list.filter((f): f is DesktopTransferFile => Boolean(f && typeof f.name === 'string'));
}

export function uploadDesktopFile(
  target: string,
  file: File,
  onProgress?: (pct: number) => void
): Promise<DesktopTransferFile | void> {
  return new Promise((resolve, reject) => {
    const url = buildDesktopFileUploadUrl(target);
    const form = new FormData();
    form.append('file', file, file.name);
    if (typeof XMLHttpRequest !== 'undefined') {
      const xhr = new XMLHttpRequest();
      xhr.open('POST', url, true);
      xhr.setRequestHeader('X-Pebble-Protocol', '2');
      xhr.setRequestHeader('X-Pebble-Client', 'web');
      xhr.upload.onprogress = (ev) => {
        if (ev.lengthComputable && ev.total > 0) {
          onProgress?.(Math.min(100, Math.round((ev.loaded / ev.total) * 100)));
        }
      };
      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          onProgress?.(100);
          try {
            const parsed = JSON.parse(xhr.responseText || '{}') as DesktopTransferFile;
            resolve(parsed);
          } catch {
            resolve();
          }
          return;
        }
        let msg = `HTTP ${xhr.status}`;
        try {
          const parsed = JSON.parse(xhr.responseText || '{}') as { error?: string };
          if (parsed?.error) msg = parsed.error;
        } catch {}
        reject(new Error(msg));
      };
      xhr.onerror = () => reject(new Error('Network error'));
      xhr.send(form);
      return;
    }
    void fetch(url, {
      method: 'POST',
      headers: { 'X-Pebble-Protocol': '2', 'X-Pebble-Client': 'web' },
      body: form,
    })
      .then(async (res) => {
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        onProgress?.(100);
        try {
          resolve((await res.json()) as DesktopTransferFile);
        } catch {
          resolve();
        }
      })
      .catch(reject);
  });
}
