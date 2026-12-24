import type { VaultItemSummary } from '../types';

export type VaultFilterKind = 'all' | 'system_key' | 'ssh_key' | 'website_login' | 'passkey' | 'personal_info';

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
    if (it.customFieldKeys && it.customFieldKeys.length > 0) {
      for (let j = 0; j < it.customFieldKeys.length; j += 1) {
        hay += ' ' + it.customFieldKeys[j];
      }
    }
    out[i] = { item: it, haystack: hay.toLowerCase() };
  }
  return out;
}

interface VaultFilterCacheEntry {
  len: number;
  firstRef: VaultSearchEntry;
  lastRef: VaultSearchEntry;
  firstKind: string;
  lastKind: string;
  firstHaystack: string;
  lastHaystack: string;
  result: VaultItemSummary[];
}

interface VaultFilterSlot {
  byKey: Map<string, VaultFilterCacheEntry>;
  lastFilter: VaultFilterKind;
  lastQuery: string;
  lastEntry: VaultFilterCacheEntry;
}

const vaultFilterCache = new WeakMap<readonly VaultSearchEntry[], VaultFilterSlot>();
const VAULT_FILTER_CACHE_LIMIT = 16;

function matchesVaultCache(
  cached: VaultFilterCacheEntry | undefined,
  len: number,
  first: VaultSearchEntry,
  last: VaultSearchEntry,
): cached is VaultFilterCacheEntry {
  return Boolean(
    cached &&
      cached.len === len &&
      cached.firstRef === first &&
      cached.lastRef === last &&
      cached.firstKind === first.item.kind &&
      cached.lastKind === last.item.kind &&
      cached.firstHaystack === first.haystack &&
      cached.lastHaystack === last.haystack,
  );
}

export function filterVaultSearchEntries(
  entries: readonly VaultSearchEntry[],
  filter: VaultFilterKind,
  query: string
): VaultItemSummary[] {
  const len = entries.length;
  if (len === 0) return [];
  const first = entries[0];
  const last = entries[len - 1];
  let slot = vaultFilterCache.get(entries);
  if (slot && slot.lastFilter === filter && slot.lastQuery === query && matchesVaultCache(slot.lastEntry, len, first, last)) {
    return slot.lastEntry.result;
  }
  const q = query.trim().toLowerCase();
  const key = `${filter}\u0000${q}`;
  if (slot) {
    const cached = slot.byKey.get(key);
    if (matchesVaultCache(cached, len, first, last)) {
      slot.lastFilter = filter;
      slot.lastQuery = query;
      slot.lastEntry = cached;
      return cached.result;
    }
  }
  const out: VaultItemSummary[] = [];
  for (let i = 0; i < len; i += 1) {
    const entry = entries[i];
    if (filter !== 'all' && entry.item.kind !== filter) continue;
    if (q && !entry.haystack.includes(q)) continue;
    out.push(entry.item);
  }
  const cacheEntry: VaultFilterCacheEntry = {
    len,
    firstRef: first,
    lastRef: last,
    firstKind: first.item.kind,
    lastKind: last.item.kind,
    firstHaystack: first.haystack,
    lastHaystack: last.haystack,
    result: out,
  };
  if (!slot) {
    const byKey = new Map<string, VaultFilterCacheEntry>();
    byKey.set(key, cacheEntry);
    vaultFilterCache.set(entries, { byKey, lastFilter: filter, lastQuery: query, lastEntry: cacheEntry });
  } else {
    if (slot.byKey.size >= VAULT_FILTER_CACHE_LIMIT && !slot.byKey.has(key)) {
      slot.byKey.clear();
    }
    slot.byKey.set(key, cacheEntry);
    slot.lastFilter = filter;
    slot.lastQuery = query;
    slot.lastEntry = cacheEntry;
  }
  return out;
}
