import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  IntranetCreateSessionResponse,
  IntranetForwardView,
  IntranetServiceItem,
  IntranetSuggestedPort,
  ResolvedLang,
  StageTab,
} from '../../types';
import {
  APIError,
  createIntranetSession,
  fetchIntranetServices,
  upsertIntranetForward,
} from '../../lib/api';
import { translate } from '../../lib/i18n';
import { normalizeBrowserPath, parseBrowserTabPortAndPath } from '../../lib/stageTabs';
import { StageIcon } from './StageIcon';

interface StageBrowserPaneProps {
  tab: StageTab;
  active: boolean;
  selfHostId?: string;
  clientSameHost?: boolean;
  lang: ResolvedLang;
  onSwitchService: (next: {
    target: string;
    port: number;
    deviceName?: string;
    title?: string;
    path?: string;
  }) => void;
  onToast: (msg: string) => void;
}

function replaceProxyUrlPath(baseProxyUrl: string, nextPath: string): string {
  const cleanPath = normalizeBrowserPath(nextPath);
  try {
    const u = new URL(baseProxyUrl);
    const ticket = u.searchParams.get('__pebble_ticket');
    const parsedPath = new URL(cleanPath, u.origin);
    if (ticket && !parsedPath.searchParams.has('__pebble_ticket')) {
      parsedPath.searchParams.set('__pebble_ticket', ticket);
    }
    return parsedPath.toString();
  } catch {
    return baseProxyUrl;
  }
}

export const StageBrowserPane: React.FC<StageBrowserPaneProps> = ({
  tab,
  active,
  clientSameHost,
  lang,
  onSwitchService,
  onToast,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const { port, path: initialPath } = useMemo(() => parseBrowserTabPortAndPath(tab), [tab]);
  const target = (tab.target || 'local').trim() || 'local';

  const [sessionState, setSessionState] = useState<IntranetCreateSessionResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [errCode, setErrCode] = useState<string>('');
  const [pathInput, setPathInput] = useState<string>(initialPath);
  const [activePath, setActivePath] = useState<string>(initialPath);
  const [reloadNonce, setReloadNonce] = useState(0);

  const [services, setServices] = useState<IntranetServiceItem[]>([]);
  const [forwards, setForwards] = useState<IntranetForwardView[]>([]);
  const [switcherOpen, setSwitcherOpen] = useState(false);

  const [forwardModalOpen, setForwardModalOpen] = useState(false);
  const [forwardLocalPort, setForwardLocalPort] = useState<string>(String(port || 3000));
  const [forwardName, setForwardName] = useState<string>('');
  const [forwardSaving, setForwardSaving] = useState(false);
  const [forwardErr, setForwardErr] = useState<string>('');

  const switcherRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    setPathInput(initialPath);
    setActivePath(initialPath);
  }, [initialPath, target, port]);

  const loadDiscovery = useCallback(async (force = false) => {
    try {
      const res = await fetchIntranetServices(force);
      setServices(res.services || []);
      setForwards(res.forwards || []);
    } catch {
      // Non-fatal; keep existing list
    }
  }, []);

  const ensureSession = useCallback(
    async (silent = false) => {
      if (port <= 0) return;
      if (!silent) setLoading(true);
      try {
        const res = await createIntranetSession({
          target,
          port,
          path: activePath,
        });
        setSessionState(res);
        setErrCode(res.reachable ? '' : res.code || 'port_unreachable');
      } catch (e) {
        if (e instanceof APIError) {
          setErrCode(e.code || 'error');
        } else {
          setErrCode('error');
        }
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [target, port, activePath]
  );

  useEffect(() => {
    void ensureSession(false);
    void loadDiscovery(false);
  }, [ensureSession, loadDiscovery]);

  // Calm auto-reconnect polling while the target service is restarting or starting up.
  useEffect(() => {
    if (!active) return;
    if (sessionState?.reachable) return;
    if (errCode === 'intranet_disabled' || errCode === 'port_blocked') return;
    const timer = window.setInterval(() => {
      if (!document.hidden) {
        void ensureSession(true);
      }
    }, 2500);
    return () => window.clearInterval(timer);
  }, [active, sessionState?.reachable, errCode, ensureSession]);

  useEffect(() => {
    if (!switcherOpen) return;
    const onDocDown = (e: MouseEvent) => {
      if (switcherRef.current && !switcherRef.current.contains(e.target as Node)) {
        setSwitcherOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setSwitcherOpen(false);
    };
    document.addEventListener('mousedown', onDocDown);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDocDown);
      document.removeEventListener('keydown', onKey);
    };
  }, [switcherOpen]);

  const deviceName =
    sessionState?.deviceName ||
    services.find((s) => s.target === target)?.deviceName ||
    (target === 'local' ? t('localDesktopName') : target.replace(/^host:/, ''));

  const isSelf = sessionState?.isSelf ?? target === 'local';
  const reachable = Boolean(sessionState?.reachable && sessionState?.session?.url);

  const activeForward = useMemo(() => {
    const normTarget = sessionState?.target || target;
    return forwards.find(
      (f) =>
        f.enabled &&
        f.status === 'listening' &&
        f.remotePort === port &&
        (f.target === normTarget || f.target === target)
    );
  }, [forwards, sessionState?.target, target, port]);

  const externalHref = useMemo(() => {
    const cleanPath = normalizeBrowserPath(activePath);
    const httpScheme = `${'http'}://`;
    if (clientSameHost && isSelf && port > 0) {
      return `${httpScheme}localhost:${port}${cleanPath}`;
    }
    if (clientSameHost && activeForward?.localPort) {
      return `${httpScheme}127.0.0.1:${activeForward.localPort}${cleanPath}`;
    }
    if (sessionState?.session?.url) {
      return replaceProxyUrlPath(sessionState.session.url, cleanPath);
    }
    return '';
  }, [clientSameHost, isSelf, port, activePath, activeForward, sessionState?.session?.url]);

  const iframeSrc = useMemo(() => {
    if (!sessionState?.session?.url) return '';
    return replaceProxyUrlPath(sessionState.session.url, activePath);
  }, [sessionState?.session?.url, activePath]);

  const suggestedAlternatives = useMemo<IntranetSuggestedPort[]>(() => {
    const list = sessionState?.suggestedPorts || [];
    return list.filter((item) => item.port > 0 && item.port !== port);
  }, [sessionState?.suggestedPorts, port]);

  const handleReload = () => {
    setReloadNonce((n) => n + 1);
    void ensureSession(false);
    void loadDiscovery(true);
  };

  const handlePathSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const next = normalizeBrowserPath(pathInput);
    setPathInput(next);
    setActivePath(next);
    setReloadNonce((n) => n + 1);
  };

  const openForwardDialog = () => {
    const existing = forwards.find(
      (f) => f.remotePort === port && (f.target === (sessionState?.target || target) || f.target === target)
    );
    setForwardLocalPort(String(existing?.localPort || port));
    setForwardName(existing?.name || tab.title || '');
    setForwardErr('');
    setForwardModalOpen(true);
  };

  const handleSaveForward = async (e: React.FormEvent) => {
    e.preventDefault();
    const lp = Number(forwardLocalPort);
    if (!Number.isInteger(lp) || lp < 1 || lp > 65535) return;
    setForwardSaving(true);
    setForwardErr('');
    try {
      const normTarget = sessionState?.target || target;
      const existing = forwards.find(
        (f) => f.remotePort === port && (f.target === normTarget || f.target === target)
      );
      const res = await upsertIntranetForward({
        id: existing?.id,
        name: forwardName.trim() || undefined,
        target: normTarget,
        remotePort: port,
        localPort: lp,
        enabled: true,
      });
      setForwards(res.forwards || []);
      if (res.forward?.status === 'port_in_use') {
        setForwardErr(t('intranetForwardStatusPortInUse', { port: lp }));
        return;
      }
      if (res.forward?.status === 'error') {
        setForwardErr(res.forward.error || t('intranetForwardStatusError'));
        return;
      }
      setForwardModalOpen(false);
      onToast(t('intranetForwardSaved'));
    } catch (err) {
      setForwardErr(err instanceof Error ? err.message : t('intranetForwardStatusError'));
    } finally {
      setForwardSaving(false);
    }
  };

  return (
    <div className="stage-browser-pane">
      <div className="stage-browser-bar">
        <button
          type="button"
          className="stage-icon-btn"
          title={t('stageBrowserReload')}
          aria-label={t('stageBrowserReload')}
          onClick={handleReload}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <path d="M21 12a9 9 0 1 1-2.64-6.36" />
            <polyline points="21 3 21 9 15 9" />
          </svg>
        </button>

        <div className="stage-browser-target" ref={switcherRef}>
          <button
            type="button"
            className={`stage-browser-target-btn${switcherOpen ? ' on' : ''}`}
            aria-expanded={switcherOpen}
            onClick={() => {
              const next = !switcherOpen;
              setSwitcherOpen(next);
              if (next) void loadDiscovery(true);
            }}
          >
            <span className={`stage-term-dot${reachable ? ' live' : ''}`} aria-hidden="true" />
            <span className="stage-browser-target-name">
              {deviceName}
            </span>
            <span className="stage-browser-target-port">:{port}</span>
            <svg
              className="stage-bot-btn-chev"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2.2"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <path d="m6 9 6 6 6-6" />
            </svg>
          </button>

          {switcherOpen && (
            <div className="stage-browser-menu" role="menu">
              <div className="stage-browser-menu-hd">{t('stageOnlineWebServices')}</div>
              {services.length === 0 ? (
                <div className="stage-browser-menu-empty">{t('intranetNoServices')}</div>
              ) : (
                services.map((svc) => {
                  const isCurrent =
                    svc.port === port &&
                    (svc.target === target || svc.target === sessionState?.target);
                  return (
                    <button
                      key={svc.id}
                      type="button"
                      role="menuitem"
                      className={`stage-browser-menu-item${isCurrent ? ' on' : ''}`}
                      onClick={() => {
                        setSwitcherOpen(false);
                        onSwitchService({
                          target: svc.target,
                          port: svc.port,
                          deviceName: svc.deviceName,
                          title: svc.title,
                          path: '/',
                        });
                      }}
                    >
                      <span className="stage-browser-menu-main">
                        <span className="stage-browser-menu-title">
                          {svc.title || `localhost:${svc.port}`}
                        </span>
                        <span className="stage-browser-menu-sub">
                          {svc.deviceName} · :{svc.port}
                          {svc.process ? ` · ${svc.process}` : ''}
                        </span>
                      </span>
                      {isCurrent && (
                        <svg
                          className="stage-bot-menu-check"
                          viewBox="0 0 24 24"
                          fill="none"
                          stroke="currentColor"
                          strokeWidth="2.4"
                          strokeLinecap="round"
                          strokeLinejoin="round"
                          aria-hidden="true"
                        >
                          <polyline points="20 6 9 17 4 12" />
                        </svg>
                      )}
                    </button>
                  );
                })
              )}
            </div>
          )}
        </div>

        <form className="stage-browser-path-form" onSubmit={handlePathSubmit}>
          <input
            type="text"
            className="stage-browser-path-in mono"
            aria-label={t('stagePathInputPh')}
            placeholder={t('stagePathInputPh')}
            value={pathInput}
            onChange={(e) => setPathInput(e.target.value)}
          />
        </form>

        <div className="stage-browser-actions">
          {clientSameHost && !isSelf && (
            <button
              type="button"
              className={`stage-term-btn${activeForward ? ' is-forwarded' : ''}`}
              onClick={openForwardDialog}
            >
              {activeForward
                ? `127.0.0.1:${activeForward.localPort}`
                : t('stageBrowserSetupForward')}
            </button>
          )}
          {externalHref && (
            <a
              className="stage-term-btn"
              href={externalHref}
              target="_blank"
              rel="noopener noreferrer"
              data-external-open="1"
            >
              {t('stageBrowserOpenExternal')}
            </a>
          )}
        </div>
      </div>

      <div className="stage-browser-Stage">
        {reachable && iframeSrc ? (
          <iframe
            key={`${sessionState?.session.id || target}:${port}:${reloadNonce}`}
            className="stage-browser-frame"
            src={iframeSrc}
            title={tab.title || `${deviceName} :${port}`}
            allow="clipboard-read; clipboard-write; fullscreen"
          />
        ) : (
          <div className="stage-browser-state">
            <div className="stage-browser-card">
              <div className="stage-ext-ico">
                <StageIcon kind="browser" />
              </div>

              {errCode === 'intranet_disabled' ? (
                <>
                  <div className="stage-ext-title">
                    {t('stageBrowserDisabledTitle', { device: deviceName })}
                  </div>
                  <p className="stage-ext-desc">
                    {t('stageBrowserDisabledDesc', { device: deviceName })}
                  </p>
                </>
              ) : errCode === 'peer_offline' ? (
                <>
                  <div className="stage-ext-title">
                    {t('stageBrowserOfflineTitle', { device: deviceName })}
                  </div>
                  <p className="stage-ext-desc">{t('stageBrowserWaitingDesc')}</p>
                </>
              ) : (
                <>
                  <div className="stage-ext-title">
                    {loading
                      ? t('loading')
                      : t('stageBrowserWaitingTitle', { device: deviceName, port })}
                  </div>
                  <p className="stage-ext-desc">{t('stageBrowserWaitingDesc')}</p>

                  {suggestedAlternatives.length > 0 && (
                    <div className="stage-browser-moved">
                      <div className="stage-browser-moved-hint">
                        {t('stageBrowserPortMovedHint', {
                          port: suggestedAlternatives[0].port,
                          device: deviceName,
                        })}
                      </div>
                      <div className="stage-browser-moved-chips">
                        {suggestedAlternatives.slice(0, 4).map((alt) => (
                          <button
                            key={alt.port}
                            type="button"
                            className="mp go"
                            onClick={() =>
                              onSwitchService({
                                target: sessionState?.target || target,
                                port: alt.port,
                                deviceName,
                                title: alt.title,
                                path: '/',
                              })
                            }
                          >
                            {t('stageBrowserSwitchPort', { port: alt.port })}
                            {alt.title ? ` · ${alt.title}` : ''}
                          </button>
                        ))}
                      </div>
                    </div>
                  )}
                </>
              )}

              <button type="button" className="btn" onClick={handleReload}>
                {t('stageBrowserReload')}
              </button>
            </div>
          </div>
        )}
      </div>

      {forwardModalOpen &&
        createPortal(
          <div
            className="dlg-wrap open"
            role="dialog"
            aria-modal="true"
            aria-label={t('intranetForwardsTitle')}
            onMouseDown={(e) => {
              if (e.target === e.currentTarget) setForwardModalOpen(false);
            }}
          >
            <form className="dlg" onSubmit={(e) => void handleSaveForward(e)}>
              <div className="dlg-h">
                <h3>{t('intranetForwardsTitle')}</h3>
                <button
                  type="button"
                  className="ghost"
                  aria-label={t('close')}
                  onClick={() => setForwardModalOpen(false)}
                >
                  ×
                </button>
              </div>
              <div className="dlg-b">
                <p className="set-card-desc">{t('intranetForwardsDesc')}</p>
                <div className="two">
                  <div className="fld">
                    <label htmlFor="stageFwdDevice">{t('intranetForwardRemoteDevice')}</label>
                    <input
                      id="stageFwdDevice"
                      type="text"
                      disabled
                      value={`${deviceName} (:${port})`}
                    />
                  </div>
                  <div className="fld">
                    <label htmlFor="stageFwdLocalPort">{t('intranetForwardLocalPort')}</label>
                    <input
                      id="stageFwdLocalPort"
                      type="number"
                      className="mono"
                      min={1}
                      max={65535}
                      required
                      value={forwardLocalPort}
                      onChange={(e) => setForwardLocalPort(e.target.value)}
                    />
                  </div>
                </div>
                <div className="fld">
                  <label htmlFor="stageFwdName">{t('intranetForwardNamePh')}</label>
                  <input
                    id="stageFwdName"
                    type="text"
                    placeholder={t('intranetForwardNamePh')}
                    value={forwardName}
                    onChange={(e) => setForwardName(e.target.value)}
                  />
                </div>
                {forwardErr && <div className="msg-err">{forwardErr}</div>}
              </div>
              <div className="dlg-f">
                <button
                  type="button"
                  className="btn"
                  onClick={() => setForwardModalOpen(false)}
                >
                  {t('cancel')}
                </button>
                <button type="submit" className="btn go" disabled={forwardSaving}>
                  {forwardSaving ? t('saving') : t('save')}
                </button>
              </div>
            </form>
          </div>,
          document.body
        )}
    </div>
  );
};
