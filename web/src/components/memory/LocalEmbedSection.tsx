import React from 'react';
import type {
  LocalEmbedModelInfo,
  LocalEmbedStatus,
  MemorySemanticStatus,
  ResolvedLang,
} from '../../types';
import { translate } from '../../lib/i18n';
import {
  allRemoteMeshEmbedPeers,
  calcInstallProgressPercent,
  formatInstallByteProgress,
  formatLocalModelSpecs,
  isModelActiveViaMesh,
  localEmbedStageKey,
  MAX_LOCAL_EMBED_IDLE_SEC,
  remoteMeshPeersForModel,
} from '../../lib/localEmbed';

interface LocalEmbedSectionProps {
  localEmbed: LocalEmbedStatus | null;
  semantic?: MemorySemanticStatus | null;
  loading: boolean;
  idleSec: string;
  mirrorUrl: string;
  installingModelId: string | null;
  cancellingInstall: boolean;
  switchingModelId: string | null;
  uninstallingModelId: string | null;
  unloadingServer: boolean;
  lang: ResolvedLang;
  onIdleSecChange: (value: string) => void;
  onMirrorUrlChange: (value: string) => void;
  onInstallModel: (modelId: string) => void;
  onCancelInstall: () => void;
  onUseModel: (model: LocalEmbedModelInfo, viaMesh?: boolean) => void;
  onUninstallModel: (model: LocalEmbedModelInfo) => void;
  onUnloadServer: () => void;
}

export const LocalEmbedSection: React.FC<LocalEmbedSectionProps> = ({
  localEmbed,
  semantic,
  loading,
  idleSec,
  mirrorUrl,
  installingModelId,
  cancellingInstall,
  switchingModelId,
  uninstallingModelId,
  unloadingServer,
  lang,
  onIdleSecChange,
  onMirrorUrlChange,
  onInstallModel,
  onCancelInstall,
  onUseModel,
  onUninstallModel,
  onUnloadServer,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const install = localEmbed?.install;
  const anyInstallActive = Boolean(install?.active);
  const progressPct = calcInstallProgressPercent(install);
  const progressBytes =
    install?.stage === 'runtime' || install?.stage === 'model'
      ? formatInstallByteProgress(install.bytesDone, install.bytesTotal)
      : '';
  const stageKey = localEmbedStageKey(install?.stage);
  const stageText = stageKey ? t(stageKey) : install?.stage || '';
  const models = localEmbed?.models || [];
  const remoteMeshPeers = allRemoteMeshEmbedPeers(semantic);
  const remoteMeshNames = remoteMeshPeers.map((p) => p.name || p.peerId).join(', ');
  const busyOther =
    installingModelId !== null || switchingModelId !== null || uninstallingModelId !== null;

  return (
    <div className="set-stack" id="sMemLocalPanel">
      <div className="hint">{t('memLocalHint')}</div>

      {localEmbed && !localEmbed.supported && (
        <div className="note" id="sMemLocalUnsupported">
          {t('memLocalUnsupported')}
        </div>
      )}

      {localEmbed ? (
        <div className="mem-local-status">
          <div className="row-inline-sm row-wrap">
            <span
              id="sMemLocalRuntimePill"
              className={`mp${localEmbed.runtimeInstalled ? ' ok' : ''}`}
            >
              {localEmbed.runtimeInstalled
                ? t('memLocalRuntimeReady')
                : t('memLocalRuntimeMissing')}
            </span>
            <span
              id="sMemLocalProcPill"
              className={`mp${localEmbed.running ? ' ok' : ''}`}
            >
              {localEmbed.running ? t('memLocalProcRunning') : t('memLocalProcIdle')}
            </span>
            {remoteMeshNames && (
              <span id="sMemMeshReadyPill" className="mp ok">
                {t('memSemanticMeshReady', { peers: remoteMeshNames })}
              </span>
            )}
          </div>
          {localEmbed.running && (
            <button
              type="button"
              id="sMemLocalUnload"
              className="mp"
              disabled={unloadingServer}
              onClick={onUnloadServer}
            >
              {unloadingServer ? t('memLocalUnloading') : t('memLocalUnloadBtn')}
            </button>
          )}
        </div>
      ) : (
        loading && <div className="hint">{t('loadingEllipsis')}</div>
      )}

      {models.length > 0 && (
        <div className="mem-local-models" id="sMemLocalModels">
          {models.map((m) => {
            const isDownloadingThis = Boolean(anyInstallActive && install?.modelId === m.id);
            const isReady = Boolean(m.installed && localEmbed?.runtimeInstalled);
            const isActive = Boolean(m.active);
            const modelMeshPeers = remoteMeshPeersForModel(semantic, m.id);
            const modelMeshNames = modelMeshPeers.map((p) => p.name || p.peerId).join(', ');
            const isMeshActive = isModelActiveViaMesh(semantic, m.id, isReady);
            const activeMeshPeer = semantic?.routePeerName || modelMeshPeers[0]?.name || '';
            const specs = formatLocalModelSpecs(m);

            return (
              <div key={m.id} className="mem-local-row" data-model-id={m.id}>
                <div className="mem-local-top">
                  <div className="mem-local-main">
                    <div className="mem-local-hd">
                      <span className="mem-local-name">{m.name}</span>
                      {m.recommended && (
                        <span className="mp">{t('memLocalRecommended')}</span>
                      )}
                      {m.installed && !isActive && (
                        <span className="mp">{t('memLocalInstalled')}</span>
                      )}
                      {isMeshActive && activeMeshPeer && (
                        <span className="mp ok">
                          {t('memMeshActiveOn', { peer: activeMeshPeer })}
                        </span>
                      )}
                      {modelMeshNames && !isMeshActive && (
                        <span className="mp">
                          {t('memMeshAvailableOn', { peers: modelMeshNames })}
                        </span>
                      )}
                    </div>
                    {specs && <div className="mem-local-specs">{specs}</div>}
                  </div>

                  <div className="mem-local-acts">
                    {isDownloadingThis ? (
                      <button
                        type="button"
                        id={`sMemLocalCancel_${m.id}`}
                        className="mp bad"
                        disabled={cancellingInstall}
                        onClick={onCancelInstall}
                      >
                        {cancellingInstall ? t('memLocalCancelling') : t('cancel')}
                      </button>
                    ) : !isReady ? (
                      <>
                        {modelMeshPeers.length > 0 && !isMeshActive && (
                          <button
                            type="button"
                            id={`sMemMeshUse_${m.id}`}
                            className="mp go"
                            disabled={anyInstallActive || busyOther}
                            onClick={() => onUseModel(m, true)}
                          >
                            {switchingModelId === m.id ? t('saving') : t('memMeshUseBtn')}
                          </button>
                        )}
                        <button
                          type="button"
                          id={`sMemLocalInstall_${m.id}`}
                          className={`mp${modelMeshPeers.length > 0 ? '' : ' go'}`}
                          disabled={
                            !localEmbed?.supported || anyInstallActive || busyOther
                          }
                          onClick={() => onInstallModel(m.id)}
                        >
                          {installingModelId === m.id
                            ? t('memLocalStarting')
                            : modelMeshPeers.length > 0
                              ? t('memLocalInstallOnly')
                              : t('memLocalInstallBtn')}
                        </button>
                        {m.installed && (
                          <button
                            type="button"
                            id={`sMemLocalUninstall_${m.id}`}
                            className="mp"
                            disabled={anyInstallActive || busyOther}
                            onClick={() => onUninstallModel(m)}
                          >
                            {uninstallingModelId === m.id
                              ? t('memLocalUninstalling')
                              : t('memLocalUninstallBtn')}
                          </button>
                        )}
                      </>
                    ) : isActive ? (
                      <>
                        <span className="mp ok">{t('memLocalActive')}</span>
                        <button
                          type="button"
                          id={`sMemLocalUninstall_${m.id}`}
                          className="mp"
                          disabled={anyInstallActive || busyOther}
                          onClick={() => onUninstallModel(m)}
                        >
                          {uninstallingModelId === m.id
                            ? t('memLocalUninstalling')
                            : t('memLocalUninstallBtn')}
                        </button>
                      </>
                    ) : (
                      <>
                        <button
                          type="button"
                          id={`sMemLocalUse_${m.id}`}
                          className="mp go"
                          disabled={anyInstallActive || busyOther}
                          onClick={() => onUseModel(m, false)}
                        >
                          {switchingModelId === m.id ? t('saving') : t('memLocalUseBtn')}
                        </button>
                        <button
                          type="button"
                          id={`sMemLocalUninstall_${m.id}`}
                          className="mp"
                          disabled={anyInstallActive || busyOther}
                          onClick={() => onUninstallModel(m)}
                        >
                          {uninstallingModelId === m.id
                            ? t('memLocalUninstalling')
                            : t('memLocalUninstallBtn')}
                        </button>
                      </>
                    )}
                  </div>
                </div>

                {isDownloadingThis && (
                  <div className="mem-local-prog">
                    <div className="mem-local-prog-hd">
                      <span>{stageText}</span>
                      {progressBytes && <span className="mono">{progressBytes}</span>}
                    </div>
                    <div
                      className="mem-local-bar"
                      role="progressbar"
                      aria-valuemin={0}
                      aria-valuemax={100}
                      aria-valuenow={progressPct ?? undefined}
                    >
                      <div
                        className={`mem-local-bar-fill${progressPct === null ? ' indet' : ''}`}
                        style={progressPct !== null ? { width: `${progressPct}%` } : undefined}
                      />
                    </div>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}

      {install && !install.active && install.error && (
        <div className="msg-err" id="sMemLocalInstallErr">
          {install.error}
        </div>
      )}

      <div className="two">
        <div className="fld">
          <label htmlFor="sMemLocalIdleSec">{t('memLocalIdleSecLbl')}</label>
          <input
            id="sMemLocalIdleSec"
            type="number"
            min={0}
            max={MAX_LOCAL_EMBED_IDLE_SEC}
            className="mono"
            placeholder="300"
            value={idleSec}
            onChange={(e) => onIdleSecChange(e.target.value)}
          />
        </div>
        <div className="fld">
          <label htmlFor="sMemLocalMirrorUrl">{t('memLocalMirrorUrlLbl')}</label>
          <input
            id="sMemLocalMirrorUrl"
            className="mono"
            spellCheck={false}
            placeholder={t('memLocalMirrorUrlPh')}
            value={mirrorUrl}
            onChange={(e) => onMirrorUrlChange(e.target.value)}
          />
        </div>
      </div>
    </div>
  );
};
