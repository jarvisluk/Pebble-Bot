import type { LangPref, ResolvedLang } from '../types';

export const I18N: Record<ResolvedLang, Record<string, string>> = {
  'zh-CN': {},
  en: {},
};

const localePromises: Partial<Record<ResolvedLang, Promise<void>>> = {};

export function ensureLocaleLoaded(lang: ResolvedLang): Promise<void> {
  const existing = localePromises[lang];
  if (existing) return existing;
  const p = (
    lang === 'zh-CN'
      ? import('./i18n/zh-CN.ts').then((m) => {
          I18N['zh-CN'] = m.zhCN;
        })
      : import('./i18n/en.ts').then((m) => {
          I18N.en = m.en;
        })
  ).catch((err) => {
    delete localePromises[lang];
    throw err;
  });
  localePromises[lang] = p;
  return p;
}

export function getLangPref(): LangPref {
  try {
    const l = localStorage.getItem('bothub.lang');
    return l === 'zh-CN' || l === 'en' ? l : 'system';
  } catch {
    return 'system';
  }
}

export function resolveLang(pref: LangPref = getLangPref()): ResolvedLang {
  if (pref === 'zh-CN' || pref === 'en') return pref;
  return /^zh\b/i.test(navigator.language || '') ? 'zh-CN' : 'en';
}

export function setLangPref(val: LangPref): ResolvedLang {
  if (val === 'zh-CN' || val === 'en') {
    try {
      localStorage.setItem('bothub.lang', val);
    } catch {}
  } else {
    try {
      localStorage.removeItem('bothub.lang');
    } catch {}
  }
  const resolved = resolveLang(val);
  document.documentElement.lang = resolved;
  return resolved;
}

const TEMPLATE_TOKEN_RE = /\{([^{}|]+)(?:\|([^|{}]*)\|([^|{}]*))?\}/g;
const PLURAL_NAME_RE = /^[A-Za-z0-9_]+$/;
type TemplatePart =
  | { kind: 'lit'; text: string }
  | { kind: 'var'; name: string; raw: string }
  | { kind: 'plural'; name: string; one: string; other: string; raw: string };
const TEMPLATE_CACHE_MAX = 4096;
const templateCache = new Map<string, TemplatePart[]>();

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
    if (m[2] !== undefined && PLURAL_NAME_RE.test(name)) {
      parts.push({ kind: 'plural', name, one: m[2], other: m[3], raw: m[0] });
    } else if (m[2] === undefined) {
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
  const s = I18N[lang]?.[key] ?? I18N['zh-CN']?.[key] ?? I18N.en?.[key] ?? key;
  if (!vars || s.indexOf('{') === -1) return s;
  const parts = compileTemplate(s);
  let out = '';
  for (let i = 0; i < parts.length; i += 1) {
    const part = parts[i];
    if (part.kind === 'lit') {
      out += part.text;
    } else if (part.kind === 'var') {
      out += part.name in vars ? String(vars[part.name] ?? '') : part.raw;
    } else if (part.name in vars) {
      out += Number(vars[part.name]) === 1 ? part.one : part.other;
    } else {
      out += part.raw;
    }
  }
  return out;
}
