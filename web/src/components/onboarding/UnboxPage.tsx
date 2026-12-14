import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  DesktopPermissionItem,
  DesktopPermissionRequestResponse,
  DesktopPermissionsResponse,
  ResolvedLang,
  SettingsData,
} from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { PEBBLE_COLOR } from '../../lib/pebble';
import { BotAvatar } from '../BotAvatar';
import { DragBar } from '../DragBar';
import { StepDevice } from './StepDevice';
import { StepHarness } from './StepHarness';
import { StepPair } from './StepPair';
import { StepPermissions } from './StepPermissions';

type UnboxStepId = 'harness' | 'device' | 'permissions' | 'pair';

function mapInitialStep(initialStep: 1 | 2 | 3, isJoinedPeerOnly: boolean): UnboxStepId {
  if (isJoinedPeerOnly) {
    if (initialStep === 2) return 'permissions';
    return 'device';
  }
  if (initialStep === 2) return 'permissions';
  if (initialStep === 3) return 'pair';
  return 'harness';
}

export interface UnboxPageProps {
  open: boolean;
  initialStep: 1 | 2 | 3;
  bots: BotStatus[];
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  onClose: () => void;
  onToast: (msg: string) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  onLoadSettings: (fresh?: boolean) => Promise<SettingsData>;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
  onReloadBots: () => Promise<void>;
  onBotUpdated: (st: BotStatus) => void;
  onResetModels: () => void;
}

export const UnboxPage: React.FC<UnboxPageProps> = ({
  open,
  initialStep,
  bots,
  settings,
  models,
  modelNames = {},
  lang,
  onClose,
  onToast,
  onSettingsUpdated,
  onLoadSettings,
  onLoadModels,
  onReloadBots,
  onBotUpdated,
  onResetModels,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  const isJoinedPeerLocalSetup = Boolean(
    settings?.onboarding?.meshInitialized && settings?.onboarding?.needsLocalSetup
  );

  const [step, setStep] = useState<UnboxStepId>('harness');
  const [stepDir, setStepDir] = useState<'enter' | 'next' | 'prev'>('enter');
  const [selectedHarness, setSelectedHarness] = useState('opencode');
  const [defaultModel, setDefaultModel] = useState('');
  const [deviceName, setDeviceName] = useState('');
  const [priorityTier, setPriorityTier] = useState('standard');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const [loadingModels, setLoadingModels] = useState<Record<string, boolean>>({});
  const inflightModelsRef = useRef<Record<string, number>>({});
  const [deskPerms, setDeskPerms] = useState<DesktopPermissionItem[]>([]);
  const [deskTranslocated, setDeskTranslocated] = useState(false);
  const [deskPermsLoading, setDeskPermsLoading] = useState(false);
  const [permBusyId, setPermBusyId] = useState('');
  const [attemptedPerms, setAttemptedPerms] = useState<Record<string, boolean>>({});
  const [guidedPermId, setGuidedPermId] = useState('');
  const guidedChainRef = useRef(false);
  const attemptedPermsRef = useRef<Record<string, boolean>>({});
  const permBoostUntilRef = useRef(0);
  const permTimerRef = useRef<number | null>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      guidedChainRef.current = false;
      if (permTimerRef.current !== null) {
        window.clearTimeout(permTimerRef.current);
        permTimerRef.current = null;
      }
    };
  }, []);

  const loadDesktopPermissions = useCallback(async (silent = false) => {
    if (!silent) setDeskPermsLoading(true);
    try {
      const res = await api<DesktopPermissionsResponse>('/api/desktop/permissions?target=local');
      if (mountedRef.current) {
        setDeskPerms(res.items || []);
        setDeskTranslocated(Boolean(res.translocated));
      }
    } catch {
      if (mountedRef.current && !silent) {
        setDeskPerms([]);
      }
    } finally {
      if (mountedRef.current && !silent) {
        setDeskPermsLoading(false);
      }
    }
  }, []);

  const schedulePermRefresh = useCallback(() => {
    permBoostUntilRef.current = Date.now() + 60_000;
    if (permTimerRef.current !== null) {
      window.clearTimeout(permTimerRef.current);
    }
    permTimerRef.current = window.setTimeout(() => {
      permTimerRef.current = null;
      if (mountedRef.current) {
        void loadDesktopPermissions(true);
      }
    }, 700);
  }, [loadDesktopPermissions]);

  const pickDefaultHarness = useCallback(
    (s: SettingsData | null) => {
      const harnesses = s?.harnesses || [];
      const primary = bots[0];
      if (primary) {
        const match = harnesses.find((h) => h.id === primary.harness);
        if (match?.installed && match.authStatus !== 'needs_login') return match.id;
      }
      const readyInstalled = harnesses.find((h) => h.installed && h.authStatus !== 'needs_login');
      if (readyInstalled) return readyInstalled.id;
      const firstInstalled = harnesses.find((h) => h.installed);
      if (firstInstalled) return firstInstalled.id;
      return primary?.harness || harnesses[0]?.id || 'opencode';
    },
    [bots]
  );

  useEffect(() => {
    if (!open) return;
    setStep(mapInitialStep(initialStep, isJoinedPeerLocalSetup));
    setStepDir('enter');
    setErr('');
    setSelectedHarness(pickDefaultHarness(settings));
    setDefaultModel(settings?.defaultModel || '');
    setDeviceName(settings?.onboarding?.deviceName || settings?.node?.name || '');
    setPriorityTier(
      settings?.onboarding?.priorityTier ||
        settings?.onboarding?.recommendedTier ||
        settings?.node?.priorityTier ||
        'standard'
    );
    void loadDesktopPermissions();
  }, [open, initialStep, isJoinedPeerLocalSetup, loadDesktopPermissions]);

  const fetchModels = useCallback(
    async (harnessId: string, force = false) => {
      if (!harnessId) return;
      if (!force && (inflightModelsRef.current[harnessId] || 0) > 0) return;
      inflightModelsRef.current[harnessId] = (inflightModelsRef.current[harnessId] || 0) + 1;
      setLoadingModels((prev) => ({ ...prev, [harnessId]: true }));
      try {
        await onLoadModels(harnessId, force);
      } finally {
        const next = Math.max(0, (inflightModelsRef.current[harnessId] || 1) - 1);
        inflightModelsRef.current[harnessId] = next;
        if (next === 0) {
          setLoadingModels((prev) => ({ ...prev, [harnessId]: false }));
        }
      }
    },
    [onLoadModels]
  );

  useEffect(() => {
    if (!open) return;
    if (step === 'harness' && selectedHarness) {
      void fetchModels(selectedHarness);
    }
  }, [open, step, selectedHarness, fetchModels]);

  const hasActionablePerms = useMemo(
    () => deskPerms.some((p) => p.status !== 'unsupported'),
    [deskPerms]
  );

  const steps: UnboxStepId[] = useMemo(() => {
    if (isJoinedPeerLocalSetup) {
      return hasActionablePerms ? ['device', 'permissions'] : ['device'];
    }
    return hasActionablePerms
      ? ['harness', 'device', 'permissions', 'pair']
      : ['harness', 'device', 'pair'];
  }, [hasActionablePerms, isJoinedPeerLocalSetup]);

  const safeStep: UnboxStepId = steps.includes(step) ? step : steps[steps.length - 1];
  const stepIdx = Math.max(0, steps.indexOf(safeStep));

  const recheck = useCallback(async () => {
    setBusy(true);
    setErr('');
    try {
      onResetModels();
      await Promise.all([onLoadSettings(true), loadDesktopPermissions()]);
      onToast(t('ubRecheckDone'));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
    } finally {
      setBusy(false);
    }
  }, [loadDesktopPermissions, onLoadSettings, onResetModels, onToast, t]);

  const requestPermissions = useCallback(
    async (permissionId: string, openSettings: boolean, reset = false) => {
      setPermBusyId(permissionId);
      setErr('');
      if (permissionId !== 'all') {
        attemptedPermsRef.current = { ...attemptedPermsRef.current, [permissionId]: true };
        setAttemptedPerms(attemptedPermsRef.current);
      }
      try {
        const res = await api<DesktopPermissionRequestResponse>('/api/desktop/permissions/request', {
          method: 'POST',
          body: { target: 'local', permission: permissionId, openSettings, ...(reset ? { reset: true } : {}) },
        });
        if (!mountedRef.current) return;
        if (res.items) setDeskPerms(res.items);
        if (reset) onToast(t('deskPermResetDone'));
        else if (res.openedSettings) onToast(t('deskPermOpened'));
        else if (res.prompted) onToast(t('deskPermPrompted'));
        schedulePermRefresh();
      } catch (e) {
        if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
      } finally {
        if (mountedRef.current) setPermBusyId('');
      }
    },
    [onToast, schedulePermRefresh, t]
  );

  const stopGuidedPermissions = useCallback(() => {
    guidedChainRef.current = false;
    setGuidedPermId('');
  }, []);

  const startGuidedPermissions = useCallback(async () => {
    const pending = deskPerms.find(
      (p) => p.status !== 'unsupported' && p.id !== 'full_disk_access' && p.status !== 'granted'
    );
    if (!pending) {
      stopGuidedPermissions();
      return;
    }
    guidedChainRef.current = true;
    setGuidedPermId(pending.id);
    const alreadyTried = Boolean(attemptedPermsRef.current[pending.id]);
    await requestPermissions(pending.id, alreadyTried, false);
  }, [deskPerms, requestPermissions, stopGuidedPermissions]);

  useEffect(() => {
    if (!open || safeStep !== 'permissions') {
      stopGuidedPermissions();
      return;
    }
    const id = window.setInterval(() => {
      const hasUngranted = deskPerms.some(
        (p) => p.status !== 'unsupported' && p.id !== 'full_disk_access' && p.status !== 'granted'
      );
      if (hasUngranted || guidedChainRef.current || Date.now() < permBoostUntilRef.current) {
        void loadDesktopPermissions(true);
      }
    }, 1000);
    return () => window.clearInterval(id);
  }, [open, safeStep, deskPerms, loadDesktopPermissions, stopGuidedPermissions]);

  useEffect(() => {
    if (!guidedChainRef.current || !guidedPermId) return;
    const current = deskPerms.find((p) => p.id === guidedPermId);
    if (!current || current.status !== 'granted') return;
    const next = deskPerms.find(
      (p) => p.status !== 'unsupported' && p.id !== 'full_disk_access' && p.status !== 'granted'
    );
    if (!next) {
      stopGuidedPermissions();
      return;
    }
    setGuidedPermId(next.id);
    const alreadyTried = Boolean(attemptedPermsRef.current[next.id]);
    void requestPermissions(next.id, alreadyTried, false);
  }, [deskPerms, guidedPermId, requestPermissions, stopGuidedPermissions]);

  const persistHarness = async () => {
    if (isJoinedPeerLocalSetup) return;
    const primary = bots[0];
    const target = (settings?.harnesses || []).find((h) => h.id === selectedHarness);
    if (!primary || !selectedHarness || !target?.installed || primary.harness === selectedHarness) return;
    const st = await api<BotStatus>(`/api/bots/${encodeURIComponent(primary.id)}`, {
      method: 'PATCH',
      body: { harness: selectedHarness },
    });
    onBotUpdated(st);
    await onLoadSettings();
  };

  const persistSettings = async (markCompleted: boolean) => {
    const dm = defaultModel.trim();
    const prevDm = settings?.defaultModel || '';
    const prevDh = settings?.defaultHarness || '';
    const target = (settings?.harnesses || []).find((h) => h.id === selectedHarness);
    const body: Record<string, unknown> = {};
    if (!isJoinedPeerLocalSetup) {
      if (target?.installed && selectedHarness !== prevDh) body.defaultHarness = selectedHarness;
      if (dm !== prevDm) body.defaultModel = dm;
    }
    const cleanName = deviceName.trim();
    if (cleanName || priorityTier) {
      body.node = {
        ...(cleanName ? { name: cleanName } : {}),
        ...(priorityTier ? { priorityTier } : {}),
      };
    }
    if (markCompleted) {
      body.onboardingCompleted = true;
      body.localSetupCompleted = true;
    }
    if (Object.keys(body).length) {
      const updated = await api<SettingsData>('/api/settings', { method: 'PUT', body });
      onSettingsUpdated(updated);
    }
  };

  const handleSkip = async () => {
    try {
      await persistHarness();
      await persistSettings(true);
    } catch (e) {
      if (e instanceof Error && e.message === 'unauthorized') return;
    }
    onClose();
  };

  const handleNext = async () => {
    setErr('');
    setBusy(true);
    try {
      if (safeStep === 'harness') {
        await persistHarness();
        await persistSettings(false);
      } else if (safeStep === 'device') {
        await persistSettings(false);
      }
      if (stepIdx < steps.length - 1) {
        setStepDir('next');
        setStep(steps[stepIdx + 1]);
        return;
      }
      await persistHarness();
      await persistSettings(true);
      onClose();
      await onReloadBots();
      onToast(t('ubFinishToast'));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
    } finally {
      setBusy(false);
    }
  };

  if (!open) return null;

  const harnesses = settings?.harnesses || [];
  const meshReadyHarnesses = settings?.onboarding?.meshReadyHarnesses || [];
  const anyInstalled = harnesses.some((h) => h.installed);

  const headerMeta: Record<UnboxStepId, { title: string; sub: string }> = {
    harness: { title: t('ubStep1Title'), sub: t('ubStep1Sub') },
    device: { title: t('ubDeviceTitle'), sub: t('ubDeviceSub') },
    permissions: { title: t('ubPermTitle'), sub: t('ubPermSub') },
    pair: { title: t('meshInviteTitle'), sub: t('meshInviteSub') },
  };
  const currentMeta = headerMeta[safeStep];

  const stepShortLabel = (id: UnboxStepId) => {
    switch (id) {
      case 'harness':
        return t('ubStepHarnessShort');
      case 'device':
        return t('ubStepDeviceShort');
      case 'permissions':
        return t('ubStepPermsShort');
      case 'pair':
        return t('ubStepPairShort');
    }
  };

  return (
    <div id="unboxDlg" className="unbox-full-page open" aria-label={t('ubAria')}>
      <DragBar />
      <div className="unbox-full-scroll">
        <main className="unbox-full-main">
          <div key={safeStep} className={`unbox-step-pane is-${stepDir}`}>
            <header className="unbox-full-head">
              <div className="unbox-top">
                <div className="unbox-guide-lead">
                  <BotAvatar id="assistant" bots={[]} color={PEBBLE_COLOR} className="pebble-guide-av" busy={busy} />
                  <div>
                    <h1 id="ubTitle">{currentMeta.title}</h1>
                    <p id="ubSub">{currentMeta.sub}</p>
                  </div>
                </div>
                <button type="button" id="ubSkipTop" className="link-btn" onClick={() => void handleSkip()}>
                  {t('ubSkip')}
                </button>
              </div>
            </header>
            <section className="unbox-full-body">
              {safeStep === 'harness' && (
                <StepHarness
                  t={t}
                  harnesses={harnesses}
                  meshReadyHarnesses={meshReadyHarnesses}
                  selectedHarness={selectedHarness}
                  onSelectHarness={setSelectedHarness}
                  defaultModel={defaultModel}
                  onChangeDefaultModel={setDefaultModel}
                  models={models}
                  modelNames={modelNames}
                  lang={lang}
                  loadingModels={loadingModels}
                  busy={busy}
                  onRecheck={() => void recheck()}
                  onFetchModels={fetchModels}
                  onLoadSettings={onLoadSettings}
                  onResetModels={onResetModels}
                  onToast={onToast}
                  onError={setErr}
                />
              )}
              {safeStep === 'device' && (
                <StepDevice
                  t={t}
                  deviceName={deviceName}
                  onChangeDeviceName={setDeviceName}
                  priorityTier={priorityTier}
                  recommendedTier={settings?.onboarding?.recommendedTier}
                  onChangePriorityTier={setPriorityTier}
                  meshReadyHarnesses={meshReadyHarnesses}
                  busy={busy}
                />
              )}
              {safeStep === 'permissions' && (
                <StepPermissions
                  t={t}
                  permissions={deskPerms}
                  translocated={deskTranslocated}
                  loading={deskPermsLoading}
                  busy={busy}
                  busyPermId={permBusyId}
                  guidedActiveId={guidedPermId}
                  attemptedIds={attemptedPerms}
                  onRefresh={loadDesktopPermissions}
                  onStartGuided={startGuidedPermissions}
                  onStopGuided={stopGuidedPermissions}
                  onRequestItem={(item, openSettings, reset) => requestPermissions(item.id, openSettings, Boolean(reset))}
                />
              )}
              {safeStep === 'pair' && (
                <StepPair
                  t={t}
                  busy={busy}
                  onBusyChange={setBusy}
                  onToast={onToast}
                  onError={setErr}
                />
              )}
              <div id="ubErr" className="msg-err">
                {err}
              </div>
            </section>
          </div>
        </main>
      </div>
      <footer className="unbox-full-foot-wrap">
        <div className="unbox-full-foot">
          <div className="unbox-full-foot-l">
            {stepIdx > 0 && (
              <button
                type="button"
                id="ubPrev"
                className="btn"
                disabled={busy}
                onClick={() => {
                  setErr('');
                  setStepDir('prev');
                  setStep(steps[stepIdx - 1]);
                }}
              >
                {t('ubPrev')}
              </button>
            )}
          </div>
          <div className="unbox-progress" aria-label={t('ubStepsAria')}>
            <div className="unbox-progress-bars">
              {steps.map((id, idx) => (
                <span
                  key={id}
                  className={`unbox-progress-seg${idx === stepIdx ? ' on' : ''}${idx < stepIdx ? ' done' : ''}`}
                  data-ub-step={idx + 1}
                />
              ))}
            </div>
            <div className="unbox-progress-labels">
              {steps.map((id, idx) => (
                <span
                  key={id}
                  className={`unbox-progress-lbl${idx === stepIdx ? ' on' : ''}${idx < stepIdx ? ' done' : ''}`}
                >
                  {`${idx + 1} ${stepShortLabel(id)}`}
                </span>
              ))}
            </div>
          </div>
          <div className="unbox-full-foot-r">
            <button type="button" id="ubNext" className="btn go" disabled={busy} onClick={() => void handleNext()}>
              {stepIdx === steps.length - 1
                ? t('ubFinish')
                : safeStep === 'harness' && !anyInstalled
                  ? t('ubContinue')
                  : t('ubNext')}
            </button>
          </div>
        </div>
      </footer>
    </div>
  );
};
