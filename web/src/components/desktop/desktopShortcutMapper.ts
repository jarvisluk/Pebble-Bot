export interface DesktopKeyEvent {
  kind: 'key' | 'keydown' | 'keyup';
  key: string;
  code: string;
  ctrl?: boolean;
  alt?: boolean;
  shift?: boolean;
  meta?: boolean;
}

export type DesktopKeyMapMode = 'auto' | 'swap_cmd_ctrl' | 'raw';
export type ClientOSPlatform = 'darwin' | 'windows' | 'linux';

const MAC_SHORTCUT_KEYS_FROM_NON_MAC = new Set([
  'a', 'c', 'v', 'x', 'z', 'y', 's', 'f', 'g', 'p', 'r', 't', 'w', 'n', 'o', 'l', 'k', 'b', 'i', 'u', '+', '-', '=', '0', '/', '[', ']',
]);
const WORD_NAV_KEYS = new Set(['ArrowLeft', 'ArrowRight', 'Backspace', 'Delete']);
const SYSTEM_PASSTHROUGH_PRIMARY_KEYS = new Set(['t', 'w', 'n', 'r', 'l', 'q', 'tab']);
const SYSTEM_PASSTHROUGH_FUNCTION_KEYS = new Set(['F5', 'F11', 'F12']);

export function normalizeKeyMapMode(modeOrEnabled: boolean | DesktopKeyMapMode): DesktopKeyMapMode {
  if (typeof modeOrEnabled === 'boolean') {
    return modeOrEnabled ? 'auto' : 'raw';
  }
  if (modeOrEnabled === 'swap_cmd_ctrl' || modeOrEnabled === 'raw') {
    return modeOrEnabled;
  }
  return 'auto';
}

export function detectClientPlatform(
  nav: { platform?: string; userAgent?: string } | null | undefined = typeof navigator !== 'undefined' ? navigator : null
): ClientOSPlatform {
  const raw = `${nav?.platform || ''} ${nav?.userAgent || ''}`.toLowerCase();
  if (/mac|iphone|ipad|ipod/.test(raw)) return 'darwin';
  if (/win/.test(raw)) return 'windows';
  return 'linux';
}

export function isRemoteMacPlatform(remotePlatform: string): boolean {
  const normalized = (remotePlatform || '').trim().toLowerCase();
  return normalized === 'darwin' || normalized === 'macos' || normalized === 'mac';
}

export function shouldAutoEnableSwapCmdCtrl(clientPlatform: string, remotePlatform: string): boolean {
  const clientTrimmed = (clientPlatform || '').trim();
  const remoteTrimmed = (remotePlatform || '').trim();
  if (!clientTrimmed || !remoteTrimmed) return false;
  return isRemoteMacPlatform(clientTrimmed) !== isRemoteMacPlatform(remoteTrimmed);
}

export function shouldSuppressStandaloneMeta(
  clientIsMac: boolean,
  remotePlatform: string,
  modeOrEnabled: boolean | DesktopKeyMapMode
): boolean {
  const mode = normalizeKeyMapMode(modeOrEnabled);
  if (mode !== 'auto' || !clientIsMac) return false;
  const trimmed = (remotePlatform || '').trim();
  if (!trimmed) return false;
  return !isRemoteMacPlatform(trimmed);
}

export function shouldCaptureSystemShortcut(
  ev: { key: string; code?: string; ctrl?: boolean; alt?: boolean; meta?: boolean; shift?: boolean },
  captureShortcuts: boolean,
  clientIsMac: boolean
): boolean {
  if (captureShortcuts) return true;
  const key = ev.key || '';
  if (SYSTEM_PASSTHROUGH_FUNCTION_KEYS.has(key)) return false;
  const primary = clientIsMac ? Boolean(ev.meta) && !ev.ctrl && !ev.alt : Boolean(ev.ctrl) && !ev.meta && !ev.alt;
  if (primary && SYSTEM_PASSTHROUGH_PRIMARY_KEYS.has(key.toLowerCase())) {
    return false;
  }
  if (ev.alt && !ev.ctrl && !ev.meta && key === 'Tab') {
    return false;
  }
  return true;
}

export function translateDesktopShortcutEvent(
  ev: DesktopKeyEvent,
  clientIsMac: boolean,
  remotePlatform: string,
  modeOrEnabled: boolean | DesktopKeyMapMode
): DesktopKeyEvent {
  const mode = normalizeKeyMapMode(modeOrEnabled);
  if (mode === 'raw') return ev;

  const { key } = ev;
  const ctrl = !!ev.ctrl;
  const alt = !!ev.alt;
  const meta = !!ev.meta;

  if (mode === 'swap_cmd_ctrl') {
    if (key === 'Meta') {
      return {
        ...ev,
        key: 'Control',
        code: ev.code === 'MetaRight' ? 'ControlRight' : 'ControlLeft',
        ctrl: ev.kind === 'keyup' ? false : true,
        meta: false,
      };
    }
    if (key === 'Control') {
      return {
        ...ev,
        key: 'Meta',
        code: ev.code === 'ControlRight' ? 'MetaRight' : 'MetaLeft',
        ctrl: false,
        meta: ev.kind === 'keyup' ? false : true,
      };
    }
    if (!key) {
      return ev;
    }
    if (ctrl !== meta) {
      const isModOnly = key === 'Alt' || key === 'Shift';
      const atomicKind: DesktopKeyEvent['kind'] = !isModOnly && ev.kind === 'keydown' && meta ? 'key' : ev.kind;
      return {
        ...ev,
        kind: atomicKind,
        ctrl: meta,
        meta: ctrl,
      };
    }
    return ev;
  }

  const trimmed = (remotePlatform || '').trim();
  if (!trimmed) return ev;
  if (!key || key === 'Meta' || key === 'Control' || key === 'Alt' || key === 'Shift') {
    return ev;
  }
  const remoteIsMac = isRemoteMacPlatform(trimmed);
  if (clientIsMac && !remoteIsMac) {
    if (meta && !ctrl && !alt) {
      const atomicKind: DesktopKeyEvent['kind'] = ev.kind === 'keydown' ? 'key' : ev.kind;
      if (key === 'ArrowLeft') {
        return { ...ev, kind: atomicKind, key: 'Home', code: 'Home', meta: false };
      }
      if (key === 'ArrowRight') {
        return { ...ev, kind: atomicKind, key: 'End', code: 'End', meta: false };
      }
      if (key === 'ArrowUp') {
        return { ...ev, kind: atomicKind, key: 'Home', code: 'Home', ctrl: true, meta: false };
      }
      if (key === 'ArrowDown') {
        return { ...ev, kind: atomicKind, key: 'End', code: 'End', ctrl: true, meta: false };
      }
      if (key === 'Tab') {
        return { ...ev, kind: atomicKind, alt: true, meta: false };
      }
      return { ...ev, kind: atomicKind, ctrl: true, meta: false };
    }
    if (alt && !ctrl && !meta && WORD_NAV_KEYS.has(key)) {
      const atomicKind: DesktopKeyEvent['kind'] = ev.kind === 'keydown' ? 'key' : ev.kind;
      return { ...ev, kind: atomicKind, ctrl: true, alt: false };
    }
    return ev;
  }
  if (!clientIsMac && remoteIsMac) {
    if (ctrl && !meta && !alt) {
      const atomicKind: DesktopKeyEvent['kind'] = ev.kind === 'keydown' ? 'key' : ev.kind;
      if (WORD_NAV_KEYS.has(key)) {
        return { ...ev, kind: atomicKind, alt: true, ctrl: false };
      }
      if (MAC_SHORTCUT_KEYS_FROM_NON_MAC.has(key.toLowerCase())) {
        return { ...ev, kind: atomicKind, meta: true, ctrl: false };
      }
    }
  }
  return ev;
}
