import type { BotStatus, BotTaskEvent, ChatMessage } from '../types'; import { parseIsoMs } from './theme.ts'; const DIGITS_ONLY_RE = /^\d+$/; export const MAX_TASK_CHUNK_CHARS = 131_072; export const MAX_TASK_CHUNK_ENTRIES = 32; export const SSE_RECONNECT_BASE_MS = 3000; export const SSE_RECONNECT_MAX_MS = 30_000; export function nextSseReconnectDelayMs(attempt: number, baseMs = SSE_RECONNECT_BASE_MS, maxMs = SSE_RECONNECT_MAX_MS): number { const clamped = Math.max(0, Math.min(Math.floor(attempt), 10)); return Math.min(maxMs, baseMs * 2 ** clamped); } export function isSyntheticLocalMessage(m: ChatMessage | undefined | null): boolean { if (!m) return false; if (m.sendStatus === 'sending' || m.sendStatus === 'failed' || m.sendStatus === 'accepted_queued' || m.sendStatus === 'accepted_durable_pending') { return true; } if (m.role === 'system' && (m.from === 'command' || m.from === 'error')) { return true; } const id = m.id || ''; return (id.startsWith('local-') || id.startsWith('local_') || id.startsWith('command_') || id.startsWith('error_')); }
export function mergeMessageUpdate(existing: ChatMessage, incoming: ChatMessage): ChatMessage {
  const merged: ChatMessage = { ...existing, ...incoming };
  if (!incoming.text && existing.text) {
    merged.text = existing.text;
  }
  if (!incoming.botReadAt && existing.botReadAt) {
    merged.botReadAt = existing.botReadAt;
  }
  if (!incoming.modelFallback && existing.modelFallback) {
    merged.modelFallback = existing.modelFallback;
  }
  if (!incoming.interrupted && existing.interrupted) {
    merged.interrupted = existing.interrupted;
  }
  if (!incoming.interruptedReason && existing.interruptedReason) {
    merged.interruptedReason = existing.interruptedReason;
  }
  if (!isSyntheticLocalMessage(incoming)) {
    if ('sendStatus' in merged) delete merged.sendStatus;
    if ('sendError' in merged) delete merged.sendError;
    if ('localRetryPayload' in merged) delete merged.localRetryPayload;
  }
  return merged;
}
export const LEGACY_FALLBACK_BACKWARD_SKEW_SENDING_MS = 15_000;
export const LEGACY_FALLBACK_BACKWARD_SKEW_FAILED_MS = 2_000;
export const LEGACY_FALLBACK_FORWARD_WINDOW_MS = 120_000;

export function normalizedLocalClientMsgId(m: ChatMessage | undefined | null): string {
  if (!m) return '';
  const raw = typeof m.clientMsgId === 'string' ? m.clientMsgId.trim() : '';
  if (raw) return raw;
  const id = m.id || '';
  if (id.startsWith('local_')) {
    return id.slice(6).trim();
  }
  return '';
}

function isMediaImage(item: { kind?: string; mimeType?: string }): boolean {
  if (item.kind === 'image') return true;
  if (item.kind === 'file') return false;
  return Boolean(item.mimeType && item.mimeType.startsWith('image/'));
}

export function mediaMatchesForFallback(
  localMedia: ChatMessage['media'],
  remoteMedia: ChatMessage['media'],
): boolean {
  const a = Array.isArray(localMedia) ? localMedia : [];
  const b = Array.isArray(remoteMedia) ? remoteMedia : [];
  if (a.length !== b.length) return false;
  if (a.length === 0) return true;
  const used = new Array<boolean>(b.length).fill(false);
  for (let i = 0; i < a.length; i += 1) {
    const lhs = a[i];
    const lhsId = (lhs.id || '').trim();
    const lhsName = (lhs.name || '').trim().toLowerCase();
    const lhsImg = isMediaImage(lhs);
    let matchedIdx = -1;
    for (let j = 0; j < b.length; j += 1) {
      if (used[j]) continue;
      const rhs = b[j];
      const rhsId = (rhs.id || '').trim();
      if (lhsId && rhsId && lhsId === rhsId) {
        matchedIdx = j;
        break;
      }
      if (lhsImg === isMediaImage(rhs)) {
        const rhsName = (rhs.name || '').trim().toLowerCase();
        if (lhsName && rhsName) {
          if (lhsName === rhsName) {
            matchedIdx = j;
            break;
          }
        } else if (lhs.size != null && lhs.size === rhs.size) {
          matchedIdx = j;
          break;
        } else if (!lhsName && !rhsName && lhs.size == null && rhs.size == null) {
          matchedIdx = j;
          break;
        }
      }
    }
    if (matchedIdx < 0) return false;
    used[matchedIdx] = true;
  }
  return true;
}

export function isLegacyFallbackMatch(local: ChatMessage, remote: ChatMessage): boolean {
  if (!local || !remote) return false;
  if (isSyntheticLocalMessage(remote) || remote.role !== 'user') return false;
  const remoteCid = typeof remote.clientMsgId === 'string' ? remote.clientMsgId.trim() : '';
  if (remoteCid) return false;
  if (!isSyntheticLocalMessage(local) || local.role !== 'user') return false;

  const localBot = (local.botId || '').trim();
  const remoteBot = (remote.botId || '').trim();
  if (localBot && remoteBot && localBot !== remoteBot) return false;

  if ((local.text || '').trim() !== (remote.text || '').trim()) return false;
  const localReply = (local.replyTo?.messageId || '').trim();
  const remoteReply = (remote.replyTo?.messageId || '').trim();
  if (localReply !== remoteReply) return false;

  if (!mediaMatchesForFallback(local.media, remote.media)) return false;

  const localMs = parseIsoMs(local.createdAt);
  const remoteMs = parseIsoMs(remote.createdAt);
  if (Number.isFinite(localMs) && Number.isFinite(remoteMs)) {
    const delta = remoteMs - localMs;
    if (delta > LEGACY_FALLBACK_FORWARD_WINDOW_MS) return false;
    const minDelta =
      local.sendStatus === 'failed'
        ? -LEGACY_FALLBACK_BACKWARD_SKEW_FAILED_MS
        : -LEGACY_FALLBACK_BACKWARD_SKEW_SENDING_MS;
    return delta >= minDelta;
  }
  return local.sendStatus !== 'failed';
}

export function findMatchingLocalPlaceholderIndex(
  list: ChatMessage[],
  incoming: ChatMessage,
  opts?: { serverSupportsClientMsgIDEcho?: boolean },
): number {
  if (!incoming || isSyntheticLocalMessage(incoming)) return -1;
  const cmsgId = typeof incoming.clientMsgId === 'string' ? incoming.clientMsgId.trim() : '';
  if (cmsgId) {
    for (let i = list.length - 1; i >= 0; i -= 1) {
      if (isLocalPlaceholderForClientMsgId(list[i], cmsgId)) return i;
    }
    return -1;
  }
  if (opts?.serverSupportsClientMsgIDEcho) return -1;
  if (incoming.role !== 'user') return -1;
  let firstFailedIdx = -1;
  for (let i = 0; i < list.length; i += 1) {
    const item = list[i];
    if (!isSyntheticLocalMessage(item) || !isLegacyFallbackMatch(item, incoming)) continue;
    if (item.sendStatus !== 'failed') return i;
    if (firstFailedIdx < 0) firstFailedIdx = i;
  }
  return firstFailedIdx;
}

export function findFallbackMatchedLocalIndices(
  candidates: ChatMessage[],
  serverMessages: ChatMessage[],
  opts: { preExistingServerIds?: ReadonlySet<string>; sameListServerOrder?: boolean; serverSupportsClientMsgIDEcho?: boolean } = {},
): Set<number> {
  const matched = new Set<number>();
  if (opts.serverSupportsClientMsgIDEcho) return matched;
  if (candidates.length === 0 || serverMessages.length === 0) return matched;
  let pendingCandidates: number[] | null = null;
  let failedCandidates: number[] | null = null;
  for (let cIdx = 0; cIdx < candidates.length; cIdx += 1) {
    const local = candidates[cIdx];
    if (!isSyntheticLocalMessage(local) || local.role !== 'user') continue;
    if (local.sendStatus === 'failed') {
      if (!failedCandidates) failedCandidates = [];
      failedCandidates.push(cIdx);
    } else {
      if (!pendingCandidates) pendingCandidates = [];
      pendingCandidates.push(cIdx);
    }
  }
  if (!pendingCandidates && !failedCandidates) return matched;

  interface IndexedServerUser {
    sIdx: number;
    remote: ChatMessage;
    botId: string;
    replyId: string;
    ms: number;
    used: boolean;
  }
  const serverByText = new Map<string, IndexedServerUser[]>();
  for (let sIdx = 0; sIdx < serverMessages.length; sIdx += 1) {
    const remote = serverMessages[sIdx];
    if (!remote || isSyntheticLocalMessage(remote) || remote.role !== 'user') continue;
    const remoteCid = typeof remote.clientMsgId === 'string' ? remote.clientMsgId.trim() : '';
    if (remoteCid) continue;
    const text = (remote.text || '').trim();
    const entry: IndexedServerUser = {
      sIdx,
      remote,
      botId: (remote.botId || '').trim(),
      replyId: (remote.replyTo?.messageId || '').trim(),
      ms: parseIsoMs(remote.createdAt),
      used: false,
    };
    const bucket = serverByText.get(text);
    if (bucket) bucket.push(entry);
    else serverByText.set(text, [entry]);
  }
  if (serverByText.size === 0) return matched;

  const { preExistingServerIds, sameListServerOrder } = opts;
  const matchGroup = (group: number[] | null, isFailed: boolean): void => {
    if (!group) return;
    for (let g = 0; g < group.length; g += 1) {
      const cIdx = group[g];
      const local = candidates[cIdx];
      const bucket = serverByText.get((local.text || '').trim());
      if (!bucket) continue;
      const localBot = (local.botId || '').trim();
      const localReply = (local.replyTo?.messageId || '').trim();
      const localMs = parseIsoMs(local.createdAt);
      const localMsFinite = Number.isFinite(localMs);
      const minDelta = isFailed
        ? -LEGACY_FALLBACK_BACKWARD_SKEW_FAILED_MS
        : -LEGACY_FALLBACK_BACKWARD_SKEW_SENDING_MS;
      let chosen: IndexedServerUser | null = null;
      let bestAbsDelta = Infinity;
      for (let b = 0; b < bucket.length; b += 1) {
        const cand = bucket[b];
        if (cand.used) continue;
        if (localBot && cand.botId && localBot !== cand.botId) continue;
        if (localReply !== cand.replyId) continue;
        if (isFailed) {
          if (cand.remote.id && preExistingServerIds?.has(cand.remote.id)) continue;
          if (sameListServerOrder && cand.sIdx < cIdx) {
            if (localMsFinite && Number.isFinite(cand.ms) && cand.ms < localMs) continue;
          }
        }
        const remoteMsFinite = Number.isFinite(cand.ms);
        if (localMsFinite && remoteMsFinite) {
          const delta = cand.ms - localMs;
          if (delta > LEGACY_FALLBACK_FORWARD_WINDOW_MS || delta < minDelta) continue;
        } else if (isFailed) {
          continue;
        }
        if (!mediaMatchesForFallback(local.media, cand.remote.media)) continue;
        const absDelta = localMsFinite && remoteMsFinite ? Math.abs(cand.ms - localMs) : Number.MAX_SAFE_INTEGER;
        if (absDelta < bestAbsDelta) {
          bestAbsDelta = absDelta;
          chosen = cand;
        }
      }
      if (chosen) {
        chosen.used = true;
        matched.add(cIdx);
      }
    }
  };
  matchGroup(pendingCandidates, false);
  matchGroup(failedCandidates, true);
  return matched;
}

export function isLocalPlaceholderForClientMsgId(m: ChatMessage | undefined | null, clientMsgId: string): boolean {
  if (!m || !clientMsgId) return false;
  if (m.id === `local_${clientMsgId}`) return true;
  return isSyntheticLocalMessage(m) && normalizedLocalClientMsgId(m) === clientMsgId;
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
  opts?: { serverSupportsClientMsgIDEcho?: boolean },
): { list: ChatMessage[]; replacedPlaceholder: boolean; matchedClientMsgId?: string; changed: boolean } {
  const cmsgId = incoming.clientMsgId?.trim() || '';
  const incomingIsSynthetic = isSyntheticLocalMessage(incoming);
  let existingIdIdx = -1;
  if (incoming.id) {
    for (let i = list.length - 1; i >= 0; i -= 1) {
      if (list[i].id === incoming.id) {
        existingIdIdx = i;
        break;
      }
    }
  }
  if (existingIdIdx < 0 && !incomingIsSynthetic && cmsgId) {
    for (let i = list.length - 1; i >= 0; i -= 1) {
      const m = list[i];
      if (!isSyntheticLocalMessage(m) && (m.clientMsgId?.trim() || '') === cmsgId) {
        existingIdIdx = i;
        break;
      }
    }
  }
  const placeholderIdx = findMatchingLocalPlaceholderIndex(list, incoming, opts);
  const matchedClientMsgId =
    placeholderIdx >= 0 ? normalizedLocalClientMsgId(list[placeholderIdx]) || cmsgId : cmsgId;
  if (existingIdIdx >= 0) {
    const existing = list[existingIdIdx];
    const isCrossHostClientDup = Boolean(incoming.id && existing.id !== incoming.id);
    const hasDistinctPlaceholder = placeholderIdx >= 0 && placeholderIdx !== existingIdIdx;
    if (!hasDistinctPlaceholder && !isCrossHostClientDup) {
      const nextText = !incoming.text && existing.text ? existing.text : incoming.text;
      const nextBotReadAt = !incoming.botReadAt && existing.botReadAt ? existing.botReadAt : incoming.botReadAt;
      const nextSendStatus = incomingIsSynthetic
        ? ('sendStatus' in incoming ? incoming.sendStatus : existing.sendStatus)
        : undefined;
      const nextSendError = incomingIsSynthetic
        ? ('sendError' in incoming ? incoming.sendError : existing.sendError)
        : undefined;
      const nextSessionId = 'sessionId' in incoming ? incoming.sessionId : existing.sessionId;
      const nextTurn = 'turn' in incoming ? incoming.turn : existing.turn;
      const nextMedia = 'media' in incoming ? incoming.media : existing.media;
      const nextModelFallback = !incoming.modelFallback && existing.modelFallback ? existing.modelFallback : incoming.modelFallback;
      const nextInterrupted = !incoming.interrupted && existing.interrupted ? existing.interrupted : incoming.interrupted;
      const nextInterruptedReason = !incoming.interruptedReason && existing.interruptedReason ? existing.interruptedReason : incoming.interruptedReason;
      const nextNotice = !incoming.notice && existing.notice ? existing.notice : incoming.notice;
      if (
        existing.id === incoming.id &&
        existing.text === nextText &&
        existing.sessionId === nextSessionId &&
        existing.turn === nextTurn &&
        existing.botReadAt === nextBotReadAt &&
        existing.sendStatus === nextSendStatus &&
        existing.sendError === nextSendError &&
        existing.media === nextMedia &&
        existing.modelFallback === nextModelFallback &&
        existing.interrupted === nextInterrupted &&
        existing.interruptedReason === nextInterruptedReason &&
        existing.notice === nextNotice
      ) {
        return { list, replacedPlaceholder: false, matchedClientMsgId: matchedClientMsgId || undefined, changed: false };
      }
    }
    const rawMerged = mergeMessageUpdate(existing, incoming);
    const merged: ChatMessage = isCrossHostClientDup
      ? {
          ...rawMerged,
          id: existing.id,
          createdAt: existing.createdAt,
          originHost: existing.originHost,
        }
      : rawMerged;
    const sameRef =
      existing.id === merged.id &&
      existing.text === merged.text &&
      existing.sessionId === merged.sessionId &&
      existing.turn === merged.turn &&
      existing.botReadAt === merged.botReadAt &&
      existing.sendStatus === merged.sendStatus &&
      existing.sendError === merged.sendError &&
      existing.media === merged.media &&
      existing.modelFallback === merged.modelFallback &&
      existing.interrupted === merged.interrupted &&
      existing.interruptedReason === merged.interruptedReason;
    if (sameRef && !hasDistinctPlaceholder) {
      return { list, replacedPlaceholder: false, matchedClientMsgId: matchedClientMsgId || undefined, changed: false };
    }
    const next: ChatMessage[] = [];
    for (let i = 0; i < list.length; i += 1) {
      if (i === existingIdIdx) {
        next.push(merged);
      } else if (
        i === placeholderIdx ||
        (matchedClientMsgId && isLocalPlaceholderForClientMsgId(list[i], matchedClientMsgId))
      ) {
        continue;
      } else {
        next.push(list[i]);
      }
    }
    return {
      list: next,
      replacedPlaceholder: hasDistinctPlaceholder,
      matchedClientMsgId: matchedClientMsgId || undefined,
      changed: true,
    };
  }
  if (placeholderIdx >= 0) {
    const next: ChatMessage[] = [];
    for (let i = 0; i < list.length; i += 1) {
      if (i === placeholderIdx) {
        next.push(incoming);
      } else if (matchedClientMsgId && isLocalPlaceholderForClientMsgId(list[i], matchedClientMsgId)) {
        continue;
      } else {
        next.push(list[i]);
      }
    }
    return {
      list: next,
      replacedPlaceholder: true,
      matchedClientMsgId: matchedClientMsgId || undefined,
      changed: true,
    };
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
    return { list: next, replacedPlaceholder: false, matchedClientMsgId: matchedClientMsgId || undefined, changed: true };
  }
  return { list: [...list, incoming], replacedPlaceholder: false, matchedClientMsgId: matchedClientMsgId || undefined, changed: true };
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
export function deduplicateDurableMessagesByClientMsgId(messages: ChatMessage[]): ChatMessage[] {
  if (messages.length <= 1) return messages;
  const seen = new Set<string>();
  let hasDup = false;
  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    if (isSyntheticLocalMessage(m)) continue;
    const cid = m.clientMsgId?.trim() || '';
    if (!cid) continue;
    if (seen.has(cid)) {
      hasDup = true;
      break;
    }
    seen.add(cid);
  }
  if (!hasDup) return messages;
  const indexByCid = new Map<string, number>();
  const out: ChatMessage[] = [];
  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    if (!isSyntheticLocalMessage(m)) {
      const cid = m.clientMsgId?.trim() || '';
      if (cid) {
        const existingPos = indexByCid.get(cid);
        if (existingPos !== undefined) {
          const canon = out[existingPos];
          const nextBotReadAt = !canon.botReadAt && m.botReadAt ? m.botReadAt : canon.botReadAt;
          const nextSteered = !canon.steered && m.steered ? true : canon.steered;
          const nextReplyTo = !canon.replyTo && m.replyTo ? m.replyTo : canon.replyTo;
          if (nextBotReadAt !== canon.botReadAt || nextSteered !== canon.steered || nextReplyTo !== canon.replyTo) {
            out[existingPos] = { ...canon, botReadAt: nextBotReadAt, steered: nextSteered, replyTo: nextReplyTo };
          }
          continue;
        }
        indexByCid.set(cid, out.length);
      }
    }
    out.push(m);
  }
  return out;
}
export function mergeFetchedMessages(
  fetched: ChatMessage[],
  current: ChatMessage[],
  preFetchIds: ReadonlySet<string>,
  updatedIds?: ReadonlySet<string>,
  opts?: {
    serverSupportsClientMsgIDEcho?: boolean;
    protectedIds?: ReadonlySet<string>;
    protectedClientMsgIds?: ReadonlySet<string>;
  },
): ChatMessage[] {
  const dedupedFetched = deduplicateDurableMessagesByClientMsgId(fetched);
  if (current.length === 0) return dedupedFetched;
  const hasProtected = Boolean((opts?.protectedIds && opts.protectedIds.size > 0) || (opts?.protectedClientMsgIds && opts.protectedClientMsgIds.size > 0));
  // Fast path: when no in-flight updates or protected pending messages occurred and every current message aligns with
  // a prefix (or matching suffix) of fetched by id, nothing needs to be preserved or replaced.
  if (!hasProtected && (!updatedIds || updatedIds.size === 0) && current.length <= dedupedFetched.length) {
    let prefixAligned = true;
    for (let i = 0; i < current.length; i += 1) {
      const cid = current[i].id;
      if (!cid || cid !== dedupedFetched[i].id) {
        prefixAligned = false;
        break;
      }
    }
    if (prefixAligned) return dedupedFetched;
    const offset = dedupedFetched.length - current.length;
    if (offset > 0) {
      let suffixAligned = true;
      for (let i = 0; i < current.length; i += 1) {
        const cid = current[i].id;
        if (!cid || cid !== dedupedFetched[i + offset].id) {
          suffixAligned = false;
          break;
        }
      }
      if (suffixAligned) return dedupedFetched;
    }
  }
  const fetchedIds = new Set<string>();
  const fetchedClientMsgIds = new Set<string>();
  for (const m of dedupedFetched) {
    if (m.id) fetchedIds.add(m.id);
    const trimmedCid = !isSyntheticLocalMessage(m) ? (m.clientMsgId?.trim() || '') : '';
    if (trimmedCid) fetchedClientMsgIds.add(trimmedCid);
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
    ? dedupedFetched.map((m) => {
        if (m.id) {
          const newer = currentUpdatedById!.get(m.id);
          if (newer) { replacedAny = true; return newer; }
        }
        return m;
      })
    : dedupedFetched;
  const fallbackMatchedCurrent = findFallbackMatchedLocalIndices(current, mergedFetched, {
    preExistingServerIds: preFetchIds,
    serverSupportsClientMsgIDEcho: opts?.serverSupportsClientMsgIDEcho,
  });
  const preserved: ChatMessage[] = [];
  for (let i = 0; i < current.length; i += 1) {
    const m = current[i];
    if (!m.id || fetchedIds.has(m.id)) continue;
    const isSynthetic = isSyntheticLocalMessage(m);
    const cid = normalizedLocalClientMsgId(m);
    if (cid && fetchedClientMsgIds.has(cid)) continue;
    if (isSynthetic && fallbackMatchedCurrent.has(i)) continue;
    const isProtected =
      m.sendStatus === 'accepted_durable_pending' ||
      Boolean(opts?.protectedIds?.has(m.id)) ||
      Boolean(cid && opts?.protectedClientMsgIds?.has(cid));
    if (!preFetchIds.has(m.id) || isSynthetic || isProtected) {
      preserved.push(m);
      if (!isSynthetic && cid) fetchedClientMsgIds.add(cid);
    }
  }
  if (!replacedAny && preserved.length === 0) return dedupedFetched;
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
    if (m.createdAt) {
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
export function reconcileLiveTailWithPersisted(liveTail: string, persistedChunks: string, clearIfDisjoint: boolean): string { if (!liveTail || !persistedChunks) return liveTail; if (liveTail.startsWith(persistedChunks)) { return liveTail.slice(persistedChunks.length); } const overlap = findLongestSuffixPrefixOverlap(persistedChunks, liveTail); if (overlap > 0) { return liveTail.slice(overlap); } return clearIfDisjoint ? '' : liveTail; } export interface ParsedSseCursor {
  epoch: string;
  seq: number;
}

export function parseSseEventCursor(raw: unknown): ParsedSseCursor {
  if (typeof raw === 'number') {
    return {
      epoch: '',
      seq: Number.isSafeInteger(raw) && raw >= 0 ? raw : Number.NaN,
    };
  }
  if (typeof raw !== 'string') return { epoch: '', seq: Number.NaN };
  const trimmed = raw.trim();
  if (!trimmed) return { epoch: '', seq: Number.NaN };
  const sep = trimmed.indexOf(':');
  if (sep === 0) return { epoch: '', seq: Number.NaN };
  if (sep > 0) {
    const epoch = trimmed.slice(0, sep);
    const seqPart = trimmed.slice(sep + 1);
    if (!DIGITS_ONLY_RE.test(seqPart)) return { epoch: '', seq: Number.NaN };
    const seq = Number(seqPart);
    return Number.isSafeInteger(seq) ? { epoch, seq } : { epoch: '', seq: Number.NaN };
  }
  if (!DIGITS_ONLY_RE.test(trimmed)) return { epoch: '', seq: Number.NaN };
  const seq = Number(trimmed);
  return Number.isSafeInteger(seq) ? { epoch: '', seq } : { epoch: '', seq: Number.NaN };
}

export function parseSseEventSeq(rawId: unknown): number {
  return parseSseEventCursor(rawId).seq;
}

export interface BootstrapCursorState {
  lastEventCursor: string;
  lastEventId: number;
  bootstrapFloorEpoch: string;
  bootstrapFloorSeq: number;
}

export function advanceBootstrapCursorState(
  cur: BootstrapCursorState,
  boot?: { eventCursor?: string; eventSeq?: number } | null,
): BootstrapCursorState {
  if (!boot) return cur;
  const rawCursor = (boot.eventCursor || '').trim();
  const parsedCursor = parseSseEventCursor(rawCursor);
  const bootEpoch = parsedCursor.epoch;
  const bootSeq =
    typeof boot.eventSeq === 'number' && Number.isFinite(boot.eventSeq) && boot.eventSeq > 0
      ? Math.floor(boot.eventSeq)
      : Number.isFinite(parsedCursor.seq) && parsedCursor.seq > 0
        ? parsedCursor.seq
        : 0;
  const effectiveCursor = rawCursor || (bootSeq > 0 ? String(bootSeq) : '');
  if (bootSeq <= 0 && !effectiveCursor) return cur;

  const curParsed = parseSseEventCursor(cur.lastEventCursor);
  const cursorEpochChanged = Boolean(bootEpoch && curParsed.epoch && bootEpoch !== curParsed.epoch);
  let nextLastEventCursor = cur.lastEventCursor;
  let nextLastEventId = cur.lastEventId;
  if (cursorEpochChanged) {
    nextLastEventCursor = effectiveCursor;
    nextLastEventId = bootSeq;
  } else if (
    !cur.lastEventCursor ||
    bootSeq > cur.lastEventId ||
    (bootEpoch && !curParsed.epoch && bootSeq >= cur.lastEventId)
  ) {
    nextLastEventCursor = effectiveCursor || cur.lastEventCursor;
    nextLastEventId = Math.max(cur.lastEventId, bootSeq);
  }

  const floorEpochChanged = Boolean(
    bootEpoch && cur.bootstrapFloorEpoch && bootEpoch !== cur.bootstrapFloorEpoch,
  );
  let nextFloorEpoch = cur.bootstrapFloorEpoch;
  let nextFloorSeq = cur.bootstrapFloorSeq;
  if (floorEpochChanged) {
    nextFloorEpoch = bootEpoch;
    nextFloorSeq = bootSeq;
  } else if (
    bootSeq > cur.bootstrapFloorSeq ||
    (bootEpoch && !cur.bootstrapFloorEpoch && bootSeq >= cur.bootstrapFloorSeq)
  ) {
    nextFloorEpoch = bootEpoch || cur.bootstrapFloorEpoch;
    nextFloorSeq = Math.max(cur.bootstrapFloorSeq, bootSeq);
  }

  if (
    nextLastEventCursor === cur.lastEventCursor &&
    nextLastEventId === cur.lastEventId &&
    nextFloorEpoch === cur.bootstrapFloorEpoch &&
    nextFloorSeq === cur.bootstrapFloorSeq
  ) {
    return cur;
  }
  return {
    lastEventCursor: nextLastEventCursor,
    lastEventId: nextLastEventId,
    bootstrapFloorEpoch: nextFloorEpoch,
    bootstrapFloorSeq: nextFloorSeq,
  };
}

export function shouldDropStaleReplayEvent(
  floorEpoch: string,
  floorSeq: number,
  lastEventId: unknown,
  payloadSeq: unknown,
): boolean {
  if (floorSeq <= 0) return false;
  const parsedLast = parseSseEventCursor(lastEventId);
  const evEpoch = parsedLast.epoch;
  const evSeq =
    Number.isFinite(parsedLast.seq) && parsedLast.seq > 0
      ? parsedLast.seq
      : typeof payloadSeq === 'number' && Number.isFinite(payloadSeq) && payloadSeq > 0
        ? Math.floor(payloadSeq)
        : 0;
  if (evSeq <= 0) return false;
  if (floorEpoch && evEpoch && floorEpoch !== evEpoch) return false;
  return evSeq <= floorSeq;
}

export function advanceSseCursorString(
  curCursor: string,
  curSeq: number,
  incomingLastEventId: unknown,
): string {
  if (typeof incomingLastEventId !== 'string') return curCursor;
  const trimmed = incomingLastEventId.trim();
  if (!trimmed) return curCursor;
  if (!curCursor) return trimmed;
  const inc = parseSseEventCursor(trimmed);
  const cur = parseSseEventCursor(curCursor);
  if (inc.epoch && cur.epoch && inc.epoch !== cur.epoch) return trimmed;
  if (Number.isFinite(inc.seq) && inc.seq >= curSeq) return trimmed;
  return curCursor;
}

export function advanceEventSeqCursor(prevSeq: number, rawId: unknown): { nextCursor: number; regressed: boolean; } { const seq = parseSseEventSeq(rawId); if (!Number.isFinite(seq) || seq <= 0) { return { nextCursor: prevSeq, regressed: false }; } if (prevSeq > 0 && seq < prevSeq) { return { nextCursor: seq, regressed: true }; } if (seq > prevSeq) { return { nextCursor: seq, regressed: false }; } return { nextCursor: prevSeq, regressed: false }; }

export function isTerminalAssistantMessage(m: ChatMessage | undefined | null): boolean {
  if (!m || m.role !== 'assistant') return false;
  if (typeof m.from === 'string' && m.from.startsWith('routine:')) return false;
  return (
    (m.durationMs ?? 0) > 0 ||
    (m.generationDurationMs ?? 0) > 0 ||
    (m.costUsd ?? 0) > 0 ||
    (m.contextTokens ?? 0) > 0 ||
    (m.outputTokens ?? 0) > 0 ||
    Boolean(m.tools && m.tools.length > 0)
  );
}

export interface TurnIdentityRef {
  turnId?: string;
  sessionId?: string;
  turn?: number;
  afterMessageId?: string;
}

function parseTurnSteerEpochFromId(turnId?: string): number {
  if (!turnId) return 0;
  const idx = turnId.lastIndexOf(':s');
  if (idx < 0 || idx + 2 >= turnId.length) return 0;
  let n = 0;
  for (let i = idx + 2; i < turnId.length; i += 1) {
    const code = turnId.charCodeAt(i);
    if (code < 48 || code > 57) return 0;
    n = n * 10 + (code - 48);
  }
  return n;
}

function parseTurnIdentityFromId(turnId?: string): { sessionId: string; turn: number } | null {
  const raw = (turnId || '').trim();
  if (!raw) return null;
  const first = raw.indexOf(':');
  if (first <= 0) return null;
  const second = raw.indexOf(':', first + 1);
  if (second <= first + 1) return null;
  const sid = raw.slice(0, first);
  const turnNum = Number(raw.slice(first + 1, second));
  if (!Number.isInteger(turnNum) || turnNum <= 0) return null;
  return { sessionId: sid, turn: turnNum };
}

export function hasTerminalAssistantReplyForTurn(
  msgsList: ReadonlyArray<ChatMessage> | undefined,
  turnRef: TurnIdentityRef | undefined | null,
): boolean {
  if (!msgsList || msgsList.length === 0 || !turnRef) return false;
  const afterId = (turnRef.afterMessageId || '').trim();
  let ltTurn =
    typeof turnRef.turn === 'number' && Number.isFinite(turnRef.turn) && turnRef.turn > 0
      ? turnRef.turn
      : 0;
  let ltSid = (turnRef.sessionId || '').trim();
  if ((!ltSid || ltTurn <= 0) && turnRef.turnId) {
    const parsed = parseTurnIdentityFromId(turnRef.turnId);
    if (parsed) {
      if (!ltSid) ltSid = parsed.sessionId;
      if (ltTurn <= 0) ltTurn = parsed.turn;
    }
  }
  if (!afterId && ltTurn <= 0) return false;
  const incomingSteerEpoch = parseTurnSteerEpochFromId(turnRef.turnId);
  let unnumberedCandidateIdx = -1;
  let steeredTurnCandidateIdx = -1;
  let anchorIdx = -1;
  for (let i = msgsList.length - 1; i >= 0; i -= 1) {
    const m = msgsList[i];
    if (!m) continue;
    if (afterId && m.id === afterId) {
      anchorIdx = i;
      break;
    }
    if (m.role === 'context_rotation') break;
    const sameOrUnscopedSession = !ltSid || !m.sessionId || m.sessionId === ltSid;
    if (ltTurn > 0 && m.turn && m.turn > 0 && m.turn < ltTurn && sameOrUnscopedSession) {
      break;
    }
    if (!afterId && incomingSteerEpoch > 0 && m.role === 'user' && m.steered && sameOrUnscopedSession && (ltTurn <= 0 || !m.turn || m.turn === ltTurn)) {
      break;
    }
    if (isTerminalAssistantMessage(m) && sameOrUnscopedSession) {
      if (ltTurn > 0 && m.turn && m.turn > 0) {
        if (m.turn === ltTurn) {
          if (incomingSteerEpoch > 0 && afterId) {
            if (steeredTurnCandidateIdx < 0) steeredTurnCandidateIdx = i;
          } else {
            return true;
          }
        }
      } else if (afterId && unnumberedCandidateIdx < 0) {
        unnumberedCandidateIdx = i;
      }
    }
  }
  if (steeredTurnCandidateIdx >= 0) {
    return anchorIdx >= 0 && steeredTurnCandidateIdx > anchorIdx;
  }
  return unnumberedCandidateIdx >= 0 && anchorIdx >= 0 && unnumberedCandidateIdx > anchorIdx;
}

export function convergeBotBusyForDurableMessages(
  bots: BotStatus[],
  botId: string,
  msgsList: ReadonlyArray<ChatMessage> | undefined,
  activeLiveTurn?: TurnIdentityRef | null,
): BotStatus[] {
  const idx = bots.findIndex((b) => b.id === botId);
  if (idx < 0) return bots;
  const bot = bots[idx];
  if (!bot.busy || bot.compacting) return bots;
  const targetTurn = bot.liveTurn ?? activeLiveTurn;
  if (!targetTurn || !hasDurableReplyForLiveTurn(msgsList, targetTurn)) {
    return bots;
  }
  const copy = [...bots];
  copy[idx] = { ...bot, busy: false, liveTurn: undefined };
  return copy;
}

export function reconcileBotStatusesAgainstMessages(
  bots: BotStatus[],
  msgsMap: Readonly<Record<string, ReadonlyArray<ChatMessage>>> | undefined,
): BotStatus[] {
  if (!msgsMap || bots.length === 0) return bots;
  let next: BotStatus[] | null = null;
  for (let i = 0; i < bots.length; i += 1) {
    const b = bots[i];
    if (b.busy && !b.compacting && b.liveTurn && hasDurableReplyForLiveTurn(msgsMap[b.id], b.liveTurn)) {
      if (!next) next = [...bots];
      next[i] = { ...b, busy: false, liveTurn: undefined };
    }
  }
  return next ?? bots;
}

export function convergeBotBusyOnTerminalMessage(
  bots: BotStatus[],
  msg: ChatMessage,
  opts?: {
    activeLiveTurn?: TurnIdentityRef | null;
    isBeforeAnchor?: (msgId: string | undefined, afterId: string | undefined) => boolean;
  },
): BotStatus[] {
  if (!isTerminalAssistantMessage(msg)) return bots;
  const idx = bots.findIndex((b) => b.id === msg.botId);
  if (idx < 0) return bots;
  const bot = bots[idx];
  if (!bot.busy || bot.compacting) return bots;

  const refMatches = (ref: TurnIdentityRef): boolean => {
    if (opts?.isBeforeAnchor?.(msg.id, ref.afterMessageId)) return false;
    if (ref.sessionId && msg.sessionId && ref.sessionId !== msg.sessionId) return false;
    if (ref.turn && ref.turn > 0 && msg.turn && msg.turn > 0 && msg.turn < ref.turn) return false;
    return true;
  };

  if (opts?.activeLiveTurn && !refMatches(opts.activeLiveTurn)) return bots;
  if (bot.liveTurn && !refMatches(bot.liveTurn)) return bots;
  if (!bot.liveTurn && !opts?.activeLiveTurn) {
    const botSid = bot.session?.id || bot.session?.sessionId || '';
    if (botSid && msg.sessionId && botSid !== msg.sessionId) return bots;
    if (bot.session?.turnCount && msg.turn && msg.turn > 0 && msg.turn < bot.session.turnCount) {
      return bots;
    }
  }

  const copy = [...bots];
  copy[idx] = { ...bot, busy: false, liveTurn: undefined };
  return copy;
}

export function findDurableAssistantForLiveTurn(
  msgsList: ReadonlyArray<ChatMessage> | undefined,
  activeLt: { turn?: number; sessionId?: string; afterMessageId?: string } | undefined | null,
): ChatMessage | undefined {
  if (!msgsList || msgsList.length === 0 || !activeLt) return undefined;
  const afterId = activeLt.afterMessageId || '';
  const ltTurn = activeLt.turn || 0;
  const ltSid = activeLt.sessionId || '';
  for (let i = msgsList.length - 1; i >= 0; i -= 1) {
    const m = msgsList[i];
    if (!m) continue;
    if (afterId && m.id === afterId) return undefined;
    if (m.role === 'context_rotation') return undefined;
    const sameOrUnscopedSession = !ltSid || !m.sessionId || m.sessionId === ltSid;
    if (ltTurn > 0 && m.turn && m.turn > 0 && m.turn < ltTurn && sameOrUnscopedSession) {
      return undefined;
    }
    if (
      m.role === 'assistant' &&
      (!ltTurn || !m.turn || m.turn === ltTurn) &&
      sameOrUnscopedSession
    ) {
      return m;
    }
  }
  return undefined;
}

export function hasDurableReplyForLiveTurn(
  msgsList: ReadonlyArray<ChatMessage> | undefined,
  activeLt: { turn?: number; sessionId?: string; afterMessageId?: string } | undefined | null,
): boolean {
  if (!msgsList || msgsList.length === 0 || !activeLt) return false;
  const afterId = activeLt.afterMessageId || '';
  const ltTurn = activeLt.turn || 0;
  const ltSid = activeLt.sessionId || '';
  for (let i = msgsList.length - 1; i >= 0; i -= 1) {
    const m = msgsList[i];
    if (!m) continue;
    if (afterId && m.id === afterId) return false;
    if (m.role === 'context_rotation') return false;
    const sameOrUnscopedSession = !ltSid || !m.sessionId || m.sessionId === ltSid;
    if (ltTurn > 0 && m.turn && m.turn > 0 && m.turn < ltTurn && sameOrUnscopedSession) {
      return false;
    }
    if (
      (m.role === 'assistant' || m.role === 'agent_reply') &&
      (!ltTurn || !m.turn || m.turn === ltTurn) &&
      sameOrUnscopedSession
    ) {
      return true;
    }
  }
  return false;
}

export const LIVE_TURN_HANDOFF_PROBE_DELAYS_MS: ReadonlyArray<number> = [1200, 2500, 5000, 10000, 15000];

export interface LiveTurnHandoffOpts {
  delaysMs?: ReadonlyArray<number>;
  isStillHolding: () => boolean;
  hasDurableReply: () => boolean;
  refreshMessages?: () => Promise<void>;
  onClear: () => void;
  onDone?: () => void;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (id: unknown) => void;
}

/**
 * Schedules a bounded, self-healing handoff after `bot_status(busy=false)` arrives
 * before the durable assistant message. Instead of blindly deleting the streaming
 * bubble after 1200ms, it probes via `refreshMessages` across backoff intervals and
 * clears `liveTurn` as soon as the durable reply appears (or at the final safety cap
 * so aborted/empty turns never leave a permanent zombie bubble).
 */
export function scheduleLiveTurnHandoff(opts: LiveTurnHandoffOpts): () => void {
  const delays = opts.delaysMs && opts.delaysMs.length > 0 ? opts.delaysMs : LIVE_TURN_HANDOFF_PROBE_DELAYS_MS;
  const setTimer = opts.setTimer ?? ((fn: () => void, ms: number) => setTimeout(fn, ms));
  const clearTimer = opts.clearTimer ?? ((id: unknown) => clearTimeout(id as ReturnType<typeof setTimeout>));
  let cancelled = false;
  let activeTimer: unknown = null;
  let stepIdx = 0;

  const finish = () => {
    if (cancelled) return;
    cancelled = true;
    if (activeTimer !== null) {
      clearTimer(activeTimer);
      activeTimer = null;
    }
    opts.onDone?.();
  };

  const runProbe = async () => {
    if (cancelled) return;
    if (!opts.isStillHolding()) {
      finish();
      return;
    }
    if (opts.hasDurableReply()) {
      opts.onClear();
      finish();
      return;
    }
    if (opts.refreshMessages) {
      try {
        await opts.refreshMessages();
      } catch {}
      if (cancelled) return;
      if (!opts.isStillHolding()) {
        finish();
        return;
      }
      if (opts.hasDurableReply()) {
        opts.onClear();
        finish();
        return;
      }
    }
    scheduleNext();
  };

  const scheduleNext = () => {
    if (cancelled) return;
    if (stepIdx >= delays.length) {
      if (opts.isStillHolding()) {
        opts.onClear();
      }
      finish();
      return;
    }
    const waitMs = Math.max(0, delays[stepIdx]);
    stepIdx += 1;
    activeTimer = setTimer(() => {
      activeTimer = null;
      void runProbe();
    }, waitMs);
  };

  scheduleNext();

  return () => {
    if (cancelled) return;
    cancelled = true;
    if (activeTimer !== null) {
      clearTimer(activeTimer);
      activeTimer = null;
    }
  };
}
