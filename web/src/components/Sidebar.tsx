import React, { useEffect, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  ChatMessage,
  DesktopTarget,
  PendingApproval,
  PendingQuestion,
  PendingSecretRequest,
  ResolvedLang,
  SettingsTab,
  TakeoverRequest,
} from '../types';
import { safeHttpsUrl } from '../lib/api';
import { translate } from '../lib/i18n';
import type { ViewDir, ViewState } from '../lib/useViewTransition';
import { SidebarBotList } from './SidebarBotList';
import { isSelfControlDesktopTarget } from './desktop/desktopV2Protocol';

interface SidebarProps {
  open: boolean;
  view: 'chat' | 'settings';
  chatViewState: ViewState;
  settingsViewState: ViewState;
  viewDir: ViewDir;
  viewAnim: boolean;
  settingsTab: SettingsTab;
  bots: BotStatus[];
  activeBotId: string | null;
  lastMessages: Record<string, ChatMessage>;
  unread: Record<string, number>;
  toolUse: Record<string, string>;
  takeovers: TakeoverRequest[];
  approvals: PendingApproval[];
  questions: PendingQuestion[];
  secrets: PendingSecretRequest[];
  filter: string;
  lang: ResolvedLang;
  deskOpen?: boolean;
  desktopTargets?: DesktopTarget[];
  selfHostId?: string;
  clientSameHost?: boolean;
  connecting?: boolean;
  connError?: string;
  onRetryConnect?: () => void;
  compatNotice?: { required: boolean; text: string } | null;
  updateNotice?: { version: string; url: string; text: string } | null;
  filterInputRef: React.RefObject<HTMLInputElement | null>;
  onFilterChange: (v: string) => void;
  onDismissCompatNotice?: () => void;
  onDismissUpdateNotice?: () => void;
  onSelectBot: (id: string) => void;
  onOpenCreate: () => void;
  onCollapse: () => void;
  onOpenDesktop: () => void;
  onOpenStandaloneDesktop?: (target: string) => void;
  onOpenStandaloneDesktopGrid?: () => void;
  onToggleSettings: () => void;
  onOpenRoutines: () => void;
  onBackToChat: () => void;
  onSwitchSettingsTab: (tab: SettingsTab) => void;
  serverPinnedBots?: string[];
  serverPinnedBotsUpdatedAt?: string;
  settingsLoaded?: boolean;
  pinnedSyncInFlight?: boolean;
  onSyncPinnedBots?: (pinnedIds: string[]) => void;
}

const EMPTY_DESKTOP_TARGETS: DesktopTarget[] = [];

const SidebarInner: React.FC<SidebarProps> = ({
  open,
  view,
  chatViewState,
  settingsViewState,
  viewDir,
  viewAnim,
  settingsTab,
  bots,
  activeBotId,
  lastMessages,
  unread,
  toolUse,
  takeovers,
  approvals,
  questions,
  secrets,
  filter,
  lang,
  deskOpen = false,
  desktopTargets = EMPTY_DESKTOP_TARGETS,
  selfHostId = '',
  clientSameHost,
  connecting = false,
  connError = '',
  onRetryConnect,
  compatNotice,
  updateNotice,
  filterInputRef,
  onFilterChange,
  onDismissCompatNotice,
  onDismissUpdateNotice,
  onSelectBot,
  onOpenCreate,
  onCollapse,
  onOpenDesktop,
  onOpenStandaloneDesktop,
  onOpenStandaloneDesktopGrid,
  onToggleSettings,
  onOpenRoutines,
  onBackToChat,
  onSwitchSettingsTab,
  serverPinnedBots,
  serverPinnedBotsUpdatedAt,
  settingsLoaded,
  pinnedSyncInFlight,
  onSyncPinnedBots,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const safeUpdateUrl = safeHttpsUrl(updateNotice?.url);
  const totalRoutineErrors = bots.reduce((sum, b) => sum + (b.routineErrorCount || 0), 0);
  const [deskMenuOpen, setDeskMenuOpen] = useState(false);
  const deskMenuWrapRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!deskMenuOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      if (!deskMenuWrapRef.current?.contains(e.target as Node)) {
        setDeskMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setDeskMenuOpen(false);
      }
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [deskMenuOpen]);

  const takeoverTargetSet = useMemo(() => {
    const s = new Set<string>();
    for (const item of takeovers) {
      s.add((item.target || '').trim() || 'local');
    }
    return s;
  }, [takeovers]);

  const sortedDesktopTargets = useMemo(() => {
    return [...desktopTargets].sort((a, b) => {
      const aTake = takeoverTargetSet.has(a.id) ? 1 : 0;
      const bTake = takeoverTargetSet.has(b.id) ? 1 : 0;
      if (aTake !== bTake) return bTake - aTake;
      const aSelf = isSelfControlDesktopTarget(a.id, { selfHostId, clientSameHost, targets: desktopTargets }) ? 1 : 0;
      const bSelf = isSelfControlDesktopTarget(b.id, { selfHostId, clientSameHost, targets: desktopTargets }) ? 1 : 0;
      return aSelf - bSelf;
    });
  }, [clientSameHost, desktopTargets, selfHostId, takeoverTargetSet]);

  const listBanners = useMemo(
    () => (
      <>
        {(connecting || connError) && (
          <div className={`note compat-note${connError ? ' compat-note-warn' : ''}`} data-testid="connection-banner">
            <div className="compat-note-row">
              <span>
                {connError
                  ? connError === 'failed'
                    ? translate(lang, 'offline')
                    : connError
                  : translate(lang, 'desktopSetupStarting')}
              </span>
              {connError && onRetryConnect && (
                <button type="button" className="mp" onClick={onRetryConnect}>
                  {translate(lang, 'retryConnect')}
                </button>
              )}
            </div>
          </div>
        )}
        {compatNotice && (
          <div className={`note compat-note${compatNotice.required ? ' compat-note-warn' : ''}`}>
            <div className="compat-note-row">
              <span>{compatNotice.text}</span>
              {!compatNotice.required && onDismissCompatNotice && (
                <button type="button" className="mp" onClick={onDismissCompatNotice}>
                  {translate(lang, 'dismiss')}
                </button>
              )}
            </div>
          </div>
        )}
        {updateNotice && (
          <div className="note compat-note">
            <div className="compat-note-row">
              <span>{updateNotice.text}</span>
              <div className="row-inline-sm">
                {safeUpdateUrl && (
                  <a
                    className="mp go"
                    href={safeUpdateUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    {translate(lang, 'updateBannerView')}
                  </a>
                )}
                {onDismissUpdateNotice && (
                  <button type="button" className="mp" onClick={onDismissUpdateNotice}>
                    {translate(lang, 'dismiss')}
                  </button>
                )}
              </div>
            </div>
          </div>
        )}
        {totalRoutineErrors > 0 && (
          <div className="note compat-note compat-note-warn" data-testid="routine-errors-banner">
            <div className="compat-note-row">
              <span>{translate(lang, 'rtBannerErrors', { n: totalRoutineErrors })}</span>
              <button type="button" className="mp" onClick={onOpenRoutines}>
                {translate(lang, 'updateBannerView')}
              </button>
            </div>
          </div>
        )}
      </>
    ),
    [
      connecting,
      connError,
      lang,
      onRetryConnect,
      compatNotice,
      onDismissCompatNotice,
      updateNotice,
      safeUpdateUrl,
      onDismissUpdateNotice,
      totalRoutineErrors,
      onOpenRoutines,
    ]
  );

  return (
    <aside id="side" className={`side${open ? ' open' : ''}`}>
      <div className="view-deck">
        <div
          id="sideChat"
          className="side-pane view-pane"
          hidden={chatViewState === 'hidden'}
          aria-hidden={chatViewState !== 'active'}
          data-view-state={chatViewState}
          data-view-dir={viewDir}
          data-view-anim={viewAnim ? '1' : '0'}
        >
        <div className="side-hd">
          <h2>
            Bots<span id="botCount">{bots.length || ''}</span>
          </h2>
          <div className="side-acts">
            <button
              id="openCreate"
              type="button"
              className="ghost"
              aria-label={t('newBot')}
              title={t('newBot')}
              onClick={onOpenCreate}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round">
                <path d="M12 5v14M5 12h14" />
              </svg>
            </button>
            <button
              id="collapseSideBtn"
              type="button"
              className="ghost"
              aria-label={t('collapseSide')}
              title={t('collapseSideTitle')}
              onClick={onCollapse}
            >
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.9"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <rect x="3" y="4" width="18" height="16" rx="4" />
                <path d="M9 4v16" />
              </svg>
            </button>
          </div>
        </div>
        <SidebarBotList
          bots={bots}
          activeBotId={activeBotId}
          lastMessages={lastMessages}
          unread={unread}
          toolUse={toolUse}
          takeovers={takeovers}
          approvals={approvals}
          questions={questions}
          secrets={secrets}
          filter={filter}
          lang={lang}
          connecting={connecting}
          connError={connError}
          filterInputRef={filterInputRef}
          onFilterChange={onFilterChange}
          onSelectBot={onSelectBot}
          serverPinnedBots={serverPinnedBots}
          serverPinnedBotsUpdatedAt={serverPinnedBotsUpdatedAt}
          settingsLoaded={settingsLoaded}
          pinnedSyncInFlight={pinnedSyncInFlight}
          onSyncPinnedBots={onSyncPinnedBots}
          banners={listBanners}
        />
      </div>

      <div
        id="sideSettings"
        className="side-pane view-pane"
        hidden={settingsViewState === 'hidden'}
        aria-hidden={settingsViewState !== 'active'}
        data-view-state={settingsViewState}
        data-view-dir={viewDir}
        data-view-anim={viewAnim ? '1' : '0'}
      >
        <div className="side-hd">
          <h2>{t('settings')}</h2>
        </div>
        <button type="button" id="settingsBack" className="snav-item snav-back" onClick={onBackToChat}>
          <svg
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeLinejoin="round"
          >
            <path d="M15 18l-6-6 6-6" />
          </svg>
          <span>{t('backToChat')}</span>
        </button>
        <nav id="settingsTabs" className="list" role="tablist" aria-label={t('settingsTabs')}>
          <div className="snav-group">{t('settingsGroupApp')}</div>
          <button
            type="button"
            className={`snav-item${settingsTab === 'general' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'general'}
            data-stab="general"
            onClick={() => onSwitchSettingsTab('general')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <path d="M4 7h16M4 17h16M9 5v4M15 15v4" />
            </svg>
            <span>{t('tabGeneral')}</span>
          </button>
          <div className="snav-group">{t('settingsGroupAgent')}</div>
          <button
            type="button"
            className={`snav-item${settingsTab === 'models' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'models'}
            data-stab="models"
            onClick={() => onSwitchSettingsTab('models')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <path d="M12 2 2 7l10 5 10-5-10-5z" />
              <path d="m2 12 10 5 10-5" />
              <path d="m2 17 10 5 10-5" />
            </svg>
            <span>{t('tabModels')}</span>
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'context' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'context'}
            data-stab="context"
            onClick={() => onSwitchSettingsTab('context')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <path d="M3 12a9 9 0 0 1 15-6.7L21 8" />
              <path d="M21 3v5h-5" />
              <path d="M21 12a9 9 0 0 1-15 6.7L3 16" />
              <path d="M8 16H3v5" />
            </svg>
            <span>{t('tabContext')}</span>
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'memory' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'memory'}
            data-stab="memory"
            onClick={() => onSwitchSettingsTab('memory')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H19a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H6.5a1 1 0 0 1 0-5H20" />
            </svg>
            <span>{t('tabMemory')}</span>
          </button>
          <div className="snav-group">{t('settingsGroupWorkspace')}</div>
          <button
            type="button"
            className={`snav-item${settingsTab === 'projects' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'projects'}
            data-stab="projects"
            onClick={() => onSwitchSettingsTab('projects')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <circle cx="6" cy="6" r="2.5" />
              <circle cx="6" cy="18" r="2.5" />
              <circle cx="18" cy="8" r="2.5" />
              <path d="M6 8.5v7" />
              <path d="M18 10.5c0 4-3 5.5-9.5 5.5" />
            </svg>
            <span>{t('tabProjects')}</span>
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'vault' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'vault'}
            data-stab="vault"
            onClick={() => onSwitchSettingsTab('vault')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <circle cx="8" cy="15" r="4" />
              <path d="M10.85 12.15L19 4" />
              <path d="M18 5l2 2" />
              <path d="M15 8l2 2" />
            </svg>
            <span>{t('tabVault')}</span>
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'routines' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'routines'}
            data-stab="routines"
            onClick={() => onSwitchSettingsTab('routines')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <circle cx="12" cy="12" r="9" />
              <path d="M12 7v5l3 2" />
            </svg>
            <span>{t('tabRoutines')}</span>
            {totalRoutineErrors > 0 && <span className="mp bad snav-badge">{totalRoutineErrors}</span>}
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'desktop' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'desktop'}
            data-stab="desktop"
            onClick={() => onSwitchSettingsTab('desktop')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <rect x="2" y="4" width="20" height="14" rx="2.5" />
              <path d="M8 21h8M12 18v3" />
            </svg>
            <span>{t('tabDesktop')}</span>
          </button>
          <button
            type="button"
            className={`snav-item${settingsTab === 'remote' ? ' on' : ''}`}
            role="tab"
            aria-selected={settingsTab === 'remote'}
            data-stab="remote"
            onClick={() => onSwitchSettingsTab('remote')}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <circle cx="12" cy="12" r="9" />
              <path d="M3.6 9h16.8M3.6 15h16.8" />
              <path d="M12 3a14.5 14.5 0 0 0 0 18 14.5 14.5 0 0 0 0-18z" />
            </svg>
            <span>{t('tabRemote')}</span>
          </button>
        </nav>
      </div>
      </div>

      <div className="side-ft">
        <div className="side-ft-wrap" ref={deskMenuWrapRef}>
          <button
            type="button"
            id="openDesktopBtn"
            className={`side-ft-btn primary${deskOpen || deskMenuOpen ? ' active' : ''}`}
            aria-label={t('remoteDesktop')}
            title={t('remoteDesktopTitle')}
            aria-haspopup={sortedDesktopTargets.length > 1 ? 'menu' : undefined}
            aria-expanded={sortedDesktopTargets.length > 1 ? deskMenuOpen : undefined}
            disabled={connecting || Boolean(connError)}
            onClick={() => {
              if (sortedDesktopTargets.length > 1 && onOpenStandaloneDesktop && onOpenStandaloneDesktopGrid) {
                setDeskMenuOpen((v) => !v);
              } else {
                onOpenDesktop();
              }
            }}
          >
            <span className="side-ft-ico">
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.9"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <rect x="2" y="4" width="20" height="14" rx="2.5" />
                <path d="M8 21h8M12 18v3" />
              </svg>
              <span className="desk-dot" hidden={takeovers.length === 0} />
            </span>
            <span className="side-ft-lbl">{t('remoteDesktop')}</span>
          </button>
          {deskMenuOpen && sortedDesktopTargets.length > 1 && (
            <div className="side-ft-menu" role="menu" aria-label={t('remoteDesktop')}>
              {sortedDesktopTargets.map((tr) => {
                const rawName = (tr.name || '').trim();
                const baseLabel =
                  rawName && rawName !== 'This Device'
                    ? rawName
                    : tr.id === 'local'
                      ? t('localDesktopName')
                      : tr.id;
                const isSelf = isSelfControlDesktopTarget(tr.id, {
                  selfHostId,
                  clientSameHost,
                  targets: desktopTargets,
                });
                const label = isSelf ? `${baseLabel} (${t('deskSelfControlTag')})` : baseLabel;
                const hasTakeover = takeoverTargetSet.has(tr.id);
                return (
                  <button
                    key={tr.id}
                    type="button"
                    role="menuitem"
                    className="side-ft-menu-item"
                    onClick={() => {
                      setDeskMenuOpen(false);
                      onOpenStandaloneDesktop?.(tr.id);
                    }}
                  >
                    <span className="side-ft-ico">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                        <rect x="2" y="4" width="20" height="14" rx="2.5" />
                        <path d="M8 21h8M12 18v3" />
                      </svg>
                      {hasTakeover && <span className="desk-dot" />}
                    </span>
                    <span className="side-ft-lbl">{label}</span>
                  </button>
                );
              })}
              <div className="side-ft-menu-sep" role="separator" />
              <button
                type="button"
                role="menuitem"
                className="side-ft-menu-item"
                onClick={() => {
                  setDeskMenuOpen(false);
                  onOpenStandaloneDesktopGrid?.();
                }}
              >
                <span className="side-ft-ico">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                    <rect x="3" y="3" width="7.5" height="7.5" rx="1.8" />
                    <rect x="13.5" y="3" width="7.5" height="7.5" rx="1.8" />
                    <rect x="3" y="13.5" width="7.5" height="7.5" rx="1.8" />
                    <rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.8" />
                  </svg>
                </span>
                <span className="side-ft-lbl">{t('stageAllScreens')}</span>
              </button>
            </div>
          )}
        </div>
        <button
          type="button"
          id="settingsBtn"
          className={`side-ft-btn${view === 'settings' ? ' active' : ''}`}
          aria-label={t('settings')}
          title={t('settingsTitle')}
          onClick={onToggleSettings}
        >
          <span className="side-ft-ico">
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.9"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <circle cx="12" cy="12" r="3" />
              <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
            </svg>
          </span>
          <span className="side-ft-lbl">{t('settings')}</span>
        </button>
      </div>
    </aside>
  );
};

export const Sidebar = React.memo(SidebarInner);
