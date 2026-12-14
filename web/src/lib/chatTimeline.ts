import type { ChatMessage } from '../types';

export function orderMessagesForDisplay(messages: ChatMessage[]): ChatMessage[] {
  const out: ChatMessage[] = [];
  const hasEarlierSameTurn = (beforeIdx: number, turn: number, session: string): boolean => {
    for (let i = beforeIdx - 1; i >= 0; i -= 1) {
      const m = out[i];
      if (
        m.role !== 'user' &&
        m.role !== 'assistant' &&
        m.role !== 'stage' &&
        m.role !== 'card' &&
        m.role !== 'bot_out' &&
        m.role !== 'bot_in'
      ) {
        return false;
      }
      if (session && m.sessionId && m.sessionId !== session) return false;
      const mTurn = m.turn ?? 0;
      if (mTurn === turn && (!session || (m.sessionId ?? '') === session || m.role === 'user')) {
        return true;
      }
      if (m.role === 'user' && (mTurn > turn || mTurn === 0)) continue;
      return false;
    }
    return false;
  };
  for (const m of messages) {
    if (m.role === 'agent_reply') {
      const mTurn = m.turn ?? 0;
      const mSession = m.sessionId ?? '';
      if (mTurn <= 0) {
        out.push(m);
        continue;
      }
      let idx = out.length;
      while (idx > 0) {
        const prev = out[idx - 1];
        const prevTurn = prev.turn ?? 0;
        const prevSession = prev.sessionId ?? '';
        if (
          (prev.role === 'assistant' ||
            prev.role === 'stage' ||
            prev.role === 'card' ||
            prev.role === 'bot_out' ||
            prev.role === 'bot_in') &&
          prevTurn === mTurn &&
          prevSession === mSession
        ) {
          idx -= 1;
          continue;
        }
        if (prev.role === 'user' && (!mSession || !prevSession || prevSession === mSession)) {
          if (prevTurn > mTurn && (!mSession || prevSession === mSession)) {
            idx -= 1;
            continue;
          }
          if ((prevTurn === mTurn || prevTurn === 0) && hasEarlierSameTurn(idx - 1, mTurn, mSession)) {
            idx -= 1;
            continue;
          }
        }
        break;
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
  const hasTurn = typeof turn === 'number' && turn > 0;
  let remainingQueued = Math.max(0, Math.floor(queuedCount || 0));
  if (!hasTurn && remainingQueued === 0 && (!liveStartedAtMs || liveStartedAtMs <= 0)) {
    return entries.length;
  }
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
        if (hasTurn && matchesSession(first) && (first.turn ?? 0) === turn) {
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
      if (!hasTurn) {
        return m.role === 'user';
      }
      const mTurn = m.turn ?? 0;
      if (mTurn === turn) return true;
      if ((mTurn > turn! || mTurn === 0) && m.role === 'user') continue;
      return false;
    }
    return false;
  };

  let idx = entries.length;
  while (idx > 0) {
    const entry = entries[idx - 1];
    if (entry.kind === 'collab') {
      const items = entry.items;
      const first = items && items.length > 0 ? items[0] : undefined;
      if (hasTurn && first && matchesSession(first) && (first.turn ?? 0) === turn) {
        idx -= 1;
        continue;
      }
      break;
    }
    if (entry.kind !== 'msg' || !entry.msg) break;
    const msg = entry.msg;
    const msgTurn = msg.turn ?? 0;

    if (msg.role === 'assistant' || msg.role === 'stage' || msg.role === 'card') {
      if (hasTurn && msgTurn === turn && matchesSession(msg)) {
        idx -= 1;
        continue;
      }
      break;
    }

    if (msg.role === 'user') {
      if (msg.steered) {
        break;
      }
      if (hasTurn && msgTurn > turn! && matchesSession(msg)) {
        idx -= 1;
        if (remainingQueued > 0) remainingQueued -= 1;
        continue;
      }
      if (matchesSessionOrEmpty(msg) && (!hasTurn || msgTurn === 0 || msgTurn === turn)) {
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

export function findSubBotLiveInsertIndex(
  items: Array<{ kind: string }>
): number {
  let idx = items.length;
  while (idx > 0 && items[idx - 1].kind === 'user') {
    let hasEarlierInRun = false;
    for (let i = idx - 2; i >= 0; i -= 1) {
      const k = items[i].kind;
      if (k === 'user' || k === 'steps') {
        hasEarlierInRun = true;
        break;
      }
      if (k === 'assistant' || k === 'error') {
        break;
      }
    }
    if (hasEarlierInRun) {
      idx -= 1;
    } else {
      break;
    }
  }
  return idx;
}
