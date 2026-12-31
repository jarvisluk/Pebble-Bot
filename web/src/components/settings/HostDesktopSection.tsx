import React, { useCallback, useEffect, useState } from 'react';
import type {
  DesktopPermissionItem,
  DesktopPermissionRequestResponse,
  DesktopPermissionsResponse,
  HostSettingsData,
  ResolvedLang,
} from '../../types';
import { APIError, api, patchHostSettings } from '../../lib/api';
import { translate } from '../../lib/i18n';

interface HostDesktopSectionProps {
  active: boolean;
  hostId: string;
  hostName: string;
  isSelf: boolean;
  readOnly: boolean;
  hostSettings: HostSettingsData | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onHostSettingsUpdated: (next: HostSettingsData) => void;
  onReloadGlobalSettings?: () => Promise<unknown>;
  onOpenDesktopTarget: (target: string) => void;
}

export const HostDesktopSection: React.FC<HostDesktopSectionProps> = ({
  active,
  hostId,
  hostName,
  isSelf,
  readOnly,
  hostSettings,
  lang,
  onToast,
  onHostSettingsUpdated,
  onReloadGlobalSettings,
  onOpenDesktopTarget,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const permText = (key: string, fallback: string) => {
    const val = t(key);
    return val === key ? fallback : val;
  };
  const target = `host:${hostId}`;
  const [deskPerms, setDeskPerms] = useState<DesktopPermissionItem[]>([]);
  const [deskPermsLoading, setDeskPermsLoading] = useState(false);
  const [permBusyId, setPermBusyId] = useState('');
  const [attemptedPerms, setAttemptedPerms] = useState<Record<string, boolean>>({});
  const [permPollUntil, setPermPollUntil] = useState(0);
  const [deskPermErr, setDeskPermErr] = useState('');

  const initialView = hostSettings?.desktop?.allowPeerView ?? true;
  const initialCtrl = hostSettings?.desktop?.allowPeerControl ?? true;
  const [allowPeerView, setAllowPeerView] = useState<boolean>(initialView);
  const [allowPeerControl, setAllowPeerControl] = useState<boolean>(initialCtrl);
  const [sharingBusy, setSharingBusy] = useState(false);

  useEffect(() => {
    setAllowPeerView(hostSettings?.desktop?.allowPeerView ?? true);
    setAllowPeerControl(hostSettings?.desktop?.allowPeerControl ?? true);
  }, [hostId, hostSettings]);

  const loadDesktopPermissions = useCallback(async () => {
    if (!hostId || readOnly) {
      setDeskPerms([]);
      return;
    }
    setDeskPermsLoading(true);
    setDeskPermErr('');
    try {
      const res = await api<DesktopPermissionsResponse>(
        `/api/desktop/permissions?target=${encodeURIComponent(target)}`,
      );
      setDeskPerms(res.items || []);
    } catch (e) {
      if (e instanceof APIError && e.code === 'peer_view_disabled') {
        setDeskPermErr(translate(lang, 'desktopPeerViewDisabled'));
      } else if (e instanceof APIError && e.code === 'peer_timeout') {
        setDeskPermErr(translate(lang, 'peer_timeout'));
      } else if (e instanceof Error && e.message !== 'unauthorized') {
        setDeskPermErr(e.message);
      }
      setDeskPerms([]);
    } finally {
      setDeskPermsLoading(false);
    }
  }, [hostId, lang, readOnly, target]);

  useEffect(() => {
    if (!active) return;
    void loadDesktopPermissions();
    const onFocus = () => {
      void loadDesktopPermissions();
    };
    window.addEventListener('focus', onFocus);
    return () => window.removeEventListener('focus', onFocus);
  }, [active, loadDesktopPermissions]);

  useEffect(() => {
    if (!active || permPollUntil <= Date.now()) return;
    const id = window.setInterval(() => {
      if (Date.now() >= permPollUntil) {
        window.clearInterval(id);
        return;
      }
      if (document.hidden) return;
      void loadDesktopPermissions();
    }, 1100);
    return () => window.clearInterval(id);
  }, [active, permPollUntil, loadDesktopPermissions]);

  const handleRequestPermission = async (item: DesktopPermissionItem, openSettings: boolean, reset = false) => {
    if (readOnly) return;
    setPermBusyId(item.id);
    setDeskPermErr('');
    setAttemptedPerms((prev) => ({ ...prev, [item.id]: true }));
    try {
      const res = await api<DesktopPermissionRequestResponse>('/api/desktop/permissions/request', {
        method: 'POST',
        body: { target, permission: item.id, openSettings, ...(reset ? { reset: true } : {}) },
      });
      if (res.items) setDeskPerms(res.items);
      if (reset) onToast(t('deskPermResetDone'));
      else if (res.openedSettings) onToast(t('deskPermOpened'));
      else if (res.prompted) onToast(t('deskPermPrompted'));
      setPermPollUntil(Date.now() + 45_000);
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setDeskPermErr(e.message);
    } finally {
      setPermBusyId('');
    }
  };

  const handleSharingToggle = async (field: 'allowPeerView' | 'allowPeerControl', nextVal: boolean) => {
    if (sharingBusy || readOnly) return;
    setSharingBusy(true);
    const prevView = allowPeerView;
    const prevCtrl = allowPeerControl;
    const nextView = field === 'allowPeerView' ? nextVal : nextVal ? true : allowPeerView;
    const nextCtrl = field === 'allowPeerControl' ? nextVal : !nextVal ? false : allowPeerControl;
    setAllowPeerView(nextView);
    setAllowPeerControl(nextCtrl);
    try {
      const patch =
        field === 'allowPeerView'
          ? { desktop: { allowPeerView: nextVal } }
          : { desktop: { allowPeerControl: nextVal } };
      const updated = await patchHostSettings(patch, hostId);
      onHostSettingsUpdated(updated);
      if (isSelf) void onReloadGlobalSettings?.();
      onToast(t('desktopSharingSaved'));
    } catch (e) {
      setAllowPeerView(prevView);
      setAllowPeerControl(prevCtrl);
      if (e instanceof Error && e.message !== 'unauthorized') {
        onToast(e.message);
      }
    } finally {
      setSharingBusy(false);
    }
  };

  return (
    <div className="set-stack">
      <section className="set-card" id="sDeskPermsBox">
        <div className="set-card-hd">
          <h2>{t('deskPermsTitle')}</h2>
          <div className="row-inline-sm row-wrap">
            <button
              type="button"
              id="sDeskPermsRefresh"
              className="mp"
              disabled={deskPermsLoading || readOnly}
              onClick={() => void loadDesktopPermissions()}
            >
              {deskPermsLoading ? t('loading') : t('refresh')}
            </button>
            <button
              type="button"
              id="sDeskOpenBtn"
              className="mp go"
              disabled={!hostId || readOnly}
              onClick={() => onOpenDesktopTarget(target)}
            >
              {t('openDesktop')}
            </button>
          </div>
        </div>
        <div id="sDeskPermsList" className="stack6">
          {deskPerms.map((perm) => {
            const isNotReq = perm.status === 'not_required' || perm.status === 'unsupported';
            const statusLabel =
              perm.status === 'granted'
                ? t('deskPermGranted')
                : perm.status === 'denied'
                  ? t('deskPermDenied')
                  : isNotReq
                    ? t('deskPermNotRequired')
                    : t('deskPermNotDetermined');
            const statusClass = perm.status === 'granted' ? ' ok' : perm.status === 'denied' ? ' bad' : ' mute';
            const isBusy = permBusyId === perm.id;
            const permName = permText(`deskPermName_${perm.id}`, perm.name);
            const permDesc = permText(`deskPermDesc_${perm.id}`, perm.description);
            const canReset =
              perm.status !== 'granted' &&
              !isNotReq &&
              perm.id !== 'full_disk_access' &&
              Boolean(attemptedPerms[perm.id]);
            return (
              <div key={perm.id} className="node-row desk-perm-row">
                <div className="desk-perm-info">
                  <div className="desk-perm-head">
                    <span className="nm">{permName}</span>
                    <span className={`st-ind${statusClass}`}>
                      <span className="st-dot" />
                      {statusLabel}
                    </span>
                  </div>
                  {perm.status !== 'granted' && !isNotReq && <div className="meta">{permDesc}</div>}
                  {canReset && <div className="unbox-perm-reset-hint">{t('deskPermResetHint')}</div>}
                </div>
                <div className="desk-perm-acts">
                  {perm.canPrompt && perm.status !== 'granted' && !isNotReq && (
                    <button
                      type="button"
                      className="mp go"
                      disabled={isBusy || readOnly}
                      onClick={() => void handleRequestPermission(perm, false)}
                    >
                      {t('deskPermRequest')}
                    </button>
                  )}
                  {perm.canOpenSettings && !isNotReq && (
                    <button
                      type="button"
                      className="mp"
                      disabled={isBusy || readOnly}
                      onClick={() => void handleRequestPermission(perm, true)}
                    >
                      {t('deskPermOpenSettings')}
                    </button>
                  )}
                  {canReset && (
                    <button
                      type="button"
                      className="mp"
                      disabled={isBusy || readOnly}
                      onClick={() => void handleRequestPermission(perm, false, true)}
                    >
                      {t('deskPermResetRetry')}
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
        {deskPermErr && <div className="msg-err">{deskPermErr}</div>}
      </section>

      <section className="set-card" id="sDeskSharingBox">
        <div className="set-card-hd">
          <h2>{t('desktopSharingTitle')}</h2>
          <span className="st-txt">{hostName}</span>
        </div>
        <div className="set-card-rows">
          <div className="set-row">
            <div className="set-row-main">
              <div className="set-row-lbl">{t('desktopAllowPeerView')}</div>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                role="switch"
                aria-checked={allowPeerView}
                aria-label={t('desktopAllowPeerView')}
                className={`sw${allowPeerView ? ' on' : ''}`}
                disabled={sharingBusy || readOnly}
                onClick={() => void handleSharingToggle('allowPeerView', !allowPeerView)}
              />
            </div>
          </div>
          <div className="set-row">
            <div className="set-row-main">
              <div className="set-row-lbl">{t('desktopAllowPeerControl')}</div>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                role="switch"
                aria-checked={allowPeerControl}
                aria-label={t('desktopAllowPeerControl')}
                className={`sw${allowPeerControl ? ' on' : ''}`}
                disabled={sharingBusy || readOnly}
                onClick={() => void handleSharingToggle('allowPeerControl', !allowPeerControl)}
              />
            </div>
          </div>
        </div>
      </section>
    </div>
  );
};
