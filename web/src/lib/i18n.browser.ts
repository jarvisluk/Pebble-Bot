import type { LangPref, ResolvedLang } from '../types';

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

const localePromises: Partial<Record<ResolvedLang, Promise<void>>> = {};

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

function loadLocaleChunk(lang: ResolvedLang): Promise<void> {
  switch (lang) {
    case 'zh-CN':
      return import('./i18n/zh-CN.ts').then((m) => { I18N['zh-CN'] = m.zhCN; });
    case 'zh-TW':
      return import('./i18n/zh-TW.ts').then((m) => { I18N['zh-TW'] = m.zhTW; });
    case 'ja':
      return import('./i18n/ja.ts').then((m) => { I18N.ja = m.ja; });
    case 'ko':
      return import('./i18n/ko.ts').then((m) => { I18N.ko = m.ko; });
    case 'ru':
      return import('./i18n/ru.ts').then((m) => { I18N.ru = m.ru; });
    case 'es':
      return import('./i18n/es.ts').then((m) => { I18N.es = m.es; });
    case 'fr':
      return import('./i18n/fr.ts').then((m) => { I18N.fr = m.fr; });
    case 'de':
      return import('./i18n/de.ts').then((m) => { I18N.de = m.de; });
    case 'en':
    default:
      return import('./i18n/en.ts').then((m) => { I18N.en = m.en; });
  }
}

export function ensureLocaleLoaded(lang: ResolvedLang): Promise<void> {
  const target: ResolvedLang = isResolvedLang(lang) ? lang : 'en';
  const existing = localePromises[target];
  if (existing) return existing;
  const p = loadLocaleChunk(target).catch((err) => {
    delete localePromises[target];
    throw err;
  });
  localePromises[target] = p;
  return p;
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
