import React, { useEffect, useMemo, useRef, useState } from 'react';
import type { BotStatus, ResolvedLang } from '../../types';
import type { LiveTurnPlan, LiveTurnState } from '../../lib/liveTurn';
import { DEFAULT_VAPORIZE_DURATION_MS, runBubbleVaporize } from '../../lib/dustVaporize';
import { translate } from '../../lib/i18n';
import { renderMarkdownHtml } from '../../lib/markdown';
import { pebbleMoodFor } from '../../lib/pebbleAvatar';
import { formatClockTime, formatDurationMs } from '../../lib/theme';
import { aggregateToolChips, formatToolSummary } from '../../lib/toolSummary';
import { BotAvatar } from '../BotAvatar';

export interface InterimSnapshot {
  key: string;
  kind: '' | 'prose' | 'thought';
  text: string;
  plan?: LiveTurnPlan;
  shimmer: string;
}

interface LiveTurnCardProps {
  liveTurn: LiveTurnState;
  botId?: string;
  bots?: BotStatus[];
  waiting?: boolean;
  lang: ResolvedLang;
  expanded: boolean;
  onToggle: () => void;
}

interface DisplayedInterim {
  seq: number;
  kind: '' | 'prose' | 'thought';
  text: string;
  plan?: LiveTurnPlan;
}

const ChecklistIcon: React.FC = () => (
  <svg
    width="13"
    height="13"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="2"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <path d="m3 17 2 2 4-4" />
    <path d="m3 7 2 2 4-4" />
    <path d="M13 6h8" />
    <path d="M13 12h8" />
    <path d="M13 18h8" />
  </svg>
);

const settleDelayClass = (idx: number): string => {
  if (idx <= 0) return '';
  if (idx === 1) return ' settle-d1';
  if (idx === 2) return ' settle-d2';
  if (idx === 3) return ' settle-d3';
  return ' settle-d4';
};

const splitThoughtLines = (text: string): string[] => {
  const trimmed = text.trim();
  if (!trimmed) return [];
  return trimmed
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean);
};

const ElapsedTimer: React.FC<{ turnId: string; startedAt: number }> = React.memo(({ turnId, startedAt }) => {
  const [nowMs, setNowMs] = useState(() => Date.now());

  useEffect(() => {
    if (startedAt <= 0) return;
    setNowMs(Date.now());
    const tick = () => {
      if (!document.hidden) setNowMs(Date.now());
    };
    const id = window.setInterval(tick, 1000);
    document.addEventListener('visibilitychange', tick);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', tick);
    };
  }, [turnId, startedAt]);

  const elapsedMs = startedAt > 0 ? Math.max(0, nowMs - startedAt) : 0;
  const elapsedText = elapsedMs >= 1000 ? formatDurationMs(elapsedMs) : '';
  if (!elapsedText) return null;
  return <span className="agent-reply-meta">{`· ${elapsedText}`}</span>;
});

const LiveTurnCardInner: React.FC<LiveTurnCardProps> = ({
  liveTurn,
  botId,
  bots,
  waiting = false,
  lang,
  expanded,
  onToggle,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [entering, setEntering] = useState(true);
  const [displayed, setDisplayed] = useState<DisplayedInterim>(() => ({
    seq: liveTurn.segmentSeq,
    kind: liveTurn.interimKind,
    text: liveTurn.interimText,
    plan: liveTurn.plan,
  }));

  const slotRef = useRef<HTMLDivElement | null>(null);
  const bubbleRef = useRef<HTMLDivElement | null>(null);
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const vaporizingRef = useRef(false);
  const cancelVaporRef = useRef<(() => void) | null>(null);
  const latestRef = useRef<DisplayedInterim>({
    seq: liveTurn.segmentSeq,
    kind: liveTurn.interimKind,
    text: liveTurn.interimText,
    plan: liveTurn.plan,
  });

  latestRef.current = {
    seq: liveTurn.segmentSeq,
    kind: liveTurn.interimKind,
    text: liveTurn.interimText,
    plan: liveTurn.plan,
  };

  useEffect(() => {
    return () => {
      cancelVaporRef.current?.();
      cancelVaporRef.current = null;
      vaporizingRef.current = false;
    };
  }, []);

  // Trigger 600ms whole-bubble dust vaporize whenever segmentSeq advances over existing interim text.
  useEffect(() => {
    const nextSeq = liveTurn.segmentSeq;
    const nextKind = liveTurn.interimKind;
    const nextText = liveTurn.interimText;
    const nextPlan = liveTurn.plan;

    if (vaporizingRef.current) {
      return;
    }

    if (nextSeq > displayed.seq && displayed.text.trim() && slotRef.current && bubbleRef.current) {
      vaporizingRef.current = true;
      setEntering(false);
      cancelVaporRef.current?.();
      cancelVaporRef.current = runBubbleVaporize({
        slotEl: slotRef.current,
        bubbleEl: bubbleRef.current,
        bodyEl: bodyRef.current,
        durationMs: DEFAULT_VAPORIZE_DURATION_MS,
        includeSurfaceMotes: false,
        onSwap: () => {
          setDisplayed({ ...latestRef.current });
          setEntering(true);
        },
        onDone: () => {
          vaporizingRef.current = false;
          cancelVaporRef.current = null;
        },
      });
      return;
    }

    if (
      nextSeq !== displayed.seq ||
      nextKind !== displayed.kind ||
      nextText !== displayed.text ||
      nextPlan?.done !== displayed.plan?.done ||
      nextPlan?.total !== displayed.plan?.total ||
      nextPlan?.current !== displayed.plan?.current
    ) {
      const appeared = !displayed.text.trim() && !displayed.plan && Boolean(nextText.trim() || nextPlan);
      setDisplayed({ seq: nextSeq, kind: nextKind, text: nextText, plan: nextPlan });
      if (appeared) setEntering(true);
    }
  }, [
    liveTurn.segmentSeq,
    liveTurn.interimKind,
    liveTurn.interimText,
    liveTurn.plan,
    displayed.seq,
    displayed.kind,
    displayed.text,
    displayed.plan,
  ]);

  const toolChips = useMemo(() => aggregateToolChips(liveTurn.steps), [liveTurn.steps]);
  const semanticSummary = useMemo(
    () => formatToolSummary(toolChips, (k, vars) => translate(lang, k, vars)),
    [toolChips, lang]
  );

  const pillLabel =
    semanticSummary ||
    (liveTurn.lastTool ? t('callingTool', { tool: liveTurn.lastTool }) : t('processing'));

  const shimmerLabel = liveTurn.lastTool
    ? t('callingToolEllipsis', { tool: liveTurn.lastTool })
    : t('thinking');

  const mood = pebbleMoodFor(liveTurn.lastTool, displayed.kind || liveTurn.interimKind, waiting);

  const drawerHistory = useMemo(() => {
    const items = [...liveTurn.segments];
    const active = liveTurn.interimText.trim();
    if (
      active &&
      liveTurn.interimKind &&
      (items.length === 0 || items[items.length - 1].text !== active)
    ) {
      items.push({
        seq: liveTurn.segmentSeq || items.length + 1,
        kind: liveTurn.interimKind,
        text: active,
        createdAt: liveTurn.startedAt || Date.now(),
      });
    }
    return items;
  }, [
    liveTurn.segments,
    liveTurn.interimText,
    liveTurn.interimKind,
    liveTurn.segmentSeq,
    liveTurn.startedAt,
  ]);

  const showInterimBubble = Boolean(displayed.text.trim() || displayed.plan);
  const isProse = displayed.kind === 'prose' && Boolean(displayed.text.trim());
  const thoughtLines = useMemo(
    () => (isProse ? [] : splitThoughtLines(displayed.text)),
    [isProse, displayed.text]
  );
  const proseHtml = useMemo(
    () =>
      isProse
        ? renderMarkdownHtml(
            displayed.text,
            t('copy'),
            {
              details: t('mdDetails'),
              image: t('mdImage'),
            },
            { uncached: true }
          )
        : '',
    [isProse, displayed.text, lang]
  );
  const hasRawText = Boolean(liveTurn.text && liveTurn.text.trim());
  const showRawTextHtml = expanded && drawerHistory.length === 0 && hasRawText;
  const rawTextHtml = useMemo(
    () =>
      showRawTextHtml
        ? renderMarkdownHtml(
            liveTurn.text,
            translate(lang, 'copy'),
            {
              details: translate(lang, 'mdDetails'),
              image: translate(lang, 'mdImage'),
            },
            { uncached: true }
          )
        : '',
    [showRawTextHtml, liveTurn.text, lang]
  );

  return (
    <div className="msg bot live-turn-row">
      <div className="live-turn-group">
        <details className="agent-reply-card live-turn-card" open={expanded}>
          <summary
            className="agent-reply-summary live-turn-summary"
            onClick={(e) => {
              e.preventDefault();
              onToggle();
            }}
          >
            <svg
              className="agent-reply-chev"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2.2"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <path d="m9 18 6-6-6-6" />
            </svg>
            {botId ? (
              <BotAvatar id={botId} bots={bots} mood={mood} className="live-turn-av" />
            ) : (
              <span className="live-turn-dot" aria-hidden="true" />
            )}
            <span className="agent-reply-label">{pillLabel}</span>
            <ElapsedTimer turnId={liveTurn.turnId} startedAt={liveTurn.startedAt} />
          </summary>
          {expanded && (
            <div className="agent-reply-body">
              {toolChips.length > 0 && (
                <div className="agent-reply-tools">
                  {toolChips.map((chip) => (
                    <span key={chip} className="agent-reply-tool">
                      {chip}
                    </span>
                  ))}
                </div>
              )}
              {drawerHistory.length > 0 ? (
                <div className="live-drawer-steps">
                  {drawerHistory.map((seg) => (
                    <div key={`${seg.seq}-${seg.kind}`} className="live-drawer-step">
                      <span className="live-drawer-step-t">
                        {formatClockTime(new Date(seg.createdAt).toISOString())}
                      </span>
                      <span className="live-drawer-step-txt">
                        {`${seg.kind === 'thought' ? t('worklogThoughtTag') : t('worklogProseTag')} · ${seg.text}`}
                      </span>
                    </div>
                  ))}
                </div>
              ) : hasRawText ? (
                <div
                  className="agent-reply-content"
                  dangerouslySetInnerHTML={{ __html: rawTextHtml }}
                />
              ) : toolChips.length === 0 ? (
                <div className="live-turn-text">{t('processing')}</div>
              ) : null}
            </div>
          )}
        </details>

        {showInterimBubble && (
          <div ref={slotRef} className="live-reply-slot">
            {isProse ? (
              <div
                key={`prose-${displayed.seq}`}
                ref={bubbleRef}
                className={`bubble interim-bubble live-prose-bubble${entering ? ' entering' : ''}`}
                onAnimationEnd={(e) => {
                  if (e.target === e.currentTarget) setEntering(false);
                }}
              >
                {displayed.plan && (
                  <div className="interim-task">
                    <ChecklistIcon />
                    <strong>
                      {t('planProgress', {
                        done: displayed.plan.done,
                        total: displayed.plan.total,
                      })}
                    </strong>
                    {displayed.plan.current && (
                      <>
                        <span>·</span>
                        <span className="interim-task-label">{displayed.plan.current}</span>
                      </>
                    )}
                  </div>
                )}
                <div
                  ref={bodyRef}
                  className="live-prose-body"
                  dangerouslySetInnerHTML={{ __html: proseHtml }}
                />
                <div className="interim-foot">
                  <span className="shimmer-txt">{shimmerLabel}</span>
                </div>
              </div>
            ) : (
              <div
                key={`thought-${displayed.seq}`}
                ref={bubbleRef}
                className={`interim-thought-plain${entering ? ' entering' : ''}`}
                onAnimationEnd={(e) => {
                  if (e.target === e.currentTarget) setEntering(false);
                }}
              >
                {displayed.plan && (
                  <div className="interim-task">
                    <ChecklistIcon />
                    <strong>
                      {t('planProgress', {
                        done: displayed.plan.done,
                        total: displayed.plan.total,
                      })}
                    </strong>
                    {displayed.plan.current && (
                      <>
                        <span>·</span>
                        <span className="interim-task-label">{displayed.plan.current}</span>
                      </>
                    )}
                  </div>
                )}
                {thoughtLines.length > 0 && (
                  <div ref={bodyRef} className="interim-body">
                    {thoughtLines.map((ln, idx) => (
                      <span
                        key={`${displayed.seq}-${idx}`}
                        className={`settle-line${settleDelayClass(idx + (displayed.plan ? 1 : 0))}`}
                      >
                        {ln}
                      </span>
                    ))}
                  </div>
                )}
                <div
                  className={`interim-foot${settleDelayClass(
                    thoughtLines.length + (displayed.plan ? 1 : 0)
                  )}`}
                >
                  <span className="shimmer-txt">{shimmerLabel}</span>
                </div>
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
};

export const LiveTurnCard = React.memo(LiveTurnCardInner);

interface DepartingInterimVaporProps {
  snapshot: InterimSnapshot;
  lang: ResolvedLang;
  onSwap?: () => void;
  onDone: () => void;
}

/**
 * Plays a one-shot 600ms dust vaporize on the outgoing interim bubble as a live
 * turn transitions into its final settled reply.
 */
export const DepartingInterimVapor: React.FC<DepartingInterimVaporProps> = ({
  snapshot,
  lang,
  onSwap,
  onDone,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const slotRef = useRef<HTMLDivElement | null>(null);
  const bubbleRef = useRef<HTMLDivElement | null>(null);
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const onSwapRef = useRef(onSwap);
  const onDoneRef = useRef(onDone);
  onSwapRef.current = onSwap;
  onDoneRef.current = onDone;

  useEffect(() => {
    const slotEl = slotRef.current;
    const bubbleEl = bubbleRef.current;
    if (!slotEl || !bubbleEl) {
      onSwapRef.current?.();
      onDoneRef.current();
      return undefined;
    }
    const cancel = runBubbleVaporize({
      slotEl,
      bubbleEl,
      bodyEl: bodyRef.current,
      durationMs: DEFAULT_VAPORIZE_DURATION_MS,
      includeSurfaceMotes: false,
      onSwap: () => onSwapRef.current?.(),
      onDone: () => onDoneRef.current(),
    });
    return cancel;
  }, [snapshot.key]);

  const isProse = snapshot.kind === 'prose';
  return (
    <div className="msg bot live-turn-row departing-interim-row" aria-hidden="true">
      <div ref={slotRef} className="live-reply-slot">
        <div ref={bubbleRef} className={isProse ? 'bubble interim-bubble' : 'interim-thought-plain'}>
          {snapshot.plan && (
            <div className="interim-task">
              <ChecklistIcon />
              <strong>
                {t('planProgress', {
                  done: snapshot.plan.done,
                  total: snapshot.plan.total,
                })}
              </strong>
              {snapshot.plan.current && (
                <>
                  <span>·</span>
                  <span className="interim-task-label">{snapshot.plan.current}</span>
                </>
              )}
            </div>
          )}
          {snapshot.text.trim() && (
            <div
              ref={bodyRef}
              className={`interim-body${isProse ? ' is-prose' : ''}`}
            >
              {snapshot.text}
            </div>
          )}
          <div className="interim-foot">
            <span className="shimmer-txt">{snapshot.shimmer}</span>
          </div>
        </div>
      </div>
    </div>
  );
};
