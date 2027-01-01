import type { ChatCard, ChatCardAction, ChatCardItem } from '../types.ts';
import { normalizeTakeoverTarget } from './tasks.ts';

export type CardTranslateFn = (k: string, vars?: Record<string, string | number>) => string;

export function resolveActionCardItems(card: Pick<ChatCard, 'code' | 'status' | 'items' | 'options'>): ChatCardItem[] {
  if (card.items && card.items.length > 0) {
    return card.items;
  }
  if (
    card.code === 'dream_global_rule' &&
    card.status !== 'confirmed' &&
    card.status !== 'dismissed' &&
    card.options &&
    card.options.length > 0
  ) {
    return card.options.map((opt) => {
      const projectId = (opt.badge || '').trim();
      const acts: ChatCardAction[] = [];
      if (projectId) {
        acts.push({
          id: 'demote',
          label: 'Keep in project only',
          style: 'secondary',
          kind: 'memory_demote_to_project',
        });
      }
      acts.push({
        id: 'revert',
        label: 'Revert',
        style: 'danger',
        kind: 'memory_revert_global',
      });
      return {
        id: opt.id,
        title: opt.label,
        description: opt.description,
        badge: projectId || undefined,
        actions: acts,
        status: 'pending',
      };
    });
  }
  return [];
}

export function isCardItemResolved(item: Pick<ChatCardItem, 'status'>): boolean {
  return item.status === 'confirmed' || item.status === 'dismissed';
}

export function resolveCardItemStatusLabel(
  item: Pick<ChatCardItem, 'status' | 'resolvedActionId' | 'resolvedActionKind' | 'resolvedLabel'>,
  t: (k: string) => string,
): string {
  const kind = (item.resolvedActionKind || '').trim();
  const actionId = (item.resolvedActionId || '').trim();
  if (kind === 'memory_revert_global' || actionId === 'revert') {
    return t('cardDreamGlobalRuleStatusReverted');
  }
  if (kind === 'memory_demote_to_project' || actionId === 'demote') {
    return t('cardDreamGlobalRuleStatusDemoted');
  }
  if (item.resolvedLabel?.trim()) {
    return item.resolvedLabel.trim();
  }
  return item.status === 'dismissed' ? t('cardStatusDismissed') : t('cardStatusConfirmed');
}

function hasDreamDemoteAction(card: ChatCard): boolean {
  const items = resolveActionCardItems(card);
  if (items.length > 0) {
    return items.some((it) => (it.actions || []).some((a) => a.kind === 'memory_demote_to_project') || Boolean(it.badge?.trim()));
  }
  return (card.actions || []).some((a) => a.kind === 'memory_demote_to_project');
}

export function isVaultAutoReusedReceipt(card: Pick<ChatCard, 'kind' | 'code'>): boolean {
  return card.kind === 'secret_receipt' && card.code === 'vault_auto_reused';
}

export function formatVaultAutoReuseText(
  card: Pick<ChatCard, 'resultSummary' | 'title'>,
  t: CardTranslateFn,
): string {
  const name = (card.resultSummary || card.title || '').trim();
  return t('secretReceiptVaultAuto', { name });
}

export function resolveTakeoverBadge(
  card: Pick<ChatCard, 'badge' | 'fields' | 'actions'>,
  t: (k: string) => string,
): string {
  const badgeLabel = t('cardTakeoverBadge');
  let deviceName = '';

  const fields = card.fields || [];
  for (let i = 0; i < fields.length; i += 1) {
    if (fields[i].label.trim().toLowerCase() === 'device' && fields[i].value.trim()) {
      deviceName = fields[i].value.trim();
      break;
    }
  }

  if (!deviceName) {
    const actions = card.actions || [];
    for (let i = 0; i < actions.length; i += 1) {
      const targetName = actions[i].payload?.targetName;
      if (typeof targetName === 'string' && targetName.trim()) {
        deviceName = targetName.trim();
        break;
      }
    }
  }

  if (!deviceName) {
    const rawBadge = (card.badge || '').trim();
    if (rawBadge) {
      const stripped = rawBadge.replace(/^takeover\s*[·\-:]\s*/i, '').trim();
      const lower = stripped.toLowerCase();
      const isGeneric =
        !stripped ||
        lower === 'takeover' ||
        lower === badgeLabel.toLowerCase() ||
        lower === t('takeoverTitle').toLowerCase();
      if (!isGeneric) {
        deviceName = stripped;
      }
    }
  }

  if (deviceName && deviceName.toLowerCase() !== badgeLabel.toLowerCase()) {
    return `${badgeLabel} · ${deviceName}`;
  }
  return badgeLabel;
}

export function isVaultSaveCard(card: Pick<ChatCard, 'code'>): boolean {
  return card.code === 'vault_save_proposal' || card.code === 'vault_save_overwrite';
}

export function isVaultOverwriteCard(card: Pick<ChatCard, 'code'>): boolean {
  return card.code === 'vault_save_overwrite';
}

export function isTaskSystemCard(card: Pick<ChatCard, 'code'>): boolean {
  return (
    card.code === 'task_stalled' ||
    card.code === 'task_recovery_confirm' ||
    card.code === 'task_recovery_offline'
  );
}

export type TaskCardTerminalTone = 'confirmed' | 'dismissed' | 'failed' | 'warn';

export interface TaskCardTerminalState {
  reason: string;
  key: string;
  tone: TaskCardTerminalTone;
}

export function resolveCardTaskAttribution(
  card: Pick<ChatCard, 'taskId' | 'taskAlias' | 'taskTitle' | 'fields'>,
): string {
  const alias = (card.taskAlias || '').trim();
  let title = (card.taskTitle || '').trim();
  if (!title) {
    const taskField = (card.fields || []).find(
      (f) => f.label.trim().toLowerCase() === 'task' && f.value.trim() !== '',
    );
    if (taskField) {
      title = taskField.value.trim();
    }
  }
  if (alias && title) {
    const atAlias = `@${alias}`;
    if (title.toLowerCase() === atAlias.toLowerCase()) {
      return atAlias;
    }
    return `${atAlias} · ${title}`;
  }
  if (title) return title;
  if (alias) return `@${alias}`;
  return (card.taskId || '').trim();
}

function mapTaskCardReasonToState(raw: string): TaskCardTerminalState | null {
  switch (raw) {
    case 'resumed':
    case 'resume':
      return { reason: raw, key: 'cardTaskStatusResumed', tone: 'confirmed' };
    case 'completed':
      return { reason: 'completed', key: 'cardTaskStatusCompleted', tone: 'confirmed' };
    case 'failed':
      return { reason: 'failed', key: 'cardTaskStatusFailed', tone: 'failed' };
    case 'auto_aborted':
    case 'auto_stopped':
    case 'auto-aborted':
    case 'auto-stopped':
      return { reason: 'auto_aborted', key: 'cardTaskStatusAutoAborted', tone: 'warn' };
    case 'keep_waiting':
    case 'keep waiting':
    case 'kept waiting':
      return { reason: 'keep_waiting', key: 'cardTaskStatusKeptWaiting', tone: 'confirmed' };
    case 'stop':
    case 'stopped':
      return { reason: 'stop', key: 'cardTaskStatusStopped', tone: 'dismissed' };
    case 'redispatch':
    case 're-dispatch':
    case 're-dispatched':
      return { reason: 'redispatch', key: 'cardTaskStatusRedispatched', tone: 'confirmed' };
    case 'cancelled':
    case 'dismiss':
      return { reason: 'cancelled', key: 'cardStatusDismissed', tone: 'dismissed' };
    default:
      return null;
  }
}

export function resolveTaskCardTerminalState(
  card: Pick<ChatCard, 'code' | 'status' | 'resolvedReason' | 'resolvedActionId' | 'resolvedLabel'>,
): TaskCardTerminalState | null {
  if (!isTaskSystemCard(card)) return null;
  if (card.status !== 'confirmed' && card.status !== 'dismissed') return null;

  const rawReason = (card.resolvedReason || card.resolvedActionId || '').trim().toLowerCase();
  if (rawReason) {
    const mapped = mapTaskCardReasonToState(rawReason);
    if (mapped) return mapped;
  }

  const rawLabel = (card.resolvedLabel || '').trim().toLowerCase();
  if (rawLabel) {
    const mapped = mapTaskCardReasonToState(rawLabel);
    if (mapped) return mapped;
  }

  if (card.status === 'confirmed') {
    return { reason: '', key: 'cardStatusConfirmed', tone: 'confirmed' };
  }
  return { reason: '', key: 'cardStatusDismissed', tone: 'dismissed' };
}

export function resolveTaskCardTerminalDetail(
  card: Pick<ChatCard, 'resolvedLabel' | 'resultSummary'>,
  terminalState: TaskCardTerminalState,
  t: CardTranslateFn,
): string {
  const raw = (card.resultSummary || '').trim();
  if (!raw) return '';
  const lower = raw.toLowerCase();

  switch (terminalState.reason) {
    case 'resumed':
    case 'resume': {
      const actMatch = raw.match(/^Task resumed progress \((.+)\)$/i);
      if (actMatch && actMatch[1].trim()) {
        return t('cardTaskDetailResumedAction', { action: actMatch[1].trim() });
      }
      if (
        lower === 'task resumed producing progress' ||
        lower === 'task state changed before card was attached'
      ) {
        return t('cardTaskDetailResumedProgress');
      }
      if (lower === 'task auto-resumed after restart') {
        return t('cardTaskDetailResumedAfterRestart');
      }
      if (
        lower === 'task resumed after user response' ||
        lower === 'task resumed on follow-up' ||
        lower === 'resumed after user confirmation'
      ) {
        return t('cardTaskDetailResumedUser');
      }
      if (lower === 'resumed') return '';
      break;
    }
    case 'completed': {
      if (lower === 'task completed' || lower === 'task turn completed' || lower === 'completed') {
        return '';
      }
      break;
    }
    case 'failed': {
      const failMatch = raw.match(/^Task failed:\s*(.+)$/i);
      if (failMatch && failMatch[1].trim()) {
        return failMatch[1].trim();
      }
      if (lower === 'task paused due to model quota/rate limit') {
        return t('cardTaskDetailQuotaPaused');
      }
      if (lower === 'task ended with error' || lower === 'failed') {
        return '';
      }
      break;
    }
    case 'auto_aborted': {
      const actMatch = raw.match(
        /^Auto-stopped after ([^()]+?) with no progress \(last action:\s*(.+)\)$/i,
      );
      if (actMatch && actMatch[1].trim() && actMatch[2].trim()) {
        return t('cardTaskDetailAutoAbortedAction', {
          time: actMatch[1].trim(),
          action: actMatch[2].trim(),
        });
      }
      const timeMatch = raw.match(/^Auto-stopped after ([^()]+?) with no progress$/i);
      if (timeMatch && timeMatch[1].trim()) {
        return t('cardTaskDetailAutoAborted', { time: timeMatch[1].trim() });
      }
      break;
    }
    case 'keep_waiting': {
      const extMatch = raw.match(/^Continuing to wait \(\+(\d+)m\)$/i);
      if (extMatch && extMatch[1]) {
        return t('cardTaskDetailKeepWaitingExtended', { minutes: extMatch[1] });
      }
      const noteMatch = raw.match(/^Continuing to wait:\s*(.+)$/i);
      if (noteMatch && noteMatch[1].trim()) {
        return noteMatch[1].trim();
      }
      if (
        lower === 'kept waiting' ||
        lower === 'continuing to wait' ||
        lower === 'keep waiting'
      ) {
        return '';
      }
      break;
    }
    case 'stop': {
      if (
        lower === 'stopped' ||
        lower === 'task stopped' ||
        lower === 'task cancelled' ||
        lower === 'stop'
      ) {
        return '';
      }
      break;
    }
    case 'redispatch': {
      const idMatch = raw.match(/^Re-dispatched \(([^)]+)\)$/i);
      if (idMatch && idMatch[1].trim()) {
        return t('cardTaskDetailRedispatchedTask', { taskId: idMatch[1].trim() });
      }
      if (
        lower === 're-dispatched as a new task' ||
        lower === 're-dispatched' ||
        lower === 're-dispatch'
      ) {
        return '';
      }
      break;
    }
    default:
      break;
  }

  const localizedStatus = t(terminalState.key).trim().toLowerCase();
  const rawLabel = (card.resolvedLabel || '').trim().toLowerCase();
  if (lower === localizedStatus || (rawLabel && lower === rawLabel)) {
    return '';
  }
  return raw;
}

export function resolveSystemCardCopy(
  card: ChatCard,
  t: (k: string) => string,
): { badge: string; title: string; description: string; isWarn: boolean; isTakeover: boolean; isVaultSave: boolean; isVaultOverwrite: boolean } {
  switch (card.code) {
    case 'vault_save_proposal':
      return {
        badge: t('cardVaultSaveBadge'),
        title: t('cardVaultSaveTitle'),
        description: card.description || '',
        isWarn: false,
        isTakeover: false,
        isVaultSave: true,
        isVaultOverwrite: false,
      };
    case 'vault_save_overwrite':
      return {
        badge: t('cardVaultOverwriteBadge'),
        title: t('cardVaultOverwriteTitle'),
        description: card.description || '',
        isWarn: true,
        isTakeover: false,
        isVaultSave: true,
        isVaultOverwrite: true,
      };
    case 'takeover_progress':
      return {
        badge: resolveTakeoverBadge(card, t),
        title: t('cardTakeoverTitle'),
        description: card.description || '',
        isWarn: false,
        isTakeover: true,
        isVaultSave: false,
        isVaultOverwrite: false,
      };
    case 'task_stalled':
      return {
        badge: t('cardTaskStalledBadge'),
        title: t('cardTaskStalledTitle'),
        description: t('cardTaskStalledDesc'),
        isWarn: true,
        isTakeover: false,
        isVaultSave: false,
        isVaultOverwrite: false,
      };
    case 'task_recovery_confirm':
      return {
        badge: t('cardTaskRecoveryConfirmBadge'),
        title: t('cardTaskRecoveryConfirmTitle'),
        description: t('cardTaskRecoveryConfirmDesc'),
        isWarn: true,
        isTakeover: false,
        isVaultSave: false,
        isVaultOverwrite: false,
      };
    case 'task_recovery_offline':
      return {
        badge: t('cardTaskRecoveryOfflineBadge'),
        title: t('cardTaskRecoveryOfflineTitle'),
        description: t('cardTaskRecoveryOfflineDesc'),
        isWarn: true,
        isTakeover: false,
        isVaultSave: false,
        isVaultOverwrite: false,
      };
    case 'stale_schedule_confirm':
      return {
        badge: t('cardStaleScheduleBadge'),
        title: t('cardStaleScheduleTitle'),
        description: t('cardStaleScheduleDesc'),
        isWarn: true,
        isTakeover: false,
        isVaultSave: false,
        isVaultOverwrite: false,
      };
    case 'stale_wakeup_confirm':
      return {
        badge: t('cardStaleWakeupBadge'),
        title: t('cardStaleWakeupTitle'),
        description: t('cardStaleWakeupDesc'),
        isWarn: true,
        isTakeover: false,
        isVaultSave: false,
        isVaultOverwrite: false,
      };
    case 'dream_global_rule':
      return {
        badge: t('cardDreamGlobalRuleBadge'),
        title: t('cardDreamGlobalRuleTitle'),
        description: hasDreamDemoteAction(card) ? t('cardDreamGlobalRuleDesc') : t('cardDreamGlobalRuleDescRevertOnly'),
        isWarn: false,
        isTakeover: false,
        isVaultSave: false,
        isVaultOverwrite: false,
      };
    default:
      return {
        badge: card.badge?.trim() || '',
        title: card.title,
        description: card.description || '',
        isWarn: false,
        isTakeover: false,
        isVaultSave: false,
        isVaultOverwrite: false,
      };
  }
}

export function resolveCardEyebrow(
  card: Pick<ChatCard, 'taskAlias' | 'taskTitle' | 'fields'>,
  badge: string,
): string {
  const cleanBadge = badge.trim();
  const alias = (card.taskAlias || '').trim();
  const taskField = (card.fields || []).find((f) => f.label.trim().toLowerCase() === 'task');
  let origin = '';
  if (alias) {
    const atAlias = `@${alias}`;
    if (!taskField || taskField.value.trim().toLowerCase() !== atAlias.toLowerCase()) {
      origin = atAlias;
    }
  } else if (!taskField) {
    origin = (card.taskTitle || '').trim();
  }
  return [origin, cleanBadge].filter(Boolean).join(' · ');
}

export function resolveSystemFieldLabel(
  code: string | undefined,
  rawLabel: string,
  t: (k: string) => string,
): string {
  if (!code) return rawLabel;
  const trimmed = rawLabel.trim();
  if (code === 'vault_save_proposal' || code === 'vault_save_overwrite') {
    switch (trimmed) {
      case 'Item': return t('cardFieldVaultItem');
      case 'Type': return t('cardFieldVaultKind');
      case 'Source': return t('cardFieldVaultSource');
      case 'Existing item': return t('cardFieldVaultTarget');
      case 'Summary': return t('cardFieldVaultSummary');
    }
  }
  switch (trimmed) {
    case 'Task': return t('cardFieldTask');
    case 'Silent': return t('cardFieldSilent');
    case 'Last action': return t('cardFieldLastAction');
    case 'Reason': return t('cardFieldReason');
    case 'Progress': case 'Summary': return t('cardFieldProgress');
    case 'Device': return t('cardFieldDevice');
    case 'App': return t('cardFieldApp');
    case 'Rule': return t('cardFieldRule');
    case 'Source': return t('cardFieldSource');
    case 'Project': return t('cardFieldProject');
    default: return rawLabel;
  }
}

export function resolveSystemFieldValue(
  code: string | undefined,
  rawLabel: string,
  rawValue: string,
  t: (k: string) => string,
): string {
  if ((code === 'vault_save_proposal' || code === 'vault_save_overwrite') && rawLabel.trim() === 'Type') {
    switch (rawValue.trim()) {
      case 'website_login': return t('cardVaultKindWebsiteLogin');
      case 'api_env': return t('cardVaultKindApiEnv');
      case 'os_password': return t('cardVaultKindOsPassword');
      case 'ssh_key': return t('cardVaultKindSshKey');
      case 'personal_info': return t('cardVaultKindPersonalInfo');
      default: return rawValue;
    }
  }
  return rawValue;
}

export function resolveCardActionLabel(act: ChatCardAction, t: (k: string) => string): string {
  const lbl = act.label.trim();
  if (act.kind === 'vault_save_approve') {
    return act.payload?.overwrite === true ? t('cardVaultOverwriteApproveAction') : t('cardVaultSaveApproveAction');
  }
  if (act.kind === 'vault_save_reject') return t('cardVaultSaveRejectAction');
  if (act.kind === 'takeover_open_desktop') return t('cardTakeoverOpenAction');
  if (act.kind === 'takeover_resume') return t('resumeShort');
  if (act.kind === 'takeover_cancel') return t('cancel');
  if (act.kind === 'apply_settings' && lbl === 'Apply') return t('cardApplyAction');
  if (act.kind === 'dismiss' && lbl === 'Dismiss') return t('cardDismissAction');
  if (act.kind === 'task_keep_waiting') return t('taskActionKeepWaiting');
  if (act.kind === 'task_cancel') return t('taskActionStop');
  if (act.kind === 'task_redispatch') return t('taskActionRedispatch');
  if (act.kind === 'task_resume') return t('taskActionResume');
  if (act.kind === 'memory_revert_global') return t('cardActionRevertGlobalRule');
  if (act.kind === 'memory_demote_to_project') return t('cardActionDemoteToProject');
  if (act.kind === 'stale_wakeup_run' || act.kind === 'stale_routine_run') return t('cardActionRunNow');
  if (act.kind === 'stale_wakeup_cancel' || act.kind === 'stale_routine_cancel') return t('cancel');
  return lbl;
}

export function resolveVaultSaveTerminalState(
  card: Pick<ChatCard, 'code' | 'status' | 'resolvedActionId'>,
): { key: string; tone: 'confirmed' | 'dismissed' } | null {
  if (!isVaultSaveCard(card)) return null;
  if (card.status !== 'confirmed' && card.status !== 'dismissed') return null;
  const outcome = (card.resolvedActionId || '').trim().toLowerCase();
  switch (outcome) {
    case 'updated':
      return { key: 'cardVaultStatusUpdated', tone: 'confirmed' };
    case 'saved':
      return { key: 'cardVaultStatusSaved', tone: 'confirmed' };
    case 'rejected':
      return { key: 'cardVaultStatusRejected', tone: 'dismissed' };
    case 'expired':
      return { key: 'cardVaultStatusExpired', tone: 'dismissed' };
    case 'cancelled':
      return { key: 'cardVaultStatusCancelled', tone: 'dismissed' };
    default:
      if (card.status === 'confirmed') {
        return {
          key: card.code === 'vault_save_overwrite' ? 'cardVaultStatusUpdated' : 'cardVaultStatusSaved',
          tone: 'confirmed',
        };
      }
      return { key: 'cardVaultStatusRejected', tone: 'dismissed' };
  }
}

export function resolveVaultCardErrorText(errCode: string | undefined, fallback: string, t: (k: string) => string): string {
  switch ((errCode || '').trim()) {
    case 'vault_proposal_expired':
      return t('cardVaultErrExpired');
    case 'vault_system_managed_protected':
      return t('cardVaultErrSystemProtected');
    default:
      return fallback;
  }
}

export function resolveTakeoverTerminalState(
  card: Pick<ChatCard, 'code' | 'status' | 'resolvedActionId'>,
): { key: string; tone: 'confirmed' | 'dismissed' } | null {
  if (card.code !== 'takeover_progress') return null;
  const outcome = (card.resolvedActionId || '').trim() || (card.status || '').trim();
  switch (outcome) {
    case 'resolved':
      return { key: 'cardTakeoverResolved', tone: 'confirmed' };
    case 'revoked':
      return { key: 'cardTakeoverRevoked', tone: 'dismissed' };
    case 'superseded':
      return { key: 'cardTakeoverSuperseded', tone: 'dismissed' };
    case 'cancelled':
      return { key: 'cardTakeoverCancelled', tone: 'dismissed' };
    default:
      if (card.status === 'confirmed') return { key: 'cardTakeoverResolved', tone: 'confirmed' };
      if (card.status === 'dismissed') return { key: 'cardTakeoverCancelled', tone: 'dismissed' };
      return null;
  }
}

export function resolveTakeoverOpenDesktopInvocation(
  act: Pick<ChatCardAction, 'payload'>,
  opts?: { messageOriginHost?: string; activeBotId?: string },
): { target: string; botId?: string } {
  const payload = act.payload || {};
  const rawTarget = typeof payload.target === 'string' ? payload.target : '';
  const payloadOriginHost =
    typeof payload.originHostId === 'string' && payload.originHostId.trim()
      ? payload.originHostId
      : (opts?.messageOriginHost || '');
  const payloadDeviceId = typeof payload.deviceId === 'string' ? payload.deviceId : '';
  const payloadBotId =
    typeof payload.botId === 'string' && payload.botId.trim()
      ? payload.botId.trim()
      : (opts?.activeBotId?.trim() || undefined);
  const target = normalizeTakeoverTarget(rawTarget, payloadOriginHost, payloadDeviceId);
  return { target, botId: payloadBotId };
}
