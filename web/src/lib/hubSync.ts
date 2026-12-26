import type { BotTaskEvent, ChatMessage } from '../types'; import { parseIsoMs } from './theme.ts'; const DIGITS_ONLY_RE = /^\d+$/; export const MAX_TASK_CHUNK_CHARS = 131_072; export const MAX_TASK_CHUNK_ENTRIES = 32; export const SSE_RECONNECT_BASE_MS = 3000; export const SSE_RECONNECT_MAX_MS = 30_000; export function nextSseReconnectDelayMs(attempt: number, baseMs = SSE_RECONNECT_BASE_MS, maxMs = SSE_RECONNECT_MAX_MS): number { const clamped = Math.max(0, Math.min(Math.floor(attempt), 10)); return Math.min(maxMs, baseMs * 2 ** clamped); } export function isSyntheticLocalMessage(m: ChatMessage | undefined | null): boolean { if (!m) return false; if (m.sendStatus === 'sending' || m.sendStatus === 'failed') { return true; } if (m.role === 'system' && (m.from === 'command' || m.from === 'error')) { return true; } const id = m.id || ''; return (id.startsWith('local-') || id.startsWith('local_') || id.startsWith('command_') || id.startsWith('error_')); }
export function mergeMessageUpdate(existing: ChatMessage, incoming: ChatMessage): ChatMessage { const merged: ChatMessage = { ...existing, ...incoming }; if (!incoming.text && existing.text) { merged.text = existing.text; } if (!incoming.botReadAt && existing.botReadAt) { merged.botReadAt = existing.botReadAt; } if (!isSyntheticLocalMessage(incoming)) { delete merged.sendStatus; delete merged.sendError; delete merged.localRetryPayload; } return merged; }
export function isLocalPlaceholderForClientMsgId(m: ChatMessage | undefined | null, clientMsgId: string): boolean {
  if (!m || !clientMsgId) return false;
  if (m.id === `local_${clientMsgId}`) return true;
  return isSyntheticLocalMessage(m) && m.clientMsgId === clientMsgId;
}
export function removeLocalPlaceholderByClientMsgId(list: ChatMessage[], clientMsgId: string): ChatMessage[] {
  if (!clientMsgId || list.length === 0) return list;
  let found = false;
  for (let i = 0; i < list.length; i += 1) {
    if (isLocalPlaceholderForClientMsgId(list[i], clientMsgId)) {
      found = true;
      break;
    }
  }
  if (!found) return list;
  return list.filter((m) => !isLocalPlaceholderForClientMsgId(m, clientMsgId));
}
export function upsertIncomingMessage(
  list: ChatMessage[],
  incoming: ChatMessage,
): { list: ChatMessage[]; replacedPlaceholder: boolean; changed: boolean } {
  const cmsgId = incoming.clientMsgId?.trim() || '';
  let existingIdIdx = -1;
  let placeholderIdx = -1;
  for (let i = list.length - 1; i >= 0; i -= 1) {
    const item = list[i];
    if (incoming.id && item.id === incoming.id && existingIdIdx < 0) {
      existingIdIdx = i;
    }
    if (cmsgId && isLocalPlaceholderForClientMsgId(item, cmsgId) && placeholderIdx < 0) {
      placeholderIdx = i;
    }
  }
  if (existingIdIdx >= 0) {
    const existing = list[existingIdIdx];
    const merged = mergeMessageUpdate(existing, incoming);
    const sameRef =
      existing.id === merged.id &&
      existing.text === merged.text &&
      existing.sessionId === merged.sessionId &&
      existing.turn === merged.turn &&
      existing.botReadAt === merged.botReadAt &&
      existing.sendStatus === merged.sendStatus &&
      existing.sendError === merged.sendError &&
      existing.media === merged.media;
    if (sameRef && placeholderIdx < 0) {
      return { list, replacedPlaceholder: false, changed: false };
    }
    const next: ChatMessage[] = [];
    for (let i = 0; i < list.length; i += 1) {
      if (i === existingIdIdx) {
        next.push(merged);
      } else if (cmsgId && isLocalPlaceholderForClientMsgId(list[i], cmsgId)) {
        continue;
      } else {
        next.push(list[i]);
      }
    }
    return { list: next, replacedPlaceholder: placeholderIdx >= 0, changed: true };
  }
  if (placeholderIdx >= 0) {
    const next: ChatMessage[] = [];
    for (let i = 0; i < list.length; i += 1) {
      if (i === placeholderIdx) {
        next.push(incoming);
      } else if (cmsgId && isLocalPlaceholderForClientMsgId(list[i], cmsgId)) {
        continue;
      } else {
        next.push(list[i]);
      }
    }
    return { list: next, replacedPlaceholder: true, changed: true };
  }
  const tail = list[list.length - 1];
  const inMs = parseIsoMs(incoming.createdAt);
  const tailMs = parseIsoMs(tail?.createdAt);
  if (Number.isFinite(inMs) && Number.isFinite(tailMs) && inMs < tailMs) {
    let idx = list.length;
    while (idx > 0) {
      const prevMs = parseIsoMs(list[idx - 1]?.createdAt);
      if (Number.isFinite(prevMs) && prevMs <= inMs) break;
      idx -= 1;
    }
    const next = [...list];
    next.splice(idx, 0, incoming);
    return { list: next, replacedPlaceholder: false, changed: true };
  }
  return { list: [...list, incoming], replacedPlaceholder: false, changed: true };
}
function findTimestampInsertIndex(out: ChatMessage[], mTs: number, isMonotonic: boolean): number {
  const len = out.length;
  if (isMonotonic) {
    let lo = 0;
    let hi = len;
    while (lo < hi) {
      const mid = (lo + hi) >>> 1;
      const t = parseIsoMs(out[mid].createdAt);
      if (Number.isFinite(t) && t > mTs) {
        hi = mid;
      } else {
        lo = mid + 1;
      }
    }
    return lo;
  }
  for (let i = 0; i < len; i += 1) {
    const t = parseIsoMs(out[i].createdAt);
    if (Number.isFinite(t) && t > mTs) return i;
  }
  return len;
}
export function mergeFetchedMessages(
  fetched: ChatMessage[], current: ChatMessage[], preFetchIds: ReadonlySet<string>, updatedIds?: ReadonlySet<string>
): ChatMessage[] {
  if (current.length === 0) return fetched;
  // Fast path: when no in-flight updates occurred and every current message aligns with
  // a prefix (or matching suffix) of fetched by id, nothing needs to be preserved or replaced.
  if ((!updatedIds || updatedIds.size === 0) && current.length <= fetched.length) {
    let prefixAligned = true;
    for (let i = 0; i < current.length; i += 1) {
      const cid = current[i].id;
      if (!cid || cid !== fetched[i].id) {
        prefixAligned = false;
        break;
      }
    }
    if (prefixAligned) return fetched;
    const offset = fetched.length - current.length;
    if (offset > 0) {
      let suffixAligned = true;
      for (let i = 0; i < current.length; i += 1) {
        const cid = current[i].id;
        if (!cid || cid !== fetched[i + offset].id) {
          suffixAligned = false;
          break;
        }
      }
      if (suffixAligned) return fetched;
    }
  }
  const fetchedIds = new Set<string>();
  const fetchedClientMsgIds = new Set<string>();
  for (const m of fetched) {
    if (m.id) fetchedIds.add(m.id);
    if (m.clientMsgId && !isSyntheticLocalMessage(m)) fetchedClientMsgIds.add(m.clientMsgId);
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
  const mergedFetched = currentUpdatedById && currentUpdatedById.size > 0
    ? fetched.map((m) => {
        if (m.id) {
          const newer = currentUpdatedById!.get(m.id);
          if (newer) { replacedAny = true; return newer; }
        }
        return m;
      })
    : fetched;
  const preserved: ChatMessage[] = [];
  for (const m of current) {
    if (!m.id || fetchedIds.has(m.id)) continue;
    if (isSyntheticLocalMessage(m) && m.clientMsgId && fetchedClientMsgIds.has(m.clientMsgId)) continue;
    if (!preFetchIds.has(m.id) || isSyntheticLocalMessage(m)) {
      preserved.push(m);
    }
  }
  if (!replacedAny && preserved.length === 0) return fetched;
  if (preserved.length === 0) return mergedFetched;
  const out = [...mergedFetched];
  let outMonotonic: boolean | null = null;
  const checkOutMonotonic = (): boolean => {
    if (outMonotonic !== null) return outMonotonic;
    let prev = -Infinity;
    for (let i = 0; i < out.length; i += 1) {
      const t = parseIsoMs(out[i].createdAt);
      if (!Number.isFinite(t) || t < prev) {
        outMonotonic = false;
        return false;
      }
      prev = t;
    }
    outMonotonic = true;
    return true;
  };
  for (const m of preserved) {
    if (isSyntheticLocalMessage(m) && m.createdAt) {
      const mTs = parseIsoMs(m.createdAt);
      if (Number.isFinite(mTs)) {
        const tailTs = out.length > 0 ? parseIsoMs(out[out.length - 1].createdAt) : Number.NaN;
        if (out.length === 0 || (Number.isFinite(tailTs) && tailTs <= mTs)) {
          out.push(m);
          continue;
        }
        const insertAt = findTimestampInsertIndex(out, mTs, checkOutMonotonic());
        if (insertAt === out.length) out.push(m);
        else out.splice(insertAt, 0, m);
        continue;
      }
    }
    out.push(m);
    outMonotonic = null;
  }
  return out;
}
export function appendBoundedTaskChunk(prev: Record<string, string>, taskId: string, chunk: string, maxChars = MAX_TASK_CHUNK_CHARS, maxEntries = MAX_TASK_CHUNK_ENTRIES): Record<string, string> {
  if (!taskId || !chunk) return prev;
  const existing = prev[taskId];
  const combined = (existing || '') + chunk;
  const bounded = combined.length > maxChars ? combined.slice(combined.length - maxChars) : combined;
  const keys = Object.keys(prev);
  const hasKey = existing !== undefined;
  if (hasKey && keys.length <= maxEntries && keys[keys.length - 1] === taskId) {
    return bounded === existing ? prev : { ...prev, [taskId]: bounded };
  }
  if (!hasKey && keys.length < maxEntries) {
    return { ...prev, [taskId]: bounded };
  }
  const otherCount = hasKey ? keys.length - 1 : keys.length;
  let skip = Math.max(0, otherCount - (maxEntries - 1));
  const next: Record<string, string> = {};
  for (let i = 0; i < keys.length; i += 1) {
    const k = keys[i];
    if (k === taskId) continue;
    if (skip > 0) { skip -= 1; continue; }
    next[k] = prev[k];
  }
  next[taskId] = bounded;
  return next;
}
export const MAX_TASK_LIVE_EVENTS = 200;
export function appendBoundedTaskLiveEvent(
  prev: Record<string, BotTaskEvent[]>,
  taskId: string,
  ev: BotTaskEvent,
  maxEvents = MAX_TASK_LIVE_EVENTS,
  maxEntries = MAX_TASK_CHUNK_ENTRIES
): Record<string, BotTaskEvent[]> {
  if (!taskId) return prev;
  const list = prev[taskId];
  if (list && list.length > 0) {
    const last = list[list.length - 1];
    if (last.seq === ev.seq) return prev;
    if (ev.seq < last.seq) {
      for (let i = list.length - 2; i >= 0; i -= 1) {
        if (list[i].seq === ev.seq) return prev;
      }
    }
  }
  let bounded: BotTaskEvent[];
  if (!list || list.length === 0) {
    bounded = [ev];
  } else if (list.length < maxEvents) {
    bounded = list.slice();
    bounded.push(ev);
  } else {
    bounded = list.slice(list.length - maxEvents + 1);
    bounded.push(ev);
  }
  if (list !== undefined) {
    return { ...prev, [taskId]: bounded };
  }
  const existingKeys = Object.keys(prev);
  if (existingKeys.length < maxEntries) {
    return { ...prev, [taskId]: bounded };
  }
  const next: Record<string, BotTaskEvent[]> = {};
  const keepCount = Math.max(0, maxEntries - 1);
  const startIdx = Math.max(0, existingKeys.length - keepCount);
  for (let i = startIdx; i < existingKeys.length; i += 1) {
    const k = existingKeys[i];
    if (k === taskId) continue;
    next[k] = prev[k];
  }
  next[taskId] = bounded;
  return next;
}
const sortedTaskEventArrays = new WeakSet<BotTaskEvent[]>();
function bsearchTaskEventSeq(arr: BotTaskEvent[], seq: number): number {
  let lo = 0;
  let hi = arr.length - 1;
  while (lo <= hi) {
    const mid = (lo + hi) >>> 1;
    const s = arr[mid].seq;
    if (s === seq) return mid;
    if (s < seq) lo = mid + 1;
    else hi = mid - 1;
  }
  return -1;
}
function hasBotReadAt(ev: BotTaskEvent): boolean {
  const p = ev.payload as Record<string, unknown> | undefined;
  return typeof p?.botReadAt === 'string' && p.botReadAt.length > 0;
}
export function mergeTaskEventsBySeq(prev: BotTaskEvent[], more: BotTaskEvent[]): BotTaskEvent[] {
  if (more.length === 0) return prev;
  const prevLen = prev.length;
  const prevSorted = prevLen <= 1 || sortedTaskEventArrays.has(prev);
  if (prevSorted) {
    // Fast path 1: strictly monotonic ascending append (hot path on live SSE / poll bursts)
    if (prevLen === 0 || more[0].seq > prev[prevLen - 1].seq) {
      let strictlyAsc = true;
      for (let i = 1; i < more.length; i += 1) {
        if (more[i].seq <= more[i - 1].seq) { strictlyAsc = false; break; }
      }
      if (strictlyAsc) {
        const out = prevLen === 0 ? more.slice() : prev.concat(more);
        sortedTaskEventArrays.add(out);
        return out;
      }
    }
    // Fast path 2: small batch already present in sorted prev with no botReadAt upgrade (zero allocations)
    if (prevLen > 0 && more.length <= 32) {
      let allUnchanged = true;
      for (let i = 0; i < more.length; i += 1) {
        const ev = more[i];
        const idx = bsearchTaskEventSeq(prev, ev.seq);
        if (idx < 0 || (!hasBotReadAt(prev[idx]) && hasBotReadAt(ev))) {
          allUnchanged = false;
          break;
        }
      }
      if (allUnchanged) return prev;
    }
  }
  const indexBySeq = new Map<number, number>();
  let prevWasSorted = true;
  for (let i = 0; i < prevLen; i += 1) {
    if (i > 0 && prev[i].seq < prev[i - 1].seq) prevWasSorted = false;
    indexBySeq.set(prev[i].seq, i);
  }
  if (prevWasSorted && prevLen > 1) sortedTaskEventArrays.add(prev);
  let changed = false;
  let needsSort = false;
  let lastSeq = prevLen > 0 ? prev[prevLen - 1].seq : -Infinity;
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
      if (!hasBotReadAt(merged[existingIdx]) && hasBotReadAt(ev)) {
        merged[existingIdx] = ev;
        changed = true;
      }
    }
  }
  if (!changed) return prev;
  if (needsSort) {
    merged.sort((a, b) => a.seq - b.seq);
    sortedTaskEventArrays.add(merged);
  } else if (prevWasSorted) {
    sortedTaskEventArrays.add(merged);
  }
  return merged;
}
export function findLongestSuffixPrefixOverlap(a: string, b: string): number {
  const maxLen = Math.min(a.length, b.length); if (maxLen === 0) return 0; if (b.startsWith(a)) return a.length; if (a.endsWith(b)) return b.length; const anchorLen = 32; if (maxLen >= anchorLen) { const anchor = a.slice(a.length - anchorLen); let searchFrom = maxLen - anchorLen; let tries = 0; while (searchFrom >= 0 && tries < 64) { const idx = b.lastIndexOf(anchor, searchFrom); if (idx < 0) break; const candLen = idx + anchorLen; if (a.charCodeAt(a.length - candLen) === b.charCodeAt(0) && a.endsWith(b.slice(0, candLen))) { return candLen; } searchFrom = idx - 1; tries += 1; } if (tries >= 64) { const pat = b.slice(0, maxLen); const lps = new Int32Array(pat.length); for (let i = 1, len = 0; i < pat.length; ) { if (pat.charCodeAt(i) === pat.charCodeAt(len)) { lps[i++] = ++len; } else if (len > 0) { len = lps[len - 1]; } else { lps[i++] = 0; } } const startA = a.length - maxLen; let j = 0; for (let i = startA; i < a.length; ) { if (a.charCodeAt(i) === pat.charCodeAt(j)) { i++; j++; if (j === pat.length) return j; } else if (j > 0) { j = lps[j - 1]; } else { i++; } } return j; } }
  const smallCap = Math.min(anchorLen - 1, maxLen); for (let k = smallCap; k >= 1; k--) { if (a.charCodeAt(a.length - k) === b.charCodeAt(0) && a.endsWith(b.slice(0, k))) { return k; } } return 0;
}
export function extractBoundedChunkDelta(prevChunk: string, nextChunk: string): { delta: string; reset: boolean; } { if (!nextChunk) return { delta: '', reset: true }; if (nextChunk === prevChunk) return { delta: '', reset: false }; if (!prevChunk) return { delta: nextChunk, reset: false }; if (nextChunk.startsWith(prevChunk)) { return { delta: nextChunk.slice(prevChunk.length), reset: false }; } const overlap = findLongestSuffixPrefixOverlap(prevChunk, nextChunk); if (overlap > 0) { return { delta: nextChunk.slice(overlap), reset: false }; } return { delta: nextChunk, reset: true }; }
export function extractPersistedTurnChunks(events: BotTaskEvent[]): string { let lastAssistantIdx = -1; for (let i = events.length - 1; i >= 0; i--) { const ev = events[i]; if (ev.eventType === 'message' && typeof ev.payload === 'object' && ev.payload !== null && (ev.payload as Record<string, unknown>).role === 'assistant') { lastAssistantIdx = i; break; } } let text = ''; for (let i = lastAssistantIdx + 1; i < events.length; i++) { const ev = events[i]; if (ev.eventType === 'chunk' && typeof ev.payload === 'object' && ev.payload !== null) { const c = (ev.payload as Record<string, unknown>).chunk; if (typeof c === 'string') text += c; } } return text; }
export function reconcileLiveTailWithPersisted(liveTail: string, persistedChunks: string, clearIfDisjoint: boolean): string { if (!liveTail || !persistedChunks) return liveTail; if (liveTail.startsWith(persistedChunks)) { return liveTail.slice(persistedChunks.length); } const overlap = findLongestSuffixPrefixOverlap(persistedChunks, liveTail); if (overlap > 0) { return liveTail.slice(overlap); } return clearIfDisjoint ? '' : liveTail; } export function parseSseEventSeq(rawId: unknown): number { if (typeof rawId === 'number') { return Number.isSafeInteger(rawId) && rawId >= 0 ? rawId : Number.NaN; } if (typeof rawId !== 'string') return Number.NaN; const trimmed = rawId.trim(); if (!trimmed) return Number.NaN; const sep = trimmed.indexOf(':'); if (sep === 0) return Number.NaN; const seqPart = sep > 0 ? trimmed.slice(sep + 1) : trimmed; if (!DIGITS_ONLY_RE.test(seqPart)) return Number.NaN; const parsed = Number(seqPart); return Number.isSafeInteger(parsed) ? parsed : Number.NaN; }
export function advanceEventSeqCursor(prevSeq: number, rawId: unknown): { nextCursor: number; regressed: boolean; } { const seq = parseSseEventSeq(rawId); if (!Number.isFinite(seq) || seq <= 0) { return { nextCursor: prevSeq, regressed: false }; } if (prevSeq > 0 && seq < prevSeq) { return { nextCursor: seq, regressed: true }; } if (seq > prevSeq) { return { nextCursor: seq, regressed: false }; } return { nextCursor: prevSeq, regressed: false }; }
