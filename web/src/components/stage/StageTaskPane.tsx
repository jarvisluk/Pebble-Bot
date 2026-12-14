import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  BotTask,
  BotTaskEvent,
  ConfirmOptions,
  HarnessInfo,
  MessageMedia,
  NodeInfo,
  PendingApproval,
  PendingAttachment,
  PendingQuestion,
  PendingSecretRequest,
  PermissionMode,
  ResolvedLang,
  Ripple,
  SecretRespondPayload,
  SettingsData,
  TakeoverRequest,
  TaskDiffResult,
  TaskLandResult,
} from '../../types';
import {
  APIError,
  cancelTask,
  deleteTaskQueueItem,
  fetchTask,
  fetchTaskDiff,
  fetchTaskEvents,
  landTask,
  resumeTaskQueue,
  rollbackTask,
  sendToTask,
  steerTaskQueueItem,
  updateTask,
  updateTaskQueueItem,
  deleteStagedAttachment,
  uploadBotAttachment,
} from '../../lib/api';
import { findSubBotLiveInsertIndex } from '../../lib/chatTimeline';
import { chatDraftStore, taskDraftKey } from '../../lib/chatDrafts';
import { useChatDraft, useDraftAttachments } from '../../hooks/useChatDraft';
import {
  clampPermissionMode,
  normalizePermissionMode,
  resolveHarnessPermissionModes,
} from '../../lib/composerModel';
import {
  extractBoundedChunkDelta,
  extractPersistedTurnChunks,
  MAX_TASK_CHUNK_CHARS,
  mergeTaskEventsBySeq,
  reconcileLiveTailWithPersisted,
} from '../../lib/hubSync';
import { translate } from '../../lib/i18n';
import { insertImageTokens, removeImageTokenFromDraft } from '../../lib/inlineImages';
import {
  extractClipboardFiles,
  extractDroppedFilesAsync,
  hasTransferFiles,
  isEditableTarget,
  isImageFile,
} from '../../lib/composerFiles';
import { renderMarkdownHtml } from '../../lib/markdown';
import {
  botColor,
  contrastText,
  formatClockTime,
  formatDurationMs,
  formatStamp,
} from '../../lib/theme';
import {
  canSendToTask,
  formatTaskPlacement,
  isSubBotRunning,
  isTaskActive,
  resolveRemoteDeviceName,
  resolveTakeoverTarget,
  subBotAvatarSeed,
  subBotComposerPlaceholder,
  subBotLabel,
  taskElapsedMs,
  taskStatusTone,
} from '../../lib/tasks';
import { ApprovalCard } from '../ApprovalCard';
import { BotAvatar } from '../BotAvatar';
import { ChatComposer } from '../chat/ChatComposer';
import { QueuedTray } from '../chat/QueuedTray';
import type { BotRuntimePatch } from '../chat/ChatSettingsPopover';
import {
  isImageMedia,
  MessageAttachments,
  UserImageThumbs,
  UserMessageText,
} from '../chat/MessageAttachments';
import { useChatAutocomplete } from '../chat/useChatAutocomplete';
import { QuestionCard } from '../QuestionCard';
import { SecretRequestCard } from '../SecretRequestCard';

interface StageTaskPaneProps {
  taskId: string;
  task: BotTask | null;
  bots: BotStatus[];
  nodes: NodeInfo[];
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  liveTool?: string;
  liveChunk?: string;
  liveToolEvents?: BotTaskEvent[];
  taskRefreshSeq: number;
  approvals: PendingApproval[];
  questions: PendingQuestion[];
  secrets: PendingSecretRequest[];
  takeovers: TakeoverRequest[];
  canUseTerminal?: boolean;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onTaskUpdated: (task: BotTask) => void;
  onRippleUpdated?: (ripple: Ripple) => void;
  onOpenRipple?: (rippleId: string) => void;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onReplyApproval: (
    id: string,
    decision: 'allow_once' | 'allow_always' | 'reject',
    optionId?: string,
    reason?: string
  ) => Promise<void>;
  onReplyQuestion: (id: string, answers: Record<string, unknown>, cancelled: boolean) => Promise<void>;
  onRespondSecret: (id: string, payload: SecretRespondPayload) => Promise<void>;
  onResolveTakeover: (to: TakeoverRequest) => Promise<void>;
  onOpenDesktopTarget: (target: string) => void;
}

interface StepEntry {
  seq: number;
  eventType: string;
  toolName?: string;
  text: string;
  time: string;
  isError: boolean;
}

interface LandConflictInfo {
  message: string;
  conflicts: string[];
  branch?: string;
}

function formatLandSuccessToast(
  res: TaskLandResult,
  t: (k: string, vars?: Record<string, string | number>) => string
): string {
  if (res.clean) return t('taskLandClean');
  const count = res.appliedFiles?.length ?? 0;
  if (res.targetBranch) {
    return t('taskLandDoneBranch', { n: count, branch: res.targetBranch });
  }
  if (Array.isArray(res.appliedFiles)) {
    return t('taskLandDone', { n: count });
  }
  return t('taskLandOk');
}

type ChatStreamItem =
  | {
      kind: 'user';
      id: string;
      text: string;
      media?: MessageMedia[];
      time: string;
      createdAt: string;
      delegated?: boolean;
      steered?: boolean;
      botReadAt?: string;
    }
  | {
      kind: 'assistant';
      id: string;
      text: string;
      media?: MessageMedia[];
      time: string;
      createdAt: string;
    }
  | { kind: 'steps'; id: string; tools: string[]; entries: StepEntry[]; createdAt: string }
  | { kind: 'error'; id: string; text: string; time: string; createdAt: string };

function parseEventMedia(raw: unknown): MessageMedia[] | undefined {
  if (!Array.isArray(raw) || raw.length === 0) return undefined;
  const out: MessageMedia[] = [];
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue;
    const m = item as Record<string, unknown>;
    const id = typeof m.id === 'string' ? m.id : '';
    const url = typeof m.url === 'string' ? m.url : '';
    if (!id && !url) continue;
    out.push({
      id: id || url,
      kind: m.kind === 'image' ? 'image' : 'file',
      url: url || `/api/media/${encodeURIComponent(id)}`,
      mimeType: typeof m.mimeType === 'string' ? m.mimeType : undefined,
      name: typeof m.name === 'string' ? m.name : undefined,
      size: typeof m.size === 'number' ? m.size : undefined,
      alt: typeof m.alt === 'string' ? m.alt : undefined,
    });
  }
  return out.length > 0 ? out : undefined;
}

export const StageTaskPane: React.FC<StageTaskPaneProps> = ({
  taskId,
  task,
  bots,
  nodes,
  settings,
  harnesses,
  models = {},
  modelNames = {},
  liveTool,
  liveChunk = '',
  liveToolEvents,
  taskRefreshSeq,
  approvals,
  questions,
  secrets,
  takeovers,
  canUseTerminal = false,
  lang,
  onToast,
  onConfirm,
  onTaskUpdated,
  onOpenRipple,
  onLoadModels,
  onReplyApproval,
  onReplyQuestion,
  onRespondSecret,
  onResolveTakeover,
  onOpenDesktopTarget,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const [events, setEvents] = useState<BotTaskEvent[]>([]);
  const [loadingEvents, setLoadingEvents] = useState(false);
  const [liveTail, setLiveTail] = useState('');
  const draftKey = taskDraftKey(taskId);
  const [draft, setDraft] = useChatDraft(draftKey);
  const [cursorPos, setCursorPos] = useState(0);
  const [attachments, setAttachments] = useDraftAttachments(draftKey);
  const uploadControllersRef = useRef<Map<string, AbortController>>(new Map());
  const [dragging, setDragging] = useState(false);
  const dragDepthRef = useRef(0);
  const mountedRef = useRef(true);
  const activeTaskIdRef = useRef(taskId);
  activeTaskIdRef.current = taskId;
  const incrementalInFlightRef = useRef(false);
  const incrementalPendingRef = useRef(false);
  const [sending, setSending] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [modeBusy, setModeBusy] = useState(false);
  const [diff, setDiff] = useState<TaskDiffResult | null>(null);
  const [diffLoading, setDiffLoading] = useState(false);
  const [diffErr, setDiffErr] = useState('');
  const [landConflict, setLandConflict] = useState<LandConflictInfo | null>(null);
  const [actionConfirm, setActionConfirm] = useState<'land' | 'rollback' | null>(null);
  const [removeWorktreeOpt, setRemoveWorktreeOpt] = useState(false);
  const [rollingBack, setRollingBack] = useState(false);
  const [landing, setLanding] = useState(false);
  const [patchOpen, setPatchOpen] = useState(false);
  const [err, setErr] = useState('');
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [expandedSteps, setExpandedSteps] = useState<Record<string, boolean>>({});
  const [previewImg, setPreviewImg] = useState<MessageMedia | null>(null);
  const [copiedMsgId, setCopiedMsgId] = useState<string | null>(null);
  const [showScrollBottom, setShowScrollBottom] = useState(false);
  const [openSettingsTrigger, setOpenSettingsTrigger] = useState(0);

  const lastSeqRef = useRef(0);
  const prevGlobalChunkRef = useRef('');
  const diffSeqRef = useRef(0);
  const initialLoadedRef = useRef(false);
  const pendingIncrementalRef = useRef(false);
  const initialRefreshSeqRef = useRef(0);
  const [initialLoadEpoch, setInitialLoadEpoch] = useState(0);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const stickToBottomRef = useRef(true);
  const jumpingToBottomRef = useRef(false);
  const jumpSettleTimerRef = useRef(0);
  const chatColRef = useRef<HTMLDivElement | null>(null);
  const composerWrapRef = useRef<HTMLDivElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);
  const threadEndRef = useRef<HTMLDivElement | null>(null);
  const onTaskUpdatedRef = useRef(onTaskUpdated);
  onTaskUpdatedRef.current = onTaskUpdated;

  const {
    acRef,
    acContext,
    filteredCommands,
    mentionItems,
    acOpen,
    acIndex,
    setAcIndex,
    setAcDismissed,
    applySlashCommand,
    applyMention,
  } = useChatAutocomplete({
    botId: task?.botId,
    draft,
    cursorPos,
    inputRef,
    setDraft,
    setCursorPos,
  });

  const acListLen = acContext?.kind === 'slash' ? filteredCommands.length : mentionItems.length;

  const active = Boolean(task && isTaskActive(task.status));
  const running = Boolean(task && isSubBotRunning(task.status));
  const canCompose = canSendToTask(task);
  const hasActiveWorktree = Boolean(
    task && task.isolation === 'worktree' && Boolean(task.worktreePath)
  );
  const hasWorktreeInfo = Boolean(
    task &&
      task.isolation !== 'temp_dir' &&
      (hasActiveWorktree ||
        (task.isolation !== 'worktree' && Boolean(task.checkpointRef || task.baseRef)))
  );
  const canLand = Boolean(
    task &&
      hasActiveWorktree &&
      (task.status === 'waiting' ||
        task.status === 'completed' ||
        task.status === 'paused_quota')
  );
  const worktreeBranch = diff?.branch || task?.worktreeBranch || task?.branch || '';
  const worktreePath =
    task?.isolation === 'worktree' ? diff?.worktreePath || task?.worktreePath || '' : '';

  const avatarSeed = task ? subBotAvatarSeed(task) : taskId;
  const parentBotId = task?.botId || '';
  const parentBot = useMemo(
    () => (parentBotId ? bots.find((b) => b.id === parentBotId) : undefined),
    [bots, parentBotId]
  );
  const accentColor = parentBotId
    ? botColor(parentBotId, bots)
    : task
      ? botColor(avatarSeed, bots)
      : undefined;
  const botAccentStyle: React.CSSProperties | undefined = accentColor
    ? ({
        '--bot-accent': accentColor,
        '--bot-accent-text': contrastText(accentColor),
      } as React.CSSProperties)
    : undefined;

  const displayName = task ? subBotLabel(task) : taskId;
  const effectiveHarnesses = harnesses ?? settings?.harnesses;

  const virtualBot = useMemo<BotStatus | undefined>(() => {
    if (!task) return undefined;
    const harnessId = task.harness || parentBot?.harness || settings?.defaultHarness || '';
    const explicitModel = (task.model || '').trim();
    const inheritedModel = explicitModel || parentBot?.model || '';
    const perm =
      normalizePermissionMode(task.permissionMode) || parentBot?.permissionMode || 'auto';
    return {
      ...(parentBot ?? {
        id: task.botId,
        name: displayName,
        description: '',
        workspace: task.workdir || '',
        harness: harnessId,
        model: inheritedModel,
        busy: running,
        sessionId: task.runtimeSessionId || '',
      }),
      id: task.id,
      name: displayName,
      harness: harnessId,
      model: inheritedModel,
      modelInherited: !explicitModel,
      permissionMode: perm,
      busy: running,
      session: undefined,
      sessionContext: undefined,
    };
  }, [task, parentBot, settings?.defaultHarness, displayName, running]);

  const availableModes = useMemo<PermissionMode[]>(
    () => resolveHarnessPermissionModes(virtualBot?.harness, effectiveHarnesses),
    [effectiveHarnesses, virtualBot?.harness]
  );
  const currentMode: PermissionMode = clampPermissionMode(
    virtualBot?.permissionMode,
    availableModes
  );

  useEffect(() => {
    if (!active || !inspectorOpen) return;
    setNowMs(Date.now());
    const id = window.setInterval(() => {
      if (!document.hidden) setNowMs(Date.now());
    }, 1000);
    const onVisibility = () => {
      if (!document.hidden) setNowMs(Date.now());
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [active, inspectorOpen]);

  useEffect(() => {
    if (!inspectorOpen) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !actionConfirm && !previewImg) {
        e.preventDefault();
        e.stopPropagation();
        setInspectorOpen(false);
      }
    };
    document.addEventListener('keydown', onEsc, true);
    return () => document.removeEventListener('keydown', onEsc, true);
  }, [inspectorOpen, actionConfirm, previewImg]);

  useEffect(() => {
    if (!previewImg) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        setPreviewImg(null);
      }
    };
    document.addEventListener('keydown', onEsc, true);
    return () => document.removeEventListener('keydown', onEsc, true);
  }, [previewImg]);

  useEffect(() => {
    if (!actionConfirm) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !landing && !rollingBack) {
        e.stopPropagation();
        setActionConfirm(null);
      }
    };
    document.addEventListener('keydown', onEsc, true);
    return () => document.removeEventListener('keydown', onEsc, true);
  }, [actionConfirm, landing, rollingBack]);

  useEffect(() => {
    const onDocClick = (e: MouseEvent) => {
      const target = e.target as HTMLElement | null;
      if (!target) return;
      if (!target.closest('.ac-pop, .subchat-shell textarea')) {
        setAcDismissed(true);
      }
    };
    document.addEventListener('click', onDocClick);
    return () => document.removeEventListener('click', onDocClick);
  }, [setAcDismissed]);

  useLayoutEffect(() => {
    const ta = inputRef.current;
    if (!ta) return;
    ta.style.height = 'auto';
    if (draft) {
      ta.style.height = `${Math.min(ta.scrollHeight, 200)}px`;
    }
  }, [draft]);

  useLayoutEffect(() => {
    const el = composerWrapRef.current;
    const col = chatColRef.current;
    if (!col) return;
    if (!el) {
      col.style.setProperty('--composer-h', '20px');
      return;
    }
    let prevH = 0;
    const sync = () => {
      const h = Math.ceil(el.getBoundingClientRect().height);
      const sc = scrollRef.current;
      const nearBottom = sc ? sc.scrollHeight - sc.scrollTop - sc.clientHeight < 160 : false;
      col.style.setProperty('--composer-h', `${h}px`);
      if (h > prevH && nearBottom && sc) {
        sc.scrollTop = sc.scrollHeight;
      }
      prevH = h;
    };
    sync();
    const ro = new ResizeObserver(sync);
    ro.observe(el);
    return () => ro.disconnect();
  }, [task?.status]);

  const loadDiff = useCallback(async () => {
    if (!taskId) return;
    const seq = ++diffSeqRef.current;
    setDiffLoading(true);
    setDiffErr('');
    try {
      const res = await fetchTaskDiff(taskId);
      if (seq !== diffSeqRef.current) return;
      setDiff(res);
    } catch (e) {
      if (seq !== diffSeqRef.current) return;
      if (e instanceof Error && e.message !== 'unauthorized') setDiffErr(e.message);
    } finally {
      if (seq === diffSeqRef.current) setDiffLoading(false);
    }
  }, [taskId]);

  useEffect(() => {
    mountedRef.current = true;
    const clearDrag = () => {
      if (dragDepthRef.current !== 0) {
        dragDepthRef.current = 0;
        setDragging(false);
      }
    };
    window.addEventListener('dragend', clearDrag);
    window.addEventListener('drop', clearDrag);
    return () => {
      mountedRef.current = false;
      window.removeEventListener('dragend', clearDrag);
      window.removeEventListener('drop', clearDrag);
    };
  }, []);

  useEffect(() => {
    diffSeqRef.current += 1;
    setDiffLoading(false);
    initialLoadedRef.current = false;
    pendingIncrementalRef.current = false;
    incrementalInFlightRef.current = false;
    incrementalPendingRef.current = false;
    initialRefreshSeqRef.current = taskRefreshSeq;
    dragDepthRef.current = 0;
    setDragging(false);
    setInspectorOpen(false);
    setExpandedSteps({});
    setPreviewImg(null);
    setLandConflict(null);
    setActionConfirm(null);
    setRemoveWorktreeOpt(false);
    setCursorPos(chatDraftStore.getText(taskDraftKey(taskId)).length);
    setAcDismissed(false);
    if (!taskId) {
      setEvents([]);
      setLiveTail('');
      setDiff(null);
      setDiffErr('');
      setPatchOpen(false);
      setErr('');
      lastSeqRef.current = 0;
      prevGlobalChunkRef.current = '';
      return;
    }

    let cancelled = false;
    lastSeqRef.current = 0;
    prevGlobalChunkRef.current = liveChunk;
    setEvents([]);
    setLiveTail(task?.status === 'running' && task.liveText ? task.liveText : liveChunk || '');
    setDiff(null);
    setDiffErr('');
    setPatchOpen(false);
    setErr('');
    setLoadingEvents(true);

    Promise.all([
      fetchTask(taskId).then((fresh) => {
        if (!cancelled) {
          onTaskUpdatedRef.current(fresh);
          if (isSubBotRunning(fresh.status) && fresh.liveText) {
            setLiveTail((prev) =>
              fresh.liveText!.length > prev.length
                ? fresh.liveText!
                : prev
            );
          }
        }
        return fresh;
      }),
      fetchTaskEvents(taskId, { limit: 500, excludeChunks: true }).then((evs) => {
        if (cancelled) return;
        setEvents((prev) => mergeTaskEventsBySeq(prev, evs));
        const maxSeq = evs.reduce((acc, ev) => Math.max(acc, ev.seq), 0);
        lastSeqRef.current = Math.max(lastSeqRef.current, maxSeq);
        const persistedChunks = extractPersistedTurnChunks(evs);
        if (persistedChunks) {
          setLiveTail((prev) => reconcileLiveTailWithPersisted(prev, persistedChunks, false));
        }
        initialLoadedRef.current = true;
        if (pendingIncrementalRef.current) {
          pendingIncrementalRef.current = false;
          setInitialLoadEpoch((n) => n + 1);
        }
      }),
    ])
      .catch((e) => {
        if (!cancelled) {
          initialLoadedRef.current = true;
          if (e instanceof Error && e.message !== 'unauthorized') {
            setErr(e.message);
          }
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingEvents(false);
      });

    return () => {
      cancelled = true;
      diffSeqRef.current += 1;
    };
  }, [taskId, setAcDismissed]);

  useEffect(() => {
    if (!taskId || !liveToolEvents || liveToolEvents.length === 0) return;
    setEvents((prev) => mergeTaskEventsBySeq(prev, liveToolEvents));
  }, [taskId, liveToolEvents]);

  const fetchIncrementalEvents = useCallback(() => {
    const tid = activeTaskIdRef.current;
    if (!tid) return;
    if (incrementalInFlightRef.current) {
      incrementalPendingRef.current = true;
      return;
    }
    incrementalInFlightRef.current = true;
    incrementalPendingRef.current = false;
    fetchTaskEvents(tid, { afterSeq: lastSeqRef.current, limit: 500, excludeChunks: true })
      .then((more) => {
        if (!mountedRef.current || activeTaskIdRef.current !== tid) return;
        if (more.length === 0) return;
        setEvents((prev) => mergeTaskEventsBySeq(prev, more));
        const maxSeq = more.reduce((acc, ev) => Math.max(acc, ev.seq), lastSeqRef.current);
        lastSeqRef.current = Math.max(lastSeqRef.current, maxSeq);
        const hasMessageOrCompleted = more.some(
          (ev) =>
            ev.eventType === 'message' ||
            (ev.eventType === 'status' &&
              typeof ev.payload === 'object' &&
              ev.payload !== null &&
              ((ev.payload as Record<string, unknown>).status === 'completed' ||
                (ev.payload as Record<string, unknown>).status === 'waiting'))
        );
        if (hasMessageOrCompleted) {
          setLiveTail('');
          return;
        }
        const fetchedChunks = extractPersistedTurnChunks(more);
        if (fetchedChunks) {
          setLiveTail((prev) => reconcileLiveTailWithPersisted(prev, fetchedChunks, true));
        }
      })
      .catch(() => {})
      .finally(() => {
        incrementalInFlightRef.current = false;
        if (mountedRef.current && activeTaskIdRef.current === tid && incrementalPendingRef.current) {
          incrementalPendingRef.current = false;
          fetchIncrementalEvents();
        }
      });
  }, []);

  useEffect(() => {
    if (!taskId || taskRefreshSeq <= 0) return;
    if (!initialLoadedRef.current) {
      if (taskRefreshSeq > initialRefreshSeqRef.current) {
        pendingIncrementalRef.current = true;
      }
      return;
    }
    if (taskRefreshSeq <= initialRefreshSeqRef.current) return;
    fetchIncrementalEvents();
  }, [taskId, taskRefreshSeq, initialLoadEpoch, fetchIncrementalEvents]);

  useEffect(() => {
    if (!task) return;
    if (!isSubBotRunning(task.status)) {
      setLiveTail('');
    } else if (task.liveText) {
      setLiveTail((prev) => (task.liveText!.length > prev.length ? task.liveText! : prev));
    }
  }, [task?.id, task?.status, task?.liveText]);

  useEffect(() => {
    if (!taskId || !hasWorktreeInfo) {
      setDiff(null);
      setDiffErr('');
      setPatchOpen(false);
      return;
    }
    if (running) return;
    void loadDiff();
  }, [
    taskId,
    hasWorktreeInfo,
    running,
    task?.status,
    task?.baseRef,
    task?.checkpointRef,
    task?.worktreePath,
    loadDiff,
  ]);

  useEffect(() => {
    if (!taskId) return;
    const prevChunk = prevGlobalChunkRef.current;
    if (liveChunk === prevChunk) return;
    prevGlobalChunkRef.current = liveChunk;
    const { delta, reset } = extractBoundedChunkDelta(prevChunk, liveChunk);
    if (reset) {
      setLiveTail(delta);
    } else if (delta) {
      setLiveTail((prev) => {
        const next = prev + delta;
        return next.length > MAX_TASK_CHUNK_CHARS
          ? next.slice(next.length - MAX_TASK_CHUNK_CHARS)
          : next;
      });
    }
  }, [taskId, liveChunk]);

  const matchingApproval = useMemo(
    () => (taskId ? approvals.find((a) => a.taskId === taskId) || null : null),
    [approvals, taskId]
  );
  const matchingQuestion = useMemo(
    () => (taskId ? questions.find((q) => q.taskId === taskId) || null : null),
    [questions, taskId]
  );
  const matchingSecret = useMemo(
    () => (taskId ? secrets.find((s) => s.taskId === taskId) || null : null),
    [secrets, taskId]
  );
  const matchingTakeover = useMemo(() => {
    if (!taskId) return null;
    const exact = takeovers.find((item) => item.taskId === taskId);
    if (exact) return exact;
    if (task && task.status === 'waiting_takeover') {
      return takeovers.find((item) => item.botId === task.botId) || null;
    }
    return null;
  }, [takeovers, taskId, task]);

  const formatStepText = useCallback(
    (ev: BotTaskEvent): { text: string; toolName?: string } => {
      const p = (ev.payload && typeof ev.payload === 'object' ? ev.payload : {}) as Record<
        string,
        unknown
      >;
      switch (ev.eventType) {
        case 'status': {
          const st = String(p.status || '');
          const key = `taskStatus_${st}`;
          const lbl = translate(lang, key) === key ? st : t(key);
          return { text: t('taskEventStatus', { status: lbl || st }) };
        }
        case 'tool_use': {
          const toolName = String(p.tool || 'tool');
          return { text: t('taskEventToolUse', { tool: toolName }), toolName };
        }
        case 'approval':
          return { text: t('taskEventApproval', { tool: String(p.tool || p.title || '') }) };
        case 'question':
          return { text: t('taskEventQuestion', { title: String(p.title || t('questionTitle')) }) };
        case 'takeover':
          return { text: t('taskEventTakeover', { state: String(p.state || 'requested') }) };
        case 'placement':
          return { text: t('taskRoutingLabel') };
        case 'error':
          return { text: t('taskEventError', { error: String(p.error || '') }) };
        default:
          return { text: ev.eventType };
      }
    },
    [lang]
  );

  const chatItems = useMemo<ChatStreamItem[]>(() => {
    if (!task) return [];
    const items: ChatStreamItem[] = [];
    let pendingSteps: StepEntry[] = [];
    let pendingStepsCreatedAt = '';
    let hasAssistantMessage = false;

    const flushSteps = () => {
      if (pendingSteps.length === 0) return;
      const tools = pendingSteps
        .map((e) => e.toolName || '')
        .filter((x): x is string => Boolean(x));
      items.push({
        kind: 'steps',
        id: `steps-${pendingSteps[0].seq}`,
        tools,
        entries: pendingSteps,
        createdAt: pendingStepsCreatedAt,
      });
      pendingSteps = [];
      pendingStepsCreatedAt = '';
    };

    const firstMsgEv = events.find((ev) => ev.eventType === 'message');
    const firstMsgPayload = (
      firstMsgEv && typeof firstMsgEv.payload === 'object' && firstMsgEv.payload !== null
        ? firstMsgEv.payload
        : {}
    ) as Record<string, unknown>;
    const firstIsPromptDuplicate =
      firstMsgEv &&
      String(firstMsgPayload.role || '') === 'user' &&
      String(firstMsgPayload.text || '').trim() === (task.prompt || '').trim();

    if ((task.prompt || '').trim() && !firstIsPromptDuplicate) {
      items.push({
        kind: 'user',
        id: `prompt-${task.id}`,
        text: task.prompt.trim(),
        time: formatClockTime(task.createdAt),
        createdAt: task.createdAt || '',
        delegated: true,
      });
    }

    for (const ev of events) {
      if (ev.eventType === 'chunk' || ev.eventType === 'placement') continue;
      const p = (ev.payload && typeof ev.payload === 'object' ? ev.payload : {}) as Record<
        string,
        unknown
      >;
      if (ev.eventType === 'message') {
        flushSteps();
        const role = String(p.role || 'assistant');
        const txt = String(p.text || '').trim();
        const media = parseEventMedia(p.media);
        if (!txt && (!media || media.length === 0)) continue;
        if (role === 'user') {
          items.push({
            kind: 'user',
            id: `msg-${ev.seq}`,
            text: txt,
            media,
            time: formatClockTime(ev.createdAt),
            createdAt: ev.createdAt || '',
            steered: String(p.intent || '') === 'steer',
            botReadAt: typeof p.botReadAt === 'string' ? p.botReadAt : '',
          });
        } else {
          hasAssistantMessage = true;
          items.push({
            kind: 'assistant',
            id: `msg-${ev.seq}`,
            text: txt,
            media,
            time: formatClockTime(ev.createdAt),
            createdAt: ev.createdAt || '',
          });
        }
        continue;
      }
      if (ev.eventType === 'error') {
        flushSteps();
        items.push({
          kind: 'error',
          id: `err-${ev.seq}`,
          text: String(p.error || t('opFailed')),
          time: formatClockTime(ev.createdAt),
          createdAt: ev.createdAt || '',
        });
        continue;
      }
      const { text, toolName } = formatStepText(ev);
      if (!pendingStepsCreatedAt) {
        pendingStepsCreatedAt = ev.createdAt || '';
      }
      pendingSteps.push({
        seq: ev.seq,
        eventType: ev.eventType,
        toolName,
        text,
        time: formatClockTime(ev.createdAt),
        isError: false,
      });
    }

    flushSteps();

    if (!hasAssistantMessage && (task.output || '').trim()) {
      const ts = task.finishedAt || task.startedAt || task.createdAt || '';
      items.push({
        kind: 'assistant',
        id: `out-${task.id}`,
        text: task.output!.trim(),
        time: formatClockTime(ts),
        createdAt: ts,
      });
    }

    return items;
  }, [task, events, formatStepText]);

  useEffect(() => {
    stickToBottomRef.current = true;
    jumpingToBottomRef.current = false;
    setShowScrollBottom(false);
    if (jumpSettleTimerRef.current) {
      window.clearTimeout(jumpSettleTimerRef.current);
      jumpSettleTimerRef.current = 0;
    }
  }, [taskId]);

  useEffect(() => {
    const sc = scrollRef.current;
    if (!sc) return;
    if (stickToBottomRef.current && !jumpingToBottomRef.current) {
      sc.scrollTop = sc.scrollHeight;
    }
  }, [chatItems.length, events.length, liveTool, liveTail, running, matchingApproval?.id, matchingQuestion?.id]);

  const handleScroll = useCallback(() => {
    const sc = scrollRef.current;
    if (!sc) return;
    const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight;
    if (jumpingToBottomRef.current) {
      if (dist < 40) {
        jumpingToBottomRef.current = false;
        if (jumpSettleTimerRef.current) {
          window.clearTimeout(jumpSettleTimerRef.current);
          jumpSettleTimerRef.current = 0;
        }
      }
      return;
    }
    stickToBottomRef.current = dist < 96;
    setShowScrollBottom((prev) => (prev ? dist > 120 : dist > Math.min(360, Math.max(200, sc.clientHeight * 0.45))));
  }, []);

  const handleJumpToBottom = useCallback(() => {
    const sc = scrollRef.current;
    if (!sc) return;
    stickToBottomRef.current = true;
    setShowScrollBottom(false);
    const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    if (!reduce && typeof sc.scrollTo === 'function') {
      jumpingToBottomRef.current = true;
      sc.scrollTo({ top: sc.scrollHeight, behavior: 'smooth' });
      if (jumpSettleTimerRef.current) window.clearTimeout(jumpSettleTimerRef.current);
      jumpSettleTimerRef.current = window.setTimeout(() => {
        jumpingToBottomRef.current = false;
        jumpSettleTimerRef.current = 0;
      }, 900);
    } else if (typeof sc.scrollTo === 'function') {
      sc.scrollTo({ top: sc.scrollHeight, behavior: 'auto' });
    } else {
      sc.scrollTop = sc.scrollHeight;
    }
  }, []);

  const handleUploadFiles = (fileList: FileList | File[]) => {
    const botId = task?.botId;
    const uploadTaskId = taskId;
    if (!botId) return;
    const files = Array.from(fileList);
    if (files.length === 0) return;
    const existingImages = attachments.filter((a) => a.kind === 'image').length;
    const addedImages = files.filter((f) => isImageFile(f)).length;
    if (addedImages > 0) {
      const pos = inputRef.current?.selectionStart ?? cursorPos;
      const { nextDraft, nextCursor } = insertImageTokens(draft, pos, existingImages + 1, addedImages);
      setDraft(nextDraft);
      setCursorPos(nextCursor);
      window.requestAnimationFrame(() => {
        const ta = inputRef.current;
        if (ta) {
          ta.focus();
          ta.setSelectionRange(nextCursor, nextCursor);
        }
      });
    }
    const runUpload = (localId: string, file: File) => {
      const prevCtrl = uploadControllersRef.current.get(localId);
      if (prevCtrl) prevCtrl.abort();
      const ctrl = new AbortController();
      uploadControllersRef.current.set(localId, ctrl);
      void uploadBotAttachment(botId, file, {
        signal: ctrl.signal,
        onProgress: (pct) => {
          if (!mountedRef.current || activeTaskIdRef.current !== uploadTaskId) return;
          setAttachments((prev) =>
            prev.map((a) => (a.id === localId ? { ...a, progress: pct } : a))
          );
        },
      })
        .then((res) => {
          uploadControllersRef.current.delete(localId);
          if (!mountedRef.current || activeTaskIdRef.current !== uploadTaskId) return;
          setAttachments((prev) =>
            prev.map((a) =>
              a.id === localId
                ? {
                    ...a,
                    media: res.media,
                    name: res.media.name || a.name,
                    kind: res.media.kind === 'image' ? 'image' : 'file',
                    uploading: false,
                    progress: 100,
                    error: undefined,
                  }
                : a
            )
          );
        })
        .catch((uploadErr) => {
          uploadControllersRef.current.delete(localId);
          if (ctrl.signal.aborted) return;
          if (!mountedRef.current || activeTaskIdRef.current !== uploadTaskId) return;
          setAttachments((prev) =>
            prev.map((a) =>
              a.id === localId
                ? {
                    ...a,
                    uploading: false,
                    progress: undefined,
                    error: uploadErr instanceof Error ? uploadErr.message : t('uploadFailed'),
                  }
                : a
            )
          );
        });
    };

    for (const file of files) {
      const localId = `tmp_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;
      const isImg = isImageFile(file);
      const previewUrl = isImg ? URL.createObjectURL(file) : undefined;
      setAttachments((prev) => [
        ...prev,
        {
          id: localId,
          name: file.name || 'file',
          kind: isImg ? 'image' : 'file',
          previewUrl,
          uploading: true,
          progress: 0,
          file,
        },
      ]);
      runUpload(localId, file);
    }
  };

  const handleUploadFilesRef = useRef(handleUploadFiles);
  handleUploadFilesRef.current = handleUploadFiles;

  useEffect(() => {
    if (!task || task.status === 'cancelled') return;
    const onDocPaste = (e: ClipboardEvent) => {
      if (e.defaultPrevented) return;
      const active = document.activeElement;
      if (active === inputRef.current) return;
      if (isEditableTarget(active) || isEditableTarget(e.target)) return;
      if (document.querySelector('.dlg-wrap.open, .img-lightbox, .subchat-sheet-shade')) return;
      if (active instanceof Element && active.closest('#deskChatSide')) return;
      const files = extractClipboardFiles(e);
      if (files.length > 0) {
        e.preventDefault();
        handleUploadFilesRef.current(files);
      }
    };
    document.addEventListener('paste', onDocPaste);
    return () => document.removeEventListener('paste', onDocPaste);
  }, [task?.id, task?.status]);

  const retryAttachment = (id: string) => {
    if (!task) return;
    const target = attachments.find((a) => a.id === id);
    if (!target?.file) return;
    const uploadTaskId = task.id;
    const botId = task.botId;
    const file = target.file;
    setAttachments((prev) =>
      prev.map((a) =>
        a.id === id ? { ...a, uploading: true, progress: 0, error: undefined } : a
      )
    );
    const prevCtrl = uploadControllersRef.current.get(id);
    if (prevCtrl) prevCtrl.abort();
    const ctrl = new AbortController();
    uploadControllersRef.current.set(id, ctrl);
    void uploadBotAttachment(botId, file, {
      signal: ctrl.signal,
      onProgress: (pct) => {
        if (!mountedRef.current || activeTaskIdRef.current !== uploadTaskId) return;
        setAttachments((prev) =>
          prev.map((a) => (a.id === id ? { ...a, progress: pct } : a))
        );
      },
    })
      .then((res) => {
        uploadControllersRef.current.delete(id);
        if (!mountedRef.current || activeTaskIdRef.current !== uploadTaskId) return;
        setAttachments((prev) =>
          prev.map((a) =>
            a.id === id
              ? {
                  ...a,
                  media: res.media,
                  name: res.media.name || a.name,
                  kind: res.media.kind === 'image' ? 'image' : 'file',
                  uploading: false,
                  progress: 100,
                  error: undefined,
                }
              : a
          )
        );
      })
      .catch((uploadErr) => {
        uploadControllersRef.current.delete(id);
        if (ctrl.signal.aborted) return;
        if (!mountedRef.current || activeTaskIdRef.current !== uploadTaskId) return;
        setAttachments((prev) =>
          prev.map((a) =>
            a.id === id
              ? {
                  ...a,
                  uploading: false,
                  progress: undefined,
                  error: uploadErr instanceof Error ? uploadErr.message : t('uploadFailed'),
                }
              : a
          )
        );
      });
  };

  const removeAttachment = (id: string) => {
    const ctrl = uploadControllersRef.current.get(id);
    if (ctrl) {
      ctrl.abort();
      uploadControllersRef.current.delete(id);
    }
    const target = attachments.find((a) => a.id === id);
    if (target?.media?.id && task) {
      void deleteStagedAttachment(task.botId, target.media.id);
    }
    if (target?.kind === 'image') {
      const imgList = attachments.filter((a) => a.kind === 'image');
      const removedIdx = imgList.findIndex((a) => a.id === id) + 1;
      if (removedIdx > 0) {
        setDraft((prev) => removeImageTokenFromDraft(prev, removedIdx));
      }
    }
    setAttachments((prev) => {
      const found = prev.find((a) => a.id === id);
      if (found?.previewUrl) URL.revokeObjectURL(found.previewUrl);
      return prev.filter((a) => a.id !== id);
    });
  };

  const readyMediaIds = attachments
    .filter((a) => a.media?.id && !a.uploading && !a.error)
    .map((a) => a.media!.id);
  const hasUploading = attachments.some((a) => a.uploading);
  const hasContent = Boolean(draft.trim()) || readyMediaIds.length > 0;
  const stopMode = running && !hasContent;
  const canSend = stopMode || (hasContent && !hasUploading && !sending && Boolean(task));

  const handleCancel = async () => {
    if (!task || cancelling) return;
    setCancelling(true);
    setErr('');
    try {
      const updated = await cancelTask(task.id);
      onTaskUpdated(updated);
      onToast(t('taskCancelledToast'));
    } catch (ex) {
      if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message);
    } finally {
      setCancelling(false);
    }
  };

  const handleComposerSend = async (mode?: 'steer' | 'queue') => {
    if (stopMode) {
      await handleCancel();
      return;
    }
    const msg = draft.trim();
    if (!task || (!msg && readyMediaIds.length === 0) || hasUploading || sending) return;
    const sentMediaIds = [...readyMediaIds];
    setSending(true);
    setErr('');
    try {
      const updated = await sendToTask(task.id, msg, sentMediaIds, mode);
      onTaskUpdated(updated);
      if (updated.appliedMode === 'queued_front') {
        onToast(t('queueDegradedHint'));
      }
      setDraft('');
      setCursorPos(0);
      setAcDismissed(false);
      setAttachments((prev) => {
        prev.forEach((a) => {
          if (a.previewUrl) URL.revokeObjectURL(a.previewUrl);
        });
        return [];
      });
      const more = await fetchTaskEvents(task.id, {
        afterSeq: lastSeqRef.current,
        limit: 500,
        excludeChunks: true,
      });
      if (more.length > 0) {
        setEvents((prev) => mergeTaskEventsBySeq(prev, more));
        lastSeqRef.current = more.reduce((acc, ev) => Math.max(acc, ev.seq), lastSeqRef.current);
      }
      threadEndRef.current?.scrollIntoView({ behavior: 'smooth' });
    } catch (ex) {
      if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message);
    } finally {
      setSending(false);
    }
  };

  const handleUpdateRuntime = useCallback(
    async (_id: string, patch: BotRuntimePatch): Promise<boolean> => {
      if (!task) return false;
      setModeBusy(true);
      setErr('');
      try {
        const updated = await updateTask(task.id, {
          harness: patch.harness,
          model: patch.model,
          permissionMode: patch.permissionMode,
        });
        onTaskUpdated(updated);
        return true;
      } catch (ex) {
        if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message);
        return false;
      } finally {
        setModeBusy(false);
      }
    },
    [task, onTaskUpdated]
  );

  const handleSwitchMode = useCallback(
    async (next: PermissionMode) => {
      if (!task || next === currentMode || modeBusy) return;
      await handleUpdateRuntime(task.id, { permissionMode: next });
    },
    [task, currentMode, modeBusy, handleUpdateRuntime]
  );

  const openInspector = () => {
    setInspectorOpen(true);
    if (hasWorktreeInfo && !diff && !diffLoading) {
      void loadDiff();
    }
  };

  const openRollbackConfirm = () => {
    if (!task || rollingBack) return;
    setRemoveWorktreeOpt(false);
    setActionConfirm('rollback');
  };

  const openLandConfirm = () => {
    if (!task || landing || !canLand) return;
    setRemoveWorktreeOpt(true);
    setActionConfirm('land');
  };

  const executeRollback = async (removeWorktree: boolean) => {
    if (!task || rollingBack) return;
    setRollingBack(true);
    setDiffErr('');
    setLandConflict(null);
    try {
      const res = await rollbackTask(task.id, removeWorktree);
      setActionConfirm(null);
      onToast(t('taskRollbackDone'));
      if (res.removedWorktree) {
        setDiff(null);
        setPatchOpen(false);
      }
      try {
        const fresh = await fetchTask(task.id);
        onTaskUpdated(fresh);
      } catch {
      }
      if (!res.removedWorktree) {
        await loadDiff();
      }
    } catch (ex) {
      setActionConfirm(null);
      if (ex instanceof Error && ex.message !== 'unauthorized') setDiffErr(ex.message);
    } finally {
      setRollingBack(false);
    }
  };

  const executeLand = async (removeWorktree: boolean) => {
    if (!task || landing) return;
    setLanding(true);
    setDiffErr('');
    setLandConflict(null);
    try {
      const res = await landTask(task.id, removeWorktree);
      setActionConfirm(null);
      onToast(formatLandSuccessToast(res, t));
      if (res.removedWorktree) {
        setDiff(null);
        setPatchOpen(false);
      }
      try {
        const fresh = await fetchTask(task.id);
        onTaskUpdated(fresh);
      } catch {
      }
      if (!res.removedWorktree) {
        await loadDiff();
      }
    } catch (ex) {
      setActionConfirm(null);
      if (ex instanceof APIError && ex.message === 'unauthorized') return;
      if (ex instanceof APIError && ex.conflicts && ex.conflicts.length > 0) {
        setLandConflict({
          message: ex.message,
          conflicts: ex.conflicts,
          branch: ex.branch || worktreeBranch || undefined,
        });
        return;
      }
      if (ex instanceof Error && ex.message !== 'unauthorized') setDiffErr(ex.message);
    } finally {
      setLanding(false);
    }
  };

  const renderLandConflictBanner = () => {
    if (!landConflict) return null;
    const showDetail =
      Boolean(landConflict.message) &&
      landConflict.message !== 'HTTP 409';
    return (
      <div className="worktree-conflict" role="alert">
        <div className="worktree-conflict-hd">
          <div className="row-inline-sm row-wrap flex-1">
            <span className="worktree-conflict-title">
              {t('taskLandConflictTitle', { n: landConflict.conflicts.length })}
            </span>
            {landConflict.branch && (
              <span className="worktree-conflict-branch" title={landConflict.branch}>
                {landConflict.branch}
              </span>
            )}
          </div>
          <button
            type="button"
            className="worktree-conflict-close"
            aria-label={t('close')}
            onClick={() => setLandConflict(null)}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2.2"
              strokeLinecap="round"
            >
              <path d="M18 6 6 18M6 6l12 12" />
            </svg>
          </button>
        </div>
        <ul className="worktree-conflict-files">
          {landConflict.conflicts.map((filePath) => (
            <li key={filePath}>{filePath}</li>
          ))}
        </ul>
        {showDetail && <div className="worktree-conflict-detail">{landConflict.message}</div>}
      </div>
    );
  };

  const handleCopyReply = (id: string, text: string) => {
    navigator.clipboard?.writeText(text).then(() => {
      setCopiedMsgId(id);
      setTimeout(() => {
        setCopiedMsgId((cur) => (cur === id ? null : cur));
      }, 1200);
    });
  };

  const remoteDevice = task ? resolveRemoteDeviceName(task.deviceId, nodes) : '';
  const placement = task ? formatTaskPlacement(task, nodes, t) : null;
  const headerRoutingSub = placement
    ? placement.isSplit
      ? placement.summary
      : placement.mode === 'remote_same_peer'
        ? placement.targetDeviceLabel
        : ''
    : remoteDevice;
  const statusKey = task ? `taskStatus_${task.status}` : '';
  const statusLabel = task
    ? translate(lang, statusKey) === statusKey
      ? task.status
      : t(statusKey)
    : '';
  const kindKey = task ? `taskKind_${task.kind}` : '';
  const kindLabel = task
    ? translate(lang, kindKey) === kindKey
      ? task.kind
      : t(kindKey)
    : '';
  const tone = task ? taskStatusTone(task.status) : 'busy';
  const elapsed = task ? formatDurationMs(taskElapsedMs(task, nowMs)) : '';
  const diffCount = diff?.files.length || 0;
  const showErrorBanner = Boolean(
    task?.error &&
      task.status !== 'paused_quota' &&
      !chatItems.some((it) => it.kind === 'error' && it.text === task.error)
  );

  let lastStampTs = 0;

  return (
    <div className="stage-file-wrap" style={botAccentStyle}>
      <div className="subchat-shell">
        <header className="subchat-hd">
          <div className="subchat-hd-who">
            <BotAvatar
              id={avatarSeed}
              bots={bots}
              busy={running}
              subBot
              parentBotId={parentBotId}
              className="subchat-hd-av"
            />
            <div className="subchat-hd-meta">
              <div className="subchat-hd-title-row">
                <span className="subchat-hd-name" title={displayName}>
                  {displayName}
                </span>
                {task && (
                  <span className={`task-pill ${tone}`}>
                    {running && <span className="task-dot pulse" />}
                    <span>{statusLabel}</span>
                  </span>
                )}
                {placement && (
                  <span
                    className={`task-pill${placement.isSplit || placement.mode === 'remote_same_peer' ? ' device' : ''}`}
                    title={placement.reason}
                  >
                    {placement.modeLabel}
                  </span>
                )}
              </div>
              {task && (
                <div className="subchat-hd-sub">
                  {liveTool && running
                    ? t('taskRunningTool', { tool: liveTool })
                    : [task.role || kindLabel, task.model || task.harness, headerRoutingSub || '']
                        .filter(Boolean)
                        .join(' · ')}
                </div>
              )}
            </div>
          </div>

          <div className="subchat-hd-acts">
            {task?.rippleId && onOpenRipple && (
              <button
                type="button"
                className="mp"
                onClick={() => onOpenRipple(task.rippleId!)}
              >
                {t('subBotOpenRipple')}
              </button>
            )}
            {hasWorktreeInfo && (
              <button
                type="button"
                className="mp"
                onClick={openInspector}
              >
                {diffCount > 0
                  ? t('subBotChangesCount', { n: diffCount })
                  : t('subBotChangesBtn')}
              </button>
            )}
            {canLand && (
              <button
                type="button"
                className="mp ok"
                disabled={landing}
                onClick={openLandConfirm}
              >
                {t('taskLandAction')}
              </button>
            )}
            {task && active && task.status !== 'waiting' && (
              <button
                type="button"
                className="mp bad"
                disabled={cancelling}
                onClick={() => void handleCancel()}
              >
                {t('taskCancelBtn')}
              </button>
            )}
            {task && (
              <button
                type="button"
                className="ghost"
                aria-label={t('subBotDetailsBtn')}
                title={t('subBotDetailsBtn')}
                onClick={openInspector}
              >
                <svg
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <circle cx="12" cy="12" r="9" />
                  <path d="M12 16v-4M12 8h.01" />
                </svg>
              </button>
            )}
          </div>
        </header>

        <div
          ref={chatColRef}
          className={`chat-col${dragging ? ' dragging' : ''}`}
          onDragEnter={(e) => {
            if (!canCompose || !hasTransferFiles(e.dataTransfer)) return;
            e.preventDefault();
            dragDepthRef.current += 1;
            setDragging(true);
          }}
          onDragOver={(e) => {
            if (!canCompose || !hasTransferFiles(e.dataTransfer)) return;
            e.preventDefault();
            try {
              e.dataTransfer.dropEffect = 'copy';
            } catch {}
          }}
          onDragLeave={() => {
            if (dragDepthRef.current <= 0) return;
            dragDepthRef.current -= 1;
            if (dragDepthRef.current === 0) setDragging(false);
          }}
          onDrop={(e) => {
            if (!canCompose || !hasTransferFiles(e.dataTransfer)) return;
            e.preventDefault();
            dragDepthRef.current = 0;
            setDragging(false);
            void extractDroppedFilesAsync(e.nativeEvent).then((files) => {
              if (files.length > 0) {
                handleUploadFiles(files);
              }
            });
          }}
        >
          <div ref={scrollRef} className="subchat-body" onScroll={handleScroll}>
            <div className="subchat-inner">
              {!task ? (
                <div className="ws-empty">{err || t('loadingEllipsis')}</div>
              ) : (
                <>
                  {diffErr && <div className="msg-err">{diffErr}</div>}
                  {renderLandConflictBanner()}

                  {(() => {
                    const subBotLiveEl = running ? (
                      <div key="subchat-live" className="subchat-live">
                        <div className="subchat-live-hd">
                          <BotAvatar
                            id={avatarSeed}
                            bots={bots}
                            busy
                            subBot
                            parentBotId={parentBotId}
                            className="subchat-live-av"
                          />
                          <span className="subchat-live-status">
                            {liveTool
                              ? t('taskRunningTool', { tool: liveTool })
                              : t('subBotWorking')}
                          </span>
                        </div>
                        {liveTail.trim() && (
                          <div
                            className="subchat-prose md"
                            dangerouslySetInnerHTML={{
                              __html: renderMarkdownHtml(liveTail, t('copy'), {
                                details: t('mdDetails'),
                                image: t('mdImage'),
                              }),
                            }}
                          />
                        )}
                      </div>
                    ) : null;
                    const subBotLiveIdx = running ? findSubBotLiveInsertIndex(chatItems) : chatItems.length;
                    return (
                      <>
                        {chatItems.map((item, idx) => {
                          const liveBefore = subBotLiveEl && idx === subBotLiveIdx ? subBotLiveEl : null;
                          let stampEl: React.ReactNode = null;
                          if (item.createdAt) {
                            const ts = Date.parse(item.createdAt) || 0;
                            if (ts > 0 && (!lastStampTs || ts - lastStampTs > 300000)) {
                              const lbl = formatStamp(item.createdAt, lang);
                              if (lbl) stampEl = <div className="stamp">{lbl}</div>;
                              lastStampTs = ts;
                            }
                          }

                          if (item.kind === 'user') {
                            const userImages = (item.media || []).filter(isImageMedia);
                            const userFiles = (item.media || []).filter((x) => !isImageMedia(x));
                            const hasText = Boolean(item.text && item.text.trim());
                            const showBox = hasText || userFiles.length > 0;
                            return (
                              <React.Fragment key={item.id}>
                                {liveBefore}
                                {stampEl}
                                <div className="subchat-turn me">
                                  {userImages.length > 0 && (
                                    <UserImageThumbs
                                      media={item.media}
                                      lang={lang}
                                      align="start"
                                      onPreviewImage={setPreviewImg}
                                    />
                                  )}
                                  {showBox ? (
                                    <div className="subchat-prompt-box">
                                      <div className="subchat-prompt-hd">
                                        <span className="subchat-prompt-who">
                                          {item.delegated ? t('subBotRoleDelegated') : t('subBotYou')}
                                        </span>
                                        {!item.delegated && (
                                          <span
                                            className={`msg-steer-status is-inline${item.botReadAt ? ' is-read' : ''}`}
                                          >
                                            {item.botReadAt && (
                                              <svg
                                                viewBox="0 0 24 24"
                                                fill="none"
                                                stroke="currentColor"
                                                strokeWidth="2"
                                                strokeLinecap="round"
                                                strokeLinejoin="round"
                                                aria-hidden="true"
                                              >
                                                <path d="M5 13l4.5 4.5L19 8" />
                                              </svg>
                                            )}
                                            <span>
                                              {item.botReadAt
                                                ? t('queueSteerRead')
                                                : item.steered
                                                  ? t('queueSteerUnread')
                                                  : t('msgBotUnread')}
                                            </span>
                                          </span>
                                        )}
                                        {item.time && <span className="subchat-prompt-time">{item.time}</span>}
                                      </div>
                                      {hasText && (
                                        userImages.length > 0 ? (
                                          <div className="subchat-prompt-text">
                                            <UserMessageText
                                              text={item.text}
                                              media={item.media}
                                              lang={lang}
                                              onPreviewImage={setPreviewImg}
                                            />
                                          </div>
                                        ) : (
                                          <div className="subchat-prompt-text">{item.text}</div>
                                        )
                                      )}
                                      {userFiles.length > 0 && (
                                        <MessageAttachments
                                          media={userFiles}
                                          hideImages
                                          lang={lang}
                                          onPreviewImage={setPreviewImg}
                                        />
                                      )}
                                    </div>
                                  ) : (
                                    <div className="subchat-turn-foot">
                                      <span>{item.delegated ? t('subBotRoleDelegated') : t('subBotYou')}</span>
                                      {item.time && <span>{item.time}</span>}
                                    </div>
                                  )}
                                </div>
                              </React.Fragment>
                            );
                          }

                          if (item.kind === 'steps') {
                            const open = Boolean(expandedSteps[item.id]);
                            const uniqTools = Array.from(new Set(item.tools));
                            const summary =
                              uniqTools.length > 0
                                ? t('subBotToolsSummary', {
                                    n: item.tools.length,
                                    preview: uniqTools.slice(0, 3).join(', '),
                                  })
                                : t('subBotStepsSummary', { n: item.entries.length });
                            return (
                              <React.Fragment key={item.id}>
                                {liveBefore}
                                {stampEl}
                                <div className="subchat-steps">
                            <button
                              type="button"
                              className={`subchat-steps-btn${open ? ' open' : ''}`}
                              aria-expanded={open}
                              onClick={() =>
                                setExpandedSteps((prev) => ({ ...prev, [item.id]: !prev[item.id] }))
                              }
                            >
                              <svg
                                viewBox="0 0 24 24"
                                fill="none"
                                stroke="currentColor"
                                strokeWidth="2"
                                strokeLinecap="round"
                                strokeLinejoin="round"
                              >
                                <path d="m9 18 6-6-6-6" />
                              </svg>
                              <span>{summary}</span>
                            </button>
                            {open && (
                              <div className="subchat-steps-list">
                                {item.entries.map((e) => (
                                  <div key={e.seq} className="subchat-step-row">
                                    <span className="subchat-step-txt">{e.text}</span>
                                    <span className="subchat-step-time">{e.time}</span>
                                  </div>
                                ))}
                              </div>
                            )}
                          </div>
                        </React.Fragment>
                      );
                    }

                    if (item.kind === 'error') {
                      return (
                        <React.Fragment key={item.id}>
                          {stampEl}
                          <div className="task-drawer-err">{item.text}</div>
                        </React.Fragment>
                      );
                    }

                    return (
                      <React.Fragment key={item.id}>
                        {stampEl}
                        <div className="subchat-turn bot">
                          {item.text && (
                            <div
                              className="subchat-prose md"
                              data-task-id={taskId}
                              dangerouslySetInnerHTML={{
                                __html: renderMarkdownHtml(item.text, t('copy'), {
                                  details: t('mdDetails'),
                                  image: t('mdImage'),
                                  run: canUseTerminal ? t('terminalRun') : undefined,
                                }),
                              }}
                            />
                          )}
                          {item.media && item.media.length > 0 && (
                            <MessageAttachments
                              media={item.media}
                              lang={lang}
                              onPreviewImage={setPreviewImg}
                            />
                          )}
                          {(item.time || item.text) && (
                            <div className="subchat-turn-foot">
                              {item.time && <span>{item.time}</span>}
                              {item.text && (
                                <button
                                  type="button"
                                  className="subchat-copy-btn"
                                  onClick={() => handleCopyReply(item.id, item.text)}
                                >
                                  {copiedMsgId === item.id ? t('copied') : t('copy')}
                                </button>
                              )}
                            </div>
                          )}
                        </div>
                      </React.Fragment>
                    );
                  })}
                        {subBotLiveEl && subBotLiveIdx >= chatItems.length ? subBotLiveEl : null}
                      </>
                    );
                  })()}

                  {loadingEvents && chatItems.length === 0 && !running && (
                    <div className="task-drawer-empty">{t('loadingEllipsis')}</div>
                  )}

                  {task.status === 'waiting_approval' &&
                    (matchingApproval ? (
                      <ApprovalCard
                        approval={matchingApproval}
                        lang={lang}
                        onReply={onReplyApproval}
                      />
                    ) : (
                      <div className="note">{t('taskWaitingApprovalHint')}</div>
                    ))}

                  {task.status === 'waiting_question' &&
                    (matchingQuestion ? (
                      <QuestionCard
                        question={matchingQuestion}
                        lang={lang}
                        onReply={onReplyQuestion}
                      />
                    ) : (
                      <div className="note">{t('taskWaitingQuestionHint')}</div>
                    ))}

                  {(task.status === 'waiting_secret' || matchingSecret) &&
                    (matchingSecret ? (
                      <SecretRequestCard
                        request={matchingSecret}
                        bots={bots}
                        lang={lang}
                        showTaskOrigin={false}
                        onRespond={onRespondSecret}
                      />
                    ) : (
                      <div className="note">{t('taskWaitingSecretHint')}</div>
                    ))}

                  {task.status === 'waiting_takeover' && (() => {
                    const resolvedTakeoverTarget = resolveTakeoverTarget(matchingTakeover, task);
                    return (
                    <div className="task-drawer-takeover">
                      <div className="task-drawer-takeover-head">
                        <span className="task-pill busy">{t('takeoverWaitingBadge')}</span>
                        {resolvedTakeoverTarget !== 'local' && (
                          <span className="task-drawer-takeover-target">{resolvedTakeoverTarget}</span>
                        )}
                      </div>
                      <div className="task-drawer-takeover-msg">
                        {matchingTakeover?.reason || t('taskWaitingTakeoverHint')}
                      </div>
                      <div className="task-drawer-takeover-acts">
                        <button
                          type="button"
                          className="btn"
                          onClick={() => onOpenDesktopTarget(resolvedTakeoverTarget)}
                        >
                          {t('taskOpenDesktop')}
                        </button>
                        {matchingTakeover && (
                          <button
                            type="button"
                            className="btn go"
                            onClick={() => void onResolveTakeover(matchingTakeover)}
                          >
                            {t('taskResumeAI')}
                          </button>
                        )}
                      </div>
                    </div>
                    );
                  })()}

                  {task.status === 'paused_quota' && (
                    <div className="subchat-quota-card">
                      <div className="subchat-quota-msg">
                        {task.error || t('subBotQuotaPausedHint')}
                      </div>
                      <button
                        type="button"
                        className="btn go ripple-mini-btn"
                        onClick={() => setOpenSettingsTrigger((n) => n + 1)}
                      >
                        {t('subBotSwitchModelBtn')}
                      </button>
                    </div>
                  )}

                  {showErrorBanner && <div className="task-drawer-err">{task.error}</div>}
                  <QueuedTray
                    variant="subbot"
                    items={task.queuedItems ?? []}
                    queuedCount={task.queued ?? 0}
                    queueHeld={Boolean(task.queueHeld)}
                    running={running}
                    supportsSteer={Boolean(task.supportsSteer)}
                    lang={lang}
                    inDesktopSidebar
                    onResume={async () => {
                      const updated = await resumeTaskQueue(task.id);
                      onTaskUpdated(updated);
                    }}
                    onSteerItem={async (itemId) => {
                      const updated = await steerTaskQueueItem(task.id, itemId);
                      onTaskUpdated(updated);
                      if (updated.appliedMode === 'queued_front') {
                        onToast(t('queueDegradedHint'));
                      }
                    }}
                    onEditItem={async (itemId, text) => {
                      const res = await updateTaskQueueItem(task.id, itemId, text);
                      if (res.task) onTaskUpdated(res.task);
                    }}
                    onDeleteItem={async (itemId) => {
                      const updated = await deleteTaskQueueItem(task.id, itemId);
                      onTaskUpdated(updated);
                    }}
                  />
                  <div ref={threadEndRef} />
                </>
              )}
            </div>
          </div>

          <button
            type="button"
            className={`subchat-scroll-btn${showScrollBottom ? ' show' : ''}`}
            aria-hidden={!showScrollBottom}
            tabIndex={showScrollBottom ? 0 : -1}
            aria-label={t('jumpToLatest')}
            title={t('jumpToLatest')}
            onClick={handleJumpToBottom}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2.2"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <path d="M12 5v14M5 12l7 7 7-7" />
            </svg>
          </button>

          {task && canCompose && virtualBot && (
            <ChatComposer
              topDock={err ? <div className="msg-err" role="alert">{err}</div> : null}
              composerWrapRef={composerWrapRef}
              fileInputRef={fileInputRef}
              inputRef={inputRef}
              acRef={acRef}
              inDesktopSidebar
              activeBot={virtualBot}
              settings={settings}
              harnesses={effectiveHarnesses}
              models={models}
              modelNames={modelNames}
              lang={lang}
              draft={draft}
              dragging={dragging}
              attachments={attachments}
              canSend={canSend}
              stopMode={stopMode}
              availableModes={availableModes}
              currentMode={currentMode}
              modeBusy={modeBusy}
              acContext={acContext}
              acOpen={acOpen}
              acIndex={acIndex}
              acListLen={acListLen}
              canChangeMode
              filteredCommands={filteredCommands}
              mentionItems={mentionItems}
              placeholder={subBotComposerPlaceholder(task, t)}
              openSettingsTrigger={openSettingsTrigger}
              allowWorkspaceSandbox={false}
              running={running}
              supportsSteer={Boolean(task.supportsSteer)}
              queueHeld={Boolean(task.queueHeld)}
              queuedCount={task.queued ?? 0}
              queuedItems={task.queuedItems ?? []}
              defaultRunningSendMode={settings?.defaultRunningSendMode}
              onResumeQueue={async () => {
                const updated = await resumeTaskQueue(task.id);
                onTaskUpdated(updated);
              }}
              onSteerQueueItem={async (itemId) => {
                const updated = await steerTaskQueueItem(task.id, itemId);
                onTaskUpdated(updated);
                if (updated.appliedMode === 'queued_front') {
                  onToast(t('queueDegradedHint'));
                }
              }}
              onEditQueueItem={async (itemId, text) => {
                const res = await updateTaskQueueItem(task.id, itemId, text);
                if (res.task) onTaskUpdated(res.task);
              }}
              onDeleteQueueItem={async (itemId) => {
                const updated = await deleteTaskQueueItem(task.id, itemId);
                onTaskUpdated(updated);
              }}
              onSetDraft={setDraft}
              onSetCursorPos={setCursorPos}
              onSetDragging={setDragging}
              onSetAcDismissed={setAcDismissed}
              onSetAcIndex={setAcIndex}
              onUploadFiles={handleUploadFiles}
              onRemoveAttachment={removeAttachment}
              onRetryAttachment={retryAttachment}
              onSend={handleComposerSend}
              onSwitchMode={handleSwitchMode}
              onLoadModels={onLoadModels}
              onUpdateBotRuntime={handleUpdateRuntime}
              onApplySlashCommand={applySlashCommand}
              onApplyMention={applyMention}
            />
          )}
          {!canCompose && task && err && (
            <div className="subchat-err-bar">
              <div className="msg-err" role="alert">
                {err}
              </div>
            </div>
          )}
          {dragging && (
            <div className="chat-drop-overlay" aria-hidden="true">
              <span>{t('dropFilesHint')}</span>
            </div>
          )}
        </div>

        {inspectorOpen && task && (
          <div
            className="subchat-sheet-shade"
            role="dialog"
            aria-modal="true"
            aria-label={t('subBotDetailsTitle')}
            onClick={(e) => {
              if (e.target === e.currentTarget) setInspectorOpen(false);
            }}
          >
            <div className="subchat-sheet">
              <div className="subchat-sheet-hd">
                <div className="subchat-sheet-who">
                  <BotAvatar
                    id={avatarSeed}
                    bots={bots}
                    busy={running}
                    subBot
                    parentBotId={parentBotId}
                    className="subchat-hd-av"
                  />
                  <div>
                    <div className="subchat-sheet-title">{displayName}</div>
                    <div className="subchat-hd-sub">{t('subBotDetailsTitle')}</div>
                  </div>
                </div>
                <button
                  type="button"
                  className="ghost"
                  aria-label={t('close')}
                  onClick={() => setInspectorOpen(false)}
                >
                  <svg
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="2.2"
                    strokeLinecap="round"
                  >
                    <path d="M18 6 6 18M6 6l12 12" />
                  </svg>
                </button>
              </div>

              <div className="subchat-sheet-body">
                {hasWorktreeInfo && (
                  <section className="stage-task-diff">
                    <div className="sec row-between">
                      <span>{t('taskDiffTitle')}</span>
                      <div className="row-inline-sm">
                        <button
                          type="button"
                          className="mp"
                          disabled={diffLoading}
                          onClick={() => {
                            setLandConflict(null);
                            void loadDiff();
                          }}
                        >
                          {t('taskDiffRefresh')}
                        </button>
                        {canLand && (
                          <button
                            type="button"
                            className="mp ok"
                            disabled={landing}
                            onClick={openLandConfirm}
                          >
                            {t('taskLandAction')}
                          </button>
                        )}
                        {!active && (hasActiveWorktree || Boolean(diff?.checkpointRef || task.checkpointRef)) && (
                          <button
                            type="button"
                            className="mp bad"
                            disabled={rollingBack}
                            onClick={openRollbackConfirm}
                          >
                            {t('taskRollbackBtn')}
                          </button>
                        )}
                      </div>
                    </div>
                    {diffErr && <div className="msg-err">{diffErr}</div>}
                    {renderLandConflictBanner()}
                    {diffLoading && !diff ? (
                      <div className="task-drawer-empty">{t('loadingEllipsis')}</div>
                    ) : !diff || (diff.files.length === 0 && !diff.patch) ? (
                      <div className="task-drawer-empty">{t('taskDiffEmpty')}</div>
                    ) : (
                      <div className="stage-diff-box">
                        {diff.truncated && (
                          <div className="stage-diff-truncated">{t('taskDiffTruncated')}</div>
                        )}
                        {diff.files.length > 0 && (
                          <div className="stage-diff-files">
                            {diff.files.map((f) => (
                              <div key={f.path} className="stage-diff-file">
                                <span className="stage-diff-st">{f.status || 'M'}</span>
                                <span className="stage-diff-path">{f.path}</span>
                                <span className="stage-diff-stat">
                                  {f.binary ? (
                                    'BIN'
                                  ) : (
                                    <>
                                      {typeof f.additions === 'number' && f.additions > 0
                                        ? `+${f.additions}`
                                        : ''}
                                      {typeof f.deletions === 'number' && f.deletions > 0
                                        ? ` -${f.deletions}`
                                        : ''}
                                    </>
                                  )}
                                </span>
                              </div>
                            ))}
                          </div>
                        )}
                        {diff.patch && (
                          <>
                            <button
                              type="button"
                              className="mp"
                              onClick={() => setPatchOpen((v) => !v)}
                            >
                              {patchOpen ? t('taskDiffHidePatch') : t('taskDiffShowPatch')}
                            </button>
                            {patchOpen && <pre className="stage-diff-patch">{diff.patch}</pre>}
                          </>
                        )}
                      </div>
                    )}
                  </section>
                )}

                <div className="sec">{t('subBotDetailsBtn')}</div>
                <dl className="kv stage-task-kv">
                  {placement ? (
                    <>
                      <div>
                        <dt>{t('taskRoutingLabel')}</dt>
                        <dd title={placement.reason}>
                          {placement.isSplit
                            ? `${placement.summary} · ${placement.modeLabel}`
                            : placement.modeLabel}
                        </dd>
                      </div>
                      <div>
                        <dt>{t('taskRoutingAgentHost')}</dt>
                        <dd>{placement.agentHostLabel}</dd>
                      </div>
                      <div>
                        <dt>{t('taskRoutingTargetDevice')}</dt>
                        <dd>{placement.targetDeviceLabel}</dd>
                      </div>
                    </>
                  ) : (
                    <div>
                      <dt>{t('taskMetaDevice')}</dt>
                      <dd>{remoteDevice || t('taskLocalDevice')}</dd>
                    </div>
                  )}
                  {task.harness && (
                    <div>
                      <dt>{t('taskMetaHarness')}</dt>
                      <dd>{task.harness}</dd>
                    </div>
                  )}
                  {task.model && (
                    <div>
                      <dt>{t('taskMetaModel')}</dt>
                      <dd>{task.model}</dd>
                    </div>
                  )}
                  {task.permissionMode &&
                    (() => {
                      const mode = normalizePermissionMode(task.permissionMode);
                      return (
                        <div>
                          <dt>{t('taskMetaMode')}</dt>
                          <dd>{mode ? t(`permMode_${mode}`) : task.permissionMode}</dd>
                        </div>
                      );
                    })()}
                  {task.isolation && (
                    <div>
                      <dt>{t('taskMetaIsolation')}</dt>
                      <dd>{task.isolation}</dd>
                    </div>
                  )}
                  {worktreeBranch && (
                    <div>
                      <dt>{t('taskWorktreeBranch')}</dt>
                      <dd className="mono">{worktreeBranch}</dd>
                    </div>
                  )}
                  {worktreePath && (
                    <div>
                      <dt>{t('taskWorktreePath')}</dt>
                      <dd className="mono">{worktreePath}</dd>
                    </div>
                  )}
                  {task.workdir && (
                    <div>
                      <dt>{t('taskMetaWorkdir')}</dt>
                      <dd className="mono">{task.workdir}</dd>
                    </div>
                  )}
                  <div>
                    <dt>{t('taskMetaDelivery')}</dt>
                    <dd>{task.delivery}</dd>
                  </div>
                  {elapsed && (
                    <div>
                      <dt>{t('taskMetaDuration')}</dt>
                      <dd>{elapsed}</dd>
                    </div>
                  )}
                  {(task.costUsd || 0) > 0 && (
                    <div>
                      <dt>{t('taskMetaCost')}</dt>
                      <dd>${Number(task.costUsd).toFixed(4)}</dd>
                    </div>
                  )}
                  {((task.inputTokens || 0) > 0 || (task.outputTokens || 0) > 0) && (
                    <div>
                      <dt>{t('taskMetaTokens')}</dt>
                      <dd>{`${task.inputTokens || 0} / ${task.outputTokens || 0}`}</dd>
                    </div>
                  )}
                </dl>
              </div>
            </div>
          </div>
        )}

        {actionConfirm && task && (
          <div
            className="dlg-wrap open"
            role="dialog"
            aria-modal="true"
            aria-labelledby="taskActionConfirmTitle"
            onMouseDown={(e) => {
              if (e.target === e.currentTarget && !landing && !rollingBack) {
                setActionConfirm(null);
              }
            }}
          >
            <div className="dlg sm">
              <div className="dlg-h">
                <div>
                  <h3 id="taskActionConfirmTitle">
                    {actionConfirm === 'land'
                      ? t('taskLandConfirmTitle', { title: task.title || task.alias || task.id })
                      : t('taskRollbackConfirmTitle', { title: task.title || task.id })}
                  </h3>
                </div>
              </div>
              <div className="dlg-b">
                <p>
                  {actionConfirm === 'land'
                    ? t('taskLandConfirmDesc')
                    : t('taskRollbackConfirmDesc')}
                </p>
                {hasActiveWorktree && (
                  <label className="worktree-check">
                    <input
                      type="checkbox"
                      checked={removeWorktreeOpt}
                      disabled={landing || rollingBack}
                      onChange={(e) => setRemoveWorktreeOpt(e.target.checked)}
                    />
                    <span>
                      {actionConfirm === 'land'
                        ? t('taskLandRemoveWorktree')
                        : t('taskRollbackRemoveWorktree')}
                    </span>
                  </label>
                )}
              </div>
              <div className="dlg-f">
                <button
                  type="button"
                  className="btn"
                  disabled={landing || rollingBack}
                  onClick={() => setActionConfirm(null)}
                >
                  {t('cancel')}
                </button>
                <button
                  type="button"
                  className={`btn ${actionConfirm === 'land' ? 'go' : 'bad'}`}
                  disabled={landing || rollingBack}
                  onClick={() =>
                    actionConfirm === 'land'
                      ? void executeLand(hasActiveWorktree && removeWorktreeOpt)
                      : void executeRollback(hasActiveWorktree && removeWorktreeOpt)
                  }
                >
                  {actionConfirm === 'land' ? t('taskLandAction') : t('taskRollbackBtn')}
                </button>
              </div>
            </div>
          </div>
        )}

        {previewImg && (
          <div
            className="img-lightbox"
            role="dialog"
            aria-modal="true"
            aria-label={previewImg.alt || previewImg.name || t('imageAltFallback')}
            onClick={() => setPreviewImg(null)}
          >
            <img
              src={previewImg.url}
              alt={previewImg.alt || previewImg.name || t('imageAltFallback')}
              onClick={(e) => e.stopPropagation()}
            />
          </div>
        )}
      </div>
    </div>
  );
};
