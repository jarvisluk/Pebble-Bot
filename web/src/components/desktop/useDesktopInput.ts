import { useCallback, useEffect, useRef } from 'react';
import type React from 'react';
import type { DesktopFrame, DesktopHostStatus, DesktopWindow } from '../../types';
import { api, APIError } from '../../lib/api';
import type { DesktopDisplayMetrics, DesktopV2InputEvent } from './desktopV2Protocol';
import {
  applyViewportPan,
  applyViewportZoom,
  isViewportZoomed,
  snapViewportAfterGesture,
  type DesktopViewportState,
} from './desktopInteraction';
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
  frameRef: React.MutableRefObject<DesktopFrame | null>;
  hostStatusRef: React.MutableRefObject<DesktopHostStatus | null>;
  lastMoveRef: React.MutableRefObject<number>;
  wheelAccRef: React.MutableRefObject<{ dx: number; dy: number }>;
  wheelTimerRef: React.MutableRefObject<number | null>;
  control: DesktopControlHandle;
  isV2ControlActive: boolean;
  readOnly?: boolean;
  viewportContainerRef?: React.RefObject<HTMLDivElement | null>;
  viewportRef?: React.MutableRefObject<DesktopViewportState>;
  onViewportChange?: (next: DesktopViewportState) => void;
}

function clamp01(v: number): number {
  if (!Number.isFinite(v)) return 0;
  return Math.max(0, Math.min(1, v));
}

function btnName(b: number): 'left' | 'right' | 'middle' {
  return b === 2 ? 'right' : b === 1 ? 'middle' : 'left';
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
    frameRef,
    hostStatusRef,
    lastMoveRef,
    wheelAccRef,
    wheelTimerRef,
    control,
    isV2ControlActive,
    readOnly = false,
    viewportContainerRef,
    viewportRef,
    onViewportChange,
  } = opts;

  const pressedButtonsRef = useRef<Set<'left' | 'right' | 'middle'>>(new Set());
  const activePointersRef = useRef<Map<number, 'left' | 'right' | 'middle'>>(new Map());
  const touchPointsRef = useRef<Map<number, { x: number; y: number }>>(new Map());
  const twoFingerRef = useRef<{
    active: boolean;
    mode: 'pending' | 'pinch' | 'scroll';
    startMidX: number;
    startMidY: number;
    startDist: number;
    lastMidX: number;
    lastMidY: number;
    lastDist: number;
    startTime: number;
  } | null>(null);
  const longPressTimerRef = useRef<number | null>(null);
  const longPressFiredRef = useRef(false);
  const touchStartPosRef = useRef<{ x: number; y: number } | null>(null);
  const lastCoordsRef = useRef<MappedDesktopPoint | null>(null);
  const wheelCoordsRef = useRef<MappedDesktopPoint | null>(null);
  const composingRef = useRef(false);
  const lastDownMetaRef = useRef<{
    at: number;
    x: number;
    y: number;
    button: 'left' | 'right' | 'middle';
    count: number;
  }>({ at: 0, x: 0, y: 0, button: 'left', count: 0 });
  const controlRef = useRef(control);
  controlRef.current = control;
  const readOnlyRef = useRef(readOnly);
  readOnlyRef.current = readOnly;
  const onViewportChangeRef = useRef(onViewportChange);
  onViewportChangeRef.current = onViewportChange;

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
      const winApp =
        windowsRef.current.find((w) => w.id === selectedWindowIdRef.current)?.app || '';
      if (modeRef.current === 'ws-h264' && ws && ws.readyState === WebSocket.OPEN) {
        if (ephemeral && ws.bufferedAmount > 65536) return;
        try {
          ws.send(
            JSON.stringify({
              type: 'input',
              event: { windowId: selectedWindowIdRef.current, app: winApp, ...ev },
            })
          );
        } catch {}
        return;
      }

      if (ephemeral) return;

      api('/api/desktop/input', {
        method: 'POST',
        body: {
          target: targetRef.current,
          windowId: selectedWindowIdRef.current,
          app: winApp,
          ...ev,
        },
      }).catch((err) => {
        if (err instanceof APIError && err.code === 'control_held') {
          const payload =
            err.payload && typeof err.payload === 'object' && !Array.isArray(err.payload)
              ? (err.payload as Record<string, unknown>)
              : null;
          controlRef.current.reportInputError({
            code: err.code,
            message: err.message,
            ownerClientId:
              typeof payload?.ownerClientId === 'string' ? payload.ownerClientId : undefined,
            ownerClientName:
              typeof payload?.ownerClientName === 'string' ? payload.ownerClientName : undefined,
          });
        }
      });
    },
    [modeRef, openRef, selectedWindowIdRef, targetRef, windowsRef, wsRef]
  );

  const resolveLogicalBounds = useCallback((): { x: number; y: number; w: number; h: number } => {
    const dm: DesktopDisplayMetrics | null = controlRef.current.displayMetricsRef.current;
    if (dm && dm.logicalWidth > 0 && dm.logicalHeight > 0) {
      return {
        x: dm.logicalX || 0,
        y: dm.logicalY || 0,
        w: dm.logicalWidth,
        h: dm.logicalHeight,
      };
    }
    const f = frameRef.current;
    if (f && (f.logicalWidth || 0) > 0 && (f.logicalHeight || 0) > 0) {
      return {
        x: f.logicalX || 0,
        y: f.logicalY || 0,
        w: f.logicalWidth || 1440,
        h: f.logicalHeight || 900,
      };
    }
    const s = hostStatusRef.current;
    if (s && (s.logicalWidth || 0) > 0 && (s.logicalHeight || 0) > 0) {
      return {
        x: s.logicalX || 0,
        y: s.logicalY || 0,
        w: s.logicalWidth || 1440,
        h: s.logicalHeight || 900,
      };
    }
    return { x: 0, y: 0, w: 1440, h: 900 };
  }, [frameRef, hostStatusRef]);

  const mapClientPoint = useCallback(
    (clientX: number, clientY: number, clamp = false): MappedDesktopPoint | null => {
      const el = canvasRef.current;
      if (!el) return null;
      const r = el.getBoundingClientRect();
      if (!r.width || !r.height) return null;

      const dm = controlRef.current.displayMetricsRef.current;
      const mw =
        frameRef.current?.imageWidth ||
        el.width ||
        dm?.pixelWidth ||
        dm?.logicalWidth ||
        0;
      const mh =
        frameRef.current?.imageHeight ||
        el.height ||
        dm?.pixelHeight ||
        dm?.logicalHeight ||
        0;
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
      return {
        nx,
        ny,
        x: b.x + nx * b.w,
        y: b.y + ny * b.h,
      };
    },
    [canvasRef, frameRef, resolveLogicalBounds]
  );

  const releaseHeldButtons = useCallback(
    (
      clientX?: number,
      clientY?: number,
      specificButton?: 'left' | 'right' | 'middle'
    ) => {
      const held = pressedButtonsRef.current;
      if (held.size === 0) return;
      const buttons =
        specificButton !== undefined
          ? held.has(specificButton)
            ? [specificButton]
            : []
          : Array.from(held);
      if (buttons.length === 0) return;
      for (const b of buttons) held.delete(b);
      if (specificButton === undefined) {
        activePointersRef.current.clear();
      }
      if (!hasLiveRealtimeChannel()) return;
      const p =
        (clientX !== undefined && clientY !== undefined
          ? mapClientPoint(clientX, clientY, true)
          : null) ?? lastCoordsRef.current;
      if (!p) return;
      lastCoordsRef.current = p;
      for (const button of buttons) {
        sendInput({ kind: 'up', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button });
      }
    },
    [hasLiveRealtimeChannel, mapClientPoint, sendInput]
  );

  const releaseAllInputs = useCallback(() => {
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
  }, [modeRef, releaseHeldButtons, wsRef]);

  useEffect(() => {
    const realtimeReady = isV2ControlActive || mode === 'ws-h264';
    if (!realtimeReady) {
      pressedButtonsRef.current.clear();
      activePointersRef.current.clear();
      return;
    }
    const onWindowPointerUp = (e: PointerEvent) => {
      const tracked = activePointersRef.current.get(e.pointerId);
      if (tracked) {
        activePointersRef.current.delete(e.pointerId);
        releaseHeldButtons(e.clientX, e.clientY, tracked);
      } else if (pressedButtonsRef.current.size > 0) {
        releaseHeldButtons(e.clientX, e.clientY, btnName(e.button));
      }
    };
    const onWindowPointerCancel = (e: PointerEvent) => {
      activePointersRef.current.delete(e.pointerId);
      releaseHeldButtons(e.clientX, e.clientY);
    };
    const onWindowBlur = () => {
      releaseAllInputs();
    };
    const onVisibility = () => {
      if (document.hidden) releaseAllInputs();
    };
    window.addEventListener('pointerup', onWindowPointerUp);
    window.addEventListener('pointercancel', onWindowPointerCancel);
    window.addEventListener('blur', onWindowBlur);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.removeEventListener('pointerup', onWindowPointerUp);
      window.removeEventListener('pointercancel', onWindowPointerCancel);
      window.removeEventListener('blur', onWindowBlur);
      document.removeEventListener('visibilitychange', onVisibility);
      releaseHeldButtons();
    };
  }, [isV2ControlActive, mode, releaseAllInputs, releaseHeldButtons]);

  const computeClickCount = (
    clientX: number,
    clientY: number,
    button: 'left' | 'right' | 'middle'
  ): number => {
    const now = performance.now();
    const prev = lastDownMetaRef.current;
    const closeInTime = now - prev.at <= 400;
    const closeInSpace =
      Math.abs(clientX - prev.x) <= 12 && Math.abs(clientY - prev.y) <= 12;
    const count =
      closeInTime && closeInSpace && prev.button === button
        ? Math.min(3, prev.count + 1)
        : 1;
    lastDownMetaRef.current = { at: now, x: clientX, y: clientY, button, count };
    return count;
  };

  const mediaHandlers = {
    onPointerDown: (e: React.PointerEvent<HTMLElement>) => {
      if (readOnlyRef.current) return;
      if (e.pointerType === 'touch') {
        e.preventDefault();
        touchPointsRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
        if (touchPointsRef.current.size >= 2) {
          clearLongPressTimer();
          releaseHeldButtons(e.clientX, e.clientY);
          const pts = Array.from(touchPointsRef.current.values());
          const midX = (pts[0].x + pts[1].x) / 2;
          const midY = (pts[0].y + pts[1].y) / 2;
          const dist = Math.max(1, Math.hypot(pts[1].x - pts[0].x, pts[1].y - pts[0].y));
          twoFingerRef.current = {
            active: true,
            mode: 'pending',
            startMidX: midX,
            startMidY: midY,
            startDist: dist,
            lastMidX: midX,
            lastMidY: midY,
            lastDist: dist,
            startTime: performance.now(),
          };
          return;
        }
        longPressFiredRef.current = false;
        touchStartPosRef.current = { x: e.clientX, y: e.clientY };
        const p = mapClientPoint(e.clientX, e.clientY, false);
        if (!p) return;
        const startX = e.clientX;
        const startY = e.clientY;
        clearLongPressTimer();
        longPressTimerRef.current = window.setTimeout(() => {
          longPressTimerRef.current = null;
          if (touchPointsRef.current.size !== 1 || twoFingerRef.current?.active) return;
          longPressFiredRef.current = true;
          releaseHeldButtons(startX, startY);
          sendInput({ kind: 'right_click', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button: 'right', clickCount: 1 });
        }, 500);
      } else if (!e.isPrimary) {
        return;
      }

      e.currentTarget.focus({ preventScroll: true });
      e.preventDefault();
      try {
        e.currentTarget.setPointerCapture(e.pointerId);
      } catch {}

      const button: 'left' | 'right' | 'middle' =
        e.pointerType === 'touch' ? 'left' : btnName(e.button);
      const clickCount = computeClickCount(e.clientX, e.clientY, button);
      const p = mapClientPoint(e.clientX, e.clientY, false);
      if (!p) return;

      activePointersRef.current.set(e.pointerId, button);
      pressedButtonsRef.current.add(button);
      lastCoordsRef.current = p;

      if (hasLiveRealtimeChannel()) {
        sendInput({
          kind: 'down',
          nx: p.nx,
          ny: p.ny,
          x: p.x,
          y: p.y,
          button,
          clickCount,
        });
      }
    },

    onPointerMove: (e: React.PointerEvent<HTMLElement>) => {
      if (readOnlyRef.current) return;
      if (e.pointerType === 'touch' && touchPointsRef.current.has(e.pointerId)) {
        touchPointsRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
        if (touchPointsRef.current.size >= 2 && twoFingerRef.current?.active) {
          const tf = twoFingerRef.current;
          const pts = Array.from(touchPointsRef.current.values());
          const midX = (pts[0].x + pts[1].x) / 2;
          const midY = (pts[0].y + pts[1].y) / 2;
          const dist = Math.max(1, Math.hypot(pts[1].x - pts[0].x, pts[1].y - pts[0].y));
          const panDx = midX - tf.lastMidX;
          const panDy = midY - tf.lastMidY;
          const boxRect = viewportContainerRef?.current?.getBoundingClientRect();
          const boxW = boxRect?.width ?? 0;
          const boxH = boxRect?.height ?? 0;
          const anchorX = boxRect ? tf.lastMidX - boxRect.left : 0;
          const anchorY = boxRect ? tf.lastMidY - boxRect.top : 0;
          const curVp = viewportRef?.current;

          if (tf.mode === 'pending') {
            const distDelta = Math.abs(dist - tf.startDist);
            const panTotal = Math.hypot(midX - tf.startMidX, midY - tf.startMidY);
            if (distDelta >= 12 && curVp && boxW > 0 && boxH > 0) {
              tf.mode = 'pinch';
              const nextVp = applyViewportZoom(curVp, dist / Math.max(1, tf.lastDist), anchorX, anchorY, panDx, panDy, boxW, boxH);
              viewportRef.current = nextVp;
              onViewportChangeRef.current?.(nextVp);
            } else if (panTotal >= 10) {
              if (curVp && isViewportZoomed(curVp) && boxW > 0 && boxH > 0) {
                tf.mode = 'pinch';
                const nextVp = applyViewportPan(curVp, panDx, panDy, boxW, boxH);
                viewportRef.current = nextVp;
                onViewportChangeRef.current?.(nextVp);
              } else {
                tf.mode = 'scroll';
                sendInput({ kind: 'wheel', dx: panDx * 1.5, dy: panDy * 1.5 });
              }
            }
          } else if (tf.mode === 'pinch' && curVp && boxW > 0 && boxH > 0) {
            const nextVp = applyViewportZoom(curVp, dist / Math.max(1, tf.lastDist), anchorX, anchorY, panDx, panDy, boxW, boxH);
            viewportRef.current = nextVp;
            onViewportChangeRef.current?.(nextVp);
          } else if (tf.mode === 'scroll') {
            if (Math.abs(panDx) > 1.5 || Math.abs(panDy) > 1.5) {
              sendInput({ kind: 'wheel', dx: panDx * 1.5, dy: panDy * 1.5 });
            }
          }
          tf.lastMidX = midX;
          tf.lastMidY = midY;
          tf.lastDist = dist;
          return;
        }
        if (twoFingerRef.current?.active || longPressFiredRef.current) return;
        const startPos = touchStartPosRef.current;
        if (startPos && Math.hypot(e.clientX - startPos.x, e.clientY - startPos.y) >= 10) {
          clearLongPressTimer();
        }
      }
      if (!e.isPrimary) return;
      const isTouch = e.pointerType === 'touch';
      const dragging = pressedButtonsRef.current.size > 0;
      if (isTouch && !dragging) return;
      if (!hasLiveRealtimeChannel()) return;

      const p = mapClientPoint(e.clientX, e.clientY, dragging);
      if (!p) return;
      lastCoordsRef.current = p;

      if (controlRef.current.connectedRef.current) {
        controlRef.current.sendControlInput(
          { kind: 'move', nx: p.nx, ny: p.ny, x: p.x, y: p.y },
          { coalesceMove: true }
        );
        return;
      }

      const now = performance.now();
      if (now - lastMoveRef.current < 16) return;
      lastMoveRef.current = now;
      sendInput({ kind: 'move', nx: p.nx, ny: p.ny, x: p.x, y: p.y }, true);
    },

    onPointerUp: (e: React.PointerEvent<HTMLElement>) => {
      if (readOnlyRef.current) return;
      if (e.pointerType === 'touch') {
        clearLongPressTimer();
        touchPointsRef.current.delete(e.pointerId);
        if (twoFingerRef.current?.active) {
          const tf = twoFingerRef.current;
          if (touchPointsRef.current.size === 0) {
            if (tf.mode === 'pending' && performance.now() - tf.startTime <= 350) {
              const p = mapClientPoint(tf.startMidX, tf.startMidY, false);
              if (p) {
                sendInput({ kind: 'right_click', nx: p.nx, ny: p.ny, x: p.x, y: p.y, button: 'right', clickCount: 1 });
              }
            } else if (tf.mode === 'pinch' && viewportRef?.current) {
              const boxRect = viewportContainerRef?.current?.getBoundingClientRect();
              const nextVp = snapViewportAfterGesture(
                viewportRef.current,
                boxRect?.width ?? 0,
                boxRect?.height ?? 0
              );
              viewportRef.current = nextVp;
              onViewportChangeRef.current?.(nextVp);
            }
            twoFingerRef.current = null;
          }
          return;
        }
        if (longPressFiredRef.current) {
          longPressFiredRef.current = false;
          activePointersRef.current.delete(e.pointerId);
          pressedButtonsRef.current.clear();
          return;
        }
      }
      if (!e.isPrimary) return;
      e.preventDefault();
      try {
        if (e.currentTarget.hasPointerCapture?.(e.pointerId)) {
          e.currentTarget.releasePointerCapture(e.pointerId);
        }
      } catch {}

      const trackedBtn = activePointersRef.current.get(e.pointerId);
      activePointersRef.current.delete(e.pointerId);
      const button: 'left' | 'right' | 'middle' =
        trackedBtn ?? (e.pointerType === 'touch' ? 'left' : btnName(e.button));
      const wasHeld = pressedButtonsRef.current.delete(button);
      const p =
        mapClientPoint(e.clientX, e.clientY, wasHeld) ??
        (wasHeld ? lastCoordsRef.current : null);
      if (!p) return;
      lastCoordsRef.current = p;

      if (hasLiveRealtimeChannel()) {
        sendInput({
          kind: 'up',
          nx: p.nx,
          ny: p.ny,
          x: p.x,
          y: p.y,
          button,
        });
        return;
      }

      if (!wasHeld) return;
      const count = lastDownMetaRef.current.count;
      if (button === 'right') {
        sendInput({ kind: 'right_click', nx: p.nx, ny: p.ny, x: p.x, y: p.y });
      } else if (count >= 2) {
        sendInput({ kind: 'double_click', nx: p.nx, ny: p.ny, x: p.x, y: p.y });
      } else {
        sendInput({ kind: 'click', nx: p.nx, ny: p.ny, x: p.x, y: p.y });
      }
    },

    onPointerCancel: (e: React.PointerEvent<HTMLElement>) => {
      clearLongPressTimer();
      touchPointsRef.current.delete(e.pointerId);
      if (touchPointsRef.current.size === 0) {
        twoFingerRef.current = null;
      }
      const trackedBtn = activePointersRef.current.get(e.pointerId);
      activePointersRef.current.delete(e.pointerId);
      releaseHeldButtons(e.clientX, e.clientY, trackedBtn);
    },

    onLostPointerCapture: (e: React.PointerEvent<HTMLElement>) => {
      const trackedBtn = activePointersRef.current.get(e.pointerId);
      if (trackedBtn) {
        activePointersRef.current.delete(e.pointerId);
        releaseHeldButtons(e.clientX, e.clientY, trackedBtn);
      }
    },

    onBlur: () => {
      composingRef.current = false;
      releaseAllInputs();
    },

    onContextMenu: (e: React.MouseEvent<HTMLElement>) => {
      e.preventDefault();
    },

    onWheel: (e: React.WheelEvent<HTMLElement>) => {
      if (readOnlyRef.current) return;
      const scale = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 400 : 1;
      wheelAccRef.current.dx += e.deltaX * scale;
      wheelAccRef.current.dy += e.deltaY * scale;
      wheelCoordsRef.current =
        mapClientPoint(e.clientX, e.clientY, true) ?? lastCoordsRef.current;
      if (!wheelTimerRef.current) {
        wheelTimerRef.current = window.setTimeout(() => {
          wheelTimerRef.current = null;
          const { dx, dy } = wheelAccRef.current;
          wheelAccRef.current = { dx: 0, dy: 0 };
          const pt = wheelCoordsRef.current;
          if (dx || dy) {
            sendInput({
              kind: 'wheel',
              dx,
              dy,
              ...(pt ? { nx: pt.nx, ny: pt.ny, x: pt.x, y: pt.y } : {}),
            });
          }
        }, 40);
      }
    },

    onCompositionStart: () => {
      composingRef.current = true;
    },

    onCompositionEnd: (e: React.CompositionEvent<HTMLElement>) => {
      composingRef.current = false;
      if (e.data) {
        sendInput({ kind: 'text', text: e.data });
      }
    },

    onKeyDown: (e: React.KeyboardEvent<HTMLElement>) => {
      if (readOnlyRef.current) return;
      if (composingRef.current || e.nativeEvent.isComposing || e.key === 'Process') {
        return;
      }

      if (controlRef.current.connectedRef.current) {
        e.preventDefault();
        e.stopPropagation();
        if (
          e.key.length === 1 &&
          !e.metaKey &&
          !e.ctrlKey &&
          !e.altKey &&
          e.key.charCodeAt(0) > 127
        ) {
          sendInput({ kind: 'text', text: e.key });
          return;
        }
        sendInput({
          kind: 'keydown',
          key: e.key,
          code: e.code,
          shift: e.shiftKey,
          ctrl: e.ctrlKey,
          alt: e.altKey,
          meta: e.metaKey,
        });
        return;
      }

      if (['Meta', 'Control', 'Alt', 'Shift'].includes(e.key)) return;
      e.preventDefault();
      e.stopPropagation();

      if (e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey) {
        sendInput({ kind: 'type', text: e.key });
      } else {
        const mods = [
          e.metaKey && 'cmd',
          e.ctrlKey && 'ctrl',
          e.altKey && 'alt',
          e.shiftKey && 'shift',
          e.key,
        ]
          .filter(Boolean)
          .join('+');
        sendInput({ kind: 'key', key: mods, code: e.code });
      }
    },

    onKeyUp: (e: React.KeyboardEvent<HTMLElement>) => {
      if (readOnlyRef.current) return;
      if (composingRef.current || e.nativeEvent.isComposing || e.key === 'Process') {
        return;
      }
      if (controlRef.current.connectedRef.current) {
        if (
          e.key.length === 1 &&
          !e.metaKey &&
          !e.ctrlKey &&
          !e.altKey &&
          e.key.charCodeAt(0) > 127
        ) {
          return;
        }
        e.preventDefault();
        e.stopPropagation();
        sendInput({
          kind: 'keyup',
          key: e.key,
          code: e.code,
          shift: e.shiftKey,
          ctrl: e.ctrlKey,
          alt: e.altKey,
          meta: e.metaKey,
        });
        return;
      }
    },

    onPaste: (e: React.ClipboardEvent<HTMLElement>) => {
      if (readOnlyRef.current) return;
      const txt = e.clipboardData?.getData('text/plain');
      if (txt) {
        e.preventDefault();
        sendInput({ kind: 'text', text: txt });
      }
    },
  };

  return { sendInput, mediaHandlers };
}
