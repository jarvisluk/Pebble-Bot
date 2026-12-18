import type { CustomHarnessConfig, HarnessInfo, SettingsData } from '../types';

export function isHarnessAvailableInMesh(h: HarnessInfo | undefined): boolean {
  if (!h) return false;
  return h.installed === true || Boolean(h.meshInstalledPeers && h.meshInstalledPeers.length > 0);
}

export function installedHarnesses(settings: SettingsData | null | undefined): HarnessInfo[] {
  const harnesses = settings?.harnesses;
  if (!harnesses || harnesses.length === 0) return [];
  const out: HarnessInfo[] = [];
  for (let i = 0; i < harnesses.length; i += 1) {
    const h = harnesses[i];
    if (isHarnessAvailableInMesh(h)) out.push(h);
  }
  return out;
}

export function harnessDisplayLabel(id: string | null | undefined, settings: SettingsData | null | undefined): string {
  const key = (id || '').trim();
  if (!key) return '';
  const harnesses = settings?.harnesses;
  if (harnesses) {
    for (let i = 0; i < harnesses.length; i += 1) {
      if (harnesses[i].id === key) {
        if (harnesses[i].label) return harnesses[i].label;
        break;
      }
    }
  }
  const custom = settings?.customHarnesses;
  if (custom) {
    for (let i = 0; i < custom.length; i += 1) {
      if (custom[i].id === key) {
        const lbl = custom[i].label;
        if (lbl) return lbl;
        break;
      }
    }
  }
  return key;
}

export function harnessSelectionLabel(id: string, settings: SettingsData | null | undefined, notInstalledText: string): string {
  if (!id) return notInstalledText;
  let h: HarnessInfo | undefined;
  const harnesses = settings?.harnesses;
  if (harnesses) {
    for (let i = 0; i < harnesses.length; i += 1) {
      if (harnesses[i].id === id) { h = harnesses[i]; break; }
    }
  }
  let label = h?.label || '';
  if (!label) {
    const custom = settings?.customHarnesses;
    if (custom) {
      for (let i = 0; i < custom.length; i += 1) {
        if (custom[i].id === id) { label = custom[i].label || ''; break; }
      }
    }
  }
  const resolved = label || id;
  return isHarnessAvailableInMesh(h) ? resolved : `${resolved} (${notInstalledText})`;
}

export function parseCustomAcpArgs(raw: string): string[] {
  const trimmed = raw.trim();
  if (!trimmed) return [];
  return trimmed.split(/\s+/).filter(Boolean);
}

export function formatCustomAcpArgs(args?: string[]): string {
  return (args || []).join(' ');
}

export function parseCustomAcpEnv(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const eq = trimmed.indexOf('=');
    if (eq <= 0) continue;
    const key = trimmed.slice(0, eq).trim();
    if (!key) continue;
    out[key] = trimmed.slice(eq + 1);
  }
  return out;
}

export function formatCustomAcpEnv(env?: Record<string, string>): string {
  if (!env) return '';
  return Object.entries(env)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, v]) => `${k}=${v}`)
    .join('\n');
}

export function upsertCustomHarness(
  list: CustomHarnessConfig[],
  entry: CustomHarnessConfig,
  editingId?: string | null
): CustomHarnessConfig[] {
  const targetId = editingId || entry.id;
  const idx = list.findIndex((item) => item.id === targetId);
  if (idx >= 0) {
    return list.map((item, i) => (i === idx ? entry : item));
  }
  return [...list, entry];
}
