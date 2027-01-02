import React, { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react'; import { diagLogger } from './lib/diagnosticsLogger'; import type { ActiveDesktopTarget, BotDetail, BotReadPayload, BotStatus, BotTask, BotTaskEvent, CacheProbeJob, ChatMessage, ConfirmOptions, DeferredWakeup, DesktopTarget, LangPref, LocalEmbedStatusEvent, MessageMedia, NodeInfo, PendingApproval, PendingQuestion, PendingSecretRequest, PinnedArtifact, ResolvedLang, Ripple, ScreenState, ServerInfo, SettingsData, SettingsTab, StageOpenEvent, StageRef, StageTab, TakeoverRequest, TerminalSession, TerminalTarget, ThemePref, ToastAction, UpdateStatus } from './types'; import { api, APIError, applyUpdate, cancelUpdate, checkForUpdates, clearBotComposerPrediction, CLIENT_PROTOCOL, createBotTerminal, deleteStagedAttachment, deleteTerminal, fetchIntranetServices, fetchUpdateStatus, isUnsupportedCapabilityError, listBotTerminals, listTerminalTargets, markBotRead, restartUpdateNow, runBotTerminalCommand, safeHttpsUrl, saveUpdateConfig, setUnauthorizedHandler, updateRipple, uploadBotAttachment } from './lib/api'; import { fetchPinnedArtifacts, pinWorkspaceArtifact, unpinWorkspaceArtifact } from './lib/apiStage'; import { syncSharedBotLastTimestamps } from './lib/botListLayout'; import { resolveAttachmentImageBlob, transferComposerImageToBotDraft, type ComposerAttachmentDragPayload } from './lib/composerAttachmentActions'; import { formatUploadError } from './lib/uploadError'; import { applyComposerPredictionEvent, collectComposerPredictionDismissTargets, hasPendingInteractionForBot, isBackgroundModelConfigured, optimisticClearComposerPrediction, recordComposerPredictionEpoch, resolveLatestVisibleMessageForTrigger } from './lib/composerPrediction'; import { readCachedBotsSnapshot, writeCachedBotsSnapshot } from './lib/chatCache'; import { isMessageLoaded } from './lib/chatPagination'; import { applyIncomingMessageToReadState, areBotReadStatesEqual, captureUnreadDividerSnapshot, EMPTY_BOT_READ_STATE, getOrCreateWebClientId, getOrCreateWebDeviceId, hasUnreadIndicator, READ_REPORT_DEBOUNCE_MS, readStateFromPayload, shouldReportReadCursor, type BotReadCursorState, type UnreadDividerSnapshot } from './lib/chatReadSync'; import { DEFAULT_CONTEXT_WINDOW_TOKENS } from './lib/contextStats'; import { getVisibleSettingsTabs, LOCAL_CHAT_DETAIL_EVENT, resolveClientUIMode } from './lib/uiMode';
import { type HashRoute, type HashRouteScrollRequest, parseHashRoute } from './lib/hashRoute'; import { ensureI18nNamespaces, ensureLocaleLoaded, getLangPref, resolveLang, setLangPref, translate } from './lib/i18n'; import { SIDEBAR_DEFAULT_WIDTH, SIDEBAR_MAX_WIDTH, SIDEBAR_MIN_WIDTH, parseSavedSidebarWidth, stepSidebarWidth } from './lib/layoutBounds'; import { installMacWindowDragBridge } from './lib/macShell'; import { clearMarkdownCache } from './lib/markdown'; import { applyThemePref, getThemePref } from './lib/theme'; import { useViewTransition } from './lib/useViewTransition'; import { useAppLayout } from './hooks/useAppLayout'; import { useHubData } from './hooks/useHubData'; import { useHubActions } from './hooks/useHubActions'; import { useHubEvents } from './hooks/useHubEvents'; import { usePresence } from './hooks/usePresence'; import { ComposerPredictionTriggerBridge, useComposerPredictionTriggerController } from './hooks/useComposerPredictionTrigger'; import { type BotStageState, closeTab, createBrowserTab, createDesktopTab, createFileTab, createFilesTab, createMediaFileTab, createNewTab, createRippleTab, createTaskTab, createTerminalTab, ensureNonEmptyStageState, isMediaFileTab, replaceNewTabOrOpen, replaceStageTab, shouldOpenHtmlPreviewModal, stageTabFromRef, upsertTab } from './lib/stageTabs'; import { resolveTakeoverTarget, upsertRippleList, upsertTaskList } from './lib/tasks'; import { parseLoopbackHttpLink, resolveWorkspaceLink } from './lib/workspaceLinks'; import { dismissTimezonePair, loadDismissedTimezonePairs } from './lib/timezone'; import { useDetectedTimezone } from './hooks/useDetectedTimezone'; import type { TravelTimezoneConfirmOptions } from './components/TravelTimezoneBanner';
import { Sidebar } from './components/Sidebar'; import { ChatView } from './components/ChatView'; import { HostDisconnectBanner } from './components/HostDisconnectBanner'; import { GlobalUpgradeBanner } from './components/UpgradeStatusBar'; import { saveKnownPeerHosts } from './lib/peerJumpHosts'; import type { ClusterStatus } from './types'; import type { BotInfoSection } from './components/BotInfoView'; import { AppOverlays } from './components/AppOverlays'; import { OwnerAuthPinModal } from './components/OwnerAuthPinModal'; import type { StandaloneDesktopState } from './components/StandaloneDesktopShell'; import { isSelfControlDesktopTarget } from './components/desktop/desktopTarget'; import type { IntranetDevicePickRequest } from './components/IntranetDevicePickerModal'; import type { HtmlPreviewTarget } from './components/HtmlPreviewModal'; const HtmlPreviewModal = lazy(() => import('./components/HtmlPreviewModal').then((m) => ({ default: m.HtmlPreviewModal }))); const StageShell = lazy(() => Promise.all([import('./components/StageShell'), ensureI18nNamespaces(['stage', 'desktop', 'tasks', 'cluster'])]).then(([m]) => ({ default: m.StageShell }))); const BotInfoView = lazy(() => Promise.all([import('./components/BotInfoView'), ensureI18nNamespaces(['bot', 'tasks', 'routines', 'settings', 'projects', 'context', 'desktop', 'memory'])]).then(([m]) => ({ default: m.BotInfoView }))); const SettingsView = lazy(() => Promise.all([import('./components/settings/SettingsView'), ensureI18nNamespaces(['settings'])]).then(([m]) => ({ default: m.SettingsView }))); const LanJoinApprovalModal = lazy(() => Promise.all([import('./components/LanJoinApprovalModal'), ensureI18nNamespaces(['cluster'])]).then(([m]) => ({ default: m.LanJoinApprovalModal }))); const IntranetDevicePickerModal = lazy(() => Promise.all([import('./components/IntranetDevicePickerModal'), ensureI18nNamespaces(['cluster'])]).then(([m]) => ({ default: m.IntranetDevicePickerModal }))); const StandaloneDesktopShell = lazy(() => Promise.all([import('./components/StandaloneDesktopShell'), ensureI18nNamespaces(['desktop', 'stage'])]).then(([m]) => ({ default: m.StandaloneDesktopShell }))); const UnboxPage = lazy(() => Promise.all([import('./components/onboarding/UnboxPage'), ensureI18nNamespaces(['unbox', 'settings', 'desktop', 'cluster', 'memory'])]).then(([m]) => ({ default: m.UnboxPage }))); const VIEW_ORDER = ['chat', 'settings'] as const; const EMPTY_MESSAGES: ChatMessage[] = []; const EMPTY_TASKS: BotTask[] = []; const EMPTY_ARTIFACTS: PinnedArtifact[] = []; const EMPTY_RIPPLES: Ripple[] = []; const EMPTY_APPROVALS: PendingApproval[] = []; const EMPTY_QUESTIONS: PendingQuestion[] = []; const EMPTY_SECRETS: PendingSecretRequest[] = []; const SNAPSHOT_WRITE_DEBOUNCE_MS = 2500;
export default function App() {
  const [themePref, setThemePrefState] = useState<ThemePref>(() => getThemePref()); const [langPref, setLangPrefState] = useState<LangPref>(() => getLangPref()); const [lang, setLang] = useState<ResolvedLang>(() => resolveLang()); const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]); const [initialCache] = useState(() => readCachedBotsSnapshot()); const [bots, setBots] = useState<BotStatus[]>(() => initialCache?.bots || []); const [activeBotId, setActiveBotId] = useState<string | null>(() => { const cached = initialCache?.bots || []; if (cached.length === 0) return null; try { const saved = localStorage.getItem('bothub.active'); if (saved && cached.some((b) => b.id === saved)) return saved; } catch {} return typeof window !== 'undefined' && window.innerWidth > 820 ? cached[0].id : null; }); const [msgsMap, setMsgsMap] = useState<Record<string, ChatMessage[]>>({}); const [lastMap, setLastMap] = useState<Record<string, ChatMessage>>(() => initialCache?.last || {});
  const [unreadMap, setUnreadMap] = useState<Record<string, number>>({}); const [readStateMap, setReadStateMap] = useState<Record<string, BotReadCursorState>>({}); const readStateMapRef = useRef(readStateMap); readStateMapRef.current = readStateMap; const [unreadDividerSnapshot, setUnreadDividerSnapshot] = useState<UnreadDividerSnapshot | null>(null); const initialUnreadCapturedRef = useRef(false); const [detachedNewCountMap, setDetachedNewCountMap] = useState<Record<string, number>>({}); const [externalJumpReq, setExternalJumpReq] = useState<{ seq: number; botId: string; messageId: string } | null>(null); const externalJumpSeqRef = useRef(0); const [presenceClientId] = useState<string>(() => getOrCreateWebClientId()); const [presenceDeviceId] = useState<string>(() => getOrCreateWebDeviceId()); const readReportTimersRef = useRef<Map<string, number>>(new Map()); const lastReportedReadRef = useRef<Record<string, { lastReadMsgId?: string; lastReadAt?: string }>>({}); const [toolMap, setToolMap] = useState<Record<string, string>>({}); const [tasksMap, setTasksMap] = useState<Record<string, BotTask[]>>({}); const [pinnedArtifactsMap, setPinnedArtifactsMap] = useState<Record<string, PinnedArtifact[]>>({}); const [ripplesMap, setRipplesMap] = useState<Record<string, Ripple[]>>({}); const [wakeupsMap, setWakeupsMap] = useState<Record<string, DeferredWakeup[]>>({}); const [rippleEventSeqMap, setRippleEventSeqMap] = useState<Record<string, number>>({}); const [filter, setFilter] = useState(''); const [settings, setSettings] = useState<SettingsData | null>(null); const [modelsMap, setModelsMap] = useState<Record<string, string[]>>({}); const modelsRef = useRef<Record<string, string[]>>({});
  const [modelNamesMap, setModelNamesMap] = useState<Record<string, Record<string, string>>>({}); const modelNamesRef = useRef<Record<string, Record<string, string>>>({}); const modelsInFlightRef = useRef<Record<string, Promise<string[]> | undefined>>({}); const [nodes, setNodes] = useState<NodeInfo[]>([]); const [nodesFromEvents, setNodesFromEvents] = useState<NodeInfo[] | null>(null); const [takeovers, setTakeovers] = useState<TakeoverRequest[]>([]); const [approvals, setApprovals] = useState<PendingApproval[]>([]); const [questions, setQuestions] = useState<PendingQuestion[]>([]); const [secrets, setSecrets] = useState<PendingSecretRequest[]>([]); const [liveScreen, setLiveScreen] = useState<ScreenState | null>(null); const [screenSeq, setScreenSeq] = useState(0); const [serverInfo, setServerInfo] = useState<ServerInfo | null>(null);
  useEffect(() => { const enabled = Boolean(serverInfo?.capabilities?.includes('debug.logs')); diagLogger.setUploadEnabled(enabled); if (enabled) { diagLogger.log('info', 'conn', 'web connected to hub', { version: serverInfo?.version || '' }); } }, [serverInfo]); const [unsupportedCaps, setUnsupportedCaps] = useState<Set<string>>(() => new Set()); const [compatDismissedProto, setCompatDismissedProto] = useState(0); const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null); const [updateChecking, setUpdateChecking] = useState(false); const [cacheProbeEvent, setCacheProbeEvent] = useState<{ seq: number; job: CacheProbeJob; } | null>(null); const [localEmbedEvent, setLocalEmbedEvent] = useState<LocalEmbedStatusEvent | null>(null); const [dismissedUpdateVer, setDismissedUpdateVer] = useState<string>(() => { try { return localStorage.getItem('pebble.dismissedUpdate') || ''; } catch { return ''; } }); const { timezone: detectedTimezone, utcOffsetSec: deviceUtcOffsetSec } = useDetectedTimezone(); const [dismissedTzPairs, setDismissedTzPairs] = useState<Set<string>>(() => loadDismissedTimezonePairs()); const [tzSwitching, setTzSwitching] = useState(false); const [view, setView] = useState<'chat' | 'settings'>('chat'); const [settingsMounted, setSettingsMounted] = useState(false); const [botInfoMounted, setBotInfoMounted] = useState(false); const [stageMounted, setStageMounted] = useState(false); const viewTx = useViewTransition(view, VIEW_ORDER, 340);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('local'); const [requestedSettingsSubTab, setRequestedSettingsSubTab] = useState<{ seq: number; tab: SettingsTab; sub: string } | null>(null); const settingsSubSeqRef = useRef(0); const [focusPeerRequest, setFocusPeerRequest] = useState<{ seq: number; peerId: string } | null>(null); const focusPeerSeqRef = useRef(0); const settingsDirtyRef = useRef(false); const settingsSavingRef = useRef(false); const settingsSaveRef = useRef<(() => Promise<boolean>) | null>(null); const settingsResetRef = useRef<(() => void) | null>(null); const [sideCollapsed, setSideCollapsed] = useState<boolean>(() => { try { return localStorage.getItem('bothub.sideCollapsed') === '1' && matchMedia('(min-width: 821px)').matches; } catch { return false; } }); const [sideWidth, setSideWidth] = useState<number | null>(() => { try { return parseSavedSidebarWidth(localStorage.getItem('bothub.sideWidth'), typeof window !== 'undefined' ? window.innerWidth : undefined); } catch { return null; } }); const [sideResizing, setSideResizing] = useState(false); const [mobileSideOpen, setMobileSideOpen] = useState(false); const [deskOpen, setDeskOpen] = useState(false); const [standaloneDesktop, setStandaloneDesktop] = useState<StandaloneDesktopState>(null);
  const [desktopTargets, setDesktopTargets] = useState<DesktopTarget[]>([]); const [botStages, setBotStages] = useState<Record<string, BotStageState>>({}); const [stageInsert, setStageInsert] = useState<{ seq: number; botId: string; text: string; } | null>(null); const [deskTarget, setDeskTarget] = useState('local'); const [activeDeskTarget, setActiveDeskTarget] = useState<ActiveDesktopTarget>({ target: 'local', temporary: false }); const [deskChatOpen, setDeskChatOpen] = useState(false); const [panelOpen, setPanelOpen] = useState(false); const [botInfoOpen, setBotInfoOpen] = useState(false); if (view === 'settings' && !settingsMounted) setSettingsMounted(true); if (view === 'chat' && botInfoOpen && !botInfoMounted) setBotInfoMounted(true); if (deskOpen && !stageMounted) setStageMounted(true); const [botInfoSection, setBotInfoSection] = useState<BotInfoSection>('overview'); const [botInfoReturn, setBotInfoReturn] = useState<{ kind: 'chat' } | { kind: 'settings'; tab: SettingsTab }>({ kind: 'chat' }); const [settingsReturnBot, setSettingsReturnBot] = useState<{ botId: string; section: BotInfoSection; returnTo: { kind: 'chat' } | { kind: 'settings'; tab: SettingsTab } } | null>(null); const botInfoDirtyRef = useRef(false); const botInfoSavingRef = useRef(false); const botInfoSaveRef = useRef<(() => Promise<boolean>) | null>(null); const botInfoResetRef = useRef<(() => void) | null>(null); const [panelDetail, setPanelDetail] = useState<BotDetail | null>(null); const [collabPeerId, setCollabPeerId] = useState<string | null>(null); const [routineRefreshSeq, setRoutineRefreshSeq] = useState(0); const [clusterRefreshSeq, setClusterRefreshSeq] = useState(0); const [offlinePrimaryHosts, setOfflinePrimaryHosts] = useState<import('./types').PrimaryHostOfflineAlert[]>([]); const [systemAlerts, setSystemAlerts] = useState<import('./types').SystemAlert[]>([]); const [lanJoinRequests, setLanJoinRequests] = useState<import('./types').LANJoinRequestView[]>([]); const [intranetPickReq, setIntranetPickReq] = useState<IntranetDevicePickRequest | null>(null); const [projectRefreshSeq, setProjectRefreshSeq] = useState(0); const [hostDisconnected, setHostDisconnected] = useState(false); const hostDisconnectTimerRef = useRef<number | null>(null);
  const [vaultRefreshSeq, setVaultRefreshSeq] = useState(0); const [createOpen, setCreateOpen] = useState(false); const [unboxOpen, setUnboxOpen] = useState(false); const [unboxStep, setUnboxStep] = useState<1 | 2 | 3>(1); const [bootReady, setBootReady] = useState(false); const [bootError, setBootError] = useState(''); const [loginOpen, setLoginOpen] = useState(false); const [loginPendingBots, setLoginPendingBots] = useState(false); const [confirmOpts, setConfirmOpts] = useState<ConfirmOptions | null>(null); const [htmlPreview, setHtmlPreview] = useState<HtmlPreviewTarget | null>(null); const [toastMsg, setToastMsg] = useState(''); const [toastAction, setToastAction] = useState<ToastAction | null>(null); const [routeScrollReq, setRouteScrollReq] = useState<HashRouteScrollRequest | null>(null); const seenIdsRef = useRef<Set<string>>(new Set()); const liveMessageIdsRef = useRef<Set<string>>(new Set()); const toastTimerRef = useRef<number | null>(null); const unboxAutoPromptedRef = useRef(false); const esRef = useRef<EventSource | null>(null); const lastEventIdRef = useRef<number>(0); const sseOnlineRef = useRef<boolean>(false); const sseGenRef = useRef<number>(0); const langRef = useRef(lang); const botsRef = useRef(bots); const activeBotIdRef = useRef(activeBotId);
  const msgsMapRef = useRef(msgsMap); const lastMapRef = useRef(lastMap); const tasksMapRef = useRef(tasksMap); const ripplesMapRef = useRef(ripplesMap); const botStagesRef = useRef(botStages); const serverInfoRef = useRef(serverInfo); const viewRef = useRef(view); const deskOpenRef = useRef(deskOpen); const deskTargetRef = useRef(deskTarget); const activeDeskTargetRef = useRef(activeDeskTarget); const activeBotDesktopTargetRef = useRef(''); const panelOpenRef = useRef(panelOpen); const botInfoOpenRef = useRef(botInfoOpen); const panelDetailRef = useRef(panelDetail); const bootReadyRef = useRef(bootReady); const loginOpenRef = useRef(loginOpen); const loginPendingBotsRef = useRef(loginPendingBots); const pendingHashRouteRef = useRef<HashRoute | null>(null); const routeScrollSeqRef = useRef(0); const hashNavSeqRef = useRef(0); const inputRef = useRef<HTMLTextAreaElement>(null); const deskInputRef = useRef<HTMLTextAreaElement>(null); const filterInputRef = useRef<HTMLInputElement>(null); langRef.current = lang; botsRef.current = bots; activeBotIdRef.current = activeBotId; msgsMapRef.current = msgsMap; lastMapRef.current = lastMap; tasksMapRef.current = tasksMap; ripplesMapRef.current = ripplesMap; botStagesRef.current = botStages; serverInfoRef.current = serverInfo;
  viewRef.current = view; deskOpenRef.current = deskOpen; deskTargetRef.current = deskTarget; activeDeskTargetRef.current = activeDeskTarget; panelOpenRef.current = panelOpen; botInfoOpenRef.current = botInfoOpen; panelDetailRef.current = panelDetail; bootReadyRef.current = bootReady; loginOpenRef.current = loginOpen; loginPendingBotsRef.current = loginPendingBots; const clearToast = useCallback(() => { if (toastTimerRef.current) { window.clearTimeout(toastTimerRef.current); toastTimerRef.current = null; } setToastMsg(''); setToastAction(null); }, []); const showToast = useCallback((msg: string, action?: ToastAction) => { setToastMsg(msg); setToastAction(action ?? null); if (toastTimerRef.current) window.clearTimeout(toastTimerRef.current); toastTimerRef.current = window.setTimeout(() => { setToastMsg(''); setToastAction(null); }, action ? 4500 : 2600); }, []); const hasServerCap = useCallback((cap: string) => { if (unsupportedCaps.has(cap)) return false; if (serverInfo) return Array.isArray(serverInfo.capabilities) && serverInfo.capabilities.includes(cap); return true; }, [serverInfo, unsupportedCaps]); const markCapUnsupported = useCallback((cap: string) => { setUnsupportedCaps((prev) => { if (prev.has(cap)) return prev; const next = new Set(prev); next.add(cap); return next; }); }, []); const canUseFiles = hasServerCap('stage.files'); const canUseTerminal = hasServerCap('stage.terminal');
  const canCheckUpdate = hasServerCap('update.check'); const canApplyUpdate = hasServerCap('update.apply'); const serverSupportsClientMsgIDEcho = Boolean(Array.isArray(serverInfo?.capabilities) && serverInfo.capabilities.includes('chat.client_msg_id_echo')); const serverSupportsLiveTurnAnchor = Boolean(Array.isArray(serverInfo?.capabilities) && serverInfo.capabilities.includes('chat.live_turn_anchor')); const serverSupportsPagination = Boolean(!unsupportedCaps.has('chat.message_pagination') && Array.isArray(serverInfo?.capabilities) && serverInfo.capabilities.includes('chat.message_pagination')); const serverSupportsReadSync = Boolean(!unsupportedCaps.has('chat.read_sync') && Array.isArray(serverInfo?.capabilities) && serverInfo.capabilities.includes('chat.read_sync')); const serverSupportsGlobalSearch = Boolean(!unsupportedCaps.has('chat.global_search') && Array.isArray(serverInfo?.capabilities) && serverInfo.capabilities.includes('chat.global_search')); const serverSupportsClientMsgIDEchoRef = useRef(serverSupportsClientMsgIDEcho); serverSupportsClientMsgIDEchoRef.current = serverSupportsClientMsgIDEcho; const serverSupportsPaginationRef = useRef(serverSupportsPagination); serverSupportsPaginationRef.current = serverSupportsPagination; const serverSupportsReadSyncRef = useRef(serverSupportsReadSync); serverSupportsReadSyncRef.current = serverSupportsReadSync; const [terminalsMap, setTerminalsMap] = useState<Record<string, TerminalSession>>({}); const terminalsMapRef = useRef(terminalsMap); terminalsMapRef.current = terminalsMap; const [terminalTargets, setTerminalTargets] = useState<TerminalTarget[]>([]); const terminalTargetsRef = useRef<TerminalTarget[]>([]); terminalTargetsRef.current = terminalTargets; const [codeRunMenu, setCodeRunMenu] = useState<{ x: number; y: number; code: string; botId: string; taskId?: string; targets: TerminalTarget[]; } | null>(null); const openStageWithTabRef = useRef<(botId: string, tab: StageTab, replaceNew?: boolean) => void>(() => {}); const execCodeInTerminal = useCallback((botId: string, command: string, taskId?: string, target?: string) => { void runBotTerminalCommand(botId, { command, taskId, target }) .then((term) => { setTerminalsMap((prev) => ({ ...prev, [term.id]: term })); const tab = createTerminalTab(term, (k, vars) => translate(langRef.current, k, vars)); setDeskChatOpen(window.innerWidth > 820); openStageWithTabRef.current(botId, tab, false); }) .catch((err) => { showToast(err instanceof Error ? err.message : translate(langRef.current, 'terminalCreateFailed')); }); }, [showToast]); useEffect(() => { if (!bootReady || loginOpen || !canUseTerminal) return; let alive = true; void listTerminalTargets() .then((list) => { if (alive) setTerminalTargets(list); }) .catch(() => {}); return () => { alive = false; }; }, [bootReady, loginOpen, canUseTerminal]); useEffect(() => { if (!codeRunMenu) return; const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setCodeRunMenu(null); }; const onDown = (e: MouseEvent) => { const el = e.target as HTMLElement | null; if (!el?.closest('.code-run-menu') && !el?.closest('[data-run]')) setCodeRunMenu(null); }; document.addEventListener('keydown', onKey); document.addEventListener('mousedown', onDown); return () => { document.removeEventListener('keydown', onKey); document.removeEventListener('mousedown', onDown); }; }, [codeRunMenu]); const refreshUpdateStatus = useCallback(async () => { try { const st = await fetchUpdateStatus(); setUpdateStatus(st); } catch (e) { if (isUnsupportedCapabilityError(e)) { markCapUnsupported('update.check'); } } }, [markCapUnsupported]); const handleCheckUpdates = useCallback(async () => { setUpdateChecking(true); try { const st = await checkForUpdates(); setUpdateStatus(st); } catch (e) { if (isUnsupportedCapabilityError(e)) { markCapUnsupported('update.check'); } else if (e instanceof Error && e.message !== 'unauthorized') { showToast(e.message); } } finally { setUpdateChecking(false); } }, [markCapUnsupported, showToast]);
  const handleSaveUpdateConfig = useCallback(async (patch: { autoCheck?: boolean; autoApply?: boolean; autoFollowPeers?: boolean; interval?: string; channel?: string; }) => { try { const st = await saveUpdateConfig(patch); setUpdateStatus(st); showToast(t('updateConfigSaved')); } catch (e) { if (isUnsupportedCapabilityError(e)) { markCapUnsupported('update.check'); } else if (e instanceof Error && e.message !== 'unauthorized') { showToast(e.message); } } }, [markCapUnsupported, showToast, t]); const handleApplyUpdate = useCallback(async () => { try { const st = await applyUpdate({}); setUpdateStatus(st); } catch (e) { if (e instanceof APIError && e.code === 'self_update_unsupported') { showToast(t('updateErrUnsupported')); } else if (isUnsupportedCapabilityError(e)) { markCapUnsupported('update.apply'); } else if (e instanceof Error && e.message !== 'unauthorized') { showToast(e.message); } } }, [markCapUnsupported, showToast, t]);
  const handleCancelUpdate = useCallback(async () => { try { const st = await cancelUpdate(); setUpdateStatus(st); } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') { showToast(e.message); } } }, [showToast]); const handleRestartUpdateNow = useCallback(async () => { try { const st = await restartUpdateNow(); setUpdateStatus(st); } catch (e) { if (e instanceof Error && e.message !== 'unauthorized') { showToast(e.message); } } }, [showToast]); useEffect(() => { if (!canUseFiles) { setBotStages((prev) => { let changed = false; const next: Record<string, BotStageState> = {}; for (const [bid, st] of Object.entries(prev)) { const filtered = st.tabs.filter((x) => x.kind !== 'files' && (x.kind !== 'file' || isMediaFileTab(x))); if (filtered.length !== st.tabs.length) { changed = true; next[bid] = ensureNonEmptyStageState({ ...st, tabs: filtered }, t); } else { next[bid] = st; } } return changed ? next : prev; }); } }, [canUseFiles, t]); useEffect(() => { document.documentElement.lang = lang; }, [lang]);
  useEffect(() => {
    if (!bootReady || loginOpen) return;
    let cancelled = false;
    api<ClusterStatus>('/api/cluster/status')
      .then((st) => {
        if (!cancelled) saveKnownPeerHosts(st);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [bootReady, loginOpen, clusterRefreshSeq]);
  useEffect(() => {
    return () => {
      if (hostDisconnectTimerRef.current !== null) {
        window.clearTimeout(hostDisconnectTimerRef.current);
        hostDisconnectTimerRef.current = null;
      }
    };
  }, []);
  const handleSseConnectionChange = useCallback((online: boolean) => {
    if (online) {
      if (hostDisconnectTimerRef.current !== null) {
        window.clearTimeout(hostDisconnectTimerRef.current);
        hostDisconnectTimerRef.current = null;
      }
      setHostDisconnected(false);
    } else if (bootReadyRef.current && !loginOpenRef.current) {
      if (hostDisconnectTimerRef.current === null) {
        hostDisconnectTimerRef.current = window.setTimeout(() => {
          hostDisconnectTimerRef.current = null;
          if (!sseOnlineRef.current && bootReadyRef.current && !loginOpenRef.current) {
            setHostDisconnected(true);
          }
        }, 2500);
      }
    }
  }, []);
  useEffect(() => { if (!bootReady || loginOpen) return; let cancelled = false; api<{ requests?: import('./types').LANJoinRequestView[]; }>('/api/mesh/join-requests') .then((res) => { if (!cancelled) setLanJoinRequests(res.requests || []); }) .catch(() => {}); return () => { cancelled = true; }; }, [bootReady, loginOpen]);
  useEffect(() => {
    document.documentElement.style.removeProperty('--accent'); document.documentElement.style.removeProperty('--accent-text'); try { localStorage.removeItem('bothub.accent'); } catch {} setUnauthorizedHandler(() => { esRef.current?.close(); esRef.current = null; sseOnlineRef.current = false; sseGenRef.current += 1; setUnsupportedCaps(new Set()); setCompatDismissedProto(0); setLoginOpen(true); }); const normalizeDeviceTargetForIntranet = (raw?: string, selfHostId?: string): string => { const trimmed = (raw || '').trim().replace(/:virtual(?::[^:]*)?$/i, ''); if (!trimmed) return ''; if (trimmed.toLowerCase() === 'local') { return selfHostId ? `host:${selfHostId}` : 'local'; } if (trimmed.toLowerCase().startsWith('host:')) { return `host:${trimmed.slice(5)}`; } return `host:${trimmed}`; };
    const onDocCopyClick = (e: MouseEvent) => {
      const target = e.target as HTMLElement | null; const extAnchor = target?.closest<HTMLAnchorElement>('.md a[href]');
      if (extAnchor && !extAnchor.hasAttribute('data-md-href') && extAnchor.dataset.externalOpen !== '1') {
        const rawHref = extAnchor.getAttribute('href') || ''; const loopback = parseLoopbackHttpLink(rawHref); const isSelfHubOrigin = loopback !== null && String(loopback.port) === window.location.port && loopback.hostname === window.location.hostname.toLowerCase();
        if (loopback && !isSelfHubOrigin) {
          const botId = activeBotIdRef.current;
          if (botId) {
            e.preventDefault(); const tNow = (k: string, vars?: Record<string, string | number>) => translate(langRef.current, k, vars); const bot = botsRef.current.find((b) => b.id === botId); const selfHostId = serverInfoRef.current?.hostId || ''; const taskEl = extAnchor.closest<HTMLElement>('[data-task-id]'); const msgEl = extAnchor.closest<HTMLElement>('[data-mid]'); let attributedTarget = '';
            if (taskEl?.dataset.taskId) { const tid = taskEl.dataset.taskId; const task = (tasksMapRef.current[botId] || []).find((tk) => tk.id === tid) || Object.values(tasksMapRef.current) .flat() .find((tk) => tk.id === tid); const rawTaskDev = task?.placement?.targetDeviceId || task?.deviceId; attributedTarget = normalizeDeviceTargetForIntranet(rawTaskDev, selfHostId); } else { const msgRole = msgEl?.dataset.msgRole || ''; const originHost = msgEl?.dataset.originHost || ''; const boundTarget = bot?.projectTarget || bot?.desktopTarget || ''; if (msgRole && msgRole !== 'user') { attributedTarget = normalizeDeviceTargetForIntranet(boundTarget || originHost, selfHostId); } else if (boundTarget) { attributedTarget = normalizeDeviceTargetForIntranet(boundTarget, selfHostId); } } if (attributedTarget) { setDeskChatOpen(window.innerWidth > 820); openStageWithTabRef.current(botId, createBrowserTab({ target: attributedTarget, port: loopback.port, path: loopback.path, botId }, tNow), false); return; }
            void fetchIntranetServices(false) .then((res) => { const matches = (res.services || []).filter((s) => s.port === loopback.port); if (matches.length > 1) { setIntranetPickReq({ botId, port: loopback.port, path: loopback.path, candidates: matches }); return; } const chosen = matches[0]; const fallbackTarget = res.selfHostId ? `host:${res.selfHostId}` : 'local'; setDeskChatOpen(window.innerWidth > 820); openStageWithTabRef.current(botId, createBrowserTab({ target: chosen ? chosen.target : fallbackTarget, port: loopback.port, deviceName: chosen?.deviceName || res.selfDeviceName, title: chosen?.title, path: loopback.path, botId }, tNow), false); }) .catch(() => { const fallbackTarget = selfHostId ? `host:${selfHostId}` : 'local'; setDeskChatOpen(window.innerWidth > 820); openStageWithTabRef.current(botId, createBrowserTab({ target: fallbackTarget, port: loopback.port, path: loopback.path, botId }, tNow), false); }); return;
          }
        }
      }
      const mdLink = target?.closest<HTMLElement>('a[data-md-href]');
      if (mdLink) {
        e.preventDefault(); const rawHref = mdLink.dataset.mdHref || ''; const botId = activeBotIdRef.current; const bot = botsRef.current.find((b) => b.id === botId); const fileRoot = mdLink.closest<HTMLElement>('[data-file-path]'); const currentFilePath = fileRoot?.dataset.filePath || undefined; const resolved = resolveWorkspaceLink(rawHref, { botId: botId || undefined, botWorkspace: bot?.workspace, currentFilePath }); if (!resolved) return; const tNow = (k: string, vars?: Record<string, string | number>) => translate(langRef.current, k, vars); if (resolved.kind === 'file' && botId) { setDeskChatOpen(window.innerWidth > 820); openStageWithTabRef.current(botId, createFileTab(resolved.relPath), false); return; } if (resolved.kind === 'files' && botId) { setDeskChatOpen(window.innerWidth > 820); openStageWithTabRef.current(botId, createFilesTab(tNow, resolved.relPath), false); return; }
        if (resolved.kind === 'unmapped_file') { if (navigator.clipboard?.writeText) { void navigator.clipboard .writeText(resolved.path) .then(() => showToast(tNow('filePathCopied'))) .catch(() => showToast(resolved.path)); } else { showToast(resolved.path); } } return;
      }
      const runBtn = target?.closest<HTMLElement>('[data-run]'); if (runBtn) { const code = runBtn.closest('.code')?.querySelector('code')?.textContent || runBtn.dataset.run || ''; const botId = activeBotIdRef.current; if (!code.trim() || !botId) return; const taskEl = runBtn.closest<HTMLElement>('[data-task-id]'); const taskId = taskEl?.dataset.taskId || undefined; const rect = runBtn.getBoundingClientRect(); const openMenuOrRun = (list: TerminalTarget[]) => { if (list.length > 1) { const menuW = 220; const x = Math.min(Math.max(8, rect.right - menuW), window.innerWidth - menuW - 8); const y = Math.min(rect.bottom + 6, window.innerHeight - 240); setCodeRunMenu({ x, y, code, botId, taskId, targets: list }); } else { execCodeInTerminal(botId, code, taskId, list[0]?.id); } }; const cached = terminalTargetsRef.current; if (cached.length > 0) { openMenuOrRun(cached); } else { void listTerminalTargets().then((list) => { setTerminalTargets(list); openMenuOrRun(list); }).catch(() => { execCodeInTerminal(botId, code, taskId); }); } return; } const copyBtn = target?.closest<HTMLElement>('[data-copy]'); if (!copyBtn) return; const code = copyBtn.closest('.code')?.querySelector('code')?.textContent || copyBtn.dataset.copy || ''; if (!navigator.clipboard?.writeText) return;
      void navigator.clipboard .writeText(code) .then(() => { copyBtn.textContent = translate(langRef.current, 'copied'); window.setTimeout(() => { copyBtn.textContent = translate(langRef.current, 'copy'); }, 1200); }) .catch(() => { showToast(translate(langRef.current, 'copyFailed')); });
    };
    document.addEventListener('click', onDocCopyClick); const uninstallDrag = installMacWindowDragBridge(); return () => { document.removeEventListener('click', onDocCopyClick); setUnauthorizedHandler(null); uninstallDrag(); };
  }, [execCodeInTerminal, showToast]);
  const confirmLeaveSettingsThen = useCallback((proceed: () => void, isTabSwitch = false) => { if (settingsSavingRef.current) return; if (!settingsDirtyRef.current) { proceed(); return; } setConfirmOpts({ title: t('unsavedTitle'), text: t('unsavedDesc'), altText: t('discardChanges'), altClass: 'bad', onAlt: () => { settingsResetRef.current?.(); proceed(); }, okText: isTabSwitch ? t('saveAndSwitch') : t('saveAndLeave'), okClass: 'go', onOk: async () => { if (settingsSavingRef.current) return; settingsSavingRef.current = true; try { const ok = await settingsSaveRef.current?.(); if (ok !== false) proceed(); } finally { settingsSavingRef.current = false; } } }); }, [t]); const confirmLeaveBotInfoThen = useCallback((proceed: () => void) => { if (botInfoSavingRef.current) return; if (!botInfoDirtyRef.current) { proceed(); return; } setConfirmOpts({ title: t('unsavedTitle'), text: t('unsavedDesc'), altText: t('discardChanges'), altClass: 'bad', onAlt: () => { botInfoResetRef.current?.(); botInfoDirtyRef.current = false; proceed(); }, okText: t('saveAndLeave'), okClass: 'go', onOk: async () => { if (botInfoSavingRef.current) return; botInfoSavingRef.current = true; try { const ok = await botInfoSaveRef.current?.(); if (ok !== false) { botInfoDirtyRef.current = false; proceed(); } } finally { botInfoSavingRef.current = false; } } }); }, [t]); const closeAllOverlays = useCallback(() => { setMobileSideOpen(false); setPanelOpen(false); setCollabPeerId(null); setCreateOpen(false); setHtmlPreview(null); }, []);
  const { loadMessages, loadOlderMessages, loadNewerMessages, loadMessagesAround, jumpToLatestMessages, paginationMap, paginationMapRef, messageSyncSeqMap, loadingMessagesMap, markMessageUpdated, onBotMessagesMutated, invalidateSyncedBots, evictInactiveMessages, loadBotTasks, loadBotRipples, loadBots, loadSettings, loadModels, resetModels, refreshNodes, refreshTakeovers, applyActiveDesktopTarget, refreshActiveDesktopTarget, selectDesktopTarget, refreshQuestions, refreshApprovals, refreshSecrets, removeBotLocally } = useHubData({ t, showToast, botsRef, msgsMapRef, lastMapRef, tasksMapRef, sseOnlineRef, sseGenRef, activeBotIdRef, activeBotDesktopTargetRef, activeDeskTargetRef, deskOpenRef, deskTargetRef, panelOpenRef, panelDetailRef, seenIdsRef, serverSupportsClientMsgIDEchoRef, serverSupportsPaginationRef, serverSupportsReadSyncRef, modelsRef, modelNamesRef, modelsInFlightRef, setBots, setTasksMap, setBotStages, setRipplesMap, setNodes, setActiveBotId, setMsgsMap, setLastMap, setUnreadMap, setReadStateMap, setToolMap, setSettings, setModelsMap, setModelNamesMap, setTakeovers, setApprovals, setQuestions, setSecrets, setServerInfo, setActiveDeskTarget, setDesktopTargets, setDeskTarget, setPanelOpen }); const reloadBots = useCallback(async () => { await loadBots(); }, [loadBots]); const pendingPinnedSyncRef = useRef<string[] | null>(null);
  const clearDetachedNewCount = useCallback((botId: string) => {
    setDetachedNewCountMap((prev) => {
      if (!prev[botId]) return prev;
      const copy = { ...prev };
      delete copy[botId];
      return copy;
    });
  }, []);
  const handleJumpToLatestMessages = useCallback(async (botId: string) => {
    clearDetachedNewCount(botId);
    await jumpToLatestMessages(botId);
  }, [clearDetachedNewCount, jumpToLatestMessages]);
  const handleLoadNewerMessages = useCallback(async (botId: string) => {
    const added = await loadNewerMessages(botId);
    if (!paginationMapRef.current[botId]?.hasMoreAfter) {
      clearDetachedNewCount(botId);
    }
    return added;
  }, [clearDetachedNewCount, loadNewerMessages, paginationMapRef]);
  const handleClearUnreadDivider = useCallback((botId: string) => {
    setUnreadDividerSnapshot((prev) => (prev && prev.botId === botId ? null : prev));
  }, []);
  const handleBeforeSelectBot = useCallback((nextBotId: string) => {
    initialUnreadCapturedRef.current = true;
    const snap = captureUnreadDividerSnapshot(nextBotId, readStateMapRef.current[nextBotId]);
    setUnreadDividerSnapshot(snap);
    clearDetachedNewCount(nextBotId);
  }, [clearDetachedNewCount]);
  useEffect(() => {
    if (initialUnreadCapturedRef.current || !activeBotId || !serverSupportsReadSync) return;
    const st = readStateMap[activeBotId];
    if (!st) return;
    initialUnreadCapturedRef.current = true;
    const snap = captureUnreadDividerSnapshot(activeBotId, st);
    if (snap) setUnreadDividerSnapshot(snap);
  }, [activeBotId, readStateMap, serverSupportsReadSync]);
  const applyReadPayloadLocally = useCallback((payload: BotReadPayload) => {
    if (!payload?.botId) return;
    const nextRead = readStateFromPayload(payload);
    setReadStateMap((prev) => (areBotReadStatesEqual(prev[payload.botId], nextRead) ? prev : { ...prev, [payload.botId]: nextRead }));
    setBots((prev) => {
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
  }, []);
  const handleReportBotRead = useCallback((botId: string, target?: { lastReadMsgId?: string; lastReadAt?: string }) => {
    if (!botId || !serverSupportsReadSyncRef.current || loginOpenRef.current) return;
    const curRead = readStateMapRef.current[botId];
    const hasPending = hasUnreadIndicator(curRead);
    const normalizedTarget = target?.lastReadMsgId ? { lastReadMsgId: target.lastReadMsgId, lastReadAt: target.lastReadAt || '' } : null;
    if (!shouldReportReadCursor(lastReportedReadRef.current[botId], normalizedTarget, hasPending)) {
      return;
    }
    const existingTimer = readReportTimersRef.current.get(botId);
    if (existingTimer !== undefined) {
      window.clearTimeout(existingTimer);
    }
    const timerId = window.setTimeout(() => {
      readReportTimersRef.current.delete(botId);
      if (!serverSupportsReadSyncRef.current || loginOpenRef.current) return;
      const latestCur = readStateMapRef.current[botId];
      const latestPending = hasUnreadIndicator(latestCur);
      if (!shouldReportReadCursor(lastReportedReadRef.current[botId], normalizedTarget, latestPending)) {
        return;
      }
      const prevReported = lastReportedReadRef.current[botId];
      if (normalizedTarget) {
        lastReportedReadRef.current[botId] = normalizedTarget;
      }
      void markBotRead(botId, normalizedTarget ? { lastReadMsgId: normalizedTarget.lastReadMsgId, lastReadAt: normalizedTarget.lastReadAt || undefined } : {})
        .then((payload) => {
          if (payload.lastReadMsgId) {
            lastReportedReadRef.current[botId] = { lastReadMsgId: payload.lastReadMsgId, lastReadAt: payload.lastReadAt };
          }
          applyReadPayloadLocally(payload);
        })
        .catch((err) => {
          if (isUnsupportedCapabilityError(err)) {
            markCapUnsupported('chat.read_sync');
            return;
          }
          if (normalizedTarget && lastReportedReadRef.current[botId] === normalizedTarget) {
            if (prevReported) lastReportedReadRef.current[botId] = prevReported;
            else delete lastReportedReadRef.current[botId];
          }
        });
    }, READ_REPORT_DEBOUNCE_MS);
    readReportTimersRef.current.set(botId, timerId);
  }, [applyReadPayloadLocally, markCapUnsupported]);
  useEffect(() => () => {
    readReportTimersRef.current.forEach((tId) => window.clearTimeout(tId));
    readReportTimersRef.current.clear();
  }, []);
  const { pageVisible } = usePresence({
    enabled: bootReady && !loginOpen && serverSupportsReadSync,
    clientId: presenceClientId,
    deviceId: presenceDeviceId,
    activeBotId,
    view,
    loginOpen,
    unboxOpen,
    botInfoOpen,
    standaloneDeskOpen: Boolean(standaloneDesktop),
    deskOpen,
    deskChatOpen,
    onUnsupported: useCallback(() => markCapUnsupported('chat.read_sync'), [markCapUnsupported]),
  });
  const pageVisibleRef = useRef(pageVisible);
  pageVisibleRef.current = pageVisible;
  useEffect(() => {
    if (typeof document === 'undefined') return;
    let hiddenTimer: number | null = null;
    const trimBackgroundCaches = () => {
      clearMarkdownCache();
      evictInactiveMessages(activeBotIdRef.current);
    };
    const clearTimer = () => {
      if (hiddenTimer !== null) {
        window.clearTimeout(hiddenTimer);
        hiddenTimer = null;
      }
    };
    const onVisibility = () => {
      clearTimer();
      if (document.hidden) {
        hiddenTimer = window.setTimeout(() => {
          hiddenTimer = null;
          if (document.hidden) trimBackgroundCaches();
        }, 30_000);
      }
    };
    const onShellHidden = () => {
      clearTimer();
      trimBackgroundCaches();
    };
    document.addEventListener('visibilitychange', onVisibility);
    window.addEventListener('pebble:shell-hidden', onShellHidden);
    return () => {
      clearTimer();
      document.removeEventListener('visibilitychange', onVisibility);
      window.removeEventListener('pebble:shell-hidden', onShellHidden);
    };
  }, [evictInactiveMessages]);
  const pinnedSyncLoopRef = useRef(false); const [pinnedSyncInFlight, setPinnedSyncInFlight] = useState(false); const syncPinnedBots = useCallback((pinnedIds: string[]) => { pendingPinnedSyncRef.current = pinnedIds; if (pinnedSyncLoopRef.current) return; pinnedSyncLoopRef.current = true; setPinnedSyncInFlight(true); void (async () => { try { while (pendingPinnedSyncRef.current !== null) { const batch = pendingPinnedSyncRef.current; pendingPinnedSyncRef.current = null; try { const updated = await api<SettingsData>('/api/settings', { method: 'PATCH', body: JSON.stringify({ pinnedBots: batch }) }); if (pendingPinnedSyncRef.current === null) { setSettings(updated); } } catch {} } } finally { pinnedSyncLoopRef.current = false; setPinnedSyncInFlight(false); } })(); }, []);
  const { selectBot, openPanel, openBotInfo, fetchBotDetail, handleResolveTakeover, handleReplyApproval, handleRespondCard, handleSelectNextStep, handleUpdateBotRuntime, handleChangePermissionMode, handleReplyQuestion, handleRespondSecret, handleSendMessage, handleRetryFailedMessage, handleDeleteFailedMessage, handleInterrupt } = useHubActions({ t, showToast, activeBotId, bots, activeBotIdRef, deskOpenRef, viewRef, settingsDirtyRef, botInfoOpenRef, botInfoDirtyRef, panelDetailRef, inputRef, serverSupportsReadSyncRef, onBeforeSelectBot: handleBeforeSelectBot, closeAllOverlays, confirmLeaveSettingsThen, confirmLeaveBotInfoThen, loadMessages, loadBotTasks, loadBotRipples, loadBots: reloadBots, loadSettings, refreshApprovals, refreshQuestions, refreshSecrets, setActiveBotId, setUnreadMap, setView, setBotInfoOpen, setPanelDetail, setPanelOpen, setTakeovers, setApprovals, setBots, setQuestions, setSecrets, setMsgsMap });
  const leaveSettings = useCallback(() => { confirmLeaveSettingsThen(() => { if (settingsReturnBot && botsRef.current.some((b) => b.id === settingsReturnBot.botId)) { const ret = settingsReturnBot; setSettingsReturnBot(null); setBotInfoReturn(ret.returnTo); setBotInfoSection(ret.section); setView('chat'); void openBotInfo(ret.botId); } else { setSettingsReturnBot(null); setView('chat'); } }, false); }, [confirmLeaveSettingsThen, openBotInfo, settingsReturnBot]);
  const leaveBotInfo = useCallback(() => { confirmLeaveBotInfoThen(() => { if (botInfoReturn.kind === 'settings') { const tab = botInfoReturn.tab; setBotInfoReturn({ kind: 'chat' }); setBotInfoOpen(false); setSettingsTab(tab); setView('settings'); void loadSettings(); } else { setBotInfoOpen(false); } }); }, [botInfoReturn, confirmLeaveBotInfoThen, loadSettings]);
  const handleOpenBotInfoFresh = useCallback((botId?: string) => { setBotInfoReturn({ kind: 'chat' }); setBotInfoSection('overview'); return openBotInfo(botId); }, [openBotInfo]);
  const handleSidebarOpenBotSettings = useCallback((botId: string) => { confirmLeaveSettingsThen(() => { closeAllOverlays(); setSettingsReturnBot(null); setBotInfoReturn({ kind: 'settings', tab: settingsTab }); setBotInfoSection('overview'); setView('chat'); void openBotInfo(botId); }, false); }, [closeAllOverlays, confirmLeaveSettingsThen, openBotInfo, settingsTab]);
  const handleOpenGlobalSettingsFromBot = useCallback((tab: SettingsTab, sub?: string) => { confirmLeaveBotInfoThen(() => { const botId = panelDetailRef.current?.id || activeBotIdRef.current || ''; closeAllOverlays(); setBotInfoOpen(false); setBotInfoReturn({ kind: 'chat' }); setSettingsReturnBot(botId ? { botId, section: botInfoSection, returnTo: botInfoReturn } : null); setStandaloneDesktop(null); setDeskOpen(false); setSettingsTab(tab); if (sub) { settingsSubSeqRef.current += 1; setRequestedSettingsSubTab({ seq: settingsSubSeqRef.current, tab, sub }); } setView('settings'); void loadSettings(); }); }, [botInfoReturn, botInfoSection, closeAllOverlays, confirmLeaveBotInfoThen, loadSettings]); const activeBot = bots.find((b) => b.id === activeBotId); activeBotDesktopTargetRef.current = activeBot?.desktopTarget || ''; const selfDeviceName = useMemo(() => settings?.node?.name?.trim() || settings?.onboarding?.deviceName?.trim() || desktopTargets.find((tr) => tr.local && !tr.virtual)?.name?.trim() || '', [settings?.node?.name, settings?.onboarding?.deviceName, desktopTargets]); useEffect(() => { const stage = activeBotId ? botStagesRef.current[activeBotId] : undefined; const activeStageTab = stage?.tabs.find((tab) => tab.id === stage.activeTabId); if (activeStageTab?.kind === 'desktop' && activeStageTab.target) { setDeskTarget(activeStageTab.target); return; } const bound = activeBot?.desktopTarget || ''; if (bound) { setDeskTarget(bound); return; } if (deskOpenRef.current && deskTargetRef.current && deskTargetRef.current.trim().toLowerCase() !== 'local') { return; } setDeskTarget(activeDeskTargetRef.current.target || 'local'); }, [activeBotId, activeBot?.desktopTarget]); const effectiveNodes = nodesFromEvents ?? nodes; const shadeOpen = mobileSideOpen || panelOpen || Boolean(collabPeerId); const openStageShell = useCallback(() => { setPanelOpen(false); setMobileSideOpen(false); setCollabPeerId(null); setCreateOpen(false); if (!deskOpenRef.current) { setDeskChatOpen(window.innerWidth > 820); setDeskOpen(true); } }, []); const clearUnreadLatestStage = useCallback((botId: string) => { setBotStages((prev) => { const cur = prev[botId]; if (!cur?.unreadLatestStageId) return prev; return { ...prev, [botId]: { ...cur, unreadLatestStageId: undefined } }; }); }, []); useEffect(() => { if (deskOpen && activeBotId) { clearUnreadLatestStage(activeBotId); } }, [deskOpen, activeBotId, clearUnreadLatestStage]);
  const openStageWithTab = useCallback((botId: string, tab: StageTab, replaceNew = false) => { if (!botId) return; setBotStages((prev) => { const cur = prev[botId]; const updated = replaceNew ? replaceNewTabOrOpen(cur, tab) : upsertTab(cur, tab, true); return { ...prev, [botId]: { ...updated, unreadLatestStageId: undefined } }; }); if (tab.kind === 'desktop' && tab.target) { setDeskTarget(tab.target); } openStageShell(); }, [openStageShell]); openStageWithTabRef.current = openStageWithTab; const openTaskInStage = useCallback((botId: string, taskOrId: BotTask | string, translateFn: (k: string, vars?: Record<string, string | number>) => string = t) => { if (!botId) return; const curTasks = tasksMapRef.current; const resolved = typeof taskOrId === 'string' ? (curTasks[botId] || []).find((item) => item.id === taskOrId) || Object.values(curTasks) .flat() .find((item) => item.id === taskOrId) || { id: taskOrId, botId } : taskOrId; openStageWithTab(botId, createTaskTab(resolved, translateFn), false); }, [openStageWithTab, t]);
  const openRippleInStage = useCallback((botId: string, rippleOrId: Ripple | string, translateFn: (k: string, vars?: Record<string, string | number>) => string = t) => { if (!botId) return; const curRipples = ripplesMapRef.current; const resolved = typeof rippleOrId === 'string' ? (curRipples[botId] || []).find((item) => item.id === rippleOrId) || Object.values(curRipples) .flat() .find((item) => item.id === rippleOrId) || { id: rippleOrId, botId } : rippleOrId; openStageWithTab(botId, createRippleTab(resolved, translateFn), false); }, [openStageWithTab, t]); const openStageByRef = useCallback((botId: string, ref: StageRef) => { if (!botId) return; const tab = stageTabFromRef(ref, t, botId); if (!canUseFiles && (tab.kind === 'files' || (tab.kind === 'file' && !isMediaFileTab(tab)))) { return; } const isXlsxTab = /\.xlsx$/i.test(tab.path || tab.title || '') || /\.xlsx$/i.test((tab.url || '').split('?')[0]); if (isMediaFileTab(tab) && !isXlsxTab && shouldOpenHtmlPreviewModal(window.innerWidth)) { setHtmlPreview({ title: tab.title, url: tab.url || '' }); return; } openStageWithTab(botId, tab, false); }, [canUseFiles, openStageWithTab, t]); const openLatestStageForBot = useCallback((botId: string, translateFn: (k: string, vars?: Record<string, string | number>) => string = t) => { const bot = botsRef.current.find((b) => b.id === botId); const cur = botStagesRef.current[botId]; if (bot?.latestStage) { const tab = stageTabFromRef(bot.latestStage, translateFn, botId); if (canUseFiles || (tab.kind !== 'files' && (tab.kind !== 'file' || isMediaFileTab(tab)))) { openStageWithTab(botId, tab, false); return; } } if (cur && cur.tabs.length > 0) { clearUnreadLatestStage(botId); openStageShell(); return; } openStageWithTab(botId, createNewTab(translateFn), false); }, [canUseFiles, clearUnreadLatestStage, openStageShell, openStageWithTab, t]);
  const handleStageOpenEvent = useCallback((targetBotId: string, payload: StageOpenEvent) => { const tab = stageTabFromRef(payload, t, targetBotId); const alreadyViewingThisBot = deskOpenRef.current && activeBotIdRef.current === targetBotId; const shouldAutoActivate = alreadyViewingThisBot || Boolean(payload.autoOpen); setBotStages((prev) => { const cur = prev[targetBotId]; const next = upsertTab(cur, tab, shouldAutoActivate || !cur?.activeTabId); return { ...prev, [targetBotId]: { ...next, unreadLatestStageId: shouldAutoActivate ? undefined : payload.id || tab.id || payload.createdAt || payload.kind } }; }); if (alreadyViewingThisBot) { if (tab.kind === 'desktop' && tab.target) { setDeskTarget(tab.target); } } else if (payload.autoOpen) { if (targetBotId !== activeBotIdRef.current) { void selectBot(targetBotId); } if (tab.kind === 'desktop' && tab.target) { setDeskTarget(tab.target); } openStageShell(); } }, [openStageShell, selectBot, t]);
  const handleComposerPredictionHydrated = useCallback((botId: string, prediction: import('./types').ComposerPrediction) => {
    setBots((prev) => applyComposerPredictionEvent(prev, prediction, botId));
  }, []);
  const composerPredTrigger = useComposerPredictionTriggerController({
    scopeKey: serverInfo?.hostId || '',
    onPrediction: handleComposerPredictionHydrated,
  });
  const handleComposerPredictionServerCleared = useCallback((botId: string, payload?: import('./types').ComposerPrediction) => {
    const bid = botId.trim();
    if (!bid) return;
    const bot = botsRef.current.find((b) => b.id === bid);
    const curEpoch = bot?.composerPrediction?.epoch ?? 0;
    const nextEpoch = typeof payload?.epoch === 'number' && Number.isFinite(payload.epoch) ? payload.epoch : 0;
    if (nextEpoch > 0 && curEpoch > 0 && nextEpoch < curEpoch) return;
    const detached = Boolean(paginationMapRef.current[bid]?.hasMoreAfter);
    const latestMsg = resolveLatestVisibleMessageForTrigger(
      msgsMapRef.current[bid],
      lastMapRef.current[bid] ?? bot?.lastMessage,
      { detached },
    );
    const payloadMid = (payload?.messageId || '').trim();
    if (payloadMid) {
      const sid = (payload?.sessionId || bot?.composerPrediction?.sessionId || bot?.session?.id || bot?.session?.sessionId || latestMsg?.sessionId || '').trim();
      composerPredTrigger.markServerCleared(bid, sid, payloadMid);
      return;
    }
    if (bot?.composerPrediction && (bot.composerPrediction.text || '').trim()) {
      for (const target of collectComposerPredictionDismissTargets(bot, latestMsg)) {
        composerPredTrigger.markServerCleared(target.botId, target.sessionId, target.messageId);
      }
    }
  }, [composerPredTrigger, paginationMapRef]);
  const { connectEvents, maybeAutoOpenUnbox, retryBoot } = useHubEvents({
    clientId: presenceClientId, esRef, lastEventIdRef, sseOnlineRef, sseGenRef, activeBotIdRef, seenIdsRef, liveMessageIdsRef, msgsMapRef, lastMapRef, deskOpenRef, deskTargetRef, panelOpenRef, panelDetailRef, unboxAutoPromptedRef, loginOpenRef, serverSupportsClientMsgIDEchoRef, serverSupportsReadSyncRef, paginationMapRef, loadBots, loadMessages, markMessageUpdated, onBotMessagesMutated, onDetachedNewMessage: (botId) => { setDetachedNewCountMap((prev) => ({ ...prev, [botId]: (prev[botId] || 0) + 1 })); }, onBotReadEvent: (payload) => { if (payload.lastReadMsgId) { lastReportedReadRef.current[payload.botId] = { lastReadMsgId: payload.lastReadMsgId, lastReadAt: payload.lastReadAt }; } }, onActiveBotNewMessage: (botId, msg) => { if (!pageVisibleRef.current || viewRef.current !== 'chat' || botInfoOpenRef.current || (deskOpenRef.current && !deskChatOpen)) { setReadStateMap((prev) => { const existing = prev[botId]; const next = applyIncomingMessageToReadState(existing, msg); if (next === (existing ?? EMPTY_BOT_READ_STATE)) return prev; return { ...prev, [botId]: next }; }); } }, onComposerPredictionCleared: handleComposerPredictionServerCleared, invalidateSyncedBots, loadSettings, refreshNodes, refreshTakeovers, refreshActiveDesktopTarget, refreshApprovals, refreshQuestions, refreshSecrets, refreshUpdateStatus, removeBotLocally, applyActiveDesktopTarget, onStageOpenEvent: handleStageOpenEvent, onRoutineRunError: (run) => { const botName = botsRef.current.find((b) => b.id === run.botId)?.name || run.botId || 'Bot'; const rtName = (run.routineName || run.routineId || '').trim(); const title = rtName ? `${botName} · ${t('rtRunErrorTitle', { name: rtName })}` : `${botName} · ${t('rtStatusError')}`; showToast(title); }, setMsgsMap, setLastMap, setUnreadMap, setReadStateMap, setToolMap, setBots, setPanelDetail, setTasksMap, setPinnedArtifactsMap, setRipplesMap, setRippleEventSeqMap, setWakeupsMap, setNodesFromEvents, setLiveScreen, setScreenSeq,
    setTakeovers, setQuestions, setApprovals, setSecrets, setRoutineRefreshSeq, setClusterRefreshSeq, setOfflinePrimaryHosts, setSystemAlerts, setLanJoinRequests, setProjectRefreshSeq, setVaultRefreshSeq, setUpdateStatus, setCacheProbeEvent, setLocalEmbedEvent, setUnboxStep, setUnboxOpen, setBootReady, setBootError,
    onTerminalUpdated: (term) => {
      setTerminalsMap((prev) => ({ ...prev, [term.id]: term }));
    },
    onSseConnectionChange: handleSseConnectionChange,
    onTerminalClosed: (term) => {
      setTerminalsMap((prev) => {
        if (!(term.id in prev)) return prev;
        const copy = { ...prev };
        delete copy[term.id];
        return copy;
      });
      const zombieTabId = `terminal:${term.id}`;
      setBotStages((prev) => {
        let changed = false;
        const next: Record<string, BotStageState> = {};
        for (const [bid, st] of Object.entries(prev)) {
          const hasZombie = st.tabs.some((tb) => tb.kind === 'terminal' && (tb.terminalId === term.id || tb.id === zombieTabId));
          if (hasZombie) {
            changed = true;
            let cur = st;
            for (const tb of st.tabs) {
              if (tb.kind === 'terminal' && (tb.terminalId === term.id || tb.id === zombieTabId)) {
                cur = closeTab(cur, tb.id, (k, vars) => translate(langRef.current, k, vars));
              }
            }
            next[bid] = cur;
          } else {
            next[bid] = st;
          }
        }
        return changed ? next : prev;
      });
    },
  });
  const handlePinnedArtifactsLoaded = useCallback((botId: string, items: PinnedArtifact[]) => {
    setPinnedArtifactsMap((prev) => ({ ...prev, [botId]: items }));
  }, []);
  useEffect(() => {
    if (!bootReady || loginOpen || !activeBotId) return;
    let alive = true;
    fetchPinnedArtifacts(activeBotId)
      .then((list) => {
        if (alive) setPinnedArtifactsMap((prev) => ({ ...prev, [activeBotId]: list }));
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [bootReady, loginOpen, activeBotId]);
  const activePinnedArtifacts = useMemo(() => (activeBotId ? pinnedArtifactsMap[activeBotId] || [] : []), [activeBotId, pinnedArtifactsMap]);
  const activePinnedPathSet = useMemo(() => new Set(activePinnedArtifacts.map((a) => a.path)), [activePinnedArtifacts]);
  const handleUnpinArtifact = useCallback(async (botId: string, relPath: string) => {
    try {
      await unpinWorkspaceArtifact(botId, relPath);
      setPinnedArtifactsMap((prev) => ({
        ...prev,
        [botId]: (prev[botId] || []).filter((a) => a.path !== relPath),
      }));
      showToast(t('artifactUnpinned'));
    } catch (e) {
      showToast(e instanceof Error ? e.message : t('failed'));
    }
  }, [showToast, t]);
  const handleTogglePinWorkspaceFile = useCallback((relPath: string, title?: string, currentlyPinned?: boolean) => {
    const bid = activeBotIdRef.current;
    if (!bid || !relPath) return;
    if (currentlyPinned) {
      void handleUnpinArtifact(bid, relPath);
      return;
    }
    void pinWorkspaceArtifact(bid, { path: relPath, title })
      .then((saved) => {
        setPinnedArtifactsMap((prev) => {
          const cur = (prev[bid] || []).filter((a) => a.path !== saved.path);
          return { ...prev, [bid]: [saved, ...cur] };
        });
        showToast(t('artifactPinned'));
      })
      .catch((e) => {
        showToast(e instanceof Error ? e.message : t('failed'));
      });
  }, [handleUnpinArtifact, showToast, t]);
  const handleTogglePinAttachment = useCallback((file: MessageMedia, isPinned: boolean) => {
    const bid = activeBotIdRef.current;
    if (!bid) return;
    const wsPath = (file.workspacePath || '').trim();
    const fallbackPath = file.name ? `artifacts/${file.name}` : '';
    if (isPinned) {
      const targetPath = wsPath || fallbackPath;
      if (targetPath) void handleUnpinArtifact(bid, targetPath);
      return;
    }
    const req = wsPath
      ? { path: wsPath, title: file.name }
      : { mediaId: file.id, filename: file.name, title: file.name };
    void pinWorkspaceArtifact(bid, req)
      .then((saved) => {
        setPinnedArtifactsMap((prev) => {
          const cur = (prev[bid] || []).filter((a) => a.path !== saved.path);
          return { ...prev, [bid]: [saved, ...cur] };
        });
        showToast(t('artifactPinned'));
      })
      .catch((e) => {
        showToast(e instanceof Error ? e.message : t('failed'));
      });
  }, [handleUnpinArtifact, showToast, t]);
  const handleOpenPinnedArtifact = useCallback((botId: string, relPath: string, title?: string) => {
    if (!botId || !relPath) return;
    if (botId !== activeBotIdRef.current) void selectBot(botId);
    setDeskChatOpen(window.innerWidth > 820);
    openStageWithTab(botId, createFileTab(relPath, title), false);
  }, [openStageWithTab, selectBot]);
  const handleOpenPinnedArtifactFromBotInfo = useCallback((botId: string, relPath: string, title?: string) => {
    confirmLeaveBotInfoThen(() => {
      setBotInfoReturn({ kind: 'chat' });
      setBotInfoOpen(false);
      handleOpenPinnedArtifact(botId, relPath, title);
    });
  }, [confirmLeaveBotInfoThen, handleOpenPinnedArtifact]);
  const handleWakeupsChange = useCallback((targetKind: 'bot' | 'task', targetId: string, list: DeferredWakeup[]) => {
    setWakeupsMap((prev) => ({ ...prev, [`${targetKind}:${targetId}`]: list }));
    if (targetKind === 'bot') {
      setBots((prev) => {
        const idx = prev.findIndex((b) => b.id === targetId);
        if (idx < 0) return prev;
        const copy = [...prev];
        copy[idx] = { ...prev[idx], pendingWakeups: list };
        return copy;
      });
    } else if (targetKind === 'task') {
      setTasksMap((prev) => {
        let changed = false;
        const next: Record<string, BotTask[]> = {};
        for (const [bid, tasks] of Object.entries(prev)) {
          if (tasks.some((tk) => tk.id === targetId)) {
            changed = true;
            next[bid] = tasks.map((tk) => (tk.id === targetId ? { ...tk, pendingWakeups: list } : tk));
          } else {
            next[bid] = tasks;
          }
        }
        return changed ? next : prev;
      });
    }
  }, []);
  const botsSnapshotSig = useMemo(() => { if (bots.length === 0) return ''; return bots.map((b) => `${b.id}\u0001${b.name}\u0001${b.tag || ''}\u0001${b.description || ''}\u0001${b.avatar || ''}\u0001${b.color || ''}\u0001${b.harness || ''}\u0001${b.harnessInherited ? 1 : 0}\u0001${b.model || ''}\u0001${b.modelInherited ? 1 : 0}\u0001${b.permissionMode || ''}\u0001${b.permissionModeInherited ? 1 : 0}\u0001${b.effectiveCoordinatorCanApprove ? 1 : 0}\u0001${b.workspace || ''}\u0001${b.desktopTarget || ''}\u0001${b.isPrimary ? 1 : 0}\u0001${b.routineErrorCount || 0}`).join('\u0002'); }, [bots]);
  const lastSnapshotSig = useMemo(() => { const lastKeys = Object.keys(lastMap).sort(); return lastKeys.map((k) => { const m = lastMap[k]; if (!m) return k; const text = m.text || ''; const len = text.length; let h = 2166136261; if (len <= 512) { for (let i = 0; i < len; i += 1) h = Math.imul(h ^ text.charCodeAt(i), 16777619); } else { const mid = (len >> 1) - 64; for (let i = 0; i < 128; i += 1) h = Math.imul(h ^ text.charCodeAt(i), 16777619); for (let i = mid; i < mid + 128; i += 1) h = Math.imul(h ^ text.charCodeAt(i), 16777619); for (let i = len - 128; i < len; i += 1) h = Math.imul(h ^ text.charCodeAt(i), 16777619); } return `${k}\u0001${m.id}\u0001${m.createdAt}\u0001${len}:${(h >>> 0).toString(36)}`; }).join('\u0002'); }, [lastMap]);
  useEffect(() => { syncSharedBotLastTimestamps(lastMap); }, [lastMap]);
  const durableSnapshotSig = botsSnapshotSig ? `${botsSnapshotSig}\u0003${lastSnapshotSig}` : ''; const lastWrittenSnapshotSigRef = useRef('');
  useEffect(() => { if (!bootReady || loginOpen || bots.length === 0) return; if (durableSnapshotSig === lastWrittenSnapshotSigRef.current) return; const timer = window.setTimeout(() => { lastWrittenSnapshotSigRef.current = durableSnapshotSig; writeCachedBotsSnapshot(botsRef.current, lastMapRef.current); }, SNAPSHOT_WRITE_DEBOUNCE_MS); return () => window.clearTimeout(timer); }, [bootReady, loginOpen, bots.length, durableSnapshotSig]); const openStandaloneDesktopView = useCallback((next: NonNullable<StandaloneDesktopState>) => { if (!bootReadyRef.current || loginOpenRef.current) return; const launch = () => { setConfirmOpts(null); setUnboxOpen(false); closeAllOverlays(); setDeskOpen(false); setStandaloneDesktop(next); }; if (viewRef.current === 'settings') { confirmLeaveSettingsThen(() => { setView('chat'); launch(); }, false); } else { launch(); } }, [closeAllOverlays, confirmLeaveSettingsThen]);
  const openQuickDesktop = useCallback(() => { const firstTakeover = takeovers[0]; if (firstTakeover) { const toTask = firstTakeover.taskId ? (tasksMapRef.current[firstTakeover.botId] || []).find((tk) => tk.id === firstTakeover.taskId) : undefined; openStandaloneDesktopView({ mode: 'single', target: resolveTakeoverTarget(firstTakeover, toTask) }); return; } if (desktopTargets.length > 1) { const remoteTargets = desktopTargets.filter((tr) => !isSelfControlDesktopTarget(tr.id, { selfHostId: serverInfo?.hostId, clientSameHost: serverInfo?.clientSameHost, targets: desktopTargets })); if (remoteTargets.length === 1) { openStandaloneDesktopView({ mode: 'single', target: remoteTargets[0].id }); } else { openStandaloneDesktopView({ mode: 'grid' }); } return; } const fallback = desktopTargets[0]?.id || activeDeskTargetRef.current.target || 'local'; openStandaloneDesktopView({ mode: 'single', target: fallback }); }, [desktopTargets, openStandaloneDesktopView, serverInfo?.clientSameHost, serverInfo?.hostId, takeovers]); const { toggleDesktopSidebar, handleSideResizeStart, handleSideResizeReset } = useAppLayout({ sideWidth, loginOpen, confirmOpts, htmlPreviewOpen: Boolean(htmlPreview), unboxOpen, createOpen, panelOpen, botInfoOpen, collabPeerId, mobileSideOpen, deskOpen, standaloneDeskOpen: Boolean(standaloneDesktop), viewRef, filterInputRef, closeAllOverlays, onCloseHtmlPreview: useCallback(() => setHtmlPreview(null), []), leaveSettings, leaveBotInfo, loadSettings, onOpenDesktop: openQuickDesktop, setSideCollapsed, setMobileSideOpen, setConfirmOpts, setUnboxOpen, setDeskOpen, onCloseStandaloneDesktop: useCallback(() => setStandaloneDesktop(null), []), setSettingsTab, setView, setSideWidth, setSideResizing }); const handleThemeChange = useCallback((pref: ThemePref) => { setThemePrefState(pref); applyThemePref(pref); }, []); const handleLangChange = useCallback((pref: LangPref): ResolvedLang => { setLangPrefState(pref); const resolved = setLangPref(pref); void ensureLocaleLoaded(resolved).then(() => { if (langRef.current !== resolved) setLang(resolved); }, () => { setLang(resolved); }); return resolved; }, []);
  const applyHashAppearance = useCallback((route: HashRoute | null): ResolvedLang => { if (!route) return langRef.current; if (route.theme) { handleThemeChange(route.theme); } if (route.lang) { return handleLangChange(route.lang); } return langRef.current; }, [handleLangChange, handleThemeChange]);
  const applyHashNavigation = useCallback(
    (route: HashRoute, resolvedLang: ResolvedLang) => {
      if (route.kind === 'appearance') return; const navSeq = ++hashNavSeqRef.current; const routeT = (k: string, vars?: Record<string, string | number>) => translate(resolvedLang, k, vars); const clearSettingsDirtyForNav = () => { if (settingsDirtyRef.current) { settingsResetRef.current?.(); settingsDirtyRef.current = false; } if (botInfoDirtyRef.current) { botInfoResetRef.current?.(); botInfoDirtyRef.current = false; } };
      switch (route.kind) {
        case 'chat': clearSettingsDirtyForNav(); setConfirmOpts(null); setUnboxOpen(false); closeAllOverlays(); setBotInfoOpen(false); setRouteScrollReq(null); setDeskOpen(false); setView('chat'); return;
        case 'bot': {
          clearSettingsDirtyForNav(); setConfirmOpts(null); setUnboxOpen(false); closeAllOverlays(); setBotInfoOpen(false); setView('chat'); const bot = botsRef.current.find((b) => b.id === route.botId); if (!bot) { setRouteScrollReq(null); setDeskOpen(false); return; } const selectPromise = selectBot(route.botId); if (route.scroll) { const position = route.scroll; const botId = route.botId; const dispatchScroll = () => { routeScrollSeqRef.current += 1; setRouteScrollReq({ seq: routeScrollSeqRef.current, botId, position }); }; dispatchScroll(); void selectPromise.then(() => { if (hashNavSeqRef.current === navSeq) { dispatchScroll(); } }); } else { setRouteScrollReq(null); } if (route.panel === 'chat') { setDeskOpen(false); return; } if (route.panel === 'info') { setDeskOpen(false); void openBotInfo(route.botId); return; } if (route.panel === 'detail') { setDeskOpen(false); void openPanel(route.botId); return; }
          if (route.panel === 'files') { if (canUseFiles) { setDeskChatOpen(window.innerWidth > 820); if (route.path) { openStageWithTab(route.botId, createFileTab(route.path), false); } else { openStageWithTab(route.botId, createFilesTab(routeT), false); } } else { setDeskOpen(false); } return; }
          if (route.panel === 'stage') {
            switch (route.stageKind) {
              case 'task': { setDeskChatOpen(window.innerWidth > 820); const targetTask = route.taskId || (tasksMap[route.botId] || [])[0]; if (targetTask) { openTaskInStage(route.botId, targetTask, routeT); } else { openLatestStageForBot(route.botId, routeT); } return; }
              case 'ripple': { setDeskChatOpen(window.innerWidth > 820); const targetRipple = route.rippleId || (ripplesMap[route.botId] || [])[0]; if (targetRipple) { openRippleInStage(route.botId, targetRipple, routeT); } else { openLatestStageForBot(route.botId, routeT); } return; }
              case 'file': { if (!canUseFiles) { setDeskOpen(false); return; } setDeskChatOpen(window.innerWidth > 820); if (route.path) { openStageWithTab(route.botId, createFileTab(route.path), false); } else { openStageWithTab(route.botId, createFilesTab(routeT), false); } return; }
              case 'files': { if (!canUseFiles) { setDeskOpen(false); return; } setDeskChatOpen(window.innerWidth > 820); const filesTab = createFilesTab(routeT); openStageWithTab(route.botId, route.path ? { ...filesTab, path: route.path } : filesTab, false); return; }
              case 'desktop': { setDeskChatOpen(window.innerWidth > 820); const resolvedTarget = bot.desktopTarget || activeDeskTargetRef.current.target || 'local'; openStageWithTab(route.botId, createDesktopTab(routeT, resolvedTarget), false); return; }
              case 'terminal': { if (!canUseTerminal) { setDeskOpen(false); return; } setDeskChatOpen(window.innerWidth > 820); void listBotTerminals(route.botId) .then((list) => { const running = list.find((item) => item.status === 'running') || list[0]; if (running) return running; return createBotTerminal(route.botId); }) .then((term) => { setTerminalsMap((prev) => ({ ...prev, [term.id]: term })); openStageWithTab(route.botId, createTerminalTab(term, routeT), false); }) .catch(() => {}); return; }
              case 'new': { setDeskChatOpen(window.innerWidth > 820); const existingNew = botStages[route.botId]?.tabs.find((tab) => tab.kind === 'new'); if (existingNew) { openStageWithTab(route.botId, { ...existingNew, title: routeT('stageNewTab') }, false); } else { openStageWithTab(route.botId, createNewTab(routeT), false); } return; }
              default: setDeskChatOpen(window.innerWidth > 820); openLatestStageForBot(route.botId, routeT); return;
            }
          }
          return;
        }
        case 'settings': clearSettingsDirtyForNav(); setConfirmOpts(null); setUnboxOpen(false); closeAllOverlays(); setRouteScrollReq(null); setDeskOpen(false); setSettingsTab(route.tab); if (route.sub) { settingsSubSeqRef.current += 1; setRequestedSettingsSubTab({ seq: settingsSubSeqRef.current, tab: route.tab, sub: route.sub }); } setView('settings'); void loadSettings().catch(() => {}); return;
        case 'close-settings': clearSettingsDirtyForNav(); setConfirmOpts(null); setUnboxOpen(false); setRouteScrollReq(null); setView('chat'); return;
        case 'create-bot': clearSettingsDirtyForNav(); setConfirmOpts(null); setUnboxOpen(false); closeAllOverlays(); setRouteScrollReq(null); setDeskOpen(false); setView('chat'); setCreateOpen(true); void loadSettings().catch(() => {}); return;
        case 'desktop': { clearSettingsDirtyForNav(); setConfirmOpts(null); setUnboxOpen(false); closeAllOverlays(); setRouteScrollReq(null); setView('chat'); setDeskChatOpen(window.innerWidth > 820); const targetBot = (route.botId && botsRef.current.find((b) => b.id === route.botId)) || (activeBotIdRef.current && botsRef.current.find((b) => b.id === activeBotIdRef.current)) || botsRef.current[0]; if (targetBot && targetBot.id !== activeBotIdRef.current) { void selectBot(targetBot.id); } const resolvedTarget = route.target || targetBot?.desktopTarget || activeDeskTargetRef.current.target || 'local'; openStageWithTab(targetBot?.id || '__global__', createDesktopTab(routeT, resolvedTarget), false); return; }
      }
    },
    [botStages, canUseFiles, closeAllOverlays, loadSettings, openBotInfo, openLatestStageForBot, openPanel, openRippleInStage, openStageShell, openStageWithTab, openTaskInStage, ripplesMap, selectBot, tasksMap]
  );
  const hashHandlersRef = useRef({ applyHashAppearance, applyHashNavigation }); hashHandlersRef.current = { applyHashAppearance, applyHashNavigation }; useEffect(() => { const initial = parseHashRoute(window.location.hash); if (initial) { hashHandlersRef.current.applyHashAppearance(initial); if (initial.kind !== 'appearance') { pendingHashRouteRef.current = initial; } } const onHashChange = () => { const next = parseHashRoute(window.location.hash); if (!next) return; const resolvedLang = hashHandlersRef.current.applyHashAppearance(next); if (next.kind === 'appearance') return; if (bootReadyRef.current && !loginOpenRef.current && !loginPendingBotsRef.current) { pendingHashRouteRef.current = null; hashHandlersRef.current.applyHashNavigation(next, resolvedLang); } else { pendingHashRouteRef.current = next; } }; window.addEventListener('hashchange', onHashChange); return () => { window.removeEventListener('hashchange', onHashChange); }; }, []); useEffect(() => { if (!bootReady || loginOpen || loginPendingBots) return; const pending = pendingHashRouteRef.current; if (!pending) return; pendingHashRouteRef.current = null; hashHandlersRef.current.applyHashNavigation(pending, langRef.current); }, [bootReady, loginOpen, loginPendingBots]); const handleCloseRipple = useCallback(async (botId: string, rippleId: string) => { try { const updated = await updateRipple(rippleId, { status: 'completed', cleanupWorktrees: true }); const targetBotId = updated.botId || botId; if (targetBotId) { setRipplesMap((prev) => ({ ...prev, [targetBotId]: upsertRippleList(prev[targetBotId] || [], updated) })); } } catch (err) { showToast(err instanceof Error ? err.message : t('opFailed')); } }, [setRipplesMap, showToast, t]);
  const compatNotice = useMemo(() => { if (!serverInfo || !serverInfo.protocolVersion) return null; if (serverInfo.protocolVersion > CLIENT_PROTOCOL) { const required = (serverInfo.minClientProtocol ?? 1) > CLIENT_PROTOCOL; if (!required && compatDismissedProto === serverInfo.protocolVersion) return null; return { required, text: t(required ? 'clientUpgradeRequired' : 'clientUpdateHint') }; } if (serverInfo.protocolVersion < CLIENT_PROTOCOL) { if (compatDismissedProto === serverInfo.protocolVersion) return null; return { required: false, text: t('serverVersionMismatchHint', { client: `proto v${CLIENT_PROTOCOL}`, server: serverInfo.version || `proto v${serverInfo.protocolVersion}` }) }; } return null; }, [compatDismissedProto, serverInfo, t]); const safeUpdateUrl = safeHttpsUrl(updateStatus?.latest?.url); const updateNotice = useMemo(() => !compatNotice?.required && updateStatus?.hasUpdate && updateStatus.latest?.version && safeUpdateUrl && dismissedUpdateVer !== updateStatus.latest.version ? { version: updateStatus.latest.version, url: safeUpdateUrl, text: t('updateBannerText', { version: updateStatus.latest.tag || `v${updateStatus.latest.version}` }) } : null, [compatNotice?.required, dismissedUpdateVer, safeUpdateUrl, t, updateStatus]); const activeMessages = activeBotId ? msgsMap[activeBotId] || EMPTY_MESSAGES : EMPTY_MESSAGES; const activeTasks = activeBotId ? tasksMap[activeBotId] || EMPTY_TASKS : EMPTY_TASKS;
  const activeRipples = activeBotId ? ripplesMap[activeBotId] || EMPTY_RIPPLES : EMPTY_RIPPLES; const activeApprovals = useMemo(() => { if (!activeBotId || approvals.length === 0) return EMPTY_APPROVALS; const filtered = approvals.filter((a) => a.botId === activeBotId); return filtered.length > 0 ? filtered : EMPTY_APPROVALS; }, [activeBotId, approvals]); const activeQuestions = useMemo(() => { if (!activeBotId || questions.length === 0) return EMPTY_QUESTIONS; const filtered = questions.filter((q) => q.botId === activeBotId); return filtered.length > 0 ? filtered : EMPTY_QUESTIONS; }, [activeBotId, questions]); const activeSecrets = useMemo(() => { if (!activeBotId || secrets.length === 0) return EMPTY_SECRETS; const filtered = secrets.filter((s) => s.botId === activeBotId); return filtered.length > 0 ? filtered : EMPTY_SECRETS; }, [activeBotId, secrets]); const handleDismissCompatNotice = useCallback(() => { setCompatDismissedProto(serverInfo?.protocolVersion ?? 0); }, [serverInfo?.protocolVersion]);
  const handleDismissUpdateNotice = useCallback(() => { const ver = updateNotice?.version; if (!ver) return; setDismissedUpdateVer(ver); try { localStorage.setItem('pebble.dismissedUpdate', ver); } catch {} }, [updateNotice?.version]);
  const handleDismissTravelTz = useCallback((from: string, to: string) => { setDismissedTzPairs((prev) => dismissTimezonePair(prev, from, to)); }, []);
  const handleSwitchDefaultTimezone = useCallback(async (nextTimezone: string, opts?: TravelTimezoneConfirmOptions) => {
    setTzSwitching(true);
    try {
      const body: Record<string, unknown> = { defaultTimezone: nextTimezone.trim() };
      if (opts && opts.syncPinnedRoutines !== 'none') {
        body.migrateFromTimezone = opts.migrateFromTimezone;
        body.syncPinnedRoutines = opts.syncPinnedRoutines;
      }
      const updated = await api<SettingsData>('/api/settings', { method: 'PUT', body });
      setSettings(updated);
      if (opts && opts.syncPinnedRoutines !== 'none') {
        setRoutineRefreshSeq((n) => n + 1);
        showToast(t('tzTravelSwitchedWithSync', { to: nextTimezone.trim(), n: opts.pinnedCount }));
      } else if (opts) {
        showToast(t('tzTravelSwitched', { to: nextTimezone.trim() }));
      } else {
        showToast(t('defaultTimezoneSaved'));
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        showToast(e.message || t('defaultTimezoneSaveFailed'));
      }
    } finally {
      setTzSwitching(false);
    }
  }, [showToast, t]); const handleSidebarSelectBot = useCallback((id: string) => void selectBot(id), [selectBot]);
  const handleSidebarSelectSearchHit = useCallback((botId: string, messageId: string) => {
    if (!botId || !messageId) return;
    setUnreadDividerSnapshot((prev) => (prev && prev.botId === botId ? null : prev));
    const seq = ++externalJumpSeqRef.current;
    if (botId === activeBotIdRef.current) {
      closeAllOverlays();
      setBotInfoOpen(false);
      if (viewRef.current === 'settings') setView('chat');
      setExternalJumpReq({ seq, botId, messageId });
      return;
    }
    const alreadyLoaded = isMessageLoaded(msgsMapRef.current[botId], messageId);
    void selectBot(botId, { skipLoadMessages: !alreadyLoaded && serverSupportsPaginationRef.current }).then(() => {
      setExternalJumpReq({ seq, botId, messageId });
    });
  }, [closeAllOverlays, selectBot]);
  const handleSidebarToggleUnread = useCallback((id: string) => {
    if (serverSupportsReadSyncRef.current) {
      const existingTimer = readReportTimersRef.current.get(id);
      if (existingTimer !== undefined) {
        window.clearTimeout(existingTimer);
        readReportTimersRef.current.delete(id);
      }
      const cur = readStateMapRef.current[id] || EMPTY_BOT_READ_STATE;
      const markAsUnread = !hasUnreadIndicator(cur);
      setReadStateMap((prev) => ({
        ...prev,
        [id]: markAsUnread
          ? { ...(prev[id] || EMPTY_BOT_READ_STATE), manualUnread: true }
          : { ...(prev[id] || EMPTY_BOT_READ_STATE), unreadCount: 0, manualUnread: false, firstUnreadMsgId: '' },
      }));
      void markBotRead(id, markAsUnread ? { unread: true } : {})
        .then((payload) => {
          if (payload.lastReadMsgId) {
            lastReportedReadRef.current[id] = { lastReadMsgId: payload.lastReadMsgId, lastReadAt: payload.lastReadAt };
          }
          applyReadPayloadLocally(payload);
        })
        .catch((err) => {
          if (isUnsupportedCapabilityError(err)) {
            markCapUnsupported('chat.read_sync');
          }
        });
      return;
    }
    setUnreadMap((prev) => { const next = { ...prev }; if ((next[id] || 0) > 0) delete next[id]; else next[id] = 1; return next; });
  }, [applyReadPayloadLocally, markCapUnsupported]);
  const effectiveUnreadMap = useMemo(() => {
    if (!serverSupportsReadSync) return unreadMap;
    const out: Record<string, number> = {};
    for (const [bid, st] of Object.entries(readStateMap)) {
      if (st.unreadCount > 0) out[bid] = st.unreadCount;
    }
    return out;
  }, [serverSupportsReadSync, readStateMap, unreadMap]);
  const manualUnreadMap = useMemo(() => {
    if (!serverSupportsReadSync) return undefined;
    const out: Record<string, boolean> = {};
    for (const [bid, st] of Object.entries(readStateMap)) {
      if (st.manualUnread) out[bid] = true;
    }
    return out;
  }, [serverSupportsReadSync, readStateMap]);
  const handleGlobalSearchUnsupported = useCallback(() => markCapUnsupported('chat.global_search'), [markCapUnsupported]);
  const handleDropComposerAttachment = useCallback((targetBotId: string, payload: ComposerAttachmentDragPayload, mode: 'move' | 'copy') => {
    const tNow = (k: string, vars?: Record<string, string | number>) => translate(langRef.current, k, vars);
    const result = transferComposerImageToBotDraft({
      payload,
      targetBotId,
      mode,
      uploadForTarget: (bid, file, onProgress) => uploadBotAttachment(bid, file, { onProgress }),
      formatError: (err) => formatUploadError(err, tNow),
      deleteSourceStaged: (bid, mediaId) => {
        void deleteStagedAttachment(bid, mediaId);
      },
      fetchFallbackFile: async (att) => {
        try {
          const { blob, mimeType } = await resolveAttachmentImageBlob(att);
          return new File([blob], att.name || 'image.png', { type: mimeType });
        } catch {
          return null;
        }
      },
    });
    if (!result.transferred) return;
    const targetName = botsRef.current.find((b) => b.id === targetBotId)?.name || targetBotId;
    showToast(tNow(mode === 'copy' ? 'composerImageCopiedToBot' : 'composerImageMovedToBot', { name: targetName }));
  }, [showToast]); const handleSidebarOpenCreate = useCallback(() => { closeAllOverlays(); setCreateOpen(true); void loadSettings().catch(() => {}); }, [closeAllOverlays, loadSettings]); const handleSidebarCollapse = useCallback(() => { if (matchMedia('(max-width: 820px)').matches) closeAllOverlays(); else toggleDesktopSidebar(true); }, [closeAllOverlays, toggleDesktopSidebar]); const handleSidebarOpenStandaloneDesktop = useCallback((target: string) => openStandaloneDesktopView({ mode: 'single', target }), [openStandaloneDesktopView]); const handleSidebarOpenStandaloneDesktopGrid = useCallback(() => openStandaloneDesktopView({ mode: 'grid' }), [openStandaloneDesktopView]);
  const handleSidebarToggleSettings = useCallback(() => { if (viewRef.current === 'settings') { leaveSettings(); } else { confirmLeaveBotInfoThen(() => { closeAllOverlays(); setBotInfoOpen(false); setBotInfoReturn({ kind: 'chat' }); setSettingsReturnBot(null); setStandaloneDesktop(null); setDeskOpen(false); setSettingsTab('local'); setView('settings'); void loadSettings(); }); } }, [closeAllOverlays, confirmLeaveBotInfoThen, leaveSettings, loadSettings]); const handleSidebarOpenRoutines = useCallback(() => { confirmLeaveBotInfoThen(() => { closeAllOverlays(); setBotInfoOpen(false); setBotInfoReturn({ kind: 'chat' }); setSettingsReturnBot(null); setDeskOpen(false); setSettingsTab('routines'); setView('settings'); void loadSettings(); }); }, [closeAllOverlays, confirmLeaveBotInfoThen, loadSettings]); const handleSidebarSwitchSettingsTab = useCallback((nextTab: SettingsTab) => { if (nextTab === settingsTab) { if (matchMedia('(max-width: 820px)').matches) closeAllOverlays(); return; } confirmLeaveSettingsThen(() => { setSettingsTab(nextTab); if (matchMedia('(max-width: 820px)').matches) closeAllOverlays(); }, true); }, [closeAllOverlays, confirmLeaveSettingsThen, settingsTab]); const handleChatOpenMenu = useCallback(() => { if (matchMedia('(min-width: 821px)').matches) { toggleDesktopSidebar(false); } else { setMobileSideOpen(true); } }, [toggleDesktopSidebar]);
  const handleChatToggleDesktop = useCallback(() => { const bid = activeBotIdRef.current; if (!bid) return; const curBot = botsRef.current.find((b) => b.id === bid); const activeTo = takeovers.find((to) => to.botId === bid) || takeovers[0] || null; const activeToTask = activeTo?.taskId ? (tasksMapRef.current[activeTo.botId] || tasksMapRef.current[bid] || []).find((tk) => tk.id === activeTo.taskId) : undefined; const target = activeTo ? resolveTakeoverTarget(activeTo, activeToTask) : curBot?.desktopTarget || activeDeskTargetRef.current.target || 'local'; const tab = createDesktopTab(t, target); if (deskOpenRef.current && botStagesRef.current[bid]?.activeTabId === tab.id) { setDeskOpen(false); } else { openStageWithTab(bid, tab, false); } }, [openStageWithTab, t, takeovers]); const handleChatOpenStage = useCallback(() => { const bid = activeBotIdRef.current; if (!bid) return; openLatestStageForBot(bid); }, [openLatestStageForBot]); const handleChatOpenStageRef = useCallback((ref: StageRef) => { const bid = activeBotIdRef.current; if (!bid) return; openStageByRef(bid, ref); }, [openStageByRef]);
  const handleChatOpenDesktopTarget = useCallback((target: string, targetBotId?: string) => { const resolved = target || 'local'; const cleanBot = (targetBotId || '').trim(); const curId = activeBotIdRef.current || ''; const resolvedBot = cleanBot && botsRef.current.some((b) => b.id === cleanBot) ? cleanBot : curId; void selectDesktopTarget(resolved); if (resolvedBot && resolvedBot !== curId) { void selectBot(resolvedBot); } openStageWithTab(resolvedBot || '__global__', createDesktopTab(t, resolved), false); }, [openStageWithTab, selectBot, selectDesktopTarget, t]); const handleChatSwitchBackLocal = useCallback(() => void selectDesktopTarget('local'), [selectDesktopTarget]); const handleChatResolveTakeover = useCallback((to: TakeoverRequest, opts?: { cancelled?: boolean }) => void handleResolveTakeover(to, opts), [handleResolveTakeover]); const handleChatOpenDetail = useCallback(() => void openPanel(), [openPanel]); const handleChatOpenBotInfo = useCallback(() => handleOpenBotInfoFresh(), [handleOpenBotInfoFresh]); const handleChatInspectTask = useCallback((taskId: string) => { const bid = activeBotIdRef.current; if (bid) openTaskInStage(bid, taskId); }, [openTaskInStage]); const handleChatInspectRipple = useCallback((rippleId: string) => { const bid = activeBotIdRef.current; if (bid) openRippleInStage(bid, rippleId); }, [openRippleInStage]); const handleChatCloseRipple = useCallback((rippleId: string) => { const bid = activeBotIdRef.current; if (bid) return handleCloseRipple(bid, rippleId); }, [handleCloseRipple]); const handleChatOpenCollab = useCallback((peerId: string) => { setPanelOpen(false); setCollabPeerId(peerId); }, []); const handleChatOpenCreate = useCallback(() => { closeAllOverlays(); setCreateOpen(true); }, [closeAllOverlays]);
  const handleSelectStageTab = useCallback((tabId: string) => { const stageKey = activeBotIdRef.current || '__global__'; setBotStages((prev) => { const cur = ensureNonEmptyStageState(prev[stageKey], t); return { ...prev, [stageKey]: { ...cur, activeTabId: tabId, unreadLatestStageId: undefined } }; }); }, [t]);
  const handleCloseStageTab = useCallback((tabId: string) => { const stageKey = activeBotIdRef.current || '__global__'; const closing = botStagesRef.current[stageKey]?.tabs.find((x) => x.id === tabId); if (closing?.kind === 'terminal' && closing.terminalId) { const tid = closing.terminalId; void deleteTerminal(tid).catch(() => {}); setTerminalsMap((prev) => { if (!prev[tid]) return prev; const next = { ...prev }; delete next[tid]; return next; }); } setBotStages((prev) => ({ ...prev, [stageKey]: closeTab(prev[stageKey], tabId, t) })); }, [t]);
  const handleOpenStageTab = useCallback((tab: StageTab, replaceNew?: boolean, targetBotId?: string) => { const bid = (targetBotId || activeBotIdRef.current || '__global__').trim(); if (!bid) return; if (isMediaFileTab(tab) && shouldOpenHtmlPreviewModal(window.innerWidth)) { setHtmlPreview({ title: tab.title, url: tab.url || '' }); return; } openStageWithTab(bid, tab, Boolean(replaceNew)); }, [openStageWithTab]);
  const handleOpenTerminal = useCallback((replaceNew?: boolean, target?: string) => { const bid = activeBotIdRef.current; if (!bid) return; void createBotTerminal(bid, target ? { target } : {}).then((term) => { setTerminalsMap((prev) => ({ ...prev, [term.id]: term })); openStageWithTab(bid, createTerminalTab(term, t), Boolean(replaceNew)); }).catch((err) => { showToast(err instanceof Error ? err.message : t('terminalCreateFailed')); }); }, [openStageWithTab, showToast, t]);
  const handleSwitchTerminalTarget = useCallback(async (tabId: string, oldTermId: string, nextTarget: string) => { const bid = (activeBotIdRef.current || '').trim(); if (!bid) return; const prevSession = terminalsMapRef.current[oldTermId]; try { const term = await createBotTerminal(bid, { target: nextTarget, taskId: prevSession?.taskId || undefined }); setTerminalsMap((prev) => { const next = { ...prev, [term.id]: term }; delete next[oldTermId]; return next; }); setBotStages((prev) => ({ ...prev, [bid]: replaceStageTab(prev[bid], tabId, createTerminalTab(term, t)) })); void deleteTerminal(oldTermId).catch(() => {}); } catch (err) { showToast(err instanceof Error ? err.message : t('terminalCreateFailed')); } }, [showToast, t]);
  const handleStageTaskUpdated = useCallback((task: BotTask) => { setTasksMap((prev) => ({ ...prev, [task.botId]: upsertTaskList(prev[task.botId] || [], task) })); }, [setTasksMap]);
  const handleStageRippleUpdated = useCallback((ripple: Ripple) => { setRipplesMap((prev) => ({ ...prev, [ripple.botId]: upsertRippleList(prev[ripple.botId] || [], ripple) })); }, [setRipplesMap]);
  const handleOpenStagePermissions = useCallback(() => { setDeskOpen(false); setSettingsTab('devices'); settingsSubSeqRef.current += 1; setRequestedSettingsSubTab({ seq: settingsSubSeqRef.current, tab: 'devices', sub: 'desktop' }); setView('settings'); void loadSettings(); }, [loadSettings]);
  const handleOpenStageDeviceSettings = useCallback((deviceId?: string) => { setDeskOpen(false); setSettingsTab('devices'); settingsSubSeqRef.current += 1; setRequestedSettingsSubTab({ seq: settingsSubSeqRef.current, tab: 'devices', sub: 'overview' }); if (deviceId && deviceId.trim()) { focusPeerSeqRef.current += 1; setFocusPeerRequest({ seq: focusPeerSeqRef.current, peerId: deviceId.trim() }); } setView('settings'); void loadSettings(); }, [loadSettings]);
  const handleOpenLocalDesktopPrefs = useCallback(() => { setStandaloneDesktop(null); setDeskOpen(false); setSettingsTab('local'); setView('settings'); void loadSettings(); }, [loadSettings]);
  const handleOpenModelsRoutingSettings = useCallback(() => { closeAllOverlays(); setBotInfoOpen(false); setBotInfoReturn({ kind: 'chat' }); setSettingsReturnBot(null); setStandaloneDesktop(null); setDeskOpen(false); setSettingsTab('models'); settingsSubSeqRef.current += 1; setRequestedSettingsSubTab({ seq: settingsSubSeqRef.current, tab: 'models', sub: 'routing' }); setView('settings'); void loadSettings(); }, [closeAllOverlays, loadSettings]);
  const handleOpenDevicesSettingsFromBanner = useCallback(() => { closeAllOverlays(); setBotInfoOpen(false); setBotInfoReturn({ kind: 'chat' }); setSettingsReturnBot(null); setStandaloneDesktop(null); setDeskOpen(false); setSettingsTab('devices'); setView('settings'); void loadSettings(); }, [closeAllOverlays, loadSettings]);
  const handleOpenSystemAlert = useCallback((alert: import('./types').SystemAlert) => {
    closeAllOverlays();
    setBotInfoOpen(false);
    setBotInfoReturn({ kind: 'chat' });
    setSettingsReturnBot(null);
    setStandaloneDesktop(null);
    setDeskOpen(false);
    const rawTab = (alert.actionTarget?.tab || '').trim().toLowerCase();
    const rawSub = (alert.actionTarget?.subTab || '').trim().toLowerCase();
    let targetTab: SettingsTab = 'devices';
    let targetSub = rawSub;
    if (rawTab === 'projects') {
      targetTab = 'projects';
    } else if (rawTab === 'models' || rawTab === 'quota') {
      targetTab = 'models';
      targetSub = targetSub || 'usage';
    } else if (rawTab === 'vault') {
      targetTab = 'vault';
    } else if (rawTab === 'devices' || rawTab === 'remote' || rawTab === 'system') {
      targetTab = 'devices';
      if (targetSub === 'conflicts') targetSub = 'overview';
    }
    setSettingsTab(targetTab);
    if (targetSub && (targetTab === 'models' || targetTab === 'devices')) {
      settingsSubSeqRef.current += 1;
      setRequestedSettingsSubTab({ seq: settingsSubSeqRef.current, tab: targetTab, sub: targetSub });
    }
    setView('settings');
    void loadSettings();
  }, [closeAllOverlays, loadSettings]);
  const handleDismissSystemAlert = useCallback((alert: import('./types').SystemAlert) => {
    setSystemAlerts((prev) => prev.filter((item) => item.id !== alert.id));
    void api<{ alerts?: import('./types').SystemAlert[] }>(`/api/system/alerts/${encodeURIComponent(alert.id)}/dismiss`, {
      method: 'POST',
      body: {},
    })
      .then((res) => {
        if (Array.isArray(res?.alerts)) setSystemAlerts(res.alerts);
      })
      .catch(() => {});
  }, []);
  useEffect(() => {
    if (!bootReady || loginOpen) return;
    let cancelled = false;
    void api<{ offlinePrimaryHosts?: import('./types').PrimaryHostOfflineAlert[] }>('/api/cluster/status')
      .then((data) => {
        if (cancelled || !data) return;
        setOfflinePrimaryHosts(Array.isArray(data.offlinePrimaryHosts) ? data.offlinePrimaryHosts : []);
      })
      .catch(() => {});
    void api<{ alerts?: import('./types').SystemAlert[] }>('/api/system/alerts')
      .then((data) => {
        if (cancelled || !data) return;
        setSystemAlerts(Array.isArray(data.alerts) ? data.alerts : []);
      })
      .catch(() => {});
    return () => { cancelled = true; };
  }, [bootReady, loginOpen, clusterRefreshSeq]);
  const handleDismissComposerPrediction = useCallback((botId: string) => {
    const bid = botId.trim();
    if (!bid) return;
    const bot = botsRef.current.find((b) => b.id === bid);
    const detached = Boolean(paginationMapRef.current[bid]?.hasMoreAfter);
    const latestMsg = resolveLatestVisibleMessageForTrigger(
      msgsMapRef.current[bid],
      lastMapRef.current[bid] ?? bot?.lastMessage,
      { detached },
    );
    for (const target of collectComposerPredictionDismissTargets(bot, latestMsg)) {
      composerPredTrigger.markDismissed(target.botId, target.sessionId, target.messageId);
    }
    setBots((prev) => optimisticClearComposerPrediction(prev, bid));
    void clearBotComposerPrediction(bid)
      .then((res) => {
        if (res?.epoch) recordComposerPredictionEpoch(bid, res.epoch);
      })
      .catch(() => {});
  }, [composerPredTrigger, paginationMapRef]);
  const [localChatDetailRev, setLocalChatDetailRev] = useState(0);
  useEffect(() => {
    const onLocalChatDetail = () => setLocalChatDetailRev((v) => v + 1);
    window.addEventListener(LOCAL_CHAT_DETAIL_EVENT, onLocalChatDetail);
    return () => window.removeEventListener(LOCAL_CHAT_DETAIL_EVENT, onLocalChatDetail);
  }, []);
  const resolvedUiMode = useMemo(() => { void localChatDetailRev; return resolveClientUIMode(settings, serverInfo?.hostId); }, [settings, serverInfo?.hostId, localChatDetailRev]);
  const hasActiveRoutines = useMemo(() => bots.some((b) => (b.routineErrorCount || 0) > 0), [bots]);
  const visibleSettingsTabs = useMemo(() => getVisibleSettingsTabs({ uiMode: resolvedUiMode, hasActiveRoutines, desktopSharingActive: deskOpen }), [resolvedUiMode, hasActiveRoutines, deskOpen]);
  useEffect(() => { if (!visibleSettingsTabs.has(settingsTab)) setSettingsTab('local'); }, [visibleSettingsTabs, settingsTab]);
  if (unboxOpen) { return (<><Suspense fallback={null}><UnboxPage open initialStep={unboxStep} bots={bots} settings={settings} models={modelsMap} modelNames={modelNamesMap} lang={lang} onClose={() => setUnboxOpen(false)} onToast={showToast} onSettingsUpdated={setSettings} onLoadSettings={loadSettings} onLoadModels={loadModels} onReloadBots={reloadBots} onBotUpdated={(st) => { setBots((prev) => prev.map((b) => (b.id === st.id ? { ...b, ...st } : b))); }} onResetModels={resetModels} /></Suspense>{toastMsg && <div className="toast">{toastMsg}</div>}</>); }
  const activeBotHasPendingInteraction = useMemo(
    () =>
      hasPendingInteractionForBot({
        botId: activeBotId,
        sessionId: activeBot?.session?.id || activeBot?.session?.sessionId,
        messages: activeMessages,
        latestVisibleMessage: activeBotId ? (lastMap[activeBotId] ?? activeBot?.lastMessage) : undefined,
        approvals,
        questions,
        secrets,
        takeovers,
      }),
    [activeBotId, activeBot?.session?.id, activeBot?.session?.sessionId, activeBot?.lastMessage, activeMessages, lastMap, approvals, questions, secrets, takeovers],
  );
  const handleLoginSuccess = useCallback(async () => {
    loginOpenRef.current = false;
    setLoginPendingBots(true);
    setLoginOpen(false);
    setUnsupportedCaps(new Set());
    setCompatDismissedProto(0);
    connectEvents();
    const boot = await loadBots().catch(() => null).finally(() => setLoginPendingBots(false));
    if (!boot?.nodes) void refreshNodes();
    if (!boot?.takeovers) void refreshTakeovers();
    if (!boot?.desktopTargets) void refreshActiveDesktopTarget();
    if (!boot?.approvals) void refreshApprovals();
    if (!boot?.questions) void refreshQuestions();
    if (!boot?.secrets) void refreshSecrets();
    void refreshUpdateStatus();
    if (boot?.settings) {
      maybeAutoOpenUnbox(boot.settings);
    } else {
      loadSettings()
        .then((s) => maybeAutoOpenUnbox(s))
        .catch(() => {});
    }
  }, [connectEvents, loadBots, loadSettings, maybeAutoOpenUnbox, refreshActiveDesktopTarget, refreshApprovals, refreshNodes, refreshQuestions, refreshSecrets, refreshTakeovers, refreshUpdateStatus]);
  useEffect(() => {
    const onDesktopAuthSynced = () => {
      if (loginOpenRef.current) {
        void handleLoginSuccess();
      }
    };
    window.addEventListener('pebble:desktop-auth-synced', onDesktopAuthSynced);
    return () => {
      window.removeEventListener('pebble:desktop-auth-synced', onDesktopAuthSynced);
    };
  }, [handleLoginSuccess]);
  return (
    <>
      <ComposerPredictionTriggerBridge
        controller={composerPredTrigger}
        enabled={Boolean(settings && settings.composerPredictionsEnabled !== false)}
        backgroundModelConfigured={settings?.backgroundModel !== undefined ? isBackgroundModelConfigured(settings.backgroundModel) : undefined}
        viewingChat={Boolean(bootReady && !loginOpen && !unboxOpen && !standaloneDesktop && !mobileSideOpen && (deskOpen ? deskChatOpen : view === 'chat' && !botInfoOpen))}
        activeBot={activeBot}
        messages={activeMessages}
        fallbackLastMessage={activeBotId ? (lastMap[activeBotId] ?? activeBot?.lastMessage) : undefined}
        detached={Boolean(activeBotId && paginationMap[activeBotId]?.hasMoreAfter)}
        messagesLoading={Boolean(activeBotId && loadingMessagesMap[activeBotId])}
        hasPendingInteraction={activeBotHasPendingInteraction}
      />
      <div id="app" className={`app${sideCollapsed ? ' side-collapsed' : ''}${view === 'settings' || viewTx.leaving === 'settings' ? ' in-settings' : ''}${deskOpen ? ' desk-open' : ''}`} style={sideWidth != null ? ({ '--side-w': `${sideWidth}px` } as React.CSSProperties) : undefined}>
        <Sidebar
          open={mobileSideOpen} view={view} chatViewState={viewTx.stateOf('chat')} settingsViewState={viewTx.stateOf('settings')} viewDir={viewTx.dir} viewAnim={viewTx.animating} settingsTab={settingsTab} visibleSettingsTabs={visibleSettingsTabs} bots={bots} activeBotId={activeBotId} lastMessages={lastMap} unread={effectiveUnreadMap} manualUnread={manualUnreadMap} toolUse={toolMap} tasksMap={tasksMap} takeovers={takeovers} approvals={approvals} questions={questions} secrets={secrets} filter={filter} lang={lang} deskOpen={deskOpen || Boolean(standaloneDesktop)} desktopTargets={desktopTargets} selfHostId={serverInfo?.hostId} clientSameHost={serverInfo?.clientSameHost} connecting={!bootReady && !loginOpen} connError={loginOpen ? '' : bootError} canGlobalSearch={serverSupportsGlobalSearch} onRetryConnect={retryBoot} compatNotice={compatNotice} updateNotice={updateNotice} filterInputRef={filterInputRef} onFilterChange={setFilter} onDismissCompatNotice={ compatNotice && !compatNotice.required ? handleDismissCompatNotice : undefined } onDismissUpdateNotice={updateNotice ? handleDismissUpdateNotice : undefined} onSelectBot={handleSidebarSelectBot} onSelectSearchHit={handleSidebarSelectSearchHit} onGlobalSearchUnsupported={handleGlobalSearchUnsupported} onOpenCreate={handleSidebarOpenCreate} onCollapse={handleSidebarCollapse}
          onOpenDesktop={openQuickDesktop} onOpenStandaloneDesktop={handleSidebarOpenStandaloneDesktop} onOpenStandaloneDesktopGrid={handleSidebarOpenStandaloneDesktopGrid} onToggleSettings={handleSidebarToggleSettings} onOpenRoutines={handleSidebarOpenRoutines} onBackToChat={leaveSettings} settingsBackLabel={settingsReturnBot ? bots.find((b) => b.id === settingsReturnBot.botId)?.name : undefined} onSwitchSettingsTab={handleSidebarSwitchSettingsTab} onToggleUnread={handleSidebarToggleUnread} onDropComposerAttachment={handleDropComposerAttachment} serverPinnedBots={settings?.pinnedBots} serverPinnedBotsUpdatedAt={settings?.pinnedBotsUpdatedAt} settingsLoaded={settings !== null} pinnedSyncInFlight={pinnedSyncInFlight} onSyncPinnedBots={syncPinnedBots}
        />

        <div className={`side-resizer${sideResizing ? ' active' : ''}`} role="separator" tabIndex={0} aria-orientation="vertical" aria-valuemin={SIDEBAR_MIN_WIDTH} aria-valuemax={SIDEBAR_MAX_WIDTH} aria-valuenow={sideWidth ?? SIDEBAR_DEFAULT_WIDTH} aria-label={t('resizeSidebarAria')} title={t('resizeSidebarTitle')} onMouseDown={handleSideResizeStart} onDoubleClick={handleSideResizeReset} onKeyDown={(e) => { if (e.key === 'Enter' || e.key === '0') { e.preventDefault(); handleSideResizeReset(); return; } const next = stepSidebarWidth(sideWidth, e.key, window.innerWidth); if (next !== null) { e.preventDefault(); setSideWidth(next); try { localStorage.setItem('bothub.sideWidth', String(next)); } catch {} } }} />

        <main className="main">
          <HostDisconnectBanner visible={hostDisconnected} lang={lang} onRetry={retryBoot} />
          <GlobalUpgradeBanner status={updateStatus} lang={lang} onRestartNow={handleRestartUpdateNow} onCancel={handleCancelUpdate} />
          <div className="view-deck">
            <ChatView
              hidden={viewTx.stateOf('chat') === 'hidden' || botInfoOpen} resolvedUiMode={resolvedUiMode} viewState={viewTx.stateOf('chat')} viewDir={viewTx.dir} viewAnim={viewTx.animating} bots={bots} activeBot={activeBot} messages={activeMessages} messageSyncSeq={activeBotId ? messageSyncSeqMap[activeBotId] || 0 : 0} messagesLoading={Boolean(activeBotId && loadingMessagesMap[activeBotId])} serverSupportsClientMsgIDEcho={serverSupportsClientMsgIDEcho} serverSupportsLiveTurnAnchor={serverSupportsLiveTurnAnchor} serverSupportsPagination={serverSupportsPagination} pagination={activeBotId ? paginationMap[activeBotId] : undefined} detachedNewCount={activeBotId ? detachedNewCountMap[activeBotId] || 0 : 0} unreadDividerSnapshot={unreadDividerSnapshot} externalJumpRequest={externalJumpReq} pageVisible={pageVisible} onLoadOlderMessages={loadOlderMessages} onLoadNewerMessages={handleLoadNewerMessages} onLoadMessagesAround={loadMessagesAround} onJumpToLatestMessages={handleJumpToLatestMessages} onClearUnreadDivider={handleClearUnreadDivider} onReportBotRead={handleReportBotRead} tasks={activeTasks} tasksMap={tasksMap} wakeups={activeBotId ? (wakeupsMap[`bot:${activeBotId}`] ?? activeBot?.pendingWakeups) : undefined} onWakeupsChange={handleWakeupsChange} ripples={activeRipples} nodes={effectiveNodes} seenIds={seenIdsRef.current} liveMessageIds={liveMessageIdsRef.current} toolName={activeBotId ? toolMap[activeBotId] : undefined} takeovers={takeovers} desktopTargets={desktopTargets} selfDeviceName={selfDeviceName} activeDeskTarget={activeDeskTarget} approvals={activeApprovals} questions={activeQuestions} secrets={activeSecrets} updateStatus={updateStatus} onRestartUpdateNow={handleRestartUpdateNow} onCancelUpdate={handleCancelUpdate} settings={settings} harnesses={settings?.harnesses} models={modelsMap} modelNames={modelNamesMap} fallbackCacheTtlSec={settings?.sessionContext?.fallbackTtlSec || 300} contextWindowTokens={ settings?.sessionContext?.contextWindowTokens || DEFAULT_CONTEXT_WINDOW_TOKENS } deskOpen={deskOpen} canUseTerminal={canUseTerminal}
              hasUnreadLatestStage={Boolean(activeBotId && botStages[activeBotId]?.unreadLatestStageId)} lang={lang} inputRef={inputRef} scrollRequest={routeScrollReq} detectedTimezone={detectedTimezone} deviceUtcOffsetSec={deviceUtcOffsetSec} dismissedTzPairs={dismissedTzPairs} tzSwitching={tzSwitching} onConfirmTravelTz={handleSwitchDefaultTimezone} onDismissTravelTz={handleDismissTravelTz} offlinePrimaryHosts={offlinePrimaryHosts} onOpenDevicesSettings={handleOpenDevicesSettingsFromBanner} systemAlerts={systemAlerts} onOpenSystemAlert={handleOpenSystemAlert} onDismissSystemAlert={handleDismissSystemAlert} onReplyApproval={handleReplyApproval} onRespondCard={handleRespondCard} onSelectNextStep={handleSelectNextStep} onReplyQuestion={handleReplyQuestion} onRespondSecret={handleRespondSecret} onChangePermissionMode={handleChangePermissionMode} onLoadModels={loadModels} onUpdateBotRuntime={handleUpdateBotRuntime} onOpenMenu={handleChatOpenMenu} onToggleDesktop={handleChatToggleDesktop} onOpenStage={handleChatOpenStage} onOpenStageRef={handleChatOpenStageRef} pinnedPaths={activePinnedPathSet} onTogglePinAttachment={handleTogglePinAttachment} onOpenDesktopTarget={handleChatOpenDesktopTarget} onSwitchBackLocal={handleChatSwitchBackLocal} onResolveTakeover={handleChatResolveTakeover} detailOpen={panelOpen} onOpenDetail={handleChatOpenDetail} onOpenBotInfo={handleChatOpenBotInfo} onInspectTask={handleChatInspectTask} onInspectRipple={handleChatInspectRipple} onCloseRipple={handleChatCloseRipple} onOpenCollab={handleChatOpenCollab} onOpenCreate={handleChatOpenCreate} onSelectBot={selectBot} onSendMessage={handleSendMessage} onRetryFailedMessage={handleRetryFailedMessage} onDeleteFailedMessage={handleDeleteFailedMessage} onToast={showToast} onInterrupt={handleInterrupt} onDismissComposerPrediction={handleDismissComposerPrediction} onOpenModelsSettings={handleOpenModelsRoutingSettings}
          />

          {botInfoMounted && (<Suspense fallback={null}><BotInfoView
            open={view === 'chat' && botInfoOpen}
            detail={panelDetail}
            bots={bots}
            tasks={panelDetail ? tasksMap[panelDetail.id] || EMPTY_TASKS : EMPTY_TASKS}
            pinnedArtifacts={panelDetail ? pinnedArtifactsMap[panelDetail.id] || EMPTY_ARTIFACTS : EMPTY_ARTIFACTS}
            nodes={effectiveNodes}
            settings={settings}
            resolvedUiMode={resolvedUiMode}
            models={modelsMap}
            modelNames={modelNamesMap}
            routineRefreshSeq={routineRefreshSeq}
            lang={lang}
            activeSection={botInfoSection}
            onSelectSection={setBotInfoSection}
            backLabel={botInfoReturn.kind === 'settings' ? t('settings') : t('backToChat')}
            canBindDesktop={hasServerCap('bot.desktop_binding')}
            canIsolateBrowser={hasServerCap('bot.browser_isolation')}
            onBack={leaveBotInfo}
            onOpenGlobalSettings={handleOpenGlobalSettingsFromBot}
            onDirtyChange={(dirty) => { botInfoDirtyRef.current = dirty; }}
            saveRef={botInfoSaveRef}
            resetRef={botInfoResetRef}
            onToast={showToast}
            onConfirm={setConfirmOpts}
            onBotUpdated={(st) => { setBots((prev) => prev.map((b) => (b.id === st.id ? { ...b, ...st } : b))); }}
            onBotDeleted={(id) => { setBotInfoOpen(false); removeBotLocally(id); }}
            onReloadBots={reloadBots}
            onLoadModels={loadModels}
            onRefreshDetail={fetchBotDetail}
            onTasksLoaded={(botId, list) => { setTasksMap((prev) => ({ ...prev, [botId]: list })); }}
            onArtifactsLoaded={handlePinnedArtifactsLoaded}
            onOpenArtifact={handleOpenPinnedArtifactFromBotInfo}
            onUnpinArtifact={handleUnpinArtifact}
            onInspectTask={(taskId) => { if (panelDetail?.id) { setBotInfoOpen(false); openTaskInStage(panelDetail.id, taskId); } }}
            onOpenFiles={canUseFiles ? (botId) => { setBotInfoOpen(false); if (botId !== activeBotId) void selectBot(botId); openStageWithTab(botId, createFilesTab(t), false); } : undefined}
          /></Suspense>)}

          {settingsMounted && (<Suspense fallback={null}><SettingsView
            hidden={viewTx.stateOf('settings') === 'hidden'} viewState={viewTx.stateOf('settings')} viewDir={viewTx.dir} viewAnim={viewTx.animating} tab={settingsTab} requestedSubTab={requestedSettingsSubTab} onSelectTab={setSettingsTab} onOpenBotSettings={handleSidebarOpenBotSettings} onOpenCreateBot={handleSidebarOpenCreate} bots={bots} settings={settings} serverInfo={serverInfo} updateStatus={updateStatus} canCheckUpdate={canCheckUpdate} canApplyUpdate={canApplyUpdate} models={modelsMap} modelNames={modelNamesMap} nodes={effectiveNodes} nodesFromEvents={nodesFromEvents} clusterRefreshSeq={clusterRefreshSeq} focusPeerRequest={focusPeerRequest} projectRefreshSeq={projectRefreshSeq} routineRefreshSeq={routineRefreshSeq} vaultRefreshSeq={vaultRefreshSeq} cacheProbeEvent={cacheProbeEvent} localEmbedEvent={localEmbedEvent} lang={lang} langPref={langPref} themePref={themePref} onOpenMenu={() => setMobileSideOpen(true)} onThemeChange={handleThemeChange} onLangChange={(pref) => { handleLangChange(pref); }} onToast={showToast} onConfirm={setConfirmOpts}
            onSettingsUpdated={setSettings} detectedTimezone={detectedTimezone} deviceUtcOffsetSec={deviceUtcOffsetSec} dismissedTzPairs={dismissedTzPairs} tzSwitching={tzSwitching} onSwitchDefaultTimezone={handleSwitchDefaultTimezone} onDismissTravelTz={handleDismissTravelTz} onReloadSettings={loadSettings} onReloadBots={reloadBots} onLoadModels={loadModels} onResetModels={resetModels} onOpenDesktopTarget={(target) => { const resolved = target || 'local'; setView('chat'); if (activeBotId) { openStageWithTab(activeBotId, createDesktopTab(t, resolved), false); } else { setDeskTarget(resolved); openStageShell(); } }} onInspectTask={(botId, taskId) => { setView('chat'); if (botId && botId !== activeBotId) void selectBot(botId); openTaskInStage(botId, taskId); }} onClusterJoined={async () => { setClusterRefreshSeq((n) => n + 1); setProjectRefreshSeq((n) => n + 1); setVaultRefreshSeq((n) => n + 1); await Promise.allSettled([loadBots(), loadSettings(), refreshNodes()]); }} onReopenUnbox={() => { closeAllOverlays(); setView('chat'); setUnboxStep(1); setUnboxOpen(true); }} onDirtyChange={(dirty) => { settingsDirtyRef.current = dirty; }} saveRef={settingsSaveRef} resetRef={settingsResetRef}
          /></Suspense>)}
          </div>
        </main>
      </div>


      {stageMounted && (<Suspense fallback={null}><StageShell
        authenticated={bootReady && !loginOpen} resolvedUiMode={resolvedUiMode} deskOpen={deskOpen} deskChatOpen={deskChatOpen} botStageState={botStages[activeBotId || '__global__']} canUseFiles={canUseFiles} canUseTerminal={canUseTerminal} serverSupportsClientMsgIDEcho={serverSupportsClientMsgIDEcho} serverSupportsLiveTurnAnchor={serverSupportsLiveTurnAnchor} serverSupportsPagination={serverSupportsPagination} paginationMap={paginationMap} detachedNewCountMap={detachedNewCountMap} unreadDividerSnapshot={unreadDividerSnapshot} externalJumpRequest={externalJumpReq} pageVisible={pageVisible} onLoadOlderMessages={loadOlderMessages} onLoadNewerMessages={handleLoadNewerMessages} onLoadMessagesAround={loadMessagesAround} onJumpToLatestMessages={handleJumpToLatestMessages} onClearUnreadDivider={handleClearUnreadDivider} onReportBotRead={handleReportBotRead} terminalsMap={terminalsMap} bots={bots} activeBot={activeBot} activeBotId={activeBotId} msgsMap={msgsMap} messageSyncSeqMap={messageSyncSeqMap} loadingMessagesMap={loadingMessagesMap} tasksMap={tasksMap} wakeupsMap={wakeupsMap} onWakeupsChange={handleWakeupsChange} ripplesMap={ripplesMap} rippleEventSeqMap={rippleEventSeqMap} nodes={effectiveNodes} seenIds={seenIdsRef.current} liveMessageIds={liveMessageIdsRef.current} toolMap={toolMap} takeovers={takeovers} desktopTargets={desktopTargets} selfDeviceName={selfDeviceName} approvals={approvals} questions={questions} secrets={secrets} updateStatus={updateStatus} onRestartUpdateNow={handleRestartUpdateNow} onCancelUpdate={handleCancelUpdate} settings={settings} harnesses={settings?.harnesses} models={modelsMap} modelNames={modelNamesMap} fallbackCacheTtlSec={settings?.sessionContext?.fallbackTtlSec || 300}
        contextWindowTokens={ settings?.sessionContext?.contextWindowTokens || DEFAULT_CONTEXT_WINDOW_TOKENS } lang={lang} deskInputRef={deskInputRef} scrollRequest={routeScrollReq} stageInsert={stageInsert} deskTarget={deskTarget} activeDeskTarget={activeDeskTarget} screenSeq={screenSeq} liveScreen={liveScreen} supportsV2={hasServerCap('desktop.v2')} supportsV2HEVC={hasServerCap('desktop.v2_hevc')} supportsV2RemoteVideo={hasServerCap('desktop.v2_remote_video')} supportsWS={hasServerCap('desktop.ws_h264')} supportsHEVC={hasServerCap('desktop.ws_hevc')} selfHostId={serverInfo?.hostId || ''} clientSameHost={serverInfo?.clientSameHost} onUnsupportedCap={markCapUnsupported} setDeskOpen={setDeskOpen} setDeskChatOpen={setDeskChatOpen} setDeskTarget={setDeskTarget} onSelectStageTab={handleSelectStageTab}
        onCloseStageTab={handleCloseStageTab} onOpenStageTab={handleOpenStageTab} onOpenStageRef={handleChatOpenStageRef} pinnedArtifacts={activePinnedArtifacts} onTogglePinFile={handleTogglePinWorkspaceFile} onTogglePinAttachment={handleTogglePinAttachment}
        onOpenTerminal={handleOpenTerminal} onSwitchTerminalTarget={handleSwitchTerminalTarget} setCollabPeerId={setCollabPeerId}
        setCreateOpen={setCreateOpen} setStageInsert={setStageInsert} setTakeovers={setTakeovers} onConfirm={setConfirmOpts} onTaskUpdated={handleStageTaskUpdated} onRippleUpdated={handleStageRippleUpdated} closeAllOverlays={closeAllOverlays} selectBot={selectBot} selectDesktopTarget={selectDesktopTarget} applyActiveDesktopTarget={applyActiveDesktopTarget} handleReplyApproval={handleReplyApproval} handleRespondCard={handleRespondCard} handleSelectNextStep={handleSelectNextStep} handleReplyQuestion={handleReplyQuestion} handleRespondSecret={handleRespondSecret} handleChangePermissionMode={handleChangePermissionMode} onLoadModels={loadModels} handleUpdateBotRuntime={handleUpdateBotRuntime} handleResolveTakeover={handleResolveTakeover} handleSendMessage={handleSendMessage} handleRetryFailedMessage={handleRetryFailedMessage} handleDeleteFailedMessage={handleDeleteFailedMessage} handleInterrupt={handleInterrupt} onInspectTask={handleChatInspectTask}
        onInspectRipple={handleChatInspectRipple} onCloseRipple={handleChatCloseRipple} onOpenPermissions={handleOpenStagePermissions} onOpenDeviceSettings={handleOpenStageDeviceSettings} onOpenLocalPrefs={handleOpenLocalDesktopPrefs} onDismissComposerPrediction={handleDismissComposerPrediction} onOpenModelsSettings={handleOpenModelsRoutingSettings} showToast={showToast}
      /></Suspense>)}

      {standaloneDesktop && (<Suspense fallback={null}><StandaloneDesktopShell state={standaloneDesktop} activeDeskTarget={activeDeskTarget} screenSeq={screenSeq} liveScreen={liveScreen} takeovers={takeovers} lang={lang} supportsV2={hasServerCap('desktop.v2')} supportsV2HEVC={hasServerCap('desktop.v2_hevc')} supportsV2RemoteVideo={hasServerCap('desktop.v2_remote_video')} supportsWS={hasServerCap('desktop.ws_h264')} supportsHEVC={hasServerCap('desktop.ws_hevc')} selfHostId={serverInfo?.hostId} clientSameHost={serverInfo?.clientSameHost} onUnsupportedCap={markCapUnsupported} onActiveTargetSync={applyActiveDesktopTarget} onTakeoversChange={setTakeovers} onResolveTakeover={handleResolveTakeover} onOpenPermissions={() => { setStandaloneDesktop(null); setDeskOpen(false); setSettingsTab('devices'); settingsSubSeqRef.current += 1; setRequestedSettingsSubTab({ seq: settingsSubSeqRef.current, tab: 'devices', sub: 'desktop' }); setView('settings'); void loadSettings(); }} onOpenLocalPrefs={handleOpenLocalDesktopPrefs} onChangeState={setStandaloneDesktop} onToast={showToast} /></Suspense>)}


      <AppOverlays
        shadeOpen={shadeOpen} panelOpen={panelOpen} panelDetail={panelDetail} bots={bots} nodes={effectiveNodes} tasksMap={tasksMap} pinnedArtifactsMap={pinnedArtifactsMap} settings={settings} resolvedUiMode={resolvedUiMode} modelsMap={modelsMap} modelNames={modelNamesMap} routineRefreshSeq={routineRefreshSeq} lang={lang} activeBot={activeBot} activeBotId={activeBotId} msgsMap={msgsMap} collabPeerId={collabPeerId} createOpen={createOpen} confirmOpts={confirmOpts} loginOpen={loginOpen} toastMsg={toastMsg} toastAction={toastAction} onClearToast={clearToast} closeAllOverlays={closeAllOverlays} setPanelOpen={setPanelOpen} onOpenBotInfo={handleOpenBotInfoFresh} onOpenDesktopTarget={handleChatOpenDesktopTarget} setTasksMap={setTasksMap} onArtifactsLoaded={handlePinnedArtifactsLoaded} onOpenArtifact={handleOpenPinnedArtifact} onUnpinArtifact={handleUnpinArtifact} showToast={showToast} setConfirmOpts={setConfirmOpts} setBots={setBots} loadModels={loadModels} selectBot={selectBot} onInspectTask={(botId, taskId) => { if (botId !== activeBotId) void selectBot(botId); openTaskInStage(botId, taskId); }}
        setCollabPeerId={setCollabPeerId} onOpenCollabMedia={(media) => { const bid = activeBotIdRef.current; if (!bid) return; setCollabPeerId(null); const tab = createMediaFileTab(media, bid); if (shouldOpenHtmlPreviewModal(window.innerWidth)) { setHtmlPreview({ title: tab.title, url: tab.url || '' }); return; } openStageWithTab(bid, tab, false); }} setCreateOpen={setCreateOpen} onLoginSuccess={handleLoginSuccess}
      />
      {htmlPreview && (<Suspense fallback={null}><HtmlPreviewModal target={htmlPreview} lang={lang} onClose={() => setHtmlPreview(null)} onToast={showToast} /></Suspense>)}
      {lanJoinRequests.length > 0 && (<Suspense fallback={null}><LanJoinApprovalModal request={lanJoinRequests[0]} clientSameHost={serverInfo?.clientSameHost} lang={lang} onResolved={(id) => setLanJoinRequests((prev) => prev.filter((r) => r.id !== id))} onToast={showToast} /></Suspense>)}
      <OwnerAuthPinModal lang={lang} />
      {intranetPickReq && (<Suspense fallback={null}><IntranetDevicePickerModal request={intranetPickReq} lang={lang} onClose={() => setIntranetPickReq(null)} onSelect={(svc, req) => { setIntranetPickReq(null); setDeskChatOpen(window.innerWidth > 820); openStageWithTab(req.botId, createBrowserTab({ target: svc.target, port: req.port, deviceName: svc.deviceName, title: svc.title, path: req.path, botId: req.botId }, t), false); }} /></Suspense>)}
      {codeRunMenu && (
        <div className="code-run-menu" role="menu" aria-label={t('terminalTargetLabel')} style={{ left: codeRunMenu.x, top: codeRunMenu.y }}>
          <div className="code-run-menu-title">{t('terminalTargetLabel')}</div>
          {codeRunMenu.targets.map((item) => (
            <button
              key={item.id}
              type="button"
              role="menuitem"
              className="code-run-menu-item"
              onClick={() => {
                const req = codeRunMenu;
                setCodeRunMenu(null);
                execCodeInTerminal(req.botId, req.code, req.taskId, item.id);
              }}
            >
              <span>{item.name}</span>
              {item.local && <span className="code-run-menu-badge">{t('terminalTargetLocal')}</span>}
            </button>
          ))}
        </div>
      )}
    </>
  );
}
