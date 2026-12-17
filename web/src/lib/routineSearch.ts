import type { RoutineItem, SettingsData } from '../types';
import { harnessDisplayLabel } from './harnesses.ts';

export type RoutineStatusFilter = 'all' | 'enabled' | 'error' | 'disabled';

export interface RoutineSearchEntry {
  item: RoutineItem;
  botId: string;
  failing: boolean;
  haystack: string;
}

export function isRoutineFailing(rt: RoutineItem): boolean {
  if (rt.running) return false;
  if (typeof rt.hasActiveError === 'boolean') return rt.hasActiveError;
  if (rt.lastRun?.status === 'error') return true;
  return Boolean(rt.watchCommand?.trim() && (rt.watchState?.lastExitCode ?? 0) !== 0);
}

/**
 * Precomputes a lowercase search string and failure flag once per routine so
 * typing in the RoutinesTab search box avoids per-keystroke array allocation,
 * join(), harnessDisplayLabel(), and toLowerCase() across all routines.
 */
export function buildRoutineSearchIndex(
  routines: readonly RoutineItem[],
  botNameById: ReadonlyMap<string, string>,
  settings: SettingsData | null
): RoutineSearchEntry[] {
  const out = new Array<RoutineSearchEntry>(routines.length);
  for (let i = 0; i < routines.length; i += 1) {
    const rt = routines[i];
    const bid = rt.botId || '';
    const bname = rt.botName || botNameById.get(bid) || bid;
    let hay = rt.name || '';
    if (rt.id) hay += ' ' + rt.id;
    if (bid) hay += ' ' + bid;
    if (bname) hay += ' ' + bname;
    if (rt.prompt) hay += ' ' + rt.prompt;
    if (rt.cron) hay += ' ' + rt.cron;
    if (rt.dailyAt) hay += ' ' + rt.dailyAt;
    if (rt.watchCommand) hay += ' ' + rt.watchCommand;
    if (rt.harness) {
      hay += ' ' + rt.harness;
      const hLabel = harnessDisplayLabel(rt.harness, settings);
      if (hLabel && hLabel !== rt.harness) hay += ' ' + hLabel;
    }
    if (rt.model) hay += ' ' + rt.model;
    if (rt.lastRun?.error) hay += ' ' + rt.lastRun.error;
    out[i] = {
      item: rt,
      botId: bid,
      failing: isRoutineFailing(rt),
      haystack: hay.toLowerCase(),
    };
  }
  return out;
}

export function filterRoutineSearchEntries(
  entries: readonly RoutineSearchEntry[],
  botFilter: string,
  statusFilter: RoutineStatusFilter,
  query: string
): RoutineItem[] {
  const q = query.trim().toLowerCase();
  const out: RoutineItem[] = [];
  for (let i = 0; i < entries.length; i += 1) {
    const entry = entries[i];
    if (botFilter && entry.botId !== botFilter) continue;
    if (statusFilter === 'enabled' && !entry.item.enabled) continue;
    if (statusFilter === 'disabled' && entry.item.enabled) continue;
    if (statusFilter === 'error' && !entry.failing) continue;
    if (q && !entry.haystack.includes(q)) continue;
    out.push(entry.item);
  }
  return out;
}
