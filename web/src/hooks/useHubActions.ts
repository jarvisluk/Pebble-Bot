import { useCallback, useRef } from 'react'; import type React from 'react'; import type { BotDetail, BotPermissionModeValue, BotStatus, ChatMessage, LocalizedNotice, MessageReplyTo, PendingApproval, PendingAttachment, PendingForward, PendingQuestion, PendingSecretRequest, SecretRespondPayload, TakeoverRequest } from '../types'; import { api, APIError, formatSendError, SEND_MESSAGE_TIMEOUT_MS, sendBotMessage, uploadBotAttachment, type ForwardBotMessageResponse, type SendBotMessageResponse } from '../lib/api'; import { forwardBotMessage, forwardBotMessages } from '../lib/apiExtra'; import { buildOutboxAttachments, chatOutboxStore, classifySendResponse, generateClientMsgId, isAcceptedOutboxStatus, localOutboxMessageId, type BotOutboxItem } from '../lib/chatOutbox';
export interface UseHubActionsOpts {
  t: (k: string, vars?: Record<string, string | number>) => string; showToast: (msg: string) => void; activeBotId: string | null; bots?: BotStatus[]; activeBotIdRef: React.MutableRefObject<string | null>; deskOpenRef: React.MutableRefObject<boolean>; viewRef: React.MutableRefObject<'chat' | 'settings'>; settingsDirtyRef: React.MutableRefObject<boolean>; botInfoOpenRef: React.MutableRefObject<boolean>; botInfoDirtyRef: React.MutableRefObject<boolean>; panelDetailRef: React.MutableRefObject<BotDetail | null>; inputRef: React.RefObject<HTMLTextAreaElement | null>; serverSupportsReadSyncRef?: React.MutableRefObject<boolean>; onBeforeSelectBot?: (id: string) => void; closeAllOverlays: () => void; confirmLeaveSettingsThen: (proceed: () => void, isTabSwitch?: boolean) => void; confirmLeaveBotInfoThen: (proceed: () => void) => void; loadMessages: (id: string, initial?: boolean, opts?: { force?: boolean; }) => Promise<void>; loadBotTasks: (id: string) => Promise<void>; loadBotRipples: (id: string) => Promise<void>; loadBots: () => Promise<void>; loadSettings?: () => Promise<unknown>; refreshApprovals: () => Promise<void>; refreshQuestions: () => Promise<void>; refreshSecrets: () => Promise<void>; setActiveBotId: React.Dispatch<React.SetStateAction<string | null>>; setUnreadMap: React.Dispatch<React.SetStateAction<Record<string, number>>>;
  setView: React.Dispatch<React.SetStateAction<'chat' | 'settings'>>; setBotInfoOpen: React.Dispatch<React.SetStateAction<boolean>>; setPanelDetail: React.Dispatch<React.SetStateAction<BotDetail | null>>; setPanelOpen: React.Dispatch<React.SetStateAction<boolean>>; setTakeovers: React.Dispatch<React.SetStateAction<TakeoverRequest[]>>; setApprovals: React.Dispatch<React.SetStateAction<PendingApproval[]>>; setBots: React.Dispatch<React.SetStateAction<BotStatus[]>>; setQuestions: React.Dispatch<React.SetStateAction<PendingQuestion[]>>; setSecrets: React.Dispatch<React.SetStateAction<PendingSecretRequest[]>>; setMsgsMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage[]>>>;
}
const EMPTY_BOTS: BotStatus[] = [];
export function useHubActions(opts: UseHubActionsOpts) {
  const { t, showToast, bots = EMPTY_BOTS, activeBotIdRef, deskOpenRef, viewRef, settingsDirtyRef, botInfoOpenRef, botInfoDirtyRef, panelDetailRef, inputRef, serverSupportsReadSyncRef, onBeforeSelectBot, closeAllOverlays, confirmLeaveSettingsThen, confirmLeaveBotInfoThen, loadMessages, loadBotTasks, loadBotRipples, loadBots, loadSettings, refreshApprovals, refreshQuestions, refreshSecrets, setActiveBotId, setUnreadMap, setView, setBotInfoOpen, setPanelDetail, setPanelOpen, setTakeovers, setApprovals, setBots, setQuestions, setSecrets, setMsgsMap } = opts; const panelLoadSeqRef = useRef(0); const localMsgSeqRef = useRef(0); const sendingClientMsgIdsRef = useRef<Set<string>>(new Set()); const botsRef = useRef(bots); botsRef.current = bots;
  const selectBot = useCallback(async (id: string, selectOpts?: { skipLoadMessages?: boolean; }) => { const go = async () => { onBeforeSelectBot?.(id); setActiveBotId(id); if (!serverSupportsReadSyncRef?.current) { setUnreadMap((prev) => (prev[id] ? { ...prev, [id]: 0 } : prev)); } try { localStorage.setItem('bothub.active', id); } catch {} closeAllOverlays(); setBotInfoOpen(false); if (viewRef.current === 'settings') setView('chat'); await Promise.all([selectOpts?.skipLoadMessages ? Promise.resolve() : loadMessages(id, true), loadBotTasks(id), loadBotRipples(id)]); if (!deskOpenRef.current && activeBotIdRef.current === id && matchMedia('(min-width: 821px)').matches) { inputRef.current?.focus(); } }; if (viewRef.current === 'settings' && settingsDirtyRef.current) { confirmLeaveSettingsThen(() => void go(), false); return; } if (botInfoOpenRef.current && botInfoDirtyRef.current) { confirmLeaveBotInfoThen(() => void go()); return; } await go(); }, [activeBotIdRef, botInfoDirtyRef, botInfoOpenRef, closeAllOverlays, confirmLeaveBotInfoThen, confirmLeaveSettingsThen, deskOpenRef, inputRef, loadBotRipples, loadBotTasks, loadMessages, onBeforeSelectBot, serverSupportsReadSyncRef, setActiveBotId, setBotInfoOpen, setUnreadMap, setView, settingsDirtyRef, viewRef]);
  const fetchBotDetail = useCallback(async (targetId: string) => { const seq = ++panelLoadSeqRef.current; if (panelDetailRef.current?.id !== targetId) { const cached = botsRef.current.find((b) => b.id === targetId); if (cached) { setPanelDetail({ ...cached, instructions: '' } as BotDetail); } } try { const d = await api<BotDetail>(`/api/bots/${encodeURIComponent(targetId)}`); if (panelLoadSeqRef.current !== seq) return; setPanelDetail(d); } catch (e) { if (panelLoadSeqRef.current !== seq) return; if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message); } }, [panelDetailRef, setPanelDetail, showToast]);
  const openPanel = useCallback(async (botId?: string) => { const targetId = botId || activeBotIdRef.current; if (!targetId) return; setPanelOpen(true); await fetchBotDetail(targetId); }, [activeBotIdRef, fetchBotDetail, setPanelOpen]);
  const openBotInfo = useCallback(async (botId?: string) => { const targetId = botId || activeBotIdRef.current; if (!targetId) return; setPanelOpen(false); setBotInfoOpen(true); await fetchBotDetail(targetId); }, [activeBotIdRef, fetchBotDetail, setBotInfoOpen, setPanelOpen]);
  const handleResolveTakeover = useCallback(async (to: TakeoverRequest, opts?: { cancelled?: boolean }) => { const cancelled = Boolean(opts?.cancelled); let prevItems: TakeoverRequest[] | null = null; setTakeovers((prev) => { prevItems = prev; return prev.filter((item) => item.id !== to.id); }); try { const body = cancelled ? { id: to.id, cancelled: true, action: 'dismiss' } : { id: to.id, note: t('takeoverDoneNote') }; const res = await api<{ items?: TakeoverRequest[]; }>('/api/desktop/takeover/resolve', { method: 'POST', body }); setTakeovers(res.items || []); showToast(cancelled ? t('takeoverDismissed') : t('resumedAI')); } catch (e) { if (prevItems !== null) setTakeovers(prevItems); if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message); } }, [setTakeovers, showToast, t]); const handleReplyApproval = useCallback(async (id: string, decision: 'allow_once' | 'allow_always' | 'reject', optionId?: string, reason?: string) => { setApprovals((prev) => prev.filter((item) => item.id !== id)); try { const res = await api<{ items?: PendingApproval[]; }>(`/api/approvals/${encodeURIComponent(id)}/reply`, { method: 'POST', body: { decision, optionId, reason } }); setApprovals(res.items || []); } catch (e) { await refreshApprovals(); if (e instanceof Error && e.message !== 'unauthorized') { showToast(e.message); throw e; } } }, [refreshApprovals, setApprovals, showToast]);
  const handleRespondCard = useCallback(async (cardId: string, actionId: string, selectedOption?: string, values?: Record<string, unknown>, itemId?: string): Promise<void> => { try { const body: Record<string, unknown> = { actionId }; if (itemId !== undefined && itemId !== '') body.itemId = itemId; if (selectedOption !== undefined) body.selectedOption = selectedOption; if (values !== undefined) body.values = values; const res = await api<{ message?: ChatMessage; mutatedBots?: boolean; mutatedSettings?: boolean; }>(`/api/cards/${encodeURIComponent(cardId)}/respond`, { method: 'POST', body }); if (res.message?.botId) { const updated = res.message; setMsgsMap((prev) => { const list = prev[updated.botId]; if (!list) return prev; return { ...prev, [updated.botId]: list.map((m) => (m.id === updated.id ? updated : m)) }; }); } const hasMutationHints = res.mutatedBots !== undefined || res.mutatedSettings !== undefined; if (!hasMutationHints || res.mutatedBots) void loadBots(); if (!hasMutationHints || res.mutatedSettings) void loadSettings?.(); } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') { showToast(e.message); } throw e; } }, [loadBots, loadSettings, setMsgsMap, showToast]);
  const handleSelectNextStep = useCallback(async (messageId: string, optionId: string): Promise<boolean> => { try { const res = await api<{ message?: ChatMessage; }>(`/api/messages/${encodeURIComponent(messageId)}/next-step`, { method: 'POST', body: { optionId, source: 'web' } }); if (res.message?.botId) { const updated = res.message; setMsgsMap((prev) => { const list = prev[updated.botId]; if (!list) return prev; return { ...prev, [updated.botId]: list.map((m) => (m.id === updated.id ? updated : m)) }; }); } return true; } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') { const targetBotId = activeBotIdRef.current; if (targetBotId) { const seq = ++localMsgSeqRef.current; const msg: ChatMessage = { id: `error_${Date.now()}_${seq}`, botId: targetBotId, role: 'system', from: 'error', text: e.message, createdAt: new Date().toISOString() }; setMsgsMap((prev) => ({ ...prev, [targetBotId]: [...(prev[targetBotId] || []), msg] })); } else { showToast(e.message); } } return false; } }, [activeBotIdRef, setMsgsMap, showToast]);
  const handleUpdateBotRuntime = useCallback(async (botId: string, patch: { harness?: string; model?: string; modelOptions?: Record<string, string>; permissionMode?: BotPermissionModeValue; workspaceSandbox?: boolean; }): Promise<boolean> => { try { if (Object.keys(patch).length > 0) { const st = await api<BotStatus>(`/api/bots/${encodeURIComponent(botId)}`, { method: 'PATCH', body: patch }); setBots((prev) => prev.map((b) => (b.id === st.id ? { ...b, ...st } : b))); if (panelDetailRef.current?.id === st.id) { setPanelDetail((prev) => (prev ? { ...prev, ...st } : prev)); } } return true; } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message); return false; } }, [panelDetailRef, setBots, setPanelDetail, showToast]); const handleChangePermissionMode = useCallback(async (botId: string, mode: BotPermissionModeValue) => { await handleUpdateBotRuntime(botId, { permissionMode: mode }); }, [handleUpdateBotRuntime]);
  const handleReplyQuestion = useCallback(async (id: string, answers: Record<string, unknown>, cancelled: boolean) => { setQuestions((prev) => prev.filter((item) => item.id !== id)); try { const res = await api<{ items?: PendingQuestion[]; }>(`/api/questions/${encodeURIComponent(id)}/reply`, { method: 'POST', body: { answers, cancelled } }); setQuestions(res.items || []); } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message); await refreshQuestions(); } }, [refreshQuestions, setQuestions, showToast]); const handleRespondSecret = useCallback(async (id: string, payload: SecretRespondPayload) => { if (payload.action === 'decline' || payload.action === 'takeover') { setSecrets((prev) => prev.filter((item) => item.id !== id)); } try { const res = await api<{ items?: PendingSecretRequest[]; }>(`/api/secrets/${encodeURIComponent(id)}/respond`, { method: 'POST', body: payload }); setSecrets(res.items || []); } catch (e) { if (!(e instanceof APIError && e.code === 'vault_duplicate_detected')) { await refreshSecrets(); } throw e; } }, [refreshSecrets, setSecrets]);
  const executeBotOutboxItem = useCallback(
    async (item: BotOutboxItem): Promise<boolean> => {
      const { botId, clientMsgId } = item;
      if (!botId || !clientMsgId) return false;
      if (sendingClientMsgIdsRef.current.has(clientMsgId)) return false;
      sendingClientMsgIdsRef.current.add(clientMsgId);
      const pushLocal = (from: string, msgText: string, notice?: LocalizedNotice) => {
        const seq = ++localMsgSeqRef.current;
        const msg: ChatMessage = { id: `${from}_${Date.now()}_${seq}`, botId, role: 'system', from, text: msgText, notice, createdAt: new Date().toISOString() };
        setMsgsMap((prev) => ({ ...prev, [botId]: [...(prev[botId] || []), msg] }));
      };
      let latestItem = chatOutboxStore.updateBotItem(botId, clientMsgId, { sendStatus: 'sending', sendError: undefined }) || {
        ...item,
        sendStatus: 'sending' as const,
        sendError: undefined,
      };
      try {
        const data = await chatOutboxStore.sendWithAttachmentRetry<SendBotMessageResponse | ForwardBotMessageResponse>({
          botId,
          mediaIds: latestItem.mediaIds,
          attachments: latestItem.attachments,
          send: (mediaIds) =>
            latestItem.forward
              ? (latestItem.forward.merged || (latestItem.forward.messageIds && latestItem.forward.messageIds.length > 0)
                  ? forwardBotMessages(
                      latestItem.forward.sourceBotId,
                      latestItem.forward.messageIds && latestItem.forward.messageIds.length > 0
                        ? latestItem.forward.messageIds
                        : [latestItem.forward.messageId],
                      {
                        targetBotId: botId,
                        note: latestItem.text || undefined,
                        mediaIds,
                        source: 'web',
                        async: true,
                        mode: latestItem.mode,
                        clientMsgId,
                      },
                      { timeoutMs: SEND_MESSAGE_TIMEOUT_MS }
                    )
                  : forwardBotMessage(
                      latestItem.forward.sourceBotId,
                      latestItem.forward.messageId,
                      {
                        targetBotId: botId,
                        note: latestItem.text || undefined,
                        mediaIds,
                        source: 'web',
                        async: true,
                        mode: latestItem.mode,
                        clientMsgId,
                      },
                      { timeoutMs: SEND_MESSAGE_TIMEOUT_MS }
                    ))
              : sendBotMessage(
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
            latestItem = updated || { ...latestItem, mediaIds: newMediaIds, attachments: newAttachments };
          },
        });
        if (data.appliedMode === 'queued_front') {
          showToast(t('queueDegradedHint'));
        }
        const { isQueued, isInstantCommand, queueItemId, serverMsgId } = classifySendResponse(data);
        if (isInstantCommand) {
          chatOutboxStore.removeBotItem(botId, clientMsgId);
          if ((/^\/(bots|status|reset|clear|mode|project)$/.test(latestItem.text) || /^\/(mode|project)\s+/.test(latestItem.text)) && 'text' in data && data.text) {
            pushLocal('command', data.text, 'notice' in data ? data.notice : undefined);
          }
          if (latestItem.text === '/reset' || latestItem.text === '/clear' || latestItem.text === '/mode' || /^\/mode\s+/.test(latestItem.text) || latestItem.text === '/project' || /^\/project\s+/.test(latestItem.text)) {
            void loadBots();
          }
          return true;
        }
        // Durable-Only Retirement: NEVER destroy the in-memory outbox entry on HTTP 202.
        // Advance monotonically to accepted_queued or accepted_durable_pending and wait for
        // the durable server message to arrive and retire it.
        if (isQueued) {
          chatOutboxStore.markBotItemAcceptedQueued(botId, clientMsgId, queueItemId, data.appliedMode);
          return true;
        }
        chatOutboxStore.markBotItemAcceptedDurablePending(botId, clientMsgId, serverMsgId);
        if (data.deduplicated || !serverMsgId) {
          window.setTimeout(() => {
            if (chatOutboxStore.getBotItem(botId, clientMsgId)) {
              void loadMessages(botId, false, { force: true }).catch(() => {});
            }
          }, data.deduplicated ? 200 : 1500);
        }
        return true;
      } catch (e) {
        const cur = chatOutboxStore.getBotItem(botId, clientMsgId);
        // If durable message already retired this entry or it was already accepted, never resurrect as failed.
        if (!cur || isAcceptedOutboxStatus(cur.sendStatus)) {
          return true;
        }
        const errMsg = formatSendError(e, t);
        chatOutboxStore.updateBotItem(botId, clientMsgId, { sendStatus: 'failed', sendError: errMsg });
        return false;
      } finally {
        sendingClientMsgIdsRef.current.delete(clientMsgId);
      }
    },
    [loadBots, loadMessages, setMsgsMap, showToast, t]
  );
  const handleSendMessage = useCallback(
    async (
      text: string, mediaIds?: string[], mode?: 'steer' | 'queue', replyTo?: MessageReplyTo | null, pendingAttachments?: PendingAttachment[], pendingForward?: PendingForward | null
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
        replyTo: pendingForward ? null : (replyTo ?? null),
        forward: pendingForward ?? null,
        createdAt: new Date().toISOString(),
        sendStatus: 'sending',
      };
      chatOutboxStore.upsertBotItem(item, filesByBlobKey, inFlightUploads);
      return executeBotOutboxItem(item);
    },
    [activeBotIdRef, executeBotOutboxItem]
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
        forward: msg.localRetryPayload?.forward ?? null,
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
