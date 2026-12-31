import React, { useCallback, useEffect, useState } from 'react';
import type { ResolvedLang } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';

interface MCPServerSummary {
  id: string;
  endpointKey?: string;
  canonicalEndpoint?: string;
  perHostCredential?: boolean;
  nodeId: string;
  sourceNode: string;
  serverId: string;
  serverName: string;
  sourceHarness?: string;
  identityId?: string;
  identityLabel?: string;
  toolCount: number;
  status: string;
  allowed: boolean;
  denied: boolean;
  availableNodes?: string[];
  remoteBlocked?: boolean;
}

interface MCPServersResp {
  servers?: MCPServerSummary[];
}

export const MCPServersSection: React.FC<{
  lang: ResolvedLang;
  onToast: (msg: string) => void;
}> = ({ lang, onToast }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [servers, setServers] = useState<MCPServerSummary[]>([]);
  const [loading, setLoading] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const resp = await api<MCPServersResp>('/api/mcp/servers');
      setServers(resp.servers || []);
    } catch {
      setServers([]);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const toggle = async (srv: MCPServerSummary, enabled: boolean) => {
    setBusyId(srv.id);
    const displayName = srv.serverName || srv.serverId;
    try {
      const resp = await api<MCPServersResp>('/api/mcp/servers', {
        method: 'PATCH',
        body: {
          endpointKey: srv.endpointKey || undefined,
          serverName: displayName,
          serverId: srv.serverId || undefined,
          enabled,
        },
      });
      setServers(resp.servers || []);
      onToast(t(enabled ? 'mcpServerEnabledToast' : 'mcpServerDisabledToast', { name: displayName }));
    } catch {
      onToast(t('mcpServersUpdateFailed'));
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="set-group">
      <div className="set-group-hd set-row-between">
        <span>{t('mcpServersTitle')}</span>
        <button
          type="button"
          className="btn-link"
          onClick={() => void load()}
          disabled={loading}
        >
          {t('mcpServersRefreshBtn')}
        </button>
      </div>
      <section className="set-card">
        {servers.length === 0 ? (
          <div className="set-row">
            <span className="set-row-sub">{t('mcpServersEmpty')}</span>
          </div>
        ) : (
          servers.map((srv) => {
            const nodesText = (srv.availableNodes && srv.availableNodes.length > 0
              ? srv.availableNodes
              : [srv.sourceNode || srv.nodeId]
            ).join(', ');
            const sourceParts = [srv.sourceNode || srv.nodeId, srv.sourceHarness].filter(Boolean).join(' · ');
            return (
              <div className="set-row" key={srv.id}>
                <div className="set-row-info">
                  <div className="set-row-title-wrap">
                    <span className="set-row-lbl">{srv.serverName || srv.serverId}</span>
                    {srv.remoteBlocked && (
                      <span className="set-pill">{t('mcpServersRemoteBlocked')}</span>
                    )}
                    {srv.toolCount > 0 && (
                      <span className="set-row-val">
                        {t('mcpServersToolsCount', { count: srv.toolCount })}
                      </span>
                    )}
                  </div>
                  <div className="set-row-sub">
                    {t('mcpServersSourceLbl', { source: sourceParts })}
                    {' · '}
                    {t('mcpServersIdentityLbl', { identity: srv.identityLabel || srv.identityId || 'default' })}
                    {srv.availableNodes && srv.availableNodes.length > 1
                      ? ` · ${t('mcpServersNodesLbl', { nodes: nodesText })}`
                      : ''}
                  </div>
                </div>
                <label className="set-switch">
                  <input
                    type="checkbox"
                    checked={Boolean(srv.allowed && !srv.denied)}
                    disabled={busyId === srv.id}
                    onChange={(e) => void toggle(srv, e.target.checked)}
                  />
                  <span className="set-switch-track" />
                </label>
              </div>
            );
          })
        )}
      </section>
      <p className="set-group-ft">{t('mcpServersDesc')}</p>
    </div>
  );
};
