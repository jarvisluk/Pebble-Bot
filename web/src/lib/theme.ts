import type { BotStatus, ResolvedLang, ThemePref } from '../types'; import { translate } from './i18n.ts'; export const BOT_COLORS = ['#d9774b', '#e0a23a', '#7fa14a', '#7aaa98', '#5b8bb5', '#9a7bc0', '#c4605e']; export { normalizePebbleAvatar as normalizeBotAvatar, randomPebbleAvatar } from './pebbleCore.js'; import { pebbleHash as hashStr } from './pebbleCore.js'; export { hashStr }; const CONTRAST_HEX_RE = /^#?([0-9a-fA-F]{6})$/; const BOT_HEX_RE = /^#[0-9a-f]{6}$/; const CONTRAST_CACHE_MAX = 256; const contrastCache = new Map<string, string>(); export function contrastText(hex: string): string { const key = String(hex || '').trim(); if (!key) return '#ffffff'; const hit = contrastCache.get(key); if (hit !== undefined) return hit; const m = CONTRAST_HEX_RE.exec(key); if (!m) return '#ffffff'; const n = parseInt(m[1], 16); const r = (n >> 16) & 255; const g = (n >> 8) & 255; const b = n & 255; const lum = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255; const res = lum > 0.62 ? '#171717' : '#ffffff'; if (contrastCache.size >= CONTRAST_CACHE_MAX) { const oldest = contrastCache.keys().next().value; if (oldest !== undefined) contrastCache.delete(oldest); } contrastCache.set(key, res); return res; } export function getThemePref(): ThemePref { try { const tv = localStorage.getItem('bothub.theme'); return tv === 'light' || tv === 'dark' ? tv : 'system'; } catch { return 'system'; } }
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
const TIME_FMT: Record<ResolvedLang, Intl.DateTimeFormat> = { en: new Intl.DateTimeFormat('en-US', { hour: '2-digit', minute: '2-digit' }), 'zh-CN': new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit' }) };
const TIME_SEC_FMT: Record<ResolvedLang, Intl.DateTimeFormat> = { en: new Intl.DateTimeFormat('en-US', { hour: '2-digit', minute: '2-digit', second: '2-digit' }), 'zh-CN': new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' }) };
const TIME_SEC_24_FMT: Record<ResolvedLang, Intl.DateTimeFormat> = { en: new Intl.DateTimeFormat('en-US', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }), 'zh-CN': new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }) };
const MONTH_DAY_TIME_FMT: Record<ResolvedLang, Intl.DateTimeFormat> = { en: new Intl.DateTimeFormat('en-US', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }), 'zh-CN': new Intl.DateTimeFormat('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }) };
const SHORT_MONTH_DAY_TIME_24_FMT: Record<ResolvedLang, Intl.DateTimeFormat> = { en: new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false }), 'zh-CN': new Intl.DateTimeFormat('zh-CN', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false }) };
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
const timeOnlyCache = new Map<string, string>();
const monthDayTimeCache = new Map<string, string>();
export function formatTimeOnly(iso: string | undefined, lang: ResolvedLang, withSeconds = false): string {
  if (!iso) return '';
  const cacheKey = `${lang}\u0000${withSeconds ? '1' : '0'}\u0000${iso}`;
  const hit = timeOnlyCache.get(cacheKey);
  if (hit !== undefined) return hit;
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return '';
  const map = withSeconds ? TIME_SEC_FMT : TIME_FMT;
  const out = (map[lang] ?? map['zh-CN']).format(ts);
  if (timeOnlyCache.size >= TIME_ONLY_CACHE_MAX) {
    const oldest = timeOnlyCache.keys().next().value;
    if (oldest !== undefined) timeOnlyCache.delete(oldest);
  }
  timeOnlyCache.set(cacheKey, out);
  return out;
}
export function formatMonthDayTime(iso: string | undefined, lang: ResolvedLang): string {
  if (!iso) return '';
  const cacheKey = `${lang}\u0000${iso}`;
  const hit = monthDayTimeCache.get(cacheKey);
  if (hit !== undefined) return hit;
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return iso;
  let out: string;
  try {
    out = (MONTH_DAY_TIME_FMT[lang] ?? MONTH_DAY_TIME_FMT['zh-CN']).format(ts);
  } catch {
    return iso;
  }
  if (monthDayTimeCache.size >= TIME_ONLY_CACHE_MAX) {
    const oldest = monthDayTimeCache.keys().next().value;
    if (oldest !== undefined) monthDayTimeCache.delete(oldest);
  }
  monthDayTimeCache.set(cacheKey, out);
  return out;
}
export function formatShortMonthDayTime24(dateOrMs: Date | number, lang: ResolvedLang): string {
  return (SHORT_MONTH_DAY_TIME_24_FMT[lang] ?? SHORT_MONTH_DAY_TIME_24_FMT['zh-CN']).format(dateOrMs);
}
export function formatClockTimeWithSeconds24(dateOrMs: Date | number, lang: ResolvedLang): string {
  return (TIME_SEC_24_FMT[lang] ?? TIME_SEC_24_FMT['zh-CN']).format(dateOrMs);
}
const TIME_STR_CACHE_MAX = 2048;
const stampCache = new Map<string, string>();
const shortTimeCache = new Map<string, string>();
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
  stampCache.clear();
  shortTimeCache.clear();
}
export function formatStamp(iso: string | undefined, lang: ResolvedLang): string {
  if (!iso) return '';
  ensureDayBounds();
  const cacheKey = `${lang}\u0000${iso}`;
  const hit = stampCache.get(cacheKey);
  if (hit !== undefined) return hit;
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return '';
  const timeStr = (TIME_FMT[lang] ?? TIME_FMT['zh-CN']).format(ts);
  let out: string;
  if (ts >= cachedDayTodayStart && ts < cachedDayTomorrowStart) out = `${translate(lang, 'today')} ${timeStr}`;
  else if (ts >= cachedDayYesterdayStart && ts < cachedDayTodayStart) out = `${translate(lang, 'yesterday')} ${timeStr}`;
  else {
    const d = new Date(ts);
    out = translate(lang, 'dateFmt', { m: d.getMonth() + 1, d: d.getDate(), t: timeStr });
  }
  if (stampCache.size >= TIME_STR_CACHE_MAX) {
    const oldest = stampCache.keys().next().value;
    if (oldest !== undefined) stampCache.delete(oldest);
  }
  stampCache.set(cacheKey, out);
  return out;
}
export function formatShortTime(iso: string | undefined, lang: ResolvedLang): string {
  if (!iso) return '';
  ensureDayBounds();
  const cacheKey = `${lang}\u0000${iso}`;
  const hit = shortTimeCache.get(cacheKey);
  if (hit !== undefined) return hit;
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return '';
  let out: string;
  if (ts >= cachedDayTodayStart && ts < cachedDayTomorrowStart) out = (TIME_FMT[lang] ?? TIME_FMT['zh-CN']).format(ts);
  else if (ts >= cachedDayYesterdayStart && ts < cachedDayTodayStart) out = translate(lang, 'yesterday');
  else {
    const d = new Date(ts);
    out = `${d.getMonth() + 1}/${d.getDate()}`;
  }
  if (shortTimeCache.size >= TIME_STR_CACHE_MAX) {
    const oldest = shortTimeCache.keys().next().value;
    if (oldest !== undefined) shortTimeCache.delete(oldest);
  }
  shortTimeCache.set(cacheKey, out);
  return out;
}
const PREVIEW_CODE_FENCE_RE = /```[\s\S]*?```/g;
const PREVIEW_MD_LINK_RE = /\[([^\]]+)\]\((?:<[^>\n]+>|[^)\s]+(?:\s+"[^"]*")?)\)/g;
const PREVIEW_MD_PUNCT_RE = /[#>*`_\[\]]/g;
const PREVIEW_WS_RE = /\s+/g;
const PLAIN_PREVIEW_CACHE_MAX = 512;
const PLAIN_PREVIEW_CACHE_MAX_LEN = 2048;
const plainPreviewCache = new Map<string, string>();
export function plainPreviewText(s: string | undefined, lang: ResolvedLang): string {
  const raw = String(s || '');
  if (!raw) return '';
  const canCache = raw.length <= PLAIN_PREVIEW_CACHE_MAX_LEN;
  const cacheKey = canCache ? `${lang}\u0000${raw}` : '';
  if (canCache) {
    const hit = plainPreviewCache.get(cacheKey);
    if (hit !== undefined) return hit;
  }
  let out = raw;
  if (out.includes('```')) out = out.replace(PREVIEW_CODE_FENCE_RE, translate(lang, 'codeTag'));
  if (out.includes('](')) out = out.replace(PREVIEW_MD_LINK_RE, '$1');
  out = out.replace(PREVIEW_MD_PUNCT_RE, '').replace(PREVIEW_WS_RE, ' ').trim();
  if (canCache) {
    if (plainPreviewCache.size >= PLAIN_PREVIEW_CACHE_MAX) {
      const oldest = plainPreviewCache.keys().next().value;
      if (oldest !== undefined) plainPreviewCache.delete(oldest);
    }
    plainPreviewCache.set(cacheKey, out);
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
export function countToolCalls(tools?: string[]): number { if (!tools || tools.length === 0) return 0; let total = 0; for (const item of tools) { const idx = item.lastIndexOf('\u00d7'); if (idx >= 0) { const n = Number.parseInt(item.slice(idx + 1), 10); total += Number.isFinite(n) && n > 0 ? n : 1; } else { total += 1; } } return total; } export function formatDurationMs(ms?: number): string { if (!ms || ms <= 0) return ''; const sec = ms / 1000; if (sec < 60) return `${sec.toFixed(1)}s`; let mins = Math.floor(sec / 60); let rem = Math.round(sec % 60); if (rem === 60) { mins += 1; rem = 0; } return `${mins}m ${rem}s`; } export function formatTokenSpeed(outputTokens?: number, durationMs?: number): string { if (!outputTokens || outputTokens <= 0 || !durationMs || durationMs <= 0) return ''; const tps = outputTokens / (durationMs / 1000); if (!Number.isFinite(tps) || tps < 0.1) return ''; return tps >= 100 ? String(Math.round(tps)) : tps.toFixed(1); }
