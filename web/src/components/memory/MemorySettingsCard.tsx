import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  ConfirmOptions,
  LocalEmbedModelInfo,
  LocalEmbedStatus,
  LocalEmbedStatusEvent,
  MemoryConfig,
  MemoryEmbeddingConfig,
  MemoryStatus,
  ResolvedLang,
  SettingsData,
} from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import {
  DEFAULT_LOCAL_EMBED_IDLE_SEC,
  DEFAULT_LOCAL_EMBED_MODEL,
  formatSemanticBadgeLabel,
  isBuiltinModelSelected,
  isSemanticReady,
  isSemanticWaiting,
  MAX_LOCAL_EMBED_IDLE_SEC,
  remoteMeshPeersForModel,
  resolveMemoryEmbedMode,
  type MemoryEmbedMode,
} from '../../lib/localEmbed';
import {
  cancelLocalEmbedInstall,
  fetchLocalEmbedStatus,
  importFromMagpie,
  installLocalEmbed,
  stopLocalEmbedServer,
  triggerMemoryDream,
  triggerMemoryReindex,
  uninstallLocalEmbed,
} from '../../lib/memoryApi';
import { LocalEmbedSection } from './LocalEmbedSection';
import { MemoryExtrasSection } from './MemoryExtrasSection';
import { ModelPickerField } from '../ModelPickerField';

interface MemorySettingsCardProps {
  active: boolean;
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  memStatus: MemoryStatus | null;
  localEmbedEvent: LocalEmbedStatusEvent | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm?: (opts: ConfirmOptions) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  onReloadSettings: (fresh?: boolean) => Promise<SettingsData>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onRefreshAll: () => Promise<void>;
  onConfigDirtyChange: (dirty: boolean) => void;
  saveConfigRef: React.MutableRefObject<(() => Promise<boolean>) | null>;
  resetConfigRef: React.MutableRefObject<(() => void) | null>;
}

const EMBED_MODES: readonly [MemoryEmbedMode, string][] = [
  ['off', 'memEmbedModeOff'],
  ['local', 'memEmbedModeLocal'],
  ['custom', 'memEmbedModeCustom'],
] as const;

export const MemorySettingsCard: React.FC<MemorySettingsCardProps> = ({
  active,
  settings,
  models,
  modelNames = {},
  memStatus,
  localEmbedEvent,
  lang,
  onToast,
  onConfirm,
  onSettingsUpdated,
  onReloadSettings,
  onLoadModels,
  onRefreshAll,
  onConfigDirtyChange,
  saveConfigRef,
  resetConfigRef,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const baseCfg = useMemo<MemoryConfig>(
    () => settings?.memory ?? memStatus?.config ?? {},
    [settings?.memory, memStatus?.config]
  );

  const baseCoexistence = baseCfg.coexistence === 'isolated' ? 'isolated' : 'auto';
  const baseDreamEnabled = Boolean(baseCfg.dream?.enabled);
  const baseDreamDailyAt = baseCfg.dream?.dailyAt || '03:00';
  const baseDreamModel = (baseCfg.dream?.model || '').trim();
  const baseDreamMinMsgs =
    typeof baseCfg.dream?.minNewMessages === 'number' && baseCfg.dream.minNewMessages > 0
      ? String(baseCfg.dream.minNewMessages)
      : '';
  const baseEmbedMode = resolveMemoryEmbedMode(baseCfg.embedding);
  const baseEmbedLocalModel = (
    baseCfg.embedding?.localModel || DEFAULT_LOCAL_EMBED_MODEL
  ).trim();
  const baseEmbedIdleSec =
    typeof baseCfg.embedding?.idleTimeoutSec === 'number' &&
    baseCfg.embedding.idleTimeoutSec > 0
      ? String(baseCfg.embedding.idleTimeoutSec)
      : String(DEFAULT_LOCAL_EMBED_IDLE_SEC);
  const baseEmbedMirrorUrl = (baseCfg.embedding?.mirrorUrl || '').trim();
  const baseEmbedBaseUrl = (baseCfg.embedding?.baseUrl || '').trim();
  const baseEmbedModel = (baseCfg.embedding?.model || '').trim();
  const hasSavedEmbedKey = Boolean(baseCfg.embedding?.hasApiKey || baseCfg.embedding?.apiKey);
  const baseSnapshotMaxChars =
    typeof baseCfg.snapshotMaxChars === 'number' && baseCfg.snapshotMaxChars > 0
      ? String(baseCfg.snapshotMaxChars)
      : '';
  const baseDisableClaudeAuto = Boolean(baseCfg.disableClaudeAutoMemory);

  const [coexistence, setCoexistence] = useState<'auto' | 'isolated'>(baseCoexistence);
  const [dreamEnabled, setDreamEnabled] = useState(baseDreamEnabled);
  const [dreamDailyAt, setDreamDailyAt] = useState(baseDreamDailyAt);
  const [dreamModel, setDreamModel] = useState(baseDreamModel);
  const [dreamMinMsgs, setDreamMinMsgs] = useState(baseDreamMinMsgs);
  const [embedMode, setEmbedMode] = useState<MemoryEmbedMode>(baseEmbedMode);
  const [embedLocalModel, setEmbedLocalModel] = useState(baseEmbedLocalModel);
  const [embedIdleSec, setEmbedIdleSec] = useState(baseEmbedIdleSec);
  const [embedMirrorUrl, setEmbedMirrorUrl] = useState(baseEmbedMirrorUrl);
  const [embedBaseUrl, setEmbedBaseUrl] = useState(baseEmbedBaseUrl);
  const [embedModel, setEmbedModel] = useState(baseEmbedModel);
  const [embedApiKey, setEmbedApiKey] = useState('');
  const [snapshotMaxChars, setSnapshotMaxChars] = useState(baseSnapshotMaxChars);
  const [disableClaudeAuto, setDisableClaudeAuto] = useState(baseDisableClaudeAuto);
  const [touched, setTouched] = useState(false);

  const [saving, setSaving] = useState(false);
  const [dreamRunning, setDreamRunning] = useState(false);
  const [reindexing, setReindexing] = useState(false);
  const [importMode, setImportMode] = useState<'bots_only' | 'all'>('bots_only');
  const [importing, setImporting] = useState(false);
  const [err, setErr] = useState('');

  const [localEmbed, setLocalEmbed] = useState<LocalEmbedStatus | null>(
    () => memStatus?.localEmbed ?? memStatus?.semantic?.local ?? null
  );
  const [localEmbedLoading, setLocalEmbedLoading] = useState(false);
  const [installingModelId, setInstallingModelId] = useState<string | null>(null);
  const [cancellingInstall, setCancellingInstall] = useState(false);
  const [switchingModelId, setSwitchingModelId] = useState<string | null>(null);
  const [uninstallingModelId, setUninstallingModelId] = useState<string | null>(null);
  const [unloadingServer, setUnloadingServer] = useState(false);

  const mountedRef = useRef(true);
  const lastLocalEmbedSeqRef = useRef(0);
  const lastStatusLocalEmbedRef = useRef<LocalEmbedStatus | null>(null);
  const prevInstallRef = useRef<{ active: boolean; modelId?: string }>({
    active: Boolean((memStatus?.localEmbed ?? memStatus?.semantic?.local)?.install?.active),
    modelId: (memStatus?.localEmbed ?? memStatus?.semantic?.local)?.install?.modelId,
  });
  const cancelRequestedRef = useRef(false);
  const callbacksRef = useRef({ lang, onRefreshAll, onReloadSettings, onToast });
  callbacksRef.current = { lang, onRefreshAll, onReloadSettings, onToast };

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const applyLocalEmbedStatus = useCallback(
    (next: LocalEmbedStatus, source: 'sse' | 'status' | 'action' = 'action') => {
      const prev = prevInstallRef.current;
      const isActive = Boolean(next.install?.active);

      if (source === 'status' && prev.active && !isActive) {
        const hasErr = Boolean(next.install?.error) || next.install?.stage === 'error';
        const targetInstalled =
          !prev.modelId || next.models.some((m) => m.id === prev.modelId && m.installed);
        if (!hasErr && !cancelRequestedRef.current && !targetInstalled) {
          return;
        }
      }

      prevInstallRef.current = { active: isActive, modelId: next.install?.modelId };
      setLocalEmbed(next);

      if (prev.active && !isActive) {
        const {
          lang: curLang,
          onRefreshAll: refreshAll,
          onReloadSettings: reloadSettings,
          onToast: toast,
        } = callbacksRef.current;
        if (cancelRequestedRef.current) {
          cancelRequestedRef.current = false;
          void refreshAll();
          return;
        }
        const hasErr = Boolean(next.install?.error) || next.install?.stage === 'error';
        if (!hasErr) {
          void Promise.all([reloadSettings().catch(() => {}), refreshAll()]);
          toast(translate(curLang, 'memLocalInstallDone'));
        }
      }
    },
    []
  );

  const statusLocalEmbed = memStatus?.localEmbed ?? memStatus?.semantic?.local ?? null;

  useEffect(() => {
    if (!statusLocalEmbed || statusLocalEmbed === lastStatusLocalEmbedRef.current) return;
    lastStatusLocalEmbedRef.current = statusLocalEmbed;
    applyLocalEmbedStatus(statusLocalEmbed, 'status');
  }, [statusLocalEmbed, applyLocalEmbedStatus]);

  useEffect(() => {
    if (!localEmbedEvent || localEmbedEvent.seq === lastLocalEmbedSeqRef.current) return;
    lastLocalEmbedSeqRef.current = localEmbedEvent.seq;
    applyLocalEmbedStatus(localEmbedEvent.status, 'sse');
  }, [localEmbedEvent, applyLocalEmbedStatus]);

  useEffect(() => {
    if (!active || embedMode !== 'local' || localEmbed !== null) return;
    let cancelled = false;
    setLocalEmbedLoading(true);
    fetchLocalEmbedStatus()
      .then((st) => {
        if (!cancelled && mountedRef.current) {
          applyLocalEmbedStatus(st, 'status');
        }
      })
      .catch(() => {
      })
      .finally(() => {
        if (!cancelled && mountedRef.current) {
          setLocalEmbedLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [active, embedMode, localEmbed, applyLocalEmbedStatus]);

  const resetDraft = useCallback(() => {
    setCoexistence(baseCoexistence);
    setDreamEnabled(baseDreamEnabled);
    setDreamDailyAt(baseDreamDailyAt);
    setDreamModel(baseDreamModel);
    setDreamMinMsgs(baseDreamMinMsgs);
    setEmbedMode(baseEmbedMode);
    setEmbedLocalModel(baseEmbedLocalModel);
    setEmbedIdleSec(baseEmbedIdleSec);
    setEmbedMirrorUrl(baseEmbedMirrorUrl);
    setEmbedBaseUrl(baseEmbedBaseUrl);
    setEmbedModel(baseEmbedModel);
    setEmbedApiKey('');
    setSnapshotMaxChars(baseSnapshotMaxChars);
    setDisableClaudeAuto(baseDisableClaudeAuto);
    setTouched(false);
    setErr('');
  }, [
    baseCoexistence,
    baseDreamEnabled,
    baseDreamDailyAt,
    baseDreamModel,
    baseDreamMinMsgs,
    baseEmbedMode,
    baseEmbedLocalModel,
    baseEmbedIdleSec,
    baseEmbedMirrorUrl,
    baseEmbedBaseUrl,
    baseEmbedModel,
    baseSnapshotMaxChars,
    baseDisableClaudeAuto,
  ]);

  useEffect(() => {
    if (!touched) {
      setCoexistence(baseCoexistence);
      setDreamEnabled(baseDreamEnabled);
      setDreamDailyAt(baseDreamDailyAt);
      setDreamModel(baseDreamModel);
      setDreamMinMsgs(baseDreamMinMsgs);
      setEmbedMode(baseEmbedMode);
      setEmbedLocalModel(baseEmbedLocalModel);
      setEmbedIdleSec(baseEmbedIdleSec);
      setEmbedMirrorUrl(baseEmbedMirrorUrl);
      setEmbedBaseUrl(baseEmbedBaseUrl);
      setEmbedModel(baseEmbedModel);
      setEmbedApiKey('');
      setSnapshotMaxChars(baseSnapshotMaxChars);
      setDisableClaudeAuto(baseDisableClaudeAuto);
    }
  }, [
    touched,
    baseCoexistence,
    baseDreamEnabled,
    baseDreamDailyAt,
    baseDreamModel,
    baseDreamMinMsgs,
    baseEmbedMode,
    baseEmbedLocalModel,
    baseEmbedIdleSec,
    baseEmbedMirrorUrl,
    baseEmbedBaseUrl,
    baseEmbedModel,
    baseSnapshotMaxChars,
    baseDisableClaudeAuto,
  ]);

  const isDirty = Boolean(
    touched &&
      (coexistence !== baseCoexistence ||
        dreamEnabled !== baseDreamEnabled ||
        dreamDailyAt.trim() !== baseDreamDailyAt ||
        dreamModel.trim() !== baseDreamModel ||
        dreamMinMsgs.trim() !== baseDreamMinMsgs ||
        embedMode !== baseEmbedMode ||
        (embedMode === 'local' &&
          (embedLocalModel !== baseEmbedLocalModel ||
            embedIdleSec.trim() !== baseEmbedIdleSec ||
            embedMirrorUrl.trim() !== baseEmbedMirrorUrl)) ||
        (embedMode === 'custom' &&
          (embedBaseUrl.trim() !== baseEmbedBaseUrl ||
            embedModel.trim() !== baseEmbedModel ||
            embedApiKey.trim() !== '')) ||
        snapshotMaxChars.trim() !== baseSnapshotMaxChars ||
        disableClaudeAuto !== baseDisableClaudeAuto)
  );

  useEffect(() => {
    onConfigDirtyChange(isDirty);
  }, [isDirty, onConfigDirtyChange]);

  const saveConfig = useCallback(async (): Promise<boolean> => {
    setSaving(true);
    setErr('');
    try {
      let embeddingPayload: MemoryEmbeddingConfig;
      if (embedMode === 'off') {
        embeddingPayload = {
          enabled: false,
          provider: baseCfg.embedding?.provider === 'local' ? 'local' : 'custom',
        };
      } else if (embedMode === 'local') {
        const rawIdle = embedIdleSec.trim();
        const parsedIdle = rawIdle === '' ? 0 : Number.parseInt(rawIdle, 10);
        if (
          !Number.isFinite(parsedIdle) ||
          parsedIdle < 0 ||
          parsedIdle > MAX_LOCAL_EMBED_IDLE_SEC
        ) {
          const msg = translate(lang, 'memLocalIdleRangeErr');
          setErr(msg);
          onToast(msg);
          return false;
        }
        embeddingPayload = {
          enabled: true,
          provider: 'local',
          localModel: embedLocalModel || DEFAULT_LOCAL_EMBED_MODEL,
          idleTimeoutSec: parsedIdle,
          mirrorUrl: embedMirrorUrl.trim(),
        };
      } else {
        embeddingPayload = {
          enabled: true,
          provider: 'custom',
          baseUrl: embedBaseUrl.trim() || undefined,
          model: embedModel.trim() || undefined,
          ...(embedApiKey.trim() ? { apiKey: embedApiKey.trim() } : {}),
        };
      }

      const parsedMin = parseInt(dreamMinMsgs.trim(), 10);
      const parsedSnap = parseInt(snapshotMaxChars.trim(), 10);
      const memoryPayload: MemoryConfig = {
        enabled: baseCfg.enabled ?? true,
        coexistence,
        disableClaudeAutoMemory: disableClaudeAuto,
        ...(Number.isFinite(parsedSnap) && parsedSnap > 0 ? { snapshotMaxChars: parsedSnap } : {}),
        dream: {
          enabled: dreamEnabled,
          dailyAt: dreamDailyAt.trim() || undefined,
          model: dreamModel.trim() || undefined,
          ...(Number.isFinite(parsedMin) && parsedMin > 0 ? { minNewMessages: parsedMin } : {}),
        },
        embedding: embeddingPayload,
      };
      const next = await api<SettingsData>('/api/settings', {
        method: 'PUT',
        body: { memory: memoryPayload },
      });
      onSettingsUpdated(next);
      setEmbedApiKey('');
      setTouched(false);
      onToast(translate(lang, 'memConfigSaved'));
      await onRefreshAll();
      return true;
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
        onToast(e.message);
      }
      return false;
    } finally {
      setSaving(false);
    }
  }, [
    baseCfg.enabled,
    baseCfg.embedding?.provider,
    coexistence,
    disableClaudeAuto,
    dreamDailyAt,
    dreamEnabled,
    dreamMinMsgs,
    dreamModel,
    embedApiKey,
    embedBaseUrl,
    embedIdleSec,
    embedLocalModel,
    embedMirrorUrl,
    embedMode,
    embedModel,
    lang,
    onRefreshAll,
    onSettingsUpdated,
    onToast,
    snapshotMaxChars,
  ]);

  useEffect(() => {
    saveConfigRef.current = saveConfig;
    resetConfigRef.current = resetDraft;
    return () => {
      saveConfigRef.current = null;
      resetConfigRef.current = null;
    };
  }, [saveConfigRef, resetConfigRef, saveConfig, resetDraft]);

  const handleInstallLocalModel = useCallback(
    async (modelId: string, activate: boolean) => {
      setInstallingModelId(modelId);
      setErr('');
      cancelRequestedRef.current = false;
      const seqBefore = lastLocalEmbedSeqRef.current;
      try {
        const st = await installLocalEmbed({
          modelId,
          mirrorUrl: embedMirrorUrl.trim() || undefined,
          activate,
        });
        if (!mountedRef.current) return;
        if (activate) {
          setEmbedMode('local');
          setEmbedLocalModel(modelId);
        }
        if (lastLocalEmbedSeqRef.current === seqBefore) {
          applyLocalEmbedStatus(st);
        }
      } catch (e) {
        if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
          setErr(e.message);
        }
      } finally {
        if (mountedRef.current) setInstallingModelId(null);
      }
    },
    [applyLocalEmbedStatus, embedMirrorUrl]
  );

  const handleCancelLocalInstall = useCallback(async () => {
    setCancellingInstall(true);
    setErr('');
    cancelRequestedRef.current = true;
    const seqBefore = lastLocalEmbedSeqRef.current;
    try {
      const res = await cancelLocalEmbedInstall();
      if (!mountedRef.current) return;
      if (res?.status && lastLocalEmbedSeqRef.current === seqBefore) {
        applyLocalEmbedStatus(res.status);
      }
    } catch (e) {
      cancelRequestedRef.current = false;
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      if (mountedRef.current) setCancellingInstall(false);
    }
  }, [applyLocalEmbedStatus]);

  const handleUseLocalModel = useCallback(
    async (model: LocalEmbedModelInfo) => {
      setSwitchingModelId(model.id);
      setErr('');
      try {
        const next = await api<SettingsData>('/api/settings', {
          method: 'PUT',
          body: {
            memory: {
              embedding: {
                enabled: true,
                provider: 'local',
                localModel: model.id,
              },
            },
          },
        });
        if (!mountedRef.current) return;
        onSettingsUpdated(next);
        setEmbedMode('local');
        setEmbedLocalModel(model.id);
        onToast(translate(lang, 'memEmbedEnabledToast', { name: model.name }));
        await onRefreshAll();
      } catch (e) {
        if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
          setErr(e.message);
        }
      } finally {
        if (mountedRef.current) setSwitchingModelId(null);
      }
    },
    [lang, onRefreshAll, onSettingsUpdated, onToast]
  );

  const executeUninstallLocalModel = useCallback(
    async (model: LocalEmbedModelInfo) => {
      setUninstallingModelId(model.id);
      setErr('');
      try {
        const st = await uninstallLocalEmbed({ modelId: model.id });
        if (!mountedRef.current) return;
        applyLocalEmbedStatus(st);
        const remotePeers = remoteMeshPeersForModel(memStatus?.semantic, model.id);
        if (model.active && remotePeers.length === 0) {
          setEmbedMode('off');
        }
        onToast(translate(lang, 'memLocalUninstalled', { name: model.name }));
        await Promise.all([onReloadSettings().catch(() => {}), onRefreshAll()]);
      } catch (e) {
        if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
          setErr(e.message);
        }
      } finally {
        if (mountedRef.current) setUninstallingModelId(null);
      }
    },
    [applyLocalEmbedStatus, lang, memStatus?.semantic, onRefreshAll, onReloadSettings, onToast]
  );

  const handleUninstallLocalModel = useCallback(
    (model: LocalEmbedModelInfo) => {
      const isSelected = isBuiltinModelSelected(memStatus?.semantic, model.id) || Boolean(model.active);
      const remotePeers = remoteMeshPeersForModel(memStatus?.semantic, model.id);
      const peerNames = remotePeers.map((p) => p.name || p.peerId).join(', ');
      const desc = isSelected
        ? remotePeers.length > 0
          ? translate(lang, 'memEmbedRemoveLocalKeepPeer', { name: model.name, peers: peerNames })
          : translate(lang, 'memEmbedRemoveLocalTurnOff', { name: model.name })
        : translate(lang, 'memEmbedRemoveLocalUnused', { name: model.name });
      if (onConfirm) {
        onConfirm({
          title: translate(lang, 'memLocalUninstallTitle'),
          text: desc,
          okText: translate(lang, 'memEmbedRemoveLocal'),
          okClass: 'bad',
          onOk: () => executeUninstallLocalModel(model),
        });
      } else {
        void executeUninstallLocalModel(model);
      }
    },
    [executeUninstallLocalModel, lang, memStatus?.semantic, onConfirm]
  );

  const handleUnloadLocalServer = useCallback(async () => {
    setUnloadingServer(true);
    setErr('');
    try {
      const res = await stopLocalEmbedServer();
      if (!mountedRef.current) return;
      if (res?.status) {
        applyLocalEmbedStatus(res.status);
      }
      onToast(translate(lang, 'memLocalUnloaded'));
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      if (mountedRef.current) setUnloadingServer(false);
    }
  }, [applyLocalEmbedStatus, lang, onToast]);

  const handleRunDream = async () => {
    setDreamRunning(true);
    setErr('');
    try {
      await triggerMemoryDream();
      onToast(t('memDreamDone'));
      await onRefreshAll();
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
    } finally {
      setDreamRunning(false);
    }
  };

  const handleReindex = async () => {
    setReindexing(true);
    setErr('');
    try {
      const res = await triggerMemoryReindex();
      onToast(
        t('memReindexDone', {
          docs: res.docsIndexed ?? 0,
          chunks: res.chunksIndexed ?? 0,
        })
      );
      await onRefreshAll();
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
    } finally {
      setReindexing(false);
    }
  };

  const handleLegacyImport = async () => {
    setImporting(true);
    setErr('');
    try {
      const res = await importFromMagpie({ mode: importMode });
      onToast(
        t('memImportDone', {
          imported: res.imported ?? 0,
          skipped: res.skipped ?? 0,
        })
      );
      await onRefreshAll();
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
    } finally {
      setImporting(false);
    }
  };

  const legacyCompat = memStatus?.magpie;
  const legacyCount = legacyCompat?.legacyCount ?? 0;
  const showLegacyImport = Boolean(legacyCompat?.hasLegacyItems || legacyCount > 0);
  const recentDreams = memStatus?.recentDreams || [];

  return (
    <section className="set-card" id="sMemSettingsCard">
      <div className="set-card-hd">
        <div>
          <h2>{t('memSettingsTitle')}</h2>
          <span className="set-card-desc">{t('memSettingsDesc')}</span>
        </div>
        <div className="mem-card-hd-acts">
          {memStatus?.semantic && (
            <span
              id="sMemCfgSemanticBadge"
              className={`mp${
                isSemanticReady(memStatus.semantic)
                  ? ' ok'
                  : isSemanticWaiting(memStatus.semantic)
                    ? ' warn'
                    : ''
              }`}
            >
              {formatSemanticBadgeLabel(memStatus.semantic, t)}
            </span>
          )}
          {typeof memStatus?.docCount === 'number' && (
            <span className="mp">
              {t('memIndexStats', {
                docs: memStatus.docCount,
                chunks: memStatus.chunkCount ?? 0,
              })}
            </span>
          )}
          <button
            type="button"
            id="sMemCfgSave"
            className="mp go"
            disabled={!isDirty || saving}
            onClick={() => void saveConfig()}
          >
            {saving ? t('saving') : t('save')}
          </button>
        </div>
      </div>

      <div className="row-inline-sm row-wrap">
        <button
          type="button"
          id="sMemRunDream"
          className="mp"
          disabled={dreamRunning}
          onClick={() => void handleRunDream()}
        >
          {dreamRunning ? t('memRunningDream') : t('memRunDreamBtn')}
        </button>
        <button
          type="button"
          id="sMemReindex"
          className="mp"
          disabled={reindexing}
          onClick={() => void handleReindex()}
        >
          {reindexing ? t('memReindexing') : t('memReindexBtn')}
        </button>
      </div>

      <div className="mem-cfg-sec">
        <div className="mem-toggle-row">
          <label htmlFor="sMemDreamEnable">{t('memDreamEnable')}</label>
          <button
            type="button"
            id="sMemDreamEnable"
            role="switch"
            aria-checked={dreamEnabled}
            className={`sw${dreamEnabled ? ' on' : ''}`}
            onClick={() => {
              setDreamEnabled((v) => !v);
              setTouched(true);
            }}
          />
        </div>
        {dreamEnabled && (
          <div className="two">
            <div className="fld">
              <label
                htmlFor="sMemDreamDailyAt"
                dangerouslySetInnerHTML={{ __html: t('memDreamDailyAt') }}
              />
              <input
                id="sMemDreamDailyAt"
                className="mono"
                placeholder="03:00"
                value={dreamDailyAt}
                onChange={(e) => {
                  setDreamDailyAt(e.target.value);
                  setTouched(true);
                }}
              />
            </div>
            <div className="fld">
              <label
                htmlFor="sMemDreamModel"
                dangerouslySetInnerHTML={{ __html: t('memDreamModel') }}
              />
              <ModelPickerField
                id="sMemDreamModel"
                title={t('model')}
                value={dreamModel}
                onChange={(nextVal) => {
                  if (nextVal === dreamModel) return;
                  setDreamModel(nextVal);
                  setTouched(true);
                }}
                harnesses={(settings?.harnesses || []).filter((h) => h.installed === true)}
                defaultHarness={settings?.defaultHarness || ''}
                models={models}
                modelNames={modelNames}
                lang={lang}
                placeholder={t('memDreamModelPh')}
                onLoadModels={onLoadModels}
              />
            </div>
          </div>
        )}
      </div>

      <div className="mem-cfg-sec">
        <div className="mem-cfg-sec-hd">
          <h3>{t('memEmbedSection')}</h3>
          <div className="mem-scope-seg" role="radiogroup" aria-label={t('memEmbedSection')}>
            {EMBED_MODES.map(([mode, lblKey]) => (
              <button
                key={mode}
                type="button"
                id={`sMemEmbedMode_${mode}`}
                role="radio"
                aria-checked={embedMode === mode}
                className={`mp${embedMode === mode ? ' on' : ''}`}
                onClick={() => {
                  setEmbedMode(mode);
                  setTouched(true);
                }}
              >
                {t(lblKey)}
              </button>
            ))}
          </div>
        </div>

        {embedMode === 'local' && (
          <LocalEmbedSection
            localEmbed={localEmbed}
            semantic={memStatus?.semantic ?? null}
            loading={localEmbedLoading}
            idleSec={embedIdleSec}
            mirrorUrl={embedMirrorUrl}
            installingModelId={installingModelId}
            cancellingInstall={cancellingInstall}
            switchingModelId={switchingModelId}
            uninstallingModelId={uninstallingModelId}
            unloadingServer={unloadingServer}
            lang={lang}
            onIdleSecChange={(val) => {
              setEmbedIdleSec(val);
              setTouched(true);
            }}
            onMirrorUrlChange={(val) => {
              setEmbedMirrorUrl(val);
              setTouched(true);
            }}
            onInstallModel={(id, activate) => void handleInstallLocalModel(id, activate)}
            onCancelInstall={() => void handleCancelLocalInstall()}
            onUseModel={(m) => void handleUseLocalModel(m)}
            onUninstallModel={handleUninstallLocalModel}
            onUnloadServer={() => void handleUnloadLocalServer()}
          />
        )}

        {embedMode === 'custom' && (
          <div className="set-stack">
            <div className="two">
              <div className="fld">
                <label htmlFor="sMemEmbedBaseUrl">{t('memEmbedBaseUrl')}</label>
                <input
                  id="sMemEmbedBaseUrl"
                  className="mono"
                  spellCheck={false}
                  placeholder={t('memEmbedBaseUrlPh')}
                  value={embedBaseUrl}
                  onChange={(e) => {
                    setEmbedBaseUrl(e.target.value);
                    setTouched(true);
                  }}
                />
              </div>
              <div className="fld">
                <label htmlFor="sMemEmbedModel">{t('memEmbedModel')}</label>
                <input
                  id="sMemEmbedModel"
                  className="mono"
                  spellCheck={false}
                  placeholder={t('memEmbedModelPh')}
                  value={embedModel}
                  onChange={(e) => {
                    setEmbedModel(e.target.value);
                    setTouched(true);
                  }}
                />
              </div>
            </div>
            <div className="fld">
              <label htmlFor="sMemEmbedApiKey">{t('memEmbedApiKey')}</label>
              <input
                id="sMemEmbedApiKey"
                type="password"
                className="mono"
                autoComplete="off"
                placeholder={hasSavedEmbedKey ? t('memEmbedApiKeySetPh') : t('memEmbedApiKeyPh')}
                value={embedApiKey}
                onChange={(e) => {
                  setEmbedApiKey(e.target.value);
                  setTouched(true);
                }}
              />
            </div>
          </div>
        )}
      </div>

      <details className="ts-adv">
        <summary className="link-btn">{t('memAdvSection')}</summary>
        <div className="ts-adv-body">
          <div className="two">
            <div className="fld">
              <label htmlFor="sMemSnapshotMax">{t('memSnapshotMaxChars')}</label>
              <input
                id="sMemSnapshotMax"
                type="number"
                min={500}
                className="mono"
                placeholder="12000"
                value={snapshotMaxChars}
                onChange={(e) => {
                  setSnapshotMaxChars(e.target.value);
                  setTouched(true);
                }}
              />
            </div>
            <div className="fld">
              <label htmlFor="sMemDreamMinMsgs">{t('memDreamMinMsgs')}</label>
              <input
                id="sMemDreamMinMsgs"
                type="number"
                min={1}
                className="mono"
                placeholder="6"
                value={dreamMinMsgs}
                onChange={(e) => {
                  setDreamMinMsgs(e.target.value);
                  setTouched(true);
                }}
              />
            </div>
          </div>
          <div className="mem-toggle-row">
            <label htmlFor="sMemDisableClaude">{t('memDisableClaudeAuto')}</label>
            <button
              type="button"
              id="sMemDisableClaude"
              role="switch"
              aria-checked={disableClaudeAuto}
              className={`sw${disableClaudeAuto ? ' on' : ''}`}
              onClick={() => {
                setDisableClaudeAuto((v) => !v);
                setTouched(true);
              }}
            />
          </div>
          <div>
            <div className="mem-toggle-row">
              <label htmlFor="sMemDedupExternal">{t('memDedupExternal')}</label>
              <button
                type="button"
                id="sMemDedupExternal"
                role="switch"
                aria-checked={coexistence === 'auto'}
                className={`sw${coexistence === 'auto' ? ' on' : ''}`}
                onClick={() => {
                  setCoexistence((v) => (v === 'auto' ? 'isolated' : 'auto'));
                  setTouched(true);
                }}
              />
            </div>
            <div className="hint mt-4">{t('memDedupExternalHint')}</div>
          </div>
          {showLegacyImport && (
            <div className="mem-compat-row" id="sMemLegacyImport">
              <div className="mem-compat-info">
                <span>{t('memLegacyImportLabel')}</span>
                {legacyCount > 0 && (
                  <span className="mem-compat-count">
                    {t('memLegacyImportCount', { n: legacyCount })}
                  </span>
                )}
              </div>
              <div className="mem-compat-acts">
                <select
                  id="sMemImportMode"
                  aria-label={t('memLegacyImportLabel')}
                  value={importMode}
                  onChange={(e) =>
                    setImportMode(e.target.value === 'all' ? 'all' : 'bots_only')
                  }
                >
                  <option value="bots_only">{t('memImportModeBots')}</option>
                  <option value="all">{t('memImportModeAll')}</option>
                </select>
                <button
                  type="button"
                  id="sMemImportBtn"
                  className="mp"
                  disabled={importing}
                  onClick={() => void handleLegacyImport()}
                >
                  {importing ? t('memImporting') : t('memImportBtn')}
                </button>
              </div>
            </div>
          )}
        </div>
      </details>

      <MemoryExtrasSection recentDreams={recentDreams} lang={lang} />

      {err && <div className="msg-err">{err}</div>}
    </section>
  );
};
