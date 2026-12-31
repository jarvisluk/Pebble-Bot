import '../styles/features/panel-settings.css';
import React, { useEffect, useState } from 'react';
import type {
  BotDetail,
  BotStatus,
  BotTask,
  ConfirmOptions,
  NodeInfo,
  PinnedArtifact,
  ResolvedLang,
  ResolvedUIMode,
  SettingsData,
} from '../types';
import {
  DEFAULT_CONTEXT_WINDOW_TOKENS,
  computeCacheThermalState,
  computeContextFillState,
  formatDurationSec,
  formatTokenCount,
  pickLatestSession,
} from '../lib/contextStats';
import { harnessSelectionLabel } from '../lib/harnesses';
import { translate } from '../lib/i18n';
import { shallowPropsEqual } from '../lib/reactMemo';
import { resolveClientUIMode } from '../lib/uiMode';
import { botColor, botThemeVars } from '../lib/theme';
import { BotAvatar } from './BotAvatar';
import { BotPinnedArtifactsSection } from './bot-detail/BotPinnedArtifactsSection';
import { BotRoutinesSection } from './bot-detail/BotRoutinesSection';
import { BotTasksSection } from './bot-detail/BotTasksSection';

interface BotDetailPanelProps {
  open: boolean;
  detail: BotDetail | null;
  bots: BotStatus[];
  tasks: BotTask[];
  pinnedArtifacts?: PinnedArtifact[];
  nodes: NodeInfo[];
  settings: SettingsData | null;
  resolvedUiMode?: ResolvedUIMode;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  routineRefreshSeq: number;
  lang: ResolvedLang;
  onClose: () => void;
  onOpenFullInfo: () => void;
  onOpenDesktopTarget?: (target: string, botId?: string) => void;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onLoadModels: (harness: string, force?: boolean) => Promise<unknown>;
  onTasksLoaded: (botId: string, tasks: BotTask[]) => void;
  onArtifactsLoaded?: (botId: string, items: PinnedArtifact[]) => void;
  onOpenArtifact?: (botId: string, path: string, title?: string) => void;
  onUnpinArtifact?: (botId: string, path: string) => Promise<void>;
  onInspectTask: (taskId: string) => void;
}

const EMPTY_MODEL_NAMES: Record<string, Record<string, string>> = {};
const EMPTY_ARTIFACTS: PinnedArtifact[] = [];

const BotDetailPanelInner: React.FC<BotDetailPanelProps> = ({
  open,
  detail,
  bots,
  tasks,
  pinnedArtifacts = EMPTY_ARTIFACTS,
  nodes,
  settings,
  resolvedUiMode,
  models,
  modelNames = EMPTY_MODEL_NAMES,
  routineRefreshSeq,
  lang,
  onClose,
  onOpenFullInfo,
  onOpenDesktopTarget,
  onToast,
  onConfirm,
  onLoadModels,
  onTasksLoaded,
  onArtifactsLoaded,
  onOpenArtifact,
  onUnpinArtifact,
  onInspectTask,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [nowMs, setNowMs] = useState(() => Date.now());

  const liveBot = detail ? bots.find((b) => b.id === detail.id) : undefined;
  const botSC = detail?.sessionContext ?? liveBot?.sessionContext;
  const effectiveUiMode = resolvedUiMode ?? (settings ? resolveClientUIMode(settings) : undefined);
  const showContextCache = !effectiveUiMode || Boolean(effectiveUiMode.chatFlags?.contextCache ?? effectiveUiMode.categories.usageCost);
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
  const hasDetailThermal = open && showContextCache && Boolean(fill);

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

  const thermal = hasDetailThermal ? computeCacheThermalState(liveSession, fallbackTtlSec, nowMs) : null;

  const botAccentStyle: React.CSSProperties | undefined = detail
    ? botThemeVars(botColor(detail.id, bots, liveBot?.color || detail.color))
    : undefined;

  const currentHarness = liveBot?.harness || detail?.harness || settings?.defaultHarness || 'opencode';
  const currentModel = (liveBot?.model || detail?.model || '').trim();
  const harnessName = harnessSelectionLabel(currentHarness, settings, currentHarness);
  const desktopTarget = (liveBot?.desktopTarget || detail?.desktopTarget || 'local').trim();

  return (
    <aside id="panel" className={`panel${open ? ' open' : ''}`} aria-label={t('botSidebar')} data-bot-scope={botAccentStyle ? '' : undefined} style={botAccentStyle}>
      <div className="panel-hd">
        <h3 id="pTitle">{t('botSidebar')}</h3>
        <div className="side-acts">
          {detail && (
            <button
              type="button"
              id="pOpenFullInfoBtn"
              className="ghost"
              aria-label={t('botOpenFullInfo')}
              title={t('botOpenFullInfo')}
              onClick={onOpenFullInfo}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                <circle cx="12" cy="12" r="9" />
                <path d="M12 16v-4M12 8h.01" />
              </svg>
            </button>
          )}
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
            <button
              type="button"
              className="p-summary-card"
              onClick={onOpenFullInfo}
              title={t('botOpenFullInfo')}
            >
              <BotAvatar id={detail.id} bots={bots} />
              <div className="p-summary-meta">
                <div className="p-summary-title">
                  <span>{liveBot?.name || detail.name}</span>
                  {(liveBot?.tag || detail.tag) && (
                    <span className="bot-tag">{liveBot?.tag || detail.tag}</span>
                  )}
                </div>
                <div className="p-summary-sub">
                  {harnessName}
                  {currentModel ? ` · ${currentModel}` : ''}
                </div>
              </div>
              <svg
                className="p-summary-chev"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <path d="m9 18 6-6-6-6" />
              </svg>
            </button>

            <div className="stats">
              <div className="stat">
                <b id="pTurns">{liveSession?.turnCount || 0}</b>
                <span>{t('statTurns')}</span>
              </div>
              <div className="stat">
                <b id="pCost">${(liveSession?.totalCostUsd || 0).toFixed(2)}</b>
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

            {onOpenDesktopTarget && (
              <div className="p-desk-card">
                <div className="p-desk-meta">
                  <span className="p-desk-title">{t('remoteDesktop')}</span>
                  <span className="p-desk-target">{desktopTarget === 'local' ? (settings?.node?.name || settings?.onboarding?.deviceName || t('deskBindDefault')) : desktopTarget.replace(/^host:/, '')}</span>
                </div>
                <button
                  type="button"
                  className="mp"
                  onClick={() => {
                    onClose();
                    onOpenDesktopTarget(desktopTarget, detail.id);
                  }}
                >
                  {t('openDesktop')}
                </button>
              </div>
            )}

            {onOpenArtifact && onUnpinArtifact && onArtifactsLoaded && (
              <BotPinnedArtifactsSection
                open={open}
                botId={detail.id}
                artifacts={pinnedArtifacts}
                lang={lang}
                onArtifactsLoaded={onArtifactsLoaded}
                onOpenArtifact={(bid, path, title) => {
                  onClose();
                  onOpenArtifact(bid, path, title);
                }}
                onUnpinArtifact={onUnpinArtifact}
              />
            )}

            <BotRoutinesSection
              open={open}
              botId={detail.id}
              botHarness={currentHarness}
              botModel={currentModel}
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
          </div>
        )}
      </div>
    </aside>
  );
};

export const BotDetailPanel = React.memo(BotDetailPanelInner, (prev, next) => {
  if (!prev.open && !next.open) return true;
  if (prev.open !== next.open) return false;
  return shallowPropsEqual(prev, next);
});
