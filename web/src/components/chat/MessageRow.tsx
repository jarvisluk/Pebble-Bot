import React, { Suspense, lazy, useMemo, useState, useSyncExternalStore } from 'react'; import type { BotStatus, BotTask, ChatMessage, DesktopTarget, HarnessInfo, MessageMedia, NodeInfo, ResolvedLang, ResolvedUIMode, Ripple, SettingsData, StageRef, TakeoverRequest } from '../../types'; import { bubbleExpandKey, getSelectionTextInContainer, shouldCollapseMessage, shouldToggleBubbleOnBodyClick } from '../../lib/chatBubbleCollapse';
import { isForwardableChatMessage, resolveUserSendStatusView } from '../../lib/chatOutbox';
import { buildForwardPreviewSnippet, resolveForwardedMessageParts, resolveMergedItemSpeaker } from '../../lib/forwardMessage';
import { resolveCollabParticipants, summarizeCollabGroup, type CollabGroupStatus, type DurableUserMessageStatus } from '../../lib/chatTimeline';
import { formatLocalizedNotice, localizeRoutineAutoHealedText as localizeRoutineReceiptText } from '../../lib/localizedNotice';
import { formatModelFallbackNotice } from '../../lib/modelFallback';
import { clampPercent, coldReasonKey, formatDurationSec, formatRotationDisplay, formatTokenCount, rotationReasonKey } from '../../lib/contextStats'; import { ensureI18nNamespaces, translate } from '../../lib/i18n'; import { renderMarkdownHtml } from '../../lib/markdown'; import { getSyntaxHighlighterVersion, subscribeSyntaxHighlighter } from '../../lib/syntaxHighlightLoader'; import { botThemeVars, countToolCalls, formatClockTime, formatDurationMs, formatStamp, formatTokenSpeed } from '../../lib/theme'; import { formatToolChipLabel, formatToolSummary, normalizeToolLabel } from '../../lib/toolSummary'; import { isCrossBotTask, resolveSubtaskMessageOrigin } from '../../lib/tasks'; import { BotAvatar } from '../BotAvatar'; import { isImageMedia, MessageAttachments, UserImageThumbs, UserMessageText } from './MessageAttachments'; import { MessageReplyReference } from './MessageReplyUi'; const ActionCard = lazy(() => Promise.all([import('../ActionCard'), ensureI18nNamespaces(['bot', 'desktop', 'routines', 'tasks'])]).then(([m]) => ({ default: m.ActionCard }))); const ChatErrorCard = lazy(() => Promise.all([import('./ChatErrorCard'), ensureI18nNamespaces(['routines', 'tasks'])]).then(([m]) => ({ default: m.ChatErrorCard }))); const CollabInlineBody = lazy(() => import('./CollabInlineBody').then((m) => ({ default: m.CollabInlineBody }))); const NextStepCard = lazy(() => import('./NextStepCard').then((m) => ({ default: m.NextStepCard }))); const StageJumpCard = lazy(() => Promise.all([import('../stage/StageJumpCard'), ensureI18nNamespaces(['stage'])]).then(([m]) => ({ default: m.StageJumpCard }))); const SubBotCard = lazy(() => Promise.all([import('./SubBotCard'), ensureI18nNamespaces(['tasks'])]).then(([m]) => ({ default: m.SubBotCard }))); const EMPTY_BOTS: BotStatus[] = [];
const EMPTY_MEDIA: MessageMedia[] = [];
const EMPTY_TOOLS: string[] = [];
function hasNonWhitespace(s?: string): boolean {
  if (!s) return false;
  for (let i = 0; i < s.length; i += 1) {
    const c = s.charCodeAt(i);
    if (c > 32 && c < 160) return true;
    if (c >= 160) return /\S/.test(s);
  }
  return false;
}
const EMPTY_TASKS: BotTask[] = []; const EMPTY_TASK_TOOL_MAP: Record<string, string> = {}; const NOOP_HL_SUBSCRIBE = () => () => {}; const ZERO_HL_VERSION = () => 0;
interface CollabRowProps {
  id: string;
  activeBotId: string;
  activeBotName: string;
  peerId: string;
  peerName: string;
  bots: BotStatus[];
  items: ChatMessage[];
  midsAttr: string;
  status: CollabGroupStatus;
  expanded: boolean;
  createdAt: string;
  showStamp: boolean;
  freshClass: string;
  canUseTerminal: boolean;
  lang: ResolvedLang;
  onToggle: (id: string) => void;
  onPreviewImage: (media: MessageMedia) => void;
  onPreviewTextAttachment?: (media: MessageMedia) => void;
  onOpenStageRef?: (ref: StageRef) => void;
}
const CollabRowInner: React.FC<CollabRowProps> = ({
  id,
  activeBotId,
  activeBotName,
  peerId,
  peerName,
  bots,
  items,
  midsAttr,
  status,
  expanded,
  createdAt,
  showStamp,
  freshClass,
  canUseTerminal,
  lang,
  onToggle,
  onPreviewImage,
  onPreviewTextAttachment,
  onOpenStageRef,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const stampLabel = useMemo(() => (showStamp ? formatStamp(createdAt, lang) : ''), [showStamp, createdAt, lang]);
  const participants = useMemo(
    () => resolveCollabParticipants(activeBotId, activeBotName, peerId, peerName, items),
    [activeBotId, activeBotName, peerId, peerName, items],
  );
  const summary = useMemo(
    () => summarizeCollabGroup(items) || translate(lang, 'collabFallbackSummary'),
    [items, lang],
  );
  const countLabel = items.length >= 2 ? t('collabCountParens', { count: items.length }) : '';
  const expandedCountLabel = t('collabCount', { count: items.length });
  const statusLabel = t(
    status === 'running' ? 'collabStatusRunning' : status === 'failed' ? 'collabStatusFailed' : 'collabStatusCompleted',
  );
  const toggleHint = t(expanded ? 'collabCollapseHint' : 'collabExpandHint');
  const peersLabel = `${participants.firstSenderName} ↔ ${participants.firstTargetName}`;
  const ariaLabel = expanded
    ? `${peersLabel} · ${expandedCountLabel} · ${statusLabel} · ${toggleHint}`
    : `${peersLabel} · ${summary}${countLabel ? ` ${countLabel}` : ''} · ${statusLabel} · ${toggleHint}`;
  return (
    <>
      {stampLabel ? <div className="stamp">{stampLabel}</div> : null}
      <div
        className={`msg bot collab-row${freshClass}${expanded ? ' is-expanded' : ''}`}
        data-mids={midsAttr}
        data-collab-status={status}
      >
        <div className="collab-card">
          <button
            type="button"
            className="collab-bar"
            aria-expanded={expanded}
            aria-label={ariaLabel}
            title={toggleHint}
            onClick={() => onToggle(id)}
          >
            {expanded ? (
              <>
                <span className="collab-bar-main">
                  <svg className="collab-bar-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="m16 3 4 4-4 4" />
                    <path d="M20 7H4" />
                    <path d="m8 21-4-4 4-4" />
                    <path d="M4 17h16" />
                  </svg>
                  <span className="collab-bar-peers">{peersLabel}</span>
                  <span className="collab-bar-sep" aria-hidden="true">·</span>
                  <span className="collab-bar-count">{expandedCountLabel}</span>
                </span>
                <span className="collab-bar-tail">
                  <span className={`collab-bar-status is-${status}`}>
                    <span className="collab-bar-dot" aria-hidden="true" />
                    <span>{statusLabel}</span>
                  </span>
                  <svg className="collab-bar-chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="m9 18 6-6-6-6" />
                  </svg>
                </span>
              </>
            ) : (
              <>
                <svg className="collab-bar-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="m16 3 4 4-4 4" />
                  <path d="M20 7H4" />
                  <path d="m8 21-4-4 4-4" />
                  <path d="M4 17h16" />
                </svg>
                <span className="collab-bar-peers">{peersLabel}</span>
                <span className="collab-bar-sep" aria-hidden="true">·</span>
                <span className="collab-bar-summary">{summary}</span>
                {countLabel ? <span className="collab-bar-count">{countLabel}</span> : null}
                <span className="collab-bar-sep" aria-hidden="true">·</span>
                <span className={`collab-bar-status is-${status}`}>
                  {status === 'running' ? <span className="collab-bar-dot" aria-hidden="true" /> : null}
                  <span>{statusLabel}</span>
                </span>
                <svg className="collab-bar-chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="m9 18 6-6-6-6" />
                </svg>
              </>
            )}
          </button>
          {expanded ? (
            <Suspense fallback={null}>
              <CollabInlineBody
                activeBotId={activeBotId}
                activeBotName={activeBotName}
                peerId={peerId}
                peerName={peerName}
                bots={bots}
                items={items}
                canUseTerminal={canUseTerminal}
                lang={lang}
                onPreviewImage={onPreviewImage}
                onPreviewTextAttachment={onPreviewTextAttachment}
                onOpenStageRef={onOpenStageRef}
              />
            </Suspense>
          ) : null}
        </div>
      </div>
    </>
  );
};
export const CollabRow = React.memo(CollabRowInner);
interface MessageRowProps {
  msg: ChatMessage;
  showStamp: boolean;
  freshClass: string;
  activeBotId: string;
  activeBotName?: string;
  activeBotColor?: string;
  showContextStats: boolean;
  resolvedUiMode?: ResolvedUIMode;
  canUseTerminal: boolean;
  lang: ResolvedLang;
  isReplyOpen: boolean;
  isBubbleExpanded?: boolean;
  onToggleBubbleExpand?: (id: string) => void;
  userStatus?: DurableUserMessageStatus;
  showUserStatus?: boolean;
  onToggleReply: (id: string) => void;
  onPreviewImage: (media: MessageMedia) => void;
  onPreviewTextAttachment?: (media: MessageMedia) => void;
  onReplyMessage?: (msg: ChatMessage, quote?: string) => void;
  onForwardMessage?: (msg: ChatMessage) => void;
  onStartMultiSelect?: (msg: ChatMessage) => void;
  onOpenMergedForward?: (msg: ChatMessage) => void;
  multiSelectMode?: boolean;
  isSelected?: boolean;
  onToggleSelect?: (msg: ChatMessage, shiftKey: boolean) => void;
  onRetryFailedMessage?: (msg: ChatMessage) => void;
  onJumpToMessage?: (messageId: string) => void;
  onOpenStageRef?: (ref: StageRef) => void;
  onOpenDesktopTarget?: (target: string, botId?: string) => void;
  bots?: BotStatus[];
  stageTask?: BotTask;
  stageRipple?: Ripple;
  tasks?: BotTask[];
  takeovers?: TakeoverRequest[];
  desktopTargets?: DesktopTarget[];
  nodes?: NodeInfo[];
  selfDeviceName?: string;
  taskToolMap?: Record<string, string>;
  stageLiveTool?: string;
  onInspectTask?: (taskId: string) => void;
  onInspectRipple?: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
  onRespondCard?: (
    cardId: string,
    actionId: string,
    selectedOption?: string,
    values?: Record<string, unknown>,
    itemId?: string
  ) => Promise<void>;
  isLatestActiveAssistant?: boolean;
  onSelectNextStep?: (messageId: string, optionId: string) => Promise<boolean>;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  forwardedBotName?: string;
  pinnedPaths?: ReadonlySet<string>;
  onTogglePinAttachment?: (file: MessageMedia, isPinned: boolean) => void;
}
const MessageRowInner: React.FC<MessageRowProps> = ({ msg: m, showStamp, freshClass, activeBotId, activeBotName, showContextStats, resolvedUiMode, canUseTerminal, lang, isReplyOpen, isBubbleExpanded, onToggleBubbleExpand, userStatus, showUserStatus = true, onToggleReply, onPreviewImage, onPreviewTextAttachment, onReplyMessage, onForwardMessage, onStartMultiSelect, onOpenMergedForward, multiSelectMode = false, isSelected = false, onToggleSelect, onRetryFailedMessage, onJumpToMessage, onOpenStageRef, onOpenDesktopTarget, bots, stageTask, stageRipple, tasks, takeovers, desktopTargets, nodes, selfDeviceName, taskToolMap, stageLiveTool, onInspectTask, onInspectRipple, onCloseRipple, onRespondCard, isLatestActiveAssistant, onSelectNextStep, settings, harnesses, models, modelNames, onLoadModels, forwardedBotName, pinnedPaths, onTogglePinAttachment }) => {
  const showUsageMetrics = !resolvedUiMode || Boolean(resolvedUiMode.chatFlags?.usageMetrics ?? resolvedUiMode.categories.usageCost);
  const showContextCache = !resolvedUiMode || Boolean(resolvedUiMode.chatFlags?.contextCache ?? resolvedUiMode.categories.usageCost);
  const [expandedToolIdx, setExpandedToolIdx] = useState<number | null>(null);
  const [localBubbleExpanded, setLocalBubbleExpanded] = useState(false);
  const effectiveBubbleExpanded = onToggleBubbleExpand ? Boolean(isBubbleExpanded) : localBubbleExpanded;
  const handleToggleBubble = () => {
    if (onToggleBubbleExpand) onToggleBubbleExpand(bubbleExpandKey(m));
    else setLocalBubbleExpanded((prev) => !prev);
  };
  const handleBubbleBodyClick = (e: React.MouseEvent<HTMLDivElement>) => {
    const selectionText = typeof window !== 'undefined' ? getSelectionTextInContainer(window.getSelection(), e.currentTarget) : '';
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
  };
  const showTools = !resolvedUiMode || Boolean(resolvedUiMode.chatFlags?.tools ?? true);
  const showThinking = !resolvedUiMode || Boolean(resolvedUiMode.chatFlags?.thinking ?? true);
  const showSubagents = !resolvedUiMode || Boolean(resolvedUiMode.chatFlags?.subagents ?? true);
  const showDevChips = !resolvedUiMode || Boolean(resolvedUiMode.chatFlags?.devChips ?? false);
  const isLegacyTextOnlyAgentReply = m.role === 'agent_reply' && (!m.tools || !m.tools.some(Boolean)) && hasNonWhitespace(m.text);
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const displayText = useMemo(() => (m.role === 'assistant' && m.from && m.from.startsWith('routine:') && m.text ? localizeRoutineReceiptText(m.text, (k, vars) => translate(lang, k, vars)) : m.text), [m.role, m.from, m.text, lang]); const stampLabel = useMemo(() => (showStamp ? formatStamp(m.createdAt, lang) : ''), [showStamp, m.createdAt, lang]); const fwdParts = useMemo(() => (m.role === 'user' && (m.forwardedFrom?.hasPayload || m.forwardedFrom?.merged || (m.forwardedFrom?.items && m.forwardedFrom.items.length > 0)) ? resolveForwardedMessageParts(m) : null), [m]); const isSelectable = isForwardableChatMessage(m); const wrapSelectable = (rowEl: React.ReactNode) => { if (!multiSelectMode || !isSelectable) return rowEl; return (<div className={`msg-select-shell${isSelected ? ' is-selected' : ''}`} data-testid={`chat.select.row.${m.id}`} data-selected={isSelected ? 'true' : 'false'} data-msg-role={m.role} onClick={(e) => { e.preventDefault(); e.stopPropagation(); onToggleSelect?.(m, e.shiftKey); }}><button type="button" role="checkbox" aria-checked={isSelected} aria-label={t('msgMultiSelectToggle')} className={`msg-select-check${isSelected ? ' is-checked' : ''}`} data-testid={`chat.select.check.${m.id}`} onClick={(e) => { e.preventDefault(); e.stopPropagation(); onToggleSelect?.(m, e.shiftKey); }}>{isSelected ? (<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M5 13l4 4L19 7" /></svg>) : null}</button><div className="msg-select-content">{rowEl}</div></div>); }; const hasUserImages = useMemo(() => (m.role === 'user' ? (m.media || []).some(isImageMedia) : false), [m.role, m.media]); const hasCommentImages = useMemo(() => (fwdParts ? fwdParts.commentMedia.some(isImageMedia) : false), [fwdParts]); const needsMarkdown = (m.role === 'assistant' && Boolean(displayText)) || (m.role === 'agent_reply' && (isReplyOpen || (!showTools && isLegacyTextOnlyAgentReply)) && Boolean(m.text)) || (!fwdParts && (m.role === 'user' && hasNonWhitespace(m.text) && !hasUserImages)); const needsFwdMarkdown = Boolean(fwdParts && !fwdParts.isMerged && hasNonWhitespace(fwdParts.forwardedText)); const needsCommentMarkdown = Boolean(fwdParts && hasNonWhitespace(fwdParts.commentText) && !hasCommentImages); const hasFencedCode = (needsMarkdown && Boolean(displayText && (displayText.includes('```') || displayText.includes('~~~')))) || (needsFwdMarkdown && Boolean(fwdParts?.forwardedText && (fwdParts.forwardedText.includes('```') || fwdParts.forwardedText.includes('~~~')))) || (needsCommentMarkdown && Boolean(fwdParts?.commentText && (fwdParts.commentText.includes('```') || fwdParts.commentText.includes('~~~')))); const hlVer = useSyncExternalStore(hasFencedCode ? subscribeSyntaxHighlighter : NOOP_HL_SUBSCRIBE, hasFencedCode ? getSyntaxHighlighterVersion : ZERO_HL_VERSION, hasFencedCode ? getSyntaxHighlighterVersion : ZERO_HL_VERSION); const renderedHtml = useMemo(() => { if (!needsMarkdown) return ''; return renderMarkdownHtml(m.role === 'assistant' ? displayText : m.text, translate(lang, 'copy'), { details: translate(lang, 'mdDetails'), image: translate(lang, 'mdImage'), run: canUseTerminal ? translate(lang, 'terminalRun') : undefined }); }, [needsMarkdown, m.role, displayText, m.text, lang, canUseTerminal, hlVer]); const fwdRenderedHtml = useMemo(() => { if (!needsFwdMarkdown || !fwdParts) return ''; return renderMarkdownHtml(fwdParts.forwardedText, translate(lang, 'copy'), { details: translate(lang, 'mdDetails'), image: translate(lang, 'mdImage'), run: canUseTerminal ? translate(lang, 'terminalRun') : undefined }); }, [needsFwdMarkdown, fwdParts, lang, canUseTerminal, hlVer]); const commentRenderedHtml = useMemo(() => { if (!needsCommentMarkdown || !fwdParts) return ''; return renderMarkdownHtml(fwdParts.commentText, translate(lang, 'copy'), { details: translate(lang, 'mdDetails'), image: translate(lang, 'mdImage'), run: canUseTerminal ? translate(lang, 'terminalRun') : undefined }); }, [needsCommentMarkdown, fwdParts, lang, canUseTerminal, hlVer]);
  const metaFoot = useMemo(() => {
    if (m.role !== 'assistant' && m.role !== 'agent_reply') { return { toolCount: 0, durText: '', baseFoot: '', ctxFoot: '', costFoot: '' }; } const toolCount = countToolCalls(m.tools); const durText = formatDurationMs(m.durationMs); const tpsText = formatTokenSpeed(m.outputTokens, m.durationMs, m.generationDurationMs); const clockTime = formatClockTime(m.createdAt); const baseFoot = showUsageMetrics ? [clockTime, toolCount > 0 ? translate(lang, 'msgToolCalls', { count: toolCount }) : '', durText ? translate(lang, 'msgDuration', { dur: durText }) : '', tpsText ? translate(lang, 'msgTps', { tps: tpsText }) : ''] .filter(Boolean) .join(' · ') : clockTime; const ctxParts: string[] = []; if (showContextStats && showContextCache) { if ((m.contextTokens || 0) > 0) { ctxParts.push(translate(lang, 'msgCtxTokens', { tokens: formatTokenCount(m.contextTokens) })); } const hitPct = clampPercent(m.cacheHitRate); if (hitPct !== null) { if (hitPct > 0) { ctxParts.push(translate(lang, 'msgCacheHitPct', { pct: hitPct })); } else { const coldKey = showDevChips ? coldReasonKey(m.coldReason) : null; ctxParts.push(coldKey ? `${translate(lang, 'msgCacheCold')} · ${translate(lang, coldKey)}` : translate(lang, 'msgCacheCold')); } } } const ctxFoot = ctxParts.join(' · '); const costFoot = showUsageMetrics && m.costUsd ? `$${Number(m.costUsd).toFixed(4)}` : '';
    return { toolCount, durText, baseFoot, ctxFoot, costFoot };
  }, [m.role, m.createdAt, m.tools, m.durationMs, m.generationDurationMs, m.outputTokens, m.contextTokens, m.cacheHitRate, m.coldReason, m.costUsd, showContextStats, showUsageMetrics, showContextCache, showDevChips, lang]);
  const stampEl = stampLabel ? <div className="stamp">{stampLabel}</div> : null;
  if (m.role === 'context_rotation') {
    const rot = m.rotation;
    const disp = rot ? formatRotationDisplay(rot) : null;
    const isAutoCompact = Boolean(disp?.isAutoCompact);
    const isManualRotate = Boolean(disp?.isManual);
    const isCompactHandoff = Boolean(disp?.isCompactHandoff);
    const isHarnessSwitch = rot?.reason === 'harness_switched';
    const isModelSwitch = rot?.reason === 'model_switched';
    const hasAfter = Boolean(disp?.hasAfter);
    const showDividerMetrics = showContextCache || showContextStats;
    const showDebugTelemetry = showDevChips || showContextStats;
    const reasonKey = rotationReasonKey(rot?.reason); const reasonText = reasonKey ? t(reasonKey) : (rot?.reason ? rot.reason.replace(/_/g, ' ') : t('ctxRotCleanStart'));
    let summaryText = m.text || t('ctxRotCleanStart');
    let savedBadge = '';
    if (rot && disp) {
      if (isHarnessSwitch) {
        const engineLabel = (rot.harness || '').trim();
        const base = engineLabel ? `${reasonText} · ${engineLabel}` : reasonText;
        summaryText = showDividerMetrics && disp.transition ? `${base} · ${disp.transition}` : base;
      } else if (isModelSwitch) {
        const modelTag = (rot.model || '').trim();
        const base = modelTag ? `${reasonText} · ${modelTag}` : reasonText;
        summaryText = showDividerMetrics && disp.transition ? `${base} · ${disp.transition}` : base;
      } else if (isAutoCompact) {
        summaryText = showDividerMetrics
          ? (hasAfter ? t('ctxCompactDividerSummary', { from: disp.fromStr, to: disp.toStr }) : t('ctxCompactDividerPending', { from: disp.fromStr }))
          : reasonText;
        if (showDividerMetrics && hasAfter && disp.savedTokens > 0) { savedBadge = `-${formatTokenCount(disp.savedTokens)}`; }
      } else if (isManualRotate) {
        summaryText = showDividerMetrics && rot.prevContextTokens > 0
          ? t('ctxRotManualDividerSummary', { from: disp.fromStr, to: disp.toStr })
          : t('ctxRotManualDividerEmpty');
        if (showDividerMetrics && disp.savedTokens > 0) { savedBadge = `-${formatTokenCount(disp.savedTokens)}`; }
      } else if (isCompactHandoff) {
        summaryText = showDividerMetrics && disp.transition ? `${reasonText} · ${disp.transition}` : reasonText;
        if (showDividerMetrics && hasAfter && disp.savedTokens > 0) { savedBadge = `-${formatTokenCount(disp.savedTokens)}`; }
      } else if (showDividerMetrics && rot.prevContextTokens > 0) {
        summaryText = hasAfter && disp.savedTokens > 0
          ? t('ctxRotDividerSummarySaved', { from: disp.fromStr, to: disp.toStr, saved: formatTokenCount(disp.savedTokens) })
          : t('ctxRotDividerSummary', { from: disp.fromStr, to: disp.toStr });
      } else {
        summaryText = reasonText;
      }
    }
    const hitProbPct = rot ? clampPercent(rot.hitProb) : null;
    const showIdleTtl = Boolean(showDebugTelemetry && rot && (rot.idleSec > 0 || rot.effectiveTtlSec > 0));
    const showHitProb = Boolean(showDebugTelemetry && rot && !isAutoCompact && !isManualRotate && hitProbPct !== null && (rot.hitProb > 0 || showIdleTtl));
    const showSeed = Boolean(showDebugTelemetry && rot && !isAutoCompact && !isManualRotate && (rot.seedMessages > 0 || rot.seedChars > 0));
    const showMemory = Boolean(showDebugTelemetry && rot && !isAutoCompact && !isManualRotate && rot.memorySnapshotChars > 0);
    const modelLabel = rot ? [rot.harness, rot.provider, rot.model].filter(Boolean).join(' / ') : '';
    return (
      <>
        {stampEl}
        <div className={`msg sys ctx-rot-row${freshClass}`}>
          <details className="ctx-rot-divider">
            <summary className="ctx-rot-summary"><span className="ctx-rot-pill"><span>{summaryText}</span>{savedBadge && <span className="ctx-rot-saved-inline">{savedBadge}</span>}<svg className="ctx-rot-chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round"><path d="m9 18 6-6-6-6" /></svg></span></summary>
            {rot && disp && (<div className="ctx-rot-body"><dl className="ctx-rot-grid"><div><dt>{t('ctxRotFieldReason')}</dt><dd>{reasonText}</dd></div>{disp.transition && (<div><dt>{t('ctxRotFieldContext')}</dt><dd>{disp.transition}</dd></div>)}{hasAfter && disp.savedTokens > 0 && (<div><dt>{t('ctxRotFieldSaved')}</dt><dd><span className="mp ctx-rot-saved"> -{formatTokenCount(disp.savedTokens)}</span></dd></div>)}{!isAutoCompact && showIdleTtl && (<div><dt>{t('ctxRotFieldIdleTtl')}</dt><dd>{formatDurationSec(rot.idleSec)} / {formatDurationSec(rot.effectiveTtlSec)}</dd></div>)}{showHitProb && (<div><dt>{t('ctxRotFieldHitProb')}</dt><dd>{hitProbPct}%</dd></div>)}{showSeed && (<div><dt>{t('ctxRotFieldSeed')}</dt><dd>{t('ctxRotSeedMeta', { msgs: rot.seedMessages, chars: formatTokenCount(rot.seedChars) })}</dd></div>)}{showMemory && (<div><dt>{t('ctxRotFieldMemory')}</dt><dd>{t('ctxRotMemChars', { chars: formatTokenCount(rot.memorySnapshotChars) })}</dd></div>)}{modelLabel && (<div><dt>{t('ctxRotFieldModel')}</dt><dd>{modelLabel}</dd></div>)}</dl></div>)}
          </details>
        </div>
      </>
    );
  }
  const { toolCount, durText, baseFoot, ctxFoot, costFoot } = metaFoot;
  if (m.role === 'user') {
    const via = m.from && !['web', 'user', 'cli'].includes(m.from) ? (<div className="label">{t('fromLabel', { from: m.from })}</div>) : null;
    let userFiles: MessageMedia[] = EMPTY_MEDIA;
    let fwdImages: MessageMedia[] = EMPTY_MEDIA;
    let fwdFiles: MessageMedia[] = EMPTY_MEDIA;
    let commentImages: MessageMedia[] = EMPTY_MEDIA;
    let commentFiles: MessageMedia[] = EMPTY_MEDIA;
    if (fwdParts) {
      for (let i = 0; i < fwdParts.forwardedMedia.length; i += 1) {
        const item = fwdParts.forwardedMedia[i];
        if (isImageMedia(item)) {
          if (fwdImages === EMPTY_MEDIA) fwdImages = [];
          fwdImages.push(item);
        } else {
          if (fwdFiles === EMPTY_MEDIA) fwdFiles = [];
          fwdFiles.push(item);
        }
      }
      for (let i = 0; i < fwdParts.commentMedia.length; i += 1) {
        const item = fwdParts.commentMedia[i];
        if (isImageMedia(item)) {
          if (commentImages === EMPTY_MEDIA) commentImages = [];
          commentImages.push(item);
        } else {
          if (commentFiles === EMPTY_MEDIA) commentFiles = [];
          commentFiles.push(item);
        }
      }
    } else if (m.media && m.media.length > 0) {
      for (let i = 0; i < m.media.length; i += 1) {
        const item = m.media[i];
        if (!isImageMedia(item)) {
          if (userFiles === EMPTY_MEDIA) userFiles = [];
          userFiles.push(item);
        }
      }
    }
    const isMergedFwd = Boolean(fwdParts && fwdParts.isMerged);
    const hasFwdText = Boolean(fwdParts && !isMergedFwd && hasNonWhitespace(fwdParts.forwardedText));
    const hasCommentText = Boolean(fwdParts && hasNonWhitespace(fwdParts.commentText));
    const hasStructuredComment = Boolean(fwdParts && (hasCommentText || fwdParts.commentMedia.length > 0));
    const hasText = fwdParts ? hasFwdText || hasCommentText : hasNonWhitespace(m.text);
    const collapsible = hasText && shouldCollapseMessage(m.role, m.text);
    const structuredFoldText = fwdParts ? (hasStructuredComment ? fwdParts.commentText : fwdParts.forwardedText) : '';
    const structuredCollapsible = Boolean(fwdParts && hasNonWhitespace(structuredFoldText) && shouldCollapseMessage(m.role, structuredFoldText));
    const collapsed = (fwdParts ? structuredCollapsible : collapsible) && !effectiveBubbleExpanded;
    const showBubble = isMergedFwd
      ? true
      : fwdParts
        ? hasStructuredComment || hasFwdText || fwdFiles.length > 0 || Boolean(m.replyTo)
        : hasText || userFiles.length > 0 || Boolean(m.replyTo);
    const topThumbsMedia = isMergedFwd ? commentImages : (fwdParts ? (hasStructuredComment ? commentImages : fwdImages) : m.media);
    const sendView = resolveUserSendStatusView(m);
    const isSending = sendView.kind === 'sending';
    const isFailed = sendView.kind === 'failed';
    const isQueued = sendView.kind === 'queued';
    const canForward = Boolean(onForwardMessage && isForwardableChatMessage(m));
    const canSelect = Boolean(onStartMultiSelect && isSelectable);
    const fwdBotName = m.forwardedFrom
      ? (forwardedBotName ?? (bots?.find((b) => b.id === m.forwardedFrom?.botId)?.name || m.forwardedFrom.botName || m.forwardedFrom.botId))
      : '';
    const fwdTag = fwdBotName ? (
      <div className={`msg-fwd-tag${showBubble ? ' is-me' : ' is-standalone'}`} data-testid="chat.message.forwardedTag">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <polyline points="15 17 20 12 15 7" />
          <path d="M4 18v-2a4 4 0 0 1 4-4h12" />
        </svg>
        <span>{t('msgForwardedFrom', { bot: fwdBotName })}</span>
      </div>
    ) : null;
    const retryIconBtn = sendView.showRetryButton ? (
      <button
        type="button"
        className="msg-failed-retry-btn"
        aria-label={t('msgRetrySend')}
        title={m.sendError || t('msgRetrySend')}
        onClick={() => onRetryFailedMessage?.(m)}
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <circle cx="12" cy="12" r="9.5" />
          <path d="M12 7.5v5.5" />
          <circle cx="12" cy="16.2" r="0.9" fill="currentColor" stroke="none" />
        </svg>
      </button>
    ) : null;
    const mergedPreviewLines = isMergedFwd && fwdParts
      ? fwdParts.mergedItems.slice(0, 3).map(({ item, media: itemMedia }) => {
          const speaker = resolveMergedItemSpeaker(item, fwdBotName || 'Bot', t('msgSenderYou'));
          const snippet = buildForwardPreviewSnippet(item.text || '', 80) || (itemMedia.length > 0 || (item.mediaIds && item.mediaIds.length > 0) ? t('msgForwardAttachmentOnly') : '');
          return `${speaker}: ${snippet}`;
        })
      : [];
    const mergedAttachmentCount = isMergedFwd && fwdParts ? fwdParts.forwardedMedia.length : 0;
    const userRow = (
      <div className={`msg me${freshClass}${isSending ? ' is-sending' : ''}${isFailed ? ' is-failed' : ''}`} data-mid={m.id} data-msg-role={m.role} data-send-status={m.sendStatus || undefined}>
          {via}
          {!showBubble && fwdTag}
          {!showBubble && isFailed ? (
            <div className="msg-bubble-row is-me">
              {retryIconBtn}
              <UserImageThumbs media={topThumbsMedia} lang={lang} align="end" onPreviewImage={onPreviewImage} />
            </div>
          ) : (
            <UserImageThumbs media={topThumbsMedia} lang={lang} align="end" onPreviewImage={onPreviewImage} />
          )}
          {showBubble && (
            <div className="msg-bubble-row is-me">
              {retryIconBtn}
              {!multiSelectMode && sendView.showHoverReply && (onReplyMessage || canForward || canSelect) && (
                <div className="msg-hover-acts">
                  {canSelect && (
                    <button type="button" className="msg-hover-reply" aria-label={t('msgMultiSelect')} title={t('msgMultiSelect')} onClick={() => onStartMultiSelect?.(m)}>
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9" /><path d="m9 12 2 2 4-4" /></svg>
                    </button>
                  )}
                  {canForward && (
                    <button type="button" className="msg-hover-reply" aria-label={t('msgForward')} title={t('msgForward')} onClick={() => onForwardMessage?.(m)}>
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="15 17 20 12 15 7" /><path d="M4 18v-2a4 4 0 0 1 4-4h12" /></svg>
                    </button>
                  )}
                  {onReplyMessage && (
                    <button type="button" className="msg-hover-reply" aria-label={t('msgReply')} title={t('msgReply')} onClick={() => onReplyMessage(m)}>
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="9 17 4 12 9 7" /><path d="M20 18v-2a4 4 0 0 0-4-4H4" /></svg>
                    </button>
                  )}
                </div>
              )}
              <div className={`bubble${isSending ? ' is-sending' : ''}${isFailed ? ' is-failed' : ''}${isQueued ? ' is-queued-user' : ''}`}>
                {isMergedFwd && fwdParts ? (
                  <>
                    <button
                      type="button"
                      className={`msg-merged-fwd-card${hasStructuredComment ? ' has-comment' : ''}`}
                      data-testid="chat.message.mergedForwardCard"
                      onClick={() => onOpenMergedForward?.(m)}
                    >
                      <span className="msg-merged-fwd-head">
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                          <polyline points="15 17 20 12 15 7" />
                          <path d="M4 18v-2a4 4 0 0 1 4-4h12" />
                        </svg>
                        <span>{t('msgMergedForwardTitle', { bot: fwdBotName || 'Bot', count: fwdParts.mergedItems.length })}</span>
                      </span>
                      {mergedPreviewLines.length > 0 && (
                        <span className="msg-merged-fwd-lines">
                          {mergedPreviewLines.map((line, idx) => (
                            <span key={idx} className="msg-merged-fwd-line">{line}</span>
                          ))}
                        </span>
                      )}
                      <span className="msg-merged-fwd-foot">
                        {mergedAttachmentCount > 0 ? (
                          <span>{t('msgForwardAttachments', { count: mergedAttachmentCount })}</span>
                        ) : null}
                        <span className="msg-merged-fwd-open">
                          <span>{t('msgMergedForwardOpen')}</span>
                          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                            <path d="m9 18 6-6-6-6" />
                          </svg>
                        </span>
                      </span>
                    </button>
                    {hasCommentText && (
                      <div className="msg-fwd-comment" data-testid="chat.message.forwardedComment">
                        {hasCommentImages ? (
                          <UserMessageText text={fwdParts.commentText} media={fwdParts.commentMedia} lang={lang} onPreviewImage={onPreviewImage} />
                        ) : (
                          <div dangerouslySetInnerHTML={{ __html: commentRenderedHtml }} />
                        )}
                      </div>
                    )}
                    {commentFiles.length > 0 && (
                      <MessageAttachments media={commentFiles} hideImages lang={lang} onPreviewImage={onPreviewImage} onPreviewTextAttachment={onPreviewTextAttachment} onOpenFileInStage={onOpenStageRef ? (f) => onOpenStageRef({ id: `media:${f.id}`, kind: 'file', title: f.name || f.id, path: f.name || f.id, url: f.url }) : undefined} />
                    )}
                  </>
                ) : fwdParts && hasStructuredComment ? (
                  <>
                    <div className="msg-fwd-card is-me" data-testid="chat.message.forwardedCard">
                      <span className="msg-fwd-card-bar" aria-hidden="true" />
                      <div className="msg-fwd-card-body">
                        {fwdTag}
                        {hasFwdText && (
                          <div className="msg-fwd-card-text" dangerouslySetInnerHTML={{ __html: fwdRenderedHtml }} />
                        )}
                        {fwdImages.length > 0 && (
                          <UserImageThumbs media={fwdImages} lang={lang} align="start" onPreviewImage={onPreviewImage} />
                        )}
                        {fwdFiles.length > 0 && (
                          <MessageAttachments media={fwdFiles} hideImages lang={lang} onPreviewImage={onPreviewImage} onPreviewTextAttachment={onPreviewTextAttachment} onOpenFileInStage={onOpenStageRef ? (f) => onOpenStageRef({ id: `media:${f.id}`, kind: 'file', title: f.name || f.id, path: f.name || f.id, url: f.url }) : undefined} pinnedPaths={pinnedPaths} onTogglePinAttachment={onTogglePinAttachment} />
                        )}
                      </div>
                    </div>
                    {hasCommentText && (
                      <div className="msg-fwd-comment" data-testid="chat.message.forwardedComment">
                        {structuredCollapsible ? (
                          <div className={`bubble-fold${collapsed ? ' is-collapsed' : ''}`}>
                            {hasCommentImages ? (
                              <div className={`bubble-fold-body${collapsed ? ' is-collapsed' : ''}`} data-collapsed={collapsed ? 'true' : 'false'} data-testid="chat.bubble.foldBody" onClick={handleBubbleBodyClick}>
                                <UserMessageText text={fwdParts.commentText} media={fwdParts.commentMedia} lang={lang} onPreviewImage={onPreviewImage} />
                              </div>
                            ) : (
                              <div className={`bubble-fold-body${collapsed ? ' is-collapsed' : ''}`} data-collapsed={collapsed ? 'true' : 'false'} data-testid="chat.bubble.foldBody" onClick={handleBubbleBodyClick} dangerouslySetInnerHTML={{ __html: commentRenderedHtml }} />
                            )}
                            <button type="button" className="bubble-fold-toggle" data-testid="chat.bubble.expandToggle" aria-expanded={!collapsed} onClick={handleToggleBubble}>
                              <span className="bubble-fold-toggle-label">{t(collapsed ? 'expand' : 'collapse')}</span>
                            </button>
                          </div>
                        ) : hasCommentImages ? (
                          <UserMessageText text={fwdParts.commentText} media={fwdParts.commentMedia} lang={lang} onPreviewImage={onPreviewImage} />
                        ) : (
                          <div dangerouslySetInnerHTML={{ __html: commentRenderedHtml }} />
                        )}
                      </div>
                    )}
                    {commentFiles.length > 0 && (
                      <MessageAttachments media={commentFiles} hideImages lang={lang} onPreviewImage={onPreviewImage} onPreviewTextAttachment={onPreviewTextAttachment} onOpenFileInStage={onOpenStageRef ? (f) => onOpenStageRef({ id: `media:${f.id}`, kind: 'file', title: f.name || f.id, path: f.name || f.id, url: f.url }) : undefined} pinnedPaths={pinnedPaths} onTogglePinAttachment={onTogglePinAttachment} />
                    )}
                  </>
                ) : fwdParts ? (
                  <>
                    {fwdTag}
                    {m.replyTo && (<MessageReplyReference reply={m.replyTo} botName={activeBotName || activeBotId} lang={lang} onUserBubble onJump={onJumpToMessage} />)}
                    {hasFwdText ? (
                      structuredCollapsible ? (
                        <div className={`bubble-fold${collapsed ? ' is-collapsed' : ''}`}>
                          <div className={`bubble-fold-body${collapsed ? ' is-collapsed' : ''}`} data-collapsed={collapsed ? 'true' : 'false'} data-testid="chat.bubble.foldBody" onClick={handleBubbleBodyClick} dangerouslySetInnerHTML={{ __html: fwdRenderedHtml }} />
                          <button type="button" className="bubble-fold-toggle" data-testid="chat.bubble.expandToggle" aria-expanded={!collapsed} onClick={handleToggleBubble}>
                            <span className="bubble-fold-toggle-label">{t(collapsed ? 'expand' : 'collapse')}</span>
                          </button>
                        </div>
                      ) : (
                        <div dangerouslySetInnerHTML={{ __html: fwdRenderedHtml }} />
                      )
                    ) : null}
                    {fwdFiles.length > 0 && (<MessageAttachments media={fwdFiles} hideImages lang={lang} onPreviewImage={onPreviewImage} onPreviewTextAttachment={onPreviewTextAttachment} onOpenFileInStage={onOpenStageRef ? (f) => onOpenStageRef({ id: `media:${f.id}`, kind: 'file', title: f.name || f.id, path: f.name || f.id, url: f.url }) : undefined} pinnedPaths={pinnedPaths} onTogglePinAttachment={onTogglePinAttachment} />)}
                  </>
                ) : (
                  <>
                    {fwdTag}
                    {m.replyTo && (<MessageReplyReference reply={m.replyTo} botName={activeBotName || activeBotId} lang={lang} onUserBubble onJump={onJumpToMessage} />)}
                    {hasText ? (
                      collapsible ? (
                        <div className={`bubble-fold${collapsed ? ' is-collapsed' : ''}`}>
                          {hasUserImages ? (
                            <div className={`bubble-fold-body${collapsed ? ' is-collapsed' : ''}`} data-collapsed={collapsed ? 'true' : 'false'} data-testid="chat.bubble.foldBody" onClick={handleBubbleBodyClick}>
                              <UserMessageText text={m.text} media={m.media} lang={lang} onPreviewImage={onPreviewImage} />
                            </div>
                          ) : (
                            <div className={`bubble-fold-body${collapsed ? ' is-collapsed' : ''}`} data-collapsed={collapsed ? 'true' : 'false'} data-testid="chat.bubble.foldBody" onClick={handleBubbleBodyClick} dangerouslySetInnerHTML={{ __html: renderedHtml }} />
                          )}
                          <button type="button" className="bubble-fold-toggle" data-testid="chat.bubble.expandToggle" aria-expanded={!collapsed} onClick={handleToggleBubble}>
                            <span className="bubble-fold-toggle-label">{t(collapsed ? 'expand' : 'collapse')}</span>
                          </button>
                        </div>
                      ) : hasUserImages ? (
                        <UserMessageText text={m.text} media={m.media} lang={lang} onPreviewImage={onPreviewImage} />
                      ) : (
                        <div dangerouslySetInnerHTML={{ __html: renderedHtml }} />
                      )
                    ) : null}
                    {userFiles.length > 0 && (<MessageAttachments media={userFiles} hideImages lang={lang} onPreviewImage={onPreviewImage} onPreviewTextAttachment={onPreviewTextAttachment} onOpenFileInStage={onOpenStageRef ? (f) => onOpenStageRef({ id: `media:${f.id}`, kind: 'file', title: f.name || f.id, path: f.name || f.id, url: f.url }) : undefined} pinnedPaths={pinnedPaths} onTogglePinAttachment={onTogglePinAttachment} />)}
                  </>
                )}
              </div>
            </div>
          )}
          {(isFailed || showUserStatus) && (isSending ? (
            <div className="msg-steer-status is-sending" role="status">
              <span className="msg-sending-spin" aria-hidden="true" />
              <span>{t('msgSending')}</span>
            </div>
          ) : isFailed ? (
            <div className="msg-steer-status is-failed">
              <button
                type="button"
                className="msg-failed-status-btn"
                title={m.sendError || t('msgSendFailed')}
                onClick={() => onRetryFailedMessage?.(m)}
              >
                <span>{t('msgSendFailedTapRetry')}</span>
              </button>
            </div>
          ) : isQueued ? (
            <div className="msg-steer-status is-queued">
              <span className="msg-queued-dot" aria-hidden="true" />
              <span>{t(sendView.statusLabelKey || 'queueItemQueued')}</span>
            </div>
          ) : m.sendStatus === 'accepted_durable_pending' ? (
            <div className="msg-steer-status is-delivered">
              <span>{t('msgStatusDelivered')}</span>
            </div>
          ) : userStatus === 'replied' ? (
            <div className="msg-steer-status is-replied">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M5 13l4.5 4.5L19 8" />
              </svg>
              <span>{t('msgStatusReplied')}</span>
            </div>
          ) : userStatus === 'processing' ? (
            <div className="msg-steer-status is-processing">
              <span>{t('msgStatusProcessing')}</span>
            </div>
          ) : (
            <div className="msg-steer-status is-delivered">
              <span>{t('msgStatusDelivered')}</span>
            </div>
          ))}
        </div>
    );
    return (
      <>
        {stampEl}
        {wrapSelectable(userRow)}
      </>
    );
  }
  if (m.role === 'assistant') {
    const rt = m.from && m.from.startsWith('routine:') ? (<div className="label">{t('routineReceiptFrom', { name: m.from.slice(8) })}</div>) : null;
    const modelFallbackHint = m.modelFallback ? formatModelFallbackNotice(m.modelFallback, { harnesses, models, modelNames, t }) : '';
    const isStreamInterrupted = Boolean(m.interrupted || m.interruptedReason);
    const interruptedHint = isStreamInterrupted
      ? (m.interruptedReason === 'host_offline'
          ? t('msgStreamInterruptedHostOffline')
          : m.interruptedReason === 'hub_restart'
            ? t('msgStreamInterruptedRestart')
            : t('msgStreamInterrupted'))
      : '';
    const subtaskOrigin = resolveSubtaskMessageOrigin(m, stageTask);
    let assistantImages: MessageMedia[] = EMPTY_MEDIA; let assistantFiles: MessageMedia[] = EMPTY_MEDIA; if (m.media && m.media.length > 0) { for (let i = 0; i < m.media.length; i += 1) { const item = m.media[i]; if (isImageMedia(item)) { if (assistantImages === EMPTY_MEDIA) assistantImages = []; assistantImages.push(item); } else { if (assistantFiles === EMPTY_MEDIA) assistantFiles = []; assistantFiles.push(item); } } } const hasText = hasNonWhitespace(displayText); const hasBubbleContent = Boolean(m.replyTo) || hasText || assistantFiles.length > 0;
    const collapsible = hasText && shouldCollapseMessage(m.role, displayText);
    const collapsed = collapsible && !effectiveBubbleExpanded;
    const canForward = Boolean(onForwardMessage && isForwardableChatMessage(m));
    const canSelect = Boolean(onStartMultiSelect && isSelectable);
    const fwdBotName = m.forwardedFrom
      ? (forwardedBotName ?? (bots?.find((b) => b.id === m.forwardedFrom?.botId)?.name || m.forwardedFrom.botName || m.forwardedFrom.botId))
      : '';
    const botRow = (
        <div className={`msg bot${freshClass}`} data-mid={m.id} data-msg-role={m.role} data-origin-host={m.originHost || undefined}>
          {rt}
          {hasBubbleContent && (
            <div className="msg-bubble-row is-bot">
              <div className="bubble">{fwdBotName && (<div className="msg-fwd-tag" data-testid="chat.message.forwardedTag"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="15 17 20 12 15 7" /><path d="M4 18v-2a4 4 0 0 1 4-4h12" /></svg><span>{t('msgForwardedFrom', { bot: fwdBotName })}</span></div>)}{m.replyTo && (<MessageReplyReference reply={m.replyTo} botName={activeBotName || activeBotId} lang={lang} onJump={onJumpToMessage} />)} {displayText ? (collapsible ? (<div className={`bubble-fold${collapsed ? ' is-collapsed' : ''}`}><div className={`bubble-fold-body${collapsed ? ' is-collapsed' : ''}`} data-collapsed={collapsed ? 'true' : 'false'} data-testid="chat.bubble.foldBody" onClick={handleBubbleBodyClick} dangerouslySetInnerHTML={{ __html: renderedHtml }} /><button type="button" className="bubble-fold-toggle" data-testid="chat.bubble.expandToggle" aria-expanded={!collapsed} onClick={handleToggleBubble}><span className="bubble-fold-toggle-label">{t(collapsed ? 'expand' : 'collapse')}</span></button></div>) : (<div dangerouslySetInnerHTML={{ __html: renderedHtml }} />)) : null}{assistantFiles.length > 0 && (<MessageAttachments media={assistantFiles} hideImages lang={lang} onPreviewImage={onPreviewImage} onPreviewTextAttachment={onPreviewTextAttachment} onOpenFileInStage={onOpenStageRef ? (f) => onOpenStageRef({ id: `media:${f.id}`, kind: 'file', title: f.name || f.id, path: f.name || f.id, url: f.url }) : undefined} pinnedPaths={pinnedPaths} onTogglePinAttachment={onTogglePinAttachment} />)}</div>
              {!multiSelectMode && (onReplyMessage || canForward || canSelect) && (
                <div className="msg-hover-acts">
                  {onReplyMessage && (<button type="button" className="msg-hover-reply" aria-label={t('msgReply')} title={t('msgReply')} onClick={() => onReplyMessage(m)}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="9 17 4 12 9 7" /><path d="M20 18v-2a4 4 0 0 0-4-4H4" /></svg></button>)}
                  {canForward && (<button type="button" className="msg-hover-reply" aria-label={t('msgForward')} title={t('msgForward')} onClick={() => onForwardMessage?.(m)}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="15 17 20 12 15 7" /><path d="M4 18v-2a4 4 0 0 1 4-4h12" /></svg></button>)}
                  {canSelect && (<button type="button" className="msg-hover-reply" aria-label={t('msgMultiSelect')} title={t('msgMultiSelect')} onClick={() => onStartMultiSelect?.(m)}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9" /><path d="m9 12 2 2 4-4" /></svg></button>)}
                </div>
              )}
            </div>
          )}
          {assistantImages.length > 0 && (<MessageAttachments media={assistantImages} standalone lang={lang} onPreviewImage={onPreviewImage} />)}
          {interruptedHint && (<div className="msg-stream-interrupted" data-testid="chat.message.interrupted" role="status">{interruptedHint}</div>)}
          {modelFallbackHint && (<div className="msg-model-fallback" data-testid="chat.message.modelFallback">{modelFallbackHint}</div>)}
          {(baseFoot || ctxFoot || costFoot || subtaskOrigin) && (() => {
            const hasPrev = Boolean(baseFoot || ctxFoot || costFoot);
            const cueEl = subtaskOrigin ? (
              <span className={`foot-subtask-cue${hasPrev ? ' has-prev' : ''}`} data-testid="chat.message.subtaskCue" title={t('msgFromSubtask')} aria-label={t('msgFromSubtask')}>
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <circle cx="6" cy="5.5" r="2.2" />
                  <circle cx="18" cy="7.5" r="2.2" />
                  <circle cx="6" cy="18.5" r="2.2" />
                  <path d="M6 7.8v8.4M18 9.8c0 4.2-3 5.2-12 5.2" />
                </svg>
              </span>
            ) : null;
            const renderInlineTail = (text: string) => {
              const idx = text.lastIndexOf(' · ');
              const head = idx >= 0 ? text.slice(0, idx + 3) : '';
              const tail = idx >= 0 ? text.slice(idx + 3) : text;
              return (
                <>
                  {head}
                  <span className="foot-tail">{tail}{cueEl}</span>
                </>
              );
            };
            return (
              <div className="foot">
                {baseFoot && (cueEl && !ctxFoot && !costFoot ? renderInlineTail(baseFoot) : baseFoot)}
                {ctxFoot && (
                  <span className="foot-ctx">
                    {baseFoot ? ' · ' : ''}
                    {cueEl && !costFoot ? renderInlineTail(ctxFoot) : ctxFoot}
                  </span>
                )}
                {costFoot && (
                  <span>
                    {baseFoot || ctxFoot ? ' · ' : ''}
                    {cueEl ? (<span className="foot-tail">{costFoot}{cueEl}</span>) : costFoot}
                  </span>
                )}
                {!hasPrev && cueEl}
              </div>
            );
          })()}
          {m.nextSteps && (<Suspense fallback={null}><NextStepCard messageId={m.id} card={m.nextSteps} isLatestActive={Boolean(isLatestActiveAssistant)} lang={lang} onSelect={onSelectNextStep} /></Suspense>)}
        </div>
    );
    return (
      <>
        {stampEl}
        {wrapSelectable(botRow)}
      </>
    );
  }
  if (m.role === 'agent_reply') {
    if (!showTools) {
      if (!isLegacyTextOnlyAgentReply) return null;
      return (
        <>
          {stampEl}
          <div className={`msg bot${freshClass}`} data-mid={m.id} data-msg-role={m.role} data-origin-host={m.originHost || undefined}>
            <div className="msg-bubble-row is-bot">
              <div className="bubble">
                <div dangerouslySetInnerHTML={{ __html: renderedHtml }} />
              </div>
              {onReplyMessage && (<button type="button" className="msg-hover-reply" aria-label={t('msgReply')} title={t('msgReply')} onClick={() => onReplyMessage(m)}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="9 17 4 12 9 7" /><path d="M20 18v-2a4 4 0 0 0-4-4H4" /></svg></button>)}
            </div>
            {(baseFoot || ctxFoot || costFoot) && (<div className="foot">{baseFoot} {ctxFoot && (<span className="foot-ctx">{baseFoot ? ' · ' : ''} {ctxFoot}</span>)} {costFoot && (<span>{baseFoot || ctxFoot ? ' · ' : ''} {costFoot}</span>)}</div>)}
          </div>
        </>
      );
    }
    let tools: string[] = EMPTY_TOOLS;
    if (m.tools && m.tools.length > 0) {
      let hasFalsy = false;
      for (let i = 0; i < m.tools.length; i += 1) {
        if (!m.tools[i]) {
          hasFalsy = true;
          break;
        }
      }
      tools = hasFalsy ? m.tools.filter(Boolean) : m.tools;
    }
    const semanticSummary = formatToolSummary(tools, t); const summaryDur = (m.durationMs || 0) >= 1000 ? durText : ''; const summaryMeta = [!semanticSummary && toolCount > 0 ? t('msgToolCalls', { count: toolCount }) : '', summaryDur] .filter(Boolean) .join(' · ');
    return (
      <>
        {stampEl}
        <div className={`msg bot agent-reply-row${freshClass}`} data-mid={m.id} data-msg-role={m.role} data-origin-host={m.originHost || undefined}>
          <details className="agent-reply-card" open={isReplyOpen}>
            <summary className="agent-reply-summary" onClick={(e) => { e.preventDefault(); onToggleReply(m.id); }}><svg className="agent-reply-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="m8 6-6 6 6 6" /><path d="m16 6 6 6-6 6" /></svg><span className="agent-reply-label">{semanticSummary || t('agentReplyLabel')}</span>{summaryMeta && <span className="agent-reply-meta">{`· ${summaryMeta}`}</span>}<svg className="agent-reply-chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="m9 18 6-6-6-6" /></svg></summary>
            {isReplyOpen && (<div className="agent-reply-body">{m.text ? (<div className="agent-reply-content" dangerouslySetInnerHTML={{ __html: renderedHtml }} />) : null}<MessageAttachments media={m.media} lang={lang} onPreviewImage={onPreviewImage} onPreviewTextAttachment={onPreviewTextAttachment} onOpenFileInStage={onOpenStageRef ? (f) => onOpenStageRef({ id: `media:${f.id}`, kind: 'file', title: f.name || f.id, path: f.name || f.id, url: f.url }) : undefined} pinnedPaths={pinnedPaths} onTogglePinAttachment={onTogglePinAttachment} />{tools.length > 0 && (<div className="agent-reply-tools">{tools.map((tool, idx) => { const full = normalizeToolLabel(tool); const isOpen = expandedToolIdx === idx; const label = isOpen ? full : formatToolChipLabel(full); return (<button key={`${full}-${idx}`} type="button" className={`agent-reply-tool${isOpen ? ' is-expanded' : ''}`} title={full} aria-expanded={isOpen} onClick={() => setExpandedToolIdx((cur) => (cur === idx ? null : idx))}>{label}</button>); })}</div>)} {(baseFoot || ctxFoot || costFoot) && (<div className="agent-reply-foot">{baseFoot} {ctxFoot && (<span className="foot-ctx">{baseFoot ? ' · ' : ''} {ctxFoot}</span>)} {costFoot && (<span>{baseFoot || ctxFoot ? ' · ' : ''} {costFoot}</span>)}</div>)}</div>)}
          </details>
        </div>
      </>
    );
  }
  if (m.role === 'stage' && m.stage) { if (m.stage.kind === 'task' && isCrossBotTask(stageTask)) return null; const isSubCard = (m.stage.kind === 'task' && Boolean(m.stage.taskId)) || (m.stage.kind === 'ripple' && Boolean(m.stage.rippleId)); if (isSubCard && !showSubagents) return null; return (<>{stampEl}<div className={`msg bot stage-jump-row${freshClass}`} data-mid={m.id}><Suspense fallback={null}>{isSubCard ? (<SubBotCard botId={activeBotId} bots={bots ?? EMPTY_BOTS} stageRef={m.stage} task={stageTask} ripple={stageRipple} tasks={tasks ?? EMPTY_TASKS} takeovers={takeovers} desktopTargets={desktopTargets} nodes={nodes} selfDeviceName={selfDeviceName} taskToolMap={taskToolMap ?? EMPTY_TASK_TOOL_MAP} liveTool={stageLiveTool} lang={lang} onOpenStageRef={onOpenStageRef} onOpenDesktopTarget={onOpenDesktopTarget} onInspectTask={onInspectTask} onInspectRipple={onInspectRipple} onCloseRipple={onCloseRipple} />) : (<StageJumpCard stageRef={m.stage} lang={lang} onOpen={(ref) => onOpenStageRef?.(ref)} />)}</Suspense></div></>); } if ((m.role === 'card' || m.role === 'bot_out' || m.role === 'bot_in') && m.card) { return (<>{stampEl}<div className={`msg bot ac-card-row${freshClass}`} data-mid={m.id}><Suspense fallback={null}><ActionCard card={m.card} lang={lang} activeBotId={activeBotId} messageOriginHost={m.originHost} onOpenDesktopTarget={onOpenDesktopTarget} onRespond={onRespondCard} settings={settings} harnesses={harnesses} models={models} modelNames={modelNames} onLoadModels={onLoadModels} /></Suspense></div></>); }
  if (m.from === 'error') { const errTaskId = m.stage?.taskId; return (<>{stampEl}<div className={`msg sys err-row${freshClass}`} data-mid={m.id}><Suspense fallback={null}><ChatErrorCard text={m.text} notice={m.notice} lang={lang} taskId={errTaskId} onOpenTask={ errTaskId ? (tid) => { if (onInspectTask) onInspectTask(tid); else if (m.stage) onOpenStageRef?.(m.stage); } : undefined } /></Suspense></div></>); } const cls = m.from === 'command' ? 'cmd' : ''; const sysFallbackHint = cls !== 'cmd' && m.modelFallback ? formatModelFallbackNotice(m.modelFallback, { harnesses, models, modelNames, t, includeRoutineName: true }) : ''; const localizedSystemText = sysFallbackHint || formatLocalizedNotice(m.notice, m.text, t); return (<>{stampEl}<div className={`msg sys ${cls}${freshClass}`} data-mid={m.id}>{cls === 'cmd' ? (<div className="bubble">{localizedSystemText}</div>) : (<div className="sys-t" data-testid={sysFallbackHint ? 'chat.message.modelFallback' : undefined}>{localizedSystemText}</div>)}</div></>);
};
export const MessageRow = React.memo(MessageRowInner);
