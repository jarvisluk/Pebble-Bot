import { useCallback, useEffect, useRef, useState } from 'react'; import type React from 'react'; import type { ActiveDesktopTarget, BotDetail, BotStatus, BotTask, BotTaskEvent, ChatMessage, DesktopTarget, NodeInfo, PendingApproval, PendingQuestion, PendingSecretRequest, Ripple, ServerInfo, SettingsData, TakeoverRequest } from '../types'; import { api, fetchBootstrap, fetchBotMessages, fetchBotMessagesPage, fetchBotRipples, fetchBotTasks, fetchNodes, isUnsupportedCapabilityError, type BootstrapResp } from '../lib/api'; import { areMessageListsEquivalent, chatHistoryCache, mergeCachedWithInMemory, resolveWebCacheScope, writeCachedBotsSnapshot } from '../lib/chatCache'; import { chatOutboxStore } from '../lib/chatOutbox'; import { appendNewerMessages, DEFAULT_AROUND_AFTER, DEFAULT_AROUND_BEFORE, DEFAULT_PAGE_LIMIT, firstDurableMessageId, INITIAL_PAGINATION_STATE, lastDurableMessageId, prependOlderMessages, resolvePaginationFromAround, resolvePaginationFromLatest, type BotPaginationState } from '../lib/chatPagination'; import { areBotReadStatesEqual, readStateFromBotStatus, type BotReadCursorState } from '../lib/chatReadSync'; import { bubbleExpandStore } from '../lib/bubbleExpandStore'; import { reconcileBotsComposerPredictions, resetComposerPredictionEpochs } from '../lib/composerPrediction'; import { convergeBotBusyForDurableMessages, findDurableAssistantForLiveTurn, findFallbackMatchedLocalIndices, hasDurableReplyForLiveTurn, isSyntheticLocalMessage, mergeFetchedMessages, normalizedLocalClientMsgId, reconcileBotStatusesAgainstMessages } from '../lib/hubSync'; import { clearLiveTurn, hydrateLiveTurnsFromBots } from '../lib/liveTurn'; import { liveTurnStore } from '../lib/liveTurnStore'; import { taskStreamStore } from '../lib/taskStreamStore'; import { isAgentReplyShadowedByAssistant, pickLastPreviewMessage } from '../lib/messagePreview'; import type { BotStageState } from '../lib/stageTabs';
export interface UseHubDataOpts {
  t: (k: string, vars?: Record<string, string | number>) => string; showToast: (msg: string) => void; botsRef?: React.MutableRefObject<BotStatus[]>; msgsMapRef?: React.MutableRefObject<Record<string, ChatMessage[]>>; lastMapRef?: React.MutableRefObject<Record<string, ChatMessage>>; tasksMapRef?: React.MutableRefObject<Record<string, BotTask[]>>; sseOnlineRef?: React.MutableRefObject<boolean>; sseGenRef?: React.MutableRefObject<number>; serverSupportsClientMsgIDEchoRef?: React.MutableRefObject<boolean>; serverSupportsPaginationRef?: React.MutableRefObject<boolean>; serverSupportsReadSyncRef?: React.MutableRefObject<boolean>; activeBotIdRef: React.MutableRefObject<string | null>; activeBotDesktopTargetRef: React.MutableRefObject<string>; activeDeskTargetRef: React.MutableRefObject<ActiveDesktopTarget>; deskOpenRef?: React.MutableRefObject<boolean>; deskTargetRef?: React.MutableRefObject<string>; panelOpenRef: React.MutableRefObject<boolean>; panelDetailRef: React.MutableRefObject<BotDetail | null>; seenIdsRef: React.MutableRefObject<Set<string>>; modelsRef: React.MutableRefObject<Record<string, string[]>>; modelNamesRef: React.MutableRefObject<Record<string, Record<string, string>>>; modelsInFlightRef: React.MutableRefObject<Record<string, Promise<string[]> | undefined>>; setBots: React.Dispatch<React.SetStateAction<BotStatus[]>>;
  setTasksMap: React.Dispatch<React.SetStateAction<Record<string, BotTask[]>>>; setTaskChunksMap?: React.Dispatch<React.SetStateAction<Record<string, string>>>; setTaskToolMap?: React.Dispatch<React.SetStateAction<Record<string, string>>>; setTaskEventSeqMap?: React.Dispatch<React.SetStateAction<Record<string, number>>>; setTaskLiveEventsMap?: React.Dispatch<React.SetStateAction<Record<string, BotTaskEvent[]>>>; setBotStages?: React.Dispatch<React.SetStateAction<Record<string, BotStageState>>>; setRipplesMap: React.Dispatch<React.SetStateAction<Record<string, Ripple[]>>>; setNodes: React.Dispatch<React.SetStateAction<NodeInfo[]>>; setActiveBotId: React.Dispatch<React.SetStateAction<string | null>>; setMsgsMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage[]>>>; setLastMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage>>>; setUnreadMap: React.Dispatch<React.SetStateAction<Record<string, number>>>; setReadStateMap?: React.Dispatch<React.SetStateAction<Record<string, BotReadCursorState>>>; setToolMap: React.Dispatch<React.SetStateAction<Record<string, string>>>;
  setSettings: React.Dispatch<React.SetStateAction<SettingsData | null>>; setModelsMap: React.Dispatch<React.SetStateAction<Record<string, string[]>>>; setModelNamesMap: React.Dispatch<React.SetStateAction<Record<string, Record<string, string>>>>; setTakeovers: React.Dispatch<React.SetStateAction<TakeoverRequest[]>>; setApprovals: React.Dispatch<React.SetStateAction<PendingApproval[]>>; setQuestions: React.Dispatch<React.SetStateAction<PendingQuestion[]>>; setSecrets: React.Dispatch<React.SetStateAction<PendingSecretRequest[]>>; setServerInfo: React.Dispatch<React.SetStateAction<ServerInfo | null>>; setActiveDeskTarget: React.Dispatch<React.SetStateAction<ActiveDesktopTarget>>; setDesktopTargets?: React.Dispatch<React.SetStateAction<DesktopTarget[]>>; setDeskTarget: React.Dispatch<React.SetStateAction<string>>; setPanelOpen: React.Dispatch<React.SetStateAction<boolean>>;
}
export interface BootstrapHydrationSnapshot {
  usedBootstrap: boolean;
  settings: SettingsData | null;
  nodes: boolean;
  takeovers: boolean;
  desktopTargets: boolean;
  questions: boolean;
  approvals: boolean;
  secrets: boolean;
  eventSeq?: number;
  eventCursor?: string;
}
export function useHubData(opts: UseHubDataOpts) {
  const { t, showToast, botsRef, msgsMapRef, lastMapRef, tasksMapRef, sseOnlineRef, sseGenRef, serverSupportsClientMsgIDEchoRef, serverSupportsPaginationRef, serverSupportsReadSyncRef, activeBotIdRef, activeBotDesktopTargetRef, activeDeskTargetRef, deskOpenRef, deskTargetRef, panelOpenRef, panelDetailRef, seenIdsRef, modelsRef, modelNamesRef, modelsInFlightRef, setBots, setTasksMap, setTaskChunksMap, setTaskToolMap, setTaskEventSeqMap, setTaskLiveEventsMap, setBotStages, setRipplesMap, setNodes, setActiveBotId, setMsgsMap, setLastMap, setUnreadMap, setReadStateMap, setToolMap, setSettings, setModelsMap, setModelNamesMap, setTakeovers, setApprovals, setQuestions, setSecrets, setServerInfo, setActiveDeskTarget, setDesktopTargets, setDeskTarget, setPanelOpen } = opts; const msgLoadSeqRef = useRef<Record<string, number>>({}); const [messageSyncSeqMap, setMessageSyncSeqMap] = useState<Record<string, number>>({}); const [loadingMessagesMap, setLoadingMessagesMap] = useState<Record<string, boolean>>({}); const [paginationMap, setPaginationMap] = useState<Record<string, BotPaginationState>>({}); const paginationMapRef = useRef<Record<string, BotPaginationState>>(paginationMap); paginationMapRef.current = paginationMap; const updatePagination = useCallback((botId: string, updater: (prev: BotPaginationState) => BotPaginationState) => { setPaginationMap((prev) => { const cur = prev[botId] || INITIAL_PAGINATION_STATE; const next = updater(cur); if (next === cur) return prev; const copy = { ...prev, [botId]: next }; paginationMapRef.current = copy; return copy; }); }, []); const previewLoadSeqRef = useRef<Record<string, number>>({}); const taskLoadSeqRef = useRef<Record<string, number>>({}); const rippleLoadSeqRef = useRef<Record<string, number>>({});
  const tasksInFlightRef = useRef<Map<string, Promise<void>>>(new Map()); const tasksFetchedAtRef = useRef<Map<string, number>>(new Map()); const ripplesInFlightRef = useRef<Map<string, Promise<void>>>(new Map()); const ripplesFetchedAtRef = useRef<Map<string, number>>(new Map()); const msgUpdateSeqRef = useRef(0); const msgUpdatedVerRef = useRef<Map<string, number>>(new Map()); const cacheScopeRef = useRef<string>(''); const hydratedBotsRef = useRef<Set<string>>(new Set()); const syncedBotsRef = useRef<Set<string>>(new Set()); const syncedTasksBotsRef = useRef<Set<string>>(new Set()); const syncedRipplesBotsRef = useRef<Set<string>>(new Set()); const etagMapRef = useRef<Map<string, string>>(new Map()); const persistTimersRef = useRef<Map<string, number>>(new Map()); const clearPersistTimer = useCallback((botId: string) => { const tId = persistTimersRef.current.get(botId); if (tId !== undefined) { window.clearTimeout(tId); persistTimersRef.current.delete(botId); } }, []);
  const clearAllPersistTimers = useCallback(() => { persistTimersRef.current.forEach((tId) => window.clearTimeout(tId)); persistTimersRef.current.clear(); }, []); useEffect(() => clearAllPersistTimers, [clearAllPersistTimers]); const invalidateSyncedBots = useCallback((clearEtags = false) => { syncedBotsRef.current.clear(); if (clearEtags) { etagMapRef.current.clear(); } syncedTasksBotsRef.current.clear(); syncedRipplesBotsRef.current.clear(); tasksFetchedAtRef.current.clear(); ripplesFetchedAtRef.current.clear(); }, []); const persistBotCacheImmediate = useCallback((botId: string, messages: ChatMessage[], etag: string) => { const scope = cacheScopeRef.current; if (!scope || !botId) return; clearPersistTimer(botId); void chatHistoryCache.writeBot(scope, botId, messages, etag); }, [clearPersistTimer]);
  const onBotMessagesMutated = useCallback((botId: string) => { if (!botId) return; etagMapRef.current.delete(botId); if (!hydratedBotsRef.current.has(botId)) return; const scope = cacheScopeRef.current; if (!scope) return; clearPersistTimer(botId); const timerId = window.setTimeout(() => { persistTimersRef.current.delete(botId); if (cacheScopeRef.current !== scope || !hydratedBotsRef.current.has(botId)) return; const latest = msgsMapRef?.current[botId]; if (!latest) return; void chatHistoryCache.writeBot(scope, botId, latest, etagMapRef.current.get(botId) || ''); }, 300); persistTimersRef.current.set(botId, timerId); }, [clearPersistTimer, msgsMapRef]);
  const ensureBotHydratedFromCache = useCallback(
    async (id: string) => {
      const scope = cacheScopeRef.current;
      if (!scope || !id || hydratedBotsRef.current.has(id)) return;
      const entry = await chatHistoryCache.readBot(scope, id);
      if (cacheScopeRef.current !== scope || hydratedBotsRef.current.has(id) || syncedBotsRef.current.has(id)) { return; }
      const strictEcho = Boolean(serverSupportsClientMsgIDEchoRef?.current);
      if (!entry) {
        const curSnap = msgsMapRef?.current[id] || [];
        if (curSnap.length > 0) {
          chatOutboxStore.reconcileBotDurableMessages(id, curSnap, { scope, serverSupportsClientMsgIDEcho: strictEcho });
        }
        return;
      }
      const inMem = msgsMapRef?.current[id] || [];
      const { messages: merged, dirty } = mergeCachedWithInMemory(entry.messages, inMem);
      chatOutboxStore.reconcileBotDurableMessages(id, merged, { scope, serverSupportsClientMsgIDEcho: strictEcho });
      merged.forEach((m) => { if (m.id) seenIdsRef.current.add(m.id); });
      hydratedBotsRef.current.add(id);
      const nextEtag = dirty ? '' : entry.etag || '';
      if (nextEtag) etagMapRef.current.set(id, nextEtag);
      else etagMapRef.current.delete(id);
      setMsgsMap((prev) => {
        const cur = prev[id] || [];
        const next = mergeCachedWithInMemory(entry.messages, cur).messages;
        if (areMessageListsEquivalent(cur, next)) return prev;
        return { ...prev, [id]: next };
      });
      const lastVisible = pickLastPreviewMessage(merged);
      if (lastVisible) { setLastMap((prev) => (prev[id] ? prev : { ...prev, [id]: lastVisible })); }
      if (dirty) { persistBotCacheImmediate(id, merged, ''); }
    },
    [msgsMapRef, persistBotCacheImmediate, seenIdsRef, serverSupportsClientMsgIDEchoRef, setLastMap, setMsgsMap]
  );
  const markMessageUpdated = useCallback((msgId: string) => { if (!msgId) return; const ver = ++msgUpdateSeqRef.current; const map = msgUpdatedVerRef.current; map.delete(msgId); map.set(msgId, ver); if (map.size > 2000) { const oldest = map.keys().next().value; if (oldest) map.delete(oldest); } }, []); const collectUpdatedSince = useCallback((items: ChatMessage[], sinceVer: number): Set<string> | undefined => { if (msgUpdateSeqRef.current <= sinceVer || items.length === 0) return undefined; let updated: Set<string> | undefined; const map = msgUpdatedVerRef.current; for (const m of items) { if (m.id && (map.get(m.id) ?? 0) > sinceVer) { if (!updated) updated = new Set<string>(); updated.add(m.id); } } return updated; }, []);
  const reconcileLoadedMessagesLiveState = useCallback(
    (botId: string, messages: ChatMessage[]) => {
      if (!botId || messages.length === 0) return;
      const curLive = liveTurnStore.getLiveTurn(botId);
      if (curLive && hasDurableReplyForLiveTurn(messages, curLive)) {
        const durableAssistant = findDurableAssistantForLiveTurn(messages, curLive);
        bubbleExpandStore.carryoverLiveTurn(botId, curLive, durableAssistant?.id);
        liveTurnStore.update((prev) => clearLiveTurn(prev, botId));
        setToolMap((prev) => {
          if (!(botId in prev)) return prev;
          const copy = { ...prev };
          delete copy[botId];
          return copy;
        });
      }
      setBots((prev) => convergeBotBusyForDurableMessages(prev, botId, messages, curLive));
    },
    [setBots, setToolMap]
  );
  const loadMessages = useCallback(
    async (id: string, initial = false, opts?: { force?: boolean; }) => {
      if (!id) return; await ensureBotHydratedFromCache(id); if (!opts?.force && paginationMapRef.current[id]?.detached) { return; } if (!opts?.force && sseOnlineRef?.current && syncedBotsRef.current.has(id) && hydratedBotsRef.current.has(id)) { return; } const seq = (msgLoadSeqRef.current[id] || 0) + 1; msgLoadSeqRef.current[id] = seq; const scopeAtStart = cacheScopeRef.current; const sseOnlineAtStart = Boolean(sseOnlineRef?.current); const sseGenAtStart = sseGenRef?.current ?? 0; const sentEtag = opts?.force && paginationMapRef.current[id]?.detached ? '' : (etagMapRef.current.get(id) || ''); const cachedForDelta = msgsMapRef?.current[id] || []; let sentAfterId = '';
if (sentEtag && hydratedBotsRef.current.has(id)) {
  for (let i = cachedForDelta.length - 1; i >= 0; i -= 1) {
    const candidate = cachedForDelta[i];
    if (candidate?.id && !isSyntheticLocalMessage(candidate)) {
      sentAfterId = candidate.id;
      break;
    }
  }
} const fetchStartUpdateSeq = msgUpdateSeqRef.current; const preFetchIds = new Set<string>(); for (let i = 0; i < cachedForDelta.length; i += 1) { const mid = cachedForDelta[i]?.id; if (mid) preFetchIds.add(mid); } setLoadingMessagesMap((prev) => (prev[id] ? prev : { ...prev, [id]: true }));
      try {
        const res = await fetchBotMessages(id, { limit: 200, etag: sentEtag, afterId: sentAfterId }); if (msgLoadSeqRef.current[id] !== seq || cacheScopeRef.current !== scopeAtStart) return; const strictEcho = Boolean(serverSupportsClientMsgIDEchoRef?.current); const supportsPag = Boolean(serverSupportsPaginationRef?.current); if (res.notModified) { hydratedBotsRef.current.add(id); if (sseOnlineAtStart && sseOnlineRef?.current && (sseGenRef?.current ?? 0) === sseGenAtStart) { syncedBotsRef.current.add(id); } const curSnap = msgsMapRef?.current[id] || []; chatOutboxStore.reconcileBotDurableMessages(id, curSnap, { scope: scopeAtStart, serverSupportsClientMsgIDEcho: strictEcho }); reconcileLoadedMessagesLiveState(id, curSnap); const lastVisible = pickLastPreviewMessage(curSnap); if (lastVisible) { setLastMap((prev) => (prev[id] ? prev : { ...prev, [id]: lastVisible })); } if (!paginationMapRef.current[id] && curSnap.length > 0) { updatePagination(id, () => resolvePaginationFromLatest(curSnap, { hasMoreBefore: supportsPag && curSnap.length >= 200, hasMoreAfter: false }, supportsPag)); } setMessageSyncSeqMap((prev) => (prev[id] ? prev : { ...prev, [id]: 1 })); return; } const rawList = res.messages || []; const combineDelta = (base: ChatMessage[], incoming: ChatMessage[]) => { if (incoming.length === 0) return base; const incomingClientIds = new Set<string>(); for (const m of incoming) { if (!isSyntheticLocalMessage(m) && m.clientMsgId) incomingClientIds.add(m.clientMsgId); } const fallbackMatchedBase = findFallbackMatchedLocalIndices(base, incoming, { serverSupportsClientMsgIDEcho: strictEcho }); const seen = new Set<string>(); const out: ChatMessage[] = []; for (let i = 0; i < base.length; i += 1) { const m = base[i]; if (isSyntheticLocalMessage(m)) { const cid = normalizedLocalClientMsgId(m); if ((cid && incomingClientIds.has(cid)) || fallbackMatchedBase.has(i)) continue; } if (m.id) seen.add(m.id); out.push(m); } for (const m of incoming) { if (m.id && seen.has(m.id)) continue; if (m.id) seen.add(m.id); out.push(m); } return !supportsPag && out.length > 200 ? out.slice(out.length - 200) : out; }; const list = res.delta ? combineDelta(msgsMapRef?.current[id] || [], rawList) : rawList; chatOutboxStore.reconcileBotDurableMessages(id, list, { scope: scopeAtStart, serverSupportsClientMsgIDEcho: strictEcho }); const pendingProtected = chatOutboxStore.getAcceptedPendingIds(id, scopeAtStart); const mergeOpts = { serverSupportsClientMsgIDEcho: strictEcho, protectedIds: pendingProtected.serverMsgIds, protectedClientMsgIds: pendingProtected.clientMsgIds }; let mergedResult: ChatMessage[] = list; let curListRef: ChatMessage[] | null = null; let hasConcurrentDurableChange = false;
        setMsgsMap((prev) => { const curList = prev[id] || []; curListRef = curList; const updatedIds = collectUpdatedSince(curList, fetchStartUpdateSeq); const merged = mergeFetchedMessages(list, curList, preFetchIds, updatedIds, mergeOpts); mergedResult = merged; if (updatedIds && updatedIds.size > 0) { hasConcurrentDurableChange = true; } else if (merged.length > list.length) { for (let i = list.length; i < merged.length; i++) { if (!isSyntheticLocalMessage(merged[i])) { hasConcurrentDurableChange = true; break; } } } if (areMessageListsEquivalent(curList, merged)) { return prev; } return { ...prev, [id]: merged }; }); const curSnap = msgsMapRef?.current[id] || []; const mergedForPreview = curListRef !== null && curSnap === curListRef && msgUpdateSeqRef.current === fetchStartUpdateSeq ? mergedResult : (() => { const snapUpdatedIds = collectUpdatedSince(curSnap, fetchStartUpdateSeq); const nextMerged = mergeFetchedMessages(list, curSnap, preFetchIds, snapUpdatedIds, mergeOpts); if (snapUpdatedIds && snapUpdatedIds.size > 0) { hasConcurrentDurableChange = true; } else if (nextMerged.length > list.length) { for (let i = list.length; i < nextMerged.length; i++) { if (!isSyntheticLocalMessage(nextMerged[i])) { hasConcurrentDurableChange = true; break; } } } return nextMerged; })(); const finalMerged = mergedForPreview.length >= mergedResult.length ? mergedForPreview : mergedResult; if (msgsMapRef) { msgsMapRef.current = { ...msgsMapRef.current, [id]: finalMerged }; } reconcileLoadedMessagesLiveState(id, finalMerged); const effectiveEtag = hasConcurrentDurableChange ? '' : res.etag || ''; if (effectiveEtag) etagMapRef.current.set(id, effectiveEtag); else etagMapRef.current.delete(id); hydratedBotsRef.current.add(id); if (sseOnlineAtStart && sseOnlineRef?.current && (sseGenRef?.current ?? 0) === sseGenAtStart) { syncedBotsRef.current.add(id); } if (res.delta) { updatePagination(id, (prev) => ({ ...prev, hasMoreAfter: false, detached: false, newestId: lastDurableMessageId(mergedForPreview) || prev.newestId, oldestId: prev.oldestId || firstDurableMessageId(mergedForPreview), loadingBefore: false, loadingAfter: false, loadingAround: false })); } else { updatePagination(id, () => resolvePaginationFromLatest(mergedForPreview, res, supportsPag)); } setMessageSyncSeqMap((prev) => ({ ...prev, [id]: (prev[id] || 0) + 1 })); persistBotCacheImmediate(id, finalMerged, effectiveEtag); const lastVisible = pickLastPreviewMessage(mergedForPreview);
        if (lastVisible) { setLastMap((prev) => { const cur = prev[id]; if (cur?.id && !preFetchIds.has(cur.id) && !list.some((m) => m.id === cur.id) && cur.id !== lastVisible.id) { return prev; } if (cur?.id && cur.id === lastVisible.id && (msgUpdatedVerRef.current.get(cur.id) ?? 0) > fetchStartUpdateSeq) { return prev; } if (cur && cur.id === lastVisible.id && cur.text === lastVisible.text && cur.createdAt === lastVisible.createdAt) { return prev; } return { ...prev, [id]: lastVisible }; }); } else { setLastMap((prev) => { const cur = prev[id]; if (!cur) return prev; if (cur.id && !preFetchIds.has(cur.id)) return prev; const copy = { ...prev }; delete copy[id]; return copy; }); } if (initial) { list.forEach((m) => { if (m.id) seenIdsRef.current.add(m.id); }); }
      } catch (e) {
        if (msgLoadSeqRef.current[id] !== seq) return; if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message);
      } finally {
        if (msgLoadSeqRef.current[id] === seq && cacheScopeRef.current === scopeAtStart) { setLoadingMessagesMap((prev) => { if (!prev[id]) return prev; const next = { ...prev }; delete next[id]; return next; }); }
      }
    },
    [collectUpdatedSince, ensureBotHydratedFromCache, msgsMapRef, persistBotCacheImmediate, reconcileLoadedMessagesLiveState, seenIdsRef, serverSupportsClientMsgIDEchoRef, serverSupportsPaginationRef, setLastMap, setMsgsMap, showToast, sseGenRef, sseOnlineRef, updatePagination]
  );
  const loadOlderMessages = useCallback(
    async (id: string, limit = DEFAULT_PAGE_LIMIT): Promise<number> => {
      if (!id || !serverSupportsPaginationRef?.current) return 0;
      const curPag = paginationMapRef.current[id] || INITIAL_PAGINATION_STATE;
      if (!curPag.hasMoreBefore || curPag.loadingBefore || curPag.loadingAround) return 0;
      const beforeId = curPag.oldestId || firstDurableMessageId(msgsMapRef?.current[id]);
      if (!beforeId) {
        updatePagination(id, (prev) => (prev.hasMoreBefore ? { ...prev, hasMoreBefore: false } : prev));
        return 0;
      }
      const seqAtStart = msgLoadSeqRef.current[id] || 0;
      const scopeAtStart = cacheScopeRef.current;
      updatePagination(id, (prev) => ({ ...prev, loadingBefore: true }));
      try {
        const page = await fetchBotMessagesPage(id, { beforeId, limit });
        if ((msgLoadSeqRef.current[id] || 0) !== seqAtStart || cacheScopeRef.current !== scopeAtStart) return 0;
        const incoming = page.messages || [];
        for (let i = 0; i < incoming.length; i += 1) {
          if (incoming[i]?.id) seenIdsRef.current.add(incoming[i].id);
        }
        const baseSnap = msgsMapRef?.current[id];
        const snapRes = prependOlderMessages(baseSnap || [], incoming);
        const addedCount = snapRes.addedCount;
        const nextOldest = page.oldestId || firstDurableMessageId(snapRes.messages);
        if (addedCount > 0 && msgsMapRef) {
          msgsMapRef.current = { ...msgsMapRef.current, [id]: snapRes.messages };
        }
        setMsgsMap((prev) => {
          const cur = prev[id];
          const res = cur === baseSnap ? snapRes : prependOlderMessages(cur || [], incoming);
          if (res.addedCount === 0) return prev;
          return { ...prev, [id]: res.messages };
        });
        updatePagination(id, (prev) => ({
          ...prev,
          hasMoreBefore: page.hasMoreBefore && incoming.length > 0 && addedCount > 0,
          oldestId: nextOldest || prev.oldestId,
          loadingBefore: false,
        }));
        return addedCount;
      } catch (e) {
        if ((msgLoadSeqRef.current[id] || 0) === seqAtStart && cacheScopeRef.current === scopeAtStart) {
          updatePagination(id, (prev) => ({ ...prev, loadingBefore: false }));
          if (e instanceof Error && e.message !== 'unauthorized' && !isUnsupportedCapabilityError(e)) {
            showToast(e.message);
          }
        }
        return 0;
      }
    },
    [msgsMapRef, seenIdsRef, serverSupportsPaginationRef, setMsgsMap, showToast, updatePagination]
  );
  const loadNewerMessages = useCallback(
    async (id: string, limit = DEFAULT_PAGE_LIMIT): Promise<number> => {
      if (!id || !serverSupportsPaginationRef?.current) return 0;
      const curPag = paginationMapRef.current[id] || INITIAL_PAGINATION_STATE;
      if (!curPag.hasMoreAfter || curPag.loadingAfter || curPag.loadingAround) return 0;
      const afterId = curPag.newestId || lastDurableMessageId(msgsMapRef?.current[id]);
      if (!afterId) {
        updatePagination(id, (prev) => ({ ...prev, hasMoreAfter: false, detached: false }));
        return 0;
      }
      const seqAtStart = msgLoadSeqRef.current[id] || 0;
      const scopeAtStart = cacheScopeRef.current;
      updatePagination(id, (prev) => ({ ...prev, loadingAfter: true }));
      try {
        const page = await fetchBotMessagesPage(id, { afterId, direction: 'after', limit });
        if ((msgLoadSeqRef.current[id] || 0) !== seqAtStart || cacheScopeRef.current !== scopeAtStart) return 0;
        const incoming = page.messages || [];
        for (let i = 0; i < incoming.length; i += 1) {
          if (incoming[i]?.id) seenIdsRef.current.add(incoming[i].id);
        }
        const baseSnap = msgsMapRef?.current[id];
        const snapRes = appendNewerMessages(baseSnap || [], incoming);
        const addedCount = snapRes.addedCount;
        const nextNewest = page.newestId || lastDurableMessageId(snapRes.messages);
        if (addedCount > 0 && msgsMapRef) {
          msgsMapRef.current = { ...msgsMapRef.current, [id]: snapRes.messages };
        }
        setMsgsMap((prev) => {
          const cur = prev[id];
          const res = cur === baseSnap ? snapRes : appendNewerMessages(cur || [], incoming);
          if (res.addedCount === 0) return prev;
          return { ...prev, [id]: res.messages };
        });
        const stillHasAfter = Boolean(page.hasMoreAfter && incoming.length > 0 && addedCount > 0);
        updatePagination(id, (prev) => ({
          ...prev,
          hasMoreAfter: stillHasAfter,
          detached: stillHasAfter,
          newestId: nextNewest || prev.newestId,
          loadingAfter: false,
        }));
        return addedCount;
      } catch (e) {
        if ((msgLoadSeqRef.current[id] || 0) === seqAtStart && cacheScopeRef.current === scopeAtStart) {
          updatePagination(id, (prev) => ({ ...prev, loadingAfter: false }));
          if (e instanceof Error && e.message !== 'unauthorized' && !isUnsupportedCapabilityError(e)) {
            showToast(e.message);
          }
        }
        return 0;
      }
    },
    [msgsMapRef, seenIdsRef, serverSupportsPaginationRef, setMsgsMap, showToast, updatePagination]
  );
  const loadMessagesAround = useCallback(
    async (id: string, messageId: string, opts?: { before?: number; after?: number; }): Promise<{ found: boolean; detached: boolean }> => {
      if (!id || !messageId || !serverSupportsPaginationRef?.current) {
        return { found: false, detached: false };
      }
      const seq = (msgLoadSeqRef.current[id] || 0) + 1;
      msgLoadSeqRef.current[id] = seq;
      const scopeAtStart = cacheScopeRef.current;
      updatePagination(id, (prev) => ({ ...prev, loadingAround: true, loadingBefore: false, loadingAfter: false }));
      try {
        const page = await fetchBotMessagesPage(id, {
          aroundId: messageId,
          before: opts?.before ?? DEFAULT_AROUND_BEFORE,
          after: opts?.after ?? DEFAULT_AROUND_AFTER,
        });
        if (msgLoadSeqRef.current[id] !== seq || cacheScopeRef.current !== scopeAtStart) {
          return { found: false, detached: false };
        }
        const incoming = page.messages || [];
        const found = page.anchorFound !== false && incoming.length > 0;
        if (!found) {
          updatePagination(id, (prev) => ({ ...prev, loadingAround: false }));
          return { found: false, detached: false };
        }
        for (let i = 0; i < incoming.length; i += 1) {
          if (incoming[i]?.id) seenIdsRef.current.add(incoming[i].id);
        }
        const nextPag = resolvePaginationFromAround(page);
        hydratedBotsRef.current.add(id);
        etagMapRef.current.delete(id);
        setMsgsMap((prev) => {
          const next = { ...prev, [id]: incoming };
          if (msgsMapRef) msgsMapRef.current = next;
          return next;
        });
        updatePagination(id, () => nextPag);
        return { found: true, detached: nextPag.detached };
      } catch (e) {
        if (msgLoadSeqRef.current[id] === seq && cacheScopeRef.current === scopeAtStart) {
          updatePagination(id, (prev) => ({ ...prev, loadingAround: false }));
          if (e instanceof Error && e.message !== 'unauthorized' && !isUnsupportedCapabilityError(e)) {
            showToast(e.message);
          }
        }
        return { found: false, detached: false };
      }
    },
    [msgsMapRef, seenIdsRef, serverSupportsPaginationRef, setMsgsMap, showToast, updatePagination]
  );
  const jumpToLatestMessages = useCallback(
    async (id: string): Promise<void> => {
      if (!id) return;
      etagMapRef.current.delete(id);
      updatePagination(id, (prev) => ({ ...prev, hasMoreAfter: false, detached: false, loadingAfter: false, loadingAround: false }));
      await loadMessages(id, true, { force: true });
    },
    [loadMessages, updatePagination]
  );
  const loadBotTasks = useCallback(
    async (id: string, opts?: { force?: boolean; }) => { if (!id) return; if (!opts?.force) { if (sseOnlineRef?.current && syncedTasksBotsRef.current.has(id)) { return; } const inflight = tasksInFlightRef.current.get(id); if (inflight) { return inflight; } const lastAt = tasksFetchedAtRef.current.get(id) ?? 0; if (Date.now() - lastAt < 2500) { return; } } const seq = (taskLoadSeqRef.current[id] || 0) + 1; taskLoadSeqRef.current[id] = seq; const sseOnlineAtStart = Boolean(sseOnlineRef?.current); const sseGenAtStart = sseGenRef?.current ?? 0; const run = (async () => { try { const list = await fetchBotTasks(id, { limit: 50 }); if (taskLoadSeqRef.current[id] !== seq) return; for (const tk of list) { chatOutboxStore.reconcileTaskServerQueue(tk.id, tk.queuedItems, { queuedCount: tk.queued }); } tasksFetchedAtRef.current.set(id, Date.now()); if (sseOnlineAtStart && sseOnlineRef?.current && (sseGenRef?.current ?? 0) === sseGenAtStart) { syncedTasksBotsRef.current.add(id); } setTasksMap((prev) => (list.length === 0 && (!prev[id] || prev[id].length === 0) ? prev : { ...prev, [id]: list })); } catch {} })().finally(() => { if (tasksInFlightRef.current.get(id) === run) { tasksInFlightRef.current.delete(id); } }); tasksInFlightRef.current.set(id, run); return run; },
    [setTasksMap, sseGenRef, sseOnlineRef]
  );
  const loadBotRipples = useCallback(
    async (id: string, opts?: { force?: boolean; }) => {
      if (!id) return; if (!opts?.force) { if (sseOnlineRef?.current && syncedRipplesBotsRef.current.has(id)) { return; } const inflight = ripplesInFlightRef.current.get(id); if (inflight) { return inflight; } const lastAt = ripplesFetchedAtRef.current.get(id) ?? 0; if (Date.now() - lastAt < 2500) { return; } } const seq = (rippleLoadSeqRef.current[id] || 0) + 1; rippleLoadSeqRef.current[id] = seq; const sseOnlineAtStart = Boolean(sseOnlineRef?.current); const sseGenAtStart = sseGenRef?.current ?? 0; const run = (async () => { try { const list = await fetchBotRipples(id, { limit: 30 }); if (rippleLoadSeqRef.current[id] !== seq) return; ripplesFetchedAtRef.current.set(id, Date.now()); if (sseOnlineAtStart && sseOnlineRef?.current && (sseGenRef?.current ?? 0) === sseGenAtStart) { syncedRipplesBotsRef.current.add(id); } setRipplesMap((prev) => (list.length === 0 && (!prev[id] || prev[id].length === 0) ? prev : { ...prev, [id]: list })); } catch {} })().finally(() => { if (ripplesInFlightRef.current.get(id) === run) { ripplesInFlightRef.current.delete(id); } }); ripplesInFlightRef.current.set(id, run); return run;
    },
    [setRipplesMap, sseGenRef, sseOnlineRef]
  );
  const refreshNodes = useCallback(async () => { try { const list = await fetchNodes(); setNodes((prev) => (prev.length === 0 && list.length === 0 ? prev : list)); } catch {} }, []);
  const loadBots = useCallback(async (): Promise<BootstrapHydrationSnapshot> => {
    let boot: BootstrapResp | null = null;
    let data: { bots?: BotStatus[]; server?: ServerInfo; botPreviewsIncluded?: boolean; };
    try {
      boot = await fetchBootstrap();
      data = boot;
    } catch (err) {
      if (!isUnsupportedCapabilityError(err)) throw err;
      data = await api<{ bots?: BotStatus[]; server?: ServerInfo; botPreviewsIncluded?: boolean; }>('/api/bots');
    }
    const snapshot: BootstrapHydrationSnapshot = {
      usedBootstrap: Boolean(boot),
      settings: boot?.settings ?? null,
      nodes: Array.isArray(boot?.nodes),
      takeovers: Array.isArray(boot?.takeovers),
      desktopTargets: Boolean(boot?.desktopTargets && (Array.isArray(boot.desktopTargets.targets) || boot.desktopTargets.activeTarget)),
      questions: Array.isArray(boot?.questions),
      approvals: Array.isArray(boot?.approvals),
      secrets: Array.isArray(boot?.secrets),
      eventSeq: boot?.eventSeq,
      eventCursor: boot?.eventCursor,
    };
    setServerInfo(data.server ?? null);
    const caps = data.server?.capabilities;
    const strictEcho = Boolean(caps?.includes('chat.client_msg_id_echo'));
    const supportsPagination = Boolean(caps?.includes('chat.message_pagination'));
    const supportsReadSync = Boolean(caps?.includes('chat.read_sync'));
    if (serverSupportsClientMsgIDEchoRef) {
      serverSupportsClientMsgIDEchoRef.current = strictEcho;
    }
    if (serverSupportsPaginationRef) {
      serverSupportsPaginationRef.current = supportsPagination;
    }
    if (serverSupportsReadSyncRef) {
      serverSupportsReadSyncRef.current = supportsReadSync;
    } const list = data.bots || []; const previewsIncluded = data.botPreviewsIncluded === true; const nextScope = resolveWebCacheScope(data.server); const scopeChanged = Boolean(cacheScopeRef.current && cacheScopeRef.current !== nextScope); if (scopeChanged) { resetComposerPredictionEpochs(); clearAllPersistTimers(); hydratedBotsRef.current.clear(); syncedBotsRef.current.clear(); syncedTasksBotsRef.current.clear(); syncedRipplesBotsRef.current.clear(); etagMapRef.current.clear(); setMsgsMap({}); setLastMap({}); setPaginationMap({}); paginationMapRef.current = {}; if (msgsMapRef) msgsMapRef.current = {}; if (lastMapRef) lastMapRef.current = {}; } else { syncedBotsRef.current.clear(); syncedTasksBotsRef.current.clear(); syncedRipplesBotsRef.current.clear(); } cacheScopeRef.current = nextScope; chatOutboxStore.setActiveScope(nextScope); const validBotIds = new Set(list.map((b) => b.id)); const cachedEntries = await chatHistoryCache.readScope(nextScope);
    if (boot) {
      if (boot.tasksByBot) { const nowMs = Date.now(); const nextTasks: Record<string, BotTask[]> = {}; for (const [bid, tl] of Object.entries(boot.tasksByBot)) { if (validBotIds.has(bid)) { for (const tk of tl) { chatOutboxStore.reconcileTaskServerQueue(tk.id, tk.queuedItems, { queuedCount: tk.queued, scope: nextScope }); } nextTasks[bid] = tl; tasksFetchedAtRef.current.set(bid, nowMs); if (sseOnlineRef?.current) syncedTasksBotsRef.current.add(bid); } } setTasksMap(nextTasks); }
      if (boot.ripplesByBot) { const nowMs = Date.now(); const nextRipples: Record<string, Ripple[]> = {}; for (const [bid, rl] of Object.entries(boot.ripplesByBot)) { if (validBotIds.has(bid)) { nextRipples[bid] = rl; ripplesFetchedAtRef.current.set(bid, nowMs); if (sseOnlineRef?.current) syncedRipplesBotsRef.current.add(bid); } } setRipplesMap(nextRipples); }
      if (boot.settings) setSettings(boot.settings);
      if (Array.isArray(boot.nodes)) { const next = boot.nodes; setNodes((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); }
      if (Array.isArray(boot.takeovers)) { const next = boot.takeovers; setTakeovers((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); }
      if (boot.desktopTargets) { if (Array.isArray(boot.desktopTargets.targets)) setDesktopTargets?.(boot.desktopTargets.targets); if (boot.desktopTargets.activeTarget) { const at = boot.desktopTargets.activeTarget; const normalized: ActiveDesktopTarget = { target: at.target || 'local', name: at.name, temporary: !!at.temporary, expiresAt: at.expiresAt }; setActiveDeskTarget((prev) => (prev.target === normalized.target && prev.name === normalized.name && prev.temporary === normalized.temporary && prev.expiresAt === normalized.expiresAt ? prev : normalized)); } }
      if (Array.isArray(boot.questions)) { const next = boot.questions; setQuestions((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); }
      if (Array.isArray(boot.approvals)) { const next = boot.approvals; setApprovals((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); }
      if (Array.isArray(boot.secrets)) { const next = boot.secrets; setSecrets((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); }
    }
    if (cacheScopeRef.current === nextScope) {
      const hydratedMsgs: Record<string, ChatMessage[]> = {}; const hydratedLast: Record<string, ChatMessage> = {}; const dirtyPersist: Array<{ botId: string; messages: ChatMessage[]; }> = [];
      for (const b of list) {
        if (hydratedBotsRef.current.has(b.id)) continue;
        const entry = cachedEntries.get(b.id);
        const inMem = scopeChanged ? [] : msgsMapRef?.current[b.id] || [];
        if (!entry) {
          if (inMem.length > 0) {
            chatOutboxStore.reconcileBotDurableMessages(b.id, inMem, { scope: nextScope, serverSupportsClientMsgIDEcho: strictEcho });
          }
          continue;
        }
        const { messages: merged, dirty } = mergeCachedWithInMemory(entry.messages, inMem);
        chatOutboxStore.reconcileBotDurableMessages(b.id, merged, { scope: nextScope, serverSupportsClientMsgIDEcho: strictEcho });
        merged.forEach((m) => { if (m.id) seenIdsRef.current.add(m.id); });
        hydratedBotsRef.current.add(b.id);
        const nextEtag = dirty ? '' : entry.etag || '';
        if (nextEtag) etagMapRef.current.set(b.id, nextEtag);
        else etagMapRef.current.delete(b.id);
        hydratedMsgs[b.id] = merged;
        const prevMsg = pickLastPreviewMessage(merged);
        if (prevMsg) hydratedLast[b.id] = prevMsg;
        if (dirty) dirtyPersist.push({ botId: b.id, messages: merged });
      }
      if (Object.keys(hydratedMsgs).length > 0) { setMsgsMap((prev) => { let next: Record<string, ChatMessage[]> | null = null; for (const [bid, merged] of Object.entries(hydratedMsgs)) { const cur = prev[bid] || []; const reconciled = cur.length > 0 ? mergeCachedWithInMemory(merged, cur).messages : merged; if (!areMessageListsEquivalent(cur, reconciled) || !(bid in prev)) { if (!next) next = { ...prev }; next[bid] = reconciled; } } return next ?? prev; }); if (msgsMapRef) { msgsMapRef.current = { ...msgsMapRef.current, ...hydratedMsgs }; } } if (Object.keys(hydratedLast).length > 0) { setLastMap((prev) => { let next: Record<string, ChatMessage> | null = null; for (const [bid, m] of Object.entries(hydratedLast)) { if (!prev[bid]) { if (!next) next = { ...prev }; next[bid] = m; } } return next ?? prev; }); if (lastMapRef) { lastMapRef.current = { ...hydratedLast, ...lastMapRef.current }; } } for (const item of dirtyPersist) { persistBotCacheImmediate(item.botId, item.messages, ''); }
    }
    void chatHistoryCache.pruneScope(nextScope, validBotIds); for (const b of list) { chatOutboxStore.reconcileBotServerQueue(b.id, b.queuedItems, { queuedCount: b.queued, scope: nextScope }); } const reconciledList = reconcileBotStatusesAgainstMessages(reconcileBotsComposerPredictions(list), msgsMapRef?.current); setBots(reconciledList); if (supportsReadSync && setReadStateMap) { setReadStateMap((prev) => { let changed = false; const next: Record<string, BotReadCursorState> = {}; for (const b of reconciledList) { const rs = readStateFromBotStatus(b); next[b.id] = rs; if (!areBotReadStatesEqual(prev[b.id], rs)) changed = true; } if (!changed && Object.keys(prev).length === Object.keys(next).length) return prev; return next; }); } if (previewsIncluded) { const nextPreviews: Record<string, ChatMessage> = {}; for (const b of reconciledList) { if (b.lastMessage) { nextPreviews[b.id] = b.lastMessage; } } if (Object.keys(nextPreviews).length > 0) { setLastMap((prev) => { let next: Record<string, ChatMessage> | null = null; for (const [bid, m] of Object.entries(nextPreviews)) { const cur = prev[bid]; if (cur?.createdAt && m.createdAt && cur.createdAt > m.createdAt) continue; if (cur && cur.id === m.id && cur.text === m.text && cur.createdAt === m.createdAt) continue; if (!next) next = { ...prev }; next[bid] = m; } if (next && lastMapRef) { lastMapRef.current = next; } return next ?? prev; }); } } writeCachedBotsSnapshot(reconciledList, lastMapRef?.current || {}); liveTurnStore.update((prev) => hydrateLiveTurnsFromBots(prev, reconciledList));
    setToolMap((prev) => { let next: Record<string, string> | null = null; for (const b of reconciledList) { if (!b.busy || b.compacting) { if (b.id in prev) { if (!next) next = { ...prev }; delete next[b.id]; } } else if (b.liveTurn?.lastTool && prev[b.id] !== b.liveTurn.lastTool) { if (!next) next = { ...prev }; next[b.id] = b.liveTurn.lastTool; } } for (const bid of Object.keys(prev)) { if (!validBotIds.has(bid)) { if (!next) next = { ...prev }; delete next[bid]; } } return next ?? prev; }); let requestedBot: string | null = null; try { requestedBot = new URLSearchParams(window.location.search).get('bot')?.trim() || null; } catch {} let saved: string | null = null; try { saved = localStorage.getItem('bothub.active'); } catch {} let nextActive = activeBotIdRef.current; if (!list.some((b) => b.id === nextActive)) { if (requestedBot && list.some((b) => b.id === requestedBot)) { nextActive = requestedBot; } else { nextActive = list.some((b) => b.id === saved) ? saved : list[0]?.id || null; } setActiveBotId(nextActive); }
      if (nextActive) { await Promise.all([loadMessages(nextActive, true, { force: true }), boot?.tasksByBot?.[nextActive] ? Promise.resolve() : loadBotTasks(nextActive, { force: true }), boot?.ripplesByBot?.[nextActive] ? Promise.resolve() : loadBotRipples(nextActive, { force: true })]); }
    if (!boot) {
      await Promise.all(
        list .filter((b) => b.id !== nextActive)
          .map(async (b) => {
            const previewSeq = (previewLoadSeqRef.current[b.id] || 0) + 1; previewLoadSeqRef.current[b.id] = previewSeq; const activeMsgSeqAtStart = msgLoadSeqRef.current[b.id] || 0; const preFetchLastId = lastMapRef?.current[b.id]?.id || ''; const fetchStartUpdateSeq = msgUpdateSeqRef.current;
            await Promise.all([
              previewsIncluded
                ? Promise.resolve()
                : (async () => {
                    try {
                      const d = await api<{ messages?: ChatMessage[]; }>(`/api/bots/${encodeURIComponent(b.id)}/messages?limit=10`); if (previewLoadSeqRef.current[b.id] !== previewSeq || (msgLoadSeqRef.current[b.id] || 0) !== activeMsgSeqAtStart) { return; } const items = d.messages || []; items.forEach((item) => { if (item.id) seenIdsRef.current.add(item.id); }); if (items.length < 10 && !hydratedBotsRef.current.has(b.id)) { const inMem = msgsMapRef?.current[b.id] || []; const { messages: merged } = mergeCachedWithInMemory(items, inMem); hydratedBotsRef.current.add(b.id); setMsgsMap((prev) => { const cur = prev[b.id] || []; const reconciled = mergeCachedWithInMemory(items, cur).messages; if (areMessageListsEquivalent(cur, reconciled) && b.id in prev) return prev; return { ...prev, [b.id]: reconciled }; }); persistBotCacheImmediate(b.id, merged, ''); } const m = pickLastPreviewMessage(items);
                      setLastMap((prev) => { const cur = prev[b.id]; if (!m) { if (!cur) return prev; if (cur.id && cur.id !== preFetchLastId) return prev; const copy = { ...prev }; delete copy[b.id]; return copy; } if (cur?.id && cur.id !== preFetchLastId && !items.some((item) => item.id === cur.id)) { return prev; } if (cur?.id && cur.id === m.id && (msgUpdatedVerRef.current.get(cur.id) ?? 0) > fetchStartUpdateSeq) { return prev; } if (isAgentReplyShadowedByAssistant(m, { currentLast: cur })) { return prev; } if (cur && cur.id === m.id && cur.text === m.text && cur.createdAt === m.createdAt) { return prev; } return { ...prev, [b.id]: m }; });
                    } catch {}
                  })(),
              loadBotTasks(b.id, { force: true }),
              loadBotRipples(b.id, { force: true }),
            ]);
          })
      );
    }
    return snapshot;
  }, [activeBotIdRef, clearAllPersistTimers, lastMapRef, loadBotRipples, loadBotTasks, loadMessages, msgsMapRef, persistBotCacheImmediate, seenIdsRef, setActiveBotId, setBots, setLastMap, setMsgsMap, setServerInfo]);
  const loadSettings = useCallback(async (fresh = false) => { const s = await api<SettingsData>(fresh ? '/api/settings?fresh=1' : '/api/settings'); setSettings(s); return s; }, []);
  const loadModels = useCallback(async (harness: string, force = false): Promise<string[]> => {
    if (!harness) return []; const existing = modelsRef.current[harness]; if (!force && existing && existing.length > 0) return existing; const inflight = modelsInFlightRef.current[harness]; if (!force && inflight) { return inflight; }
    const req = api<{ models?: string[]; modelNames?: Record<string, string>; }>(`/api/models?harness=${encodeURIComponent(harness)}`) .then((d) => { const list = d.models || []; if (list.length > 0 || force || modelsRef.current[harness] === undefined) { modelsRef.current = { ...modelsRef.current, [harness]: list }; setModelsMap(modelsRef.current); } if (d.modelNames && Object.keys(d.modelNames).length > 0) { modelNamesRef.current = { ...modelNamesRef.current, [harness]: d.modelNames }; setModelNamesMap(modelNamesRef.current); } else if (force && modelNamesRef.current[harness]) { const next = { ...modelNamesRef.current }; delete next[harness]; modelNamesRef.current = next; setModelNamesMap(next); } return modelsRef.current[harness] || list; }) .catch(() => modelsRef.current[harness] || []) .finally(() => { if (modelsInFlightRef.current[harness] === req) { delete modelsInFlightRef.current[harness]; } }); modelsInFlightRef.current[harness] = req; return req;
  }, []);
  const resetModels = useCallback(() => { modelsRef.current = {}; modelNamesRef.current = {}; modelsInFlightRef.current = {}; setModelsMap({}); setModelNamesMap({}); }, []); const refreshTakeovers = useCallback(async () => { try { const d = await api<{ items?: TakeoverRequest[]; }>('/api/desktop/takeovers'); const next = d.items || []; setTakeovers((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); } catch {} }, []); const applyActiveDesktopTarget = useCallback((next: ActiveDesktopTarget, notifyFallback = false) => { const prev = activeDeskTargetRef.current; const normalized: ActiveDesktopTarget = { target: next?.target || 'local', name: next?.name, temporary: !!next?.temporary, expiresAt: next?.expiresAt }; setActiveDeskTarget((cur) => (cur.target === normalized.target && cur.name === normalized.name && cur.temporary === normalized.temporary && cur.expiresAt === normalized.expiresAt ? cur : normalized)); const lockedRemoteTarget = Boolean(deskOpenRef?.current && deskTargetRef?.current && deskTargetRef.current.trim() !== '' && deskTargetRef.current.trim().toLowerCase() !== 'local'); if (!activeBotDesktopTargetRef.current && !(lockedRemoteTarget && normalized.target.toLowerCase() === 'local')) { setDeskTarget(normalized.target); } if (notifyFallback && prev.temporary && !normalized.temporary && normalized.target === 'local') { showToast(t('deskTargetFallback')); } }, [activeBotDesktopTargetRef, activeDeskTargetRef, deskOpenRef, deskTargetRef, setActiveDeskTarget, setDeskTarget, showToast, t]);
  const refreshActiveDesktopTarget = useCallback(async () => { try { const d = await api<{ targets?: DesktopTarget[]; activeTarget?: ActiveDesktopTarget; }>('/api/desktop/targets'); if (Array.isArray(d.targets)) { setDesktopTargets?.(d.targets); } if (d.activeTarget) { applyActiveDesktopTarget(d.activeTarget); } } catch {} }, [applyActiveDesktopTarget, setDesktopTargets]); const selectDesktopTarget = useCallback(async (nextTarget: string) => { const want = nextTarget || 'local'; setDeskTarget(want); try { const res = await api<{ activeTarget?: ActiveDesktopTarget; }>('/api/desktop/target', { method: 'PUT', body: { target: want } }); if (res.activeTarget) { applyActiveDesktopTarget(res.activeTarget); if (res.activeTarget.temporary) { showToast(t('deskTargetSwitched', { name: res.activeTarget.name || res.activeTarget.target })); } else { showToast(t('deskTargetFallback')); } } } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message); } }, [applyActiveDesktopTarget, showToast, t]);
  const refreshQuestions = useCallback(async () => { try { const d = await api<{ items?: PendingQuestion[]; }>('/api/questions'); const next = d.items || []; setQuestions((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); } catch {} }, []); const refreshApprovals = useCallback(async () => { try { const d = await api<{ items?: PendingApproval[]; }>('/api/approvals'); const next = d.items || []; setApprovals((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); } catch {} }, []); const refreshSecrets = useCallback(async () => { try { const d = await api<{ items?: PendingSecretRequest[]; }>('/api/secrets'); const next = d.items || []; setSecrets((prev) => (prev.length === 0 && next.length === 0 ? prev : next)); } catch {} }, []);
  const removeBotLocally = useCallback(
    (id: string) => {
      const remaining = (botsRef?.current || []).filter((b) => b.id !== id); const removedTaskIds = new Set((tasksMapRef?.current[id] || []).map((task) => task.id)); setBots((prev) => prev.filter((b) => b.id !== id)); if (panelDetailRef.current?.id === id && panelOpenRef.current) { setPanelOpen(false); } if (activeBotIdRef.current === id) { const nextActive = remaining[0]?.id || null; setActiveBotId(nextActive); try { if (nextActive) localStorage.setItem('bothub.active', nextActive); else localStorage.removeItem('bothub.active'); } catch {} if (nextActive) void loadMessages(nextActive, true); } clearPersistTimer(id); hydratedBotsRef.current.delete(id); syncedBotsRef.current.delete(id); syncedTasksBotsRef.current.delete(id); syncedRipplesBotsRef.current.delete(id); etagMapRef.current.delete(id); chatOutboxStore.clearBot(id, cacheScopeRef.current || undefined); if (cacheScopeRef.current) { void chatHistoryCache.deleteBot(cacheScopeRef.current, id); } setMsgsMap((prev) => { if (!(id in prev)) return prev; const copy = { ...prev }; delete copy[id]; return copy; });
      setLastMap((prev) => { if (!(id in prev)) return prev; const copy = { ...prev }; delete copy[id]; return copy; }); setUnreadMap((prev) => { if (!(id in prev)) return prev; const copy = { ...prev }; delete copy[id]; return copy; }); setReadStateMap?.((prev) => { if (!(id in prev)) return prev; const copy = { ...prev }; delete copy[id]; return copy; }); setPaginationMap((prev) => { if (!(id in prev)) return prev; const copy = { ...prev }; delete copy[id]; paginationMapRef.current = copy; return copy; }); setToolMap((prev) => { if (!(id in prev)) return prev; const copy = { ...prev }; delete copy[id]; return copy; }); liveTurnStore.update((prev) => clearLiveTurn(prev, id)); setTasksMap((prev) => { if (!(id in prev)) return prev; const copy = { ...prev }; delete copy[id]; return copy; }); setRipplesMap((prev) => { if (!(id in prev)) return prev; const copy = { ...prev }; delete copy[id]; return copy; }); setBotStages?.((prev) => { if (!(id in prev)) return prev; const copy = { ...prev }; delete copy[id]; return copy; });
      if (removedTaskIds.size > 0) {
        const omitTaskIds = <T,>(prev: Record<string, T>): Record<string, T> => {
          let copy: Record<string, T> | null = null;
          for (const tid of removedTaskIds) {
            if (tid in prev) {
              if (!copy) copy = { ...prev };
              delete copy[tid];
            }
          }
          return copy ?? prev;
        };
        taskStreamStore.setChunks(omitTaskIds);
        taskStreamStore.setTools(omitTaskIds);
        taskStreamStore.setEventSeq(omitTaskIds);
        taskStreamStore.setLiveEvents(omitTaskIds);
        setTaskChunksMap?.(omitTaskIds);
        setTaskToolMap?.(omitTaskIds);
        setTaskEventSeqMap?.(omitTaskIds);
        setTaskLiveEventsMap?.(omitTaskIds);
      }
    },
    [clearPersistTimer, loadMessages]
  );
  const evictInactiveMessages = useCallback(
    (keepBotId: string | null) => {
      const busyIds = new Set<string>();
      for (const b of botsRef?.current || []) {
        if (b.busy) busyIds.add(b.id);
      }
      const curMap = msgsMapRef?.current;
      if (!curMap) return;
      const toEvict: string[] = [];
      for (const bid of Object.keys(curMap)) {
        if (bid === keepBotId || busyIds.has(bid) || chatOutboxStore.hasSendingBotItems(bid, cacheScopeRef.current || undefined)) continue;
        toEvict.push(bid);
      }
      if (toEvict.length === 0) return;
      for (const bid of toEvict) {
        clearPersistTimer(bid);
        hydratedBotsRef.current.delete(bid);
        syncedBotsRef.current.delete(bid);
        etagMapRef.current.delete(bid);
      }
      setMsgsMap((prev) => {
        let next: Record<string, ChatMessage[]> | null = null;
        for (const bid of toEvict) {
          if (bid in prev) {
            if (!next) next = { ...prev };
            delete next[bid];
          }
        }
        if (next && msgsMapRef) msgsMapRef.current = next;
        return next ?? prev;
      });
      setPaginationMap((prev) => {
        let next: Record<string, BotPaginationState> | null = null;
        for (const bid of toEvict) {
          if (bid in prev) {
            if (!next) next = { ...prev };
            delete next[bid];
          }
        }
        if (next) paginationMapRef.current = next;
        return next ?? prev;
      });
    },
    [botsRef, clearPersistTimer, msgsMapRef, setMsgsMap]
  );
  return { loadMessages, loadOlderMessages, loadNewerMessages, loadMessagesAround, jumpToLatestMessages, paginationMap, paginationMapRef, messageSyncSeqMap, loadingMessagesMap, markMessageUpdated, onBotMessagesMutated, invalidateSyncedBots, evictInactiveMessages, loadBotTasks, loadBotRipples, loadBots, loadSettings, loadModels, resetModels, refreshNodes, refreshTakeovers, applyActiveDesktopTarget, refreshActiveDesktopTarget, selectDesktopTarget, refreshQuestions, refreshApprovals, refreshSecrets, removeBotLocally };
}
