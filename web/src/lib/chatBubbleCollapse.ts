export const BUBBLE_COLLAPSE_CHAR_THRESHOLD = 450;
export const BUBBLE_COLLAPSE_NEWLINE_THRESHOLD = 12;
export const BUBBLE_COLLAPSE_MAX_HEIGHT_PX = 240;

export function shouldCollapseBubbleText(text: string): boolean {
  if (!text) return false;
  if (Array.from(text).length > BUBBLE_COLLAPSE_CHAR_THRESHOLD) return true;
  const newlines = text.match(/\n/g);
  return (newlines?.length ?? 0) >= BUBBLE_COLLAPSE_NEWLINE_THRESHOLD;
}
