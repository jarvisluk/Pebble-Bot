import type { BotStatus, ChatMessage, ServerInfo } from '../types'; import { findFallbackMatchedLocalIndices, isSyntheticLocalMessage, mergeMessageUpdate, normalizedLocalClientMsgId } from './hubSync.ts'; export const MAX_CACHED_MESSAGES = 200; export const MAX_CACHED_BOT_ENTRIES = 200; const DB_NAME = 'pebble-chat-cache'; const DB_VERSION = 1; const STORE_NAME = 'bots'; const SCOPE_INDEX = 'by_scope'; const BOT_SNAPSHOT_STORAGE_PREFIX = 'pebble.botsSnapshot.v1.'; export interface CachedBotSnapshot { version: number; origin: string; updatedAt: number; bots: BotStatus[]; last: Record<string, ChatMessage>; } export function sanitizeCachedBots(bots: BotStatus[]): BotStatus[] { if (!Array.isArray(bots)) return []; return bots .filter((b): b is BotStatus => Boolean(b && typeof b.id === 'string' && b.id)) .map((b) => ({ ...b, busy: false, compacting: false, queued: 0, liveTurn: undefined })); } function resolveSnapshotStorageKey(origin?: string): string { const resolved = origin ?? (typeof window !== 'undefined' && window.location?.origin ? window.location.origin : 'local'); return `${BOT_SNAPSHOT_STORAGE_PREFIX}${resolved}`; }
const lastSnapshotPayloadByStorage = new WeakMap<object, Map<string, string>>();
const lastSnapshotRefsByStorage = new WeakMap<object, Map<string, { bots: BotStatus[]; last: Record<string, ChatMessage> }>>();
function getStorageSnapshotMap(store: object): Map<string, string> {
  let map = lastSnapshotPayloadByStorage.get(store);
  if (!map) {
    map = new Map<string, string>();
    lastSnapshotPayloadByStorage.set(store, map);
  }
  return map;
}
function getStorageSnapshotRefMap(store: object): Map<string, { bots: BotStatus[]; last: Record<string, ChatMessage> }> {
  let map = lastSnapshotRefsByStorage.get(store);
  if (!map) {
    map = new Map<string, { bots: BotStatus[]; last: Record<string, ChatMessage> }>();
    lastSnapshotRefsByStorage.set(store, map);
  }
  return map;
}
export function readCachedBotsSnapshot(
  origin?: string, storage?: Pick<Storage, 'getItem' | 'removeItem'>
): CachedBotSnapshot | null {
  const store = storage ?? (typeof localStorage !== 'undefined' ? localStorage : undefined);
  if (!store) return null;
  const key = resolveSnapshotStorageKey(origin);
  try {
    const raw = store.getItem(key);
    if (!raw) {
      lastSnapshotPayloadByStorage.get(store)?.delete(key);
      lastSnapshotRefsByStorage.get(store)?.delete(key);
      return null;
    }
    const parsed = JSON.parse(raw) as Partial<CachedBotSnapshot>;
    if (parsed.version !== 1 || !Array.isArray(parsed.bots)) {
      store.removeItem(key);
      lastSnapshotPayloadByStorage.get(store)?.delete(key);
      lastSnapshotRefsByStorage.get(store)?.delete(key);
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
    const resolvedOrigin = typeof parsed.origin === 'string' ? parsed.origin : '';
    getStorageSnapshotMap(store).set(key, JSON.stringify({ version: 1, origin: resolvedOrigin, bots, last }));
    return { version: 1, origin: resolvedOrigin, updatedAt: typeof parsed.updatedAt === 'number' ? parsed.updatedAt : 0, bots, last };
  } catch {
    try { store.removeItem(key); } catch {}
    lastSnapshotPayloadByStorage.get(store)?.delete(key);
    lastSnapshotRefsByStorage.get(store)?.delete(key);
    return null;
  }
}
function areBotPersistedFieldsEqual(a: BotStatus, b: BotStatus): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  const recA = a as unknown as Record<string, unknown>;
  const recB = b as unknown as Record<string, unknown>;
  for (const k in recA) {
    if (k === 'busy' || k === 'compacting' || k === 'queued' || k === 'liveTurn') continue;
    if (recA[k] !== recB[k]) return false;
  }
  for (const k in recB) {
    if (k === 'busy' || k === 'compacting' || k === 'queued' || k === 'liveTurn') continue;
    if (!(k in recA)) return false;
  }
  return true;
}
function areBotsSnapshotInputsEquivalent(
  prevBots: BotStatus[],
  nextBots: BotStatus[],
  prevLast: Record<string, ChatMessage>,
  nextLast: Record<string, ChatMessage>
): boolean {
  if (prevBots !== nextBots) {
    if (!Array.isArray(prevBots) || !Array.isArray(nextBots) || prevBots.length !== nextBots.length) return false;
    for (let i = 0; i < nextBots.length; i += 1) {
      const a = prevBots[i];
      const b = nextBots[i];
      if (!a || !b || typeof a.id !== 'string' || !a.id || typeof b.id !== 'string' || !b.id) return false;
      if (!areBotPersistedFieldsEqual(a, b)) return false;
    }
  }
  if (prevLast !== nextLast) {
    if (!prevLast || !nextLast) return false;
    for (const k in prevLast) {
      if (prevLast[k] !== nextLast[k]) return false;
    }
    for (const k in nextLast) {
      if (!(k in prevLast)) return false;
    }
  }
  return true;
}
export function writeCachedBotsSnapshot(bots: BotStatus[], last: Record<string, ChatMessage>, origin?: string, storage?: Pick<Storage, 'setItem'>): void {
  const store = storage ?? (typeof localStorage !== 'undefined' ? localStorage : undefined);
  if (!store) return;
  const resolved = origin ?? (typeof window !== 'undefined' && window.location?.origin ? window.location.origin : 'local');
  const key = resolveSnapshotStorageKey(resolved);
  const refMap = getStorageSnapshotRefMap(store);
  const prevRefs = refMap.get(key);
  if (prevRefs) {
    if (prevRefs.bots === bots && prevRefs.last === last) return;
    if (areBotsSnapshotInputsEquivalent(prevRefs.bots, bots, prevRefs.last, last)) {
      refMap.set(key, { bots, last });
      return;
    }
  }
  const cleanBots = sanitizeCachedBots(bots);
  const validIds = new Set(cleanBots.map((b) => b.id));
  const cleanLast: Record<string, ChatMessage> = {};
  for (const [bid, msg] of Object.entries(last || {})) {
    if (validIds.has(bid) && msg && msg.id && !isSyntheticLocalMessage(msg)) {
      cleanLast[bid] = msg;
    }
  }
  const canonical = JSON.stringify({ version: 1, origin: resolved, bots: cleanBots, last: cleanLast });
  const cacheMap = getStorageSnapshotMap(store);
  if (cacheMap.get(key) === canonical) {
    refMap.set(key, { bots, last });
    return;
  }
  try {
    store.setItem(key, `{"updatedAt":${Date.now()},${canonical.slice(1)}`);
    cacheMap.set(key, canonical);
    refMap.set(key, { bots, last });
  } catch {}
} export interface CachedBotHistory { key: string; scope: string; botId: string; etag: string; messages: ChatMessage[]; updatedAt: number; } export function resolveWebCacheScope(serverInfo?: ServerInfo | null, fallbackOrigin?: string): string { const hostId = serverInfo?.hostId?.trim(); if (hostId) return `hub:${hostId}`; const origin = fallbackOrigin ?? (typeof window !== 'undefined' && window.location?.origin ? window.location.origin : 'local'); return `origin:${origin}`; } export function makeCacheKey(scope: string, botId: string): string { return `${scope}::${botId}`; } export function prepareMessagesForCache(messages: ChatMessage[], limit = MAX_CACHED_MESSAGES): ChatMessage[] {
  if (!Array.isArray(messages) || messages.length === 0) return [];
  const len = messages.length;
  let allDurable = true;
  for (let i = 0; i < len; i += 1) {
    const m = messages[i];
    if (!m || !m.id || isSyntheticLocalMessage(m)) {
      allDurable = false;
      break;
    }
  }
  if (allDurable) {
    return len <= limit ? messages : messages.slice(len - limit);
  }
  const durable: ChatMessage[] = [];
  for (let i = 0; i < len; i += 1) {
    const m = messages[i];
    if (m && m.id && !isSyntheticLocalMessage(m)) durable.push(m);
  }
  return durable.length <= limit ? durable : durable.slice(durable.length - limit);
}
function insertMessageOrdered(list: ChatMessage[], msg: ChatMessage): void { list.push(msg); }
export function mergeCachedWithInMemory(cached: ChatMessage[], inMemory: ChatMessage[]): { messages: ChatMessage[]; dirty: boolean; } {
  if (inMemory.length === 0) {
    return { messages: cached, dirty: false };
  }
  if (cached.length === 0) {
    const dirty = inMemory.some((m) => !isSyntheticLocalMessage(m));
    return { messages: inMemory, dirty };
  }
  if (cached === inMemory) {
    return { messages: cached, dirty: false };
  }
  const cLen = cached.length;
  const iLen = inMemory.length;
  // Fast path: aligned prefix (identical list or small live suffix append during IndexedDB hydration).
  // Skips Map, Set, and per-item mergeMessageUpdate allocations.
  if (iLen >= cLen && iLen - cLen <= 8) {
    let aligned = true;
    for (let i = 0; i < cLen; i += 1) {
      const c = cached[i];
      const live = inMemory[i];
      if (!c.id || c.id !== live.id || (c !== live && !areMessagesEquivalent(c, live))) {
        aligned = false;
        break;
      }
    }
    if (aligned) {
      if (iLen === cLen) {
        return { messages: cached, dirty: false };
      }
      let tailSafe = true;
      for (let j = cLen; j < iLen; j += 1) {
        const m = inMemory[j];
        if (!m.id || isSyntheticLocalMessage(m)) {
          tailSafe = false;
          break;
        }
        // Ensure tail item ID is not already present in cached or earlier in tail.
        for (let k = 0; k < j; k += 1) {
          if (inMemory[k].id === m.id) {
            tailSafe = false;
            break;
          }
        }
        if (!tailSafe) break;
      }
      if (tailSafe) {
        const out = cached.slice();
        let dirty = false;
        for (let j = cLen; j < iLen; j += 1) {
          const m = inMemory[j];
          out.push(m);
          if (!isSyntheticLocalMessage(m)) dirty = true;
        }
        return { messages: out, dirty };
      }
    }
  }
  const liveById = new Map<string, ChatMessage>();
  for (const m of inMemory) {
    if (m.id) liveById.set(m.id, m);
  }
  let dirty = false;
  const seen = new Set<string>();
  const cachedClientIds = new Set<string>();
  const out: ChatMessage[] = [];
  for (const m of cached) {
    if (m.id) seen.add(m.id);
    if (!isSyntheticLocalMessage(m) && m.clientMsgId) cachedClientIds.add(m.clientMsgId);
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
  const fallbackMatchedInMemory = findFallbackMatchedLocalIndices(inMemory, cached);
  for (let i = 0; i < inMemory.length; i += 1) {
    const m = inMemory[i];
    if (!m.id || seen.has(m.id)) continue;
    const isSynthetic = isSyntheticLocalMessage(m);
    if (isSynthetic) {
      const cid = normalizedLocalClientMsgId(m);
      if (cid && cachedClientIds.has(cid)) continue;
      if (fallbackMatchedInMemory.has(i)) continue;
    }
    seen.add(m.id);
    insertMessageOrdered(out, m);
    if (!isSynthetic) {
      dirty = true;
    }
  }
  return { messages: out, dirty };
}
export function areMessagesEquivalent(a: ChatMessage, b: ChatMessage): boolean {
  if (a === b) return true;
  if (
    a.id !== b.id || a.role !== b.role || a.text !== b.text || a.from !== b.from || a.to !== b.to ||
    a.sessionId !== b.sessionId || a.turn !== b.turn || a.createdAt !== b.createdAt ||
    a.durationMs !== b.durationMs || a.generationDurationMs !== b.generationDurationMs || a.costUsd !== b.costUsd || a.outputTokens !== b.outputTokens ||
    a.cacheReadTokens !== b.cacheReadTokens || a.cacheWriteTokens !== b.cacheWriteTokens ||
    a.contextTokens !== b.contextTokens || a.cacheHitRate !== b.cacheHitRate ||
    a.coldReason !== b.coldReason || a.botReadAt !== b.botReadAt || a.steered !== b.steered ||
    a.sendStatus !== b.sendStatus || a.sendError !== b.sendError || a.clientMsgId !== b.clientMsgId
  ) {
    return false;
  }
  if (a.tools !== b.tools) {
    const aTools = a.tools; const bTools = b.tools;
    const aToolsLen = aTools ? aTools.length : 0; const bToolsLen = bTools ? bTools.length : 0;
    if (aToolsLen !== bToolsLen) return false;
    for (let i = 0; i < aToolsLen; i += 1) { if (aTools![i] !== bTools![i]) return false; }
  }
  if (a.media !== b.media) {
    const aMedia = a.media; const bMedia = b.media;
    const aMediaLen = aMedia ? aMedia.length : 0; const bMediaLen = bMedia ? bMedia.length : 0;
    if (aMediaLen !== bMediaLen) return false;
    for (let i = 0; i < aMediaLen; i += 1) { if (aMedia![i].id !== bMedia![i].id || aMedia![i].url !== bMedia![i].url) return false; }
  }
  if ((a.stage?.id || a.stage?.path || a.stage?.kind) !== (b.stage?.id || b.stage?.path || b.stage?.kind)) { return false; }
  if (Boolean(a.rotation) !== Boolean(b.rotation)) return false;
  if (a.rotation && b.rotation) {
    if (a.rotation.id !== b.rotation.id || a.rotation.actualFirstTurnContextTokens !== b.rotation.actualFirstTurnContextTokens || a.rotation.savedTokens !== b.rotation.savedTokens || a.rotation.completedAt !== b.rotation.completedAt) { return false; }
  }
  if (Boolean(a.card) !== Boolean(b.card)) return false;
  if (a.card && b.card) {
    if (a.card.id !== b.card.id || a.card.status !== b.card.status || (a.card.revision ?? 0) !== (b.card.revision ?? 0) || a.card.resolvedActionId !== b.card.resolvedActionId || a.card.resolvedReason !== b.card.resolvedReason || a.card.resolvedLabel !== b.card.resolvedLabel || a.card.resolvedAt !== b.card.resolvedAt || a.card.selectedOption !== b.card.selectedOption || a.card.resultSummary !== b.card.resultSummary || a.card.errorText !== b.card.errorText || a.card.taskTitle !== b.card.taskTitle) { return false; }
    if (a.card.items !== b.card.items) {
      const aItems = a.card.items; const bItems = b.card.items;
      const aLen = aItems ? aItems.length : 0; const bLen = bItems ? bItems.length : 0;
      if (aLen !== bLen) return false;
      for (let i = 0; i < aLen; i += 1) {
        const ai = aItems![i]; const bi = bItems![i];
        if (ai.id !== bi.id || ai.status !== bi.status || ai.resolvedActionId !== bi.resolvedActionId || ai.resolvedActionKind !== bi.resolvedActionKind || ai.resolvedAt !== bi.resolvedAt || ai.errorText !== bi.errorText) { return false; }
      }
    }
  }
  if (Boolean(a.nextSteps) !== Boolean(b.nextSteps)) return false;
  if (a.nextSteps && b.nextSteps) {
    if (a.nextSteps.selectedOptionId !== b.nextSteps.selectedOptionId || a.nextSteps.selectedAt !== b.nextSteps.selectedAt || (a.nextSteps.options?.length ?? 0) !== (b.nextSteps.options?.length ?? 0)) { return false; }
  }
  if (Boolean(a.forwardedFrom) !== Boolean(b.forwardedFrom)) return false;
  if (a.forwardedFrom && b.forwardedFrom && a.forwardedFrom !== b.forwardedFrom) {
    const fa = a.forwardedFrom;
    const fb = b.forwardedFrom;
    if (
      fa.hasPayload !== fb.hasPayload ||
      fa.botId !== fb.botId ||
      fa.botName !== fb.botName ||
      fa.messageId !== fb.messageId ||
      fa.role !== fb.role ||
      fa.senderName !== fb.senderName ||
      fa.createdAt !== fb.createdAt ||
      fa.text !== fb.text ||
      fa.comment !== fb.comment
    ) {
      return false;
    }
    if (fa.mediaIds !== fb.mediaIds) {
      const aLen = fa.mediaIds?.length ?? 0;
      const bLen = fb.mediaIds?.length ?? 0;
      if (aLen !== bLen) return false;
      for (let i = 0; i < aLen; i += 1) {
        if (fa.mediaIds![i] !== fb.mediaIds![i]) return false;
      }
    }
  }
  return true;
}
export function areMessageListsEquivalent(a: ChatMessage[], b: ChatMessage[]): boolean { if (a === b) return true; if (a.length !== b.length) return false; for (let i = 0; i < a.length; i++) { if (!areMessagesEquivalent(a[i], b[i])) return false; } return true; }
const CAP_CHECK_WRITE_INTERVAL = 25;
interface PendingBotWrite { scope: string; botId: string; etag: string; messages: ChatMessage[]; waiters: Array<() => void>; }
interface InFlightBotWrite { pending: PendingBotWrite | null; promise: Promise<void>; }
export class IndexedDBChatCache {
  private dbPromise: Promise<IDBDatabase | null> | null = null;
  private lastPersisted = new Map<string, { etag: string; messages: ChatMessage[] }>();
  private knownKeys = new Set<string>();
  private writesSinceCapCheck = 0;
  private capCheckInFlight = false;
  private inFlightWrites = new Map<string, InFlightBotWrite>();
  private open(): Promise<IDBDatabase | null> {
    if (typeof indexedDB === 'undefined') { return Promise.resolve(null); }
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
            this.lastPersisted.clear();
            this.knownKeys.clear();
          };
          resolve(db);
        };
        req.onerror = () => { this.dbPromise = null; resolve(null); };
        req.onblocked = () => { resolve(null); };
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
              const key = row.key || makeCacheKey(scope, row.botId);
              this.knownKeys.add(key);
              if (!this.inFlightWrites.has(key)) {
                this.lastPersisted.set(key, { etag: row.etag || '', messages: row.messages });
              }
            }
          }
          resolve(out);
        };
        req.onerror = () => resolve(out);
      } catch { resolve(out); }
    });
  }
  async readBot(scope: string, botId: string): Promise<CachedBotHistory | null> {
    if (!scope || !botId) return null;
    const db = await this.open();
    if (!db) return null;
    const key = makeCacheKey(scope, botId);
    return new Promise((resolve) => {
      try {
        const tx = db.transaction(STORE_NAME, 'readonly');
        const req = tx.objectStore(STORE_NAME).get(key);
        req.onsuccess = () => {
          const row = req.result as CachedBotHistory | undefined;
          if (row && typeof row.botId === 'string' && Array.isArray(row.messages)) {
            this.knownKeys.add(key);
            if (!this.inFlightWrites.has(key)) {
              this.lastPersisted.set(key, { etag: row.etag || '', messages: row.messages });
            }
            resolve(row);
          } else {
            this.knownKeys.delete(key);
            if (!this.inFlightWrites.has(key)) {
              this.lastPersisted.delete(key);
            }
            resolve(null);
          }
        };
        req.onerror = () => resolve(null);
      } catch { resolve(null); }
    });
  }
  async writeBot(scope: string, botId: string, messages: ChatMessage[], etag: string): Promise<void> {
    if (!scope || !botId) return;
    const key = makeCacheKey(scope, botId);
    const normalizedEtag = etag || '';
    const prepared = prepareMessagesForCache(messages);
    const existing = this.inFlightWrites.get(key);
    if (existing) {
      return new Promise<void>((resolve) => {
        if (existing.pending) {
          existing.pending.etag = normalizedEtag;
          existing.pending.messages = prepared;
          existing.pending.waiters.push(resolve);
        } else {
          existing.pending = { scope, botId, etag: normalizedEtag, messages: prepared, waiters: [resolve] };
        }
      });
    }
    const prev = this.lastPersisted.get(key);
    if (prev && prev.etag === normalizedEtag && areMessageListsEquivalent(prev.messages, prepared)) {
      return;
    }
    const slot: InFlightBotWrite = { pending: null, promise: Promise.resolve() };
    const run = (async () => {
      let curScope = scope;
      let curBotId = botId;
      let curEtag = normalizedEtag;
      let curMessages = prepared;
      let curWaiters: Array<() => void> = [];
      try {
        while (true) {
          const latestPrev = this.lastPersisted.get(key);
          const alreadyPersisted = Boolean(latestPrev && latestPrev.etag === curEtag && areMessageListsEquivalent(latestPrev.messages, curMessages));
          if (!alreadyPersisted) {
            await this.persistBotRecord(key, curScope, curBotId, curMessages, curEtag);
          }
          for (const done of curWaiters) done();
          curWaiters = [];
          const next = slot.pending;
          if (!next) break;
          slot.pending = null;
          curScope = next.scope;
          curBotId = next.botId;
          curEtag = next.etag;
          curMessages = next.messages;
          curWaiters = next.waiters;
        }
      } finally {
        for (const done of curWaiters) done();
        if (slot.pending) {
          for (const done of slot.pending.waiters) done();
          slot.pending = null;
        }
        if (this.inFlightWrites.get(key) === slot) {
          this.inFlightWrites.delete(key);
        }
      }
    })();
    slot.promise = run;
    this.inFlightWrites.set(key, slot);
    return run;
  }
  private async persistBotRecord(key: string, scope: string, botId: string, prepared: ChatMessage[], etag: string): Promise<void> {
    const db = await this.open();
    if (!db) return;
    const record: CachedBotHistory = { key, scope, botId, etag, messages: prepared, updatedAt: Date.now() };
    const committed = await new Promise<boolean>((resolve) => {
      try {
        const tx = db.transaction(STORE_NAME, 'readwrite');
        const store = tx.objectStore(STORE_NAME);
        store.put(record);
        tx.oncomplete = () => resolve(true);
        tx.onerror = () => resolve(false);
        tx.onabort = () => resolve(false);
      } catch { resolve(false); }
    });
    if (!committed) return;
    this.lastPersisted.set(key, { etag, messages: prepared });
    const isNewKey = !this.knownKeys.has(key);
    this.knownKeys.add(key);
    this.writesSinceCapCheck += 1;
    if (isNewKey || this.writesSinceCapCheck >= CAP_CHECK_WRITE_INTERVAL) {
      this.writesSinceCapCheck = 0;
      void this.maybeEnforceEntryCap(db);
    }
  }
  async deleteBot(scope: string, botId: string): Promise<void> {
    if (!scope || !botId) return;
    const key = makeCacheKey(scope, botId);
    const inflight = this.inFlightWrites.get(key);
    if (inflight) {
      if (inflight.pending) {
        const waiters = inflight.pending.waiters;
        inflight.pending = null;
        for (const done of waiters) done();
      }
      await inflight.promise;
    }
    this.lastPersisted.delete(key);
    this.knownKeys.delete(key);
    const db = await this.open();
    if (!db) return;
    await new Promise<void>((resolve) => {
      try {
        const tx = db.transaction(STORE_NAME, 'readwrite');
        tx.objectStore(STORE_NAME).delete(key);
        tx.oncomplete = () => resolve();
        tx.onerror = () => resolve();
        tx.onabort = () => resolve();
      } catch { resolve(); }
    });
    this.lastPersisted.delete(key);
    this.knownKeys.delete(key);
  }
  async pruneScope(scope: string, validBotIds: ReadonlySet<string>): Promise<void> {
    if (!scope) return;
    const prefix = `${scope}::`;
    for (const key of Array.from(this.lastPersisted.keys())) {
      if (key.startsWith(prefix) && !validBotIds.has(key.slice(prefix.length))) {
        this.lastPersisted.delete(key);
        this.knownKeys.delete(key);
      }
    }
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
              this.lastPersisted.delete(row.key);
              this.knownKeys.delete(row.key);
            }
          }
        };
        tx.oncomplete = () => resolve();
        tx.onerror = () => resolve();
        tx.onabort = () => resolve();
      } catch { resolve(); }
    });
  }
  private async maybeEnforceEntryCap(db: IDBDatabase): Promise<void> {
    if (this.capCheckInFlight) return;
    this.capCheckInFlight = true;
    try {
      await this.enforceEntryCap(db);
    } finally {
      this.capCheckInFlight = false;
    }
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
              const evictedKey = rows[i]?.key;
              if (evictedKey) {
                store.delete(evictedKey);
                this.lastPersisted.delete(evictedKey);
                this.knownKeys.delete(evictedKey);
              }
            }
          };
        };
        tx.oncomplete = () => resolve();
        tx.onerror = () => resolve();
        tx.onabort = () => resolve();
      } catch { resolve(); }
    });
  }
}
export const chatHistoryCache = new IndexedDBChatCache();
