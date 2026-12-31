import type { ChatMessage, ForwardedMessageItem, MessageForwardedFrom, MessageMedia, PendingForward, PendingForwardItem } from '../types';

export const MAX_MULTI_SELECT_MESSAGES = 50;

export interface ResolvedMergedForwardItem {
  item: ForwardedMessageItem;
  media: MessageMedia[];
}

export interface ForwardedMessageParts {
  isStructured: boolean;
  isMerged: boolean;
  mergedItems: ResolvedMergedForwardItem[];
  forwardedText: string;
  forwardedMedia: MessageMedia[];
  commentText: string;
  commentMedia: MessageMedia[];
}

const EMPTY_MEDIA: MessageMedia[] = [];
const EMPTY_MERGED_ITEMS: ResolvedMergedForwardItem[] = [];

export function isMergedForwardedFrom(fwd?: MessageForwardedFrom | null): boolean {
  return Boolean(fwd && (fwd.merged || (fwd.items && fwd.items.length > 0)));
}

export function isMergedPendingForward(fwd?: PendingForward | null): boolean {
  return Boolean(fwd && (fwd.merged || (fwd.items && fwd.items.length > 0)));
}

export function resolveMergedItemSpeaker(
  item: Pick<ForwardedMessageItem, 'role' | 'senderName'>,
  botName: string,
  youLabel: string,
): string {
  if ((item.role || '').toLowerCase() === 'user') return youLabel;
  const explicit = (item.senderName || '').trim();
  if (explicit && explicit.toLowerCase() !== 'user') return explicit;
  return botName || 'Bot';
}

export function buildForwardPreviewSnippet(text: string, maxLen = 220): string {
  const raw = text || '';
  const len = raw.length;
  if (len === 0) return '';
  let out = '';
  let pos = 0;
  let truncated = false;
  while (pos < len) {
    // Find end of current line (\n or \r\n)
    let lineEnd = raw.indexOf('\n', pos);
    let nextPos: number;
    if (lineEnd === -1) {
      lineEnd = len;
      nextPos = len;
    } else {
      nextPos = lineEnd + 1;
      if (lineEnd > pos && raw.charCodeAt(lineEnd - 1) === 13) {
        lineEnd -= 1;
      }
    }
    // Trim leading whitespace on this line
    let s = pos;
    while (s < lineEnd) {
      const code = raw.charCodeAt(s);
      if (code === 32 || code === 9 || (code >= 11 && code <= 13) || (code >= 160 && /\s/.test(raw[s]))) {
        s += 1;
      } else {
        break;
      }
    }
    // Trim trailing whitespace on this line
    let e = lineEnd;
    while (e > s) {
      const code = raw.charCodeAt(e - 1);
      if (code === 32 || code === 9 || (code >= 11 && code <= 13) || (code >= 160 && /\s/.test(raw[e - 1]))) {
        e -= 1;
      } else {
        break;
      }
    }
    if (e > s) {
      if (out.length > 0) {
        if (out.length >= maxLen) {
          truncated = true;
          break;
        }
        out += ' ';
      }
      const need = maxLen - out.length;
      const segLen = e - s;
      if (segLen > need) {
        out += raw.slice(s, s + need);
        truncated = true;
        break;
      }
      out += raw.slice(s, e);
    }
    pos = nextPos;
  }
  return truncated ? `${out}…` : out;
}

export function buildPendingForward(
  sourceBotId: string,
  sourceBotName: string,
  msg: Pick<ChatMessage, 'id' | 'role' | 'text' | 'media' | 'createdAt'>,
): PendingForward {
  const normalizedBotName = (sourceBotName || sourceBotId).trim();
  const role = (msg.role || 'assistant').trim();
  return {
    sourceBotId: sourceBotId.trim(),
    sourceBotName: normalizedBotName,
    messageId: msg.id,
    role,
    senderName: role.toLowerCase() === 'user' ? 'user' : normalizedBotName,
    createdAt: msg.createdAt,
    text: (msg.text || '').trim(),
    media: msg.media && msg.media.length > 0 ? msg.media.map((m) => ({ ...m })) : undefined,
  };
}

export function buildMergedPendingForward(
  sourceBotId: string,
  sourceBotName: string,
  messages: Array<Pick<ChatMessage, 'id' | 'role' | 'text' | 'media' | 'createdAt'>>,
  youLabel = 'User',
  attachmentFallback = '[Attachment]',
): PendingForward {
  const normalizedBotId = sourceBotId.trim();
  const normalizedBotName = (sourceBotName || normalizedBotId).trim();
  const items: PendingForwardItem[] = [];
  const allMedia: MessageMedia[] = [];
  const messageIds: string[] = [];
  const previewLines: string[] = [];

  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    const role = (m.role || 'assistant').trim();
    const senderName = role.toLowerCase() === 'user' ? 'user' : normalizedBotName;
    const text = (m.text || '').trim();
    const clonedMedia = m.media && m.media.length > 0 ? m.media.map((item) => ({ ...item })) : undefined;
    if (clonedMedia) {
      for (let j = 0; j < clonedMedia.length; j += 1) {
        allMedia.push(clonedMedia[j]);
      }
    }
    messageIds.push(m.id);
    items.push({
      messageId: m.id,
      role,
      senderName,
      createdAt: m.createdAt,
      text,
      media: clonedMedia,
    });
    if (previewLines.length < 3) {
      const speaker = role.toLowerCase() === 'user' ? youLabel : normalizedBotName;
      const snippet = buildForwardPreviewSnippet(text, 80) || (clonedMedia && clonedMedia.length > 0 ? attachmentFallback : '');
      if (snippet) previewLines.push(`${speaker}: ${snippet}`);
    }
  }

  const first = items[0];
  return {
    sourceBotId: normalizedBotId,
    sourceBotName: normalizedBotName,
    messageId: first?.messageId || '',
    messageIds,
    role: 'merged',
    senderName: normalizedBotName,
    createdAt: first?.createdAt,
    text: previewLines.join('\n'),
    media: allMedia.length > 0 ? allMedia : undefined,
    merged: true,
    items,
  };
}

export function formatSelectedMessagesForCopy(
  messages: Array<Pick<ChatMessage, 'role' | 'text' | 'media'>>,
  botName: string,
  youLabel: string,
  attachmentFallback = '[Attachment]',
): string {
  const resolvedBot = (botName || 'Bot').trim();
  const blocks: string[] = [];
  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    const speaker = (m.role || '').toLowerCase() === 'user' ? youLabel : resolvedBot;
    const text = (m.text || '').trim();
    const media = m.media && m.media.length > 0 ? m.media : EMPTY_MEDIA;
    let body = text;
    if (!body && media.length > 0) {
      const names = media.map((item) => (item.name || '').trim()).filter(Boolean);
      body = names.length > 0 ? `[${names.join(', ')}]` : attachmentFallback;
    }
    if (!body) continue;
    blocks.push(body.includes('\n') ? `${speaker}:\n${body}` : `${speaker}: ${body}`);
  }
  return blocks.join('\n\n');
}

export function toggleMultiSelectRange(
  selectableIds: readonly string[],
  selectedSet: ReadonlySet<string>,
  clickedId: string,
  anchorId: string | null,
  shiftKey: boolean,
  maxCount = MAX_MULTI_SELECT_MESSAGES,
): { next: Set<string>; anchorId: string; hitLimit: boolean } {
  const next = new Set(selectedSet);
  let hitLimit = false;
  if (shiftKey && anchorId && anchorId !== clickedId) {
    const aIdx = selectableIds.indexOf(anchorId);
    const bIdx = selectableIds.indexOf(clickedId);
    if (aIdx >= 0 && bIdx >= 0) {
      const lo = Math.min(aIdx, bIdx);
      const hi = Math.max(aIdx, bIdx);
      for (let i = lo; i <= hi; i += 1) {
        const id = selectableIds[i];
        if (!next.has(id)) {
          if (next.size >= maxCount) {
            hitLimit = true;
            break;
          }
          next.add(id);
        }
      }
      return { next, anchorId: clickedId, hitLimit };
    }
  }
  if (next.has(clickedId)) {
    next.delete(clickedId);
  } else if (next.size >= maxCount) {
    hitLimit = true;
  } else {
    next.add(clickedId);
  }
  return { next, anchorId: clickedId, hitLimit };
}

export function resolveForwardedMessageParts(
  msg: Pick<ChatMessage, 'text' | 'media' | 'forwardedFrom'>,
): ForwardedMessageParts {
  const fwd = msg.forwardedFrom;
  if (!fwd || (!fwd.hasPayload && !isMergedForwardedFrom(fwd))) {
    return {
      isStructured: false,
      isMerged: false,
      mergedItems: EMPTY_MERGED_ITEMS,
      forwardedText: '',
      forwardedMedia: EMPTY_MEDIA,
      commentText: '',
      commentMedia: EMPTY_MEDIA,
    };
  }
  const forwardedText = (fwd.text || '').trim();
  const commentText = (fwd.comment || '').trim();
  const allMedia = msg.media || EMPTY_MEDIA;
  const allMediaLen = allMedia.length;
  const merged = isMergedForwardedFrom(fwd) && Boolean(fwd.items && fwd.items.length > 0);

  const mediaById = allMediaLen > 0 ? new Map<string, MessageMedia>() : null;
  if (mediaById) {
    for (let i = 0; i < allMediaLen; i += 1) {
      const item = allMedia[i];
      if (item.id) mediaById.set(item.id, item);
    }
  }

  const fwdIdSet = new Set<string>();
  const rawMediaIds = fwd.mediaIds;
  if (rawMediaIds) {
    for (let i = 0; i < rawMediaIds.length; i += 1) {
      const id = rawMediaIds[i].trim();
      if (id) fwdIdSet.add(id);
    }
  }

  let mergedItems: ResolvedMergedForwardItem[] = EMPTY_MERGED_ITEMS;
  if (merged && fwd.items) {
    mergedItems = fwd.items.map((item) => {
      const itemMedia: MessageMedia[] = [];
      if (item.mediaIds && item.mediaIds.length > 0) {
        for (let j = 0; j < item.mediaIds.length; j += 1) {
          const mid = item.mediaIds[j].trim();
          if (!mid) continue;
          fwdIdSet.add(mid);
          const found = mediaById?.get(mid);
          if (found) itemMedia.push(found);
        }
      }
      return { item, media: itemMedia.length > 0 ? itemMedia : EMPTY_MEDIA };
    });
  }

  if (allMediaLen === 0) {
    return {
      isStructured: true,
      isMerged: merged,
      mergedItems,
      forwardedText,
      forwardedMedia: EMPTY_MEDIA,
      commentText,
      commentMedia: EMPTY_MEDIA,
    };
  }
  if (fwdIdSet.size === 0) {
    return {
      isStructured: true,
      isMerged: merged,
      mergedItems,
      forwardedText,
      forwardedMedia: EMPTY_MEDIA,
      commentText,
      commentMedia: allMedia,
    };
  }
  const forwardedMedia: MessageMedia[] = [];
  const commentMedia: MessageMedia[] = [];
  for (let i = 0; i < allMediaLen; i += 1) {
    const item = allMedia[i];
    if (fwdIdSet.has(item.id)) {
      forwardedMedia.push(item);
    } else {
      commentMedia.push(item);
    }
  }
  return {
    isStructured: true,
    isMerged: merged,
    mergedItems,
    forwardedText,
    forwardedMedia,
    commentText,
    commentMedia,
  };
}
