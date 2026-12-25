export const SIDEBAR_MIN_WIDTH = 260;
export const SIDEBAR_DEFAULT_WIDTH = 300;
export const SIDEBAR_MAX_WIDTH = 480;
export const SIDEBAR_MAX_VIEWPORT_RATIO = 0.45;
export const SIDEBAR_KEYBOARD_STEP = 16;

export const STAGE_CHAT_MIN_WIDTH = 340;
export const STAGE_CHAT_DEFAULT_WIDTH = 380;
export const STAGE_CHAT_MAX_WIDTH = 480;
export const STAGE_DETAIL_MIN_WIDTH = 400;

export function maxSidebarWidthForViewport(viewportWidth?: number): number {
  if (typeof viewportWidth === 'number' && Number.isFinite(viewportWidth) && viewportWidth > 0) {
    return Math.max(SIDEBAR_MIN_WIDTH, Math.min(SIDEBAR_MAX_WIDTH, Math.floor(viewportWidth * SIDEBAR_MAX_VIEWPORT_RATIO)));
  }
  return SIDEBAR_MAX_WIDTH;
}

export function clampSidebarWidth(rawWidth: number, viewportWidth?: number): number {
  const maxW = maxSidebarWidthForViewport(viewportWidth);
  if (!Number.isFinite(rawWidth)) {
    return Math.min(maxW, Math.max(SIDEBAR_MIN_WIDTH, SIDEBAR_DEFAULT_WIDTH));
  }
  return Math.min(maxW, Math.max(SIDEBAR_MIN_WIDTH, Math.round(rawWidth)));
}

export function parseSavedSidebarWidth(raw: string | null | undefined, viewportWidth?: number): number | null {
  if (!raw) return null;
  const n = Number(raw);
  if (!Number.isFinite(n) || n <= 0) return null;
  return clampSidebarWidth(n, viewportWidth);
}

export function stepSidebarWidth(current: number | null, key: string, viewportWidth?: number): number | null {
  const maxW = maxSidebarWidthForViewport(viewportWidth);
  const cur = current ?? SIDEBAR_DEFAULT_WIDTH;
  if (key === 'ArrowLeft') return clampSidebarWidth(cur - SIDEBAR_KEYBOARD_STEP, viewportWidth);
  if (key === 'ArrowRight') return clampSidebarWidth(cur + SIDEBAR_KEYBOARD_STEP, viewportWidth);
  if (key === 'Home') return SIDEBAR_MIN_WIDTH;
  if (key === 'End') return maxW;
  return null;
}

export function resolveStageChatWidth(viewportWidth: number): number {
  if (!Number.isFinite(viewportWidth) || viewportWidth <= 0) {
    return STAGE_CHAT_DEFAULT_WIDTH;
  }
  const preferred = Math.round(viewportWidth * 0.42);
  return Math.min(STAGE_CHAT_DEFAULT_WIDTH, Math.max(STAGE_CHAT_MIN_WIDTH, preferred));
}
