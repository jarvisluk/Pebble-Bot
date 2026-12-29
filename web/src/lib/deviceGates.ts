import type { MeshPeerView, PriorityTier } from '../types';

export const ALL_DEVICE_PERMISSIONS = ['agent', 'exec', 'files', 'desktop'] as const;
export type DevicePermissionKey = (typeof ALL_DEVICE_PERMISSIONS)[number];

export const DEVICE_MAX_PERM_OPTIONS = ['', 'ask', 'plan'] as const;
export type DeviceMaxPermOption = (typeof DEVICE_MAX_PERM_OPTIONS)[number];

export const DEVICE_ROLE_TIERS: readonly PriorityTier[] = [
  'primary',
  'standard',
  'on_demand',
  'client_only',
] as const;

export function effectivePeerPermissions(
  peer?: Pick<MeshPeerView, 'permissions'> | null,
): string[] {
  if (!peer || peer.permissions === undefined || peer.permissions === null) {
    return [...ALL_DEVICE_PERMISSIONS];
  }
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of peer.permissions) {
    const clean = String(raw || '').trim().toLowerCase();
    if (clean && !seen.has(clean)) {
      seen.add(clean);
      out.push(clean);
    }
  }
  return out;
}

export function normalizeDeviceMaxPermMode(raw?: string | null): DeviceMaxPermOption {
  const clean = (raw || '').trim().toLowerCase();
  if (clean === 'ask' || clean === 'plan') return clean;
  return '';
}

export function resolvePeerRoleTier(
  peer?: Pick<MeshPeerView, 'priorityTier' | 'scheduleMode'> | null,
): PriorityTier {
  const tier = (peer?.priorityTier || '').trim().toLowerCase();
  if (tier === 'primary' || tier === 'standard' || tier === 'on_demand' || tier === 'client_only') {
    return tier;
  }
  const mode = (peer?.scheduleMode || '').trim().toLowerCase();
  if (mode === 'client_only') return 'client_only';
  if (mode === 'on_demand') return 'on_demand';
  return 'standard';
}

export function isPeerExecutableHost(
  peer?: Pick<MeshPeerView, 'online' | 'scheduleMode' | 'priorityTier' | 'permissions'> | null,
): boolean {
  if (!peer || !peer.online) return false;
  if (resolvePeerRoleTier(peer) === 'client_only') return false;
  return effectivePeerPermissions(peer).includes('agent');
}

export function countOnlineExecutableHosts(
  peers: readonly Pick<MeshPeerView, 'online' | 'scheduleMode' | 'priorityTier' | 'permissions'>[],
): number {
  let count = 0;
  for (const p of peers) {
    if (isPeerExecutableHost(p)) count += 1;
  }
  return count;
}

export function wouldLeaveNoExecutableHost(
  peer: Pick<MeshPeerView, 'online' | 'scheduleMode' | 'priorityTier' | 'permissions'>,
  next: { priorityTier?: PriorityTier | string; permissions?: string[] },
  onlineExecutableHostCount: number,
): boolean {
  if (!isPeerExecutableHost(peer)) return false;
  if (onlineExecutableHostCount > 1) return false;
  const nextTier = next.priorityTier !== undefined ? String(next.priorityTier).trim().toLowerCase() : resolvePeerRoleTier(peer);
  if (nextTier === 'client_only') return true;
  if (next.permissions !== undefined) {
    const hasAgent = next.permissions.some((p) => String(p).trim().toLowerCase() === 'agent');
    if (!hasAgent) return true;
  }
  return false;
}

export function canEditPeerGates(
  peer?: Pick<MeshPeerView, 'isSelf' | 'online'> | null,
): boolean {
  if (!peer) return false;
  return Boolean(peer.isSelf || peer.online);
}

export function toggleDevicePermission(
  current: readonly string[],
  perm: DevicePermissionKey,
  enabled: boolean,
): string[] {
  const next = new Set(current.map((p) => p.trim().toLowerCase()).filter(Boolean));
  if (enabled) next.add(perm);
  else next.delete(perm);
  const ordered: string[] = [];
  for (const k of ALL_DEVICE_PERMISSIONS) {
    if (next.has(k)) {
      ordered.push(k);
      next.delete(k);
    }
  }
  for (const extra of next) ordered.push(extra);
  return ordered;
}

export function formatDeviceGateError(
  err: unknown,
  t: (k: string, vars?: Record<string, string | number>) => string,
): string {
  if (err && typeof err === 'object') {
    const rec = err as { status?: unknown; code?: unknown; message?: unknown };
    const code = typeof rec.code === 'string' ? rec.code.trim() : '';
    if (
      code === 'device_gate_admin_required' ||
      code === 'peer_proxy_forbidden' ||
      rec.status === 403
    ) {
      return t('deviceGatesAdminOnlyHint');
    }
    if (code === 'unsupported_remote_gate_update') {
      return t('deviceGateUnsupportedNode');
    }
    if (typeof rec.message === 'string' && rec.message.trim()) {
      return rec.message;
    }
  }
  return String(err ?? '');
}
