import type { ChatMessage, MessageMedia, PendingForward } from '../types';

export interface ForwardedMessageParts {
  isStructured: boolean;
  forwardedText: string;
  forwardedMedia: MessageMedia[];
  commentText: string;
  commentMedia: MessageMedia[];
}

export function buildForwardPreviewSnippet(text: string, maxLen = 220): string {
  const singleLine = (text || '')
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean)
    .join(' ');
  return singleLine.length > maxLen ? `${singleLine.slice(0, maxLen)}…` : singleLine;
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
  const fwdIdSet = new Set((fwd.mediaIds || []).map((id) => id.trim()).filter(Boolean));
  const forwardedMedia: MessageMedia[] = [];
  const commentMedia: MessageMedia[] = [];
  const allMedia = msg.media || [];
  for (let i = 0; i < allMedia.length; i += 1) {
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
