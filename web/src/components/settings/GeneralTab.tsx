import React from 'react';
import type {
  BotStatus,
  ConfirmOptions,
  LangPref,
  NodeInfo,
  ResolvedLang,
  ResolvedUIMode,
  RunningSendMode,
  ThemePref,
  UIModeConfig,
} from '../../types';
import { translate } from '../../lib/i18n';
import { UIModeCard } from './UIModeCard';

interface GeneralTabProps {
  lang: ResolvedLang;
  langPref: LangPref;
  themePref: ThemePref;
  bots: BotStatus[];
  primaryBotId: string;
  defaultRunningSendMode: RunningSendMode;
  uiMode?: UIModeConfig;
  resolvedUiMode: ResolvedUIMode;
  selfHostId: string;
  nodes: NodeInfo[];
  onSaveUIMode: (next: UIModeConfig) => Promise<void>;
  onThemeChange: (pref: ThemePref) => void;
  onLangChange: (pref: LangPref) => void;
  onPrimaryBotChange: (botId: string) => Promise<void>;
  onRunningSendModeChange: (mode: RunningSendMode) => Promise<void>;
  onConfirm: (dlg: ConfirmOptions) => void;
  onToast: (msg: string) => void;
}

export const GeneralTab: React.FC<GeneralTabProps> = ({
  lang,
  langPref,
  themePref,
  bots,
  primaryBotId,
  defaultRunningSendMode,
  uiMode,
  resolvedUiMode,
  selfHostId,
  nodes,
  onSaveUIMode,
  onThemeChange,
  onLangChange,
  onPrimaryBotChange,
  onRunningSendModeChange,
  onConfirm,
  onToast,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  return (
    <div id="sTabGeneral" className="tab-pane tab-anim">
      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('appearance')}</h2>
        </div>
        <section className="set-card set-card-rows">
          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sTheme" className="set-row-lbl">{t('appearance')}</label>
            </div>
            <div className="set-row-ctrl">
              <select id="sTheme" value={themePref} onChange={(e) => onThemeChange(e.target.value as ThemePref)}>
                <option value="system">{t('followSystem')}</option>
                <option value="light">{t('themeLight')}</option>
                <option value="dark">{t('themeDark')}</option>
              </select>
            </div>
          </div>

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sLang" className="set-row-lbl">{t('language')}</label>
            </div>
            <div className="set-row-ctrl">
              <select id="sLang" value={langPref} onChange={(e) => onLangChange(e.target.value as LangPref)}>
                <option value="system">{t('followSystem')}</option>
                <option value="zh-CN">简体中文</option>{/* i18n:allow-cjk */}
                <option value="en">English</option>
              </select>
            </div>
          </div>
        </section>
      </div>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('conversationSection')}</h2>
        </div>
        <section className="set-card set-card-rows">
          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sRunningSendMode" className="set-row-lbl">{t('runningSendModeLabel')}</label>
              <span className="set-row-sub">
                {defaultRunningSendMode === 'queue' ? t('runningSendModeQueueDesc') : t('runningSendModeSteerDesc')}
              </span>
            </div>
            <div className="set-row-ctrl">
              <select
                id="sRunningSendMode"
                value={defaultRunningSendMode}
                onChange={(e) => void onRunningSendModeChange(e.target.value as RunningSendMode)}
              >
                <option value="steer">{t('runningSendModeSteer')}</option>
                <option value="queue">{t('runningSendModeQueue')}</option>
              </select>
            </div>
          </div>

          {bots.length > 0 && (
            <div className="set-row">
              <div className="set-row-main">
                <label htmlFor="sPrimaryBot" className="set-row-lbl">{t('primaryBotLabel')}</label>
                <span className="set-row-sub">{t('primaryBotDesc')}</span>
              </div>
              <div className="set-row-ctrl">
                <select
                  id="sPrimaryBot"
                  value={primaryBotId || bots.find((b) => b.isPrimary)?.id || bots[0]?.id || ''}
                  onChange={(e) => void onPrimaryBotChange(e.target.value)}
                >
                  {bots.map((b) => (
                    <option key={b.id} value={b.id}>{b.name}</option>
                  ))}
                </select>
              </div>
            </div>
          )}
        </section>
      </div>

      <UIModeCard
        lang={lang}
        uiMode={uiMode}
        resolved={resolvedUiMode}
        selfHostId={selfHostId}
        nodes={nodes}
        onSaveUIMode={onSaveUIMode}
        onConfirm={onConfirm}
        onToast={onToast}
      />
    </div>
  );
};
