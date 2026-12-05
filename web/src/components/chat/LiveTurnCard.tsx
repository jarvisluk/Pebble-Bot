import React, { useEffect, useState } from 'react';
import type { ResolvedLang } from '../../types';
import type { LiveTurnState } from '../../lib/liveTurn';
import { formatDurationMs } from '../../lib/theme';
import { translate } from '../../lib/i18n';

interface LiveTurnCardProps {
  liveTurn: LiveTurnState;
  lang: ResolvedLang;
}

export const LiveTurnCard: React.FC<LiveTurnCardProps> = ({ liveTurn, lang }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [expanded, setExpanded] = useState(false);
  const [nowMs, setNowMs] = useState(() => Date.now());

  useEffect(() => {
    const tick = () => {
      if (!document.hidden) setNowMs(Date.now());
    };
    const id = window.setInterval(tick, 1000);
    document.addEventListener('visibilitychange', tick);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', tick);
    };
  }, []);

  const elapsedText = formatDurationMs(nowMs - liveTurn.startedAt);
  const summaryMeta = [
    liveTurn.toolCount > 0 ? t('msgToolCalls', { count: liveTurn.toolCount }) : '',
    elapsedText ? t('msgDuration', { dur: elapsedText }) : '',
  ]
    .filter(Boolean)
    .join(' · ');

  return (
    <div className="msg bot live-turn-row">
      <details className="agent-reply-card live-turn-card" open={expanded}>
        <summary
          className="agent-reply-summary live-turn-summary"
          onClick={(e) => {
            e.preventDefault();
            setExpanded((v) => !v);
          }}
        >
          <span className="live-turn-dot" aria-hidden="true" />
          <span className="agent-reply-label">
            {liveTurn.lastTool ? t('callingTool', { tool: liveTurn.lastTool }) : t('processing')}
          </span>
          {summaryMeta && <span className="agent-reply-meta">{`· ${summaryMeta}`}</span>}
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
        </summary>
        {expanded && (
          <div className="agent-reply-body">
            {liveTurn.steps.length > 0 && (
              <div className="agent-reply-tools">
                {liveTurn.steps.map((s) => (
                  <span key={`${s.seq}-${s.tool}`} className="agent-reply-tool">
                    {s.tool}
                  </span>
                ))}
              </div>
            )}
            {liveTurn.text && <div className="live-turn-text">{liveTurn.text}</div>}
          </div>
        )}
      </details>
    </div>
  );
};
