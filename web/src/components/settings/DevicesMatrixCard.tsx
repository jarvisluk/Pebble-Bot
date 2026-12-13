import React, { useCallback, useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  ClusterStatus,
  ConfirmOptions,
  MeshPeerView,
  MeshStatus,
  ResolvedLang,
  SyncConflictDetail,
} from '../../types';
import {
  api,
  applyUpdate,
  reorderMeshDevices,
  setPeerScheduleMode,
} from '../../lib/api';
import { translate } from '../../lib/i18n';
import { ClusterJoinModal } from './ClusterJoinModal';
import { PeerDetailDrawer } from './PeerDetailDrawer';

function isSemVerNewer(candidate?: string, current?: string): boolean {
  const parse = (raw?: string): [number, number, number, string[]] | null => {
    let s = (raw || '').trim();
    if (s.startsWith('v') || s.startsWith('V')) s = s.slice(1);
    if (!s) return null;
    const plus = s.indexOf('+');
    if (plus >= 0) s = s.slice(0, plus);
    let core = s;
    let pre: string[] = [];
    const dash = s.indexOf('-');
    if (dash >= 0) {
      core = s.slice(0, dash);
      const p = s.slice(dash + 1);
      if (!p) return null;
      pre = p.split('.');
      if (pre.some((part) => !part)) return null;
    }
    const nums = core.split('.');
    if (nums.length !== 3) return null;
    const maj = Number(nums[0]);
    const min = Number(nums[1]);
    const pat = Number(nums[2]);
    if (!Number.isInteger(maj) || !Number.isInteger(min) || !Number.isInteger(pat) || maj < 0 || min < 0 || pat < 0) {
      return null;
    }
    return [maj, min, pat, pre];
  };
  const a = parse(candidate);
  const b = parse(current);
  if (!a || !b) return false;
  if (a[0] !== b[0]) return a[0] > b[0];
  if (a[1] !== b[1]) return a[1] > b[1];
  if (a[2] !== b[2]) return a[2] > b[2];
  if (a[3].length === 0 && b[3].length === 0) return false;
  if ((a[3].length === 0) !== (b[3].length === 0)) return a[3].length === 0;
  const limit = Math.min(a[3].length, b[3].length);
  for (let i = 0; i < limit; i++) {
    const ai = a[3][i];
    const bi = b[3][i];
    if (ai === bi) continue;
    const an = /^\d+$/.test(ai) ? Number(ai) : null;
    const bn = /^\d+$/.test(bi) ? Number(bi) : null;
    if (an !== null && bn !== null) return an > bn;
    if (an !== null && bn === null) return false;
    if (an === null && bn !== null) return true;
    return ai > bi;
  }
  return a[3].length > b[3].length;
}

function deriveFallbackPeers(status: ClusterStatus): MeshPeerView[] {
  const out: MeshPeerView[] = [];
  const seen = new Set<string>();
  let rank = 1;
  for (const h of status.hosts) {
    seen.add(h.hostId.toLowerCase());
    const tier = (h.priorityTier || '').toLowerCase();
    const mode = tier === 'on_demand' ? 'on_demand' : tier === 'client_only' ? 'client_only' : 'auto';
    out.push({
      id: h.hostId,
      name: h.name || h.hostId,
      isSelf: h.isSelf,
      online: h.online,
      os: h.os,
      arch: h.arch,
      version: h.version,
      commit: h.commit,
      installKind: h.installKind,
      minPeerVersion: h.minPeerVersion,
      updateState: h.updateState,
      selfBundleSupported: h.selfBundleSupported,
      compatStatus: h.compatStatus,
      compatReason: h.compatReason,
      requiredVersion: h.requiredVersion,
      scheduleMode: mode,
      scheduleRank: mode === 'auto' ? rank++ : 0,
      priorityTier: h.priorityTier,
      priorityWeight: h.priorityWeight,
      allowPeerView: h.allowPeerView,
      allowPeerControl: h.allowPeerControl,
      desktopTarget: h.isSelf ? 'local' : `host:${h.hostId}`,
      sourceKind: 'host',
      canRemove: !h.isSelf,
      activeBots: h.activeBots,
      lastSyncAt: h.lastSyncAt,
    });
  }
  for (const n of status.nodes) {
    if (seen.has(n.id.toLowerCase())) continue;
    seen.add(n.id.toLowerCase());
    const tier = (n.priorityTier || '').toLowerCase();
    const mode = tier === 'on_demand' ? 'on_demand' : tier === 'client_only' ? 'client_only' : 'auto';
    const hasDesk = (n.permissions || []).includes('desktop');
    out.push({
      id: n.id,
      name: n.name || n.id,
      isSelf: false,
      online: Boolean(n.online),
      os: n.os,
      arch: n.arch,
      version: n.version,
      installKind: n.installKind,
      updateState: n.updateState,
      compatStatus: n.compatStatus,
      compatReason: n.compatReason,
      requiredVersion: n.requiredVersion,
      scheduleMode: mode,
      scheduleRank: mode === 'auto' ? rank++ : 0,
      priorityTier: n.priorityTier,
      priorityWeight: n.priorityWeight,
      onBattery: n.onBattery,
      activeTaskCount: n.activeTaskCount,
      rttMs: n.rttMs,
      allowPeerView: hasDesk,
      allowPeerControl: hasDesk,
      desktopTarget: n.id,
      sourceKind: 'node',
      canRemove: false,
      workspaces: n.workspaces,
      permissions: n.permissions,
      maxPermissionMode: n.maxPermissionMode,
      activeBots: n.activeBots,
    });
  }
  return out;
}

interface DevicesMatrixCardProps {
  active: boolean;
  mesh?: MeshStatus | null;
  clientSameHost?: boolean;
  refreshSeq?: number;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onOpenDesktopTarget: (target: string) => void;
  onClusterJoined?: () => Promise<void> | void;
  onScheduleChanged?: () => void;
}

export const DevicesMatrixCard: React.FC<DevicesMatrixCardProps> = ({
  active,
  mesh,
  clientSameHost,
  refreshSeq = 0,
  lang,
  onToast,
  onConfirm,
  onOpenDesktopTarget,
  onClusterJoined,
  onScheduleChanged,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const [status, setStatus] = useState<ClusterStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [conflicts, setConflicts] = useState<SyncConflictDetail[]>([]);
  const [selectedPeerId, setSelectedPeerId] = useState<string | null>(null);
  const [conflictOpen, setConflictOpen] = useState(false);
  const [joinOpen, setJoinOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [dragPeerId, setDragPeerId] = useState<string | null>(null);
  const [dragOverPeerId, setDragOverPeerId] = useState<string | null>(null);

  const refresh = useCallback(async () => {
    try {
      const [cl, cf] = await Promise.all([
        api<ClusterStatus>('/api/cluster/status'),
        api<{ items?: SyncConflictDetail[] }>('/api/sync/conflicts?diff=1').catch(() => ({ items: [] })),
      ]);
      setStatus(cl);
      setConflicts(cf.items || cl.conflicts || []);
    } catch {
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!active) return;
    if (!document.hidden) void refresh();
    const timer = window.setInterval(() => {
      if (!document.hidden) void refresh();
    }, 10000);
    const onVisibility = () => {
      if (!document.hidden) void refresh();
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [active, refresh]);

  useEffect(() => {
    if (!active || refreshSeq <= 0 || document.hidden) return;
    void refresh();
  }, [active, refreshSeq, refresh]);

  const resolvedPeers: MeshPeerView[] = status ? (status.peers && status.peers.length > 0 ? status.peers : deriveFallbackPeers(status)) : [];
  const autoPeers = resolvedPeers.filter((p) => p.scheduleMode === 'auto');
  const onDemandPeers = resolvedPeers.filter((p) => p.scheduleMode === 'on_demand');
  const clientOnlyPeers = resolvedPeers.filter((p) => p.scheduleMode === 'client_only');
  const selectedPeer = selectedPeerId ? resolvedPeers.find((p) => p.id === selectedPeerId) ?? null : null;

  useEffect(() => {
    if (selectedPeerId && status && !selectedPeer) {
      setSelectedPeerId(null);
    }
  }, [selectedPeerId, status, selectedPeer]);

  useEffect(() => {
    if (conflictOpen && conflicts.every((c) => c.status === 'resolved')) {
      setConflictOpen(false);
    }
  }, [conflictOpen, conflicts]);

  useEffect(() => {
    if (!selectedPeer && !conflictOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (document.querySelector('.dlg-wrap.open')) return;
        e.stopPropagation();
        setSelectedPeerId(null);
        setConflictOpen(false);
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [selectedPeer, conflictOpen]);

  const applyAutoOrder = async (nextAutoIds: string[]) => {
    if (!status || busy) return;
    const prevStatus = status;
    const onDemandIds = onDemandPeers.map((p) => p.id);
    const peerById = new Map(resolvedPeers.map((p) => [p.id, p]));
    const nextAutoPeers = nextAutoIds
      .map((id, i) => {
        const cur = peerById.get(id);
        return cur ? { ...cur, scheduleMode: 'auto', scheduleRank: i + 1 } : null;
      })
      .filter((p): p is MeshPeerView => p !== null);

    setStatus({
      ...status,
      deviceOrder: nextAutoIds,
      onDemandDevices: onDemandIds,
      peers: [...nextAutoPeers, ...onDemandPeers, ...clientOnlyPeers],
    });
    setBusy(true);
    try {
      await reorderMeshDevices(nextAutoIds, onDemandIds);
      await refresh();
      onScheduleChanged?.();
      onToast(t('meshOrderSaved'));
    } catch (err) {
      setStatus(prevStatus);
      if (err instanceof Error && err.message !== 'unauthorized') {
        onToast(err.message);
      }
    } finally {
      setBusy(false);
    }
  };

  const moveAutoPeer = (peerId: string, dir: -1 | 1) => {
    const ids = autoPeers.map((p) => p.id);
    const idx = ids.indexOf(peerId);
    const nextIdx = idx + dir;
    if (idx < 0 || nextIdx < 0 || nextIdx >= ids.length) return;
    [ids[idx], ids[nextIdx]] = [ids[nextIdx], ids[idx]];
    void applyAutoOrder(ids);
  };

  const handleDropOnPeer = (targetPeerId: string) => {
    const fromId = dragPeerId;
    setDragPeerId(null);
    setDragOverPeerId(null);
    if (!fromId || fromId === targetPeerId) return;
    const ids = autoPeers.map((p) => p.id);
    const fromIdx = ids.indexOf(fromId);
    const toIdx = ids.indexOf(targetPeerId);
    if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) return;
    const [moved] = ids.splice(fromIdx, 1);
    ids.splice(toIdx, 0, moved);
    void applyAutoOrder(ids);
  };

  const changeScheduleMode = async (peerId: string, mode: 'auto' | 'on_demand') => {
    if (busy) return;
    setBusy(true);
    try {
      await setPeerScheduleMode(peerId, mode);
      await refresh();
      onScheduleChanged?.();
      onToast(t('saved'));
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        onToast(err.message);
      }
    } finally {
      setBusy(false);
    }
  };

  const removePeer = (peer: MeshPeerView) => {
    onConfirm({
      title: t('devicesRemoveHostConfirmTitle', { name: peer.name }),
      text: t('devicesRemoveHostConfirmDesc'),
      okText: t('devicesRemoveHost'),
      okClass: 'bad',
      onOk: async () => {
        setBusy(true);
        try {
          await api('/api/cluster/hosts/remove', {
            method: 'POST',
            body: { hostId: peer.id, confirmLocalAuth: true },
          });
          setSelectedPeerId(null);
          await refresh();
          onScheduleChanged?.();
          onToast(t('devicesRemoved'));
        } catch (err) {
          if (err instanceof Error && err.message !== 'unauthorized') {
            onToast(err.message);
          }
        } finally {
          setBusy(false);
        }
      },
    });
  };

  const resolveConflict = async (
    conflictId: string,
    action: 'keep_local' | 'keep_conflict' | 'keep_both'
  ) => {
    setBusy(true);
    try {
      await api(`/api/sync/conflicts/${encodeURIComponent(conflictId)}/resolve`, {
        method: 'POST',
        body: { action },
      });
      await refresh();
      onToast(t('devicesConflictResolved'));
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        onToast(err.message);
      }
    } finally {
      setBusy(false);
    }
  };

  const syncNow = async () => {
    setBusy(true);
    try {
      await api('/api/sync/now', { method: 'POST' });
      await refresh();
      onToast(t('devicesSyncDone'));
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        onToast(err.message);
      }
    } finally {
      setBusy(false);
    }
  };

  const pullUpdateFromPeer = async (peer: MeshPeerView) => {
    setBusy(true);
    try {
      await applyUpdate({ fromPeer: peer.id });
      onToast(
        t('devicesPullUpdateStarted', {
          version: peer.version || '',
          host: peer.name || peer.id,
        })
      );
      await refresh();
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        onToast(err.message);
      }
    } finally {
      setBusy(false);
    }
  };

  if (!status) {
    if (!loading) return null;
    return (
      <div className="card loading" aria-busy="true">
        <div className="card-h">
          <div className="card-t">{t('meshDevicesTitle')}</div>
        </div>
      </div>
    );
  }

  const meshInfo = status.mesh || mesh;
  const selfPeer = resolvedPeers.find((p) => p.isSelf);
  const isThisDevicePeer = (peer: MeshPeerView): boolean =>
    typeof peer.isClientDevice === 'boolean'
      ? peer.isClientDevice
      : Boolean(peer.isSelf && clientSameHost === true);
  const selfVersion = status.version || selfPeer?.version || '';
  const selfCanUpdate = Boolean(selfPeer?.selfBundleSupported);
  const onlineCount = resolvedPeers.filter((p) => p.online).length;
  const unresolvedCount = conflicts.filter((c) => c.status !== 'resolved').length;
  const incompatibleCount = resolvedPeers.filter((p) => p.compatStatus === 'incompatible').length;
  const showStateBanner = Boolean(status.offline || unresolvedCount > 0 || incompatibleCount > 0);
  const activeHostObj = status.hosts.find((h) => h.hostId === status.activeHostId) || status.hosts[0];

  const compatSummaryText = (peer: MeshPeerView): string => {
    if (peer.compatStatus === 'incompatible') {
      const min =
        peer.requiredVersion ||
        (peer.sourceKind === 'node' ? status.minNodeVersion : status.minPeerVersion) ||
        '';
      return peer.compatReason === 'local_version_too_old'
        ? t('devicesCompatIncompatibleLocal', { min })
        : t('devicesCompatIncompatiblePeer', { min });
    }
    if (peer.compatStatus === 'outdated') {
      return t('devicesCompatOutdated');
    }
    return '';
  };

  const peerSubtitle = (peer: MeshPeerView): string => {
    const compat = compatSummaryText(peer);
    if (compat) return compat;
    const osArch = peer.os && peer.arch ? `${peer.os}/${peer.arch}` : peer.os || '';
    const ver = peer.version ? `v${peer.version}` : '';
    const harnesses = (peer.harnesses || []).slice(0, 3).join(', ');
    const embed = (peer.embeddingModels || []).length > 0 ? t('meshEmbeddingLabel') : '';
    const rtt = (peer.rttMs ?? 0) > 0 ? `${peer.rttMs} ms` : '';
    const batt = peer.onBattery ? t('meshBatteryBadge') : '';
    return [osArch, ver, harnesses, embed, batt, rtt].filter(Boolean).join(' · ') || (peer.online ? t('online') : t('offline'));
  };

  const summaryStatus = meshInfo?.enabled
    ? t('meshEncryptedLabel')
    : status.offline
      ? t('devicesRunningOffline')
      : t('online');

  return (
    <>
      <section className="set-card dev-matrix-card" id="devicesMatrixCard">
        <div className="set-card-hd">
          <div>
            <h2>{t('meshDevicesTitle')}</h2>
          </div>
          <div className="row-inline-sm row-wrap">
            <button
              type="button"
              id="clusterJoinBtn"
              className="mp go"
              disabled={busy}
              onClick={() => setJoinOpen(true)}
            >
              {t('clusterJoinBtn')}
            </button>
            <button
              type="button"
              className="mp"
              disabled={busy}
              onClick={() => void syncNow()}
            >
              {t('devicesSyncNow')}
            </button>
            {unresolvedCount > 0 && (
              <button
                type="button"
                className="mp bad"
                onClick={() => setConflictOpen(true)}
              >
                {t('devicesConflictBanner', { n: unresolvedCount })}
              </button>
            )}
          </div>
        </div>

        <div className="mesh-summary-strip">
          <span className={`dev-state-dot${meshInfo?.enabled ? '' : status.offline ? ' bad' : ''}`} />
          <span className="mesh-summary-text">
            {t('meshSummaryStrip', {
              online: onlineCount,
              total: resolvedPeers.length,
              status: summaryStatus,
            })}
          </span>
          {meshInfo?.enabled && meshInfo.peerId && (
            <span className="node-tag-mono" title={meshInfo.peerId}>
              {meshInfo.peerId.slice(0, 12)}
            </span>
          )}
          {meshInfo && typeof meshInfo.eventLogCount === 'number' && meshInfo.eventLogCount > 0 && (
            <span className="mp">
              {t('networkMeshEventLogSync')}: {meshInfo.eventLogCount}
            </span>
          )}
        </div>

        {showStateBanner && (
          <div className="dev-state-note">
            {status.offline && (
              <div className="dev-state-row">
                <span className="dev-state-dot busy" />
                <span>{t('devicesRunningOffline')}</span>
              </div>
            )}
            {incompatibleCount > 0 && (
              <div className="dev-state-row">
                <span className="dev-state-dot bad" />
                <span>{t('devicesCompatBanner', { n: incompatibleCount })}</span>
              </div>
            )}
            {unresolvedCount > 0 && (
              <div className="dev-state-row">
                <span className="dev-state-dot bad" />
                <span>{t('devicesConflictBanner', { n: unresolvedCount })}</span>
                <button
                  type="button"
                  className="mp"
                  onClick={() => setConflictOpen(true)}
                >
                  {t('devicesViewConflict')}
                </button>
              </div>
            )}
          </div>
        )}

        <div className="mesh-group">
          <div className="mesh-group-hd">
            <span className="dev-matrix-col-hd">{t('meshAutoScheduleGroup')}</span>
            <span className="set-card-desc">{t('meshDevicesHint')}</span>
          </div>
          <div className="mesh-dev-list" role="list">
            {autoPeers.length === 0 ? (
              <div className="dev-matrix-empty">{t('noRemoteNodes')}</div>
            ) : (
              autoPeers.map((peer, idx) => {
                const isSelected = selectedPeerId === peer.id;
                const isDragging = dragPeerId === peer.id;
                const isDropTarget = dragOverPeerId === peer.id && dragPeerId !== peer.id;
                const isBadCompat = peer.compatStatus === 'incompatible';
                return (
                  <div
                    key={peer.id}
                    role="listitem"
                    draggable={!busy && autoPeers.length > 1}
                    onDragStart={(e) => {
                      setDragPeerId(peer.id);
                      e.dataTransfer.effectAllowed = 'move';
                      e.dataTransfer.setData('text/plain', peer.id);
                    }}
                    onDragOver={(e) => {
                      if (!dragPeerId || dragPeerId === peer.id) return;
                      e.preventDefault();
                      e.dataTransfer.dropEffect = 'move';
                      if (dragOverPeerId !== peer.id) setDragOverPeerId(peer.id);
                    }}
                    onDragLeave={() => {
                      if (dragOverPeerId === peer.id) setDragOverPeerId(null);
                    }}
                    onDrop={(e) => {
                      e.preventDefault();
                      handleDropOnPeer(peer.id);
                    }}
                    onDragEnd={() => {
                      setDragPeerId(null);
                      setDragOverPeerId(null);
                    }}
                    className={`mesh-dev-row${peer.online ? ' active' : ' offline'}${isSelected ? ' selected' : ''}${isDragging ? ' dragging' : ''}${isDropTarget ? ' drop-over' : ''}`}
                  >
                    <span className="mesh-drag-handle" aria-hidden="true">
                      <svg viewBox="0 0 10 16" fill="currentColor" width="10" height="16">
                        <circle cx="2.5" cy="3" r="1.3" />
                        <circle cx="7.5" cy="3" r="1.3" />
                        <circle cx="2.5" cy="8" r="1.3" />
                        <circle cx="7.5" cy="8" r="1.3" />
                        <circle cx="2.5" cy="13" r="1.3" />
                        <circle cx="7.5" cy="13" r="1.3" />
                      </svg>
                    </span>
                    <span className="mesh-rank-pill">#{idx + 1}</span>
                    <button
                      type="button"
                      className="mesh-dev-main"
                      onClick={() => setSelectedPeerId(peer.id)}
                    >
                      <span className={`mesh-status-dot${peer.online ? ' on' : ''}`} />
                      <div className="dev-chip-txt">
                        <div className="mesh-dev-title-row">
                          <span className="dev-chip-name">{peer.name}</span>
                          {isThisDevicePeer(peer) && (
                            <span className="mp pin-pill">{t('meshThisDeviceBadge')}</span>
                          )}
                        </div>
                        <span className={`dev-chip-sub${isBadCompat ? ' bad' : ''}`}>
                          {peerSubtitle(peer)}
                        </span>
                      </div>
                      <div className="mesh-dev-right">
                        {(peer.activeBots || []).slice(0, 2).map((b) => (
                          <span key={b.id} className="mp">
                            {b.name}
                          </span>
                        ))}
                        {!peer.online && <span className="mp">{t('offline')}</span>}
                        <span className="mesh-row-chevron" aria-hidden="true">
                          ›
                        </span>
                      </div>
                    </button>
                  </div>
                );
              })
            )}
          </div>
        </div>

        {onDemandPeers.length > 0 && (
          <div className="mesh-group">
            <div className="mesh-group-hd">
              <span className="dev-matrix-col-hd">{t('meshOnDemandGroup')}</span>
              <span className="set-card-desc">{t('meshOnDemandHint')}</span>
            </div>
            <div className="mesh-dev-list" role="list">
              {onDemandPeers.map((peer) => {
                const isSelected = selectedPeerId === peer.id;
                return (
                  <div
                    key={peer.id}
                    role="listitem"
                    className={`mesh-dev-row on-demand${peer.online ? '' : ' offline'}${isSelected ? ' selected' : ''}`}
                  >
                    <button
                      type="button"
                      className="mesh-dev-main"
                      onClick={() => setSelectedPeerId(peer.id)}
                    >
                      <span className={`mesh-status-dot${peer.online ? ' on' : ''}`} />
                      <div className="dev-chip-txt">
                        <div className="mesh-dev-title-row">
                          <span className="dev-chip-name">{peer.name}</span>
                          {isThisDevicePeer(peer) && (
                            <span className="mp pin-pill">{t('meshThisDeviceBadge')}</span>
                          )}
                          <span className="mp">{t('meshScheduleOnDemand')}</span>
                        </div>
                        <span className="dev-chip-sub">{peerSubtitle(peer)}</span>
                      </div>
                    </button>
                    <div className="mesh-dev-right">
                      <button
                        type="button"
                        className="mp"
                        disabled={busy}
                        onClick={() => void changeScheduleMode(peer.id, 'auto')}
                      >
                        {t('meshMoveToAuto')}
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        )}

        {(clientOnlyPeers.length > 0 || status.mobileClients.length > 0) && (
          <div className="dev-mobile-bar">
            <span className="dev-mobile-lbl">{t('meshMobileCompanions')}</span>
            <div className="dev-mobile-pills">
              {clientOnlyPeers.map((peer) => (
                <button
                  key={peer.id}
                  type="button"
                  className={`mp${peer.online ? ' ok' : ''}`}
                  onClick={() => setSelectedPeerId(peer.id)}
                >
                  {peer.name} · {t('meshScheduleClientOnly')}
                </button>
              ))}
              {status.mobileClients.map((m) => (
                <span key={m.deviceId} className="mp">
                  {m.name}
                </span>
              ))}
            </div>
            {activeHostObj && (
              <span className="dev-mobile-route">
                {t('devicesConnectedTo', { host: activeHostObj.name })}
              </span>
            )}
          </div>
        )}
      </section>

      <PeerDetailDrawer
        peer={selectedPeer}
        isThisDevice={selectedPeer ? isThisDevicePeer(selectedPeer) : false}
        autoIndex={selectedPeer ? autoPeers.findIndex((p) => p.id === selectedPeer.id) : -1}
        autoTotal={autoPeers.length}
        selfVersion={selfVersion}
        selfCanUpdate={selfCanUpdate}
        minPeerVersion={status.minPeerVersion}
        minNodeVersion={status.minNodeVersion}
        busy={busy}
        lang={lang}
        onClose={() => setSelectedPeerId(null)}
        onMoveAutoPeer={moveAutoPeer}
        onChangeScheduleMode={(id, mode) => void changeScheduleMode(id, mode)}
        onOpenDesktopTarget={onOpenDesktopTarget}
        onPullUpdate={(peer) => void pullUpdateFromPeer(peer)}
        onRemovePeer={removePeer}
        isNewerVersion={isSemVerNewer}
      />

      {conflictOpen &&
        createPortal(
          <>
            <div className="shade open" onClick={() => setConflictOpen(false)} />
            <aside
              className="panel dev-drawer open"
              role="dialog"
              aria-modal="true"
              aria-label={t('devicesConflictTitle')}
            >
              <div className="panel-hd">
                <h3>{t('devicesConflictTitle')}</h3>
                <button
                  type="button"
                  className="ghost"
                  aria-label={t('close')}
                  onClick={() => setConflictOpen(false)}
                >
                  ×
                </button>
              </div>
              <div className="panel-b dev-drawer-body">
                {conflicts
                  .filter((c) => c.status !== 'resolved')
                  .map((c) => (
                    <div key={c.conflictId} className="dev-conflict-item">
                      <div className="dev-conflict-path">{c.path}</div>
                      <div className="dev-conflict-cards">
                        <div className="dev-conflict-ver">
                          <div className="dev-conflict-ver-hd">
                            <span>{t('devicesConflictLocal')}</span>
                            <button
                              type="button"
                              className="mp"
                              disabled={busy}
                              onClick={() => void resolveConflict(c.conflictId, 'keep_local')}
                            >
                              {t('devicesKeepLocal')}
                            </button>
                          </div>
                          <pre className="dev-conflict-pre">{c.localPreview || '—'}</pre>
                        </div>
                        <div className="dev-conflict-ver">
                          <div className="dev-conflict-ver-hd">
                            <span>
                              {t('devicesConflictRemote', { host: c.remoteHost || 'peer' })}
                            </span>
                            <button
                              type="button"
                              className="mp"
                              disabled={busy}
                              onClick={() => void resolveConflict(c.conflictId, 'keep_conflict')}
                            >
                              {t('devicesKeepConflict')}
                            </button>
                          </div>
                          <pre className="dev-conflict-pre">{c.conflictPreview || '—'}</pre>
                        </div>
                      </div>
                      <button
                        type="button"
                        className="btn"
                        disabled={busy}
                        onClick={() => void resolveConflict(c.conflictId, 'keep_both')}
                      >
                        {t('devicesKeepBoth')}
                      </button>
                    </div>
                  ))}
              </div>
            </aside>
          </>,
          document.body
        )}

      <ClusterJoinModal
        open={joinOpen}
        lang={lang}
        onClose={() => setJoinOpen(false)}
        onToast={onToast}
        onJoined={async () => {
          await refresh();
          onScheduleChanged?.();
          await onClusterJoined?.();
        }}
      />
    </>
  );
};
