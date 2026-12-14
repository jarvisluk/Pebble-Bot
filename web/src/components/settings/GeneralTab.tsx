import React, { useEffect, useState } from 'react';
import type { BotStatus, ConfirmOptions, LangPref, ResolvedLang, RunningSendMode, ServerInfo, ThemePref, UpdateStatus } from '../../types';
import { CLIENT_PROTOCOL, safeHttpsUrl } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { diagLogger } from '../../lib/diagnosticsLogger';
import { BotTrashSection } from './BotTrashSection';
import { DiagnosticsLogsModal } from './DiagnosticsLogsModal';

interface GeneralTabProps {
  lang: ResolvedLang;
  langPref: LangPref;
  themePref: ThemePref;
  bots: BotStatus[];
  primaryBotId: string;
  defaultRunningSendMode: RunningSendMode;
  serverInfo: ServerInfo | null;
  updateStatus: UpdateStatus | null;
  updateChecking: boolean;
  canCheckUpdate: boolean;
  canApplyUpdate: boolean;
  onThemeChange: (pref: ThemePref) => void;
  onLangChange: (pref: LangPref) => void;
  onPrimaryBotChange: (botId: string) => Promise<void>;
  onRunningSendModeChange: (mode: RunningSendMode) => Promise<void>;
  onCheckUpdates: () => Promise<void>;
  onApplyUpdate: () => Promise<void>;
  onCancelUpdate: () => Promise<void>;
  onSaveUpdateConfig: (patch: { autoCheck?: boolean; autoFollowPeers?: boolean; interval?: string; channel?: string }) => Promise<void>;
  onReopenUnbox: () => void;
  onConfirm: (dlg: ConfirmOptions) => void;
  onToast: (msg: string) => void;
  onReloadBots: () => Promise<void>;
}

function formatCheckedAt(iso: string | undefined, lang: ResolvedLang): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  try {
    return d.toLocaleString(lang === 'zh-CN' ? 'zh-CN' : 'en-US', {
      month: 'numeric',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    });
  } catch {
    return iso;
  }
}

export const GeneralTab: React.FC<GeneralTabProps> = ({
  lang,
  langPref,
  themePref,
  bots,
  primaryBotId,
  defaultRunningSendMode,
  serverInfo,
  updateStatus,
  updateChecking,
  canCheckUpdate,
  canApplyUpdate,
  onThemeChange,
  onLangChange,
  onPrimaryBotChange,
  onRunningSendModeChange,
  onCheckUpdates,
  onApplyUpdate,
  onCancelUpdate,
  onSaveUpdateConfig,
  onReopenUnbox,
  onConfirm,
  onToast,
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
  const checkedText = updateStatus?.checkedAt ? formatCheckedAt(updateStatus.checkedAt, lang) : '';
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
  const autoFollowPeers = updateStatus?.config?.autoFollowPeers ?? true;
  const interval = updateStatus?.config?.interval || '6h';
  const channel = updateStatus?.config?.channel || 'stable';

  const externalArrow = (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M7 17L17 7M9 7h8v8" />
    </svg>
  );

  return (
    <div id="sTabGeneral" className="tab-pane tab-anim">
      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('appearance')}</h2>
        </div>
        <section className="set-card set-card-rows">
          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sTheme" className="set-row-lbl">{t('appearance')}</label>
            </div>
            <div className="set-row-ctrl">
              <select
                id="sTheme"
                value={themePref}
                onChange={(e) => onThemeChange(e.target.value as ThemePref)}
              >
                <option value="system">{t('followSystem')}</option>
                <option value="light">{t('themeLight')}</option>
                <option value="dark">{t('themeDark')}</option>
              </select>
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLang" className="set-row-lbl">{t('language')}</label>
            </div>
            <div className="set-row-ctrl">
              <select
                id="sLang"
                value={langPref}
                onChange={(e) => onLangChange(e.target.value as LangPref)}
              >
                <option value="system">{t('followSystem')}</option>
                <option value="zh-CN">简体中文</option>{/* i18n:allow-cjk */}
                <option value="en">English</option>
              </select>
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sRunningSendMode" className="set-row-lbl">{t('runningSendModeLabel')}</label>
              <span className="set-row-sub">
                {defaultRunningSendMode === 'queue'
                  ? t('runningSendModeQueueDesc')
                  : t('runningSendModeSteerDesc')}
              </span>
            </div>
            <div className="set-row-ctrl">
              <select
                id="sRunningSendMode"
                value={defaultRunningSendMode}
                onChange={(e) => void onRunningSendModeChange(e.target.value as RunningSendMode)}
              >
                <option value="steer">{t('runningSendModeSteer')}</option>
                <option value="queue">{t('runningSendModeQueue')}</option>
              </select>
            </div>
          </div>

          {bots.length > 0 && (
            <div className="set-row">
              <div className="set-row-main">
                <label htmlFor="sPrimaryBot" className="set-row-lbl">{t('primaryBotLabel')}</label>
                <span className="set-row-sub">{t('primaryBotDesc')}</span>
              </div>
              <div className="set-row-ctrl">
                <select
                  id="sPrimaryBot"
                  value={primaryBotId || bots.find((b) => b.isPrimary)?.id || bots[0]?.id || ''}
                  onChange={(e) => void onPrimaryBotChange(e.target.value)}
                >
                  {bots.map((b) => (
                    <option key={b.id} value={b.id}>
                      {b.name}
                    </option>
                  ))}
                </select>
              </div>
            </div>
          )}
        </section>
      </div>

      <BotTrashSection
        lang={lang}
        bots={bots}
        onConfirm={onConfirm}
        onToast={onToast}
        onReloadBots={onReloadBots}
      />

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('ubCardTitle')}</h2>
        </div>
        <section className="set-card set-card-rows">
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
      </div>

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
                    <span className="update-meta">
                      {checkedText ? t('updateUpToDate') : t('updateNeverChecked')}
                    </span>
                  )}
                </div>
                <div className="set-row-ctrl">
                  {isApplying ? (
                    state !== 'restarting' && (
                      <button
                        type="button"
                        id="sCancelUpdate"
                        className="mp"
                        onClick={() => void onCancelUpdate()}
                      >
                        {t('updateCancelBtn')}
                      </button>
                    )
                  ) : (
                    <>
                      {hasUpdate && canSelfUpdate && (
                        <button
                          type="button"
                          id="sApplyUpdate"
                          className="mp go"
                          onClick={() => void onApplyUpdate()}
                        >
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

              {hasUpdate && latest && safeReleaseUrl && (
                <div className="set-row">
                  <a
                    id="sViewRelease"
                    className="set-row-link"
                    href={safeReleaseUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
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
            {checkedText && (
              <p className="set-group-ft">{t('updateLastChecked', { time: checkedText })}</p>
            )}
          </div>

          {updateStatus && (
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

              {autoCheck && (
                <div className="set-row">
                  <label htmlFor="sUpdateInterval" className="set-row-lbl">{t('updateInterval')}</label>
                  <div className="set-row-ctrl">
                    <select
                      id="sUpdateInterval"
                      value={interval}
                      onChange={(e) => void onSaveUpdateConfig({ interval: e.target.value })}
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
                    value={channel}
                    onChange={(e) => void onSaveUpdateConfig({ channel: e.target.value })}
                  >
                    <option value="stable">{t('updateChannel_stable')}</option>
                    <option value="prerelease">{t('updateChannel_prerelease')}</option>
                  </select>
                </div>
              </div>
            </section>
          )}
        </>
      )}

      {canDebugLogs && (
        <div className="set-group">
          <div className="set-group-hd">
            <h2>{t('debugLogsSection')}</h2>
          </div>
          <section className="set-card set-card-rows">
            <div className="set-row">
              <div className="diag-actions">
                <button type="button" className="btn pri" onClick={() => setDiagOpen(true)}>
                  {t('debugLogsOpenBtn')}
                </button>
                <button
                  type="button"
                  className="btn"
                  disabled={diagUploading}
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
          </section>
          <p className="set-group-ft">{t('debugLogsDesc')}</p>
          <DiagnosticsLogsModal
            open={diagOpen}
            lang={lang}
            onClose={() => setDiagOpen(false)}
            onToast={onToast}
          />
        </div>
      )}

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
            <span className="set-row-lbl">{t('clientVersionLbl')}</span>
            <span className="set-row-val">v{CLIENT_PROTOCOL}</span>
          </div>
          <div className="set-row">
            <span className="set-row-lbl">{t('serverVersionLbl')}</span>
            <span className="set-row-val">
              {serverInfo?.version
                ? (serverInfo.commit && serverInfo.commit !== 'unknown'
                  ? `${serverInfo.version} (${serverInfo.commit.slice(0, 8)})`
                  : serverInfo.version)
                : '—'}
            </span>
          </div>
          <div className="set-row">
            <a
              id="sOpenGitHub"
              className="set-row-link"
              href="https://github.com/jarvisluk/pebble"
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
    </div>
  );
};
