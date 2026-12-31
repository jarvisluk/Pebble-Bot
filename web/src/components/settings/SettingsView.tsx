import '../../styles/features/panel-settings.css';
import React, { Suspense, lazy, useCallback, useEffect, useRef, useState } from 'react';
import type {
  BotStatus,
  ConfirmOptions,
  LangPref,
  LocalEmbedStatusEvent,
  NodeInfo,
  ResolvedLang,
  ServerInfo,
  SettingsData,
  SettingsTab,
  ThemePref,
  UIModeConfig,
  UpdateStatus,
} from '../../types';
import { api } from '../../lib/api';
import { isHarnessAvailableInMesh } from '../../lib/harnesses';
import { ensureI18nNamespaces, translate } from '../../lib/i18n';
import { shallowPropsEqual } from '../../lib/reactMemo';
import { LOCAL_CHAT_DETAIL_EVENT, resolveClientUIMode } from '../../lib/uiMode';
import type { ViewDir, ViewState } from '../../lib/useViewTransition';
import type { TravelTimezoneConfirmOptions } from '../TravelTimezoneBanner';
import type { BotsSubTab } from './BotsTab';
import type { CacheProbeEvent } from './CacheWindowsCard';
import type { DiagnosticsSubTab } from './DeveloperDiagTab';
import type { DevicesRequestedSubTab } from './DeviceManagementTab';
import type { MemorySubTab } from './MemoryTab';
import type { ModelsSubTab } from './ModelsTab';

const BotsTab = lazy(() => Promise.all([import('./BotsTab'), ensureI18nNamespaces(['bot', 'settings'])]).then(([m]) => ({ default: m.BotsTab })));
const ChatNotifTab = lazy(() => Promise.all([import('./ChatNotifTab'), ensureI18nNamespaces(['settings', 'cluster'])]).then(([m]) => ({ default: m.ChatNotifTab })));
const DeveloperDiagTab = lazy(() => Promise.all([import('./DeveloperDiagTab'), ensureI18nNamespaces(['settings', 'context', 'cluster'])]).then(([m]) => ({ default: m.DeveloperDiagTab })));
const DeviceManagementTab = lazy(() => Promise.all([import('./DeviceManagementTab'), ensureI18nNamespaces(['cluster', 'desktop', 'settings', 'stage', 'memory', 'vault', 'unbox', 'routines'])]).then(([m]) => ({ default: m.DeviceManagementTab })));
const LocalPrefsTab = lazy(() => Promise.all([import('./LocalPrefsTab'), ensureI18nNamespaces(['settings', 'desktop', 'unbox'])]).then(([m]) => ({ default: m.LocalPrefsTab })));
const MemoryTab = lazy(() => Promise.all([import('./MemoryTab'), ensureI18nNamespaces(['memory', 'context', 'settings', 'bot'])]).then(([m]) => ({ default: m.MemoryTab })));
const ModelsTab = lazy(() => Promise.all([import('./ModelsTab'), ensureI18nNamespaces(['settings', 'bot', 'context', 'routines', 'unbox', 'cluster', 'desktop'])]).then(([m]) => ({ default: m.ModelsTab })));
const ProjectsTab = lazy(() => Promise.all([import('./ProjectsTab'), ensureI18nNamespaces(['projects'])]).then(([m]) => ({ default: m.ProjectsTab })));
const RoutinesTab = lazy(() => Promise.all([import('./RoutinesTab'), ensureI18nNamespaces(['routines', 'tasks'])]).then(([m]) => ({ default: m.RoutinesTab })));
const VaultTab = lazy(() => Promise.all([import('./VaultTab'), ensureI18nNamespaces(['vault', 'memory'])]).then(([m]) => ({ default: m.VaultTab })));
const VoiceTab = lazy(() => Promise.all([import('./VoiceTab'), ensureI18nNamespaces(['settings', 'memory'])]).then(([m]) => ({ default: m.VoiceTab })));

interface SettingsViewProps {
  hidden: boolean;
  viewState: ViewState;
  viewDir: ViewDir;
  viewAnim: boolean;
  tab: SettingsTab;
  requestedSubTab?: { seq: number; tab: SettingsTab; sub: string } | null;
  onSelectTab?: (tab: SettingsTab) => void;
  onOpenBotSettings?: (botId: string) => void;
  onOpenCreateBot?: () => void;
  bots: BotStatus[];
  settings: SettingsData | null;
  serverInfo: ServerInfo | null;
  updateStatus: UpdateStatus | null;
  canCheckUpdate: boolean;
  canApplyUpdate: boolean;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  nodes: NodeInfo[];
  nodesFromEvents: NodeInfo[] | null;
  clusterRefreshSeq?: number;
  focusPeerRequest?: { seq: number; peerId: string } | null;
  projectRefreshSeq?: number;
  routineRefreshSeq?: number;
  vaultRefreshSeq?: number;
  cacheProbeEvent: CacheProbeEvent | null;
  localEmbedEvent: LocalEmbedStatusEvent | null;
  lang: ResolvedLang;
  langPref: LangPref;
  themePref: ThemePref;
  onOpenMenu: () => void;
  onThemeChange: (pref: ThemePref) => void;
  onLangChange: (pref: LangPref) => void;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  detectedTimezone?: string;
  deviceUtcOffsetSec?: number;
  dismissedTzPairs?: ReadonlySet<string> | null;
  tzSwitching?: boolean;
  onSwitchDefaultTimezone?: (nextTimezone: string, opts?: TravelTimezoneConfirmOptions) => Promise<void>;
  onDismissTravelTz?: (from: string, to: string) => void;
  onReloadSettings: (fresh?: boolean) => Promise<SettingsData>;
  onReloadBots: () => Promise<void>;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
  onResetModels: () => void;
  onOpenDesktopTarget: (target: string) => void;
  onInspectTask?: (botId: string, taskId: string) => void;
  onClusterJoined?: () => Promise<void> | void;
  onReopenUnbox: () => void;
  onDirtyChange?: (dirty: boolean) => void;
  saveRef?: React.MutableRefObject<(() => Promise<boolean>) | null>;
  resetRef?: React.MutableRefObject<(() => void) | null>;
}

const EMPTY_MODEL_NAMES: Record<string, Record<string, string>> = {};

const TAB_TITLE_KEY: Record<SettingsTab, string> = {
  local: 'tabLocalPrefs',
  voice: 'tabVoice',
  chat: 'tabChatNotif',
  models: 'tabModelsCap',
  memory: 'tabMemoryCtx',
  bots: 'tabBots',
  projects: 'tabProjects',
  routines: 'tabRoutines',
  vault: 'tabVault',
  devices: 'tabDeviceMgmt',
  diagnostics: 'tabDeveloperDiag',
};

const SettingsViewInner: React.FC<SettingsViewProps> = ({
  hidden,
  viewState,
  viewDir,
  viewAnim,
  tab,
  requestedSubTab,
  onSelectTab,
  onOpenBotSettings,
  onOpenCreateBot,
  bots,
  settings,
  serverInfo,
  updateStatus,
  canCheckUpdate,
  canApplyUpdate,
  models,
  modelNames = EMPTY_MODEL_NAMES,
  nodes,
  nodesFromEvents,
  clusterRefreshSeq = 0,
  focusPeerRequest = null,
  projectRefreshSeq = 0,
  routineRefreshSeq = 0,
  vaultRefreshSeq = 0,
  cacheProbeEvent,
  localEmbedEvent,
  lang,
  langPref,
  themePref,
  onOpenMenu,
  onThemeChange,
  onLangChange,
  onToast,
  onConfirm,
  onSettingsUpdated,
  detectedTimezone = '',
  deviceUtcOffsetSec,
  dismissedTzPairs,
  tzSwitching = false,
  onSwitchDefaultTimezone,
  onDismissTravelTz,
  onReloadSettings,
  onReloadBots,
  onLoadModels,
  onResetModels,
  onOpenDesktopTarget,
  onInspectTask,
  onClusterJoined,
  onReopenUnbox,
  onDirtyChange,
  saveRef,
  resetRef,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [modelsDirty, setModelsDirty] = useState(false);
  const [memoryDirty, setMemoryDirty] = useState(false);
  const [memoryContextDirty, setMemoryContextDirty] = useState(false);
  const [, setModelsSaving] = useState(false);
  const [memoryContextSaving, setMemoryContextSaving] = useState(false);

  const [modelsSubTab, setModelsSubTab] = useState<ModelsSubTab>('routing');
  const [memorySubTab, setMemorySubTab] = useState<MemorySubTab>('items');
  const [botsSubTab, setBotsSubTab] = useState<BotsSubTab>('active');
  const [diagnosticsSubTab, setDiagnosticsSubTab] = useState<DiagnosticsSubTab>('logs');
  const [localChatDetailRev, setLocalChatDetailRev] = useState(0);
  const [devicesReqSub, setDevicesReqSub] = useState<{ seq: number; sub: DevicesRequestedSubTab; hostId?: string } | null>(null);
  const devReqSeqRef = useRef(0);

  useEffect(() => {
    const onLocalChanged = () => setLocalChatDetailRev((v) => v + 1);
    window.addEventListener(LOCAL_CHAT_DETAIL_EVENT, onLocalChanged);
    return () => window.removeEventListener(LOCAL_CHAT_DETAIL_EVENT, onLocalChanged);
  }, []);

  const triggerDevicesSub = useCallback((sub: DevicesRequestedSubTab, hostId?: string) => {
    devReqSeqRef.current += 1;
    setDevicesReqSub({ seq: devReqSeqRef.current, sub, hostId });
  }, []);

  useEffect(() => {
    if (!requestedSubTab) return;
    const s = requestedSubTab.sub;
    switch (requestedSubTab.tab) {
      case 'models':
        if (s === 'routing' || s === 'mcp' || s === 'usage') setModelsSubTab(s);
        break;
      case 'memory':
        if (s === 'items' || s === 'profile' || s === 'policy' || s === 'context') {
          setMemorySubTab(s);
        }
        break;
      case 'bots':
        if (s === 'active' || s === 'trash') setBotsSubTab(s);
        break;
      case 'devices':
        if (s === 'overview' || s === 'node' || s === 'desktop' || s === 'network' || s === 'maintenance') {
          triggerDevicesSub(s);
        }
        break;
      case 'diagnostics':
        if (s === 'logs' || s === 'cache' || s === 'eval') {
          setDiagnosticsSubTab(s);
        }
        break;
    }
  }, [requestedSubTab, triggerDevicesSub]);

  const modelsSaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const modelsResetRef = useRef<(() => void) | null>(null);
  const memorySaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const memoryResetRef = useRef<(() => void) | null>(null);

  const activeDirty = tab === 'models' ? modelsDirty : tab === 'memory' ? memoryDirty : false;

  useEffect(() => {
    onDirtyChange?.(activeDirty);
  }, [activeDirty, onDirtyChange]);

  const activeSave = useCallback(async (): Promise<boolean> => {
    if (tab === 'models' && modelsSaveRef.current) return modelsSaveRef.current();
    if (tab === 'memory' && memorySaveRef.current) return memorySaveRef.current();
    return true;
  }, [tab]);

  const activeReset = useCallback(() => {
    modelsResetRef.current?.();
    memoryResetRef.current?.();
  }, []);

  useEffect(() => {
    if (saveRef) saveRef.current = activeSave;
    if (resetRef) resetRef.current = activeReset;
    return () => {
      if (saveRef) saveRef.current = null;
      if (resetRef) resetRef.current = null;
    };
  }, [saveRef, resetRef, activeSave, activeReset]);

  const preloadAllModels = useCallback(
    (list: SettingsData['harnesses'] | undefined, force = false) => {
      for (const h of list || []) {
        if (isHarnessAvailableInMesh(h)) void onLoadModels(h.id, force);
      }
    },
    [onLoadModels],
  );

  const handlePrimaryBotChange = useCallback(
    async (botId: string) => {
      try {
        const updated = await api<SettingsData>('/api/settings', { method: 'PATCH', body: { primaryBotId: botId } });
        onSettingsUpdated(updated);
        await onReloadBots();
        onToast(translate(lang, 'settingsSavedToast'));
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          onToast(e.message);
        }
      }
    },
    [lang, onSettingsUpdated, onReloadBots, onToast],
  );

  const handleRunningSendModeChange = useCallback(
    async (mode: 'steer' | 'queue') => {
      try {
        const updated = await api<SettingsData>('/api/settings', {
          method: 'PATCH',
          body: { defaultRunningSendMode: mode },
        });
        onSettingsUpdated(updated);
        onToast(translate(lang, 'settingsSavedToast'));
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          onToast(e.message);
        }
      }
    },
    [lang, onSettingsUpdated, onToast],
  );

  const handleStrictHarnessIsolationChange = useCallback(
    async (enabled: boolean) => {
      try {
        const updated = await api<SettingsData>('/api/settings', {
          method: 'PATCH',
          body: { strictHarnessIsolation: enabled },
        });
        onSettingsUpdated(updated);
        onToast(translate(lang, 'settingsSavedToast'));
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          onToast(e.message);
        }
      }
    },
    [lang, onSettingsUpdated, onToast],
  );

  const handleComposerPredictionsChange = useCallback(
    async (enabled: boolean) => {
      try {
        const updated = await api<SettingsData>('/api/settings', {
          method: 'PATCH',
          body: { composerPredictionsEnabled: enabled },
        });
        onSettingsUpdated(updated);
        onToast(translate(lang, 'settingsSavedToast'));
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          onToast(e.message);
        }
      }
    },
    [lang, onSettingsUpdated, onToast],
  );

  const handleSaveUIMode = useCallback(
    async (next: UIModeConfig) => {
      try {
        const updated = await api<SettingsData>('/api/settings', { method: 'PATCH', body: { uiMode: next } });
        onSettingsUpdated(updated);
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          onToast(e.message);
        }
      }
    },
    [onSettingsUpdated, onToast],
  );

  void localChatDetailRev;
  const resolvedUiMode = resolveClientUIMode(settings, serverInfo?.hostId);

  const handleOpenModelsRouting = useCallback(() => {
    setModelsSubTab('routing');
    onSelectTab?.('models');
  }, [onSelectTab]);

  const handleOpenDevicesNode = useCallback(() => {
    triggerDevicesSub('node');
    onSelectTab?.('devices');
  }, [onSelectTab, triggerDevicesSub]);

  const handleOpenDevicesMaintenance = useCallback(() => {
    triggerDevicesSub('maintenance');
    onSelectTab?.('devices');
  }, [onSelectTab, triggerDevicesSub]);

  const handleOpenBotsTab = useCallback(() => {
    setBotsSubTab('active');
    onSelectTab?.('bots');
  }, [onSelectTab]);

  const handleOpenChatTab = useCallback(() => {
    onSelectTab?.('chat');
  }, [onSelectTab]);

  const titleKey = TAB_TITLE_KEY[tab] || 'tabLocalPrefs';
  const activePane = !hidden;

  return (
    <section
      id="settingsView"
      className="main-pane view-pane"
      aria-label={t('settings')}
      hidden={hidden}
      aria-hidden={viewState !== 'active'}
      data-view-state={viewState}
      data-view-dir={viewDir}
      data-view-anim={viewAnim ? '1' : '0'}
    >
      <div className="set-hd">
        <button
          type="button"
          id="settingsMenuBtn"
          className="ghost menu"
          aria-label={t('openSettingsTabs')}
          title={t('settingsTabs')}
          onClick={onOpenMenu}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
            <path d="M4 7h16M4 12h16M4 17h10" />
          </svg>
        </button>
        <h1 id="setTitle">{t(titleKey)}</h1>
        <div className="hd-acts">
          {tab === 'memory' && memorySubTab === 'context' && memoryContextDirty && (
            <button
              type="button"
              id="settingsSubmit"
              className="btn go set-save"
              disabled={memoryContextSaving}
              onClick={() => void memorySaveRef.current?.()}
            >
              {memoryContextSaving ? t('saving') : t('saveConfig')}
            </button>
          )}
        </div>
      </div>

      <div className="scroll">
        <div id="settingsForm" className="set-body">
          <Suspense fallback={null}>
            {tab === 'local' && (
              <LocalPrefsTab
                lang={lang}
                langPref={langPref}
                themePref={themePref}
                settings={settings}
                serverInfo={serverInfo}
                resolvedUiMode={resolvedUiMode}
                nodes={nodes}
                onSaveUIMode={handleSaveUIMode}
                onThemeChange={onThemeChange}
                onLangChange={onLangChange}
                onReopenUnbox={onReopenUnbox}
                onConfirm={onConfirm}
                onToast={onToast}
              />
            )}

            {tab === 'voice' && (
              <VoiceTab
                lang={lang}
                settings={settings}
                onSettingsUpdated={onSettingsUpdated}
                onOpenModelsSettings={onSelectTab ? handleOpenModelsRouting : undefined}
                onOpenDevicesMaintenance={onSelectTab ? handleOpenDevicesMaintenance : undefined}
              />
            )}

            {tab === 'chat' && (
              <ChatNotifTab
                lang={lang}
                bots={bots}
                primaryBotId={settings?.primaryBotId || ''}
                defaultRunningSendMode={settings?.defaultRunningSendMode || 'steer'}
                defaultTimezone={settings?.defaultTimezone || ''}
                detectedTimezone={detectedTimezone}
                tzSaving={tzSwitching}
                composerPredictionsEnabled={settings?.composerPredictionsEnabled !== false}
                backgroundModel={settings?.backgroundModel}
                onPrimaryBotChange={handlePrimaryBotChange}
                onRunningSendModeChange={handleRunningSendModeChange}
                onDefaultTimezoneChange={async (tz) => {
                  if (onSwitchDefaultTimezone) {
                    await onSwitchDefaultTimezone(tz);
                  }
                }}
                onComposerPredictionsChange={handleComposerPredictionsChange}
                onOpenModelsSettings={onSelectTab ? handleOpenModelsRouting : undefined}
                onToast={onToast}
              />
            )}

            {tab === 'models' && (
              <ModelsTab
                active={activePane}
                subTab={modelsSubTab}
                onSubTabChange={setModelsSubTab}
                strictHarnessIsolation={settings?.strictHarnessIsolation ?? true}
                onStrictHarnessIsolationChange={handleStrictHarnessIsolationChange}
                bots={bots}
                settings={settings}
                selfHostId={serverInfo?.hostId}
                selfDeviceName={settings?.node?.name || settings?.onboarding?.deviceName}
                nodes={nodes}
                models={models}
                modelNames={modelNames}
                clusterRefreshSeq={clusterRefreshSeq}
                lang={lang}
                onToast={onToast}
                onConfirm={onConfirm}
                onSettingsUpdated={onSettingsUpdated}
                onReloadBots={onReloadBots}
                onLoadModels={onLoadModels}
                onResetModels={onResetModels}
                onOpenBotsTab={onSelectTab ? handleOpenBotsTab : undefined}
                onOpenBotSettings={onOpenBotSettings}
                onOpenDevicesNode={onSelectTab ? handleOpenDevicesNode : undefined}
                onOpenChatNotifications={onSelectTab ? handleOpenChatTab : undefined}
                onDirtyChange={setModelsDirty}
                onSavingChange={setModelsSaving}
                saveRef={modelsSaveRef}
                resetRef={modelsResetRef}
              />
            )}

            {tab === 'memory' && (
              <MemoryTab
                active={activePane}
                subTab={memorySubTab}
                onSubTabChange={setMemorySubTab}
                settings={settings}
                models={models}
                modelNames={modelNames}
                cacheProbeEvent={cacheProbeEvent}
                lang={lang}
                onToast={onToast}
                onConfirm={onConfirm}
                onSettingsUpdated={onSettingsUpdated}
                onLoadModels={onLoadModels}
                onPreloadAllModels={preloadAllModels}
                onOpenModelsSettings={onSelectTab ? handleOpenModelsRouting : undefined}
                onOpenDevicesMaintenance={onSelectTab ? handleOpenDevicesMaintenance : undefined}
                onDirtyChange={setMemoryDirty}
                onContextDirtyChange={setMemoryContextDirty}
                onContextSavingChange={setMemoryContextSaving}
                saveRef={memorySaveRef}
                resetRef={memoryResetRef}
              />
            )}

            {tab === 'bots' && (
              <BotsTab
                subTab={botsSubTab}
                onSubTabChange={setBotsSubTab}
                bots={bots}
                nodes={nodes}
                settings={settings}
                lang={lang}
                onOpenBotSettings={(botId) => onOpenBotSettings?.(botId)}
                onOpenCreate={() => onOpenCreateBot?.()}
                onConfirm={onConfirm}
                onToast={onToast}
                onReloadBots={onReloadBots}
              />
            )}

            {tab === 'projects' && (
              <ProjectsTab
                active={activePane}
                projectRefreshSeq={projectRefreshSeq}
                selfHostId={serverInfo?.hostId}
                selfDeviceName={settings?.node?.name || settings?.onboarding?.deviceName}
                nodes={nodes}
                lang={lang}
                onToast={onToast}
              />
            )}

            {tab === 'routines' && (
              <RoutinesTab
                active={activePane}
                bots={bots}
                settings={settings}
                models={models}
                modelNames={modelNames}
                routineRefreshSeq={routineRefreshSeq}
                lang={lang}
                detectedTimezone={detectedTimezone}
                deviceUtcOffsetSec={deviceUtcOffsetSec}
                dismissedTzPairs={dismissedTzPairs}
                tzSwitching={tzSwitching}
                onConfirmTravelTz={onSwitchDefaultTimezone}
                onDismissTravelTz={onDismissTravelTz}
                onToast={onToast}
                onConfirm={onConfirm}
                onLoadModels={onLoadModels}
                onInspectTask={onInspectTask}
              />
            )}

            {tab === 'vault' && (
              <VaultTab
                active={activePane}
                vaultRefreshSeq={vaultRefreshSeq}
                selfHostId={serverInfo?.hostId}
                clientSameHost={serverInfo?.clientSameHost}
                nodes={nodes}
                lang={lang}
                onToast={onToast}
                onConfirm={onConfirm}
                onOpenDevicesMaintenance={onSelectTab ? handleOpenDevicesMaintenance : undefined}
              />
            )}

            {tab === 'devices' && (
              <DeviceManagementTab
                active={activePane}
                requestedSubTab={devicesReqSub}
                settings={settings}
                serverInfo={serverInfo}
                updateStatus={updateStatus}
                canCheckUpdate={canCheckUpdate}
                canApplyUpdate={canApplyUpdate}
                localEmbedEvent={localEmbedEvent}
                clusterRefreshSeq={clusterRefreshSeq}
                focusPeerRequest={focusPeerRequest}
                nodesFromEvents={nodesFromEvents}
                lang={lang}
                onToast={onToast}
                onConfirm={onConfirm}
                onSettingsUpdated={onSettingsUpdated}
                onReloadSettings={onReloadSettings}
                onReloadBots={onReloadBots}
                onResetModels={onResetModels}
                onOpenDesktopTarget={onOpenDesktopTarget}
                onClusterJoined={onClusterJoined}
              />
            )}

            {tab === 'diagnostics' && (
              <DeveloperDiagTab
                active={activePane}
                subTab={diagnosticsSubTab}
                onSubTabChange={setDiagnosticsSubTab}
                settings={settings}
                serverInfo={serverInfo}
                nodes={nodes}
                models={models}
                modelNames={modelNames}
                cacheProbeEvent={cacheProbeEvent}
                lang={lang}
                onToast={onToast}
                onConfirm={onConfirm}
                onReloadSettings={onReloadSettings}
                onReloadBots={onReloadBots}
                onLoadModels={onLoadModels}
              />
            )}

          </Suspense>
        </div>
      </div>
    </section>
  );
};

export const SettingsView = React.memo(SettingsViewInner, (prev, next) => {
  if (prev.hidden && next.hidden) return true;
  if (prev.hidden !== next.hidden) return false;
  return shallowPropsEqual(prev, next);
});
