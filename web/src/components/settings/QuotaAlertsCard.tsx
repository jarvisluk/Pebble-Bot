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

interface QuotaAlertsCardProps {
  lang: ResolvedLang;
  aliasTargets: Array<{ key: string; label: string }>;
  onAccountAliasesChange?: (aliases: Record<string, string>) => void;
  onToast: (msg: string) => void;
  onOpenNotifications?: () => void;
}

export const QuotaAlertsCard: React.FC<QuotaAlertsCardProps> = ({ lang, aliasTargets, onAccountAliasesChange, onToast, onOpenNotifications }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [cfg, setCfg] = useState<QuotaAlertsConfig>(DEFAULT_CFG);
  const [loaded, setLoaded] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);

  useEffect(() => {
    let cancelled = false;
    api<QuotaAlertsConfig>('/api/harnesses/quota/alerts/config')
      .catch(() => null)
      .then((res) => {
        if (cancelled) return;
        if (res && typeof res === 'object') {
          const aliases = res.accountAliases ?? {};
          setCfg({ ...DEFAULT_CFG, ...res, accountAliases: aliases });
          onAccountAliasesChange?.(aliases);
        }
        setLoaded(true);
      });
    return () => {
      cancelled = true;
    };
  }, [onAccountAliasesChange]);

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
      const aliases = saved.accountAliases ?? {};
      setCfg({ ...DEFAULT_CFG, ...saved, accountAliases: aliases });
      onAccountAliasesChange?.(aliases);
      onToast(t('quotaAlertSaved'));
    } catch {
      onToast(t('quotaAlertInvalidThresholds'));
    } finally {
      setSaving(false);
    }
  }, [onAccountAliasesChange, onToast, t]);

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
      <div className="set-card set-card-rows">
        {/* Core 1: Master toggle */}
        <div className="set-row">
          <div className="set-row-main">
            <div className="set-row-lbl">{t('quotaAlertEnabled')}</div>
            <div className="set-row-sub">{t('quotaAlertEnabledHint')}</div>
          </div>
          <div className="set-row-ctrl">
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
          <div className="set-row-main">
            <div className="set-row-lbl">{t('quotaAlertWarnPct')}</div>
          </div>
          <div className="set-row-ctrl" style={{ flexWrap: 'wrap' }}>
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
            <span className="set-row-sub">{t('quotaAlertCriticalPct')}</span>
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
          <div className="set-row-main">
            <div className="set-row-lbl">{t('quotaAlertResetNotify')}</div>
          </div>
          <div className="set-row-ctrl">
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
          <div className="set-row-main">
            <div className="set-row-lbl">{t('quotaAlertAdvanced')}</div>
          </div>
          <div className="set-row-ctrl">
            <button type="button" className="btn" onClick={() => setAdvancedOpen((v) => !v)}>
              {advancedOpen ? t('hide') : t('show')}
            </button>
          </div>
        </div>

        <div className="set-row">
          <div className="set-row-main">
            <span className="set-row-sub">{t('quotaAlertCategoriesHint')}</span>
          </div>
          {onOpenNotifications && (
            <div className="set-row-ctrl">
              <button type="button" className="btn" onClick={onOpenNotifications}>
                {t('quotaAlertOpenNotifications')}
              </button>
            </div>
          )}
        </div>

        {advancedOpen && (
          <>
            <div className="set-row">
              <div className="set-row-main">
                <div className="set-row-lbl">{t('quotaAlertBurnFastRate')}</div>
              </div>
              <div className="set-row-ctrl" style={{ flexWrap: 'wrap' }}>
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
                <span className="set-row-sub">{t('quotaAlertDailyCap')}</span>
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
              <div className="set-row-main">
                <div className="set-row-lbl">{t('quotaAlertResetSoon')}</div>
              </div>
              <div className="set-row-ctrl">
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
                <div className="set-row-main">
                  <div className="set-row-lbl">{t('quotaAlertResetSoonOnlyLow')}</div>
                </div>
                <div className="set-row-ctrl">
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
              <div className="set-row-main">
                <div className="set-row-lbl">{t('quotaAlertQuietHours')}</div>
              </div>
              <div className="set-row-ctrl">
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
                  <div className="set-row-main">
                    <div className="set-row-lbl">{t('quotaAlertQuietStart')} / {t('quotaAlertQuietEnd')}</div>
                  </div>
                  <div className="set-row-ctrl" style={{ flexWrap: 'wrap' }}>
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
                  <div className="set-row-main">
                    <div className="set-row-lbl">{t('quotaAlertCriticalBypassDnd')}</div>
                  </div>
                  <div className="set-row-ctrl">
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
              <div className="set-row-block">
                <div className="set-row-main">
                  <div className="set-row-lbl">{t('quotaAlertAccountAliases')}</div>
                  <div className="set-row-sub">{t('quotaAlertAccountAliasesHint')}</div>
                </div>
                {aliasTargets.map((target) => (
                  <div key={target.key} style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                    <span className="set-row-sub" style={{ minWidth: 120 }}>{target.label}</span>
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

            <div className="set-row">
              <div className="set-row-main">
                <div className="set-row-lbl">{t('quotaAlertTestPush')}</div>
              </div>
              <div className="set-row-ctrl">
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
