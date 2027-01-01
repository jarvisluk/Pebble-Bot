import type { BotTask, ChatMessage, DesktopTarget, NodeInfo, Ripple, StageRef, TakeoverRequest } from '../types';
import { formatDurationMs, parseIsoMs } from './theme.ts';

function isoMsOrZero(iso?: string): number {
  const ms = parseIsoMs(iso);
  return Number.isNaN(ms) ? 0 : ms;
}

export function isCrossBotTask(task?: Pick<BotTask, 'replyToBotId'> | null): boolean { const raw = task?.replyToBotId; return Boolean(raw && raw.trim() !== ''); }
export function isTaskTerminal(status?: string): boolean { return status === 'completed' || status === 'failed' || status === 'cancelled'; } export function isTaskWaiting(status?: string): boolean { return (status === 'waiting_approval' || status === 'waiting_question' || status === 'waiting_secret' || status === 'waiting_takeover' || status === 'waiting_confirm'); } export function isTaskActive(status?: string): boolean { return !isTaskTerminal(status); } export function isTaskStalled(task?: Pick<BotTask, 'status' | 'stalledAt'> | null): boolean { return Boolean(task && task.status === 'running' && task.stalledAt && task.stalledAt.trim() !== ''); } export function isTaskPendingSummary(task?: Pick<BotTask, 'status' | 'pendingSummary'> | null): boolean { return Boolean(task && task.status === 'completed' && task.pendingSummary); } export function canSendToTask(task?: Pick<BotTask, 'kind' | 'status'> | null): boolean { if (!task) return false; const kind = (task.kind || '').trim(); if (kind === 'desktop') return isTaskActive(task.status); if (!kind || kind === 'worker') return task.status !== 'cancelled'; return false; } export type TaskStatusTone = 'ok' | 'busy' | 'warn' | 'bad' | 'neu'; export function taskStatusTone(status?: string): TaskStatusTone { switch (status) { case 'running': case 'completed': return 'ok'; case 'failed': case 'cancelled': case 'paused_quota': return 'bad'; case 'paused_offline': return 'warn'; default: return 'busy'; } } export function isTaskWaitingOnDeps(task?: Pick<BotTask, 'status' | 'currentAction' | 'waitingOnDeps'> | null): boolean { return Boolean(task && task.status === 'queued' && (task.currentAction === 'waiting_deps' || (task.waitingOnDeps && task.waitingOnDeps.length > 0))); }
export function effectiveTaskStatusKey(task?: Pick<BotTask, 'status' | 'stalledAt' | 'pendingSummary' | 'currentAction' | 'waitingOnDeps'> | null): string { if (!task) return ''; if (isTaskStalled(task)) return 'taskStatus_stalled'; if (isTaskPendingSummary(task)) return 'taskStatus_pending_summary'; if (isTaskWaitingOnDeps(task)) return 'taskStatus_waiting_deps'; return `taskStatus_${task.status}`; } export function effectiveTaskStatusTone(task?: Pick<BotTask, 'status' | 'stalledAt' | 'pendingSummary'> | null): TaskStatusTone { if (!task) return 'neu'; if (isTaskStalled(task)) return 'warn'; if (isTaskPendingSummary(task)) return 'busy'; if (task.status === 'queued' || task.status === 'waiting') return 'neu'; return taskStatusTone(task.status); } export function formatTaskProgressAgo(lastProgressAt: string | undefined, nowMs: number, t: (k: string, vars?: Record<string, string | number>) => string): string { const ms = parseIsoMs(lastProgressAt); if (Number.isNaN(ms)) return ''; const deltaSec = Math.max(0, Math.floor((nowMs - ms) / 1000)); if (deltaSec < 45) return t('taskProgressJustNow'); if (deltaSec < 3600) { const mins = Math.max(1, Math.floor(deltaSec / 60)); return t('taskProgressAgo', { time: `${mins}m` }); } const hrs = Math.floor(deltaSec / 3600); const remMin = Math.floor((deltaSec % 3600) / 60); const span = remMin > 0 ? `${hrs}h ${remMin}m` : `${hrs}h`; return t('taskProgressAgo', { time: span }); } export function formatTaskCurrentAction(action: string | undefined, t: (k: string, vars?: Record<string, string | number>) => string): string { const raw = (action || '').trim(); if (!raw || raw === 'working') return ''; if (raw === 'waiting_deps') return t('taskActionWaitingDeps'); if (raw === 'waiting_dep_offline') return t('taskActionWaitingDepOffline'); if (raw === 'host_offline') return t('taskActionHostOffline'); if (raw === 'resuming') return t('taskActionResuming'); return raw; }
export function taskElapsedMs(task: BotTask, nowMs = Date.now()): number { if (isTaskTerminal(task.status) && task.durationMs && task.durationMs > 0) { return task.durationMs; } const startRaw = task.startedAt || task.createdAt; const start = parseIsoMs(startRaw); if (Number.isNaN(start)) { return task.durationMs || 0; } if (isTaskTerminal(task.status) && task.finishedAt) { const end = parseIsoMs(task.finishedAt); if (!Number.isNaN(end) && end >= start) { return end - start; } } return Math.max(0, nowMs - start); } export function isSubBotBlocked(status?: string, stalledAt?: string): boolean { if (status === 'running' && stalledAt && stalledAt.trim() !== '') return true; return (status === 'waiting_approval' || status === 'waiting_question' || status === 'waiting_secret' || status === 'waiting_takeover' || status === 'waiting_confirm' || status === 'paused_quota' || status === 'paused_offline'); } export function isSubBotRunning(status?: string): boolean { return status === 'running'; } export function isSubBotLive(status?: string, stalledAt?: string): boolean { return isSubBotRunning(status) || isSubBotBlocked(status, stalledAt); }
interface TaskListCacheEntry<T> {
  len: number;
  firstRef: BotTask;
  lastRef: BotTask;
  firstId: string;
  lastId: string;
  firstStatus: string | undefined;
  lastStatus: string | undefined;
  firstStartedAt: string | undefined;
  lastStartedAt: string | undefined;
  firstCreatedAt: string | undefined;
  lastCreatedAt: string | undefined;
  value: T;
}

const blockedDockCache = new WeakMap<readonly BotTask[], TaskListCacheEntry<BotTask[]>>();
const subBotSummaryCache = new WeakMap<readonly BotTask[], TaskListCacheEntry<SubBotHeaderSummary>>();

function matchesTaskListCache<T>(entry: TaskListCacheEntry<T> | undefined, tasks: readonly BotTask[]): entry is TaskListCacheEntry<T> {
  if (!entry) return false;
  const len = tasks.length;
  if (entry.len !== len) return false;
  const first = tasks[0];
  const last = tasks[len - 1];
  return (
    entry.firstRef === first &&
    entry.lastRef === last &&
    entry.firstId === first.id &&
    entry.lastId === last.id &&
    entry.firstStatus === first.status &&
    entry.lastStatus === last.status &&
    entry.firstStartedAt === first.startedAt &&
    entry.lastStartedAt === last.startedAt &&
    entry.firstCreatedAt === first.createdAt &&
    entry.lastCreatedAt === last.createdAt
  );
}

function storeTaskListCache<T>(cache: WeakMap<readonly BotTask[], TaskListCacheEntry<T>>, tasks: readonly BotTask[], value: T): T {
  const len = tasks.length;
  const first = tasks[0];
  const last = tasks[len - 1];
  cache.set(tasks, {
    len,
    firstRef: first,
    lastRef: last,
    firstId: first.id,
    lastId: last.id,
    firstStatus: first.status,
    lastStatus: last.status,
    firstStartedAt: first.startedAt,
    lastStartedAt: last.startedAt,
    firstCreatedAt: first.createdAt,
    lastCreatedAt: last.createdAt,
    value,
  });
  return value;
}

function blockedPriority(task: Pick<BotTask, 'status' | 'stalledAt'>): number { if (isTaskStalled(task)) return 5; switch (task.status) { case 'waiting_takeover': return 0; case 'waiting_secret': return 1; case 'waiting_approval': return 2; case 'waiting_confirm': return 3; case 'waiting_question': return 4; case 'paused_quota': case 'paused_offline': return 6; default: return 7; } }
export function blockedTasksForDock(tasks: BotTask[]): BotTask[] {
  if (tasks.length === 0) return [];
  const cached = blockedDockCache.get(tasks);
  if (matchesTaskListCache(cached, tasks)) return cached.value;
  const blocked: Array<{ task: BotTask; prio: number; ts: number }> = [];
  for (let i = 0; i < tasks.length; i += 1) {
    const task = tasks[i];
    if (isCrossBotTask(task) || !isSubBotBlocked(task.status, task.stalledAt)) continue;
    blocked.push({
      task,
      prio: blockedPriority(task),
      ts: isoMsOrZero(task.stalledAt || task.startedAt || task.createdAt),
    });
  }
  if (blocked.length <= 1) {
    return storeTaskListCache(blockedDockCache, tasks, blocked.length === 1 ? [blocked[0].task] : []);
  }
  blocked.sort((a, b) => (a.prio !== b.prio ? a.prio - b.prio : b.ts - a.ts));
  const out = new Array<BotTask>(blocked.length);
  for (let i = 0; i < blocked.length; i += 1) {
    out[i] = blocked[i].task;
  }
  return storeTaskListCache(blockedDockCache, tasks, out);
}
export interface SubBotHeaderSummary { runningCount: number; blockedCount: number; totalLiveCount: number; }
const EMPTY_SUBBOT_SUMMARY: SubBotHeaderSummary = { runningCount: 0, blockedCount: 0, totalLiveCount: 0 };
export function subBotHeaderSummary(tasks: BotTask[]): SubBotHeaderSummary {
  if (tasks.length === 0) return EMPTY_SUBBOT_SUMMARY;
  const cached = subBotSummaryCache.get(tasks);
  if (matchesTaskListCache(cached, tasks)) return cached.value;
  let runningCount = 0;
  let blockedCount = 0;
  for (let i = 0; i < tasks.length; i += 1) {
    const tk = tasks[i];
    if (isCrossBotTask(tk)) continue;
    if (isSubBotBlocked(tk.status, tk.stalledAt)) {
      blockedCount += 1;
    } else if (isSubBotRunning(tk.status)) {
      runningCount += 1;
    }
  }
  return storeTaskListCache(subBotSummaryCache, tasks, { runningCount, blockedCount, totalLiveCount: runningCount + blockedCount });
} export function isRippleIdle(ripple: Ripple, tasks: BotTask[]): boolean {
  if (!isRippleActive(ripple.status)) return false;
  let hasLinked = false;
  for (let i = 0; i < tasks.length; i += 1) {
    const tk = tasks[i];
    if (tk.rippleId !== ripple.id) continue;
    hasLinked = true;
    if (isSubBotLive(tk.status, tk.stalledAt) || tk.status === 'queued') return false;
  }
  if (!hasLinked) {
    const members = ripple.members;
    if (members) {
      for (let i = 0; i < members.length; i += 1) {
        if (isSubBotLive(members[i].status, members[i].stalledAt) || members[i].status === 'queued') return false;
      }
    }
    if ((ripple.activeCount || 0) > 0 || (ripple.waitingDepsCount || 0) > 0) return false;
  }
  return true;
} export function tasksForStageLauncher(tasks: BotTask[], limit = 8): BotTask[] {
  if (limit <= 0 || tasks.length === 0) return [];
  const out: BotTask[] = [];
  for (let i = 0; i < tasks.length; i += 1) {
    if (isCrossBotTask(tasks[i])) continue;
    if (isTaskActive(tasks[i].status)) {
      out.push(tasks[i]);
      if (out.length >= limit) return out;
    }
  }
  for (let i = 0; i < tasks.length; i += 1) {
    if (isCrossBotTask(tasks[i])) continue;
    if (isTaskTerminal(tasks[i].status)) {
      out.push(tasks[i]);
      if (out.length >= limit) return out;
    }
  }
  return out;
} const TASK_WRAPPER_BRACKET_RE = /^\[(?:message from\b|user-facing handoff from\b|user-facing handoff note:|async reply from\b|reply from\b|routine notification\b|scheduled routine\b|task (?:completed|failed|cancelled):|coalesced task completions\b|deferred wakeup\b|system note\b|cross-bot (?:routing|handoff)\b|coordinator (?:action|note):|previous session handoff note\]|session handoff\b|supplemental project context\])[^\]]*\]\s*(?:[:\uFF1A\-\u2014\u2013|]\s*)?/i;
const TASK_WRAPPER_PLAIN_BOT_RE = /^(?:message from bot|user-facing handoff from bot|async reply from bot|reply from bot)(?::[a-z0-9_.-]+)?(?:\s*[:\uFF1A\-\u2014\u2013|]\s*|\s*\r?\n+|\s*$)/i;
const TASK_WRAPPER_GENERIC_TITLE_RE = /^\[?(?:message from bot(?::[a-z0-9_.-]+)?|user-facing handoff from bot(?::[a-z0-9_.-]+)?|async reply from bot(?::[a-z0-9_.-]+)?|reply from bot(?::[a-z0-9_.-]+)?)\]?[\s:\uFF1A\-\u2014\u2013|]*$/i;

function stripTaskDisplayWrappers(raw: string): string {
  let s = raw.trim();
  if (!s) return '';
  const c0 = s.charCodeAt(0);
  // Fast path for normal titles/prompts without system wrapper prefixes.
  if (c0 !== 91 /* [ */ && c0 !== 60 /* < */ && c0 !== 77 /* M */ && c0 !== 109 /* m */ && c0 !== 65 /* A */ && c0 !== 97 /* a */ && c0 !== 82 /* R */ && c0 !== 114 /* r */ && c0 !== 85 /* U */ && c0 !== 117 /* u */) {
    return s;
  }
  for (let i = 0; i < 8 && s; i += 1) {
    if (s.startsWith('[Pebble Platform Instructions]') || /^\[pebble platform instructions\]/i.test(s)) {
      const end = s.toLowerCase().indexOf('[/pebble platform instructions]');
      if (end >= 0) {
        s = s.slice(end + '[/pebble platform instructions]'.length).trimStart();
        continue;
      }
    }
    if (/^<pebble_memory_snapshot\b/i.test(s)) {
      const end = s.toLowerCase().indexOf('</pebble_memory_snapshot>');
      if (end >= 0) {
        s = s.slice(end + '</pebble_memory_snapshot>'.length).trimStart();
        continue;
      }
    }
    const nextBracket = s.replace(TASK_WRAPPER_BRACKET_RE, '');
    if (nextBracket !== s) {
      s = nextBracket.trimStart();
      continue;
    }
    const nextPlain = s.replace(TASK_WRAPPER_PLAIN_BOT_RE, '');
    if (nextPlain !== s) {
      s = nextPlain.trimStart();
      continue;
    }
    break;
  }
  return s.trim();
}

function firstMeaningfulTaskLine(raw: string): string {
  const cleaned = stripTaskDisplayWrappers(raw);
  if (!cleaned) return '';
  const nlIdx = cleaned.indexOf('\n');
  if (nlIdx === -1) return cleaned;
  const end = nlIdx > 0 && cleaned.charCodeAt(nlIdx - 1) === 13 ? nlIdx - 1 : nlIdx;
  if (end > 0) return cleaned.slice(0, end).trim();
  for (const part of cleaned.split('\n')) {
    const t = part.trim();
    if (t) return t;
  }
  return '';
}

export function taskDisplayTitle(task: Pick<BotTask, 'id' | 'title' | 'routineName' | 'prompt'>): string {
  const rawTitle = (task.title || '').trim();
  if (rawTitle && !TASK_WRAPPER_GENERIC_TITLE_RE.test(rawTitle)) {
    const cleanTitle = firstMeaningfulTaskLine(rawTitle);
    if (cleanTitle) return cleanTitle.length > 80 ? `${cleanTitle.slice(0, 77)}…` : cleanTitle;
  }
  const routineName = (task.routineName || '').trim();
  if (routineName) return routineName;
  const line = firstMeaningfulTaskLine(task.prompt || '') || rawTitle || task.id;
  return line.length > 80 ? `${line.slice(0, 77)}…` : line;
} export interface TaskHostBadge { label: string; full: string; }
export function formatHostBadgeLabel(raw: string): string {
  const clean = raw.trim().replace(/^host:/i, '').trim();
  if (!clean) return '';
  const lower = clean.toLowerCase();
  if (lower === 'local' || lower === 'localhost') return 'Local';
  if (lower.includes('macbook pro') || lower.includes('macbook-pro') || lower.includes('macbookpro')) return 'MBP';
  if (lower.includes('macbook air') || lower.includes('macbook-air') || lower.includes('macbookair')) return 'MBA';
  if (lower.includes('mac mini') || lower.includes('mac-mini') || lower.includes('macmini')) return 'Mini';
  if (lower.includes('mac studio') || lower.includes('mac-studio') || lower.includes('macstudio')) return 'Studio';
  if (lower.includes('predator')) return 'Predator';
  if (clean.length <= 12) return clean;
  const suffixMatch = /^([a-zA-Z0-9._-]+)-[0-9a-f]{4,}$/i.exec(clean);
  if (suffixMatch && suffixMatch[1].length > 0 && suffixMatch[1].length <= 12) {
    return suffixMatch[1];
  }
  return `${clean.slice(0, 11)}…`;
}
export function resolveTaskHostBadge(
  task?: Pick<BotTask, 'deviceId' | 'originHost' | 'placement'> | null,
  nodes?: readonly NodeInfo[],
  selfDeviceName?: string,
): TaskHostBadge | null {
  if (!task) return null;
  const placementName = (task.placement?.targetDeviceName || '').trim();
  const rawDeviceId = (task.deviceId || task.placement?.targetDeviceId || '').trim();
  const rawOriginHost = (task.originHost || '').trim();
  let full = '';
  if (placementName) {
    full = placementName;
  } else if (rawDeviceId) {
    const bare = rawDeviceId.replace(/^host:/i, '').trim();
    if (bare.toLowerCase() === 'local') {
      full = (selfDeviceName || '').trim() || 'local';
    } else {
      const found = nodes?.find((n) => n.id === rawDeviceId || n.id === bare || `host:${n.id}` === rawDeviceId);
      full = (found?.name || '').trim() || bare;
    }
  } else if (rawOriginHost) {
    const bare = rawOriginHost.replace(/^host:/i, '').trim();
    if (bare.toLowerCase() === 'local') {
      full = (selfDeviceName || '').trim() || 'local';
    } else {
      const found = nodes?.find((n) => n.id === rawOriginHost || n.id === bare || `host:${n.id}` === rawOriginHost);
      full = (found?.name || '').trim() || bare;
    }
  }
  if (!full) return null;
  const label = formatHostBadgeLabel(full);
  if (!label) return null;
  return { label, full };
}
export function resolveRemoteDeviceName(deviceId: string | undefined, nodes: NodeInfo[]): string { if (!deviceId || deviceId === 'local') return ''; const found = nodes.find((n) => n.id === deviceId); return found?.name || deviceId; } export interface TaskPlacementDisplay { mode: string; modeLabel: string; isSplit: boolean; agentHostLabel: string; targetDeviceLabel: string; summary: string; reason?: string; } export function isSplitPlacementMode(mode?: string): boolean { return (mode === 'split_git_sync' || mode === 'split_remote_shell' || mode === 'split_remote_tools'); } export function taskRoutingModeKey(mode?: string): string { switch (mode) { case 'local_same_peer': return 'taskRoutingLocalSamePeer'; case 'remote_same_peer': return 'taskRoutingRemoteSamePeer'; case 'split_git_sync': return 'taskRoutingSplitGitSync'; case 'split_remote_shell': return 'taskRoutingSplitRemoteShell'; case 'split_remote_tools': return 'taskRoutingSplitRemoteTools'; default: return ''; } }
export function formatTaskPlacement(
  task: Pick<BotTask, 'placement' | 'deviceId'>, nodes: NodeInfo[], t: (k: string, vars?: Record<string, string | number>) => string
): TaskPlacementDisplay | null {
  const p = task.placement; if (!p || !p.mode) return null; const mode = p.mode.trim(); if (!mode) return null; const modeKey = taskRoutingModeKey(mode); const modeLabel = modeKey ? t(modeKey) : mode; const isSplit = isSplitPlacementMode(mode); const resolvePeer = (name?: string, id?: string): string => { const trimmedName = (name || '').trim(); if (trimmedName) return trimmedName; const trimmedId = (id || '').trim(); if (!trimmedId || trimmedId === 'local') return ''; return resolveRemoteDeviceName(trimmedId, nodes); }; const agentHostLabel = resolvePeer(p.agentHostName, p.agentHostId); const targetDeviceLabel = resolvePeer(p.targetDeviceName, p.targetDeviceId || task.deviceId); const summary = isSplit ? t('taskRoutingSplitSummary', { host: agentHostLabel, target: targetDeviceLabel }) : targetDeviceLabel || modeLabel; return { mode, modeLabel, isSplit, agentHostLabel, targetDeviceLabel, summary, reason: p.reason?.trim() || undefined };
}
const sortedDescLists = new WeakSet<readonly unknown[]>();

function upsertSortedDescByTs<T extends { id: string }>(
  list: readonly T[],
  item: T,
  getTs: (entry: T) => number,
  mergeExisting?: (existing: T, incoming: T) => T
): T[] {
  const len = list.length;
  if (len === 0) {
    const out = [item];
    sortedDescLists.add(out);
    return out;
  }
  // Fast path: list was already produced/verified as sorted descending by ts.
  // Avoids O(N) parseIsoMs calls on every SSE task/ripple status update.
  if (sortedDescLists.has(list)) {
    let idx = -1;
    for (let i = 0; i < len; i += 1) {
      if (list[i].id === item.id) {
        idx = i;
        break;
      }
    }
    const merged = idx >= 0 && mergeExisting ? mergeExisting(list[idx], item) : item;
    const itemTs = getTs(item);
    if (idx >= 0) {
      const oldTs = getTs(list[idx]);
      const copy = list.slice();
      if (itemTs === oldTs) {
        copy[idx] = merged;
        sortedDescLists.add(copy);
        return copy;
      }
      if (itemTs > oldTs) {
        // Binary search first index < idx with getTs(copy[mid]) < itemTs
        let lo = 0;
        let hi = idx;
        while (lo < hi) {
          const mid = (lo + hi) >>> 1;
          if (getTs(copy[mid]) < itemTs) hi = mid;
          else lo = mid + 1;
        }
        for (let pos = idx; pos > lo; pos -= 1) {
          copy[pos] = copy[pos - 1];
        }
        copy[lo] = merged;
      } else {
        let targetPos = idx;
        for (let j = idx + 1; j < len; j += 1) {
          if (getTs(copy[j]) > itemTs) {
            copy[j - 1] = copy[j];
            targetPos = j;
          } else {
            break;
          }
        }
        copy[targetPos] = merged;
      }
      sortedDescLists.add(copy);
      return copy;
    }
    // New item: binary search first index where getTs(list[mid]) <= itemTs
    let lo = 0;
    let hi = len;
    if (getTs(list[0]) <= itemTs) {
      lo = 0;
    } else {
      lo = 1;
      while (lo < hi) {
        const mid = (lo + hi) >>> 1;
        if (getTs(list[mid]) <= itemTs) hi = mid;
        else lo = mid + 1;
      }
    }
    const out = new Array<T>(len + 1);
    for (let i = 0; i < lo; i += 1) out[i] = list[i];
    out[lo] = merged;
    for (let i = lo; i < len; i += 1) out[i + 1] = list[i];
    sortedDescLists.add(out);
    return out;
  }

  const itemTs = getTs(item);
  let idx = -1;
  let oldTs = 0;
  let sortedDesc = true;
  let prevTs = Infinity;
  let insertLeIdx = len;
  let foundLe = false;
  let insertLtIdx = len;
  let foundLt = false;
  for (let i = 0; i < len; i += 1) {
    const cur = list[i];
    const curTs = getTs(cur);
    if (idx < 0 && cur.id === item.id) {
      idx = i;
      oldTs = curTs;
    }
    if (!foundLe && curTs <= itemTs) {
      insertLeIdx = i;
      foundLe = true;
    }
    if (!foundLt && curTs < itemTs) {
      insertLtIdx = i;
      foundLt = true;
    }
    if (curTs > prevTs) {
      sortedDesc = false;
    }
    prevTs = curTs;
  }
  const merged = idx >= 0 && mergeExisting ? mergeExisting(list[idx], item) : item;
  if (sortedDesc) {
    sortedDescLists.add(list);
    if (idx >= 0) {
      if (itemTs === oldTs) {
        const copy = list.slice();
        copy[idx] = merged;
        sortedDescLists.add(copy);
        return copy;
      }
      const copy = list.slice();
      if (itemTs > oldTs) {
        const target = insertLtIdx < idx ? insertLtIdx : idx;
        for (let pos = idx; pos > target; pos -= 1) {
          copy[pos] = copy[pos - 1];
        }
        copy[target] = merged;
      } else {
        let targetPos = idx;
        for (let j = idx + 1; j < len; j += 1) {
          if (getTs(copy[j]) > itemTs) {
            copy[j - 1] = copy[j];
            targetPos = j;
          } else {
            break;
          }
        }
        copy[targetPos] = merged;
      }
      sortedDescLists.add(copy);
      return copy;
    }
    const out = new Array<T>(len + 1);
    for (let i = 0; i < insertLeIdx; i += 1) out[i] = list[i];
    out[insertLeIdx] = merged;
    for (let i = insertLeIdx; i < len; i += 1) out[i + 1] = list[i];
    sortedDescLists.add(out);
    return out;
  }
  const decorated: Array<{ entry: T; ts: number }> =
    idx >= 0
      ? list.map((entry, i) => (i === idx ? { entry: merged, ts: itemTs } : { entry, ts: getTs(entry) }))
      : [{ entry: merged, ts: itemTs }, ...list.map((entry) => ({ entry, ts: getTs(entry) }))];
  decorated.sort((a, b) => b.ts - a.ts);
  const out = decorated.map((d) => d.entry);
  sortedDescLists.add(out);
  return out;
}

const taskCreatedTs = (t: BotTask) => isoMsOrZero(t.createdAt);
const mergeTaskPlacement = (existing: BotTask, incoming: BotTask): BotTask =>
  incoming.placement ? incoming : existing.placement ? { ...incoming, placement: existing.placement } : incoming;

export function upsertTaskList(list: BotTask[], task: BotTask): BotTask[] {
  return upsertSortedDescByTs(list, task, taskCreatedTs, mergeTaskPlacement);
}
export function isRippleActive(status?: string): boolean { return status === 'active' || status === 'paused'; } export function isMemberWaitingOnDeps(task?: Pick<BotTask, 'status' | 'waitingOnDeps' | 'currentAction'> | null): boolean { if (!task || task.status !== 'queued') return false; return (Array.isArray(task.waitingOnDeps) && task.waitingOnDeps.length > 0) || (task.currentAction || '').trim() === 'waiting_deps'; } export function formatWaitingOnDepsText(task: Pick<BotTask, 'status' | 'waitingOnDeps' | 'currentAction'>, t: (k: string, vars?: Record<string, string | number>) => string): string { const base = t('taskActionWaitingDeps'); const deps = (task.waitingOnDeps || []).map((d) => d.trim().replace(/^@+/, '')).filter(Boolean); return deps.length > 0 ? `${base}: ${deps.map((d) => `@${d}`).join(', ')}` : base; } function normalizeRepoPathForCompare(raw?: string): string { return (raw || '').trim().replace(/[\\/]+$/, ''); } function repoBaseName(raw?: string): string { const clean = normalizeRepoPathForCompare(raw); if (!clean) return ''; const parts = clean.split(/[\\/]/).filter(Boolean); return parts.length > 0 ? parts[parts.length - 1] : clean; } export function rippleMemberRepoBadge(member?: Pick<BotTask, 'projectId' | 'workdir' | 'targetBranch'> | null, ripple?: Pick<Ripple, 'projectId' | 'workdir' | 'repoRoot' | 'targetBranch'> | null): string { if (!member) return ''; const mProj = (member.projectId || '').trim(); const rProj = (ripple?.projectId || '').trim(); const mWorkdir = normalizeRepoPathForCompare(member.workdir); const rWorkdir = normalizeRepoPathForCompare(ripple?.workdir || ripple?.repoRoot); const mTarget = (member.targetBranch || '').trim(); const rTarget = (ripple?.targetBranch || '').trim(); const diffProject = Boolean(mProj && mProj !== rProj); const diffWorkdir = Boolean(mWorkdir && mWorkdir !== rWorkdir); const diffTarget = Boolean(mTarget && mTarget !== rTarget); const repoLabel = diffProject ? mProj : diffWorkdir ? repoBaseName(mWorkdir) : ''; if (repoLabel && diffTarget) return `${repoLabel} · ${mTarget}`; if (repoLabel) return repoLabel; if (diffTarget) return mTarget; return ''; } export function subBotAvatarSeed(task: Pick<BotTask, 'id' | 'botId' | 'alias'>): string { const key = (task.alias || task.id || '').trim(); return task.botId ? `${task.botId}:${key}` : key; } export function subBotLabel(task: BotTask): string { const alias = (task.alias || '').trim(); if (alias) return `@${alias}`; return taskDisplayTitle(task); }
export function subBotComposerPlaceholder(task: Pick<BotTask, 'alias'> | null | undefined, t: (k: string, vars?: Record<string, string | number>) => string): string { const alias = (task?.alias || '').trim(); if (alias) return t('subBotComposerPh', { name: `@${alias}` }); return t('subBotComposerPhDefault'); } export function normalizeTakeoverTarget(
  rawTarget?: string | null,
  originHostId?: string | null,
  deviceId?: string | null,
): string {
  const raw = (rawTarget || '').trim();
  const originRaw = (originHostId || '').trim();
  const bareOrigin = originRaw.toLowerCase().startsWith('host:') ? originRaw.slice(5).trim() : originRaw;
  const dev = (deviceId || '').trim();

  const rewriteLocal = (candidate: string): string => {
    const lower = candidate.toLowerCase();
    if (lower === 'local') {
      return bareOrigin ? `host:${bareOrigin}` : 'local';
    }
    if (lower.startsWith('local:virtual:')) {
      const slot = candidate.slice('local:virtual:'.length).trim();
      if (bareOrigin) return slot ? `host:${bareOrigin}:virtual:${slot}` : `host:${bareOrigin}:virtual`;
      return candidate;
    }
    if (lower.startsWith('virtual:')) {
      const slot = candidate.slice('virtual:'.length).trim();
      if (bareOrigin) return slot ? `host:${bareOrigin}:virtual:${slot}` : `host:${bareOrigin}:virtual`;
      return candidate;
    }
    if (lower === 'local:virtual') {
      return bareOrigin ? `host:${bareOrigin}:virtual` : candidate;
    }
    return candidate;
  };

  if (raw) {
    const lower = raw.toLowerCase();
    if (lower === 'local' && dev && dev.toLowerCase() !== 'local') {
      return rewriteLocal(dev);
    }
    return rewriteLocal(raw);
  }
  if (dev) {
    return rewriteLocal(dev);
  }
  return bareOrigin ? `host:${bareOrigin}` : 'local';
}

export function isExtremeTakeoverReason(reason?: string | null): boolean {
  const text = (reason || '').trim();
  if (!text) return false;
  if (text.length > 260) return true;
  let lines = 1;
  for (let i = 0; i < text.length; i += 1) {
    if (text.charCodeAt(i) === 10) {
      lines += 1;
      if (lines > 4) return true;
    }
  }
  return false;
}

export function resolveTakeoverTarget(
  takeover?: Pick<TakeoverRequest, 'target' | 'deviceId' | 'originHostId'> | null,
  task?: Pick<BotTask, 'deviceId' | 'placement'> | null,
): string {
  const candidates = [takeover?.target, takeover?.deviceId, task?.placement?.targetDeviceId, task?.deviceId];
  let sawLocal = false;
  for (const raw of candidates) {
    const trimmed = (raw || '').trim();
    if (!trimmed) continue;
    if (trimmed.toLowerCase() === 'local') {
      sawLocal = true;
      continue;
    }
    return normalizeTakeoverTarget(trimmed, takeover?.originHostId);
  }
  if (sawLocal || takeover?.originHostId) {
    return normalizeTakeoverTarget('local', takeover?.originHostId);
  }
  return 'local';
}

function stripHostPrefix(raw: string): string {
  const lower = raw.toLowerCase();
  if (lower.startsWith('host:') && !lower.includes(':virtual')) {
    return raw.slice(5);
  }
  return raw;
}

export function findDesktopTargetMatch(
  rawTarget?: string | null,
  desktopTargets?: readonly DesktopTarget[],
): DesktopTarget | null {
  const clean = (rawTarget || '').trim();
  if (!clean || !desktopTargets || desktopTargets.length === 0) return null;
  const cleanNoHost = stripHostPrefix(clean);
  for (let i = 0; i < desktopTargets.length; i += 1) {
    const tr = desktopTargets[i];
    if (tr.id === clean || (tr.canonicalId && tr.canonicalId === clean)) return tr;
  }
  for (let i = 0; i < desktopTargets.length; i += 1) {
    const tr = desktopTargets[i];
    if (tr.hostId && (tr.hostId === clean || tr.hostId === cleanNoHost || `host:${tr.hostId}` === clean)) {
      return tr;
    }
    if (tr.canonicalId && stripHostPrefix(tr.canonicalId) === cleanNoHost && !clean.toLowerCase().includes(':virtual')) {
      return tr;
    }
  }
  if (clean.toLowerCase() === 'local') {
    const localMatch = desktopTargets.find((tr) => tr.local && !tr.virtual) || desktopTargets.find((tr) => tr.local);
    if (localMatch) return localMatch;
  }
  return null;
}

export function resolveTakeoverDeviceName(
  to?: Pick<TakeoverRequest, 'target' | 'targetName' | 'deviceId'> | null,
  task?: Pick<BotTask, 'deviceId' | 'placement'> | null,
  desktopTargets?: readonly DesktopTarget[],
  nodes?: readonly NodeInfo[],
  selfDeviceName?: string,
): string {
  const explicitName = (to?.targetName || '').trim();
  if (explicitName) return explicitName;
  const resolved = resolveTakeoverTarget(to, task);
  const dtMatch = findDesktopTargetMatch(resolved, desktopTargets);
  if (dtMatch?.name?.trim()) return dtMatch.name.trim();
  if (nodes && nodes.length > 0 && resolved.toLowerCase() !== 'local') {
    const bare = stripHostPrefix(resolved);
    const nodeMatch = nodes.find((n) => n.id === resolved || n.id === bare || `host:${n.id}` === resolved);
    if (nodeMatch?.name?.trim()) return nodeMatch.name.trim();
  }
  const placementName = (task?.placement?.targetDeviceName || '').trim();
  if (placementName) return placementName;
  if (resolved && resolved.toLowerCase() !== 'local') {
    return resolved;
  }
  const selfName = (selfDeviceName || '').trim();
  if (selfName) return selfName;
  return '';
}

export function findTaskTakeover(
  task?: Pick<BotTask, 'id' | 'botId' | 'status'> | null,
  takeovers?: readonly TakeoverRequest[],
): TakeoverRequest | null {
  if (!task || !takeovers || takeovers.length === 0) return null;
  const exact = takeovers.find((item) => item.taskId === task.id);
  if (exact) return exact;
  if (task.status === 'waiting_takeover') {
    return (
      takeovers.find((item) => item.botId === task.botId && !item.taskId) ||
      takeovers.find((item) => item.botId === task.botId) ||
      null
    );
  }
  return null;
}

export function selectChatBannerTakeover(
  takeovers?: readonly TakeoverRequest[] | null,
  activeBotId?: string | null,
): TakeoverRequest | null {
  if (!takeovers || takeovers.length === 0) return null;
  const bid = (activeBotId || '').trim();
  if (bid) {
    const matched = takeovers.find((item) => (item.botId || '').trim() === bid);
    if (matched) return matched;
  }
  return takeovers[0] || null;
}

export function isTaskCoveredByTopTakeover(
  task?: Pick<BotTask, 'id' | 'botId' | 'status'> | null,
  topTakeover?: Pick<TakeoverRequest, 'id' | 'botId' | 'taskId'> | null,
  allTakeovers?: readonly Pick<TakeoverRequest, 'id' | 'botId' | 'taskId'>[] | null,
  activeBotId?: string | null,
): boolean {
  if (!task || !topTakeover || task.status !== 'waiting_takeover') return false;
  const topTaskId = (topTakeover.taskId || '').trim();
  if (topTaskId) {
    return topTaskId === task.id;
  }
  const topBotId = (topTakeover.botId || '').trim();
  const taskBotId = (task.botId || '').trim() || (activeBotId || '').trim();
  if (topBotId && taskBotId && topBotId !== taskBotId) {
    return false;
  }
  if (allTakeovers && allTakeovers.length > 0) {
    const ownedByOther = allTakeovers.some(
      (item) => item.id !== topTakeover.id && (item.taskId || '').trim() === task.id,
    );
    if (ownedByOther) return false;
  }
  return true;
}

export function visibleBlockedTasksForDock(
  tasks: BotTask[],
  takeovers?: readonly TakeoverRequest[] | null,
  activeBotId?: string | null,
): BotTask[] {
  const blocked = blockedTasksForDock(tasks);
  if (blocked.length === 0) return blocked;
  const bid = (activeBotId || '').trim() || (blocked[0]?.botId || '').trim();
  const topTakeover = selectChatBannerTakeover(takeovers, bid);
  if (!topTakeover) return blocked;
  return blocked.filter((tk) => !isTaskCoveredByTopTakeover(tk, topTakeover, takeovers, bid));
}

export interface ChatTakeoverBannerModel {
  headerTitle: string;
  wideTitle: string;
  deviceInfo: string;
  reason: string;
  canExpand: boolean;
  showExpandedDetails: boolean;
  showExpandedDeviceInfo: boolean;
  showReason: boolean;
  showHeaderActions: boolean;
  showHeaderCancel: boolean;
  showExpandedActions: boolean;
}

export function buildChatTakeoverBannerModel(input: {
  titleBase: string;
  deviceName?: string | null;
  botName?: string | null;
  takeoverBotId?: string | null;
  activeBotId?: string | null;
  reason?: string | null;
  compact: boolean;
  expanded: boolean;
}): ChatTakeoverBannerModel {
  const titleBase = (input.titleBase || '').trim();
  const deviceName = (input.deviceName || '').trim();
  const botName = (input.botName || '').trim();
  const showBotSuffix = Boolean(botName && (input.takeoverBotId || '').trim() !== (input.activeBotId || '').trim());
  const deviceParts = [deviceName, showBotSuffix ? botName : ''].filter(
    (part, idx, arr) => Boolean(part) && arr.indexOf(part) === idx,
  );
  const deviceInfo = deviceParts.join(' · ');
  const wideTitle = [titleBase, deviceInfo].filter(Boolean).join(' · ');
  const reason = (input.reason || '').trim();
  const canExpand = input.compact || Boolean(reason) || Boolean(deviceInfo);
  const showExpandedDetails = input.expanded && canExpand;
  return {
    headerTitle: input.compact ? titleBase : wideTitle,
    wideTitle,
    deviceInfo,
    reason,
    canExpand,
    showExpandedDetails,
    showExpandedDeviceInfo: showExpandedDetails && input.compact && Boolean(deviceInfo),
    showReason: showExpandedDetails && Boolean(reason),
    showHeaderActions: !input.compact || !showExpandedDetails,
    showHeaderCancel: !input.compact,
    showExpandedActions: input.compact && showExpandedDetails,
  };
}

function collectTargetEquivalenceKeys(raw: string, desktopTargets?: readonly DesktopTarget[]): Set<string> {
  const keys = new Set<string>();
  const clean = (raw || '').trim();
  if (!clean) return keys;
  keys.add(clean);
  const bare = stripHostPrefix(clean);
  if (bare && bare !== clean) keys.add(bare);
  if (!clean.includes(':') && clean.toLowerCase() !== 'local') {
    keys.add(`host:${clean}`);
  }
  const match = findDesktopTargetMatch(clean, desktopTargets);
  if (match) {
    if (match.id) keys.add(match.id);
    if (match.canonicalId) {
      keys.add(match.canonicalId);
      keys.add(stripHostPrefix(match.canonicalId));
    }
    if (match.hostId) {
      keys.add(match.hostId);
      keys.add(`host:${match.hostId}`);
    }
    if (match.local && !match.virtual) {
      keys.add('local');
    }
  }
  return keys;
}

export function matchesTakeoverTarget(
  to: Pick<TakeoverRequest, 'target' | 'deviceId'> | null | undefined,
  target: string,
  desktopTargets?: readonly DesktopTarget[],
): boolean {
  if (!to) return false;
  const resolvedTo = resolveTakeoverTarget(to);
  const cleanTarget = (target || '').trim() || 'local';
  if (resolvedTo === cleanTarget) return true;
  const toKeys = collectTargetEquivalenceKeys(resolvedTo, desktopTargets);
  const targetKeys = collectTargetEquivalenceKeys(cleanTarget, desktopTargets);
  for (const k of toKeys) {
    if (targetKeys.has(k)) return true;
  }
  return false;
}

const rippleSortTs = (r: Ripple) => isoMsOrZero(r.updatedAt || r.createdAt);
export function upsertRippleList(list: Ripple[], ripple: Ripple): Ripple[] {
  return upsertSortedDescByTs(list, ripple, rippleSortTs);
}
export function formatCloneAttributionLabel(item: { taskAlias?: string; taskTitle?: string; taskId?: string; }, t: (k: string, vars?: Record<string, string | number>) => string): string | null { const alias = item.taskAlias?.trim(); if (alias) { return t('cloneFromBadge', { name: alias }); } const title = item.taskTitle?.trim(); if (title) { return t('cloneSourceBadge', { name: title }); } const taskId = item.taskId?.trim(); if (taskId) { return t('cloneSourceBadge', { name: taskId }); } return null; }

export interface SubtaskMessageOrigin {
  taskId: string;
  stageRef: StageRef;
  title: string;
  durationText: string;
  subtitle: string;
}

export function resolveSubtaskMessageOrigin(
  msg?: Pick<ChatMessage, 'role' | 'stage' | 'durationMs'> | null,
  liveTask?: Pick<BotTask, 'id' | 'title' | 'routineName' | 'alias' | 'prompt' | 'durationMs' | 'replyToBotId'> | null,
): SubtaskMessageOrigin | null {
  if (!msg || msg.role !== 'assistant') return null;
  const ref = msg.stage;
  if (!ref || ref.kind !== 'task') return null;
  const taskId = (ref.taskId || '').trim();
  if (!taskId) return null;
  if (isCrossBotTask(liveTask)) return null;
  const stageTitle = (ref.title || '').trim();
  const liveTitle = liveTask ? taskDisplayTitle(liveTask).trim() : '';
  const title = stageTitle || liveTitle || taskId;
  const durationMs =
    typeof msg.durationMs === 'number' && msg.durationMs > 0
      ? msg.durationMs
      : liveTask?.durationMs;
  const durationText = formatDurationMs(durationMs);
  const subtitle = [title, durationText].filter(Boolean).join(' · ');
  return { taskId, stageRef: ref, title, durationText, subtitle };
}
