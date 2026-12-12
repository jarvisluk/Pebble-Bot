import type { BotTask, NodeInfo, Ripple } from '../types';

export function isTaskTerminal(status?: string): boolean {
  return status === 'completed' || status === 'failed' || status === 'cancelled';
}

export function isTaskWaiting(status?: string): boolean {
  return (
    status === 'waiting_approval' ||
    status === 'waiting_question' ||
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

export function activeTasksForStrip(tasks: BotTask[], limit = 6): BotTask[] {
  return tasks.filter((task) => isTaskActive(task.status)).slice(0, limit);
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

export function upsertTaskList(list: BotTask[], task: BotTask): BotTask[] {
  const idx = list.findIndex((t) => t.id === task.id);
  const next = idx >= 0 ? list.map((t, i) => (i === idx ? task : t)) : [task, ...list];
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

export function isSubBotRunning(status?: string): boolean {
  return status === 'running' || status === 'queued';
}

export function visibleSubBotsForSidebar(
  tasks: BotTask[],
  ripples: Ripple[]
): { activeRipples: Ripple[]; tasksByRipple: Record<string, BotTask[]>; standalone: BotTask[] } {
  const activeRipples = ripples.filter((r) => isRippleActive(r.status));
  const activeRippleIds = new Set(activeRipples.map((r) => r.id));
  const tasksByRipple: Record<string, BotTask[]> = {};
  const standalone: BotTask[] = [];
  const rank = (s?: string): number => {
    if (s === 'running' || s === 'queued') return 0;
    if (s === 'waiting_approval' || s === 'waiting_question' || s === 'waiting_takeover') return 1;
    if (s === 'paused_quota') return 2;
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
    } else if (isTaskActive(tk.status)) {
      standalone.push(tk);
    }
  }
  for (const rid of Object.keys(tasksByRipple)) {
    sortTasks(tasksByRipple[rid]);
  }
  sortTasks(standalone);
  return { activeRipples, tasksByRipple, standalone };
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
