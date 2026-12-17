import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import type { LANJoinRequestView, ResolvedLang } from '../types';
import { APIError, api } from '../lib/api';
import { translate } from '../lib/i18n';

interface LanJoinApprovalModalProps {
  request: LANJoinRequestView | null;
  lang: ResolvedLang;
  onResolved: (id: string) => void;
  onToast: (msg: string) => void;
}

function formatSasCode(raw?: string): string {
  const digits = (raw || '').replace(/\s+/g, '');
  if (digits.length === 6) return `${digits.slice(0, 3)} ${digits.slice(3)}`;
  return raw || '';
}

function formatPlatform(os?: string, arch?: string): string {
  const cleanOS = (os || '').trim().toLowerCase();
  const osLabel =
    cleanOS === 'ios' ? 'iOS'
      : cleanOS === 'darwin' || cleanOS === 'macos' ? 'macOS'
      : cleanOS === 'android' ? 'Android'
      : cleanOS === 'windows' ? 'Windows'
      : cleanOS === 'linux' ? 'Linux'
      : (os || '').trim();
  const cleanArch = (arch || '').trim();
  if (osLabel && cleanArch) return `${osLabel} · ${cleanArch}`;
  return osLabel || cleanArch;
}

export const LanJoinApprovalModal: React.FC<LanJoinApprovalModalProps> = ({ request, lang, onResolved, onToast }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  useEffect(() => {
    setErr('');
    setBusy(false);
  }, [request?.id]);

  if (!request || typeof document === 'undefined') return null;

  const isInvite = request.source === 'invite';
  const isPull = request.direction === 'pull';
  const targetMesh = (request.targetMeshName || '').trim() || 'Pebble';
  const roleLabel = request.role === 'client_only' ? t('meshRoleClientOnly') : t('meshRolePeer');
  const sourceLabel = isInvite ? t('lanApproveSourceInvite') : t('lanApproveSourceLan');
  const platformLabel = formatPlatform(request.os, request.arch);
  const descText = isPull
    ? t('lanApprovePullDesc', { name: request.name, mesh: targetMesh })
    : t(isInvite ? 'lanApproveInviteDesc' : 'lanApproveDesc', { name: request.name, role: roleLabel });

  const mapApproveError = (e: unknown): string => {
    if (e instanceof APIError) {
      if (e.code === 'owner_auth_cancelled') return t('ownerAuthCancelled');
      if (e.code === 'owner_auth_failed') return t('ownerAuthFailed');
      if (e.code === 'owner_auth_unavailable') return t('ownerAuthUnavailable');
    }
    if (e instanceof Error && e.message !== 'unauthorized') {
      return e.message;
    }
    return '';
  };

  const act = async (action: 'approve' | 'reject') => {
    if (busy) return;
    setBusy(true);
    setErr('');
    try {
      await api(`/api/mesh/join-requests/${encodeURIComponent(request.id)}/${action}`, { method: 'POST' });
      onResolved(request.id);
      onToast(
        action === 'approve'
          ? (isPull ? t('lanApprovePullDone', { mesh: targetMesh }) : t('lanApproveDone', { name: request.name }))
          : t('lanRejectDone', { name: request.name }),
      );
    } catch (e) {
      const msg = mapApproveError(e);
      if (msg) setErr(msg);
    } finally {
      setBusy(false);
    }
  };

  return createPortal(
    <div id="lanJoinApproveDlg" className="dlg-wrap open" role="dialog" aria-modal="true" aria-labelledby="lanJoinApproveTitle">
      <div className="dlg">
        <div className="dlg-h dlg-h-col">
          <h3 id="lanJoinApproveTitle">{t(isPull ? 'lanApprovePullTitle' : 'lanApproveTitle')}</h3>
          <p>{descText}</p>
        </div>
        <div className="dlg-b">
          <div className="lan-approve-meta">
            <span className="lan-approve-pill">{sourceLabel}</span>
            {platformLabel && <span className="lan-approve-pill">{platformLabel}</span>}
            <span className="lan-approve-pill">{roleLabel}</span>
          </div>
          <div className="lan-sas-box">
            <span className="lan-sas-label">{t('lanJoinCodeLabel')}</span>
            <strong className="lan-sas-code">{formatSasCode(request.sasCode)}</strong>
          </div>
          <p className="lan-auth-note">{t('lanApproveOwnerAuthHint')}</p>
          {err && <div className="msg-err" role="alert">{err}</div>}
        </div>
        <div className="dlg-f">
          <button type="button" className="btn" disabled={busy} onClick={() => void act('reject')}>
            {t('lanApproveReject')}
          </button>
          <button type="button" className="btn go" disabled={busy} onClick={() => void act('approve')}>
            {t(isPull ? 'lanApprovePullAllow' : 'lanApproveAllow')}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
};
