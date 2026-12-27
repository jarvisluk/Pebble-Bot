import { useCallback, useEffect, useRef } from 'react'; import type React from 'react'; import type { BotDetail, BotStatus, ChatMessage, MessageReplyTo, PendingApproval, PendingAttachment, PendingQuestion, PendingSecretRequest, PermissionMode, SecretRespondPayload, TakeoverRequest } from '../types'; import { api, SEND_MESSAGE_TIMEOUT_MS, sendBotMessage, uploadBotAttachment } from '../lib/api'; import { buildOutboxAttachments, chatOutboxStore, generateClientMsgId, localOutboxMessageId, mergeOutboxIntoMessages, outboxAttachmentsToMedia, outboxItemToChatMessage, type BotOutboxItem } from '../lib/chatOutbox'; import { isLegacyFallbackMatch, isLocalPlaceholderForClientMsgId, isSyntheticLocalMessage, removeLocalPlaceholderByClientMsgId } from '../lib/hubSync';
export interface UseHubActionsOpts {
  t: (k: string, vars?: Record<string, string | number>) => string; showToast: (msg: string) => void; activeBotId: string | null; bots?: BotStatus[]; activeBotIdRef: React.MutableRefObject<string | null>; deskOpenRef: React.MutableRefObject<boolean>; viewRef: React.MutableRefObject<'chat' | 'settings'>; settingsDirtyRef: React.MutableRefObject<boolean>; botInfoOpenRef: React.MutableRefObject<boolean>; botInfoDirtyRef: React.MutableRefObject<boolean>; panelDetailRef: React.MutableRefObject<BotDetail | null>; inputRef: React.RefObject<HTMLTextAreaElement | null>; closeAllOverlays: () => void; confirmLeaveSettingsThen: (proceed: () => void, isTabSwitch?: boolean) => void; confirmLeaveBotInfoThen: (proceed: () => void) => void; loadMessages: (id: string, initial?: boolean, opts?: { force?: boolean; }) => Promise<void>; loadBotTasks: (id: string) => Promise<void>; loadBotRipples: (id: string) => Promise<void>; loadBots: () => Promise<void>; loadSettings?: () => Promise<unknown>; refreshApprovals: () => Promise<void>; refreshQuestions: () => Promise<void>; refreshSecrets: () => Promise<void>; setActiveBotId: React.Dispatch<React.SetStateAction<string | null>>; setUnreadMap: React.Dispatch<React.SetStateAction<Record<string, number>>>;
  setView: React.Dispatch<React.SetStateAction<'chat' | 'settings'>>; setBotInfoOpen: React.Dispatch<React.SetStateAction<boolean>>; setPanelDetail: React.Dispatch<React.SetStateAction<BotDetail | null>>; setPanelOpen: React.Dispatch<React.SetStateAction<boolean>>; setTakeovers: React.Dispatch<React.SetStateAction<TakeoverRequest[]>>; setApprovals: React.Dispatch<React.SetStateAction<PendingApproval[]>>; setBots: React.Dispatch<React.SetStateAction<BotStatus[]>>; setQuestions: React.Dispatch<React.SetStateAction<PendingQuestion[]>>; setSecrets: React.Dispatch<React.SetStateAction<PendingSecretRequest[]>>; setMsgsMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage[]>>>;
}
const EMPTY_BOTS: BotStatus[] = [];
export function useHubActions(opts: UseHubActionsOpts) {
  const { t, showToast, bots = EMPTY_BOTS, activeBotIdRef, deskOpenRef, viewRef, settingsDirtyRef, botInfoOpenRef, botInfoDirtyRef, panelDetailRef, inputRef, closeAllOverlays, confirmLeaveSettingsThen, confirmLeaveBotInfoThen, loadMessages, loadBotTasks, loadBotRipples, loadBots, loadSettings, refreshApprovals, refreshQuestions, refreshSecrets, setActiveBotId, setUnreadMap, setView, setBotInfoOpen, setPanelDetail, setPanelOpen, setTakeovers, setApprovals, setBots, setQuestions, setSecrets, setMsgsMap } = opts; const panelLoadSeqRef = useRef(0); const localMsgSeqRef = useRef(0); const sendingClientMsgIdsRef = useRef<Set<string>>(new Set()); const botsRef = useRef(bots); botsRef.current = bots;
  useEffect(() => {
    return chatOutboxStore.subscribe('previews', () => {
      setMsgsMap((prev) => {
        let next: Record<string, ChatMessage[]> | null = null;
        for (const botId of chatOutboxStore.listBotIdsWithItems()) {
          const cur = prev[botId];
          if (!cur || cur.length === 0) continue;
          const merged = mergeOutboxIntoMessages(cur, chatOutboxStore.getBotItems(botId));
          if (merged !== cur) {
            if (!next) next = { ...prev };
            next[botId] = merged;
          }
        }
        return next ?? prev;
      });
    });
  }, [setMsgsMap]);
  const selectBot = useCallback(async (id: string) => { const go = async () => { setActiveBotId(id); setUnreadMap((prev) => (prev[id] ? { ...prev, [id]: 0 } : prev)); try { localStorage.setItem('bothub.active', id); } catch {} closeAllOverlays(); setBotInfoOpen(false); if (viewRef.current === 'settings') setView('chat'); await Promise.all([loadMessages(id, true), loadBotTasks(id), loadBotRipples(id)]); if (!deskOpenRef.current && activeBotIdRef.current === id && matchMedia('(min-width: 821px)').matches) { inputRef.current?.focus(); } }; if (viewRef.current === 'settings' && settingsDirtyRef.current) { confirmLeaveSettingsThen(() => void go(), false); return; } if (botInfoOpenRef.current && botInfoDirtyRef.current) { confirmLeaveBotInfoThen(() => void go()); return; } await go(); }, [activeBotIdRef, botInfoDirtyRef, botInfoOpenRef, closeAllOverlays, confirmLeaveBotInfoThen, confirmLeaveSettingsThen, deskOpenRef, inputRef, loadBotRipples, loadBotTasks, loadMessages, setActiveBotId, setBotInfoOpen, setUnreadMap, setView, settingsDirtyRef, viewRef]);
  const fetchBotDetail = useCallback(async (targetId: string) => { const seq = ++panelLoadSeqRef.current; if (panelDetailRef.current?.id !== targetId) { const cached = botsRef.current.find((b) => b.id === targetId); if (cached) { setPanelDetail({ ...cached, instructions: '' } as BotDetail); } } try { const d = await api<BotDetail>(`/api/bots/${encodeURIComponent(targetId)}`); if (panelLoadSeqRef.current !== seq) return; setPanelDetail(d); } catch (e) { if (panelLoadSeqRef.current !== seq) return; if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message); } }, [panelDetailRef, setPanelDetail, showToast]);
  const openPanel = useCallback(async (botId?: string) => { const targetId = botId || activeBotIdRef.current; if (!targetId) return; setPanelOpen(true); await fetchBotDetail(targetId); }, [activeBotIdRef, fetchBotDetail, setPanelOpen]);
  const openBotInfo = useCallback(async (botId?: string) => { const targetId = botId || activeBotIdRef.current; if (!targetId) return; setPanelOpen(false); setBotInfoOpen(true); await fetchBotDetail(targetId); }, [activeBotIdRef, fetchBotDetail, setBotInfoOpen, setPanelOpen]);
  const handleResolveTakeover = useCallback(async (to: TakeoverRequest, opts?: { cancelled?: boolean }) => { const cancelled = Boolean(opts?.cancelled); let prevItems: TakeoverRequest[] | null = null; setTakeovers((prev) => { prevItems = prev; return prev.filter((item) => item.id !== to.id); }); try { const body = cancelled ? { id: to.id, cancelled: true, action: 'dismiss' } : { id: to.id, note: t('takeoverDoneNote') }; const res = await api<{ items?: TakeoverRequest[]; }>('/api/desktop/takeover/resolve', { method: 'POST', body }); setTakeovers(res.items || []); showToast(cancelled ? t('takeoverDismissed') : t('resumedAI')); } catch (e) { if (prevItems !== null) setTakeovers(prevItems); if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message); } }, [setTakeovers, showToast, t]); const handleReplyApproval = useCallback(async (id: string, decision: 'allow_once' | 'allow_always' | 'reject', optionId?: string, reason?: string) => { setApprovals((prev) => prev.filter((item) => item.id !== id)); try { const res = await api<{ items?: PendingApproval[]; }>(`/api/approvals/${encodeURIComponent(id)}/reply`, { method: 'POST', body: { decision, optionId, reason } }); setApprovals(res.items || []); } catch (e) { await refreshApprovals(); if (e instanceof Error && e.message !== 'unauthorized') { showToast(e.message); throw e; } } }, [refreshApprovals, setApprovals, showToast]);
  const handleRespondCard = useCallback(async (cardId: string, actionId: string, selectedOption?: string, values?: Record<string, unknown>): Promise<void> => { try { const body: Record<string, unknown> = { actionId }; if (selectedOption !== undefined) body.selectedOption = selectedOption; if (values !== undefined) body.values = values; const res = await api<{ message?: ChatMessage; mutatedBots?: boolean; mutatedSettings?: boolean; }>(`/api/cards/${encodeURIComponent(cardId)}/respond`, { method: 'POST', body }); if (res.message?.botId) { const updated = res.message; setMsgsMap((prev) => { const list = prev[updated.botId]; if (!list) return prev; return { ...prev, [updated.botId]: list.map((m) => (m.id === updated.id ? updated : m)) }; }); } const hasMutationHints = res.mutatedBots !== undefined || res.mutatedSettings !== undefined; if (!hasMutationHints || res.mutatedBots) void loadBots(); if (!hasMutationHints || res.mutatedSettings) void loadSettings?.(); } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') { showToast(e.message); } throw e; } }, [loadBots, loadSettings, setMsgsMap, showToast]);
  const handleSelectNextStep = useCallback(async (messageId: string, optionId: string): Promise<boolean> => { try { const res = await api<{ message?: ChatMessage; }>(`/api/messages/${encodeURIComponent(messageId)}/next-step`, { method: 'POST', body: { optionId, source: 'web' } }); if (res.message?.botId) { const updated = res.message; setMsgsMap((prev) => { const list = prev[updated.botId]; if (!list) return prev; return { ...prev, [updated.botId]: list.map((m) => (m.id === updated.id ? updated : m)) }; }); } return true; } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') { const targetBotId = activeBotIdRef.current; if (targetBotId) { const seq = ++localMsgSeqRef.current; const msg: ChatMessage = { id: `error_${Date.now()}_${seq}`, botId: targetBotId, role: 'system', from: 'error', text: e.message, createdAt: new Date().toISOString() }; setMsgsMap((prev) => ({ ...prev, [targetBotId]: [...(prev[targetBotId] || []), msg] })); } else { showToast(e.message); } } return false; } }, [activeBotIdRef, setMsgsMap, showToast]);
  const handleUpdateBotRuntime = useCallback(async (botId: string, patch: { harness?: string; model?: string; modelOptions?: Record<string, string>; permissionMode?: PermissionMode; workspaceSandbox?: boolean; harnessAutoRotate?: Record<string, boolean>; }): Promise<boolean> => { try { const { harnessAutoRotate, ...botPatch } = patch; if (Object.keys(botPatch).length > 0) { const st = await api<BotStatus>(`/api/bots/${encodeURIComponent(botId)}`, { method: 'PATCH', body: botPatch }); setBots((prev) => prev.map((b) => (b.id === st.id ? { ...b, ...st } : b))); if (panelDetailRef.current?.id === st.id) { setPanelDetail((prev) => (prev ? { ...prev, ...st } : prev)); } } if (harnessAutoRotate !== undefined) { await api('/api/settings', { method: 'PUT', body: { sessionContext: { harnessAutoRotate } } }); await loadSettings?.(); } return true; } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message); return false; } }, [loadSettings, panelDetailRef, setBots, setPanelDetail, showToast]); const handleChangePermissionMode = useCallback(async (botId: string, mode: PermissionMode) => { await handleUpdateBotRuntime(botId, { permissionMode: mode }); }, [handleUpdateBotRuntime]);
  const handleReplyQuestion = useCallback(async (id: string, answers: Record<string, unknown>, cancelled: boolean) => { setQuestions((prev) => prev.filter((item) => item.id !== id)); try { const res = await api<{ items?: PendingQuestion[]; }>(`/api/questions/${encodeURIComponent(id)}/reply`, { method: 'POST', body: { answers, cancelled } }); setQuestions(res.items || []); } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message); await refreshQuestions(); } }, [refreshQuestions, setQuestions, showToast]); const handleRespondSecret = useCallback(async (id: string, payload: SecretRespondPayload) => { if (payload.action === 'decline' || payload.action === 'takeover') { setSecrets((prev) => prev.filter((item) => item.id !== id)); } try { const res = await api<{ items?: PendingSecretRequest[]; }>(`/api/secrets/${encodeURIComponent(id)}/respond`, { method: 'POST', body: payload }); setSecrets(res.items || []); } catch (e) { await refreshSecrets(); throw e; } }, [refreshSecrets, setSecrets]);
  const upsertLocalMsg = useCallback(
    (botId: string, localMsg: ChatMessage) => {
      const cmsgId = localMsg.clientMsgId || '';
      setMsgsMap((prev) => {
        const list = prev[botId] || [];
        let idx = -1;
        for (let i = list.length - 1; i >= 0; i -= 1) {
          if (list[i].id === localMsg.id || (cmsgId && isLocalPlaceholderForClientMsgId(list[i], cmsgId))) {
            idx = i;
            break;
          }
        }
        if (idx >= 0) {
          const copy = list.slice();
          copy[idx] = localMsg;
          return { ...prev, [botId]: copy };
        }
        return { ...prev, [botId]: [...list, localMsg] };
      });
    },
    [setMsgsMap]
  );
  const executeBotOutboxItem = useCallback(
    async (item: BotOutboxItem): Promise<boolean> => {
      const { botId, clientMsgId } = item;
      if (!botId || !clientMsgId) return false;
      if (sendingClientMsgIdsRef.current.has(clientMsgId)) return false;
      sendingClientMsgIdsRef.current.add(clientMsgId);
      const pushLocal = (from: string, msgText: string) => {
        const seq = ++localMsgSeqRef.current;
        const msg: ChatMessage = { id: `${from}_${Date.now()}_${seq}`, botId, role: 'system', from, text: msgText, createdAt: new Date().toISOString() };
        setMsgsMap((prev) => ({ ...prev, [botId]: [...(prev[botId] || []), msg] }));
      };
      let latestItem = chatOutboxStore.updateBotItem(botId, clientMsgId, { sendStatus: 'sending', sendError: undefined }) || {
        ...item,
        sendStatus: 'sending' as const,
        sendError: undefined,
      };
      upsertLocalMsg(botId, outboxItemToChatMessage(latestItem));
      try {
        const data = await chatOutboxStore.sendWithAttachmentRetry({
          botId,
          mediaIds: latestItem.mediaIds,
          attachments: latestItem.attachments,
          send: (mediaIds) =>
            sendBotMessage(
              botId,
              {
                message: latestItem.text,
                source: 'web',
                async: true,
                mediaIds,
                mode: latestItem.mode,
                replyTo: latestItem.replyTo,
                clientMsgId,
              },
              { timeoutMs: SEND_MESSAGE_TIMEOUT_MS }
            ),
          upload: (bid, file) => uploadBotAttachment(bid, file),
          onAttachmentsUpdated: (newMediaIds, newAttachments) => {
            const updated = chatOutboxStore.updateBotItem(botId, clientMsgId, {
              mediaIds: newMediaIds,
              attachments: newAttachments,
            });
            if (updated) {
              latestItem = updated;
              upsertLocalMsg(botId, outboxItemToChatMessage(updated));
            } else {
              latestItem = { ...latestItem, mediaIds: newMediaIds, attachments: newAttachments };
            }
          },
        });
        if (data.appliedMode === 'queued_front') {
          showToast(t('queueDegradedHint'));
        }
        const isQueued = data.appliedMode === 'queued' || data.appliedMode === 'queued_front';
        const isInstantSlash = !data.accepted && !data.appliedMode && !data.messageId;
        chatOutboxStore.removeBotItem(botId, clientMsgId);
        if (isQueued || isInstantSlash) {
          setMsgsMap((prev) => {
            const list = prev[botId];
            if (!list) return prev;
            const next = removeLocalPlaceholderByClientMsgId(list, clientMsgId);
            return next === list ? prev : { ...prev, [botId]: next };
          });
          if (isInstantSlash) {
            if ((/^\/(bots|status|reset|mode|project)$/.test(latestItem.text) || /^\/(mode|project)\s+/.test(latestItem.text)) && data.text) {
              pushLocal('command', data.text);
            }
            if (latestItem.text === '/reset' || latestItem.text === '/mode' || /^\/mode\s+/.test(latestItem.text) || latestItem.text === '/project' || /^\/project\s+/.test(latestItem.text)) {
              void loadBots();
            }
          }
        } else if (data.messageId) {
          const confirmedId = data.messageId;
          const serverMedia = outboxAttachmentsToMedia(latestItem.attachments, { preferServerUrl: true });
          const localSnapshot = outboxItemToChatMessage(latestItem);
          setMsgsMap((prev) => {
            const list = prev[botId];
            if (!list) return prev;
            const alreadyConfirmed = list.some(
              (m) =>
                !isSyntheticLocalMessage(m) &&
                (m.id === confirmedId || m.clientMsgId === clientMsgId || isLegacyFallbackMatch(localSnapshot, m))
            );
            if (alreadyConfirmed) {
              const next = removeLocalPlaceholderByClientMsgId(list, clientMsgId);
              return next === list ? prev : { ...prev, [botId]: next };
            }
            let changed = false;
            const next = list.map((m) => {
              if (!isLocalPlaceholderForClientMsgId(m, clientMsgId)) return m;
              changed = true;
              const upgraded: ChatMessage = { ...m, id: confirmedId, media: serverMedia ?? m.media };
              delete upgraded.sendStatus;
              delete upgraded.sendError;
              delete upgraded.localRetryPayload;
              return upgraded;
            });
            return changed ? { ...prev, [botId]: next } : prev;
          });
        } else {
          // Ultra-legacy server response with accepted:true and no messageId: remove if already matched,
          // otherwise trigger a safety refresh so the real server message replaces the local placeholder.
          const localSnapshot = outboxItemToChatMessage(latestItem);
          let needsRefresh = false;
          setMsgsMap((prev) => {
            const list = prev[botId];
            if (!list) return prev;
            const alreadyConfirmed = list.some(
              (m) =>
                !isSyntheticLocalMessage(m) &&
                (m.clientMsgId === clientMsgId || isLegacyFallbackMatch(localSnapshot, m))
            );
            if (alreadyConfirmed) {
              const next = removeLocalPlaceholderByClientMsgId(list, clientMsgId);
              return next === list ? prev : { ...prev, [botId]: next };
            }
            needsRefresh = list.some((m) => isLocalPlaceholderForClientMsgId(m, clientMsgId));
            return prev;
          });
          if (needsRefresh) {
            window.setTimeout(() => {
              void loadMessages(botId, false, { force: true }).catch(() => {});
            }, 1500);
          }
        }
        return true;
      } catch (e) {
        // If SSE or history sync already confirmed and cleared this outbox item while HTTP was in flight,
        // do NOT resurrect a duplicate failed bubble.
        if (!chatOutboxStore.getBotItem(botId, clientMsgId)) {
          return true;
        }
        const errMsg = e instanceof Error && e.message && e.message !== 'unauthorized' ? e.message : t('msgSendFailed');
        const failedItem = chatOutboxStore.updateBotItem(botId, clientMsgId, { sendStatus: 'failed', sendError: errMsg });
        if (failedItem) {
          upsertLocalMsg(botId, outboxItemToChatMessage(failedItem));
        }
        return false;
      } finally {
        sendingClientMsgIdsRef.current.delete(clientMsgId);
      }
    },
    [loadBots, loadMessages, setMsgsMap, showToast, t, upsertLocalMsg]
  );
  const handleSendMessage = useCallback(
    async (
      text: string, mediaIds?: string[], mode?: 'steer' | 'queue', replyTo?: MessageReplyTo | null, pendingAttachments?: PendingAttachment[]
    ): Promise<boolean> => {
      const targetBotId = activeBotIdRef.current;
      if (!targetBotId) return false;
      const clientMsgId = generateClientMsgId();
      const { attachments, mediaIds: resolvedMediaIds, filesByBlobKey, inFlightUploads } = buildOutboxAttachments(clientMsgId, mediaIds, pendingAttachments);
      const item: BotOutboxItem = {
        clientMsgId,
        id: localOutboxMessageId(clientMsgId),
        botId: targetBotId,
        text,
        mediaIds: resolvedMediaIds.length > 0 ? resolvedMediaIds : undefined,
        attachments: attachments.length > 0 ? attachments : undefined,
        mode,
        replyTo: replyTo ?? null,
        createdAt: new Date().toISOString(),
        sendStatus: 'sending',
      };
      chatOutboxStore.upsertBotItem(item, filesByBlobKey, inFlightUploads);
      upsertLocalMsg(targetBotId, outboxItemToChatMessage(item));
      return executeBotOutboxItem(item);
    },
    [activeBotIdRef, executeBotOutboxItem, upsertLocalMsg]
  );
  const handleRetryFailedMessage = useCallback(
    (msg: ChatMessage) => {
      const botId = msg.botId || activeBotIdRef.current;
      const clientMsgId = msg.clientMsgId || msg.localRetryPayload?.clientMsgId || '';
      if (!botId || !clientMsgId) return;
      const existing = chatOutboxStore.getBotItem(botId, clientMsgId);
      const item: BotOutboxItem = existing || {
        clientMsgId,
        id: msg.id || localOutboxMessageId(clientMsgId),
        botId,
        text: msg.localRetryPayload?.text ?? msg.text ?? '',
        mediaIds: msg.localRetryPayload?.mediaIds,
        attachments: msg.localRetryPayload?.attachments,
        mode: msg.localRetryPayload?.mode,
        replyTo: msg.localRetryPayload?.replyTo ?? msg.replyTo ?? null,
        createdAt: msg.createdAt || new Date().toISOString(),
        sendStatus: 'failed',
        sendError: msg.sendError,
      };
      if (!existing) {
        chatOutboxStore.upsertBotItem(item);
      }
      void executeBotOutboxItem(item);
    },
    [activeBotIdRef, executeBotOutboxItem]
  );
  const handleDeleteFailedMessage = useCallback(
    (msg: ChatMessage) => {
      const botId = msg.botId || activeBotIdRef.current;
      if (!botId) return;
      const clientMsgId = msg.clientMsgId || msg.localRetryPayload?.clientMsgId || '';
      if (clientMsgId) {
        chatOutboxStore.removeBotItem(botId, clientMsgId);
        setMsgsMap((prev) => {
          const list = prev[botId];
          if (!list) return prev;
          const next = removeLocalPlaceholderByClientMsgId(list, clientMsgId);
          return next === list ? prev : { ...prev, [botId]: next };
        });
        return;
      }
      if (msg.id) {
        setMsgsMap((prev) => {
          const list = prev[botId];
          if (!list) return prev;
          const next = list.filter((m) => m.id !== msg.id);
          return next.length === list.length ? prev : { ...prev, [botId]: next };
        });
      }
    },
    [activeBotIdRef, setMsgsMap]
  );
  const handleInterrupt = useCallback(async () => { const targetBotId = activeBotIdRef.current; if (!targetBotId) return; try { const r = await api<{ interrupted?: boolean; }>(`/api/bots/${encodeURIComponent(targetBotId)}/interrupt`, { method: 'POST' }); if (!r.interrupted) showToast(t('notRunning')); } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message); } }, [activeBotIdRef, showToast, t]); return { selectBot, openPanel, openBotInfo, fetchBotDetail, handleResolveTakeover, handleReplyApproval, handleRespondCard, handleSelectNextStep, handleUpdateBotRuntime, handleChangePermissionMode, handleReplyQuestion, handleRespondSecret, handleSendMessage, handleRetryFailedMessage, handleDeleteFailedMessage, handleInterrupt };
}
