import React, { useMemo } from 'react';
import type {
  BotStatus,
  BotTask,
  ChatMessage,
  HarnessInfo,
  MessageMedia,
  ResolvedLang,
  Ripple,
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
import { countToolCalls, formatClockTime, formatDurationMs, formatStamp, formatTokenSpeed } from '../../lib/theme';
import { formatToolSummary, normalizeToolLabel } from '../../lib/toolSummary';
import { taskStatusTone } from '../../lib/tasks';
import { ActionCard } from '../ActionCard';
import { BotAvatar } from '../BotAvatar';
import { StageJumpCard } from '../stage/StageJumpCard';
import { ChatErrorCard } from './ChatErrorCard';
import {
  isImageMedia,
  MessageAttachments,
  UserImageThumbs,
  UserMessageText,
} from './MessageAttachments';
import { MessageReplyReference } from './MessageReplyUi';
import { SubBotCard } from './SubBotCard';

const EMPTY_BOTS: BotStatus[] = [];
const EMPTY_TASKS: BotTask[] = [];
const EMPTY_TASK_TOOL_MAP: Record<string, string> = {};

interface CollabRowProps {
  peerId: string;
  peerName: string;
  peerColor?: string;
  peerAvatar?: string;
  midsAttr: string;
  itemCount: number;
  createdAt: string;
  showStamp: boolean;
  freshClass: string;
  lang: ResolvedLang;
  onOpenCollab?: (peerId: string) => void;
}

const CollabRowInner: React.FC<CollabRowProps> = ({
  peerId,
  peerName,
  peerColor,
  peerAvatar,
  midsAttr,
  itemCount,
  createdAt,
  showStamp,
  freshClass,
  lang,
  onOpenCollab,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const stampLabel = useMemo(
    () => (showStamp ? formatStamp(createdAt, lang) : ''),
    [showStamp, createdAt, lang]
  );

  return (
    <>
      {stampLabel ? <div className="stamp">{stampLabel}</div> : null}
      <div className={`msg bot collab-row${freshClass}`} data-mids={midsAttr}>
        <button
          type="button"
          className="collab-chip"
          style={peerColor ? ({ '--bot-accent': peerColor } as React.CSSProperties) : undefined}
          onClick={() => peerId && onOpenCollab?.(peerId)}
        >
          <BotAvatar id={peerId} bots={EMPTY_BOTS} avatar={peerAvatar} color={peerColor} />
          <span className="collab-chip-txt">
            {t('collabWith', { peer: peerName })} · {t('collabCount', { count: itemCount })}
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
  canUseTerminal: boolean;
  lang: ResolvedLang;
  isReplyOpen: boolean;
  hasStageTask: boolean;
  onToggleReply: (id: string) => void;
  onPreviewImage: (media: MessageMedia) => void;
  onReplyMessage?: (msg: ChatMessage, quote?: string) => void;
  onJumpToMessage?: (messageId: string) => void;
  onOpenStageRef?: (ref: StageRef) => void;
  bots?: BotStatus[];
  stageTask?: BotTask;
  stageRipple?: Ripple;
  tasks?: BotTask[];
  taskToolMap?: Record<string, string>;
  onInspectTask?: (taskId: string) => void;
  onInspectRipple?: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
  onRespondCard?: (
    cardId: string,
    actionId: string,
    selectedOption?: string,
    values?: Record<string, unknown>
  ) => Promise<void>;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
}

const MessageRowInner: React.FC<MessageRowProps> = ({
  msg: m,
  showStamp,
  freshClass,
  activeBotId,
  activeBotName,
  activeBotColor,
  showContextStats,
  canUseTerminal,
  lang,
  isReplyOpen,
  hasStageTask,
  onToggleReply,
  onPreviewImage,
  onReplyMessage,
  onJumpToMessage,
  onOpenStageRef,
  bots,
  stageTask,
  stageRipple,
  tasks,
  taskToolMap,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
  onRespondCard,
  settings,
  harnesses,
  models,
  modelNames,
  onLoadModels,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const stampLabel = useMemo(
    () => (showStamp ? formatStamp(m.createdAt, lang) : ''),
    [showStamp, m.createdAt, lang]
  );

  const hasUserImages = useMemo(
    () => (m.role === 'user' ? (m.media || []).some(isImageMedia) : false),
    [m.role, m.media]
  );

  const needsMarkdown =
    (m.role === 'assistant' && Boolean(m.text)) ||
    (m.role === 'agent_reply' && Boolean(m.text)) ||
    (m.role === 'user' && Boolean(m.text && m.text.trim()) && !hasUserImages);

  const renderedHtml = useMemo(() => {
    if (!needsMarkdown) return '';
    return renderMarkdownHtml(m.text, translate(lang, 'copy'), {
      details: translate(lang, 'mdDetails'),
      image: translate(lang, 'mdImage'),
      run: canUseTerminal ? translate(lang, 'terminalRun') : undefined,
    });
  }, [needsMarkdown, m.text, lang, canUseTerminal]);

  const metaFoot = useMemo(() => {
    if (m.role !== 'assistant' && m.role !== 'agent_reply') {
      return { toolCount: 0, durText: '', baseFoot: '', ctxFoot: '', costFoot: '' };
    }
    const toolCount = countToolCalls(m.tools);
    const durText = formatDurationMs(m.durationMs);
    const tpsText = formatTokenSpeed(m.outputTokens, m.durationMs);
    const baseFoot = [
      formatClockTime(m.createdAt),
      toolCount > 0 ? translate(lang, 'msgToolCalls', { count: toolCount }) : '',
      durText ? translate(lang, 'msgDuration', { dur: durText }) : '',
      tpsText ? translate(lang, 'msgTps', { tps: tpsText }) : '',
    ]
      .filter(Boolean)
      .join(' · ');

    const ctxParts: string[] = [];
    if (showContextStats) {
      if ((m.contextTokens || 0) > 0) {
        ctxParts.push(translate(lang, 'msgCtxTokens', { tokens: formatTokenCount(m.contextTokens) }));
      }
      const hitPct = clampPercent(m.cacheHitRate);
      if (hitPct !== null) {
        ctxParts.push(
          hitPct > 0
            ? translate(lang, 'msgCacheHitPct', { pct: hitPct })
            : translate(lang, 'msgCacheCold')
        );
      }
    }
    const ctxFoot = ctxParts.join(' · ');
    const costFoot = m.costUsd ? `$${Number(m.costUsd).toFixed(4)}` : '';
    return { toolCount, durText, baseFoot, ctxFoot, costFoot };
  }, [
    m.role,
    m.createdAt,
    m.tools,
    m.durationMs,
    m.outputTokens,
    m.contextTokens,
    m.cacheHitRate,
    m.costUsd,
    showContextStats,
    lang,
  ]);

  const stampEl = stampLabel ? <div className="stamp">{stampLabel}</div> : null;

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
    const reasonKey = rotationReasonKey(rot?.reason);
    const reasonText = reasonKey ? t(reasonKey) : rot?.reason || t('ctxRotCleanStart');

    return (
      <>
        {stampEl}
        <div className={`msg sys ctx-rot-row${freshClass}`}>
          <details className="ctx-rot-divider">
            <summary className="ctx-rot-summary">
              <span className="ctx-rot-pill">
                <span>{summaryText}</span>
                {savedBadge && <span className="ctx-rot-saved-inline">{savedBadge}</span>}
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
                    <dd>{reasonText}</dd>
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
      </>
    );
  }

  const { toolCount, durText, baseFoot, ctxFoot, costFoot } = metaFoot;

  if (m.role === 'user') {
    const via =
      m.from && !['web', 'user', 'cli'].includes(m.from) ? (
        <div className="label">{t('fromLabel', { from: m.from })}</div>
      ) : null;
    const userFiles = (m.media || []).filter((x) => !isImageMedia(x));
    const hasText = Boolean(m.text && m.text.trim());
    const showBubble = hasText || userFiles.length > 0 || Boolean(m.replyTo);
    return (
      <>
        {stampEl}
        <div className={`msg me${freshClass}`} data-mid={m.id} data-msg-role={m.role}>
          {via}
          <UserImageThumbs media={m.media} lang={lang} align="end" onPreviewImage={onPreviewImage} />
          {showBubble && (
            <div className="msg-bubble-row is-me">
              {onReplyMessage && (
                <button
                  type="button"
                  className="msg-hover-reply"
                  aria-label={t('msgReply')}
                  title={t('msgReply')}
                  onClick={() => onReplyMessage(m)}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <polyline points="9 17 4 12 9 7" />
                    <path d="M20 18v-2a4 4 0 0 0-4-4H4" />
                  </svg>
                </button>
              )}
              <div className="bubble">
                {m.replyTo && (
                  <MessageReplyReference
                    reply={m.replyTo}
                    botName={activeBotName || activeBotId}
                    lang={lang}
                    onUserBubble
                    onJump={onJumpToMessage}
                  />
                )}
                {hasText ? (
                  hasUserImages ? (
                    <UserMessageText
                      text={m.text}
                      media={m.media}
                      lang={lang}
                      onPreviewImage={onPreviewImage}
                    />
                  ) : (
                    <div dangerouslySetInnerHTML={{ __html: renderedHtml }} />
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
      </>
    );
  }

  if (m.role === 'assistant') {
    const rt =
      m.from && m.from.startsWith('routine:') ? (
        <div className="label">{t('routineReceiptFrom', { name: m.from.slice(8) })}</div>
      ) : null;
    const taskStage =
      m.stage && m.stage.kind === 'task' && m.stage.taskId && !hasStageTask ? m.stage : null;
    const taskStageStatus = taskStage?.subtitle || 'completed';
    const taskStageStatusKey = `taskStatus_${taskStageStatus}`;
    const taskStageStatusLabel =
      translate(lang, taskStageStatusKey) === taskStageStatusKey
        ? taskStageStatus
        : t(taskStageStatusKey);
    return (
      <>
        {stampEl}
        <div className={`msg bot${freshClass}`} data-mid={m.id} data-msg-role={m.role} data-origin-host={m.originHost || undefined}>
          {rt}
          <div className="msg-bubble-row is-bot">
            <div className="bubble">
              {m.replyTo && (
                <MessageReplyReference
                  reply={m.replyTo}
                  botName={activeBotName || activeBotId}
                  lang={lang}
                  onJump={onJumpToMessage}
                />
              )}
              {m.text ? <div dangerouslySetInnerHTML={{ __html: renderedHtml }} /> : null}
              <MessageAttachments media={m.media} lang={lang} onPreviewImage={onPreviewImage} />
              {taskStage && (
                <button
                  type="button"
                  className="msg-task-footer"
                  onClick={() => onOpenStageRef?.(taskStage)}
                >
                  <span className="msg-task-footer-main">
                    <BotAvatar
                      id={`${activeBotId}:${taskStage.taskId}`}
                      bots={EMPTY_BOTS}
                      color={activeBotColor}
                      subBot
                      parentBotId={activeBotId}
                      className="msg-task-footer-av"
                    />
                    <span className="msg-task-footer-title">
                      {taskStage.title || taskStage.taskId}
                    </span>
                    <span className={`task-pill ${taskStatusTone(taskStageStatus)}`}>
                      {taskStageStatusLabel}
                    </span>
                  </span>
                  <span className="msg-task-footer-open">{t('stageOpenAction')} ›</span>
                </button>
              )}
            </div>
            {onReplyMessage && (
              <button
                type="button"
                className="msg-hover-reply"
                aria-label={t('msgReply')}
                title={t('msgReply')}
                onClick={() => onReplyMessage(m)}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <polyline points="9 17 4 12 9 7" />
                  <path d="M20 18v-2a4 4 0 0 0-4-4H4" />
                </svg>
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
      </>
    );
  }

  if (m.role === 'agent_reply') {
    const tools = m.tools?.filter(Boolean) || [];
    const semanticSummary = formatToolSummary(tools, t);
    const summaryDur = (m.durationMs || 0) >= 1000 ? durText : '';
    const summaryMeta = [
      !semanticSummary && toolCount > 0 ? t('msgToolCalls', { count: toolCount }) : '',
      summaryDur,
    ]
      .filter(Boolean)
      .join(' · ');
    return (
      <>
        {stampEl}
        <div className={`msg bot agent-reply-row${freshClass}`} data-mid={m.id} data-msg-role={m.role} data-origin-host={m.originHost || undefined}>
          <details className="agent-reply-card" open={isReplyOpen}>
            <summary
              className="agent-reply-summary"
              onClick={(e) => {
                e.preventDefault();
                onToggleReply(m.id);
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
              {summaryMeta && <span className="agent-reply-meta">{`· ${summaryMeta}`}</span>}
            </summary>
            <div className="agent-reply-body">
              {m.text ? (
                <div
                  className="agent-reply-content"
                  dangerouslySetInnerHTML={{ __html: renderedHtml }}
                />
              ) : null}
              <MessageAttachments media={m.media} lang={lang} onPreviewImage={onPreviewImage} />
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
      </>
    );
  }

  if (m.role === 'stage' && m.stage) {
    const isSubCard =
      (m.stage.kind === 'task' && Boolean(m.stage.taskId)) ||
      (m.stage.kind === 'ripple' && Boolean(m.stage.rippleId));
    return (
      <>
        {stampEl}
        <div className={`msg bot stage-jump-row${freshClass}`} data-mid={m.id}>
          {isSubCard ? (
            <SubBotCard
              botId={activeBotId}
              bots={bots ?? EMPTY_BOTS}
              stageRef={m.stage}
              task={stageTask}
              ripple={stageRipple}
              tasks={tasks ?? EMPTY_TASKS}
              taskToolMap={taskToolMap ?? EMPTY_TASK_TOOL_MAP}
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
      </>
    );
  }

  if (m.role === 'card' && m.card) {
    return (
      <>
        {stampEl}
        <div className={`msg bot ac-card-row${freshClass}`} data-mid={m.id}>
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
      </>
    );
  }

  if (m.from === 'error') {
    const errTaskId = m.stage?.taskId;
    return (
      <>
        {stampEl}
        <div className={`msg sys err-row${freshClass}`} data-mid={m.id}>
          <ChatErrorCard
            text={m.text}
            lang={lang}
            taskId={errTaskId}
            onOpenTask={
              errTaskId
                ? (tid) => {
                    if (onInspectTask) onInspectTask(tid);
                    else if (m.stage) onOpenStageRef?.(m.stage);
                  }
                : undefined
            }
          />
        </div>
      </>
    );
  }

  const cls = m.from === 'command' ? 'cmd' : '';
  return (
    <>
      {stampEl}
      <div className={`msg sys ${cls}${freshClass}`} data-mid={m.id}>
        {cls === 'cmd' ? (
          <div className="bubble">{m.text}</div>
        ) : (
          <div className="sys-t">{m.text}</div>
        )}
      </div>
    </>
  );
};

export const MessageRow = React.memo(MessageRowInner);
