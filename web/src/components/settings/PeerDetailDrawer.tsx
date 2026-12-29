import '../../styles/features/tasks.css';
import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  ConfirmOptions,
  MeshPeerView,
  NodeAuthorizedWorkspace,
  ResolvedLang,
} from '../../types';
import {
  addNodeWorkspace,
  fetchNodeWorkspaces,
  removeNodeWorkspace,
  updateNodeWorkspacePolicy,
} from '../../lib/apiMesh';
import { translate } from '../../lib/i18n';
import {
  canEditPeerWorkspaces,
  fallbackAuthorizedWorkspaces,
  isWorkspaceBoundToProjectError,
  workspaceDisplayLabel,
} from '../../lib/workspaceAuth';

interface PeerDetailDrawerProps {
  peer: MeshPeerView | null;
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
  onToast?: (msg: string) => void;
  onConfirm?: (opts: ConfirmOptions) => void;
  onWorkspacesChanged?: () => Promise<void> | void;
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

function pathBasename(rawPath: string): string {
  const clean = rawPath.replace(/[\\/]+$/, '');
  const idx = Math.max(clean.lastIndexOf('/'), clean.lastIndexOf('\\'));
  return idx >= 0 ? clean.slice(idx + 1) : clean;
}

export const PeerDetailDrawer: React.FC<PeerDetailDrawerProps> = ({
  peer,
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
  onToast,
  onConfirm,
  onWorkspacesChanged,
  isNewerVersion,
}) => {
  const peerId = peer?.id ?? '';
  const peerIsSelf = Boolean(peer?.isSelf);
  const peerOnline = Boolean(peer?.online);
  const peerScheduleMode = peer?.scheduleMode ?? '';
  const isHostDevice = Boolean(peer && peerScheduleMode !== 'client_only');
  const canEditWorkspaces = canEditPeerWorkspaces(peer);

  const [fetchedWorkspaces, setFetchedWorkspaces] = useState<NodeAuthorizedWorkspace[] | null>(null);
  const [fetchedRestrictWorkspaces, setFetchedRestrictWorkspaces] = useState<boolean | null>(null);
  const [wsLoading, setWsLoading] = useState(false);
  const [wsBusy, setWsBusy] = useState(false);
  const [policyBusy, setPolicyBusy] = useState(false);
  const [wsError, setWsError] = useState('');
  const [newPath, setNewPath] = useState('');

  useEffect(() => {
    setFetchedWorkspaces(null);
    setFetchedRestrictWorkspaces(null);
    setWsError('');
    setNewPath('');
    setWsBusy(false);
    setPolicyBusy(false);

    if (!peerId || !canEditWorkspaces) {
      setWsLoading(false);
      return;
    }

    const ac = new AbortController();
    let active = true;
    setWsLoading(true);
    const targetPeerId = peerIsSelf ? undefined : peerId;

    void fetchNodeWorkspaces(targetPeerId, { signal: ac.signal })
      .then((res) => {
        if (!active) return;
        setFetchedWorkspaces(Array.isArray(res.workspaces) ? res.workspaces : []);
        setFetchedRestrictWorkspaces(
          typeof res.restrictWorkspaces === 'boolean' ? res.restrictWorkspaces : null,
        );
        setWsError('');
      })
      .catch((err: unknown) => {
        if (!active || ac.signal.aborted) return;
        if (err instanceof Error && err.message === 'unauthorized') return;
        setWsError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (active) setWsLoading(false);
      });

    return () => {
      active = false;
      ac.abort();
    };
  }, [peerId, peerIsSelf, peerOnline, canEditWorkspaces]);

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
    peer.desktopTarget && (peer.isSelf || (peer.online && peer.compatStatus !== 'incompatible')),
  );
  const harnesses = peer.harnesses || [];
  const embeddingModels = peer.embeddingModels || [];
  const bots = peer.activeBots || [];
  const fallbackList = fallbackAuthorizedWorkspaces(peer.workspaces);
  const workspaces: NodeAuthorizedWorkspace[] =
    canEditWorkspaces && fetchedWorkspaces !== null ? fetchedWorkspaces : fallbackList;
  const restrictWorkspaces =
    canEditWorkspaces && fetchedRestrictWorkspaces !== null
      ? fetchedRestrictWorkspaces
      : Boolean(peer.restrictWorkspaces);

  const targetPeerId = peer.isSelf ? undefined : peer.id;

  const handleToggleRestrictWorkspaces = async () => {
    if (busy || wsBusy || policyBusy || !canEditWorkspaces) return;
    const next = !restrictWorkspaces;
    setPolicyBusy(true);
    setWsError('');
    try {
      const res = await updateNodeWorkspacePolicy(next, targetPeerId);
      setFetchedRestrictWorkspaces(
        typeof res.restrictWorkspaces === 'boolean' ? res.restrictWorkspaces : next,
      );
      if (Array.isArray(res.workspaces)) {
        setFetchedWorkspaces(res.workspaces);
      }
      onToast?.(t('saved'));
      await onWorkspacesChanged?.();
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        setWsError(err.message);
        onToast?.(err.message);
      }
    } finally {
      setPolicyBusy(false);
    }
  };

  const handleAddWorkspace = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = newPath.trim();
    if (!trimmed || busy || wsBusy || policyBusy || !canEditWorkspaces) return;
    setWsBusy(true);
    setWsError('');
    try {
      const res = await addNodeWorkspace(trimmed, { peerId: targetPeerId });
      if (Array.isArray(res.workspaces)) {
        setFetchedWorkspaces(res.workspaces);
      } else if (res.workspace) {
        setFetchedWorkspaces([...workspaces, res.workspace]);
      }
      if (typeof res.restrictWorkspaces === 'boolean') {
        setFetchedRestrictWorkspaces(res.restrictWorkspaces);
      }
      setNewPath('');
      onToast?.(t('saved'));
      await onWorkspacesChanged?.();
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        setWsError(err.message);
        onToast?.(err.message);
      }
    } finally {
      setWsBusy(false);
    }
  };

  const executeRemoveWorkspace = async (ws: NodeAuthorizedWorkspace) => {
    if (busy || wsBusy || policyBusy || !canEditWorkspaces) return;
    setWsBusy(true);
    setWsError('');
    try {
      const res = await removeNodeWorkspace(ws.id, targetPeerId);
      if (Array.isArray(res.workspaces)) {
        setFetchedWorkspaces(res.workspaces);
      } else {
        setFetchedWorkspaces(workspaces.filter((item) => item.id !== ws.id));
      }
      if (typeof res.restrictWorkspaces === 'boolean') {
        setFetchedRestrictWorkspaces(res.restrictWorkspaces);
      }
      onToast?.(t('saved'));
      await onWorkspacesChanged?.();
    } catch (err) {
      if (isWorkspaceBoundToProjectError(err)) {
        const msg = t('peerAuthorizedFolderBoundHint');
        setWsError(msg);
        onToast?.(msg);
      } else if (err instanceof Error && err.message !== 'unauthorized') {
        setWsError(err.message);
        onToast?.(err.message);
      }
    } finally {
      setWsBusy(false);
    }
  };

  const handleRemoveWorkspace = (ws: NodeAuthorizedWorkspace) => {
    if (ws.projectId || busy || wsBusy || policyBusy || !canEditWorkspaces) return;
    const displayPath = workspaceDisplayLabel(ws);
    if (onConfirm) {
      onConfirm({
        title: t('peerAuthorizedFoldersTitle'),
        text: t('peerAuthorizedFolderRemoveConfirm', { path: displayPath }),
        okText: t('peerAuthorizedFolderRemoveBtn'),
        okClass: 'bad',
        onOk: async () => {
          await executeRemoveWorkspace(ws);
        },
      });
      return;
    }
    void executeRemoveWorkspace(ws);
  };

  return createPortal(
    <>
      <div className="shade open" onClick={onClose} />
      <aside className="panel dev-drawer open" role="dialog" aria-modal="true" aria-label={t('meshDeviceDetailTitle')}>
        <div className="panel-hd">
          <div className="row-inline-sm">
            <h3>{peer.name}</h3>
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
                      {peer.scheduleMode === 'auto' && peer.scheduleRank > 0 ? ` · #${peer.scheduleRank}` : ''}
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
                  {t('intranetAllowPeerAccessShort')}:{' '}
                  {peer.allowPeerIntranet !== false ? t('desktopSharingAllowed') : t('desktopSharingBlocked')}
                </span>
              )}
            </div>
          </div>

          {(harnesses.length > 0 ||
            embeddingModels.length > 0 ||
            (peer.permissions && peer.permissions.length > 0) ||
            peer.onBattery ||
            (peer.rttMs ?? 0) > 0) && (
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
                    {t('meshEmbeddingLabel')}: {m} {peer.embeddingWarm ? ` · ${t('meshEmbeddingWarm')}` : ''}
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

          {isHostDevice && (
            <div className="dev-drawer-sec peer-ws-sec">
              <div className="peer-ws-policy">
                <div className="peer-ws-policy-row">
                  <div className="peer-ws-policy-main">
                    <label htmlFor={`peer-ws-restrict-${peer.id}`} className="peer-ws-policy-title">
                      {t('peerWorkspaceRestrictTitle')}
                    </label>
                    <div className={`peer-ws-policy-status${restrictWorkspaces ? ' is-on' : ''}`}>
                      {restrictWorkspaces
                        ? t('peerWorkspaceRestrictOnSummary')
                        : t('peerWorkspaceRestrictOffSummary')}
                    </div>
                  </div>
                  <button
                    type="button"
                    id={`peer-ws-restrict-${peer.id}`}
                    role="switch"
                    aria-checked={restrictWorkspaces}
                    aria-label={t('peerWorkspaceRestrictTitle')}
                    className={`sw peer-ws-policy-sw${restrictWorkspaces ? ' on' : ''}`}
                    disabled={!canEditWorkspaces || busy || wsBusy || policyBusy}
                    onClick={() => void handleToggleRestrictWorkspaces()}
                  />
                </div>
                <div className="set-card-desc">{t('peerWorkspaceRestrictHint')}</div>
              </div>

              <div className="dev-drawer-lbl">{t('peerAuthorizedFoldersTitle')}</div>
              <div className="set-card-desc">
                {canEditWorkspaces ? t('peerAuthorizedFoldersHint') : t('peerAuthorizedFolderOfflineHint')}
              </div>

              {workspaces.length === 0 ? (
                <div className="peer-ws-empty">
                  {wsLoading ? t('loading') : t('peerAuthorizedFoldersEmpty')}
                </div>
              ) : (
                <div className="peer-ws-list" role="list">
                  {workspaces.map((ws) => {
                    const displayPath = workspaceDisplayLabel(ws);
                    const base = pathBasename(ws.path);
                    const showName = Boolean(ws.name && ws.name !== base && ws.name !== displayPath);
                    const isSyncedProject = Boolean(ws.projectId);
                    const isMissing = ws.exists === false;
                    return (
                      <div key={ws.id || ws.path} role="listitem" className="peer-ws-row">
                        <div className="peer-ws-main">
                          <div className="peer-ws-head">
                            <span className="peer-ws-path mono" title={ws.path}>
                              {displayPath}
                            </span>
                            {isSyncedProject && (
                              <span className="mp ok">{t('peerAuthorizedFolderSyncedBadge')}</span>
                            )}
                            {isMissing && (
                              <span className="peer-ws-missing">{t('peerAuthorizedFolderMissingBadge')}</span>
                            )}
                          </div>
                          {showName && <div className="peer-ws-name">{ws.name}</div>}
                          {isSyncedProject && (
                            <div className="peer-ws-note">{t('peerAuthorizedFolderBoundHint')}</div>
                          )}
                        </div>
                        {canEditWorkspaces && (
                          <button
                            type="button"
                            className={`mp${isSyncedProject ? '' : ' bad'} peer-ws-rm`}
                            disabled={busy || wsBusy || policyBusy || isSyncedProject}
                            title={isSyncedProject ? t('peerAuthorizedFolderBoundHint') : t('peerAuthorizedFolderRemoveBtn')}
                            onClick={() => handleRemoveWorkspace(ws)}
                          >
                            {t('peerAuthorizedFolderRemoveBtn')}
                          </button>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              {wsError && <div className="msg-err">{wsError}</div>}

              {canEditWorkspaces && (
                <form className="peer-ws-form" onSubmit={(e) => void handleAddWorkspace(e)}>
                  <input
                    type="text"
                    className="note-in peer-ws-input mono"
                    aria-label={t('peerAuthorizedFolderPathPlaceholder')}
                    placeholder={t('peerAuthorizedFolderPathPlaceholder')}
                    value={newPath}
                    disabled={busy || wsBusy || policyBusy}
                    onChange={(e) => {
                      setNewPath(e.target.value);
                      if (wsError) setWsError('');
                    }}
                  />
                  <button
                    type="submit"
                    className="btn go peer-ws-add-btn"
                    disabled={busy || wsBusy || policyBusy || !newPath.trim()}
                  >
                    {t('peerAuthorizedFolderAddBtn')}
                  </button>
                </form>
              )}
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
            {!peer.isSelf && peer.online && selfCanUpdate && peer.version && isNewerVersion(peer.version, selfVersion) && (
              <button type="button" className="btn" disabled={busy} onClick={() => onPullUpdate(peer)}>
                {t('devicesPullUpdateFromPeer', { version: peer.version })}
              </button>
            )}
            {peer.canRemove && (
              <button type="button" className="btn bad" disabled={busy} onClick={() => onRemovePeer(peer)}>
                {t('devicesRemoveHost')}
              </button>
            )}
          </div>
        </div>
      </aside>
    </>,
    document.body,
  );
};
