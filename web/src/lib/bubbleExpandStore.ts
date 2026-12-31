import { useCallback, useSyncExternalStore } from 'react';
import { liveProseExpandKey, liveProseTurnKey } from './chatBubbleCollapse.ts';
import { buildLinearTimeline, type LiveTurnState } from './liveTurn.ts';

export type ExpandedLongBubblesMap = Record<string, boolean>;

type Listener = () => void;

interface PendingLiveCarryover {
  turnId: string;
  sessionId?: string;
  turn?: number;
  afterMessageId?: string;
}

const EMPTY_EXPANDED_MAP: ExpandedLongBubblesMap = {};

export function resolveLiveTurnTailProseExpandKey(
  liveTurn: LiveTurnState | undefined | null,
  botId?: string | null,
): string | null {
  if (!liveTurn) return null;
  const turnKey = liveProseTurnKey(liveTurn.turnId, botId);
  if (!turnKey) return null;
  const timeline = buildLinearTimeline(liveTurn);
  for (let i = timeline.length - 1; i >= 0; i -= 1) {
    const item = timeline[i];
    if (item.kind === 'prose') {
      return liveProseExpandKey(turnKey, item.id);
    }
  }
  return null;
}

function stripLiveTurnKeys(
  prev: ExpandedLongBubblesMap,
  turnPrefix: string,
): { next: ExpandedLongBubblesMap; changed: boolean } {
  if (!turnPrefix) return { next: prev, changed: false };
  let changed = false;
  for (const k in prev) {
    if (k.startsWith(turnPrefix)) {
      changed = true;
      break;
    }
  }
  if (!changed) return { next: prev, changed: false };
  const next: ExpandedLongBubblesMap = {};
  let count = 0;
  for (const k in prev) {
    if (k.startsWith(turnPrefix)) continue;
    next[k] = prev[k];
    count += 1;
  }
  return { next: count === 0 ? EMPTY_EXPANDED_MAP : next, changed: true };
}

export class BubbleExpandStore {
  private map: ExpandedLongBubblesMap = EMPTY_EXPANDED_MAP;
  private readonly listeners = new Set<Listener>();
  private readonly pendingByBot = new Map<string, PendingLiveCarryover>();

  getSnapshot = (): ExpandedLongBubblesMap => this.map;

  isExpanded = (key?: string | null): boolean => Boolean(key && this.map[key]);

  subscribe = (listener: Listener): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  setExpanded = (key: string, expanded: boolean): void => {
    if (!key) return;
    const prevVal = Boolean(this.map[key]);
    if (prevVal === expanded) return;
    if (expanded) {
      this.commit({ ...this.map, [key]: true });
      return;
    }
    const next: ExpandedLongBubblesMap = {};
    let count = 0;
    for (const k in this.map) {
      if (k === key) continue;
      next[k] = this.map[k];
      count += 1;
    }
    this.commit(count === 0 ? EMPTY_EXPANDED_MAP : next);
  };

  toggle = (key: string): boolean => {
    if (!key) return false;
    const nextVal = !this.map[key];
    this.setExpanded(key, nextVal);
    return nextVal;
  };

  carryoverLiveTurn = (
    botId: string,
    liveTurn: LiveTurnState | undefined | null,
    assistantId?: string | null,
    opts?: { cleanupLiveKeys?: boolean },
  ): boolean => {
    if (!botId || !liveTurn) return false;
    const cleanupLiveKeys = opts?.cleanupLiveKeys !== false;
    const turnKey = liveProseTurnKey(liveTurn.turnId, botId);
    const turnPrefix = turnKey ? `live:${turnKey}:` : '';
    const tailKey = resolveLiveTurnTailProseExpandKey(liveTurn, botId);
    const wasTailExpanded = Boolean(tailKey && this.map[tailKey]);
    const targetId = typeof assistantId === 'string' ? assistantId.trim() : '';

    if (!wasTailExpanded) {
      if (cleanupLiveKeys) {
        this.pendingByBot.delete(botId);
        const { next, changed } = stripLiveTurnKeys(this.map, turnPrefix);
        if (changed) this.commit(next);
      }
      return false;
    }

    if (targetId) {
      this.pendingByBot.delete(botId);
      const base = cleanupLiveKeys ? stripLiveTurnKeys(this.map, turnPrefix) : { next: this.map, changed: false };
      if (base.next[targetId] && !base.changed) {
        return true;
      }
      const next: ExpandedLongBubblesMap = base.next === EMPTY_EXPANDED_MAP ? { [targetId]: true } : { ...base.next, [targetId]: true };
      this.commit(next);
      return true;
    }

    this.pendingByBot.set(botId, {
      turnId: liveTurn.turnId,
      sessionId: liveTurn.sessionId,
      turn: liveTurn.turn,
      afterMessageId: liveTurn.afterMessageId,
    });
    if (cleanupLiveKeys) {
      const { next, changed } = stripLiveTurnKeys(this.map, turnPrefix);
      if (changed) this.commit(next);
    }
    return false;
  };

  consumePendingCarryover = (
    botId: string,
    msg: { id?: string; role?: string; sessionId?: string; turn?: number },
    opts?: { isBeforeAnchor?: (msgId: string | undefined, afterId: string | undefined) => boolean },
  ): boolean => {
    if (!botId || msg.role !== 'assistant' || !msg.id) return false;
    const pending = this.pendingByBot.get(botId);
    if (!pending) return false;
    if (opts?.isBeforeAnchor?.(msg.id, pending.afterMessageId)) return false;
    const sameTurn = !pending.turn || !msg.turn || msg.turn === pending.turn;
    const sameSession = !pending.sessionId || !msg.sessionId || pending.sessionId === msg.sessionId;
    if (!sameTurn || !sameSession) return false;
    this.pendingByBot.delete(botId);
    this.setExpanded(msg.id, true);
    return true;
  };

  clearPendingCarryover = (botId: string): void => {
    if (!botId) return;
    this.pendingByBot.delete(botId);
  };

  clearLiveTurn = (botId: string, turnId?: string | null): void => {
    if (!botId) return;
    this.pendingByBot.delete(botId);
    const turnKey = liveProseTurnKey(turnId, botId);
    if (!turnKey) return;
    const { next, changed } = stripLiveTurnKeys(this.map, `live:${turnKey}:`);
    if (changed) this.commit(next);
  };

  clearAll = (): void => {
    this.pendingByBot.clear();
    if (this.map === EMPTY_EXPANDED_MAP) return;
    this.commit(EMPTY_EXPANDED_MAP);
  };

  private commit(next: ExpandedLongBubblesMap): void {
    this.map = next;
    for (const listener of this.listeners) {
      listener();
    }
  }
}

export const bubbleExpandStore = new BubbleExpandStore();

const subscribeAll = (listener: Listener): (() => void) => bubbleExpandStore.subscribe(listener);
const getAllSnapshot = (): ExpandedLongBubblesMap => bubbleExpandStore.getSnapshot();

export function useExpandedLongBubbles(): ExpandedLongBubblesMap {
  return useSyncExternalStore(subscribeAll, getAllSnapshot, getAllSnapshot);
}

export function useBubbleExpanded(key?: string | null): boolean {
  const normalized = key || '';
  const getItemSnapshot = useCallback(
    () => bubbleExpandStore.isExpanded(normalized),
    [normalized],
  );
  return useSyncExternalStore(subscribeAll, getItemSnapshot, getItemSnapshot);
}
