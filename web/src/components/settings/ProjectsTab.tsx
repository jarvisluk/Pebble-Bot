import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  NodeInfo,
  ProjectBranchComparison,
  ProjectStatus,
  ProjectSummary,
  ResolvedLang,
} from '../../types';
import {
  fetchNodes,
  fetchProject,
  fetchProjects,
  fetchProjectStatus,
  isUnsupportedCapabilityError,
  syncProject,
} from '../../lib/api';
import { translate } from '../../lib/i18n';
import {
  countProjectBranches,
  countProjectTags,
  deriveProjectOverallStatus,
  effectiveAutoFastForward,
  effectiveRelayMode,
  formatDeltaLabel,
  formatProjectError,
  formatProjectTime,
  hasProjectDirtyMount,
  hasProjectWipRefs,
  latestProjectSyncTime,
  projectStatusTone,
  summarizeProjectSyncResponse,
} from '../../lib/projects';
import {
  AttachNodeDialog,
  CheckoutNodeDialog,
  ProjectFormDialog,
  ProjectHistoryDiffDialog,
  RemoveProjectDialog,
} from './ProjectDialogs';

export interface ProjectsTabProps {
  active: boolean;
  projectRefreshSeq?: number;
  nodes: NodeInfo[];
  lang: ResolvedLang;
  onToast: (msg: string) => void;
}

interface MatrixRow {
  key: string;
  nodeId: string;
  nodeLabel: string;
  branch: string;
  fullRef: string;
  sha: string;
  shortSha: string;
  ahead: number;
  behind: number;
  status: string;
  diverged: boolean;
  baselineName: string;
  baselineRef: string;
  committedAt?: string;
}

type HistoryDialogState = {
  open: boolean;
  tab: 'history' | 'diff';
  ref?: string;
  fromRef?: string;
  toRef?: string;
};

function statusPillClass(status: string): string {
  const tone = projectStatusTone(status);
  if (tone === 'ok') return 'mp ok';
  if (tone === 'warn') return 'mp warn';
  if (tone === 'bad') return 'mp bad';
  return 'mp';
}

export const ProjectsTab: React.FC<ProjectsTabProps> = ({
  active,
  projectRefreshSeq = 0,
  nodes: nodesProp,
  lang,
  onToast,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const [projects, setProjects] = useState<ProjectSummary[]>([]);
  const [localNodes, setLocalNodes] = useState<NodeInfo[]>([]);
  const [loading, setLoading] = useState(false);
  const [notSupported, setNotSupported] = useState(false);
  const [loadErr, setLoadErr] = useState('');

  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [detail, setDetail] = useState<ProjectSummary | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);

  const [syncingAll, setSyncingAll] = useState(false);
  const [syncingId, setSyncingId] = useState<string | null>(null);
  const [fetchingUpstreamId, setFetchingUpstreamId] = useState<string | null>(null);

  const [addOpen, setAddOpen] = useState(false);
  const [editOpen, setEditOpen] = useState(false);
  const [attachOpen, setAttachOpen] = useState(false);
  const [checkoutOpen, setCheckoutOpen] = useState(false);
  const [removeOpen, setRemoveOpen] = useState(false);
  const [historyState, setHistoryState] = useState<HistoryDialogState>({
    open: false,
    tab: 'history',
  });

  const selectedIdRef = useRef<string | null>(selectedId);
  selectedIdRef.current = selectedId;

  const nodes = nodesProp.length > 0 ? nodesProp : localNodes;

  const nodeNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const n of nodes) {
      map.set(n.id, n.name || n.id);
    }
    return map;
  }, [nodes]);

  const loadDetail = useCallback(
    async (projectId: string, silent = false) => {
      if (!silent) setDetailLoading(true);
      try {
        const [proj, status] = await Promise.all([
          fetchProject(projectId),
          fetchProjectStatus(projectId).catch(() => null),
        ]);
        const merged: ProjectSummary = {
          ...proj,
          mirror: status ?? proj.mirror ?? null,
        };
        if (selectedIdRef.current === projectId) {
          setDetail(merged);
        }
        setProjects((prev) =>
          prev.some((p) => p.config.id === projectId)
            ? prev.map((p) => (p.config.id === projectId ? merged : p))
            : prev
        );
      } catch (err) {
        if (!silent && err instanceof Error && err.message !== 'unauthorized') {
          onToast(formatProjectError(err, t));
        }
      } finally {
        if (!silent) setDetailLoading(false);
      }
    },
    [onToast, t]
  );

  const loadList = useCallback(
    async (silent = false) => {
      if (!silent) {
        setLoading(true);
        setLoadErr('');
      }
      try {
        const [list, fetchedNodes] = await Promise.all([
          fetchProjects(),
          fetchNodes().catch(() => null),
        ]);
        setNotSupported(false);
        setProjects(list);
        if (fetchedNodes) setLocalNodes(fetchedNodes);
        const curSel = selectedIdRef.current;
        if (curSel) {
          const found = list.find((p) => p.config.id === curSel);
          if (!found) {
            setSelectedId(null);
            setDetail(null);
          } else {
            void loadDetail(curSel, true);
          }
        }
      } catch (err) {
        if (isUnsupportedCapabilityError(err)) {
          setNotSupported(true);
          setProjects([]);
          setSelectedId(null);
          setDetail(null);
        } else if (!silent && err instanceof Error && err.message !== 'unauthorized') {
          setLoadErr(formatProjectError(err, t));
        }
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [loadDetail, t]
  );

  useEffect(() => {
    if (!active) return;
    void loadList(false);
  }, [active, loadList]);

  useEffect(() => {
    if (!active || projectRefreshSeq <= 0 || document.hidden) return;
    void loadList(true);
  }, [active, projectRefreshSeq, loadList]);

  const copyText = useCallback(
    (text: string, toastKey: string) => {
      if (!navigator.clipboard?.writeText) {
        onToast(t('copyFailed'));
        return;
      }
      void navigator.clipboard
        .writeText(text)
        .then(() => onToast(t(toastKey)))
        .catch(() => onToast(t('copyFailed')));
    },
    [onToast, t]
  );

  const handleOpenProject = useCallback(
    (proj: ProjectSummary) => {
      setSelectedId(proj.config.id);
      setDetail(proj);
      void loadDetail(proj.config.id, false);
    },
    [loadDetail]
  );

  const handleSyncProject = useCallback(
    async (proj: ProjectSummary) => {
      const id = proj.config.id;
      if (syncingId === id || syncingAll) return;
      setSyncingId(id);
      try {
        const res = await syncProject(id, {
          direction: 'both',
          fetchUpstream: Boolean(proj.config.upstream?.url),
        });
        const outcome = summarizeProjectSyncResponse(res);
        if (outcome.failedCount > 0) {
          onToast(t('projectSyncPartialToast', { failed: outcome.failedCount }));
        } else if (outcome.deferredBusyOp) {
          onToast(t('projectSyncDeferredToast', { op: outcome.deferredBusyOp }));
        } else {
          onToast(t('projectSyncedToast'));
        }
        await loadList(true);
      } catch (err) {
        onToast(formatProjectError(err, t));
      } finally {
        setSyncingId(null);
      }
    },
    [syncingId, syncingAll, onToast, t, loadList]
  );

  const handleFetchUpstream = useCallback(
    async (proj: ProjectSummary) => {
      const id = proj.config.id;
      if (fetchingUpstreamId === id || syncingId === id) return;
      setFetchingUpstreamId(id);
      try {
        const res = await syncProject(id, {
          direction: 'fetch',
          fetchUpstream: true,
        });
        const outcome = summarizeProjectSyncResponse(res);
        if (outcome.failedCount > 0) {
          onToast(t('projectSyncPartialToast', { failed: outcome.failedCount }));
        } else if (outcome.deferredBusyOp) {
          onToast(t('projectSyncDeferredToast', { op: outcome.deferredBusyOp }));
        } else {
          onToast(t('projectUpstreamFetchedToast'));
        }
        await loadList(true);
      } catch (err) {
        onToast(formatProjectError(err, t));
      } finally {
        setFetchingUpstreamId(null);
      }
    },
    [fetchingUpstreamId, syncingId, onToast, t, loadList]
  );

  const handleSyncAll = useCallback(async () => {
    if (syncingAll || projects.length === 0) return;
    setSyncingAll(true);
    let syncedCount = 0;
    let failedCount = 0;
    try {
      for (const proj of projects) {
        try {
          const res = await syncProject(proj.config.id, {
            direction: 'both',
            fetchUpstream: Boolean(proj.config.upstream?.url),
          });
          const outcome = summarizeProjectSyncResponse(res);
          if (outcome.failedCount > 0) failedCount += outcome.failedCount;
          else syncedCount += 1;
        } catch {
          failedCount += 1;
        }
      }
      if (failedCount > 0) {
        onToast(t('projectSyncPartialToast', { failed: failedCount }));
      } else {
        onToast(t('projectSyncAllDoneToast', { n: syncedCount }));
      }
      await loadList(true);
    } finally {
      setSyncingAll(false);
    }
  }, [syncingAll, projects, onToast, t, loadList]);

  const activeProject: ProjectSummary | null = useMemo(() => {
    if (!selectedId) return null;
    if (detail && detail.config.id === selectedId) return detail;
    return projects.find((p) => p.config.id === selectedId) || null;
  }, [selectedId, detail, projects]);

  const buildMatrixRows = useCallback(
    (proj: ProjectSummary): { rows: MatrixRow[]; hasDiverged: boolean } => {
      const mirror: ProjectStatus | null | undefined = proj.mirror;
      if (!mirror) return { rows: [], hasDiverged: false };
      const mountsByNode = new Map<string, string>();
      for (const m of proj.mounts || []) {
        mountsByNode.set(m.nodeId, m.nodeName || m.nodeId);
      }
      const resolveNodeLabel = (nodeId: string) =>
        mountsByNode.get(nodeId) ||
        nodeNameById.get(nodeId) ||
        (nodeId === 'local' ? t('projectLocalHostOption') : nodeId);

      const comparisons: ProjectBranchComparison[] = mirror.comparisons || [];
      if (comparisons.length > 0) {
        const rows: MatrixRow[] = [];
        let hasDiverged = false;
        for (const comp of comparisons) {
          if (comp.diverged) hasDiverged = true;
          for (const nc of comp.nodes || []) {
            if (nc.status === 'diverged') hasDiverged = true;
            rows.push({
              key: `${comp.branch}:${nc.nodeId}:${nc.fullRef}`,
              nodeId: nc.nodeId,
              nodeLabel: resolveNodeLabel(nc.nodeId),
              branch: comp.branch,
              fullRef: nc.fullRef,
              sha: nc.sha,
              shortSha: nc.shortSha || nc.sha.slice(0, 7),
              ahead: nc.ahead,
              behind: nc.behind,
              status: nc.status || 'synced',
              diverged: comp.diverged || nc.status === 'diverged',
              baselineName: comp.baselineName,
              baselineRef: comp.baselineRef,
              committedAt: nc.committedAt,
            });
          }
        }
        return { rows, hasDiverged };
      }

      // Fallback when server omits comparisons: display raw node branches.
      const fallbackRows: MatrixRow[] = [];
      for (const n of mirror.nodes || []) {
        for (const b of n.branches || []) {
          fallbackRows.push({
            key: `${b.name}:${n.nodeId}:${b.fullRef}`,
            nodeId: n.nodeId,
            nodeLabel: resolveNodeLabel(n.nodeId),
            branch: b.name,
            fullRef: b.fullRef,
            sha: b.sha,
            shortSha: b.shortSha || b.sha.slice(0, 7),
            ahead: 0,
            behind: 0,
            status: 'synced',
            diverged: false,
            baselineName: '',
            baselineRef: '',
            committedAt: b.committedAt,
          });
        }
      }
      return { rows: fallbackRows, hasDiverged: false };
    },
    [nodeNameById, t]
  );

  const renderDetailView = (proj: ProjectSummary) => {
    const cfg = proj.config;
    const mounts = proj.mounts || [];
    const mirror = proj.mirror || null;
    const displayName = cfg.name || cfg.id;
    const relayMode = effectiveRelayMode(cfg.relay?.mode);
    const hasUpstream = Boolean(cfg.upstream?.url);
    const overallStatus = deriveProjectOverallStatus(proj);
    const branchCount = countProjectBranches(mirror);
    const tagCount = countProjectTags(mirror);
    const rootCommit = cfg.rootCommit || mirror?.rootCommit || '';
    const defaultBranch = cfg.defaultBranch || mirror?.defaultBranch || '';
    const isSyncing = syncingId === cfg.id || syncingAll;
    const isFetchingUp = fetchingUpstreamId === cfg.id;
    const { rows: matrixRows, hasDiverged } = buildMatrixRows(proj);
    const hasOfflineMount = mounts.some((m) => !m.online);
    const wipItems = (mirror?.nodes || []).flatMap((n) =>
      (n.wipRefs || []).map((w) => ({
        nodeId: n.nodeId,
        nodeLabel:
          mounts.find((m) => m.nodeId === n.nodeId)?.nodeName ||
          nodeNameById.get(n.nodeId) ||
          n.nodeId,
        ref: w,
      }))
    );

    const upstreamUpdatedText = mirror?.upstream?.updatedAt
      ? t('projectUpstreamLastFetched', { time: formatProjectTime(mirror.upstream.updatedAt, lang) })
      : t('projectUpstreamNeverFetched');

    const syncInterval = cfg.sync?.intervalSec && cfg.sync.intervalSec > 0 ? cfg.sync.intervalSec : 60;
    const autoFFMode = effectiveAutoFastForward(cfg.sync?.autoFastForward);
    const syncSummaryParts = [
      cfg.sync?.autoPush !== false ? t('projectAutoPushToggle') : null,
      cfg.sync?.autoFetch !== false ? t('projectAutoFetchToggle') : null,
      `${syncInterval}s`,
      t(`projectAutoFF_${autoFFMode}`),
      cfg.sync?.shadowWip ? t('projectBadgeWip') : null,
    ].filter(Boolean);

    return (
      <>
        <div className="prj-detail-nav">
          <button
            type="button"
            className="mp prj-back-btn"
            onClick={() => {
              setSelectedId(null);
              setDetail(null);
            }}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <path d="M15 18l-6-6 6-6" />
            </svg>
            <span>{t('projectBackToList')}</span>
          </button>
          <button
            type="button"
            className="mp"
            disabled={detailLoading}
            onClick={() => void loadDetail(cfg.id, false)}
          >
            {detailLoading ? t('loading') : t('refresh')}
          </button>
        </div>

        {/* Detail Header & Actions */}
        <section className="set-card">
          <div className="set-card-hd">
            <div>
              <h2>
                <span>{displayName}</span>
                {cfg.name && cfg.name !== cfg.id && (
                  <>
                    {' '}
                    <em className="prj-id-mono">{cfg.id}</em>
                  </>
                )}
              </h2>
              {cfg.description && <p className="set-card-desc mt-4">{cfg.description}</p>}
            </div>
            <div className="prj-badges">
              <span className={statusPillClass(overallStatus)}>
                {t(`projectStatus_${overallStatus}`)}
              </span>
              <span className="mp">
                {relayMode === 'external'
                  ? t('projectBadgeExternal')
                  : t('projectBadgeHubMirror')}
              </span>
              {hasUpstream && <span className="mp">{t('projectUpstreamBadge')}</span>}
              {hasProjectWipRefs(proj) && <span className="mp">{t('projectBadgeWip')}</span>}
            </div>
          </div>

          <div className="prj-act-bar">
            <button
              type="button"
              className="mp go"
              disabled={isSyncing}
              onClick={() => void handleSyncProject(proj)}
            >
              {isSyncing ? t('projectSyncing') : t('projectSyncNow')}
            </button>
            {hasUpstream && (
              <button
                type="button"
                className="mp"
                disabled={isFetchingUp || isSyncing}
                onClick={() => void handleFetchUpstream(proj)}
              >
                {isFetchingUp ? t('projectFetchingUpstream') : t('projectFetchUpstream')}
              </button>
            )}
            <button type="button" className="mp" onClick={() => setAttachOpen(true)}>
              {t('projectAttachNode')}
            </button>
            <button type="button" className="mp" onClick={() => setCheckoutOpen(true)}>
              {t('projectCheckoutNode')}
            </button>
            <button
              type="button"
              className="mp"
              onClick={() => setHistoryState({ open: true, tab: 'history' })}
            >
              {t('projectInspectHistory')}
            </button>
            <button type="button" className="mp" onClick={() => setEditOpen(true)}>
              {t('projectEditSettings')}
            </button>
            <button type="button" className="mp bad" onClick={() => setRemoveOpen(true)}>
              {t('projectRemove')}
            </button>
          </div>
        </section>

        {/* Metadata Card */}
        <div className="set-group">
          <div className="set-group-hd">
            <h2>{t('projectDetailTitle')}</h2>
          </div>
          <section className="set-card set-card-rows">
            {rootCommit && (
              <div className="set-row">
                <span className="set-row-lbl">{t('projectRootCommitLabel')}</span>
                <div className="set-row-ctrl">
                  <code className="prj-mono-val" title={rootCommit}>
                    {rootCommit.slice(0, 12)}
                  </code>
                  <button
                    type="button"
                    className="mp"
                    onClick={() => copyText(rootCommit, 'projectShaCopied')}
                  >
                    {t('copy')}
                  </button>
                </div>
              </div>
            )}
            {cfg.canonicalOrigin && (
              <div className="set-row">
                <span className="set-row-lbl">{t('projectCanonicalOriginLabel')}</span>
                <span className="set-row-val prj-break">{cfg.canonicalOrigin}</span>
              </div>
            )}
            {defaultBranch && (
              <div className="set-row">
                <span className="set-row-lbl">{t('projectDefaultBranchLabel')}</span>
                <span className="set-row-val">{defaultBranch}</span>
              </div>
            )}
            <div className="set-row">
              <div className="set-row-main">
                <span className="set-row-lbl">{t('projectRelaySection')}</span>
                <span className="set-row-sub prj-break">
                  {relayMode === 'external'
                    ? cfg.relay?.url || t('projectRelay_external')
                    : t('projectRelay_hub_mirror')}
                  {cfg.relay?.refNamespace ? ` · ${cfg.relay.refNamespace}` : ''}
                </span>
              </div>
              <span className="mp">
                {relayMode === 'external'
                  ? t('projectBadgeExternal')
                  : t('projectBadgeHubMirror')}
              </span>
            </div>
            {hasUpstream && (
              <div className="set-row">
                <div className="set-row-main">
                  <span className="set-row-lbl">{t('projectUpstreamSection')}</span>
                  <span className="set-row-sub prj-break">{cfg.upstream?.url}</span>
                </div>
                <span className="prj-meta-sub">{upstreamUpdatedText}</span>
              </div>
            )}
            <div className="set-row">
              <div className="set-row-main">
                <span className="set-row-lbl">{t('projectSyncSection')}</span>
                <span className="set-row-sub">{syncSummaryParts.join(' · ')}</span>
              </div>
            </div>
          </section>
        </div>

        {/* Mounted Nodes */}
        <div className="set-group">
          <div className="set-group-hd">
            <h2>{t('projectMountsTitle')}</h2>
            <span className="mp">{t('projectMountsCount', { n: mounts.length })}</span>
          </div>
          <section className="set-card set-card-rows">
            {mounts.length === 0 ? (
              <div className="set-row">
                <span className="set-card-desc">{t('projectMountsEmpty')}</span>
              </div>
            ) : (
              mounts.map((m) => (
                <div key={`${m.nodeId}:${m.workspaceId || m.path}`} className="set-row prj-mount-row">
                  <div className="set-row-main">
                    <div className="prj-mount-top">
                      <span className={`prj-dot${m.online ? ' ok' : ''}`} aria-hidden="true" />
                      <span className="prj-mount-name">
                        {m.nodeName ||
                          nodeNameById.get(m.nodeId) ||
                          (m.nodeId === 'local' ? t('projectLocalHostOption') : m.nodeId)}
                      </span>
                      <span className={`mp${m.online ? ' ok' : ''}`}>
                        {m.online ? t('online') : t('offline')}
                      </span>
                      {m.currentBranch && (
                        <span className="mp">
                          {t('projectMountBranch', { branch: m.currentBranch })}
                        </span>
                      )}
                      {m.dirty && <span className="mp warn">{t('projectBadgeDirty')}</span>}
                      {m.syncEnabled === false && (
                        <span className="mp">{t('projectMountSyncPaused')}</span>
                      )}
                    </div>
                    <div className="prj-mount-path">{m.path}</div>
                    {m.lastError ? (
                      <div className="prj-mount-err">{m.lastError}</div>
                    ) : m.lastSyncAt ? (
                      <div className="set-row-sub">
                        {t('projectLastSynced', { time: formatProjectTime(m.lastSyncAt, lang) })}
                      </div>
                    ) : null}
                  </div>
                </div>
              ))
            )}
          </section>
        </div>

        {/* Branches & Nodes Sync Matrix */}
        <div className="set-group">
          <div className="set-group-hd">
            <h2>{t('projectBranchesTitle')}</h2>
            <div className="row-inline-sm">
              <span className="mp">{t('projectBranchesCount', { n: branchCount })}</span>
              {tagCount > 0 && <span className="mp">{t('projectTagsCount', { n: tagCount })}</span>}
            </div>
          </div>
          <section className="set-card">
            {mirror && !mirror.exists && (
              <div className="set-card-desc">{t('projectMirrorMissing')}</div>
            )}

            {hasDiverged && (
              <div className="prj-warn-banner bad">{t('projectDivergedWarning')}</div>
            )}

            {mirror?.upstream && (
              <div className="prj-upstream-bar">
                <div className="prj-upstream-main">
                  <span className="prj-upstream-title">{t('projectUpstreamStatusTitle')}</span>
                  <span className="prj-meta-sub">
                    {t('projectUpstreamBranchesCount', {
                      branches: mirror.upstream.branches?.length || 0,
                      tags: mirror.upstream.tags?.length || 0,
                    })}
                  </span>
                </div>
                <span className="prj-meta-sub">{upstreamUpdatedText}</span>
              </div>
            )}

            {matrixRows.length === 0 ? (
              <div className="set-card-desc">{t('projectBranchesEmpty')}</div>
            ) : (
              <div className="prj-matrix-wrap">
                <table className="prj-matrix">
                  <thead>
                    <tr>
                      <th>{t('projectColNode')}</th>
                      <th>{t('projectColBranch')}</th>
                      <th>{t('projectColHead')}</th>
                      <th>{t('projectColDelta')}</th>
                      <th>{t('projectColStatus')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {matrixRows.map((row) => (
                      <tr key={row.key}>
                        <td data-label={t('projectColNode')}>
                          <span className="prj-cell-strong">{row.nodeLabel}</span>
                        </td>
                        <td data-label={t('projectColBranch')}>
                          <div className="prj-branch-cell">
                            <code className="prj-mono-val">{row.branch}</code>
                            {row.baselineName && row.baselineName !== row.nodeId && (
                              <span className="prj-baseline-sub">
                                {t('projectBaselineLabel', { name: row.baselineName })}
                              </span>
                            )}
                          </div>
                        </td>
                        <td data-label={t('projectColHead')}>
                          <div className="prj-head-cell">
                            <button
                              type="button"
                              className="prj-sha-btn"
                              title={t('projectCopySha')}
                              onClick={() => copyText(row.sha, 'projectShaCopied')}
                            >
                              {row.shortSha}
                            </button>
                            <button
                              type="button"
                              className="link-btn"
                              onClick={() =>
                                setHistoryState({
                                  open: true,
                                  tab: 'history',
                                  ref: row.fullRef,
                                })
                              }
                            >
                              {t('projectHistoryTitle')}
                            </button>
                            {row.baselineRef && row.baselineRef !== row.fullRef && (
                              <button
                                type="button"
                                className="link-btn"
                                onClick={() =>
                                  setHistoryState({
                                    open: true,
                                    tab: 'diff',
                                    fromRef: row.baselineRef,
                                    toRef: row.fullRef,
                                  })
                                }
                              >
                                {t('projectDiffTitle')}
                              </button>
                            )}
                          </div>
                        </td>
                        <td data-label={t('projectColDelta')}>
                          <code className="prj-delta">
                            {formatDeltaLabel(row.ahead, row.behind, t)}
                          </code>
                        </td>
                        <td data-label={t('projectColStatus')}>
                          <span className={statusPillClass(row.status)}>
                            {t(`projectStatus_${row.status}`)}
                          </span>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}

            {wipItems.length > 0 && (
              <div className="prj-wip-sec">
                <div className="prj-wip-hd">{t('projectWipRefsLabel')}</div>
                <div className="prj-wip-list">
                  {wipItems.map(({ nodeLabel, ref }) => (
                    <div key={ref.fullRef} className="prj-wip-row">
                      <div className="prj-wip-main">
                        <span className="prj-cell-strong">{nodeLabel}</span>
                        <code className="prj-mono-val">{ref.name}</code>
                      </div>
                      <div className="row-inline-sm">
                        <button
                          type="button"
                          className="prj-sha-btn"
                          title={t('projectCopySha')}
                          onClick={() => copyText(ref.sha, 'projectShaCopied')}
                        >
                          {ref.shortSha || ref.sha.slice(0, 7)}
                        </button>
                        <button
                          type="button"
                          className="mp"
                          onClick={() =>
                            setHistoryState({
                              open: true,
                              tab: 'history',
                              ref: ref.fullRef,
                            })
                          }
                        >
                          {t('projectHistoryTitle')}
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </section>
          {mirror?.exists && hasOfflineMount && (
            <p className="set-group-ft">{t('projectOfflineCacheHint')}</p>
          )}
        </div>
      </>
    );
  };

  const renderListView = () => (
    <>
      <section className="set-card">
        <div className="set-card-hd">
          <div>
            <h2>
              <span>{t('projectSectionTitle')}</span>
              {projects.length > 0 && (
                <>
                  {' '}
                  <em>{t('projectCount', { n: projects.length })}</em>
                </>
              )}
            </h2>
            <p className="set-card-desc mt-4">{t('projectSectionSubtitle')}</p>
          </div>
          {!notSupported && (
            <div className="prj-hd-acts">
              <button
                type="button"
                className="mp"
                disabled={loading}
                onClick={() => void loadList(false)}
              >
                {t('refresh')}
              </button>
              {projects.length > 0 && (
                <button
                  type="button"
                  className="mp"
                  disabled={syncingAll}
                  onClick={() => void handleSyncAll()}
                >
                  {syncingAll ? t('projectSyncing') : t('projectSyncAll')}
                </button>
              )}
              <button
                type="button"
                id="prjAddBtn"
                className="mp go"
                onClick={() => setAddOpen(true)}
              >
                {t('projectAdd')}
              </button>
            </div>
          )}
        </div>
      </section>

      {loadErr && <div className="msg-err">{loadErr}</div>}

      {notSupported ? (
        <section className="set-card">
          <p className="set-card-desc">{t('projectNotSupported')}</p>
        </section>
      ) : loading && projects.length === 0 ? (
        <section className="set-card">
          <p className="set-card-desc">{t('loading')}</p>
        </section>
      ) : projects.length === 0 ? (
        <section className="set-card prj-empty">
          <div className="prj-empty-icon" aria-hidden="true">
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.8"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <circle cx="6" cy="6" r="2.5" />
              <circle cx="6" cy="18" r="2.5" />
              <circle cx="18" cy="8" r="2.5" />
              <path d="M6 8.5v7" />
              <path d="M18 10.5c0 4-3 5.5-9.5 5.5" />
            </svg>
          </div>
          <h3>{t('projectEmptyTitle')}</h3>
          <p className="set-card-desc">{t('projectEmptyDesc')}</p>
          <button type="button" className="btn go" onClick={() => setAddOpen(true)}>
            {t('projectAdd')}
          </button>
        </section>
      ) : (
        <div className="set-group">
          <section className="set-card set-card-rows">
            {projects.map((proj) => {
              const cfg = proj.config;
              const mounts = proj.mounts || [];
              const relayMode = effectiveRelayMode(cfg.relay?.mode);
              const hasUpstream = Boolean(cfg.upstream?.url);
              const overallStatus = deriveProjectOverallStatus(proj);
              const branchCount = countProjectBranches(proj.mirror);
              const lastIso = latestProjectSyncTime(proj);
              const lastSyncText = lastIso
                ? t('projectLastSynced', { time: formatProjectTime(lastIso, lang) })
                : t('projectNeverSynced');
              const isSyncing = syncingId === cfg.id || syncingAll;

              return (
                <div key={cfg.id} className="prj-list-row">
                  <button
                    type="button"
                    className="prj-list-main"
                    onClick={() => handleOpenProject(proj)}
                  >
                    <div className="prj-list-top">
                      <span className="prj-list-name">{cfg.name || cfg.id}</span>
                      {cfg.name && cfg.name !== cfg.id && (
                        <code className="prj-id-mono">{cfg.id}</code>
                      )}
                      <span className={statusPillClass(overallStatus)}>
                        {t(`projectStatus_${overallStatus}`)}
                      </span>
                    </div>
                    {cfg.description && <div className="prj-list-desc">{cfg.description}</div>}
                    <div className="prj-list-meta">
                      <span className="mp">
                        {relayMode === 'external'
                          ? t('projectBadgeExternal')
                          : t('projectBadgeHubMirror')}
                      </span>
                      {hasUpstream && <span className="mp">{t('projectUpstreamBadge')}</span>}
                      {hasProjectWipRefs(proj) && <span className="mp">{t('projectBadgeWip')}</span>}
                      {hasProjectDirtyMount(proj) && (
                        <span className="mp warn">{t('projectBadgeDirty')}</span>
                      )}
                      <span className="prj-meta-sub">
                        {t('projectMountsCount', { n: mounts.length })}
                      </span>
                      {branchCount > 0 && (
                        <span className="prj-meta-sub">
                          {t('projectBranchesCount', { n: branchCount })}
                        </span>
                      )}
                      <span className="prj-meta-sub">{lastSyncText}</span>
                    </div>
                  </button>
                  <div className="prj-list-acts">
                    <button
                      type="button"
                      className="mp"
                      disabled={isSyncing}
                      onClick={() => void handleSyncProject(proj)}
                    >
                      {isSyncing ? t('projectSyncing') : t('projectSyncNow')}
                    </button>
                    <button
                      type="button"
                      className="ghost prj-chevron-btn"
                      aria-label={t('projectDetailTitle')}
                      onClick={() => handleOpenProject(proj)}
                    >
                      <svg
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        strokeWidth="2"
                        strokeLinecap="round"
                        strokeLinejoin="round"
                        aria-hidden="true"
                      >
                        <path d="M9 18l6-6-6-6" />
                      </svg>
                    </button>
                  </div>
                </div>
              );
            })}
          </section>
        </div>
      )}
    </>
  );

  return (
    <div id="sTabProjects" className="tab-pane tab-anim">
      {activeProject ? renderDetailView(activeProject) : renderListView()}

      <ProjectFormDialog
        open={addOpen}
        editProject={null}
        nodes={nodes}
        lang={lang}
        onClose={() => setAddOpen(false)}
        onSaved={(created) => {
          setAddOpen(false);
          onToast(t('projectCreatedToast', { name: created.config.name || created.config.id }));
          setProjects((prev) => [created, ...prev.filter((p) => p.config.id !== created.config.id)]);
          setSelectedId(created.config.id);
          setDetail(created);
          void loadList(true);
        }}
      />

      <ProjectFormDialog
        open={editOpen}
        editProject={activeProject}
        nodes={nodes}
        lang={lang}
        onClose={() => setEditOpen(false)}
        onSaved={(updated) => {
          setEditOpen(false);
          onToast(t('projectUpdatedToast'));
          setDetail(updated);
          setProjects((prev) =>
            prev.map((p) => (p.config.id === updated.config.id ? updated : p))
          );
          void loadDetail(updated.config.id, true);
        }}
      />

      <AttachNodeDialog
        open={attachOpen}
        project={activeProject}
        nodes={nodes}
        lang={lang}
        onClose={() => setAttachOpen(false)}
        onAttached={(updated) => {
          setAttachOpen(false);
          onToast(t('projectAttachedToast'));
          if (updated?.config?.id) {
            setDetail(updated);
            void loadDetail(updated.config.id, true);
          } else if (activeProject) {
            void loadDetail(activeProject.config.id, false);
          }
          void loadList(true);
        }}
      />

      <CheckoutNodeDialog
        open={checkoutOpen}
        project={activeProject}
        nodes={nodes}
        lang={lang}
        onClose={() => setCheckoutOpen(false)}
        onCheckedOut={(nodeLabel) => {
          setCheckoutOpen(false);
          onToast(t('projectCheckedOutToast', { node: nodeLabel }));
          if (activeProject) void loadDetail(activeProject.config.id, false);
          void loadList(true);
        }}
      />

      <ProjectHistoryDiffDialog
        open={historyState.open}
        project={activeProject}
        mirror={activeProject?.mirror || null}
        initialTab={historyState.tab}
        initialRef={historyState.ref}
        initialFromRef={historyState.fromRef}
        initialToRef={historyState.toRef}
        lang={lang}
        onToast={onToast}
        onClose={() => setHistoryState((prev) => ({ ...prev, open: false }))}
      />

      <RemoveProjectDialog
        open={removeOpen}
        project={activeProject}
        lang={lang}
        onClose={() => setRemoveOpen(false)}
        onRemoved={(removedId) => {
          setRemoveOpen(false);
          onToast(t('projectRemovedToast'));
          setProjects((prev) => prev.filter((p) => p.config.id !== removedId));
          if (selectedId === removedId) {
            setSelectedId(null);
            setDetail(null);
          }
          void loadList(true);
        }}
      />
    </div>
  );
};
