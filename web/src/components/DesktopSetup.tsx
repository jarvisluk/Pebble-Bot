import React, { useCallback, useEffect, useRef, useState } from 'react';
import type { LANMeshGroup } from '../types';
import { resolveLang, translate } from '../lib/i18n';
import { applyThemePref, getThemePref } from '../lib/theme';
import { PEBBLE_COLOR } from '../lib/pebble';
import { BotAvatar } from './BotAvatar';
import { DragBar } from './DragBar';

interface PendingLANJoinState {
  id: string;
  status: string;
  sasCode: string;
  expiresAt?: string;
  inviterPeerId?: string;
  inviterName?: string;
  meshId?: string;
  targetLink?: string;
}

interface DesktopStateResponse {
  mode?: string;
  status?: string;
  statusState?: '' | 'starting' | 'error';
  statusError?: string;
  dataDir?: string;
  deviceName?: string;
  priorityTier?: string;
  legacyRemoteLink?: string;
  pendingLanJoin?: PendingLANJoinState | null;
}

interface LANDiscoveryResp {
  groups?: LANMeshGroup[];
}

export default function DesktopSetup() {
  const [lang] = useState(() => resolveLang());
  const t = useCallback(
    (key: string, vars?: Record<string, string | number>) => translate(lang, key, vars),
    [lang],
  );

  const [dataDir, setDataDir] = useState('');
  const [inviteLink, setInviteLink] = useState('');
  const [legacyRemoteLink, setLegacyRemoteLink] = useState('');
  const [pendingLanJoin, setPendingLanJoin] = useState<PendingLANJoinState | null>(null);
  const [lanGroups, setLanGroups] = useState<LANMeshGroup[]>([]);
  const [lanScanning, setLanScanning] = useState(false);
  const [statusState, setStatusState] = useState<'' | 'starting' | 'error'>('');
  const [statusError, setStatusError] = useState('');
  const [legacyStatus, setLegacyStatus] = useState('');
  const [busy, setBusy] = useState(false);

  const pollTimerRef = useRef<number | null>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    applyThemePref(getThemePref());
    document.documentElement.lang = lang;
    return () => {
      mountedRef.current = false;
      if (pollTimerRef.current !== null) window.clearTimeout(pollTimerRef.current);
    };
  }, [lang]);

  const refresh = useCallback(async (): Promise<boolean> => {
    const res = await fetch('/api/desktop');
    const s = (await res.json()) as DesktopStateResponse;
    if (!mountedRef.current) return false;
    setDataDir(s.dataDir || '');
    setLegacyRemoteLink(s.legacyRemoteLink || '');
    setPendingLanJoin(s.pendingLanJoin || null);
    const stState = s.statusState || '';
    setStatusState(stState);
    setStatusError(s.statusError || '');
    setLegacyStatus(stState ? '' : s.status || '');
    const isBusy = stState === 'starting';
    setBusy(isBusy);
    return isBusy || Boolean(s.pendingLanJoin);
  }, []);

  const schedulePoll = useCallback(() => {
    if (pollTimerRef.current !== null) window.clearTimeout(pollTimerRef.current);
    pollTimerRef.current = window.setTimeout(async () => {
      try {
        const keepPolling = await refresh();
        if (keepPolling && mountedRef.current) {
          schedulePoll();
        }
      } catch {
        if (mountedRef.current) setBusy(false);
      }
    }, 600);
  }, [refresh]);

  const scanLAN = useCallback(async () => {
    setLanScanning(true);
    try {
      const res = await fetch('/api/desktop/lan-peers?timeoutMs=1500');
      if (!res.ok) return;
      const data = (await res.json()) as LANDiscoveryResp;
      if (!mountedRef.current) return;
      setLanGroups(data.groups || []);
    } catch {
    } finally {
      if (mountedRef.current) setLanScanning(false);
    }
  }, []);

  useEffect(() => {
    void refresh().then((keep) => {
      if (keep && mountedRef.current) schedulePoll();
    });
    void scanLAN();
  }, [refresh, scanLAN, schedulePoll]);

  const startCreateMesh = async () => {
    setStatusState('starting');
    setStatusError('');
    setLegacyStatus('');
    setBusy(true);
    try {
      await fetch('/api/desktop/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ mode: 'local' }),
      });
      schedulePoll();
    } catch {
      if (mountedRef.current) {
        setStatusState('');
        setBusy(false);
      }
    }
  };

  const startJoinMesh = async (rawLink: string) => {
    const trimmed = rawLink.trim();
    if (!trimmed) return;
    setStatusState('starting');
    setStatusError('');
    setLegacyStatus('');
    setBusy(true);
    try {
      await fetch('/api/desktop/join', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ link: trimmed }),
      });
      schedulePoll();
    } catch {
      if (mountedRef.current) {
        setStatusState('');
        setBusy(false);
      }
    }
  };

  const requestLANJoin = async (targetLink: string) => {
    setStatusError('');
    setStatusState('');
    try {
      const res = await fetch('/api/desktop/lan-join/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ targetLink }),
      });
      const data = (await res.json()) as PendingLANJoinState & { error?: string };
      if (!mountedRef.current) return;
      if (!res.ok || data.error) {
        setStatusState('error');
        setStatusError(data.error || t('connFailed'));
        return;
      }
      setPendingLanJoin(data);
      schedulePoll();
    } catch (e) {
      if (mountedRef.current) {
        setStatusState('error');
        setStatusError(e instanceof Error ? e.message : t('connFailed'));
      }
    }
  };

  const cancelLANJoin = async () => {
    try {
      await fetch('/api/desktop/lan-join/cancel', { method: 'POST' });
    } catch {}
    if (mountedRef.current) {
      setPendingLanJoin(null);
    }
  };

  const trimmedInvite = inviteLink.trim();
  const isError = statusState === 'error';
  const statusText =
    statusState === 'starting'
      ? t('desktopSetupStarting')
      : statusState === 'error'
        ? `${t('desktopSetupStartFailed')}${statusError}`
        : legacyStatus;

  return (
    <div className="dsetup-page">
      <DragBar />
      <main className="dsetup-main">
        <header className="dsetup-head dsetup-hero">
          <BotAvatar id="assistant" bots={[]} color={PEBBLE_COLOR} className="pebble-guide-av-lg" busy={busy || Boolean(pendingLanJoin)} />
          <h1>Pebble</h1>
          <p className="dsetup-sub">{t('meshOnboardSub')}</p>
        </header>

        {legacyRemoteLink && (
          <section className="dsetup-card">
            <div className="dsetup-card-hd">
              <h2>{t('meshLegacyMigrateTitle')}</h2>
            </div>
            <p className="dsetup-desc">{t('meshLegacyMigrateDesc')}</p>
            <code className="dsetup-code">{legacyRemoteLink}</code>
            <div className="dsetup-actions">
              <button
                type="button"
                className="btn go"
                disabled={busy || Boolean(pendingLanJoin)}
                onClick={() => void startJoinMesh(legacyRemoteLink)}
              >
                {t('meshLegacyMigrateBtn')}
              </button>
            </div>
          </section>
        )}

        {pendingLanJoin ? (
          <section className="dsetup-card">
            <div className="dsetup-card-hd">
              <h2>{t('lanJoinWaitTitle')}</h2>
            </div>
            <p className="dsetup-desc">
              {t('lanJoinWaitDesc', { host: pendingLanJoin.inviterName || 'Pebble' })}
            </p>
            <div className="lan-sas-box">
              <span className="lan-sas-label">{t('lanJoinCodeLabel')}</span>
              <strong className="lan-sas-code">{pendingLanJoin.sasCode}</strong>
            </div>
            <div className="dsetup-actions">
              <button type="button" className="btn" onClick={() => void cancelLANJoin()}>
                {t('lanJoinCancelBtn')}
              </button>
            </div>
          </section>
        ) : (
          <>
            <section className="dsetup-card">
              <div className="dsetup-card-hd">
                <h2>{t('lanDiscoverTitle')}</h2>
                <button
                  type="button"
                  className="mp"
                  disabled={lanScanning || busy}
                  onClick={() => void scanLAN()}
                >
                  {lanScanning ? t('lanDiscoverScanning') : t('lanDiscoverScan')}
                </button>
              </div>
              {lanGroups.length === 0 ? (
                <p className="dsetup-desc">{lanScanning ? t('lanDiscoverScanning') : t('lanDiscoverEmpty')}</p>
              ) : (
                <div className="dsetup-ts-peers">
                  {lanGroups.map((g) => (
                    <button
                      key={g.meshId}
                      type="button"
                      className="dsetup-ts-peer"
                      disabled={busy}
                      onClick={() => void requestLANJoin(g.primaryPeer.meshLink)}
                    >
                      <span className="dsetup-ts-peer-main">
                        <span className="dsetup-ts-peer-name">
                          {g.primaryPeer.name}
                          {g.peers.length > 1 && <span className="mp">{`${g.peers.length}`}</span>}
                        </span>
                        <span className="dsetup-code">{g.primaryPeer.addrs[0] || g.primaryPeer.meshLink}</span>
                      </span>
                      <span className="mp go">{t('lanJoinBtn')}</span>
                    </button>
                  ))}
                </div>
              )}
            </section>

            <section className="dsetup-card">
              <div className="dsetup-card-hd">
                <h2>{t('meshCreateTitle')}</h2>
              </div>
              <p className="dsetup-desc">
                <span>{t('meshCreateDesc')}</span>
                {dataDir && <code className="dsetup-code">{dataDir}</code>}
              </p>
              <div className="dsetup-actions">
                <button
                  type="button"
                  className="btn go"
                  disabled={busy}
                  onClick={() => void startCreateMesh()}
                >
                  {t('meshCreateBtn')}
                </button>
              </div>
            </section>

            <section className="dsetup-card">
              <div className="dsetup-card-hd">
                <h2>{t('meshJoinTitle')}</h2>
              </div>
              <p className="dsetup-desc">{t('meshJoinDesc')}</p>
              <textarea
                className="dsetup-textarea"
                aria-label={t('meshJoinTitle')}
                value={inviteLink}
                onChange={(e) => setInviteLink(e.target.value)}
                placeholder={t('meshJoinInvitePh')}
                spellCheck={false}
              />
              <p className="dsetup-hint">{t('meshJoinInviteHint')}</p>
              <div className="dsetup-actions">
                <button
                  type="button"
                  className="btn go"
                  disabled={busy || !trimmedInvite}
                  onClick={() => void startJoinMesh(trimmedInvite)}
                >
                  {t('meshJoinBtn')}
                </button>
              </div>
            </section>
          </>
        )}

        {statusText && <p className={`dsetup-status${isError ? ' warn' : ''}`}>{statusText}</p>}
      </main>
    </div>
  );
}
