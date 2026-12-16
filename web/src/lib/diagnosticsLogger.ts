import { api, CLIENT_PROTOCOL, setApiErrorReporter } from './api.ts';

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
  readonly source = 'web';
  readonly sourceId = resolveWebSourceId();
  readonly sourceName = resolveWebSourceName();

  constructor() {
    this.restorePersistedPending();
    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      window.addEventListener('pagehide', () => {
        this.flushOnPageHide();
      });
    }
  }

  private restorePersistedPending(): void {
    try {
      const raw = window.localStorage.getItem(PENDING_STORAGE_KEY);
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
        window.localStorage.removeItem?.(PENDING_STORAGE_KEY);
      } else {
        window.localStorage.setItem(PENDING_STORAGE_KEY, JSON.stringify(toSave));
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
      const resp = await api<{ accepted?: number }>('/api/debug/logs', {
        method: 'POST',
        body: {
          source: this.source,
          sourceId: this.sourceId,
          sourceName: this.sourceName,
          entries: batch,
        },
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
    try {
      void fetch('/api/debug/logs', {
        method: 'POST',
        keepalive: true,
        headers: {
          'Content-Type': 'application/json',
          'X-Pebble-Protocol': String(CLIENT_PROTOCOL),
          'X-Pebble-Client': 'web',
        },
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

export const diagLogger = new WebDiagnosticsLogger();

setApiErrorReporter((level, message, fields) => {
  diagLogger.log(level, 'api', message, fields);
});

export async function fetchDebugLogs(opts: {
  source?: string;
  level?: string;
  query?: string;
  limit?: number;
}): Promise<DiagLogsResponse> {
  const qs = new URLSearchParams();
  qs.set('limit', String(Math.max(1, Math.min(1000, opts.limit ?? 250))));
  qs.set('scope', 'mesh');
  if (opts.source && opts.source !== 'all') qs.set('source', opts.source);
  if (opts.level && opts.level !== 'all') qs.set('level', opts.level);
  if (opts.query?.trim()) qs.set('q', opts.query.trim());
  return api<DiagLogsResponse>(`/api/debug/logs?${qs.toString()}`);
}

export async function clearDebugLogs(): Promise<void> {
  await api('/api/debug/logs?scope=mesh', { method: 'DELETE' });
}
