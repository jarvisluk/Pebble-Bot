import React, { useEffect, useMemo, useRef, useState } from 'react';
import type { ResolvedLang } from '../../types';
import type { LiveTurnPlan, LiveTurnState } from '../../lib/liveTurn';
import { DEFAULT_VAPORIZE_DURATION_MS, runBubbleVaporize } from '../../lib/dustVaporize';
import { translate } from '../../lib/i18n';
import { renderMarkdownHtml } from '../../lib/markdown';
import { formatClockTime, formatDurationMs } from '../../lib/theme';
import { aggregateToolChips, formatToolSummary } from '../../lib/toolSummary';

export interface InterimSnapshot {
  key: string;
  kind: '' | 'prose' | 'thought';
  text: string;
  plan?: LiveTurnPlan;
  shimmer: string;
}

interface LiveTurnCardProps {
  liveTurn: LiveTurnState;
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

export const LiveTurnCard: React.FC<LiveTurnCardProps> = ({
  liveTurn,
  lang,
  expanded,
  onToggle,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [nowMs, setNowMs] = useState(() => Date.now());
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
  }, [liveTurn.turnId]);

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

  const elapsedMs = liveTurn.startedAt > 0 ? Math.max(0, nowMs - liveTurn.startedAt) : 0;
  const elapsedText = elapsedMs >= 1000 ? formatDurationMs(elapsedMs) : '';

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
  const hasRawText = Boolean(liveTurn.text && liveTurn.text.trim());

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
            <span className="live-turn-dot" aria-hidden="true" />
            <span className="agent-reply-label">{pillLabel}</span>
            {elapsedText && <span className="agent-reply-meta">{`· ${elapsedText}`}</span>}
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
                  dangerouslySetInnerHTML={{
                    __html: renderMarkdownHtml(liveTurn.text, t('copy'), {
                      details: t('mdDetails'),
                      image: t('mdImage'),
                    }),
                  }}
                />
              ) : toolChips.length === 0 ? (
                <div className="live-turn-text">{t('processing')}</div>
              ) : null}
            </div>
          )}
        </details>

        {showInterimBubble && (
          <div ref={slotRef} className="live-reply-slot">
            <div
              ref={bubbleRef}
              className={`interim-bubble${entering ? ' entering' : ''}`}
              onAnimationEnd={() => setEntering(false)}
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
              {displayed.text.trim() && (
                <div
                  ref={bodyRef}
                  className={`interim-body${displayed.kind === 'prose' ? ' is-prose' : ''}`}
                >
                  {displayed.text}
                </div>
              )}
              <div className="interim-foot">
                <span className="shimmer-txt">{shimmerLabel}</span>
              </div>
            </div>
          </div>
        )}
      </div>
    </div>
  );
};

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
      onSwap: () => onSwapRef.current?.(),
      onDone: () => onDoneRef.current(),
    });
    return cancel;
  }, [snapshot.key]);

  return (
    <div className="msg bot live-turn-row departing-interim-row" aria-hidden="true">
      <div ref={slotRef} className="live-reply-slot">
        <div ref={bubbleRef} className="interim-bubble">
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
              className={`interim-body${snapshot.kind === 'prose' ? ' is-prose' : ''}`}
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
