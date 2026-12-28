import { api } from './api.ts';

export async function fetchVaultStatus(): Promise<import('../types').VaultStatus> { return api<import('../types').VaultStatus>('/api/vault/status'); }

export async function updateVaultConfig(patch: { externalAgentEnabled?: boolean; sshAgentSockEnabled?: boolean; }): Promise<import('../types').VaultStatus> { return api<import('../types').VaultStatus>('/api/vault/config', { method: 'POST', body: patch }); }

export async function installVaultExternalAgent(): Promise<import('../types').VaultInstallAgentResult> { return api<import('../types').VaultInstallAgentResult>('/api/vault/install-agent', { method: 'POST', body: {} }); }

export async function fetchVaultItems(kind = '', q = ''): Promise<import('../types').VaultItemSummary[]> { const qs = new URLSearchParams(); if (kind && kind !== 'all') qs.set('kind', kind); if (q.trim()) qs.set('q', q.trim()); const suffix = qs.toString() ? `?${qs.toString()}` : ''; const data = await api<{ items?: import('../types').VaultItemSummary[]; }>(`/api/vault/items${suffix}`); return data.items || []; }

export async function createVaultItem(input: import('../types').VaultUpsertInput): Promise<import('../types').VaultItemSummary> { const data = await api<{ item: import('../types').VaultItemSummary; }>('/api/vault/items', { method: 'POST', body: input }); return data.item; }

export async function updateVaultItem(id: string, input: Partial<import('../types').VaultUpsertInput>): Promise<import('../types').VaultItemSummary> { const data = await api<{ item: import('../types').VaultItemSummary; }>(`/api/vault/items/${encodeURIComponent(id)}`, { method: 'PATCH', body: input }); return data.item; }

export async function deleteVaultItem(id: string): Promise<void> { await api(`/api/vault/items/${encodeURIComponent(id)}`, { method: 'DELETE' }); }

export async function revealVaultItem(id: string): Promise<import('../types').VaultRevealedItem> { return api<import('../types').VaultRevealedItem>(`/api/vault/items/${encodeURIComponent(id)}/reveal`, { method: 'POST', body: {} }); }

export async function importVaultItems(body: import('../types').VaultImportRequest): Promise<import('../types').VaultImportResult> { return api<import('../types').VaultImportResult>('/api/vault/import', { method: 'POST', body }); }

export async function exportVaultItems(body: import('../types').VaultExportRequest): Promise<import('../types').VaultExportResult> { return api<import('../types').VaultExportResult>('/api/vault/export', { method: 'POST', body }); }

export async function fetchVaultOTP(req: import('../types').VaultOTPRequest): Promise<import('../types').VaultOTPResult> { return api<import('../types').VaultOTPResult>('/api/vault/otp', { method: 'POST', body: req }); }
