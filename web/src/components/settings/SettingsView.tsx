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
import { resolveClientUIMode } from '../../lib/uiMode';
import type { ViewDir, ViewState } from '../../lib/useViewTransition';
import type { TravelTimezoneConfirmOptions } from '../TravelTimezoneBanner';
import type { BotsSubTab } from './BotsTab';
import type { CacheProbeEvent } from './CacheWindowsCard';
import type { ContextSubTab } from './ContextTab';
import type { MemorySubTab } from './MemoryTab';
import type { ModelsSubTab } from './ModelsTab';
import type { RemoteSubTab } from './NetworkTab';
import type { QuotaSubTab } from './QuotaTab';

const BotsTab = lazy(() => Promise.all([import('./BotsTab'), ensureI18nNamespaces(['bot', 'settings'])]).then(([m]) => ({ default: m.BotsTab })));
const ContextTab = lazy(() => Promise.all([import('./ContextTab'), ensureI18nNamespaces(['context', 'settings'])]).then(([m]) => ({ default: m.ContextTab })));
const DesktopTab = lazy(() => Promise.all([import('./DesktopTab'), ensureI18nNamespaces(['desktop', 'cluster', 'routines'])]).then(([m]) => ({ default: m.DesktopTab })));
const GeneralTab = lazy(() => Promise.all([import('./GeneralTab'), ensureI18nNamespaces(['settings'])]).then(([m]) => ({ default: m.GeneralTab })));
const MemoryTab = lazy(() => Promise.all([import('./MemoryTab'), ensureI18nNamespaces(['memory', 'settings'])]).then(([m]) => ({ default: m.MemoryTab })));
const ModelsTab = lazy(() => Promise.all([import('./ModelsTab'), ensureI18nNamespaces(['settings', 'bot', 'context', 'routines', 'unbox'])]).then(([m]) => ({ default: m.ModelsTab })));
const NetworkTab = lazy(() => Promise.all([import('./NetworkTab'), ensureI18nNamespaces(['cluster', 'desktop', 'settings', 'stage'])]).then(([m]) => ({ default: m.NetworkTab })));
const ProjectsTab = lazy(() => Promise.all([import('./ProjectsTab'), ensureI18nNamespaces(['projects'])]).then(([m]) => ({ default: m.ProjectsTab })));
const QuotaTab = lazy(() => Promise.all([import('./QuotaTab'), ensureI18nNamespaces(['settings', 'context'])]).then(([m]) => ({ default: m.QuotaTab })));
const RoutinesTab = lazy(() => Promise.all([import('./RoutinesTab'), ensureI18nNamespaces(['routines', 'tasks'])]).then(([m]) => ({ default: m.RoutinesTab })));
const SystemTab = lazy(() => Promise.all([import('./SystemTab'), ensureI18nNamespaces(['settings', 'unbox'])]).then(([m]) => ({ default: m.SystemTab })));
const VaultTab = lazy(() => Promise.all([import('./VaultTab'), ensureI18nNamespaces(['vault'])]).then(([m]) => ({ default: m.VaultTab })));
const VoiceTab = lazy(() => Promise.all([import('./VoiceTab'), ensureI18nNamespaces(['settings'])]).then(([m]) => ({ default: m.VoiceTab })));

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
  updateChecking: boolean;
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
  onCheckUpdates: () => Promise<void>;
  onApplyUpdate: () => Promise<void>;
  onCancelUpdate: () => Promise<void>;
  onSaveUpdateConfig: (patch: {
    autoCheck?: boolean;
    autoFollowPeers?: boolean;
    interval?: string;
    channel?: string;
  }) => Promise<void>;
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
  general: 'tabGeneral',
  voice: 'tabVoice',
  system: 'tabSystem',
  models: 'tabModels',
  quota: 'tabQuota',
  context: 'tabContext',
  memory: 'tabMemory',
  bots: 'tabBots',
  projects: 'tabProjects',
  routines: 'tabRoutines',
  vault: 'tabVault',
  remote: 'tabRemote',
  desktop: 'tabDesktop',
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
  updateChecking,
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
  onCheckUpdates,
  onApplyUpdate,
  onCancelUpdate,
  onSaveUpdateConfig,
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
  const [voiceDirty, setVoiceDirty] = useState(false);
  const [contextDirty, setContextDirty] = useState(false);
  const [memoryDirty, setMemoryDirty] = useState(false);
  const [, setModelsSaving] = useState(false);
  const [contextSaving, setContextSaving] = useState(false);

  const [modelsSubTab, setModelsSubTab] = useState<ModelsSubTab>('routing');
  const [harnessScope, setHarnessScope] = useState<string>('all');
  const [quotaSubTab, setQuotaSubTab] = useState<QuotaSubTab>('buckets');
  const [contextSubTab, setContextSubTab] = useState<ContextSubTab>('policy');
  const [memorySubTab, setMemorySubTab] = useState<MemorySubTab>('items');
  const [botsSubTab, setBotsSubTab] = useState<BotsSubTab>('active');
  const [remoteSubTab, setRemoteSubTab] = useState<RemoteSubTab>('mesh');

  useEffect(() => {
    if (!requestedSubTab) return;
    const s = requestedSubTab.sub;
    switch (requestedSubTab.tab) {
      case 'models':
        if (s === 'routing' || s === 'engines') setModelsSubTab(s);
        break;
      case 'quota':
        if (s === 'buckets' || s === 'stats') setQuotaSubTab(s);
        break;
      case 'context':
        if (s === 'policy') setContextSubTab('policy');
        else if (s === 'diagnostics' || s === 'probe') setContextSubTab('diagnostics');
        break;
      case 'memory':
        if (s === 'items') setMemorySubTab('items');
        else if (s === 'profile' || s === 'content') setMemorySubTab('profile');
        else if (s === 'engine') setMemorySubTab('engine');
        break;
      case 'bots':
        if (s === 'active' || s === 'trash') setBotsSubTab(s);
        break;
      case 'remote':
        if (s === 'mesh' || s === 'tunnels') setRemoteSubTab(s);
        break;
    }
  }, [requestedSubTab]);

  const modelsSaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const modelsResetRef = useRef<(() => void) | null>(null);
  const voiceSaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const voiceResetRef = useRef<(() => void) | null>(null);
  const contextSaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const contextResetRef = useRef<(() => void) | null>(null);
  const memorySaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const memoryResetRef = useRef<(() => void) | null>(null);

  const activeDirty =
    tab === 'models'
      ? modelsDirty
      : tab === 'voice'
        ? voiceDirty
        : tab === 'context'
          ? contextDirty
          : tab === 'memory'
            ? memoryDirty
            : false;

  useEffect(() => {
    onDirtyChange?.(activeDirty);
  }, [activeDirty, onDirtyChange]);

  const activeSave = useCallback(async (): Promise<boolean> => {
    if (tab === 'models' && modelsSaveRef.current) return modelsSaveRef.current();
    if (tab === 'voice' && voiceSaveRef.current) return voiceSaveRef.current();
    if (tab === 'context' && contextSaveRef.current) return contextSaveRef.current();
    if (tab === 'memory' && memorySaveRef.current) return memorySaveRef.current();
    return true;
  }, [tab]);

  const activeReset = useCallback(() => {
    modelsResetRef.current?.();
    voiceResetRef.current?.();
    contextResetRef.current?.();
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
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          onToast(e.message);
        }
      }
    },
    [onSettingsUpdated, onReloadBots, onToast],
  );

  const handleRunningSendModeChange = useCallback(
    async (mode: 'steer' | 'queue') => {
      try {
        const updated = await api<SettingsData>('/api/settings', {
          method: 'PATCH',
          body: { defaultRunningSendMode: mode },
        });
        onSettingsUpdated(updated);
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          onToast(e.message);
        }
      }
    },
    [onSettingsUpdated, onToast],
  );

  const handleStrictHarnessIsolationChange = useCallback(
    async (enabled: boolean) => {
      try {
        const updated = await api<SettingsData>('/api/settings', {
          method: 'PATCH',
          body: { strictHarnessIsolation: enabled },
        });
        onSettingsUpdated(updated);
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          onToast(e.message);
        }
      }
    },
    [onSettingsUpdated, onToast],
  );

  const handleComposerPredictionsChange = useCallback(
    async (enabled: boolean) => {
      try {
        const updated = await api<SettingsData>('/api/settings', {
          method: 'PATCH',
          body: { composerPredictionsEnabled: enabled },
        });
        onSettingsUpdated(updated);
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          onToast(e.message);
        }
      }
    },
    [onSettingsUpdated, onToast],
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

  const resolvedUiMode = resolveClientUIMode(settings, serverInfo?.hostId);

  const handleOpenModelsRouting = useCallback(() => {
    setModelsSubTab('routing');
    onSelectTab?.('models');
  }, [onSelectTab]);

  const handleOpenModelsEngines = useCallback(() => {
    setModelsSubTab('engines');
    onSelectTab?.('models');
  }, [onSelectTab]);

  const handleManagePeerHarnesses = useCallback(
    (peerId: string) => {
      setHarnessScope(peerId || 'all');
      setModelsSubTab('engines');
      onSelectTab?.('models');
    },
    [onSelectTab],
  );

  const handleOpenBotsTab = useCallback(() => {
    setBotsSubTab('active');
    onSelectTab?.('bots');
  }, [onSelectTab]);

  const handleOpenGeneralTab = useCallback(() => {
    onSelectTab?.('general');
  }, [onSelectTab]);

  const titleKey = TAB_TITLE_KEY[tab] || 'tabGeneral';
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
          {tab === 'context' && contextDirty && (
            <button
              type="button"
              id="settingsSubmit"
              className="btn go set-save"
              disabled={contextSaving}
              onClick={() => void contextSaveRef.current?.()}
            >
              {contextSaving ? t('saving') : t('saveConfig')}
            </button>
          )}
        </div>
      </div>

      <div className="scroll">
        <div id="settingsForm" className="set-body">
          <Suspense fallback={null}>
          {tab === 'general' && (
            <GeneralTab
              lang={lang}
              langPref={langPref}
              themePref={themePref}
              bots={bots}
              primaryBotId={settings?.primaryBotId || ''}
              defaultRunningSendMode={settings?.defaultRunningSendMode || 'steer'}
              defaultTimezone={settings?.defaultTimezone || ''}
              detectedTimezone={detectedTimezone}
              tzSaving={tzSwitching}
              composerPredictionsEnabled={settings?.composerPredictionsEnabled !== false}
              backgroundModel={settings?.backgroundModel}
              uiMode={settings?.uiMode}
              resolvedUiMode={resolvedUiMode}
              selfHostId={serverInfo?.hostId || ''}
              nodes={nodes}
              onSaveUIMode={handleSaveUIMode}
              onThemeChange={onThemeChange}
              onLangChange={onLangChange}
              onPrimaryBotChange={handlePrimaryBotChange}
              onRunningSendModeChange={handleRunningSendModeChange}
              onDefaultTimezoneChange={async (tz) => {
                if (onSwitchDefaultTimezone) {
                  await onSwitchDefaultTimezone(tz);
                }
              }}
              onComposerPredictionsChange={handleComposerPredictionsChange}
              onOpenModelsSettings={onSelectTab ? handleOpenModelsRouting : undefined}
              onConfirm={onConfirm}
              onToast={onToast}
            />
          )}

          {tab === 'voice' && (
            <VoiceTab
              active={activePane}
              settings={settings}
              models={models}
              modelNames={modelNames}
              lang={lang}
              onToast={onToast}
              onSettingsUpdated={onSettingsUpdated}
              onLoadModels={onLoadModels}
              onOpenModelsSettings={onSelectTab ? handleOpenModelsRouting : undefined}
              onDirtyChange={setVoiceDirty}
              saveRef={voiceSaveRef}
              resetRef={voiceResetRef}
            />
          )}

          {tab === 'system' && (
            <SystemTab
              lang={lang}
              resolvedUiMode={resolvedUiMode}
              nodes={nodes}
              serverInfo={serverInfo}
              updateStatus={updateStatus}
              updateChecking={updateChecking}
              canCheckUpdate={canCheckUpdate}
              canApplyUpdate={canApplyUpdate}
              onCheckUpdates={onCheckUpdates}
              onApplyUpdate={onApplyUpdate}
              onCancelUpdate={onCancelUpdate}
              onSaveUpdateConfig={onSaveUpdateConfig}
              onReopenUnbox={onReopenUnbox}
              onToast={onToast}
              onConfirm={onConfirm}
              onReloadSettings={onReloadSettings}
              onReloadBots={onReloadBots}
            />
          )}

          {tab === 'models' && (
            <ModelsTab
              active={activePane}
              subTab={modelsSubTab}
              onSubTabChange={setModelsSubTab}
              harnessScope={harnessScope}
              onHarnessScopeChange={setHarnessScope}
              showDeveloperSettings={resolvedUiMode.showDeveloperSettings}
              strictHarnessIsolation={settings?.strictHarnessIsolation ?? true}
              onStrictHarnessIsolationChange={handleStrictHarnessIsolationChange}
              bots={bots}
              settings={settings}
              models={models}
              modelNames={modelNames}
              clusterRefreshSeq={clusterRefreshSeq}
              lang={lang}
              onToast={onToast}
              onSettingsUpdated={onSettingsUpdated}
              onReloadBots={onReloadBots}
              onLoadModels={onLoadModels}
              onResetModels={onResetModels}
              onOpenDesktopTarget={onOpenDesktopTarget}
              onOpenBotsTab={onSelectTab ? handleOpenBotsTab : undefined}
              onOpenBotSettings={onOpenBotSettings}
              onDirtyChange={setModelsDirty}
              onSavingChange={setModelsSaving}
              saveRef={modelsSaveRef}
              resetRef={modelsResetRef}
            />
          )}

          {tab === 'quota' && (
            <QuotaTab
              active={activePane}
              subTab={quotaSubTab}
              onSubTabChange={setQuotaSubTab}
              selfHostId={serverInfo?.hostId}
              selfDeviceName={settings?.node?.name || settings?.onboarding?.deviceName}
              nodes={nodes}
              clusterRefreshSeq={clusterRefreshSeq}
              lang={lang}
              onToast={onToast}
              onOpenModels={onSelectTab ? handleOpenModelsEngines : undefined}
              onOpenNotifications={onSelectTab ? handleOpenGeneralTab : undefined}
            />
          )}

          {tab === 'context' && (
            <ContextTab
              active={activePane}
              subTab={contextSubTab}
              onSubTabChange={setContextSubTab}
              showDeveloperSettings={resolvedUiMode.showDeveloperSettings}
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
              onDirtyChange={setContextDirty}
              onSavingChange={setContextSaving}
              saveRef={contextSaveRef}
              resetRef={contextResetRef}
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
              localEmbedEvent={localEmbedEvent}
              lang={lang}
              onToast={onToast}
              onConfirm={onConfirm}
              onSettingsUpdated={onSettingsUpdated}
              onReloadSettings={onReloadSettings}
              onLoadModels={onLoadModels}
              onOpenModelsSettings={onSelectTab ? handleOpenModelsRouting : undefined}
              onDirtyChange={setMemoryDirty}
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
              nodes={nodes}
              lang={lang}
              onToast={onToast}
              onConfirm={onConfirm}
            />
          )}

          {tab === 'remote' && (
            <NetworkTab
              active={activePane}
              subTab={remoteSubTab}
              onSubTabChange={setRemoteSubTab}
              settings={settings}
              clientSameHost={serverInfo?.clientSameHost}
              clusterRefreshSeq={clusterRefreshSeq}
              focusPeerRequest={focusPeerRequest}
              nodesFromEvents={nodesFromEvents}
              lang={lang}
              onToast={onToast}
              onConfirm={onConfirm}
              onSettingsUpdated={onSettingsUpdated}
              onOpenDesktopTarget={onOpenDesktopTarget}
              onManagePeerHarnesses={onSelectTab ? handleManagePeerHarnesses : undefined}
              onClusterJoined={onClusterJoined}
            />
          )}

          {tab === 'desktop' && (
            <DesktopTab
              active={activePane}
              settings={settings}
              selfHostId={serverInfo?.hostId}
              clientSameHost={serverInfo?.clientSameHost}
              models={models}
              modelNames={modelNames}
              lang={lang}
              onToast={onToast}
              onSettingsUpdated={onSettingsUpdated}
              onLoadModels={onLoadModels}
              onPreloadAllModels={preloadAllModels}
              onOpenDesktopTarget={onOpenDesktopTarget}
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
