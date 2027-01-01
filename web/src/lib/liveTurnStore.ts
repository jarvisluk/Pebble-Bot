import { useCallback, useSyncExternalStore } from 'react';
import type { LiveTurnMap, LiveTurnState } from './liveTurn';

export type SidebarLiveTurnSummary = Pick<LiveTurnState, 'lastTool' | 'interimKind'>;
export type SidebarLiveTurnsMap = Record<string, SidebarLiveTurnSummary>;

export interface LiveTurnMeta {
  turnId: string;
  sessionId?: string;
  turn?: number;
  startedAt: number;
  afterMessageId?: string;
  hasOutput: boolean;
}

function hasNonWhitespace(s?: string): boolean {
  if (!s) return false;
  for (let i = 0; i < s.length; i += 1) {
    const c = s.charCodeAt(i);
    if (c > 32) return true;
    if (c !== 32 && c !== 10 && c !== 13 && c !== 9 && c !== 11 && c !== 12) return true;
  }
  return false;
}

function computeLiveTurnHasOutput(lt: LiveTurnState | undefined): boolean {
  if (!lt) return false;
  if (hasNonWhitespace(lt.text)) return true;
  if (hasNonWhitespace(lt.interimText)) return true;
  if ((lt.toolCount ?? 0) > 0) return true;
  if (lt.steps && lt.steps.length > 0) return true;
  if (lt.segments && lt.segments.length > 0) return true;
  return false;
}

function toLiveTurnMeta(
  lt: LiveTurnState | undefined,
  prevMeta?: LiveTurnMeta,
  prevLt?: LiveTurnState,
): LiveTurnMeta | undefined {
  if (!lt) return undefined;
  const turnId = lt.turnId || '';
  const startedAt = lt.startedAt ?? 0;
  // Fast path: during monotonic streaming appends on the same turn, reuse
  // hasOutput: true without re-scanning up to 64 KB of text for whitespace.
  const hasOutput =
    prevMeta &&
    prevMeta.hasOutput &&
    prevMeta.turnId === turnId &&
    prevLt &&
    ((lt.text && lt.text.length >= prevLt.text.length) ||
      (lt.interimText && lt.interimText.length >= prevLt.interimText.length) ||
      (lt.toolCount ?? 0) > 0 ||
      (lt.steps && lt.steps.length > 0) ||
      (lt.segments && lt.segments.length > 0))
      ? true
      : computeLiveTurnHasOutput(lt);
  if (
    prevMeta &&
    prevMeta.turnId === turnId &&
    prevMeta.sessionId === lt.sessionId &&
    prevMeta.turn === lt.turn &&
    prevMeta.startedAt === startedAt &&
    prevMeta.afterMessageId === lt.afterMessageId &&
    prevMeta.hasOutput === hasOutput
  ) {
    return prevMeta;
  }
  return {
    turnId,
    sessionId: lt.sessionId,
    turn: lt.turn,
    startedAt,
    afterMessageId: lt.afterMessageId,
    hasOutput,
  };
}

type Listener = () => void;

const EMPTY_SIDEBAR_LIVE_TURNS: SidebarLiveTurnsMap = {};
const EMPTY_LIVE_TURN_MAP: LiveTurnMap = {};

function notifySet(set: Set<Listener> | undefined): void {
  if (!set || set.size === 0) return;
  for (const listener of set) {
    listener();
  }
}

export class LiveTurnStore {
  private map: LiveTurnMap = EMPTY_LIVE_TURN_MAP;
  private sidebarSnapshot: SidebarLiveTurnsMap = EMPTY_SIDEBAR_LIVE_TURNS;
  private readonly botListeners = new Map<string, Set<Listener>>();
  private readonly metaListeners = new Map<string, Set<Listener>>();
  private readonly metaCache = new Map<string, LiveTurnMeta>();
  private readonly sidebarListeners = new Set<Listener>();
  private readonly globalListeners = new Set<Listener>();

  getSnapshot = (): LiveTurnMap => this.map;

  getLiveTurn = (botId?: string | null): LiveTurnState | undefined => {
    if (!botId) return undefined;
    return this.map[botId];
  };

  getLiveTurnMeta = (botId?: string | null): LiveTurnMeta | undefined => {
    if (!botId) return undefined;
    return this.metaCache.get(botId);
  };

  getSidebarSnapshot = (): SidebarLiveTurnsMap => this.sidebarSnapshot;

  subscribe = (listener: Listener): (() => void) => {
    this.globalListeners.add(listener);
    return () => {
      this.globalListeners.delete(listener);
    };
  };

  subscribeBot = (botId: string | null | undefined, listener: Listener): (() => void) => {
    const key = botId || '';
    if (!key) return () => {};
    let set = this.botListeners.get(key);
    if (!set) {
      set = new Set();
      this.botListeners.set(key, set);
    }
    set.add(listener);
    return () => {
      const current = this.botListeners.get(key);
      if (!current) return;
      current.delete(listener);
      if (current.size === 0) {
        this.botListeners.delete(key);
      }
    };
  };

  subscribeBotMeta = (botId: string | null | undefined, listener: Listener): (() => void) => {
    const key = botId || '';
    if (!key) return () => {};
    let set = this.metaListeners.get(key);
    if (!set) {
      set = new Set();
      this.metaListeners.set(key, set);
    }
    set.add(listener);
    return () => {
      const current = this.metaListeners.get(key);
      if (!current) return;
      current.delete(listener);
      if (current.size === 0) {
        this.metaListeners.delete(key);
      }
    };
  };

  subscribeSidebar = (listener: Listener): (() => void) => {
    this.sidebarListeners.add(listener);
    return () => {
      this.sidebarListeners.delete(listener);
    };
  };

  update = (updater: (prev: LiveTurnMap) => LiveTurnMap): void => {
    const prev = this.map;
    const next = updater(prev);
    if (next === prev) return;
    this.commit(prev, next);
  };

  replaceAll = (next: LiveTurnMap): void => {
    const prev = this.map;
    if (next === prev) return;
    this.commit(prev, next);
  };

  setBot = (botId: string, state: LiveTurnState | undefined): void => {
    if (!botId) return;
    const prev = this.map;
    const cur = prev[botId];
    if (cur === state) return;
    if (state === undefined) {
      if (!(botId in prev)) return;
      const next: LiveTurnMap = { ...prev };
      delete next[botId];
      this.commitSingleBot(botId, cur, undefined, Object.keys(next).length === 0 ? EMPTY_LIVE_TURN_MAP : next);
      return;
    }
    const next: LiveTurnMap = { ...prev, [botId]: state };
    this.commitSingleBot(botId, cur, state, next);
  };

  updateBot = (
    botId: string,
    updater: (prev: LiveTurnState | undefined) => LiveTurnState | undefined,
  ): void => {
    if (!botId) return;
    const nextState = updater(this.map[botId]);
    this.setBot(botId, nextState);
  };

  clearBot = (botId: string): void => {
    if (!botId) return;
    this.setBot(botId, undefined);
  };

  clearAll = (): void => {
    const prev = this.map;
    if (Object.keys(prev).length === 0) return;
    this.commit(prev, EMPTY_LIVE_TURN_MAP);
  };

  private commitSingleBot(
    botId: string,
    prevState: LiveTurnState | undefined,
    nextState: LiveTurnState | undefined,
    next: LiveTurnMap,
  ): void {
    const prevSidebar = this.sidebarSnapshot;
    const oldSummary = prevSidebar[botId];
    let sidebarChanged = false;
    if (!nextState) {
      sidebarChanged = oldSummary !== undefined;
    } else if (
      !oldSummary ||
      oldSummary.lastTool !== nextState.lastTool ||
      oldSummary.interimKind !== nextState.interimKind
    ) {
      sidebarChanged = true;
    }

    if (sidebarChanged) {
      if (next === EMPTY_LIVE_TURN_MAP) {
        this.sidebarSnapshot = EMPTY_SIDEBAR_LIVE_TURNS;
      } else if (!nextState) {
        const nextSidebar: SidebarLiveTurnsMap = { ...prevSidebar };
        delete nextSidebar[botId];
        this.sidebarSnapshot = nextSidebar;
      } else {
        this.sidebarSnapshot = {
          ...prevSidebar,
          [botId]: { lastTool: nextState.lastTool, interimKind: nextState.interimKind },
        };
      }
    }

    this.map = next;

    const prevMeta = this.metaCache.get(botId);
    const nextMeta = toLiveTurnMeta(nextState, prevMeta, prevState);
    const metaChanged = nextMeta !== prevMeta;
    if (metaChanged) {
      if (nextMeta) {
        this.metaCache.set(botId, nextMeta);
      } else {
        this.metaCache.delete(botId);
      }
    }

    notifySet(this.botListeners.get(botId));
    if (metaChanged) {
      notifySet(this.metaListeners.get(botId));
    }
    if (sidebarChanged) {
      notifySet(this.sidebarListeners);
    }
    notifySet(this.globalListeners);
  }

  private commit(prev: LiveTurnMap, next: LiveTurnMap): void {
    const changedBots: string[] = [];
    const nextKeys = Object.keys(next);

    for (let i = 0; i < nextKeys.length; i += 1) {
      const k = nextKeys[i];
      if (prev[k] !== next[k]) {
        changedBots.push(k);
      }
    }
    for (const k in prev) {
      if (!(k in next)) {
        changedBots.push(k);
      }
    }

    if (changedBots.length === 0) {
      this.map = next;
      return;
    }

    const prevSidebar = this.sidebarSnapshot;
    const prevSidebarKeys = Object.keys(prevSidebar);
    let sidebarChanged = nextKeys.length !== prevSidebarKeys.length;
    if (!sidebarChanged) {
      for (let i = 0; i < nextKeys.length; i += 1) {
        const k = nextKeys[i];
        const cur = next[k];
        const old = prevSidebar[k];
        if (!old || old.lastTool !== cur.lastTool || old.interimKind !== cur.interimKind) {
          sidebarChanged = true;
          break;
        }
      }
    }

    if (sidebarChanged) {
      if (nextKeys.length === 0) {
        this.sidebarSnapshot = EMPTY_SIDEBAR_LIVE_TURNS;
      } else {
        const nextSidebar: SidebarLiveTurnsMap = {};
        for (let i = 0; i < nextKeys.length; i += 1) {
          const k = nextKeys[i];
          const cur = next[k];
          const old = prevSidebar[k];
          nextSidebar[k] =
            old && old.lastTool === cur.lastTool && old.interimKind === cur.interimKind
              ? old
              : { lastTool: cur.lastTool, interimKind: cur.interimKind };
        }
        this.sidebarSnapshot = nextSidebar;
      }
    }

    this.map = next;

    const changedMetaBots: string[] = [];
    for (let i = 0; i < changedBots.length; i += 1) {
      const k = changedBots[i];
      const prevMeta = this.metaCache.get(k);
      const nextMeta = toLiveTurnMeta(next[k], prevMeta, prev[k]);
      if (nextMeta !== prevMeta) {
        if (nextMeta) {
          this.metaCache.set(k, nextMeta);
        } else {
          this.metaCache.delete(k);
        }
        changedMetaBots.push(k);
      }
    }

    for (let i = 0; i < changedBots.length; i += 1) {
      notifySet(this.botListeners.get(changedBots[i]));
    }
    for (let i = 0; i < changedMetaBots.length; i += 1) {
      notifySet(this.metaListeners.get(changedMetaBots[i]));
    }
    if (sidebarChanged) {
      notifySet(this.sidebarListeners);
    }
    notifySet(this.globalListeners);
  }
}

export const liveTurnStore = new LiveTurnStore();

export function getSnapshot(): LiveTurnMap {
  return liveTurnStore.getSnapshot();
}

export function getLiveTurn(botId?: string | null): LiveTurnState | undefined {
  return liveTurnStore.getLiveTurn(botId);
}

export function useLiveTurn(botId?: string | null): LiveTurnState | undefined {
  const key = botId || null;
  const subscribe = useCallback(
    (listener: Listener) => liveTurnStore.subscribeBot(key, listener),
    [key],
  );
  const getBotSnapshot = useCallback(
    () => liveTurnStore.getLiveTurn(key),
    [key],
  );
  return useSyncExternalStore(subscribe, getBotSnapshot, getBotSnapshot);
}

export function getLiveTurnMeta(botId?: string | null): LiveTurnMeta | undefined {
  return liveTurnStore.getLiveTurnMeta(botId);
}

export function useLiveTurnMeta(botId?: string | null): LiveTurnMeta | undefined {
  const key = botId || null;
  const subscribe = useCallback(
    (listener: Listener) => liveTurnStore.subscribeBotMeta(key, listener),
    [key],
  );
  const getBotMetaSnapshot = useCallback(
    () => liveTurnStore.getLiveTurnMeta(key),
    [key],
  );
  return useSyncExternalStore(subscribe, getBotMetaSnapshot, getBotMetaSnapshot);
}

const subscribeSidebar = (listener: Listener): (() => void) =>
  liveTurnStore.subscribeSidebar(listener);
const getSidebarSnapshot = (): SidebarLiveTurnsMap =>
  liveTurnStore.getSidebarSnapshot();

export function useSidebarLiveTurns(): SidebarLiveTurnsMap {
  return useSyncExternalStore(subscribeSidebar, getSidebarSnapshot, getSidebarSnapshot);
}
