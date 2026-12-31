export const BUBBLE_COLLAPSE_CHAR_THRESHOLD = 450;
export const BUBBLE_COLLAPSE_NEWLINE_THRESHOLD = 12;
export const BUBBLE_COLLAPSE_MAX_HEIGHT_PX = 240;

export const BUBBLE_BODY_INTERACTIVE_SELECTOR =
  'a, button, input, textarea, select, summary, details, [role="button"], pre button, img';

export interface BubbleBodyClickTarget {
  closest?: (selector: string) => unknown;
  parentElement?: BubbleBodyClickTarget | null;
}

export interface BubbleBodyClickContext {
  target: BubbleBodyClickTarget | null;
  defaultPrevented?: boolean;
  selectionText?: string;
  hasModifierKey?: boolean;
}

export interface SelectionRangeLike<N = unknown> {
  intersectsNode?: (node: N) => boolean;
  startContainer?: unknown;
  endContainer?: unknown;
  commonAncestorContainer?: { contains?: (node: N) => boolean } | unknown;
}

export interface SelectionLike<N = unknown> {
  isCollapsed?: boolean;
  rangeCount?: number;
  anchorNode?: unknown;
  focusNode?: unknown;
  toString: () => string;
  getRangeAt?: (index: number) => SelectionRangeLike<N>;
}

export interface ContainerNodeLike<N = unknown> {
  contains?: (node: N) => boolean;
}

export function getSelectionTextInContainer<N extends ContainerNodeLike<never>>(
  selection: SelectionLike<N> | null | undefined,
  container: N | null | undefined,
): string {
  if (!selection || selection.isCollapsed) return '';
  const text = selection.toString();
  if (!text || !text.trim()) return '';
  if (!container) return text;
  const containsFn = typeof container.contains === 'function' ? (container.contains as (node: unknown) => boolean) : null;
  const rangeCount = typeof selection.rangeCount === 'number' ? selection.rangeCount : 0;
  if (rangeCount > 0 && typeof selection.getRangeAt === 'function') {
    for (let i = 0; i < rangeCount; i += 1) {
      try {
        const range = selection.getRangeAt(i);
        if (!range) continue;
        if (typeof range.intersectsNode === 'function') {
          if (range.intersectsNode(container)) return text;
          continue;
        }
        if (
          containsFn &&
          ((range.startContainer && containsFn.call(container, range.startContainer)) ||
            (range.endContainer && containsFn.call(container, range.endContainer)) ||
            (range.commonAncestorContainer && containsFn.call(container, range.commonAncestorContainer)))
        ) {
          return text;
        }
        const common = range.commonAncestorContainer as { contains?: (node: unknown) => boolean } | undefined;
        if (common && typeof common.contains === 'function' && common.contains(container)) {
          return text;
        }
      } catch {
        // Detached or cross-document range cannot intersect current container.
      }
    }
    return '';
  }
  if (containsFn) {
    if (
      (selection.anchorNode && containsFn.call(container, selection.anchorNode)) ||
      (selection.focusNode && containsFn.call(container, selection.focusNode))
    ) {
      return text;
    }
    return '';
  }
  return text;
}

export function shouldCollapseBubbleText(text: string): boolean {
  if (!text) return false;
  const len = text.length;
  // Each Unicode code point occupies 1 or 2 UTF-16 code units.
  if (len > BUBBLE_COLLAPSE_CHAR_THRESHOLD * 2) return true;
  if (len > BUBBLE_COLLAPSE_CHAR_THRESHOLD) {
    let cp = 0;
    for (let i = 0; i < len; i += 1) {
      const code = text.charCodeAt(i);
      if (code >= 0xd800 && code <= 0xdbff && i + 1 < len) {
        const next = text.charCodeAt(i + 1);
        if (next >= 0xdc00 && next <= 0xdfff) i += 1;
      }
      cp += 1;
      if (cp > BUBBLE_COLLAPSE_CHAR_THRESHOLD) return true;
    }
  }
  let nl = 0;
  let pos = text.indexOf('\n');
  while (pos !== -1) {
    nl += 1;
    if (nl >= BUBBLE_COLLAPSE_NEWLINE_THRESHOLD) return true;
    pos = text.indexOf('\n', pos + 1);
  }
  return false;
}

export function shouldCollapseMessage(role: string, text: string, _isLive = false): boolean {
  if (role !== 'assistant' && role !== 'user') return false;
  return shouldCollapseBubbleText(text);
}

export function bubbleExpandKey(msg: { id: string; role?: string; clientMsgId?: string }): string {
  return msg.role === 'user' && msg.clientMsgId ? msg.clientMsgId : msg.id;
}

export function liveProseTurnKey(turnId?: string | null, botId?: string | null): string {
  const trimmed = typeof turnId === 'string' ? turnId.trim() : '';
  if (trimmed) return trimmed;
  const bid = typeof botId === 'string' ? botId.trim() : '';
  return bid ? `${bid}:live` : '';
}

export function liveProseExpandKey(turnKey: string, itemId: string): string {
  return turnKey && itemId ? `live:${turnKey}:${itemId}` : '';
}

export function shouldToggleBubbleOnBodyClick(ctx: BubbleBodyClickContext): boolean {
  if (ctx.defaultPrevented || ctx.hasModifierKey) return false;
  if ((ctx.selectionText ?? '').trim().length > 0) return false;
  const raw = ctx.target;
  const el = raw && typeof raw.closest === 'function' ? raw : raw?.parentElement ?? null;
  if (el && typeof el.closest === 'function' && el.closest(BUBBLE_BODY_INTERACTIVE_SELECTOR)) {
    return false;
  }
  return true;
}
