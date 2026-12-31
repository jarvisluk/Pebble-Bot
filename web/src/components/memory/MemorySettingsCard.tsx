import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { MemoryConfig, MemoryStatus, ResolvedLang, SettingsData } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { formatSemanticBadgeLabel, isSemanticReady, isSemanticWaiting, type MemoryEmbedMode } from '../../lib/localEmbed';
import { buildMemoryConfigPatch, isMemoryEmbeddingDirty, resolveMemoryBaseState } from '../../lib/memoryConfigPatch';
import { importFromMagpie, triggerMemoryDream, triggerMemoryReindex } from '../../lib/memoryApi';
import { MemoryExtrasSection } from './MemoryExtrasSection';

interface MemorySettingsCardProps {
  active: boolean;
  settings: SettingsData | null;
  memStatus: MemoryStatus | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  onOpenModelsSettings?: () => void;
  onOpenDevicesMaintenance?: () => void;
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
  memStatus,
  lang,
  onToast,
  onSettingsUpdated,
  onOpenModelsSettings,
  onOpenDevicesMaintenance,
  onRefreshAll,
  onConfigDirtyChange,
  saveConfigRef,
  resetConfigRef,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const baseCfg = useMemo<MemoryConfig>(() => settings?.memory ?? memStatus?.config ?? {}, [settings?.memory, memStatus?.config]);
  const baseState = useMemo(() => resolveMemoryBaseState(baseCfg), [baseCfg]);
  const {
    coexistence: baseCoexistence,
    dreamEnabled: baseDreamEnabled,
    dreamDailyAt: baseDreamDailyAt,
    dreamMinMsgs: baseDreamMinMsgs,
    embedMode: baseEmbedMode,
    embedLocalModel: baseEmbedLocalModel,
    embedIdleSec: baseEmbedIdleSec,
    embedMirrorUrl: baseEmbedMirrorUrl,
    embedBaseUrl: baseEmbedBaseUrl,
    embedModel: baseEmbedModel,
    hasSavedEmbedKey,
    snapshotMaxChars: baseSnapshotMaxChars,
    disableClaudeAuto: baseDisableClaudeAuto,
  } = baseState;

  const [coexistence, setCoexistence] = useState<'auto' | 'isolated'>(baseCoexistence);
  const [dreamEnabled, setDreamEnabled] = useState(baseDreamEnabled);
  const [dreamDailyAt, setDreamDailyAt] = useState(baseDreamDailyAt);
  const [dreamMinMsgs, setDreamMinMsgs] = useState(baseDreamMinMsgs);
  const [embedMode, setEmbedMode] = useState<MemoryEmbedMode>(baseEmbedMode);
  const [embedPreferredHost, setEmbedPreferredHost] = useState<string>(baseCfg.embedding?.preferredHost || '');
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

  const callbacksRef = useRef({ onRefreshAll });
  callbacksRef.current = { onRefreshAll };

  const settingsMemoryKey = useMemo(() => JSON.stringify(settings?.memory ?? null), [settings?.memory]);
  const prevSettingsMemoryKeyRef = useRef<string | null>(null);
  useEffect(() => {
    const prev = prevSettingsMemoryKeyRef.current;
    prevSettingsMemoryKeyRef.current = settingsMemoryKey;
    if (!active || prev === null || prev === settingsMemoryKey) return;
    void callbacksRef.current.onRefreshAll();
  }, [active, settingsMemoryKey]);

  const resetDraft = useCallback(() => {
    setCoexistence(baseCoexistence);
    setDreamEnabled(baseDreamEnabled);
    setDreamDailyAt(baseDreamDailyAt);
    setDreamMinMsgs(baseDreamMinMsgs);
    setEmbedMode(baseEmbedMode);
    setEmbedPreferredHost(baseCfg.embedding?.preferredHost || '');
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
    baseDreamMinMsgs,
    baseEmbedMode,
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
      setDreamMinMsgs(baseDreamMinMsgs);
      setEmbedMode(baseEmbedMode);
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
    baseDreamMinMsgs,
    baseEmbedMode,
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
        dreamMinMsgs.trim() !== baseDreamMinMsgs ||
        isMemoryEmbeddingDirty(baseState, {
          embedMode,
          embedLocalModel: baseEmbedLocalModel,
          embedIdleSec: baseEmbedIdleSec,
          embedMirrorUrl: baseEmbedMirrorUrl,
          embedBaseUrl,
          embedModel,
          embedApiKey,
        }) ||
        embedPreferredHost.trim() !== (baseCfg.embedding?.preferredHost || '').trim() ||
        snapshotMaxChars.trim() !== baseSnapshotMaxChars ||
        disableClaudeAuto !== baseDisableClaudeAuto),
  );

  useEffect(() => {
    onConfigDirtyChange(isDirty);
  }, [isDirty, onConfigDirtyChange]);

  const saveConfig = useCallback(async (): Promise<boolean> => {
    setSaving(true);
    setErr('');
    try {
      const built = buildMemoryConfigPatch(baseCfg, {
        coexistence,
        dreamEnabled,
        dreamDailyAt,
        dreamMinMsgs,
        embedMode,
        embedLocalModel: baseEmbedLocalModel,
        embedIdleSec: baseEmbedIdleSec,
        embedMirrorUrl: baseEmbedMirrorUrl,
        embedBaseUrl,
        embedModel,
        embedApiKey,
        snapshotMaxChars,
        disableClaudeAuto,
      });
      if (!built.ok) {
        const msg = translate(lang, built.errorKey);
        setErr(msg);
        onToast(msg);
        return false;
      }
      if (built.payload.embedding) {
        built.payload.embedding.preferredHost = embedPreferredHost.trim();
      }
      const next = await api<SettingsData>('/api/settings', { method: 'PUT', body: { memory: built.payload } });
      prevSettingsMemoryKeyRef.current = JSON.stringify(next.memory ?? null);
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
    baseCfg,
    baseEmbedIdleSec,
    baseEmbedLocalModel,
    baseEmbedMirrorUrl,
    coexistence,
    disableClaudeAuto,
    dreamDailyAt,
    dreamEnabled,
    dreamMinMsgs,
    embedApiKey,
    embedBaseUrl,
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
      onToast(t('memReindexDone', { docs: res.docsIndexed ?? 0, chunks: res.chunksIndexed ?? 0 }));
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
      onToast(t('memImportDone', { imported: res.imported ?? 0, skipped: res.skipped ?? 0 }));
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
  const embedApiKeySynced = Boolean(baseCfg.embedding?.apiKeySynced);

  return (
    <section className="set-card" id="sMemSettingsCard">
      <div className="set-card-hd">
        <div><h2>{t('memSettingsTitle')}</h2></div>
        <div className="mem-card-hd-acts">
          {memStatus?.semantic && (
            <span
              id="sMemCfgSemanticBadge"
              className={`mp${isSemanticReady(memStatus.semantic) ? ' ok' : isSemanticWaiting(memStatus.semantic) ? ' warn' : ''}`}
            >
              {formatSemanticBadgeLabel(memStatus.semantic, t)}
            </span>
          )}
          {typeof memStatus?.docCount === 'number' && (
            <span className="mp">{t('memIndexStats', { docs: memStatus.docCount, chunks: memStatus.chunkCount ?? 0 })}</span>
          )}
          <button type="button" id="sMemCfgSave" className="mp go" disabled={!isDirty || saving} onClick={() => void saveConfig()}>
            {saving ? t('saving') : t('save')}
          </button>
        </div>
      </div>

      <div className="row-inline-sm row-wrap">
        <button type="button" id="sMemRunDream" className="mp" disabled={dreamRunning} onClick={() => void handleRunDream()}>
          {dreamRunning ? t('memRunningDream') : t('memRunDreamBtn')}
        </button>
        <button type="button" id="sMemReindex" className="mp" disabled={reindexing} onClick={() => void handleReindex()}>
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
            onClick={() => { setDreamEnabled((v) => !v); setTouched(true); }}
          />
        </div>
        {dreamEnabled && (
          <div className="set-stack">
            <div className="fld">
              <label htmlFor="sMemDreamDailyAt" dangerouslySetInnerHTML={{ __html: t('memDreamDailyAt') }} />
              <input
                id="sMemDreamDailyAt"
                className="mono"
                placeholder="03:00"
                value={dreamDailyAt}
                onChange={(e) => { setDreamDailyAt(e.target.value); setTouched(true); }}
              />
            </div>
            <div className="bg-model-summary">
              <div className="bg-model-summary-meta">
                <span className="bg-model-summary-lbl">{t('bgModelSection')}</span>
                <span className={`bg-model-summary-val${settings?.backgroundModel?.effectiveLabel ? '' : ' muted'}`}>
                  {settings?.backgroundModel?.effectiveLabel || t('bgModelNotConfigured')}
                </span>
              </div>
              {onOpenModelsSettings && (
                <button type="button" id="sMemOpenBgModelBtn" className="mp" onClick={onOpenModelsSettings}>
                  {t('bgModelOpenModelsSettings')}
                </button>
              )}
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
                onClick={() => { setEmbedMode(mode); setTouched(true); }}
              >
                {t(lblKey)}
              </button>
            ))}
          </div>
        </div>

        {embedMode === 'local' && (
          <div className="set-stack">
            <div className="fld">
              <label htmlFor="sMemEmbedPreferredHost">{t('modelHostRunLocationLabel')}</label>
              <select
                id="sMemEmbedPreferredHost"
                value={embedPreferredHost}
                onChange={(e) => { setEmbedPreferredHost(e.target.value); setTouched(true); }}
              >
                <option value="">
                  {memStatus?.semantic?.recommendedHostName
                    ? t('modelHostAutoWithRec', { name: memStatus.semantic.recommendedHostName })
                    : t('modelHostAutoHighCompute')}
                </option>
                {(memStatus?.semantic?.meshPeers || []).map((p) => (
                  <option key={p.peerId} value={p.peerId}>
                    {p.name}
                    {p.hasDiscreteGpu ? ` (${p.gpuName || 'GPU'})` : ''}
                    {p.onBattery ? ` · ${t('modelHostPowerBattery')}` : ''}
                  </option>
                ))}
              </select>
            </div>
            {(memStatus?.semantic?.sharedVectorsReused ?? 0) > 0 && (
              <div className="set-card-desc">
                {t('memSharedVectorsReusedHint', { n: memStatus?.semantic?.sharedVectorsReused ?? 0 })}
              </div>
            )}
            <div className="bg-model-summary" id="sMemLocalMovedCard">
              <div className="bg-model-summary-meta">
                <span className="set-row-lbl">{t('memLocalEmbedMovedTitle')}</span>
                <span className="set-row-sub">{t('memLocalEmbedMovedDesc')}</span>
              </div>
              {onOpenDevicesMaintenance && (
                <button type="button" id="sMemOpenDevicesBtn" className="mp go" onClick={onOpenDevicesMaintenance}>
                  {t('memOpenDevicesBtn')}
                </button>
              )}
            </div>
          </div>
        )}

        {embedMode === 'custom' && (
          <div className="set-stack">
            {(baseCfg.embedding?.ownerHostId || memStatus?.semantic?.ownerHostId) && (
              <div className="bg-model-summary">
                <div className="bg-model-summary-meta">
                  <span className="set-row-sub">
                    {t('loopbackMeshOwnerHint', {
                      host:
                        baseCfg.embedding?.ownerHostName ||
                        memStatus?.semantic?.ownerHostName ||
                        baseCfg.embedding?.ownerHostId ||
                        memStatus?.semantic?.ownerHostId ||
                        '',
                    })}
                  </span>
                </div>
              </div>
            )}
            <div className="two">
              <div className="fld">
                <label htmlFor="sMemEmbedBaseUrl">{t('memEmbedBaseUrl')}</label>
                <input
                  id="sMemEmbedBaseUrl"
                  className="mono"
                  spellCheck={false}
                  placeholder={t('memEmbedBaseUrlPh')}
                  value={embedBaseUrl}
                  onChange={(e) => { setEmbedBaseUrl(e.target.value); setTouched(true); }}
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
                  onChange={(e) => { setEmbedModel(e.target.value); setTouched(true); }}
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
                onChange={(e) => { setEmbedApiKey(e.target.value); setTouched(true); }}
              />
              {embedApiKeySynced && (
                <div className="set-card-desc mt-4">{t('apiKeyVaultSyncedHint')}</div>
              )}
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
                onChange={(e) => { setSnapshotMaxChars(e.target.value); setTouched(true); }}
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
                onChange={(e) => { setDreamMinMsgs(e.target.value); setTouched(true); }}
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
              onClick={() => { setDisableClaudeAuto((v) => !v); setTouched(true); }}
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
                onClick={() => { setCoexistence((v) => (v === 'auto' ? 'isolated' : 'auto')); setTouched(true); }}
              />
            </div>
            <div className="hint mt-4">{t('memDedupExternalHint')}</div>
          </div>
          {showLegacyImport && (
            <div className="mem-compat-row" id="sMemLegacyImport">
              <div className="mem-compat-info">
                <span>{t('memLegacyImportLabel')}</span>
                {legacyCount > 0 && (
                  <span className="mem-compat-count">{t('memLegacyImportCount', { n: legacyCount })}</span>
                )}
              </div>
              <div className="mem-compat-acts">
                <select
                  id="sMemImportMode"
                  aria-label={t('memLegacyImportLabel')}
                  value={importMode}
                  onChange={(e) => setImportMode(e.target.value === 'all' ? 'all' : 'bots_only')}
                >
                  <option value="bots_only">{t('memImportModeBots')}</option>
                  <option value="all">{t('memImportModeAll')}</option>
                </select>
                <button type="button" id="sMemImportBtn" className="mp" disabled={importing} onClick={() => void handleLegacyImport()}>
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
