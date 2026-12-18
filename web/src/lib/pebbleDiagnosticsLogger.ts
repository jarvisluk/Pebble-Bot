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

function hasOwnKeys(obj: Record<string, string>): boolean {
  for (const key in obj) {
    if (Object.prototype.hasOwnProperty.call(obj, key)) return true;
  }
  return false;
}

function isPersistableEntry(entry: DiagLogEntry): boolean {
  const rawLvl = entry.level || '';
  const rawCat = entry.category || '';
  if (
    rawLvl === 'warn' ||
    rawLvl === 'error' ||
    rawLvl === 'crash' ||
    rawCat === 'crash'
  ) {
    return true;
  }
  if (
    (rawLvl === 'info' || rawLvl === 'debug' || rawLvl === 'trace') &&
    rawCat.length > 0 &&
    rawCat.charCodeAt(0) !== 67 && // 'C'
    rawCat.charCodeAt(0) !== 99    // 'c'
  ) {
    return false;
  }
  const lvl = rawLvl.toLowerCase();
  const cat = rawCat.toLowerCase();
  return lvl === 'warn' || lvl === 'error' || lvl === 'crash' || cat === 'crash';
}

export class WebDiagnosticsLogger {
  private ring: DiagLogEntry[] = [];
  private ringHead = 0;
  private pending: DiagLogEntry[] = [];
  private pendingHead = 0;
  private seq = 0;
  private timer: number | null = null;
  private persistTimer: number | null = null;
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

  private get ringLength(): number {
    return this.ring.length - this.ringHead;
  }

  private get pendingLength(): number {
    return this.pending.length - this.pendingHead;
  }

  private pushRing(entry: DiagLogEntry): void {
    this.ring.push(entry);
    if (this.ringLength > MAX_RING) {
      this.ringHead += this.ringLength - MAX_RING;
      if (this.ringHead >= MAX_RING) {
        this.ring = this.ring.slice(this.ringHead);
        this.ringHead = 0;
      }
    }
  }

  private pushPending(entry: DiagLogEntry): void {
    this.pending.push(entry);
    if (this.pendingLength > MAX_PENDING) {
      this.pendingHead += this.pendingLength - MAX_PENDING;
      if (this.pendingHead >= MAX_PENDING) {
        this.pending = this.pending.slice(this.pendingHead);
        this.pendingHead = 0;
      }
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
        this.pushRing(entry);
        this.pushPending(entry);
      }
    } catch {
      // ignore corrupted storage
    }
  }

  private schedulePersistPending(): void {
    if (this.persistTimer !== null) return;
    if (typeof window === 'undefined' || typeof window.setTimeout !== 'function') {
      this.persistPending();
      return;
    }
    this.persistTimer = window.setTimeout(() => {
      this.persistTimer = null;
      this.persistPending();
    }, 150);
  }

  private persistPending(): void {
    if (this.persistTimer !== null && typeof window !== 'undefined' && typeof window.clearTimeout === 'function') {
      window.clearTimeout(this.persistTimer);
      this.persistTimer = null;
    }
    try {
      const toSave: DiagLogEntry[] = [];
      for (let i = this.pending.length - 1; i >= this.pendingHead && toSave.length < MAX_PERSISTED_PENDING; i--) {
        const entry = this.pending[i];
        if (isPersistableEntry(entry)) {
          toSave.push(entry);
        }
      }
      if (toSave.length === 0) {
        window.localStorage.removeItem?.(this.storageKey);
      } else {
        toSave.reverse();
        window.localStorage.setItem(this.storageKey, JSON.stringify(toSave));
      }
    } catch {
      // ignore storage quota or unavailability
    }
  }

  setUploadEnabled(enabled: boolean): void {
    this.uploadEnabled = enabled;
    if (enabled && this.pendingLength > 0) {
      this.scheduleFlush(800);
    }
  }

  getLocalEntries(): DiagLogEntry[] {
    return this.ringHead === 0 ? [...this.ring] : this.ring.slice(this.ringHead);
  }

  clearLocal(): void {
    this.ring = [];
    this.ringHead = 0;
    this.pending = [];
    this.pendingHead = 0;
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
      fields: fields && hasOwnKeys(fields) ? fields : undefined,
    };
    this.pushRing(entry);
    this.pushPending(entry);
    if (isPersistableEntry(entry)) {
      if (entry.level === 'crash' || entry.category === 'crash') {
        this.persistPending();
      } else {
        this.schedulePersistPending();
      }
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
    const fromPending = this.pendingLength > 0;
    let batch: DiagLogEntry[];
    if (fromPending) {
      const count = Math.min(this.pendingLength, MAX_UPLOAD_BATCH);
      batch = this.pending.slice(this.pendingHead, this.pendingHead + count);
      this.pendingHead += count;
      if (this.pendingHead === this.pending.length) {
        this.pending = [];
        this.pendingHead = 0;
      } else if (this.pendingHead >= MAX_PENDING) {
        this.pending = this.pending.slice(this.pendingHead);
        this.pendingHead = 0;
      }
    } else if (includeRecentIfEmpty) {
      const take = Math.min(this.ringLength, 60);
      batch = this.ring.slice(this.ring.length - take);
    } else {
      batch = [];
    }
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
        const rest = this.pendingHead === 0 ? this.pending : this.pending.slice(this.pendingHead);
        const merged = [...batch, ...rest];
        this.pending = merged.length > MAX_PENDING ? merged.slice(-MAX_PENDING) : merged;
        this.pendingHead = 0;
        this.persistPending();
      }
      return 0;
    } finally {
      this.flushing = false;
      if (succeeded && this.pendingLength > 0) {
        this.scheduleFlush(400);
      }
    }
  }

  flushOnPageHide(): void {
    this.persistPending();
    if (!this.uploadEnabled || this.pendingLength === 0 || typeof fetch !== 'function') return;
    const take = Math.min(this.pendingLength, 40);
    const entries = this.pending.slice(this.pending.length - take);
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
            const drop = Math.min(this.pendingLength, entries.length);
            this.pendingHead += drop;
            if (this.pendingHead === this.pending.length) {
              this.pending = [];
              this.pendingHead = 0;
            }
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
