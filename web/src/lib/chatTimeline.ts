import type { BotStatus, BotTask, ChatMessage, MessageSendStatus, QueuedItem } from '../types';
import { parseIsoMs } from './theme.ts';

export type TimelineEntry =
  | { kind: 'msg'; msg: ChatMessage }
  | { kind: 'collab'; id: string; peerId: string; items: ChatMessage[]; createdAt: string };

export type CollabTimelineEntry = Extract<TimelineEntry, { kind: 'collab' }>;
export type CollabGroupStatus = 'running' | 'completed' | 'failed';

export function stripBotPrefix(raw?: string | null): string {
  const trimmed = (raw || '').trim();
  return trimmed.startsWith('bot:') ? trimmed.slice(4) : trimmed;
}

const ACTIVE_COLLAB_TASK_STATUSES: ReadonlySet<string> = new Set([
  'queued',
  'running',
  'waiting',
  'paused_quota',
  'paused_offline',
  'waiting_approval',
  'waiting_question',
  'waiting_secret',
  'waiting_takeover',
  'waiting_confirm',
]);

const COLLAB_WRAPPER_RE = /^\[(?:Message from bot:|Async reply from bot:|User-facing handoff from bot:)[^\]]*\][ \t]*(?:\r?\n)?/i;
const COLLAB_FAILED_TEXT_RE = /^(?:Error:|Task failed\b|Task cancelled\b)/i;
const COLLAB_SUMMARY_MAX_CHARS = 160;

export function stripCollabWrapper(raw?: string | null): string {
  let s = (raw || '').trim();
  for (let i = 0; i < 4 && s; i += 1) {
    const next = s.replace(COLLAB_WRAPPER_RE, '').trimStart();
    if (next === s) break;
    s = next;
  }
  return s.trim();
}

function computeDisplayableAgentReplyMessageFlags(messages: readonly ChatMessage[]): Uint8Array | null {
  const len = messages.length;
  let hasAgentReply = false;
  for (let i = 0; i < len; i += 1) {
    if (messages[i]?.role === 'agent_reply') {
      hasAgentReply = true;
      break;
    }
  }
  if (!hasAgentReply) return null;
  const flags = new Uint8Array(len);
  let nextRelevant: ChatMessage | null = null;
  for (let i = len - 1; i >= 0; i -= 1) {
    const m = messages[i];
    if (!m) continue;
    const role = m.role;
    if (role === 'agent_reply') {
      const hasTools = Boolean(m.tools && m.tools.length > 0);
      const hasText = Boolean(m.text && hasNonWhitespace(m.text));
      if (!hasTools && !hasText) {
        flags[i] = 0;
        continue;
      }
      if (!nextRelevant) {
        flags[i] = 1;
      } else if (nextRelevant.role === 'user') {
        flags[i] = 1;
      } else if (nextRelevant.role === 'assistant') {
        const mTurn = m.turn ?? 0;
        const mSession = m.sessionId ?? '';
        const nextTurn = nextRelevant.turn ?? 0;
        const nextSession = nextRelevant.sessionId ?? '';
        const sameSession = !mSession || !nextSession || mSession === nextSession;
        const sameTurn = mTurn <= 0 || nextTurn <= 0 || mTurn === nextTurn;
        flags[i] = sameSession && sameTurn ? 0 : 1;
      } else {
        flags[i] = 1;
      }
      continue;
    }
    if (role === 'user' || role === 'assistant' || role === 'system' || role === 'context_rotation') {
      nextRelevant = m;
    }
  }
  return flags;
}

export interface BuildCollabTimelineOpts {
  hiddenStageTaskIds?: ReadonlySet<string> | null;
}

export function buildCollabTimeline(
  orderedMessages: readonly ChatMessage[],
  opts?: BuildCollabTimelineOpts,
): TimelineEntry[] {
  const len = orderedMessages.length;
  if (len === 0) return [];
  const agentReplyFlags = computeDisplayableAgentReplyMessageFlags(orderedMessages);
  const hiddenStageTaskIds = opts?.hiddenStageTaskIds ?? null;
  const entries: TimelineEntry[] = [];
  for (let i = 0; i < len; i += 1) {
    const m = orderedMessages[i];
    if (!m) continue;
    if (m.role === 'internal') continue;
    if (m.role === 'agent_reply' && agentReplyFlags?.[i] !== 1) continue;
    if (
      hiddenStageTaskIds &&
      m.role === 'stage' &&
      m.stage?.kind === 'task' &&
      m.stage.taskId &&
      hiddenStageTaskIds.has(m.stage.taskId)
    ) {
      continue;
    }
    if ((m.role === 'bot_out' || m.role === 'bot_in') && !m.card) {
      const peerId = stripBotPrefix(m.role === 'bot_out' ? m.to : m.from);
      const last = entries[entries.length - 1];
      if (last && last.kind === 'collab' && last.peerId === peerId) {
        last.items.push(m);
      } else {
        entries.push({
          kind: 'collab',
          id: `collab-${m.id}`,
          peerId,
          items: [m],
          createdAt: m.createdAt,
        });
      }
    } else {
      entries.push({ kind: 'msg', msg: m });
    }
  }
  return entries;
}

function lookupBotById(
  botsById:
    | ReadonlyMap<string, Pick<BotStatus, 'id' | 'queuedItems'>>
    | Record<string, Pick<BotStatus, 'id' | 'queuedItems'> | undefined>
    | null
    | undefined,
  botId: string,
): Pick<BotStatus, 'id' | 'queuedItems'> | undefined {
  if (!botsById || !botId) return undefined;
  if (botsById instanceof Map) return botsById.get(botId);
  return (botsById as Record<string, Pick<BotStatus, 'id' | 'queuedItems'> | undefined>)[botId];
}

export function resolveCollabGroupStatus(
  activeBotId: string,
  entry: Pick<CollabTimelineEntry, 'peerId' | 'items'>,
  isLastGroupForPeer: boolean,
  tasksMap?: Record<string, readonly BotTask[] | undefined> | null,
  botsById?:
    | ReadonlyMap<string, Pick<BotStatus, 'id' | 'queuedItems'>>
    | Record<string, Pick<BotStatus, 'id' | 'queuedItems'> | undefined>
    | null,
): CollabGroupStatus {
  const cleanActiveId = stripBotPrefix(activeBotId);
  const cleanPeerId = stripBotPrefix(entry.peerId);
  const activeTasks = cleanActiveId && tasksMap ? tasksMap[cleanActiveId] : undefined;
  const peerTasks = cleanPeerId && cleanPeerId !== cleanActiveId && tasksMap ? tasksMap[cleanPeerId] : undefined;

  // Step 1: Match by explicit taskId on messages (deduplicated, last item first).
  if (entry.items.length > 0 && (activeTasks?.length || peerTasks?.length)) {
    const taskIds: string[] = [];
    const seenIds = new Set<string>();
    for (let i = entry.items.length - 1; i >= 0; i -= 1) {
      const tid = (entry.items[i].taskId || '').trim();
      if (tid && !seenIds.has(tid)) {
        seenIds.add(tid);
        taskIds.push(tid);
      }
    }
    if (taskIds.length > 0) {
      const matched: BotTask[] = [];
      for (let i = 0; i < taskIds.length; i += 1) {
        const tid = taskIds[i];
        const hit =
          activeTasks?.find((tk) => tk.id === tid) ??
          peerTasks?.find((tk) => tk.id === tid);
        if (hit) matched.push(hit);
      }
      if (matched.length > 0) {
        for (let i = 0; i < matched.length; i += 1) {
          if (ACTIVE_COLLAB_TASK_STATUSES.has(matched[i].status)) {
            return 'running';
          }
        }
        const latestStatus = matched[0].status;
        if (latestStatus === 'failed' || latestStatus === 'cancelled') {
          return 'failed';
        }
        if (latestStatus === 'completed') {
          return 'completed';
        }
      }
    }
  }

  // Step 2: Heuristic fallback for messages without taskId or pruned task history.
  if (isLastGroupForPeer && cleanActiveId && cleanPeerId) {
    let firstItemMs = NaN;
    for (let i = 0; i < entry.items.length; i += 1) {
      const ms = parseIsoMs(entry.items[i].createdAt);
      if (Number.isFinite(ms)) {
        firstItemMs = ms;
        break;
      }
    }
    const matchesTimeWindow = (tk: BotTask): boolean => {
      if (!Number.isFinite(firstItemMs)) return true;
      const tkMs = parseIsoMs(tk.createdAt);
      return Number.isFinite(tkMs) && tkMs >= firstItemMs - 5000;
    };
    if (peerTasks) {
      for (let i = 0; i < peerTasks.length; i += 1) {
        const tk = peerTasks[i];
        if (
          stripBotPrefix(tk.replyToBotId) === cleanActiveId &&
          ACTIVE_COLLAB_TASK_STATUSES.has(tk.status) &&
          matchesTimeWindow(tk)
        ) {
          return 'running';
        }
      }
    }
    if (activeTasks) {
      for (let i = 0; i < activeTasks.length; i += 1) {
        const tk = activeTasks[i];
        if (
          stripBotPrefix(tk.replyToBotId) === cleanPeerId &&
          ACTIVE_COLLAB_TASK_STATUSES.has(tk.status) &&
          matchesTimeWindow(tk)
        ) {
          return 'running';
        }
      }
    }
    const lastItem = entry.items[entry.items.length - 1];
    if (lastItem?.role === 'bot_out') {
      const peerBot = lookupBotById(botsById, cleanPeerId);
      if (peerBot?.queuedItems?.some((q) => stripBotPrefix(q.fromBotId) === cleanActiveId)) {
        return 'running';
      }
    }
  }

  const lastItem = entry.items[entry.items.length - 1];
  if (lastItem?.text) {
    const cleanedLast = stripCollabWrapper(lastItem.text);
    if (COLLAB_FAILED_TEXT_RE.test(cleanedLast)) {
      return 'failed';
    }
  }
  return 'completed';
}

export function summarizeCollabGroup(
  items: ReadonlyArray<Pick<ChatMessage, 'text'>>,
  fallback = '',
): string {
  for (let i = 0; i < items.length; i += 1) {
    const raw = items[i]?.text;
    if (!raw || !hasNonWhitespace(raw)) continue;
    let s = stripCollabWrapper(raw);
    if (!s) continue;
    s = s
      .replace(/```[^\n]*\n?/g, ' ')
      .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
      .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
      .replace(/^\s{0,3}(?:#{1,6}\s+|>\s*|[-*+]\s+|\d+\.\s+)/gm, '')
      .replace(/[*~`]+/g, '')
      .replace(/(^|[\s([{"'])_+|_+(?=[\s)\]}"'.,!?;:]|$)/g, '$1')
      .replace(/\s+/g, ' ')
      .trim();
    if (s) {
      return s.length > COLLAB_SUMMARY_MAX_CHARS
        ? `${s.slice(0, COLLAB_SUMMARY_MAX_CHARS - 1).trimEnd()}…`
        : s;
    }
  }
  return fallback;
}

export function resolveCollabParticipants(
  activeBotId: string,
  activeBotName: string,
  peerId: string,
  peerName: string,
  items: ReadonlyArray<Pick<ChatMessage, 'role'>>,
): { firstSenderName: string; firstTargetName: string } {
  const selfLabel = (activeBotName || activeBotId || 'Bot').trim();
  const peerLabel = (peerName || peerId || 'Bot').trim();
  const first = items[0];
  if (first?.role === 'bot_in') {
    return { firstSenderName: peerLabel, firstTargetName: selfLabel };
  }
  return { firstSenderName: selfLabel, firstTargetName: peerLabel };
}
interface OrderMessagesCacheEntry {
  len: number;
  firstRef: ChatMessage;
  lastRef: ChatMessage;
  firstId: string;
  lastId: string;
  firstRole: string;
  lastRole: string;
  firstTurn: number;
  lastTurn: number;
  firstSession: string;
  lastSession: string;
  firstSteered: boolean;
  lastSteered: boolean;
  result: ChatMessage[];
}

const orderMessagesCache = new WeakMap<ChatMessage[], OrderMessagesCacheEntry>();

export function orderMessagesForDisplay(messages: ChatMessage[]): ChatMessage[] {
  const len = messages.length;
  if (len === 0) return messages;
  const first = messages[0];
  const last = messages[len - 1];
  const firstTurn = first.turn ?? 0;
  const lastTurn = last.turn ?? 0;
  const firstSession = first.sessionId ?? '';
  const lastSession = last.sessionId ?? '';
  const firstSteered = Boolean(first.steered);
  const lastSteered = Boolean(last.steered);
  const cached = orderMessagesCache.get(messages);
  if (
    cached &&
    cached.len === len &&
    cached.firstRef === first &&
    cached.lastRef === last &&
    cached.firstId === first.id &&
    cached.lastId === last.id &&
    cached.firstRole === first.role &&
    cached.lastRole === last.role &&
    cached.firstTurn === firstTurn &&
    cached.lastTurn === lastTurn &&
    cached.firstSession === firstSession &&
    cached.lastSession === lastSession &&
    cached.firstSteered === firstSteered &&
    cached.lastSteered === lastSteered
  ) {
    return cached.result;
  }
  const cacheResult = (result: ChatMessage[]): ChatMessage[] => {
    orderMessagesCache.set(messages, {
      len,
      firstRef: first,
      lastRef: last,
      firstId: first.id,
      lastId: last.id,
      firstRole: first.role,
      lastRole: last.role,
      firstTurn,
      lastTurn,
      firstSession,
      lastSession,
      firstSteered,
      lastSteered,
      result,
    });
    return result;
  };
  let hasReorderedCandidate = false;
  for (let i = 0; i < len; i += 1) {
    const m = messages[i];
    if (m.role === 'agent_reply' && (m.turn ?? 0) > 0) {
      hasReorderedCandidate = true;
      break;
    }
  }
  if (!hasReorderedCandidate) return cacheResult(messages);
  const prevNode = new Int32Array(len);
  const nextNode = new Int32Array(len);
  let head = -1;
  let tail = -1;
  let anchorNode = -1;
  let anchorTurn = -1;
  let anchorSession = '';
  for (let i = 0; i < len; i += 1) {
    const m = messages[i];
    if (m.role === 'agent_reply') {
      const mTurn = m.turn ?? 0;
      const mSession = m.sessionId ?? '';
      if (mTurn <= 0 || tail === -1) {
        prevNode[i] = tail;
        nextNode[i] = -1;
        if (tail === -1) head = i;
        else nextNode[tail] = i;
        tail = i;
        anchorNode = -1;
        continue;
      }
      let insertBefore = -1;
      if (anchorNode !== -1 && anchorTurn === mTurn && anchorSession === mSession) {
        insertBefore = anchorNode;
      } else {
        let cur = tail;
        let cachedBefore = -1;
        let cachedFound = false;
        const hasEarlierSameTurn = (beforeNode: number): boolean => {
          if (beforeNode === cachedBefore) return cachedFound;
          let found = false;
          for (let scan = beforeNode === -1 ? -1 : prevNode[beforeNode]; scan !== -1; scan = prevNode[scan]) {
            const item = messages[scan];
            const iRole = item.role;
            if (iRole !== 'user' && iRole !== 'assistant' && iRole !== 'bot_out' && iRole !== 'bot_in') { break; }
            if (mSession && item.sessionId && item.sessionId !== mSession) { break; }
            const itemTurn = item.turn ?? 0;
            if (itemTurn === mTurn && (!mSession || (item.sessionId ?? '') === mSession || iRole === 'user')) { found = true; break; }
            if (iRole === 'user' && (itemTurn > mTurn || itemTurn === 0)) continue;
            break;
          }
          cachedBefore = beforeNode;
          cachedFound = found;
          return found;
        };
        while (cur !== -1) {
          const prev = messages[cur];
          const pRole = prev.role;
          const prevTurn = prev.turn ?? 0;
          const prevSession = prev.sessionId ?? '';
          if ((pRole === 'assistant' || pRole === 'bot_out' || pRole === 'bot_in') && prevTurn === mTurn && prevSession === mSession) {
            insertBefore = cur;
            cur = prevNode[cur];
            continue;
          }
          if (pRole === 'user' && (!mSession || !prevSession || prevSession === mSession)) {
            if (prev.steered) break;
            if (prevTurn > mTurn && (!mSession || prevSession === mSession)) {
              insertBefore = cur;
              cur = prevNode[cur];
              continue;
            }
            if ((prevTurn === mTurn || prevTurn === 0) && hasEarlierSameTurn(cur)) {
              insertBefore = cur;
              cur = prevNode[cur];
              continue;
            }
          }
          break;
        }
        anchorNode = insertBefore;
        anchorTurn = mTurn;
        anchorSession = mSession;
      }
      if (insertBefore === -1) {
        prevNode[i] = tail;
        nextNode[i] = -1;
        nextNode[tail] = i;
        tail = i;
      } else {
        const p = prevNode[insertBefore];
        prevNode[i] = p;
        nextNode[i] = insertBefore;
        if (p === -1) head = i;
        else nextNode[p] = i;
        prevNode[insertBefore] = i;
      }
    } else {
      prevNode[i] = tail;
      nextNode[i] = -1;
      if (tail === -1) head = i;
      else nextNode[tail] = i;
      tail = i;
      if (anchorNode !== -1) {
        const role = m.role;
        const turn = m.turn ?? 0;
        const session = m.sessionId ?? '';
        const keepsAnchor =
          (role === 'assistant' || role === 'bot_out' || role === 'bot_in') &&
          turn === anchorTurn &&
          session === anchorSession;
        if (!keepsAnchor) anchorNode = -1;
      }
    }
  }
  const out = new Array<ChatMessage>(len);
  let pos = 0;
  for (let cur = head; cur !== -1; cur = nextNode[cur]) {
    out[pos++] = messages[cur];
  }
  return cacheResult(out);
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
/**
 * Computes in a single O(N) backward pass whether each `agent_reply` entry in
 * `entries` should be displayed, matching `shouldDisplayAgentReplyEntry(entries, i)`
 * without quadratic forward rescanning.
 */
export function computeDisplayableAgentReplyFlags(
  entries: Array<{ kind: string; msg?: ChatMessage }>
): Uint8Array {
  const len = entries.length;
  const flags = new Uint8Array(len);
  let nextRelevant: ChatMessage | null = null;
  for (let i = len - 1; i >= 0; i -= 1) {
    const e = entries[i];
    if (!e || e.kind !== 'msg' || !e.msg) continue;
    const m = e.msg;
    const role = m.role;
    if (role === 'agent_reply') {
      const hasTools = Boolean(m.tools && m.tools.length > 0);
      const hasText = Boolean(m.text && hasNonWhitespace(m.text));
      if (!hasTools && !hasText) {
        flags[i] = 0;
        continue;
      }
      if (!nextRelevant) {
        flags[i] = 1;
      } else if (nextRelevant.role === 'user') {
        flags[i] = 1;
      } else if (nextRelevant.role === 'assistant') {
        const mTurn = m.turn ?? 0;
        const mSession = m.sessionId ?? '';
        const nextTurn = nextRelevant.turn ?? 0;
        const nextSession = nextRelevant.sessionId ?? '';
        const sameSession = !mSession || !nextSession || mSession === nextSession;
        const sameTurn = mTurn <= 0 || nextTurn <= 0 || mTurn === nextTurn;
        flags[i] = sameSession && sameTurn ? 0 : 1;
      } else {
        flags[i] = 1;
      }
      continue;
    }
    if (role === 'user' || role === 'assistant' || role === 'system' || role === 'context_rotation') {
      nextRelevant = m;
    }
  }
  return flags;
}
export function findLiveTurnInsertIndex(
  entries: Array<{ kind: string; msg?: ChatMessage; items?: ChatMessage[]; }>,
  sessionId?: string,
  turn?: number,
  queuedCount = 0,
  liveStartedAtMs = 0,
  afterMessageId?: string,
  opts?: { deterministicAnchor?: boolean },
): number {
  const deterministicAnchor = Boolean(opts?.deterministicAnchor);
  const hasTurn = typeof turn === 'number' && turn > 0;
  let remainingQueued = Math.max(0, Math.floor(queuedCount || 0));
  const targetAfterId = (afterMessageId || '').trim();
  let afterBoundaryIdx = -1;
  if (targetAfterId) {
    for (let i = entries.length - 1; i >= 0; i -= 1) {
      const e = entries[i];
      if (e.kind === 'msg' && e.msg?.id === targetAfterId) {
        afterBoundaryIdx = i;
        break;
      }
      if (e.kind === 'collab' && e.items?.some((it) => it.id === targetAfterId)) {
        afterBoundaryIdx = i;
        break;
      }
    }
    // New protocol (chat.live_turn_anchor): afterMessageId is a deterministic anchor.
    // Anchor directly after afterBoundaryIdx when found, or safely fall back to the tail
    // when afterMessageId slid out of the 200-message window.
    if (deterministicAnchor) {
      return afterBoundaryIdx >= 0 ? afterBoundaryIdx + 1 : entries.length;
    }
  }
  if (!hasTurn && remainingQueued === 0 && (!liveStartedAtMs || liveStartedAtMs <= 0) && afterBoundaryIdx < 0) { return entries.length; }
  const targetSession = sessionId ?? '';
  const matchesSession = (msg: ChatMessage): boolean => !targetSession || (msg.sessionId ?? '') === targetSession;
  const matchesSessionOrEmpty = (msg: ChatMessage): boolean => !targetSession || !msg.sessionId || msg.sessionId === targetSession;
  const isAfterLiveStart = (msg: ChatMessage): boolean => {
    if (deterministicAnchor) return false;
    if (!liveStartedAtMs || liveStartedAtMs <= 0 || !msg.createdAt) return false;
    const msgMs = parseIsoMs(msg.createdAt);
    return Number.isFinite(msgMs) && msgMs - liveStartedAtMs > 100;
  };
  const isAtOrBeforeLiveStart = (msg: ChatMessage): boolean => {
    if (afterBoundaryIdx >= 0 || deterministicAnchor) return false;
    if (!liveStartedAtMs || liveStartedAtMs <= 0 || !msg.createdAt) return false;
    const msgMs = parseIsoMs(msg.createdAt);
    return Number.isFinite(msgMs) && msgMs <= liveStartedAtMs;
  };
  let cachedBefore = -1;
  let cachedStop = -1;
  let cachedFound = false;
  const hasEarlierCurrentTurnEntry = (beforeIdx: number): boolean => {
    if (beforeIdx <= cachedBefore && beforeIdx > cachedStop) return cachedFound;
    let stop = -1;
    let found = false;
    for (let i = beforeIdx - 1; i >= 0; i -= 1) {
      if (afterBoundaryIdx >= 0 && i <= afterBoundaryIdx) { stop = i; found = true; break; }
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
    if (afterBoundaryIdx >= 0 && idx - 1 <= afterBoundaryIdx) break;
    const entry = entries[idx - 1];
    if (entry.kind === 'collab') {
      const items = entry.items;
      const first = items && items.length > 0 ? items[0] : undefined;
      if (hasTurn && first && matchesSession(first) && (first.turn ?? 0) === turn && !isAtOrBeforeLiveStart(first)) { idx -= 1; continue; }
      break;
    }
    if (entry.kind !== 'msg' || !entry.msg) break;
    const msg = entry.msg;
    const msgTurn = msg.turn ?? 0;
    if (msg.role === 'assistant' || msg.role === 'stage' || msg.role === 'card') {
      if (hasTurn && msgTurn === turn && matchesSession(msg) && !isAtOrBeforeLiveStart(msg)) { idx -= 1; continue; }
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

export function isUserQueuedItem(item: Pick<QueuedItem, 'kind' | 'source' | 'fromBotId'>): boolean {
  const explicit = (item.kind || '').trim().toLowerCase();
  if (explicit) return explicit === 'user';
  if ((item.fromBotId || '').trim()) return false;
  const src = (item.source || '').trim().toLowerCase();
  if (
    src.startsWith('bot:') ||
    src.startsWith('bot_reply:') ||
    src === 'task' ||
    src.startsWith('task:') ||
    src === 'ripple' ||
    src.startsWith('ripple:') ||
    src === 'routine' ||
    src.startsWith('routine:') ||
    src === 'system' ||
    src.startsWith('system:') ||
    src === 'card' ||
    src.startsWith('card:') ||
    src === 'terminal' ||
    src.startsWith('terminal:') ||
    src === 'webhook' ||
    src === 'auto_compact'
  ) {
    return false;
  }
  return true;
}

export function filterUserQueuedItems(items: QueuedItem[]): QueuedItem[] {
  return items.filter(isUserQueuedItem);
}

/**
 * Returns true when a queued item is actively in dequeue, promote/steer, or delete handoff
 * and must immediately hide/disable queue edit, delete, and promote controls.
 */
export function isQueuedItemInHandoff(
  item: Pick<QueuedItem, 'id' | 'dequeuing' | 'mode' | 'kind' | 'editable' | 'source' | 'fromBotId'>,
  handoffItemIds?: ReadonlySet<number>,
): boolean {
  if (handoffItemIds?.has(item.id)) return true;
  if (item.dequeuing) return true;
  const mode = (item.mode || '').trim().toLowerCase();
  if (mode === 'dequeuing' || mode === 'promoting' || mode === 'handoff') return true;
  if (isUserQueuedItem(item) && item.editable === false) return true;
  return false;
}

export interface PersistedMessageIdentity {
  role?: string;
  kind?: string;
  clientMsgId?: string;
  sendStatus?: string;
}

/**
 * Removes any queued items whose `clientMsgId` is already persisted in `durableMessages`
 * (ignoring synthetic local outbox messages with `sendStatus != null`), ensuring a message
 * never renders simultaneously in both `QueuedTray` and the main stream.
 */
export function filterUnpersistedQueuedItems(
  queuedItems: QueuedItem[],
  durableMessages: ReadonlyArray<PersistedMessageIdentity>,
): QueuedItem[] {
  if (queuedItems.length === 0 || durableMessages.length === 0) return queuedItems;
  const persistedClientIds = new Set<string>();
  for (let i = 0; i < durableMessages.length; i += 1) {
    const m = durableMessages[i];
    if (!m || m.sendStatus != null) continue;
    const isUser = m.role ? m.role === 'user' : m.kind ? m.kind === 'user' : true;
    if (!isUser) continue;
    const cid = typeof m.clientMsgId === 'string' ? m.clientMsgId.trim() : '';
    if (cid) persistedClientIds.add(cid);
  }
  if (persistedClientIds.size === 0) return queuedItems;
  let changed = false;
  const out: QueuedItem[] = [];
  for (let i = 0; i < queuedItems.length; i += 1) {
    const q = queuedItems[i];
    const cid = typeof q.clientMsgId === 'string' ? q.clientMsgId.trim() : '';
    if (cid && persistedClientIds.has(cid)) {
      changed = true;
      continue;
    }
    out.push(q);
  }
  return changed ? out : queuedItems;
}

export function effectiveUserQueuedCount(items: QueuedItem[], rawQueuedCount: number): number {
  if (items.length === 0) return Math.max(0, Math.floor(rawQueuedCount || 0));
  return filterUserQueuedItems(items).length;
}

export function findTimelineOverlayInsertIndex(
  entries: Array<{ createdAt?: string; msg?: ChatMessage; items?: ChatMessage[]; }>,
  overlayCreatedAt?: string
): number {
  const total = entries.length;
  const overlayMs = overlayCreatedAt ? parseIsoMs(overlayCreatedAt) : NaN;
  if (total === 0 || !Number.isFinite(overlayMs)) return total;
  let sawAnyDate = false;
  for (let idx = total - 1; idx >= 0; idx -= 1) {
    const entry = entries[idx];
    const ts =
      entry.msg?.createdAt ??
      (entry.items && entry.items.length > 0 ? entry.items[entry.items.length - 1].createdAt : undefined) ??
      entry.createdAt;
    const entryMs = ts ? parseIsoMs(ts) : NaN;
    if (!Number.isFinite(entryMs)) continue;
    sawAnyDate = true;
    if (entryMs <= overlayMs) return idx + 1;
  }
  return sawAnyDate ? 0 : total;
}

export interface TimelineOverlayItem<T = unknown> {
  key: string;
  createdAt?: string;
  isBlockingPrompt: boolean;
  payload: T;
}

export interface TimelineOverlayPlan<T = unknown> {
  byRenderIndex: Map<number, Array<TimelineOverlayItem<T>>>;
  trailing: Array<TimelineOverlayItem<T>>;
}

export function groupTimelineOverlays<T>(
  timelineEntries: Array<{ createdAt?: string; msg?: ChatMessage; items?: ChatMessage[]; }>,
  renderEntries: Array<{ origIdx: number; }>,
  minVisibleRenderIdx: number,
  overlays: Array<TimelineOverlayItem<T>>
): TimelineOverlayPlan<T> {
  const byRenderIndex = new Map<number, Array<TimelineOverlayItem<T>>>();
  const trailing: Array<TimelineOverlayItem<T>> = [];
  if (overlays.length === 0) return { byRenderIndex, trailing };
  const totalRender = renderEntries.length;
  const totalTimeline = timelineEntries.length;
  const clampedMin = Math.max(0, Math.min(minVisibleRenderIdx, totalRender));

  const mapOrigToRender = (origSlot: number): number => {
    let lo = 0;
    let hi = totalRender;
    while (lo < hi) {
      const mid = (lo + hi) >>> 1;
      if (renderEntries[mid].origIdx >= origSlot) hi = mid;
      else lo = mid + 1;
    }
    return lo;
  };

  let resolveOrigSlot: (overlayMs: number) => number;
  if (overlays.length === 1 || totalTimeline === 0) {
    resolveOrigSlot = (overlayMs: number) => {
      if (totalTimeline === 0 || !Number.isFinite(overlayMs)) return totalTimeline;
      let sawAnyDate = false;
      for (let idx = totalTimeline - 1; idx >= 0; idx -= 1) {
        const entry = timelineEntries[idx];
        const ts =
          entry.msg?.createdAt ??
          (entry.items && entry.items.length > 0 ? entry.items[entry.items.length - 1].createdAt : undefined) ??
          entry.createdAt;
        const entryMs = ts ? parseIsoMs(ts) : NaN;
        if (!Number.isFinite(entryMs)) continue;
        sawAnyDate = true;
        if (entryMs <= overlayMs) return idx + 1;
      }
      return sawAnyDate ? 0 : totalTimeline;
    };
  } else {
    const finiteMs: number[] = [];
    const finiteIdx: number[] = [];
    let prevMs = -Infinity;
    let monotonic = true;
    for (let idx = 0; idx < totalTimeline; idx += 1) {
      const entry = timelineEntries[idx];
      const ts =
        entry.msg?.createdAt ??
        (entry.items && entry.items.length > 0 ? entry.items[entry.items.length - 1].createdAt : undefined) ??
        entry.createdAt;
      const entryMs = ts ? parseIsoMs(ts) : NaN;
      if (!Number.isFinite(entryMs)) continue;
      if (monotonic && entryMs < prevMs) monotonic = false;
      prevMs = entryMs;
      finiteMs.push(entryMs);
      finiteIdx.push(idx);
    }
    const finiteLen = finiteMs.length;
    if (finiteLen === 0) {
      resolveOrigSlot = () => totalTimeline;
    } else if (monotonic) {
      resolveOrigSlot = (overlayMs: number) => {
        if (!Number.isFinite(overlayMs)) return totalTimeline;
        let lo = 0;
        let hi = finiteLen;
        while (lo < hi) {
          const mid = (lo + hi) >>> 1;
          if (finiteMs[mid] <= overlayMs) lo = mid + 1;
          else hi = mid;
        }
        return lo > 0 ? finiteIdx[lo - 1] + 1 : 0;
      };
    } else {
      resolveOrigSlot = (overlayMs: number) => {
        if (!Number.isFinite(overlayMs)) return totalTimeline;
        for (let k = finiteLen - 1; k >= 0; k -= 1) {
          if (finiteMs[k] <= overlayMs) return finiteIdx[k] + 1;
        }
        return 0;
      };
    }
  }

  const byRenderMs = new Map<number, Array<{ item: TimelineOverlayItem<T>; ms: number }>>();
  const trailingMs: Array<{ item: TimelineOverlayItem<T>; ms: number }> = [];
  for (let i = 0; i < overlays.length; i += 1) {
    const item = overlays[i];
    const ms = item.createdAt ? parseIsoMs(item.createdAt) : NaN;
    const origSlot = resolveOrigSlot(ms);
    let renderSlot = mapOrigToRender(origSlot);
    if (renderSlot < clampedMin) {
      if (item.isBlockingPrompt) {
        renderSlot = clampedMin;
      } else {
        continue;
      }
    }
    if (renderSlot >= totalRender) {
      trailingMs.push({ item, ms });
    } else {
      const bucket = byRenderMs.get(renderSlot);
      if (bucket) bucket.push({ item, ms });
      else byRenderMs.set(renderSlot, [{ item, ms }]);
    }
  }

  const cmp = (a: { item: TimelineOverlayItem<T>; ms: number }, b: { item: TimelineOverlayItem<T>; ms: number }): number => {
    const aFin = Number.isFinite(a.ms);
    const bFin = Number.isFinite(b.ms);
    if (aFin && bFin) {
      if (a.ms !== b.ms) return a.ms - b.ms;
    } else if (aFin !== bFin) {
      return aFin ? -1 : 1;
    }
    return a.item.key < b.item.key ? -1 : a.item.key > b.item.key ? 1 : 0;
  };
  for (const [slot, bucket] of byRenderMs.entries()) {
    if (bucket.length > 1) bucket.sort(cmp);
    const items = new Array<TimelineOverlayItem<T>>(bucket.length);
    for (let i = 0; i < bucket.length; i += 1) items[i] = bucket[i].item;
    byRenderIndex.set(slot, items);
  }
  if (trailingMs.length > 1) trailingMs.sort(cmp);
  for (let i = 0; i < trailingMs.length; i += 1) trailing.push(trailingMs[i].item);
  return { byRenderIndex, trailing };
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
function hasNonWhitespace(s?: string): boolean {
  if (!s) return false;
  for (let i = 0; i < s.length; i += 1) {
    const c = s.charCodeAt(i);
    if (c > 32) return true;
    if (c !== 32 && c !== 10 && c !== 13 && c !== 9 && c !== 11 && c !== 12) return true;
  }
  return false;
}
export function liveTurnHasOutput(liveTurn?: { text?: string; interimText?: string; toolCount?: number; tools?: string[]; steps?: unknown[]; segments?: unknown[]; } | null): boolean {
  if (!liveTurn) return false;
  if (hasNonWhitespace(liveTurn.text)) return true;
  if (hasNonWhitespace(liveTurn.interimText)) return true;
  if ((liveTurn.toolCount ?? 0) > 0) return true;
  if (liveTurn.tools && liveTurn.tools.length > 0) return true;
  if (liveTurn.steps && liveTurn.steps.length > 0) return true;
  if (liveTurn.segments && liveTurn.segments.length > 0) return true;
  return false;
}
export type DurableUserMessageStatus = 'delivered' | 'processing' | 'replied';

export interface ComputeUserMessageStatusesOpts {
  botBusy?: boolean;
  botCompacting?: boolean;
  liveTurn?: {
    sessionId?: string;
    turn?: number;
    afterMessageId?: string;
  } | null;
}

function isReplyRole(role: string): boolean {
  return role === 'assistant' || role === 'agent_reply' || role === 'card' || role === 'stage';
}

function classifyDurableUserMessage(
  m: ChatMessage,
  seenReplySessions: Set<string>,
  seenReplyAnySession: boolean,
  isActivelyBusy: boolean,
  hasLiveMatcher: boolean,
  liveAfterId: string,
  liveSession: string,
  liveTurnNum: number,
  state: { claimedFallbackProcessing: boolean },
): DurableUserMessageStatus {
  const sid = (m.sessionId || '').trim();
  const hasLaterReply = seenReplyAnySession || (sid ? seenReplySessions.has(sid) : seenReplySessions.size > 0);
  if (hasLaterReply) {
    return 'replied';
  }
  if (isActivelyBusy) {
    if (m.steered) {
      if (m.botReadAt && m.botReadAt.trim().length > 0) {
        return 'processing';
      }
      return 'delivered';
    }
    if (hasLiveMatcher) {
      if (liveAfterId && liveAfterId === m.id) {
        return 'processing';
      }
      const sessionMatches = !liveSession || !sid || liveSession === sid;
      const mTurn = m.turn ?? 0;
      const turnMatches =
        liveTurnNum <= 0
          ? Boolean(liveSession && sessionMatches && !liveAfterId)
          : (mTurn > 0 ? mTurn === liveTurnNum : !liveAfterId);
      if (sessionMatches && turnMatches) {
        return 'processing';
      }
    } else if (!state.claimedFallbackProcessing) {
      state.claimedFallbackProcessing = true;
      return 'processing';
    }
  }
  return 'delivered';
}

export function computeUserMessageStatuses(
  messages: readonly ChatMessage[],
  opts?: ComputeUserMessageStatusesOpts,
): Map<string, DurableUserMessageStatus> {
  const statuses = new Map<string, DurableUserMessageStatus>();
  const len = messages.length;
  if (len === 0) return statuses;
  const isActivelyBusy = Boolean(opts?.botBusy && !opts?.botCompacting);
  const lt = opts?.liveTurn ?? null;
  const liveAfterId = (lt?.afterMessageId || '').trim();
  const liveSession = (lt?.sessionId || '').trim();
  const liveTurnNum = lt?.turn ?? 0;
  const hasLiveMatcher = Boolean(lt && (liveAfterId || liveSession || liveTurnNum > 0));
  const seenReplySessions = new Set<string>();
  let seenReplyAnySession = false;
  const state = { claimedFallbackProcessing: false };
  for (let i = len - 1; i >= 0; i -= 1) {
    const m = messages[i];
    if (isReplyRole(m.role)) {
      const sid = (m.sessionId || '').trim();
      if (sid) seenReplySessions.add(sid);
      else seenReplyAnySession = true;
      continue;
    }
    if (m.role !== 'user' || !m.id) continue;
    if (m.sendStatus != null) continue;
    statuses.set(
      m.id,
      classifyDurableUserMessage(
        m,
        seenReplySessions,
        seenReplyAnySession,
        isActivelyBusy,
        hasLiveMatcher,
        liveAfterId,
        liveSession,
        liveTurnNum,
        state,
      ),
    );
  }
  return statuses;
}

export function computeUserMessageStatusesFromEntries(
  entries: ReadonlyArray<{ kind: string; msg?: ChatMessage }>,
  opts?: ComputeUserMessageStatusesOpts,
): Map<string, DurableUserMessageStatus> {
  const statuses = new Map<string, DurableUserMessageStatus>();
  const len = entries.length;
  if (len === 0) return statuses;
  const isActivelyBusy = Boolean(opts?.botBusy && !opts?.botCompacting);
  const lt = opts?.liveTurn ?? null;
  const liveAfterId = (lt?.afterMessageId || '').trim();
  const liveSession = (lt?.sessionId || '').trim();
  const liveTurnNum = lt?.turn ?? 0;
  const hasLiveMatcher = Boolean(lt && (liveAfterId || liveSession || liveTurnNum > 0));
  const seenReplySessions = new Set<string>();
  let seenReplyAnySession = false;
  const state = { claimedFallbackProcessing: false };
  for (let i = len - 1; i >= 0; i -= 1) {
    const entry = entries[i];
    if (!entry || entry.kind !== 'msg' || !entry.msg) continue;
    const m = entry.msg;
    if (isReplyRole(m.role)) {
      const sid = (m.sessionId || '').trim();
      if (sid) seenReplySessions.add(sid);
      else seenReplyAnySession = true;
      continue;
    }
    if (m.role !== 'user' || !m.id) continue;
    if (m.sendStatus != null) continue;
    statuses.set(
      m.id,
      classifyDurableUserMessage(
        m,
        seenReplySessions,
        seenReplyAnySession,
        isActivelyBusy,
        hasLiveMatcher,
        liveAfterId,
        liveSession,
        liveTurnNum,
        state,
      ),
    );
  }
  return statuses;
}

export type UserMessageStatusGroupKey =
  | 'sending'
  | 'queued'
  | 'queued_front'
  | 'delivered'
  | 'processing'
  | 'replied';

export function resolveUserMessageStatusGroupKey(
  sendStatus: MessageSendStatus | undefined,
  appliedMode: string | undefined,
  durableStatus: DurableUserMessageStatus | undefined,
): UserMessageStatusGroupKey | null {
  if (sendStatus === 'failed') return null;
  if (sendStatus === 'sending') return 'sending';
  if (sendStatus === 'accepted_queued') {
    return appliedMode === 'queued_front' ? 'queued_front' : 'queued';
  }
  if (sendStatus === 'accepted_durable_pending') return 'delivered';
  return durableStatus ?? 'delivered';
}

export interface UserStatusVisibilityItem {
  isUser: boolean;
  alwaysShow?: boolean;
  statusKey?: UserMessageStatusGroupKey | null;
  hasSeparatorBefore?: boolean;
  hidden?: boolean;
}

export function computeVisibleUserStatusFlags(
  count: number,
  describeAt: (index: number) => UserStatusVisibilityItem,
): boolean[] {
  const visible = new Array<boolean>(count).fill(false);
  let nextVisibleKey: UserMessageStatusGroupKey | null = null;
  for (let i = count - 1; i >= 0; i -= 1) {
    const item = describeAt(i);
    if (item.hidden) {
      if (item.hasSeparatorBefore) {
        nextVisibleKey = null;
      }
      continue;
    }
    if (!item.isUser) {
      nextVisibleKey = null;
      continue;
    }
    if (item.alwaysShow) {
      visible[i] = true;
      nextVisibleKey = null;
      continue;
    }
    const curKey = item.statusKey ?? null;
    visible[i] = curKey === null || nextVisibleKey !== curKey;
    nextVisibleKey = item.hasSeparatorBefore ? null : curKey;
  }
  return visible;
}
