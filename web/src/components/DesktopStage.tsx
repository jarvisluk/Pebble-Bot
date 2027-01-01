import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import '../styles/pebble-health-dock.css';
import '../styles/features/panel-settings.css';
import '../styles/features/desktop-stage.css';
import type {
  ActiveDesktopTarget,
  DesktopFrame,
  DesktopHostStatus,
  DesktopMachine,
  DesktopMachineVirtualScreen,
  DesktopTarget,
  DesktopWindow,
  ResolvedLang,
  ScreenState,
  TakeoverRequest,
} from '../types';
import { api } from '../lib/api';
import {
  type DesktopFullscreenAction,
  type DesktopFullscreenMode,
  type DesktopFullscreenState,
  type FullscreenDocumentLike,
  type FullscreenElementLike,
  exitDocumentFullscreen,
  getFullscreenElement,
  isDisplayFullscreenSupported,
  lockFullscreenKeyboard,
  reduceDesktopFullscreen,
  requestElementFullscreen,
  unlockFullscreenKeyboard,
} from '../lib/desktopFullscreen';
import { isExtremeTakeoverReason, matchesTakeoverTarget, resolveTakeoverDeviceName } from '../lib/tasks';
import { translate } from '../lib/i18n';
import { useSoftKeyboard } from '../hooks/useSoftKeyboard';
import { shouldShowTouchAccessoryBar } from '../lib/softKeyboard';
import {
  desktopErrorCodeToI18nKey,
  desktopStateToI18nKey,
  isSelfControlDesktopTarget,
  normalizeDesktopQualityPreset,
  type DesktopClipboardPayload,
  type DesktopDisplayInfo,
  type DesktopQualityPreset,
} from './desktop/desktopV2Protocol';
import { DesktopHealthDock, type DesktopHealthDockLabels } from './desktop/DesktopHealthDock';
import { appendHealthSample, type DesktopHealthSample } from './desktop/desktopHealthCore';
import {
  DESKTOP_FUNCTION_KEYS,
  INITIAL_STICKY_MODS,
  INITIAL_VIEWPORT,
  VIEWPORT_ZOOM_STEP,
  applyStickyModifiersToKeyEvent,
  applyViewportZoom,
  buildRemoteGestureEvent,
  buildRemoteQuickShortcut,
  clearStickyModifiers,
  consumeStickyModifiers,
  extractShortcutKeyDelta,
  formatDesktopBitrate,
  formatDesktopFps,
  hasAnyStickyModifier,
  isViewportZoomed,
  resolveInitialDesktopGestureMode,
  shouldSuppressOutgoingInput,
  toggleStickyModifier,
  type DesktopGestureMode,
  type DesktopStickyModifiers,
  type DesktopViewportState,
} from './desktop/desktopInteraction';
import {
  detectClientPlatform,
  shouldAutoEnableSwapCmdCtrl,
  type DesktopKeyMapMode,
} from './desktop/desktopShortcutMapper';
import {
  base64ToUint8Array,
  buildDesktopFileDownloadUrl,
  buildDesktopScreenshotFilename,
  formatFileSize,
  listDesktopFiles,
  uploadDesktopFile,
  type DesktopTransferFile,
} from './desktop/desktopFiles';
import {
  extractVirtualDesktopSlot,
  filterActiveVirtualScreens,
  filterPhysicalDesktopTargets,
  findMachineForDesktopTarget,
  isVirtualDesktopTarget,
  resolveBasePhysicalTarget,
} from './desktop/desktopTarget';
import { useDesktopAudio } from './desktop/useDesktopAudio';
import { useDesktopControl } from './desktop/useDesktopControl';
import { useDesktopInput } from './desktop/useDesktopInput';
import { useDesktopStream } from './desktop/useDesktopStream';

interface DesktopStageProps {
  open: boolean;
  target: string;
  activeDeskTarget?: ActiveDesktopTarget;
  screenUpdateSeq: number;
  liveScreen: ScreenState | null;
  takeovers: TakeoverRequest[];
  chatOpen: boolean;
  embeddedInStage?: boolean;
  standalone?: boolean;
  fullscreenMode?: DesktopFullscreenMode;
  activeBotName?: string;
  lang: ResolvedLang;
  supportsV2?: boolean;
  supportsV2HEVC?: boolean;
  supportsV2RemoteVideo?: boolean;
  supportsWS?: boolean;
  supportsHEVC?: boolean;
  selfHostId?: string;
  clientSameHost?: boolean;
  onUnsupportedCap?: (cap: string) => void;
  onFullscreenModeChange?: (mode: DesktopFullscreenMode) => void;
  onChangeTarget: (target: string) => void;
  onOpenAllScreens?: () => void;
  onActiveTargetSync?: (active: ActiveDesktopTarget) => void;
  onTakeoversChange: (items: TakeoverRequest[]) => void;
  onResolveTakeover: (to: TakeoverRequest) => Promise<void>;
  onToggleChat: () => void;
  onOpenPermissions?: () => void;
  onOpenLocalPrefs?: () => void;
  onClose: () => void;
}

function readStoredKeyMapMode(): DesktopKeyMapMode {
  try {
    const raw = window.localStorage.getItem('pebble.desktop.keyMapMode');
    if (raw === 'auto' || raw === 'swap_cmd_ctrl' || raw === 'raw') return raw;
    if (window.localStorage.getItem('pebble.desktop.smartShortcutMap') === '0') return 'raw';
  } catch {}
  return 'auto';
}

function readStoredBool(key: string, fallback: boolean): boolean {
  try {
    const raw = window.localStorage.getItem(key);
    if (raw === '1' || raw === 'true') return true;
    if (raw === '0' || raw === 'false') return false;
  } catch {}
  return fallback;
}

const DesktopStageInner: React.FC<DesktopStageProps> = ({
  open,
  target,
  activeDeskTarget,
  screenUpdateSeq,
  liveScreen,
  takeovers,
  chatOpen,
  embeddedInStage = false,
  standalone = false,
  fullscreenMode = 'none',
  activeBotName,
  lang,
  supportsV2 = false,
  supportsV2HEVC = false,
  supportsV2RemoteVideo = false,
  supportsWS = true,
  supportsHEVC = true,
  selfHostId = '',
  clientSameHost,
  onUnsupportedCap,
  onFullscreenModeChange,
  onChangeTarget,
  onOpenAllScreens,
  onActiveTargetSync,
  onTakeoversChange,
  onResolveTakeover,
  onToggleChat,
  onOpenPermissions,
  onOpenLocalPrefs,
  onClose,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [targets, setTargets] = useState<DesktopTarget[]>([]);
  const [machines, setMachines] = useState<DesktopMachine[]>([]);
  const [liveVirtualScreensByBase, setLiveVirtualScreensByBase] = useState<
    Record<string, DesktopMachineVirtualScreen[]>
  >({});
  const [displayMenuOpen, setDisplayMenuOpen] = useState(false);
  const displayMenuWrapRef = useRef<HTMLDivElement>(null);
  const physicalDisplaysByBaseRef = useRef<Record<string, DesktopDisplayInfo[]>>({});
  const pendingPhysicalDisplayIdRef = useRef('');
  const virtualFallbackHandledRef = useRef('');
  const [windows, setWindows] = useState<DesktopWindow[]>([]);
  const [selectedWindowId, setSelectedWindowId] = useState('');
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [zoom1, setZoom1] = useState(false);
  const [panMode, setPanMode] = useState(false);
  const [viewport, setViewport] = useState<DesktopViewportState>(INITIAL_VIEWPORT);
  const [typePopOpen, setTypePopOpen] = useState(false);
  const [typeInputFocused, setTypeInputFocused] = useState(false);
  const softKeyboard = useSoftKeyboard();
  const wasSoftKeyboardOpenForTypeRef = useRef(false);
  const [fnRowOpen, setFnRowOpen] = useState(false);
  const [filesPopOpen, setFilesPopOpen] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [edgeSide, setEdgeSide] = useState<'right' | 'left'>(() => {
    try {
      return window.localStorage.getItem('pebble.desktop.edgeSide') === 'left' ? 'left' : 'right';
    } catch {
      return 'right';
    }
  });
  const [closeArmed, setCloseArmed] = useState(false);

  const setEdgeSidePersisted = useCallback((next: 'left' | 'right') => {
    setEdgeSide(next);
    try {
      window.localStorage.setItem('pebble.desktop.edgeSide', next);
    } catch {}
  }, []);
  const [typeDraft, setTypeDraft] = useState('');
  const [stickyMods, setStickyMods] = useState<DesktopStickyModifiers>(INITIAL_STICKY_MODS);
  const [viewOnly, setViewOnly] = useState(false);
  const [statsHudOpen, setStatsHudOpen] = useState(false);
  const [qualityPreset, setQualityPreset] = useState<DesktopQualityPreset>(() => {
    try {
      return normalizeDesktopQualityPreset(window.localStorage.getItem('pebble.desktop.qualityPreset'));
    } catch {
      return 'auto';
    }
  });
  const [targetFps, setTargetFps] = useState<number>(() => {
    try {
      const raw = Number(window.localStorage.getItem('pebble.desktop.targetFps') || '0');
      return raw === 15 || raw === 30 || raw === 60 || raw === 120 ? raw : 0;
    } catch {
      return 0;
    }
  });
  const [fps, setFps] = useState(0);
  const [rtt, setRtt] = useState(0);
  const [resLabel, setResLabel] = useState('—');
  const [activePreset, setActivePreset] = useState('');
  const [bitrateKbps, setBitrateKbps] = useState(0);
  const [liveBitrateKbps, setLiveBitrateKbps] = useState(0);
  const [healthSamples, setHealthSamples] = useState<DesktopHealthSample[]>([]);
  const healthMetricsRef = useRef({ fps: 0, rtt: 0, bitrate: 0 });
  const [screen, setScreen] = useState<ScreenState>({ target: 'local', owner: 'idle' });
  const [hostStatus, setHostStatus] = useState<DesktopHostStatus | null>(null);
  const [setupBusy, setSetupBusy] = useState(false);
  const [setupErr, setSetupErr] = useState('');
  const [installCmdHint, setInstallCmdHint] = useState('');
  const [supportsDisplayFs, setSupportsDisplayFs] = useState(false);
  const [viewOnlyDialogOpen, setViewOnlyDialogOpen] = useState(false);
  const [serverFlaggedSelfControl, setServerFlaggedSelfControl] = useState(false);

  const [keyMapMode, setKeyMapMode] = useState<DesktopKeyMapMode>(readStoredKeyMapMode);
  const [captureShortcuts, setCaptureShortcuts] = useState<boolean>(() =>
    readStoredBool('pebble.desktop.captureShortcuts', true)
  );
  const [autoClipboardSync, setAutoClipboardSync] = useState<boolean>(() =>
    readStoredBool('pebble.desktop.autoClipboardSync', true)
  );
  const [gestureMode, setGestureMode] = useState<DesktopGestureMode>(() => {
    const isTouchDevice =
      typeof window !== 'undefined' &&
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(pointer: coarse)').matches;
    try {
      return resolveInitialDesktopGestureMode(
        window.localStorage.getItem('pebble.desktop.gestureMode'),
        isTouchDevice
      );
    } catch {
      return resolveInitialDesktopGestureMode(null, isTouchDevice);
    }
  });
  const [autoMatchSize, setAutoMatchSize] = useState<boolean>(() =>
    readStoredBool('pebble.desktop.autoMatchSize', false)
  );
  useEffect(() => {
    const syncPrefs = () => {
      try {
        setEdgeSide(window.localStorage.getItem('pebble.desktop.edgeSide') === 'left' ? 'left' : 'right');
        setQualityPreset(normalizeDesktopQualityPreset(window.localStorage.getItem('pebble.desktop.qualityPreset')));
        const rawFps = Number(window.localStorage.getItem('pebble.desktop.targetFps') || '0');
        setTargetFps(rawFps === 15 || rawFps === 30 || rawFps === 60 || rawFps === 120 ? rawFps : 0);
        setKeyMapMode(readStoredKeyMapMode());
        setCaptureShortcuts(readStoredBool('pebble.desktop.captureShortcuts', true));
        setAutoClipboardSync(readStoredBool('pebble.desktop.autoClipboardSync', true));
        setAutoMatchSize(readStoredBool('pebble.desktop.autoMatchSize', false));
        const isTouchDevice =
          typeof window !== 'undefined' &&
          typeof window.matchMedia === 'function' &&
          window.matchMedia('(pointer: coarse)').matches;
        setGestureMode(resolveInitialDesktopGestureMode(window.localStorage.getItem('pebble.desktop.gestureMode'), isTouchDevice));
      } catch {}
    };
    window.addEventListener('pebble:desktop-prefs-changed', syncPrefs);
    return () => window.removeEventListener('pebble:desktop-prefs-changed', syncPrefs);
  }, []);
  const [pointerLocked, setPointerLocked] = useState(false);
  const [dropActive, setDropActive] = useState(false);
  const [transferFiles, setTransferFiles] = useState<DesktopTransferFile[]>([]);
  const [filesLoading, setFilesLoading] = useState(false);
  const [filesError, setFilesError] = useState('');
  const [statusToast, setStatusToast] = useState('');
  const [resolvingTakeoverIds, setResolvingTakeoverIds] = useState<Record<string, boolean>>({});
  const [powerBusy, setPowerBusy] = useState(false);
  const [frameRevealing, setFrameRevealing] = useState(false);
  const prevStreamingRef = useRef(false);

  const stageRef = useRef<HTMLDivElement>(null);
  const viewportContainerRef = useRef<HTMLDivElement>(null);
  const viewportRef = useRef<DesktopViewportState>(INITIAL_VIEWPORT);
  const lastTypeClosedAtRef = useRef(0);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const imeInputRef = useRef<HTMLTextAreaElement>(null);
  const typeInRef = useRef<HTMLInputElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const dragDepthRef = useRef(0);
  const toastTimerRef = useRef<number | null>(null);
  const closeArmedTimerRef = useRef<number | null>(null);
  const filesReqSeqRef = useRef(0);
  const filesInFlightTargetRef = useRef<string | null>(null);
  const autoClipboardSyncRef = useRef(autoClipboardSync);
  autoClipboardSyncRef.current = autoClipboardSync;
  const fsStateRef = useRef<DesktopFullscreenState>({ mode: fullscreenMode, pendingAfterDisplayExit: null });
  const wsRef = useRef<WebSocket | null>(null);
  const decoderRef = useRef<VideoDecoder | null>(null);
  const statsTimerRef = useRef<number | null>(null);
  const hostStatusRef = useRef<DesktopHostStatus | null>(null);
  const frameRef = useRef<DesktopFrame | null>(null);
  const openRef = useRef(open);
  const targetRef = useRef(target);
  const selectedWindowIdRef = useRef(selectedWindowId);
  const targetsRef = useRef(targets);
  const windowsRef = useRef(windows);
  const inputReadOnlyRef = useRef(false);
  const panModeRef = useRef(panMode);
  const lastMoveRef = useRef(0);
  const wheelAccRef = useRef({ dx: 0, dy: 0 });
  const wheelTimerRef = useRef<number | null>(null);
  const frameTimerRef = useRef<number | null>(null);
  const frameAbortRef = useRef<AbortController | null>(null);
  const streamGenRef = useRef(0);
  const notifyTargetStateRef = useRef<(state: string, code?: string, error?: string) => void>(() => {});
  const notifyScreenRecordingDeniedRef = useRef<(error?: string) => void>(() => {});
  openRef.current = open;
  targetRef.current = target;
  selectedWindowIdRef.current = selectedWindowId;
  targetsRef.current = targets;
  windowsRef.current = windows;
  panModeRef.current = panMode;

  const setFpsGuarded = useCallback<React.Dispatch<React.SetStateAction<number>>>((v) => {
    setFps((prev) => {
      const next = typeof v === 'function' ? v(prev) : v;
      return prev === next ? prev : next;
    });
  }, []);
  const setRttGuarded = useCallback((v: number) => {
    setRtt((prev) => (prev === v ? prev : v));
  }, []);
  const setResLabelGuarded = useCallback((s: string) => {
    setResLabel((prev) => (prev === s ? prev : s));
  }, []);
  const setActivePresetGuarded = useCallback((s: string) => {
    setActivePreset((prev) => (prev === s ? prev : s));
  }, []);
  const setBitrateKbpsGuarded = useCallback((v: number) => {
    setBitrateKbps((prev) => (prev === v ? prev : v));
  }, []);
  const setLiveBitrateKbpsGuarded = useCallback((v: number) => {
    setLiveBitrateKbps((prev) => (prev === v ? prev : v));
  }, []);

  const handleCursorShape = useCallback((shape: string) => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    if (inputReadOnlyRef.current) {
      canvas.style.cursor = 'default';
      return;
    }
    if (panModeRef.current && isViewportZoomed(viewportRef.current)) {
      canvas.style.cursor = 'grab';
      return;
    }
    canvas.style.cursor = shape;
  }, []);

  const handleViewportChange = useCallback((next: DesktopViewportState) => {
    const canvas = canvasRef.current;
    const zoomed = isViewportZoomed(next);
    if (canvas) {
      canvas.style.transform = zoomed
        ? `translate(${next.offsetX}px, ${next.offsetY}px) scale(${next.scale})`
        : '';
    }
    setViewport((prev) => {
      const prevZoomed = isViewportZoomed(prev);
      if (prevZoomed !== zoomed || Math.round(prev.scale * 100) !== Math.round(next.scale * 100)) {
        return next;
      }
      return prev;
    });
  }, []);

  const showToast = useCallback((msg: string, durationMs = 2600) => {
    setStatusToast(msg);
    if (toastTimerRef.current !== null) {
      window.clearTimeout(toastTimerRef.current);
      toastTimerRef.current = null;
    }
    if (durationMs > 0) {
      toastTimerRef.current = window.setTimeout(() => {
        toastTimerRef.current = null;
        setStatusToast('');
      }, durationMs);
    }
  }, []);

  useEffect(() => {
    return () => {
      if (toastTimerRef.current !== null) {
        window.clearTimeout(toastTimerRef.current);
        toastTimerRef.current = null;
      }
      if (closeArmedTimerRef.current !== null) {
        window.clearTimeout(closeArmedTimerRef.current);
        closeArmedTimerRef.current = null;
      }
    };
  }, []);

  useEffect(() => {
    setSelectedWindowId('');
    selectedWindowIdRef.current = '';
    setSetupErr('');
    setViewOnlyDialogOpen(false);
    setServerFlaggedSelfControl(false);
    setViewport(INITIAL_VIEWPORT);
    viewportRef.current = INITIAL_VIEWPORT;
    setPanMode(false);
    setStickyMods(INITIAL_STICKY_MODS);
    setLiveBitrateKbps(0);
    setFilesPopOpen(false);
    setDrawerOpen(false);
    setDropActive(false);
    dragDepthRef.current = 0;
    frameRef.current = null;
  }, [target]);

  useEffect(() => {
    if (!open) {
      setViewOnlyDialogOpen(false);
      setFilesPopOpen(false);
      setDrawerOpen(false);
      setDropActive(false);
      dragDepthRef.current = 0;
      if (typeof document !== 'undefined' && document.pointerLockElement === canvasRef.current) {
        try {
          document.exitPointerLock?.();
        } catch {}
      }
    }
  }, [open]);

  useEffect(() => {
    const onPointerLockChange = () => {
      setPointerLocked(Boolean(canvasRef.current && document.pointerLockElement === canvasRef.current));
    };
    document.addEventListener('pointerlockchange', onPointerLockChange);
    return () => document.removeEventListener('pointerlockchange', onPointerLockChange);
  }, []);

  useEffect(() => {
    if (!viewOnlyDialogOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setViewOnlyDialogOpen(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [viewOnlyDialogOpen]);

  const isSelfControlTarget = useMemo(
    () => serverFlaggedSelfControl || isSelfControlDesktopTarget(target, { selfHostId, clientSameHost, targets }),
    [serverFlaggedSelfControl, target, selfHostId, clientSameHost, targets]
  );

  useEffect(() => {
    if (liveScreen && open && liveScreen.target === target) {
      setScreen(liveScreen);
    }
  }, [liveScreen, open, screenUpdateSeq, target]);

  useEffect(() => {
    fsStateRef.current = { ...fsStateRef.current, mode: fullscreenMode };
  }, [fullscreenMode]);

  const applyFullscreenAction = useCallback(
    (action: DesktopFullscreenAction) => {
      const el = stageRef.current as unknown as FullscreenElementLike | null;
      const doc = document as unknown as FullscreenDocumentLike;
      const displayActive = Boolean(stageRef.current) && getFullscreenElement(doc) === stageRef.current;
      const { next, effect } = reduceDesktopFullscreen(fsStateRef.current, action, {
        supportsDisplay: isDisplayFullscreenSupported(doc, el),
        displayActive,
      });
      fsStateRef.current = next;
      onFullscreenModeChange?.(next.mode);
      if (effect === 'enter_display') {
        void requestElementFullscreen(el).then((ok) => {
          if (!ok) {
            const failed = reduceDesktopFullscreen(fsStateRef.current, 'display_failed');
            fsStateRef.current = failed.next;
            onFullscreenModeChange?.(failed.next.mode);
          }
        });
      } else if (effect === 'exit_display') {
        void exitDocumentFullscreen(doc);
      }
    },
    [onFullscreenModeChange]
  );

  useEffect(() => {
    const doc = document as unknown as FullscreenDocumentLike;
    const el = stageRef.current as unknown as FullscreenElementLike | null;
    setSupportsDisplayFs(isDisplayFullscreenSupported(doc, el));
    const onFullscreenChange = () => {
      const active = Boolean(stageRef.current) && getFullscreenElement(doc) === stageRef.current;
      applyFullscreenAction(active ? 'display_entered' : 'display_exited');
    };
    document.addEventListener('fullscreenchange', onFullscreenChange);
    document.addEventListener('webkitfullscreenchange', onFullscreenChange as EventListener);
    return () => {
      document.removeEventListener('fullscreenchange', onFullscreenChange);
      document.removeEventListener('webkitfullscreenchange', onFullscreenChange as EventListener);
    };
  }, [applyFullscreenAction, open]);

  useEffect(() => {
    if (!open) {
      applyFullscreenAction('reset');
    }
  }, [open, applyFullscreenAction]);

  useEffect(() => {
    return () => {
      const doc = document as unknown as FullscreenDocumentLike;
      if (stageRef.current && getFullscreenElement(doc) === stageRef.current) {
        void exitDocumentFullscreen(doc);
      }
    };
  }, []);

  const handleRemoteClipboardData = useCallback((payload: DesktopClipboardPayload) => {
    if (payload.auto && !autoClipboardSyncRef.current) return;
    if (payload.mime === 'image/png' && payload.imageBase64) {
      if (typeof navigator !== 'undefined' && navigator.clipboard?.write && typeof ClipboardItem !== 'undefined') {
        try {
          const bytes = base64ToUint8Array(payload.imageBase64);
          const blob = new Blob([bytes.buffer as ArrayBuffer], { type: 'image/png' });
          void navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })]).catch(() => {});
        } catch {}
      }
      return;
    }
    if (payload.text) {
      void navigator.clipboard?.writeText(payload.text).catch(() => {});
    }
  }, []);

  const control = useDesktopControl({
    open,
    enabled: supportsV2,
    target,
    onScreenState: setScreen,
    onTargetState: (msg) => {
      const stLower = (msg.state || '').trim().toLowerCase();
      if (stLower === 'stopped' && isVirtualDesktopTarget(targetRef.current)) {
        if (virtualFallbackHandledRef.current !== targetRef.current) {
          virtualFallbackHandledRef.current = targetRef.current;
          const fallbackBase = resolveBasePhysicalTarget(
            targetRef.current,
            filterPhysicalDesktopTargets(targetsRef.current),
            selfHostId
          );
          setSelectedWindowId('');
          onChangeTarget(fallbackBase);
          showToast(t('deskVirtualScreenReleasedFallback'), 3200);
          return;
        }
      }
      notifyTargetStateRef.current(msg.state, msg.code, msg.error);
    },
    onPermissionsChange: (perms) => {
      if (perms.screenRecording === 'denied') {
        notifyScreenRecordingDeniedRef.current();
      }
    },
    onFocusEditable: (editable) => {
      if (!editable) return;
      const isCoarse =
        typeof window !== 'undefined' &&
        typeof window.matchMedia === 'function' &&
        window.matchMedia('(pointer: coarse)').matches;
      if (!isCoarse) return;
      if (Date.now() - lastTypeClosedAtRef.current < 1200) return;
      setTypePopOpen((prev) => {
        if (!prev) {
          window.setTimeout(() => typeInRef.current?.focus(), 0);
        }
        return true;
      });
    },
    onClipboardData: handleRemoteClipboardData,
    onCursorShape: handleCursorShape,
    onUnsupportedCap,
  });

  useEffect(() => {
    setViewOnly(control.viewOnly);
  }, [control.viewOnly]);

  const audio = useDesktopAudio({ open, enabled: supportsV2, target });

  const {
    session,
    transportMode,
    hasRenderedFrame,
    mode,
    modeRef,
    stopStreams,
    refreshWindows,
    manualRetry,
    switchToCompatMode,
    resumeStream,
    markSleeping,
    notifyTargetState,
    notifyScreenRecordingDenied,
  } = useDesktopStream({
    open,
    target,
    supportsV2,
    supportsV2HEVC,
    supportsV2RemoteVideo,
    supportsWS,
    supportsHEVC,
    selfHostId,
    viewOnly: isSelfControlTarget,
    qualityPreset,
    targetFps,
    openRef,
    targetRef,
    selectedWindowIdRef,
    targetsRef,
    streamGenRef,
    statsTimerRef,
    frameTimerRef,
    frameAbortRef,
    wheelTimerRef,
    wheelAccRef,
    wsRef,
    decoderRef,
    canvasRef,
    frameRef,
    hostStatusRef,
    setTargets,
    setMachines,
    setWindows,
    setFps: setFpsGuarded,
    setRtt: setRttGuarded,
    setResLabel: setResLabelGuarded,
    setActivePreset: setActivePresetGuarded,
    setBitrateKbps: setBitrateKbpsGuarded,
    setLiveBitrateKbps: setLiveBitrateKbpsGuarded,
    setScreen,
    setHostStatus,
    setInstallCmdHint,
    onVirtualScreensUpdate: (runTarget, vsList, nextStatus) => {
      const base = resolveBasePhysicalTarget(
        runTarget,
        filterPhysicalDesktopTargets(targetsRef.current),
        selfHostId
      );
      const activeList = filterActiveVirtualScreens(vsList);
      setLiveVirtualScreensByBase((prev) => {
        const cur = prev[base];
        if (
          cur &&
          cur.length === activeList.length &&
          cur.every(
            (item, idx) =>
              item.id === activeList[idx].id &&
              item.slot === activeList[idx].slot &&
              item.powerState === activeList[idx].powerState
          )
        ) {
          return prev;
        }
        return { ...prev, [base]: activeList };
      });
      if (
        isVirtualDesktopTarget(runTarget) &&
        nextStatus?.virtual &&
        (nextStatus.powerState || '').trim().toLowerCase() === 'stopped'
      ) {
        if (virtualFallbackHandledRef.current !== runTarget) {
          virtualFallbackHandledRef.current = runTarget;
          setSelectedWindowId('');
          onChangeTarget(base);
          showToast(t('deskVirtualScreenReleasedFallback'), 3200);
        }
      }
    },
    onUnsupportedCap,
    onChangeTarget,
    onActiveTargetSync,
    onTakeoversChange,
    t,
  });
  notifyTargetStateRef.current = notifyTargetState;
  notifyScreenRecordingDeniedRef.current = notifyScreenRecordingDenied;

  useEffect(() => {
    const err = control.inputError;
    if (!err || err.code === 'accessibility_denied' || err.code === 'screen_recording_denied') {
      return;
    }
    const timer = window.setTimeout(() => {
      control.clearInputError();
    }, 4000);
    return () => window.clearTimeout(timer);
  }, [control.inputError, control.clearInputError]);

  useEffect(() => {
    if (control.selfControl || session.errorCode === 'self_control_blocked') {
      setServerFlaggedSelfControl(true);
    }
  }, [control.selfControl, session.errorCode]);

  const clientPlatform = useMemo(() => detectClientPlatform(), []);
  const isCrossOS = shouldAutoEnableSwapCmdCtrl(clientPlatform, control.platform);
  const swapCmdCtrlActive = keyMapMode === 'swap_cmd_ctrl' || (keyMapMode === 'auto' && isCrossOS);
  const effectiveKeyMapMode: DesktopKeyMapMode =
    keyMapMode === 'auto' && isCrossOS ? 'swap_cmd_ctrl' : keyMapMode;

  const inputReadOnly = shouldSuppressOutgoingInput({
    viewOnly,
    selfControl: isSelfControlTarget,
    inputEnabled: control.inputEnabled,
  });
  inputReadOnlyRef.current = inputReadOnly;

  const dismissDesktopKeyboardBar = useCallback(() => {
    setTypePopOpen(false);
    setFnRowOpen(false);
    setTypeInputFocused(false);
    wasSoftKeyboardOpenForTypeRef.current = false;
    lastTypeClosedAtRef.current = Date.now();
    setStickyMods(INITIAL_STICKY_MODS);
    if (document.activeElement === typeInRef.current) {
      typeInRef.current?.blur();
    }
  }, []);

  useEffect(() => {
    if ((inputReadOnly || !open) && typePopOpen) {
      dismissDesktopKeyboardBar();
    }
  }, [inputReadOnly, open, typePopOpen, dismissDesktopKeyboardBar]);

  useEffect(() => {
    if (!softKeyboard.isCoarsePointer) {
      wasSoftKeyboardOpenForTypeRef.current = false;
      return;
    }
    if (!typePopOpen) {
      wasSoftKeyboardOpenForTypeRef.current = false;
      return;
    }
    if (!softKeyboard.pageVisible || !softKeyboard.windowFocused) {
      dismissDesktopKeyboardBar();
      return;
    }
    if (softKeyboard.open) {
      wasSoftKeyboardOpenForTypeRef.current = true;
    } else if (wasSoftKeyboardOpenForTypeRef.current) {
      dismissDesktopKeyboardBar();
    }
  }, [
    softKeyboard.isCoarsePointer,
    softKeyboard.open,
    softKeyboard.pageVisible,
    softKeyboard.windowFocused,
    typePopOpen,
    dismissDesktopKeyboardBar,
  ]);

  const showTypeBarVisibly = softKeyboard.isCoarsePointer
    ? shouldShowTouchAccessoryBar({
        isCoarsePointer: true,
        isActive: open,
        isReadOnly: inputReadOnly,
        isPageVisible: softKeyboard.pageVisible,
        isSoftKeyboardOpen: softKeyboard.open,
        isInputFocused: typePopOpen || typeInputFocused,
      })
    : open && !inputReadOnly && typePopOpen;
  const awaitingMobileSoftKeyboard =
    softKeyboard.isCoarsePointer && open && !inputReadOnly && typePopOpen && !softKeyboard.open;
  const softKbdStyle = useMemo(
    () => ({ '--soft-kbd-offset': `${softKeyboard.offsetBottom}px` }) as React.CSSProperties,
    [softKeyboard.offsetBottom]
  );

  const { sendInput, pushLocalClipboard, releaseStuckKeys, mediaHandlers, imeHandlers } = useDesktopInput({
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
    isV2ControlActive: control.connected && !inputReadOnly,
    readOnly: inputReadOnly,
    keyMapMode: effectiveKeyMapMode,
    captureShortcuts,
    autoClipboardSync,
    pointerLocked,
    gestureMode,
    panMode,
    onReadOnlyTap: () => {
      if (isSelfControlTarget) setViewOnlyDialogOpen(true);
    },
    viewportContainerRef,
    viewportRef,
    onViewportChange: handleViewportChange,
  });

  const handleCloseDesktop = useCallback(() => {
    openRef.current = false;
    streamGenRef.current += 1;
    if (statsTimerRef.current !== null) {
      window.clearInterval(statsTimerRef.current);
      statsTimerRef.current = null;
    }
    if (frameTimerRef.current !== null) {
      window.clearTimeout(frameTimerRef.current);
      frameTimerRef.current = null;
    }
    if (wheelTimerRef.current !== null) {
      window.clearTimeout(wheelTimerRef.current);
      wheelTimerRef.current = null;
    }
    onClose();
    queueMicrotask(() => {
      stopStreams();
      control.disconnectControl();
      audio.stopAudio();
      const doc = document as unknown as FullscreenDocumentLike;
      if (stageRef.current && getFullscreenElement(doc) === stageRef.current) {
        void exitDocumentFullscreen(doc);
      }
      unlockFullscreenKeyboard();
      if (typeof document !== 'undefined' && document.pointerLockElement === canvasRef.current) {
        try {
          document.exitPointerLock?.();
        } catch {}
      }
      if (fsStateRef.current.mode !== 'none' && !standalone) {
        applyFullscreenAction('reset');
      }
    });
  }, [applyFullscreenAction, audio, control, onClose, standalone, stopStreams]);

  useEffect(() => {
    if (viewOnly) {
      setStickyMods(clearStickyModifiers());
      releaseStuckKeys();
    }
  }, [viewOnly, releaseStuckKeys]);

  useEffect(() => {
    if (open && fullscreenMode === 'display' && !inputReadOnly && captureShortcuts) {
      let cancelled = false;
      void lockFullscreenKeyboard().then((locked) => {
        if (!cancelled && locked) {
          showToast(t('deskHoldEscExitFullscreen'), 3200);
        }
      });
      return () => {
        cancelled = true;
        unlockFullscreenKeyboard();
      };
    }
    unlockFullscreenKeyboard();
  }, [open, fullscreenMode, inputReadOnly, captureShortcuts, showToast, lang]);

  useEffect(() => {
    if (!isViewportZoomed(viewport) && panMode) {
      setPanMode(false);
    }
  }, [viewport, panMode]);

  const matchWindowSize = useCallback(() => {
    const box = viewportContainerRef.current?.getBoundingClientRect();
    if (!box || box.width <= 0 || box.height <= 0) return;
    const scale = typeof window !== 'undefined' && window.devicePixelRatio > 0 ? window.devicePixelRatio : 1;
    control.sendResizeDisplay(box.width, box.height, scale);
  }, [control]);

  useEffect(() => {
    if (!autoMatchSize || !open || !control.connected || inputReadOnly) return;
    const el = viewportContainerRef.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    let timer: number | null = null;
    const observer = new ResizeObserver(() => {
      if (timer !== null) window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        timer = null;
        matchWindowSize();
      }, 300);
    });
    observer.observe(el);
    return () => {
      observer.disconnect();
      if (timer !== null) window.clearTimeout(timer);
    };
  }, [autoMatchSize, open, control.connected, inputReadOnly, matchWindowSize]);

  const refreshTransferFiles = useCallback(async () => {
    const reqTarget = targetRef.current;
    if (filesInFlightTargetRef.current === reqTarget) return;
    const seq = ++filesReqSeqRef.current;
    filesInFlightTargetRef.current = reqTarget;
    setFilesLoading(true);
    setFilesError('');
    try {
      const items = await listDesktopFiles(reqTarget);
      if (seq !== filesReqSeqRef.current) return;
      setTransferFiles(items);
    } catch (err) {
      if (seq !== filesReqSeqRef.current) return;
      setFilesError(err instanceof Error ? err.message : t('deskConnectFailed'));
    } finally {
      if (seq === filesReqSeqRef.current) {
        filesInFlightTargetRef.current = null;
        setFilesLoading(false);
      }
    }
  }, [t]);

  useEffect(() => {
    if (filesPopOpen && open) {
      void refreshTransferFiles();
    }
  }, [filesPopOpen, open, target, refreshTransferFiles]);

  const handleUploadFiles = useCallback(
    async (fileList: FileList | File[]) => {
      if (inputReadOnly) return;
      const files = Array.from(fileList);
      if (files.length === 0) return;
      for (const file of files) {
        showToast(t('deskFilesUploading', { name: file.name, pct: 0 }), 0);
        try {
          await uploadDesktopFile(targetRef.current, file, (pct) => {
            showToast(t('deskFilesUploading', { name: file.name, pct }), 0);
          });
          showToast(t('deskFilesUploaded', { name: file.name }), 2600);
        } catch (err) {
          const msg = err instanceof Error ? err.message : 'error';
          showToast(t('deskFilesUploadFailed', { error: msg }), 4000);
        }
      }
      if (filesPopOpen) {
        void refreshTransferFiles();
      }
    },
    [filesPopOpen, inputReadOnly, refreshTransferFiles, showToast, lang]
  );

  const handleScreenshot = useCallback(() => {
    const canvas = canvasRef.current;
    if (!canvas || !canvas.width || !canvas.height) return;
    canvas.toBlob((blob) => {
      if (!blob) return;
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = buildDesktopScreenshotFilename();
      document.body.appendChild(a);
      a.click();
      a.remove();
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      showToast(t('deskScreenshotSaved'), 2000);
    }, 'image/png');
  }, [showToast, lang]);

  const togglePointerLock = useCallback(() => {
    if (inputReadOnly) return;
    if (document.pointerLockElement === canvasRef.current) {
      try {
        document.exitPointerLock?.();
      } catch {}
      return;
    }
    try {
      canvasRef.current?.requestPointerLock?.();
    } catch {}
  }, [inputReadOnly]);

  const zoomByFactor = useCallback((factor: number) => {
    const box = viewportContainerRef.current?.getBoundingClientRect();
    const boxW = box?.width || 1;
    const boxH = box?.height || 1;
    setZoom1(false);
    const next = applyViewportZoom(viewportRef.current, factor, boxW / 2, boxH / 2, 0, 0, boxW, boxH);
    viewportRef.current = next;
    setViewport(next);
  }, []);

  const resetZoom = useCallback(() => {
    setZoom1(false);
    setPanMode(false);
    viewportRef.current = INITIAL_VIEWPORT;
    setViewport(INITIAL_VIEWPORT);
  }, []);

  const otherTargets = useMemo(
    () =>
      targets.filter(
        (tr) => tr.id !== target && !isSelfControlDesktopTarget(tr.id, { selfHostId, clientSameHost, targets })
      ),
    [targets, target, selfHostId, clientSameHost]
  );
  const firstOtherTarget = otherTargets[0] || null;
  const activeTakeover = useMemo(
    () => takeovers.find((to) => !resolvingTakeoverIds[to.id] && matchesTakeoverTarget(to, target, targets)) || null,
    [takeovers, resolvingTakeoverIds, target, targets]
  );
  const [expandedTakeoverId, setExpandedTakeoverId] = useState<string | null>(null);
  const activeTakeoverBotLabel = (activeTakeover?.botName || '').trim();
  const activeTakeoverDevice = activeTakeover
    ? resolveTakeoverDeviceName(activeTakeover, undefined, targets)
    : '';
  const activeTakeoverTitle = [t('takeoverTitle'), activeTakeoverDevice, activeTakeoverBotLabel]
    .filter((part, idx, arr) => Boolean(part) && arr.indexOf(part) === idx)
    .join(' · ');
  const activeTakeoverReason = (activeTakeover?.reason || '').trim();
  const activeTakeoverLongReason = isExtremeTakeoverReason(activeTakeoverReason);
  const activeTakeoverExpanded = Boolean(activeTakeover && expandedTakeoverId === activeTakeover.id);
  const effectiveRtt = rtt || control.controlRttMs;
  healthMetricsRef.current = { fps, rtt: effectiveRtt, bitrate: liveBitrateKbps || bitrateKbps };

  useEffect(() => {
    if (!open) {
      setHealthSamples([]);
      return;
    }
    const timer = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return;
      const m = healthMetricsRef.current;
      setHealthSamples((prev) =>
        appendHealthSample(prev, {
          ts: Date.now(),
          fps: m.fps,
          rttMs: m.rtt,
          droppedFrames: 0,
          bitrateKbps: m.bitrate,
        })
      );
    }, 1000);
    return () => window.clearInterval(timer);
  }, [open]);
  const effectiveRes =
    resLabel && resLabel !== '—'
      ? resLabel
      : control.displayMetrics && control.displayMetrics.pixelWidth > 0 && control.displayMetrics.pixelHeight > 0
        ? `${control.displayMetrics.pixelWidth}×${control.displayMetrics.pixelHeight}`
        : '—';

  const codecBadge =
    session.activeCodec === 'hevc'
      ? 'HEVC'
      : session.activeCodec === 'h264'
        ? 'H.264'
        : session.activeCodec === 'jpeg'
          ? 'JPEG'
          : 'H.264';
  const isDisplayUnavailable =
    session.state === 'error' &&
    (session.errorCode === 'screen_locked' || session.errorCode === 'display_asleep');
  const isAsleepOrUnavailable =
    isDisplayUnavailable || (session.state === 'error' && session.errorCode === 'asleep');
  const dotClass =
    session.state === 'streaming' || (session.state === 'degraded_polling' && hasRenderedFrame)
      ? 'd-dot ok'
      : session.state === 'waiting_first_frame' || session.state === 'reconnecting'
        ? 'd-dot warn'
        : session.state === 'blocked_permission' || (session.state === 'error' && !isAsleepOrUnavailable)
          ? 'd-dot err'
          : 'd-dot';
  const isLiveStream = session.state === 'streaming' || (session.state === 'degraded_polling' && hasRenderedFrame);
  const connectionStatusShort = (() => {
    switch (session.state) {
      case 'streaming':
        return t('deskStatusConnected');
      case 'degraded_polling':
        return hasRenderedFrame ? t('deskStatusCompat') : t('deskStatusConnecting');
      case 'connecting':
        return t('deskStatusConnecting');
      case 'waiting_first_frame':
        return t('deskStatusWaiting');
      case 'reconnecting':
        return t('deskStatusReconnecting');
      case 'paused':
        return t('deskStatusPaused');
      case 'blocked_permission':
        return t('deskStatusBlocked');
      case 'error':
        if (session.errorCode === 'screen_locked') return t('deskScreenLocked');
        if (session.errorCode === 'display_asleep' || session.errorCode === 'asleep') return t('deskSleeping');
        return t('deskStatusError');
      default:
        return t('deskStatusDisconnected');
    }
  })();

  const fpsLabel = formatDesktopFps(fps, isLiveStream);
  const bitrateLabel = formatDesktopBitrate(liveBitrateKbps, isLiveStream);
  const statusLabel = (() => {
    const prefix = isSelfControlTarget ? `${t('deskSelfControlViewOnlyBadge')} · ` : '';
    if (isLiveStream) {
      return `${prefix}${connectionStatusShort} · ${fpsLabel} · ${bitrateLabel}`;
    }
    return `${prefix}${connectionStatusShort}`;
  })();
  const healthDockLabels = useMemo<DesktopHealthDockLabels>(
    () => ({
      smoothTitle: t('deskHealthSmoothTitle'),
      jitterTitle: t('deskHealthJitterTitle'),
      lagTitle: t('deskHealthLagTitle'),
      reconnectingTitle: t('deskHealthReconnectingTitle'),
      smoothCause: t('deskHealthSmoothCause'),
      jitterCause: t('deskHealthJitterCause'),
      lagCause: t('deskHealthLagCause'),
      reconnectingCause: t('deskHealthReconnectingCause'),
      reconnectingShort: t('deskHealthReconnectingShort'),
      idleShort: t('deskHealthIdleShort'),
      liveStreamFallback: t('deskHealthLiveFallback'),
      waitingKeyframe: t('deskHealthWaitingKeyframe'),
      peakLabel: t('deskHealthPeak'),
      dropsLabel: t('deskHealthDrops'),
      noDropsLabel: t('deskHealthNoDrops'),
      controlsBtn: t('deskHealthControlsBtn'),
      retryBtn: t('deskHealthRetryBtn'),
      inspectBtn: t('deskHealthInspectBtn'),
      dismissLabel: t('deskHealthDismissLabel'),
      diagAriaLabel: t('deskHealthDiagAriaLabel'),
      closeLabel: t('close'),
      fpsLabel: t('deskHealthFps'),
      latencyLabel: t('deskHealthLatency'),
      bitrateLabel: t('deskHealthBitrate'),
      drops30sLabel: t('deskHealthDrops30s'),
      trend30sLabel: t('deskHealthTrend30s'),
      smoothModeOnBtn: t('deskHealthSmoothModeOnBtn'),
      lowerQualityBtn: t('deskHealthLowerQualityBtn'),
      reconnectNowBtn: t('deskHealthReconnectNowBtn'),
      refreshBtn: t('deskHealthRefreshBtn'),
      openControlsLabel: t('deskOpenControls'),
      openControlsSub: t('deskHealthOpenControlsSub'),
    }),
    [lang]
  );
  const modeDetailsLabel = (() => {
    if (session.state === 'degraded_polling' || transportMode === 'polling') {
      return t('deskFrameModeShort');
    }
    if (transportMode === 'v2-ws') {
      const presetInfo = activePreset ? ` (${activePreset}${bitrateKbps ? ` · ${bitrateKbps}k` : ''})` : '';
      return `v2 ${codecBadge}${presetInfo}`;
    }
    if (transportMode === 'v1-ws') {
      const presetInfo = activePreset ? ` (${activePreset}${bitrateKbps ? ` · ${bitrateKbps}k` : ''})` : '';
      return `${t('deskWsH264Mode')}${presetInfo}`;
    }
    return session.state;
  })();
  const isPassiveLoading =
    session.state === 'connecting' ||
    session.state === 'waiting_first_frame' ||
    (session.state === 'degraded_polling' && !hasRenderedFrame);
  const isInteractiveOverlay =
    session.state === 'paused' || session.state === 'blocked_permission' || session.state === 'error';
  const showCenterOverlay = isPassiveLoading || isInteractiveOverlay;
  const showConnectProgress = !setupBusy && !setupErr && isPassiveLoading;
  const connectPhase: 0 | 1 | 2 =
    session.state === 'waiting_first_frame' ? 1 : session.state === 'streaming' ? 2 : 0;
  const connectPercent = connectPhase === 2 ? '100%' : connectPhase === 1 ? '78%' : '34%';

  useEffect(() => {
    const nowStreaming = session.state === 'streaming';
    if (nowStreaming && !prevStreamingRef.current) {
      prevStreamingRef.current = true;
      setFrameRevealing(true);
      const timer = window.setTimeout(() => setFrameRevealing(false), 380);
      return () => window.clearTimeout(timer);
    }
    if (!nowStreaming) {
      prevStreamingRef.current = false;
      setFrameRevealing(false);
    }
  }, [session.state]);

  const centerMessageText = (() => {
    if (setupBusy) return t('deskInstalling');
    if (setupErr) return setupErr;
    if (session.state === 'connecting') return t('deskStateConnecting');
    if (session.state === 'waiting_first_frame') return t('deskStateWaitingFrame');
    if (session.state === 'degraded_polling') return t('deskStateConnecting');
    if (session.state === 'paused') return t('deskStatePaused');
    if (session.state === 'blocked_permission') return t('deskScreenRecordingDenied');
    if (session.state === 'error') {
      if (session.errorCode === 'asleep') return t('deskSleeping');
      if (session.errorCode === 'missing_deps') {
        return t('deskMissingDepsHint', { deps: session.errorMessage || 'Xvfb, openbox' });
      }
      const key = desktopErrorCodeToI18nKey(session.errorCode);
      if (key) return t(key);
      return session.errorMessage || t('deskConnectFailed');
    }
    return t(desktopStateToI18nKey(session.state));
  })();

  const showAccessibilityBanner =
    !isSelfControlTarget &&
    (control.accessibilityDenied || hostStatus?.accessibility === 'denied') &&
    !control.accessibilityDismissed &&
    session.state !== 'blocked_permission';
  const transientInputError =
    !isSelfControlTarget &&
    control.inputError &&
    control.inputError.code !== 'accessibility_denied' &&
    control.inputError.code !== 'screen_recording_denied' &&
    session.state !== 'blocked_permission'
      ? control.inputError
      : null;
  const transientInputErrorText = transientInputError
    ? (() => {
        if (transientInputError.code === 'control_held') {
          const holder =
            transientInputError.ownerClientName?.trim() ||
            (screen?.owner === 'human' ? screen.ownerClientName?.trim() : '');
          return holder ? t('deskControlHeldBy', { name: holder }) : t('deskControlHeld');
        }
        const key = desktopErrorCodeToI18nKey(transientInputError.code);
        return key ? t(key) : transientInputError.message || t('deskConnectFailed');
      })()
    : '';
  const showDimmedCanvas = hasRenderedFrame && (session.state === 'paused' || session.state === 'error');
  const windowScopeDisabled = transportMode === 'v2-ws' || transportMode === 'v1-ws';
  const handleManualRetry = () => {
    setSetupErr('');
    void manualRetry();
    control.reconnectControl();
  };
  const handleRefreshStream = () => {
    if (control.connected) {
      control.sendRefreshStream();
    }
    void refreshWindows();
    handleManualRetry();
  };
  const handleTypeClipboard = async () => {
    if (inputReadOnly) return;
    try {
      const txt = await navigator.clipboard?.readText();
      if (!txt) {
        showToast(t('deskClipboardEmpty'), 2000);
        return;
      }
      const sent = control.connected ? control.sendTypeText(txt) : false;
      if (!sent) {
        sendInput({ kind: 'text', text: txt });
      }
      showToast(t('deskClipboardTyped'), 2000);
    } catch {}
  };
  const handleReleaseStuckKeys = () => {
    setStickyMods(clearStickyModifiers());
    releaseStuckKeys();
    showToast(t('deskKeysReleased'), 2000);
  };
  const handleQualityPresetChange = (next: DesktopQualityPreset) => {
    setQualityPreset(next);
    try {
      window.localStorage.setItem('pebble.desktop.qualityPreset', next);
    } catch {}
  };
  const handleTargetFpsChange = (next: number) => {
    const clean = next === 15 || next === 30 || next === 60 || next === 120 ? next : 0;
    setTargetFps(clean);
    try {
      window.localStorage.setItem('pebble.desktop.targetFps', String(clean));
    } catch {}
  };
  const toggleSwapCmdCtrl = () => {
    const next: DesktopKeyMapMode = swapCmdCtrlActive ? 'raw' : 'swap_cmd_ctrl';
    setKeyMapMode(next);
    try {
      window.localStorage.setItem('pebble.desktop.keyMapMode', next);
    } catch {}
  };
  const handlePowerAction = (act: 'freeze' | 'wake') => {
    if (powerBusy) return;
    const prevStatus = hostStatusRef.current;
    const optimisticPower = act === 'freeze' ? 'frozen' : 'running';
    setPowerBusy(true);
    if (prevStatus) {
      const nextStatus: DesktopHostStatus = { ...prevStatus, powerState: optimisticPower };
      hostStatusRef.current = nextStatus;
      setHostStatus(nextStatus);
    }
    if (act === 'freeze') {
      stopStreams();
      markSleeping();
    } else {
      handleManualRetry();
    }
    void api<{ status?: DesktopHostStatus }>('/api/desktop/power', {
      method: 'POST',
      body: { target: targetRef.current, action: act },
    })
      .then((res) => {
        if (res.status) {
          hostStatusRef.current = res.status;
          setHostStatus(res.status);
        }
        if (act === 'wake' && openRef.current) {
          handleManualRetry();
        }
      })
      .catch(() => {
        if (prevStatus) {
          hostStatusRef.current = prevStatus;
          setHostStatus(prevStatus);
        }
      })
      .finally(() => {
        setPowerBusy(false);
      });
  };
  const handleWakeVirtual = () => {
    handlePowerAction('wake');
  };

  const sendKeyWithSticky = (key: string, code: string) => {
    const { active, next } = consumeStickyModifiers(stickyMods);
    if (next !== stickyMods) {
      setStickyMods(next);
    }
    sendInput(
      applyStickyModifiersToKeyEvent(
        {
          kind: 'key',
          key,
          code,
        },
        active
      )
    );
  };

  const pasteClipboardText = async () => {
    const pushed = await pushLocalClipboard(true);
    if (pushed) {
      sendInput(buildRemoteQuickShortcut('paste', isRemoteMac));
      return;
    }
    try {
      const txt = await navigator.clipboard?.readText();
      if (!txt) return;
      control.sendClipboardSet(txt);
      sendInput({ kind: 'text', text: txt });
    } catch {}
  };

  const submitText = () => {
    if (!typeDraft) {
      sendKeyWithSticky('Return', 'Enter');
      return;
    }
    sendInput({ kind: 'text', text: typeDraft });
    setTypeDraft('');
  };

  const physicalTargets = useMemo(() => filterPhysicalDesktopTargets(targets), [targets]);
  const isVirtualTarget = isVirtualDesktopTarget(target);
  const activeVirtualSlot = extractVirtualDesktopSlot(target);
  const basePhysicalTarget = useMemo(
    () => resolveBasePhysicalTarget(target, physicalTargets, selfHostId),
    [target, physicalTargets, selfHostId]
  );
  const matchedMachine = useMemo(
    () => findMachineForDesktopTarget(basePhysicalTarget, machines, selfHostId),
    [basePhysicalTarget, machines, selfHostId]
  );
  const activeVirtualScreens = useMemo(() => {
    const source =
      liveVirtualScreensByBase[basePhysicalTarget] !== undefined
        ? liveVirtualScreensByBase[basePhysicalTarget]
        : matchedMachine?.virtualScreens || [];
    return filterActiveVirtualScreens(source);
  }, [basePhysicalTarget, liveVirtualScreensByBase, matchedMachine]);

  useEffect(() => {
    virtualFallbackHandledRef.current = '';
    setDisplayMenuOpen(false);
  }, [target]);

  useEffect(() => {
    if (!isVirtualTarget && control.displays.length > 0) {
      physicalDisplaysByBaseRef.current[basePhysicalTarget] = control.displays;
    }
  }, [isVirtualTarget, basePhysicalTarget, control.displays]);

  useEffect(() => {
    if (isVirtualTarget || !control.connected || control.displays.length === 0) return;
    const pendingId = pendingPhysicalDisplayIdRef.current;
    if (!pendingId) return;
    pendingPhysicalDisplayIdRef.current = '';
    if (
      control.displays.some((d) => d.id === pendingId) &&
      control.activeDisplayId !== pendingId
    ) {
      control.sendSwitchDisplay(pendingId);
    }
  }, [isVirtualTarget, control.connected, control.displays, control.activeDisplayId, control]);

  useEffect(() => {
    if (!displayMenuOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      if (!displayMenuWrapRef.current?.contains(e.target as Node)) {
        setDisplayMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setDisplayMenuOpen(false);
      }
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [displayMenuOpen]);

  const effectivePhysicalDisplays: DesktopDisplayInfo[] = useMemo(() => {
    if (!isVirtualTarget && control.displays.length > 0) {
      return control.displays;
    }
    const cached = physicalDisplaysByBaseRef.current[basePhysicalTarget];
    if (cached && cached.length > 0) {
      return cached;
    }
    if (isVirtualTarget) {
      return [
        {
          id: '__physical__',
          name: t('deskPhysicalDisplay'),
          width: 0,
          height: 0,
          primary: true,
          active: false,
        },
      ];
    }
    return [];
  }, [isVirtualTarget, control.displays, basePhysicalTarget, lang]);

  const hasMultipleScreens =
    effectivePhysicalDisplays.length + activeVirtualScreens.length > 1 || isVirtualTarget;

  const formatVirtualScreenLabel = (vs: DesktopMachineVirtualScreen): string => {
    const slotName = (vs.slot || vs.name || vs.id).trim();
    const isFrozen = (vs.powerState || '').trim().toLowerCase() === 'frozen';
    return t(isFrozen ? 'deskVirtualScreenFrozen' : 'deskVirtualScreenRunning', {
      name: slotName,
    });
  };

  const formatPhysicalDisplayLabel = (d: DesktopDisplayInfo, idx: number): string => {
    const label = (d.name || '').trim() || `${t('deskDisplay')} ${idx + 1}`;
    const suffix = d.primary && effectivePhysicalDisplays.length > 1 ? ` (${t('deskDisplayPrimary')})` : '';
    return `${label}${suffix}`;
  };

  const activeScreenShortLabel = useMemo(() => {
    if (isVirtualTarget) {
      const matched = activeVirtualScreens.find(
        (vs) => vs.id === target || (vs.slot && vs.slot === activeVirtualSlot)
      );
      if (matched) return formatVirtualScreenLabel(matched);
      return t(
        hostStatus?.powerState === 'frozen'
          ? 'deskVirtualScreenFrozen'
          : 'deskVirtualScreenRunning',
        { name: activeVirtualSlot || target }
      );
    }
    const idx = effectivePhysicalDisplays.findIndex(
      (d) => d.id === control.activeDisplayId || (!control.activeDisplayId && d.primary)
    );
    const activeDisp = effectivePhysicalDisplays[idx >= 0 ? idx : 0];
    if (activeDisp) {
      return formatPhysicalDisplayLabel(activeDisp, idx >= 0 ? idx : 0);
    }
    return t('deskPhysicalDisplay');
  }, [
    isVirtualTarget,
    activeVirtualScreens,
    target,
    activeVirtualSlot,
    hostStatus?.powerState,
    effectivePhysicalDisplays,
    control.activeDisplayId,
    lang,
  ]);

  const currentUnifiedDisplayValue = useMemo(() => {
    if (isVirtualTarget) {
      const matched = activeVirtualScreens.find(
        (vs) => vs.id === target || (vs.slot && vs.slot === activeVirtualSlot)
      );
      return `virt:${matched?.id || target}`;
    }
    const activeId = control.activeDisplayId || effectivePhysicalDisplays[0]?.id || '__physical__';
    return `phys:${activeId}`;
  }, [isVirtualTarget, activeVirtualScreens, target, activeVirtualSlot, control.activeDisplayId, effectivePhysicalDisplays]);

  const handleSelectPhysicalDisplay = (displayId: string) => {
    setDisplayMenuOpen(false);
    if (!isVirtualTarget) {
      if (displayId && displayId !== '__physical__') {
        control.sendSwitchDisplay(displayId);
      }
      return;
    }
    pendingPhysicalDisplayIdRef.current = displayId === '__physical__' ? '' : displayId;
    setSelectedWindowId('');
    onChangeTarget(basePhysicalTarget);
  };

  const handleSelectVirtualScreen = (vs: DesktopMachineVirtualScreen) => {
    setDisplayMenuOpen(false);
    pendingPhysicalDisplayIdRef.current = '';
    if (vs.id === target) return;
    setSelectedWindowId('');
    onChangeTarget(vs.id);
  };

  const isRemoteMac = control.platform.toLowerCase().includes('darwin');
  const isTouchZoomed = isViewportZoomed(viewport);
  const canvasStyle: React.CSSProperties = {
    cursor: inputReadOnly ? 'default' : panMode && isTouchZoomed ? 'grab' : control.cursorShapeRef.current,
    ...(isTouchZoomed
      ? { transform: `translate(${viewportRef.current.offsetX}px, ${viewportRef.current.offsetY}px) scale(${viewportRef.current.scale})` }
      : {}),
  };

  const handleStageDragEnter = (e: React.DragEvent<HTMLDivElement>) => {
    if (inputReadOnly || !supportsV2) return;
    if (!e.dataTransfer?.types?.includes('Files')) return;
    e.preventDefault();
    dragDepthRef.current += 1;
    setDropActive(true);
  };

  const handleStageDragOver = (e: React.DragEvent<HTMLDivElement>) => {
    if (inputReadOnly || !supportsV2) return;
    if (!e.dataTransfer?.types?.includes('Files')) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
  };

  const handleStageDragLeave = (e: React.DragEvent<HTMLDivElement>) => {
    if (!dropActive) return;
    e.preventDefault();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) {
      setDropActive(false);
    }
  };

  const handleStageDrop = (e: React.DragEvent<HTMLDivElement>) => {
    if (inputReadOnly || !supportsV2) return;
    e.preventDefault();
    dragDepthRef.current = 0;
    setDropActive(false);
    if (e.dataTransfer?.files && e.dataTransfer.files.length > 0) {
      void handleUploadFiles(e.dataTransfer.files);
    }
  };

  return (
    <section id="deskPane" className="desk-pane" aria-label={t('remoteDesktop')} hidden={!open}>
      <div
        ref={stageRef}
        id="deskStage"
        className="desk-stage"
        onDragEnter={handleStageDragEnter}
        onDragOver={handleStageDragOver}
        onDragLeave={handleStageDragLeave}
        onDrop={handleStageDrop}
      >
        <input
          ref={fileInputRef}
          id="deskFileInput"
          type="file"
          multiple
          hidden
          onChange={(e) => {
            if (e.target.files && e.target.files.length > 0) {
              void handleUploadFiles(e.target.files);
            }
            e.target.value = '';
          }}
        />
        <div ref={viewportContainerRef} id="deskViewport" className={`desk-viewport${zoom1 ? ' zoom1' : ''}`}>
          {!inputReadOnly && (
            <textarea
              ref={imeInputRef}
              id="deskImeProxy"
              className="desk-ime-proxy"
              aria-label={t('deskImeInput')}
              autoComplete="off"
              autoCorrect="off"
              autoCapitalize="off"
              spellCheck={false}
              tabIndex={-1}
              {...imeHandlers}
            />
          )}
          <canvas
            ref={canvasRef}
            id="deskCanvas"
            draggable={false}
            className={`desk-media${showDimmedCanvas ? ' dimmed' : ''}${inputReadOnly ? ' readonly' : ''}${panMode && isTouchZoomed ? ' panning' : ''}${frameRevealing && !isTouchZoomed ? ' revealing' : ''}`}
            style={canvasStyle}
            tabIndex={inputReadOnly ? -1 : 0}
            data-desk-stage=""
            {...mediaHandlers}
            onContextMenu={(e) => {
              if (inputReadOnly && isSelfControlTarget) {
                e.preventDefault();
                setViewOnlyDialogOpen(true);
                return;
              }
              mediaHandlers.onContextMenu(e);
            }}
          />
        </div>

        {dropActive && (
          <div id="deskDropOverlay" className="d-drop-overlay" aria-live="polite">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
              <polyline points="17 8 12 3 7 8" />
              <line x1="12" y1="3" x2="12" y2="15" />
            </svg>
            <span>{t('deskFilesDropHint')}</span>
          </div>
        )}

        <div id="deskCenterMsg" className={`d-center-msg${isInteractiveOverlay ? ' interactive' : ' passthrough'}`} hidden={!showCenterOverlay}>
          {showConnectProgress ? (
            <div
              className={`d-conn-wrap phase-${connectPhase}`}
              role="progressbar"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={connectPhase === 1 ? 78 : 34}
              aria-label={centerMessageText}
            >
              <div className="d-conn-track-wrap">
                <div className="d-conn-track">
                  <div className="d-conn-fill" />
                </div>
                <div className="d-conn-nodes" aria-hidden="true">
                  {[0, 1, 2].map((idx) => (
                    <span
                      key={idx}
                      className={`d-conn-node${idx < connectPhase ? ' done' : idx === connectPhase ? ' active' : ''}`}
                    />
                  ))}
                </div>
              </div>
              <div className="d-conn-meta">
                <div id="deskCenterText" className="d-conn-label">{centerMessageText}</div>
                <span className="d-conn-pct">{connectPercent}</span>
              </div>
            </div>
          ) : (
            <div className="d-center-head">
              {setupBusy && <span className="d-spinner" aria-hidden="true" />}
              <div id="deskCenterText">{centerMessageText}</div>
            </div>
          )}

          {session.state === 'blocked_permission' && (
            <div className="d-hint">{t('deskRestartToApplyPerm')}</div>
          )}

          {session.state === 'error' && hostStatus?.installable && hostStatus?.supported === false && (
            <div className="desk-setup-box">
              <button
                type="button"
                id="deskSetupBtn"
                className="btn go"
                disabled={setupBusy}
                onClick={async () => {
                  setSetupBusy(true);
                  setSetupErr('');
                  try {
                    await api('/api/desktop/setup', { method: 'POST', body: { target: targetRef.current } });
                    handleManualRetry();
                  } catch (err) {
                    setSetupErr(err instanceof Error ? err.message : t('deskConnectFailed'));
                  } finally {
                    setSetupBusy(false);
                  }
                }}
              >
                {setupBusy ? t('deskInstalling') : t('deskSetupBtn')}
              </button>
              {installCmdHint && <code className="desk-setup-cmd">{installCmdHint}</code>}
            </div>
          )}

          {isInteractiveOverlay && (
            <div className="row-inline-sm row-wrap d-center-actions">
              {session.state === 'paused' && (
                <button type="button" id="deskResumeBtn" className="btn go" onClick={() => resumeStream()}>
                  {t('rippleResumeAction')}
                </button>
              )}

              {session.state === 'blocked_permission' && onOpenPermissions && (
                <button type="button" id="deskGoPermsBtn" className="btn go" onClick={onOpenPermissions}>
                  {t('deskPermOpenSettings')}
                </button>
              )}

              {session.state === 'error' && session.errorCode === 'asleep' && hostStatus?.virtual && (
                <button type="button" id="deskWakeOverlayBtn" className="btn go" onClick={() => void handleWakeVirtual()}>
                  {t('deskWakeBtn')}
                </button>
              )}

              {(session.state === 'blocked_permission' || session.state === 'error') && (
                <button
                  type="button"
                  id="deskRetryBtn"
                  className={session.state === 'error' ? 'btn go' : 'btn'}
                  onClick={handleManualRetry}
                >
                  {t('retryConnect')}
                </button>
              )}

              {session.state === 'error' &&
                !isAsleepOrUnavailable &&
                session.errorCode !== 'missing_deps' && (
                <button type="button" id="deskCompatBtn" className="btn" onClick={() => switchToCompatMode()}>
                  {t('deskSwitchCompat')}
                </button>
              )}
            </div>
          )}
        </div>

        {/* Contextual top banners only (Scheme B1: zero persistent top bar) */}
        {(viewOnly || statsHudOpen || activeDeskTarget?.temporary || activeTakeover || isTouchZoomed || zoom1) && (
          <div className="d-top-stack">
            <div className="d-top-row">
              {viewOnly && (
                <span id="deskViewOnlyPill" className="d-readonly-pill" role="status" aria-live="polite">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z" />
                    <circle cx="12" cy="12" r="3" />
                  </svg>
                  <span>{control.controlTakenOver ? t('deskViewOnlyTakenOver') : t('deskViewOnlyActive')}</span>
                  {!isSelfControlTarget && (
                    <button
                      type="button"
                      className="d-btn on"
                      onClick={() => {
                        setViewOnly(false);
                        control.sendTakeOverControl();
                      }}
                    >
                      {t('deskTakeOverControl')}
                    </button>
                  )}
                </span>
              )}

              {(isTouchZoomed || zoom1) && (
                <button
                  type="button"
                  id="deskZoomResetPill"
                  className="d-pill d-zoom-pill"
                  title={t('deskResetZoom')}
                  onClick={() => {
                    if (isTouchZoomed) {
                      resetZoom();
                    } else {
                      setZoom1(false);
                    }
                  }}
                >
                  {isTouchZoomed ? `${Math.round(viewport.scale * 100)}%` : '1:1'}
                </button>
              )}
            </div>

            {statsHudOpen && (
              <div id="deskStatsHud" className="d-stats-hud" role="status" aria-label={t('deskStatsHud')}>
                <span className="d-stats-item">
                  <span className="d-stats-k">{t('deskLatency')}</span>
                  <span className="d-stats-v">{effectiveRtt ? `${effectiveRtt} ms` : '—'}</span>
                </span>
                <span className="d-stats-item">
                  <span className="d-stats-k">{t('deskInfoFps')}</span>
                  <span className="d-stats-v">{fpsLabel}</span>
                </span>
                <span className="d-stats-item">
                  <span className="d-stats-k">{t('deskResolution')}</span>
                  <span className="d-stats-v">{effectiveRes}</span>
                </span>
                <span className="d-stats-item">
                  <span className="d-stats-k">{t('deskInfoBitrate')}</span>
                  <span className="d-stats-v">{bitrateLabel}</span>
                </span>
                <span className="d-stats-item">
                  <span className="d-stats-k">{t('deskQualityPreset')}</span>
                  <span className="d-stats-v">{(activePreset || qualityPreset || 'auto').toUpperCase()}</span>
                </span>
              </div>
            )}

            {activeDeskTarget?.temporary && (
              <div className="d-pill top-alert temp-target">
                <span className="text-wrap-word">
                  {t('tempDesktopBanner', { name: activeDeskTarget.name || activeDeskTarget.target })}
                </span>
                <button type="button" className="btn" onClick={() => onChangeTarget('local')}>
                  {t('switchBackLocal')}
                </button>
              </div>
            )}

            {activeTakeover && (
              <div id="deskAlert" className={`d-pill top-alert takeover${activeTakeoverExpanded ? ' expanded' : ''}`}>
                <div className="d-takeover-row">
                  <div className="d-takeover-head">
                    <svg className="d-takeover-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M18 11V6a2 2 0 0 0-4 0v4" />
                      <path d="M14 10V4a2 2 0 0 0-4 0v6" />
                      <path d="M10 10.5V6a2 2 0 0 0-4 0v8" />
                      <path d="M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.9-5.7-2.8L3.4 14a2 2 0 0 1 3.1-2.5L6 12" />
                    </svg>
                    <span className="d-takeover-title">{activeTakeoverTitle}</span>
                  </div>
                  <button
                    type="button"
                    id="deskAlertBtn"
                    className="btn go"
                    onClick={() => {
                      const targetTakeover = activeTakeover;
                      setResolvingTakeoverIds((prev) => ({ ...prev, [targetTakeover.id]: true }));
                      void onResolveTakeover(targetTakeover).catch(() => {
                        setResolvingTakeoverIds((prev) => {
                          const next = { ...prev };
                          delete next[targetTakeover.id];
                          return next;
                        });
                      });
                    }}
                  >
                    {t('resumeAI')}
                  </button>
                </div>
                {activeTakeoverReason && (
                  <div className="d-takeover-reason-wrap">
                    <div id="deskAlertText" className={`d-takeover-reason${activeTakeoverLongReason && !activeTakeoverExpanded ? ' is-clamped' : ''}`}>
                      {activeTakeoverReason}
                    </div>
                    {activeTakeoverLongReason && (
                      <button
                        type="button"
                        className="d-takeover-toggle"
                        aria-expanded={activeTakeoverExpanded}
                        onClick={() => setExpandedTakeoverId((cur) => (cur === activeTakeover.id ? null : activeTakeover.id))}
                      >
                        {t(activeTakeoverExpanded ? 'collapse' : 'expand')}
                      </button>
                    )}
                  </div>
                )}
              </div>
            )}
          </div>
        )}

        {(session.state === 'reconnecting' || showAccessibilityBanner || transientInputError || statusToast) && (
          <div className="d-bottom-stack">
            {statusToast && (
              <div id="deskToastBar" className="d-pill d-toast-bar" role="status" aria-live="polite">
                <span>{statusToast}</span>
              </div>
            )}

            {session.state === 'reconnecting' && (
              <div id="deskReconnectBar" className="d-pill bottom-bar">
                <span className="d-spinner" aria-hidden="true" />
                <span>{t('deskStateReconnecting')}</span>
                <button type="button" className="btn" onClick={handleManualRetry}>
                  {t('retryConnect')}
                </button>
              </div>
            )}

            {showAccessibilityBanner && (
              <div id="deskAccessibilityBar" className="d-pill bottom-bar warn">
                <div className="d-bottom-text">
                  <span>{t('deskAccessibilityDenied')}</span>
                  <span className="d-hint">{t('deskRestartToApplyPerm')}</span>
                </div>
                <div className="row-inline-sm">
                  {onOpenPermissions && (
                    <button type="button" className="btn go" onClick={onOpenPermissions}>
                      {t('deskPermOpenSettings')}
                    </button>
                  )}
                  <button
                    type="button"
                    className="d-btn"
                    title={t('dismiss')}
                    aria-label={t('dismiss')}
                    onClick={control.dismissAccessibilityBanner}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
                      <path d="M6 6l12 12M18 6 6 18" />
                    </svg>
                  </button>
                </div>
              </div>
            )}

            {transientInputError && (
              <div id="deskInputErrBar" className="d-pill bottom-bar">
                <span className="text-wrap-word">{transientInputErrorText}</span>
                <button
                  type="button"
                  className="d-btn"
                  title={t('dismiss')}
                  aria-label={t('dismiss')}
                  onClick={control.clearInputError}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
                    <path d="M6 6l12 12M18 6 6 18" />
                  </svg>
                </button>
              </div>
            )}
          </div>
        )}

        {/* Floating Keyboard / Type & Files overlays (on touch devices, strictly follows actual soft keyboard) */}
        {(showTypeBarVisibly || awaitingMobileSoftKeyboard || filesPopOpen) && (
          <div
            className={`d-pill d-float-pop${awaitingMobileSoftKeyboard && !filesPopOpen ? ' is-awaiting-kbd' : ''}`}
            style={softKbdStyle}
          >
            <div id="deskTypePop" className="d-type-pop" hidden={!showTypeBarVisibly && !awaitingMobileSoftKeyboard}>
              <div className="d-pop-head">
                <span className="d-pop-title">{t('textInput')}</span>
                <button
                  type="button"
                  className="d-btn"
                  aria-label={t('close')}
                  onClick={dismissDesktopKeyboardBar}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
                    <path d="M6 6l12 12M18 6 6 18" />
                  </svg>
                </button>
              </div>
            <div
              className="d-key-strip"
              role="toolbar"
              aria-label={t('textInput')}
              onMouseDown={(e) => e.preventDefault()}
            >
              <button
                type="button"
                className={`d-key-chip${stickyMods.ctrl ? ' on' : ''}`}
                aria-pressed={stickyMods.ctrl}
                onClick={() => setStickyMods((m) => toggleStickyModifier(m, 'ctrl'))}
              >
                {isRemoteMac ? '⌃' : 'Ctrl'}
              </button>
              <button
                type="button"
                className={`d-key-chip${stickyMods.alt ? ' on' : ''}`}
                aria-pressed={stickyMods.alt}
                onClick={() => setStickyMods((m) => toggleStickyModifier(m, 'alt'))}
              >
                {isRemoteMac ? '⌥' : 'Alt'}
              </button>
              <button
                type="button"
                className={`d-key-chip${stickyMods.meta ? ' on' : ''}`}
                aria-pressed={stickyMods.meta}
                onClick={() => setStickyMods((m) => toggleStickyModifier(m, 'meta'))}
              >
                {isRemoteMac ? '⌘' : 'Win'}
              </button>
              <button
                type="button"
                className={`d-key-chip${stickyMods.shift ? ' on' : ''}`}
                aria-pressed={stickyMods.shift}
                onClick={() => setStickyMods((m) => toggleStickyModifier(m, 'shift'))}
              >
                ⇧
              </button>
              <button type="button" className="d-key-chip" onClick={() => sendKeyWithSticky('Escape', 'Escape')}>
                Esc
              </button>
              <button type="button" className="d-key-chip" onClick={() => sendKeyWithSticky('Tab', 'Tab')}>
                Tab
              </button>
              <button type="button" className="d-key-chip" aria-label="Arrow Left" onClick={() => sendKeyWithSticky('ArrowLeft', 'ArrowLeft')}>
                ←
              </button>
              <button type="button" className="d-key-chip" aria-label="Arrow Up" onClick={() => sendKeyWithSticky('ArrowUp', 'ArrowUp')}>
                ↑
              </button>
              <button type="button" className="d-key-chip" aria-label="Arrow Down" onClick={() => sendKeyWithSticky('ArrowDown', 'ArrowDown')}>
                ↓
              </button>
              <button type="button" className="d-key-chip" aria-label="Arrow Right" onClick={() => sendKeyWithSticky('ArrowRight', 'ArrowRight')}>
                →
              </button>
              <button type="button" className="d-key-chip" onClick={() => sendKeyWithSticky('Home', 'Home')}>
                Home
              </button>
              <button type="button" className="d-key-chip" onClick={() => sendKeyWithSticky('End', 'End')}>
                End
              </button>
              <button type="button" className="d-key-chip" onClick={() => sendKeyWithSticky('PageUp', 'PageUp')}>
                PgUp
              </button>
              <button type="button" className="d-key-chip" onClick={() => sendKeyWithSticky('PageDown', 'PageDown')}>
                PgDn
              </button>
              <button type="button" className="d-key-chip" onClick={() => sendKeyWithSticky('Delete', 'Delete')}>
                Del
              </button>
              <button
                type="button"
                id="deskFnKeysBtn"
                className={`d-key-chip${fnRowOpen ? ' on' : ''}`}
                aria-pressed={fnRowOpen}
                title={t('deskFnKeys')}
                onClick={() => setFnRowOpen((v) => !v)}
              >
                Fn
              </button>
              <button
                type="button"
                id="deskTypeBarClipboardBtn"
                className="d-key-chip"
                title={t('deskTypeClipboard')}
                onClick={() => void handleTypeClipboard()}
              >
                {t('deskTypeClipboard')}
              </button>
              <button
                type="button"
                className="d-key-chip"
                title={t('deskRemoteLauncher')}
                onClick={() => sendInput(buildRemoteQuickShortcut('spotlight', isRemoteMac))}
              >
                {isRemoteMac ? '⌘Space' : 'Ctrl+Space'}
              </button>
              <button
                type="button"
                className="d-key-chip"
                title={t('deskSwitchWindow')}
                onClick={() => sendInput(buildRemoteQuickShortcut('switch_window', isRemoteMac))}
              >
                {t('deskSwitchWindow')}
              </button>
              <button
                type="button"
                className="d-key-chip"
                title={`${t('deskSpaceLeft')} (⌃⌥⌘←)`}
                onClick={() => sendInput(buildRemoteGestureEvent('space_left'))}
              >
                {t('deskSpaceLeft')}
              </button>
              <button
                type="button"
                className="d-key-chip"
                title={`${t('deskMissionControl')} (⌃⌥⌘↑)`}
                onClick={() => sendInput(buildRemoteGestureEvent('mission_control'))}
              >
                {t('deskMissionControl')}
              </button>
              <button
                type="button"
                className="d-key-chip"
                title={`${t('deskSpaceRight')} (⌃⌥⌘→)`}
                onClick={() => sendInput(buildRemoteGestureEvent('space_right'))}
              >
                {t('deskSpaceRight')}
              </button>
              <button
                type="button"
                className="d-key-chip"
                title={t('deskShortcutCtrlAltDel')}
                onClick={() => sendInput(buildRemoteQuickShortcut('ctrl_alt_del', isRemoteMac))}
              >
                {t('deskShortcutCtrlAltDel')}
              </button>
              <button
                type="button"
                className="d-key-chip"
                title={t('deskShortcutLockScreen')}
                onClick={() => sendInput(buildRemoteQuickShortcut('lock_screen', isRemoteMac))}
              >
                {t('deskShortcutLockScreen')}
              </button>
              <button
                type="button"
                className="d-key-chip"
                title={t('deskShortcutCopy')}
                onClick={() => {
                  sendInput(buildRemoteQuickShortcut('copy', isRemoteMac));
                  if (control.connected) {
                    window.setTimeout(() => control.sendClipboardGet(), 180);
                  }
                }}
              >
                {t('deskShortcutCopy')}
              </button>
              <button type="button" className="d-key-chip" onClick={() => void pasteClipboardText()}>
                {t('pasteClipboard')}
              </button>
              <button
                type="button"
                className="d-key-chip"
                onClick={() => sendInput({ kind: 'key', key: 'c', code: 'KeyC', ctrl: true })}
              >
                Ctrl+C
              </button>
              {control.connected && (
                <>
                  <button
                    type="button"
                    className="d-key-chip"
                    title={t('deskClipboardPull')}
                    onClick={() => control.sendClipboardGet()}
                  >
                    {t('deskClipboardPull')}
                  </button>
                  <button
                    type="button"
                    className="d-key-chip"
                    title={t('deskClipboardPush')}
                    onClick={() => {
                      void pushLocalClipboard(true);
                    }}
                  >
                    {t('deskClipboardPush')}
                  </button>
                </>
              )}
            </div>
            {fnRowOpen && (
              <div
                className="d-fn-strip"
                role="toolbar"
                aria-label={t('deskFnKeys')}
                onMouseDown={(e) => e.preventDefault()}
              >
                {DESKTOP_FUNCTION_KEYS.map((fnKey) => (
                  <button
                    key={fnKey}
                    type="button"
                    className="d-key-chip"
                    onClick={() => sendKeyWithSticky(fnKey, fnKey)}
                  >
                    {fnKey}
                  </button>
                ))}
              </div>
            )}
            <div className="d-type-row">
              <input
                ref={typeInRef}
                id="deskTypeIn"
                placeholder={t('deskTypePh')}
                autoComplete="off"
                value={typeDraft}
                onFocus={() => setTypeInputFocused(true)}
                onBlur={() => {
                  setTypeInputFocused(false);
                  if (softKeyboard.isCoarsePointer && !softKeyboard.open) {
                    dismissDesktopKeyboardBar();
                  }
                }}
                onChange={(e) => {
                  const next = e.target.value;
                  if (hasAnyStickyModifier(stickyMods)) {
                    const hit = extractShortcutKeyDelta(typeDraft, next);
                    if (hit) {
                      sendKeyWithSticky(hit.key, hit.code);
                      return;
                    }
                  }
                  setTypeDraft(next);
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    submitText();
                  } else if (e.key === 'Backspace' && !typeDraft && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    sendKeyWithSticky('Backspace', 'Backspace');
                  }
                }}
              />
              <button type="button" id="deskTypeSend" className="d-btn on" onClick={submitText}>
                {typeDraft ? t('send') : t('keyEnter')}
              </button>
            </div>
          </div>

          <div id="deskFilesPop" className="d-files-pop" hidden={!filesPopOpen}>
            <div className="d-pop-head">
              <span className="d-pop-title">{t('deskFiles')}</span>
              <div className="d-pop-acts">
                {!inputReadOnly && (
                  <button
                    type="button"
                    id="deskFilesUploadBtn"
                    className="d-key-chip"
                    onClick={() => fileInputRef.current?.click()}
                  >
                    {t('deskFilesUpload')}
                  </button>
                )}
                <button
                  type="button"
                  id="deskFilesRefreshBtn"
                  className="d-btn"
                  title={t('refreshStream')}
                  aria-label={t('refreshStream')}
                  onClick={() => void refreshTransferFiles()}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
                    <path d="M21 12a9 9 0 1 1-2.64-6.36" />
                    <path d="M21 3v6h-6" />
                  </svg>
                </button>
                <button
                  type="button"
                  className="d-btn"
                  aria-label={t('close')}
                  onClick={() => setFilesPopOpen(false)}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
                    <path d="M6 6l12 12M18 6 6 18" />
                  </svg>
                </button>
              </div>
            </div>
            <div className="d-files-list">
              {filesLoading ? (
                <div className="d-files-empty">{t('deskFilesLoading')}</div>
              ) : filesError ? (
                <div className="d-files-empty">{filesError}</div>
              ) : transferFiles.length === 0 ? (
                <div className="d-files-empty">{t('deskFilesEmpty')}</div>
              ) : (
                transferFiles.map((f) => (
                  <div key={f.path || f.name} className="d-file-row">
                    <div className="d-file-meta">
                      <span className="d-file-name" title={f.name}>
                        {f.name}
                      </span>
                      <span className="d-file-size">{formatFileSize(f.size)}</span>
                    </div>
                    <a
                      className="d-file-dl"
                      href={buildDesktopFileDownloadUrl(target, f.name)}
                      download={f.name}
                    >
                      {t('deskFilesDownload')}
                    </a>
                  </div>
                ))
              )}
            </div>
          </div>
        </div>
        )}

        {/* Floating Unified Display Switcher Quick Entry (Physical Displays + Same-Machine Active Virtual Screens) */}
        {hasMultipleScreens && !drawerOpen && !showTypeBarVisibly && !filesPopOpen && (
          <div ref={displayMenuWrapRef} className="d-display-fab-wrap">
            {displayMenuOpen && (
              <div
                id="deskDisplayMenu"
                className="d-pill d-display-menu"
                role="menu"
                aria-label={t('deskSwitchDisplay')}
              >
                {effectivePhysicalDisplays.length > 0 && (
                  <div className="d-display-sec">
                    <div className="d-display-sec-lbl">{t('deskPhysicalDisplaysSection')}</div>
                    {effectivePhysicalDisplays.map((d, idx) => {
                      const active =
                        !isVirtualTarget &&
                        (d.id === control.activeDisplayId ||
                          (!control.activeDisplayId && (d.primary || idx === 0)));
                      const label = formatPhysicalDisplayLabel(d, idx);
                      const dims = (d.width ?? 0) > 0 && (d.height ?? 0) > 0 ? `${d.width}×${d.height}` : '';
                      return (
                        <button
                          key={`phys:${d.id}`}
                          type="button"
                          role="menuitemradio"
                          aria-checked={active}
                          className={`d-display-opt${active ? ' on' : ''}`}
                          onClick={() => handleSelectPhysicalDisplay(d.id)}
                        >
                          <span className="d-display-opt-main">
                            <span className="d-display-opt-name">{label}</span>
                            {dims && <span className="d-display-opt-meta">{dims}</span>}
                          </span>
                          {active && (
                            <svg className="d-display-chk" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                              <polyline points="20 6 9 17 4 12" />
                            </svg>
                          )}
                        </button>
                      );
                    })}
                  </div>
                )}
                {activeVirtualScreens.length > 0 && (
                  <>
                    {effectivePhysicalDisplays.length > 0 && (
                      <div className="d-display-sep" role="separator" />
                    )}
                    <div className="d-display-sec">
                      <div className="d-display-sec-lbl">{t('deskVirtualScreensSection')}</div>
                      {activeVirtualScreens.map((vs) => {
                        const active =
                          isVirtualTarget &&
                          (vs.id === target || (Boolean(vs.slot) && vs.slot === activeVirtualSlot));
                        const label = formatVirtualScreenLabel(vs);
                        return (
                          <button
                            key={`virt:${vs.id}`}
                            type="button"
                            role="menuitemradio"
                            aria-checked={active}
                            className={`d-display-opt${active ? ' on' : ''}`}
                            onClick={() => handleSelectVirtualScreen(vs)}
                          >
                            <span className="d-display-opt-main">
                              <span className="d-display-opt-name">{label}</span>
                            </span>
                            {active && (
                              <svg className="d-display-chk" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                                <polyline points="20 6 9 17 4 12" />
                              </svg>
                            )}
                          </button>
                        );
                      })}
                    </div>
                  </>
                )}
              </div>
            )}
            <button
              type="button"
              id="deskDisplayFab"
              className={`d-pill d-display-fab${displayMenuOpen ? ' on' : ''}`}
              aria-label={t('deskSwitchDisplay')}
              title={t('deskSwitchDisplay')}
              aria-haspopup="menu"
              aria-expanded={displayMenuOpen}
              aria-controls="deskDisplayMenu"
              onClick={() => setDisplayMenuOpen((v) => !v)}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <rect x="2" y="4" width="14" height="10" rx="2" />
                <path d="M6 18h6M9 14v4" />
                <path d="M18 8h2a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2h-7a2 2 0 0 1-2-2v-1" />
              </svg>
              <span className="d-display-fab-lbl">{activeScreenShortLabel}</span>
            </button>
          </div>
        )}

        {/* Pebble Native Connection Health Dock (A + C + Soft-Jade Pebble above 3-bar sliver) */}
        <DesktopHealthDock
          brand="pebble"
          edgeSide={edgeSide}
          connectionState={session.state}
          fps={fps}
          rttMs={effectiveRtt}
          bitrateKbps={liveBitrateKbps || bitrateKbps}
          resolution={effectiveRes}
          transportLabel={modeDetailsLabel}
          viewOnly={viewOnly}
          hasAlert={Boolean(activeTakeover) || (session.state === 'error' && !isAsleepOrUnavailable)}
          drawerOpen={drawerOpen}
          keyboardOpen={showTypeBarVisibly}
          samples={healthSamples}
          lowQualityActive={qualityPreset === 'low' || (targetFps > 0 && targetFps <= 30)}
          anchorId="deskEdgeHandle"
          anchorClassName={`d-edge-zone d-edge-${edgeSide}`}
          ariaLabel={t('deskOpenControls')}
          title={t('deskControlCenter')}
          lang={lang}
          labels={healthDockLabels}
          onOpenDrawer={() => setDrawerOpen(true)}
          onEdgeSideChange={setEdgeSidePersisted}
          onLongPressPill={() => setTypePopOpen(true)}
          onLowerQuality={() => {
            handleQualityPresetChange('low');
            handleTargetFpsChange(30);
            showToast('30 fps · Low', 2000);
          }}
          onRefreshStream={session.state === 'reconnecting' || session.state === 'error' ? handleManualRetry : handleRefreshStream}
        />

        {/* Scheme B1 Control Center Drawer Backdrop */}
        {drawerOpen && (
          <div
            className="d-drawer-backdrop"
            aria-hidden="true"
            onClick={() => setDrawerOpen(false)}
          />
        )}

        {/* Scheme B1 Control Center Drawer */}
        <aside
          id="deskMorePop"
          className={`d-drawer d-drawer-${edgeSide}${drawerOpen ? ' is-open' : ''}`}
          role="dialog"
          aria-label={t('deskControlCenter')}
          aria-hidden={!drawerOpen}
        >
          <div className="d-drawer-grabber" aria-hidden="true" />
          <div className="d-drawer-head">
            <button
              type="button"
              id="deskStatusBtn"
              className="d-status-btn d-drawer-status"
              title={t('deskToggleDetails')}
              aria-expanded={detailsOpen}
              aria-controls="deskDetails"
              onClick={() => setDetailsOpen((v) => !v)}
            >
              <span id="deskStatusDot" className={dotClass} />
              <span id="deskStatusLabel">{statusLabel}</span>
            </button>
            <button
              type="button"
              className="d-drawer-close"
              aria-label={t('close')}
              onClick={() => setDrawerOpen(false)}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
                <path d="M6 6l12 12M18 6 6 18" />
              </svg>
            </button>
          </div>

          <div className="d-drawer-body">
            <dl id="deskDetails" className="d-details" hidden={!detailsOpen}>
              <dt>{t('deskInfoStatus')}</dt>
              <dd id="ddStatus">
                {isSelfControlTarget ? `${t('deskSelfControlViewOnlyBadge')} · ${connectionStatusShort}` : connectionStatusShort}
              </dd>
              <dt>{t('deskInfoFps')}</dt>
              <dd id="ddFps">{fpsLabel}</dd>
              <dt>{t('deskInfoBitrate')}</dt>
              <dd id="ddBitrate">{bitrateLabel}</dd>
              <dt>{t('deskMode')}</dt>
              <dd id="ddMode">{modeDetailsLabel}</dd>
              <dt>{t('deskLatency')}</dt>
              <dd id="ddRtt">{effectiveRtt ? `${effectiveRtt} ms` : '—'}</dd>
              <dt>{t('deskResolution')}</dt>
              <dd id="ddRes">{effectiveRes}</dd>
              <dt>{t('deskLockState')}</dt>
              <dd id="ddLock">
                {screen?.owner === 'human'
                  ? screen.ownerClientName?.trim()
                    ? t('deskControlHeldBy', { name: screen.ownerClientName.trim() })
                    : t('deskHumanCtrl')
                  : t('idle')}
              </dd>
              {hostStatus?.virtual && (
                <>
                  <dt>{t('deskPowerState')}</dt>
                  <dd id="ddPower">
                    {hostStatus.powerState === 'frozen'
                      ? t('deskPowerFrozen')
                      : hostStatus.powerState === 'stopped'
                        ? t('deskPowerStopped')
                        : t('deskPowerRunning')}
                  </dd>
                </>
              )}
            </dl>

            {/* 2x2 Quick Action Tiles */}
            <div className="d-drawer-tiles">
              {!inputReadOnly && (
                <button
                  type="button"
                  id="deskTypeBtn"
                  className={`d-tile${showTypeBarVisibly ? ' on' : ''}`}
                  aria-pressed={showTypeBarVisibly}
                  onClick={() => {
                    setFilesPopOpen(false);
                    setDrawerOpen(false);
                    if (showTypeBarVisibly || typePopOpen) {
                      dismissDesktopKeyboardBar();
                    } else {
                      setTypePopOpen(true);
                      window.setTimeout(() => typeInRef.current?.focus(), 0);
                    }
                  }}
                >
                  <span className="d-tile-ico">Aa</span>
                  <span className="d-tile-lbl">{t('textInput')}</span>
                </button>
              )}

              {supportsV2 && (
                <button
                  type="button"
                  id="deskAudioBtn"
                  className={`d-tile${!audio.muted ? ' on' : ''}`}
                  aria-pressed={!audio.muted}
                  onClick={audio.toggleMute}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                    {audio.muted ? (
                      <>
                        <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
                        <line x1="23" y1="9" x2="17" y2="15" />
                        <line x1="17" y1="9" x2="23" y2="15" />
                      </>
                    ) : (
                      <>
                        <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
                        <path d="M15.54 8.46a5 5 0 0 1 0 7.07" />
                      </>
                    )}
                  </svg>
                  <span className="d-tile-lbl">{audio.muted ? t('deskAudioUnmute') : t('deskAudioMute')}</span>
                </button>
              )}

              {!embeddedInStage && !standalone && (
                <button
                  type="button"
                  id="deskChatBtn"
                  className={`d-tile${chatOpen ? ' on' : ''}`}
                  aria-pressed={chatOpen}
                  onClick={() => {
                    setDrawerOpen(false);
                    onToggleChat();
                  }}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
                  </svg>
                  <span className="d-tile-lbl">{activeBotName ? activeBotName : t('deskChatSidebar')}</span>
                </button>
              )}

              {supportsV2 && (
                <button
                  type="button"
                  id="deskFilesBtn"
                  className={`d-tile${filesPopOpen ? ' on' : ''}`}
                  aria-pressed={filesPopOpen}
                  onClick={() => {
                    setTypePopOpen(false);
                    setDrawerOpen(false);
                    setFilesPopOpen((v) => !v);
                  }}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
                  </svg>
                  <span className="d-tile-lbl">{t('deskFiles')}</span>
                </button>
              )}
            </div>

            {!inputReadOnly && (
              <div className="d-more-row">
                <span className="d-more-lbl">{t('deskRemoteSpaces')}</span>
                <div className="d-more-btns">
                  <button
                    type="button"
                    id="deskSpaceLeftBtn"
                    className="d-key-chip"
                    title={`${t('deskSpaceLeft')} (⌃⌥⌘←)`}
                    onClick={() => sendInput(buildRemoteGestureEvent('space_left'))}
                  >
                    {t('deskSpaceLeft')}
                  </button>
                  <button
                    type="button"
                    id="deskMissionControlBtn"
                    className="d-key-chip"
                    title={`${t('deskMissionControl')} (⌃⌥⌘↑)`}
                    onClick={() => sendInput(buildRemoteGestureEvent('mission_control'))}
                  >
                    {t('deskMissionControl')}
                  </button>
                  <button
                    type="button"
                    id="deskSpaceRightBtn"
                    className="d-key-chip"
                    title={`${t('deskSpaceRight')} (⌃⌥⌘→)`}
                    onClick={() => sendInput(buildRemoteGestureEvent('space_right'))}
                  >
                    {t('deskSpaceRight')}
                  </button>
                </div>
              </div>
            )}

            {/* Target, Display & Window selectors */}
            <div className="d-more-row">
              <label className="d-more-lbl" htmlFor="deskTarget">
                {t('deskTarget')}
              </label>
              <div className="d-drawer-inline">
                <select
                  id="deskTarget"
                  className="d-sel"
                  aria-label={t('deskTarget')}
                  value={basePhysicalTarget}
                  onChange={(e) => {
                    pendingPhysicalDisplayIdRef.current = '';
                    setSelectedWindowId('');
                    onChangeTarget(e.target.value);
                  }}
                >
                  {physicalTargets.map((tr) => {
                    const rawName = (tr.name || '').trim();
                    const baseLabel =
                      rawName && rawName !== 'This Device'
                        ? rawName
                        : tr.hostId || tr.id.replace(/^host:/, '');
                    const isSelfOpt = isSelfControlDesktopTarget(tr.id, { selfHostId, clientSameHost, targets: physicalTargets });
                    return (
                      <option key={tr.id} value={tr.id}>
                        {isSelfOpt ? `${baseLabel} (${t('deskSelfControlViewOnlyBadge')})` : baseLabel}
                      </option>
                    );
                  })}
                  {basePhysicalTarget && !physicalTargets.some((tr) => tr.id === basePhysicalTarget) && (
                    <option key={basePhysicalTarget} value={basePhysicalTarget}>
                      {basePhysicalTarget}
                    </option>
                  )}
                </select>
                {standalone && physicalTargets.length > 1 && onOpenAllScreens && (
                  <button
                    type="button"
                    id="deskAllScreensBtn"
                    className="d-btn"
                    title={t('stageAllScreens')}
                    aria-label={t('stageAllScreens')}
                    onClick={() => {
                      setDrawerOpen(false);
                      onOpenAllScreens();
                    }}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                      <rect x="3" y="3" width="7.5" height="7.5" rx="1.8" />
                      <rect x="13.5" y="3" width="7.5" height="7.5" rx="1.8" />
                      <rect x="3" y="13.5" width="7.5" height="7.5" rx="1.8" />
                      <rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.8" />
                    </svg>
                  </button>
                )}
              </div>
            </div>

            {hasMultipleScreens && (
              <div className="d-more-row">
                <label className="d-more-lbl" htmlFor="deskDisplay">
                  {t('deskDisplay')}
                </label>
                <select
                  id="deskDisplay"
                  className="d-sel"
                  aria-label={t('deskDisplay')}
                  value={currentUnifiedDisplayValue}
                  onChange={(e) => {
                    const val = e.target.value;
                    if (val.startsWith('virt:')) {
                      const vid = val.slice(5);
                      const vs = activeVirtualScreens.find((item) => item.id === vid);
                      if (vs) handleSelectVirtualScreen(vs);
                      return;
                    }
                    if (val.startsWith('phys:')) {
                      handleSelectPhysicalDisplay(val.slice(5));
                    }
                  }}
                >
                  {effectivePhysicalDisplays.length > 0 && (
                    <optgroup label={t('deskPhysicalDisplaysSection')}>
                      {effectivePhysicalDisplays.map((d, idx) => (
                        <option key={`phys:${d.id}`} value={`phys:${d.id}`}>
                          {formatPhysicalDisplayLabel(d, idx)}
                        </option>
                      ))}
                    </optgroup>
                  )}
                  {activeVirtualScreens.length > 0 && (
                    <optgroup label={t('deskVirtualScreensSection')}>
                      {activeVirtualScreens.map((vs) => (
                        <option key={`virt:${vs.id}`} value={`virt:${vs.id}`}>
                          {formatVirtualScreenLabel(vs)}
                        </option>
                      ))}
                    </optgroup>
                  )}
                </select>
              </div>
            )}

            <div className="d-more-row">
              <label className="d-more-lbl" htmlFor="deskWindow">
                {t('deskWindow')}
              </label>
              <select
                id="deskWindow"
                className="d-sel"
                aria-label={t('deskWindow')}
                disabled={windowScopeDisabled}
                value={windowScopeDisabled ? '' : selectedWindowId}
                onChange={(e) => {
                  const wid = e.target.value;
                  selectedWindowIdRef.current = wid;
                  frameRef.current = null;
                  setSelectedWindowId(wid);
                  const app = windows.find((w) => w.id === wid)?.app || '';
                  if (app) {
                    api('/api/desktop/focus', { method: 'POST', body: { target, app, windowId: wid } }).catch(
                      () => {}
                    );
                  }
                }}
              >
                <option value="">{t('entireScreen')}</option>
                {windows.map((w) => (
                  <option key={w.id} value={w.id}>
                    {(w.app || '') + (w.title ? `: ${w.title.slice(0, 22)}` : '')}
                  </option>
                ))}
              </select>
            </div>

            <div className="d-more-sep" />

            <div className="d-more-row">
              <label className="d-more-lbl" htmlFor="deskQualitySel">
                {t('deskQualityPreset')}
              </label>
              <select
                id="deskQualitySel"
                className="d-sel"
                value={qualityPreset}
                onChange={(e) => handleQualityPresetChange(normalizeDesktopQualityPreset(e.target.value))}
              >
                <option value="auto">{t('deskPresetAuto')}</option>
                <option value="low">{t('deskPresetLow')}</option>
                <option value="medium">{t('deskPresetMedium')}</option>
                <option value="high">{t('deskPresetHigh')}</option>
                <option value="ultra">{t('deskPresetUltra')}</option>
              </select>
            </div>

            <div className="d-more-row">
              <label className="d-more-lbl" htmlFor="deskFpsSel">
                {t('deskInfoFps')}
              </label>
              <select
                id="deskFpsSel"
                className="d-sel"
                value={String(targetFps)}
                onChange={(e) => handleTargetFpsChange(Number(e.target.value))}
              >
                <option value="0">{t('deskPresetAuto')}</option>
                <option value="15">15 fps</option>
                <option value="30">30 fps</option>
                <option value="60">60 fps</option>
                <option value="120">120 fps</option>
              </select>
            </div>

            <label className="d-more-row d-switch-row">
              <span className="d-more-lbl">{t('deskViewOnly')}</span>
              <input
                type="checkbox"
                role="switch"
                id="deskViewOnlyBtn"
                className="d-native-switch"
                checked={viewOnly || isSelfControlTarget}
                disabled={isSelfControlTarget}
                onChange={(e) => setViewOnly(e.target.checked)}
              />
            </label>

            <label className="d-more-row d-switch-row">
              <span className="d-more-lbl">{t('deskStatsHud')}</span>
              <input
                type="checkbox"
                role="switch"
                id="deskStatsHudMenuBtn"
                className="d-native-switch"
                checked={statsHudOpen}
                onChange={(e) => setStatsHudOpen(e.target.checked)}
              />
            </label>

            <div className="d-more-row">
              <label className="d-more-lbl" htmlFor="deskKeyMapSel">
                {t('deskKeyMap')}
              </label>
              <select
                id="deskKeyMapSel"
                className="d-sel"
                value={keyMapMode}
                onChange={(e) => {
                  const next = e.target.value as DesktopKeyMapMode;
                  setKeyMapMode(next);
                  try {
                    window.localStorage.setItem('pebble.desktop.keyMapMode', next);
                  } catch {}
                }}
              >
                <option value="auto">{t('deskKeyMapAuto')}</option>
                <option value="swap_cmd_ctrl">{t('deskKeyMapSwap')}</option>
                <option value="raw">{t('deskKeyMapRaw')}</option>
              </select>
            </div>

            <label className="d-more-row d-switch-row">
              <span className="d-more-lbl">{t('deskCaptureSystemShortcuts')}</span>
              <input
                type="checkbox"
                role="switch"
                id="deskCaptureShortcutsBtn"
                className="d-native-switch"
                checked={captureShortcuts}
                onChange={(e) => {
                  const next = e.target.checked;
                  setCaptureShortcuts(next);
                  try {
                    window.localStorage.setItem('pebble.desktop.captureShortcuts', next ? '1' : '0');
                  } catch {}
                }}
              />
            </label>

            <label className="d-more-row d-switch-row">
              <span className="d-more-lbl">{t('deskAutoClipboard')}</span>
              <input
                type="checkbox"
                role="switch"
                id="deskAutoClipboardBtn"
                className="d-native-switch"
                checked={autoClipboardSync}
                onChange={(e) => {
                  const next = e.target.checked;
                  setAutoClipboardSync(next);
                  try {
                    window.localStorage.setItem('pebble.desktop.autoClipboardSync', next ? '1' : '0');
                  } catch {}
                }}
              />
            </label>

            <div className="d-more-row">
              <span className="d-more-lbl">{t('deskGestureMode')}</span>
              <button
                type="button"
                id="deskGestureModeBtn"
                className={`d-key-chip${gestureMode === 'remote_gestures' ? ' on' : ''}`}
                aria-pressed={gestureMode === 'remote_gestures'}
                onClick={() => {
                  setGestureMode((prev) => {
                    const next: DesktopGestureMode =
                      prev === 'remote_gestures' ? 'local_zoom' : 'remote_gestures';
                    try {
                      window.localStorage.setItem('pebble.desktop.gestureMode', next);
                    } catch {}
                    return next;
                  });
                }}
              >
                {gestureMode === 'remote_gestures' ? t('deskGestureRemote') : t('deskGestureLocalZoom')}
              </button>
            </div>

            {control.connected && !inputReadOnly && (
              <>
                <div className="d-more-sep" />
                <label className="d-more-row d-switch-row">
                  <span className="d-more-lbl">{t('deskPrivacyCurtain')}</span>
                  <input
                    type="checkbox"
                    role="switch"
                    id="deskCurtainBtn"
                    className="d-native-switch"
                    checked={control.curtainActive}
                    onChange={(e) => control.sendCurtain(e.target.checked)}
                  />
                </label>

                <label className="d-more-row d-switch-row">
                  <span className="d-more-lbl">{t('deskLockOnDisconnect')}</span>
                  <input
                    type="checkbox"
                    role="switch"
                    id="deskLockOnDisconnectBtn"
                    className="d-native-switch"
                    checked={control.lockOnDisconnect}
                    onChange={(e) => control.sendSessionOptions({ lockOnDisconnect: e.target.checked })}
                  />
                </label>
              </>
            )}

            <div className="d-more-sep" />

            {/* Zoom & Quick Actions */}
            <div className="d-more-group">
              <button
                type="button"
                id="deskZoomOutBtn"
                className="d-key-chip"
                title={t('deskZoomOut')}
                disabled={!isTouchZoomed}
                onClick={() => zoomByFactor(1 / VIEWPORT_ZOOM_STEP)}
              >
                −
              </button>
              <button
                type="button"
                id="deskZoomBtn"
                className={`d-key-chip${zoom1 || isTouchZoomed ? ' on' : ''}`}
                title={isTouchZoomed ? t('deskResetZoom') : t('toggleZoom')}
                onClick={() => {
                  if (isTouchZoomed) {
                    resetZoom();
                  } else {
                    setZoom1((v) => !v);
                  }
                }}
              >
                {isTouchZoomed ? `${Math.round(viewport.scale * 100)}%` : zoom1 ? '1:1' : t('fitZoom')}
              </button>
              <button
                type="button"
                id="deskZoomInBtn"
                className="d-key-chip"
                title={t('deskZoomIn')}
                onClick={() => zoomByFactor(VIEWPORT_ZOOM_STEP)}
              >
                +
              </button>
              {isTouchZoomed && (
                <button
                  type="button"
                  id="deskPanBtn"
                  className={`d-key-chip${panMode ? ' on' : ''}`}
                  aria-pressed={panMode}
                  onClick={() => setPanMode((v) => !v)}
                >
                  {t('deskPanMode')}
                </button>
              )}
              {!inputReadOnly && (
                <button
                  type="button"
                  id="deskSwapCmdCtrlBtn"
                  className={`d-key-chip${swapCmdCtrlActive ? ' on' : ''}`}
                  aria-pressed={swapCmdCtrlActive}
                  onClick={toggleSwapCmdCtrl}
                >
                  ⌘↔⌃
                </button>
              )}
              {!inputReadOnly && (
                <button
                  type="button"
                  id="deskPointerLockBtn"
                  className={`d-key-chip${pointerLocked ? ' on' : ''}`}
                  aria-pressed={pointerLocked}
                  onClick={() => {
                    setDrawerOpen(false);
                    togglePointerLock();
                  }}
                >
                  {pointerLocked ? t('deskExitPointerLock') : t('deskPointerLock')}
                </button>
              )}
              <button
                type="button"
                id="deskScreenshotBtn"
                className="d-key-chip"
                onClick={() => {
                  setDrawerOpen(false);
                  handleScreenshot();
                }}
              >
                {t('deskScreenshot')}
              </button>
              <button
                type="button"
                id="deskRefreshBtn"
                className="d-key-chip"
                onClick={() => {
                  setDrawerOpen(false);
                  handleRefreshStream();
                }}
              >
                {t('refreshStream')}
              </button>
              {!inputReadOnly && (
                <>
                  <button
                    type="button"
                    id="deskTypeClipboardBtn"
                    className="d-key-chip"
                    onClick={() => void handleTypeClipboard()}
                  >
                    {t('deskTypeClipboard')}
                  </button>
                  <button
                    type="button"
                    id="deskReleaseKeysBtn"
                    className="d-key-chip"
                    onClick={handleReleaseStuckKeys}
                  >
                    {t('deskReleaseStuckKeys')}
                  </button>
                </>
              )}
              {control.connected && !inputReadOnly && (
                <>
                  <button
                    type="button"
                    id="deskMatchSizeBtn"
                    className="d-key-chip"
                    onClick={matchWindowSize}
                  >
                    {t('deskMatchWindowSize')}
                  </button>
                  <button
                    type="button"
                    id="deskAutoMatchSizeBtn"
                    className={`d-key-chip${autoMatchSize ? ' on' : ''}`}
                    aria-pressed={autoMatchSize}
                    onClick={() => {
                      setAutoMatchSize((prev) => {
                        const next = !prev;
                        try {
                          window.localStorage.setItem('pebble.desktop.autoMatchSize', next ? '1' : '0');
                        } catch {}
                        if (next) matchWindowSize();
                        return next;
                      });
                    }}
                  >
                    {t('deskAutoMatchSize')}
                  </button>
                  <button
                    type="button"
                    id="deskWakeUnlockBtn"
                    className="d-key-chip"
                    onClick={() => control.sendWakeUnlock()}
                  >
                    {t('deskWakeUnlock')}
                  </button>
                </>
              )}
              {hostStatus?.virtual && (
                <button
                  type="button"
                  id="deskPowerBtn"
                  className="d-key-chip"
                  disabled={powerBusy}
                  onClick={() => {
                    const act = hostStatus.powerState === 'running' ? 'freeze' : 'wake';
                    handlePowerAction(act);
                  }}
                >
                  {hostStatus.powerState === 'running' ? t('deskSleepBtn') : t('deskWakeBtn')}
                </button>
              )}
              {!standalone && (
                <button
                  type="button"
                  id="deskPageFsBtn"
                  className={`d-key-chip${fullscreenMode === 'page' ? ' on' : ''}`}
                  aria-pressed={fullscreenMode === 'page'}
                  onClick={() => {
                    setDrawerOpen(false);
                    applyFullscreenAction('toggle_page');
                  }}
                >
                  {fullscreenMode === 'page' ? t('deskExitPageFullscreen') : t('deskPageFullscreen')}
                </button>
              )}
              {supportsDisplayFs && (
                <button
                  type="button"
                  id="deskFsBtn"
                  className={`d-key-chip${fullscreenMode === 'display' ? ' on' : ''}`}
                  aria-pressed={fullscreenMode === 'display'}
                  onClick={() => {
                    setDrawerOpen(false);
                    applyFullscreenAction('toggle_display');
                  }}
                >
                  {fullscreenMode === 'display' ? t('deskExitDisplayFullscreen') : t('deskDisplayFullscreen')}
                </button>
              )}
              {onOpenLocalPrefs && (
                <button
                  type="button"
                  id="deskOpenLocalPrefsBtn"
                  className="d-key-chip"
                  onClick={() => {
                    setDrawerOpen(false);
                    onOpenLocalPrefs();
                  }}
                >
                  {t('localDesktopOpenPrefs')}
                </button>
              )}
            </div>
          </div>

          {!embeddedInStage && (
            <div className="d-drawer-foot">
              <button
                type="button"
                id="deskCloseBtn"
                className="d-drawer-danger"
                onClick={() => {
                  if (closeArmedTimerRef.current !== null) {
                    window.clearTimeout(closeArmedTimerRef.current);
                    closeArmedTimerRef.current = null;
                  }
                  if (closeArmed) {
                    setCloseArmed(false);
                    setDrawerOpen(false);
                    handleCloseDesktop();
                  } else {
                    setCloseArmed(true);
                    closeArmedTimerRef.current = window.setTimeout(() => {
                      closeArmedTimerRef.current = null;
                      setCloseArmed(false);
                    }, 3000);
                  }
                }}
              >
                {closeArmed ? `${t('closeDesktop')}?` : t('closeDesktop')}
              </button>
            </div>
          )}
        </aside>
      </div>

      {viewOnlyDialogOpen && (
        <div
          id="deskViewOnlyDlg"
          className="dlg-wrap open"
          role="dialog"
          aria-modal="true"
          aria-labelledby="deskViewOnlyTitle"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) setViewOnlyDialogOpen(false);
          }}
        >
          <div className="dlg sm">
            <div className="dlg-h">
              <div>
                <h3 id="deskViewOnlyTitle">{t('deskSelfControlTitle')}</h3>
              </div>
            </div>
            <div className="dlg-b">
              <p id="deskViewOnlyText">{t('deskSelfControlDesc')}</p>
            </div>
            <div className="dlg-f">
              {firstOtherTarget && (
                <button
                  type="button"
                  id="deskSelfSwitchBtn"
                  className="btn"
                  onClick={() => {
                    setViewOnlyDialogOpen(false);
                    onChangeTarget(firstOtherTarget.id);
                  }}
                >
                  {t('deskSelfControlSwitchBtn', { name: firstOtherTarget.name || firstOtherTarget.id })}
                </button>
              )}
              <button type="button" id="deskViewOnlyOkBtn" className="btn go" onClick={() => setViewOnlyDialogOpen(false)}>
                {t('deskSelfControlGotIt')}
              </button>
            </div>
          </div>
        </div>
      )}
    </section>
  );
};

export const DesktopStage = React.memo(DesktopStageInner);
