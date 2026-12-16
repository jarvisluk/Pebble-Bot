import React, { useEffect, useMemo, useRef } from 'react'; import type { BotStatus } from '../types'; import { botColor } from '../lib/theme'; import { pebbleFrame, pebbleParams, registerPebbleAvatar, resolvePebbleSeed } from '../lib/pebbleAvatar'; import type { PebbleMood } from '../lib/pebbleAvatar'; const EMPTY_BOTS: BotStatus[] = []; interface BotAvatarProps { id: string; bots?: BotStatus[]; avatar?: string; color?: string; className?: string; busy?: boolean; subBot?: boolean; parentBotId?: string; mood?: PebbleMood; subBotBusyCount?: number; subBotWaiting?: boolean; } function resolveAvatarMeta(props: BotAvatarProps): { seed: string; color: string; } { const list = props.bots ?? EMPTY_BOTS; const found = list.find((b) => b.id === props.id); const rawAvatar = props.avatar !== undefined ? props.avatar : found?.avatar; const seed = resolvePebbleSeed(props.id, rawAvatar); const colorTarget = props.subBot && props.parentBotId ? props.parentBotId : props.id; const color = botColor(colorTarget, list, props.color); return { seed, color }; }
const BotAvatarInner: React.FC<BotAvatarProps> = ({ id, bots = EMPTY_BOTS, avatar, color: overrideColor, className = '', busy = false, subBot = false, parentBotId, mood = '', subBotBusyCount = 0, subBotWaiting = false }) => {
  const { seed, color } = resolveAvatarMeta({ id, bots, avatar, color: overrideColor, subBot, parentBotId }); const wrapRef = useRef<HTMLDivElement>(null); const fxRef = useRef<SVGGElement>(null); const bodyRef = useRef<SVGGElement>(null); const pathRef = useRef<SVGPathElement>(null); const eyeLRef = useRef<SVGRectElement>(null); const eyeRRef = useRef<SVGRectElement>(null); const handleRef = useRef<ReturnType<typeof registerPebbleAvatar> | null>(null); const params = pebbleParams(seed); const initialFrame = useMemo(() => pebbleFrame(params, 0, false, undefined, subBot, mood), [params, subBot, mood]);
  useEffect(() => { const el = wrapRef.current; const fxGroup = fxRef.current; const bodyGroup = bodyRef.current; const pathEl = pathRef.current; const eyeL = eyeLRef.current; const eyeR = eyeRRef.current; if (!el || !fxGroup || !bodyGroup || !pathEl || !eyeL || !eyeR) return; const handle = registerPebbleAvatar({ el, fxGroup, bodyGroup, pathEl, eyeL, eyeR, params, color, busy, subBot, mood }); handleRef.current = handle; return () => { handle.destroy(); handleRef.current = null; }; }, [seed]); useEffect(() => { if (!handleRef.current) return; handleRef.current.update(params, color, busy, subBot, mood); }, [params, color, busy, subBot, mood]); const eyeFill = subBot ? color : 'var(--eye)'; const eyeOpacity = subBot ? (busy ? 1 : 0.9) : undefined;
  const activeMood: PebbleMood = mood || (busy ? 'think' : '');
  const showMainRing = !subBot && (busy || mood === 'wait');
  const showSubOnlyRing = !subBot && !showMainRing && subBotBusyCount > 0;
  const showSubSelfRing = subBot && (busy || Boolean(mood));
  const ringColor = activeMood === 'wait' || (showSubOnlyRing && subBotWaiting) ? 'var(--busy)' : color;
  const satColor = subBotWaiting ? 'var(--busy)' : color;
  return (
    <div ref={wrapRef} data-bot-id={id} className={`av${subBot ? ' is-subbot' : ''}${showMainRing || showSubOnlyRing || showSubSelfRing ? ' is-working' : ''} ${className}`.trim()}>
      <svg viewBox="0 0 100 100" aria-hidden="true">
        {(showMainRing || showSubSelfRing) && (
          <g className="av-ring-wrap">
            {activeMood === 'read' && <circle className="av-ring-track" cx="50" cy="50" r={showSubSelfRing ? 48 : 53} stroke={ringColor} />}
            <circle className={`av-ring av-ring-${activeMood || 'think'}`} cx="50" cy="50" r={showSubSelfRing ? 48 : 53} stroke={ringColor} />
          </g>
        )}
        {showSubOnlyRing && (
          <g className="av-ring-wrap">
            <circle className={`av-ring ${subBotWaiting ? 'av-ring-wait' : 'av-ring-sub'}`} cx="50" cy="50" r="53" stroke={ringColor} />
          </g>
        )}
        <g ref={fxRef}>
          <g ref={bodyRef} transform={`rotate(${initialFrame.bodyRotDeg.toFixed(1)} 50 50)`}><path ref={pathRef} d={initialFrame.pathD} fill={color} fillOpacity={subBot ? (busy ? 0.22 : 0.15) : undefined} stroke={subBot ? color : undefined} strokeOpacity={subBot ? (busy ? 1 : 0.88) : undefined} strokeWidth={subBot ? 8 : undefined} strokeLinecap={subBot ? 'round' : undefined} strokeLinejoin={subBot ? 'round' : undefined} strokeDasharray={subBot && !busy ? '17 11' : undefined} /></g>
          <rect ref={eyeLRef} x={initialFrame.eyes[0].x} y={initialFrame.eyes[0].y} width={initialFrame.eyes[0].width} height={initialFrame.eyes[0].height} rx={initialFrame.eyes[0].rx} transform={`rotate(${initialFrame.eyes[0].lean} ${initialFrame.eyes[0].cx} ${initialFrame.eyes[0].cy})`} fill={eyeFill} fillOpacity={eyeOpacity} />
          <rect ref={eyeRRef} x={initialFrame.eyes[1].x} y={initialFrame.eyes[1].y} width={initialFrame.eyes[1].width} height={initialFrame.eyes[1].height} rx={initialFrame.eyes[1].rx} transform={`rotate(${initialFrame.eyes[1].lean} ${initialFrame.eyes[1].cx} ${initialFrame.eyes[1].cy})`} fill={eyeFill} fillOpacity={eyeOpacity} />
        </g>
      </svg>
      {!subBot && subBotBusyCount > 0 ? (
        <span className={`av-sub-sat${subBotWaiting ? ' is-wait' : ''}`} aria-hidden="true">
          <svg viewBox="0 0 36 36" aria-hidden="true">
            {subBotBusyCount > 1 && <rect className="av-sub-sat-back" x="10" y="3" width="20" height="20" rx="8.5" fill="var(--card)" stroke={satColor} strokeWidth="2.6" strokeOpacity="0.65" />}
            <rect className="av-sub-sat-cut" x="4" y="9" width="24" height="24" rx="10" fill="var(--card)" />
            <rect x="6" y="11" width="20" height="20" rx="8.5" fill={satColor} fillOpacity="0.22" stroke={satColor} strokeWidth="3.2" />
            <circle cx="13.2" cy="20.5" r="1.7" fill={satColor} />
            <circle cx="19.2" cy="20.5" r="1.7" fill={satColor} />
          </svg>
        </span>
      ) : (
        (busy || mood === 'wait') && !subBot && <span className={`busy${activeMood === 'wait' ? ' is-wait' : ''}`} />
      )}
    </div>
  );
};
export const BotAvatar = React.memo(BotAvatarInner, (prev, next) => { if (prev.id !== next.id || (prev.className ?? '') !== (next.className ?? '') || Boolean(prev.busy) !== Boolean(next.busy) || Boolean(prev.subBot) !== Boolean(next.subBot) || prev.parentBotId !== next.parentBotId || (prev.mood ?? '') !== (next.mood ?? '') || (prev.subBotBusyCount ?? 0) !== (next.subBotBusyCount ?? 0) || Boolean(prev.subBotWaiting) !== Boolean(next.subBotWaiting)) { return false; } const prevMeta = resolveAvatarMeta(prev); const nextMeta = resolveAvatarMeta(next); return prevMeta.seed === nextMeta.seed && prevMeta.color === nextMeta.color; });
