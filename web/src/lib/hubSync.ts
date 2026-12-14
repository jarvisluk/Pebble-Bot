import type { BotTaskEvent, ChatMessage } from '../types';

export const MAX_TASK_CHUNK_CHARS = 131_072;
export const MAX_TASK_CHUNK_ENTRIES = 32;
export const SSE_RECONNECT_BASE_MS = 3000;
export const SSE_RECONNECT_MAX_MS = 30_000;

export function nextSseReconnectDelayMs(
  attempt: number,
  baseMs = SSE_RECONNECT_BASE_MS,
  maxMs = SSE_RECONNECT_MAX_MS
): number {
  const clamped = Math.max(0, Math.min(Math.floor(attempt), 10));
  return Math.min(maxMs, baseMs * 2 ** clamped);
}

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

export function mergeMessageUpdate(existing: ChatMessage, incoming: ChatMessage): ChatMessage {
  const merged: ChatMessage = { ...existing, ...incoming };
  if (!incoming.text && existing.text) {
    merged.text = existing.text;
  }
  if (!incoming.botReadAt && existing.botReadAt) {
    merged.botReadAt = existing.botReadAt;
  }
  return merged;
}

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
  if (preserved.length === 0) return mergedFetched;
  const out = [...mergedFetched];
  for (const m of preserved) {
    if (m.role === 'context_rotation' && m.sessionId && (m.turn ?? 0) === 0) {
      const insertAt = out.findIndex(
        (x) => x.sessionId === m.sessionId && x.role !== 'context_rotation'
      );
      if (insertAt >= 0) {
        out.splice(insertAt, 0, m);
        continue;
      }
    }
    if (isSyntheticLocalMessage(m) && m.createdAt) {
      const mTs = Date.parse(m.createdAt);
      if (Number.isFinite(mTs)) {
        let insertAt = out.length;
        for (let i = 0; i < out.length; i += 1) {
          const t = Date.parse(out[i].createdAt || '');
          if (Number.isFinite(t) && t > mTs) {
            insertAt = i;
            break;
          }
        }
        out.splice(insertAt, 0, m);
        continue;
      }
    }
    out.push(m);
  }
  return out;
}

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

export function mergeTaskEventsBySeq(prev: BotTaskEvent[], more: BotTaskEvent[]): BotTaskEvent[] {
  if (more.length === 0) return prev;
  const indexBySeq = new Map<number, number>();
  for (let i = 0; i < prev.length; i += 1) {
    indexBySeq.set(prev[i].seq, i);
  }
  let changed = false;
  let needsSort = false;
  let lastSeq = prev.length > 0 ? prev[prev.length - 1].seq : -Infinity;
  const merged = [...prev];
  for (const ev of more) {
    const existingIdx = indexBySeq.get(ev.seq);
    if (existingIdx === undefined) {
      indexBySeq.set(ev.seq, merged.length);
      if (ev.seq < lastSeq) needsSort = true;
      else lastSeq = ev.seq;
      merged.push(ev);
      changed = true;
    } else {
      const curPayload = merged[existingIdx].payload as Record<string, unknown> | undefined;
      const nextPayload = ev.payload as Record<string, unknown> | undefined;
      const curRead = typeof curPayload?.botReadAt === 'string' ? curPayload.botReadAt : '';
      const nextRead = typeof nextPayload?.botReadAt === 'string' ? nextPayload.botReadAt : '';
      if (!curRead && nextRead) {
        merged[existingIdx] = ev;
        changed = true;
      }
    }
  }
  if (!changed) return prev;
  if (needsSort) {
    merged.sort((a, b) => a.seq - b.seq);
  }
  return merged;
}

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
