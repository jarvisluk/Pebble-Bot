import React, { useMemo, useState } from 'react';
import type { ConfirmOptions, NodeInfo, ResolvedLang, ServerInfo, SettingsData } from '../../types';
import { CLIENT_PROTOCOL } from '../../lib/api';
import { diagLogger } from '../../lib/diagnosticsLogger';
import { translate } from '../../lib/i18n';
import { CacheWindowsCard, type CacheProbeEvent } from './CacheWindowsCard';
import { ConfigSnapshotsSection } from './ConfigSnapshotsSection';
import { ContextReceiptsCard } from './ContextReceiptsCard';
import { DiagnosticsLogsModal } from './DiagnosticsLogsModal';
import { HarnessEvalCard } from './HarnessEvalCard';

export type DiagnosticsSubTab = 'logs' | 'cache' | 'eval';

interface DeveloperDiagTabProps {
  active: boolean;
  subTab?: DiagnosticsSubTab;
  onSubTabChange?: (sub: DiagnosticsSubTab) => void;
  settings: SettingsData | null;
  serverInfo: ServerInfo | null;
  nodes: NodeInfo[];
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  cacheProbeEvent: CacheProbeEvent | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onReloadSettings: (fresh?: boolean) => Promise<SettingsData>;
  onReloadBots: () => Promise<void>;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
}

export const DeveloperDiagTab: React.FC<DeveloperDiagTabProps> = ({
  active,
  subTab: controlledSubTab,
  onSubTabChange,
  settings,
  serverInfo,
  nodes,
  models,
  modelNames = {},
  cacheProbeEvent,
  lang,
  onToast,
  onConfirm,
  onReloadSettings,
  onReloadBots,
  onLoadModels,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [localSubTab, setLocalSubTab] = useState<DiagnosticsSubTab>('logs');
  const subTab = controlledSubTab ?? localSubTab;
  const setSubTab = (next: DiagnosticsSubTab) => {
    setLocalSubTab(next);
    onSubTabChange?.(next);
  };

  const selfHostId = (serverInfo?.hostId || settings?.node?.id || '').trim();
  const selfHostName = (settings?.node?.name || settings?.onboarding?.deviceName || selfHostId || t('devicesCurrentConnectedBadge')).trim();

  const hostOptions = useMemo(() => {
    const out: Array<{ id: string; name: string; offline: boolean; isSelf: boolean }> = [];
    const seen = new Set<string>();
    if (selfHostId) {
      seen.add(selfHostId);
      out.push({ id: selfHostId, name: selfHostName, offline: false, isSelf: true });
    }
    for (const n of nodes) {
      const id = (n.id || '').trim();
      if (!id || seen.has(id)) continue;
      seen.add(id);
      out.push({
        id,
        name: (n.name || n.hostname || id).trim(),
        offline: !n.connected,
        isSelf: id === selfHostId,
      });
    }
    return out;
  }, [nodes, selfHostId, selfHostName]);

  const [selectedHostId, setSelectedHostId] = useState<string>('');
  const effectiveHost = useMemo(() => {
    if (selectedHostId) {
      const match = hostOptions.find((h) => h.id === selectedHostId);
      if (match) return match;
    }
    return hostOptions[0] || { id: selfHostId, name: selfHostName, offline: false, isSelf: true };
  }, [hostOptions, selectedHostId, selfHostId, selfHostName]);

  const [diagOpen, setDiagOpen] = useState(false);
  const [diagUploading, setDiagUploading] = useState(false);
  const canDebugLogs = !serverInfo || (serverInfo.capabilities || []).includes('debug.logs');

  const serverVersionText = serverInfo?.version
    ? serverInfo.commit && serverInfo.commit !== 'unknown'
      ? `${serverInfo.version} (${serverInfo.commit.slice(0, 8)})`
      : serverInfo.version
    : '—';

  return (
    <div id="sTabDiagnostics" className="tab-pane tab-anim">
      <p className="set-scope-hint">{t('diagScopeHint')}</p>

      <div className="set-sub-bar" role="tablist" aria-label={t('tabDeveloperDiag')}>
        <button
          type="button"
          id="sDiagSubLogs"
          role="tab"
          aria-selected={subTab === 'logs'}
          className={`set-sub-btn${subTab === 'logs' ? ' on' : ''}`}
          onClick={() => setSubTab('logs')}
        >
          {t('diagSubLogs')}
        </button>
        <button
          type="button"
          id="sDiagSubCache"
          role="tab"
          aria-selected={subTab === 'cache'}
          className={`set-sub-btn${subTab === 'cache' ? ' on' : ''}`}
          onClick={() => setSubTab('cache')}
        >
          {t('diagSubCache')}
        </button>
        <button
          type="button"
          id="sDiagSubEval"
          role="tab"
          aria-selected={subTab === 'eval'}
          className={`set-sub-btn${subTab === 'eval' ? ' on' : ''}`}
          onClick={() => setSubTab('eval')}
        >
          {t('diagSubEval')}
        </button>
      </div>

      {subTab === 'logs' && (
        <>
          <div className="set-group">
            <div className="set-group-hd">
              <h2>{t('diagSystemInfoSection')}</h2>
            </div>
            <section className="set-card set-card-rows">
              {hostOptions.length > 1 && (
                <div className="set-row">
                  <div className="set-row-main">
                    <label htmlFor="sDiagTargetHost" className="set-row-lbl">{t('diagTargetHostLabel')}</label>
                  </div>
                  <div className="set-row-ctrl">
                    <select
                      id="sDiagTargetHost"
                      value={effectiveHost.id}
                      onChange={(e) => setSelectedHostId(e.target.value)}
                    >
                      {hostOptions.map((h) => (
                        <option key={h.id} value={h.id}>
                          {h.name}{h.isSelf ? ` (${t('devicesCurrentConnectedBadge')})` : h.offline ? ` (${t('offline')})` : ''}
                        </option>
                      ))}
                    </select>
                  </div>
                </div>
              )}
              <div className="set-row">
                <span className="set-row-lbl">{t('appVersionLbl')}</span>
                <span className="set-row-val">{__PEBBLE_APP_VERSION__}</span>
              </div>
              <div className="set-row">
                <span className="set-row-lbl">{t('clientVersionLbl')}</span>
                <span className="set-row-val">v{CLIENT_PROTOCOL}</span>
              </div>
              <div className="set-row">
                <span className="set-row-lbl">{t('serverVersionLbl')}</span>
                <span className="set-row-val">{serverVersionText}</span>
              </div>
            </section>
          </div>

          {canDebugLogs && (
            <div className="set-group">
              <div className="set-group-hd">
                <h2>{t('debugLogsSection')}</h2>
              </div>
              <section className="set-card set-card-rows">
                <div className="set-row">
                  <div className="set-row-main">
                    <span className="set-row-lbl">{t('debugLogsSection')}</span>
                    <span className="set-row-sub">{t('debugLogsDesc')}</span>
                  </div>
                  <div className="set-row-ctrl">
                    <button type="button" className="mp" onClick={() => setDiagOpen(true)}>
                      {t('debugLogsOpenBtn')}
                    </button>
                    <button
                      type="button"
                      className="mp"
                      disabled={diagUploading}
                      onClick={async () => {
                        setDiagUploading(true);
                        try {
                          const n = await diagLogger.flushNow(true);
                          onToast(t('debugLogsUploaded', { n }));
                        } finally {
                          setDiagUploading(false);
                        }
                      }}
                    >
                      {t('debugLogsUploadBtn')}
                    </button>
                  </div>
                </div>
              </section>
              <DiagnosticsLogsModal
                open={diagOpen}
                lang={lang}
                canSync={canDebugLogs}
                initialSourceId={effectiveHost.id}
                onClose={() => setDiagOpen(false)}
                onToast={onToast}
              />
            </div>
          )}

          <ConfigSnapshotsSection
            peerId={effectiveHost.id}
            readOnly={effectiveHost.offline}
            lang={lang}
            onToast={onToast}
            onConfirm={onConfirm}
            onReloadSettings={onReloadSettings}
            onReloadBots={onReloadBots}
          />
        </>
      )}

      {subTab === 'cache' && (
        <>
          <CacheWindowsCard
            active={active && subTab === 'cache'}
            settings={settings}
            models={models}
            modelNames={modelNames}
            lang={lang}
            cacheProbeEvent={cacheProbeEvent}
            onToast={onToast}
            onConfirm={onConfirm}
            onLoadModels={onLoadModels}
          />
          <ContextReceiptsCard active={active && subTab === 'cache'} lang={lang} onToast={onToast} />
        </>
      )}

      {subTab === 'eval' && (
        <HarnessEvalCard active={active && subTab === 'eval'} settings={settings} lang={lang} />
      )}
    </div>
  );
};
