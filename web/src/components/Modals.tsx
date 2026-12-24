import React, { useRef, useState } from 'react';
import type { ConfirmOptions, ResolvedLang } from '../types';
import { api } from '../lib/api';
import { translate } from '../lib/i18n';
import { shallowPropsEqual } from '../lib/reactMemo';

interface ConfirmModalProps { options: ConfirmOptions | null; lang: ResolvedLang; onClose: () => void; onToast?: (msg: string) => void; }
const ConfirmModalInner: React.FC<ConfirmModalProps> = ({ options, lang, onClose, onToast }) => {
  const t = (k: string) => translate(lang, k); const [running, setRunning] = useState(false); const lastOptsRef = useRef<ConfirmOptions | null>(null); if (options) lastOptsRef.current = options; const shown = options ?? lastOptsRef.current; const reportError = (err: unknown) => { if (err instanceof Error) { if (err.message !== 'unauthorized') { onToast?.(err.message || t('failed')); } return; } onToast?.(String(err || t('failed'))); };
  return (
    <div id="confirmDlg" className={`dlg-wrap${options ? ' open' : ''}`} role="dialog" aria-modal="true" aria-labelledby="confirmTitle" aria-hidden={!options} onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="dlg sm"><div className="dlg-h"><div><h3 id="confirmTitle">{shown?.title || t('confirmAction')}</h3></div></div><div className="dlg-b"><p id="confirmText">{shown?.text || ''}</p></div><div className="dlg-f"><button type="button" id="confirmCancel" className="btn" onClick={onClose}>{t('cancel')}</button>{shown?.altText && shown?.onAlt && (<button type="button" id="confirmAlt" className={`btn ${shown.altClass ?? ''}`.trim()} disabled={running} onClick={async () => { if (!options?.onAlt) return; const fn = options.onAlt; onClose(); setRunning(true); try { await fn(); } catch (err) { reportError(err); } finally { setRunning(false); } }}>{shown.altText}</button>)}<button type="button" id="confirmOk" className={`btn ${shown?.okClass ?? 'bad'}`} disabled={running} onClick={async () => { if (!options) return; const fn = options.onOk; onClose(); setRunning(true); try { await fn(); } catch (err) { reportError(err); } finally { setRunning(false); } }}>{shown?.okText || t('ok')}</button></div></div>
    </div>
  );
};
export const ConfirmModal = React.memo(ConfirmModalInner, (prev, next) => { if (!prev.options && !next.options) return true; if (Boolean(prev.options) !== Boolean(next.options)) return false; return shallowPropsEqual(prev, next); }); interface LoginModalProps { open: boolean; lang: ResolvedLang; onSuccess: () => Promise<void>; }
const LoginModalInner: React.FC<LoginModalProps> = ({ open, lang, onSuccess }) => {
  const t = (k: string) => translate(lang, k); const [token, setToken] = useState(''); const [err, setErr] = useState(''); const handleSubmit = async (e: React.FormEvent) => { e.preventDefault(); setErr(''); try { await api('/api/login', { method: 'POST', body: { token } }); setToken(''); await onSuccess(); } catch (error) { setErr(error instanceof Error ? error.message : String(error)); } };
  return (<div id="loginDlg" className={`dlg-wrap${open ? ' open' : ''}`} role="dialog" aria-modal="true" aria-labelledby="loginDlgTitle" aria-hidden={!open}><form id="loginForm" className="dlg sm" onSubmit={handleSubmit}><div className="dlg-h"><div><h3 id="loginDlgTitle">{t('tokenRequired')}</h3><p>{t('tokenHint')}</p></div></div><div className="dlg-b"><div className="fld"><input id="loginToken" aria-label={t('tokenRequired')} className="mono" type="password" placeholder="token" autoComplete="current-password" required value={token} onChange={(e) => setToken(e.target.value)} /></div><div id="loginErr" className="msg-err">{err}</div></div><div className="dlg-f"><button type="submit" className="btn go">{t('enter')}</button></div></form></div>);
};
export const LoginModal = React.memo(LoginModalInner, (prev, next) => { if (!prev.open && !next.open) return true; if (prev.open !== next.open) return false; return shallowPropsEqual(prev, next); });
