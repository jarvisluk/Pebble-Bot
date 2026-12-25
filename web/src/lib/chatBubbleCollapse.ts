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
