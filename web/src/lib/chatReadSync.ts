import type { BotReadPayload, BotStatus, ChatMessage } from '../types';
import { isSyntheticLocalMessage } from './hubSync.ts';

export const PRESENCE_HEARTBEAT_MS = 20_000;
export const READ_REPORT_DEBOUNCE_MS = 400;

const CLIENT_ID_STORAGE_KEY = 'pebble.presence.clientId';
const DEVICE_ID_STORAGE_KEY = 'pebble.presence.deviceId';

const UNREAD_COUNTING_ROLES: ReadonlySet<string> = new Set([
  'assistant',
  'stage',
  'card',
  'bot_in',
  'bot_out',
]);

export interface BotReadCursorState {
  unreadCount: number;
  lastReadAt: string;
  lastReadMsgId: string;
  firstUnreadMsgId: string;
  manualUnread: boolean;
}

export interface UnreadDividerSnapshot {
  botId: string;
  firstUnreadMsgId: string;
  lastReadAt: string;
  lastReadMsgId: string;
  unreadCount: number;
}

export const EMPTY_BOT_READ_STATE: Readonly<BotReadCursorState> = Object.freeze({
  unreadCount: 0,
  lastReadAt: '',
  lastReadMsgId: '',
  firstUnreadMsgId: '',
  manualUnread: false,
});

export function isUnreadCountingRole(role?: string): boolean {
  return Boolean(role && UNREAD_COUNTING_ROLES.has(role));
}

const ISO_UTC_RE = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d+))?Z$/i;

export function normalizeComparableUTC(raw?: string | null): string {
  const s = (raw || '').trim();
  if (!s) return '';
  const m = ISO_UTC_RE.exec(s);
  if (m) {
    const frac = (m[2] || '').padEnd(9, '0').slice(0, 9);
    return `${m[1]}.${frac}Z`;
  }
  const ms = Date.parse(s);
  if (Number.isFinite(ms)) {
    const iso = new Date(ms).toISOString();
    const im = ISO_UTC_RE.exec(iso);
    if (im) {
      const frac = (im[2] || '').padEnd(9, '0').slice(0, 9);
      return `${im[1]}.${frac}Z`;
    }
    return iso;
  }
  return s;
}

export function isMessageCoveredByReadCursor(
  msg: Pick<ChatMessage, 'id' | 'createdAt'> | null | undefined,
  readState?: Pick<BotReadCursorState, 'lastReadAt' | 'lastReadMsgId'> | null,
): boolean {
  if (!msg || !readState) return false;
  const msgId = (msg.id || '').trim();
  const lastReadMsgId = (readState.lastReadMsgId || '').trim();
  if (msgId && lastReadMsgId && msgId === lastReadMsgId) return true;
  const lastReadAt = normalizeComparableUTC(readState.lastReadAt);
  const msgAt = normalizeComparableUTC(msg.createdAt);
  if (!lastReadAt || !msgAt) return false;
  if (msgAt < lastReadAt) return true;
  if (msgAt === lastReadAt) {
    return lastReadMsgId === '' || msgId <= lastReadMsgId;
  }
  return false;
}

export function applyIncomingMessageToReadState(
  existing: BotReadCursorState | undefined,
  msg: Pick<ChatMessage, 'id' | 'role' | 'createdAt'>,
): BotReadCursorState {
  const cur = existing ?? EMPTY_BOT_READ_STATE;
  if (!isUnreadCountingRole(msg.role)) return cur;
  if (isMessageCoveredByReadCursor(msg, cur)) return cur;
  return {
    ...cur,
    unreadCount: Math.min(100, cur.unreadCount + 1),
    firstUnreadMsgId: cur.firstUnreadMsgId || msg.id || '',
  };
}

export function readStateFromBotStatus(bot: Pick<BotStatus, 'unreadCount' | 'lastReadAt' | 'lastReadMsgId' | 'firstUnreadMsgId' | 'manualUnread'>): BotReadCursorState {
  const unreadCount = typeof bot.unreadCount === 'number' && Number.isFinite(bot.unreadCount) && bot.unreadCount > 0
    ? Math.floor(bot.unreadCount)
    : 0;
  return {
    unreadCount,
    lastReadAt: (bot.lastReadAt || '').trim(),
    lastReadMsgId: (bot.lastReadMsgId || '').trim(),
    firstUnreadMsgId: (bot.firstUnreadMsgId || '').trim(),
    manualUnread: Boolean(bot.manualUnread),
  };
}

export function readStateFromPayload(payload: BotReadPayload): BotReadCursorState {
  return readStateFromBotStatus(payload);
}

export function areBotReadStatesEqual(a: BotReadCursorState | undefined, b: BotReadCursorState | undefined): boolean {
  const lhs = a ?? EMPTY_BOT_READ_STATE;
  const rhs = b ?? EMPTY_BOT_READ_STATE;
  return (
    lhs.unreadCount === rhs.unreadCount &&
    lhs.lastReadAt === rhs.lastReadAt &&
    lhs.lastReadMsgId === rhs.lastReadMsgId &&
    lhs.firstUnreadMsgId === rhs.firstUnreadMsgId &&
    lhs.manualUnread === rhs.manualUnread
  );
}

export function hasUnreadIndicator(state?: BotReadCursorState | null): boolean {
  if (!state) return false;
  return state.unreadCount > 0 || Boolean(state.manualUnread);
}

export function captureUnreadDividerSnapshot(botId: string, state?: BotReadCursorState | null): UnreadDividerSnapshot | null {
  if (!botId || !state) return null;
  if (state.unreadCount <= 0 && !state.firstUnreadMsgId) return null;
  return {
    botId,
    firstUnreadMsgId: state.firstUnreadMsgId,
    lastReadAt: state.lastReadAt,
    lastReadMsgId: state.lastReadMsgId,
    unreadCount: state.unreadCount,
  };
}

export function resolveUnreadDividerMessageId(
  messages: readonly ChatMessage[],
  snapshot: UnreadDividerSnapshot | null | undefined,
): string | null {
  if (!snapshot || messages.length === 0) return null;
  const explicit = (snapshot.firstUnreadMsgId || '').trim();
  if (explicit) {
    for (let i = 0; i < messages.length; i += 1) {
      const m = messages[i];
      if (m?.id === explicit && m.role !== 'internal' && m.role !== 'context_rotation') {
        return explicit;
      }
    }
  }
  if (snapshot.unreadCount <= 0) return null;
  const lastReadId = (snapshot.lastReadMsgId || '').trim();
  if (lastReadId) {
    let foundIdx = -1;
    for (let i = messages.length - 1; i >= 0; i -= 1) {
      if (messages[i]?.id === lastReadId) {
        foundIdx = i;
        break;
      }
    }
    if (foundIdx >= 0) {
      for (let i = foundIdx + 1; i < messages.length; i += 1) {
        const m = messages[i];
        if (m?.id && !isSyntheticLocalMessage(m) && isUnreadCountingRole(m.role)) {
          return m.id;
        }
      }
      return null;
    }
  }
  const lastReadAt = (snapshot.lastReadAt || '').trim();
  if (lastReadAt) {
    for (let i = 0; i < messages.length; i += 1) {
      const m = messages[i];
      if (!m?.id || isSyntheticLocalMessage(m) || !isUnreadCountingRole(m.role)) continue;
      if (m.createdAt && m.createdAt > lastReadAt) {
        return m.id;
      }
    }
  }
  return null;
}

export function findLatestDurableReadTarget(
  messages: readonly ChatMessage[],
): { lastReadMsgId: string; lastReadAt: string } | null {
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const m = messages[i];
    if (!m?.id || isSyntheticLocalMessage(m) || m.role === 'internal') continue;
    return {
      lastReadMsgId: m.id,
      lastReadAt: m.createdAt || '',
    };
  }
  return null;
}

export function shouldReportReadCursor(
  prevReported: { lastReadMsgId?: string; lastReadAt?: string } | undefined,
  next: { lastReadMsgId: string; lastReadAt: string } | null,
  hasPendingUnread: boolean,
): boolean {
  if (!next || !next.lastReadMsgId) {
    return hasPendingUnread;
  }
  if (hasPendingUnread) return true;
  if (!prevReported?.lastReadMsgId) return true;
  if (prevReported.lastReadMsgId === next.lastReadMsgId) return false;
  if (prevReported.lastReadAt && next.lastReadAt && next.lastReadAt < prevReported.lastReadAt) {
    return false;
  }
  return true;
}

function generateRandomId(prefix: string): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `${prefix}_${crypto.randomUUID().toLowerCase()}`;
  }
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 10)}`;
}

export function getOrCreateWebClientId(storage?: Pick<Storage, 'getItem' | 'setItem'> | null): string {
  const store = storage === undefined ? (typeof sessionStorage !== 'undefined' ? sessionStorage : null) : storage;
  if (store) {
    try {
      const existing = store.getItem(CLIENT_ID_STORAGE_KEY)?.trim();
      if (existing) return existing;
      const created = generateRandomId('web');
      store.setItem(CLIENT_ID_STORAGE_KEY, created);
      return created;
    } catch {
      // Fallback to in-memory id if storage is blocked.
    }
  }
  return generateRandomId('web');
}

export function getOrCreateWebDeviceId(storage?: Pick<Storage, 'getItem' | 'setItem'> | null): string {
  const store = storage === undefined ? (typeof localStorage !== 'undefined' ? localStorage : null) : storage;
  if (store) {
    try {
      const existing = store.getItem(DEVICE_ID_STORAGE_KEY)?.trim();
      if (existing) return existing;
      const created = generateRandomId('webdev');
      store.setItem(DEVICE_ID_STORAGE_KEY, created);
      return created;
    } catch {
      // Fallback to in-memory id if storage is blocked.
    }
  }
  return generateRandomId('webdev');
}

export interface ComputePresenceInput {
  visibilityState: string;
  windowFocused: boolean;
  view: 'chat' | 'settings';
  loginOpen: boolean;
  unboxOpen?: boolean;
  botInfoOpen?: boolean;
  standaloneDeskOpen?: boolean;
  deskOpen?: boolean;
  deskChatOpen?: boolean;
  activeBotId: string | null;
}

export function computeWebPresenceState(input: ComputePresenceInput): { focused: boolean; activeBotId: string } {
  const botId = (input.activeBotId || '').trim();
  if (!botId || input.loginOpen || input.unboxOpen) {
    return { focused: false, activeBotId: '' };
  }
  if (input.visibilityState === 'hidden' || !input.windowFocused) {
    return { focused: false, activeBotId: '' };
  }
  if (input.standaloneDeskOpen) {
    return { focused: false, activeBotId: '' };
  }
  if (input.deskOpen) {
    return input.deskChatOpen
      ? { focused: true, activeBotId: botId }
      : { focused: false, activeBotId: '' };
  }
  if (input.view !== 'chat' || input.botInfoOpen) {
    return { focused: false, activeBotId: '' };
  }
  return { focused: true, activeBotId: botId };
}
