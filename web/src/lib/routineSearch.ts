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

interface RoutineFilterCacheEntry {
  len: number;
  firstRef: RoutineSearchEntry;
  lastRef: RoutineSearchEntry;
  firstBotId: string;
  lastBotId: string;
  firstEnabled: boolean;
  lastEnabled: boolean;
  firstFailing: boolean;
  lastFailing: boolean;
  result: RoutineItem[];
}

interface RoutineFilterSlot {
  byKey: Map<string, RoutineFilterCacheEntry>;
  lastBotFilter: string;
  lastStatusFilter: RoutineStatusFilter;
  lastQuery: string;
  lastEntry: RoutineFilterCacheEntry;
}

const routineFilterCache = new WeakMap<readonly RoutineSearchEntry[], RoutineFilterSlot>();
const ROUTINE_FILTER_CACHE_LIMIT = 16;

function matchesRoutineCache(
  cached: RoutineFilterCacheEntry | undefined,
  len: number,
  first: RoutineSearchEntry,
  last: RoutineSearchEntry,
): cached is RoutineFilterCacheEntry {
  return Boolean(
    cached &&
      cached.len === len &&
      cached.firstRef === first &&
      cached.lastRef === last &&
      cached.firstBotId === first.botId &&
      cached.lastBotId === last.botId &&
      cached.firstEnabled === Boolean(first.item.enabled) &&
      cached.lastEnabled === Boolean(last.item.enabled) &&
      cached.firstFailing === first.failing &&
      cached.lastFailing === last.failing,
  );
}

export function filterRoutineSearchEntries(
  entries: readonly RoutineSearchEntry[],
  botFilter: string,
  statusFilter: RoutineStatusFilter,
  query: string
): RoutineItem[] {
  const len = entries.length;
  if (len === 0) return [];
  const first = entries[0];
  const last = entries[len - 1];
  let slot = routineFilterCache.get(entries);
  if (
    slot &&
    slot.lastBotFilter === botFilter &&
    slot.lastStatusFilter === statusFilter &&
    slot.lastQuery === query &&
    matchesRoutineCache(slot.lastEntry, len, first, last)
  ) {
    return slot.lastEntry.result;
  }
  const q = query.trim().toLowerCase();
  const key = `${botFilter}\u0000${statusFilter}\u0000${q}`;
  if (slot) {
    const cached = slot.byKey.get(key);
    if (matchesRoutineCache(cached, len, first, last)) {
      slot.lastBotFilter = botFilter;
      slot.lastStatusFilter = statusFilter;
      slot.lastQuery = query;
      slot.lastEntry = cached;
      return cached.result;
    }
  }
  const out: RoutineItem[] = [];
  for (let i = 0; i < len; i += 1) {
    const entry = entries[i];
    if (botFilter && entry.botId !== botFilter) continue;
    if (statusFilter === 'enabled' && !entry.item.enabled) continue;
    if (statusFilter === 'disabled' && entry.item.enabled) continue;
    if (statusFilter === 'error' && !entry.failing) continue;
    if (q && !entry.haystack.includes(q)) continue;
    out.push(entry.item);
  }
  const cacheEntry: RoutineFilterCacheEntry = {
    len,
    firstRef: first,
    lastRef: last,
    firstBotId: first.botId,
    lastBotId: last.botId,
    firstEnabled: Boolean(first.item.enabled),
    lastEnabled: Boolean(last.item.enabled),
    firstFailing: first.failing,
    lastFailing: last.failing,
    result: out,
  };
  if (!slot) {
    const byKey = new Map<string, RoutineFilterCacheEntry>();
    byKey.set(key, cacheEntry);
    routineFilterCache.set(entries, {
      byKey,
      lastBotFilter: botFilter,
      lastStatusFilter: statusFilter,
      lastQuery: query,
      lastEntry: cacheEntry,
    });
  } else {
    if (slot.byKey.size >= ROUTINE_FILTER_CACHE_LIMIT && !slot.byKey.has(key)) {
      slot.byKey.clear();
    }
    slot.byKey.set(key, cacheEntry);
    slot.lastBotFilter = botFilter;
    slot.lastStatusFilter = statusFilter;
    slot.lastQuery = query;
    slot.lastEntry = cacheEntry;
  }
  return out;
}
