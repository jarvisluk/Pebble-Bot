import React, { useCallback, useEffect, useState } from 'react';
import type { BotStatus, ConfirmOptions, ResolvedLang, TrashedBotSummary } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { BotAvatar } from '../BotAvatar';

interface BotTrashSectionProps {
  lang: ResolvedLang;
  bots: BotStatus[];
  onConfirm: (dlg: ConfirmOptions) => void;
  onToast: (msg: string) => void;
  onReloadBots: () => Promise<void>;
}

function formatRemaining(remSec: number, t: (k: string, vars?: Record<string, string | number>) => string): string {
  if (remSec >= 86400) {
    return t('botTrashDaysLeft', { days: Math.max(1, Math.ceil(remSec / 86400)) });
  }
  return t('botTrashHoursLeft', { hours: Math.max(1, Math.ceil(remSec / 3600)) });
}

export const BotTrashSection: React.FC<BotTrashSectionProps> = ({
  lang,
  bots,
  onConfirm,
  onToast,
  onReloadBots,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [items, setItems] = useState<TrashedBotSummary[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState<string | null>(null);

  const loadTrash = useCallback(async () => {
    try {
      const res = await api<{ bots?: TrashedBotSummary[] }>('/api/bots/trash');
      setItems(Array.isArray(res?.bots) ? res.bots : []);
    } catch {
      setItems([]);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadTrash();
  }, [loadTrash]);

  const handleRestore = async (item: TrashedBotSummary) => {
    setBusyId(item.id);
    try {
      await api(`/api/bots/trash/${encodeURIComponent(item.id)}/restore`, { method: 'POST' });
      onToast(t('botTrashRestored', { name: item.name }));
      await Promise.all([loadTrash(), onReloadBots()]);
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        onToast(e.message);
      }
    } finally {
      setBusyId(null);
    }
  };

  const handlePurge = (item: TrashedBotSummary) => {
    onConfirm({
      title: t('botTrashPurgeTitle', { name: item.name }),
      text: t('botTrashPurgeDesc'),
      okText: t('botTrashPurge'),
      okClass: 'bad',
      onOk: async () => {
        setBusyId(item.id);
        try {
          await api(`/api/bots/trash/${encodeURIComponent(item.id)}`, { method: 'DELETE' });
          onToast(t('botTrashPurged', { name: item.name }));
          await loadTrash();
        } catch (e) {
          if (e instanceof Error && e.message !== 'unauthorized') {
            onToast(e.message);
          }
        } finally {
          setBusyId(null);
        }
      },
    });
  };

  return (
    <div className="set-group" id="sBotTrashGroup">
      <div className="set-group-hd">
        <h2>{t('botTrashSection')}</h2>
      </div>
      <section className="set-card set-card-rows">
        {loading ? (
          <div className="set-row">
            <div className="set-row-main">
              <span className="set-row-sub">{t('loading')}</span>
            </div>
          </div>
        ) : items.length === 0 ? (
          <div className="set-row">
            <div className="set-row-main">
              <span className="set-row-lbl">{t('botTrashEmpty')}</span>
              <span className="set-row-sub">{t('botTrashSubtitle')}</span>
            </div>
          </div>
        ) : (
          items.map((item) => (
            <div className="set-row" key={item.id}>
              <div className="mp-hname-row">
                <BotAvatar id={item.id} bots={bots} avatar={item.avatar} color={item.color} className="rt-set-bot-av" />
                <div className="mp-hname-meta">
                  <span className="set-row-lbl">{item.name}</span>
                  <small>
                    {item.id} · {formatRemaining(item.remainingSec, t)}
                  </small>
                </div>
              </div>
              <div className="set-row-ctrl">
                <button
                  type="button"
                  className="mp"
                  disabled={busyId === item.id}
                  onClick={() => void handleRestore(item)}
                >
                  {t('botTrashRestore')}
                </button>
                <button
                  type="button"
                  className="mp bad"
                  disabled={busyId === item.id}
                  onClick={() => handlePurge(item)}
                >
                  {t('botTrashPurge')}
                </button>
              </div>
            </div>
          ))
        )}
      </section>
      {items.length > 0 && <p className="set-group-ft">{t('botTrashSubtitle')}</p>}
    </div>
  );
};
