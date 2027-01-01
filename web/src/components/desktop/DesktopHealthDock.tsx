// GENERATED FROM pebble-kit/sdk/web/DesktopHealthDock.tsx
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-web-desktop.sh to update.

import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  computePebbleHealthFrame,
  evaluateDesktopHealth,
  summarizeHealthSamples,
  type DesktopHealthMood,
  type DesktopHealthSample,
  type PebbleGaze,
} from './desktopHealthCore';

export interface DesktopHealthDockLabels {
  smoothTitle?: string;
  jitterTitle?: string;
  lagTitle?: string;
  reconnectingTitle?: string;
  smoothCause?: string;
  jitterCause?: string;
  lagCause?: string;
  reconnectingCause?: string;
  reconnectingShort?: string;
  idleShort?: string;
  liveStreamFallback?: string;
  waitingKeyframe?: string;
  peakLabel?: string;
  dropsLabel?: string;
  noDropsLabel?: string;
  controlsBtn?: string;
  retryBtn?: string;
  inspectBtn?: string;
  dismissLabel?: string;
  diagAriaLabel?: string;
  closeLabel?: string;
  fpsLabel?: string;
  latencyLabel?: string;
  bitrateLabel?: string;
  drops30sLabel?: string;
  trend30sLabel?: string;
  smoothModeOnBtn?: string;
  lowerQualityBtn?: string;
  reconnectNowBtn?: string;
  refreshBtn?: string;
  openControlsLabel?: string;
  openControlsSub?: string;
}

export interface DesktopHealthDockProps {
  /** 'pebble' uses soft-jade #7aaa98; 'prd' uses cobalt #5A8EC8 */
  brand: 'pebble' | 'prd';
  edgeSide: 'left' | 'right';
  connectionState: string;
  fps: number;
  rttMs?: number | null;
  bitrateKbps?: number;
  droppedFramesDelta?: number;
  stallGapMs?: number;
  resolution?: string;
  transportLabel?: string;
  viewOnly?: boolean;
  hasAlert?: boolean;
  drawerOpen: boolean;
  samples: readonly DesktopHealthSample[];
  lowQualityActive?: boolean;
  /** Preserve existing layout-audit selectors (e.g. 'stage-edge-zone' or 'd-edge-zone') */
  anchorId?: string;
  anchorClassName?: string;
  ariaLabel?: string;
  title?: string;
  lang?: string;
  labels?: DesktopHealthDockLabels;
  onOpenDrawer: () => void;
  onLowerQuality?: () => void;
  onRefreshStream?: () => void;
  keyboardOpen?: boolean;
  onEdgeSideChange?: (side: 'left' | 'right') => void;
  onLongPressPill?: () => void;
}

function formatBitrate(kbps?: number): string {
  const n = Math.max(0, Number(kbps) || 0);
  if (n <= 0) return '—';
  if (n >= 1000) return `${(n / 1000).toFixed(1)} M`;
  return `${Math.round(n)} k`;
}

interface PebbleAvatarSvgProps {
  mood: DesktopHealthMood;
  fillColor: string;
  outline: boolean;
  waitDot: boolean;
  gaze: PebbleGaze;
}

function applyPebbleFrameToSvg(
  frame: ReturnType<typeof computePebbleHealthFrame>,
  groupEl: SVGGElement | null,
  pathEl: SVGPathElement | null,
  eyeEls: Array<SVGRectElement | null>
) {
  if (groupEl) {
    groupEl.setAttribute('transform', `rotate(${frame.bodyRotDeg.toFixed(2)} 50 50)`);
  }
  if (pathEl) {
    pathEl.setAttribute('d', frame.pathD);
  }
  for (let i = 0; i < frame.eyes.length; i += 1) {
    const rect = eyeEls[i];
    if (!rect) continue;
    const e = frame.eyes[i];
    rect.setAttribute('x', e.x.toFixed(2));
    rect.setAttribute('y', e.y.toFixed(2));
    rect.setAttribute('width', e.width.toFixed(2));
    rect.setAttribute('height', e.height.toFixed(2));
    rect.setAttribute('rx', e.rx.toFixed(2));
    rect.setAttribute('transform', `rotate(${e.lean.toFixed(1)} ${e.cx.toFixed(1)} ${e.cy.toFixed(1)})`);
  }
}

function PebbleAvatarSvg({ mood, fillColor, outline, waitDot, gaze }: PebbleAvatarSvgProps) {
  const groupRef = useRef<SVGGElement | null>(null);
  const pathRef = useRef<SVGPathElement | null>(null);
  const eyeRefs = useRef<Array<SVGRectElement | null>>([]);
  const gazeRef = useRef<PebbleGaze>(gaze);
  gazeRef.current = gaze;

  const staticFrame = useMemo(
    () => computePebbleHealthFrame(0, mood, gaze),
    [mood, gaze]
  );

  useEffect(() => {
    const paintStatic = () => {
      applyPebbleFrameToSvg(
        computePebbleHealthFrame(0, mood, gazeRef.current),
        groupRef.current,
        pathRef.current,
        eyeRefs.current
      );
    };
    if (!mood) {
      paintStatic();
      return;
    }
    if (typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) {
      paintStatic();
      return;
    }
    let raf = 0;
    let disposed = false;
    const t0 = performance.now();
    let lastEmit = 0;
    const MIN_FRAME_MS = 1000 / 30;
    const stopRaf = () => {
      if (raf !== 0) {
        window.cancelAnimationFrame(raf);
        raf = 0;
      }
    };
    const isHidden = () => typeof document !== 'undefined' && document.hidden;
    const step = (now: number) => {
      raf = 0;
      if (disposed || isHidden()) {
        return;
      }
      if (now - lastEmit >= MIN_FRAME_MS) {
        lastEmit = now;
        const frame = computePebbleHealthFrame((now - t0) / 1000, mood, gazeRef.current);
        applyPebbleFrameToSvg(frame, groupRef.current, pathRef.current, eyeRefs.current);
      }
      raf = window.requestAnimationFrame(step);
    };
    const startRaf = () => {
      if (disposed || isHidden() || raf !== 0) {
        return;
      }
      lastEmit = 0;
      raf = window.requestAnimationFrame(step);
    };
    const onVisibilityChange = () => {
      if (isHidden()) {
        stopRaf();
      } else {
        startRaf();
      }
    };
    startRaf();
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibilityChange);
    }
    return () => {
      disposed = true;
      stopRaf();
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibilityChange);
      }
    };
  }, [mood]);

  const eyeFill = outline ? fillColor : 'rgba(28, 20, 14, 0.88)';

  return (
    <svg viewBox="0 0 100 100" className="phd-pebble-svg" aria-hidden="true">
      <g ref={groupRef} transform={`rotate(${staticFrame.bodyRotDeg.toFixed(2)} 50 50)`}>
        <path
          ref={pathRef}
          d={staticFrame.pathD}
          fill={fillColor}
          fillOpacity={outline ? 0.2 : 1}
          stroke={outline ? fillColor : undefined}
          strokeWidth={outline ? 7 : undefined}
          strokeDasharray={outline ? '12 7' : undefined}
        />
        {staticFrame.eyes.map((e, idx) => (
          <rect
            key={idx}
            ref={(el) => {
              eyeRefs.current[idx] = el;
            }}
            x={e.x.toFixed(2)}
            y={e.y.toFixed(2)}
            width={e.width.toFixed(2)}
            height={e.height.toFixed(2)}
            rx={e.rx.toFixed(2)}
            fill={eyeFill}
            transform={`rotate(${e.lean.toFixed(1)} ${e.cx.toFixed(1)} ${e.cy.toFixed(1)})`}
          />
        ))}
      </g>
      {waitDot && (
        <circle
          cx="83"
          cy="18"
          r="10.5"
          fill="#e0a23a"
          stroke="var(--stage-pill, #1f1d1b)"
          strokeWidth="4.5"
          className="phd-wait-dot"
        />
      )}
    </svg>
  );
}

export function DesktopHealthDock({
  brand,
  edgeSide,
  connectionState,
  fps,
  rttMs,
  bitrateKbps = 0,
  droppedFramesDelta = 0,
  stallGapMs = 0,
  resolution = '',
  transportLabel = '',
  viewOnly = false,
  hasAlert = false,
  drawerOpen,
  samples,
  lowQualityActive = false,
  anchorId,
  anchorClassName = '',
  ariaLabel,
  title,
  labels,
  onOpenDrawer,
  onLowerQuality,
  onRefreshStream,
  keyboardOpen = false,
  onEdgeSideChange,
  onLongPressPill,
}: DesktopHealthDockProps) {
  const [diagOpen, setDiagOpen] = useState(false);
  const [alertDismissed, setAlertDismissed] = useState(false);
  const [gaze, setGaze] = useState<PebbleGaze>({ k: 0, gx: 0, gy: 0, eye: 1 });
  const dockRef = useRef<HTMLDivElement | null>(null);
  const sparkRef = useRef<HTMLCanvasElement | null>(null);
  const dragStartXRef = useRef<number | null>(null);
  const dragViewportWidthRef = useRef<number>(0);
  const draggedEdgeRef = useRef(false);
  const longPressTimerRef = useRef<number | null>(null);
  const longPressTriggeredRef = useRef(false);
  const dockRectRef = useRef<DOMRect | null>(null);
  const pendingGazeRef = useRef<PebbleGaze | null>(null);
  const gazeRafRef = useRef<number | null>(null);

  const clearLongPress = () => {
    if (longPressTimerRef.current !== null) {
      window.clearTimeout(longPressTimerRef.current);
      longPressTimerRef.current = null;
    }
  };

  useEffect(() => {
    return () => {
      clearLongPress();
      if (gazeRafRef.current !== null) {
        window.cancelAnimationFrame(gazeRafRef.current);
        gazeRafRef.current = null;
      }
    };
  }, []);

  useEffect(() => {
    if (drawerOpen || keyboardOpen) {
      clearLongPress();
      dragStartXRef.current = null;
      dockRectRef.current = null;
    }
  }, [drawerOpen, keyboardOpen]);

  const handleAnchorPointerDown = (e: React.PointerEvent<HTMLButtonElement>) => {
    dragStartXRef.current = e.clientX;
    dragViewportWidthRef.current = window.innerWidth;
    draggedEdgeRef.current = false;
    longPressTriggeredRef.current = false;
    clearLongPress();
    if (onLongPressPill) {
      longPressTimerRef.current = window.setTimeout(() => {
        longPressTriggeredRef.current = true;
        setDiagOpen(false);
        onLongPressPill();
      }, 450);
    }
  };

  const handleAnchorPointerMove = (e: React.PointerEvent<HTMLButtonElement>) => {
    if (dragStartXRef.current === null) return;
    const dx = e.clientX - dragStartXRef.current;
    if (Math.abs(dx) > 10) {
      clearLongPress();
    }
    if (onEdgeSideChange && !draggedEdgeRef.current) {
      const vw = dragViewportWidthRef.current || window.innerWidth;
      const threshold = Math.max(vw * 0.35, 110);
      if (edgeSide === 'right' && dx <= -threshold) {
        draggedEdgeRef.current = true;
        setDiagOpen(false);
        onEdgeSideChange('left');
      } else if (edgeSide === 'left' && dx >= threshold) {
        draggedEdgeRef.current = true;
        setDiagOpen(false);
        onEdgeSideChange('right');
      }
    }
  };

  const handleAnchorPointerUp = () => {
    clearLongPress();
    dragStartXRef.current = null;
  };

  const health = useMemo(
    () =>
      evaluateDesktopHealth({
        connectionState,
        fps,
        rttMs,
        deltaDrops: droppedFramesDelta,
        stallGapMs,
      }),
    [connectionState, fps, rttMs, droppedFramesDelta, stallGapMs]
  );

  // Reset dismiss state whenever health recovers or transitions into a fresh lag/reconnect event
  const prevTierRef = useRef(health.tier);
  useEffect(() => {
    if (prevTierRef.current !== health.tier) {
      if (health.tier === 'healthy' || health.tier === 'lag' || health.tier === 'reconnecting') {
        setAlertDismissed(false);
      }
      prevTierRef.current = health.tier;
    }
  }, [health.tier]);

  // Close diagnostics popover when B1 Control Center drawer opens
  useEffect(() => {
    if (drawerOpen && diagOpen) {
      setDiagOpen(false);
    }
  }, [drawerOpen, diagOpen]);

  // Escape closes diagnostics popover
  useEffect(() => {
    if (!diagOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setDiagOpen(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [diagOpen]);

  const heroColor = brand === 'prd' ? '#5A8EC8' : '#7aaa98';
  const summary = useMemo(() => summarizeHealthSamples(samples), [samples]);

  // Draw 30s soft sparkline whenever diagnostics popover is open or samples update
  useEffect(() => {
    if (!diagOpen) return;
    const canvas = sparkRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    const w = canvas.width;
    const h = canvas.height;
    ctx.clearRect(0, 0, w, h);

    ctx.strokeStyle = 'rgba(243, 241, 238, 0.08)';
    ctx.lineWidth = 1;
    ctx.beginPath();
    ctx.moveTo(0, 6);
    ctx.lineTo(w, 6);
    ctx.stroke();

    const arr = samples.length >= 2 ? samples.map((s) => s.fps) : [fps, fps];
    const strokeCol =
      health.tier === 'lag'
        ? '#c4605e'
        : health.tier === 'jitter'
          ? '#e0a23a'
          : health.tier === 'reconnecting'
            ? '#5A8EC8'
            : heroColor;

    ctx.strokeStyle = strokeCol;
    ctx.lineWidth = 1.8;
    ctx.lineJoin = 'round';
    ctx.lineCap = 'round';
    ctx.beginPath();
    arr.forEach((v, i) => {
      const x = (i / Math.max(1, arr.length - 1)) * (w - 4) + 2;
      const clamped = Math.max(0, Math.min(62, v));
      const y = h - 5 - (clamped / 62) * (h - 11);
      if (i === 0) ctx.moveTo(x, y);
      else ctx.lineTo(x, y);
    });
    ctx.stroke();

    ctx.lineTo(w - 2, h - 2);
    ctx.lineTo(2, h - 2);
    ctx.closePath();
    const grad = ctx.createLinearGradient(0, 0, 0, h);
    grad.addColorStop(0, `${strokeCol}2e`);
    grad.addColorStop(1, `${strokeCol}00`);
    ctx.fillStyle = grad;
    ctx.fill();
  }, [diagOpen, samples, fps, health.tier, heroColor]);

  const handleDockPointerEnter = () => {
    const el = dockRef.current;
    if (el) {
      dockRectRef.current = el.getBoundingClientRect();
    }
  };

  const handleDockPointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const el = dockRef.current;
    if (!el) return;
    const r = dockRectRef.current ?? el.getBoundingClientRect();
    dockRectRef.current = r;
    const cx = r.left + r.width / 2;
    const cy = r.top + r.height / 2;
    const dx = e.clientX - cx;
    const dy = e.clientY - cy;
    const dist = Math.hypot(dx, dy);
    const angle = Math.atan2(dy, dx);
    const reach = Math.min(1, dist / 60);
    pendingGazeRef.current = {
      k: 0.85,
      gx: Math.cos(angle) * 7.2 * reach,
      gy: Math.sin(angle) * 5.2 * reach,
      eye: 1,
    };
    if (gazeRafRef.current === null) {
      gazeRafRef.current = window.requestAnimationFrame(() => {
        gazeRafRef.current = null;
        if (pendingGazeRef.current) {
          setGaze(pendingGazeRef.current);
          pendingGazeRef.current = null;
        }
      });
    }
  };

  const handleDockPointerLeave = () => {
    dockRectRef.current = null;
    pendingGazeRef.current = null;
    if (gazeRafRef.current !== null) {
      window.cancelAnimationFrame(gazeRafRef.current);
      gazeRafRef.current = null;
    }
    setGaze({ k: 0, gx: 0, gy: 0, eye: 1 });
  };

  const showAlertCapsule = !drawerOpen && !diagOpen && health.autoPop && !alertDismissed;

  const tierTitle = (() => {
    if (health.tier === 'reconnecting') return labels?.reconnectingTitle || 'Reconnecting';
    if (health.tier === 'lag') return labels?.lagTitle || 'Frame Drops / Lag';
    if (health.tier === 'jitter') return labels?.jitterTitle || 'Network Jitter';
    return labels?.smoothTitle || 'Smooth Connection';
  })();

  const tierCause = (() => {
    if (health.tier === 'reconnecting') {
      return labels?.reconnectingCause || 'Connection interrupted; attempting to restore the remote desktop stream.';
    }
    if (health.tier === 'lag') {
      return labels?.lagCause || 'High latency or frame drops detected. Lowering quality or refreshing the stream can help.';
    }
    if (health.tier === 'jitter') {
      return labels?.jitterCause || 'Mild network jitter detected; staying docked quietly.';
    }
    return labels?.smoothCause || 'Stream is stable with smooth frame delivery.';
  })();

  const fpsReadout =
    health.tier === 'reconnecting'
      ? labels?.reconnectingShort || 'Reconnecting'
      : fps > 0
        ? `${Math.round(fps)} fps`
        : labels?.idleShort || 'Idle';
  const hasValidRtt = rttMs != null && Number.isFinite(rttMs) && rttMs > 0;
  const safeRttMs = hasValidRtt ? rttMs : 0;
  const rttReadout = hasValidRtt ? `${Math.round(safeRttMs)} ms` : '—';
  const fpsToneClass = health.tier === 'lag' ? 'is-low' : health.tier === 'jitter' ? 'is-warn' : '';
  const alertStateClass =
    viewOnly || hasAlert || health.tier === 'lag'
      ? ' is-alert'
      : health.tier === 'jitter' || health.tier === 'reconnecting'
        ? ' is-connecting'
        : '';

  const subLine = [transportLabel, resolution].filter(Boolean).join(' · ') || labels?.liveStreamFallback || 'Live Desktop Stream';
  const peakWord = labels?.peakLabel || 'Peak';
  const dropsPart =
    summary.totalDrops > 0
      ? `${summary.totalDrops} ${labels?.dropsLabel || 'drops'}`
      : labels?.noDropsLabel || '0 drops';
  const sparkSummary =
    health.tier === 'reconnecting'
      ? labels?.waitingKeyframe || 'Waiting for keyframe'
      : `${peakWord} ${summary.peakRttMs > 0 ? `${summary.peakRttMs} ms` : '—'} · ${dropsPart}`;

  return (
    <>
      {!drawerOpen && !keyboardOpen && (
        <div
          ref={dockRef}
          className={`phd-dock-zone phd-side-${edgeSide}${showAlertCapsule ? ' has-alert-pill' : ''}`}
          onPointerEnter={handleDockPointerEnter}
          onPointerMove={handleDockPointerMove}
          onPointerLeave={handleDockPointerLeave}
        >
          {/* Resting Edge Anchor: Peeking Pebble stacked ABOVE 3-bar vertical signal sliver */}
          <button
            type="button"
            id={anchorId}
            className={`phd-edge-anchor ${anchorClassName}${alertStateClass}`.trim()}
            aria-label={ariaLabel || 'Connection status & controls'}
            title={title || 'Connection status'}
            onPointerDown={handleAnchorPointerDown}
            onPointerMove={handleAnchorPointerMove}
            onPointerUp={handleAnchorPointerUp}
            onPointerCancel={handleAnchorPointerUp}
            onClick={() => {
              if (draggedEdgeRef.current || longPressTriggeredRef.current) {
                draggedEdgeRef.current = false;
                longPressTriggeredRef.current = false;
                return;
              }
              setDiagOpen(false);
              onOpenDrawer();
            }}
          >
            <span className="phd-peek-wrap" aria-hidden="true">
              <PebbleAvatarSvg
                mood={health.mood}
                fillColor={heroColor}
                outline={health.outline}
                waitDot={health.waitDot}
                gaze={gaze}
              />
            </span>
            <span className={`phd-sig-bars st-${health.tier}${brand === 'prd' ? ' brand-prd' : ''}`} aria-hidden="true">
              <span className={`phd-sig-bar b3${health.bars >= 3 ? ' on' : ''}`} />
              <span className={`phd-sig-bar b2${health.bars >= 2 ? ' on' : ''}`} />
              <span className={`phd-sig-bar b1${health.bars >= 1 ? ' on' : ''}`} />
            </span>
          </button>

          {/* Quiet Hover Pill (Healthy / Jitter) */}
          <div className="phd-hover-pill">
            <button
              type="button"
              className="phd-pill-main"
              onClick={() => setDiagOpen(true)}
            >
              <span className="phd-pill-av">
                <PebbleAvatarSvg
                  mood={health.mood}
                  fillColor={heroColor}
                  outline={health.outline}
                  waitDot={health.waitDot}
                  gaze={gaze}
                />
              </span>
              <span className={`phd-sig-inline st-${health.tier}${brand === 'prd' ? ' brand-prd' : ''}`} aria-hidden="true">
                <i className={health.bars >= 1 ? 'on' : ''} />
                <i className={health.bars >= 2 ? 'on' : ''} />
                <i className={health.bars >= 3 ? 'on' : ''} />
              </span>
              <span className="phd-pill-metrics">
                <span className={fpsToneClass}>{fpsReadout}</span>
                {hasValidRtt && (
                  <>
                    <span className="sep">·</span>
                    <span className="mute">{rttReadout}</span>
                  </>
                )}
              </span>
            </button>
            <button
              type="button"
              className="phd-pill-act"
              onClick={onOpenDrawer}
            >
              {labels?.controlsBtn || 'Controls'}
            </button>
          </div>

          {/* Auto-Pop Restrained Capsule (Lag / Reconnecting) */}
          <div className="phd-alert-capsule" role="status" aria-live="polite">
            <button
              type="button"
              className="phd-pill-main"
              onClick={() => setDiagOpen(true)}
            >
              <span className="phd-pill-av">
                <PebbleAvatarSvg
                  mood={health.mood}
                  fillColor={heroColor}
                  outline={health.outline}
                  waitDot={health.waitDot}
                  gaze={gaze}
                />
              </span>
              <span className={`phd-sig-inline st-${health.tier}${brand === 'prd' ? ' brand-prd' : ''}`} aria-hidden="true">
                <i className={health.bars >= 1 ? 'on' : ''} />
                <i className={health.bars >= 2 ? 'on' : ''} />
                <i className={health.bars >= 3 ? 'on' : ''} />
              </span>
              <span className="phd-pill-metrics">
                <span className={fpsToneClass}>{fpsReadout}</span>
                {hasValidRtt && (
                  <>
                    <span className="sep">·</span>
                    <span className="mute">{rttReadout}</span>
                  </>
                )}
              </span>
            </button>
            <button
              type="button"
              className="phd-pill-act"
              onClick={() => {
                if (health.tier === 'reconnecting' && onRefreshStream) {
                  onRefreshStream();
                } else {
                  setDiagOpen(true);
                }
              }}
            >
              {health.tier === 'reconnecting' ? labels?.retryBtn || 'Retry' : labels?.inspectBtn || 'Inspect'}
            </button>
            <button
              type="button"
              className="phd-pill-dismiss"
              aria-label={labels?.dismissLabel || 'Dismiss to edge'}
              onClick={() => setAlertDismissed(true)}
            >
              <svg width="11" height="11" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" aria-hidden="true">
                <path d="M3 3l6 6M9 3l-6 6" />
              </svg>
            </button>
          </div>
        </div>
      )}

      {/* Quick Connection Diagnostics Popover (Single Warm-Charcoal Surface, Borderless Metrics) */}
      {diagOpen && !drawerOpen && (
        <div
          className={`phd-diag-pop phd-side-${edgeSide}`}
          role="dialog"
          aria-label={labels?.diagAriaLabel || 'Connection diagnostics'}
        >
          <div className="phd-diag-head">
            <span className="phd-diag-av">
              <PebbleAvatarSvg
                mood={health.mood}
                fillColor={heroColor}
                outline={health.outline}
                waitDot={health.waitDot}
                gaze={{ k: 0, gx: 0, gy: 0, eye: 1 }}
              />
            </span>
            <div className="phd-diag-title-wrap">
              <div className="phd-diag-title-row">
                <span>{tierTitle}</span>
                <span className={`phd-sig-inline st-${health.tier}${brand === 'prd' ? ' brand-prd' : ''}`} aria-hidden="true">
                  <i className={health.bars >= 1 ? 'on' : ''} />
                  <i className={health.bars >= 2 ? 'on' : ''} />
                  <i className={health.bars >= 3 ? 'on' : ''} />
                </span>
              </div>
              <div className="phd-diag-sub">{subLine}</div>
            </div>
            <button
              type="button"
              className="phd-diag-close"
              aria-label={labels?.closeLabel || 'Close'}
              onClick={() => setDiagOpen(false)}
            >
              <svg width="12" height="12" viewBox="0 0 14 14" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
                <path d="M3.5 3.5l7 7M10.5 3.5l-7 7" />
              </svg>
            </button>
          </div>

          <div className="phd-diag-metrics">
            <div className="phd-diag-m">
              <span className="phd-diag-mk">{labels?.fpsLabel || 'FPS'}</span>
              <span className={`phd-diag-mv ${health.tier === 'healthy' ? 'is-ok' : fpsToneClass}`}>
                {health.tier === 'reconnecting' ? '—' : fps > 0 ? `${Math.round(fps)} fps` : '—'}
              </span>
            </div>
            <div className="phd-diag-m">
              <span className="phd-diag-mk">{labels?.latencyLabel || 'Latency'}</span>
              <span className={`phd-diag-mv ${safeRttMs >= 180 ? 'is-low' : safeRttMs >= 80 ? 'is-warn' : ''}`}>
                {rttReadout}
              </span>
            </div>
            <div className="phd-diag-m">
              <span className="phd-diag-mk">{labels?.bitrateLabel || 'Bitrate'}</span>
              <span className="phd-diag-mv">{formatBitrate(bitrateKbps)}</span>
            </div>
            <div className="phd-diag-m">
              <span className="phd-diag-mk">{labels?.drops30sLabel || '30s Drops'}</span>
              <span className={`phd-diag-mv ${summary.totalDrops >= 3 ? 'is-low' : ''}`}>
                {summary.totalDrops}
              </span>
            </div>
          </div>

          <div className="phd-spark-box">
            <div className="phd-spark-head">
              <span>{labels?.trend30sLabel || 'Last 30s frame trend'}</span>
              <span>{sparkSummary}</span>
            </div>
            <canvas ref={sparkRef} className="phd-spark-canvas" width={244} height={42} />
          </div>

          <div className="phd-diag-cause">{tierCause}</div>

          {(onLowerQuality || onRefreshStream) && (
            <div className="phd-diag-actions">
              {onLowerQuality && (
                <button type="button" className="phd-diag-btn" onClick={onLowerQuality}>
                  {lowQualityActive
                    ? labels?.smoothModeOnBtn || 'Smooth mode on'
                    : labels?.lowerQualityBtn || 'Lower quality'}
                </button>
              )}
              {onRefreshStream && (
                <button type="button" className="phd-diag-btn is-primary" onClick={onRefreshStream}>
                  {health.tier === 'reconnecting'
                    ? labels?.reconnectNowBtn || 'Reconnect'
                    : labels?.refreshBtn || 'Refresh'}
                </button>
              )}
            </div>
          )}

          <button
            type="button"
            className="phd-diag-foot-link"
            onClick={() => {
              setDiagOpen(false);
              onOpenDrawer();
            }}
          >
            <span>{labels?.openControlsLabel || 'Open Control Center'}</span>
            <span>{labels?.openControlsSub || 'Zoom · Keys · Files →'}</span>
          </button>
        </div>
      )}
    </>
  );
}
