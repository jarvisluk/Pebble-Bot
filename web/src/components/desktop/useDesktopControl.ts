import { useCallback, useEffect, useRef, useState } from 'react';
import type { ScreenState } from '../../types';
import { withProtocolQuery } from '../../lib/api';
import { diagLogger } from '../../lib/diagnosticsLogger';
import {
  createDesktopInputCoalescer,
  type DesktopInputCoalescer,
  type DesktopPointerMoveSample,
} from './desktopInputCoalescer';
import {
  PING_INTERVAL_MS,
  PONG_TIMEOUT_MS,
  RECONNECT_BACKOFF_MS,
  STREAMING_RESET_BACKOFF_MS,
  WS_CONNECT_TIMEOUT_MS,
  computeReconnectDelayMs,
  mapRemoteCursorShapeToCss,
  type DesktopClipboardPayload,
  type DesktopCursorCss,
  type DesktopDisplayInfo,
  type DesktopDisplayMetrics,
  type DesktopPermissionsState,
  type DesktopV2InputEvent,
} from './desktopV2Protocol';
import {
  DesktopPingRttTracker,
  encodeSimpleControl,
  encodeTextControl,
  encodeWrappedInputEventControl,
  parseInputAckIdFast,
  parsePongFieldsFast,
} from './desktopVideoWorkerCore';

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
  onClipboardData?: (payload: DesktopClipboardPayload) => void;
  onCursorShape?: (shape: DesktopCursorCss) => void;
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
  displays: DesktopDisplayInfo[];
  activeDisplayId: string;
  cursorShape: DesktopCursorCss;
  cursorShapeRef: React.MutableRefObject<DesktopCursorCss>;
  curtainActive: boolean;
  lockOnDisconnect: boolean;
  permissions: DesktopPermissionsState | null;
  accessibilityDenied: boolean;
  accessibilityDismissed: boolean;
  screenRecordingDenied: boolean;
  inputEnabled: boolean;
  selfControl: boolean;
  viewOnly: boolean;
  controlTakenOver: boolean;
  inputError: DesktopControlInputError | null;
  controlRttMs: number;
  sendControlInput: (event: DesktopV2InputEvent, opts?: { coalesceMove?: boolean }) => boolean;
  sendTypeText: (text: string) => boolean;
  sendReleaseAll: () => boolean;
  sendRefreshStream: () => boolean;
  sendBlur: () => boolean;
  sendClipboardGet: () => boolean;
  sendClipboardSet: (payload: string | DesktopClipboardPayload) => boolean;
  sendSwitchDisplay: (displayId: string) => boolean;
  sendResizeDisplay: (width: number, height: number, scale: number) => boolean;
  sendCurtain: (enabled: boolean) => boolean;
  sendSessionOptions: (opts: { lockOnDisconnect?: boolean }) => boolean;
  sendWakeUnlock: () => boolean;
  sendTakeOverControl: () => boolean;
  sendViewOnly: (enabled: boolean) => boolean;
  dismissAccessibilityBanner: () => void;
  reportInputError: (err: Omit<DesktopControlInputError, 'at'>) => void;
  clearInputError: () => void;
  reconnectControl: () => void;
  disconnectControl: () => void;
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
  displays?: DesktopDisplayInfo[];
  activeDisplayId?: string;
  logicalX?: number;
  logicalY?: number;
  logicalWidth?: number;
  logicalHeight?: number;
  pixelWidth?: number;
  pixelHeight?: number;
  inputEnabled?: boolean;
  selfControl?: boolean;
  role?: string;
  viewOnly?: boolean;
  reason?: string;
  permissions?: DesktopPermissionsState;
  screenRecording?: string;
  accessibility?: string;
  screen?: ScreenState & { curtainActive?: boolean };
  curtainActive?: boolean;
  lockOnDisconnect?: boolean;
  shape?: string;
  owner?: string;
  ownerClientId?: string;
  ownerClientName?: string;
  botId?: string;
  botName?: string;
  code?: string;
  error?: string;
  editable?: boolean;
  text?: string;
  mime?: string;
  imageBase64?: string;
  auto?: boolean;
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
    onCursorShape,
    onUnsupportedCap,
  } = opts;
  const [connected, setConnected] = useState(false);
  const [canonicalTarget, setCanonicalTarget] = useState('');
  const [platform, setPlatform] = useState('');
  const [targetState, setTargetState] = useState('');
  const [displayMetrics, setDisplayMetrics] = useState<DesktopDisplayMetrics | null>(null);
  const [displays, setDisplays] = useState<DesktopDisplayInfo[]>([]);
  const [activeDisplayId, setActiveDisplayId] = useState('');
  const [cursorShape, setCursorShape] = useState<DesktopCursorCss>('default');
  const [curtainActive, setCurtainActive] = useState(false);
  const [lockOnDisconnect, setLockOnDisconnect] = useState(false);
  const [permissions, setPermissions] = useState<DesktopPermissionsState | null>(null);
  const [accessibilityDenied, setAccessibilityDenied] = useState(false);
  const [accessibilityDismissed, setAccessibilityDismissed] = useState(false);
  const [screenRecordingDenied, setScreenRecordingDenied] = useState(false);
  const [inputEnabled, setInputEnabled] = useState(true);
  const [selfControl, setSelfControl] = useState(false);
  const [viewOnly, setViewOnly] = useState(false);
  const [controlTakenOver, setControlTakenOver] = useState(false);
  const [inputError, setInputError] = useState<DesktopControlInputError | null>(null);
  const [controlRttMs, setControlRttMs] = useState(0);
  const [reconnectNonce, setReconnectNonce] = useState(0);

  const wsRef = useRef<WebSocket | null>(null);
  const connectedRef = useRef(false);
  const cursorShapeRef = useRef<DesktopCursorCss>('default');
  const displayMetricsRef = useRef<DesktopDisplayMetrics | null>(null);
  const clearControlTimersRef = useRef<() => void>(() => {});
  const nextInputIdRef = useRef(1);
  const pendingInputSentAtRef = useRef<Map<number, { sentAt: number; kind: string }>>(new Map());
  const lastInputRttLogAtRef = useRef(0);
  const pendingMoveBaseRef = useRef<DesktopV2InputEvent | null>(null);
  const moveCoalescerRef = useRef<DesktopInputCoalescer | null>(null);

  const onScreenStateRef = useRef(onScreenState);
  const onTargetStateRef = useRef(onTargetState);
  const onPermissionsChangeRef = useRef(onPermissionsChange);
  const onFocusEditableRef = useRef(onFocusEditable);
  const onClipboardDataRef = useRef(onClipboardData);
  const onCursorShapeRef = useRef(onCursorShape);
  const onUnsupportedCapRef = useRef(onUnsupportedCap);
  onScreenStateRef.current = onScreenState;
  onTargetStateRef.current = onTargetState;
  onPermissionsChangeRef.current = onPermissionsChange;
  onFocusEditableRef.current = onFocusEditable;
  onClipboardDataRef.current = onClipboardData;
  onCursorShapeRef.current = onCursorShape;
  onUnsupportedCapRef.current = onUnsupportedCap;

  const transmitMoveSample = useCallback((sample: DesktopPointerMoveSample) => {
    const base = pendingMoveBaseRef.current;
    const ev: DesktopV2InputEvent = base
      ? {
          ...base,
          buttons: sample.buttons,
          buttonsSet: true,
          ...(sample.nx !== undefined ? { nx: sample.nx } : {}),
          ...(sample.ny !== undefined ? { ny: sample.ny } : {}),
          ...(sample.relative ? { relative: true, dx: sample.dx, dy: sample.dy } : {}),
        }
      : {
          kind: 'move',
          buttons: sample.buttons,
          buttonsSet: true,
          ...(sample.nx !== undefined ? { nx: sample.nx } : {}),
          ...(sample.ny !== undefined ? { ny: sample.ny } : {}),
          ...(sample.relative ? { relative: true, dx: sample.dx, dy: sample.dy } : {}),
        };
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    if (ws.bufferedAmount > 65536) return;
    try {
      ws.send(encodeWrappedInputEventControl(0, ev));
    } catch {}
  }, []);

  const ensureMoveCoalescer = useCallback((): DesktopInputCoalescer => {
    if (!moveCoalescerRef.current) {
      moveCoalescerRef.current = createDesktopInputCoalescer({
        dragIntervalMs: 8,
        hoverIntervalMs: 16,
        onEmit: transmitMoveSample,
      });
    }
    return moveCoalescerRef.current;
  }, [transmitMoveSample]);

  const cancelPendingMove = useCallback(() => {
    pendingMoveBaseRef.current = null;
    moveCoalescerRef.current?.reset();
  }, []);

  const flushPendingMove = useCallback(() => {
    moveCoalescerRef.current?.flush();
  }, []);

  const sendControlInput = useCallback(
    (event: DesktopV2InputEvent, sendOpts?: { coalesceMove?: boolean }): boolean => {
      const ws = wsRef.current;
      if (!ws || ws.readyState !== WebSocket.OPEN) {
        return false;
      }
      const isMove = event.kind === 'move' || Boolean(sendOpts?.coalesceMove);
      if (isMove) {
        pendingMoveBaseRef.current = event;
        const buttons = typeof event.buttons === 'number' ? event.buttons : event.button ? 1 : 0;
        ensureMoveCoalescer().enqueue({
          nx: event.nx,
          ny: event.ny,
          buttons,
          relative: event.relative,
          dx: event.dx,
          dy: event.dy,
        });
        return true;
      }
      const hasCoords =
        (typeof event.nx === 'number' && typeof event.ny === 'number') ||
        (typeof event.x === 'number' && typeof event.y === 'number');
      if (event.kind === 'up' || event.kind === 'down') {
        moveCoalescerRef.current?.onButtonTransition(event.kind === 'down' ? 1 : 0);
      } else if (hasCoords) {
        cancelPendingMove();
      } else if (moveCoalescerRef.current?.hasPending()) {
        flushPendingMove();
      }
      const id = nextInputIdRef.current++;
      if (pendingInputSentAtRef.current.size >= 64) {
        pendingInputSentAtRef.current.clear();
      }
      pendingInputSentAtRef.current.set(id, { sentAt: performance.now(), kind: event.kind });
      try {
        ws.send(encodeWrappedInputEventControl(id, event));
        return true;
      } catch {
        pendingInputSentAtRef.current.delete(id);
        return false;
      }
    },
    [cancelPendingMove, ensureMoveCoalescer, flushPendingMove]
  );

  const sendTypeText = useCallback((text: string): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN || !text) return false;
    const id = nextInputIdRef.current++;
    try {
      ws.send(encodeTextControl(id, 'type_text', text));
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendReleaseAll = useCallback((): boolean => {
    cancelPendingMove();
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const id = nextInputIdRef.current++;
    try {
      ws.send(encodeSimpleControl(id, 'release_all'));
      return true;
    } catch {
      return false;
    }
  }, [cancelPendingMove]);

  const sendRefreshStream = useCallback((): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const id = nextInputIdRef.current++;
    try {
      ws.send(encodeSimpleControl(id, 'refresh_stream'));
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendBlur = useCallback((): boolean => {
    cancelPendingMove();
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    try {
      ws.send('{"type":"blur"}');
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
      ws.send(encodeSimpleControl(id, 'clipboard_get'));
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendClipboardSet = useCallback((payload: string | DesktopClipboardPayload): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const id = nextInputIdRef.current++;
    if (typeof payload === 'string') {
      try {
        ws.send(encodeTextControl(id, 'clipboard_set', payload));
        return true;
      } catch {
        return false;
      }
    }
    const body = {
      type: 'clipboard_set',
      id,
      ...(payload.text !== undefined ? { text: payload.text } : {}),
      ...(payload.mime ? { mime: payload.mime } : {}),
      ...(payload.imageBase64 ? { imageBase64: payload.imageBase64 } : {}),
      ...(payload.auto !== undefined ? { auto: payload.auto } : {}),
    };
    try {
      ws.send(JSON.stringify(body));
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendSwitchDisplay = useCallback((displayId: string): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN || !displayId) return false;
    const id = nextInputIdRef.current++;
    try {
      ws.send(JSON.stringify({ type: 'switch_display', id, displayId }));
      setActiveDisplayId(displayId);
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendResizeDisplay = useCallback((width: number, height: number, scale: number): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const w = Math.round(width);
    const h = Math.round(height);
    if (w <= 0 || h <= 0) return false;
    const id = nextInputIdRef.current++;
    const safeScale = Number.isFinite(scale) && scale > 0 ? scale : 1;
    try {
      ws.send(JSON.stringify({ type: 'resize_display', id, width: w, height: h, scale: safeScale }));
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendCurtain = useCallback((curtainEnabled: boolean): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const id = nextInputIdRef.current++;
    try {
      ws.send(JSON.stringify({ type: 'curtain', id, enabled: curtainEnabled }));
      setCurtainActive(curtainEnabled);
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendSessionOptions = useCallback((sessionOpts: { lockOnDisconnect?: boolean }): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const nextLock = Boolean(sessionOpts.lockOnDisconnect);
    try {
      ws.send(JSON.stringify({ type: 'session_options', lockOnDisconnect: nextLock }));
      setLockOnDisconnect(nextLock);
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendWakeUnlock = useCallback((): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const id = nextInputIdRef.current++;
    try {
      ws.send(encodeSimpleControl(id, 'wake_unlock'));
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendTakeOverControl = useCallback((): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const id = nextInputIdRef.current++;
    try {
      setControlTakenOver(false);
      ws.send(encodeSimpleControl(id, 'take_over_control'));
      return true;
    } catch {
      return false;
    }
  }, []);

  const sendViewOnly = useCallback((enabled: boolean): boolean => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const id = nextInputIdRef.current++;
    try {
      if (!enabled) setControlTakenOver(false);
      ws.send(JSON.stringify({ type: 'view_only', id, enabled }));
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

  const disconnectControl = useCallback(() => {
    clearControlTimersRef.current();
    cancelPendingMove();
    connectedRef.current = false;
    cursorShapeRef.current = 'default';
    const ws = wsRef.current;
    wsRef.current = null;
    if (ws) {
      try {
        ws.onopen = null;
        ws.onmessage = null;
        ws.onerror = null;
        ws.onclose = null;
        ws.close();
      } catch {}
    }
  }, [cancelPendingMove]);

  useEffect(() => {
    setDisplayMetrics(null);
    displayMetricsRef.current = null;
    setDisplays([]);
    setActiveDisplayId('');
    setCursorShape('default');
    setCurtainActive(false);
    setLockOnDisconnect(false);
    setPermissions(null);
    setAccessibilityDenied(false);
    setAccessibilityDismissed(false);
    setScreenRecordingDenied(false);
    setInputEnabled(true);
    setSelfControl(false);
    setViewOnly(false);
    setControlTakenOver(false);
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
    const pingTracker = new DesktopPingRttTracker();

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
    clearControlTimersRef.current = clearTimers;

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

    const applyDisplays = (list: DesktopDisplayInfo[] | undefined, activeId: string | undefined) => {
      if (Array.isArray(list)) {
        setDisplays(list.filter((d): d is DesktopDisplayInfo => Boolean(d && typeof d.id === 'string')));
      }
      if (typeof activeId === 'string') {
        setActiveDisplayId(activeId);
      }
    };

    const scheduleReconnect = () => {
      if (disposed || disabledByUnsupported || document.hidden) return;
      if (!everOpened && preOpenFailures >= MAX_PRE_OPEN_RETRIES) return;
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

    const connect = () => {
      if (disposed || disabledByUnsupported || document.hidden) return;
      clearTimers();
      closeSocket(wsRef.current);
      pingTracker.reset();
      setControlRttMs(0);
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const url = withProtocolQuery(
        `${proto}//${window.location.host}/api/desktop/v2/control/ws?target=${encodeURIComponent(target)}`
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
        setCursorShape('default');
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
        try {
          ws.send(pingTracker.nextPing().payload);
        } catch {
          handleDisconnect();
          return;
        }
        pingTimer = window.setInterval(() => {
          if (disposed || wsRef.current !== ws || ws.readyState !== WebSocket.OPEN) return;
          const now = Date.now();
          if (now - lastPongAt >= PONG_TIMEOUT_MS) {
            handleDisconnect();
            return;
          }
          if (backoffIndex > 0 && connectedSinceMs !== null && now - connectedSinceMs >= STREAMING_RESET_BACKOFF_MS) {
            backoffIndex = 0;
          }
          try {
            ws.send(pingTracker.nextPing().payload);
          } catch {
            handleDisconnect();
          }
        }, PING_INTERVAL_MS);
      };

      ws.onmessage = (ev) => {
        if (disposed || wsRef.current !== ws || typeof ev.data !== 'string') return;
        const raw = ev.data;
        lastPongAt = Date.now();
        // Zero-JSON.parse fast path for high-frequency ok=true input_ack frames
        const fastAckId = parseInputAckIdFast(raw);
        if (
          fastAckId !== undefined &&
          !raw.includes('"ok":false') &&
          !raw.includes('"editable"') &&
          !raw.includes('"error"') &&
          !raw.includes('"code"')
        ) {
          if (fastAckId > 0) {
            const sent = pendingInputSentAtRef.current.get(fastAckId);
            if (sent) {
              pendingInputSentAtRef.current.delete(fastAckId);
              const now = performance.now();
              const rttMs = Math.max(0, Math.round(now - sent.sentAt));
              if (rttMs >= 120 && now - lastInputRttLogAtRef.current >= 2000) {
                lastInputRttLogAtRef.current = now;
                diagLogger.log('warn', 'perf', `desktop_input_rtt ${sent.kind} (${rttMs}ms)`, {
                  target,
                  kind: sent.kind,
                  rttMs: String(rttMs),
                  ok: 'true',
                });
              }
            }
          }
          if (raw.includes('"ok":true')) {
            setInputError((prev) => (prev ? null : prev));
            setAccessibilityDenied((prev) => (prev ? false : prev));
          }
          return;
        }
        // Zero-JSON.parse fast path for heartbeat pong frames
        if (parsePongFieldsFast(raw) !== null) {
          const measured = pingTracker.handlePong(raw);
          if (measured !== null) {
            setControlRttMs((prev) => (prev === measured ? prev : measured));
          }
          return;
        }
        let msg: ControlServerMsg;
        try {
          msg = JSON.parse(raw) as ControlServerMsg;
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
            if (typeof msg.viewOnly === 'boolean' || typeof msg.role === 'string') {
              const isVO = msg.viewOnly === true || msg.role === 'view_only';
              setViewOnly(isVO);
              if (!isVO) setControlTakenOver(false);
            }
            if (typeof msg.curtainActive === 'boolean') setCurtainActive(msg.curtainActive);
            else if (typeof msg.screen?.curtainActive === 'boolean') setCurtainActive(msg.screen.curtainActive);
            if (typeof msg.lockOnDisconnect === 'boolean') setLockOnDisconnect(msg.lockOnDisconnect);
            applyMetrics(msg.displayMetrics);
            applyDisplays(msg.displays, msg.activeDisplayId);
            applyPermissions(msg.permissions);
            if (msg.screen) {
              onScreenStateRef.current?.(msg.screen);
            }
            break;
          }
          case 'control_role': {
            const isVO = msg.viewOnly === true || msg.role === 'view_only';
            setViewOnly(isVO);
            setControlTakenOver(isVO && msg.reason === 'taken_over');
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
            applyDisplays(msg.displays, msg.activeDisplayId);
            break;
          }
          case 'cursor_shape': {
            if (typeof msg.shape === 'string') {
              const css = mapRemoteCursorShapeToCss(msg.shape);
              if (cursorShapeRef.current !== css) {
                cursorShapeRef.current = css;
                if (onCursorShapeRef.current) {
                  onCursorShapeRef.current(css);
                } else {
                  setCursorShape(css);
                }
              }
            }
            break;
          }
          case 'permissions': {
            applyPermissions(
              msg.permissions ?? { screenRecording: msg.screenRecording, accessibility: msg.accessibility }
            );
            break;
          }
          case 'input_ack':
          case 'clipboard_data': {
            if (msg.type === 'input_ack' && typeof msg.id === 'number') {
              const sent = pendingInputSentAtRef.current.get(msg.id);
              if (sent) {
                pendingInputSentAtRef.current.delete(msg.id);
                const now = performance.now();
                const rttMs = Math.max(0, Math.round(now - sent.sentAt));
                if (rttMs >= 120 && now - lastInputRttLogAtRef.current >= 2000) {
                  lastInputRttLogAtRef.current = now;
                  diagLogger.log('warn', 'perf', `desktop_input_rtt ${sent.kind} (${rttMs}ms)`, {
                    target,
                    kind: sent.kind,
                    rttMs: String(rttMs),
                    ok: String(msg.ok !== false),
                  });
                }
              }
            }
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
              if (typeof msg.text === 'string' || typeof msg.imageBase64 === 'string') {
                onClipboardDataRef.current?.({
                  text: typeof msg.text === 'string' ? msg.text : undefined,
                  mime: typeof msg.mime === 'string' ? msg.mime : undefined,
                  imageBase64: typeof msg.imageBase64 === 'string' ? msg.imageBase64 : undefined,
                  auto: Boolean(msg.auto),
                });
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
          case 'focus_editable': {
            if (typeof msg.editable === 'boolean') {
              onFocusEditableRef.current?.(msg.editable);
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
            if (typeof msg.curtainActive === 'boolean') {
              setCurtainActive(msg.curtainActive);
            } else if (typeof msg.screen?.curtainActive === 'boolean') {
              setCurtainActive(msg.screen.curtainActive);
            }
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
            const measured = pingTracker.handlePong(raw);
            if (measured !== null) {
              setControlRttMs((prev) => (prev === measured ? prev : measured));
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
    displays,
    activeDisplayId,
    cursorShape,
    cursorShapeRef,
    curtainActive,
    lockOnDisconnect,
    permissions,
    accessibilityDenied,
    accessibilityDismissed,
    screenRecordingDenied,
    inputEnabled,
    selfControl,
    viewOnly,
    controlTakenOver,
    inputError,
    controlRttMs,
    sendControlInput,
    sendTypeText,
    sendReleaseAll,
    sendRefreshStream,
    sendBlur,
    sendClipboardGet,
    sendClipboardSet,
    sendSwitchDisplay,
    sendResizeDisplay,
    sendCurtain,
    sendSessionOptions,
    sendWakeUnlock,
    sendTakeOverControl,
    sendViewOnly,
    dismissAccessibilityBanner,
    reportInputError,
    clearInputError,
    reconnectControl,
    disconnectControl,
  };
}
