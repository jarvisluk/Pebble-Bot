import React, { useMemo } from 'react';
import type { BotStatus, BotTask, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import { blockedTasksForDock, subBotAvatarSeed, subBotLabel } from '../../lib/tasks';
import { BotAvatar } from '../BotAvatar';

interface TaskStripProps {
  bots?: BotStatus[];
  tasks: BotTask[];
  lang: ResolvedLang;
  onInspectTask: (taskId: string) => void;
}

export const TaskStrip: React.FC<TaskStripProps> = ({
  bots = [],
  tasks,
  lang,
  onInspectTask,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const blocked = useMemo(() => blockedTasksForDock(tasks), [tasks]);
  if (blocked.length === 0) return null;

  const top = blocked[0];
  const topLabel = subBotLabel(top);
  const statusKey = `taskStatus_${top.status}`;
  const statusLabel = translate(lang, statusKey) === statusKey ? top.status : t(statusKey);
  const summaryText =
    blocked.length === 1
      ? t('subBotNeedAttentionSingle', { name: topLabel, status: statusLabel })
      : t('subBotNeedAttentionMulti', { n: blocked.length, name: topLabel });

  return (
    <div className="task-strip-wrap">
      <div className="task-blocker-dock" role="region" aria-label={t('tasksActivityTitle')}>
        <div className="task-blocker-main">
          <span className="task-dot pulse warn" aria-hidden="true" />
          <BotAvatar
            id={subBotAvatarSeed(top)}
            bots={bots}
            busy={false}
            subBot
            parentBotId={top.botId}
            className="task-strip-av"
          />
          <span className="task-blocker-txt">{summaryText}</span>
        </div>
        <button
          type="button"
          className="task-blocker-act"
          onClick={() => onInspectTask(top.id)}
        >
          {t('subBotHandleAction')}
        </button>
      </div>
    </div>
  );
};
