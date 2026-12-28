import React, { useEffect, useId, useMemo, useState } from 'react';
import type { ResolvedLang, RoutineTimezoneSummary, RoutineTimezoneSyncMode } from '../types';
import { translate } from '../lib/i18n';
import {
  computeRoutineTimezoneImpact,
  detectDeviceUtcOffsetSec,
  shouldPromptTravelTimezone,
} from '../lib/timezone';

export interface TravelTimezoneConfirmOptions {
  migrateFromTimezone: string;
  syncPinnedRoutines: RoutineTimezoneSyncMode;
  pinnedCount: number;
}

export interface TravelTimezoneBannerProps {
  defaultTimezone?: string | null;
  detectedTimezone?: string | null;
  deviceUtcOffsetSec?: number;
  routineTimezones?: RoutineTimezoneSummary | null;
  dismissedPairs?: ReadonlySet<string> | null;
  lang: ResolvedLang;
  saving?: boolean;
  compactMargin?: boolean;
  onConfirm: (nextTimezone: string, opts: TravelTimezoneConfirmOptions) => void;
  onDismiss: (from: string, to: string) => void;
}

/**
 * Manual-confirmation-only travel timezone banner wired to Settings.defaultTimezone.
 * Shows affected routine counts and lets users optionally convert pinned routines to inherit default.
 */
export const TravelTimezoneBanner: React.FC<TravelTimezoneBannerProps> = ({
  defaultTimezone,
  detectedTimezone,
  deviceUtcOffsetSec,
  routineTimezones,
  dismissedPairs,
  lang,
  saving = false,
  compactMargin = false,
  onConfirm,
  onDismiss,
}) => {
  const checkId = useId();
  const change = shouldPromptTravelTimezone(defaultTimezone, detectedTimezone, dismissedPairs);
  const [syncPinned, setSyncPinned] = useState(false);

  const pairKey = change ? `${change.from}->${change.to}` : '';
  useEffect(() => {
    setSyncPinned(false);
  }, [pairKey]);

  const offsetSec = typeof deviceUtcOffsetSec === 'number' ? deviceUtcOffsetSec : detectDeviceUtcOffsetSec();
  const impact = useMemo(
    () =>
      change
        ? computeRoutineTimezoneImpact(routineTimezones, change.from, change.to, offsetSec)
        : { inheritCount: 0, pinnedFromCount: 0 },
    [change, routineTimezones, offsetSec],
  );

  if (!change) return null;
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const impactLine =
    impact.inheritCount > 0 && impact.pinnedFromCount > 0
      ? t('tzTravelImpactBoth', { inherit: impact.inheritCount, pinned: impact.pinnedFromCount, from: change.from })
      : impact.inheritCount > 0
        ? t('tzTravelImpactInherit', { n: impact.inheritCount })
        : impact.pinnedFromCount > 0
          ? t('tzTravelImpactPinned', { n: impact.pinnedFromCount, from: change.from })
          : '';

  const confirmLabel =
    syncPinned && impact.pinnedFromCount > 0
      ? t('tzTravelConfirmActionAndSync', { n: impact.pinnedFromCount })
      : t('tzTravelConfirmAction', { to: change.to });

  return (
    <div
      className={`to-banner tz-banner${compactMargin ? ' tz-banner-inline' : ''}`}
      role="status"
      data-testid="travel-timezone-banner"
    >
      <div className="tz-banner-top">
        <div className="tz-banner-copy">
          <div className="tz-banner-hd">
            <svg
              className="tz-banner-ico"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <circle cx="12" cy="12" r="9" />
              <path d="M3.6 9h16.8M3.6 15h16.8M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18" />
            </svg>
            <span className="tz-banner-title">{t('tzTravelConfirmTitle')}</span>
          </div>
          <p className="tz-banner-body">{t('tzTravelConfirmBody', { from: change.from, to: change.to })}</p>
          {impactLine && <p className="tz-banner-impact">{impactLine}</p>}
        </div>
        <div className="to-banner-acts tz-banner-acts">
          <button
            type="button"
            className="btn ghost"
            disabled={saving}
            onClick={() => onDismiss(change.from, change.to)}
          >
            {t('tzTravelKeepCurrent', { from: change.from })}
          </button>
          <button
            type="button"
            className="btn go"
            disabled={saving}
            onClick={() =>
              onConfirm(change.to, {
                migrateFromTimezone: change.from,
                syncPinnedRoutines: syncPinned && impact.pinnedFromCount > 0 ? 'inherit' : 'none',
                pinnedCount: impact.pinnedFromCount,
              })
            }
          >
            {confirmLabel}
          </button>
        </div>
      </div>
      {impact.pinnedFromCount > 0 && (
        <label htmlFor={checkId} className="tz-banner-check">
          <input
            id={checkId}
            type="checkbox"
            checked={syncPinned}
            disabled={saving}
            onChange={(e) => setSyncPinned(e.target.checked)}
          />
          <span>{t('tzTravelSyncPinnedToggle', { n: impact.pinnedFromCount, from: change.from })}</span>
        </label>
      )}
    </div>
  );
};
