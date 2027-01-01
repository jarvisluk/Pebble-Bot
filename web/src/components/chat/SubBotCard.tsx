import '../../styles/features/tasks.css';
import React, { useState } from 'react';
import type { BotStatus, BotTask, DesktopTarget, NodeInfo, ResolvedLang, Ripple, StageRef, TakeoverRequest } from '../../types';
import { formatPermissionClampBadgeText, parsePermissionClampPayload } from '../../lib/permissionClamp';
import { formatTaskStatusReason } from '../../lib/taskLocalizedNotice';
import { translate } from '../../lib/i18n';
import { pebbleMoodFor } from '../../lib/pebbleAvatar';
import { formatDurationMs } from '../../lib/theme';
import {
  effectiveTaskStatusKey,
  effectiveTaskStatusTone,
  findTaskTakeover,
  formatTaskCurrentAction,
  formatTaskProgressAgo,
  isMemberWaitingOnDeps,
  isRippleActive,
  isRippleIdle,
  isSubBotBlocked,
  isSubBotRunning,
  isTaskPendingSummary,
  isTaskStalled,
  isTaskTerminal,
  resolveTakeoverDeviceName,
  resolveTakeoverTarget,
  resolveTaskHostBadge,
  subBotAvatarSeed,
  subBotLabel,
} from '../../lib/tasks';
import { BotAvatar } from '../BotAvatar';
import { StageIcon } from '../stage/StageIcon';

interface SubBotCardProps {
  botId: string;
  bots: BotStatus[];
  stageRef?: StageRef;
  task?: BotTask;
  ripple?: Ripple;
  tasks: BotTask[];
  takeovers?: TakeoverRequest[];
  desktopTargets?: DesktopTarget[];
  nodes?: NodeInfo[];
  selfDeviceName?: string;
  taskToolMap?: Record<string, string>;
  liveTool?: string;
  lang: ResolvedLang;
  onOpenStageRef?: (ref: StageRef) => void;
  onInspectTask?: (taskId: string) => void;
  onInspectRipple?: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
  onOpenDesktopTarget?: (target: string, botId?: string) => void;
}

const EMPTY_TOOL_MAP: Record<string, string> = {};

const L1StatusIcon: React.FC<{ tone: 'ok' | 'bad' | 'neu' }> = ({ tone }) => {
  if (tone === 'ok') {
    return (
      <span className="sub-l1-ico is-ok" aria-hidden="true">
        <svg viewBox="0 0 16 16" fill="none">
          <path d="M3.2 8.4 6.5 11.7 12.8 4.6" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </span>
    );
  }
  if (tone === 'bad') {
    return (
      <span className="sub-l1-ico is-bad" aria-hidden="true">
        <svg viewBox="0 0 16 16" fill="none">
          <path d="M4.5 4.5 11.5 11.5M11.5 4.5 4.5 11.5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
        </svg>
      </span>
    );
  }
  return (
    <span className="sub-l1-ico is-neu" aria-hidden="true">
      <svg viewBox="0 0 16 16" fill="none">
        <path d="M3.5 8h9" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
      </svg>
    </span>
  );
};

const SubBotCardInner: React.FC<SubBotCardProps> = ({
  botId,
  bots,
  stageRef,
  task,
  ripple,
  tasks,
  takeovers,
  desktopTargets,
  nodes,
  selfDeviceName,
  taskToolMap = EMPTY_TOOL_MAP,
  liveTool: liveToolProp,
  lang,
  onOpenStageRef,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
  onOpenDesktopTarget,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [closing, setClosing] = useState(false);
  const isRippleKind = Boolean(ripple || stageRef?.kind === 'ripple');

  if (isRippleKind) {
    const rippleId = ripple?.id || stageRef?.rippleId || '';
    const members: BotTask[] = [];
    if (rippleId) {
      for (let i = 0; i < tasks.length; i += 1) {
        if (tasks[i].rippleId === rippleId) members.push(tasks[i]);
      }
    }
    const effectiveMembers = members.length > 0 ? members : ripple?.members || [];
    const title = (ripple?.title || stageRef?.title || rippleId || t('stageRippleTab')).trim();
    const status = ripple?.status || 'active';
    const active = isRippleActive(status);
    const idle = ripple ? isRippleIdle(ripple, tasks) : false;
    const runningMembers: BotTask[] = [];
    const blockedMembers: BotTask[] = [];
    for (let i = 0; i < effectiveMembers.length; i += 1) {
      const mem = effectiveMembers[i];
      if (isSubBotBlocked(mem.status, mem.stalledAt)) blockedMembers.push(mem);
      else if (isSubBotRunning(mem.status)) runningMembers.push(mem);
    }

    const openRipple = () => {
      if (stageRef && onOpenStageRef) {
        onOpenStageRef(stageRef);
      } else if (rippleId) {
        onInspectRipple?.(rippleId);
      }
    };

    // Completed / closed / cancelled Ripple automatically demotes to L1 frameless light row.
    if (!active) {
      const sKey = `rippleStatus_${status}`;
      const statusLabel = translate(lang, sKey) === sKey ? status : t(sKey);
      const l1Tone: 'ok' | 'bad' | 'neu' = status === 'failed' ? 'bad' : status === 'completed' ? 'ok' : 'neu';
      const metaParts: string[] = [];
      if (effectiveMembers.length > 0) {
        metaParts.push(t('subBotCountBadge', { n: effectiveMembers.length }));
      } else if (stageRef?.subtitle) {
        metaParts.push(stageRef.subtitle);
      }
      if (status !== 'completed' && statusLabel) {
        metaParts.push(statusLabel);
      }
      return (
        <div className="sub-card is-l1" data-tier="L1">
          <button type="button" className="sub-card-main sub-l1-main" onClick={openRipple}>
            <L1StatusIcon tone={l1Tone} />
            <span className="sub-l1-text">
              <span className="sub-l1-title">{title}</span>
              {metaParts.length > 0 && <span className="sub-l1-meta">{` · ${metaParts.join(' · ')}`}</span>}
            </span>
            <span className="sub-card-open">{t('stageOpenAction')} ›</span>
          </button>
        </div>
      );
    }

    let toneClass = '';
    let statusTone: 'ok' | 'busy' | 'neu' = 'ok';
    let statusText = '';
    let showPulse = false;
    if (blockedMembers.length > 0) {
      statusText = t('subBotBlockedCount', { n: blockedMembers.length });
      statusTone = 'busy';
      toneClass = 'is-warn';
      showPulse = true;
    } else if (runningMembers.length > 0) {
      statusText = t('subBotRunningCount', { n: runningMembers.length });
      statusTone = 'ok';
      toneClass = '';
      showPulse = true;
    } else if (idle) {
      statusText = t('subBotIdleBadge');
      statusTone = 'neu';
      toneClass = '';
    } else {
      const sKey = `rippleStatus_${status}`;
      statusText = translate(lang, sKey) === sKey ? status : t(sKey);
      statusTone = 'ok';
      toneClass = '';
    }

    const detailParts: string[] = [];
    const firstBlocked = blockedMembers[0];
    const rippleTakeover = firstBlocked?.status === 'waiting_takeover' ? findTaskTakeover(firstBlocked, takeovers) : null;
    const rippleTakeoverTarget = firstBlocked?.status === 'waiting_takeover' ? resolveTakeoverTarget(rippleTakeover, firstBlocked) : '';
    const rippleTakeoverDevice = firstBlocked?.status === 'waiting_takeover'
      ? resolveTakeoverDeviceName(rippleTakeover, firstBlocked, desktopTargets, nodes, selfDeviceName)
      : '';
    const showRippleTakeoverBtn = Boolean(active && firstBlocked?.status === 'waiting_takeover' && onOpenDesktopTarget);

    if (blockedMembers.length > 0) {
      const first = blockedMembers[0];
      const sKey = `taskStatus_${first.status}`;
      const sLbl = translate(lang, sKey) === sKey ? first.status : t(sKey);
      detailParts.push(rippleTakeoverDevice ? `${subBotLabel(first)} · ${sLbl} · ${rippleTakeoverDevice}` : `${subBotLabel(first)} · ${sLbl}`);
    } else if (runningMembers.length > 0) {
      for (const m of runningMembers.slice(0, 2)) {
        const tool = taskToolMap[m.id] || '';
        detailParts.push(tool ? `${subBotLabel(m)} · ${tool}` : subBotLabel(m));
      }
    } else if (idle && effectiveMembers.length > 0) {
      detailParts.push(t('subBotIdleMembersHint', { n: effectiveMembers.length }));
    } else if (effectiveMembers.length > 0) {
      detailParts.push(t('subBotCountBadge', { n: effectiveMembers.length }));
    } else if (stageRef?.subtitle) {
      detailParts.push(stageRef.subtitle);
    }

    const avatarMembers = (runningMembers.length > 0 ? runningMembers : effectiveMembers).slice(0, 3);
    return (
      <div className={`sub-card is-l3 ${toneClass}`.trim()} data-tier="L3">
        <button type="button" className="sub-card-main" onClick={openRipple}>
          {avatarMembers.length > 0 ? (
            <span className="sub-card-avatars" aria-hidden="true">
              {avatarMembers.map((m) => (
                <BotAvatar
                  key={m.id}
                  id={subBotAvatarSeed(m)}
                  bots={bots}
                  busy={isSubBotRunning(m.status) && !isTaskStalled(m)}
                  mood={isSubBotBlocked(m.status, m.stalledAt) ? 'wait' : isSubBotRunning(m.status) ? pebbleMoodFor(taskToolMap[m.id], '', false) : ''}
                  subBot
                  parentBotId={botId}
                  className="sub-card-av"
                />
              ))}
            </span>
          ) : (
            <span className="sub-card-ico" aria-hidden="true">
              <StageIcon kind="ripple" />
            </span>
          )}
          <span className="sub-card-info">
            <span className="sub-card-top">
              <span className="sub-card-title">{title}</span>
            </span>
            <span className="sub-card-sub">
              <span className={`sub-card-status is-${statusTone}`}>
                {showPulse && <span className={`sub-pulse-dot${statusTone === 'busy' ? ' is-warn' : ''}`} aria-hidden="true" />}
                <span>{statusText}</span>
              </span>
              {detailParts.length > 0 && <span className="sub-card-meta">{`· ${detailParts.join(' · ')}`}</span>}
            </span>
          </span>
          {!(idle && rippleId && onCloseRipple) && !showRippleTakeoverBtn && (
            <span className="sub-card-open">{blockedMembers.length > 0 ? t('subBotHandleAction') : t('stageOpenAction')} ›</span>
          )}
        </button>
        {showRippleTakeoverBtn && firstBlocked && (
          <button
            type="button"
            className="sub-card-takeover-btn"
            onClick={() => onOpenDesktopTarget?.(rippleTakeoverTarget, firstBlocked.botId || botId)}
          >
            {t('subBotHandleAction')}
          </button>
        )}
        {idle && rippleId && onCloseRipple && (
          <button
            type="button"
            className="sub-card-end-btn"
            disabled={closing}
            onClick={async () => {
              if (closing) return;
              setClosing(true);
              try {
                await onCloseRipple(rippleId);
              } finally {
                setClosing(false);
              }
            }}
          >
            {t('subBotEndAction')}
          </button>
        )}
      </div>
    );
  }

  const taskId = task?.id || stageRef?.taskId || '';
  const status = task?.status || stageRef?.subtitle || 'completed';
  const stalled = isTaskStalled(task);
  const pendingSummary = isTaskPendingSummary(task);
  const running = isSubBotRunning(status);
  const blocked = isSubBotBlocked(status, task?.stalledAt);
  const terminal = isTaskTerminal(status);
  const tone = task ? effectiveTaskStatusTone(task) : effectiveTaskStatusTone({ status });
  const statusKey = task ? effectiveTaskStatusKey(task) : `taskStatus_${status}`;
  const statusLabel = translate(lang, statusKey) === statusKey ? status : t(statusKey);
  const title = task ? subBotLabel(task) : (stageRef?.title || taskId || t('stageTaskTab')).trim();
  const liveTool = running && taskId ? (liveToolProp ?? taskToolMap[taskId] ?? '') : '';
  const curAction = formatTaskCurrentAction(liveTool || task?.currentAction, t);
  const progressAgo = status === 'running' ? formatTaskProgressAgo(task?.lastProgressAt || task?.startedAt || task?.createdAt, Date.now(), t) : '';
  const dur = task?.durationMs ? formatDurationMs(task.durationMs) : '';
  const taskTakeover = status === 'waiting_takeover'
    ? findTaskTakeover(task ?? (taskId ? { id: taskId, botId, status } : null), takeovers)
    : null;
  const taskTakeoverTarget = status === 'waiting_takeover' ? resolveTakeoverTarget(taskTakeover, task) : '';
  const taskTakeoverDevice = status === 'waiting_takeover'
    ? resolveTakeoverDeviceName(taskTakeover, task, desktopTargets, nodes, selfDeviceName)
    : '';
  const showDirectTakeoverBtn = status === 'waiting_takeover' && Boolean(onOpenDesktopTarget);
  const clampInfo = parsePermissionClampPayload(task?.permissionClamp);
  const hostBadge = resolveTaskHostBadge(task, nodes, selfDeviceName);

  const metaParts: string[] = [];
  if (status === 'queued') {
    if (isMemberWaitingOnDeps(task) || (task?.dependsOn && task.dependsOn.length > 0)) metaParts.push(t('taskActionWaitingDeps'));
    if (task?.harness) metaParts.push(task.harness);
  } else if (status === 'running') {
    if (curAction) metaParts.push(curAction);
    if (progressAgo) metaParts.push(progressAgo);
    if (task?.recoveryState === 'auto_resumed') metaParts.push(t('taskResumedAfterRestart'));
    if (metaParts.length === 0) metaParts.push(t('processing'));
  } else if (status === 'waiting_confirm') {
    metaParts.push(formatTaskStatusReason(task, t, task?.recoverySummary) || t('taskRecoveryConfirmBanner'));
  } else if (status === 'paused_offline') {
    metaParts.push(formatTaskStatusReason(task, t, task?.recoverySummary) || t('taskRecoveryOfflineBanner'));
  } else if (status === 'waiting' && curAction) {
    metaParts.push(curAction);
    if (task?.harness) metaParts.push(task.harness);
  } else if ((status === 'failed' || status === 'cancelled') && (task?.statusReason || task?.error)) {
    metaParts.push(formatTaskStatusReason(task, t, task.recoveryState === 'device_offline' && task.recoverySummary ? task.recoverySummary : task.error?.trim()));
  } else {
    if (task?.recoveryState === 'auto_resumed') metaParts.push(t('taskResumedAfterRestart'));
    if (task?.harness) metaParts.push(task.harness);
    if (dur) metaParts.push(dur);
  }
  if (status === 'waiting_takeover' && taskTakeoverDevice) {
    metaParts.push(taskTakeoverDevice);
  }
  if (clampInfo) {
    metaParts.push(formatPermissionClampBadgeText(clampInfo, t));
  }

  const actionLabel = blocked || stalled ? t('subBotHandleAction') : status === 'failed' ? t('subBotViewLogs') : t('stageOpenAction');
  const openTask = () => {
    if (stageRef && onOpenStageRef) {
      onOpenStageRef(stageRef);
    } else if (taskId) {
      onInspectTask?.(taskId);
    }
  };

  // Terminal subtask automatically demotes to L1 frameless light inline row.
  if (terminal && !blocked && !stalled && !pendingSummary) {
    const l1Tone: 'ok' | 'bad' | 'neu' = status === 'failed' ? 'bad' : status === 'completed' ? 'ok' : 'neu';
    const l1Meta: string[] = [];
    if (status !== 'completed' && statusLabel) l1Meta.push(statusLabel);
    for (const part of metaParts) l1Meta.push(part);
    return (
      <div className="sub-card is-l1" data-tier="L1">
        <button type="button" className="sub-card-main sub-l1-main" onClick={openTask}>
          <L1StatusIcon tone={l1Tone} />
          <span className="sub-l1-text">
            <span className="sub-l1-title">{title}</span>
            {l1Meta.length > 0 && <span className="sub-l1-meta">{` · ${l1Meta.join(' · ')}`}</span>}
          </span>
          {hostBadge && <span className="host-badge" title={hostBadge.full}>{hostBadge.label}</span>}
          <span className="sub-card-open">{actionLabel} ›</span>
        </button>
      </div>
    );
  }

  const cardToneClass = blocked || stalled ? 'is-warn' : status === 'failed' ? 'is-bad' : '';
  const showDot = running || blocked || pendingSummary;
  return (
    <div className={`sub-card is-l3 ${cardToneClass}`.trim()} data-tier="L3">
      <button type="button" className="sub-card-main" onClick={openTask}>
        <BotAvatar
          id={task ? subBotAvatarSeed(task) : `${botId}:${taskId}`}
          bots={bots}
          busy={running && !stalled}
          mood={blocked || stalled ? 'wait' : running ? pebbleMoodFor(liveTool, '', false) : ''}
          subBot
          parentBotId={botId}
          className="sub-card-av"
        />
        <span className="sub-card-info">
          <span className="sub-card-top">
            <span className="sub-card-title">{title}</span>
            {hostBadge && <span className="host-badge" title={hostBadge.full}>{hostBadge.label}</span>}
          </span>
          <span className="sub-card-sub">
            <span className={`sub-card-status is-${tone}`}>
              {showDot && (
                <span
                  className={`sub-pulse-dot${running || blocked ? ' is-pulse' : ''}${blocked || stalled ? ' is-warn' : ''}`}
                  aria-hidden="true"
                />
              )}
              <span>{statusLabel}</span>
            </span>
            {metaParts.length > 0 && <span className="sub-card-meta">{`· ${metaParts.join(' · ')}`}</span>}
          </span>
        </span>
        {!showDirectTakeoverBtn && <span className="sub-card-open">{actionLabel} ›</span>}
      </button>
      {showDirectTakeoverBtn && (
        <button
          type="button"
          className="sub-card-takeover-btn"
          onClick={() => onOpenDesktopTarget?.(taskTakeoverTarget, task?.botId || botId)}
        >
          {t('subBotHandleAction')}
        </button>
      )}
    </div>
  );
};

export const SubBotCard = React.memo(SubBotCardInner);
