import React, { useEffect, useState } from 'react';
import type { ResolvedLang, RuntimePreflightResult } from '../../types';
import { fetchBotPreflight, runBotBootstrap } from '../../lib/apiExtra';
import { translate } from '../../lib/i18n';

export function normalizeBinList(bins?: readonly string[]): string[] {
  if (!bins || bins.length === 0) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of bins) {
    const v = raw.trim();
    if (!v || seen.has(v)) continue;
    seen.add(v);
    out.push(v);
  }
  return out;
}

export function parseBinsCSV(raw: string): string[] {
  if (!raw.trim()) return [];
  return normalizeBinList(raw.split(','));
}

export function formatBinsCSV(bins?: readonly string[]): string {
  return normalizeBinList(bins).join(', ');
}

export function areBinsEqual(a?: readonly string[], b?: readonly string[]): boolean {
  const na = normalizeBinList(a);
  const nb = normalizeBinList(b);
  if (na.length !== nb.length) return false;
  for (let i = 0; i < na.length; i += 1) {
    if (na[i] !== nb[i]) return false;
  }
  return true;
}

interface BotRuntimeEnvSectionProps {
  open: boolean;
  botId: string;
  requiresBinsText: string;
  setupCommand: string;
  lang: ResolvedLang;
  disabled?: boolean;
  onChangeRequiresBins: (next: string) => void;
  onChangeSetupCommand: (next: string) => void;
  onToast: (msg: string) => void;
}

export const BotRuntimeEnvSection: React.FC<BotRuntimeEnvSectionProps> = ({
  open,
  botId,
  requiresBinsText,
  setupCommand,
  lang,
  disabled = false,
  onChangeRequiresBins,
  onChangeSetupCommand,
  onToast,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [preflight, setPreflight] = useState<RuntimePreflightResult | null>(null);
  const [bootstrapping, setBootstrapping] = useState(false);
  const [bootErr, setBootErr] = useState('');

  const loadPreflight = async () => {
    if (!botId) return;
    try {
      const res = await fetchBotPreflight(botId);
      setPreflight(res);
    } catch {}
  };

  useEffect(() => {
    if (!open || !botId) return;
    setBootErr('');
    void loadPreflight();
  }, [open, botId]);

  const handleBootstrap = async () => {
    if (!botId || bootstrapping) return;
    setBootstrapping(true);
    setBootErr('');
    try {
      const cmd = setupCommand.trim();
      await runBotBootstrap(botId, { force: true, setupCommand: cmd || undefined });
      onToast(t('runtimeBootstrapDone'));
      await loadPreflight();
    } catch (err) {
      if (err instanceof Error && err.message !== 'unauthorized') {
        setBootErr(err.message);
      }
    } finally {
      setBootstrapping(false);
    }
  };

  const canBootstrap = Boolean(setupCommand.trim() || preflight?.effectiveSetupCommand);
  const missingBins = preflight?.missingBins || [];
  const missingEnv = preflight?.missingEnvRefs || [];

  return (
    <div id="pRuntimeEnv" className="bot-proj-sec">
      <div className="sec row-between">
        <span>{t('runtimeEnvTitle')}</span>
        <div className="row-inline-sm">
          {preflight && (
            <span className={`mp ${preflight.ready ? 'ok' : 'bad'}`}>
              {preflight.ready
                ? t('runtimePreflightReady')
                : missingBins.length > 0
                  ? t('runtimePreflightMissingBins', { bins: missingBins.join(', ') })
                  : missingEnv.length > 0
                    ? t('runtimePreflightMissingEnv', { refs: missingEnv.join(', ') })
                    : t('runtimePreflightBootstrapPending')}
            </span>
          )}
          {canBootstrap && (
            <button
              type="button"
              id="pRuntimeBootstrapBtn"
              className="mp"
              disabled={disabled || bootstrapping}
              onClick={() => void handleBootstrap()}
            >
              {bootstrapping ? t('runtimeBootstrapRunning') : t('runtimeBootstrapBtn')}
            </button>
          )}
        </div>
      </div>
      <div className="bot-proj-box">
        <div className="bot-proj-hint">{t('runtimeEnvHint')}</div>
        <div className="fld">
          <label htmlFor="pRequiresBins">{t('rtRequiresBins')} <em>{t('rtOptional')}</em></label>
          <input
            id="pRequiresBins"
            className="mono"
            placeholder={t('rtRequiresBinsPh')}
            value={requiresBinsText}
            disabled={disabled}
            onChange={(e) => onChangeRequiresBins(e.target.value)}
          />
        </div>
        <div className="fld">
          <label htmlFor="pSetupCommand">{t('rtSetupCommand')} <em>{t('rtOptional')}</em></label>
          <input
            id="pSetupCommand"
            className="mono"
            placeholder={t('rtSetupCommandPh')}
            value={setupCommand}
            disabled={disabled}
            onChange={(e) => onChangeSetupCommand(e.target.value)}
          />
        </div>
        {bootErr && <div className="msg-err">{bootErr}</div>}
      </div>
    </div>
  );
};
