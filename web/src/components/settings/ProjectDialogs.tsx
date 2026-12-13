import React, { useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  AttachProjectRequest,
  CheckoutProjectRequest,
  CreateProjectRequest,
  NodeInfo,
  ProjectAutoFastForward,
  ProjectConfig,
  ProjectDiffResult,
  ProjectLogEntry,
  ProjectRelayMode,
  ProjectStatus,
  ProjectSummary,
  ResolvedLang,
  UpdateProjectRequest,
} from '../../types';
import {
  attachProject,
  checkoutProject,
  createProject,
  deleteProject,
  fetchProjectDiff,
  fetchProjectLog,
  updateProject,
} from '../../lib/api';
import { translate } from '../../lib/i18n';
import {
  collectProjectRefs,
  effectiveAutoFastForward,
  effectiveRelayMode,
  formatProjectError,
  formatProjectTime,
  isValidProjectId,
  slugifyProjectId,
} from '../../lib/projects';

type TranslateFn = (k: string, vars?: Record<string, string | number>) => string;

interface DialogShellProps {
  open: boolean;
  size?: 'sm' | 'md' | 'wide';
  busy?: boolean;
  ariaLabelledBy?: string;
  onClose: () => void;
  children: React.ReactNode;
}

const ProjectDialogShell: React.FC<DialogShellProps> = ({
  open,
  size = 'md',
  busy = false,
  ariaLabelledBy,
  onClose,
  children,
}) => {
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        if (!busy) onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [open, busy, onClose]);

  if (!open || typeof document === 'undefined') return null;

  const sizeClass = size === 'sm' ? ' sm' : size === 'wide' ? ' wide' : '';
  return createPortal(
    <div
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby={ariaLabelledBy}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !busy) onClose();
      }}
    >
      <div className={`dlg${sizeClass}`}>{children}</div>
    </div>,
    document.body
  );
};

type AddProjectMode = 'local' | 'remote' | 'empty';

interface ProjectFormDialogProps {
  open: boolean;
  editProject?: ProjectSummary | null;
  nodes: NodeInfo[];
  lang: ResolvedLang;
  onClose: () => void;
  onSaved: (saved: ProjectSummary, isCreate: boolean) => void;
}

export const ProjectFormDialog: React.FC<ProjectFormDialogProps> = ({
  open,
  editProject,
  nodes,
  lang,
  onClose,
  onSaved,
}) => {
  const t: TranslateFn = (k, vars) => translate(lang, k, vars);
  const isEdit = Boolean(editProject);

  const [addMode, setAddMode] = useState<AddProjectMode>('local');
  const [name, setName] = useState('');
  const [id, setId] = useState('');
  const [idTouched, setIdTouched] = useState(false);
  const [description, setDescription] = useState('');
  const [defaultBranch, setDefaultBranch] = useState('');

  const [mountNodeId, setMountNodeId] = useState('local');
  const [mountWorkspaceId, setMountWorkspaceId] = useState('');
  const [mountPath, setMountPath] = useState('');

  const [upstreamUrl, setUpstreamUrl] = useState('');
  const [upstreamCredEnv, setUpstreamCredEnv] = useState('');
  const [upstreamMirrorFetch, setUpstreamMirrorFetch] = useState(true);
  const [upstreamIntervalMin, setUpstreamIntervalMin] = useState('5');

  const [relayMode, setRelayMode] = useState<ProjectRelayMode>('hub_mirror');
  const [relayUrl, setRelayUrl] = useState('');
  const [relayCredEnv, setRelayCredEnv] = useState('');
  const [refNamespace, setRefNamespace] = useState('refs/nodes');

  const [autoPush, setAutoPush] = useState(true);
  const [autoFetch, setAutoFetch] = useState(true);
  const [syncIntervalSec, setSyncIntervalSec] = useState('60');
  const [autoFF, setAutoFF] = useState<ProjectAutoFastForward>('clean_current');
  const [shadowWip, setShadowWip] = useState(false);

  const [err, setErr] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const wasOpenRef = useRef(false);
  const editProjectRef = useRef(editProject);
  editProjectRef.current = editProject;

  useEffect(() => {
    const justOpened = open && !wasOpenRef.current;
    wasOpenRef.current = open;
    if (!justOpened) return;

    const target = editProjectRef.current;
    setErr('');
    setSubmitting(false);
    if (target) {
      const cfg: ProjectConfig = target.config;
      setName(cfg.name || '');
      setId(cfg.id);
      setIdTouched(true);
      setDescription(cfg.description || '');
      setDefaultBranch(cfg.defaultBranch || '');
      setUpstreamUrl(cfg.upstream?.url || '');
      setUpstreamCredEnv(cfg.upstream?.credEnvVar || '');
      setUpstreamMirrorFetch(cfg.upstream?.mirrorFetch !== false);
      const upSec = cfg.upstream?.intervalSec && cfg.upstream.intervalSec > 0 ? cfg.upstream.intervalSec : 300;
      setUpstreamIntervalMin(String(Math.max(1, Math.round(upSec / 60))));
      setRelayMode(effectiveRelayMode(cfg.relay?.mode));
      setRelayUrl(cfg.relay?.url || '');
      setRelayCredEnv(cfg.relay?.credEnvVar || '');
      setRefNamespace(cfg.relay?.refNamespace || 'refs/nodes');
      setAutoPush(cfg.sync?.autoPush !== false);
      setAutoFetch(cfg.sync?.autoFetch !== false);
      setSyncIntervalSec(String(cfg.sync?.intervalSec && cfg.sync.intervalSec > 0 ? cfg.sync.intervalSec : 60));
      setAutoFF(effectiveAutoFastForward(cfg.sync?.autoFastForward));
      setShadowWip(Boolean(cfg.sync?.shadowWip));
    } else {
      setAddMode('local');
      setName('');
      setId('');
      setIdTouched(false);
      setDescription('');
      setDefaultBranch('');
      setMountNodeId('local');
      setMountWorkspaceId('');
      setMountPath('');
      setUpstreamUrl('');
      setUpstreamCredEnv('');
      setUpstreamMirrorFetch(true);
      setUpstreamIntervalMin('5');
      setRelayMode('hub_mirror');
      setRelayUrl('');
      setRelayCredEnv('');
      setRefNamespace('refs/nodes');
      setAutoPush(true);
      setAutoFetch(true);
      setSyncIntervalSec('60');
      setAutoFF('clean_current');
      setShadowWip(false);
    }
  }, [open]);

  const remoteNodes = useMemo(() => nodes.filter((n) => n.id !== 'local'), [nodes]);

  const selectedNode = useMemo(
    () => nodes.find((n) => n.id === mountNodeId) || null,
    [nodes, mountNodeId]
  );
  const nodeWorkspaces = selectedNode?.workspaces || [];

  const handleWorkspaceChange = (wsId: string) => {
    setMountWorkspaceId(wsId);
    if (!wsId) return;
    const ws = nodeWorkspaces.find((w) => w.id === wsId);
    if (!ws) return;
    setMountPath(ws.path || '');
    if (!name.trim() && ws.name) {
      setName(ws.name);
    }
    if (!idTouched && ws.name) {
      const slug = slugifyProjectId(ws.name);
      if (slug) setId(slug);
    }
    if (ws.defaultBranch) {
      setDefaultBranch(ws.defaultBranch);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr('');

    const cleanId = id.trim();
    if (!isEdit) {
      if (!cleanId) {
        setErr(t('projectIdRequired'));
        return;
      }
      if (!isValidProjectId(cleanId)) {
        setErr(t('projectErr_invalid_project_id'));
        return;
      }
      if (addMode === 'local' && !mountPath.trim() && !mountWorkspaceId) {
        setErr(t('projectPathRequired'));
        return;
      }
      if (addMode === 'remote' && !upstreamUrl.trim()) {
        setErr(t('projectUpstreamRequired'));
        return;
      }
    }

    if (relayMode === 'external' && !relayUrl.trim()) {
      setErr(t('projectRelayUrlRequired'));
      return;
    }

    const parsedSyncSec = Number.parseInt(syncIntervalSec.trim() || '60', 10);
    if (!Number.isFinite(parsedSyncSec) || parsedSyncSec <= 0) {
      setErr(t('projectIntervalInvalid'));
      return;
    }

    const parsedUpMin = Number.parseInt(upstreamIntervalMin.trim() || '5', 10);
    if (upstreamUrl.trim() && (!Number.isFinite(parsedUpMin) || parsedUpMin <= 0)) {
      setErr(t('projectIntervalInvalid'));
      return;
    }

    const relayPayload = {
      mode: relayMode,
      url: relayMode === 'external' ? relayUrl.trim() : '',
      refNamespace:
        relayMode === 'external'
          ? refNamespace.trim() || 'refs/nodes'
          : editProject?.config.relay?.refNamespace || 'refs/nodes',
      credEnvVar: relayMode === 'external' ? relayCredEnv.trim() : '',
    };

    const syncPayload = {
      autoPush,
      autoFetch,
      intervalSec: parsedSyncSec,
      shadowWip,
      autoFastForward: autoFF,
    };

    const hasUpstream = Boolean(upstreamUrl.trim());
    const upstreamPayload = hasUpstream
      ? {
          url: upstreamUrl.trim(),
          mirrorFetch: upstreamMirrorFetch,
          intervalSec: parsedUpMin * 60,
          credEnvVar: upstreamCredEnv.trim(),
        }
      : undefined;

    setSubmitting(true);
    try {
      if (isEdit && editProject) {
        const hadUpstream = Boolean(editProject.config.upstream?.url);
        const patch: UpdateProjectRequest = {
          name: name.trim(),
          description: description.trim(),
          defaultBranch: defaultBranch.trim(),
          relay: relayPayload,
          sync: syncPayload,
          ...(upstreamPayload
            ? { upstream: upstreamPayload }
            : hadUpstream
              ? { upstream: { url: '' }, clearUpstream: true }
              : {}),
        };
        const updated = await updateProject(editProject.config.id, patch);
        onSaved(updated, false);
      } else {
        const req: CreateProjectRequest = {
          id: cleanId,
          name: name.trim() || cleanId,
          description: description.trim(),
          defaultBranch: defaultBranch.trim() || undefined,
          relay: relayPayload,
          sync: syncPayload,
          ...(upstreamPayload ? { upstream: upstreamPayload } : {}),
          ...(addMode === 'local'
            ? {
                initialMount: {
                  nodeId: mountNodeId || 'local',
                  workspaceId: mountWorkspaceId || undefined,
                  path: mountPath.trim() || undefined,
                },
              }
            : {}),
        };
        const created = await createProject(req);
        onSaved(created, true);
      }
    } catch (error) {
      setErr(formatProjectError(error, t));
    } finally {
      setSubmitting(false);
    }
  };

  const modeHint =
    addMode === 'local'
      ? t('projectModeLocalHint')
      : addMode === 'remote'
        ? t('projectModeRemoteHint')
        : t('projectModeEmptyHint');

  const submitLabel = submitting
    ? t('saving')
    : isEdit
      ? t('projectSaveSubmit')
      : addMode === 'local'
        ? t('projectAttachSubmit')
        : t('projectCreateSubmit');

  return (
    <ProjectDialogShell
      open={open}
      size="wide"
      busy={submitting}
      ariaLabelledBy="projectFormDlgTitle"
      onClose={onClose}
    >
      <form className="prj-dlg-form" autoComplete="off" onSubmit={handleSubmit}>
        <div className="dlg-h dlg-h-col">
          <h3 id="projectFormDlgTitle">{isEdit ? t('projectEditTitle') : t('projectAdd')}</h3>
          <p>{isEdit ? editProject?.config.id : modeHint}</p>
        </div>

        <div className="dlg-b">
          {!isEdit && (
            <div className="prj-seg" role="tablist" aria-label={t('projectAdd')}>
              <button
                type="button"
                role="tab"
                aria-selected={addMode === 'local'}
                className={`mp${addMode === 'local' ? ' on' : ''}`}
                onClick={() => setAddMode('local')}
              >
                {t('projectModeLocal')}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={addMode === 'remote'}
                className={`mp${addMode === 'remote' ? ' on' : ''}`}
                onClick={() => setAddMode('remote')}
              >
                {t('projectModeRemote')}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={addMode === 'empty'}
                className={`mp${addMode === 'empty' ? ' on' : ''}`}
                onClick={() => setAddMode('empty')}
              >
                {t('projectModeEmpty')}
              </button>
            </div>
          )}

          <div className="two">
            <div className="fld">
              <label htmlFor="prjName">{t('projectNameLabel')}</label>
              <input
                id="prjName"
                placeholder={t('projectNamePh')}
                value={name}
                onChange={(e) => {
                  const v = e.target.value;
                  setName(v);
                  if (!isEdit && !idTouched) {
                    setId(slugifyProjectId(v));
                  }
                }}
              />
            </div>
            {!isEdit ? (
              <div className="fld">
                <label htmlFor="prjId">{t('projectIdLabel')}</label>
                <input
                  id="prjId"
                  className="mono"
                  placeholder={t('projectIdPh')}
                  spellCheck={false}
                  required
                  value={id}
                  onChange={(e) => {
                    setIdTouched(true);
                    setId(e.target.value);
                  }}
                />
              </div>
            ) : (
              <div className="fld">
                <label htmlFor="prjBranch">{t('projectDefaultBranchLabel')}</label>
                <input
                  id="prjBranch"
                  className="mono"
                  placeholder={t('projectDefaultBranchPh')}
                  spellCheck={false}
                  value={defaultBranch}
                  onChange={(e) => setDefaultBranch(e.target.value)}
                />
              </div>
            )}
          </div>
          {!isEdit && <div className="hint">{t('projectIdHint')}</div>}

          <div className="two">
            <div className="fld">
              <label htmlFor="prjDesc">{t('projectDescLabel')}</label>
              <input
                id="prjDesc"
                placeholder={t('projectDescPh')}
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </div>
            {!isEdit && (
              <div className="fld">
                <label htmlFor="prjBranch">{t('projectDefaultBranchLabel')}</label>
                <input
                  id="prjBranch"
                  className="mono"
                  placeholder={t('projectDefaultBranchPh')}
                  spellCheck={false}
                  value={defaultBranch}
                  onChange={(e) => setDefaultBranch(e.target.value)}
                />
              </div>
            )}
          </div>

          {!isEdit && addMode === 'local' && (
            <div className="prj-form-sec">
              <div className="prj-form-sec-hd">{t('projectModeLocal')}</div>
              <div className="two">
                <div className="fld">
                  <label htmlFor="prjMountNode">{t('projectTargetNodeLabel')}</label>
                  <select
                    id="prjMountNode"
                    value={mountNodeId}
                    onChange={(e) => {
                      setMountNodeId(e.target.value);
                      setMountWorkspaceId('');
                    }}
                  >
                    <option value="local">{t('projectLocalHostOption')}</option>
                    {remoteNodes.map((n) => (
                      <option key={n.id} value={n.id}>
                        {`${n.name || n.id} (${n.connected ? t('online') : t('offline')})`}
                      </option>
                    ))}
                  </select>
                </div>
                {nodeWorkspaces.length > 0 && (
                  <div className="fld">
                    <label htmlFor="prjMountWs">{t('projectWorkspaceLabel')}</label>
                    <select
                      id="prjMountWs"
                      value={mountWorkspaceId}
                      onChange={(e) => handleWorkspaceChange(e.target.value)}
                    >
                      <option value="">{t('projectWorkspaceCustom')}</option>
                      {nodeWorkspaces.map((ws) => (
                        <option key={ws.id || ws.path} value={ws.id}>
                          {ws.name ? `${ws.name} — ${ws.path}` : ws.path}
                        </option>
                      ))}
                    </select>
                  </div>
                )}
              </div>
              <div className="fld">
                <label htmlFor="prjMountPath">{t('projectLocalPathLabel')}</label>
                <input
                  id="prjMountPath"
                  className="mono"
                  placeholder={t('projectLocalPathPh')}
                  spellCheck={false}
                  value={mountPath}
                  onChange={(e) => {
                    setMountPath(e.target.value);
                    if (mountWorkspaceId) setMountWorkspaceId('');
                  }}
                />
              </div>
            </div>
          )}

          <div className="prj-form-sec">
            <div className="prj-form-sec-hd">{t('projectUpstreamSection')}</div>
            <div className="fld">
              <label htmlFor="prjUpstreamUrl">{t('projectUpstreamUrlLabel')}</label>
              <input
                id="prjUpstreamUrl"
                className="mono"
                placeholder={t('projectUpstreamUrlPh')}
                spellCheck={false}
                required={!isEdit && addMode === 'remote'}
                value={upstreamUrl}
                onChange={(e) => {
                  const v = e.target.value;
                  setUpstreamUrl(v);
                  if (!isEdit && addMode === 'remote' && !idTouched && !name.trim()) {
                    const lastSeg = v.trim().replace(/\/+$/, '').split(/[/:]/).pop() || '';
                    const slug = slugifyProjectId(lastSeg);
                    if (slug) setId(slug);
                  }
                }}
              />
            </div>
            <div className="hint">{t('projectUpstreamUrlHint')}</div>
            {(upstreamUrl.trim() || (!isEdit && addMode === 'remote')) && (
              <>
                <div className="two">
                  <div className="fld">
                    <label htmlFor="prjUpstreamCred">{t('projectUpstreamCredEnvLabel')}</label>
                    <input
                      id="prjUpstreamCred"
                      className="mono"
                      placeholder={t('projectUpstreamCredEnvPh')}
                      spellCheck={false}
                      value={upstreamCredEnv}
                      onChange={(e) => setUpstreamCredEnv(e.target.value)}
                    />
                  </div>
                  <div className="fld">
                    <label htmlFor="prjUpstreamInt">{t('projectUpstreamIntervalLabel')}</label>
                    <input
                      id="prjUpstreamInt"
                      className="mono"
                      type="number"
                      min={1}
                      step={1}
                      placeholder={t('projectUpstreamIntervalPh')}
                      value={upstreamIntervalMin}
                      onChange={(e) => setUpstreamIntervalMin(e.target.value)}
                    />
                  </div>
                </div>
                <div className="hint">{t('projectCredEnvHint')}</div>
                <div className="prj-sw-row">
                  <span>{t('projectUpstreamMirrorToggle')}</span>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={upstreamMirrorFetch}
                    aria-label={t('projectUpstreamMirrorToggle')}
                    className={`sw${upstreamMirrorFetch ? ' on' : ''}`}
                    onClick={() => setUpstreamMirrorFetch((v) => !v)}
                  />
                </div>
              </>
            )}
          </div>

          <div className="prj-form-sec">
            <div className="prj-form-sec-hd">{t('projectRelaySection')}</div>
            <div className="fld">
              <label htmlFor="prjRelayMode">{t('projectRelayModeLabel')}</label>
              <select
                id="prjRelayMode"
                value={relayMode}
                onChange={(e) => setRelayMode(effectiveRelayMode(e.target.value))}
              >
                <option value="hub_mirror">{t('projectRelay_hub_mirror')}</option>
                <option value="external">{t('projectRelay_external')}</option>
              </select>
            </div>
            <div className="hint">
              {relayMode === 'external' ? t('projectRelayExternalHint') : t('projectRelayHubHint')}
            </div>

            {relayMode === 'external' && (
              <>
                <div className="fld">
                  <label htmlFor="prjRelayUrl">{t('projectRelayUrlLabel')}</label>
                  <input
                    id="prjRelayUrl"
                    className="mono"
                    placeholder={t('projectRelayUrlPh')}
                    spellCheck={false}
                    required
                    value={relayUrl}
                    onChange={(e) => setRelayUrl(e.target.value)}
                  />
                </div>
                <div className="two">
                  <div className="fld">
                    <label htmlFor="prjRelayCred">{t('projectRelayCredEnvLabel')}</label>
                    <input
                      id="prjRelayCred"
                      className="mono"
                      placeholder={t('projectRelayCredEnvPh')}
                      spellCheck={false}
                      value={relayCredEnv}
                      onChange={(e) => setRelayCredEnv(e.target.value)}
                    />
                  </div>
                  <div className="fld">
                    <label htmlFor="prjRefNs">{t('projectRefNamespaceLabel')}</label>
                    <input
                      id="prjRefNs"
                      className="mono"
                      placeholder={t('projectRefNamespacePh')}
                      spellCheck={false}
                      value={refNamespace}
                      onChange={(e) => setRefNamespace(e.target.value)}
                    />
                  </div>
                </div>
                <div className="hint">{t('projectRefNamespaceHint')}</div>
              </>
            )}
          </div>

          <div className="prj-form-sec">
            <div className="prj-form-sec-hd">{t('projectSyncSection')}</div>
            <div className="prj-sw-row">
              <span>{t('projectAutoPushToggle')}</span>
              <button
                type="button"
                role="switch"
                aria-checked={autoPush}
                aria-label={t('projectAutoPushToggle')}
                className={`sw${autoPush ? ' on' : ''}`}
                onClick={() => setAutoPush((v) => !v)}
              />
            </div>
            <div className="prj-sw-row">
              <span>{t('projectAutoFetchToggle')}</span>
              <button
                type="button"
                role="switch"
                aria-checked={autoFetch}
                aria-label={t('projectAutoFetchToggle')}
                className={`sw${autoFetch ? ' on' : ''}`}
                onClick={() => setAutoFetch((v) => !v)}
              />
            </div>
            <div className="two">
              <div className="fld">
                <label htmlFor="prjSyncInterval">{t('projectSyncIntervalLabel')}</label>
                <input
                  id="prjSyncInterval"
                  className="mono"
                  type="number"
                  min={5}
                  step={1}
                  placeholder={t('projectSyncIntervalPh')}
                  value={syncIntervalSec}
                  onChange={(e) => setSyncIntervalSec(e.target.value)}
                />
              </div>
              <div className="fld">
                <label htmlFor="prjAutoFF">{t('projectAutoFFLabel')}</label>
                <select
                  id="prjAutoFF"
                  value={autoFF}
                  onChange={(e) => setAutoFF(effectiveAutoFastForward(e.target.value))}
                >
                  <option value="off">{t('projectAutoFF_off')}</option>
                  <option value="non_current">{t('projectAutoFF_non_current')}</option>
                  <option value="clean_current">{t('projectAutoFF_clean_current')}</option>
                </select>
              </div>
            </div>
            <div className="hint">{t('projectAutoFFHint')}</div>
            <div className="prj-sw-row">
              <div className="prj-sw-main">
                <span>{t('projectShadowWipToggle')}</span>
                <small>{t('projectShadowWipHint')}</small>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={shadowWip}
                aria-label={t('projectShadowWipToggle')}
                className={`sw${shadowWip ? ' on' : ''}`}
                onClick={() => setShadowWip((v) => !v)}
              />
            </div>
          </div>

          {err && <div className="msg-err">{err}</div>}
        </div>

        <div className="dlg-f">
          <button type="button" className="btn" disabled={submitting} onClick={onClose}>
            {t('cancel')}
          </button>
          <button type="submit" className="btn go" disabled={submitting}>
            {submitLabel}
          </button>
        </div>
      </form>
    </ProjectDialogShell>
  );
};

interface AttachNodeDialogProps {
  open: boolean;
  project: ProjectSummary | null;
  nodes: NodeInfo[];
  lang: ResolvedLang;
  onClose: () => void;
  onAttached: (updated: ProjectSummary) => void;
}

export const AttachNodeDialog: React.FC<AttachNodeDialogProps> = ({
  open,
  project,
  nodes,
  lang,
  onClose,
  onAttached,
}) => {
  const t: TranslateFn = (k, vars) => translate(lang, k, vars);
  const [nodeId, setNodeId] = useState('local');
  const [workspaceId, setWorkspaceId] = useState('');
  const [path, setPath] = useState('');
  const [syncEnabled, setSyncEnabled] = useState(true);
  const [err, setErr] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const wasOpenRef = useRef(false);

  useEffect(() => {
    const justOpened = open && !wasOpenRef.current;
    wasOpenRef.current = open;
    if (!justOpened) return;
    setNodeId('local');
    setWorkspaceId('');
    setPath('');
    setSyncEnabled(true);
    setErr('');
    setSubmitting(false);
  }, [open]);

  const remoteNodes = useMemo(() => nodes.filter((n) => n.id !== 'local'), [nodes]);

  const selectedNode = useMemo(
    () => nodes.find((n) => n.id === nodeId) || null,
    [nodes, nodeId]
  );
  const nodeWorkspaces = selectedNode?.workspaces || [];

  if (!project) return null;
  const projectName = project.config.name || project.config.id;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr('');
    if (!path.trim() && !workspaceId) {
      setErr(t('projectPathRequired'));
      return;
    }
    setSubmitting(true);
    try {
      const req: AttachProjectRequest = {
        nodeId: nodeId || 'local',
        workspaceId: workspaceId || undefined,
        path: path.trim() || undefined,
        syncEnabled,
      };
      const updated = await attachProject(project.config.id, req);
      onAttached(updated);
    } catch (error) {
      setErr(formatProjectError(error, t));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <ProjectDialogShell
      open={open}
      size="md"
      busy={submitting}
      ariaLabelledBy="projectAttachDlgTitle"
      onClose={onClose}
    >
      <form className="prj-dlg-form" autoComplete="off" onSubmit={handleSubmit}>
        <div className="dlg-h dlg-h-col">
          <h3 id="projectAttachDlgTitle">{t('projectAttachNode')}</h3>
          <p>{t('projectAttachDesc', { name: projectName })}</p>
        </div>

        <div className="dlg-b">
          <div className="fld">
            <label htmlFor="prjAttachNode">{t('projectTargetNodeLabel')}</label>
            <select
              id="prjAttachNode"
              value={nodeId}
              onChange={(e) => {
                setNodeId(e.target.value);
                setWorkspaceId('');
              }}
            >
              <option value="local">{t('projectLocalHostOption')}</option>
              {remoteNodes.map((n) => (
                <option key={n.id} value={n.id}>
                  {`${n.name || n.id} (${n.connected ? t('online') : t('offline')})`}
                </option>
              ))}
            </select>
          </div>

          {nodeWorkspaces.length > 0 && (
            <div className="fld">
              <label htmlFor="prjAttachWs">{t('projectWorkspaceLabel')}</label>
              <select
                id="prjAttachWs"
                value={workspaceId}
                onChange={(e) => {
                  const val = e.target.value;
                  setWorkspaceId(val);
                  const ws = nodeWorkspaces.find((w) => w.id === val);
                  if (ws?.path) setPath(ws.path);
                }}
              >
                <option value="">{t('projectWorkspaceCustom')}</option>
                {nodeWorkspaces.map((ws) => (
                  <option key={ws.id || ws.path} value={ws.id}>
                    {ws.name ? `${ws.name} — ${ws.path}` : ws.path}
                  </option>
                ))}
              </select>
            </div>
          )}

          <div className="fld">
            <label htmlFor="prjAttachPath">{t('projectLocalPathLabel')}</label>
            <input
              id="prjAttachPath"
              className="mono"
              placeholder={t('projectLocalPathPh')}
              spellCheck={false}
              required={!workspaceId}
              value={path}
              onChange={(e) => {
                setPath(e.target.value);
                if (workspaceId) setWorkspaceId('');
              }}
            />
          </div>

          <div className="prj-sw-row">
            <span>{t('projectAttachSyncEnabled')}</span>
            <button
              type="button"
              role="switch"
              aria-checked={syncEnabled}
              aria-label={t('projectAttachSyncEnabled')}
              className={`sw${syncEnabled ? ' on' : ''}`}
              onClick={() => setSyncEnabled((v) => !v)}
            />
          </div>

          {err && <div className="msg-err">{err}</div>}
        </div>

        <div className="dlg-f">
          <button type="button" className="btn" disabled={submitting} onClick={onClose}>
            {t('cancel')}
          </button>
          <button type="submit" className="btn go" disabled={submitting}>
            {submitting ? t('projectAttaching') : t('projectAttachBtn')}
          </button>
        </div>
      </form>
    </ProjectDialogShell>
  );
};

interface CheckoutNodeDialogProps {
  open: boolean;
  project: ProjectSummary | null;
  nodes: NodeInfo[];
  lang: ResolvedLang;
  onClose: () => void;
  onCheckedOut: (nodeLabel: string) => void;
}

export const CheckoutNodeDialog: React.FC<CheckoutNodeDialogProps> = ({
  open,
  project,
  nodes,
  lang,
  onClose,
  onCheckedOut,
}) => {
  const t: TranslateFn = (k, vars) => translate(lang, k, vars);
  const [nodeId, setNodeId] = useState('local');
  const [targetDir, setTargetDir] = useState('');
  const [fromRef, setFromRef] = useState('');
  const [branch, setBranch] = useState('');
  const [allowUpstream, setAllowUpstream] = useState(true);
  const [registerWorkspace, setRegisterWorkspace] = useState(true);
  const [err, setErr] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const refs = useMemo(() => collectProjectRefs(project?.mirror), [project?.mirror]);
  const remoteNodes = useMemo(() => nodes.filter((n) => n.id !== 'local'), [nodes]);
  const wasOpenRef = useRef(false);
  const nodesRef = useRef(remoteNodes);
  nodesRef.current = remoteNodes;
  const hasUpstreamRef = useRef(Boolean(project?.config.upstream?.url));
  hasUpstreamRef.current = Boolean(project?.config.upstream?.url);

  useEffect(() => {
    const justOpened = open && !wasOpenRef.current;
    wasOpenRef.current = open;
    if (!justOpened) return;
    const firstOnlineNode = nodesRef.current.find((n) => n.connected);
    setNodeId(firstOnlineNode ? firstOnlineNode.id : 'local');
    setTargetDir('');
    setFromRef('');
    setBranch('');
    setAllowUpstream(hasUpstreamRef.current);
    setRegisterWorkspace(true);
    setErr('');
    setSubmitting(false);
  }, [open]);

  if (!project) return null;
  const projectName = project.config.name || project.config.id;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr('');
    if (!targetDir.trim()) {
      setErr(t('projectPathRequired'));
      return;
    }
    setSubmitting(true);
    try {
      const req: CheckoutProjectRequest = {
        nodeId: nodeId || 'local',
        targetDir: targetDir.trim(),
        workspaceName: project.config.name || project.config.id,
        fromRef: fromRef.trim() || undefined,
        branch: branch.trim() || undefined,
        allowUpstream,
        registerWorkspace,
      };
      await checkoutProject(project.config.id, req);
      const targetNode = nodes.find((n) => n.id === nodeId);
      const label = nodeId === 'local' ? t('projectLocalHostOption') : targetNode?.name || nodeId;
      onCheckedOut(label);
    } catch (error) {
      setErr(formatProjectError(error, t));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <ProjectDialogShell
      open={open}
      size="md"
      busy={submitting}
      ariaLabelledBy="projectCheckoutDlgTitle"
      onClose={onClose}
    >
      <form className="prj-dlg-form" autoComplete="off" onSubmit={handleSubmit}>
        <div className="dlg-h dlg-h-col">
          <h3 id="projectCheckoutDlgTitle">{t('projectCheckoutNode')}</h3>
          <p>{t('projectCheckoutDesc', { name: projectName })}</p>
        </div>

        <div className="dlg-b">
          <div className="fld">
            <label htmlFor="prjCoNode">{t('projectTargetNodeLabel')}</label>
            <select
              id="prjCoNode"
              value={nodeId}
              onChange={(e) => setNodeId(e.target.value)}
            >
              <option value="local">{t('projectLocalHostOption')}</option>
              {remoteNodes.map((n) => (
                <option key={n.id} value={n.id}>
                  {`${n.name || n.id} (${n.connected ? t('online') : t('offline')})`}
                </option>
              ))}
            </select>
          </div>

          <div className="fld">
            <label htmlFor="prjCoDir">{t('projectCheckoutTargetPathLabel')}</label>
            <input
              id="prjCoDir"
              className="mono"
              placeholder={t('projectCheckoutTargetPathPh')}
              spellCheck={false}
              required
              value={targetDir}
              onChange={(e) => setTargetDir(e.target.value)}
            />
          </div>

          <div className="two">
            <div className="fld">
              <label htmlFor="prjCoRef">{t('projectCheckoutRefLabel')}</label>
              <input
                id="prjCoRef"
                className="mono"
                list="prjCoRefsList"
                placeholder={t('projectCheckoutRefPh')}
                spellCheck={false}
                value={fromRef}
                onChange={(e) => setFromRef(e.target.value)}
              />
              <datalist id="prjCoRefsList">
                {refs.map((r) => (
                  <option key={r.fullRef} value={r.fullRef} label={r.label} />
                ))}
              </datalist>
            </div>
            <div className="fld">
              <label htmlFor="prjCoBranch">{t('projectCheckoutBranchLabel')}</label>
              <input
                id="prjCoBranch"
                className="mono"
                placeholder={t('projectCheckoutBranchPh')}
                spellCheck={false}
                value={branch}
                onChange={(e) => setBranch(e.target.value)}
              />
            </div>
          </div>

          <div className="prj-sw-row">
            <span>{t('projectCheckoutAllowUpstream')}</span>
            <button
              type="button"
              role="switch"
              aria-checked={allowUpstream}
              aria-label={t('projectCheckoutAllowUpstream')}
              className={`sw${allowUpstream ? ' on' : ''}`}
              onClick={() => setAllowUpstream((v) => !v)}
            />
          </div>

          <div className="prj-sw-row">
            <span>{t('projectCheckoutRegisterWorkspace')}</span>
            <button
              type="button"
              role="switch"
              aria-checked={registerWorkspace}
              aria-label={t('projectCheckoutRegisterWorkspace')}
              className={`sw${registerWorkspace ? ' on' : ''}`}
              onClick={() => setRegisterWorkspace((v) => !v)}
            />
          </div>

          {err && <div className="msg-err">{err}</div>}
        </div>

        <div className="dlg-f">
          <button type="button" className="btn" disabled={submitting} onClick={onClose}>
            {t('cancel')}
          </button>
          <button type="submit" className="btn go" disabled={submitting}>
            {submitting ? t('projectCheckingOut') : t('projectCheckoutBtn')}
          </button>
        </div>
      </form>
    </ProjectDialogShell>
  );
};

interface ProjectHistoryDiffDialogProps {
  open: boolean;
  project: ProjectSummary | null;
  mirror: ProjectStatus | null;
  initialTab?: 'history' | 'diff';
  initialRef?: string;
  initialFromRef?: string;
  initialToRef?: string;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onClose: () => void;
}

export const ProjectHistoryDiffDialog: React.FC<ProjectHistoryDiffDialogProps> = ({
  open,
  project,
  mirror,
  initialTab = 'history',
  initialRef = '',
  initialFromRef = '',
  initialToRef = '',
  lang,
  onToast,
  onClose,
}) => {
  const t: TranslateFn = (k, vars) => translate(lang, k, vars);
  const refs = useMemo(() => collectProjectRefs(mirror), [mirror]);

  const [tab, setTab] = useState<'history' | 'diff'>(initialTab);
  const [selectedRef, setSelectedRef] = useState('');
  const [commits, setCommits] = useState<ProjectLogEntry[]>([]);
  const [logLoading, setLogLoading] = useState(false);
  const [logErr, setLogErr] = useState('');

  const [fromRef, setFromRef] = useState('');
  const [toRef, setToRef] = useState('');
  const [diffResult, setDiffResult] = useState<ProjectDiffResult | null>(null);
  const [diffLoading, setDiffLoading] = useState(false);
  const [diffErr, setDiffErr] = useState('');
  const wasOpenRef = useRef(false);
  const refsRef = useRef(refs);
  refsRef.current = refs;

  useEffect(() => {
    const justOpened = open && !wasOpenRef.current;
    wasOpenRef.current = open;
    if (!justOpened) return;
    const curRefs = refsRef.current;
    setTab(initialTab);
    const defaultRef =
      (initialRef && curRefs.some((r) => r.fullRef === initialRef) ? initialRef : '') ||
      curRefs[0]?.fullRef ||
      '';
    setSelectedRef(defaultRef);

    const defFrom =
      (initialFromRef && curRefs.some((r) => r.fullRef === initialFromRef) ? initialFromRef : '') ||
      curRefs[0]?.fullRef ||
      '';
    const defTo =
      (initialToRef && curRefs.some((r) => r.fullRef === initialToRef) ? initialToRef : '') ||
      curRefs.find((r) => r.fullRef !== defFrom)?.fullRef ||
      defFrom;
    setFromRef(defFrom);
    setToRef(defTo);
    setLogErr('');
    setDiffErr('');
    setDiffResult(null);
  }, [open, initialTab, initialRef, initialFromRef, initialToRef]);

  useEffect(() => {
    if (!open || !project || tab !== 'history' || !selectedRef) {
      if (!selectedRef) setCommits([]);
      return;
    }
    let cancelled = false;
    setLogLoading(true);
    setLogErr('');
    void fetchProjectLog(project.config.id, selectedRef, 30)
      .then((res) => {
        if (!cancelled) setCommits(res.commits || []);
      })
      .catch((error) => {
        if (!cancelled) {
          setCommits([]);
          setLogErr(formatProjectError(error, t));
        }
      })
      .finally(() => {
        if (!cancelled) setLogLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, project?.config.id, tab, selectedRef]);

  useEffect(() => {
    if (!open || !project || tab !== 'diff' || !fromRef || !toRef) {
      if (!fromRef || !toRef) setDiffResult(null);
      return;
    }
    if (fromRef === toRef) {
      setDiffErr('');
      setDiffLoading(false);
      setDiffResult({
        projectId: project.config.id,
        fromRef,
        toRef,
        files: [],
        patch: '',
        truncated: false,
      });
      return;
    }
    let cancelled = false;
    setDiffLoading(true);
    setDiffErr('');
    void fetchProjectDiff(project.config.id, fromRef, toRef)
      .then((res) => {
        if (!cancelled) setDiffResult(res);
      })
      .catch((error) => {
        if (!cancelled) {
          setDiffResult(null);
          setDiffErr(formatProjectError(error, t));
        }
      })
      .finally(() => {
        if (!cancelled) setDiffLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, project?.config.id, tab, fromRef, toRef]);

  const copyText = (text: string, toastKey: string) => {
    if (!navigator.clipboard?.writeText) {
      onToast(t('copyFailed'));
      return;
    }
    void navigator.clipboard
      .writeText(text)
      .then(() => onToast(t(toastKey)))
      .catch(() => onToast(t('copyFailed')));
  };

  if (!project) return null;
  const projectName = project.config.name || project.config.id;
  const patchLines = diffResult?.patch ? diffResult.patch.split('\n') : [];

  return (
    <ProjectDialogShell
      open={open}
      size="wide"
      ariaLabelledBy="projectInspectDlgTitle"
      onClose={onClose}
    >
      <div className="dlg-h">
        <div className="flex-1">
          <h3 id="projectInspectDlgTitle">{t('projectInspectHistory')}</h3>
          <p>{projectName}</p>
        </div>
        <div className="prj-seg" role="tablist" aria-label={t('projectInspectHistory')}>
          <button
            type="button"
            role="tab"
            aria-selected={tab === 'history'}
            className={`mp${tab === 'history' ? ' on' : ''}`}
            onClick={() => setTab('history')}
          >
            {t('projectHistoryTitle')}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === 'diff'}
            className={`mp${tab === 'diff' ? ' on' : ''}`}
            onClick={() => setTab('diff')}
          >
            {t('projectDiffTitle')}
          </button>
        </div>
      </div>

      <div className="dlg-b">
        {refs.length === 0 ? (
          <div className="set-card-desc">{t('projectBranchesEmpty')}</div>
        ) : tab === 'history' ? (
          <>
            <div className="prj-ref-bar">
              <div className="fld flex-1">
                <label htmlFor="prjHistRef">{t('projectHistoryRefLabel')}</label>
                <select
                  id="prjHistRef"
                  value={selectedRef}
                  onChange={(e) => setSelectedRef(e.target.value)}
                >
                  {refs.map((r) => (
                    <option key={r.fullRef} value={r.fullRef}>
                      {`${r.label} (${r.shortSha})`}
                    </option>
                  ))}
                </select>
              </div>
              <button
                type="button"
                className="mp prj-ref-copy-btn"
                disabled={!selectedRef}
                onClick={() => copyText(selectedRef, 'projectRefCopied')}
              >
                {t('projectCopyRef')}
              </button>
            </div>

            {logErr && <div className="msg-err">{logErr}</div>}

            {logLoading ? (
              <div className="set-card-desc">{t('loading')}</div>
            ) : commits.length === 0 ? (
              <div className="set-card-desc">{t('projectHistoryEmpty')}</div>
            ) : (
              <>
                <div className="prj-meta-sub">{t('projectHistoryLimitLabel', { n: commits.length })}</div>
                <div className="prj-commit-list">
                  {commits.map((c) => (
                    <div key={c.sha} className="prj-commit-row">
                      <div className="prj-commit-main">
                        <div className="prj-commit-subj">{c.subject}</div>
                        <div className="prj-commit-meta">
                          <span>{c.author}</span>
                          <span>{formatProjectTime(c.date, lang)}</span>
                        </div>
                      </div>
                      <button
                        type="button"
                        className="prj-sha-btn"
                        title={t('projectCopySha')}
                        onClick={() => copyText(c.sha, 'projectShaCopied')}
                      >
                        {c.shortSha}
                      </button>
                    </div>
                  ))}
                </div>
              </>
            )}
          </>
        ) : (
          <>
            <div className="two">
              <div className="fld">
                <label htmlFor="prjDiffFrom">{t('projectDiffFromLabel')}</label>
                <select
                  id="prjDiffFrom"
                  value={fromRef}
                  onChange={(e) => setFromRef(e.target.value)}
                >
                  {refs.map((r) => (
                    <option key={r.fullRef} value={r.fullRef}>
                      {`${r.label} (${r.shortSha})`}
                    </option>
                  ))}
                </select>
              </div>
              <div className="fld">
                <label htmlFor="prjDiffTo">{t('projectDiffToLabel')}</label>
                <select
                  id="prjDiffTo"
                  value={toRef}
                  onChange={(e) => setToRef(e.target.value)}
                >
                  {refs.map((r) => (
                    <option key={r.fullRef} value={r.fullRef}>
                      {`${r.label} (${r.shortSha})`}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            {diffErr && <div className="msg-err">{diffErr}</div>}

            {diffLoading ? (
              <div className="set-card-desc">{t('loading')}</div>
            ) : !diffResult || (diffResult.files.length === 0 && !diffResult.patch) ? (
              <div className="set-card-desc">{t('projectDiffEmpty')}</div>
            ) : (
              <div className="prj-diff-wrap">
                <div className="prj-meta-sub">
                  {t('projectDiffFilesChanged', { n: diffResult.files.length })}
                </div>
                {diffResult.truncated && (
                  <div className="prj-warn-banner">{t('projectDiffTruncated')}</div>
                )}
                {diffResult.files.length > 0 && (
                  <div className="stage-diff-files prj-diff-files">
                    {diffResult.files.map((f) => (
                      <div key={f.path} className="stage-diff-file">
                        <span className="stage-diff-st">{(f.status || 'M').slice(0, 1)}</span>
                        <span className="stage-diff-path" title={f.path}>
                          {f.path}
                        </span>
                        <span className="stage-diff-stat">
                          {`+${f.additions ?? 0} -${f.deletions ?? 0}`}
                        </span>
                      </div>
                    ))}
                  </div>
                )}
                {diffResult.patch && (
                  <pre className="prj-diff-patch">
                    {patchLines.map((line, idx) => {
                      const cls =
                        line.startsWith('+++') || line.startsWith('---')
                          ? 'prj-diff-meta'
                          : line.startsWith('@@')
                            ? 'prj-diff-hunk'
                            : line.startsWith('+')
                              ? 'prj-diff-add'
                              : line.startsWith('-')
                                ? 'prj-diff-del'
                                : '';
                      return (
                        <span key={idx} className={`prj-diff-line${cls ? ` ${cls}` : ''}`}>
                          {line}
                          {'\n'}
                        </span>
                      );
                    })}
                  </pre>
                )}
              </div>
            )}
          </>
        )}
      </div>

      <div className="dlg-f">
        <button type="button" className="btn" onClick={onClose}>
          {t('close')}
        </button>
      </div>
    </ProjectDialogShell>
  );
};

interface RemoveProjectDialogProps {
  open: boolean;
  project: ProjectSummary | null;
  lang: ResolvedLang;
  onClose: () => void;
  onRemoved: (projectId: string) => void;
}

export const RemoveProjectDialog: React.FC<RemoveProjectDialogProps> = ({
  open,
  project,
  lang,
  onClose,
  onRemoved,
}) => {
  const t: TranslateFn = (k, vars) => translate(lang, k, vars);
  const [deleteMirror, setDeleteMirror] = useState(false);
  const [err, setErr] = useState('');
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (!open) return;
    setDeleteMirror(false);
    setErr('');
    setSubmitting(false);
  }, [open, project?.config.id]);

  if (!project) return null;
  const projectName = project.config.name || project.config.id;
  const isHubMirror = effectiveRelayMode(project.config.relay?.mode) === 'hub_mirror';

  const handleConfirm = async () => {
    setErr('');
    setSubmitting(true);
    try {
      await deleteProject(project.config.id, { deleteMirror: isHubMirror && deleteMirror });
      onRemoved(project.config.id);
    } catch (error) {
      setErr(formatProjectError(error, t));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <ProjectDialogShell
      open={open}
      size="sm"
      busy={submitting}
      ariaLabelledBy="projectRemoveDlgTitle"
      onClose={onClose}
    >
      <div className="dlg-h dlg-h-col">
        <h3 id="projectRemoveDlgTitle">{t('projectRemoveTitle', { name: projectName })}</h3>
      </div>
      <div className="dlg-b">
        <p>{t('projectRemoveDesc')}</p>
        {isHubMirror && (
          <label className="perm">
            <input
              type="checkbox"
              checked={deleteMirror}
              onChange={(e) => setDeleteMirror(e.target.checked)}
            />
            <span>{t('projectRemoveDeleteMirror')}</span>
          </label>
        )}
        {err && <div className="msg-err">{err}</div>}
      </div>
      <div className="dlg-f">
        <button type="button" className="btn" disabled={submitting} onClick={onClose}>
          {t('cancel')}
        </button>
        <button
          type="button"
          className="btn bad"
          disabled={submitting}
          onClick={() => void handleConfirm()}
        >
          {submitting ? t('projectRemoving') : t('removeBtn')}
        </button>
      </div>
    </ProjectDialogShell>
  );
};
