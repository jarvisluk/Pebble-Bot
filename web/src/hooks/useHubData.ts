import { useCallback, useEffect, useRef, useState } from 'react';
import type React from 'react';
import type {
  ActiveDesktopTarget,
  BotDetail,
  BotStatus,
  BotTask,
  BotTaskEvent,
  ChatMessage,
  DesktopTarget,
  NodeInfo,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  Ripple,
  ServerInfo,
  SettingsData,
  TakeoverRequest,
} from '../types';
import { api, fetchBotMessages, fetchBotRipples, fetchBotTasks, fetchNodes } from '../lib/api';
import {
  areMessageListsEquivalent,
  chatHistoryCache,
  mergeCachedWithInMemory,
  resolveWebCacheScope,
  writeCachedBotsSnapshot,
} from '../lib/chatCache';
import { isSyntheticLocalMessage, mergeFetchedMessages } from '../lib/hubSync';
import { clearLiveTurn, hydrateLiveTurnsFromBots, type LiveTurnState } from '../lib/liveTurn';
import { isAgentReplyShadowedByAssistant, pickLastPreviewMessage } from '../lib/messagePreview';
import type { BotStageState } from '../lib/stageTabs';

export interface UseHubDataOpts {
  t: (k: string, vars?: Record<string, string | number>) => string;
  showToast: (msg: string) => void;
  botsRef?: React.MutableRefObject<BotStatus[]>;
  msgsMapRef?: React.MutableRefObject<Record<string, ChatMessage[]>>;
  lastMapRef?: React.MutableRefObject<Record<string, ChatMessage>>;
  tasksMapRef?: React.MutableRefObject<Record<string, BotTask[]>>;
  sseOnlineRef?: React.MutableRefObject<boolean>;
  sseGenRef?: React.MutableRefObject<number>;
  activeBotIdRef: React.MutableRefObject<string | null>;
  activeBotDesktopTargetRef: React.MutableRefObject<string>;
  activeDeskTargetRef: React.MutableRefObject<ActiveDesktopTarget>;
  panelOpenRef: React.MutableRefObject<boolean>;
  panelDetailRef: React.MutableRefObject<BotDetail | null>;
  seenIdsRef: React.MutableRefObject<Set<string>>;
  modelsRef: React.MutableRefObject<Record<string, string[]>>;
  modelNamesRef: React.MutableRefObject<Record<string, Record<string, string>>>;
  modelsInFlightRef: React.MutableRefObject<Record<string, Promise<string[]> | undefined>>;
  setBots: React.Dispatch<React.SetStateAction<BotStatus[]>>;
  setTasksMap: React.Dispatch<React.SetStateAction<Record<string, BotTask[]>>>;
  setTaskChunksMap?: React.Dispatch<React.SetStateAction<Record<string, string>>>;
  setTaskToolMap?: React.Dispatch<React.SetStateAction<Record<string, string>>>;
  setTaskEventSeqMap?: React.Dispatch<React.SetStateAction<Record<string, number>>>;
  setTaskLiveEventsMap?: React.Dispatch<React.SetStateAction<Record<string, BotTaskEvent[]>>>;
  setBotStages?: React.Dispatch<React.SetStateAction<Record<string, BotStageState>>>;
  setRipplesMap: React.Dispatch<React.SetStateAction<Record<string, Ripple[]>>>;
  setNodes: React.Dispatch<React.SetStateAction<NodeInfo[]>>;
  setActiveBotId: React.Dispatch<React.SetStateAction<string | null>>;
  setMsgsMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage[]>>>;
  setLastMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage>>>;
  setUnreadMap: React.Dispatch<React.SetStateAction<Record<string, number>>>;
  setToolMap: React.Dispatch<React.SetStateAction<Record<string, string>>>;
  setLiveTurnMap?: React.Dispatch<React.SetStateAction<Record<string, LiveTurnState>>>;
  setSettings: React.Dispatch<React.SetStateAction<SettingsData | null>>;
  setModelsMap: React.Dispatch<React.SetStateAction<Record<string, string[]>>>;
  setModelNamesMap: React.Dispatch<React.SetStateAction<Record<string, Record<string, string>>>>;
  setTakeovers: React.Dispatch<React.SetStateAction<TakeoverRequest[]>>;
  setApprovals: React.Dispatch<React.SetStateAction<PendingApproval[]>>;
  setQuestions: React.Dispatch<React.SetStateAction<PendingQuestion[]>>;
  setSecrets: React.Dispatch<React.SetStateAction<PendingSecretRequest[]>>;
  setServerInfo: React.Dispatch<React.SetStateAction<ServerInfo | null>>;
  setActiveDeskTarget: React.Dispatch<React.SetStateAction<ActiveDesktopTarget>>;
  setDesktopTargets?: React.Dispatch<React.SetStateAction<DesktopTarget[]>>;
  setDeskTarget: React.Dispatch<React.SetStateAction<string>>;
  setPanelOpen: React.Dispatch<React.SetStateAction<boolean>>;
}

export function useHubData(opts: UseHubDataOpts) {
  const {
    t,
    showToast,
    botsRef,
    msgsMapRef,
    lastMapRef,
    tasksMapRef,
    sseOnlineRef,
    sseGenRef,
    activeBotIdRef,
    activeBotDesktopTargetRef,
    activeDeskTargetRef,
    panelOpenRef,
    panelDetailRef,
    seenIdsRef,
    modelsRef,
    modelNamesRef,
    modelsInFlightRef,
    setBots,
    setTasksMap,
    setTaskChunksMap,
    setTaskToolMap,
    setTaskEventSeqMap,
    setTaskLiveEventsMap,
    setBotStages,
    setRipplesMap,
    setNodes,
    setActiveBotId,
    setMsgsMap,
    setLastMap,
    setUnreadMap,
    setToolMap,
    setLiveTurnMap,
    setSettings,
    setModelsMap,
    setModelNamesMap,
    setTakeovers,
    setApprovals,
    setQuestions,
    setSecrets,
    setServerInfo,
    setActiveDeskTarget,
    setDesktopTargets,
    setDeskTarget,
    setPanelOpen,
  } = opts;

  const msgLoadSeqRef = useRef<Record<string, number>>({});
  const [messageSyncSeqMap, setMessageSyncSeqMap] = useState<Record<string, number>>({});
  const [loadingMessagesMap, setLoadingMessagesMap] = useState<Record<string, boolean>>({});
  const previewLoadSeqRef = useRef<Record<string, number>>({});
  const taskLoadSeqRef = useRef<Record<string, number>>({});
  const rippleLoadSeqRef = useRef<Record<string, number>>({});
  const tasksInFlightRef = useRef<Map<string, Promise<void>>>(new Map());
  const tasksFetchedAtRef = useRef<Map<string, number>>(new Map());
  const ripplesInFlightRef = useRef<Map<string, Promise<void>>>(new Map());
  const ripplesFetchedAtRef = useRef<Map<string, number>>(new Map());
  const msgUpdateSeqRef = useRef(0);
  const msgUpdatedVerRef = useRef<Map<string, number>>(new Map());
  const cacheScopeRef = useRef<string>('');
  const hydratedBotsRef = useRef<Set<string>>(new Set());
  const syncedBotsRef = useRef<Set<string>>(new Set());
  const syncedTasksBotsRef = useRef<Set<string>>(new Set());
  const syncedRipplesBotsRef = useRef<Set<string>>(new Set());
  const etagMapRef = useRef<Map<string, string>>(new Map());
  const persistTimersRef = useRef<Map<string, number>>(new Map());

  const clearPersistTimer = useCallback((botId: string) => {
    const tId = persistTimersRef.current.get(botId);
    if (tId !== undefined) {
      window.clearTimeout(tId);
      persistTimersRef.current.delete(botId);
    }
  }, []);

  const clearAllPersistTimers = useCallback(() => {
    persistTimersRef.current.forEach((tId) => window.clearTimeout(tId));
    persistTimersRef.current.clear();
  }, []);

  useEffect(() => clearAllPersistTimers, [clearAllPersistTimers]);

  const invalidateSyncedBots = useCallback(() => {
    syncedBotsRef.current.clear();
    syncedTasksBotsRef.current.clear();
    syncedRipplesBotsRef.current.clear();
    tasksFetchedAtRef.current.clear();
    ripplesFetchedAtRef.current.clear();
  }, []);

  const persistBotCacheImmediate = useCallback(
    (botId: string, messages: ChatMessage[], etag: string) => {
      const scope = cacheScopeRef.current;
      if (!scope || !botId) return;
      clearPersistTimer(botId);
      void chatHistoryCache.writeBot(scope, botId, messages, etag);
    },
    [clearPersistTimer]
  );

  const onBotMessagesMutated = useCallback(
    (botId: string) => {
      if (!botId) return;
      etagMapRef.current.delete(botId);
      if (!hydratedBotsRef.current.has(botId)) return;
      const scope = cacheScopeRef.current;
      if (!scope) return;
      clearPersistTimer(botId);
      const timerId = window.setTimeout(() => {
        persistTimersRef.current.delete(botId);
        if (cacheScopeRef.current !== scope || !hydratedBotsRef.current.has(botId)) return;
        const latest = msgsMapRef?.current[botId];
        if (!latest) return;
        void chatHistoryCache.writeBot(scope, botId, latest, etagMapRef.current.get(botId) || '');
      }, 300);
      persistTimersRef.current.set(botId, timerId);
    },
    [clearPersistTimer, msgsMapRef]
  );

  const ensureBotHydratedFromCache = useCallback(
    async (id: string) => {
      const scope = cacheScopeRef.current;
      if (!scope || !id || hydratedBotsRef.current.has(id)) return;
      const entry = await chatHistoryCache.readBot(scope, id);
      if (cacheScopeRef.current !== scope || hydratedBotsRef.current.has(id) || syncedBotsRef.current.has(id)) {
        return;
      }
      if (!entry) return;
      const inMem = msgsMapRef?.current[id] || [];
      const { messages: merged, dirty } = mergeCachedWithInMemory(entry.messages, inMem);
      merged.forEach((m) => {
        if (m.id) seenIdsRef.current.add(m.id);
      });
      hydratedBotsRef.current.add(id);
      const nextEtag = dirty ? '' : entry.etag || '';
      if (nextEtag) etagMapRef.current.set(id, nextEtag);
      else etagMapRef.current.delete(id);
      setMsgsMap((prev) => {
        const cur = prev[id] || [];
        const { messages: next } = mergeCachedWithInMemory(entry.messages, cur);
        if (areMessageListsEquivalent(cur, next)) return prev;
        return { ...prev, [id]: next };
      });
      const lastVisible = pickLastPreviewMessage(merged);
      if (lastVisible) {
        setLastMap((prev) => (prev[id] ? prev : { ...prev, [id]: lastVisible }));
      }
      if (dirty) {
        persistBotCacheImmediate(id, merged, '');
      }
    },
    [msgsMapRef, persistBotCacheImmediate, seenIdsRef, setLastMap, setMsgsMap]
  );

  const markMessageUpdated = useCallback((msgId: string) => {
    if (!msgId) return;
    const ver = ++msgUpdateSeqRef.current;
    const map = msgUpdatedVerRef.current;
    map.delete(msgId);
    map.set(msgId, ver);
    if (map.size > 2000) {
      const oldest = map.keys().next().value;
      if (oldest) map.delete(oldest);
    }
  }, []);

  const collectUpdatedSince = useCallback((items: ChatMessage[], sinceVer: number): Set<string> | undefined => {
    if (msgUpdateSeqRef.current <= sinceVer || items.length === 0) return undefined;
    let updated: Set<string> | undefined;
    const map = msgUpdatedVerRef.current;
    for (const m of items) {
      if (m.id && (map.get(m.id) ?? 0) > sinceVer) {
        if (!updated) updated = new Set<string>();
        updated.add(m.id);
      }
    }
    return updated;
  }, []);

  const loadMessages = useCallback(
    async (id: string, initial = false, opts?: { force?: boolean }) => {
      if (!id) return;
      await ensureBotHydratedFromCache(id);
      if (
        !opts?.force &&
        sseOnlineRef?.current &&
        syncedBotsRef.current.has(id) &&
        hydratedBotsRef.current.has(id)
      ) {
        return;
      }
      const seq = (msgLoadSeqRef.current[id] || 0) + 1;
      msgLoadSeqRef.current[id] = seq;
      const scopeAtStart = cacheScopeRef.current;
      const sseOnlineAtStart = Boolean(sseOnlineRef?.current);
      const sseGenAtStart = sseGenRef?.current ?? 0;
      const sentEtag = etagMapRef.current.get(id) || '';
      const fetchStartUpdateSeq = msgUpdateSeqRef.current;
      const preFetchIds = new Set(
        (msgsMapRef?.current[id] || []).map((m) => m.id).filter(Boolean)
      );
      setLoadingMessagesMap((prev) => (prev[id] ? prev : { ...prev, [id]: true }));
      try {
        const res = await fetchBotMessages(id, { limit: 200, etag: sentEtag });
        if (msgLoadSeqRef.current[id] !== seq || cacheScopeRef.current !== scopeAtStart) return;
        if (res.notModified) {
          hydratedBotsRef.current.add(id);
          if (sseOnlineAtStart && sseOnlineRef?.current && (sseGenRef?.current ?? 0) === sseGenAtStart) {
            syncedBotsRef.current.add(id);
          }
          const curSnap = msgsMapRef?.current[id] || [];
          const lastVisible = pickLastPreviewMessage(curSnap);
          if (lastVisible) {
            setLastMap((prev) => (prev[id] ? prev : { ...prev, [id]: lastVisible }));
          }
          setMessageSyncSeqMap((prev) => (prev[id] ? prev : { ...prev, [id]: 1 }));
          return;
        }
        const list = res.messages || [];
        let mergedResult: ChatMessage[] = list;
        let hasConcurrentDurableChange = false;
        setMsgsMap((prev) => {
          const curList = prev[id] || [];
          const updatedIds = collectUpdatedSince(curList, fetchStartUpdateSeq);
          const merged = mergeFetchedMessages(list, curList, preFetchIds, updatedIds);
          mergedResult = merged;
          if (updatedIds && updatedIds.size > 0) {
            hasConcurrentDurableChange = true;
          } else if (merged.length > list.length) {
            for (let i = list.length; i < merged.length; i++) {
              if (!isSyntheticLocalMessage(merged[i])) {
                hasConcurrentDurableChange = true;
                break;
              }
            }
          }
          if (areMessageListsEquivalent(curList, merged)) {
            return prev;
          }
          return {
            ...prev,
            [id]: merged,
          };
        });
        const curSnap = msgsMapRef?.current[id] || [];
        const snapUpdatedIds = collectUpdatedSince(curSnap, fetchStartUpdateSeq);
        const mergedForPreview = mergeFetchedMessages(list, curSnap, preFetchIds, snapUpdatedIds);
        if (snapUpdatedIds && snapUpdatedIds.size > 0) {
          hasConcurrentDurableChange = true;
        } else if (mergedForPreview.length > list.length) {
          for (let i = list.length; i < mergedForPreview.length; i++) {
            if (!isSyntheticLocalMessage(mergedForPreview[i])) {
              hasConcurrentDurableChange = true;
              break;
            }
          }
        }
        const effectiveEtag = hasConcurrentDurableChange ? '' : res.etag || '';
        if (effectiveEtag) etagMapRef.current.set(id, effectiveEtag);
        else etagMapRef.current.delete(id);
        hydratedBotsRef.current.add(id);
        if (sseOnlineAtStart && sseOnlineRef?.current && (sseGenRef?.current ?? 0) === sseGenAtStart) {
          syncedBotsRef.current.add(id);
        }
        setMessageSyncSeqMap((prev) => ({ ...prev, [id]: (prev[id] || 0) + 1 }));
        persistBotCacheImmediate(
          id,
          mergedForPreview.length >= mergedResult.length ? mergedForPreview : mergedResult,
          effectiveEtag
        );

        const lastVisible = pickLastPreviewMessage(mergedForPreview);
        if (lastVisible) {
          setLastMap((prev) => {
            const cur = prev[id];
            if (
              cur?.id &&
              !preFetchIds.has(cur.id) &&
              !list.some((m) => m.id === cur.id) &&
              cur.id !== lastVisible.id
            ) {
              return prev;
            }
            if (
              cur?.id &&
              cur.id === lastVisible.id &&
              (msgUpdatedVerRef.current.get(cur.id) ?? 0) > fetchStartUpdateSeq
            ) {
              return prev;
            }
            if (cur && cur.id === lastVisible.id && cur.text === lastVisible.text && cur.createdAt === lastVisible.createdAt) {
              return prev;
            }
            return { ...prev, [id]: lastVisible };
          });
        } else {
          setLastMap((prev) => {
            const cur = prev[id];
            if (!cur) return prev;
            if (cur.id && !preFetchIds.has(cur.id)) return prev;
            const copy = { ...prev };
            delete copy[id];
            return copy;
          });
        }
        if (initial) {
          list.forEach((m) => {
            if (m.id) seenIdsRef.current.add(m.id);
          });
        }
      } catch (e) {
        if (msgLoadSeqRef.current[id] !== seq) return;
        if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message);
      } finally {
        if (msgLoadSeqRef.current[id] === seq && cacheScopeRef.current === scopeAtStart) {
          setLoadingMessagesMap((prev) => {
            if (!prev[id]) return prev;
            const next = { ...prev };
            delete next[id];
            return next;
          });
        }
      }
    },
    [
      collectUpdatedSince,
      ensureBotHydratedFromCache,
      msgsMapRef,
      persistBotCacheImmediate,
      seenIdsRef,
      setLastMap,
      setMsgsMap,
      showToast,
      sseGenRef,
      sseOnlineRef,
    ]
  );

  const loadBotTasks = useCallback(
    async (id: string, opts?: { force?: boolean }) => {
      if (!id) return;
      if (!opts?.force) {
        if (sseOnlineRef?.current && syncedTasksBotsRef.current.has(id)) {
          return;
        }
        const inflight = tasksInFlightRef.current.get(id);
        if (inflight) {
          return inflight;
        }
        const lastAt = tasksFetchedAtRef.current.get(id) ?? 0;
        if (Date.now() - lastAt < 2500) {
          return;
        }
      }
      const seq = (taskLoadSeqRef.current[id] || 0) + 1;
      taskLoadSeqRef.current[id] = seq;
      const sseOnlineAtStart = Boolean(sseOnlineRef?.current);
      const sseGenAtStart = sseGenRef?.current ?? 0;
      const run = (async () => {
        try {
          const list = await fetchBotTasks(id, { limit: 50 });
          if (taskLoadSeqRef.current[id] !== seq) return;
          tasksFetchedAtRef.current.set(id, Date.now());
          if (sseOnlineAtStart && sseOnlineRef?.current && (sseGenRef?.current ?? 0) === sseGenAtStart) {
            syncedTasksBotsRef.current.add(id);
          }
          setTasksMap((prev) => ({ ...prev, [id]: list }));
        } catch {}
      })().finally(() => {
        if (tasksInFlightRef.current.get(id) === run) {
          tasksInFlightRef.current.delete(id);
        }
      });
      tasksInFlightRef.current.set(id, run);
      return run;
    },
    [setTasksMap, sseGenRef, sseOnlineRef]
  );

  const loadBotRipples = useCallback(
    async (id: string, opts?: { force?: boolean }) => {
      if (!id) return;
      if (!opts?.force) {
        if (sseOnlineRef?.current && syncedRipplesBotsRef.current.has(id)) {
          return;
        }
        const inflight = ripplesInFlightRef.current.get(id);
        if (inflight) {
          return inflight;
        }
        const lastAt = ripplesFetchedAtRef.current.get(id) ?? 0;
        if (Date.now() - lastAt < 2500) {
          return;
        }
      }
      const seq = (rippleLoadSeqRef.current[id] || 0) + 1;
      rippleLoadSeqRef.current[id] = seq;
      const sseOnlineAtStart = Boolean(sseOnlineRef?.current);
      const sseGenAtStart = sseGenRef?.current ?? 0;
      const run = (async () => {
        try {
          const list = await fetchBotRipples(id, { limit: 30 });
          if (rippleLoadSeqRef.current[id] !== seq) return;
          ripplesFetchedAtRef.current.set(id, Date.now());
          if (sseOnlineAtStart && sseOnlineRef?.current && (sseGenRef?.current ?? 0) === sseGenAtStart) {
            syncedRipplesBotsRef.current.add(id);
          }
          setRipplesMap((prev) => ({ ...prev, [id]: list }));
        } catch {}
      })().finally(() => {
        if (ripplesInFlightRef.current.get(id) === run) {
          ripplesInFlightRef.current.delete(id);
        }
      });
      ripplesInFlightRef.current.set(id, run);
      return run;
    },
    [setRipplesMap, sseGenRef, sseOnlineRef]
  );

  const refreshNodes = useCallback(async () => {
    try {
      const list = await fetchNodes();
      setNodes(list);
    } catch {}
  }, []);

  const loadBots = useCallback(async () => {
    const data = await api<{ bots?: BotStatus[]; server?: ServerInfo; botPreviewsIncluded?: boolean }>('/api/bots');
    setServerInfo(data.server ?? null);
    const list = data.bots || [];
    const previewsIncluded = data.botPreviewsIncluded === true;
    const nextScope = resolveWebCacheScope(data.server);
    const scopeChanged = Boolean(cacheScopeRef.current && cacheScopeRef.current !== nextScope);
    if (scopeChanged) {
      clearAllPersistTimers();
      hydratedBotsRef.current.clear();
      syncedBotsRef.current.clear();
      syncedTasksBotsRef.current.clear();
      syncedRipplesBotsRef.current.clear();
      etagMapRef.current.clear();
      setMsgsMap({});
      setLastMap({});
      if (msgsMapRef) msgsMapRef.current = {};
      if (lastMapRef) lastMapRef.current = {};
    } else {
      syncedBotsRef.current.clear();
      syncedTasksBotsRef.current.clear();
      syncedRipplesBotsRef.current.clear();
    }
    cacheScopeRef.current = nextScope;

    const validBotIds = new Set(list.map((b) => b.id));
    const cachedEntries = await chatHistoryCache.readScope(nextScope);
    if (cacheScopeRef.current === nextScope && cachedEntries.size > 0) {
      const hydratedMsgs: Record<string, ChatMessage[]> = {};
      const hydratedLast: Record<string, ChatMessage> = {};
      const dirtyPersist: Array<{ botId: string; messages: ChatMessage[] }> = [];
      for (const b of list) {
        if (hydratedBotsRef.current.has(b.id)) continue;
        const entry = cachedEntries.get(b.id);
        if (!entry) continue;
        const inMem = scopeChanged ? [] : msgsMapRef?.current[b.id] || [];
        const { messages: merged, dirty } = mergeCachedWithInMemory(entry.messages, inMem);
        merged.forEach((m) => {
          if (m.id) seenIdsRef.current.add(m.id);
        });
        hydratedBotsRef.current.add(b.id);
        const nextEtag = dirty ? '' : entry.etag || '';
        if (nextEtag) etagMapRef.current.set(b.id, nextEtag);
        else etagMapRef.current.delete(b.id);
        hydratedMsgs[b.id] = merged;
        const prevMsg = pickLastPreviewMessage(merged);
        if (prevMsg) hydratedLast[b.id] = prevMsg;
        if (dirty) dirtyPersist.push({ botId: b.id, messages: merged });
      }
      if (Object.keys(hydratedMsgs).length > 0) {
        setMsgsMap((prev) => {
          const next = { ...prev };
          let changed = false;
          for (const [bid, merged] of Object.entries(hydratedMsgs)) {
            const cur = prev[bid] || [];
            const reconciled = cur.length > 0 ? mergeCachedWithInMemory(merged, cur).messages : merged;
            if (!areMessageListsEquivalent(cur, reconciled) || !(bid in prev)) {
              next[bid] = reconciled;
              changed = true;
            }
          }
          return changed ? next : prev;
        });
        if (msgsMapRef) {
          msgsMapRef.current = { ...msgsMapRef.current, ...hydratedMsgs };
        }
      }
      if (Object.keys(hydratedLast).length > 0) {
        setLastMap((prev) => {
          const next = { ...prev };
          let changed = false;
          for (const [bid, m] of Object.entries(hydratedLast)) {
            if (!next[bid]) {
              next[bid] = m;
              changed = true;
            }
          }
          return changed ? next : prev;
        });
        if (lastMapRef) {
          lastMapRef.current = { ...hydratedLast, ...lastMapRef.current };
        }
      }
      for (const item of dirtyPersist) {
        persistBotCacheImmediate(item.botId, item.messages, '');
      }
    }
    void chatHistoryCache.pruneScope(nextScope, validBotIds);

    setBots(list);
    if (previewsIncluded) {
      const nextPreviews: Record<string, ChatMessage> = {};
      for (const b of list) {
        if (b.lastMessage) {
          nextPreviews[b.id] = b.lastMessage;
        }
      }
      if (Object.keys(nextPreviews).length > 0) {
        setLastMap((prev) => {
          let changed = false;
          const next = { ...prev };
          for (const [bid, m] of Object.entries(nextPreviews)) {
            const cur = prev[bid];
            if (cur?.createdAt && m.createdAt && cur.createdAt > m.createdAt) continue;
            if (cur && cur.id === m.id && cur.text === m.text && cur.createdAt === m.createdAt) continue;
            next[bid] = m;
            changed = true;
          }
          if (changed && lastMapRef) {
            lastMapRef.current = next;
          }
          return changed ? next : prev;
        });
      }
    }
    writeCachedBotsSnapshot(list, lastMapRef?.current || {});
    setLiveTurnMap?.((prev) => hydrateLiveTurnsFromBots(prev, list));
    setToolMap((prev) => {
      let changed = false;
      const next = { ...prev };
      for (const b of list) {
        if (!b.busy || b.compacting) {
          if (b.id in next) {
            delete next[b.id];
            changed = true;
          }
        } else if (b.liveTurn?.lastTool && next[b.id] !== b.liveTurn.lastTool) {
          next[b.id] = b.liveTurn.lastTool;
          changed = true;
        }
      }
      for (const bid of Object.keys(next)) {
        if (!validBotIds.has(bid)) {
          delete next[bid];
          changed = true;
        }
      }
      return changed ? next : prev;
    });
    let requestedBot: string | null = null;
    try {
      requestedBot = new URLSearchParams(window.location.search).get('bot')?.trim() || null;
    } catch {}
    let saved: string | null = null;
    try {
      saved = localStorage.getItem('bothub.active');
    } catch {}
    let nextActive = activeBotIdRef.current;
    if (!list.some((b) => b.id === nextActive)) {
      if (requestedBot && list.some((b) => b.id === requestedBot)) {
        nextActive = requestedBot;
      } else {
        nextActive = list.some((b) => b.id === saved) ? saved : list[0]?.id || null;
      }
      setActiveBotId(nextActive);
    }
      if (nextActive) {
      await Promise.all([
        loadMessages(nextActive, true, { force: true }),
        loadBotTasks(nextActive, { force: true }),
        loadBotRipples(nextActive, { force: true }),
      ]);
    }
    await Promise.all(
      list
        .filter((b) => b.id !== nextActive)
        .map(async (b) => {
          const previewSeq = (previewLoadSeqRef.current[b.id] || 0) + 1;
          previewLoadSeqRef.current[b.id] = previewSeq;
          const activeMsgSeqAtStart = msgLoadSeqRef.current[b.id] || 0;
          const preFetchLastId = lastMapRef?.current[b.id]?.id || '';
          const fetchStartUpdateSeq = msgUpdateSeqRef.current;
          await Promise.all([
            previewsIncluded
              ? Promise.resolve()
              : (async () => {
                  try {
                    const d = await api<{ messages?: ChatMessage[] }>(
                      `/api/bots/${encodeURIComponent(b.id)}/messages?limit=10`
                    );
                    if (
                      previewLoadSeqRef.current[b.id] !== previewSeq ||
                      (msgLoadSeqRef.current[b.id] || 0) !== activeMsgSeqAtStart
                    ) {
                      return;
                    }
                    const items = d.messages || [];
                    items.forEach((item) => {
                      if (item.id) seenIdsRef.current.add(item.id);
                    });
                    if (items.length < 10 && !hydratedBotsRef.current.has(b.id)) {
                      const inMem = msgsMapRef?.current[b.id] || [];
                      const { messages: merged } = mergeCachedWithInMemory(items, inMem);
                      hydratedBotsRef.current.add(b.id);
                      setMsgsMap((prev) => {
                        const cur = prev[b.id] || [];
                        const reconciled = mergeCachedWithInMemory(items, cur).messages;
                        if (areMessageListsEquivalent(cur, reconciled) && b.id in prev) return prev;
                        return { ...prev, [b.id]: reconciled };
                      });
                      persistBotCacheImmediate(b.id, merged, '');
                    }
                    const m = pickLastPreviewMessage(items);
                    setLastMap((prev) => {
                      const cur = prev[b.id];
                      if (!m) {
                        if (!cur) return prev;
                        if (cur.id && cur.id !== preFetchLastId) return prev;
                        const copy = { ...prev };
                        delete copy[b.id];
                        return copy;
                      }
                      if (cur?.id && cur.id !== preFetchLastId && !items.some((item) => item.id === cur.id)) {
                        return prev;
                      }
                      if (
                        cur?.id &&
                        cur.id === m.id &&
                        (msgUpdatedVerRef.current.get(cur.id) ?? 0) > fetchStartUpdateSeq
                      ) {
                        return prev;
                      }
                      if (isAgentReplyShadowedByAssistant(m, { currentLast: cur })) {
                        return prev;
                      }
                      if (cur && cur.id === m.id && cur.text === m.text && cur.createdAt === m.createdAt) {
                        return prev;
                      }
                      return { ...prev, [b.id]: m };
                    });
                  } catch {}
                })(),
            loadBotTasks(b.id, { force: true }),
            loadBotRipples(b.id, { force: true }),
          ]);
        })
    );
  }, [
    activeBotIdRef,
    clearAllPersistTimers,
    lastMapRef,
    loadBotRipples,
    loadBotTasks,
    loadMessages,
    msgsMapRef,
    persistBotCacheImmediate,
    seenIdsRef,
    setActiveBotId,
    setBots,
    setLastMap,
    setMsgsMap,
    setServerInfo,
  ]);

  const loadSettings = useCallback(async (fresh = false) => {
    const s = await api<SettingsData>(fresh ? '/api/settings?fresh=1' : '/api/settings');
    setSettings(s);
    return s;
  }, []);

  const loadModels = useCallback(async (harness: string, force = false): Promise<string[]> => {
    if (!harness) return [];
    const existing = modelsRef.current[harness];
    if (!force && existing && existing.length > 0) return existing;
    const inflight = modelsInFlightRef.current[harness];
    if (!force && inflight) {
      return inflight;
    }
    const req = api<{ models?: string[]; modelNames?: Record<string, string> }>(
      `/api/models?harness=${encodeURIComponent(harness)}`
    )
      .then((d) => {
        const list = d.models || [];
        if (list.length > 0 || force || modelsRef.current[harness] === undefined) {
          modelsRef.current = { ...modelsRef.current, [harness]: list };
          setModelsMap(modelsRef.current);
        }
        if (d.modelNames && Object.keys(d.modelNames).length > 0) {
          modelNamesRef.current = { ...modelNamesRef.current, [harness]: d.modelNames };
          setModelNamesMap(modelNamesRef.current);
        } else if (force && modelNamesRef.current[harness]) {
          const next = { ...modelNamesRef.current };
          delete next[harness];
          modelNamesRef.current = next;
          setModelNamesMap(next);
        }
        return modelsRef.current[harness] || list;
      })
      .catch(() => modelsRef.current[harness] || [])
      .finally(() => {
        if (modelsInFlightRef.current[harness] === req) {
          delete modelsInFlightRef.current[harness];
        }
      });
    modelsInFlightRef.current[harness] = req;
    return req;
  }, []);

  const resetModels = useCallback(() => {
    modelsRef.current = {};
    modelNamesRef.current = {};
    modelsInFlightRef.current = {};
    setModelsMap({});
    setModelNamesMap({});
  }, []);

  const refreshTakeovers = useCallback(async () => {
    try {
      const d = await api<{ items?: TakeoverRequest[] }>('/api/desktop/takeovers');
      setTakeovers(d.items || []);
    } catch {}
  }, []);

  const applyActiveDesktopTarget = useCallback(
    (next: ActiveDesktopTarget, notifyFallback = false) => {
      const prev = activeDeskTargetRef.current;
      const normalized: ActiveDesktopTarget = {
        target: next?.target || 'local',
        name: next?.name,
        temporary: !!next?.temporary,
        expiresAt: next?.expiresAt,
      };
      setActiveDeskTarget(normalized);
      if (!activeBotDesktopTargetRef.current) {
        setDeskTarget(normalized.target);
      }
      if (notifyFallback && prev.temporary && !normalized.temporary && normalized.target === 'local') {
        showToast(t('deskTargetFallback'));
      }
    },
    [showToast, t]
  );

  const refreshActiveDesktopTarget = useCallback(async () => {
    try {
      const d = await api<{ targets?: DesktopTarget[]; activeTarget?: ActiveDesktopTarget }>('/api/desktop/targets');
      if (Array.isArray(d.targets)) {
        setDesktopTargets?.(d.targets);
      }
      if (d.activeTarget) {
        applyActiveDesktopTarget(d.activeTarget);
      }
    } catch {}
  }, [applyActiveDesktopTarget, setDesktopTargets]);

  const selectDesktopTarget = useCallback(
    async (nextTarget: string) => {
      const want = nextTarget || 'local';
      setDeskTarget(want);
      try {
        const res = await api<{ activeTarget?: ActiveDesktopTarget }>('/api/desktop/target', {
          method: 'PUT',
          body: { target: want },
        });
        if (res.activeTarget) {
          applyActiveDesktopTarget(res.activeTarget);
          if (res.activeTarget.temporary) {
            showToast(t('deskTargetSwitched', { name: res.activeTarget.name || res.activeTarget.target }));
          } else {
            showToast(t('deskTargetFallback'));
          }
        }
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message);
      }
    },
    [applyActiveDesktopTarget, showToast, t]
  );

  const refreshQuestions = useCallback(async () => {
    try {
      const d = await api<{ items?: PendingQuestion[] }>('/api/questions');
      setQuestions(d.items || []);
    } catch {}
  }, []);

  const refreshApprovals = useCallback(async () => {
    try {
      const d = await api<{ items?: PendingApproval[] }>('/api/approvals');
      setApprovals(d.items || []);
    } catch {}
  }, []);

  const refreshSecrets = useCallback(async () => {
    try {
      const d = await api<{ items?: PendingSecretRequest[] }>('/api/secrets');
      setSecrets(d.items || []);
    } catch {}
  }, []);

  const removeBotLocally = useCallback(
    (id: string) => {
      const remaining = (botsRef?.current || []).filter((b) => b.id !== id);
      const removedTaskIds = new Set((tasksMapRef?.current[id] || []).map((task) => task.id));

      setBots((prev) => prev.filter((b) => b.id !== id));

      if (panelDetailRef.current?.id === id && panelOpenRef.current) {
        setPanelOpen(false);
      }
      if (activeBotIdRef.current === id) {
        const nextActive = remaining[0]?.id || null;
        setActiveBotId(nextActive);
        try {
          if (nextActive) localStorage.setItem('bothub.active', nextActive);
          else localStorage.removeItem('bothub.active');
        } catch {}
        if (nextActive) void loadMessages(nextActive, true);
      }

      clearPersistTimer(id);
      hydratedBotsRef.current.delete(id);
      syncedBotsRef.current.delete(id);
      syncedTasksBotsRef.current.delete(id);
      syncedRipplesBotsRef.current.delete(id);
      etagMapRef.current.delete(id);
      if (cacheScopeRef.current) {
        void chatHistoryCache.deleteBot(cacheScopeRef.current, id);
      }

      setMsgsMap((prev) => {
        if (!(id in prev)) return prev;
        const copy = { ...prev };
        delete copy[id];
        return copy;
      });
      setLastMap((prev) => {
        if (!(id in prev)) return prev;
        const copy = { ...prev };
        delete copy[id];
        return copy;
      });
      setUnreadMap((prev) => {
        if (!(id in prev)) return prev;
        const copy = { ...prev };
        delete copy[id];
        return copy;
      });
      setToolMap((prev) => {
        if (!(id in prev)) return prev;
        const copy = { ...prev };
        delete copy[id];
        return copy;
      });
      setLiveTurnMap?.((prev) => clearLiveTurn(prev, id));
      setTasksMap((prev) => {
        if (!(id in prev)) return prev;
        const copy = { ...prev };
        delete copy[id];
        return copy;
      });
      setRipplesMap((prev) => {
        if (!(id in prev)) return prev;
        const copy = { ...prev };
        delete copy[id];
        return copy;
      });
      setBotStages?.((prev) => {
        if (!(id in prev)) return prev;
        const copy = { ...prev };
        delete copy[id];
        return copy;
      });
      if (removedTaskIds.size > 0) {
        setTaskChunksMap?.((prev) => {
          let changed = false;
          const copy = { ...prev };
          for (const tid of removedTaskIds) {
            if (tid in copy) {
              delete copy[tid];
              changed = true;
            }
          }
          return changed ? copy : prev;
        });
        setTaskToolMap?.((prev) => {
          let changed = false;
          const copy = { ...prev };
          for (const tid of removedTaskIds) {
            if (tid in copy) {
              delete copy[tid];
              changed = true;
            }
          }
          return changed ? copy : prev;
        });
        setTaskEventSeqMap?.((prev) => {
          let changed = false;
          const copy = { ...prev };
          for (const tid of removedTaskIds) {
            if (tid in copy) {
              delete copy[tid];
              changed = true;
            }
          }
          return changed ? copy : prev;
        });
        setTaskLiveEventsMap?.((prev) => {
          let changed = false;
          const copy = { ...prev };
          for (const tid of removedTaskIds) {
            if (tid in copy) {
              delete copy[tid];
              changed = true;
            }
          }
          return changed ? copy : prev;
        });
      }
    },
    [clearPersistTimer, loadMessages]
  );


  return {
    loadMessages,
    messageSyncSeqMap,
    loadingMessagesMap,
    markMessageUpdated,
    onBotMessagesMutated,
    invalidateSyncedBots,
    loadBotTasks,
    loadBotRipples,
    loadBots,
    loadSettings,
    loadModels,
    resetModels,
    refreshNodes,
    refreshTakeovers,
    applyActiveDesktopTarget,
    refreshActiveDesktopTarget,
    selectDesktopTarget,
    refreshQuestions,
    refreshApprovals,
    refreshSecrets,
    removeBotLocally,
  };
}
