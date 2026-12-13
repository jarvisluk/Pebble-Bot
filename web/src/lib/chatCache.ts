import type { BotStatus, ChatMessage, ServerInfo } from '../types';
import { isSyntheticLocalMessage, mergeMessageUpdate } from './hubSync.ts';

export const MAX_CACHED_MESSAGES = 200;
export const MAX_CACHED_BOT_ENTRIES = 200;

const DB_NAME = 'pebble-chat-cache';
const DB_VERSION = 1;
const STORE_NAME = 'bots';
const SCOPE_INDEX = 'by_scope';
const BOT_SNAPSHOT_STORAGE_PREFIX = 'pebble.botsSnapshot.v1.';

export interface CachedBotSnapshot {
  version: number;
  origin: string;
  updatedAt: number;
  bots: BotStatus[];
  last: Record<string, ChatMessage>;
}

export function sanitizeCachedBots(bots: BotStatus[]): BotStatus[] {
  if (!Array.isArray(bots)) return [];
  return bots
    .filter((b): b is BotStatus => Boolean(b && typeof b.id === 'string' && b.id))
    .map((b) => ({
      ...b,
      busy: false,
      compacting: false,
      queued: 0,
      liveTurn: undefined,
    }));
}

function resolveSnapshotStorageKey(origin?: string): string {
  const resolved =
    origin ?? (typeof window !== 'undefined' && window.location?.origin ? window.location.origin : 'local');
  return `${BOT_SNAPSHOT_STORAGE_PREFIX}${resolved}`;
}

export function readCachedBotsSnapshot(
  origin?: string,
  storage?: Pick<Storage, 'getItem' | 'removeItem'>
): CachedBotSnapshot | null {
  const store = storage ?? (typeof localStorage !== 'undefined' ? localStorage : undefined);
  if (!store) return null;
  const key = resolveSnapshotStorageKey(origin);
  try {
    const raw = store.getItem(key);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<CachedBotSnapshot>;
    if (parsed.version !== 1 || !Array.isArray(parsed.bots)) {
      store.removeItem(key);
      return null;
    }
    const bots = sanitizeCachedBots(parsed.bots);
    const validIds = new Set(bots.map((b) => b.id));
    const last: Record<string, ChatMessage> = {};
    if (parsed.last && typeof parsed.last === 'object') {
      for (const [bid, msg] of Object.entries(parsed.last)) {
        if (validIds.has(bid) && msg && msg.id && !isSyntheticLocalMessage(msg)) {
          last[bid] = msg;
        }
      }
    }
    return {
      version: 1,
      origin: typeof parsed.origin === 'string' ? parsed.origin : '',
      updatedAt: typeof parsed.updatedAt === 'number' ? parsed.updatedAt : 0,
      bots,
      last,
    };
  } catch {
    try {
      store.removeItem(key);
    } catch {}
    return null;
  }
}

export function writeCachedBotsSnapshot(
  bots: BotStatus[],
  last: Record<string, ChatMessage>,
  origin?: string,
  storage?: Pick<Storage, 'setItem'>
): void {
  const store = storage ?? (typeof localStorage !== 'undefined' ? localStorage : undefined);
  if (!store) return;
  const resolved =
    origin ?? (typeof window !== 'undefined' && window.location?.origin ? window.location.origin : 'local');
  const key = resolveSnapshotStorageKey(resolved);
  const cleanBots = sanitizeCachedBots(bots);
  const validIds = new Set(cleanBots.map((b) => b.id));
  const cleanLast: Record<string, ChatMessage> = {};
  for (const [bid, msg] of Object.entries(last || {})) {
    if (validIds.has(bid) && msg && msg.id && !isSyntheticLocalMessage(msg)) {
      cleanLast[bid] = msg;
    }
  }
  const snap: CachedBotSnapshot = {
    version: 1,
    origin: resolved,
    updatedAt: Date.now(),
    bots: cleanBots,
    last: cleanLast,
  };
  try {
    store.setItem(key, JSON.stringify(snap));
  } catch {}
}

export interface CachedBotHistory {
  key: string;
  scope: string;
  botId: string;
  etag: string;
  messages: ChatMessage[];
  updatedAt: number;
}

export function resolveWebCacheScope(serverInfo?: ServerInfo | null, fallbackOrigin?: string): string {
  const hostId = serverInfo?.hostId?.trim();
  if (hostId) return `hub:${hostId}`;
  const origin =
    fallbackOrigin ?? (typeof window !== 'undefined' && window.location?.origin ? window.location.origin : 'local');
  return `origin:${origin}`;
}

export function makeCacheKey(scope: string, botId: string): string {
  return `${scope}::${botId}`;
}

export function prepareMessagesForCache(
  messages: ChatMessage[],
  limit = MAX_CACHED_MESSAGES
): ChatMessage[] {
  if (!Array.isArray(messages) || messages.length === 0) return [];
  const durable = messages.filter((m) => m && m.id && !isSyntheticLocalMessage(m));
  if (durable.length <= limit) return durable;
  return durable.slice(durable.length - limit);
}

function insertMessageOrdered(list: ChatMessage[], msg: ChatMessage): void {
  if (msg.role === 'context_rotation' && msg.sessionId && (msg.turn ?? 0) === 0) {
    const insertAt = list.findIndex(
      (x) => x.sessionId === msg.sessionId && x.role !== 'context_rotation'
    );
    if (insertAt >= 0) {
      list.splice(insertAt, 0, msg);
      return;
    }
  }
  list.push(msg);
}

export function mergeCachedWithInMemory(
  cached: ChatMessage[],
  inMemory: ChatMessage[]
): { messages: ChatMessage[]; dirty: boolean } {
  if (inMemory.length === 0) {
    return { messages: cached, dirty: false };
  }
  if (cached.length === 0) {
    const dirty = inMemory.some((m) => !isSyntheticLocalMessage(m));
    return { messages: inMemory, dirty };
  }

  const liveById = new Map<string, ChatMessage>();
  for (const m of inMemory) {
    if (m.id) liveById.set(m.id, m);
  }

  let dirty = false;
  const seen = new Set<string>();
  const out: ChatMessage[] = [];

  for (const m of cached) {
    if (m.id) seen.add(m.id);
    const live = m.id ? liveById.get(m.id) : undefined;
    if (live) {
      const merged = mergeMessageUpdate(m, live);
      if (!areMessagesEquivalent(m, merged) && !isSyntheticLocalMessage(merged)) {
        dirty = true;
      }
      out.push(merged);
    } else {
      out.push(m);
    }
  }

  for (const m of inMemory) {
    if (!m.id || seen.has(m.id)) continue;
    seen.add(m.id);
    insertMessageOrdered(out, m);
    if (!isSyntheticLocalMessage(m)) {
      dirty = true;
    }
  }

  return { messages: out, dirty };
}

export function areMessagesEquivalent(a: ChatMessage, b: ChatMessage): boolean {
  if (a === b) return true;
  if (
    a.id !== b.id ||
    a.role !== b.role ||
    a.text !== b.text ||
    a.from !== b.from ||
    a.to !== b.to ||
    a.sessionId !== b.sessionId ||
    a.turn !== b.turn ||
    a.createdAt !== b.createdAt ||
    a.durationMs !== b.durationMs ||
    a.costUsd !== b.costUsd ||
    a.cacheReadTokens !== b.cacheReadTokens ||
    a.cacheWriteTokens !== b.cacheWriteTokens ||
    a.contextTokens !== b.contextTokens ||
    a.cacheHitRate !== b.cacheHitRate
  ) {
    return false;
  }
  const aTools = a.tools || [];
  const bTools = b.tools || [];
  if (aTools.length !== bTools.length) return false;
  for (let i = 0; i < aTools.length; i++) {
    if (aTools[i] !== bTools[i]) return false;
  }
  const aMedia = a.media || [];
  const bMedia = b.media || [];
  if (aMedia.length !== bMedia.length) return false;
  for (let i = 0; i < aMedia.length; i++) {
    if (aMedia[i].id !== bMedia[i].id || aMedia[i].url !== bMedia[i].url) return false;
  }
  if ((a.stage?.id || a.stage?.path || a.stage?.kind) !== (b.stage?.id || b.stage?.path || b.stage?.kind)) {
    return false;
  }
  if (Boolean(a.rotation) !== Boolean(b.rotation)) return false;
  if (a.rotation && b.rotation) {
    if (
      a.rotation.id !== b.rotation.id ||
      a.rotation.actualFirstTurnContextTokens !== b.rotation.actualFirstTurnContextTokens ||
      a.rotation.savedTokens !== b.rotation.savedTokens ||
      a.rotation.completedAt !== b.rotation.completedAt
    ) {
      return false;
    }
  }
  return true;
}

export function areMessageListsEquivalent(a: ChatMessage[], b: ChatMessage[]): boolean {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (!areMessagesEquivalent(a[i], b[i])) return false;
  }
  return true;
}

class IndexedDBChatCache {
  private dbPromise: Promise<IDBDatabase | null> | null = null;

  private open(): Promise<IDBDatabase | null> {
    if (typeof indexedDB === 'undefined') {
      return Promise.resolve(null);
    }
    if (this.dbPromise) return this.dbPromise;
    this.dbPromise = new Promise<IDBDatabase | null>((resolve) => {
      try {
        const req = indexedDB.open(DB_NAME, DB_VERSION);
        req.onupgradeneeded = () => {
          const db = req.result;
          if (!db.objectStoreNames.contains(STORE_NAME)) {
            const store = db.createObjectStore(STORE_NAME, { keyPath: 'key' });
            store.createIndex(SCOPE_INDEX, 'scope', { unique: false });
          }
        };
        req.onsuccess = () => {
          const db = req.result;
          db.onversionchange = () => {
            db.close();
            this.dbPromise = null;
          };
          resolve(db);
        };
        req.onerror = () => {
          this.dbPromise = null;
          resolve(null);
        };
        req.onblocked = () => {
          resolve(null);
        };
      } catch {
        this.dbPromise = null;
        resolve(null);
      }
    });
    return this.dbPromise;
  }

  async readScope(scope: string): Promise<Map<string, CachedBotHistory>> {
    const out = new Map<string, CachedBotHistory>();
    if (!scope) return out;
    const db = await this.open();
    if (!db) return out;
    return new Promise((resolve) => {
      try {
        const tx = db.transaction(STORE_NAME, 'readonly');
        const idx = tx.objectStore(STORE_NAME).index(SCOPE_INDEX);
        const req = idx.getAll(IDBKeyRange.only(scope));
        req.onsuccess = () => {
          const rows = Array.isArray(req.result) ? (req.result as CachedBotHistory[]) : [];
          for (const row of rows) {
            if (row && typeof row.botId === 'string' && Array.isArray(row.messages)) {
              out.set(row.botId, row);
            }
          }
          resolve(out);
        };
        req.onerror = () => resolve(out);
      } catch {
        resolve(out);
      }
    });
  }

  async readBot(scope: string, botId: string): Promise<CachedBotHistory | null> {
    if (!scope || !botId) return null;
    const db = await this.open();
    if (!db) return null;
    return new Promise((resolve) => {
      try {
        const tx = db.transaction(STORE_NAME, 'readonly');
        const req = tx.objectStore(STORE_NAME).get(makeCacheKey(scope, botId));
        req.onsuccess = () => {
          const row = req.result as CachedBotHistory | undefined;
          if (row && typeof row.botId === 'string' && Array.isArray(row.messages)) {
            resolve(row);
          } else {
            resolve(null);
          }
        };
        req.onerror = () => resolve(null);
      } catch {
        resolve(null);
      }
    });
  }

  async writeBot(scope: string, botId: string, messages: ChatMessage[], etag: string): Promise<void> {
    if (!scope || !botId) return;
    const db = await this.open();
    if (!db) return;
    const record: CachedBotHistory = {
      key: makeCacheKey(scope, botId),
      scope,
      botId,
      etag: etag || '',
      messages: prepareMessagesForCache(messages),
      updatedAt: Date.now(),
    };
    await new Promise<void>((resolve) => {
      try {
        const tx = db.transaction(STORE_NAME, 'readwrite');
        const store = tx.objectStore(STORE_NAME);
        store.put(record);
        tx.oncomplete = () => resolve();
        tx.onerror = () => resolve();
        tx.onabort = () => resolve();
      } catch {
        resolve();
      }
    });
    void this.enforceEntryCap(db);
  }

  async deleteBot(scope: string, botId: string): Promise<void> {
    if (!scope || !botId) return;
    const db = await this.open();
    if (!db) return;
    await new Promise<void>((resolve) => {
      try {
        const tx = db.transaction(STORE_NAME, 'readwrite');
        tx.objectStore(STORE_NAME).delete(makeCacheKey(scope, botId));
        tx.oncomplete = () => resolve();
        tx.onerror = () => resolve();
        tx.onabort = () => resolve();
      } catch {
        resolve();
      }
    });
  }

  async pruneScope(scope: string, validBotIds: ReadonlySet<string>): Promise<void> {
    if (!scope) return;
    const db = await this.open();
    if (!db) return;
    await new Promise<void>((resolve) => {
      try {
        const tx = db.transaction(STORE_NAME, 'readwrite');
        const store = tx.objectStore(STORE_NAME);
        const req = store.index(SCOPE_INDEX).getAll(IDBKeyRange.only(scope));
        req.onsuccess = () => {
          const rows = Array.isArray(req.result) ? (req.result as CachedBotHistory[]) : [];
          for (const row of rows) {
            if (row?.key && !validBotIds.has(row.botId)) {
              store.delete(row.key);
            }
          }
        };
        tx.oncomplete = () => resolve();
        tx.onerror = () => resolve();
        tx.onabort = () => resolve();
      } catch {
        resolve();
      }
    });
  }

  private async enforceEntryCap(db: IDBDatabase): Promise<void> {
    await new Promise<void>((resolve) => {
      try {
        const tx = db.transaction(STORE_NAME, 'readwrite');
        const store = tx.objectStore(STORE_NAME);
        const countReq = store.count();
        countReq.onsuccess = () => {
          if (countReq.result <= MAX_CACHED_BOT_ENTRIES) return;
          const allReq = store.getAll();
          allReq.onsuccess = () => {
            const rows = Array.isArray(allReq.result) ? (allReq.result as CachedBotHistory[]) : [];
            if (rows.length <= MAX_CACHED_BOT_ENTRIES) return;
            rows.sort((a, b) => (a.updatedAt || 0) - (b.updatedAt || 0));
            const excess = rows.length - MAX_CACHED_BOT_ENTRIES;
            for (let i = 0; i < excess; i++) {
              if (rows[i]?.key) store.delete(rows[i].key);
            }
          };
        };
        tx.oncomplete = () => resolve();
        tx.onerror = () => resolve();
        tx.onabort = () => resolve();
      } catch {
        resolve();
      }
    });
  }
}

export const chatHistoryCache = new IndexedDBChatCache();
