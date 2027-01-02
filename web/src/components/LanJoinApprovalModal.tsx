import '../styles/features/onboarding.css';
import React, { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { LANJoinRequestView, ResolvedLang } from '../types';
import { APIError } from '../lib/api';
import { respondMeshJoinRequest } from '../lib/apiMesh';
import {
  OWNER_AUTH_CLIENT_TIMEOUT_MS,
  formatOwnerAuthError,
  isOwnerAuthInvalidPinError,
  isOwnerAuthLockedError,
  isOwnerAuthPinRequiredError,
  isRemoteWebContext,
  withOwnerAuthTimeout,
} from '../lib/ownerAuth';
import { translate } from '../lib/i18n';
import { createBrowserTimerLifecycleEnv, startDeadlineCountdown } from '../lib/timerLifecycleCore';
import { PebbleButton, PebblePill } from './PebblePrimitives';

const FALLBACK_JOIN_REQUEST_TTL_MS = 90_000;

interface LanJoinApprovalModalProps {
  request: LANJoinRequestView | null;
  clientSameHost?: boolean;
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
    if (
      e.code === 'join_request_not_found' ||
      e.code === 'join_request_expired' ||
      e.code === 'join_request_already_resolved'
    ) {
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

export const LanJoinApprovalModal: React.FC<LanJoinApprovalModalProps> = ({
  request,
  clientSameHost,
  lang,
  onResolved,
  onToast,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [busyAction, setBusyAction] = useState<'approve' | 'reject' | null>(null);
  const [expired, setExpired] = useState(false);
  const [err, setErr] = useState('');
  const [pinRequired, setPinRequired] = useState(false);
  const [pinLocked, setPinLocked] = useState(false);
  const [pin, setPin] = useState('');
  const [remainingSeconds, setRemainingSeconds] = useState(90);

  const activeReqIdRef = useRef<string | null>(null);
  const expiredRef = useRef(false);
  const inFlightAbortRef = useRef<AbortController | null>(null);
  const pinInputRef = useRef<HTMLInputElement | null>(null);

  const isRemoteWeb = isRemoteWebContext(clientSameHost);
  const busy = busyAction !== null;

  useEffect(() => {
    inFlightAbortRef.current?.abort();
    inFlightAbortRef.current = null;
    activeReqIdRef.current = request?.id ?? null;
    expiredRef.current = false;
    setBusyAction(null);
    setExpired(false);
    setErr('');
    setPinRequired(false);
    setPinLocked(false);
    setPin('');
  }, [request?.id]);

  useEffect(() => {
    return () => {
      inFlightAbortRef.current?.abort();
      inFlightAbortRef.current = null;
    };
  }, []);

  useEffect(() => {
    if (!request) return;
    const deadlineMs = resolveDeadlineMs(request);
    return startDeadlineCountdown({
      deadlineMs,
      intervalMs: 1000,
      env: createBrowserTimerLifecycleEnv(),
      onRemaining: (rem) => {
        setRemainingSeconds(rem);
      },
      onExpire: () => {
        if (expiredRef.current) return;
        expiredRef.current = true;
        // Abort any stalled in-flight approval so an expired request is never
        // trapped in a pending loading state and can always be closed cleanly.
        if (inFlightAbortRef.current) {
          inFlightAbortRef.current.abort();
          inFlightAbortRef.current = null;
        }
        setBusyAction(null);
        setExpired(true);
        setPinRequired(false);
        setPin('');
        setErr(translate(lang, 'lanApproveExpired'));
      },
    });
  }, [request?.id, request?.expiresAt, request?.createdAt, lang]);

  useEffect(() => {
    if (!request || !expired) return;
    const reqId = request.id;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        onResolved(reqId);
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [request, expired, onResolved]);

  useEffect(() => {
    if (!pinRequired || expired) return;
    const timer = window.setTimeout(() => pinInputRef.current?.focus(), 20);
    return () => window.clearTimeout(timer);
  }, [pinRequired, expired]);

  if (!request || typeof document === 'undefined') return null;

  const reqId = request.id;
  const isInvite = request.source === 'invite';
  const isPull = request.direction === 'pull';
  const targetMesh = (request.targetMeshName || '').trim() || 'Pebble';
  const roleLabel = request.role === 'client_only' ? t('meshRoleClientOnly') : t('meshRolePeer');
  const sourceLabel = isInvite ? t('lanApproveSourceInvite') : t('lanApproveSourceLan');
  const platformLabel = formatPlatform(request.os, request.arch);
  const descText = isPull
    ? t('lanApprovePullDesc', { name: request.name, mesh: targetMesh })
    : t(isInvite ? 'lanApproveInviteDesc' : 'lanApproveDesc', { name: request.name, role: roleLabel });

  const handleCloseExpired = () => {
    inFlightAbortRef.current?.abort();
    inFlightAbortRef.current = null;
    setBusyAction(null);
    onResolved(reqId);
  };

  const handleCancelInFlight = () => {
    if (!inFlightAbortRef.current) return;
    inFlightAbortRef.current.abort();
    inFlightAbortRef.current = null;
    setBusyAction(null);
    if (!expiredRef.current) {
      setErr(t('ownerAuthCancelled'));
    }
  };

  const act = async (action: 'approve' | 'reject', ownerPin?: string) => {
    if (busyAction !== null || expiredRef.current) return;
    if (action === 'approve' && pinRequired && !(ownerPin ?? pin).trim()) return;

    const ac = new AbortController();
    inFlightAbortRef.current = ac;
    setBusyAction(action);
    setErr('');

    try {
      await withOwnerAuthTimeout(
        (signal) =>
          respondMeshJoinRequest(reqId, action, {
            ownerPin: action === 'approve' ? (ownerPin ?? (pinRequired ? pin : undefined)) : undefined,
            signal,
          }),
        { timeoutMs: OWNER_AUTH_CLIENT_TIMEOUT_MS, signal: ac.signal },
      );
      if (activeReqIdRef.current !== reqId) return;
      onResolved(reqId);
      onToast(
        action === 'approve'
          ? (isPull ? t('lanApprovePullDone', { mesh: targetMesh }) : t('lanApproveDone', { name: request.name }))
          : t('lanRejectDone', { name: request.name }),
      );
    } catch (e) {
      if (activeReqIdRef.current !== reqId) return;
      if (expiredRef.current) {
        setErr(t('lanApproveExpired'));
        return;
      }
      if (isStaleJoinRequestError(e)) {
        expiredRef.current = true;
        setExpired(true);
        setPinRequired(false);
        setPin('');
        setErr(t('lanApproveExpired'));
        onResolved(reqId);
        onToast(t('lanApproveExpired'));
        return;
      }
      if (action === 'approve' && isOwnerAuthPinRequiredError(e)) {
        setPinRequired(true);
        setPinLocked(false);
        setPin('');
        setErr(t('ownerAuthPinRequiredHint'));
        return;
      }
      if (action === 'approve' && isOwnerAuthInvalidPinError(e)) {
        setPinRequired(true);
        setPin('');
        setErr(formatOwnerAuthError(e, t, { isRemoteWeb }));
        window.setTimeout(() => pinInputRef.current?.focus(), 0);
        return;
      }
      if (action === 'approve' && isOwnerAuthLockedError(e)) {
        setPinLocked(true);
        setPin('');
        setErr(formatOwnerAuthError(e, t, { isRemoteWeb }));
        return;
      }
      const msg = formatOwnerAuthError(e, t, { isRemoteWeb });
      if (msg) setErr(msg);
    } finally {
      if (inFlightAbortRef.current === ac) {
        inFlightAbortRef.current = null;
      }
      if (activeReqIdRef.current === reqId) {
        setBusyAction(null);
      }
    }
  };

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (expired) {
      handleCloseExpired();
      return;
    }
    if (pinLocked) return;
    void act('approve', pinRequired ? pin : undefined);
  };

  const approveDisabled = busy || expired || pinLocked || (pinRequired && !pin.trim());
  const approveLabel =
    busyAction === 'approve'
      ? t('ownerAuthVerifying')
      : pinRequired
        ? t('ownerAuthPinSubmit')
        : t(isPull ? 'lanApprovePullAllow' : 'lanApproveAllow');

  return createPortal(
    <div
      id="lanJoinApproveDlg"
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby="lanJoinApproveTitle"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && expired) {
          handleCloseExpired();
        }
      }}
    >
      <form className="dlg" onSubmit={handleSubmit}>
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
            {expired ? (
              <span className="lan-sas-expiry is-urgent">{t('lanApproveExpired')}</span>
            ) : (
              remainingSeconds > 0 && (
                <span className={remainingSeconds <= 15 ? 'lan-sas-expiry is-urgent' : 'lan-sas-expiry'}>
                  {t('lanApproveExpiresIn', { time: formatCountdown(remainingSeconds) })}
                </span>
              )
            )}
          </div>
          {!expired && (
            <p className="lan-auth-note">
              {isRemoteWeb ? t('lanApproveOwnerAuthRemoteHint') : t('lanApproveOwnerAuthHint')}
            </p>
          )}
          {pinRequired && !expired && (
            <div className="fld">
              <label htmlFor="lanJoinOwnerPin">{t('ownerAuthPinLabel')}</label>
              <input
                ref={pinInputRef}
                id="lanJoinOwnerPin"
                className="mono"
                type="password"
                inputMode="numeric"
                autoComplete="one-time-code"
                placeholder={t('ownerAuthPinPlaceholder')}
                value={pin}
                disabled={busy || pinLocked}
                required
                onChange={(e) => {
                  setPin(e.target.value);
                  if (err) setErr('');
                }}
              />
            </div>
          )}
          {err && <div className="msg-err" role="alert">{err}</div>}
        </div>
        <div className="dlg-f">
          {expired ? (
            <PebbleButton type="button" variant="primary" onClick={handleCloseExpired}>
              {t('close')}
            </PebbleButton>
          ) : (
            <>
              {busyAction === 'approve' ? (
                <PebbleButton type="button" onClick={handleCancelInFlight}>
                  {t('cancel')}
                </PebbleButton>
              ) : (
                <PebbleButton type="button" disabled={busy} onClick={() => void act('reject')}>
                  {t('lanApproveReject')}
                </PebbleButton>
              )}
              <PebbleButton type="submit" variant="primary" disabled={approveDisabled}>
                {approveLabel}
              </PebbleButton>
            </>
          )}
        </div>
      </form>
    </div>,
    document.body,
  );
};
