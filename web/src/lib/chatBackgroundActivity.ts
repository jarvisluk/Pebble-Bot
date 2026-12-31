import type { BotTask, ChatMessage, Ripple } from '../types';
import type { CollabGroupStatus, CollabTimelineEntry, TimelineEntry } from './chatTimeline.ts';
import {
  isCrossBotTask,
  isRippleActive,
  isSubBotBlocked,
  isSubBotRunning,
  isTaskPendingSummary,
  isTaskStalled,
} from './tasks.ts';

export const BACKGROUND_ACTIVITY_MIN_GROUP_SIZE = 2;

export type BackgroundActivityCategory =
  | 'running'
  | 'cross_bot'
  | 'completed'
  | 'cancelled'
  | 'failed';

export interface BackgroundActivityCounts {
  total: number;
  running: number;
  crossBot: number;
  completed: number;
  cancelled: number;
  failed: number;
  /** True when at least one item is actively running (including a running cross-bot collab). */
  hasActiveRunning: boolean;
}

export type ChatStreamInputItem =
  | {
      kind: 'entry';
      entry: TimelineEntry;
      key: string;
      vrole: 'me' | 'bot' | 'sys';
      origIdx: number;
    }
  | {
      kind: 'live_task';
      task: BotTask;
      key: string;
      vrole: 'bot';
      origIdx: number;
    };

export interface BackgroundActivityClassification {
  isBackground: true;
  category: BackgroundActivityCategory;
  isActiveRunning: boolean;
  /** Stable segment anchor ID (survives live_task -> stage promotion and streaming appends). */
  anchorId: string;
  createdAt: string;
  messageIds: string[];
}

export type ChatStreamClassification =
  | BackgroundActivityClassification
  | { isBackground: false; hidden: boolean };

export interface BgActivityGroupItem {
  item: ChatStreamInputItem;
  classification: BackgroundActivityClassification;
}

export interface BgActivityGroupEntry {
  kind: 'bg_activity';
  /** Stable expand/collapse key derived from the first item's anchorId (`bg:<anchorId>`). */
  key: string;
  vrole: 'bot';
  origIdx: number;
  endOrigIdx: number;
  createdAt: string;
  items: BgActivityGroupItem[];
  counts: BackgroundActivityCounts;
  messageIds: string[];
}

export type ChatDisplayEntry = ChatStreamInputItem | BgActivityGroupEntry;

export interface ClassifyStreamContext {
  taskById?: ReadonlyMap<string, BotTask>;
  rippleById?: ReadonlyMap<string, Ripple>;
  collabStatusById?: ReadonlyMap<string, CollabGroupStatus>;
  resolveCollabStatus?: (entry: CollabTimelineEntry) => CollabGroupStatus;
  showTools?: boolean;
  showSubagents?: boolean;
}

export interface GroupBackgroundActivityOptions extends ClassifyStreamContext {
  /** Input indices before which a non-foldable boundary sits (e.g. unread divider, live turn, blocking prompt). */
  boundaryBeforeIndices?: ReadonlySet<number>;
  /** Minimum contiguous background items required to fold into one summary bar (defaults to 2). */
  minGroupSize?: number;
}

export interface BackgroundActivitySummaryView {
  title: string;
  neutralParts: string[];
  failedLabel: string | null;
  hasFailed: boolean;
  hasActiveRunning: boolean;
  plainText: string;
}

const TASK_CANCELLED_TEXT_RE = /^\s*Task cancelled\b/i;

function hasNonWhitespaceText(s?: string): boolean {
  if (!s) return false;
  for (let i = 0; i < s.length; i += 1) {
    const c = s.charCodeAt(i);
    if (c > 32) return true;
  }
  return false;
}

export function classifyTaskActivityCategory(
  task?: Pick<BotTask, 'status' | 'stalledAt' | 'pendingSummary'> | null,
  fallbackStatus?: string,
): { category: BackgroundActivityCategory; isActiveRunning: boolean } {
  const status = (task?.status || fallbackStatus || 'completed').trim().toLowerCase();
  if (
    isSubBotRunning(status) ||
    isSubBotBlocked(status, task?.stalledAt) ||
    isTaskStalled(task) ||
    isTaskPendingSummary(task) ||
    status === 'queued' ||
    status === 'waiting'
  ) {
    return { category: 'running', isActiveRunning: true };
  }
  if (status === 'failed') {
    return { category: 'failed', isActiveRunning: false };
  }
  if (status === 'cancelled') {
    return { category: 'cancelled', isActiveRunning: false };
  }
  return { category: 'completed', isActiveRunning: false };
}

export function classifyRippleActivityCategory(
  ripple?: Pick<Ripple, 'status'> | null,
  fallbackStatus?: string,
): { category: BackgroundActivityCategory; isActiveRunning: boolean } {
  const status = (ripple?.status || fallbackStatus || 'active').trim().toLowerCase();
  if (status === 'failed') {
    return { category: 'failed', isActiveRunning: false };
  }
  if (status === 'cancelled') {
    return { category: 'cancelled', isActiveRunning: false };
  }
  if (status === 'completed') {
    return { category: 'completed', isActiveRunning: false };
  }
  if (isRippleActive(status)) {
    return { category: 'running', isActiveRunning: true };
  }
  return { category: 'completed', isActiveRunning: false };
}

export function classifyStreamInputItem(
  item: ChatStreamInputItem,
  ctx: ClassifyStreamContext = {},
): ChatStreamClassification {
  const showTools = ctx.showTools ?? true;
  const showSubagents = ctx.showSubagents ?? true;

  if (item.kind === 'live_task') {
    if (!showSubagents || isCrossBotTask(item.task)) {
      return { isBackground: false, hidden: true };
    }
    const { category, isActiveRunning } = classifyTaskActivityCategory(item.task);
    return {
      isBackground: true,
      category,
      isActiveRunning,
      anchorId: `task:${item.task.id}`,
      createdAt: item.task.createdAt || '',
      messageIds: [],
    };
  }

  const entry = item.entry;
  if (entry.kind === 'collab') {
    const status =
      ctx.collabStatusById?.get(entry.id) ??
      ctx.resolveCollabStatus?.(entry) ??
      'completed';
    const messageIds: string[] = [];
    for (let i = 0; i < entry.items.length; i += 1) {
      if (entry.items[i].id) messageIds.push(entry.items[i].id);
    }
    return {
      isBackground: true,
      category: status === 'failed' ? 'failed' : 'cross_bot',
      isActiveRunning: status === 'running',
      anchorId: `collab:${entry.id}`,
      createdAt: entry.createdAt || '',
      messageIds,
    };
  }

  const m: ChatMessage = entry.msg;
  if (m.role === 'stage' && m.stage) {
    if (m.stage.kind === 'task' && m.stage.taskId) {
      const stageTask = ctx.taskById?.get(m.stage.taskId);
      if (isCrossBotTask(stageTask) || !showSubagents) {
        return { isBackground: false, hidden: true };
      }
      const { category, isActiveRunning } = classifyTaskActivityCategory(stageTask, m.stage.subtitle);
      return {
        isBackground: true,
        category,
        isActiveRunning,
        anchorId: `task:${m.stage.taskId}`,
        createdAt: m.createdAt || '',
        messageIds: m.id ? [m.id] : [],
      };
    }
    if (m.stage.kind === 'ripple' && m.stage.rippleId) {
      if (!showSubagents) {
        return { isBackground: false, hidden: true };
      }
      const stageRipple = ctx.rippleById?.get(m.stage.rippleId);
      const { category, isActiveRunning } = classifyRippleActivityCategory(stageRipple, m.stage.subtitle);
      return {
        isBackground: true,
        category,
        isActiveRunning,
        anchorId: `ripple:${m.stage.rippleId}`,
        createdAt: m.createdAt || '',
        messageIds: m.id ? [m.id] : [],
      };
    }
    return { isBackground: false, hidden: false };
  }

  if (m.role === 'system' && m.from === 'error' && m.stage?.taskId) {
    const stageTask = ctx.taskById?.get(m.stage.taskId);
    const isCancelled =
      stageTask?.status === 'cancelled' || TASK_CANCELLED_TEXT_RE.test(m.text || '');
    return {
      isBackground: true,
      category: isCancelled ? 'cancelled' : 'failed',
      isActiveRunning: false,
      anchorId: `msg:${m.id}`,
      createdAt: m.createdAt || '',
      messageIds: m.id ? [m.id] : [],
    };
  }

  if (m.role === 'agent_reply' && !showTools) {
    const isLegacyTextOnly =
      (!m.tools || !m.tools.some(Boolean)) && hasNonWhitespaceText(m.text);
    if (!isLegacyTextOnly) {
      return { isBackground: false, hidden: true };
    }
  }

  return { isBackground: false, hidden: false };
}

export function summarizeBackgroundActivityCounts(
  items: ReadonlyArray<{
    classification: Pick<BackgroundActivityClassification, 'category' | 'isActiveRunning'>;
  }>,
): BackgroundActivityCounts {
  let running = 0;
  let crossBot = 0;
  let completed = 0;
  let cancelled = 0;
  let failed = 0;
  let hasActiveRunning = false;

  for (let i = 0; i < items.length; i += 1) {
    const cls = items[i].classification;
    if (cls.isActiveRunning) hasActiveRunning = true;
    switch (cls.category) {
      case 'running':
        running += 1;
        break;
      case 'cross_bot':
        crossBot += 1;
        break;
      case 'completed':
        completed += 1;
        break;
      case 'cancelled':
        cancelled += 1;
        break;
      case 'failed':
        failed += 1;
        break;
    }
  }

  return {
    total: items.length,
    running,
    crossBot,
    completed,
    cancelled,
    failed,
    hasActiveRunning,
  };
}

export function groupBackgroundActivityStream(
  items: readonly ChatStreamInputItem[],
  options: GroupBackgroundActivityOptions = {},
): ChatDisplayEntry[] {
  const len = items.length;
  if (len === 0) return [];
  const minGroupSize = Math.max(2, options.minGroupSize ?? BACKGROUND_ACTIVITY_MIN_GROUP_SIZE);
  const boundaries = options.boundaryBeforeIndices;
  const out: ChatDisplayEntry[] = [];
  let run: BgActivityGroupItem[] = [];

  const flushRun = () => {
    if (run.length === 0) return;
    if (run.length < minGroupSize) {
      for (let k = 0; k < run.length; k += 1) {
        out.push(run[k].item);
      }
      run = [];
      return;
    }
    const first = run[0];
    const last = run[run.length - 1];
    const counts = summarizeBackgroundActivityCounts(run);
    const messageIds: string[] = [];
    for (let k = 0; k < run.length; k += 1) {
      const ids = run[k].classification.messageIds;
      for (let j = 0; j < ids.length; j += 1) {
        messageIds.push(ids[j]);
      }
    }
    out.push({
      kind: 'bg_activity',
      key: `bg:${first.classification.anchorId}`,
      vrole: 'bot',
      origIdx: first.item.origIdx,
      endOrigIdx: last.item.origIdx,
      createdAt: first.classification.createdAt,
      items: run,
      counts,
      messageIds,
    });
    run = [];
  };

  for (let i = 0; i < len; i += 1) {
    if (boundaries?.has(i)) {
      flushRun();
    }
    const item = items[i];
    const cls = classifyStreamInputItem(item, options);
    if (!cls.isBackground) {
      if (cls.hidden) continue;
      flushRun();
      out.push(item);
      continue;
    }
    run.push({ item, classification: cls });
  }
  flushRun();
  return out;
}

export function buildBackgroundActivitySummaryParts(
  counts: BackgroundActivityCounts,
  t: (key: string, vars?: Record<string, string | number>) => string,
): BackgroundActivitySummaryView {
  const title = t('chatBgActivityTitle');
  const neutralParts: string[] = [];
  if (counts.running > 0) {
    neutralParts.push(t('chatBgActivityRunning', { count: counts.running }));
  }
  if (counts.crossBot > 0) {
    neutralParts.push(t('chatBgActivityCrossBot', { count: counts.crossBot }));
  }
  if (counts.completed > 0) {
    neutralParts.push(t('chatBgActivityCompleted', { count: counts.completed }));
  }
  if (counts.cancelled > 0) {
    neutralParts.push(t('chatBgActivityCancelled', { count: counts.cancelled }));
  }
  const hasFailed = counts.failed > 0;
  const failedLabel = hasFailed ? t('chatBgActivityFailed', { count: counts.failed }) : null;
  const allParts = [title, ...neutralParts, ...(failedLabel ? [failedLabel] : [])];
  return {
    title,
    neutralParts,
    failedLabel,
    hasFailed,
    hasActiveRunning: counts.hasActiveRunning,
    plainText: allParts.join(' · '),
  };
}

export function isBackgroundActivityExpanded(
  expandedMap: Readonly<Record<string, boolean>>,
  groupKey: string,
): boolean {
  return Boolean(groupKey && expandedMap[groupKey]);
}

export function toggleBackgroundActivityExpanded(
  expandedMap: Readonly<Record<string, boolean>>,
  groupKey: string,
): Record<string, boolean> {
  if (!groupKey) return { ...expandedMap };
  const next = { ...expandedMap };
  if (next[groupKey]) {
    delete next[groupKey];
  } else {
    next[groupKey] = true;
  }
  return next;
}

export function findBackgroundActivityGroupForMessage(
  entries: readonly ChatDisplayEntry[],
  messageId: string,
): BgActivityGroupEntry | null {
  if (!messageId) return null;
  for (let i = 0; i < entries.length; i += 1) {
    const entry = entries[i];
    if (entry.kind === 'bg_activity' && entry.messageIds.includes(messageId)) {
      return entry;
    }
  }
  return null;
}
