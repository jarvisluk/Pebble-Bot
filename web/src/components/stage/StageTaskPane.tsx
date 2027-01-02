import '../../styles/features/panel-settings.css';
import React, { Suspense, lazy, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'; import type { BotPermissionModeValue, BotStatus, BotTask, BotTaskEvent, ConfirmOptions, DeferredWakeup, DesktopTarget, HarnessInfo, MessageMedia, MessageReplyTo, NodeInfo, PendingApproval, PendingAttachment, PendingQuestion, PendingSecretRequest, PermissionMode, QueuedItem, ResolvedLang, ResolvedUIMode, Ripple, SecretRespondPayload, SettingsData, TakeoverRequest, TaskDiffResult, TaskLandResult } from '../../types'; import { APIError, cancelWakeup, fireWakeupNow, formatSendError, listWakeups, SEND_MESSAGE_TIMEOUT_MS, uploadBotAttachment } from '../../lib/api';
import { cancelTask, deleteTaskQueueItem, fetchTask, fetchTaskDiff, fetchTaskEvents, keepWaitingTask, landTask, redispatchTask, resumeTask, resumeTaskQueue, rollbackTask, sendToTask, steerTaskQueueItem, updateTask, updateTaskQueueItem } from '../../lib/apiStage'; import { buildOutboxAttachments, chatOutboxStore, classifySendResponse, generateClientMsgId, localOutboxMessageId, outboxAttachmentsToMedia, projectTaskOutboxItems, type TaskOutboxItem } from '../../lib/chatOutbox'; import { computeVisibleUserStatusFlags, filterUnpersistedQueuedItems, findSubBotLiveInsertIndex, resolveUserMessageStatusGroupKey, type DurableUserMessageStatus } from '../../lib/chatTimeline'; import { chatDraftStore, taskDraftKey } from '../../lib/chatDrafts'; import { clampPermissionMode, normalizePermissionMode, resolveHarnessPermissionModes } from '../../lib/composerModel'; import { DEFAULT_CONTEXT_WINDOW_TOKENS } from '../../lib/contextStats'; import { formatPermissionClampBannerText, formatPermissionClampDetailText, parsePermissionClampPayload, resolveTaskPermissionClamp } from '../../lib/permissionClamp'; import { formatTaskEventNoticePayload, formatTaskEventStatusText, formatTaskReasonCode, formatTaskStatusReason, localizeTaskApprovalDecision, localizeTaskReasonText, localizeTaskTakeoverState } from '../../lib/taskLocalizedNotice'; import { extractBoundedChunkDelta, extractPersistedTurnChunks, MAX_TASK_CHUNK_CHARS, mergeTaskEventsBySeq, reconcileLiveTailWithPersisted } from '../../lib/hubSync'; import { translate } from '../../lib/i18n'; import { extractDroppedFilesAsync, hasTransferFiles } from '../../lib/composerFiles'; import { isComposerAttachmentDrag } from '../../lib/composerAttachmentActions'; import { renderMarkdownHtml } from '../../lib/markdown'; import { prefersReducedMotion } from '../../lib/reducedMotion'; import { botColor, botThemeVars, formatClockTime, formatDurationMs, parseIsoMs } from '../../lib/theme';
import { canSendToTask, effectiveTaskStatusKey, effectiveTaskStatusTone, findTaskTakeover, formatTaskCurrentAction, formatTaskPlacement, formatTaskProgressAgo, isSubBotRunning, isTaskActive, isTaskPendingSummary, isTaskStalled, resolveRemoteDeviceName, resolveTakeoverDeviceName, resolveTakeoverTarget, resolveTaskHostBadge, subBotAvatarSeed, subBotComposerPlaceholder, subBotLabel, taskElapsedMs } from '../../lib/tasks'; import { buildTaskStreamImageGallery, deriveImageFileName, findGalleryIndexByMedia, findGalleryIndexByUrl, galleryItemFromMedia, type ImageGalleryItem } from '../../lib/imageGallery'; import { ApprovalCard } from '../ApprovalCard'; import { BotAvatar } from '../BotAvatar'; import { ChatComposerController } from '../chat/ChatComposerController'; import { QueuedTray } from '../chat/QueuedTray'; import { WakeupModal } from '../chat/WakeupModal'; const ImageLightbox = lazy(() => import('../chat/ImageLightbox').then((m) => ({ default: m.ImageLightbox }))); const TextAttachmentPreviewModal = lazy(() => import('../chat/TextAttachmentPreviewModal').then((m) => ({ default: m.TextAttachmentPreviewModal }))); import type { BotRuntimePatch } from '../chat/ChatSettingsPopover'; import { QuestionCard } from '../QuestionCard'; import { SecretRequestCard } from '../SecretRequestCard'; import { StageTaskStreamRow, type ChatStreamItem, type StepEntry } from './StageTaskStreamRow'; const EMPTY_MODELS: Record<string, string[]> = {}; const EMPTY_MODEL_NAMES: Record<string, Record<string, string>> = {}; const EMPTY_QUEUED_ITEMS: QueuedItem[] = []; const EMPTY_WAKEUPS: DeferredWakeup[] = []; const EMPTY_TASKS_MAP: Record<string, BotTask[]> = {}; const INITIAL_TASK_VISIBLE_LIMIT = 80; const TASK_VISIBLE_STEP = 80;
interface StageTaskPaneProps {
  taskId: string;
  task: BotTask | null;
  bots: BotStatus[];
  tasksMap?: Record<string, BotTask[]>;
  wakeups?: DeferredWakeup[];
  onWakeupsChange?: (targetKind: 'bot' | 'task', targetId: string, wakeups: DeferredWakeup[]) => void;
  onSelectBot?: (id: string) => void;
  onInspectTask?: (taskId: string) => void;
  nodes: NodeInfo[];
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  resolvedUiMode?: ResolvedUIMode;
  contextWindowTokens?: number;
  liveTool?: string;
  liveChunk?: string;
  liveToolEvents?: BotTaskEvent[];
  taskRefreshSeq: number;
  approvals: PendingApproval[];
  questions: PendingQuestion[];
  secrets: PendingSecretRequest[];
  takeovers: TakeoverRequest[];
  desktopTargets?: DesktopTarget[];
  selfDeviceName?: string;
  canUseTerminal?: boolean;
  serverSupportsClientMsgIDEcho?: boolean;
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
  onResolveTakeover: (to: TakeoverRequest, opts?: { cancelled?: boolean }) => Promise<void>;
  onOpenDesktopTarget: (target: string) => void;
  onOpenDeviceSettings?: (deviceId?: string) => void;
  onOpenMediaFile?: (media: MessageMedia) => void;
}
interface LandConflictInfo { message: string; conflicts: string[]; branch?: string; } function formatLandSuccessToast(res: TaskLandResult, t: (k: string, vars?: Record<string, string | number>) => string): string { if (res.clean) return t('taskLandClean'); const count = res.appliedFiles?.length ?? 0; if (res.targetBranch) { return t('taskLandDoneBranch', { n: count, branch: res.targetBranch }); } if (Array.isArray(res.appliedFiles)) { return t('taskLandDone', { n: count }); } return t('taskLandOk'); }
function parseEventMedia(raw: unknown): MessageMedia[] | undefined { if (!Array.isArray(raw) || raw.length === 0) return undefined; const out: MessageMedia[] = []; for (const item of raw) { if (!item || typeof item !== 'object') continue; const m = item as Record<string, unknown>; const id = typeof m.id === 'string' ? m.id : ''; const url = typeof m.url === 'string' ? m.url : ''; if (!id && !url) continue; out.push({ id: id || url, kind: m.kind === 'image' ? 'image' : 'file', url: url || `/api/media/${encodeURIComponent(id)}`, mimeType: typeof m.mimeType === 'string' ? m.mimeType : undefined, name: typeof m.name === 'string' ? m.name : undefined, size: typeof m.size === 'number' ? m.size : undefined, alt: typeof m.alt === 'string' ? m.alt : undefined }); } return out.length > 0 ? out : undefined; }
export const StageTaskPane: React.FC<StageTaskPaneProps> = React.memo(({ taskId, task, bots, tasksMap = EMPTY_TASKS_MAP, wakeups, onWakeupsChange, onSelectBot, onInspectTask, nodes, settings, harnesses, models = EMPTY_MODELS, modelNames = EMPTY_MODEL_NAMES, resolvedUiMode, contextWindowTokens = DEFAULT_CONTEXT_WINDOW_TOKENS, liveTool, liveChunk = '', liveToolEvents, taskRefreshSeq, approvals, questions, secrets, takeovers, desktopTargets, selfDeviceName, canUseTerminal = false, serverSupportsClientMsgIDEcho = false, lang, onToast, onConfirm, onTaskUpdated, onOpenRipple, onLoadModels, onReplyApproval, onReplyQuestion, onRespondSecret, onResolveTakeover, onOpenDesktopTarget, onOpenDeviceSettings, onOpenMediaFile }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const [events, setEvents] = useState<BotTaskEvent[]>([]); const [loadingEvents, setLoadingEvents] = useState(false); const [liveTail, setLiveTail] = useState(''); const [wakeupModal, setWakeupModal] = useState<{ initialPrompt: string; initialMode: 'dep' | 'timer'; } | null>(null); const pendingWakeups = wakeups ?? task?.pendingWakeups ?? EMPTY_WAKEUPS; const onWakeupsChangeRef = useRef(onWakeupsChange); onWakeupsChangeRef.current = onWakeupsChange; const draftKey = taskDraftKey(taskId); const [dragging, setDragging] = useState(false); const dragDepthRef = useRef(0); const uploadFilesRef = useRef<((files: FileList | File[]) => void) | null>(null); const mountedRef = useRef(true); const activeTaskIdRef = useRef(taskId); activeTaskIdRef.current = taskId; const incrementalInFlightRef = useRef(false); const incrementalPendingRef = useRef(false); const [cancelling, setCancelling] = useState(false); const [recoveryBusy, setRecoveryBusy] = useState(false); const [modeBusy, setModeBusy] = useState(false); const [diff, setDiff] = useState<TaskDiffResult | null>(null); const [diffLoading, setDiffLoading] = useState(false); const [diffErr, setDiffErr] = useState(''); const [landConflict, setLandConflict] = useState<LandConflictInfo | null>(null); const [actionConfirm, setActionConfirm] = useState<'land' | 'rollback' | null>(null); const [removeWorktreeOpt, setRemoveWorktreeOpt] = useState(false); const [rollingBack, setRollingBack] = useState(false); const [landing, setLanding] = useState(false); const [patchOpen, setPatchOpen] = useState(false); const [err, setErr] = useState(''); const [nowMs, setNowMs] = useState(() => Date.now()); const [inspectorOpen, setInspectorOpen] = useState(false); const [expandedSteps, setExpandedSteps] = useState<Record<string, boolean>>({}); const [visibleLimit, setVisibleLimit] = useState(INITIAL_TASK_VISIBLE_LIMIT); const [lightboxState, setLightboxState] = useState<{ items: ImageGalleryItem[]; index: number } | null>(null); const [previewText, setPreviewText] = useState<MessageMedia | null>(null); const [copiedMsgId, setCopiedMsgId] = useState<string | null>(null); const [showScrollBottom, setShowScrollBottom] = useState(false); const [openSettingsTrigger, setOpenSettingsTrigger] = useState(0); const lastSeqRef = useRef(0); const prevGlobalChunkRef = useRef(''); const diffSeqRef = useRef(0); const initialLoadedRef = useRef(false); const pendingIncrementalRef = useRef(false); const initialRefreshSeqRef = useRef(0); const [initialLoadEpoch, setInitialLoadEpoch] = useState(0); const scrollRef = useRef<HTMLDivElement | null>(null); const stickToBottomRef = useRef(true); const jumpingToBottomRef = useRef(false); const jumpSettleTimerRef = useRef(0); const scrollRafRef = useRef(0); const composerHRef = useRef(20); const pendingTopRestoreRef = useRef<{ scrollHeight: number; scrollTop: number; } | null>(null); const expandingTopRef = useRef(false); const chatColRef = useRef<HTMLDivElement | null>(null); const composerWrapRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLTextAreaElement | null>(null); const threadEndRef = useRef<HTMLDivElement | null>(null); const sendingTaskClientMsgIdsRef = useRef<Set<string>>(new Set()); const onTaskUpdatedRef = useRef(onTaskUpdated); onTaskUpdatedRef.current = onTaskUpdated;
  const subscribeTaskOutbox = useCallback((cb: () => void) => (taskId ? chatOutboxStore.subscribe(`task:${taskId}`, cb) : () => {}), [taskId]);
  const getTaskOutboxSnapshot = useCallback(() => chatOutboxStore.getTaskItems(taskId), [taskId]);
  const taskOutboxItems = useSyncExternalStore(subscribeTaskOutbox, getTaskOutboxSnapshot, getTaskOutboxSnapshot);
  useEffect(() => {
    if (!taskId || events.length === 0) return;
    chatOutboxStore.reconcileTaskDurableEvents(taskId, events, { serverSupportsClientMsgIDEcho });
  }, [taskId, events, serverSupportsClientMsgIDEcho]);
  useEffect(() => {
    if (!taskId || !task) return;
    chatOutboxStore.reconcileTaskServerQueue(taskId, task.queuedItems, { queuedCount: task.queued });
  }, [taskId, task, task?.queuedItems, task?.queued]); const active = Boolean(task && isTaskActive(task.status)); const running = Boolean(task && isSubBotRunning(task.status)); const canCompose = canSendToTask(task); const hasActiveWorktree = Boolean(task && task.isolation === 'worktree' && Boolean(task.worktreePath)); const hasWorktreeInfo = Boolean(task && task.isolation !== 'temp_dir' && (hasActiveWorktree || (task.isolation !== 'worktree' && Boolean(task.checkpointRef || task.baseRef)))); const canLand = Boolean(task && hasActiveWorktree && (task.status === 'waiting' || task.status === 'completed' || task.status === 'paused_quota' || task.status === 'paused_offline')); const worktreeBranch = diff?.branch || task?.worktreeBranch || task?.branch || ''; const worktreePath = task?.isolation === 'worktree' ? diff?.worktreePath || task?.worktreePath || '' : ''; const avatarSeed = task ? subBotAvatarSeed(task) : taskId; const parentBotId = task?.botId || ''; const parentBot = useMemo(() => (parentBotId ? bots.find((b) => b.id === parentBotId) : undefined), [bots, parentBotId]); const accentColor = parentBotId ? botColor(parentBotId, bots) : task ? botColor(avatarSeed, bots) : undefined; const botAccentStyle = useMemo<React.CSSProperties | undefined>(() => (accentColor ? botThemeVars(accentColor) : undefined), [accentColor]); const displayName = task ? subBotLabel(task) : taskId; const effectiveHarnesses = harnesses ?? settings?.harnesses;
  const effectiveContextWindowTokens = parentBot?.sessionContext?.contextWindowTokens && parentBot.sessionContext.contextWindowTokens > 0 ? parentBot.sessionContext.contextWindowTokens : contextWindowTokens;
  const virtualBot = useMemo<BotStatus | undefined>(() => { if (!task) return undefined; const harnessId = task.harness || parentBot?.harness || settings?.defaultHarness || ''; const explicitModel = (task.model || '').trim(); const inheritedModel = explicitModel || parentBot?.model || ''; const perm = normalizePermissionMode(task.permissionMode) || parentBot?.permissionMode || 'auto'; return { ...(parentBot ?? { id: task.botId, name: displayName, description: '', workspace: task.workdir || '', harness: harnessId, model: inheritedModel, busy: running, sessionId: task.runtimeSessionId || '' }), id: task.id, name: displayName, harness: harnessId, model: inheritedModel, modelInherited: !explicitModel, permissionMode: perm, busy: running, session: { sessionId: task.runtimeSessionId || task.id, turnCount: 0, lastContextTokens: task.lastContextTokens ?? 0, lastContextWindowTokens: task.lastContextWindowTokens, contextWindowTokens: task.contextWindowTokens ?? task.lastContextWindowTokens }, sessionContext: parentBot?.sessionContext }; }, [task, parentBot, settings?.defaultHarness, displayName, running]); const availableModes = useMemo<PermissionMode[]>(() => resolveHarnessPermissionModes(virtualBot?.harness, effectiveHarnesses), [effectiveHarnesses, virtualBot?.harness]); const currentMode: PermissionMode = clampPermissionMode(virtualBot?.permissionMode, availableModes); useEffect(() => { if (!active) return; setNowMs(Date.now()); const intervalMs = inspectorOpen ? 1000 : 30000; const id = window.setInterval(() => { if (!document.hidden) setNowMs(Date.now()); }, intervalMs); const onVisibility = () => { if (!document.hidden) setNowMs(Date.now()); }; document.addEventListener('visibilitychange', onVisibility); return () => { window.clearInterval(id); document.removeEventListener('visibilitychange', onVisibility); }; }, [active, inspectorOpen]); useEffect(() => { if (!inspectorOpen) return; const onEsc = (e: KeyboardEvent) => { if (e.key === 'Escape' && !actionConfirm && !lightboxState && !previewText) { e.preventDefault(); e.stopPropagation(); setInspectorOpen(false); } }; document.addEventListener('keydown', onEsc, true); return () => document.removeEventListener('keydown', onEsc, true); }, [inspectorOpen, actionConfirm, lightboxState, previewText]); useEffect(() => { if (!actionConfirm) return; const onEsc = (e: KeyboardEvent) => { if (e.key === 'Escape' && !landing && !rollingBack) { e.stopPropagation(); setActionConfirm(null); } }; document.addEventListener('keydown', onEsc, true); return () => document.removeEventListener('keydown', onEsc, true); }, [actionConfirm, landing, rollingBack]);
  const syncComposerHeight = useCallback(() => {
    const el = composerWrapRef.current;
    const col = chatColRef.current;
    if (!col) return;
    if (!el) {
      composerHRef.current = 20;
      col.style.setProperty('--composer-h', '20px');
      return;
    }
    const prevH = composerHRef.current;
    const h = Math.ceil(el.getBoundingClientRect().height);
    if (h === prevH) return;
    composerHRef.current = h;
    const sc = scrollRef.current;
    const nearBottom = sc ? sc.scrollHeight - sc.scrollTop - sc.clientHeight < 160 : false;
    col.style.setProperty('--composer-h', `${h}px`);
    if (h > prevH && nearBottom && sc) {
      sc.scrollTop = sc.scrollHeight;
    }
  }, []);
  useLayoutEffect(() => {
    const el = composerWrapRef.current;
    const col = chatColRef.current;
    if (!col) return;
    if (!el) {
      composerHRef.current = 20;
      col.style.setProperty('--composer-h', '20px');
      return;
    }
    syncComposerHeight();
    const ro = new ResizeObserver(syncComposerHeight);
    ro.observe(el);
    return () => ro.disconnect();
  }, [task?.status, canCompose, syncComposerHeight]);
  const loadDiff = useCallback(async () => { if (!taskId) return; const seq = ++diffSeqRef.current; setDiffLoading(true); setDiffErr(''); try { const res = await fetchTaskDiff(taskId); if (seq !== diffSeqRef.current) return; setDiff(res); } catch (e) { if (seq !== diffSeqRef.current) return; if (e instanceof Error && e.message !== 'unauthorized') setDiffErr(e.message); } finally { if (seq === diffSeqRef.current) setDiffLoading(false); } }, [taskId]); useEffect(() => { mountedRef.current = true; const clearDrag = () => { if (dragDepthRef.current !== 0) { dragDepthRef.current = 0; setDragging(false); } }; window.addEventListener('dragend', clearDrag); window.addEventListener('drop', clearDrag); return () => { mountedRef.current = false; window.removeEventListener('dragend', clearDrag); window.removeEventListener('drop', clearDrag); }; }, []);
  useEffect(() => {
    diffSeqRef.current += 1; setDiffLoading(false); initialLoadedRef.current = false; pendingIncrementalRef.current = false; incrementalInFlightRef.current = false; incrementalPendingRef.current = false; initialRefreshSeqRef.current = taskRefreshSeq; dragDepthRef.current = 0; setDragging(false); setInspectorOpen(false); setExpandedSteps({}); setVisibleLimit(INITIAL_TASK_VISIBLE_LIMIT); pendingTopRestoreRef.current = null; expandingTopRef.current = false; setLightboxState(null); setPreviewText(null); setWakeupModal(null); setLandConflict(null); setActionConfirm(null); setRemoveWorktreeOpt(false); if (!taskId) { setEvents([]); setLiveTail(''); setDiff(null); setDiffErr(''); setPatchOpen(false); setErr(''); lastSeqRef.current = 0; prevGlobalChunkRef.current = ''; return; } let cancelled = false; lastSeqRef.current = 0; prevGlobalChunkRef.current = liveChunk; setEvents([]); setLiveTail(task?.status === 'running' && task.liveText ? task.liveText : liveChunk || ''); setDiff(null); setDiffErr(''); setPatchOpen(false); setErr(''); setLoadingEvents(true);
    Promise.all([fetchTask(taskId).then((fresh) => { if (!cancelled) { onTaskUpdatedRef.current(fresh); if (isSubBotRunning(fresh.status) && fresh.liveText) { setLiveTail((prev) => fresh.liveText!.length > prev.length ? fresh.liveText! : prev); } } return fresh; }), fetchTaskEvents(taskId, { limit: 500, excludeChunks: true }).then((evs) => { if (cancelled) return; setEvents((prev) => mergeTaskEventsBySeq(prev, evs)); const maxSeq = evs.reduce((acc, ev) => Math.max(acc, ev.seq), 0); lastSeqRef.current = Math.max(lastSeqRef.current, maxSeq); const persistedChunks = extractPersistedTurnChunks(evs); if (persistedChunks) { setLiveTail((prev) => reconcileLiveTailWithPersisted(prev, persistedChunks, false)); } initialLoadedRef.current = true; if (pendingIncrementalRef.current) { pendingIncrementalRef.current = false; setInitialLoadEpoch((n) => n + 1); } }), listWakeups({ targetKind: 'task', targetId: taskId, status: 'pending' }).then((list) => { if (!cancelled) onWakeupsChangeRef.current?.('task', taskId, list); }).catch(() => {})]) .catch((e) => { if (!cancelled) { initialLoadedRef.current = true; if (e instanceof Error && e.message !== 'unauthorized') { setErr(e.message); } } }) .finally(() => { if (!cancelled) setLoadingEvents(false); }); return () => { cancelled = true; diffSeqRef.current += 1; };
  }, [taskId]);
  useEffect(() => { if (!taskId || !liveToolEvents || liveToolEvents.length === 0) return; setEvents((prev) => mergeTaskEventsBySeq(prev, liveToolEvents)); }, [taskId, liveToolEvents]);
  const fetchIncrementalEvents = useCallback(() => {
    const tid = activeTaskIdRef.current; if (!tid) return; if (incrementalInFlightRef.current) { incrementalPendingRef.current = true; return; } incrementalInFlightRef.current = true; incrementalPendingRef.current = false;
    fetchTaskEvents(tid, { afterSeq: lastSeqRef.current, limit: 500, excludeChunks: true }) .then((more) => { if (!mountedRef.current || activeTaskIdRef.current !== tid) return; if (more.length === 0) return; setEvents((prev) => mergeTaskEventsBySeq(prev, more)); const maxSeq = more.reduce((acc, ev) => Math.max(acc, ev.seq), lastSeqRef.current); lastSeqRef.current = Math.max(lastSeqRef.current, maxSeq); const hasMessageOrCompleted = more.some((ev) => ev.eventType === 'message' || (ev.eventType === 'status' && typeof ev.payload === 'object' && ev.payload !== null && ((ev.payload as Record<string, unknown>).status === 'completed' || (ev.payload as Record<string, unknown>).status === 'waiting'))); if (hasMessageOrCompleted) { setLiveTail(''); return; } const fetchedChunks = extractPersistedTurnChunks(more); if (fetchedChunks) { setLiveTail((prev) => reconcileLiveTailWithPersisted(prev, fetchedChunks, true)); } }) .catch(() => {})
      .finally(() => { incrementalInFlightRef.current = false; if (mountedRef.current && activeTaskIdRef.current === tid && incrementalPendingRef.current) { incrementalPendingRef.current = false; fetchIncrementalEvents(); } });
  }, []);
  useEffect(() => { if (!taskId || taskRefreshSeq <= 0) return; if (!initialLoadedRef.current) { if (taskRefreshSeq > initialRefreshSeqRef.current) { pendingIncrementalRef.current = true; } return; } if (taskRefreshSeq <= initialRefreshSeqRef.current) return; fetchIncrementalEvents(); }, [taskId, taskRefreshSeq, initialLoadEpoch, fetchIncrementalEvents]); useEffect(() => { if (!task) return; if (!isSubBotRunning(task.status)) { setLiveTail(''); } else if (task.liveText) { setLiveTail((prev) => (task.liveText!.length > prev.length ? task.liveText! : prev)); } }, [task?.id, task?.status, task?.liveText]); useEffect(() => { if (!taskId || !hasWorktreeInfo) { setDiff(null); setDiffErr(''); setPatchOpen(false); return; } if (running) return; void loadDiff(); }, [taskId, hasWorktreeInfo, running, task?.status, task?.baseRef, task?.checkpointRef, task?.worktreePath, loadDiff]); useEffect(() => { if (!taskId) return; const prevChunk = prevGlobalChunkRef.current; if (liveChunk === prevChunk) return; prevGlobalChunkRef.current = liveChunk; const { delta, reset } = extractBoundedChunkDelta(prevChunk, liveChunk); if (reset) { setLiveTail(delta); } else if (delta) { setLiveTail((prev) => { const next = prev + delta; return next.length > MAX_TASK_CHUNK_CHARS ? next.slice(next.length - MAX_TASK_CHUNK_CHARS) : next; }); } }, [taskId, liveChunk]); const matchingApproval = useMemo(() => (taskId ? approvals.find((a) => a.taskId === taskId) || null : null), [approvals, taskId]); const matchingQuestion = useMemo(() => (taskId ? questions.find((q) => q.taskId === taskId) || null : null), [questions, taskId]); const matchingSecret = useMemo(() => (taskId ? secrets.find((s) => s.taskId === taskId) || null : null), [secrets, taskId]);
  const matchingTakeover = useMemo(() => findTaskTakeover(task ?? (taskId ? { id: taskId, botId: '', status: '' } : null), takeovers), [takeovers, taskId, task]);
  const formatStepText = useCallback((ev: BotTaskEvent): { text: string; toolName?: string; } => { const p = (ev.payload && typeof ev.payload === 'object' ? ev.payload : {}) as Record<string, unknown>; switch (ev.eventType) { case 'status': return { text: formatTaskEventStatusText(ev, t, (k) => translate(lang, k)) }; case 'tool_use': { const toolName = String(p.tool || 'tool'); return { text: t('taskEventToolUse', { tool: toolName }), toolName }; } case 'approval': { const tool = String(p.toolName || p.tool || p.title || t('approvalTitle')); const decision = localizeTaskApprovalDecision(String(p.decision || ''), t); return { text: decision ? t('taskEventApproval', { decision, tool }) : `${t('approvalTitle')}: ${tool}` }; } case 'question': return { text: t('taskEventQuestion', { title: String(p.title || t('questionTitle')) }) }; case 'takeover': return { text: t('taskEventTakeover', { state: localizeTaskTakeoverState(String(p.state || 'requested'), t) }) }; case 'placement': return { text: t('taskRoutingLabel') }; case 'permission_clamped': { const clamped = parsePermissionClampPayload(p); return { text: clamped ? formatPermissionClampBannerText(clamped, t) : t('taskMetaMode') }; } case 'notice': return { text: formatTaskEventNoticePayload(p, t) }; case 'error': { const code = String(p.code || '').trim(); const errText = (code ? formatTaskReasonCode(code, undefined, t) : null) || localizeTaskReasonText(String(p.error || ''), t); return { text: t('taskEventError', { error: errText }) }; } default: return { text: ev.eventType }; } }, [lang]);
  const chatItems = useMemo<ChatStreamItem[]>(() => {
    if (!task) return []; const items: ChatStreamItem[] = []; let pendingSteps: StepEntry[] = []; let pendingStepsCreatedAt = ''; let hasAssistantMessage = false; const flushSteps = () => { if (pendingSteps.length === 0) return; const tools = pendingSteps .map((e) => e.toolName || '') .filter((x): x is string => Boolean(x)); items.push({ kind: 'steps', id: `steps-${pendingSteps[0].seq}`, tools, entries: pendingSteps, createdAt: pendingStepsCreatedAt }); pendingSteps = []; pendingStepsCreatedAt = ''; }; const firstMsgEv = events.find((ev) => ev.eventType === 'message'); const firstMsgPayload = (firstMsgEv && typeof firstMsgEv.payload === 'object' && firstMsgEv.payload !== null ? firstMsgEv.payload : {}) as Record<string, unknown>; const firstIsPromptDuplicate = firstMsgEv && String(firstMsgPayload.role || '') === 'user' && String(firstMsgPayload.text || '').trim() === (task.prompt || '').trim(); if ((task.prompt || '').trim() && !firstIsPromptDuplicate) { items.push({ kind: 'user', id: `prompt-${task.id}`, text: task.prompt.trim(), time: formatClockTime(task.createdAt), createdAt: task.createdAt || '', delegated: true }); }
    for (const ev of events) {
      if (ev.eventType === 'chunk' || ev.eventType === 'placement') continue; const p = (ev.payload && typeof ev.payload === 'object' ? ev.payload : {}) as Record< string, unknown>; if (ev.eventType === 'message') { flushSteps(); const role = String(p.role || 'assistant'); const txt = String(p.text || '').trim(); const media = parseEventMedia(p.media); if (!txt && (!media || media.length === 0)) continue; if (role === 'user') { const clientMsgId = typeof p.clientMsgId === 'string' && p.clientMsgId.trim() ? p.clientMsgId.trim() : undefined; items.push({ kind: 'user', id: `msg-${ev.seq}`, clientMsgId, text: txt, media, time: formatClockTime(ev.createdAt), createdAt: ev.createdAt || '', steered: String(p.intent || '') === 'steer', botReadAt: typeof p.botReadAt === 'string' ? p.botReadAt : '' }); } else { hasAssistantMessage = true; items.push({ kind: 'assistant', id: `msg-${ev.seq}`, text: txt, media, time: formatClockTime(ev.createdAt), createdAt: ev.createdAt || '' }); } continue; } if (ev.eventType === 'error') { flushSteps(); const errCode = String(p.code || '').trim(); const errDisplay = (errCode ? formatTaskReasonCode(errCode, undefined, t) : null) || localizeTaskReasonText(String(p.error || ''), t) || t('opFailed'); items.push({ kind: 'error', id: `err-${ev.seq}`, text: errDisplay, time: formatClockTime(ev.createdAt), createdAt: ev.createdAt || '' }); continue; } const { text, toolName } = formatStepText(ev); if (!pendingStepsCreatedAt) { pendingStepsCreatedAt = ev.createdAt || ''; } pendingSteps.push({ seq: ev.seq, eventType: ev.eventType, toolName, text, time: formatClockTime(ev.createdAt), isError: false });
    }
    flushSteps(); if (!hasAssistantMessage && (task.output || '').trim()) { const ts = task.finishedAt || task.startedAt || task.createdAt || ''; items.push({ kind: 'assistant', id: `out-${task.id}`, text: task.output!.trim(), time: formatClockTime(ts), createdAt: ts }); }
    if (taskOutboxItems.length > 0) {
      const visibleOutbox = projectTaskOutboxItems(events, task.queuedItems, taskOutboxItems, { serverSupportsClientMsgIDEcho });
      for (const ob of visibleOutbox) {
        items.push({
          kind: 'user',
          id: ob.id,
          clientMsgId: ob.clientMsgId,
          text: ob.text,
          media: outboxAttachmentsToMedia(ob.attachments),
          time: formatClockTime(ob.createdAt),
          createdAt: ob.createdAt,
          steered: ob.sendStatus === 'accepted_queued' ? false : ob.mode === 'steer',
          appliedMode: ob.appliedMode,
          sendStatus: ob.sendStatus,
          sendError: ob.sendError,
        });
      }
    }
    return items;
  }, [task, events, formatStepText, taskOutboxItems, serverSupportsClientMsgIDEcho]);
  useEffect(() => { stickToBottomRef.current = true; jumpingToBottomRef.current = false; setShowScrollBottom(false); if (jumpSettleTimerRef.current) { window.clearTimeout(jumpSettleTimerRef.current); jumpSettleTimerRef.current = 0; } }, [taskId]); useEffect(() => { const sc = scrollRef.current; if (!sc) return; if (stickToBottomRef.current && !jumpingToBottomRef.current) { sc.scrollTop = sc.scrollHeight; } }, [chatItems.length, events.length, liveTool, liveTail, running, matchingApproval?.id, matchingQuestion?.id]); useEffect(() => { return () => { if (scrollRafRef.current) { window.cancelAnimationFrame(scrollRafRef.current); scrollRafRef.current = 0; } }; }, []); const visibleStart = Math.max(0, chatItems.length - visibleLimit); const hiddenEarlierCount = visibleStart; const hiddenEarlierCountRef = useRef(hiddenEarlierCount); hiddenEarlierCountRef.current = hiddenEarlierCount; const expandEarlier = useCallback(() => { const sc = scrollRef.current; if (sc && !pendingTopRestoreRef.current) { pendingTopRestoreRef.current = { scrollHeight: sc.scrollHeight, scrollTop: sc.scrollTop }; } expandingTopRef.current = true; setVisibleLimit((prev) => prev + TASK_VISIBLE_STEP); }, []); useLayoutEffect(() => { const pending = pendingTopRestoreRef.current; const sc = scrollRef.current; if (pending && sc) { const delta = sc.scrollHeight - pending.scrollHeight; if (delta > 0) { sc.scrollTop = pending.scrollTop + delta; } pendingTopRestoreRef.current = null; } expandingTopRef.current = false; }, [visibleStart]);
  const handleScroll = useCallback(() => { if (scrollRafRef.current) return; scrollRafRef.current = window.requestAnimationFrame(() => { scrollRafRef.current = 0; const sc = scrollRef.current; if (!sc) return; const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight; if (jumpingToBottomRef.current) { if (dist < 40) { jumpingToBottomRef.current = false; if (jumpSettleTimerRef.current) { window.clearTimeout(jumpSettleTimerRef.current); jumpSettleTimerRef.current = 0; } } return; } stickToBottomRef.current = dist < 96; const visibleH = Math.max(160, sc.clientHeight - composerHRef.current); setShowScrollBottom((prev) => (prev ? dist > 120 : dist > Math.min(360, Math.max(200, visibleH * 0.45)))); if (hiddenEarlierCountRef.current > 0 && !expandingTopRef.current && sc.scrollTop < 160 && sc.scrollHeight > sc.clientHeight + 80) { expandEarlier(); } }); }, [expandEarlier]); const handleJumpToBottom = useCallback(() => { const sc = scrollRef.current; if (!sc) return; stickToBottomRef.current = true; setShowScrollBottom(false); const reduce = prefersReducedMotion(); if (!reduce && typeof sc.scrollTo === 'function') { jumpingToBottomRef.current = true; sc.scrollTo({ top: sc.scrollHeight, behavior: 'smooth' }); if (jumpSettleTimerRef.current) window.clearTimeout(jumpSettleTimerRef.current); jumpSettleTimerRef.current = window.setTimeout(() => { jumpingToBottomRef.current = false; jumpSettleTimerRef.current = 0; }, 900); } else if (typeof sc.scrollTo === 'function') { sc.scrollTo({ top: sc.scrollHeight, behavior: 'auto' }); } else { sc.scrollTop = sc.scrollHeight; } }, []);
  const handleCancel = useCallback(async () => { if (!task || cancelling) return; setCancelling(true); setErr(''); try { const updated = await cancelTask(task.id); onTaskUpdated(updated); onToast(t('taskCancelledToast')); } catch (ex) { if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message); } finally { setCancelling(false); } }, [cancelling, onTaskUpdated, onToast, task, lang]);
  const handleKeepWaiting = useCallback(async () => { if (!task || recoveryBusy) return; setRecoveryBusy(true); setErr(''); try { const updated = await keepWaitingTask(task.id); onTaskUpdated(updated); } catch (ex) { if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message); } finally { setRecoveryBusy(false); } }, [recoveryBusy, onTaskUpdated, task]);
  const handleRedispatch = useCallback(async () => { if (!task || recoveryBusy) return; setRecoveryBusy(true); setErr(''); try { const spawned = await redispatchTask(task.id); onTaskUpdated(spawned); onInspectTask?.(spawned.id); } catch (ex) { if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message); } finally { setRecoveryBusy(false); } }, [recoveryBusy, onTaskUpdated, onInspectTask, task]);
  const handleResumeInterrupted = useCallback(async () => { if (!task || recoveryBusy) return; setRecoveryBusy(true); setErr(''); try { const updated = await resumeTask(task.id); onTaskUpdated(updated); } catch (ex) { if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message); } finally { setRecoveryBusy(false); } }, [recoveryBusy, onTaskUpdated, task]);
  const executeTaskOutboxItem = useCallback(async (item: TaskOutboxItem): Promise<boolean> => {
    const { taskId: targetTaskId, botId: targetBotId, clientMsgId } = item;
    if (!targetTaskId || !clientMsgId) return false;
    if (sendingTaskClientMsgIdsRef.current.has(clientMsgId)) return false;
    sendingTaskClientMsgIdsRef.current.add(clientMsgId);
    setErr('');
    const sendingItem = chatOutboxStore.updateTaskItem(targetTaskId, clientMsgId, { sendStatus: 'sending', sendError: undefined }) || {
      ...item,
      sendStatus: 'sending' as const,
      sendError: undefined,
    };
    try {
      const updated = await chatOutboxStore.sendWithAttachmentRetry({
        botId: targetBotId || task?.botId || '',
        mediaIds: sendingItem.mediaIds,
        attachments: sendingItem.attachments,
        send: (mediaIds) => sendToTask(targetTaskId, sendingItem.text, mediaIds, sendingItem.mode, { clientMsgId, timeoutMs: SEND_MESSAGE_TIMEOUT_MS }),
        upload: (bid, file) => uploadBotAttachment(bid, file),
        onAttachmentsUpdated: (newMediaIds, newAttachments) => {
          chatOutboxStore.updateTaskItem(targetTaskId, clientMsgId, { mediaIds: newMediaIds, attachments: newAttachments });
        },
      });
      const { isQueued, queueItemId } = classifySendResponse({
        accepted: true,
        appliedMode: updated.appliedMode,
        queueItemId: updated.queueItemId,
      });
      if (isQueued) {
        chatOutboxStore.markTaskItemAcceptedQueued(targetTaskId, clientMsgId, queueItemId || undefined, updated.appliedMode);
      } else {
        chatOutboxStore.markTaskItemAcceptedDurablePending(targetTaskId, clientMsgId);
      }
      onTaskUpdated(updated);
      if (updated.appliedMode === 'queued_front') {
        onToast(t('queueDegradedHint'));
      }
      if (mountedRef.current && activeTaskIdRef.current === targetTaskId) {
        try {
          const more = await fetchTaskEvents(targetTaskId, { afterSeq: lastSeqRef.current, limit: 500, excludeChunks: true });
          if (mountedRef.current && activeTaskIdRef.current === targetTaskId && more.length > 0) {
            chatOutboxStore.reconcileTaskDurableEvents(targetTaskId, more, { serverSupportsClientMsgIDEcho });
            setEvents((prev) => mergeTaskEventsBySeq(prev, more));
            lastSeqRef.current = more.reduce((acc, ev) => Math.max(acc, ev.seq), lastSeqRef.current);
          }
        } catch {}
        threadEndRef.current?.scrollIntoView({ behavior: 'smooth' });
      }
      return true;
    } catch (ex) {
      const existing = chatOutboxStore.getTaskItem(targetTaskId, clientMsgId);
      if (!existing || existing.sendStatus === 'accepted_queued' || existing.sendStatus === 'accepted_durable_pending') {
        return true;
      }
      const errMsg = formatSendError(ex, t);
      chatOutboxStore.updateTaskItem(targetTaskId, clientMsgId, { sendStatus: 'failed', sendError: errMsg });
      return false;
    } finally {
      sendingTaskClientMsgIdsRef.current.delete(clientMsgId);
    }
  }, [lang, onTaskUpdated, onToast, serverSupportsClientMsgIDEcho, task?.botId]);
  const handleTaskSendMessage = useCallback(async (msg: string, sentMediaIds?: string[], mode?: 'steer' | 'queue', _replyTo?: MessageReplyTo | null, sentAttachments?: PendingAttachment[]): Promise<boolean> => {
    if (!task) return false;
    const clientMsgId = generateClientMsgId();
    const { attachments, mediaIds: resolvedMediaIds, filesByBlobKey, inFlightUploads } = buildOutboxAttachments(clientMsgId, sentMediaIds, sentAttachments);
    const item: TaskOutboxItem = {
      clientMsgId,
      id: localOutboxMessageId(clientMsgId),
      taskId: task.id,
      botId: task.botId,
      text: msg,
      mediaIds: resolvedMediaIds.length > 0 ? resolvedMediaIds : undefined,
      attachments: attachments.length > 0 ? attachments : undefined,
      mode,
      createdAt: new Date().toISOString(),
      sendStatus: 'sending',
    };
    chatOutboxStore.upsertTaskItem(item, filesByBlobKey, inFlightUploads);
    stickToBottomRef.current = true;
    return executeTaskOutboxItem(item);
  }, [executeTaskOutboxItem, task]);
  const handleRetryTaskFailedMessage = useCallback((clientMsgId: string) => {
    if (!taskId || !clientMsgId) return;
    const item = chatOutboxStore.getTaskItem(taskId, clientMsgId);
    if (!item) return;
    void executeTaskOutboxItem(item);
  }, [executeTaskOutboxItem, taskId]);
  const handleDeleteTaskFailedMessage = useCallback((clientMsgId: string) => {
    if (!taskId || !clientMsgId) return;
    chatOutboxStore.removeTaskItem(taskId, clientMsgId);
  }, [taskId]); const handleToggleSteps = useCallback((id: string) => { setExpandedSteps((prev) => ({ ...prev, [id]: !prev[id] })); }, []); const handleResumeTaskQueue = useCallback(async () => { if (!task) return; const updated = await resumeTaskQueue(task.id); onTaskUpdated(updated); }, [onTaskUpdated, task]); const handleSteerTaskQueueItem = useCallback(async (itemId: number) => {
    if (!task) return;
    const target = (task.queuedItems ?? EMPTY_QUEUED_ITEMS).find((q) => q.id === itemId);
    const updated = await steerTaskQueueItem(task.id, itemId);
    if (updated.appliedMode === 'queued_front') {
      chatOutboxStore.updateTaskItemByQueueId(task.id, itemId, { appliedMode: 'queued_front' }, target?.clientMsgId);
      onToast(translate(lang, 'queueDegradedHint'));
    } else {
      chatOutboxStore.markTaskItemAcceptedDurablePendingByQueueId(task.id, itemId, target?.clientMsgId);
    }
    onTaskUpdated(updated);
    return { appliedMode: updated.appliedMode };
  }, [lang, onTaskUpdated, onToast, task]);
  const handleEditTaskQueueItem = useCallback(async (itemId: number, text: string) => {
    if (!task) return;
    const target = (task.queuedItems ?? EMPTY_QUEUED_ITEMS).find((q) => q.id === itemId);
    const res = await updateTaskQueueItem(task.id, itemId, text);
    chatOutboxStore.updateTaskItemByQueueId(task.id, itemId, { text }, target?.clientMsgId);
    if (res.task) onTaskUpdated(res.task);
  }, [onTaskUpdated, task]);
  const handleDeleteTaskQueueItem = useCallback(async (itemId: number) => {
    if (!task) return;
    const target = (task.queuedItems ?? EMPTY_QUEUED_ITEMS).find((q) => q.id === itemId);
    const updated = await deleteTaskQueueItem(task.id, itemId);
    chatOutboxStore.removeTaskItemByQueueId(task.id, itemId, target?.clientMsgId);
    onTaskUpdated(updated);
  }, [onTaskUpdated, task]);
  const handleOpenWakeup = useCallback((initialPrompt: string, initialMode: 'dep' | 'timer' = 'dep') => { if (!task) return; setWakeupModal({ initialPrompt, initialMode }); }, [task]);
  const handleFireWakeup = useCallback(async (id: string) => { if (!task) return; await fireWakeupNow(id); try { const list = await listWakeups({ targetKind: 'task', targetId: task.id, status: 'pending' }); onWakeupsChange?.('task', task.id, list); } catch {} }, [onWakeupsChange, task]);
  const handleCancelWakeup = useCallback(async (id: string) => { if (!task) return; await cancelWakeup(id); try { const list = await listWakeups({ targetKind: 'task', targetId: task.id, status: 'pending' }); onWakeupsChange?.('task', task.id, list); } catch {} }, [onWakeupsChange, task]);
  const handleJumpWakeupTarget = useCallback((kind: string, id: string) => { if (kind === 'task') { onInspectTask?.(id); } else { onSelectBot?.(id); } }, [onInspectTask, onSelectBot]);
  const handleWakeupCreated = useCallback((wakeup: DeferredWakeup, firedImmediately?: boolean) => { if (!task) return; if (draftKey && wakeupModal?.initialPrompt) { chatDraftStore.setText(draftKey, ''); } if (!firedImmediately) { const next = [...pendingWakeups.filter((w) => w.id !== wakeup.id), wakeup]; onWakeupsChange?.('task', task.id, next); } void listWakeups({ targetKind: 'task', targetId: task.id, status: 'pending' }).then((list) => onWakeupsChange?.('task', task.id, list)).catch(() => {}); }, [draftKey, onWakeupsChange, pendingWakeups, task, wakeupModal?.initialPrompt]); const handleUpdateRuntime = useCallback(async (_id: string, patch: BotRuntimePatch): Promise<boolean> => { if (!task) return false; setModeBusy(true); setErr(''); try { const updated = await updateTask(task.id, { harness: patch.harness, model: patch.model, permissionMode: patch.permissionMode }); onTaskUpdated(updated); return true; } catch (ex) { if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message); return false; } finally { setModeBusy(false); } }, [task, onTaskUpdated]);
  const handleSwitchMode = useCallback(async (next: BotPermissionModeValue) => { if (!task || !next || next === currentMode || modeBusy) return; await handleUpdateRuntime(task.id, { permissionMode: next }); }, [task, currentMode, modeBusy, handleUpdateRuntime]); const openInspector = () => { setInspectorOpen(true); if (hasWorktreeInfo && !diff && !diffLoading) { void loadDiff(); } }; const openRollbackConfirm = () => { if (!task || rollingBack) return; setRemoveWorktreeOpt(false); setActionConfirm('rollback'); }; const openLandConfirm = () => { if (!task || landing || !canLand) return; setRemoveWorktreeOpt(true); setActionConfirm('land'); }; const executeRollback = async (removeWorktree: boolean) => { if (!task || rollingBack) return; setRollingBack(true); setDiffErr(''); setLandConflict(null); try { const res = await rollbackTask(task.id, removeWorktree); setActionConfirm(null); onToast(t('taskRollbackDone')); if (res.removedWorktree) { setDiff(null); setPatchOpen(false); } try { const fresh = await fetchTask(task.id); onTaskUpdated(fresh); } catch { } if (!res.removedWorktree) { await loadDiff(); } } catch (ex) { setActionConfirm(null); if (ex instanceof Error && ex.message !== 'unauthorized') setDiffErr(ex.message); } finally { setRollingBack(false); } };
  const executeLand = async (removeWorktree: boolean) => { if (!task || landing) return; setLanding(true); setDiffErr(''); setLandConflict(null); try { const res = await landTask(task.id, removeWorktree); setActionConfirm(null); onToast(formatLandSuccessToast(res, t)); if (res.removedWorktree) { setDiff(null); setPatchOpen(false); } try { const fresh = await fetchTask(task.id); onTaskUpdated(fresh); } catch { } if (!res.removedWorktree) { await loadDiff(); } } catch (ex) { setActionConfirm(null); if (ex instanceof APIError && ex.message === 'unauthorized') return; if (ex instanceof APIError && ex.conflicts && ex.conflicts.length > 0) { setLandConflict({ message: ex.message, conflicts: ex.conflicts, branch: ex.branch || worktreeBranch || undefined }); return; } if (ex instanceof Error && ex.message !== 'unauthorized') setDiffErr(ex.message); } finally { setLanding(false); } };
  const renderLandConflictBanner = () => { if (!landConflict) return null; const showDetail = Boolean(landConflict.message) && landConflict.message !== 'HTTP 409'; return (<div className="worktree-conflict" role="alert"><div className="worktree-conflict-hd"><div className="row-inline-sm row-wrap flex-1"><span className="worktree-conflict-title">{t('taskLandConflictTitle', { n: landConflict.conflicts.length })}</span>{landConflict.branch && (<span className="worktree-conflict-branch" title={landConflict.branch}>{landConflict.branch}</span>)}</div><button type="button" className="worktree-conflict-close" aria-label={t('close')} onClick={() => setLandConflict(null)}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round"><path d="M18 6 6 18M6 6l12 12" /></svg></button></div><ul className="worktree-conflict-files">{landConflict.conflicts.map((filePath) => (<li key={filePath}>{filePath}</li>))}</ul>{showDetail && <div className="worktree-conflict-detail">{landConflict.message}</div>}</div>); };
  const handleCopyReply = useCallback((id: string, text: string) => { navigator.clipboard?.writeText(text).then(() => { setCopiedMsgId(id); setTimeout(() => { setCopiedMsgId((cur) => (cur === id ? null : cur)); }, 1200); }); }, []); const liveTailHtml = useMemo(() => running && liveTail.trim() ? renderMarkdownHtml(liveTail, translate(lang, 'copy'), { details: translate(lang, 'mdDetails'), image: translate(lang, 'mdImage') }, { uncached: true }) : '', [running, liveTail, lang]); const visibleChatItems = useMemo(() => (visibleStart > 0 ? chatItems.slice(visibleStart) : chatItems), [chatItems, visibleStart]); const subBotLiveIdx = useMemo(() => (running ? findSubBotLiveInsertIndex(chatItems) : chatItems.length), [running, chatItems]); const composerTopDock = useMemo(() => (err ? <div className="msg-err" role="alert">{err}</div> : null), [err]); const remoteDevice = task ? resolveRemoteDeviceName(task.deviceId, nodes) : ''; const hostBadge = task ? resolveTaskHostBadge(task, nodes, selfDeviceName) : null; const placement = task ? formatTaskPlacement(task, nodes, t) : null;
  const headerRoutingSub = placement ? placement.isSplit ? placement.summary : placement.mode === 'remote_same_peer' ? placement.targetDeviceLabel : '' : remoteDevice; const stalled = isTaskStalled(task); const pendingSummary = isTaskPendingSummary(task); const statusKey = task ? effectiveTaskStatusKey(task) : ''; const statusLabel = task ? translate(lang, statusKey) === statusKey ? task.status : t(statusKey) : ''; const kindKey = task ? `taskKind_${task.kind}` : ''; const kindLabel = task ? translate(lang, kindKey) === kindKey ? task.kind : t(kindKey) : ''; const tone = task ? effectiveTaskStatusTone(task) : 'busy'; const progressAgo = task && task.status === 'running' ? formatTaskProgressAgo(task.lastProgressAt || task.startedAt || task.createdAt, nowMs, t) : ''; const currentActionLabel = task ? formatTaskCurrentAction(liveTool || task.currentAction, t) : ''; const silentDuration = task && stalled ? formatDurationMs(Math.max(0, nowMs - (parseIsoMs(task.lastProgressAt || task.startedAt || task.createdAt) || nowMs))) : ''; const elapsed = task ? formatDurationMs(taskElapsedMs(task, nowMs)) : ''; const diffCount = diff?.files.length || 0; const showErrorBanner = Boolean(task?.error && task.status !== 'paused_quota' && task.status !== 'paused_offline' && task.recoveryState !== 'device_offline' && !chatItems.some((it) => it.kind === 'error' && it.text === task.error));
  const unpersistedTaskQueuedItems = useMemo(
    () => filterUnpersistedQueuedItems(task?.queuedItems ?? EMPTY_QUEUED_ITEMS, chatItems),
    [task?.queuedItems, chatItems]
  );
  const taskUserStatuses = useMemo(() => {
    const map = new Map<string, DurableUserMessageStatus>();
    let seenAssistant = false;
    let claimedFallbackProcessing = false;
    for (let i = chatItems.length - 1; i >= 0; i -= 1) {
      const it = chatItems[i];
      if (it.kind === 'assistant') {
        seenAssistant = true;
        continue;
      }
      if (it.kind !== 'user' || it.delegated || it.sendStatus != null) continue;
      if (seenAssistant) {
        map.set(it.id, 'replied');
      } else if (running) {
        if (it.steered) {
          map.set(it.id, it.botReadAt && it.botReadAt.trim() ? 'processing' : 'delivered');
        } else if (!claimedFallbackProcessing) {
          claimedFallbackProcessing = true;
          map.set(it.id, 'processing');
        } else {
          map.set(it.id, 'delivered');
        }
      } else {
        map.set(it.id, 'delivered');
      }
    }
    return map;
  }, [chatItems, running]);
  const clampInfo = useMemo(() => resolveTaskPermissionClamp(task, events), [task, events]);
  const allStampFlags = useMemo(() => { let lastTs = 0; const flags = new Array<boolean>(chatItems.length); for (let idx = 0; idx < chatItems.length; idx += 1) { const createdAt = chatItems[idx].createdAt; let show = false; if (createdAt) { const ts = parseIsoMs(createdAt) || 0; if (ts > 0 && (!lastTs || ts - lastTs > 300000)) { show = true; lastTs = ts; } } flags[idx] = show; } return flags; }, [chatItems]);
  const showTaskUserStatusFlags = useMemo(
    () =>
      computeVisibleUserStatusFlags(chatItems.length, (idx) => {
        const it = chatItems[idx];
        const hasSepBefore = allStampFlags[idx] || (running && idx === subBotLiveIdx);
        if (it.kind !== 'user' || it.delegated) {
          return { isUser: false, hasSeparatorBefore: hasSepBefore };
        }
        if (it.sendStatus === 'failed') {
          return { isUser: true, alwaysShow: true, hasSeparatorBefore: hasSepBefore };
        }
        return {
          isUser: true,
          statusKey: resolveUserMessageStatusGroupKey(it.sendStatus, it.appliedMode, taskUserStatuses.get(it.id)),
          hasSeparatorBefore: hasSepBefore,
        };
      }),
    [chatItems, allStampFlags, running, subBotLiveIdx, taskUserStatuses]
  );
  const chatItemsRef = useRef(chatItems);
  chatItemsRef.current = chatItems;
  const buildCurrentGallery = useCallback(
    () => buildTaskStreamImageGallery(chatItemsRef.current, translate(lang, 'imageAltFallback')),
    [lang],
  );
  const handlePreviewImage = useCallback((img: MessageMedia) => {
    const gallery = buildCurrentGallery();
    const idx = findGalleryIndexByMedia(gallery, img);
    if (idx >= 0) {
      setLightboxState({ items: gallery, index: idx });
      return;
    }
    setLightboxState({ items: [galleryItemFromMedia(img, { fallbackName: translate(lang, 'imageAltFallback') })], index: 0 });
  }, [buildCurrentGallery, lang]);
  const handleTaskBodyClick = useCallback((e: React.MouseEvent<HTMLDivElement>) => {
    const imgEl = (e.target as HTMLElement | null)?.closest<HTMLImageElement>('img.md-img');
    if (!imgEl) return;
    const src = imgEl.getAttribute('src') || imgEl.src || '';
    if (!src) return;
    e.preventDefault();
    e.stopPropagation();
    const gallery = buildCurrentGallery();
    const idx = findGalleryIndexByUrl(gallery, src);
    if (idx >= 0) {
      setLightboxState({ items: gallery, index: idx });
      return;
    }
    const alt = imgEl.getAttribute('alt') || '';
    setLightboxState({
      items: [{
        id: `md:task:${src}`,
        sourceKind: 'markdown_inline',
        url: src,
        fileName: deriveImageFileName(src, undefined, alt || translate(lang, 'imageAltFallback')),
        alt: alt || undefined,
        canForward: false,
      }],
      index: 0,
    });
  }, [buildCurrentGallery, lang]);
  return (
    <div className="stage-file-wrap" data-bot-scope={botAccentStyle ? '' : undefined} style={botAccentStyle}>
      <div className="subchat-shell">
        <header className="subchat-hd">
          <div className="subchat-hd-who"><BotAvatar id={avatarSeed} bots={bots} busy={running && !stalled} subBot parentBotId={parentBotId} className="subchat-hd-av" /><div className="subchat-hd-meta"><div className="subchat-hd-title-row"><span className="subchat-hd-name" title={displayName}>{displayName}</span>{task && (<span className={`task-pill ${tone}`}>{(running || stalled || pendingSummary) && <span className={`task-dot${running ? ' pulse' : ''}${stalled ? ' warn' : ''}`} />}<span>{statusLabel}</span></span>)} {hostBadge && (<span className="host-badge" title={hostBadge.full}>{hostBadge.label}</span>)} {task?.recoveryState === 'auto_resumed' && (<span className="task-pill">{t('taskResumedAfterRestart')}</span>)} {placement && (<span className={`task-pill${placement.isSplit || placement.mode === 'remote_same_peer' ? ' device' : ''}`} title={placement.reason}>{placement.modeLabel}</span>)}</div>{task && (<div className="subchat-hd-sub">{task.status === 'running' ? [currentActionLabel ? t('taskRunningTool', { tool: currentActionLabel }) : '', progressAgo, task.model || task.harness, headerRoutingSub || ''].filter(Boolean).join(' · ') : [task.role || kindLabel, task.model || task.harness, headerRoutingSub || ''] .filter(Boolean) .join(' · ')}</div>)}</div></div>

          <div className="subchat-hd-acts">{task?.rippleId && onOpenRipple && (<button type="button" className="mp" onClick={() => onOpenRipple(task.rippleId!)}>{t('subBotOpenRipple')}</button>)} {hasWorktreeInfo && (<button type="button" className="mp" onClick={openInspector}>{diffCount > 0 ? t('subBotChangesCount', { n: diffCount }) : t('subBotChangesBtn')}</button>)} {canLand && (<button type="button" className="mp ok" disabled={landing} onClick={openLandConfirm}>{t('taskLandAction')}</button>)} {task && active && task.status !== 'waiting' && (<button type="button" className="mp bad" disabled={cancelling} onClick={() => void handleCancel()}>{t('taskCancelBtn')}</button>)} {task && (<button type="button" className="ghost" aria-label={t('subBotDetailsBtn')} title={t('subBotDetailsBtn')} onClick={openInspector}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><circle cx="12" cy="12" r="9" /><path d="M12 16v-4M12 8h.01" /></svg></button>)}</div>
        </header>

        <div ref={chatColRef} className={`chat-col${dragging ? ' dragging' : ''}`} onDragEnter={(e) => { if (!canCompose || isComposerAttachmentDrag(e.dataTransfer) || !hasTransferFiles(e.dataTransfer)) return; e.preventDefault(); dragDepthRef.current += 1; setDragging(true); }} onDragOver={(e) => { if (!canCompose || isComposerAttachmentDrag(e.dataTransfer) || !hasTransferFiles(e.dataTransfer)) return; e.preventDefault(); try { e.dataTransfer.dropEffect = 'copy'; } catch {} }} onDragLeave={() => { if (dragDepthRef.current <= 0) return; dragDepthRef.current -= 1; if (dragDepthRef.current === 0) setDragging(false); }} onDrop={(e) => { if (!canCompose || isComposerAttachmentDrag(e.dataTransfer) || !hasTransferFiles(e.dataTransfer)) return; e.preventDefault(); dragDepthRef.current = 0; setDragging(false); void extractDroppedFilesAsync(e.nativeEvent).then((files) => { if (files.length > 0) { uploadFilesRef.current?.(files); } }); }}>
          <div ref={scrollRef} className="subchat-body" onScroll={handleScroll} onClick={handleTaskBodyClick}>
            <div className="subchat-inner">
              {!task ? (<div className="ws-empty">{err || t('loadingEllipsis')}</div>) : (
                <>
                  {diffErr && <div className="msg-err">{diffErr}</div>}
                  {renderLandConflictBanner()}
                  {clampInfo && (
                    <div className="subchat-alert-card is-warn" role="status">
                      <div className="subchat-alert-body">
                        <div className="subchat-alert-title">{formatPermissionClampBannerText(clampInfo, t)}</div>
                      </div>
                      {clampInfo.reason !== 'parent_task_ceiling' && onOpenDeviceSettings && (
                        <div className="subchat-alert-acts">
                          <button
                            type="button"
                            className="btn ripple-mini-btn"
                            onClick={() => onOpenDeviceSettings(clampInfo.deviceId || task.deviceId || '')}
                          >
                            {t('taskPermClampedOpenDevice')}
                          </button>
                        </div>
                      )}
                    </div>
                  )}

                  {(() => {
                    const subBotLiveEl = running ? (<div key="subchat-live" className="subchat-live"><div className="subchat-live-hd"><BotAvatar id={avatarSeed} bots={bots} busy subBot parentBotId={parentBotId} className="subchat-live-av" /><span className="subchat-live-status">{liveTool ? t('taskRunningTool', { tool: liveTool }) : t('subBotWorking')}</span></div>{liveTailHtml && (<div className="subchat-prose md" dangerouslySetInnerHTML={{ __html: liveTailHtml }} />)}</div>) : null;
                    return (
                      <>
                        {hiddenEarlierCount > 0 && (<div className="chat-earlier-row"><button type="button" className="chat-earlier-btn" onClick={expandEarlier}>{t('queueShowMore', { n: hiddenEarlierCount })}</button></div>)}
                        {visibleChatItems.map((item, localIdx) => { const globalIdx = visibleStart + localIdx; const liveBefore = subBotLiveEl && (globalIdx === subBotLiveIdx || (localIdx === 0 && subBotLiveIdx < visibleStart)) ? subBotLiveEl : null; const itemKey = item.kind === 'user' && item.clientMsgId ? item.clientMsgId : item.id; return (<React.Fragment key={itemKey}>{liveBefore}<StageTaskStreamRow item={item} taskId={taskId} userStatus={item.kind === 'user' ? taskUserStatuses.get(item.id) : undefined} showUserStatus={item.kind === 'user' ? showTaskUserStatusFlags[globalIdx] : undefined} showStamp={allStampFlags[globalIdx]} canUseTerminal={canUseTerminal} lang={lang} stepsOpen={item.kind === 'steps' ? Boolean(expandedSteps[item.id]) : false} isCopied={copiedMsgId === item.id} onToggleSteps={handleToggleSteps} onCopyReply={handleCopyReply} onPreviewImage={handlePreviewImage} onPreviewTextAttachment={setPreviewText} onOpenFileInStage={onOpenMediaFile} onRetryFailed={handleRetryTaskFailedMessage} onDeleteFailed={handleDeleteTaskFailedMessage} /></React.Fragment>); })}
                        {subBotLiveEl && subBotLiveIdx >= chatItems.length ? subBotLiveEl : null}
                      </>
                    );
                  })()}

                  {loadingEvents && chatItems.length === 0 && !running && (<div className="task-drawer-empty">{t('loadingEllipsis')}</div>)}

                  {task.status === 'waiting_approval' && (matchingApproval ? (<ApprovalCard approval={matchingApproval} lang={lang} onReply={onReplyApproval} />) : (<div className="note">{t('taskWaitingApprovalHint')}</div>))}

                  {task.status === 'waiting_question' && (matchingQuestion ? (<QuestionCard question={matchingQuestion} lang={lang} onReply={onReplyQuestion} />) : (<div className="note">{t('taskWaitingQuestionHint')}</div>))}

                  {(task.status === 'waiting_secret' || matchingSecret) && (matchingSecret ? (<SecretRequestCard request={matchingSecret} bots={bots} lang={lang} showTaskOrigin={false} onRespond={onRespondSecret} />) : (<div className="note">{t('taskWaitingSecretHint')}</div>))}

                  {task.status === 'waiting_takeover' && (() => { const resolvedTakeoverTarget = resolveTakeoverTarget(matchingTakeover, task); const resolvedTakeoverDevice = resolveTakeoverDeviceName(matchingTakeover, task, desktopTargets, nodes, selfDeviceName); return (<div className="task-drawer-takeover"><div className="task-drawer-takeover-head"><span className="task-pill busy">{t('takeoverWaitingBadge')}</span>{resolvedTakeoverDevice && (<span className="task-drawer-takeover-target">{resolvedTakeoverDevice}</span>)}</div><div className="task-drawer-takeover-msg">{matchingTakeover?.reason || t('taskWaitingTakeoverHint')}</div><div className="task-drawer-takeover-acts">{matchingTakeover && (<><button type="button" className="btn ghost" onClick={() => void onResolveTakeover(matchingTakeover, { cancelled: true })}>{t('cancel')}</button><button type="button" className="btn" onClick={() => void onResolveTakeover(matchingTakeover)}>{t('resumeShort')}</button></>)}<button type="button" className="btn takeover-primary" onClick={() => onOpenDesktopTarget(resolvedTakeoverTarget)}>{t('subBotHandleAction')}</button></div></div>); })()}

                  {stalled && (
                    <div className="subchat-alert-card is-warn" role="status">
                      <div className="subchat-alert-body">
                        <div className="subchat-alert-title">{t('taskStatus_stalled')}</div>
                        <div className="subchat-alert-desc">{t('taskStalledBanner', { time: silentDuration || '10m' })}</div>
                      </div>
                      <div className="subchat-alert-acts">
                        <button type="button" className="btn ripple-mini-btn" disabled={recoveryBusy} onClick={() => void handleKeepWaiting()}>{t('taskActionKeepWaiting')}</button>
                        <button type="button" className="btn bad ripple-mini-btn" disabled={recoveryBusy || cancelling} onClick={() => void handleCancel()}>{t('taskActionStop')}</button>
                        <button type="button" className="btn go ripple-mini-btn" disabled={recoveryBusy} onClick={() => void handleRedispatch()}>{t('taskActionRedispatch')}</button>
                      </div>
                    </div>
                  )}

                  {task.status === 'waiting_confirm' && (
                    <div className="subchat-alert-card is-warn" role="alert">
                      <div className="subchat-alert-body">
                        <div className="subchat-alert-title">{t('cardTaskRecoveryConfirmTitle')}</div>
                        <div className="subchat-alert-desc">{t('taskRecoveryConfirmBanner')}</div>
                        {task.recoverySummary && (<div className="subchat-alert-summary">{`${t('taskRecoverySummaryLabel')}: ${formatTaskStatusReason(task, t, task.recoverySummary)}`}</div>)}
                      </div>
                      <div className="subchat-alert-acts">
                        <button type="button" className="btn bad ripple-mini-btn" disabled={recoveryBusy || cancelling} onClick={() => void handleCancel()}>{t('taskActionStop')}</button>
                        <button type="button" className="btn go ripple-mini-btn" disabled={recoveryBusy} onClick={() => void handleResumeInterrupted()}>{t('taskActionResume')}</button>
                      </div>
                    </div>
                  )}

                  {(task.status === 'paused_offline' || (task.recoveryState === 'device_offline' && task.status === 'failed')) && (
                    <div className="subchat-alert-card is-warn" role="alert">
                      <div className="subchat-alert-body">
                        <div className="subchat-alert-title">{t('cardTaskRecoveryOfflineTitle')}</div>
                        <div className="subchat-alert-desc">{t('taskRecoveryOfflineBanner')}</div>
                        {(task.statusReason || task.recoverySummary) && (<div className="subchat-alert-summary">{`${t('taskRecoverySummaryLabel')}: ${formatTaskStatusReason(task, t, task.recoverySummary)}`}</div>)}
                      </div>
                      <div className="subchat-alert-acts">
                        {task.status === 'paused_offline' && (
                          <button type="button" className="btn ripple-mini-btn" disabled={recoveryBusy} onClick={() => void handleResumeInterrupted()}>{t('taskActionResume')}</button>
                        )}
                        <button type="button" className="btn go ripple-mini-btn" disabled={recoveryBusy} onClick={() => void handleRedispatch()}>{t('taskActionRedispatch')}</button>
                      </div>
                    </div>
                  )}

                  {task.status === 'paused_quota' && (<div className="subchat-quota-card"><div className="subchat-quota-msg">{formatTaskStatusReason(task, t) || t('subBotQuotaPausedHint')}</div><button type="button" className="btn go ripple-mini-btn" onClick={() => setOpenSettingsTrigger((n) => n + 1)}>{t('subBotSwitchModelBtn')}</button></div>)}

                  {showErrorBanner && <div className="task-drawer-err">{formatTaskStatusReason(task, t)}</div>}
                  <QueuedTray variant="subbot" items={unpersistedTaskQueuedItems} queuedCount={(task.queuedItems && task.queuedItems.length > 0) ? unpersistedTaskQueuedItems.length : (task.queued ?? 0)} queueHeld={Boolean(task.queueHeld)} running={running} supportsSteer={Boolean(task.supportsSteer)} lang={lang} inDesktopSidebar wakeups={pendingWakeups} onResume={handleResumeTaskQueue} onSteerItem={handleSteerTaskQueueItem} onEditItem={handleEditTaskQueueItem} onDeleteItem={handleDeleteTaskQueueItem} onFireWakeup={handleFireWakeup} onCancelWakeup={handleCancelWakeup} onJumpTarget={handleJumpWakeupTarget} />
                  <div ref={threadEndRef} />
                </>
              )}
            </div>
          </div>

          <button type="button" className={`subchat-scroll-btn${showScrollBottom ? ' show' : ''}`} aria-hidden={!showScrollBottom} tabIndex={showScrollBottom ? 0 : -1} aria-label={t('jumpToLatest')} title={t('jumpToLatest')} onClick={handleJumpToBottom}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M12 5v14M5 12l7 7 7-7" /></svg></button>

          {task && canCompose && virtualBot && (
            <ChatComposerController
              draftKey={draftKey} scopeId={taskId} uploadBotId={task.botId} acBotId={task.botId} pasteEnabled={task.status !== 'cancelled'} pasteMode="subchat" optimisticClear topDock={composerTopDock} composerWrapRef={composerWrapRef} inputRef={inputRef} uploadFilesRef={uploadFilesRef} inDesktopSidebar activeBot={virtualBot} settings={settings} harnesses={effectiveHarnesses} models={models} modelNames={modelNames} resolvedUiMode={resolvedUiMode} contextWindowTokens={effectiveContextWindowTokens} lang={lang} dragging={dragging} availableModes={availableModes} currentMode={currentMode} modeBusy={modeBusy} canChangeMode placeholder={subBotComposerPlaceholder(task, t)} openSettingsTrigger={openSettingsTrigger}
              allowWorkspaceSandbox={false} allowFollowGlobalPermMode={false} allowRotate={false} running={running} supportsSteer={Boolean(task.supportsSteer)} queueHeld={Boolean(task.queueHeld)} queuedCount={task.queued ?? 0} queuedItems={task.queuedItems ?? EMPTY_QUEUED_ITEMS} defaultRunningSendMode={settings?.defaultRunningSendMode} onResumeQueue={handleResumeTaskQueue} onSteerQueueItem={handleSteerTaskQueueItem} onEditQueueItem={handleEditTaskQueueItem} onDeleteQueueItem={handleDeleteTaskQueueItem} onOpenWakeup={handleOpenWakeup} onSetDragging={setDragging} onSendMessage={handleTaskSendMessage} onInterrupt={handleCancel} onSwitchMode={handleSwitchMode} onLoadModels={onLoadModels} onUpdateBotRuntime={handleUpdateRuntime} onToast={onToast} onComposerResize={syncComposerHeight}
            />
          )}
          {!canCompose && task && err && (<div className="subchat-err-bar"><div className="msg-err" role="alert">{err}</div></div>)}
          {dragging && (<div className="chat-drop-overlay" aria-hidden="true"><span>{t('dropFilesHint')}</span></div>)}
        </div>

        {wakeupModal && task && (<WakeupModal open targetKind="task" targetId={task.id} bots={bots} tasksMap={tasksMap} initialPrompt={wakeupModal.initialPrompt} initialMode={wakeupModal.initialMode} lang={lang} onClose={() => setWakeupModal(null)} onCreated={handleWakeupCreated} />)}
        {inspectorOpen && task && (
          <div className="subchat-sheet-shade" role="dialog" aria-modal="true" aria-label={t('subBotDetailsTitle')} onClick={(e) => { if (e.target === e.currentTarget) setInspectorOpen(false); }}>
            <div className="subchat-sheet">
              <div className="subchat-sheet-hd"><div className="subchat-sheet-who"><BotAvatar id={avatarSeed} bots={bots} busy={running} subBot parentBotId={parentBotId} className="subchat-hd-av" /><div><div className="subchat-sheet-title">{displayName}</div><div className="subchat-hd-sub">{t('subBotDetailsTitle')}</div></div></div><button type="button" className="ghost" aria-label={t('close')} onClick={() => setInspectorOpen(false)}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round"><path d="M18 6 6 18M6 6l12 12" /></svg></button></div>

              <div className="subchat-sheet-body">
                {hasWorktreeInfo && (
                  <section className="stage-task-diff">
                    <div className="sec row-between"><span>{t('taskDiffTitle')}</span><div className="row-inline-sm"><button type="button" className="mp" disabled={diffLoading} onClick={() => { setLandConflict(null); void loadDiff(); }}>{t('taskDiffRefresh')}</button>{canLand && (<button type="button" className="mp ok" disabled={landing} onClick={openLandConfirm}>{t('taskLandAction')}</button>)} {!active && (hasActiveWorktree || Boolean(diff?.checkpointRef || task.checkpointRef)) && (<button type="button" className="mp bad" disabled={rollingBack} onClick={openRollbackConfirm}>{t('taskRollbackBtn')}</button>)}</div></div>
                    {diffErr && <div className="msg-err">{diffErr}</div>}
                    {renderLandConflictBanner()}
                    {diffLoading && !diff ? (<div className="task-drawer-empty">{t('loadingEllipsis')}</div>) : !diff || (diff.files.length === 0 && !diff.patch) ? (<div className="task-drawer-empty">{t('taskDiffEmpty')}</div>) : (<div className="stage-diff-box">{diff.truncated && (<div className="stage-diff-truncated">{t('taskDiffTruncated')}</div>)} {diff.files.length > 0 && (<div className="stage-diff-files">{diff.files.map((f) => (<div key={f.path} className="stage-diff-file"><span className="stage-diff-st">{f.status || 'M'}</span><span className="stage-diff-path">{f.path}</span><span className="stage-diff-stat">{f.binary ? ('BIN') : (<>{typeof f.additions === 'number' && f.additions > 0 ? `+${f.additions}` : ''} {typeof f.deletions === 'number' && f.deletions > 0 ? ` -${f.deletions}` : ''}</>)}</span></div>))}</div>)} {diff.patch && (<><button type="button" className="mp" onClick={() => setPatchOpen((v) => !v)}>{patchOpen ? t('taskDiffHidePatch') : t('taskDiffShowPatch')}</button>{patchOpen && <pre className="stage-diff-patch">{diff.patch}</pre>}</>)}</div>)}
                  </section>
                )}

                <div className="sec">{t('subBotDetailsBtn')}</div>
                <dl className="kv stage-task-kv">
                  {placement ? (<><div><dt>{t('taskRoutingLabel')}</dt><dd title={placement.reason}>{placement.isSplit ? `${placement.summary} · ${placement.modeLabel}` : placement.modeLabel}</dd></div>{placement.agentHostLabel && <div><dt>{t('taskRoutingAgentHost')}</dt><dd>{placement.agentHostLabel}</dd></div>}{placement.targetDeviceLabel && <div><dt>{t('taskRoutingTargetDevice')}</dt><dd>{placement.targetDeviceLabel}</dd></div>}</>) : remoteDevice ? (<div><dt>{t('taskMetaDevice')}</dt><dd>{remoteDevice}</dd></div>) : null}
                  {task.harness && (<div><dt>{t('taskMetaHarness')}</dt><dd>{task.harness}</dd></div>)}
                  {task.model && (<div><dt>{t('taskMetaModel')}</dt><dd>{task.model}</dd></div>)}
                  {(task.permissionMode || clampInfo) && (() => { const mode = normalizePermissionMode(task.permissionMode || clampInfo?.effectiveMode); return (<div><dt>{t('taskMetaMode')}</dt><dd>{clampInfo ? formatPermissionClampDetailText(clampInfo, t) : mode ? t(`permMode_${mode}`) : task.permissionMode}</dd></div>); })()}
                  {task.isolation && (<div><dt>{t('taskMetaIsolation')}</dt><dd>{task.isolation}</dd></div>)}
                  {worktreeBranch && (<div><dt>{t('taskWorktreeBranch')}</dt><dd className="mono">{worktreeBranch}</dd></div>)}
                  {worktreePath && (<div><dt>{t('taskWorktreePath')}</dt><dd className="mono">{worktreePath}</dd></div>)}
                  {task.workdir && (<div><dt>{t('taskMetaWorkdir')}</dt><dd className="mono">{task.workdir}</dd></div>)}
                  <div><dt>{t('taskMetaDelivery')}</dt><dd>{task.delivery}</dd></div>
                  {elapsed && (<div><dt>{t('taskMetaDuration')}</dt><dd>{elapsed}</dd></div>)}
                  {(task.costUsd || 0) > 0 && (<div><dt>{t('taskMetaCost')}</dt><dd>${Number(task.costUsd).toFixed(4)}</dd></div>)}
                  {((task.inputTokens || 0) > 0 || (task.outputTokens || 0) > 0) && (<div><dt>{t('taskMetaTokens')}</dt><dd>{`${task.inputTokens || 0} / ${task.outputTokens || 0}`}</dd></div>)}
                </dl>
              </div>
            </div>
          </div>
        )}

        {actionConfirm && task && (
          <div className="dlg-wrap open" role="dialog" aria-modal="true" aria-labelledby="taskActionConfirmTitle" onMouseDown={(e) => { if (e.target === e.currentTarget && !landing && !rollingBack) { setActionConfirm(null); } }}>
            <div className="dlg sm">
              <div className="dlg-h"><div><h3 id="taskActionConfirmTitle">{actionConfirm === 'land' ? t('taskLandConfirmTitle', { title: task.title || task.alias || task.id }) : t('taskRollbackConfirmTitle', { title: task.title || task.id })}</h3></div></div>
              <div className="dlg-b"><p>{actionConfirm === 'land' ? t('taskLandConfirmDesc') : t('taskRollbackConfirmDesc')}</p>{hasActiveWorktree && (<label className="worktree-check"><input type="checkbox" checked={removeWorktreeOpt} disabled={landing || rollingBack} onChange={(e) => setRemoveWorktreeOpt(e.target.checked)} /><span>{actionConfirm === 'land' ? t('taskLandRemoveWorktree') : t('taskRollbackRemoveWorktree')}</span></label>)}</div>
              <div className="dlg-f"><button type="button" className="btn" disabled={landing || rollingBack} onClick={() => setActionConfirm(null)}>{t('cancel')}</button><button type="button" className={`btn ${actionConfirm === 'land' ? 'go' : 'bad'}`} disabled={landing || rollingBack} onClick={() => actionConfirm === 'land' ? void executeLand(hasActiveWorktree && removeWorktreeOpt) : void executeRollback(hasActiveWorktree && removeWorktreeOpt) }>{actionConfirm === 'land' ? t('taskLandAction') : t('taskRollbackBtn')}</button></div>
            </div>
          </div>
        )}

        {previewText && (<Suspense fallback={null}><TextAttachmentPreviewModal target={{ kind: 'media', media: previewText }} lang={lang} onClose={() => setPreviewText(null)} /></Suspense>)}
        {lightboxState && (<Suspense fallback={null}><ImageLightbox items={lightboxState.items} initialIndex={lightboxState.index} lang={lang} onClose={() => setLightboxState(null)} /></Suspense>)}
      </div>
    </div>
  );
});
