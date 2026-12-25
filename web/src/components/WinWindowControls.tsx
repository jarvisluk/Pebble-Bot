import React, { useEffect, useState } from 'react';
import { isResolvedLang, resolveLang, translate } from '../lib/i18n';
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
    return () => obs.disconnect();
  }, []);

  return (
    <WinWindowControlsCore
      labels={{
        minimize: translate(lang, 'winMinimize'),
        maximize: translate(lang, 'winMaximize'),
        restore: translate(lang, 'winRestore'),
        close: translate(lang, 'close'),
      }}
    />
  );
};
