import React from 'react';
import type {
  LocalEmbedModelInfo,
  LocalEmbedStatus,
  MemorySemanticStatus,
  ResolvedLang,
} from '../../types';
import { translate } from '../../lib/i18n';
import {
  calcInstallProgressPercent,
  formatInstallByteProgress,
  formatLocalModelSpecs,
  installedDeviceLabelsForModel,
  isBuiltinModelSelected,
  isSemanticReady,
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
  onInstallModel: (modelId: string, activate: boolean) => void;
  onCancelInstall: () => void;
  onUseModel: (model: LocalEmbedModelInfo) => void;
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
  const busyOther =
    installingModelId !== null || switchingModelId !== null || uninstallingModelId !== null;
  const canLocalInstall = Boolean(localEmbed?.supported || localEmbed?.runtimeInstalled);
  const semanticReady = isSemanticReady(semantic);

  return (
    <div className="set-stack" id="sMemLocalPanel">
      <div className="hint">{t('memLocalHint')}</div>

      {models.length > 0 ? (
        <div className="mem-local-models" id="sMemLocalModels">
          {models.map((m) => {
            const isDownloadingThis = Boolean(anyInstallActive && install?.modelId === m.id);
            const isLocalReady = Boolean(m.installed && localEmbed?.runtimeInstalled);
            const remotePeers = remoteMeshPeersForModel(semantic, m.id);
            const hasAnyProvider = isLocalReady || remotePeers.length > 0;
            const isSelected = isBuiltinModelSelected(semantic, m.id) || Boolean(m.active);
            const installedLabels = installedDeviceLabelsForModel(
              semantic,
              m.id,
              isLocalReady,
              t('memEmbedThisDevice')
            );
            const routePeer = semantic?.routePeerName || remotePeers[0]?.name || '';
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
                      {isSelected && semanticReady && semantic?.routeIsLocal !== true && routePeer && (
                        <span className="mp ok">
                          {t('memEmbedActivePeer', { peer: routePeer })}
                        </span>
                      )}
                      {isSelected && semanticReady && (semantic?.routeIsLocal === true || !routePeer) && (
                        <span className="mp ok">{t('memEmbedActiveLocal')}</span>
                      )}
                      {isSelected && !semanticReady && (
                        <span className="mp warn">{t('memEmbedActiveWaiting')}</span>
                      )}
                      {installedLabels.length > 0 && (
                        <span className="mp">
                          {t('memEmbedInstalledOn', {
                            devices: installedLabels.join(', '),
                          })}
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
                    ) : (
                      <>
                        {!isSelected && hasAnyProvider && (
                          <button
                            type="button"
                            id={`sMemLocalUse_${m.id}`}
                            className="mp go"
                            disabled={anyInstallActive || busyOther}
                            onClick={() => onUseModel(m)}
                          >
                            {switchingModelId === m.id ? t('saving') : t('memEmbedEnableBtn')}
                          </button>
                        )}
                        {!hasAnyProvider && (
                          <button
                            type="button"
                            id={`sMemLocalInstall_${m.id}`}
                            className="mp go"
                            disabled={!canLocalInstall || anyInstallActive || busyOther}
                            onClick={() => onInstallModel(m.id, true)}
                          >
                            {installingModelId === m.id
                              ? t('memLocalStarting')
                              : isSelected
                                ? t('memEmbedDownloadLocal')
                                : t('memLocalInstallBtn')}
                          </button>
                        )}
                        {!isLocalReady && hasAnyProvider && (
                          <button
                            type="button"
                            id={`sMemLocalInstall_${m.id}`}
                            className="mp"
                            disabled={!canLocalInstall || anyInstallActive || busyOther}
                            onClick={() => onInstallModel(m.id, false)}
                          >
                            {installingModelId === m.id
                              ? t('memLocalStarting')
                              : t('memEmbedDownloadLocal')}
                          </button>
                        )}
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
                              : t('memEmbedRemoveLocal')}
                          </button>
                        )}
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
      ) : (
        loading && <div className="hint">{t('loadingEllipsis')}</div>
      )}

      {install && !install.active && install.error && (
        <div className="msg-err" id="sMemLocalInstallErr">
          {install.error}
        </div>
      )}

      <div className="mem-local-device-sec" id="sMemLocalDeviceSec">
        <div className="mem-local-device-hd">
          <span className="mem-local-device-title">{t('memEmbedDeviceSection')}</span>
          <span className="hint">{t('memEmbedDeviceHint')}</span>
        </div>

        {localEmbed && !localEmbed.supported && (
          <div className="note" id="sMemLocalUnsupported">
            {t('memLocalUnsupported')}
          </div>
        )}

        {localEmbed && (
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
    </div>
  );
};
