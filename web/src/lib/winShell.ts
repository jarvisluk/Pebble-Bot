export type WinResizeEdge = '' | 'n' | 'ne' | 'e' | 'se' | 's' | 'sw' | 'w' | 'nw';
export type WinResizeCursor = '' | 'ns-resize' | 'ew-resize' | 'nwse-resize' | 'nesw-resize';

export const WIN_DRAG_THRESHOLD_PX = 3;
export const WIN_RESIZE_EDGE_PX = 5;
export const WIN_RESIZE_CORNER_PX = 12;

export interface WinBridgeWindow {
  __pebbleWinShell?: boolean;
  __pebbleWinNativeDrag?: boolean;
  _wails?: { invoke?: (msg: string) => void };
  chrome?: { webview?: { postMessage?: (msg: string) => void } };
  wails?: { Events?: { Emit?: (eventName: string) => void } };
}

export interface WinResizeHitInput {
  clientX: number;
  clientY: number;
  viewportWidth: number;
  viewportHeight: number;
  docClientWidth?: number;
  docClientHeight?: number;
  maximized?: boolean;
  fullscreen?: boolean;
  /** Width of top-right caption buttons (default 138px for 3x46px) so NE corner stays compact. */
  captionRightWidth?: number;
}

export interface WinClosestTarget {
  closest?: (selector: string) => unknown;
  parentElement?: WinClosestTarget | null;
}

export interface WinMouseLikeEvent {
  button: number;
  buttons: number;
  detail: number;
  clientX: number;
  clientY: number;
  target: unknown;
  preventDefault?: () => void;
  stopPropagation?: () => void;
}

export interface WinShellControllerOps {
  getViewport: () => {
    viewportWidth: number;
    viewportHeight: number;
    docClientWidth: number;
    docClientHeight: number;
    maximized: boolean;
    fullscreen: boolean;
    resizingInternal: boolean;
    captionRightWidth: number;
  };
  startDrag: () => void;
  startResize: (edge: Exclude<WinResizeEdge, ''>) => void;
  toggleMaximize: () => void;
  showSystemMenu: () => void;
  setResizeCursor: (cursor: WinResizeCursor) => void;
}

const WIN_INTERACTIVE_SELECTOR =
  '.win-caption-controls, button, a, input, select, textarea, label, [role="button"], [data-win-no-drag]';

const CURSOR_BY_EDGE: Record<Exclude<WinResizeEdge, ''>, Exclude<WinResizeCursor, ''>> = {
  n: 'ns-resize',
  s: 'ns-resize',
  e: 'ew-resize',
  w: 'ew-resize',
  nw: 'nwse-resize',
  se: 'nwse-resize',
  ne: 'nesw-resize',
  sw: 'nesw-resize',
};

export function cursorForWinResizeEdge(edge: WinResizeEdge): WinResizeCursor {
  if (!edge) return '';
  return CURSOR_BY_EDGE[edge];
}

export function detectWinResizeEdge(input: WinResizeHitInput): WinResizeEdge {
  if (input.maximized || input.fullscreen) return '';
  const vw = input.viewportWidth;
  const vh = input.viewportHeight;
  if (!(vw > 0 && vh > 0)) return '';

  const x = input.clientX;
  const y = input.clientY;
  if (x < 0 || y < 0 || x >= vw || y >= vh) return '';

  const docW = input.docClientWidth && input.docClientWidth > 0 ? Math.min(vw, input.docClientWidth) : vw;
  const docH = input.docClientHeight && input.docClientHeight > 0 ? Math.min(vh, input.docClientHeight) : vh;

  const edge = WIN_RESIZE_EDGE_PX;
  const corner = WIN_RESIZE_CORNER_PX;
  const capW = input.captionRightWidth ?? 138;

  const leftEdge = x < edge;
  const topEdge = y < edge;
  const rightEdge = x < docW && docW - x <= edge;
  const bottomEdge = y < docH && docH - y <= edge;

  const leftCorner = x < corner;
  const topCorner = y < corner;
  const rightCorner = x < docW && docW - x <= corner;
  const bottomCorner = y < docH && docH - y <= corner;

  // Keep top-right NE corner tight (edge x edge) when caption buttons occupy
  // the top-right corner so the 46x32 Close button keeps a wide click target.
  const neCorner = capW > 0 ? topEdge && rightEdge : topCorner && rightCorner;

  if (rightCorner && bottomCorner) return 'se';
  if (leftCorner && bottomCorner) return 'sw';
  if (leftCorner && topCorner) return 'nw';
  if (neCorner) return 'ne';
  if (leftEdge) return 'w';
  if (topEdge) return 'n';
  if (bottomEdge) return 's';
  if (rightEdge) return 'e';
  return '';
}

function resolveClosestTarget(target: unknown): WinClosestTarget | null {
  if (!target || typeof target !== 'object') return null;
  const candidate = target as WinClosestTarget;
  if (typeof candidate.closest === 'function') return candidate;
  if (candidate.parentElement && typeof candidate.parentElement.closest === 'function') {
    return candidate.parentElement;
  }
  return null;
}

export function isWinDragTarget(target: unknown): boolean {
  const el = resolveClosestTarget(target);
  if (!el || typeof el.closest !== 'function') return false;
  if (el.closest(WIN_INTERACTIVE_SELECTOR)) return false;
  return Boolean(el.closest('.win-titlebar-drag'));
}

export function postWinBridgeMessage(msg: string, win: WinBridgeWindow = window as unknown as WinBridgeWindow): boolean {
  if (typeof win._wails?.invoke === 'function') {
    win._wails.invoke(msg);
    return true;
  }
  if (typeof win.chrome?.webview?.postMessage === 'function') {
    win.chrome.webview.postMessage(msg);
    return true;
  }
  return false;
}

export function emitWinEvent(eventName: string, win: WinBridgeWindow = window as unknown as WinBridgeWindow): boolean {
  if (postWinBridgeMessage(`wails:event:emit:${eventName}`, win)) {
    return true;
  }
  if (typeof win.wails?.Events?.Emit === 'function') {
    win.wails.Events.Emit(eventName);
    return true;
  }
  return false;
}

export function startWinDrag(win: WinBridgeWindow = window as unknown as WinBridgeWindow): boolean {
  if (win.__pebbleWinNativeDrag) {
    return emitWinEvent('pebble:win:drag', win);
  }
  return postWinBridgeMessage('wails:drag', win);
}

export function startWinResize(
  edge: Exclude<WinResizeEdge, ''>,
  win: WinBridgeWindow = window as unknown as WinBridgeWindow,
): boolean {
  if (win.__pebbleWinNativeDrag) {
    return emitWinEvent(`pebble:win:resize:${edge}`, win);
  }
  return postWinBridgeMessage(`wails:resize:${edge}-resize`, win);
}

export function toggleWinMaximize(win: WinBridgeWindow = window as unknown as WinBridgeWindow): boolean {
  return emitWinEvent('pebble:win:maximize', win);
}

export function showWinSystemMenu(win: WinBridgeWindow = window as unknown as WinBridgeWindow): boolean {
  if (!win.__pebbleWinNativeDrag) return false;
  return emitWinEvent('pebble:win:sysmenu', win);
}

export function createWinShellController(ops: WinShellControllerOps) {
  let dragOrigin: { x: number; y: number } | null = null;
  let lastCursor: WinResizeCursor = '';

  const setCursor = (cursor: WinResizeCursor) => {
    if (cursor === lastCursor) return;
    lastCursor = cursor;
    ops.setResizeCursor(cursor);
  };

  const getEdge = (clientX: number, clientY: number): WinResizeEdge => {
    const vp = ops.getViewport();
    if (vp.resizingInternal) return '';
    return detectWinResizeEdge({
      clientX,
      clientY,
      viewportWidth: vp.viewportWidth,
      viewportHeight: vp.viewportHeight,
      docClientWidth: vp.docClientWidth,
      docClientHeight: vp.docClientHeight,
      maximized: vp.maximized,
      fullscreen: vp.fullscreen,
      captionRightWidth: vp.captionRightWidth,
    });
  };

  return {
    onMouseDown(e: WinMouseLikeEvent) {
      dragOrigin = null;
      if (e.button !== 0) return;

      const edge = getEdge(e.clientX, e.clientY);
      if (edge) {
        e.preventDefault?.();
        e.stopPropagation?.();
        setCursor(cursorForWinResizeEdge(edge));
        ops.startResize(edge);
        return;
      }

      if (e.detail <= 1 && isWinDragTarget(e.target)) {
        dragOrigin = { x: e.clientX, y: e.clientY };
      }
    },

    onMouseMove(e: WinMouseLikeEvent) {
      if (dragOrigin) {
        if ((e.buttons & 1) === 0) {
          dragOrigin = null;
        } else {
          const dx = e.clientX - dragOrigin.x;
          const dy = e.clientY - dragOrigin.y;
          if (dx * dx + dy * dy >= WIN_DRAG_THRESHOLD_PX * WIN_DRAG_THRESHOLD_PX) {
            // Disarm before handing off to Win32 modal move loop, which does
            // not deliver a matching DOM mouseup to WebView2 when dragging ends.
            dragOrigin = null;
            setCursor('');
            ops.startDrag();
          }
          return;
        }
      }

      if ((e.buttons & 1) !== 0) {
        setCursor('');
        return;
      }

      const edge = getEdge(e.clientX, e.clientY);
      setCursor(cursorForWinResizeEdge(edge));
    },

    onMouseUp() {
      dragOrigin = null;
    },

    onDoubleClick(e: WinMouseLikeEvent) {
      dragOrigin = null;
      if (getEdge(e.clientX, e.clientY)) return;
      if (!isWinDragTarget(e.target)) return;
      e.preventDefault?.();
      ops.toggleMaximize();
    },

    onContextMenu(e: WinMouseLikeEvent) {
      dragOrigin = null;
      if (!isWinDragTarget(e.target)) return;
      e.preventDefault?.();
      ops.showSystemMenu();
    },

    onReset() {
      dragOrigin = null;
      setCursor('');
    },
  };
}

export function installWinWindowShellBridge(): () => void {
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return () => {};
  }
  const root = document.documentElement;
  const controller = createWinShellController({
    getViewport: () => {
      const cap = document.querySelector('.win-caption-controls');
      const capWidth = cap ? Math.ceil(cap.getBoundingClientRect().width) : 138;
      return {
        viewportWidth: window.innerWidth,
        viewportHeight: window.innerHeight,
        docClientWidth: root.clientWidth,
        docClientHeight: root.clientHeight,
        maximized: root.classList.contains('win-maximized'),
        fullscreen: root.classList.contains('win-fullscreen'),
        resizingInternal: document.body?.classList.contains('resizing-side') ?? false,
        captionRightWidth: capWidth,
      };
    },
    startDrag: () => {
      startWinDrag();
    },
    startResize: (edge) => {
      startWinResize(edge);
    },
    toggleMaximize: () => {
      toggleWinMaximize();
    },
    showSystemMenu: () => {
      showWinSystemMenu();
    },
    setResizeCursor: (cursor) => {
      if (cursor) {
        root.dataset.winResizeEdge = cursor;
      } else {
        delete root.dataset.winResizeEdge;
      }
    },
  });

  const onMouseDown = (e: MouseEvent) => controller.onMouseDown(e);
  const onMouseMove = (e: MouseEvent) => controller.onMouseMove(e);
  const onMouseUp = () => controller.onMouseUp();
  const onDoubleClick = (e: MouseEvent) => controller.onDoubleClick(e);
  const onContextMenu = (e: MouseEvent) => controller.onContextMenu(e);
  const onReset = () => controller.onReset();

  window.addEventListener('mousedown', onMouseDown, { capture: true });
  window.addEventListener('mousemove', onMouseMove, { capture: true });
  window.addEventListener('mouseup', onMouseUp, { capture: true });
  window.addEventListener('dblclick', onDoubleClick, { capture: true });
  window.addEventListener('contextmenu', onContextMenu, { capture: true });
  window.addEventListener('blur', onReset);
  document.addEventListener('mouseleave', onReset);

  return () => {
    controller.onReset();
    window.removeEventListener('mousedown', onMouseDown, { capture: true });
    window.removeEventListener('mousemove', onMouseMove, { capture: true });
    window.removeEventListener('mouseup', onMouseUp, { capture: true });
    window.removeEventListener('dblclick', onDoubleClick, { capture: true });
    window.removeEventListener('contextmenu', onContextMenu, { capture: true });
    window.removeEventListener('blur', onReset);
    document.removeEventListener('mouseleave', onReset);
  };
}
