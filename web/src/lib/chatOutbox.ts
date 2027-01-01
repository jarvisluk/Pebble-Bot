import type {
  BotTaskEvent,
  ChatMessage,
  MessageMedia,
  MessageReplyTo,
  MessageSendStatus,
  OutboxAttachmentMeta,
  PendingAttachment,
  PendingForward,
  QueuedItem,
} from '../types';
import {
  findFallbackMatchedLocalIndices,
  isLegacyFallbackMatch,
  isSyntheticLocalMessage,
  LEGACY_FALLBACK_BACKWARD_SKEW_FAILED_MS,
  LEGACY_FALLBACK_BACKWARD_SKEW_SENDING_MS,
  LEGACY_FALLBACK_FORWARD_WINDOW_MS,
  normalizedLocalClientMsgId,
} from './hubSync.ts';
import { parseIsoMs } from './theme.ts';

const STORAGE_PREFIX = 'pebble.chatOutbox.v1.';
const LAST_SCOPE_PREFIX = 'pebble.chatOutbox.lastScope.';
const BLOB_DB_NAME = 'pebble-chat-outbox-blobs';
const BLOB_DB_VERSION = 1;
const BLOB_STORE_NAME = 'blobs';
const MAX_OUTBOX_ITEMS_PER_BUCKET = 50;
const PENDING_MEDIA_PREFIX = 'pending_';
const PREVIEW_REVOKE_DELAY_MS = 4000;

export function isPendingOutboxMediaId(mediaId?: string): boolean {
  return !mediaId || mediaId.startsWith(PENDING_MEDIA_PREFIX);
}

export interface BotOutboxItem {
  clientMsgId: string;
  id: string;
  botId: string;
  text: string;
  mediaIds?: string[];
  attachments?: OutboxAttachmentMeta[];
  mode?: 'steer' | 'queue';
  replyTo?: MessageReplyTo | null;
  forward?: PendingForward | null;
  createdAt: string;
  sendStatus: MessageSendStatus;
  sendError?: string;
  appliedMode?: string;
  queueItemId?: number;
  seenInServerQueue?: boolean;
  serverMsgId?: string;
}

export interface TaskOutboxItem {
  clientMsgId: string;
  id: string;
  taskId: string;
  botId: string;
  text: string;
  mediaIds?: string[];
  attachments?: OutboxAttachmentMeta[];
  mode?: 'steer' | 'queue';
  createdAt: string;
  sendStatus: MessageSendStatus;
  sendError?: string;
  appliedMode?: string;
  queueItemId?: number;
  seenInServerQueue?: boolean;
}

export function isAcceptedOutboxStatus(status?: MessageSendStatus): boolean {
  return status === 'accepted_queued' || status === 'accepted_durable_pending';
}

export function classifySendResponse(resp: {
  accepted?: boolean;
  appliedMode?: string;
  queueItemId?: number;
  messageId?: string;
}): { isQueued: boolean; isInstantCommand: boolean; queueItemId: number; serverMsgId: string } {
  const mode = (resp.appliedMode || '').trim();
  const queueItemId =
    typeof resp.queueItemId === 'number' && Number.isFinite(resp.queueItemId) && resp.queueItemId > 0
      ? resp.queueItemId
      : 0;
  const serverMsgId = (resp.messageId || '').trim();
  const isQueued = mode === 'queued' || mode === 'queued_front' || queueItemId > 0;
  const isInstantCommand = !resp.accepted && !isQueued && !serverMsgId;
  return { isQueued, isInstantCommand, queueItemId, serverMsgId };
}

export interface RippleOutboxItem {
  id: string;
  rippleId: string;
  body: string;
  createdAt: string;
  sendStatus: MessageSendStatus;
  sendError?: string;
}

interface StoredScopeData {
  version: number;
  bots: Record<string, BotOutboxItem[]>;
  tasks: Record<string, TaskOutboxItem[]>;
  ripples: Record<string, RippleOutboxItem[]>;
}

export interface CachedBlobEntry {
  blob: Blob;
  name: string;
  mimeType: string;
}

export interface OutboxBlobStore {
  put(key: string, blob: Blob, name: string, mimeType?: string): Promise<void>;
  get(key: string): Promise<CachedBlobEntry | null>;
  delete(key: string): Promise<void>;
  deleteMany(keys: string[]): Promise<void>;
}

export interface OutboxStorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export function generateClientMsgId(): string {
  try {
    if (typeof globalThis !== 'undefined' && typeof globalThis.crypto?.randomUUID === 'function') {
      return globalThis.crypto.randomUUID();
    }
  } catch {
    // Fallback below
  }
  return `cmsg_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 10)}`;
}

export function localOutboxMessageId(clientMsgId: string): string {
  return `local_${clientMsgId}`;
}

export function makeOutboxBlobKey(clientMsgId: string, mediaId: string, idx: number): string {
  return `${clientMsgId}:${mediaId || idx}`;
}

export function buildOutboxAttachments(
  clientMsgId: string,
  mediaIds?: string[],
  pendingAttachments?: PendingAttachment[],
): {
  attachments: OutboxAttachmentMeta[];
  mediaIds: string[];
  filesByBlobKey: Map<string, { blob: Blob; name: string; mimeType: string }>;
  inFlightUploads: Map<string, Promise<{ media: MessageMedia }>>;
} {
  const attachments: OutboxAttachmentMeta[] = [];
  const resolvedMediaIds: string[] = [];
  const filesByBlobKey = new Map<string, { blob: Blob; name: string; mimeType: string }>();
  const inFlightUploads = new Map<string, Promise<{ media: MessageMedia }>>();

  if (Array.isArray(pendingAttachments) && pendingAttachments.length > 0) {
    for (let i = 0; i < pendingAttachments.length; i += 1) {
      const matched = pendingAttachments[i];
      if (!matched || matched.error) continue;
      const serverId = matched.media?.id || '';
      if (!serverId && !matched.file) continue;
      const mid = serverId || `${PENDING_MEDIA_PREFIX}${clientMsgId}_${i}`;
      const name = matched.media?.name || matched.name || matched.file?.name || 'file';
      const kind: 'image' | 'file' = matched.media?.kind === 'image' || matched.kind === 'image' ? 'image' : 'file';
      const mimeType = matched.media?.mimeType || matched.file?.type || undefined;
      const size = matched.media?.size ?? matched.file?.size;
      const url = serverId ? (matched.media?.url || `/api/media/${encodeURIComponent(serverId)}`) : '';
      let localBlobKey: string | undefined;
      if (matched.file) {
        localBlobKey = makeOutboxBlobKey(clientMsgId, mid, i);
        filesByBlobKey.set(localBlobKey, {
          blob: matched.file,
          name,
          mimeType: mimeType || matched.file.type || 'application/octet-stream',
        });
        if (isPendingOutboxMediaId(mid) && matched.uploadPromise) {
          inFlightUploads.set(localBlobKey, matched.uploadPromise);
        }
      }
      attachments.push({ mediaId: mid, name, kind, mimeType, size, url, localBlobKey });
      resolvedMediaIds.push(mid);
    }
    return { attachments, mediaIds: resolvedMediaIds, filesByBlobKey, inFlightUploads };
  }

  const ids = Array.isArray(mediaIds) ? mediaIds : [];
  for (let i = 0; i < ids.length; i += 1) {
    const mid = ids[i];
    if (!mid) continue;
    const url = isPendingOutboxMediaId(mid) ? '' : `/api/media/${encodeURIComponent(mid)}`;
    attachments.push({ mediaId: mid, name: 'file', kind: 'file', url });
    resolvedMediaIds.push(mid);
  }
  return { attachments, mediaIds: resolvedMediaIds, filesByBlobKey, inFlightUploads };
}

export function outboxAttachmentsToMedia(
  attachments?: OutboxAttachmentMeta[],
  opts?: { preferServerUrl?: boolean; resolvePreviewUrl?: (blobKey: string) => string | undefined },
): MessageMedia[] | undefined {
  if (!attachments || attachments.length === 0) return undefined;
  const resolvePreview =
    opts?.resolvePreviewUrl ??
    ((blobKey: string) => (defaultPreviewResolver ? defaultPreviewResolver(blobKey) : undefined));
  return attachments.map((a) => {
    const serverUrl = a.url || (isPendingOutboxMediaId(a.mediaId) ? '' : `/api/media/${encodeURIComponent(a.mediaId)}`);
    const localPreview = !opts?.preferServerUrl && a.kind === 'image' && a.localBlobKey ? resolvePreview(a.localBlobKey) : undefined;
    return {
      id: a.mediaId,
      kind: a.kind,
      url: localPreview || serverUrl,
      mimeType: a.mimeType,
      name: a.name,
      size: a.size,
      localBlobKey: a.localBlobKey,
    };
  });
}

let defaultPreviewResolver: ((blobKey: string) => string | undefined) | null = null;

export function outboxItemToChatMessage(item: BotOutboxItem): ChatMessage {
  const accepted = isAcceptedOutboxStatus(item.sendStatus);
  const isQueued = item.sendStatus === 'accepted_queued';
  const commentMedia = outboxAttachmentsToMedia(item.attachments, accepted ? { preferServerUrl: false } : undefined);
  const fwd = item.forward;
  let text = item.text;
  let media = commentMedia;
  let forwardedFrom: ChatMessage['forwardedFrom'];
  if (fwd) {
    const commentText = (item.text || '').trim();
    const isMerged = Boolean(fwd.merged || (fwd.items && fwd.items.length > 0));
    if (isMerged && fwd.items && fwd.items.length > 0) {
      const fwdText = (fwd.text || '').trim();
      text = commentText && fwdText ? `${commentText}\n\n${fwdText}` : (commentText || fwdText);
      const allFwdMedia: MessageMedia[] = [];
      const seenMedia = new Set<string>();
      const projectedItems = fwd.items.map((it) => {
        const itemMediaIds: string[] = [];
        for (const m of it.media || []) {
          if (m.id) {
            itemMediaIds.push(m.id);
            if (!seenMedia.has(m.id)) {
              seenMedia.add(m.id);
              allFwdMedia.push(m);
            }
          }
        }
        return {
          messageId: it.messageId,
          role: it.role,
          senderName: it.senderName,
          createdAt: it.createdAt,
          text: (it.text || '').trim(),
          mediaIds: itemMediaIds.length > 0 ? itemMediaIds : undefined,
        };
      });
      const mergedMedia = [...allFwdMedia, ...(commentMedia || [])];
      media = mergedMedia.length > 0 ? mergedMedia : undefined;
      forwardedFrom = {
        botId: fwd.sourceBotId,
        botName: fwd.sourceBotName,
        messageId: fwd.messageId || projectedItems[0]?.messageId || '',
        role: 'merged',
        senderName: fwd.sourceBotName,
        createdAt: fwd.createdAt || projectedItems[0]?.createdAt,
        text: fwdText,
        mediaIds: allFwdMedia.map((m) => m.id).filter(Boolean),
        comment: commentText,
        hasPayload: true,
        merged: true,
        items: projectedItems,
      };
    } else {
      const fwdText = (fwd.text || '').trim();
      text = commentText && fwdText ? `${commentText}\n\n${fwdText}` : (commentText || fwdText);
      const fwdMedia = fwd.media && fwd.media.length > 0 ? fwd.media : [];
      const mergedMedia = [...fwdMedia, ...(commentMedia || [])];
      media = mergedMedia.length > 0 ? mergedMedia : undefined;
      forwardedFrom = {
        botId: fwd.sourceBotId,
        botName: fwd.sourceBotName,
        messageId: fwd.messageId,
        role: fwd.role,
        senderName: fwd.senderName,
        createdAt: fwd.createdAt,
        text: fwdText,
        mediaIds: fwdMedia.map((m) => m.id).filter(Boolean),
        comment: commentText,
        hasPayload: true,
      };
    }
  }
  return {
    id: (accepted && item.serverMsgId) ? item.serverMsgId : (item.id || localOutboxMessageId(item.clientMsgId)),
    botId: item.botId,
    role: 'user',
    from: 'web',
    text,
    media,
    replyTo: item.replyTo || undefined,
    forwardedFrom,
    createdAt: item.createdAt,
    clientMsgId: item.clientMsgId,
    steered: isQueued ? undefined : (item.mode === 'steer' ? true : undefined),
    sendStatus: item.sendStatus,
    sendError: accepted ? undefined : item.sendError,
    appliedMode: item.appliedMode,
    localRetryPayload: accepted
      ? undefined
      : {
          clientMsgId: item.clientMsgId,
          text: item.text,
          mediaIds: item.mediaIds ? [...item.mediaIds] : undefined,
          attachments: item.attachments ? item.attachments.map((a) => ({ ...a })) : undefined,
          mode: item.mode,
          replyTo: item.replyTo ?? null,
          forward: item.forward ?? null,
        },
  };
}

export function extractConfirmedClientMsgIds(
  messages: ChatMessage[],
  queuedItems?: QueuedItem[],
  outboxItems?: BotOutboxItem[],
  opts?: { serverSupportsClientMsgIDEcho?: boolean },
): Set<string> {
  const confirmed = new Set<string>();
  const durableMsgIds = new Set<string>();
  const legacyServerUsers: ChatMessage[] = [];
  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    if (m && !isSyntheticLocalMessage(m)) {
      if (m.id) durableMsgIds.add(m.id);
      const cid = typeof m.clientMsgId === 'string' ? m.clientMsgId.trim() : '';
      if (cid) {
        confirmed.add(cid);
      } else if (m.role === 'user') {
        legacyServerUsers.push(m);
      }
    }
  }
  if (Array.isArray(outboxItems)) {
    for (let i = 0; i < outboxItems.length; i += 1) {
      const it = outboxItems[i];
      if (it?.serverMsgId && durableMsgIds.has(it.serverMsgId)) {
        confirmed.add(it.clientMsgId);
      }
    }
  }
  if (Array.isArray(queuedItems)) {
    for (let i = 0; i < queuedItems.length; i += 1) {
      const q = queuedItems[i];
      if (q && q.clientMsgId) confirmed.add(q.clientMsgId);
    }
  }
  if (!opts?.serverSupportsClientMsgIDEcho && legacyServerUsers.length > 0 && Array.isArray(outboxItems) && outboxItems.length > 0) {
    const unmatched: BotOutboxItem[] = [];
    for (let i = 0; i < outboxItems.length; i += 1) {
      const it = outboxItems[i];
      if (it && it.clientMsgId && !confirmed.has(it.clientMsgId)) unmatched.push(it);
    }
    if (unmatched.length > 0) {
      const matchedIdx = findFallbackMatchedLocalIndices(
        unmatched.map((it) => outboxItemToChatMessage(it)),
        legacyServerUsers,
      );
      for (const idx of matchedIdx) {
        confirmed.add(unmatched[idx].clientMsgId);
      }
    }
  }
  return confirmed;
}

export function extractConfirmedTaskClientMsgIds(
  events: BotTaskEvent[],
  queuedItems?: QueuedItem[],
  outboxItems?: TaskOutboxItem[],
  opts?: { serverSupportsClientMsgIDEcho?: boolean },
): Set<string> {
  const confirmed = new Set<string>();
  const legacyUserEvents: Array<{ text: string; mediaCount: number; createdAt: string }> = [];
  for (let i = 0; i < events.length; i += 1) {
    const ev = events[i];
    if (ev.eventType !== 'message' || !ev.payload || typeof ev.payload !== 'object') continue;
    const payload = ev.payload as Record<string, unknown>;
    const cmsg = payload.clientMsgId;
    if (typeof cmsg === 'string' && cmsg.trim()) {
      confirmed.add(cmsg.trim());
    } else if (String(payload.role || '').trim() === 'user') {
      const txt = typeof payload.text === 'string' ? payload.text.trim() : '';
      const mediaCount = Array.isArray(payload.media) ? payload.media.length : 0;
      legacyUserEvents.push({ text: txt, mediaCount, createdAt: ev.createdAt || '' });
    }
  }
  if (Array.isArray(queuedItems)) {
    for (let i = 0; i < queuedItems.length; i += 1) {
      const q = queuedItems[i];
      if (q && q.clientMsgId) confirmed.add(q.clientMsgId);
    }
  }
  if (!opts?.serverSupportsClientMsgIDEcho && legacyUserEvents.length > 0 && Array.isArray(outboxItems) && outboxItems.length > 0) {
    const usedLegacy = new Set<number>();
    for (const item of outboxItems) {
      if (!item.clientMsgId || confirmed.has(item.clientMsgId)) continue;
      const itemText = (item.text || '').trim();
      const itemMediaCount = Math.max(item.mediaIds?.length ?? 0, item.attachments?.length ?? 0);
      const localMs = parseIsoMs(item.createdAt);
      const minDelta =
        item.sendStatus === 'failed'
          ? -LEGACY_FALLBACK_BACKWARD_SKEW_FAILED_MS
          : -LEGACY_FALLBACK_BACKWARD_SKEW_SENDING_MS;
      for (let j = 0; j < legacyUserEvents.length; j += 1) {
        if (usedLegacy.has(j)) continue;
        const ev = legacyUserEvents[j];
        if (ev.text !== itemText || ev.mediaCount !== itemMediaCount) continue;
        const remoteMs = parseIsoMs(ev.createdAt);
        let timeOk = item.sendStatus !== 'failed';
        if (Number.isFinite(localMs) && Number.isFinite(remoteMs)) {
          const delta = remoteMs - localMs;
          timeOk = delta >= minDelta && delta <= LEGACY_FALLBACK_FORWARD_WINDOW_MS;
        }
        if (timeOk) {
          usedLegacy.add(j);
          confirmed.add(item.clientMsgId);
          break;
        }
      }
    }
  }
  return confirmed;
}

export function isAuthoritativeQueueSnapshot(
  queuedItems: QueuedItem[] | undefined,
  queuedCount?: number,
): boolean {
  if (Array.isArray(queuedItems)) {
    if (queuedItems.length === 0 && typeof queuedCount === 'number' && queuedCount > 0) {
      return false;
    }
    return true;
  }
  return !(typeof queuedCount === 'number' && queuedCount > 0);
}

function findMatchingServerQueuedItem(
  item: { clientMsgId: string; queueItemId?: number },
  serverQueuedItems?: QueuedItem[],
): QueuedItem | null {
  if (!Array.isArray(serverQueuedItems) || serverQueuedItems.length === 0) return null;
  for (let i = 0; i < serverQueuedItems.length; i += 1) {
    const q = serverQueuedItems[i];
    if (!q) continue;
    const qKind = (q.kind || '').trim().toLowerCase();
    if (qKind && qKind !== 'user') continue;
    if (q.clientMsgId && q.clientMsgId.trim() === item.clientMsgId) return q;
    if (item.queueItemId && item.queueItemId > 0 && q.id === item.queueItemId) return q;
  }
  return null;
}

function isRenderedInQueuedTray(
  item: { clientMsgId: string; queueItemId?: number },
  serverQueuedItems?: QueuedItem[],
): boolean {
  return findMatchingServerQueuedItem(item, serverQueuedItems) !== null;
}

/**
 * Pure view projection: (durableMsgs, serverQueuedItems, outboxEntries) -> rendered chat messages.
 *
 * Hard invariants:
 * 1. If durableMsgs already contains this clientMsgId / serverMsgId (or legacy match on old servers),
 *    the outbox entry is retired and only the durable message renders.
 * 2. Else if serverQueuedItems currently holds this item (rendered immediately at 0ms in QueuedTray),
 *    omit it from the message stream.
 * 3. Else if an accepted_queued item was already observed in serverQueuedItems (`seenInServerQueue`)
 *    and is now absent from an authoritative serverQueuedItems snapshot without a durable message
 *    (e.g. deleted locally or from another device), suppress it so no ghost bubble resurrects.
 * 4. Else (sending / failed / accepted_queued awaiting first bot_status / accepted_durable_pending),
 *    project it into the message stream in timestamp order.
 */
export function projectChatMessages(
  durableMsgs: ChatMessage[],
  serverQueuedItems: QueuedItem[] | undefined,
  outboxItems: BotOutboxItem[],
  opts?: { serverSupportsClientMsgIDEcho?: boolean },
): ChatMessage[] {
  if (outboxItems.length === 0) {
    return durableMsgs;
  }
  const durableConfirmed = extractConfirmedClientMsgIds(durableMsgs, undefined, outboxItems, opts);
  const visibleOutbox: BotOutboxItem[] = [];
  for (let i = 0; i < outboxItems.length; i += 1) {
    const item = outboxItems[i];
    if (!item.clientMsgId || durableConfirmed.has(item.clientMsgId)) continue;
    if (isRenderedInQueuedTray(item, serverQueuedItems)) continue;
    if (item.sendStatus === 'accepted_queued' && item.seenInServerQueue && Array.isArray(serverQueuedItems)) {
      continue;
    }
    visibleOutbox.push(item);
  }
  if (visibleOutbox.length === 0) {
    return durableMsgs;
  }
  return mergeOutboxIntoMessagesWithConfirmed(durableMsgs, visibleOutbox, durableConfirmed, opts);
}

/**
 * Pure view projection for Sub-bot task outbox items.
 * Retires when durable task user message event exists; suppresses while QueuedTray renders it
 * or once an already-seen queued item disappears from an authoritative server queue snapshot.
 */
export function projectTaskOutboxItems(
  events: BotTaskEvent[],
  serverQueuedItems: QueuedItem[] | undefined,
  outboxItems: TaskOutboxItem[],
  opts?: { serverSupportsClientMsgIDEcho?: boolean },
): TaskOutboxItem[] {
  if (outboxItems.length === 0) return outboxItems;
  const durableConfirmed = extractConfirmedTaskClientMsgIds(events, undefined, outboxItems, opts);
  const visible: TaskOutboxItem[] = [];
  for (let i = 0; i < outboxItems.length; i += 1) {
    const item = outboxItems[i];
    if (!item.clientMsgId || durableConfirmed.has(item.clientMsgId)) continue;
    if (isRenderedInQueuedTray(item, serverQueuedItems)) continue;
    if (item.sendStatus === 'accepted_queued' && item.seenInServerQueue && Array.isArray(serverQueuedItems)) {
      continue;
    }
    visible.push(item);
  }
  return visible;
}

export function mergeOutboxIntoMessages(
  messages: ChatMessage[],
  outboxItems: BotOutboxItem[],
  opts?: { serverSupportsClientMsgIDEcho?: boolean },
): ChatMessage[] {
  // Fast path: when outbox is empty (99%+ of hydration calls) and no synthetic
  // local placeholder exists, return the original list with zero allocations.
  if (outboxItems.length === 0) {
    let hasSyntheticLocal = false;
    for (let i = 0; i < messages.length; i += 1) {
      const m = messages[i];
      if (isSyntheticLocalMessage(m) && (m.clientMsgId || m.id.startsWith('local_'))) {
        hasSyntheticLocal = true;
        break;
      }
    }
    if (!hasSyntheticLocal) {
      return messages;
    }
  }

  const confirmedIds = extractConfirmedClientMsgIds(messages, undefined, outboxItems, opts);
  return mergeOutboxIntoMessagesWithConfirmed(messages, outboxItems, confirmedIds, opts);
}

function mergeOutboxIntoMessagesWithConfirmed(
  messages: ChatMessage[],
  outboxItems: BotOutboxItem[],
  confirmedIds: Set<string>,
  opts?: { serverSupportsClientMsgIDEcho?: boolean },
): ChatMessage[] {
  const activeByClientId = new Map<string, BotOutboxItem>();
  for (let i = 0; i < outboxItems.length; i += 1) {
    const item = outboxItems[i];
    if (!item.clientMsgId || confirmedIds.has(item.clientMsgId)) continue;
    activeByClientId.set(item.clientMsgId, item);
  }

  const fallbackMatchedInMessages = findFallbackMatchedLocalIndices(messages, messages, {
    sameListServerOrder: true,
    serverSupportsClientMsgIDEcho: opts?.serverSupportsClientMsgIDEcho,
  });

  let changed = false;
  const seenClientIds = new Set<string>();
  const out: ChatMessage[] = [];
  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    if (isSyntheticLocalMessage(m) && (m.clientMsgId || m.id.startsWith('local_'))) {
      const cid = normalizedLocalClientMsgId(m);
      if ((cid && confirmedIds.has(cid)) || fallbackMatchedInMessages.has(i)) {
        changed = true;
        continue;
      }
      const fromOutbox = cid ? activeByClientId.get(cid) : undefined;
      if (fromOutbox) {
        if (seenClientIds.has(cid)) {
          changed = true;
          continue;
        }
        seenClientIds.add(cid);
        const nextMsg = outboxItemToChatMessage(fromOutbox);
        const mediaChanged = (() => {
          const prevM = m.media || [];
          const nextM = nextMsg.media || [];
          if (prevM.length !== nextM.length) return true;
          for (let k = 0; k < prevM.length; k += 1) {
            if (prevM[k].id !== nextM[k].id || prevM[k].url !== nextM[k].url) return true;
          }
          return false;
        })();
        if (
          m.sendStatus !== nextMsg.sendStatus ||
          m.sendError !== nextMsg.sendError ||
          m.appliedMode !== nextMsg.appliedMode ||
          m.steered !== nextMsg.steered ||
          m.text !== nextMsg.text ||
          mediaChanged
        ) {
          changed = true;
          out.push(nextMsg);
        } else {
          out.push(m);
        }
        continue;
      }
      // Drop orphaned failed local placeholders no longer present in outbox.
      if (m.sendStatus === 'failed') {
        changed = true;
        continue;
      }
    }
    out.push(m);
  }

  for (const item of activeByClientId.values()) {
    if (seenClientIds.has(item.clientMsgId)) continue;
    changed = true;
    const nextMsg = outboxItemToChatMessage(item);
    const mTs = parseIsoMs(nextMsg.createdAt);
    const tailTs = out.length > 0 ? parseIsoMs(out[out.length - 1].createdAt) : Number.NaN;
    if (!Number.isFinite(mTs) || out.length === 0 || (Number.isFinite(tailTs) && tailTs <= mTs)) {
      out.push(nextMsg);
    } else {
      let insertAt = out.length;
      while (insertAt > 0) {
        const prevTs = parseIsoMs(out[insertAt - 1].createdAt);
        if (Number.isFinite(prevTs) && prevTs <= mTs) break;
        insertAt -= 1;
      }
      out.splice(insertAt, 0, nextMsg);
    }
  }

  return changed ? out : messages;
}

export class MemoryAndIndexedDBBlobStore implements OutboxBlobStore {
  private memory = new Map<string, CachedBlobEntry>();
  private dbPromise: Promise<IDBDatabase | null> | null = null;
  private enableIndexedDB: boolean;

  constructor(opts: { enableIndexedDB?: boolean } = {}) {
    this.enableIndexedDB = opts.enableIndexedDB !== false;
  }

  private open(): Promise<IDBDatabase | null> {
    if (!this.enableIndexedDB || typeof indexedDB === 'undefined') {
      return Promise.resolve(null);
    }
    if (this.dbPromise) return this.dbPromise;
    this.dbPromise = new Promise<IDBDatabase | null>((resolve) => {
      try {
        const req = indexedDB.open(BLOB_DB_NAME, BLOB_DB_VERSION);
        req.onupgradeneeded = () => {
          const db = req.result;
          if (!db.objectStoreNames.contains(BLOB_STORE_NAME)) {
            db.createObjectStore(BLOB_STORE_NAME, { keyPath: 'key' });
          }
        };
        req.onsuccess = () => resolve(req.result);
        req.onerror = () => resolve(null);
      } catch {
        resolve(null);
      }
    });
    return this.dbPromise;
  }

  async put(key: string, blob: Blob, name: string, mimeType?: string): Promise<void> {
    if (!key || !blob) return;
    const entry: CachedBlobEntry = {
      blob,
      name: name || 'file',
      mimeType: mimeType || blob.type || 'application/octet-stream',
    };
    this.memory.set(key, entry);
    const db = await this.open();
    if (!db) return;
    await new Promise<void>((resolve) => {
      try {
        const tx = db.transaction(BLOB_STORE_NAME, 'readwrite');
        tx.objectStore(BLOB_STORE_NAME).put({
          key,
          blob: entry.blob,
          name: entry.name,
          mimeType: entry.mimeType,
          savedAt: Date.now(),
        });
        tx.oncomplete = () => resolve();
        tx.onerror = () => resolve();
        tx.onabort = () => resolve();
      } catch {
        resolve();
      }
    });
  }

  async get(key: string): Promise<CachedBlobEntry | null> {
    if (!key) return null;
    const mem = this.memory.get(key);
    if (mem) return mem;
    const db = await this.open();
    if (!db) return null;
    return await new Promise<CachedBlobEntry | null>((resolve) => {
      try {
        const tx = db.transaction(BLOB_STORE_NAME, 'readonly');
        const req = tx.objectStore(BLOB_STORE_NAME).get(key);
        req.onsuccess = () => {
          const rec = req.result as { blob?: Blob; name?: string; mimeType?: string } | undefined;
          if (rec && rec.blob instanceof Blob) {
            const entry: CachedBlobEntry = {
              blob: rec.blob,
              name: typeof rec.name === 'string' && rec.name ? rec.name : 'file',
              mimeType: typeof rec.mimeType === 'string' && rec.mimeType ? rec.mimeType : rec.blob.type || 'application/octet-stream',
            };
            this.memory.set(key, entry);
            resolve(entry);
          } else {
            resolve(null);
          }
        };
        req.onerror = () => resolve(null);
      } catch {
        resolve(null);
      }
    });
  }

  async delete(key: string): Promise<void> {
    if (!key) return;
    this.memory.delete(key);
    const db = await this.open();
    if (!db) return;
    await new Promise<void>((resolve) => {
      try {
        const tx = db.transaction(BLOB_STORE_NAME, 'readwrite');
        tx.objectStore(BLOB_STORE_NAME).delete(key);
        tx.oncomplete = () => resolve();
        tx.onerror = () => resolve();
        tx.onabort = () => resolve();
      } catch {
        resolve();
      }
    });
  }

  async deleteMany(keys: string[]): Promise<void> {
    if (keys.length === 0) return;
    for (const k of keys) {
      if (k) this.memory.delete(k);
    }
    const db = await this.open();
    if (!db) return;
    await new Promise<void>((resolve) => {
      try {
        const tx = db.transaction(BLOB_STORE_NAME, 'readwrite');
        const store = tx.objectStore(BLOB_STORE_NAME);
        for (const k of keys) {
          if (k) store.delete(k);
        }
        tx.oncomplete = () => resolve();
        tx.onerror = () => resolve();
        tx.onabort = () => resolve();
      } catch {
        resolve();
      }
    });
  }
}

function defaultOrigin(): string {
  return typeof window !== 'undefined' && window.location?.origin ? window.location.origin : 'local';
}

function emptyScopeData(): StoredScopeData {
  return { version: 1, bots: {}, tasks: {}, ripples: {} };
}

function collectBlobKeysFromAttachments(attachments?: OutboxAttachmentMeta[]): string[] {
  if (!attachments || attachments.length === 0) return [];
  const keys: string[] = [];
  for (const a of attachments) {
    if (a.localBlobKey) keys.push(a.localBlobKey);
  }
  return keys;
}

function toFileObject(entry: CachedBlobEntry, fallbackName: string, fallbackType?: string): File {
  const name = entry.name || fallbackName || 'file';
  const type = entry.mimeType || fallbackType || entry.blob.type || 'application/octet-stream';
  if (typeof File !== 'undefined') {
    if (entry.blob instanceof File && entry.blob.name === name) {
      return entry.blob;
    }
    return new File([entry.blob], name, { type });
  }
  return Object.assign(entry.blob, { name, lastModified: Date.now() }) as unknown as File;
}

const EMPTY_BOT_ITEMS: BotOutboxItem[] = Object.freeze([]) as unknown as BotOutboxItem[];
const EMPTY_TASK_ITEMS: TaskOutboxItem[] = Object.freeze([]) as unknown as TaskOutboxItem[];
const EMPTY_RIPPLE_ITEMS: RippleOutboxItem[] = Object.freeze([]) as unknown as RippleOutboxItem[];

export class ChatOutboxStore {
  private storage: OutboxStorageLike | null;
  private blobStore: OutboxBlobStore;
  private origin: string;
  private activeScope: string;
  private scopes = new Map<string, StoredScopeData>();
  private loadedScopes = new Set<string>();
  private listeners = new Map<string, Set<() => void>>();
  private previewUrls = new Map<string, string>();
  private previewRev = 0;
  private pendingRevokeTimers = new Map<string, ReturnType<typeof setTimeout>>();
  private inFlightUploads = new Map<string, Promise<{ media: MessageMedia }>>();

  getPreviewUrl(localBlobKey?: string): string | undefined {
    if (!localBlobKey) return undefined;
    return this.previewUrls.get(localBlobKey);
  }

  getPreviewRevision(): number {
    return this.previewRev;
  }

  private registerPreviewBlobs(
    attachments?: OutboxAttachmentMeta[],
    filesByBlobKey?: Map<string, { blob: Blob; name: string; mimeType: string }>,
  ): void {
    if (!attachments || !filesByBlobKey || filesByBlobKey.size === 0) return;
    if (typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') return;
    for (const att of attachments) {
      if (att.kind !== 'image' || !att.localBlobKey) continue;
      const entry = filesByBlobKey.get(att.localBlobKey);
      if (!entry) continue;
      const pendingTimer = this.pendingRevokeTimers.get(att.localBlobKey);
      if (pendingTimer !== undefined) {
        clearTimeout(pendingTimer);
        this.pendingRevokeTimers.delete(att.localBlobKey);
      }
      if (!this.previewUrls.has(att.localBlobKey)) {
        try {
          this.previewUrls.set(att.localBlobKey, URL.createObjectURL(entry.blob));
        } catch {
          // Ignore environments where createObjectURL rejects non-native Blob mocks
        }
      }
    }
  }

  private scheduleRevokePreviewUrls(blobKeys: string[]): void {
    if (blobKeys.length === 0) return;
    for (const key of blobKeys) {
      this.inFlightUploads.delete(key);
      if (!this.previewUrls.has(key)) continue;
      const existingTimer = this.pendingRevokeTimers.get(key);
      if (existingTimer !== undefined) clearTimeout(existingTimer);
      const doRevoke = () => {
        this.pendingRevokeTimers.delete(key);
        const url = this.previewUrls.get(key);
        if (!url) return;
        this.previewUrls.delete(key);
        if (typeof URL !== 'undefined' && typeof URL.revokeObjectURL === 'function') {
          try {
            URL.revokeObjectURL(url);
          } catch {}
        }
      };
      if (typeof setTimeout === 'function') {
        const timer = setTimeout(doRevoke, PREVIEW_REVOKE_DELAY_MS);
        if (typeof timer === 'object' && timer !== null && typeof (timer as { unref?: () => void }).unref === 'function') {
          (timer as { unref: () => void }).unref();
        }
        this.pendingRevokeTimers.set(key, timer);
      } else {
        doRevoke();
      }
    }
  }

  private hydratePreviewUrlsForBucket(bucketKey: string, attachmentsList: Array<OutboxAttachmentMeta[] | undefined>): void {
    if (typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') return;
    const keys: string[] = [];
    for (const list of attachmentsList) {
      if (!list) continue;
      for (const att of list) {
        if (att.kind === 'image' && att.localBlobKey && !this.previewUrls.has(att.localBlobKey)) {
          keys.push(att.localBlobKey);
        }
      }
    }
    if (keys.length === 0) return;
    void Promise.all(
      keys.map(async (key) => {
        const entry = await this.blobStore.get(key);
        if (!entry || this.previewUrls.has(key)) return false;
        try {
          this.previewUrls.set(key, URL.createObjectURL(entry.blob));
          return true;
        } catch {
          return false;
        }
      }),
    ).then((results) => {
      if (results.some(Boolean)) {
        this.previewRev += 1;
        this.notify(bucketKey);
        this.notify('previews');
      }
    });
  }

  constructor(opts: {
    scope?: string;
    origin?: string;
    storage?: OutboxStorageLike | null;
    blobStore?: OutboxBlobStore;
  } = {}) {
    this.storage = opts.storage === undefined
      ? (typeof localStorage !== 'undefined' ? localStorage : null)
      : opts.storage;
    this.blobStore = opts.blobStore ?? new MemoryAndIndexedDBBlobStore();
    this.origin = opts.origin ?? defaultOrigin();
    if (opts.scope) {
      this.activeScope = opts.scope;
    } else {
      let remembered = '';
      if (this.storage) {
        try {
          remembered = this.storage.getItem(`${LAST_SCOPE_PREFIX}${this.origin}`) || '';
        } catch {
          remembered = '';
        }
      }
      this.activeScope = remembered || `origin:${this.origin}`;
    }
  }

  getActiveScope(): string {
    return this.activeScope;
  }

  setActiveScope(nextScope: string): void {
    const clean = (nextScope || '').trim();
    if (!clean || clean === this.activeScope) return;
    const prevScope = this.activeScope;
    this.activeScope = clean;
    if (this.storage) {
      try {
        this.storage.setItem(`${LAST_SCOPE_PREFIX}${this.origin}`, clean);
      } catch {}
    }
    this.ensureScopeLoaded(clean);
    // Notify wildcard and all subscribed keys so active views pick up the resolved scope.
    this.notifyAll();
    void prevScope;
  }

  private ensureScopeLoaded(scope: string): StoredScopeData {
    if (this.loadedScopes.has(scope)) {
      let data = this.scopes.get(scope);
      if (!data) {
        data = emptyScopeData();
        this.scopes.set(scope, data);
      }
      return data;
    }
    this.loadedScopes.add(scope);
    const data = emptyScopeData();
    let downgraded = false;
    if (this.storage) {
      try {
        const raw = this.storage.getItem(`${STORAGE_PREFIX}${scope}`);
        if (raw) {
          const parsed = JSON.parse(raw) as Partial<StoredScopeData>;
          if (parsed && parsed.version === 1) {
            if (parsed.bots && typeof parsed.bots === 'object') {
              for (const [botId, items] of Object.entries(parsed.bots)) {
                if (!botId || !Array.isArray(items) || items.length === 0) continue;
                const cleanItems: BotOutboxItem[] = [];
                for (const it of items) {
                  if (!it || typeof it.clientMsgId !== 'string' || !it.clientMsgId) continue;
                  const wasSending = it.sendStatus === 'sending';
                  if (wasSending) downgraded = true;
                  cleanItems.push({
                    ...it,
                    id: it.id || localOutboxMessageId(it.clientMsgId),
                    botId: it.botId || botId,
                    text: typeof it.text === 'string' ? it.text : '',
                    createdAt: typeof it.createdAt === 'string' && it.createdAt ? it.createdAt : new Date().toISOString(),
                    sendStatus: 'failed',
                    sendError: typeof it.sendError === 'string' ? it.sendError : undefined,
                  });
                }
                if (cleanItems.length > 0) data.bots[botId] = cleanItems;
              }
            }
            if (parsed.tasks && typeof parsed.tasks === 'object') {
              for (const [taskId, items] of Object.entries(parsed.tasks)) {
                if (!taskId || !Array.isArray(items) || items.length === 0) continue;
                const cleanItems: TaskOutboxItem[] = [];
                for (const it of items) {
                  if (!it || typeof it.clientMsgId !== 'string' || !it.clientMsgId) continue;
                  const wasSending = it.sendStatus === 'sending';
                  if (wasSending) downgraded = true;
                  cleanItems.push({
                    ...it,
                    id: it.id || localOutboxMessageId(it.clientMsgId),
                    taskId: it.taskId || taskId,
                    botId: typeof it.botId === 'string' ? it.botId : '',
                    text: typeof it.text === 'string' ? it.text : '',
                    createdAt: typeof it.createdAt === 'string' && it.createdAt ? it.createdAt : new Date().toISOString(),
                    sendStatus: 'failed',
                    sendError: typeof it.sendError === 'string' ? it.sendError : undefined,
                  });
                }
                if (cleanItems.length > 0) data.tasks[taskId] = cleanItems;
              }
            }
            if (parsed.ripples && typeof parsed.ripples === 'object') {
              for (const [rippleId, items] of Object.entries(parsed.ripples)) {
                if (!rippleId || !Array.isArray(items) || items.length === 0) continue;
                const cleanItems: RippleOutboxItem[] = [];
                for (const it of items) {
                  if (!it || typeof it.id !== 'string' || !it.id || typeof it.body !== 'string') continue;
                  const wasSending = it.sendStatus === 'sending';
                  if (wasSending) downgraded = true;
                  cleanItems.push({
                    ...it,
                    rippleId: it.rippleId || rippleId,
                    createdAt: typeof it.createdAt === 'string' && it.createdAt ? it.createdAt : new Date().toISOString(),
                    sendStatus: 'failed',
                    sendError: typeof it.sendError === 'string' ? it.sendError : undefined,
                  });
                }
                if (cleanItems.length > 0) data.ripples[rippleId] = cleanItems;
              }
            }
          }
        }
      } catch {
        // Ignore corrupt storage entry
      }
    }
    this.scopes.set(scope, data);
    if (downgraded) {
      this.persistScope(scope);
    }
    for (const [botId, items] of Object.entries(data.bots)) {
      this.hydratePreviewUrlsForBucket(`bot:${botId}`, items.map((it) => it.attachments));
    }
    for (const [taskId, items] of Object.entries(data.tasks)) {
      this.hydratePreviewUrlsForBucket(`task:${taskId}`, items.map((it) => it.attachments));
    }
    return data;
  }

  private persistScope(scope: string): void {
    if (!this.storage) return;
    const data = this.scopes.get(scope);
    const key = `${STORAGE_PREFIX}${scope}`;
    if (!data) {
      try { this.storage.removeItem(key); } catch {}
      return;
    }
    // Only persist sending/failed entries to disk so cold reload never resurrects
    // already server-accepted (accepted_queued / accepted_durable_pending) items as failed.
    const persistBots: Record<string, BotOutboxItem[]> = {};
    for (const [bid, list] of Object.entries(data.bots)) {
      const retryable = list.filter((it) => !isAcceptedOutboxStatus(it.sendStatus));
      if (retryable.length > 0) persistBots[bid] = retryable;
    }
    const persistTasks: Record<string, TaskOutboxItem[]> = {};
    for (const [tid, list] of Object.entries(data.tasks)) {
      const retryable = list.filter((it) => !isAcceptedOutboxStatus(it.sendStatus));
      if (retryable.length > 0) persistTasks[tid] = retryable;
    }
    const hasAny =
      Object.keys(persistBots).length > 0 ||
      Object.keys(persistTasks).length > 0 ||
      Object.keys(data.ripples).length > 0;
    try {
      if (!hasAny) {
        this.storage.removeItem(key);
      } else {
        this.storage.setItem(key, JSON.stringify({ version: 1, bots: persistBots, tasks: persistTasks, ripples: data.ripples }));
      }
    } catch {
      // Ignore storage quota errors
    }
  }

  subscribe(key: string, fn: () => void): () => void {
    let set = this.listeners.get(key);
    if (!set) {
      set = new Set();
      this.listeners.set(key, set);
    }
    set.add(fn);
    return () => {
      const cur = this.listeners.get(key);
      if (!cur) return;
      cur.delete(fn);
      if (cur.size === 0) this.listeners.delete(key);
    };
  }

  private notify(key: string): void {
    const exact = this.listeners.get(key);
    if (exact) {
      for (const fn of exact) fn();
    }
    const wildcard = this.listeners.get('*');
    if (wildcard) {
      for (const fn of wildcard) fn();
    }
  }

  private notifyAll(): void {
    const called = new Set<() => void>();
    for (const set of this.listeners.values()) {
      for (const fn of set) {
        if (called.has(fn)) continue;
        called.add(fn);
        fn();
      }
    }
  }

  // --- Bot Outbox ---

  getBotItems(botId: string, scope = this.activeScope): BotOutboxItem[] {
    if (!botId) return EMPTY_BOT_ITEMS;
    const data = this.ensureScopeLoaded(scope);
    return data.bots[botId] || EMPTY_BOT_ITEMS;
  }

  getBotItem(botId: string, clientMsgId: string, scope = this.activeScope): BotOutboxItem | undefined {
    if (!botId || !clientMsgId) return undefined;
    return this.getBotItems(botId, scope).find((it) => it.clientMsgId === clientMsgId);
  }

  hasSendingBotItems(botId: string, scope = this.activeScope): boolean {
    const items = this.getBotItems(botId, scope);
    for (let i = 0; i < items.length; i += 1) {
      if (items[i].sendStatus === 'sending' || isAcceptedOutboxStatus(items[i].sendStatus)) return true;
    }
    return false;
  }

  getAcceptedPendingIds(
    botId: string,
    scope = this.activeScope,
  ): { serverMsgIds: Set<string>; clientMsgIds: Set<string> } {
    const serverMsgIds = new Set<string>();
    const clientMsgIds = new Set<string>();
    const items = this.getBotItems(botId, scope);
    for (let i = 0; i < items.length; i += 1) {
      const it = items[i];
      if (it.sendStatus === 'accepted_durable_pending' || it.sendStatus === 'accepted_queued') {
        if (it.clientMsgId) clientMsgIds.add(it.clientMsgId);
        if (it.serverMsgId) serverMsgIds.add(it.serverMsgId);
      }
    }
    return { serverMsgIds, clientMsgIds };
  }

  listBotIdsWithItems(scope = this.activeScope): string[] {
    const data = this.ensureScopeLoaded(scope);
    return Object.keys(data.bots);
  }

  upsertBotItem(
    item: BotOutboxItem,
    filesByBlobKey?: Map<string, { blob: Blob; name: string; mimeType: string }>,
    inFlightUploads?: Map<string, Promise<{ media: MessageMedia }>>,
    scope = this.activeScope,
  ): BotOutboxItem {
    const normalized: BotOutboxItem = {
      ...item,
      id: item.id || localOutboxMessageId(item.clientMsgId),
    };
    if (filesByBlobKey && filesByBlobKey.size > 0) {
      for (const [k, v] of filesByBlobKey.entries()) {
        void this.blobStore.put(k, v.blob, v.name, v.mimeType);
      }
      this.registerPreviewBlobs(normalized.attachments, filesByBlobKey);
    }
    if (inFlightUploads && inFlightUploads.size > 0) {
      for (const [k, p] of inFlightUploads.entries()) {
        this.inFlightUploads.set(k, p);
      }
    }
    const data = this.ensureScopeLoaded(scope);
    const prev = data.bots[normalized.botId] || [];
    const idx = prev.findIndex((x) => x.clientMsgId === normalized.clientMsgId);
    let next: BotOutboxItem[];
    if (idx >= 0) {
      next = prev.slice();
      next[idx] = normalized;
    } else {
      next = [...prev, normalized];
      if (next.length > MAX_OUTBOX_ITEMS_PER_BUCKET) {
        const dropped = next.slice(0, next.length - MAX_OUTBOX_ITEMS_PER_BUCKET);
        next = next.slice(next.length - MAX_OUTBOX_ITEMS_PER_BUCKET);
        const dropKeys = dropped.flatMap((d) => collectBlobKeysFromAttachments(d.attachments));
        if (dropKeys.length > 0) {
          this.scheduleRevokePreviewUrls(dropKeys);
          void this.blobStore.deleteMany(dropKeys);
        }
      }
    }
    data.bots[normalized.botId] = next;
    this.persistScope(scope);
    this.notify(`bot:${normalized.botId}`);
    return normalized;
  }

  updateBotItem(
    botId: string,
    clientMsgId: string,
    patch: Partial<Pick<BotOutboxItem, 'text' | 'sendStatus' | 'sendError' | 'appliedMode' | 'mediaIds' | 'attachments' | 'queueItemId' | 'seenInServerQueue' | 'serverMsgId'>>,
    scope = this.activeScope,
  ): BotOutboxItem | null {
    if (!botId || !clientMsgId) return null;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.bots[botId];
    if (!prev || prev.length === 0) return null;
    const idx = prev.findIndex((x) => x.clientMsgId === clientMsgId);
    if (idx < 0) return null;
    const cur = prev[idx];
    // Monotonic guard: once accepted by server, never regress back to sending or failed.
    if (
      isAcceptedOutboxStatus(cur.sendStatus) &&
      (patch.sendStatus === 'sending' || patch.sendStatus === 'failed')
    ) {
      return cur;
    }
    const updated: BotOutboxItem = { ...cur, ...patch };
    const next = prev.slice();
    next[idx] = updated;
    data.bots[botId] = next;
    this.persistScope(scope);
    this.notify(`bot:${botId}`);
    return updated;
  }

  markBotItemAcceptedQueued(
    botId: string,
    clientMsgId: string,
    queueItemId?: number,
    appliedMode?: string,
    scope = this.activeScope,
  ): BotOutboxItem | null {
    const cleanMode = (appliedMode || '').trim() || undefined;
    return this.updateBotItem(
      botId,
      clientMsgId,
      {
        sendStatus: 'accepted_queued',
        sendError: undefined,
        appliedMode: cleanMode,
        queueItemId: queueItemId && queueItemId > 0 ? queueItemId : undefined,
      },
      scope,
    );
  }

  markBotItemAcceptedDurablePending(
    botId: string,
    clientMsgId: string,
    serverMsgId?: string,
    scope = this.activeScope,
  ): BotOutboxItem | null {
    const cleanServerId = (serverMsgId || '').trim() || undefined;
    return this.updateBotItem(
      botId,
      clientMsgId,
      {
        sendStatus: 'accepted_durable_pending',
        sendError: undefined,
        serverMsgId: cleanServerId,
      },
      scope,
    );
  }

  updateBotItemByQueueId(
    botId: string,
    queueItemId: number,
    patch: Partial<Pick<BotOutboxItem, 'text' | 'appliedMode'>>,
    clientMsgId?: string,
    scope = this.activeScope,
  ): BotOutboxItem | null {
    if (!botId) return null;
    if (clientMsgId) {
      const updated = this.updateBotItem(botId, clientMsgId, patch, scope);
      if (updated) return updated;
    }
    if (!queueItemId || queueItemId <= 0) return null;
    const match = this.getBotItems(botId, scope).find((it) => it.queueItemId === queueItemId);
    if (!match) return null;
    return this.updateBotItem(botId, match.clientMsgId, patch, scope);
  }

  markBotItemAcceptedDurablePendingByQueueId(
    botId: string,
    queueItemId: number,
    serverMsgId?: string,
    clientMsgId?: string,
    scope = this.activeScope,
  ): BotOutboxItem | null {
    if (!botId) return null;
    if (clientMsgId) {
      const updated = this.markBotItemAcceptedDurablePending(botId, clientMsgId, serverMsgId, scope);
      if (updated) return updated;
    }
    if (!queueItemId || queueItemId <= 0) return null;
    const match = this.getBotItems(botId, scope).find((it) => it.queueItemId === queueItemId);
    if (!match) return null;
    return this.markBotItemAcceptedDurablePending(botId, match.clientMsgId, serverMsgId, scope);
  }

  reconcileBotServerQueue(
    botId: string,
    serverQueuedItems: QueuedItem[] | undefined,
    opts?: { queuedCount?: number; scope?: string },
  ): boolean {
    if (!botId) return false;
    if (!isAuthoritativeQueueSnapshot(serverQueuedItems, opts?.queuedCount)) return false;
    const scope = opts?.scope ?? this.activeScope;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.bots[botId];
    if (!prev || prev.length === 0) return false;
    const queueList = Array.isArray(serverQueuedItems) ? serverQueuedItems : [];
    let changed = false;
    const kept: BotOutboxItem[] = [];
    const removedBlobKeys: string[] = [];
    for (let i = 0; i < prev.length; i += 1) {
      const it = prev[i];
      const matched = findMatchingServerQueuedItem(it, queueList);
      if (matched) {
        const nextQueueItemId = matched.id > 0 ? matched.id : it.queueItemId;
        const nextText = typeof matched.text === 'string' && matched.text.length > 0 ? matched.text : it.text;
        const nextAppliedMode =
          matched.mode === 'queued_front' || matched.mode === 'queued' || matched.mode === 'queue'
            ? (matched.mode === 'queue' ? 'queued' : matched.mode)
            : it.appliedMode;
        if (
          !it.seenInServerQueue ||
          it.queueItemId !== nextQueueItemId ||
          it.text !== nextText ||
          (it.sendStatus === 'accepted_queued' && it.appliedMode !== nextAppliedMode)
        ) {
          changed = true;
          kept.push({
            ...it,
            seenInServerQueue: true,
            queueItemId: nextQueueItemId,
            text: nextText,
            appliedMode: it.sendStatus === 'accepted_queued' ? nextAppliedMode : it.appliedMode,
          });
        } else {
          kept.push(it);
        }
        continue;
      }
      if (it.sendStatus === 'accepted_queued' && it.seenInServerQueue) {
        changed = true;
        removedBlobKeys.push(...collectBlobKeysFromAttachments(it.attachments));
        continue;
      }
      kept.push(it);
    }
    if (!changed) return false;
    if (kept.length === 0) delete data.bots[botId];
    else data.bots[botId] = kept;
    if (removedBlobKeys.length > 0) {
      this.scheduleRevokePreviewUrls(removedBlobKeys);
      void this.blobStore.deleteMany(removedBlobKeys);
    }
    this.persistScope(scope);
    this.notify(`bot:${botId}`);
    return true;
  }

  removeBotItemByQueueId(
    botId: string,
    queueItemId: number,
    clientMsgId?: string,
    scope = this.activeScope,
  ): boolean {
    if (!botId) return false;
    if (clientMsgId && this.removeBotItem(botId, clientMsgId, scope)) {
      return true;
    }
    if (!queueItemId || queueItemId <= 0) return false;
    const items = this.getBotItems(botId, scope);
    const match = items.find((it) => it.queueItemId === queueItemId);
    if (!match) return false;
    return this.removeBotItem(botId, match.clientMsgId, scope);
  }

  removeBotItem(botId: string, clientMsgId: string, scope = this.activeScope): boolean {
    if (!botId || !clientMsgId) return false;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.bots[botId];
    if (!prev || prev.length === 0) return false;
    const idx = prev.findIndex((x) => x.clientMsgId === clientMsgId);
    if (idx < 0) return false;
    const removed = prev[idx];
    const next = prev.filter((x) => x.clientMsgId !== clientMsgId);
    if (next.length === 0) delete data.bots[botId];
    else data.bots[botId] = next;
    const blobKeys = collectBlobKeysFromAttachments(removed.attachments);
    if (blobKeys.length > 0) {
      this.scheduleRevokePreviewUrls(blobKeys);
      void this.blobStore.deleteMany(blobKeys);
    }
    this.persistScope(scope);
    this.notify(`bot:${botId}`);
    return true;
  }

  clearBot(botId: string, scope = this.activeScope): void {
    if (!botId) return;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.bots[botId];
    if (!prev || prev.length === 0) return;
    delete data.bots[botId];
    const blobKeys = prev.flatMap((it) => collectBlobKeysFromAttachments(it.attachments));
    if (blobKeys.length > 0) {
      this.scheduleRevokePreviewUrls(blobKeys);
      void this.blobStore.deleteMany(blobKeys);
    }
    this.persistScope(scope);
    this.notify(`bot:${botId}`);
  }

  reconcileIncomingBotMessage(
    botId: string,
    msg: ChatMessage,
    scopeOrOpts: string | { scope?: string; serverSupportsClientMsgIDEcho?: boolean } = this.activeScope,
  ): string | null {
    if (!botId || !msg || isSyntheticLocalMessage(msg)) return null;
    const scope = typeof scopeOrOpts === 'string' ? scopeOrOpts : (scopeOrOpts.scope ?? this.activeScope);
    const strictEcho = typeof scopeOrOpts === 'object' && Boolean(scopeOrOpts.serverSupportsClientMsgIDEcho);
    const rawCid = typeof msg.clientMsgId === 'string' ? msg.clientMsgId.trim() : '';
    if (rawCid) {
      this.removeBotItem(botId, rawCid, scope);
      return rawCid;
    }
    const prev = this.getBotItems(botId, scope);
    if (prev.length === 0) return null;
    if (msg.id) {
      const byServerId = prev.find((it) => it.serverMsgId && it.serverMsgId === msg.id);
      if (byServerId) {
        this.removeBotItem(botId, byServerId.clientMsgId, scope);
        return byServerId.clientMsgId;
      }
    }
    if (strictEcho || msg.role !== 'user') return null;
    for (const matchFailed of [false, true]) {
      for (const it of prev) {
        if ((it.sendStatus === 'failed') !== matchFailed) continue;
        if (isLegacyFallbackMatch(outboxItemToChatMessage(it), msg)) {
          this.removeBotItem(botId, it.clientMsgId, scope);
          return it.clientMsgId;
        }
      }
    }
    return null;
  }

  reconcileBotDurableMessages(
    botId: string,
    durableMsgs: ChatMessage[],
    opts?: { scope?: string; serverSupportsClientMsgIDEcho?: boolean },
  ): boolean {
    const scope = opts?.scope ?? this.activeScope;
    const items = this.getBotItems(botId, scope);
    if (items.length === 0) return false;
    const confirmed = extractConfirmedClientMsgIds(durableMsgs, undefined, items, opts);
    return this.reconcileBotItems(botId, confirmed, scope);
  }

  reconcileBotItems(
    botId: string,
    confirmedClientMsgIds: ReadonlySet<string>,
    scope = this.activeScope,
  ): boolean {
    if (!botId || confirmedClientMsgIds.size === 0) return false;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.bots[botId];
    if (!prev || prev.length === 0) return false;
    const kept: BotOutboxItem[] = [];
    const removedBlobKeys: string[] = [];
    let removedAny = false;
    for (const it of prev) {
      if (confirmedClientMsgIds.has(it.clientMsgId)) {
        removedAny = true;
        removedBlobKeys.push(...collectBlobKeysFromAttachments(it.attachments));
      } else {
        kept.push(it);
      }
    }
    if (!removedAny) return false;
    if (kept.length === 0) delete data.bots[botId];
    else data.bots[botId] = kept;
    if (removedBlobKeys.length > 0) {
      this.scheduleRevokePreviewUrls(removedBlobKeys);
      void this.blobStore.deleteMany(removedBlobKeys);
    }
    this.persistScope(scope);
    this.notify(`bot:${botId}`);
    return true;
  }

  // --- Task Outbox ---

  getTaskItems(taskId: string, scope = this.activeScope): TaskOutboxItem[] {
    if (!taskId) return EMPTY_TASK_ITEMS;
    const data = this.ensureScopeLoaded(scope);
    return data.tasks[taskId] || EMPTY_TASK_ITEMS;
  }

  getTaskItem(taskId: string, clientMsgId: string, scope = this.activeScope): TaskOutboxItem | undefined {
    if (!taskId || !clientMsgId) return undefined;
    return this.getTaskItems(taskId, scope).find((it) => it.clientMsgId === clientMsgId);
  }

  upsertTaskItem(
    item: TaskOutboxItem,
    filesByBlobKey?: Map<string, { blob: Blob; name: string; mimeType: string }>,
    inFlightUploads?: Map<string, Promise<{ media: MessageMedia }>>,
    scope = this.activeScope,
  ): TaskOutboxItem {
    const normalized: TaskOutboxItem = {
      ...item,
      id: item.id || localOutboxMessageId(item.clientMsgId),
    };
    if (filesByBlobKey && filesByBlobKey.size > 0) {
      for (const [k, v] of filesByBlobKey.entries()) {
        void this.blobStore.put(k, v.blob, v.name, v.mimeType);
      }
      this.registerPreviewBlobs(normalized.attachments, filesByBlobKey);
    }
    if (inFlightUploads && inFlightUploads.size > 0) {
      for (const [k, p] of inFlightUploads.entries()) {
        this.inFlightUploads.set(k, p);
      }
    }
    const data = this.ensureScopeLoaded(scope);
    const prev = data.tasks[normalized.taskId] || [];
    const idx = prev.findIndex((x) => x.clientMsgId === normalized.clientMsgId);
    let next: TaskOutboxItem[];
    if (idx >= 0) {
      next = prev.slice();
      next[idx] = normalized;
    } else {
      next = [...prev, normalized];
      if (next.length > MAX_OUTBOX_ITEMS_PER_BUCKET) {
        const dropped = next.slice(0, next.length - MAX_OUTBOX_ITEMS_PER_BUCKET);
        next = next.slice(next.length - MAX_OUTBOX_ITEMS_PER_BUCKET);
        const dropKeys = dropped.flatMap((d) => collectBlobKeysFromAttachments(d.attachments));
        if (dropKeys.length > 0) {
          this.scheduleRevokePreviewUrls(dropKeys);
          void this.blobStore.deleteMany(dropKeys);
        }
      }
    }
    data.tasks[normalized.taskId] = next;
    this.persistScope(scope);
    this.notify(`task:${normalized.taskId}`);
    return normalized;
  }

  updateTaskItem(
    taskId: string,
    clientMsgId: string,
    patch: Partial<Pick<TaskOutboxItem, 'text' | 'sendStatus' | 'sendError' | 'appliedMode' | 'mediaIds' | 'attachments' | 'queueItemId' | 'seenInServerQueue'>>,
    scope = this.activeScope,
  ): TaskOutboxItem | null {
    if (!taskId || !clientMsgId) return null;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.tasks[taskId];
    if (!prev || prev.length === 0) return null;
    const idx = prev.findIndex((x) => x.clientMsgId === clientMsgId);
    if (idx < 0) return null;
    const cur = prev[idx];
    if (
      isAcceptedOutboxStatus(cur.sendStatus) &&
      (patch.sendStatus === 'sending' || patch.sendStatus === 'failed')
    ) {
      return cur;
    }
    const updated: TaskOutboxItem = { ...cur, ...patch };
    const next = prev.slice();
    next[idx] = updated;
    data.tasks[taskId] = next;
    this.persistScope(scope);
    this.notify(`task:${taskId}`);
    return updated;
  }

  markTaskItemAcceptedQueued(
    taskId: string,
    clientMsgId: string,
    queueItemId?: number,
    appliedMode?: string,
    scope = this.activeScope,
  ): TaskOutboxItem | null {
    const cleanMode = (appliedMode || '').trim() || undefined;
    return this.updateTaskItem(
      taskId,
      clientMsgId,
      {
        sendStatus: 'accepted_queued',
        sendError: undefined,
        appliedMode: cleanMode,
        queueItemId: queueItemId && queueItemId > 0 ? queueItemId : undefined,
      },
      scope,
    );
  }

  markTaskItemAcceptedDurablePending(
    taskId: string,
    clientMsgId: string,
    scope = this.activeScope,
  ): TaskOutboxItem | null {
    return this.updateTaskItem(
      taskId,
      clientMsgId,
      {
        sendStatus: 'accepted_durable_pending',
        sendError: undefined,
      },
      scope,
    );
  }

  updateTaskItemByQueueId(
    taskId: string,
    queueItemId: number,
    patch: Partial<Pick<TaskOutboxItem, 'text' | 'appliedMode'>>,
    clientMsgId?: string,
    scope = this.activeScope,
  ): TaskOutboxItem | null {
    if (!taskId) return null;
    if (clientMsgId) {
      const updated = this.updateTaskItem(taskId, clientMsgId, patch, scope);
      if (updated) return updated;
    }
    if (!queueItemId || queueItemId <= 0) return null;
    const match = this.getTaskItems(taskId, scope).find((it) => it.queueItemId === queueItemId);
    if (!match) return null;
    return this.updateTaskItem(taskId, match.clientMsgId, patch, scope);
  }

  markTaskItemAcceptedDurablePendingByQueueId(
    taskId: string,
    queueItemId: number,
    clientMsgId?: string,
    scope = this.activeScope,
  ): TaskOutboxItem | null {
    if (!taskId) return null;
    if (clientMsgId) {
      const updated = this.markTaskItemAcceptedDurablePending(taskId, clientMsgId, scope);
      if (updated) return updated;
    }
    if (!queueItemId || queueItemId <= 0) return null;
    const match = this.getTaskItems(taskId, scope).find((it) => it.queueItemId === queueItemId);
    if (!match) return null;
    return this.markTaskItemAcceptedDurablePending(taskId, match.clientMsgId, scope);
  }

  reconcileTaskServerQueue(
    taskId: string,
    serverQueuedItems: QueuedItem[] | undefined,
    opts?: { queuedCount?: number; scope?: string },
  ): boolean {
    if (!taskId) return false;
    if (!isAuthoritativeQueueSnapshot(serverQueuedItems, opts?.queuedCount)) return false;
    const scope = opts?.scope ?? this.activeScope;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.tasks[taskId];
    if (!prev || prev.length === 0) return false;
    const queueList = Array.isArray(serverQueuedItems) ? serverQueuedItems : [];
    let changed = false;
    const kept: TaskOutboxItem[] = [];
    const removedBlobKeys: string[] = [];
    for (let i = 0; i < prev.length; i += 1) {
      const it = prev[i];
      const matched = findMatchingServerQueuedItem(it, queueList);
      if (matched) {
        const nextQueueItemId = matched.id > 0 ? matched.id : it.queueItemId;
        const nextText = typeof matched.text === 'string' && matched.text.length > 0 ? matched.text : it.text;
        const nextAppliedMode =
          matched.mode === 'queued_front' || matched.mode === 'queued' || matched.mode === 'queue'
            ? (matched.mode === 'queue' ? 'queued' : matched.mode)
            : it.appliedMode;
        if (
          !it.seenInServerQueue ||
          it.queueItemId !== nextQueueItemId ||
          it.text !== nextText ||
          (it.sendStatus === 'accepted_queued' && it.appliedMode !== nextAppliedMode)
        ) {
          changed = true;
          kept.push({
            ...it,
            seenInServerQueue: true,
            queueItemId: nextQueueItemId,
            text: nextText,
            appliedMode: it.sendStatus === 'accepted_queued' ? nextAppliedMode : it.appliedMode,
          });
        } else {
          kept.push(it);
        }
        continue;
      }
      if (it.sendStatus === 'accepted_queued' && it.seenInServerQueue) {
        changed = true;
        removedBlobKeys.push(...collectBlobKeysFromAttachments(it.attachments));
        continue;
      }
      kept.push(it);
    }
    if (!changed) return false;
    if (kept.length === 0) delete data.tasks[taskId];
    else data.tasks[taskId] = kept;
    if (removedBlobKeys.length > 0) {
      this.scheduleRevokePreviewUrls(removedBlobKeys);
      void this.blobStore.deleteMany(removedBlobKeys);
    }
    this.persistScope(scope);
    this.notify(`task:${taskId}`);
    return true;
  }

  removeTaskItemByQueueId(
    taskId: string,
    queueItemId: number,
    clientMsgId?: string,
    scope = this.activeScope,
  ): boolean {
    if (!taskId) return false;
    if (clientMsgId && this.removeTaskItem(taskId, clientMsgId, scope)) {
      return true;
    }
    if (!queueItemId || queueItemId <= 0) return false;
    const items = this.getTaskItems(taskId, scope);
    const match = items.find((it) => it.queueItemId === queueItemId);
    if (!match) return false;
    return this.removeTaskItem(taskId, match.clientMsgId, scope);
  }

  reconcileTaskDurableEvents(
    taskId: string,
    events: BotTaskEvent[],
    opts?: { scope?: string; serverSupportsClientMsgIDEcho?: boolean },
  ): boolean {
    const scope = opts?.scope ?? this.activeScope;
    const items = this.getTaskItems(taskId, scope);
    if (items.length === 0) return false;
    const confirmed = extractConfirmedTaskClientMsgIds(events, undefined, items, opts);
    return this.reconcileTaskItems(taskId, confirmed, scope);
  }

  removeTaskItem(taskId: string, clientMsgId: string, scope = this.activeScope): boolean {
    if (!taskId || !clientMsgId) return false;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.tasks[taskId];
    if (!prev || prev.length === 0) return false;
    const idx = prev.findIndex((x) => x.clientMsgId === clientMsgId);
    if (idx < 0) return false;
    const removed = prev[idx];
    const next = prev.filter((x) => x.clientMsgId !== clientMsgId);
    if (next.length === 0) delete data.tasks[taskId];
    else data.tasks[taskId] = next;
    const blobKeys = collectBlobKeysFromAttachments(removed.attachments);
    if (blobKeys.length > 0) {
      this.scheduleRevokePreviewUrls(blobKeys);
      void this.blobStore.deleteMany(blobKeys);
    }
    this.persistScope(scope);
    this.notify(`task:${taskId}`);
    return true;
  }

  reconcileTaskItems(
    taskId: string,
    confirmedClientMsgIds: ReadonlySet<string>,
    scope = this.activeScope,
  ): boolean {
    if (!taskId || confirmedClientMsgIds.size === 0) return false;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.tasks[taskId];
    if (!prev || prev.length === 0) return false;
    const kept: TaskOutboxItem[] = [];
    const removedBlobKeys: string[] = [];
    let removedAny = false;
    for (const it of prev) {
      if (confirmedClientMsgIds.has(it.clientMsgId)) {
        removedAny = true;
        removedBlobKeys.push(...collectBlobKeysFromAttachments(it.attachments));
      } else {
        kept.push(it);
      }
    }
    if (!removedAny) return false;
    if (kept.length === 0) delete data.tasks[taskId];
    else data.tasks[taskId] = kept;
    if (removedBlobKeys.length > 0) {
      this.scheduleRevokePreviewUrls(removedBlobKeys);
      void this.blobStore.deleteMany(removedBlobKeys);
    }
    this.persistScope(scope);
    this.notify(`task:${taskId}`);
    return true;
  }

  // --- Ripple Outbox ---

  getRippleItems(rippleId: string, scope = this.activeScope): RippleOutboxItem[] {
    if (!rippleId) return EMPTY_RIPPLE_ITEMS;
    const data = this.ensureScopeLoaded(scope);
    return data.ripples[rippleId] || EMPTY_RIPPLE_ITEMS;
  }

  upsertRippleItem(item: RippleOutboxItem, scope = this.activeScope): RippleOutboxItem {
    const data = this.ensureScopeLoaded(scope);
    const prev = data.ripples[item.rippleId] || [];
    const idx = prev.findIndex((x) => x.id === item.id);
    let next: RippleOutboxItem[];
    if (idx >= 0) {
      next = prev.slice();
      next[idx] = item;
    } else {
      next = [...prev, item];
      if (next.length > MAX_OUTBOX_ITEMS_PER_BUCKET) {
        next = next.slice(next.length - MAX_OUTBOX_ITEMS_PER_BUCKET);
      }
    }
    data.ripples[item.rippleId] = next;
    this.persistScope(scope);
    this.notify(`ripple:${item.rippleId}`);
    return item;
  }

  updateRippleItem(
    rippleId: string,
    id: string,
    patch: Partial<Pick<RippleOutboxItem, 'sendStatus' | 'sendError'>>,
    scope = this.activeScope,
  ): RippleOutboxItem | null {
    if (!rippleId || !id) return null;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.ripples[rippleId];
    if (!prev || prev.length === 0) return null;
    const idx = prev.findIndex((x) => x.id === id);
    if (idx < 0) return null;
    const updated: RippleOutboxItem = { ...prev[idx], ...patch };
    const next = prev.slice();
    next[idx] = updated;
    data.ripples[rippleId] = next;
    this.persistScope(scope);
    this.notify(`ripple:${rippleId}`);
    return updated;
  }

  removeRippleItem(rippleId: string, id: string, scope = this.activeScope): boolean {
    if (!rippleId || !id) return false;
    const data = this.ensureScopeLoaded(scope);
    const prev = data.ripples[rippleId];
    if (!prev || prev.length === 0) return false;
    const idx = prev.findIndex((x) => x.id === id);
    if (idx < 0) return false;
    const next = prev.filter((x) => x.id !== id);
    if (next.length === 0) delete data.ripples[rippleId];
    else data.ripples[rippleId] = next;
    this.persistScope(scope);
    this.notify(`ripple:${rippleId}`);
    return true;
  }

  // --- Attachment Re-upload Helper (410 attachment_expired) ---

  async getAttachmentFile(att: OutboxAttachmentMeta): Promise<File | null> {
    if (!att.localBlobKey) return null;
    const entry = await this.blobStore.get(att.localBlobKey);
    if (!entry) return null;
    return toFileObject(entry, att.name, att.mimeType);
  }

  async getBlobText(localBlobKey?: string): Promise<string | null> {
    if (!localBlobKey) return null;
    const entry = await this.blobStore.get(localBlobKey);
    if (!entry) return null;
    if (typeof entry.blob.text === 'function') {
      return await entry.blob.text();
    }
    return null;
  }

  async reuploadExpiredAttachments(
    botId: string,
    attachments: OutboxAttachmentMeta[] | undefined,
    missingMediaIds: string[] | undefined,
    uploadFn: (botId: string, file: File) => Promise<{ media: MessageMedia }>,
  ): Promise<{ mediaIds: string[]; attachments: OutboxAttachmentMeta[] }> {
    if (!attachments || attachments.length === 0) {
      throw new Error('Attachment expired and cannot be re-uploaded');
    }
    const missingSet = missingMediaIds && missingMediaIds.length > 0 ? new Set(missingMediaIds) : null;
    const nextAttachments: OutboxAttachmentMeta[] = [];
    const nextMediaIds: string[] = [];
    for (let i = 0; i < attachments.length; i += 1) {
      const att = attachments[i];
      const needsReupload = !missingSet || missingSet.has(att.mediaId);
      if (!needsReupload) {
        nextAttachments.push(att);
        nextMediaIds.push(att.mediaId);
        continue;
      }
      const file = await this.getAttachmentFile(att);
      if (!file) {
        throw new Error(`Attachment expired: ${att.name}`);
      }
      const res = await uploadFn(botId, file);
      const newId = res.media.id;
      const updatedAtt: OutboxAttachmentMeta = {
        ...att,
        mediaId: newId,
        url: res.media.url || `/api/media/${encodeURIComponent(newId)}`,
        mimeType: res.media.mimeType || att.mimeType,
        size: res.media.size ?? att.size,
      };
      nextAttachments.push(updatedAtt);
      nextMediaIds.push(newId);
    }
    return { mediaIds: nextMediaIds, attachments: nextAttachments };
  }

  async uploadPendingAttachments(
    botId: string,
    attachments: OutboxAttachmentMeta[] | undefined,
    uploadFn: (botId: string, file: File) => Promise<{ media: MessageMedia }>,
    onProgress?: (mediaIds: string[], attachments: OutboxAttachmentMeta[]) => void,
  ): Promise<{ mediaIds: string[]; attachments: OutboxAttachmentMeta[] }> {
    if (!attachments || attachments.length === 0) {
      return { mediaIds: [], attachments: [] };
    }
    const nextAttachments = attachments.map((a) => ({ ...a }));
    let anyUpdated = false;
    for (let i = 0; i < nextAttachments.length; i += 1) {
      const att = nextAttachments[i];
      if (!isPendingOutboxMediaId(att.mediaId)) continue;
      let res: { media: MessageMedia } | null = null;
      const inFlight = att.localBlobKey ? this.inFlightUploads.get(att.localBlobKey) : undefined;
      if (inFlight && att.localBlobKey) {
        this.inFlightUploads.delete(att.localBlobKey);
        try {
          res = await inFlight;
        } catch (err) {
          if (anyUpdated) {
            onProgress?.(nextAttachments.map((x) => x.mediaId), nextAttachments);
          }
          throw err;
        }
      } else {
        const file = await this.getAttachmentFile(att);
        if (!file) {
          if (anyUpdated) {
            onProgress?.(nextAttachments.map((x) => x.mediaId), nextAttachments);
          }
          throw new Error(`Attachment unavailable: ${att.name}`);
        }
        try {
          res = await uploadFn(botId, file);
        } catch (err) {
          if (anyUpdated) {
            onProgress?.(nextAttachments.map((x) => x.mediaId), nextAttachments);
          }
          throw err;
        }
      }
      const newId = res.media.id;
      nextAttachments[i] = {
        ...att,
        mediaId: newId,
        name: res.media.name || att.name,
        kind: res.media.kind === 'image' ? 'image' : att.kind,
        url: res.media.url || `/api/media/${encodeURIComponent(newId)}`,
        mimeType: res.media.mimeType || att.mimeType,
        size: res.media.size ?? att.size,
      };
      anyUpdated = true;
    }
    const nextMediaIds = nextAttachments.map((x) => x.mediaId);
    if (anyUpdated) {
      onProgress?.(nextMediaIds, nextAttachments);
    }
    return { mediaIds: nextMediaIds, attachments: nextAttachments };
  }

  async sendWithAttachmentRetry<T>(opts: {
    botId: string;
    mediaIds?: string[];
    attachments?: OutboxAttachmentMeta[];
    send: (mediaIds: string[] | undefined) => Promise<T>;
    upload: (botId: string, file: File) => Promise<{ media: MessageMedia }>;
    onAttachmentsUpdated?: (mediaIds: string[], attachments: OutboxAttachmentMeta[]) => void;
  }): Promise<T> {
    let currentMediaIds = opts.mediaIds;
    let currentAttachments = opts.attachments;
    const hasPending = Boolean(
      currentAttachments && currentAttachments.some((a) => isPendingOutboxMediaId(a.mediaId)),
    );
    if (hasPending && currentAttachments) {
      const uploaded = await this.uploadPendingAttachments(
        opts.botId,
        currentAttachments,
        opts.upload,
        opts.onAttachmentsUpdated,
      );
      currentMediaIds = uploaded.mediaIds;
      currentAttachments = uploaded.attachments;
    }
    try {
      return await opts.send(currentMediaIds);
    } catch (err) {
      const apiErr = err as { status?: unknown; code?: unknown; missingMediaIds?: unknown } | null;
      const isExpired = Boolean(
        apiErr && (apiErr.status === 410 || apiErr.code === 'attachment_expired'),
      );
      if (!isExpired || !currentAttachments || currentAttachments.length === 0) {
        throw err;
      }
      const missingMediaIds = Array.isArray(apiErr?.missingMediaIds)
        ? apiErr.missingMediaIds.filter((x): x is string => typeof x === 'string')
        : undefined;
      const reuploaded = await this.reuploadExpiredAttachments(
        opts.botId,
        currentAttachments,
        missingMediaIds,
        opts.upload,
      );
      opts.onAttachmentsUpdated?.(reuploaded.mediaIds, reuploaded.attachments);
      return await opts.send(reuploaded.mediaIds);
    }
  }
}

export type MessageContextMenuActionId = 'retry' | 'quote' | 'reply' | 'forward' | 'select' | 'copy' | 'delete_failed' | 'view_subsession';

export function isForwardableChatMessage(
  msg: Pick<ChatMessage, 'role' | 'sendStatus' | 'text' | 'media'> & Partial<Pick<ChatMessage, 'id' | 'forwardedFrom'>>,
): boolean {
  if (msg.sendStatus === 'sending' || msg.sendStatus === 'failed' || msg.sendStatus === 'accepted_queued') return false;
  if (typeof msg.id === 'string' && msg.id.startsWith('local_')) return false;
  if (msg.role !== 'user' && msg.role !== 'assistant') return false;
  if (msg.forwardedFrom && (msg.forwardedFrom.merged || (msg.forwardedFrom.items && msg.forwardedFrom.items.length > 0))) {
    return false;
  }
  return Boolean((msg.text || '').trim() || (msg.media && msg.media.length > 0));
}

export function getMessageContextMenuActions(
  msg: Pick<ChatMessage, 'sendStatus' | 'text'> & Partial<Pick<ChatMessage, 'id' | 'role' | 'media' | 'forwardedFrom'>>,
  selectedText = '',
  opts?: { canForward?: boolean; canSelect?: boolean; canViewSubsession?: boolean },
): MessageContextMenuActionId[] {
  const hasCopy = Boolean((selectedText || msg.text || '').trim());
  if (msg.sendStatus === 'failed') {
    const actions: MessageContextMenuActionId[] = ['retry'];
    if (hasCopy) actions.push('copy');
    actions.push('delete_failed');
    return actions;
  }
  if (msg.sendStatus === 'sending' || msg.sendStatus === 'accepted_queued') {
    return hasCopy ? ['copy'] : [];
  }
  const actions: MessageContextMenuActionId[] = [];
  if (selectedText) actions.push('quote');
  actions.push('reply');
  const forwardable = isForwardableChatMessage({
    id: msg.id,
    role: msg.role ?? 'assistant',
    sendStatus: msg.sendStatus,
    text: msg.text,
    media: msg.media,
    forwardedFrom: msg.forwardedFrom,
  });
  if (opts?.canForward && forwardable) {
    actions.push('forward');
  }
  if (opts?.canSelect && forwardable) {
    actions.push('select');
  }
  if (hasCopy) actions.push('copy');
  if (opts?.canViewSubsession && msg.role === 'assistant') {
    actions.push('view_subsession');
  }
  return actions;
}

export interface UserSendStatusView {
  kind: 'sending' | 'failed' | 'queued' | 'sent';
  showRetryButton: boolean;
  showHoverReply: boolean;
  statusLabelKey: 'msgSending' | 'msgSendFailedTapRetry' | 'queueItemQueued' | 'msgStatusQueuedFront' | null;
}

export function resolveUserSendStatusView(msg: Pick<ChatMessage, 'sendStatus' | 'appliedMode'>): UserSendStatusView {
  if (msg.sendStatus === 'sending') {
    return {
      kind: 'sending',
      showRetryButton: false,
      showHoverReply: false,
      statusLabelKey: 'msgSending',
    };
  }
  if (msg.sendStatus === 'failed') {
    return {
      kind: 'failed',
      showRetryButton: true,
      showHoverReply: false,
      statusLabelKey: 'msgSendFailedTapRetry',
    };
  }
  if (msg.sendStatus === 'accepted_queued') {
    return {
      kind: 'queued',
      showRetryButton: false,
      showHoverReply: false,
      statusLabelKey: msg.appliedMode === 'queued_front' ? 'msgStatusQueuedFront' : 'queueItemQueued',
    };
  }
  return {
    kind: 'sent',
    showRetryButton: false,
    showHoverReply: true,
    statusLabelKey: null,
  };
}

export const chatOutboxStore = new ChatOutboxStore();
defaultPreviewResolver = (blobKey: string) => chatOutboxStore.getPreviewUrl(blobKey);
