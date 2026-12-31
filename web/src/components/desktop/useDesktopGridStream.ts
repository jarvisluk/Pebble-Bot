import { useEffect, useRef, useState } from 'react';
import { withProtocolQuery } from '../../lib/api';
import {
  RECONNECT_BACKOFF_MS,
  STREAMING_RESET_BACKOFF_MS,
  computeReconnectDelayMs,
} from './desktopV2Protocol';

export type GridTileState =
  | 'connecting'
  | 'live'
  | 'frozen'
  | 'stopped'
  | 'locked'
  | 'asleep'
  | 'offline'
  | 'reconnecting'
  | 'permission_denied'
  | 'self_blocked';

interface UseDesktopGridStreamOpts {
  active: boolean;
  targets: string[];
  maxDim?: number;
  maxFps?: number;
  canvasMapRef: React.MutableRefObject<Record<string, HTMLCanvasElement | null>>;
}

const gridCanvas2dCtxCache = new WeakMap<HTMLCanvasElement, CanvasRenderingContext2D | null>();
function getGrid2dCtx(canvas: HTMLCanvasElement): CanvasRenderingContext2D | null {
  if (!gridCanvas2dCtxCache.has(canvas)) {
    gridCanvas2dCtxCache.set(canvas, canvas.getContext('2d'));
  }
  return gridCanvas2dCtxCache.get(canvas) ?? null;
}

export function useDesktopGridStream({
  active,
  targets,
  maxDim = 640,
  maxFps = 2,
  canvasMapRef,
}: UseDesktopGridStreamOpts) {
  const [tileStates, setTileStates] = useState<Record<string, GridTileState>>({});
  const wsRef = useRef<WebSocket | null>(null);
  const targetsRef = useRef<string[]>(targets);
  const activeRef = useRef(active);
  targetsRef.current = targets;
  activeRef.current = active;
  const targetKey = targets.join('\0');

  useEffect(() => {
    if (!active || targets.length === 0) {
      if (wsRef.current) {
        try {
          wsRef.current.onopen = null;
          wsRef.current.onmessage = null;
          wsRef.current.onerror = null;
          wsRef.current.onclose = null;
          wsRef.current.close();
        } catch {}
        wsRef.current = null;
      }
      return;
    }

    let disposed = false;
    let windowFocused = typeof document.hasFocus === 'function' ? document.hasFocus() : true;
    let reconnectTimer: number | null = null;
    let backoffIndex = 0;
    let connectedSinceMs: number | null = null;
    let subscribedWs: WebSocket | null = null;
    const decodingTiles = new Set<string>();
    const pendingTileFrames = new Map<string, Uint8Array<ArrayBuffer>>();

    const clearReconnectTimer = () => {
      if (reconnectTimer !== null) {
        window.clearTimeout(reconnectTimer);
        reconnectTimer = null;
      }
    };

    const scheduleReconnect = () => {
      if (disposed || !activeRef.current || document.visibilityState === 'hidden') return;
      if (!windowFocused) return;
      clearReconnectTimer();
      if (connectedSinceMs !== null && Date.now() - connectedSinceMs >= STREAMING_RESET_BACKOFF_MS) {
        backoffIndex = 0;
      }
      connectedSinceMs = null;
      const delay = computeReconnectDelayMs(backoffIndex);
      backoffIndex = Math.min(RECONNECT_BACKOFF_MS.length - 1, backoffIndex + 1);
      reconnectTimer = window.setTimeout(() => {
        reconnectTimer = null;
        connect();
      }, delay);
    };

    const pumpTileDecode = (target: string) => {
      if (disposed || decodingTiles.has(target)) return;
      const jpegView = pendingTileFrames.get(target);
      if (!jpegView) return;
      pendingTileFrames.delete(target);
      decodingTiles.add(target);
      const blob = new Blob([jpegView], { type: 'image/jpeg' });
      createImageBitmap(blob)
        .then((bmp) => {
          decodingTiles.delete(target);
          if (disposed) {
            bmp.close();
            return;
          }
          const canvas = canvasMapRef.current[target];
          if (canvas) {
            if (canvas.width !== bmp.width || canvas.height !== bmp.height) {
              canvas.width = bmp.width;
              canvas.height = bmp.height;
            }
            const ctx2d = getGrid2dCtx(canvas);
            if (ctx2d) {
              ctx2d.drawImage(bmp, 0, 0);
            }
          }
          bmp.close();
          if (pendingTileFrames.has(target)) {
            pumpTileDecode(target);
          }
        })
        .catch(() => {
          decodingTiles.delete(target);
          if (!disposed && pendingTileFrames.has(target)) {
            pumpTileDecode(target);
          }
        });
    };

    const sendSubscribe = (ws: WebSocket) => {
      if (ws.readyState !== WebSocket.OPEN) return;
      if (document.visibilityState === 'hidden' || !windowFocused || !activeRef.current) {
        ws.send(JSON.stringify({ type: 'pause' }));
        return;
      }
      ws.send(JSON.stringify({ type: 'subscribe', targets: targetsRef.current, maxDim, maxFps }));
      subscribedWs = ws;
    };

    const connect = () => {
      if (disposed || !activeRef.current || document.visibilityState === 'hidden') return;
      if (!windowFocused) return;
      clearReconnectTimer();
      const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
      const url = withProtocolQuery(`${proto}//${location.host}/api/desktop/grid/ws`);
      let ws: WebSocket;
      try {
        ws = new WebSocket(url);
      } catch {
        scheduleReconnect();
        return;
      }
      ws.binaryType = 'arraybuffer';
      wsRef.current = ws;
      let subscribedTargets: string[] = [...targetsRef.current];
      ws.onopen = () => {
        if (disposed) {
          ws.close();
          return;
        }
        connectedSinceMs = Date.now();
        sendSubscribe(ws);
      };
      ws.onmessage = (ev) => {
        if (disposed) return;
        if (typeof ev.data === 'string') {
          try {
            const msg = JSON.parse(ev.data) as {
              type?: string;
              targets?: string[];
              target?: string;
              state?: GridTileState;
            };
            if (msg.type === 'subscribed' && Array.isArray(msg.targets)) {
              subscribedTargets = msg.targets;
            } else if (msg.type === 'target_state' && msg.target && msg.state) {
              setTileStates((prev) =>
                prev[msg.target!] === msg.state ? prev : { ...prev, [msg.target!]: msg.state! }
              );
            }
          } catch {}
          return;
        }
        if (!(ev.data instanceof ArrayBuffer) || ev.data.byteLength <= 7) return;
        const view = new Uint8Array(ev.data);
        if (view[0] !== 0x10) return;
        const idx = view[1];
        const target = subscribedTargets[idx];
        if (!target) return;
        setTileStates((prev) => (prev[target] === 'live' ? prev : { ...prev, [target]: 'live' }));
        // Zero-copy view into the incoming ArrayBuffer (avoids ev.data.slice(7) memcpy).
        pendingTileFrames.set(target, new Uint8Array(ev.data, 7));
        pumpTileDecode(target);
      };
      ws.onclose = () => {
        if (wsRef.current === ws) wsRef.current = null;
        if (subscribedWs === ws) subscribedWs = null;
        scheduleReconnect();
      };
      ws.onerror = () => {
        try {
          ws.close();
        } catch {}
      };
    };

    const onVisibility = () => {
      const ws = wsRef.current;
      if (document.visibilityState === 'hidden') {
        clearReconnectTimer();
        if (ws && ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'pause' }));
        }
        return;
      }
      if (!windowFocused) {
        clearReconnectTimer();
        if (ws && ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'pause' }));
        }
        return;
      }
      if (!activeRef.current) return;
      if (ws && ws.readyState === WebSocket.OPEN) {
        if (subscribedWs !== ws) {
          sendSubscribe(ws);
        } else {
          ws.send(JSON.stringify({ type: 'resume' }));
        }
      } else if (!ws || ws.readyState === WebSocket.CLOSED) {
        clearReconnectTimer();
        backoffIndex = 0;
        connect();
      }
    };

    const onWindowBlur = () => {
      windowFocused = false;
      onVisibility();
    };
    const onWindowFocus = () => {
      windowFocused = true;
      onVisibility();
    };

    document.addEventListener('visibilitychange', onVisibility);
    window.addEventListener('blur', onWindowBlur);
    window.addEventListener('focus', onWindowFocus);
    connect();
    return () => {
      disposed = true;
      pendingTileFrames.clear();
      decodingTiles.clear();
      document.removeEventListener('visibilitychange', onVisibility);
      window.removeEventListener('blur', onWindowBlur);
      window.removeEventListener('focus', onWindowFocus);
      clearReconnectTimer();
      if (wsRef.current) {
        try {
          wsRef.current.onopen = null;
          wsRef.current.onmessage = null;
          wsRef.current.onerror = null;
          wsRef.current.onclose = null;
          wsRef.current.close();
        } catch {}
        wsRef.current = null;
      }
    };
  }, [active, targetKey, maxDim, maxFps, canvasMapRef]);

  return { tileStates };
}
