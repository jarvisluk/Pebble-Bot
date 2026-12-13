import React from 'react';
import type { MeshStatus, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';

interface PeerMeshStatusCardProps {
  mesh: MeshStatus | null;
  lang: ResolvedLang;
}

export const PeerMeshStatusCard: React.FC<PeerMeshStatusCardProps> = ({ mesh, lang }) => {
  if (!mesh) return null;
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const connectedPeers = mesh.connectedPeers || [];
  const badgeClass = mesh.error ? ' bad' : mesh.enabled ? ' ok' : '';

  return (
    <section className="set-card" id="peerMeshBox">
      <div className="set-card-hd">
        <h2>{t('networkMeshTitle')}</h2>
        <span id="peerMeshState" className={`mp${badgeClass}`}>
          {mesh.enabled ? t('enabled') : t('disabled')}
        </span>
      </div>
      <div className="set-kv-list">
        <div className="set-kv-row">
          <span>{t('networkMeshPeerId')}</span>
          <span id="peerMeshId" className="mesh-peer-id" title={mesh.peerId || undefined}>
            {mesh.peerId || '—'}
          </span>
        </div>
        <div className="set-kv-row">
          <span>{t('networkMeshConnectedPeers')}</span>
          <span
            id="peerMeshPeersCount"
            title={connectedPeers.length > 0 ? connectedPeers.join(', ') : undefined}
          >
            {connectedPeers.length}
          </span>
        </div>
        <div className="set-kv-row">
          <span>{t('networkMeshEventLogSync')}</span>
          <span id="peerMeshEventLogCount">{mesh.eventLogCount ?? 0}</span>
        </div>
      </div>
      {mesh.error && <div className="msg-err">{mesh.error}</div>}
    </section>
  );
};
