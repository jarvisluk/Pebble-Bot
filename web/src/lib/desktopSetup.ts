export interface JoinCompatReport {
  status?: string;
  severity?: string;
  reason?: string;
  localApp?: string;
  remoteApp?: string;
  localVersion?: string;
  remoteVersion?: string;
  localProtocol?: number;
  remoteProtocol?: number;
  requiredVersion?: string;
  missingCapabilities?: string[];
  canPair?: boolean;
  updateTarget?: string;
}

export type TranslateFn = (key: string, vars?: Record<string, string | number>) => string;

export function formatJoinCompatWarning(compat: JoinCompatReport | null | undefined, t: TranslateFn): string {
  if (!compat || !compat.status || compat.status === 'compatible' || compat.severity === 'none') {
    return '';
  }
  const required = (compat.requiredVersion || '').trim();
  const localVer = (compat.localVersion || '').trim();
  const remoteVer = (compat.remoteVersion || '').trim();
  switch (compat.reason) {
    case 'local_version_too_old':
    case 'local_version_older':
      if (required) {
        return t('desktopSetupCompatLocalOld', { local: localVer || '?', required });
      }
      return t('desktopSetupCompatGeneric');
    case 'peer_version_too_old':
    case 'peer_version_older':
      if (required) {
        return t('desktopSetupCompatPeerOld', { remote: remoteVer || '?', required });
      }
      return t('desktopSetupCompatGeneric');
    case 'protocol_mismatch':
      return t('desktopSetupCompatProtocol', {
        local: compat.localProtocol ?? '?',
        remote: compat.remoteProtocol ?? '?',
      });
    case 'missing_features':
    case 'cross_app':
      if (Array.isArray(compat.missingCapabilities) && compat.missingCapabilities.length > 0) {
        return t('desktopSetupCompatMissingFeatures', { features: compat.missingCapabilities.join(', ') });
      }
      return t('desktopSetupCompatGeneric');
    default:
      return t('desktopSetupCompatGeneric');
  }
}
