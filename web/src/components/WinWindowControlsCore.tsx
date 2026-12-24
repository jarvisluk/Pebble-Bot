// GENERATED FROM pebble-kit/sdk/web/WinWindowControls.tsx
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-web-desktop.sh to update.

import { useEffect, useState } from 'react';

export interface WinWindowControlsProps {
  onDarkStage?: boolean;
  labels?: {
    groupLabel?: string;
    minimize?: string;
    maximize?: string;
    restore?: string;
    close?: string;
  };
}

type WinWindowAction = 'minimize' | 'maximize' | 'close';

type WinBridgeWindow = Window & {
  __pebbleWinShell?: boolean;
  __pebbleWailsReadySent?: boolean;
  _wails?: { invoke?: (msg: string) => void };
  chrome?: { webview?: { postMessage?: (msg: string) => void } };
  wails?: { Events?: { Emit?: (eventName: string) => void } };
};

function emitWinAction(action: WinWindowAction) {
  const eventName = `pebble:win:${action}`;
  const msg = `wails:event:emit:${eventName}`;
  const w = window as unknown as WinBridgeWindow;
  if (typeof w._wails?.invoke === 'function') {
    w._wails.invoke(msg);
    return;
  }
  if (typeof w.chrome?.webview?.postMessage === 'function') {
    w.chrome.webview.postMessage(msg);
    return;
  }
  w.wails?.Events?.Emit?.(eventName);
}

export function WinWindowControls({ onDarkStage = false, labels }: WinWindowControlsProps) {
  const [maximized, setMaximized] = useState(
    () => typeof document !== 'undefined' && document.documentElement.classList.contains('win-maximized'),
  );

  useEffect(() => {
    const root = document.documentElement;
    const w = window as unknown as WinBridgeWindow;
    const isMobile = /iPhone|iPad|iPod|Android|Mobile/i.test(navigator.userAgent);
    const isWinOS = /Win/i.test(navigator.platform) || /Windows/i.test(navigator.userAgent);
    if (!isMobile && isWinOS && (w.__pebbleWinShell || w._wails || w.chrome?.webview)) {
      w.__pebbleWinShell = true;
      root.classList.add('win-app');
      if (!w.__pebbleWailsReadySent) {
        w.__pebbleWailsReadySent = true;
        if (typeof w._wails?.invoke === 'function') {
          w._wails.invoke('wails:runtime:ready');
        } else if (typeof w.chrome?.webview?.postMessage === 'function') {
          w.chrome.webview.postMessage('wails:runtime:ready');
        }
      }
    }
    const sync = () => setMaximized(root.classList.contains('win-maximized'));
    sync();
    const obs = new MutationObserver(sync);
    obs.observe(root, { attributes: true, attributeFilter: ['class'] });
    return () => obs.disconnect();
  }, []);

  const groupLabel = labels?.groupLabel ?? 'Window controls';
  const minLabel = labels?.minimize ?? 'Minimize';
  const maxLabel = maximized ? (labels?.restore ?? 'Restore') : (labels?.maximize ?? 'Maximize');
  const closeLabel = labels?.close ?? 'Close';

  return (
    <div
      className={`win-caption-controls${onDarkStage ? ' on-dark-stage' : ''}`}
      role="group"
      aria-label={groupLabel}
    >
      <button
        type="button"
        className="win-caption-btn win-cap-btn win-cap-min"
        aria-label={minLabel}
        title={minLabel}
        onClick={() => emitWinAction('minimize')}
      >
        <svg width="10" height="10" viewBox="0 0 10 10" fill="none" aria-hidden="true">
          <path d="M1 5h8" stroke="currentColor" strokeWidth="1" />
        </svg>
      </button>
      <button
        type="button"
        className="win-caption-btn win-cap-btn win-cap-max-btn"
        aria-label={maxLabel}
        title={maxLabel}
        onClick={() => emitWinAction('maximize')}
      >
        <svg className="win-icon-max win-cap-max" width="10" height="10" viewBox="0 0 10 10" fill="none" aria-hidden="true">
          <rect x="1.5" y="1.5" width="7" height="7" stroke="currentColor" strokeWidth="1" />
        </svg>
        <svg className="win-icon-restore win-cap-restore" width="10" height="10" viewBox="0 0 10 10" fill="none" aria-hidden="true">
          <path d="M3.5 1.5h5v5" stroke="currentColor" strokeWidth="1" />
          <rect x="1.5" y="3.5" width="5" height="5" stroke="currentColor" strokeWidth="1" />
        </svg>
      </button>
      <button
        type="button"
        className="win-caption-btn win-cap-btn win-caption-close win-cap-close"
        aria-label={closeLabel}
        title={closeLabel}
        onClick={() => emitWinAction('close')}
      >
        <svg width="10" height="10" viewBox="0 0 10 10" fill="none" aria-hidden="true">
          <path d="M1.5 1.5l7 7M8.5 1.5l-7 7" stroke="currentColor" strokeWidth="1" />
        </svg>
      </button>
    </div>
  );
}
