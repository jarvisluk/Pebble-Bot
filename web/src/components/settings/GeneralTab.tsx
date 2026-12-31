import React, { useCallback, useEffect, useRef, useState } from 'react';
import type {
  BackgroundModelConfig,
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
import { api } from '../../lib/api';
import { isBackgroundModelConfigured } from '../../lib/composerPrediction';
import { LANG_OPTIONS, translate } from '../../lib/i18n';
import { COMMON_IANA_TIMEZONES } from '../../lib/timezone';
import { UIModeCard } from './UIModeCard';

export interface PushCategoriesConfig {
  bot: boolean;
  approvalsAndTakeover: boolean;
  projectSync: boolean;
  quota: boolean;
  systemAndMesh: boolean;
}

const DEFAULT_PUSH_CATS: PushCategoriesConfig = {
  bot: true,
  approvalsAndTakeover: true,
  projectSync: true,
  quota: true,
  systemAndMesh: true,
};

const PUSH_CATEGORY_ITEMS: ReadonlyArray<{ field: keyof PushCategoriesConfig; labelKey: string }> = [
  { field: 'bot', labelKey: 'pushCatBot' },
  { field: 'approvalsAndTakeover', labelKey: 'pushCatApprovals' },
  { field: 'projectSync', labelKey: 'pushCatProjectSync' },
  { field: 'quota', labelKey: 'pushCatQuota' },
  { field: 'systemAndMesh', labelKey: 'pushCatSystem' },
];

interface GeneralTabProps {
  lang: ResolvedLang;
  langPref: LangPref;
  themePref: ThemePref;
  bots: BotStatus[];
  primaryBotId: string;
  defaultRunningSendMode: RunningSendMode;
  defaultTimezone: string;
  detectedTimezone: string;
  tzSaving?: boolean;
  composerPredictionsEnabled: boolean;
  backgroundModel?: BackgroundModelConfig | null;
  uiMode?: UIModeConfig;
  resolvedUiMode: ResolvedUIMode;
  selfHostId: string;
  nodes: NodeInfo[];
  onSaveUIMode: (next: UIModeConfig) => Promise<void>;
  onThemeChange: (pref: ThemePref) => void;
  onLangChange: (pref: LangPref) => void;
  onPrimaryBotChange: (botId: string) => Promise<void>;
  onRunningSendModeChange: (mode: RunningSendMode) => Promise<void>;
  onDefaultTimezoneChange: (tz: string) => Promise<void>;
  onComposerPredictionsChange: (enabled: boolean) => Promise<void>;
  onOpenModelsSettings?: () => void;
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
  defaultTimezone,
  detectedTimezone,
  tzSaving = false,
  composerPredictionsEnabled,
  backgroundModel,
  uiMode,
  resolvedUiMode,
  selfHostId,
  nodes,
  onSaveUIMode,
  onThemeChange,
  onLangChange,
  onPrimaryBotChange,
  onRunningSendModeChange,
  onDefaultTimezoneChange,
  onComposerPredictionsChange,
  onOpenModelsSettings,
  onConfirm,
  onToast,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [pushCats, setPushCats] = useState<PushCategoriesConfig>(DEFAULT_PUSH_CATS);
  const pushCatsRef = useRef<PushCategoriesConfig>(pushCats);
  pushCatsRef.current = pushCats;
  const [pushCatsLoaded, setPushCatsLoaded] = useState(false);
  const [pushCatsSaving, setPushCatsSaving] = useState(false);

  useEffect(() => {
    let cancelled = false;
    api<PushCategoriesConfig>('/api/push/categories')
      .then((cats) => {
        if (cancelled) return;
        if (cats && typeof cats === 'object') {
          setPushCats({ ...DEFAULT_PUSH_CATS, ...cats });
          setPushCatsLoaded(true);
        }
      })
      .catch(() => {
        if (!cancelled) setPushCatsLoaded(false);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const persistPushCats = useCallback(async (next: PushCategoriesConfig) => {
    const prev = pushCatsRef.current;
    pushCatsRef.current = next;
    setPushCats(next);
    setPushCatsSaving(true);
    try {
      const saved = await api<PushCategoriesConfig>('/api/push/categories', {
        method: 'PUT',
        body: next,
      });
      const merged = { ...DEFAULT_PUSH_CATS, ...saved };
      pushCatsRef.current = merged;
      setPushCats(merged);
      onToast(t('pushCategoriesSaved'));
    } catch {
      pushCatsRef.current = prev;
      setPushCats(prev);
      onToast(t('pushCategoriesSaveFailed'));
    } finally {
      setPushCatsSaving(false);
    }
  }, [onToast, t]);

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
                {LANG_OPTIONS.map((opt) => (
                  <option key={opt.value} value={opt.value}>{opt.label}</option>
                ))}
              </select>
            </div>
          </div>
        </section>
      </div>

      {pushCatsLoaded && (
        <div className="set-group" data-testid="notifications-card">
          <div className="set-group-hd">
            <h2>{t('notificationsSection')}</h2>
          </div>
          <section className="set-card set-card-rows">
            <div className="set-row">
              <div className="set-row-main">
                <span className="set-row-lbl">{t('pushCategoriesTitle')}</span>
                <span className="set-row-sub">{t('pushCategoriesHint')}</span>
              </div>
            </div>
            {PUSH_CATEGORY_ITEMS.map(({ field, labelKey }) => {
              const on = pushCats[field];
              const switchId = `sPushCat_${field}`;
              return (
                <div className="set-row" key={field}>
                  <div className="set-row-main">
                    <label htmlFor={switchId} className="set-row-lbl">{t(labelKey)}</label>
                  </div>
                  <div className="set-row-ctrl">
                    <button
                      type="button"
                      id={switchId}
                      role="switch"
                      aria-checked={on}
                      className={`sw${on ? ' on' : ''}`}
                      disabled={pushCatsSaving}
                      onClick={() => void persistPushCats({ ...pushCats, [field]: !on })}
                    />
                  </div>
                </div>
              );
            })}
          </section>
        </div>
      )}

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

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sComposerPredictions" className="set-row-lbl">{t('composerPredictionsLabel')}</label>
              <span className="set-row-sub">{t('composerPredictionsDesc')}</span>
            </div>
            <div className="set-row-ctrl">
              <button
                type="button"
                id="sComposerPredictions"
                data-testid="settings.general.composerPredictions"
                role="switch"
                aria-checked={composerPredictionsEnabled}
                className={`sw${composerPredictionsEnabled ? ' on' : ''}`}
                onClick={() => void onComposerPredictionsChange(!composerPredictionsEnabled)}
              />
            </div>
          </div>

          {composerPredictionsEnabled && !isBackgroundModelConfigured(backgroundModel) && (
            <div className="set-row" data-testid="settings.general.composerPredictionsBgHint">
              <div className="bg-model-summary">
                <div className="bg-model-summary-meta">
                  <span className="bg-model-summary-val muted">{t('composerPredictionBgModelMissing')}</span>
                </div>
                {onOpenModelsSettings && (
                  <button
                    type="button"
                    className="mp"
                    data-testid="settings.general.composerPredictionsOpenModels"
                    onClick={onOpenModelsSettings}
                  >
                    {t('bgModelOpenModelsSettings')}
                  </button>
                )}
              </div>
            </div>
          )}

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

          <div className="set-row">
            <div className="set-row-main">
              <label htmlFor="sDefaultTimezone" className="set-row-lbl">{t('defaultTimezoneLabel')}</label>
              <span className="set-row-sub">{t('defaultTimezoneDesc')}</span>
            </div>
            <div className="set-row-ctrl tz-setting-ctrl">
              {(() => {
                const tzOptions: string[] = [];
                const seen = new Set<string>();
                const push = (v: string) => {
                  const s = v.trim();
                  if (!s || seen.has(s)) return;
                  seen.add(s);
                  tzOptions.push(s);
                };
                if (defaultTimezone) push(defaultTimezone);
                if (detectedTimezone) push(detectedTimezone);
                for (const tz of COMMON_IANA_TIMEZONES) push(tz);
                return (
                  <select
                    id="sDefaultTimezone"
                    className="mono"
                    value={defaultTimezone}
                    disabled={tzSaving}
                    onChange={(e) => void onDefaultTimezoneChange(e.target.value)}
                  >
                    <option value="">{t('defaultTimezoneFollowNode')}</option>
                    {tzOptions.map((tz) => (
                      <option key={tz} value={tz}>{tz}</option>
                    ))}
                  </select>
                );
              })()}
              {detectedTimezone && detectedTimezone !== defaultTimezone && (
                <button
                  type="button"
                  className="mp"
                  disabled={tzSaving}
                  onClick={() => void onDefaultTimezoneChange(detectedTimezone)}
                >
                  {t('defaultTimezoneUseDevice', { tz: detectedTimezone })}
                </button>
              )}
            </div>
          </div>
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
