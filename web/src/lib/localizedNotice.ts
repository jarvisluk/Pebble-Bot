import type { LocalizedNotice } from '../types';

export type NoticeTranslator = (key: string, vars?: Record<string, string | number>) => string;

const API_ERROR_CODE_I18N: Record<string, string> = {
  hub_draining: 'apiErrHubDraining',
  bot_not_found: 'apiErrBotNotFound',
  bot_queue_full: 'apiErrBotQueueFull',
  task_not_found: 'apiErrTaskNotFound',
  ripple_not_found: 'apiErrRippleNotFound',
  routine_not_found: 'apiErrRoutineNotFound',
  routine_already_running: 'apiErrRoutineAlreadyRunning',
  node_offline: 'apiErrNodeOffline',
  target_device_offline: 'apiErrTargetDeviceOffline',
  remote_task_unavailable: 'apiErrRemoteTaskUnavailable',
  remote_control_unavailable: 'apiErrRemoteControlUnavailable',
  attachment_expired: 'apiErrAttachmentExpired',
  forbidden: 'apiErrForbidden',
  peer_unreachable: 'apiErrPeerUnreachable',
  secret_origin_unavailable: 'apiErrSecretOriginUnavailable',
  worktree_unlanded_changes: 'apiErrWorktreeUnlanded',
  land_conflict: 'apiErrLandConflict',
  warm_route_ambiguous: 'apiErrWarmRouteAmbiguous',
  harness_auto_install_unsupported: 'apiErrHarnessAutoInstallUnsupported',
  webhook_secret_required: 'apiErrWebhookSecretRequired',
  message_required: 'apiErrMessageRequired',
  invalid_client_msg_id: 'apiErrInvalidClientMsgId',
  project_not_found: 'apiErrProjectNotFound',
  project_exists: 'apiErrProjectExists',
  repo_busy: 'apiErrRepoBusy',
  payload_too_large: 'apiErrPayloadTooLarge',
  message_too_large: 'messageTooLarge',
  update_approval_superseded: 'apiErrUpdateApprovalSuperseded',
  update_approval_timeout: 'apiErrUpdateApprovalExpired',
  update_approval_cancelled: 'apiErrUpdateApprovalCancelled',
  update_human_only: 'apiErrUpdateHumanOnly',
};

export function apiErrorCodeToI18nKey(code?: string | null): string | null {
  if (!code) return null;
  const norm = code.trim().toLowerCase();
  if (!norm) return null;
  return API_ERROR_CODE_I18N[norm] ?? null;
}

const RE_SESSION_RESET = /^Session reset \(previous:\s*([^)]+)\)\.\s*Workspace (?:and|&) memory\/ (?:are )?preserved\.?$/i;
const RE_SESSION_CLEARED = /^Session cleared \(previous:\s*([^)]+)\)\.\s*No handoff carried forward\.?$/i;
const RE_SESSION_ERR_ARCHIVED = /^Session error detected;\s*archived previous session \(([^)]+)\) and retrying in a new session\.?$/i;
const RE_HARNESS_SWITCHED_FROM = /^Switched harness from ([^\s]+) to ([^\s]+) \(continuing session ([^)]+)\)\.?$/i;
const RE_HARNESS_SWITCHED_TO = /^Switched harness to ([^\s]+) \(continuing session ([^)]+)\)\.?$/i;
const RE_MODE_SWITCHED = /^Switched (.+) permission mode to ([^\s.]+)\.?$/i;
const RE_APPROVAL_SESSION = /^Always allowed for this session:\s*(.+)$/i;
const RE_APPROVAL_ALLOWED = /^Approved\s+([^:]+?)(?::\s*(.+))?$/i;
const RE_APPROVAL_REJECTED = /^Rejected\s+([^:(]+?)(?::\s*(.+?))?(?:\s*\(([^)]+)\))?$/i;
const RE_BG_TASK_ONE = /^Background task "(.+)" completed\.\s*Open the task card to view full details\.?$/i;
const RE_BG_TASK_MANY = /^(\d+) background tasks completed \((.+)\)\.\s*Open task details to view full output\.?$/i;
const RE_ROUTINE_AUTO_HEALED = /^auto-healed\s+routine\s+"((?:[^"\\\n]|\\.)+)"\s+after\s+error\s*:\s*(.*)$/i;

function formatNoticeCode(code: string, params: Record<string, string> | undefined, t: NoticeTranslator): string | null {
  const p = params || {};
  switch (code) {
    case 'session_reset':
      return t('noticeSessionReset', { sessionId: p.sessionId || '' });
    case 'session_reset_none':
      return t('noticeSessionResetNone');
    case 'session_cleared':
      return t('noticeSessionCleared', { sessionId: p.sessionId || '' });
    case 'session_cleared_none':
      return t('noticeSessionClearedNone');
    case 'session_error_archived':
      return t('noticeSessionErrorArchived', { sessionId: p.sessionId || '' });
    case 'turn_stopped':
      return t('noticeTurnStopped');
    case 'no_response':
      return t('noticeNoResponse');
    case 'execution_interrupted_shutdown':
      return t('noticeExecutionInterruptedShutdown');
    case 'harness_switched':
      if (p.from) {
        return t('noticeHarnessSwitched', { from: p.from, to: p.to || '', sessionId: p.sessionId || '' });
      }
      return t('noticeHarnessSwitchedTo', { to: p.to || '', sessionId: p.sessionId || '' });
    case 'mode_switched':
      return t('noticeModeSwitched', { name: p.name || '', mode: p.mode || '' });
    case 'approval_allowed_once':
      if (p.summary) {
        return t('noticeApprovalAllowedOnceSummary', { tool: p.tool || '', summary: p.summary });
      }
      return t('noticeApprovalAllowedOnce', { tool: p.tool || '' });
    case 'approval_allowed_session':
      return t('noticeApprovalAllowedSession', { tool: p.tool || '' });
    case 'approval_rejected':
      if (p.reason) {
        return t('noticeApprovalRejectedReason', { tool: p.tool || '', reason: p.reason });
      }
      if (p.summary) {
        return t('noticeApprovalRejectedSummary', { tool: p.tool || '', summary: p.summary });
      }
      return t('noticeApprovalRejected', { tool: p.tool || '' });
    case 'update_approval_superseded':
      return t('updateNoticeSuperseded');
    case 'update_approval_expired':
      return t('updateNoticeExpired');
    case 'update_approval_cancelled':
      return t('updateNoticeCancelled');
    case 'update_apply_cancelled':
      return t('updateNoticeApplyCancelled');
    case 'background_tasks_completed':
      if (p.count === '1' || !p.count) {
        return t('noticeBackgroundTaskCompletedOne', { labels: p.labels || '' });
      }
      return t('noticeBackgroundTasksCompletedMany', { count: p.count, labels: p.labels || '' });
    case 'task_failed':
      return p.detail ? t('chatErrorTaskFailed', { summary: p.detail }) : t('chatErrorTaskFailedTitle');
    case 'task_cancelled':
      return p.detail ? t('chatErrorTaskCancelled', { summary: p.detail }) : t('chatErrorTaskCancelledTitle');
    case 'routine_failed':
      if (p.name) {
        return p.detail
          ? t('chatErrorRoutineFailed', { name: p.name, summary: p.detail })
          : t('chatErrorRoutineFailedTitle', { name: p.name });
      }
      return null;
    default:
      return null;
  }
}

export function formatLocalizedNotice(
  notice: LocalizedNotice | null | undefined,
  fallbackText: string,
  t: NoticeTranslator,
): string {
  if (notice && notice.code) {
    const formatted = formatNoticeCode(notice.code.trim(), notice.params, t);
    if (formatted) return formatted;
  }
  const raw = (fallbackText || '').trim();
  if (!raw) return '';
  if (raw === 'Stopped') return t('noticeTurnStopped');
  if (raw === 'No response returned.') return t('noticeNoResponse');
  if (raw === 'No active session to reset.') return t('noticeSessionResetNone');
  if (raw === 'No active session to clear.') return t('noticeSessionClearedNone');
  if (raw === 'Execution failed: interrupted by hub shutdown' || raw === 'interrupted by hub shutdown') {
    return t('noticeExecutionInterruptedShutdown');
  }
  let m = RE_SESSION_RESET.exec(raw);
  if (m) return t('noticeSessionReset', { sessionId: m[1].trim() });
  m = RE_SESSION_CLEARED.exec(raw);
  if (m) return t('noticeSessionCleared', { sessionId: m[1].trim() });
  m = RE_SESSION_ERR_ARCHIVED.exec(raw);
  if (m) return t('noticeSessionErrorArchived', { sessionId: m[1].trim() });
  m = RE_HARNESS_SWITCHED_FROM.exec(raw);
  if (m) return t('noticeHarnessSwitched', { from: m[1], to: m[2], sessionId: m[3].trim() });
  m = RE_HARNESS_SWITCHED_TO.exec(raw);
  if (m) return t('noticeHarnessSwitchedTo', { to: m[1], sessionId: m[2].trim() });
  m = RE_MODE_SWITCHED.exec(raw);
  if (m) return t('noticeModeSwitched', { name: m[1].trim(), mode: m[2].trim() });
  m = RE_APPROVAL_SESSION.exec(raw);
  if (m) return t('noticeApprovalAllowedSession', { tool: m[1].trim() });
  m = RE_APPROVAL_ALLOWED.exec(raw);
  if (m) {
    return m[2]
      ? t('noticeApprovalAllowedOnceSummary', { tool: m[1].trim(), summary: m[2].trim() })
      : t('noticeApprovalAllowedOnce', { tool: m[1].trim() });
  }
  m = RE_APPROVAL_REJECTED.exec(raw);
  if (m) {
    if (m[3]) return t('noticeApprovalRejectedReason', { tool: m[1].trim(), reason: m[3].trim() });
    if (m[2]) return t('noticeApprovalRejectedSummary', { tool: m[1].trim(), summary: m[2].trim() });
    return t('noticeApprovalRejected', { tool: m[1].trim() });
  }
  m = RE_BG_TASK_ONE.exec(raw);
  if (m) return t('noticeBackgroundTaskCompletedOne', { labels: m[1].trim() });
  m = RE_BG_TASK_MANY.exec(raw);
  if (m) return t('noticeBackgroundTasksCompletedMany', { count: m[1], labels: m[2].trim() });
  return fallbackText;
}

export function localizeRoutineAutoHealedText(text: string, t: NoticeTranslator): string {
  const trimmed = String(text || '').trim();
  if (!trimmed || (trimmed.charCodeAt(0) !== 65 && trimmed.charCodeAt(0) !== 97)) return text;
  const m = RE_ROUTINE_AUTO_HEALED.exec(trimmed);
  if (!m) return text;
  const name = m[1].replace(/\\(["\\])/g, '$1').trim();
  if (!name) return text;
  const rest = m[2].replace(/\s+/g, ' ').trim();
  return rest
    ? t('chatErrorRoutineAutoHealed', { name, summary: rest })
    : t('chatErrorRoutineAutoHealedTitle', { name });
}
