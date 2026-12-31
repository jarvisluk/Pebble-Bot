import { BUBBLE_COLLAPSE_CHAR_THRESHOLD } from './chatBubbleCollapse.ts';

export const DEFAULT_VIRTUAL_GAP_PX = 6;
export const DEFAULT_VIRTUAL_OVERSCAN_PX = 640;
export const DEFAULT_VIRTUAL_OVERSCAN_ITEMS = 6;
export const MAIN_MIN_VIRTUALIZE_COUNT = 44;
export const SIDEBAR_MIN_VIRTUALIZE_COUNT = 32;

export interface VirtualHeightItemHint {
  kind: 'msg' | 'collab';
  role?: string;
  textLength?: number;
  mediaCount?: number;
  isReplyOpen?: boolean;
  showStamp?: boolean;
  isBubbleExpanded?: boolean;
}

export function estimateVirtualItemHeightRaw(
  isCollab: boolean,
  role: string | undefined,
  textLength: number,
  mediaCount: number,
  isReplyOpen: boolean,
  showStamp: boolean,
  isBubbleExpanded: boolean = false
): number {
  const stampExtra = showStamp ? 34 : 0;
  if (isCollab) {
    return 40 + stampExtra;
  }
  if (role === 'context_rotation') {
    return 40 + stampExtra;
  }
  if (role === 'agent_reply') {
    if (!isReplyOpen) return 38 + stampExtra;
    const lines = Math.max(2, Math.ceil((textLength || 0) / 56));
    return Math.min(480, 72 + lines * 22 + (mediaCount || 0) * 160) + stampExtra;
  }
  if (role === 'stage' || role === 'card') {
    return 96 + stampExtra;
  }
  const textLen = textLength || 0;
  const mCount = mediaCount || 0;
  const estLines = Math.max(1, Math.ceil(textLen / 52));
  const maxTextH =
    role === 'assistant' || role === 'user'
      ? isBubbleExpanded
        ? 1200
        : textLen > BUBBLE_COLLAPSE_CHAR_THRESHOLD
          ? 276
          : 440
      : 440;
  const textH = Math.min(maxTextH, 44 + estLines * 22);
  const mediaH = mCount > 0 ? Math.min(360, mCount * 150) : 0;
  return textH + mediaH + stampExtra;
}

export function estimateVirtualItemHeight(hint: VirtualHeightItemHint): number {
  return estimateVirtualItemHeightRaw(
    hint.kind === 'collab',
    hint.role,
    hint.textLength || 0,
    hint.mediaCount || 0,
    Boolean(hint.isReplyOpen),
    Boolean(hint.showStamp),
    Boolean(hint.isBubbleExpanded)
  );
}

export function buildPrefixOffsets(heights: readonly number[], gap: number = DEFAULT_VIRTUAL_GAP_PX): Float64Array {
  const n = heights.length;
  const offsets = new Float64Array(n + 1);
  let acc = 0;
  for (let i = 0; i < n; i += 1) {
    offsets[i] = acc;
    const h = heights[i] > 0 ? heights[i] : 0;
    acc += h;
    if (i < n - 1) {
      acc += gap;
    }
  }
  offsets[n] = acc;
  return offsets;
}

export function updatePrefixOffsetsFrom(
  prevOffsets: Float64Array | null,
  heights: readonly number[],
  startIndex: number,
  gap: number = DEFAULT_VIRTUAL_GAP_PX
): Float64Array {
  const n = heights.length;
  if (!prevOffsets || prevOffsets.length !== n + 1 || startIndex <= 0) {
    return buildPrefixOffsets(heights, gap);
  }
  if (startIndex >= n) {
    return prevOffsets;
  }
  const offsets = prevOffsets.slice();
  let acc = offsets[startIndex];
  for (let i = startIndex; i < n; i += 1) {
    offsets[i] = acc;
    const h = heights[i] > 0 ? heights[i] : 0;
    acc += h;
    if (i < n - 1) {
      acc += gap;
    }
  }
  offsets[n] = acc;
  return offsets;
}

export function findIndexAtOffset(offsets: Float64Array, y: number): number {
  const n = offsets.length - 1;
  if (n <= 0) return 0;
  if (y <= 0) return 0;
  const total = offsets[n];
  if (y >= total) return n - 1;
  let lo = 0;
  let hi = n - 1;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (offsets[mid + 1] <= y) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return lo;
}

export interface ComputeVirtualWindowOpts {
  heights: readonly number[];
  offsets?: Float64Array;
  gap?: number;
  scrollTop: number;
  viewportHeight: number;
  overscanPx?: number;
  overscanItems?: number;
  minVirtualizeCount?: number;
  forceAll?: boolean;
  anchorBottom?: boolean;
  pinnedIndex?: number | null;
}

export interface VirtualWindowResult {
  startIndex: number;
  endIndex: number;
  topSpacerPx: number;
  bottomSpacerPx: number;
  totalHeight: number;
  offsets: Float64Array;
  virtualized: boolean;
}

export function computeVirtualWindow(opts: ComputeVirtualWindowOpts): VirtualWindowResult {
  const {
    heights,
    offsets: precomputedOffsets,
    gap = DEFAULT_VIRTUAL_GAP_PX,
    scrollTop,
    viewportHeight,
    overscanPx = DEFAULT_VIRTUAL_OVERSCAN_PX,
    overscanItems = DEFAULT_VIRTUAL_OVERSCAN_ITEMS,
    minVirtualizeCount = MAIN_MIN_VIRTUALIZE_COUNT,
    forceAll = false,
    anchorBottom = false,
    pinnedIndex = null,
  } = opts;

  const n = heights.length;
  const offsets =
    precomputedOffsets && precomputedOffsets.length === n + 1
      ? precomputedOffsets
      : buildPrefixOffsets(heights, gap);
  const totalHeight = offsets[n];

  if (n === 0 || forceAll || n <= minVirtualizeCount) {
    return {
      startIndex: 0,
      endIndex: n,
      topSpacerPx: 0,
      bottomSpacerPx: 0,
      totalHeight,
      offsets,
      virtualized: false,
    };
  }

  const safeViewport = viewportHeight > 0 ? viewportHeight : 720;
  const clampedScrollTop = anchorBottom
    ? Math.max(0, totalHeight - safeViewport)
    : Math.max(0, Math.min(scrollTop, Math.max(0, totalHeight - safeViewport)));

  const minY = Math.max(0, clampedScrollTop - overscanPx);
  const maxY = Math.min(totalHeight, clampedScrollTop + safeViewport + overscanPx);

  let startIndex = Math.max(0, findIndexAtOffset(offsets, minY) - overscanItems);
  let endIndex = Math.min(n, findIndexAtOffset(offsets, maxY) + 1 + overscanItems);

  if (pinnedIndex !== null && pinnedIndex !== undefined && pinnedIndex >= 0 && pinnedIndex < n) {
    if (pinnedIndex < startIndex || pinnedIndex >= endIndex) {
      const halfSpan = Math.max(overscanItems + 8, Math.ceil((endIndex - startIndex) / 2));
      startIndex = Math.max(0, pinnedIndex - halfSpan);
      endIndex = Math.min(n, pinnedIndex + halfSpan + 1);
    }
  }

  const topSpacerPx = startIndex > 0 ? Math.max(0, Math.round(offsets[startIndex] - gap)) : 0;
  const bottomSpacerPx = endIndex < n ? Math.max(0, Math.round(totalHeight - offsets[endIndex])) : 0;

  return {
    startIndex,
    endIndex,
    topSpacerPx,
    bottomSpacerPx,
    totalHeight,
    offsets,
    virtualized: true,
  };
}

export interface ScrollAnchorAdjustmentInput {
  itemIndex: number;
  firstVisibleIndex: number;
  prevHeight: number;
  nextHeight: number;
  stickToBottom: boolean;
}

export function computeHeightChangeScrollDelta(input: ScrollAnchorAdjustmentInput): number {
  if (input.stickToBottom) return 0;
  if (input.itemIndex >= input.firstVisibleIndex) return 0;
  const delta = input.nextHeight - input.prevHeight;
  return Math.abs(delta) >= 0.5 ? delta : 0;
}

export function computeJumpScrollTop(
  offsets: Float64Array,
  heights: readonly number[],
  targetIndex: number,
  viewportHeight: number
): number {
  const n = heights.length;
  if (n === 0 || targetIndex < 0 || targetIndex >= n) return 0;
  const itemTop = offsets[targetIndex];
  const itemH = heights[targetIndex] || 0;
  const vp = viewportHeight > 0 ? viewportHeight : 720;
  return Math.max(0, Math.round(itemTop - (vp - itemH) / 2));
}
