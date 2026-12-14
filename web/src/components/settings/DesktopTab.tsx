import React, { useCallback, useEffect, useState } from 'react';
import type {
  DesktopPermissionItem,
  DesktopPermissionRequestResponse,
  DesktopPermissionsResponse,
  DesktopTarget,
  ResolvedLang,
  SettingsData,
} from '../../types';
import { APIError, api, updateDesktopSharing } from '../../lib/api';
import { harnessSelectionLabel, installedHarnesses as getInstalledHarnesses } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { ModelPickerField } from '../ModelPickerField';

import { isSelfControlDesktopTarget } from '../desktop/desktopV2Protocol';

interface DesktopTabProps {
  active: boolean;
  settings: SettingsData | null;
  selfHostId?: string;
  clientSameHost?: boolean;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
  onPreloadAllModels: (list: SettingsData['harnesses'] | undefined, force?: boolean) => void;
  onOpenDesktopTarget: (target: string) => void;
  onDirtyChange: (dirty: boolean) => void;
  saveRef: React.MutableRefObject<(() => Promise<boolean>) | null>;
  resetRef: React.MutableRefObject<(() => void) | null>;
}

export const DesktopTab: React.FC<DesktopTabProps> = ({
  active,
  settings,
  selfHostId,
  clientSameHost,
  models,
  modelNames = {},
  lang,
  onToast,
  onSettingsUpdated,
  onLoadModels,
  onPreloadAllModels,
  onOpenDesktopTarget,
  onDirtyChange,
  saveRef,
  resetRef,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const permText = (key: string, fallback: string) => {
    const val = t(key);
    return val === key ? fallback : val;
  };

  const [permTarget, setPermTarget] = useState('local');
  const [permTargets, setPermTargets] = useState<DesktopTarget[]>([]);
  const [deskPerms, setDeskPerms] = useState<DesktopPermissionItem[]>([]);
  const [deskPermsLoading, setDeskPermsLoading] = useState(false);
  const [permBusyId, setPermBusyId] = useState('');
  const [attemptedPerms, setAttemptedPerms] = useState<Record<string, boolean>>({});
  const [permPollUntil, setPermPollUntil] = useState(0);
  const [deskPermErr, setDeskPermErr] = useState('');

  const [localDeskEngine, setLocalDeskEngine] = useState('');
  const [localDeskSupported, setLocalDeskSupported] = useState(false);
  const [targetSharing, setTargetSharing] = useState<{
    isSelf: boolean;
    allowPeerView: boolean;
    allowPeerControl: boolean;
    backend?: string;
    supported?: boolean;
  }>({
    isSelf: true,
    allowPeerView: settings?.desktop?.allowPeerView ?? true,
    allowPeerControl: settings?.desktop?.allowPeerControl ?? true,
  });
  const [sharingBusy, setSharingBusy] = useState(false);

  const baseHarness = settings?.desktopHarness || '';
  const baseModel = (settings?.desktopModel || '').trim();
  const [deskHarness, setDeskHarness] = useState(baseHarness);
  const [deskModel, setDeskModel] = useState(baseModel);
  const [deskTouched, setDeskTouched] = useState(false);
  const [deskSaving, setDeskSaving] = useState(false);
  const [deskErr, setDeskErr] = useState('');

  const isDirty = Boolean(
    settings &&
      deskTouched &&
      (deskHarness !== baseHarness || deskModel.trim() !== baseModel)
  );

  useEffect(() => {
    if (!deskTouched) {
      setDeskHarness(baseHarness);
      setDeskModel(baseModel);
    }
  }, [baseHarness, baseModel, deskTouched]);

  useEffect(() => {
    onDirtyChange(isDirty);
  }, [isDirty, onDirtyChange]);

  useEffect(() => () => onDirtyChange(false), [onDirtyChange]);

  const resetWorker = useCallback(() => {
    setDeskTouched(false);
    setDeskHarness(baseHarness);
    setDeskModel(baseModel);
    setDeskErr('');
  }, [baseHarness, baseModel]);

  const saveWorker = useCallback(async (): Promise<boolean> => {
    setDeskSaving(true);
    setDeskErr('');
    try {
      const next = await api<SettingsData>('/api/settings', {
        method: 'PUT',
        body: { desktopHarness: deskHarness, desktopModel: deskModel.trim() },
      });
      onSettingsUpdated(next);
      setDeskTouched(false);
      onToast(translate(lang, 'deskWorkerSaved'));
      return true;
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setDeskErr(e.message);
        onToast(e.message);
      }
      return false;
    } finally {
      setDeskSaving(false);
    }
  }, [deskHarness, deskModel, lang, onSettingsUpdated, onToast]);

  useEffect(() => {
    saveRef.current = saveWorker;
    resetRef.current = resetWorker;
    return () => {
      saveRef.current = null;
      resetRef.current = null;
    };
  }, [saveRef, resetRef, saveWorker, resetWorker]);

  const loadTargetState = useCallback(
    async (targetId = permTarget) => {
      const target = targetId || 'local';
      try {
        const st = await api<{
          isSelf?: boolean;
          allowPeerView?: boolean;
          allowPeerControl?: boolean;
          status?: { supported?: boolean; backend?: string };
        }>(`/api/desktop/state?target=${encodeURIComponent(target)}`);
        const isSelf = st.isSelf ?? target === 'local';
        const allowView = st.allowPeerView ?? true;
        const allowCtrl = st.allowPeerControl ?? allowView;
        setTargetSharing({
          isSelf,
          allowPeerView: allowView,
          allowPeerControl: allowCtrl,
          backend: st.status?.backend,
          supported: st.status?.supported,
        });
        if (target === 'local') {
          setLocalDeskEngine(
            st.status?.backend || (st.status?.supported ? 'QUIC / H.265·H.264' : translate(lang, 'unavailable'))
          );
          setLocalDeskSupported(Boolean(st.status?.supported));
        }
      } catch (e) {
        if (target === 'local') {
          setLocalDeskEngine(translate(lang, 'unavailable'));
          setLocalDeskSupported(false);
        } else if (e instanceof APIError && e.code === 'peer_view_disabled') {
          setTargetSharing({
            isSelf: false,
            allowPeerView: false,
            allowPeerControl: false,
          });
        }
      }
    },
    [lang, permTarget]
  );

  const loadDesktopPermissions = useCallback(async (targetId = permTarget) => {
    setDeskPermsLoading(true);
    setDeskPermErr('');
    try {
      const res = await api<DesktopPermissionsResponse>(
        `/api/desktop/permissions?target=${encodeURIComponent(targetId || 'local')}`
      );
      setDeskPerms(res.items || []);
    } catch (e) {
      if (e instanceof APIError && e.code === 'peer_view_disabled') {
        setDeskPermErr(translate(lang, 'desktopPeerViewDisabled'));
      } else if (e instanceof Error && e.message !== 'unauthorized') {
        setDeskPermErr(e.message);
      }
      setDeskPerms([]);
    } finally {
      setDeskPermsLoading(false);
    }
  }, [lang, permTarget]);

  const refreshDesktopTab = useCallback(() => {
    setDeskPermErr('');
    api<{ targets?: DesktopTarget[] }>('/api/desktop/targets')
      .then((d) => setPermTargets(d.targets || []))
      .catch(() => setPermTargets([]));
    void loadTargetState(permTarget);
    if (permTarget !== 'local') {
      void loadTargetState('local');
    }
    void loadDesktopPermissions(permTarget);
  }, [loadDesktopPermissions, loadTargetState, permTarget]);

  useEffect(() => {
    if (!active) return;
    refreshDesktopTab();
    const onFocus = () => {
      void loadDesktopPermissions(permTarget);
    };
    window.addEventListener('focus', onFocus);
    return () => window.removeEventListener('focus', onFocus);
  }, [active, permTarget, loadDesktopPermissions, refreshDesktopTab]);

  useEffect(() => {
    if (!active || permPollUntil <= Date.now()) return;
    const id = window.setInterval(() => {
      if (Date.now() >= permPollUntil) {
        window.clearInterval(id);
        return;
      }
      void loadDesktopPermissions(permTarget);
    }, 1100);
    return () => window.clearInterval(id);
  }, [active, permPollUntil, permTarget, loadDesktopPermissions]);

  const handleRequestPermission = async (item: DesktopPermissionItem, openSettings: boolean, reset = false) => {
    setPermBusyId(item.id);
    setDeskPermErr('');
    setAttemptedPerms((prev) => ({ ...prev, [item.id]: true }));
    try {
      const res = await api<DesktopPermissionRequestResponse>('/api/desktop/permissions/request', {
        method: 'POST',
        body: { target: permTarget, permission: item.id, openSettings, ...(reset ? { reset: true } : {}) },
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
    if (sharingBusy) return;
    setSharingBusy(true);
    const prev = targetSharing;
    const optimistic = {
      ...targetSharing,
      allowPeerView: field === 'allowPeerView' ? nextVal : nextVal ? true : targetSharing.allowPeerView,
      allowPeerControl: field === 'allowPeerControl' ? nextVal : !nextVal ? false : targetSharing.allowPeerControl,
    };
    setTargetSharing(optimistic);
    try {
      const updated = await updateDesktopSharing(
        field === 'allowPeerView'
          ? { allowPeerView: nextVal }
          : { allowPeerControl: nextVal }
      );
      onSettingsUpdated(updated);
      if (updated.desktop) {
        setTargetSharing((cur) => ({
          ...cur,
          allowPeerView: updated.desktop!.allowPeerView,
          allowPeerControl: updated.desktop!.allowPeerControl,
        }));
      }
      onToast(t('desktopSharingSaved'));
    } catch (e) {
      setTargetSharing(prev);
      if (e instanceof Error && e.message !== 'unauthorized') {
        onToast(e.message);
      }
    } finally {
      setSharingBusy(false);
    }
  };

  const nonVirtualTargets = permTargets.filter((tr) => !tr.virtual);
  const selectedTargetObj = nonVirtualTargets.find((tr) => tr.id === permTarget);
  const targetLabel = (tr: DesktopTarget) => {
    const n = (tr.name || '').trim();
    const base =
      n && n !== 'This Device' ? n : tr.id === 'local' ? t('localDesktopName') : tr.id;
    const isThisDevice = isSelfControlDesktopTarget(tr.id, {
      selfHostId,
      clientSameHost,
      targets: permTargets,
    });
    if (isThisDevice) {
      if (base === t('localDesktopName')) {
        return base;
      }
      return t('desktopDeviceThisDevice', { name: base });
    }
    return base;
  };
  const selectedIsSelf = selectedTargetObj?.isSelf ?? (permTarget === 'local' && targetSharing.isSelf);
  const allowPeerView = selectedIsSelf
    ? (settings?.desktop?.allowPeerView ?? targetSharing.allowPeerView)
    : (selectedTargetObj?.allowPeerView ?? targetSharing.allowPeerView);
  const allowPeerControl = selectedIsSelf
    ? (settings?.desktop?.allowPeerControl ?? targetSharing.allowPeerControl)
    : (selectedTargetObj?.allowPeerControl ?? targetSharing.allowPeerControl);
  const installed = getInstalledHarnesses(settings);

  return (
    <div id="sTabDesktop" className="tab-pane tab-anim">
      <section className="set-card" id="sDeskPermsBox">
        <div className="set-card-hd">
          <h2>{t('deskPermsTitle')}</h2>
          <div className="row-inline-sm row-wrap">
            <select
              id="sDeskPermTarget"
              aria-label={t('deskPermTarget')}
              value={permTarget}
              onChange={(e) => {
                const next = e.target.value;
                setPermTarget(next);
                void loadTargetState(next);
                void loadDesktopPermissions(next);
              }}
            >
              {nonVirtualTargets.length === 0 ? (
                <option value="local">{t('localDesktopName')}</option>
              ) : (
                nonVirtualTargets.map((tr) => (
                  <option key={tr.id} value={tr.id}>
                    {targetLabel(tr)}
                  </option>
                ))
              )}
            </select>
            <button
              type="button"
              id="sDeskPermsRefresh"
              className="mp"
              disabled={deskPermsLoading}
              onClick={() => {
                void loadTargetState(permTarget);
                void loadDesktopPermissions(permTarget);
              }}
            >
              {deskPermsLoading ? t('loading') : t('refresh')}
            </button>
            <button
              type="button"
              id="sDeskOpenBtn"
              className="mp go"
              onClick={() => onOpenDesktopTarget(permTarget || 'local')}
            >
              {t('openDesktop')}
            </button>
          </div>
        </div>
        <div id="sDeskPermsList" className="stack6">
          {deskPerms.map((perm) => {
            const statusLabel =
              perm.status === 'granted'
                ? t('deskPermGranted')
                : perm.status === 'denied'
                  ? t('deskPermDenied')
                  : perm.status === 'unsupported'
                    ? t('deskPermUnsupported')
                    : t('deskPermNotDetermined');
            const statusClass = perm.status === 'granted' ? ' ok' : perm.status === 'denied' ? ' bad' : ' mute';
            const isBusy = permBusyId === perm.id;
            const permName = permText(`deskPermName_${perm.id}`, perm.name);
            const permDesc = permText(`deskPermDesc_${perm.id}`, perm.description);
            const canReset =
              perm.status !== 'granted' &&
              perm.status !== 'unsupported' &&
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
                  {perm.status !== 'granted' && <div className="meta">{permDesc}</div>}
                  {canReset && <div className="unbox-perm-reset-hint">{t('deskPermResetHint')}</div>}
                </div>
                <div className="desk-perm-acts">
                  {perm.canPrompt && perm.status !== 'granted' && (
                    <button
                      type="button"
                      className="mp go"
                      disabled={isBusy}
                      onClick={() => void handleRequestPermission(perm, false)}
                    >
                      {t('deskPermRequest')}
                    </button>
                  )}
                  {perm.canOpenSettings && (
                    <button
                      type="button"
                      className="mp"
                      disabled={isBusy}
                      onClick={() => void handleRequestPermission(perm, true)}
                    >
                      {t('deskPermOpenSettings')}
                    </button>
                  )}
                  {canReset && (
                    <button
                      type="button"
                      className="mp"
                      disabled={isBusy}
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
          {selectedTargetObj && (
            <span className="st-txt">{targetLabel(selectedTargetObj)}</span>
          )}
        </div>
        {selectedIsSelf ? (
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
                  disabled={sharingBusy}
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
                  disabled={sharingBusy}
                  onClick={() => void handleSharingToggle('allowPeerControl', !allowPeerControl)}
                />
              </div>
            </div>
          </div>
        ) : (
          <>
            <div className="set-kv-list">
              <div className="set-kv-row">
                <span>{t('desktopAllowPeerView')}</span>
                <span className={`st-txt${allowPeerView ? ' ok' : ''}`}>
                  {allowPeerView ? t('desktopSharingAllowed') : t('desktopSharingBlocked')}
                </span>
              </div>
              <div className="set-kv-row">
                <span>{t('desktopAllowPeerControl')}</span>
                <span className={`st-txt${allowPeerControl ? ' ok' : ''}`}>
                  {allowPeerControl ? t('desktopSharingAllowed') : t('desktopSharingBlocked')}
                </span>
              </div>
            </div>
            <p className="set-card-desc">{t('desktopSharingReadOnlyHint')}</p>
          </>
        )}
      </section>

      <section className="set-card" id="localDeskBox">
        <div className="set-card-hd">
          <h2>{t('localDesktopTitle')}</h2>
          <span id="localDeskEngine" className={`st-txt mono${localDeskSupported ? ' ok' : ''}`}>
            {localDeskEngine || t('checking')}
          </span>
        </div>
        <div className="fld">
          <label>
            {t('deskWorkerHarness')} <em>{t('rtOptional')}</em>
          </label>
          <select
            id="sDeskHarness"
            value={deskHarness}
            onChange={(e) => {
              const next = e.target.value;
              setDeskHarness(next);
              setDeskTouched(true);
              if (next) void onLoadModels(next);
            }}
          >
            <option value="">{t('deskWorkerFollowBot')}</option>
            {deskHarness && !installed.some((h) => h.id === deskHarness) && (
              <option value={deskHarness} disabled>
                {harnessSelectionLabel(deskHarness, settings, t('notInstalled'))}
              </option>
            )}
            {installed.map((h) => (
              <option key={h.id} value={h.id}>
                {h.label}
              </option>
            ))}
          </select>
        </div>
        <div className="fld">
          <label htmlFor="sDeskModel">
            {t('deskWorkerModel')} <em>{t('deskWorkerModelHint')}</em>
          </label>
          <ModelPickerField
            id="sDeskModel"
            title={t('deskWorkerModel')}
            value={deskModel}
            onChange={(nextVal) => {
              if (nextVal === deskModel) return;
              setDeskModel(nextVal);
              setDeskTouched(true);
            }}
            harness={deskHarness}
            harnesses={installed}
            defaultHarness={settings?.defaultHarness || installed[0]?.id || ''}
            models={models}
            modelNames={modelNames}
            lang={lang}
            placeholder={t('rtModelPh')}
            onLoadModels={onLoadModels}
            onFocus={() => {
              if (deskHarness) void onLoadModels(deskHarness);
              else onPreloadAllModels(settings?.harnesses);
            }}
          />
        </div>
        <div className="desk-worker-foot">
          <button
            type="button"
            id="sDeskWorkerSave"
            className="btn go set-save"
            disabled={!isDirty || deskSaving}
            onClick={() => void saveWorker()}
          >
            {deskSaving ? t('saving') : t('save')}
          </button>
        </div>
        {deskErr && <div className="msg-err">{deskErr}</div>}
      </section>
    </div>
  );
};
