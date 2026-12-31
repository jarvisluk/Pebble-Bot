export type BotSortMode = 'recent' | 'manual'; export interface BotGroup { id: string; name: string; botIds: string[]; collapsed: boolean; } export interface BotManualEntry { type: 'bot' | 'group'; id: string; } export interface BotListLayoutState { sortMode: BotSortMode; pinnedIds: string[]; groups: BotGroup[]; entries: BotManualEntry[]; } export interface BotLike { id: string; name: string; tag?: string; description?: string; } export type ResolvedManualItem<T extends BotLike> = | { kind: 'bot'; bot: T; } | { kind: 'group'; group: BotGroup; members: T[]; }; export interface ResolvedBotList<T extends BotLike> { pinned: T[]; recentUnpinned: T[]; manualItems: Array<ResolvedManualItem<T>>; searchResults: T[]; isSearching: boolean; showPinnedDivider: boolean; isEmpty: boolean; } const SORT_KEY = 'bothub.botSortMode'; const PINNED_KEY = 'bothub.pinnedBots'; const GROUPS_KEY = 'bothub.botGroups'; const ENTRIES_KEY = 'bothub.botManualEntries';
function dedupe(ids: string[]): string[] { const seen = new Set<string>(); return ids.filter((id) => { if (!id || seen.has(id)) return false; seen.add(id); return true; }); } function dedupeEntries(entries: BotManualEntry[]): BotManualEntry[] { const seen = new Set<string>(); return entries.filter((e) => { const key = `${e.type}:${e.id}`; if (!e.id || seen.has(key)) return false; seen.add(key); return true; }); } export function createEmptyBotListLayout(): BotListLayoutState { return { sortMode: 'recent', pinnedIds: [], groups: [], entries: [] }; }
export function loadBotListLayout(): BotListLayoutState {
  try {
    const rawSort = localStorage.getItem(SORT_KEY); const sortMode: BotSortMode = rawSort === 'manual' ? 'manual' : 'recent'; const pinnedRaw = JSON.parse(localStorage.getItem(PINNED_KEY) || '[]'); const groupsRaw = JSON.parse(localStorage.getItem(GROUPS_KEY) || '[]'); const entriesRaw = JSON.parse(localStorage.getItem(ENTRIES_KEY) || '[]'); const pinnedIds = Array.isArray(pinnedRaw) ? dedupe(pinnedRaw.filter((x): x is string => typeof x === 'string')) : []; const groups: BotGroup[] = Array.isArray(groupsRaw) ? groupsRaw .filter((g): g is Record<string, unknown> => Boolean(g && typeof g === 'object')) .map((g) => ({ id: typeof g.id === 'string' ? g.id : '', name: typeof g.name === 'string' ? g.name : '', botIds: Array.isArray(g.botIds) ? dedupe(g.botIds.filter((x): x is string => typeof x === 'string')) : [], collapsed: Boolean(g.collapsed) })) .filter((g) => g.id && g.name) : []; const entries: BotManualEntry[] = Array.isArray(entriesRaw) ? dedupeEntries(entriesRaw .filter((e): e is Record<string, unknown> => Boolean(e && typeof e === 'object')) .map((e) => ({ type: e.type === 'group' ? 'group' : 'bot', id: typeof e.id === 'string' ? e.id : '' }))) : []; return { sortMode, pinnedIds, groups, entries };
  } catch {
    return createEmptyBotListLayout();
  }
}
let sharedBotListLayout: BotListLayoutState | null = null;
const layoutListeners = new Set<() => void>();
let layoutStorageBound = false;

function notifyLayoutListeners(): void {
  layoutListeners.forEach((fn) => fn());
}

function ensureLayoutStorageListener(): void {
  if (layoutStorageBound || typeof window === 'undefined' || typeof window.addEventListener !== 'function') return;
  layoutStorageBound = true;
  window.addEventListener('storage', (e) => {
    if (e.key && e.key !== SORT_KEY && e.key !== PINNED_KEY && e.key !== GROUPS_KEY && e.key !== ENTRIES_KEY) return;
    sharedBotListLayout = loadBotListLayout();
    notifyLayoutListeners();
  });
}

export function getSharedBotListLayout(): BotListLayoutState {
  if (sharedBotListLayout === null) {
    sharedBotListLayout = loadBotListLayout();
  }
  return sharedBotListLayout;
}

export function setSharedBotListLayout(state: BotListLayoutState, persist = true): void {
  if (persist) {
    try { localStorage.setItem(SORT_KEY, state.sortMode); localStorage.setItem(PINNED_KEY, JSON.stringify(state.pinnedIds)); localStorage.setItem(GROUPS_KEY, JSON.stringify(state.groups)); localStorage.setItem(ENTRIES_KEY, JSON.stringify(state.entries)); } catch {}
  }
  if (sharedBotListLayout === state) return;
  sharedBotListLayout = state;
  notifyLayoutListeners();
}

export function subscribeBotListLayout(listener: () => void): () => void {
  ensureLayoutStorageListener();
  layoutListeners.add(listener);
  return () => {
    layoutListeners.delete(listener);
  };
}

let sharedBotLastTimestamps: Record<string, string> = {};
const lastTimestampsListeners = new Set<() => void>();

export function getSharedBotLastTimestamps(): Record<string, string> {
  return sharedBotLastTimestamps;
}

export function syncSharedBotLastTimestamps(lastMessages: Record<string, { createdAt?: string } | undefined>): void {
  const prev = sharedBotLastTimestamps;
  const prevKeys = Object.keys(prev);
  let nextCount = 0;
  let same = true;
  for (const [id, msg] of Object.entries(lastMessages)) {
    const ts = msg?.createdAt || '';
    if (!ts) continue;
    nextCount += 1;
    if (prev[id] !== ts) same = false;
  }
  if (same && nextCount === prevKeys.length) return;
  const next: Record<string, string> = {};
  for (const [id, msg] of Object.entries(lastMessages)) {
    const ts = msg?.createdAt || '';
    if (ts) next[id] = ts;
  }
  sharedBotLastTimestamps = next;
  lastTimestampsListeners.forEach((fn) => fn());
}

export function subscribeBotLastTimestamps(listener: () => void): () => void {
  lastTimestampsListeners.add(listener);
  return () => {
    lastTimestampsListeners.delete(listener);
  };
}

export function saveBotListLayout(state: BotListLayoutState): void { setSharedBotListLayout(state, true); }
interface BotLayoutIndex {
  pinnedLen: number;
  groupsLen: number;
  entriesLen: number;
  pinnedSet: Set<string>;
  pinnedRank: Map<string, number>;
  groupMap: Map<string, BotGroup>;
  groupedSet: Set<string>;
  groupIdByBotId: Map<string, string>;
  flatManualRank: Map<string, number> | null;
}
const botLayoutIndexCache = new WeakMap<BotListLayoutState, BotLayoutIndex>();
function getBotLayoutIndex(state: BotListLayoutState): BotLayoutIndex {
  const cached = botLayoutIndexCache.get(state);
  if (
    cached &&
    cached.pinnedLen === state.pinnedIds.length &&
    cached.groupsLen === state.groups.length &&
    cached.entriesLen === state.entries.length
  ) {
    return cached;
  }
  const pinnedSet = new Set<string>();
  const pinnedRank = new Map<string, number>();
  for (let i = 0; i < state.pinnedIds.length; i += 1) {
    const id = state.pinnedIds[i];
    pinnedSet.add(id);
    if (!pinnedRank.has(id)) pinnedRank.set(id, i);
  }
  const groupMap = new Map<string, BotGroup>();
  const groupedSet = new Set<string>();
  const groupIdByBotId = new Map<string, string>();
  for (let i = 0; i < state.groups.length; i += 1) {
    const g = state.groups[i];
    groupMap.set(g.id, g);
    for (let j = 0; j < g.botIds.length; j += 1) {
      const bid = g.botIds[j];
      groupedSet.add(bid);
      if (!groupIdByBotId.has(bid)) groupIdByBotId.set(bid, g.id);
    }
  }
  const idx: BotLayoutIndex = {
    pinnedLen: state.pinnedIds.length,
    groupsLen: state.groups.length,
    entriesLen: state.entries.length,
    pinnedSet,
    pinnedRank,
    groupMap,
    groupedSet,
    groupIdByBotId,
    flatManualRank: null,
  };
  botLayoutIndexCache.set(state, idx);
  return idx;
}
function getFlatManualRank(state: BotListLayoutState, idx: BotLayoutIndex): Map<string, number> {
  if (idx.flatManualRank) return idx.flatManualRank;
  const flat = flattenedManualBotIds(state);
  const rank = new Map<string, number>();
  for (let i = 0; i < flat.length; i += 1) {
    rank.set(flat[i], i);
  }
  idx.flatManualRank = rank;
  return rank;
}
export function groupIdForBot(state: BotListLayoutState, botId: string): string | null { return getBotLayoutIndex(state).groupIdByBotId.get(botId) ?? null; } export function flattenedManualBotIds(state: BotListLayoutState): string[] { const out: string[] = []; const seen = new Set<string>(); const groupMap = getBotLayoutIndex(state).groupMap; for (const e of state.entries) { if (e.type === 'group') { const g = groupMap.get(e.id); if (g) { for (const bid of g.botIds) { if (!seen.has(bid)) { seen.add(bid); out.push(bid); } } } } else if (!seen.has(e.id)) { seen.add(e.id); out.push(e.id); } } for (const g of state.groups) { for (const bid of g.botIds) { if (!seen.has(bid)) { seen.add(bid); out.push(bid); } } } return out; }
function materializeEntries(state: BotListLayoutState, allBotIds: string[]): BotListLayoutState { const validBotSet = new Set(allBotIds); const validGroupSet = new Set(state.groups.map((g) => g.id)); const groupedBotSet = new Set(state.groups.flatMap((g) => g.botIds)); const next: BotManualEntry[] = []; const seen = new Set<string>(); for (const e of state.entries) { const key = `${e.type}:${e.id}`; if (e.type === 'group') { if (validGroupSet.has(e.id) && !seen.has(key)) { seen.add(key); next.push(e); } } else if (validBotSet.has(e.id) && !groupedBotSet.has(e.id) && !seen.has(key)) { seen.add(key); next.push(e); } } for (const g of state.groups) { const key = `group:${g.id}`; if (!seen.has(key)) { seen.add(key); next.push({ type: 'group', id: g.id }); } } for (const bid of allBotIds) { const key = `bot:${bid}`; if (!groupedBotSet.has(bid) && !seen.has(key)) { seen.add(key); next.push({ type: 'bot', id: bid }); } } return { ...state, entries: next }; }
export function setSortMode(state: BotListLayoutState, sortMode: BotSortMode): BotListLayoutState { return state.sortMode === sortMode ? state : { ...state, sortMode }; } export function pinnedIdsEqual(a: string[], b: string[]): boolean { if (a.length !== b.length) return false; for (let i = 0; i < a.length; i += 1) { if (a[i] !== b[i]) return false; } return true; } export function setPinnedIds(state: BotListLayoutState, pinnedIds: string[]): BotListLayoutState { const next = dedupe(pinnedIds.filter((x) => typeof x === 'string')); if (pinnedIdsEqual(state.pinnedIds, next)) return state; return { ...state, pinnedIds: next }; } export function togglePinBot(state: BotListLayoutState, botId: string): BotListLayoutState { const exists = state.pinnedIds.includes(botId); const pinnedIds = exists ? state.pinnedIds.filter((id) => id !== botId) : [botId, ...state.pinnedIds]; return { ...state, pinnedIds: dedupe(pinnedIds) }; }
export function reorderPinnedBots(state: BotListLayoutState, draggedId: string, targetId: string, validBotIds: string[]): BotListLayoutState { if (draggedId === targetId) return state; const validSet = new Set(validBotIds); const next = dedupe(state.pinnedIds.filter((id) => validSet.has(id))); const from = next.indexOf(draggedId); const to = next.indexOf(targetId); if (from < 0 || to < 0 || from === to) return state; const [moved] = next.splice(from, 1); next.splice(to, 0, moved); return { ...state, pinnedIds: next }; }
export function createBotGroup(
  state: BotListLayoutState, name: string, allBotIds: string[], initialBotId?: string | null, idOverride?: string
): { state: BotListLayoutState; groupId: string | null; } {
  const trimmed = name.trim(); if (!trimmed) return { state, groupId: null }; const base = materializeEntries(state, allBotIds); const groupId = idOverride || `grp_${Math.random().toString(36).slice(2, 10)}`; let nextPinned = [...base.pinnedIds]; const nextGroups = base.groups.map((g) => ({ ...g, botIds: [...g.botIds] })); const nextEntries = [...base.entries]; let insertAt = 0; const initialMembers: string[] = [];
  if (initialBotId) { nextPinned = nextPinned.filter((id) => id !== initialBotId); const oldGroupIdx = nextGroups.findIndex((g) => g.botIds.includes(initialBotId)); if (oldGroupIdx >= 0) { const oldGroupId = nextGroups[oldGroupIdx].id; nextGroups[oldGroupIdx].botIds = nextGroups[oldGroupIdx].botIds.filter((id) => id !== initialBotId); const entryIdx = nextEntries.findIndex((e) => e.type === 'group' && e.id === oldGroupId); if (entryIdx >= 0) insertAt = entryIdx + 1; } else { const entryIdx = nextEntries.findIndex((e) => e.type === 'bot' && e.id === initialBotId); if (entryIdx >= 0) { insertAt = entryIdx; nextEntries.splice(entryIdx, 1); } } initialMembers.push(initialBotId); } nextGroups.push({ id: groupId, name: trimmed, botIds: initialMembers, collapsed: false }); const clamped = Math.max(0, Math.min(insertAt, nextEntries.length)); nextEntries.splice(clamped, 0, { type: 'group', id: groupId }); return { state: { sortMode: 'manual', pinnedIds: nextPinned, groups: nextGroups, entries: nextEntries }, groupId };
}
export function renameBotGroup(state: BotListLayoutState, groupId: string, name: string): BotListLayoutState { const trimmed = name.trim(); if (!trimmed || !state.groups.some((g) => g.id === groupId)) return state; return { ...state, groups: state.groups.map((g) => (g.id === groupId ? { ...g, name: trimmed } : g)) }; } export function dissolveBotGroup(state: BotListLayoutState, groupId: string): BotListLayoutState { const target = state.groups.find((g) => g.id === groupId); if (!target) return state; const nextGroups = state.groups.filter((g) => g.id !== groupId); const nextEntries = [...state.entries]; const entryIdx = nextEntries.findIndex((e) => e.type === 'group' && e.id === groupId); const replacements: BotManualEntry[] = target.botIds.map((id) => ({ type: 'bot', id })); if (entryIdx >= 0) { nextEntries.splice(entryIdx, 1, ...replacements); } else { nextEntries.push(...replacements); } return { ...state, groups: nextGroups, entries: dedupeEntries(nextEntries) }; }
export function toggleBotGroupCollapsed(state: BotListLayoutState, groupId: string): BotListLayoutState { if (!state.groups.some((g) => g.id === groupId)) return state; return { ...state, groups: state.groups.map((g) => (g.id === groupId ? { ...g, collapsed: !g.collapsed } : g)) }; }
export function moveBotToGroup(
  state: BotListLayoutState, botId: string, groupId: string | null, allBotIds: string[]
): BotListLayoutState {
  const base = materializeEntries(state, allBotIds); const oldGroupId = groupIdForBot(base, botId); if (groupId !== null) { const targetIdx = base.groups.findIndex((g) => g.id === groupId); if (targetIdx < 0) return state; const wasPinned = base.pinnedIds.includes(botId); if (oldGroupId === groupId && !wasPinned) return state; const nextPinned = base.pinnedIds.filter((id) => id !== botId); const nextGroups = base.groups.map((g, idx) => ({ ...g, botIds: idx === targetIdx ? [...g.botIds.filter((id) => id !== botId), botId] : g.botIds.filter((id) => id !== botId) })); const nextEntries = base.entries.filter((e) => !(e.type === 'bot' && e.id === botId)); return { sortMode: 'manual', pinnedIds: nextPinned, groups: nextGroups, entries: nextEntries }; } if (oldGroupId === null) return state; const nextGroups = base.groups.map((g) => ({ ...g, botIds: g.botIds.filter((id) => id !== botId) })); const nextEntries = base.entries.filter((e) => !(e.type === 'bot' && e.id === botId)); const oldEntryIdx = nextEntries.findIndex((e) => e.type === 'group' && e.id === oldGroupId); if (oldEntryIdx >= 0) { nextEntries.splice(oldEntryIdx + 1, 0, { type: 'bot', id: botId }); } else { nextEntries.push({ type: 'bot', id: botId }); } return { ...base, groups: nextGroups, entries: nextEntries };
}
export function reorderManualBot(
  state: BotListLayoutState, draggedId: string, targetBotId: string, allBotIds: string[]
): BotListLayoutState {
  if (draggedId === targetBotId) return state; if (state.pinnedIds.includes(draggedId) || state.pinnedIds.includes(targetBotId)) return state; const base = materializeEntries(state, allBotIds); const nextGroups = base.groups.map((g) => ({ ...g, botIds: [...g.botIds] })); const nextEntries = [...base.entries]; const targetGroupIdx = nextGroups.findIndex((g) => g.botIds.includes(targetBotId)); if (targetGroupIdx >= 0) { const members = nextGroups[targetGroupIdx].botIds; const fromSame = members.indexOf(draggedId); const toSame = members.indexOf(targetBotId); if (fromSame >= 0 && toSame >= 0) { if (fromSame === toSame) return state; const [moved] = members.splice(fromSame, 1); members.splice(toSame, 0, moved); return { ...base, groups: nextGroups }; } for (const g of nextGroups) { g.botIds = g.botIds.filter((id) => id !== draggedId); } const filteredEntries = nextEntries.filter((e) => !(e.type === 'bot' && e.id === draggedId)); const insertAt = nextGroups[targetGroupIdx].botIds.indexOf(targetBotId); if (insertAt >= 0) { nextGroups[targetGroupIdx].botIds.splice(insertAt, 0, draggedId); } else { nextGroups[targetGroupIdx].botIds.push(draggedId); } return { ...base, groups: nextGroups, entries: filteredEntries }; } for (const g of nextGroups) { g.botIds = g.botIds.filter((id) => id !== draggedId); } const from = nextEntries.findIndex((e) => e.type === 'bot' && e.id === draggedId); const to = nextEntries.findIndex((e) => e.type === 'bot' && e.id === targetBotId);
  if (from >= 0 && to >= 0) { if (from === to) return state; const [moved] = nextEntries.splice(from, 1); nextEntries.splice(to, 0, moved); return { ...base, groups: nextGroups, entries: nextEntries }; } const filteredEntries = nextEntries.filter((e) => !(e.type === 'bot' && e.id === draggedId)); const targetPos = filteredEntries.findIndex((e) => e.type === 'bot' && e.id === targetBotId); if (targetPos >= 0) { filteredEntries.splice(targetPos, 0, { type: 'bot', id: draggedId }); } else { filteredEntries.push({ type: 'bot', id: draggedId }); } return { ...base, groups: nextGroups, entries: filteredEntries };
}
export function reorderManualGroup(state: BotListLayoutState, draggedGroupId: string, targetEntry: BotManualEntry, allBotIds: string[]): BotListLayoutState { if (targetEntry.type === 'group' && targetEntry.id === draggedGroupId) return state; const base = materializeEntries(state, allBotIds); const nextEntries = [...base.entries]; const from = nextEntries.findIndex((e) => e.type === 'group' && e.id === draggedGroupId); const to = nextEntries.findIndex((e) => e.type === targetEntry.type && e.id === targetEntry.id); if (from < 0 || to < 0 || from === to) return state; const [moved] = nextEntries.splice(from, 1); nextEntries.splice(to, 0, moved); return { ...base, entries: nextEntries }; }
function compareDescTimestamp(ta: string, tb: string): number {
  if (ta === tb) return 0;
  return ta < tb ? 1 : -1;
}

interface CachedBotSearchFields {
  bot: BotLike;
  rawName: string;
  rawTag: string | undefined;
  rawId: string;
  rawDesc: string | undefined;
  name: string;
  tag: string;
  id: string;
  desc: string;
}
const botListSearchIndexCache = new WeakMap<BotLike[], CachedBotSearchFields[]>();
function buildBotSearchFields(b: BotLike): CachedBotSearchFields {
  return {
    bot: b,
    rawName: b.name,
    rawTag: b.tag,
    rawId: b.id,
    rawDesc: b.description,
    name: b.name.toLowerCase(),
    tag: b.tag ? b.tag.toLowerCase() : '',
    id: b.id.toLowerCase(),
    desc: b.description ? b.description.toLowerCase() : '',
  };
}
function getBotListSearchIndex(bots: BotLike[]): CachedBotSearchFields[] {
  let arr = botListSearchIndexCache.get(bots);
  if (!arr || arr.length !== bots.length) {
    arr = new Array<CachedBotSearchFields>(bots.length);
    for (let i = 0; i < bots.length; i += 1) {
      arr[i] = buildBotSearchFields(bots[i]);
    }
    botListSearchIndexCache.set(bots, arr);
    return arr;
  }
  for (let i = 0; i < bots.length; i += 1) {
    const b = bots[i];
    const f = arr[i];
    if (
      f.bot !== b ||
      f.rawName !== b.name ||
      f.rawTag !== b.tag ||
      f.rawId !== b.id ||
      f.rawDesc !== b.description
    ) {
      arr[i] = buildBotSearchFields(b);
    }
  }
  return arr;
}

export function resolveBotList<T extends BotLike>(
  state: BotListLayoutState, bots: T[], lastTimestamps: Record<string, string>, query: string
): ResolvedBotList<T> {
  const q = query.trim().toLowerCase();
  if (q) {
    const index = getBotListSearchIndex(bots);
    const matched: T[] = [];
    for (let i = 0; i < bots.length; i += 1) {
      const f = index[i];
      if (
        f.name.includes(q) ||
        (f.tag && f.tag.includes(q)) ||
        f.id.includes(q) ||
        (f.desc && f.desc.includes(q))
      ) {
        matched.push(bots[i]);
      }
    }
    if (matched.length > 1) {
      const hasPinned = state.pinnedIds.length > 0;
      if (!hasPinned && state.sortMode !== 'manual') {
        let alreadySorted = true;
        for (let i = 1; i < matched.length; i += 1) {
          const ta = lastTimestamps[matched[i - 1].id] || '';
          const tb = lastTimestamps[matched[i].id] || '';
          if (ta < tb) {
            alreadySorted = false;
            break;
          }
        }
        if (!alreadySorted) {
          matched.sort((a, b) => {
            const ta = lastTimestamps[a.id] || '';
            const tb = lastTimestamps[b.id] || '';
            if (ta !== tb) return compareDescTimestamp(ta, tb);
            return 0;
          });
        }
      } else {
        const layoutIdx = getBotLayoutIndex(state);
        const pinnedRank = hasPinned ? layoutIdx.pinnedRank : null;
        const flatRank =
          state.sortMode === 'manual'
            ? getFlatManualRank(state, layoutIdx)
            : null;
        matched.sort((a, b) => {
          if (pinnedRank) {
            const ap = pinnedRank.get(a.id);
            const bp = pinnedRank.get(b.id);
            if (ap !== undefined && bp !== undefined) return ap - bp;
            if (ap !== undefined) return -1;
            if (bp !== undefined) return 1;
          }
          if (flatRank) {
            const ma = flatRank.get(a.id);
            const mb = flatRank.get(b.id);
            if (ma !== undefined && mb !== undefined) return ma - mb;
            if (ma !== undefined) return -1;
            if (mb !== undefined) return 1;
            return 0;
          }
          const ta = lastTimestamps[a.id] || '';
          const tb = lastTimestamps[b.id] || '';
          if (ta !== tb) return compareDescTimestamp(ta, tb);
          return 0;
        });
      }
    }
    return { pinned: [], recentUnpinned: [], manualItems: [], searchResults: matched, isSearching: true, showPinnedDivider: false, isEmpty: matched.length === 0 };
  }
  if (state.sortMode === 'recent') {
    const pinned: T[] = [];
    const recentUnpinned: T[] = [];
    if (state.pinnedIds.length === 0) {
      for (let i = 0; i < bots.length; i += 1) {
        recentUnpinned.push(bots[i]);
      }
    } else {
      const pinnedSet = getBotLayoutIndex(state).pinnedSet;
      const pinnedById = new Map<string, T>();
      for (let i = 0; i < bots.length; i += 1) {
        const b = bots[i];
        if (pinnedSet.has(b.id)) pinnedById.set(b.id, b);
        else recentUnpinned.push(b);
      }
      for (let i = 0; i < state.pinnedIds.length; i += 1) {
        const b = pinnedById.get(state.pinnedIds[i]);
        if (b) pinned.push(b);
      }
    }
    let alreadySorted = true;
    for (let i = 1; i < recentUnpinned.length; i += 1) {
      const ta = lastTimestamps[recentUnpinned[i - 1].id] || '';
      const tb = lastTimestamps[recentUnpinned[i].id] || '';
      if (ta < tb) {
        alreadySorted = false;
        break;
      }
    }
    if (!alreadySorted) {
      recentUnpinned.sort((a, b) => {
        const ta = lastTimestamps[a.id] || '';
        const tb = lastTimestamps[b.id] || '';
        if (ta !== tb) return compareDescTimestamp(ta, tb);
        return 0;
      });
    }
    return { pinned, recentUnpinned, manualItems: [], searchResults: [], isSearching: false, showPinnedDivider: pinned.length > 0 && recentUnpinned.length > 0, isEmpty: pinned.length === 0 && recentUnpinned.length === 0 };
  }
  const layoutIdx = getBotLayoutIndex(state);
  const byId = new Map<string, T>();
  for (let i = 0; i < bots.length; i += 1) {
    byId.set(bots[i].id, bots[i]);
  }
  const pinned: T[] = [];
  const pinnedSet = new Set<string>();
  for (let i = 0; i < state.pinnedIds.length; i += 1) {
    const b = byId.get(state.pinnedIds[i]);
    if (b) {
      pinned.push(b);
      pinnedSet.add(b.id);
    }
  }
  const groupMap = layoutIdx.groupMap;
  const groupedSet = layoutIdx.groupedSet;
  const emittedGroups = new Set<string>();
  const emittedBots = new Set<string>();
  const manualItems: Array<ResolvedManualItem<T>> = [];
  const collectGroupMembers = (botIds: readonly string[]): T[] => {
    const members: T[] = [];
    for (let i = 0; i < botIds.length; i += 1) {
      const bid = botIds[i];
      if (pinnedSet.has(bid) || emittedBots.has(bid)) continue;
      const b = byId.get(bid);
      if (b) {
        emittedBots.add(bid);
        members.push(b);
      }
    }
    return members;
  };
  for (let i = 0; i < state.entries.length; i += 1) {
    const e = state.entries[i];
    if (e.type === 'group') {
      const g = groupMap.get(e.id);
      if (!g || emittedGroups.has(g.id)) continue;
      emittedGroups.add(g.id);
      manualItems.push({ kind: 'group', group: g, members: collectGroupMembers(g.botIds) });
    } else {
      if (pinnedSet.has(e.id) || groupedSet.has(e.id) || emittedBots.has(e.id)) continue;
      const b = byId.get(e.id);
      if (b) {
        emittedBots.add(e.id);
        manualItems.push({ kind: 'bot', bot: b });
      }
    }
  }
  for (let i = 0; i < state.groups.length; i += 1) {
    const g = state.groups[i];
    if (emittedGroups.has(g.id)) continue;
    emittedGroups.add(g.id);
    manualItems.push({ kind: 'group', group: g, members: collectGroupMembers(g.botIds) });
  }
  for (const b of bots) { if (!pinnedSet.has(b.id) && !emittedBots.has(b.id)) { emittedBots.add(b.id); manualItems.push({ kind: 'bot', bot: b }); } } return { pinned, recentUnpinned: [], manualItems, searchResults: [], isSearching: false, showPinnedDivider: pinned.length > 0 && manualItems.length > 0, isEmpty: pinned.length === 0 && manualItems.length === 0 };
}

export function flattenResolvedBotList<T extends BotLike>(resolved: ResolvedBotList<T>): T[] {
  if (resolved.isSearching) return resolved.searchResults;
  const out: T[] = [];
  for (let i = 0; i < resolved.pinned.length; i += 1) {
    out.push(resolved.pinned[i]);
  }
  if (resolved.recentUnpinned.length > 0) {
    for (let i = 0; i < resolved.recentUnpinned.length; i += 1) {
      out.push(resolved.recentUnpinned[i]);
    }
    return out;
  }
  for (let i = 0; i < resolved.manualItems.length; i += 1) {
    const item = resolved.manualItems[i];
    if (item.kind === 'bot') {
      out.push(item.bot);
    } else {
      for (let j = 0; j < item.members.length; j += 1) {
        out.push(item.members[j]);
      }
    }
  }
  return out;
}

export function resolveOrderedBots<T extends BotLike>(
  state: BotListLayoutState,
  bots: T[],
  lastTimestamps: Record<string, string>,
  query = '',
): T[] {
  return flattenResolvedBotList(resolveBotList(state, bots, lastTimestamps, query));
}
