import React, { useEffect, useState } from 'react';
import { isResolvedLang, resolveLang, translate } from '../lib/i18n';
import { installWinWindowShellBridge } from '../lib/winShell';
import type { ResolvedLang } from '../types';
import { WinWindowControls as WinWindowControlsCore } from './WinWindowControlsCore';

function readDocumentLang(): ResolvedLang {
  const raw = document.documentElement.lang;
  if (isResolvedLang(raw)) return raw;
  return resolveLang();
}

export const WinWindowControls: React.FC = () => {
  const [lang, setLang] = useState<ResolvedLang>(() =>
    typeof document !== 'undefined' ? readDocumentLang() : 'en',
  );

  useEffect(() => {
    const root = document.documentElement;
    const sync = () => setLang(readDocumentLang());
    sync();
    const obs = new MutationObserver(sync);
    obs.observe(root, { attributes: true, attributeFilter: ['lang'] });
    const uninstallShell = installWinWindowShellBridge();
    return () => {
      obs.disconnect();
      uninstallShell();
    };
  }, []);

  return (
    <header className="win-titlebar">
      <div className="win-titlebar-drag">
        <span className="win-titlebar-brand" aria-hidden="true">
          <svg className="win-titlebar-logo" width="13" height="13" viewBox="0 0 100 100" fill="none">
            <g transform="rotate(-8 50 50)">
              <path
                d="M85.73 56.25Q85.43 83.23 56.79 83.63L42.47 83.83Q13.82 84.23 14.47 57.25L14.79 43.76Q15.44 16.77 43.73 16.37L57.88 16.17Q86.18 15.77 85.88 42.75Z"
                fill="currentColor"
              />
            </g>
          </svg>
          <span className="win-titlebar-name">Pebble</span>
        </span>
      </div>
      <WinWindowControlsCore
        labels={{
          groupLabel: translate(lang, 'winControls'),
          minimize: translate(lang, 'winMinimize'),
          maximize: translate(lang, 'winMaximize'),
          restore: translate(lang, 'winRestore'),
          close: translate(lang, 'close'),
        }}
      />
    </header>
  );
};
