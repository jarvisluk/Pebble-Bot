import React from 'react';
import { createPortal } from 'react-dom';
import type { MeshPeerView, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';

interface PeerDetailDrawerProps {
  peer: MeshPeerView | null;
  isThisDevice?: boolean;
  autoIndex: number;
  autoTotal: number;
  selfVersion: string;
  selfCanUpdate: boolean;
  minPeerVersion?: string;
  minNodeVersion?: string;
  busy: boolean;
  lang: ResolvedLang;
  onClose: () => void;
  onMoveAutoPeer: (peerId: string, dir: -1 | 1) => void;
  onChangeScheduleMode: (peerId: string, mode: 'auto' | 'on_demand') => void;
  onOpenDesktopTarget: (target: string) => void;
  onManageHarnesses?: (peerId: string) => void;
  onPullUpdate: (peer: MeshPeerView) => void;
  onRemovePeer: (peer: MeshPeerView) => void;
  isNewerVersion: (candidate?: string, current?: string) => boolean;
}

function isActiveUpdateState(state?: string): boolean {
  return (
    state === 'downloading' ||
    state === 'verifying' ||
    state === 'waiting_idle' ||
    state === 'draining' ||
    state === 'restarting'
  );
}

export const PeerDetailDrawer: React.FC<PeerDetailDrawerProps> = ({
  peer,
  isThisDevice = false,
  autoIndex,
  autoTotal,
  selfVersion,
  selfCanUpdate,
  minPeerVersion = '',
  minNodeVersion = '',
  busy,
  lang,
  onClose,
  onMoveAutoPeer,
  onChangeScheduleMode,
  onOpenDesktopTarget,
  onManageHarnesses,
  onPullUpdate,
  onRemovePeer,
  isNewerVersion,
}) => {
  if (!peer) return null;
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const compatText = (() => {
    if (peer.compatStatus === 'incompatible') {
      const min = peer.requiredVersion || (peer.sourceKind === 'node' ? minNodeVersion : minPeerVersion);
      return peer.compatReason === 'local_version_too_old'
        ? t('devicesCompatIncompatibleLocal', { min })
        : t('devicesCompatIncompatiblePeer', { min });
    }
    if (peer.compatStatus === 'outdated') {
      return t('devicesCompatOutdated');
    }
    return '';
  })();

  const versionSummary = [
    peer.os && peer.arch ? `${peer.os}/${peer.arch}` : peer.os || '',
    peer.version ? `v${peer.version}` : '',
    isActiveUpdateState(peer.updateState) ? t('devicesUpdatingState') : compatText,
  ]
    .filter(Boolean)
    .join(' · ');

  const canOpenDesktop = Boolean(
    peer.desktopTarget &&
      (peer.isSelf || (peer.online && peer.compatStatus !== 'incompatible'))
  );

  const harnesses = peer.harnesses || [];
  const embeddingModels = peer.embeddingModels || [];
  const workspaces = peer.workspaces || [];
  const bots = peer.activeBots || [];

  return createPortal(
    <>
      <div className="shade open" onClick={onClose} />
      <aside className="panel dev-drawer open" role="dialog" aria-modal="true" aria-label={t('meshDeviceDetailTitle')}>
        <div className="panel-hd">
          <div className="row-inline-sm">
            <h3>{peer.name}</h3>
            {isThisDevice && <span className="mp pin-pill">{t('meshThisDeviceBadge')}</span>}
            <span className={`mp${peer.online ? ' ok' : ''}`}>{peer.online ? t('online') : t('offline')}</span>
          </div>
          <button type="button" className="ghost" aria-label={t('close')} onClick={onClose}>
            ×
          </button>
        </div>

        <div className="panel-b dev-drawer-body">
          {versionSummary && (
            <div className="dev-drawer-sec">
              <div className="dev-drawer-lbl">{t('devicesVersion')}</div>
              <div className="dev-drawer-val">{versionSummary}</div>
            </div>
          )}

          <div className="dev-drawer-sec">
            <div className="dev-drawer-lbl">{t('meshScheduleSection')}</div>
            {peer.scheduleMode === 'client_only' ? (
              <div className="dev-drawer-val">
                <span className="mp">{t('meshScheduleClientOnly')}</span>{' '}
                <span className="set-card-desc">{t('nodePriorityClientOnlyDesc')}</span>
              </div>
            ) : (
              <div className="stack6">
                <div className="row-inline-sm row-wrap">
                  <div className="mem-scope-seg" role="group" aria-label={t('meshScheduleSection')}>
                    <button
                      type="button"
                      className={`mp${peer.scheduleMode === 'auto' ? ' on' : ''}`}
                      disabled={busy || peer.scheduleMode === 'auto'}
                      onClick={() => onChangeScheduleMode(peer.id, 'auto')}
                    >
                      {t('meshScheduleAuto')}
                      {peer.scheduleMode === 'auto' && peer.scheduleRank > 0
                        ? ` · #${peer.scheduleRank}`
                        : ''}
                    </button>
                    <button
                      type="button"
                      className={`mp${peer.scheduleMode === 'on_demand' ? ' on' : ''}`}
                      disabled={busy || peer.scheduleMode === 'on_demand'}
                      onClick={() => onChangeScheduleMode(peer.id, 'on_demand')}
                    >
                      {t('meshScheduleOnDemand')}
                    </button>
                  </div>
                  {peer.scheduleMode === 'auto' && autoTotal > 1 && (
                    <div className="row-inline-sm">
                      <button
                        type="button"
                        className="mp"
                        disabled={busy || autoIndex <= 0}
                        onClick={() => onMoveAutoPeer(peer.id, -1)}
                      >
                        ↑ {t('meshMoveUp')}
                      </button>
                      <button
                        type="button"
                        className="mp"
                        disabled={busy || autoIndex < 0 || autoIndex >= autoTotal - 1}
                        onClick={() => onMoveAutoPeer(peer.id, 1)}
                      >
                        ↓ {t('meshMoveDown')}
                      </button>
                    </div>
                  )}
                </div>
                {peer.scheduleMode === 'on_demand' && (
                  <div className="set-card-desc">{t('meshOnDemandHint')}</div>
                )}
              </div>
            )}
          </div>

          <div className="dev-drawer-sec">
            <div className="dev-drawer-lbl">{t('desktopSharingTitle')}</div>
            <div className="dev-drawer-pills">
              <span className={`mp${peer.allowPeerView ? ' ok' : ''}`}>
                {t('desktopAllowPeerView')}: {peer.allowPeerView ? t('desktopSharingAllowed') : t('desktopSharingBlocked')}
              </span>
              <span className={`mp${peer.allowPeerControl ? ' ok' : ''}`}>
                {t('desktopAllowPeerControl')}: {peer.allowPeerControl ? t('desktopSharingAllowed') : t('desktopSharingBlocked')}
              </span>
              {peer.scheduleMode !== 'client_only' && (
                <span className={`mp${peer.allowPeerIntranet !== false ? ' ok' : ''}`}>
                  {t('intranetAllowPeerAccessShort')}: {peer.allowPeerIntranet !== false ? t('desktopSharingAllowed') : t('desktopSharingBlocked')}
                </span>
              )}
            </div>
          </div>

          {(harnesses.length > 0 || embeddingModels.length > 0 || (peer.permissions && peer.permissions.length > 0) || peer.onBattery || (peer.rttMs ?? 0) > 0) && (
            <div className="dev-drawer-sec">
              <div className="dev-drawer-lbl">{t('meshCapabilitiesSection')}</div>
              <div className="dev-drawer-pills">
                {harnesses.map((h) => (
                  <span key={h} className="node-tag-mono">
                    {h}
                  </span>
                ))}
                {embeddingModels.map((m) => (
                  <span key={`emb:${m}`} className={`mp${peer.embeddingWarm ? ' ok' : ''}`}>
                    {t('meshEmbeddingLabel')}: {m}
                    {peer.embeddingWarm ? ` · ${t('meshEmbeddingWarm')}` : ''}
                  </span>
                ))}
                {(peer.permissions || []).map((perm) => (
                  <span key={perm} className="mp">
                    {perm}
                  </span>
                ))}
                {peer.onBattery && <span className="node-tag-mono">{t('meshBatteryBadge')}</span>}
                {(peer.rttMs ?? 0) > 0 && <span className="node-tag-mono">{peer.rttMs} ms</span>}
                {(peer.activeTaskCount ?? 0) > 0 && (
                  <span className="mp ok">{t('nodeActiveTasks', { n: peer.activeTaskCount ?? 0 })}</span>
                )}
              </div>
            </div>
          )}

          {bots.length > 0 && (
            <div className="dev-drawer-sec">
              <div className="dev-drawer-lbl">{t('meshActiveBots')}</div>
              <div className="dev-drawer-pills">
                {bots.map((b) => (
                  <span key={b.id} className="mp">
                    {b.name}
                  </span>
                ))}
              </div>
            </div>
          )}

          {workspaces.length > 0 && (
            <div className="dev-drawer-sec">
              <div className="dev-drawer-lbl">{t('devicesWorkspaces')}</div>
              {workspaces.map((ws) => (
                <div key={ws.id || ws.path} className="dev-drawer-val">
                  {ws.name} ({ws.path})
                </div>
              ))}
            </div>
          )}

          <div className="dev-drawer-acts">
            {peer.scheduleMode !== 'client_only' && onManageHarnesses && (
              <button
                type="button"
                className="btn"
                onClick={() => {
                  const pid = peer.id;
                  onClose();
                  onManageHarnesses(pid);
                }}
              >
                {t('engineManageThisDevice')}
              </button>
            )}
            {canOpenDesktop && peer.desktopTarget && (
              <button
                type="button"
                className="btn go"
                onClick={() => {
                  const target = peer.desktopTarget!;
                  onClose();
                  onOpenDesktopTarget(target);
                }}
              >
                {t('meshOpenDesktopControl')}
              </button>
            )}
            {!peer.isSelf &&
              peer.online &&
              selfCanUpdate &&
              peer.version &&
              isNewerVersion(peer.version, selfVersion) && (
                <button
                  type="button"
                  className="btn"
                  disabled={busy}
                  onClick={() => onPullUpdate(peer)}
                >
                  {t('devicesPullUpdateFromPeer', { version: peer.version })}
                </button>
              )}
            {peer.canRemove && (
              <button
                type="button"
                className="btn bad"
                disabled={busy}
                onClick={() => onRemovePeer(peer)}
              >
                {t('devicesRemoveHost')}
              </button>
            )}
          </div>
        </div>
      </aside>
    </>,
    document.body
  );
};
