import type { VaultImportFormat, VaultImportResult, VaultImportSource } from '../types';

export type VaultImportTab = 'apple' | 'browser' | 'file' | 'developer';

export interface VaultImportPreviewSummary {
  total: number;
  newCount: number;
  enrichedCount: number;
  identicalCount: number;
  conflictCount: number;
}

const BROWSER_ERROR_I18N: Record<string, string> = {
  browser_keychain_denied: 'vaultBrowserErrKeychainDenied',
  browser_keychain_locked: 'vaultBrowserErrKeychainLocked',
  browser_keychain_not_found: 'vaultBrowserErrKeychainNotFound',
  browser_app_bound_encryption: 'vaultBrowserErrAppBound',
  browser_not_found: 'vaultBrowserErrNotFound',
  browser_profile_not_found: 'vaultBrowserErrProfileNotFound',
  browser_unsupported_os: 'vaultBrowserErrUnsupportedOS',
  browser_decrypt_failed: 'vaultBrowserErrDecryptFailed',
};

export function extractApiErrorCode(err: unknown): string {
  if (!err || typeof err !== 'object') return '';
  const code = (err as { code?: unknown }).code;
  return typeof code === 'string' ? code.trim().toLowerCase() : '';
}

export function formatVaultBrowserImportError(
  err: unknown,
  t: (k: string, vars?: Record<string, string | number>) => string,
  ownerAuthFallback: (e: unknown) => string,
): string {
  const code = extractApiErrorCode(err);
  const key = BROWSER_ERROR_I18N[code];
  if (key) return t(key);
  return ownerAuthFallback(err);
}

export function summarizeVaultImportPreview(preview: VaultImportResult): VaultImportPreviewSummary {
  let newCount = 0;
  let enrichedCount = 0;
  let identicalCount = 0;
  let conflictCount = 0;
  if (Array.isArray(preview.preview) && preview.preview.length > 0) {
    for (const item of preview.preview) {
      const st = (item.matchStatus || (item.conflict ? 'conflict' : 'new')).toLowerCase();
      if (st === 'identical') identicalCount += 1;
      else if (st === 'enrichable' || st === 'enriched') enrichedCount += 1;
      else if (st === 'conflict') conflictCount += 1;
      else newCount += 1;
    }
  } else {
    newCount = preview.added || 0;
    enrichedCount = preview.enriched || 0;
    identicalCount = preview.identical || 0;
    conflictCount = preview.conflicts || 0;
  }
  return {
    total: preview.total || newCount + enrichedCount + identicalCount + conflictCount,
    newCount,
    enrichedCount,
    identicalCount,
    conflictCount,
  };
}

export function resolveVaultImportParams(
  tab: VaultImportTab,
  fileSource: VaultImportSource,
  devFormat: 'pebble_vault' | 'dotenv' | 'ssh_key',
): { format?: VaultImportFormat; source?: VaultImportSource } {
  switch (tab) {
    case 'apple':
      return { format: undefined, source: 'icloud' };
    case 'browser':
      return { format: 'csv', source: fileSource === 'edge' ? 'edge' : 'chrome' };
    case 'developer':
      return { format: devFormat, source: undefined };
    case 'file':
    default:
      return {
        format: undefined,
        source: fileSource === 'auto' ? undefined : fileSource,
      };
  }
}
