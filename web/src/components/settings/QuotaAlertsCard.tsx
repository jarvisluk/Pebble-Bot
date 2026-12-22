import React, { useCallback, useEffect, useState } from 'react';
import type { ResolvedLang } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';

export interface QuotaAlertsConfig {
  enabled: boolean;
  warnPercent: number;
  criticalPercent: number;
  hysteresisPercent: number;
  burnFastPercentPerHour: number;
  dailyCap: number;
  resetNotify: boolean;
  resetSoonMinutes: number;
  resetSoonOnlyWhenLow: boolean;
  criticalBypassDnd: boolean;
  quietHoursEnabled: boolean;
  quietHoursStart: string;
  quietHoursEnd: string;
  accountAliases?: Record<string, string>;
}

export interface PushCategoriesConfig {
  bot: boolean;
  approvalsAndTakeover: boolean;
  projectSync: boolean;
  quota: boolean;
  systemAndMesh: boolean;
}

const DEFAULT_CFG: QuotaAlertsConfig = {
  enabled: false,
  warnPercent: 20,
  criticalPercent: 5,
  hysteresisPercent: 5,
  burnFastPercentPerHour: 30,
  dailyCap: 10,
  resetNotify: true,
  resetSoonMinutes: 0,
  resetSoonOnlyWhenLow: true,
  criticalBypassDnd: true,
  quietHoursEnabled: false,
  quietHoursStart: '23:00',
  quietHoursEnd: '08:00',
  accountAliases: {},
};

const DEFAULT_PUSH_CATS: PushCategoriesConfig = {
  bot: true,
  approvalsAndTakeover: true,
  projectSync: true,
  quota: true,
  systemAndMesh: true,
};

interface QuotaAlertsCardProps {
  lang: ResolvedLang;
  aliasTargets: Array<{ key: string; label: string }>;
  onToast: (msg: string) => void;
}

export const QuotaAlertsCard: React.FC<QuotaAlertsCardProps> = ({ lang, aliasTargets, onToast }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [cfg, setCfg] = useState<QuotaAlertsConfig>(DEFAULT_CFG);
  const [pushCats, setPushCats] = useState<PushCategoriesConfig>(DEFAULT_PUSH_CATS);
  const [loaded, setLoaded] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);

  useEffect(() => {
    let cancelled = false;
    Promise.all([
      api<QuotaAlertsConfig>('/api/harnesses/quota/alerts/config').catch(() => null),
      api<PushCategoriesConfig>('/api/push/categories').catch(() => null),
    ]).then(([res, cats]) => {
      if (cancelled) return;
      if (res && typeof res === 'object') {
        setCfg({ ...DEFAULT_CFG, ...res, accountAliases: res.accountAliases ?? {} });
      }
      if (cats && typeof cats === 'object') {
        setPushCats({ ...DEFAULT_PUSH_CATS, ...cats });
      }
      setLoaded(true);
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const persistCats = useCallback(async (next: PushCategoriesConfig) => {
    setPushCats(next);
    setSaving(true);
    try {
      const saved = await api<PushCategoriesConfig>('/api/push/categories', {
        method: 'PUT',
        body: next,
      });
      setPushCats({ ...DEFAULT_PUSH_CATS, ...saved });
      onToast(t('quotaAlertSaved'));
    } catch {
      onToast(t('quotaAlertInvalidThresholds'));
    } finally {
      setSaving(false);
    }
  }, [onToast, t]);

  const persist = useCallback(async (next: QuotaAlertsConfig) => {
    if (next.criticalPercent >= next.warnPercent) {
      onToast(t('quotaAlertInvalidThresholds'));
      return;
    }
    setCfg(next);
    setSaving(true);
    try {
      const saved = await api<QuotaAlertsConfig>('/api/harnesses/quota/alerts/config', {
        method: 'PUT',
        body: next,
      });
      setCfg({ ...DEFAULT_CFG, ...saved, accountAliases: saved.accountAliases ?? {} });
      onToast(t('quotaAlertSaved'));
    } catch {
      onToast(t('quotaAlertInvalidThresholds'));
    } finally {
      setSaving(false);
    }
  }, [onToast, t]);

  const sendTest = useCallback(async () => {
    setTesting(true);
    try {
      await api('/api/harnesses/quota/alerts/test', { method: 'POST' });
      onToast(t('quotaAlertTestSent'));
    } catch {
      onToast(t('quotaAlertTestFailed'));
    } finally {
      setTesting(false);
    }
  }, [onToast, t]);

  const updateAlias = (key: string, val: string) => {
    const nextAliases = { ...(cfg.accountAliases ?? {}) };
    if (val.trim()) nextAliases[key] = val.trim();
    else delete nextAliases[key];
    setCfg((prev) => ({ ...prev, accountAliases: nextAliases }));
  };

  if (!loaded) return null;

  return (
    <div className="set-group">
      <div className="set-card">
        {/* Core 1: Master toggle */}
        <div className="set-row">
          <div className="set-row-l">
            <div className="set-row-title">{t('quotaAlertEnabled')}</div>
            <div className="set-row-desc">{t('quotaAlertEnabledHint')}</div>
          </div>
          <div className="set-row-r">
            <label className="switch">
              <input
                type="checkbox"
                checked={cfg.enabled}
                disabled={saving}
                onChange={(e) => void persist({ ...cfg, enabled: e.target.checked })}
              />
              <span className="switch-track" />
            </label>
          </div>
        </div>

        {/* Core 2: Low quota warning / critical thresholds */}
        <div className="set-row">
          <div className="set-row-l">
            <div className="set-row-title">{t('quotaAlertWarnPct')}</div>
          </div>
          <div className="set-row-r" style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
            <input
              type="number"
              className="inp"
              style={{ width: 68 }}
              min={1}
              max={99}
              value={cfg.warnPercent}
              aria-label={t('quotaAlertWarnPct')}
              onChange={(e) => setCfg((prev) => ({ ...prev, warnPercent: Number(e.target.value) || 20 }))}
              onBlur={() => void persist(cfg)}
            />
            <span className="set-row-desc">{t('quotaAlertCriticalPct')}</span>
            <input
              type="number"
              className="inp"
              style={{ width: 68 }}
              min={0}
              max={98}
              value={cfg.criticalPercent}
              aria-label={t('quotaAlertCriticalPct')}
              onChange={(e) => setCfg((prev) => ({ ...prev, criticalPercent: Number(e.target.value) || 0 }))}
              onBlur={() => void persist(cfg)}
            />
          </div>
        </div>

        {/* Core 3: Reset notification toggle */}
        <div className="set-row">
          <div className="set-row-l">
            <div className="set-row-title">{t('quotaAlertResetNotify')}</div>
          </div>
          <div className="set-row-r">
            <label className="switch">
              <input
                type="checkbox"
                checked={cfg.resetNotify}
                disabled={saving}
                onChange={(e) => void persist({ ...cfg, resetNotify: e.target.checked })}
              />
              <span className="switch-track" />
            </label>
          </div>
        </div>

        {/* Advanced (collapsed by default) */}
        <div className="set-row">
          <div className="set-row-l">
            <div className="set-row-title">{t('quotaAlertAdvanced')}</div>
          </div>
          <div className="set-row-r">
            <button type="button" className="btn" onClick={() => setAdvancedOpen((v) => !v)}>
              {advancedOpen ? t('hide') : t('show')}
            </button>
          </div>
        </div>

        {advancedOpen && (
          <>
            <div className="set-row">
              <div className="set-row-l">
                <div className="set-row-title">{t('quotaAlertBurnFastRate')}</div>
              </div>
              <div className="set-row-r" style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                <input
                  type="number"
                  className="inp"
                  style={{ width: 68 }}
                  min={0}
                  max={100}
                  value={cfg.burnFastPercentPerHour}
                  aria-label={t('quotaAlertBurnFastRate')}
                  onChange={(e) => setCfg((prev) => ({ ...prev, burnFastPercentPerHour: Math.max(0, Math.min(100, Number(e.target.value) || 0)) }))}
                  onBlur={() => void persist(cfg)}
                />
                <span className="set-row-desc">{t('quotaAlertDailyCap')}</span>
                <input
                  type="number"
                  className="inp"
                  style={{ width: 68 }}
                  min={0}
                  max={100}
                  value={cfg.dailyCap}
                  aria-label={t('quotaAlertDailyCap')}
                  onChange={(e) => setCfg((prev) => ({ ...prev, dailyCap: Math.max(0, Math.min(100, Number(e.target.value) || 0)) }))}
                  onBlur={() => void persist(cfg)}
                />
              </div>
            </div>

            <div className="set-row">
              <div className="set-row-l">
                <div className="set-row-title">{t('quotaAlertResetSoon')}</div>
              </div>
              <div className="set-row-r">
                <select
                  className="inp"
                  aria-label={t('quotaAlertResetSoon')}
                  value={cfg.resetSoonMinutes}
                  onChange={(e) => void persist({ ...cfg, resetSoonMinutes: Number(e.target.value) })}
                >
                  <option value={0}>{t('quotaAlertResetSoonMinutesOff')}</option>
                  <option value={15}>15m</option>
                  <option value={30}>30m</option>
                  <option value={60}>60m</option>
                </select>
              </div>
            </div>

            {cfg.resetSoonMinutes > 0 && (
              <div className="set-row">
                <div className="set-row-l">
                  <div className="set-row-title">{t('quotaAlertResetSoonOnlyLow')}</div>
                </div>
                <div className="set-row-r">
                  <label className="switch">
                    <input
                      type="checkbox"
                      checked={cfg.resetSoonOnlyWhenLow}
                      disabled={saving}
                      onChange={(e) => void persist({ ...cfg, resetSoonOnlyWhenLow: e.target.checked })}
                    />
                    <span className="switch-track" />
                  </label>
                </div>
              </div>
            )}

            <div className="set-row">
              <div className="set-row-l">
                <div className="set-row-title">{t('quotaAlertQuietHours')}</div>
              </div>
              <div className="set-row-r" style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                <label className="switch">
                  <input
                    type="checkbox"
                    checked={cfg.quietHoursEnabled}
                    disabled={saving}
                    onChange={(e) => void persist({ ...cfg, quietHoursEnabled: e.target.checked })}
                  />
                  <span className="switch-track" />
                </label>
              </div>
            </div>

            {cfg.quietHoursEnabled && (
              <>
                <div className="set-row">
                  <div className="set-row-l">
                    <div className="set-row-title">{t('quotaAlertQuietStart')} / {t('quotaAlertQuietEnd')}</div>
                  </div>
                  <div className="set-row-r" style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                    <input
                      type="time"
                      className="inp"
                      aria-label={t('quotaAlertQuietStart')}
                      value={cfg.quietHoursStart}
                      onChange={(e) => setCfg((prev) => ({ ...prev, quietHoursStart: e.target.value }))}
                      onBlur={() => void persist(cfg)}
                    />
                    <input
                      type="time"
                      className="inp"
                      aria-label={t('quotaAlertQuietEnd')}
                      value={cfg.quietHoursEnd}
                      onChange={(e) => setCfg((prev) => ({ ...prev, quietHoursEnd: e.target.value }))}
                      onBlur={() => void persist(cfg)}
                    />
                  </div>
                </div>
                <div className="set-row">
                  <div className="set-row-l">
                    <div className="set-row-title">{t('quotaAlertCriticalBypassDnd')}</div>
                  </div>
                  <div className="set-row-r">
                    <label className="switch">
                      <input
                        type="checkbox"
                        checked={cfg.criticalBypassDnd}
                        disabled={saving}
                        onChange={(e) => void persist({ ...cfg, criticalBypassDnd: e.target.checked })}
                      />
                      <span className="switch-track" />
                    </label>
                  </div>
                </div>
              </>
            )}

            {aliasTargets.length > 0 && (
              <div className="set-row" style={{ flexDirection: 'column', alignItems: 'stretch', gap: 8 }}>
                <div className="set-row-l">
                  <div className="set-row-title">{t('quotaAlertAccountAliases')}</div>
                  <div className="set-row-desc">{t('quotaAlertAccountAliasesHint')}</div>
                </div>
                {aliasTargets.map((target) => (
                  <div key={target.key} style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                    <span className="set-row-desc" style={{ minWidth: 120 }}>{target.label}</span>
                    <input
                      type="text"
                      className="inp"
                      style={{ flex: 1 }}
                      aria-label={target.label}
                      placeholder={t('quotaAlertAccountAliasesPlaceholder')}
                      value={cfg.accountAliases?.[target.key] ?? ''}
                      onChange={(e) => updateAlias(target.key, e.target.value)}
                      onBlur={() => void persist(cfg)}
                    />
                  </div>
                ))}
              </div>
            )}

            <div className="set-row" style={{ flexDirection: 'column', alignItems: 'stretch', gap: 8 }}>
              <div className="set-row-l">
                <div className="set-row-title">{t('pushCategoriesTitle')}</div>
              </div>
              {(
                [
                  ['bot', 'pushCatBot'],
                  ['approvalsAndTakeover', 'pushCatApprovals'],
                  ['projectSync', 'pushCatProjectSync'],
                  ['quota', 'pushCatQuota'],
                  ['systemAndMesh', 'pushCatSystem'],
                ] as const
              ).map(([field, labelKey]) => (
                <div key={field} style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className="set-row-desc">{t(labelKey)}</span>
                  <label className="switch">
                    <input
                      type="checkbox"
                      checked={pushCats[field]}
                      disabled={saving}
                      onChange={(e) => void persistCats({ ...pushCats, [field]: e.target.checked })}
                    />
                    <span className="switch-track" />
                  </label>
                </div>
              ))}
            </div>

            <div className="set-row">
              <div className="set-row-l">
                <div className="set-row-title">{t('quotaAlertTestPush')}</div>
              </div>
              <div className="set-row-r">
                <button type="button" className="btn" disabled={testing} onClick={() => void sendTest()}>
                  {t('quotaAlertTestPush')}
                </button>
              </div>
            </div>
          </>
        )}
      </div>
    </div>
  );
};
