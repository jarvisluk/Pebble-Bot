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
 * Returns the set of visible top-level Settings tabs.
 * All top-level Settings categories stay visible in both Focus and Developer modes;
 * Focus mode only tucks away low-level/developer controls inside each page and chat.
 */
export function getVisibleSettingsTabs(_input: VisibleTabsInput): Set<SettingsTab> {
  return new Set<SettingsTab>([
    'general',
    'models',
    'quota',
    'context',
    'memory',
    'projects',
    'vault',
    'routines',
    'desktop',
    'remote',
  ]);
}
