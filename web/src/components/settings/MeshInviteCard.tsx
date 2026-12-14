import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { MeshInviteRecord, MeshInviteUsedEvent, ResolvedLang } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';

interface MeshInviteCardProps {
  active?: boolean;
  tailcatState?: string;
  remoteBusy?: boolean;
  onEnableRemote?: () => void;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
}

function effectiveChannels(inv: MeshInviteRecord): string[] {
  if (inv.channels && inv.channels.length > 0) return inv.channels;
  const out: string[] = [];
  if (inv.uri.includes('&a=') || inv.uri.includes('?a=')) out.push('lan');
  if (inv.uri.includes('&tc=') || inv.uri.includes('?tc=')) out.push('tailcat');
  if (inv.uri.includes('&r=') || inv.uri.includes('?r=')) out.push('relay');
  return out;
}

export const MeshInviteCard: React.FC<MeshInviteCardProps> = ({
  active = true,
  tailcatState,
  remoteBusy = false,
  onEnableRemote,
  lang,
  onToast,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [invite, setInvite] = useState<MeshInviteRecord | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [qrBust, setQrBust] = useState(() => Date.now());
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [pairedName, setPairedName] = useState('');
  const busyRef = useRef(false);

  const ensureInvite = useCallback(async (forceNew: boolean) => {
    if (busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    setErr('');
    try {
      const requireTailcat = tailcatState === 'ready';
      let chosen: MeshInviteRecord | null = null;
      if (!forceNew) {
        try {
          const resp = await api<{ invites?: MeshInviteRecord[] }>('/api/mesh/invites');
          const list = resp?.invites || [];
          const now = Date.now();
          chosen =
            list.find((item) => {
              if (item.revoked) return false;
              const left = Math.max(0, (item.maxUses || 1) - (item.usedCount || 0));
              if (left <= 0) return false;
              const exp = Date.parse(item.expiresAt);
              if (Number.isFinite(exp) && exp - now < 60_000) return false;
              if (requireTailcat && !effectiveChannels(item).includes('tailcat')) return false;
              return true;
            }) || null;
        } catch {
          chosen = null;
        }
      }
      const inv =
        chosen ||
        (await api<MeshInviteRecord>('/api/mesh/invites', {
          method: 'POST',
          body: { ttlSeconds: 600, maxUses: 3 },
        }));
      setInvite(inv);
      setNowMs(Date.now());
      setQrBust(Date.now());
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }, [tailcatState]);

  useEffect(() => {
    if (!active || invite) return;
    void ensureInvite(false);
  }, [active, invite, ensureInvite]);

  useEffect(() => {
    if (!active || tailcatState !== 'ready' || !invite) return;
    if (!effectiveChannels(invite).includes('tailcat')) {
      void ensureInvite(true);
    }
  }, [active, tailcatState, invite, ensureInvite]);

  useEffect(() => {
    if (!active || !invite) return;
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [active, invite]);

  useEffect(() => {
    const handler = (e: Event) => {
      const detail = (e as CustomEvent<MeshInviteUsedEvent>).detail;
      if (!detail?.inviteId) return;
      const name = (detail.deviceName || '').trim() || 'Device';
      setPairedName(name);
      onToast(t('meshInviteJoinedToast', { name }));
      setInvite((prev) => {
        if (!prev || prev.id !== detail.inviteId) return prev;
        if (detail.exhausted || detail.remainingUses <= 0) {
          void ensureInvite(true);
          return prev;
        }
        return {
          ...prev,
          usedCount: detail.usedCount,
          maxUses: detail.maxUses > 0 ? detail.maxUses : prev.maxUses,
        };
      });
    };
    window.addEventListener('pebble:mesh_invite_used', handler);
    return () => window.removeEventListener('pebble:mesh_invite_used', handler);
  }, [ensureInvite, onToast, t]);

  const copyInvite = useCallback(async () => {
    if (!invite?.uri) return;
    try {
      await navigator.clipboard.writeText(invite.uri);
      onToast(t('meshInviteCopied'));
    } catch {
      onToast(t('copyFailed'));
    }
  }, [invite, onToast, t]);

  const channels = useMemo(() => (invite ? effectiveChannels(invite) : []), [invite]);
  const expMs = invite ? Date.parse(invite.expiresAt) : NaN;
  const remainingSec = Number.isFinite(expMs) ? Math.max(0, Math.floor((expMs - nowMs) / 1000)) : 0;
  const isExpired = Boolean(invite && Number.isFinite(expMs) && remainingSec <= 0);
  const remainingUses = invite ? Math.max(0, (invite.maxUses || 1) - (invite.usedCount || 0)) : 0;
  const timeStr = `${Math.floor(remainingSec / 60)}:${String(remainingSec % 60).padStart(2, '0')}`;
  const showLanOnlyHint =
    Boolean(invite) &&
    !channels.includes('tailcat') &&
    tailcatState !== 'ready' &&
    tailcatState !== 'connecting' &&
    Boolean(onEnableRemote);

  return (
    <section className="set-card" id="meshInviteCard">
      <div className="set-card-hd">
        <h2>{t('meshInviteTitle')}</h2>
        <button
          type="button"
          className="mp go"
          disabled={busy}
          onClick={() => void ensureInvite(Boolean(invite))}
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
              <div className="row-inline-sm row-wrap">
                {channels.map((ch) => (
                  <span key={ch} className={`mp${ch === 'tailcat' ? ' ok' : ''}`}>
                    {t(
                      ch === 'tailcat'
                        ? 'meshInviteChannelTailcat'
                        : ch === 'relay'
                          ? 'meshInviteChannelRelay'
                          : 'meshInviteChannelLan'
                    )}
                  </span>
                ))}
              </div>
              <span className={`mp${isExpired ? ' bad' : ''}`}>
                {isExpired
                  ? t('meshInviteExpired')
                  : t('meshInviteCountdown', { time: timeStr, left: remainingUses })}
              </span>
            </div>
            {pairedName && (
              <div className="row-inline-sm">
                <span className="mp ok">{t('meshInviteJoinedBanner', { name: pairedName })}</span>
              </div>
            )}
            {showLanOnlyHint && (
              <div className="row-between row-wrap">
                <span className="set-card-desc">{t('meshInviteLanOnlyHint')}</span>
                <button
                  type="button"
                  className="mp"
                  disabled={remoteBusy}
                  onClick={onEnableRemote}
                >
                  {t('meshInviteEnableRemote')}
                </button>
              </div>
            )}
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
