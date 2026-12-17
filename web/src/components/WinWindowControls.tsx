import React, { useEffect, useState } from 'react';
import { resolveLang, translate } from '../lib/i18n';
import type { ResolvedLang } from '../types';

function emitWinAction(action: 'minimize' | 'maximize' | 'close') {
  const msg = `wails:event:emit:pebble:win:${action}`;
  const w = window as unknown as {
    _wails?: { invoke?: (m: string) => void };
    chrome?: { webview?: { postMessage?: (m: string) => void } };
  };
  if (w._wails?.invoke) w._wails.invoke(msg);
  else w.chrome?.webview?.postMessage?.(msg);
}

function readDocumentLang(): ResolvedLang {
  const raw = document.documentElement.lang;
  if (raw === 'zh-CN' || raw === 'en') return raw;
  return resolveLang();
}

export const WinWindowControls: React.FC = () => {
  const [maximized, setMaximized] = useState(
    () => typeof document !== 'undefined' && document.documentElement.classList.contains('win-maximized'),
  );
  const [lang, setLang] = useState<ResolvedLang>(() =>
    typeof document !== 'undefined' ? readDocumentLang() : 'en',
  );

  useEffect(() => {
    const root = document.documentElement;
    const w = window as unknown as {
      __pebbleWinShell?: boolean;
      __pebbleWailsReadySent?: boolean;
      _wails?: { invoke?: (m: string) => void };
      chrome?: { webview?: { postMessage?: (m: string) => void } };
    };
    const isMobile = /iPhone|iPad|iPod|Android|Mobile/i.test(navigator.userAgent);
    const isWinOS = /Win/i.test(navigator.platform) || /Windows/i.test(navigator.userAgent);
    if (!isMobile && isWinOS && (w.__pebbleWinShell || w._wails || w.chrome?.webview)) {
      w.__pebbleWinShell = true;
      root.classList.add('win-app');
      if (!w.__pebbleWailsReadySent) {
        w.__pebbleWailsReadySent = true;
        if (w._wails?.invoke) w._wails.invoke('wails:runtime:ready');
        else w.chrome?.webview?.postMessage?.('wails:runtime:ready');
      }
    }
    const sync = () => {
      setMaximized(root.classList.contains('win-maximized'));
      setLang(readDocumentLang());
    };
    sync();
    const obs = new MutationObserver(sync);
    obs.observe(root, { attributes: true, attributeFilter: ['class', 'lang'] });
    return () => obs.disconnect();
  }, []);

  const minLabel = translate(lang, 'winMinimize');
  const maxLabel = translate(lang, maximized ? 'winRestore' : 'winMaximize');
  const closeLabel = translate(lang, 'close');

  return (
    <div className="win-caption-controls" role="group" aria-label="Window controls">
      <button
        type="button"
        className="win-cap-btn win-cap-min"
        title={minLabel}
        aria-label={minLabel}
        onClick={() => emitWinAction('minimize')}
      >
        <svg viewBox="0 0 10 10" aria-hidden="true">
          <path d="M1 5h8" stroke="currentColor" strokeWidth="1" fill="none" />
        </svg>
      </button>
      <button
        type="button"
        className="win-cap-btn win-cap-max-btn"
        title={maxLabel}
        aria-label={maxLabel}
        onClick={() => emitWinAction('maximize')}
      >
        <svg className="win-cap-max" viewBox="0 0 10 10" aria-hidden="true">
          <rect x="1.5" y="1.5" width="7" height="7" stroke="currentColor" strokeWidth="1" fill="none" />
        </svg>
        <svg className="win-cap-restore" viewBox="0 0 10 10" aria-hidden="true">
          <path d="M3.5 1.5h5v5" stroke="currentColor" strokeWidth="1" fill="none" />
          <rect x="1.5" y="3.5" width="5" height="5" stroke="currentColor" strokeWidth="1" fill="none" />
        </svg>
      </button>
      <button
        type="button"
        className="win-cap-btn win-cap-close"
        title={closeLabel}
        aria-label={closeLabel}
        onClick={() => emitWinAction('close')}
      >
        <svg viewBox="0 0 10 10" aria-hidden="true">
          <path d="M1.5 1.5l7 7M8.5 1.5l-7 7" stroke="currentColor" strokeWidth="1" fill="none" />
        </svg>
      </button>
    </div>
  );
};
