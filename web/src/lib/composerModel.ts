import type { BotPermissionModeValue, BotStatus, HarnessInfo, ModelOptionChoice, ModelOptionDescriptor, PermissionMode, SessionContextConfig, SettingsData } from '../types';

export const ALL_PERMISSION_MODES: PermissionMode[] = ['auto', 'ask', 'plan'];
export const THINKING_LEVEL_ORDER = ['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'] as const;
export type ThinkingLevel = (typeof THINKING_LEVEL_ORDER)[number];
export type NormalizedThinkingLevel = ThinkingLevel | 'auto' | 'default';

const THINKING_LEVEL_RANK: Record<string, number> = Object.fromEntries(
  THINKING_LEVEL_ORDER.map((lvl, idx) => [lvl, idx])
);
const DEFAULT_LEVEL_PREFERENCE: ThinkingLevel[] = ['high', 'medium', 'low', 'xhigh', 'max', 'minimal', 'off'];

export function normalizeThinkingLevel(raw?: string | null): NormalizedThinkingLevel | null {
  const trimmed = fastTrim(raw);
  if (!trimmed) return null;
  const norm = trimmed
    .toLowerCase()
    .replace(/[\s-]+/g, '_')
    .replace(/_+/g, '_');
  switch (norm) {
    case 'off':
    case 'none':
    case 'disabled':
    case 'false':
    case '0':
      return 'off';
    case 'auto':
    case 'adaptive':
      return 'auto';
    case 'default':
      return 'default';
    case 'minimal':
    case 'min':
    case 'lowest':
      return 'minimal';
    case 'low':
      return 'low';
    case 'medium':
    case 'med':
    case 'moderate':
    case 'normal':
    case 'standard':
      return 'medium';
    case 'high':
      return 'high';
    case 'xhigh':
    case 'extra_high':
    case 'extrahigh':
    case 'extra':
    case 'x_high':
    case 'very_high':
    case 'veryhigh':
      return 'xhigh';
    case 'max':
    case 'maximum':
    case 'highest':
    case 'ultra':
      return 'max';
    default:
      return null;
  }
}

export function extractParenthesizedThinkingLevel(
  label: string
): { stripped: string; level: NormalizedThinkingLevel } | null {
  const s = fastTrim(label);
  const len = s.length;
  if (len < 5 || s.charCodeAt(len - 1) !== 41) return null; // ')'
  const openIdx = s.lastIndexOf('(');
  if (openIdx <= 0) return null;
  const inside = s.slice(openIdx + 1, len - 1);
  if (inside.length < 2 || inside.length > 20) return null;
  const level = normalizeThinkingLevel(inside);
  if (!level) return null;
  const stripped = fastTrim(s.slice(0, openIdx));
  if (!stripped) return null;
  return { stripped, level };
}

function splitUnmatchedThinkingSuffix(
  rawModel: string | null | undefined
): { base: string; level: NormalizedThinkingLevel } | null {
  const s = fastTrim(rawModel);
  if (s.length < 4) return null;
  const lower = s.toLowerCase();
  const compoundDashSuffixes = ['-extra-high', '-extra_high', '-very-high', '-very_high'];
  for (let i = 0; i < compoundDashSuffixes.length; i++) {
    const suf = compoundDashSuffixes[i];
    if (lower.endsWith(suf) && s.length > suf.length) {
      const base = fastTrim(s.slice(0, s.length - suf.length));
      if (base && !base.endsWith('/')) return { base, level: 'xhigh' };
    }
  }
  const colonIdx = s.lastIndexOf(':');
  if (colonIdx > 0 && colonIdx < s.length - 1 && s.charCodeAt(colonIdx - 1) !== 47) {
    const norm = normalizeThinkingLevel(s.slice(colonIdx + 1));
    if (norm && norm !== 'default') {
      const base = fastTrim(s.slice(0, colonIdx));
      if (base) return { base, level: norm };
    }
  }
  const dashIdx = s.lastIndexOf('-');
  if (dashIdx > 0 && dashIdx < s.length - 1 && s.charCodeAt(dashIdx - 1) !== 47) {
    const rawSuf = s.slice(dashIdx + 1).toLowerCase();
    // Avoid false-positives on dash-suffixed model names like qwen-max / deepseek-v4.1-flash-max / router-auto.
    if (
      rawSuf === 'off' ||
      rawSuf === 'none' ||
      rawSuf === 'minimal' ||
      rawSuf === 'low' ||
      rawSuf === 'medium' ||
      rawSuf === 'high' ||
      rawSuf === 'xhigh' ||
      rawSuf === 'extra_high' ||
      rawSuf === 'extrahigh'
    ) {
      const norm = normalizeThinkingLevel(rawSuf);
      const base = fastTrim(s.slice(0, dashIdx));
      if (norm && base) return { base, level: norm };
    }
  }
  return null;
}

export interface ModelVariant {
  level: ThinkingLevel | '';
  modelId: string;
}

export interface GroupedModel {
  id: string;
  hasVariants: boolean;
  variants: ModelVariant[];
  defaultModelId: string;
}

export interface MatchedModelVariant {
  group: GroupedModel;
  variant: ModelVariant;
}

export interface ModelCatalogRow {
  group: GroupedModel;
  displayName: string;
  routePrefix: string;
  searchHaystack: string;
}

export interface ModelCatalogIndex {
  groups: GroupedModel[];
  rows: ModelCatalogRow[];
  byModelId: Map<string, MatchedModelVariant>;
  groupIdByModelId: Map<string, string>;
  displayNameByGroupId: Map<string, string>;
  rowIndexByGroupId: Map<string, number>;
  exactLowerNames: Set<string>;
}

const EMPTY_CATALOG_INDEX: ModelCatalogIndex = {
  groups: [],
  rows: [],
  byModelId: new Map(),
  groupIdByModelId: new Map(),
  displayNameByGroupId: new Map(),
  rowIndexByGroupId: new Map(),
  exactLowerNames: new Set(),
};

const NO_NAMES_KEY: Readonly<Record<string, string>> = Object.freeze({});
const groupedVariantsCache = new WeakMap<readonly string[], GroupedModel[]>();
const catalogIndexCache = new WeakMap<readonly string[], WeakMap<Readonly<Record<string, string>>, ModelCatalogIndex>>();

const HUMANIZE_CACHE_MAX = 4096;
const humanizeSlugCache = new Map<string, string>();

const MODEL_BRAND_TOKENS: Record<string, string> = {
  gpt: 'GPT',
  oss: 'OSS',
  glm: 'GLM',
  deepseek: 'DeepSeek',
  minimax: 'MiniMax',
  chatgpt: 'ChatGPT',
  openai: 'OpenAI',
  ai: 'AI',
  it: 'IT',
  vl: 'VL',
  o1: 'o1',
  o3: 'o3',
  o4: 'o4',
  xhigh: 'Extra',
};

function fastTrim(raw: string | null | undefined): string {
  if (!raw) return '';
  const len = raw.length;
  if (len === 0) return '';
  if (raw.charCodeAt(0) > 32 && raw.charCodeAt(len - 1) > 32) return raw;
  return raw.trim();
}

function isDigitCode(c: number): boolean {
  return c >= 48 && c <= 57;
}

function stripTrailingEightDigitDate(s: string): string {
  const len = s.length;
  if (len < 9 || s.charCodeAt(len - 9) !== 45) return s; // '-'
  for (let i = len - 8; i < len; i++) {
    if (!isDigitCode(s.charCodeAt(i))) return s;
  }
  return fastTrim(s.slice(0, len - 9));
}

function isShortIntToken(tok: string): boolean {
  const len = tok.length;
  if (len === 1) return isDigitCode(tok.charCodeAt(0));
  if (len === 2) return isDigitCode(tok.charCodeAt(0)) && isDigitCode(tok.charCodeAt(1));
  return false;
}

function isSizeToken(tok: string): boolean {
  const len = tok.length;
  if (len < 2) return false;
  const last = tok.charCodeAt(len - 1) | 32; // lowercase ASCII
  if (last !== 98 && last !== 107 && last !== 109 && last !== 116) return false; // b, k, m, t
  let i = 0;
  if (!isDigitCode(tok.charCodeAt(0))) return false;
  while (i < len - 1 && isDigitCode(tok.charCodeAt(i))) i++;
  if (i === len - 1) return true;
  if (tok.charCodeAt(i) !== 46) return false; // '.'
  i++;
  if (i >= len - 1 || !isDigitCode(tok.charCodeAt(i))) return false;
  while (i < len - 1 && isDigitCode(tok.charCodeAt(i))) i++;
  return i === len - 1;
}

function isVersionPrefixToken(tok: string): boolean {
  const len = tok.length;
  if (len < 2) return false;
  const first = tok.charCodeAt(0) | 32;
  if (first !== 118 && first !== 109 && first !== 114 && first !== 107) return false; // v, m, r, k
  let i = 1;
  if (!isDigitCode(tok.charCodeAt(i))) return false;
  while (i < len) {
    if (isDigitCode(tok.charCodeAt(i))) {
      i++;
      continue;
    }
    if (tok.charCodeAt(i) === 46) {
      i++;
      if (i >= len || !isDigitCode(tok.charCodeAt(i))) return false;
      continue;
    }
    return false;
  }
  return true;
}

function hasUpperAscii(tok: string): boolean {
  for (let i = 0; i < tok.length; i++) {
    const c = tok.charCodeAt(i);
    if (c >= 65 && c <= 90) return true;
  }
  return false;
}

function formatSlugToken(tok: string): string {
  const low = tok.toLowerCase();
  const brand = MODEL_BRAND_TOKENS[low];
  if (brand !== undefined) return brand;
  if (isSizeToken(tok)) return tok.toUpperCase();
  if (isVersionPrefixToken(tok)) return tok[0].toUpperCase() + tok.slice(1);
  if (hasUpperAscii(tok)) return tok;
  return tok[0].toUpperCase() + tok.slice(1);
}

export function splitThinkingLevelSuffix(
  rawModel: string | null | undefined
): { base: string; level: ThinkingLevel } | null {
  const s = fastTrim(rawModel);
  const len = s.length;
  // Minimum valid: "a-off" (len 5). Max suffix is "minimal" (len 7).
  if (len < 5) return null;
  // Valid thinking suffixes (off, minimal, low, medium, high, xhigh, max) only end in f, l, w, m, h, x.
  const last = s.charCodeAt(len - 1) | 32;
  if (last !== 102 && last !== 108 && last !== 119 && last !== 109 && last !== 104 && last !== 120) {
    return null;
  }
  const minSep = Math.max(1, len - 8);
  const maxSep = len - 4;
  let sepIdx = -1;
  for (let i = len - 1; i >= minSep; i--) {
    const c = s.charCodeAt(i);
    if (c === 45 || c === 58) {
      // '-' or ':'
      sepIdx = i;
      break;
    }
  }
  if (sepIdx < 1 || sepIdx > maxSep) return null;
  if (s.charCodeAt(sepIdx - 1) === 47) return null; // '/'
  const suffix = s.slice(sepIdx + 1).toLowerCase();
  if (!(suffix in THINKING_LEVEL_RANK)) return null;
  return { base: s.slice(0, sepIdx), level: suffix as ThinkingLevel };
}

export function groupModelVariants(rawModels: readonly string[] | null | undefined): GroupedModel[] {
  if (!rawModels || rawModels.length === 0) return [];
  const cached = groupedVariantsCache.get(rawModels);
  if (cached) return cached;

  const unique: string[] = [];
  const seen = new Set<string>();
  for (let i = 0; i < rawModels.length; i++) {
    const id = fastTrim(rawModels[i]);
    if (!id || seen.has(id)) continue;
    seen.add(id);
    unique.push(id);
  }
  if (unique.length === 0) {
    const empty: GroupedModel[] = [];
    groupedVariantsCache.set(rawModels, empty);
    return empty;
  }

  const splits: ({ base: string; level: ThinkingLevel } | null)[] = new Array(unique.length);
  const suffixedByBase = new Map<string, Map<ThinkingLevel, string>>();
  const firstRawByBase = new Map<string, string>();
  for (let i = 0; i < unique.length; i++) {
    const id = unique[i];
    const split = splitThinkingLevelSuffix(id);
    splits[i] = split;
    if (!split) continue;
    let levelMap = suffixedByBase.get(split.base);
    if (!levelMap) {
      levelMap = new Map<ThinkingLevel, string>();
      suffixedByBase.set(split.base, levelMap);
      firstRawByBase.set(split.base, id);
    }
    if (!levelMap.has(split.level)) {
      levelMap.set(split.level, id);
    }
  }

  const mergedBases = new Set<string>();
  for (const [base, levelMap] of suffixedByBase.entries()) {
    if (levelMap.size >= 2) {
      mergedBases.add(base);
    }
  }

  const out: GroupedModel[] = [];
  const emittedBases = new Set<string>();
  for (let i = 0; i < unique.length; i++) {
    const id = unique[i];
    const split = splits[i];
    const mergedBase = mergedBases.has(id) ? id : split && mergedBases.has(split.base) ? split.base : null;
    if (mergedBase) {
      if (emittedBases.has(mergedBase)) continue;
      emittedBases.add(mergedBase);
      const levelMap = suffixedByBase.get(mergedBase)!;
      const variants: ModelVariant[] = [];
      if (seen.has(mergedBase)) {
        variants.push({ level: '', modelId: mergedBase });
      }
      for (let j = 0; j < THINKING_LEVEL_ORDER.length; j++) {
        const lvl = THINKING_LEVEL_ORDER[j];
        const modelId = levelMap.get(lvl);
        if (modelId) {
          variants.push({ level: lvl, modelId });
        }
      }
      let defaultModelId = firstRawByBase.get(mergedBase) || variants[0].modelId;
      for (let j = 0; j < DEFAULT_LEVEL_PREFERENCE.length; j++) {
        const hit = levelMap.get(DEFAULT_LEVEL_PREFERENCE[j]);
        if (hit) {
          defaultModelId = hit;
          break;
        }
      }
      out.push({ id: mergedBase, hasVariants: true, variants, defaultModelId });
      continue;
    }
    out.push({ id, hasVariants: false, variants: [{ level: '', modelId: id }], defaultModelId: id });
  }

  groupedVariantsCache.set(rawModels, out);
  return out;
}

export function getModelCatalogIndex(
  rawModels: readonly string[] | null | undefined,
  displayNames?: Readonly<Record<string, string>> | null
): ModelCatalogIndex {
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
  const displayNameByGroupId = new Map<string, string>();
  const rowIndexByGroupId = new Map<string, number>();
  const exactLowerNames = new Set<string>();

  for (let i = 0; i < groups.length; i++) {
    const group = groups[i];
    const displayName = resolveGroupDisplayName(group, displayNames);
    const { prefix: routePrefix } = splitModelRoutePrefix(group.id);
    const groupLower = group.id.toLowerCase();
    const displayLower = displayName ? displayName.toLowerCase() : '';
    let haystack = displayLower && displayLower !== groupLower ? `${groupLower}\n${displayLower}` : groupLower;

    exactLowerNames.add(groupLower);
    if (displayLower) exactLowerNames.add(displayLower);
    displayNameByGroupId.set(group.id, displayName);
    rowIndexByGroupId.set(group.id, i);

    const variants = group.variants;
    for (let j = 0; j < variants.length; j++) {
      const v = variants[j];
      if (v.modelId !== group.id) {
        const vLower = v.modelId.toLowerCase();
        haystack += '\n' + vLower;
        exactLowerNames.add(vLower);
      }
      if (!byModelId.has(v.modelId)) byModelId.set(v.modelId, { group, variant: v });
      if (!groupIdByModelId.has(v.modelId)) groupIdByModelId.set(v.modelId, group.id);
    }
    if (!byModelId.has(group.id)) {
      let def = variants[0];
      for (let j = 0; j < variants.length; j++) {
        if (variants[j].modelId === group.defaultModelId) {
          def = variants[j];
          break;
        }
      }
      if (def) byModelId.set(group.id, { group, variant: def });
    }
    if (!groupIdByModelId.has(group.id)) groupIdByModelId.set(group.id, group.id);
    rows[i] = { group, displayName, routePrefix, searchHaystack: haystack };
  }

  const index: ModelCatalogIndex = {
    groups,
    rows,
    byModelId,
    groupIdByModelId,
    displayNameByGroupId,
    rowIndexByGroupId,
    exactLowerNames,
  };
  byNames.set(namesKey, index);
  return index;
}

const groupedModelLookupCache = new WeakMap<readonly GroupedModel[], { len: number; byId: Map<string, MatchedModelVariant> }>();

function getGroupedModelLookup(groups: readonly GroupedModel[]): Map<string, MatchedModelVariant> {
  const cached = groupedModelLookupCache.get(groups);
  if (cached && cached.len === groups.length) return cached.byId;
  const byId = new Map<string, MatchedModelVariant>();
  for (let i = 0; i < groups.length; i++) {
    const group = groups[i];
    for (let j = 0; j < group.variants.length; j++) {
      const variant = group.variants[j];
      if (!byId.has(variant.modelId)) {
        byId.set(variant.modelId, { group, variant });
      }
    }
  }
  for (let i = 0; i < groups.length; i++) {
    const group = groups[i];
    if (!byId.has(group.id)) {
      let def = group.variants[0];
      for (let j = 0; j < group.variants.length; j++) {
        if (group.variants[j].modelId === group.defaultModelId) {
          def = group.variants[j];
          break;
        }
      }
      if (def) byId.set(group.id, { group, variant: def });
    }
  }
  groupedModelLookupCache.set(groups, { len: groups.length, byId });
  return byId;
}

export function findGroupedModel(
  groups: readonly GroupedModel[],
  rawModel: string | null | undefined
): MatchedModelVariant | null {
  const target = fastTrim(rawModel);
  if (!target || groups.length === 0) return null;
  return getGroupedModelLookup(groups).get(target) ?? null;
}

export function pickModelVariant(
  group: GroupedModel,
  preferredLevel?: ThinkingLevel | '' | null,
  query?: string
): string {
  if (!group.hasVariants) return group.defaultModelId;
  const q = fastTrim(query).toLowerCase();
  if (q && !group.id.toLowerCase().includes(q)) {
    let singleHit = '';
    let hitCount = 0;
    for (let i = 0; i < group.variants.length; i++) {
      const modelId = group.variants[i].modelId;
      if (modelId.toLowerCase().includes(q)) {
        singleHit = modelId;
        hitCount++;
        if (hitCount > 1) break;
      }
    }
    if (hitCount === 1) return singleHit;
  }
  if (preferredLevel) {
    for (let i = 0; i < group.variants.length; i++) {
      if (group.variants[i].level === preferredLevel) return group.variants[i].modelId;
    }
  }
  return group.defaultModelId;
}

export function splitCompactModelDisplay(
  rawModel: string | null | undefined,
  catalogModels: readonly string[] | null | undefined,
  fallbackLabel = '',
  displayNames?: Readonly<Record<string, string>> | null
): { label: string; thinkingLevel: NormalizedThinkingLevel | null } {
  const trimmed = fastTrim(rawModel);
  if (!trimmed) {
    return { label: fallbackLabel, thinkingLevel: null };
  }
  if (catalogModels && catalogModels.length > 0) {
    const index = getModelCatalogIndex(catalogModels, displayNames);
    const matched = index.byModelId.get(trimmed);
    if (matched) {
      if (matched.group.hasVariants && matched.variant.level) {
        const label = index.displayNameByGroupId.get(matched.group.id) || fallbackLabel;
        return { label, thinkingLevel: matched.variant.level };
      }
      if (!matched.group.hasVariants) {
        const label = index.displayNameByGroupId.get(matched.group.id) || fallbackLabel;
        return { label, thinkingLevel: null };
      }
      const label = index.displayNameByGroupId.get(matched.group.id) || fallbackLabel;
      return { label, thinkingLevel: null };
    }
  }
  const directName = displayNames ? fastTrim(displayNames[trimmed]) : '';
  const unmatchedSuffix = splitUnmatchedThinkingSuffix(trimmed);
  if (unmatchedSuffix) {
    const label =
      (directName
        ? stripParenthesizedThinkingLevel(directName)
        : formatModelDisplayName(unmatchedSuffix.base, displayNames, true)) || fallbackLabel;
    return { label, thinkingLevel: unmatchedSuffix.level };
  }
  if (directName) {
    const paren = extractParenthesizedThinkingLevel(directName);
    if (paren && paren.level !== 'default') {
      return { label: paren.stripped || fallbackLabel, thinkingLevel: paren.level };
    }
  }
  return { label: formatModelDisplayName(trimmed, displayNames, false) || fallbackLabel, thinkingLevel: null };
}

export function formatCompactModelSummary(
  rawModel: string | null | undefined,
  catalogModels: readonly string[] | null | undefined,
  displayNames?: Readonly<Record<string, string>> | null,
  t?: (key: string) => string,
  fallbackLabel = ''
): string {
  const split = splitCompactModelDisplay(rawModel, catalogModels, fallbackLabel, displayNames);
  if (split.thinkingLevel) {
    const levelLabel = t ? formatThinkingLevelLabel(split.thinkingLevel, t) : split.thinkingLevel;
    return `${split.label} · ${levelLabel}`;
  }
  return split.label;
}

export interface ResolvedModelCatalog {
  catalog: readonly string[];
  displayNames?: Readonly<Record<string, string>>;
  matchedHarnessId: string;
}

export function resolveCatalogForModel(
  rawModel: string | null | undefined,
  harness: string | null | undefined,
  harnesses: readonly Pick<HarnessInfo, 'id'>[] | null | undefined,
  models: Readonly<Record<string, readonly string[]>>,
  modelNames?: Readonly<Record<string, Readonly<Record<string, string>>>>
): ResolvedModelCatalog {
  const h = fastTrim(harness);
  if (h) {
    return { catalog: models[h] || [], displayNames: modelNames?.[h], matchedHarnessId: h };
  }
  const list = harnesses || [];
  const trimmed = fastTrim(rawModel);
  if (trimmed) {
    for (let i = 0; i < list.length; i++) {
      const info = list[i];
      const cat = models[info.id];
      if (cat && cat.length > 0 && getModelCatalogIndex(cat, modelNames?.[info.id]).byModelId.has(trimmed)) {
        return { catalog: cat, displayNames: modelNames?.[info.id], matchedHarnessId: info.id };
      }
    }
  }
  const first = list[0];
  if (first) {
    return { catalog: models[first.id] || [], displayNames: modelNames?.[first.id], matchedHarnessId: first.id };
  }
  return { catalog: [], displayNames: undefined, matchedHarnessId: '' };
}

export function stripParenthesizedThinkingLevel(label: string): string {
  const s = fastTrim(label);
  return extractParenthesizedThinkingLevel(s)?.stripped ?? s;
}

export function splitModelRoutePrefix(rawModel: string | null | undefined): { prefix: string; tail: string } {
  const s = fastTrim(rawModel);
  const slashIdx = s.lastIndexOf('/');
  if (slashIdx <= 0 || slashIdx >= s.length - 1) {
    return { prefix: '', tail: s };
  }
  return { prefix: fastTrim(s.slice(0, slashIdx)), tail: fastTrim(s.slice(slashIdx + 1)) };
}

export function humanizeModelSlug(rawModel: string | null | undefined): string {
  const trimmed = fastTrim(rawModel);
  if (!trimmed) return '';
  const cached = humanizeSlugCache.get(trimmed);
  if (cached !== undefined) return cached;

  const { tail } = splitModelRoutePrefix(trimmed);
  if (!tail) return '';
  let core = stripTrailingEightDigitDate(tail);
  let ctxSuffix = '';
  const atIdx = core.indexOf('@');
  if (atIdx > 0 && atIdx < core.length - 1) {
    ctxSuffix = fastTrim(core.slice(atIdx + 1));
    core = fastTrim(core.slice(0, atIdx));
  }

  const rawTokens: string[] = [];
  let start = -1;
  for (let i = 0; i <= core.length; i++) {
    const c = i < core.length ? core.charCodeAt(i) : 45;
    if (c === 45 || c === 95) {
      // '-' or '_'
      if (start !== -1) {
        rawTokens.push(core.slice(start, i));
        start = -1;
      }
    } else if (start === -1) {
      start = i;
    }
  }

  let result: string;
  if (rawTokens.length === 0) {
    result = tail;
  } else {
    let out = '';
    let prevLow = '';
    for (let i = 0; i < rawTokens.length; i++) {
      let tok = rawTokens[i];
      const low = tok.toLowerCase();
      if (
        isShortIntToken(tok) &&
        i + 1 < rawTokens.length &&
        isShortIntToken(rawTokens[i + 1]) &&
        prevLow !== 'gpt' &&
        prevLow !== 'glm'
      ) {
        tok = `${tok}.${rawTokens[i + 1]}`;
        i += 1;
      }
      const formatted = formatSlugToken(tok);
      if (!out) {
        out = formatted;
      } else {
        const startsDigit = tok.length > 0 && isDigitCode(tok.charCodeAt(0));
        if (
          (prevLow === 'gpt' && (startsDigit || low === 'oss')) ||
          (prevLow === 'glm' && startsDigit) ||
          ((prevLow === 'o1' || prevLow === 'o3' || prevLow === 'o4') && (low === 'mini' || low === 'pro'))
        ) {
          out += '-' + formatted;
        } else {
          out += ' ' + formatted;
        }
      }
      prevLow = low;
    }
    if (ctxSuffix) {
      out += ` (${ctxSuffix.toUpperCase()})`;
    }
    result = out || tail;
  }

  if (humanizeSlugCache.size >= HUMANIZE_CACHE_MAX) {
    humanizeSlugCache.clear();
  }
  humanizeSlugCache.set(trimmed, result);
  return result;
}

export function formatModelDisplayName(
  rawModel: string | null | undefined,
  displayNames?: Readonly<Record<string, string>> | null,
  stripThinking = false
): string {
  const trimmed = fastTrim(rawModel);
  if (!trimmed) return '';
  const direct = displayNames ? fastTrim(displayNames[trimmed]) : '';
  if (direct) {
    return stripThinking ? stripParenthesizedThinkingLevel(direct) : direct;
  }
  return humanizeModelSlug(trimmed);
}

export function resolveGroupDisplayName(
  group: GroupedModel,
  displayNames?: Readonly<Record<string, string>> | null
): string {
  if (displayNames) {
    const direct = fastTrim(displayNames[group.id]);
    if (direct) {
      return group.hasVariants ? stripParenthesizedThinkingLevel(direct) : direct;
    }
    if (group.hasVariants) {
      const defName = fastTrim(displayNames[group.defaultModelId]);
      if (defName) return stripParenthesizedThinkingLevel(defName);
      for (let i = 0; i < group.variants.length; i++) {
        const vn = fastTrim(displayNames[group.variants[i].modelId]);
        if (vn) return stripParenthesizedThinkingLevel(vn);
      }
    }
  }
  return humanizeModelSlug(group.id);
}

export function resolveDefaultModel(globalModel: string, harnessId: string, defaultHarness = ''): string {
  const g = fastTrim(globalModel);
  if (!g) return '';
  const h = fastTrim(harnessId);
  if (g.includes('/')) {
    return h === '' || h === 'opencode' || h === 'pi' ? g : '';
  }
  const dh = fastTrim(defaultHarness);
  if (dh && h && dh !== h) return '';
  return g;
}

export function resolveExplicitBotHarness(bot?: Pick<BotStatus, 'harness' | 'harnessInherited'> | null): string {
  if (!bot || bot.harnessInherited) return '';
  return fastTrim(bot.harness);
}

export function resolveEffectiveBotHarness(
  bot?: Pick<BotStatus, 'harness' | 'harnessInherited'> | null,
  settings?: Pick<SettingsData, 'defaultHarness' | 'harnesses'> | null
): string {
  if (!bot) return fastTrim(settings?.defaultHarness);
  const explicit = resolveExplicitBotHarness(bot);
  if (explicit) return explicit;
  return fastTrim(settings?.defaultHarness) || fastTrim(bot.harness);
}

export function isBotCustomHarness(
  bot?: Pick<BotStatus, 'harness' | 'harnessInherited'> | null,
  settings?: Pick<SettingsData, 'defaultHarness'> | null
): boolean {
  if (!bot) return false;
  if (typeof bot.harnessInherited === 'boolean') {
    return !bot.harnessInherited;
  }
  const h = fastTrim(bot.harness);
  const dh = fastTrim(settings?.defaultHarness);
  return Boolean(h && dh && h !== dh);
}

export function isBotOverridingGlobalEngineOrModel(
  bot?: Pick<BotStatus, 'harness' | 'harnessInherited' | 'model' | 'modelInherited'> | null,
  settings?: Pick<SettingsData, 'defaultHarness'> | null
): boolean {
  if (!bot) return false;
  const customModel = !bot.modelInherited && Boolean(fastTrim(bot.model));
  return isBotCustomHarness(bot, settings) || customModel;
}

export function buildGlobalDefaultModelPatch(
  harnessId: string,
  modelId: string
): { defaultHarness: string; defaultModel: string; defaultModelsPatch: Record<string, string> } {
  const h = fastTrim(harnessId);
  const m = fastTrim(modelId);
  return {
    defaultHarness: h,
    defaultModel: m,
    defaultModelsPatch: h ? { [h]: m } : {},
  };
}

export function formatFollowGlobalSummary(
  settings?: Pick<SettingsData, 'defaultHarness' | 'defaultModel' | 'defaultModels' | 'harnesses'> | null,
  models?: Readonly<Record<string, readonly string[]>> | null,
  modelNames?: Readonly<Record<string, Readonly<Record<string, string>>>> | null,
  t?: (k: string, vars?: Record<string, string | number>) => string
): string {
  const dh = fastTrim(settings?.defaultHarness) || settings?.harnesses?.find((h) => h.installed)?.id || '';
  if (!dh) return '';
  const hInfo = findHarnessById(settings?.harnesses, dh);
  const hLabel = fastTrim(hInfo?.label) || dh;
  const defModel = resolveHarnessDefaultModel(dh, settings);
  if (!defModel) return hLabel;
  const mSummary = formatCompactModelSummary(defModel, models?.[dh], modelNames?.[dh], t, defModel);
  return mSummary ? `${hLabel} · ${mSummary}` : hLabel;
}

export function resolveExplicitBotModel(bot?: Pick<BotStatus, 'model' | 'modelInherited'> | null): string {
  if (!bot || bot.modelInherited) return '';
  return fastTrim(bot.model);
}

const harnessByIdCache = new WeakMap<readonly HarnessInfo[], { len: number; byId: Map<string, HarnessInfo> }>();
const harnessPermModesCache = new WeakMap<HarnessInfo, PermissionMode[]>();

function findHarnessById(harnesses: readonly HarnessInfo[] | undefined, id: string | undefined): HarnessInfo | undefined {
  if (!id || !harnesses || harnesses.length === 0) return undefined;
  let cached = harnessByIdCache.get(harnesses);
  if (!cached || cached.len !== harnesses.length) {
    const byId = new Map<string, HarnessInfo>();
    for (let i = 0; i < harnesses.length; i += 1) {
      const item = harnesses[i];
      if (item && item.id && !byId.has(item.id)) byId.set(item.id, item);
    }
    cached = { len: harnesses.length, byId };
    harnessByIdCache.set(harnesses, cached);
  }
  return cached.byId.get(id);
}

export function resolveHarnessDefaultModel(
  harnessId: string,
  settings?: Pick<SettingsData, 'defaultHarness' | 'defaultModel' | 'defaultModels' | 'harnesses'> | null
): string {
  const h = fastTrim(harnessId);
  const perHarness = h ? fastTrim(settings?.defaultModels?.[h]) : '';
  if (perHarness) return perHarness;
  const globalDefault = resolveDefaultModel(fastTrim(settings?.defaultModel), h, fastTrim(settings?.defaultHarness));
  if (globalDefault) return globalDefault;
  const harnessInfo = h ? findHarnessById(settings?.harnesses, h) : undefined;
  return fastTrim(harnessInfo?.defaultModel);
}

export function resolveEffectiveBotModel(
  bot?: Pick<BotStatus, 'harness' | 'harnessInherited' | 'model' | 'modelInherited'> | null,
  settings?: Pick<SettingsData, 'defaultHarness' | 'defaultModel' | 'defaultModels' | 'harnesses'> | null
): string {
  if (!bot) return '';
  const explicit = resolveExplicitBotModel(bot);
  if (explicit) return explicit;
  const harness = resolveEffectiveBotHarness(bot, settings);
  const fromSettings = resolveHarnessDefaultModel(harness, settings);
  if (fromSettings) return fromSettings;
  return fastTrim(bot.model);
}

export function formatCompactModelName(rawModel: string | null | undefined, fallbackLabel = ''): string {
  let name = fastTrim(rawModel);
  if (!name) return fallbackLabel;
  const slashIdx = name.lastIndexOf('/');
  if (slashIdx !== -1) {
    const tail = fastTrim(name.slice(slashIdx + 1));
    if (tail) {
      name = tail;
    }
  }
  name = stripTrailingEightDigitDate(name);
  return name || fallbackLabel;
}

export type ModelLogoVendor =
  | 'google'
  | 'anthropic'
  | 'openai'
  | 'deepseek'
  | 'xai'
  | 'qwen'
  | 'kimi'
  | 'glm'
  | 'minimax'
  | 'meta'
  | 'mistral';

export interface CompactModelLogoOptions {
  hasVendorLogo?: boolean;
  logoVendor?: ModelLogoVendor | null;
  harnessId?: string | null;
}

interface VendorPrefixSpec {
  vendor: ModelLogoVendor;
  routeTokens: readonly string[];
  prefixes: readonly string[];
}

const HARNESS_LOGO_VENDORS: Readonly<Record<string, ModelLogoVendor>> = {
  agy: 'google',
  claude: 'anthropic',
  codex: 'openai',
  dsh: 'deepseek',
  grok: 'xai',
};

const VENDOR_PREFIX_SPECS: readonly VendorPrefixSpec[] = [
  { vendor: 'google', routeTokens: ['google', 'google-ai', 'google-vertex', 'vertex', 'gemini', 'antigravity', 'agy'], prefixes: ['google ai', 'google', 'gemini'] },
  { vendor: 'anthropic', routeTokens: ['anthropic', 'claude'], prefixes: ['anthropic', 'claude'] },
  { vendor: 'openai', routeTokens: ['openai', 'chatgpt', 'codex'], prefixes: ['openai', 'chatgpt'] },
  { vendor: 'deepseek', routeTokens: ['deepseek', 'deepseek-ai', 'dsh'], prefixes: ['deepseek ai', 'deepseek'] },
  { vendor: 'xai', routeTokens: ['xai', 'x-ai', 'grok'], prefixes: ['xai', 'x-ai', 'grok'] },
  { vendor: 'qwen', routeTokens: ['qwen', 'alibaba', 'dashscope', 'aliyun'], prefixes: ['alibaba', 'qwen'] },
  { vendor: 'kimi', routeTokens: ['kimi', 'moonshot', 'moonshotai', 'moonshot-ai'], prefixes: ['moonshotai', 'moonshot ai', 'moonshot', 'kimi'] },
  { vendor: 'glm', routeTokens: ['glm', 'zhipu', 'zhipuai', 'z-ai', 'zai', 'bigmodel'], prefixes: ['zhipuai', 'zhipu ai', 'zhipu', 'z.ai', 'z-ai', 'glm'] },
  { vendor: 'minimax', routeTokens: ['minimax', 'minimax-ai'], prefixes: ['minimax ai', 'minimax'] },
  { vendor: 'meta', routeTokens: ['meta', 'meta-llama', 'llama'], prefixes: ['meta', 'llama'] },
  { vendor: 'mistral', routeTokens: ['mistral', 'mistralai'], prefixes: ['mistralai', 'mistral ai', 'mistral'] },
];

const VENDOR_SPEC_BY_ID: Readonly<Record<ModelLogoVendor, VendorPrefixSpec>> = Object.fromEntries(
  VENDOR_PREFIX_SPECS.map((spec) => [spec.vendor, spec])
) as Record<ModelLogoVendor, VendorPrefixSpec>;

export function resolveHarnessLogoVendor(harnessId: string | null | undefined): ModelLogoVendor | null {
  const key = fastTrim(harnessId).toLowerCase();
  if (!key) return null;
  return HARNESS_LOGO_VENDORS[key] ?? null;
}

function isModelPrefixSeparator(c: number): boolean {
  return c === 32 || c === 45 || c === 95 || c === 58 || c === 47; // ' ', '-', '_', ':', '/'
}

function isSafeCompactModelRemainder(candidate: string): boolean {
  let core = fastTrim(candidate);
  if (!core) return false;
  while (core.endsWith(')')) {
    const openIdx = core.lastIndexOf('(');
    if (openIdx < 0) break;
    core = fastTrim(core.slice(0, openIdx));
  }
  if (!core) return false;
  let letters = 0;
  let digits = 0;
  let hasDigitDotDigit = false;
  for (let i = 0; i < core.length; i++) {
    const c = core.charCodeAt(i);
    if ((c >= 65 && c <= 90) || (c >= 97 && c <= 122)) {
      letters += 1;
    } else if (c >= 48 && c <= 57) {
      digits += 1;
    } else if (c === 46 && i > 0 && i + 1 < core.length) {
      if (isDigitCode(core.charCodeAt(i - 1)) && isDigitCode(core.charCodeAt(i + 1))) {
        hasDigitDotDigit = true;
      }
    } else if (c >= 0x80 && /\p{L}/u.test(core[i])) {
      letters += 1;
    }
  }
  if (letters + digits < 2) return false;
  if (letters === 0) return hasDigitDotDigit;
  return true;
}

function matchPrefixAtStart(text: string, lowerText: string, prefix: string): string | null {
  const pLen = prefix.length;
  if (lowerText.length < pLen || !lowerText.startsWith(prefix)) return null;
  if (lowerText.length === pLen) return '';
  const nextCode = text.charCodeAt(pLen);
  if (!isModelPrefixSeparator(nextCode) && !isDigitCode(nextCode)) return null;
  let idx = pLen;
  while (idx < text.length && isModelPrefixSeparator(text.charCodeAt(idx))) {
    idx += 1;
  }
  return fastTrim(text.slice(idx));
}

function findVendorByRouteSegments(
  segments: readonly string[],
  restrictedSpec: VendorPrefixSpec | null
): VendorPrefixSpec | null {
  const candidates = restrictedSpec ? [restrictedSpec] : VENDOR_PREFIX_SPECS;
  for (let i = 0; i < candidates.length; i++) {
    const spec = candidates[i];
    for (let j = 0; j < segments.length; j++) {
      if (spec.routeTokens.includes(segments[j])) return spec;
    }
  }
  return null;
}

function findVendorByLabelPrefix(
  text: string,
  restrictedSpec: VendorPrefixSpec | null
): VendorPrefixSpec | null {
  const lower = text.toLowerCase();
  const candidates = restrictedSpec ? [restrictedSpec] : VENDOR_PREFIX_SPECS;
  for (let i = 0; i < candidates.length; i++) {
    const spec = candidates[i];
    for (let j = 0; j < spec.prefixes.length; j++) {
      if (matchPrefixAtStart(text, lower, spec.prefixes[j]) !== null) return spec;
    }
  }
  return null;
}

export function formatCompactModelLabelWithLogo(
  rawOrLabel: string | null | undefined,
  options?: CompactModelLogoOptions | null
): string {
  const trimmed = fastTrim(rawOrLabel);
  if (!trimmed) return '';

  let activeSpec: VendorPrefixSpec | null = null;
  let allowed = false;
  if (options?.logoVendor) {
    activeSpec = VENDOR_SPEC_BY_ID[options.logoVendor] ?? null;
    allowed = activeSpec !== null;
  } else if (options && options.harnessId !== undefined) {
    const resolved = resolveHarnessLogoVendor(options.harnessId);
    activeSpec = resolved ? VENDOR_SPEC_BY_ID[resolved] : null;
    allowed = activeSpec !== null;
  } else {
    allowed = Boolean(options?.hasVendorLogo);
  }
  if (!allowed) return trimmed;

  let current = trimmed;
  if (current.includes('/')) {
    const { prefix, tail } = splitModelRoutePrefix(current);
    if (prefix && tail) {
      const segments = prefix
        .split('/')
        .map((seg) => fastTrim(seg).toLowerCase())
        .filter(Boolean);
      const matchedSpec =
        findVendorByRouteSegments(segments, activeSpec) ?? findVendorByLabelPrefix(tail, activeSpec);
      if (matchedSpec) {
        activeSpec = matchedSpec;
        const normalizedTail = tail.includes(' ') ? tail : humanizeModelSlug(tail);
        if (isSafeCompactModelRemainder(normalizedTail)) {
          current = normalizedTail;
        }
      }
    }
  }

  for (let pass = 0; pass < 3; pass++) {
    const lower = current.toLowerCase();
    const candidates = activeSpec ? [activeSpec] : VENDOR_PREFIX_SPECS;
    let stripped = false;
    for (let i = 0; i < candidates.length; i++) {
      const spec = candidates[i];
      for (let j = 0; j < spec.prefixes.length; j++) {
        const remainder = matchPrefixAtStart(current, lower, spec.prefixes[j]);
        if (remainder === null) continue;
        if (isSafeCompactModelRemainder(remainder)) {
          activeSpec = spec;
          current = remainder;
          stripped = true;
        }
        break;
      }
      if (stripped) break;
    }
    if (!stripped) break;
  }

  return current;
}

export function normalizePermissionMode(mode: string | null | undefined): PermissionMode | undefined {
  if (mode === 'auto' || mode === 'ask' || mode === 'plan') return mode;
  if (mode === 'edit') return 'ask';
  if (!mode) return undefined;
  const normalized = fastTrim(mode).toLowerCase();
  if (normalized === 'edit') return 'ask';
  if (normalized === 'auto' || normalized === 'ask' || normalized === 'plan') {
    return normalized;
  }
  return undefined;
}

export function resolveHarnessPermissionModes(harnessId?: string, harnesses?: HarnessInfo[]): PermissionMode[] {
  const hInfo = findHarnessById(harnesses, harnessId);
  if (!hInfo) return ALL_PERMISSION_MODES;
  const cached = harnessPermModesCache.get(hInfo);
  if (cached) return cached;
  const modes = hInfo.permissions?.modes ?? hInfo.permissionCapabilities?.modes;
  if (!modes || modes.length === 0) {
    harnessPermModesCache.set(hInfo, ALL_PERMISSION_MODES);
    return ALL_PERMISSION_MODES;
  }
  const resolved: PermissionMode[] = [];
  for (let i = 0; i < modes.length; i += 1) {
    const canonical = normalizePermissionMode(modes[i]);
    if (canonical && !resolved.includes(canonical)) {
      resolved.push(canonical);
    }
  }
  const out = resolved.length > 0 ? resolved : ALL_PERMISSION_MODES;
  harnessPermModesCache.set(hInfo, out);
  return out;
}

export function harnessSupportsNativeSandbox(harnessId?: string, harnesses?: HarnessInfo[]): boolean {
  const hInfo = findHarnessById(harnesses, harnessId);
  if (!hInfo) return false;
  return Boolean(hInfo.permissions?.supportsNativeSandbox ?? hInfo.permissionCapabilities?.supportsNativeSandbox);
}

export function clampPermissionMode(
  mode: PermissionMode | string | null | undefined,
  availableModes: readonly PermissionMode[] = ALL_PERMISSION_MODES
): PermissionMode {
  const normalized = normalizePermissionMode(mode);
  if (availableModes === ALL_PERMISSION_MODES) {
    return normalized || 'auto';
  }
  let firstValid: PermissionMode | undefined;
  for (let i = 0; i < availableModes.length; i += 1) {
    const canonical = normalizePermissionMode(availableModes[i]);
    if (!canonical) continue;
    if (firstValid === undefined) firstValid = canonical;
    if (canonical === normalized) return canonical;
  }
  if (firstValid !== undefined) return firstValid;
  return normalized || 'auto';
}

export function resolveExplicitBotPermissionMode(
  bot?: Pick<BotStatus, 'permissionMode' | 'permissionModeInherited'> | null
): BotPermissionModeValue {
  if (!bot || bot.permissionModeInherited) return '';
  return normalizePermissionMode(bot.permissionMode) || '';
}

export function resolveGlobalPermissionMode(
  settings?: Pick<SettingsData, 'defaultPermissionMode'> | null,
  availableModes: readonly PermissionMode[] = ALL_PERMISSION_MODES,
  fallbackMode?: PermissionMode | string | null
): PermissionMode {
  return clampPermissionMode(settings?.defaultPermissionMode || fallbackMode || 'auto', availableModes);
}

export function clampBotPermissionModeSelection(
  mode: BotPermissionModeValue | string | null | undefined,
  availableModes: readonly PermissionMode[] = ALL_PERMISSION_MODES
): BotPermissionModeValue {
  const trimmed = fastTrim(mode);
  if (!trimmed) return '';
  return clampPermissionMode(trimmed, availableModes);
}

export function resolveEffectiveBotPermissionMode(
  bot?: Pick<BotStatus, 'permissionMode' | 'permissionModeInherited'> | null,
  settings?: Pick<SettingsData, 'defaultPermissionMode'> | null,
  availableModes: readonly PermissionMode[] = ALL_PERMISSION_MODES
): PermissionMode {
  if (bot) {
    if (bot.permissionModeInherited) {
      return resolveGlobalPermissionMode(settings, availableModes, bot.permissionMode);
    }
    const explicit = normalizePermissionMode(bot.permissionMode);
    if (explicit) return clampPermissionMode(explicit, availableModes);
  }
  return resolveGlobalPermissionMode(settings, availableModes);
}

export function resolveRoutineModelContext(params: {
  routineHarness?: string;
  botHarness?: string;
  botModel?: string;
  settings?: Pick<SettingsData, 'defaultHarness' | 'defaultModel' | 'defaultModels' | 'harnesses'> | null;
}): { effectiveHarness: string; isFollowingBot: boolean; resolvedDefaultModel: string } {
  const installed = (params.settings?.harnesses || []).filter((h) => h.installed === true);
  const trimmedHarness = fastTrim(params.routineHarness);
  const isFollowingBot = !trimmedHarness;
  const botHarness = fastTrim(params.botHarness);
  const effectiveHarness = trimmedHarness || botHarness || fastTrim(params.settings?.defaultHarness) || installed[0]?.id || '';
  const harnessDefault = resolveHarnessDefaultModel(effectiveHarness, params.settings);
  const botModel = fastTrim(params.botModel);
  const resolvedDefaultModel = isFollowingBot ? botModel || harnessDefault : harnessDefault;
  return { effectiveHarness, isFollowingBot, resolvedDefaultModel };
}

const THINKING_OPTION_IDS = new Set([
  'effort',
  'reasoningeffort',
  'reasoning_effort',
  'thought_level',
  'thinking',
  'thinking_level',
  'variant',
]);

export function isThinkingOptionId(id?: string | null): boolean {
  return THINKING_OPTION_IDS.has(fastTrim(id).toLowerCase());
}

export function resolveModelOptionChoices(opt?: ModelOptionDescriptor | null): ModelOptionChoice[] {
  if (!opt) return [];
  if (opt.choices && opt.choices.length > 0) return opt.choices;
  if (opt.options && opt.options.length > 0) return opt.options;
  return [];
}

export function resolveMatchedOptionChoiceValue(
  curVal: string | null | undefined,
  choices: readonly ModelOptionChoice[],
  isThinking: boolean
): string {
  const trimmed = fastTrim(curVal);
  if (!trimmed) return '';
  for (let i = 0; i < choices.length; i++) {
    if (choices[i].value === trimmed) return choices[i].value;
  }
  const low = trimmed.toLowerCase();
  for (let i = 0; i < choices.length; i++) {
    if (fastTrim(choices[i].value).toLowerCase() === low) return choices[i].value;
  }
  if (isThinking) {
    const norm = normalizeThinkingLevel(trimmed);
    if (norm) {
      for (let i = 0; i < choices.length; i++) {
        if ((normalizeThinkingLevel(choices[i].value) ?? normalizeThinkingLevel(choices[i].label)) === norm) {
          return choices[i].value;
        }
      }
    }
  }
  return trimmed;
}

export function resolveHarnessModelOptions(harnessId?: string, harnesses?: HarnessInfo[]): ModelOptionDescriptor[] {
  const h = fastTrim(harnessId);
  if (!h || !harnesses) return [];
  return findHarnessById(harnesses, h)?.modelOptions ?? [];
}

export function normalizeModelOptionsMap(opts?: Record<string, string> | null): Record<string, string> {
  const out: Record<string, string> = {};
  if (!opts) return out;
  for (const [k, v] of Object.entries(opts)) {
    const nk = fastTrim(k);
    const nv = fastTrim(v);
    if (nk && nv) out[nk] = nv;
  }
  return out;
}

export function modelOptionsEqual(a?: Record<string, string> | null, b?: Record<string, string> | null): boolean {
  if (a === b) return true;
  if (!a || !b) {
    const obj = a || b;
    if (!obj) return true;
    for (const k in obj) {
      if (Object.hasOwn(obj, k) && fastTrim(k) && fastTrim(obj[k])) return false;
    }
    return true;
  }
  let countA = 0;
  let needsFallback = false;
  for (const k in a) {
    if (!Object.hasOwn(a, k)) continue;
    const nk = fastTrim(k);
    if (nk !== k) { needsFallback = true; break; }
    const nv = fastTrim(a[k]);
    if (!nk || !nv) continue;
    countA += 1;
    if (!Object.hasOwn(b, nk) || fastTrim(b[nk]) !== nv) {
      for (const bk in b) {
        if (Object.hasOwn(b, bk) && fastTrim(bk) !== bk) { needsFallback = true; break; }
      }
      if (needsFallback) break;
      return false;
    }
  }
  if (!needsFallback) {
    let countB = 0;
    for (const k in b) {
      if (!Object.hasOwn(b, k)) continue;
      const nk = fastTrim(k);
      if (nk !== k) { needsFallback = true; break; }
      const nv = fastTrim(b[k]);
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

export function resolveActiveThinkingOption(
  modelOptions?: Record<string, string> | null,
  descriptors?: readonly ModelOptionDescriptor[]
): string {
  if (!modelOptions) return '';
  if (descriptors) {
    for (let i = 0; i < descriptors.length; i++) {
      const d = descriptors[i];
      if (isThinkingOptionId(d.id)) {
        const direct = fastTrim(modelOptions[d.id]);
        if (direct) return direct;
        const targetLow = fastTrim(d.id).toLowerCase();
        for (const [k, v] of Object.entries(modelOptions)) {
          if (fastTrim(k).toLowerCase() === targetLow) {
            const trimmed = fastTrim(v);
            if (trimmed) return trimmed;
          }
        }
      }
    }
  }
  for (const [k, v] of Object.entries(modelOptions)) {
    if (isThinkingOptionId(k)) {
      const trimmed = fastTrim(v);
      if (trimmed) return trimmed;
    }
  }
  return '';
}

export function formatThinkingLevelLabel(
  level: string | null | undefined,
  t: (key: string) => string,
  fallbackLabel?: string | null
): string {
  const trimmed = fastTrim(level);
  const norm = normalizeThinkingLevel(trimmed) ?? normalizeThinkingLevel(fallbackLabel);
  if (norm === 'default') return t('defaultModelLabel');
  if (norm) return t(`thinkingLevel_${norm}`);
  return fastTrim(fallbackLabel) || trimmed;
}

export const DEFAULT_THINKING_OPTION_DESCRIPTOR: ModelOptionDescriptor = {
  id: 'effort',
  kind: 'select',
  label: 'Thinking level',
  choices: THINKING_LEVEL_ORDER.map((value) => ({ value })),
};

export function ensureThinkingOptionDescriptors(
  descriptors?: readonly ModelOptionDescriptor[] | null
): ModelOptionDescriptor[] {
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
  const choices = resolveModelOptionChoices(targetDesc);
  const activeLow = activeLevel.toLowerCase();
  const activeNorm = normalizeThinkingLevel(activeLevel);
  if (choices.length > 0) {
    const matchedChoice =
      choices.find((c) => fastTrim(c.value).toLowerCase() === activeLow) ??
      (activeNorm
        ? choices.find((c) => (normalizeThinkingLevel(c.value) ?? normalizeThinkingLevel(c.label)) === activeNorm)
        : undefined);
    if (!matchedChoice) return {};
    return { [targetDesc.id]: matchedChoice.value };
  }
  return { [targetDesc.id]: activeLevel };
}

export function resolveHarnessAutoRotate(harnessId: string, sessionContext?: SessionContextConfig | null): boolean {
  const h = fastTrim(harnessId);
  if (h && sessionContext?.harnessAutoRotate && typeof sessionContext.harnessAutoRotate[h] === 'boolean') {
    return sessionContext.harnessAutoRotate[h];
  }
  return sessionContext?.autoRotate === true;
}

export function resolveEffectiveHarnessDefaultModel(
  harnessId: string,
  settings?: Pick<SettingsData, 'defaultHarness' | 'defaultModel' | 'defaultModels' | 'harnesses'> | null,
  fallbackModel = ''
): string {
  const harnessDef = resolveHarnessDefaultModel(harnessId, settings);
  if (harnessDef) return harnessDef;
  return fastTrim(fallbackModel);
}

export function resolveActiveThinkingMatch(params: {
  draftHarness: string;
  draftModel: string;
  harnesses: readonly Pick<HarnessInfo, 'id'>[];
  allowDefault: boolean;
  unifiedHarnessMode?: boolean;
  defaultRowModel?: string;
  settings?: Pick<SettingsData, 'defaultHarness' | 'defaultModel' | 'defaultModels' | 'harnesses'> | null;
  models: Readonly<Record<string, readonly string[]>>;
  modelNames?: Readonly<Record<string, Readonly<Record<string, string>>>>;
}): MatchedModelVariant | null {
  const explicitH = fastTrim(params.draftHarness);
  const effectiveH = explicitH || fastTrim(params.harnesses[0]?.id);
  const cleanModel = fastTrim(params.draftModel);
  let target = cleanModel;
  if (!target && params.allowDefault) {
    if (params.unifiedHarnessMode !== false && effectiveH) {
      target = resolveEffectiveHarnessDefaultModel(effectiveH, params.settings, params.defaultRowModel);
    } else {
      target =
        params.defaultRowModel !== undefined
          ? fastTrim(params.defaultRowModel)
          : resolveHarnessDefaultModel(effectiveH, params.settings);
    }
  }
  if (!target) return null;
  if (effectiveH) {
    const direct = getModelCatalogIndex(params.models[effectiveH], params.modelNames?.[effectiveH]).byModelId.get(target);
    if (direct) {
      if (direct.group.hasVariants) return direct;
      if (explicitH) return null;
    }
  }
  for (let i = 0; i < params.harnesses.length; i++) {
    const hid = fastTrim(params.harnesses[i]?.id);
    if (!hid || hid === effectiveH) continue;
    const match = getModelCatalogIndex(params.models[hid], params.modelNames?.[hid]).byModelId.get(target);
    if (match && match.group.hasVariants) return match;
  }
  return null;
}
