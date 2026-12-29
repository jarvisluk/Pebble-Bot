import type {
  NodeAuthorizedWorkspace,
  NodeWorkspace,
  PendingApproval,
  PermissionOption,
} from '../types';

export interface WorkspaceAuthDetails {
  deviceId: string;
  deviceName: string;
  path: string;
  taskTitle: string;
  taskSummary: string;
}

export function parseApprovalRawInput(
  rawInput?: Record<string, unknown> | string,
): Record<string, unknown> | null {
  if (!rawInput) return null;
  if (typeof rawInput === 'string') {
    const trimmed = rawInput.trim();
    if (!trimmed) return null;
    try {
      const parsed: unknown = JSON.parse(trimmed);
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        return parsed as Record<string, unknown>;
      }
    } catch {
      return null;
    }
    return null;
  }
  if (typeof rawInput === 'object' && !Array.isArray(rawInput)) {
    return rawInput;
  }
  return null;
}

export function hasApprovalRawInput(rawInput?: Record<string, unknown> | string): boolean {
  if (!rawInput) return false;
  if (typeof rawInput === 'string') return rawInput.trim().length > 0;
  return typeof rawInput === 'object' && !Array.isArray(rawInput) && Object.keys(rawInput).length > 0;
}

export function formatApprovalRawInput(rawInput?: Record<string, unknown> | string): string {
  if (!rawInput) return '';
  const parsed = parseApprovalRawInput(rawInput);
  if (parsed) return JSON.stringify(parsed, null, 2);
  return typeof rawInput === 'string' ? rawInput : JSON.stringify(rawInput, null, 2);
}

function readStr(obj: Record<string, unknown> | null, key: string): string {
  if (!obj) return '';
  const val = obj[key];
  return typeof val === 'string' ? val.trim() : '';
}

export function extractWorkspaceAuthDetails(approval: PendingApproval): WorkspaceAuthDetails | null {
  if (approval.kind !== 'workspace_auth') return null;
  const obj = parseApprovalRawInput(approval.rawInput);
  const deviceId = readStr(obj, 'deviceId') || (approval.deviceId || '').trim();
  const deviceName = readStr(obj, 'deviceName') || deviceId;
  const path = readStr(obj, 'path');
  const taskTitle = readStr(obj, 'taskTitle') || (approval.taskTitle || '').trim();
  const taskSummary = readStr(obj, 'taskSummary');
  return { deviceId, deviceName, path, taskTitle, taskSummary };
}

export interface ResolvedApprovalActions {
  allowOnceLabel: string;
  allowAlwaysLabel: string;
  rejectLabel: string;
  allowOnceOpt?: PermissionOption;
  allowAlwaysOpt?: PermissionOption;
  rejectOpt?: PermissionOption;
  showAllowAlways: boolean;
}

export function resolveApprovalActions(
  approval: Pick<PendingApproval, 'kind' | 'options'>,
  t: (key: string, vars?: Record<string, string | number>) => string,
): ResolvedApprovalActions {
  const opts = approval.options || [];
  const allowOnceOpt = opts.find((o) => o.kind === 'allow_once');
  const allowAlwaysOpt = opts.find((o) => o.kind === 'allow_always');
  const rejectOpt = opts.find((o) => o.kind === 'reject');
  const showAllowAlways = Boolean(
    allowAlwaysOpt || (approval.kind === 'workspace_auth' && opts.length === 0),
  );

  if (approval.kind === 'workspace_auth') {
    return {
      allowOnceLabel: t('approvalWorkspaceAllowOnce'),
      allowAlwaysLabel: t('approvalWorkspaceAllowAlways'),
      rejectLabel: t('approvalReject'),
      allowOnceOpt,
      allowAlwaysOpt,
      rejectOpt,
      showAllowAlways,
    };
  }

  const trimLabel = (label?: string): string => (typeof label === 'string' ? label.trim() : '');
  return {
    allowOnceLabel: trimLabel(allowOnceOpt?.label) || t('approvalAllowOnce'),
    allowAlwaysLabel: trimLabel(allowAlwaysOpt?.label) || t('approvalAllowAlways'),
    rejectLabel: trimLabel(rejectOpt?.label) || t('approvalReject'),
    allowOnceOpt,
    allowAlwaysOpt,
    rejectOpt,
    showAllowAlways,
  };
}

export function fallbackAuthorizedWorkspaces(
  workspaces?: NodeWorkspace[],
): NodeAuthorizedWorkspace[] {
  if (!Array.isArray(workspaces)) return [];
  return workspaces.map((ws) => ({
    id: ws.id,
    name: ws.name,
    path: ws.path,
    displayPath: ws.displayPath,
    projectId: ws.projectId,
    exists: ws.exists,
  }));
}

export function canEditPeerWorkspaces(
  peer: { isSelf?: boolean; online?: boolean; scheduleMode?: string } | null | undefined,
): boolean {
  if (!peer) return false;
  if (peer.scheduleMode === 'client_only') return false;
  return Boolean(peer.isSelf || peer.online);
}

export function isWorkspaceBoundToProjectError(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false;
  const e = err as { status?: unknown; code?: unknown; message?: unknown };
  if (e.code === 'workspace_bound_to_project') return true;
  if (
    e.status === 409 &&
    typeof e.message === 'string' &&
    e.message.includes('workspace_bound_to_project')
  ) {
    return true;
  }
  return false;
}

export function workspaceDisplayLabel(ws: Pick<NodeAuthorizedWorkspace, 'path' | 'displayPath'>): string {
  return (ws.displayPath || '').trim() || ws.path;
}
