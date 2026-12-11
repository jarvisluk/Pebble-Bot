import React, { useEffect, useState } from 'react';
import type { ResolvedLang } from '../../types';
import type { LiveTurnState } from '../../lib/liveTurn';
import { translate } from '../../lib/i18n';
import { renderMarkdownHtml } from '../../lib/markdown';
import { formatDurationMs } from '../../lib/theme';

interface LiveTurnCardProps {
  liveTurn: LiveTurnState;
  lang: ResolvedLang;
  expanded: boolean;
  onToggle: () => void;
}

export const LiveTurnCard: React.FC<LiveTurnCardProps> = ({
  liveTurn,
  lang,
  expanded,
  onToggle,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [nowMs, setNowMs] = useState(() => Date.now());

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

  const elapsedMs = liveTurn.startedAt > 0 ? Math.max(0, nowMs - liveTurn.startedAt) : 0;
  const elapsedText = elapsedMs >= 1000 ? formatDurationMs(elapsedMs) : '';
  const summaryMeta = [
    liveTurn.toolCount > 0 ? t('msgToolCalls', { count: liveTurn.toolCount }) : '',
    elapsedText ? t('msgDuration', { dur: elapsedText }) : '',
  ]
    .filter(Boolean)
    .join(' · ');

  const hasText = Boolean(liveTurn.text && liveTurn.text.trim());
  const hasSteps = liveTurn.steps.length > 0;

  return (
    <div className="msg bot live-turn-row">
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
          <span className="agent-reply-label">
            {liveTurn.lastTool ? t('callingTool', { tool: liveTurn.lastTool }) : t('processing')}
          </span>
          {summaryMeta && <span className="agent-reply-meta">{`· ${summaryMeta}`}</span>}
        </summary>
        {expanded && (
          <div className="agent-reply-body">
            {hasText && (
              <div
                className="agent-reply-content"
                dangerouslySetInnerHTML={{
                  __html: renderMarkdownHtml(liveTurn.text, t('copy'), {
                    details: t('mdDetails'),
                    image: t('mdImage'),
                  }),
                }}
              />
            )}
            {hasSteps && (
              <div className="agent-reply-tools">
                {liveTurn.steps.map((s) => (
                  <span key={`${s.seq}-${s.tool}`} className="agent-reply-tool">
                    {s.tool}
                  </span>
                ))}
              </div>
            )}
            {!hasText && !hasSteps && <div className="live-turn-text">{t('processing')}</div>}
          </div>
        )}
      </details>
    </div>
  );
};
