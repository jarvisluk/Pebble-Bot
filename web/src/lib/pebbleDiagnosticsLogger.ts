// GENERATED FROM pebble-kit/sdk/web/diagnosticsLogger.ts
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-diaglog.sh to update.

export interface DiagLogEntry {
  seq: number;
  ts: number;
  level: string;
  source: string;
  sourceId?: string;
  sourceName?: string;
  category: string;
  message: string;
  fields?: Record<string, string>;
}

export interface DiagLogSourceSummary {
  source: string;
  sourceId?: string;
  sourceName?: string;
  count: number;
  lastTs: number;
  errorCount?: number;
}

export interface DiagLogsResponse {
  entries: DiagLogEntry[];
  latestSeq: number;
  sources: DiagLogSourceSummary[];
  total?: number;
  enabled?: boolean;
}

export interface DiagLogUploadPayload {
  source: string;
  sourceId: string;
  sourceName: string;
  entries: DiagLogEntry[];
}

export interface DiagLogTransport {
  endpoint?: string;
  storageKey?: string;
  uploadBatch: (payload: DiagLogUploadPayload) => Promise<{ accepted?: number }>;
  getKeepaliveHeaders?: (source: string, sourceId: string) => Record<string, string>;
}

export const APP_BOOT_PERF_MS = typeof performance !== 'undefined' ? performance.now() : 0;

const MAX_RING = 500;
const MAX_PENDING = 200;
const MAX_UPLOAD_BATCH = 80;
const MAX_PERSISTED_PENDING = 50;
const MAX_KEEPALIVE_BYTES = 48 * 1024;
const DEVICE_ID_KEY = 'pebble.diag.web_device_id';
export const PENDING_STORAGE_KEY = 'pebble.diag.pending_v1';

function resolveWebSourceId(): string {
  try {
    const saved = window.localStorage.getItem(DEVICE_ID_KEY);
    if (saved) return saved;
    const fresh = `web-${Math.random().toString(36).slice(2, 10)}`;
    window.localStorage.setItem(DEVICE_ID_KEY, fresh);
    return fresh;
  } catch {
    return 'web-browser';
  }
}

function resolveWebSourceName(): string {
  try {
    const ua = navigator.userAgent || '';
    if (ua.includes('Edg/')) return 'Edge';
    if (ua.includes('Chrome/')) return 'Chrome';
    if (ua.includes('Safari/')) return 'Safari';
    if (ua.includes('Firefox/')) return 'Firefox';
    return 'Web';
  } catch {
    return 'Web';
  }
}

function isPersistableEntry(entry: DiagLogEntry): boolean {
  const lvl = (entry.level || '').toLowerCase();
  const cat = (entry.category || '').toLowerCase();
  return lvl === 'warn' || lvl === 'error' || lvl === 'crash' || cat === 'crash';
}

export class WebDiagnosticsLogger {
  private ring: DiagLogEntry[] = [];
  private pending: DiagLogEntry[] = [];
  private seq = 0;
  private timer: number | null = null;
  private flushing = false;
  private uploadEnabled = false;
  private readonly transport: DiagLogTransport;
  private readonly endpoint: string;
  private readonly storageKey: string;
  readonly source = 'web';
  readonly sourceId = resolveWebSourceId();
  readonly sourceName = resolveWebSourceName();

  constructor(transport?: DiagLogTransport) {
    this.endpoint = transport?.endpoint || '/api/debug/logs';
    this.storageKey = transport?.storageKey || PENDING_STORAGE_KEY;
    this.transport = transport || {
      uploadBatch: async (payload) => {
        const res = await fetch(this.endpoint, {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            'X-Pebble-Client': payload.source,
            'X-Pebble-Client-Id': payload.sourceId,
          },
          body: JSON.stringify(payload),
        });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        return (await res.json().catch(() => ({}))) as { accepted?: number };
      },
    };
    this.restorePersistedPending();
    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      window.addEventListener('pagehide', () => {
        this.flushOnPageHide();
      });
    }
  }

  private restorePersistedPending(): void {
    try {
      const raw = window.localStorage.getItem(this.storageKey);
      if (!raw) return;
      const parsed = JSON.parse(raw);
      if (!Array.isArray(parsed)) return;
      for (const item of parsed.slice(-MAX_PERSISTED_PENDING)) {
        if (!item || typeof item !== 'object') continue;
        const rec = item as Partial<DiagLogEntry>;
        if (typeof rec.message !== 'string' || !rec.message.trim()) continue;
        this.seq += 1;
        const fields: Record<string, string> = {
          ...(rec.fields && typeof rec.fields === 'object' ? rec.fields : {}),
          prevSession: 'true',
        };
        const entry: DiagLogEntry = {
          seq: this.seq,
          ts: typeof rec.ts === 'number' && Number.isFinite(rec.ts) ? rec.ts : Date.now(),
          level: typeof rec.level === 'string' && rec.level ? rec.level.toLowerCase() : 'error',
          source: typeof rec.source === 'string' && rec.source ? rec.source : this.source,
          sourceId: typeof rec.sourceId === 'string' && rec.sourceId ? rec.sourceId : this.sourceId,
          sourceName: typeof rec.sourceName === 'string' && rec.sourceName ? rec.sourceName : this.sourceName,
          category: typeof rec.category === 'string' && rec.category ? rec.category.toLowerCase() : 'general',
          message: rec.message.trim().slice(0, 600),
          fields,
        };
        this.ring.push(entry);
        this.pending.push(entry);
      }
      if (this.ring.length > MAX_RING) {
        this.ring.splice(0, this.ring.length - MAX_RING);
      }
      if (this.pending.length > MAX_PENDING) {
        this.pending.splice(0, this.pending.length - MAX_PENDING);
      }
    } catch {
      // ignore corrupted storage
    }
  }

  private persistPending(): void {
    try {
      const toSave = this.pending.filter(isPersistableEntry).slice(-MAX_PERSISTED_PENDING);
      if (toSave.length === 0) {
        window.localStorage.removeItem?.(this.storageKey);
      } else {
        window.localStorage.setItem(this.storageKey, JSON.stringify(toSave));
      }
    } catch {
      // ignore storage quota or unavailability
    }
  }

  setUploadEnabled(enabled: boolean): void {
    this.uploadEnabled = enabled;
    if (enabled && this.pending.length > 0) {
      this.scheduleFlush(800);
    }
  }

  getLocalEntries(): DiagLogEntry[] {
    return [...this.ring];
  }

  clearLocal(): void {
    this.ring = [];
    this.pending = [];
    this.persistPending();
  }

  log(level: string, category: string, message: string, fields?: Record<string, string>): void {
    const clean = message.trim();
    if (!clean) return;
    this.seq += 1;
    const entry: DiagLogEntry = {
      seq: this.seq,
      ts: Date.now(),
      level: level.toLowerCase(),
      source: this.source,
      sourceId: this.sourceId,
      sourceName: this.sourceName,
      category: category.toLowerCase(),
      message: clean.slice(0, 600),
      fields: fields && Object.keys(fields).length > 0 ? fields : undefined,
    };
    this.ring.push(entry);
    if (this.ring.length > MAX_RING) {
      this.ring.splice(0, this.ring.length - MAX_RING);
    }
    this.pending.push(entry);
    if (this.pending.length > MAX_PENDING) {
      this.pending.splice(0, this.pending.length - MAX_PENDING);
    }
    if (isPersistableEntry(entry)) {
      this.persistPending();
    }
    const urgent = entry.level === 'error' || entry.level === 'warn';
    this.scheduleFlush(urgent ? 1000 : 4000);
  }

  async flushNow(includeRecentIfEmpty = false): Promise<number> {
    if (!this.uploadEnabled || this.flushing) return 0;
    if (this.timer !== null) {
      window.clearTimeout(this.timer);
      this.timer = null;
    }
    const fromPending = this.pending.length > 0;
    const batch = fromPending
      ? this.pending.splice(0, MAX_UPLOAD_BATCH)
      : (includeRecentIfEmpty ? this.ring.slice(-60) : []);
    if (batch.length === 0) return 0;
    this.flushing = true;
    let succeeded = false;
    try {
      const resp = await this.transport.uploadBatch({
        source: this.source,
        sourceId: this.sourceId,
        sourceName: this.sourceName,
        entries: batch,
      });
      succeeded = true;
      if (fromPending) {
        this.persistPending();
      }
      return resp.accepted ?? batch.length;
    } catch {
      if (fromPending) {
        this.pending = [...batch, ...this.pending].slice(-MAX_PENDING);
        this.persistPending();
      }
      return 0;
    } finally {
      this.flushing = false;
      if (succeeded && this.pending.length > 0) {
        this.scheduleFlush(400);
      }
    }
  }

  flushOnPageHide(): void {
    this.persistPending();
    if (!this.uploadEnabled || this.pending.length === 0 || typeof fetch !== 'function') return;
    const entries = this.pending.slice(-40);
    let payload = JSON.stringify({
      source: this.source,
      sourceId: this.sourceId,
      sourceName: this.sourceName,
      entries,
    });
    if (payload.length > MAX_KEEPALIVE_BYTES) {
      const trimmed = entries.slice(-15);
      payload = JSON.stringify({
        source: this.source,
        sourceId: this.sourceId,
        sourceName: this.sourceName,
        entries: trimmed,
      });
    }
    if (payload.length > MAX_KEEPALIVE_BYTES) return;
    const baseHeaders: Record<string, string> = {
      'Content-Type': 'application/json',
      'X-Pebble-Client': this.source,
      'X-Pebble-Client-Id': this.sourceId,
    };
    const headers = this.transport.getKeepaliveHeaders
      ? { ...baseHeaders, ...this.transport.getKeepaliveHeaders(this.source, this.sourceId) }
      : baseHeaders;
    try {
      void fetch(this.endpoint, {
        method: 'POST',
        keepalive: true,
        headers,
        body: payload,
      })
        .then((res) => {
          if (res.ok) {
            this.pending.splice(0, Math.min(this.pending.length, entries.length));
            this.persistPending();
          }
        })
        .catch(() => {});
    } catch {
      // ignore pagehide transport errors
    }
  }

  private scheduleFlush(delayMs: number): void {
    if (!this.uploadEnabled) return;
    if (this.timer !== null && delayMs > 1500) return;
    if (this.timer !== null) {
      window.clearTimeout(this.timer);
    }
    this.timer = window.setTimeout(() => {
      this.timer = null;
      void this.flushNow(false);
    }, delayMs);
  }
}
