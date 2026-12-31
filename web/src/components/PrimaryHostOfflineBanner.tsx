import React from 'react';
import type { PrimaryHostOfflineAlert, ResolvedLang } from '../types';
import { translate } from '../lib/i18n';

export interface PrimaryHostOfflineBannerProps {
  alerts: PrimaryHostOfflineAlert[];
  lang: ResolvedLang;
  onOpenDevices?: () => void;
}

/**
 * Subtle topbar banner shown only when an always-on primary host has been
 * unreachable for >2 minutes. Automatically disappears when the host returns.
 */
export const PrimaryHostOfflineBanner: React.FC<PrimaryHostOfflineBannerProps> = ({
  alerts,
  lang,
  onOpenDevices,
}) => {
  if (!alerts || alerts.length === 0) return null;
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const hostNames = alerts.map((a) => (a.hostName || a.hostId).trim()).filter(Boolean);
  const message =
    alerts.length === 1
      ? t('primaryHostOfflineBannerSingle', { host: hostNames[0] || alerts[0].hostId })
      : t('primaryHostOfflineBannerMulti', {
          hosts: hostNames.slice(0, 2).join(', '),
          n: alerts.length,
        });

  return (
    <div
      className="to-banner ph-offline-banner"
      role="status"
      aria-live="polite"
      data-testid="primary-host-offline-banner"
    >
      <div className="to-banner-row">
        <div className="to-banner-head">
          <svg
            className="to-banner-ico"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
            <line x1="12" y1="9" x2="12" y2="13" />
            <line x1="12" y1="17" x2="12.01" y2="17" />
          </svg>
          <span className="to-banner-title">{message}</span>
        </div>
        {onOpenDevices ? (
          <div className="to-banner-acts">
            <button type="button" className="btn" onClick={onOpenDevices}>
              {t('primaryHostOfflineBannerAction')}
            </button>
          </div>
        ) : null}
      </div>
    </div>
  );
};
