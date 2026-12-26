import '../styles/features/onboarding.css';
import React, { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { LANJoinRequestView, ResolvedLang } from '../types';
import { APIError, api } from '../lib/api';
import { translate } from '../lib/i18n';
import { PebbleButton, PebblePill } from './PebblePrimitives';

const FALLBACK_JOIN_REQUEST_TTL_MS = 90_000;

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

function formatCountdown(seconds: number): string {
  const clamped = Math.max(0, seconds);
  if (clamped >= 60) {
    const mins = Math.floor(clamped / 60);
    const secs = clamped % 60;
    return `${mins}:${String(secs).padStart(2, '0')}`;
  }
  return `${clamped}s`;
}

function resolveDeadlineMs(request: LANJoinRequestView): number {
  const exp = request.expiresAt ? Date.parse(request.expiresAt) : Number.NaN;
  if (!Number.isNaN(exp)) return exp;
  const created = request.createdAt ? Date.parse(request.createdAt) : Number.NaN;
  if (!Number.isNaN(created)) return created + FALLBACK_JOIN_REQUEST_TTL_MS;
  return Date.now() + FALLBACK_JOIN_REQUEST_TTL_MS;
}

function isStaleJoinRequestError(e: unknown): boolean {
  if (e instanceof APIError) {
    if (e.code === 'join_request_not_found' || e.code === 'join_request_expired' || e.code === 'join_request_already_resolved') {
      return true;
    }
    if (e.status === 404) return true;
    if (e.status === 409) return !e.code;
  }
  if (e instanceof Error) {
    const lower = e.message.toLowerCase();
    if (lower.includes('join request not found') || lower.includes('join request already')) return true;
  }
  return false;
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
  const [remainingSeconds, setRemainingSeconds] = useState(90);
  const busyRef = useRef(false);
  busyRef.current = busy;

  useEffect(() => {
    setErr('');
    setBusy(false);
  }, [request?.id]);

  useEffect(() => {
    if (!request) return;
    const reqId = request.id;
    const deadlineMs = resolveDeadlineMs(request);
    let expiredFired = false;
    const tick = () => {
      const rem = Math.max(0, Math.ceil((deadlineMs - Date.now()) / 1000));
      setRemainingSeconds(rem);
      if (rem <= 0 && !busyRef.current && !expiredFired) {
        expiredFired = true;
        onResolved(reqId);
        onToast(translate(lang, 'lanApproveExpired'));
      }
    };
    tick();
    const timer = window.setInterval(tick, 1000);
    return () => window.clearInterval(timer);
  }, [request?.id, request?.expiresAt, request?.createdAt, lang, onResolved, onToast]);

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
      if (isStaleJoinRequestError(e)) {
        onResolved(request.id);
        onToast(t('lanApproveExpired'));
        return;
      }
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
            <PebblePill>{sourceLabel}</PebblePill>
            {platformLabel && <PebblePill>{platformLabel}</PebblePill>}
            <PebblePill>{roleLabel}</PebblePill>
          </div>
          <div className="lan-sas-box">
            <span className="lan-sas-label">{t('lanJoinCodeLabel')}</span>
            <strong className="lan-sas-code">{formatSasCode(request.sasCode)}</strong>
            {remainingSeconds > 0 && (
              <span className={remainingSeconds <= 15 ? 'lan-sas-expiry is-urgent' : 'lan-sas-expiry'}>
                {t('lanApproveExpiresIn', { time: formatCountdown(remainingSeconds) })}
              </span>
            )}
          </div>
          <p className="lan-auth-note">{t('lanApproveOwnerAuthHint')}</p>
          {err && <div className="msg-err" role="alert">{err}</div>}
        </div>
        <div className="dlg-f">
          <PebbleButton disabled={busy} onClick={() => void act('reject')}>
            {t('lanApproveReject')}
          </PebbleButton>
          <PebbleButton variant="primary" disabled={busy} onClick={() => void act('approve')}>
            {t(isPull ? 'lanApprovePullAllow' : 'lanApproveAllow')}
          </PebbleButton>
        </div>
      </div>
    </div>,
    document.body,
  );
};
