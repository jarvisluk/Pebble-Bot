import React, { useEffect, useState } from 'react';
import type { DesktopPermissionItem } from '../../types';

interface StepPermissionsProps {
  t: (k: string, vars?: Record<string, string | number>) => string;
  permissions: DesktopPermissionItem[];
  translocated?: boolean;
  loading: boolean;
  busy: boolean;
  busyPermId: string;
  guidedActiveId?: string;
  attemptedIds?: Record<string, boolean>;
  onRefresh: (silent?: boolean) => Promise<void>;
  onStartGuided: () => Promise<void>;
  onStopGuided: () => void;
  onRequestItem: (item: DesktopPermissionItem, openSettings: boolean, reset?: boolean) => Promise<void>;
}

export const StepPermissions: React.FC<StepPermissionsProps> = ({
  t,
  permissions,
  translocated = false,
  loading,
  busy,
  busyPermId,
  guidedActiveId = '',
  attemptedIds = {},
  onRefresh,
  onStartGuided,
  onStopGuided,
  onRequestItem,
}) => {
  const [advancedOpen, setAdvancedOpen] = useState(false);

  useEffect(() => {
    const refreshIfVisible = () => {
      if (document.visibilityState === 'visible') {
        void onRefresh(true);
      }
    };
    window.addEventListener('focus', refreshIfVisible);
    document.addEventListener('visibilitychange', refreshIfVisible);
    return () => {
      window.removeEventListener('focus', refreshIfVisible);
      document.removeEventListener('visibilitychange', refreshIfVisible);
    };
  }, [onRefresh]);

  const permText = (key: string, fallback: string) => {
    const val = t(key);
    return val === key ? fallback : val;
  };

  const actionable = permissions.filter((p) => p.status !== 'unsupported');
  const remoteItems = actionable.filter((p) => p.id !== 'full_disk_access');
  const advancedItems = actionable.filter((p) => p.id === 'full_disk_access');

  const remoteGranted = remoteItems.filter((p) => p.status === 'granted').length;
  const allRemoteGranted = remoteItems.length > 0 && remoteGranted === remoteItems.length;
  const hasPendingRemote = remoteItems.some((p) => (p.canPrompt || p.canOpenSettings) && p.status !== 'granted');
  const guidedItem = guidedActiveId ? remoteItems.find((p) => p.id === guidedActiveId) : undefined;

  const renderPermissionRow = (perm: DesktopPermissionItem, isRemote: boolean) => {
    const granted = perm.status === 'granted';
    const isBusy = busy || busyPermId === perm.id || busyPermId === 'all';
    const permName = permText(`deskPermName_${perm.id}`, perm.name);
    const permDesc = permText(`deskPermDesc_${perm.id}`, perm.description);
    const capPurpose = isRemote ? permText(`ubPermCap_${perm.id}`, '') : '';
    const attempted = Boolean(attemptedIds[perm.id]);
    const canReset = isRemote && !granted && attempted;
    const isGuidedTarget = Boolean(guidedActiveId) && guidedActiveId === perm.id && !granted;
    const preferDirectSettings = attempted || perm.status === 'denied';

    return (
      <div key={perm.id} className={`unbox-perm-detail-row${granted ? ' ok' : ''}`}>
        <div className="unbox-perm-info">
          <div className="desk-perm-head">
            <span className="unbox-item-name">
              {permName}
              {capPurpose && <span className="unbox-perm-cap-purpose"> · {capPurpose}</span>}
            </span>
            <span className={`st-ind${granted ? ' ok' : isGuidedTarget ? ' warn' : ' mute'}`}>
              <span className="st-dot" aria-hidden="true" />
              {granted ? t('ubPermEnabled') : isGuidedTarget ? t('ubPermAutoDetecting') : t('ubPermNotEnabled')}
            </span>
          </div>
          {!granted && <div className="unbox-perm-desc">{permDesc}</div>}
          {canReset && <div className="unbox-perm-reset-hint">{t('deskPermResetHint')}</div>}
        </div>
        {!granted && (
          <div className="desk-perm-acts">
            {perm.canPrompt && !preferDirectSettings ? (
              <>
                <button
                  type="button"
                  className="mp go"
                  disabled={isBusy}
                  onClick={() => void onRequestItem(perm, false)}
                >
                  {t('ubPermEnableBtn')}
                </button>
                {perm.canOpenSettings && isRemote && (
                  <button
                    type="button"
                    className="mp"
                    disabled={isBusy}
                    onClick={() => void onRequestItem(perm, true)}
                  >
                    {t('deskPermOpenSettings')}
                  </button>
                )}
              </>
            ) : (
              <>
                {perm.canOpenSettings && (
                  <button
                    type="button"
                    className="mp go"
                    disabled={isBusy}
                    onClick={() => void onRequestItem(perm, true)}
                  >
                    {t('deskPermOpenSettings')}
                  </button>
                )}
                {perm.canPrompt && isRemote && (
                  <button
                    type="button"
                    className="mp"
                    disabled={isBusy}
                    onClick={() => void onRequestItem(perm, false)}
                  >
                    {t('deskPermRequest')}
                  </button>
                )}
              </>
            )}
            {canReset && (
              <button
                type="button"
                className="mp"
                disabled={isBusy}
                onClick={() => void onRequestItem(perm, false, true)}
              >
                {t('deskPermResetRetry')}
              </button>
            )}
          </div>
        )}
      </div>
    );
  };

  return (
    <div id="ubStepPerms" className="set-stack">
      <div className="note">
        <span className="set-card-desc">{t('ubPermNoNeedBanner')}</span>
      </div>

      {translocated && (
        <div className="note unbox-perm-warn">
          <strong>{t('ubPermTranslocatedTitle')}</strong>
          <span className="set-card-desc">{t('ubPermTranslocatedDesc')}</span>
        </div>
      )}

      {remoteItems.length > 0 && (
        <section className="unbox-perm-card">
          <div className="row-between row-wrap">
            <div className="row-inline row-wrap">
              <strong>{t('ubPermRemoteTitle')}</strong>
              <span className={`st-ind${allRemoteGranted ? ' ok' : ' mute'}`}>
                <span className="st-dot" aria-hidden="true" />
                {allRemoteGranted
                  ? t('ubPermRemoteAllReady')
                  : t('ubPermRemoteProgress', { granted: remoteGranted, total: remoteItems.length })}
              </span>
            </div>
            <div className="row-inline-sm">
              {!guidedItem && !allRemoteGranted && hasPendingRemote && (
                <button
                  type="button"
                  id="ubPermRequestAll"
                  className="mp go"
                  disabled={busy || Boolean(busyPermId)}
                  onClick={() => void onStartGuided()}
                >
                  {t('ubPermRemoteEnableBtn')}
                </button>
              )}
              <button
                type="button"
                id="ubPermRefresh"
                className="mp"
                disabled={loading || busy}
                onClick={() => void onRefresh(false)}
              >
                {loading ? t('loading') : t('refresh')}
              </button>
            </div>
          </div>

          <p className="unbox-perm-desc">{t('ubPermRemoteDesc')}</p>

          {guidedItem && (
            <div className="unbox-perm-guided-bar">
              <span className="unbox-perm-guided-txt">
                {t('ubPermGuidedActive', {
                  name: permText(`deskPermName_${guidedItem.id}`, guidedItem.name),
                })}
              </span>
              <button type="button" className="mp" onClick={onStopGuided}>
                {t('ubPermGuidedStop')}
              </button>
            </div>
          )}

          <div id="ubPermsList" className="unbox-perm-details">
            {remoteItems.map((perm) => renderPermissionRow(perm, true))}
          </div>
        </section>
      )}

      {advancedItems.length > 0 && (
        <section className="note unbox-fold">
          <div className="unbox-fold-hd">
            <div className="unbox-fold-info">
              <strong>{t('ubPermAdvTitle')}</strong>
              <span className="set-card-desc">{t('ubPermAdvHint')}</span>
            </div>
            <button
              type="button"
              id="ubPermAdvToggle"
              className="mp"
              onClick={() => setAdvancedOpen((v) => !v)}
            >
              {advancedOpen ? t('ubCollapseConfig') : t('ubExpandConfig')}
            </button>
          </div>
          {advancedOpen && (
            <div className="unbox-perm-details">
              {advancedItems.map((perm) => renderPermissionRow(perm, false))}
            </div>
          )}
        </section>
      )}
    </div>
  );
};
