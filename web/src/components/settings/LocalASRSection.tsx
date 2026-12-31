import React from 'react';
import type { LocalASRModelInfo, LocalASRStatus, ResolvedLang, VoiceASRConfig } from '../../types';
import { translate } from '../../lib/i18n';
import { formatInstallByteProgress, MAX_LOCAL_EMBED_IDLE_SEC } from '../../lib/localEmbed';

interface LocalASRSectionProps {
  localAsr: LocalASRStatus | null;
  voiceAsr?: VoiceASRConfig | null;
  hostId: string;
  hostName?: string;
  loading: boolean;
  readOnly?: boolean;
  idleSec: string;
  mirrorUrl: string;
  installingModelId: string | null;
  cancellingInstall: boolean;
  switchingModelId: string | null;
  uninstallingModelId: string | null;
  unloadingServer: boolean;
  settingPrimary?: boolean;
  lang: ResolvedLang;
  onIdleSecChange: (value: string) => void;
  onMirrorUrlChange: (value: string) => void;
  onInstallModel: (modelId: string, activate: boolean) => void;
  onCancelInstall: () => void;
  onUseModel: (model: LocalASRModelInfo) => void;
  onUninstallModel: (model: LocalASRModelInfo) => void;
  onUnloadServer: () => void;
  onSetPrimaryHost?: () => void;
}

function formatSizeMB(bytes: number): string {
  if (!bytes || bytes <= 0) return '';
  const mb = Math.round(bytes / (1024 * 1024));
  return `${mb} MB`;
}

export const LocalASRSection: React.FC<LocalASRSectionProps> = ({
  localAsr,
  voiceAsr,
  hostId,
  loading,
  readOnly = false,
  idleSec,
  mirrorUrl,
  installingModelId,
  cancellingInstall,
  switchingModelId,
  uninstallingModelId,
  unloadingServer,
  settingPrimary = false,
  lang,
  onIdleSecChange,
  onMirrorUrlChange,
  onInstallModel,
  onCancelInstall,
  onUseModel,
  onUninstallModel,
  onUnloadServer,
  onSetPrimaryHost,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const install = localAsr?.install;
  const anyInstallActive = Boolean(install?.active);
  const progressPct =
    install?.active && install.bytesTotal && install.bytesTotal > 0
      ? Math.max(0, Math.min(100, Math.round(((install.bytesDone || 0) / install.bytesTotal) * 100)))
      : null;
  const progressBytes = install?.active ? formatInstallByteProgress(install.bytesDone, install.bytesTotal) : '';
  const models = localAsr?.models || [];
  const busyOther = installingModelId !== null || switchingModelId !== null || uninstallingModelId !== null;
  const canLocalInstall = !readOnly && Boolean(localAsr?.supported || localAsr?.runtimeInstalled);
  const isPrimaryHost = Boolean(
    voiceAsr?.preferredHost && hostId && voiceAsr.preferredHost.toLowerCase() === hostId.toLowerCase(),
  );
  const isRecommended = Boolean(
    voiceAsr?.recommendedHostId && hostId && voiceAsr.recommendedHostId.toLowerCase() === hostId.toLowerCase(),
  );

  return (
    <div className="set-stack" id="sVoiceLocalAsrPanel">
      <div className="hint">{t('voiceLocalAsrHint')}</div>

      <div className="row-inline-sm row-wrap">
        {isPrimaryHost && <span className="mp ok">{t('voiceAsrPrimaryHostBadge')}</span>}
        {!isPrimaryHost && isRecommended && <span className="mp">{t('modelHostRecommendedBadge')}</span>}
        {onSetPrimaryHost && !isPrimaryHost && (
          <button
            type="button"
            id="sVoiceLocalAsrSetPrimary"
            className="mp"
            disabled={readOnly || settingPrimary}
            onClick={onSetPrimaryHost}
          >
            {settingPrimary ? t('saving') : t('voiceAsrSetPrimaryHostBtn')}
          </button>
        )}
      </div>

      {models.length > 0 ? (
        <div className="mem-local-models" id="sVoiceLocalAsrModels">
          {models.map((m) => {
            const isDownloadingThis = Boolean(anyInstallActive && install?.modelId === m.id);
            const isActive = Boolean(
              m.active || (voiceAsr?.provider === 'local' && voiceAsr?.localModel === m.id && m.installed),
            );
            const sizeText = formatSizeMB(m.sizeBytes);
            return (
              <div key={m.id} className="mem-local-row" data-model-id={m.id}>
                <div className="mem-local-top">
                  <div className="mem-local-main">
                    <div className="mem-local-hd">
                      <span className="mem-local-name">{m.name}</span>
                      {m.recommended && <span className="mp">{t('memLocalRecommended')}</span>}
                      {isActive && <span className="mp ok">{t('voiceModelActive')}</span>}
                      {!isActive && m.installed && <span className="mp">{t('voiceModelInstalled')}</span>}
                    </div>
                    {sizeText && <div className="mem-local-specs">{sizeText}</div>}
                  </div>

                  <div className="mem-local-acts">
                    {isDownloadingThis ? (
                      <button
                        type="button"
                        id={`sVoiceLocalAsrCancel_${m.id}`}
                        className="mp bad"
                        disabled={cancellingInstall}
                        onClick={onCancelInstall}
                      >
                        {cancellingInstall ? t('memLocalCancelling') : t('cancel')}
                      </button>
                    ) : (
                      <>
                        {m.installed && !isActive && (
                          <button
                            type="button"
                            id={`sVoiceLocalAsrUse_${m.id}`}
                            className="mp go"
                            disabled={readOnly || anyInstallActive || busyOther}
                            onClick={() => onUseModel(m)}
                          >
                            {switchingModelId === m.id ? t('saving') : t('voiceModelUse')}
                          </button>
                        )}
                        {!m.installed && (
                          <button
                            type="button"
                            id={`sVoiceLocalAsrInstall_${m.id}`}
                            className="mp go"
                            disabled={!canLocalInstall || anyInstallActive || busyOther}
                            onClick={() => onInstallModel(m.id, true)}
                          >
                            {installingModelId === m.id ? t('memLocalStarting') : t('voiceModelDownload')}
                          </button>
                        )}
                        {m.installed && (
                          <button
                            type="button"
                            id={`sVoiceLocalAsrUninstall_${m.id}`}
                            className="mp"
                            disabled={readOnly || anyInstallActive || busyOther}
                            onClick={() => onUninstallModel(m)}
                          >
                            {uninstallingModelId === m.id ? t('memLocalUninstalling') : t('memEmbedRemoveLocal')}
                          </button>
                        )}
                      </>
                    )}
                  </div>
                </div>

                {isDownloadingThis && (
                  <div className="mem-local-prog">
                    <div className="mem-local-prog-hd">
                      <span>{t('memLocalStageModel')}</span>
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
        <div className="msg-err" id="sVoiceLocalAsrInstallErr">{install.error}</div>
      )}

      <div className="mem-local-device-sec" id="sVoiceLocalAsrDeviceSec">
        <div className="mem-local-device-hd">
          <span className="mem-local-device-title">{t('voiceLocalAsrDeviceSection')}</span>
          <span className="hint">{t('voiceLocalAsrDeviceHint')}</span>
        </div>

        {localAsr && (
          <div className="mem-local-status">
            <div className="row-inline-sm row-wrap">
              <span className={`mp${localAsr.runtimeInstalled ? ' ok' : ''}`}>
                {localAsr.runtimeInstalled ? t('voiceLocalAsrRuntimeReady') : t('voiceLocalAsrRuntimeMissing')}
              </span>
              <span className={`mp${localAsr.running ? ' ok' : ''}`}>
                {localAsr.running ? t('memLocalProcRunning') : t('memLocalProcIdle')}
              </span>
            </div>
            {localAsr.running && (
              <button
                type="button"
                id="sVoiceLocalAsrUnload"
                className="mp"
                disabled={readOnly || unloadingServer}
                onClick={onUnloadServer}
              >
                {unloadingServer ? t('memLocalUnloading') : t('memLocalUnloadBtn')}
              </button>
            )}
          </div>
        )}

        <div className="two">
          <div className="fld">
            <label htmlFor="sVoiceLocalAsrIdleSec">{t('memLocalIdleSecLbl')}</label>
            <input
              id="sVoiceLocalAsrIdleSec"
              type="number"
              min={0}
              max={MAX_LOCAL_EMBED_IDLE_SEC}
              className="mono"
              placeholder="300"
              disabled={readOnly}
              value={idleSec}
              onChange={(e) => onIdleSecChange(e.target.value)}
            />
          </div>
          <div className="fld">
            <label htmlFor="sVoiceLocalAsrMirrorUrl">{t('memLocalMirrorUrlLbl')}</label>
            <input
              id="sVoiceLocalAsrMirrorUrl"
              className="mono"
              spellCheck={false}
              disabled={readOnly}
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
