import React, { useCallback } from 'react';
import type { IPv6DirectWarning, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';

interface IPv6DirectWarningsCardProps {
  warnings?: IPv6DirectWarning[] | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
}

export const IPv6DirectWarningsCard: React.FC<IPv6DirectWarningsCardProps> = ({ warnings, lang, onToast }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const copyFix = useCallback(async (cmd: string) => {
    try {
      await navigator.clipboard.writeText(cmd);
      onToast(t('meshIpv6FixCopied'));
    } catch {
      onToast(t('copyFailed'));
    }
  }, [onToast, t]);

  if (!warnings || warnings.length === 0) return null;

  return (
    <section className="set-card" id="meshIpv6WarningsCard">
      <div className="set-card-hd">
        <h2>{t('meshIpv6HintsTitle')}</h2>
      </div>
      <p className="set-card-desc">{t('meshIpv6HintsSub')}</p>
      <div className="stack6">
        {warnings.map((w) => {
          const isWarn = (w.severity || 'warn') !== 'info';
          const fix = (w.fixCommand || '').trim();
          return (
            <div key={`${w.code}|${w.summary}`} className="ipv6-warn-item">
              <div className="ipv6-warn-hd">
                <span className={`mp${isWarn ? ' bad' : ' ok'}`}>
                  {t(isWarn ? 'meshIpv6SeverityWarn' : 'meshIpv6SeverityInfo')}
                </span>
                <span className="ipv6-warn-sum">{w.summary}</span>
              </div>
              {w.detail && <div className="set-card-desc">{w.detail}</div>}
              {fix && (
                <div className="ipv6-fix-wrap">
                  <pre className="ipv6-fix-cmd">{fix}</pre>
                  <div className="row-end">
                    <button type="button" className="mp" onClick={() => void copyFix(fix)}>
                      {t('meshIpv6CopyFix')}
                    </button>
                  </div>
                </div>
              )}
            </div>
          );
        })}
      </div>
    </section>
  );
};
