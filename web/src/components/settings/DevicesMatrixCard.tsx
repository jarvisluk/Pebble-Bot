import React, { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  ClusterHostView,
  ClusterNodeView,
  ClusterStatus,
  ConfirmOptions,
  PriorityTier,
  ResolvedLang,
  SyncConflictDetail,
} from '../../types';
import { api, applyUpdate, patchNodePriority } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { isMacShell, postMacShellLocalNode } from '../../lib/macShell';
import {
  PRIORITY_TIERS,
  normalizePriorityTier,
  priorityTierDescKey,
  priorityTierLabelKey,
} from '../../lib/nodePriority';
import { ClusterJoinModal } from './ClusterJoinModal';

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

function isActiveUpdateState(state?: string): boolean {
  return (
    state === 'downloading' ||
    state === 'verifying' ||
    state === 'waiting_idle' ||
    state === 'draining' ||
    state === 'restarting'
  );
}

interface DevicesMatrixCardProps {
  active: boolean;
  refreshSeq?: number;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onOpenDesktopTarget: (target: string) => void;
  onClusterJoined?: () => Promise<void> | void;
  onNodePriorityChanged?: () => void;
}

interface CurveSpec {
  id: string;
  d: string;
  active: boolean;
  offline: boolean;
  color?: string;
}

type SelectedDeviceKey =
  | { kind: 'host'; id: string }
  | { kind: 'node'; id: string };

type ResolvedSelectedDevice =
  | { kind: 'host'; host: ClusterHostView }
  | { kind: 'node'; node: ClusterNodeView };

export const DevicesMatrixCard: React.FC<DevicesMatrixCardProps> = ({
  active,
  refreshSeq = 0,
  lang,
  onToast,
  onConfirm,
  onOpenDesktopTarget,
  onClusterJoined,
  onNodePriorityChanged,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const [status, setStatus] = useState<ClusterStatus | null>(null);
  const [conflicts, setConflicts] = useState<SyncConflictDetail[]>([]);
  const [selectedKey, setSelectedKey] = useState<SelectedDeviceKey | null>(null);
  const [conflictOpen, setConflictOpen] = useState(false);
  const [joinOpen, setJoinOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [curves, setCurves] = useState<CurveSpec[]>([]);
  const [svgSize, setSvgSize] = useState({ w: 0, h: 0 });

  const stageRef = useRef<HTMLDivElement>(null);
  const hostRefs = useRef<Record<string, HTMLElement | null>>({});
  const nodeRefs = useRef<Record<string, HTMLElement | null>>({});

  const selected: ResolvedSelectedDevice | null = (() => {
    if (!selectedKey || !status) return null;
    if (selectedKey.kind === 'host') {
      const host = status.hosts.find((h) => h.hostId === selectedKey.id);
      return host ? { kind: 'host', host } : null;
    }
    const node = status.nodes.find((n) => n.id === selectedKey.id);
    return node ? { kind: 'node', node } : null;
  })();

  const refresh = useCallback(async () => {
    try {
      const [cl, cf] = await Promise.all([
        api<ClusterStatus>('/api/cluster/status'),
        api<{ items?: SyncConflictDetail[] }>('/api/sync/conflicts?diff=1').catch(() => ({ items: [] })),
      ]);
      setStatus(cl);
      setConflicts(cf.items || cl.conflicts || []);
    } catch {}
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

  useEffect(() => {
    if (selectedKey && status && !selected) {
      setSelectedKey(null);
    }
  }, [selectedKey, status, selected]);

  useEffect(() => {
    if (conflictOpen && conflicts.every((c) => c.status === 'resolved')) {
      setConflictOpen(false);
    }
  }, [conflictOpen, conflicts]);

  useEffect(() => {
    if (!selected && !conflictOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (document.querySelector('.dlg-wrap.open')) return;
        e.stopPropagation();
        setSelectedKey(null);
        setConflictOpen(false);
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [selected, conflictOpen]);

  const openSelected = useCallback((device: SelectedDeviceKey) => {
    setConflictOpen(false);
    setSelectedKey(device);
  }, []);

  const openConflicts = useCallback(() => {
    setSelectedKey(null);
    setConflictOpen(true);
  }, []);

  const recomputeCurves = useCallback(() => {
    const wrap = stageRef.current;
    if (!wrap || !status) {
      setCurves([]);
      return;
    }
    const wr = wrap.getBoundingClientRect();
    if (wr.width < 10 || wr.height < 10) return;
    setSvgSize({ w: wr.width, h: wr.height });

    const activeHost =
      status.hosts.find((h) => h.hostId === status.activeHostId) || status.hosts[0];
    if (!activeHost) {
      setCurves([]);
      return;
    }
    const srcEl = hostRefs.current[activeHost.hostId];
    if (!srcEl) {
      setCurves([]);
      return;
    }
    const sr = srcEl.getBoundingClientRect();
    const x0 = sr.right - wr.left;
    const y0 = sr.top - wr.top + sr.height / 2;

    const next: CurveSpec[] = [];
    for (const node of status.nodes || []) {
      const dstEl = nodeRefs.current[node.id];
      if (!dstEl) continue;
      const dr = dstEl.getBoundingClientRect();
      const x1 = dr.left - wr.left;
      const y1 = dr.top - wr.top + dr.height / 2;
      if (x1 <= x0 + 8) continue;
      const k = Math.max(24, (x1 - x0) * 0.45);
      const d = `M ${x0.toFixed(1)} ${y0.toFixed(1)} C ${(x0 + k).toFixed(1)} ${y0.toFixed(1)}, ${(x1 - k).toFixed(1)} ${y1.toFixed(1)}, ${x1.toFixed(1)} ${y1.toFixed(1)}`;
      const activeBot = node.activeBots?.[0];
      next.push({
        id: node.id,
        d,
        active: Boolean(activeBot),
        offline: !node.online,
        color: activeBot?.color,
      });
    }
    setCurves(next);
  }, [status]);

  useLayoutEffect(() => {
    recomputeCurves();
  }, [recomputeCurves]);

  useEffect(() => {
    const wrap = stageRef.current;
    if (!wrap || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => recomputeCurves());
    ro.observe(wrap);
    return () => ro.disconnect();
  }, [recomputeCurves]);

  const moveHost = async (hostId: string, dir: -1 | 1) => {
    if (!status) return;
    const ids = status.hosts.map((h) => h.hostId);
    const idx = ids.indexOf(hostId);
    const nextIdx = idx + dir;
    if (idx < 0 || nextIdx < 0 || nextIdx >= ids.length) return;
    [ids[idx], ids[nextIdx]] = [ids[nextIdx], ids[idx]];
    setBusy(true);
    try {
      await api('/api/cluster/hosts/reorder', {
        method: 'POST',
        body: { hostIds: ids },
      });
      await refresh();
      onToast(t('devicesReordered'));
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        onToast(err.message);
      }
    } finally {
      setBusy(false);
    }
  };

  const removeHost = (host: ClusterHostView) => {
    onConfirm({
      title: t('devicesRemoveHostConfirmTitle', { name: host.name }),
      text: t('devicesRemoveHostConfirmDesc'),
      okText: t('devicesRemoveHost'),
      okClass: 'bad',
      onOk: async () => {
        setBusy(true);
        try {
          await api('/api/cluster/hosts/remove', {
            method: 'POST',
            body: { hostId: host.hostId, confirmLocalAuth: true },
          });
          setSelectedKey(null);
          await refresh();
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

  const updateDevicePriority = async (targetId: string, nextTier: PriorityTier, isLocalHost = false) => {
    setBusy(true);
    try {
      await patchNodePriority(targetId, { priorityTier: nextTier });
      if (isLocalHost && isMacShell()) {
        void postMacShellLocalNode({
          priorityTier: nextTier,
          localNodePriorityTier: nextTier,
        });
      }
      await refresh();
      onNodePriorityChanged?.();
      onToast(t('saved'));
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        onToast(err.message);
      }
    } finally {
      setBusy(false);
    }
  };

  const pullUpdateFromHost = async (host: ClusterHostView) => {
    setBusy(true);
    try {
      await applyUpdate({ fromPeer: host.hostId });
      onToast(
        t('devicesPullUpdateStarted', {
          version: host.version || '',
          host: host.name || host.hostId,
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

  if (!status) return null;

  const activeHostObj =
    status.hosts.find((h) => h.hostId === status.activeHostId) || status.hosts[0];
  const selfHostObj = status.hosts.find((h) => h.isSelf);
  const selfVersion = status.version || selfHostObj?.version || '';
  const selfCanUpdate = Boolean(selfHostObj?.selfBundleSupported);
  const hasPeers = status.hosts.length > 1;
  const unresolvedCount = conflicts.filter((c) => c.status !== 'resolved').length;
  const incompatibleCount =
    status.hosts.filter((h) => h.compatStatus === 'incompatible').length +
    status.nodes.filter((n) => n.compatStatus === 'incompatible').length;
  const showStateBanner = Boolean(status.offline || unresolvedCount > 0 || incompatibleCount > 0);

  const compatSummaryText = (
    compatStatus?: string,
    compatReason?: string,
    requiredVersion?: string
  ): string => {
    if (compatStatus === 'incompatible') {
      const min = requiredVersion || status.minPeerVersion || '';
      return compatReason === 'local_version_too_old'
        ? t('devicesCompatIncompatibleLocal', { min })
        : t('devicesCompatIncompatiblePeer', { min });
    }
    if (compatStatus === 'outdated') {
      return t('devicesCompatOutdated');
    }
    return '';
  };

  return (
    <>
      <section className="set-card dev-matrix-card" id="devicesMatrixCard">
        <div className="set-card-hd">
          <h2>{t('devicesCardTitle')}</h2>
          <div className="row-inline-sm">
            <button
              type="button"
              id="clusterJoinBtn"
              className="mp"
              disabled={busy}
              onClick={() => setJoinOpen(true)}
            >
              {t('clusterJoinBtn')}
            </button>
            {hasPeers && (
              <button
                type="button"
                className="mp"
                disabled={busy}
                onClick={() => void syncNow()}
              >
                {t('devicesSyncNow')}
              </button>
            )}
          </div>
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
                <span className="dev-state-dot busy" />
                <span>{t('devicesConflictBanner', { n: unresolvedCount })}</span>
                <button
                  type="button"
                  className="mp"
                  onClick={openConflicts}
                >
                  {t('devicesViewConflict')}
                </button>
              </div>
            )}
          </div>
        )}

        <div className="dev-matrix-stage" ref={stageRef}>
          {svgSize.w > 0 && curves.length > 0 && (
            <svg
              className="dev-matrix-svg"
              width={svgSize.w}
              height={svgSize.h}
              viewBox={`0 0 ${svgSize.w} ${svgSize.h}`}
              aria-hidden="true"
            >
              {curves.map((c) => (
                <path
                  key={c.id}
                  d={c.d}
                  className={`dev-matrix-curve${c.active ? ' active' : ''}${c.offline ? ' offline' : ''}`}
                  stroke={c.active && c.color ? c.color : undefined}
                />
              ))}
            </svg>
          )}

          <div className="dev-matrix-col">
            <div className="dev-matrix-col-hd">{t('devicesBotHosts')}</div>
            <div className="dev-matrix-list">
              {status.hosts.map((host, idx) => {
                const isActive = host.hostId === status.activeHostId;
                const isSel = selected?.kind === 'host' && selected.host.hostId === host.hostId;
                const baseRoleText = !host.online
                  ? t('devicesOfflineHost')
                  : isActive
                    ? t('devicesActiveHost')
                    : t('devicesStandbyHost');
                const verTag = host.version ? `v${host.version}` : '';
                const hostCompatText = compatSummaryText(
                  host.compatStatus,
                  host.compatReason,
                  host.requiredVersion
                );
                const prioTag = host.priorityTier ? t(priorityTierLabelKey(host.priorityTier)) : '';
                const subText =
                  host.compatStatus === 'incompatible'
                    ? [verTag, hostCompatText].filter(Boolean).join(' · ')
                    : isActiveUpdateState(host.updateState)
                      ? [verTag, t('devicesUpdatingState')].filter(Boolean).join(' · ')
                      : [baseRoleText, prioTag, verTag, host.compatStatus === 'outdated' ? hostCompatText : '']
                          .filter(Boolean)
                          .join(' · ');
                return (
                  <div
                    key={host.hostId}
                    ref={(el) => {
                      hostRefs.current[host.hostId] = el;
                    }}
                    className={`dev-chip${isActive ? ' active' : ''}${!host.online ? ' offline' : ''}${isSel ? ' selected' : ''}`}
                  >
                    <button
                      type="button"
                      className="dev-chip-main"
                      onClick={() => openSelected({ kind: 'host', id: host.hostId })}
                    >
                      <span className="dev-chip-rank">#{host.rank}</span>
                      <span className="dev-chip-txt">
                        <span className="dev-chip-name">{host.name}</span>
                        <span className={`dev-chip-sub${host.compatStatus === 'incompatible' ? ' bad' : ''}`}>{subText}</span>
                      </span>
                      {isActive && <span className="dev-chip-port" aria-hidden="true" />}
                    </button>
                    {status.hosts.length > 1 && (
                      <span className="dev-chip-reorder">
                        <button
                          type="button"
                          className="dev-reorder-btn"
                          disabled={busy || idx === 0}
                          title={t('devicesMoveUp')}
                          aria-label={t('devicesMoveUp')}
                          onClick={() => void moveHost(host.hostId, -1)}
                        >
                          ↑
                        </button>
                        <button
                          type="button"
                          className="dev-reorder-btn"
                          disabled={busy || idx === status.hosts.length - 1}
                          title={t('devicesMoveDown')}
                          aria-label={t('devicesMoveDown')}
                          onClick={() => void moveHost(host.hostId, 1)}
                        >
                          ↓
                        </button>
                      </span>
                    )}
                  </div>
                );
              })}
            </div>
          </div>

          <div className="dev-matrix-col">
            <div className="dev-matrix-col-hd">{t('devicesOtherNodes')}</div>
            <div className="dev-matrix-list">
              {status.nodes.length === 0 ? (
                <div className="dev-matrix-empty">{t('devicesNoOtherNodes')}</div>
              ) : (
                status.nodes.map((node) => {
                  const isSel = selected?.kind === 'node' && selected.node.id === node.id;
                  const verTag = node.version ? `v${node.version}` : '';
                  const prioTag = node.priorityTier ? t(priorityTierLabelKey(node.priorityTier)) : '';
                  const taskTag =
                    typeof node.activeTaskCount === 'number' && node.activeTaskCount > 0
                      ? t('nodeActiveTasks', { n: node.activeTaskCount })
                      : '';
                  const rttTag = typeof node.rttMs === 'number' && node.rttMs > 0 ? `${node.rttMs} ms` : '';
                  const nodeSub = !node.online
                    ? t('devicesOfflineHost')
                    : node.compatStatus === 'incompatible'
                      ? [
                          verTag,
                          t('devicesCompatIncompatiblePeer', {
                            min: node.requiredVersion || status.minNodeVersion || '',
                          }),
                        ]
                          .filter(Boolean)
                          .join(' · ')
                      : isActiveUpdateState(node.updateState)
                        ? [verTag, t('devicesUpdatingState')].filter(Boolean).join(' · ')
                        : [
                            [node.os, node.arch].filter(Boolean).join(' · ') || t('nodeConnected'),
                            prioTag,
                            taskTag,
                            rttTag,
                            verTag,
                            node.compatStatus === 'outdated' ? t('devicesCompatOutdated') : '',
                          ]
                            .filter(Boolean)
                            .join(' · ');
                  return (
                    <div
                      key={node.id}
                      ref={(el) => {
                        nodeRefs.current[node.id] = el;
                      }}
                      className={`dev-chip${!node.online ? ' offline' : ''}${isSel ? ' selected' : ''}`}
                    >
                      <button
                        type="button"
                        className="dev-chip-main"
                        onClick={() => openSelected({ kind: 'node', id: node.id })}
                      >
                        <span className="dev-chip-txt">
                          <span className="dev-chip-name">{node.name || node.id}</span>
                          <span className={`dev-chip-sub${node.compatStatus === 'incompatible' ? ' bad' : ''}`}>{nodeSub}</span>
                        </span>
                      </button>
                    </div>
                  );
                })
              )}
            </div>
          </div>
        </div>

        {status.mobileClients.length > 0 && (
          <div className="dev-mobile-bar">
            <span className="dev-mobile-lbl">{t('devicesMobileEntries')}</span>
            <div className="dev-mobile-pills">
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

      {(selected || conflictOpen) &&
        createPortal(
          <>
            <div
              className="shade open"
              onClick={() => {
                setSelectedKey(null);
                setConflictOpen(false);
              }}
            />

            {selected && (
              <aside className="panel dev-drawer open" role="dialog" aria-modal="true" aria-label={t('devicesDetailTitle')}>
                <div className="panel-hd">
                  <h3>{selected.kind === 'host' ? selected.host.name : selected.node.name || selected.node.id}</h3>
                  <button
                    type="button"
                    className="ghost"
                    aria-label={t('close')}
                    onClick={() => setSelectedKey(null)}
                  >
                    ×
                  </button>
                </div>
                <div className="panel-b dev-drawer-body">
                  {selected.kind === 'host' ? (
                    <>
                      <div className="dev-drawer-sec">
                        <div className="dev-drawer-lbl">{t('devicesRoleAndPriority')}</div>
                        <div className="dev-drawer-val">
                          {t('devicesPriorityRank', { rank: selected.host.rank })} ·{' '}
                          {!selected.host.online
                            ? t('devicesOfflineHost')
                            : selected.host.hostId === status.activeHostId
                              ? t('devicesActiveHost')
                              : t('devicesStandbyHost')}
                        </div>
                      </div>
                      {(selected.host.isSelf || selected.host.priorityTier) && (
                        <div className="dev-drawer-sec">
                          <div className="dev-drawer-lbl">{t('nodePriorityLabel')}</div>
                          {selected.host.isSelf ? (
                            <div className="fld">
                              <select
                                aria-label={t('nodePriorityLabel')}
                                value={normalizePriorityTier(selected.host.priorityTier)}
                                disabled={busy}
                                onChange={(e) =>
                                  void updateDevicePriority(
                                    'local',
                                    e.target.value as PriorityTier,
                                    true
                                  )
                                }
                              >
                                {PRIORITY_TIERS.map((opt) => (
                                  <option key={opt} value={opt}>
                                    {t(priorityTierLabelKey(opt))}
                                  </option>
                                ))}
                              </select>
                              <div className="set-card-desc mt-4">
                                {t(priorityTierDescKey(selected.host.priorityTier))}
                              </div>
                            </div>
                          ) : (
                            <>
                              <div className="dev-drawer-val">
                                {t(priorityTierLabelKey(selected.host.priorityTier))}
                              </div>
                              <div className="set-card-desc">
                                {t(priorityTierDescKey(selected.host.priorityTier))}
                              </div>
                            </>
                          )}
                        </div>
                      )}
                      {(selected.host.version || selected.host.compatStatus === 'incompatible' || isActiveUpdateState(selected.host.updateState)) && (
                        <div className="dev-drawer-sec">
                          <div className="dev-drawer-lbl">{t('devicesVersion')}</div>
                          <div className="dev-drawer-val">
                            {[
                              selected.host.version ? `v${selected.host.version}` : '',
                              isActiveUpdateState(selected.host.updateState)
                                ? t('devicesUpdatingState')
                                : compatSummaryText(
                                    selected.host.compatStatus,
                                    selected.host.compatReason,
                                    selected.host.requiredVersion
                                  ),
                            ]
                              .filter(Boolean)
                              .join(' · ') || '—'}
                          </div>
                        </div>
                      )}
                      <div className="dev-drawer-sec">
                        <div className="dev-drawer-lbl">{t('devicesPeerControl')}</div>
                        <div className="dev-drawer-val">
                          {selected.host.allowPeerControl ? t('enabled') : t('disabled')}
                        </div>
                      </div>
                      <div className="dev-drawer-acts">
                        <button
                          type="button"
                          className="btn go"
                          onClick={() => {
                            const target = selected.host.isSelf ? 'local' : `host:${selected.host.hostId}`;
                            setSelectedKey(null);
                            onOpenDesktopTarget(target);
                          }}
                        >
                          {t('devicesOpenDesktop')}
                        </button>
                        {!selected.host.isSelf &&
                          selected.host.online &&
                          selfCanUpdate &&
                          selected.host.version &&
                          isSemVerNewer(selected.host.version, selfVersion) && (
                            <button
                              type="button"
                              className="btn"
                              disabled={busy}
                              onClick={() => void pullUpdateFromHost(selected.host)}
                            >
                              {t('devicesPullUpdateFromPeer', { version: selected.host.version })}
                            </button>
                          )}
                        {!selected.host.isSelf && (
                          <button
                            type="button"
                            className="btn bad"
                            disabled={busy}
                            onClick={() => removeHost(selected.host)}
                          >
                            {t('devicesRemoveHost')}
                          </button>
                        )}
                      </div>
                    </>
                  ) : (
                    <>
                      {(selected.node.version || selected.node.compatStatus === 'incompatible' || isActiveUpdateState(selected.node.updateState)) && (
                        <div className="dev-drawer-sec">
                          <div className="dev-drawer-lbl">{t('devicesVersion')}</div>
                          <div className="dev-drawer-val">
                            {[
                              selected.node.version ? `v${selected.node.version}` : '',
                              isActiveUpdateState(selected.node.updateState)
                                ? t('devicesUpdatingState')
                                : selected.node.compatStatus === 'incompatible'
                                  ? t('devicesCompatIncompatiblePeer', {
                                      min: selected.node.requiredVersion || status.minNodeVersion || '',
                                    })
                                  : selected.node.compatStatus === 'outdated'
                                    ? t('devicesCompatOutdated')
                                    : '',
                            ]
                              .filter(Boolean)
                              .join(' · ') || '—'}
                          </div>
                        </div>
                      )}
                      <div className="dev-drawer-sec">
                        <div className="dev-drawer-lbl">{t('nodePriorityLabel')}</div>
                        <div className="fld">
                          <select
                            aria-label={t('nodePriorityLabel')}
                            value={normalizePriorityTier(selected.node.priorityTier)}
                            disabled={busy}
                            onChange={(e) =>
                              void updateDevicePriority(
                                selected.node.id,
                                e.target.value as PriorityTier
                              )
                            }
                          >
                            {PRIORITY_TIERS.map((opt) => (
                              <option key={opt} value={opt}>
                                {t(priorityTierLabelKey(opt))}
                              </option>
                            ))}
                          </select>
                          <div className="set-card-desc mt-4">
                            {t(priorityTierDescKey(selected.node.priorityTier))}
                          </div>
                        </div>
                      </div>
                      {((selected.node.activeTaskCount || 0) > 0 ||
                        (selected.node.rttMs || 0) > 0 ||
                        selected.node.onBattery) && (
                        <div className="dev-drawer-pills">
                          {(selected.node.activeTaskCount || 0) > 0 && (
                            <span className="mp ok">
                              {t('nodeActiveTasks', { n: selected.node.activeTaskCount || 0 })}
                            </span>
                          )}
                          {(selected.node.rttMs || 0) > 0 && (
                            <span className="node-tag-mono">{selected.node.rttMs} ms</span>
                          )}
                          {selected.node.onBattery && (
                            <span className="node-tag-mono node-battery-tag" aria-hidden="true">
                              <svg viewBox="0 0 20 12" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                                <rect x="1" y="2" width="15" height="8" rx="1.5" />
                                <path d="M18 4.5v3" />
                                <rect x="3.5" y="4.5" width="6" height="3" fill="currentColor" stroke="none" />
                              </svg>
                            </span>
                          )}
                        </div>
                      )}
                      <div className="dev-drawer-sec">
                        <div className="dev-drawer-lbl">{t('devicesPermissions')}</div>
                        <div className="dev-drawer-pills">
                          {(selected.node.permissions || []).map((p) => (
                            <span key={p} className="mp">
                              {p}
                            </span>
                          ))}
                        </div>
                      </div>
                      {selected.node.workspaces && selected.node.workspaces.length > 0 && (
                        <div className="dev-drawer-sec">
                          <div className="dev-drawer-lbl">{t('devicesWorkspaces')}</div>
                          {selected.node.workspaces.map((ws) => (
                            <div key={ws.id} className="dev-drawer-val">
                              {ws.name} ({ws.path})
                            </div>
                          ))}
                        </div>
                      )}
                      {selected.node.online &&
                        selected.node.compatStatus !== 'incompatible' &&
                        (selected.node.permissions || []).includes('desktop') && (
                          <div className="dev-drawer-acts">
                            <button
                              type="button"
                              className="btn go"
                              onClick={() => {
                                const target = selected.node.id;
                                setSelectedKey(null);
                                onOpenDesktopTarget(target);
                              }}
                            >
                              {t('devicesOpenDesktop')}
                            </button>
                          </div>
                        )}
                    </>
                  )}
                </div>
              </aside>
            )}

            {conflictOpen && (
              <aside className="panel dev-drawer open" role="dialog" aria-modal="true" aria-label={t('devicesConflictTitle')}>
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
            )}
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
          await onClusterJoined?.();
        }}
      />
    </>
  );
};
