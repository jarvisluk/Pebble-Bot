import type { BotStatus, ResolvedLang, ThemePref } from '../types'; import { translate } from './i18n.ts'; export const BOT_COLORS = ['#d9774b', '#e0a23a', '#7fa14a', '#7aaa98', '#5b8bb5', '#9a7bc0', '#c4605e']; export { normalizePebbleAvatar as normalizeBotAvatar, randomPebbleAvatar } from './pebbleCore.js'; import { pebbleHash as hashStr } from './pebbleCore.js'; export { hashStr }; export function contrastText(hex: string): string { const m = /^#?([0-9a-fA-F]{6})$/.exec(String(hex || '').trim()); if (!m) return '#ffffff'; const n = parseInt(m[1], 16); const r = (n >> 16) & 255; const g = (n >> 8) & 255; const b = n & 255; const lum = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255; return lum > 0.62 ? '#171717' : '#ffffff'; } export function getThemePref(): ThemePref { try { const tv = localStorage.getItem('bothub.theme'); return tv === 'light' || tv === 'dark' ? tv : 'system'; } catch { return 'system'; } }
export function applyThemePref(val: ThemePref): void { if (val === 'light' || val === 'dark') { document.documentElement.dataset.theme = val; try { localStorage.setItem('bothub.theme', val); } catch {} } else { delete document.documentElement.dataset.theme; try { localStorage.removeItem('bothub.theme'); } catch {} } } export function normalizeBotHex(hex: string | undefined): string { const clean = String(hex || '').trim().toLowerCase(); return /^#[0-9a-f]{6}$/.test(clean) ? clean : ''; } const BOT_COLOR_INDEX_CACHE = new WeakMap<BotStatus[], { len: number; byId: Map<string, string> }>();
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
export function formatTimeOnly(iso: string | undefined, lang: ResolvedLang, withSeconds = false): string {
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return '';
  const map = withSeconds ? TIME_SEC_FMT : TIME_FMT;
  return (map[lang] ?? map['zh-CN']).format(ts);
}
export function formatMonthDayTime(iso: string | undefined, lang: ResolvedLang): string {
  if (!iso) return '';
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return iso;
  try {
    return (MONTH_DAY_TIME_FMT[lang] ?? MONTH_DAY_TIME_FMT['zh-CN']).format(ts);
  } catch {
    return iso;
  }
}
export function formatShortMonthDayTime24(dateOrMs: Date | number, lang: ResolvedLang): string {
  return (SHORT_MONTH_DAY_TIME_24_FMT[lang] ?? SHORT_MONTH_DAY_TIME_24_FMT['zh-CN']).format(dateOrMs);
}
export function formatClockTimeWithSeconds24(dateOrMs: Date | number, lang: ResolvedLang): string {
  return (TIME_SEC_24_FMT[lang] ?? TIME_SEC_24_FMT['zh-CN']).format(dateOrMs);
}
let cachedDayTodayStart = 0;
let cachedDayTomorrowStart = 0;
let cachedDayYesterdayStart = 0;
function getDayBounds(): { yesterdayStart: number; todayStart: number; tomorrowStart: number } {
  const now = Date.now();
  if (now >= cachedDayTodayStart && now < cachedDayTomorrowStart) {
    return { yesterdayStart: cachedDayYesterdayStart, todayStart: cachedDayTodayStart, tomorrowStart: cachedDayTomorrowStart };
  }
  const today = new Date(now);
  const y = today.getFullYear();
  const m = today.getMonth();
  const day = today.getDate();
  cachedDayTodayStart = new Date(y, m, day).getTime();
  cachedDayTomorrowStart = new Date(y, m, day + 1).getTime();
  cachedDayYesterdayStart = new Date(y, m, day - 1).getTime();
  return { yesterdayStart: cachedDayYesterdayStart, todayStart: cachedDayTodayStart, tomorrowStart: cachedDayTomorrowStart };
}
export function formatStamp(iso: string | undefined, lang: ResolvedLang): string {
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return '';
  const timeStr = (TIME_FMT[lang] ?? TIME_FMT['zh-CN']).format(ts);
  const { yesterdayStart, todayStart, tomorrowStart } = getDayBounds();
  if (ts >= todayStart && ts < tomorrowStart) return `${translate(lang, 'today')} ${timeStr}`;
  if (ts >= yesterdayStart && ts < todayStart) return `${translate(lang, 'yesterday')} ${timeStr}`;
  const d = new Date(ts);
  return translate(lang, 'dateFmt', { m: d.getMonth() + 1, d: d.getDate(), t: timeStr });
}
export function formatShortTime(iso: string | undefined, lang: ResolvedLang): string {
  const ts = parseIsoMs(iso);
  if (Number.isNaN(ts)) return '';
  const { yesterdayStart, todayStart, tomorrowStart } = getDayBounds();
  if (ts >= todayStart && ts < tomorrowStart) { return (TIME_FMT[lang] ?? TIME_FMT['zh-CN']).format(ts); }
  if (ts >= yesterdayStart && ts < todayStart) return translate(lang, 'yesterday');
  const d = new Date(ts);
  return `${d.getMonth() + 1}/${d.getDate()}`;
} export function plainPreviewText(s: string | undefined, lang: ResolvedLang): string { return String(s || '') .replace(/```[\s\S]*?```/g, translate(lang, 'codeTag')) .replace(/\[([^\]]+)\]\((?:<[^>\n]+>|[^)\s]+(?:\s+"[^"]*")?)\)/g, '$1') .replace(/[#>*`_\[\]]/g, '') .replace(/\s+/g, ' ') .trim(); } export function formatClockTime(iso: string | undefined): string { const ts = parseIsoMs(iso); if (Number.isNaN(ts)) return ''; const d = new Date(ts); const hh = String(d.getHours()).padStart(2, '0'); const mm = String(d.getMinutes()).padStart(2, '0'); return `${hh}:${mm}`; }
export function countToolCalls(tools?: string[]): number { if (!tools || tools.length === 0) return 0; let total = 0; for (const item of tools) { const idx = item.lastIndexOf('\u00d7'); if (idx >= 0) { const n = Number.parseInt(item.slice(idx + 1), 10); total += Number.isFinite(n) && n > 0 ? n : 1; } else { total += 1; } } return total; } export function formatDurationMs(ms?: number): string { if (!ms || ms <= 0) return ''; const sec = ms / 1000; if (sec < 60) return `${sec.toFixed(1)}s`; let mins = Math.floor(sec / 60); let rem = Math.round(sec % 60); if (rem === 60) { mins += 1; rem = 0; } return `${mins}m ${rem}s`; } export function formatTokenSpeed(outputTokens?: number, durationMs?: number): string { if (!outputTokens || outputTokens <= 0 || !durationMs || durationMs <= 0) return ''; const tps = outputTokens / (durationMs / 1000); if (!Number.isFinite(tps) || tps < 0.1) return ''; return tps >= 100 ? String(Math.round(tps)) : tps.toFixed(1); }
