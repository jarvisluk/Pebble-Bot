import React, { useEffect, useState } from 'react';
import type { ConfirmOptions, NodeInfo, ResolvedLang, ResolvedUIMode, ServerInfo, UpdateStatus } from '../../types';
import { CLIENT_PROTOCOL, safeHttpsUrl } from '../../lib/api';
import { diagLogger } from '../../lib/diagnosticsLogger';
import { translate } from '../../lib/i18n';
import { formatMonthDayTime } from '../../lib/theme';
import { ConfigSnapshotsSection } from './ConfigSnapshotsSection';
import { DiagnosticsLogsModal } from './DiagnosticsLogsModal';
import { MCPServersSection } from './MCPServersSection';

interface SystemTabProps {
  lang: ResolvedLang;
  resolvedUiMode: ResolvedUIMode;
  nodes: NodeInfo[];
  serverInfo: ServerInfo | null;
  updateStatus: UpdateStatus | null;
  updateChecking: boolean;
  canCheckUpdate: boolean;
  canApplyUpdate: boolean;
  onCheckUpdates: () => Promise<void>;
  onApplyUpdate: () => Promise<void>;
  onCancelUpdate: () => Promise<void>;
  onSaveUpdateConfig: (patch: {
    autoCheck?: boolean;
    autoApply?: boolean;
    autoFollowPeers?: boolean;
    interval?: string;
    channel?: string;
  }) => Promise<void>;
  onReopenUnbox: () => void;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onReloadSettings?: (fresh?: boolean) => Promise<unknown>;
  onReloadBots?: () => Promise<void>;
}

export const SystemTab: React.FC<SystemTabProps> = ({
  lang,
  resolvedUiMode,
  nodes,
  serverInfo,
  updateStatus,
  updateChecking,
  canCheckUpdate,
  canApplyUpdate,
  onCheckUpdates,
  onApplyUpdate,
  onCancelUpdate,
  onSaveUpdateConfig,
  onReopenUnbox,
  onToast,
  onConfirm,
  onReloadSettings,
  onReloadBots,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [diagOpen, setDiagOpen] = useState(false);
  const [diagUploading, setDiagUploading] = useState(false);
  const canDebugLogs = Boolean(serverInfo?.capabilities?.includes('debug.logs'));

  useEffect(() => {
    diagLogger.setUploadEnabled(canDebugLogs);
  }, [canDebugLogs]);

  const state = updateStatus?.state || 'idle';
  const isChecking = updateChecking || state === 'checking';
  const isApplying =
    state === 'downloading' ||
    state === 'verifying' ||
    state === 'waiting_idle' ||
    state === 'draining' ||
    state === 'restarting';
  const latest = updateStatus?.latest;
  const hasUpdate = Boolean(updateStatus?.hasUpdate && latest?.version);
  const safeReleaseUrl = safeHttpsUrl(latest?.url);
  const canSelfUpdate = Boolean(canApplyUpdate && updateStatus?.selfUpdateSupported);
  const checkedText = updateStatus?.checkedAt ? formatMonthDayTime(updateStatus.checkedAt, lang) : '';
  const targetVerLabel = updateStatus?.targetVersion
    ? `v${updateStatus.targetVersion}`
    : latest?.tag || (latest?.version ? `v${latest.version}` : '');
  const drain = updateStatus?.drain;
  const drainActiveCount = drain ? drain.activeTurns + drain.queuedTurns + drain.activeTasks : 0;

  const applyingText = (() => {
    switch (state) {
      case 'downloading':
        if (updateStatus?.sourcePeer) {
          return t('updateDownloadingFromPeer', {
            version: targetVerLabel,
            peer: updateStatus.sourcePeer,
            progress: updateStatus?.progress ?? 0,
          });
        }
        return t('updateDownloading', { version: targetVerLabel, progress: updateStatus?.progress ?? 0 });
      case 'verifying':
        return t('updateVerifying', { version: targetVerLabel });
      case 'waiting_idle': {
        const sec = Math.max(drain?.idleSeconds ?? 0, 1);
        if (drainActiveCount > 0) {
          return t('updateWaitingIdleBusy', { count: drainActiveCount, seconds: sec });
        }
        return t('updateWaitingIdle', { seconds: sec });
      }
      case 'draining':
        return t('updateDraining', { count: Math.max(drainActiveCount, 0) });
      case 'restarting':
        return t('updateRestarting');
      default:
        return '';
    }
  })();

  const errorText = (() => {
    if (state !== 'error') return '';
    switch (updateStatus?.errorCode) {
      case 'rate_limited':
        return t('updateErrRateLimited');
      case 'network_error':
        return t('updateErrNetwork');
      case 'self_update_unsupported':
        return t('updateErrUnsupported');
      case 'not_writable':
        return t('updateErrNotWritable');
      case 'asset_not_found':
        return t('updateErrAssetNotFound');
      case 'bundle_incompatible':
        return t('updateErrBundleIncompatible');
      case 'peer_unavailable':
        return t('updateErrPeerUnavailable');
      case 'checksum_mismatch':
        return t('updateErrChecksum');
      case 'signature_invalid':
        return t('updateErrSignature');
      case 'downgrade_blocked':
        return t('updateErrDowngrade');
      case 'release_yanked':
        return t('updateErrYanked');
      case 'verify_failed':
        return t('updateErrVerify');
      case 'drain_timeout':
        return t('updateErrDrainTimeout');
      case 'apply_failed':
        return t('updateErrApply');
      case 'local_update_forbidden':
        return t('updateErrLocalForbidden');
      case 'invalid_local_artifact':
        return t('updateErrInvalidLocal');
      default:
        return updateStatus?.error || t('updateErrGeneric');
    }
  })();

  const autoCheck = updateStatus?.config?.autoCheck ?? true;
  const autoApply = updateStatus?.config?.autoApply ?? false;
  const autoFollowPeers = updateStatus?.config?.autoFollowPeers ?? true;
  const minClientVersion = (latest?.compat?.minClientVersion || latest?.minClientVersion || '').trim();
  const hardCompatGate = Boolean(latest?.compat?.hardGate);
  const rolledBackFrom = (updateStatus?.rolledBackFrom || '').trim();
  const interval = updateStatus?.config?.interval || '6h';
  const channel = updateStatus?.config?.channel || 'stable';
  const showDev = resolvedUiMode.showDeveloperSettings;
  const showPeerFollow = nodes.length > 1 || resolvedUiMode.categories.devicesNet || showDev;

  const externalArrow = (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M7 17L17 7M9 7h8v8" />
    </svg>
  );

  return (
    <div id="sTabSystem" className="tab-pane tab-anim">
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
                  ) : errorText ? (
                    <span className="update-err">{errorText}</span>
                  ) : (
                    <span className="update-meta">{checkedText ? t('updateUpToDate') : t('updateNeverChecked')}</span>
                  )}
                </div>
                <div className="set-row-ctrl">
                  {isApplying ? (
                    state !== 'restarting' && (
                      <button type="button" id="sCancelUpdate" className="mp" onClick={() => void onCancelUpdate()}>
                        {t('updateCancelBtn')}
                      </button>
                    )
                  ) : (
                    <>
                      {hasUpdate && canSelfUpdate && (
                        <button type="button" id="sApplyUpdate" className="mp go" onClick={() => void onApplyUpdate()}>
                          {t('updateApplyBtn')}
                        </button>
                      )}
                      <button
                        type="button"
                        id="sCheckUpdate"
                        className="mp"
                        disabled={isChecking || isApplying}
                        onClick={() => void onCheckUpdates()}
                      >
                        {isChecking ? t('updateChecking') : t('updateCheckBtn')}
                      </button>
                    </>
                  )}
                </div>
              </div>

              {rolledBackFrom && (
                <div className="set-row">
                  <span className="update-err">{t('updateRolledBack', { version: rolledBackFrom })}</span>
                </div>
              )}

              {hasUpdate && minClientVersion && (
                <div className="set-row">
                  <span className={hardCompatGate ? 'update-err' : 'update-meta'}>
                    {t(hardCompatGate ? 'updateCompatHard' : 'updateCompatSoft', { version: minClientVersion })}
                  </span>
                </div>
              )}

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

          {updateStatus && (
            <>
            <section className="set-card set-card-rows">
              <div className="set-row">
                <label htmlFor="sUpdateAuto" className="set-row-lbl">{t('updateAutoCheck')}</label>
                <div className="set-row-ctrl">
                  <button
                    type="button"
                    id="sUpdateAuto"
                    role="switch"
                    aria-checked={autoCheck}
                    className={`sw${autoCheck ? ' on' : ''}`}
                    onClick={() => void onSaveUpdateConfig({ autoCheck: !autoCheck })}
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
                    className={`sw${autoApply ? ' on' : ''}`}
                    onClick={() => void onSaveUpdateConfig({ autoApply: !autoApply })}
                  />
                </div>
              </div>

              {showPeerFollow && (
                <div className="set-row">
                  <label htmlFor="sUpdateAutoFollowPeers" className="set-row-lbl">{t('updateAutoFollowPeers')}</label>
                  <div className="set-row-ctrl">
                    <button
                      type="button"
                      id="sUpdateAutoFollowPeers"
                      role="switch"
                      aria-checked={autoFollowPeers}
                      className={`sw${autoFollowPeers ? ' on' : ''}`}
                      onClick={() => void onSaveUpdateConfig({ autoFollowPeers: !autoFollowPeers })}
                    />
                  </div>
                </div>
              )}

              {autoCheck && showDev && (
                <div className="set-row">
                  <label htmlFor="sUpdateInterval" className="set-row-lbl">{t('updateInterval')}</label>
                  <div className="set-row-ctrl">
                    <select id="sUpdateInterval" value={interval} onChange={(e) => void onSaveUpdateConfig({ interval: e.target.value })}>
                      <option value="30m">{t('updateInterval_30m')}</option>
                      <option value="1h">{t('updateInterval_1h')}</option>
                      <option value="6h">{t('updateInterval_6h')}</option>
                      <option value="24h">{t('updateInterval_24h')}</option>
                    </select>
                  </div>
                </div>
              )}

              {showDev && (
                <div className="set-row">
                  <label htmlFor="sUpdateChannel" className="set-row-lbl">{t('updateChannel')}</label>
                  <div className="set-row-ctrl">
                    <select id="sUpdateChannel" value={channel} onChange={(e) => void onSaveUpdateConfig({ channel: e.target.value })}>
                      <option value="stable">{t('updateChannel_stable')}</option>
                      <option value="prerelease">{t('updateChannel_prerelease')}</option>
                    </select>
                  </div>
                </div>
              )}
            </section>
            <p className="set-group-ft">{t('updateScopeNote')}</p>
            </>
          )}
        </>
      )}

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('diagAndOnboardingSection')}</h2>
        </div>
        <section className="set-card set-card-rows">
          {(!serverInfo || canDebugLogs) && (
            <div className="set-row">
              <div className="set-row-main">
                <span className="set-row-lbl">{t('debugLogsSection')}</span>
                <span className="set-row-sub">{t('debugLogsDesc')}</span>
              </div>
              <div className="set-row-ctrl">
                <button type="button" className="mp" onClick={() => setDiagOpen(true)}>
                  {t('debugLogsOpenBtn')}
                </button>
                <button
                  type="button"
                  className="mp"
                  disabled={!canDebugLogs || diagUploading}
                  onClick={async () => {
                    setDiagUploading(true);
                    try {
                      const n = await diagLogger.flushNow(true);
                      onToast(t('debugLogsUploaded', { n }));
                    } finally {
                      setDiagUploading(false);
                    }
                  }}
                >
                  {t('debugLogsUploadBtn')}
                </button>
              </div>
            </div>
          )}

          <div className="set-row">
            <div className="set-row-main">
              <span className="set-row-lbl">{t('ubCardTitle')}</span>
              <span className="set-row-sub">{t('ubCardDesc')}</span>
            </div>
            <div className="set-row-ctrl">
              <button type="button" id="sReopenUnbox" className="mp" onClick={onReopenUnbox}>
                {t('ubReopenBtn')}
              </button>
            </div>
          </div>
        </section>
        {(!serverInfo || canDebugLogs) && (
          <DiagnosticsLogsModal open={diagOpen} lang={lang} canSync={canDebugLogs} onClose={() => setDiagOpen(false)} onToast={onToast} />
        )}
      </div>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('aboutSection')}</h2>
        </div>
        <section className="set-card set-card-rows">
          <div className="set-row">
            <span className="set-row-lbl">{t('appVersionLbl')}</span>
            <span className="set-row-val">{__PEBBLE_APP_VERSION__}</span>
          </div>
          <div className="set-row">
            <a
              id="sDownloadClient"
              className="set-row-link"
              href="https://github.com/jarvisluk/Pebble-Bot/releases/latest"
              target="_blank"
              rel="noopener noreferrer"
            >
              <span>{t('clientUpdateDownloadBtn')}</span>
              {externalArrow}
            </a>
          </div>
          {showDev && (
            <>
              <div className="set-row">
                <span className="set-row-lbl">{t('clientVersionLbl')}</span>
                <span className="set-row-val">v{CLIENT_PROTOCOL}</span>
              </div>
              <div className="set-row">
                <span className="set-row-lbl">{t('serverVersionLbl')}</span>
                <span className="set-row-val">
                  {serverInfo?.version
                    ? serverInfo.commit && serverInfo.commit !== 'unknown'
                      ? `${serverInfo.version} (${serverInfo.commit.slice(0, 8)})`
                      : serverInfo.version
                    : '—'}
                </span>
              </div>
            </>
          )}
          <div className="set-row">
            <a
              id="sOpenGitHub"
              className="set-row-link"
              href="https://github.com/jarvisluk/Pebble-Bot"
              target="_blank"
              rel="noopener noreferrer"
            >
              <span>{t('openSourceLinkBtn')}</span>
              {externalArrow}
            </a>
          </div>
        </section>
        <p className="set-group-ft">{t('openSourceDesc')}</p>
      </div>
      <MCPServersSection lang={lang} onToast={onToast} />
      <ConfigSnapshotsSection
        lang={lang}
        onToast={onToast}
        onConfirm={onConfirm}
        onReloadSettings={onReloadSettings}
        onReloadBots={onReloadBots}
      />
    </div>
  );
};
