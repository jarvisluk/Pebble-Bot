import type { HarnessInfo, SettingsData } from '../types';

export function isHarnessAvailableInMesh(h: HarnessInfo | undefined): boolean {
  if (!h) return false;
  return h.installed === true || Boolean(h.meshInstalledPeers && h.meshInstalledPeers.length > 0);
}

export function installedHarnesses(settings: SettingsData | null | undefined): HarnessInfo[] {
  return (settings?.harnesses || []).filter((h) => isHarnessAvailableInMesh(h));
}

export function harnessDisplayLabel(
  id: string | null | undefined,
  settings: SettingsData | null | undefined
): string {
  const key = (id || '').trim();
  if (!key) return '';
  return settings?.harnesses?.find((h) => h.id === key)?.label || key;
}

export function harnessSelectionLabel(
  id: string,
  settings: SettingsData | null | undefined,
  notInstalledText: string
): string {
  if (!id) return notInstalledText;
  const h = settings?.harnesses?.find((item) => item.id === id);
  const label = h?.label || id;
  return isHarnessAvailableInMesh(h) ? label : `${label} (${notInstalledText})`;
}
