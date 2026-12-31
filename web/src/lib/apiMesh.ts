import { APIError, api, withPeerQuery } from './api.ts';
import { ownerAuthHeaders, type OwnerAuthRequestOptions } from './ownerAuth.ts';
import type {
  ClusterJoinPreviewRequest,
  ClusterJoinPreviewResponse,
  ClusterJoinRequest,
  ClusterJoinResponse,
  IntranetCreateSessionResponse,
  IntranetForwardView,
  MeshPairedDeviceView,
  MeshPeerView,
  MeshStatus,
  NodeAuthorizedWorkspace,
  NodeWorkspacesResponse,
  PermissionMode,
  PriorityTier,
  SettingsData,
} from '../types';

export async function fetchMeshStatus(): Promise<MeshStatus> { return api<MeshStatus>('/api/mesh/status'); }

export async function updateDesktopSharing(patch: { allowPeerView?: boolean; allowPeerControl?: boolean; }): Promise<SettingsData> { return api<SettingsData>('/api/settings', { method: 'PUT', body: { desktop: patch } }); }

export async function updateIntranetSettings(patch: { allowPeerAccess: boolean; }): Promise<SettingsData> { return api<SettingsData>('/api/settings', { method: 'PUT', body: { intranet: patch } }); }

export async function createIntranetSession(req: { target: string; port: number; url?: string; path?: string; }): Promise<IntranetCreateSessionResponse> { return api<IntranetCreateSessionResponse>('/api/intranet/sessions', { method: 'POST', body: req }); }

export async function upsertIntranetForward(req: { id?: string; name?: string; target: string; remotePort: number; localPort: number; enabled?: boolean; }, peerId?: string): Promise<{ forward?: IntranetForwardView; forwards: IntranetForwardView[]; }> { if (req.id) { return api<{ forward?: IntranetForwardView; forwards: IntranetForwardView[]; }>(withPeerQuery(`/api/intranet/forwards/${encodeURIComponent(req.id)}`, peerId), { method: 'PATCH', body: req }); } return api<{ forward?: IntranetForwardView; forwards: IntranetForwardView[]; }>(withPeerQuery('/api/intranet/forwards', peerId), { method: 'POST', body: req }); }

export async function deleteIntranetForward(id: string, peerId?: string): Promise<{ ok: boolean; forwards: IntranetForwardView[]; }> { return api<{ ok: boolean; forwards: IntranetForwardView[]; }>(withPeerQuery(`/api/intranet/forwards/${encodeURIComponent(id)}`, peerId), { method: 'DELETE' }); }

export async function setIntranetPortHidden(port: number, hidden: boolean, peerId?: string): Promise<{ ok: boolean; hiddenPorts: number[]; }> { return api<{ ok: boolean; hiddenPorts: number[]; }>(withPeerQuery('/api/intranet/hidden-ports', peerId), { method: 'POST', body: { port, hidden } }); }

export async function reorderMeshDevices(deviceOrder: string[], onDemandDevices?: string[]): Promise<{ ok: boolean; deviceOrder: string[]; onDemandDevices: string[]; updatedAt?: string; }> { return api('/api/mesh/devices/order', { method: 'POST', body: onDemandDevices !== undefined ? { deviceOrder, onDemandDevices } : { deviceOrder } }); }

export async function setPeerScheduleMode(peerId: string, mode: 'auto' | 'on_demand'): Promise<{ ok: boolean; deviceOrder: string[]; onDemandDevices: string[]; updatedAt?: string; }> { return api(`/api/mesh/devices/${encodeURIComponent(peerId)}/schedule`, { method: 'POST', body: { mode } }); }

export async function fetchMeshDevices(opts?: { signal?: AbortSignal }): Promise<MeshPairedDeviceView[]> {
  const res = await api<{ devices?: MeshPairedDeviceView[] }>('/api/mesh/devices', { signal: opts?.signal });
  return Array.isArray(res.devices) ? res.devices : [];
}

export async function revokeMeshDevice(
  deviceId: string,
  opts: OwnerAuthRequestOptions = {},
): Promise<{ ok: boolean; id?: string }> {
  return api<{ ok: boolean; id?: string }>(`/api/mesh/devices/${encodeURIComponent(deviceId)}`, {
    method: 'DELETE',
    headers: ownerAuthHeaders(opts.ownerPin),
    signal: opts.signal,
  });
}

export async function removeClusterHost(
  hostId: string,
  opts: OwnerAuthRequestOptions = {},
): Promise<unknown> {
  const headers = ownerAuthHeaders(opts.ownerPin);
  try {
    return await api(`/api/cluster/hosts/${encodeURIComponent(hostId)}`, {
      method: 'DELETE',
      headers,
      signal: opts.signal,
    });
  } catch (err) {
    // Backward compatibility: older hosts only expose POST /api/cluster/hosts/remove
    // and return 405 Method Not Allowed on DELETE /api/cluster/hosts/{id}.
    if (err instanceof APIError && err.status === 405) {
      return api('/api/cluster/hosts/remove', {
        method: 'POST',
        body: { hostId, confirmLocalAuth: true },
        headers,
        signal: opts.signal,
      });
    }
    throw err;
  }
}

export async function respondMeshJoinRequest(
  requestId: string,
  action: 'approve' | 'reject',
  opts: OwnerAuthRequestOptions = {},
): Promise<unknown> {
  return api(`/api/mesh/join-requests/${encodeURIComponent(requestId)}/${action}`, {
    method: 'POST',
    headers: action === 'approve' ? ownerAuthHeaders(opts.ownerPin) : undefined,
    signal: opts.signal,
  });
}

export async function leaveMeshNetwork(): Promise<{ ok: boolean; roleState: string; disconnectedPeers?: number; removedSyncPeers?: number; removedNodes?: number; removedMobileClients?: number; revokedInvites?: number; clearedJoinRequests?: number; mesh?: MeshStatus; }> { return api('/api/mesh/leave', { method: 'POST', body: {} }); }

export async function previewClusterJoin(req: ClusterJoinPreviewRequest): Promise<ClusterJoinPreviewResponse> { return api<ClusterJoinPreviewResponse>('/api/cluster/join/preview', { method: 'POST', body: req }); }

export async function executeClusterJoin(req: ClusterJoinRequest): Promise<ClusterJoinResponse> { return api<ClusterJoinResponse>('/api/cluster/join', { method: 'POST', body: req }); }

function buildPeerQuery(peerId?: string): string {
  const clean = (peerId || '').trim();
  return clean ? `?peerId=${encodeURIComponent(clean)}` : '';
}

export async function fetchNodeWorkspaces(
  peerId?: string,
  opts?: { signal?: AbortSignal },
): Promise<NodeWorkspacesResponse> {
  return api<NodeWorkspacesResponse>(`/api/node/workspaces${buildPeerQuery(peerId)}`, {
    signal: opts?.signal,
  });
}

export async function addNodeWorkspace(
  path: string,
  opts?: { peerId?: string; name?: string },
): Promise<{ workspace: NodeAuthorizedWorkspace; workspaces: NodeAuthorizedWorkspace[]; restrictWorkspaces?: boolean }> {
  const trimmedName = opts?.name?.trim();
  const body = trimmedName ? { path, name: trimmedName } : { path };
  return api<{ workspace: NodeAuthorizedWorkspace; workspaces: NodeAuthorizedWorkspace[]; restrictWorkspaces?: boolean }>(
    `/api/node/workspaces${buildPeerQuery(opts?.peerId)}`,
    { method: 'POST', body },
  );
}

export async function removeNodeWorkspace(
  id: string,
  peerId?: string,
): Promise<{ ok: boolean; workspaces: NodeAuthorizedWorkspace[]; restrictWorkspaces?: boolean }> {
  return api<{ ok: boolean; workspaces: NodeAuthorizedWorkspace[]; restrictWorkspaces?: boolean }>(
    `/api/node/workspaces/${encodeURIComponent(id)}${buildPeerQuery(peerId)}`,
    { method: 'DELETE' },
  );
}

export async function updateNodeWorkspacePolicy(
  restrictWorkspaces: boolean,
  peerId?: string,
): Promise<NodeWorkspacesResponse> {
  return api<NodeWorkspacesResponse>(
    `/api/node/workspaces/policy${buildPeerQuery(peerId)}`,
    { method: 'PUT', body: { restrictWorkspaces } },
  );
}

export interface PeerGatesPatch {
  priorityTier?: PriorityTier | string;
  permissions?: string[];
  maxPermissionMode?: PermissionMode | '';
  allowPeerView?: boolean;
  allowPeerControl?: boolean;
  allowPeerIntranet?: boolean;
}

export async function updatePeerGates(
  peer: Pick<MeshPeerView, 'id' | 'isSelf' | 'sourceKind'>,
  patch: PeerGatesPatch,
): Promise<unknown> {
  if (peer.sourceKind === 'node') {
    const body: Record<string, unknown> = {};
    if (patch.priorityTier !== undefined) body.priorityTier = patch.priorityTier;
    if (patch.permissions !== undefined) body.permissions = patch.permissions;
    if (patch.maxPermissionMode !== undefined) body.maxPermissionMode = patch.maxPermissionMode;
    return api(`/api/nodes/${encodeURIComponent(peer.id)}`, { method: 'PATCH', body });
  }
  const target = peer.isSelf ? 'local' : peer.id;
  return api(`/api/cluster/hosts/${encodeURIComponent(target)}`, { method: 'PATCH', body: patch });
}
