import type { CustomHarnessConfig, HarnessInfo, SettingsData } from '../types';

const EMPTY_HARNESS_LIST: HarnessInfo[] = [];

interface HarnessSettingsIndex {
  harnessesRef: HarnessInfo[] | undefined;
  harnessesLen: number;
  customRef: CustomHarnessConfig[] | undefined;
  customLen: number;
  byId: Map<string, HarnessInfo>;
  customLabelById: Map<string, string>;
  installed: HarnessInfo[];
}

const harnessIndexCache = new WeakMap<SettingsData, HarnessSettingsIndex>();

function getHarnessIndex(settings: SettingsData | null | undefined): HarnessSettingsIndex | null {
  if (!settings) return null;
  const harnesses = settings.harnesses;
  const custom = settings.customHarnesses;
  const harnessesLen = harnesses ? harnesses.length : 0;
  const customLen = custom ? custom.length : 0;
  const cached = harnessIndexCache.get(settings);
  if (
    cached &&
    cached.harnessesRef === harnesses &&
    cached.harnessesLen === harnessesLen &&
    cached.customRef === custom &&
    cached.customLen === customLen
  ) {
    return cached;
  }
  const byId = new Map<string, HarnessInfo>();
  const installed: HarnessInfo[] = [];
  if (harnesses) {
    for (let i = 0; i < harnessesLen; i += 1) {
      const h = harnesses[i];
      if (!byId.has(h.id)) byId.set(h.id, h);
      if (isHarnessAvailableInMesh(h)) installed.push(h);
    }
  }
  const customLabelById = new Map<string, string>();
  if (custom) {
    for (let i = 0; i < customLen; i += 1) {
      const c = custom[i];
      if (!customLabelById.has(c.id)) customLabelById.set(c.id, c.label || '');
    }
  }
  const entry: HarnessSettingsIndex = {
    harnessesRef: harnesses,
    harnessesLen,
    customRef: custom,
    customLen,
    byId,
    customLabelById,
    installed: installed.length > 0 ? installed : EMPTY_HARNESS_LIST,
  };
  harnessIndexCache.set(settings, entry);
  return entry;
}

export function isHarnessAvailableInMesh(h: HarnessInfo | undefined): boolean {
  if (!h) return false;
  return h.installed === true || Boolean(h.meshInstalledPeers && h.meshInstalledPeers.length > 0);
}

export function installedHarnesses(settings: SettingsData | null | undefined): HarnessInfo[] {
  const index = getHarnessIndex(settings);
  return index ? index.installed : EMPTY_HARNESS_LIST;
}

export function harnessDisplayLabel(id: string | null | undefined, settings: SettingsData | null | undefined): string {
  if (!id) return '';
  const key = id.charCodeAt(0) <= 32 || id.charCodeAt(id.length - 1) <= 32 ? id.trim() : id;
  if (!key) return '';
  const index = getHarnessIndex(settings);
  if (index) {
    const h = index.byId.get(key);
    if (h && h.label) return h.label;
    const customLabel = index.customLabelById.get(key);
    if (customLabel) return customLabel;
  }
  return key;
}

export function harnessSelectionLabel(id: string, settings: SettingsData | null | undefined, notInstalledText: string): string {
  if (!id) return notInstalledText;
  const index = getHarnessIndex(settings);
  const h = index ? index.byId.get(id) : undefined;
  let label = h?.label || '';
  if (!label && index) {
    label = index.customLabelById.get(id) || '';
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
  const len = raw.length;
  let pos = 0;
  while (pos < len) {
    let nl = raw.indexOf('\n', pos);
    const lineEnd = nl < 0 ? len : (nl > pos && raw.charCodeAt(nl - 1) === 13 ? nl - 1 : nl);
    const trimmed = raw.slice(pos, lineEnd).trim();
    pos = nl < 0 ? len : nl + 1;
    if (!trimmed || trimmed.charCodeAt(0) === 35) continue;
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
