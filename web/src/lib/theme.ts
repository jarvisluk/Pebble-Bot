import type { CSSProperties } from 'react';
import type { BotStatus, ResolvedLang, ThemePref } from '../types';
import { translate } from './i18n.ts';
export const BOT_COLORS = ['#d9774b', '#e0a23a', '#7fa14a', '#7aaa98', '#5b8bb5', '#9a7bc0', '#c4605e'];
export { normalizePebbleAvatar as normalizeBotAvatar, randomPebbleAvatar } from './pebbleCore.js';
import { pebbleHash as hashStr } from './pebbleCore.js';
export { hashStr };

const CONTRAST_HEX_RE = /^#?([0-9a-fA-F]{6})$/;
const BOT_HEX_RE = /^#[0-9a-f]{6}$/;
const CONTRAST_CACHE_MAX = 256;
const contrastCache = new Map<string, string>();
const botPaletteCache = new Map<string, BotDerivedPalette>();
const botThemeVarsCache = new Map<string, CSSProperties>();

type RGBTuple = [number, number, number];

function parseHexRGB(hex: string): RGBTuple | null {
  const m = CONTRAST_HEX_RE.exec(String(hex || '').trim());
  if (!m) return null;
  const n = parseInt(m[1], 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}

function rgbToHex(rgb: RGBTuple): string {
  const r = Math.max(0, Math.min(255, Math.round(rgb[0])));
  const g = Math.max(0, Math.min(255, Math.round(rgb[1])));
  const b = Math.max(0, Math.min(255, Math.round(rgb[2])));
  return `#${r.toString(16).padStart(2, '0')}${g.toString(16).padStart(2, '0')}${b.toString(16).padStart(2, '0')}`;
}

function srgbToLinear(c: number): number {
  const v = c / 255;
  return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
}

function linearToSrgbByte(c: number): number {
  const v = Math.max(0, Math.min(1, c));
  const s = v <= 0.0031308 ? 12.92 * v : 1.055 * (v ** (1 / 2.4)) - 0.055;
  return Math.max(0, Math.min(255, Math.round(s * 255)));
}

export function relativeLuminance(rgb: RGBTuple): number {
  return 0.2126 * srgbToLinear(rgb[0]) + 0.7152 * srgbToLinear(rgb[1]) + 0.0722 * srgbToLinear(rgb[2]);
}

export function wcagContrast(hexA: string, hexB: string): number {
  const a = parseHexRGB(hexA);
  const b = parseHexRGB(hexB);
  if (!a || !b) return 1;
  return wcagContrastRGB(a, b);
}

function wcagContrastRGB(a: RGBTuple, b: RGBTuple): number {
  const l1 = relativeLuminance(a);
  const l2 = relativeLuminance(b);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

function rgbToOklch(rgb: RGBTuple): [number, number, number] {
  const rl = srgbToLinear(rgb[0]);
  const gl = srgbToLinear(rgb[1]);
  const bl = srgbToLinear(rgb[2]);
  const l = 0.4122214708 * rl + 0.5363325363 * gl + 0.0514459929 * bl;
  const m = 0.2119034982 * rl + 0.6806995451 * gl + 0.1073969566 * bl;
  const s = 0.0883024619 * rl + 0.2817188376 * gl + 0.6299787005 * bl;
  const l_ = Math.cbrt(l);
  const m_ = Math.cbrt(m);
  const s_ = Math.cbrt(s);
  const L = 0.2104542553 * l_ + 0.7936177850 * m_ - 0.0040720468 * s_;
  const a = 1.9779984951 * l_ - 2.4285922050 * m_ + 0.4505937099 * s_;
  const b = 0.0259040371 * l_ + 0.7827717662 * m_ - 0.8086757660 * s_;
  const C = Math.hypot(a, b);
  let H = (Math.atan2(b, a) * 180) / Math.PI;
  if (H < 0) H += 360;
  return [L, C, H];
}

function oklchToLinearRGB(L: number, C: number, H: number): RGBTuple {
  const rad = (H * Math.PI) / 180;
  const a = C * Math.cos(rad);
  const b = C * Math.sin(rad);
  const l_ = L + 0.3963377774 * a + 0.2158037573 * b;
  const m_ = L - 0.1055613458 * a - 0.0638541728 * b;
  const s_ = L - 0.0894841775 * a - 1.2914855480 * b;
  const l = l_ * l_ * l_;
  const m = m_ * m_ * m_;
  const s = s_ * s_ * s_;
  return [
    +4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s,
  ];
}

function inSrgbGamut(lin: RGBTuple): boolean {
  return lin[0] >= -0.0005 && lin[0] <= 1.0005 && lin[1] >= -0.0005 && lin[1] <= 1.0005 && lin[2] >= -0.0005 && lin[2] <= 1.0005;
}

function oklchToRGBGamut(L: number, C: number, H: number): RGBTuple {
  let lin = oklchToLinearRGB(L, C, H);
  if (!inSrgbGamut(lin)) {
    let lo = 0;
    let hi = C;
    for (let i = 0; i < 18; i += 1) {
      const mid = (lo + hi) * 0.5;
      const cand = oklchToLinearRGB(L, mid, H);
      if (inSrgbGamut(cand)) lo = mid;
      else hi = mid;
    }
    lin = oklchToLinearRGB(L, lo, H);
  }
  return [linearToSrgbByte(lin[0]), linearToSrgbByte(lin[1]), linearToSrgbByte(lin[2])];
}

export interface BotDerivedPalette {
  accent: string;
  onAccent: string;
  bubbleBg: string;
  bubbleText: string;
  soft: string;
  collabBg: string;
  collabInk: string;
}

export function deriveBotPalette(hex: string, dark: boolean): BotDerivedPalette {
  const clean = normalizeBotHex(hex) || '#7aaa98';
  const cacheKey = `${dark ? 'd' : 'l'}:${clean}`;
  const hit = botPaletteCache.get(cacheKey);
  if (hit) return hit;
  const rgb = parseHexRGB(clean) || ([122, 170, 152] as RGBTuple);
  const [L, C, H] = rgbToOklch(rgb);
  const chromatic = C > 0.02;
  const white: RGBTuple = [255, 255, 255];
  let res: BotDerivedPalette;
  if (dark) {
    const bC = chromatic ? Math.min(C, 0.16) : C;
    const bL = Math.min(Math.max(L * 0.9, 0.46), 0.58);
    let bubbleRGB = oklchToRGBGamut(bL, bC, H);
    if (wcagContrastRGB(bubbleRGB, white) < 4.6) {
      let lo = 0.26;
      let hi = bL;
      for (let i = 0; i < 18; i += 1) {
        const mid = (lo + hi) * 0.5;
        const cand = oklchToRGBGamut(mid, bC, H);
        if (wcagContrastRGB(cand, white) >= 4.6) lo = mid;
        else hi = mid;
      }
      bubbleRGB = oklchToRGBGamut(lo, bC, H);
    }
    const dsC = chromatic ? Math.min(Math.max(C * 0.4, 0.026), 0.056) : C * 0.3;
    const softRGB = oklchToRGBGamut(0.285, dsC, H);
    const dcBgC = chromatic ? Math.min(Math.max(C * 0.36, 0.024), 0.052) : C * 0.3;
    const collabBgRGB = oklchToRGBGamut(0.265, dcBgC, H);
    const dcInkC = chromatic ? Math.min(Math.max(C * 0.9, 0.055), 0.14) : C * 0.4;
    let collabInkRGB = oklchToRGBGamut(0.79, dcInkC, H);
    if (wcagContrastRGB(collabInkRGB, collabBgRGB) < 5.8) {
      let lo = 0.79;
      let hi = 0.96;
      for (let i = 0; i < 16; i += 1) {
        const mid = (lo + hi) * 0.5;
        const cand = oklchToRGBGamut(mid, dcInkC, H);
        if (wcagContrastRGB(cand, collabBgRGB) >= 5.8) hi = mid;
        else lo = mid;
      }
      collabInkRGB = oklchToRGBGamut(hi, dcInkC, H);
    }
    const bubbleHex = rgbToHex(bubbleRGB);
    res = {
      accent: bubbleHex,
      onAccent: '#ffffff',
      bubbleBg: bubbleHex,
      bubbleText: '#ffffff',
      soft: rgbToHex(softRGB),
      collabBg: rgbToHex(collabBgRGB),
      collabInk: rgbToHex(collabInkRGB),
    };
  } else {
    const accentRGB = L > 0.88 ? oklchToRGBGamut(0.82, Math.min(C, 0.16), H) : rgb;
    const onAccent = relativeLuminance(accentRGB) > 0.3 ? '#171717' : '#ffffff';
    const lbC = chromatic ? Math.min(Math.max(C * 0.34, 0.022), 0.052) : C * 0.25;
    const bubbleRGB = oklchToRGBGamut(0.918, lbC, H);
    const lcBgC = chromatic ? Math.min(Math.max(C * 0.26, 0.018), 0.038) : C * 0.25;
    const collabBgRGB = oklchToRGBGamut(0.945, lcBgC, H);
    const lcInkC = chromatic ? Math.min(Math.max(C * 0.85, 0.055), 0.135) : C * 0.4;
    let collabInkRGB = oklchToRGBGamut(0.46, lcInkC, H);
    if (wcagContrastRGB(collabInkRGB, collabBgRGB) < 5.5) {
      let lo = 0.22;
      let hi = 0.46;
      for (let i = 0; i < 16; i += 1) {
        const mid = (lo + hi) * 0.5;
        const cand = oklchToRGBGamut(mid, lcInkC, H);
        if (wcagContrastRGB(cand, collabBgRGB) >= 5.5) lo = mid;
        else hi = mid;
      }
      collabInkRGB = oklchToRGBGamut(lo, lcInkC, H);
    }
    const bubbleHex = rgbToHex(bubbleRGB);
    res = {
      accent: rgbToHex(accentRGB),
      onAccent,
      bubbleBg: bubbleHex,
      bubbleText: '#171717',
      soft: bubbleHex,
      collabBg: rgbToHex(collabBgRGB),
      collabInk: rgbToHex(collabInkRGB),
    };
  }
  if (botPaletteCache.size >= CONTRAST_CACHE_MAX) {
    const oldest = botPaletteCache.keys().next().value;
    if (oldest !== undefined) botPaletteCache.delete(oldest);
  }
  botPaletteCache.set(cacheKey, res);
  return res;
}

export function botThemeVars(hex: string): CSSProperties {
  const clean = normalizeBotHex(hex) || '#7aaa98';
  const hit = botThemeVarsCache.get(clean);
  if (hit) return hit;
  const light = deriveBotPalette(clean, false);
  const dark = deriveBotPalette(clean, true);
  const style = {
    '--bot-accent-l': light.accent,
    '--bot-accent-d': dark.accent,
    '--bot-accent-text-l': light.onAccent,
    '--bot-accent-text-d': dark.onAccent,
    '--bot-bubble-bg-l': light.bubbleBg,
    '--bot-bubble-bg-d': dark.bubbleBg,
    '--bot-bubble-text-l': light.bubbleText,
    '--bot-bubble-text-d': dark.bubbleText,
    '--bot-soft-l': light.soft,
    '--bot-soft-d': dark.soft,
    '--bot-collab-bg-l': light.collabBg,
    '--bot-collab-bg-d': dark.collabBg,
    '--bot-collab-ink-l': light.collabInk,
    '--bot-collab-ink-d': dark.collabInk,
  } as CSSProperties;
  if (botThemeVarsCache.size >= CONTRAST_CACHE_MAX) {
    const oldest = botThemeVarsCache.keys().next().value;
    if (oldest !== undefined) botThemeVarsCache.delete(oldest);
  }
  botThemeVarsCache.set(clean, style);
  return style;
}

export function contrastText(hex: string): string {
  const key = String(hex || '').trim();
  if (!key) return '#ffffff';
  const hit = contrastCache.get(key);
  if (hit !== undefined) return hit;
  const rgb = parseHexRGB(key);
  if (!rgb) return '#ffffff';
  const res = relativeLuminance(rgb) > 0.3 ? '#171717' : '#ffffff';
  if (contrastCache.size >= CONTRAST_CACHE_MAX) {
    const oldest = contrastCache.keys().next().value;
    if (oldest !== undefined) contrastCache.delete(oldest);
  }
  contrastCache.set(key, res);
  return res;
}

export function getThemePref(): ThemePref { try { const tv = localStorage.getItem('bothub.theme'); return tv === 'light' || tv === 'dark' ? tv : 'system'; } catch { return 'system'; } }
export function applyThemePref(val: ThemePref): void { if (val === 'light' || val === 'dark') { document.documentElement.dataset.theme = val; try { localStorage.setItem('bothub.theme', val); } catch {} } else { delete document.documentElement.dataset.theme; try { localStorage.removeItem('bothub.theme'); } catch {} } } export function normalizeBotHex(hex: string | undefined): string { const clean = String(hex || '').trim().toLowerCase(); return BOT_HEX_RE.test(clean) ? clean : ''; } const BOT_COLOR_INDEX_CACHE = new WeakMap<BotStatus[], { len: number; byId: Map<string, string> }>();
function getBotColorMap(bots: BotStatus[]): Map<string, string> {
  const cached = BOT_COLOR_INDEX_CACHE.get(bots);
  if (cached && cached.len === bots.length) return cached.byId;
  const byId = new Map<string, string>();
  for (let i = 0; i < bots.length; i += 1) {
    const b = bots[i];
    if (!b || !b.id || byId.has(b.id)) continue;
    const stored = normalizeBotHex(b.color);
    byId.set(b.id, stored || BOT_COLORS[i % BOT_COLORS.length]);
  }
  BOT_COLOR_INDEX_CACHE.set(bots, { len: bots.length, byId });
  return byId;
}
export function botColor(id: string, bots: BotStatus[], overrideColor?: string): string {
  const custom = normalizeBotHex(overrideColor);
  if (custom) return custom;
  if (bots.length > 0) {
    const hit = getBotColorMap(bots).get(id);
    if (hit) return hit;
  }
  const h = hashStr(id || '?');
  return BOT_COLORS[h % BOT_COLORS.length];
}
const INTL_LOCALE_BY_LANG: Record<ResolvedLang, string> = {
  en: 'en-US',
  'zh-CN': 'zh-CN',
  'zh-TW': 'zh-TW',
  ja: 'ja-JP',
  ko: 'ko-KR',
  ru: 'ru-RU',
  es: 'es-ES',
  fr: 'fr-FR',
  de: 'de-DE',
};
const timeFmtCache = new Map<string, Intl.DateTimeFormat>();
const timeSecFmtCache = new Map<string, Intl.DateTimeFormat>();
const timeSec24FmtCache = new Map<string, Intl.DateTimeFormat>();
const monthDayTimeFmtCache = new Map<string, Intl.DateTimeFormat>();
const shortMonthDayTime24FmtCache = new Map<string, Intl.DateTimeFormat>();
function getDateTimeFmt(
  cache: Map<string, Intl.DateTimeFormat>,
  lang: ResolvedLang,
  opts: Intl.DateTimeFormatOptions,
): Intl.DateTimeFormat {
  let fmt = cache.get(lang);
  if (!fmt) {
    fmt = new Intl.DateTimeFormat(INTL_LOCALE_BY_LANG[lang] ?? 'en-US', opts);
    cache.set(lang, fmt);
  }
  return fmt;
}
function getTimeFmt(lang: ResolvedLang): Intl.DateTimeFormat {
  return getDateTimeFmt(timeFmtCache, lang, { hour: '2-digit', minute: '2-digit' });
}
function getTimeSecFmt(lang: ResolvedLang): Intl.DateTimeFormat {
  return getDateTimeFmt(timeSecFmtCache, lang, { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}
function getTimeSec24Fmt(lang: ResolvedLang): Intl.DateTimeFormat {
  return getDateTimeFmt(timeSec24FmtCache, lang, { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
}
function getMonthDayTimeFmt(lang: ResolvedLang): Intl.DateTimeFormat {
  return getDateTimeFmt(monthDayTimeFmtCache, lang, { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}
function getShortMonthDayTime24Fmt(lang: ResolvedLang): Intl.DateTimeFormat {
  return getDateTimeFmt(shortMonthDayTime24FmtCache, lang, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false });
}
const ISO_MS_CACHE_MAX = 2048;
const isoMsCache = new Map<string, number>();
export function parseIsoMs(iso: string | undefined): number {
  if (!iso) return Number.NaN;
  const hit = isoMsCache.get(iso);
  if (hit !== undefined) return hit;
  const ms = Date.parse(iso);
  if (isoMsCache.size >= ISO_MS_CACHE_MAX) {
    const oldest = isoMsCache.keys().next().value;
    if (oldest !== undefined) isoMsCache.delete(oldest);
  }
  isoMsCache.set(iso, ms);
  return ms;
}
const TIME_ONLY_CACHE_MAX = 2048;
const timeOnlyCaches = new Map<string, Map<string, string>>();
const timeOnlySecCaches = new Map<string, Map<string, string>>();
const monthDayTimeCaches = new Map<string, Map<string, string>>();
function getLangMap(store: Map<string, Map<string, string>>, lang: ResolvedLang): Map<string, string> {
  let m = store.get(lang);
  if (!m) {
    m = new Map<string, string>();
    store.set(lang, m);
  }
  return m;
}
export function formatTimeOnly(iso: string | undefined, lang: ResolvedLang, withSeconds = false): string {
  if (!iso) return '';
  const cache = getLangMap(withSeconds ? timeOnlySecCaches : timeOnlyCaches, lang);
  const hit = cache.get(iso);
  if (hit !== undefined) return hit;
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return '';
  const out = (withSeconds ? getTimeSecFmt(lang) : getTimeFmt(lang)).format(ts);
  if (cache.size >= TIME_ONLY_CACHE_MAX) {
    const oldest = cache.keys().next().value;
    if (oldest !== undefined) cache.delete(oldest);
  }
  cache.set(iso, out);
  return out;
}
export function formatMonthDayTime(iso: string | undefined, lang: ResolvedLang): string {
  if (!iso) return '';
  const cache = getLangMap(monthDayTimeCaches, lang);
  const hit = cache.get(iso);
  if (hit !== undefined) return hit;
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return iso;
  let out: string;
  try {
    out = getMonthDayTimeFmt(lang).format(ts);
  } catch {
    return iso;
  }
  if (cache.size >= TIME_ONLY_CACHE_MAX) {
    const oldest = cache.keys().next().value;
    if (oldest !== undefined) cache.delete(oldest);
  }
  cache.set(iso, out);
  return out;
}
export function formatShortMonthDayTime24(dateOrMs: Date | number, lang: ResolvedLang): string {
  return getShortMonthDayTime24Fmt(lang).format(dateOrMs);
}
export function formatClockTimeWithSeconds24(dateOrMs: Date | number, lang: ResolvedLang): string {
  return getTimeSec24Fmt(lang).format(dateOrMs);
}
const TIME_STR_CACHE_MAX = 2048;
const stampCaches = new Map<string, Map<string, string>>();
const shortTimeCaches = new Map<string, Map<string, string>>();
const clockTimeCache = new Map<string, string>();
let cachedDayTodayStart = 0;
let cachedDayTomorrowStart = 0;
let cachedDayYesterdayStart = 0;
function ensureDayBounds(): void {
  const now = Date.now();
  if (now >= cachedDayTodayStart && now < cachedDayTomorrowStart) {
    return;
  }
  const today = new Date(now);
  const y = today.getFullYear();
  const m = today.getMonth();
  const day = today.getDate();
  cachedDayTodayStart = new Date(y, m, day).getTime();
  cachedDayTomorrowStart = new Date(y, m, day + 1).getTime();
  cachedDayYesterdayStart = new Date(y, m, day - 1).getTime();
  stampCaches.clear();
  shortTimeCaches.clear();
}
export function formatStamp(iso: string | undefined, lang: ResolvedLang): string {
  if (!iso) return '';
  ensureDayBounds();
  const cache = getLangMap(stampCaches, lang);
  const hit = cache.get(iso);
  if (hit !== undefined) return hit;
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return '';
  const timeStr = getTimeFmt(lang).format(ts);
  let out: string;
  if (ts >= cachedDayTodayStart && ts < cachedDayTomorrowStart) out = `${translate(lang, 'today')} ${timeStr}`;
  else if (ts >= cachedDayYesterdayStart && ts < cachedDayTodayStart) out = `${translate(lang, 'yesterday')} ${timeStr}`;
  else {
    const d = new Date(ts);
    out = translate(lang, 'dateFmt', { m: d.getMonth() + 1, d: d.getDate(), t: timeStr });
  }
  if (cache.size >= TIME_STR_CACHE_MAX) {
    const oldest = cache.keys().next().value;
    if (oldest !== undefined) cache.delete(oldest);
  }
  cache.set(iso, out);
  return out;
}
export function formatShortTime(iso: string | undefined, lang: ResolvedLang): string {
  if (!iso) return '';
  ensureDayBounds();
  const cache = getLangMap(shortTimeCaches, lang);
  const hit = cache.get(iso);
  if (hit !== undefined) return hit;
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return '';
  let out: string;
  if (ts >= cachedDayTodayStart && ts < cachedDayTomorrowStart) out = getTimeFmt(lang).format(ts);
  else if (ts >= cachedDayYesterdayStart && ts < cachedDayTodayStart) out = translate(lang, 'yesterday');
  else {
    const d = new Date(ts);
    out = `${d.getMonth() + 1}/${d.getDate()}`;
  }
  if (cache.size >= TIME_STR_CACHE_MAX) {
    const oldest = cache.keys().next().value;
    if (oldest !== undefined) cache.delete(oldest);
  }
  cache.set(iso, out);
  return out;
}
const PREVIEW_CODE_FENCE_RE = /```[\s\S]*?```/g;
const PREVIEW_MD_LINK_RE = /\[([^\]]+)\]\((?:<[^>\n]+>|[^)\s]+(?:\s+"[^"]*")?)\)/g;
const PREVIEW_WS_CHAR_RE = /\s/;
const PLAIN_PREVIEW_CACHE_MAX = 512;
const PLAIN_PREVIEW_CACHE_MAX_LEN = 2048;
const plainPreviewCaches = new Map<string, Map<string, string>>();
function stripMdPunctAndCollapseWs(src: string): string {
  const len = src.length;
  let out = '';
  let segStart = -1;
  let hasOutput = false;
  let pendingSpace = false;
  for (let i = 0; i < len; i += 1) {
    const c = src.charCodeAt(i);
    // Strip markdown punctuation: # (35), * (42), > (62), [ (91), ] (93), _ (95), ` (96)
    if (c === 35 || c === 42 || c === 62 || c === 91 || c === 93 || c === 95 || c === 96) {
      if (segStart !== -1) {
        if (pendingSpace) { out += ' '; pendingSpace = false; }
        out += src.slice(segStart, i);
        hasOutput = true;
        segStart = -1;
      }
      continue;
    }
    const isWs = c <= 32
      ? (c === 32 || (c >= 9 && c <= 13))
      : (c >= 160 && PREVIEW_WS_CHAR_RE.test(src[i]));
    if (isWs) {
      if (segStart !== -1) {
        if (pendingSpace) { out += ' '; pendingSpace = false; }
        out += src.slice(segStart, i);
        hasOutput = true;
        segStart = -1;
      }
      if (hasOutput) pendingSpace = true;
      continue;
    }
    if (segStart === -1) segStart = i;
  }
  if (segStart !== -1) {
    if (!hasOutput && segStart === 0) return src;
    if (pendingSpace) out += ' ';
    out += src.slice(segStart);
  }
  return out;
}
export function plainPreviewText(s: string | undefined, lang: ResolvedLang): string {
  const raw = String(s || '');
  if (!raw) return '';
  const canCache = raw.length <= PLAIN_PREVIEW_CACHE_MAX_LEN;
  const cache = getLangMap(plainPreviewCaches, lang);
  if (canCache) {
    const hit = cache.get(raw);
    if (hit !== undefined) return hit;
  }
  let out = raw;
  if (out.includes('```')) out = out.replace(PREVIEW_CODE_FENCE_RE, translate(lang, 'codeTag'));
  if (out.includes('](')) out = out.replace(PREVIEW_MD_LINK_RE, '$1');
  out = stripMdPunctAndCollapseWs(out);
  if (canCache) {
    if (cache.size >= PLAIN_PREVIEW_CACHE_MAX) {
      const oldest = cache.keys().next().value;
      if (oldest !== undefined) cache.delete(oldest);
    }
    cache.set(raw, out);
  }
  return out;
}
export function formatClockTime(iso: string | undefined): string {
  if (!iso) return '';
  const hit = clockTimeCache.get(iso);
  if (hit !== undefined) return hit;
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return '';
  const d = new Date(ts);
  const h = d.getHours();
  const m = d.getMinutes();
  const out = `${h < 10 ? '0' : ''}${h}:${m < 10 ? '0' : ''}${m}`;
  if (clockTimeCache.size >= TIME_STR_CACHE_MAX) {
    const oldest = clockTimeCache.keys().next().value;
    if (oldest !== undefined) clockTimeCache.delete(oldest);
  }
  clockTimeCache.set(iso, out);
  return out;
}
export function countToolCalls(tools?: string[]): number { if (!tools || tools.length === 0) return 0; let total = 0; for (const item of tools) { const idx = item.lastIndexOf('\u00d7'); if (idx >= 0) { const n = Number.parseInt(item.slice(idx + 1), 10); total += Number.isFinite(n) && n > 0 ? n : 1; } else { total += 1; } } return total; } export function formatDurationMs(ms?: number): string { if (!ms || ms <= 0) return ''; const sec = ms / 1000; if (sec < 60) return `${sec.toFixed(1)}s`; let mins = Math.floor(sec / 60); let rem = Math.round(sec % 60); if (rem === 60) { mins += 1; rem = 0; } return `${mins}m ${rem}s`; } export function formatTokenSpeed(outputTokens?: number, durationMs?: number, generationDurationMs?: number): string { const effectiveMs = generationDurationMs && generationDurationMs > 0 ? generationDurationMs : durationMs; if (!outputTokens || outputTokens <= 0 || !effectiveMs || effectiveMs <= 0) return ''; const tps = outputTokens / (effectiveMs / 1000); if (!Number.isFinite(tps) || tps < 0.1) return ''; return tps >= 100 ? String(Math.round(tps)) : tps.toFixed(1); }
