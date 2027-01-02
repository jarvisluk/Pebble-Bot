import { useCallback, useEffect, useRef } from 'react'; import type React from 'react'; import type { ActiveDesktopTarget, BotDetail, BotReadPayload, BotStatus, BotTask, BotTaskEvent, CacheProbeJob, ChatMessage, ComposerPrediction, DeferredWakeup, LocalEmbedStatus, LocalEmbedStatusEvent, NodeInfo, PendingApproval, PendingQuestion, PendingSecretRequest, PinnedArtifact, PinnedArtifactsPayload, Ripple, RipplePost, RoutineRun, ScreenState, SettingsData, StageOpenEvent, TakeoverRequest, UpdateStatus } from '../types'; import { APIError, checkAuthStatus, classifyConnectionErrorKey, withProtocolQuery } from '../lib/api'; import { chatOutboxStore } from '../lib/chatOutbox'; import type { BotPaginationState } from '../lib/chatPagination'; import { applyIncomingMessageToReadState, areBotReadStatesEqual, EMPTY_BOT_READ_STATE, isUnreadCountingRole, readStateFromBotStatus, readStateFromPayload, type BotReadCursorState } from '../lib/chatReadSync'; import { applyComposerPredictionEvent, clearComposerPredictionForBots, clearStaleComposerPredictionOnMessage, reconcileBotComposerPrediction } from '../lib/composerPrediction'; import { liveTurnHasOutput } from '../lib/chatTimeline'; import { applyContextRotationToSession } from '../lib/contextStats'; import { diagLogger } from '../lib/diagnosticsLogger'; import { advanceBootstrapCursorState, advanceEventSeqCursor, advanceSseCursorString, appendBoundedTaskChunk, appendBoundedTaskLiveEvent, convergeBotBusyOnTerminalMessage, findDurableAssistantForLiveTurn, hasDurableReplyForLiveTurn, hasTerminalAssistantReplyForTurn, isTerminalAssistantMessage, mergeMessageUpdate, nextSseReconnectDelayMs, parseSseEventSeq, scheduleLiveTurnHandoff, shouldDropStaleReplayEvent, upsertIncomingMessage, type TurnIdentityRef } from '../lib/hubSync'; import { bubbleExpandStore } from '../lib/bubbleExpandStore'; import { isAgentReplyShadowedByAssistant, messageTurnKey } from '../lib/messagePreview'; import { applyToolUseEvent, applyTurnChunkBatch, applyTurnPlanEvent, applyTurnRetryEvent, applyTurnSteeredEvent, clearLiveTurn, mergeLiveTurnFromStatus, type LiveTurnFromStatus, type ToolUsePayload, type TurnChunkPayload, type TurnPlanPayload, type TurnRetryPayload, type TurnSteeredPayload } from '../lib/liveTurn'; import { liveTurnStore } from '../lib/liveTurnStore'; import { taskStreamStore } from '../lib/taskStreamStore'; import { isTaskTerminal, upsertRippleList, upsertTaskList } from '../lib/tasks'; const AUTH_PROBE_COOLDOWN_MS = 3000;
const RESYNC_COOLDOWN_MS = 1500;
const SYNC_MERGED_SETTINGS_COOLDOWN_MS = 1000;
const CHUNK_LEADING_WINDOW_MS = 16;
import type { BootstrapHydrationSnapshot } from './useHubData';
function shallowEqualObj(a: Record<string, unknown>, b: Record<string, unknown>): boolean {
  const keysA = Object.keys(a);
  if (keysA.length !== Object.keys(b).length) return false;
  for (let i = 0; i < keysA.length; i += 1) {
    const k = keysA[i];
    if (!Object.prototype.hasOwnProperty.call(b, k) || a[k] !== b[k]) return false;
  }
  return true;
}

function isBotStatusUnchanged(prev: BotStatus, next: BotStatus): boolean {
  if (prev === next) return true;
  const keysA = Object.keys(prev) as Array<keyof BotStatus>;
  const keysB = Object.keys(next) as Array<keyof BotStatus>;
  if (keysA.length !== keysB.length) return false;
  for (let i = 0; i < keysA.length; i += 1) {
    const k = keysA[i];
    if (!Object.prototype.hasOwnProperty.call(next, k)) return false;
    const va = prev[k];
    const vb = next[k];
    if (va === vb) continue;
    if (k === 'liveTurn') {
      if (
        prev.liveTurn?.turnId !== next.liveTurn?.turnId ||
        prev.liveTurn?.lastTool !== next.liveTurn?.lastTool ||
        prev.liveTurn?.afterMessageId !== next.liveTurn?.afterMessageId
      ) {
        return false;
      }
      continue;
    }
    if ((k === 'session' || k === 'composerPrediction') && va && vb && typeof va === 'object' && typeof vb === 'object') {
      if (!shallowEqualObj(va as unknown as Record<string, unknown>, vb as unknown as Record<string, unknown>)) return false;
      continue;
    }
    if (Array.isArray(va) && Array.isArray(vb) && va.length === 0 && vb.length === 0) continue;
    return false;
  }
  return true;
}

export interface UseHubEventsOpts {
  clientId?: string; esRef: React.MutableRefObject<EventSource | null>; lastEventIdRef: React.MutableRefObject<number>; sseOnlineRef?: React.MutableRefObject<boolean>; sseGenRef?: React.MutableRefObject<number>; serverSupportsClientMsgIDEchoRef?: React.MutableRefObject<boolean>; serverSupportsReadSyncRef?: React.MutableRefObject<boolean>; paginationMapRef?: React.MutableRefObject<Record<string, BotPaginationState>>; activeBotIdRef: React.MutableRefObject<string | null>; seenIdsRef?: React.MutableRefObject<Set<string>>; liveMessageIdsRef?: React.MutableRefObject<Set<string>>; msgsMapRef?: React.MutableRefObject<Record<string, ChatMessage[]>>; lastMapRef?: React.MutableRefObject<Record<string, ChatMessage>>; deskOpenRef: React.MutableRefObject<boolean>; deskTargetRef: React.MutableRefObject<string>; panelOpenRef: React.MutableRefObject<boolean>; panelDetailRef: React.MutableRefObject<BotDetail | null>; unboxAutoPromptedRef: React.MutableRefObject<boolean>; loginOpenRef: React.MutableRefObject<boolean>; loadBots: () => Promise<BootstrapHydrationSnapshot>; loadMessages?: (id: string, initial?: boolean, opts?: { force?: boolean; }) => Promise<void>; markMessageUpdated?: (msgId: string) => void; onBotMessagesMutated?: (botId: string) => void; onDetachedNewMessage?: (botId: string) => void; onBotReadEvent?: (payload: BotReadPayload) => void; onActiveBotNewMessage?: (botId: string, msg: ChatMessage) => void; onComposerPredictionCleared?: (botId: string, payload?: ComposerPrediction) => void; invalidateSyncedBots?: (clearEtags?: boolean) => void; loadSettings: (fresh?: boolean) => Promise<SettingsData>; refreshNodes: () => Promise<void>;
  refreshTakeovers: () => Promise<void>; refreshActiveDesktopTarget: () => Promise<void>; refreshApprovals: () => Promise<void>; refreshQuestions: () => Promise<void>; refreshSecrets: () => Promise<void>; refreshUpdateStatus: () => Promise<void>; removeBotLocally: (id: string) => void; applyActiveDesktopTarget: (next: ActiveDesktopTarget, notifyFallback?: boolean) => void; onStageOpenEvent: (botId: string, payload: StageOpenEvent) => void; onRoutineRunError?: (run: RoutineRun) => void; setMsgsMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage[]>>>; setLastMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage>>>; setUnreadMap: React.Dispatch<React.SetStateAction<Record<string, number>>>; setReadStateMap?: React.Dispatch<React.SetStateAction<Record<string, BotReadCursorState>>>; setToolMap: React.Dispatch<React.SetStateAction<Record<string, string>>>; setBots: React.Dispatch<React.SetStateAction<BotStatus[]>>; setPanelDetail?: React.Dispatch<React.SetStateAction<BotDetail | null>>; setTasksMap: React.Dispatch<React.SetStateAction<Record<string, BotTask[]>>>;
  setTaskToolMap?: React.Dispatch<React.SetStateAction<Record<string, string>>>; setTaskChunksMap?: React.Dispatch<React.SetStateAction<Record<string, string>>>; setTaskEventSeqMap?: React.Dispatch<React.SetStateAction<Record<string, number>>>; setTaskLiveEventsMap?: React.Dispatch<React.SetStateAction<Record<string, BotTaskEvent[]>>>; setPinnedArtifactsMap?: React.Dispatch<React.SetStateAction<Record<string, PinnedArtifact[]>>>; setRipplesMap: React.Dispatch<React.SetStateAction<Record<string, Ripple[]>>>; setRippleEventSeqMap: React.Dispatch<React.SetStateAction<Record<string, number>>>; setWakeupsMap?: React.Dispatch<React.SetStateAction<Record<string, DeferredWakeup[]>>>; setNodesFromEvents: React.Dispatch<React.SetStateAction<NodeInfo[] | null>>; setLiveScreen: React.Dispatch<React.SetStateAction<ScreenState | null>>; setScreenSeq: React.Dispatch<React.SetStateAction<number>>; setTakeovers: React.Dispatch<React.SetStateAction<TakeoverRequest[]>>; setQuestions: React.Dispatch<React.SetStateAction<PendingQuestion[]>>; setApprovals: React.Dispatch<React.SetStateAction<PendingApproval[]>>; setSecrets: React.Dispatch<React.SetStateAction<PendingSecretRequest[]>>; setRoutineRefreshSeq: React.Dispatch<React.SetStateAction<number>>;
  setClusterRefreshSeq?: React.Dispatch<React.SetStateAction<number>>; setOfflinePrimaryHosts?: React.Dispatch<React.SetStateAction<import('../types').PrimaryHostOfflineAlert[]>>; setSystemAlerts?: React.Dispatch<React.SetStateAction<import('../types').SystemAlert[]>>; setLanJoinRequests?: React.Dispatch<React.SetStateAction<import('../types').LANJoinRequestView[]>>; setProjectRefreshSeq?: React.Dispatch<React.SetStateAction<number>>; setVaultRefreshSeq?: React.Dispatch<React.SetStateAction<number>>; setUpdateStatus: React.Dispatch<React.SetStateAction<UpdateStatus | null>>; setCacheProbeEvent: React.Dispatch<React.SetStateAction<{ seq: number; job: CacheProbeJob; } | null>>; setLocalEmbedEvent: React.Dispatch<React.SetStateAction<LocalEmbedStatusEvent | null>>; setUnboxStep: React.Dispatch<React.SetStateAction<1 | 2 | 3>>; setUnboxOpen: React.Dispatch<React.SetStateAction<boolean>>; setBootReady: React.Dispatch<React.SetStateAction<boolean>>; setBootError: React.Dispatch<React.SetStateAction<string>>; onTerminalUpdated?: (term: import('../types').TerminalSession) => void; onTerminalClosed?: (term: import('../types').TerminalSession) => void; onSseConnectionChange?: (online: boolean) => void;
}
export function shouldDispatchResyncRequiredLoad(
  loadInFlightBotId: string | null,
  activeBotId: string | null | undefined,
): boolean {
  if (!activeBotId) return false;
  return loadInFlightBotId !== activeBotId;
}

export function useHubEvents(opts: UseHubEventsOpts) {
  const optsRef = useRef(opts); optsRef.current = opts; const seenAssistantTurnsRef = useRef<Set<string>>(new Set()); const seenAssistantTurnsByBotRef = useRef<Map<string, Set<string>>>(new Map()); const seenEventMsgIdsRef = useRef<Set<string>>(new Set()); const authProbeInFlightRef = useRef(false); const lastAuthProbeAtRef = useRef(0); const lastEventCursorRef = useRef(''); const bootstrapFloorRef = useRef<{ epoch: string; seq: number }>({ epoch: '', seq: 0 }); const liveTurnHandoffCancelsRef = useRef<Map<string, () => void>>(new Map());
  const cancelLiveTurnHandoff = useCallback((botId: string) => {
    const cancel = liveTurnHandoffCancelsRef.current.get(botId);
    if (cancel) {
      liveTurnHandoffCancelsRef.current.delete(botId);
      cancel();
    }
  }, []);
  const clearAllLiveTurnHandoffs = useCallback(() => {
    for (const cancel of liveTurnHandoffCancelsRef.current.values()) {
      cancel();
    }
    liveTurnHandoffCancelsRef.current.clear();
  }, []);
  const seedCursorFromBootstrap = useCallback((boot?: BootstrapHydrationSnapshot | null) => {
    if (!boot) return;
    const next = advanceBootstrapCursorState(
      {
        lastEventCursor: lastEventCursorRef.current,
        lastEventId: optsRef.current.lastEventIdRef.current,
        bootstrapFloorEpoch: bootstrapFloorRef.current.epoch,
        bootstrapFloorSeq: bootstrapFloorRef.current.seq,
      },
      boot,
    );
    lastEventCursorRef.current = next.lastEventCursor;
    optsRef.current.lastEventIdRef.current = next.lastEventId;
    bootstrapFloorRef.current = {
      epoch: next.bootstrapFloorEpoch,
      seq: next.bootstrapFloorSeq,
    };
  }, []); const reconnectTimerRef = useRef<number | null>(null); const reconnectAttemptRef = useRef(0); const pendingHiddenReconnectRef = useRef(false); const resyncInFlightRef = useRef(false); const resyncMessagesInFlightBotRef = useRef<string | null>(null); const lastResyncAtRef = useRef(0); const lastSyncMergedSettingsAtRef = useRef(0); const syncMergedSettingsTimerRef = useRef<number | null>(null); const pendingTurnChunksRef = useRef<Map<string, TurnChunkPayload[]>>(new Map()); const turnChunkFlushTimerRef = useRef<number | null>(null); const turnChunkFlushIsRafRef = useRef(false); const lastTurnChunkFlushAtRef = useRef(-Infinity); const pendingTaskChunksRef = useRef<Map<string, string[]>>(new Map()); const taskChunkFlushTimerRef = useRef<number | null>(null); const taskChunkFlushIsRafRef = useRef(false); const lastTaskChunkFlushAtRef = useRef(-Infinity);
  const cancelTurnChunkFlush = useCallback(() => { if (turnChunkFlushTimerRef.current !== null) { if (turnChunkFlushIsRafRef.current && typeof window.cancelAnimationFrame === 'function') { window.cancelAnimationFrame(turnChunkFlushTimerRef.current); } else { window.clearTimeout(turnChunkFlushTimerRef.current); } turnChunkFlushTimerRef.current = null; turnChunkFlushIsRafRef.current = false; } }, []);
  const cancelTaskChunkFlush = useCallback(() => { if (taskChunkFlushTimerRef.current !== null) { if (taskChunkFlushIsRafRef.current && typeof window.cancelAnimationFrame === 'function') { window.cancelAnimationFrame(taskChunkFlushTimerRef.current); } else { window.clearTimeout(taskChunkFlushTimerRef.current); } taskChunkFlushTimerRef.current = null; taskChunkFlushIsRafRef.current = false; } }, []);
  const flushPendingTurnChunks = useCallback((botId?: string) => { const queue = pendingTurnChunksRef.current; if (queue.size === 0) return; lastTurnChunkFlushAtRef.current = performance.now(); if (botId) { const items = queue.get(botId); if (!items || items.length === 0) return; queue.delete(botId); if (queue.size === 0) { cancelTurnChunkFlush(); } liveTurnStore.update((prev) => applyTurnChunkBatch(prev, botId, items)); return; } cancelTurnChunkFlush(); const entries = Array.from(queue.entries()); queue.clear(); liveTurnStore.update((prev) => { let next = prev; for (const [bid, items] of entries) { next = applyTurnChunkBatch(next, bid, items); } return next; }); }, [cancelTurnChunkFlush]);
  const scheduleTurnChunkFlush = useCallback(() => { if (turnChunkFlushTimerRef.current !== null) return; const now = performance.now(); if (now - lastTurnChunkFlushAtRef.current >= CHUNK_LEADING_WINDOW_MS) { flushPendingTurnChunks(); return; } if (typeof window.requestAnimationFrame === 'function') { turnChunkFlushIsRafRef.current = true; turnChunkFlushTimerRef.current = window.requestAnimationFrame(() => { turnChunkFlushTimerRef.current = null; turnChunkFlushIsRafRef.current = false; flushPendingTurnChunks(); }); } else { turnChunkFlushIsRafRef.current = false; turnChunkFlushTimerRef.current = window.setTimeout(() => { turnChunkFlushTimerRef.current = null; flushPendingTurnChunks(); }, CHUNK_LEADING_WINDOW_MS); } }, [flushPendingTurnChunks]);
  const flushPendingTaskChunks = useCallback((taskId?: string) => { const queue = pendingTaskChunksRef.current; if (queue.size === 0) return; lastTaskChunkFlushAtRef.current = performance.now(); if (taskId) { const chunks = queue.get(taskId); if (!chunks || chunks.length === 0) return; queue.delete(taskId); if (queue.size === 0) { cancelTaskChunkFlush(); } const joined = chunks.length === 1 ? chunks[0] : chunks.join(''); taskStreamStore.setChunks((prev) => appendBoundedTaskChunk(prev, taskId, joined)); optsRef.current.setTaskChunksMap?.((prev) => appendBoundedTaskChunk(prev, taskId, joined)); return; } cancelTaskChunkFlush(); const entries = Array.from(queue.entries()); queue.clear(); taskStreamStore.setChunks((prev) => { let next = prev; for (const [tid, chunks] of entries) { if (chunks.length === 0) continue; next = appendBoundedTaskChunk(next, tid, chunks.length === 1 ? chunks[0] : chunks.join('')); } return next; }); if (optsRef.current.setTaskChunksMap) { optsRef.current.setTaskChunksMap((prev) => { let next = prev; for (const [tid, chunks] of entries) { if (chunks.length === 0) continue; next = appendBoundedTaskChunk(next, tid, chunks.length === 1 ? chunks[0] : chunks.join('')); } return next; }); } }, [cancelTaskChunkFlush]);
  const scheduleTaskChunkFlush = useCallback(() => { if (taskChunkFlushTimerRef.current !== null) return; const now = performance.now(); if (now - lastTaskChunkFlushAtRef.current >= CHUNK_LEADING_WINDOW_MS) { flushPendingTaskChunks(); return; } if (typeof window.requestAnimationFrame === 'function') { taskChunkFlushIsRafRef.current = true; taskChunkFlushTimerRef.current = window.requestAnimationFrame(() => { taskChunkFlushTimerRef.current = null; taskChunkFlushIsRafRef.current = false; flushPendingTaskChunks(); }); } else { taskChunkFlushIsRafRef.current = false; taskChunkFlushTimerRef.current = window.setTimeout(() => { taskChunkFlushTimerRef.current = null; flushPendingTaskChunks(); }, CHUNK_LEADING_WINDOW_MS); } }, [flushPendingTaskChunks]); const clearReconnectTimer = useCallback(() => { if (reconnectTimerRef.current !== null) { window.clearTimeout(reconnectTimerRef.current); reconnectTimerRef.current = null; } }, []);
  const scheduleSyncMergedSettingsRefresh = useCallback(() => {
    const now = Date.now();
    const elapsed = now - lastSyncMergedSettingsAtRef.current;
    if (elapsed >= SYNC_MERGED_SETTINGS_COOLDOWN_MS) {
      if (syncMergedSettingsTimerRef.current !== null) {
        window.clearTimeout(syncMergedSettingsTimerRef.current);
        syncMergedSettingsTimerRef.current = null;
      }
      lastSyncMergedSettingsAtRef.current = now;
      void optsRef.current.loadSettings().catch(() => {});
      return;
    }
    if (syncMergedSettingsTimerRef.current !== null) return;
    syncMergedSettingsTimerRef.current = window.setTimeout(() => {
      syncMergedSettingsTimerRef.current = null;
      lastSyncMergedSettingsAtRef.current = Date.now();
      void optsRef.current.loadSettings().catch(() => {});
    }, Math.max(0, SYNC_MERGED_SETTINGS_COOLDOWN_MS - elapsed));
  }, []);
  const triggerResync = useCallback(async (force = false) => {
    const now = Date.now();
    if (resyncInFlightRef.current || (!force && now - lastResyncAtRef.current < RESYNC_COOLDOWN_MS)) return;
    if (optsRef.current.loginOpenRef.current) return;
    resyncInFlightRef.current = true;
    lastResyncAtRef.current = now;
    try {
      const cur = optsRef.current;
      const updateTask = cur.refreshUpdateStatus();
      const boot = await cur.loadBots().catch(() => null);
      seedCursorFromBootstrap(boot);
      const followups: Array<Promise<unknown>> = [updateTask];
      if (!boot?.settings) followups.push(cur.loadSettings());
      if (!boot?.nodes) followups.push(cur.refreshNodes());
      if (!boot?.takeovers) followups.push(cur.refreshTakeovers());
      if (!boot?.desktopTargets) followups.push(cur.refreshActiveDesktopTarget());
      if (!boot?.approvals) followups.push(cur.refreshApprovals());
      if (!boot?.questions) followups.push(cur.refreshQuestions());
      if (!boot?.secrets) followups.push(cur.refreshSecrets());
      await Promise.allSettled(followups);
      cur.setClusterRefreshSeq?.((n) => n + 1);
      cur.setProjectRefreshSeq?.((n) => n + 1);
      cur.setVaultRefreshSeq?.((n) => n + 1);
    } finally {
      resyncInFlightRef.current = false;
    }
  }, [seedCursorFromBootstrap]);
  const connectEvents = useCallback(
    (connectOpts?: { resyncOnFirstReady?: boolean; resetBackoff?: boolean; }) => {
      clearReconnectTimer(); pendingHiddenReconnectRef.current = false; if (connectOpts?.resetBackoff !== false) { reconnectAttemptRef.current = 0; } optsRef.current.esRef.current?.close(); if (optsRef.current.sseOnlineRef) optsRef.current.sseOnlineRef.current = false; if (optsRef.current.sseGenRef) optsRef.current.sseGenRef.current += 1; optsRef.current.invalidateSyncedBots?.(); const resumeCursor = lastEventCursorRef.current; const sseParams = new URLSearchParams(); if (resumeCursor) sseParams.set('since', resumeCursor); const cid = (optsRef.current.clientId || '').trim(); if (cid) sseParams.set('clientId', cid); const sseQs = sseParams.toString(); const eventsPath = sseQs ? `/api/events?${sseQs}` : '/api/events'; const es = new EventSource(withProtocolQuery(eventsPath)); optsRef.current.esRef.current = es; let openedCount = 0; let resyncOnFirstReady = Boolean(connectOpts?.resyncOnFirstReady); let pendingClosedProbe = false;
      const scheduleReconnectIfClosed = () => { if (optsRef.current.esRef.current !== es || optsRef.current.loginOpenRef.current) return; if (es.readyState !== EventSource.CLOSED) return; clearReconnectTimer(); if (typeof document !== 'undefined' && document.hidden) { pendingHiddenReconnectRef.current = true; return; } const delayMs = nextSseReconnectDelayMs(reconnectAttemptRef.current); reconnectAttemptRef.current += 1; reconnectTimerRef.current = window.setTimeout(() => { reconnectTimerRef.current = null; if (optsRef.current.esRef.current !== es || optsRef.current.loginOpenRef.current) return; if (typeof document !== 'undefined' && document.hidden) { pendingHiddenReconnectRef.current = true; return; } connectEvents({ resyncOnFirstReady: true, resetBackoff: false }); }, delayMs); };
      const runAuthProbe = (forceOnClosed: boolean) => {
        if (optsRef.current.esRef.current !== es) return; if (optsRef.current.loginOpenRef.current) { es.close(); optsRef.current.esRef.current = null; clearReconnectTimer(); pendingHiddenReconnectRef.current = false; reconnectAttemptRef.current = 0; return; } if (forceOnClosed && typeof document !== 'undefined' && document.hidden) { scheduleReconnectIfClosed(); return; } if (authProbeInFlightRef.current) { if (forceOnClosed) pendingClosedProbe = true; return; } const now = Date.now(); if (!forceOnClosed && now - lastAuthProbeAtRef.current < AUTH_PROBE_COOLDOWN_MS) { return; } authProbeInFlightRef.current = true; lastAuthProbeAtRef.current = now;
        void checkAuthStatus() .then((status) => { if (optsRef.current.esRef.current !== es) return; if (status === 'unauthorized') { es.close(); optsRef.current.esRef.current = null; clearReconnectTimer(); pendingHiddenReconnectRef.current = false; reconnectAttemptRef.current = 0; return; } if (status === 'reconnect') { es.close(); scheduleReconnectIfClosed(); return; } if (es.readyState === EventSource.CLOSED) { scheduleReconnectIfClosed(); } }) .finally(() => { authProbeInFlightRef.current = false; if (pendingClosedProbe && optsRef.current.esRef.current === es) { pendingClosedProbe = false; runAuthProbe(true); } });
      };
      es.onerror = () => { if (optsRef.current.esRef.current !== es) return; if (!optsRef.current.loginOpenRef.current) { diagLogger.log('warn', 'sse', 'SSE connection error', { readyState: String(es.readyState), attempt: String(reconnectAttemptRef.current) }); } if (es.readyState !== EventSource.OPEN) { if (optsRef.current.sseOnlineRef) optsRef.current.sseOnlineRef.current = false; optsRef.current.onSseConnectionChange?.(false); if (optsRef.current.sseGenRef) optsRef.current.sseGenRef.current += 1; optsRef.current.invalidateSyncedBots?.(); } runAuthProbe(es.readyState === EventSource.CLOSED); }; es.addEventListener('ready', () => { if (optsRef.current.esRef.current !== es) return; reconnectAttemptRef.current = 0; pendingHiddenReconnectRef.current = false; openedCount += 1; if (optsRef.current.sseOnlineRef) optsRef.current.sseOnlineRef.current = true; optsRef.current.onSseConnectionChange?.(true); const shouldFullResync = (openedCount > 1 && !lastEventCursorRef.current) || (resyncOnFirstReady && !resumeCursor); resyncOnFirstReady = false; if (shouldFullResync) { if (optsRef.current.sseGenRef) optsRef.current.sseGenRef.current += 1; optsRef.current.invalidateSyncedBots?.(); void triggerResync(); } });
      es.addEventListener('resync_required', (e) => { if (optsRef.current.esRef.current !== es) return; const me = e as MessageEvent; if (me.lastEventId) { lastEventCursorRef.current = me.lastEventId; } try { const parsed = JSON.parse(me.data) as { payload?: { epoch?: string; latestSeq?: number; reason?: string; }; }; const latestSeq = parsed?.payload?.latestSeq; const epoch = parsed?.payload?.epoch; if (typeof latestSeq === 'number' && Number.isFinite(latestSeq) && latestSeq >= 0) { optsRef.current.lastEventIdRef.current = latestSeq; if (epoch) { lastEventCursorRef.current = `${epoch}:${latestSeq}`; } } } catch {} const cur = optsRef.current; if (cur.sseGenRef) cur.sseGenRef.current += 1; cur.invalidateSyncedBots?.(true); if (!cur.loginOpenRef.current) { const activeId = cur.activeBotIdRef.current; if (activeId && cur.loadMessages && shouldDispatchResyncRequiredLoad(resyncMessagesInFlightBotRef.current, activeId)) { resyncMessagesInFlightBotRef.current = activeId; Promise.resolve(cur.loadMessages(activeId, true, { force: true })).catch(() => {}).finally(() => { if (resyncMessagesInFlightBotRef.current === activeId) { resyncMessagesInFlightBotRef.current = null; } }); } } void triggerResync(true); });
    const hasTerminalReplyForBotTurn = (botId: string, turnRef: TurnIdentityRef | undefined | null): boolean => {
      const cur = optsRef.current;
      if (hasTerminalAssistantReplyForTurn(cur.msgsMapRef?.current[botId], turnRef)) return true;
      const lastMsg = cur.lastMapRef?.current[botId];
      return lastMsg ? hasTerminalAssistantReplyForTurn([lastMsg], turnRef) : false;
    };
    const on = (type: string, fn: (data: any) => void) => { es.addEventListener(type, (e) => { if (optsRef.current.esRef.current !== es) return; const me = e as MessageEvent; try { const parsed = JSON.parse(me.data); const floor = bootstrapFloorRef.current; if (shouldDropStaleReplayEvent(floor.epoch, floor.seq, me.lastEventId, parsed?.seq)) { return; } if (me.lastEventId) { lastEventCursorRef.current = advanceSseCursorString(lastEventCursorRef.current, optsRef.current.lastEventIdRef.current, me.lastEventId); } const parsedLastId = parseSseEventSeq(me.lastEventId); const rawId = Number.isFinite(parsedLastId) && parsedLastId > 0 ? parsedLastId : parsed?.seq; const { nextCursor, regressed } = advanceEventSeqCursor(optsRef.current.lastEventIdRef.current, rawId); optsRef.current.lastEventIdRef.current = nextCursor; if (regressed) { void triggerResync(); } fn(parsed); } catch {} }); };
    on('message', ({ payload: m }: { payload?: ChatMessage; }) => {
      if (!m?.botId) return; flushPendingTurnChunks(m.botId); const cur = optsRef.current; let alreadySeen = Boolean(m.id && (seenEventMsgIdsRef.current.has(m.id) || cur.seenIdsRef?.current.has(m.id) || cur.lastMapRef?.current[m.botId]?.id === m.id)); if (!alreadySeen && m.id) { const existingList = cur.msgsMapRef?.current[m.botId]; if (existingList) { for (let i = existingList.length - 1; i >= 0; i -= 1) { if (existingList[i].id === m.id) { alreadySeen = true; break; } } } } if (m.id) { const seen = seenEventMsgIdsRef.current; seen.add(m.id); if (seen.size > 4000) { const oldest = seen.values().next().value; if (oldest) seen.delete(oldest); } if (!alreadySeen && cur.liveMessageIdsRef) { const live = cur.liveMessageIdsRef.current; live.add(m.id); if (live.size > 4000) { const oldest = live.values().next().value; if (oldest) live.delete(oldest); } } }
      const strictEcho = Boolean(cur.serverSupportsClientMsgIDEchoRef?.current);
      const isDetachedWindow = Boolean(cur.paginationMapRef?.current[m.botId]?.detached);
      chatOutboxStore.reconcileIncomingBotMessage(m.botId, m, { serverSupportsClientMsgIDEcho: strictEcho });
      if (isDetachedWindow) {
        if (!alreadySeen && m.role !== 'internal' && m.role !== 'context_rotation') {
          cur.onDetachedNewMessage?.(m.botId);
        }
      } else {
        if (cur.msgsMapRef) {
          const curList = cur.msgsMapRef.current[m.botId] || [];
          const syncRes = upsertIncomingMessage(curList, m, { serverSupportsClientMsgIDEcho: strictEcho });
          if (syncRes.changed) {
            cur.msgsMapRef.current = { ...cur.msgsMapRef.current, [m.botId]: syncRes.list };
          }
        }
        cur.setMsgsMap((prev) => { const list = prev[m.botId] || []; const res = upsertIncomingMessage(list, m, { serverSupportsClientMsgIDEcho: strictEcho }); if (res.matchedClientMsgId) { chatOutboxStore.removeBotItem(m.botId, res.matchedClientMsgId); } if (!res.changed) return prev; if (res.replacedPlaceholder && m.id) { cur.seenIdsRef?.current.add(m.id); } return { ...prev, [m.botId]: res.list }; }); cur.onBotMessagesMutated?.(m.botId);
      }
      const isBeforeLiveAnchor = (msgId: string | undefined, afterId: string | undefined): boolean => {
        if (!msgId || !afterId || msgId === afterId) return false;
        const list = cur.msgsMapRef?.current[m.botId];
        if (!list || list.length === 0) return false;
        let msgIdx = -1;
        let afterIdx = -1;
        for (let i = list.length - 1; i >= 0; i -= 1) {
          const id = list[i].id;
          if (afterIdx < 0 && id === afterId) afterIdx = i;
          if (msgIdx < 0 && id === msgId) msgIdx = i;
          if (afterIdx >= 0 && msgIdx >= 0) break;
        }
        return afterIdx >= 0 && msgIdx >= 0 && msgIdx < afterIdx;
      };
      if (m.role === 'user' || m.role === 'context_rotation') {
        bubbleExpandStore.clearPendingCarryover(m.botId);
        if (m.role === 'user' && !m.steered && liveTurnHandoffCancelsRef.current.has(m.botId)) {
          const heldLt = liveTurnStore.getLiveTurn(m.botId);
          if (heldLt && !(heldLt.afterMessageId || '').trim()) {
            cancelLiveTurnHandoff(m.botId);
            pendingTurnChunksRef.current.delete(m.botId);
            const durableAssistant = findDurableAssistantForLiveTurn(cur.msgsMapRef?.current[m.botId], heldLt);
            bubbleExpandStore.carryoverLiveTurn(m.botId, heldLt, durableAssistant?.id);
            cur.setToolMap((tm) => { if (!(m.botId in tm)) return tm; const copy = { ...tm }; delete copy[m.botId]; return copy; });
            liveTurnStore.update((prev) => clearLiveTurn(prev, m.botId));
          }
        }
      }
      if (m.role === 'agent_reply') {
        const lt = liveTurnStore.getLiveTurn(m.botId);
        if (lt && !isBeforeLiveAnchor(m.id, lt.afterMessageId) && (!lt.turn || !m.turn || m.turn === lt.turn) && (!lt.sessionId || !m.sessionId || lt.sessionId === m.sessionId)) {
          const durableAssistant = findDurableAssistantForLiveTurn(cur.msgsMapRef?.current[m.botId], lt);
          bubbleExpandStore.carryoverLiveTurn(m.botId, lt, durableAssistant?.id);
          cancelLiveTurnHandoff(m.botId);
          cur.setToolMap((tm) => { if (!(m.botId in tm)) return tm; const copy = { ...tm }; delete copy[m.botId]; return copy; });
          liveTurnStore.update((prev) => clearLiveTurn(prev, m.botId));
        }
      } else if (m.role === 'assistant') {
        const isTerminal = isTerminalAssistantMessage(m);
        const isTurnFinal = isTerminal || liveTurnHandoffCancelsRef.current.has(m.botId);
        const lt = liveTurnStore.getLiveTurn(m.botId);
        const matchesLiveTurn = Boolean(lt && !isBeforeLiveAnchor(m.id, lt.afterMessageId) && (!lt.turn || !m.turn || m.turn === lt.turn) && (!lt.sessionId || !m.sessionId || lt.sessionId === m.sessionId));
        if (matchesLiveTurn && lt) {
          if (isTurnFinal) {
            bubbleExpandStore.carryoverLiveTurn(m.botId, lt, m.id);
            cancelLiveTurnHandoff(m.botId);
            cur.setToolMap((tm) => { if (!(m.botId in tm)) return tm; const copy = { ...tm }; delete copy[m.botId]; return copy; });
            liveTurnStore.update((prev) => clearLiveTurn(prev, m.botId));
          } else {
            bubbleExpandStore.carryoverLiveTurn(m.botId, lt, m.id, { cleanupLiveKeys: false });
          }
        } else {
          bubbleExpandStore.consumePendingCarryover(m.botId, m, { isBeforeAnchor: isBeforeLiveAnchor });
        }
        if (isTerminal) {
          const remainingLive = liveTurnStore.getLiveTurn(m.botId);
          cur.setBots((prev) => convergeBotBusyOnTerminalMessage(prev, m, { activeLiveTurn: remainingLive, isBeforeAnchor: isBeforeLiveAnchor }));
          if (!remainingLive) {
            cur.setToolMap((tm) => { if (!(m.botId in tm)) return tm; const copy = { ...tm }; delete copy[m.botId]; return copy; });
            if (cur.panelDetailRef.current?.id === m.botId && cur.panelDetailRef.current.busy && !cur.panelDetailRef.current.compacting) {
              cur.setPanelDetail?.((prev) => (prev && prev.id === m.botId && prev.busy && !prev.compacting ? { ...prev, busy: false, liveTurn: undefined } : prev));
            }
          }
        }
      }
      if (m.role === 'context_rotation' && !alreadySeen && m.rotation) {
        const rot = m.rotation;
        cur.setBots((prev) => {
          const idx = prev.findIndex((b) => b.id === m.botId);
          if (idx < 0) return prev;
          const curBot = prev[idx];
          const nextSess = applyContextRotationToSession(curBot.session, rot);
          if (nextSess === curBot.session) return prev;
          const copy = [...prev];
          copy[idx] = { ...curBot, session: nextSess };
          return copy;
        });
      }
      if (m.role === 'user' || m.role === 'system' || m.role === 'context_rotation') { const botKeys = seenAssistantTurnsByBotRef.current.get(m.botId); if (botKeys) { for (const k of botKeys) seenAssistantTurnsRef.current.delete(k); seenAssistantTurnsByBotRef.current.delete(m.botId); } } else if (m.role === 'assistant') { const key = messageTurnKey(m); if (key) { const turns = seenAssistantTurnsRef.current; turns.add(key); let botKeys = seenAssistantTurnsByBotRef.current.get(m.botId); if (!botKeys) { botKeys = new Set<string>(); seenAssistantTurnsByBotRef.current.set(m.botId, botKeys); } botKeys.add(key); if (turns.size > 500) { const oldest = turns.values().next().value; if (oldest) { turns.delete(oldest); const sep = oldest.indexOf(':'); if (sep > 0) { const oldBot = oldest.slice(0, sep); const oldSet = seenAssistantTurnsByBotRef.current.get(oldBot); if (oldSet) { oldSet.delete(oldest); if (oldSet.size === 0) seenAssistantTurnsByBotRef.current.delete(oldBot); } } } } } }
      if (m.role !== 'system' && m.role !== 'context_rotation') { const shadowed = isAgentReplyShadowedByAssistant(m, { currentLast: cur.lastMapRef?.current[m.botId], existingMessages: cur.msgsMapRef?.current[m.botId], seenAssistantTurnKeys: seenAssistantTurnsRef.current }); if (!shadowed) { cur.setLastMap((prev) => { if (isAgentReplyShadowedByAssistant(m, { currentLast: prev[m.botId], seenAssistantTurnKeys: seenAssistantTurnsRef.current })) { return prev; } return { ...prev, [m.botId]: m }; }); if (!alreadySeen) { if (cur.serverSupportsReadSyncRef?.current) { if (isUnreadCountingRole(m.role)) { if (cur.activeBotIdRef.current !== m.botId) { cur.setReadStateMap?.((prev) => { const existing = prev[m.botId]; const next = applyIncomingMessageToReadState(existing, m); if (next === (existing ?? EMPTY_BOT_READ_STATE)) return prev; return { ...prev, [m.botId]: next }; }); } else { cur.onActiveBotNewMessage?.(m.botId, m); } } } else if (cur.activeBotIdRef.current !== m.botId) { cur.setUnreadMap((prev) => ({ ...prev, [m.botId]: (prev[m.botId] || 0) + 1 })); } } } }
      cur.setBots((prev) => clearStaleComposerPredictionOnMessage(prev, m));
    });
    on('bot_read', ({ payload }: { payload?: BotReadPayload; }) => {
      if (!payload?.botId) return;
      const cur = optsRef.current;
      const nextRead = readStateFromPayload(payload);
      cur.setReadStateMap?.((prev) => {
        if (areBotReadStatesEqual(prev[payload.botId], nextRead)) return prev;
        return { ...prev, [payload.botId]: nextRead };
      });
      cur.setBots((prev) => {
        const idx = prev.findIndex((b) => b.id === payload.botId);
        if (idx < 0) return prev;
        const b = prev[idx];
        if (
          b.unreadCount === nextRead.unreadCount &&
          (b.lastReadAt || '') === nextRead.lastReadAt &&
          (b.lastReadMsgId || '') === nextRead.lastReadMsgId &&
          (b.firstUnreadMsgId || '') === nextRead.firstUnreadMsgId &&
          Boolean(b.manualUnread) === nextRead.manualUnread
        ) {
          return prev;
        }
        const copy = [...prev];
        copy[idx] = {
          ...b,
          unreadCount: nextRead.unreadCount,
          lastReadAt: nextRead.lastReadAt || undefined,
          lastReadMsgId: nextRead.lastReadMsgId || undefined,
          firstUnreadMsgId: nextRead.firstUnreadMsgId || undefined,
          manualUnread: nextRead.manualUnread || undefined,
        };
        return copy;
      });
      cur.onBotReadEvent?.(payload);
    });
    on('bot_pinned_artifacts', ({ payload }: { payload?: PinnedArtifactsPayload; }) => {
      if (!payload?.botId) return;
      optsRef.current.setPinnedArtifactsMap?.((prev) => ({
        ...prev,
        [payload.botId]: Array.isArray(payload.artifacts) ? payload.artifacts : [],
      }));
    });
    on('message_updated', ({ payload: m }: { payload?: ChatMessage; }) => { if (!m?.botId || !m.id) return; const cur = optsRef.current; cur.markMessageUpdated?.(m.id); cur.setMsgsMap((prev) => { const list = prev[m.botId]; if (!list) return prev; let idx = -1; for (let i = list.length - 1; i >= 0; i -= 1) { if (list[i].id === m.id) { idx = i; break; } } if (idx < 0) return prev; const copy = [...list]; copy[idx] = mergeMessageUpdate(list[idx], m); return { ...prev, [m.botId]: copy }; }); cur.setLastMap((prev) => { const existing = prev[m.botId]; if (!existing || existing.id !== m.id) return prev; return { ...prev, [m.botId]: mergeMessageUpdate(existing, m) }; }); cur.onBotMessagesMutated?.(m.botId); });
    on('bot_status', ({ payload: st }: { payload?: BotStatus; }) => {
      if (!st) return;
      const cur = optsRef.current;
      if (st.busy && !st.compacting && st.liveTurn && hasTerminalReplyForBotTurn(st.id, st.liveTurn)) {
        pendingTurnChunksRef.current.delete(st.id);
        const activeLt = liveTurnStore.getLiveTurn(st.id);
        if (activeLt && (!st.liveTurn.turnId || activeLt.turnId === st.liveTurn.turnId)) {
          cancelLiveTurnHandoff(st.id);
          liveTurnStore.update((prev) => clearLiveTurn(prev, st.id));
          cur.setToolMap((tm) => { if (!(st.id in tm)) return tm; const copy = { ...tm }; delete copy[st.id]; return copy; });
        }
        return;
      }
      flushPendingTurnChunks(st.id);
      // Track seenInServerQueue and retire cross-device deleted queued items without resurrecting ghost bubbles.
      chatOutboxStore.reconcileBotServerQueue(st.id, st.queuedItems, { queuedCount: st.queued });
      const reconciledSt = reconcileBotComposerPrediction(st);
      cur.setBots((prev) => { const idx = prev.findIndex((b) => b.id === reconciledSt.id); if (idx >= 0) { if (isBotStatusUnchanged(prev[idx], reconciledSt)) return prev; const copy = [...prev]; copy[idx] = reconciledSt; return copy; } return [...prev, reconciledSt]; });
      if (cur.serverSupportsReadSyncRef?.current && typeof st.unreadCount === 'number') {
        const nextRead = readStateFromBotStatus(st);
        cur.setReadStateMap?.((prev) => (areBotReadStatesEqual(prev[st.id], nextRead) ? prev : { ...prev, [st.id]: nextRead }));
      }
      if (cur.panelDetailRef.current?.id === st.id) {
        cur.setPanelDetail?.((prev) => (prev && prev.id === st.id ? { ...prev, ...st } : prev));
      }
      if (!st.busy || st.compacting) {
        cur.setToolMap((prev) => { if (!(st.id in prev)) return prev; const copy = { ...prev }; delete copy[st.id]; return copy; });
        const activeLt = liveTurnStore.getLiveTurn(st.id);
        if (!st.compacting && activeLt && liveTurnHasOutput(activeLt)) {
          // Cross-node atomic end-of-turn handoff: if durable assistant/agent_reply for this turn
          // has not yet arrived, hold liveTurn briefly so the bubble never flashes blank.
          const msgsList = cur.msgsMapRef?.current[st.id];
          const hasDurableReply = hasDurableReplyForLiveTurn(msgsList, activeLt);
          if (!hasDurableReply) {
            if (!liveTurnHandoffCancelsRef.current.has(st.id)) {
              const heldTurnId = activeLt.turnId;
              const botId = st.id;
              let cancelHandoff: (() => void) | null = null;
              cancelHandoff = scheduleLiveTurnHandoff({
                isStillHolding: () => liveTurnStore.getLiveTurn(botId)?.turnId === heldTurnId,
                hasDurableReply: () =>
                  hasDurableReplyForLiveTurn(optsRef.current.msgsMapRef?.current[botId], liveTurnStore.getLiveTurn(botId)),
                refreshMessages: optsRef.current.loadMessages
                  ? () => optsRef.current.loadMessages!(botId, false, { force: true })
                  : undefined,
                onClear: () => {
                  const latest = liveTurnStore.getLiveTurn(botId);
                  if (latest && latest.turnId === heldTurnId) {
                    const durableAssistant = findDurableAssistantForLiveTurn(optsRef.current.msgsMapRef?.current[botId], latest);
                    bubbleExpandStore.carryoverLiveTurn(botId, latest, durableAssistant?.id);
                    liveTurnStore.update((prev) => clearLiveTurn(prev, botId));
                  }
                },
                onDone: () => {
                  if (cancelHandoff && liveTurnHandoffCancelsRef.current.get(botId) === cancelHandoff) {
                    liveTurnHandoffCancelsRef.current.delete(botId);
                  }
                },
                setTimer: (fn, ms) => window.setTimeout(fn, ms),
                clearTimer: (id) => window.clearTimeout(id as number),
              });
              liveTurnHandoffCancelsRef.current.set(botId, cancelHandoff);
            }
          } else {
            const durableAssistant = findDurableAssistantForLiveTurn(msgsList, activeLt);
            bubbleExpandStore.carryoverLiveTurn(st.id, activeLt, durableAssistant?.id);
            cancelLiveTurnHandoff(st.id);
            liveTurnStore.update((prev) => clearLiveTurn(prev, st.id));
          }
        } else {
          if (activeLt) {
            bubbleExpandStore.clearLiveTurn(st.id, activeLt.turnId);
          }
          cancelLiveTurnHandoff(st.id);
          liveTurnStore.update((prev) => clearLiveTurn(prev, st.id));
        }
      } else if (st.liveTurn) {
        const wasInHandoff = liveTurnHandoffCancelsRef.current.has(st.id);
        cancelLiveTurnHandoff(st.id);
        const nextLive = st.liveTurn as LiveTurnFromStatus;
        const prevTurnId = liveTurnStore.getLiveTurn(st.id)?.turnId || '';
        liveTurnStore.update((prev) => {
          const base = wasInHandoff && !nextLive.turnId ? clearLiveTurn(prev, st.id) : prev;
          return mergeLiveTurnFromStatus(base, st.id, nextLive);
        });
        if (prevTurnId && nextLive.turnId && prevTurnId !== nextLive.turnId && !nextLive.lastTool) { cur.setToolMap((tm) => { if (!(st.id in tm)) return tm; const copy = { ...tm }; delete copy[st.id]; return copy; }); }
        if (nextLive.lastTool) { cur.setToolMap((prev) => prev[st.id] === nextLive.lastTool ? prev : { ...prev, [st.id]: nextLive.lastTool! }); }
      } else {
        cancelLiveTurnHandoff(st.id);
        pendingTurnChunksRef.current.delete(st.id);
        const activeLt = liveTurnStore.getLiveTurn(st.id);
        if (activeLt) {
          const durableAssistant = findDurableAssistantForLiveTurn(cur.msgsMapRef?.current[st.id], activeLt);
          bubbleExpandStore.carryoverLiveTurn(st.id, activeLt, durableAssistant?.id);
          liveTurnStore.update((prev) => clearLiveTurn(prev, st.id));
          cur.setToolMap((tm) => { if (!(st.id in tm)) return tm; const copy = { ...tm }; delete copy[st.id]; return copy; });
        }
      }
    });
    on('live_usage', ({ payload: p }: { payload?: { botId?: string; sessionId?: string; contextTokens?: number; contextWindowTokens?: number; }; }) => {
      if (!p?.botId) return;
      const hasCtx = typeof p.contextTokens === 'number' && p.contextTokens > 0;
      const hasWin = typeof p.contextWindowTokens === 'number' && p.contextWindowTokens > 0;
      if (!hasCtx && !hasWin) return;
      optsRef.current.setBots((prev) => {
        const idx = prev.findIndex((b) => b.id === p.botId);
        if (idx < 0) return prev;
        const curBot = prev[idx];
        const sess = curBot.session;
        const payloadSid = typeof p.sessionId === 'string' ? p.sessionId.trim() : '';
        const curId = (sess?.id || '').trim();
        const curSessionId = (sess?.sessionId || '').trim();
        const hasCurSid = Boolean(curId || curSessionId);
        if (payloadSid && hasCurSid && curId !== payloadSid && curSessionId !== payloadSid) return prev;
        const baseSess = sess || { id: payloadSid || undefined, sessionId: payloadSid || undefined };
        const nextCtx = hasCtx ? p.contextTokens! : baseSess.lastContextTokens;
        const nextLastWin = hasWin ? p.contextWindowTokens! : baseSess.lastContextWindowTokens;
        const nextWin = hasWin ? p.contextWindowTokens! : baseSess.contextWindowTokens;
        if (sess && sess.lastContextTokens === nextCtx && sess.lastContextWindowTokens === nextLastWin && sess.contextWindowTokens === nextWin) return prev;
        const copy = [...prev];
        copy[idx] = { ...curBot, session: { ...baseSess, lastContextTokens: nextCtx, lastContextWindowTokens: nextLastWin, contextWindowTokens: nextWin } };
        return copy;
      });
    });
    on('tool_use', ({ payload: p }: { payload?: ToolUsePayload; }) => {
      if (!p?.botId) return;
      if (hasTerminalReplyForBotTurn(p.botId, p)) return;
      const wasInHandoff = liveTurnHandoffCancelsRef.current.has(p.botId);
      cancelLiveTurnHandoff(p.botId);
      const curLt = liveTurnStore.getLiveTurn(p.botId);
      const incomingTurnId = (p.turnId || '').trim();
      const switchedTurn = Boolean(curLt && ((wasInHandoff && !incomingTurnId) || (incomingTurnId && curLt.turnId && curLt.turnId !== incomingTurnId) || (p.afterMessageId && curLt.afterMessageId && p.afterMessageId !== curLt.afterMessageId)));
      if (switchedTurn) {
        pendingTurnChunksRef.current.delete(p.botId);
      } else {
        flushPendingTurnChunks(p.botId);
      }
      const nextTool = p.tool || '';
      optsRef.current.setToolMap((prev) => (prev[p.botId!] === nextTool ? prev : { ...prev, [p.botId!]: nextTool }));
      liveTurnStore.update((prev) => {
        const base = wasInHandoff && !incomingTurnId ? clearLiveTurn(prev, p.botId!) : prev;
        return applyToolUseEvent(base, p.botId!, p);
      });
    });
    on('turn_chunk', ({ payload: p }: { payload?: TurnChunkPayload; }) => { if (!p?.botId || !p.turnId) return; if (!p.chunk && !p.interimText && !(p.segmentSeq && p.segmentSeq > 0)) return; if (hasTerminalReplyForBotTurn(p.botId, p)) return; cancelLiveTurnHandoff(p.botId); const bid = p.botId; const queue = pendingTurnChunksRef.current; const existing = queue.get(bid); if (existing && existing.length > 0) { const last = existing[existing.length - 1]; const segAdvanced = typeof p.segmentSeq === 'number' && p.segmentSeq > (typeof last.segmentSeq === 'number' ? last.segmentSeq : 0); const orderAdvanced = typeof p.interimOrder === 'number' && p.interimOrder > (typeof last.interimOrder === 'number' ? last.interimOrder : 0); if (last.turnId !== p.turnId || segAdvanced || orderAdvanced) { queue.delete(bid); if (queue.size === 0) { cancelTurnChunkFlush(); } lastTurnChunkFlushAtRef.current = performance.now(); liveTurnStore.update((prev) => applyTurnChunkBatch(last.turnId !== p.turnId ? prev : applyTurnChunkBatch(prev, bid, existing), bid, [p])); return; } existing.push(p); } else { queue.set(bid, [p]); } scheduleTurnChunkFlush(); });
    on('turn_plan', ({ payload: p }: { payload?: TurnPlanPayload; }) => { if (!p?.botId || !p.turnId || !p.plan) return; if (hasTerminalReplyForBotTurn(p.botId, p)) return; flushPendingTurnChunks(p.botId); liveTurnStore.update((prev) => applyTurnPlanEvent(prev, p.botId!, p)); });
    on('turn_retry', ({ payload: p }: { payload?: TurnRetryPayload; }) => { if (!p?.botId || !p.turnId) return; if (hasTerminalReplyForBotTurn(p.botId, p)) return; flushPendingTurnChunks(p.botId); liveTurnStore.update((prev) => applyTurnRetryEvent(prev, p.botId!, p)); });
    on('turn_steered', ({ payload: p }: { payload?: TurnSteeredPayload; }) => {
      if (!p?.botId || p.taskId) return;
      const nextAfterId = (p.afterMessageId || p.messageId || '').trim() || undefined;
      if (hasTerminalReplyForBotTurn(p.botId, { turnId: p.turnId, sessionId: p.sessionId, turn: p.turn, afterMessageId: nextAfterId })) return;
      const wasInHandoff = liveTurnHandoffCancelsRef.current.has(p.botId);
      cancelLiveTurnHandoff(p.botId);
      const curLt = liveTurnStore.getLiveTurn(p.botId);
      const prevTurnId = curLt?.turnId || '';
      const switchedTurn = Boolean(curLt && ((wasInHandoff && !(p.turnId || '').trim()) || (p.turnId && prevTurnId && p.turnId !== prevTurnId) || (nextAfterId && curLt.afterMessageId && nextAfterId !== curLt.afterMessageId)));
      if (switchedTurn) {
        pendingTurnChunksRef.current.delete(p.botId);
      } else {
        flushPendingTurnChunks(p.botId);
      }
      liveTurnStore.update((prev) => {
        const base = wasInHandoff && !(p.turnId || '').trim() ? clearLiveTurn(prev, p.botId!) : prev;
        return applyTurnSteeredEvent(base, p.botId!, p);
      });
      if (switchedTurn) {
        optsRef.current.setToolMap((tm) => {
          if (!(p.botId! in tm)) return tm;
          const copy = { ...tm };
          delete copy[p.botId!];
          return copy;
        });
      }
    }); on('bot_created', ({ payload: st }: { payload?: BotStatus; }) => { if (!st) return; optsRef.current.setBots((prev) => (prev.some((b) => b.id === st.id) ? prev : [...prev, st])); }); on('bot_deleted', ({ botId, payload }: { botId?: string; payload?: { id?: string; } }) => { const id = botId || payload?.id; if (id) optsRef.current.removeBotLocally(id); }); on('nodes_changed', ({ payload }: { payload?: { nodes?: NodeInfo[]; } }) => { const next = payload?.nodes || []; optsRef.current.setNodesFromEvents((prev) => (prev !== null && prev.length === 0 && next.length === 0 ? prev : next)); }); on('desktop', ({ payload }: { payload?: ScreenState; }) => { const cur = optsRef.current; if (payload && cur.deskOpenRef.current && payload.target === cur.deskTargetRef.current) { cur.setLiveScreen(payload); cur.setScreenSeq((n) => n + 1); } });
    on('desktop_target', ({ payload }: { payload?: ActiveDesktopTarget; }) => { if (payload) { optsRef.current.applyActiveDesktopTarget(payload, true); } }); on('stage_open', ({ botId, payload }: { botId?: string; payload?: StageOpenEvent; }) => { if (!payload?.kind) return; const cur = optsRef.current; const targetBotId = payload.botId || botId || cur.activeBotIdRef.current || ''; if (!targetBotId) return; cur.onStageOpenEvent(targetBotId, payload); }); on('takeover', ({ payload }: { payload?: { items?: TakeoverRequest[]; } }) => { const next = payload?.items || []; optsRef.current.setTakeovers((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); if (next.length > 0) { optsRef.current.setBots((prev) => clearComposerPredictionForBots(prev, next.map((item) => item.botId || ''))); } }); on('questions', ({ payload }: { payload?: { items?: PendingQuestion[]; } }) => { const next = payload?.items || []; optsRef.current.setQuestions((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); if (next.length > 0) { optsRef.current.setBots((prev) => clearComposerPredictionForBots(prev, next.map((item) => item.botId || ''))); } }); on('approvals', ({ payload }: { payload?: { items?: PendingApproval[]; } }) => { const next = payload?.items || []; optsRef.current.setApprovals((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); if (next.length > 0) { optsRef.current.setBots((prev) => clearComposerPredictionForBots(prev, next.map((item) => item.botId || ''))); } }); on('secret_requests', ({ payload }: { payload?: { items?: PendingSecretRequest[]; } }) => { const next = payload?.items || []; optsRef.current.setSecrets((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); if (next.length > 0) { optsRef.current.setBots((prev) => clearComposerPredictionForBots(prev, next.map((item) => item.botId || ''))); } });
    on('routine_updated', () => { const cur = optsRef.current; cur.setRoutineRefreshSeq((n) => n + 1); void cur.loadBots().catch(() => {}); }); on('routine_run', ({ payload }: { payload?: RoutineRun; }) => { const cur = optsRef.current; cur.setRoutineRefreshSeq((n) => n + 1); void cur.loadBots().catch(() => {}); if (payload?.status === 'error') { cur.onRoutineRunError?.(payload); } }); on('settings_changed', () => { const cur = optsRef.current; void cur.loadSettings().catch(() => {}); void cur.loadBots().catch(() => {}); }); on('composer_prediction', ({ botId, payload }: { botId?: string; payload?: ComposerPrediction; }) => { const bid = (payload?.botId || botId || '').trim(); if (bid && !(payload?.text || '').trim()) { optsRef.current.onComposerPredictionCleared?.(bid, payload); } optsRef.current.setBots((prev) => applyComposerPredictionEvent(prev, payload, botId)); }); on('cluster_status', () => { optsRef.current.setClusterRefreshSeq?.((n) => n + 1); }); on('primary_host_offline_alerts', ({ payload }: { payload?: { alerts?: import('../types').PrimaryHostOfflineAlert[] } }) => { optsRef.current.setOfflinePrimaryHosts?.(Array.isArray(payload?.alerts) ? payload.alerts : []); }); on('system_alerts', ({ payload }: { payload?: { alerts?: import('../types').SystemAlert[] } }) => { optsRef.current.setSystemAlerts?.(Array.isArray(payload?.alerts) ? payload.alerts : []); }); on('mesh_join_request', ({ payload }: { payload?: import('../types').LANJoinRequestView; }) => { if (!payload?.id) return; optsRef.current.setLanJoinRequests?.((prev) => { const filtered = prev.filter((item) => item.id !== payload.id); return [...filtered, payload]; }); }); on('mesh_join_request_resolved', ({ payload }: { payload?: { id?: string; } }) => { if (!payload?.id) return; optsRef.current.setLanJoinRequests?.((prev) => { const idx = prev.findIndex((item) => item.id === payload.id); if (idx < 0) return prev; return prev.filter((item) => item.id !== payload.id); }); });
    on('mesh_invite_used', ({ payload }: { payload?: import('../types').MeshInviteUsedEvent; }) => { if (!payload?.inviteId) return; if (typeof window !== 'undefined') { window.dispatchEvent(new CustomEvent('pebble:mesh_invite_used', { detail: payload })); } }); on('cluster_handback', () => { optsRef.current.setClusterRefreshSeq?.((n) => n + 1); }); on('sync_conflict_resolved', () => { optsRef.current.setClusterRefreshSeq?.((n) => n + 1); }); on('projects_changed', () => { optsRef.current.setProjectRefreshSeq?.((n) => n + 1); }); on('project_updated', () => { optsRef.current.setProjectRefreshSeq?.((n) => n + 1); }); on('project_synced', () => { optsRef.current.setProjectRefreshSeq?.((n) => n + 1); }); on('vault_updated', () => { optsRef.current.setVaultRefreshSeq?.((n) => n + 1); });
    on('sync_merged', ({ payload }: { payload?: { messagesSynced?: number; botIds?: string[]; } }) => { const cur = optsRef.current; cur.setClusterRefreshSeq?.((n) => n + 1); scheduleSyncMergedSettingsRefresh(); if (payload && typeof payload.messagesSynced === 'number' && payload.messagesSynced > 0) { const targeted = Array.isArray(payload.botIds) ? payload.botIds.filter((id): id is string => typeof id === 'string' && id.length > 0) : []; if (cur.sseGenRef) cur.sseGenRef.current += 1; cur.invalidateSyncedBots?.(true); const activeId = cur.activeBotIdRef.current; if (activeId && cur.loadMessages && (targeted.length === 0 || targeted.includes(activeId))) { void cur.loadMessages(activeId, true, { force: true }); } void cur.loadBots().then((boot) => seedCursorFromBootstrap(boot)).catch(() => {}); } }); on('update_status', ({ payload }: { payload?: UpdateStatus; }) => { if (payload) optsRef.current.setUpdateStatus(payload); }); on('cache_probe_updated', ({ payload }: { payload?: CacheProbeJob; }) => { if (payload?.profileKey) { optsRef.current.setCacheProbeEvent((prev) => ({ seq: (prev?.seq || 0) + 1, job: payload })); } });
    on('local_embed_status', ({ payload }: { payload?: LocalEmbedStatus; }) => { if (payload && typeof payload.supported === 'boolean') { optsRef.current.setLocalEmbedEvent((prev) => ({ seq: (prev?.seq || 0) + 1, status: payload })); } }); on('task_created', ({ payload: task }: { payload?: BotTask; }) => { if (!task?.id || !task.botId) return; chatOutboxStore.reconcileTaskServerQueue(task.id, task.queuedItems, { queuedCount: task.queued }); const cur = optsRef.current; cur.setTasksMap((prev) => ({ ...prev, [task.botId]: upsertTaskList(prev[task.botId] || [], task) })); if (!isTaskTerminal(task.status) && !(task.replyToBotId || '').trim() && !(task.kind === 'routine' && task.delivery === 'silent')) { cur.setBots((prev) => clearComposerPredictionForBots(prev, [task.botId])); } const bumpSeq = (prev: Record<string, number>) => ({ ...prev, [task.id]: (prev[task.id] || 0) + 1 }); taskStreamStore.setEventSeq(bumpSeq); cur.setTaskEventSeqMap?.(bumpSeq); });
    on('task_updated', ({ payload: task }: { payload?: BotTask; }) => { if (!task?.id || !task.botId) return; chatOutboxStore.reconcileTaskServerQueue(task.id, task.queuedItems, { queuedCount: task.queued }); const cur = optsRef.current; cur.setTasksMap((prev) => ({ ...prev, [task.botId]: upsertTaskList(prev[task.botId] || [], task) })); if (task.status !== 'running') { pendingTaskChunksRef.current.delete(task.id); const delChunk = (prev: Record<string, string>) => { if (!prev[task.id]) return prev; const copy = { ...prev }; delete copy[task.id]; return copy; }; taskStreamStore.setChunks(delChunk); cur.setTaskChunksMap?.(delChunk); } if (task.status === 'queued' || isTaskTerminal(task.status)) { const delEv = (prev: Record<string, BotTaskEvent[]>) => { if (!prev[task.id]) return prev; const copy = { ...prev }; delete copy[task.id]; return copy; }; taskStreamStore.setLiveEvents(delEv); cur.setTaskLiveEventsMap?.(delEv); } if (isTaskTerminal(task.status) || task.status !== 'running') { const delTool = (prev: Record<string, string>) => { if (!prev[task.id]) return prev; const copy = { ...prev }; delete copy[task.id]; return copy; }; taskStreamStore.setTools(delTool); cur.setTaskToolMap?.(delTool); } const bumpSeq = (prev: Record<string, number>) => ({ ...prev, [task.id]: (prev[task.id] || 0) + 1 }); taskStreamStore.setEventSeq(bumpSeq); cur.setTaskEventSeqMap?.(bumpSeq); });
    on('task_completed', ({ payload: task }: { payload?: BotTask; }) => { if (!task?.id || !task.botId) return; chatOutboxStore.reconcileTaskServerQueue(task.id, task.queuedItems, { queuedCount: task.queued }); pendingTaskChunksRef.current.delete(task.id); const cur = optsRef.current; cur.setTasksMap((prev) => ({ ...prev, [task.botId]: upsertTaskList(prev[task.botId] || [], task) })); const delStr = (prev: Record<string, string>) => { if (!prev[task.id]) return prev; const copy = { ...prev }; delete copy[task.id]; return copy; }; const delEv = (prev: Record<string, BotTaskEvent[]>) => { if (!prev[task.id]) return prev; const copy = { ...prev }; delete copy[task.id]; return copy; }; const bumpSeq = (prev: Record<string, number>) => ({ ...prev, [task.id]: (prev[task.id] || 0) + 1 }); taskStreamStore.setTools(delStr); cur.setTaskToolMap?.(delStr); taskStreamStore.setChunks(delStr); cur.setTaskChunksMap?.(delStr); taskStreamStore.setLiveEvents(delEv); cur.setTaskLiveEventsMap?.(delEv); taskStreamStore.setEventSeq(bumpSeq); cur.setTaskEventSeqMap?.(bumpSeq); if (task.kind === 'routine' && cur.panelOpenRef.current && cur.panelDetailRef.current?.id === task.botId) { cur.setRoutineRefreshSeq((n) => n + 1); } });
    on('task_chunk', ({ payload: p }: { payload?: { taskId?: string; chunk?: string; } }) => { if (!p?.taskId || !p.chunk) return; const existing = pendingTaskChunksRef.current.get(p.taskId); if (existing) existing.push(p.chunk); else pendingTaskChunksRef.current.set(p.taskId, [p.chunk]); scheduleTaskChunkFlush(); });
    on(
      'task_tool_use',
      ({ payload: p }: { payload?: { taskId?: string; botId?: string; tool?: string; seq?: number; createdAt?: number | string; }; }) => {
        if (!p?.taskId) return; const cur = optsRef.current; const toolName = p.tool || ''; const setTool = (prev: Record<string, string>) => (prev[p.taskId!] === toolName ? prev : { ...prev, [p.taskId!]: toolName }); taskStreamStore.setTools(setTool); cur.setTaskToolMap?.(setTool);
        if (typeof p.seq === 'number' && Number.isFinite(p.seq) && p.seq > 0) { const createdAt = typeof p.createdAt === 'number' && Number.isFinite(p.createdAt) && p.createdAt > 0 ? new Date(p.createdAt).toISOString() : typeof p.createdAt === 'string' && p.createdAt ? p.createdAt : new Date().toISOString(); const liveEv: BotTaskEvent = { seq: p.seq, taskId: p.taskId, botId: p.botId || '', eventType: 'tool_use', payload: { tool: toolName || 'tool' }, createdAt }; const addEv = (prev: Record<string, BotTaskEvent[]>) => appendBoundedTaskLiveEvent(prev, p.taskId!, liveEv); taskStreamStore.setLiveEvents(addEv); cur.setTaskLiveEventsMap?.(addEv); } else { const bumpSeq = (prev: Record<string, number>) => ({ ...prev, [p.taskId!]: (prev[p.taskId!] || 0) + 1 }); taskStreamStore.setEventSeq(bumpSeq); cur.setTaskEventSeqMap?.(bumpSeq); }
      }
    );
    on('ripple_created', ({ payload: rp }: { payload?: Ripple; }) => { if (!rp?.id || !rp.botId) return; const cur = optsRef.current; cur.setRipplesMap((prev) => ({ ...prev, [rp.botId]: upsertRippleList(prev[rp.botId] || [], rp) })); if (rp.status === 'active') { cur.setBots((prev) => clearComposerPredictionForBots(prev, [rp.botId])); } cur.setRippleEventSeqMap((prev) => ({ ...prev, [rp.id]: (prev[rp.id] || 0) + 1 })); }); on('ripple_updated', ({ payload: rp }: { payload?: Ripple; }) => { if (!rp?.id || !rp.botId) return; const cur = optsRef.current; cur.setRipplesMap((prev) => ({ ...prev, [rp.botId]: upsertRippleList(prev[rp.botId] || [], rp) })); cur.setRippleEventSeqMap((prev) => ({ ...prev, [rp.id]: (prev[rp.id] || 0) + 1 })); }); on('ripple_post', ({ payload: post }: { payload?: RipplePost; }) => { if (!post?.rippleId) return; optsRef.current.setRippleEventSeqMap((prev) => ({ ...prev, [post.rippleId]: (prev[post.rippleId] || 0) + 1 })); });
    on('terminal_updated', ({ payload }: { payload?: import('../types').TerminalSession; }) => {
      if (payload?.id) optsRef.current.onTerminalUpdated?.(payload);
    });
    on('terminal_closed', ({ payload }: { payload?: import('../types').TerminalSession; }) => {
      if (payload?.id) optsRef.current.onTerminalClosed?.(payload);
    });
    on('wakeup_updated', ({ payload: p }: { payload?: { targetKind?: string; targetId?: string; wakeups?: DeferredWakeup[]; }; }) => {
      if (!p?.targetKind || !p.targetId) return;
      const list = Array.isArray(p.wakeups) ? p.wakeups : [];
      const cur = optsRef.current;
      cur.setWakeupsMap?.((prev) => ({ ...prev, [`${p.targetKind}:${p.targetId}`]: list }));
      if (p.targetKind === 'bot') {
        cur.setBots((prev) => {
          const idx = prev.findIndex((b) => b.id === p.targetId);
          if (idx < 0) return prev;
          const copy = [...prev];
          copy[idx] = { ...prev[idx], pendingWakeups: list };
          return copy;
        });
      } else if (p.targetKind === 'task') {
        cur.setTasksMap((prev) => {
          let next: Record<string, BotTask[]> | null = null;
          for (const [bid, tasks] of Object.entries(prev)) {
            if (tasks.some((tk) => tk.id === p.targetId)) {
              if (!next) next = { ...prev };
              next[bid] = tasks.map((tk) => (tk.id === p.targetId ? { ...tk, pendingWakeups: list } : tk));
            }
          }
          return next ?? prev;
        });
      }
    });
  },
  [cancelLiveTurnHandoff, clearReconnectTimer, flushPendingTaskChunks, flushPendingTurnChunks, scheduleSyncMergedSettingsRefresh, scheduleTaskChunkFlush, scheduleTurnChunkFlush, seedCursorFromBootstrap, triggerResync]
  );
  useEffect(() => { if (typeof document === 'undefined') return; const onVisibilityChange = () => { if (document.hidden) return; if (!pendingHiddenReconnectRef.current) return; if (optsRef.current.loginOpenRef.current) { pendingHiddenReconnectRef.current = false; return; } const es = optsRef.current.esRef.current; if (!es || es.readyState === EventSource.CLOSED) { pendingHiddenReconnectRef.current = false; connectEvents({ resyncOnFirstReady: true, resetBackoff: false }); } }; document.addEventListener('visibilitychange', onVisibilityChange); return () => { document.removeEventListener('visibilitychange', onVisibilityChange); }; }, [connectEvents]); const maybeAutoOpenUnbox = useCallback((s: SettingsData | null) => { const cur = optsRef.current; if (cur.unboxAutoPromptedRef.current || cur.loginOpenRef.current) return; if (s?.onboarding?.needsSetup) { cur.unboxAutoPromptedRef.current = true; cur.setUnboxStep(1); cur.setUnboxOpen(true); } }, []);
  const runBoot = useCallback(() => {
    const cur = optsRef.current;
    cur.setBootError('');
    cur.setBootReady(false);
    cur.loadBots()
      .then((boot) => {
        seedCursorFromBootstrap(boot);
        connectEvents();
        const latest = optsRef.current;
        if (!boot?.nodes) void latest.refreshNodes();
        if (!boot?.takeovers) void latest.refreshTakeovers();
        if (!boot?.desktopTargets) void latest.refreshActiveDesktopTarget();
        if (!boot?.approvals) void latest.refreshApprovals();
        if (!boot?.questions) void latest.refreshQuestions();
        if (!boot?.secrets) void latest.refreshSecrets();
        void latest.refreshUpdateStatus();
        latest.setBootError('');
        latest.setBootReady(true);
        if (boot?.settings) {
          maybeAutoOpenUnbox(boot.settings);
        } else {
          void latest.loadSettings().then((s) => maybeAutoOpenUnbox(s)).catch(() => {});
        }
      })
      .catch((err) => {
        if (!optsRef.current.loginOpenRef.current) {
          const rawDetail = err instanceof APIError ? (err.detail || err.message) : (err instanceof Error ? err.message : String(err));
          const errCode = err instanceof APIError ? (err.code || '') : '';
          diagLogger.log('warn', 'boot', 'bootstrap connect failed', { code: errCode, detail: rawDetail });
          const friendlyKey = classifyConnectionErrorKey(err);
          const msg = friendlyKey || (err instanceof Error && err.message && err.message !== 'unauthorized' ? err.message : '');
          optsRef.current.setBootError(msg || 'failed');
        }
        optsRef.current.setBootReady(true);
      });
  }, [connectEvents, maybeAutoOpenUnbox, seedCursorFromBootstrap]);
  useEffect(() => { runBoot(); return () => { clearReconnectTimer(); clearAllLiveTurnHandoffs(); if (syncMergedSettingsTimerRef.current !== null) { window.clearTimeout(syncMergedSettingsTimerRef.current); syncMergedSettingsTimerRef.current = null; } cancelTurnChunkFlush(); cancelTaskChunkFlush(); pendingTurnChunksRef.current.clear(); pendingTaskChunksRef.current.clear(); pendingHiddenReconnectRef.current = false; if (optsRef.current.sseOnlineRef) optsRef.current.sseOnlineRef.current = false; optsRef.current.esRef.current?.close(); }; }, [cancelTaskChunkFlush, cancelTurnChunkFlush, clearAllLiveTurnHandoffs, clearReconnectTimer, runBoot]); return { connectEvents, maybeAutoOpenUnbox, retryBoot: runBoot };
}
