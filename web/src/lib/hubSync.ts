import type { BotTaskEvent, ChatMessage } from '../types';

export const MAX_TASK_CHUNK_CHARS = 131_072;
export const MAX_TASK_CHUNK_ENTRIES = 32;
export const SSE_RECONNECT_BASE_MS = 3000;
export const SSE_RECONNECT_MAX_MS = 30_000;

/**
 * Computes capped exponential backoff for EventSource.CLOSED reconnects
 * (3s -> 6s -> 12s -> 24s -> 30s).
 */
export function nextSseReconnectDelayMs(
  attempt: number,
  baseMs = SSE_RECONNECT_BASE_MS,
  maxMs = SSE_RECONNECT_MAX_MS
): number {
  const clamped = Math.max(0, Math.min(Math.floor(attempt), 10));
  return Math.min(maxMs, baseMs * 2 ** clamped);
}

/**
 * Identifies client-only synthetic system messages (e.g. instant `/reset`,
 * `/mode`, `/status`, `/bots` replies and local error notices) that are never
 * persisted to the hub DB and must survive history reloads.
 */
export function isSyntheticLocalMessage(m: ChatMessage | undefined | null): boolean {
  if (!m) return false;
  if (m.role === 'system' && (m.from === 'command' || m.from === 'error')) {
    return true;
  }
  const id = m.id || '';
  return (
    id.startsWith('local-') ||
    id.startsWith('local_') ||
    id.startsWith('command_') ||
    id.startsWith('error_')
  );
}

/**
 * Merges a `message_updated` SSE payload into an existing message without
 * clobbering newer non-empty text if the update payload omits/empties text.
 */
export function mergeMessageUpdate(existing: ChatMessage, incoming: ChatMessage): ChatMessage {
  if (!incoming.text && existing.text) {
    return { ...existing, ...incoming, text: existing.text };
  }
  return { ...existing, ...incoming };
}

/**
 * Merges fetched bot message history with any SSE/local messages that arrived
 * concurrently while the fetch was in flight. Messages that existed prior to the
 * fetch (`preFetchIds`) and are absent from `fetched` (e.g. after `/reset` or
 * history trimming) are not resurrected, except client-only synthetic command/error
 * replies (`isSyntheticLocalMessage`). Messages updated via SSE `message_updated`
 * while the fetch was in flight (`updatedIds`) keep their newer in-memory payload.
 */
export function mergeFetchedMessages(
  fetched: ChatMessage[],
  current: ChatMessage[],
  preFetchIds: ReadonlySet<string>,
  updatedIds?: ReadonlySet<string>
): ChatMessage[] {
  if (current.length === 0) return fetched;
  const fetchedIds = new Set<string>();
  for (const m of fetched) {
    if (m.id) fetchedIds.add(m.id);
  }
  let currentUpdatedById: Map<string, ChatMessage> | null = null;
  if (updatedIds && updatedIds.size > 0) {
    currentUpdatedById = new Map<string, ChatMessage>();
    for (const m of current) {
      if (m.id && updatedIds.has(m.id)) {
        currentUpdatedById.set(m.id, m);
      }
    }
  }
  let replacedAny = false;
  const mergedFetched =
    currentUpdatedById && currentUpdatedById.size > 0
      ? fetched.map((m) => {
          if (m.id) {
            const newer = currentUpdatedById.get(m.id);
            if (newer) {
              replacedAny = true;
              return newer;
            }
          }
          return m;
        })
      : fetched;
  const preserved: ChatMessage[] = [];
  for (const m of current) {
    if (!m.id || fetchedIds.has(m.id)) continue;
    if (!preFetchIds.has(m.id) || isSyntheticLocalMessage(m)) {
      preserved.push(m);
    }
  }
  if (!replacedAny && preserved.length === 0) return fetched;
  return preserved.length === 0 ? mergedFetched : [...mergedFetched, ...preserved];
}

/**
 * Appends a live SSE task chunk while bounding both per-task buffer length and
 * the total number of tracked task entries so missed `task_completed` events
 * cannot grow memory unboundedly.
 */
export function appendBoundedTaskChunk(
  prev: Record<string, string>,
  taskId: string,
  chunk: string,
  maxChars = MAX_TASK_CHUNK_CHARS,
  maxEntries = MAX_TASK_CHUNK_ENTRIES
): Record<string, string> {
  if (!taskId || !chunk) return prev;
  const combined = (prev[taskId] || '') + chunk;
  const bounded = combined.length > maxChars ? combined.slice(combined.length - maxChars) : combined;
  const next: Record<string, string> = {};
  const keys = Object.keys(prev).filter((k) => k !== taskId);
  const keepFrom = Math.max(0, keys.length - (maxEntries - 1));
  for (let i = keepFrom; i < keys.length; i++) {
    next[keys[i]] = prev[keys[i]];
  }
  next[taskId] = bounded;
  return next;
}

/**
 * Deduplicates and merges task events by `seq`, preserving ascending sequence order.
 */
export function mergeTaskEventsBySeq(prev: BotTaskEvent[], more: BotTaskEvent[]): BotTaskEvent[] {
  if (more.length === 0) return prev;
  const existing = new Set(prev.map((x) => x.seq));
  let added = false;
  let needsSort = false;
  let lastSeq = prev.length > 0 ? prev[prev.length - 1].seq : -Infinity;
  const merged = [...prev];
  for (const ev of more) {
    if (!existing.has(ev.seq)) {
      existing.add(ev.seq);
      if (ev.seq < lastSeq) needsSort = true;
      else lastSeq = ev.seq;
      merged.push(ev);
      added = true;
    }
  }
  if (!added) return prev;
  if (needsSort) {
    merged.sort((a, b) => a.seq - b.seq);
  }
  return merged;
}

/**
 * Returns the maximum length k such that `a` ends with `b.slice(0, k)`.
 */
export function findLongestSuffixPrefixOverlap(a: string, b: string): number {
  const maxLen = Math.min(a.length, b.length);
  if (maxLen === 0) return 0;
  if (b.startsWith(a)) return a.length;
  if (a.endsWith(b)) return b.length;

  const anchorLen = 32;
  if (maxLen >= anchorLen) {
    const anchor = a.slice(a.length - anchorLen);
    let searchFrom = maxLen - anchorLen;
    let tries = 0;
    while (searchFrom >= 0 && tries < 64) {
      const idx = b.lastIndexOf(anchor, searchFrom);
      if (idx < 0) break;
      const candLen = idx + anchorLen;
      if (
        a.charCodeAt(a.length - candLen) === b.charCodeAt(0) &&
        a.endsWith(b.slice(0, candLen))
      ) {
        return candLen;
      }
      searchFrom = idx - 1;
      tries += 1;
    }
    if (tries >= 64) {
      // KMP fallback for pathological repetitive strings (guaranteed O(n)).
      const pat = b.slice(0, maxLen);
      const lps = new Int32Array(pat.length);
      for (let i = 1, len = 0; i < pat.length; ) {
        if (pat.charCodeAt(i) === pat.charCodeAt(len)) {
          lps[i++] = ++len;
        } else if (len > 0) {
          len = lps[len - 1];
        } else {
          lps[i++] = 0;
        }
      }
      const startA = a.length - maxLen;
      let j = 0;
      for (let i = startA; i < a.length; ) {
        if (a.charCodeAt(i) === pat.charCodeAt(j)) {
          i++;
          j++;
          if (j === pat.length) return j;
        } else if (j > 0) {
          j = lps[j - 1];
        } else {
          i++;
        }
      }
      return j;
    }
  }

  const smallCap = Math.min(anchorLen - 1, maxLen);
  for (let k = smallCap; k >= 1; k--) {
    if (a.charCodeAt(a.length - k) === b.charCodeAt(0) && a.endsWith(b.slice(0, k))) {
      return k;
    }
  }
  return 0;
}

/**
 * Extracts only the newly appended chunk delta from a bounded sliding-window buffer
 * (`appendBoundedTaskChunk`), avoiding 128 KiB duplication once the buffer trims.
 */
export function extractBoundedChunkDelta(
  prevChunk: string,
  nextChunk: string
): { delta: string; reset: boolean } {
  if (!nextChunk) return { delta: '', reset: true };
  if (nextChunk === prevChunk) return { delta: '', reset: false };
  if (!prevChunk) return { delta: nextChunk, reset: false };
  if (nextChunk.startsWith(prevChunk)) {
    return { delta: nextChunk.slice(prevChunk.length), reset: false };
  }
  const overlap = findLongestSuffixPrefixOverlap(prevChunk, nextChunk);
  if (overlap > 0) {
    return { delta: nextChunk.slice(overlap), reset: false };
  }
  return { delta: nextChunk, reset: true };
}

/**
 * Extracts concatenated chunk text from persisted task events belonging to the
 * current in-progress turn (i.e. after the last assistant `message` event).
 */
export function extractPersistedTurnChunks(events: BotTaskEvent[]): string {
  let lastAssistantIdx = -1;
  for (let i = events.length - 1; i >= 0; i--) {
    const ev = events[i];
    if (
      ev.eventType === 'message' &&
      typeof ev.payload === 'object' &&
      ev.payload !== null &&
      (ev.payload as Record<string, unknown>).role === 'assistant'
    ) {
      lastAssistantIdx = i;
      break;
    }
  }
  let text = '';
  for (let i = lastAssistantIdx + 1; i < events.length; i++) {
    const ev = events[i];
    if (ev.eventType === 'chunk' && typeof ev.payload === 'object' && ev.payload !== null) {
      const c = (ev.payload as Record<string, unknown>).chunk;
      if (typeof c === 'string') text += c;
    }
  }
  return text;
}

/**
 * Reconciles `liveTail` against newly persisted `chunk` events so text already
 * reflected in `persistedTurnChunks` is not duplicated while preserving any
 * concurrent SSE suffix that arrived after the fetch snapshot.
 */
export function reconcileLiveTailWithPersisted(
  liveTail: string,
  persistedChunks: string,
  clearIfDisjoint: boolean
): string {
  if (!liveTail || !persistedChunks) return liveTail;
  if (liveTail.startsWith(persistedChunks)) {
    return liveTail.slice(persistedChunks.length);
  }
  const overlap = findLongestSuffixPrefixOverlap(persistedChunks, liveTail);
  if (overlap > 0) {
    return liveTail.slice(overlap);
  }
  return clearIfDisjoint ? '' : liveTail;
}

/**
 * Extracts the numeric sequence component from an SSE event id formatted as
 * `"<epoch>:<seq>"`, legacy `"<seq>"`, or a finite non-negative number.
 * Returns `NaN` when the input does not carry a valid non-negative integer seq.
 */
export function parseSseEventSeq(rawId: unknown): number {
  if (typeof rawId === 'number') {
    return Number.isSafeInteger(rawId) && rawId >= 0 ? rawId : Number.NaN;
  }
  if (typeof rawId !== 'string') return Number.NaN;
  const trimmed = rawId.trim();
  if (!trimmed) return Number.NaN;
  const sep = trimmed.indexOf(':');
  if (sep === 0) return Number.NaN;
  const seqPart = sep > 0 ? trimmed.slice(sep + 1) : trimmed;
  if (!/^\d+$/.test(seqPart)) return Number.NaN;
  const parsed = Number(seqPart);
  return Number.isSafeInteger(parsed) ? parsed : Number.NaN;
}

/**
 * Advances the SSE event sequence cursor and detects hub restarts where the
 * server's monotonic sequence counter resets below the previously seen cursor.
 */
export function advanceEventSeqCursor(
  prevSeq: number,
  rawId: unknown
): { nextCursor: number; regressed: boolean } {
  const seq = parseSseEventSeq(rawId);
  if (!Number.isFinite(seq) || seq <= 0) {
    return { nextCursor: prevSeq, regressed: false };
  }
  if (prevSeq > 0 && seq < prevSeq) {
    return { nextCursor: seq, regressed: true };
  }
  if (seq > prevSeq) {
    return { nextCursor: seq, regressed: false };
  }
  return { nextCursor: prevSeq, regressed: false };
}
