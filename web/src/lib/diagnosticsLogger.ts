import { api } from './api';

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
const DEVICE_ID_KEY = 'pebble.diag.web_device_id';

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

class WebDiagnosticsLogger {
  private ring: DiagLogEntry[] = [];
  private pending: DiagLogEntry[] = [];
  private seq = 0;
  private timer: number | null = null;
  private flushing = false;
  private uploadEnabled = false;
  readonly source = 'web';
  readonly sourceId = resolveWebSourceId();
  readonly sourceName = resolveWebSourceName();

  setUploadEnabled(enabled: boolean): void {
    this.uploadEnabled = enabled;
    if (enabled && this.pending.length > 0) {
      this.scheduleFlush(800);
    }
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
    let batch = fromPending
      ? this.pending.splice(0, this.pending.length)
      : (includeRecentIfEmpty ? this.ring.slice(-60) : []);
    if (batch.length === 0) return 0;
    if (batch.length > 80) {
      batch = batch.slice(-80);
    }
    this.flushing = true;
    try {
      const resp = await api<{ accepted?: number }>('/api/debug/logs', {
        method: 'POST',
        body: JSON.stringify({
          source: this.source,
          sourceId: this.sourceId,
          sourceName: this.sourceName,
          entries: batch,
        }),
      });
      return resp.accepted ?? batch.length;
    } catch {
      if (fromPending) {
        this.pending = [...batch, ...this.pending].slice(-MAX_PENDING);
      }
      return 0;
    } finally {
      this.flushing = false;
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

export async function fetchDebugLogs(opts: {
  source?: string;
  level?: string;
  query?: string;
  limit?: number;
}): Promise<DiagLogsResponse> {
  const qs = new URLSearchParams();
  qs.set('limit', String(Math.max(1, Math.min(1000, opts.limit ?? 250))));
  if (opts.source && opts.source !== 'all') qs.set('source', opts.source);
  if (opts.level && opts.level !== 'all') qs.set('level', opts.level);
  if (opts.query?.trim()) qs.set('q', opts.query.trim());
  return api<DiagLogsResponse>(`/api/debug/logs?${qs.toString()}`);
}

export async function clearDebugLogs(): Promise<void> {
  await api('/api/debug/logs', { method: 'DELETE' });
}
