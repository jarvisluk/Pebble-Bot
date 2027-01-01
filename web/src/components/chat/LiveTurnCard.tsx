import '../../styles/features/chat-live-turn.css';
import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { BotStatus, ResolvedLang } from '../../types';
import {
  getSelectionTextInContainer,
  liveProseExpandKey,
  liveProseTurnKey,
  shouldCollapseMessage,
  shouldToggleBubbleOnBodyClick,
} from '../../lib/chatBubbleCollapse';
import { bubbleExpandStore, useBubbleExpanded } from '../../lib/bubbleExpandStore';
import {
  buildLinearTimeline,
  isNoReplyMarker,
  visibleLiveTimelineItems,
  type LinearTimelineItem,
  type LiveTurnState,
  type LiveTurnToolStep,
} from '../../lib/liveTurn';
import { translate } from '../../lib/i18n';
import { renderMarkdownHtml, renderStreamingMarkdownParts } from '../../lib/markdown';
import { getSyntaxHighlighterVersion, subscribeSyntaxHighlighter } from '../../lib/syntaxHighlightLoader';
import { pebbleMoodFor } from '../../lib/pebbleAvatar';
import { prefersReducedMotion } from '../../lib/reducedMotion';
import { useStreamDrip } from '../../lib/streamDrip';
import { formatClockTime, formatDurationMs } from '../../lib/theme';
import { aggregateToolChips, formatToolChipLabel, formatToolSummary } from '../../lib/toolSummary';
import { BotAvatar } from '../BotAvatar';

interface LiveTurnCardProps {
  liveTurn: LiveTurnState;
  botId?: string;
  bots?: BotStatus[];
  waiting?: boolean;
  showThinking?: boolean;
  lang: ResolvedLang;
  expanded: boolean;
  onToggle: () => void;
}

const MAX_INLINE_TOOL_CHIPS = 4;
const MAX_FOOTER_TOOL_CHARS = 48;
const THOUGHT_COMPACT_CHARS = 220;
const THOUGHT_COMPACT_LINES = 3;
const NOOP_HL_SUBSCRIBE = () => () => {};
const ZERO_HL_VERSION = () => 0;

function compactToolLabel(raw: string, maxLen = MAX_FOOTER_TOOL_CHARS): string {
  const clean = raw.trim().replace(/\s+/g, ' ');
  if (clean.length <= maxLen) return clean;
  return `${clean.slice(0, maxLen - 1).trimEnd()}\u2026`;
}

const ChecklistIcon: React.FC = () => (
  <svg
    width="12"
    height="12"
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

const ToolIcon: React.FC = () => (
  <svg
    className="live-tl-tool-ico"
    width="12"
    height="12"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="2"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z" />
  </svg>
);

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

interface LiveThoughtItemProps {
  text: string;
  isActive: boolean;
  lang: ResolvedLang;
}

const LiveThoughtItem: React.FC<LiveThoughtItemProps> = React.memo(({ text, isActive, lang }) => {
  const [expanded, setExpanded] = useState(false);
  const isLong = useMemo(() => {
    if (text.length > THOUGHT_COMPACT_CHARS) return true;
    let newlines = 0;
    for (let i = 0; i < text.length; i += 1) {
      if (text.charCodeAt(i) === 10) {
        newlines += 1;
        if (newlines >= THOUGHT_COMPACT_LINES) return true;
      }
    }
    return false;
  }, [text]);

  const clamped = isLong && !expanded;
  return (
    <div className={`live-tl-thought${isActive ? ' is-active' : ''}`}>
      <div className={`live-tl-thought-body${clamped ? ' is-clamped' : ''}`}>{text}</div>
      {isLong && (
        <button
          type="button"
          className="live-tl-toggle"
          onClick={() => setExpanded((v) => !v)}
          aria-expanded={expanded}
        >
          {translate(lang, expanded ? 'taskStripCollapse' : 'taskStripExpand')}
        </button>
      )}
    </div>
  );
});

interface LiveToolBurstItemProps {
  steps: LiveTurnToolStep[];
  lang: ResolvedLang;
}

const EMPTY_DRAWER_HISTORY: LiveTurnState['segments'] = [];

function sameToolBurstSteps(a: LiveTurnToolStep[], b: LiveTurnToolStep[]): boolean {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i += 1) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

const LiveToolBurstItem: React.FC<LiveToolBurstItemProps> = React.memo(({ steps, lang }) => {
  const [showAll, setShowAll] = useState(false);
  const [expandedChip, setExpandedChip] = useState<string | null>(null);
  const chips = useMemo(() => aggregateToolChips(steps), [steps]);
  const summary = useMemo(
    () => formatToolSummary(chips, (k, vars) => translate(lang, k, vars)),
    [chips, lang]
  );
  if (chips.length === 0) return null;
  const overflow = chips.length > MAX_INLINE_TOOL_CHIPS ? chips.length - MAX_INLINE_TOOL_CHIPS : 0;
  const visibleChips = showAll || overflow === 0 ? chips : chips.slice(0, MAX_INLINE_TOOL_CHIPS);

  return (
    <div className="live-tl-tool-burst" title={summary || undefined}>
      <ToolIcon />
      <div className={`live-tl-tool-chips${showAll ? ' is-expanded' : ''}`}>
        {visibleChips.map((chip) => {
          const isOpen = expandedChip === chip;
          const displayLabel = isOpen ? chip : formatToolChipLabel(chip);
          return (
            <button
              key={chip}
              type="button"
              className={`live-tl-tool-chip${isOpen ? ' is-expanded' : ''}`}
              title={chip}
              aria-expanded={isOpen}
              onClick={() => setExpandedChip((cur) => (cur === chip ? null : chip))}
            >
              {displayLabel}
            </button>
          );
        })}
        {overflow > 0 && (
          <button
            type="button"
            className="live-tl-tool-more"
            onClick={() => setShowAll((v) => !v)}
            aria-expanded={showAll}
          >
            {showAll ? translate(lang, 'taskStripCollapse') : `+${overflow}`}
          </button>
        )}
      </div>
    </div>
  );
}, (prev, next) => prev.lang === next.lang && sameToolBurstSteps(prev.steps, next.steps));

interface LiveProseItemProps {
  seq: number;
  expandKey: string;
  text: string;
  isActive: boolean;
  lang: ResolvedLang;
  shimmerLabel: string;
  htmlCache: Map<string, string>;
}

function findLastNonEmptyTextNode(root: Node | null): Text | null {
  if (!root) return null;
  let node: Node | null = root.lastChild;
  while (node) {
    if (node.nodeType === 3) {
      if (node.nodeValue && node.nodeValue.length > 0) {
        return node as Text;
      }
      node = node.previousSibling;
      continue;
    }
    const found = findLastNonEmptyTextNode(node);
    if (found) return found;
    node = node.previousSibling;
  }
  return null;
}

const LiveProseStableHtml: React.FC<{ html: string }> = React.memo(({ html }) => {
  if (!html) return null;
  return <div className="live-prose-stable" dangerouslySetInnerHTML={{ __html: html }} />;
});

const LiveProseItem: React.FC<LiveProseItemProps> = React.memo(
  ({ seq, expandKey, text, isActive, lang, shimmerLabel, htmlCache }) => {
    const displayedText = useStreamDrip(text, isActive);
    const effectiveText = isActive ? displayedText : text;
    const isBubbleExpanded = useBubbleExpanded(expandKey);
    const collapsible = shouldCollapseMessage('assistant', effectiveText, isActive);
    const collapsed = collapsible && !isBubbleExpanded;
    const hasFencedCode =
      displayedText.includes('```') ||
      displayedText.includes('~~~') ||
      (text !== displayedText && (text.includes('```') || text.includes('~~~')));
    const hlVer = useSyncExternalStore(
      hasFencedCode ? subscribeSyntaxHighlighter : NOOP_HL_SUBSCRIBE,
      hasFencedCode ? getSyntaxHighlighterVersion : ZERO_HL_VERSION,
      hasFencedCode ? getSyntaxHighlighterVersion : ZERO_HL_VERSION,
    );
    const tailRef = useRef<HTMLDivElement | null>(null);
    const shellRef = useRef<HTMLDivElement | null>(null);
    const innerRef = useRef<HTMLDivElement | null>(null);
    const prevLenRef = useRef(0);
    const prevTailHtmlRef = useRef<string>('');

    const handleToggleBubble = useCallback(() => {
      if (!expandKey) return;
      bubbleExpandStore.toggle(expandKey);
    }, [expandKey]);

    const handleBubbleBodyClick = useCallback(
      (e: React.MouseEvent<HTMLDivElement>) => {
        const selectionText =
          typeof window !== 'undefined'
            ? getSelectionTextInContainer(window.getSelection(), e.currentTarget)
            : '';
        if (
          !shouldToggleBubbleOnBodyClick({
            target: e.target as (EventTarget & { closest?: (s: string) => Element | null; parentElement?: Element | null }) | null,
            defaultPrevented: e.defaultPrevented,
            selectionText,
            hasModifierKey: e.metaKey || e.ctrlKey || e.altKey || e.shiftKey,
          })
        ) {
          return;
        }
        handleToggleBubble();
      },
      [handleToggleBubble],
    );

    const mdLabels = useMemo(
      () => ({
        copy: translate(lang, 'copy'),
        labels: {
          details: translate(lang, 'mdDetails'),
          image: translate(lang, 'mdImage'),
        },
      }),
      [lang]
    );

    const staticHtml = useMemo(() => {
      if (isActive) return '';
      const key = `${hlVer}\u0000${lang}\u0000${seq}\u0000${text}`;
      const hit = htmlCache.get(key);
      if (hit !== undefined) return hit;
      const rendered = renderMarkdownHtml(text, mdLabels.copy, mdLabels.labels);
      if (htmlCache.size >= 64) {
        const oldestKey = htmlCache.keys().next().value;
        if (oldestKey !== undefined) htmlCache.delete(oldestKey);
      }
      htmlCache.set(key, rendered);
      return rendered;
    }, [seq, text, isActive, lang, mdLabels, htmlCache, hlVer]);

    const streamParts = useMemo(() => {
      if (!isActive) return null;
      return renderStreamingMarkdownParts(displayedText, mdLabels.copy, mdLabels.labels);
    }, [displayedText, isActive, mdLabels, hlVer]);

    // Clear inline height synchronously before paint when collapsed or inactive so it never conflicts with max-height: 240px.
    useLayoutEffect(() => {
      const shell = shellRef.current;
      if (!shell) return;
      if (!isActive || collapsed) {
        shell.style.height = '';
      }
    }, [isActive, collapsed]);

    // Decoupled height transition via ResizeObserver (avoids synchronous offsetHeight forced reflow).
    useEffect(() => {
      const shell = shellRef.current;
      const inner = innerRef.current;
      if (!shell || !inner) return;
      if (!isActive || collapsed) {
        shell.style.height = '';
        return;
      }
      if (typeof ResizeObserver === 'undefined') return;
      const ro = new ResizeObserver((entries) => {
        const entry = entries[0];
        if (!entry) return;
        const box = Array.isArray(entry.borderBoxSize) ? entry.borderBoxSize[0] : entry.borderBoxSize;
        const h = box ? box.blockSize : entry.contentRect.height;
        shell.style.height = `${h}px`;
      });
      ro.observe(inner);
      return () => ro.disconnect();
    }, [isActive, collapsed]);

    useLayoutEffect(() => {
      if (!isActive) {
        prevLenRef.current = text.length;
        prevTailHtmlRef.current = '';
        return;
      }
      const tailEl = tailRef.current;
      const tailHtml = streamParts?.tailHtml ?? '';
      const displayedLen = displayedText.length;
      const htmlChanged = tailHtml !== prevTailHtmlRef.current;
      const needsReseed = Boolean(tailEl && tailHtml && tailEl.childNodes.length === 0);
      const delta = displayedLen - prevLenRef.current;
      if (!htmlChanged && !needsReseed && delta <= 0) {
        if (delta < 0) prevLenRef.current = displayedLen;
        return;
      }
      if (tailEl && (htmlChanged || needsReseed)) {
        tailEl.innerHTML = tailHtml;
        prevTailHtmlRef.current = tailHtml;
      }

      prevLenRef.current = displayedLen;
      if (delta <= 0 || !tailEl) return;
      if (prefersReducedMotion()) {
        return;
      }

      // O(depth) reverse lookup inside only the active trailing block for Scheme C (pebble-rise).
      const lastTextNode = findLastNonEmptyTextNode(tailEl);
      if (!lastTextNode || !lastTextNode.parentNode) return;
      const raw = lastTextNode.nodeValue || '';
      const take = Math.min(raw.length, Math.max(1, Math.min(delta, 24)));
      const head = raw.slice(0, raw.length - take);
      const tail = raw.slice(raw.length - take);
      const frag = document.createDocumentFragment();
      if (head) frag.appendChild(document.createTextNode(head));
      const span = document.createElement('span');
      span.className = 'live-prose-tok';
      span.textContent = tail;
      frag.appendChild(span);
      lastTextNode.parentNode.replaceChild(frag, lastTextNode);
    }, [streamParts?.tailHtml, displayedText, isActive, text.length]);

    if (!effectiveText.trim()) {
      return null;
    }

    const proseBodyEl = isActive ? (
      <div className="live-prose-body">
        <div className="md">
          <LiveProseStableHtml html={streamParts?.stableHtml ?? ''} />
          <div ref={tailRef} className="live-prose-tail" />
        </div>
      </div>
    ) : (
      <div className="live-prose-body" dangerouslySetInnerHTML={{ __html: staticHtml }} />
    );

    return (
      <div
        className={`bubble live-tl-prose-bubble${isActive ? ' is-active' : ''}`}
        data-live-prose-active={isActive ? 'true' : 'false'}
        data-displayed-chars={effectiveText.length}
      >
        <div ref={shellRef} className={`live-prose-shell${isActive && !collapsed ? ' is-active' : ''}`}>
          <div ref={innerRef} className="live-prose-inner">
            <div className={collapsible ? `bubble-fold${collapsed ? ' is-collapsed' : ''}` : 'live-prose-wrap'}>
              <div
                className={collapsible ? `bubble-fold-body${collapsed ? ' is-collapsed' : ''}` : 'live-prose-content'}
                data-collapsed={collapsible ? (collapsed ? 'true' : 'false') : undefined}
                data-testid={collapsible ? 'chat.bubble.foldBody' : undefined}
                onClick={collapsible ? handleBubbleBodyClick : undefined}
              >
                {proseBodyEl}
              </div>
              {collapsible && (
                <button
                  type="button"
                  className="bubble-fold-toggle"
                  data-testid="chat.bubble.expandToggle"
                  aria-expanded={!collapsed}
                  onClick={handleToggleBubble}
                >
                  <span className="bubble-fold-toggle-label">
                    {translate(lang, collapsed ? 'expand' : 'collapse')}
                  </span>
                </button>
              )}
            </div>
            {isActive && (
              <div className="live-prose-foot" aria-label={shimmerLabel || undefined}>
                <span className="live-prose-dot" aria-hidden="true" />
              </div>
            )}
          </div>
        </div>
      </div>
    );
  }
);

const LiveTurnCardInner: React.FC<LiveTurnCardProps> = ({
  liveTurn,
  botId,
  bots,
  waiting = false,
  showThinking = true,
  lang,
  expanded,
  onToggle,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const proseHtmlCacheRef = useRef<Map<string, string>>(new Map());
  const prevTurnIdRef = useRef(liveTurn.turnId);
  if (prevTurnIdRef.current !== liveTurn.turnId) {
    proseHtmlCacheRef.current.clear();
    prevTurnIdRef.current = liveTurn.turnId;
  }

  const staticTimeline = useMemo(
    () =>
      buildLinearTimeline({
        ...liveTurn,
        interimText: '',
        text: '',
      }),
    [
      liveTurn.turnId,
      liveTurn.segments,
      liveTurn.steps,
      liveTurn.startedAt,
    ]
  );

  const staticTimelineMeta = useMemo(() => {
    let maxOrder = 0;
    let allOrdered = true;
    const nonToolSeqs = new Set<number>();
    const ids = new Set<string>();
    for (let i = 0; i < staticTimeline.length; i += 1) {
      const item = staticTimeline[i];
      if (item.kind !== 'tool_burst') nonToolSeqs.add(item.seq);
      if (item.order > maxOrder) maxOrder = item.order;
      if (item.order <= 0) allOrdered = false;
      ids.add(item.id);
    }
    return { maxOrder, allOrdered, nonToolSeqs, ids };
  }, [staticTimeline]);

  const displayStaticTimeline = useMemo(
    () => (showThinking ? staticTimeline : staticTimeline.filter((item) => item.kind !== 'thought')),
    [staticTimeline, showThinking]
  );
  const visibleStaticTimeline = useMemo(
    () => visibleLiveTimelineItems(displayStaticTimeline, expanded),
    [displayStaticTimeline, expanded]
  );
  const staticProseOnly = useMemo(() => {
    if (expanded || displayStaticTimeline.length === 0) return displayStaticTimeline;
    let allProse = true;
    for (let i = 0; i < displayStaticTimeline.length; i += 1) {
      if (displayStaticTimeline[i].kind !== 'prose') {
        allProse = false;
        break;
      }
    }
    if (allProse) return displayStaticTimeline;
    return displayStaticTimeline.filter((item) => item.kind === 'prose');
  }, [displayStaticTimeline, expanded]);

  // Decouple high-frequency interimText token updates from static timeline filtering & visibility scans.
  const tailResolution = useMemo<
    | { mode: 'static' }
    | { mode: 'append'; item: LinearTimelineItem }
    | { mode: 'rebuild'; items: LinearTimelineItem[] }
  >(() => {
    const activeText = liveTurn.interimText.trim();
    const fallbackText = !activeText && staticTimeline.length === 0 ? liveTurn.text.trim() : '';
    const tailText = activeText || fallbackText;
    const tailKind: '' | 'prose' | 'thought' = activeText
      ? liveTurn.interimKind || 'prose'
      : fallbackText
        ? 'prose'
        : '';
    if (!tailText || !tailKind || (tailKind === 'prose' && isNoReplyMarker(tailText))) {
      return { mode: 'static' };
    }

    const baseLen = staticTimeline.length;
    const lastBase = baseLen > 0 ? staticTimeline[baseLen - 1] : undefined;
    if (
      lastBase &&
      lastBase.kind !== 'tool_burst' &&
      lastBase.kind === tailKind &&
      lastBase.text === tailText
    ) {
      return { mode: 'static' };
    }

    const tailOrder =
      typeof liveTurn.interimOrder === 'number' &&
      Number.isFinite(liveTurn.interimOrder) &&
      liveTurn.interimOrder > 0
        ? liveTurn.interimOrder
        : 0;

    if (baseLen > 0) {
      if (liveTurn.segmentSeq <= 0) {
        return { mode: 'rebuild', items: buildLinearTimeline(liveTurn) };
      }
      if (staticTimelineMeta.nonToolSeqs.has(liveTurn.segmentSeq)) {
        return { mode: 'rebuild', items: buildLinearTimeline(liveTurn) };
      }
      if (
        staticTimelineMeta.allOrdered &&
        staticTimelineMeta.maxOrder > 0 &&
        tailOrder > 0 &&
        tailOrder < staticTimelineMeta.maxOrder
      ) {
        return { mode: 'rebuild', items: buildLinearTimeline(liveTurn) };
      }
    }

    const tailSeq = liveTurn.segmentSeq > 0 ? liveTurn.segmentSeq : baseLen + 1;
    const baseId = `${tailKind}-${tailSeq}`;
    let id = baseId;
    if (baseLen > 0 && staticTimelineMeta.ids.has(baseId)) {
      let n = 2;
      while (staticTimelineMeta.ids.has(`${baseId}-${n}`)) n += 1;
      id = `${baseId}-${n}`;
    }

    return {
      mode: 'append',
      item: {
        id,
        kind: tailKind,
        seq: tailSeq,
        order: tailOrder,
        createdAt: liveTurn.startedAt || 0,
        text: tailText,
        isActive: true,
      },
    };
  }, [
    staticTimeline,
    staticTimelineMeta,
    liveTurn.interimText,
    liveTurn.text,
    liveTurn.interimKind,
    liveTurn.segmentSeq,
    liveTurn.interimOrder,
    liveTurn.startedAt,
  ]);

  const rebuiltDisplayTimeline = useMemo(() => {
    if (tailResolution.mode !== 'rebuild') return undefined;
    return showThinking
      ? tailResolution.items
      : tailResolution.items.filter((item) => item.kind !== 'thought');
  }, [tailResolution, showThinking]);

  const timelineLength =
    tailResolution.mode === 'static'
      ? staticTimeline.length
      : tailResolution.mode === 'append'
        ? staticTimeline.length + 1
        : tailResolution.items.length;

  const displayTimelineLength =
    tailResolution.mode === 'static'
      ? displayStaticTimeline.length
      : tailResolution.mode === 'append'
        ? displayStaticTimeline.length + (showThinking || tailResolution.item.kind !== 'thought' ? 1 : 0)
        : (rebuiltDisplayTimeline?.length ?? 0);

  const visibleTimeline = useMemo(() => {
    if (tailResolution.mode === 'static') return visibleStaticTimeline;
    if (tailResolution.mode === 'rebuild') {
      return visibleLiveTimelineItems(rebuiltDisplayTimeline ?? [], expanded);
    }
    const tailItem = tailResolution.item;
    if (!showThinking && tailItem.kind === 'thought') {
      return visibleStaticTimeline;
    }
    if (expanded) {
      return displayStaticTimeline.length === 0 ? [tailItem] : [...displayStaticTimeline, tailItem];
    }
    return staticProseOnly.length === 0 ? [tailItem] : [...staticProseOnly, tailItem];
  }, [
    tailResolution,
    visibleStaticTimeline,
    rebuiltDisplayTimeline,
    displayStaticTimeline,
    staticProseOnly,
    showThinking,
    expanded,
  ]);
  const toolChips = useMemo(() => aggregateToolChips(liveTurn.steps), [liveTurn.steps]);
  const semanticSummary = useMemo(
    () => formatToolSummary(toolChips, (k, vars) => translate(lang, k, vars)),
    [toolChips, lang]
  );
  const compactLastTool = useMemo(
    () => (liveTurn.lastTool ? compactToolLabel(liveTurn.lastTool) : ''),
    [liveTurn.lastTool]
  );
  const retryLabel = useMemo(() => {
    if (!liveTurn.retry || liveTurn.retry.attempt <= 0) return '';
    const reason = (liveTurn.retry.reason || '').trim();
    return reason
      ? t('retryingWithReason', { attempt: liveTurn.retry.attempt, reason })
      : t('retrying', { attempt: liveTurn.retry.attempt });
  }, [liveTurn.retry, t]);
  const pillLabel = retryLabel || semanticSummary || (compactLastTool ? t('callingTool', { tool: compactLastTool }) : t('processing'));
  const shimmerLabel = compactLastTool ? t('callingToolEllipsis', { tool: compactLastTool }) : t('thinking');
  const mood = pebbleMoodFor(liveTurn.lastTool, liveTurn.interimKind, waiting);

  const drawerHistory = useMemo(() => {
    if (!expanded || displayTimelineLength > 0) return EMPTY_DRAWER_HISTORY;
    const items = showThinking
      ? [...liveTurn.segments]
      : liveTurn.segments.filter((seg) => seg.kind !== 'thought');
    const active = liveTurn.interimText.trim();
    if (
      active &&
      liveTurn.interimKind &&
      (showThinking || liveTurn.interimKind !== 'thought') &&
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
  }, [expanded, displayTimelineLength, showThinking, liveTurn.segments, liveTurn.interimText, liveTurn.interimKind, liveTurn.segmentSeq, liveTurn.startedAt]);

  const hasRawText =
    expanded &&
    timelineLength === 0 &&
    drawerHistory.length === 0 &&
    Boolean(liveTurn.text && liveTurn.text.trim()) &&
    (showThinking || liveTurn.interimKind !== 'thought');
  const showRawTextHtml = hasRawText;
  const rawTextHtml = useMemo(
    () =>
      showRawTextHtml
        ? renderMarkdownHtml(
            liveTurn.text,
            translate(lang, 'copy'),
            { details: translate(lang, 'mdDetails'), image: translate(lang, 'mdImage') },
            { uncached: true }
          )
        : '',
    [showRawTextHtml, liveTurn.text, lang]
  );

  const lastItem = visibleTimeline.length > 0 ? visibleTimeline[visibleTimeline.length - 1] : undefined;
  const tailHasActiveProse = Boolean(lastItem && lastItem.kind === 'prose' && lastItem.isActive);
  const footerLabel = showThinking && lastItem?.kind === 'thought' ? t('thinking') : shimmerLabel;
  const liveTurnKey = liveProseTurnKey(liveTurn.turnId, botId);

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
            {liveTurn.plan && (
              <span
                className="live-plan-badge"
                title={
                  liveTurn.plan.current
                    ? `${t('planProgress', { done: liveTurn.plan.done, total: liveTurn.plan.total })} · ${liveTurn.plan.current}`
                    : undefined
                }
              >
                <ChecklistIcon />
                <span>{t('planProgress', { done: liveTurn.plan.done, total: liveTurn.plan.total })}</span>
              </span>
            )}
          </summary>
          {expanded && displayTimelineLength === 0 && (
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
                <div className="agent-reply-content" dangerouslySetInnerHTML={{ __html: rawTextHtml }} />
              ) : toolChips.length === 0 ? (
                <div className="live-turn-text">{t('processing')}</div>
              ) : null}
            </div>
          )}
        </details>

        {liveTurn.plan?.current && (
          <div className="interim-task live-plan-current">
            <ChecklistIcon />
            <strong>{t('planProgress', { done: liveTurn.plan.done, total: liveTurn.plan.total })}</strong>
            <span>·</span>
            <span className="interim-task-label">{liveTurn.plan.current}</span>
          </div>
        )}

        {visibleTimeline.length > 0 && (
          <div className="live-timeline">
            {visibleTimeline.map((item) => {
              const itemKey = `${liveTurnKey}:${item.id}`;
              if (item.kind === 'thought') {
                if (!showThinking) return null;
                return (
                  <LiveThoughtItem
                    key={itemKey}
                    text={item.text}
                    isActive={item.isActive}
                    lang={lang}
                  />
                );
              }
              if (item.kind === 'tool_burst') {
                return <LiveToolBurstItem key={itemKey} steps={item.steps} lang={lang} />;
              }
              return (
                <LiveProseItem
                  key={itemKey}
                  seq={item.seq}
                  expandKey={liveProseExpandKey(liveTurnKey, item.id)}
                  text={item.text}
                  isActive={item.isActive}
                  lang={lang}
                  shimmerLabel={item.isActive ? shimmerLabel : ''}
                  htmlCache={proseHtmlCacheRef.current}
                />
              );
            })}
            {!tailHasActiveProse && (
              <div className="interim-foot live-tl-foot">
                <span className="shimmer-txt">{footerLabel}</span>
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
};

export const LiveTurnCard = React.memo(LiveTurnCardInner);
