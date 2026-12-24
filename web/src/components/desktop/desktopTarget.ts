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
