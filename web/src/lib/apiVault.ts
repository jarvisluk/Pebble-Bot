import { api, withPeerQuery } from './api.ts';
import { ownerAuthHeaders, type OwnerAuthRequestOptions } from './ownerAuth.ts';
import type {
  VaultBrowserImportRequest,
  VaultBrowserImportResult,
  VaultConflictsListResponse,
  VaultCreateItemRequest,
  VaultCreateItemResponse,
  VaultDedupIgnorePayload,
  VaultDedupMergeRequest,
  VaultDedupMergeResponse,
  VaultDedupPreviewRequest,
  VaultDedupPreviewResponse,
  VaultDedupScanResponse,
  VaultExportRequest,
  VaultExportResult,
  VaultImportRequest,
  VaultImportResult,
  VaultInstallAgentResult,
  VaultItemSummary,
  VaultListResponse,
  VaultLocalBrowsersStatus,
  VaultOTPRequest,
  VaultOTPResult,
  VaultPreWriteCheckResult,
  VaultResolveConflictRequest,
  VaultResolveConflictResponse,
  VaultRevealedItem,
  VaultStatus,
  VaultSyncConflict,
  VaultUpsertInput,
} from '../types';

export async function fetchVaultStatus(peerId?: string): Promise<VaultStatus> {
  return api<VaultStatus>(withPeerQuery('/api/vault/status', peerId));
}

export async function updateVaultConfig(
  patch: {
    externalAgentEnabled?: boolean;
    sshAgentSockEnabled?: boolean;
  },
  peerId?: string,
  opts: OwnerAuthRequestOptions = {},
): Promise<VaultStatus> {
  return api<VaultStatus>(withPeerQuery('/api/vault/config', peerId), {
    method: 'POST',
    body: patch,
    headers: ownerAuthHeaders(opts.ownerPin),
    signal: opts.signal,
  });
}

export async function installVaultExternalAgent(peerId?: string): Promise<VaultInstallAgentResult> {
  return api<VaultInstallAgentResult>(withPeerQuery('/api/vault/install-agent', peerId), { method: 'POST', body: {} });
}

export async function fetchVaultItemsWithMeta(kind = '', q = ''): Promise<VaultListResponse> {
  const qs = new URLSearchParams();
  if (kind && kind !== 'all') qs.set('kind', kind);
  if (q.trim()) qs.set('q', q.trim());
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  const data = await api<{
    items?: VaultItemSummary[];
    protectedItemIds?: Record<string, string>;
    boundRefCounts?: Record<string, number>;
  }>(`/api/vault/items${suffix}`);
  return {
    items: data.items || [],
    protectedItemIds: data.protectedItemIds || {},
    boundRefCounts: data.boundRefCounts || {},
  };
}

export async function fetchVaultItems(kind = '', q = ''): Promise<VaultItemSummary[]> {
  const res = await fetchVaultItemsWithMeta(kind, q);
  return res.items;
}

export async function createVaultItemWithDedup(input: VaultCreateItemRequest): Promise<VaultCreateItemResponse> {
  return api<VaultCreateItemResponse>('/api/vault/items', { method: 'POST', body: input });
}

export async function createVaultItem(input: VaultCreateItemRequest): Promise<VaultItemSummary> {
  const data = await createVaultItemWithDedup(input);
  return data.item;
}

export async function updateVaultItem(
  id: string,
  input: Partial<VaultUpsertInput>
): Promise<VaultItemSummary> {
  const data = await api<{ item: VaultItemSummary }>(`/api/vault/items/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: input,
  });
  return data.item;
}

export async function deleteVaultItem(id: string): Promise<void> {
  await api(`/api/vault/items/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function revealVaultItem(id: string): Promise<VaultRevealedItem> {
  return api<VaultRevealedItem>(`/api/vault/items/${encodeURIComponent(id)}/reveal`, {
    method: 'POST',
    body: {},
  });
}

export async function importVaultItems(body: VaultImportRequest): Promise<VaultImportResult> {
  return api<VaultImportResult>('/api/vault/import', { method: 'POST', body });
}

export async function fetchVaultImportBrowsers(peerId?: string): Promise<VaultLocalBrowsersStatus> {
  return api<VaultLocalBrowsersStatus>(withPeerQuery('/api/vault/import/browsers', peerId));
}

export async function importVaultFromBrowser(
  body: VaultBrowserImportRequest,
  peerId?: string,
  opts: OwnerAuthRequestOptions = {},
): Promise<VaultBrowserImportResult> {
  return api<VaultBrowserImportResult>(withPeerQuery('/api/vault/import/browser', peerId), {
    method: 'POST',
    body,
    headers: ownerAuthHeaders(opts.ownerPin),
    signal: opts.signal,
  });
}

export async function exportVaultItems(
  body: VaultExportRequest,
  opts: OwnerAuthRequestOptions = {},
): Promise<VaultExportResult> {
  return api<VaultExportResult>('/api/vault/export', {
    method: 'POST',
    body,
    headers: ownerAuthHeaders(opts.ownerPin),
    signal: opts.signal,
  });
}

export async function fetchVaultOTP(req: VaultOTPRequest): Promise<VaultOTPResult> {
  return api<VaultOTPResult>('/api/vault/otp', { method: 'POST', body: req });
}

export async function scanVaultDuplicates(
  req: { kind?: string; includeIgnored?: boolean } = {}
): Promise<VaultDedupScanResponse> {
  return api<VaultDedupScanResponse>('/api/vault/dedup/scan', { method: 'POST', body: req });
}

export async function previewVaultMerge(
  req: VaultDedupPreviewRequest
): Promise<VaultDedupPreviewResponse> {
  return api<VaultDedupPreviewResponse>('/api/vault/dedup/preview', { method: 'POST', body: req });
}

export async function mergeVaultItems(
  req: VaultDedupMergeRequest
): Promise<VaultDedupMergeResponse> {
  return api<VaultDedupMergeResponse>('/api/vault/dedup/merge', { method: 'POST', body: req });
}

export async function listVaultDedupIgnores(): Promise<VaultDedupIgnorePayload[]> {
  const data = await api<{ ignores?: VaultDedupIgnorePayload[] }>('/api/vault/dedup/ignores');
  return data.ignores || [];
}

export async function ignoreVaultDuplicateGroup(
  itemIds: string[],
  matchKeyDigest?: string
): Promise<{ ok: boolean; ignoredPairs: number; ignores: VaultDedupIgnorePayload[] }> {
  return api<{ ok: boolean; ignoredPairs: number; ignores: VaultDedupIgnorePayload[] }>(
    '/api/vault/dedup/ignores',
    {
      method: 'POST',
      body: { itemIds, matchKeyDigest },
    }
  );
}

export async function unignoreVaultDuplicatePair(
  itemIdA: string,
  itemIdB: string
): Promise<{ ok: boolean; removed: number }> {
  return api<{ ok: boolean; removed: number }>('/api/vault/dedup/ignores', {
    method: 'DELETE',
    body: { itemIdA, itemIdB },
  });
}

export async function checkVaultDuplicate(
  input: VaultUpsertInput & { revealDiff?: boolean }
): Promise<VaultPreWriteCheckResult> {
  return api<VaultPreWriteCheckResult>('/api/vault/items/check-duplicate', {
    method: 'POST',
    body: input,
  });
}

export async function listVaultConflicts(reveal = false): Promise<VaultConflictsListResponse> {
  const qs = reveal ? '?reveal=1' : '';
  const data = await api<{ conflicts?: VaultSyncConflict[]; pendingConflictCount?: number }>(
    `/api/vault/conflicts${qs}`
  );
  const conflicts = data.conflicts || [];
  return {
    conflicts,
    pendingConflictCount: typeof data.pendingConflictCount === 'number' ? data.pendingConflictCount : conflicts.length,
  };
}

export async function getVaultConflict(conflictId: string, reveal = false): Promise<VaultSyncConflict> {
  const qs = reveal ? '?reveal=1' : '';
  const data = await api<{ conflict: VaultSyncConflict }>(
    `/api/vault/conflicts/${encodeURIComponent(conflictId)}${qs}`
  );
  return data.conflict;
}

export async function resolveVaultConflict(
  conflictId: string,
  req: VaultResolveConflictRequest
): Promise<VaultResolveConflictResponse> {
  return api<VaultResolveConflictResponse>(
    `/api/vault/conflicts/${encodeURIComponent(conflictId)}/resolve`,
    {
      method: 'POST',
      body: req,
    }
  );
}
