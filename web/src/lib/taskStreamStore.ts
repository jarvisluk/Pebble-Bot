import { useSyncExternalStore } from 'react';
import type { BotTaskEvent } from '../types';

type Listener = () => void;
type Updater<T> = T | ((prev: T) => T);

const EMPTY_STRING_MAP: Record<string, string> = {};
const EMPTY_NUMBER_MAP: Record<string, number> = {};
const EMPTY_EVENTS_MAP: Record<string, BotTaskEvent[]> = {};

function resolveUpdater<T>(prev: T, updater: Updater<T>): T {
  return typeof updater === 'function' ? (updater as (p: T) => T)(prev) : updater;
}

/**
 * External store isolating high-frequency task streaming state (`task_chunk`,
 * `task_tool_use`, `task_event_seq`, `task_live_events`) from root `App` React
 * state. Token-rate chunk flushes only notify subscribers of the affected task,
 * preventing `App`, `Sidebar`, and inactive chat messages from re-rendering.
 */
export class TaskStreamStore {
  private chunks: Record<string, string> = EMPTY_STRING_MAP;
  private tools: Record<string, string> = EMPTY_STRING_MAP;
  private eventSeq: Record<string, number> = EMPTY_NUMBER_MAP;
  private liveEvents: Record<string, BotTaskEvent[]> = EMPTY_EVENTS_MAP;

  private readonly chunkListeners = new Set<Listener>();
  private readonly toolListeners = new Set<Listener>();
  private readonly seqListeners = new Set<Listener>();
  private readonly liveEventListeners = new Set<Listener>();

  getChunksSnapshot = (): Record<string, string> => this.chunks;
  getToolsSnapshot = (): Record<string, string> => this.tools;
  getEventSeqSnapshot = (): Record<string, number> => this.eventSeq;
  getLiveEventsSnapshot = (): Record<string, BotTaskEvent[]> => this.liveEvents;

  subscribeChunks = (listener: Listener): (() => void) => {
    this.chunkListeners.add(listener);
    return () => {
      this.chunkListeners.delete(listener);
    };
  };

  subscribeTools = (listener: Listener): (() => void) => {
    this.toolListeners.add(listener);
    return () => {
      this.toolListeners.delete(listener);
    };
  };

  subscribeEventSeq = (listener: Listener): (() => void) => {
    this.seqListeners.add(listener);
    return () => {
      this.seqListeners.delete(listener);
    };
  };

  subscribeLiveEvents = (listener: Listener): (() => void) => {
    this.liveEventListeners.add(listener);
    return () => {
      this.liveEventListeners.delete(listener);
    };
  };

  setChunks = (updater: Updater<Record<string, string>>): void => {
    const next = resolveUpdater(this.chunks, updater);
    if (Object.is(next, this.chunks)) return;
    this.chunks = next;
    for (const l of this.chunkListeners) l();
  };

  setTools = (updater: Updater<Record<string, string>>): void => {
    const next = resolveUpdater(this.tools, updater);
    if (Object.is(next, this.tools)) return;
    this.tools = next;
    for (const l of this.toolListeners) l();
  };

  setEventSeq = (updater: Updater<Record<string, number>>): void => {
    const next = resolveUpdater(this.eventSeq, updater);
    if (Object.is(next, this.eventSeq)) return;
    this.eventSeq = next;
    for (const l of this.seqListeners) l();
  };

  setLiveEvents = (updater: Updater<Record<string, BotTaskEvent[]>>): void => {
    const next = resolveUpdater(this.liveEvents, updater);
    if (Object.is(next, this.liveEvents)) return;
    this.liveEvents = next;
    for (const l of this.liveEventListeners) l();
  };

  reset = (): void => {
    this.setChunks(EMPTY_STRING_MAP);
    this.setTools(EMPTY_STRING_MAP);
    this.setEventSeq(EMPTY_NUMBER_MAP);
    this.setLiveEvents(EMPTY_EVENTS_MAP);
  };
}

export const taskStreamStore = new TaskStreamStore();

export function useTaskChunk(taskId: string): string {
  return useSyncExternalStore(
    taskStreamStore.subscribeChunks,
    () => (taskId ? taskStreamStore.getChunksSnapshot()[taskId] || '' : ''),
    () => '',
  );
}

export function useTaskTool(taskId: string): string {
  return useSyncExternalStore(
    taskStreamStore.subscribeTools,
    () => (taskId ? taskStreamStore.getToolsSnapshot()[taskId] || '' : ''),
    () => '',
  );
}

export function useTaskEventSeq(taskId: string): number {
  return useSyncExternalStore(
    taskStreamStore.subscribeEventSeq,
    () => (taskId ? taskStreamStore.getEventSeqSnapshot()[taskId] || 0 : 0),
    () => 0,
  );
}

export function useTaskLiveEvents(taskId: string): BotTaskEvent[] | undefined {
  return useSyncExternalStore(
    taskStreamStore.subscribeLiveEvents,
    () => (taskId ? taskStreamStore.getLiveEventsSnapshot()[taskId] : undefined),
    () => undefined,
  );
}

export function useTaskToolsMap(): Record<string, string> {
  return useSyncExternalStore(
    taskStreamStore.subscribeTools,
    taskStreamStore.getToolsSnapshot,
    () => EMPTY_STRING_MAP,
  );
}
