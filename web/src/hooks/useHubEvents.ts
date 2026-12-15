import { useCallback, useEffect, useRef } from 'react';
import type React from 'react';
import type {
  ActiveDesktopTarget,
  BotDetail,
  BotStatus,
  BotTask,
  BotTaskEvent,
  CacheProbeJob,
  ChatMessage,
  LocalEmbedStatus,
  LocalEmbedStatusEvent,
  NodeInfo,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  Ripple,
  RipplePost,
  RoutineRun,
  ScreenState,
  SettingsData,
  StageOpenEvent,
  TakeoverRequest,
  UpdateStatus,
} from '../types';
import { checkAuthStatus, withProtocolQuery } from '../lib/api';
import {
  advanceEventSeqCursor,
  appendBoundedTaskChunk,
  mergeMessageUpdate,
  nextSseReconnectDelayMs,
  parseSseEventSeq,
} from '../lib/hubSync';
import { isAgentReplyShadowedByAssistant, messageTurnKey } from '../lib/messagePreview';
import {
  applyToolUseEvent,
  applyTurnChunkEvent,
  applyTurnPlanEvent,
  clearLiveTurn,
  mergeLiveTurnFromStatus,
  type LiveTurnFromStatus,
  type LiveTurnState,
  type ToolUsePayload,
  type TurnChunkPayload,
  type TurnPlanPayload,
} from '../lib/liveTurn';
import { isTaskTerminal, upsertRippleList, upsertTaskList } from '../lib/tasks';

const AUTH_PROBE_COOLDOWN_MS = 3000;
const RESYNC_COOLDOWN_MS = 1500;

export interface UseHubEventsOpts {
  esRef: React.MutableRefObject<EventSource | null>;
  lastEventIdRef: React.MutableRefObject<number>;
  sseOnlineRef?: React.MutableRefObject<boolean>;
  sseGenRef?: React.MutableRefObject<number>;
  activeBotIdRef: React.MutableRefObject<string | null>;
  seenIdsRef?: React.MutableRefObject<Set<string>>;
  msgsMapRef?: React.MutableRefObject<Record<string, ChatMessage[]>>;
  lastMapRef?: React.MutableRefObject<Record<string, ChatMessage>>;
  deskOpenRef: React.MutableRefObject<boolean>;
  deskTargetRef: React.MutableRefObject<string>;
  panelOpenRef: React.MutableRefObject<boolean>;
  panelDetailRef: React.MutableRefObject<BotDetail | null>;
  unboxAutoPromptedRef: React.MutableRefObject<boolean>;
  loginOpenRef: React.MutableRefObject<boolean>;
  loadBots: () => Promise<void>;
  loadMessages?: (id: string, initial?: boolean, opts?: { force?: boolean }) => Promise<void>;
  markMessageUpdated?: (msgId: string) => void;
  onBotMessagesMutated?: (botId: string) => void;
  invalidateSyncedBots?: () => void;
  loadSettings: (fresh?: boolean) => Promise<SettingsData>;
  refreshNodes: () => Promise<void>;
  refreshTakeovers: () => Promise<void>;
  refreshActiveDesktopTarget: () => Promise<void>;
  refreshApprovals: () => Promise<void>;
  refreshQuestions: () => Promise<void>;
  refreshSecrets: () => Promise<void>;
  refreshUpdateStatus: () => Promise<void>;
  removeBotLocally: (id: string) => void;
  applyActiveDesktopTarget: (next: ActiveDesktopTarget, notifyFallback?: boolean) => void;
  onStageOpenEvent: (botId: string, payload: StageOpenEvent) => void;
  onRoutineRunError?: (run: RoutineRun) => void;
  setMsgsMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage[]>>>;
  setLastMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage>>>;
  setUnreadMap: React.Dispatch<React.SetStateAction<Record<string, number>>>;
  setToolMap: React.Dispatch<React.SetStateAction<Record<string, string>>>;
  setLiveTurnMap: React.Dispatch<React.SetStateAction<Record<string, LiveTurnState>>>;
  setBots: React.Dispatch<React.SetStateAction<BotStatus[]>>;
  setTasksMap: React.Dispatch<React.SetStateAction<Record<string, BotTask[]>>>;
  setTaskToolMap: React.Dispatch<React.SetStateAction<Record<string, string>>>;
  setTaskChunksMap: React.Dispatch<React.SetStateAction<Record<string, string>>>;
  setTaskEventSeqMap: React.Dispatch<React.SetStateAction<Record<string, number>>>;
  setTaskLiveEventsMap?: React.Dispatch<React.SetStateAction<Record<string, BotTaskEvent[]>>>;
  setRipplesMap: React.Dispatch<React.SetStateAction<Record<string, Ripple[]>>>;
  setRippleEventSeqMap: React.Dispatch<React.SetStateAction<Record<string, number>>>;
  setNodesFromEvents: React.Dispatch<React.SetStateAction<NodeInfo[] | null>>;
  setLiveScreen: React.Dispatch<React.SetStateAction<ScreenState | null>>;
  setScreenSeq: React.Dispatch<React.SetStateAction<number>>;
  setTakeovers: React.Dispatch<React.SetStateAction<TakeoverRequest[]>>;
  setQuestions: React.Dispatch<React.SetStateAction<PendingQuestion[]>>;
  setApprovals: React.Dispatch<React.SetStateAction<PendingApproval[]>>;
  setSecrets: React.Dispatch<React.SetStateAction<PendingSecretRequest[]>>;
  setRoutineRefreshSeq: React.Dispatch<React.SetStateAction<number>>;
  setClusterRefreshSeq?: React.Dispatch<React.SetStateAction<number>>;
  setLanJoinRequests?: React.Dispatch<React.SetStateAction<import('../types').LANJoinRequestView[]>>;
  setProjectRefreshSeq?: React.Dispatch<React.SetStateAction<number>>;
  setVaultRefreshSeq?: React.Dispatch<React.SetStateAction<number>>;
  setUpdateStatus: React.Dispatch<React.SetStateAction<UpdateStatus | null>>;
  setCacheProbeEvent: React.Dispatch<React.SetStateAction<{ seq: number; job: CacheProbeJob } | null>>;
  setLocalEmbedEvent: React.Dispatch<React.SetStateAction<LocalEmbedStatusEvent | null>>;
  setUnboxStep: React.Dispatch<React.SetStateAction<1 | 2 | 3>>;
  setUnboxOpen: React.Dispatch<React.SetStateAction<boolean>>;
  setBootReady: React.Dispatch<React.SetStateAction<boolean>>;
  setBootError: React.Dispatch<React.SetStateAction<string>>;
}

export function useHubEvents(opts: UseHubEventsOpts) {
  const optsRef = useRef(opts);
  optsRef.current = opts;

  const seenAssistantTurnsRef = useRef<Set<string>>(new Set());
  const seenEventMsgIdsRef = useRef<Set<string>>(new Set());
  const authProbeInFlightRef = useRef(false);
  const lastAuthProbeAtRef = useRef(0);
  const lastEventCursorRef = useRef('');
  const reconnectTimerRef = useRef<number | null>(null);
  const reconnectAttemptRef = useRef(0);
  const pendingHiddenReconnectRef = useRef(false);
  const resyncInFlightRef = useRef(false);
  const lastResyncAtRef = useRef(0);
  const pendingTurnChunksRef = useRef<Map<string, TurnChunkPayload[]>>(new Map());
  const turnChunkFlushTimerRef = useRef<number | null>(null);
  const pendingTaskChunksRef = useRef<Map<string, string>>(new Map());
  const taskChunkFlushTimerRef = useRef<number | null>(null);

  const flushPendingTurnChunks = useCallback((botId?: string) => {
    const queue = pendingTurnChunksRef.current;
    if (queue.size === 0) return;
    if (botId) {
      const items = queue.get(botId);
      if (!items || items.length === 0) return;
      queue.delete(botId);
      if (queue.size === 0 && turnChunkFlushTimerRef.current !== null) {
        window.clearTimeout(turnChunkFlushTimerRef.current);
        turnChunkFlushTimerRef.current = null;
      }
      optsRef.current.setLiveTurnMap((prev) => {
        let next = prev;
        for (const item of items) {
          next = applyTurnChunkEvent(next, botId, item);
        }
        return next;
      });
      return;
    }
    if (turnChunkFlushTimerRef.current !== null) {
      window.clearTimeout(turnChunkFlushTimerRef.current);
      turnChunkFlushTimerRef.current = null;
    }
    const entries = Array.from(queue.entries());
    queue.clear();
    optsRef.current.setLiveTurnMap((prev) => {
      let next = prev;
      for (const [bid, items] of entries) {
        for (const item of items) {
          next = applyTurnChunkEvent(next, bid, item);
        }
      }
      return next;
    });
  }, []);

  const scheduleTurnChunkFlush = useCallback(() => {
    if (turnChunkFlushTimerRef.current !== null) return;
    turnChunkFlushTimerRef.current = window.setTimeout(() => {
      turnChunkFlushTimerRef.current = null;
      flushPendingTurnChunks();
    }, 50);
  }, [flushPendingTurnChunks]);

  const flushPendingTaskChunks = useCallback((taskId?: string) => {
    const queue = pendingTaskChunksRef.current;
    if (queue.size === 0) return;
    if (taskId) {
      const chunk = queue.get(taskId);
      if (!chunk) return;
      queue.delete(taskId);
      if (queue.size === 0 && taskChunkFlushTimerRef.current !== null) {
        window.clearTimeout(taskChunkFlushTimerRef.current);
        taskChunkFlushTimerRef.current = null;
      }
      optsRef.current.setTaskChunksMap((prev) => appendBoundedTaskChunk(prev, taskId, chunk));
      return;
    }
    if (taskChunkFlushTimerRef.current !== null) {
      window.clearTimeout(taskChunkFlushTimerRef.current);
      taskChunkFlushTimerRef.current = null;
    }
    const entries = Array.from(queue.entries());
    queue.clear();
    optsRef.current.setTaskChunksMap((prev) => {
      let next = prev;
      for (const [tid, chunk] of entries) {
        next = appendBoundedTaskChunk(next, tid, chunk);
      }
      return next;
    });
  }, []);

  const scheduleTaskChunkFlush = useCallback(() => {
    if (taskChunkFlushTimerRef.current !== null) return;
    taskChunkFlushTimerRef.current = window.setTimeout(() => {
      taskChunkFlushTimerRef.current = null;
      flushPendingTaskChunks();
    }, 50);
  }, [flushPendingTaskChunks]);

  const clearReconnectTimer = useCallback(() => {
    if (reconnectTimerRef.current !== null) {
      window.clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
  }, []);

  const triggerResync = useCallback(async (force = false) => {
    const now = Date.now();
    if (resyncInFlightRef.current || (!force && now - lastResyncAtRef.current < RESYNC_COOLDOWN_MS)) return;
    if (optsRef.current.loginOpenRef.current) return;
    resyncInFlightRef.current = true;
    lastResyncAtRef.current = now;
    try {
      const cur = optsRef.current;
      await Promise.allSettled([
        cur.loadBots(),
        cur.loadSettings(),
        cur.refreshNodes(),
        cur.refreshTakeovers(),
        cur.refreshActiveDesktopTarget(),
        cur.refreshApprovals(),
        cur.refreshQuestions(),
        cur.refreshSecrets(),
        cur.refreshUpdateStatus(),
      ]);
      cur.setClusterRefreshSeq?.((n) => n + 1);
      cur.setProjectRefreshSeq?.((n) => n + 1);
      cur.setVaultRefreshSeq?.((n) => n + 1);
    } finally {
      resyncInFlightRef.current = false;
    }
  }, []);

  const connectEvents = useCallback(
    (connectOpts?: { resyncOnFirstReady?: boolean; resetBackoff?: boolean }) => {
      clearReconnectTimer();
      pendingHiddenReconnectRef.current = false;
      if (connectOpts?.resetBackoff !== false) {
        reconnectAttemptRef.current = 0;
      }
      optsRef.current.esRef.current?.close();
      if (optsRef.current.sseOnlineRef) optsRef.current.sseOnlineRef.current = false;
      if (optsRef.current.sseGenRef) optsRef.current.sseGenRef.current += 1;
      optsRef.current.invalidateSyncedBots?.();
      const resumeCursor = lastEventCursorRef.current;
      const eventsPath = resumeCursor
        ? `/api/events?since=${encodeURIComponent(resumeCursor)}`
        : '/api/events';
      const es = new EventSource(withProtocolQuery(eventsPath));
      optsRef.current.esRef.current = es;
      let openedCount = 0;
      let resyncOnFirstReady = Boolean(connectOpts?.resyncOnFirstReady);
      let pendingClosedProbe = false;

      const scheduleReconnectIfClosed = () => {
        if (optsRef.current.esRef.current !== es || optsRef.current.loginOpenRef.current) return;
        if (es.readyState !== EventSource.CLOSED) return;
        clearReconnectTimer();
        if (typeof document !== 'undefined' && document.hidden) {
          pendingHiddenReconnectRef.current = true;
          return;
        }
        const delayMs = nextSseReconnectDelayMs(reconnectAttemptRef.current);
        reconnectAttemptRef.current += 1;
        reconnectTimerRef.current = window.setTimeout(() => {
          reconnectTimerRef.current = null;
          if (optsRef.current.esRef.current !== es || optsRef.current.loginOpenRef.current) return;
          if (typeof document !== 'undefined' && document.hidden) {
            pendingHiddenReconnectRef.current = true;
            return;
          }
          connectEvents({ resyncOnFirstReady: true, resetBackoff: false });
        }, delayMs);
      };

      const runAuthProbe = (forceOnClosed: boolean) => {
        if (optsRef.current.esRef.current !== es) return;
        if (optsRef.current.loginOpenRef.current) {
          es.close();
          optsRef.current.esRef.current = null;
          clearReconnectTimer();
          pendingHiddenReconnectRef.current = false;
          reconnectAttemptRef.current = 0;
          return;
        }
        if (forceOnClosed && typeof document !== 'undefined' && document.hidden) {
          scheduleReconnectIfClosed();
          return;
        }
        if (authProbeInFlightRef.current) {
          if (forceOnClosed) pendingClosedProbe = true;
          return;
        }
        const now = Date.now();
        if (!forceOnClosed && now - lastAuthProbeAtRef.current < AUTH_PROBE_COOLDOWN_MS) {
          return;
        }
        authProbeInFlightRef.current = true;
        lastAuthProbeAtRef.current = now;
        void checkAuthStatus()
          .then((status) => {
            if (optsRef.current.esRef.current !== es) return;
            if (status === 'unauthorized') {
              es.close();
              optsRef.current.esRef.current = null;
              clearReconnectTimer();
              pendingHiddenReconnectRef.current = false;
              reconnectAttemptRef.current = 0;
              return;
            }
            if (es.readyState === EventSource.CLOSED) {
              scheduleReconnectIfClosed();
            }
          })
          .finally(() => {
            authProbeInFlightRef.current = false;
            if (pendingClosedProbe && optsRef.current.esRef.current === es) {
              pendingClosedProbe = false;
              runAuthProbe(true);
            }
          });
      };

      es.onerror = () => {
        if (optsRef.current.esRef.current !== es) return;
        if (es.readyState !== EventSource.OPEN) {
          if (optsRef.current.sseOnlineRef) optsRef.current.sseOnlineRef.current = false;
          if (optsRef.current.sseGenRef) optsRef.current.sseGenRef.current += 1;
          optsRef.current.invalidateSyncedBots?.();
        }
        runAuthProbe(es.readyState === EventSource.CLOSED);
      };

      es.addEventListener('ready', () => {
        if (optsRef.current.esRef.current !== es) return;
        reconnectAttemptRef.current = 0;
        pendingHiddenReconnectRef.current = false;
        openedCount += 1;
        if (optsRef.current.sseOnlineRef) optsRef.current.sseOnlineRef.current = true;
        const shouldFullResync =
          (openedCount > 1 && !lastEventCursorRef.current) ||
          (resyncOnFirstReady && !resumeCursor);
        resyncOnFirstReady = false;
        if (shouldFullResync) {
          if (optsRef.current.sseGenRef) optsRef.current.sseGenRef.current += 1;
          optsRef.current.invalidateSyncedBots?.();
          void triggerResync();
        }
      });

      es.addEventListener('resync_required', (e) => {
        if (optsRef.current.esRef.current !== es) return;
        const me = e as MessageEvent;
        if (me.lastEventId) {
          lastEventCursorRef.current = me.lastEventId;
        }
        try {
          const parsed = JSON.parse(me.data) as {
            payload?: { epoch?: string; latestSeq?: number; reason?: string };
          };
          const latestSeq = parsed?.payload?.latestSeq;
          const epoch = parsed?.payload?.epoch;
          if (typeof latestSeq === 'number' && Number.isFinite(latestSeq) && latestSeq >= 0) {
            optsRef.current.lastEventIdRef.current = latestSeq;
            if (epoch) {
              lastEventCursorRef.current = `${epoch}:${latestSeq}`;
            }
          }
        } catch {}
        const cur = optsRef.current;
        if (cur.sseGenRef) cur.sseGenRef.current += 1;
        cur.invalidateSyncedBots?.();
        if (!cur.loginOpenRef.current) {
          const activeId = cur.activeBotIdRef.current;
          if (activeId && cur.loadMessages) {
            void cur.loadMessages(activeId, true, { force: true }).catch(() => {});
          }
        }
        void triggerResync(true);
      });

    const on = (type: string, fn: (data: any) => void) => {
      es.addEventListener(type, (e) => {
        if (optsRef.current.esRef.current !== es) return;
        const me = e as MessageEvent;
        try {
          const parsed = JSON.parse(me.data);
          if (me.lastEventId) {
            lastEventCursorRef.current = me.lastEventId;
          }
          const parsedLastId = parseSseEventSeq(me.lastEventId);
          const rawId = Number.isFinite(parsedLastId) && parsedLastId > 0 ? parsedLastId : parsed?.seq;
          const { nextCursor, regressed } = advanceEventSeqCursor(
            optsRef.current.lastEventIdRef.current,
            rawId
          );
          optsRef.current.lastEventIdRef.current = nextCursor;
          if (regressed) {
            void triggerResync();
          }
          fn(parsed);
        } catch {}
      });
    };

    on('message', ({ payload: m }: { payload?: ChatMessage }) => {
      if (!m?.botId) return;
      flushPendingTurnChunks(m.botId);
      const cur = optsRef.current;
      const alreadySeen = Boolean(
        m.id &&
          (seenEventMsgIdsRef.current.has(m.id) ||
            cur.seenIdsRef?.current.has(m.id) ||
            (cur.msgsMapRef?.current[m.botId] || []).some((x) => x.id === m.id) ||
            cur.lastMapRef?.current[m.botId]?.id === m.id)
      );
      if (m.id) {
        const seen = seenEventMsgIdsRef.current;
        seen.add(m.id);
        if (seen.size > 4000) {
          const oldest = seen.values().next().value;
          if (oldest) seen.delete(oldest);
        }
      }
      cur.setMsgsMap((prev) => {
        const list = prev[m.botId] || [];
        if (m.id && list.some((x) => x.id === m.id)) return prev;
        if (m.role === 'context_rotation' && m.sessionId && m.turn === 0) {
          const insertAt = list.findIndex(
            (x) => x.sessionId === m.sessionId && x.role !== 'context_rotation'
          );
          if (insertAt >= 0) {
            const next = [...list];
            next.splice(insertAt, 0, m);
            return { ...prev, [m.botId]: next };
          }
        }
        const tail = list[list.length - 1];
        if (m.createdAt && tail?.createdAt && m.createdAt < tail.createdAt) {
          let idx = list.length;
          while (idx > 0) {
            const prevTs = list[idx - 1]?.createdAt;
            if (prevTs && prevTs <= m.createdAt) break;
            idx -= 1;
          }
          const next = [...list];
          next.splice(idx, 0, m);
          return { ...prev, [m.botId]: next };
        }
        return { ...prev, [m.botId]: [...list, m] };
      });
      cur.onBotMessagesMutated?.(m.botId);
      if (m.role === 'agent_reply') {
        cur.setLiveTurnMap((prev) => {
          const lt = prev[m.botId];
          if (!lt) return prev;
          if (lt.turn && m.turn && m.turn !== lt.turn) return prev;
          if (lt.sessionId && m.sessionId && lt.sessionId !== m.sessionId) return prev;
          return clearLiveTurn(prev, m.botId);
        });
      } else if (m.role === 'assistant') {
        const isTurnFinal =
          (m.durationMs ?? 0) > 0 ||
          (m.costUsd ?? 0) > 0 ||
          (m.contextTokens ?? 0) > 0 ||
          Boolean(m.tools && m.tools.length > 0);
        if (isTurnFinal) {
          cur.setLiveTurnMap((prev) => {
            const lt = prev[m.botId];
            if (!lt || !lt.turn || m.turn !== lt.turn) return prev;
            if (lt.sessionId && m.sessionId && lt.sessionId !== m.sessionId) return prev;
            return clearLiveTurn(prev, m.botId);
          });
        }
      }
      if (m.role === 'user' || m.role === 'system' || m.role === 'context_rotation') {
        const prefix = `${m.botId}:`;
        for (const k of seenAssistantTurnsRef.current) {
          if (k.startsWith(prefix)) seenAssistantTurnsRef.current.delete(k);
        }
      } else if (m.role === 'assistant') {
        const key = messageTurnKey(m);
        if (key) {
          const turns = seenAssistantTurnsRef.current;
          turns.add(key);
          if (turns.size > 500) {
            const oldest = turns.values().next().value;
            if (oldest) turns.delete(oldest);
          }
        }
      }
      if (m.role !== 'system' && m.role !== 'context_rotation') {
        const shadowed = isAgentReplyShadowedByAssistant(m, {
          currentLast: cur.lastMapRef?.current[m.botId],
          existingMessages: cur.msgsMapRef?.current[m.botId],
          seenAssistantTurnKeys: seenAssistantTurnsRef.current,
        });
        if (!shadowed) {
          cur.setLastMap((prev) => {
            if (
              isAgentReplyShadowedByAssistant(m, {
                currentLast: prev[m.botId],
                seenAssistantTurnKeys: seenAssistantTurnsRef.current,
              })
            ) {
              return prev;
            }
            return { ...prev, [m.botId]: m };
          });
          if (!alreadySeen && cur.activeBotIdRef.current !== m.botId) {
            cur.setUnreadMap((prev) => ({ ...prev, [m.botId]: (prev[m.botId] || 0) + 1 }));
          }
        }
      }
    });

    on('message_updated', ({ payload: m }: { payload?: ChatMessage }) => {
      if (!m?.botId || !m.id) return;
      const cur = optsRef.current;
      cur.markMessageUpdated?.(m.id);
      cur.setMsgsMap((prev) => {
        const list = prev[m.botId];
        if (!list) return prev;
        const idx = list.findIndex((x) => x.id === m.id);
        if (idx < 0) return prev;
        const copy = [...list];
        copy[idx] = mergeMessageUpdate(list[idx], m);
        return { ...prev, [m.botId]: copy };
      });
      cur.setLastMap((prev) => {
        const existing = prev[m.botId];
        if (!existing || existing.id !== m.id) return prev;
        return { ...prev, [m.botId]: mergeMessageUpdate(existing, m) };
      });
      cur.onBotMessagesMutated?.(m.botId);
    });

    on('bot_status', ({ payload: st }: { payload?: BotStatus }) => {
      if (!st) return;
      flushPendingTurnChunks(st.id);
      const cur = optsRef.current;
      cur.setBots((prev) => {
        const idx = prev.findIndex((b) => b.id === st.id);
        if (idx >= 0) {
          const copy = [...prev];
          copy[idx] = st;
          return copy;
        }
        return [...prev, st];
      });
      if (!st.busy || st.compacting) {
        cur.setLiveTurnMap((prev) => clearLiveTurn(prev, st.id));
        cur.setToolMap((prev) => {
          if (!(st.id in prev)) return prev;
          const copy = { ...prev };
          delete copy[st.id];
          return copy;
        });
      } else if (st.liveTurn) {
        cur.setLiveTurnMap((prev) =>
          mergeLiveTurnFromStatus(prev, st.id, st.liveTurn as LiveTurnFromStatus)
        );
        if (st.liveTurn.lastTool) {
          cur.setToolMap((prev) =>
            prev[st.id] === st.liveTurn!.lastTool ? prev : { ...prev, [st.id]: st.liveTurn!.lastTool! }
          );
        }
      }
    });

    on('tool_use', ({ payload: p }: { payload?: ToolUsePayload }) => {
      if (!p?.botId) return;
      flushPendingTurnChunks(p.botId);
      optsRef.current.setToolMap((prev) => ({ ...prev, [p.botId!]: p.tool || '' }));
      optsRef.current.setLiveTurnMap((prev) => applyToolUseEvent(prev, p.botId!, p));
    });

    on('turn_chunk', ({ payload: p }: { payload?: TurnChunkPayload }) => {
      if (!p?.botId || !p.turnId) return;
      if (!p.chunk && !p.interimText && !(p.segmentSeq && p.segmentSeq > 0)) return;
      const bid = p.botId;
      const queue = pendingTurnChunksRef.current;
      const existing = queue.get(bid);
      if (existing && existing.length > 0) {
        const last = existing[existing.length - 1];
        const segAdvanced =
          typeof p.segmentSeq === 'number' &&
          p.segmentSeq > (typeof last.segmentSeq === 'number' ? last.segmentSeq : 0);
        if (last.turnId !== p.turnId || segAdvanced) {
          flushPendingTurnChunks(bid);
          optsRef.current.setLiveTurnMap((prev) => applyTurnChunkEvent(prev, bid, p));
          return;
        }
        existing.push(p);
      } else {
        queue.set(bid, [p]);
      }
      scheduleTurnChunkFlush();
    });

    on('turn_plan', ({ payload: p }: { payload?: TurnPlanPayload }) => {
      if (!p?.botId || !p.turnId || !p.plan) return;
      flushPendingTurnChunks(p.botId);
      optsRef.current.setLiveTurnMap((prev) => applyTurnPlanEvent(prev, p.botId!, p));
    });

    on('bot_created', ({ payload: st }: { payload?: BotStatus }) => {
      if (!st) return;
      optsRef.current.setBots((prev) => (prev.some((b) => b.id === st.id) ? prev : [...prev, st]));
    });

    on('bot_deleted', ({ botId, payload }: { botId?: string; payload?: { id?: string } }) => {
      const id = botId || payload?.id;
      if (id) optsRef.current.removeBotLocally(id);
    });

    on('nodes_changed', ({ payload }: { payload?: { nodes?: NodeInfo[] } }) => {
      optsRef.current.setNodesFromEvents(payload?.nodes || []);
    });

    on('desktop', ({ payload }: { payload?: ScreenState }) => {
      const cur = optsRef.current;
      if (payload && cur.deskOpenRef.current && payload.target === cur.deskTargetRef.current) {
        cur.setLiveScreen(payload);
        cur.setScreenSeq((n) => n + 1);
      }
    });

    on('desktop_target', ({ payload }: { payload?: ActiveDesktopTarget }) => {
      if (payload) {
        optsRef.current.applyActiveDesktopTarget(payload, true);
      }
    });

    on('stage_open', ({ botId, payload }: { botId?: string; payload?: StageOpenEvent }) => {
      if (!payload?.kind) return;
      const cur = optsRef.current;
      const targetBotId = payload.botId || botId || cur.activeBotIdRef.current || '';
      if (!targetBotId) return;
      cur.onStageOpenEvent(targetBotId, payload);
    });

    on('takeover', ({ payload }: { payload?: { items?: TakeoverRequest[] } }) => {
      optsRef.current.setTakeovers(payload?.items || []);
    });

    on('questions', ({ payload }: { payload?: { items?: PendingQuestion[] } }) => {
      optsRef.current.setQuestions(payload?.items || []);
    });

    on('approvals', ({ payload }: { payload?: { items?: PendingApproval[] } }) => {
      optsRef.current.setApprovals(payload?.items || []);
    });

    on('secret_requests', ({ payload }: { payload?: { items?: PendingSecretRequest[] } }) => {
      optsRef.current.setSecrets(payload?.items || []);
    });

    on('routine_updated', () => {
      const cur = optsRef.current;
      cur.setRoutineRefreshSeq((n) => n + 1);
      void cur.loadBots().catch(() => {});
    });

    on('routine_run', ({ payload }: { payload?: RoutineRun }) => {
      const cur = optsRef.current;
      cur.setRoutineRefreshSeq((n) => n + 1);
      void cur.loadBots().catch(() => {});
      if (payload?.status === 'error') {
        cur.onRoutineRunError?.(payload);
      }
    });

    on('settings_changed', () => {
      void optsRef.current.loadSettings().catch(() => {});
    });

    on('cluster_status', () => {
      optsRef.current.setClusterRefreshSeq?.((n) => n + 1);
    });

    on('mesh_join_request', ({ payload }: { payload?: import('../types').LANJoinRequestView }) => {
      if (!payload?.id) return;
      optsRef.current.setLanJoinRequests?.((prev) => {
        const filtered = prev.filter((item) => item.id !== payload.id);
        return [...filtered, payload];
      });
    });

    on('mesh_join_request_resolved', ({ payload }: { payload?: { id?: string } }) => {
      if (!payload?.id) return;
      optsRef.current.setLanJoinRequests?.((prev) => prev.filter((item) => item.id !== payload.id));
    });

    on('mesh_invite_used', ({ payload }: { payload?: import('../types').MeshInviteUsedEvent }) => {
      if (!payload?.inviteId) return;
      if (typeof window !== 'undefined') {
        window.dispatchEvent(new CustomEvent('pebble:mesh_invite_used', { detail: payload }));
      }
    });

    on('cluster_handback', () => {
      optsRef.current.setClusterRefreshSeq?.((n) => n + 1);
    });

    on('sync_conflict_resolved', () => {
      optsRef.current.setClusterRefreshSeq?.((n) => n + 1);
    });

    on('projects_changed', () => {
      optsRef.current.setProjectRefreshSeq?.((n) => n + 1);
    });

    on('project_updated', () => {
      optsRef.current.setProjectRefreshSeq?.((n) => n + 1);
    });

    on('project_synced', () => {
      optsRef.current.setProjectRefreshSeq?.((n) => n + 1);
    });

    on('vault_updated', () => {
      optsRef.current.setVaultRefreshSeq?.((n) => n + 1);
    });

    on('sync_merged', ({ payload }: { payload?: { messagesSynced?: number; botIds?: string[] } }) => {
      const cur = optsRef.current;
      cur.setClusterRefreshSeq?.((n) => n + 1);
      if (payload && typeof payload.messagesSynced === 'number' && payload.messagesSynced > 0) {
        const targeted = Array.isArray(payload.botIds)
          ? payload.botIds.filter((id): id is string => typeof id === 'string' && id.length > 0)
          : [];
        if (cur.sseGenRef) cur.sseGenRef.current += 1;
        cur.invalidateSyncedBots?.();
        const activeId = cur.activeBotIdRef.current;
        if (activeId && cur.loadMessages && (targeted.length === 0 || targeted.includes(activeId))) {
          void cur.loadMessages(activeId, true, { force: true });
        }
        void cur.loadBots().catch(() => {});
      }
    });

    on('update_status', ({ payload }: { payload?: UpdateStatus }) => {
      if (payload) optsRef.current.setUpdateStatus(payload);
    });

    on('cache_probe_updated', ({ payload }: { payload?: CacheProbeJob }) => {
      if (payload?.profileKey) {
        optsRef.current.setCacheProbeEvent((prev) => ({ seq: (prev?.seq || 0) + 1, job: payload }));
      }
    });

    on('local_embed_status', ({ payload }: { payload?: LocalEmbedStatus }) => {
      if (payload && typeof payload.supported === 'boolean') {
        optsRef.current.setLocalEmbedEvent((prev) => ({ seq: (prev?.seq || 0) + 1, status: payload }));
      }
    });

    on('task_created', ({ payload: task }: { payload?: BotTask }) => {
      if (!task?.id || !task.botId) return;
      const cur = optsRef.current;
      cur.setTasksMap((prev) => ({
        ...prev,
        [task.botId]: upsertTaskList(prev[task.botId] || [], task),
      }));
      cur.setTaskEventSeqMap((prev) => ({ ...prev, [task.id]: (prev[task.id] || 0) + 1 }));
    });

    on('task_updated', ({ payload: task }: { payload?: BotTask }) => {
      if (!task?.id || !task.botId) return;
      const cur = optsRef.current;
      cur.setTasksMap((prev) => ({
        ...prev,
        [task.botId]: upsertTaskList(prev[task.botId] || [], task),
      }));
      if (task.status !== 'running') {
        pendingTaskChunksRef.current.delete(task.id);
        cur.setTaskChunksMap((prev) => {
          if (!prev[task.id]) return prev;
          const copy = { ...prev };
          delete copy[task.id];
          return copy;
        });
      }
      if (task.status === 'queued' || isTaskTerminal(task.status)) {
        cur.setTaskLiveEventsMap?.((prev) => {
          if (!prev[task.id]) return prev;
          const copy = { ...prev };
          delete copy[task.id];
          return copy;
        });
      }
      if (isTaskTerminal(task.status) || task.status !== 'running') {
        cur.setTaskToolMap((prev) => {
          if (!prev[task.id]) return prev;
          const copy = { ...prev };
          delete copy[task.id];
          return copy;
        });
      }
      cur.setTaskEventSeqMap((prev) => ({ ...prev, [task.id]: (prev[task.id] || 0) + 1 }));
    });

    on('task_completed', ({ payload: task }: { payload?: BotTask }) => {
      if (!task?.id || !task.botId) return;
      pendingTaskChunksRef.current.delete(task.id);
      const cur = optsRef.current;
      cur.setTasksMap((prev) => ({
        ...prev,
        [task.botId]: upsertTaskList(prev[task.botId] || [], task),
      }));
      cur.setTaskToolMap((prev) => {
        if (!prev[task.id]) return prev;
        const copy = { ...prev };
        delete copy[task.id];
        return copy;
      });
      cur.setTaskChunksMap((prev) => {
        if (!prev[task.id]) return prev;
        const copy = { ...prev };
        delete copy[task.id];
        return copy;
      });
      cur.setTaskLiveEventsMap?.((prev) => {
        if (!prev[task.id]) return prev;
        const copy = { ...prev };
        delete copy[task.id];
        return copy;
      });
      cur.setTaskEventSeqMap((prev) => ({ ...prev, [task.id]: (prev[task.id] || 0) + 1 }));
      if (task.kind === 'routine' && cur.panelOpenRef.current && cur.panelDetailRef.current?.id === task.botId) {
        cur.setRoutineRefreshSeq((n) => n + 1);
      }
    });

    on('task_chunk', ({ payload: p }: { payload?: { taskId?: string; chunk?: string } }) => {
      if (!p?.taskId || !p.chunk) return;
      const prev = pendingTaskChunksRef.current.get(p.taskId) || '';
      pendingTaskChunksRef.current.set(p.taskId, prev + p.chunk);
      scheduleTaskChunkFlush();
    });

    on(
      'task_tool_use',
      ({
        payload: p,
      }: {
        payload?: {
          taskId?: string;
          botId?: string;
          tool?: string;
          seq?: number;
          createdAt?: number | string;
        };
      }) => {
        if (!p?.taskId) return;
        const cur = optsRef.current;
        const toolName = p.tool || '';
        cur.setTaskToolMap((prev) => ({ ...prev, [p.taskId!]: toolName }));
        if (typeof p.seq === 'number' && Number.isFinite(p.seq) && p.seq > 0) {
          const createdAt =
            typeof p.createdAt === 'number' && Number.isFinite(p.createdAt) && p.createdAt > 0
              ? new Date(p.createdAt).toISOString()
              : typeof p.createdAt === 'string' && p.createdAt
                ? p.createdAt
                : new Date().toISOString();
          const liveEv: BotTaskEvent = {
            seq: p.seq,
            taskId: p.taskId,
            botId: p.botId || '',
            eventType: 'tool_use',
            payload: { tool: toolName || 'tool' },
            createdAt,
          };
          cur.setTaskLiveEventsMap?.((prev) => {
            const list = prev[p.taskId!] || [];
            if (list.some((x) => x.seq === liveEv.seq)) return prev;
            const updated = [...list, liveEv];
            const bounded = updated.length > 200 ? updated.slice(-200) : updated;
            const keys = Object.keys(prev).filter((k) => k !== p.taskId!);
            const keepFrom = Math.max(0, keys.length - 31);
            const next: Record<string, BotTaskEvent[]> = {};
            for (let i = keepFrom; i < keys.length; i++) {
              next[keys[i]] = prev[keys[i]];
            }
            next[p.taskId!] = bounded;
            return next;
          });
        } else {
          cur.setTaskEventSeqMap((prev) => ({ ...prev, [p.taskId!]: (prev[p.taskId!] || 0) + 1 }));
        }
      }
    );

    on('ripple_created', ({ payload: rp }: { payload?: Ripple }) => {
      if (!rp?.id || !rp.botId) return;
      const cur = optsRef.current;
      cur.setRipplesMap((prev) => ({
        ...prev,
        [rp.botId]: upsertRippleList(prev[rp.botId] || [], rp),
      }));
      cur.setRippleEventSeqMap((prev) => ({ ...prev, [rp.id]: (prev[rp.id] || 0) + 1 }));
    });

    on('ripple_updated', ({ payload: rp }: { payload?: Ripple }) => {
      if (!rp?.id || !rp.botId) return;
      const cur = optsRef.current;
      cur.setRipplesMap((prev) => ({
        ...prev,
        [rp.botId]: upsertRippleList(prev[rp.botId] || [], rp),
      }));
      cur.setRippleEventSeqMap((prev) => ({ ...prev, [rp.id]: (prev[rp.id] || 0) + 1 }));
    });

    on('ripple_post', ({ payload: post }: { payload?: RipplePost }) => {
      if (!post?.rippleId) return;
      optsRef.current.setRippleEventSeqMap((prev) => ({
        ...prev,
        [post.rippleId]: (prev[post.rippleId] || 0) + 1,
      }));
    });
  },
  [
    clearReconnectTimer,
    flushPendingTaskChunks,
    flushPendingTurnChunks,
    scheduleTaskChunkFlush,
    scheduleTurnChunkFlush,
    triggerResync,
  ]
  );

  useEffect(() => {
    if (typeof document === 'undefined') return;
    const onVisibilityChange = () => {
      if (document.hidden) return;
      if (!pendingHiddenReconnectRef.current) return;
      if (optsRef.current.loginOpenRef.current) {
        pendingHiddenReconnectRef.current = false;
        return;
      }
      const es = optsRef.current.esRef.current;
      if (!es || es.readyState === EventSource.CLOSED) {
        pendingHiddenReconnectRef.current = false;
        connectEvents({ resyncOnFirstReady: true, resetBackoff: false });
      }
    };
    document.addEventListener('visibilitychange', onVisibilityChange);
    return () => {
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, [connectEvents]);

  const maybeAutoOpenUnbox = useCallback((s: SettingsData | null) => {
    const cur = optsRef.current;
    if (cur.unboxAutoPromptedRef.current || cur.loginOpenRef.current) return;
    if (s?.onboarding?.needsSetup) {
      cur.unboxAutoPromptedRef.current = true;
      cur.setUnboxStep(1);
      cur.setUnboxOpen(true);
    }
  }, []);

  const runBoot = useCallback(() => {
    const cur = optsRef.current;
    cur.setBootError('');
    cur.setBootReady(false);
    const settingsPromise = cur.loadSettings().catch(() => null);
    cur
      .loadBots()
      .then(() => {
        connectEvents();
        void optsRef.current.refreshNodes();
        void optsRef.current.refreshTakeovers();
        void optsRef.current.refreshActiveDesktopTarget();
        void optsRef.current.refreshApprovals();
        void optsRef.current.refreshQuestions();
        void optsRef.current.refreshSecrets();
        void optsRef.current.refreshUpdateStatus();
        optsRef.current.setBootError('');
        optsRef.current.setBootReady(true);
        void settingsPromise.then((s) => {
          maybeAutoOpenUnbox(s);
        });
      })
      .catch((err) => {
        if (!optsRef.current.loginOpenRef.current) {
          const msg = err instanceof Error && err.message && err.message !== 'unauthorized' ? err.message : '';
          optsRef.current.setBootError(msg || 'failed');
        }
        optsRef.current.setBootReady(true);
      });
  }, [connectEvents, maybeAutoOpenUnbox]);

  useEffect(() => {
    runBoot();
    return () => {
      clearReconnectTimer();
      if (turnChunkFlushTimerRef.current !== null) {
        window.clearTimeout(turnChunkFlushTimerRef.current);
        turnChunkFlushTimerRef.current = null;
      }
      if (taskChunkFlushTimerRef.current !== null) {
        window.clearTimeout(taskChunkFlushTimerRef.current);
        taskChunkFlushTimerRef.current = null;
      }
      pendingTurnChunksRef.current.clear();
      pendingTaskChunksRef.current.clear();
      pendingHiddenReconnectRef.current = false;
      if (optsRef.current.sseOnlineRef) optsRef.current.sseOnlineRef.current = false;
      optsRef.current.esRef.current?.close();
    };
  }, [clearReconnectTimer, runBoot]);

  return { connectEvents, maybeAutoOpenUnbox, retryBoot: runBoot };
}
