import React, { useCallback, useEffect, useRef, useState } from 'react';
import type {
  ConfirmOptions,
  LocalNodeState,
  MeshPeerView,
  MeshStatus,
  NodeInfo,
  ResolvedLang,
  SettingsData,
  TailcatStatus,
  TailscaleStatus,
} from '../../types';
import { api, APIError } from '../../lib/api';
import { fetchMeshStatus } from '../../lib/apiMesh';
import { translate } from '../../lib/i18n';
import { buildPairingLink, maskedPairingLink, stripLinkFragment } from '../../lib/pairing';
import { DevicesMatrixCard } from './DevicesMatrixCard';
import { IPv6DirectWarningsCard } from './IPv6DirectWarningsCard';
import { IntranetForwardsCard } from './IntranetForwardsCard';
import { MeshInviteCard } from './MeshInviteCard';

export type RemoteSubTab = 'mesh' | 'tunnels';

interface NetworkTabProps {
  active: boolean;
  subTab?: RemoteSubTab;
  onSubTabChange?: (sub: RemoteSubTab) => void;
  settings?: SettingsData | null;
  clientSameHost?: boolean;
  clusterRefreshSeq?: number;
  focusPeerRequest?: { seq: number; peerId: string } | null;
  nodesFromEvents: NodeInfo[] | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onSettingsUpdated?: (s: SettingsData) => void;
  onOpenDesktopTarget: (target: string) => void;
  onManagePeerHarnesses?: (peerId: string) => void;
  onClusterJoined?: () => Promise<void> | void;
}

export const NetworkTab: React.FC<NetworkTabProps> = ({
  active,
  subTab: controlledSubTab,
  onSubTabChange,
  settings,
  clientSameHost,
  clusterRefreshSeq = 0,
  focusPeerRequest = null,
  nodesFromEvents,
  lang,
  onToast,
  onConfirm,
  onSettingsUpdated,
  onOpenDesktopTarget,
  onManagePeerHarnesses,
  onClusterJoined,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [localSubTab, setLocalSubTab] = useState<RemoteSubTab>('mesh');
  const subTab = controlledSubTab ?? localSubTab;
  const setSubTab = (next: RemoteSubTab) => {
    setLocalSubTab(next);
    onSubTabChange?.(next);
  };

  const [, setLocalNode] = useState<LocalNodeState | null>(null);
  const [, setLocalNodeName] = useState('');
  const [meshStatus, setMeshStatus] = useState<MeshStatus | null>(settings?.mesh ?? null);
  const [meshPeers, setMeshPeers] = useState<MeshPeerView[]>([]);
  const [localClusterRefresh, setLocalClusterRefresh] = useState(0);
  const [tailcat, setTailcat] = useState<TailcatStatus | null>(null);
  const [tailscale, setTailscale] = useState<TailscaleStatus | null>(null);
  const [tsHostnameIn, setTsHostnameIn] = useState('');
  const [tsControlUrlIn, setTsControlUrlIn] = useState('');
  const [tsAuthKeyIn, setTsAuthKeyIn] = useState('');
  const [tsBusy, setTsBusy] = useState(false);
  const [tsErr, setTsErr] = useState('');
  const [remoteTokenIn, setRemoteTokenIn] = useState('');
  const [remoteTokenVal, setRemoteTokenVal] = useState('');
  const [remoteTokenShow, setRemoteTokenShow] = useState(false);
  const [remoteErr, setRemoteErr] = useState('');
  const [remoteBusy, setRemoteBusy] = useState(false);
  const [pairCopyBusy, setPairCopyBusy] = useState(false);
  const [meshInviteResetSeq, setMeshInviteResetSeq] = useState(0);

  const remoteTimerRef = useRef<number | null>(null);
  const tsTimerRef = useRef<number | null>(null);
  const localNodeTimerRef = useRef<number | null>(null);

  const clearTimers = useCallback(() => {
    if (remoteTimerRef.current) {
      window.clearTimeout(remoteTimerRef.current);
      remoteTimerRef.current = null;
    }
    if (tsTimerRef.current) {
      window.clearTimeout(tsTimerRef.current);
      tsTimerRef.current = null;
    }
    if (localNodeTimerRef.current) {
      window.clearTimeout(localNodeTimerRef.current);
      localNodeTimerRef.current = null;
    }
  }, []);

  useEffect(() => {
    if (nodesFromEvents) setLocalClusterRefresh((n) => n + 1);
  }, [nodesFromEvents]);

  useEffect(() => {
    if (settings?.mesh) setMeshStatus(settings.mesh);
  }, [settings?.mesh]);

  const loadLocalNode = useCallback(async () => {
    try {
      const st = await api<LocalNodeState>('/api/local-node');
      const valid = st && st.available ? st : null;
      setLocalNode(valid);
      if (valid) setLocalNodeName(valid.name || '');
      if (localNodeTimerRef.current) {
        window.clearTimeout(localNodeTimerRef.current);
        localNodeTimerRef.current = null;
      }
      if (valid && valid.enabled && !valid.connected && active) {
        localNodeTimerRef.current = window.setTimeout(() => void loadLocalNode(), 1000);
      }
    } catch (err) {
      if (err instanceof APIError && (err.status === 403 || err.status === 404 || err.status === 405 || err.status === 501)) {
        setLocalNode(null);
      }
      if (localNodeTimerRef.current) {
        window.clearTimeout(localNodeTimerRef.current);
        localNodeTimerRef.current = null;
      }
      setLocalNode(null);
    }
  }, [active]);

  const applyTailcatState = useCallback(
    (tr: TailcatStatus) => {
      setTailcat(tr);
      if (tr.apiToken) setRemoteTokenVal(tr.apiToken);
      else if (!tr.hasToken || tr.tokenEnvRef) setRemoteTokenVal('');
      if (remoteTimerRef.current) window.clearTimeout(remoteTimerRef.current);
      if (tr.state === 'connecting' && active) {
        remoteTimerRef.current = window.setTimeout(async () => {
          try {
            applyTailcatState(await api<TailcatStatus>('/api/tailcat'));
          } catch {}
        }, 800);
      }
    },
    [active],
  );

  const applyTailscaleState = useCallback(
    (ts: TailscaleStatus) => {
      setTailscale(ts);
      if (ts.hostname !== undefined) setTsHostnameIn((prev) => prev || ts.hostname || '');
      if (ts.controlUrl !== undefined) setTsControlUrlIn((prev) => prev || ts.controlUrl || '');
      if (ts.apiToken) setRemoteTokenVal(ts.apiToken);
      else if (!ts.hasToken || ts.tokenEnvRef) setRemoteTokenVal('');
      if (tsTimerRef.current) window.clearTimeout(tsTimerRef.current);
      if ((ts.state === 'starting' || ts.state === 'needs_login') && active) {
        tsTimerRef.current = window.setTimeout(async () => {
          try {
            applyTailscaleState(await api<TailscaleStatus>('/api/tailscale'));
          } catch {}
        }, 2000);
      }
    },
    [active],
  );

  useEffect(() => {
    if (!active) {
      clearTimers();
      return;
    }
    setRemoteErr('');
    setTsErr('');
    setRemoteTokenIn('');
    setRemoteTokenVal('');
    setRemoteTokenShow(false);
    void loadLocalNode();
    fetchMeshStatus()
      .then((st) => setMeshStatus(st))
      .catch(() => {});
    api<TailcatStatus>('/api/tailcat')
      .then(applyTailcatState)
      .catch((err) => applyTailcatState({ state: 'error', error: err instanceof Error ? err.message : '' }));
    api<TailscaleStatus>('/api/tailscale')
      .then(applyTailscaleState)
      .catch((err) => applyTailscaleState({ state: 'error', error: err instanceof Error ? err.message : '' }));
    return clearTimers;
  }, [active, clearTimers, loadLocalNode, applyTailcatState, applyTailscaleState]);

  const resolveRemoteToken = useCallback(async (): Promise<string> => {
    if (remoteTokenVal) return remoteTokenVal;
    const d = await api<TailcatStatus>('/api/tailcat?reveal=1');
    const tok = d.apiToken || '';
    if (tok) setRemoteTokenVal(tok);
    return tok;
  }, [remoteTokenVal]);

  const toggleRemoteTokenShow = useCallback(async () => {
    if (remoteTokenShow) {
      setRemoteTokenShow(false);
      return;
    }
    try {
      const tok = await resolveRemoteToken();
      if (tok) setRemoteTokenShow(true);
      else onToast(t('copyPairLinkNoToken'));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setRemoteErr(e.message);
    }
  }, [remoteTokenShow, resolveRemoteToken, onToast, t]);

  const copyFullPairingLink = useCallback(
    async (baseLink: string) => {
      if (pairCopyBusy) return;
      setPairCopyBusy(true);
      let full = '';
      try {
        const tok = await resolveRemoteToken();
        full = buildPairingLink(baseLink, tok);
      } catch {
        full = '';
      }
      if (!full) {
        setPairCopyBusy(false);
        onToast(t('copyPairLinkNoToken'));
        return;
      }
      try {
        await navigator.clipboard.writeText(full);
        onToast(t('pairLinkCopied'));
      } catch {
        onToast(t('copyFailed'));
      } finally {
        setPairCopyBusy(false);
      }
    },
    [pairCopyBusy, resolveRemoteToken, onToast, t],
  );

  const renderPairingLinkBox = ({
    boxId,
    codeId,
    copyBtnId,
    baseLink,
    hasToken,
    envRef,
  }: {
    boxId: string;
    codeId: string;
    copyBtnId?: string;
    baseLink: string;
    hasToken: boolean;
    envRef: string;
  }) => {
    const canIncludeToken = hasToken && !envRef;
    const revealed = canIncludeToken && remoteTokenShow ? buildPairingLink(baseLink, remoteTokenVal) : '';
    const displayText = canIncludeToken ? revealed || maskedPairingLink(baseLink) : stripLinkFragment(baseLink);
    const isMasked = canIncludeToken && !revealed;
    return (
      <div className="pair-sec" id={boxId}>
        <div className="pair-link-hd">
          <span className="pair-link-title">{t(canIncludeToken ? 'pairingLinkTitle' : 'tunnelAddressTitle')}</span>
          <span className={`mp${canIncludeToken ? ' ok' : ''}`}>
            {t(canIncludeToken ? 'pairingLinkWithToken' : 'pairingLinkNoToken')}
          </span>
        </div>
        <div id={codeId} className={`pair-link-text${isMasked ? ' masked' : ''}`}>
          {displayText}
        </div>
        {canIncludeToken ? (
          <div className="row-end" id={copyBtnId ? `${copyBtnId}Wrap` : undefined}>
            <button type="button" className="mp" onClick={() => void toggleRemoteTokenShow()}>
              {remoteTokenShow ? t('hide') : t('show')}
            </button>
            <button
              type="button"
              id={copyBtnId}
              className="mp go"
              disabled={pairCopyBusy}
              onClick={() => void copyFullPairingLink(baseLink)}
            >
              {t('copyPairLink')}
            </button>
          </div>
        ) : (
          <div className="set-card-desc">
            {envRef ? t('pairingLinkEnvNote', { ref: envRef }) : t('pairingLinkNoTokenNote')}
          </div>
        )}
      </div>
    );
  };

  return (
    <div id="sTabRemote" className="tab-pane tab-anim">
      <div className="set-sub-bar" role="tablist" aria-label={t('tabRemote')}>
        <button
          type="button"
          id="sRemoteSubMesh"
          role="tab"
          aria-selected={subTab === 'mesh'}
          className={`set-sub-btn${subTab === 'mesh' ? ' on' : ''}`}
          onClick={() => setSubTab('mesh')}
        >
          {t('remoteSubMesh')}
        </button>
        <button
          type="button"
          id="sRemoteSubTunnels"
          role="tab"
          aria-selected={subTab === 'tunnels'}
          className={`set-sub-btn${subTab === 'tunnels' ? ' on' : ''}`}
          onClick={() => setSubTab('tunnels')}
        >
          {t('remoteSubTunnels')}
        </button>
      </div>

      <div className="set-sub-pane" hidden={subTab !== 'mesh'}>
        <DevicesMatrixCard
          active={active}
          mesh={meshStatus}
          clientSameHost={clientSameHost}
          refreshSeq={clusterRefreshSeq + localClusterRefresh}
          focusPeerRequest={focusPeerRequest}
          lang={lang}
          onToast={onToast}
          onConfirm={onConfirm}
          onOpenDesktopTarget={onOpenDesktopTarget}
          onClusterJoined={onClusterJoined}
          onMeshLeft={() => {
            setMeshInviteResetSeq((n) => n + 1);
            fetchMeshStatus()
              .then((st) => setMeshStatus(st))
              .catch(() => {});
          }}
          onScheduleChanged={() => {
            api<SettingsData>('/api/settings')
              .then((s) => {
                if (s.mesh) setMeshStatus(s.mesh);
                onSettingsUpdated?.(s);
              })
              .catch(() => {});
          }}
          onPeersChange={setMeshPeers}
          onManageHarnesses={(peerId) => {
            onManagePeerHarnesses?.(peerId);
          }}
        />
        <IPv6DirectWarningsCard
          warnings={meshStatus?.ipv6DirectWarnings}
          lang={lang}
          onToast={onToast}
        />
        <MeshInviteCard
          active={active && subTab === 'mesh'}
          resetSeq={meshInviteResetSeq}
          tailcatState={tailcat?.state}
          remoteBusy={remoteBusy}
          onEnableRemote={() => {
            void (async () => {
              setRemoteBusy(true);
              setRemoteErr('');
              try {
                const body: Record<string, unknown> = { enabled: true };
                if (remoteTokenIn.trim()) body.apiToken = remoteTokenIn.trim();
                applyTailcatState(await api<TailcatStatus>('/api/tailcat', { method: 'POST', body }));
                onToast(t('remoteEnabledToast'));
              } catch (e) {
                if (e instanceof Error && e.message !== 'unauthorized') setRemoteErr(e.message);
              } finally {
                setRemoteBusy(false);
              }
            })();
          }}
          lang={lang}
          onToast={onToast}
        />
      </div>

      <div className="set-sub-pane" hidden={subTab !== 'tunnels'}>
        <section className="set-card">
          <div className="set-card-hd">
            <h2>
              <span>{t('tailcatTunnel')}</span>{' '}
              <em>
                ·{' '}
                <span id="remoteState">
                  {tailcat
                    ? {
                        disabled: t('disabled'),
                        connecting: t('remoteConnecting'),
                        ready: t('remoteReady'),
                        error: t('remoteError'),
                      }[tailcat.state] || tailcat.state
                    : t('unreadState')}
                </span>
              </em>
            </h2>
            {(() => {
              const tcOn = !!tailcat && tailcat.state !== 'disabled' && tailcat.state !== 'error';
              return (
                <button
                  type="button"
                  role="switch"
                  aria-checked={tcOn}
                  aria-label={t('tailcatTunnel')}
                  id="remoteToggle"
                  className={`sw${tcOn ? ' on' : ''}`}
                  disabled={remoteBusy}
                  onClick={() => {
                    const enable = !tcOn;
                    const run = async () => {
                      setRemoteBusy(true);
                      setRemoteErr('');
                      try {
                        const body: Record<string, unknown> = { enabled: enable };
                        if (enable) body.apiToken = remoteTokenIn.trim();
                        applyTailcatState(await api<TailcatStatus>('/api/tailcat', { method: 'POST', body }));
                        onToast(enable ? t('remoteEnabledToast') : t('remoteDisabledToast'));
                      } catch (e) {
                        if (e instanceof Error && e.message !== 'unauthorized') setRemoteErr(e.message);
                      } finally {
                        setRemoteBusy(false);
                      }
                    };
                    if (enable) void run();
                    else {
                      onConfirm({
                        title: t('remoteDisableTitle'),
                        text: t('remoteDisableDesc'),
                        okText: t('confirmDisable'),
                        onOk: run,
                      });
                    }
                  }}
                />
              );
            })()}
          </div>
          {tailcat?.state === 'ready' &&
            tailcat.link &&
            renderPairingLinkBox({
              boxId: 'remoteLinkFld',
              codeId: 'remoteLink',
              copyBtnId: 'remoteCopy',
              baseLink: tailcat.link,
              hasToken: !!tailcat.hasToken,
              envRef: tailcat.tokenEnvRef || '',
            })}
          {(tailcat?.state === 'disabled' || tailcat?.state === 'error') && !tailcat.hasToken && (
            <div className="fld" id="remoteTokenFld">
              <label dangerouslySetInnerHTML={{ __html: t('accessTokenOptional') }} />
              <input
                id="remoteTokenIn"
                className="mono"
                placeholder={t('accessTokenPh')}
                autoComplete="off"
                value={remoteTokenIn}
                onChange={(e) => setRemoteTokenIn(e.target.value)}
              />
            </div>
          )}
          <p id="remoteHelp" className="set-card-desc">
            {tailcat?.state === 'ready'
              ? t(tailcat.tokenEnvRef ? 'remoteHelpEnvReady' : 'remoteHelpReady')
              : !tailcat || tailcat.state === 'disabled'
                ? t('remoteHelpOff')
                : tailcat.state === 'connecting'
                  ? t('remoteHelpConnecting')
                  : tailcat.error || t('remoteHelpFallback')}
          </p>
          {tailcat?.hasToken && (
            <div className="pair-sec" id="remoteTokBox">
              <div className="row-between row-wrap">
                <span id="remoteTokTitle" className="pair-link-title">
                  {tailcat.tokenEnvRef ? t('accessTokenEnv') : t('accessTokenReusable')}
                </span>
                {!tailcat.tokenEnvRef && (
                  <div id="remoteTokActs" className="row-inline-sm">
                    <button type="button" className="mp" id="remoteTokEye" onClick={() => void toggleRemoteTokenShow()}>
                      {remoteTokenShow ? t('hide') : t('show')}
                    </button>
                    <button
                      type="button"
                      className="mp"
                      id="remoteTokCopy"
                      onClick={async () => {
                        try {
                          const tok = await resolveRemoteToken();
                          if (!tok) {
                            onToast(t('copyPairLinkNoToken'));
                            return;
                          }
                          await navigator.clipboard.writeText(tok);
                          onToast(t('tokenCopied'));
                        } catch {
                          onToast(t('copyFailed'));
                        }
                      }}
                    >
                      {t('copy')}
                    </button>
                    <button
                      type="button"
                      className="mp"
                      id="remoteTokReset"
                      onClick={() =>
                        onConfirm({
                          title: t('resetTokenTitle'),
                          text: t('resetTokenDesc'),
                          okText: t('confirmResetToken'),
                          onOk: async () => {
                            const r = await api<TailcatStatus>('/api/tailcat', {
                              method: 'POST',
                              body: { resetToken: true },
                            });
                            if (r.apiToken) {
                              setRemoteTokenVal(r.apiToken);
                              setRemoteTokenShow(true);
                            } else {
                              setRemoteTokenVal('');
                              setRemoteTokenShow(false);
                            }
                            applyTailcatState(r);
                            onToast(t('tokenResetToast'));
                          },
                        })
                      }
                    >
                      {t('resetToken')}
                    </button>
                  </div>
                )}
              </div>
              {tailcat.tokenEnvRef ? (
                <div id="remoteTokEnv" className="set-card-desc">
                  {t('accessTokenEnvHint', { ref: tailcat.tokenEnvRef })}
                </div>
              ) : (
                <>
                  <div id="remoteTokVal" className={`pair-link-text${remoteTokenShow && remoteTokenVal ? '' : ' masked'}`}>
                    {remoteTokenShow && remoteTokenVal ? remoteTokenVal : '•'.repeat(24)}
                  </div>
                  <div className="set-card-desc">{t('accessTokenStandaloneHint')}</div>
                </>
              )}
            </div>
          )}
        </section>

        <section className="set-card" id="tailscaleBox">
          <div className="set-card-hd">
            <h2>
              <span>{t('tsTitle')}</span>{' '}
              <em>
                ·{' '}
                <span id="tsState">
                  {tailscale
                    ? {
                        disabled: t('disabled'),
                        starting: t('tsStarting'),
                        needs_login: t('tsNeedsLogin'),
                        running: t('tsRunning'),
                        error: t('remoteError'),
                      }[tailscale.state] || tailscale.state
                    : t('unreadState')}
                </span>
              </em>
            </h2>
            {(() => {
              const tsOn = !!tailscale && tailscale.state !== 'disabled' && tailscale.state !== 'error';
              return (
                <button
                  type="button"
                  role="switch"
                  aria-checked={tsOn}
                  aria-label={t('tsTitle')}
                  id="tsToggle"
                  className={`sw${tsOn ? ' on' : ''}`}
                  disabled={tsBusy}
                  onClick={async () => {
                    const enable = !tsOn;
                    setTsBusy(true);
                    setTsErr('');
                    try {
                      const body: Record<string, unknown> = { enabled: enable };
                      if (enable) {
                        if (tsHostnameIn.trim()) body.hostname = tsHostnameIn.trim();
                        if (tsControlUrlIn.trim()) body.controlUrl = tsControlUrlIn.trim();
                        if (tsAuthKeyIn.trim()) body.authKey = tsAuthKeyIn.trim();
                        if (remoteTokenIn.trim()) body.apiToken = remoteTokenIn.trim();
                      }
                      const res = await api<TailscaleStatus>('/api/tailscale', { method: 'POST', body });
                      setTsAuthKeyIn('');
                      applyTailscaleState(res);
                      onToast(enable ? t('tsEnabledToast') : t('tsDisabledToast'));
                    } catch (e) {
                      if (e instanceof Error && e.message !== 'unauthorized') setTsErr(e.message);
                    } finally {
                      setTsBusy(false);
                    }
                  }}
                />
              );
            })()}
          </div>

          {tailscale?.state === 'needs_login' && tailscale.authUrl && (
            <div className="note">
              <div className="row-inline-sm row-wrap">
                <a href={tailscale.authUrl} target="_blank" rel="noopener noreferrer" className="mp go" id="tsOpenLogin">
                  {t('tsOpenLogin')}
                </a>
                <button
                  type="button"
                  className="mp"
                  onClick={async () => {
                    try {
                      await navigator.clipboard.writeText(tailscale.authUrl || '');
                      onToast(t('tsLoginUrlCopied'));
                    } catch {
                      onToast(t('copyFailed'));
                    }
                  }}
                >
                  {t('tsCopyLoginUrl')}
                </button>
              </div>
            </div>
          )}

          {tailscale?.state === 'running' && (
            <>
              <div className="row-between">
                <span className="set-card-desc">
                  {(tailscale.dnsName || tailscale.ip) && (
                    <>
                      <code className="mono">{tailscale.dnsName || tailscale.ip}</code>
                      {tailscale.dnsName && tailscale.ip ? ` (${tailscale.ip})` : ''}
                    </>
                  )}
                </span>
                <button
                  type="button"
                  className="mp bad"
                  disabled={tsBusy}
                  onClick={() =>
                    onConfirm({
                      title: t('tsLogoutTitle'),
                      text: t('tsLogoutDesc'),
                      okText: t('tsConfirmLogout'),
                      onOk: async () => {
                        setTsBusy(true);
                        try {
                          const res = await api<TailscaleStatus>('/api/tailscale', {
                            method: 'POST',
                            body: { logout: true },
                          });
                          applyTailscaleState(res);
                          onToast(t('tsLoggedOutToast'));
                        } finally {
                          setTsBusy(false);
                        }
                      },
                    })
                  }
                >
                  {t('tsLogout')}
                </button>
              </div>
              {tailscale.link &&
                renderPairingLinkBox({
                  boxId: 'tsLinkFld',
                  codeId: 'tsLink',
                  baseLink: tailscale.link,
                  hasToken: tailscale.hasToken ?? !!tailcat?.hasToken,
                  envRef: tailscale.tokenEnvRef ?? tailcat?.tokenEnvRef ?? '',
                })}
            </>
          )}

          <p className="set-card-desc">
            {tailscale?.state === 'running'
              ? t('tsHelpReady', { tailnet: tailscale.tailnet || 'Tailscale' })
              : tailscale?.state === 'needs_login'
                ? t('tsHelpLogin')
                : tailscale?.state === 'starting'
                  ? t('tsHelpStarting')
                  : tailscale?.error || tsErr || t('tsHelpOff')}
          </p>

          <details className="ts-adv">
            <summary className="set-card-desc">{t('tsAdvanced')}</summary>
            <div className="ts-adv-body">
              <div className="fld">
                <label htmlFor="netTsHostname">{t('tsHostname')}</label>
                <input
                  id="netTsHostname"
                  className="mono"
                  placeholder="bothub-mac"
                  value={tsHostnameIn}
                  onChange={(e) => setTsHostnameIn(e.target.value)}
                />
              </div>
              <div className="fld">
                <label htmlFor="netTsAuthKey">{t('tsAuthKey')}</label>
                {tailscale?.authKeyEnvRef ? (
                  <div className="set-card-desc">{t('tsAuthKeyEnvHint', { ref: tailscale.authKeyEnvRef })}</div>
                ) : (
                  <input
                    id="netTsAuthKey"
                    type="password"
                    className="mono"
                    placeholder={t('tsAuthKeyPh')}
                    autoComplete="off"
                    value={tsAuthKeyIn}
                    onChange={(e) => setTsAuthKeyIn(e.target.value)}
                  />
                )}
              </div>
              <div className="fld">
                <label htmlFor="netTsControlUrl">{t('tsControlUrl')}</label>
                <input
                  id="netTsControlUrl"
                  className="mono"
                  placeholder={t('tsControlUrlPh')}
                  autoComplete="off"
                  value={tsControlUrlIn}
                  onChange={(e) => setTsControlUrlIn(e.target.value)}
                />
              </div>
            </div>
          </details>
        </section>

        <IntranetForwardsCard
          active={active && subTab === 'tunnels'}
          peers={meshPeers}
          settings={settings ?? null}
          clientSameHost={clientSameHost}
          lang={lang}
          onToast={onToast}
          onSettingsUpdated={onSettingsUpdated}
        />
      </div>

      {remoteErr && <div id="remoteErr" className="msg-err">{remoteErr}</div>}
    </div>
  );
};
