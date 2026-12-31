import type { ClusterStatus } from '../types';

export interface PeerJumpHost {
  id: string;
  name: string;
  webUrl: string;
  online?: boolean;
  updatedAt: number;
}

const STORAGE_KEY = 'pebble.knownPeerHosts.v1';

function normalizeWebOrigin(raw: string | undefined): string {
  const s = (raw || '').trim();
  if (!s) return '';
  try {
    const u = new URL(s);
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return '';
    return u.origin;
  } catch {
    return '';
  }
}

function currentOrigin(): string {
  try {
    return window.location.origin;
  } catch {
    return '';
  }
}

export function extractPeerJumpHosts(status: ClusterStatus | null | undefined): PeerJumpHost[] {
  if (!status) return [];
  const cur = currentOrigin();
  const selfId = (status.selfHostId || '').trim().toLowerCase();
  const now = Date.now();
  const byOrigin = new Map<string, PeerJumpHost>();

  const add = (id: string, name: string, rawUrl: string | undefined, online: boolean, isSelf: boolean) => {
    if (isSelf) return;
    if (selfId && id.trim().toLowerCase() === selfId) return;
    const origin = normalizeWebOrigin(rawUrl);
    if (!origin || (cur && origin === cur)) return;
    const cleanName = name.trim() || id.trim() || origin;
    const existing = byOrigin.get(origin);
    if (!existing || (!existing.online && online)) {
      byOrigin.set(origin, {
        id: id.trim() || origin,
        name: cleanName,
        webUrl: origin,
        online,
        updatedAt: now,
      });
    }
  };

  for (const peer of status.peers || []) {
    if (peer.isClientDevice || peer.scheduleMode === 'client_only') continue;
    add(peer.id, peer.name, peer.webUrl, Boolean(peer.online), Boolean(peer.isSelf));
  }
  for (const host of status.hosts || []) {
    if (host.priorityTier === 'client_only') continue;
    add(host.hostId, host.name, host.webUrl, Boolean(host.online), Boolean(host.isSelf));
  }

  return Array.from(byOrigin.values()).sort((a, b) => {
    if (Boolean(a.online) !== Boolean(b.online)) return a.online ? -1 : 1;
    return a.name.localeCompare(b.name);
  });
}

export function saveKnownPeerHosts(status: ClusterStatus | null | undefined): PeerJumpHost[] {
  const extracted = extractPeerJumpHosts(status);
  if (extracted.length === 0) return loadKnownPeerHosts();
  try {
    const existing = loadKnownPeerHosts();
    const merged = new Map<string, PeerJumpHost>();
    for (const item of existing) {
      merged.set(item.webUrl, item);
    }
    for (const item of extracted) {
      merged.set(item.webUrl, item);
    }
    const list = Array.from(merged.values()).slice(0, 12);
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(list));
    return list;
  } catch {
    return extracted;
  }
}

export function loadKnownPeerHosts(): PeerJumpHost[] {
  const cur = currentOrigin();
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw) as PeerJumpHost[];
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((item) => {
      if (!item || typeof item.webUrl !== 'string') return false;
      const origin = normalizeWebOrigin(item.webUrl);
      return Boolean(origin) && (!cur || origin !== cur);
    });
  } catch {
    return [];
  }
}

export async function probePeerHostReachable(webUrl: string, timeoutMs = 2500): Promise<boolean> {
  const origin = normalizeWebOrigin(webUrl);
  if (!origin) return false;
  const ctrl = new AbortController();
  const timer = window.setTimeout(() => ctrl.abort(), timeoutMs);
  try {
    await fetch(`${origin}/healthz`, {
      method: 'GET',
      mode: 'no-cors',
      cache: 'no-store',
      signal: ctrl.signal,
    });
    return true;
  } catch {
    return false;
  } finally {
    window.clearTimeout(timer);
  }
}
