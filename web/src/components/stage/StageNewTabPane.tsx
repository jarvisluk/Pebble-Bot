import React, { useMemo, useState } from 'react';
import type { BotTask, NodeInfo, ResolvedLang, Ripple, StageKind } from '../../types';
import { translate } from '../../lib/i18n';
import {
  formatTaskPlacement,
  isRippleActive,
  isTaskActive,
  resolveRemoteDeviceName,
  taskDisplayTitle,
  taskStatusTone,
} from '../../lib/tasks';
import { StageIcon } from './StageIcon';

interface StageNewTabPaneProps {
  canUseFiles: boolean;
  canUseTerminal?: boolean;
  tasks: BotTask[];
  ripples?: Ripple[];
  nodes: NodeInfo[];
  lang: ResolvedLang;
  onOpenTerminal?: () => void;
  onOpenFiles: () => void;
  onOpenAllScreens: () => void;
  onOpenDesktop: (target?: string, label?: string) => void;
  onOpenTask: (task: BotTask) => void;
  onOpenRipple?: (ripple: Ripple) => void;
}

interface LauncherItem {
  id: string;
  kind: StageKind;
  title: string;
  desc: string;
  onClick: () => void;
}

export const StageNewTabPane: React.FC<StageNewTabPaneProps> = ({
  canUseFiles,
  canUseTerminal = false,
  tasks,
  ripples = [],
  nodes,
  lang,
  onOpenTerminal,
  onOpenFiles,
  onOpenAllScreens,
  onOpenDesktop,
  onOpenTask,
  onOpenRipple,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [showingSubBots, setShowingSubBots] = useState(false);

  const orderedTasks = useMemo(
    () => [...tasks.filter((tk) => isTaskActive(tk.status)), ...tasks.filter((tk) => !isTaskActive(tk.status))],
    [tasks]
  );
  const orderedRipples = useMemo(
    () => [...ripples.filter((rp) => isRippleActive(rp.status)), ...ripples.filter((rp) => !isRippleActive(rp.status))],
    [ripples]
  );
  const totalSubBots = orderedTasks.length + (onOpenRipple ? orderedRipples.length : 0);
  const activeSubBots =
    orderedTasks.filter((tk) => isTaskActive(tk.status)).length +
    (onOpenRipple ? orderedRipples.filter((rp) => isRippleActive(rp.status)).length : 0);
  const subBotsSummary =
    totalSubBots === 0
      ? t('stageSubBotsTabDesc')
      : activeSubBots > 0
        ? t('stageSubBotsActiveSummary', { active: activeSubBots, total: totalSubBots })
        : t('stageSubBotsSummary', { total: totalSubBots });

  const items: LauncherItem[] = [];
  if (canUseTerminal && onOpenTerminal) {
    items.push({
      id: 'terminal',
      kind: 'terminal',
      title: t('stageTerminalTab'),
      desc: t('stageTerminalTabDesc'),
      onClick: onOpenTerminal,
    });
  }
  items.push({
    id: 'desktop_grid',
    kind: 'desktop_grid',
    title: t('stageAllScreens'),
    desc: t('stageAllScreensDesc'),
    onClick: onOpenAllScreens,
  });
  if (canUseFiles) {
    items.push({
      id: 'files',
      kind: 'files',
      title: t('workspaceFiles'),
      desc: t('stageFilesTabDesc'),
      onClick: onOpenFiles,
    });
  }
  items.push({
    id: 'desktop',
    kind: 'desktop',
    title: t('remoteDesktop'),
    desc: t('stageDesktopTabDesc'),
    onClick: () => onOpenDesktop(),
  });
  if (totalSubBots > 0) {
    items.push({
      id: 'sub_bots',
      kind: 'task',
      title: t('stageTasksSection'),
      desc: subBotsSummary,
      onClick: () => setShowingSubBots(true),
    });
  }

  const onlineDesktopNodes = useMemo(
    () => nodes.filter((n) => n.connected && (n.permissions || []).includes('desktop')),
    [nodes]
  );

  return (
    <div className="stage-new-pane">
      <div className="stage-new-inner">
        {!showingSubBots ? (
          <>
            <div className="stage-new-hd">
              <h2>{t('stageNewTab')}</h2>
              <p>{t('stageNewTabSubtitle')}</p>
            </div>
            <div className="stage-launcher-list">
              {items.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  className="stage-launcher-row"
                  onClick={item.onClick}
                >
                  <span className="stage-launcher-ico">
                    <StageIcon kind={item.kind} />
                  </span>
                  <span className="stage-launcher-main">
                    <span className="stage-launcher-title">{item.title}</span>
                    <span className="stage-launcher-desc">{item.desc}</span>
                  </span>
                  <span className="stage-launcher-chev">
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <path d="m9 18 6-6-6-6" />
                    </svg>
                  </span>
                </button>
              ))}
            </div>

            {onlineDesktopNodes.length > 0 && (
              <div className="stage-new-tasks">
                <div className="stage-new-sec">
                  <span>{t('stageOnlineScreens')}</span>
                  <span className="stage-new-sec-cnt">{onlineDesktopNodes.length}</span>
                </div>
                <div className="stage-launcher-list">
                  {onlineDesktopNodes.map((n) => (
                    <button
                      key={n.id}
                      type="button"
                      className="stage-launcher-row"
                      onClick={() => onOpenDesktop(n.id, n.name || n.id)}
                    >
                      <span className="stage-launcher-ico">
                        <StageIcon kind="desktop" />
                      </span>
                      <span className="stage-launcher-main">
                        <span className="stage-launcher-title">{n.name || n.id}</span>
                        <span className="stage-launcher-desc">
                          {[n.os, n.arch].filter(Boolean).join(' · ') || n.id}
                        </span>
                      </span>
                      <span className="stage-launcher-chev">
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                          <path d="m9 18 6-6-6-6" />
                        </svg>
                      </span>
                    </button>
                  ))}
                </div>
              </div>
            )}
          </>
        ) : (
          <>
            <div className="stage-subbots-hd">
              <button
                type="button"
                className="stage-subbots-back"
                onClick={() => setShowingSubBots(false)}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="m15 18-6-6 6-6" />
                </svg>
                <span>{t('stageNewTab')}</span>
              </button>
              <div className="stage-new-sec">
                <h2>{t('stageTasksSection')}</h2>
                <span className="stage-new-sec-cnt">{totalSubBots}</span>
              </div>
            </div>

            {totalSubBots === 0 && (
              <p className="stage-subbots-empty">{t('stageSubBotsEmpty')}</p>
            )}

            {orderedRipples.length > 0 && onOpenRipple && (
              <div className="stage-new-tasks">
                <div className="stage-new-sec">
                  <span>{t('stageRipplesSection')}</span>
                  <span className="stage-new-sec-cnt">{orderedRipples.length}</span>
                </div>
                <div className="stage-launcher-list">
                  {orderedRipples.map((rp) => {
                    const live = isRippleActive(rp.status);
                    const statusKey = `rippleStatus_${rp.status}`;
                    const statusLbl =
                      translate(lang, statusKey) === statusKey ? rp.status : t(statusKey);
                    return (
                      <button
                        key={rp.id}
                        type="button"
                        className="stage-launcher-row stage-launcher-task"
                        onClick={() => onOpenRipple(rp)}
                      >
                        <span className="stage-launcher-ico">
                          <StageIcon kind="ripple" />
                        </span>
                        <span className="stage-launcher-main">
                          <span className="stage-launcher-title">{rp.title || rp.id}</span>
                          <span className="stage-launcher-desc">
                            {t('rippleStripSummary', {
                              active: rp.activeCount || 0,
                              waiting: rp.waitingCount || 0,
                              posts: rp.postCount || 0,
                            })}
                          </span>
                        </span>
                        <span className={`task-pill ${live ? 'ok' : 'busy'}`}>
                          {live && <span className="task-dot pulse" />}
                          <span>{statusLbl}</span>
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>
            )}

            {orderedTasks.length > 0 && (
              <div className="stage-new-tasks">
                {orderedRipples.length > 0 && onOpenRipple && (
                  <div className="stage-new-sec">
                    <span>{t('stageTasksSection')}</span>
                    <span className="stage-new-sec-cnt">{orderedTasks.length}</span>
                  </div>
                )}
                <div className="stage-launcher-list">
                  {orderedTasks.map((task) => {
                    const active = isTaskActive(task.status);
                    const tone = taskStatusTone(task.status);
                    const remoteName = resolveRemoteDeviceName(task.deviceId, nodes);
                    const placement = formatTaskPlacement(task, nodes, t);
                    const statusKey = `taskStatus_${task.status}`;
                    const statusLbl =
                      translate(lang, statusKey) === statusKey ? task.status : t(statusKey);
                    const descParts = placement
                      ? placement.isSplit
                        ? [placement.summary, placement.modeLabel, task.harness, statusLbl]
                        : [
                            placement.mode === 'remote_same_peer' ? placement.targetDeviceLabel : '',
                            placement.modeLabel,
                            task.harness,
                            statusLbl,
                          ]
                      : [remoteName || t('taskLocalDevice'), task.harness, statusLbl];
                    return (
                      <button
                        key={task.id}
                        type="button"
                        className="stage-launcher-row stage-launcher-task"
                        onClick={() => onOpenTask(task)}
                      >
                        <span className="stage-launcher-ico">
                          <StageIcon kind="task" />
                        </span>
                        <span className="stage-launcher-main">
                          <span className="stage-launcher-title">{taskDisplayTitle(task)}</span>
                          <span className="stage-launcher-desc" title={placement?.reason}>
                            {descParts.filter(Boolean).join(' · ')}
                          </span>
                        </span>
                        <span className={`task-pill ${tone}`}>
                          {active && <span className="task-dot pulse" />}
                          <span>{statusLbl}</span>
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
};
