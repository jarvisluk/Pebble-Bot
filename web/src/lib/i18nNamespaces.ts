export const I18N_LAZY_NAMESPACES = [
  'settings',
  'desktop',
  'cluster',
  'projects',
  'memory',
  'context',
  'vault',
  'unbox',
  'routines',
  'tasks',
  'stage',
  'bot',
] as const;

export type I18nLazyNamespace = (typeof I18N_LAZY_NAMESPACES)[number];
export type I18nNamespace = 'core' | I18nLazyNamespace;

export const I18N_NAMESPACES: readonly I18nNamespace[] = ['core', ...I18N_LAZY_NAMESPACES] as const;

/**
 * Keys whose prefix matches a lazy namespace but that are directly referenced
 * in the entry chunk (`index-*.js`) on first paint (sidebar, chat header,
 * composer, banners, stage tab labels, inline errors). Keeping them in `core`
 * guarantees zero flash of raw keys before any lazy chunk loads.
 */
const CORE_KEY_OVERRIDES: ReadonlySet<string> = new Set([
  // bot
  'botFullInfo',
  'botGroupDissolve',
  'botGroupEmptyHint',
  'botGroupNamePh',
  'botGroupNew',
  'botGroupRemoveFrom',
  'botGroupRename',
  'botOnlineToast',
  'botSidebar',
  // context
  'ctxCacheColdLabel',
  'ctxCacheHotRemaining',
  'ctxCompactDividerPending',
  'ctxCompactDividerSummary',
  'ctxCompactNow',
  'ctxCompactNowHint',
  'ctxFillThermalColdTitle',
  'ctxFillThermalHotTitle',
  'ctxFillTitle',
  'ctxRotCleanStart',
  'ctxRotDividerSummary',
  'ctxRotDividerSummarySaved',
  'ctxRotFieldContext',
  'ctxRotFieldHitProb',
  'ctxRotFieldIdleTtl',
  'ctxRotFieldMemory',
  'ctxRotFieldModel',
  'ctxRotFieldReason',
  'ctxRotFieldSaved',
  'ctxRotFieldSeed',
  'ctxRotManualDividerEmpty',
  'ctxRotManualDividerSummary',
  'ctxRotMemChars',
  'ctxRotSeedMeta',
  'ctxRotateFailed',
  'ctxRotateNow',
  'ctxRotateNowHint',
  'ctxRotatingStatus',
  'ctxUsageLabel',
  // desktop
  'deskChatSidebarTitle',
  'deskSelfControlTag',
  'deskTargetFallback',
  'deskTargetSwitched',
  'desktopSetupStarting',
  'remoteDesktop',
  'remoteDesktopTitle',
  // memory (shared ModelPickerField)
  'memClearSearch',
  // routines
  'routineReceiptFrom',
  'rtBannerErrors',
  'rtRunErrorTitle',
  'rtStatusError',
  // settings
  'bgModelOpenModelsSettings',
  'terminalCreateFailed',
  'terminalRun',
  'terminalTargetLabel',
  'terminalTargetLocal',
  'updateBannerText',
  'updateBannerView',
  'updateBarCancel',
  'updateBarDownloading',
  'updateBarDrainHint',
  'updateBarDrainingCount',
  'updateBarDrainingZero',
  'updateBarRestartNow',
  'updateBarRestarting',
  'updateBarTitle',
  'updateBarVerifying',
  'updateBarWaitingIdle',
  'updateConfigSaved',
  'updateErrUnsupported',
  'updateNoticeApplyCancelled',
  'updateNoticeCancelled',
  'updateNoticeExpired',
  'updateNoticeSuperseded',
  'voiceBtnAccessibility',
  'voiceStopDictation',
  'wakeupConfirm',
  'wakeupMenuDesc',
  'wakeupMenuLabel',
  'wakeupModeDep',
  'wakeupModeTimer',
  'wakeupSidebarPending',
  // stage
  'stageAllScreens',
  'stageBrowserReload',
  'stageBrowserTab',
  'stageDesktopTab',
  'stageFilesTab',
  'stageLatestTab',
  'stageNewTab',
  'stageOpenAction',
  'stageOpenWorkspace',
  'stageRippleTab',
  'stageTaskTab',
  'stageTerminalTab',
  // tasks
  'taskActionHostOffline',
  'taskActionResuming',
  'taskActionWaitingDepOffline',
  'taskActionWaitingDeps',
  'taskPermClampedBadge',
  'taskProgressAgo',
  'taskProgressJustNow',
  'taskRoutingSplitSummary',
  // unbox (shared ModelPickerField)
  'ubLoadingModels',
  'ubNoModelsFound',
]);

/**
 * Deterministic, exhaustive classifier mapping every Web i18n key to exactly
 * one namespace. Zero omissions, zero duplicates.
 */
export function classifyI18nKey(key: string): I18nNamespace {
  if (CORE_KEY_OVERRIDES.has(key)) return 'core';
  if (/^(?:desk|desktop|remote)/.test(key)) return 'desktop';
  if (key.startsWith('project')) return 'projects';
  if (key.startsWith('mem')) return 'memory';
  if (key.startsWith('vault')) return 'vault';
  if (/^(?:ctx|cache)/.test(key)) return 'context';
  if (/^(?:ub|unbox)/.test(key)) return 'unbox';
  if (/^(?:rt|routine)/.test(key)) return 'routines';
  if (/^(?:mesh|cluster|lan(?![a-z])|intranet|node|devices|peer|network)/.test(key)) return 'cluster';
  if (/^(?:quota|update|voice|cfg|wakeup|custom|debug|client|terminal|engine|harness|ts|bg|modelOption)/.test(key)) {
    return 'settings';
  }
  if (/^(?:ripple|stage)/.test(key)) return 'stage';
  if (key.startsWith('task')) return 'tasks';
  if (key.startsWith('bot')) return 'bot';
  return 'core';
}

export function isI18nLazyNamespace(val: string): val is I18nLazyNamespace {
  return (I18N_LAZY_NAMESPACES as readonly string[]).includes(val);
}
