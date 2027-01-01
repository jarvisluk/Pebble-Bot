import type {
  NodeAuthorizedWorkspace,
  NodeWorkspace,
  PendingApproval,
  PermissionOption,
  UpdateStatus,
} from '../types';

export interface WorkspaceAuthDetails {
  deviceId: string;
  deviceName: string;
  path: string;
  taskTitle: string;
  taskSummary: string;
}

export interface UpdateApprovalDetails {
  hostLabel: string;
  hostPlatform: string;
  currentVersion: string;
  targetVersion: string;
  versionChange: string;
  source: 'local' | 'peer' | 'release' | string;
  sourceDetail: string;
  localPath: string;
  installPath: string;
  installKind: string;
  sha256: string;
  requester: string;
  channel: string;
  fromPeer: string;
}

export function isUpdateApproval(approval: Pick<PendingApproval, 'kind' | 'toolName'>): boolean {
  return approval.kind === 'update' || approval.toolName === 'update_apply';
}

export function isHighRiskApproval(approval: Pick<PendingApproval, 'kind' | 'toolName'>): boolean {
  return approval.kind === 'shell' || isUpdateApproval(approval);
}

export function isUpgradeApplying(status?: UpdateStatus | null): boolean {
  if (!status) return false;
  switch (status.state) {
    case 'downloading':
    case 'verifying':
    case 'waiting_idle':
    case 'draining':
    case 'restarting':
      return true;
    default:
      return false;
  }
}

export function upgradeActiveJobCount(status?: UpdateStatus | null): number {
  const d = status?.drain;
  if (!d) return 0;
  return (d.activeTurns || 0) + (d.queuedTurns || 0) + (d.activeTasks || 0);
}

export function formatUpgradePhaseText(
  status: UpdateStatus,
  t: (key: string, vars?: Record<string, string | number>) => string,
): string {
  const ver = (status.targetVersion || status.latest?.version || '').trim();
  const verLabel = ver ? (ver.startsWith('v') ? ver : `v${ver}`) : '';
  switch (status.state) {
    case 'downloading':
      return t('updateBarDownloading', { version: verLabel || t('updateBarTitle'), pct: Math.max(0, Math.min(100, status.progress || 0)) });
    case 'verifying':
      return t('updateBarVerifying', { version: verLabel || t('updateBarTitle') });
    case 'waiting_idle':
      return t('updateBarWaitingIdle', { version: verLabel || t('updateBarTitle') });
    case 'draining': {
      const count = upgradeActiveJobCount(status);
      return count > 0 ? t('updateBarDrainingCount', { count }) : t('updateBarDrainingZero');
    }
    case 'restarting':
      return t('updateBarRestarting', { version: verLabel || t('updateBarTitle') });
    default:
      return t('updateBarTitle');
  }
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

export function extractUpdateApprovalDetails(approval: PendingApproval): UpdateApprovalDetails | null {
  if (!isUpdateApproval(approval)) return null;
  const obj = parseApprovalRawInput(approval.rawInput);
  const hostName = readStr(obj, 'hostName');
  const hostId = readStr(obj, 'hostId');
  const hostLabelRaw = readStr(obj, 'hostLabel');
  const hostLabel = hostLabelRaw || hostName || hostId || 'local';
  const osName = readStr(obj, 'os');
  const arch = readStr(obj, 'arch');
  const hostPlatform = osName && arch ? `${osName}/${arch}` : osName || arch;
  const currentVersion = readStr(obj, 'currentVersion');
  const targetVersion = readStr(obj, 'targetVersion');
  let versionChange = '';
  if (currentVersion && targetVersion) {
    versionChange = `${currentVersion} → ${targetVersion}`;
  } else if (targetVersion) {
    versionChange = targetVersion;
  } else if (currentVersion) {
    versionChange = `${currentVersion} → latest`;
  }
  const source = readStr(obj, 'source') || (readStr(obj, 'localPath') ? 'local' : readStr(obj, 'fromPeer') ? 'peer' : 'release');
  const localPath = readStr(obj, 'localPath');
  const fromPeer = readStr(obj, 'fromPeerName') || readStr(obj, 'fromPeer');
  const channel = readStr(obj, 'channel');
  const sourceDetail = source === 'local' ? localPath : source === 'peer' ? fromPeer : channel;
  const installPath = readStr(obj, 'installPath');
  const installKind = readStr(obj, 'installKind');
  const sha256 = readStr(obj, 'sha256');
  const callerName = readStr(obj, 'callerBotName') || (approval.botName || '').trim();
  const callerId = readStr(obj, 'callerBotId') || (approval.botId || '').trim();
  const requester = callerName && callerId && callerName !== callerId ? `${callerName} (${callerId})` : callerName || callerId;
  return {
    hostLabel,
    hostPlatform,
    currentVersion,
    targetVersion,
    versionChange,
    source,
    sourceDetail,
    localPath,
    installPath,
    installKind,
    sha256,
    requester,
    channel,
    fromPeer,
  };
}

export function formatApprovalExpiry(
  expiresAt: string | undefined,
  nowMs: number,
  t: (key: string, vars?: Record<string, string | number>) => string,
): { text: string; expired: boolean } | null {
  if (!expiresAt) return null;
  const expMs = Date.parse(expiresAt);
  if (!Number.isFinite(expMs)) return null;
  const remainMs = expMs - nowMs;
  if (remainMs <= 0) {
    return { text: t('approvalExpired'), expired: true };
  }
  const remainSec = Math.ceil(remainMs / 1000);
  if (remainSec < 60) {
    return { text: t('approvalExpiresInSec', { sec: remainSec }), expired: false };
  }
  const remainMin = Math.ceil(remainSec / 60);
  return { text: t('approvalExpiresInMin', { min: remainMin }), expired: false };
}

const STANDARD_ALLOW_ONCE_LABELS = new Set(['allow once', 'allow', 'approve']);
const STANDARD_ALLOW_ALWAYS_LABELS = new Set(['allow always', 'always allow', 'always', 'allow for session']);
const STANDARD_REJECT_LABELS = new Set(['reject', 'deny', 'decline', 'cancel']);

export interface ResolvedApprovalActions {
  isUpdate: boolean;
  allowOnceLabel: string;
  allowAlwaysLabel: string;
  rejectLabel: string;
  gracefulLabel: string;
  immediateLabel: string;
  allowOnceOpt?: PermissionOption;
  allowAlwaysOpt?: PermissionOption;
  rejectOpt?: PermissionOption;
  gracefulOpt?: PermissionOption;
  immediateOpt?: PermissionOption;
  showAllowAlways: boolean;
}

export function resolveApprovalActions(
  approval: Pick<PendingApproval, 'kind' | 'toolName' | 'options'>,
  t: (key: string, vars?: Record<string, string | number>) => string,
): ResolvedApprovalActions {
  const opts = approval.options || [];
  const update = isUpdateApproval(approval);
  const gracefulOpt = opts.find((o) => o.id === 'upgrade_graceful') || opts.find((o) => o.kind === 'allow_once');
  const immediateOpt = opts.find((o) => o.id === 'upgrade_immediate');
  const allowOnceOpt = opts.find((o) => o.kind === 'allow_once');
  const allowAlwaysOpt = opts.find((o) => o.kind === 'allow_always');
  const rejectOpt = opts.find((o) => o.kind === 'reject');
  const showAllowAlways = !update && Boolean(
    allowAlwaysOpt || (approval.kind === 'workspace_auth' && opts.length === 0),
  );

  if (update) {
    return {
      isUpdate: true,
      allowOnceLabel: t('approvalUpgradeGraceful'),
      allowAlwaysLabel: '',
      rejectLabel: t('approvalReject'),
      gracefulLabel: t('approvalUpgradeGraceful'),
      immediateLabel: t('approvalUpgradeImmediate'),
      allowOnceOpt: gracefulOpt,
      allowAlwaysOpt: undefined,
      rejectOpt,
      gracefulOpt,
      immediateOpt,
      showAllowAlways: false,
    };
  }

  if (approval.kind === 'workspace_auth') {
    return {
      isUpdate: false,
      allowOnceLabel: t('approvalWorkspaceAllowOnce'),
      allowAlwaysLabel: t('approvalWorkspaceAllowAlways'),
      rejectLabel: t('approvalReject'),
      gracefulLabel: '',
      immediateLabel: '',
      allowOnceOpt,
      allowAlwaysOpt,
      rejectOpt,
      showAllowAlways,
    };
  }

  const resolveLabel = (raw: string | undefined, standardSet: Set<string>, fallbackKey: string): string => {
    const trimmed = typeof raw === 'string' ? raw.trim() : '';
    if (!trimmed || standardSet.has(trimmed.toLowerCase())) {
      return t(fallbackKey);
    }
    return trimmed;
  };
  return {
    isUpdate: false,
    allowOnceLabel: resolveLabel(allowOnceOpt?.label, STANDARD_ALLOW_ONCE_LABELS, 'approvalAllowOnce'),
    allowAlwaysLabel: resolveLabel(allowAlwaysOpt?.label, STANDARD_ALLOW_ALWAYS_LABELS, 'approvalAllowAlways'),
    rejectLabel: resolveLabel(rejectOpt?.label, STANDARD_REJECT_LABELS, 'approvalReject'),
    gracefulLabel: '',
    immediateLabel: '',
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
