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
        if (prev.role !== 'assistant' && prev.role !== 'stage') break;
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
  entries: Array<{ kind: string; msg?: ChatMessage }>,
  sessionId?: string,
  turn?: number
): number {
  if (!turn || turn <= 0) return entries.length;
  const targetSession = sessionId ?? '';
  let idx = entries.length;
  while (idx > 0) {
    const entry = entries[idx - 1];
    if (entry.kind !== 'msg' || !entry.msg) break;
    if (entry.msg.role !== 'assistant' && entry.msg.role !== 'stage') break;
    const msgTurn = entry.msg.turn ?? 0;
    const msgSession = entry.msg.sessionId ?? '';
    if (msgTurn === turn && (!targetSession || msgSession === targetSession)) {
      idx -= 1;
    } else {
      break;
    }
  }
  return idx;
}
