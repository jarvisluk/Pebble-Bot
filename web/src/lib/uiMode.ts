import type { ChatDetailFlag, ChatDetailLevel, ResolvedUIMode, SettingsData, SettingsTab, UIModeCategory, UIModeConfig, UIModePreset } from '../types';

export const LOCAL_CHAT_DETAIL_STORAGE_KEY = 'pebble.chatDetail.local.v1';
export const LOCAL_CHAT_DETAIL_EVENT = 'pebble:local-chat-detail-changed';

export interface LocalChatDetailPref {
  chatDetail: ChatDetailLevel;
  chatFlags?: Partial<Record<ChatDetailFlag, boolean>>;
  baseGlobalUpdatedAt: string;
}

export const ALL_CHAT_DETAIL_LEVELS: ChatDetailLevel[] = [
  'minimal',
  'compact',
  'standard',
  'detailed',
];

export const ALL_CHAT_DETAIL_FLAGS: ChatDetailFlag[] = [
  'tools',
  'thinking',
  'subagents',
  'usageMetrics',
  'contextCache',
  'devChips',
];

export const ALL_UI_MODE_CATEGORIES: UIModeCategory[] = [
  'chat',
  'aiSafety',
  'usageCost',
  'memoryEngine',
  'devicesNet',
  'toolsRoutines',
  'devDiag',
];

export interface ChatDetailLevelMeta {
  id: ChatDetailLevel;
  labelKey: string;
  descKey: string;
}

export const CHAT_DETAIL_LEVEL_META: ChatDetailLevelMeta[] = [
  { id: 'minimal', labelKey: 'chatDetailMinimal', descKey: 'chatDetailMinimalDesc' },
  { id: 'compact', labelKey: 'chatDetailCompact', descKey: 'chatDetailCompactDesc' },
  { id: 'standard', labelKey: 'chatDetailStandard', descKey: 'chatDetailStandardDesc' },
  { id: 'detailed', labelKey: 'chatDetailDetailed', descKey: 'chatDetailDetailedDesc' },
];

export interface ChatDetailFlagMeta {
  id: ChatDetailFlag;
  labelKey: string;
  descKey: string;
}

export const CHAT_DETAIL_FLAG_META: ChatDetailFlagMeta[] = [
  { id: 'tools', labelKey: 'chatDetailFlagTools', descKey: 'chatDetailFlagToolsDesc' },
  { id: 'thinking', labelKey: 'chatDetailFlagThinking', descKey: 'chatDetailFlagThinkingDesc' },
  { id: 'subagents', labelKey: 'chatDetailFlagSubagents', descKey: 'chatDetailFlagSubagentsDesc' },
  { id: 'usageMetrics', labelKey: 'chatDetailFlagUsageMetrics', descKey: 'chatDetailFlagUsageMetricsDesc' },
  { id: 'contextCache', labelKey: 'chatDetailFlagContextCache', descKey: 'chatDetailFlagContextCacheDesc' },
  { id: 'devChips', labelKey: 'chatDetailFlagDevChips', descKey: 'chatDetailFlagDevChipsDesc' },
];

export function chatDetailPresetFlags(level: ChatDetailLevel): Record<ChatDetailFlag, boolean> {
  switch (level) {
    case 'minimal':
      return { tools: false, thinking: false, subagents: false, usageMetrics: false, contextCache: false, devChips: false };
    case 'standard':
      return { tools: true, thinking: true, subagents: true, usageMetrics: true, contextCache: true, devChips: false };
    case 'detailed':
      return { tools: true, thinking: true, subagents: true, usageMetrics: true, contextCache: true, devChips: true };
    default: // compact
      return { tools: true, thinking: false, subagents: true, usageMetrics: false, contextCache: false, devChips: false };
  }
}

export function isValidChatDetail(v: unknown): v is ChatDetailLevel {
  return v === 'minimal' || v === 'compact' || v === 'standard' || v === 'detailed';
}

function chatFlagsDiffer(level: ChatDetailLevel, flags: Record<ChatDetailFlag, boolean>): boolean {
  const preset = chatDetailPresetFlags(level);
  return ALL_CHAT_DETAIL_FLAGS.some((k) => flags[k] !== preset[k]);
}

/**
 * Returns true when serverUpdatedAt is strictly newer than baseGlobalUpdatedAt.
 * Handles RFC3339Nano timestamps safely (including sub-ms nanosecond bumps).
 */
export function isGlobalUIModeNewer(serverUpdatedAt: string, baseGlobalUpdatedAt: string): boolean {
  const srv = serverUpdatedAt.trim();
  const base = baseGlobalUpdatedAt.trim();
  if (!srv) return false;
  if (!base) return true;
  if (srv === base) return false;
  const srvMs = Date.parse(srv);
  const baseMs = Date.parse(base);
  if (!Number.isNaN(srvMs) && !Number.isNaN(baseMs)) {
    if (srvMs !== baseMs) return srvMs > baseMs;
    // Same millisecond: compare fractional nanoseconds numerically.
    const frac = (iso: string): string => {
      const m = iso.match(/\.(\d+)/);
      return (m ? m[1] : '').padEnd(9, '0').slice(0, 9);
    };
    return frac(srv) > frac(base);
  }
  return srv > base;
}

export function notifyLocalChatDetailChanged(): void {
  try {
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
      window.dispatchEvent(new Event(LOCAL_CHAT_DETAIL_EVENT));
    }
  } catch {}
}

export function loadLocalChatDetail(): LocalChatDetailPref | null {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return null;
    const raw = window.localStorage.getItem(LOCAL_CHAT_DETAIL_STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<LocalChatDetailPref> | null;
    if (!parsed || !isValidChatDetail(parsed.chatDetail)) return null;
    const cleanFlags: Partial<Record<ChatDetailFlag, boolean>> = {};
    if (parsed.chatFlags && typeof parsed.chatFlags === 'object') {
      for (const k of ALL_CHAT_DETAIL_FLAGS) {
        if (typeof parsed.chatFlags[k] === 'boolean') {
          cleanFlags[k] = Boolean(parsed.chatFlags[k]);
        }
      }
    }
    return {
      chatDetail: parsed.chatDetail,
      ...(Object.keys(cleanFlags).length > 0 ? { chatFlags: cleanFlags } : {}),
      baseGlobalUpdatedAt: typeof parsed.baseGlobalUpdatedAt === 'string' ? parsed.baseGlobalUpdatedAt.trim() : '',
    };
  } catch {
    return null;
  }
}

export function saveLocalChatDetail(pref: LocalChatDetailPref): void {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      window.localStorage.setItem(LOCAL_CHAT_DETAIL_STORAGE_KEY, JSON.stringify(pref));
    }
  } catch {}
  notifyLocalChatDetailChanged();
}

export function clearLocalChatDetail(): void {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      window.localStorage.removeItem(LOCAL_CHAT_DETAIL_STORAGE_KEY);
    }
  } catch {}
  notifyLocalChatDetailChanged();
}

function resolveServerUIMode(settings: SettingsData | null, hostId?: string): ResolvedUIMode {
  const globalUpdatedAt = (settings?.resolvedUiMode?.globalUpdatedAt || settings?.uiMode?.updatedAt || '').trim();
  if (settings?.resolvedUiMode && settings.resolvedUiMode.chatFlags && (!hostId || !settings.uiMode?.nodeOverrides?.[hostId])) {
    return {
      ...settings.resolvedUiMode,
      chatFlags: { ...settings.resolvedUiMode.chatFlags },
      categories: { ...settings.resolvedUiMode.categories },
      globalUpdatedAt,
      isLocalOverride: false,
    };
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

  let chatDetail: ChatDetailLevel = isValidChatDetail(u?.chatDetail)
    ? u.chatDetail
    : mode === 'developer'
      ? 'detailed'
      : 'compact';
  let chatFlags: Record<ChatDetailFlag, boolean> = chatDetailPresetFlags(chatDetail);
  if (!isValidChatDetail(u?.chatDetail) && (!u?.chatFlags || Object.keys(u.chatFlags).length === 0)) {
    if (typeof u?.categories?.usageCost === 'boolean') {
      chatFlags.usageMetrics = u.categories.usageCost;
      chatFlags.contextCache = u.categories.usageCost;
    }
    if (typeof u?.categories?.chat === 'boolean') {
      chatFlags.devChips = u.categories.chat;
    }
  }
  if (u?.chatFlags) {
    for (const k of ALL_CHAT_DETAIL_FLAGS) {
      if (typeof u.chatFlags[k] === 'boolean') chatFlags[k] = Boolean(u.chatFlags[k]);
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
      if (!isValidChatDetail(ov.chatDetail)) {
        chatDetail = mode === 'developer' ? 'detailed' : 'compact';
        chatFlags = chatDetailPresetFlags(chatDetail);
      }
    }
    if (ov.categories) {
      for (const k of ALL_UI_MODE_CATEGORIES) {
        if (typeof ov.categories[k] === 'boolean') cats[k] = Boolean(ov.categories[k]);
      }
    }
    if (isValidChatDetail(ov.chatDetail)) {
      chatDetail = ov.chatDetail;
      chatFlags = chatDetailPresetFlags(chatDetail);
    } else if (!ov.chatFlags || Object.keys(ov.chatFlags).length === 0) {
      if (typeof ov.categories?.usageCost === 'boolean') {
        chatFlags.usageMetrics = ov.categories.usageCost;
        chatFlags.contextCache = ov.categories.usageCost;
      }
      if (typeof ov.categories?.chat === 'boolean') {
        chatFlags.devChips = ov.categories.chat;
      }
    }
    if (ov.chatFlags) {
      for (const k of ALL_CHAT_DETAIL_FLAGS) {
        if (typeof ov.chatFlags[k] === 'boolean') chatFlags[k] = Boolean(ov.chatFlags[k]);
      }
    }
  }

  cats.usageCost = chatFlags.usageMetrics || chatFlags.contextCache;
  cats.chat = chatFlags.devChips;
  const showDeveloperSettings = mode === 'developer' || cats.devDiag;

  return {
    mode,
    showDeveloperSettings,
    chatDetail,
    chatFlags,
    chatCustom: chatFlagsDiffer(chatDetail, chatFlags),
    categories: cats,
    isOverridden,
    legacyAutoDetected: Boolean(u?.legacyAutoDetected),
    globalUpdatedAt,
    isLocalOverride: false,
  };
}

export function resolveClientUIMode(
  settings: SettingsData | null,
  hostId?: string,
  localPrefOverride?: LocalChatDetailPref | null,
): ResolvedUIMode {
  const base = resolveServerUIMode(settings, hostId);
  const localPref = localPrefOverride !== undefined ? localPrefOverride : loadLocalChatDetail();
  if (!localPref) return base;

  const serverUpdatedAt = base.globalUpdatedAt || '';
  if (isGlobalUIModeNewer(serverUpdatedAt, localPref.baseGlobalUpdatedAt)) {
    // Another device explicitly synced a newer global default; converge cleanly.
    if (localPrefOverride === undefined) {
      try {
        if (typeof window !== 'undefined' && window.localStorage) {
          window.localStorage.removeItem(LOCAL_CHAT_DETAIL_STORAGE_KEY);
        }
      } catch {}
    }
    return base;
  }

  const nextFlags = chatDetailPresetFlags(localPref.chatDetail);
  if (localPref.chatFlags) {
    for (const k of ALL_CHAT_DETAIL_FLAGS) {
      if (typeof localPref.chatFlags[k] === 'boolean') {
        nextFlags[k] = Boolean(localPref.chatFlags[k]);
      }
    }
  }
  const nextCats: Record<UIModeCategory, boolean> = {
    ...base.categories,
    usageCost: nextFlags.usageMetrics || nextFlags.contextCache,
    chat: nextFlags.devChips,
  };

  return {
    ...base,
    chatDetail: localPref.chatDetail,
    chatFlags: nextFlags,
    chatCustom: chatFlagsDiffer(localPref.chatDetail, nextFlags),
    categories: nextCats,
    isLocalOverride: true,
  };
}

export interface VisibleTabsInput {
  uiMode: ResolvedUIMode;
  hasActiveRoutines?: boolean;
  desktopSharingActive?: boolean;
}

/**
 * Returns the set of visible top-level Settings tabs.
 * All 4 scope groups and 11 top-level Settings tabs stay visible;
 * low-level diagnostics & developer tools live cleanly in the dedicated 'diagnostics' tab.
 */
export function getVisibleSettingsTabs(_input: VisibleTabsInput): Set<SettingsTab> {
  return new Set<SettingsTab>([
    'local',
    'chat',
    'voice',
    'models',
    'memory',
    'bots',
    'projects',
    'routines',
    'vault',
    'devices',
    'diagnostics',
  ]);
}
