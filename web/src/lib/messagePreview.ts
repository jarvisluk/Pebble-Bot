import type { ChatMessage } from '../types';

export function isSameTurnAndSession(a?: ChatMessage, b?: ChatMessage): boolean {
  if (!a || !b) return false;
  if (!a.sessionId || a.sessionId !== b.sessionId) return false;
  if (typeof a.turn !== 'number' || typeof b.turn !== 'number') return false;
  return a.turn > 0 && a.turn === b.turn;
}

export function messageTurnKey(m?: ChatMessage): string | null {
  if (!m?.botId || !m.sessionId || typeof m.turn !== 'number' || m.turn <= 0) {
    return null;
  }
  return `${m.botId}:${m.sessionId}:${m.turn}`;
}

export function hasSameAttemptAssistant(
  messages: ChatMessage[] | undefined,
  target: ChatMessage,
  beforeIdx?: number
): boolean {
  if (!messages || messages.length === 0) return false;
  const start = beforeIdx === undefined ? messages.length - 1 : Math.min(beforeIdx, messages.length - 1);
  for (let i = start; i >= 0; i -= 1) {
    const m = messages[i];
    if (!m) continue;
    if (m === target || (m.id && target.id && m.id === target.id)) continue;
    if (m.role === 'user' || m.role === 'system' || m.role === 'context_rotation') {
      break;
    }
    if (m.role === 'assistant' && isSameTurnAndSession(m, target)) {
      return true;
    }
  }
  return false;
}

export function isAgentReplyShadowedByAssistant(
  incoming: ChatMessage,
  opts: {
    currentLast?: ChatMessage;
    existingMessages?: ChatMessage[];
    seenAssistantTurnKeys?: Set<string>;
  } = {}
): boolean {
  if (incoming.role !== 'agent_reply') return false;
  if (opts.existingMessages && opts.existingMessages.length > 0) {
    return hasSameAttemptAssistant(opts.existingMessages, incoming);
  }
  const key = messageTurnKey(incoming);
  if (key && opts.seenAssistantTurnKeys?.has(key)) return true;
  if (opts.currentLast?.role === 'assistant' && isSameTurnAndSession(opts.currentLast, incoming)) {
    return true;
  }
  return false;
}

export function pickLastPreviewMessage(messages: ChatMessage[]): ChatMessage | undefined {
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const m = messages[i];
    if (!m || m.role === 'context_rotation' || m.role === 'system') continue;
    if (m.role === 'agent_reply' && hasSameAttemptAssistant(messages, m, i - 1)) {
      continue;
    }
    return m;
  }
  return undefined;
}
