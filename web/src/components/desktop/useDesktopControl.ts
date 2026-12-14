import { useCallback, useEffect, useRef, useState } from 'react';
import type { ScreenState } from '../../types';
import { withProtocolQuery } from '../../lib/api';
import {
  PING_INTERVAL_MS,
  PONG_TIMEOUT_MS,
  RECONNECT_BACKOFF_MS,
  STREAMING_RESET_BACKOFF_MS,
  WS_CONNECT_TIMEOUT_MS,
  computeReconnectDelayMs,
  type DesktopDisplayMetrics,
  type DesktopPermissionsState,
  type DesktopV2InputEvent,
} from './desktopV2Protocol';

export interface DesktopControlInputError {
  code: string;
  message: string;
  ownerClientId?: string;
  ownerClientName?: string;
  at: number;
}

export interface DesktopControlTargetStateMsg {
  target?: string;
  state: string;
  code?: string;
  error?: string;
  editable?: boolean;
}

export interface UseDesktopControlOpts {
  open: boolean;
  enabled: boolean;
  target: string;
  onScreenState?: (screen: ScreenState) => void;
  onTargetState?: (msg: DesktopControlTargetStateMsg) => void;
  onPermissionsChange?: (perms: DesktopPermissionsState) => void;
  onFocusEditable?: (editable: boolean) => void;
  onClipboardData?: (text: string) => void;
  onUnsupportedCap?: (cap: string) => void;
}

export interface DesktopControlHandle {
  connected: boolean;
  connectedRef: React.MutableRefObject<boolean>;
  canonicalTarget: string;
  platform: string;
  targetState: string;
  displayMetrics: DesktopDisplayMetrics | null;
  displayMetricsRef: React.MutableRefObject<DesktopDisplayMetrics | null>;
  permissions: DesktopPermissionsState | null;
  accessibilityDenied: boolean;
  accessibilityDismissed: boolean;
  screenRecordingDenied: boolean;
  inputEnabled: boolean;
  selfControl: boolean;
  inputError: DesktopControlInputError | null;
  controlRttMs: number;
  sendControlInput: (
    event: DesktopV2InputEvent,
    opts?: { coalesceMove?: boolean }
  ) => boolean;
  sendBlur: () => boolean;
  sendClipboardGet: () => boolean;
  sendClipboardSet: (text: string) => boolean;
  dismissAccessibilityBanner: () => void;
  reportInputError: (err: Omit<DesktopControlInputError, 'at'>) => void;
  clearInputError: () => void;
  reconnectControl: () => void;
}

interface ControlServerMsg {
  type?: string;
  id?: number;
  ok?: boolean;
  ts?: number;
  target?: string;
  canonicalTarget?: string;
  platform?: string;
  targetState?: string;
  state?: string;
  displayMetrics?: DesktopDisplayMetrics;
  logicalX?: number;
  logicalY?: number;
  logicalWidth?: number;
  logicalHeight?: number;
  pixelWidth?: number;
  pixelHeight?: number;
  inputEnabled?: boolean;
  selfControl?: boolean;
  permissions?: DesktopPermissionsState;
  screenRecording?: string;
  accessibility?: string;
  screen?: ScreenState;
  owner?: string;
  ownerClientId?: string;
  ownerClientName?: string;
  botId?: string;
  botName?: string;
  code?: string;
  error?: string;
  editable?: boolean;
  text?: string;
}

const MAX_PRE_OPEN_RETRIES = 3;

export function useDesktopControl(opts: UseDesktopControlOpts): DesktopControlHandle {
  const {
    open,
    enabled,
    target,
    onScreenState,
    onTargetState,
    onPermissionsChange,
    onFocusEditable,
    onClipboardData,
    onUnsupportedCap,
  } = opts;

  const [connected, setConnected] = useState(false);
  const [canonicalTarget, setCanonicalTarget] = useState('');
  const [platform, setPlatform] = useState('');
  const [targetState, setTargetState] = useState('');
  const [displayMetrics, setDisplayMetrics] = useState<DesktopDisplayMetrics | null>(null);
  const [permissions, setPermissions] = useState<DesktopPermissionsState | null>(null);
  const [accessibilityDenied, setAccessibilityDenied] = useState(false);
  const [accessibilityDismissed, setAccessibilityDismissed] = useState(false);
  const [screenRecordingDenied, setScreenRecordingDenied] = useState(false);
  const [inputEnabled, setInputEnabled] = useState(true);
  const [selfControl, setSelfControl] = useState(false);
  const [inputError, setInputError] = useState<DesktopControlInputError | null>(null);
  const [controlRttMs, setControlRttMs] = useState(0);
  const [reconnectNonce, setReconnectNonce] = useState(0);

  const wsRef = useRef<WebSocket | null>(null);
  const connectedRef = useRef(false);
  const displayMetricsRef = useRef<DesktopDisplayMetrics | null>(null);
  const nextInputIdRef = useRef(1);
  const pendingMoveRef = useRef<DesktopV2InputEvent | null>(null);
  const moveRafRef = useRef<number | null>(null);

  const onScreenStateRef = useRef(onScreenState);
  const onTargetStateRef = useRef(onTargetState);
  const onPermissionsChangeRef = useRef(onPermissionsChange);
  const onFocusEditableRef = useRef(onFocusEditable);
  const onClipboardDataRef = useRef(onClipboardData);
  const onUnsupportedCapRef = useRef(onUnsupportedCap);
  onScreenStateRef.current = onScreenState;
  onTargetStateRef.current = onTargetState;
  onPermissionsChangeRef.current = onPermissionsChange;
  onFocusEditableRef.current = onFocusEditable;
  onClipboardDataRef.current = onClipboardData;
  onUnsupportedCapRef.current = onUnsupportedCap;

  const cancelPendingMove = useCallback(() => {
    pendingMoveRef.current = null;
    if (moveRafRef.current !== null) {
      window.cancelAnimationFrame(moveRafRef.current);
      moveRafRef.current = null;
    }
  }, []);

  const flushPendingMove = useCallback(() => {
    moveRafRef.current = null;
    const ev = pendingMoveRef.current;
    pendingMoveRef.current = null;
    if (!ev) return;
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    if (ws.bufferedAmount > 65536) return;
    try {
      ws.send(JSON.stringify({ type: 'input', id: 0, event: ev }));
    } catch {}
  }, []);

  const sendControlInput = useCallback(
    (event: DesktopV2InputEvent, sendOpts?: { coalesceMove?: boolean }): boolean => {
      const ws = wsRef.current;
      if (!ws || ws.readyState !== WebSocket.OPEN) {
        return false;
      }
      const isMove = event.kind === 'move' || Boolean(sendOpts?.coalesceMove);
      if (isMove) {
        pendingMoveRef.current = event;
        if (moveRafRef.current === null) {
          moveRafRef.current = window.requestAnimationFrame(flushPendingMove);
        }
        return true;
      }
      const hasCoords =
        (typeof event.nx === 'number' && typeof event.ny === 'number') ||
        (typeof event.x === 'number' && typeof event.y === 'number');
      if (hasCoords) {
        cancelPendingMove();
      } else if (pendingMoveRef.current) {
        if (moveRafRef.current !== null) {
          window.cancelAnimationFrame(moveRafRef.current);
          moveRafRef.current = null;
        }
        flushPendingMove();
      }
      const id = nextInputIdRef.current++;
      try {
        ws.send(JSON.stringify({ type: 'input', id, event }));
        return true;
      } catch {
        return false;
      }
    },
    [cancelPendingMove, flushPendingMove]
  );

  const sendBlur = useCallback((): boolean => {
    cancelPendingMove();
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    try {
      ws.send(JSON.stringify({ type: 'blur' }));
      return true;
    } catch {
      return false;
    }
  }, [cancelPendingMove]);

  const sendClipboardGet = useCallback((): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const id = nextInputIdRef.current++;
    try {
      ws.send(JSON.stringify({ type: 'clipboard_get', id }));
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendClipboardSet = useCallback((text: string): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const id = nextInputIdRef.current++;
    try {
      ws.send(JSON.stringify({ type: 'clipboard_set', id, text }));
      return true;
    } catch {
      return false;
    }
  }, []);

  const dismissAccessibilityBanner = useCallback(() => {
    setAccessibilityDismissed(true);
  }, []);

  const reportInputError = useCallback((err: Omit<DesktopControlInputError, 'at'>) => {
    setInputError({ ...err, at: Date.now() });
  }, []);

  const clearInputError = useCallback(() => {
    setInputError(null);
  }, []);

  const reconnectControl = useCallback(() => {
    setReconnectNonce((n) => n + 1);
  }, []);

  useEffect(() => {
    setDisplayMetrics(null);
    displayMetricsRef.current = null;
    setPermissions(null);
    setAccessibilityDenied(false);
    setAccessibilityDismissed(false);
    setScreenRecordingDenied(false);
    setInputEnabled(true);
    setSelfControl(false);
    setInputError(null);
    setTargetState('');
    setCanonicalTarget('');
    setPlatform('');
    setControlRttMs(0);

    if (!open || !enabled) {
      connectedRef.current = false;
      setConnected(false);
      cancelPendingMove();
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
    let everOpened = false;
    let preOpenFailures = 0;
    let slowRetryTimer: number | null = null;
    let backoffIndex = 0;
    let connectedSinceMs: number | null = null;
    let lastPongAt = 0;
    let connectTimer: number | null = null;
    let pingTimer: number | null = null;
    let reconnectTimer: number | null = null;
    let disabledByUnsupported = false;

    const clearTimers = () => {
      if (connectTimer !== null) {
        window.clearTimeout(connectTimer);
        connectTimer = null;
      }
      if (pingTimer !== null) {
        window.clearInterval(pingTimer);
        pingTimer = null;
      }
      if (reconnectTimer !== null) {
        window.clearTimeout(reconnectTimer);
        reconnectTimer = null;
      }
      if (slowRetryTimer !== null) {
        window.clearTimeout(slowRetryTimer);
        slowRetryTimer = null;
      }
    };

    const closeSocket = (ws: WebSocket | null) => {
      if (!ws) return;
      try {
        ws.onopen = null;
        ws.onmessage = null;
        ws.onerror = null;
        ws.onclose = null;
        ws.close();
      } catch {}
      if (wsRef.current === ws) {
        wsRef.current = null;
      }
    };

    const applyPermissions = (perms: DesktopPermissionsState | undefined) => {
      if (!perms) return;
      setPermissions((prev) => ({ ...(prev || {}), ...perms }));
      if (perms.accessibility === 'denied') {
        setAccessibilityDenied(true);
      } else if (perms.accessibility === 'granted') {
        setAccessibilityDenied(false);
        setAccessibilityDismissed(false);
      }
      if (perms.screenRecording === 'denied') {
        setScreenRecordingDenied(true);
      } else if (perms.screenRecording === 'granted') {
        setScreenRecordingDenied(false);
      }
      onPermissionsChangeRef.current?.(perms);
    };

    const applyMetrics = (m: DesktopDisplayMetrics | undefined) => {
      if (!m) return;
      if ((m.logicalWidth || 0) <= 0 && (m.pixelWidth || 0) <= 0) return;
      displayMetricsRef.current = m;
      setDisplayMetrics(m);
    };

    const scheduleReconnect = () => {
      if (disposed || disabledByUnsupported || document.hidden) return;
      if (!everOpened && preOpenFailures >= MAX_PRE_OPEN_RETRIES) return;
      if (
        connectedSinceMs !== null &&
        Date.now() - connectedSinceMs >= STREAMING_RESET_BACKOFF_MS
      ) {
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

    const connect = () => {
      if (disposed || disabledByUnsupported || document.hidden) return;
      clearTimers();
      closeSocket(wsRef.current);

      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const url = withProtocolQuery(
        `${proto}//${window.location.host}/api/desktop/v2/control/ws?target=${encodeURIComponent(
          target
        )}`
      );
      let ws: WebSocket;
      try {
        ws = new WebSocket(url);
      } catch {
        preOpenFailures += 1;
        scheduleReconnect();
        return;
      }
      wsRef.current = ws;
      let openedThisAttempt = false;
      let settled = false;

      const handleDisconnect = () => {
        if (settled || disposed) return;
        settled = true;
        clearTimers();
        closeSocket(ws);
        connectedRef.current = false;
        setConnected(false);
        cancelPendingMove();
        if (!openedThisAttempt) {
          preOpenFailures += 1;
        }
        scheduleReconnect();
      };

      connectTimer = window.setTimeout(() => {
        connectTimer = null;
        if (!openedThisAttempt) {
          handleDisconnect();
        }
      }, WS_CONNECT_TIMEOUT_MS);

      ws.onopen = () => {
        if (disposed || wsRef.current !== ws) {
          closeSocket(ws);
          return;
        }
        if (connectTimer !== null) {
          window.clearTimeout(connectTimer);
          connectTimer = null;
        }
        openedThisAttempt = true;
        everOpened = true;
        preOpenFailures = 0;
        connectedSinceMs = Date.now();
        lastPongAt = Date.now();
        connectedRef.current = true;
        setConnected(true);

        pingTimer = window.setInterval(() => {
          if (disposed || wsRef.current !== ws || ws.readyState !== WebSocket.OPEN) return;
          const now = Date.now();
          if (now - lastPongAt >= PONG_TIMEOUT_MS) {
            handleDisconnect();
            return;
          }
          if (
            backoffIndex > 0 &&
            connectedSinceMs !== null &&
            now - connectedSinceMs >= STREAMING_RESET_BACKOFF_MS
          ) {
            backoffIndex = 0;
          }
          try {
            ws.send(JSON.stringify({ type: 'ping', ts: now }));
          } catch {
            handleDisconnect();
          }
        }, PING_INTERVAL_MS);
      };

      ws.onmessage = (ev) => {
        if (disposed || wsRef.current !== ws || typeof ev.data !== 'string') return;
        lastPongAt = Date.now();
        let msg: ControlServerMsg;
        try {
          msg = JSON.parse(ev.data) as ControlServerMsg;
        } catch {
          return;
        }
        switch (msg.type) {
          case 'hello': {
            if (typeof msg.canonicalTarget === 'string') setCanonicalTarget(msg.canonicalTarget);
            if (typeof msg.platform === 'string') setPlatform(msg.platform);
            if (typeof msg.targetState === 'string') {
              setTargetState(msg.targetState);
              if (msg.targetState !== 'live') {
                onTargetStateRef.current?.({
                  target: msg.target || target,
                  state: msg.targetState,
                  code: msg.code,
                  error: msg.error,
                });
              }
            }
            if (typeof msg.inputEnabled === 'boolean') setInputEnabled(msg.inputEnabled);
            if (typeof msg.selfControl === 'boolean') setSelfControl(msg.selfControl);
            applyMetrics(msg.displayMetrics);
            applyPermissions(msg.permissions);
            if (msg.screen) {
              onScreenStateRef.current?.(msg.screen);
            }
            break;
          }
          case 'display_metrics': {
            const metrics: DesktopDisplayMetrics = msg.displayMetrics ?? {
              logicalX: msg.logicalX ?? 0,
              logicalY: msg.logicalY ?? 0,
              logicalWidth: msg.logicalWidth ?? 0,
              logicalHeight: msg.logicalHeight ?? 0,
              pixelWidth: msg.pixelWidth ?? 0,
              pixelHeight: msg.pixelHeight ?? 0,
            };
            applyMetrics(metrics);
            break;
          }
          case 'permissions': {
            applyPermissions(
              msg.permissions ?? {
                screenRecording: msg.screenRecording,
                accessibility: msg.accessibility,
              }
            );
            break;
          }
          case 'input_ack':
          case 'clipboard_data': {
            if (msg.ok === false) {
              const code = msg.code || '';
              if (code === 'accessibility_denied') {
                setAccessibilityDenied(true);
                setAccessibilityDismissed(false);
              } else if (code === 'input_disabled') {
                setInputEnabled(false);
              }
              setInputError({
                code,
                message: msg.error || '',
                ownerClientId: msg.ownerClientId,
                ownerClientName: msg.ownerClientName,
                at: Date.now(),
              });
            } else if (msg.type === 'clipboard_data') {
              if (typeof msg.text === 'string') {
                onClipboardDataRef.current?.(msg.text);
              }
            } else if (msg.ok === true && msg.type === 'input_ack') {
              setInputError((prev) => (prev ? null : prev));
              setAccessibilityDenied((prev) => (prev ? false : prev));
              if (typeof msg.editable === 'boolean') {
                onFocusEditableRef.current?.(msg.editable);
              }
            }
            break;
          }
          case 'target_state': {
            if (typeof msg.state === 'string') {
              setTargetState(msg.state);
              onTargetStateRef.current?.({
                target: msg.target || target,
                state: msg.state,
                code: msg.code,
                error: msg.error,
              });
            }
            break;
          }
          case 'screen_state': {
            const screen: ScreenState = msg.screen ?? {
              target: msg.target || target,
              owner: msg.owner || 'idle',
              ownerClientId: msg.ownerClientId,
              ownerClientName: msg.ownerClientName,
              botId: msg.botId,
              botName: msg.botName,
            };
            onScreenStateRef.current?.(screen);
            break;
          }
          case 'error': {
            if (msg.code === 'capability_unsupported') {
              disabledByUnsupported = true;
              onUnsupportedCapRef.current?.('desktop.v2');
              clearTimers();
              closeSocket(ws);
              connectedRef.current = false;
              setConnected(false);
              return;
            }
            if (msg.code === 'accessibility_denied') {
              setAccessibilityDenied(true);
              setAccessibilityDismissed(false);
            } else if (msg.code === 'screen_recording_denied') {
              setScreenRecordingDenied(true);
            }
            if (msg.code || msg.error) {
              setInputError({
                code: msg.code || '',
                message: msg.error || '',
                ownerClientId: msg.ownerClientId,
                ownerClientName: msg.ownerClientName,
                at: Date.now(),
              });
            }
            break;
          }
          case 'pong': {
            if (typeof msg.ts === 'number' && msg.ts > 0) {
              const rtt = Math.max(0, Date.now() - msg.ts);
              setControlRttMs(rtt);
            }
            break;
          }
        }
      };

      ws.onerror = () => {
        handleDisconnect();
      };

      ws.onclose = () => {
        handleDisconnect();
      };
    };

    const onVisibility = () => {
      if (disposed) return;
      if (document.hidden) {
        clearTimers();
        cancelPendingMove();
        closeSocket(wsRef.current);
        connectedRef.current = false;
        setConnected(false);
      } else if (!wsRef.current && !disabledByUnsupported) {
        connect();
      }
    };

    document.addEventListener('visibilitychange', onVisibility);
    if (!document.hidden) {
      connect();
    }

    return () => {
      disposed = true;
      document.removeEventListener('visibilitychange', onVisibility);
      clearTimers();
      cancelPendingMove();
      closeSocket(wsRef.current);
      connectedRef.current = false;
      setConnected(false);
    };
  }, [open, enabled, target, reconnectNonce, cancelPendingMove]);

  return {
    connected,
    connectedRef,
    canonicalTarget,
    platform,
    targetState,
    displayMetrics,
    displayMetricsRef,
    permissions,
    accessibilityDenied,
    accessibilityDismissed,
    screenRecordingDenied,
    inputEnabled,
    selfControl,
    inputError,
    controlRttMs,
    sendControlInput,
    sendBlur,
    sendClipboardGet,
    sendClipboardSet,
    dismissAccessibilityBanner,
    reportInputError,
    clearInputError,
    reconnectControl,
  };
}
