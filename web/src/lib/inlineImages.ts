import type { MessageMedia } from '../types'; const INLINE_IMAGE_TOKEN_RE = /\[(?:Image|\u56fe\u7247)\s*#(\d+)\]/gi; export type UserTextSegment = | { kind: 'text'; value: string; } | { kind: 'image'; index: number; media: MessageMedia; }; export function insertImageTokens(draft: string, cursorPos: number, startIndex: number, count: number): { nextDraft: string; nextCursor: number; } { if (count <= 0) return { nextDraft: draft, nextCursor: cursorPos }; const pos = Math.max(0, Math.min(cursorPos, draft.length)); const before = draft.slice(0, pos); const after = draft.slice(pos); const tokens: string[] = []; for (let i = 0; i < count; i++) { tokens.push(`[Image #${startIndex + i}]`); } const tokenBlock = tokens.join(' '); const needLeadSpace = before.length > 0 && !/\s$/.test(before); const needTrailSpace = after.length === 0 || !/^[\s,.;:!?\u3002\uff0c\uff1b\uff1a\uff01\uff1f)]/.test(after); const insert = `${needLeadSpace ? ' ' : ''}${tokenBlock}${needTrailSpace ? ' ' : ''}`; return { nextDraft: before + insert + after, nextCursor: before.length + insert.length }; }
function isBlankString(s: string): boolean {
  const len = s.length;
  if (len === 0) return true;
  const c0 = s.charCodeAt(0);
  if (c0 > 32 && c0 < 127) return false;
  const cLast = s.charCodeAt(len - 1);
  if (cLast > 32 && cLast < 127) return false;
  return !s.trim();
}
export function removeImageTokenFromDraft(draft: string, removedIndex: number): string {
  if (!draft || removedIndex <= 0) return draft;
  if (draft.indexOf('[') === -1) return draft;
  let out = draft.replace(INLINE_IMAGE_TOKEN_RE, (full, numStr) => { const num = Number.parseInt(numStr, 10); if (num === removedIndex) return ''; if (num > removedIndex) return `[Image #${num - 1}]`; return full; }); out = out.replace(/[ \t]{2,}/g, ' ').replace(/^[ \t]+$/gm, ''); if (out.trim() === '') return ''; return out;
}
export function splitUserTextWithImageRefs(
  text: string, images: MessageMedia[]
): UserTextSegment[] {
  if (isBlankString(text)) return [];
  const imgLen = images.length;
  if (imgLen === 0) return [{ kind: 'text', value: text }];
  if (text.indexOf('[') === -1) {
    const segments: UserTextSegment[] = [{ kind: 'text', value: text }];
    const lastCode = text.charCodeAt(text.length - 1);
    const endsWithSpace = lastCode === 32 || lastCode === 9 || lastCode === 10 || lastCode === 13 || /\s$/.test(text);
    if (!endsWithSpace) segments.push({ kind: 'text', value: ' ' });
    for (let i = 0; i < imgLen; i += 1) {
      if (i > 0) segments.push({ kind: 'text', value: ' ' });
      segments.push({ kind: 'image', index: i + 1, media: images[i] });
    }
    return segments;
  }
  const segments: UserTextSegment[] = []; const referenced = new Set<number>(); let lastEnd = 0; INLINE_IMAGE_TOKEN_RE.lastIndex = 0; let match: RegExpExecArray | null; while ((match = INLINE_IMAGE_TOKEN_RE.exec(text)) !== null) { const idx = Number.parseInt(match[1], 10); if (idx < 1 || idx > imgLen) continue; if (match.index > lastEnd) { segments.push({ kind: 'text', value: text.slice(lastEnd, match.index) }); } segments.push({ kind: 'image', index: idx, media: images[idx - 1] }); referenced.add(idx); lastEnd = match.index + match[0].length; } if (lastEnd < text.length) { segments.push({ kind: 'text', value: text.slice(lastEnd) }); }
  if (referenced.size < imgLen) {
    let added = 0;
    for (let i = 0; i < imgLen; i += 1) {
      if (referenced.has(i + 1)) continue;
      if (added === 0) {
        const lastSeg = segments.length > 0 ? segments[segments.length - 1] : undefined;
        const endsWithSpace = Boolean(lastSeg && lastSeg.kind === 'text' && /\s$/.test(lastSeg.value));
        if (segments.length > 0 && !endsWithSpace) {
          segments.push({ kind: 'text', value: ' ' });
        }
      } else {
        segments.push({ kind: 'text', value: ' ' });
      }
      segments.push({ kind: 'image', index: i + 1, media: images[i] });
      added += 1;
    }
  }
  return segments;
}
