import type { LangPref, SettingsTab, ThemePref } from '../types'; export type BotHashPanel = 'chat' | 'detail' | 'info' | 'files' | 'stage'; export type BotStageKind = 'task' | 'ripple' | 'terminal' | 'file' | 'files' | 'desktop' | 'new'; export type HashScrollPosition = 'top' | 'bottom'; export interface HashRouteScrollRequest { seq: number; botId: string; position: HashScrollPosition; } export interface HashRouteAppearance { theme?: ThemePref; lang?: LangPref; } export type HashRoute = | ({ kind: 'chat'; } & HashRouteAppearance) | ({ kind: 'bot'; botId: string; panel: BotHashPanel; stageKind?: BotStageKind; taskId?: string; rippleId?: string; path?: string; scroll?: HashScrollPosition; } & HashRouteAppearance) | ({ kind: 'settings'; tab: SettingsTab; sub?: string; } & HashRouteAppearance) | ({ kind: 'close-settings'; } & HashRouteAppearance) | ({ kind: 'create-bot'; } & HashRouteAppearance) | ({ kind: 'desktop'; target?: string; botId?: string; } & HashRouteAppearance) | ({ kind: 'appearance'; } & HashRouteAppearance);
export const VALID_SETTINGS_TABS: readonly SettingsTab[] = ['local', 'voice', 'chat', 'models', 'memory', 'bots', 'projects', 'routines', 'vault', 'devices', 'diagnostics'];
export const VALID_SETTINGS_SUBTABS: readonly string[] = [
  'routing', 'mcp', 'usage',
  'items', 'profile', 'policy', 'context',
  'active', 'trash',
  'overview', 'node', 'desktop', 'network', 'maintenance',
  'logs', 'cache', 'eval',
];
export const VALID_BOT_PANELS: readonly BotHashPanel[] = ['chat', 'detail', 'info', 'files', 'stage'];
export const VALID_BOT_STAGE_KINDS: readonly BotStageKind[] = ['task', 'ripple', 'terminal', 'file', 'files', 'desktop', 'new'];
export const VALID_SCROLL_POSITIONS: readonly HashScrollPosition[] = ['top', 'bottom'];

const VALID_SETTINGS_TAB_SET: ReadonlySet<string> = new Set(VALID_SETTINGS_TABS);
const VALID_SETTINGS_SUBTAB_SET: ReadonlySet<string> = new Set(VALID_SETTINGS_SUBTABS);
const VALID_BOT_PANEL_SET: ReadonlySet<string> = new Set(VALID_BOT_PANELS);
const VALID_BOT_STAGE_KIND_SET: ReadonlySet<string> = new Set(VALID_BOT_STAGE_KINDS);
const VALID_SCROLL_POSITION_SET: ReadonlySet<string> = new Set(VALID_SCROLL_POSITIONS);

function safeDecodeSegment(raw: string): string | null {
  if (raw.indexOf('%') < 0) return raw;
  try { return decodeURIComponent(raw); } catch { return null; }
}

interface ParsedQueryMap {
  exact: Map<string, string>;
  lower: Map<string, string>;
}

function parseQueryMap(rawQuery: string): ParsedQueryMap | null {
  if (!rawQuery) return null;
  const exact = new Map<string, string>();
  const lower = new Map<string, string>();
  if (rawQuery.indexOf('%') < 0 && rawQuery.indexOf('+') < 0) {
    const len = rawQuery.length;
    let pos = 0;
    while (pos < len) {
      let amp = rawQuery.indexOf('&', pos);
      if (amp < 0) amp = len;
      if (amp > pos) {
        const eq = rawQuery.indexOf('=', pos);
        let k: string;
        let v: string;
        if (eq >= 0 && eq < amp) {
          k = rawQuery.slice(pos, eq);
          v = rawQuery.slice(eq + 1, amp);
        } else {
          k = rawQuery.slice(pos, amp);
          v = '';
        }
        if (!exact.has(k)) exact.set(k, v);
        const kl = k.toLowerCase();
        if (!lower.has(kl)) lower.set(kl, v);
      }
      pos = amp + 1;
    }
    return exact.size > 0 ? { exact, lower } : null;
  }
  const params = new URLSearchParams(rawQuery);
  for (const [k, v] of params.entries()) {
    if (!exact.has(k)) exact.set(k, v);
    const kl = k.toLowerCase();
    if (!lower.has(kl)) lower.set(kl, v);
  }
  return exact.size > 0 ? { exact, lower } : null;
}

function getQueryParam(qmap: ParsedQueryMap | null, name: string, lowerName: string): string | null {
  if (!qmap) return null;
  const direct = qmap.exact.get(name);
  if (direct !== undefined) return direct;
  const fallback = qmap.lower.get(lowerName);
  return fallback !== undefined ? fallback : null;
}

function parseNonEmptyParam(raw: string | null): string | undefined {
  if (!raw) return undefined;
  const trimmed = raw.trim();
  return trimmed || undefined;
}

function parseThemePref(raw: string | null): ThemePref | undefined {
  if (!raw) return undefined;
  const v = raw.trim().toLowerCase();
  if (v === 'dark' || v === 'light' || v === 'system') return v;
  return undefined;
}

function parseLangPref(raw: string | null): LangPref | undefined {
  if (!raw) return undefined;
  const v = raw.trim().replace(/_/g, '-').toLowerCase();
  if (v === 'system') return 'system';
  if (v === 'en') return 'en';
  if (v === 'zh-cn' || v === 'zh-hans' || v === 'zh') return 'zh-CN';
  if (v === 'zh-tw' || v === 'zh-hant' || v === 'zh-hk' || v === 'zh-mo') return 'zh-TW';
  if (v === 'ja' || v === 'ko' || v === 'ru' || v === 'es' || v === 'fr' || v === 'de') return v;
  return undefined;
}

function parseBotPanel(raw: string | null): BotHashPanel {
  if (!raw) return 'chat';
  const v = raw.trim().toLowerCase();
  if (VALID_BOT_PANEL_SET.has(v)) {
    return v as BotHashPanel;
  }
  return 'chat';
}

function parseBotStageKind(raw: string | null): BotStageKind | undefined {
  if (!raw) return undefined;
  const v = raw.trim().toLowerCase();
  if (VALID_BOT_STAGE_KIND_SET.has(v)) {
    return v as BotStageKind;
  }
  return undefined;
}

function parseScrollPosition(raw: string | null): HashScrollPosition | undefined {
  if (!raw) return undefined;
  const v = raw.trim().toLowerCase();
  if (VALID_SCROLL_POSITION_SET.has(v)) {
    return v as HashScrollPosition;
  }
  return undefined;
}

function resolveSettingsTabAndSub(rawTab: string | null, rawSub: string | null): { tab: SettingsTab; sub?: string } | null {
  const rawSubNorm = rawSub ? rawSub.trim().toLowerCase() : '';
  if (!rawTab) {
    const sub = rawSubNorm && VALID_SETTINGS_SUBTAB_SET.has(rawSubNorm) ? rawSubNorm : undefined;
    return { tab: 'local', ...(sub ? { sub } : {}) };
  }
  const v = rawTab.trim().toLowerCase();
  // Legacy tab aliases
  switch (v) {
    case 'general':
      return { tab: 'chat' };
    case 'system':
      return { tab: 'devices', sub: 'maintenance' };
    case 'quota':
      return { tab: 'models', sub: 'usage' };
    case 'context':
      if (rawSubNorm === 'diagnostics' || rawSubNorm === 'probe') {
        return { tab: 'diagnostics', sub: 'cache' };
      }
      return { tab: 'memory', sub: 'context' };
    case 'developer':
    case 'dev':
      return {
        tab: 'diagnostics',
        ...(rawSubNorm === 'logs' || rawSubNorm === 'cache' || rawSubNorm === 'eval' ? { sub: rawSubNorm } : {}),
      };
    case 'remote':
      return { tab: 'devices', sub: rawSubNorm === 'tunnels' ? 'network' : 'overview' };
    case 'desktop':
      return { tab: 'devices', sub: 'desktop' };
    default:
      break;
  }
  if (!VALID_SETTINGS_TAB_SET.has(v)) {
    return null;
  }
  const tab = v as SettingsTab;
  if (tab === 'vault' && rawSubNorm === 'bridge') {
    return { tab: 'devices', sub: 'maintenance' };
  }
  if (tab === 'models' && rawSubNorm === 'engines') {
    return { tab: 'devices', sub: 'node' };
  }
  if (tab === 'memory') {
    if (rawSubNorm === 'content') return { tab: 'memory', sub: 'profile' };
    if (rawSubNorm === 'engine') return { tab: 'memory', sub: 'policy' };
    if (rawSubNorm === 'diagnostics' || rawSubNorm === 'probe') return { tab: 'diagnostics', sub: 'cache' };
  }
  if (tab === 'diagnostics') {
    if (rawSubNorm === 'probe') return { tab: 'diagnostics', sub: 'cache' };
    if (rawSubNorm === 'snapshots') return { tab: 'diagnostics', sub: 'logs' };
  }
  const sub = rawSubNorm && VALID_SETTINGS_SUBTAB_SET.has(rawSubNorm) ? rawSubNorm : undefined;
  return sub ? { tab, sub } : { tab };
}

export function parseHashRoute(hash: string): HashRoute | null {
  if (typeof hash !== 'string') return null;
  const trimmed = hash.length > 0 && (hash.charCodeAt(0) <= 32 || hash.charCodeAt(hash.length - 1) <= 32) ? hash.trim() : hash;
  if (!trimmed.startsWith('#/')) return null;
  const body = trimmed.slice(2);
  const qIdx = body.indexOf('?');
  let pathEnd = qIdx >= 0 ? qIdx : body.length;
  while (pathEnd > 0 && body.charCodeAt(pathEnd - 1) === 47) pathEnd -= 1;
  if (pathEnd === 0) return null;
  const rawPath = body.slice(0, pathEnd);
  const rawQuery = qIdx >= 0 ? body.slice(qIdx + 1) : '';
  const rawSegments = rawPath.split('/');
  const segments: string[] = [];
  for (let i = 0; i < rawSegments.length; i += 1) {
    const seg = rawSegments[i];
    if (!seg) return null;
    const decoded = safeDecodeSegment(seg);
    if (decoded === null) return null;
    segments.push(decoded);
  }
  const qmap = parseQueryMap(rawQuery);
  const appearance: HashRouteAppearance = {};
  if (qmap) {
    const theme = parseThemePref(getQueryParam(qmap, 'theme', 'theme'));
    const lang = parseLangPref(getQueryParam(qmap, 'lang', 'lang'));
    if (theme !== undefined) appearance.theme = theme;
    if (lang !== undefined) appearance.lang = lang;
  }
  const head = segments[0].toLowerCase();
  switch (head) {
    case 'chat': if (segments.length !== 1) return null; return { kind: 'chat', ...appearance };
    case 'bot': {
      if (segments.length !== 2) return null;
      const botId = segments[1].trim();
      if (!botId) return null;
      if (!qmap) {
        return { kind: 'bot', botId, panel: 'chat' };
      }
      const explicitKind = parseBotStageKind(getQueryParam(qmap, 'kind', 'kind'));
      const taskId = parseNonEmptyParam(getQueryParam(qmap, 'taskId', 'taskid'));
      const rippleId = parseNonEmptyParam(getQueryParam(qmap, 'rippleId', 'rippleid'));
      const path = parseNonEmptyParam(getQueryParam(qmap, 'path', 'path'));
      const scroll = parseScrollPosition(getQueryParam(qmap, 'scroll', 'scroll'));
      const stageKind: BotStageKind | undefined = explicitKind ?? (taskId ? 'task' : rippleId ? 'ripple' : path ? 'file' : undefined);
      const rawPanel = getQueryParam(qmap, 'panel', 'panel');
      const hasExplicitPanel = Boolean(rawPanel && rawPanel.trim());
      const panel: BotHashPanel = hasExplicitPanel ? parseBotPanel(rawPanel) : stageKind ? 'stage' : 'chat';
      const route: Extract<HashRoute, { kind: 'bot'; }> = { kind: 'bot', botId, panel, ...appearance };
      if (stageKind !== undefined) route.stageKind = stageKind;
      if (taskId !== undefined) route.taskId = taskId;
      if (rippleId !== undefined) route.rippleId = rippleId;
      if (path !== undefined) route.path = path;
      if (scroll !== undefined) route.scroll = scroll;
      return route;
    }
    case 'settings': {
      let rawTab: string | null = null;
      if (segments.length === 2) {
        rawTab = segments[1];
      } else if (segments.length !== 1) {
        return null;
      }
      const resolved = resolveSettingsTabAndSub(rawTab, getQueryParam(qmap, 'sub', 'sub'));
      if (!resolved) return null;
      const route: Extract<HashRoute, { kind: 'settings'; }> = { kind: 'settings', tab: resolved.tab, ...appearance };
      if (resolved.sub !== undefined) route.sub = resolved.sub;
      return route;
    }
    case 'close-settings': if (segments.length !== 1) return null; return { kind: 'close-settings', ...appearance };
    case 'create-bot': if (segments.length !== 1) return null; return { kind: 'create-bot', ...appearance };
    case 'desktop': {
      if (segments.length !== 1) return null;
      if (!qmap) return { kind: 'desktop' };
      const target = (getQueryParam(qmap, 'target', 'target') || '').trim();
      const botId = (getQueryParam(qmap, 'bot', 'bot') || '').trim();
      const route: HashRoute = { kind: 'desktop', ...appearance };
      if (target) route.target = target;
      if (botId) route.botId = botId;
      return route;
    }
    case 'appearance': if (segments.length !== 1) return null; return { kind: 'appearance', ...appearance };
    default: return null;
  }
}
