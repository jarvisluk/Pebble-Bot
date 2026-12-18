import type { ChatMessage } from '../types'; export interface HistoryHit { messageId: string; sessionId: string; botId?: string; turn: number; role: string; from?: string; to?: string; excerpt: string; createdAt: string; tools?: string[]; } export interface HistorySearchResult { query: string; total: number; returned: number; hasMore: boolean; hits: HistoryHit[]; } export interface ChatSearchHit extends HistoryHit { loaded: boolean; } export const CHAT_SEARCH_LIMIT = 50; export const CHAT_SEARCH_MAX_CHARS = 160; export function chatSearchPath(botId: string, query: string): string { const q = new URLSearchParams({ query, limit: String(CHAT_SEARCH_LIMIT), maxChars: String(CHAT_SEARCH_MAX_CHARS) }); return `/api/bots/${encodeURIComponent(botId)}/history?${q.toString()}`; }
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
export function stepHit(hits: ChatSearchHit[], current: number, dir: 'older' | 'newer'): number { const step = dir === 'older' ? 1 : -1; let i = current < 0 ? (dir === 'older' ? -1 : hits.length) : current; for (;;) { i += step; if (i < 0 || i >= hits.length) return current >= 0 && hits[current]?.loaded ? current : -1; if (hits[i].loaded) return i; } } export function hitPosition(hits: ChatSearchHit[], current: number): { index: number; total: number; } { let total = 0; let index = 0; hits.forEach((h, i) => { if (!h.loaded) return; total += 1; if (i === current) index = total; }); return { index, total }; }
export function splitHighlight(text: string, query: string): Array<{ text: string; hit: boolean; }> { const q = query.trim().toLowerCase(); if (!q || text.length < q.length) return [{ text, hit: false }]; const lower = text.toLowerCase(); const out: Array<{ text: string; hit: boolean; }> = []; let pos = 0; for (;;) { const idx = lower.indexOf(q, pos); if (idx < 0) break; if (idx > pos) out.push({ text: text.slice(pos, idx), hit: false }); out.push({ text: text.slice(idx, idx + q.length), hit: true }); pos = idx + q.length; } if (pos < text.length) out.push({ text: text.slice(pos), hit: false }); return out.length ? out : [{ text, hit: false }]; } export function countNewSince(baseline: Set<string> | null, messages: ChatMessage[], liveIds?: ReadonlySet<string> | null): number { if (!baseline) return 0; let n = 0; for (const m of messages) { if (!m.id || baseline.has(m.id)) continue; if (liveIds && !liveIds.has(m.id)) continue; if (m.role === 'context_rotation' || m.role === 'internal') continue; n += 1; } return n; } export function shouldFollowHistorySync(hasUserScrolledAway: boolean, hasTopScrollRequest: boolean, isSearchJumping: boolean): boolean { return !hasUserScrolledAway && !hasTopScrollRequest && !isSearchJumping; } export function firstSyncedNewMessageId(baseline: ReadonlySet<string>, messages: ChatMessage[]): string | null { if (baseline.size === 0 || messages.length === 0) return null; let lastKnownIdx = -1; for (let i = messages.length - 1; i >= 0; i -= 1) { const id = messages[i]?.id; if (id && baseline.has(id)) { lastKnownIdx = i; break; } } if (lastKnownIdx < 0 || lastKnownIdx + 1 >= messages.length) return null; for (let i = lastKnownIdx + 1; i < messages.length; i += 1) { const m = messages[i]; if (!m?.id || m.role === 'context_rotation' || m.role === 'internal') continue; return m.id; } return null; }
