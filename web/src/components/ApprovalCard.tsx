import '../styles/features/unbox.css';
import '../styles/features/tasks.css';
import React, { useEffect, useState } from 'react';
import type { PendingApproval, ResolvedLang } from '../types';
import { translate } from '../lib/i18n';
import { formatCloneAttributionLabel } from '../lib/tasks';
import {
  extractWorkspaceAuthDetails,
  formatApprovalRawInput,
  hasApprovalRawInput,
  resolveApprovalActions,
} from '../lib/workspaceAuth';
import { PebbleButton } from './PebblePrimitives';

interface ApprovalCardProps {
  approval: PendingApproval;
  lang: ResolvedLang;
  onReply: (
    id: string,
    decision: 'allow_once' | 'allow_always' | 'reject',
    optionId?: string,
    reason?: string,
  ) => Promise<void>;
}

const ApprovalCardInner: React.FC<ApprovalCardProps> = ({ approval, lang, onReply }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [reason, setReason] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [err, setErr] = useState('');

  useEffect(() => {
    setReason('');
    setSubmitting(false);
    setErr('');
  }, [approval.id]);

  const isWorkspaceAuth = approval.kind === 'workspace_auth';
  const kindKey = `permKind_${approval.kind || 'other'}`;
  const kindLabel = isWorkspaceAuth
    ? t('permKind_workspace_auth')
    : translate(lang, kindKey) === kindKey
      ? approval.kind || 'tool'
      : translate(lang, kindKey);

  const actions = resolveApprovalActions(approval, t);
  const wsDetails = extractWorkspaceAuthDetails(approval);
  const hasRawInput = hasApprovalRawInput(approval.rawInput);
  const showToolName = Boolean(
    approval.toolName && (!isWorkspaceAuth || approval.toolName !== 'workspace_auth'),
  );
  const showTitle = Boolean(
    approval.title && approval.title !== approval.toolName && approval.title !== kindLabel,
  );
  const showSummary = Boolean(
    approval.summary &&
      (!wsDetails ||
        (approval.summary.trim() !== wsDetails.taskSummary &&
          approval.summary.trim() !== wsDetails.path)),
  );
  const cloneBadge = formatCloneAttributionLabel(approval, t);

  const submit = async (
    decision: 'allow_once' | 'allow_always' | 'reject',
    optionId?: string,
    denyReason?: string,
  ) => {
    if (submitting) return;
    setSubmitting(true);
    setErr('');
    try {
      await onReply(approval.id, decision, optionId, denyReason);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setSubmitting(false);
    }
  };

  const eyebrowText = [t('approvalWaitingBadge'), kindLabel, cloneBadge].filter(Boolean).join(' · ');
  const headlineText = showTitle ? approval.title! : showToolName ? approval.toolName! : kindLabel;
  const subToolText = showTitle && showToolName ? approval.toolName : '';

  return (
    <div className="q-card apr-card fresh" role="region" aria-label={isWorkspaceAuth ? kindLabel : t('approvalTitle')} data-tier="L4">
      <div className="q-eyebrow">
        <span className="q-eyebrow-dot" aria-hidden="true" />
        <span className="q-eyebrow-txt" title={eyebrowText}>{eyebrowText}</span>
      </div>

      <div className="apr-head">
        <div className="q-title">{headlineText}</div>
        {subToolText && <div className="apr-tool mono">{subToolText}</div>}
      </div>

      {wsDetails && (wsDetails.deviceName || wsDetails.path || wsDetails.taskTitle || wsDetails.taskSummary) && (
        <div className="apr-ws-box">
          {wsDetails.deviceName && (
            <div className="apr-ws-row">
              <span className="apr-ws-lbl">{t('approvalWorkspaceDeviceLabel')}</span>
              <span className="apr-ws-val">{wsDetails.deviceName}</span>
            </div>
          )}
          {wsDetails.path && (
            <div className="apr-ws-row">
              <span className="apr-ws-lbl">{t('approvalWorkspacePathLabel')}</span>
              <code className="apr-ws-path mono">{wsDetails.path}</code>
            </div>
          )}
          {(wsDetails.taskTitle || wsDetails.taskSummary) && (
            <div className="apr-ws-row">
              <span className="apr-ws-lbl">{t('approvalWorkspaceTaskLabel')}</span>
              <div className="apr-ws-task">
                {wsDetails.taskTitle && <div className="apr-ws-task-title">{wsDetails.taskTitle}</div>}
                {wsDetails.taskSummary && <div className="apr-ws-task-summary">{wsDetails.taskSummary}</div>}
              </div>
            </div>
          )}
        </div>
      )}

      {showSummary && <pre className="apr-summary mono">{approval.summary}</pre>}

      {hasRawInput && !isWorkspaceAuth && (
        <details className="apr-raw">
          <summary>{t('approvalParams')}</summary>
          <pre className="mono">{formatApprovalRawInput(approval.rawInput)}</pre>
        </details>
      )}

      <input
        type="text"
        className="q-input apr-reason"
        aria-label={t('approvalReasonPh')}
        disabled={submitting}
        placeholder={t('approvalReasonPh')}
        value={reason}
        onChange={(e) => setReason(e.target.value)}
      />

      {err && <div className="msg-err">{err}</div>}

      <div className="q-acts apr-acts">
        <PebbleButton
          disabled={submitting}
          onClick={() => void submit('reject', actions.rejectOpt?.id, reason.trim() || undefined)}
        >
          {actions.rejectLabel}
        </PebbleButton>
        {actions.showAllowAlways && (
          <PebbleButton
            disabled={submitting}
            onClick={() => void submit('allow_always', actions.allowAlwaysOpt?.id)}
          >
            {actions.allowAlwaysLabel}
          </PebbleButton>
        )}
        <PebbleButton
          variant="primary"
          disabled={submitting}
          onClick={() => void submit('allow_once', actions.allowOnceOpt?.id)}
        >
          {actions.allowOnceLabel}
        </PebbleButton>
      </div>
    </div>
  );
};

export const ApprovalCard = React.memo(ApprovalCardInner);
