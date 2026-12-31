import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  ClusterStatus,
  ConfirmOptions,
  HostSettingsData,
  LocalEmbedStatusEvent,
  MeshPeerView,
  MeshStatus,
  NodeInfo,
  PriorityTier,
  ResolvedLang,
  ServerInfo,
  SettingsData,
  TailcatStatus,
  UpdateStatus,
} from '../../types';
import {
  api,
  fetchHostSettings,
  fetchTailcat,
  patchHostSettings,
  saveTailcat,
} from '../../lib/api';
import {
  fetchMeshStatus,
  setPeerScheduleMode,
} from '../../lib/apiMesh';
import { translate } from '../../lib/i18n';
import { DeviceHarnessesCard } from './DeviceHarnessesCard';
import { DevicesMatrixCard } from './DevicesMatrixCard';
import { HostDesktopSection } from './HostDesktopSection';
import { HostMaintenanceSection } from './HostMaintenanceSection';
import { HostNetworkSection } from './HostNetworkSection';
import { IPv6DirectWarningsCard } from './IPv6DirectWarningsCard';
import { MeshInviteCard } from './MeshInviteCard';

export type DevicesHostSubTab = 'node' | 'desktop' | 'network' | 'maintenance';
export type DevicesRequestedSubTab = 'overview' | DevicesHostSubTab;

interface DeviceManagementTabProps {
  active: boolean;
  requestedSubTab?: { seq: number; sub: DevicesRequestedSubTab; hostId?: string } | null;
  showDeveloperSettings: boolean;
  settings: SettingsData | null;
  serverInfo: ServerInfo | null;
  updateStatus: UpdateStatus | null;
  canCheckUpdate: boolean;
  canApplyUpdate: boolean;
  localEmbedEvent: LocalEmbedStatusEvent | null;
  clusterRefreshSeq?: number;
  focusPeerRequest?: { seq: number; peerId: string } | null;
  nodesFromEvents: NodeInfo[] | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  onReloadSettings: (fresh?: boolean) => Promise<SettingsData>;
  onReloadBots: () => Promise<void>;
  onResetModels: () => void;
  onOpenDesktopTarget: (target: string) => void;
  onClusterJoined?: () => Promise<void> | void;
}

const PRIORITY_TIERS: readonly { id: PriorityTier; labelKey: string }[] = [
  { id: 'primary', labelKey: 'nodePriorityPrimary' },
  { id: 'standard', labelKey: 'nodePriorityStandard' },
  { id: 'on_demand', labelKey: 'nodePriorityOnDemand' },
  { id: 'client_only', labelKey: 'nodePriorityClientOnly' },
];

export const DeviceManagementTab: React.FC<DeviceManagementTabProps> = ({
  active,
  requestedSubTab,
  showDeveloperSettings,
  settings,
  serverInfo,
  updateStatus,
  canCheckUpdate,
  canApplyUpdate,
  localEmbedEvent,
  clusterRefreshSeq = 0,
  focusPeerRequest = null,
  nodesFromEvents,
  lang,
  onToast,
  onConfirm,
  onSettingsUpdated,
  onReloadSettings,
  onReloadBots,
  onResetModels,
  onOpenDesktopTarget,
  onClusterJoined,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const selfHostId = serverInfo?.hostId || '';

  const [selectedTarget, setSelectedTarget] = useState<string>('overview');
  const [hostSubTab, setHostSubTab] = useState<DevicesHostSubTab>('node');
  const [clusterStatus, setClusterStatus] = useState<ClusterStatus | null>(null);
  const [meshStatus, setMeshStatus] = useState<MeshStatus | null>(settings?.mesh ?? null);
  const [meshPeers, setMeshPeers] = useState<MeshPeerView[]>([]);
  const [localClusterRefresh, setLocalClusterRefresh] = useState(0);
  const [tailcatState, setTailcatState] = useState<string | undefined>(undefined);
  const [remoteBusy, setRemoteBusy] = useState(false);
  const [meshInviteResetSeq, setMeshInviteResetSeq] = useState(0);

  // Per-host settings state
  const [hostSettings, setHostSettings] = useState<HostSettingsData | null>(null);
  const [renameDraft, setRenameDraft] = useState('');
  const [renameSaving, setRenameSaving] = useState(false);
  const [tierDraft, setTierDraft] = useState<string>('standard');
  const [weightDraft, setWeightDraft] = useState<string>('100');
  const [prioSaving, setPrioSaving] = useState(false);
  const [scheduleSaving, setScheduleSaving] = useState(false);
  const [nodeErr, setNodeErr] = useState('');

  useEffect(() => {
    if (nodesFromEvents) setLocalClusterRefresh((n) => n + 1);
  }, [nodesFromEvents]);

  useEffect(() => {
    if (settings?.mesh) setMeshStatus(settings.mesh);
  }, [settings?.mesh]);

  const loadCluster = useCallback(async () => {
    try {
      const [cl, ms] = await Promise.all([
        api<ClusterStatus>('/api/cluster/status'),
        fetchMeshStatus().catch(() => null),
      ]);
      setClusterStatus(cl);
      if (ms) setMeshStatus(ms);
      if (cl.peers && cl.peers.length > 0) setMeshPeers(cl.peers);
    } catch {}
  }, []);

  useEffect(() => {
    if (!active) return;
    void loadCluster();
    fetchTailcat()
      .then((tc: TailcatStatus) => setTailcatState(tc.state))
      .catch(() => {});
  }, [active, clusterRefreshSeq, localClusterRefresh, loadCluster]);

  // Build deduplicated host options
  const hostOptions = useMemo(() => {
    const map = new Map<string, { id: string; name: string; isSelf: boolean; online: boolean; scheduleMode: string; priorityTier?: string; priorityWeight?: number }>();
    for (const p of meshPeers) {
      if (p.scheduleMode === 'client_only' && !p.isSelf) continue;
      if (p.isSelf || p.sourceKind === 'host') {
        map.set(p.id, {
          id: p.id,
          name: p.name || p.id,
          isSelf: Boolean(p.isSelf),
          online: Boolean(p.online || p.isSelf),
          scheduleMode: p.scheduleMode || 'auto',
          priorityTier: p.priorityTier,
          priorityWeight: p.priorityWeight,
        });
      }
    }
    for (const h of clusterStatus?.hosts || []) {
      if (!map.has(h.hostId)) {
        map.set(h.hostId, {
          id: h.hostId,
          name: h.name || h.hostId,
          isSelf: Boolean(h.isSelf),
          online: Boolean(h.online || h.isSelf),
          scheduleMode: h.priorityTier === 'on_demand' ? 'on_demand' : 'auto',
          priorityTier: h.priorityTier,
          priorityWeight: h.priorityWeight,
        });
      }
    }
    if (selfHostId && !map.has(selfHostId)) {
      map.set(selfHostId, {
        id: selfHostId,
        name: settings?.node?.name || settings?.onboarding?.deviceName || selfHostId,
        isSelf: true,
        online: true,
        scheduleMode: settings?.node?.priorityTier === 'on_demand' ? 'on_demand' : 'auto',
        priorityTier: settings?.node?.priorityTier,
        priorityWeight: settings?.node?.priorityWeight,
      });
    }
    return Array.from(map.values()).sort((a, b) => Number(b.isSelf) - Number(a.isSelf) || a.name.localeCompare(b.name));
  }, [meshPeers, clusterStatus?.hosts, selfHostId, settings?.node, settings?.onboarding?.deviceName]);

  const effectiveSelfId = useMemo(
    () => hostOptions.find((h) => h.isSelf)?.id || selfHostId || hostOptions[0]?.id || '',
    [hostOptions, selfHostId],
  );

  // Handle requested subtab navigation (e.g. from legacy aliases or cross-links)
  useEffect(() => {
    if (!requestedSubTab) return;
    if (requestedSubTab.sub === 'overview') {
      setSelectedTarget('overview');
      return;
    }
    const targetId = requestedSubTab.hostId || (selectedTarget !== 'overview' ? selectedTarget : effectiveSelfId);
    if (targetId) {
      setSelectedTarget(targetId);
    }
    setHostSubTab(requestedSubTab.sub);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [requestedSubTab]);

  const selectedHost = useMemo(
    () => (selectedTarget === 'overview' ? null : hostOptions.find((h) => h.id === selectedTarget) || null),
    [selectedTarget, hostOptions],
  );
  const selectedIsSelf = Boolean(selectedHost?.isSelf || (selectedTarget !== 'overview' && selectedTarget === selfHostId));
  const selectedOffline = Boolean(selectedHost && !selectedHost.online && !selectedIsSelf);
  const selectedHostName = selectedHost?.name || (selectedTarget !== 'overview' ? selectedTarget : '');
  const selectedPeerFull = useMemo(
    () => (selectedTarget === 'overview' ? null : meshPeers.find((p) => p.id === selectedTarget) || null),
    [selectedTarget, meshPeers],
  );
  const selectedComputeSummary = useMemo(() => {
    if (!selectedPeerFull) return '';
    const parts: string[] = [];
    if (selectedPeerFull.hasDiscreteGpu) {
      parts.push(selectedPeerFull.gpuName || t('modelHostDiscreteGpu'));
    }
    if (selectedPeerFull.memoryGb && selectedPeerFull.memoryGb > 0) {
      parts.push(`${selectedPeerFull.memoryGb} GB RAM`);
    }
    parts.push(selectedPeerFull.onBattery ? t('modelHostPowerBattery') : t('modelHostPowerAC'));
    return parts.join(' · ');
  }, [selectedPeerFull, t]);
  const selectedIsRecommendedPrimary = Boolean(
    selectedPeerFull?.recommendedModelHost ||
      (clusterStatus?.recommendedModelHostId &&
        selectedTarget !== 'overview' &&
        clusterStatus.recommendedModelHostId.toLowerCase() === selectedTarget.toLowerCase()),
  );

  const loadSelectedHostSettings = useCallback(async (hostId: string) => {
    setNodeErr('');
    try {
      const hs = await fetchHostSettings(hostId);
      setHostSettings(hs);
      const nameVal = hs.name || hs.node?.name || '';
      const tierVal = hs.node?.priorityTier || 'standard';
      const weightVal = hs.node?.priorityWeight ?? 100;
      setRenameDraft(nameVal);
      setTierDraft(String(tierVal));
      setWeightDraft(String(weightVal));
    } catch {
      setHostSettings(null);
    }
  }, []);

  useEffect(() => {
    if (!active || selectedTarget === 'overview') return;
    setRenameDraft(selectedHost?.name || '');
    setTierDraft(String(selectedHost?.priorityTier || (selectedIsSelf ? settings?.node?.priorityTier : '') || 'standard'));
    setWeightDraft(String(selectedHost?.priorityWeight ?? (selectedIsSelf ? settings?.node?.priorityWeight : undefined) ?? 100));
    if (!selectedOffline) {
      void loadSelectedHostSettings(selectedTarget);
    } else {
      setHostSettings(null);
    }
  }, [active, selectedTarget, selectedOffline, selectedIsSelf, selectedHost?.name, selectedHost?.priorityTier, selectedHost?.priorityWeight, settings?.node?.priorityTier, settings?.node?.priorityWeight, loadSelectedHostSettings]);

  const handleSaveRename = async () => {
    if (selectedTarget === 'overview' || selectedOffline || renameSaving) return;
    const trimmed = renameDraft.trim();
    if (!trimmed) return;
    setRenameSaving(true);
    setNodeErr('');
    try {
      const updated = await patchHostSettings({ node: { name: trimmed } }, selectedTarget);
      setHostSettings(updated);
      onToast(t('nodeRenameSaved'));
      await loadCluster();
      if (selectedIsSelf) await onReloadSettings(true).catch(() => {});
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setNodeErr(e.message);
    } finally {
      setRenameSaving(false);
    }
  };

  const handleSavePriority = async () => {
    if (selectedTarget === 'overview' || selectedOffline || prioSaving) return;
    const parsedWeight = Number.parseInt(weightDraft.trim(), 10);
    const weight = Number.isFinite(parsedWeight) ? Math.max(1, Math.min(1000, parsedWeight)) : 100;
    setPrioSaving(true);
    setNodeErr('');
    try {
      const updated = await patchHostSettings(
        {
          node: { priorityTier: tierDraft as PriorityTier, priorityWeight: weight },
        },
        selectedTarget,
      );
      setHostSettings(updated);
      setWeightDraft(String(weight));
      onToast(t('nodeSettingsSaved'));
      await loadCluster();
      if (selectedIsSelf) await onReloadSettings(true).catch(() => {});
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setNodeErr(e.message);
    } finally {
      setPrioSaving(false);
    }
  };

  const handleScheduleModeChange = async (mode: 'auto' | 'on_demand') => {
    if (selectedTarget === 'overview' || selectedOffline || scheduleSaving) return;
    setScheduleSaving(true);
    setNodeErr('');
    try {
      await setPeerScheduleMode(selectedTarget, mode);
      await loadCluster();
      onToast(t('settingsSavedToast'));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setNodeErr(e.message);
    } finally {
      setScheduleSaving(false);
    }
  };

  const handleSelectHostFromOverview = useCallback((hostId: string) => {
    setSelectedTarget(hostId);
    setHostSubTab('node');
  }, []);

  return (
    <div id="sTabDevices" className="tab-pane tab-anim">
      <p className="set-scope-hint">{t('scopeHintNode')}</p>

      <section className="set-card set-card-rows" id="sDevicesTargetBar">
        <div className="set-row">
          <div className="set-row-main">
            <label htmlFor="sDevicesTargetSelect" className="set-row-lbl">{t('devicesTargetLabel')}</label>
          </div>
          <div className="set-row-ctrl">
            <select
              id="sDevicesTargetSelect"
              value={selectedTarget}
              onChange={(e) => setSelectedTarget(e.target.value)}
            >
              <option value="overview">{t('devicesTargetOverview')}</option>
              {hostOptions.map((h) => {
                const badges: string[] = [];
                if (h.isSelf) badges.push(t('devicesCurrentConnectedBadge'));
                if (!h.online && !h.isSelf) badges.push(t('offline'));
                const label = badges.length > 0 ? `${h.name} (${badges.join(' · ')})` : h.name;
                return (
                  <option key={h.id} value={h.id}>
                    {label}
                  </option>
                );
              })}
            </select>
          </div>
        </div>
      </section>

      {selectedTarget === 'overview' ? (
        <div className="set-stack">
          <DevicesMatrixCard
            active={active}
            mesh={meshStatus}
            clientSameHost={serverInfo?.clientSameHost}
            refreshSeq={clusterRefreshSeq + localClusterRefresh}
            focusPeerRequest={focusPeerRequest}
            lang={lang}
            onToast={onToast}
            onConfirm={onConfirm}
            onOpenDesktopTarget={onOpenDesktopTarget}
            onClusterJoined={onClusterJoined}
            onMeshLeft={() => {
              setMeshInviteResetSeq((n) => n + 1);
              fetchMeshStatus()
                .then((st) => setMeshStatus(st))
                .catch(() => {});
            }}
            onScheduleChanged={() => {
              api<SettingsData>('/api/settings')
                .then((s) => {
                  if (s.mesh) setMeshStatus(s.mesh);
                  onSettingsUpdated(s);
                })
                .catch(() => {});
            }}
            onPeersChange={setMeshPeers}
            onSelectTargetDevice={handleSelectHostFromOverview}
            onManageHarnesses={handleSelectHostFromOverview}
          />
          <IPv6DirectWarningsCard
            warnings={meshStatus?.ipv6DirectWarnings}
            lang={lang}
            onToast={onToast}
          />
          <MeshInviteCard
            active={active && selectedTarget === 'overview'}
            resetSeq={meshInviteResetSeq}
            tailcatState={tailcatState}
            remoteBusy={remoteBusy}
            onEnableRemote={() => {
              void (async () => {
                setRemoteBusy(true);
                try {
                  const res = await saveTailcat({ enabled: true });
                  setTailcatState(res.state);
                  onToast(t('remoteEnabledToast'));
                } catch (e) {
                  if (e instanceof Error && e.message !== 'unauthorized') onToast(e.message);
                } finally {
                  setRemoteBusy(false);
                }
              })();
            }}
            lang={lang}
            onToast={onToast}
          />
        </div>
      ) : (
        <div className="set-stack">
          <div className={`note devices-target-banner${selectedOffline ? ' compat-note-warn' : ''}`} id="sDevicesHostBanner">
            <div className="compat-note-row">
              <span>
                {selectedOffline
                  ? t('devicesOfflineReadOnlyHint', { name: selectedHostName })
                  : t('devicesRemoteManagedHint', { name: selectedHostName })}
                {selectedComputeSummary ? ` · ${selectedComputeSummary}` : ''}
              </span>
              <div className="row-inline-sm">
                {selectedIsRecommendedPrimary && <span className="mp ok">{t('modelHostRecommendedBadge')}</span>}
                {selectedIsSelf && <span className="mp ok">{t('devicesCurrentConnectedBadge')}</span>}
              </div>
            </div>
          </div>

          <div className="set-sub-bar" role="tablist" aria-label={t('tabDeviceMgmt')}>
            <button
              type="button"
              id="sDevSubNode"
              role="tab"
              aria-selected={hostSubTab === 'node'}
              className={`set-sub-btn${hostSubTab === 'node' ? ' on' : ''}`}
              onClick={() => setHostSubTab('node')}
            >
              {t('devicesSubNode')}
            </button>
            <button
              type="button"
              id="sDevSubDesktop"
              role="tab"
              aria-selected={hostSubTab === 'desktop'}
              className={`set-sub-btn${hostSubTab === 'desktop' ? ' on' : ''}`}
              onClick={() => setHostSubTab('desktop')}
            >
              {t('devicesSubDesktop')}
            </button>
            <button
              type="button"
              id="sDevSubNetwork"
              role="tab"
              aria-selected={hostSubTab === 'network'}
              className={`set-sub-btn${hostSubTab === 'network' ? ' on' : ''}`}
              onClick={() => setHostSubTab('network')}
            >
              {t('devicesSubNetwork')}
            </button>
            <button
              type="button"
              id="sDevSubMaintenance"
              role="tab"
              aria-selected={hostSubTab === 'maintenance'}
              className={`set-sub-btn${hostSubTab === 'maintenance' ? ' on' : ''}`}
              onClick={() => setHostSubTab('maintenance')}
            >
              {t('devicesSubMaintenance')}
            </button>
          </div>

          {hostSubTab === 'node' && (
            <div className="set-stack">
              <div className="set-group">
                <div className="set-group-hd">
                  <h2>{t('devicesRoleAndPriority')}</h2>
                </div>
                <section className="set-card set-card-rows">
                  <div className="set-row">
                    <div className="set-row-main">
                      <label htmlFor="sNodeRenameInput" className="set-row-lbl">{t('nodeRenameLabel')}</label>
                    </div>
                    <div className="set-row-ctrl">
                      <input
                        id="sNodeRenameInput"
                        type="text"
                        placeholder={t('nodeRenamePlaceholder')}
                        disabled={selectedOffline || renameSaving}
                        value={renameDraft}
                        onChange={(e) => setRenameDraft(e.target.value)}
                      />
                      <button
                        type="button"
                        id="sNodeRenameSave"
                        className="mp go"
                        disabled={selectedOffline || renameSaving || !renameDraft.trim()}
                        onClick={() => void handleSaveRename()}
                      >
                        {renameSaving ? t('saving') : t('save')}
                      </button>
                    </div>
                  </div>

                  <div className="set-row">
                    <div className="set-row-main">
                      <label htmlFor="sNodePriorityTier" className="set-row-lbl">{t('nodePriorityLabel')}</label>
                      <span className="set-row-sub">{t('nodePriorityHint')}</span>
                    </div>
                    <div className="set-row-ctrl">
                      <select
                        id="sNodePriorityTier"
                        disabled={selectedOffline || prioSaving}
                        value={tierDraft}
                        onChange={(e) => setTierDraft(e.target.value)}
                      >
                        {PRIORITY_TIERS.map((pt) => (
                          <option key={pt.id} value={pt.id}>{t(pt.labelKey)}</option>
                        ))}
                      </select>
                    </div>
                  </div>

                  <div className="set-row">
                    <div className="set-row-main">
                      <label htmlFor="sNodePriorityWeight" className="set-row-lbl">{t('nodePriorityWeightLabel')}</label>
                      <span className="set-row-sub">{t('nodePriorityWeightHint')}</span>
                    </div>
                    <div className="set-row-ctrl">
                      <input
                        id="sNodePriorityWeight"
                        type="number"
                        className="mono"
                        min={1}
                        max={1000}
                        disabled={selectedOffline || prioSaving}
                        value={weightDraft}
                        onChange={(e) => setWeightDraft(e.target.value)}
                      />
                      <button
                        type="button"
                        id="sNodePrioritySave"
                        className="mp go"
                        disabled={selectedOffline || prioSaving}
                        onClick={() => void handleSavePriority()}
                      >
                        {prioSaving ? t('saving') : t('save')}
                      </button>
                    </div>
                  </div>

                  {selectedHost && selectedHost.scheduleMode !== 'client_only' && (
                    <div className="set-row">
                      <div className="set-row-main">
                        <span className="set-row-lbl">{t('meshScheduleSection')}</span>
                      </div>
                      <div className="set-row-ctrl">
                        <div className="mem-scope-seg" role="group" aria-label={t('meshScheduleSection')}>
                          <button
                            type="button"
                            className={`mp${selectedHost.scheduleMode === 'auto' ? ' on' : ''}`}
                            disabled={selectedOffline || scheduleSaving || selectedHost.scheduleMode === 'auto'}
                            onClick={() => void handleScheduleModeChange('auto')}
                          >
                            {t('meshScheduleAuto')}
                          </button>
                          <button
                            type="button"
                            className={`mp${selectedHost.scheduleMode === 'on_demand' ? ' on' : ''}`}
                            disabled={selectedOffline || scheduleSaving || selectedHost.scheduleMode === 'on_demand'}
                            onClick={() => void handleScheduleModeChange('on_demand')}
                          >
                            {t('meshScheduleOnDemand')}
                          </button>
                        </div>
                      </div>
                    </div>
                  )}
                </section>
                {nodeErr && <div className="msg-err">{nodeErr}</div>}
              </div>

              <DeviceHarnessesCard
                active={active && hostSubTab === 'node'}
                peers={meshPeers}
                selectedScope={selectedTarget}
                onScopeChange={() => {}}
                hideScopeSelector
                hideCustomAcp
                settings={settings}
                lang={lang}
                onToast={onToast}
                onSettingsUpdated={onSettingsUpdated}
                onResetModels={onResetModels}
                onOpenDesktopTarget={onOpenDesktopTarget}
              />
            </div>
          )}

          {hostSubTab === 'desktop' && (
            <HostDesktopSection
              active={active && hostSubTab === 'desktop'}
              hostId={selectedTarget}
              hostName={selectedHostName}
              isSelf={selectedIsSelf}
              readOnly={selectedOffline}
              hostSettings={hostSettings}
              lang={lang}
              onToast={onToast}
              onHostSettingsUpdated={setHostSettings}
              onReloadGlobalSettings={() => onReloadSettings(true)}
              onOpenDesktopTarget={onOpenDesktopTarget}
            />
          )}

          {hostSubTab === 'network' && (
            <HostNetworkSection
              active={active && hostSubTab === 'network'}
              hostId={selectedTarget}
              isSelf={selectedIsSelf}
              readOnly={selectedOffline}
              hostSettings={hostSettings}
              peers={meshPeers}
              settings={settings}
              clientSameHost={serverInfo?.clientSameHost}
              lang={lang}
              onToast={onToast}
              onConfirm={onConfirm}
              onSettingsUpdated={onSettingsUpdated}
              onHostAllowPeerAccessChange={(val) =>
                setHostSettings((prev) => ({
                  ...(prev || {}),
                  allowPeerAccess: val,
                  intranet: { ...(prev?.intranet || { allowPeerAccess: val }), allowPeerAccess: val },
                }))
              }
            />
          )}

          {hostSubTab === 'maintenance' && (
            <HostMaintenanceSection
              active={active && hostSubTab === 'maintenance'}
              hostId={selectedTarget}
              hostName={selectedHostName}
              isSelf={selectedIsSelf}
              readOnly={selectedOffline}
              showDeveloperSettings={showDeveloperSettings}
              peerCount={hostOptions.length}
              settings={settings}
              hostSettings={hostSettings}
              serverInfo={serverInfo}
              selfUpdateStatus={updateStatus}
              canCheckUpdate={canCheckUpdate}
              canApplyUpdate={canApplyUpdate}
              localEmbedEvent={localEmbedEvent}
              lang={lang}
              onToast={onToast}
              onConfirm={onConfirm}
              onHostSettingsUpdated={setHostSettings}
              onSettingsUpdated={onSettingsUpdated}
              onReloadSettings={onReloadSettings}
              onReloadBots={onReloadBots}
            />
          )}
        </div>
      )}
    </div>
  );
};
