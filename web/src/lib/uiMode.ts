import type { ChatDetailFlag, ChatDetailLevel, ResolvedUIMode, SettingsData, SettingsTab, UIModeCategory, UIModeConfig, UIModePreset } from '../types';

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

function isValidChatDetail(v: unknown): v is ChatDetailLevel {
  return v === 'minimal' || v === 'compact' || v === 'standard' || v === 'detailed';
}

function chatFlagsDiffer(level: ChatDetailLevel, flags: Record<ChatDetailFlag, boolean>): boolean {
  const preset = chatDetailPresetFlags(level);
  return ALL_CHAT_DETAIL_FLAGS.some((k) => flags[k] !== preset[k]);
}

export function resolveClientUIMode(settings: SettingsData | null, hostId?: string): ResolvedUIMode {
  if (settings?.resolvedUiMode && settings.resolvedUiMode.chatFlags && (!hostId || !settings.uiMode?.nodeOverrides?.[hostId])) {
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
  };
}

export interface VisibleTabsInput {
  uiMode: ResolvedUIMode;
  hasActiveRoutines?: boolean;
  desktopSharingActive?: boolean;
}

/**
 * Returns the set of visible top-level Settings tabs.
 * All top-level Settings categories stay visible in every mode;
 * the Settings Exposure toggle only controls low-level/developer controls inside each tab.
 */
export function getVisibleSettingsTabs(_input: VisibleTabsInput): Set<SettingsTab> {
  return new Set<SettingsTab>([
    'general',
    'voice',
    'system',
    'models',
    'quota',
    'context',
    'memory',
    'bots',
    'projects',
    'routines',
    'vault',
    'remote',
    'desktop',
  ]);
}
