import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  IntranetForwardView,
  IntranetServiceItem,
  MeshPeerView,
  ResolvedLang,
  SettingsData,
} from '../../types';
import {
  deleteIntranetForward,
  fetchIntranetServices,
  updateIntranetSettings,
  upsertIntranetForward,
} from '../../lib/api';
import { translate } from '../../lib/i18n';

interface IntranetForwardsCardProps {
  active: boolean;
  peers: MeshPeerView[];
  settings?: SettingsData | null;
  clientSameHost?: boolean;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onSettingsUpdated?: (s: SettingsData) => void;
}

export const IntranetForwardsCard: React.FC<IntranetForwardsCardProps> = ({
  active,
  peers,
  settings,
  clientSameHost,
  lang,
  onToast,
  onSettingsUpdated,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const [allowPeerAccess, setAllowPeerAccess] = useState<boolean>(
    settings?.intranet?.allowPeerAccess ?? true
  );
  const [services, setServices] = useState<IntranetServiceItem[]>([]);
  const [forwards, setForwards] = useState<IntranetForwardView[]>([]);
  const [selfHostId, setSelfHostId] = useState<string>('');
  const [selfDeviceName, setSelfDeviceName] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);

  const [targetIn, setTargetIn] = useState<string>('');
  const [remotePortIn, setRemotePortIn] = useState<string>('');
  const [localPortIn, setLocalPortIn] = useState<string>('');
  const [localPortTouched, setLocalPortTouched] = useState(false);
  const [nameIn, setNameIn] = useState<string>('');
  const [formErr, setFormErr] = useState<string>('');

  useEffect(() => {
    if (settings?.intranet?.allowPeerAccess !== undefined) {
      setAllowPeerAccess(settings.intranet.allowPeerAccess);
    }
  }, [settings?.intranet?.allowPeerAccess]);

  const refresh = useCallback(async (force = false) => {
    setLoading(true);
    try {
      const res = await fetchIntranetServices(force);
      setAllowPeerAccess(res.allowPeerAccess);
      setServices(res.services || []);
      setForwards(res.forwards || []);
      setSelfHostId(res.selfHostId || '');
      setSelfDeviceName(res.selfDeviceName || '');
    } catch {
      // ignore
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!active) return;
    void refresh(false);
  }, [active, refresh]);

  const deviceOptions = useMemo(() => {
    const out: Array<{ target: string; label: string; isSelf: boolean }> = [];
    const seen = new Set<string>();
    for (const p of peers) {
      if (p.scheduleMode === 'client_only') continue;
      const target = `host:${p.id}`;
      if (seen.has(target)) continue;
      seen.add(target);
      out.push({
        target,
        label: p.name || p.id,
        isSelf: p.isSelf,
      });
    }
    for (const svc of services) {
      if (seen.has(svc.target)) continue;
      seen.add(svc.target);
      out.push({
        target: svc.target,
        label: svc.deviceName || svc.target,
        isSelf: svc.isSelf,
      });
    }
    if (out.length === 0 && selfHostId) {
      out.push({
        target: `host:${selfHostId}`,
        label: selfDeviceName || selfHostId,
        isSelf: true,
      });
    }
    // Prefer remote devices first for local port forwarding
    out.sort((a, b) => Number(a.isSelf) - Number(b.isSelf));
    return out;
  }, [peers, services, selfHostId, selfDeviceName]);

  useEffect(() => {
    if (!targetIn && deviceOptions.length > 0) {
      setTargetIn(deviceOptions[0].target);
    }
  }, [targetIn, deviceOptions]);

  const remoteServices = useMemo(
    () => services.filter((s) => !s.isSelf),
    [services]
  );

  const handleToggleAllowAccess = async () => {
    if (busy) return;
    const nextVal = !allowPeerAccess;
    setAllowPeerAccess(nextVal);
    setBusy(true);
    try {
      const updated = await updateIntranetSettings({ allowPeerAccess: nextVal });
      onSettingsUpdated?.(updated);
      onToast(t('desktopSharingSaved'));
    } catch (e) {
      setAllowPeerAccess(!nextVal);
      if (e instanceof Error && e.message !== 'unauthorized') {
        onToast(e.message);
      }
    } finally {
      setBusy(false);
    }
  };

  const handleAddForward = async (e: React.FormEvent) => {
    e.preventDefault();
    const rp = Number(remotePortIn);
    const lp = Number(localPortIn || remotePortIn);
    if (!targetIn || !Number.isInteger(rp) || rp < 1 || rp > 65535 || !Number.isInteger(lp) || lp < 1 || lp > 65535) {
      return;
    }
    setBusy(true);
    setFormErr('');
    try {
      const res = await upsertIntranetForward({
        name: nameIn.trim() || undefined,
        target: targetIn,
        remotePort: rp,
        localPort: lp,
        enabled: true,
      });
      setForwards(res.forwards || []);
      setRemotePortIn('');
      setLocalPortIn('');
      setLocalPortTouched(false);
      setNameIn('');
      if (res.forward?.status === 'port_in_use') {
        setFormErr(t('intranetForwardStatusPortInUse', { port: lp }));
      } else {
        onToast(t('intranetForwardSaved'));
      }
    } catch (err) {
      setFormErr(err instanceof Error ? err.message : t('intranetForwardStatusError'));
    } finally {
      setBusy(false);
    }
  };

  const handleToggleForward = async (fwd: IntranetForwardView) => {
    if (busy) return;
    setBusy(true);
    try {
      const res = await upsertIntranetForward({
        id: fwd.id,
        name: fwd.name,
        target: fwd.target,
        remotePort: fwd.remotePort,
        localPort: fwd.localPort,
        enabled: !fwd.enabled,
      });
      setForwards(res.forwards || []);
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        onToast(err.message);
      }
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteForward = async (id: string) => {
    if (busy) return;
    setBusy(true);
    try {
      const res = await deleteIntranetForward(id);
      setForwards(res.forwards || []);
      onToast(t('intranetForwardDeleted'));
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        onToast(err.message);
      }
    } finally {
      setBusy(false);
    }
  };

  const renderForwardStatus = (fwd: IntranetForwardView) => {
    if (fwd.status === 'listening') {
      return (
        <span className="st-ind ok">
          <span className="st-dot" />
          {t('intranetForwardStatusListening')}
        </span>
      );
    }
    if (fwd.status === 'port_in_use') {
      return (
        <span className="st-ind bad">
          <span className="st-dot" />
          {t('intranetForwardStatusPortInUse', { port: fwd.localPort })}
        </span>
      );
    }
    if (fwd.status === 'disabled' || !fwd.enabled) {
      return <span className="st-txt">{t('intranetForwardStatusDisabled')}</span>;
    }
    return (
      <span className="st-ind bad">
        <span className="st-dot" />
        {fwd.error || t('intranetForwardStatusError')}
      </span>
    );
  };

  return (
    <section className="set-card" id="intranetForwardsCard">
      <div className="set-card-hd">
        <div>
          <h2>{t('intranetForwardsTitle')}</h2>
        </div>
        <button
          type="button"
          className="mp"
          disabled={loading}
          onClick={() => void refresh(true)}
        >
          {loading ? t('loading') : t('refresh')}
        </button>
      </div>

      <p className="set-card-desc">{t('intranetForwardsDesc')}</p>

      <div className="set-card-rows">
        <div className="set-row">
          <div className="set-row-main">
            <div className="set-row-lbl">{t('intranetAllowPeerAccess')}</div>
          </div>
          <div className="set-row-ctrl">
            <button
              type="button"
              role="switch"
              aria-checked={allowPeerAccess}
              aria-label={t('intranetAllowPeerAccess')}
              className={`sw${allowPeerAccess ? ' on' : ''}`}
              disabled={busy}
              onClick={() => void handleToggleAllowAccess()}
            />
          </div>
        </div>
      </div>

      {forwards.length > 0 && (
        <div className="intranet-fwd-list">
          {forwards.map((fwd) => (
            <div key={fwd.id} className="node-row intranet-fwd-row">
              <div className="desk-perm-info">
                <div className="desk-perm-head">
                  <span className="nm mono">
                    {fwd.deviceName || fwd.target.replace(/^host:/, '')} :{fwd.remotePort} → 127.0.0.1:{fwd.localPort}
                  </span>
                  {renderForwardStatus(fwd)}
                </div>
                {fwd.name && <div className="meta">{fwd.name}</div>}
              </div>
              <div className="desk-perm-acts">
                {clientSameHost && fwd.status === 'listening' && fwd.localUrl && (
                  <a
                    className="mp"
                    href={fwd.localUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    data-external-open="1"
                  >
                    {t('stageBrowserOpenExternal')}
                  </a>
                )}
                <button
                  type="button"
                  role="switch"
                  aria-checked={fwd.enabled}
                  aria-label={`${fwd.deviceName || fwd.target} :${fwd.remotePort}`}
                  className={`sw${fwd.enabled ? ' on' : ''}`}
                  disabled={busy}
                  onClick={() => void handleToggleForward(fwd)}
                />
                <button
                  type="button"
                  className="mp bad"
                  disabled={busy}
                  onClick={() => void handleDeleteForward(fwd.id)}
                >
                  {t('confirmDelete')}
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {remoteServices.length > 0 && (
        <div className="intranet-quick-picks">
          {remoteServices.map((svc) => (
            <button
              key={svc.id}
              type="button"
              className="mp"
              onClick={() => {
                setTargetIn(svc.target);
                setRemotePortIn(String(svc.port));
                if (!localPortTouched || !localPortIn) {
                  setLocalPortIn(String(svc.port));
                }
                if (svc.title && !nameIn) {
                  setNameIn(svc.title);
                }
              }}
            >
              + {svc.deviceName} :{svc.port}
              {svc.title ? ` · ${svc.title}` : ''}
            </button>
          ))}
        </div>
      )}

      <form className="cw-probe-form intranet-fwd-form" onSubmit={(e) => void handleAddForward(e)}>
        <div className="three">
          <div className="fld">
            <label htmlFor="netFwdTarget">{t('intranetForwardRemoteDevice')}</label>
            <select
              id="netFwdTarget"
              value={targetIn}
              onChange={(e) => setTargetIn(e.target.value)}
            >
              {deviceOptions.map((opt) => (
                <option key={opt.target} value={opt.target}>
                  {opt.label}
                </option>
              ))}
            </select>
          </div>
          <div className="fld">
            <label htmlFor="netFwdRemotePort">{t('intranetForwardRemotePort')}</label>
            <input
              id="netFwdRemotePort"
              type="number"
              className="mono"
              min={1}
              max={65535}
              required
              placeholder={t('stagePortInputPh')}
              value={remotePortIn}
              onChange={(e) => {
                const v = e.target.value;
                setRemotePortIn(v);
                if (!localPortTouched) {
                  setLocalPortIn(v);
                }
              }}
            />
          </div>
          <div className="fld">
            <label htmlFor="netFwdLocalPort">{t('intranetForwardLocalPort')}</label>
            <input
              id="netFwdLocalPort"
              type="number"
              className="mono"
              min={1}
              max={65535}
              required
              placeholder={t('stagePortInputPh')}
              value={localPortIn}
              onChange={(e) => {
                setLocalPortTouched(true);
                setLocalPortIn(e.target.value);
              }}
            />
          </div>
        </div>
        <div className="intranet-fwd-form-foot">
          <input
            id="netFwdName"
            type="text"
            aria-label={t('intranetForwardNamePh')}
            placeholder={t('intranetForwardNamePh')}
            value={nameIn}
            onChange={(e) => setNameIn(e.target.value)}
          />
          <button
            type="submit"
            className="btn go"
            disabled={busy || !targetIn || !remotePortIn}
          >
            {t('intranetForwardAdd')}
          </button>
        </div>
        {formErr && <div className="msg-err">{formErr}</div>}
      </form>
    </section>
  );
};
