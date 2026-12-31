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
import { fetchTailcat, fetchTailscale, saveTailcat } from '../../lib/api';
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
  const [remoteTokenIn, setRemoteTokenIn] = useState('');
  const [remoteTokenVal, setRemoteTokenVal] = useState('');
  const [remoteTokenShow, setRemoteTokenShow] = useState(false);
  const [remoteErr, setRemoteErr] = useState('');
  const [remoteBusy, setRemoteBusy] = useState(false);
  const [pairCopyBusy, setPairCopyBusy] = useState(false);

  const remoteTimerRef = useRef<number | null>(null);

  const clearTimers = useCallback(() => {
    if (remoteTimerRef.current) {
      window.clearTimeout(remoteTimerRef.current);
      remoteTimerRef.current = null;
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

  const applyTailscaleState = useCallback((ts: TailscaleStatus) => {
    setTailscale(ts);
  }, []);

  useEffect(() => {
    if (!active || !hostId || readOnly) {
      clearTimers();
      return;
    }
    setRemoteErr('');
    setRemoteTokenIn('');
    setRemoteTokenVal('');
    setRemoteTokenShow(false);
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
        {(() => {
          const tsState = tailscale?.state || 'not_installed';
          const tsInstalled = tailscale?.installed ?? (tsState === 'running' || tsState === 'stopped' || tsState === 'starting' || tsState === 'needs_login');
          const tsRunning = tsState === 'running';
          const tsStateText = !tailscale
            ? t('unreadState')
            : tsRunning
              ? t('tsHostSystemReused')
              : tsState === 'error'
                ? t('remoteError')
                : tsInstalled
                  ? tsState === 'needs_login'
                    ? t('tsNeedsLogin')
                    : tsState === 'starting'
                      ? t('tsStarting')
                      : t('tsHostSystemStopped')
                  : t('tsHostNotInstalled');
          const tsInstallHref = tailscale?.installUrl || 'https://tailscale.com/download';
          const tsHostAddr = tailscale?.dnsName || tailscale?.ip || '';
          const tsAccountOrTailnet = tailscale?.account || tailscale?.tailnet || '';
          return (
            <>
              <div className="set-card-hd">
                <h2>
                  <span>{t('tsHostStatus')}</span>{' '}
                  <em>
                    · <span id="tsState">{tsStateText}</span>
                  </em>
                </h2>
                {tailscale && !tsInstalled && tsState !== 'error' && (
                  <a
                    href={tsInstallHref}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="mp"
                    id="tsInstallLink"
                  >
                    {t('tsHostInstallBtn')}
                  </a>
                )}
              </div>

              {tsRunning && (tsHostAddr || tsAccountOrTailnet) && (
                <div className="row-between row-wrap">
                  {tsHostAddr && (
                    <span className="set-card-desc">
                      <code className="mono">{tsHostAddr}</code>
                      {tailscale?.dnsName && tailscale?.ip ? ` (${tailscale.ip})` : ''}
                    </span>
                  )}
                  {tsAccountOrTailnet && <span className="set-card-desc">{tsAccountOrTailnet}</span>}
                </div>
              )}

              <p className="set-card-desc">
                {tsRunning
                  ? t('tsHostSystemReusedDesc')
                  : tsState === 'error'
                    ? tailscale?.error || t('remoteHelpFallback')
                    : tsInstalled
                      ? t('tsHostSystemStoppedDesc')
                      : t('tsHostNotInstalledDesc')}
              </p>
            </>
          );
        })()}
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
