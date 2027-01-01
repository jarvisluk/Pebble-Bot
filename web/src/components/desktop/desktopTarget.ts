export interface LocalTargetCandidate {
  id: string;
  canonicalId?: string;
  local?: boolean;
  virtual?: boolean;
  selfControl?: boolean;
}

export interface LocalTargetContext {
  selfHostId?: string | null;
  clusterActiveHostId?: string | null;
  targets?: readonly LocalTargetCandidate[];
}

export interface SelfControlContext extends LocalTargetContext {
  clientSameHost?: boolean;
  hostname?: string | null;
  userAgent?: string | null;
}

export function isVirtualDesktopTarget(target: string): boolean {
  const lower = (target || '').trim().toLowerCase();
  return lower.startsWith('virtual:') || lower.includes(':virtual:');
}

export function extractVirtualDesktopSlot(target: string): string {
  const clean = (target || '').trim();
  const lower = clean.toLowerCase();
  if (lower.startsWith('virtual:')) {
    return clean.slice('virtual:'.length).trim();
  }
  const idx = lower.indexOf(':virtual:');
  if (idx >= 0) {
    return clean.slice(idx + ':virtual:'.length).trim();
  }
  return '';
}

export function stripVirtualDesktopTarget(target: string, localFallback = 'local'): string {
  const clean = (target || '').trim();
  if (!clean) return localFallback;
  const lower = clean.toLowerCase();
  if (lower.startsWith('virtual:') || lower.startsWith('local:virtual:')) {
    return localFallback;
  }
  const idx = lower.indexOf(':virtual:');
  if (idx >= 0) {
    const base = clean.slice(0, idx).trim();
    if (!base || base.toLowerCase() === 'local') return localFallback;
    return base;
  }
  return clean;
}

export function filterPhysicalDesktopTargets<T extends { id: string; virtual?: boolean }>(
  targets: readonly T[]
): T[] {
  return targets.filter((tr) => !tr.virtual && !isVirtualDesktopTarget(tr.id));
}

export function isActiveVirtualPowerState(powerState?: string | null): boolean {
  const ps = (powerState || '').trim().toLowerCase();
  return ps === 'running' || ps === 'frozen';
}

export function filterActiveVirtualScreens<T extends { slot?: string; id?: string; powerState?: string }>(
  items?: readonly T[] | null
): T[] {
  if (!Array.isArray(items) || items.length === 0) return [];
  const out: T[] = [];
  const seen = new Set<string>();
  for (const item of items) {
    if (!isActiveVirtualPowerState(item.powerState)) continue;
    const key = (item.slot || item.id || '').trim();
    if (!key || seen.has(key)) continue;
    seen.add(key);
    out.push(item);
  }
  return out;
}

export interface DesktopMachineLike {
  machineId?: string;
  hostId?: string;
  nodeId?: string;
  primaryTargetId?: string;
  canonicalId?: string;
}

export function resolveBasePhysicalTarget(
  target: string,
  targets: readonly LocalTargetCandidate[],
  selfHostId?: string | null
): string {
  const localMatch =
    targets.find((tr) => tr.local && !tr.virtual && !isVirtualDesktopTarget(tr.id)) ||
    targets.find((tr) => tr.local);
  const localFallback =
    localMatch?.id || (selfHostId && selfHostId.trim() ? `host:${selfHostId.trim()}` : 'local');
  const stripped = stripVirtualDesktopTarget(target, localFallback);
  if (stripped.toLowerCase() === 'local') {
    return localFallback;
  }
  const cleanHost = stripped.toLowerCase().startsWith('host:')
    ? stripped.slice(5)
    : stripped.toLowerCase().startsWith('node:')
      ? stripped.slice(5)
      : stripped;
  const exact = targets.find(
    (tr) =>
      !tr.virtual &&
      !isVirtualDesktopTarget(tr.id) &&
      (tr.id === stripped ||
        tr.canonicalId === stripped ||
        tr.id === cleanHost ||
        tr.id === `host:${cleanHost}` ||
        tr.canonicalId === `host:${cleanHost}` ||
        tr.canonicalId === `node:${cleanHost}`)
  );
  if (exact) return exact.id;
  if (selfHostId && selfHostId.trim() && cleanHost === selfHostId.trim()) {
    return localFallback;
  }
  return stripped;
}

export function findMachineForDesktopTarget<T extends DesktopMachineLike>(
  target: string,
  machines: readonly T[],
  selfHostId?: string | null
): T | null {
  if (!Array.isArray(machines) || machines.length === 0) return null;
  const localFallback = selfHostId && selfHostId.trim() ? `host:${selfHostId.trim()}` : 'local';
  const base = stripVirtualDesktopTarget(target, localFallback);
  const baseLower = base.toLowerCase();
  const bare = baseLower.startsWith('host:')
    ? base.slice(5)
    : baseLower.startsWith('node:')
      ? base.slice(5)
      : base;
  for (const m of machines) {
    const candidates = [m.primaryTargetId, m.machineId, m.canonicalId, m.hostId, m.nodeId]
      .filter((v): v is string => typeof v === 'string' && v.trim().length > 0)
      .map((v) => v.trim());
    if (
      candidates.includes(base) ||
      candidates.includes(bare) ||
      candidates.includes(`host:${bare}`) ||
      candidates.includes(`node:${bare}`)
    ) {
      return m;
    }
  }
  if (baseLower === 'local') {
    return machines[0] || null;
  }
  return null;
}

export function isLoopbackHostname(hostname?: string | null): boolean {
  const clean = (hostname || '').trim().toLowerCase().replace(/^\[|\]$/g, '');
  return (
    clean === 'localhost' ||
    clean === '::1' ||
    clean === '127.0.0.1' ||
    clean.startsWith('127.')
  );
}

export function isMobileBrowserUserAgent(ua?: string | null): boolean {
  const lower = (ua || '').toLowerCase();
  return (
    lower.includes('iphone') ||
    lower.includes('ipad') ||
    lower.includes('ipod') ||
    lower.includes('android') ||
    lower.includes('mobile')
  );
}

export function isSelfControlDesktopTarget(
  target: string,
  ctx?: SelfControlContext
): boolean {
  const trimmed = (target || '').trim();
  if (isVirtualDesktopTarget(trimmed)) {
    return false;
  }
  const lookup = trimmed || 'local';
  const match = ctx?.targets?.find(
    (item) => item.id === lookup || (item.canonicalId && item.canonicalId === lookup)
  );
  if (match?.virtual) {
    return false;
  }
  if (typeof match?.selfControl === 'boolean') {
    return match.selfControl;
  }
  if (!isLocalDesktopTarget(trimmed, ctx)) {
    return false;
  }
  if (typeof ctx?.clientSameHost === 'boolean') {
    return ctx.clientSameHost;
  }
  const ua =
    ctx?.userAgent ?? (typeof navigator !== 'undefined' ? navigator.userAgent : '');
  if (isMobileBrowserUserAgent(ua)) {
    return false;
  }
  const host =
    ctx?.hostname ?? (typeof window !== 'undefined' ? window.location.hostname : '');
  return isLoopbackHostname(host);
}

export function isLocalDesktopTarget(
  target: string,
  ctx?: LocalTargetContext
): boolean {
  const trimmed = (target || '').trim();
  const lookup = trimmed || 'local';
  if (ctx?.targets && ctx.targets.length > 0) {
    const match = ctx.targets.find(
      (item) => item.id === lookup || (item.canonicalId && item.canonicalId === lookup)
    );
    if (match && typeof match.local === 'boolean') {
      return match.local;
    }
  }
  if (
    !trimmed ||
    trimmed === 'local' ||
    trimmed.startsWith('virtual:') ||
    trimmed.startsWith('local:virtual:')
  ) {
    return true;
  }
  const hostIds = [ctx?.selfHostId, ctx?.clusterActiveHostId].filter(
    (v): v is string => typeof v === 'string' && v.trim().length > 0
  );
  for (const hid of hostIds) {
    const clean = hid.trim();
    if (trimmed === `host:${clean}` || trimmed.startsWith(`host:${clean}:virtual:`)) {
      return true;
    }
  }
  return false;
}

export function isNodeDesktopTarget(target: string): boolean {
  return (target || '').trim().toLowerCase().startsWith('node:');
}
