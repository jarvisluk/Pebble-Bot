import type { ChatCard, ChatCardAction } from '../types.ts';
import { normalizeTakeoverTarget } from './tasks.ts';

export type CardTranslateFn = (k: string, vars?: Record<string, string | number>) => string;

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

export function resolveSystemCardCopy(
  card: ChatCard,
  t: (k: string) => string,
): { badge: string; title: string; description: string; isWarn: boolean; isTakeover: boolean } {
  switch (card.code) {
    case 'takeover_progress':
      return {
        badge: resolveTakeoverBadge(card, t),
        title: t('cardTakeoverTitle'),
        description: card.description || '',
        isWarn: false,
        isTakeover: true,
      };
    case 'task_stalled':
      return {
        badge: t('cardTaskStalledBadge'),
        title: t('cardTaskStalledTitle'),
        description: t('cardTaskStalledDesc'),
        isWarn: true,
        isTakeover: false,
      };
    case 'task_recovery_confirm':
      return {
        badge: t('cardTaskRecoveryConfirmBadge'),
        title: t('cardTaskRecoveryConfirmTitle'),
        description: t('cardTaskRecoveryConfirmDesc'),
        isWarn: true,
        isTakeover: false,
      };
    case 'task_recovery_offline':
      return {
        badge: t('cardTaskRecoveryOfflineBadge'),
        title: t('cardTaskRecoveryOfflineTitle'),
        description: t('cardTaskRecoveryOfflineDesc'),
        isWarn: true,
        isTakeover: false,
      };
    case 'dream_global_rule':
      return {
        badge: t('cardDreamGlobalRuleBadge'),
        title: t('cardDreamGlobalRuleTitle'),
        description: t('cardDreamGlobalRuleDesc'),
        isWarn: false,
        isTakeover: false,
      };
    default:
      return {
        badge: card.badge?.trim() || '',
        title: card.title,
        description: card.description || '',
        isWarn: false,
        isTakeover: false,
      };
  }
}

export function resolveSystemFieldLabel(
  code: string | undefined,
  rawLabel: string,
  t: (k: string) => string,
): string {
  if (!code) return rawLabel;
  switch (rawLabel.trim()) {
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

export function resolveCardActionLabel(act: ChatCardAction, t: (k: string) => string): string {
  const lbl = act.label.trim();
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
