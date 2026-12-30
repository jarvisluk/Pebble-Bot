import type { ChatMessage } from '../types'; export interface HistoryHit { messageId: string; sessionId: string; botId?: string; turn: number; role: string; from?: string; to?: string; excerpt: string; createdAt: string; tools?: string[]; } export interface HistorySearchResult { query: string; total: number; returned: number; hasMore: boolean; nextBefore?: string; hits: HistoryHit[]; } export interface ChatSearchHit extends HistoryHit { loaded: boolean; } export const CHAT_SEARCH_LIMIT = 50; export const GLOBAL_SEARCH_LIMIT = 20; export const CHAT_SEARCH_MAX_CHARS = 160; export function chatSearchPath(botId: string, query: string): string { const q = new URLSearchParams({ query, limit: String(CHAT_SEARCH_LIMIT), maxChars: String(CHAT_SEARCH_MAX_CHARS) }); return `/api/bots/${encodeURIComponent(botId)}/history?${q.toString()}`; } export function globalSearchPath(query: string, opts?: { botId?: string; before?: string; limit?: number; maxChars?: number; }): string { const q = new URLSearchParams({ q: query, limit: String(opts?.limit ?? GLOBAL_SEARCH_LIMIT), maxChars: String(opts?.maxChars ?? CHAT_SEARCH_MAX_CHARS) }); if (opts?.botId) q.set('botId', opts.botId); if (opts?.before) q.set('before', opts.before); return `/api/search/messages?${q.toString()}`; }
const loadedMessageIdsCache = new WeakMap<ChatMessage[], { len: number; lastId: string; ids: Set<string> }>();
function getLoadedMessageIds(messages: ChatMessage[]): Set<string> {
  const len = messages.length;
  const lastId = len > 0 ? (messages[len - 1]?.id ?? '') : '';
  const cached = loadedMessageIdsCache.get(messages);
  if (cached && cached.len === len && cached.lastId === lastId) return cached.ids;
  const ids = new Set<string>();
  for (let i = 0; i < len; i += 1) {
    const m = messages[i];
    if (m.id && m.role !== 'context_rotation') ids.add(m.id);
  }
  loadedMessageIdsCache.set(messages, { len, lastId, ids });
  return ids;
}
export function annotateHits(hits: HistoryHit[], messages: ChatMessage[]): ChatSearchHit[] {
  if (hits.length === 0) return [];
  const ids = getLoadedMessageIds(messages);
  return hits.map((h) => ({ ...h, loaded: ids.has(h.messageId) }));
}
export function stepHit(hits: ChatSearchHit[], current: number, dir: 'older' | 'newer', opts?: { allowUnloaded?: boolean; }): number { const allowUnloaded = Boolean(opts?.allowUnloaded); const canJump = (h: ChatSearchHit | undefined) => Boolean(h && (allowUnloaded || h.loaded)); const step = dir === 'older' ? 1 : -1; let i = current < 0 ? (dir === 'older' ? -1 : hits.length) : current; for (;;) { i += step; if (i < 0 || i >= hits.length) return current >= 0 && canJump(hits[current]) ? current : -1; if (canJump(hits[i])) return i; } }

export function hitPosition(hits: ChatSearchHit[], current: number, opts?: { allowUnloaded?: boolean; }): { index: number; total: number; } {
  const allowUnloaded = Boolean(opts?.allowUnloaded);
  let total = 0;
  let index = 0;
  for (let i = 0; i < hits.length; i += 1) {
    if (!allowUnloaded && !hits[i].loaded) continue;
    total += 1;
    if (i === current) index = total;
  }
  return { index, total };
}

const SPLIT_HIGHLIGHT_CACHE_MAX = 128;
const splitHighlightCache = new Map<string, Array<{ text: string; hit: boolean; }>>();

export function buildCaseFoldMap(raw: string): { lower: string; rawStarts: number[]; rawEnds: number[]; } {
  const len = raw.length;
  const lowerParts: string[] = [];
  const rawStarts: number[] = [];
  const rawEnds: number[] = [];
  for (let p = 0; p < len; p += 1) {
    const chLower = raw[p].toLowerCase();
    const chLen = chLower.length;
    lowerParts.push(chLower);
    for (let c = 0; c < chLen; c += 1) {
      rawStarts.push(p);
      rawEnds.push(p + 1);
    }
  }
  return { lower: lowerParts.join(''), rawStarts, rawEnds };
}

export function splitHighlight(text: string, query: string): Array<{ text: string; hit: boolean; }> {
  const q = query.trim().toLowerCase();
  const qLen = q.length;
  if (qLen === 0 || text.length === 0 || text.length * 2 < qLen) return [{ text, hit: false }];
  const cacheable = text.length <= 512 && qLen <= 64;
  let cacheKey = '';
  if (cacheable) {
    cacheKey = `${q}\0${text}`;
    const cached = splitHighlightCache.get(cacheKey);
    if (cached) return cached;
  }
  const lower = text.toLowerCase();
  if (lower.length < qLen) {
    const res = [{ text, hit: false }];
    if (cacheable) {
      if (splitHighlightCache.size >= SPLIT_HIGHLIGHT_CACHE_MAX) {
        splitHighlightCache.clear();
      }
      splitHighlightCache.set(cacheKey, res);
    }
    return res;
  }
  let idx = lower.indexOf(q);
  let res: Array<{ text: string; hit: boolean; }>;
  if (idx < 0) {
    res = [{ text, hit: false }];
  } else if (lower.length === text.length) {
    const out: Array<{ text: string; hit: boolean; }> = [];
    let pos = 0;
    while (idx >= 0) {
      if (idx > pos) out.push({ text: text.slice(pos, idx), hit: false });
      out.push({ text: text.slice(idx, idx + qLen), hit: true });
      pos = idx + qLen;
      idx = lower.indexOf(q, pos);
    }
    if (pos < text.length) out.push({ text: text.slice(pos), hit: false });
    res = out;
  } else {
    const folded = buildCaseFoldMap(text);
    const out: Array<{ text: string; hit: boolean; }> = [];
    let fIdx = folded.lower.indexOf(q);
    let rawPos = 0;
    while (fIdx >= 0 && fIdx + qLen <= folded.rawEnds.length) {
      const matchStart = folded.rawStarts[fIdx];
      const matchEnd = folded.rawEnds[fIdx + qLen - 1];
      if (matchStart > rawPos) out.push({ text: text.slice(rawPos, matchStart), hit: false });
      out.push({ text: text.slice(matchStart, matchEnd), hit: true });
      rawPos = matchEnd;
      fIdx = folded.lower.indexOf(q, fIdx + qLen);
    }
    if (rawPos < text.length) out.push({ text: text.slice(rawPos), hit: false });
    res = out.length > 0 ? out : [{ text, hit: false }];
  }
  if (cacheable) {
    if (splitHighlightCache.size >= SPLIT_HIGHLIGHT_CACHE_MAX) {
      splitHighlightCache.clear();
    }
    splitHighlightCache.set(cacheKey, res);
  }
  return res;
}

export function countNewSince(baseline: Set<string> | null, messages: ChatMessage[], liveIds?: ReadonlySet<string> | null): number {
  if (!baseline || messages.length === 0) return 0;
  if (liveIds && liveIds.size === 0) return 0;
  let n = 0;
  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    if (!m.id || baseline.has(m.id)) continue;
    if (liveIds && !liveIds.has(m.id)) continue;
    if (m.role === 'context_rotation' || m.role === 'internal') continue;
    n += 1;
  }
  return n;
}

export function shouldFollowHistorySync(hasUserScrolledAway: boolean, hasTopScrollRequest: boolean, isSearchJumping: boolean): boolean { return !hasUserScrolledAway && !hasTopScrollRequest && !isSearchJumping; } export function firstSyncedNewMessageId(baseline: ReadonlySet<string>, messages: ChatMessage[]): string | null { if (baseline.size === 0 || messages.length === 0) return null; let lastKnownIdx = -1; for (let i = messages.length - 1; i >= 0; i -= 1) { const id = messages[i]?.id; if (id && baseline.has(id)) { lastKnownIdx = i; break; } } if (lastKnownIdx < 0 || lastKnownIdx + 1 >= messages.length) return null; for (let i = lastKnownIdx + 1; i < messages.length; i += 1) { const m = messages[i]; if (!m?.id || m.role === 'context_rotation' || m.role === 'internal') continue; return m.id; } return null; }
