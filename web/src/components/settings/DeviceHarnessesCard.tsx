import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  BatchHarnessInstallStatus,
  HarnessInfo,
  MeshPeerView,
  PeerHarnessesResponse,
  ResolvedLang,
  SettingsData,
  SetupTaskStatus,
} from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { HarnessIcon } from '../HarnessIcon';

interface DeviceHarnessesCardProps {
  active: boolean;
  peers: MeshPeerView[];
  selectedScope: string;
  onScopeChange: (scope: string) => void;
  settings: SettingsData | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onSettingsUpdated?: (s: SettingsData) => void;
  onResetModels?: () => void;
  onOpenDesktopTarget: (target: string) => void;
}

export const DeviceHarnessesCard: React.FC<DeviceHarnessesCardProps> = ({
  active,
  peers,
  selectedScope,
  onScopeChange,
  settings,
  lang,
  onToast,
  onSettingsUpdated,
  onResetModels,
  onOpenDesktopTarget,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const execPeers = useMemo(
    () => peers.filter((p) => p.scheduleMode !== 'client_only'),
    [peers]
  );
  const onlineExecPeers = useMemo(
    () => execPeers.filter((p) => p.online),
    [execPeers]
  );
  const manageableOnlinePeers = useMemo(
    () => execPeers.filter((p) => p.online && (p.isSelf || p.sourceKind === 'host')),
    [execPeers]
  );
  const isMultiDevice = execPeers.length >= 2;
  const effectiveScope = useMemo(() => {
    if (!isMultiDevice) {
      return execPeers[0]?.id || 'self';
    }
    if (selectedScope === 'all') return 'all';
    if (execPeers.some((p) => p.id === selectedScope)) return selectedScope;
    return 'all';
  }, [isMultiDevice, execPeers, selectedScope]);

  const activePeer = useMemo(
    () => (effectiveScope === 'all' ? null : execPeers.find((p) => p.id === effectiveScope) || null),
    [effectiveScope, execPeers]
  );
  const isRemotePeer = Boolean(activePeer && !activePeer.isSelf);
  const remoteUnsupported = Boolean(isRemotePeer && activePeer?.sourceKind !== 'host');
  const remoteOffline = Boolean(isRemotePeer && activePeer && !activePeer.online);

  const [remoteHarnesses, setRemoteHarnesses] = useState<HarnessInfo[] | null>(null);
  const [loadingPeer, setLoadingPeer] = useState(false);
  const [peerErr, setPeerErr] = useState('');
  const [rechecking, setRechecking] = useState(false);
  const [moreOpen, setMoreOpen] = useState(false);
  const [expandedInstall, setExpandedInstall] = useState<Set<string>>(() => new Set());
  const [installTasks, setInstallTasks] = useState<Record<string, SetupTaskStatus>>({});
  const [loginTasks, setLoginTasks] = useState<Record<string, SetupTaskStatus>>({});
  const [batchTasks, setBatchTasks] = useState<Record<string, BatchHarnessInstallStatus>>({});
  const [copiedKey, setCopiedKey] = useState('');

  const pollTimersRef = useRef<Record<string, number>>({});
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      for (const tid of Object.values(pollTimersRef.current)) {
        window.clearTimeout(tid);
      }
      pollTimersRef.current = {};
    };
  }, []);

  const clearPoll = (key: string) => {
    if (pollTimersRef.current[key]) {
      window.clearTimeout(pollTimersRef.current[key]);
      delete pollTimersRef.current[key];
    }
  };

  const loadRemoteHarnesses = useCallback(
    async (peerId: string, fresh = false) => {
      setLoadingPeer(true);
      setPeerErr('');
      try {
        const q = new URLSearchParams({ peerId });
        if (fresh) q.set('fresh', '1');
        const resp = await api<PeerHarnessesResponse>(`/api/harnesses?${q.toString()}`);
        if (mountedRef.current) {
          setRemoteHarnesses(resp.harnesses || []);
        }
      } catch (e) {
        if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
          setPeerErr(e.message);
          setRemoteHarnesses(null);
        }
      } finally {
        if (mountedRef.current) setLoadingPeer(false);
      }
    },
    []
  );

  useEffect(() => {
    if (!active) return;
    setPeerErr('');
    if (!isRemotePeer || !activePeer || remoteOffline || remoteUnsupported) {
      setRemoteHarnesses(null);
      return;
    }
    void loadRemoteHarnesses(activePeer.id, false);
  }, [active, isRemotePeer, activePeer, remoteOffline, remoteUnsupported, loadRemoteHarnesses]);

  const refreshGlobalSettings = useCallback(async () => {
    try {
      const fresh = await api<SettingsData>('/api/settings?fresh=1');
      if (mountedRef.current) {
        onResetModels?.();
        onSettingsUpdated?.(fresh);
      }
    } catch {
    }
  }, [onResetModels, onSettingsUpdated]);

  const recheckEnvironment = async () => {
    setRechecking(true);
    setPeerErr('');
    try {
      if (isRemotePeer && activePeer && !remoteOffline && !remoteUnsupported) {
        await loadRemoteHarnesses(activePeer.id, true);
      }
      await refreshGlobalSettings();
      onToast(t('ubRecheckDone'));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setPeerErr(e.message);
      }
    } finally {
      if (mountedRef.current) setRechecking(false);
    }
  };

  const copyText = (text: string, key: string) => {
    navigator.clipboard?.writeText(text).then(() => {
      setCopiedKey(key);
      window.setTimeout(() => {
        if (mountedRef.current) setCopiedKey((cur) => (cur === key ? '' : cur));
      }, 1200);
    });
  };

  const taskMapKey = (scope: string, id: string) => `${scope}:${id}`;

  const pollSingleInstall = useCallback(
    async (scope: string, peerId: string | null, id: string) => {
      const mKey = taskMapKey(scope, id);
      const pollKey = `install:${mKey}`;
      try {
        const q = peerId ? `?peerId=${encodeURIComponent(peerId)}` : '';
        const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/install${q}`);
        if (!mountedRef.current) return;
        setInstallTasks((prev) => ({ ...prev, [mKey]: st }));
        if (st.state === 'running') {
          pollTimersRef.current[pollKey] = window.setTimeout(() => {
            void pollSingleInstall(scope, peerId, id);
          }, 1200);
          return;
        }
        clearPoll(pollKey);
        if (st.state === 'done') {
          if (peerId) {
            await loadRemoteHarnesses(peerId, true);
          }
          await refreshGlobalSettings();
          const label = settings?.harnesses?.find((h) => h.id === id)?.label || id;
          onToast(t('engineInstallDone', { label }));
        } else if (st.state === 'error') {
          setExpandedInstall((prev) => new Set(prev).add(id));
        }
      } catch (e) {
        clearPoll(pollKey);
        if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
          setPeerErr(e.message);
        }
      }
    },
    [loadRemoteHarnesses, onToast, refreshGlobalSettings, settings?.harnesses, t]
  );

  const startSingleInstall = async (id: string) => {
    const peerId = isRemotePeer && activePeer ? activePeer.id : null;
    const scope = effectiveScope;
    const mKey = taskMapKey(scope, id);
    const pollKey = `install:${mKey}`;
    clearPoll(pollKey);
    setPeerErr('');
    try {
      const q = peerId ? `?peerId=${encodeURIComponent(peerId)}` : '';
      const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/install${q}`, {
        method: 'POST',
        body: {},
      });
      if (!mountedRef.current) return;
      setInstallTasks((prev) => ({ ...prev, [mKey]: st }));
      if (st.state === 'running') {
        pollTimersRef.current[pollKey] = window.setTimeout(() => {
          void pollSingleInstall(scope, peerId, id);
        }, 1200);
      } else if (st.state === 'done') {
        if (peerId) await loadRemoteHarnesses(peerId, true);
        await refreshGlobalSettings();
        const label = settings?.harnesses?.find((h) => h.id === id)?.label || id;
        onToast(t('engineInstallDone', { label }));
      } else if (st.state === 'error') {
        setExpandedInstall((prev) => new Set(prev).add(id));
      }
    } catch (e) {
      setExpandedInstall((prev) => new Set(prev).add(id));
      if (e instanceof Error && e.message !== 'unauthorized') {
        setPeerErr(e.message);
      }
    }
  };

  const pollBatchInstall = useCallback(
    async (id: string) => {
      const pollKey = `batch:${id}`;
      try {
        const st = await api<BatchHarnessInstallStatus>(
          `/api/harnesses/${encodeURIComponent(id)}/install-all`
        );
        if (!mountedRef.current) return;
        setBatchTasks((prev) => ({ ...prev, [id]: st }));
        const stillRunning = (st.results || []).some((r) => r.state === 'running');
        if (stillRunning) {
          pollTimersRef.current[pollKey] = window.setTimeout(() => {
            void pollBatchInstall(id);
          }, 1500);
          return;
        }
        clearPoll(pollKey);
        await refreshGlobalSettings();
        const label = settings?.harnesses?.find((h) => h.id === id)?.label || id;
        onToast(t('engineInstallAllDone', { label }));
      } catch (e) {
        clearPoll(pollKey);
        if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
          setPeerErr(e.message);
        }
      }
    },
    [onToast, refreshGlobalSettings, settings?.harnesses, t]
  );

  const startBatchInstall = async (id: string) => {
    const pollKey = `batch:${id}`;
    clearPoll(pollKey);
    setPeerErr('');
    try {
      const st = await api<BatchHarnessInstallStatus>(
        `/api/harnesses/${encodeURIComponent(id)}/install-all`,
        { method: 'POST', body: {} }
      );
      if (!mountedRef.current) return;
      setBatchTasks((prev) => ({ ...prev, [id]: st }));
      const stillRunning = (st.results || []).some((r) => r.state === 'running');
      if (stillRunning) {
        pollTimersRef.current[pollKey] = window.setTimeout(() => {
          void pollBatchInstall(id);
        }, 1500);
      } else {
        await refreshGlobalSettings();
        const label = settings?.harnesses?.find((h) => h.id === id)?.label || id;
        onToast(t('engineInstallAllDone', { label }));
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setPeerErr(e.message);
      }
    }
  };

  const pollSingleLogin = useCallback(
    async (scope: string, peerId: string | null, id: string) => {
      const mKey = taskMapKey(scope, id);
      const pollKey = `login:${mKey}`;
      try {
        const q = peerId ? `?peerId=${encodeURIComponent(peerId)}` : '';
        const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/login${q}`);
        if (!mountedRef.current) return;
        setLoginTasks((prev) => ({ ...prev, [mKey]: st }));
        if (st.state === 'running' && st.authStatus !== 'ready') {
          pollTimersRef.current[pollKey] = window.setTimeout(() => {
            void pollSingleLogin(scope, peerId, id);
          }, 1500);
          return;
        }
        clearPoll(pollKey);
        if (st.state === 'done' || st.authStatus === 'ready') {
          if (peerId) await loadRemoteHarnesses(peerId, true);
          await refreshGlobalSettings();
          onToast(t('engineLoginConfirmed'));
        }
      } catch (e) {
        clearPoll(pollKey);
        if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
          setPeerErr(e.message);
        }
      }
    },
    [loadRemoteHarnesses, onToast, refreshGlobalSettings, t]
  );

  const startSingleLogin = async (id: string) => {
    const peerId = isRemotePeer && activePeer ? activePeer.id : null;
    const scope = effectiveScope;
    const mKey = taskMapKey(scope, id);
    const pollKey = `login:${mKey}`;
    clearPoll(pollKey);
    setPeerErr('');
    try {
      const q = peerId ? `?peerId=${encodeURIComponent(peerId)}` : '';
      const st = await api<SetupTaskStatus>(`/api/harnesses/${encodeURIComponent(id)}/login${q}`, {
        method: 'POST',
        body: {},
      });
      if (!mountedRef.current) return;
      setLoginTasks((prev) => ({ ...prev, [mKey]: st }));
      if (st.loginUrl && !peerId) {
        window.open(st.loginUrl, '_blank', 'noopener,noreferrer');
      }
      if (st.state === 'running' && st.authStatus !== 'ready') {
        pollTimersRef.current[pollKey] = window.setTimeout(() => {
          void pollSingleLogin(scope, peerId, id);
        }, 1500);
      } else if (st.state === 'done' || st.authStatus === 'ready') {
        if (peerId) await loadRemoteHarnesses(peerId, true);
        await refreshGlobalSettings();
        onToast(t('engineLoginConfirmed'));
      }
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setPeerErr(e.message);
      }
    }
  };

  const baseHarnesses = settings?.harnesses || [];
  const meshPeerMetaByHarness = useMemo(() => {
    const map = new Map<string, HarnessInfo>();
    for (const h of baseHarnesses) {
      map.set(h.id, h);
    }
    return map;
  }, [baseHarnesses]);

  const activeSingleHarnesses: HarnessInfo[] = useMemo(() => {
    if (!isRemotePeer) return baseHarnesses;
    if (remoteHarnesses) return remoteHarnesses;
    if (!activePeer) return [];
    const knownSet = new Set((activePeer.harnesses || []).map((k) => k.toLowerCase()));
    return baseHarnesses.map((h) => ({
      ...h,
      installed: knownSet.has(h.id.toLowerCase()),
      authStatus: knownSet.has(h.id.toLowerCase()) ? 'ready' : 'unknown',
    }));
  }, [isRemotePeer, baseHarnesses, remoteHarnesses, activePeer]);

  const toggleExpand = (id: string) => {
    setExpandedInstall((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const batchStateLabel = (state: string) => {
    switch (state) {
      case 'running':
        return t('engineInstalling');
      case 'done':
        return t('engineStateDone');
      case 'already_installed':
        return t('engineStateAlreadyInstalled');
      case 'offline':
        return t('engineStateOffline');
      case 'unsupported':
        return t('engineStateUnsupported');
      case 'error':
        return t('failed');
      default:
        return state;
    }
  };

  const renderManualInstallBlock = (h: HarnessInfo, errMsg?: string) => {
    const rawCmd = (h.install?.command || '').trim();
    const url = h.install?.url || '';
    const isShellCmd = Boolean(rawCmd);
    const cmdText = isShellCmd ? rawCmd : url ? t('engineManualHint', { name: h.label }) : '';
    return (
      <div className="unbox-install">
        {errMsg && <div className="msg-err">{errMsg}</div>}
        {cmdText && (
          <div className="cmd">
            <code>{cmdText}</code>
            {isShellCmd && (
              <button type="button" onClick={() => copyText(rawCmd, `eng-inst-${h.id}`)}>
                {copiedKey === `eng-inst-${h.id}` ? t('copied') : t('copy')}
              </button>
            )}
          </div>
        )}
        {url && (
          <a href={url} target="_blank" rel="noopener noreferrer">
            {t('engineViewDocs')}
          </a>
        )}
      </div>
    );
  };

  const renderAllDevicesRow = (h: HarnessInfo) => {
    const installedPeers = h.meshInstalledPeers || [];
    const readyPeers = (h.meshReadyPeers || []).filter((p) => p.online);
    const installedIds = new Set(installedPeers.map((p) => p.id.toLowerCase()));
    const missingOnline = manageableOnlinePeers.filter((p) => !installedIds.has(p.id.toLowerCase()));
    const batch = batchTasks[h.id];
    const running = Boolean(batch?.results?.some((r) => r.state === 'running'));
    const expanded = expandedInstall.has(h.id);
    const descKey = `ubDesc_${h.id}`;
    const descVal = t(descKey);
    const summary = h.summary || (descVal !== descKey ? descVal : '');

    const coverageText =
      installedPeers.length > 0
        ? [
            t('engineCoverageCount', { installed: installedPeers.length, total: execPeers.length }),
            readyPeers.length > 0 ? readyPeers.map((p) => p.name).join(', ') : '',
          ]
            .filter(Boolean)
            .join(' · ')
        : summary;

    const btnLabel = running
      ? t('engineInstallAllRunning')
      : installedPeers.length > 0 && missingOnline.length < manageableOnlinePeers.length
        ? t('engineInstallRemainingBtn', { n: missingOnline.length })
        : t('engineInstallAllBtn');

    return (
      <div key={h.id} className="mp-native-item">
        <div className="mp-hrow">
          <div className="mp-hname-row">
            <HarnessIcon id={h.id} />
            <div className="mp-hname-meta">
              <div className="mp-hname-badges">
                <span
                  className={`harness-dot${readyPeers.length > 0 ? ' ok' : installedPeers.length > 0 ? ' bad' : ''}`}
                />
                <span className="nm">{h.label}</span>
              </div>
              <small>{coverageText || t('ubNotInstalled')}</small>
            </div>
          </div>

          <div className="mp-hacts">
            {h.canAutoInstall && missingOnline.length > 0 && (
              <button
                type="button"
                className="mp go"
                disabled={running}
                onClick={() => void startBatchInstall(h.id)}
              >
                {btnLabel}
              </button>
            )}
            {!h.canAutoInstall && missingOnline.length > 0 && (
              <button type="button" className="mp" onClick={() => toggleExpand(h.id)}>
                {expanded ? t('collapse') : t('engineManualInstall')}
              </button>
            )}
          </div>
        </div>

        {batch && batch.results && batch.results.length > 0 && (
          <div className="unbox-install">
            <div className="harness-batch-list">
              {batch.results.map((r) => (
                <div key={r.peerId} className="harness-batch-row">
                  <span className="harness-batch-name">{r.peerName}</span>
                  <span
                    className={`harness-batch-state${
                      r.state === 'done' || r.state === 'already_installed'
                        ? ' ok'
                        : r.state === 'error'
                          ? ' bad'
                          : ''
                    }`}
                  >
                    {batchStateLabel(r.state)}
                    {r.error ? ` · ${r.error}` : ''}
                  </span>
                </div>
              ))}
            </div>
          </div>
        )}

        {expanded && renderManualInstallBlock(h)}
      </div>
    );
  };

  const canOpenPeerDesktop = Boolean(
    isRemotePeer &&
      activePeer?.desktopTarget &&
      activePeer.online &&
      activePeer.compatStatus !== 'incompatible' &&
      activePeer.allowPeerControl
  );

  const isSameAsActivePeer = useCallback(
    (p: { id: string; isSelf?: boolean }) => {
      if (!isRemotePeer && p.isSelf) return true;
      if (activePeer && p.id.toLowerCase() === activePeer.id.toLowerCase()) return true;
      return false;
    },
    [isRemotePeer, activePeer]
  );

  const renderSingleInstalled = (h: HarnessInfo) => {
    const mKey = taskMapKey(effectiveScope, h.id);
    const loginTask = loginTasks[mKey];
    const loggingIn = loginTask?.state === 'running';
    const needsLogin = h.requiresLogin === true && h.authStatus !== 'ready';
    const authReady = h.authStatus === 'ready';
    const loginErr = loginTask?.state === 'error' ? loginTask.error || '' : '';
    const otherReady = (meshPeerMetaByHarness.get(h.id)?.meshReadyPeers || []).filter(
      (p) => p.online && !isSameAsActivePeer(p)
    );
    const otherHint =
      otherReady.length > 0 ? t('engineAlsoOnPeers', { peers: otherReady.map((p) => p.name).join(', ') }) : '';
    const subParts = [h.summary || (authReady ? t('engineReady') : h.id), otherHint].filter(Boolean);

    return (
      <div key={h.id} className="mp-native-item">
        <div className="mp-hrow">
          <div className="mp-hname-row">
            <HarnessIcon id={h.id} />
            <div className="mp-hname-meta">
              <div className="mp-hname-badges">
                <span className={`harness-dot${authReady ? ' ok' : needsLogin ? ' bad' : ''}`} />
                <span className="nm">{h.label}</span>
                {needsLogin && <span className="mp bad">{t('engineNeedsLogin')}</span>}
              </div>
              <small>{subParts.join(' · ')}</small>
            </div>
          </div>

          {needsLogin && !remoteOffline && !remoteUnsupported && (
            <div className="mp-hacts">
              {canOpenPeerDesktop && activePeer?.desktopTarget ? (
                <button
                  type="button"
                  className="mp go"
                  onClick={() => onOpenDesktopTarget(activePeer.desktopTarget!)}
                >
                  {t('engineLoginViaDesktop')}
                </button>
              ) : (
                <button
                  type="button"
                  className="mp go"
                  disabled={loggingIn}
                  onClick={() => void startSingleLogin(h.id)}
                >
                  {loggingIn ? t('engineLoggingIn') : t('engineLoginBtn')}
                </button>
              )}
            </div>
          )}
        </div>

        {needsLogin && (loggingIn || loginTask?.loginUrl || loginErr) && (
          <div className="unbox-install">
            {loginErr && <div className="msg-err">{loginErr}</div>}
            <div className="row-inline row-wrap">
              {loginTask?.loginUrl && (
                <a href={loginTask.loginUrl} target="_blank" rel="noopener noreferrer" className="mp go">
                  {t('engineOpenLogin')}
                </a>
              )}
              <button
                type="button"
                className="mp"
                onClick={() =>
                  void pollSingleLogin(effectiveScope, isRemotePeer && activePeer ? activePeer.id : null, h.id)
                }
              >
                {t('engineCheckLogin')}
              </button>
            </div>
          </div>
        )}
      </div>
    );
  };

  const renderSingleUninstalled = (h: HarnessInfo) => {
    const mKey = taskMapKey(effectiveScope, h.id);
    const expanded = expandedInstall.has(h.id);
    const instTask = installTasks[mKey];
    const installing = instTask?.state === 'running';
    const installErr = instTask?.state === 'error' ? instTask.error || t('ubInstallFailed') : '';
    const lastLog = installing ? instTask?.logs?.[instTask.logs.length - 1] || t('engineInstalling') : '';
    const descKey = `ubDesc_${h.id}`;
    const descVal = t(descKey);
    const readyOthers = (meshPeerMetaByHarness.get(h.id)?.meshReadyPeers || []).filter(
      (p) => p.online && !isSameAsActivePeer(p)
    );
    const readyHint =
      readyOthers.length > 0 ? t('engineReadyOnPeers', { peers: readyOthers.map((p) => p.name).join(', ') }) : '';
    const sub = lastLog || [h.summary || (descVal !== descKey ? descVal : t('ubNotInstalled')), readyHint].filter(Boolean).join(' · ');
    const canInstallHere = Boolean(h.canAutoInstall && !remoteOffline && !remoteUnsupported);

    return (
      <div key={h.id} className="engine-uninstalled-row">
        <div className="engine-uninstalled-hd">
          <div className="engine-uninstalled-main">
            <HarnessIcon id={h.id} />
            <div className="mp-hname-meta">
              <span className="nm">{h.label}</span>
              <small>{sub}</small>
            </div>
          </div>
          {canInstallHere ? (
            <button
              type="button"
              className="mp go"
              disabled={installing}
              onClick={() => void startSingleInstall(h.id)}
            >
              {installing ? t('engineInstalling') : t('engineInstallBtn')}
            </button>
          ) : (
            <button type="button" className="mp" onClick={() => toggleExpand(h.id)}>
              {expanded ? t('collapse') : t('engineManualInstall')}
            </button>
          )}
        </div>
        {(expanded || installErr) && renderManualInstallBlock(h, installErr)}
      </div>
    );
  };

  const singleInstalled = activeSingleHarnesses.filter((h) => h.installed === true);
  const singleUninstalled = activeSingleHarnesses.filter((h) => h.installed !== true);
  const allInstalledAny = baseHarnesses.filter((h) => (h.meshInstalledPeers || []).length > 0);
  const allUninstalled = baseHarnesses.filter((h) => (h.meshInstalledPeers || []).length === 0);

  return (
    <div className="set-group" id="sDeviceHarnessesGroup">
      <div className="set-group-hd">
        <h2>{t('enginesTitle')}</h2>
        <button
          type="button"
          id="sEnginesRecheck"
          className="mp"
          disabled={rechecking || remoteOffline}
          onClick={() => void recheckEnvironment()}
        >
          {rechecking ? t('loading') : t('enginesRecheck')}
        </button>
      </div>

      <section id="sEnginesCard" className="set-card">
        {isMultiDevice && (
          <div className="fld">
            <label htmlFor="sHarnessTargetScope">{t('engineTargetDeviceLabel')}</label>
            <select
              id="sHarnessTargetScope"
              value={effectiveScope}
              onChange={(e) => onScopeChange(e.target.value)}
            >
              <option value="all">
                {t('engineAllDevicesScope', { n: onlineExecPeers.length })}
              </option>
              {execPeers.map((peer) => {
                const tags = [
                  peer.isSelf ? t('meshThisDeviceBadge') : '',
                  peer.online ? '' : t('offline'),
                ]
                  .filter(Boolean)
                  .join(' · ');
                return (
                  <option key={peer.id} value={peer.id}>
                    {tags ? `${peer.name} (${tags})` : peer.name}
                  </option>
                );
              })}
            </select>
          </div>
        )}

        {remoteOffline && <div className="set-card-desc">{t('engineDeviceOfflineHint')}</div>}
        {!remoteOffline && remoteUnsupported && (
          <div className="set-card-desc">{t('engineDeviceUnsupportedHint')}</div>
        )}
        {peerErr && <div className="msg-err">{peerErr}</div>}

        {loadingPeer ? (
          <div className="set-card-desc">{t('loading')}</div>
        ) : effectiveScope === 'all' ? (
          <>
            <div id="sEnginesInstalled">
              {allInstalledAny.length === 0 ? (
                <div className="set-card-desc">{t('engineNoInstalled')}</div>
              ) : (
                <div className="harness-group-list">{allInstalledAny.map(renderAllDevicesRow)}</div>
              )}
            </div>
            {allUninstalled.length > 0 && (
              <>
                <button
                  type="button"
                  id="sEnginesMoreToggle"
                  className="link-btn engine-more-btn"
                  onClick={() => setMoreOpen((v) => !v)}
                >
                  {moreOpen
                    ? t('collapse')
                    : t('enginesMoreAvailable', { n: allUninstalled.length })}
                </button>
                {moreOpen && (
                  <div id="sEnginesAvailable" className="harness-group-list">
                    {allUninstalled.map(renderAllDevicesRow)}
                  </div>
                )}
              </>
            )}
          </>
        ) : (
          <>
            <div id="sEnginesInstalled">
              {singleInstalled.length === 0 ? (
                <div className="set-card-desc">{t('engineNoInstalled')}</div>
              ) : (
                <div className="harness-group-list">{singleInstalled.map(renderSingleInstalled)}</div>
              )}
            </div>
            {singleUninstalled.length > 0 && (
              <>
                <button
                  type="button"
                  id="sEnginesMoreToggle"
                  className="link-btn engine-more-btn"
                  onClick={() => setMoreOpen((v) => !v)}
                >
                  {moreOpen
                    ? t('collapse')
                    : t('enginesMoreAvailable', { n: singleUninstalled.length })}
                </button>
                {moreOpen && (
                  <div id="sEnginesAvailable" className="stack6">
                    {singleUninstalled.map(renderSingleUninstalled)}
                  </div>
                )}
              </>
            )}
          </>
        )}
      </section>
      <p className="set-group-ft">{t('engineMeshOverviewIntro')}</p>
    </div>
  );
};
