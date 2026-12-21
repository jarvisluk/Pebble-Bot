import type { ResolvedUIMode, SettingsData, SettingsTab, UIModeCategory, UIModeConfig, UIModePreset } from '../types';

export const ALL_UI_MODE_CATEGORIES: UIModeCategory[] = [
  'chat',
  'aiSafety',
  'usageCost',
  'memoryEngine',
  'devicesNet',
  'toolsRoutines',
  'devDiag',
];

export interface UIModeCategoryMeta {
  id: UIModeCategory;
  labelKey: string;
  descKey: string;
}

export const UI_MODE_CATEGORY_META: UIModeCategoryMeta[] = [
  { id: 'chat', labelKey: 'uiModeCatChat', descKey: 'uiModeCatChatDesc' },
  { id: 'aiSafety', labelKey: 'uiModeCatAiSafety', descKey: 'uiModeCatAiSafetyDesc' },
  { id: 'usageCost', labelKey: 'uiModeCatUsageCost', descKey: 'uiModeCatUsageCostDesc' },
  { id: 'memoryEngine', labelKey: 'uiModeCatMemoryEngine', descKey: 'uiModeCatMemoryEngineDesc' },
  { id: 'devicesNet', labelKey: 'uiModeCatDevicesNet', descKey: 'uiModeCatDevicesNetDesc' },
  { id: 'toolsRoutines', labelKey: 'uiModeCatToolsRoutines', descKey: 'uiModeCatToolsRoutinesDesc' },
  { id: 'devDiag', labelKey: 'uiModeCatDevDiag', descKey: 'uiModeCatDevDiagDesc' },
];

export function resolveClientUIMode(settings: SettingsData | null, hostId?: string): ResolvedUIMode {
  if (settings?.resolvedUiMode && (!hostId || !settings.uiMode?.nodeOverrides?.[hostId])) {
    return settings.resolvedUiMode;
  }
  const u: UIModeConfig | undefined = settings?.uiMode;
  const cats: Record<UIModeCategory, boolean> = {
    chat: false,
    aiSafety: false,
    usageCost: false,
    memoryEngine: false,
    devicesNet: false,
    toolsRoutines: false,
    devDiag: false,
  };
  let mode: UIModePreset = u?.mode === 'developer' ? 'developer' : 'focus';
  const baseVal = mode === 'developer';
  for (const k of ALL_UI_MODE_CATEGORIES) cats[k] = baseVal;
  if (u?.categories) {
    for (const k of ALL_UI_MODE_CATEGORIES) {
      if (typeof u.categories[k] === 'boolean') cats[k] = Boolean(u.categories[k]);
    }
  }
  let isOverridden = false;
  if (hostId && u?.nodeOverrides?.[hostId]) {
    isOverridden = true;
    const ov = u.nodeOverrides[hostId];
    if (ov.mode === 'focus' || ov.mode === 'developer') {
      mode = ov.mode;
      const ovBase = mode === 'developer';
      for (const k of ALL_UI_MODE_CATEGORIES) cats[k] = ovBase;
    }
    if (ov.categories) {
      for (const k of ALL_UI_MODE_CATEGORIES) {
        if (typeof ov.categories[k] === 'boolean') cats[k] = Boolean(ov.categories[k]);
      }
    }
  }
  return {
    mode,
    categories: cats,
    isOverridden,
    legacyAutoDetected: Boolean(u?.legacyAutoDetected),
  };
}

export interface VisibleTabsInput {
  uiMode: ResolvedUIMode;
  hasActiveRoutines?: boolean;
  desktopSharingActive?: boolean;
}

/**
 * Returns the exact set of visible Settings tabs for the resolved UI mode.
 * Always keeps core safe tabs visible: general, models, memory, remote.
 * Conditionally surfaces routines when active tasks exist, and desktop when sharing is active.
 */
export function getVisibleSettingsTabs(input: VisibleTabsInput): Set<SettingsTab> {
  const { uiMode, hasActiveRoutines = false, desktopSharingActive = false } = input;
  const c = uiMode.categories;
  const tabs = new Set<SettingsTab>(['general', 'models', 'memory', 'remote']);
  if (c.usageCost) tabs.add('quota');
  if (c.devDiag) {
    tabs.add('context');
    tabs.add('projects');
    tabs.add('vault');
  }
  if (c.toolsRoutines || hasActiveRoutines) tabs.add('routines');
  if (c.devicesNet || desktopSharingActive) tabs.add('desktop');
  return tabs;
}
