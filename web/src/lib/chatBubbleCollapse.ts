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
  if (Array.from(text).length > BUBBLE_COLLAPSE_CHAR_THRESHOLD) return true;
  const newlines = text.match(/\n/g);
  return (newlines?.length ?? 0) >= BUBBLE_COLLAPSE_NEWLINE_THRESHOLD;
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
