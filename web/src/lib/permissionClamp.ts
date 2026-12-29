import type { BotTask, BotTaskEvent, PermissionClampInfo, PermissionMode } from '../types';

export function parsePermissionClampPayload(raw: unknown): PermissionClampInfo | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const obj = raw as Record<string, unknown>;
  const requestedMode = typeof obj.requestedMode === 'string' ? obj.requestedMode.trim() : '';
  const effectiveMode = typeof obj.effectiveMode === 'string' ? obj.effectiveMode.trim() : '';
  if (!requestedMode || !effectiveMode) return null;
  return {
    requestedMode,
    effectiveMode,
    ceilingMode: typeof obj.ceilingMode === 'string' ? obj.ceilingMode.trim() : undefined,
    deviceId: typeof obj.deviceId === 'string' ? obj.deviceId.trim() : undefined,
    deviceName: typeof obj.deviceName === 'string' ? obj.deviceName.trim() : undefined,
    reason: typeof obj.reason === 'string' ? obj.reason.trim() : undefined,
  };
}

export function resolveTaskPermissionClamp(
  task?: Pick<BotTask, 'permissionClamp'> | null,
  events?: readonly BotTaskEvent[] | null,
): PermissionClampInfo | null {
  const fromTask = parsePermissionClampPayload(task?.permissionClamp);
  if (fromTask) return fromTask;
  if (Array.isArray(events)) {
    for (let i = events.length - 1; i >= 0; i -= 1) {
      const ev = events[i];
      if (ev.eventType === 'permission_clamped') {
        const parsed = parsePermissionClampPayload(ev.payload);
        if (parsed) return parsed;
      }
    }
  }
  return null;
}

function localizedPermMode(
  mode: PermissionMode | string,
  t: (k: string, vars?: Record<string, string | number>) => string,
): string {
  const clean = String(mode || '').trim().toLowerCase();
  if (!clean) return '';
  const key = `permMode_${clean}`;
  const label = t(key);
  return label !== key ? label : clean;
}

export function formatPermissionClampBannerText(
  clamp: PermissionClampInfo,
  t: (k: string, vars?: Record<string, string | number>) => string,
): string {
  const requested = localizedPermMode(clamp.requestedMode, t);
  const effective = localizedPermMode(clamp.effectiveMode, t);
  if (clamp.reason === 'parent_task_ceiling') {
    return t('taskPermClampedParentBanner', { requested, effective });
  }
  const device = (clamp.deviceName || clamp.deviceId || '').trim() || 'device';
  return t('taskPermClampedBanner', { device, requested, effective });
}

export function formatPermissionClampDetailText(
  clamp: PermissionClampInfo,
  t: (k: string, vars?: Record<string, string | number>) => string,
): string {
  const requested = localizedPermMode(clamp.requestedMode, t);
  const effective = localizedPermMode(clamp.effectiveMode, t);
  if (clamp.reason === 'parent_task_ceiling') {
    return t('taskPermClampedParentBanner', { requested, effective });
  }
  const device = (clamp.deviceName || clamp.deviceId || '').trim() || 'device';
  return t('taskPermClampedDetail', { effective, requested, device });
}

export function formatPermissionClampBadgeText(
  clamp: PermissionClampInfo,
  t: (k: string, vars?: Record<string, string | number>) => string,
): string {
  const effective = localizedPermMode(clamp.effectiveMode, t);
  return t('taskPermClampedBadge', { effective });
}
