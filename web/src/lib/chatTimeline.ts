import type { ChatMessage } from '../types';

export function orderMessagesForDisplay(messages: ChatMessage[]): ChatMessage[] {
  const out: ChatMessage[] = [];
  for (const m of messages) {
    if (m.role === 'agent_reply') {
      const mTurn = m.turn ?? 0;
      const mSession = m.sessionId ?? '';
      let idx = out.length;
      while (idx > 0) {
        const prev = out[idx - 1];
        if (prev.role !== 'assistant' && prev.role !== 'stage' && prev.role !== 'card') break;
        const prevTurn = prev.turn ?? 0;
        const prevSession = prev.sessionId ?? '';
        if (prevTurn === mTurn && prevSession === mSession) {
          idx -= 1;
        } else {
          break;
        }
      }
      out.splice(idx, 0, m);
    } else {
      out.push(m);
    }
  }
  return out;
}

export function findLiveTurnInsertIndex(
  entries: Array<{ kind: string; msg?: ChatMessage; items?: ChatMessage[] }>,
  sessionId?: string,
  turn?: number,
  queuedCount = 0,
  liveStartedAtMs = 0
): number {
  if (!turn || turn <= 0) return entries.length;
  const targetSession = sessionId ?? '';
  const matchesSession = (msg: ChatMessage): boolean =>
    !targetSession || (msg.sessionId ?? '') === targetSession;
  const matchesSessionOrEmpty = (msg: ChatMessage): boolean =>
    !targetSession || !msg.sessionId || msg.sessionId === targetSession;
  const isAfterLiveStart = (msg: ChatMessage): boolean => {
    if (!liveStartedAtMs || liveStartedAtMs <= 0 || !msg.createdAt) return false;
    const msgMs = Date.parse(msg.createdAt);
    return Number.isFinite(msgMs) && msgMs - liveStartedAtMs > 100;
  };

  const hasEarlierCurrentTurnEntry = (beforeIdx: number): boolean => {
    for (let i = beforeIdx - 1; i >= 0; i -= 1) {
      const entry = entries[i];
      if (entry.kind === 'collab') {
        const items = entry.items;
        if (!items || items.length === 0) continue;
        const first = items[0];
        if (matchesSession(first) && (first.turn ?? 0) === turn) {
          return true;
        }
        return false;
      }
      if (entry.kind !== 'msg' || !entry.msg) return false;
      const m = entry.msg;
      if (m.role !== 'user' && m.role !== 'assistant' && m.role !== 'stage' && m.role !== 'card') {
        return false;
      }
      if (!matchesSessionOrEmpty(m)) return false;
      const mTurn = m.turn ?? 0;
      if (mTurn === turn) return true;
      if ((mTurn > turn || mTurn === 0) && m.role === 'user') continue;
      return false;
    }
    return false;
  };

  let remainingQueued = Math.max(0, Math.floor(queuedCount || 0));
  let idx = entries.length;
  while (idx > 0) {
    const entry = entries[idx - 1];
    if (entry.kind !== 'msg' || !entry.msg) break;
    const msg = entry.msg;
    const msgTurn = msg.turn ?? 0;

    if (msg.role === 'assistant' || msg.role === 'stage' || msg.role === 'card') {
      if (msgTurn === turn && matchesSession(msg)) {
        idx -= 1;
        continue;
      }
      break;
    }

    if (msg.role === 'user') {
      if (msgTurn > turn && matchesSession(msg)) {
        idx -= 1;
        if (remainingQueued > 0) remainingQueued -= 1;
        continue;
      }
      if (matchesSessionOrEmpty(msg) && (msgTurn === 0 || msgTurn === turn)) {
        const queuedByCount = remainingQueued > 0 && hasEarlierCurrentTurnEntry(idx - 1);
        if (queuedByCount || isAfterLiveStart(msg)) {
          idx -= 1;
          if (remainingQueued > 0) remainingQueued -= 1;
          continue;
        }
      }
    }

    break;
  }
  return idx;
}
