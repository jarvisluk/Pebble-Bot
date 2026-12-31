import type { BotTask, BotTaskEvent } from '../types';
import type { NoticeTranslator } from './localizedNotice.ts';

const RE_AUTO_STOPPED_SILENT = /^Auto-stopped after ([^\s]+) with no progress(?:\s*\(last action:\s*([^)]+)\))?$/i;
const RE_HOST_OFFLINE_ERR = /^Origin\/execution host "([^"]+)" went offline/i;
const RE_HOST_OFFLINE_SUMMARY = /^Interrupted when host ([^\s(]+) went offline(?:\s*\(may have unlanded worktree changes(?: on branch ([^)]+))?\))?/i;
const RE_CLUSTER_RESTART = /^Node restarted in cluster;\s*paused for cluster sync reconciliation/i;
const RE_DEP_OFFLINE = /^Paused waiting on offline-interrupted upstream ([^\s(]+)\s*\(([^)]+)\)/i;
const RE_DEP_FAILED = /^dependency (?:(@[^\s]+)\s*\([^)]+\)|task ([^\s]+)) failed\b/i;
const RE_DEP_CANCELLED = /^dependency (?:(@[^\s]+)\s*\([^)]+\)|task ([^\s]+)) cancelled\b/i;
const RE_DEP_NOT_FOUND = /^dependency task ([^\s]+) not found\b/i;

export function formatTaskReasonCode(
  code: string | undefined,
  params: Record<string, string> | undefined,
  t: NoticeTranslator,
): string | null {
  if (!code) return null;
  const p = params || {};
  switch (code.trim()) {
    case 'waiting_deps':
      return t('taskReasonWaitingDeps');
    case 'waiting_dep_offline':
      if (p.host) return t('taskReasonWaitingDepOfflineHost', { upstream: p.upstream || p.taskId || '', host: p.host });
      return t('taskReasonWaitingDepOffline', { upstream: p.upstream || p.taskId || '' });
    case 'host_offline':
      if (p.branch) return t('taskReasonHostOfflineBranch', { host: p.host || '', branch: p.branch });
      return t('taskReasonHostOffline', { host: p.host || '' });
    case 'cluster_restart_reconcile':
      return t('taskReasonClusterRestartReconcile');
    case 'quota_paused': {
      const modelLabel = p.model || p.harness || '';
      return modelLabel ? t('taskReasonQuotaPausedModel', { model: modelLabel }) : t('taskReasonQuotaPaused');
    }
    case 'cancelled_by_user':
      return t('taskReasonCancelledByUser');
    case 'cancelled_stalled':
      return t('taskReasonCancelledStalled');
    case 'auto_stopped_silent':
      if (p.action) return t('taskReasonAutoStoppedSilentAction', { duration: p.duration || '', action: p.action });
      return t('taskReasonAutoStoppedSilent', { duration: p.duration || '' });
    case 'fenced_orphan':
      return t('taskReasonFencedOrphan');
    case 'dep_failed':
      return t('taskReasonDepFailed', { dep: p.dep || p.taskId || '' });
    case 'dep_cancelled':
      return t('taskReasonDepCancelled', { dep: p.dep || p.taskId || '' });
    case 'dep_not_found':
      return t('taskReasonDepNotFound', { taskId: p.taskId || '' });
    case 'interrupted_shutdown':
      return t('taskReasonInterruptedShutdown');
    default:
      return null;
  }
}

export function localizeTaskReasonText(rawText: string | undefined, t: NoticeTranslator): string {
  const raw = (rawText || '').trim();
  if (!raw) return '';
  if (raw === 'Cancelled by user') return t('taskReasonCancelledByUser');
  if (raw === 'Cancelled by user (suspected stalled)') return t('taskReasonCancelledStalled');
  if (raw === 'task runner fenced out without an active replacement runner') return t('taskReasonFencedOrphan');
  if (raw === 'interrupted by hub shutdown') return t('taskReasonInterruptedShutdown');
  let m = RE_AUTO_STOPPED_SILENT.exec(raw);
  if (m) {
    return m[2]
      ? t('taskReasonAutoStoppedSilentAction', { duration: m[1], action: m[2].trim() })
      : t('taskReasonAutoStoppedSilent', { duration: m[1] });
  }
  if (RE_CLUSTER_RESTART.test(raw)) {
    const sepIdx = raw.indexOf(' · ');
    const prefix = t('taskReasonClusterRestartReconcile');
    return sepIdx >= 0 ? `${prefix}${raw.slice(sepIdx)}` : prefix;
  }
  m = RE_HOST_OFFLINE_ERR.exec(raw);
  if (m) return t('taskReasonHostOffline', { host: m[1] });
  m = RE_HOST_OFFLINE_SUMMARY.exec(raw);
  if (m) {
    const sepIdx = raw.indexOf(' · ');
    const prefix = m[2]
      ? t('taskReasonHostOfflineBranch', { host: m[1], branch: m[2].trim() })
      : t('taskReasonHostOffline', { host: m[1] });
    return sepIdx >= 0 ? `${prefix}${raw.slice(sepIdx)}` : prefix;
  }
  m = RE_DEP_OFFLINE.exec(raw);
  if (m) {
    const inner = m[2];
    const onIdx = inner.indexOf(' on ');
    if (onIdx >= 0) {
      return t('taskReasonWaitingDepOfflineHost', { upstream: m[1], host: inner.slice(onIdx + 4).trim() });
    }
    return t('taskReasonWaitingDepOffline', { upstream: m[1] });
  }
  m = RE_DEP_FAILED.exec(raw);
  if (m) return t('taskReasonDepFailed', { dep: m[1] || m[2] || '' });
  m = RE_DEP_CANCELLED.exec(raw);
  if (m) return t('taskReasonDepCancelled', { dep: m[1] || m[2] || '' });
  m = RE_DEP_NOT_FOUND.exec(raw);
  if (m) return t('taskReasonDepNotFound', { taskId: m[1] });
  return raw;
}

export function formatTaskStatusReason(
  task: Pick<BotTask, 'statusReason' | 'error' | 'recoverySummary' | 'status'> | null | undefined,
  t: NoticeTranslator,
  fallbackText?: string,
): string {
  if (!task) return localizeTaskReasonText(fallbackText, t);
  if (task.statusReason?.code) {
    const structured = formatTaskReasonCode(task.statusReason.code, task.statusReason.params, t);
    if (structured) return structured;
  }
  const cand = fallbackText ?? task.error ?? task.recoverySummary ?? '';
  return localizeTaskReasonText(cand, t);
}

export function localizeTaskApprovalDecision(decision: string | undefined, t: NoticeTranslator): string {
  switch ((decision || '').trim()) {
    case 'allow_once':
      return t('taskApprovalDecisionAllowOnce');
    case 'allow_always':
      return t('taskApprovalDecisionAllowAlways');
    case 'reject':
      return t('taskApprovalDecisionReject');
    default:
      return (decision || '').trim();
  }
}

export function localizeTaskTakeoverState(state: string | undefined, t: NoticeTranslator): string {
  switch ((state || '').trim().toLowerCase()) {
    case 'requested':
    case 'pending':
    case '':
      return t('taskTakeoverStateRequested');
    case 'resolved':
    case 'completed':
      return t('taskTakeoverStateResolved');
    case 'cancelled':
    case 'dismissed':
      return t('taskTakeoverStateCancelled');
    case 'revoked':
      return t('taskTakeoverStateRevoked');
    default:
      return (state || '').trim();
  }
}

export function formatTaskEventNoticePayload(payload: Record<string, unknown>, t: NoticeTranslator): string {
  const kind = String(payload.kind || payload.action || payload.code || '').trim();
  if (kind === 'delivery_guardrail') {
    const from = String(payload.requestedDelivery || '');
    const to = String(payload.effectiveDelivery || '');
    if (from && to) return t('taskEventDeliveryGuardrail', { from, to });
  }
  if (kind === 'worktree_takeover') {
    const branch = String(payload.branch || '');
    if (branch) return t('taskEventWorktreeTakeover', { branch });
  }
  const msg = String(payload.message || payload.warning || '').trim();
  if (msg) return `${t('taskEventNotice')}: ${msg}`;
  return t('taskEventNotice');
}

export function extractReasonParamsFromEvent(payload: Record<string, unknown>): Record<string, string> | undefined {
  const raw = payload.reasonParams;
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(raw as Record<string, unknown>)) {
    if (typeof v === 'string' && v) out[k] = v;
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

export function formatTaskEventStatusText(
  ev: Pick<BotTaskEvent, 'eventType' | 'payload'>,
  t: NoticeTranslator,
  translateKey: (key: string) => string,
): string {
  const p = (ev.payload && typeof ev.payload === 'object' ? ev.payload : {}) as Record<string, unknown>;
  const st = String(p.status || '').trim();
  const curAction = String(p.currentAction || '').trim();
  const statusKey = st === 'queued' && curAction === 'waiting_deps' ? 'taskStatus_waiting_deps' : `taskStatus_${st}`;
  const lbl = translateKey(statusKey) === statusKey ? st : translateKey(statusKey);
  const base = t('taskEventStatus', { status: lbl || st });
  const reasonCode = String(p.reasonCode || '').trim();
  const reasonText = reasonCode
    ? formatTaskReasonCode(reasonCode, extractReasonParamsFromEvent(p), t)
    : (typeof p.reason === 'string' && p.reason.trim() ? localizeTaskReasonText(p.reason, t) : null);
  return reasonText ? `${base} · ${reasonText}` : base;
}
