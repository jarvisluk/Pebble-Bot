import React, { useEffect, useRef, useState } from 'react';
import type {
  BotStatus,
  BotTask,
  ChatMessage,
  HarnessInfo,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  QueuedItem,
  ResolvedLang,
  Ripple,
  SecretRespondPayload,
  SettingsData,
  StageRef,
} from '../../types';
import {
  clampPercent,
  formatDurationSec,
  formatTokenCount,
  rotationReasonKey,
} from '../../lib/contextStats';
import { translate } from '../../lib/i18n';
import { renderMarkdownHtml } from '../../lib/markdown';
import type { LiveTurnState } from '../../lib/liveTurn';
import { botColor, countToolCalls, formatClockTime, formatDurationMs, formatStamp } from '../../lib/theme';
import { formatToolSummary, normalizeToolLabel } from '../../lib/toolSummary';
import { findLiveTurnInsertIndex } from '../../lib/chatTimeline';
import { ApprovalCard } from '../ApprovalCard';
import { ActionCard } from '../ActionCard';
import { BotAvatar } from '../BotAvatar';
import { QuestionCard } from '../QuestionCard';
import { SecretRequestCard } from '../SecretRequestCard';
import { StageJumpCard } from '../stage/StageJumpCard';
import { isSubBotLive, taskStatusTone } from '../../lib/tasks';
import { ChatErrorCard } from './ChatErrorCard';
import { DepartingInterimVapor, LiveTurnCard, type InterimSnapshot } from './LiveTurnCard';
import { QueuedTray } from './QueuedTray';
import { SubBotCard } from './SubBotCard';
import { useSearchHighlight } from './useSearchHighlight';
import {
  isImageMedia,
  MessageAttachments,
  UserImageThumbs,
  UserMessageText,
} from './MessageAttachments';

export type TimelineEntry =
  | { kind: 'msg'; msg: ChatMessage }
  | { kind: 'collab'; id: string; peerId: string; items: ChatMessage[]; createdAt: string };

interface ChatMessageListProps {
  scrollRef: React.RefObject<HTMLDivElement | null>;
  onScroll?: () => void;
  onLayoutSettled?: () => void;
  inDesktopSidebar: boolean;
  bots: BotStatus[];
  activeBot?: BotStatus;
  messages: ChatMessage[];
  messagesLoading?: boolean;
  showSyncIndicator?: boolean;
  tasks?: BotTask[];
  ripples?: Ripple[];
  taskToolMap?: Record<string, string>;
  timelineItems: TimelineEntry[];
  seenIds: Set<string>;
  approvals: PendingApproval[];
  questions: PendingQuestion[];
  secrets: PendingSecretRequest[];
  showContextStats?: boolean;
  liveTurn?: LiveTurnState;
  canUseTerminal?: boolean;
  lang: ResolvedLang;
  onOpenCreate: () => void;
  onOpenCollab?: (peerId: string) => void;
  onOpenStageRef?: (ref: StageRef) => void;
  onInspectTask?: (taskId: string) => void;
  onInspectRipple?: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
  onPreviewImage: (media: import('../../types').MessageMedia) => void;
  onReplyApproval: (
    id: string,
    decision: 'allow_once' | 'allow_always' | 'reject',
    optionId?: string,
    reason?: string
  ) => Promise<void>;
  onRespondCard?: (
    cardId: string,
    actionId: string,
    selectedOption?: string,
    values?: Record<string, unknown>
  ) => Promise<void>;
  onReplyQuestion: (id: string, answers: Record<string, unknown>, cancelled: boolean) => Promise<void>;
  onRespondSecret: (id: string, payload: SecretRespondPayload) => Promise<void>;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  jumpRequest?: { id: string; seq: number } | null;
  searchQuery?: string;
  queuedItems?: QueuedItem[];
  queuedCount?: number;
  queueHeld?: boolean;
  onResumeQueue?: () => Promise<void>;
  onSteerQueueItem?: (itemId: number) => Promise<void>;
  onEditQueueItem?: (itemId: number, text: string) => Promise<void>;
  onDeleteQueueItem?: (itemId: number) => Promise<void>;
}

const ChatMessageListInner: React.FC<ChatMessageListProps> = ({
  scrollRef,
  onScroll,
  onLayoutSettled,
  inDesktopSidebar,
  bots,
  activeBot,
  messages,
  messagesLoading = false,
  showSyncIndicator = false,
  tasks = [],
  ripples = [],
  taskToolMap = {},
  timelineItems,
  seenIds,
  approvals,
  questions,
  secrets,
  showContextStats = false,
  liveTurn,
  canUseTerminal = false,
  lang,
  onOpenCreate,
  onOpenCollab,
  onOpenStageRef,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
  onPreviewImage,
  onReplyApproval,
  onRespondCard,
  onReplyQuestion,
  onRespondSecret,
  settings,
  harnesses,
  models,
  modelNames,
  onLoadModels,
  jumpRequest,
  searchQuery = '',
  queuedItems = [],
  queuedCount = 0,
  queueHeld = false,
  onResumeQueue,
  onSteerQueueItem,
  onEditQueueItem,
  onDeleteQueueItem,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [expandedTurns, setExpandedTurns] = useState<Record<string, boolean>>({});
  const [expandedReplies, setExpandedReplies] = useState<Record<string, boolean>>({});
  const threadRef = useRef<HTMLDivElement>(null);
  const lastFlashedElRef = useRef<HTMLElement | null>(null);
  useSearchHighlight(threadRef, searchQuery, [messages, expandedReplies, searchQuery ? liveTurn?.text : '']);

  useEffect(() => {
    if (!jumpRequest) return;
    const { id } = jumpRequest;
    const target = messages.find((m) => m.id === id);
    if (target?.role === 'agent_reply') {
      setExpandedReplies((prev) => (prev[id] ? prev : { ...prev, [id]: true }));
    }
    let raf2 = 0;
    let timer = 0;
    const raf1 = window.requestAnimationFrame(() => {
      raf2 = window.requestAnimationFrame(() => {
        const sc = scrollRef.current;
        if (!sc) return;
        const sel = CSS.escape(id);
        const el = sc.querySelector<HTMLElement>(`[data-mid="${sel}"], [data-mids~="${sel}"]`);
        if (!el) return;
        if (lastFlashedElRef.current && lastFlashedElRef.current !== el) {
          lastFlashedElRef.current.classList.remove('hit-flash');
        }
        const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
        el.scrollIntoView({ block: 'center', behavior: reduce ? 'auto' : 'smooth' });
        el.classList.remove('hit-flash');
        void el.offsetWidth;
        el.classList.add('hit-flash');
        lastFlashedElRef.current = el;
        timer = window.setTimeout(() => {
          el.classList.remove('hit-flash');
          if (lastFlashedElRef.current === el) lastFlashedElRef.current = null;
        }, 1700);
      });
    });
    return () => {
      window.cancelAnimationFrame(raf1);
      window.cancelAnimationFrame(raf2);
      window.clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jumpRequest?.seq]);
  const [departingInterim, setDepartingInterim] = useState<
    (InterimSnapshot & { sessionId?: string; turn?: number; startedAt?: number }) | null
  >(null);
  const [heldFinalMsgId, setHeldFinalMsgId] = useState<string | null>(null);
  const seamlessFinalIdsRef = useRef<Set<string>>(new Set());
  const settledFinalIdsRef = useRef<Set<string>>(new Set());
  const pendingCarryoverRef = useRef<{
    botId: string;
    sessionId?: string;
    turn?: number;
    prevCount: number;
  } | null>(null);
  const prevLiveRef = useRef<{
    botId: string;
    turnId: string;
    sessionId?: string;
    turn?: number;
    startedAt?: number;
    interimText: string;
    interimKind: '' | 'prose' | 'thought';
    plan?: LiveTurnState['plan'];
    lastTool: string;
    prevCount: number;
    prevLastAssistantId?: string;
  } | null>(null);

  const liveKey = liveTurn ? liveTurn.turnId || `${activeBot?.id || ''}:live` : '';
  const liveExpanded = Boolean(liveKey && expandedTurns[liveKey]);

  useEffect(() => {
    const botId = activeBot?.id || '';
    const prev = prevLiveRef.current;
    if (liveTurn && botId) {
      if (departingInterim) {
        setDepartingInterim(null);
        setHeldFinalMsgId(null);
      }
      const sameLive = Boolean(prev && prev.botId === botId && prev.turnId === liveKey);
      let latestAssistantId: string | undefined;
      for (let i = messages.length - 1; i >= 0; i -= 1) {
        if (messages[i].role === 'assistant') {
          latestAssistantId = messages[i].id;
          break;
        }
      }
      prevLiveRef.current = {
        botId,
        turnId: liveKey,
        sessionId: liveTurn.sessionId,
        turn: liveTurn.turn,
        startedAt: liveTurn.startedAt,
        interimText: liveTurn.interimText,
        interimKind: liveTurn.interimKind,
        plan: liveTurn.plan,
        lastTool: liveTurn.lastTool,
        prevCount: sameLive && prev ? prev.prevCount : messages.length,
        prevLastAssistantId: sameLive && prev ? prev.prevLastAssistantId : latestAssistantId,
      };
      if (expandedTurns[liveKey]) {
        pendingCarryoverRef.current = {
          botId,
          sessionId: liveTurn.sessionId,
          turn: liveTurn.turn,
          prevCount: messages.length,
        };
      } else {
        pendingCarryoverRef.current = null;
      }
    } else if (prev && (!botId || prev.botId !== botId)) {
      prevLiveRef.current = null;
      pendingCarryoverRef.current = null;
      setDepartingInterim(null);
      setHeldFinalMsgId(null);
    } else if (prev && !liveTurn) {
      if (prev.interimText.trim() && !activeBot?.compacting) {
        let matchedFinal: ChatMessage | undefined;
        for (let i = messages.length - 1; i >= 0; i -= 1) {
          const m = messages[i];
          if (m.role === 'system' || m.role === 'context_rotation') break;
          if (m.role === 'assistant') {
            if (m.id === prev.prevLastAssistantId) break;
            const sameTurn =
              typeof prev.turn === 'number' &&
              prev.turn > 0 &&
              m.turn === prev.turn &&
              (!prev.sessionId || m.sessionId === prev.sessionId);
            if (sameTurn || (i >= prev.prevCount && (!prev.sessionId || !m.sessionId || m.sessionId === prev.sessionId))) {
              matchedFinal = m;
            }
            break;
          }
        }
        if (prev.interimKind === 'prose' && matchedFinal) {
          seamlessFinalIdsRef.current.add(matchedFinal.id);
          setHeldFinalMsgId(null);
          setDepartingInterim(null);
        } else {
          if (matchedFinal) {
            settledFinalIdsRef.current.add(matchedFinal.id);
          }
          setHeldFinalMsgId(matchedFinal ? matchedFinal.id : null);
          setDepartingInterim({
            key: `${prev.turnId}:${Date.now()}`,
            kind: prev.interimKind,
            text: prev.interimText,
            plan: prev.plan,
            shimmer: prev.lastTool ? t('callingToolEllipsis', { tool: prev.lastTool }) : t('thinking'),
            sessionId: prev.sessionId,
            turn: prev.turn,
            startedAt: prev.startedAt,
          });
        }
      }
      prevLiveRef.current = null;
    }
  }, [activeBot?.id, activeBot?.compacting, liveTurn, liveKey, expandedTurns, messages]);

  useEffect(() => {
    const carry = pendingCarryoverRef.current;
    if (!carry || carry.botId !== activeBot?.id) return;
    for (let i = messages.length - 1; i >= 0; i -= 1) {
      const m = messages[i];
      if (m.role !== 'agent_reply' || !m.id) continue;
      const matchesTurn =
        Boolean(carry.sessionId && typeof carry.turn === 'number' && carry.turn > 0) &&
        m.sessionId === carry.sessionId &&
        m.turn === carry.turn;
      const isNewlyAppended = !liveTurn && i >= carry.prevCount;
      if (matchesTurn || isNewlyAppended) {
        setExpandedReplies((prev) => (prev[m.id] ? prev : { ...prev, [m.id]: true }));
        pendingCarryoverRef.current = null;
        break;
      }
      if (i < carry.prevCount) break;
    }
  }, [activeBot?.id, messages, liveTurn]);

  const isMessageVisible = (m: ChatMessage): boolean =>
    m.role !== 'context_rotation' || showContextStats || m.rotation?.reason === 'auto_compact';
  const taskById = new Map<string, BotTask>();
  for (const tk of tasks) taskById.set(tk.id, tk);
  const rippleById = new Map<string, Ripple>();
  for (const rp of ripples) rippleById.set(rp.id, rp);
  const stageTaskIds = new Set<string>();
  const stageRippleIds = new Set<string>();
  for (const m of messages) {
    if (m.role !== 'stage' || !m.stage) continue;
    if (m.stage.kind === 'task' && m.stage.taskId) stageTaskIds.add(m.stage.taskId);
    if (m.stage.kind === 'ripple' && m.stage.rippleId) stageRippleIds.add(m.stage.rippleId);
  }
  const trailingLiveTasks = tasks.filter(
    (tk) => !tk.rippleId && isSubBotLive(tk.status) && !stageTaskIds.has(tk.id)
  );
  const hasVisibleMessages = messages.some(isMessageVisible) || trailingLiveTasks.length > 0;
  const effectiveQueuedCount = queuedCount || activeBot?.queued || 0;
  const hasInlineLive = Boolean(liveTurn && !activeBot?.compacting);
  const hasInlineDeparting = Boolean(!hasInlineLive && departingInterim && !activeBot?.compacting);
  const hasInlineFallbackBusy = Boolean(!hasInlineLive && !hasInlineDeparting && !activeBot?.compacting && activeBot?.busy);
  const liveInsertIdx = hasInlineLive
    ? findLiveTurnInsertIndex(
        timelineItems,
        liveTurn!.sessionId,
        liveTurn!.turn,
        0,
        liveTurn!.startedAt ?? 0
      )
    : hasInlineDeparting
      ? findLiveTurnInsertIndex(
          timelineItems,
          departingInterim!.sessionId,
          departingInterim!.turn,
          0,
          departingInterim!.startedAt ?? 0
        )
      : timelineItems.length;

  const liveTurnEl = hasInlineLive ? (
    <LiveTurnCard
      key={liveKey}
      liveTurn={liveTurn!}
      lang={lang}
      expanded={liveExpanded}
      onToggle={() =>
        setExpandedTurns((prev) => ({ ...prev, [liveKey]: !prev[liveKey] }))
      }
    />
  ) : hasInlineDeparting ? (
    <DepartingInterimVapor
      key={departingInterim!.key}
      snapshot={departingInterim!}
      lang={lang}
      onSwap={() => {
        setHeldFinalMsgId(null);
        onLayoutSettled?.();
      }}
      onDone={() => {
        setHeldFinalMsgId(null);
        setDepartingInterim(null);
        onLayoutSettled?.();
      }}
    />
  ) : hasInlineFallbackBusy && activeBot ? (
    <div className="live">
      <BotAvatar id={activeBot.id} bots={bots} />
      <span className="shimmer">{t('processing')}</span>
    </div>
  ) : null;

  let lastTs = 0;

  const reasonLabel = (reason?: string): string => {
    const key = rotationReasonKey(reason);
    if (key) return t(key);
    return reason || t('ctxRotCleanStart');
  };

  return (
    <div ref={scrollRef} id={inDesktopSidebar ? undefined : 'scroll'} className="scroll" onScroll={onScroll}>
      <div ref={threadRef} id={inDesktopSidebar ? undefined : 'thread'} className="thread">
        {!activeBot ? (
          <div className="hello">
            <h2>{t('emptyBotsTitle')}</h2>
            <p>{t('emptyBotsDesc')}</p>
            <div className="sugs">
              <button type="button" className="sug p" onClick={onOpenCreate}>
                <b>{t('createBotBtn')}</b>
                <span>{t('createBotBtnSub')}</span>
              </button>
            </div>
          </div>
        ) : !hasVisibleMessages &&
          !activeBot.busy &&
          !activeBot.compacting &&
          !liveTurn &&
          queuedItems.length === 0 &&
          queuedCount <= 0 &&
          !queueHeld ? (
          messagesLoading ? (
            <div className="hello chat-loading" role="status" aria-live="polite">
              <span className="cset-spin" aria-hidden="true" />
              <span>{t('loading')}</span>
            </div>
          ) : (
            <div className="hello">
              <BotAvatar id={activeBot.id} bots={bots} />
              <div className="hello-title">
                <h2>{activeBot.name}</h2>
                {activeBot.tag ? <span className="bot-tag">{activeBot.tag}</span> : null}
              </div>
              <p>{activeBot.description || activeBot.workspace}</p>
            </div>
          )
        ) : (
          <>
            {timelineItems.map((entry, idx) => {
              const liveBefore = liveTurnEl && idx === liveInsertIdx ? liveTurnEl : null;
              if (
                entry.kind === 'msg' &&
                entry.msg.role === 'context_rotation' &&
                !showContextStats &&
                entry.msg.rotation?.reason !== 'auto_compact'
              ) {
                return liveBefore;
              }
              const stampSource = entry.kind === 'collab' ? entry.createdAt : entry.msg.createdAt;
              const ts = Date.parse(stampSource) || 0;
              let stampEl: React.ReactNode = null;
              if (!lastTs || ts - lastTs > 300000) {
                const lbl = formatStamp(stampSource, lang);
                if (lbl) stampEl = <div className="stamp">{lbl}</div>;
              }
              lastTs = ts;

              if (entry.kind === 'collab') {
                const peerBot = bots.find((b) => b.id === entry.peerId);
                const peerName = peerBot?.name || entry.peerId || 'Bot';
                const fresh = entry.items.some((item) => !seenIds.has(item.id)) ? ' fresh' : '';
                return (
                  <React.Fragment key={entry.id}>
                    {liveBefore}
                    {stampEl}
                    <div
                      className={`msg bot collab-row${fresh}`}
                      data-mids={entry.items.map((item) => item.id).join(' ')}
                    >
                      <button
                        type="button"
                        className="collab-chip"
                        style={
                          entry.peerId
                            ? ({ '--bot-accent': botColor(entry.peerId, bots) } as React.CSSProperties)
                            : undefined
                        }
                        onClick={() => entry.peerId && onOpenCollab?.(entry.peerId)}
                      >
                        <BotAvatar id={entry.peerId} bots={bots} />
                        <span className="collab-chip-txt">
                          {t('collabWith', { peer: peerName })} · {t('collabCount', { count: entry.items.length })}
                        </span>
                        <svg
                          className="collab-chip-chev"
                          viewBox="0 0 24 24"
                          fill="none"
                          stroke="currentColor"
                          strokeWidth="2.2"
                          strokeLinecap="round"
                          strokeLinejoin="round"
                        >
                          <path d="m9 18 6-6-6-6" />
                        </svg>
                      </button>
                    </div>
                  </React.Fragment>
                );
              }

              const m = entry.msg;
              const fresh = seamlessFinalIdsRef.current.has(m.id)
                ? ''
                : settledFinalIdsRef.current.has(m.id) && !seenIds.has(m.id)
                  ? ' settled-enter'
                  : seenIds.has(m.id)
                    ? ''
                    : ' fresh';

              if (m.role === 'context_rotation') {
                const rot = m.rotation;
                const isAutoCompact = rot?.reason === 'auto_compact';
                const fromStr = rot ? formatTokenCount(rot.prevContextTokens) : '';
                const hasAfter = Boolean(rot && rot.actualFirstTurnContextTokens > 0);
                const toStr = rot
                  ? hasAfter
                    ? formatTokenCount(rot.actualFirstTurnContextTokens)
                    : `~${formatTokenCount(rot.estSeedTokens)}`
                  : '';
                let summaryText = m.text || t('ctxRotCleanStart');
                let savedBadge = '';
                if (rot) {
                  if (isAutoCompact) {
                    summaryText = hasAfter
                      ? t('ctxCompactDividerSummary', { from: fromStr, to: toStr })
                      : t('ctxCompactDividerPending', { from: fromStr });
                    if (hasAfter && rot.savedTokens > 0) {
                      savedBadge = `-${formatTokenCount(rot.savedTokens)}`;
                    }
                  } else {
                    summaryText =
                      hasAfter && rot.savedTokens > 0
                        ? t('ctxRotDividerSummarySaved', {
                            from: fromStr,
                            to: toStr,
                            saved: formatTokenCount(rot.savedTokens),
                          })
                        : t('ctxRotDividerSummary', { from: fromStr, to: toStr });
                  }
                }
                const hitProbPct = rot ? clampPercent(rot.hitProb) : null;
                const modelLabel = rot ? [rot.harness, rot.model].filter(Boolean).join(' · ') : '';
                return (
                  <React.Fragment key={m.id}>
                    {liveBefore}
                    {stampEl}
                    <div className={`msg sys ctx-rot-row${fresh}`}>
                      <details className="ctx-rot-divider">
                        <summary className="ctx-rot-summary">
                          <span className="ctx-rot-pill">
                            <span>{summaryText}</span>
                            {savedBadge && (
                              <span className="ctx-rot-saved-inline">{savedBadge}</span>
                            )}
                            <svg
                              className="ctx-rot-chev"
                              viewBox="0 0 24 24"
                              fill="none"
                              stroke="currentColor"
                              strokeWidth="2.2"
                              strokeLinecap="round"
                              strokeLinejoin="round"
                            >
                              <path d="m9 18 6-6-6-6" />
                            </svg>
                          </span>
                        </summary>
                        {rot && (
                          <div className="ctx-rot-body">
                            <dl className="ctx-rot-grid">
                              <div>
                                <dt>{t('ctxRotFieldReason')}</dt>
                                <dd>{reasonLabel(rot.reason)}</dd>
                              </div>
                              {isAutoCompact ? (
                                <>
                                  <div>
                                    <dt>{t('ctxRotFieldContext')}</dt>
                                    <dd>{hasAfter ? `${fromStr} → ${toStr}` : fromStr}</dd>
                                  </div>
                                  {rot.savedTokens > 0 && (
                                    <div>
                                      <dt>{t('ctxRotFieldSaved')}</dt>
                                      <dd>
                                        <span className="mp ctx-rot-saved">
                                          -{formatTokenCount(rot.savedTokens)}
                                        </span>
                                      </dd>
                                    </div>
                                  )}
                                  {modelLabel && (
                                    <div>
                                      <dt>{t('ctxRotFieldModel')}</dt>
                                      <dd>{modelLabel}</dd>
                                    </div>
                                  )}
                                </>
                              ) : (
                                <>
                                  <div>
                                    <dt>{t('ctxRotFieldIdleTtl')}</dt>
                                    <dd>
                                      {formatDurationSec(rot.idleSec)} / {formatDurationSec(rot.effectiveTtlSec)}
                                    </dd>
                                  </div>
                                  {hitProbPct !== null && (
                                    <div>
                                      <dt>{t('ctxRotFieldHitProb')}</dt>
                                      <dd>{hitProbPct}%</dd>
                                    </div>
                                  )}
                                  <div>
                                    <dt>{t('ctxRotFieldSeed')}</dt>
                                    <dd>
                                      {t('ctxRotSeedMeta', {
                                        msgs: rot.seedMessages,
                                        chars: formatTokenCount(rot.seedChars),
                                      })}
                                    </dd>
                                  </div>
                                  <div>
                                    <dt>{t('ctxRotFieldMemory')}</dt>
                                    <dd>
                                      {t('ctxRotMemChars', {
                                        chars: formatTokenCount(rot.memorySnapshotChars),
                                      })}
                                    </dd>
                                  </div>
                                </>
                              )}
                            </dl>
                          </div>
                        )}
                      </details>
                    </div>
                  </React.Fragment>
                );
              }

              const toolCount = countToolCalls(m.tools);
              const durText = formatDurationMs(m.durationMs);
              const baseFoot = [
                formatClockTime(m.createdAt),
                toolCount > 0 ? t('msgToolCalls', { count: toolCount }) : '',
                durText ? t('msgDuration', { dur: durText }) : '',
              ]
                .filter(Boolean)
                .join(' · ');

              const ctxParts: string[] = [];
              if (showContextStats) {
                if ((m.contextTokens || 0) > 0) {
                  ctxParts.push(t('msgCtxTokens', { tokens: formatTokenCount(m.contextTokens) }));
                }
                const hitPct = clampPercent(m.cacheHitRate);
                if (hitPct !== null) {
                  ctxParts.push(hitPct > 0 ? t('msgCacheHitPct', { pct: hitPct }) : t('msgCacheCold'));
                }
              }
              const ctxFoot = ctxParts.join(' · ');
              const costFoot = m.costUsd ? `$${Number(m.costUsd).toFixed(4)}` : '';

              const mediaEl = (
                <MessageAttachments media={m.media} lang={lang} onPreviewImage={onPreviewImage} />
              );

              let body: React.ReactNode;
              if (m.role === 'user') {
                const via =
                  m.from && !['web', 'user', 'cli'].includes(m.from) ? (
                    <div className="label">{t('fromLabel', { from: m.from })}</div>
                  ) : null;
                const userImages = (m.media || []).filter(isImageMedia);
                const userFiles = (m.media || []).filter((x) => !isImageMedia(x));
                const hasText = Boolean(m.text && m.text.trim());
                const showBubble = hasText || userFiles.length > 0;
                body = (
                  <div className={`msg me${fresh}`}>
                    {via}
                    <UserImageThumbs
                      media={m.media}
                      lang={lang}
                      align="end"
                      onPreviewImage={onPreviewImage}
                    />
                    {showBubble && (
                      <div className="bubble">
                        {hasText ? (
                          userImages.length > 0 ? (
                            <UserMessageText
                              text={m.text}
                              media={m.media}
                              lang={lang}
                              onPreviewImage={onPreviewImage}
                            />
                          ) : (
                            <div
                              dangerouslySetInnerHTML={{
                                __html: renderMarkdownHtml(m.text, t('copy'), {
                                  details: t('mdDetails'),
                                  image: t('mdImage'),
                                  run: canUseTerminal ? t('terminalRun') : undefined,
                                }),
                              }}
                            />
                          )
                        ) : null}
                        {userFiles.length > 0 && (
                          <MessageAttachments
                            media={userFiles}
                            hideImages
                            lang={lang}
                            onPreviewImage={onPreviewImage}
                          />
                        )}
                      </div>
                    )}
                    <div className={`msg-steer-status${m.botReadAt ? ' is-read' : ''}`}>
                      {m.botReadAt && (
                        <svg
                          viewBox="0 0 24 24"
                          fill="none"
                          stroke="currentColor"
                          strokeWidth="2"
                          strokeLinecap="round"
                          strokeLinejoin="round"
                          aria-hidden="true"
                        >
                          <path d="M5 13l4.5 4.5L19 8" />
                        </svg>
                      )}
                      <span>
                        {m.botReadAt
                          ? t('queueSteerRead')
                          : m.steered
                            ? t('queueSteerUnread')
                            : t('msgBotUnread')}
                      </span>
                    </div>
                  </div>
                );
              } else if (m.role === 'assistant') {
                if (heldFinalMsgId && m.id === heldFinalMsgId && departingInterim) {
                  return null;
                }
                const rt =
                  m.from && m.from.startsWith('routine:') ? (
                    <div className="label">{t('routineReceiptFrom', { name: m.from.slice(8) })}</div>
                  ) : null;
                const taskStage =
                  m.stage &&
                  m.stage.kind === 'task' &&
                  m.stage.taskId &&
                  !stageTaskIds.has(m.stage.taskId)
                    ? m.stage
                    : null;
                const taskStageStatus = taskStage?.subtitle || 'completed';
                const taskStageStatusKey = `taskStatus_${taskStageStatus}`;
                const taskStageStatusLabel =
                  translate(lang, taskStageStatusKey) === taskStageStatusKey
                    ? taskStageStatus
                    : t(taskStageStatusKey);
                body = (
                  <div className={`msg bot${fresh}`}>
                    {rt}
                    <div className="bubble">
                      {m.text ? (
                        <div
                          dangerouslySetInnerHTML={{
                            __html: renderMarkdownHtml(m.text, t('copy'), {
                              details: t('mdDetails'),
                              image: t('mdImage'),
                              run: canUseTerminal ? t('terminalRun') : undefined,
                            }),
                          }}
                        />
                      ) : null}
                      {mediaEl}
                      {taskStage && (
                        <button
                          type="button"
                          className="msg-task-footer"
                          onClick={() => onOpenStageRef?.(taskStage)}
                        >
                          <span className="msg-task-footer-main">
                            <BotAvatar
                              id={`${activeBot.id}:${taskStage.taskId}`}
                              bots={bots}
                              subBot
                              parentBotId={activeBot.id}
                              className="msg-task-footer-av"
                            />
                            <span className="msg-task-footer-title">
                              {taskStage.title || taskStage.taskId}
                            </span>
                            <span className={`task-pill ${taskStatusTone(taskStageStatus)}`}>
                              {taskStageStatusLabel}
                            </span>
                          </span>
                          <span className="msg-task-footer-open">
                            {t('stageOpenAction')} ›
                          </span>
                        </button>
                      )}
                    </div>
                    {(baseFoot || ctxFoot || costFoot) && (
                      <div className="foot">
                        {baseFoot}
                        {ctxFoot && (
                          <span className="foot-ctx">
                            {baseFoot ? ' · ' : ''}
                            {ctxFoot}
                          </span>
                        )}
                        {costFoot && (
                          <span>
                            {baseFoot || ctxFoot ? ' · ' : ''}
                            {costFoot}
                          </span>
                        )}
                      </div>
                    )}
                  </div>
                );
              } else if (m.role === 'agent_reply') {
                const tools = m.tools?.filter(Boolean) || [];
                const semanticSummary = formatToolSummary(tools, t);
                const summaryDur = (m.durationMs || 0) >= 1000 ? durText : '';
                const summaryMeta = [
                  !semanticSummary && toolCount > 0 ? t('msgToolCalls', { count: toolCount }) : '',
                  summaryDur,
                ]
                  .filter(Boolean)
                  .join(' · ');
                const isReplyOpen = Boolean(expandedReplies[m.id]);
                body = (
                  <div className={`msg bot agent-reply-row${fresh}`}>
                    <details className="agent-reply-card" open={isReplyOpen}>
                      <summary
                        className="agent-reply-summary"
                        onClick={(e) => {
                          e.preventDefault();
                          setExpandedReplies((prev) => ({ ...prev, [m.id]: !prev[m.id] }));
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
                        <span className="agent-reply-label">
                          {semanticSummary || t('agentReplyLabel')}
                        </span>
                        {summaryMeta && (
                          <span className="agent-reply-meta">{`· ${summaryMeta}`}</span>
                        )}
                      </summary>
                      <div className="agent-reply-body">
                        {m.text ? (
                          <div
                            className="agent-reply-content"
                            dangerouslySetInnerHTML={{
                              __html: renderMarkdownHtml(m.text, t('copy'), {
                                details: t('mdDetails'),
                                image: t('mdImage'),
                                run: canUseTerminal ? t('terminalRun') : undefined,
                              }),
                            }}
                          />
                        ) : null}
                        {mediaEl}
                        {tools.length > 0 && (
                          <div className="agent-reply-tools">
                            {tools.map((tool, idx) => (
                              <span key={`${tool}-${idx}`} className="agent-reply-tool">
                                {normalizeToolLabel(tool)}
                              </span>
                            ))}
                          </div>
                        )}
                        {(baseFoot || ctxFoot || costFoot) && (
                          <div className="agent-reply-foot">
                            {baseFoot}
                            {ctxFoot && (
                              <span className="foot-ctx">
                                {baseFoot ? ' · ' : ''}
                                {ctxFoot}
                              </span>
                            )}
                            {costFoot && (
                              <span>
                                {baseFoot || ctxFoot ? ' · ' : ''}
                                {costFoot}
                              </span>
                            )}
                          </div>
                        )}
                      </div>
                    </details>
                  </div>
                );
              } else if (m.role === 'stage' && m.stage) {
                const isSubCard =
                  (m.stage.kind === 'task' && Boolean(m.stage.taskId)) ||
                  (m.stage.kind === 'ripple' && Boolean(m.stage.rippleId));
                body = (
                  <div className={`msg bot stage-jump-row${fresh}`}>
                    {isSubCard ? (
                      <SubBotCard
                        botId={activeBot.id}
                        bots={bots}
                        stageRef={m.stage}
                        task={m.stage.taskId ? taskById.get(m.stage.taskId) : undefined}
                        ripple={m.stage.rippleId ? rippleById.get(m.stage.rippleId) : undefined}
                        tasks={tasks}
                        taskToolMap={taskToolMap}
                        lang={lang}
                        onOpenStageRef={onOpenStageRef}
                        onInspectTask={onInspectTask}
                        onInspectRipple={onInspectRipple}
                        onCloseRipple={onCloseRipple}
                      />
                    ) : (
                      <StageJumpCard
                        stageRef={m.stage}
                        lang={lang}
                        onOpen={(ref) => onOpenStageRef?.(ref)}
                      />
                    )}
                  </div>
                );
              } else if (m.role === 'card' && m.card) {
                body = (
                  <div className={`msg bot ac-card-row${fresh}`}>
                    <ActionCard
                      card={m.card}
                      lang={lang}
                      onRespond={onRespondCard}
                      settings={settings}
                      harnesses={harnesses}
                      models={models}
                      modelNames={modelNames}
                      onLoadModels={onLoadModels}
                    />
                  </div>
                );
              } else if (m.from === 'error') {
                body = (
                  <div className={`msg sys err-row${fresh}`}>
                    <ChatErrorCard text={m.text} lang={lang} />
                  </div>
                );
              } else {
                const cls = m.from === 'command' ? 'cmd' : '';
                body = (
                  <div className={`msg sys ${cls}${fresh}`}>
                    {cls === 'cmd' ? (
                      <div className="bubble">{m.text}</div>
                    ) : (
                      <div className="sys-t">{m.text}</div>
                    )}
                  </div>
                );
              }

              return (
                <React.Fragment key={m.id}>
                  {liveBefore}
                  {stampEl}
                  {React.isValidElement<{ 'data-mid'?: string }>(body)
                    ? React.cloneElement(body, { 'data-mid': m.id })
                    : body}
                </React.Fragment>
              );
            })}
            {liveTurnEl && liveInsertIdx >= timelineItems.length ? liveTurnEl : null}
            {activeBot.compacting && (
              <div className="live">
                <BotAvatar id={activeBot.id} bots={bots} />
                <span className="shimmer">{t('compactingContext')}</span>
              </div>
            )}
            {trailingLiveTasks.map((tk) => (
              <div key={`live-task-${tk.id}`} className="msg bot stage-jump-row">
                <SubBotCard
                  botId={activeBot.id}
                  bots={bots}
                  task={tk}
                  tasks={tasks}
                  taskToolMap={taskToolMap}
                  lang={lang}
                  onInspectTask={onInspectTask}
                  onInspectRipple={onInspectRipple}
                />
              </div>
            ))}
            {approvals.map((apr) => (
              <ApprovalCard key={apr.id} approval={apr} lang={lang} onReply={onReplyApproval} />
            ))}
            {questions.map((q) => (
              <QuestionCard key={q.id} question={q} lang={lang} onReply={onReplyQuestion} />
            ))}
            {secrets.map((sec) => (
              <SecretRequestCard
                key={sec.id}
                request={sec}
                bots={bots}
                lang={lang}
                showTaskOrigin
                onInspectTask={onInspectTask}
                onRespond={onRespondSecret}
              />
            ))}
            <QueuedTray
              items={queuedItems}
              queuedCount={effectiveQueuedCount}
              queueHeld={queueHeld}
              running={Boolean(activeBot.busy || activeBot.compacting)}
              supportsSteer={Boolean(activeBot.supportsSteer)}
              lang={lang}
              inDesktopSidebar={inDesktopSidebar}
              onResume={onResumeQueue}
              onSteerItem={onSteerQueueItem}
              onEditItem={onEditQueueItem}
              onDeleteItem={onDeleteQueueItem}
            />
            {showSyncIndicator && (
              <div className="chat-sync-row" role="status" aria-live="polite">
                <span className="cset-spin" aria-hidden="true" />
                <span>{t('loading')}</span>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
};

export const ChatMessageList = React.memo(ChatMessageListInner);
