import React, { useCallback, useEffect, useRef, useState } from 'react';
import type {
  ActiveDesktopTarget,
  DesktopFrame,
  DesktopHostStatus,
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
  reduceDesktopFullscreen,
  requestElementFullscreen,
} from '../lib/desktopFullscreen';
import { translate } from '../lib/i18n';
import {
  desktopErrorCodeToI18nKey,
  desktopStateToI18nKey,
  isSelfControlDesktopTarget,
} from './desktop/desktopV2Protocol';
import {
  INITIAL_STICKY_MODS,
  INITIAL_VIEWPORT,
  extractShortcutKeyDelta,
  formatDesktopBitrate,
  formatDesktopFps,
  hasAnyStickyModifier,
  isViewportZoomed,
  type DesktopStickyModifiers,
  type DesktopViewportState,
} from './desktop/desktopInteraction';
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
  onClose: () => void;
}

export const DesktopStage: React.FC<DesktopStageProps> = ({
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
  onClose,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const [targets, setTargets] = useState<DesktopTarget[]>([]);
  const [windows, setWindows] = useState<DesktopWindow[]>([]);
  const [selectedWindowId, setSelectedWindowId] = useState('');
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [zoom1, setZoom1] = useState(false);
  const [viewport, setViewport] = useState<DesktopViewportState>(INITIAL_VIEWPORT);
  const [typePopOpen, setTypePopOpen] = useState(false);
  const [typeDraft, setTypeDraft] = useState('');
  const [stickyMods, setStickyMods] = useState<DesktopStickyModifiers>(INITIAL_STICKY_MODS);
  const [fps, setFps] = useState(0);
  const [rtt, setRtt] = useState(0);
  const [resLabel, setResLabel] = useState('—');
  const [activePreset, setActivePreset] = useState('');
  const [bitrateKbps, setBitrateKbps] = useState(0);
  const [liveBitrateKbps, setLiveBitrateKbps] = useState(0);
  const [screen, setScreen] = useState<ScreenState>({ target: 'local', owner: 'idle' });
  const [hostStatus, setHostStatus] = useState<DesktopHostStatus | null>(null);
  const [setupBusy, setSetupBusy] = useState(false);
  const [setupErr, setSetupErr] = useState('');
  const [installCmdHint, setInstallCmdHint] = useState('');
  const [supportsDisplayFs, setSupportsDisplayFs] = useState(false);
  const [viewOnlyDialogOpen, setViewOnlyDialogOpen] = useState(false);
  const [serverFlaggedSelfControl, setServerFlaggedSelfControl] = useState(false);
  const [smartShortcutMap, setSmartShortcutMap] = useState<boolean>(() => {
    try {
      return window.localStorage.getItem('pebble.desktop.smartShortcutMap') !== '0';
    } catch {
      return true;
    }
  });

  const stageRef = useRef<HTMLDivElement>(null);
  const viewportContainerRef = useRef<HTMLDivElement>(null);
  const viewportRef = useRef<DesktopViewportState>(INITIAL_VIEWPORT);
  const lastTypeClosedAtRef = useRef(0);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const typeInRef = useRef<HTMLInputElement>(null);
  const fsStateRef = useRef<DesktopFullscreenState>({
    mode: fullscreenMode,
    pendingAfterDisplayExit: null,
  });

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
  const lastMoveRef = useRef(0);
  const wheelAccRef = useRef({ dx: 0, dy: 0 });
  const wheelTimerRef = useRef<number | null>(null);
  const frameTimerRef = useRef<number | null>(null);
  const frameAbortRef = useRef<AbortController | null>(null);
  const streamGenRef = useRef(0);

  const notifyTargetStateRef = useRef<(state: string, code?: string, error?: string) => void>(
    () => {}
  );
  const notifyScreenRecordingDeniedRef = useRef<(error?: string) => void>(() => {});

  openRef.current = open;
  targetRef.current = target;
  selectedWindowIdRef.current = selectedWindowId;
  targetsRef.current = targets;
  windowsRef.current = windows;

  useEffect(() => {
    setSelectedWindowId('');
    selectedWindowIdRef.current = '';
    setSetupErr('');
    setViewOnlyDialogOpen(false);
    setServerFlaggedSelfControl(false);
    setViewport(INITIAL_VIEWPORT);
    viewportRef.current = INITIAL_VIEWPORT;
    setStickyMods(INITIAL_STICKY_MODS);
    setLiveBitrateKbps(0);
    frameRef.current = null;
  }, [target]);

  useEffect(() => {
    if (!open) {
      setViewOnlyDialogOpen(false);
    }
  }, [open]);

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

  const isSelfControlTarget =
    serverFlaggedSelfControl ||
    isSelfControlDesktopTarget(target, {
      selfHostId,
      clientSameHost,
      targets,
    });

  useEffect(() => {
    if (liveScreen && open && liveScreen.target === target) {
      setScreen(liveScreen);
    }
  }, [liveScreen, open, screenUpdateSeq, target]);

  useEffect(() => {
    fsStateRef.current = {
      ...fsStateRef.current,
      mode: fullscreenMode,
    };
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

  const control = useDesktopControl({
    open,
    enabled: supportsV2,
    target,
    onScreenState: setScreen,
    onTargetState: (msg) => {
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
    onClipboardData: (text) => {
      if (!text) return;
      void navigator.clipboard?.writeText(text).catch(() => {});
    },
    onUnsupportedCap,
  });

  const {
    session,
    transportMode,
    hasRenderedFrame,
    mode,
    modeRef,
    stopStreams,
    refreshTargets,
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
    setWindows,
    setFps,
    setRtt,
    setResLabel,
    setActivePreset,
    setBitrateKbps,
    setLiveBitrateKbps,
    setScreen,
    setHostStatus,
    setInstallCmdHint,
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

  const inputReadOnly = isSelfControlTarget || !control.inputEnabled;

  useEffect(() => {
    if (inputReadOnly && typePopOpen) {
      setTypePopOpen(false);
    }
  }, [inputReadOnly, typePopOpen]);

  const { sendInput, mediaHandlers } = useDesktopInput({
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
    isV2ControlActive: control.connected && !inputReadOnly,
    readOnly: inputReadOnly,
    smartShortcutMap,
    onReadOnlyTap: () => {
      if (isSelfControlTarget) setViewOnlyDialogOpen(true);
    },
    viewportContainerRef,
    viewportRef,
    onViewportChange: setViewport,
  });

  const otherTargets = targets.filter(
    (tr) =>
      tr.id !== target &&
      !isSelfControlDesktopTarget(tr.id, {
        selfHostId,
        clientSameHost,
        targets,
      })
  );
  const firstOtherTarget = otherTargets[0] || null;

  const activeTakeover = takeovers.find((to) => to.target === target) || null;
  const [expandedTakeoverId, setExpandedTakeoverId] = useState<string | null>(null);
  const activeTakeoverBotLabel = (activeTakeover?.botName || '').trim();
  const activeTakeoverTitle = activeTakeoverBotLabel
    ? `${t('takeoverTitle')} · ${activeTakeoverBotLabel}`
    : t('takeoverTitle');
  const activeTakeoverReason = (activeTakeover?.reason || '').trim();
  const activeTakeoverExpanded = Boolean(activeTakeover && expandedTakeoverId === activeTakeover.id);
  const effectiveRtt = rtt || control.controlRttMs;
  const effectiveRes =
    resLabel && resLabel !== '—'
      ? resLabel
      : control.displayMetrics &&
          control.displayMetrics.pixelWidth > 0 &&
          control.displayMetrics.pixelHeight > 0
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

  const dotClass =
    session.state === 'streaming' ||
    (session.state === 'degraded_polling' && hasRenderedFrame)
      ? 'd-dot ok'
      : session.state === 'waiting_first_frame' || session.state === 'reconnecting'
        ? 'd-dot warn'
        : session.state === 'blocked_permission' || session.state === 'error'
          ? 'd-dot err'
          : 'd-dot';

  const isLiveStream =
    session.state === 'streaming' ||
    (session.state === 'degraded_polling' && hasRenderedFrame);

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
        return session.errorCode === 'asleep' ? t('deskSleeping') : t('deskStatusError');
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

  const modeDetailsLabel = (() => {
    if (session.state === 'degraded_polling' || transportMode === 'polling') {
      return t('deskFrameModeShort');
    }
    if (transportMode === 'v2-ws') {
      const presetInfo = activePreset
        ? ` (${activePreset}${bitrateKbps ? ` · ${bitrateKbps}k` : ''})`
        : '';
      return `v2 ${codecBadge}${presetInfo}`;
    }
    if (transportMode === 'v1-ws') {
      const presetInfo = activePreset
        ? ` (${activePreset}${bitrateKbps ? ` · ${bitrateKbps}k` : ''})`
        : '';
      return `${t('deskWsH264Mode')}${presetInfo}`;
    }
    return session.state;
  })();

  const isPassiveLoading =
    session.state === 'connecting' ||
    session.state === 'waiting_first_frame' ||
    (session.state === 'degraded_polling' && !hasRenderedFrame);

  const isInteractiveOverlay =
    session.state === 'paused' ||
    session.state === 'blocked_permission' ||
    session.state === 'error';

  const showCenterOverlay = isPassiveLoading || isInteractiveOverlay;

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

  const showDimmedCanvas =
    hasRenderedFrame && (session.state === 'paused' || session.state === 'error');

  const windowScopeDisabled =
    transportMode === 'v2-ws' || transportMode === 'v1-ws';

  const handleManualRetry = () => {
    setSetupErr('');
    void manualRetry();
    control.reconnectControl();
  };

  const handleWakeVirtual = async () => {
    try {
      const res = await api<{ status?: DesktopHostStatus }>('/api/desktop/power', {
        method: 'POST',
        body: { target: targetRef.current, action: 'wake' },
      });
      if (res.status) {
        hostStatusRef.current = res.status;
        setHostStatus(res.status);
      }
      handleManualRetry();
    } catch {}
  };

  const sendKeyWithSticky = (key: string, code: string) => {
    const mods = stickyMods;
    if (hasAnyStickyModifier(mods)) {
      setStickyMods(INITIAL_STICKY_MODS);
    }
    sendInput({
      kind: 'key',
      key,
      code,
      ...(mods.ctrl ? { ctrl: true } : {}),
      ...(mods.alt ? { alt: true } : {}),
      ...(mods.meta ? { meta: true } : {}),
      ...(mods.shift ? { shift: true } : {}),
    });
  };

  const pasteClipboardText = async () => {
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

  const isRemoteMac = control.platform.toLowerCase().includes('darwin');
  const isTouchZoomed = isViewportZoomed(viewport);

  return (
    <section id="deskPane" className="desk-pane" aria-label={t('remoteDesktop')} hidden={!open}>
      <div ref={stageRef} id="deskStage" className="desk-stage">
        <div
          ref={viewportContainerRef}
          id="deskViewport"
          className={`desk-viewport${zoom1 ? ' zoom1' : ''}`}
        >
          <canvas
            ref={canvasRef}
            id="deskCanvas"
            className={`desk-media${showDimmedCanvas ? ' dimmed' : ''}${inputReadOnly ? ' readonly' : ''}`}
            style={
              isTouchZoomed
                ? {
                    transform: `translate(${viewport.offsetX}px, ${viewport.offsetY}px) scale(${viewport.scale})`,
                  }
                : undefined
            }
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

        <div
          id="deskCenterMsg"
          className={`d-center-msg${isInteractiveOverlay ? ' interactive' : ' passthrough'}`}
          hidden={!showCenterOverlay}
        >
          <div className="d-center-head">
            {(isPassiveLoading || setupBusy) && <span className="d-spinner" aria-hidden="true" />}
            <div id="deskCenterText">{centerMessageText}</div>
          </div>

          {session.state === 'blocked_permission' && (
            <div className="d-hint">{t('deskRestartToApplyPerm')}</div>
          )}

          {session.state === 'error' &&
            hostStatus?.installable &&
            hostStatus?.supported === false && (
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
                      await api('/api/desktop/setup', {
                        method: 'POST',
                        body: { target: targetRef.current },
                      });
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
                <button
                  type="button"
                  id="deskResumeBtn"
                  className="btn go"
                  onClick={() => resumeStream()}
                >
                  {t('rippleResumeAction')}
                </button>
              )}

              {session.state === 'blocked_permission' && onOpenPermissions && (
                <button
                  type="button"
                  id="deskGoPermsBtn"
                  className="btn go"
                  onClick={onOpenPermissions}
                >
                  {t('deskPermOpenSettings')}
                </button>
              )}

              {session.state === 'error' &&
                session.errorCode === 'asleep' &&
                hostStatus?.virtual && (
                  <button
                    type="button"
                    id="deskWakeOverlayBtn"
                    className="btn go"
                    onClick={() => void handleWakeVirtual()}
                  >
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
                session.errorCode !== 'asleep' &&
                session.errorCode !== 'missing_deps' && (
                  <button
                    type="button"
                    id="deskCompatBtn"
                    className="btn"
                    onClick={() => switchToCompatMode()}
                  >
                    {t('deskSwitchCompat')}
                  </button>
                )}
            </div>
          )}
        </div>

        <div className="d-top-stack">
          <div className="d-top-row">
            <div className="d-pill tl">
              <div className="d-tl-row">
                <button
                  type="button"
                  id="deskStatusBtn"
                  className="d-status-btn"
                  title={t('deskToggleDetails')}
                  onClick={() => setDetailsOpen((v) => !v)}
                >
                  <span id="deskStatusDot" className={dotClass} />
                  <span id="deskStatusLabel">{statusLabel}</span>
                </button>
                <select
                  id="deskTarget"
                  className="d-sel"
                  aria-label={t('deskTarget')}
                  value={target}
                  onChange={(e) => {
                    setSelectedWindowId('');
                    onChangeTarget(e.target.value);
                  }}
                >
                  {targets.map((tr) => {
                    const rawName = (tr.name || '').trim();
                    const baseLabel =
                      rawName && rawName !== 'This Device'
                        ? rawName
                        : tr.id === 'local'
                          ? t('localDesktopName')
                          : tr.id;
                    const isSelfOpt = isSelfControlDesktopTarget(tr.id, {
                      selfHostId,
                      clientSameHost,
                      targets,
                    });
                    return (
                      <option key={tr.id} value={tr.id}>
                        {isSelfOpt ? `${baseLabel} (${t('deskSelfControlViewOnlyBadge')})` : baseLabel}
                      </option>
                    );
                  })}
                  {target && !targets.some((tr) => tr.id === target) && (
                    <option key={target} value={target}>
                      {target}
                    </option>
                  )}
                </select>
                {standalone && targets.length > 1 && onOpenAllScreens && (
                  <button
                    type="button"
                    id="deskAllScreensBtn"
                    className="d-btn"
                    title={t('stageAllScreens')}
                    aria-label={t('stageAllScreens')}
                    onClick={onOpenAllScreens}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                      <rect x="3" y="3" width="7.5" height="7.5" rx="1.8" />
                      <rect x="13.5" y="3" width="7.5" height="7.5" rx="1.8" />
                      <rect x="3" y="13.5" width="7.5" height="7.5" rx="1.8" />
                      <rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.8" />
                    </svg>
                  </button>
                )}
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
                      api('/api/desktop/focus', {
                        method: 'POST',
                        body: { target, app, windowId: wid },
                      }).catch(() => {});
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
              <dl id="deskDetails" className="d-details" hidden={!detailsOpen}>
                <dt>{t('deskInfoStatus')}</dt>
                <dd id="ddStatus">
                  {isSelfControlTarget
                    ? `${t('deskSelfControlViewOnlyBadge')} · ${connectionStatusShort}`
                    : connectionStatusShort}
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
            </div>

            {!embeddedInStage && (
              <div className="d-pill tr">
                <div className="d-tools">
                  {!standalone && (
                    <button
                      type="button"
                      id="deskChatBtn"
                      className={`d-btn d-chat-btn${chatOpen ? ' on' : ''}`}
                      title={t('deskChatSidebarTitle')}
                      onClick={onToggleChat}
                    >
                      <svg
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        strokeWidth="1.9"
                        strokeLinecap="round"
                        strokeLinejoin="round"
                      >
                        <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
                      </svg>
                      <span>{activeBotName ? activeBotName : t('deskChatSidebar')}</span>
                    </button>
                  )}
                  <button
                    type="button"
                    id="deskCloseTopBtn"
                    className="d-btn"
                    aria-label={t('closeDesktop')}
                    title={t('closeDesktop')}
                    onClick={onClose}
                  >
                    <svg
                      viewBox="0 0 24 24"
                      fill="none"
                      stroke="currentColor"
                      strokeWidth="2"
                      strokeLinecap="round"
                    >
                      <path d="M6 6l12 12M18 6 6 18" />
                    </svg>
                  </button>
                </div>
              </div>
            )}
          </div>

          {activeDeskTarget?.temporary && (
            <div className="d-pill top-alert temp-target">
              <span className="text-wrap-word">
                {t('tempDesktopBanner', {
                  name: activeDeskTarget.name || activeDeskTarget.target,
                })}
              </span>
              <button type="button" className="btn" onClick={() => onChangeTarget('local')}>
                {t('switchBackLocal')}
              </button>
            </div>
          )}

          {activeTakeover && (
            <div
              id="deskAlert"
              className={`d-pill top-alert takeover${activeTakeoverExpanded ? ' expanded' : ''}`}
            >
              <div className="d-takeover-row">
                <button
                  type="button"
                  className="d-takeover-trigger"
                  aria-expanded={activeTakeoverExpanded}
                  title={activeTakeoverReason || activeTakeoverTitle}
                  onClick={() => {
                    if (!activeTakeoverReason) return;
                    setExpandedTakeoverId((cur) => (cur === activeTakeover.id ? null : activeTakeover.id));
                  }}
                >
                  <svg
                    className="d-takeover-ico"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="2"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    aria-hidden="true"
                  >
                    <path d="M18 11V6a2 2 0 0 0-4 0v4" />
                    <path d="M14 10V4a2 2 0 0 0-4 0v6" />
                    <path d="M10 10.5V6a2 2 0 0 0-4 0v8" />
                    <path d="M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.9-5.7-2.8L3.4 14a2 2 0 0 1 3.1-2.5L6 12" />
                  </svg>
                  <span className="d-takeover-title">{activeTakeoverTitle}</span>
                  {!activeTakeoverExpanded && activeTakeoverReason && (
                    <>
                      <span className="d-takeover-sep" aria-hidden="true">·</span>
                      <span id="deskAlertText" className="d-takeover-reason">
                        {activeTakeoverReason}
                      </span>
                    </>
                  )}
                  {activeTakeoverReason && (
                    <svg
                      className="d-takeover-chev"
                      viewBox="0 0 24 24"
                      fill="none"
                      stroke="currentColor"
                      strokeWidth="2.2"
                      strokeLinecap="round"
                      strokeLinejoin="round"
                      aria-hidden="true"
                    >
                      <path d="M6 9l6 6 6-6" />
                    </svg>
                  )}
                </button>
                <button
                  type="button"
                  id="deskAlertBtn"
                  className="btn go"
                  onClick={() => void onResolveTakeover(activeTakeover)}
                >
                  {t('resumeAI')}
                </button>
              </div>
              {activeTakeoverExpanded && activeTakeoverReason && (
                <div id="deskAlertText" className="d-takeover-full text-wrap-word">
                  {activeTakeoverReason}
                </div>
              )}
            </div>
          )}
        </div>

        {(session.state === 'reconnecting' || showAccessibilityBanner || transientInputError) && (
          <div className="d-bottom-stack">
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
                    <svg
                      viewBox="0 0 24 24"
                      fill="none"
                      stroke="currentColor"
                      strokeWidth="2"
                      strokeLinecap="round"
                    >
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
                  <svg
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="2"
                    strokeLinecap="round"
                  >
                    <path d="M6 6l12 12M18 6 6 18" />
                  </svg>
                </button>
              </div>
            )}
          </div>
        )}

        <div className="d-pill br">
          <div id="deskTypePop" className="d-type-pop" hidden={!typePopOpen}>
            <div className="d-key-strip" role="toolbar" aria-label={t('textInput')}>
              <button
                type="button"
                className={`d-key-chip${stickyMods.ctrl ? ' on' : ''}`}
                aria-pressed={stickyMods.ctrl}
                onClick={() => setStickyMods((m) => ({ ...m, ctrl: !m.ctrl }))}
              >
                {isRemoteMac ? '⌃' : 'Ctrl'}
              </button>
              <button
                type="button"
                className={`d-key-chip${stickyMods.alt ? ' on' : ''}`}
                aria-pressed={stickyMods.alt}
                onClick={() => setStickyMods((m) => ({ ...m, alt: !m.alt }))}
              >
                {isRemoteMac ? '⌥' : 'Alt'}
              </button>
              <button
                type="button"
                className={`d-key-chip${stickyMods.meta ? ' on' : ''}`}
                aria-pressed={stickyMods.meta}
                onClick={() => setStickyMods((m) => ({ ...m, meta: !m.meta }))}
              >
                {isRemoteMac ? '⌘' : 'Win'}
              </button>
              <button
                type="button"
                className={`d-key-chip${stickyMods.shift ? ' on' : ''}`}
                aria-pressed={stickyMods.shift}
                onClick={() => setStickyMods((m) => ({ ...m, shift: !m.shift }))}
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
              <button type="button" className="d-key-chip" onClick={() => sendKeyWithSticky('Delete', 'Delete')}>
                Del
              </button>
              <button type="button" className="d-key-chip" onClick={() => void pasteClipboardText()}>
                {t('pasteClipboard')}
              </button>
              <button
                type="button"
                className="d-key-chip"
                title={t('deskSwitchWindow')}
                onClick={() =>
                  sendInput(
                    isRemoteMac
                      ? { kind: 'key', key: 'Tab', code: 'Tab', meta: true }
                      : { kind: 'key', key: 'Tab', code: 'Tab', alt: true }
                  )
                }
              >
                {t('deskSwitchWindow')}
              </button>
              <button
                type="button"
                className="d-key-chip"
                onClick={() => sendInput({ kind: 'key', key: 'c', code: 'KeyC', ctrl: true })}
              >
                Ctrl+C
              </button>
              <button
                type="button"
                className={`d-key-chip${smartShortcutMap ? ' on' : ''}`}
                aria-pressed={smartShortcutMap}
                title={t('deskSmartShortcutMap')}
                onClick={() => {
                  setSmartShortcutMap((prev) => {
                    const next = !prev;
                    try {
                      window.localStorage.setItem('pebble.desktop.smartShortcutMap', next ? '1' : '0');
                    } catch {}
                    return next;
                  });
                }}
              >
                Cmd↔Ctrl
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
                      void navigator.clipboard?.readText?.().then((txt) => {
                        if (txt) control.sendClipboardSet(txt);
                      }).catch(() => {});
                    }}
                  >
                    {t('deskClipboardPush')}
                  </button>
                </>
              )}
            </div>
            <div className="d-type-row">
              <input
                ref={typeInRef}
                id="deskTypeIn"
                placeholder={t('deskTypePh')}
                autoComplete="off"
                value={typeDraft}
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
          <div className="d-tools">
            {!inputReadOnly && (
              <button
                type="button"
                id="deskTypeBtn"
                className={`d-btn${typePopOpen ? ' on' : ''}`}
                title={t('textInput')}
                onClick={() => {
                  setTypePopOpen((v) => {
                    const next = !v;
                    if (next) {
                      setTimeout(() => typeInRef.current?.focus(), 0);
                    } else {
                      lastTypeClosedAtRef.current = Date.now();
                      setStickyMods(INITIAL_STICKY_MODS);
                    }
                    return next;
                  });
                }}
              >
                Aa
              </button>
            )}
            <button
              type="button"
              id="deskZoomBtn"
              className={`d-btn${zoom1 ? ' on' : ''}`}
              title={t('toggleZoom')}
              onClick={() => setZoom1((v) => !v)}
            >
              {zoom1 ? '1:1' : t('fitZoom')}
            </button>
            {hostStatus?.virtual && (
              <button
                type="button"
                id="deskPowerBtn"
                className="d-btn"
                title={hostStatus.powerState === 'running' ? t('deskSleepBtn') : t('deskWakeBtn')}
                onClick={async () => {
                  const act = hostStatus.powerState === 'running' ? 'freeze' : 'wake';
                  try {
                    const res = await api<{ status?: DesktopHostStatus }>('/api/desktop/power', {
                      method: 'POST',
                      body: { target: targetRef.current, action: act },
                    });
                    if (res.status) {
                      hostStatusRef.current = res.status;
                      setHostStatus(res.status);
                    }
                    if (act === 'freeze') {
                      stopStreams();
                      markSleeping();
                    } else {
                      handleManualRetry();
                    }
                  } catch {}
                }}
              >
                {hostStatus.powerState === 'running' ? t('deskSleepBtn') : t('deskWakeBtn')}
              </button>
            )}
            <button
              type="button"
              id="deskRefreshBtn"
              className="d-btn"
              title={t('refreshStream')}
              onClick={() => {
                void refreshWindows();
                handleManualRetry();
              }}
            >
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                strokeLinecap="round"
              >
                <path d="M21 12a9 9 0 1 1-2.64-6.36" />
                <path d="M21 3v6h-6" />
              </svg>
            </button>
            {!standalone && (
              <button
                type="button"
                id="deskPageFsBtn"
                className={`d-btn${fullscreenMode === 'page' ? ' on' : ''}`}
                title={fullscreenMode === 'page' ? t('deskExitPageFullscreen') : t('deskPageFullscreen')}
                aria-label={fullscreenMode === 'page' ? t('deskExitPageFullscreen') : t('deskPageFullscreen')}
                aria-pressed={fullscreenMode === 'page'}
                onClick={() => applyFullscreenAction('toggle_page')}
              >
                {fullscreenMode === 'page' ? (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                    <rect x="2.5" y="4.5" width="19" height="15" rx="2.5" />
                    <path d="M16.5 11.5h-3v-3M7.5 12.5h3v3" />
                  </svg>
                ) : (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                    <rect x="2.5" y="4.5" width="19" height="15" rx="2.5" />
                    <path d="M13.5 8.5h3.5V12M10.5 15.5H7V12" />
                  </svg>
                )}
              </button>
            )}
            {supportsDisplayFs && (
              <button
                type="button"
                id="deskFsBtn"
                className={`d-btn${fullscreenMode === 'display' ? ' on' : ''}`}
                title={fullscreenMode === 'display' ? t('deskExitDisplayFullscreen') : t('deskDisplayFullscreen')}
                aria-label={fullscreenMode === 'display' ? t('deskExitDisplayFullscreen') : t('deskDisplayFullscreen')}
                aria-pressed={fullscreenMode === 'display'}
                onClick={() => applyFullscreenAction('toggle_display')}
              >
                {fullscreenMode === 'display' ? (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M9 4v5H4M15 4v5h5M9 20v-5H4M15 20v-5h5" />
                  </svg>
                ) : (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5" />
                  </svg>
                )}
              </button>
            )}
            <button
              type="button"
              id="deskCloseBtn"
              className="d-btn"
              title={t('closeDesktop')}
              onClick={() => {
                applyFullscreenAction('reset');
                onClose();
              }}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
                <path d="M6 6l12 12M18 6 6 18" />
              </svg>
            </button>
          </div>
        </div>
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
                  {t('deskSelfControlSwitchBtn', {
                    name: firstOtherTarget.name || firstOtherTarget.id,
                  })}
                </button>
              )}
              <button
                type="button"
                id="deskViewOnlyOkBtn"
                className="btn go"
                onClick={() => setViewOnlyDialogOpen(false)}
              >
                {t('deskSelfControlGotIt')}
              </button>
            </div>
          </div>
        </div>
      )}
    </section>
  );
};
