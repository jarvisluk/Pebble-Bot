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
