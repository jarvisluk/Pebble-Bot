import '../styles/features/panel-settings.css';
import '../styles/features/stage-shell.css';
import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  BotDetail,
  BotPermissionModeValue,
  BotStatus,
  BotTask,
  BotUpdate,
  ConfirmOptions,
  DesktopTarget,
  NodeInfo,
  PinnedArtifact,
  ProjectSummary,
  ResolvedLang,
  ResolvedUIMode,
  RoutineItem,
  SettingsData,
  SettingsTab,
  VaultItemSummary,
} from '../types';
import { api } from '../lib/api';
import { fetchPinnedArtifacts } from '../lib/apiStage';
import { fetchProjects } from '../lib/apiProjects';
import { fetchVaultItems } from '../lib/apiVault';
import { updateBot } from '../lib/apiExtra';
import {
  clampBotPermissionModeSelection,
  ensureThinkingOptionDescriptors,
  formatFollowGlobalSummary,
  formatThinkingLevelLabel,
  harnessSupportsNativeSandbox,
  isThinkingOptionId,
  modelOptionsEqual,
  normalizeModelOptionsMap,
  preserveThinkingOptionForHarness,
  resolveActiveThinkingMatch,
  resolveDefaultModel,
  resolveEffectiveBotHarness,
  resolveEffectiveHarnessDefaultModel,
  resolveExplicitBotHarness,
  resolveExplicitBotPermissionMode,
  resolveGlobalPermissionMode,
  resolveHarnessModelOptions,
  resolveHarnessPermissionModes,
  resolveMatchedOptionChoiceValue,
  resolveModelOptionChoices,
} from '../lib/composerModel';
import {
  DEFAULT_CONTEXT_WINDOW_TOKENS,
  computeCacheThermalState,
  computeContextFillState,
  formatDurationSec,
  formatTokenCount,
  pickLatestSession,
} from '../lib/contextStats';
import { translate } from '../lib/i18n';
import { shallowPropsEqual } from '../lib/reactMemo';
import { buildBotSessionContextPatch } from '../lib/sessionContextPatch';
import { resolveClientUIMode } from '../lib/uiMode';
import { botColor, botThemeVars } from '../lib/theme';
import { BotAppearancePicker } from './BotAppearancePicker';
import { BotAvatar } from './BotAvatar';
import { ModelPickerField } from './ModelPickerField';
import {
  BotAllowedProjectsSection,
  areAllowedProjectsEqual,
  normalizeAllowedProjects,
  type AllowedProjectsMode,
} from './bot-detail/BotAllowedProjectsSection';
import { VaultEnvRefsSection, areEnvRefsEqual, normalizeEnvRefs } from './bot-detail/VaultEnvRefsField';
import {
  BotRuntimeEnvSection,
  areBinsEqual,
  formatBinsCSV,
  normalizeBinList,
  parseBinsCSV,
} from './bot-detail/BotRuntimeEnvSection';
import { BotMemorySection } from './bot-detail/BotMemorySection';
import { BotPinnedArtifactsSection } from './bot-detail/BotPinnedArtifactsSection';
import { BotRoutinesSection } from './bot-detail/BotRoutinesSection';
import { BotTasksSection } from './bot-detail/BotTasksSection';

export type BotInfoSection = 'overview' | 'instructions' | 'routines' | 'memory' | 'model' | 'workspace' | 'advanced';

interface BotInfoViewProps {
  open: boolean;
  detail: BotDetail | null;
  bots: BotStatus[];
  tasks: BotTask[];
  pinnedArtifacts?: PinnedArtifact[];
  nodes: NodeInfo[];
  settings: SettingsData | null;
  resolvedUiMode?: ResolvedUIMode;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  routineRefreshSeq: number;
  lang: ResolvedLang;
  activeSection?: BotInfoSection;
  onSelectSection?: (section: BotInfoSection) => void;
  backLabel?: string;
  canBindDesktop?: boolean;
  canIsolateBrowser?: boolean;
  onBack: () => void;
  onOpenGlobalSettings?: (tab: SettingsTab, sub?: string) => void;
  onDirtyChange?: (dirty: boolean) => void;
  saveRef?: React.MutableRefObject<(() => Promise<boolean>) | null>;
  resetRef?: React.MutableRefObject<(() => void) | null>;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onBotUpdated: (st: BotStatus) => void;
  onBotDeleted: (id: string) => void;
  onReloadBots: () => Promise<void>;
  onLoadModels: (harness: string, force?: boolean) => Promise<unknown>;
  onRefreshDetail: (id: string) => Promise<void>;
  onTasksLoaded: (botId: string, tasks: BotTask[]) => void;
  onArtifactsLoaded?: (botId: string, items: PinnedArtifact[]) => void;
  onOpenArtifact?: (botId: string, path: string, title?: string) => void;
  onUnpinArtifact?: (botId: string, path: string) => Promise<void>;
  onInspectTask: (taskId: string) => void;
  onOpenFiles?: (botId: string) => void;
}

const EMPTY_MODEL_NAMES: Record<string, Record<string, string>> = {};
const EMPTY_ARTIFACTS: PinnedArtifact[] = [];

const BotInfoViewInner: React.FC<BotInfoViewProps> = ({
  open,
  detail,
  bots,
  tasks,
  pinnedArtifacts = EMPTY_ARTIFACTS,
  nodes,
  settings,
  resolvedUiMode,
  models,
  modelNames = EMPTY_MODEL_NAMES,
  routineRefreshSeq,
  lang,
  activeSection,
  onSelectSection,
  backLabel,
  canBindDesktop = true,
  canIsolateBrowser = true,
  onBack,
  onOpenGlobalSettings,
  onDirtyChange,
  saveRef,
  resetRef,
  onToast,
  onConfirm,
  onBotUpdated,
  onBotDeleted,
  onReloadBots,
  onLoadModels,
  onRefreshDetail,
  onTasksLoaded,
  onArtifactsLoaded,
  onOpenArtifact,
  onUnpinArtifact,
  onInspectTask,
  onOpenFiles,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  const [editName, setEditName] = useState('');
  const [editTag, setEditTag] = useState('');
  const [editDesc, setEditDesc] = useState('');
  const [editAvatar, setEditAvatar] = useState('');
  const [editColor, setEditColor] = useState('');
  const [appearanceOpen, setAppearanceOpen] = useState(false);
  const [editPrivate, setEditPrivate] = useState(false);
  const [editHarness, setEditHarness] = useState('');
  const [editModel, setEditModel] = useState('');
  const [editModelOptions, setEditModelOptions] = useState<Record<string, string>>({});
  const [editSubagentHarness, setEditSubagentHarness] = useState('');
  const [editSubagentModel, setEditSubagentModel] = useState('');
  const [editDesktopTarget, setEditDesktopTarget] = useState('');
  const [editProjectTarget, setEditProjectTarget] = useState('');
  const [editBrowserMode, setEditBrowserMode] = useState('');
  const [editPermissionMode, setEditPermissionMode] = useState<BotPermissionModeValue>('');
  const [editWorkspaceSandbox, setEditWorkspaceSandbox] = useState(false);
  const [editCoordCanApprove, setEditCoordCanApprove] = useState<'' | 'true' | 'false'>('');
  const [editRecentMessages, setEditRecentMessages] = useState('');
  const [desktopTargets, setDesktopTargets] = useState<DesktopTarget[]>([]);
  const [botRoutines, setBotRoutines] = useState<RoutineItem[]>([]);
  const [projects, setProjects] = useState<ProjectSummary[]>([]);
  const [editProjectsMode, setEditProjectsMode] = useState<AllowedProjectsMode>('all');
  const [editAllowedProjects, setEditAllowedProjects] = useState<string[]>([]);
  const [vaultItems, setVaultItems] = useState<VaultItemSummary[]>([]);
  const [editEnvRefs, setEditEnvRefs] = useState<string[]>([]);
  const [editRequiresBins, setEditRequiresBins] = useState('');
  const [editSetupCommand, setEditSetupCommand] = useState('');
  const [editInst, setEditInst] = useState('');
  const [editErr, setEditErr] = useState('');
  const [editSaving, setEditSaving] = useState(false);
  const [localSection, setLocalSection] = useState<BotInfoSection>('overview');
  const [nowMs, setNowMs] = useState(() => Date.now());
  const currentSection = activeSection ?? localSection;
  const handleSelectSection = useCallback(
    (sec: BotInfoSection) => {
      if (onSelectSection) onSelectSection(sec);
      else setLocalSection(sec);
    },
    [onSelectSection]
  );

  const liveBot = useMemo(
    () => (detail ? bots.find((b) => b.id === detail.id) : undefined),
    [detail?.id, bots]
  );
  const botSC = detail?.sessionContext ?? liveBot?.sessionContext;
  const effectiveUiMode = resolvedUiMode ?? (settings ? resolveClientUIMode(settings) : undefined);
  const showContextCache = !effectiveUiMode || Boolean(effectiveUiMode.chatFlags?.contextCache ?? effectiveUiMode.categories.usageCost);
  const fallbackTtlSec =
    botSC?.fallbackTtlSec && botSC.fallbackTtlSec > 0
      ? botSC.fallbackTtlSec
      : settings?.sessionContext?.fallbackTtlSec || 300;
  const effectiveContextWindow =
    botSC?.contextWindowTokens && botSC.contextWindowTokens > 0
      ? botSC.contextWindowTokens
      : settings?.sessionContext?.contextWindowTokens || DEFAULT_CONTEXT_WINDOW_TOKENS;
  const liveSession = pickLatestSession(liveBot?.session, detail?.session);
  const fill = useMemo(
    () => (open ? computeContextFillState(liveSession, effectiveContextWindow) : null),
    [open, liveSession, effectiveContextWindow]
  );
  const hasDetailThermal = open && showContextCache && Boolean(fill);

  useEffect(() => {
    if (!hasDetailThermal) return;
    setNowMs(Date.now());
    const tick = () => {
      if (!document.hidden) setNowMs(Date.now());
    };
    const id = window.setInterval(tick, 15000);
    document.addEventListener('visibilitychange', tick);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', tick);
    };
  }, [hasDetailThermal, detail?.id, liveSession?.lastCacheTouchAt, liveSession?.lastContextTokens]);

  const thermal = useMemo(
    () => (hasDetailThermal ? computeCacheThermalState(liveSession, fallbackTtlSec, nowMs) : null),
    [hasDetailThermal, liveSession, fallbackTtlSec, nowMs]
  );

  useEffect(() => {
    if (!open || !detail) return;
    let alive = true;
    setAppearanceOpen(false);
    void api<{ targets?: DesktopTarget[] }>('/api/desktop/targets')
      .then((d) => { if (alive) setDesktopTargets(d.targets || []); })
      .catch(() => {});
    void fetchProjects()
      .then((list) => { if (alive) setProjects(list); })
      .catch(() => {});
    void fetchVaultItems('system_key')
      .then((list) => { if (alive) setVaultItems(list); })
      .catch(() => {});
    if (detail.harness) void onLoadModels(detail.harness);
    if (detail.subagentHarness) void onLoadModels(detail.subagentHarness);
    return () => {
      alive = false;
    };
  }, [open, detail?.id, detail?.harness, detail?.subagentHarness, onLoadModels]);

  useEffect(() => {
    if (!open || !detail) return;
    let alive = true;
    void api<{ routines?: RoutineItem[] }>(`/api/bots/${encodeURIComponent(detail.id)}/routines`)
      .then((d) => {
        if (alive) setBotRoutines(d.routines || []);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [open, detail?.id, routineRefreshSeq]);

  useEffect(() => {
    if (!open || !detail?.id || !onArtifactsLoaded) return;
    let alive = true;
    void fetchPinnedArtifacts(detail.id)
      .then((list) => {
        if (alive) onArtifactsLoaded(detail.id, list);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [open, detail?.id, onArtifactsLoaded]);

  const featuredRoutine: RoutineItem | null = React.useMemo(() => {
    if (botRoutines.length === 0) return null;
    const running = botRoutines.find((r) => r.running);
    if (running) return running;
    const errItem = botRoutines.find((r) => r.enabled !== false && r.hasActiveError);
    if (errItem) return errItem;
    let latest: RoutineItem | null = null;
    let latestStamp = '';
    for (const r of botRoutines) {
      const stamp = r.lastRun?.finishedAt || r.lastRun?.startedAt || '';
      if (stamp && stamp > latestStamp) {
        latestStamp = stamp;
        latest = r;
      }
    }
    if (latest) return latest;
    return botRoutines.find((r) => r.enabled !== false) || botRoutines[0];
  }, [botRoutines]);

  const origAllowedProjects = useMemo(
    () => normalizeAllowedProjects(detail?.allowedProjects),
    [detail?.allowedProjects]
  );
  const origEnvRefs = useMemo(
    () => normalizeEnvRefs(detail?.envRefs),
    [detail?.envRefs]
  );
  const origRequiresBins = useMemo(
    () => normalizeBinList(detail?.requiresBins),
    [detail?.requiresBins]
  );
  const origModelOptions = useMemo(
    () => normalizeModelOptionsMap(detail?.modelOptions),
    [detail?.modelOptions]
  );
  const origAllowedProjectsKey = useMemo(() => origAllowedProjects.join('\u0000'), [origAllowedProjects]);
  const origEnvRefsKey = useMemo(() => origEnvRefs.join('\u0000'), [origEnvRefs]);
  const origRequiresBinsKey = useMemo(() => origRequiresBins.join('\u0000'), [origRequiresBins]);
  const origModelOptionsKey = useMemo(() => JSON.stringify(origModelOptions), [origModelOptions]);

  const syncFromDetail = useCallback(() => {
    if (!detail) return;
    setEditName(detail.name || '');
    setEditTag(detail.tag || '');
    setEditDesc(detail.description || '');
    setEditAvatar(detail.avatar || '');
    setEditColor(detail.color || '');
    setEditPrivate(Boolean(detail.privateSessions));
    setEditHarness(resolveExplicitBotHarness(detail));
    setEditModel((detail.modelInherited ? '' : detail.model || '').trim());
    setEditModelOptions(normalizeModelOptionsMap(detail.modelOptions));
    setEditSubagentHarness((detail.subagentHarness || '').trim());
    setEditSubagentModel((detail.subagentModel || '').trim());
    setEditDesktopTarget(detail.desktopTarget || '');
    setEditProjectTarget(detail.projectTarget || '');
    setEditBrowserMode(detail.browserMode || '');
    setEditPermissionMode(resolveExplicitBotPermissionMode(detail));
    setEditWorkspaceSandbox(Boolean(detail.workspaceSandbox));
    setEditCoordCanApprove(
      typeof detail.coordinatorCanApprove === 'boolean'
        ? detail.coordinatorCanApprove
          ? 'true'
          : 'false'
        : ''
    );
    setEditRecentMessages(
      typeof detail.sessionContext?.recentMessages === 'number'
        ? String(detail.sessionContext.recentMessages)
        : ''
    );
    const origAllowed = normalizeAllowedProjects(detail.allowedProjects);
    setEditAllowedProjects(origAllowed);
    setEditProjectsMode(origAllowed.length > 0 ? 'selected' : 'all');
    setEditEnvRefs(normalizeEnvRefs(detail.envRefs));
    setEditRequiresBins(formatBinsCSV(detail.requiresBins));
    setEditSetupCommand(detail.setupCommand || '');
    setEditInst(detail.instructions || '');
    setEditErr('');
  }, [
    detail,
    settings?.defaultHarness,
    origAllowedProjectsKey,
    origEnvRefsKey,
    origRequiresBinsKey,
  ]);

  useEffect(() => {
    if (!open || !detail) return;
    syncFromDetail();
  }, [
    open,
    detail?.id,
    detail?.name,
    detail?.tag,
    detail?.description,
    detail?.avatar,
    detail?.color,
    detail?.privateSessions,
    detail?.harness,
    detail?.harnessInherited,
    detail?.model,
    origModelOptionsKey,
    detail?.subagentHarness,
    detail?.subagentModel,
    detail?.modelInherited,
    detail?.desktopTarget,
    detail?.projectTarget,
    detail?.browserMode,
    detail?.permissionMode,
    detail?.permissionModeInherited,
    detail?.workspaceSandbox,
    detail?.coordinatorCanApprove,
    detail?.sessionContext?.recentMessages,
    origAllowedProjectsKey,
    origEnvRefsKey,
    origRequiresBinsKey,
    detail?.setupCommand,
    detail?.instructions,
    syncFromDetail,
  ]);

  const botAccentStyle: React.CSSProperties | undefined = useMemo(
    () => (detail ? botThemeVars(botColor(detail.id, bots, editColor)) : undefined),
    [detail?.id, bots, editColor]
  );

  const origModel = detail ? (detail.modelInherited ? '' : detail.model || '').trim() : '';
  const origHarness = resolveExplicitBotHarness(detail);
  const effectiveEditHarness =
    editHarness || (settings?.defaultHarness || '').trim() || resolveEffectiveBotHarness(detail, settings) || 'opencode';
  const origEffectiveHarness = resolveEffectiveBotHarness(detail, settings) || 'opencode';
  const effectiveModelOptions = useMemo(
    () => normalizeModelOptionsMap(editModelOptions),
    [editModelOptions]
  );
  const modelOptionsChanged = useMemo(
    () => !modelOptionsEqual(origModelOptions, effectiveModelOptions),
    [origModelOptions, effectiveModelOptions]
  );
  const origSubagentHarness = (detail?.subagentHarness || '').trim();
  const origSubagentModel = (detail?.subagentModel || '').trim();
  const origPermissionMode = resolveExplicitBotPermissionMode(detail);
  const origCoordCanApprove: '' | 'true' | 'false' =
    typeof detail?.coordinatorCanApprove === 'boolean'
      ? detail.coordinatorCanApprove
        ? 'true'
        : 'false'
      : '';
  const harnessesLoaded = Boolean(settings?.harnesses?.length);
  const sandboxSupported = harnessesLoaded
    ? harnessSupportsNativeSandbox(effectiveEditHarness, settings?.harnesses)
    : effectiveEditHarness === origEffectiveHarness && Boolean(detail?.workspaceSandbox);
  const effectiveWorkspaceSandbox = sandboxSupported && editWorkspaceSandbox;
  const origRecentMessages =
    typeof detail?.sessionContext?.recentMessages === 'number'
      ? String(detail.sessionContext.recentMessages)
      : '';
  const effectiveAllowedProjects = useMemo(
    () => (editProjectsMode === 'selected' ? normalizeAllowedProjects(editAllowedProjects) : []),
    [editProjectsMode, editAllowedProjects]
  );
  const allowedProjectsChanged = useMemo(
    () => !areAllowedProjectsEqual(origAllowedProjects, effectiveAllowedProjects),
    [origAllowedProjects, effectiveAllowedProjects]
  );
  const effectiveEnvRefs = useMemo(() => normalizeEnvRefs(editEnvRefs), [editEnvRefs]);
  const envRefsChanged = useMemo(
    () => !areEnvRefsEqual(origEnvRefs, effectiveEnvRefs),
    [origEnvRefs, effectiveEnvRefs]
  );
  const effectiveRequiresBins = useMemo(() => parseBinsCSV(editRequiresBins), [editRequiresBins]);
  const requiresBinsChanged = useMemo(
    () => !areBinsEqual(origRequiresBins, effectiveRequiresBins),
    [origRequiresBins, effectiveRequiresBins]
  );
  const setupCommandChanged = editSetupCommand.trim() !== (detail?.setupCommand || '').trim();

  const isDirty = Boolean(
    open &&
      detail &&
      (editName !== (detail.name || '') ||
        editTag !== (detail.tag || '') ||
        editDesc !== (detail.description || '') ||
        editAvatar !== (detail.avatar || '') ||
        editColor !== (detail.color || '') ||
        editPrivate !== Boolean(detail.privateSessions) ||
        editHarness !== origHarness ||
        editModel.trim() !== origModel ||
        modelOptionsChanged ||
        editSubagentHarness.trim() !== origSubagentHarness ||
        editSubagentModel.trim() !== origSubagentModel ||
        (canBindDesktop && editDesktopTarget !== (detail.desktopTarget || '')) ||
        editProjectTarget !== (detail.projectTarget || '') ||
        (canIsolateBrowser && editBrowserMode !== (detail.browserMode || '')) ||
        editPermissionMode !== origPermissionMode ||
        effectiveWorkspaceSandbox !== Boolean(detail.workspaceSandbox) ||
        editCoordCanApprove !== origCoordCanApprove ||
        editRecentMessages.trim() !== origRecentMessages ||
        allowedProjectsChanged ||
        envRefsChanged ||
        requiresBinsChanged ||
        setupCommandChanged ||
        editInst !== (detail.instructions || ''))
  );

  useEffect(() => {
    onDirtyChange?.(isDirty);
  }, [isDirty, onDirtyChange]);

  const saveEdit = useCallback(async (): Promise<boolean> => {
    if (!detail) return true;
    const name = editName.trim();
    if (!name) {
      setEditErr(t('nameRequired'));
      handleSelectSection('overview');
      return false;
    }
    const rawRecent = editRecentMessages.trim();
    const recentChanged = rawRecent !== origRecentMessages;
    let parsedRecent: number | null = null;
    if (recentChanged && rawRecent !== '') {
      const n = Number.parseInt(rawRecent, 10);
      if (!Number.isFinite(n) || n < 0 || n > 100) {
        setEditErr(t('sessionContextRecentRangeErr'));
        handleSelectSection('advanced');
        return false;
      }
      parsedRecent = n;
    }
    setEditSaving(true);
    setEditErr('');
    try {
      const body: BotUpdate = {
        name,
        tag: editTag.trim(),
        description: editDesc.trim(),
        avatar: editAvatar,
        color: editColor,
        subagentHarness: editSubagentHarness.trim(),
        subagentModel: editSubagentModel.trim(),
        instructions: editInst,
        privateSessions: editPrivate,
      };
      if (editHarness !== origHarness) {
        body.harness = editHarness;
      }
      if (editModel.trim() !== origModel || (editHarness !== origHarness && editModel.trim() === '')) {
        body.model = editModel.trim();
      }
      if (modelOptionsChanged || editHarness !== origHarness) {
        body.modelOptions = effectiveModelOptions;
      }
      if (canBindDesktop) body.desktopTarget = editDesktopTarget;
      body.projectTarget = editProjectTarget;
      if (canIsolateBrowser) body.browserMode = editBrowserMode;
      const supportedModes = resolveHarnessPermissionModes(effectiveEditHarness, settings?.harnesses);
      const nextPerm = clampBotPermissionModeSelection(editPermissionMode, supportedModes);
      if (nextPerm !== origPermissionMode || editHarness !== origHarness) {
        body.permissionMode = nextPerm;
      }
      if (effectiveWorkspaceSandbox !== Boolean(detail.workspaceSandbox) || editHarness !== origHarness) {
        body.workspaceSandbox = effectiveWorkspaceSandbox;
      }
      if (editCoordCanApprove !== origCoordCanApprove) {
        if (editCoordCanApprove === '') {
          body.clearCoordinatorCanApprove = true;
        } else {
          body.coordinatorCanApprove = editCoordCanApprove === 'true';
        }
      }
      if (allowedProjectsChanged) body.allowedProjects = effectiveAllowedProjects;
      if (envRefsChanged) body.envRefs = effectiveEnvRefs;
      if (requiresBinsChanged) body.requiresBins = effectiveRequiresBins;
      if (setupCommandChanged) body.setupCommand = editSetupCommand.trim();
      if (recentChanged) {
        const scPatch = buildBotSessionContextPatch(detail.sessionContext, rawRecent === '' ? null : parsedRecent);
        if (scPatch.clearSessionContext) {
          body.clearSessionContext = true;
        } else if (scPatch.sessionContext) {
          body.sessionContext = scPatch.sessionContext;
        }
      }
      const st = await updateBot(detail.id, body);
      onBotUpdated(st);
      await onRefreshDetail(detail.id);
      onToast(t('saved'));
      return true;
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') setEditErr(err.message);
      return false;
    } finally {
      setEditSaving(false);
    }
  }, [
    detail,
    editName,
    editTag,
    editDesc,
    editAvatar,
    editColor,
    editHarness,
    origHarness,
    effectiveEditHarness,
    editModel,
    origModel,
    modelOptionsChanged,
    effectiveModelOptions,
    editSubagentHarness,
    editSubagentModel,
    editInst,
    editPrivate,
    canBindDesktop,
    editDesktopTarget,
    editProjectTarget,
    canIsolateBrowser,
    editBrowserMode,
    settings?.harnesses,
    editPermissionMode,
    origPermissionMode,
    effectiveWorkspaceSandbox,
    editCoordCanApprove,
    origCoordCanApprove,
    allowedProjectsChanged,
    effectiveAllowedProjects,
    envRefsChanged,
    effectiveEnvRefs,
    requiresBinsChanged,
    effectiveRequiresBins,
    setupCommandChanged,
    editSetupCommand,
    editRecentMessages,
    origRecentMessages,
    onBotUpdated,
    onRefreshDetail,
    onToast,
    handleSelectSection,
    t,
  ]);

  useEffect(() => {
    if (saveRef) saveRef.current = saveEdit;
    if (resetRef) resetRef.current = syncFromDetail;
    return () => {
      if (saveRef) saveRef.current = null;
      if (resetRef) resetRef.current = null;
    };
  }, [saveEdit, syncFromDetail, saveRef, resetRef]);

  const handleChangeHarnessModel = useCallback(
    (nextH: string, nextM: string) => {
      const harnessChanged = nextH !== editHarness;
      setEditHarness(nextH);
      setEditModel(nextM);
      if (harnessChanged) {
        const resolvedNextH = nextH || (settings?.defaultHarness || '').trim() || origEffectiveHarness;
        const nextSupported = resolveHarnessPermissionModes(resolvedNextH, settings?.harnesses);
        const nextMode = clampBotPermissionModeSelection(editPermissionMode, nextSupported);
        if (nextMode !== editPermissionMode) setEditPermissionMode(nextMode);
        if (!harnessSupportsNativeSandbox(resolvedNextH, settings?.harnesses) && editWorkspaceSandbox) {
          setEditWorkspaceSandbox(false);
        }
        setEditModelOptions((prev) => preserveThinkingOptionForHarness(prev, resolvedNextH, settings?.harnesses));
        if (resolvedNextH) void onLoadModels(resolvedNextH);
      }
    },
    [editHarness, editPermissionMode, editWorkspaceSandbox, origEffectiveHarness, settings?.defaultHarness, settings?.harnesses, onLoadModels]
  );

  const globalFollowSummary = useMemo(
    () => formatFollowGlobalSummary(settings, models, modelNames, t),
    [settings, models, modelNames, t]
  );

  const projOpts = useMemo(() => {
    const seenProj = new Set<string>(['']);
    const opts: Array<{ value: string; label: string }> = [{ value: '', label: t('botProjectTargetNone') }];
    for (const proj of projects) {
      const pid = proj.config.id;
      const pname = proj.config.name || pid;
      if (!seenProj.has(pid)) {
        seenProj.add(pid);
        opts.push({ value: pid, label: pname });
      }
      for (const m of proj.mounts || []) {
        const val = `${pid}@${m.nodeId}`;
        if (!seenProj.has(val)) {
          seenProj.add(val);
          opts.push({ value: val, label: `${pname} @ ${m.nodeName || m.nodeId}` });
        }
      }
    }
    if (editProjectTarget && !seenProj.has(editProjectTarget)) {
      opts.push({ value: editProjectTarget, label: t('botProjectTargetMissing', { target: editProjectTarget }) });
    }
    return opts;
  }, [projects, editProjectTarget, t]);

  const screenOpts = useMemo(() => {
    const seenDeskOpts = new Set<string>(['']);
    const opts: Array<{ value: string; label: string }> = [
      { value: '', label: t('deskBindDefault') },
    ];
    for (const tr of desktopTargets) {
      const rawName = (tr.name || '').trim();
      const label = rawName && rawName !== 'This Device' ? rawName : tr.hostId || tr.id.replace(/^host:/, '');
      if (!seenDeskOpts.has(tr.id)) {
        seenDeskOpts.add(tr.id);
        opts.push({ value: tr.id, label });
      }
      if (detail && !tr.virtual && tr.virtualSupported) {
        const rvId = tr.id === 'local' ? `virtual:${detail.id}` : `${tr.id}:virtual:${detail.id}`;
        if (!seenDeskOpts.has(rvId)) {
          seenDeskOpts.add(rvId);
          opts.push({ value: rvId, label: t('deskBindRemoteVirtual', { name: label }) });
        }
      }
    }
    if (editDesktopTarget && !seenDeskOpts.has(editDesktopTarget)) {
      opts.push({ value: editDesktopTarget, label: t('deskBindOfflineTag', { id: editDesktopTarget }) });
    }
    return opts;
  }, [desktopTargets, detail?.id, editDesktopTarget, t]);

  if (!open) return null;

  const perHarnessDef = settings?.defaultModels?.[effectiveEditHarness]?.trim() || '';
  const resolvedDefModel =
    perHarnessDef ||
    resolveDefaultModel((settings?.defaultModel || '').trim(), effectiveEditHarness, settings?.defaultHarness || '');

  const supportedModes = resolveHarnessPermissionModes(effectiveEditHarness, settings?.harnesses);
  const selectedPermMode = clampBotPermissionModeSelection(editPermissionMode, supportedModes);
  const isPermModeInherited = selectedPermMode === '';
  const globalPermMode = resolveGlobalPermissionMode(settings, supportedModes, detail?.permissionMode);
  const activePermMode = selectedPermMode || globalPermMode;

  const isModelInherited = editModel.trim() === '';
  const navItems: Array<{ id: BotInfoSection; label: string; icon: React.ReactNode }> = [
    {
      id: 'overview',
      label: t('botNavOverview'),
      icon: (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
          <circle cx="12" cy="8" r="4" />
          <path d="M5 20a7 7 0 0 1 14 0" />
        </svg>
      ),
    },
    {
      id: 'instructions',
      label: t('botNavInstructions'),
      icon: (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
          <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
          <path d="M14 2v6h6M8 13h8M8 17h5" />
        </svg>
      ),
    },
    {
      id: 'routines',
      label: t('tabRoutines'),
      icon: (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
          <circle cx="12" cy="12" r="9" />
          <path d="M12 7v5l3 2" />
        </svg>
      ),
    },
    {
      id: 'memory',
      label: t('tabMemory'),
      icon: (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
          <path d="M9.5 2A2.5 2.5 0 0 1 12 4.5v15a2.5 2.5 0 0 1-4.96.44 2.5 2.5 0 0 1-2.96-3.08 3 3 0 0 1-.34-5.58 2.5 2.5 0 0 1 1.32-4.24 2.5 2.5 0 0 1 4.44-2.54Z" />
          <path d="M14.5 2A2.5 2.5 0 0 0 12 4.5v15a2.5 2.5 0 0 0 4.96.44 2.5 2.5 0 0 0 2.96-3.08 3 3 0 0 0 .34-5.58 2.5 2.5 0 0 0-1.32-4.24 2.5 2.5 0 0 0-4.44-2.54Z" />
        </svg>
      ),
    },
    {
      id: 'model',
      label: t('botNavModel'),
      icon: (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
          <path d="M12 2 2 7l10 5 10-5-10-5z" />
          <path d="m2 12 10 5 10-5" />
          <path d="m2 17 10 5 10-5" />
        </svg>
      ),
    },
    {
      id: 'workspace',
      label: t('botNavWorkspace'),
      icon: (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
          <rect x="2" y="4" width="20" height="14" rx="2.5" />
          <path d="M8 21h8M12 18v3" />
        </svg>
      ),
    },
    {
      id: 'advanced',
      label: t('botNavAdvanced'),
      icon: (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
          <path d="M4 7h16M4 17h16M9 5v4M15 15v4" />
        </svg>
      ),
    },
  ];
  const backTitle = backLabel || t('backToChat');

  return (
    <div id="botInfoView" className="main-pane bot-info-page" data-bot-scope={botAccentStyle ? '' : undefined} style={botAccentStyle}>
      <div className="bot-info-hd">
        <button
          type="button"
          id="botInfoBackBtn"
          className="ghost"
          aria-label={backTitle}
          title={backTitle}
          onClick={onBack}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <path d="M15 18l-6-6 6-6" />
          </svg>
        </button>
        <div className="bot-info-hd-who">
          {detail && <BotAvatar id={detail.id} bots={bots} avatar={editAvatar} color={editColor} />}
          <h1>{editName.trim() || detail?.name || t('botFullInfo')}</h1>
          {editTag.trim() && <span className="bot-tag">{editTag.trim()}</span>}
        </div>
        <div className="hd-acts">
          {isDirty && (
            <button
              type="button"
              id="peSave"
              className="btn go set-save"
              disabled={editSaving}
              onClick={() => void saveEdit()}
            >
              {t('save')}
            </button>
          )}
        </div>
      </div>

      <div className="bot-info-shell">
        <nav className="bot-info-nav" role="tablist" aria-label={t('botFullInfo')}>
          {navItems.map((item) => (
            <button
              key={item.id}
              type="button"
              role="tab"
              aria-selected={currentSection === item.id}
              data-bsec={item.id}
              className={`bot-info-nav-item${currentSection === item.id ? ' on' : ''}`}
              onClick={() => handleSelectSection(item.id)}
            >
              {item.icon}
              <span>{item.label}</span>
            </button>
          ))}
        </nav>

        <div className={`bot-info-scroll${currentSection === 'instructions' ? ' is-full-editor' : ''}`}>
          {detail && (
            <div className={`set-body bot-info-body${currentSection === 'instructions' ? ' is-full-editor' : ''}`}>
              {editErr && (
                <div id="peErr" className="msg-err">
                  {editErr}
                </div>
              )}

              {/* 1. Overview: Identity, Appearance, Turns, Cost, Context + Cache TTL */}
              <div className="bot-info-pane" role="tabpanel" hidden={currentSection !== 'overview'}>
                <section className="set-group">
                  <div className="set-group-hd">
                    <h2>{t('botSecIdentity')}</h2>
                  </div>
                  <div className="set-card">
                    <div className="p-hero bot-info-hero">
                      <button
                        type="button"
                        id="pAv"
                        className="p-av-btn"
                        aria-label={t('appearance')}
                        aria-expanded={appearanceOpen}
                        onClick={() => setAppearanceOpen((v) => !v)}
                      >
                        <BotAvatar id={detail.id} bots={bots} avatar={editAvatar} color={editColor} />
                      </button>
                      <button
                        type="button"
                        id="pAppearToggle"
                        className={`mp mb-6${appearanceOpen ? ' go' : ''}`}
                        onClick={() => setAppearanceOpen((v) => !v)}
                      >
                        {t('appearance')}
                      </button>
                      {appearanceOpen && (
                        <BotAppearancePicker
                          botId={detail.id}
                          bots={bots}
                          avatar={editAvatar}
                          color={editColor}
                          lang={lang}
                          onAvatarChange={setEditAvatar}
                          onColorChange={setEditColor}
                        />
                      )}
                      <input
                        id="pName"
                        className="p-hero-name"
                        value={editName}
                        onChange={(e) => setEditName(e.target.value)}
                        aria-label={t('name')}
                      />
                      <input
                        id="pTag"
                        className="p-hero-tag"
                        value={editTag}
                        maxLength={16}
                        placeholder={t('botTagPh')}
                        onChange={(e) => setEditTag(e.target.value.replace(/[\r\n\t]+/g, ' '))}
                        aria-label={t('botTag')}
                      />
                      <input
                        id="pDesc"
                        className="p-hero-desc"
                        value={editDesc}
                        placeholder={t('descPh')}
                        onChange={(e) => setEditDesc(e.target.value)}
                        aria-label={t('descOptional')}
                      />
                      <button
                        type="button"
                        className={`mp mt-6${featuredRoutine?.hasActiveError ? ' bad' : ''}`}
                        onClick={() => handleSelectSection('routines')}
                      >
                        {featuredRoutine
                          ? `${featuredRoutine.name || featuredRoutine.id} · ${
                              featuredRoutine.running
                                ? t('rtStatusRunning')
                                : featuredRoutine.hasActiveError
                                  ? t('rtStatusError')
                                  : featuredRoutine.enabled === false
                                    ? t('rtDisabled')
                                    : featuredRoutine.lastRun?.status === 'ok'
                                      ? t('rtStatusOk')
                                      : featuredRoutine.lastRun?.status === 'silent'
                                        ? t('rtStatusSilent')
                                        : t('rtFilterEnabled')
                            }`
                          : `${t('tabRoutines')} · ${t('rtEmpty')}`}
                      </button>
                    </div>

                    <div className="stats">
                      <div className="stat">
                        <b id="pTurns">{detail.session?.turnCount || 0}</b>
                        <span>{t('statTurns')}</span>
                      </div>
                      <div className="stat">
                        <b id="pCost">${(detail.session?.totalCostUsd || 0).toFixed(2)}</b>
                        <span>{t('statCost')}</span>
                      </div>
                      <div className="stat">
                        <b id="pState">
                          {liveBot?.compacting || detail.compacting
                            ? t('compacting')
                            : liveBot?.busy || detail.busy
                              ? t('busy')
                              : t('idle')}
                        </b>
                        <span>{t('statState')}</span>
                      </div>
                    </div>

                    {fill && (
                      <div id="pContextRow" className="p-ctx-block">
                        <div className="p-ctx-top">
                          <span className="p-ctx-lbl">{t('ctxUsageLabel')}</span>
                          <div className="p-ctx-val">
                            <span className={`p-ctx-tokens p-ctx-lvl-${fill.level}`}>
                              {formatTokenCount(fill.usedTokens)} / {formatTokenCount(fill.windowTokens)} · {fill.pct}%
                            </span>
                            {thermal && (
                              <span
                                className={`ctx-pill ${thermal.isHot ? 'hot' : 'cold'}`}
                                title={
                                  thermal.isHot
                                    ? t('ctxThermalHotTitle', {
                                        tokens: formatTokenCount(thermal.contextTokens),
                                        rem: formatDurationSec(thermal.remainingSec),
                                        ttl: formatDurationSec(thermal.ttlSec),
                                      })
                                    : t('ctxThermalColdTitle', {
                                        tokens: formatTokenCount(thermal.contextTokens),
                                        ttl: formatDurationSec(thermal.ttlSec),
                                      })
                                }
                              >
                                <span className="ctx-pill-dot" aria-hidden="true" />
                                <span>
                                  {thermal.isHot
                                    ? t('ctxCacheHotRemaining', { rem: formatDurationSec(thermal.remainingSec) })
                                    : t('ctxCacheColdLabel')}
                                </span>
                              </span>
                            )}
                          </div>
                        </div>
                        <div
                          className="p-ctx-bar"
                          role="progressbar"
                          aria-valuenow={fill.pct}
                          aria-valuemin={0}
                          aria-valuemax={100}
                          aria-label={t('ctxUsageLabel')}
                        >
                          <div
                            className={`p-ctx-bar-fill lvl-${fill.level}`}
                            style={{ width: `${Math.round(fill.fillRatio * 100)}%` }}
                          />
                        </div>
                      </div>
                    )}
                  </div>
                </section>

                {pinnedArtifacts.length > 0 && onOpenArtifact && onUnpinArtifact && (
                  <section className="set-group">
                    <div className="set-card bot-info-section-card">
                      <BotPinnedArtifactsSection
                        open={open}
                        botId={detail.id}
                        artifacts={pinnedArtifacts}
                        lang={lang}
                        listId="botInfoPinnedArtifacts"
                        onOpenArtifact={onOpenArtifact}
                        onUnpinArtifact={onUnpinArtifact}
                      />
                    </div>
                  </section>
                )}

                <section className="set-group">
                  <div className="set-card bot-info-section-card">
                    <BotTasksSection
                      open={open}
                      detail={detail}
                      tasks={tasks}
                      nodes={nodes}
                      lang={lang}
                      onTasksLoaded={onTasksLoaded}
                      onInspectTask={onInspectTask}
                    />
                  </div>
                </section>
              </div>

              {/* 2. Instructions: Full-height AGENTS.md editor */}
              <div
                className="bot-info-pane bot-info-pane-instructions"
                role="tabpanel"
                hidden={currentSection !== 'instructions'}
              >
                <section className="set-group bot-info-inst-group">
                  <div className="set-group-hd">
                    <h2>{t('botSecInstructions')}</h2>
                  </div>
                  <div className="set-card bot-info-inst-card">
                    <textarea
                      id="pInst"
                      className="agents p-agents-in bot-info-inst-editor"
                      rows={16}
                      spellCheck={false}
                      placeholder={t('agentsPh')}
                      value={editInst}
                      onChange={(e) => setEditInst(e.target.value)}
                      aria-label={t('botSecInstructions')}
                    />
                  </div>
                </section>
              </div>

              {/* 3. Routines */}
              <div className="bot-info-pane" role="tabpanel" hidden={currentSection !== 'routines'}>
                <section className="set-group">
                  <div className="set-card bot-info-section-card">
                    <BotRoutinesSection
                      open={open}
                      botId={detail.id}
                      botHarness={liveBot?.harness || detail.harness || ''}
                      botModel={liveBot?.model || detail.model || ''}
                      settings={settings}
                      models={models}
                      modelNames={modelNames}
                      routineRefreshSeq={routineRefreshSeq}
                      lang={lang}
                      onToast={onToast}
                      onConfirm={onConfirm}
                      onLoadModels={onLoadModels}
                      onInspectTask={onInspectTask}
                    />
                  </div>
                </section>
              </div>

              {/* 4. Memory */}
              <div className="bot-info-pane" role="tabpanel" hidden={currentSection !== 'memory'}>
                <section className="set-group">
                  <div className="set-card bot-info-section-card">
                    <BotMemorySection open={open} botId={detail.id} lang={lang} onToast={onToast} />
                  </div>
                </section>
              </div>

              {/* 5. Model & Policy */}
              <div className="bot-info-pane" role="tabpanel" hidden={currentSection !== 'model'}>
                <section className="set-group">
                  <div className="set-group-hd">
                    <h2>{t('botSecModelPolicy')}</h2>
                    {onOpenGlobalSettings && (
                      <button
                        type="button"
                        className="bot-global-link"
                        onClick={() => onOpenGlobalSettings('models')}
                      >
                        <span>{t('botOpenGlobalModels')}</span>
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                          <path d="m9 18 6-6-6-6" />
                        </svg>
                      </button>
                    )}
                  </div>
                  <div className="set-card">
                    <div className="fld">
                      <div className="bot-fld-hd">
                        <label htmlFor="peModel">{t('model')}</label>
                        {!editHarness && isModelInherited ? (
                          <span className="bot-inherited-pill">
                            {globalFollowSummary
                              ? t('followGlobalCurrent', { current: globalFollowSummary })
                              : t('followGlobalDefault')}
                          </span>
                        ) : isModelInherited ? (
                          <span className="bot-inherited-pill">{t('botCustomHarnessOverride')}</span>
                        ) : null}
                      </div>
                      <ModelPickerField
                        id="peModel"
                        title={t('model')}
                        value={editModel}
                        onChange={setEditModel}
                        onChangeHarnessModel={handleChangeHarnessModel}
                        harness={editHarness}
                        harnesses={settings?.harnesses}
                        settings={settings}
                        models={models}
                        modelNames={modelNames}
                        lang={lang}
                        placeholder={t('inheritGlobalPh')}
                        resolvedDefaultModel={resolvedDefModel}
                        allowFollowParent
                        followParentLabel={t('followGlobalDefault')}
                        followParentSub={globalFollowSummary}
                        onLoadModels={onLoadModels}
                      />
                      {!editHarness && isModelInherited && (
                        <div className="set-card-desc mt-4">{t('followGlobalHarnessModelHint')}</div>
                      )}
                    </div>
                    {(() => {
                      const fallbackDefModel = resolveEffectiveHarnessDefaultModel(
                        effectiveEditHarness,
                        settings,
                        effectiveEditHarness === origEffectiveHarness ? detail.model || '' : ''
                      );
                      const hasSuffixThinking = Boolean(
                        resolveActiveThinkingMatch({
                          draftHarness: effectiveEditHarness,
                          draftModel: editModel,
                          harnesses: settings?.harnesses || [],
                          allowDefault: true,
                          unifiedHarnessMode: true,
                          defaultRowModel: fallbackDefModel,
                          settings,
                          models,
                          modelNames,
                        })
                      );
                      const descriptors = ensureThinkingOptionDescriptors(
                        resolveHarnessModelOptions(effectiveEditHarness, settings?.harnesses)
                      ).filter((opt) => !(hasSuffixThinking && isThinkingOptionId(opt.id)));
                      if (descriptors.length === 0) return null;
                      return descriptors.map((opt) => {
                        const ctrlId = `peModelOpt-${opt.id}`;
                        const keyName = `modelOption_${opt.id}`;
                        const translated = t(keyName);
                        const optLabel =
                          translated !== keyName ? translated : isThinkingOptionId(opt.id) ? t('thinkingLevel') : opt.label || opt.id;
                        if (opt.kind === 'boolean') {
                          const checked = (editModelOptions[opt.id] || '').toLowerCase() === 'true';
                          return (
                            <div key={opt.id} className="stack6">
                              <label className="perm self-start">
                                <input
                                  id={ctrlId}
                                  type="checkbox"
                                  checked={checked}
                                  onChange={(e) =>
                                    setEditModelOptions((prev) => {
                                      const next = { ...prev };
                                      if (e.target.checked) next[opt.id] = 'true';
                                      else delete next[opt.id];
                                      return next;
                                    })
                                  }
                                />
                                <span>{optLabel}</span>
                              </label>
                            </div>
                          );
                        }
                        const rawCurVal = editModelOptions[opt.id] || '';
                        const thinkingOpt = isThinkingOptionId(opt.id);
                        const choices = resolveModelOptionChoices(opt);
                        const curVal = resolveMatchedOptionChoiceValue(rawCurVal, choices, thinkingOpt);
                        const hasCurValInChoices = !curVal || choices.some((c) => c.value === curVal);
                        return (
                          <div key={opt.id} className="fld">
                            <label htmlFor={ctrlId}>{optLabel}</label>
                            <select
                              id={ctrlId}
                              value={curVal}
                              onChange={(e) =>
                                setEditModelOptions((prev) => {
                                  const next = { ...prev };
                                  if (e.target.value) next[opt.id] = e.target.value;
                                  else delete next[opt.id];
                                  return next;
                                })
                              }
                            >
                              <option value="">{t('defaultModelLabel')}</option>
                              {!hasCurValInChoices && (
                                <option value={curVal}>
                                  {thinkingOpt ? formatThinkingLevelLabel(curVal, t) : curVal}
                                </option>
                              )}
                              {choices.map((c) => (
                                <option key={c.value} value={c.value}>
                                  {thinkingOpt ? formatThinkingLevelLabel(c.value, t, c.label) : c.label || c.value}
                                </option>
                              ))}
                            </select>
                          </div>
                        );
                      });
                    })()}
                    <div className="fld">
                      <div className="bot-fld-hd">
                        <label htmlFor="peSubagentModel">{t('subagentDefaultModel')}</label>
                        {!editSubagentHarness.trim() && !editSubagentModel.trim() ? (
                          <span className="bot-inherited-pill">{t('botInheritedFromGlobal')}</span>
                        ) : (
                          <button
                            type="button"
                            className="brow-stack-clear"
                            onClick={() => {
                              setEditSubagentHarness('');
                              setEditSubagentModel('');
                            }}
                          >
                            {t('clear')}
                          </button>
                        )}
                      </div>
                      <ModelPickerField
                        id="peSubagentModel"
                        title={t('subagentDefaultModel')}
                        value={editSubagentModel}
                        onChange={setEditSubagentModel}
                        onChangeHarnessModel={(nextH, nextM) => {
                          setEditSubagentHarness(nextH || editSubagentHarness);
                          setEditSubagentModel(nextM);
                          if (nextH && nextH !== editSubagentHarness) void onLoadModels(nextH);
                        }}
                        harness={editSubagentHarness || settings?.subagentHarness || effectiveEditHarness}
                        harnesses={settings?.harnesses}
                        settings={settings}
                        models={models}
                        modelNames={modelNames}
                        lang={lang}
                        placeholder={t('botSubagentInheritGlobalPh')}
                        resolvedDefaultModel={(settings?.subagentModel || '').trim()}
                        defaultRowModel=""
                        onLoadModels={onLoadModels}
                      />
                      <div className="set-card-desc mt-4">{t('botSubagentDesc')}</div>
                    </div>
                    <div className="fld">
                      <div className="bot-fld-hd">
                        <label htmlFor="pePermissionMode">{t('permMode')}</label>
                        {isPermModeInherited && supportedModes.length > 1 && (
                          <span className="bot-inherited-pill">{t('permModeFollowGlobalShort')}</span>
                        )}
                      </div>
                      <select
                        id="pePermissionMode"
                        disabled={supportedModes.length <= 1}
                        value={supportedModes.length <= 1 ? supportedModes[0] || 'auto' : selectedPermMode}
                        onChange={(e) => setEditPermissionMode(e.target.value as BotPermissionModeValue)}
                      >
                        {supportedModes.length > 1 && (
                          <option value="">
                            {t('permModeFollowGlobal', { mode: t(`permMode_${globalPermMode}`) })}
                          </option>
                        )}
                        {supportedModes.map((m) => (
                          <option key={m} value={m}>
                            {t(`permMode_${m}`)}
                          </option>
                        ))}
                      </select>
                      <div className="set-card-desc mt-4">
                        {supportedModes.length <= 1
                          ? t('permModeUnsupported', { mode: t(`permMode_${supportedModes[0] || 'auto'}`) })
                          : t(`permDesc_${activePermMode}`)}
                      </div>
                    </div>
                    <div className="stack6">
                      <label className={`perm self-start${!sandboxSupported ? ' disabled' : ''}`}>
                        <input
                          type="checkbox"
                          id="peWorkspaceSandbox"
                          checked={sandboxSupported && editWorkspaceSandbox}
                          disabled={!sandboxSupported}
                          onChange={(e) => setEditWorkspaceSandbox(e.target.checked)}
                        />
                        <span>{t('botWorkspaceSandbox')}</span>
                      </label>
                      <div className="set-card-desc">
                        {sandboxSupported ? t('botWorkspaceSandboxHint') : t('botWorkspaceSandboxUnsupported')}
                      </div>
                    </div>
                    <div className="fld">
                      <div className="bot-fld-hd">
                        <label htmlFor="peCoordCanApprove">{t('coordCanApproveLabel')}</label>
                        {editCoordCanApprove === '' && (
                          <span className="bot-inherited-pill">{t('followGlobalDefault')}</span>
                        )}
                      </div>
                      <select
                        id="peCoordCanApprove"
                        value={editCoordCanApprove}
                        onChange={(e) => setEditCoordCanApprove(e.target.value as '' | 'true' | 'false')}
                      >
                        <option value="">
                          {t('coordCanApproveFollowGlobal', {
                            state: settings?.coordinatorCanApprove
                              ? t('coordCanApproveOn')
                              : t('coordCanApproveOff'),
                          })}
                        </option>
                        <option value="true">{t('coordCanApproveOn')}</option>
                        <option value="false">{t('coordCanApproveOff')}</option>
                      </select>
                      <div className="set-card-desc mt-4">{t('coordCanApproveBotDesc')}</div>
                    </div>
                  </div>
                </section>
              </div>

              {/* 4. Workspace & Env */}
              <div className="bot-info-pane" role="tabpanel" hidden={currentSection !== 'workspace'}>
                <section className="set-group">
                  <div className="set-group-hd">
                    <h2>{t('botSecWorkspaceEnv')}</h2>
                  </div>
                  <div className="set-card">
                    <dl className="kv">
                      <div>
                        <dt>{t('botWorkspaceLabel')}</dt>
                        <dd id="pWs">
                          {onOpenFiles ? (
                            <button
                              type="button"
                              className="ws-link-btn"
                              onClick={() => onOpenFiles(detail.id)}
                              title={t('workspaceFiles')}
                            >
                              <span>{detail.workspace}</span>
                            </button>
                          ) : (
                            detail.workspace
                          )}
                        </dd>
                      </div>
                    </dl>

                    <div className="fld">
                      <div className="bot-fld-hd">
                        <label htmlFor="peProjectTarget">{t('botProjectTarget')}</label>
                        {onOpenGlobalSettings && (
                          <button
                            type="button"
                            className="bot-global-link"
                            onClick={() => onOpenGlobalSettings('projects')}
                          >
                            <span>{t('botOpenGlobalProjects')}</span>
                            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                              <path d="m9 18 6-6-6-6" />
                            </svg>
                          </button>
                        )}
                      </div>
                      <select
                        id="peProjectTarget"
                        value={editProjectTarget}
                        onChange={(e) => setEditProjectTarget(e.target.value)}
                      >
                        {projOpts.map((opt) => (
                          <option key={opt.value || '_none'} value={opt.value}>
                            {opt.label}
                          </option>
                        ))}
                      </select>
                      <div className="set-card-desc mt-4">{t('botProjectTargetHint')}</div>
                    </div>

                    <BotAllowedProjectsSection
                      mode={editProjectsMode}
                      selectedIds={editAllowedProjects}
                      projects={projects}
                      lang={lang}
                      disabled={editSaving}
                      onChangeMode={setEditProjectsMode}
                      onChangeSelectedIds={setEditAllowedProjects}
                    />

                    {(canBindDesktop || canIsolateBrowser) && (
                      <div className="two">
                        {canBindDesktop && (
                          <div className="fld">
                            <div className="bot-fld-hd">
                              <label htmlFor="peDesktopTarget">{t('botDesktopTarget')}</label>
                              {onOpenGlobalSettings && (
                                <button
                                  type="button"
                                  className="bot-global-link"
                                  onClick={() => onOpenGlobalSettings('devices', 'desktop')}
                                >
                                  <span>{t('botOpenGlobalDesktop')}</span>
                                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                                    <path d="m9 18 6-6-6-6" />
                                  </svg>
                                </button>
                              )}
                            </div>
                            <select
                              id="peDesktopTarget"
                              value={editDesktopTarget}
                              onChange={(e) => setEditDesktopTarget(e.target.value)}
                            >
                              {screenOpts.map((opt) => (
                                <option key={opt.value || '_default'} value={opt.value}>
                                  {opt.label}
                                </option>
                              ))}
                            </select>
                          </div>
                        )}
                        {canIsolateBrowser && (
                          <div className="fld">
                            <label htmlFor="peBrowserMode">{t('botBrowserMode')}</label>
                            <select
                              id="peBrowserMode"
                              value={editBrowserMode}
                              onChange={(e) => setEditBrowserMode(e.target.value)}
                            >
                              <option value="">{t('browserModeAuto')}</option>
                              <option value="isolated">{t('browserModeIsolated')}</option>
                              <option value="attach">{t('browserModeAttach')}</option>
                            </select>
                          </div>
                        )}
                      </div>
                    )}

                    <div className="bot-env-wrap">
                      {onOpenGlobalSettings && (
                        <div className="bot-global-link-row">
                          <button
                            type="button"
                            className="bot-global-link"
                            onClick={() => onOpenGlobalSettings('vault')}
                          >
                            <span>{t('botOpenGlobalVault')}</span>
                            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                              <path d="m9 18 6-6-6-6" />
                            </svg>
                          </button>
                        </div>
                      )}
                      <VaultEnvRefsSection
                        selectedRefs={editEnvRefs}
                        vaultItems={vaultItems}
                        lang={lang}
                        disabled={editSaving}
                        onChange={setEditEnvRefs}
                      />
                    </div>

                    <BotRuntimeEnvSection
                      open={open}
                      botId={detail.id}
                      requiresBinsText={editRequiresBins}
                      setupCommand={editSetupCommand}
                      lang={lang}
                      disabled={editSaving}
                      onChangeRequiresBins={setEditRequiresBins}
                      onChangeSetupCommand={setEditSetupCommand}
                      onToast={onToast}
                    />
                  </div>
                </section>
              </div>

              {/* 5. Advanced: Advanced session options + Danger Zone */}
              <div className="bot-info-pane" role="tabpanel" hidden={currentSection !== 'advanced'}>
                <section className="set-group">
                  <div className="set-group-hd">
                    <h2>{t('botSecAdvanced')}</h2>
                  </div>
                  <div className="set-card">
                    <dl className="kv">
                      <div>
                        <dt>ID</dt>
                        <dd id="pId">{detail.id}</dd>
                      </div>
                      <div>
                        <dt>Session</dt>
                        <dd id="pSession">{detail.session?.sessionId || '—'}</dd>
                      </div>
                      <div>
                        <dt>{t('archivedSessions')}</dt>
                        <dd id="pArchived">
                          {t('archivedCount', { n: detail.archivedSessions || 0 }) +
                            (detail.privateSessions ? t('privateTag') : '')}
                        </dd>
                      </div>
                    </dl>
                    <div className="fld">
                      <label htmlFor="peRecentMessages">{t('botRecentMessages')}</label>
                      <input
                        id="peRecentMessages"
                        type="number"
                        min={0}
                        max={100}
                        className="mono"
                        placeholder={t('botRecentMessagesPh', {
                          n: settings?.sessionContext?.recentMessages ?? 16,
                        })}
                        value={editRecentMessages}
                        onChange={(e) => setEditRecentMessages(e.target.value)}
                      />
                      <div className="set-card-desc mt-4">{t('botRecentMessagesHint')}</div>
                    </div>
                    <label className="perm self-start">
                      <input
                        type="checkbox"
                        id="pePrivate"
                        checked={editPrivate}
                        onChange={(e) => setEditPrivate(e.target.checked)}
                      />
                      <span>{t('privateSessionsLabel')}</span>
                    </label>
                  </div>
                </section>

                <section className="set-group">
                  <div className="set-group-hd">
                    <h2>{t('botSecDanger')}</h2>
                  </div>
                  <div className="set-card">
                    <div className="bot-info-danger-row">
                      <button
                        type="button"
                        id="pReset"
                        className="btn"
                        onClick={() => {
                          onConfirm({
                            title: t('resetSessionTitle'),
                            text: t('resetSessionDesc', { name: detail.name }),
                            okText: t('resetBtn'),
                            onOk: async () => {
                              await api(`/api/bots/${encodeURIComponent(detail.id)}/reset`, { method: 'POST' });
                              onToast(t('newSessionStarted'));
                              await onReloadBots();
                              await onRefreshDetail(detail.id);
                            },
                          });
                        }}
                      >
                        {t('resetSession')}
                      </button>
                      <button
                        type="button"
                        id="pDelete"
                        className="btn ghost-bad"
                        disabled={bots.length <= 1 || Boolean(detail.isPrimary)}
                        title={
                          detail.isPrimary
                            ? t('primaryBotCannotDelete')
                            : bots.length <= 1
                              ? t('keepOneBot')
                              : ''
                        }
                        onClick={() => {
                          if (bots.length <= 1 || detail.isPrimary) return;
                          onConfirm({
                            title: t('deleteBotTitle', { name: detail.name }),
                            text: t('deleteBotDesc'),
                            okText: t('confirmDelete'),
                            okClass: 'bad',
                            onOk: async () => {
                              await api(`/api/bots/${encodeURIComponent(detail.id)}`, { method: 'DELETE' });
                              onBack();
                              onBotDeleted(detail.id);
                              onToast(t('deletedBot'));
                            },
                          });
                        }}
                      >
                        {t('deleteBot')}
                      </button>
                    </div>
                  </div>
                </section>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
};

export const BotInfoView = React.memo(BotInfoViewInner, (prev, next) => {
  if (!prev.open && !next.open) return true;
  if (prev.open !== next.open) return false;
  return shallowPropsEqual(prev, next);
});
