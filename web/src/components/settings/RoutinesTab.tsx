import '../../styles/features/projects.css';
import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  BotStatus,
  ClusterStatus,
  ConfirmOptions,
  HarnessInfo,
  ResolvedLang,
  RoutineItem,
  RoutineRun,
  SettingsData,
  VaultItemSummary,
} from '../../types';
import { api } from '../../lib/api';
import { ackAllRoutineErrors, ackRoutineError, fetchAllRoutines } from '../../lib/apiExtra';
import { fetchVaultItems } from '../../lib/apiVault';
import {
  formatCompactModelLabelWithLogo,
  formatCompactModelSummary,
  formatThinkingLevelLabel,
  resolveCatalogForModel,
  resolveRoutineModelContext,
  splitCompactModelDisplay,
} from '../../lib/composerModel';
import { harnessDisplayLabel, installedHarnesses } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { formatModelFallbackNotice } from '../../lib/modelFallback';
import { hasRoutinePortabilityRisk, nextFailoverPolicyForTargetDevice } from '../../lib/routinePortability';
import {
  buildRoutineSearchIndex,
  filterRoutineSearchEntries,
  isRoutineFailing,
  type RoutineStatusFilter,
} from '../../lib/routineSearch';
import type { RoutineTemplateDraft, RoutineTemplateId } from '../../lib/routineTemplates';
import { botColor, botThemeVars, formatDurationMs, formatStamp, formatTimeOnly } from '../../lib/theme';
import { COMMON_IANA_TIMEZONES, ROUTINE_TIMEZONE_DATALIST_ID } from '../../lib/timezone';
import { BotAvatar } from '../BotAvatar';
import { HarnessIcon } from '../HarnessIcon';
import { PebbleSwitch } from '../PebblePrimitives';
import { RoutineModelFields } from '../RoutineModelFields';
import { RoutineTemplateStrip } from '../RoutineTemplateStrip';
import { TravelTimezoneBanner, type TravelTimezoneConfirmOptions } from '../TravelTimezoneBanner';
import { UnifiedModelMenu } from '../UnifiedModelMenu';
import { VaultEnvRefsField, normalizeEnvRefs } from '../bot-detail/VaultEnvRefsField';
import { formatBinsCSV, parseBinsCSV } from '../bot-detail/BotRuntimeEnvSection';

type RoutineTriggerMode = 'interval' | 'daily' | 'cron' | 'once' | 'webhook';

interface PopoverCoords {
  left: number;
  width: number;
  top?: number;
  bottom?: number;
  maxHeight: number;
}

interface ResolvedDisplayModel {
  effectiveHarness: string;
  isCustom: boolean;
  displayText: string;
  fullTitle: string;
  resolvedDefaultModel: string;
}

const EMPTY_HARNESSES: HarnessInfo[] = [];

function orderPickerHarnesses(
  harnesses: readonly HarnessInfo[],
  selectedHarness: string,
  defaultHarness: string,
  models: Readonly<Record<string, readonly string[]>>
): HarnessInfo[] {
  const seen = new Set<string>();
  const out: HarnessInfo[] = [];
  const anyInstalled = harnesses.some((h) => h.installed === true);
  const push = (h?: HarnessInfo) => {
    if (!h || !h.id || seen.has(h.id)) return;
    seen.add(h.id);
    out.push(h);
  };
  if (selectedHarness) {
    push(harnesses.find((h) => h.id === selectedHarness) || { id: selectedHarness, label: selectedHarness, installed: true });
  }
  const def = harnesses.find((h) => h.id === defaultHarness);
  if (def && (!anyInstalled || def.installed === true)) push(def);
  for (const h of harnesses) {
    if (!anyInstalled || h.installed === true) push(h);
  }
  for (const h of harnesses) {
    if (!anyInstalled || (h.installed === true && (models[h.id]?.length ?? 0) > 0)) push(h);
  }
  return out;
}

export interface RoutinesTabProps {
  active: boolean;
  bots: BotStatus[];
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  routineRefreshSeq?: number;
  lang: ResolvedLang;
  detectedTimezone?: string;
  deviceUtcOffsetSec?: number;
  dismissedTzPairs?: ReadonlySet<string> | null;
  tzSwitching?: boolean;
  onConfirmTravelTz?: (nextTimezone: string, opts: TravelTimezoneConfirmOptions) => void;
  onDismissTravelTz?: (from: string, to: string) => void;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onLoadModels?: (harness: string, force?: boolean) => Promise<unknown>;
  onInspectTask?: (botId: string, taskId: string) => void;
}

const PlayIcon = (
  <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
    <path d="M4.5 2.8a.6.6 0 0 1 .9-.52l8.2 5.2a.6.6 0 0 1 0 1.04l-8.2 5.2a.6.6 0 0 1-.9-.52V2.8Z" />
  </svg>
);

const ChevronRightIcon = (
  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M6 3.5l4.5 4.5L6 12.5" />
  </svg>
);

export const RoutinesTab: React.FC<RoutinesTabProps> = ({
  active,
  bots,
  settings,
  models,
  modelNames = {},
  routineRefreshSeq = 0,
  lang,
  detectedTimezone,
  deviceUtcOffsetSec,
  dismissedTzPairs,
  tzSwitching = false,
  onConfirmTravelTz,
  onDismissTravelTz,
  onToast,
  onConfirm,
  onLoadModels,
  onInspectTask,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [routines, setRoutines] = useState<RoutineItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadErr, setLoadErr] = useState('');
  const [statusFilter, setStatusFilter] = useState<RoutineStatusFilter>('all');
  const [botFilter, setBotFilter] = useState('');
  const [query, setQuery] = useState('');

  // Detail drawer & runs state
  const [detailKey, setDetailKey] = useState('');
  const [runsByKey, setRunsByKey] = useState<Record<string, RoutineRun[]>>({});
  const [runsLoadingKey, setRunsLoadingKey] = useState('');
  const [runsErr, setRunsErr] = useState('');

  // Quick action busy states
  const [togglingKey, setTogglingKey] = useState('');
  const [runningKey, setRunningKey] = useState('');
  const [modelSavingKey, setModelSavingKey] = useState('');

  // Quick model popover state (anchored to outer pill button)
  const [quickModelKey, setQuickModelKey] = useState('');
  const [quickCoords, setQuickCoords] = useState<PopoverCoords | null>(null);
  const quickTriggerRef = useRef<HTMLButtonElement | null>(null);
  const quickPopRef = useRef<HTMLDivElement | null>(null);

  // Create / edit modal state
  const [formOpen, setFormOpen] = useState(false);
  const [rtAdvOpen, setRtAdvOpen] = useState(false);
  const [selectedTemplateId, setSelectedTemplateId] = useState<RoutineTemplateId | ''>('');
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
  const [rtTargetDevice, setRtTargetDevice] = useState('');
  const [rtFailoverPolicy, setRtFailoverPolicy] = useState('auto');
  const [rtOnError, setRtOnError] = useState('notify');
  const [rtEnvRefs, setRtEnvRefs] = useState<string[]>([]);
  const [rtRequiresBins, setRtRequiresBins] = useState('');
  const [rtSetupCommand, setRtSetupCommand] = useState('');
  const [rtWorkloadKey, setRtWorkloadKey] = useState('');
  const [vaultItems, setVaultItems] = useState<VaultItemSummary[]>([]);
  const [clusterStatus, setClusterStatus] = useState<ClusterStatus | null>(null);
  const [rtHarness, setRtHarness] = useState('');
  const [rtModel, setRtModel] = useState('');
  const [rtPrompt, setRtPrompt] = useState('');
  const [rtEnabled, setRtEnabled] = useState(true);
  const [rtSaving, setRtSaving] = useState(false);
  const [rtFormErr, setRtFormErr] = useState('');

  const installedList = useMemo(() => installedHarnesses(settings), [settings]);
  const effectiveHarnessesList = useMemo(
    () => (installedList.length > 0 ? installedList : settings?.harnesses || EMPTY_HARNESSES),
    [installedList, settings?.harnesses]
  );

  const loadAll = useCallback(async (silent = false) => {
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
  }, [bots]);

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
    void api<ClusterStatus>('/api/cluster/status').then(setClusterStatus).catch(() => {});
    void fetchVaultItems('system_key').then(setVaultItems).catch(() => {});
  }, [active, loadAll]);

  useEffect(() => {
    if (!active || routineRefreshSeq <= 0) return;
    void loadAll(true);
    if (detailKey) {
      const slash = detailKey.indexOf('/');
      if (slash > 0) {
        void loadRuns(detailKey.slice(0, slash), detailKey.slice(slash + 1));
      }
    }
  }, [active, routineRefreshSeq, loadAll, detailKey, loadRuns]);

  // Escape handling for form modal and detail drawer
  useEffect(() => {
    if (!formOpen && !detailKey) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || quickModelKey) return;
      if (e.key !== 'Escape') return;
      if (formOpen && !rtSaving) {
        e.preventDefault();
        e.stopPropagation();
        setFormOpen(false);
      } else if (detailKey) {
        e.preventDefault();
        e.stopPropagation();
        setDetailKey('');
      }
    };
    document.addEventListener('keydown', onKeyDown, false);
    return () => document.removeEventListener('keydown', onKeyDown, false);
  }, [formOpen, rtSaving, detailKey, quickModelKey]);

  // Positioning & dismissal for outer model pill popover
  const updateQuickCoords = useCallback(() => {
    const el = quickTriggerRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const margin = 12;
    const width = Math.min(360, vw - margin * 2);
    let left = rect.left;
    if (left + width > vw - margin) {
      left = rect.right - width;
    }
    left = Math.max(margin, Math.min(left, vw - width - margin));
    const spaceBelow = vh - rect.bottom - margin;
    const spaceAbove = rect.top - margin;
    const placeBelow = spaceBelow >= 280 || spaceBelow >= spaceAbove;
    if (placeBelow) {
      setQuickCoords({ left, width, top: rect.bottom + 6, maxHeight: Math.max(220, Math.min(480, spaceBelow - 6)) });
    } else {
      setQuickCoords({ left, width, bottom: vh - rect.top + 6, maxHeight: Math.max(220, Math.min(480, spaceAbove - 6)) });
    }
  }, []);

  useLayoutEffect(() => {
    if (!quickModelKey) return;
    updateQuickCoords();
    const onResize = () => updateQuickCoords();
    const onScroll = (e: Event) => {
      if (e.target instanceof Node && quickPopRef.current?.contains(e.target)) return;
      updateQuickCoords();
    };
    window.addEventListener('resize', onResize);
    window.addEventListener('scroll', onScroll, true);
    return () => {
      window.removeEventListener('resize', onResize);
      window.removeEventListener('scroll', onScroll, true);
    };
  }, [quickModelKey, updateQuickCoords]);

  useEffect(() => {
    if (!quickModelKey) return;
    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (quickPopRef.current?.contains(target)) return;
      if (quickTriggerRef.current?.contains(target)) return;
      setQuickModelKey('');
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setQuickModelKey('');
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [quickModelKey]);

  const botById = useMemo(() => {
    const m = new Map<string, BotStatus>();
    for (const b of bots) m.set(b.id, b);
    return m;
  }, [bots]);

  const botNameById = useMemo(() => {
    const m = new Map<string, string>();
    for (const b of bots) m.set(b.id, b.name || b.id);
    return m;
  }, [bots]);

  const botOrderById = useMemo(() => {
    const m = new Map<string, number>();
    bots.forEach((b, idx) => m.set(b.id, idx));
    return m;
  }, [bots]);

  const deviceOptions = useMemo(() => {
    const out: { id: string; label: string }[] = [];
    const seen = new Set<string>();
    for (const p of clusterStatus?.peers || []) {
      if (p.scheduleMode === 'client_only' || !p.id) continue;
      const k = p.id.toLowerCase();
      if (seen.has(k)) continue;
      seen.add(k);
      out.push({ id: p.id, label: p.name || p.id });
    }
    if (out.length === 0) {
      for (const h of clusterStatus?.hosts || []) {
        if (h.priorityTier === 'client_only' || !h.hostId) continue;
        const k = h.hostId.toLowerCase();
        if (seen.has(k)) continue;
        seen.add(k);
        out.push({ id: h.hostId, label: h.name || h.hostId });
      }
    }
    return out;
  }, [clusterStatus]);

  const deviceNameById = useMemo(() => {
    const m = new Map<string, string>();
    for (const d of deviceOptions) m.set(d.id.toLowerCase(), d.label);
    return m;
  }, [deviceOptions]);

  const resolveDisplayModel = useCallback(
    (bot: BotStatus | undefined, routineHarness: string, routineModel: string): ResolvedDisplayModel => {
      const ctx = resolveRoutineModelContext({
        routineHarness,
        botHarness: bot?.harness || '',
        botModel: bot?.model || '',
        settings,
      });
      const cleanHarness = routineHarness.trim();
      const cleanModel = routineModel.trim();
      const isCustom = Boolean(cleanHarness || cleanModel);
      const rawModel = cleanModel || ctx.resolvedDefaultModel;
      const cat = resolveCatalogForModel(rawModel, ctx.effectiveHarness, effectiveHarnessesList, models, modelNames);
      const split = splitCompactModelDisplay(rawModel, cat.catalog, rawModel, cat.displayNames);
      const shortLabel = ctx.effectiveHarness
        ? formatCompactModelLabelWithLogo(split.label, { harnessId: ctx.effectiveHarness })
        : split.label;
      const thinkingLabel = split.thinkingLevel ? formatThinkingLevelLabel(split.thinkingLevel, t) : '';
      const hLabel = ctx.effectiveHarness ? harnessDisplayLabel(ctx.effectiveHarness, settings) : '';
      const displayText = shortLabel
        ? thinkingLabel
          ? `${shortLabel} · ${thinkingLabel}`
          : shortLabel
        : hLabel || t('rtHarnessFollowBotPlain');
      const fullTitle = [hLabel, split.label || rawModel, thinkingLabel].filter(Boolean).join(' · ') || displayText;
      return {
        effectiveHarness: ctx.effectiveHarness,
        isCustom,
        displayText,
        fullTitle,
        resolvedDefaultModel: ctx.resolvedDefaultModel,
      };
    },
    [settings, effectiveHarnessesList, models, modelNames, t]
  );

  const searchIndex = useMemo(() => buildRoutineSearchIndex(routines, botNameById, settings), [routines, botNameById, settings]);

  const counts = useMemo(() => {
    let enabled = 0;
    let errors = 0;
    let disabled = 0;
    for (let i = 0; i < searchIndex.length; i += 1) {
      const entry = searchIndex[i];
      if (entry.item.enabled) enabled++;
      else disabled++;
      if (entry.failing) errors++;
    }
    return { total: searchIndex.length, enabled, errors, disabled };
  }, [searchIndex]);

  const filtered = useMemo(
    () => filterRoutineSearchEntries(searchIndex, botFilter, statusFilter, query),
    [searchIndex, botFilter, statusFilter, query]
  );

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

  const routineByKey = useMemo(() => {
    const m = new Map<string, RoutineItem>();
    for (const rt of routines) {
      if (rt.botId && rt.id) m.set(`${rt.botId}/${rt.id}`, rt);
    }
    return m;
  }, [routines]);

  const toggleEnabled = useCallback(
    async (bid: string, rt: RoutineItem, next: boolean) => {
      const key = `${bid}/${rt.id}`;
      setTogglingKey(key);
      setLoadErr('');
      try {
        await api(`/api/bots/${encodeURIComponent(bid)}/routines/${encodeURIComponent(rt.id)}`, {
          method: 'PATCH',
          body: { enabled: next },
        });
        await loadAll(true);
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') setLoadErr(e.message);
      } finally {
        setTogglingKey((cur) => (cur === key ? '' : cur));
      }
    },
    [loadAll]
  );

  const runNow = useCallback(
    async (bid: string, rt: RoutineItem) => {
      const key = `${bid}/${rt.id}`;
      setRunningKey(key);
      setLoadErr('');
      try {
        await api(`/api/bots/${encodeURIComponent(bid)}/routines/${encodeURIComponent(rt.id)}/run?async=1`, {
          method: 'POST',
        });
        onToast(t('rtTriggered', { name: rt.name || rt.id }));
        await loadAll(true);
        if (detailKey === key) {
          void loadRuns(bid, rt.id);
        }
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') setLoadErr(e.message);
      } finally {
        setRunningKey((cur) => (cur === key ? '' : cur));
      }
    },
    [loadAll, loadRuns, detailKey, onToast, t]
  );

  const updateRoutineModel = useCallback(
    async (bid: string, rt: RoutineItem, nextHarness: string, nextModel: string) => {
      const key = `${bid}/${rt.id}`;
      const cleanHarness = nextHarness.trim();
      const cleanModel = nextModel.trim();
      setModelSavingKey(key);
      setLoadErr('');
      try {
        await api(`/api/bots/${encodeURIComponent(bid)}/routines/${encodeURIComponent(rt.id)}`, {
          method: 'PATCH',
          body: { harness: cleanHarness, model: cleanModel },
        });
        onToast(t('rtUpdated'));
        setQuickModelKey((cur) => (cur === key ? '' : cur));
        await loadAll(true);
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') setLoadErr(e.message);
      } finally {
        setModelSavingKey((cur) => (cur === key ? '' : cur));
      }
    },
    [loadAll, onToast, t]
  );

  const openDetail = useCallback(
    (bid: string, routineId: string) => {
      const key = `${bid}/${routineId}`;
      setQuickModelKey('');
      setDetailKey(key);
      void loadRuns(bid, routineId);
    },
    [loadRuns]
  );

  const openEditor = (presetBotId: string, rt?: RoutineItem) => {
    setRtFormErr('');
    setRtAdvOpen(false);
    setSelectedTemplateId('');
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
    setRtTargetDevice((rt?.targetDevice || '').trim());
    setRtFailoverPolicy(rt?.failoverPolicy === 'primary_only' ? 'primary_only' : 'auto');
    setRtOnError(rt?.onError || 'notify');
    setRtEnvRefs(normalizeEnvRefs(rt?.envRefs));
    setRtRequiresBins(formatBinsCSV(rt?.requiresBins));
    setRtSetupCommand(rt?.setupCommand || '');
    setRtWorkloadKey(rt?.workloadKey || '');
    setRtHarness(rt?.harness || '');
    setRtModel(rt?.model || '');
    setRtPrompt(rt?.prompt || '');
    setRtEnabled(rt ? Boolean(rt.enabled) : true);
    setFormOpen(true);
  };

  const applyTemplate = (draft: RoutineTemplateDraft) => {
    setSelectedTemplateId(draft.templateId);
    setRtName(draft.name);
    setRtMode((prev) => {
      if (prev === 'webhook') setRtWebhookTrigger(false);
      return draft.mode;
    });
    setRtCron(draft.cron);
    setRtPrompt(draft.prompt);
    setRtFormErr('');
  };

  const saveRoutine = async () => {
    setRtFormErr('');
    const targetBotId = formBotId.trim();
    const name = rtName.trim();
    const prompt = rtPrompt.trim();
    if (!targetBotId) { setRtFormErr(t('rtBotRequired')); return; }
    if (!name) { setRtFormErr(t('rtNameRequired')); return; }
    if (!prompt) { setRtFormErr(t('rtPromptRequired')); return; }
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
      targetDevice: rtTargetDevice.trim(),
      failoverPolicy: rtFailoverPolicy,
      onError: rtOnError,
      envRefs: normalizeEnvRefs(rtEnvRefs),
      requiresBins: parseBinsCSV(rtRequiresBins),
      setupCommand: rtSetupCommand.trim(),
      workloadKey: rtWorkloadKey.trim(),
      harness: rtHarness.trim(),
      model: rtModel.trim(),
      prompt,
      enabled: rtEnabled,
    };
    if (rtMode === 'interval') {
      const mins = Number.parseInt(rtEvery, 10);
      if (!mins || mins <= 0) { setRtFormErr(t('rtEveryPositive')); return; }
      body.everyMinutes = mins;
    } else if (rtMode === 'daily') {
      const v = rtDaily.trim();
      if (!/^\d{2}:\d{2}$/.test(v)) { setRtFormErr(t('rtTimeFormatErr')); return; }
      body.dailyAt = v;
    } else if (rtMode === 'cron') {
      const expr = rtCron.trim();
      if (!expr) { setRtFormErr(t('rtCronRequired')); return; }
      body.cron = expr;
    } else if (rtMode === 'once') {
      const when = rtRunAt.trim();
      if (!when) { setRtFormErr(t('rtRunAtRequired')); return; }
      body.runAt = when;
    }
    const sec = rtWebhookSecret.trim();
    if (rtClearSecret) body.clearWebhookSecret = true;
    else if (sec) body.webhookSecret = sec;
    setRtSaving(true);
    try {
      if (formEditId) {
        await api(`/api/bots/${encodeURIComponent(targetBotId)}/routines/${encodeURIComponent(formEditId)}`, {
          method: 'PATCH',
          body,
        });
        onToast(t('rtUpdated'));
      } else {
        await api(`/api/bots/${encodeURIComponent(targetBotId)}/routines`, { method: 'POST', body });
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

  const todayDateStr = new Date().toDateString();

  const buildRoutineMeta = useCallback(
    (rt: RoutineItem) => {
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
                if (rt.runAt && !Number.isNaN(d.getTime()) && d.toDateString() !== todayDateStr) {
                  return formatStamp(rt.nextRunAt, lang);
                }
                return formatTimeOnly(rt.nextRunAt, lang, Boolean(rt.cron));
              })(),
            })
          : '';
      const lastTxt =
        !nextTxt && rt.lastRun
          ? t('rtLastRun', { time: formatStamp(rt.lastRun.finishedAt || rt.lastRun.startedAt, lang) })
          : '';
      const watchExit = rt.watchState?.lastExitCode ?? 0;
      const tzTxt = (rt.timezone || '').trim();
      const watchFailTxt =
        rt.watchCommand?.trim() && watchExit !== 0
          ? `${t('rtWatchTag')} · ${t('rtWatchFailed', { code: watchExit })}`
          : '';
      const targetDevTxt = rt.targetDevice?.trim()
        ? rt.targetDeviceName?.trim() || deviceNameById.get(rt.targetDevice.trim().toLowerCase()) || rt.targetDevice.trim()
        : '';
      const envRefTxt = (rt.envRefs?.length || 0) > 0 ? t('envRefsCount', { n: rt.envRefs!.length }) : '';
      const workloadTxt =
        rt.activeWorkload?.state === 'active'
          ? t('rtWorkloadActiveOn', { host: rt.activeWorkload.ownerHostName || rt.activeWorkload.ownerHostId })
          : rt.workloadKey?.trim()
            ? `#${rt.workloadKey.trim()}`
            : '';
      const lastErr = (rt.lastRun?.error || '').trim() || watchFailTxt;
      const rawErr = !rt.running && (rt.lastRun?.status === 'error' || Boolean(watchFailTxt));
      const isActiveError = !rt.running && (typeof rt.hasActiveError === 'boolean' ? rt.hasActiveError : rawErr);
      const isErrorAcked = rawErr && !isActiveError && Boolean(rt.errorAcked);
      const isTargetOffline = Boolean(rt.enabled && !rt.running && rt.targetDeviceOffline && rt.failoverPolicy !== 'auto');
      const latestTaskId = rt.lastRun?.id && rt.lastRun.id.startsWith('tsk_') ? rt.lastRun.id : '';
      const statusInfo = rt.running
        ? { label: t('rtStatusRunning'), tone: 'ok', dot: true, pulse: true }
        : isActiveError
          ? { label: t('rtStatusError'), tone: 'bad', dot: true, pulse: false }
          : isErrorAcked
            ? { label: t('rtErrorAcked'), tone: 'mute', dot: false, pulse: false }
            : isTargetOffline
              ? { label: t('rtTargetOffline'), tone: 'mute', dot: false, pulse: false }
              : rt.lastRun?.status === 'ok'
                ? { label: t('rtStatusOk'), tone: 'ok', dot: true, pulse: false }
                : rt.lastRun?.status === 'silent'
                  ? { label: t('rtStatusSilent'), tone: 'mute', dot: false, pulse: false }
                  : rt.lastRun?.status === 'skipped'
                    ? { label: t('rtStatusSkipped'), tone: 'mute', dot: false, pulse: false }
                    : null;
      return {
        trig,
        nextOrLast: nextTxt || lastTxt,
        tzTxt,
        targetDevTxt,
        envRefTxt,
        workloadTxt,
        lastErr,
        isActiveError,
        isErrorAcked,
        latestTaskId,
        statusInfo,
      };
    },
    [deviceNameById, lang, t, todayDateStr]
  );

  const renderQuickModelPopover = () => {
    if (!quickModelKey || typeof document === 'undefined') return null;
    const rt = routineByKey.get(quickModelKey);
    if (!rt) return null;
    const bid = rt.botId || '';
    const bot = botById.get(bid);
    const botHarness = (bot?.harness || '').trim();
    const botHarnessLabel = harnessDisplayLabel(botHarness, settings);
    const followBotLabel = botHarnessLabel
      ? t('rtHarnessFollowBot', { harness: botHarnessLabel })
      : t('rtHarnessFollowBotPlain');
    const defCtx = resolveRoutineModelContext({
      routineHarness: '',
      botHarness,
      botModel: bot?.model || '',
      settings,
    });
    const followBotSub = defCtx.resolvedDefaultModel
      ? formatCompactModelSummary(
          defCtx.resolvedDefaultModel,
          models[defCtx.effectiveHarness],
          modelNames[defCtx.effectiveHarness],
          t
        )
      : '';
    const pickerHarnesses = orderPickerHarnesses(
      effectiveHarnessesList,
      (rt.harness || '').trim(),
      botHarness || settings?.defaultHarness || '',
      models
    );
    const popoverStyle: React.CSSProperties | undefined = quickCoords
      ? {
          left: quickCoords.left,
          width: quickCoords.width,
          ...(quickCoords.top !== undefined ? { top: quickCoords.top } : {}),
          ...(quickCoords.bottom !== undefined ? { bottom: quickCoords.bottom } : {}),
        }
      : undefined;

    return createPortal(
      <div className="cset-layer cset-layer-portal" style={popoverStyle} role="presentation">
        <div className="cset-backdrop" aria-hidden="true" onClick={() => setQuickModelKey('')} />
        <UnifiedModelMenu
          title={t('model')}
          harnesses={pickerHarnesses}
          selectedHarness={(rt.harness || '').trim()}
          selectedModel={(rt.model || '').trim()}
          settings={settings}
          models={models}
          modelNames={modelNames}
          lang={lang}
          unifiedHarnessMode
          allowFollowParent
          followParentLabel={followBotLabel}
          followParentSub={followBotSub}
          allowDefault
          defaultRowModel={defCtx.resolvedDefaultModel}
          saving={modelSavingKey === quickModelKey}
          onConfirm={(nextH, nextM) => void updateRoutineModel(bid, rt, nextH, nextM)}
          onClose={() => setQuickModelKey('')}
          onLoadModels={onLoadModels}
          popRef={quickPopRef}
          popStyle={quickCoords ? { maxHeight: quickCoords.maxHeight } : undefined}
          testIdPrefix="rtQuickModel"
        />
      </div>,
      document.body
    );
  };

  const renderDetailDrawer = () => {
    if (!detailKey || typeof document === 'undefined') return null;
    const rt = routineByKey.get(detailKey);
    if (!rt) return null;
    const bid = rt.botId || '';
    const bot = botById.get(bid);
    const botName = botNameById.get(bid) || rt.botName || bid;
    const m = buildRoutineMeta(rt);
    const runsList = runsByKey[detailKey] || [];
    const isBusyRunning = Boolean(rt.running || runningKey === detailKey);

    return createPortal(
      <div
        className="rt-drawer-wrap"
        role="dialog"
        aria-modal="true"
        aria-labelledby="rtDrawerTitle"
        data-bot-scope=""
        style={botThemeVars(botColor(bid, bots))}
        onMouseDown={(e) => {
          if (e.target === e.currentTarget) setDetailKey('');
        }}
      >
        <div className="rt-drawer">
          <div className="rt-drawer-hd">
            <div className="rt-drawer-hd-main">
              <BotAvatar id={bid} bots={bots} className="rt-set-bot-av" />
              <div className="rt-drawer-hd-txt">
                <h3 id="rtDrawerTitle">{rt.name || rt.id}</h3>
                <span className="rt-drawer-sub">{botName}</span>
              </div>
            </div>
            <div className="rt-drawer-hd-acts">
              <PebbleSwitch
                checked={Boolean(rt.enabled)}
                disabled={togglingKey === detailKey}
                ariaLabel={`${rt.name || rt.id} · ${rt.enabled ? t('rtDisableBtn') : t('rtEnableBtn')}`}
                onChange={(next) => void toggleEnabled(bid, rt, next)}
              />
              <button
                type="button"
                className="ghost rt-drawer-close"
                aria-label={t('close')}
                onClick={() => setDetailKey('')}
              >
                ×
              </button>
            </div>
          </div>

          <div className="rt-drawer-body">
            <div className="rt-drawer-acts">
              <button
                type="button"
                className="btn go"
                disabled={isBusyRunning}
                onClick={() => void runNow(bid, rt)}
              >
                {isBusyRunning ? t('rtRunningBtn') : t('rtRunBtn')}
              </button>
              {onInspectTask && m.latestTaskId && (
                <button type="button" className="btn" onClick={() => onInspectTask(bid, m.latestTaskId)}>
                  {t('rtViewLatestRun')}
                </button>
              )}
              <button type="button" className="btn" onClick={() => openEditor(bid, rt)}>
                {t('rtEditBtn')}
              </button>
              {rt.webhookTrigger && rt.webhookPath && (
                <button
                  type="button"
                  className="btn"
                  onClick={() => {
                    const fullUrl = `${window.location.origin}${rt.webhookPath}`;
                    void navigator.clipboard?.writeText(fullUrl).then(() => onToast(t('rtWebhookCopied')));
                  }}
                >
                  {t('rtCopyWebhook')}
                </button>
              )}
              {m.isActiveError && (
                <button
                  type="button"
                  className="btn"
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
              {m.isErrorAcked && (
                <button
                  type="button"
                  className="btn"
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
                className="btn bad rt-drawer-del"
                onClick={() => {
                  onConfirm({
                    title: t('rtDeleteTitle', { name: rt.name || rt.id }),
                    text: t('rtDeleteDesc'),
                    okText: t('delBtn'),
                    okClass: 'bad',
                    onOk: async () => {
                      await api(`/api/bots/${encodeURIComponent(bid)}/routines/${encodeURIComponent(rt.id)}`, {
                        method: 'DELETE',
                      });
                      onToast(t('rtDeleted'));
                      setDetailKey('');
                      await loadAll(true);
                    },
                  });
                }}
              >
                {t('delBtn')}
              </button>
            </div>

            {m.lastErr && (
              onInspectTask && m.latestTaskId ? (
                <button
                  type="button"
                  className={`rt-set-err rt-err-btn rt-drawer-err${m.isErrorAcked ? ' acked' : ''}`}
                  onClick={() => onInspectTask(bid, m.latestTaskId)}
                >
                  {m.lastErr}
                </button>
              ) : (
                <div className={`rt-set-err rt-drawer-err${m.isErrorAcked ? ' acked' : ''}`}>{m.lastErr}</div>
              )
            )}

            <div className="kv rt-drawer-kv">
              {m.statusInfo && (
                <div>
                  <dt>{t('rtRunsBtn')}</dt>
                  <dd>
                    <span className={`st-ind ${m.statusInfo.tone}`}>
                      {m.statusInfo.dot && <span className={`st-dot${m.statusInfo.pulse ? ' pulse' : ''}`} />}
                      {m.statusInfo.label}
                    </span>
                  </dd>
                </div>
              )}
              {m.trig && (
                <div>
                  <dt>{t('rtTriggerMode')}</dt>
                  <dd>{m.trig}</dd>
                </div>
              )}
              {m.tzTxt && (
                <div>
                  <dt>{t('rtTimezone')}</dt>
                  <dd>{m.tzTxt}</dd>
                </div>
              )}
              {m.nextOrLast && (
                <div>
                  <dt>{rt.enabled && rt.nextRunAt ? t('rtRunAt') : t('rtRunsBtn')}</dt>
                  <dd>{m.nextOrLast}</dd>
                </div>
              )}
              {m.targetDevTxt && (
                <div>
                  <dt>{t('rtTargetDevice')}</dt>
                  <dd>{m.targetDevTxt}</dd>
                </div>
              )}
              {m.workloadTxt && (
                <div>
                  <dt>{t('rtWorkloadKey')}</dt>
                  <dd>{m.workloadTxt}</dd>
                </div>
              )}
              {m.envRefTxt && (
                <div>
                  <dt>{t('envRefsLabel')}</dt>
                  <dd>{m.envRefTxt}</dd>
                </div>
              )}
            </div>

            <div className="rt-drawer-sec">
              <RoutineModelFields
                idPrefix="rtDrawer"
                botHarness={bot?.harness || ''}
                botModel={bot?.model || ''}
                harness={rt.harness || ''}
                model={rt.model || ''}
                onHarnessChange={(nextH) => {
                  void updateRoutineModel(bid, rt, nextH, nextH.trim() === (rt.harness || '').trim() ? rt.model || '' : '');
                }}
                onModelChange={(nextM) => {
                  void updateRoutineModel(bid, rt, rt.harness || '', nextM);
                }}
                settings={settings}
                models={models}
                modelNames={modelNames}
                onLoadModels={onLoadModels}
                lang={lang}
              />
            </div>

            {rt.prompt?.trim() && (
              <div className="rt-drawer-sec">
                <div className="rt-drawer-sec-hd">{t('rtPrompt')}</div>
                <div className="rt-drawer-prompt">{rt.prompt}</div>
              </div>
            )}

            <div className="rt-drawer-sec">
              <div className="rt-drawer-sec-hd">
                <span>{t('rtRunsBtn')}</span>
                <button
                  type="button"
                  className="mp"
                  disabled={runsLoadingKey === detailKey}
                  onClick={() => void loadRuns(bid, rt.id)}
                >
                  {t('refresh')}
                </button>
              </div>
              <div className="rt-set-runs rt-drawer-runs">
                {runsErr && <div className="msg-err">{runsErr}</div>}
                {runsLoadingKey === detailKey && runsList.length === 0 ? (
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
                    const runFbHint = run.modelFallback ? formatModelFallbackNotice(run.modelFallback, { t }) : '';
                    const canTrace = Boolean(onInspectTask && run.id && run.id.startsWith('tsk_'));
                    const runTone =
                      run.status === 'ok' ? 'ok' : run.status === 'error' ? 'bad' : 'mute';
                    const runStatusLabel =
                      run.status === 'ok'
                        ? t('rtStatusOk')
                        : run.status === 'silent'
                          ? t('rtStatusSilent')
                          : run.status === 'skipped'
                            ? t('rtStatusSkipped')
                            : run.status === 'error'
                              ? t('rtStatusError')
                              : run.status;
                    return (
                      <div key={run.id || `${detailKey}-${rIdx}`} className="mem-row">
                        <div className="mem-top">
                          <div className="mem-meta">
                            <span className={`st-ind ${runTone}`}>
                              {(run.status === 'ok' || run.status === 'error') && <span className="st-dot" />}
                              {runStatusLabel}
                            </span>
                          </div>
                          {canTrace && run.id && (
                            <button type="button" className="mp" onClick={() => onInspectTask?.(bid, run.id!)}>
                              {t('rtOpenTask')}
                            </button>
                          )}
                        </div>
                        {runMeta && <div className="mem-time mt-4">{runMeta}</div>}
                        {runFbHint && <div className="rt-run-fallback">{runFbHint}</div>}
                        {runErr && <div className="rt-set-err">{runErr}</div>}
                        {runOut && <div className="mem-txt">{runOut}</div>}
                      </div>
                    );
                  })
                )}
              </div>
            </div>
          </div>
        </div>
      </div>,
      document.body
    );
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
            <button type="button" className="ghost" disabled={rtSaving} aria-label={t('close')} onClick={() => setFormOpen(false)}>
              ×
            </button>
          </div>
          <div className="dlg-b">
            {rtFormErr && <div className="msg-err">{rtFormErr}</div>}
            {!isEditing && (<RoutineTemplateStrip lang={lang} selectedId={selectedTemplateId} disabled={rtSaving} onSelect={applyTemplate} />)}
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
              <input id="setRtName" placeholder={t('rtNamePh')} value={rtName} onChange={(e) => setRtName(e.target.value)} />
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
                  <input id="setRtEvery" type="number" min={1} max={43200} value={rtEvery} onChange={(e) => setRtEvery(e.target.value)} />
                </div>
              )}
              {rtMode === 'daily' && (
                <div className="fld">
                  <label htmlFor="setRtDaily">{t('rtTime')}</label>
                  <input id="setRtDaily" className="mono" placeholder="09:00" value={rtDaily} onChange={(e) => setRtDaily(e.target.value)} />
                </div>
              )}
              {rtMode === 'cron' && (
                <div className="fld">
                  <label htmlFor="setRtCron">Cron</label>
                  <input id="setRtCron" className="mono" placeholder={t('rtCronPh')} value={rtCron} onChange={(e) => setRtCron(e.target.value)} />
                </div>
              )}
              {rtMode === 'once' && (
                <div className="fld">
                  <label htmlFor="setRtRunAt">{t('rtRunAt')}</label>
                  <input id="setRtRunAt" className="mono" placeholder={t('rtRunAtPh')} value={rtRunAt} onChange={(e) => setRtRunAt(e.target.value)} />
                </div>
              )}
            </div>
            {rtMode === 'webhook' && (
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
              <label htmlFor="setRtPrompt">{t('rtPrompt')}</label>
              <textarea id="setRtPrompt" rows={4} className="ta-sm ta-font" placeholder={t('rtPromptPh')} value={rtPrompt} onChange={(e) => setRtPrompt(e.target.value)} />
            </div>
            <label className="perm perm-card">
              <input type="checkbox" checked={rtEnabled} onChange={(e) => setRtEnabled(e.target.checked)} />
              {t('rtEnabled')}
            </label>
            {(() => {
              const advCount = [
                (rtMode === 'daily' || rtMode === 'cron' || rtMode === 'once') && Boolean(rtTimezone.trim()),
                rtMode !== 'webhook' && Boolean(rtWatchCommand.trim()),
                rtMode !== 'webhook' && rtWebhookTrigger,
                Boolean(rtWebhookUrl.trim()),
                rtDelivery !== 'receipt',
                Boolean(rtPermMode),
                Boolean(rtTargetDevice.trim()),
                rtFailoverPolicy !== 'auto',
                rtOnError !== 'notify',
                rtEnvRefs.length > 0,
                Boolean(rtRequiresBins.trim()),
                Boolean(rtWorkloadKey.trim()),
                Boolean(rtSetupCommand.trim()),
                Boolean(rtHarness.trim() || rtModel.trim()),
              ].filter(Boolean).length;
              return (
                <details className="ctx-advanced" open={rtAdvOpen} onToggle={(e) => setRtAdvOpen((e.currentTarget as HTMLDetailsElement).open)}>
                  <summary>
                    <span>{t('rtAdvancedSettings')}</span>
                    {advCount > 0 && <span className="mp">{t('rtAdvancedConfigured', { n: advCount })}</span>}
                  </summary>
                  <div className="ctx-advanced-body">
                    {(rtMode === 'daily' || rtMode === 'cron' || rtMode === 'once') && (
                      <div className="fld">
                        <label htmlFor="setRtTimezone">
                          {t('rtTimezone')} <em>{t('rtOptional')}</em>
                        </label>
                        <div className="tz-setting-ctrl">
                          <input
                            id="setRtTimezone"
                            className="mono"
                            list={`${ROUTINE_TIMEZONE_DATALIST_ID}-settings`}
                            placeholder={t('rtTimezonePh')}
                            value={rtTimezone}
                            onChange={(e) => setRtTimezone(e.target.value)}
                          />
                          {rtTimezone.trim() !== '' && (
                            <button type="button" className="mp" onClick={() => setRtTimezone('')}>
                              {t('rtTimezoneInheritOption')}
                            </button>
                          )}
                        </div>
                        <datalist id={`${ROUTINE_TIMEZONE_DATALIST_ID}-settings`}>
                          {COMMON_IANA_TIMEZONES.map((tz) => (
                            <option key={tz} value={tz} />
                          ))}
                        </datalist>
                      </div>
                    )}
                    {rtMode !== 'webhook' && (
                      <div className="two">
                        <div className="fld">
                          <label htmlFor="setRtWatchCmd">
                            {t('rtWatchCommand')} <em>{t('rtOptional')}</em>
                          </label>
                          <input id="setRtWatchCmd" className="mono" placeholder={t('rtWatchCommandPh')} value={rtWatchCommand} onChange={(e) => setRtWatchCommand(e.target.value)} />
                        </div>
                        {rtWatchCommand.trim() && (
                          <div className="fld">
                            <label htmlFor="setRtWatchTimeout">{t('rtWatchTimeoutSec')}</label>
                            <input id="setRtWatchTimeout" type="number" min={1} max={300} value={rtWatchTimeoutSec} onChange={(e) => setRtWatchTimeoutSec(e.target.value)} />
                          </div>
                        )}
                      </div>
                    )}
                    {rtMode !== 'webhook' && (
                      <label className="perm perm-card">
                        <input type="checkbox" checked={rtWebhookTrigger} onChange={(e) => setRtWebhookTrigger(e.target.checked)} />
                        {t('rtAllowWebhook')}
                      </label>
                    )}
                    {rtMode !== 'webhook' && rtWebhookTrigger && (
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
                      <input id="setRtWebhookUrl" className="mono" placeholder={t('rtWebhookUrlPh')} value={rtWebhookUrl} onChange={(e) => setRtWebhookUrl(e.target.value)} />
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
                    <div className="two">
                      <div className="fld">
                        <label htmlFor="setRtTargetDevice">{t('rtTargetDevice')}</label>
                        <select
                          id="setRtTargetDevice"
                          value={rtTargetDevice}
                          onChange={(e) => {
                            const next = e.target.value;
                            setRtFailoverPolicy((cur) => nextFailoverPolicyForTargetDevice(rtTargetDevice, next, cur));
                            setRtTargetDevice(next);
                          }}
                        >
                          <option value="">{t('rtTargetDeviceAuto')}</option>
                          {deviceOptions.map((d) => (
                            <option key={d.id} value={d.id}>
                              {d.label}
                            </option>
                          ))}
                          {rtTargetDevice && !deviceNameById.has(rtTargetDevice.toLowerCase()) && <option value={rtTargetDevice}>{rtTargetDevice}</option>}
                        </select>
                      </div>
                      <div className="fld">
                        <label htmlFor="setRtOnError">{t('rtOnErrorLabel')}</label>
                        <select id="setRtOnError" value={rtOnError} onChange={(e) => setRtOnError(e.target.value)}>
                          <option value="notify">{t('rtOnErrorNotify')}</option>
                          <option value="triage">{t('rtOnErrorTriage')}</option>
                          <option value="auto_heal">{t('rtOnErrorAutoHeal')}</option>
                        </select>
                      </div>
                    </div>
                    <div className="set-card-desc">{t('rtPortabilityHint')}</div>
                    {hasRoutinePortabilityRisk({
                      watchCommand: rtMode === 'webhook' ? '' : rtWatchCommand,
                      setupCommand: rtSetupCommand,
                      prompt: rtPrompt,
                      targetDevice: rtTargetDevice,
                      failoverPolicy: rtFailoverPolicy,
                    }) && <div className="msg-err">{t('rtPortabilityWarn')}</div>}
                    {(rtTargetDevice.trim() !== '' || rtFailoverPolicy !== 'auto') && (
                      <div className="fld">
                        <label htmlFor="setRtFailover">{t('rtFailoverPolicy')}</label>
                        <select id="setRtFailover" value={rtFailoverPolicy} onChange={(e) => setRtFailoverPolicy(e.target.value)}>
                          <option value="auto">{t('rtFailoverAuto')}</option>
                          <option value="primary_only">{t('rtFailoverPrimaryOnly')}</option>
                        </select>
                      </div>
                    )}
                    <div className="fld">
                      <label>
                        {t('envRefsLabel')} <em>{rtEnvRefs.length > 0 ? t('envRefsCount', { n: rtEnvRefs.length }) : t('rtOptional')}</em>
                      </label>
                      <VaultEnvRefsField selectedRefs={rtEnvRefs} vaultItems={vaultItems} lang={lang} disabled={rtSaving} onChange={setRtEnvRefs} />
                    </div>
                    <div className="two">
                      <div className="fld">
                        <label htmlFor="setRtRequiresBins">
                          {t('rtRequiresBins')} <em>{t('rtOptional')}</em>
                        </label>
                        <input id="setRtRequiresBins" className="mono" placeholder={t('rtRequiresBinsPh')} value={rtRequiresBins} onChange={(e) => setRtRequiresBins(e.target.value)} />
                      </div>
                      <div className="fld">
                        <label htmlFor="setRtWorkloadKey">
                          {t('rtWorkloadKey')} <em>{t('rtOptional')}</em>
                        </label>
                        <input id="setRtWorkloadKey" className="mono" placeholder={t('rtWorkloadKeyPh')} value={rtWorkloadKey} onChange={(e) => setRtWorkloadKey(e.target.value)} />
                      </div>
                    </div>
                    <div className="fld">
                      <label htmlFor="setRtSetupCommand">
                        {t('rtSetupCommand')} <em>{t('rtOptional')}</em>
                      </label>
                      <input id="setRtSetupCommand" className="mono" placeholder={t('rtSetupCommandPh')} value={rtSetupCommand} onChange={(e) => setRtSetupCommand(e.target.value)} />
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
                  </div>
                </details>
              );
            })()}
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
      {onConfirmTravelTz && onDismissTravelTz && (
        <TravelTimezoneBanner
          defaultTimezone={settings?.defaultTimezone}
          detectedTimezone={detectedTimezone}
          deviceUtcOffsetSec={deviceUtcOffsetSec}
          routineTimezones={settings?.routineTimezones}
          dismissedPairs={dismissedTzPairs}
          lang={lang}
          saving={tzSwitching}
          compactMargin
          onConfirm={onConfirmTravelTz}
          onDismiss={onDismissTravelTz}
        />
      )}

      <div className="rt-toolbar">
        <div className="rt-toolbar-top">
          <div className="mem-scope-seg" role="tablist" aria-label={t('tabRoutines')}>
            {(
              [
                ['all', counts.total > 0 ? `${t('rtFilterAll')} (${counts.total})` : t('rtFilterAll')],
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
          <div className="rt-toolbar-acts">
            <button type="button" className="mp" disabled={loading} onClick={() => void loadAll(false)}>
              {t('refresh')}
            </button>
            <button type="button" id="setRtAddBtn" className="mp go" disabled={bots.length === 0} onClick={() => openEditor('')}>
              {t('rtAddForBot')}
            </button>
          </div>
        </div>
        <div className="rt-set-filter-bar">
          <select aria-label={t('rtBotField')} value={botFilter} onChange={(e) => setBotFilter(e.target.value)}>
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
        grouped.map((group) => {
          const groupBot = botById.get(group.botId);
          const groupModel = resolveDisplayModel(groupBot, '', '');
          return (
            <div key={group.botId} className="set-group" data-bot-scope="" style={botThemeVars(botColor(group.botId, bots))}>
              <div className="set-group-hd">
                <div className="rt-set-bot-hd">
                  <BotAvatar id={group.botId} bots={bots} className="rt-set-bot-av" />
                  <span className="rt-set-bot-name">{group.botName}</span>
                  <span className="rt-set-bot-count">{group.items.length}</span>
                  {groupModel.displayText && (
                    <span className="rt-bot-def" title={groupModel.fullTitle}>
                      <span className="st-sep">·</span>
                      {groupModel.effectiveHarness && <HarnessIcon id={groupModel.effectiveHarness} />}
                      <span className="rt-bot-def-txt">{groupModel.displayText}</span>
                    </span>
                  )}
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
                  <button type="button" className="mp" onClick={() => openEditor(group.botId)}>
                    {t('addShort')}
                  </button>
                </div>
              </div>
              <section className="set-card set-card-rows">
                {group.items.map((rt) => {
                  const bid = rt.botId || group.botId;
                  const rowKey = `${bid}/${rt.id}`;
                  const m = buildRoutineMeta(rt);
                  const modelInfo = resolveDisplayModel(groupBot, rt.harness || '', rt.model || '');
                  const isBusyRunning = Boolean(rt.running || runningKey === rowKey);
                  const isModelOpen = quickModelKey === rowKey;
                  const extraMeta = [m.trig, m.nextOrLast].filter(Boolean).join(' · ');

                  return (
                    <div key={rowKey} className={`set-row-block rt-item${m.isActiveError ? ' has-error' : ''}`}>
                      <div className="rt-item-line1">
                        <button
                          type="button"
                          className="rt-item-title-btn"
                          onClick={() => openDetail(bid, rt.id)}
                        >
                          <span className="rt-title">{rt.name || rt.id}</span>
                        </button>
                        <div className="rt-item-ctrls">
                          <button
                            type="button"
                            className={`rt-item-run-btn${isBusyRunning ? ' is-running' : ''}`}
                            disabled={isBusyRunning}
                            aria-label={isBusyRunning ? t('rtRunningBtn') : t('rtRunBtn')}
                            title={isBusyRunning ? t('rtRunningBtn') : t('rtRunBtn')}
                            onClick={() => void runNow(bid, rt)}
                          >
                            {isBusyRunning ? <span className="rt-run-spin" aria-hidden="true" /> : PlayIcon}
                          </button>
                          <PebbleSwitch
                            checked={Boolean(rt.enabled)}
                            disabled={togglingKey === rowKey}
                            ariaLabel={`${rt.name || rt.id} · ${rt.enabled ? t('rtDisableBtn') : t('rtEnableBtn')}`}
                            onChange={(next) => void toggleEnabled(bid, rt, next)}
                          />
                          <button
                            type="button"
                            className="rt-item-chev"
                            aria-label={t('rtOpenTask')}
                            onClick={() => openDetail(bid, rt.id)}
                          >
                            {ChevronRightIcon}
                          </button>
                        </div>
                      </div>

                      <div className="rt-item-line2">
                        {m.statusInfo && (
                          <>
                            <span className={`st-ind ${m.statusInfo.tone}`}>
                              {m.statusInfo.dot && <span className={`st-dot${m.statusInfo.pulse ? ' pulse' : ''}`} />}
                              {m.statusInfo.label}
                            </span>
                            <span className="st-sep">·</span>
                          </>
                        )}
                        <button
                          type="button"
                          className={`rt-model-pill${modelInfo.isCustom ? ' is-override' : ''}${isModelOpen ? ' open' : ''}`}
                          aria-haspopup="dialog"
                          aria-expanded={isModelOpen}
                          title={modelInfo.fullTitle}
                          onClick={(e) => {
                            if (isModelOpen) {
                              setQuickModelKey('');
                              return;
                            }
                            quickTriggerRef.current = e.currentTarget;
                            setQuickModelKey(rowKey);
                          }}
                        >
                          {modelInfo.effectiveHarness && <HarnessIcon id={modelInfo.effectiveHarness} />}
                          <span className="rt-model-pill-txt">{modelInfo.displayText}</span>
                          {modelInfo.isCustom && <span className="rt-model-pill-dot" aria-hidden="true" />}
                        </button>
                        {extraMeta && (
                          <>
                            <span className="st-sep">·</span>
                            <span className="rt-meta-txt">{extraMeta}</span>
                          </>
                        )}
                      </div>

                      {m.lastErr && (
                        onInspectTask && m.latestTaskId ? (
                          <button
                            type="button"
                            className={`rt-set-err rt-err-btn${m.isErrorAcked ? ' acked' : ''}`}
                            onClick={() => onInspectTask(bid, m.latestTaskId)}
                          >
                            {m.lastErr}
                          </button>
                        ) : (
                          <div className={`rt-set-err${m.isErrorAcked ? ' acked' : ''}`}>{m.lastErr}</div>
                        )
                      )}
                    </div>
                  );
                })}
              </section>
            </div>
          );
        })
      )}

      {renderQuickModelPopover()}
      {renderDetailDrawer()}
      {renderFormModal()}
    </div>
  );
};
