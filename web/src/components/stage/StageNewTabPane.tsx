import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  BotTask,
  IntranetServiceItem,
  NodeInfo,
  ResolvedLang,
  Ripple,
  StageKind,
} from '../../types';
import { fetchIntranetServices, setIntranetPortHidden } from '../../lib/api';
import { translate } from '../../lib/i18n';
import {
  formatTaskPlacement,
  isRippleActive,
  isTaskActive,
  resolveRemoteDeviceName,
  taskDisplayTitle,
  taskStatusTone,
} from '../../lib/tasks';
import { StageIcon } from './StageIcon';

interface StageNewTabPaneProps {
  canUseFiles: boolean;
  canUseTerminal?: boolean;
  tasks: BotTask[];
  ripples?: Ripple[];
  nodes: NodeInfo[];
  lang: ResolvedLang;
  onOpenTerminal?: () => void;
  onOpenFiles: () => void;
  onOpenAllScreens: () => void;
  onOpenDesktop: (target?: string, label?: string) => void;
  onOpenBrowser?: (opts: {
    target: string;
    port: number;
    deviceName?: string;
    title?: string;
    path?: string;
  }) => void;
  onOpenTask: (task: BotTask) => void;
  onOpenRipple?: (ripple: Ripple) => void;
}

interface LauncherItem {
  id: string;
  kind: StageKind;
  title: string;
  desc: string;
  onClick: () => void;
}

export const StageNewTabPane: React.FC<StageNewTabPaneProps> = ({
  canUseFiles,
  canUseTerminal = false,
  tasks,
  ripples = [],
  nodes,
  lang,
  onOpenTerminal,
  onOpenFiles,
  onOpenAllScreens,
  onOpenDesktop,
  onOpenBrowser,
  onOpenTask,
  onOpenRipple,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );
  const [showingSubBots, setShowingSubBots] = useState(false);
  const [browserLauncherOpen, setBrowserLauncherOpen] = useState(false);
  const [services, setServices] = useState<IntranetServiceItem[]>([]);
  const [selfHostId, setSelfHostId] = useState<string>('');
  const [selfDeviceName, setSelfDeviceName] = useState<string>('');
  const [loadingServices, setLoadingServices] = useState(false);
  const [targetIn, setTargetIn] = useState<string>('local');
  const [portIn, setPortIn] = useState<string>('');
  const [pathIn, setPathIn] = useState<string>('');

  const loadServices = useCallback(async (force = false) => {
    setLoadingServices(true);
    try {
      const res = await fetchIntranetServices(force);
      setServices(res.services || []);
      setSelfHostId(res.selfHostId || '');
      setSelfDeviceName(res.selfDeviceName || '');
    } catch {
      // non-fatal
    } finally {
      setLoadingServices(false);
    }
  }, []);

  useEffect(() => {
    if (!onOpenBrowser) return;
    void loadServices(false);
  }, [onOpenBrowser, loadServices]);

  const browserDevices = useMemo(() => {
    const out: Array<{ target: string; label: string }> = [];
    const seen = new Set<string>();
    const selfTarget = selfHostId ? `host:${selfHostId}` : 'local';
    seen.add(selfTarget);
    seen.add('local');
    out.push({
      target: selfTarget,
      label: selfDeviceName || t('localDesktopName'),
    });
    for (const svc of services) {
      if (seen.has(svc.target)) continue;
      seen.add(svc.target);
      out.push({ target: svc.target, label: svc.deviceName || svc.target });
    }
    for (const n of nodes) {
      if (!n.connected) continue;
      const cand = n.id.startsWith('host:') ? n.id : `host:${n.id}`;
      if (seen.has(cand) || seen.has(n.id)) continue;
      seen.add(cand);
      out.push({ target: cand, label: n.name || n.id });
    }
    return out;
  }, [selfHostId, selfDeviceName, services, nodes, t]);

  useEffect(() => {
    if (browserDevices.length > 0 && !browserDevices.some((d) => d.target === targetIn)) {
      setTargetIn(browserDevices[0].target);
    }
  }, [browserDevices, targetIn]);

  const orderedTasks = useMemo(
    () => [...tasks.filter((tk) => isTaskActive(tk.status)), ...tasks.filter((tk) => !isTaskActive(tk.status))],
    [tasks]
  );
  const orderedRipples = useMemo(
    () => [...ripples.filter((rp) => isRippleActive(rp.status)), ...ripples.filter((rp) => !isRippleActive(rp.status))],
    [ripples]
  );
  const totalSubBots = orderedTasks.length + (onOpenRipple ? orderedRipples.length : 0);
  const activeSubBots =
    orderedTasks.filter((tk) => isTaskActive(tk.status)).length +
    (onOpenRipple ? orderedRipples.filter((rp) => isRippleActive(rp.status)).length : 0);
  const subBotsSummary =
    totalSubBots === 0
      ? t('stageSubBotsTabDesc')
      : activeSubBots > 0
        ? t('stageSubBotsActiveSummary', { active: activeSubBots, total: totalSubBots })
        : t('stageSubBotsSummary', { total: totalSubBots });

  const items: LauncherItem[] = [];
  if (onOpenBrowser) {
    items.push({
      id: 'browser',
      kind: 'browser',
      title: t('stageBrowserTab'),
      desc: t('stageBrowserTabDesc'),
      onClick: () => setBrowserLauncherOpen((v) => !v),
    });
  }
  if (canUseTerminal && onOpenTerminal) {
    items.push({
      id: 'terminal',
      kind: 'terminal',
      title: t('stageTerminalTab'),
      desc: t('stageTerminalTabDesc'),
      onClick: onOpenTerminal,
    });
  }
  items.push({
    id: 'desktop_grid',
    kind: 'desktop_grid',
    title: t('stageAllScreens'),
    desc: t('stageAllScreensDesc'),
    onClick: onOpenAllScreens,
  });
  if (canUseFiles) {
    items.push({
      id: 'files',
      kind: 'files',
      title: t('workspaceFiles'),
      desc: t('stageFilesTabDesc'),
      onClick: onOpenFiles,
    });
  }
  items.push({
    id: 'desktop',
    kind: 'desktop',
    title: t('remoteDesktop'),
    desc: t('stageDesktopTabDesc'),
    onClick: () => onOpenDesktop(),
  });
  if (totalSubBots > 0) {
    items.push({
      id: 'sub_bots',
      kind: 'task',
      title: t('stageTasksSection'),
      desc: subBotsSummary,
      onClick: () => setShowingSubBots(true),
    });
  }

  const onlineDesktopNodes = useMemo(
    () => nodes.filter((n) => n.connected && (n.permissions || []).includes('desktop')),
    [nodes]
  );

  const handleOpenManualPort = (e: React.FormEvent) => {
    e.preventDefault();
    if (!onOpenBrowser) return;
    const p = Number(portIn);
    if (!Number.isInteger(p) || p < 1 || p > 65535) return;
    const dev = browserDevices.find((d) => d.target === targetIn);
    onOpenBrowser({
      target: targetIn || 'local',
      port: p,
      deviceName: dev?.label,
      path: pathIn.trim() || '/',
    });
  };

  const handleHideLocalPort = async (port: number) => {
    try {
      await setIntranetPortHidden(port, true);
      setServices((prev) => prev.filter((s) => !(s.isSelf && s.port === port)));
    } catch {
      // ignore
    }
  };

  return (
    <div className="stage-new-pane">
      <div className="stage-new-inner">
        {!showingSubBots ? (
          <>
            <div className="stage-new-hd">
              <h2>{t('stageNewTab')}</h2>
              <p>{t('stageNewTabSubtitle')}</p>
            </div>
            <div className="stage-launcher-list">
              {items.map((item) => (
                <React.Fragment key={item.id}>
                  <button
                    type="button"
                    className={`stage-launcher-row${item.id === 'browser' && browserLauncherOpen ? ' is-open' : ''}`}
                    onClick={item.onClick}
                  >
                    <span className="stage-launcher-ico">
                      <StageIcon kind={item.kind} />
                    </span>
                    <span className="stage-launcher-main">
                      <span className="stage-launcher-title">{item.title}</span>
                      <span className="stage-launcher-desc">{item.desc}</span>
                    </span>
                    <span className="stage-launcher-chev">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                        <path d={item.id === 'browser' && browserLauncherOpen ? 'm6 9 6 6 6-6' : 'm9 18 6-6-6-6'} />
                      </svg>
                    </span>
                  </button>

                  {item.id === 'browser' && browserLauncherOpen && onOpenBrowser && (
                    <form className="stage-port-launcher" onSubmit={handleOpenManualPort}>
                      <select
                        aria-label={t('intranetForwardRemoteDevice')}
                        value={targetIn}
                        onChange={(e) => setTargetIn(e.target.value)}
                      >
                        {browserDevices.map((d) => (
                          <option key={d.target} value={d.target}>
                            {d.label}
                          </option>
                        ))}
                      </select>
                      <input
                        type="number"
                        className="mono stage-port-in"
                        min={1}
                        max={65535}
                        required
                        aria-label={t('stageOpenPortLabel')}
                        placeholder={t('stagePortInputPh')}
                        value={portIn}
                        onChange={(e) => setPortIn(e.target.value)}
                      />
                      <input
                        type="text"
                        className="mono stage-path-in"
                        aria-label={t('stagePathInputPh')}
                        placeholder={t('stagePathInputPh')}
                        value={pathIn}
                        onChange={(e) => setPathIn(e.target.value)}
                      />
                      <button
                        type="submit"
                        className="btn go"
                        disabled={!portIn.trim()}
                      >
                        {t('stageOpenAction')}
                      </button>
                    </form>
                  )}
                </React.Fragment>
              ))}
            </div>

            {onOpenBrowser && (services.length > 0 || browserLauncherOpen) && (
              <div className="stage-new-tasks">
                <div className="stage-new-sec">
                  <span>{t('stageOnlineWebServices')}</span>
                  <div className="row-inline-sm">
                    <span className="stage-new-sec-cnt">{services.length}</span>
                    <button
                      type="button"
                      className="stage-icon-btn"
                      title={t('refresh')}
                      aria-label={t('refresh')}
                      disabled={loadingServices}
                      onClick={() => void loadServices(true)}
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                        <path d="M21 12a9 9 0 1 1-2.64-6.36" />
                        <polyline points="21 3 21 9 15 9" />
                      </svg>
                    </button>
                  </div>
                </div>

                {services.length === 0 ? (
                  <p className="stage-subbots-empty">{t('intranetNoServices')}</p>
                ) : (
                  <div className="stage-launcher-list">
                    {services.map((svc) => (
                      <div key={svc.id} className="stage-svc-item">
                        <button
                          type="button"
                          className="stage-launcher-row stage-svc-main"
                          onClick={() =>
                            onOpenBrowser({
                              target: svc.target,
                              port: svc.port,
                              deviceName: svc.deviceName,
                              title: svc.title,
                              path: '/',
                            })
                          }
                        >
                          <span className="stage-launcher-ico">
                            <StageIcon kind="browser" />
                          </span>
                          <span className="stage-launcher-main">
                            <span className="stage-launcher-title">
                              {svc.title || `localhost:${svc.port}`}
                            </span>
                            <span className="stage-launcher-desc">
                              {[svc.deviceName, `:${svc.port}`, svc.process].filter(Boolean).join(' · ')}
                            </span>
                          </span>
                          <span className="stage-launcher-chev">
                            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                              <path d="m9 18 6-6-6-6" />
                            </svg>
                          </span>
                        </button>
                        {svc.isSelf && (
                          <button
                            type="button"
                            className="stage-svc-hide"
                            title={t('intranetHidePort')}
                            aria-label={t('intranetHidePort')}
                            onClick={() => void handleHideLocalPort(svc.port)}
                          >
                            ×
                          </button>
                        )}
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}

            {onlineDesktopNodes.length > 0 && (
              <div className="stage-new-tasks">
                <div className="stage-new-sec">
                  <span>{t('stageOnlineScreens')}</span>
                  <span className="stage-new-sec-cnt">{onlineDesktopNodes.length}</span>
                </div>
                <div className="stage-launcher-list">
                  {onlineDesktopNodes.map((n) => (
                    <button
                      key={n.id}
                      type="button"
                      className="stage-launcher-row"
                      onClick={() => onOpenDesktop(n.id, n.name || n.id)}
                    >
                      <span className="stage-launcher-ico">
                        <StageIcon kind="desktop" />
                      </span>
                      <span className="stage-launcher-main">
                        <span className="stage-launcher-title">{n.name || n.id}</span>
                        <span className="stage-launcher-desc">
                          {[n.os, n.arch].filter(Boolean).join(' · ') || n.id}
                        </span>
                      </span>
                      <span className="stage-launcher-chev">
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                          <path d="m9 18 6-6-6-6" />
                        </svg>
                      </span>
                    </button>
                  ))}
                </div>
              </div>
            )}
          </>
        ) : (
          <>
            <div className="stage-subbots-hd">
              <button
                type="button"
                className="stage-subbots-back"
                onClick={() => setShowingSubBots(false)}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="m15 18-6-6 6-6" />
                </svg>
                <span>{t('stageNewTab')}</span>
              </button>
              <div className="stage-new-sec">
                <h2>{t('stageTasksSection')}</h2>
                <span className="stage-new-sec-cnt">{totalSubBots}</span>
              </div>
            </div>

            {totalSubBots === 0 && (
              <p className="stage-subbots-empty">{t('stageSubBotsEmpty')}</p>
            )}

            {orderedRipples.length > 0 && onOpenRipple && (
              <div className="stage-new-tasks">
                <div className="stage-new-sec">
                  <span>{t('stageRipplesSection')}</span>
                  <span className="stage-new-sec-cnt">{orderedRipples.length}</span>
                </div>
                <div className="stage-launcher-list">
                  {orderedRipples.map((rp) => {
                    const live = isRippleActive(rp.status);
                    const statusKey = `rippleStatus_${rp.status}`;
                    const statusLbl =
                      translate(lang, statusKey) === statusKey ? rp.status : t(statusKey);
                    return (
                      <button
                        key={rp.id}
                        type="button"
                        className="stage-launcher-row stage-launcher-task"
                        onClick={() => onOpenRipple(rp)}
                      >
                        <span className="stage-launcher-ico">
                          <StageIcon kind="ripple" />
                        </span>
                        <span className="stage-launcher-main">
                          <span className="stage-launcher-title">{rp.title || rp.id}</span>
                          <span className="stage-launcher-desc">
                            {t('rippleStripSummary', {
                              active: rp.activeCount || 0,
                              waiting: rp.waitingCount || 0,
                              posts: rp.postCount || 0,
                            })}
                          </span>
                        </span>
                        <span className={`task-pill ${live ? 'ok' : 'busy'}`}>
                          {live && <span className="task-dot pulse" />}
                          <span>{statusLbl}</span>
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>
            )}

            {orderedTasks.length > 0 && (
              <div className="stage-new-tasks">
                {orderedRipples.length > 0 && onOpenRipple && (
                  <div className="stage-new-sec">
                    <span>{t('stageTasksSection')}</span>
                    <span className="stage-new-sec-cnt">{orderedTasks.length}</span>
                  </div>
                )}
                <div className="stage-launcher-list">
                  {orderedTasks.map((task) => {
                    const active = isTaskActive(task.status);
                    const tone = taskStatusTone(task.status);
                    const remoteName = resolveRemoteDeviceName(task.deviceId, nodes);
                    const placement = formatTaskPlacement(task, nodes, t);
                    const statusKey = `taskStatus_${task.status}`;
                    const statusLbl =
                      translate(lang, statusKey) === statusKey ? task.status : t(statusKey);
                    const descParts = placement
                      ? placement.isSplit
                        ? [placement.summary, placement.modeLabel, task.harness, statusLbl]
                        : [
                            placement.mode === 'remote_same_peer' ? placement.targetDeviceLabel : '',
                            placement.modeLabel,
                            task.harness,
                            statusLbl,
                          ]
                      : [remoteName || t('taskLocalDevice'), task.harness, statusLbl];
                    return (
                      <button
                        key={task.id}
                        type="button"
                        className="stage-launcher-row stage-launcher-task"
                        onClick={() => onOpenTask(task)}
                      >
                        <span className="stage-launcher-ico">
                          <StageIcon kind="task" />
                        </span>
                        <span className="stage-launcher-main">
                          <span className="stage-launcher-title">{taskDisplayTitle(task)}</span>
                          <span className="stage-launcher-desc" title={placement?.reason}>
                            {descParts.filter(Boolean).join(' · ')}
                          </span>
                        </span>
                        <span className={`task-pill ${tone}`}>
                          {active && <span className="task-dot pulse" />}
                          <span>{statusLbl}</span>
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
};
