import React, { useState } from 'react';
import type { ResolvedLang, SystemAlert } from '../types';
import { translate } from '../lib/i18n';

export interface SystemAlertsBannerProps {
  alerts: SystemAlert[];
  lang: ResolvedLang;
  onOpenAlert?: (alert: SystemAlert) => void;
  onDismissAlert?: (alert: SystemAlert) => void;
}

function metaString(meta: Record<string, unknown> | undefined, key: string): string {
  const v = meta?.[key];
  return typeof v === 'string' ? v.trim() : '';
}

function metaNumber(meta: Record<string, unknown> | undefined, key: string): number {
  const v = meta?.[key];
  return typeof v === 'number' && Number.isFinite(v) ? v : 0;
}

function metaStringList(meta: Record<string, unknown> | undefined, key: string): string[] {
  const v = meta?.[key];
  if (!Array.isArray(v)) return [];
  return v.filter((x): x is string => typeof x === 'string' && x.trim().length > 0).map((x) => x.trim());
}

export function formatSystemAlertMessage(
  alert: SystemAlert,
  t: (k: string, vars?: Record<string, string | number>) => string,
): string {
  const meta = alert.meta;
  switch (alert.code) {
    case 'project_diverged': {
      const project = metaString(meta, 'projectName') || metaString(meta, 'projectId') || alert.title || '';
      const branches = metaStringList(meta, 'branches');
      return t('systemAlertProjectDiverged', {
        project,
        branches: branches.slice(0, 3).join(', ') || 'main',
      });
    }
    case 'project_sync_failed': {
      const project = metaString(meta, 'projectName') || metaString(meta, 'projectId') || alert.title || '';
      const n = metaNumber(meta, 'failures') || alert.count || 3;
      return t('systemAlertProjectSyncFailed', { project, n });
    }
    case 'model_quota_warning': {
      const paused = metaNumber(meta, 'pausedTasks');
      if (paused > 0) {
        return t('systemAlertModelQuotaPaused', { n: paused });
      }
      const harness = metaString(meta, 'harnessId');
      const bucket = metaString(meta, 'bucketId');
      const label = [harness, bucket].filter(Boolean).join(' · ') || metaString(meta, 'accountKey') || 'Model';
      const pct = metaNumber(meta, 'remainingPercent');
      return t('systemAlertModelQuotaWarn', { label, pct });
    }
    case 'file_conflict': {
      const n = metaNumber(meta, 'count') || alert.count || 1;
      return t('systemAlertFileConflict', { n });
    }
    case 'vault_conflict': {
      const n = metaNumber(meta, 'count') || alert.count || 1;
      return t('systemAlertVaultConflict', { n });
    }
    case 'update_rollback': {
      const from = metaString(meta, 'fromVersion') || '?';
      const to = metaString(meta, 'toVersion') || '?';
      return t('systemAlertUpdateRollback', { from, to });
    }
    default:
      return alert.title || alert.message || alert.code;
  }
}

export function formatSystemAlertActionLabel(
  alert: SystemAlert,
  t: (k: string, vars?: Record<string, string | number>) => string,
): string {
  switch (alert.code) {
    case 'project_diverged':
    case 'project_sync_failed':
      return t('systemAlertActionProjects');
    case 'model_quota_warning':
      return t('systemAlertActionQuota');
    case 'file_conflict':
      return t('systemAlertActionConflicts');
    case 'vault_conflict':
      return t('systemAlertActionVault');
    case 'update_rollback':
      return t('systemAlertActionUpdates');
    default:
      return t('systemAlertActionResolve');
  }
}

const AlertIcon: React.FC<{ critical?: boolean }> = ({ critical }) => (
  <svg
    className={`to-banner-ico${critical ? ' sys-alert-ico-critical' : ''}`}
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
);

export const SystemAlertsBanner: React.FC<SystemAlertsBannerProps> = ({
  alerts,
  lang,
  onOpenAlert,
  onDismissAlert,
}) => {
  const [expanded, setExpanded] = useState(false);

  if (!alerts || alerts.length === 0) return null;
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const primary = alerts[0];
  const hasCritical = alerts.some((a) => a.severity === 'critical');

  if (alerts.length === 1) {
    const message = formatSystemAlertMessage(primary, t);
    const actionLabel = formatSystemAlertActionLabel(primary, t);
    return (
      <div
        className={`to-banner sys-alert-banner${hasCritical ? ' is-critical' : ''}`}
        role="status"
        aria-live="polite"
        data-testid="system-alerts-banner"
      >
        <div className="to-banner-row">
          <div className="to-banner-head">
            <AlertIcon critical={primary.severity === 'critical'} />
            <span className="to-banner-title">{message}</span>
          </div>
          <div className="to-banner-acts">
            {onOpenAlert ? (
              <button
                type="button"
                className="btn"
                data-testid={`system-alert-action-${primary.code}`}
                onClick={() => onOpenAlert(primary)}
              >
                {actionLabel}
              </button>
            ) : null}
            {primary.dismissible && onDismissAlert ? (
              <button
                type="button"
                className="btn ghost"
                data-testid={`system-alert-dismiss-${primary.code}`}
                onClick={() => onDismissAlert(primary)}
              >
                {t('systemAlertDismiss')}
              </button>
            ) : null}
          </div>
        </div>
      </div>
    );
  }

  const primaryMsg = formatSystemAlertMessage(primary, t);
  const remaining = alerts.length - 1;

  return (
    <div
      className={`to-banner sys-alert-banner${hasCritical ? ' is-critical' : ''}${expanded ? ' expanded' : ''}`}
      role="status"
      aria-live="polite"
      data-testid="system-alerts-banner"
    >
      <div className="to-banner-row">
        <button
          type="button"
          className="to-banner-trigger"
          aria-expanded={expanded}
          data-testid="system-alerts-expand"
          onClick={() => setExpanded((v) => !v)}
        >
          <AlertIcon critical={hasCritical} />
          <span className="to-banner-title">
            {expanded ? t('systemAlertBannerTitleMulti', { n: alerts.length }) : primaryMsg}
          </span>
          {!expanded ? (
            <span className={`sys-alert-badge${hasCritical ? ' is-critical' : ''}`}>+{remaining}</span>
          ) : null}
          <svg
            className={`to-banner-chev${expanded ? ' is-open' : ''}`}
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <path d="m6 9 6 6 6-6" />
          </svg>
        </button>
        {!expanded && onOpenAlert ? (
          <div className="to-banner-acts">
            <button
              type="button"
              className="btn"
              data-testid={`system-alert-action-${primary.code}`}
              onClick={() => onOpenAlert(primary)}
            >
              {formatSystemAlertActionLabel(primary, t)}
            </button>
          </div>
        ) : null}
      </div>

      {expanded ? (
        <div className="sys-alert-list" data-testid="system-alerts-list">
          {alerts.map((alert) => (
            <div key={alert.id} className="sys-alert-item" data-testid={`system-alert-item-${alert.code}`}>
              <div className="to-banner-head">
                <AlertIcon critical={alert.severity === 'critical'} />
                <span className="sys-alert-item-msg">{formatSystemAlertMessage(alert, t)}</span>
              </div>
              <div className="to-banner-acts">
                {onOpenAlert ? (
                  <button
                    type="button"
                    className="btn"
                    onClick={() => onOpenAlert(alert)}
                  >
                    {formatSystemAlertActionLabel(alert, t)}
                  </button>
                ) : null}
                {alert.dismissible && onDismissAlert ? (
                  <button
                    type="button"
                    className="btn ghost"
                    onClick={() => onDismissAlert(alert)}
                  >
                    {t('systemAlertDismiss')}
                  </button>
                ) : null}
              </div>
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
};
