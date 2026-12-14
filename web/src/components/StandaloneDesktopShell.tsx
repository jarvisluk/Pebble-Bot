import React, { useState } from 'react';
import type {
  ActiveDesktopTarget,
  ResolvedLang,
  ScreenState,
  TakeoverRequest,
} from '../types';
import type { DesktopFullscreenMode } from '../lib/desktopFullscreen';
import { translate } from '../lib/i18n';
import { shallowPropsEqual } from '../lib/reactMemo';
import { DesktopGridPane } from './desktop/DesktopGridPane';
import { DesktopStage } from './DesktopStage';

type DesktopGridLayout = 'grid' | 'split';

export type StandaloneDesktopState =
  | { mode: 'single'; target: string }
  | { mode: 'grid' }
  | null;

interface StandaloneDesktopShellProps {
  state: StandaloneDesktopState;
  activeDeskTarget: ActiveDesktopTarget;
  screenSeq: number;
  liveScreen: ScreenState | null;
  takeovers: TakeoverRequest[];
  lang: ResolvedLang;
  supportsV2: boolean;
  supportsV2HEVC: boolean;
  supportsV2RemoteVideo: boolean;
  supportsWS: boolean;
  supportsHEVC: boolean;
  selfHostId?: string;
  clientSameHost?: boolean;
  onUnsupportedCap?: (cap: string) => void;
  onActiveTargetSync: (active: ActiveDesktopTarget) => void;
  onTakeoversChange: (items: TakeoverRequest[]) => void;
  onResolveTakeover: (to: TakeoverRequest) => Promise<void>;
  onOpenPermissions: () => void;
  onChangeState: (next: StandaloneDesktopState) => void;
  onToast: (msg: string) => void;
}

const StandaloneDesktopShellInner: React.FC<StandaloneDesktopShellProps> = ({
  state,
  activeDeskTarget,
  screenSeq,
  liveScreen,
  takeovers,
  lang,
  supportsV2,
  supportsV2HEVC,
  supportsV2RemoteVideo,
  supportsWS,
  supportsHEVC,
  selfHostId,
  clientSameHost,
  onUnsupportedCap,
  onActiveTargetSync,
  onTakeoversChange,
  onResolveTakeover,
  onOpenPermissions,
  onChangeState,
  onToast,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [gridLayout, setGridLayout] = useState<DesktopGridLayout>('grid');
  const [fullscreenMode, setFullscreenMode] = useState<DesktopFullscreenMode>('page');

  if (!state) return null;

  if (state.mode === 'grid') {
    return (
      <div
        id="standaloneDeskShell"
        className="desk-fs-shell stage-shell standalone-grid-shell"
        data-surface="adaptive"
      >
        <div className="desk-fs-main">
          <div className="standalone-grid-bar">
            <div className="standalone-grid-left">
              <button
                type="button"
                id="standaloneGridCloseBtn"
                className="ghost"
                aria-label={t('closeDesktop')}
                title={t('closeDesktop')}
                onClick={() => onChangeState(null)}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M15 18l-6-6 6-6" />
                </svg>
              </button>
              <h2 className="standalone-grid-title">{t('stageAllScreens')}</h2>
            </div>
            <div className="stage-layout-seg" role="group" aria-label={t('stageAllScreens')}>
              <button
                type="button"
                className={`stage-layout-btn${gridLayout === 'grid' ? ' on' : ''}`}
                aria-pressed={gridLayout === 'grid'}
                title={t('stageGridLayout')}
                onClick={() => setGridLayout('grid')}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                  <rect x="3" y="3" width="7.5" height="7.5" rx="1.8" />
                  <rect x="13.5" y="3" width="7.5" height="7.5" rx="1.8" />
                  <rect x="3" y="13.5" width="7.5" height="7.5" rx="1.8" />
                  <rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.8" />
                </svg>
              </button>
              <button
                type="button"
                className={`stage-layout-btn${gridLayout === 'split' ? ' on' : ''}`}
                aria-pressed={gridLayout === 'split'}
                title={t('stageSplitLayout')}
                onClick={() => setGridLayout('split')}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                  <rect x="3" y="4" width="8" height="16" rx="1.8" />
                  <rect x="13" y="4" width="8" height="16" rx="1.8" />
                </svg>
              </button>
            </div>
          </div>
          <div className="stage-body">
            <div className="stage-pane-slot">
              <DesktopGridPane
                active
                layout={gridLayout}
                takeovers={takeovers}
                lang={lang}
                selfHostId={selfHostId}
                clientSameHost={clientSameHost}
                onTakeoversChange={onTakeoversChange}
                onToast={onToast}
                onOpenScreen={(target) => onChangeState({ mode: 'single', target })}
              />
            </div>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div
      id="standaloneDeskShell"
      className="desk-fs-shell stage-shell desk-page-fs"
      data-surface="adaptive"
    >
      <div className="desk-fs-main">
        <div className="stage-body">
          <div className="stage-pane-slot stage-desktop-slot">
            <DesktopStage
              open
              target={state.target}
              activeDeskTarget={activeDeskTarget}
              screenUpdateSeq={screenSeq}
              liveScreen={liveScreen}
              takeovers={takeovers}
              chatOpen={false}
              embeddedInStage={false}
              standalone
              fullscreenMode={fullscreenMode === 'display' ? 'display' : 'page'}
              lang={lang}
              supportsV2={supportsV2}
              supportsV2HEVC={supportsV2HEVC}
              supportsV2RemoteVideo={supportsV2RemoteVideo}
              supportsWS={supportsWS}
              supportsHEVC={supportsHEVC}
              selfHostId={selfHostId}
              clientSameHost={clientSameHost}
              onUnsupportedCap={onUnsupportedCap}
              onFullscreenModeChange={(next) => {
                if (next === 'none') {
                  setFullscreenMode('page');
                  onChangeState(null);
                } else {
                  setFullscreenMode(next);
                }
              }}
              onChangeTarget={(next) => onChangeState({ mode: 'single', target: next })}
              onOpenAllScreens={() => onChangeState({ mode: 'grid' })}
              onActiveTargetSync={onActiveTargetSync}
              onTakeoversChange={onTakeoversChange}
              onResolveTakeover={onResolveTakeover}
              onToggleChat={() => {}}
              onOpenPermissions={onOpenPermissions}
              onClose={() => onChangeState(null)}
            />
          </div>
        </div>
      </div>
    </div>
  );
};

export const StandaloneDesktopShell = React.memo(StandaloneDesktopShellInner, (prev, next) => {
  if (!prev.state && !next.state) return true;
  if (Boolean(prev.state) !== Boolean(next.state)) return false;
  return shallowPropsEqual(prev, next);
});
