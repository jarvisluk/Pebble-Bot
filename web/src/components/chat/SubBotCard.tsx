import React, { useState } from 'react';
import type { BotStatus, BotTask, ResolvedLang, Ripple, StageRef } from '../../types';
import { translate } from '../../lib/i18n';
import { formatDurationMs } from '../../lib/theme';
import {
  isRippleActive,
  isRippleIdle,
  isSubBotBlocked,
  isSubBotRunning,
  isTaskTerminal,
  subBotAvatarSeed,
  subBotLabel,
  taskStatusTone,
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
  taskToolMap: Record<string, string>;
  lang: ResolvedLang;
  onOpenStageRef?: (ref: StageRef) => void;
  onInspectTask?: (taskId: string) => void;
  onInspectRipple?: (rippleId: string) => void;
  onCloseRipple?: (rippleId: string) => void | Promise<void>;
}

export const SubBotCard: React.FC<SubBotCardProps> = ({
  botId,
  bots,
  stageRef,
  task,
  ripple,
  tasks,
  taskToolMap,
  lang,
  onOpenStageRef,
  onInspectTask,
  onInspectRipple,
  onCloseRipple,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [closing, setClosing] = useState(false);

  const isRippleKind = Boolean(ripple || stageRef?.kind === 'ripple');

  if (isRippleKind) {
    const rippleId = ripple?.id || stageRef?.rippleId || '';
    const members = rippleId
      ? tasks.filter((tk) => tk.rippleId === rippleId)
      : [];
    const effectiveMembers = members.length > 0 ? members : ripple?.members || [];
    const title = (ripple?.title || stageRef?.title || rippleId || t('stageRippleTab')).trim();
    const status = ripple?.status || 'active';
    const active = isRippleActive(status);
    const idle = ripple ? isRippleIdle(ripple, tasks) : false;

    const runningMembers = effectiveMembers.filter((m) => isSubBotRunning(m.status));
    const blockedMembers = effectiveMembers.filter((m) => isSubBotBlocked(m.status));

    let toneClass = 'is-settled';
    let pillTone = 'neu';
    let pillText = '';
    let showPulse = false;

    if (!active) {
      const sKey = `rippleStatus_${status}`;
      pillText = translate(lang, sKey) === sKey ? status : t(sKey);
      pillTone = status === 'completed' ? 'ok' : 'neu';
      toneClass = 'is-settled';
    } else if (blockedMembers.length > 0) {
      pillText = t('subBotBlockedCount', { n: blockedMembers.length });
      pillTone = 'busy';
      toneClass = 'is-warn';
      showPulse = true;
    } else if (runningMembers.length > 0) {
      pillText = t('subBotRunningCount', { n: runningMembers.length });
      pillTone = 'ok';
      toneClass = '';
      showPulse = true;
    } else if (idle) {
      pillText = t('subBotIdleBadge');
      pillTone = 'neu';
      toneClass = 'is-settled';
    } else {
      const sKey = `rippleStatus_${status}`;
      pillText = translate(lang, sKey) === sKey ? status : t(sKey);
      pillTone = 'ok';
      toneClass = '';
    }

    const detailParts: string[] = [];
    if (blockedMembers.length > 0) {
      const first = blockedMembers[0];
      const sKey = `taskStatus_${first.status}`;
      const sLbl = translate(lang, sKey) === sKey ? first.status : t(sKey);
      detailParts.push(`${subBotLabel(first)} · ${sLbl}`);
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
    const openRipple = () => {
      if (stageRef && onOpenStageRef) {
        onOpenStageRef(stageRef);
      } else if (rippleId) {
        onInspectRipple?.(rippleId);
      }
    };

    return (
      <div className={`sub-card ${toneClass}`.trim()}>
        <button type="button" className="sub-card-main" onClick={openRipple}>
          {avatarMembers.length > 0 ? (
            <span className="sub-card-avatars" aria-hidden="true">
              {avatarMembers.map((m) => (
                <BotAvatar
                  key={m.id}
                  id={subBotAvatarSeed(m)}
                  bots={bots}
                  busy={isSubBotRunning(m.status)}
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
              <span className={`task-pill ${pillTone}`}>
                {showPulse && <span className={`task-dot pulse${pillTone === 'busy' ? ' warn' : ''}`} />}
                <span>{pillText}</span>
              </span>
            </span>
            {detailParts.length > 0 && (
              <span className="sub-card-meta">{detailParts.join(' · ')}</span>
            )}
          </span>
          {!(idle && rippleId && onCloseRipple) && (
            <span className="sub-card-open">
              {blockedMembers.length > 0 ? t('subBotHandleAction') : t('stageOpenAction')} ›
            </span>
          )}
        </button>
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
  const running = isSubBotRunning(status);
  const blocked = isSubBotBlocked(status);
  const terminal = isTaskTerminal(status);
  const tone = taskStatusTone(status);
  const statusKey = `taskStatus_${status}`;
  const statusLabel = translate(lang, statusKey) === statusKey ? status : t(statusKey);
  const title = task ? subBotLabel(task) : (stageRef?.title || taskId || t('stageTaskTab')).trim();
  const liveTool = running && taskId ? taskToolMap[taskId] || '' : '';
  const dur = task?.durationMs ? formatDurationMs(task.durationMs) : '';

  const metaParts: string[] = [];
  if (liveTool) {
    metaParts.push(liveTool);
  } else if (status === 'failed' && task?.error) {
    metaParts.push(task.error.trim());
  } else {
    if (task?.harness) metaParts.push(task.harness);
    if (dur) metaParts.push(dur);
  }

  const cardToneClass = blocked
    ? 'is-warn'
    : status === 'failed'
      ? 'is-bad'
      : terminal
        ? 'is-settled'
        : '';

  const actionLabel = blocked
    ? t('subBotHandleAction')
    : status === 'failed'
      ? t('subBotViewLogs')
      : t('stageOpenAction');

  const openTask = () => {
    if (stageRef && onOpenStageRef) {
      onOpenStageRef(stageRef);
    } else if (taskId) {
      onInspectTask?.(taskId);
    }
  };

  return (
    <div className={`sub-card ${cardToneClass}`.trim()}>
      <button type="button" className="sub-card-main" onClick={openTask}>
        <BotAvatar
          id={task ? subBotAvatarSeed(task) : `${botId}:${taskId}`}
          bots={bots}
          busy={running}
          subBot
          parentBotId={botId}
          className="sub-card-av"
        />
        <span className="sub-card-info">
          <span className="sub-card-top">
            <span className="sub-card-title">{title}</span>
            <span className={`task-pill ${tone}`}>
              {(running || blocked) && (
                <span className={`task-dot pulse${blocked ? ' warn' : ''}`} />
              )}
              <span>{statusLabel}</span>
            </span>
          </span>
          {metaParts.length > 0 && (
            <span className="sub-card-meta">{metaParts.join(' · ')}</span>
          )}
        </span>
        <span className="sub-card-open">{actionLabel} ›</span>
      </button>
    </div>
  );
};
