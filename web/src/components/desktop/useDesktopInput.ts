import { useCallback, useEffect, useRef } from 'react';
import type React from 'react';
import type { DesktopFrame, DesktopHostStatus, DesktopWindow } from '../../types';
import { api, APIError } from '../../lib/api';
import type { DesktopDisplayMetrics, DesktopMouseButton, DesktopV2InputEvent } from './desktopV2Protocol';
import {
  classifyAndNormalizeWheel,
  type WheelEventLike,
} from './desktopInputCoalescer';
import {
  DEFAULT_DESKTOP_GESTURE_MODE,
  LONG_PRESS_DRAG_DELAY_MS,
  LONG_PRESS_RIGHT_CLICK_DELAY_MS,
  WHEEL_FLUSH_INTERVAL_MS,
  applyViewportPan,
  applyViewportZoom,
  buildRemoteGestureEvent,
  buildRemoteQuickShortcut,
  resolveRemoteSpaceShortcut,
  classifySingleFingerDirectMove,
  classifyTouchLongPressRelease,
  classifyTwoFingerGesture,
  classifyWheelAction,
  computeEdgePanDelta,
  computeNextClickCount,
  computeTwoFingerWheelDelta,
  computeWheelZoomFactor,
  createDesktopPinchController,
  extractPointerStylusFields,
  getActiveDragButton,
  isDragMovement,
  isTapAndDragStart,
  isTwoFingerRightClickTap,
  isViewportZoomed,
  mapPointerButton,
  reconcileMouseButtons,
  snapViewportAfterGesture,
  type ClickChainMeta,
  type DesktopGestureMode,
  type DesktopPinchController,
  type DesktopViewportState,
} from './desktopInteraction';
import {
  normalizeKeyMapMode,
  shouldCaptureSystemShortcut,
  shouldSuppressStandaloneMeta,
  translateDesktopShortcutEvent,
  type DesktopKeyMapMode,
} from './desktopShortcutMapper';
import { blobToBase64 } from './desktopFiles';
import type { DesktopControlHandle } from './useDesktopControl';
import type { DesktopMode } from './wsH264Client';

export interface MappedDesktopPoint {
  nx: number;
  ny: number;
  x: number;
  y: number;
}

export interface UseDesktopInputOpts {
  mode: DesktopMode;
  openRef: React.MutableRefObject<boolean>;
  modeRef: React.MutableRefObject<DesktopMode>;
  targetRef: React.MutableRefObject<string>;
  selectedWindowIdRef: React.MutableRefObject<string>;
  windowsRef: React.MutableRefObject<DesktopWindow[]>;
  wsRef: React.MutableRefObject<WebSocket | null>;
  canvasRef: React.RefObject<HTMLCanvasElement | null>;
  imeInputRef?: React.RefObject<HTMLTextAreaElement | null>;
  frameRef: React.MutableRefObject<DesktopFrame | null>;
  hostStatusRef: React.MutableRefObject<DesktopHostStatus | null>;
  lastMoveRef: React.MutableRefObject<number>;
  wheelAccRef: React.MutableRefObject<{ dx: number; dy: number }>;
  wheelTimerRef: React.MutableRefObject<number | null>;
  control: DesktopControlHandle;
  isV2ControlActive: boolean;
  readOnly?: boolean;
  smartShortcutMap?: boolean;
  keyMapMode?: DesktopKeyMapMode;
  captureShortcuts?: boolean;
  autoClipboardSync?: boolean;
  pointerLocked?: boolean;
  gestureMode?: DesktopGestureMode;
  panMode?: boolean;
  onReadOnlyTap?: () => void;
  viewportContainerRef?: React.RefObject<HTMLDivElement | null>;
  viewportRef?: React.MutableRefObject<DesktopViewportState>;
  onViewportChange?: (next: DesktopViewportState) => void;
}

function clamp01(v: number): number {
  if (!Number.isFinite(v)) return 0;
  return Math.max(0, Math.min(1, v));
}

export function useDesktopInput(opts: UseDesktopInputOpts) {
  const {
    mode,
    openRef,
    modeRef,
    targetRef,
    selectedWindowIdRef,
    windowsRef,
    wsRef,
    canvasRef,
    imeInputRef,
    frameRef,
    hostStatusRef,
    lastMoveRef,
    wheelAccRef,
    wheelTimerRef,
    control,
    isV2ControlActive,
    readOnly = false,
    smartShortcutMap = true,
    keyMapMode,
    captureShortcuts = true,
    autoClipboardSync = true,
    pointerLocked = false,
    gestureMode = DEFAULT_DESKTOP_GESTURE_MODE,
    panMode = false,
    onReadOnlyTap,
    viewportContainerRef,
    viewportRef,
    onViewportChange,
  } = opts;

  const pressedButtonsRef = useRef<Set<DesktopMouseButton>>(new Set());
  const activePointersRef = useRef<Map<number, DesktopMouseButton>>(new Map());
  const heldClickCountRef = useRef<Map<DesktopMouseButton, number>>(new Map());
  const downPointRef = useRef<Map<DesktopMouseButton, { clientX: number; clientY: number; pt: MappedDesktopPoint }>>(new Map());
  const mousePanRef = useRef<{ pointerId: number; lastX: number; lastY: number } | null>(null);
  const edgePanCursorRef = useRef<{ clientX: number; clientY: number } | null>(null);
  const edgePanRafRef = useRef<number | null>(null);
  const edgePanLastTsRef = useRef<number>(0);
  const pinchControllerRef = useRef<DesktopPinchController | null>(null);

  const touchPointsRef = useRef<Map<number, { x: number; y: number }>>(new Map());
  const touchModeRef = useRef<
    'idle' | 'single_pending' | 'viewport_pan' | 'single_drag' | 'two_pending' | 'pinch' | 'scroll' | 'waiting_all_up'
  >('idle');
  const twoFingerRef = useRef<{
    startMidX: number;
    startMidY: number;
    startDist: number;
    lastMidX: number;
    lastMidY: number;
    lastDist: number;
    startTime: number;
  } | null>(null);
  const touchWheelAccRef = useRef<{ dx: number; dy: number; midX: number; midY: number; lastSentAt: number }>({
    dx: 0,
    dy: 0,
    midX: 0,
    midY: 0,
    lastSentAt: 0,
  });
  const longPressTimerRef = useRef<number | null>(null);
  const touchStartPosRef = useRef<{
    x: number;
    y: number;
    lastX: number;
    lastY: number;
    isTapDragCandidate: boolean;
    longPressArmed: boolean;
  } | null>(null);
  const lastTouchTapRef = useRef<{ at: number; x: number; y: number } | null>(null);

  const lastCoordsRef = useRef<MappedDesktopPoint | null>(null);
  const wheelCoordsRef = useRef<MappedDesktopPoint | null>(null);
  const wheelModsRef = useRef<{ shift: boolean; ctrl: boolean; alt: boolean; meta: boolean }>({
    shift: false,
    ctrl: false,
    alt: false,
    meta: false,
  });
  const composingRef = useRef(false);
  const physicalCtrlHeldRef = useRef(false);
  const lastDownMetaRef = useRef<ClickChainMeta>({ at: 0, x: 0, y: 0, button: 'left', count: 0 });
  const controlRef = useRef(control);
  controlRef.current = control;
  const readOnlyRef = useRef(readOnly);
  readOnlyRef.current = readOnly;
  const effectiveKeyMapMode: DesktopKeyMapMode = keyMapMode ?? normalizeKeyMapMode(smartShortcutMap);
  const keyMapModeRef = useRef<DesktopKeyMapMode>(effectiveKeyMapMode);
  keyMapModeRef.current = effectiveKeyMapMode;
  const captureShortcutsRef = useRef(captureShortcuts);
  captureShortcutsRef.current = captureShortcuts;
  const autoClipboardSyncRef = useRef(autoClipboardSync);
  autoClipboardSyncRef.current = autoClipboardSync;
  const pointerLockedRef = useRef(pointerLocked);
  pointerLockedRef.current = pointerLocked;
  const gestureModeRef = useRef<DesktopGestureMode>(gestureMode);
  gestureModeRef.current = gestureMode;
  const panModeRef = useRef(panMode);
  panModeRef.current = panMode;
  const suppressedKeyUpCodesRef = useRef<Set<string>>(new Set());
  const lastSyncedClipboardRef = useRef('');
  const onReadOnlyTapRef = useRef(onReadOnlyTap);
  onReadOnlyTapRef.current = onReadOnlyTap;
  const onViewportChangeRef = useRef(onViewportChange);
  onViewportChangeRef.current = onViewportChange;

  const isClientMac = useCallback((): boolean => {
    if (typeof navigator === 'undefined') return false;
    return /mac|iphone|ipad|ipod/i.test(navigator.platform || navigator.userAgent || '');
  }, []);

  const pushLocalClipboard = useCallback(async (force = false): Promise<boolean> => {
    if (!openRef.current || readOnlyRef.current || !controlRef.current.connectedRef.current) return false;
    if (!force && !autoClipboardSyncRef.current) return false;
    try {
      if (typeof navigator !== 'undefined' && navigator.clipboard?.read) {
        const items = await navigator.clipboard.read();
        for (const item of items) {
          const imgType = item.types.find((tp) => tp === 'image/png' || tp.startsWith('image/'));
          if (imgType) {
            const blob = await item.getType(imgType);
            const imageBase64 = await blobToBase64(blob);
            if (imageBase64) {
              const sig = `img:${imageBase64.length}:${imageBase64.slice(0, 32)}`;
              if (!force && sig === lastSyncedClipboardRef.current) return false;
              lastSyncedClipboardRef.current = sig;
              return controlRef.current.sendClipboardSet({ mime: 'image/png', imageBase64 });
            }
          }
        }
      }
    } catch {}
    if (typeof navigator === 'undefined' || !navigator.clipboard?.readText) return false;
    try {
      const txt = await navigator.clipboard.readText();
      if (!txt) return false;
      if (!force && txt === lastSyncedClipboardRef.current) return false;
      lastSyncedClipboardRef.current = txt;
      return controlRef.current.sendClipboardSet(txt);
    } catch {
      return false;
    }
  }, [openRef]);

  const syncLocalClipboardToRemote = useCallback(
    (force = false) => {
      if (!force && !autoClipboardSyncRef.current) return;
      void pushLocalClipboard(force);
    },
    [pushLocalClipboard]
  );

  const clearLongPressTimer = useCallback(() => {
    if (longPressTimerRef.current !== null) {
      window.clearTimeout(longPressTimerRef.current);
      longPressTimerRef.current = null;
    }
  }, []);

  const hasLiveRealtimeChannel = useCallback((): boolean => {
    if (controlRef.current.connectedRef.current) return true;
    const ws = wsRef.current;
    if (modeRef.current === 'ws-h264' && ws && ws.readyState === WebSocket.OPEN) return true;
    return false;
  }, [modeRef, wsRef]);

  const sendInput = useCallback(
    (ev: DesktopV2InputEvent, ephemeral = false) => {
      if (!openRef.current || readOnlyRef.current) return;
      if (controlRef.current.connectedRef.current) {
        if (controlRef.current.sendControlInput(ev, { coalesceMove: ev.kind === 'move' })) {
          return;
        }
      }
      const ws = wsRef.current;
      const winApp = windowsRef.current.find((w) => w.id === selectedWindowIdRef.current)?.app || '';
      if (modeRef.current === 'ws-h264' && ws && ws.readyState === WebSocket.OPEN) {
        if (ephemeral && ws.bufferedAmount > 65536) return;
        try {
          ws.send(JSON.stringify({ type: 'input', event: { windowId: selectedWindowIdRef.current, app: winApp, ...ev } }));
        } catch {}
        return;
      }
      if (ephemeral) return;
      api('/api/desktop/input', {
        method: 'POST',
        body: { target: targetRef.current, windowId: selectedWindowIdRef.current, app: winApp, ...ev },
      }).catch((err) => {
        if (err instanceof APIError && err.code === 'control_held') {
          const payload =
            err.payload && typeof err.payload === 'object' && !Array.isArray(err.payload)
              ? (err.payload as Record<string, unknown>)
              : null;
          controlRef.current.reportInputError({
            code: err.code,
            message: err.message,
            ownerClientId: typeof payload?.ownerClientId === 'string' ? payload.ownerClientId : undefined,
            ownerClientName: typeof payload?.ownerClientName === 'string' ? payload.ownerClientName : undefined,
          });
        }
      });
    },
    [modeRef, openRef, selectedWindowIdRef, targetRef, windowsRef, wsRef]
  );

  const resolveLogicalBounds = useCallback((): { x: number; y: number; w: number; h: number } => {
    const dm: DesktopDisplayMetrics | null = controlRef.current.displayMetricsRef.current;
    if (dm && dm.logicalWidth > 0 && dm.logicalHeight > 0) {
      return { x: dm.logicalX || 0, y: dm.logicalY || 0, w: dm.logicalWidth, h: dm.logicalHeight };
    }
    const f = frameRef.current;
    if (f && (f.logicalWidth || 0) > 0 && (f.logicalHeight || 0) > 0) {
      return { x: f.logicalX || 0, y: f.logicalY || 0, w: f.logicalWidth || 1440, h: f.logicalHeight || 900 };
    }
    const s = hostStatusRef.current;
    if (s && (s.logicalWidth || 0) > 0 && (s.logicalHeight || 0) > 0) {
      return { x: s.logicalX || 0, y: s.logicalY || 0, w: s.logicalWidth || 1440, h: s.logicalHeight || 900 };
    }
    return { x: 0, y: 0, w: 1440, h: 900 };
  }, [frameRef, hostStatusRef]);

  const cachedCanvasRectRef = useRef<{
    el: HTMLCanvasElement;
    rect: DOMRect;
    vpScale: number;
    vpX: number;
    vpY: number;
    at: number;
  } | null>(null);

  useEffect(() => {
    const invalidate = () => {
      cachedCanvasRectRef.current = null;
    };
    window.addEventListener('resize', invalidate, { passive: true });
    window.addEventListener('scroll', invalidate, { passive: true, capture: true });
    window.addEventListener('focus', invalidate, { passive: true });
    window.addEventListener('blur', invalidate, { passive: true });
    window.addEventListener('pageshow', invalidate, { passive: true });
    document.addEventListener('visibilitychange', invalidate);
    document.addEventListener('fullscreenchange', invalidate);
    let ro: ResizeObserver | null = null;
    const el = canvasRef.current;
    el?.addEventListener('transitionend', invalidate);
    el?.addEventListener('animationend', invalidate);
    if (el && typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(invalidate);
      ro.observe(el);
    }
    return () => {
      window.removeEventListener('resize', invalidate);
      window.removeEventListener('scroll', invalidate, true);
      window.removeEventListener('focus', invalidate);
      window.removeEventListener('blur', invalidate);
      window.removeEventListener('pageshow', invalidate);
      document.removeEventListener('visibilitychange', invalidate);
      document.removeEventListener('fullscreenchange', invalidate);
      el?.removeEventListener('transitionend', invalidate);
      el?.removeEventListener('animationend', invalidate);
      ro?.disconnect();
      cachedCanvasRectRef.current = null;
    };
  }, [canvasRef]);

  const getCanvasRect = useCallback(
    (el: HTMLCanvasElement): DOMRect => {
      const now = performance.now();
      const vp = viewportRef?.current;
      const vpScale = vp ? vp.scale : 1;
      const vpX = vp ? vp.offsetX : 0;
      const vpY = vp ? vp.offsetY : 0;
      const cached = cachedCanvasRectRef.current;
      if (
        cached &&
        cached.el === el &&
        cached.vpScale === vpScale &&
        cached.vpX === vpX &&
        cached.vpY === vpY &&
        now - cached.at < 100
      ) {
        return cached.rect;
      }
      const rect = el.getBoundingClientRect();
      if (rect.width > 0 && rect.height > 0) {
        cachedCanvasRectRef.current = { el, rect, vpScale, vpX, vpY, at: now };
      } else {
        cachedCanvasRectRef.current = null;
      }
      return rect;
    },
    [viewportRef]
  );

  const mapClientPoint = useCallback(
    (clientX: number, clientY: number, clamp = false): MappedDesktopPoint | null => {
      const el = canvasRef.current;
      if (!el) return null;
      const r = getCanvasRect(el);
      if (!r.width || !r.height) return null;
      const dm = controlRef.current.displayMetricsRef.current;
      const mw = frameRef.current?.imageWidth || el.width || dm?.pixelWidth || dm?.logicalWidth || 0;
      const mh = frameRef.current?.imageHeight || el.height || dm?.pixelHeight || dm?.logicalHeight || 0;
      if (!mw || !mh) return null;
      const scale = Math.min(r.width / mw, r.height / mh);
      const w = mw * scale;
      const h = mh * scale;
      let rx = (clientX - r.left - (r.width - w) / 2) / w;
      let ry = (clientY - r.top - (r.height - h) / 2) / h;
      if (rx < 0 || rx > 1 || ry < 0 || ry > 1) {
        if (!clamp) return null;
        rx = clamp01(rx);
        ry = clamp01(ry);
      }
      const nx = clamp01(rx);
      const ny = clamp01(ry);
      const b = resolveLogicalBounds();
      return { nx, ny, x: b.x + nx * b.w, y: b.y + ny * b.h };
    },
    [canvasRef, frameRef, getCanvasRect, resolveLogicalBounds]
  );

  const releaseHeldButtons = useCallback(
    (clientX?: number, clientY?: number, specificButton?: DesktopMouseButton) => {
      const held = pressedButtonsRef.current;
      if (held.size === 0) return;
      const buttons =
        specificButton !== undefined
          ? held.has(specificButton)
            ? [specificButton]
            : []
          : Array.from(held);
      if (buttons.length === 0) return;
      const clickCounts = new Map<DesktopMouseButton, number>();
      for (const b of buttons) {
        held.delete(b);
        clickCounts.set(b, heldClickCountRef.current.get(b) ?? 1);
        heldClickCountRef.current.delete(b);
        downPointRef.current.delete(b);
      }
      if (specificButton === undefined) {
        activePointersRef.current.clear();
      }
      if (!hasLiveRealtimeChannel()) return;
      const p =
        (clientX !== undefined && clientY !== undefined ? mapClientPoint(clientX, clientY, true) : null) ??
        lastCoordsRef.current;
      if (!p) return;
      lastCoordsRef.current = p;
      for (const button of buttons) {
        sendInput({
          kind: 'up',
          nx: p.nx,
          ny: p.ny,
          x: p.x,
          y: p.y,
          button,
          clickCount: clickCounts.get(button) ?? 1,
        });
      }
    },
    [hasLiveRealtimeChannel, mapClientPoint, sendInput]
  );

  const stopEdgePan = useCallback(() => {
    edgePanCursorRef.current = null;
    if (edgePanRafRef.current !== null) {
      window.cancelAnimationFrame(edgePanRafRef.current);
      edgePanRafRef.current = null;
    }
    edgePanLastTsRef.current = 0;
  }, []);

  const stepEdgePan = useCallback(
    (now: number) => {
      edgePanRafRef.current = null;
      const cursor = edgePanCursorRef.current;
      const box = viewportContainerRef?.current;
      if (!cursor || !box || !openRef.current || mousePanRef.current) {
        edgePanLastTsRef.current = 0;
        return;
      }
      const rect = box.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) {
        edgePanLastTsRef.current = 0;
        return;
      }
      const curVp = viewportRef?.current;
      const zoomed = Boolean(curVp && isViewportZoomed(curVp));
      const scrollable = !zoomed && (box.scrollWidth > box.clientWidth + 1 || box.scrollHeight > box.clientHeight + 1);
      if (!zoomed && !scrollable) {
        edgePanLastTsRef.current = 0;
        return;
      }
      const dtMs = edgePanLastTsRef.current > 0 ? now - edgePanLastTsRef.current : 16;
      edgePanLastTsRef.current = now;
      const { dx, dy } = computeEdgePanDelta(
        cursor.clientX - rect.left,
        cursor.clientY - rect.top,
        rect.width,
        rect.height,
        dtMs
      );
      if (dx === 0 && dy === 0) {
        edgePanLastTsRef.current = 0;
        return;
      }
      if (zoomed && curVp && viewportRef) {
        const nextVp = applyViewportPan(curVp, dx, dy, rect.width, rect.height);
        if (nextVp.offsetX !== curVp.offsetX || nextVp.offsetY !== curVp.offsetY) {
          viewportRef.current = nextVp;
          onViewportChangeRef.current?.(nextVp);
        }
      } else if (scrollable) {
        box.scrollLeft -= dx;
        box.scrollTop -= dy;
      }
      edgePanRafRef.current = window.requestAnimationFrame(stepEdgePan);
    },
    [openRef, viewportContainerRef, viewportRef]
  );

  const updateEdgePanCursor = useCallback(
    (clientX: number, clientY: number) => {
      const box = viewportContainerRef?.current;
      if (!box || !openRef.current || mousePanRef.current) {
        stopEdgePan();
        return;
      }
      const curVp = viewportRef?.current;
      const zoomed = Boolean(curVp && isViewportZoomed(curVp));
      const scrollable = !zoomed && (box.scrollWidth > box.clientWidth + 1 || box.scrollHeight > box.clientHeight + 1);
      if (!zoomed && !scrollable) {
        stopEdgePan();
        return;
      }
      const rect = box.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) {
        stopEdgePan();
        return;
      }
      const { dx, dy } = computeEdgePanDelta(clientX - rect.left, clientY - rect.top, rect.width, rect.height, 16);
      if (dx === 0 && dy === 0) {
        stopEdgePan();
        return;
      }
      edgePanCursorRef.current = { clientX, clientY };
      if (edgePanRafRef.current === null) {
        edgePanLastTsRef.current = performance.now();
        edgePanRafRef.current = window.requestAnimationFrame(stepEdgePan);
      }
    },
    [openRef, stepEdgePan, stopEdgePan, viewportContainerRef, viewportRef]
  );

  const releaseAllInputs = useCallback(() => {
    stopEdgePan();
    pinchControllerRef.current?.end('cancelled');
    if (wheelTimerRef.current !== null) {
      window.clearTimeout(wheelTimerRef.current);
      wheelTimerRef.current = null;
    }
    wheelAccRef.current = { dx: 0, dy: 0 };
    mousePanRef.current = null;
    physicalCtrlHeldRef.current = false;
    releaseHeldButtons();
    if (controlRef.current.connectedRef.current) {
      controlRef.current.sendBlur();
      return;
    }
    const ws = wsRef.current;
    if (modeRef.current === 'ws-h264' && ws && ws.readyState === WebSocket.OPEN) {
      try {
        ws.send(JSON.stringify({ type: 'blur' }));
      } catch {}
    }
  }, [modeRef, releaseHeldButtons, stopEdgePan, wheelAccRef, wheelTimerRef, wsRef]);

  const releaseStuckKeys = useCallback(() => {
    stopEdgePan();
    pinchControllerRef.current?.end('cancelled');
    clearLongPressTimer();
    mousePanRef.current = null;
    physicalCtrlHeldRef.current = false;
    composingRef.current = false;
    suppressedKeyUpCodesRef.current.clear();
    pressedButtonsRef.current.clear();
    activePointersRef.current.clear();
    heldClickCountRef.current.clear();
    downPointRef.current.clear();
    if (controlRef.current.connectedRef.current) {
      if (!controlRef.current.sendReleaseAll()) {
        controlRef.current.sendBlur();
      }
      return;
    }
    const ws = wsRef.current;
    if (modeRef.current === 'ws-h264' && ws && ws.readyState === WebSocket.OPEN) {
      try {
        ws.send(JSON.stringify({ type: 'blur' }));
      } catch {}
    }
  }, [clearLongPressTimer, modeRef, stopEdgePan, wsRef]);

  useEffect(() => () => stopEdgePan(), [stopEdgePan]);

  useEffect(() => {
    const realtimeReady = isV2ControlActive || mode === 'ws-h264';
    if (!realtimeReady) {
      pressedButtonsRef.current.clear();
      activePointersRef.current.clear();
      heldClickCountRef.current.clear();
      downPointRef.current.clear();
      return;
    }
    const onWindowPointerUp = (e: PointerEvent) => {
      if (mousePanRef.current && mousePanRef.current.pointerId === e.pointerId) {
        mousePanRef.current = null;
      }
      const tracked = activePointersRef.current.get(e.pointerId);
      if (tracked) {
        activePointersRef.current.delete(e.pointerId);
        releaseHeldButtons(e.clientX, e.clientY, tracked);
      } else if (pressedButtonsRef.current.size > 0) {
        releaseHeldButtons(e.clientX, e.clientY, mapPointerButton(e.button));
      }
    };
    const onWindowPointerCancel = (e: PointerEvent) => {
      if (mousePanRef.current && mousePanRef.current.pointerId === e.pointerId) {
        mousePanRef.current = null;
      }
      activePointersRef.current.delete(e.pointerId);
      releaseHeldButtons(e.clientX, e.clientY);
    };
    const onWindowBlur = () => {
      cachedCanvasRectRef.current = null;
      composingRef.current = false;
      suppressedKeyUpCodesRef.current.clear();
      releaseAllInputs();
    };
    const onWindowFocus = () => {
      cachedCanvasRectRef.current = null;
      syncLocalClipboardToRemote(false);
    };
    const onVisibility = () => {
      cachedCanvasRectRef.current = null;
      if (document.hidden) {
        composingRef.current = false;
        suppressedKeyUpCodesRef.current.clear();
        releaseAllInputs();
      } else {
        syncLocalClipboardToRemote(false);
      }
    };
    window.addEventListener('pointerup', onWindowPointerUp);
    window.addEventListener('pointercancel', onWindowPointerCancel);
    window.addEventListener('blur', onWindowBlur);
    window.addEventListener('focus', onWindowFocus);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.removeEventListener('pointerup', onWindowPointerUp);
      window.removeEventListener('pointercancel', onWindowPointerCancel);
      window.removeEventListener('blur', onWindowBlur);
      window.removeEventListener('focus', onWindowFocus);
      document.removeEventListener('visibilitychange', onVisibility);
      releaseHeldButtons();
    };
  }, [isV2ControlActive, mode, releaseAllInputs, releaseHeldButtons, syncLocalClipboardToRemote]);

  // Native non-passive wheel & Safari gesture listeners so preventDefault() actually blocks page scroll & browser zoom.
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const pinchController = createDesktopPinchController({
      onEmit: (sample) => {
        if (readOnlyRef.current) return;
        const coords =
          sample.nx !== undefined && sample.ny !== undefined
            ? { nx: sample.nx, ny: sample.ny }
            : lastCoordsRef.current
              ? { nx: lastCoordsRef.current.nx, ny: lastCoordsRef.current.ny }
              : undefined;
        sendInput({
          kind: 'gesture',
          gesture: 'pinch',
          scale: sample.scale,
          phase: sample.phase,
          ...(coords ?? {}),
        });
      },
    });
    pinchControllerRef.current = pinchController;

    let safariLocalScale = 1.0;

    type SafariGestureEvent = Event & {
      scale?: number;
      clientX?: number;
      clientY?: number;
    };

    const resolveGestureCoords = (e: SafariGestureEvent): { nx: number; ny: number } | undefined => {
      if (typeof e.clientX === 'number' && typeof e.clientY === 'number') {
        const pt = mapClientPoint(e.clientX, e.clientY, true);
        if (pt) return { nx: pt.nx, ny: pt.ny };
      }
      return lastCoordsRef.current ? { nx: lastCoordsRef.current.nx, ny: lastCoordsRef.current.ny } : undefined;
    };

    const onNativeWheel = (e: WheelEvent) => {
      if (!openRef.current) return;
      e.preventDefault();
      const action = classifyWheelAction({
        ctrlKey: e.ctrlKey,
        physicalCtrlHeld: physicalCtrlHeldRef.current,
        altKey: e.altKey,
        metaKey: e.metaKey,
        deltaMode: e.deltaMode,
        gestureMode: gestureModeRef.current,
      });
      if (action === 'viewport_zoom') {
        pinchController.end('ended');
        const curVp = viewportRef?.current;
        const boxRect = viewportContainerRef?.current?.getBoundingClientRect();
        if (curVp && boxRect && boxRect.width > 0 && boxRect.height > 0) {
          const factor = computeWheelZoomFactor(e.deltaY);
          const anchorX = e.clientX - boxRect.left;
          const anchorY = e.clientY - boxRect.top;
          const nextVp = applyViewportZoom(curVp, factor, anchorX, anchorY, 0, 0, boxRect.width, boxRect.height);
          viewportRef.current = nextVp;
          onViewportChangeRef.current?.(nextVp);
        }
        return;
      }
      if (action === 'remote_pinch') {
        if (readOnlyRef.current) return;
        const pt = mapClientPoint(e.clientX, e.clientY, true) ?? lastCoordsRef.current;
        pinchController.handleWheelPinch(e.deltaY, pt ? { nx: pt.nx, ny: pt.ny } : undefined);
        return;
      }
      pinchController.end('ended');
      if (readOnlyRef.current) return;
      const normalized = classifyAndNormalizeWheel(e as WheelEvent & WheelEventLike);
      if (!normalized) return;
      const ptNow = mapClientPoint(e.clientX, e.clientY, true) ?? lastCoordsRef.current;
      if (normalized.immediate) {
        if (wheelTimerRef.current !== null) {
          window.clearTimeout(wheelTimerRef.current);
          wheelTimerRef.current = null;
        }
        const { dx: pendingDx, dy: pendingDy } = wheelAccRef.current;
        wheelAccRef.current = { dx: 0, dy: 0 };
        if (pendingDx || pendingDy) {
          const pendingPt = wheelCoordsRef.current;
          const pendingMods = wheelModsRef.current;
          sendInput({
            kind: 'wheel',
            dx: pendingDx,
            dy: pendingDy,
            scrollUnit: 'pixel',
            ...(pendingPt ? { nx: pendingPt.nx, ny: pendingPt.ny, x: pendingPt.x, y: pendingPt.y } : {}),
            ...(pendingMods.shift ? { shift: true } : {}),
            ...(pendingMods.ctrl ? { ctrl: true } : {}),
            ...(pendingMods.alt ? { alt: true } : {}),
            ...(pendingMods.meta ? { meta: true } : {}),
          });
        }
        sendInput({
          kind: 'wheel',
          dx: normalized.dx,
          dy: normalized.dy,
          scrollUnit: normalized.scrollUnit,
          ...(ptNow ? { nx: ptNow.nx, ny: ptNow.ny, x: ptNow.x, y: ptNow.y } : {}),
          ...(normalized.shift ? { shift: true } : {}),
          ...(normalized.ctrl ? { ctrl: true } : {}),
          ...(normalized.alt ? { alt: true } : {}),
          ...(normalized.meta ? { meta: true } : {}),
        });
        return;
      }
      wheelAccRef.current.dx += normalized.dx;
      wheelAccRef.current.dy += normalized.dy;
      wheelCoordsRef.current = ptNow;
      wheelModsRef.current = {
        shift: normalized.shift,
        ctrl: normalized.ctrl,
        alt: normalized.alt,
        meta: normalized.meta,
      };
      if (!wheelTimerRef.current) {
        wheelTimerRef.current = window.setTimeout(() => {
          wheelTimerRef.current = null;
          const { dx: accDx, dy: accDy } = wheelAccRef.current;
          wheelAccRef.current = { dx: 0, dy: 0 };
          const pt = wheelCoordsRef.current;
          const mods = wheelModsRef.current;
          if (accDx || accDy) {
            sendInput({
              kind: 'wheel',
              dx: accDx,
              dy: accDy,
              scrollUnit: 'pixel',
              ...(pt ? { nx: pt.nx, ny: pt.ny, x: pt.x, y: pt.y } : {}),
              ...(mods.shift ? { shift: true } : {}),
              ...(mods.ctrl ? { ctrl: true } : {}),
              ...(mods.alt ? { alt: true } : {}),
              ...(mods.meta ? { meta: true } : {}),
            });
          }
        }, WHEEL_FLUSH_INTERVAL_MS);
      }
    };

    const handleSafariGestureEvent = (phase: 'began' | 'changed' | 'ended', rawEvent: Event) => {
      if (!openRef.current) return;
      rawEvent.preventDefault();
      const e = rawEvent as SafariGestureEvent;
      const scale = typeof e.scale === 'number' && Number.isFinite(e.scale) && e.scale > 0 ? e.scale : 1.0;
      if (gestureModeRef.current === 'remote_gestures') {
        if (readOnlyRef.current) return;
        pinchController.handleSafariGesture(phase, scale, resolveGestureCoords(e));
        return;
      }
      pinchController.end('ended');
      const curVp = viewportRef?.current;
      const boxRect = viewportContainerRef?.current?.getBoundingClientRect();
      if (!curVp || !boxRect || boxRect.width <= 0 || boxRect.height <= 0) return;
      if (phase === 'began') {
        safariLocalScale = scale;
        return;
      }
      if (phase === 'ended') {
        safariLocalScale = 1.0;
        const snapped = snapViewportAfterGesture(curVp, boxRect.width, boxRect.height);
        viewportRef.current = snapped;
        onViewportChangeRef.current?.(snapped);
        return;
      }
      const prev = safariLocalScale > 0 ? safariLocalScale : 1.0;
      const factor = Math.max(0.1, Math.min(10.0, scale / prev));
      safariLocalScale = scale;
      const anchorX = typeof e.clientX === 'number' ? e.clientX - boxRect.left : boxRect.width / 2;
      const anchorY = typeof e.clientY === 'number' ? e.clientY - boxRect.top : boxRect.height / 2;
      const nextVp = applyViewportZoom(curVp, factor, anchorX, anchorY, 0, 0, boxRect.width, boxRect.height);
      viewportRef.current = nextVp;
      onViewportChangeRef.current?.(nextVp);
    };
    const onGestureStart = (e: Event) => handleSafariGestureEvent('began', e);
    const onGestureChange = (e: Event) => handleSafariGestureEvent('changed', e);
    const onGestureEnd = (e: Event) => handleSafariGestureEvent('ended', e);

    canvas.addEventListener('wheel', onNativeWheel, { passive: false });
    canvas.addEventListener('gesturestart', onGestureStart, { passive: false });
    canvas.addEventListener('gesturechange', onGestureChange, { passive: false });
    canvas.addEventListener('gestureend', onGestureEnd, { passive: false });
    return () => {
      canvas.removeEventListener('wheel', onNativeWheel);
      canvas.removeEventListener('gesturestart', onGestureStart);
      canvas.removeEventListener('gesturechange', onGestureChange);
      canvas.removeEventListener('gestureend', onGestureEnd);
      pinchController.dispose();
      if (pinchControllerRef.current === pinchController) {
        pinchControllerRef.current = null;
      }
    };
  }, [canvasRef, mapClientPoint, openRef, sendInput, viewportContainerRef, viewportRef, wheelAccRef, wheelTimerRef]);

  const computeClickCount = (clientX: number, clientY: number, button: DesktopMouseButton): number => {
    const res = computeNextClickCount(lastDownMetaRef.current, {
      at: performance.now(),
      x: clientX,
      y: clientY,
      button,
    });
    lastDownMetaRef.current = res.meta;
    return res.count;
  };

  const flushTouchWheel = useCallback(
    (now: number) => {
      const acc = touchWheelAccRef.current;
      const dx = acc.dx;
      const dy = acc.dy;
      const midX = acc.midX;
      const midY = acc.midY;
      acc.dx = 0;
      acc.dy = 0;
      if (readOnlyRef.current) return;
      const delta = computeTwoFingerWheelDelta(dx, dy);
      if (Math.abs(delta.dx) < 0.5 && Math.abs(delta.dy) < 0.5) return;
      acc.lastSentAt = now;
      const pt = mapClientPoint(midX, midY, true) ?? lastCoordsRef.current;
      sendInput({ kind: 'wheel', dx: delta.dx, dy: delta.dy, scrollUnit: 'pixel', ...(pt ? { nx: pt.nx, ny: pt.ny, x: pt.x, y: pt.y } : {}) });
    },
    [mapClientPoint, sendInput]
  );

  const focusDesktopInput = useCallback(
    (fallbackEl: HTMLElement | null) => {
      const ime = imeInputRef?.current;
      if (ime) {
        ime.focus({ preventScroll: true });
        return;
      }
      fallbackEl?.focus({ preventScroll: true });
    },
    [imeInputRef]
  );

  const handleCompositionStart = useCallback(() => {
    if (readOnlyRef.current) return;
    composingRef.current = true;
  }, []);

  const handleCompositionEnd = useCallback(
    (e: React.CompositionEvent<HTMLElement>) => {
      composingRef.current = false;
      if (readOnlyRef.current) return;
      if (e.data) {
        sendInput({ kind: 'text', text: e.data });
      }
      if (e.currentTarget instanceof HTMLTextAreaElement || e.currentTarget instanceof HTMLInputElement) {
        e.currentTarget.value = '';
      }
    },
    [sendInput]
  );

  const handleImeInput = useCallback(
    (e: React.FormEvent<HTMLTextAreaElement>) => {
      if (readOnlyRef.current || composingRef.current) return;
      const el = e.currentTarget;
      const val = el.value;
      if (!val) return;
      el.value = '';
      const native = e.nativeEvent as InputEvent;
      if (native?.inputType === 'insertText' || native?.inputType === 'insertFromComposition') {
        sendInput({ kind: 'text', text: val });
      }
    },
    [sendInput]
  );

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLElement>) => {
      if (e.code === 'ControlLeft' || e.code === 'ControlRight' || e.key === 'Control') {
        physicalCtrlHeldRef.current = true;
      }
      if (readOnlyRef.current) return;
      if (composingRef.current || e.nativeEvent.isComposing || e.key === 'Process' || e.keyCode === 229) {
        return;
      }
      const isModifierKey = ['Meta', 'Control', 'Alt', 'Shift'].includes(e.key);
      if (e.repeat && isModifierKey) {
        return;
      }
      const spaceAction = resolveRemoteSpaceShortcut(e);
      if (spaceAction) {
        e.preventDefault();
        e.stopPropagation();
        suppressedKeyUpCodesRef.current.add(e.code);
        sendInput(buildRemoteGestureEvent(spaceAction));
        return;
      }
      if (controlRef.current.connectedRef.current) {
        const clientMac = isClientMac();
        if (
          !shouldCaptureSystemShortcut(
            {
              key: e.key,
              code: e.code,
              shift: e.shiftKey,
              ctrl: e.ctrlKey,
              alt: e.altKey,
              meta: e.metaKey,
            },
            captureShortcutsRef.current,
            clientMac
          )
        ) {
          return;
        }
        const remotePlatform = controlRef.current.platform || '';
        const modeNow = keyMapModeRef.current;
        const suppressMeta = shouldSuppressStandaloneMeta(clientMac, remotePlatform, modeNow);
        if (e.key === 'Meta' && suppressMeta) {
          e.preventDefault();
          e.stopPropagation();
          return;
        }
        const translated = translateDesktopShortcutEvent(
          {
            kind: e.metaKey && !isModifierKey ? 'key' : 'keydown',
            key: e.key,
            code: e.code,
            shift: e.shiftKey,
            ctrl: e.ctrlKey,
            alt: e.altKey,
            meta: e.metaKey,
          },
          clientMac,
          remotePlatform,
          modeNow
        );
        const remoteIsMac = remotePlatform.toLowerCase().includes('darwin');
        const primaryMod = remoteIsMac
          ? Boolean(translated.meta) && !translated.ctrl && !translated.alt
          : Boolean(translated.ctrl) && !translated.meta && !translated.alt;
        const lowerKey = translated.key.toLowerCase();
        const isPaste = primaryMod && !translated.shift && (translated.code === 'KeyV' || lowerKey === 'v');
        const isCopyOrCut =
          primaryMod &&
          !translated.shift &&
          (translated.code === 'KeyC' || translated.code === 'KeyX' || lowerKey === 'c' || lowerKey === 'x');
        if (isPaste) {
          if (
            typeof navigator !== 'undefined' &&
            navigator.clipboard &&
            (typeof navigator.clipboard.read === 'function' || typeof navigator.clipboard.readText === 'function')
          ) {
            e.preventDefault();
            e.stopPropagation();
            suppressedKeyUpCodesRef.current.add(e.code);
            const evPayload: DesktopV2InputEvent = { ...translated, kind: 'key', key: 'v', code: 'KeyV' };
            void pushLocalClipboard(true).finally(() => {
              sendInput(evPayload);
            });
            return;
          }
          return;
        }
        e.preventDefault();
        e.stopPropagation();
        if (e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey && e.key.charCodeAt(0) > 127) {
          sendInput({ kind: 'text', text: e.key });
          return;
        }
        if (translated.kind === 'key' && !isModifierKey) {
          suppressedKeyUpCodesRef.current.add(e.code);
        }
        sendInput(e.repeat ? { ...translated, repeat: true } : translated);
        if (isCopyOrCut) {
          window.setTimeout(() => {
            if (controlRef.current.connectedRef.current) {
              controlRef.current.sendClipboardGet();
            }
          }, 180);
        }
        return;
      }
      if (isModifierKey) return;
      e.preventDefault();
      e.stopPropagation();
      if (e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey) {
        sendInput({ kind: 'type', text: e.key });
      } else {
        const mods = [e.metaKey && 'cmd', e.ctrlKey && 'ctrl', e.altKey && 'alt', e.shiftKey && 'shift', e.key]
          .filter(Boolean)
          .join('+');
        sendInput({ kind: 'key', key: mods, code: e.code });
      }
    },
    [isClientMac, sendInput]
  );

  const handleKeyUp = useCallback(
    (e: React.KeyboardEvent<HTMLElement>) => {
      if (e.code === 'ControlLeft' || e.code === 'ControlRight' || e.key === 'Control') {
        physicalCtrlHeldRef.current = false;
      }
      if (readOnlyRef.current) return;
      if (composingRef.current || e.nativeEvent.isComposing || e.key === 'Process' || e.keyCode === 229) {
        return;
      }
      if (controlRef.current.connectedRef.current) {
        const clientMac = isClientMac();
        if (
          !shouldCaptureSystemShortcut(
            {
              key: e.key,
              code: e.code,
              shift: e.shiftKey,
              ctrl: e.ctrlKey,
              alt: e.altKey,
              meta: e.metaKey,
            },
            captureShortcutsRef.current,
            clientMac
          )
        ) {
          return;
        }
        const remotePlatform = controlRef.current.platform || '';
        const modeNow = keyMapModeRef.current;
        if (e.key === 'Meta' && shouldSuppressStandaloneMeta(clientMac, remotePlatform, modeNow)) {
          e.preventDefault();
          e.stopPropagation();
          return;
        }
        if (e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey && e.key.charCodeAt(0) > 127) {
          return;
        }
        const isModifierKey = ['Meta', 'Control', 'Alt', 'Shift'].includes(e.key);
        if (suppressedKeyUpCodesRef.current.delete(e.code) || (e.metaKey && !isModifierKey)) {
          e.preventDefault();
          e.stopPropagation();
          return;
        }
        e.preventDefault();
        e.stopPropagation();
        const translatedUp = translateDesktopShortcutEvent(
          {
            kind: 'keyup',
            key: e.key,
            code: e.code,
            shift: e.shiftKey,
            ctrl: e.ctrlKey,
            alt: e.altKey,
            meta: e.metaKey,
          },
          clientMac,
          remotePlatform,
          modeNow
        );
        sendInput(translatedUp);
      }
    },
    [isClientMac, sendInput]
  );

  const handlePaste = useCallback(
    (e: React.ClipboardEvent<HTMLElement>) => {
      if (readOnlyRef.current) return;
      e.preventDefault();
      const items = e.clipboardData?.items;
      if (items) {
        for (let i = 0; i < items.length; i++) {
          const item = items[i];
          if (item.type && item.type.startsWith('image/')) {
            const file = item.getAsFile();
            if (file) {
              const remoteIsMac = (controlRef.current.platform || '').toLowerCase().includes('darwin');
              void blobToBase64(file)
                .then((imageBase64) => {
                  if (imageBase64) {
                    controlRef.current.sendClipboardSet({ mime: 'image/png', imageBase64 });
                    sendInput(buildRemoteQuickShortcut('paste', remoteIsMac));
                  }
                })
                .catch(() => {});
              return;
            }
          }
        }
      }
      const txt = e.clipboardData?.getData('text/plain');
      if (txt) {
        lastSyncedClipboardRef.current = txt;
        controlRef.current.sendClipboardSet(txt);
        sendInput({ kind: 'text', text: txt });
        return;
      }
      const remoteIsMac = (controlRef.current.platform || '').toLowerCase().includes('darwin');
      sendInput(buildRemoteQuickShortcut('paste', remoteIsMac));
    },
    [sendInput]
  );

  const handleFocus = useCallback(() => {
    syncLocalClipboardToRemote(false);
  }, [syncLocalClipboardToRemote]);

  const handleBlur = useCallback(() => {
    composingRef.current = false;
    suppressedKeyUpCodesRef.current.clear();
    releaseAllInputs();
  }, [releaseAllInputs]);

  const imeHandlers = {
    onCompositionStart: handleCompositionStart,
    onCompositionEnd: handleCompositionEnd,
    onInput: handleImeInput,
    onKeyDown: handleKeyDown,
    onKeyUp: handleKeyUp,
    onPaste: handlePaste,
    onFocus: handleFocus,
    onBlur: handleBlur,
  };

  const mediaHandlers = {
    onDragStart: (e: React.DragEvent<HTMLElement>) => {
      e.preventDefault();
    },
    onAuxClick: (e: React.MouseEvent<HTMLElement>) => {
      e.preventDefault();
    },
    onPointerEnter: () => {
      cachedCanvasRectRef.current = null;
    },
    onPointerDown: (e: React.PointerEvent<HTMLElement>) => {
      cachedCanvasRectRef.current = null;
      if (e.pointerType === 'touch') {
        e.preventDefault();
        try {
          e.currentTarget.setPointerCapture(e.pointerId);
        } catch {}
        touchPointsRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
        if (touchPointsRef.current.size >= 2) {
          clearLongPressTimer();
          if (touchModeRef.current === 'single_drag') {
            releaseHeldButtons(e.clientX, e.clientY, 'left');
          }
          const pts = Array.from(touchPointsRef.current.values());
          const midX = (pts[0].x + pts[1].x) / 2;
          const midY = (pts[0].y + pts[1].y) / 2;
          const dist = Math.max(1, Math.hypot(pts[1].x - pts[0].x, pts[1].y - pts[0].y));
          if (touchModeRef.current === 'pinch' || touchModeRef.current === 'scroll') {
            if (twoFingerRef.current) {
              twoFingerRef.current.lastMidX = midX;
              twoFingerRef.current.lastMidY = midY;
              twoFingerRef.current.lastDist = dist;
            }
          } else {
            touchModeRef.current = 'two_pending';
            twoFingerRef.current = {
              startMidX: midX,
              startMidY: midY,
              startDist: dist,
              lastMidX: midX,
              lastMidY: midY,
              lastDist: dist,
              startTime: performance.now(),
            };
          }
          return;
        }
        if (!readOnlyRef.current) {
          e.currentTarget.focus({ preventScroll: true });
        }
        const now = performance.now();
        const isTapDragCandidate = isTapAndDragStart(lastTouchTapRef.current, e.clientX, e.clientY, now);
        touchModeRef.current = 'single_pending';
        touchStartPosRef.current = {
          x: e.clientX,
          y: e.clientY,
          lastX: e.clientX,
          lastY: e.clientY,
          isTapDragCandidate,
          longPressArmed: false,
        };
        clearLongPressTimer();
        if (!readOnlyRef.current && !isTapDragCandidate) {
          longPressTimerRef.current = window.setTimeout(() => {
            longPressTimerRef.current = null;
            if (touchPointsRef.current.size !== 1 || touchModeRef.current !== 'single_pending') return;
            if (!touchStartPosRef.current) return;
            touchStartPosRef.current.longPressArmed = true;
            try {
              navigator.vibrate?.(15);
            } catch {}
          }, LONG_PRESS_DRAG_DELAY_MS || LONG_PRESS_RIGHT_CLICK_DELAY_MS);
        }
        return;
      }

      if (!e.isPrimary) return;
      pinchControllerRef.current?.end('ended');
      const button = mapPointerButton(e.button);
      if (panModeRef.current && button === 'left' && viewportRef?.current && isViewportZoomed(viewportRef.current)) {
        e.preventDefault();
        stopEdgePan();
        try {
          e.currentTarget.setPointerCapture(e.pointerId);
        } catch {}
        mousePanRef.current = { pointerId: e.pointerId, lastX: e.clientX, lastY: e.clientY };
        return;
      }
      if (readOnlyRef.current) {
        onReadOnlyTapRef.current?.();
        return;
      }
      focusDesktopInput(e.currentTarget);
      e.preventDefault();
      try {
        e.currentTarget.setPointerCapture(e.pointerId);
      } catch {}
      const clickCount = computeClickCount(e.clientX, e.clientY, button);
      const stylus = extractPointerStylusFields(e);
      const isLocked = pointerLockedRef.current || (typeof document !== 'undefined' && document.pointerLockElement === canvasRef.current);
      const p = mapClientPoint(e.clientX, e.clientY, isLocked) ?? (isLocked ? lastCoordsRef.current : null);
      if (!p && !isLocked) return;
      activePointersRef.current.set(e.pointerId, button);
      pressedButtonsRef.current.add(button);
      heldClickCountRef.current.set(button, clickCount);
      if (p) {
        downPointRef.current.set(button, { clientX: e.clientX, clientY: e.clientY, pt: p });
        lastCoordsRef.current = p;
      }
      if (hasLiveRealtimeChannel()) {
        sendInput({
          kind: 'down',
          ...(isLocked ? { relative: true } : {}),
          ...(p ? { nx: p.nx, ny: p.ny, x: p.x, y: p.y } : {}),
          button,
          clickCount,
          ...stylus,
        });
      }
    },
    onPointerMove: (e: React.PointerEvent<HTMLElement>) => {
      if (e.pointerType === 'touch') {
        if (!touchPointsRef.current.has(e.pointerId)) return;
        touchPointsRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
        const now = performance.now();
        const boxRect = viewportContainerRef?.current?.getBoundingClientRect();
        const boxW = boxRect?.width ?? 0;
        const boxH = boxRect?.height ?? 0;
        const curVp = viewportRef?.current;
        if (touchPointsRef.current.size >= 2 && twoFingerRef.current) {
          const tf = twoFingerRef.current;
          const pts = Array.from(touchPointsRef.current.values());
          const midX = (pts[0].x + pts[1].x) / 2;
          const midY = (pts[0].y + pts[1].y) / 2;
          const dist = Math.max(1, Math.hypot(pts[1].x - pts[0].x, pts[1].y - pts[0].y));
          const panDx = midX - tf.lastMidX;
          const panDy = midY - tf.lastMidY;
          const anchorX = boxRect ? tf.lastMidX - boxRect.left : 0;
          const anchorY = boxRect ? tf.lastMidY - boxRect.top : 0;
          if (touchModeRef.current === 'two_pending') {
            const distDelta = Math.abs(dist - tf.startDist);
            const panTotal = Math.hypot(midX - tf.startMidX, midY - tf.startMidY);
            const kind = classifyTwoFingerGesture(distDelta, panTotal);
            if (kind === 'pinch') {
              touchModeRef.current = 'pinch';
              const scaleFactor = dist / Math.max(1, tf.lastDist);
              if (gestureModeRef.current === 'remote_gestures') {
                if (!readOnlyRef.current) {
                  const pt = mapClientPoint(midX, midY, true) ?? lastCoordsRef.current;
                  sendInput({
                    kind: 'gesture',
                    gesture: 'pinch',
                    scale: scaleFactor,
                    phase: 'began',
                    ...(pt ? { nx: pt.nx, ny: pt.ny, x: pt.x, y: pt.y } : {}),
                  });
                }
              } else if (curVp && boxW > 0 && boxH > 0) {
                const nextVp = applyViewportZoom(curVp, scaleFactor, anchorX, anchorY, panDx, panDy, boxW, boxH);
                viewportRef.current = nextVp;
                onViewportChangeRef.current?.(nextVp);
              }
            } else if (kind === 'scroll') {
              touchModeRef.current = 'scroll';
              const acc = touchWheelAccRef.current;
              acc.dx += panDx;
              acc.dy += panDy;
              acc.midX = midX;
              acc.midY = midY;
              if (now - acc.lastSentAt >= 24) {
                flushTouchWheel(now);
              }
            }
          } else if (touchModeRef.current === 'pinch') {
            const scaleFactor = dist / Math.max(1, tf.lastDist);
            if (gestureModeRef.current === 'remote_gestures') {
              if (!readOnlyRef.current) {
                const pt = mapClientPoint(midX, midY, true) ?? lastCoordsRef.current;
                sendInput({
                  kind: 'gesture',
                  gesture: 'pinch',
                  scale: scaleFactor,
                  phase: 'changed',
                  ...(pt ? { nx: pt.nx, ny: pt.ny, x: pt.x, y: pt.y } : {}),
                });
              }
            } else if (curVp && boxW > 0 && boxH > 0) {
              const nextVp = applyViewportZoom(curVp, scaleFactor, anchorX, anchorY, panDx, panDy, boxW, boxH);
              viewportRef.current = nextVp;
              onViewportChangeRef.current?.(nextVp);
            }
          } else if (touchModeRef.current === 'scroll') {
            const acc = touchWheelAccRef.current;
            acc.dx += panDx;
            acc.dy += panDy;
            acc.midX = midX;
            acc.midY = midY;
            if (now - acc.lastSentAt >= 24) {
              flushTouchWheel(now);
            }
          }
          tf.lastMidX = midX;
          tf.lastMidY = midY;
          tf.lastDist = dist;
          return;
        }
        if (touchPointsRef.current.size !== 1) return;
        const startPos = touchStartPosRef.current;
        if (!startPos) return;
        const dx = e.clientX - startPos.lastX;
        const dy = e.clientY - startPos.lastY;
        startPos.lastX = e.clientX;
        startPos.lastY = e.clientY;
        if (touchModeRef.current === 'single_pending') {
          const moveThreshold = startPos.longPressArmed ? 6 : 10;
          if (Math.hypot(e.clientX - startPos.x, e.clientY - startPos.y) < moveThreshold) return;
          clearLongPressTimer();
          const action = classifySingleFingerDirectMove(
            Boolean(curVp && isViewportZoomed(curVp)),
            readOnlyRef.current,
            startPos.isTapDragCandidate || startPos.longPressArmed
          );
          if (action === 'viewport_pan' && curVp && boxW > 0 && boxH > 0) {
            touchModeRef.current = 'viewport_pan';
            const nextVp = applyViewportPan(curVp, dx, dy, boxW, boxH);
            viewportRef.current = nextVp;
            onViewportChangeRef.current?.(nextVp);
          } else if (action === 'mouse_drag') {
            const p0 = mapClientPoint(startPos.x, startPos.y, false);
            if (!p0) {
              touchModeRef.current = 'waiting_all_up';
              return;
            }
            touchModeRef.current = 'single_drag';
            activePointersRef.current.set(e.pointerId, 'left');
            pressedButtonsRef.current.add('left');
            heldClickCountRef.current.set('left', 1);
            downPointRef.current.set('left', { clientX: startPos.x, clientY: startPos.y, pt: p0 });
            lastCoordsRef.current = p0;
            sendInput({ kind: 'down', nx: p0.nx, ny: p0.ny, x: p0.x, y: p0.y, button: 'left', clickCount: 1 });
            const pCur = mapClientPoint(e.clientX, e.clientY, true);
            if (pCur) {
              lastCoordsRef.current = pCur;
              lastMoveRef.current = now;
              sendInput({ kind: 'move', nx: pCur.nx, ny: pCur.ny, x: pCur.x, y: pCur.y, button: 'left' }, true);
            }
          } else {
            touchModeRef.current = 'waiting_all_up';
          }
          return;
        }
        if (touchModeRef.current === 'viewport_pan' && curVp && boxW > 0 && boxH > 0) {
          const nextVp = applyViewportPan(curVp, dx, dy, boxW, boxH);
          viewportRef.current = nextVp;
          onViewportChangeRef.current?.(nextVp);
          return;
        }
        if (touchModeRef.current === 'single_drag' && !readOnlyRef.current && hasLiveRealtimeChannel()) {
          const p = mapClientPoint(e.clientX, e.clientY, true);
          if (!p) return;
          lastCoordsRef.current = p;
          if (controlRef.current.connectedRef.current) {
            controlRef.current.sendControlInput(
              { kind: 'move', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button: 'left' },
              { coalesceMove: true }
            );
            return;
          }
          if (now - lastMoveRef.current < 16) return;
          lastMoveRef.current = now;
          sendInput({ kind: 'move', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button: 'left' }, true);
        }
        return;
      }

      if (mousePanRef.current && mousePanRef.current.pointerId === e.pointerId) {
        const curVp = viewportRef?.current;
        const boxRect = viewportContainerRef?.current?.getBoundingClientRect();
        if (curVp && boxRect && boxRect.width > 0 && boxRect.height > 0) {
          const dx = e.clientX - mousePanRef.current.lastX;
          const dy = e.clientY - mousePanRef.current.lastY;
          mousePanRef.current.lastX = e.clientX;
          mousePanRef.current.lastY = e.clientY;
          const nextVp = applyViewportPan(curVp, dx, dy, boxRect.width, boxRect.height);
          viewportRef.current = nextVp;
          onViewportChangeRef.current?.(nextVp);
        }
        return;
      }

      if (e.isPrimary && !pointerLockedRef.current) {
        updateEdgePanCursor(e.clientX, e.clientY);
      }

      if (readOnlyRef.current) return;
      if (!e.isPrimary) return;
      if (!hasLiveRealtimeChannel()) return;

      const stylus = extractPointerStylusFields(e);
      const isLocked =
        pointerLockedRef.current ||
        (typeof document !== 'undefined' && document.pointerLockElement === canvasRef.current);

      if (isLocked) {
        if (e.pointerType === 'mouse' && typeof e.buttons === 'number') {
          const { newlyPressed, newlyReleased } = reconcileMouseButtons(pressedButtonsRef.current, e.buttons);
          for (const btn of newlyPressed) {
            const count = computeClickCount(e.clientX, e.clientY, btn);
            pressedButtonsRef.current.add(btn);
            heldClickCountRef.current.set(btn, count);
            sendInput({ kind: 'down', relative: true, button: btn, clickCount: count, ...stylus });
          }
          for (const btn of newlyReleased) {
            const count = heldClickCountRef.current.get(btn) ?? 1;
            pressedButtonsRef.current.delete(btn);
            heldClickCountRef.current.delete(btn);
            downPointRef.current.delete(btn);
            sendInput({ kind: 'up', relative: true, button: btn, clickCount: count, ...stylus });
          }
        }
        const dragButton = getActiveDragButton(pressedButtonsRef.current);
        const relMoveEv: DesktopV2InputEvent = {
          kind: 'move',
          relative: true,
          dx: e.movementX,
          dy: e.movementY,
          ...(dragButton ? { button: dragButton } : {}),
          ...stylus,
        };
        if (controlRef.current.connectedRef.current) {
          controlRef.current.sendControlInput(relMoveEv, { coalesceMove: true });
          return;
        }
        sendInput(relMoveEv, true);
        return;
      }

      const draggingBefore = pressedButtonsRef.current.size > 0;
      const p = mapClientPoint(e.clientX, e.clientY, draggingBefore);
      if (!p) return;
      lastCoordsRef.current = p;

      // Reconcile chorded mouse buttons (W3C Pointer Events fires pointermove for secondary chorded buttons).
      if (e.pointerType === 'mouse' && typeof e.buttons === 'number') {
        const { newlyPressed, newlyReleased } = reconcileMouseButtons(pressedButtonsRef.current, e.buttons);
        for (const btn of newlyPressed) {
          const count = computeClickCount(e.clientX, e.clientY, btn);
          pressedButtonsRef.current.add(btn);
          heldClickCountRef.current.set(btn, count);
          downPointRef.current.set(btn, { clientX: e.clientX, clientY: e.clientY, pt: p });
          sendInput({ kind: 'down', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button: btn, clickCount: count, ...stylus });
        }
        for (const btn of newlyReleased) {
          const count = heldClickCountRef.current.get(btn) ?? 1;
          pressedButtonsRef.current.delete(btn);
          heldClickCountRef.current.delete(btn);
          downPointRef.current.delete(btn);
          sendInput({ kind: 'up', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button: btn, clickCount: count, ...stylus });
        }
      }

      const dragButton = getActiveDragButton(pressedButtonsRef.current);
      const moveEv: DesktopV2InputEvent = {
        kind: 'move',
        nx: p.nx,
        ny: p.ny,
        x: p.x,
        y: p.y,
        ...(dragButton ? { button: dragButton } : {}),
        ...stylus,
      };
      if (controlRef.current.connectedRef.current) {
        controlRef.current.sendControlInput(moveEv, { coalesceMove: true });
        return;
      }
      const now = performance.now();
      if (now - lastMoveRef.current < 16) return;
      lastMoveRef.current = now;
      sendInput(moveEv, true);
    },
    onPointerUp: (e: React.PointerEvent<HTMLElement>) => {
      if (e.pointerType === 'touch') {
        clearLongPressTimer();
        try {
          if (e.currentTarget.hasPointerCapture?.(e.pointerId)) {
            e.currentTarget.releasePointerCapture(e.pointerId);
          }
        } catch {}
        const prevCount = touchPointsRef.current.size;
        touchPointsRef.current.delete(e.pointerId);
        const remCount = touchPointsRef.current.size;
        const now = performance.now();
        if (prevCount >= 2) {
          const tf = twoFingerRef.current;
          if (touchModeRef.current === 'two_pending' && tf) {
            if (!readOnlyRef.current && isTwoFingerRightClickTap(now - tf.startTime)) {
              const p = mapClientPoint(tf.startMidX, tf.startMidY, false);
              if (p) {
                sendInput({ kind: 'right_click', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button: 'right', clickCount: 1 });
              }
            }
            touchModeRef.current = remCount === 0 ? 'idle' : 'waiting_all_up';
            if (remCount === 0) twoFingerRef.current = null;
          } else if (touchModeRef.current === 'pinch' && remCount < 2) {
            if (gestureModeRef.current === 'remote_gestures') {
              if (!readOnlyRef.current) {
                const pt = tf ? mapClientPoint(tf.lastMidX, tf.lastMidY, true) ?? lastCoordsRef.current : lastCoordsRef.current;
                sendInput({
                  kind: 'gesture',
                  gesture: 'pinch',
                  scale: 1,
                  phase: 'ended',
                  ...(pt ? { nx: pt.nx, ny: pt.ny, x: pt.x, y: pt.y } : {}),
                });
              }
            } else if (viewportRef?.current) {
              const boxRect = viewportContainerRef?.current?.getBoundingClientRect();
              const nextVp = snapViewportAfterGesture(viewportRef.current, boxRect?.width ?? 0, boxRect?.height ?? 0);
              viewportRef.current = nextVp;
              onViewportChangeRef.current?.(nextVp);
            }
            touchModeRef.current = remCount === 0 ? 'idle' : 'waiting_all_up';
            if (remCount === 0) twoFingerRef.current = null;
          } else if (touchModeRef.current === 'scroll' && remCount < 2) {
            flushTouchWheel(now);
            touchModeRef.current = remCount === 0 ? 'idle' : 'waiting_all_up';
            if (remCount === 0) twoFingerRef.current = null;
          } else if (remCount === 0) {
            touchModeRef.current = 'idle';
            twoFingerRef.current = null;
          }
          return;
        }
        if (remCount === 0) {
          const modeNow = touchModeRef.current;
          touchModeRef.current = 'idle';
          twoFingerRef.current = null;
          const startPos = touchStartPosRef.current;
          touchStartPosRef.current = null;
          if (modeNow === 'single_pending') {
            if (readOnlyRef.current) {
              onReadOnlyTapRef.current?.();
              return;
            }
            if (startPos) {
              const p = mapClientPoint(startPos.x, startPos.y, false);
              if (p) {
                lastCoordsRef.current = p;
                if (startPos.longPressArmed) {
                  if (classifyTouchLongPressRelease(readOnlyRef.current, false) === 'right_click') {
                    lastTouchTapRef.current = null;
                    sendInput({
                      kind: 'right_click',
                      nx: p.nx,
                      ny: p.ny,
                      x: p.x,
                      y: p.y,
                      button: 'right',
                      clickCount: 1,
                    });
                  }
                } else {
                  lastTouchTapRef.current = { at: now, x: startPos.x, y: startPos.y };
                  const clicks = computeClickCount(startPos.x, startPos.y, 'left');
                  sendInput({
                    kind: clicks === 2 ? 'double_click' : 'click',
                    nx: p.nx,
                    ny: p.ny,
                    x: p.x,
                    y: p.y,
                    button: 'left',
                    clickCount: clicks,
                  });
                }
              }
            }
          } else if (modeNow === 'single_drag') {
            activePointersRef.current.delete(e.pointerId);
            pressedButtonsRef.current.delete('left');
            const clickCount = heldClickCountRef.current.get('left') ?? 1;
            heldClickCountRef.current.delete('left');
            downPointRef.current.delete('left');
            const p = mapClientPoint(e.clientX, e.clientY, true) ?? lastCoordsRef.current;
            if (p && !readOnlyRef.current) {
              lastCoordsRef.current = p;
              sendInput({ kind: 'up', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button: 'left', clickCount });
            }
          }
        }
        return;
      }

      if (mousePanRef.current && mousePanRef.current.pointerId === e.pointerId) {
        try {
          if (e.currentTarget.hasPointerCapture?.(e.pointerId)) {
            e.currentTarget.releasePointerCapture(e.pointerId);
          }
        } catch {}
        mousePanRef.current = null;
        return;
      }

      if (readOnlyRef.current) return;
      if (!e.isPrimary) return;
      e.preventDefault();
      try {
        if (e.currentTarget.hasPointerCapture?.(e.pointerId)) {
          e.currentTarget.releasePointerCapture(e.pointerId);
        }
      } catch {}
      const stylus = extractPointerStylusFields(e);
      const isLocked =
        pointerLockedRef.current ||
        (typeof document !== 'undefined' && document.pointerLockElement === canvasRef.current);
      const trackedBtn = activePointersRef.current.get(e.pointerId);
      activePointersRef.current.delete(e.pointerId);
      const button = trackedBtn ?? mapPointerButton(e.button);
      const wasHeld = pressedButtonsRef.current.delete(button);
      const clickCount = heldClickCountRef.current.get(button) ?? lastDownMetaRef.current.count ?? 1;
      heldClickCountRef.current.delete(button);
      const downInfo = downPointRef.current.get(button);
      downPointRef.current.delete(button);
      const p = mapClientPoint(e.clientX, e.clientY, wasHeld || isLocked) ?? (wasHeld || isLocked ? lastCoordsRef.current : null);
      if (!p && !isLocked) return;
      if (p) lastCoordsRef.current = p;

      if (hasLiveRealtimeChannel()) {
        if (!isLocked && p && wasHeld && downInfo && isDragMovement(downInfo.clientX, downInfo.clientY, e.clientX, e.clientY)) {
          sendInput({ kind: 'move', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button, ...stylus }, true);
        }
        sendInput({
          kind: 'up',
          ...(isLocked ? { relative: true } : {}),
          ...(p ? { nx: p.nx, ny: p.ny, x: p.x, y: p.y } : {}),
          button,
          clickCount,
          ...stylus,
        });
        return;
      }

      if (!wasHeld || !p) return;
      if (downInfo && isDragMovement(downInfo.clientX, downInfo.clientY, e.clientX, e.clientY)) {
        sendInput({
          kind: 'down',
          nx: downInfo.pt.nx,
          ny: downInfo.pt.ny,
          x: downInfo.pt.x,
          y: downInfo.pt.y,
          button,
          clickCount,
          ...stylus,
        });
        sendInput({ kind: 'move', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button, ...stylus });
        sendInput({ kind: 'up', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button, clickCount, ...stylus });
        return;
      }
      if (button === 'right') {
        sendInput({ kind: 'right_click', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button: 'right', clickCount, ...stylus });
      } else if (button === 'left' && clickCount === 2) {
        sendInput({ kind: 'double_click', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button: 'left', clickCount: 2, ...stylus });
      } else {
        sendInput({ kind: 'click', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button, clickCount, ...stylus });
      }
    },
    onPointerCancel: (e: React.PointerEvent<HTMLElement>) => {
      clearLongPressTimer();
      if (mousePanRef.current && mousePanRef.current.pointerId === e.pointerId) {
        mousePanRef.current = null;
      }
      touchPointsRef.current.delete(e.pointerId);
      if (touchPointsRef.current.size === 0) {
        touchModeRef.current = 'idle';
        twoFingerRef.current = null;
        touchStartPosRef.current = null;
        touchWheelAccRef.current.dx = 0;
        touchWheelAccRef.current.dy = 0;
      }
      const trackedBtn = activePointersRef.current.get(e.pointerId);
      activePointersRef.current.delete(e.pointerId);
      releaseHeldButtons(e.clientX, e.clientY, trackedBtn);
    },
    onLostPointerCapture: (e: React.PointerEvent<HTMLElement>) => {
      if (mousePanRef.current && mousePanRef.current.pointerId === e.pointerId) {
        mousePanRef.current = null;
      }
      const trackedBtn = activePointersRef.current.get(e.pointerId);
      if (trackedBtn && (e.pointerType === 'touch' || e.buttons === 0)) {
        activePointersRef.current.delete(e.pointerId);
        releaseHeldButtons(e.clientX, e.clientY, trackedBtn);
      }
    },
    onPointerLeave: () => {
      stopEdgePan();
    },
    onFocus: handleFocus,
    onBlur: handleBlur,
    onContextMenu: (e: React.MouseEvent<HTMLElement>) => {
      e.preventDefault();
    },
    onCompositionStart: handleCompositionStart,
    onCompositionEnd: handleCompositionEnd,
    onKeyDown: handleKeyDown,
    onKeyUp: handleKeyUp,
    onPaste: handlePaste,
  };

  return { sendInput, pushLocalClipboard, releaseAllInputs, releaseStuckKeys, mediaHandlers, imeHandlers };
}
