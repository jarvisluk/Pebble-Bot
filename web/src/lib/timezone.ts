import type { RoutineTimezoneSummary } from '../types';

export const COMMON_IANA_TIMEZONES = [
  'Asia/Shanghai',
  'Asia/Taipei',
  'Asia/Tokyo',
  'Asia/Seoul',
  'Asia/Singapore',
  'America/Los_Angeles',
  'America/New_York',
  'Europe/London',
  'Europe/Berlin',
  'UTC',
] as const;

export const ROUTINE_TIMEZONE_DATALIST_ID = 'pebble-common-iana-timezones';
const DISMISSED_PAIRS_STORAGE_KEY = 'pebble.tz.dismissedPairs';
const MAX_DISMISSED_PAIRS = 50;

export function detectDeviceTimezone(): string {
  try {
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
    return typeof tz === 'string' ? tz.trim() : '';
  } catch {
    return '';
  }
}

export function detectDeviceUtcOffsetSec(ref: Date = new Date()): number {
  return -ref.getTimezoneOffset() * 60;
}

export function travelTimezonePairKey(from: string, to: string): string {
  return `${from.trim()}->${to.trim()}`;
}

export function loadDismissedTimezonePairs(): Set<string> {
  try {
    const raw = localStorage.getItem(DISMISSED_PAIRS_STORAGE_KEY);
    if (!raw) return new Set();
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return new Set();
    return new Set(parsed.filter((v): v is string => typeof v === 'string' && v.trim() !== ''));
  } catch {
    return new Set();
  }
}

export function saveDismissedTimezonePairs(pairs: Iterable<string>): void {
  try {
    const arr = Array.from(pairs).slice(-MAX_DISMISSED_PAIRS);
    localStorage.setItem(DISMISSED_PAIRS_STORAGE_KEY, JSON.stringify(arr));
  } catch {
    // ignore storage errors
  }
}

export function dismissTimezonePair(prev: ReadonlySet<string>, from: string, to: string): Set<string> {
  const key = travelTimezonePairKey(from, to);
  const next = new Set(prev);
  next.add(key);
  saveDismissedTimezonePairs(next);
  return next;
}

export function shouldPromptTravelTimezone(
  defaultTimezone: string | undefined | null,
  detectedTimezone: string | undefined | null,
  dismissedPairs?: ReadonlySet<string> | null,
): { from: string; to: string } | null {
  const from = (defaultTimezone || '').trim();
  const to = (detectedTimezone || '').trim();
  if (!from || !to || from === to) return null;
  if (dismissedPairs && dismissedPairs.has(travelTimezonePairKey(from, to))) return null;
  return { from, to };
}

export function computeRoutineTimezoneImpact(
  summary: RoutineTimezoneSummary | undefined | null,
  from: string,
  to: string,
  deviceUtcOffsetSec: number,
): { inheritCount: number; pinnedFromCount: number } {
  if (!summary) return { inheritCount: 0, pinnedFromCount: 0 };
  const inheritCount = Math.max(0, summary.inheritCount || 0);
  const pinnedList = Array.isArray(summary.pinned) ? summary.pinned : [];
  const fromOffset = typeof summary.defaultTimezoneOffsetSec === 'number' ? summary.defaultTimezoneOffsetSec : null;
  const fromTrim = from.trim();
  const toTrim = to.trim();
  let pinnedFromCount = 0;
  for (const entry of pinnedList) {
    const tz = (entry.timezone || '').trim();
    if (!tz || !entry.count) continue;
    if (tz === fromTrim) {
      pinnedFromCount += entry.count;
      continue;
    }
    if (tz === toTrim) continue;
    if (fromOffset !== null && fromOffset !== deviceUtcOffsetSec && entry.utcOffsetSec === fromOffset) {
      pinnedFromCount += entry.count;
    }
  }
  return { inheritCount, pinnedFromCount };
}
