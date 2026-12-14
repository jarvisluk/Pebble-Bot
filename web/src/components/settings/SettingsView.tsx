import React, { useCallback, useEffect, useRef, useState } from 'react';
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
  UpdateStatus,
} from '../../types';
import { api } from '../../lib/api';
import { isHarnessAvailableInMesh } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { shallowPropsEqual } from '../../lib/reactMemo';
import type { ViewDir, ViewState } from '../../lib/useViewTransition';
import { ContextTab, type ContextSubTab } from './ContextTab';
import { DesktopTab } from './DesktopTab';
import { GeneralTab } from './GeneralTab';
import { MemoryTab } from './MemoryTab';
import { ModelsTab } from './ModelsTab';
import { NetworkTab } from './NetworkTab';
import { ProjectsTab } from './ProjectsTab';
import { RoutinesTab } from './RoutinesTab';
import { VaultTab } from './VaultTab';
import type { CacheProbeEvent } from './CacheWindowsCard';

interface SettingsViewProps {
  hidden: boolean;
  viewState: ViewState;
  viewDir: ViewDir;
  viewAnim: boolean;
  tab: SettingsTab;
  onSelectTab?: (tab: SettingsTab) => void;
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
  onSaveUpdateConfig: (patch: { autoCheck?: boolean; autoFollowPeers?: boolean; interval?: string; channel?: string }) => Promise<void>;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onSettingsUpdated: (s: SettingsData) => void;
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

const SettingsViewInner: React.FC<SettingsViewProps> = ({
  hidden,
  viewState,
  viewDir,
  viewAnim,
  tab,
  onSelectTab,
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
  const [contextDirty, setContextDirty] = useState(false);
  const [memoryDirty, setMemoryDirty] = useState(false);
  const [desktopDirty, setDesktopDirty] = useState(false);
  const [modelsSaving, setModelsSaving] = useState(false);
  const [contextSaving, setContextSaving] = useState(false);
  const [contextSubTab, setContextSubTab] = useState<ContextSubTab>('policy');

  const modelsSaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const modelsResetRef = useRef<(() => void) | null>(null);
  const contextSaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const contextResetRef = useRef<(() => void) | null>(null);
  const memorySaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const memoryResetRef = useRef<(() => void) | null>(null);
  const desktopSaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const desktopResetRef = useRef<(() => void) | null>(null);

  const activeDirty =
    tab === 'models'
      ? modelsDirty
      : tab === 'context'
        ? contextDirty
        : tab === 'memory'
          ? memoryDirty
          : tab === 'desktop'
            ? desktopDirty
            : false;

  useEffect(() => {
    onDirtyChange?.(activeDirty);
  }, [activeDirty, onDirtyChange]);

  const activeSave = useCallback(async (): Promise<boolean> => {
    if (tab === 'models' && modelsSaveRef.current) return modelsSaveRef.current();
    if (tab === 'context' && contextSaveRef.current) return contextSaveRef.current();
    if (tab === 'memory' && memorySaveRef.current) return memorySaveRef.current();
    if (tab === 'desktop' && desktopSaveRef.current) return desktopSaveRef.current();
    return true;
  }, [tab]);

  const activeReset = useCallback(() => {
    modelsResetRef.current?.();
    contextResetRef.current?.();
    memoryResetRef.current?.();
    desktopResetRef.current?.();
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
    [onLoadModels]
  );

  const titleKey =
    tab === 'vault'
      ? 'tabVault'
      : tab === 'projects'
        ? 'tabProjects'
      : tab === 'routines'
        ? 'tabRoutines'
        : tab === 'remote'
          ? 'tabRemote'
          : tab === 'desktop'
            ? 'tabDesktop'
            : tab === 'memory'
              ? 'tabMemory'
              : tab === 'context'
                ? 'tabContext'
                : tab === 'general'
                  ? 'tabGeneral'
                  : 'tabModels';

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
          {(tab === 'models' || (tab === 'context' && (contextSubTab === 'policy' || contextDirty))) && (
            <button
              type="button"
              id="settingsSubmit"
              className="btn go set-save"
              disabled={tab === 'models' ? !modelsDirty || modelsSaving : !contextDirty || contextSaving}
              onClick={() => void (tab === 'models' ? modelsSaveRef.current?.() : contextSaveRef.current?.())}
            >
              {(tab === 'models' ? modelsSaving : contextSaving) ? t('saving') : t('saveConfig')}
            </button>
          )}
        </div>
      </div>

      <div className="scroll">
        <div id="settingsForm" className="set-body">
          {tab === 'general' && (
            <GeneralTab
              lang={lang}
              langPref={langPref}
              themePref={themePref}
              bots={bots}
              primaryBotId={settings?.primaryBotId || ''}
              defaultRunningSendMode={settings?.defaultRunningSendMode || 'steer'}
              serverInfo={serverInfo}
              updateStatus={updateStatus}
              updateChecking={updateChecking}
              canCheckUpdate={canCheckUpdate}
              canApplyUpdate={canApplyUpdate}
              onThemeChange={onThemeChange}
              onLangChange={onLangChange}
              onPrimaryBotChange={async (botId) => {
                try {
                  const updated = await api<SettingsData>('/api/settings', {
                    method: 'PATCH',
                    body: { primaryBotId: botId },
                  });
                  onSettingsUpdated(updated);
                  await onReloadBots();
                } catch (e) {
                  if (e instanceof Error && e.message !== 'unauthorized') {
                    onToast(e.message);
                  }
                }
              }}
              onRunningSendModeChange={async (mode) => {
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
              }}
              onCheckUpdates={onCheckUpdates}
              onApplyUpdate={onApplyUpdate}
              onCancelUpdate={onCancelUpdate}
              onSaveUpdateConfig={onSaveUpdateConfig}
              onReopenUnbox={onReopenUnbox}
              onConfirm={onConfirm}
              onToast={onToast}
              onReloadBots={onReloadBots}
            />
          )}
          {tab === 'models' && (
            <ModelsTab
              active={activePane}
              bots={bots}
              settings={settings}
              models={models}
              modelNames={modelNames}
              lang={lang}
              onToast={onToast}
              onSettingsUpdated={onSettingsUpdated}
              onReloadBots={onReloadBots}
              onLoadModels={onLoadModels}
              onOpenDevicesTab={onSelectTab ? () => onSelectTab('remote') : undefined}
              onDirtyChange={setModelsDirty}
              onSavingChange={setModelsSaving}
              saveRef={modelsSaveRef}
              resetRef={modelsResetRef}
            />
          )}
          {tab === 'context' && (
            <ContextTab
              active={activePane}
              subTab={contextSubTab}
              onSubTabChange={setContextSubTab}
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
              onOpenModelsSettings={onSelectTab ? () => onSelectTab('models') : undefined}
              onDirtyChange={setMemoryDirty}
              saveRef={memorySaveRef}
              resetRef={memoryResetRef}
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
              onToast={onToast}
              onConfirm={onConfirm}
              onLoadModels={onLoadModels}
              onInspectTask={onInspectTask}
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
              onDirtyChange={setDesktopDirty}
              saveRef={desktopSaveRef}
              resetRef={desktopResetRef}
            />
          )}
          {tab === 'remote' && (
            <NetworkTab
              active={activePane}
              settings={settings}
              clientSameHost={serverInfo?.clientSameHost}
              clusterRefreshSeq={clusterRefreshSeq}
              nodesFromEvents={nodesFromEvents}
              lang={lang}
              onToast={onToast}
              onConfirm={onConfirm}
              onSettingsUpdated={onSettingsUpdated}
              onResetModels={onResetModels}
              onOpenDesktopTarget={onOpenDesktopTarget}
              onClusterJoined={onClusterJoined}
            />
          )}
          {tab === 'projects' && (
            <ProjectsTab
              active={activePane}
              projectRefreshSeq={projectRefreshSeq}
              nodes={nodes}
              lang={lang}
              onToast={onToast}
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
