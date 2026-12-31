import React, { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { ResolvedLang } from '../types';
import { APIError } from '../lib/api';
import {
  ERR_CODE_OWNER_AUTH_CANCELLED,
  formatOwnerAuthError,
  isOwnerAuthInvalidPinError,
  isOwnerAuthLockedError,
  setOwnerPinPromptHandler,
  type OwnerAuthPinModalRequest,
} from '../lib/ownerAuth';
import { translate } from '../lib/i18n';

interface ActivePinPrompt {
  req: OwnerAuthPinModalRequest<unknown>;
  resolve: (value: unknown) => void;
  reject: (reason?: unknown) => void;
}

interface OwnerAuthPinModalProps {
  lang: ResolvedLang;
}

export const OwnerAuthPinModal: React.FC<OwnerAuthPinModalProps> = ({ lang }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [active, setActive] = useState<ActivePinPrompt | null>(null);
  const [pin, setPin] = useState('');
  const [busy, setBusy] = useState(false);
  const [locked, setLocked] = useState(false);
  const [err, setErr] = useState('');

  const activeRef = useRef<ActivePinPrompt | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const lockedErrRef = useRef<unknown>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);

  activeRef.current = active;

  const cancelCurrent = useCallback((notifyReject: boolean) => {
    abortRef.current?.abort();
    abortRef.current = null;
    const cur = activeRef.current;
    const lockedErr = lockedErrRef.current;
    activeRef.current = null;
    lockedErrRef.current = null;
    setActive(null);
    setPin('');
    setBusy(false);
    setLocked(false);
    setErr('');
    if (notifyReject && cur) {
      cur.reject(lockedErr ?? new APIError('owner authentication cancelled', 403, ERR_CODE_OWNER_AUTH_CANCELLED));
    }
  }, []);

  useEffect(() => {
    setOwnerPinPromptHandler(<T,>(req: OwnerAuthPinModalRequest<T>) => {
      if (activeRef.current) {
        cancelCurrent(true);
      }
      return new Promise<T>((resolve, reject) => {
        setPin('');
        setBusy(false);
        setLocked(false);
        setErr('');
        setActive({
          req: req as OwnerAuthPinModalRequest<unknown>,
          resolve: resolve as (v: unknown) => void,
          reject,
        });
      });
    });
    return () => {
      setOwnerPinPromptHandler(null);
      if (activeRef.current) {
        cancelCurrent(true);
      }
    };
  }, [cancelCurrent]);

  useEffect(() => {
    if (!active) return;
    const focusTimer = window.setTimeout(() => {
      inputRef.current?.focus();
    }, 20);
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        cancelCurrent(true);
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      window.clearTimeout(focusTimer);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [active, cancelCurrent]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const cur = activeRef.current;
    const cleanPin = pin.trim();
    if (!cur || busy || locked || !cleanPin) return;

    const ac = new AbortController();
    abortRef.current = ac;
    setBusy(true);
    setErr('');

    try {
      const result = await cur.req.onSubmitPin(cleanPin, ac.signal);
      if (activeRef.current !== cur) return;
      abortRef.current = null;
      activeRef.current = null;
      setActive(null);
      setPin('');
      setBusy(false);
      setLocked(false);
      setErr('');
      cur.resolve(result);
    } catch (submitErr) {
      if (activeRef.current !== cur) return;
      abortRef.current = null;
      setBusy(false);
      if (isOwnerAuthInvalidPinError(submitErr)) {
        setPin('');
        setErr(formatOwnerAuthError(submitErr, t, { isRemoteWeb: cur.req.isRemoteWeb }));
        window.setTimeout(() => inputRef.current?.focus(), 0);
        return;
      }
      if (isOwnerAuthLockedError(submitErr)) {
        lockedErrRef.current = submitErr;
        setPin('');
        setLocked(true);
        setErr(formatOwnerAuthError(submitErr, t, { isRemoteWeb: cur.req.isRemoteWeb }));
        return;
      }
      // Non-PIN-retryable error: close modal and let caller handle / display it.
      activeRef.current = null;
      setActive(null);
      setPin('');
      setLocked(false);
      setErr('');
      cur.reject(submitErr);
    }
  };

  if (!active || typeof document === 'undefined') return null;

  const title = active.req.title || t('ownerAuthPinDialogTitle');
  const desc =
    active.req.description ||
    (active.req.isRemoteWeb ? t('ownerAuthPinDialogRemoteDesc') : t('ownerAuthPinDialogDesc'));

  return createPortal(
    <div
      id="ownerAuthPinDlg"
      className="dlg-wrap open owner-auth-pin-dlg-wrap"
      role="dialog"
      aria-modal="true"
      aria-labelledby="ownerAuthPinTitle"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) cancelCurrent(true);
      }}
    >
      <form className="dlg sm" onSubmit={(e) => void handleSubmit(e)}>
        <div className="dlg-h dlg-h-col">
          <h3 id="ownerAuthPinTitle">{title}</h3>
          <p>{desc}</p>
        </div>
        <div className="dlg-b">
          <div className="fld">
            <label htmlFor="ownerAuthPinInput">{t('ownerAuthPinLabel')}</label>
            <input
              ref={inputRef}
              id="ownerAuthPinInput"
              className="mono"
              type="password"
              inputMode="numeric"
              autoComplete="one-time-code"
              placeholder={t('ownerAuthPinPlaceholder')}
              value={pin}
              disabled={busy || locked}
              required
              onChange={(e) => {
                setPin(e.target.value);
                if (err) setErr('');
              }}
            />
          </div>
          {err ? (
            <div id="ownerAuthPinErr" className="msg-err" role="alert">
              {err}
            </div>
          ) : null}
        </div>
        <div className="dlg-f">
          <button
            type="button"
            id="ownerAuthPinCancel"
            className="btn"
            onClick={() => cancelCurrent(true)}
          >
            {locked ? t('close') : t('cancel')}
          </button>
          {!locked ? (
            <button
              type="submit"
              id="ownerAuthPinSubmit"
              className="btn go"
              disabled={busy || !pin.trim()}
            >
              {busy ? t('ownerAuthVerifying') : t('ownerAuthPinSubmit')}
            </button>
          ) : null}
        </div>
      </form>
    </div>,
    document.body,
  );
};
