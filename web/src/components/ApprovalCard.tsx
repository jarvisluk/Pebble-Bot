import '../styles/features/unbox.css';
import '../styles/features/tasks.css';
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { PendingApproval, ResolvedLang } from '../types';
import { translate } from '../lib/i18n';
import { formatCloneAttributionLabel } from '../lib/tasks';
import { startApprovalExpiryClock } from '../lib/approvalExpiryCore';
import {
  extractUpdateApprovalDetails,
  extractWorkspaceAuthDetails,
  formatApprovalExpiry,
  formatApprovalRawInput,
  hasApprovalRawInput,
  isHighRiskApproval,
  isUpdateApproval,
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
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [reason, setReason] = useState('');
  const [showNote, setShowNote] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [err, setErr] = useState('');
  const [nowMs, setNowMs] = useState(() => Date.now());
  const noteInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    setReason('');
    setShowNote(false);
    setSubmitting(false);
    setErr('');
  }, [approval.id]);

  useEffect(() => {
    if (!approval.expiresAt || typeof window === 'undefined') return;
    return startApprovalExpiryClock({
      expiresAt: approval.expiresAt,
      env: {
        now: () => Date.now(),
        isHidden: () => (typeof document !== 'undefined' ? Boolean(document.hidden) : false),
        setInterval: (cb, ms) => window.setInterval(cb, ms),
        clearInterval: (id) => window.clearInterval(id as number),
        addVisibilityListener: (cb) => {
          if (typeof document !== 'undefined') {
            document.addEventListener('visibilitychange', cb);
          }
        },
        removeVisibilityListener: (cb) => {
          if (typeof document !== 'undefined') {
            document.removeEventListener('visibilitychange', cb);
          }
        },
      },
      onTick: (ts) => setNowMs(ts),
    });
  }, [approval.expiresAt]);

  const isUpdate = isUpdateApproval(approval);
  const isWorkspaceAuth = approval.kind === 'workspace_auth';
  const isHighRisk = isHighRiskApproval(approval);
  const kindKey = `permKind_${approval.kind || 'other'}`;
  const kindLabel = isWorkspaceAuth
    ? t('permKind_workspace_auth')
    : translate(lang, kindKey) === kindKey
      ? approval.kind || 'tool'
      : translate(lang, kindKey);

  const actions = useMemo(() => resolveApprovalActions(approval, t), [approval, t]);
  const wsDetails = useMemo(() => extractWorkspaceAuthDetails(approval), [approval]);
  const updateDetails = useMemo(() => extractUpdateApprovalDetails(approval), [approval]);
  const expiry = formatApprovalExpiry(approval.expiresAt, nowMs, t);
  const isExpired = Boolean(expiry?.expired);
  const hasRawInput = useMemo(() => hasApprovalRawInput(approval.rawInput), [approval.rawInput]);
  const rawPretty = useMemo(
    () => (hasRawInput ? formatApprovalRawInput(approval.rawInput) : ''),
    [hasRawInput, approval.rawInput],
  );
  const showGenericSummary = Boolean(
    !isUpdate &&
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
    if (submitting || isExpired) return;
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
  const headlineText = isUpdate
    ? t('approvalUpdateTitle')
    : approval.title && approval.title !== approval.toolName && approval.title !== kindLabel
      ? approval.title
      : isWorkspaceAuth
        ? kindLabel
        : t('approvalTitle');

  const updateSourceLabel = updateDetails
    ? updateDetails.source === 'local'
      ? t('approvalUpdateSourceLocal')
      : updateDetails.source === 'peer'
        ? t('approvalUpdateSourcePeer')
        : t('approvalUpdateSourceRelease')
    : '';

  const showGenericDetails = !isUpdate && !isWorkspaceAuth && (hasRawInput || Boolean(approval.toolName));

  const toggleNote = () => {
    setShowNote((prev) => {
      const next = !prev;
      if (next && typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
        window.requestAnimationFrame(() => noteInputRef.current?.focus());
      }
      return next;
    });
  };

  return (
    <div
      className={`q-card apr-card fresh${isHighRisk ? ' is-high-risk' : ''}`}
      role="region"
      aria-label={isUpdate ? t('approvalUpdateTitle') : isWorkspaceAuth ? kindLabel : t('approvalTitle')}
      data-tier="L4"
      data-risk={isHighRisk ? 'high' : 'normal'}
    >
      <div className="apr-eyebrow-row">
        <div className={`q-eyebrow${isHighRisk ? ' high-risk' : ''}`}>
          <span className="q-eyebrow-dot" aria-hidden="true" />
          <span className="q-eyebrow-txt" title={eyebrowText}>{eyebrowText}</span>
        </div>
        {expiry && (
          <span className={`apr-expiry${isExpired ? ' expired' : ''}`}>
            {expiry.text}
          </span>
        )}
      </div>

      <div className="apr-head">
        <div className="q-title">{headlineText}</div>
      </div>

      {isUpdate && updateDetails && (
        <div className="apr-kv-grid" data-testid="approval.update.summary">
          <div className="apr-kv-row">
            <span className="apr-kv-lbl">{t('approvalUpdateHostLabel')}</span>
            <span className="apr-kv-val">
              {updateDetails.hostLabel}
              {updateDetails.hostPlatform ? ` (${updateDetails.hostPlatform})` : ''}
            </span>
          </div>
          {updateDetails.versionChange && (
            <div className="apr-kv-row">
              <span className="apr-kv-lbl">{t('approvalUpdateVersionLabel')}</span>
              <span className="apr-kv-val mono">{updateDetails.versionChange}</span>
            </div>
          )}
          <div className="apr-kv-row">
            <span className="apr-kv-lbl">{t('approvalUpdateTimingLabel')}</span>
            <span className="apr-kv-val">{t('approvalUpdateTimingGraceful')}</span>
          </div>
        </div>
      )}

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

      {showGenericSummary && <pre className="apr-summary mono">{approval.summary}</pre>}

      <div className="apr-meta-bar">
        {isUpdate && updateDetails && (
          <details className="apr-raw apr-details" data-testid="approval.update.details">
            <summary>{t('approvalViewDetails')}</summary>
            <div className="apr-details-body">
              <div className="apr-kv-grid compact">
                {updateSourceLabel && (
                  <div className="apr-kv-row">
                    <span className="apr-kv-lbl">{t('approvalUpdateSourceLabel')}</span>
                    <span className="apr-kv-val">
                      {updateSourceLabel}
                      {updateDetails.source !== 'local' && updateDetails.sourceDetail ? ` · ${updateDetails.sourceDetail}` : ''}
                    </span>
                  </div>
                )}
                {updateDetails.localPath && (
                  <div className="apr-kv-row">
                    <span className="apr-kv-lbl">{t('approvalUpdatePathLabel')}</span>
                    <code className="apr-kv-val mono">{updateDetails.localPath}</code>
                  </div>
                )}
                {updateDetails.installPath && (
                  <div className="apr-kv-row">
                    <span className="apr-kv-lbl">{t('approvalUpdateTargetPathLabel')}</span>
                    <code className="apr-kv-val mono">{updateDetails.installPath}</code>
                  </div>
                )}
                {updateDetails.sha256 && (
                  <div className="apr-kv-row">
                    <span className="apr-kv-lbl">{t('approvalUpdateChecksumLabel')}</span>
                    <code className="apr-kv-val mono">{updateDetails.sha256}</code>
                  </div>
                )}
                {updateDetails.requester && (
                  <div className="apr-kv-row">
                    <span className="apr-kv-lbl">{t('approvalUpdateRequesterLabel')}</span>
                    <span className="apr-kv-val">{updateDetails.requester}</span>
                  </div>
                )}
              </div>
              {rawPretty && (
                <div className="apr-raw-block">
                  <div className="apr-raw-lbl">{t('approvalUpdateRawParamsLabel')}</div>
                  <pre className="mono">{rawPretty}</pre>
                </div>
              )}
            </div>
          </details>
        )}

        {showGenericDetails && (
          <details className="apr-raw apr-details" data-testid="approval.generic.details">
            <summary>{t('approvalViewDetails')}</summary>
            <div className="apr-details-body">
              {approval.toolName && (
                <div className="apr-kv-grid compact">
                  <div className="apr-kv-row">
                    <span className="apr-kv-lbl">{t('approvalToolLabel')}</span>
                    <code className="apr-kv-val mono">{approval.toolName}</code>
                  </div>
                </div>
              )}
              {rawPretty && <pre className="mono">{rawPretty}</pre>}
            </div>
          </details>
        )}

        <button
          type="button"
          className="apr-note-toggle"
          aria-expanded={showNote}
          disabled={submitting || isExpired}
          onClick={toggleNote}
        >
          {showNote ? t('approvalHideNote') : t('approvalAddNote')}
        </button>
      </div>

      {showNote && (
        <input
          ref={noteInputRef}
          type="text"
          className="q-input apr-reason"
          aria-label={t('approvalReasonPh')}
          disabled={submitting || isExpired}
          placeholder={t('approvalReasonPh')}
          value={reason}
          onChange={(e) => setReason(e.target.value)}
        />
      )}

      {err && <div className="msg-err">{err}</div>}

      <div className="q-acts apr-acts">
        <PebbleButton
          disabled={submitting || isExpired}
          onClick={() => void submit('reject', actions.rejectOpt?.id, reason.trim() || undefined)}
        >
          {actions.rejectLabel}
        </PebbleButton>
        {actions.isUpdate ? (
          <>
            <PebbleButton
              variant="danger"
              disabled={submitting || isExpired}
              onClick={() => void submit('allow_once', actions.immediateOpt?.id || 'upgrade_immediate')}
            >
              {actions.immediateLabel}
            </PebbleButton>
            <PebbleButton
              variant="primary"
              disabled={submitting || isExpired}
              onClick={() => void submit('allow_once', actions.gracefulOpt?.id || 'upgrade_graceful')}
            >
              {actions.gracefulLabel}
            </PebbleButton>
          </>
        ) : (
          <>
            {actions.showAllowAlways && (
              <PebbleButton
                disabled={submitting || isExpired}
                onClick={() => void submit('allow_always', actions.allowAlwaysOpt?.id)}
              >
                {actions.allowAlwaysLabel}
              </PebbleButton>
            )}
            <PebbleButton
              variant="primary"
              disabled={submitting || isExpired}
              onClick={() => void submit('allow_once', actions.allowOnceOpt?.id)}
            >
              {actions.allowOnceLabel}
            </PebbleButton>
          </>
        )}
      </div>
    </div>
  );
};

export const ApprovalCard = React.memo(ApprovalCardInner);
