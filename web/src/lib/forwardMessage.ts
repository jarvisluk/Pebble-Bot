import type { ChatMessage, MessageMedia, PendingForward } from '../types';

export interface ForwardedMessageParts {
  isStructured: boolean;
  forwardedText: string;
  forwardedMedia: MessageMedia[];
  commentText: string;
  commentMedia: MessageMedia[];
}

const EMPTY_MEDIA: MessageMedia[] = [];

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

export function resolveForwardedMessageParts(
  msg: Pick<ChatMessage, 'text' | 'media' | 'forwardedFrom'>,
): ForwardedMessageParts {
  const fwd = msg.forwardedFrom;
  if (!fwd || !fwd.hasPayload) {
    return {
      isStructured: false,
      forwardedText: '',
      forwardedMedia: [],
      commentText: '',
      commentMedia: [],
    };
  }
  const forwardedText = (fwd.text || '').trim();
  const commentText = (fwd.comment || '').trim();
  const allMedia = msg.media || EMPTY_MEDIA;
  const allMediaLen = allMedia.length;
  if (allMediaLen === 0) {
    return {
      isStructured: true,
      forwardedText,
      forwardedMedia: EMPTY_MEDIA,
      commentText,
      commentMedia: EMPTY_MEDIA,
    };
  }
  const rawMediaIds = fwd.mediaIds;
  if (!rawMediaIds || rawMediaIds.length === 0) {
    return {
      isStructured: true,
      forwardedText,
      forwardedMedia: EMPTY_MEDIA,
      commentText,
      commentMedia: allMedia,
    };
  }
  const fwdIdSet = new Set<string>();
  for (let i = 0; i < rawMediaIds.length; i += 1) {
    const id = rawMediaIds[i].trim();
    if (id) fwdIdSet.add(id);
  }
  if (fwdIdSet.size === 0) {
    return {
      isStructured: true,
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
    forwardedText,
    forwardedMedia,
    commentText,
    commentMedia,
  };
}
