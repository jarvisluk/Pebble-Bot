export interface DesktopKeyEvent {
  kind: 'key' | 'keydown' | 'keyup';
  key: string;
  code: string;
  ctrl?: boolean;
  alt?: boolean;
  shift?: boolean;
  meta?: boolean;
}

const MAC_SHORTCUT_KEYS_FROM_NON_MAC = new Set([
  'a', 'c', 'v', 'x', 'z', 'y', 's', 'f', 'g', 'p', 'r', 't', 'w', 'n', 'o', 'l', 'k',
  'b', 'i', 'u', '+', '-', '=', '0', '/', '[', ']',
]);

const WORD_NAV_KEYS = new Set(['ArrowLeft', 'ArrowRight', 'Backspace', 'Delete']);

export function isRemoteMacPlatform(remotePlatform: string): boolean {
  const normalized = (remotePlatform || '').trim().toLowerCase();
  return normalized === 'darwin' || normalized === 'macos' || normalized === 'mac';
}

export function shouldSuppressStandaloneMeta(
  clientIsMac: boolean,
  remotePlatform: string,
  enabled: boolean,
): boolean {
  if (!enabled || !clientIsMac) return false;
  const trimmed = (remotePlatform || '').trim();
  if (!trimmed) return false;
  return !isRemoteMacPlatform(trimmed);
}

export function translateDesktopShortcutEvent(
  ev: DesktopKeyEvent,
  clientIsMac: boolean,
  remotePlatform: string,
  enabled: boolean,
): DesktopKeyEvent {
  if (!enabled) return ev;
  const trimmed = (remotePlatform || '').trim();
  if (!trimmed) return ev;

  const { key } = ev;
  if (!key || key === 'Meta' || key === 'Control' || key === 'Alt' || key === 'Shift') {
    return ev;
  }

  const ctrl = !!ev.ctrl;
  const alt = !!ev.alt;
  const meta = !!ev.meta;
  const remoteIsMac = isRemoteMacPlatform(trimmed);

  if (clientIsMac && !remoteIsMac) {
    // macOS browser -> Linux / Windows remote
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
    // Windows / Linux browser -> macOS remote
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
