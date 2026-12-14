import React, { useEffect, useState } from 'react';
import type {
  BotDetail,
  BotStatus,
  BotTask,
  BotUpdate,
  ConfirmOptions,
  DesktopTarget,
  NodeInfo,
  PermissionMode,
  ProjectSummary,
  ResolvedLang,
  SessionContextConfig,
  SettingsData,
} from '../types';
import { api, fetchProjects, updateBot } from '../lib/api';
import {
  ALL_PERMISSION_MODES,
  clampPermissionMode,
  harnessSupportsNativeSandbox,
  resolveHarnessPermissionModes,
} from '../lib/composerModel';
import {
  DEFAULT_CONTEXT_WINDOW_TOKENS,
  computeCacheThermalState,
  computeContextFillState,
  formatDurationSec,
  formatTokenCount,
  pickLatestSession,
} from '../lib/contextStats';
import { translate } from '../lib/i18n';
import { shallowPropsEqual } from '../lib/reactMemo';
import { botColor, contrastText } from '../lib/theme';
import { BotAppearancePicker } from './BotAppearancePicker';
import { BotAvatar } from './BotAvatar';
import {
  BotAllowedProjectsSection,
  areAllowedProjectsEqual,
  normalizeAllowedProjects,
  type AllowedProjectsMode,
} from './bot-detail/BotAllowedProjectsSection';
import { BotMemorySection } from './bot-detail/BotMemorySection';
import { BotRoutinesSection } from './bot-detail/BotRoutinesSection';
import { BotTasksSection } from './bot-detail/BotTasksSection';
import { BotTechDetailsSection } from './bot-detail/BotTechDetailsSection';

interface BotDetailPanelProps {
  open: boolean;
  detail: BotDetail | null;
  bots: BotStatus[];
  tasks: BotTask[];
  nodes: NodeInfo[];
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  routineRefreshSeq: number;
  lang: ResolvedLang;
  canBindDesktop?: boolean;
  canIsolateBrowser?: boolean;
  onClose: () => void;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onBotUpdated: (st: BotStatus) => void;
  onBotDeleted: (id: string) => void;
  onReloadBots: () => Promise<void>;
  onLoadModels: (harness: string, force?: boolean) => Promise<unknown>;
  onRefreshDetail: (id: string) => Promise<void>;
  onTasksLoaded: (botId: string, tasks: BotTask[]) => void;
  onInspectTask: (taskId: string) => void;
  onSettingsUpdated?: (s: SettingsData) => void;
  onOpenFiles?: (botId: string) => void;
}

const EMPTY_MODEL_NAMES: Record<string, Record<string, string>> = {};

const BotDetailPanelInner: React.FC<BotDetailPanelProps> = ({
  open,
  detail,
  bots,
  tasks,
  nodes,
  settings,
  models,
  modelNames = EMPTY_MODEL_NAMES,
  routineRefreshSeq,
  lang,
  canBindDesktop = true,
  canIsolateBrowser = true,
  onClose,
  onToast,
  onConfirm,
  onBotUpdated,
  onBotDeleted,
  onReloadBots,
  onLoadModels,
  onRefreshDetail,
  onTasksLoaded,
  onInspectTask,
  onSettingsUpdated,
  onOpenFiles,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const [editName, setEditName] = useState('');
  const [editTag, setEditTag] = useState('');
  const [editDesc, setEditDesc] = useState('');
  const [editAvatar, setEditAvatar] = useState('');
  const [editColor, setEditColor] = useState('');
  const [appearanceOpen, setAppearanceOpen] = useState(false);
  const [editPrivate, setEditPrivate] = useState(false);
  const [editHarness, setEditHarness] = useState('opencode');
  const [editModel, setEditModel] = useState('');
  const [editDesktopTarget, setEditDesktopTarget] = useState('');
  const [editProjectTarget, setEditProjectTarget] = useState('');
  const [editBrowserMode, setEditBrowserMode] = useState('');
  const [editPermissionMode, setEditPermissionMode] = useState<PermissionMode>('auto');
  const [editWorkspaceSandbox, setEditWorkspaceSandbox] = useState(false);
  const [editRecentMessages, setEditRecentMessages] = useState('');
  const [desktopTargets, setDesktopTargets] = useState<DesktopTarget[]>([]);
  const [projects, setProjects] = useState<ProjectSummary[]>([]);
  const [editProjectsMode, setEditProjectsMode] = useState<AllowedProjectsMode>('all');
  const [editAllowedProjects, setEditAllowedProjects] = useState<string[]>([]);
  const [editInst, setEditInst] = useState('');
  const [editErr, setEditErr] = useState('');
  const [editSaving, setEditSaving] = useState(false);
  const [nowMs, setNowMs] = useState(() => Date.now());

  const liveBot = detail ? bots.find((b) => b.id === detail.id) : undefined;
  const botSC = detail?.sessionContext ?? liveBot?.sessionContext;
  const showContextStats =
    botSC?.showContextStats ?? Boolean(settings?.sessionContext?.showContextStats);
  const fallbackTtlSec =
    botSC?.fallbackTtlSec && botSC.fallbackTtlSec > 0
      ? botSC.fallbackTtlSec
      : settings?.sessionContext?.fallbackTtlSec || 300;
  const effectiveContextWindow =
    botSC?.contextWindowTokens && botSC.contextWindowTokens > 0
      ? botSC.contextWindowTokens
      : settings?.sessionContext?.contextWindowTokens || DEFAULT_CONTEXT_WINDOW_TOKENS;
  const liveSession = pickLatestSession(liveBot?.session, detail?.session);
  const fill = open ? computeContextFillState(liveSession, effectiveContextWindow) : null;
  const hasDetailThermal = open && showContextStats && Boolean(fill);

  useEffect(() => {
    if (!hasDetailThermal) return;
    setNowMs(Date.now());
    const tick = () => {
      if (!document.hidden) setNowMs(Date.now());
    };
    const id = window.setInterval(tick, 15000);
    document.addEventListener('visibilitychange', tick);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', tick);
    };
  }, [hasDetailThermal, detail?.id, liveSession?.lastCacheTouchAt, liveSession?.lastContextTokens]);

  const thermal = hasDetailThermal
    ? computeCacheThermalState(liveSession, fallbackTtlSec, nowMs)
    : null;

  const loadDesktopTargets = async () => {
    try {
      const d = await api<{ targets?: DesktopTarget[] }>('/api/desktop/targets');
      setDesktopTargets(d.targets || []);
    } catch {}
  };

  const loadProjects = async () => {
    try {
      const list = await fetchProjects();
      setProjects(list);
    } catch {}
  };

  useEffect(() => {
    if (!open || !detail) return;
    setAppearanceOpen(false);
    void loadDesktopTargets();
    void loadProjects();
    if (detail.harness) void onLoadModels(detail.harness);
  }, [open, detail?.id]);

  const origAllowedProjectsKey = normalizeAllowedProjects(detail?.allowedProjects).join('\u0000');

  useEffect(() => {
    if (!open || !detail) return;
    setEditName(detail.name || '');
    setEditTag(detail.tag || '');
    setEditDesc(detail.description || '');
    setEditAvatar(detail.avatar || '');
    setEditColor(detail.color || '');
    setEditPrivate(Boolean(detail.privateSessions));
    setEditHarness(detail.harness || settings?.defaultHarness || 'opencode');
    setEditModel((detail.modelInherited ? '' : detail.model || '').trim());
    setEditDesktopTarget(detail.desktopTarget || '');
    setEditProjectTarget(detail.projectTarget || '');
    setEditBrowserMode(detail.browserMode || '');
    setEditPermissionMode(clampPermissionMode(detail.permissionMode || 'auto', ALL_PERMISSION_MODES));
    setEditWorkspaceSandbox(Boolean(detail.workspaceSandbox));
    setEditRecentMessages(
      typeof detail.sessionContext?.recentMessages === 'number'
        ? String(detail.sessionContext.recentMessages)
        : ''
    );
    const origAllowed = normalizeAllowedProjects(detail.allowedProjects);
    setEditAllowedProjects(origAllowed);
    setEditProjectsMode(origAllowed.length > 0 ? 'selected' : 'all');
    setEditInst(detail.instructions || '');
    setEditErr('');
  }, [
    open,
    detail?.id,
    detail?.name,
    detail?.tag,
    detail?.description,
    detail?.avatar,
    detail?.color,
    detail?.privateSessions,
    detail?.harness,
    detail?.model,
    detail?.modelInherited,
    detail?.desktopTarget,
    detail?.projectTarget,
    detail?.browserMode,
    detail?.permissionMode,
    detail?.workspaceSandbox,
    detail?.sessionContext?.recentMessages,
    origAllowedProjectsKey,
    detail?.instructions,
  ]);

  const botAccentStyle: React.CSSProperties | undefined = detail
    ? ({
        '--bot-accent': botColor(detail.id, bots, editColor),
        '--bot-accent-text': contrastText(botColor(detail.id, bots, editColor)),
      } as React.CSSProperties)
    : undefined;

  const harnessLabel = (id?: string) =>
    settings?.harnesses.find((h) => h.id === id)?.label || id || 'opencode';

  const resolveBotDefaultModel = (g: string, h: string) => {
    if (!g) return '';
    if (!g.includes('/')) return g;
    return h === '' || h === 'opencode' || h === 'pi' ? g : '';
  };

  const origModel = detail ? (detail.modelInherited ? '' : detail.model || '').trim() : '';
  const origHarness = detail?.harness || settings?.defaultHarness || 'opencode';
  const origPermissionMode = clampPermissionMode(detail?.permissionMode || 'auto', ALL_PERMISSION_MODES);
  const sandboxSupported = harnessSupportsNativeSandbox(editHarness, settings?.harnesses);
  const effectiveWorkspaceSandbox = sandboxSupported && editWorkspaceSandbox;
  const origRecentMessages =
    typeof detail?.sessionContext?.recentMessages === 'number'
      ? String(detail.sessionContext.recentMessages)
      : '';
  const origAllowedProjects = normalizeAllowedProjects(detail?.allowedProjects);
  const effectiveAllowedProjects =
    editProjectsMode === 'selected' ? normalizeAllowedProjects(editAllowedProjects) : [];
  const allowedProjectsChanged = !areAllowedProjectsEqual(
    origAllowedProjects,
    effectiveAllowedProjects
  );

  const isDirty = Boolean(
    detail &&
      (editName !== (detail.name || '') ||
        editTag !== (detail.tag || '') ||
        editDesc !== (detail.description || '') ||
        editAvatar !== (detail.avatar || '') ||
        editColor !== (detail.color || '') ||
        editPrivate !== Boolean(detail.privateSessions) ||
        editHarness !== origHarness ||
        editModel.trim() !== origModel ||
        (canBindDesktop && editDesktopTarget !== (detail.desktopTarget || '')) ||
        editProjectTarget !== (detail.projectTarget || '') ||
        (canIsolateBrowser && editBrowserMode !== (detail.browserMode || '')) ||
        editPermissionMode !== origPermissionMode ||
        effectiveWorkspaceSandbox !== Boolean(detail.workspaceSandbox) ||
        editRecentMessages.trim() !== origRecentMessages ||
        allowedProjectsChanged ||
        editInst !== (detail.instructions || ''))
  );

  const saveEdit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!detail) return;
    const name = editName.trim();
    if (!name) {
      setEditErr(t('nameRequired'));
      return;
    }
    const rawRecent = editRecentMessages.trim();
    const recentChanged = rawRecent !== origRecentMessages;
    let parsedRecent: number | null = null;
    if (recentChanged && rawRecent !== '') {
      const n = Number.parseInt(rawRecent, 10);
      if (!Number.isFinite(n) || n < 0 || n > 100) {
        setEditErr(t('sessionContextRecentRangeErr'));
        return;
      }
      parsedRecent = n;
    }
    setEditSaving(true);
    setEditErr('');
    try {
      const body: BotUpdate = {
        name,
        tag: editTag.trim(),
        description: editDesc.trim(),
        avatar: editAvatar,
        color: editColor,
        harness: editHarness,
        model: editModel.trim(),
        instructions: editInst,
        privateSessions: editPrivate,
      };
      if (canBindDesktop) body.desktopTarget = editDesktopTarget;
      body.projectTarget = editProjectTarget;
      if (canIsolateBrowser) body.browserMode = editBrowserMode;
      const supportedModes = resolveHarnessPermissionModes(editHarness, settings?.harnesses);
      body.permissionMode = clampPermissionMode(editPermissionMode, supportedModes);
      body.workspaceSandbox = effectiveWorkspaceSandbox;
      if (allowedProjectsChanged) {
        body.allowedProjects = effectiveAllowedProjects;
      }
      if (recentChanged) {
        const existing = detail.sessionContext;
        const kept: SessionContextConfig = {};
        if (existing?.autoRotate !== undefined) kept.autoRotate = existing.autoRotate;
        if (existing?.minRotateTokens !== undefined && existing.minRotateTokens > 0) {
          kept.minRotateTokens = existing.minRotateTokens;
        }
        if (existing?.seedMaxChars !== undefined && existing.seedMaxChars > 0) {
          kept.seedMaxChars = existing.seedMaxChars;
        }
        if (existing?.fallbackTtlSec !== undefined && existing.fallbackTtlSec > 0) {
          kept.fallbackTtlSec = existing.fallbackTtlSec;
        }
        if (existing?.showContextStats !== undefined) {
          kept.showContextStats = existing.showContextStats;
        }
        if (existing?.contextWindowTokens !== undefined && existing.contextWindowTokens > 0) {
          kept.contextWindowTokens = existing.contextWindowTokens;
        }
        if (existing?.autoCompact !== undefined) {
          kept.autoCompact = existing.autoCompact;
        }
        if (
          existing?.autoCompactThresholdPct !== undefined &&
          existing.autoCompactThresholdPct > 0
        ) {
          kept.autoCompactThresholdPct = existing.autoCompactThresholdPct;
        }
        if (existing?.autoCompactHarnesses !== undefined) {
          kept.autoCompactHarnesses = existing.autoCompactHarnesses;
        }
        if (rawRecent === '') {
          if (Object.keys(kept).length > 0) {
            body.sessionContext = kept;
          } else {
            body.clearSessionContext = true;
          }
        } else if (parsedRecent !== null) {
          body.sessionContext = { ...kept, recentMessages: parsedRecent };
        }
      }
      const st = await updateBot(detail.id, body);
      onBotUpdated(st);
      await onRefreshDetail(detail.id);
      onToast(t('saved'));
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') setEditErr(err.message);
    } finally {
      setEditSaving(false);
    }
  };

  return (
    <aside id="panel" className={`panel${open ? ' open' : ''}`} aria-label={t('botDetails')} style={botAccentStyle}>
      <div className="panel-hd">
        <h3 id="pTitle">{t('details')}</h3>
        <div className="side-acts">
          <button
            type="button"
            className="ghost"
            aria-label={t('close')}
            title={t('close')}
            onClick={onClose}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
              <path d="M6 6l12 12M18 6 6 18" />
            </svg>
          </button>
        </div>
      </div>

      <div className="panel-b">
        {detail && (
          <div id="pView">
            <div className="p-hero">
              <button
                type="button"
                id="pAv"
                className="p-av-btn"
                aria-label={t('appearance')}
                aria-expanded={appearanceOpen}
                onClick={() => setAppearanceOpen((v) => !v)}
              >
                <BotAvatar id={detail.id} bots={bots} avatar={editAvatar} color={editColor} />
              </button>
              <button
                type="button"
                id="pAppearToggle"
                className={`mp mb-6${appearanceOpen ? ' go' : ''}`}
                onClick={() => setAppearanceOpen((v) => !v)}
              >
                {t('appearance')}
              </button>
              {appearanceOpen && (
                <BotAppearancePicker
                  botId={detail.id}
                  bots={bots}
                  avatar={editAvatar}
                  color={editColor}
                  lang={lang}
                  onAvatarChange={setEditAvatar}
                  onColorChange={setEditColor}
                />
              )}
              <input
                id="pName"
                className="p-hero-name"
                value={editName}
                onChange={(e) => setEditName(e.target.value)}
                aria-label={t('name')}
              />
              <input
                id="pTag"
                className="p-hero-tag"
                value={editTag}
                maxLength={16}
                placeholder={t('botTagPh')}
                onChange={(e) => setEditTag(e.target.value.replace(/[\r\n\t]+/g, ' '))}
                aria-label={t('botTag')}
              />
              <input
                id="pDesc"
                className="p-hero-desc"
                value={editDesc}
                placeholder={t('descPh')}
                onChange={(e) => setEditDesc(e.target.value)}
                aria-label={t('descOptional')}
              />
            </div>
            <div className="stats">
              <div className="stat">
                <b id="pTurns">{detail.session?.turnCount || 0}</b>
                <span>{t('statTurns')}</span>
              </div>
              <div className="stat">
                <b id="pCost">${(detail.session?.totalCostUsd || 0).toFixed(2)}</b>
                <span>{t('statCost')}</span>
              </div>
              <div className="stat">
                <b id="pState">
                  {liveBot?.compacting || detail.compacting
                    ? t('compacting')
                    : liveBot?.busy || detail.busy
                      ? t('busy')
                      : t('idle')}
                </b>
                <span>{t('statState')}</span>
              </div>
            </div>
            {fill && (
              <div id="pContextRow" className="p-ctx-block">
                <div className="p-ctx-top">
                  <span className="p-ctx-lbl">{t('ctxUsageLabel')}</span>
                  <div className="p-ctx-val">
                    <span className={`p-ctx-tokens p-ctx-lvl-${fill.level}`}>
                      {formatTokenCount(fill.usedTokens)} / {formatTokenCount(fill.windowTokens)} · {fill.pct}%
                    </span>
                    {thermal && (
                      <span
                        className={`ctx-pill ${thermal.isHot ? 'hot' : 'cold'}`}
                        title={
                          thermal.isHot
                            ? t('ctxThermalHotTitle', {
                                tokens: formatTokenCount(thermal.contextTokens),
                                rem: formatDurationSec(thermal.remainingSec),
                                ttl: formatDurationSec(thermal.ttlSec),
                              })
                            : t('ctxThermalColdTitle', {
                                tokens: formatTokenCount(thermal.contextTokens),
                                ttl: formatDurationSec(thermal.ttlSec),
                              })
                        }
                      >
                        <span className="ctx-pill-dot" aria-hidden="true" />
                        <span>
                          {thermal.isHot
                            ? t('ctxCacheHotRemaining', { rem: formatDurationSec(thermal.remainingSec) })
                            : t('ctxCacheColdLabel')}
                        </span>
                      </span>
                    )}
                  </div>
                </div>
                <div
                  className="p-ctx-bar"
                  role="progressbar"
                  aria-valuenow={fill.pct}
                  aria-valuemin={0}
                  aria-valuemax={100}
                  aria-label={t('ctxUsageLabel')}
                >
                  <div
                    className={`p-ctx-bar-fill lvl-${fill.level}`}
                    style={{ width: `${Math.round(fill.fillRatio * 100)}%` }}
                  />
                </div>
              </div>
            )}

            <BotMemorySection
              open={open}
              botId={detail.id}
              lang={lang}
              onToast={onToast}
            />

            <BotRoutinesSection
              open={open}
              botId={detail.id}
              botHarness={liveBot?.harness || detail.harness || ''}
              botModel={liveBot?.model || detail.model || ''}
              settings={settings}
              models={models}
              modelNames={modelNames}
              routineRefreshSeq={routineRefreshSeq}
              lang={lang}
              onToast={onToast}
              onConfirm={onConfirm}
              onLoadModels={onLoadModels}
              onInspectTask={onInspectTask}
            />

            <BotTasksSection
              open={open}
              detail={detail}
              tasks={tasks}
              nodes={nodes}
              lang={lang}
              onTasksLoaded={onTasksLoaded}
              onInspectTask={onInspectTask}
            />

            <BotAllowedProjectsSection
              mode={editProjectsMode}
              selectedIds={editAllowedProjects}
              projects={projects}
              lang={lang}
              disabled={editSaving}
              onChangeMode={setEditProjectsMode}
              onChangeSelectedIds={setEditAllowedProjects}
            />

            <BotTechDetailsSection
              open={open}
              detail={detail}
              settings={settings}
              models={models}
              modelNames={modelNames}
              desktopTargets={desktopTargets}
              projects={projects}
              editHarness={editHarness}
              editModel={editModel}
              editDesktopTarget={editDesktopTarget}
              editProjectTarget={editProjectTarget}
              editBrowserMode={editBrowserMode}
              editPermissionMode={editPermissionMode}
              editWorkspaceSandbox={editWorkspaceSandbox}
              editRecentMessages={editRecentMessages}
              editPrivate={editPrivate}
              editInst={editInst}
              canBindDesktop={canBindDesktop}
              canIsolateBrowser={canIsolateBrowser}
              lang={lang}
              onChangeHarness={setEditHarness}
              onChangeModel={setEditModel}
              onChangeDesktopTarget={setEditDesktopTarget}
              onChangeProjectTarget={setEditProjectTarget}
              onChangeBrowserMode={setEditBrowserMode}
              onChangePermissionMode={setEditPermissionMode}
              onChangeWorkspaceSandbox={setEditWorkspaceSandbox}
              onChangeRecentMessages={setEditRecentMessages}
              onChangePrivate={setEditPrivate}
              onChangeInst={setEditInst}
              onLoadModels={onLoadModels}
              onOpenFiles={onOpenFiles}
            />
          </div>
        )}
      </div>

      {editErr && (
        <div id="peErr" className="msg-err mt-6">
          {editErr}
        </div>
      )}

      <div className="panel-f">
        <div id="pViewFoot" className="panel-foot-row">
          <button
            type="button"
            id="pReset"
            className="btn"
            onClick={() => {
              if (!detail) return;
              onClose();
              onConfirm({
                title: t('resetSessionTitle'),
                text: t('resetSessionDesc', { name: detail.name }),
                okText: t('resetBtn'),
                onOk: async () => {
                  await api(`/api/bots/${encodeURIComponent(detail.id)}/reset`, { method: 'POST' });
                  onToast(t('newSessionStarted'));
                  await onReloadBots();
                },
              });
            }}
          >
            {t('resetSession')}
          </button>
          {isDirty ? (
            <button
              type="button"
              id="peSave"
              className="btn go"
              disabled={editSaving}
              onClick={() => void saveEdit()}
            >
              {t('save')}
            </button>
          ) : (
            <button
              type="button"
              id="pDelete"
              className="btn ghost-bad"
              disabled={bots.length <= 1 || Boolean(detail?.isPrimary)}
              title={detail?.isPrimary ? t('primaryBotCannotDelete') : bots.length <= 1 ? t('keepOneBot') : ''}
              onClick={() => {
                if (!detail || bots.length <= 1 || detail.isPrimary) return;
                onConfirm({
                  title: t('deleteBotTitle', { name: detail.name }),
                  text: t('deleteBotDesc'),
                  okText: t('confirmDelete'),
                  okClass: 'bad',
                  onOk: async () => {
                    await api(`/api/bots/${encodeURIComponent(detail.id)}`, { method: 'DELETE' });
                    onClose();
                    onBotDeleted(detail.id);
                    onToast(t('deletedBot'));
                  },
                });
              }}
            >
              {t('deleteBot')}
            </button>
          )}
        </div>
      </div>
    </aside>
  );
};

export const BotDetailPanel = React.memo(BotDetailPanelInner, (prev, next) => {
  if (!prev.open && !next.open) return true;
  if (prev.open !== next.open) return false;
  return shallowPropsEqual(prev, next);
});
