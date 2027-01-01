import React, { useCallback, useEffect, useRef, useState } from 'react';
import type {
  BackgroundModelConfig,
  BotStatus,
  PushErrorInfo,
  PushStatusInfo,
  ResolvedLang,
  RunningSendMode,
} from '../../types';
import { api } from '../../lib/api';
import { isBackgroundModelConfigured } from '../../lib/composerPrediction';
import { translate } from '../../lib/i18n';
import { COMMON_IANA_TIMEZONES } from '../../lib/timezone';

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

interface ChatNotifTabProps {
  lang: ResolvedLang;
  bots: BotStatus[];
  primaryBotId: string;
  defaultRunningSendMode: RunningSendMode;
  defaultTimezone: string;
  detectedTimezone: string;
  tzSaving?: boolean;
  composerPredictionsEnabled: boolean;
  backgroundModel?: BackgroundModelConfig | null;
  onPrimaryBotChange: (botId: string) => Promise<void>;
  onRunningSendModeChange: (mode: RunningSendMode) => Promise<void>;
  onDefaultTimezoneChange: (tz: string) => Promise<void>;
  onComposerPredictionsChange: (enabled: boolean) => Promise<void>;
  onOpenModelsSettings?: () => void;
  onToast: (msg: string) => void;
}

export const ChatNotifTab: React.FC<ChatNotifTabProps> = ({
  lang,
  bots,
  primaryBotId,
  defaultRunningSendMode,
  defaultTimezone,
  detectedTimezone,
  tzSaving = false,
  composerPredictionsEnabled,
  backgroundModel,
  onPrimaryBotChange,
  onRunningSendModeChange,
  onDefaultTimezoneChange,
  onComposerPredictionsChange,
  onOpenModelsSettings,
  onToast,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [pushCats, setPushCats] = useState<PushCategoriesConfig>(DEFAULT_PUSH_CATS);
  const pushCatsRef = useRef<PushCategoriesConfig>(pushCats);
  pushCatsRef.current = pushCats;
  const [pushCatsLoaded, setPushCatsLoaded] = useState(false);
  const [pushCatsSaving, setPushCatsSaving] = useState(false);
  const [pushStatus, setPushStatus] = useState<PushStatusInfo | null>(null);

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
    api<PushStatusInfo>('/api/push/status')
      .then((st) => {
        if (cancelled) return;
        if (st && typeof st === 'object') setPushStatus(st);
      })
      .catch(() => {
        if (!cancelled) setPushStatus(null);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const formatPushErrorTitle = useCallback((err: PushErrorInfo): string => {
    const code = (err.code || '').trim();
    if (code) {
      const key = `pushErr_${code}`;
      const localized = t(key);
      if (localized && localized !== key) return localized;
    }
    return (err.message || '').trim() || t('pushErr_push_delivery_failed');
  }, [t]);

  const formatPushProvider = useCallback((provider?: string): string => {
    const p = (provider || '').trim().toLowerCase();
    if (p === 'apns') return t('pushProviderApns');
    if (p === 'relay') return t('pushProviderRelay');
    return provider ? provider.trim().toUpperCase() : '';
  }, [t]);

  const formatPushTime = useCallback((iso?: string): string => {
    const raw = (iso || '').trim();
    if (!raw) return '';
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return raw;
    return d.toLocaleString(lang === 'en' ? 'en-US' : lang, {
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    });
  }, [lang]);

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
    <div id="sTabChat" className="tab-pane tab-anim">
      <p className="set-scope-hint">{t('scopeHintGlobal')}</p>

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
                data-testid="settings.chat.composerPredictions"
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

      {(pushCatsLoaded || pushStatus) && (
        <div className="set-group" data-testid="notifications-card">
          <div className="set-group-hd">
            <h2>{t('notificationsSection')}</h2>
          </div>
          <section className="set-card set-card-rows">
            {pushStatus && (
              <div className="set-row" data-testid="push-status-row">
                <div className="set-row-main">
                  {pushStatus.lastPushError && (pushStatus.lastPushError.code || pushStatus.lastPushError.message) ? (
                    <div className="push-err-banner" role="status" data-testid="push-last-error">
                      <div className="push-err-head">
                        <span className="push-err-title">{t('pushStatusErrorTitle')}: {formatPushErrorTitle(pushStatus.lastPushError)}</span>
                        <span className="push-err-meta">
                          {[formatPushProvider(pushStatus.lastPushError.provider), formatPushTime(pushStatus.lastPushError.occurredAt)]
                            .filter(Boolean)
                            .join(' · ')}
                        </span>
                      </div>
                      {pushStatus.lastPushError.message &&
                        pushStatus.lastPushError.message.trim() !== formatPushErrorTitle(pushStatus.lastPushError) && (
                          <span className="push-err-detail">{pushStatus.lastPushError.message}</span>
                        )}
                    </div>
                  ) : (
                    <span className="push-status-ok" data-testid="push-status-healthy">
                      {pushStatus.configured ? t('pushStatusHealthy') : t('pushStatusNotConfigured')}
                    </span>
                  )}
                </div>
              </div>
            )}
            {pushCatsLoaded && (
              <>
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
              </>
            )}
          </section>
        </div>
      )}
    </div>
  );
};
