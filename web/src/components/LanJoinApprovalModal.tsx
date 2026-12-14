import React, { useState } from 'react';
import { createPortal } from 'react-dom';
import type { LANJoinRequestView, ResolvedLang } from '../types';
import { api } from '../lib/api';
import { translate } from '../lib/i18n';

interface LanJoinApprovalModalProps {
  request: LANJoinRequestView | null;
  lang: ResolvedLang;
  onResolved: (id: string) => void;
  onToast: (msg: string) => void;
}

export const LanJoinApprovalModal: React.FC<LanJoinApprovalModalProps> = ({
  request,
  lang,
  onResolved,
  onToast,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  if (!request || typeof document === 'undefined') return null;

  const roleLabel =
    request.role === 'client_only' ? t('meshRoleClientOnly') : t('meshRolePeer');

  const act = async (action: 'approve' | 'reject') => {
    if (busy) return;
    setBusy(true);
    setErr('');
    try {
      await api(`/api/mesh/join-requests/${encodeURIComponent(request.id)}/${action}`, {
        method: 'POST',
      });
      onResolved(request.id);
      onToast(
        action === 'approve'
          ? t('lanApproveDone', { name: request.name })
          : t('lanRejectDone', { name: request.name })
      );
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      setBusy(false);
    }
  };

  return createPortal(
    <div
      id="lanJoinApproveDlg"
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby="lanJoinApproveTitle"
    >
      <div className="dlg">
        <div className="dlg-h dlg-h-col">
          <h3 id="lanJoinApproveTitle">{t('lanApproveTitle')}</h3>
          <p>{t('lanApproveDesc', { name: request.name, role: roleLabel })}</p>
        </div>
        <div className="dlg-b">
          <div className="lan-sas-box">
            <span className="lan-sas-label">{t('lanJoinCodeLabel')}</span>
            <strong className="lan-sas-code">{request.sasCode}</strong>
          </div>
          {err && <div className="msg-err">{err}</div>}
        </div>
        <div className="dlg-f">
          <button
            type="button"
            className="btn"
            disabled={busy}
            onClick={() => void act('reject')}
          >
            {t('lanApproveReject')}
          </button>
          <button
            type="button"
            className="btn go"
            disabled={busy}
            onClick={() => void act('approve')}
          >
            {t('lanApproveAllow')}
          </button>
        </div>
      </div>
    </div>,
    document.body
  );
};
