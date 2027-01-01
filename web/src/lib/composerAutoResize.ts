export const MAX_COMPOSER_HEIGHT_PX = 200;
export const MIN_COMPOSER_VIEWPORT_CAP_PX = 96;
export const COMPOSER_VIEWPORT_MAX_RATIO = 0.35;
export const MAX_LINE_SCAN_CAP = 12;

export interface ComposerTextareaMeta {
  len: number;
  lines: number;
  customHeight: boolean;
  atMaxHeight: boolean;
  maxHeightPx: number;
  widthPx: number;
}

export interface ComposerTextareaLike {
  style: {
    height: string;
    overflowY: string;
  };
  readonly scrollHeight: number;
  readonly clientHeight: number;
  readonly clientWidth: number;
  scrollTop: number;
  readonly selectionStart?: number | null;
  readonly selectionEnd?: number | null;
}

export function createInitialComposerMeta(customHeight = false): ComposerTextareaMeta {
  return {
    len: 0,
    lines: 1,
    customHeight,
    atMaxHeight: false,
    maxHeightPx: MAX_COMPOSER_HEIGHT_PX,
    widthPx: 0,
  };
}

export function resolveComposerMaxHeightPx(viewportHeight?: number): number {
  if (typeof viewportHeight !== 'number' || !Number.isFinite(viewportHeight) || viewportHeight <= 0) {
    return MAX_COMPOSER_HEIGHT_PX;
  }
  return Math.min(
    MAX_COMPOSER_HEIGHT_PX,
    Math.max(MIN_COMPOSER_VIEWPORT_CAP_PX, Math.floor(viewportHeight * COMPOSER_VIEWPORT_MAX_RATIO)),
  );
}

export function countDraftLinesCapped(draft: string, cap = MAX_LINE_SCAN_CAP): number {
  let lines = 1;
  for (let i = 0; i < draft.length; i += 1) {
    if (draft.charCodeAt(i) === 10) {
      lines += 1;
      if (lines >= cap) break;
    }
  }
  return lines;
}

export function isTextareaCaretAtEnd(
  ta: Pick<ComposerTextareaLike, 'selectionStart' | 'selectionEnd'>,
  draftLength: number,
): boolean {
  const start = ta.selectionStart;
  const end = ta.selectionEnd;
  if (typeof start !== 'number' || typeof end !== 'number') return false;
  return start === end && end >= draftLength;
}

export function scrollTextareaToBottom(
  ta: Pick<ComposerTextareaLike, 'scrollHeight' | 'clientHeight' | 'scrollTop'>,
): void {
  if (ta.scrollHeight > ta.clientHeight) {
    ta.scrollTop = ta.scrollHeight;
  }
}

export interface SyncComposerTextareaOptions {
  viewportHeight?: number;
  forceRemeasure?: boolean;
  scrollToBottom?: boolean;
}

export interface SyncComposerTextareaResult {
  meta: ComposerTextareaMeta;
  heightChanged: boolean;
  overflowing: boolean;
}

export function syncComposerTextareaLayout(
  ta: ComposerTextareaLike,
  draft: string,
  prev: ComposerTextareaMeta,
  opts: SyncComposerTextareaOptions = {},
): SyncComposerTextareaResult {
  const maxHeightPx = resolveComposerMaxHeightPx(opts.viewportHeight);
  const widthPx = Math.round(ta.clientWidth || 0);

  if (!draft) {
    const hadInlineHeight = prev.customHeight || ta.style.height !== '';
    if (hadInlineHeight) {
      ta.style.height = '';
    }
    if (ta.style.overflowY !== '') {
      ta.style.overflowY = '';
    }
    return {
      meta: {
        len: 0,
        lines: 1,
        customHeight: false,
        atMaxHeight: false,
        maxHeightPx,
        widthPx,
      },
      heightChanged: hadInlineHeight,
      overflowing: false,
    };
  }

  // Skip measuring when hidden/detached (display: none -> clientWidth === 0) so we never lock
  // height to 0px; widthPx=0 forces re-measurement once visible again.
  if (widthPx <= 0) {
    return {
      meta: {
        ...prev,
        len: draft.length,
        maxHeightPx,
        widthPx: 0,
      },
      heightChanged: false,
      overflowing: prev.atMaxHeight,
    };
  }

  const lines = countDraftLinesCapped(draft);
  const sameGeometry = !opts.forceRemeasure && prev.widthPx === widthPx && prev.maxHeightPx === maxHeightPx;

  if (sameGeometry && lines === 1 && draft.length < 32 && !prev.customHeight) {
    if (ta.style.overflowY === 'hidden') ta.style.overflowY = '';
    return {
      meta: {
        len: draft.length,
        lines: 1,
        customHeight: false,
        atMaxHeight: false,
        maxHeightPx,
        widthPx,
      },
      heightChanged: false,
      overflowing: false,
    };
  }

  if (sameGeometry && lines === 1 && !prev.customHeight && ta.scrollHeight <= ta.clientHeight) {
    return {
      meta: {
        len: draft.length,
        lines: 1,
        customHeight: false,
        atMaxHeight: false,
        maxHeightPx,
        widthPx,
      },
      heightChanged: false,
      overflowing: false,
    };
  }

  const maxHeightStyle = `${maxHeightPx}px`;
  if (
    sameGeometry &&
    prev.atMaxHeight &&
    (draft.length >= prev.len || lines >= MAX_LINE_SCAN_CAP || ta.scrollHeight > maxHeightPx)
  ) {
    const prevHeightStyle = ta.style.height;
    if (ta.style.height !== maxHeightStyle) {
      ta.style.height = maxHeightStyle;
    }
    if (ta.style.overflowY !== 'auto') {
      ta.style.overflowY = 'auto';
    }
    if (opts.scrollToBottom || isTextareaCaretAtEnd(ta, draft.length)) {
      scrollTextareaToBottom(ta);
    }
    return {
      meta: {
        len: draft.length,
        lines,
        customHeight: true,
        atMaxHeight: true,
        maxHeightPx,
        widthPx,
      },
      heightChanged: prevHeightStyle !== maxHeightStyle,
      overflowing: true,
    };
  }

  if (
    sameGeometry &&
    prev.customHeight &&
    !prev.atMaxHeight &&
    draft.length >= prev.len &&
    lines === prev.lines &&
    ta.scrollHeight <= ta.clientHeight
  ) {
    return {
      meta: {
        len: draft.length,
        lines,
        customHeight: true,
        atMaxHeight: false,
        maxHeightPx,
        widthPx,
      },
      heightChanged: false,
      overflowing: false,
    };
  }

  const prevHeightStyle = ta.style.height;
  const prevScrollTop = ta.scrollTop;
  const caretAtEnd = isTextareaCaretAtEnd(ta, draft.length);

  ta.style.height = 'auto';
  const measuredScrollH = ta.scrollHeight;
  const overflowing = measuredScrollH > maxHeightPx;
  const nextHeight = Math.min(measuredScrollH, maxHeightPx);
  const nextHeightStyle = `${nextHeight}px`;

  ta.style.height = nextHeightStyle;
  ta.style.overflowY = overflowing ? 'auto' : 'hidden';

  if (overflowing) {
    if (opts.scrollToBottom || caretAtEnd) {
      scrollTextareaToBottom(ta);
    } else if (prevScrollTop > 0) {
      ta.scrollTop = prevScrollTop;
    }
  } else if (ta.scrollTop !== 0) {
    ta.scrollTop = 0;
  }

  return {
    meta: {
      len: draft.length,
      lines,
      customHeight: true,
      atMaxHeight: overflowing,
      maxHeightPx,
      widthPx,
    },
    heightChanged: nextHeightStyle !== prevHeightStyle,
    overflowing,
  };
}
