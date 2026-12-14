import React, { useCallback, useState } from 'react';
import type { MeshInviteRecord, ResolvedLang } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';

interface MeshInviteCardProps {
  lang: ResolvedLang;
  onToast: (msg: string) => void;
}

export const MeshInviteCard: React.FC<MeshInviteCardProps> = ({ lang, onToast }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [invite, setInvite] = useState<MeshInviteRecord | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [qrBust, setQrBust] = useState(() => Date.now());

  const createInvite = useCallback(async () => {
    setBusy(true);
    setErr('');
    try {
      const inv = await api<MeshInviteRecord>('/api/mesh/invites', {
        method: 'POST',
        body: { ttlSeconds: 600, maxUses: 3 },
      });
      setInvite(inv);
      setQrBust(Date.now());
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      setBusy(false);
    }
  }, []);

  const copyInvite = useCallback(async () => {
    if (!invite?.uri) return;
    try {
      await navigator.clipboard.writeText(invite.uri);
      onToast(t('meshInviteCopied'));
    } catch {
      onToast(t('copyFailed'));
    }
  }, [invite, onToast, t]);

  return (
    <section className="set-card" id="meshInviteCard">
      <div className="set-card-hd">
        <h2>{t('meshInviteTitle')}</h2>
        <button
          type="button"
          className="mp go"
          disabled={busy}
          onClick={() => void createInvite()}
        >
          {invite ? t('meshInviteRefresh') : t('meshInviteGenerate')}
        </button>
      </div>
      <p className="set-card-desc">{t('meshInviteSub')}</p>
      {err && <div className="msg-err">{err}</div>}
      {invite && (
        <>
          <img
            id="meshInviteQR"
            alt={t('meshInviteTitle')}
            src={`${invite.qrUrl}?t=${qrBust}`}
            className="qr-box"
          />
          <div className="pair-sec">
            <div className="pair-link-hd">
              <span className="pair-link-title">{t('meshInviteTitle')}</span>
              <span className="mp ok">{t('meshInviteExpires')}</span>
            </div>
            <div className="pair-link-text">{invite.uri}</div>
            <div className="row-end">
              <button type="button" className="mp go" onClick={() => void copyInvite()}>
                {t('meshInviteCopy')}
              </button>
            </div>
            <div className="pair-link-text">{t('meshInviteCliHint', { uri: invite.uri })}</div>
          </div>
        </>
      )}
    </section>
  );
};
