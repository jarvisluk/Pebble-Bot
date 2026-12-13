import React, { useEffect, useMemo, useState } from 'react';
import type { BotStatus, BotTask, NodeInfo, ResolvedLang, Ripple } from '../../types';
import { translate } from '../../lib/i18n';
import {
  formatTaskPlacement,
  isRippleActive,
  isSubBotRunning,
  isTaskActive,
  resolveRemoteDeviceName,
  stripTasksWithRecent,
  subBotAvatarSeed,
  subBotLabel,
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

  return (
    <div className="task-strip-wrap">
      <div className="task-strip" role="region" aria-label={t('tasksActivityTitle')}>
        {activeRipples.map((rp) => {
          const statusKey = `rippleStatus_${rp.status}`;
          const statusLabel = translate(lang, statusKey) === statusKey ? rp.status : t(statusKey);
          const total = (rp.activeCount || 0) + (rp.waitingCount || 0);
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
                <span className="task-card-title">{rp.title || rp.id}</span>
                {total > 0 && (
                  <span className="task-card-mono">
                    {rp.activeCount ? `${rp.activeCount}/${total}` : `${total}`}
                  </span>
                )}
                <span className="task-pill ok">
                  {(rp.activeCount || 0) > 0 && <span className="task-dot pulse" />}
                  <span>{statusLabel}</span>
                </span>
              </button>
            </div>
          );
        })}

        {standaloneActiveTasks.map((task) => {
          const tone = taskStatusTone(task.status);
          const remoteName = resolveRemoteDeviceName(task.deviceId, nodes);
          const placement = formatTaskPlacement(task, nodes, t);
          const liveTool = task.status === 'running' ? taskToolMap[task.id] || '' : '';
          const statusKey = `taskStatus_${task.status}`;
          const statusLabel = translate(lang, statusKey) === statusKey ? task.status : t(statusKey);
          const isActive = isTaskActive(task.status);
          const stateCls = !isActive && (task.status === 'completed' || task.status === 'failed')
            ? ` is-${task.status}`
            : '';

          return (
            <div key={task.id} className="task-card-wrap">
              <button
                type="button"
                className={`task-card${stateCls}`}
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
                {task.harness && <span className="task-card-mono">{task.harness}</span>}
                {liveTool && <span className="task-card-tool">{liveTool}</span>}
                <span className={`task-pill ${tone}`}>
                  {isActive && <span className="task-dot pulse" />}
                  <span>{statusLabel}</span>
                </span>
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
    </div>
  );
};
