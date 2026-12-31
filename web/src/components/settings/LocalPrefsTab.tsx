import React, { useCallback, useState } from 'react';
import type { ConfirmOptions, LangPref, ResolvedLang, ServerInfo, SettingsData, ThemePref } from '../../types';
import { api, CLIENT_PROTOCOL } from '../../lib/api';
import { normalizeDesktopQualityPreset, type DesktopQualityPreset } from '../desktop/desktopV2Protocol';
import { resolveInitialDesktopGestureMode, type DesktopGestureMode } from '../desktop/desktopInteraction';
import type { DesktopKeyMapMode } from '../desktop/desktopShortcutMapper';
import { LANG_OPTIONS, translate } from '../../lib/i18n';

interface LocalPrefsTabProps {
  lang: ResolvedLang;
  langPref: LangPref;
  themePref: ThemePref;
  showDeveloperSettings: boolean;
  settings: SettingsData | null;
  serverInfo: ServerInfo | null;
  onThemeChange: (pref: ThemePref) => void;
  onLangChange: (pref: LangPref) => void;
  onReopenUnbox: () => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onToast: (msg: string) => void;
}

function readStoredBool(key: string, fallback: boolean): boolean {
  try {
    const raw = window.localStorage.getItem(key);
    if (raw === '1' || raw === 'true') return true;
    if (raw === '0' || raw === 'false') return false;
  } catch {}
  return fallback;
}

function readStoredKeyMapMode(): DesktopKeyMapMode {
  try {
    const raw = window.localStorage.getItem('pebble.desktop.keyMapMode');
    if (raw === 'auto' || raw === 'swap_cmd_ctrl' || raw === 'raw') return raw;
    if (window.localStorage.getItem('pebble.desktop.smartShortcutMap') === '0') return 'raw';
  } catch {}
  return 'auto';
}

function notifyDesktopPrefsChanged(): void {
  try {
    window.dispatchEvent(new Event('pebble:desktop-prefs-changed'));
  } catch {}
}

export const LocalPrefsTab: React.FC<LocalPrefsTabProps> = ({
  lang,
  langPref,
  themePref,
  showDeveloperSettings,
  settings,
  serverInfo,
  onThemeChange,
  onLangChange,
  onReopenUnbox,
  onConfirm,
  onToast,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  const notifSupported = typeof Notification !== 'undefined';
  const [notifPerm, setNotifPerm] = useState<NotificationPermission | 'unsupported'>(() =>
    notifSupported ? Notification.permission : 'unsupported',
  );
  const [notifBusy, setNotifBusy] = useState(false);

  const [qualityPreset, setQualityPreset] = useState<DesktopQualityPreset>(() => {
    try {
      return normalizeDesktopQualityPreset(window.localStorage.getItem('pebble.desktop.qualityPreset'));
    } catch {
      return 'auto';
    }
  });
  const [targetFps, setTargetFps] = useState<number>(() => {
    try {
      const raw = Number(window.localStorage.getItem('pebble.desktop.targetFps') || '0');
      return raw === 15 || raw === 30 || raw === 60 || raw === 120 ? raw : 0;
    } catch {
      return 0;
    }
  });
  const [autoClipboardSync, setAutoClipboardSync] = useState<boolean>(() =>
    readStoredBool('pebble.desktop.autoClipboardSync', true),
  );
  const [gestureMode, setGestureMode] = useState<DesktopGestureMode>(() => {
    const isTouchDevice =
      typeof window !== 'undefined' &&
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(pointer: coarse)').matches;
    try {
      return resolveInitialDesktopGestureMode(window.localStorage.getItem('pebble.desktop.gestureMode'), isTouchDevice);
    } catch {
      return resolveInitialDesktopGestureMode(null, isTouchDevice);
    }
  });
  const [keyMapMode, setKeyMapMode] = useState<DesktopKeyMapMode>(readStoredKeyMapMode);
  const [captureShortcuts, setCaptureShortcuts] = useState<boolean>(() =>
    readStoredBool('pebble.desktop.captureShortcuts', true),
  );
  const [autoMatchSize, setAutoMatchSize] = useState<boolean>(() =>
    readStoredBool('pebble.desktop.autoMatchSize', false),
  );
  const [edgeSide, setEdgeSide] = useState<'right' | 'left'>(() => {
    try {
      return window.localStorage.getItem('pebble.desktop.edgeSide') === 'left' ? 'left' : 'right';
    } catch {
      return 'right';
    }
  });
  const [resettingMode, setResettingMode] = useState(false);

  const handleRequestNotif = async () => {
    if (!notifSupported || notifBusy) return;
    setNotifBusy(true);
    try {
      const next = await Notification.requestPermission();
      setNotifPerm(next);
    } catch {
      setNotifPerm(Notification.permission);
    } finally {
      setNotifBusy(false);
    }
  };

  const handleResetDesktopMode = () => {
    if (resettingMode) return;
    onConfirm({
      title: t('desktopModeResetTitle'),
      text: t('desktopModeResetConfirm'),
      okText: t('desktopModeResetBtn'),
      okClass: 'bad',
      onOk: async () => {
        setResettingMode(true);
        try {
          await api('/api/desktop/reset', { method: 'POST' });
          onToast(t('desktopModeResetDone'));
        } catch (e) {
          if (e instanceof Error && e.message !== 'unauthorized') {
            onToast(e.message);
          }
        } finally {
          setResettingMode(false);
        }
      },
    });
  };

  const hostName = (settings?.node?.name || settings?.onboarding?.deviceName || serverInfo?.hostId || '').trim();
  const hostAddr = typeof window !== 'undefined' ? window.location.host : '';
  const connectedHostText = hostName && hostAddr && hostName !== hostAddr ? `${hostName} · ${hostAddr}` : hostName || hostAddr || '—';

  const externalArrow = (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M7 17L17 7M9 7h8v8" />
    </svg>
  );

  return (
    <div id="sTabLocal" className="tab-pane tab-anim">
      <p className="set-scope-hint">{t('scopeHintLocal')}</p>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('appearance')}</h2>
        </div>
        <section className="set-card set-card-rows">
          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sTheme" className="set-row-lbl">{t('appearance')}</label>
            </div>
            <div className="set-row-ctrl">
              <select id="sTheme" value={themePref} onChange={(e) => onThemeChange(e.target.value as ThemePref)}>
                <option value="system">{t('followSystem')}</option>
                <option value="light">{t('themeLight')}</option>
                <option value="dark">{t('themeDark')}</option>
              </select>
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLang" className="set-row-lbl">{t('language')}</label>
            </div>
            <div className="set-row-ctrl">
              <select id="sLang" value={langPref} onChange={(e) => onLangChange(e.target.value as LangPref)}>
                <option value="system">{t('followSystem')}</option>
                {LANG_OPTIONS.map((opt) => (
                  <option key={opt.value} value={opt.value}>{opt.label}</option>
                ))}
              </select>
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <span className="set-row-lbl">{t('localBrowserNotifTitle')}</span>
            </div>
            <div className="set-row-ctrl">
              {notifPerm === 'unsupported' ? (
                <span className="st-txt">{t('localBrowserNotifUnsupported')}</span>
              ) : notifPerm === 'granted' ? (
                <span className="mp ok">{t('localBrowserNotifGranted')}</span>
              ) : notifPerm === 'denied' ? (
                <span className="st-txt">{t('localBrowserNotifDenied')}</span>
              ) : (
                <button
                  type="button"
                  id="sLocalBrowserNotifBtn"
                  className="mp go"
                  disabled={notifBusy}
                  onClick={() => void handleRequestNotif()}
                >
                  {t('localBrowserNotifPrompt')}
                </button>
              )}
            </div>
          </div>
        </section>
      </div>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('localDesktopPrefsTitle')}</h2>
        </div>
        <section className="set-card set-card-rows" id="sLocalDesktopPrefsCard">
          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLocalDeskQuality" className="set-row-lbl">{t('localDesktopQuality')}</label>
            </div>
            <div className="set-row-ctrl">
              <select
                id="sLocalDeskQuality"
                value={qualityPreset}
                onChange={(e) => {
                  const next = normalizeDesktopQualityPreset(e.target.value);
                  setQualityPreset(next);
                  try { window.localStorage.setItem('pebble.desktop.qualityPreset', next); } catch {}
                  notifyDesktopPrefsChanged();
                  onToast(t('settingsSavedToast'));
                }}
              >
                <option value="auto">{t('deskPresetAuto')}</option>
                <option value="low">{t('deskPresetLow')}</option>
                <option value="medium">{t('deskPresetMedium')}</option>
                <option value="high">{t('deskPresetHigh')}</option>
                <option value="ultra">{t('deskPresetUltra')}</option>
              </select>
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLocalDeskFps" className="set-row-lbl">{t('localDesktopFps')}</label>
            </div>
            <div className="set-row-ctrl">
              <select
                id="sLocalDeskFps"
                value={String(targetFps)}
                onChange={(e) => {
                  const raw = Number(e.target.value);
                  const clean = raw === 15 || raw === 30 || raw === 60 || raw === 120 ? raw : 0;
                  setTargetFps(clean);
                  try { window.localStorage.setItem('pebble.desktop.targetFps', String(clean)); } catch {}
                  notifyDesktopPrefsChanged();
                  onToast(t('settingsSavedToast'));
                }}
              >
                <option value="0">{t('deskPresetAuto')}</option>
                <option value="15">15 fps</option>
                <option value="30">30 fps</option>
                <option value="60">60 fps</option>
                <option value="120">120 fps</option>
              </select>
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLocalDeskKeymap" className="set-row-lbl">{t('localDesktopKeymap')}</label>
            </div>
            <div className="set-row-ctrl">
              <select
                id="sLocalDeskKeymap"
                value={keyMapMode}
                onChange={(e) => {
                  const next = e.target.value as DesktopKeyMapMode;
                  setKeyMapMode(next);
                  try { window.localStorage.setItem('pebble.desktop.keyMapMode', next); } catch {}
                  notifyDesktopPrefsChanged();
                  onToast(t('settingsSavedToast'));
                }}
              >
                <option value="auto">{t('deskKeyMapAuto')}</option>
                <option value="swap_cmd_ctrl">{t('deskKeyMapSwap')}</option>
                <option value="raw">{t('deskKeyMapRaw')}</option>
              </select>
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLocalDeskGesture" className="set-row-lbl">{t('localDesktopGesture')}</label>
            </div>
            <div className="set-row-ctrl">
              <select
                id="sLocalDeskGesture"
                value={gestureMode}
                onChange={(e) => {
                  const next: DesktopGestureMode = e.target.value === 'local_zoom' ? 'local_zoom' : 'remote_gestures';
                  setGestureMode(next);
                  try { window.localStorage.setItem('pebble.desktop.gestureMode', next); } catch {}
                  notifyDesktopPrefsChanged();
                  onToast(t('settingsSavedToast'));
                }}
              >
                <option value="remote_gestures">{t('deskGestureRemote')}</option>
                <option value="local_zoom">{t('deskGestureLocalZoom')}</option>
              </select>
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLocalDeskEdgeSide" className="set-row-lbl">{t('localDesktopEdgeSide')}</label>
            </div>
            <div className="set-row-ctrl">
              <select
                id="sLocalDeskEdgeSide"
                value={edgeSide}
                onChange={(e) => {
                  const next: 'right' | 'left' = e.target.value === 'left' ? 'left' : 'right';
                  setEdgeSide(next);
                  try { window.localStorage.setItem('pebble.desktop.edgeSide', next); } catch {}
                  notifyDesktopPrefsChanged();
                  onToast(t('settingsSavedToast'));
                }}
              >
                <option value="right">{t('deskEdgeRight')}</option>
                <option value="left">{t('deskEdgeLeft')}</option>
              </select>
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLocalDeskClipboard" className="set-row-lbl">{t('localDesktopClipboard')}</label>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                id="sLocalDeskClipboard"
                role="switch"
                aria-checked={autoClipboardSync}
                className={`sw${autoClipboardSync ? ' on' : ''}`}
                onClick={() => {
                  const next = !autoClipboardSync;
                  setAutoClipboardSync(next);
                  try { window.localStorage.setItem('pebble.desktop.autoClipboardSync', next ? '1' : '0'); } catch {}
                  notifyDesktopPrefsChanged();
                  onToast(t('settingsSavedToast'));
                }}
              />
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLocalDeskCapture" className="set-row-lbl">{t('localDesktopCaptureShortcuts')}</label>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                id="sLocalDeskCapture"
                role="switch"
                aria-checked={captureShortcuts}
                className={`sw${captureShortcuts ? ' on' : ''}`}
                onClick={() => {
                  const next = !captureShortcuts;
                  setCaptureShortcuts(next);
                  try { window.localStorage.setItem('pebble.desktop.captureShortcuts', next ? '1' : '0'); } catch {}
                  notifyDesktopPrefsChanged();
                  onToast(t('settingsSavedToast'));
                }}
              />
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLocalDeskAutoMatch" className="set-row-lbl">{t('localDesktopAutoMatchSize')}</label>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                id="sLocalDeskAutoMatch"
                role="switch"
                aria-checked={autoMatchSize}
                className={`sw${autoMatchSize ? ' on' : ''}`}
                onClick={() => {
                  const next = !autoMatchSize;
                  setAutoMatchSize(next);
                  try { window.localStorage.setItem('pebble.desktop.autoMatchSize', next ? '1' : '0'); } catch {}
                  notifyDesktopPrefsChanged();
                  onToast(t('settingsSavedToast'));
                }}
              />
            </div>
          </div>
        </section>
        <p className="set-group-ft">{t('localDesktopPrefsDesc')}</p>
      </div>

      {settings?.canResetDesktopMode && (
        <div className="set-group">
          <section className="set-card set-card-rows" id="sDeskResetBox">
            <div className="set-row">
              <div className="set-row-main">
                <div className="set-row-lbl">{t('desktopModeResetTitle')}</div>
                <div className="set-row-sub">{t('desktopModeResetDesc')}</div>
              </div>
              <div className="set-row-ctrl">
                <button
                  type="button"
                  id="sDeskResetBtn"
                  className="mp bad"
                  disabled={resettingMode}
                  onClick={handleResetDesktopMode}
                >
                  {resettingMode ? t('desktopModeResetBusy') : t('desktopModeResetBtn')}
                </button>
              </div>
            </div>
          </section>
        </div>
      )}

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('localClientAppSection')}</h2>
        </div>
        <section className="set-card set-card-rows">
          <div className="set-row">
            <span className="set-row-lbl">{t('localDesktopName')}</span>
            <span className="set-row-val">{connectedHostText}</span>
          </div>
          <div className="set-row">
            <span className="set-row-lbl">{t('appVersionLbl')}</span>
            <span className="set-row-val">{__PEBBLE_APP_VERSION__}</span>
          </div>
          <div className="set-row">
            <a
              id="sDownloadClient"
              className="set-row-link"
              href="https://github.com/jarvisluk/Pebble-Bot/releases/latest"
              target="_blank"
              rel="noopener noreferrer"
            >
              <span>{t('clientUpdateDownloadBtn')}</span>
              {externalArrow}
            </a>
          </div>
          <div className="set-row">
            <div className="set-row-main">
              <span className="set-row-lbl">{t('ubCardTitle')}</span>
              <span className="set-row-sub">{t('ubCardDesc')}</span>
            </div>
            <div className="set-row-ctrl">
              <button type="button" id="sReopenUnbox" className="mp" onClick={onReopenUnbox}>
                {t('ubReopenBtn')}
              </button>
            </div>
          </div>
          {showDeveloperSettings && (
            <>
              <div className="set-row">
                <span className="set-row-lbl">{t('clientVersionLbl')}</span>
                <span className="set-row-val">v{CLIENT_PROTOCOL}</span>
              </div>
              <div className="set-row">
                <span className="set-row-lbl">{t('serverVersionLbl')}</span>
                <span className="set-row-val">
                  {serverInfo?.version
                    ? serverInfo.commit && serverInfo.commit !== 'unknown'
                      ? `${serverInfo.version} (${serverInfo.commit.slice(0, 8)})`
                      : serverInfo.version
                    : '—'}
                </span>
              </div>
            </>
          )}
          <div className="set-row">
            <a
              id="sOpenGitHub"
              className="set-row-link"
              href="https://github.com/jarvisluk/Pebble-Bot"
              target="_blank"
              rel="noopener noreferrer"
            >
              <span>{t('openSourceLinkBtn')}</span>
              {externalArrow}
            </a>
          </div>
        </section>
        <p className="set-group-ft">{t('openSourceDesc')}</p>
      </div>
    </div>
  );
};
