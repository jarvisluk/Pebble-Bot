import React, { useState } from 'react';
import '../styles/features/unbox.css';
import type { ResolvedLang, UpdateStatus } from '../types';
import { translate } from '../lib/i18n';
import { formatUpgradePhaseText, isUpgradeApplying } from '../lib/workspaceAuth';
import { PebbleButton } from './PebblePrimitives';

interface UpgradeStatusBarProps {
  status?: UpdateStatus | null;
  lang: ResolvedLang;
  onRestartNow?: () => Promise<void>;
  onCancel?: () => Promise<void>;
}

const UpgradeInlineStatusCardInner: React.FC<UpgradeStatusBarProps> = ({
  status,
  lang,
  onRestartNow,
  onCancel,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [busyAction, setBusyAction] = useState<'restart' | 'cancel' | null>(null);
  const [err, setErr] = useState('');

  if (!status || !isUpgradeApplying(status)) return null;

  const isRestarting = status.state === 'restarting';
  const canControl = !isRestarting;
  const phaseText = formatUpgradePhaseText(status, t);
  const ver = (status.targetVersion || status.latest?.version || '').trim();
  const host = (status.hostName || '').trim();
  const eyebrow = [t('updateBarTitle'), host, ver ? (ver.startsWith('v') ? ver : `v${ver}`) : '']
    .filter(Boolean)
    .join(' · ');

  const runAction = async (kind: 'restart' | 'cancel', fn?: () => Promise<void>) => {
    if (!fn || busyAction) return;
    setBusyAction(kind);
    setErr('');
    try {
      await fn();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyAction(null);
    }
  };

  return (
    <div
      className="q-card upg-inline-card fresh"
      role="status"
      aria-live="polite"
      data-tier="L3"
      data-testid="upgrade.inline.status"
    >
      <div className="q-eyebrow upg-eyebrow">
        <span className={`upg-dot${isRestarting ? ' restarting' : ''}`} aria-hidden="true" />
        <span className="q-eyebrow-txt" title={eyebrow}>{eyebrow}</span>
      </div>
      <div className="upg-inline-main">
        <div className="upg-phase">{phaseText}</div>
        {status.state === 'draining' && (
          <div className="upg-hint">{t('updateBarDrainHint')}</div>
        )}
      </div>
      {err && <div className="msg-err">{err}</div>}
      {canControl && (onCancel || onRestartNow) && (
        <div className="q-acts apr-acts">
          {onCancel && (
            <PebbleButton
              disabled={busyAction !== null}
              onClick={() => void runAction('cancel', onCancel)}
            >
              {t('updateBarCancel')}
            </PebbleButton>
          )}
          {onRestartNow && (
            <PebbleButton
              variant="danger"
              disabled={busyAction !== null}
              onClick={() => void runAction('restart', onRestartNow)}
            >
              {t('updateBarRestartNow')}
            </PebbleButton>
          )}
        </div>
      )}
    </div>
  );
};

export const UpgradeInlineStatusCard = React.memo(UpgradeInlineStatusCardInner);

const GlobalUpgradeBannerInner: React.FC<UpgradeStatusBarProps> = ({
  status,
  lang,
  onRestartNow,
  onCancel,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [busyAction, setBusyAction] = useState<'restart' | 'cancel' | null>(null);

  if (!status || !isUpgradeApplying(status)) return null;

  const isRestarting = status.state === 'restarting';
  const canControl = !isRestarting;
  const phaseText = formatUpgradePhaseText(status, t);
  const ver = (status.targetVersion || status.latest?.version || '').trim();
  const host = (status.hostName || '').trim();
  const titleParts = [t('updateBarTitle'), host, ver ? (ver.startsWith('v') ? ver : `v${ver}`) : '']
    .filter(Boolean)
    .join(' · ');

  const runAction = async (kind: 'restart' | 'cancel', fn?: () => Promise<void>) => {
    if (!fn || busyAction) return;
    setBusyAction(kind);
    try {
      await fn();
    } finally {
      setBusyAction(null);
    }
  };

  return (
    <div
      className="upgrade-global-banner"
      role="status"
      aria-live="polite"
      data-testid="upgrade.global.banner"
    >
      <div className="upgrade-global-copy">
        <span className={`upg-dot${isRestarting ? ' restarting' : ''}`} aria-hidden="true" />
        <div className="upgrade-global-text">
          <strong className="upgrade-global-title">{titleParts}</strong>
          <span className="upgrade-global-desc">{phaseText}</span>
        </div>
      </div>
      {canControl && (onCancel || onRestartNow) && (
        <div className="upgrade-global-actions">
          {onCancel && (
            <button
              type="button"
              className="btn upgrade-global-btn"
              disabled={busyAction !== null}
              onClick={() => void runAction('cancel', onCancel)}
            >
              {t('updateBarCancel')}
            </button>
          )}
          {onRestartNow && (
            <button
              type="button"
              className="btn upgrade-global-btn bad"
              disabled={busyAction !== null}
              onClick={() => void runAction('restart', onRestartNow)}
            >
              {t('updateBarRestartNow')}
            </button>
          )}
        </div>
      )}
    </div>
  );
};

export const GlobalUpgradeBanner = React.memo(GlobalUpgradeBannerInner);
