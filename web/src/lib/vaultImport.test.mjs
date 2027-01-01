import assert from 'node:assert/strict';
import test from 'node:test';
import {
  formatVaultBrowserImportError,
  resolveVaultImportParams,
  summarizeVaultImportPreview,
} from './vaultImport.ts';

test('formatVaultBrowserImportError maps structured browser error codes to i18n keys', () => {
  const t = (k) => `i18n:${k}`;
  const fallback = (e) => `fallback:${e.message}`;

  assert.equal(
    formatVaultBrowserImportError({ code: 'browser_keychain_denied', message: 'denied' }, t, fallback),
    'i18n:vaultBrowserErrKeychainDenied',
  );
  assert.equal(
    formatVaultBrowserImportError({ code: 'browser_app_bound_encryption', message: 'v20' }, t, fallback),
    'i18n:vaultBrowserErrAppBound',
  );
  assert.equal(
    formatVaultBrowserImportError({ code: 'browser_keychain_locked', message: 'locked' }, t, fallback),
    'i18n:vaultBrowserErrKeychainLocked',
  );
  assert.equal(
    formatVaultBrowserImportError(new Error('other error'), t, fallback),
    'fallback:other error',
  );
});

test('summarizeVaultImportPreview counts new, enrichable, identical, and conflict rows accurately', () => {
  const summary = summarizeVaultImportPreview({
    detectedFormat: 'browser',
    dryRun: true,
    total: 4,
    added: 1,
    updated: 0,
    skipped: 0,
    conflicts: 1,
    identical: 1,
    enriched: 1,
    preview: [
      { title: 'GitHub', kind: 'website_login', conflict: false, matchStatus: 'new' },
      { title: 'Linear', kind: 'website_login', conflict: false, matchStatus: 'enrichable' },
      { title: 'Stripe', kind: 'website_login', conflict: false, matchStatus: 'identical' },
      { title: 'AWS', kind: 'website_login', conflict: true, matchStatus: 'conflict' },
    ],
  });
  assert.deepEqual(summary, {
    total: 4,
    newCount: 1,
    enrichedCount: 1,
    identicalCount: 1,
    conflictCount: 1,
  });
});

test('resolveVaultImportParams maps source tabs cleanly', () => {
  assert.deepEqual(resolveVaultImportParams('apple', 'auto', 'pebble_vault'), {
    format: undefined,
    source: 'icloud',
  });
  assert.deepEqual(resolveVaultImportParams('developer', 'auto', 'dotenv'), {
    format: 'dotenv',
    source: undefined,
  });
  assert.deepEqual(resolveVaultImportParams('file', '1password', 'pebble_vault'), {
    format: undefined,
    source: '1password',
  });
});
