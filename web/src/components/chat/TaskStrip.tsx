import React, { useEffect, useMemo, useState } from 'react';
import type { BotStatus, BotTask, NodeInfo, ResolvedLang, Ripple } from '../../types';
import { translate } from '../../lib/i18n';
import { formatDurationMs } from '../../lib/theme';
import {
  formatTaskPlacement,
  isRippleActive,
  isSubBotRunning,
  isTaskActive,
  resolveRemoteDeviceName,
  stripTasksWithRecent,
  subBotAvatarSeed,
  subBotLabel,
  taskElapsedMs,
  taskStatusTone,
} from '../../lib/tasks';
import { BotAvatar } from '../BotAvatar';
import { StageIcon } from '../stage/StageIcon';

interface TaskStripProps {
  bots?: BotStatus[];
  tasks: BotTask[];
  ripples?: Ripple[];
  taskToolMap: Record<string, string>;
  nodes: NodeInfo[];
  lang: ResolvedLang;
  onInspectTask: (taskId: string) => void;
  onInspectRipple?: (rippleId: string) => void;
}

export const TaskStrip: React.FC<TaskStripProps> = ({
  bots = [],
  tasks,
  ripples = [],
  taskToolMap,
  nodes,
  lang,
  onInspectTask,
  onInspectRipple,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [expanded, setExpanded] = useState(false);
  const [dismissedIds, setDismissedIds] = useState<Set<string>>(() => new Set());
  const [nowMs, setNowMs] = useState(() => Date.now());

  const dismissTask = (taskId: string) => {
    setDismissedIds((prev) => {
      if (prev.has(taskId)) return prev;
      const next = new Set(prev);
      next.add(taskId);
      return next;
    });
  };

  const activeRipples = useMemo(
    () => ripples.filter((r) => isRippleActive(r.status)).slice(0, 3),
    [ripples]
  );
  const activeRippleIds = useMemo(
    () => new Set(activeRipples.map((r) => r.id)),
    [activeRipples]
  );
  const standaloneActiveTasks = useMemo(
    () =>
      stripTasksWithRecent(
        tasks.filter((tk) => !tk.rippleId || !activeRippleIds.has(tk.rippleId)),
        dismissedIds,
        6,
        nowMs
      ),
    [tasks, activeRippleIds, dismissedIds, nowMs]
  );

  useEffect(() => {
    if (standaloneActiveTasks.length === 0 && activeRipples.length === 0) return;
    setNowMs(Date.now());
    const id = window.setInterval(() => {
      if (!document.hidden) setNowMs(Date.now());
    }, 1000);
    const onVisibility = () => {
      if (!document.hidden) setNowMs(Date.now());
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [standaloneActiveTasks.length, activeRipples.length]);

  if (standaloneActiveTasks.length === 0 && activeRipples.length === 0) return null;

  const showSummary = standaloneActiveTasks.length >= 2;
  const showList = !showSummary || expanded;

  return (
    <div className="task-strip-wrap">
      <div className="task-strip" role="region" aria-label={t('tasksActivityTitle')}>
        {activeRipples.map((rp) => {
          const statusKey = `rippleStatus_${rp.status}`;
          const statusLabel = translate(lang, statusKey) === statusKey ? rp.status : t(statusKey);
          const latestExcerpt = (rp.latestPost?.body || '').replace(/\s+/g, ' ').trim();
          return (
            <div key={rp.id} className="task-card-wrap ripple-strip-row">
              <button
                type="button"
                className="task-card"
                onClick={() => onInspectRipple?.(rp.id)}
              >
                <span className="ripple-strip-ico">
                  <StageIcon kind="ripple" />
                </span>
                <div className="task-card-main">
                  <div className="task-card-top">
                    <span className="task-card-title">{rp.title || rp.id}</span>
                    <span className="task-pill ok">
                      {(rp.activeCount || 0) > 0 && <span className="task-dot pulse" />}
                      <span>{statusLabel}</span>
                    </span>
                  </div>
                  <div className="task-card-meta">
                    <span>
                      {t('rippleStripSummary', {
                        active: rp.activeCount || 0,
                        waiting: rp.waitingCount || 0,
                        posts: rp.postCount || 0,
                      })}
                    </span>
                    {latestExcerpt && (
                      <span className="ripple-strip-excerpt">
                        {rp.latestPost?.authorAlias ? `@${rp.latestPost.authorAlias}: ` : ''}
                        {latestExcerpt.length > 72 ? `${latestExcerpt.slice(0, 69)}…` : latestExcerpt}
                      </span>
                    )}
                  </div>
                </div>
                <span className="ripple-strip-open">{t('rippleOpenBoard')}</span>
              </button>
            </div>
          );
        })}

        {standaloneActiveTasks.length > 0 && showSummary && (
          <div className="task-strip-hd">
            <button
              type="button"
              className="task-strip-summary"
              onClick={() => setExpanded((v) => !v)}
            >
              <span className="task-dot pulse" />
              <span>{t('taskStripActiveOnly', { active: standaloneActiveTasks.length })}</span>
            </button>
            <button
              type="button"
              className="task-strip-toggle"
              aria-expanded={expanded}
              onClick={() => setExpanded((v) => !v)}
            >
              <span>{expanded ? t('taskStripCollapse') : t('taskStripExpand')}</span>
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
                <path d="m6 9 6 6 6-6" />
              </svg>
            </button>
          </div>
        )}

        {standaloneActiveTasks.length > 0 && showList && (
          <div className="task-strip-list">
            {standaloneActiveTasks.map((task) => {
              const tone = taskStatusTone(task.status);
              const remoteName = resolveRemoteDeviceName(task.deviceId, nodes);
              const placement = formatTaskPlacement(task, nodes, t);
              const liveTool = taskToolMap[task.id] || '';
              const elapsed = formatDurationMs(taskElapsedMs(task, nowMs));
              const statusKey = `taskStatus_${task.status}`;
              const statusLabel = translate(lang, statusKey) === statusKey ? task.status : t(statusKey);

              const isActive = isTaskActive(task.status);
              return (
                <div key={task.id} className="task-card-wrap">
                  <button
                    type="button"
                    className="task-card"
                    onClick={() => {
                      if (!isActive) dismissTask(task.id);
                      onInspectTask(task.id);
                    }}
                  >
                    <BotAvatar
                      id={subBotAvatarSeed(task)}
                      bots={bots}
                      busy={isSubBotRunning(task.status)}
                      subBot
                      parentBotId={task.botId}
                      className="task-strip-av"
                    />
                    <div className="task-card-main">
                      <div className="task-card-top">
                        <span className="task-card-title">{subBotLabel(task)}</span>
                        {placement ? (
                          placement.isSplit ? (
                            <span className="task-pill device" title={placement.reason}>
                              {placement.summary}
                            </span>
                          ) : (
                            <>
                              {placement.mode === 'remote_same_peer' && placement.targetDeviceLabel && (
                                <span className="task-pill device">{placement.targetDeviceLabel}</span>
                              )}
                              <span className="task-pill" title={placement.reason}>
                                {placement.modeLabel}
                              </span>
                            </>
                          )
                        ) : (
                          remoteName && <span className="task-pill device">{remoteName}</span>
                        )}
                      </div>
                      <div className="task-card-meta">
                        {placement?.isSplit && (
                          <span className="task-pill">{placement.modeLabel}</span>
                        )}
                        {task.harness && <span>{task.harness}</span>}
                        {liveTool && (
                          <span className="task-card-tool">
                            {t('taskRunningTool', { tool: liveTool })}
                          </span>
                        )}
                        {elapsed && <span>{elapsed}</span>}
                      </div>
                    </div>
                    <div className="task-card-acts">
                      <span className={`task-pill ${tone}`}>
                        {isActive && <span className="task-dot pulse" />}
                        <span>{statusLabel}</span>
                      </span>
                    </div>
                  </button>
                  {!isActive && (
                    <button
                      type="button"
                      className="task-dismiss"
                      aria-label={t('close')}
                      title={t('close')}
                      onClick={() => dismissTask(task.id)}
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                        <path d="M18 6 6 18M6 6l12 12" />
                      </svg>
                    </button>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
};
