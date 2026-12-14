import React, { useCallback, useEffect, useRef, useState } from 'react';
import type { MeshInviteRecord } from '../../types';
import { api } from '../../lib/api';
import { DOWNLOAD_LINKS } from '../../lib/downloads';

interface StepPairProps {
  t: (k: string, vars?: Record<string, string | number>) => string;
  busy: boolean;
  onBusyChange: (b: boolean) => void;
  onToast: (msg: string) => void;
  onError: (msg: string) => void;
}

export const StepPair: React.FC<StepPairProps> = ({
  t,
  busy,
  onBusyChange,
  onToast,
  onError,
}) => {
  const [invite, setInvite] = useState<MeshInviteRecord | null>(null);
  const [creating, setCreating] = useState(false);
  const [qrBust, setQrBust] = useState(() => Date.now());
  const mountedRef = useRef(true);

  const createInvite = useCallback(async () => {
    setCreating(true);
    onBusyChange(true);
    onError('');
    try {
      const inv = await api<MeshInviteRecord>('/api/mesh/invites', {
        method: 'POST',
        body: { ttlSeconds: 600, maxUses: 3 },
      });
      if (!mountedRef.current) return;
      setInvite(inv);
      setQrBust(Date.now());
    } catch (e) {
      if (mountedRef.current && e instanceof Error && e.message !== 'unauthorized') {
        onError(e.message);
      }
    } finally {
      if (mountedRef.current) {
        setCreating(false);
        onBusyChange(false);
      }
    }
  }, [onBusyChange, onError]);

  useEffect(() => {
    mountedRef.current = true;
    void createInvite();
    return () => {
      mountedRef.current = false;
    };
  }, [createInvite]);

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
    <div id="ubStep3" className="set-stack">
      <div className="note">
        <div className="row-between row-wrap">
          <div className="unbox-fold-info">
            <strong>{t('meshInviteTitle')}</strong>
            <span className="set-card-desc">{t('meshInviteSub')}</span>
          </div>
          <button
            type="button"
            id="ubInviteRefresh"
            className="mp"
            disabled={busy || creating}
            onClick={() => void createInvite()}
          >
            {invite ? t('meshInviteRefresh') : t('meshInviteGenerate')}
          </button>
        </div>

        {invite && (
          <>
            <img
              id="ubRemoteQR"
              className="unbox-qr"
              alt={t('meshInviteTitle')}
              src={`${invite.qrUrl}?t=${qrBust}`}
            />
            <div id="ubRemoteLinkFld" className="pair-sec">
              <div className="pair-link-hd">
                <span className="pair-link-title">{t('meshInviteTitle')}</span>
                <span className="mp ok">{t('meshInviteExpires')}</span>
              </div>
              <div id="ubRemoteLink" className="pair-link-text">
                {invite.uri}
              </div>
              <div id="ubRemoteCopyWrap" className="row-end">
                <button
                  type="button"
                  id="ubRemoteCopy"
                  className="mp go"
                  disabled={busy || creating}
                  onClick={() => void copyInvite()}
                >
                  {t('meshInviteCopy')}
                </button>
              </div>
              <div className="pair-link-text">
                {t('meshInviteCliHint', { uri: invite.uri })}
              </div>
            </div>
          </>
        )}
      </div>

      <div className="note">
        <div className="row-between row-wrap">
          <span className="set-card-desc">{t('ubGetMobileApp')}</span>
          <div className="row-inline row-wrap">
            <a className="mp" href={DOWNLOAD_LINKS.iosAppStore} target="_blank" rel="noopener noreferrer">
              {t('ubAppStore')}
            </a>
            <a className="mp" href={DOWNLOAD_LINKS.androidPlayStore} target="_blank" rel="noopener noreferrer">
              {t('ubGooglePlay')}
            </a>
          </div>
        </div>
      </div>
    </div>
  );
};
