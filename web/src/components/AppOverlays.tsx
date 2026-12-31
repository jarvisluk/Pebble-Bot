import React, { Suspense, lazy, useState } from 'react'; import type { BotDetail, BotStatus, BotTask, ChatMessage, ConfirmOptions, NodeInfo, PinnedArtifact, ResolvedLang, ResolvedUIMode, SettingsData, ToastAction } from '../types'; import { ensureI18nNamespaces, translate } from '../lib/i18n'; import { shallowPropsEqual } from '../lib/reactMemo';
const ConfirmModal = lazy(() => import('./Modals').then((m) => ({ default: m.ConfirmModal })));
const LoginModal = lazy(() => import('./Modals').then((m) => ({ default: m.LoginModal })));
const CreateBotModal = lazy(() => Promise.all([import('./CreateBotModal'), ensureI18nNamespaces(['bot', 'settings'])]).then(([m]) => ({ default: m.CreateBotModal })));
const BotDetailPanel = lazy(() => Promise.all([import('./BotDetailPanel'), ensureI18nNamespaces(['bot', 'tasks', 'routines', 'context', 'desktop'])]).then(([m]) => ({ default: m.BotDetailPanel })));
const CollabPanel = lazy(() => import('./CollabPanel').then((m) => ({ default: m.CollabPanel })));
interface AppOverlaysProps {
  shadeOpen: boolean; panelOpen: boolean; panelDetail: BotDetail | null; bots: BotStatus[]; nodes: NodeInfo[]; tasksMap: Record<string, BotTask[]>; pinnedArtifactsMap?: Record<string, PinnedArtifact[]>; settings: SettingsData | null; resolvedUiMode?: ResolvedUIMode; modelsMap: Record<string, string[]>; modelNames?: Record<string, Record<string, string>>; routineRefreshSeq: number; lang: ResolvedLang; activeBot?: BotStatus; activeBotId: string | null; msgsMap: Record<string, ChatMessage[]>; collabPeerId: string | null; createOpen: boolean; confirmOpts: ConfirmOptions | null; loginOpen: boolean; toastMsg: string; toastAction?: ToastAction | null; onClearToast?: () => void; closeAllOverlays: () => void; setPanelOpen: React.Dispatch<React.SetStateAction<boolean>>; onOpenBotInfo: (botId?: string) => Promise<void>; onOpenDesktopTarget: (target: string, botId?: string) => void; setTasksMap: React.Dispatch<React.SetStateAction<Record<string, BotTask[]>>>; onArtifactsLoaded?: (botId: string, items: PinnedArtifact[]) => void; onOpenArtifact?: (botId: string, path: string, title?: string) => void; onUnpinArtifact?: (botId: string, path: string) => Promise<void>; showToast: (msg: string, action?: ToastAction) => void; setConfirmOpts: React.Dispatch<React.SetStateAction<ConfirmOptions | null>>; setBots: React.Dispatch<React.SetStateAction<BotStatus[]>>; loadModels: (harness: string, force?: boolean) => Promise<string[]>;
  selectBot: (id: string) => Promise<void>; onInspectTask: (botId: string, taskId: string) => void; setCollabPeerId: React.Dispatch<React.SetStateAction<string | null>>; onOpenCollabMedia?: (media: import('../types').MessageMedia) => void; setCreateOpen: React.Dispatch<React.SetStateAction<boolean>>; onLoginSuccess: () => Promise<void>;
}
const EMPTY_TASKS: BotTask[] = []; const EMPTY_ARTIFACTS: PinnedArtifact[] = []; const EMPTY_MESSAGES: ChatMessage[] = []; const EMPTY_MODEL_NAMES: Record<string, Record<string, string>> = {};
const AppOverlaysInner: React.FC<AppOverlaysProps> = ({ shadeOpen, panelOpen, panelDetail, bots, nodes, tasksMap, pinnedArtifactsMap, settings, resolvedUiMode, modelsMap, modelNames = EMPTY_MODEL_NAMES, routineRefreshSeq, lang, activeBot, msgsMap, collabPeerId, createOpen, confirmOpts, loginOpen, toastMsg, toastAction, onClearToast, closeAllOverlays, setPanelOpen, onOpenBotInfo, onOpenDesktopTarget, setTasksMap, onArtifactsLoaded, onOpenArtifact, onUnpinArtifact, showToast, setConfirmOpts, setBots, loadModels, selectBot, onInspectTask, setCollabPeerId, onOpenCollabMedia, setCreateOpen, onLoginSuccess }) => {
  const [panelMounted, setPanelMounted] = useState(false);
  const [collabMounted, setCollabMounted] = useState(false);
  const [createMounted, setCreateMounted] = useState(false);
  const [confirmMounted, setConfirmMounted] = useState(false);
  const [loginMounted, setLoginMounted] = useState(false);
  if (panelOpen && !panelMounted) setPanelMounted(true);
  if (collabPeerId && !collabMounted) setCollabMounted(true);
  if (createOpen && !createMounted) setCreateMounted(true);
  if (confirmOpts && !confirmMounted) setConfirmMounted(true);
  if (loginOpen && !loginMounted) setLoginMounted(true);
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  return (
    <>
    <div id="shade" className={`shade${shadeOpen ? ' open' : ''}`} onClick={closeAllOverlays} />

    {panelMounted && (<Suspense fallback={null}><BotDetailPanel open={panelOpen} detail={panelDetail} bots={bots} tasks={panelDetail ? tasksMap[panelDetail.id] || EMPTY_TASKS : EMPTY_TASKS} pinnedArtifacts={panelDetail ? pinnedArtifactsMap?.[panelDetail.id] || EMPTY_ARTIFACTS : EMPTY_ARTIFACTS} nodes={nodes} settings={settings} resolvedUiMode={resolvedUiMode} models={modelsMap} modelNames={modelNames} routineRefreshSeq={routineRefreshSeq} lang={lang} onClose={() => setPanelOpen(false)} onOpenFullInfo={() => { if (panelDetail?.id) void onOpenBotInfo(panelDetail.id); }} onOpenDesktopTarget={onOpenDesktopTarget} onToast={showToast} onConfirm={setConfirmOpts} onLoadModels={loadModels} onTasksLoaded={(botId, list) => { setTasksMap((prev) => ({ ...prev, [botId]: list })); }} onArtifactsLoaded={onArtifactsLoaded} onOpenArtifact={onOpenArtifact} onUnpinArtifact={onUnpinArtifact} onInspectTask={(taskId) => { if (panelDetail?.id) onInspectTask(panelDetail.id, taskId); }} /></Suspense>)}

    {collabMounted && (<Suspense fallback={null}><CollabPanel open={Boolean(collabPeerId)} bot={activeBot} peerId={collabPeerId} bots={bots} liveMessages={activeBot ? msgsMap[activeBot.id] || EMPTY_MESSAGES : EMPTY_MESSAGES} lang={lang} onClose={() => setCollabPeerId(null)} onOpenFileInStage={onOpenCollabMedia} /></Suspense>)}

    {createMounted && (<Suspense fallback={null}><CreateBotModal open={createOpen} bots={bots} settings={settings} models={modelsMap} modelNames={modelNames} lang={lang} onClose={() => setCreateOpen(false)} onCreated={async (st) => { setCreateOpen(false); setBots((prev) => (prev.some((b) => b.id === st.id) ? prev : [...prev, st])); showToast(t('botOnlineToast', { name: st.name })); await selectBot(st.id); }} onLoadModels={loadModels} /></Suspense>)}

    {confirmMounted && (<Suspense fallback={null}><ConfirmModal options={confirmOpts} lang={lang} onClose={() => setConfirmOpts(null)} onToast={showToast} /></Suspense>)}

    {loginMounted && (<Suspense fallback={null}><LoginModal open={loginOpen} lang={lang} onSuccess={onLoginSuccess} /></Suspense>)}

    {toastMsg && (
      <div className={`toast${toastAction ? ' has-action' : ''}`} role="status" aria-live="polite">
        <span>{toastMsg}</span>
        {toastAction ? (
          <button
            type="button"
            className="toast-act"
            onClick={() => {
              onClearToast?.();
              toastAction.onClick();
            }}
          >
            {toastAction.label}
          </button>
        ) : null}
      </div>
    )}
    </>
  );
};
function areAllOverlaysClosed(p: AppOverlaysProps): boolean {
  return !p.shadeOpen && !p.panelOpen && !p.collabPeerId && !p.createOpen && !p.confirmOpts && !p.loginOpen && !p.toastMsg;
}
export const AppOverlays = React.memo(AppOverlaysInner, (prev, next) => {
  if (areAllOverlaysClosed(prev) && areAllOverlaysClosed(next)) return true;
  return shallowPropsEqual(prev, next);
});
