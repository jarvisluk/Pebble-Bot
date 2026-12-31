import assert from 'node:assert/strict';
import test from 'node:test';
import { APIError, formatAPIError, formatSendError } from './api.ts';
import { formatChatErrorPill, formatChatErrorTitle, parseChatError } from './chatError.ts';
import { I18N, SUPPORTED_LANGS, translate } from './i18n.ts';
import {
  apiErrorCodeToI18nKey,
  formatLocalizedNotice,
} from './localizedNotice.ts';
import {
  formatTaskEventNoticePayload,
  formatTaskEventStatusText,
  formatTaskReasonCode,
  formatTaskStatusReason,
  localizeTaskApprovalDecision,
  localizeTaskReasonText,
  localizeTaskTakeoverState,
} from './taskLocalizedNotice.ts';
import { effectiveTaskStatusKey } from './tasks.ts';

const tEn = (k, vars) => translate('en', k, vars);
const tZh = (k, vars) => translate('zh-CN', k, vars);

test('apiErrorCodeToI18nKey, formatAPIError, and formatSendError localize backend error codes', () => {
  assert.equal(apiErrorCodeToI18nKey('bot_queue_full'), 'apiErrBotQueueFull');
  assert.equal(apiErrorCodeToI18nKey('hub_draining'), 'apiErrHubDraining');
  assert.equal(apiErrorCodeToI18nKey('task_not_found'), 'apiErrTaskNotFound');
  assert.equal(apiErrorCodeToI18nKey('unknown_code_xyz'), null);

  assert.equal(
    formatSendError(new APIError('queue full', 429, 'bot_queue_full'), tZh),
    tZh('apiErrBotQueueFull'),
  );
  assert.equal(
    formatAPIError(new APIError('draining', 503, 'hub_draining'), tZh),
    tZh('apiErrHubDraining'),
  );
  assert.equal(
    formatAPIError(new APIError('offline', 502, 'target_device_offline'), tEn),
    tEn('apiErrTargetDeviceOffline'),
  );
});

test('formatLocalizedNotice maps structured reset/clear/system notices and legacy fallback text', () => {
  const resetZh = formatLocalizedNotice(
    { code: 'session_reset', params: { sessionId: 'ses_123' } },
    'Session reset (previous: ses_123). Workspace and memory/ preserved.',
    tZh,
  );
  assert.ok(resetZh.includes('ses_123') && resetZh.includes('重置'), resetZh);

  const resetNoneZh = formatLocalizedNotice({ code: 'session_reset_none' }, 'No active session to reset.', tZh);
  assert.equal(resetNoneZh, tZh('noticeSessionResetNone'));

  const clearedZh = formatLocalizedNotice(
    { code: 'session_cleared', params: { sessionId: 'ses_456' } },
    'Session cleared (previous: ses_456). No handoff carried forward.',
    tZh,
  );
  assert.ok(clearedZh.includes('ses_456') && clearedZh.includes('清空'), clearedZh);

  assert.equal(formatLocalizedNotice({ code: 'turn_stopped' }, 'Stopped', tZh), tZh('noticeTurnStopped'));
  assert.equal(formatLocalizedNotice({ code: 'no_response' }, 'No response returned.', tZh), tZh('noticeNoResponse'));

  // Legacy history fallback without structured notice
  assert.equal(
    formatLocalizedNotice(undefined, 'Session reset (previous: ses_old). Workspace and memory/ preserved.', tZh),
    tZh('noticeSessionReset', { sessionId: 'ses_old' }),
  );
  assert.equal(formatLocalizedNotice(undefined, 'Stopped', tZh), tZh('noticeTurnStopped'));
  assert.equal(formatLocalizedNotice(undefined, 'No response returned.', tZh), tZh('noticeNoResponse'));
  assert.equal(
    formatLocalizedNotice(undefined, 'Always allowed for this session: bash', tZh),
    tZh('noticeApprovalAllowedSession', { tool: 'bash' }),
  );
});

test('task status key, statusReason, and task event helpers localize all lifecycle states and reasons', () => {
  assert.equal(effectiveTaskStatusKey({ status: 'queued', currentAction: 'waiting_deps' }), 'taskStatus_waiting_deps');
  assert.equal(effectiveTaskStatusKey({ status: 'queued', waitingOnDeps: ['tsk_1'] }), 'taskStatus_waiting_deps');
  assert.equal(effectiveTaskStatusKey({ status: 'queued' }), 'taskStatus_queued');
  assert.equal(effectiveTaskStatusKey({ status: 'running', stalledAt: '2026-12-31T00:00:00Z' }), 'taskStatus_stalled');
  assert.equal(effectiveTaskStatusKey({ status: 'paused_quota' }), 'taskStatus_paused_quota');
  assert.equal(effectiveTaskStatusKey({ status: 'paused_offline' }), 'taskStatus_paused_offline');

  assert.equal(
    formatTaskStatusReason({ status: 'cancelled', statusReason: { code: 'cancelled_by_user' }, error: 'Cancelled by user' }, tZh),
    tZh('taskReasonCancelledByUser'),
  );
  assert.equal(
    formatTaskStatusReason({ status: 'paused_offline', statusReason: { code: 'host_offline', params: { host: 'mac-mini', branch: 'feat/x' } } }, tZh),
    tZh('taskReasonHostOfflineBranch', { host: 'mac-mini', branch: 'feat/x' }),
  );
  assert.equal(
    formatTaskStatusReason({ status: 'paused_quota', statusReason: { code: 'quota_paused', params: { model: 'claude-opus-4' } } }, tZh),
    tZh('taskReasonQuotaPausedModel', { model: 'claude-opus-4' }),
  );
  assert.equal(
    formatTaskReasonCode('auto_stopped_silent', { duration: '30m', action: 'bash' }, tZh),
    tZh('taskReasonAutoStoppedSilentAction', { duration: '30m', action: 'bash' }),
  );
  assert.equal(
    localizeTaskReasonText('dependency @worker-1 (tsk_9) failed', tZh),
    tZh('taskReasonDepFailed', { dep: '@worker-1' }),
  );

  assert.equal(
    formatTaskEventStatusText(
      { eventType: 'status', payload: { status: 'queued', currentAction: 'waiting_deps', reasonCode: 'waiting_deps' } },
      tZh,
      (k) => translate('zh-CN', k),
    ),
    `${tZh('taskEventStatus', { status: tZh('taskStatus_waiting_deps') })} · ${tZh('taskReasonWaitingDeps')}`,
  );
  assert.equal(localizeTaskApprovalDecision('allow_always', tZh), tZh('taskApprovalDecisionAllowAlways'));
  assert.equal(localizeTaskTakeoverState('revoked', tZh), tZh('taskTakeoverStateRevoked'));
  assert.equal(
    formatTaskEventNoticePayload({ kind: 'delivery_guardrail', requestedDelivery: 'silent', effectiveDelivery: 'wake' }, tZh),
    tZh('taskEventDeliveryGuardrail', { from: 'silent', to: 'wake' }),
  );
});

test('chatError localizes task_failed, task_cancelled, and hub shutdown notices', () => {
  const failedParsed = parseChatError('Task failed: Cancelled by user');
  assert.equal(failedParsed.taskKind, 'failed');
  assert.equal(formatChatErrorTitle(failedParsed, tZh), tZh('chatErrorTaskFailedTitle'));
  assert.equal(
    formatChatErrorPill(failedParsed, tZh, { code: 'task_failed', params: { reasonCode: 'fenced_orphan' } }),
    tZh('chatErrorTaskFailed', { summary: tZh('taskReasonFencedOrphan') }),
  );

  const shutdownParsed = parseChatError('Execution failed: interrupted by hub shutdown');
  assert.equal(shutdownParsed.interruptedShutdown, true);
  assert.equal(formatChatErrorPill(shutdownParsed, tZh), tZh('chatErrorInterruptedShutdown'));
});

test('all 9 locales contain non-empty translations for all structured error, task reason, and reset notice keys', () => {
  const requiredKeys = [
    'apiErrHubDraining',
    'apiErrBotNotFound',
    'apiErrBotQueueFull',
    'apiErrTaskNotFound',
    'noticeSessionReset',
    'noticeSessionResetNone',
    'noticeSessionCleared',
    'noticeSessionClearedNone',
    'noticeTurnStopped',
    'noticeNoResponse',
    'chatErrorTaskFailedTitle',
    'chatErrorTaskCancelledTitle',
    'chatErrorInterruptedShutdown',
    'taskStatus_waiting_deps',
    'taskReasonWaitingDeps',
    'taskReasonHostOffline',
    'taskReasonQuotaPaused',
    'taskReasonCancelledByUser',
    'taskReasonFencedOrphan',
    'taskEventNotice',
    'taskApprovalDecisionAllowOnce',
    'taskTakeoverStateRequested',
  ];
  for (const lang of SUPPORTED_LANGS) {
    const dict = I18N[lang];
    for (const key of requiredKeys) {
      assert.ok(dict[key] && dict[key].trim().length > 0, `missing ${key} in ${lang}`);
    }
  }
});
