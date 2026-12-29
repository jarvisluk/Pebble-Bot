import React, { useMemo, useState } from 'react';
import type { BotStatus, ConfirmOptions, NodeInfo, ResolvedLang, SettingsData } from '../../types';
import {
  isBotCustomHarness,
  resolveEffectiveBotHarness,
  resolveEffectiveBotModel,
} from '../../lib/composerModel';
import { translate } from '../../lib/i18n';
import { BotAvatar } from '../BotAvatar';
import { BotTrashSection } from './BotTrashSection';

export type BotsSubTab = 'active' | 'trash';

interface BotsTabProps {
  subTab: BotsSubTab;
  onSubTabChange: (sub: BotsSubTab) => void;
  bots: BotStatus[];
  nodes: NodeInfo[];
  settings: SettingsData | null;
  lang: ResolvedLang;
  onOpenBotSettings: (botId: string) => void;
  onOpenCreate: () => void;
  onConfirm: (dlg: ConfirmOptions) => void;
  onToast: (msg: string) => void;
  onReloadBots: () => Promise<void>;
}

export const BotsTab: React.FC<BotsTabProps> = ({
  subTab,
  onSubTabChange,
  bots,
  nodes,
  settings,
  lang,
  onOpenBotSettings,
  onOpenCreate,
  onConfirm,
  onToast,
  onReloadBots,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [query, setQuery] = useState('');

  const nodeNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const n of nodes) {
      if (n.id) map.set(n.id, n.name || n.id);
    }
    return map;
  }, [nodes]);

  const harnessLabelById = useMemo(() => {
    const map = new Map<string, string>();
    for (const h of settings?.harnesses || []) {
      if (h.id) map.set(h.id, h.label || h.id);
    }
    return map;
  }, [settings?.harnesses]);

  const primaryId = settings?.primaryBotId || bots.find((b) => b.isPrimary)?.id || '';

  const filteredBots = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return bots;
    return bots.filter((b) => {
      const targetRaw = (b.projectTarget || b.desktopTarget || '').replace(/^host:/, '');
      const devName = nodeNameById.get(targetRaw) || targetRaw;
      const hay = `${b.name} ${b.id} ${b.tag || ''} ${b.description || ''} ${b.model || ''} ${b.harness || ''} ${devName}`.toLowerCase();
      return hay.includes(q);
    });
  }, [bots, nodeNameById, query]);

  return (
    <div id="sTabBots" className="tab-pane tab-anim">
      <div className="set-sub-bar" role="tablist" aria-label={t('tabBots')}>
        <button
          type="button"
          id="sBotsSubActive"
          role="tab"
          aria-selected={subTab === 'active'}
          className={`set-sub-btn${subTab === 'active' ? ' on' : ''}`}
          onClick={() => onSubTabChange('active')}
        >
          {t('botsSubActive')}
        </button>
        <button
          type="button"
          id="sBotsSubTrash"
          role="tab"
          aria-selected={subTab === 'trash'}
          className={`set-sub-btn${subTab === 'trash' ? ' on' : ''}`}
          onClick={() => onSubTabChange('trash')}
        >
          {t('botsSubTrash')}
        </button>
      </div>

      {subTab === 'active' ? (
        <div className="set-group">
          <div className="set-group-hd">
            <h2>{t('botsActiveCount', { n: filteredBots.length })}</h2>
            <button type="button" id="sBotsCreateBtn" className="mp go" onClick={onOpenCreate}>
              + {t('newBot')}
            </button>
          </div>

          {bots.length > 3 && (
            <div className="bots-toolbar">
              <input
                id="sBotsSearch"
                className="note-in"
                placeholder={t('botsSearchPh')}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </div>
          )}

          <section className="set-card set-card-rows">
            {filteredBots.length === 0 ? (
              <div className="set-row">
                <div className="set-row-main">
                  <span className="set-row-sub">{t('noBotsSimple')}</span>
                </div>
              </div>
            ) : (
              filteredBots.map((b) => {
                const isCustomHarness = isBotCustomHarness(b, settings);
                const isCustomModel = !b.modelInherited && Boolean((b.model || '').trim());
                const hId = resolveEffectiveBotHarness(b, settings);
                const hLabel = hId ? harnessLabelById.get(hId) || hId : '';
                const effModel = resolveEffectiveBotModel(b, settings);
                const targetRaw = (b.projectTarget || b.desktopTarget || '').replace(/^host:/, '').trim();
                const devLabel = targetRaw && targetRaw !== 'local' ? nodeNameById.get(targetRaw) || targetRaw : '';
                const engineModelPart =
                  !isCustomHarness && !isCustomModel
                    ? (() => {
                        const cur = [hLabel, effModel].filter(Boolean).join(' · ');
                        return cur ? t('followGlobalCurrent', { current: cur }) : t('followGlobalDefault');
                      })()
                    : [
                        hLabel ? (isCustomHarness ? `${hLabel} (${t('botCustomHarnessOverride')})` : hLabel) : '',
                        isCustomModel ? (b.model || '').trim() : t('botsFollowDefault'),
                      ]
                        .filter(Boolean)
                        .join(' · ');
                const metaParts = [engineModelPart, devLabel].filter(Boolean);
                const isPrimary = b.id === primaryId || Boolean(b.isPrimary);

                return (
                  <button
                    key={b.id}
                    type="button"
                    data-sbot={b.id}
                    className="set-row bots-row-btn"
                    onClick={() => onOpenBotSettings(b.id)}
                  >
                    <div className="mp-hname-row">
                      <BotAvatar id={b.id} bots={bots} className="rt-set-bot-av" />
                      <div className="mp-hname-meta">
                        <div className="mp-hname-badges">
                          <span className="set-row-lbl">{b.name}</span>
                          {b.tag && <span className="st-txt">{b.tag}</span>}
                          {isPrimary && <span className="st-txt ok">· {t('primaryBotLabel')}</span>}
                        </div>
                        <small>{metaParts.join(' · ')}</small>
                      </div>
                    </div>
                    <div className="set-row-ctrl">
                      <svg
                        className="bots-row-chev"
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        strokeWidth="2"
                        strokeLinecap="round"
                        strokeLinejoin="round"
                        aria-hidden="true"
                      >
                        <path d="m9 18 6-6-6-6" />
                      </svg>
                    </div>
                  </button>
                );
              })
            )}
          </section>
        </div>
      ) : (
        <BotTrashSection
          lang={lang}
          bots={bots}
          onConfirm={onConfirm}
          onToast={onToast}
          onReloadBots={onReloadBots}
        />
      )}
    </div>
  );
};
