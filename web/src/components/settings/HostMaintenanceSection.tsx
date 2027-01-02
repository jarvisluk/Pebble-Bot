import React, { useCallback, useEffect, useRef, useState } from 'react';
import type {
  ConfirmOptions,
  HostSettingsData,
  LocalASRModelInfo,
  LocalASRStatus,
  LocalEmbedModelInfo,
  LocalEmbedStatus,
  LocalEmbedStatusEvent,
  MemoryStatus,
  ResolvedLang,
  ServerInfo,
  SettingsData,
  UpdateStatus,
  VaultInstallAgentResult,
  VaultStatus,
  VoiceASRTestResult,
} from '../../types';
import {
  APIError,
  api,
  applyUpdate,
  cancelLocalASR,
  cancelLocalEmbed,
  cancelUpdate,
  checkUpdate,
  fetchLocalASRStatus,
  fetchLocalEmbedStatus,
  fetchUpdateStatus,
  installLocalASR,
  installLocalEmbed,
  patchHostSettings,
  safeHttpsUrl,
  saveUpdateConfig,
  stopLocalASR,
  stopLocalEmbed,
  uninstallLocalASR,
  uninstallLocalEmbed,
} from '../../lib/api';
import {
  fetchVaultStatus,
  installVaultExternalAgent,
  updateVaultConfig,
} from '../../lib/apiVault';
import {
  executeWithOwnerAuth,
  formatOwnerAuthError,
  isRemoteWebContext,
} from '../../lib/ownerAuth';
import { createBrowserTimerLifecycleEnv, startVisibilityAwarePoll } from '../../lib/timerLifecycleCore';
import { translate } from '../../lib/i18n';
import { DEFAULT_LOCAL_EMBED_IDLE_SEC, MAX_LOCAL_EMBED_IDLE_SEC } from '../../lib/localEmbed';
import { fetchMemoryStatus } from '../../lib/memoryApi';
import { formatMonthDayTime } from '../../lib/theme';
import { LocalEmbedSection } from '../memory/LocalEmbedSection';
import { LocalASRSection } from './LocalASRSection';

interface HostMaintenanceSectionProps {
  active: boolean;
  hostId: string;
  hostName: string;
  isSelf: boolean;
  readOnly: boolean;
  settings?: SettingsData | null;
  hostSettings: HostSettingsData | null;
  serverInfo: ServerInfo | null;
  selfUpdateStatus: UpdateStatus | null;
  canCheckUpdate: boolean;
  canApplyUpdate: boolean;
  localEmbedEvent: LocalEmbedStatusEvent | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onHostSettingsUpdated: (next: HostSettingsData) => void;
  onSettingsUpdated?: (s: SettingsData) => void;
  onReloadSettings?: (fresh?: boolean) => Promise<unknown>;
}

export const HostMaintenanceSection: React.FC<HostMaintenanceSectionProps> = ({
  active,
  hostId,
  hostName,
  isSelf,
  readOnly,
  settings,
  hostSettings,
  serverInfo,
  selfUpdateStatus,
  canCheckUpdate,
  canApplyUpdate,
  localEmbedEvent,
  lang,
  onToast,
  onConfirm,
  onHostSettingsUpdated,
  onSettingsUpdated,
  onReloadSettings,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  // Host Software Update state
  const [hostUpdate, setHostUpdate] = useState<UpdateStatus | null>(isSelf ? selfUpdateStatus : null);
  const [updateChecking, setUpdateChecking] = useState(false);

  // Local Vector/Embedding Model state
  const [localEmbed, setLocalEmbed] = useState<LocalEmbedStatus | null>(null);
  const [memStatus, setMemStatus] = useState<MemoryStatus | null>(null);
  const [localEmbedLoading, setLocalEmbedLoading] = useState(false);
  const [installingModelId, setInstallingModelId] = useState<string | null>(null);
  const [cancellingInstall, setCancellingInstall] = useState(false);
  const [switchingModelId, setSwitchingModelId] = useState<string | null>(null);
  const [uninstallingModelId, setUninstallingModelId] = useState<string | null>(null);
  const [unloadingServer, setUnloadingServer] = useState(false);
  const [idleSecIn, setIdleSecIn] = useState(String(DEFAULT_LOCAL_EMBED_IDLE_SEC));
  const [mirrorUrlIn, setMirrorUrlIn] = useState('');
  const [embedCfgSaving, setEmbedCfgSaving] = useState(false);
  const [embedErr, setEmbedErr] = useState('');
  const [settingPrimaryEmbed, setSettingPrimaryEmbed] = useState(false);

  // Local ASR Model state
  const [localAsr, setLocalAsr] = useState<LocalASRStatus | null>(null);
  const [localAsrLoading, setLocalAsrLoading] = useState(false);
  const [installingAsrModelId, setInstallingAsrModelId] = useState<string | null>(null);
  const [cancellingAsrInstall, setCancellingAsrInstall] = useState(false);
  const [switchingAsrModelId, setSwitchingAsrModelId] = useState<string | null>(null);
  const [uninstallingAsrModelId, setUninstallingAsrModelId] = useState<string | null>(null);
  const [unloadingAsrServer, setUnloadingAsrServer] = useState(false);
  const [asrIdleSecIn, setAsrIdleSecIn] = useState(String(DEFAULT_LOCAL_EMBED_IDLE_SEC));
  const [asrMirrorUrlIn, setAsrMirrorUrlIn] = useState('');
  const [asrCustomEnabled, setAsrCustomEnabled] = useState(false);
  const [asrCustomBaseUrl, setAsrCustomBaseUrl] = useState('');
  const [asrCustomModel, setAsrCustomModel] = useState('');
  const [asrCustomApiKey, setAsrCustomApiKey] = useState('');
  const [asrClearCustomApiKey, setAsrClearCustomApiKey] = useState(false);
  const [asrCustomTesting, setAsrCustomTesting] = useState(false);
  const [asrCustomTestMsg, setAsrCustomTestMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [asrCfgSaving, setAsrCfgSaving] = useState(false);
  const [asrErr, setAsrErr] = useState('');
  const [settingPrimaryAsr, setSettingPrimaryAsr] = useState(false);

  // Vault Bridge & SSH Agent state
  const [vaultStatus, setVaultStatus] = useState<VaultStatus | null>(null);
  const [vaultBridgeBusy, setVaultBridgeBusy] = useState(false);
  const [vaultBridgeErr, setVaultBridgeErr] = useState('');
  const [installingAgent, setInstallingAgent] = useState(false);
  const [agentInstallInfo, setAgentInstallInfo] = useState<VaultInstallAgentResult | null>(null);
  const [copiedMcp, setCopiedMcp] = useState(false);

  const mountedRef = useRef(true);
  const lastLocalEmbedSeqRef = useRef(0);

  useEffect(() => {
    setVaultBridgeErr('');
    setVaultBridgeBusy(false);
  }, [hostId]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (isSelf && selfUpdateStatus) {
      setHostUpdate(selfUpdateStatus);
    }
  }, [isSelf, selfUpdateStatus]);

  useEffect(() => {
    const rawIdle = hostSettings?.localEmbedPrefs?.idleTimeoutSec;
    const rawMirror = hostSettings?.localEmbedPrefs?.mirrorUrl ?? '';
    setIdleSecIn(typeof rawIdle === 'number' && rawIdle >= 0 ? String(rawIdle) : String(DEFAULT_LOCAL_EMBED_IDLE_SEC));
    setMirrorUrlIn(rawMirror);
    const rawAsrIdle = hostSettings?.localAsr?.idleTimeoutSec ?? hostSettings?.localAsrPrefs?.idleTimeoutSec;
    const rawAsrMirror = hostSettings?.localAsr?.mirrorUrl ?? hostSettings?.localAsrPrefs?.mirrorUrl ?? '';
    setAsrIdleSecIn(typeof rawAsrIdle === 'number' && rawAsrIdle >= 0 ? String(rawAsrIdle) : String(DEFAULT_LOCAL_EMBED_IDLE_SEC));
    setAsrMirrorUrlIn(rawAsrMirror);
    setAsrCustomEnabled(Boolean(hostSettings?.localAsr?.enabled));
    setAsrCustomBaseUrl(hostSettings?.localAsr?.baseUrl ?? '');
    setAsrCustomModel(hostSettings?.localAsr?.model ?? '');
    setAsrCustomApiKey('');
    setAsrClearCustomApiKey(false);
    setAsrCustomTestMsg(null);
  }, [hostId, hostSettings]);

  const loadMaintenanceData = useCallback(async () => {
    if (!hostId || readOnly) return;
    if (canCheckUpdate) {
      fetchUpdateStatus(hostId)
        .then((st) => { if (mountedRef.current) setHostUpdate(st); })
        .catch(() => {});
    }
    setLocalEmbedLoading(true);
    setLocalAsrLoading(true);
    Promise.all([
      fetchLocalEmbedStatus(hostId).catch(() => null),
      fetchLocalASRStatus(hostId).catch(() => null),
      fetchMemoryStatus().catch(() => null),
      fetchVaultStatus(hostId).catch(() => null),
    ])
      .then(([emb, asrSt, ms, vs]) => {
        if (!mountedRef.current) return;
        if (emb) setLocalEmbed(emb);
        if (asrSt) setLocalAsr(asrSt);
        if (ms) setMemStatus(ms);
        if (vs) setVaultStatus(vs);
      })
      .finally(() => {
        if (mountedRef.current) {
          setLocalEmbedLoading(false);
          setLocalAsrLoading(false);
        }
      });
  }, [canCheckUpdate, hostId, readOnly]);

  // Poll remote (or local) host progress while an embed or ASR model download is active.
  useEffect(() => {
    if (!active || readOnly || !hostId) return;
    const embedActive = Boolean(localEmbed?.install?.active);
    const asrActive = Boolean(localAsr?.install?.active);
    if (!embedActive && !asrActive) return;
    return startVisibilityAwarePoll({
      intervalMs: 1200,
      env: createBrowserTimerLifecycleEnv(),
      onPoll: () => {
        if (embedActive) {
          void fetchLocalEmbedStatus(hostId)
            .then((st) => { if (mountedRef.current) setLocalEmbed(st); })
            .catch(() => {});
        }
        if (asrActive) {
          void fetchLocalASRStatus(hostId)
            .then((st) => { if (mountedRef.current) setLocalAsr(st); })
            .catch(() => {});
        }
      },
    });
  }, [active, readOnly, hostId, localEmbed?.install?.active, localAsr?.install?.active]);

  useEffect(() => {
    if (!active) return;
    setAgentInstallInfo(null);
    setEmbedErr('');
    void loadMaintenanceData();
  }, [active, hostId, loadMaintenanceData]);

  useEffect(() => {
    if (!isSelf || !localEmbedEvent || localEmbedEvent.seq === lastLocalEmbedSeqRef.current) return;
    lastLocalEmbedSeqRef.current = localEmbedEvent.seq;
    setLocalEmbed(localEmbedEvent.status);
  }, [isSelf, localEmbedEvent]);

  const handleCheckUpdates = async () => {
    if (readOnly) return;
    setUpdateChecking(true);
    try {
      const st = await checkUpdate(hostId);
      if (mountedRef.current) setHostUpdate(st);
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') onToast(e.message);
    } finally {
      if (mountedRef.current) setUpdateChecking(false);
    }
  };

  const handleApplyUpdate = async () => {
    if (readOnly) return;
    try {
      const st = await applyUpdate({}, hostId);
      if (mountedRef.current) setHostUpdate(st);
    } catch (e) {
      if (e instanceof APIError && e.code === 'self_update_unsupported') {
        onToast(t('updateErrUnsupported'));
      } else if (e instanceof Error && e.message !== 'unauthorized') {
        onToast(e.message);
      }
    }
  };

  const handleCancelUpdate = async () => {
    if (readOnly) return;
    try {
      const st = await cancelUpdate(hostId);
      if (mountedRef.current) setHostUpdate(st);
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') onToast(e.message);
    }
  };

  const handleSaveUpdateConfig = async (patch: {
    autoCheck?: boolean;
    autoApply?: boolean;
    autoFollowPeers?: boolean;
    interval?: string;
    channel?: string;
  }) => {
    if (readOnly) return;
    try {
      const st = await saveUpdateConfig(patch, hostId);
      if (mountedRef.current) setHostUpdate(st);
      onToast(t('updateConfigSaved'));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') onToast(e.message);
    }
  };

  const handleSaveEmbedHostSettings = async () => {
    if (readOnly || embedCfgSaving) return;
    const rawIdle = idleSecIn.trim();
    const parsedIdle = rawIdle === '' ? DEFAULT_LOCAL_EMBED_IDLE_SEC : Number.parseInt(rawIdle, 10);
    if (!Number.isFinite(parsedIdle) || parsedIdle < 0 || parsedIdle > MAX_LOCAL_EMBED_IDLE_SEC) {
      setEmbedErr(t('memLocalIdleRangeErr'));
      return;
    }
    setEmbedCfgSaving(true);
    setEmbedErr('');
    try {
      const updated = await patchHostSettings(
        {
          localEmbedPrefs: { idleTimeoutSec: parsedIdle, mirrorUrl: mirrorUrlIn.trim() },
        },
        hostId,
      );
      onHostSettingsUpdated(updated);
      onToast(t('nodeSettingsSaved'));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setEmbedErr(e.message);
    } finally {
      setEmbedCfgSaving(false);
    }
  };

  const handleInstallLocalModel = async (modelId: string, activate: boolean) => {
    if (readOnly) return;
    setInstallingModelId(modelId);
    setEmbedErr('');
    try {
      const st = await installLocalEmbed({ modelId, mirrorUrl: mirrorUrlIn.trim() || undefined, activate }, hostId);
      if (mountedRef.current) setLocalEmbed(st);
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setEmbedErr(e.message);
    } finally {
      if (mountedRef.current) setInstallingModelId(null);
    }
  };

  const handleCancelLocalInstall = async () => {
    if (readOnly) return;
    setCancellingInstall(true);
    setEmbedErr('');
    try {
      const res = await cancelLocalEmbed(hostId);
      if (mountedRef.current && res?.status) setLocalEmbed(res.status);
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setEmbedErr(e.message);
    } finally {
      if (mountedRef.current) setCancellingInstall(false);
    }
  };

  const handleUseLocalModel = async (model: LocalEmbedModelInfo) => {
    if (readOnly) return;
    setSwitchingModelId(model.id);
    setEmbedErr('');
    try {
      const next = await api<SettingsData>('/api/settings', {
        method: 'PUT',
        body: { memory: { embedding: { enabled: true, provider: 'local', localModel: model.id } } },
      });
      onSettingsUpdated?.(next);
      onToast(t('memEmbedEnabledToast', { name: model.name }));
      await loadMaintenanceData();
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setEmbedErr(e.message);
    } finally {
      if (mountedRef.current) setSwitchingModelId(null);
    }
  };

  const handleUninstallLocalModel = (model: LocalEmbedModelInfo) => {
    if (readOnly) return;
    onConfirm({
      title: t('memLocalUninstallTitle'),
      text: t('memEmbedRemoveLocalUnused', { name: model.name }),
      okText: t('memEmbedRemoveLocal'),
      okClass: 'bad',
      onOk: async () => {
        setUninstallingModelId(model.id);
        setEmbedErr('');
        try {
          const st = await uninstallLocalEmbed({ modelId: model.id }, hostId);
          if (mountedRef.current) setLocalEmbed(st);
          onToast(t('memLocalUninstalled', { name: model.name }));
          await onReloadSettings?.().catch(() => {});
        } catch (e) {
          if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setEmbedErr(e.message);
        } finally {
          if (mountedRef.current) setUninstallingModelId(null);
        }
      },
    });
  };

  const handleUnloadLocalServer = async () => {
    if (readOnly) return;
    setUnloadingServer(true);
    setEmbedErr('');
    try {
      const res = await stopLocalEmbed(hostId);
      if (mountedRef.current && res?.status) setLocalEmbed(res.status);
      onToast(t('memLocalUnloaded'));
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setEmbedErr(e.message);
    } finally {
      if (mountedRef.current) setUnloadingServer(false);
    }
  };

  const handleSetPrimaryEmbedHost = async () => {
    if (readOnly || settingPrimaryEmbed || !hostId) return;
    setSettingPrimaryEmbed(true);
    setEmbedErr('');
    try {
      const next = await api<SettingsData>('/api/settings', {
        method: 'PATCH',
        body: { memory: { embedding: { preferredHost: hostId } } },
      });
      onSettingsUpdated?.(next);
      onToast(t('modelHostPrimarySaved', { host: hostName || hostId }));
      await loadMaintenanceData();
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setEmbedErr(e.message);
    } finally {
      if (mountedRef.current) setSettingPrimaryEmbed(false);
    }
  };

  const handleSaveAsrHostSettings = async () => {
    if (readOnly || asrCfgSaving) return;
    const rawIdle = asrIdleSecIn.trim();
    const parsedIdle = rawIdle === '' ? DEFAULT_LOCAL_EMBED_IDLE_SEC : Number.parseInt(rawIdle, 10);
    if (!Number.isFinite(parsedIdle) || parsedIdle < 0 || parsedIdle > MAX_LOCAL_EMBED_IDLE_SEC) {
      setAsrErr(t('memLocalIdleRangeErr'));
      return;
    }
    setAsrCfgSaving(true);
    setAsrErr('');
    try {
      const localAsrPatch: {
        enabled: boolean;
        baseUrl: string;
        model: string;
        idleTimeoutSec: number;
        mirrorUrl: string;
        apiKey?: string;
        clearApiKey?: boolean;
      } = {
        enabled: asrCustomEnabled,
        baseUrl: asrCustomBaseUrl.trim(),
        model: asrCustomModel.trim(),
        idleTimeoutSec: parsedIdle,
        mirrorUrl: asrMirrorUrlIn.trim(),
      };
      if (asrClearCustomApiKey) {
        localAsrPatch.clearApiKey = true;
      } else if (asrCustomApiKey.trim()) {
        localAsrPatch.apiKey = asrCustomApiKey.trim();
      }
      const updated = await patchHostSettings(
        {
          localAsr: localAsrPatch,
          localAsrPrefs: { idleTimeoutSec: parsedIdle, mirrorUrl: asrMirrorUrlIn.trim() },
        },
        hostId,
      );
      onHostSettingsUpdated(updated);
      setAsrCustomApiKey('');
      setAsrClearCustomApiKey(false);
      onToast(t('nodeSettingsSaved'));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setAsrErr(e.message);
    } finally {
      setAsrCfgSaving(false);
    }
  };

  const handleTestHostCustomAsr = async () => {
    if (readOnly || asrCustomTesting) return;
    setAsrCustomTesting(true);
    setAsrCustomTestMsg(null);
    setAsrErr('');
    try {
      const body: Record<string, unknown> = {
        hostLocal: true,
        baseUrl: asrCustomBaseUrl.trim(),
        model: asrCustomModel.trim(),
      };
      if (asrClearCustomApiKey) {
        body.clearApiKey = true;
      } else if (asrCustomApiKey.trim()) {
        body.apiKey = asrCustomApiKey.trim();
      }
      const q = hostId && !isSelf ? `?peerId=${encodeURIComponent(hostId)}` : '';
      const res = await api<VoiceASRTestResult>(`/api/settings/voice-asr/test${q}`, {
        method: 'POST',
        body,
      });
      if (!mountedRef.current) return;
      if (res.ok) {
        const ms = typeof res.latencyMs === 'number' ? ` (${res.latencyMs} ms)` : '';
        setAsrCustomTestMsg({ ok: true, text: `${t('voiceAsrTestOk')}${ms}` });
      } else {
        setAsrCustomTestMsg({ ok: false, text: res.error || t('voiceAsrTestFailed') });
      }
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
        setAsrCustomTestMsg({ ok: false, text: e.message });
      }
    } finally {
      if (mountedRef.current) setAsrCustomTesting(false);
    }
  };

  const handleInstallLocalAsrModel = async (modelId: string, activate: boolean) => {
    if (readOnly) return;
    setInstallingAsrModelId(modelId);
    setAsrErr('');
    try {
      const st = await installLocalASR({ modelId, mirrorUrl: asrMirrorUrlIn.trim() || undefined, activate }, hostId);
      if (mountedRef.current) setLocalAsr(st);
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setAsrErr(e.message);
    } finally {
      if (mountedRef.current) setInstallingAsrModelId(null);
    }
  };

  const handleCancelLocalAsrInstall = async () => {
    if (readOnly) return;
    setCancellingAsrInstall(true);
    setAsrErr('');
    try {
      const res = await cancelLocalASR(hostId);
      if (mountedRef.current && res?.status) setLocalAsr(res.status);
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setAsrErr(e.message);
    } finally {
      if (mountedRef.current) setCancellingAsrInstall(false);
    }
  };

  const handleUseLocalAsrModel = async (model: LocalASRModelInfo) => {
    if (readOnly) return;
    setSwitchingAsrModelId(model.id);
    setAsrErr('');
    try {
      const next = await api<SettingsData>('/api/settings', {
        method: 'PATCH',
        body: { voiceAsr: { provider: 'local', localModel: model.id, preferredHost: hostId } },
      });
      onSettingsUpdated?.(next);
      onToast(t('voiceLocalAsrEnabledToast', { name: model.name }));
      await loadMaintenanceData();
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setAsrErr(e.message);
    } finally {
      if (mountedRef.current) setSwitchingAsrModelId(null);
    }
  };

  const handleUninstallLocalAsrModel = (model: LocalASRModelInfo) => {
    if (readOnly) return;
    onConfirm({
      title: t('voiceLocalAsrUninstallTitle'),
      text: t('memEmbedRemoveLocalUnused', { name: model.name }),
      okText: t('memEmbedRemoveLocal'),
      okClass: 'bad',
      onOk: async () => {
        setUninstallingAsrModelId(model.id);
        setAsrErr('');
        try {
          const st = await uninstallLocalASR({ modelId: model.id }, hostId);
          if (mountedRef.current) setLocalAsr(st);
          onToast(t('memLocalUninstalled', { name: model.name }));
          await onReloadSettings?.().catch(() => {});
        } catch (e) {
          if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setAsrErr(e.message);
        } finally {
          if (mountedRef.current) setUninstallingAsrModelId(null);
        }
      },
    });
  };

  const handleUnloadLocalAsrServer = async () => {
    if (readOnly) return;
    setUnloadingAsrServer(true);
    setAsrErr('');
    try {
      const res = await stopLocalASR(hostId);
      if (mountedRef.current && res?.status) setLocalAsr(res.status);
      onToast(t('memLocalUnloaded'));
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setAsrErr(e.message);
    } finally {
      if (mountedRef.current) setUnloadingAsrServer(false);
    }
  };

  const handleSetPrimaryAsrHost = async () => {
    if (readOnly || settingPrimaryAsr || !hostId) return;
    setSettingPrimaryAsr(true);
    setAsrErr('');
    try {
      const next = await api<SettingsData>('/api/settings', {
        method: 'PATCH',
        body: { voiceAsr: { provider: 'local', preferredHost: hostId } },
      });
      onSettingsUpdated?.(next);
      onToast(t('modelHostPrimarySaved', { host: hostName || hostId }));
      await loadMaintenanceData();
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setAsrErr(e.message);
    } finally {
      if (mountedRef.current) setSettingPrimaryAsr(false);
    }
  };

  const handleToggleVaultBridge = async (patch: { externalAgentEnabled?: boolean; sshAgentSockEnabled?: boolean }) => {
    if (readOnly || vaultBridgeBusy) return;
    const isRemoteTarget = !isSelf || isRemoteWebContext(serverInfo?.clientSameHost);
    setVaultBridgeBusy(true);
    setVaultBridgeErr('');
    try {
      const next = await executeWithOwnerAuth(
        (ctx) => updateVaultConfig(patch, hostId, ctx),
        {
          title: t('vaultExternalTitle'),
          isRemoteWeb: isRemoteTarget,
        },
      );
      if (mountedRef.current) setVaultStatus(next);
      onToast(t('nodeSettingsSaved'));
    } catch (e) {
      const msg = formatOwnerAuthError(e, t, { isRemoteWeb: isRemoteTarget });
      if (msg) {
        if (mountedRef.current) setVaultBridgeErr(msg);
        onToast(msg);
      }
    } finally {
      if (mountedRef.current) setVaultBridgeBusy(false);
    }
  };

  const handleInstallVaultAgent = async () => {
    if (readOnly || installingAgent) return;
    setInstallingAgent(true);
    try {
      const res = await installVaultExternalAgent(hostId);
      if (mountedRef.current) setAgentInstallInfo(res);
      onToast(t('vaultInstallAgentDone'));
      const fresh = await fetchVaultStatus(hostId).catch(() => null);
      if (mountedRef.current && fresh) setVaultStatus(fresh);
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') onToast(e.message);
    } finally {
      if (mountedRef.current) setInstallingAgent(false);
    }
  };

  const state = hostUpdate?.state || 'idle';
  const isChecking = updateChecking || state === 'checking';
  const isApplying =
    state === 'downloading' ||
    state === 'verifying' ||
    state === 'waiting_idle' ||
    state === 'draining' ||
    state === 'restarting';
  const latest = hostUpdate?.latest;
  const hasUpdate = Boolean(hostUpdate?.hasUpdate && latest?.version);
  const safeReleaseUrl = safeHttpsUrl(latest?.url);
  const canSelfUpdate = Boolean(canApplyUpdate && hostUpdate?.selfUpdateSupported);
  const checkedText = hostUpdate?.checkedAt ? formatMonthDayTime(hostUpdate.checkedAt, lang) : '';
  const targetVerLabel = hostUpdate?.targetVersion
    ? `v${hostUpdate.targetVersion}`
    : latest?.tag || (latest?.version ? `v${latest.version}` : '');
  const drain = hostUpdate?.drain;
  const drainActiveCount = drain ? drain.activeTurns + drain.queuedTurns + drain.activeTasks : 0;

  const applyingText = (() => {
    switch (state) {
      case 'downloading':
        if (hostUpdate?.sourcePeer) {
          return t('updateDownloadingFromPeer', {
            version: targetVerLabel,
            peer: hostUpdate.sourcePeer,
            progress: hostUpdate?.progress ?? 0,
          });
        }
        return t('updateDownloading', { version: targetVerLabel, progress: hostUpdate?.progress ?? 0 });
      case 'verifying':
        return t('updateVerifying', { version: targetVerLabel });
      case 'waiting_idle': {
        const sec = Math.max(drain?.idleSeconds ?? 0, 1);
        return drainActiveCount > 0
          ? t('updateWaitingIdleBusy', { count: drainActiveCount, seconds: sec })
          : t('updateWaitingIdle', { seconds: sec });
      }
      case 'draining':
        return t('updateDraining', { count: Math.max(drainActiveCount, 0) });
      case 'restarting':
        return t('updateRestarting');
      default:
        return '';
    }
  })();

  const autoCheck = hostUpdate?.config?.autoCheck ?? true;
  const autoApply = hostUpdate?.config?.autoApply ?? true;
  const autoFollowPeers = hostUpdate?.config?.autoFollowPeers ?? true;
  const interval = hostUpdate?.config?.interval || '6h';
  const channel = hostUpdate?.config?.channel || 'stable';
  const externalEnabled = vaultStatus?.externalAgentEnabled !== false;
  const sshSockEnabled = Boolean(vaultStatus?.sshAgentSockEnabled);

  const externalArrow = (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M7 17L17 7M9 7h8v8" />
    </svg>
  );

  return (
    <div className="set-stack">
      {canCheckUpdate && (
        <>
          <div className="set-group">
            <div className="set-group-hd">
              <h2>{t('updateSection')}</h2>
            </div>
            <section className="set-card set-card-rows">
              <div className="set-row">
                <div className="update-status-main">
                  {isApplying ? (
                    <>
                      <span className="update-meta">{applyingText}</span>
                      {(state === 'draining' || state === 'waiting_idle') && drain && drain.pendingInputs > 0 && (
                        <span className="mp">{t('updateDrainingPendingInputs', { count: drain.pendingInputs })}</span>
                      )}
                    </>
                  ) : hasUpdate && latest ? (
                    <span className="mp ok">{t('updateAvailableTag', { version: latest.tag || `v${latest.version}` })}</span>
                  ) : state === 'error' ? (
                    <span className="update-err">{hostUpdate?.error || t('updateErrGeneric')}</span>
                  ) : (
                    <span className="update-meta">{checkedText ? t('updateUpToDate') : t('updateNeverChecked')}</span>
                  )}
                </div>
                <div className="set-row-ctrl">
                  {isApplying ? (
                    state !== 'restarting' && (
                      <button type="button" id="sCancelUpdate" className="mp" disabled={readOnly} onClick={() => void handleCancelUpdate()}>
                        {t('updateCancelBtn')}
                      </button>
                    )
                  ) : (
                    <>
                      {hasUpdate && canSelfUpdate && (
                        <button type="button" id="sApplyUpdate" className="mp go" disabled={readOnly} onClick={() => void handleApplyUpdate()}>
                          {t('updateApplyBtn')}
                        </button>
                      )}
                      <button
                        type="button"
                        id="sCheckUpdate"
                        className="mp"
                        disabled={isChecking || isApplying || readOnly}
                        onClick={() => void handleCheckUpdates()}
                      >
                        {isChecking ? t('updateChecking') : t('updateCheckBtn')}
                      </button>
                    </>
                  )}
                </div>
              </div>

              {hasUpdate && latest && safeReleaseUrl && (
                <div className="set-row">
                  <a id="sViewRelease" className="set-row-link" href={safeReleaseUrl} target="_blank" rel="noopener noreferrer">
                    <span>{t('updateViewRelease')}</span>
                    {externalArrow}
                  </a>
                </div>
              )}

              {hasUpdate && latest?.notes && (
                <div className="set-row-block">
                  <details className="ts-adv">
                    <summary className="link-btn">{t('updateReleaseNotes')}</summary>
                    <pre className="update-notes">{latest.notes}</pre>
                  </details>
                </div>
              )}
            </section>
            {checkedText && <p className="set-group-ft">{t('updateLastChecked', { time: checkedText })}</p>}
          </div>

          {hostUpdate && (
            <div className="set-group">
              <section className="set-card set-card-rows">
                <div className="set-row">
                  <label htmlFor="sUpdateAuto" className="set-row-lbl">{t('updateAutoCheck')}</label>
                  <div className="set-row-ctrl">
                    <button
                      type="button"
                      id="sUpdateAuto"
                      role="switch"
                      aria-checked={autoCheck}
                      disabled={readOnly}
                      className={`sw${autoCheck ? ' on' : ''}`}
                      onClick={() => void handleSaveUpdateConfig({ autoCheck: !autoCheck })}
                    />
                  </div>
                </div>

                <div className="set-row">
                  <div className="set-row-main">
                    <label htmlFor="sUpdateAutoApply" className="set-row-lbl">{t('updateAutoApply')}</label>
                    <span className="set-row-sub">{t('updateAutoApplyDesc')}</span>
                  </div>
                  <div className="set-row-ctrl">
                    <button
                      type="button"
                      id="sUpdateAutoApply"
                      role="switch"
                      aria-checked={autoApply}
                      disabled={readOnly}
                      className={`sw${autoApply ? ' on' : ''}`}
                      onClick={() => void handleSaveUpdateConfig({ autoApply: !autoApply })}
                    />
                  </div>
                </div>

                <div className="set-row">
                  <label htmlFor="sUpdateAutoFollowPeers" className="set-row-lbl">{t('updateAutoFollowPeers')}</label>
                  <div className="set-row-ctrl">
                    <button
                      type="button"
                      id="sUpdateAutoFollowPeers"
                      role="switch"
                      aria-checked={autoFollowPeers}
                      disabled={readOnly}
                      className={`sw${autoFollowPeers ? ' on' : ''}`}
                      onClick={() => void handleSaveUpdateConfig({ autoFollowPeers: !autoFollowPeers })}
                    />
                  </div>
                </div>

                {autoCheck && (
                  <div className="set-row">
                    <label htmlFor="sUpdateInterval" className="set-row-lbl">{t('updateInterval')}</label>
                    <div className="set-row-ctrl">
                      <select
                        id="sUpdateInterval"
                        disabled={readOnly}
                        value={interval}
                        onChange={(e) => void handleSaveUpdateConfig({ interval: e.target.value })}
                      >
                        <option value="30m">{t('updateInterval_30m')}</option>
                        <option value="1h">{t('updateInterval_1h')}</option>
                        <option value="6h">{t('updateInterval_6h')}</option>
                        <option value="24h">{t('updateInterval_24h')}</option>
                      </select>
                    </div>
                  </div>
                )}

                <div className="set-row">
                  <label htmlFor="sUpdateChannel" className="set-row-lbl">{t('updateChannel')}</label>
                  <div className="set-row-ctrl">
                    <select
                      id="sUpdateChannel"
                      disabled={readOnly}
                      value={channel}
                      onChange={(e) => void handleSaveUpdateConfig({ channel: e.target.value })}
                    >
                      <option value="stable">{t('updateChannel_stable')}</option>
                      <option value="prerelease">{t('updateChannel_prerelease')}</option>
                    </select>
                  </div>
                </div>
              </section>
              <p className="set-group-ft">{t('updateScopeNote')}</p>
            </div>
          )}
        </>
      )}

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('memLocalEmbedMovedTitle')}</h2>
          <div className="row-inline-sm">
            {settings?.memory?.embedding?.preferredHost &&
            settings.memory.embedding.preferredHost.toLowerCase() === hostId.toLowerCase() ? (
              <span className="mp ok">{t('memEmbedPrimaryHostBadge')}</span>
            ) : (
              <button
                type="button"
                id="sHostLocalEmbedSetPrimary"
                className="mp"
                disabled={readOnly || settingPrimaryEmbed}
                onClick={() => void handleSetPrimaryEmbedHost()}
              >
                {settingPrimaryEmbed ? t('saving') : t('memEmbedSetPrimaryHostBtn')}
              </button>
            )}
            <button
              type="button"
              id="sHostLocalEmbedSave"
              className="mp go"
              disabled={readOnly || embedCfgSaving}
              onClick={() => void handleSaveEmbedHostSettings()}
            >
              {embedCfgSaving ? t('saving') : t('save')}
            </button>
          </div>
        </div>
        <section className="set-card">
          <LocalEmbedSection
            localEmbed={localEmbed}
            semantic={memStatus?.semantic ?? null}
            selfDeviceName={hostName}
            loading={localEmbedLoading}
            idleSec={idleSecIn}
            mirrorUrl={mirrorUrlIn}
            installingModelId={installingModelId}
            cancellingInstall={cancellingInstall}
            switchingModelId={switchingModelId}
            uninstallingModelId={uninstallingModelId}
            unloadingServer={unloadingServer}
            lang={lang}
            onIdleSecChange={setIdleSecIn}
            onMirrorUrlChange={setMirrorUrlIn}
            onInstallModel={(id, activate) => void handleInstallLocalModel(id, activate)}
            onCancelInstall={() => void handleCancelLocalInstall()}
            onUseModel={(m) => void handleUseLocalModel(m)}
            onUninstallModel={handleUninstallLocalModel}
            onUnloadServer={() => void handleUnloadLocalServer()}
          />
          {embedErr && <div className="msg-err">{embedErr}</div>}
        </section>
      </div>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('voiceLocalAsrSectionTitle')}</h2>
          <button
            type="button"
            id="sHostLocalAsrSave"
            className="mp go"
            disabled={readOnly || asrCfgSaving}
            onClick={() => void handleSaveAsrHostSettings()}
          >
            {asrCfgSaving ? t('saving') : t('save')}
          </button>
        </div>
        <section className="set-card">
          <LocalASRSection
            localAsr={localAsr}
            voiceAsr={settings?.voiceAsr ?? null}
            hostLocalAsr={hostSettings?.localAsr ?? null}
            hostId={hostId}
            hostName={hostName}
            loading={localAsrLoading}
            readOnly={readOnly}
            idleSec={asrIdleSecIn}
            mirrorUrl={asrMirrorUrlIn}
            customEnabled={asrCustomEnabled}
            customBaseUrl={asrCustomBaseUrl}
            customModel={asrCustomModel}
            customApiKey={asrCustomApiKey}
            clearCustomApiKey={asrClearCustomApiKey}
            customTesting={asrCustomTesting}
            customTestMsg={asrCustomTestMsg}
            installingModelId={installingAsrModelId}
            cancellingInstall={cancellingAsrInstall}
            switchingModelId={switchingAsrModelId}
            uninstallingModelId={uninstallingAsrModelId}
            unloadingServer={unloadingAsrServer}
            settingPrimary={settingPrimaryAsr}
            lang={lang}
            onIdleSecChange={setAsrIdleSecIn}
            onMirrorUrlChange={setAsrMirrorUrlIn}
            onCustomEnabledChange={(v) => { setAsrCustomEnabled(v); setAsrCustomTestMsg(null); }}
            onCustomBaseUrlChange={(v) => { setAsrCustomBaseUrl(v); setAsrCustomTestMsg(null); }}
            onCustomModelChange={(v) => { setAsrCustomModel(v); setAsrCustomTestMsg(null); }}
            onCustomApiKeyChange={(v) => { setAsrCustomApiKey(v); setAsrClearCustomApiKey(false); setAsrCustomTestMsg(null); }}
            onClearCustomApiKey={() => { setAsrCustomApiKey(''); setAsrClearCustomApiKey(true); setAsrCustomTestMsg(null); }}
            onTestCustomService={() => void handleTestHostCustomAsr()}
            onInstallModel={(id, activate) => void handleInstallLocalAsrModel(id, activate)}
            onCancelInstall={() => void handleCancelLocalAsrInstall()}
            onUseModel={(m) => void handleUseLocalAsrModel(m)}
            onUninstallModel={handleUninstallLocalAsrModel}
            onUnloadServer={() => void handleUnloadLocalAsrServer()}
            onSetPrimaryHost={() => void handleSetPrimaryAsrHost()}
          />
          {asrErr && <div className="msg-err">{asrErr}</div>}
        </section>
      </div>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('vaultExternalTitle')}</h2>
        </div>
        <section className="set-card set-card-rows">
          <div className="set-row">
            <div className="set-row-main">
              <div className="set-row-lbl">{t('vaultExternalToggle')}</div>
              <div className="set-row-sub">{t('vaultExternalToggleDesc')}</div>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                role="switch"
                aria-checked={externalEnabled}
                aria-label={t('vaultExternalToggle')}
                disabled={readOnly || vaultBridgeBusy}
                className={`sw${externalEnabled ? ' on' : ''}`}
                onClick={() => void handleToggleVaultBridge({ externalAgentEnabled: !externalEnabled })}
              />
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <div className="set-row-lbl">{t('vaultSshAgentToggle')}</div>
              <div className="set-row-sub">
                {vaultStatus?.sshAgentSockPath && sshSockEnabled
                  ? `SSH_AUTH_SOCK=${vaultStatus.sshAgentSockPath}`
                  : t('vaultSshAgentDesc')}
              </div>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                role="switch"
                aria-checked={sshSockEnabled}
                aria-label={t('vaultSshAgentToggle')}
                disabled={readOnly || vaultBridgeBusy}
                className={`sw${sshSockEnabled ? ' on' : ''}`}
                onClick={() => void handleToggleVaultBridge({ sshAgentSockEnabled: !sshSockEnabled })}
              />
            </div>
          </div>

          {vaultBridgeErr ? (
            <div className="set-row-block">
              <div className="msg-err" role="alert">{vaultBridgeErr}</div>
            </div>
          ) : null}

          <div className="set-row-block">
            <button
              type="button"
              className="mp go self-start"
              disabled={readOnly || installingAgent}
              onClick={() => void handleInstallVaultAgent()}
            >
              {t('vaultInstallAgentBtn')}
            </button>
          </div>

          {agentInstallInfo && (
            <div className="set-row-block">
              <div className="vlt-secret-line">
                <span className="vlt-secret-k">{t('vaultMcpSnippetLabel')}</span>
                <button
                  type="button"
                  className={`mem-act vlt-copy-btn${copiedMcp ? ' copied' : ''}`}
                  onClick={async () => {
                    try {
                      await navigator.clipboard.writeText(agentInstallInfo.mcpConfigJson);
                      setCopiedMcp(true);
                      window.setTimeout(() => setCopiedMcp(false), 1200);
                      onToast(t('copied'));
                    } catch {}
                  }}
                >
                  {t('copy')}
                </button>
              </div>
              <pre className="vlt-pre">{agentInstallInfo.mcpConfigJson}</pre>
            </div>
          )}
        </section>
        <p className="set-group-ft">{t('vaultExternalDesc')}</p>
      </div>
    </div>
  );
};
