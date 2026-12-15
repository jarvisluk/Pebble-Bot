import React, { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { diagLogger } from './lib/diagnosticsLogger';
import type {
  ActiveDesktopTarget,
  BotDetail,
  BotStatus,
  BotTask,
  BotTaskEvent,
  CacheProbeJob,
  ChatMessage,
  ConfirmOptions,
  DesktopTarget,
  LangPref,
  LocalEmbedStatusEvent,
  NodeInfo,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  ResolvedLang,
  Ripple,
  ScreenState,
  ServerInfo,
  SettingsData,
  SettingsTab,
  StageOpenEvent,
  StageRef,
  StageTab,
  TakeoverRequest,
  TerminalSession,
  ThemePref,
  UpdateStatus,
} from './types';
import {
  api,
  APIError,
  applyUpdate,
  cancelUpdate,
  checkForUpdates,
  CLIENT_PROTOCOL,
  createBotTerminal,
  deleteTerminal,
  fetchIntranetServices,
  fetchUpdateStatus,
  isUnsupportedCapabilityError,
  listBotTerminals,
  runBotTerminalCommand,
  safeHttpsUrl,
  saveUpdateConfig,
  setUnauthorizedHandler,
  updateRipple,
} from './lib/api';
import { readCachedBotsSnapshot, writeCachedBotsSnapshot } from './lib/chatCache';
import { DEFAULT_CONTEXT_WINDOW_TOKENS } from './lib/contextStats';
import type { LiveTurnState } from './lib/liveTurn';
import {
  type HashRoute,
  type HashRouteScrollRequest,
  parseHashRoute,
} from './lib/hashRoute';
import { getLangPref, resolveLang, setLangPref, translate } from './lib/i18n';
import { installMacWindowDragBridge } from './lib/macShell';
import { applyThemePref, getThemePref } from './lib/theme';
import { useViewTransition } from './lib/useViewTransition';
import { useAppLayout } from './hooks/useAppLayout';
import { useHubData } from './hooks/useHubData';
import { useHubActions } from './hooks/useHubActions';
import { useHubEvents } from './hooks/useHubEvents';
import {
  type BotStageState,
  closeTab,
  createBrowserTab,
  createDesktopTab,
  createFileTab,
  createFilesTab,
  createNewTab,
  createRippleTab,
  createTaskTab,
  createTerminalTab,
  ensureNonEmptyStageState,
  replaceNewTabOrOpen,
  replaceStageTab,
  stageTabFromRef,
  upsertTab,
} from './lib/stageTabs';
import { resolveTakeoverTarget, upsertRippleList, upsertTaskList } from './lib/tasks';
import { parseLoopbackHttpLink, resolveWorkspaceLink } from './lib/workspaceLinks';
import { Sidebar } from './components/Sidebar';
import { ChatView } from './components/ChatView';
import { AppOverlays } from './components/AppOverlays';
import { StageShell } from './components/StageShell';
import type { StandaloneDesktopState } from './components/StandaloneDesktopShell';
import { isSelfControlDesktopTarget } from './components/desktop/desktopV2Protocol';
import { SettingsView } from './components/settings/SettingsView';
import { LanJoinApprovalModal } from './components/LanJoinApprovalModal';
import {
  type IntranetDevicePickRequest,
  IntranetDevicePickerModal,
} from './components/IntranetDevicePickerModal';

const StandaloneDesktopShell = lazy(() =>
  import('./components/StandaloneDesktopShell').then((m) => ({ default: m.StandaloneDesktopShell })),
);
const UnboxPage = lazy(() =>
  import('./components/onboarding/UnboxPage').then((m) => ({ default: m.UnboxPage })),
);


const VIEW_ORDER = ['chat', 'settings'] as const;
const EMPTY_MESSAGES: ChatMessage[] = [];
const EMPTY_TASKS: BotTask[] = [];
const EMPTY_RIPPLES: Ripple[] = [];
const EMPTY_APPROVALS: PendingApproval[] = [];
const EMPTY_QUESTIONS: PendingQuestion[] = [];
const EMPTY_SECRETS: PendingSecretRequest[] = [];
const SNAPSHOT_WRITE_DEBOUNCE_MS = 2500;

export default function App() {
  const [themePref, setThemePrefState] = useState<ThemePref>(() => getThemePref());
  const [langPref, setLangPrefState] = useState<LangPref>(() => getLangPref());
  const [lang, setLang] = useState<ResolvedLang>(() => resolveLang());
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const [initialCache] = useState(() => readCachedBotsSnapshot());
  const [bots, setBots] = useState<BotStatus[]>(() => initialCache?.bots || []);
  const [activeBotId, setActiveBotId] = useState<string | null>(() => {
    const cached = initialCache?.bots || [];
    if (cached.length === 0) return null;
    try {
      const saved = localStorage.getItem('bothub.active');
      if (saved && cached.some((b) => b.id === saved)) return saved;
    } catch {}
    return typeof window !== 'undefined' && window.innerWidth > 820 ? cached[0].id : null;
  });
  const [msgsMap, setMsgsMap] = useState<Record<string, ChatMessage[]>>({});
  const [lastMap, setLastMap] = useState<Record<string, ChatMessage>>(() => initialCache?.last || {});
  const [unreadMap, setUnreadMap] = useState<Record<string, number>>({});
  const [toolMap, setToolMap] = useState<Record<string, string>>({});
  const [liveTurnMap, setLiveTurnMap] = useState<Record<string, LiveTurnState>>({});
  const [tasksMap, setTasksMap] = useState<Record<string, BotTask[]>>({});
  const [ripplesMap, setRipplesMap] = useState<Record<string, Ripple[]>>({});
  const [taskToolMap, setTaskToolMap] = useState<Record<string, string>>({});
  const [taskChunksMap, setTaskChunksMap] = useState<Record<string, string>>({});
  const [taskEventSeqMap, setTaskEventSeqMap] = useState<Record<string, number>>({});
  const [taskLiveEventsMap, setTaskLiveEventsMap] = useState<Record<string, BotTaskEvent[]>>({});
  const [rippleEventSeqMap, setRippleEventSeqMap] = useState<Record<string, number>>({});
  const [filter, setFilter] = useState('');
  const [settings, setSettings] = useState<SettingsData | null>(null);
  const [modelsMap, setModelsMap] = useState<Record<string, string[]>>({});
  const modelsRef = useRef<Record<string, string[]>>({});
  const [modelNamesMap, setModelNamesMap] = useState<Record<string, Record<string, string>>>({});
  const modelNamesRef = useRef<Record<string, Record<string, string>>>({});
  const modelsInFlightRef = useRef<Record<string, Promise<string[]> | undefined>>({});
  const [nodes, setNodes] = useState<NodeInfo[]>([]);
  const [nodesFromEvents, setNodesFromEvents] = useState<NodeInfo[] | null>(null);
  const [takeovers, setTakeovers] = useState<TakeoverRequest[]>([]);
  const [approvals, setApprovals] = useState<PendingApproval[]>([]);
  const [questions, setQuestions] = useState<PendingQuestion[]>([]);
  const [secrets, setSecrets] = useState<PendingSecretRequest[]>([]);
  const [liveScreen, setLiveScreen] = useState<ScreenState | null>(null);
  const [screenSeq, setScreenSeq] = useState(0);
  const [serverInfo, setServerInfo] = useState<ServerInfo | null>(null);
  useEffect(() => {
    const enabled = Boolean(serverInfo?.capabilities?.includes('debug.logs'));
    diagLogger.setUploadEnabled(enabled);
    if (enabled) {
      diagLogger.log('info', 'conn', 'web connected to hub', {
        version: serverInfo?.version || '',
      });
    }
  }, [serverInfo]);
  const [unsupportedCaps, setUnsupportedCaps] = useState<Set<string>>(() => new Set());
  const [compatDismissedProto, setCompatDismissedProto] = useState(0);
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [updateChecking, setUpdateChecking] = useState(false);
  const [cacheProbeEvent, setCacheProbeEvent] = useState<{ seq: number; job: CacheProbeJob } | null>(null);
  const [localEmbedEvent, setLocalEmbedEvent] = useState<LocalEmbedStatusEvent | null>(null);
  const [dismissedUpdateVer, setDismissedUpdateVer] = useState<string>(() => {
    try {
      return localStorage.getItem('pebble.dismissedUpdate') || '';
    } catch {
      return '';
    }
  });

  const [view, setView] = useState<'chat' | 'settings'>('chat');
  const viewTx = useViewTransition(view, VIEW_ORDER);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('general');
  const settingsDirtyRef = useRef(false);
  const settingsSavingRef = useRef(false);
  const settingsSaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const settingsResetRef = useRef<(() => void) | null>(null);
  const [sideCollapsed, setSideCollapsed] = useState<boolean>(() => {
    try {
      return localStorage.getItem('bothub.sideCollapsed') === '1' && matchMedia('(min-width: 821px)').matches;
    } catch {
      return false;
    }
  });
  const [sideWidth, setSideWidth] = useState<number | null>(() => {
    try {
      const raw = localStorage.getItem('bothub.sideWidth');
      if (!raw) return null;
      const n = Number(raw);
      if (!Number.isFinite(n)) return null;
      return Math.min(480, Math.max(220, Math.round(n)));
    } catch {
      return null;
    }
  });
  const [sideResizing, setSideResizing] = useState(false);
  const [mobileSideOpen, setMobileSideOpen] = useState(false);

  const [deskOpen, setDeskOpen] = useState(false);
  const [standaloneDesktop, setStandaloneDesktop] = useState<StandaloneDesktopState>(null);
  const [desktopTargets, setDesktopTargets] = useState<DesktopTarget[]>([]);
  const [botStages, setBotStages] = useState<Record<string, BotStageState>>({});
  const [stageInsert, setStageInsert] = useState<{ seq: number; botId: string; text: string } | null>(null);
  const [deskTarget, setDeskTarget] = useState('local');
  const [activeDeskTarget, setActiveDeskTarget] = useState<ActiveDesktopTarget>({
    target: 'local',
    temporary: false,
  });
  const [deskChatOpen, setDeskChatOpen] = useState(false);

  const [panelOpen, setPanelOpen] = useState(false);
  const [panelDetail, setPanelDetail] = useState<BotDetail | null>(null);
  const [collabPeerId, setCollabPeerId] = useState<string | null>(null);
  const [routineRefreshSeq, setRoutineRefreshSeq] = useState(0);
  const [clusterRefreshSeq, setClusterRefreshSeq] = useState(0);
  const [lanJoinRequests, setLanJoinRequests] = useState<import('./types').LANJoinRequestView[]>([]);
  const [intranetPickReq, setIntranetPickReq] = useState<IntranetDevicePickRequest | null>(null);
  const [projectRefreshSeq, setProjectRefreshSeq] = useState(0);
  const [vaultRefreshSeq, setVaultRefreshSeq] = useState(0);

  const [createOpen, setCreateOpen] = useState(false);
  const [unboxOpen, setUnboxOpen] = useState(false);
  const [unboxStep, setUnboxStep] = useState<1 | 2 | 3>(1);
  const [bootReady, setBootReady] = useState(false);
  const [bootError, setBootError] = useState('');
  const [loginOpen, setLoginOpen] = useState(false);
  const [loginPendingBots, setLoginPendingBots] = useState(false);
  const [confirmOpts, setConfirmOpts] = useState<ConfirmOptions | null>(null);
  const [toastMsg, setToastMsg] = useState('');
  const [routeScrollReq, setRouteScrollReq] = useState<HashRouteScrollRequest | null>(null);

  const seenIdsRef = useRef<Set<string>>(new Set());
  const toastTimerRef = useRef<number | null>(null);
  const unboxAutoPromptedRef = useRef(false);
  const esRef = useRef<EventSource | null>(null);
  const lastEventIdRef = useRef<number>(0);
  const sseOnlineRef = useRef<boolean>(false);
  const sseGenRef = useRef<number>(0);
  const langRef = useRef(lang);
  const botsRef = useRef(bots);
  const activeBotIdRef = useRef(activeBotId);
  const msgsMapRef = useRef(msgsMap);
  const lastMapRef = useRef(lastMap);
  const tasksMapRef = useRef(tasksMap);
  const serverInfoRef = useRef(serverInfo);
  const viewRef = useRef(view);
  const deskOpenRef = useRef(deskOpen);
  const deskTargetRef = useRef(deskTarget);
  const activeDeskTargetRef = useRef(activeDeskTarget);
  const activeBotDesktopTargetRef = useRef('');
  const panelOpenRef = useRef(panelOpen);
  const panelDetailRef = useRef(panelDetail);
  const bootReadyRef = useRef(bootReady);
  const loginOpenRef = useRef(loginOpen);
  const loginPendingBotsRef = useRef(loginPendingBots);
  const pendingHashRouteRef = useRef<HashRoute | null>(null);
  const routeScrollSeqRef = useRef(0);
  const hashNavSeqRef = useRef(0);

  const inputRef = useRef<HTMLTextAreaElement>(null);
  const deskInputRef = useRef<HTMLTextAreaElement>(null);
  const filterInputRef = useRef<HTMLInputElement>(null);

  langRef.current = lang;
  botsRef.current = bots;
  activeBotIdRef.current = activeBotId;
  msgsMapRef.current = msgsMap;
  lastMapRef.current = lastMap;
  tasksMapRef.current = tasksMap;
  serverInfoRef.current = serverInfo;
  viewRef.current = view;
  deskOpenRef.current = deskOpen;
  deskTargetRef.current = deskTarget;
  activeDeskTargetRef.current = activeDeskTarget;
  panelOpenRef.current = panelOpen;
  panelDetailRef.current = panelDetail;
  bootReadyRef.current = bootReady;
  loginOpenRef.current = loginOpen;
  loginPendingBotsRef.current = loginPendingBots;

  const showToast = useCallback((msg: string) => {
    setToastMsg(msg);
    if (toastTimerRef.current) window.clearTimeout(toastTimerRef.current);
    toastTimerRef.current = window.setTimeout(() => setToastMsg(''), 2600);
  }, []);

  const hasServerCap = useCallback(
    (cap: string) => {
      if (unsupportedCaps.has(cap)) return false;
      if (serverInfo) return Array.isArray(serverInfo.capabilities) && serverInfo.capabilities.includes(cap);
      return true;
    },
    [serverInfo, unsupportedCaps]
  );

  const markCapUnsupported = useCallback((cap: string) => {
    setUnsupportedCaps((prev) => {
      if (prev.has(cap)) return prev;
      const next = new Set(prev);
      next.add(cap);
      return next;
    });
  }, []);

  const canUseFiles = hasServerCap('stage.files');
  const canUseTerminal = hasServerCap('stage.terminal');
  const canCheckUpdate = hasServerCap('update.check');
  const canApplyUpdate = hasServerCap('update.apply');
  const [terminalsMap, setTerminalsMap] = useState<Record<string, TerminalSession>>({});
  const openStageWithTabRef = useRef<(botId: string, tab: StageTab, replaceNew?: boolean) => void>(() => {});

  const refreshUpdateStatus = useCallback(async () => {
    try {
      const st = await fetchUpdateStatus();
      setUpdateStatus(st);
    } catch (e) {
      if (isUnsupportedCapabilityError(e)) {
        markCapUnsupported('update.check');
      }
    }
  }, [markCapUnsupported]);

  const handleCheckUpdates = useCallback(async () => {
    setUpdateChecking(true);
    try {
      const st = await checkForUpdates();
      setUpdateStatus(st);
    } catch (e) {
      if (isUnsupportedCapabilityError(e)) {
        markCapUnsupported('update.check');
      } else if (e instanceof Error && e.message !== 'unauthorized') {
        showToast(e.message);
      }
    } finally {
      setUpdateChecking(false);
    }
  }, [markCapUnsupported, showToast]);

  const handleSaveUpdateConfig = useCallback(
    async (patch: { autoCheck?: boolean; autoFollowPeers?: boolean; interval?: string; channel?: string }) => {
      try {
        const st = await saveUpdateConfig(patch);
        setUpdateStatus(st);
        showToast(t('updateConfigSaved'));
      } catch (e) {
        if (isUnsupportedCapabilityError(e)) {
          markCapUnsupported('update.check');
        } else if (e instanceof Error && e.message !== 'unauthorized') {
          showToast(e.message);
        }
      }
    },
    [markCapUnsupported, showToast, t]
  );

  const handleApplyUpdate = useCallback(async () => {
    try {
      const st = await applyUpdate({});
      setUpdateStatus(st);
    } catch (e) {
      if (e instanceof APIError && e.code === 'self_update_unsupported') {
        showToast(t('updateErrUnsupported'));
      } else if (isUnsupportedCapabilityError(e)) {
        markCapUnsupported('update.apply');
      } else if (e instanceof Error && e.message !== 'unauthorized') {
        showToast(e.message);
      }
    }
  }, [markCapUnsupported, showToast, t]);

  const handleCancelUpdate = useCallback(async () => {
    try {
      const st = await cancelUpdate();
      setUpdateStatus(st);
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        showToast(e.message);
      }
    }
  }, [showToast]);

  useEffect(() => {
    if (!canUseFiles) {
      setBotStages((prev) => {
        let changed = false;
        const next: Record<string, BotStageState> = {};
        for (const [bid, st] of Object.entries(prev)) {
          const filtered = st.tabs.filter((x) => x.kind !== 'files' && x.kind !== 'file');
          if (filtered.length !== st.tabs.length) {
            changed = true;
            next[bid] = ensureNonEmptyStageState({ ...st, tabs: filtered }, t);
          } else {
            next[bid] = st;
          }
        }
        return changed ? next : prev;
      });
    }
  }, [canUseFiles, t]);

  useEffect(() => {
    document.documentElement.lang = lang;
  }, [lang]);

  useEffect(() => {
    if (!bootReady || loginOpen) return;
    let cancelled = false;
    api<{ requests?: import('./types').LANJoinRequestView[] }>('/api/mesh/join-requests')
      .then((res) => {
        if (!cancelled) setLanJoinRequests(res.requests || []);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [bootReady, loginOpen]);

  useEffect(() => {
    document.documentElement.style.removeProperty('--accent');
    document.documentElement.style.removeProperty('--accent-text');
    try {
      localStorage.removeItem('bothub.accent');
    } catch {}
    setUnauthorizedHandler(() => {
      esRef.current?.close();
      esRef.current = null;
      sseOnlineRef.current = false;
      sseGenRef.current += 1;
      setUnsupportedCaps(new Set());
      setCompatDismissedProto(0);
      setLoginOpen(true);
    });
    const normalizeDeviceTargetForIntranet = (raw?: string, selfHostId?: string): string => {
      const trimmed = (raw || '').trim().replace(/:virtual(?::[^:]*)?$/i, '');
      if (!trimmed) return '';
      if (trimmed.toLowerCase() === 'local') {
        return selfHostId ? `host:${selfHostId}` : 'local';
      }
      if (trimmed.toLowerCase().startsWith('host:')) {
        return `host:${trimmed.slice(5)}`;
      }
      return `host:${trimmed}`;
    };

    const onDocCopyClick = (e: MouseEvent) => {
      const target = e.target as HTMLElement | null;
      const extAnchor = target?.closest<HTMLAnchorElement>('.md a[href]');
      if (extAnchor && !extAnchor.hasAttribute('data-md-href') && extAnchor.dataset.externalOpen !== '1') {
        const rawHref = extAnchor.getAttribute('href') || '';
        const loopback = parseLoopbackHttpLink(rawHref);
        const isSelfHubOrigin =
          loopback !== null &&
          String(loopback.port) === window.location.port &&
          loopback.hostname === window.location.hostname.toLowerCase();
        if (loopback && !isSelfHubOrigin) {
          const botId = activeBotIdRef.current;
          if (botId) {
            e.preventDefault();
            const tNow = (k: string, vars?: Record<string, string | number>) =>
              translate(langRef.current, k, vars);
            const bot = botsRef.current.find((b) => b.id === botId);
            const selfHostId = serverInfoRef.current?.hostId || '';
            const taskEl = extAnchor.closest<HTMLElement>('[data-task-id]');
            const msgEl = extAnchor.closest<HTMLElement>('[data-mid]');
            let attributedTarget = '';

            if (taskEl?.dataset.taskId) {
              const tid = taskEl.dataset.taskId;
              const task =
                (tasksMapRef.current[botId] || []).find((tk) => tk.id === tid) ||
                Object.values(tasksMapRef.current)
                  .flat()
                  .find((tk) => tk.id === tid);
              const rawTaskDev = task?.placement?.targetDeviceId || task?.deviceId;
              attributedTarget = normalizeDeviceTargetForIntranet(rawTaskDev, selfHostId);
            } else {
              const msgRole = msgEl?.dataset.msgRole || '';
              const originHost = msgEl?.dataset.originHost || '';
              const boundTarget = bot?.projectTarget || bot?.desktopTarget || '';
              if (msgRole && msgRole !== 'user') {
                attributedTarget = normalizeDeviceTargetForIntranet(
                  boundTarget || originHost,
                  selfHostId
                );
              } else if (boundTarget) {
                attributedTarget = normalizeDeviceTargetForIntranet(boundTarget, selfHostId);
              }
            }

            if (attributedTarget) {
              setDeskChatOpen(window.innerWidth > 820);
              openStageWithTabRef.current(
                botId,
                createBrowserTab(
                  {
                    target: attributedTarget,
                    port: loopback.port,
                    path: loopback.path,
                    botId,
                  },
                  tNow
                ),
                false
              );
              return;
            }

            void fetchIntranetServices(false)
              .then((res) => {
                const matches = (res.services || []).filter((s) => s.port === loopback.port);
                if (matches.length > 1) {
                  setIntranetPickReq({
                    botId,
                    port: loopback.port,
                    path: loopback.path,
                    candidates: matches,
                  });
                  return;
                }
                const chosen = matches[0];
                const fallbackTarget = res.selfHostId ? `host:${res.selfHostId}` : 'local';
                setDeskChatOpen(window.innerWidth > 820);
                openStageWithTabRef.current(
                  botId,
                  createBrowserTab(
                    {
                      target: chosen ? chosen.target : fallbackTarget,
                      port: loopback.port,
                      deviceName: chosen?.deviceName || res.selfDeviceName,
                      title: chosen?.title,
                      path: loopback.path,
                      botId,
                    },
                    tNow
                  ),
                  false
                );
              })
              .catch(() => {
                const fallbackTarget = selfHostId ? `host:${selfHostId}` : 'local';
                setDeskChatOpen(window.innerWidth > 820);
                openStageWithTabRef.current(
                  botId,
                  createBrowserTab(
                    {
                      target: fallbackTarget,
                      port: loopback.port,
                      path: loopback.path,
                      botId,
                    },
                    tNow
                  ),
                  false
                );
              });
            return;
          }
        }
      }
      const mdLink = target?.closest<HTMLElement>('a[data-md-href]');
      if (mdLink) {
        e.preventDefault();
        const rawHref = mdLink.dataset.mdHref || '';
        const botId = activeBotIdRef.current;
        const bot = botsRef.current.find((b) => b.id === botId);
        const fileRoot = mdLink.closest<HTMLElement>('[data-file-path]');
        const currentFilePath = fileRoot?.dataset.filePath || undefined;
        const resolved = resolveWorkspaceLink(rawHref, {
          botId: botId || undefined,
          botWorkspace: bot?.workspace,
          currentFilePath,
        });
        if (!resolved) return;
        const tNow = (k: string, vars?: Record<string, string | number>) => translate(langRef.current, k, vars);
        if (resolved.kind === 'file' && botId) {
          setDeskChatOpen(window.innerWidth > 820);
          openStageWithTabRef.current(botId, createFileTab(resolved.relPath), false);
          return;
        }
        if (resolved.kind === 'files' && botId) {
          setDeskChatOpen(window.innerWidth > 820);
          openStageWithTabRef.current(botId, createFilesTab(tNow, resolved.relPath), false);
          return;
        }
        if (resolved.kind === 'unmapped_file') {
          if (navigator.clipboard?.writeText) {
            void navigator.clipboard
              .writeText(resolved.path)
              .then(() => showToast(tNow('filePathCopied')))
              .catch(() => showToast(resolved.path));
          } else {
            showToast(resolved.path);
          }
        }
        return;
      }
      const runBtn = target?.closest<HTMLElement>('[data-run]');
      if (runBtn) {
        const code =
          runBtn.closest('.code')?.querySelector('code')?.textContent || runBtn.dataset.run || '';
        const botId = activeBotIdRef.current;
        if (!code.trim() || !botId) return;
        const taskEl = runBtn.closest<HTMLElement>('[data-task-id]');
        const taskId = taskEl?.dataset.taskId || undefined;
        void runBotTerminalCommand(botId, { command: code, taskId })
          .then((term) => {
            setTerminalsMap((prev) => ({ ...prev, [term.id]: term }));
            const tab = createTerminalTab(term, (k, vars) => translate(langRef.current, k, vars));
            setDeskChatOpen(window.innerWidth > 820);
            openStageWithTabRef.current(botId, tab, false);
          })
          .catch((err) => {
            showToast(err instanceof Error ? err.message : translate(langRef.current, 'terminalCreateFailed'));
          });
        return;
      }
      const copyBtn = target?.closest<HTMLElement>('[data-copy]');
      if (!copyBtn) return;
      const code =
        copyBtn.closest('.code')?.querySelector('code')?.textContent || copyBtn.dataset.copy || '';
      if (!navigator.clipboard?.writeText) return;
      void navigator.clipboard
        .writeText(code)
        .then(() => {
          copyBtn.textContent = translate(langRef.current, 'copied');
          window.setTimeout(() => {
            copyBtn.textContent = translate(langRef.current, 'copy');
          }, 1200);
        })
        .catch(() => {
          showToast(translate(langRef.current, 'copyFailed'));
        });
    };
    document.addEventListener('click', onDocCopyClick);
    const uninstallDrag = installMacWindowDragBridge();
    return () => {
      document.removeEventListener('click', onDocCopyClick);
      setUnauthorizedHandler(null);
      uninstallDrag();
    };
  }, [showToast]);

  const confirmLeaveSettingsThen = useCallback(
    (proceed: () => void, isTabSwitch = false) => {
      if (settingsSavingRef.current) return;
      if (!settingsDirtyRef.current) {
        proceed();
        return;
      }
      setConfirmOpts({
        title: t('unsavedTitle'),
        text: t('unsavedDesc'),
        altText: t('discardChanges'),
        altClass: 'bad',
        onAlt: () => {
          settingsResetRef.current?.();
          proceed();
        },
        okText: isTabSwitch ? t('saveAndSwitch') : t('saveAndLeave'),
        okClass: 'go',
        onOk: async () => {
          if (settingsSavingRef.current) return;
          settingsSavingRef.current = true;
          try {
            const ok = await settingsSaveRef.current?.();
            if (ok !== false) proceed();
          } finally {
            settingsSavingRef.current = false;
          }
        },
      });
    },
    [t]
  );

  const leaveSettings = useCallback(() => {
    confirmLeaveSettingsThen(() => setView('chat'), false);
  }, [confirmLeaveSettingsThen]);

  const closeAllOverlays = useCallback(() => {
    setMobileSideOpen(false);
    setPanelOpen(false);
    setCollabPeerId(null);
    setCreateOpen(false);
  }, []);


  const {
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
  } = useHubData({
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
  });

  const pendingPinnedSyncRef = useRef<string[] | null>(null);
  const pinnedSyncLoopRef = useRef(false);
  const [pinnedSyncInFlight, setPinnedSyncInFlight] = useState(false);

  const syncPinnedBots = useCallback((pinnedIds: string[]) => {
    pendingPinnedSyncRef.current = pinnedIds;
    if (pinnedSyncLoopRef.current) return;
    pinnedSyncLoopRef.current = true;
    setPinnedSyncInFlight(true);
    void (async () => {
      try {
        while (pendingPinnedSyncRef.current !== null) {
          const batch = pendingPinnedSyncRef.current;
          pendingPinnedSyncRef.current = null;
          try {
            const updated = await api<SettingsData>('/api/settings', {
              method: 'PATCH',
              body: JSON.stringify({ pinnedBots: batch }),
            });
            if (pendingPinnedSyncRef.current === null) {
              setSettings(updated);
            }
          } catch {}
        }
      } finally {
        pinnedSyncLoopRef.current = false;
        setPinnedSyncInFlight(false);
      }
    })();
  }, []);


  const {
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
  } = useHubActions({
    t,
    showToast,
    activeBotId,
    bots,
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
  });

  const activeBot = bots.find((b) => b.id === activeBotId);
  activeBotDesktopTargetRef.current = activeBot?.desktopTarget || '';
  useEffect(() => {
    const bound = activeBot?.desktopTarget || '';
    if (bound) {
      setDeskTarget(bound);
    } else {
      setDeskTarget(activeDeskTargetRef.current.target || 'local');
    }
  }, [activeBotId, activeBot?.desktopTarget]);
  const effectiveNodes = nodesFromEvents ?? nodes;
  const shadeOpen = mobileSideOpen || panelOpen || Boolean(collabPeerId);


  const openStageShell = useCallback(() => {
    setPanelOpen(false);
    setMobileSideOpen(false);
    setCollabPeerId(null);
    setCreateOpen(false);
    if (!deskOpenRef.current) {
      setDeskChatOpen(window.innerWidth > 820);
      setDeskOpen(true);
    }
  }, []);

  const clearUnreadLatestStage = useCallback((botId: string) => {
    setBotStages((prev) => {
      const cur = prev[botId];
      if (!cur?.unreadLatestStageId) return prev;
      return { ...prev, [botId]: { ...cur, unreadLatestStageId: undefined } };
    });
  }, []);

  useEffect(() => {
    if (deskOpen && activeBotId) {
      clearUnreadLatestStage(activeBotId);
    }
  }, [deskOpen, activeBotId, clearUnreadLatestStage]);

  const openStageWithTab = useCallback(
    (botId: string, tab: StageTab, replaceNew = false) => {
      if (!botId) return;
      setBotStages((prev) => {
        const cur = prev[botId];
        const updated = replaceNew ? replaceNewTabOrOpen(cur, tab) : upsertTab(cur, tab, true);
        return {
          ...prev,
          [botId]: { ...updated, unreadLatestStageId: undefined },
        };
      });
      if (tab.kind === 'desktop' && tab.target) {
        setDeskTarget(tab.target);
      }
      openStageShell();
    },
    [openStageShell]
  );
  openStageWithTabRef.current = openStageWithTab;

  const openTaskInStage = useCallback(
    (
      botId: string,
      taskOrId: BotTask | string,
      translateFn: (k: string, vars?: Record<string, string | number>) => string = t
    ) => {
      if (!botId) return;
      const resolved =
        typeof taskOrId === 'string'
          ? (tasksMap[botId] || []).find((item) => item.id === taskOrId) ||
            Object.values(tasksMap)
              .flat()
              .find((item) => item.id === taskOrId) || {
              id: taskOrId,
              botId,
            }
          : taskOrId;
      openStageWithTab(botId, createTaskTab(resolved, translateFn), false);
    },
    [openStageWithTab, t, tasksMap]
  );

  const openRippleInStage = useCallback(
    (
      botId: string,
      rippleOrId: Ripple | string,
      translateFn: (k: string, vars?: Record<string, string | number>) => string = t
    ) => {
      if (!botId) return;
      const resolved =
        typeof rippleOrId === 'string'
          ? (ripplesMap[botId] || []).find((item) => item.id === rippleOrId) ||
            Object.values(ripplesMap)
              .flat()
              .find((item) => item.id === rippleOrId) || {
              id: rippleOrId,
              botId,
            }
          : rippleOrId;
      openStageWithTab(botId, createRippleTab(resolved, translateFn), false);
    },
    [openStageWithTab, ripplesMap, t]
  );

  const openStageByRef = useCallback(
    (botId: string, ref: StageRef) => {
      if (!botId) return;
      const tab = stageTabFromRef(ref, t, botId);
      if (!canUseFiles && (tab.kind === 'files' || tab.kind === 'file')) {
        return;
      }
      openStageWithTab(botId, tab, false);
    },
    [canUseFiles, openStageWithTab, t]
  );

  const openLatestStageForBot = useCallback(
    (botId: string, translateFn: (k: string, vars?: Record<string, string | number>) => string = t) => {
      const bot = bots.find((b) => b.id === botId);
      const cur = botStages[botId];
      if (bot?.latestStage) {
        const tab = stageTabFromRef(bot.latestStage, translateFn, botId);
        if (canUseFiles || (tab.kind !== 'files' && tab.kind !== 'file')) {
          openStageWithTab(botId, tab, false);
          return;
        }
      }
      if (cur && cur.tabs.length > 0) {
        clearUnreadLatestStage(botId);
        openStageShell();
        return;
      }
      openStageWithTab(botId, createNewTab(translateFn), false);
    },
    [botStages, bots, canUseFiles, clearUnreadLatestStage, openStageShell, openStageWithTab, t]
  );

  const handleStageOpenEvent = useCallback(
    (targetBotId: string, payload: StageOpenEvent) => {
      const tab = stageTabFromRef(payload, t, targetBotId);
      const alreadyViewingThisBot = deskOpenRef.current && activeBotIdRef.current === targetBotId;
      const shouldAutoActivate = alreadyViewingThisBot || Boolean(payload.autoOpen);

      setBotStages((prev) => {
        const cur = prev[targetBotId];
        const next = upsertTab(cur, tab, shouldAutoActivate || !cur?.activeTabId);
        return {
          ...prev,
          [targetBotId]: {
            ...next,
            unreadLatestStageId: shouldAutoActivate
              ? undefined
              : payload.id || tab.id || payload.createdAt || payload.kind,
          },
        };
      });

      if (alreadyViewingThisBot) {
        if (tab.kind === 'desktop' && tab.target) {
          setDeskTarget(tab.target);
        }
      } else if (payload.autoOpen) {
        if (targetBotId !== activeBotIdRef.current) {
          void selectBot(targetBotId);
        }
        if (tab.kind === 'desktop' && tab.target) {
          setDeskTarget(tab.target);
        }
        openStageShell();
      }
    },
    [openStageShell, selectBot, t]
  );

  const { connectEvents, maybeAutoOpenUnbox, retryBoot } = useHubEvents({
    esRef,
    lastEventIdRef,
    sseOnlineRef,
    sseGenRef,
    activeBotIdRef,
    seenIdsRef,
    msgsMapRef,
    lastMapRef,
    deskOpenRef,
    deskTargetRef,
    panelOpenRef,
    panelDetailRef,
    unboxAutoPromptedRef,
    loginOpenRef,
    loadBots,
    loadMessages,
    markMessageUpdated,
    onBotMessagesMutated,
    invalidateSyncedBots,
    loadSettings,
    refreshNodes,
    refreshTakeovers,
    refreshActiveDesktopTarget,
    refreshApprovals,
    refreshQuestions,
    refreshSecrets,
    refreshUpdateStatus,
    removeBotLocally,
    applyActiveDesktopTarget,
    onStageOpenEvent: handleStageOpenEvent,
    onRoutineRunError: (run) => {
      const botName = botsRef.current.find((b) => b.id === run.botId)?.name || run.botId || 'Bot';
      const rtName = (run.routineName || run.routineId || '').trim();
      const title = rtName ? `${botName} · ${t('rtRunErrorTitle', { name: rtName })}` : `${botName} · ${t('rtStatusError')}`;
      showToast(title);
    },
    setMsgsMap,
    setLastMap,
    setUnreadMap,
    setToolMap,
    setLiveTurnMap,
    setBots,
    setTasksMap,
    setTaskToolMap,
    setTaskChunksMap,
    setTaskEventSeqMap,
    setTaskLiveEventsMap,
    setRipplesMap,
    setRippleEventSeqMap,
    setNodesFromEvents,
    setLiveScreen,
    setScreenSeq,
    setTakeovers,
    setQuestions,
    setApprovals,
    setSecrets,
    setRoutineRefreshSeq,
    setClusterRefreshSeq,
    setLanJoinRequests,
    setProjectRefreshSeq,
    setVaultRefreshSeq,
    setUpdateStatus,
    setCacheProbeEvent,
    setLocalEmbedEvent,
    setUnboxStep,
    setUnboxOpen,
    setBootReady,
    setBootError,
  });

  const durableSnapshotSig = useMemo(() => {
    if (bots.length === 0) return '';
    const botParts = bots.map(
      (b) =>
        `${b.id}\u0001${b.name}\u0001${b.tag || ''}\u0001${b.description || ''}\u0001${b.avatar || ''}\u0001${b.color || ''}\u0001${b.harness || ''}\u0001${b.model || ''}\u0001${b.permissionMode || ''}\u0001${b.workspace || ''}\u0001${b.desktopTarget || ''}\u0001${b.isPrimary ? 1 : 0}\u0001${b.routineErrorCount || 0}`
    );
    const lastKeys = Object.keys(lastMap).sort();
    const lastParts = lastKeys.map((k) => {
      const m = lastMap[k];
      return m ? `${k}\u0001${m.id}\u0001${m.createdAt}\u0001${m.text || ''}` : k;
    });
    return `${botParts.join('\u0002')}\u0003${lastParts.join('\u0002')}`;
  }, [bots, lastMap]);

  const lastWrittenSnapshotSigRef = useRef('');

  useEffect(() => {
    if (!bootReady || loginOpen || bots.length === 0) return;
    if (durableSnapshotSig === lastWrittenSnapshotSigRef.current) return;
    const timer = window.setTimeout(() => {
      lastWrittenSnapshotSigRef.current = durableSnapshotSig;
      writeCachedBotsSnapshot(botsRef.current, lastMapRef.current);
    }, SNAPSHOT_WRITE_DEBOUNCE_MS);
    return () => window.clearTimeout(timer);
  }, [bootReady, loginOpen, bots.length, durableSnapshotSig]);

  const openStandaloneDesktopView = useCallback(
    (next: NonNullable<StandaloneDesktopState>) => {
      if (!bootReadyRef.current || loginOpenRef.current) return;
      const launch = () => {
        setConfirmOpts(null);
        setUnboxOpen(false);
        closeAllOverlays();
        setDeskOpen(false);
        setStandaloneDesktop(next);
      };
      if (viewRef.current === 'settings') {
        confirmLeaveSettingsThen(() => {
          setView('chat');
          launch();
        }, false);
      } else {
        launch();
      }
    },
    [closeAllOverlays, confirmLeaveSettingsThen]
  );

  const openQuickDesktop = useCallback(() => {
    const firstTakeover = takeovers[0];
    if (firstTakeover) {
      openStandaloneDesktopView({ mode: 'single', target: resolveTakeoverTarget(firstTakeover) });
      return;
    }
    if (desktopTargets.length > 1) {
      const remoteTargets = desktopTargets.filter(
        (tr) =>
          !isSelfControlDesktopTarget(tr.id, {
            selfHostId: serverInfo?.hostId,
            clientSameHost: serverInfo?.clientSameHost,
            targets: desktopTargets,
          })
      );
      if (remoteTargets.length === 1) {
        openStandaloneDesktopView({ mode: 'single', target: remoteTargets[0].id });
      } else {
        openStandaloneDesktopView({ mode: 'grid' });
      }
      return;
    }
    const fallback = desktopTargets[0]?.id || activeDeskTargetRef.current.target || 'local';
    openStandaloneDesktopView({ mode: 'single', target: fallback });
  }, [desktopTargets, openStandaloneDesktopView, serverInfo?.clientSameHost, serverInfo?.hostId, takeovers]);

  const { toggleDesktopSidebar, handleSideResizeStart, handleSideResizeReset } = useAppLayout({
    sideWidth,
    loginOpen,
    confirmOpts,
    unboxOpen,
    createOpen,
    panelOpen,
    collabPeerId,
    mobileSideOpen,
    deskOpen,
    standaloneDeskOpen: Boolean(standaloneDesktop),
    viewRef,
    filterInputRef,
    closeAllOverlays,
    leaveSettings,
    loadSettings,
    onOpenDesktop: openQuickDesktop,
    setSideCollapsed,
    setMobileSideOpen,
    setConfirmOpts,
    setUnboxOpen,
    setDeskOpen,
    onCloseStandaloneDesktop: useCallback(() => setStandaloneDesktop(null), []),
    setSettingsTab,
    setView,
    setSideWidth,
    setSideResizing,
  });

  const handleThemeChange = useCallback((pref: ThemePref) => {
    setThemePrefState(pref);
    applyThemePref(pref);
  }, []);

  const handleLangChange = useCallback((pref: LangPref): ResolvedLang => {
    setLangPrefState(pref);
    const resolved = setLangPref(pref);
    setLang(resolved);
    return resolved;
  }, []);

  const applyHashAppearance = useCallback(
    (route: HashRoute | null): ResolvedLang => {
      if (!route) return langRef.current;
      if (route.theme) {
        handleThemeChange(route.theme);
      }
      if (route.lang) {
        return handleLangChange(route.lang);
      }
      return langRef.current;
    },
    [handleLangChange, handleThemeChange]
  );

  const applyHashNavigation = useCallback(
    (route: HashRoute, resolvedLang: ResolvedLang) => {
      if (route.kind === 'appearance') return;

      const navSeq = ++hashNavSeqRef.current;
      const routeT = (k: string, vars?: Record<string, string | number>) =>
        translate(resolvedLang, k, vars);

      const clearSettingsDirtyForNav = () => {
        if (settingsDirtyRef.current) {
          settingsResetRef.current?.();
          settingsDirtyRef.current = false;
        }
      };

      switch (route.kind) {
        case 'chat':
          clearSettingsDirtyForNav();
          setConfirmOpts(null);
          setUnboxOpen(false);
          closeAllOverlays();
          setRouteScrollReq(null);
          setDeskOpen(false);
          setView('chat');
          return;

        case 'bot': {
          clearSettingsDirtyForNav();
          setConfirmOpts(null);
          setUnboxOpen(false);
          closeAllOverlays();
          setView('chat');
          const bot = botsRef.current.find((b) => b.id === route.botId);
          if (!bot) {
            setRouteScrollReq(null);
            setDeskOpen(false);
            return;
          }
          const selectPromise = selectBot(route.botId);
          if (route.scroll) {
            const position = route.scroll;
            const botId = route.botId;
            const dispatchScroll = () => {
              routeScrollSeqRef.current += 1;
              setRouteScrollReq({
                seq: routeScrollSeqRef.current,
                botId,
                position,
              });
            };
            dispatchScroll();
            void selectPromise.then(() => {
              if (hashNavSeqRef.current === navSeq) {
                dispatchScroll();
              }
            });
          } else {
            setRouteScrollReq(null);
          }

          if (route.panel === 'chat') {
            setDeskOpen(false);
            return;
          }
          if (route.panel === 'detail' || route.panel === 'info') {
            setDeskOpen(false);
            void openPanel(route.botId);
            return;
          }
          if (route.panel === 'files') {
            if (canUseFiles) {
              setDeskChatOpen(window.innerWidth > 820);
              if (route.path) {
                openStageWithTab(route.botId, createFileTab(route.path), false);
              } else {
                openStageWithTab(route.botId, createFilesTab(routeT), false);
              }
            } else {
              setDeskOpen(false);
            }
            return;
          }
          if (route.panel === 'stage') {
            switch (route.stageKind) {
              case 'task': {
                setDeskChatOpen(window.innerWidth > 820);
                const targetTask = route.taskId || (tasksMap[route.botId] || [])[0];
                if (targetTask) {
                  openTaskInStage(route.botId, targetTask, routeT);
                } else {
                  openLatestStageForBot(route.botId, routeT);
                }
                return;
              }
              case 'ripple': {
                setDeskChatOpen(window.innerWidth > 820);
                const targetRipple = route.rippleId || (ripplesMap[route.botId] || [])[0];
                if (targetRipple) {
                  openRippleInStage(route.botId, targetRipple, routeT);
                } else {
                  openLatestStageForBot(route.botId, routeT);
                }
                return;
              }
              case 'file': {
                if (!canUseFiles) {
                  setDeskOpen(false);
                  return;
                }
                setDeskChatOpen(window.innerWidth > 820);
                if (route.path) {
                  openStageWithTab(route.botId, createFileTab(route.path), false);
                } else {
                  openStageWithTab(route.botId, createFilesTab(routeT), false);
                }
                return;
              }
              case 'files': {
                if (!canUseFiles) {
                  setDeskOpen(false);
                  return;
                }
                setDeskChatOpen(window.innerWidth > 820);
                const filesTab = createFilesTab(routeT);
                openStageWithTab(
                  route.botId,
                  route.path ? { ...filesTab, path: route.path } : filesTab,
                  false
                );
                return;
              }
              case 'desktop': {
                setDeskChatOpen(window.innerWidth > 820);
                const resolvedTarget =
                  bot.desktopTarget || activeDeskTargetRef.current.target || 'local';
                openStageWithTab(route.botId, createDesktopTab(routeT, resolvedTarget), false);
                return;
              }
              case 'terminal': {
                if (!canUseTerminal) {
                  setDeskOpen(false);
                  return;
                }
                setDeskChatOpen(window.innerWidth > 820);
                void listBotTerminals(route.botId)
                  .then((list) => {
                    const running = list.find((item) => item.status === 'running') || list[0];
                    if (running) return running;
                    return createBotTerminal(route.botId);
                  })
                  .then((term) => {
                    setTerminalsMap((prev) => ({ ...prev, [term.id]: term }));
                    openStageWithTab(route.botId, createTerminalTab(term, routeT), false);
                  })
                  .catch(() => {});
                return;
              }
              case 'new': {
                setDeskChatOpen(window.innerWidth > 820);
                const existingNew = botStages[route.botId]?.tabs.find((tab) => tab.kind === 'new');
                if (existingNew) {
                  openStageWithTab(
                    route.botId,
                    { ...existingNew, title: routeT('stageNewTab') },
                    false
                  );
                } else {
                  openStageWithTab(route.botId, createNewTab(routeT), false);
                }
                return;
              }
              default:
                setDeskChatOpen(window.innerWidth > 820);
                openLatestStageForBot(route.botId, routeT);
                return;
            }
          }
          return;
        }

        case 'settings':
          clearSettingsDirtyForNav();
          setConfirmOpts(null);
          setUnboxOpen(false);
          closeAllOverlays();
          setRouteScrollReq(null);
          setDeskOpen(false);
          setSettingsTab(route.tab);
          setView('settings');
          void loadSettings().catch(() => {});
          return;

        case 'close-settings':
          clearSettingsDirtyForNav();
          setConfirmOpts(null);
          setUnboxOpen(false);
          setRouteScrollReq(null);
          setView('chat');
          return;

        case 'create-bot':
          clearSettingsDirtyForNav();
          setConfirmOpts(null);
          setUnboxOpen(false);
          closeAllOverlays();
          setRouteScrollReq(null);
          setDeskOpen(false);
          setView('chat');
          setCreateOpen(true);
          void loadSettings().catch(() => {});
          return;

        case 'desktop': {
          clearSettingsDirtyForNav();
          setConfirmOpts(null);
          setUnboxOpen(false);
          closeAllOverlays();
          setRouteScrollReq(null);
          setView('chat');
          setDeskChatOpen(window.innerWidth > 820);
          const targetBot =
            (route.botId && botsRef.current.find((b) => b.id === route.botId)) ||
            (activeBotIdRef.current && botsRef.current.find((b) => b.id === activeBotIdRef.current)) ||
            botsRef.current[0];
          if (targetBot && targetBot.id !== activeBotIdRef.current) {
            void selectBot(targetBot.id);
          }
          const resolvedTarget =
            route.target || targetBot?.desktopTarget || activeDeskTargetRef.current.target || 'local';
          openStageWithTab(targetBot?.id || '__global__', createDesktopTab(routeT, resolvedTarget), false);
          return;
        }
      }
    },
    [
      botStages,
      canUseFiles,
      closeAllOverlays,
      loadSettings,
      openLatestStageForBot,
      openPanel,
      openRippleInStage,
      openStageShell,
      openStageWithTab,
      openTaskInStage,
      ripplesMap,
      selectBot,
      tasksMap,
    ]
  );

  const hashHandlersRef = useRef({ applyHashAppearance, applyHashNavigation });
  hashHandlersRef.current = { applyHashAppearance, applyHashNavigation };

  useEffect(() => {
    const initial = parseHashRoute(window.location.hash);
    if (initial) {
      hashHandlersRef.current.applyHashAppearance(initial);
      if (initial.kind !== 'appearance') {
        pendingHashRouteRef.current = initial;
      }
    }

    const onHashChange = () => {
      const next = parseHashRoute(window.location.hash);
      if (!next) return;
      const resolvedLang = hashHandlersRef.current.applyHashAppearance(next);
      if (next.kind === 'appearance') return;
      if (bootReadyRef.current && !loginOpenRef.current && !loginPendingBotsRef.current) {
        pendingHashRouteRef.current = null;
        hashHandlersRef.current.applyHashNavigation(next, resolvedLang);
      } else {
        pendingHashRouteRef.current = next;
      }
    };

    window.addEventListener('hashchange', onHashChange);
    return () => {
      window.removeEventListener('hashchange', onHashChange);
    };
  }, []);

  useEffect(() => {
    if (!bootReady || loginOpen || loginPendingBots) return;
    const pending = pendingHashRouteRef.current;
    if (!pending) return;
    pendingHashRouteRef.current = null;
    hashHandlersRef.current.applyHashNavigation(pending, langRef.current);
  }, [bootReady, loginOpen, loginPendingBots]);

  const handleCloseRipple = useCallback(
    async (botId: string, rippleId: string) => {
      try {
        const updated = await updateRipple(rippleId, {
          status: 'completed',
          cleanupWorktrees: true,
        });
        const targetBotId = updated.botId || botId;
        if (targetBotId) {
          setRipplesMap((prev) => ({
            ...prev,
            [targetBotId]: upsertRippleList(prev[targetBotId] || [], updated),
          }));
        }
      } catch (err) {
        showToast(err instanceof Error ? err.message : t('opFailed'));
      }
    },
    [setRipplesMap, showToast, t]
  );

  const compatNotice = useMemo(
    () =>
      serverInfo && serverInfo.protocolVersion > CLIENT_PROTOCOL
        ? (() => {
            const required = (serverInfo.minClientProtocol ?? 1) > CLIENT_PROTOCOL;
            if (!required && compatDismissedProto === serverInfo.protocolVersion) return null;
            return {
              required,
              text: t(required ? 'clientUpgradeRequired' : 'clientUpdateHint'),
            };
          })()
        : null,
    [compatDismissedProto, serverInfo, t]
  );

  const safeUpdateUrl = safeHttpsUrl(updateStatus?.latest?.url);
  const updateNotice = useMemo(
    () =>
      !compatNotice?.required &&
      updateStatus?.hasUpdate &&
      updateStatus.latest?.version &&
      safeUpdateUrl &&
      dismissedUpdateVer !== updateStatus.latest.version
        ? {
            version: updateStatus.latest.version,
            url: safeUpdateUrl,
            text: t('updateBannerText', {
              version: updateStatus.latest.tag || `v${updateStatus.latest.version}`,
            }),
          }
        : null,
    [compatNotice?.required, dismissedUpdateVer, safeUpdateUrl, t, updateStatus]
  );

  const activeMessages = activeBotId ? msgsMap[activeBotId] || EMPTY_MESSAGES : EMPTY_MESSAGES;
  const activeTasks = activeBotId ? tasksMap[activeBotId] || EMPTY_TASKS : EMPTY_TASKS;
  const activeRipples = activeBotId ? ripplesMap[activeBotId] || EMPTY_RIPPLES : EMPTY_RIPPLES;
  const activeApprovals = useMemo(() => {
    if (!activeBotId || approvals.length === 0) return EMPTY_APPROVALS;
    const filtered = approvals.filter((a) => a.botId === activeBotId);
    return filtered.length > 0 ? filtered : EMPTY_APPROVALS;
  }, [activeBotId, approvals]);
  const activeQuestions = useMemo(() => {
    if (!activeBotId || questions.length === 0) return EMPTY_QUESTIONS;
    const filtered = questions.filter((q) => q.botId === activeBotId);
    return filtered.length > 0 ? filtered : EMPTY_QUESTIONS;
  }, [activeBotId, questions]);
  const activeSecrets = useMemo(() => {
    if (!activeBotId || secrets.length === 0) return EMPTY_SECRETS;
    const filtered = secrets.filter((s) => s.botId === activeBotId);
    return filtered.length > 0 ? filtered : EMPTY_SECRETS;
  }, [activeBotId, secrets]);

  const handleDismissCompatNotice = useCallback(() => {
    setCompatDismissedProto(serverInfo?.protocolVersion ?? 0);
  }, [serverInfo?.protocolVersion]);

  const handleDismissUpdateNotice = useCallback(() => {
    const ver = updateNotice?.version;
    if (!ver) return;
    setDismissedUpdateVer(ver);
    try {
      localStorage.setItem('pebble.dismissedUpdate', ver);
    } catch {}
  }, [updateNotice?.version]);

  const handleSidebarSelectBot = useCallback((id: string) => void selectBot(id), [selectBot]);

  const handleSidebarOpenCreate = useCallback(() => {
    closeAllOverlays();
    setCreateOpen(true);
    void loadSettings().catch(() => {});
  }, [closeAllOverlays, loadSettings]);

  const handleSidebarCollapse = useCallback(() => {
    if (matchMedia('(max-width: 820px)').matches) closeAllOverlays();
    else toggleDesktopSidebar(true);
  }, [closeAllOverlays, toggleDesktopSidebar]);

  const handleSidebarOpenStandaloneDesktop = useCallback(
    (target: string) => openStandaloneDesktopView({ mode: 'single', target }),
    [openStandaloneDesktopView]
  );

  const handleSidebarOpenStandaloneDesktopGrid = useCallback(
    () => openStandaloneDesktopView({ mode: 'grid' }),
    [openStandaloneDesktopView]
  );

  const handleSidebarToggleSettings = useCallback(() => {
    if (viewRef.current === 'settings') {
      leaveSettings();
    } else {
      closeAllOverlays();
      setStandaloneDesktop(null);
      setDeskOpen(false);
      setSettingsTab('general');
      setView('settings');
      void loadSettings();
    }
  }, [closeAllOverlays, leaveSettings, loadSettings]);

  const handleSidebarOpenRoutines = useCallback(() => {
    closeAllOverlays();
    setDeskOpen(false);
    setSettingsTab('routines');
    setView('settings');
    void loadSettings();
  }, [closeAllOverlays, loadSettings]);

  const handleSidebarSwitchSettingsTab = useCallback(
    (nextTab: SettingsTab) => {
      if (nextTab === settingsTab) {
        if (matchMedia('(max-width: 820px)').matches) closeAllOverlays();
        return;
      }
      confirmLeaveSettingsThen(() => {
        setSettingsTab(nextTab);
        if (matchMedia('(max-width: 820px)').matches) closeAllOverlays();
      }, true);
    },
    [closeAllOverlays, confirmLeaveSettingsThen, settingsTab]
  );

  const handleChatOpenMenu = useCallback(() => {
    if (matchMedia('(min-width: 821px)').matches) {
      toggleDesktopSidebar(false);
    } else {
      setMobileSideOpen(true);
    }
  }, [toggleDesktopSidebar]);

  const handleChatToggleDesktop = useCallback(() => {
    const bid = activeBotIdRef.current;
    if (!bid) return;
    const curBot = botsRef.current.find((b) => b.id === bid);
    const target = curBot?.desktopTarget || activeDeskTargetRef.current.target || 'local';
    const tab = createDesktopTab(t, target);
    if (deskOpenRef.current && botStages[bid]?.activeTabId === tab.id) {
      setDeskOpen(false);
    } else {
      openStageWithTab(bid, tab, false);
    }
  }, [botStages, openStageWithTab, t]);

  const handleChatOpenStage = useCallback(() => {
    const bid = activeBotIdRef.current;
    if (!bid) return;
    openLatestStageForBot(bid);
  }, [openLatestStageForBot]);

  const handleChatOpenStageRef = useCallback(
    (ref: StageRef) => {
      const bid = activeBotIdRef.current;
      if (!bid) return;
      openStageByRef(bid, ref);
    },
    [openStageByRef]
  );

  const handleChatOpenDesktopTarget = useCallback(
    (target: string, targetBotId?: string) => {
      const resolved = target || 'local';
      const cleanBot = (targetBotId || '').trim();
      const curId = activeBotIdRef.current || '';
      const resolvedBot =
        cleanBot && botsRef.current.some((b) => b.id === cleanBot) ? cleanBot : curId;
      void selectDesktopTarget(resolved);
      if (resolvedBot && resolvedBot !== curId) {
        void selectBot(resolvedBot);
      }
      openStageWithTab(resolvedBot || '__global__', createDesktopTab(t, resolved), false);
    },
    [openStageWithTab, selectBot, selectDesktopTarget, t]
  );

  const handleChatSwitchBackLocal = useCallback(
    () => void selectDesktopTarget('local'),
    [selectDesktopTarget]
  );

  const handleChatResolveTakeover = useCallback(
    (to: TakeoverRequest) => void handleResolveTakeover(to),
    [handleResolveTakeover]
  );

  const handleChatOpenDetail = useCallback(() => void openPanel(), [openPanel]);

  const handleChatInspectTask = useCallback(
    (taskId: string) => {
      const bid = activeBotIdRef.current;
      if (bid) openTaskInStage(bid, taskId);
    },
    [openTaskInStage]
  );

  const handleChatInspectRipple = useCallback(
    (rippleId: string) => {
      const bid = activeBotIdRef.current;
      if (bid) openRippleInStage(bid, rippleId);
    },
    [openRippleInStage]
  );

  const handleChatCloseRipple = useCallback(
    (rippleId: string) => {
      const bid = activeBotIdRef.current;
      if (bid) return handleCloseRipple(bid, rippleId);
    },
    [handleCloseRipple]
  );

  const handleChatOpenCollab = useCallback((peerId: string) => {
    setPanelOpen(false);
    setCollabPeerId(peerId);
  }, []);

  const handleChatOpenCreate = useCallback(() => {
    closeAllOverlays();
    setCreateOpen(true);
  }, [closeAllOverlays]);

  if (unboxOpen) {
    return (
      <>
        <Suspense fallback={null}>
          <UnboxPage
            open
            initialStep={unboxStep}
            bots={bots}
            settings={settings}
            models={modelsMap}
            modelNames={modelNamesMap}
            lang={lang}
            onClose={() => setUnboxOpen(false)}
            onToast={showToast}
            onSettingsUpdated={setSettings}
            onLoadSettings={loadSettings}
            onLoadModels={loadModels}
            onReloadBots={loadBots}
            onBotUpdated={(st) => {
              setBots((prev) => prev.map((b) => (b.id === st.id ? { ...b, ...st } : b)));
            }}
            onResetModels={resetModels}
          />
        </Suspense>
        {toastMsg && <div className="toast">{toastMsg}</div>}
      </>
    );
  }

  return (
    <>
      <div
        id="app"
        className={`app${sideCollapsed ? ' side-collapsed' : ''}${view === 'settings' || viewTx.leaving === 'settings' ? ' in-settings' : ''}${deskOpen ? ' desk-open' : ''}`}
        style={sideWidth != null ? ({ '--side-w': `${sideWidth}px` } as React.CSSProperties) : undefined}
      >
        <Sidebar
          open={mobileSideOpen}
          view={view}
          chatViewState={viewTx.stateOf('chat')}
          settingsViewState={viewTx.stateOf('settings')}
          viewDir={viewTx.dir}
          viewAnim={viewTx.animating}
          settingsTab={settingsTab}
          bots={bots}
          activeBotId={activeBotId}
          lastMessages={lastMap}
          unread={unreadMap}
          toolUse={toolMap}
          takeovers={takeovers}
          approvals={approvals}
          questions={questions}
          secrets={secrets}
          filter={filter}
          lang={lang}
          deskOpen={deskOpen || Boolean(standaloneDesktop)}
          desktopTargets={desktopTargets}
          selfHostId={serverInfo?.hostId}
          clientSameHost={serverInfo?.clientSameHost}
          connecting={!bootReady && !loginOpen}
          connError={loginOpen ? '' : bootError}
          onRetryConnect={retryBoot}
          compatNotice={compatNotice}
          updateNotice={updateNotice}
          filterInputRef={filterInputRef}
          onFilterChange={setFilter}
          onDismissCompatNotice={
            compatNotice && !compatNotice.required ? handleDismissCompatNotice : undefined
          }
          onDismissUpdateNotice={updateNotice ? handleDismissUpdateNotice : undefined}
          onSelectBot={handleSidebarSelectBot}
          onOpenCreate={handleSidebarOpenCreate}
          onCollapse={handleSidebarCollapse}
          onOpenDesktop={openQuickDesktop}
          onOpenStandaloneDesktop={handleSidebarOpenStandaloneDesktop}
          onOpenStandaloneDesktopGrid={handleSidebarOpenStandaloneDesktopGrid}
          onToggleSettings={handleSidebarToggleSettings}
          onOpenRoutines={handleSidebarOpenRoutines}
          onBackToChat={leaveSettings}
          onSwitchSettingsTab={handleSidebarSwitchSettingsTab}
          serverPinnedBots={settings?.pinnedBots}
          serverPinnedBotsUpdatedAt={settings?.pinnedBotsUpdatedAt}
          settingsLoaded={settings !== null}
          pinnedSyncInFlight={pinnedSyncInFlight}
          onSyncPinnedBots={syncPinnedBots}
        />

        <div
          className={`side-resizer${sideResizing ? ' active' : ''}`}
          role="separator"
          tabIndex={0}
          aria-orientation="vertical"
          aria-valuemin={220}
          aria-valuemax={480}
          aria-valuenow={sideWidth ?? 300}
          aria-label={t('resizeSidebarAria')}
          title={t('resizeSidebarTitle')}
          onMouseDown={handleSideResizeStart}
          onDoubleClick={handleSideResizeReset}
          onKeyDown={(e) => {
            const maxW = Math.min(480, Math.floor(window.innerWidth * 0.45));
            const cur = sideWidth ?? 300;
            let next: number | null = null;
            if (e.key === 'ArrowLeft') next = Math.max(220, cur - 16);
            else if (e.key === 'ArrowRight') next = Math.min(maxW, cur + 16);
            else if (e.key === 'Home') next = 220;
            else if (e.key === 'End') next = maxW;
            else if (e.key === 'Enter' || e.key === '0') {
              e.preventDefault();
              handleSideResizeReset();
              return;
            }
            if (next !== null) {
              e.preventDefault();
              setSideWidth(next);
              try {
                localStorage.setItem('bothub.sideWidth', String(next));
              } catch {}
            }
          }}
        />

        <main className="main">
          <div className="view-deck">
            <ChatView
              hidden={viewTx.stateOf('chat') === 'hidden'}
              viewState={viewTx.stateOf('chat')}
              viewDir={viewTx.dir}
              viewAnim={viewTx.animating}
              bots={bots}
            activeBot={activeBot}
            messages={activeMessages}
            messageSyncSeq={activeBotId ? messageSyncSeqMap[activeBotId] || 0 : 0}
            messagesLoading={Boolean(activeBotId && loadingMessagesMap[activeBotId])}
            tasks={activeTasks}
            ripples={activeRipples}
            taskToolMap={taskToolMap}
            nodes={effectiveNodes}
            seenIds={seenIdsRef.current}
            toolName={activeBotId ? toolMap[activeBotId] : undefined}
            liveTurnMap={liveTurnMap}
            takeovers={takeovers}
            activeDeskTarget={activeDeskTarget}
            approvals={activeApprovals}
            questions={activeQuestions}
            secrets={activeSecrets}
            settings={settings}
            harnesses={settings?.harnesses}
            models={modelsMap}
            modelNames={modelNamesMap}
            showContextStats={Boolean(settings?.sessionContext?.showContextStats)}
            fallbackCacheTtlSec={settings?.sessionContext?.fallbackTtlSec || 300}
            contextWindowTokens={
              settings?.sessionContext?.contextWindowTokens || DEFAULT_CONTEXT_WINDOW_TOKENS
            }
            deskOpen={deskOpen}
            canUseTerminal={canUseTerminal}
            hasUnreadLatestStage={Boolean(activeBotId && botStages[activeBotId]?.unreadLatestStageId)}
            lang={lang}
            inputRef={inputRef}
            scrollRequest={routeScrollReq}
            onReplyApproval={handleReplyApproval}
            onRespondCard={handleRespondCard}
            onReplyQuestion={handleReplyQuestion}
            onRespondSecret={handleRespondSecret}
            onChangePermissionMode={handleChangePermissionMode}
            onLoadModels={loadModels}
            onUpdateBotRuntime={handleUpdateBotRuntime}
            onOpenMenu={handleChatOpenMenu}
            onToggleDesktop={handleChatToggleDesktop}
            onOpenStage={handleChatOpenStage}
            onOpenStageRef={handleChatOpenStageRef}
            onOpenDesktopTarget={handleChatOpenDesktopTarget}
            onSwitchBackLocal={handleChatSwitchBackLocal}
            onResolveTakeover={handleChatResolveTakeover}
            detailOpen={panelOpen}
            onOpenDetail={handleChatOpenDetail}
            onInspectTask={handleChatInspectTask}
            onInspectRipple={handleChatInspectRipple}
            onCloseRipple={handleChatCloseRipple}
            onOpenCollab={handleChatOpenCollab}
            onOpenCreate={handleChatOpenCreate}
            onSendMessage={handleSendMessage}
            onInterrupt={handleInterrupt}
          />

          <SettingsView
            hidden={viewTx.stateOf('settings') === 'hidden'}
            viewState={viewTx.stateOf('settings')}
            viewDir={viewTx.dir}
            viewAnim={viewTx.animating}
            tab={settingsTab}
            onSelectTab={setSettingsTab}
            bots={bots}
            settings={settings}
            serverInfo={serverInfo}
            updateStatus={updateStatus}
            updateChecking={updateChecking}
            canCheckUpdate={canCheckUpdate}
            canApplyUpdate={canApplyUpdate}
            models={modelsMap}
            modelNames={modelNamesMap}
            nodes={effectiveNodes}
            nodesFromEvents={nodesFromEvents}
            clusterRefreshSeq={clusterRefreshSeq}
            projectRefreshSeq={projectRefreshSeq}
            routineRefreshSeq={routineRefreshSeq}
            vaultRefreshSeq={vaultRefreshSeq}
            cacheProbeEvent={cacheProbeEvent}
            localEmbedEvent={localEmbedEvent}
            lang={lang}
            langPref={langPref}
            themePref={themePref}
            onOpenMenu={() => setMobileSideOpen(true)}
            onThemeChange={handleThemeChange}
            onLangChange={(pref) => {
              handleLangChange(pref);
            }}
            onCheckUpdates={handleCheckUpdates}
            onApplyUpdate={handleApplyUpdate}
            onCancelUpdate={handleCancelUpdate}
            onSaveUpdateConfig={handleSaveUpdateConfig}
            onToast={showToast}
            onConfirm={setConfirmOpts}
            onSettingsUpdated={setSettings}
            onReloadSettings={loadSettings}
            onReloadBots={loadBots}
            onLoadModels={loadModels}
            onResetModels={resetModels}
            onOpenDesktopTarget={(target) => {
              const resolved = target || 'local';
              setView('chat');
              if (activeBotId) {
                openStageWithTab(activeBotId, createDesktopTab(t, resolved), false);
              } else {
                setDeskTarget(resolved);
                openStageShell();
              }
            }}
            onInspectTask={(botId, taskId) => {
              setView('chat');
              if (botId && botId !== activeBotId) void selectBot(botId);
              openTaskInStage(botId, taskId);
            }}
            onClusterJoined={async () => {
              setClusterRefreshSeq((n) => n + 1);
              setProjectRefreshSeq((n) => n + 1);
              setVaultRefreshSeq((n) => n + 1);
              await Promise.allSettled([loadBots(), loadSettings(), refreshNodes()]);
            }}
            onReopenUnbox={() => {
              closeAllOverlays();
              setView('chat');
              setUnboxStep(1);
              setUnboxOpen(true);
            }}
            onDirtyChange={(dirty) => {
              settingsDirtyRef.current = dirty;
            }}
            saveRef={settingsSaveRef}
            resetRef={settingsResetRef}
          />
          </div>
        </main>
      </div>


      <StageShell
        authenticated={bootReady && !loginOpen}
        deskOpen={deskOpen}
        deskChatOpen={deskChatOpen}
        botStageState={botStages[activeBotId || '__global__']}
        canUseFiles={canUseFiles}
        canUseTerminal={canUseTerminal}
        terminalsMap={terminalsMap}
        bots={bots}
        activeBot={activeBot}
        activeBotId={activeBotId}
        msgsMap={msgsMap}
        messageSyncSeqMap={messageSyncSeqMap}
        loadingMessagesMap={loadingMessagesMap}
        tasksMap={tasksMap}
        ripplesMap={ripplesMap}
        taskToolMap={taskToolMap}
        taskChunksMap={taskChunksMap}
        taskEventSeqMap={taskEventSeqMap}
        taskLiveEventsMap={taskLiveEventsMap}
        rippleEventSeqMap={rippleEventSeqMap}
        nodes={effectiveNodes}
        seenIds={seenIdsRef.current}
        toolMap={toolMap}
        liveTurnMap={liveTurnMap}
        takeovers={takeovers}
        approvals={approvals}
        questions={questions}
        secrets={secrets}
        settings={settings}
        harnesses={settings?.harnesses}
        models={modelsMap}
        modelNames={modelNamesMap}
        showContextStats={Boolean(settings?.sessionContext?.showContextStats)}
        fallbackCacheTtlSec={settings?.sessionContext?.fallbackTtlSec || 300}
        contextWindowTokens={
          settings?.sessionContext?.contextWindowTokens || DEFAULT_CONTEXT_WINDOW_TOKENS
        }
        lang={lang}
        deskInputRef={deskInputRef}
        scrollRequest={routeScrollReq}
        stageInsert={stageInsert}
        deskTarget={deskTarget}
        activeDeskTarget={activeDeskTarget}
        screenSeq={screenSeq}
        liveScreen={liveScreen}
        supportsV2={hasServerCap('desktop.v2')}
        supportsV2HEVC={hasServerCap('desktop.v2_hevc')}
        supportsV2RemoteVideo={hasServerCap('desktop.v2_remote_video')}
        supportsWS={hasServerCap('desktop.ws_h264')}
        supportsHEVC={hasServerCap('desktop.ws_hevc')}
        selfHostId={serverInfo?.hostId || ''}
        clientSameHost={serverInfo?.clientSameHost}
        onUnsupportedCap={markCapUnsupported}
        setDeskOpen={setDeskOpen}
        setDeskChatOpen={setDeskChatOpen}
        setDeskTarget={setDeskTarget}
        onSelectStageTab={(tabId) => {
          const stageKey = activeBotId || '__global__';
          setBotStages((prev) => {
            const cur = ensureNonEmptyStageState(prev[stageKey], t);
            return {
              ...prev,
              [stageKey]: { ...cur, activeTabId: tabId, unreadLatestStageId: undefined },
            };
          });
        }}
        onCloseStageTab={(tabId) => {
          const stageKey = activeBotId || '__global__';
          const closing = botStages[stageKey]?.tabs.find((x) => x.id === tabId);
          if (closing?.kind === 'terminal' && closing.terminalId) {
            const tid = closing.terminalId;
            void deleteTerminal(tid).catch(() => {});
            setTerminalsMap((prev) => {
              if (!prev[tid]) return prev;
              const next = { ...prev };
              delete next[tid];
              return next;
            });
          }
          setBotStages((prev) => ({
            ...prev,
            [stageKey]: closeTab(prev[stageKey], tabId, t),
          }));
        }}
        onOpenStageTab={(tab, replaceNew, targetBotId) => {
          const bid = (targetBotId || activeBotId || '__global__').trim();
          if (!bid) return;
          openStageWithTab(bid, tab, Boolean(replaceNew));
        }}
        onOpenStageRef={(ref) => {
          if (!activeBotId) return;
          openStageByRef(activeBotId, ref);
        }}
        onOpenTerminal={(replaceNew, target) => {
          if (!activeBotId) return;
          void createBotTerminal(activeBotId, target ? { target } : {})
            .then((term) => {
              setTerminalsMap((prev) => ({ ...prev, [term.id]: term }));
              openStageWithTab(activeBotId, createTerminalTab(term, t), Boolean(replaceNew));
            })
            .catch((err) => {
              showToast(err instanceof Error ? err.message : t('terminalCreateFailed'));
            });
        }}
        onSwitchTerminalTarget={async (tabId, oldTermId, nextTarget) => {
          const bid = (activeBotId || '').trim();
          if (!bid) return;
          const prevSession = terminalsMap[oldTermId];
          try {
            const term = await createBotTerminal(bid, {
              target: nextTarget,
              taskId: prevSession?.taskId || undefined,
            });
            setTerminalsMap((prev) => {
              const next = { ...prev, [term.id]: term };
              delete next[oldTermId];
              return next;
            });
            setBotStages((prev) => ({
              ...prev,
              [bid]: replaceStageTab(prev[bid], tabId, createTerminalTab(term, t)),
            }));
            void deleteTerminal(oldTermId).catch(() => {});
          } catch (err) {
            showToast(err instanceof Error ? err.message : t('terminalCreateFailed'));
          }
        }}
        setCollabPeerId={setCollabPeerId}
        setCreateOpen={setCreateOpen}
        setStageInsert={setStageInsert}
        setTakeovers={setTakeovers}
        onConfirm={setConfirmOpts}
        onTaskUpdated={(task) => {
          setTasksMap((prev) => ({
            ...prev,
            [task.botId]: upsertTaskList(prev[task.botId] || [], task),
          }));
        }}
        onRippleUpdated={(ripple) => {
          setRipplesMap((prev) => ({
            ...prev,
            [ripple.botId]: upsertRippleList(prev[ripple.botId] || [], ripple),
          }));
        }}
        closeAllOverlays={closeAllOverlays}
        selectBot={selectBot}
        selectDesktopTarget={selectDesktopTarget}
        applyActiveDesktopTarget={applyActiveDesktopTarget}
        handleReplyApproval={handleReplyApproval}
        handleRespondCard={handleRespondCard}
        handleReplyQuestion={handleReplyQuestion}
        handleRespondSecret={handleRespondSecret}
        handleChangePermissionMode={handleChangePermissionMode}
        onLoadModels={loadModels}
        handleUpdateBotRuntime={handleUpdateBotRuntime}
        handleResolveTakeover={handleResolveTakeover}
        handleSendMessage={handleSendMessage}
        handleInterrupt={handleInterrupt}
        onInspectTask={(taskId) => {
          if (activeBotId) openTaskInStage(activeBotId, taskId);
        }}
        onInspectRipple={(rippleId) => {
          if (activeBotId) openRippleInStage(activeBotId, rippleId);
        }}
        onCloseRipple={(rippleId) => {
          if (activeBotId) return handleCloseRipple(activeBotId, rippleId);
        }}
        onOpenPermissions={() => {
          setDeskOpen(false);
          setSettingsTab('desktop');
          setView('settings');
          void loadSettings();
        }}
        showToast={showToast}
      />

      {standaloneDesktop && (
        <Suspense fallback={null}>
          <StandaloneDesktopShell
            state={standaloneDesktop}
            activeDeskTarget={activeDeskTarget}
            screenSeq={screenSeq}
            liveScreen={liveScreen}
            takeovers={takeovers}
            lang={lang}
            supportsV2={hasServerCap('desktop.v2')}
            supportsV2HEVC={hasServerCap('desktop.v2_hevc')}
            supportsV2RemoteVideo={hasServerCap('desktop.v2_remote_video')}
            supportsWS={hasServerCap('desktop.ws_h264')}
            supportsHEVC={hasServerCap('desktop.ws_hevc')}
            selfHostId={serverInfo?.hostId}
            clientSameHost={serverInfo?.clientSameHost}
            onUnsupportedCap={markCapUnsupported}
            onActiveTargetSync={applyActiveDesktopTarget}
            onTakeoversChange={setTakeovers}
            onResolveTakeover={handleResolveTakeover}
            onOpenPermissions={() => {
              setStandaloneDesktop(null);
              setDeskOpen(false);
              setSettingsTab('desktop');
              setView('settings');
              void loadSettings();
            }}
            onChangeState={setStandaloneDesktop}
            onToast={showToast}
          />
        </Suspense>
      )}


      <AppOverlays
        shadeOpen={shadeOpen}
        panelOpen={panelOpen}
        panelDetail={panelDetail}
        bots={bots}
        nodes={effectiveNodes}
        tasksMap={tasksMap}
        settings={settings}
        modelsMap={modelsMap}
        modelNames={modelNamesMap}
        routineRefreshSeq={routineRefreshSeq}
        lang={lang}
        canBindDesktop={hasServerCap('bot.desktop_binding')}
        canIsolateBrowser={hasServerCap('bot.browser_isolation')}
        canUseFiles={canUseFiles}
        activeBot={activeBot}
        activeBotId={activeBotId}
        msgsMap={msgsMap}
        collabPeerId={collabPeerId}
        createOpen={createOpen}
        confirmOpts={confirmOpts}
        loginOpen={loginOpen}
        toastMsg={toastMsg}
        closeAllOverlays={closeAllOverlays}
        setPanelOpen={setPanelOpen}
        setTasksMap={setTasksMap}
        showToast={showToast}
        setConfirmOpts={setConfirmOpts}
        setBots={setBots}
        removeBotLocally={removeBotLocally}
        loadBots={loadBots}
        loadModels={loadModels}
        openPanel={openPanel}
        setSettings={setSettings}
        selectBot={selectBot}
        onOpenBotFiles={(botId) => openStageWithTab(botId, createFilesTab(t), false)}
        onInspectTask={(botId, taskId) => {
          if (botId !== activeBotId) void selectBot(botId);
          openTaskInStage(botId, taskId);
        }}
        setCollabPeerId={setCollabPeerId}
        setCreateOpen={setCreateOpen}
        onLoginSuccess={async () => {
          loginOpenRef.current = false;
          setLoginPendingBots(true);
          setLoginOpen(false);
          setUnsupportedCaps(new Set());
          setCompatDismissedProto(0);
          connectEvents();
          try {
            await loadBots();
          } catch {
          } finally {
            setLoginPendingBots(false);
          }
          void refreshNodes();
          void refreshTakeovers();
          void refreshActiveDesktopTarget();
          void refreshApprovals();
          void refreshQuestions();
          void refreshSecrets();
          void refreshUpdateStatus();
          loadSettings()
            .then((s) => maybeAutoOpenUnbox(s))
            .catch(() => {});
        }}
      />
      <LanJoinApprovalModal
        request={lanJoinRequests[0] || null}
        lang={lang}
        onResolved={(id) => setLanJoinRequests((prev) => prev.filter((r) => r.id !== id))}
        onToast={showToast}
      />
      <IntranetDevicePickerModal
        request={intranetPickReq}
        lang={lang}
        onClose={() => setIntranetPickReq(null)}
        onSelect={(svc, req) => {
          setIntranetPickReq(null);
          setDeskChatOpen(window.innerWidth > 820);
          openStageWithTab(
            req.botId,
            createBrowserTab(
              {
                target: svc.target,
                port: req.port,
                deviceName: svc.deviceName,
                title: svc.title,
                path: req.path,
                botId: req.botId,
              },
              t
            ),
            false
          );
        }}
      />
    </>
  );
}
