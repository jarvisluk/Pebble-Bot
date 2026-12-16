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

export function base64ToUint8Array(b64: string): Uint8Array {
  const clean = b64.replace(/^data:[^;]+;base64,/, '').replace(/\s+/g, '');
  if (typeof atob === 'function') {
    const bin = atob(clean);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) {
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
  if (typeof btoa === 'function') {
    let bin = '';
    const chunkSize = 0x8000;
    for (let i = 0; i < bytes.length; i += chunkSize) {
      bin += String.fromCharCode(...bytes.subarray(i, i + chunkSize));
    }
    return btoa(bin);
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
