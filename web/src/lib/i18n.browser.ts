import type { LangPref, ResolvedLang } from '../types';
import {
  I18N_LAZY_NAMESPACES,
  I18N_NAMESPACES,
  isI18nLazyNamespace,
  type I18nLazyNamespace,
  type I18nNamespace,
} from './i18nNamespaces';

export { I18N_LAZY_NAMESPACES, I18N_NAMESPACES, type I18nLazyNamespace, type I18nNamespace };

export const SUPPORTED_LANGS: readonly ResolvedLang[] = [
  'en',
  'zh-CN',
  'zh-TW',
  'ja',
  'ko',
  'ru',
  'es',
  'fr',
  'de',
] as const;

export const LANG_OPTIONS: ReadonlyArray<{ value: ResolvedLang; label: string }> = [
  { value: 'en', label: 'English' },
  { value: 'zh-CN', label: '简体中文' }, // i18n:allow-cjk
  { value: 'zh-TW', label: '繁體中文' }, // i18n:allow-cjk
  { value: 'ja', label: '日本語' }, // i18n:allow-cjk
  { value: 'ko', label: '한국어' }, // i18n:allow-cjk
  { value: 'ru', label: 'Русский' },
  { value: 'es', label: 'Español' },
  { value: 'fr', label: 'Français' },
  { value: 'de', label: 'Deutsch' },
];

const SUPPORTED_LANG_SET = new Set<string>(SUPPORTED_LANGS);

export const I18N: Record<ResolvedLang, Record<string, string>> = {
  en: {},
  'zh-CN': {},
  'zh-TW': {},
  ja: {},
  ko: {},
  ru: {},
  es: {},
  fr: {},
  de: {},
};

const namespacePromises = new Map<string, Promise<void>>();
const loadedNamespaces = new Set<string>();
const activeLazyNamespaces = new Set<I18nLazyNamespace>();
const i18nListeners = new Set<() => void>();
let i18nVersion = 0;
let activeLang: ResolvedLang = 'en';

function nsKey(lang: ResolvedLang, ns: I18nNamespace): string {
  return `${lang}:${ns}`;
}

function notifyI18nListeners(): void {
  i18nVersion += 1;
  i18nListeners.forEach((listener) => {
    try {
      listener();
    } catch {
      // Isolate listener errors.
    }
  });
}

export function getI18nVersion(): number {
  return i18nVersion;
}

export function subscribeI18n(listener: () => void): () => void {
  i18nListeners.add(listener);
  return () => {
    i18nListeners.delete(listener);
  };
}

export function isI18nNamespaceLoaded(ns: I18nNamespace, lang: ResolvedLang = activeLang): boolean {
  const target: ResolvedLang = isResolvedLang(lang) ? lang : 'en';
  return loadedNamespaces.has(nsKey(target, ns));
}

function loadNamespaceChunk(lang: ResolvedLang, ns: I18nNamespace): Promise<{ default: Record<string, string> }> {
  switch (lang) {
    case 'zh-CN':
      switch (ns) {
        case 'core': return import('virtual:pebble-i18n/zh-CN/core');
        case 'settings': return import('virtual:pebble-i18n/zh-CN/settings');
        case 'desktop': return import('virtual:pebble-i18n/zh-CN/desktop');
        case 'cluster': return import('virtual:pebble-i18n/zh-CN/cluster');
        case 'projects': return import('virtual:pebble-i18n/zh-CN/projects');
        case 'memory': return import('virtual:pebble-i18n/zh-CN/memory');
        case 'context': return import('virtual:pebble-i18n/zh-CN/context');
        case 'vault': return import('virtual:pebble-i18n/zh-CN/vault');
        case 'unbox': return import('virtual:pebble-i18n/zh-CN/unbox');
        case 'routines': return import('virtual:pebble-i18n/zh-CN/routines');
        case 'tasks': return import('virtual:pebble-i18n/zh-CN/tasks');
        case 'stage': return import('virtual:pebble-i18n/zh-CN/stage');
        case 'bot': return import('virtual:pebble-i18n/zh-CN/bot');
      }
      break;
    case 'zh-TW':
      switch (ns) {
        case 'core': return import('virtual:pebble-i18n/zh-TW/core');
        case 'settings': return import('virtual:pebble-i18n/zh-TW/settings');
        case 'desktop': return import('virtual:pebble-i18n/zh-TW/desktop');
        case 'cluster': return import('virtual:pebble-i18n/zh-TW/cluster');
        case 'projects': return import('virtual:pebble-i18n/zh-TW/projects');
        case 'memory': return import('virtual:pebble-i18n/zh-TW/memory');
        case 'context': return import('virtual:pebble-i18n/zh-TW/context');
        case 'vault': return import('virtual:pebble-i18n/zh-TW/vault');
        case 'unbox': return import('virtual:pebble-i18n/zh-TW/unbox');
        case 'routines': return import('virtual:pebble-i18n/zh-TW/routines');
        case 'tasks': return import('virtual:pebble-i18n/zh-TW/tasks');
        case 'stage': return import('virtual:pebble-i18n/zh-TW/stage');
        case 'bot': return import('virtual:pebble-i18n/zh-TW/bot');
      }
      break;
    case 'ja':
      switch (ns) {
        case 'core': return import('virtual:pebble-i18n/ja/core');
        case 'settings': return import('virtual:pebble-i18n/ja/settings');
        case 'desktop': return import('virtual:pebble-i18n/ja/desktop');
        case 'cluster': return import('virtual:pebble-i18n/ja/cluster');
        case 'projects': return import('virtual:pebble-i18n/ja/projects');
        case 'memory': return import('virtual:pebble-i18n/ja/memory');
        case 'context': return import('virtual:pebble-i18n/ja/context');
        case 'vault': return import('virtual:pebble-i18n/ja/vault');
        case 'unbox': return import('virtual:pebble-i18n/ja/unbox');
        case 'routines': return import('virtual:pebble-i18n/ja/routines');
        case 'tasks': return import('virtual:pebble-i18n/ja/tasks');
        case 'stage': return import('virtual:pebble-i18n/ja/stage');
        case 'bot': return import('virtual:pebble-i18n/ja/bot');
      }
      break;
    case 'ko':
      switch (ns) {
        case 'core': return import('virtual:pebble-i18n/ko/core');
        case 'settings': return import('virtual:pebble-i18n/ko/settings');
        case 'desktop': return import('virtual:pebble-i18n/ko/desktop');
        case 'cluster': return import('virtual:pebble-i18n/ko/cluster');
        case 'projects': return import('virtual:pebble-i18n/ko/projects');
        case 'memory': return import('virtual:pebble-i18n/ko/memory');
        case 'context': return import('virtual:pebble-i18n/ko/context');
        case 'vault': return import('virtual:pebble-i18n/ko/vault');
        case 'unbox': return import('virtual:pebble-i18n/ko/unbox');
        case 'routines': return import('virtual:pebble-i18n/ko/routines');
        case 'tasks': return import('virtual:pebble-i18n/ko/tasks');
        case 'stage': return import('virtual:pebble-i18n/ko/stage');
        case 'bot': return import('virtual:pebble-i18n/ko/bot');
      }
      break;
    case 'ru':
      switch (ns) {
        case 'core': return import('virtual:pebble-i18n/ru/core');
        case 'settings': return import('virtual:pebble-i18n/ru/settings');
        case 'desktop': return import('virtual:pebble-i18n/ru/desktop');
        case 'cluster': return import('virtual:pebble-i18n/ru/cluster');
        case 'projects': return import('virtual:pebble-i18n/ru/projects');
        case 'memory': return import('virtual:pebble-i18n/ru/memory');
        case 'context': return import('virtual:pebble-i18n/ru/context');
        case 'vault': return import('virtual:pebble-i18n/ru/vault');
        case 'unbox': return import('virtual:pebble-i18n/ru/unbox');
        case 'routines': return import('virtual:pebble-i18n/ru/routines');
        case 'tasks': return import('virtual:pebble-i18n/ru/tasks');
        case 'stage': return import('virtual:pebble-i18n/ru/stage');
        case 'bot': return import('virtual:pebble-i18n/ru/bot');
      }
      break;
    case 'es':
      switch (ns) {
        case 'core': return import('virtual:pebble-i18n/es/core');
        case 'settings': return import('virtual:pebble-i18n/es/settings');
        case 'desktop': return import('virtual:pebble-i18n/es/desktop');
        case 'cluster': return import('virtual:pebble-i18n/es/cluster');
        case 'projects': return import('virtual:pebble-i18n/es/projects');
        case 'memory': return import('virtual:pebble-i18n/es/memory');
        case 'context': return import('virtual:pebble-i18n/es/context');
        case 'vault': return import('virtual:pebble-i18n/es/vault');
        case 'unbox': return import('virtual:pebble-i18n/es/unbox');
        case 'routines': return import('virtual:pebble-i18n/es/routines');
        case 'tasks': return import('virtual:pebble-i18n/es/tasks');
        case 'stage': return import('virtual:pebble-i18n/es/stage');
        case 'bot': return import('virtual:pebble-i18n/es/bot');
      }
      break;
    case 'fr':
      switch (ns) {
        case 'core': return import('virtual:pebble-i18n/fr/core');
        case 'settings': return import('virtual:pebble-i18n/fr/settings');
        case 'desktop': return import('virtual:pebble-i18n/fr/desktop');
        case 'cluster': return import('virtual:pebble-i18n/fr/cluster');
        case 'projects': return import('virtual:pebble-i18n/fr/projects');
        case 'memory': return import('virtual:pebble-i18n/fr/memory');
        case 'context': return import('virtual:pebble-i18n/fr/context');
        case 'vault': return import('virtual:pebble-i18n/fr/vault');
        case 'unbox': return import('virtual:pebble-i18n/fr/unbox');
        case 'routines': return import('virtual:pebble-i18n/fr/routines');
        case 'tasks': return import('virtual:pebble-i18n/fr/tasks');
        case 'stage': return import('virtual:pebble-i18n/fr/stage');
        case 'bot': return import('virtual:pebble-i18n/fr/bot');
      }
      break;
    case 'de':
      switch (ns) {
        case 'core': return import('virtual:pebble-i18n/de/core');
        case 'settings': return import('virtual:pebble-i18n/de/settings');
        case 'desktop': return import('virtual:pebble-i18n/de/desktop');
        case 'cluster': return import('virtual:pebble-i18n/de/cluster');
        case 'projects': return import('virtual:pebble-i18n/de/projects');
        case 'memory': return import('virtual:pebble-i18n/de/memory');
        case 'context': return import('virtual:pebble-i18n/de/context');
        case 'vault': return import('virtual:pebble-i18n/de/vault');
        case 'unbox': return import('virtual:pebble-i18n/de/unbox');
        case 'routines': return import('virtual:pebble-i18n/de/routines');
        case 'tasks': return import('virtual:pebble-i18n/de/tasks');
        case 'stage': return import('virtual:pebble-i18n/de/stage');
        case 'bot': return import('virtual:pebble-i18n/de/bot');
      }
      break;
    case 'en':
    default:
      switch (ns) {
        case 'core': return import('virtual:pebble-i18n/en/core');
        case 'settings': return import('virtual:pebble-i18n/en/settings');
        case 'desktop': return import('virtual:pebble-i18n/en/desktop');
        case 'cluster': return import('virtual:pebble-i18n/en/cluster');
        case 'projects': return import('virtual:pebble-i18n/en/projects');
        case 'memory': return import('virtual:pebble-i18n/en/memory');
        case 'context': return import('virtual:pebble-i18n/en/context');
        case 'vault': return import('virtual:pebble-i18n/en/vault');
        case 'unbox': return import('virtual:pebble-i18n/en/unbox');
        case 'routines': return import('virtual:pebble-i18n/en/routines');
        case 'tasks': return import('virtual:pebble-i18n/en/tasks');
        case 'stage': return import('virtual:pebble-i18n/en/stage');
        case 'bot': return import('virtual:pebble-i18n/en/bot');
      }
  }
  return import('virtual:pebble-i18n/en/core');
}

export function ensureI18nNamespace(ns: I18nNamespace, lang: ResolvedLang = activeLang): Promise<void> {
  const target: ResolvedLang = isResolvedLang(lang) ? lang : 'en';
  if (isI18nLazyNamespace(ns)) {
    activeLazyNamespaces.add(ns);
  }
  const cacheKey = nsKey(target, ns);
  if (loadedNamespaces.has(cacheKey)) {
    return Promise.resolve();
  }
  const existing = namespacePromises.get(cacheKey);
  if (existing) return existing;
  const p = loadNamespaceChunk(target, ns)
    .then((m) => {
      Object.assign(I18N[target], m.default);
      loadedNamespaces.add(cacheKey);
      notifyI18nListeners();
    })
    .catch((err) => {
      namespacePromises.delete(cacheKey);
      throw err;
    });
  namespacePromises.set(cacheKey, p);
  return p;
}

export function ensureI18nNamespaces(
  namespaces: readonly I18nNamespace[],
  lang: ResolvedLang = activeLang,
): Promise<void> {
  const unique = Array.from(new Set(namespaces));
  if (unique.length === 0) return Promise.resolve();
  return Promise.all(unique.map((ns) => ensureI18nNamespace(ns, lang))).then(() => undefined);
}

export function ensureLocaleLoaded(lang: ResolvedLang): Promise<void> {
  const target: ResolvedLang = isResolvedLang(lang) ? lang : 'en';
  activeLang = target;
  const needed: I18nNamespace[] = ['core', ...activeLazyNamespaces];
  return ensureI18nNamespaces(needed, target);
}

export function isResolvedLang(val: string | null | undefined): val is ResolvedLang {
  return typeof val === 'string' && SUPPORTED_LANG_SET.has(val);
}

export function normalizeLangTag(raw: string | null | undefined): ResolvedLang | null {
  if (!raw) return null;
  const norm = raw.trim().replace(/_/g, '-').toLowerCase();
  if (!norm) return null;
  if (norm === 'zh' || norm.startsWith('zh-')) {
    if (/(?:^|-)(?:hant|tw|hk|mo)(?:$|-)/.test(norm)) return 'zh-TW';
    return 'zh-CN';
  }
  const primary = norm.split('-')[0];
  switch (primary) {
    case 'en': return 'en';
    case 'ja': return 'ja';
    case 'ko': return 'ko';
    case 'ru': return 'ru';
    case 'es': return 'es';
    case 'fr': return 'fr';
    case 'de': return 'de';
    default: return null;
  }
}

export function getLangPref(): LangPref {
  try {
    const l = localStorage.getItem('bothub.lang');
    return isResolvedLang(l) ? l : 'system';
  } catch {
    return 'system';
  }
}

export function resolveLang(pref: LangPref = getLangPref()): ResolvedLang {
  if (isResolvedLang(pref)) return pref;
  const nav = typeof navigator !== 'undefined' ? navigator : undefined;
  const candidates = Array.isArray(nav?.languages) && nav.languages.length > 0
    ? nav.languages
    : [nav?.language || ''];
  for (let i = 0; i < candidates.length; i += 1) {
    const matched = normalizeLangTag(candidates[i]);
    if (matched) return matched;
  }
  return 'en';
}

export function setLangPref(val: LangPref): ResolvedLang {
  if (isResolvedLang(val)) {
    try { localStorage.setItem('bothub.lang', val); } catch {}
  } else {
    try { localStorage.removeItem('bothub.lang'); } catch {}
  }
  const resolved = resolveLang(val);
  document.documentElement.lang = resolved;
  return resolved;
}

const TEMPLATE_TOKEN_RE = /\{([^{}|]+)(?:\|([^{}]+))?\}/g;
const PLURAL_NAME_RE = /^[A-Za-z0-9_]+$/;
type TemplatePart =
  | { kind: 'lit'; text: string }
  | { kind: 'var'; name: string; raw: string }
  | { kind: 'plural2'; name: string; one: string; other: string; raw: string }
  | { kind: 'plural4'; name: string; one: string; few: string; many: string; other: string; raw: string };
const TEMPLATE_CACHE_MAX = 4096;
const templateCache = new Map<string, TemplatePart[]>();

const pluralRulesCache = new Map<string, Intl.PluralRules>();

function selectPluralCategory(lang: ResolvedLang, n: number): 'one' | 'few' | 'many' | 'other' {
  if (!Number.isFinite(n)) return 'other';
  if (lang === 'ru') {
    const abs = Math.abs(n);
    if (!Number.isInteger(abs)) return 'other';
    const mod10 = abs % 10;
    const mod100 = abs % 100;
    if (mod10 === 1 && mod100 !== 11) return 'one';
    if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return 'few';
    return 'many';
  }
  if (typeof Intl !== 'undefined' && typeof Intl.PluralRules === 'function') {
    let pr = pluralRulesCache.get(lang);
    if (!pr) {
      pr = new Intl.PluralRules(lang);
      pluralRulesCache.set(lang, pr);
    }
    const cat = pr.select(n);
    if (cat === 'one' || cat === 'few' || cat === 'many') return cat;
    return 'other';
  }
  if (lang === 'fr') {
    const abs = Math.abs(n);
    return abs >= 0 && abs < 2 ? 'one' : 'other';
  }
  return n === 1 ? 'one' : 'other';
}

function compileTemplate(tpl: string): TemplatePart[] {
  const cached = templateCache.get(tpl);
  if (cached) return cached;
  const parts: TemplatePart[] = [];
  TEMPLATE_TOKEN_RE.lastIndex = 0;
  let lastIdx = 0;
  let m: RegExpExecArray | null;
  while ((m = TEMPLATE_TOKEN_RE.exec(tpl)) !== null) {
    if (m.index > lastIdx) {
      parts.push({ kind: 'lit', text: tpl.slice(lastIdx, m.index) });
    }
    const name = m[1];
    const rest = m[2];
    if (rest !== undefined && PLURAL_NAME_RE.test(name)) {
      const forms = rest.split('|');
      if (forms.length === 2) {
        parts.push({ kind: 'plural2', name, one: forms[0], other: forms[1], raw: m[0] });
      } else if (forms.length === 4) {
        parts.push({
          kind: 'plural4',
          name,
          one: forms[0],
          few: forms[1],
          many: forms[2],
          other: forms[3],
          raw: m[0],
        });
      } else {
        parts.push({ kind: 'lit', text: m[0] });
      }
    } else if (rest === undefined) {
      parts.push({ kind: 'var', name, raw: m[0] });
    } else {
      parts.push({ kind: 'lit', text: m[0] });
    }
    lastIdx = m.index + m[0].length;
  }
  if (lastIdx < tpl.length) {
    parts.push({ kind: 'lit', text: tpl.slice(lastIdx) });
  }
  if (templateCache.size >= TEMPLATE_CACHE_MAX) {
    const oldest = templateCache.keys().next().value;
    if (oldest !== undefined) templateCache.delete(oldest);
  }
  templateCache.set(tpl, parts);
  return parts;
}

export function translate(
  lang: ResolvedLang,
  key: string,
  vars?: Record<string, string | number>,
): string {
  const s = I18N[lang]?.[key] ?? I18N.en?.[key] ?? I18N['zh-CN']?.[key] ?? key;
  if (!vars || s.indexOf('{') === -1) return s;
  const parts = compileTemplate(s);
  let out = '';
  for (let i = 0; i < parts.length; i += 1) {
    const part = parts[i];
    if (part.kind === 'lit') {
      out += part.text;
    } else if (part.kind === 'var') {
      out += part.name in vars ? String(vars[part.name] ?? '') : part.raw;
    } else if (part.kind === 'plural2') {
      if (part.name in vars) {
        out += selectPluralCategory(lang, Number(vars[part.name])) === 'one' ? part.one : part.other;
      } else {
        out += part.raw;
      }
    } else if (part.name in vars) {
      const cat = selectPluralCategory(lang, Number(vars[part.name]));
      if (cat === 'one') out += part.one;
      else if (cat === 'few') out += part.few;
      else if (cat === 'many') out += part.many;
      else out += part.other;
    } else {
      out += part.raw;
    }
  }
  return out;
}
