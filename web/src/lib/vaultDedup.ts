import type {
  VaultDuplicateDetectedPayload,
  VaultFieldDiff,
  VaultItemSummary,
  VaultPreWriteCandidate,
  VaultRefMigrationSummary,
} from '../types';
import { APIError } from './api.ts';

export type TranslateFn = (key: string, vars?: Record<string, string | number>) => string;

export function effectiveVaultSubkind(item: Pick<VaultItemSummary, 'kind' | 'subkind'>): string {
  if (item.kind !== 'system_key') return '';
  return item.subkind === 'os_password' ? 'os_password' : 'api_env';
}

export function isSameVaultMergeType(
  a: Pick<VaultItemSummary, 'kind' | 'subkind'>,
  b: Pick<VaultItemSummary, 'kind' | 'subkind'>
): boolean {
  return a.kind === b.kind && effectiveVaultSubkind(a) === effectiveVaultSubkind(b);
}

export function canSelectForManualMerge(
  item: VaultItemSummary,
  selectedItems: readonly VaultItemSummary[],
  protectedItemIds: Readonly<Record<string, string>> = {}
): { allowed: boolean; reason?: 'cross_kind' | 'protected_conflict' } {
  if (selectedItems.length === 0) return { allowed: true };
  if (selectedItems.some((s) => s.id === item.id)) return { allowed: true };

  if (!isSameVaultMergeType(selectedItems[0], item)) {
    return { allowed: false, reason: 'cross_kind' };
  }

  const candidateSlot = (protectedItemIds[item.id] || '').trim();
  if (candidateSlot) {
    for (const sel of selectedItems) {
      const selSlot = (protectedItemIds[sel.id] || '').trim();
      if (!selSlot) continue;
      if (selSlot !== candidateSlot || candidateSlot.startsWith('managed:')) {
        return { allowed: false, reason: 'protected_conflict' };
      }
    }
  }
  return { allowed: true };
}

export function pickDefaultWinnerId(
  items: readonly VaultItemSummary[],
  recommendedWinnerId?: string,
  protectedItemIds: Readonly<Record<string, string>> = {},
  boundRefCounts: Readonly<Record<string, number>> = {}
): string {
  if (items.length === 0) return '';
  const idSet = new Set(items.map((it) => it.id));

  const protectedItems = items.filter((it) => Boolean(protectedItemIds[it.id]));
  if (protectedItems.length === 1) {
    return protectedItems[0].id;
  }
  if (protectedItems.length > 1 && recommendedWinnerId && protectedItems.some((it) => it.id === recommendedWinnerId)) {
    return recommendedWinnerId;
  }
  if (recommendedWinnerId && idSet.has(recommendedWinnerId)) {
    return recommendedWinnerId;
  }
  let best = items[0];
  let bestRefs = boundRefCounts[best.id] || 0;
  for (let i = 1; i < items.length; i += 1) {
    const cur = items[i];
    const refs = boundRefCounts[cur.id] || 0;
    if (refs > bestRefs) {
      best = cur;
      bestRefs = refs;
    }
  }
  return best.id;
}

export function lockedProtectedWinnerId(
  items: readonly VaultItemSummary[],
  protectedItemIds: Readonly<Record<string, string>> = {}
): string {
  const protectedItems = items.filter((it) => Boolean(protectedItemIds[it.id]));
  if (protectedItems.length === 1) return protectedItems[0].id;
  return '';
}

export function buildInitialFieldSelections(fieldDiffs: readonly VaultFieldDiff[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const fd of fieldDiffs) {
    if (!fd.conflict) continue;
    if (fd.defaultSource && fd.defaultSource.trim()) {
      out[fd.field] = fd.defaultSource.trim();
    }
  }
  return out;
}

export function parseVaultDuplicateError(err: unknown): VaultDuplicateDetectedPayload | null {
  if (!(err instanceof APIError)) return null;
  if (err.status !== 409 || err.code !== 'vault_duplicate_detected') return null;
  const raw = err.payload;
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const obj = raw as Record<string, unknown>;
  const candidates = Array.isArray(obj.candidates) ? (obj.candidates as VaultPreWriteCandidate[]) : [];
  if (candidates.length === 0) return null;
  return {
    code: 'vault_duplicate_detected',
    error: typeof obj.error === 'string' ? obj.error : err.message,
    matchStatus: typeof obj.matchStatus === 'string' ? obj.matchStatus : 'conflict',
    recommendedAction: typeof obj.recommendedAction === 'string' ? obj.recommendedAction : 'update_overwrite',
    candidates,
  };
}

export function formatVaultDedupError(err: unknown, t: TranslateFn): string {
  if (err instanceof APIError) {
    switch (err.code) {
      case 'vault_cross_kind_merge':
        return t('vaultErrCrossKind');
      case 'vault_system_managed_protected':
        return t('vaultErrSystemProtected');
      case 'vault_unresolved_conflict':
        return t('vaultErrUnresolvedConflict');
    }
  }
  return err instanceof Error ? err.message : String(err);
}

const MATCH_REASON_KEYS: Readonly<Record<string, string>> = {
  same_domain_and_username: 'vaultDedupReasonDomainUser',
  same_domain_and_title: 'vaultDedupReasonDomainTitle',
  same_os_account_and_node: 'vaultDedupReasonOsNode',
  same_env_key_and_node: 'vaultDedupReasonEnvNode',
  same_ssh_fingerprint: 'vaultDedupReasonSshFp',
  same_ssh_host_and_user: 'vaultDedupReasonSshHostUser',
  same_passkey_credential: 'vaultDedupReasonPasskeyCred',
  same_passkey_rp_and_user: 'vaultDedupReasonPasskeyRpUser',
  same_personal_info_title: 'vaultDedupReasonPersonalTitle',
};

export function formatVaultMatchReason(reason: string | undefined, t: TranslateFn): string {
  if (!reason) return t('vaultDedupReasonGeneric');
  const key = MATCH_REASON_KEYS[reason];
  return key ? t(key) : t('vaultDedupReasonGeneric');
}

const FIELD_LABEL_KEYS: Readonly<Record<string, string>> = {
  username: 'vaultFieldUsername',
  password: 'vaultFieldPassword',
  totpSecret: 'vaultFieldTotp',
  url: 'vaultFieldUrl',
  hosts: 'vaultDiffFieldHosts',
  note: 'vaultFieldNote',
  tags: 'vaultDiffFieldTags',
  recoveryCodes: 'vaultFieldRecoveryCodes',
  targetNodeId: 'vaultFieldTargetNode',
  allowedBots: 'vaultDiffFieldAllowedBots',
  autoApprove: 'vaultAutoApprove',
  privateKey: 'vaultFieldPrivateKey',
  passphrase: 'vaultFieldPassphrase',
  sshPublicKey: 'vaultPublicKey',
  sshHost: 'vaultFieldSshHost',
  sshPort: 'vaultFieldSshPort',
  passkeyPrivateKey: 'vaultPrivateKey',
  passkeyCredentialId: 'vaultPasskeyCredId',
  passkeyRpId: 'vaultFieldPasskeyRpId',
  passkeyAlgorithm: 'vaultFieldPasskeyAlg',
};

export function formatVaultFieldLabel(field: string, t: TranslateFn): string {
  if (field.startsWith('env:')) {
    return t('vaultDiffFieldEnvKey', { key: field.slice(4) });
  }
  if (field.startsWith('customFields:')) {
    return t('vaultDiffFieldCustomKey', { key: field.slice('customFields:'.length) });
  }
  const key = FIELD_LABEL_KEYS[field];
  return key ? t(key) : field;
}

export function formatRefMigrationParts(
  refs: VaultRefMigrationSummary | undefined,
  t: TranslateFn
): string[] {
  if (!refs || refs.totalRefs <= 0) return [];
  const parts: string[] = [];
  if (refs.systemConfigs && refs.systemConfigs.length > 0) {
    const slotLabels = Array.from(
      new Set(refs.systemConfigs.map((sc) => (sc.labelKey ? t(sc.labelKey) : t('vaultRefMigrateSystemConfig'))))
    );
    parts.push(`${t('vaultRefMigrateSystemConfig')}: ${slotLabels.join(', ')}`);
  }
  if (refs.bots && refs.bots.length > 0) {
    const names = Array.from(new Set(refs.bots.map((b) => b.botName || b.botId))).slice(0, 4);
    parts.push(t('vaultRefMigrateBots', { n: refs.bots.length, names: names.join(', ') }));
  }
  if (refs.routines && refs.routines.length > 0) {
    parts.push(t('vaultRefMigrateRoutines', { n: refs.routines.length }));
  }
  if (refs.customHarnesses && refs.customHarnesses.length > 0) {
    parts.push(t('vaultRefMigrateHarnesses', { n: refs.customHarnesses.length }));
  }
  if (refs.trashedBots > 0) {
    parts.push(t('vaultRefMigrateTrashedBots', { n: refs.trashedBots }));
  }
  if (refs.pendingSecrets > 0) {
    parts.push(t('vaultRefMigratePendingSecrets', { n: refs.pendingSecrets }));
  }
  if (refs.intraVaultRefs > 0) {
    parts.push(t('vaultRefMigrateIntraVault', { n: refs.intraVaultRefs }));
  }
  return parts;
}
