import type { ChatMessage } from '../types';
import { parseIsoMs } from './theme.ts';
export function orderMessagesForDisplay(messages: ChatMessage[]): ChatMessage[] {
  let hasReorderedCandidate = false;
  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    if (m.role === 'agent_reply' && (m.turn ?? 0) > 0) {
      hasReorderedCandidate = true;
      break;
    }
  }
  if (!hasReorderedCandidate) return messages;
  const out: ChatMessage[] = [];
  for (const m of messages) {
    if (m.role === 'agent_reply') {
      const mTurn = m.turn ?? 0;
      const mSession = m.sessionId ?? '';
      if (mTurn <= 0) { out.push(m); continue; }
      let idx = out.length;
      let cachedBefore = -1;
      let cachedStop = -1;
      let cachedFound = false;
      const hasEarlierSameTurn = (beforeIdx: number): boolean => {
        if (beforeIdx <= cachedBefore && beforeIdx > cachedStop) return cachedFound;
        let stop = -1;
        let found = false;
        for (let i = beforeIdx - 1; i >= 0; i -= 1) {
          const item = out[i];
          if (item.role !== 'user' && item.role !== 'assistant' && item.role !== 'stage' && item.role !== 'card' && item.role !== 'bot_out' && item.role !== 'bot_in') { stop = i; break; }
          if (mSession && item.sessionId && item.sessionId !== mSession) { stop = i; break; }
          const itemTurn = item.turn ?? 0;
          if (itemTurn === mTurn && (!mSession || (item.sessionId ?? '') === mSession || item.role === 'user')) { stop = i; found = true; break; }
          if (item.role === 'user' && (itemTurn > mTurn || itemTurn === 0)) continue;
          stop = i;
          break;
        }
        cachedBefore = beforeIdx;
        cachedStop = stop;
        cachedFound = found;
        return found;
      };
      while (idx > 0) {
        const prev = out[idx - 1];
        const prevTurn = prev.turn ?? 0;
        const prevSession = prev.sessionId ?? '';
        if ((prev.role === 'assistant' || prev.role === 'stage' || prev.role === 'card' || prev.role === 'bot_out' || prev.role === 'bot_in') && prevTurn === mTurn && prevSession === mSession) { idx -= 1; continue; }
        if (prev.role === 'user' && (!mSession || !prevSession || prevSession === mSession)) {
          if (prev.steered) break;
          if (prevTurn > mTurn && (!mSession || prevSession === mSession)) { idx -= 1; continue; }
          if ((prevTurn === mTurn || prevTurn === 0) && hasEarlierSameTurn(idx - 1)) { idx -= 1; continue; }
        }
        break;
      }
      if (idx === out.length) out.push(m);
      else out.splice(idx, 0, m);
    } else {
      out.push(m);
    }
  }
  return out;
}
export function shouldDisplayAgentReply(messages: ChatMessage[], index: number): boolean {
  const m = messages[index];
  if (!m || m.role !== 'agent_reply') return false;
  const hasTools = Boolean(m.tools && m.tools.length > 0);
  const hasText = Boolean(m.text && m.text.trim());
  if (!hasTools && !hasText) return false;
  const mTurn = m.turn ?? 0;
  const mSession = m.sessionId ?? '';
  for (let j = index + 1; j < messages.length; j += 1) {
    const next = messages[j];
    if (!next || next.role === 'internal') continue;
    if (next.role === 'user') {
      if (next.steered) return true;
      break;
    }
    if (next.role === 'assistant') {
      const nextTurn = next.turn ?? 0;
      const nextSession = next.sessionId ?? '';
      const sameSession = !mSession || !nextSession || mSession === nextSession;
      const sameTurn = mTurn <= 0 || nextTurn <= 0 || mTurn === nextTurn;
      if (sameSession && sameTurn) return false;
      break;
    }
    if (next.role === 'system' || next.role === 'context_rotation') break;
  }
  return true;
}
export function shouldDisplayAgentReplyEntry(
  entries: Array<{ kind: string; msg?: ChatMessage }>,
  index: number
): boolean {
  const cur = entries[index];
  if (!cur || cur.kind !== 'msg' || !cur.msg || cur.msg.role !== 'agent_reply') return false;
  const m = cur.msg;
  const hasTools = Boolean(m.tools && m.tools.length > 0);
  const hasText = Boolean(m.text && m.text.trim());
  if (!hasTools && !hasText) return false;
  const mTurn = m.turn ?? 0;
  const mSession = m.sessionId ?? '';
  for (let j = index + 1; j < entries.length; j += 1) {
    const e = entries[j];
    if (!e || e.kind !== 'msg' || !e.msg) continue;
    const next = e.msg;
    if (next.role === 'internal') continue;
    if (next.role === 'user') {
      if (next.steered) return true;
      break;
    }
    if (next.role === 'assistant') {
      const nextTurn = next.turn ?? 0;
      const nextSession = next.sessionId ?? '';
      const sameSession = !mSession || !nextSession || mSession === nextSession;
      const sameTurn = mTurn <= 0 || nextTurn <= 0 || mTurn === nextTurn;
      if (sameSession && sameTurn) return false;
      break;
    }
    if (next.role === 'system' || next.role === 'context_rotation') break;
  }
  return true;
}
export function findLiveTurnInsertIndex(
  entries: Array<{ kind: string; msg?: ChatMessage; items?: ChatMessage[]; }>, sessionId?: string, turn?: number, queuedCount = 0, liveStartedAtMs = 0
): number {
  const hasTurn = typeof turn === 'number' && turn > 0;
  let remainingQueued = Math.max(0, Math.floor(queuedCount || 0));
  if (!hasTurn && remainingQueued === 0 && (!liveStartedAtMs || liveStartedAtMs <= 0)) { return entries.length; }
  const targetSession = sessionId ?? '';
  const matchesSession = (msg: ChatMessage): boolean => !targetSession || (msg.sessionId ?? '') === targetSession;
  const matchesSessionOrEmpty = (msg: ChatMessage): boolean => !targetSession || !msg.sessionId || msg.sessionId === targetSession;
  const isAfterLiveStart = (msg: ChatMessage): boolean => {
    if (!liveStartedAtMs || liveStartedAtMs <= 0 || !msg.createdAt) return false;
    const msgMs = parseIsoMs(msg.createdAt);
    return Number.isFinite(msgMs) && msgMs - liveStartedAtMs > 100;
  };
  let cachedBefore = -1;
  let cachedStop = -1;
  let cachedFound = false;
  const hasEarlierCurrentTurnEntry = (beforeIdx: number): boolean => {
    if (beforeIdx <= cachedBefore && beforeIdx > cachedStop) return cachedFound;
    let stop = -1;
    let found = false;
    for (let i = beforeIdx - 1; i >= 0; i -= 1) {
      const entry = entries[i];
      if (entry.kind === 'collab') {
        const items = entry.items;
        if (!items || items.length === 0) continue;
        const first = items[0];
        stop = i;
        found = hasTurn && matchesSession(first) && (first.turn ?? 0) === turn;
        break;
      }
      if (entry.kind !== 'msg' || !entry.msg) { stop = i; break; }
      const m = entry.msg;
      if (m.role !== 'user' && m.role !== 'assistant' && m.role !== 'stage' && m.role !== 'card') { stop = i; break; }
      if (!matchesSessionOrEmpty(m)) { stop = i; break; }
      if (!hasTurn) { stop = i; found = m.role === 'user'; break; }
      const mTurn = m.turn ?? 0;
      if (mTurn === turn) { stop = i; found = true; break; }
      if ((mTurn > turn! || mTurn === 0) && m.role === 'user') continue;
      stop = i;
      break;
    }
    cachedBefore = beforeIdx;
    cachedStop = stop;
    cachedFound = found;
    return found;
  };
  let idx = entries.length;
  while (idx > 0) {
    const entry = entries[idx - 1];
    if (entry.kind === 'collab') {
      const items = entry.items;
      const first = items && items.length > 0 ? items[0] : undefined;
      if (hasTurn && first && matchesSession(first) && (first.turn ?? 0) === turn) { idx -= 1; continue; }
      break;
    }
    if (entry.kind !== 'msg' || !entry.msg) break;
    const msg = entry.msg;
    const msgTurn = msg.turn ?? 0;
    if (msg.role === 'assistant' || msg.role === 'stage' || msg.role === 'card') {
      if (hasTurn && msgTurn === turn && matchesSession(msg)) { idx -= 1; continue; }
      break;
    }
    if (msg.role === 'user') {
      if (msg.steered) { break; }
      if (hasTurn && msgTurn > turn! && matchesSession(msg)) { idx -= 1; if (remainingQueued > 0) remainingQueued -= 1; continue; }
      if (matchesSessionOrEmpty(msg) && (!hasTurn || msgTurn === 0 || msgTurn === turn)) {
        const queuedByCount = remainingQueued > 0 && hasEarlierCurrentTurnEntry(idx - 1);
        if (queuedByCount || isAfterLiveStart(msg)) { idx -= 1; if (remainingQueued > 0) remainingQueued -= 1; continue; }
      }
    }
    break;
  }
  return idx;
}
export function findSubBotLiveInsertIndex(items: Array<{ kind: string; }>): number {
  let k = items.length;
  while (k > 0 && items[k - 1].kind === 'user') {
    k -= 1;
  }
  if (k === items.length) return k;
  for (let i = k - 1; i >= 0; i -= 1) {
    const kind = items[i].kind;
    if (kind === 'user' || kind === 'steps') return k;
    if (kind === 'assistant' || kind === 'error') return k + 1;
  }
  return k + 1;
}
