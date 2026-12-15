import { useCallback, useRef } from 'react';
import type React from 'react';
import type {
  BotDetail,
  BotStatus,
  ChatMessage,
  MessageReplyTo,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  PermissionMode,
  SecretRespondPayload,
  TakeoverRequest,
} from '../types';
import { api } from '../lib/api';

export interface UseHubActionsOpts {
  t: (k: string, vars?: Record<string, string | number>) => string;
  showToast: (msg: string) => void;
  activeBotId: string | null;
  bots?: BotStatus[];
  activeBotIdRef: React.MutableRefObject<string | null>;
  deskOpenRef: React.MutableRefObject<boolean>;
  viewRef: React.MutableRefObject<'chat' | 'settings'>;
  settingsDirtyRef: React.MutableRefObject<boolean>;
  panelDetailRef: React.MutableRefObject<BotDetail | null>;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  closeAllOverlays: () => void;
  confirmLeaveSettingsThen: (proceed: () => void, isTabSwitch?: boolean) => void;
  loadMessages: (id: string, initial?: boolean, opts?: { force?: boolean }) => Promise<void>;
  loadBotTasks: (id: string) => Promise<void>;
  loadBotRipples: (id: string) => Promise<void>;
  loadBots: () => Promise<void>;
  loadSettings?: () => Promise<unknown>;
  refreshApprovals: () => Promise<void>;
  refreshQuestions: () => Promise<void>;
  refreshSecrets: () => Promise<void>;
  setActiveBotId: React.Dispatch<React.SetStateAction<string | null>>;
  setUnreadMap: React.Dispatch<React.SetStateAction<Record<string, number>>>;
  setView: React.Dispatch<React.SetStateAction<'chat' | 'settings'>>;
  setPanelDetail: React.Dispatch<React.SetStateAction<BotDetail | null>>;
  setPanelOpen: React.Dispatch<React.SetStateAction<boolean>>;
  setTakeovers: React.Dispatch<React.SetStateAction<TakeoverRequest[]>>;
  setApprovals: React.Dispatch<React.SetStateAction<PendingApproval[]>>;
  setBots: React.Dispatch<React.SetStateAction<BotStatus[]>>;
  setQuestions: React.Dispatch<React.SetStateAction<PendingQuestion[]>>;
  setSecrets: React.Dispatch<React.SetStateAction<PendingSecretRequest[]>>;
  setMsgsMap: React.Dispatch<React.SetStateAction<Record<string, ChatMessage[]>>>;
}

const EMPTY_BOTS: BotStatus[] = [];

export function useHubActions(opts: UseHubActionsOpts) {
  const {
    t,
    showToast,
    bots = EMPTY_BOTS,
    activeBotIdRef,
    deskOpenRef,
    viewRef,
    settingsDirtyRef,
    panelDetailRef,
    inputRef,
    closeAllOverlays,
    confirmLeaveSettingsThen,
    loadMessages,
    loadBotTasks,
    loadBotRipples,
    loadBots,
    loadSettings,
    refreshApprovals,
    refreshQuestions,
    refreshSecrets,
    setActiveBotId,
    setUnreadMap,
    setView,
    setPanelDetail,
    setPanelOpen,
    setTakeovers,
    setApprovals,
    setBots,
    setQuestions,
    setSecrets,
    setMsgsMap,
  } = opts;

  const panelLoadSeqRef = useRef(0);
  const localMsgSeqRef = useRef(0);
  const botsRef = useRef(bots);
  botsRef.current = bots;

  const selectBot = useCallback(
    async (id: string) => {
      const go = async () => {
        setActiveBotId(id);
        setUnreadMap((prev) => (prev[id] ? { ...prev, [id]: 0 } : prev));
        try {
          localStorage.setItem('bothub.active', id);
        } catch {}
        closeAllOverlays();
        if (viewRef.current === 'settings') setView('chat');
        await Promise.all([loadMessages(id, true), loadBotTasks(id), loadBotRipples(id)]);
        if (!deskOpenRef.current && activeBotIdRef.current === id && matchMedia('(min-width: 821px)').matches) {
          inputRef.current?.focus();
        }
      };
      if (viewRef.current === 'settings' && settingsDirtyRef.current) {
        confirmLeaveSettingsThen(() => void go(), false);
        return;
      }
      await go();
    },
    [
      activeBotIdRef,
      closeAllOverlays,
      confirmLeaveSettingsThen,
      deskOpenRef,
      inputRef,
      loadBotRipples,
      loadBotTasks,
      loadMessages,
      setActiveBotId,
      setUnreadMap,
      setView,
      settingsDirtyRef,
      viewRef,
    ]
  );

  const openPanel = useCallback(
    async (botId?: string) => {
      const targetId = botId || activeBotIdRef.current;
      if (!targetId) return;
      const seq = ++panelLoadSeqRef.current;
      if (panelDetailRef.current?.id !== targetId) {
        const cached = botsRef.current.find((b) => b.id === targetId);
        if (cached) {
          setPanelDetail({ ...cached, instructions: '' } as BotDetail);
        }
      }
      setPanelOpen(true);
      try {
        const d = await api<BotDetail>(`/api/bots/${encodeURIComponent(targetId)}`);
        if (panelLoadSeqRef.current !== seq) return;
        setPanelDetail(d);
      } catch (e) {
        if (panelLoadSeqRef.current !== seq) return;
        if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message);
      }
    },
    [activeBotIdRef, panelDetailRef, setPanelDetail, setPanelOpen, showToast]
  );

  const handleResolveTakeover = useCallback(
    async (to: TakeoverRequest) => {
      try {
        const res = await api<{ items?: TakeoverRequest[] }>('/api/desktop/takeover/resolve', {
          method: 'POST',
          body: { id: to.id, note: t('takeoverDoneNote') },
        });
        setTakeovers(res.items || []);
        showToast(t('resumedAI'));
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message);
      }
    },
    [setTakeovers, showToast, t]
  );

  const handleReplyApproval = useCallback(
    async (
      id: string,
      decision: 'allow_once' | 'allow_always' | 'reject',
      optionId?: string,
      reason?: string
    ) => {
      try {
        const res = await api<{ items?: PendingApproval[] }>(`/api/approvals/${encodeURIComponent(id)}/reply`, {
          method: 'POST',
          body: { decision, optionId, reason },
        });
        setApprovals(res.items || []);
      } catch (e) {
        await refreshApprovals();
        if (e instanceof Error && e.message !== 'unauthorized') {
          showToast(e.message);
          throw e;
        }
      }
    },
    [refreshApprovals, setApprovals, showToast]
  );

  const handleRespondCard = useCallback(
    async (
      cardId: string,
      actionId: string,
      selectedOption?: string,
      values?: Record<string, unknown>
    ): Promise<void> => {
      try {
        const body: Record<string, unknown> = { actionId };
        if (selectedOption !== undefined) body.selectedOption = selectedOption;
        if (values !== undefined) body.values = values;
        const res = await api<{ message?: ChatMessage }>(`/api/cards/${encodeURIComponent(cardId)}/respond`, {
          method: 'POST',
          body,
        });
        if (res.message?.botId) {
          const updated = res.message;
          setMsgsMap((prev) => {
            const list = prev[updated.botId];
            if (!list) return prev;
            return {
              ...prev,
              [updated.botId]: list.map((m) => (m.id === updated.id ? updated : m)),
            };
          });
        }
        void loadBots();
        void loadSettings?.();
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          showToast(e.message);
        }
        throw e;
      }
    },
    [loadBots, loadSettings, setMsgsMap, showToast]
  );

  const handleUpdateBotRuntime = useCallback(
    async (
      botId: string,
      patch: {
        harness?: string;
        model?: string;
        permissionMode?: PermissionMode;
        workspaceSandbox?: boolean;
      }
    ): Promise<boolean> => {
      try {
        const st = await api<BotStatus>(`/api/bots/${encodeURIComponent(botId)}`, {
          method: 'PATCH',
          body: patch,
        });
        setBots((prev) => prev.map((b) => (b.id === st.id ? { ...b, ...st } : b)));
        if (panelDetailRef.current?.id === st.id) {
          setPanelDetail((prev) => (prev ? { ...prev, ...st } : prev));
        }
        return true;
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message);
        return false;
      }
    },
    [panelDetailRef, setBots, setPanelDetail, showToast]
  );

  const handleChangePermissionMode = useCallback(
    async (botId: string, mode: PermissionMode) => {
      await handleUpdateBotRuntime(botId, { permissionMode: mode });
    },
    [handleUpdateBotRuntime]
  );

  const handleReplyQuestion = useCallback(
    async (id: string, answers: Record<string, unknown>, cancelled: boolean) => {
      try {
        const res = await api<{ items?: PendingQuestion[] }>(`/api/questions/${encodeURIComponent(id)}/reply`, {
          method: 'POST',
          body: { answers, cancelled },
        });
        setQuestions(res.items || []);
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message);
        await refreshQuestions();
      }
    },
    [refreshQuestions, setQuestions, showToast]
  );

  const handleRespondSecret = useCallback(
    async (id: string, payload: SecretRespondPayload) => {
      try {
        const res = await api<{ items?: PendingSecretRequest[] }>(
          `/api/secrets/${encodeURIComponent(id)}/respond`,
          {
            method: 'POST',
            body: payload,
          }
        );
        setSecrets(res.items || []);
      } catch (e) {
        await refreshSecrets();
        throw e;
      }
    },
    [refreshSecrets, setSecrets]
  );

  const handleSendMessage = useCallback(
    async (
      text: string,
      mediaIds?: string[],
      mode?: 'steer' | 'queue',
      replyTo?: MessageReplyTo | null
    ): Promise<boolean> => {
      const targetBotId = activeBotIdRef.current;
      if (!targetBotId) return false;
      const pushLocal = (from: string, msgText: string) => {
        const seq = ++localMsgSeqRef.current;
        const msg: ChatMessage = {
          id: `${from}_${Date.now()}_${seq}`,
          botId: targetBotId,
          role: 'system',
          from,
          text: msgText,
          createdAt: new Date().toISOString(),
        };
        setMsgsMap((prev) => ({ ...prev, [targetBotId]: [...(prev[targetBotId] || []), msg] }));
      };
      try {
        const body: Record<string, unknown> = { message: text, source: 'web', async: true };
        if (mediaIds && mediaIds.length > 0) {
          body.mediaIds = mediaIds;
        }
        if (mode) {
          body.mode = mode;
        }
        if (replyTo && replyTo.messageId) {
          body.replyTo = replyTo;
        }
        const data = await api<{ text?: string; appliedMode?: string }>(
          `/api/bots/${encodeURIComponent(targetBotId)}/message`,
          { method: 'POST', body }
        );
        if (data.appliedMode === 'queued_front') {
          showToast(t('queueDegradedHint'));
        }
        if (
          (/^\/(bots|status|reset|mode|project)$/.test(text) || /^\/(mode|project)\s+/.test(text)) &&
          data.text
        ) {
          pushLocal('command', data.text);
        }
        if (
          text === '/reset' ||
          text === '/mode' ||
          /^\/mode\s+/.test(text) ||
          text === '/project' ||
          /^\/project\s+/.test(text)
        ) {
          void loadBots();
        }
        return true;
      } catch (e) {
        if (
          e instanceof Error &&
          e.message !== 'unauthorized' &&
          !/interrupted$/.test(e.message)
        ) {
          pushLocal('error', e.message);
        }
        return false;
      }
    },
    [activeBotIdRef, loadBots, setMsgsMap, showToast, t]
  );

  const handleInterrupt = useCallback(async () => {
    const targetBotId = activeBotIdRef.current;
    if (!targetBotId) return;
    try {
      const r = await api<{ interrupted?: boolean }>(
        `/api/bots/${encodeURIComponent(targetBotId)}/interrupt`,
        { method: 'POST' }
      );
      if (!r.interrupted) showToast(t('notRunning'));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') showToast(e.message);
    }
  }, [activeBotIdRef, showToast, t]);

  return {
    selectBot,
    openPanel,
    handleResolveTakeover,
    handleReplyApproval,
    handleRespondCard,
    handleUpdateBotRuntime,
    handleChangePermissionMode,
    handleReplyQuestion,
    handleRespondSecret,
    handleSendMessage,
    handleInterrupt,
  };
}
