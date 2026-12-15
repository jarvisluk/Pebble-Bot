import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import type { BotStatus, ConfirmOptions, ResolvedLang, RoutineItem, RoutineRun, SettingsData } from '../../types';
import { ackAllRoutineErrors, ackRoutineError, api, fetchAllRoutines } from '../../lib/api';
import { harnessDisplayLabel } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { formatDurationMs, formatStamp } from '../../lib/theme';
import { BotAvatar } from '../BotAvatar';
import { RoutineModelFields } from '../RoutineModelFields';

type RoutineTriggerMode = 'interval' | 'daily' | 'cron' | 'once' | 'webhook';
type RoutineStatusFilter = 'all' | 'enabled' | 'error' | 'disabled';

export interface RoutinesTabProps {
  active: boolean;
  bots: BotStatus[];
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  routineRefreshSeq?: number;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onLoadModels?: (harness: string, force?: boolean) => Promise<unknown>;
  onInspectTask?: (botId: string, taskId: string) => void;
}

function isRoutineFailing(rt: RoutineItem): boolean {
  if (rt.running) return false;
  if (typeof rt.hasActiveError === 'boolean') return rt.hasActiveError;
  if (rt.lastRun?.status === 'error') return true;
  return Boolean(rt.watchCommand?.trim() && (rt.watchState?.lastExitCode ?? 0) !== 0);
}

export const RoutinesTab: React.FC<RoutinesTabProps> = ({
  active,
  bots,
  settings,
  models,
  modelNames = {},
  routineRefreshSeq = 0,
  lang,
  onToast,
  onConfirm,
  onLoadModels,
  onInspectTask,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );

  const [routines, setRoutines] = useState<RoutineItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadErr, setLoadErr] = useState('');
  const [statusFilter, setStatusFilter] = useState<RoutineStatusFilter>('all');
  const [botFilter, setBotFilter] = useState('');
  const [query, setQuery] = useState('');

  const [expandedRunsKey, setExpandedRunsKey] = useState('');
  const [runsByKey, setRunsByKey] = useState<Record<string, RoutineRun[]>>({});
  const [runsLoadingKey, setRunsLoadingKey] = useState('');
  const [runsErr, setRunsErr] = useState('');

  const [formOpen, setFormOpen] = useState(false);
  const [formBotId, setFormBotId] = useState('');
  const [formEditId, setFormEditId] = useState('');
  const [rtName, setRtName] = useState('');
  const [rtMode, setRtMode] = useState<RoutineTriggerMode>('interval');
  const [rtEvery, setRtEvery] = useState('60');
  const [rtDaily, setRtDaily] = useState('09:00');
  const [rtCron, setRtCron] = useState('0 9 * * 1-5');
  const [rtRunAt, setRtRunAt] = useState('');
  const [rtTimezone, setRtTimezone] = useState('');
  const [rtWatchCommand, setRtWatchCommand] = useState('');
  const [rtWatchTimeoutSec, setRtWatchTimeoutSec] = useState('30');
  const [rtWebhookTrigger, setRtWebhookTrigger] = useState(false);
  const [rtWebhookSecret, setRtWebhookSecret] = useState('');
  const [rtWebhookSecretSet, setRtWebhookSecretSet] = useState(false);
  const [rtClearSecret, setRtClearSecret] = useState(false);
  const [rtWebhookUrl, setRtWebhookUrl] = useState('');
  const [rtDelivery, setRtDelivery] = useState('receipt');
  const [rtPermMode, setRtPermMode] = useState('');
  const [rtOnError, setRtOnError] = useState('notify');
  const [rtHarness, setRtHarness] = useState('');
  const [rtModel, setRtModel] = useState('');
  const [rtPrompt, setRtPrompt] = useState('');
  const [rtEnabled, setRtEnabled] = useState(true);
  const [rtSaving, setRtSaving] = useState(false);
  const [rtFormErr, setRtFormErr] = useState('');

  const loadAll = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true);
      setLoadErr('');
      try {
        const list = await fetchAllRoutines(bots);
        setRoutines(list);
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') {
          setLoadErr(e.message);
        }
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [bots]
  );

  const loadRuns = useCallback(async (botId: string, routineId: string) => {
    const key = `${botId}/${routineId}`;
    setRunsLoadingKey(key);
    setRunsErr('');
    try {
      const d = await api<{ runs?: RoutineRun[] }>(
        `/api/bots/${encodeURIComponent(botId)}/routine-runs?routineId=${encodeURIComponent(routineId)}&limit=20`
      );
      setRunsByKey((prev) => ({ ...prev, [key]: d.runs || [] }));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setRunsErr(e.message);
    } finally {
      setRunsLoadingKey((cur) => (cur === key ? '' : cur));
    }
  }, []);

  useEffect(() => {
    if (!active) return;
    void loadAll(routines.length > 0);
  }, [active, loadAll]);

  useEffect(() => {
    if (!active || routineRefreshSeq <= 0) return;
    void loadAll(true);
    if (expandedRunsKey) {
      const slash = expandedRunsKey.indexOf('/');
      if (slash > 0) {
        void loadRuns(expandedRunsKey.slice(0, slash), expandedRunsKey.slice(slash + 1));
      }
    }
  }, [active, routineRefreshSeq, loadAll, expandedRunsKey, loadRuns]);

  useEffect(() => {
    if (!formOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return;
      if (e.key === 'Escape' && !rtSaving) {
        e.preventDefault();
        e.stopPropagation();
        setFormOpen(false);
      }
    };
    document.addEventListener('keydown', onKeyDown, false);
    return () => document.removeEventListener('keydown', onKeyDown, false);
  }, [formOpen, rtSaving]);

  const botNameById = useMemo(() => {
    const m = new Map<string, string>();
    for (const b of bots) {
      m.set(b.id, b.name || b.id);
    }
    return m;
  }, [bots]);

  const botOrderById = useMemo(() => {
    const m = new Map<string, number>();
    bots.forEach((b, idx) => m.set(b.id, idx));
    return m;
  }, [bots]);

  const counts = useMemo(() => {
    let enabled = 0;
    let errors = 0;
    let disabled = 0;
    for (const rt of routines) {
      if (rt.enabled) enabled++;
      else disabled++;
      if (isRoutineFailing(rt)) errors++;
    }
    return { total: routines.length, enabled, errors, disabled };
  }, [routines]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return routines.filter((rt) => {
      const bid = rt.botId || '';
      if (botFilter && bid !== botFilter) return false;
      if (statusFilter === 'enabled' && !rt.enabled) return false;
      if (statusFilter === 'disabled' && rt.enabled) return false;
      if (statusFilter === 'error' && !isRoutineFailing(rt)) return false;
      if (q) {
        const bname = rt.botName || botNameById.get(bid) || bid;
        const hay = [
          rt.name,
          rt.id,
          bid,
          bname,
          rt.prompt,
          rt.cron,
          rt.dailyAt,
          rt.watchCommand,
          rt.harness,
          harnessDisplayLabel(rt.harness, settings),
          rt.model,
          rt.lastRun?.error,
        ]
          .filter(Boolean)
          .join(' ')
          .toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [routines, botFilter, statusFilter, query, botNameById, settings]);

  const grouped = useMemo(() => {
    const byBot = new Map<string, { botId: string; botName: string; items: RoutineItem[] }>();
    for (const rt of filtered) {
      const bid = rt.botId || '';
      const bname = botNameById.get(bid) || rt.botName || bid;
      let grp = byBot.get(bid);
      if (!grp) {
        grp = { botId: bid, botName: bname, items: [] };
        byBot.set(bid, grp);
      }
      grp.items.push(rt);
    }
    const groups = Array.from(byBot.values());
    groups.sort((a, b) => {
      const oa = botOrderById.has(a.botId) ? botOrderById.get(a.botId)! : 9999;
      const ob = botOrderById.has(b.botId) ? botOrderById.get(b.botId)! : 9999;
      if (oa !== ob) return oa - ob;
      return a.botName.localeCompare(b.botName);
    });
    return groups;
  }, [filtered, botNameById, botOrderById]);

  const openEditor = (presetBotId: string, rt?: RoutineItem) => {
    setRtFormErr('');
    const resolvedBot = rt?.botId || presetBotId || botFilter || bots[0]?.id || '';
    setFormBotId(resolvedBot);
    setFormEditId(rt?.id || '');
    setRtName(rt?.name || '');
    const hasEvery = (rt?.everyMinutes || 0) > 0;
    const hasDaily = Boolean(rt?.dailyAt);
    const hasCron = Boolean(rt?.cron);
    const hasRunAt = Boolean(rt?.runAt);
    let mode: RoutineTriggerMode = 'interval';
    if (hasCron) mode = 'cron';
    else if (hasDaily && !hasEvery) mode = 'daily';
    else if (hasRunAt && !hasEvery) mode = 'once';
    else if (!hasEvery && !hasDaily && !hasRunAt && rt?.webhookTrigger) mode = 'webhook';
    setRtMode(mode);
    setRtEvery(hasEvery ? String(rt?.everyMinutes) : '60');
    setRtDaily(hasDaily ? rt?.dailyAt || '09:00' : '09:00');
    setRtCron(hasCron ? rt?.cron || '0 9 * * 1-5' : '0 9 * * 1-5');
    setRtRunAt(hasRunAt ? rt?.runAt || '' : '');
    setRtTimezone(rt?.timezone || '');
    setRtWatchCommand(rt?.watchCommand || '');
    setRtWatchTimeoutSec(rt?.watchTimeoutSec ? String(rt.watchTimeoutSec) : '30');
    setRtWebhookTrigger(Boolean(rt?.webhookTrigger) || mode === 'webhook');
    setRtWebhookSecret('');
    setRtWebhookSecretSet(Boolean(rt?.webhookSecretSet));
    setRtClearSecret(false);
    setRtWebhookUrl(rt?.webhookUrl || '');
    setRtDelivery(rt?.mainDelivery || 'receipt');
    setRtPermMode(rt?.permissionMode === 'auto' || rt?.permissionMode === 'plan' ? rt.permissionMode : '');
    setRtOnError(rt?.onError || 'notify');
    setRtHarness(rt?.harness || '');
    setRtModel(rt?.model || '');
    setRtPrompt(rt?.prompt || '');
    setRtEnabled(rt ? Boolean(rt.enabled) : true);
    setFormOpen(true);
  };

  const saveRoutine = async () => {
    setRtFormErr('');
    const targetBotId = formBotId.trim();
    const name = rtName.trim();
    const prompt = rtPrompt.trim();
    if (!targetBotId) {
      setRtFormErr(t('rtBotRequired'));
      return;
    }
    if (!name) {
      setRtFormErr(t('rtNameRequired'));
      return;
    }
    if (!prompt) {
      setRtFormErr(t('rtPromptRequired'));
      return;
    }
    const tz = rtMode === 'daily' || rtMode === 'cron' || rtMode === 'once' ? rtTimezone.trim() : '';
    const watchCmd = rtMode === 'webhook' ? '' : rtWatchCommand.trim();
    let watchTimeout = 0;
    if (watchCmd) {
      const parsed = Number.parseInt(rtWatchTimeoutSec.trim() || '30', 10);
      if (!Number.isFinite(parsed) || parsed < 1 || parsed > 300) {
        setRtFormErr(t('rtWatchTimeoutRange'));
        return;
      }
      watchTimeout = parsed;
    }
    const body: Record<string, unknown> = {
      name,
      everyMinutes: 0,
      dailyAt: '',
      cron: '',
      runAt: '',
      timezone: tz,
      watchCommand: watchCmd,
      watchTimeoutSec: watchTimeout,
      webhookTrigger: rtMode === 'webhook' ? true : rtWebhookTrigger,
      webhookUrl: rtWebhookUrl.trim(),
      mainDelivery: rtDelivery,
      permissionMode: rtPermMode,
      onError: rtOnError,
      harness: rtHarness.trim(),
      model: rtModel.trim(),
      prompt,
      enabled: rtEnabled,
    };
    if (rtMode === 'interval') {
      const mins = Number.parseInt(rtEvery, 10);
      if (!mins || mins <= 0) {
        setRtFormErr(t('rtEveryPositive'));
        return;
      }
      body.everyMinutes = mins;
    } else if (rtMode === 'daily') {
      const v = rtDaily.trim();
      if (!/^\d{2}:\d{2}$/.test(v)) {
        setRtFormErr(t('rtTimeFormatErr'));
        return;
      }
      body.dailyAt = v;
    } else if (rtMode === 'cron') {
      const expr = rtCron.trim();
      if (!expr) {
        setRtFormErr(t('rtCronRequired'));
        return;
      }
      body.cron = expr;
    } else if (rtMode === 'once') {
      const when = rtRunAt.trim();
      if (!when) {
        setRtFormErr(t('rtRunAtRequired'));
        return;
      }
      body.runAt = when;
    }
    const sec = rtWebhookSecret.trim();
    if (rtClearSecret) {
      body.clearWebhookSecret = true;
    } else if (sec) {
      body.webhookSecret = sec;
    }

    setRtSaving(true);
    try {
      if (formEditId) {
        await api(`/api/bots/${encodeURIComponent(targetBotId)}/routines/${encodeURIComponent(formEditId)}`, {
          method: 'PATCH',
          body,
        });
        onToast(t('rtUpdated'));
      } else {
        await api(`/api/bots/${encodeURIComponent(targetBotId)}/routines`, {
          method: 'POST',
          body,
        });
        onToast(t('rtCreated'));
      }
      setFormOpen(false);
      await loadAll(true);
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setRtFormErr(e.message);
    } finally {
      setRtSaving(false);
    }
  };

  const renderFormModal = () => {
    if (!formOpen || typeof document === 'undefined') return null;
    const isEditing = Boolean(formEditId);
    const botLabel = botNameById.get(formBotId) || formBotId;
    const selectedBot = bots.find((b) => b.id === formBotId);
    return createPortal(
      <div
        className="dlg-wrap open"
        role="dialog"
        aria-modal="true"
        aria-labelledby="rtFormDlgTitle"
        onMouseDown={(e) => {
          if (e.target === e.currentTarget && !rtSaving) setFormOpen(false);
        }}
      >
        <div className="dlg">
          <div className="dlg-h row-between">
            <h3 id="rtFormDlgTitle">{isEditing ? rtName || t('rtEditBtn') : t('rtAddForBot')}</h3>
            <button
              type="button"
              className="ghost"
              disabled={rtSaving}
              aria-label={t('close')}
              onClick={() => setFormOpen(false)}
            >
              ×
            </button>
          </div>
          <div className="dlg-b">
            {rtFormErr && <div className="msg-err">{rtFormErr}</div>}
            <div className="fld">
              <label htmlFor="setRtBot">{t('rtBotField')}</label>
              {isEditing ? (
                <input id="setRtBot" value={botLabel} disabled />
              ) : (
                <select
                  id="setRtBot"
                  value={formBotId}
                  onChange={(e) => {
                    const nextBotId = e.target.value;
                    const prevBotHarness = (selectedBot?.harness || '').trim();
                    const nextBotHarness = (bots.find((b) => b.id === nextBotId)?.harness || '').trim();
                    setFormBotId(nextBotId);
                    if (!rtHarness.trim() && nextBotHarness && nextBotHarness !== prevBotHarness) {
                      setRtModel('');
                      void onLoadModels?.(nextBotHarness);
                    }
                  }}
                >
                  {bots.map((b) => (
                    <option key={b.id} value={b.id}>
                      {b.name || b.id}
                    </option>
                  ))}
                </select>
              )}
            </div>
            <div className="fld">
              <label htmlFor="setRtName">{t('name')}</label>
              <input
                id="setRtName"
                placeholder={t('rtNamePh')}
                value={rtName}
                onChange={(e) => setRtName(e.target.value)}
              />
            </div>
            <div className="two">
              <div className="fld">
                <label htmlFor="setRtMode">{t('rtTriggerMode')}</label>
                <select
                  id="setRtMode"
                  value={rtMode}
                  onChange={(e) => {
                    const next = e.target.value as RoutineTriggerMode;
                    setRtMode(next);
                    if (next === 'webhook') setRtWebhookTrigger(true);
                  }}
                >
                  <option value="interval">{t('rtModeInterval')}</option>
                  <option value="daily">{t('rtModeDaily')}</option>
                  <option value="cron">{t('rtModeCron')}</option>
                  <option value="once">{t('rtModeOnce')}</option>
                  <option value="webhook">{t('rtModeWebhook')}</option>
                </select>
              </div>
              {rtMode === 'interval' && (
                <div className="fld">
                  <label htmlFor="setRtEvery">{t('rtEveryMinutes')}</label>
                  <input
                    id="setRtEvery"
                    type="number"
                    min={1}
                    max={43200}
                    value={rtEvery}
                    onChange={(e) => setRtEvery(e.target.value)}
                  />
                </div>
              )}
              {rtMode === 'daily' && (
                <div className="fld">
                  <label htmlFor="setRtDaily">{t('rtTime')}</label>
                  <input
                    id="setRtDaily"
                    className="mono"
                    placeholder="09:00"
                    value={rtDaily}
                    onChange={(e) => setRtDaily(e.target.value)}
                  />
                </div>
              )}
              {rtMode === 'cron' && (
                <div className="fld">
                  <label htmlFor="setRtCron">Cron</label>
                  <input
                    id="setRtCron"
                    className="mono"
                    placeholder={t('rtCronPh')}
                    value={rtCron}
                    onChange={(e) => setRtCron(e.target.value)}
                  />
                </div>
              )}
              {rtMode === 'once' && (
                <div className="fld">
                  <label htmlFor="setRtRunAt">{t('rtRunAt')}</label>
                  <input
                    id="setRtRunAt"
                    className="mono"
                    placeholder={t('rtRunAtPh')}
                    value={rtRunAt}
                    onChange={(e) => setRtRunAt(e.target.value)}
                  />
                </div>
              )}
            </div>
            {(rtMode === 'daily' || rtMode === 'cron' || rtMode === 'once') && (
              <div className="fld">
                <label htmlFor="setRtTimezone">
                  {t('rtTimezone')} <em>{t('rtOptional')}</em>
                </label>
                <input
                  id="setRtTimezone"
                  className="mono"
                  placeholder={t('rtTimezonePh')}
                  value={rtTimezone}
                  onChange={(e) => setRtTimezone(e.target.value)}
                />
              </div>
            )}
            {rtMode !== 'webhook' && (
              <div className="two">
                <div className="fld">
                  <label htmlFor="setRtWatchCmd">
                    {t('rtWatchCommand')} <em>{t('rtOptional')}</em>
                  </label>
                  <input
                    id="setRtWatchCmd"
                    className="mono"
                    placeholder={t('rtWatchCommandPh')}
                    value={rtWatchCommand}
                    onChange={(e) => setRtWatchCommand(e.target.value)}
                  />
                </div>
                {rtWatchCommand.trim() && (
                  <div className="fld">
                    <label htmlFor="setRtWatchTimeout">{t('rtWatchTimeoutSec')}</label>
                    <input
                      id="setRtWatchTimeout"
                      type="number"
                      min={1}
                      max={300}
                      value={rtWatchTimeoutSec}
                      onChange={(e) => setRtWatchTimeoutSec(e.target.value)}
                    />
                  </div>
                )}
              </div>
            )}
            {rtMode !== 'webhook' && (
              <label className="perm perm-card">
                <input
                  type="checkbox"
                  checked={rtWebhookTrigger}
                  onChange={(e) => setRtWebhookTrigger(e.target.checked)}
                />
                {t('rtAllowWebhook')}
              </label>
            )}
            {(rtMode === 'webhook' || rtWebhookTrigger) && (
              <div className="fld">
                <label htmlFor="setRtSecret">
                  {t('rtWebhookSecret')} <em>{t('rtOptional')}</em>
                </label>
                <input
                  id="setRtSecret"
                  type="password"
                  className="mono"
                  placeholder={rtWebhookSecretSet && !rtClearSecret ? t('rtWebhookSecretSetPh') : t('rtWebhookSecretPh')}
                  value={rtWebhookSecret}
                  disabled={rtClearSecret}
                  onChange={(e) => setRtWebhookSecret(e.target.value)}
                />
                {rtWebhookSecretSet && (
                  <label className="perm perm-card mt-4">
                    <input
                      type="checkbox"
                      checked={rtClearSecret}
                      onChange={(e) => {
                        setRtClearSecret(e.target.checked);
                        if (e.target.checked) setRtWebhookSecret('');
                      }}
                    />
                    {t('rtWebhookClearSecret')}
                  </label>
                )}
              </div>
            )}
            <div className="fld">
              <label htmlFor="setRtWebhookUrl">
                {t('rtWebhookUrl')} <em>{t('rtOptional')}</em>
              </label>
              <input
                id="setRtWebhookUrl"
                className="mono"
                placeholder={t('rtWebhookUrlPh')}
                value={rtWebhookUrl}
                onChange={(e) => setRtWebhookUrl(e.target.value)}
              />
            </div>
            <div className="two">
              <div className="fld">
                <label htmlFor="setRtDelivery">{t('rtMainDelivery')}</label>
                <select id="setRtDelivery" value={rtDelivery} onChange={(e) => setRtDelivery(e.target.value)}>
                  <option value="receipt">{t('rtDeliveryReceiptFull')}</option>
                  <option value="notify">{t('rtDeliveryNotifyFull')}</option>
                  <option value="none">{t('rtDeliveryNoneFull')}</option>
                </select>
              </div>
              <div className="fld">
                <label htmlFor="setRtPerm">{t('rtPermMode')}</label>
                <select id="setRtPerm" value={rtPermMode} onChange={(e) => setRtPermMode(e.target.value)}>
                  <option value="">{t('rtPermFollow')}</option>
                  <option value="auto">{t('rtPermAuto')}</option>
                  <option value="plan">{t('rtPermPlan')}</option>
                </select>
              </div>
            </div>
            <div className="fld">
              <label htmlFor="setRtOnError">{t('rtOnErrorLabel')}</label>
              <select id="setRtOnError" value={rtOnError} onChange={(e) => setRtOnError(e.target.value)}>
                <option value="notify">{t('rtOnErrorNotify')}</option>
                <option value="triage">{t('rtOnErrorTriage')}</option>
                <option value="auto_heal">{t('rtOnErrorAutoHeal')}</option>
              </select>
            </div>
            <RoutineModelFields
              idPrefix="setRt"
              botHarness={selectedBot?.harness || ''}
              botModel={selectedBot?.model || ''}
              harness={rtHarness}
              model={rtModel}
              onHarnessChange={setRtHarness}
              onModelChange={setRtModel}
              settings={settings}
              models={models}
              modelNames={modelNames}
              onLoadModels={onLoadModels}
              lang={lang}
            />
            <div className="fld">
              <label htmlFor="setRtPrompt">{t('rtPrompt')}</label>
              <textarea
                id="setRtPrompt"
                rows={4}
                className="ta-sm ta-font"
                placeholder={t('rtPromptPh')}
                value={rtPrompt}
                onChange={(e) => setRtPrompt(e.target.value)}
              />
            </div>
            <label className="perm perm-card">
              <input type="checkbox" checked={rtEnabled} onChange={(e) => setRtEnabled(e.target.checked)} />
              {t('rtEnabled')}
            </label>
          </div>
          <div className="dlg-f">
            <button type="button" className="btn" disabled={rtSaving} onClick={() => setFormOpen(false)}>
              {t('cancel')}
            </button>
            <button type="button" className="btn go" disabled={rtSaving} onClick={() => void saveRoutine()}>
              {rtSaving ? t('saving') : t('save')}
            </button>
          </div>
        </div>
      </div>,
      document.body
    );
  };

  return (
    <div className="tab-pane active">
      <section className="set-card">
        <div className="set-card-hd">
          <div>
            <h2>
              <span>{t('tabRoutines')}</span>
              {counts.total > 0 && (
                <>
                  {' '}
                  <em>{t('rtCount', { n: counts.total })}</em>
                </>
              )}
            </h2>
          </div>
          <div className="prj-hd-acts">
            <button
              type="button"
              className="mp"
              disabled={loading}
              onClick={() => void loadAll(false)}
            >
              {t('refresh')}
            </button>
            <button
              type="button"
              id="setRtAddBtn"
              className="mp go"
              disabled={bots.length === 0}
              onClick={() => openEditor('')}
            >
              {t('rtAddForBot')}
            </button>
          </div>
        </div>

        <div className="rt-set-filters">
          <div className="mem-scope-seg" role="tablist" aria-label={t('tabRoutines')}>
            {(
              [
                ['all', t('rtFilterAll')],
                ['enabled', t('rtFilterEnabled')],
                ['error', counts.errors > 0 ? `${t('rtFilterError')} (${counts.errors})` : t('rtFilterError')],
                ['disabled', t('rtFilterDisabled')],
              ] as [RoutineStatusFilter, string][]
            ).map(([val, lbl]) => (
              <button
                key={val}
                type="button"
                role="tab"
                aria-selected={statusFilter === val}
                className={`mp${statusFilter === val ? ' on' : ''}`}
                onClick={() => setStatusFilter(val)}
              >
                {lbl}
              </button>
            ))}
          </div>

          <div className="rt-set-filter-bar">
            <select
              aria-label={t('rtBotField')}
              value={botFilter}
              onChange={(e) => setBotFilter(e.target.value)}
            >
              <option value="">{t('rtFilterBotAll')}</option>
              {bots.map((b) => (
                <option key={b.id} value={b.id}>
                  {b.name || b.id}
                </option>
              ))}
            </select>
            <input
              type="search"
              className="rt-set-search"
              aria-label={t('rtSearchPh')}
              placeholder={t('rtSearchPh')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </div>
        </div>
      </section>

      {loadErr && <div className="msg-err">{loadErr}</div>}

      {loading && routines.length === 0 ? (
        <section className="set-card">
          <p className="set-card-desc">{t('loadingEllipsis')}</p>
        </section>
      ) : bots.length === 0 ? (
        <section className="set-card">
          <p className="set-card-desc">{t('rtNoBots')}</p>
        </section>
      ) : grouped.length === 0 ? (
        <section className="set-card">
          <p className="set-card-desc">{routines.length === 0 ? t('rtEmpty') : t('rtEmptyFiltered')}</p>
        </section>
      ) : (
        grouped.map((group) => (
          <div key={group.botId} className="set-group">
            <div className="set-group-hd">
              <div className="rt-set-bot-hd">
                <BotAvatar id={group.botId} bots={bots} className="rt-set-bot-av" />
                <span className="rt-set-bot-name">{group.botName}</span>
                <span className="rt-set-bot-count">{t('rtCount', { n: group.items.length })}</span>
              </div>
              <div className="row-inline-sm">
                {group.items.some((rt) => isRoutineFailing(rt)) && (
                  <button
                    type="button"
                    className="mp"
                    onClick={async () => {
                      setLoadErr('');
                      try {
                        await ackAllRoutineErrors(group.botId);
                        await loadAll(true);
                      } catch (e) {
                        if (e instanceof Error && e.message !== 'unauthorized') setLoadErr(e.message);
                      }
                    }}
                  >
                    {t('rtAckAllErrors')}
                  </button>
                )}
                <button
                  type="button"
                  className="mp"
                  onClick={() => openEditor(group.botId)}
                >
                  {t('addShort')}
                </button>
              </div>
            </div>
            <section className="set-card set-card-rows">
              {group.items.map((rt) => {
                const bid = rt.botId || group.botId;
                const rowKey = `${bid}/${rt.id}`;
                const trig = [
                  (rt.everyMinutes || 0) > 0 ? t('rtEveryShort', { n: rt.everyMinutes || 0 }) : '',
                  rt.dailyAt ? t('rtDailyShort', { time: rt.dailyAt }) : '',
                  rt.cron ? `Cron ${rt.cron}` : '',
                  rt.runAt ? t('rtRunAtShort', { time: rt.runAt }) : '',
                  rt.webhookTrigger ? t('rtWebhookTag') : '',
                ]
                  .filter(Boolean)
                  .join(' · ');
                const nextTxt =
                  rt.enabled && rt.nextRunAt
                    ? t('rtNextAt', {
                        time: (() => {
                          const d = new Date(rt.nextRunAt);
                          if (rt.runAt && !Number.isNaN(d.getTime()) && d.toDateString() !== new Date().toDateString()) {
                            return formatStamp(rt.nextRunAt, lang);
                          }
                          return d.toLocaleTimeString(lang === 'en' ? 'en-US' : 'zh-CN', {
                            hour: '2-digit',
                            minute: '2-digit',
                            second: rt.cron ? '2-digit' : undefined,
                          });
                        })(),
                      })
                    : '';
                const lastTxt =
                  !nextTxt && rt.lastRun
                    ? t('rtLastRun', { time: formatStamp(rt.lastRun.finishedAt || rt.lastRun.startedAt, lang) })
                    : '';
                const watchExit = rt.watchState?.lastExitCode ?? 0;
                const watchFailTxt =
                  rt.watchCommand?.trim() && watchExit !== 0
                    ? `${t('rtWatchTag')} · ${t('rtWatchFailed', { code: watchExit })}`
                    : '';
                const meta = [trig, nextTxt || lastTxt].filter(Boolean).join(' · ');

                const runsOpen = expandedRunsKey === rowKey;
                const runsList = runsByKey[rowKey] || [];
                const lastErr = (rt.lastRun?.error || '').trim() || watchFailTxt;
                const rawErr = !rt.running && (rt.lastRun?.status === 'error' || Boolean(watchFailTxt));
                const isActiveError = !rt.running && (typeof rt.hasActiveError === 'boolean' ? rt.hasActiveError : rawErr);
                const isErrorAcked = rawErr && !isActiveError && Boolean(rt.errorAcked);
                const latestTaskId = rt.lastRun?.id && rt.lastRun.id.startsWith('tsk_') ? rt.lastRun.id : '';
                const statusInfo = rt.running
                  ? { label: t('rtStatusRunning'), tone: 'ok', dot: true, pulse: true }
                  : isActiveError
                    ? { label: t('rtStatusError'), tone: 'bad', dot: true, pulse: false }
                    : isErrorAcked
                      ? { label: t('rtErrorAcked'), tone: 'mute', dot: false, pulse: false }
                      : !rt.enabled
                        ? { label: t('rtDisabled'), tone: 'mute', dot: false, pulse: false }
                        : rt.lastRun?.status === 'ok'
                          ? { label: t('rtStatusOk'), tone: 'ok', dot: true, pulse: false }
                          : rt.lastRun?.status === 'silent'
                            ? { label: t('rtStatusSilent'), tone: 'mute', dot: false, pulse: false }
                            : null;

                return (
                  <div key={rowKey} className="set-row-block">
                    <div className="mem-top rt-set-row-top">
                      <div className="mem-meta">
                        <span className="rt-title">{rt.name || rt.id}</span>
                      </div>
                      <div className="prov-acts">
                        <button
                          type="button"
                          className="mem-act"
                          onClick={async () => {
                            setLoadErr('');
                            try {
                              await api(
                                `/api/bots/${encodeURIComponent(bid)}/routines/${encodeURIComponent(rt.id)}`,
                                { method: 'PATCH', body: { enabled: !rt.enabled } }
                              );
                              await loadAll(true);
                            } catch (e) {
                              if (e instanceof Error && e.message !== 'unauthorized') setLoadErr(e.message);
                            }
                          }}
                        >
                          {rt.enabled ? t('rtDisableBtn') : t('rtEnableBtn')}
                        </button>
                        <button
                          type="button"
                          className="mem-act"
                          disabled={rt.running}
                          onClick={async () => {
                            setLoadErr('');
                            try {
                              await api(
                                `/api/bots/${encodeURIComponent(bid)}/routines/${encodeURIComponent(rt.id)}/run?async=1`,
                                { method: 'POST' }
                              );
                              onToast(t('rtTriggered', { name: rt.name }));
                              await loadAll(true);
                            } catch (e) {
                              if (e instanceof Error && e.message !== 'unauthorized') setLoadErr(e.message);
                            }
                          }}
                        >
                          {rt.running ? t('rtRunningBtn') : t('rtRunBtn')}
                        </button>
                        {onInspectTask && latestTaskId && (
                          <button
                            type="button"
                            className="mem-act"
                            onClick={() => onInspectTask(bid, latestTaskId)}
                          >
                            {t('rtViewLatestRun')}
                          </button>
                        )}
                        {isActiveError && (
                          <button
                            type="button"
                            className="mem-act"
                            onClick={async () => {
                              setLoadErr('');
                              try {
                                await ackRoutineError(bid, rt.id, false);
                                await loadAll(true);
                              } catch (e) {
                                if (e instanceof Error && e.message !== 'unauthorized') setLoadErr(e.message);
                              }
                            }}
                          >
                            {t('rtAckError')}
                          </button>
                        )}
                        {isErrorAcked && (
                          <button
                            type="button"
                            className="mem-act"
                            onClick={async () => {
                              setLoadErr('');
                              try {
                                await ackRoutineError(bid, rt.id, true);
                                await loadAll(true);
                              } catch (e) {
                                if (e instanceof Error && e.message !== 'unauthorized') setLoadErr(e.message);
                              }
                            }}
                          >
                            {t('rtUnackError')}
                          </button>
                        )}
                        <button
                          type="button"
                          className={`mem-act${runsOpen ? ' on' : ''}`}
                          onClick={() => {
                            if (runsOpen) {
                              setExpandedRunsKey('');
                            } else {
                              setExpandedRunsKey(rowKey);
                              void loadRuns(bid, rt.id);
                            }
                          }}
                        >
                          {runsOpen ? t('rtRunsHide') : t('rtRunsBtn')}
                        </button>
                        <button type="button" className="mem-act" onClick={() => openEditor(bid, rt)}>
                          {t('rtEditBtn')}
                        </button>
                        {rt.webhookTrigger && rt.webhookPath && (
                          <button
                            type="button"
                            className="mem-act"
                            onClick={() => {
                              const fullUrl = `${window.location.origin}${rt.webhookPath}`;
                              void navigator.clipboard?.writeText(fullUrl).then(() => onToast(t('rtWebhookCopied')));
                            }}
                          >
                            {t('rtCopyWebhook')}
                          </button>
                        )}
                        <button
                          type="button"
                          className="mem-act bad"
                          onClick={() => {
                            onConfirm({
                              title: t('rtDeleteTitle', { name: rt.name || rt.id }),
                              text: t('rtDeleteDesc'),
                              okText: t('delBtn'),
                              okClass: 'bad',
                              onOk: async () => {
                                await api(
                                  `/api/bots/${encodeURIComponent(bid)}/routines/${encodeURIComponent(rt.id)}`,
                                  { method: 'DELETE' }
                                );
                                onToast(t('rtDeleted'));
                                await loadAll(true);
                              },
                            });
                          }}
                        >
                          {t('delBtn')}
                        </button>
                      </div>
                    </div>
                    {(statusInfo || meta) && (
                      <div className="mem-time rt-meta-line">
                        {statusInfo && (
                          <span className={`st-ind ${statusInfo.tone}`}>
                            {statusInfo.dot && <span className={`st-dot${statusInfo.pulse ? ' pulse' : ''}`} />}
                            {statusInfo.label}
                          </span>
                        )}
                        {statusInfo && meta && <span className="st-sep">·</span>}
                        {meta && <span className="rt-meta-txt">{meta}</span>}
                      </div>
                    )}
                    {lastErr &&
                      (onInspectTask && latestTaskId ? (
                        <button
                          type="button"
                          className={`rt-set-err rt-err-btn${isErrorAcked ? ' acked' : ''}`}
                          onClick={() => onInspectTask(bid, latestTaskId)}
                        >
                          {lastErr}
                        </button>
                      ) : (
                        <div className={`rt-set-err${isErrorAcked ? ' acked' : ''}`}>{lastErr}</div>
                      ))}
                    {runsOpen && (
                      <div className="rt-set-runs">
                        {runsErr && <div className="msg-err">{runsErr}</div>}
                        {runsLoadingKey === rowKey && runsList.length === 0 ? (
                          <div className="set-card-desc">{t('loadingEllipsis')}</div>
                        ) : runsList.length === 0 ? (
                          <div className="set-card-desc">{t('rtRunsEmpty')}</div>
                        ) : (
                          runsList.map((run, rIdx) => {
                            const trigLbl =
                              run.trigger === 'manual'
                                ? t('rtTriggerManual')
                                : run.trigger === 'webhook'
                                  ? t('rtTriggerWebhook')
                                  : t('rtTriggerSchedule');
                            const runMeta = [
                              trigLbl,
                              run.harness ? harnessDisplayLabel(run.harness, settings) : '',
                              run.model || '',
                              formatDurationMs(run.durationMs),
                              run.costUsd ? `$${Number(run.costUsd).toFixed(4)}` : '',
                              formatStamp(run.startedAt || run.finishedAt, lang),
                            ]
                              .filter(Boolean)
                              .join(' · ');
                            const runOut = (run.output || '').trim();
                            const runErr = (run.error || '').trim();
                            const canTrace = Boolean(onInspectTask && run.id && run.id.startsWith('tsk_'));
                            return (
                              <div key={run.id || `${rowKey}-${rIdx}`} className="mem-row">
                                <div className="mem-top">
                                  <div className="mem-meta">
                                    {run.status === 'ok' ? (
                                      <span className="mp ok">{t('rtStatusOk')}</span>
                                    ) : run.status === 'silent' ? (
                                      <span className="mp">{t('rtStatusSilent')}</span>
                                    ) : run.status === 'error' ? (
                                      <span className="mp bad">{t('rtStatusError')}</span>
                                    ) : (
                                      <span className="mp">{run.status}</span>
                                    )}
                                  </div>
                                  {canTrace && run.id && (
                                    <button
                                      type="button"
                                      className="mp"
                                      onClick={() => onInspectTask?.(bid, run.id!)}
                                    >
                                      {t('rtOpenTask')}
                                    </button>
                                  )}
                                </div>
                                {runMeta && <div className="mem-time mt-4">{runMeta}</div>}
                                {runErr && <div className="rt-set-err">{runErr}</div>}
                                {runOut && <div className="mem-txt">{runOut}</div>}
                              </div>
                            );
                          })
                        )}
                      </div>
                    )}
                  </div>
                );
              })}
            </section>
          </div>
        ))
      )}

      {renderFormModal()}
    </div>
  );
};
