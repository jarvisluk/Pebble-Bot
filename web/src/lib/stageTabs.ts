import type { MessageMedia, StageKind, StageRef, StageTab } from '../types'; import { parseLoopbackHttpLink } from './workspaceLinks.ts'; export interface BotStageState { tabs: StageTab[]; activeTabId: string; unreadLatestStageId?: string; } export const EMPTY_BOT_STAGE_STATE: BotStageState = { tabs: [], activeTabId: '' }; type TranslateFn = (key: string, vars?: Record<string, string | number>) => string; let newTabCounter = 0; export function basenameOf(rawPath?: string): string {
  if (!rawPath) return '';
  let end = rawPath.length;
  while (end > 0 && rawPath.charCodeAt(end - 1) === 47) end -= 1;
  if (end === 0) return '';
  const idx = rawPath.lastIndexOf('/', end - 1);
  return idx >= 0 ? rawPath.slice(idx + 1, end) : end === rawPath.length ? rawPath : rawPath.slice(0, end);
} export function normalizeStageKind(kind: StageKind, path?: string): StageKind { if (kind === 'files' && (path || '').trim() !== '') { return 'file'; } return kind; } export function createNewTab(t: TranslateFn, idSuffix?: string): StageTab { const suffix = idSuffix || `${Date.now()}_${++newTabCounter}`; return { id: `new:${suffix}`, kind: 'new', title: t('stageNewTab'), closable: true }; }
export function createFilesTab(t: TranslateFn, dirPath?: string): StageTab { const clean = (dirPath || '').trim().replace(/^\/+|\/+$/g, ''); const base = clean ? basenameOf(clean) : ''; return { id: 'files', kind: 'files', title: base || t('stageFilesTab'), subtitle: clean || undefined, path: clean || undefined, closable: true }; } export function createFileTab(path: string, title?: string): StageTab { const clean = path.trim(); const base = basenameOf(clean) || clean; return { id: `file:${clean}`, kind: 'file', title: (title || '').trim() || base, subtitle: clean, path: clean, closable: true }; } export function isMediaFileTab(tab?: Pick<StageTab, 'kind' | 'url'> | null): boolean { return Boolean(tab && tab.kind === 'file' && typeof tab.url === 'string' && tab.url.trim().startsWith('/api/media/')); } export function createMediaFileTab(media: Pick<MessageMedia, 'id' | 'url' | 'name' | 'size'>, botId?: string): StageTab { const cleanUrl = (media.url || '').trim(); const rawName = (media.name || '').trim(); const urlBase = basenameOf(cleanUrl.split('?')[0]); const displayName = rawName || urlBase || media.id || 'file'; return { id: `media:${media.id}`, kind: 'file', title: displayName, subtitle: undefined, botId, path: displayName, url: cleanUrl, closable: true }; } export function createDesktopGridTab(t: TranslateFn): StageTab { return { id: 'desktop_grid', kind: 'desktop_grid', title: t('stageAllScreens'), closable: true }; }
export function createDesktopTab(t: TranslateFn, target = 'local', label?: string): StageTab { const resolved = (target || '').trim() || 'local'; return { id: resolved === 'local' ? 'desktop' : `desktop:${resolved}`, kind: 'desktop', title: (label || '').trim() || t('stageDesktopTab'), subtitle: resolved !== 'local' ? resolved : undefined, target: resolved, closable: true }; }
export function createTaskTab(task: { id: string; title?: string; routineName?: string; prompt?: string; botId?: string; deviceId?: string; kind?: string; }, t?: TranslateFn): StageTab {
  const rawTitle = (task.title || task.routineName || '').trim();
  let title = rawTitle;
  if (!title) {
    const trimmedPrompt = (task.prompt || '').trim();
    let firstLine = '';
    if (trimmedPrompt) {
      const nlIdx = trimmedPrompt.indexOf('\n');
      if (nlIdx === -1) {
        firstLine = trimmedPrompt;
      } else {
        const end = nlIdx > 0 && trimmedPrompt.charCodeAt(nlIdx - 1) === 13 ? nlIdx - 1 : nlIdx;
        firstLine = trimmedPrompt.slice(0, end);
      }
    }
    const fallbackLine = firstLine.length > 64 ? `${firstLine.slice(0, 61)}…` : firstLine;
    title = fallbackLine || (t ? t('stageTaskTab') : task.id);
  }
  const remoteDevice = task.deviceId && task.deviceId !== 'local' ? task.deviceId : '';
  const subtitle = task.kind
    ? (remoteDevice ? `${task.kind} · ${remoteDevice}` : task.kind)
    : (remoteDevice || undefined);
  return { id: `task:${task.id}`, kind: 'task', title, subtitle, botId: task.botId, taskId: task.id, closable: true };
}
export function createRippleTab(ripple: { id: string; title?: string; goal?: string; botId?: string; status?: string; }, t?: TranslateFn): StageTab { const title = (ripple.title || '').trim() || (t ? t('stageRippleTab') : ripple.id); return { id: `ripple:${ripple.id}`, kind: 'ripple', title, subtitle: (ripple.goal || '').trim() || ripple.status || undefined, botId: ripple.botId, rippleId: ripple.id, closable: true }; } export function createTerminalTab(term: { id: string; title?: string; botId?: string; target?: string; targetName?: string; taskId?: string; }, t: TranslateFn): StageTab { const title = (term.title || '').trim() || t('stageTerminalTab'); return { id: `terminal:${term.id}`, kind: 'terminal', title, subtitle: term.target && term.target !== 'local' ? (term.targetName || term.target) : undefined, botId: term.botId, target: term.target || 'local', taskId: term.taskId, terminalId: term.id, closable: true }; }
export function normalizeBrowserPath(rawPath?: string): string { const clean = (rawPath || '').trim(); if (!clean) return '/'; return clean.startsWith('/') ? clean : `/${clean}`; } export function parseBrowserTabPortAndPath(tab: Pick<StageTab, 'url' | 'path' | 'id'>): { port: number; path: string; } { const parsed = tab.url ? parseLoopbackHttpLink(tab.url) : null; if (parsed) { return { port: parsed.port, path: tab.path ? normalizeBrowserPath(tab.path) : parsed.path }; } const tailPortMatch = /:(\d{1,5})$/.exec(tab.id || ''); const fallbackPort = tailPortMatch ? Number(tailPortMatch[1]) : 0; return { port: Number.isInteger(fallbackPort) && fallbackPort >= 1 && fallbackPort <= 65535 ? fallbackPort : 0, path: normalizeBrowserPath(tab.path) }; }
export function createBrowserTab(opts: { target?: string; port: number; deviceName?: string; title?: string; path?: string; botId?: string; }, t?: TranslateFn): StageTab { const resolvedTarget = (opts.target || '').trim() || 'local'; const cleanPath = normalizeBrowserPath(opts.path); const scheme = `${'http'}://`; const url = `${scheme}localhost:${opts.port}${cleanPath}`; const explicitTitle = (opts.title || '').trim(); const deviceLabel = (opts.deviceName || '').trim(); const title = explicitTitle || (deviceLabel ? `${deviceLabel} :${opts.port}` : t ? `${t('stageBrowserTab')} :${opts.port}` : `:${opts.port}`); const subtitle = deviceLabel ? `${deviceLabel} · :${opts.port}` : resolvedTarget !== 'local' ? `${resolvedTarget} · :${opts.port}` : `:${opts.port}`; return { id: `browser:${resolvedTarget}:${opts.port}`, kind: 'browser', title, subtitle, botId: opts.botId, target: resolvedTarget, url, path: cleanPath, closable: true }; }
export function stageTabFromRef(ref: StageRef, t: TranslateFn, botId?: string): StageTab {
  const kind = normalizeStageKind(ref.kind, ref.path); if (kind === 'file') { const cleanPath = (ref.path || '').trim(); const cleanUrl = (ref.url || '').trim(); const base = basenameOf(cleanPath) || cleanPath || 'file'; return { id: (ref.id || '').trim() || (cleanUrl.startsWith('/api/media/') ? `media:${cleanPath}` : `file:${cleanPath}`), kind: 'file', title: (ref.title || '').trim() || base, subtitle: (ref.subtitle || '').trim() || (cleanUrl.startsWith('/api/media/') ? undefined : cleanPath || undefined), botId, path: cleanPath, url: cleanUrl || undefined, closable: ref.closable !== false }; } if (kind === 'files') { return { id: (ref.id || '').trim() || 'files', kind: 'files', title: (ref.title || '').trim() || t('stageFilesTab'), subtitle: (ref.subtitle || '').trim() || undefined, botId, closable: ref.closable !== false }; } if (kind === 'desktop_grid') { return { id: (ref.id || '').trim() || 'desktop_grid', kind: 'desktop_grid', title: (ref.title || '').trim() || t('stageAllScreens'), subtitle: (ref.subtitle || '').trim() || undefined, botId, closable: ref.closable !== false }; }
  if (kind === 'desktop') { const target = (ref.target || '').trim() || 'local'; return { id: (ref.id || '').trim() || (target === 'local' ? 'desktop' : `desktop:${target}`), kind: 'desktop', title: (ref.title || '').trim() || t('stageDesktopTab'), subtitle: (ref.subtitle || '').trim() || (target !== 'local' ? target : undefined), botId, target, closable: ref.closable !== false }; } if (kind === 'task') { const rawId = (ref.id || '').trim(); const taskId = (ref.taskId || '').trim() || (rawId.startsWith('task:') ? rawId.slice('task:'.length) : rawId); return { id: rawId || (taskId ? `task:${taskId}` : `task:${Date.now()}`), kind: 'task', title: (ref.title || '').trim() || t('stageTaskTab'), subtitle: (ref.subtitle || '').trim() || undefined, botId, taskId: taskId || undefined, closable: ref.closable !== false }; }
  if (kind === 'ripple') { const rawId = (ref.id || '').trim(); const rippleId = (ref.rippleId || '').trim() || (rawId.startsWith('ripple:') ? rawId.slice('ripple:'.length) : rawId); return { id: rawId || (rippleId ? `ripple:${rippleId}` : `ripple:${Date.now()}`), kind: 'ripple', title: (ref.title || '').trim() || t('stageRippleTab'), subtitle: (ref.subtitle || '').trim() || undefined, botId, rippleId: rippleId || undefined, closable: ref.closable !== false }; } if (kind === 'terminal') { const rawId = (ref.id || '').trim(); const terminalId = (ref.terminalId || '').trim() || (rawId.startsWith('terminal:') ? rawId.slice('terminal:'.length) : rawId); return { id: rawId || (terminalId ? `terminal:${terminalId}` : `terminal:${Date.now()}`), kind: 'terminal', title: (ref.title || '').trim() || t('stageTerminalTab'), subtitle: (ref.subtitle || '').trim() || undefined, botId, target: ref.target || 'local', taskId: ref.taskId, terminalId: terminalId || undefined, closable: ref.closable !== false }; }
  if (kind === 'browser') { const parsed = ref.url ? parseLoopbackHttpLink(ref.url) : null; const payloadPort = ref.payload && typeof ref.payload.port === 'number' ? Math.trunc(ref.payload.port) : 0; const port = parsed?.port || (payloadPort >= 1 && payloadPort <= 65535 ? payloadPort : 0); if (port > 0) { const target = (ref.target || '').trim() || 'local'; const tab = createBrowserTab({ target, port, title: ref.title, path: ref.path || parsed?.path, botId }, t); return { ...tab, subtitle: (ref.subtitle || '').trim() || tab.subtitle, closable: ref.closable !== false }; } } const fallbackId = (ref.id || '').trim() || `${kind}:${Date.now()}`; return { id: fallbackId, kind, title: (ref.title || '').trim() || kind, subtitle: (ref.subtitle || '').trim() || ref.url || ref.resourceUri || undefined, botId, path: ref.path, url: ref.url, resourceUri: ref.resourceUri, target: ref.target, closable: ref.closable !== false };
}
export function upsertTab(state: BotStageState | undefined, tab: StageTab, activate = true): BotStageState {
  const prev = state || EMPTY_BOT_STAGE_STATE;
  const idx = prev.tabs.findIndex((x) => x.id === tab.id);
  const nextActiveId = activate ? tab.id : prev.activeTabId || tab.id;
  if (idx >= 0) {
    const existing = prev.tabs[idx];
    let unchanged = true;
    for (const k in tab) {
      if (!Object.prototype.hasOwnProperty.call(tab, k)) continue;
      if (!Object.is((existing as unknown as Record<string, unknown>)[k], (tab as unknown as Record<string, unknown>)[k])) {
        unchanged = false;
        break;
      }
    }
    if (unchanged) {
      if (state && nextActiveId === prev.activeTabId) return prev;
      return { ...prev, activeTabId: nextActiveId };
    }
    const nextTabs = prev.tabs.slice();
    nextTabs[idx] = { ...existing, ...tab };
    return { ...prev, tabs: nextTabs, activeTabId: nextActiveId };
  }
  return { ...prev, tabs: [...prev.tabs, tab], activeTabId: nextActiveId };
}
export function replaceNewTabOrOpen(state: BotStageState | undefined, targetTab: StageTab): BotStageState { const prev = state || EMPTY_BOT_STAGE_STATE; const active = prev.tabs.find((x) => x.id === prev.activeTabId); if (!active || active.kind !== 'new') { return upsertTab(prev, targetTab, true); } const existingIdx = prev.tabs.findIndex((x) => x.id === targetTab.id); if (existingIdx >= 0) { const filtered = prev.tabs.filter((x) => x.id !== active.id); return { ...prev, tabs: filtered.map((x) => (x.id === targetTab.id ? { ...x, ...targetTab } : x)), activeTabId: targetTab.id }; } return { ...prev, tabs: prev.tabs.map((x) => (x.id === active.id ? targetTab : x)), activeTabId: targetTab.id }; }
export function replaceStageTab(state: BotStageState | undefined, oldTabId: string, nextTab: StageTab): BotStageState { const prev = state || EMPTY_BOT_STAGE_STATE; const idx = prev.tabs.findIndex((x) => x.id === oldTabId); if (idx < 0) { return upsertTab(prev, nextTab, true); } const nextTabs = prev.tabs.map((x, i) => (i === idx ? nextTab : x)); return { ...prev, tabs: nextTabs, activeTabId: prev.activeTabId === oldTabId ? nextTab.id : prev.activeTabId }; } export function closeTab(state: BotStageState | undefined, tabId: string, t: TranslateFn): BotStageState { const prev = state || EMPTY_BOT_STAGE_STATE; const idx = prev.tabs.findIndex((x) => x.id === tabId); if (idx < 0) return prev; const remaining = prev.tabs.filter((x) => x.id !== tabId); if (remaining.length === 0) { const fallback = createNewTab(t); return { ...prev, tabs: [fallback], activeTabId: fallback.id }; } const nextActive = prev.activeTabId === tabId ? remaining[Math.min(idx, remaining.length - 1)].id : prev.activeTabId; return { ...prev, tabs: remaining, activeTabId: nextActive }; }
export function ensureNonEmptyStageState(state: BotStageState | undefined, t: TranslateFn): BotStageState { if (state && state.tabs.length > 0) { if (state.tabs.some((x) => x.id === state.activeTabId)) return state; return { ...state, activeTabId: state.tabs[0].id }; } const fresh = createNewTab(t, 'default'); return { tabs: [fresh], activeTabId: fresh.id, unreadLatestStageId: state?.unreadLatestStageId }; }
