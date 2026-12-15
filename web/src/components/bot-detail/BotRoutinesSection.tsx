import React, { useEffect, useState } from 'react';
import type { ConfirmOptions, ResolvedLang, RoutineItem, RoutineRun, SettingsData } from '../../types';
import { ackAllRoutineErrors, ackRoutineError, api } from '../../lib/api';
import { harnessDisplayLabel } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { formatDurationMs, formatStamp } from '../../lib/theme';
import { RoutineModelFields } from '../RoutineModelFields';

type RoutineTriggerMode = 'interval' | 'daily' | 'cron' | 'once' | 'webhook';

interface BotRoutinesSectionProps {
  open: boolean;
  botId: string;
  botHarness?: string;
  botModel?: string;
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  routineRefreshSeq: number;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onLoadModels?: (harness: string, force?: boolean) => Promise<unknown>;
  onInspectTask?: (taskId: string) => void;
}

export const BotRoutinesSection: React.FC<BotRoutinesSectionProps> = ({
  open,
  botId,
  botHarness = '',
  botModel = '',
  settings,
  models,
  modelNames = {},
  routineRefreshSeq,
  lang,
  onToast,
  onConfirm,
  onLoadModels,
  onInspectTask,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [routines, setRoutines] = useState<RoutineItem[]>([]);
  const [rtLoading, setRtLoading] = useState(false);
  const [rtErr, setRtErr] = useState('');
  const [rtFormOpen, setRtFormOpen] = useState(false);
  const [rtEditId, setRtEditId] = useState('');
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
  const [expandedRunsId, setExpandedRunsId] = useState('');
  const [runsByRoutine, setRunsByRoutine] = useState<Record<string, RoutineRun[]>>({});
  const [runsLoadingId, setRunsLoadingId] = useState('');
  const [runsErr, setRunsErr] = useState('');

  const loadRoutineRuns = async (targetBotId: string, routineId: string) => {
    setRunsLoadingId(routineId);
    setRunsErr('');
    try {
      const d = await api<{ runs?: RoutineRun[] }>(
        `/api/bots/${encodeURIComponent(targetBotId)}/routine-runs?routineId=${encodeURIComponent(routineId)}&limit=20`
      );
      setRunsByRoutine((prev) => ({ ...prev, [routineId]: d.runs || [] }));
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setRunsErr(e.message);
    } finally {
      setRunsLoadingId((cur) => (cur === routineId ? '' : cur));
    }
  };

  const loadRoutines = async (targetBotId: string) => {
    if (!routines.length) setRtLoading(true);
    setRtErr('');
    try {
      const d = await api<{ routines?: RoutineItem[] }>(`/api/bots/${encodeURIComponent(targetBotId)}/routines`);
      setRoutines(d.routines || []);
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setRtErr(e.message);
    } finally {
      setRtLoading(false);
    }
  };

  useEffect(() => {
    if (!open || !botId) return;
    setRtFormOpen(false);
    setRtErr('');
    setExpandedRunsId('');
    setRunsByRoutine({});
    setRunsErr('');
    void loadRoutines(botId);
  }, [open, botId]);

  useEffect(() => {
    if (open && botId && routineRefreshSeq > 0) {
      void loadRoutines(botId);
      if (expandedRunsId) {
        void loadRoutineRuns(botId, expandedRunsId);
      }
    }
  }, [routineRefreshSeq, open, botId]);

  const openRoutineForm = (rt?: RoutineItem) => {
    setRtErr('');
    setRtEditId(rt?.id || '');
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
    setRtDaily(rt?.dailyAt || '09:00');
    setRtCron(rt?.cron || '0 9 * * 1-5');
    setRtRunAt(rt?.runAt || '');
    setRtTimezone(rt?.timezone || '');
    setRtWatchCommand(rt?.watchCommand || '');
    setRtWatchTimeoutSec(rt?.watchTimeoutSec && rt.watchTimeoutSec > 0 ? String(rt.watchTimeoutSec) : '30');
    setRtWebhookTrigger(Boolean(rt?.webhookTrigger) || mode === 'webhook');
    setRtWebhookSecret('');
    setRtWebhookSecretSet(Boolean(rt?.webhookSecretSet));
    setRtClearSecret(false);
    setRtWebhookUrl(rt?.webhookUrl || '');
    setRtDelivery(rt?.mainDelivery || 'receipt');
    setRtPermMode(rt?.permissionMode || '');
    setRtOnError(rt?.onError || 'notify');
    setRtHarness(rt?.harness || '');
    setRtModel(rt?.model || '');
    setRtPrompt(rt?.prompt || '');
    setRtEnabled(rt ? rt.enabled !== false : true);
    setRtFormOpen(true);
  };

  const saveRoutine = async () => {
    if (!botId) return;
    const name = rtName.trim();
    const prompt = rtPrompt.trim();
    if (!name) {
      setRtErr(t('rtNameRequired'));
      return;
    }
    if (!prompt) {
      setRtErr(t('rtPromptRequired'));
      return;
    }
    const everyMinutes = rtMode === 'interval' ? parseInt(rtEvery, 10) : 0;
    const dailyAt = rtMode === 'daily' ? rtDaily.trim() : '';
    const cronExpr = rtMode === 'cron' ? rtCron.trim() : '';
    const runAt = rtMode === 'once' ? rtRunAt.trim() : '';
    const supportsTimezone = rtMode === 'daily' || rtMode === 'cron' || rtMode === 'once';
    const timezone = supportsTimezone ? rtTimezone.trim() : '';
    const supportsWatch = rtMode !== 'webhook';
    const watchCommand = supportsWatch ? rtWatchCommand.trim() : '';
    const webhookTrigger = rtMode === 'webhook' ? true : rtWebhookTrigger;
    if (rtMode === 'interval' && !(everyMinutes > 0)) {
      setRtErr(t('rtEveryPositive'));
      return;
    }
    if (rtMode === 'daily' && !/^\d{2}:\d{2}$/.test(dailyAt)) {
      setRtErr(t('rtTimeFormatErr'));
      return;
    }
    if (rtMode === 'cron' && !cronExpr) {
      setRtErr(t('rtCronRequired'));
      return;
    }
    if (rtMode === 'once' && !runAt) {
      setRtErr(t('rtRunAtRequired'));
      return;
    }
    let watchTimeoutSec = 0;
    if (watchCommand) {
      const rawTimeout = rtWatchTimeoutSec.trim();
      if (rawTimeout !== '') {
        if (!/^\d+$/.test(rawTimeout)) {
          setRtErr(t('rtWatchTimeoutRange'));
          return;
        }
        const parsed = Number(rawTimeout);
        if (!Number.isInteger(parsed) || parsed < 1 || parsed > 300) {
          setRtErr(t('rtWatchTimeoutRange'));
          return;
        }
        watchTimeoutSec = parsed;
      }
    }

    setRtSaving(true);
    setRtErr('');
    const body: Record<string, unknown> = {
      name,
      everyMinutes,
      dailyAt,
      cron: cronExpr,
      runAt,
      timezone,
      webhookTrigger,
      webhookUrl: rtWebhookUrl.trim(),
      watchCommand,
      watchTimeoutSec,
      prompt,
      harness: rtHarness.trim(),
      model: rtModel.trim(),
      mainDelivery: rtDelivery,
      permissionMode: rtPermMode,
      onError: rtOnError,
      enabled: rtEnabled,
    };
    if (rtClearSecret) {
      body.clearWebhookSecret = true;
    } else if (rtWebhookSecret.trim()) {
      body.webhookSecret = rtWebhookSecret.trim();
    }
    try {
      if (rtEditId) {
        await api(`/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(rtEditId)}`, {
          method: 'PATCH',
          body,
        });
        onToast(t('rtUpdated'));
      } else {
        await api(`/api/bots/${encodeURIComponent(botId)}/routines`, {
          method: 'POST',
          body,
        });
        onToast(t('rtCreated'));
      }
      setRtFormOpen(false);
      await loadRoutines(botId);
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') setRtErr(e.message);
    } finally {
      setRtSaving(false);
    }
  };

  const modeSelectField = (
    <div className="fld">
      <label>{t('rtTriggerMode')}</label>
      <select
        id="pRtMode"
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
  );

  const activeErrorCount = routines.filter((rt) => {
    if (rt.running) return false;
    if (typeof rt.hasActiveError === 'boolean') return rt.hasActiveError;
    const wExit = rt.watchState?.lastExitCode ?? 0;
    return rt.lastRun?.status === 'error' || Boolean(rt.watchCommand?.trim() && wExit !== 0);
  }).length;

  return (
    <>
    <div className="sec row-between">
      <span>{t('routines')}</span>
      <div className="row-inline-sm">
        {activeErrorCount > 0 && (
          <button
            type="button"
            className="mp"
            onClick={async () => {
              setRtErr('');
              try {
                await ackAllRoutineErrors(botId);
                await loadRoutines(botId);
              } catch (e) {
                if (e instanceof Error && e.message !== 'unauthorized') setRtErr(e.message);
              }
            }}
          >
            {t('rtAckAllErrors')}
          </button>
        )}
        <button
          type="button"
          id="pRtAddToggle"
          className="mp go"
          onClick={() => {
            if (!rtFormOpen || rtEditId) openRoutineForm();
            else setRtFormOpen(false);
          }}
        >
          {t('addShort')}
        </button>
      </div>
    </div>
    {rtFormOpen && (
      <div id="pRtFormBox" className="add-prov mem-add mb-8">
        <div className="fld">
          <label>{t('name')}</label>
          <input id="pRtName" placeholder={t('rtNamePh')} value={rtName} onChange={(e) => setRtName(e.target.value)} />
        </div>
        {rtMode === 'interval' || rtMode === 'daily' ? (
          <div className="two">
            {modeSelectField}
            {rtMode === 'interval' ? (
              <div className="fld" id="pRtEveryWrap">
                <label>{t('rtEveryMinutes')}</label>
                <input
                  id="pRtEvery"
                  className="mono"
                  type="number"
                  min={1}
                  value={rtEvery}
                  onChange={(e) => setRtEvery(e.target.value)}
                />
              </div>
            ) : (
              <div className="fld" id="pRtDailyWrap">
                <label>
                  {t('rtTime')} <em>HH:MM</em>
                </label>
                <input
                  id="pRtDaily"
                  className="mono"
                  placeholder="09:00"
                  value={rtDaily}
                  onChange={(e) => setRtDaily(e.target.value)}
                />
              </div>
            )}
          </div>
        ) : (
          <>
            {modeSelectField}
            {rtMode === 'cron' ? (
              <div className="fld" id="pRtCronWrap">
                <label>{t('rtCronExpr')}</label>
                <input
                  id="pRtCron"
                  className="mono"
                  placeholder={t('rtCronPh')}
                  value={rtCron}
                  onChange={(e) => setRtCron(e.target.value)}
                />
                <div className="set-card-desc mt-4">{t('rtCronHint')}</div>
              </div>
            ) : rtMode === 'once' ? (
              <div className="fld" id="pRtRunAtWrap">
                <label>{t('rtRunAt')}</label>
                <input
                  id="pRtRunAt"
                  className="mono"
                  placeholder={t('rtRunAtPh')}
                  value={rtRunAt}
                  onChange={(e) => setRtRunAt(e.target.value)}
                />
              </div>
            ) : null}
          </>
        )}
        {(rtMode === 'daily' || rtMode === 'cron' || rtMode === 'once') && (
          <div className="fld" id="pRtTimezoneWrap">
            <label>
              {t('rtTimezone')} <em>{t('rtOptional')}</em>
            </label>
            <input
              id="pRtTimezone"
              className="mono"
              placeholder={t('rtTimezonePh')}
              value={rtTimezone}
              onChange={(e) => setRtTimezone(e.target.value)}
            />
          </div>
        )}
        {rtMode !== 'webhook' && (
          <>
            <div className="fld" id="pRtWatchCommandWrap">
              <label>
                {t('rtWatchCommand')} <em>{t('rtOptional')}</em>
              </label>
              <input
                id="pRtWatchCommand"
                className="mono"
                placeholder={t('rtWatchCommandPh')}
                value={rtWatchCommand}
                onChange={(e) => setRtWatchCommand(e.target.value)}
              />
            </div>
            {rtWatchCommand.trim() !== '' && (
              <div className="fld" id="pRtWatchTimeoutWrap">
                <label>
                  {t('rtWatchTimeoutSec')} <em>1–300</em>
                </label>
                <input
                  id="pRtWatchTimeoutSec"
                  className="mono"
                  type="number"
                  min={1}
                  max={300}
                  placeholder="30"
                  value={rtWatchTimeoutSec}
                  onChange={(e) => setRtWatchTimeoutSec(e.target.value)}
                />
              </div>
            )}
          </>
        )}
        {rtMode !== 'webhook' && (
          <label className="perm perm-card mb-6">
            <input
              type="checkbox"
              id="pRtWebhookTrigger"
              checked={rtWebhookTrigger}
              onChange={(e) => setRtWebhookTrigger(e.target.checked)}
            />
            {t('rtAllowWebhook')}
          </label>
        )}
        {(rtMode === 'webhook' || rtWebhookTrigger) && (
          <div className="fld">
            <label>
              {t('rtWebhookSecret')} <em>{t('rtOptional')}</em>
            </label>
            <input
              id="pRtWebhookSecret"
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
          <label>
            {t('rtWebhookUrl')} <em>{t('rtOptional')}</em>
          </label>
          <input
            id="pRtWebhookUrl"
            className="mono"
            placeholder={t('rtWebhookUrlPh')}
            value={rtWebhookUrl}
            onChange={(e) => setRtWebhookUrl(e.target.value)}
          />
        </div>
        <div className="two">
          <div className="fld">
            <label>{t('rtMainDelivery')}</label>
            <select id="pRtDelivery" value={rtDelivery} onChange={(e) => setRtDelivery(e.target.value)}>
              <option value="receipt">{t('rtDeliveryReceiptFull')}</option>
              <option value="notify">{t('rtDeliveryNotifyFull')}</option>
              <option value="none">{t('rtDeliveryNoneFull')}</option>
            </select>
          </div>
          <div className="fld">
            <label>{t('rtPermMode')}</label>
            <select id="pRtPermMode" value={rtPermMode} onChange={(e) => setRtPermMode(e.target.value)}>
              <option value="">{t('rtPermFollow')}</option>
              <option value="auto">{t('rtPermAuto')}</option>
              <option value="plan">{t('rtPermPlan')}</option>
            </select>
          </div>
        </div>
        <div className="fld">
          <label>{t('rtOnErrorLabel')}</label>
          <select id="pRtOnError" value={rtOnError} onChange={(e) => setRtOnError(e.target.value)}>
            <option value="notify">{t('rtOnErrorNotify')}</option>
            <option value="triage">{t('rtOnErrorTriage')}</option>
            <option value="auto_heal">{t('rtOnErrorAutoHeal')}</option>
          </select>
        </div>
        <RoutineModelFields
          idPrefix="pRt"
          botHarness={botHarness}
          botModel={botModel}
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
          <label>{t('rtPrompt')}</label>
          <textarea
            id="pRtPrompt"
            rows={3}
            className="ta-sm ta-font"
            placeholder={t('rtPromptPh')}
            value={rtPrompt}
            onChange={(e) => setRtPrompt(e.target.value)}
          />
        </div>
        <div className="row-between row-wrap">
          <label className="perm perm-card">
            <input
              type="checkbox"
              id="pRtEnabled"
              checked={rtEnabled}
              onChange={(e) => setRtEnabled(e.target.checked)}
            />
            {t('rtEnabled')}
          </label>
          <div className="row-inline-sm">
            <button
              type="button"
              id="pRtCancel"
              className="mp"
              onClick={() => {
                setRtFormOpen(false);
                setRtErr('');
              }}
            >
              {t('cancel')}
            </button>
            <button
              type="button"
              id="pRtSave"
              className="mp go"
              disabled={rtSaving}
              onClick={() => void saveRoutine()}
            >
              {t('save')}
            </button>
          </div>
        </div>
      </div>
    )}

    <div id="pRtList" className="stack6">
      {rtLoading && routines.length === 0 ? (
        <div className="set-card-desc">{t('loadingEllipsis')}</div>
      ) : routines.length === 0 ? (
        <div className="set-card-desc">{t('rtEmpty')}</div>
      ) : (
        routines.map((rt) => {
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
          const runsOpen = expandedRunsId === rt.id;
          const runsList = runsByRoutine[rt.id] || [];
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
            <div key={rt.id} className="mem-row">
              <div className="mem-meta">
                <span className="rt-title">{rt.name}</span>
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
                    onClick={() => onInspectTask(latestTaskId)}
                  >
                    {lastErr}
                  </button>
                ) : (
                  <div className={`rt-set-err${isErrorAcked ? ' acked' : ''}`}>{lastErr}</div>
                ))}
              <div className="prov-acts mt-6">
                <button
                  type="button"
                  className="mem-act"
                  onClick={async () => {
                    setRtErr('');
                    try {
                      await api(`/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(rt.id)}`, {
                        method: 'PATCH',
                        body: { enabled: !rt.enabled },
                      });
                      await loadRoutines(botId);
                    } catch (e) {
                      if (e instanceof Error && e.message !== 'unauthorized') setRtErr(e.message);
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
                    setRtErr('');
                    try {
                      await api(
                        `/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(rt.id)}/run?async=1`,
                        { method: 'POST' }
                      );
                      onToast(t('rtTriggered', { name: rt.name }));
                      await loadRoutines(botId);
                    } catch (e) {
                      if (e instanceof Error && e.message !== 'unauthorized') setRtErr(e.message);
                    }
                  }}
                >
                  {rt.running ? t('rtRunningBtn') : t('rtRunBtn')}
                </button>
                {onInspectTask && latestTaskId && (
                  <button
                    type="button"
                    className="mem-act"
                    onClick={() => onInspectTask(latestTaskId)}
                  >
                    {t('rtViewLatestRun')}
                  </button>
                )}
                {isActiveError && (
                  <button
                    type="button"
                    className="mem-act"
                    onClick={async () => {
                      setRtErr('');
                      try {
                        await ackRoutineError(botId, rt.id, false);
                        await loadRoutines(botId);
                      } catch (e) {
                        if (e instanceof Error && e.message !== 'unauthorized') setRtErr(e.message);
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
                      setRtErr('');
                      try {
                        await ackRoutineError(botId, rt.id, true);
                        await loadRoutines(botId);
                      } catch (e) {
                        if (e instanceof Error && e.message !== 'unauthorized') setRtErr(e.message);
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
                      setExpandedRunsId('');
                    } else {
                      setExpandedRunsId(rt.id);
                      void loadRoutineRuns(botId, rt.id);
                    }
                  }}
                >
                  {runsOpen ? t('rtRunsHide') : t('rtRunsBtn')}
                </button>
                <button type="button" className="mem-act" onClick={() => openRoutineForm(rt)}>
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
                      title: t('rtDeleteTitle', { name: rt.name }),
                      text: t('rtDeleteDesc'),
                      okText: t('delBtn'),
                      okClass: 'bad',
                      onOk: async () => {
                        await api(
                          `/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(rt.id)}`,
                          { method: 'DELETE' }
                        );
                        onToast(t('rtDeleted'));
                        await loadRoutines(botId);
                      },
                    });
                  }}
                >
                  {t('delBtn')}
                </button>
              </div>
              {runsOpen && (
                <div className="stack6 mt-6">
                  {runsErr && <div className="msg-err">{runsErr}</div>}
                  {runsLoadingId === rt.id && runsList.length === 0 ? (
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
                        <div key={run.id || `${rt.id}-${rIdx}`} className="mem-row">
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
                                onClick={() => onInspectTask?.(run.id!)}
                              >
                                {t('rtOpenTask')}
                              </button>
                            )}
                          </div>
                          {runMeta && <div className="mem-time mt-4">{runMeta}</div>}
                          {runErr && <div className="msg-err mt-4">{runErr}</div>}
                          {runOut && <div className="mem-txt mt-4">{runOut}</div>}
                        </div>
                      );
                    })
                  )}
                </div>
              )}
            </div>
          );
        })
      )}
    </div>
    <div id="pRtErr" className="msg-err">
      {rtErr}
    </div>
    </>
  );
};
