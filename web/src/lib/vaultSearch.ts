import type { VaultItemSummary } from '../types';

export type VaultFilterKind = 'all' | 'system_key' | 'ssh_key' | 'website_login' | 'passkey' | 'payment_card' | 'bank_account' | 'billing_address';

export interface VaultSearchEntry {
  item: VaultItemSummary;
  haystack: string;
}

/**
 * Precomputes a lowercase search string once per vault item so typing in the
 * search box avoids per-keystroke array allocation, join(), and toLowerCase().
 */
export function buildVaultSearchIndex(items: readonly VaultItemSummary[]): VaultSearchEntry[] {
  const out = new Array<VaultSearchEntry>(items.length);
  for (let i = 0; i < items.length; i += 1) {
    const it = items[i];
    let hay = it.title;
    if (it.subtitle) hay += ' ' + it.subtitle;
    if (it.username) hay += ' ' + it.username;
    if (it.url) hay += ' ' + it.url;
    if (it.passkeyRpId) hay += ' ' + it.passkeyRpId;
    if (it.passkeyRpName) hay += ' ' + it.passkeyRpName;
    if (it.externalSource) hay += ' ' + it.externalSource;
    if (it.sshHost) hay += ' ' + it.sshHost;
    if (it.targetNodeId) hay += ' ' + it.targetNodeId;
    if (it.sshFingerprint) hay += ' ' + it.sshFingerprint;
    if (it.cardBrand) hay += ' ' + it.cardBrand;
    if (it.cardLast4) hay += ' ' + it.cardLast4;
    if (it.cardNickname) hay += ' ' + it.cardNickname;
    if (it.bankName) hay += ' ' + it.bankName;
    if (it.accountType) hay += ' ' + it.accountType;
    if (it.accountLast4) hay += ' ' + it.accountLast4;
    if (it.addrLabel) hay += ' ' + it.addrLabel;
    if (it.addrCitySummary) hay += ' ' + it.addrCitySummary;
    if (it.hosts && it.hosts.length > 0) {
      for (let j = 0; j < it.hosts.length; j += 1) {
        hay += ' ' + it.hosts[j];
      }
    }
    if (it.envKeys && it.envKeys.length > 0) {
      for (let j = 0; j < it.envKeys.length; j += 1) {
        hay += ' ' + it.envKeys[j];
      }
    }
    out[i] = { item: it, haystack: hay.toLowerCase() };
  }
  return out;
}

export function filterVaultSearchEntries(
  entries: readonly VaultSearchEntry[],
  filter: VaultFilterKind,
  query: string
): VaultItemSummary[] {
  const q = query.trim().toLowerCase();
  const out: VaultItemSummary[] = [];
  for (let i = 0; i < entries.length; i += 1) {
    const entry = entries[i];
    if (filter !== 'all' && entry.item.kind !== filter) continue;
    if (q && !entry.haystack.includes(q)) continue;
    out.push(entry.item);
  }
  return out;
}
