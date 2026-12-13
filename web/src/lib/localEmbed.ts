import type {
  LocalEmbedInstallState,
  LocalEmbedModelInfo,
  MemoryEmbeddingConfig,
  MemorySemanticStatus,
  MeshEmbedPeerInfo,
} from '../types';

export type MemoryEmbedMode = 'off' | 'local' | 'custom';

export const DEFAULT_LOCAL_EMBED_MODEL = 'embeddinggemma-300m';
export const DEFAULT_LOCAL_EMBED_IDLE_SEC = 300;
export const MAX_LOCAL_EMBED_IDLE_SEC = 3600;

const MIB = 1024 * 1024;

export function resolveMemoryEmbedMode(cfg?: MemoryEmbeddingConfig | null): MemoryEmbedMode {
  if (!cfg?.enabled) return 'off';
  return cfg.provider === 'local' ? 'local' : 'custom';
}

export function formatApproxSizeMB(bytes?: number): string {
  if (typeof bytes !== 'number' || !Number.isFinite(bytes) || bytes <= 0) return '';
  const mb = bytes / MIB;
  if (mb < 10) return `~${mb.toFixed(1)} MB`;
  return `~${Math.round(mb)} MB`;
}

export function formatContextLen(tokens?: number): string {
  if (typeof tokens !== 'number' || !Number.isFinite(tokens) || tokens <= 0) return '';
  if (tokens >= 1024 && tokens % 1024 === 0) return `${tokens / 1024}K`;
  if (tokens >= 1000) return `${Math.round(tokens / 1000)}K`;
  return String(Math.round(tokens));
}

export function formatLocalModelSpecs(
  model: Pick<LocalEmbedModelInfo, 'sizeBytes' | 'dims' | 'contextLen'>
): string {
  const parts: string[] = [];
  const size = formatApproxSizeMB(model.sizeBytes);
  if (size) parts.push(size);
  if (typeof model.dims === 'number' && model.dims > 0) {
    parts.push(`${model.dims}d`);
  }
  const ctx = formatContextLen(model.contextLen);
  if (ctx) parts.push(ctx);
  return parts.join(' · ');
}

export function formatInstallByteProgress(done?: number, total?: number): string {
  if (typeof total !== 'number' || !Number.isFinite(total) || total <= 0) return '';
  const safeDone =
    typeof done === 'number' && Number.isFinite(done) ? Math.max(0, Math.min(done, total)) : 0;
  const totalMb = total / MIB;
  const doneMb = safeDone / MIB;
  if (totalMb < 20) {
    return `${doneMb.toFixed(1)} / ${totalMb.toFixed(1)} MB`;
  }
  return `${Math.round(doneMb)} / ${Math.round(totalMb)} MB`;
}

export function calcInstallProgressPercent(
  install?: LocalEmbedInstallState | null
): number | null {
  if (!install?.active) return null;
  if (install.stage !== 'runtime' && install.stage !== 'model') return null;
  const total = install.bytesTotal;
  if (typeof total !== 'number' || !Number.isFinite(total) || total <= 0) return null;
  const done =
    typeof install.bytesDone === 'number' && Number.isFinite(install.bytesDone)
      ? Math.max(0, install.bytesDone)
      : 0;
  return Math.max(0, Math.min(100, Math.round((done / total) * 100)));
}

export function localEmbedStageKey(stage?: string): string | null {
  switch (stage) {
    case 'runtime':
      return 'memLocalStage_runtime';
    case 'extracting':
      return 'memLocalStage_extracting';
    case 'model':
      return 'memLocalStage_model';
    case 'verifying':
      return 'memLocalStage_verifying';
    case 'indexing':
      return 'memLocalStage_indexing';
    default:
      return null;
  }
}

export function isSemanticReady(semantic?: MemorySemanticStatus | null): boolean {
  return Boolean(semantic?.active || (semantic?.enabled && semantic?.modelReady));
}

export function allRemoteMeshEmbedPeers(semantic?: MemorySemanticStatus | null): MeshEmbedPeerInfo[] {
  return (semantic?.meshPeers || []).filter(
    (peer) => !peer.isLocal && Array.isArray(peer.models) && peer.models.length > 0
  );
}

export function remoteMeshPeersForModel(
  semantic: MemorySemanticStatus | null | undefined,
  modelId: string
): MeshEmbedPeerInfo[] {
  const want = modelId.trim().toLowerCase();
  if (!want) return [];
  return allRemoteMeshEmbedPeers(semantic).filter((peer) =>
    (peer.models || []).some((m) => m.trim().toLowerCase() === want)
  );
}

export function isSemanticWaiting(semantic?: MemorySemanticStatus | null): boolean {
  return Boolean(semantic?.enabled && !isSemanticReady(semantic));
}

export function isBuiltinModelSelected(
  semantic: MemorySemanticStatus | null | undefined,
  modelId: string
): boolean {
  if (!semantic?.enabled) return false;
  if ((semantic.provider || '').trim().toLowerCase() !== 'local') return false;
  return (semantic.model || '').trim().toLowerCase() === modelId.trim().toLowerCase();
}

export function installedDeviceLabelsForModel(
  semantic: MemorySemanticStatus | null | undefined,
  modelId: string,
  isLocalReady: boolean,
  thisDeviceLabel: string
): string[] {
  const out: string[] = [];
  if (isLocalReady && thisDeviceLabel) {
    out.push(thisDeviceLabel);
  }
  for (const peer of remoteMeshPeersForModel(semantic, modelId)) {
    const label = (peer.name || peer.peerId || '').trim();
    if (label && !out.includes(label)) {
      out.push(label);
    }
  }
  return out;
}

export function formatSemanticBadgeLabel(
  semantic: MemorySemanticStatus | null | undefined,
  t: (k: string, vars?: Record<string, string | number>) => string
): string {
  if (isSemanticWaiting(semantic)) return t('memSemanticWaiting');
  if (!isSemanticReady(semantic)) return t('memSemanticOff');
  if ((semantic?.provider || '').toLowerCase() === 'local') {
    if (semantic?.routePeerName && !semantic.routeIsLocal) {
      return t('memSemanticOnPeer', { peer: semantic.routePeerName });
    }
    if (semantic?.routeIsLocal) {
      return t('memSemanticOnLocal');
    }
  }
  return t('memSemanticOn');
}
