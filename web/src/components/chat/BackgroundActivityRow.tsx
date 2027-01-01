import React, { Suspense, lazy, useMemo } from 'react';
import type {
  BotStatus,
  BotTask,
  DesktopTarget,
  MessageMedia,
  NodeInfo,
  ResolvedLang,
  ResolvedUIMode,
  Ripple,
  StageRef,
  TakeoverRequest,
} from '../../types';
import {
  buildBackgroundActivitySummaryParts,
  type BgActivityGroupEntry,
} from '../../lib/chatBackgroundActivity';
import type { CollabGroupStatus } from '../../lib/chatTimeline';
import { ensureI18nNamespaces, translate } from '../../lib/i18n';
import { isSubBotRunning, resolveTaskHostBadge, type TaskHostBadge } from '../../lib/tasks';
import { formatStamp } from '../../lib/theme';
import { CollabRow, MessageRow } from './MessageRow';

const SubBotCard = lazy(() =>
  Promise.all([import('./SubBotCard'), ensureI18nNamespaces(['tasks'])]).then(([m]) => ({
    default: m.SubBotCard,
  })),
);

const EMPTY_TASKS: BotTask[] = [];

export interface BackgroundActivityRowProps {
  group: BgActivityGroupEntry;
  expanded: boolean;
  showStamp: boolean;
  freshClass: string;
  activeBotId: string;
  activeBotName: string;
  activeBotColor?: string;
  bots: BotStatus[];
  botsById?: Record<string, BotStatus>;
  botById: ReadonlyMap<string, BotStatus>;
  taskById: ReadonlyMap<string, BotTask>;
  rippleById: ReadonlyMap<string, Ripple>;
  collabStatusById: ReadonlyMap<string, CollabGroupStatus>;
  expandedCollabs: Readonly<Record<string, boolean>>;
  tasks: BotTask[];
  taskToolMap: Record<string, string>;
  takeovers?: TakeoverRequest[];
  desktopTargets?: DesktopTarget[];
  nodes?: NodeInfo[];
  selfDeviceName?: string;
  resolvedUiMode?: ResolvedUIMode;
  canUseTerminal: boolean;
  lang: ResolvedLang;
  onToggleGroup: (groupKey: string) => void;
  onToggleCollab: (collabId: string) => void;
  onToggleReply: (msgId: string) => void;
  onPreviewImage: (media: MessageMedia) => void;
  onPreviewTextAttachment?: (media: MessageMedia) => void;
  onOpenStageRef?: (ref: StageRef) => void;
  onOpenDesktopTarget?: (target: string, botId?: string) => void;
  onInspectTask?: (taskId: string) => void;
  onInspectRipple?: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
}

const BackgroundActivityRowInner: React.FC<BackgroundActivityRowProps> = ({
  group,
  expanded,
  showStamp,
  freshClass,
  activeBotId,
  activeBotName,
  activeBotColor,
  bots,
  botsById,
  botById,
  taskById,
  rippleById,
  collabStatusById,
  expandedCollabs,
  tasks,
  taskToolMap,
  takeovers,
  desktopTargets,
  nodes,
  selfDeviceName,
  resolvedUiMode,
  canUseTerminal,
  lang,
  onToggleGroup,
  onToggleCollab,
  onToggleReply,
  onPreviewImage,
  onPreviewTextAttachment,
  onOpenStageRef,
  onOpenDesktopTarget,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const stampLabel = useMemo(
    () => (showStamp ? formatStamp(group.createdAt, lang) : ''),
    [showStamp, group.createdAt, lang],
  );
  const summary = useMemo(
    () => buildBackgroundActivitySummaryParts(group.counts, (k, vars) => translate(lang, k, vars)),
    [group.counts, lang],
  );
  const hostBadges = useMemo<TaskHostBadge[]>(() => {
    const seen = new Set<string>();
    const out: TaskHostBadge[] = [];
    for (const { item } of group.items) {
      const task =
        item.kind === 'live_task'
          ? item.task
          : item.entry.kind === 'msg' && item.entry.msg.stage?.taskId
            ? taskById.get(item.entry.msg.stage.taskId)
            : undefined;
      if (!task || !isSubBotRunning(task.status)) continue;
      const badge = resolveTaskHostBadge(task, nodes, selfDeviceName);
      if (!badge || seen.has(badge.full)) continue;
      seen.add(badge.full);
      out.push(badge);
      if (out.length >= 3) break;
    }
    return out;
  }, [group.items, taskById, nodes, selfDeviceName]);
  const toggleHint = t(expanded ? 'chatBgActivityCollapseHint' : 'chatBgActivityExpandHint');
  const ariaLabel = `${summary.plainText} · ${toggleHint}`;
  const midsAttr = group.messageIds.length > 0 ? group.messageIds.join(' ') : undefined;

  return (
    <>
      {stampLabel ? <div className="stamp">{stampLabel}</div> : null}
      <div
        className={`msg bot bg-activity-row${freshClass}${expanded ? ' is-expanded' : ''}${summary.hasFailed ? ' has-failed' : ''}`}
        data-mids={midsAttr}
        data-bg-group={group.key}
        data-testid="chat.bgActivity.row"
      >
        <div className="bg-activity-card">
          <button
            type="button"
            className="bg-activity-bar"
            aria-expanded={expanded}
            aria-label={ariaLabel}
            title={toggleHint}
            data-testid="chat.bgActivity.toggle"
            onClick={() => onToggleGroup(group.key)}
          >
            <svg
              className="bg-activity-chev"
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
            {summary.hasActiveRunning ? (
              <span className="bg-activity-run-dot" aria-hidden="true" />
            ) : null}
            <span className="bg-activity-title">{summary.title}</span>
            {hostBadges.map((hb) => (
              <span key={hb.full} className="host-badge" title={hb.full}>
                {hb.label}
              </span>
            ))}
            {summary.neutralParts.length > 0 ? (
              <span className="bg-activity-meta">
                {` · ${summary.neutralParts.join(' · ')}`}
              </span>
            ) : null}
            {summary.failedLabel ? (
              <>
                <span className="bg-activity-sep" aria-hidden="true">·</span>
                <span className="bg-activity-failed" data-testid="chat.bgActivity.failedAlert">
                  <span className="bg-activity-failed-dot" aria-hidden="true" />
                  <span>{summary.failedLabel}</span>
                </span>
              </>
            ) : null}
          </button>
          {expanded ? (
            <div className="bg-activity-body" data-testid="chat.bgActivity.body">
              {group.items.map(({ item }) => {
                if (item.kind === 'live_task') {
                  return (
                    <div key={item.key} className="msg bot stage-jump-row">
                      <Suspense fallback={null}>
                        <SubBotCard
                          botId={activeBotId}
                          bots={bots}
                          task={item.task}
                          tasks={EMPTY_TASKS}
                          takeovers={takeovers}
                          desktopTargets={desktopTargets}
                          nodes={nodes}
                          selfDeviceName={selfDeviceName}
                          liveTool={taskToolMap[item.task.id] || ''}
                          lang={lang}
                          onOpenDesktopTarget={onOpenDesktopTarget}
                          onInspectTask={onInspectTask}
                          onInspectRipple={onInspectRipple}
                        />
                      </Suspense>
                    </div>
                  );
                }

                const entry = item.entry;
                if (entry.kind === 'collab') {
                  const peerBot = botsById ? botsById[entry.peerId] : botById.get(entry.peerId);
                  const peerName = peerBot?.name || entry.peerId || 'Bot';
                  const collabMids = entry.items.map((it) => it.id).join(' ');
                  const collabStatus = collabStatusById.get(entry.id) ?? 'completed';
                  return (
                    <CollabRow
                      key={item.key}
                      id={entry.id}
                      activeBotId={activeBotId}
                      activeBotName={activeBotName}
                      peerId={entry.peerId}
                      peerName={peerName}
                      bots={bots}
                      items={entry.items}
                      midsAttr={collabMids}
                      status={collabStatus}
                      expanded={Boolean(expandedCollabs[entry.id])}
                      createdAt={entry.createdAt}
                      showStamp={false}
                      freshClass=""
                      canUseTerminal={canUseTerminal}
                      lang={lang}
                      onToggle={onToggleCollab}
                      onPreviewImage={onPreviewImage}
                      onPreviewTextAttachment={onPreviewTextAttachment}
                      onOpenStageRef={onOpenStageRef}
                    />
                  );
                }

                const m = entry.msg;
                const isStageRow = m.role === 'stage' && Boolean(m.stage);
                const isSubStageRow =
                  isStageRow &&
                  ((m.stage!.kind === 'task' && Boolean(m.stage!.taskId)) ||
                    (m.stage!.kind === 'ripple' && Boolean(m.stage!.rippleId)));
                const isRippleStageRow = isSubStageRow && m.stage!.kind === 'ripple';
                const stageTask = isSubStageRow && m.stage?.taskId ? taskById.get(m.stage.taskId) : undefined;
                const stageLiveTool =
                  !isRippleStageRow &&
                  isSubStageRow &&
                  m.stage?.taskId &&
                  stageTask &&
                  isSubBotRunning(stageTask.status)
                    ? taskToolMap[m.stage.taskId] || ''
                    : undefined;

                return (
                  <MessageRow
                    key={item.key}
                    msg={m}
                    showStamp={false}
                    freshClass=""
                    activeBotId={activeBotId}
                    activeBotName={activeBotName}
                    activeBotColor={activeBotColor}
                    resolvedUiMode={resolvedUiMode}
                    canUseTerminal={canUseTerminal}
                    lang={lang}
                    isReplyOpen={false}
                    onToggleReply={onToggleReply}
                    onPreviewImage={onPreviewImage}
                    onPreviewTextAttachment={onPreviewTextAttachment}
                    onOpenStageRef={onOpenStageRef}
                    onOpenDesktopTarget={isSubStageRow ? onOpenDesktopTarget : undefined}
                    bots={isSubStageRow ? bots : undefined}
                    stageTask={stageTask}
                    stageRipple={
                      isSubStageRow && m.stage?.rippleId ? rippleById.get(m.stage.rippleId) : undefined
                    }
                    tasks={isRippleStageRow ? tasks : undefined}
                    takeovers={isSubStageRow ? takeovers : undefined}
                    desktopTargets={isSubStageRow ? desktopTargets : undefined}
                    nodes={isSubStageRow ? nodes : undefined}
                    selfDeviceName={isSubStageRow ? selfDeviceName : undefined}
                    taskToolMap={isRippleStageRow ? taskToolMap : undefined}
                    stageLiveTool={stageLiveTool}
                    onInspectTask={onInspectTask}
                    onInspectRipple={isSubStageRow ? onInspectRipple : undefined}
                    onCloseRipple={isSubStageRow ? onCloseRipple : undefined}
                  />
                );
              })}
            </div>
          ) : null}
        </div>
      </div>
    </>
  );
};

export const BackgroundActivityRow = React.memo(BackgroundActivityRowInner);
