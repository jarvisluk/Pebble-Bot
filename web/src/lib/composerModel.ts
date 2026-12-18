import type { BotStatus, HarnessInfo, ModelOptionDescriptor, PermissionMode, SessionContextConfig, SettingsData } from '../types'; export const ALL_PERMISSION_MODES: PermissionMode[] = ['auto', 'ask', 'plan']; export const THINKING_LEVEL_ORDER = ['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'] as const; export type ThinkingLevel = (typeof THINKING_LEVEL_ORDER)[number]; const THINKING_LEVEL_RANK: Record<string, number> = Object.fromEntries(THINKING_LEVEL_ORDER.map((lvl, idx) => [lvl, idx])); const DEFAULT_LEVEL_PREFERENCE: ThinkingLevel[] = ['high', 'medium', 'low', 'xhigh', 'max', 'minimal', 'off']; export interface ModelVariant { level: ThinkingLevel | ''; modelId: string; } export interface GroupedModel { id: string; hasVariants: boolean; variants: ModelVariant[]; defaultModelId: string; } export interface MatchedModelVariant { group: GroupedModel; variant: ModelVariant; }
export function splitThinkingLevelSuffix(rawModel: string | null | undefined): { base: string; level: ThinkingLevel; } | null { const s = (rawModel || '').trim(); if (!s) return null; const sepIdx = Math.max(s.lastIndexOf('-'), s.lastIndexOf(':')); if (sepIdx <= 0 || sepIdx >= s.length - 1) return null; const base = s.slice(0, sepIdx); if (!base || base.endsWith('/')) return null; const suffix = s.slice(sepIdx + 1).toLowerCase(); if (!(suffix in THINKING_LEVEL_RANK)) return null; return { base, level: suffix as ThinkingLevel }; }
export interface ModelCatalogRow { group: GroupedModel; displayName: string; routePrefix: string; searchHaystack: string; }
export interface ModelCatalogIndex { groups: GroupedModel[]; rows: ModelCatalogRow[]; byModelId: Map<string, MatchedModelVariant>; groupIdByModelId: Map<string, string>; exactLowerNames: Set<string>; }
const EMPTY_CATALOG_INDEX: ModelCatalogIndex = { groups: [], rows: [], byModelId: new Map(), groupIdByModelId: new Map(), exactLowerNames: new Set() };
const NO_NAMES_KEY: Readonly<Record<string, string>> = Object.freeze({});
const groupedVariantsCache = new WeakMap<readonly string[], GroupedModel[]>();
const catalogIndexCache = new WeakMap<readonly string[], WeakMap<Readonly<Record<string, string>>, ModelCatalogIndex>>();
export function groupModelVariants(rawModels: readonly string[] | null | undefined): GroupedModel[] {
  if (!rawModels || rawModels.length === 0) return [];
  const cached = groupedVariantsCache.get(rawModels);
  if (cached) return cached;
  const unique: string[] = []; const seen = new Set<string>(); for (const raw of rawModels) { const id = (raw || '').trim(); if (!id || seen.has(id)) continue; seen.add(id); unique.push(id); } if (unique.length === 0) { groupedVariantsCache.set(rawModels, []); return []; } const suffixedByBase = new Map<string, Map<ThinkingLevel, string>>(); const firstRawByBase = new Map<string, string>(); for (const id of unique) { const split = splitThinkingLevelSuffix(id); if (!split) continue; let levelMap = suffixedByBase.get(split.base); if (!levelMap) { levelMap = new Map<ThinkingLevel, string>(); suffixedByBase.set(split.base, levelMap); firstRawByBase.set(split.base, id); } if (!levelMap.has(split.level)) { levelMap.set(split.level, id); } } const mergedBases = new Set<string>(); for (const [base, levelMap] of suffixedByBase.entries()) { if (levelMap.size >= 2) { mergedBases.add(base); } } const out: GroupedModel[] = []; const emittedBases = new Set<string>();
  for (const id of unique) { const split = splitThinkingLevelSuffix(id); const mergedBase = mergedBases.has(id) ? id : split && mergedBases.has(split.base) ? split.base : null; if (mergedBase) { if (emittedBases.has(mergedBase)) continue; emittedBases.add(mergedBase); const levelMap = suffixedByBase.get(mergedBase)!; const variants: ModelVariant[] = []; if (seen.has(mergedBase)) { variants.push({ level: '', modelId: mergedBase }); } for (const lvl of THINKING_LEVEL_ORDER) { const modelId = levelMap.get(lvl); if (modelId) { variants.push({ level: lvl, modelId }); } } let defaultModelId = firstRawByBase.get(mergedBase) || variants[0].modelId; for (const pref of DEFAULT_LEVEL_PREFERENCE) { const hit = levelMap.get(pref); if (hit) { defaultModelId = hit; break; } } out.push({ id: mergedBase, hasVariants: true, variants, defaultModelId }); continue; } out.push({ id, hasVariants: false, variants: [{ level: '', modelId: id }], defaultModelId: id }); }
  groupedVariantsCache.set(rawModels, out);
  return out;
}
export function getModelCatalogIndex(rawModels: readonly string[] | null | undefined, displayNames?: Readonly<Record<string, string>> | null): ModelCatalogIndex {
  if (!rawModels || rawModels.length === 0) return EMPTY_CATALOG_INDEX;
  const namesKey = displayNames ?? NO_NAMES_KEY;
  let byNames = catalogIndexCache.get(rawModels);
  if (byNames) {
    const hit = byNames.get(namesKey);
    if (hit) return hit;
  } else {
    byNames = new WeakMap<Readonly<Record<string, string>>, ModelCatalogIndex>();
    catalogIndexCache.set(rawModels, byNames);
  }
  const groups = groupModelVariants(rawModels);
  if (groups.length === 0) {
    byNames.set(namesKey, EMPTY_CATALOG_INDEX);
    return EMPTY_CATALOG_INDEX;
  }
  const rows: ModelCatalogRow[] = new Array(groups.length);
  const byModelId = new Map<string, MatchedModelVariant>();
  const groupIdByModelId = new Map<string, string>();
  const exactLowerNames = new Set<string>();
  for (let i = 0; i < groups.length; i++) {
    const group = groups[i];
    const displayName = resolveGroupDisplayName(group, displayNames);
    const { prefix: routePrefix } = splitModelRoutePrefix(group.id);
    const parts: string[] = [group.id, displayName];
    exactLowerNames.add(group.id.toLowerCase());
    if (displayName) exactLowerNames.add(displayName.toLowerCase());
    for (const v of group.variants) {
      if (v.modelId !== group.id) parts.push(v.modelId);
      exactLowerNames.add(v.modelId.toLowerCase());
      if (!byModelId.has(v.modelId)) byModelId.set(v.modelId, { group, variant: v });
      if (!groupIdByModelId.has(v.modelId)) groupIdByModelId.set(v.modelId, group.id);
    }
    if (!byModelId.has(group.id)) {
      const def = group.variants.find((v) => v.modelId === group.defaultModelId) || group.variants[0];
      if (def) byModelId.set(group.id, { group, variant: def });
    }
    if (!groupIdByModelId.has(group.id)) groupIdByModelId.set(group.id, group.id);
    rows[i] = { group, displayName, routePrefix, searchHaystack: parts.join('\n').toLowerCase() };
  }
  const index: ModelCatalogIndex = { groups, rows, byModelId, groupIdByModelId, exactLowerNames };
  byNames.set(namesKey, index);
  return index;
}
export function findGroupedModel(groups: readonly GroupedModel[], rawModel: string | null | undefined): MatchedModelVariant | null { const target = (rawModel || '').trim(); if (!target) return null; for (const group of groups) { for (const variant of group.variants) { if (variant.modelId === target) { return { group, variant }; } } } for (const group of groups) { if (group.id === target) { const def = group.variants.find((v) => v.modelId === group.defaultModelId) || group.variants[0]; return { group, variant: def }; } } return null; }
export function pickModelVariant(group: GroupedModel, preferredLevel?: ThinkingLevel | '' | null, query?: string): string { if (!group.hasVariants) return group.defaultModelId; const q = (query || '').trim().toLowerCase(); if (q) { const exactQueryMatches = group.variants.filter((v) => v.modelId.toLowerCase().includes(q) && !group.id.toLowerCase().includes(q)); if (exactQueryMatches.length === 1) { return exactQueryMatches[0].modelId; } } if (preferredLevel) { const matched = group.variants.find((v) => v.level === preferredLevel); if (matched) return matched.modelId; } return group.defaultModelId; }
export function splitCompactModelDisplay(rawModel: string | null | undefined, catalogModels: readonly string[] | null | undefined, fallbackLabel = '', displayNames?: Readonly<Record<string, string>> | null): { label: string; thinkingLevel: ThinkingLevel | null; } { const trimmed = (rawModel || '').trim(); if (!trimmed) { return { label: fallbackLabel, thinkingLevel: null }; } if (catalogModels && catalogModels.length > 0) { const index = getModelCatalogIndex(catalogModels, displayNames); const matched = index.byModelId.get(trimmed); if (matched && matched.group.hasVariants && matched.variant.level) { return { label: resolveGroupDisplayName(matched.group, displayNames) || fallbackLabel, thinkingLevel: matched.variant.level }; } } return { label: formatModelDisplayName(trimmed, displayNames, false) || fallbackLabel, thinkingLevel: null }; }
export function formatCompactModelSummary(rawModel: string | null | undefined, catalogModels: readonly string[] | null | undefined, displayNames?: Readonly<Record<string, string>> | null, t?: (key: string) => string, fallbackLabel = ''): string { const split = splitCompactModelDisplay(rawModel, catalogModels, fallbackLabel, displayNames); if (split.thinkingLevel) { const levelLabel = t ? t(`thinkingLevel_${split.thinkingLevel}`) : split.thinkingLevel; return `${split.label} · ${levelLabel}`; } return split.label; } export interface ResolvedModelCatalog { catalog: readonly string[]; displayNames?: Readonly<Record<string, string>>; matchedHarnessId: string; }
export function resolveCatalogForModel(rawModel: string | null | undefined, harness: string | null | undefined, harnesses: readonly Pick<HarnessInfo, 'id'>[] | null | undefined, models: Readonly<Record<string, readonly string[]>>, modelNames?: Readonly<Record<string, Readonly<Record<string, string>>>>): ResolvedModelCatalog { const h = (harness || '').trim(); if (h) { return { catalog: models[h] || [], displayNames: modelNames?.[h], matchedHarnessId: h }; } const list = harnesses || []; const trimmed = (rawModel || '').trim(); if (trimmed) { for (const info of list) { const cat = models[info.id]; if (cat && cat.length > 0 && getModelCatalogIndex(cat, modelNames?.[info.id]).byModelId.has(trimmed)) { return { catalog: cat, displayNames: modelNames?.[info.id], matchedHarnessId: info.id }; } } } const first = list[0]; if (first) { return { catalog: models[first.id] || [], displayNames: modelNames?.[first.id], matchedHarnessId: first.id }; } return { catalog: [], displayNames: undefined, matchedHarnessId: '' }; } const PAREN_THINKING_RE = /\s*\((?:off|minimal|low|medium|high|xhigh|extra|max)\)\s*$/i; const MODEL_BRAND_TOKENS: Record<string, string> = { gpt: 'GPT', oss: 'OSS', glm: 'GLM', deepseek: 'DeepSeek', minimax: 'MiniMax', chatgpt: 'ChatGPT', openai: 'OpenAI', ai: 'AI', it: 'IT', vl: 'VL', o1: 'o1', o3: 'o3', o4: 'o4', xhigh: 'Extra' }; const SIZE_TOKEN_RE = /^\d+(?:\.\d+)?[bkmt]$/i; const VERSION_PREFIX_TOKEN_RE = /^[vmrk]\d+(?:\.\d+)*$/i; const SHORT_INT_RE = /^\d{1,2}$/; export function stripParenthesizedThinkingLevel(label: string): string { const s = (label || '').trim(); const stripped = s.replace(PAREN_THINKING_RE, '').trim(); return stripped || s; } export function splitModelRoutePrefix(rawModel: string | null | undefined): { prefix: string; tail: string; } { const s = (rawModel || '').trim(); const slashIdx = s.lastIndexOf('/'); if (slashIdx <= 0 || slashIdx >= s.length - 1) { return { prefix: '', tail: s }; } return { prefix: s.slice(0, slashIdx).trim(), tail: s.slice(slashIdx + 1).trim() }; }
const DATE_SUFFIX_RE = /-\d{8}$/;
const TOKEN_SPLIT_RE = /[-_]+/;
const UPPER_CHAR_RE = /[A-Z]/;
const STARTS_DIGIT_RE = /^\d/;
const HUMANIZE_SLUG_CACHE_MAX = 512;
const humanizeSlugCache = new Map<string, string>();
export function humanizeModelSlug(rawModel: string | null | undefined): string {
  if (!rawModel) return '';
  const cached = humanizeSlugCache.get(rawModel);
  if (cached !== undefined) return cached;
  const { tail } = splitModelRoutePrefix(rawModel);
  if (!tail) return '';
  let core = tail.replace(DATE_SUFFIX_RE, '').trim();
  let ctxSuffix = '';
  const atIdx = core.indexOf('@');
  if (atIdx > 0 && atIdx < core.length - 1) {
    ctxSuffix = core.slice(atIdx + 1).trim();
    core = core.slice(0, atIdx).trim();
  }
  const rawTokens = core.split(TOKEN_SPLIT_RE).filter(Boolean);
  let result: string;
  if (rawTokens.length === 0) {
    result = tail;
  } else {
    const formatToken = (tok: string): string => {
      const low = tok.toLowerCase();
      if (low in MODEL_BRAND_TOKENS) return MODEL_BRAND_TOKENS[low];
      if (SIZE_TOKEN_RE.test(tok)) return tok.toUpperCase();
      if (VERSION_PREFIX_TOKEN_RE.test(tok)) return tok[0].toUpperCase() + tok.slice(1);
      if (UPPER_CHAR_RE.test(tok)) return tok;
      return tok[0].toUpperCase() + tok.slice(1);
    };
    let out = '';
    let prevLow = '';
    for (let i = 0; i < rawTokens.length; i++) {
      let tok = rawTokens[i];
      const low = tok.toLowerCase();
      if (SHORT_INT_RE.test(tok) && i + 1 < rawTokens.length && SHORT_INT_RE.test(rawTokens[i + 1]) && prevLow !== 'gpt' && prevLow !== 'glm') {
        tok = `${tok}.${rawTokens[i + 1]}`;
        i += 1;
      }
      const formatted = formatToken(tok);
      if (!out) {
        out = formatted;
      } else if (
        (prevLow === 'gpt' && (STARTS_DIGIT_RE.test(tok) || low === 'oss')) ||
        (prevLow === 'glm' && STARTS_DIGIT_RE.test(tok)) ||
        ((prevLow === 'o1' || prevLow === 'o3' || prevLow === 'o4') && (low === 'mini' || low === 'pro'))
      ) {
        out += '-' + formatted;
      } else {
        out += ' ' + formatted;
      }
      prevLow = low;
    }
    if (ctxSuffix) {
      out += ` (${ctxSuffix.toUpperCase()})`;
    }
    result = out || tail;
  }
  if (humanizeSlugCache.size >= HUMANIZE_SLUG_CACHE_MAX) {
    humanizeSlugCache.clear();
  }
  humanizeSlugCache.set(rawModel, result);
  return result;
}
export function formatModelDisplayName(rawModel: string | null | undefined, displayNames?: Readonly<Record<string, string>> | null, stripThinking = false): string { const trimmed = (rawModel || '').trim(); if (!trimmed) return ''; const direct = displayNames?.[trimmed]?.trim(); if (direct) { return stripThinking ? stripParenthesizedThinkingLevel(direct) : direct; } return humanizeModelSlug(trimmed); } export function resolveGroupDisplayName(group: GroupedModel, displayNames?: Readonly<Record<string, string>> | null): string { if (displayNames) { const direct = displayNames[group.id]?.trim(); if (direct) { return group.hasVariants ? stripParenthesizedThinkingLevel(direct) : direct; } if (group.hasVariants) { const defName = displayNames[group.defaultModelId]?.trim(); if (defName) return stripParenthesizedThinkingLevel(defName); for (const v of group.variants) { const vn = displayNames[v.modelId]?.trim(); if (vn) return stripParenthesizedThinkingLevel(vn); } } } return humanizeModelSlug(group.id); }
export function resolveDefaultModel(globalModel: string, harnessId: string, defaultHarness = ''): string { const g = (globalModel || '').trim(); if (!g) return ''; const h = (harnessId || '').trim(); if (g.includes('/')) { return h === '' || h === 'opencode' || h === 'pi' ? g : ''; } const dh = (defaultHarness || '').trim(); if (dh && h && dh !== h) return ''; return g; } export function resolveExplicitBotModel(bot?: Pick<BotStatus, 'model' | 'modelInherited'> | null): string { if (!bot || bot.modelInherited) return ''; return (bot.model || '').trim(); }
export function resolveHarnessDefaultModel(harnessId: string, settings?: Pick<SettingsData, 'defaultHarness' | 'defaultModel' | 'defaultModels' | 'harnesses'> | null): string { const h = (harnessId || '').trim(); const perHarness = h ? settings?.defaultModels?.[h]?.trim() || '' : ''; if (perHarness) return perHarness; const globalDefault = resolveDefaultModel((settings?.defaultModel || '').trim(), h, (settings?.defaultHarness || '').trim()); if (globalDefault) return globalDefault; const harnessInfo = h ? settings?.harnesses?.find((item) => item.id === h) : undefined; return harnessInfo?.defaultModel?.trim() || ''; }
export function resolveEffectiveBotModel(bot?: Pick<BotStatus, 'harness' | 'model' | 'modelInherited'> | null, settings?: Pick<SettingsData, 'defaultHarness' | 'defaultModel' | 'defaultModels' | 'harnesses'> | null): string { if (!bot) return ''; const explicit = resolveExplicitBotModel(bot); if (explicit) return explicit; const populated = (bot.model || '').trim(); if (populated) return populated; const harness = (bot.harness || settings?.defaultHarness || '').trim(); return resolveHarnessDefaultModel(harness, settings); } export function formatCompactModelName(rawModel: string | null | undefined, fallbackLabel = ''): string { let name = (rawModel || '').trim(); if (!name) return fallbackLabel; const slashIdx = name.lastIndexOf('/'); if (slashIdx !== -1) { const tail = name.slice(slashIdx + 1).trim(); if (tail) { name = tail; } } name = name.replace(/-\d{8}$/, '').trim(); return name || fallbackLabel; }
export function normalizePermissionMode(mode: string | null | undefined): PermissionMode | undefined { const normalized = (mode || '').trim().toLowerCase(); if (normalized === 'edit') return 'ask'; if (normalized === 'auto' || normalized === 'ask' || normalized === 'plan') { return normalized; } return undefined; } export function resolveHarnessPermissionModes(harnessId?: string, harnesses?: HarnessInfo[]): PermissionMode[] { const hInfo = harnesses?.find((h) => h.id === harnessId); const modes = hInfo?.permissions?.modes ?? hInfo?.permissionCapabilities?.modes; if (!modes || modes.length === 0) return ALL_PERMISSION_MODES; const resolved: PermissionMode[] = []; for (const mode of modes) { const canonical = normalizePermissionMode(mode); if (canonical && !resolved.includes(canonical)) { resolved.push(canonical); } } return resolved.length > 0 ? resolved : ALL_PERMISSION_MODES; }
export function harnessSupportsNativeSandbox(harnessId?: string, harnesses?: HarnessInfo[]): boolean { const hInfo = harnesses?.find((h) => h.id === harnessId); if (!hInfo) return false; return Boolean(hInfo.permissions?.supportsNativeSandbox ?? hInfo.permissionCapabilities?.supportsNativeSandbox); } export function clampPermissionMode(mode: PermissionMode | string | null | undefined, availableModes: readonly PermissionMode[] = ALL_PERMISSION_MODES): PermissionMode { const normalizedAvailable: PermissionMode[] = []; for (const candidate of availableModes) { const canonical = normalizePermissionMode(candidate); if (canonical && !normalizedAvailable.includes(canonical)) { normalizedAvailable.push(canonical); } } const modes = normalizedAvailable.length > 0 ? normalizedAvailable : ALL_PERMISSION_MODES; const normalized = normalizePermissionMode(mode); if (normalized && modes.includes(normalized)) return normalized; return modes[0] || 'auto'; }
export function resolveRoutineModelContext(params: { routineHarness?: string; botHarness?: string; botModel?: string; settings?: Pick<SettingsData, 'defaultHarness' | 'defaultModel' | 'defaultModels' | 'harnesses'> | null; }): { effectiveHarness: string; isFollowingBot: boolean; resolvedDefaultModel: string; } { const installed = (params.settings?.harnesses || []).filter((h) => h.installed === true); const trimmedHarness = (params.routineHarness || '').trim(); const isFollowingBot = !trimmedHarness; const botHarness = (params.botHarness || '').trim(); const effectiveHarness = trimmedHarness || botHarness || params.settings?.defaultHarness?.trim() || installed[0]?.id || ''; const harnessDefault = resolveHarnessDefaultModel(effectiveHarness, params.settings); const botModel = (params.botModel || '').trim(); const resolvedDefaultModel = isFollowingBot ? botModel || harnessDefault : harnessDefault; return { effectiveHarness, isFollowingBot, resolvedDefaultModel }; }
const THINKING_OPTION_IDS = new Set(['effort', 'thought_level', 'reasoning_effort', 'thinking_level', 'thinking']);
export function isThinkingOptionId(id?: string | null): boolean { return THINKING_OPTION_IDS.has((id || '').trim().toLowerCase()); }
export function resolveHarnessModelOptions(harnessId?: string, harnesses?: HarnessInfo[]): ModelOptionDescriptor[] { const h = (harnessId || '').trim(); if (!h || !harnesses) return []; return harnesses.find((item) => item.id === h)?.modelOptions ?? []; }
export function normalizeModelOptionsMap(opts?: Record<string, string> | null): Record<string, string> { const out: Record<string, string> = {}; if (!opts) return out; for (const [k, v] of Object.entries(opts)) { const nk = k.trim(); const nv = (v ?? '').trim(); if (nk && nv) out[nk] = nv; } return out; }
export function modelOptionsEqual(a?: Record<string, string> | null, b?: Record<string, string> | null): boolean {
  if (a === b) return true;
  if (!a || !b) {
    const obj = a || b;
    if (!obj) return true;
    for (const k in obj) {
      if (Object.hasOwn(obj, k) && k.trim() && (obj[k] ?? '').trim()) return false;
    }
    return true;
  }
  let countA = 0;
  let needsFallback = false;
  for (const k in a) {
    if (!Object.hasOwn(a, k)) continue;
    const nk = k.trim();
    if (nk !== k) { needsFallback = true; break; }
    const nv = (a[k] ?? '').trim();
    if (!nk || !nv) continue;
    countA += 1;
    if (!Object.hasOwn(b, nk) || (b[nk] ?? '').trim() !== nv) {
      // b might still have an untrimmed key matching nk; check before returning false
      for (const bk in b) {
        if (Object.hasOwn(b, bk) && bk.trim() !== bk) { needsFallback = true; break; }
      }
      if (needsFallback) break;
      return false;
    }
  }
  if (!needsFallback) {
    let countB = 0;
    for (const k in b) {
      if (!Object.hasOwn(b, k)) continue;
      const nk = k.trim();
      if (nk !== k) { needsFallback = true; break; }
      const nv = (b[k] ?? '').trim();
      if (!nk || !nv) continue;
      countB += 1;
    }
    if (!needsFallback) return countA === countB;
  }
  const na = normalizeModelOptionsMap(a);
  const nb = normalizeModelOptionsMap(b);
  const keysA = Object.keys(na);
  const keysB = Object.keys(nb);
  if (keysA.length !== keysB.length) return false;
  return keysA.every((k) => na[k] === nb[k]);
}
export function resolveActiveThinkingOption(modelOptions?: Record<string, string> | null, descriptors?: readonly ModelOptionDescriptor[]): string { if (!modelOptions) return ''; if (descriptors) { for (const d of descriptors) { if (isThinkingOptionId(d.id)) { const v = (modelOptions[d.id] || '').trim(); if (v) return v; } } } for (const [k, v] of Object.entries(modelOptions)) { if (isThinkingOptionId(k) && v && v.trim()) return v.trim(); } return ''; }
export function formatThinkingLevelLabel(level: string, t: (key: string) => string): string { const low = level.trim().toLowerCase(); if (!low) return ''; if (low in THINKING_LEVEL_RANK) return t(`thinkingLevel_${low}`); return level.trim(); }
export const DEFAULT_THINKING_OPTION_DESCRIPTOR: ModelOptionDescriptor = {
  id: 'effort',
  kind: 'select',
  label: 'Thinking level',
  choices: THINKING_LEVEL_ORDER.map((value) => ({ value })),
};
export function ensureThinkingOptionDescriptors(descriptors?: readonly ModelOptionDescriptor[] | null): ModelOptionDescriptor[] {
  const list = descriptors ? [...descriptors] : [];
  if (list.some((d) => isThinkingOptionId(d.id))) return list;
  return [DEFAULT_THINKING_OPTION_DESCRIPTOR, ...list];
}
export function preserveThinkingOptionForHarness(
  prevOptions: Record<string, string> | null | undefined,
  nextHarnessId?: string,
  harnesses?: HarnessInfo[]
): Record<string, string> {
  const activeLevel = resolveActiveThinkingOption(prevOptions);
  if (!activeLevel) return {};
  const nextDescriptors = ensureThinkingOptionDescriptors(resolveHarnessModelOptions(nextHarnessId, harnesses));
  const targetDesc = nextDescriptors.find((d) => isThinkingOptionId(d.id)) ?? DEFAULT_THINKING_OPTION_DESCRIPTOR;
  const choices = targetDesc.choices || [];
  if (choices.length > 0 && !choices.some((c) => c.value.toLowerCase() === activeLevel.toLowerCase())) {
    return {};
  }
  const matchedChoice = choices.find((c) => c.value.toLowerCase() === activeLevel.toLowerCase());
  return { [targetDesc.id]: matchedChoice ? matchedChoice.value : activeLevel };
}
export function resolveHarnessAutoRotate(harnessId: string, sessionContext?: SessionContextConfig | null): boolean { const h = harnessId.trim(); if (h && sessionContext?.harnessAutoRotate && typeof sessionContext.harnessAutoRotate[h] === 'boolean') { return sessionContext.harnessAutoRotate[h]; } return sessionContext?.autoRotate === true; }
