import React, { useCallback, useEffect, useRef, useState } from 'react';
import type {
  ConfirmOptions,
  HostSettingsData,
  MeshPeerView,
  ResolvedLang,
  SettingsData,
  TailcatStatus,
  TailscaleStatus,
} from '../../types';
import { fetchTailcat, fetchTailscale, saveTailcat, saveTailscale } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { buildPairingLink, maskedPairingLink, stripLinkFragment } from '../../lib/pairing';
import { IntranetForwardsCard } from './IntranetForwardsCard';

interface HostNetworkSectionProps {
  active: boolean;
  hostId: string;
  isSelf: boolean;
  readOnly: boolean;
  hostSettings: HostSettingsData | null;
  peers: MeshPeerView[];
  settings: SettingsData | null;
  clientSameHost?: boolean;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onSettingsUpdated?: (s: SettingsData) => void;
  onHostAllowPeerAccessChange?: (val: boolean) => void;
}

export const HostNetworkSection: React.FC<HostNetworkSectionProps> = ({
  active,
  hostId,
  isSelf,
  readOnly,
  hostSettings,
  peers,
  settings,
  clientSameHost,
  lang,
  onToast,
  onConfirm,
  onSettingsUpdated,
  onHostAllowPeerAccessChange,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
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

  const remoteTimerRef = useRef<number | null>(null);
  const tsTimerRef = useRef<number | null>(null);

  const clearTimers = useCallback(() => {
    if (remoteTimerRef.current) {
      window.clearTimeout(remoteTimerRef.current);
      remoteTimerRef.current = null;
    }
    if (tsTimerRef.current) {
      window.clearTimeout(tsTimerRef.current);
      tsTimerRef.current = null;
    }
  }, []);

  const applyTailcatState = useCallback(
    (tr: TailcatStatus) => {
      setTailcat(tr);
      if (tr.apiToken) setRemoteTokenVal(tr.apiToken);
      else if (!tr.hasToken || tr.tokenEnvRef) setRemoteTokenVal('');
      if (remoteTimerRef.current) window.clearTimeout(remoteTimerRef.current);
      if (tr.state === 'connecting' && active) {
        remoteTimerRef.current = window.setTimeout(async () => {
          try {
            applyTailcatState(await fetchTailcat(hostId));
          } catch {}
        }, 800);
      }
    },
    [active, hostId],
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
            applyTailscaleState(await fetchTailscale(hostId));
          } catch {}
        }, 2000);
      }
    },
    [active, hostId],
  );

  useEffect(() => {
    if (!active || !hostId || readOnly) {
      clearTimers();
      return;
    }
    setRemoteErr('');
    setTsErr('');
    setRemoteTokenIn('');
    setRemoteTokenVal('');
    setRemoteTokenShow(false);
    setTsHostnameIn('');
    setTsControlUrlIn('');
    setTsAuthKeyIn('');
    fetchTailcat(hostId)
      .then(applyTailcatState)
      .catch((err) => applyTailcatState({ state: 'error', error: err instanceof Error ? err.message : '' }));
    fetchTailscale(hostId)
      .then(applyTailscaleState)
      .catch((err) => applyTailscaleState({ state: 'error', error: err instanceof Error ? err.message : '' }));
    return clearTimers;
  }, [active, hostId, readOnly, clearTimers, applyTailcatState, applyTailscaleState]);

  const resolveRemoteToken = useCallback(async (): Promise<string> => {
    if (remoteTokenVal) return remoteTokenVal;
    const d = await fetchTailcat(hostId, { reveal: true });
    const tok = d.apiToken || '';
    if (tok) setRemoteTokenVal(tok);
    return tok;
  }, [hostId, remoteTokenVal]);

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

  const hostAllowPeerAccess = hostSettings?.intranet?.allowPeerAccess;

  return (
    <div className="set-stack">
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
                disabled={remoteBusy || readOnly}
                onClick={() => {
                  const enable = !tcOn;
                  const run = async () => {
                    setRemoteBusy(true);
                    setRemoteErr('');
                    try {
                      const body: Record<string, unknown> = { enabled: enable };
                      if (enable) body.apiToken = remoteTokenIn.trim();
                      applyTailcatState(await saveTailcat(body, hostId));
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
            <label htmlFor="remoteTokenIn" dangerouslySetInnerHTML={{ __html: t('accessTokenOptional') }} />
            <input
              id="remoteTokenIn"
              className="mono"
              placeholder={t('accessTokenPh')}
              autoComplete="off"
              disabled={readOnly}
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
                    disabled={readOnly}
                    onClick={() =>
                      onConfirm({
                        title: t('resetTokenTitle'),
                        text: t('resetTokenDesc'),
                        okText: t('confirmResetToken'),
                        onOk: async () => {
                          const r = await saveTailcat({ resetToken: true }, hostId);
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
                disabled={tsBusy || readOnly}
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
                    const res = await saveTailscale(body, hostId);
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
                disabled={tsBusy || readOnly}
                onClick={() =>
                  onConfirm({
                    title: t('tsLogoutTitle'),
                    text: t('tsLogoutDesc'),
                    okText: t('tsConfirmLogout'),
                    onOk: async () => {
                      setTsBusy(true);
                      try {
                        const res = await saveTailscale({ logout: true }, hostId);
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
                disabled={readOnly}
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
                  disabled={readOnly}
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
                disabled={readOnly}
                value={tsControlUrlIn}
                onChange={(e) => setTsControlUrlIn(e.target.value)}
              />
            </div>
          </div>
        </details>
      </section>

      <IntranetForwardsCard
        active={active && !readOnly}
        targetPeerId={hostId}
        readOnly={readOnly}
        hostAllowPeerAccess={hostAllowPeerAccess}
        peers={peers}
        settings={isSelf ? settings : null}
        clientSameHost={isSelf ? clientSameHost : false}
        lang={lang}
        onToast={onToast}
        onSettingsUpdated={onSettingsUpdated}
        onHostAllowPeerAccessChange={onHostAllowPeerAccessChange}
      />

      {remoteErr && <div id="remoteErr" className="msg-err">{remoteErr}</div>}
    </div>
  );
};
