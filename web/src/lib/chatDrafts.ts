import type { PendingAttachment } from '../types';

const STORAGE_PREFIX = 'pebble.chatDrafts.v1.';
const MAX_PERSISTED_DRAFTS = 100;
const EMPTY_ATTACHMENTS: PendingAttachment[] = [];

export function botDraftKey(botId?: string | null): string | null {
  const id = (botId ?? '').trim();
  return id ? `bot:${id}` : null;
}

export function taskDraftKey(taskId?: string | null): string | null {
  const id = (taskId ?? '').trim();
  return id ? `task:${id}` : null;
}

export function rippleDraftKey(rippleId?: string | null): string | null {
  const id = (rippleId ?? '').trim();
  return id ? `ripple:${id}` : null;
}

export interface StorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

function defaultStorage(): StorageLike | null {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      return window.localStorage;
    }
  } catch {
  }
  return null;
}

function defaultScope(): string {
  try {
    if (typeof window !== 'undefined' && window.location?.origin) {
      return window.location.origin;
    }
  } catch {
  }
  return 'default';
}

export class ChatDraftStore {
  private readonly texts = new Map<string, string>();
  private readonly attachments = new Map<string, PendingAttachment[]>();
  private readonly listeners = new Map<string, Set<() => void>>();
  private readonly storageKey: string;
  private readonly storage: StorageLike | null;
  private persistTimer: ReturnType<typeof setTimeout> | null = null;
  private readonly persistDelayMs: number;

  constructor(opts?: { scope?: string; storage?: StorageLike | null; persistDelayMs?: number }) {
    const scope = (opts?.scope ?? defaultScope()).trim() || 'default';
    this.storageKey = `${STORAGE_PREFIX}${scope}`;
    this.storage = opts?.storage !== undefined ? opts.storage : defaultStorage();
    this.persistDelayMs = opts?.persistDelayMs ?? 150;
    this.hydrate();
  }

  private hydrate(): void {
    if (!this.storage) return;
    try {
      const raw = this.storage.getItem(this.storageKey);
      if (!raw) return;
      const parsed = JSON.parse(raw) as unknown;
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return;
      for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
        if (typeof k === 'string' && typeof v === 'string' && v.length > 0) {
          this.texts.set(k, v);
        }
      }
    } catch {
    }
  }

  private schedulePersist(): void {
    if (!this.storage) return;
    if (this.persistDelayMs <= 0) {
      this.flushPersist();
      return;
    }
    if (this.persistTimer !== null) {
      clearTimeout(this.persistTimer);
    }
    this.persistTimer = setTimeout(() => {
      this.persistTimer = null;
      this.flushPersist();
    }, this.persistDelayMs);
  }

  flushPersist(): void {
    if (!this.storage) return;
    if (this.persistTimer !== null) {
      clearTimeout(this.persistTimer);
      this.persistTimer = null;
    }
    try {
      if (this.texts.size === 0) {
        this.storage.removeItem(this.storageKey);
        return;
      }
      const entries = Array.from(this.texts.entries());
      const trimmed =
        entries.length > MAX_PERSISTED_DRAFTS
          ? entries.slice(entries.length - MAX_PERSISTED_DRAFTS)
          : entries;
      const obj: Record<string, string> = {};
      for (const [k, v] of trimmed) {
        obj[k] = v;
      }
      this.storage.setItem(this.storageKey, JSON.stringify(obj));
    } catch {
    }
  }

  private notify(key: string): void {
    const set = this.listeners.get(key);
    if (!set) return;
    for (const fn of set) {
      fn();
    }
  }

  subscribe(key: string | null, listener: () => void): () => void {
    if (!key) return () => {};
    let set = this.listeners.get(key);
    if (!set) {
      set = new Set();
      this.listeners.set(key, set);
    }
    set.add(listener);
    return () => {
      const current = this.listeners.get(key);
      if (!current) return;
      current.delete(listener);
      if (current.size === 0) {
        this.listeners.delete(key);
      }
    };
  }

  getText(key: string | null): string {
    if (!key) return '';
    return this.texts.get(key) ?? '';
  }

  setText(key: string | null, next: string | ((prev: string) => string)): void {
    if (!key) return;
    const prev = this.texts.get(key) ?? '';
    const value = typeof next === 'function' ? next(prev) : next;
    if (value === prev) return;
    if (value.length === 0) {
      this.texts.delete(key);
    } else {
      this.texts.delete(key);
      this.texts.set(key, value);
    }
    this.schedulePersist();
    this.notify(key);
  }

  getAttachments(key: string | null): PendingAttachment[] {
    if (!key) return EMPTY_ATTACHMENTS;
    return this.attachments.get(key) ?? EMPTY_ATTACHMENTS;
  }

  setAttachments(
    key: string | null,
    next: PendingAttachment[] | ((prev: PendingAttachment[]) => PendingAttachment[])
  ): void {
    if (!key) return;
    const prev = this.attachments.get(key) ?? EMPTY_ATTACHMENTS;
    const value = typeof next === 'function' ? next(prev) : next;
    if (value === prev) return;
    if (value.length === 0) {
      this.attachments.delete(key);
    } else {
      this.attachments.set(key, value);
    }
    this.notify(key);
  }

  clear(key: string | null): void {
    if (!key) return;
    const hadText = this.texts.delete(key);
    const hadAtt = this.attachments.delete(key);
    if (hadText) this.schedulePersist();
    if (hadText || hadAtt) this.notify(key);
  }
}

export const chatDraftStore = new ChatDraftStore();
