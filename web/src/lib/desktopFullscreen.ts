export type DesktopFullscreenMode = 'none' | 'page' | 'display';

export interface DesktopFullscreenState {
  mode: DesktopFullscreenMode;
  pendingAfterDisplayExit: DesktopFullscreenMode | null;
}

export type DesktopFullscreenAction =
  | 'toggle_page'
  | 'toggle_display'
  | 'display_entered'
  | 'display_exited'
  | 'display_failed'
  | 'reset';

export type DesktopFullscreenEffect = 'none' | 'enter_display' | 'exit_display';

export interface DesktopFullscreenTransition {
  next: DesktopFullscreenState;
  effect: DesktopFullscreenEffect;
}

export const INITIAL_DESKTOP_FULLSCREEN_STATE: DesktopFullscreenState = {
  mode: 'none',
  pendingAfterDisplayExit: null,
};

export interface FullscreenDocumentLike {
  fullscreenElement?: Element | null;
  webkitFullscreenElement?: Element | null;
  fullscreenEnabled?: boolean;
  webkitFullscreenEnabled?: boolean;
  exitFullscreen?: () => Promise<void> | void;
  webkitExitFullscreen?: () => Promise<void> | void;
}

export interface FullscreenElementLike {
  requestFullscreen?: () => Promise<void> | void;
  webkitRequestFullscreen?: () => Promise<void> | void;
}

export function getFullscreenElement(
  doc: FullscreenDocumentLike | null | undefined = typeof document !== 'undefined'
    ? (document as unknown as FullscreenDocumentLike)
    : null
): Element | null {
  if (!doc) return null;
  return doc.fullscreenElement ?? doc.webkitFullscreenElement ?? null;
}

export function isDisplayFullscreenSupported(
  doc: FullscreenDocumentLike | null | undefined,
  el: FullscreenElementLike | null | undefined
): boolean {
  if (!doc || !el) return false;
  if (doc.fullscreenEnabled === false || doc.webkitFullscreenEnabled === false) {
    return false;
  }
  return (
    typeof el.requestFullscreen === 'function' ||
    typeof el.webkitRequestFullscreen === 'function'
  );
}

export async function requestElementFullscreen(
  el: FullscreenElementLike | null | undefined
): Promise<boolean> {
  if (!el) return false;
  try {
    if (typeof el.requestFullscreen === 'function') {
      await el.requestFullscreen();
      return true;
    }
    if (typeof el.webkitRequestFullscreen === 'function') {
      await el.webkitRequestFullscreen();
      return true;
    }
    return false;
  } catch {
    return false;
  }
}

export async function exitDocumentFullscreen(
  doc: FullscreenDocumentLike | null | undefined = typeof document !== 'undefined'
    ? (document as unknown as FullscreenDocumentLike)
    : null
): Promise<boolean> {
  if (!doc) return false;
  try {
    if (typeof doc.exitFullscreen === 'function') {
      await doc.exitFullscreen();
      return true;
    }
    if (typeof doc.webkitExitFullscreen === 'function') {
      await doc.webkitExitFullscreen();
      return true;
    }
    return false;
  } catch {
    return false;
  }
}

export function reduceDesktopFullscreen(
  state: DesktopFullscreenState,
  action: DesktopFullscreenAction,
  opts: { supportsDisplay?: boolean; displayActive?: boolean } = {}
): DesktopFullscreenTransition {
  const supportsDisplay = opts.supportsDisplay !== false;
  const displayActive = Boolean(opts.displayActive);

  switch (action) {
    case 'toggle_page': {
      if (state.mode === 'page') {
        return {
          next: { mode: 'none', pendingAfterDisplayExit: null },
          effect: 'none',
        };
      }
      if (state.mode === 'display' || displayActive) {
        return {
          next: {
            mode: 'page',
            pendingAfterDisplayExit: displayActive ? 'page' : null,
          },
          effect: displayActive ? 'exit_display' : 'none',
        };
      }
      return {
        next: { mode: 'page', pendingAfterDisplayExit: null },
        effect: 'none',
      };
    }

    case 'toggle_display': {
      if (!supportsDisplay) {
        return reduceDesktopFullscreen(state, 'toggle_page', opts);
      }
      if (state.mode === 'display' || displayActive) {
        return {
          next: { mode: 'none', pendingAfterDisplayExit: null },
          effect: displayActive ? 'exit_display' : 'none',
        };
      }
      return {
        next: { mode: state.mode, pendingAfterDisplayExit: null },
        effect: 'enter_display',
      };
    }

    case 'display_entered': {
      return {
        next: { mode: 'display', pendingAfterDisplayExit: null },
        effect: 'none',
      };
    }

    case 'display_exited': {
      if (state.pendingAfterDisplayExit !== null) {
        return {
          next: {
            mode: state.pendingAfterDisplayExit,
            pendingAfterDisplayExit: null,
          },
          effect: 'none',
        };
      }
      if (state.mode === 'display') {
        return {
          next: { mode: 'none', pendingAfterDisplayExit: null },
          effect: 'none',
        };
      }
      return { next: state, effect: 'none' };
    }

    case 'display_failed': {
      return {
        next: {
          mode: state.mode === 'display' ? 'none' : state.mode,
          pendingAfterDisplayExit: null,
        },
        effect: 'none',
      };
    }

    case 'reset': {
      return {
        next: { mode: 'none', pendingAfterDisplayExit: null },
        effect: displayActive ? 'exit_display' : 'none',
      };
    }
  }
}
