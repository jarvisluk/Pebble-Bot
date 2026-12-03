import type { LangPref, SettingsTab, ThemePref } from '../types';

export type BotHashPanel = 'chat' | 'detail' | 'info' | 'files' | 'stage';
export type BotStageKind = 'task' | 'ripple' | 'file' | 'files' | 'desktop' | 'new';
export type HashScrollPosition = 'top' | 'bottom';

export interface HashRouteScrollRequest {
  seq: number;
  botId: string;
  position: HashScrollPosition;
}

export interface HashRouteAppearance {
  theme?: ThemePref;
  lang?: LangPref;
}

export type HashRoute =
  | ({ kind: 'chat' } & HashRouteAppearance)
  | ({
      kind: 'bot';
      botId: string;
      panel: BotHashPanel;
      stageKind?: BotStageKind;
      taskId?: string;
      rippleId?: string;
      path?: string;
      scroll?: HashScrollPosition;
    } & HashRouteAppearance)
  | ({ kind: 'settings'; tab: SettingsTab } & HashRouteAppearance)
  | ({ kind: 'close-settings' } & HashRouteAppearance)
  | ({ kind: 'create-bot' } & HashRouteAppearance)
  | ({ kind: 'desktop'; target?: string; botId?: string } & HashRouteAppearance)
  | ({ kind: 'appearance' } & HashRouteAppearance);

export const VALID_SETTINGS_TABS: readonly SettingsTab[] = [
  'general',
  'models',
  'context',
  'memory',
  'desktop',
  'remote',
  'projects',
];

export const VALID_BOT_PANELS: readonly BotHashPanel[] = [
  'chat',
  'detail',
  'info',
  'files',
  'stage',
];

export const VALID_BOT_STAGE_KINDS: readonly BotStageKind[] = [
  'task',
  'ripple',
  'file',
  'files',
  'desktop',
  'new',
];

export const VALID_SCROLL_POSITIONS: readonly HashScrollPosition[] = ['top', 'bottom'];

function safeDecodeSegment(raw: string): string | null {
  try {
    return decodeURIComponent(raw);
  } catch {
    return null;
  }
}

function getQueryParam(params: URLSearchParams, name: string): string | null {
  const direct = params.get(name);
  if (direct !== null) return direct;
  const lower = name.toLowerCase();
  for (const [k, v] of params.entries()) {
    if (k.toLowerCase() === lower) return v;
  }
  return null;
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
  const v = raw.trim().toLowerCase();
  if (v === 'zh-cn') return 'zh-CN';
  if (v === 'en') return 'en';
  if (v === 'system') return 'system';
  return undefined;
}

function parseBotPanel(raw: string | null): BotHashPanel {
  if (!raw) return 'chat';
  const v = raw.trim().toLowerCase();
  if ((VALID_BOT_PANELS as readonly string[]).includes(v)) {
    return v as BotHashPanel;
  }
  return 'chat';
}

function parseBotStageKind(raw: string | null): BotStageKind | undefined {
  if (!raw) return undefined;
  const v = raw.trim().toLowerCase();
  if ((VALID_BOT_STAGE_KINDS as readonly string[]).includes(v)) {
    return v as BotStageKind;
  }
  return undefined;
}

function parseScrollPosition(raw: string | null): HashScrollPosition | undefined {
  if (!raw) return undefined;
  const v = raw.trim().toLowerCase();
  if ((VALID_SCROLL_POSITIONS as readonly string[]).includes(v)) {
    return v as HashScrollPosition;
  }
  return undefined;
}

function parseSettingsTab(raw: string): SettingsTab | null {
  const v = raw.trim().toLowerCase();
  if ((VALID_SETTINGS_TABS as readonly string[]).includes(v)) {
    return v as SettingsTab;
  }
  return null;
}

/**
 * Parses a Web UI URL hash (`#/<path>[?<query>]`) into a typed route object.
 * Never reads authentication tokens or credentials from the hash or query string.
 * Returns null for empty or unrecognized hashes.
 */
export function parseHashRoute(hash: string): HashRoute | null {
  if (typeof hash !== 'string') return null;
  const trimmed = hash.trim();
  if (!trimmed.startsWith('#/')) return null;

  const body = trimmed.slice(2);
  const qIdx = body.indexOf('?');
  const rawPath = (qIdx >= 0 ? body.slice(0, qIdx) : body).replace(/\/+$/, '');
  const rawQuery = qIdx >= 0 ? body.slice(qIdx + 1) : '';

  if (!rawPath) return null;

  const rawSegments = rawPath.split('/');
  const segments: string[] = [];
  for (const seg of rawSegments) {
    if (!seg) return null;
    const decoded = safeDecodeSegment(seg);
    if (decoded === null) return null;
    segments.push(decoded);
  }

  const params = new URLSearchParams(rawQuery);
  const appearance: HashRouteAppearance = {};
  const theme = parseThemePref(getQueryParam(params, 'theme'));
  const lang = parseLangPref(getQueryParam(params, 'lang'));
  if (theme !== undefined) appearance.theme = theme;
  if (lang !== undefined) appearance.lang = lang;

  const head = segments[0].toLowerCase();

  switch (head) {
    case 'chat':
      if (segments.length !== 1) return null;
      return { kind: 'chat', ...appearance };

    case 'bot': {
      if (segments.length !== 2) return null;
      const botId = segments[1].trim();
      if (!botId) return null;

      const explicitKind = parseBotStageKind(getQueryParam(params, 'kind'));
      const taskId = parseNonEmptyParam(getQueryParam(params, 'taskId'));
      const rippleId = parseNonEmptyParam(getQueryParam(params, 'rippleId'));
      const path = parseNonEmptyParam(getQueryParam(params, 'path'));
      const scroll = parseScrollPosition(getQueryParam(params, 'scroll'));

      const stageKind: BotStageKind | undefined =
        explicitKind ?? (taskId ? 'task' : rippleId ? 'ripple' : path ? 'file' : undefined);

      const rawPanel = getQueryParam(params, 'panel');
      const hasExplicitPanel = Boolean(rawPanel && rawPanel.trim());
      const panel: BotHashPanel = hasExplicitPanel
        ? parseBotPanel(rawPanel)
        : stageKind
          ? 'stage'
          : 'chat';

      const route: Extract<HashRoute, { kind: 'bot' }> = {
        kind: 'bot',
        botId,
        panel,
        ...appearance,
      };
      if (stageKind !== undefined) route.stageKind = stageKind;
      if (taskId !== undefined) route.taskId = taskId;
      if (rippleId !== undefined) route.rippleId = rippleId;
      if (path !== undefined) route.path = path;
      if (scroll !== undefined) route.scroll = scroll;
      return route;
    }

    case 'settings': {
      if (segments.length === 1) {
        return { kind: 'settings', tab: 'general', ...appearance };
      }
      if (segments.length === 2) {
        const tab = parseSettingsTab(segments[1]);
        if (!tab) return null;
        return { kind: 'settings', tab, ...appearance };
      }
      return null;
    }

    case 'close-settings':
      if (segments.length !== 1) return null;
      return { kind: 'close-settings', ...appearance };

    case 'create-bot':
      if (segments.length !== 1) return null;
      return { kind: 'create-bot', ...appearance };

    case 'desktop': {
      if (segments.length !== 1) return null;
      const target = (getQueryParam(params, 'target') || '').trim();
      const botId = (getQueryParam(params, 'bot') || '').trim();
      const route: HashRoute = { kind: 'desktop', ...appearance };
      if (target) route.target = target;
      if (botId) route.botId = botId;
      return route;
    }

    case 'appearance':
      if (segments.length !== 1) return null;
      return { kind: 'appearance', ...appearance };

    default:
      return null;
  }
}
