import type { BotTask, NodeInfo, Ripple, TakeoverRequest } from '../types';

export function isTaskTerminal(status?: string): boolean {
  return status === 'completed' || status === 'failed' || status === 'cancelled';
}

export function isTaskWaiting(status?: string): boolean {
  return (
    status === 'waiting_approval' ||
    status === 'waiting_question' ||
    status === 'waiting_secret' ||
    status === 'waiting_takeover'
  );
}

export function isTaskActive(status?: string): boolean {
  return !isTaskTerminal(status);
}

export type TaskStatusTone = 'ok' | 'busy' | 'bad';

export function taskStatusTone(status?: string): TaskStatusTone {
  switch (status) {
    case 'running':
    case 'completed':
      return 'ok';
    case 'failed':
    case 'cancelled':
    case 'paused_quota':
      return 'bad';
    default:
      return 'busy';
  }
}

export function taskElapsedMs(task: BotTask, nowMs = Date.now()): number {
  if (isTaskTerminal(task.status) && task.durationMs && task.durationMs > 0) {
    return task.durationMs;
  }
  const startRaw = task.startedAt || task.createdAt;
  const start = Date.parse(startRaw);
  if (Number.isNaN(start)) {
    return task.durationMs || 0;
  }
  if (isTaskTerminal(task.status) && task.finishedAt) {
    const end = Date.parse(task.finishedAt);
    if (!Number.isNaN(end) && end >= start) {
      return end - start;
    }
  }
  return Math.max(0, nowMs - start);
}

export function isSubBotBlocked(status?: string): boolean {
  return (
    status === 'waiting_approval' ||
    status === 'waiting_question' ||
    status === 'waiting_secret' ||
    status === 'waiting_takeover' ||
    status === 'paused_quota'
  );
}

export function isSubBotRunning(status?: string): boolean {
  return status === 'running' || status === 'queued';
}

export function isSubBotLive(status?: string): boolean {
  return isSubBotRunning(status) || isSubBotBlocked(status);
}

function blockedPriority(status?: string): number {
  switch (status) {
    case 'waiting_takeover':
      return 0;
    case 'waiting_secret':
      return 1;
    case 'waiting_approval':
      return 2;
    case 'waiting_question':
      return 3;
    case 'paused_quota':
      return 4;
    default:
      return 5;
  }
}

export function blockedTasksForDock(tasks: BotTask[]): BotTask[] {
  return tasks
    .filter((task) => isSubBotBlocked(task.status))
    .sort((a, b) => {
      const pa = blockedPriority(a.status);
      const pb = blockedPriority(b.status);
      if (pa !== pb) return pa - pb;
      const ta = Date.parse(a.startedAt || a.createdAt || '') || 0;
      const tb = Date.parse(b.startedAt || b.createdAt || '') || 0;
      return tb - ta;
    });
}

export interface SubBotHeaderSummary {
  runningCount: number;
  blockedCount: number;
  totalLiveCount: number;
}

export function subBotHeaderSummary(tasks: BotTask[]): SubBotHeaderSummary {
  let runningCount = 0;
  let blockedCount = 0;
  for (const tk of tasks) {
    if (isSubBotBlocked(tk.status)) {
      blockedCount += 1;
    } else if (isSubBotRunning(tk.status)) {
      runningCount += 1;
    }
  }
  return {
    runningCount,
    blockedCount,
    totalLiveCount: runningCount + blockedCount,
  };
}

export function isRippleIdle(ripple: Ripple, tasks: BotTask[]): boolean {
  if (!isRippleActive(ripple.status)) return false;
  const linked = tasks.filter((tk) => tk.rippleId === ripple.id);
  const members = linked.length > 0 ? linked : ripple.members || [];
  if (members.some((m) => isSubBotLive(m.status))) return false;
  if (linked.length === 0 && (ripple.activeCount || 0) > 0) return false;
  return true;
}

export function tasksForStageLauncher(tasks: BotTask[], limit = 8): BotTask[] {
  const active = tasks.filter((t) => isTaskActive(t.status));
  const recent = tasks.filter((t) => isTaskTerminal(t.status));
  return [...active, ...recent].slice(0, limit);
}

export function taskDisplayTitle(task: BotTask): string {
  const title = (task.title || task.routineName || '').trim();
  if (title) return title;
  const line = (task.prompt || '').trim().split(/\r?\n/)[0] || task.id;
  return line.length > 80 ? `${line.slice(0, 77)}…` : line;
}

export function resolveRemoteDeviceName(deviceId: string | undefined, nodes: NodeInfo[]): string {
  if (!deviceId || deviceId === 'local') return '';
  const found = nodes.find((n) => n.id === deviceId);
  return found?.name || deviceId;
}

export interface TaskPlacementDisplay {
  mode: string;
  modeLabel: string;
  isSplit: boolean;
  agentHostLabel: string;
  targetDeviceLabel: string;
  summary: string;
  reason?: string;
}

export function isSplitPlacementMode(mode?: string): boolean {
  return (
    mode === 'split_git_sync' ||
    mode === 'split_remote_shell' ||
    mode === 'split_remote_tools'
  );
}

export function taskRoutingModeKey(mode?: string): string {
  switch (mode) {
    case 'local_same_peer':
      return 'taskRoutingLocalSamePeer';
    case 'remote_same_peer':
      return 'taskRoutingRemoteSamePeer';
    case 'split_git_sync':
      return 'taskRoutingSplitGitSync';
    case 'split_remote_shell':
      return 'taskRoutingSplitRemoteShell';
    case 'split_remote_tools':
      return 'taskRoutingSplitRemoteTools';
    default:
      return '';
  }
}

export function formatTaskPlacement(
  task: Pick<BotTask, 'placement' | 'deviceId'>,
  nodes: NodeInfo[],
  t: (k: string, vars?: Record<string, string | number>) => string
): TaskPlacementDisplay | null {
  const p = task.placement;
  if (!p || !p.mode) return null;
  const mode = p.mode.trim();
  if (!mode) return null;
  const modeKey = taskRoutingModeKey(mode);
  const modeLabel = modeKey ? t(modeKey) : mode;
  const isSplit = isSplitPlacementMode(mode);

  const resolvePeer = (name?: string, id?: string): string => {
    const trimmedName = (name || '').trim();
    if (trimmedName) return trimmedName;
    const trimmedId = (id || '').trim();
    if (!trimmedId || trimmedId === 'local') return t('taskLocalDevice');
    return resolveRemoteDeviceName(trimmedId, nodes);
  };

  const agentHostLabel = resolvePeer(p.agentHostName, p.agentHostId);
  const targetDeviceLabel = resolvePeer(p.targetDeviceName, p.targetDeviceId || task.deviceId);
  const summary = isSplit
    ? t('taskRoutingSplitSummary', {
        host: agentHostLabel,
        target: targetDeviceLabel,
      })
    : mode === 'remote_same_peer'
      ? targetDeviceLabel
      : modeLabel;

  return {
    mode,
    modeLabel,
    isSplit,
    agentHostLabel,
    targetDeviceLabel,
    summary,
    reason: p.reason?.trim() || undefined,
  };
}

export function upsertTaskList(list: BotTask[], task: BotTask): BotTask[] {
  const idx = list.findIndex((t) => t.id === task.id);
  const next =
    idx >= 0
      ? list.map((t, i) =>
          i === idx
            ? task.placement
              ? task
              : t.placement
                ? { ...task, placement: t.placement }
                : task
            : t
        )
      : [task, ...list];
  return next.sort((a, b) => {
    const ta = Date.parse(a.createdAt) || 0;
    const tb = Date.parse(b.createdAt) || 0;
    return tb - ta;
  });
}

export function isRippleActive(status?: string): boolean {
  return status === 'active' || status === 'paused';
}

export function subBotAvatarSeed(task: Pick<BotTask, 'id' | 'botId' | 'alias'>): string {
  const key = (task.alias || task.id || '').trim();
  return task.botId ? `${task.botId}:${key}` : key;
}

export function subBotLabel(task: BotTask): string {
  const alias = (task.alias || '').trim();
  if (alias) return `@${alias}`;
  return taskDisplayTitle(task);
}

export function visibleSubBotsForSidebar(
  tasks: BotTask[],
  ripples: Ripple[]
): {
  activeRipples: Ripple[];
  idleRippleIds: Set<string>;
  tasksByRipple: Record<string, BotTask[]>;
  standalone: BotTask[];
} {
  const activeRipples = ripples.filter((r) => isRippleActive(r.status));
  const activeRippleIds = new Set(activeRipples.map((r) => r.id));
  const tasksByRipple: Record<string, BotTask[]> = {};
  const standalone: BotTask[] = [];
  const rank = (s?: string): number => {
    if (s === 'waiting_takeover' || s === 'waiting_approval' || s === 'waiting_question') return 0;
    if (s === 'paused_quota') return 1;
    if (s === 'running' || s === 'queued') return 2;
    if (s === 'waiting') return 3;
    return 4;
  };
  const sortTasks = (arr: BotTask[]) =>
    arr.sort((a, b) => {
      const ra = rank(a.status);
      const rb = rank(b.status);
      if (ra !== rb) return ra - rb;
      return (Date.parse(b.createdAt) || 0) - (Date.parse(a.createdAt) || 0);
    });

  for (const tk of tasks) {
    if (tk.rippleId && activeRippleIds.has(tk.rippleId)) {
      if (!tasksByRipple[tk.rippleId]) tasksByRipple[tk.rippleId] = [];
      tasksByRipple[tk.rippleId].push(tk);
    } else if (isSubBotLive(tk.status)) {
      standalone.push(tk);
    }
  }
  const idleRippleIds = new Set<string>();
  for (const rp of activeRipples) {
    if (tasksByRipple[rp.id]) sortTasks(tasksByRipple[rp.id]);
    if (isRippleIdle(rp, tasks)) idleRippleIds.add(rp.id);
  }
  sortTasks(standalone);
  return { activeRipples, idleRippleIds, tasksByRipple, standalone };
}

export function resolveTakeoverTarget(
  takeover?: Pick<TakeoverRequest, 'target' | 'deviceId'> | null,
  task?: Pick<BotTask, 'deviceId' | 'placement'> | null
): string {
  const candidates = [
    takeover?.target,
    takeover?.deviceId,
    task?.placement?.targetDeviceId,
    task?.deviceId,
  ];
  for (const raw of candidates) {
    const trimmed = (raw || '').trim();
    if (trimmed) return trimmed;
  }
  return 'local';
}

export function upsertRippleList(list: Ripple[], ripple: Ripple): Ripple[] {
  const idx = list.findIndex((r) => r.id === ripple.id);
  const next = idx >= 0 ? list.map((r, i) => (i === idx ? ripple : r)) : [ripple, ...list];
  return next.sort((a, b) => {
    const ta = Date.parse(a.updatedAt || a.createdAt) || 0;
    const tb = Date.parse(b.updatedAt || b.createdAt) || 0;
    return tb - ta;
  });
}

export function formatCloneAttributionLabel(
  item: { taskAlias?: string; taskTitle?: string; taskId?: string },
  t: (k: string, vars?: Record<string, string | number>) => string
): string | null {
  const alias = item.taskAlias?.trim();
  if (alias) {
    return t('cloneFromBadge', { name: alias });
  }
  const title = item.taskTitle?.trim();
  if (title) {
    return t('cloneSourceBadge', { name: title });
  }
  const taskId = item.taskId?.trim();
  if (taskId) {
    return t('cloneSourceBadge', { name: taskId });
  }
  return null;
}
