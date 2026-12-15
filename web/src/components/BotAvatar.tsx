import React, { useEffect, useMemo, useRef } from 'react';
import type { BotStatus } from '../types';
import { botColor } from '../lib/theme';
import { pebbleFrame, pebbleParams, registerPebbleAvatar, resolvePebbleSeed } from '../lib/pebbleAvatar';
import type { PebbleMood } from '../lib/pebbleAvatar';

const EMPTY_BOTS: BotStatus[] = [];

interface BotAvatarProps {
  id: string;
  bots?: BotStatus[];
  avatar?: string;
  color?: string;
  className?: string;
  busy?: boolean;
  subBot?: boolean;
  parentBotId?: string;
  mood?: PebbleMood;
}

function resolveAvatarMeta(props: BotAvatarProps): { seed: string; color: string } {
  const list = props.bots ?? EMPTY_BOTS;
  const found = list.find((b) => b.id === props.id);
  const rawAvatar = props.avatar !== undefined ? props.avatar : found?.avatar;
  const seed = resolvePebbleSeed(props.id, rawAvatar);
  const colorTarget = props.subBot && props.parentBotId ? props.parentBotId : props.id;
  const color = botColor(colorTarget, list, props.color);
  return { seed, color };
}

const BotAvatarInner: React.FC<BotAvatarProps> = ({
  id,
  bots = EMPTY_BOTS,
  avatar,
  color: overrideColor,
  className = '',
  busy = false,
  subBot = false,
  parentBotId,
  mood = '',
}) => {
  const { seed, color } = resolveAvatarMeta({
    id,
    bots,
    avatar,
    color: overrideColor,
    subBot,
    parentBotId,
  });

  const wrapRef = useRef<HTMLDivElement>(null);
  const fxRef = useRef<SVGGElement>(null);
  const bodyRef = useRef<SVGGElement>(null);
  const pathRef = useRef<SVGPathElement>(null);
  const eyeLRef = useRef<SVGRectElement>(null);
  const eyeRRef = useRef<SVGRectElement>(null);
  const handleRef = useRef<ReturnType<typeof registerPebbleAvatar> | null>(null);

  const params = pebbleParams(seed);
  const initialFrame = useMemo(() => pebbleFrame(params, 0, false, undefined, subBot, mood), [params, subBot, mood]);

  useEffect(() => {
    const el = wrapRef.current;
    const fxGroup = fxRef.current;
    const bodyGroup = bodyRef.current;
    const pathEl = pathRef.current;
    const eyeL = eyeLRef.current;
    const eyeR = eyeRRef.current;
    if (!el || !fxGroup || !bodyGroup || !pathEl || !eyeL || !eyeR) return;

    const handle = registerPebbleAvatar({
      el,
      fxGroup,
      bodyGroup,
      pathEl,
      eyeL,
      eyeR,
      params,
      color,
      busy,
      subBot,
      mood,
    });
    handleRef.current = handle;
    return () => {
      handle.destroy();
      handleRef.current = null;
    };
  }, [seed]);

  useEffect(() => {
    if (!handleRef.current) return;
    handleRef.current.update(params, color, busy, subBot, mood);
  }, [params, color, busy, subBot, mood]);

  const eyeFill = subBot ? color : 'var(--eye)';
  const eyeOpacity = subBot ? (busy ? 1 : 0.9) : undefined;

  return (
    <div ref={wrapRef} data-bot-id={id} className={`av${subBot ? ' is-subbot' : ''} ${className}`.trim()}>
      <svg viewBox="0 0 100 100" aria-hidden="true">
        <g ref={fxRef}>
          <g ref={bodyRef} transform={`rotate(${initialFrame.bodyRotDeg.toFixed(1)} 50 50)`}>
            <path
              ref={pathRef}
              d={initialFrame.pathD}
              fill={color}
              fillOpacity={subBot ? (busy ? 0.22 : 0.15) : undefined}
              stroke={subBot ? color : undefined}
              strokeOpacity={subBot ? (busy ? 1 : 0.88) : undefined}
              strokeWidth={subBot ? 8 : undefined}
              strokeLinecap={subBot ? 'round' : undefined}
              strokeLinejoin={subBot ? 'round' : undefined}
              strokeDasharray={subBot && !busy ? '17 11' : undefined}
            />
          </g>
          <rect
            ref={eyeLRef}
            x={initialFrame.eyes[0].x}
            y={initialFrame.eyes[0].y}
            width={initialFrame.eyes[0].width}
            height={initialFrame.eyes[0].height}
            rx={initialFrame.eyes[0].rx}
            transform={`rotate(${initialFrame.eyes[0].lean} ${initialFrame.eyes[0].cx} ${initialFrame.eyes[0].cy})`}
            fill={eyeFill}
            fillOpacity={eyeOpacity}
          />
          <rect
            ref={eyeRRef}
            x={initialFrame.eyes[1].x}
            y={initialFrame.eyes[1].y}
            width={initialFrame.eyes[1].width}
            height={initialFrame.eyes[1].height}
            rx={initialFrame.eyes[1].rx}
            transform={`rotate(${initialFrame.eyes[1].lean} ${initialFrame.eyes[1].cx} ${initialFrame.eyes[1].cy})`}
            fill={eyeFill}
            fillOpacity={eyeOpacity}
          />
        </g>
      </svg>
      {busy && !subBot && <span className="busy" />}
    </div>
  );
};

export const BotAvatar = React.memo(BotAvatarInner, (prev, next) => {
  if (
    prev.id !== next.id ||
    (prev.className ?? '') !== (next.className ?? '') ||
    Boolean(prev.busy) !== Boolean(next.busy) ||
    Boolean(prev.subBot) !== Boolean(next.subBot) ||
    prev.parentBotId !== next.parentBotId ||
    (prev.mood ?? '') !== (next.mood ?? '')
  ) {
    return false;
  }
  const prevMeta = resolveAvatarMeta(prev);
  const nextMeta = resolveAvatarMeta(next);
  return prevMeta.seed === nextMeta.seed && prevMeta.color === nextMeta.color;
});
