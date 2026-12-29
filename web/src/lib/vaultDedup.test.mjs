import test from 'node:test';
import assert from 'node:assert/strict';
import { APIError } from './api.ts';
import {
  buildInitialFieldSelections,
  canSelectForManualMerge,
  effectiveVaultSubkind,
  formatRefMigrationParts,
  formatVaultDedupError,
  formatVaultFieldLabel,
  formatVaultMatchReason,
  lockedProtectedWinnerId,
  parseVaultDuplicateError,
  pickDefaultWinnerId,
} from './vaultDedup.ts';

function makeItem(overrides = {}) {
  return {
    id: 'vlt_1',
    kind: 'website_login',
    title: 'GitHub',
    autoApprove: true,
    hasTotp: false,
    hasNote: false,
    keyId: 'k1',
    pqProtected: true,
    usageCount: 0,
    createdAt: '2026-12-29T00:00:00Z',
    updatedAt: '2026-12-29T00:00:00Z',
    ...overrides,
  };
}

const mockT = (k, vars) => {
  if (!vars) return k;
  return `${k}(${Object.entries(vars)
    .map(([a, b]) => `${a}=${b}`)
    .join(',')})`;
};

test('effectiveVaultSubkind normalizes system_key subkinds and ignores other kinds', () => {
  assert.equal(effectiveVaultSubkind({ kind: 'system_key', subkind: 'os_password' }), 'os_password');
  assert.equal(effectiveVaultSubkind({ kind: 'system_key', subkind: 'api_env' }), 'api_env');
  assert.equal(effectiveVaultSubkind({ kind: 'system_key' }), 'api_env');
  assert.equal(effectiveVaultSubkind({ kind: 'website_login', subkind: 'os_password' }), '');
});

test('canSelectForManualMerge enforces same kind/subkind and system-managed slot rules', () => {
  const loginA = makeItem({ id: 'vlt_a', kind: 'website_login' });
  const loginB = makeItem({ id: 'vlt_b', kind: 'website_login' });
  const sshA = makeItem({ id: 'vlt_ssh', kind: 'ssh_key' });
  const envA = makeItem({ id: 'vlt_env_a', kind: 'system_key', subkind: 'api_env' });
  const envB = makeItem({ id: 'vlt_env_b', kind: 'system_key', subkind: 'api_env' });
  const osA = makeItem({ id: 'vlt_os', kind: 'system_key', subkind: 'os_password' });

  assert.deepEqual(canSelectForManualMerge(loginB, [loginA]), { allowed: true });
  assert.deepEqual(canSelectForManualMerge(sshA, [loginA]), { allowed: false, reason: 'cross_kind' });
  assert.deepEqual(canSelectForManualMerge(osA, [envA]), { allowed: false, reason: 'cross_kind' });

  // Different protected system slots cannot be merged together.
  assert.deepEqual(
    canSelectForManualMerge(envB, [envA], { vlt_env_a: 'background_model', vlt_env_b: 'voice_asr' }),
    { allowed: false, reason: 'protected_conflict' }
  );
  // Same named config slot IS allowed (with explicit confirmation in preview/merge).
  assert.deepEqual(
    canSelectForManualMerge(envB, [envA], { vlt_env_a: 'background_model', vlt_env_b: 'background_model' }),
    { allowed: true }
  );
  // Generic managed:* items cannot be merged together.
  assert.deepEqual(
    canSelectForManualMerge(envB, [envA], { vlt_env_a: 'managed:vlt_env_a', vlt_env_b: 'managed:vlt_env_b' }),
    { allowed: false, reason: 'protected_conflict' }
  );
});

test('pickDefaultWinnerId prioritizes protected item, then recommended winner, then ref count', () => {
  const a = makeItem({ id: 'vlt_a' });
  const b = makeItem({ id: 'vlt_b' });
  assert.equal(pickDefaultWinnerId([a, b], 'vlt_b', { vlt_a: 'background_model' }, { vlt_b: 5 }), 'vlt_a');
  assert.equal(lockedProtectedWinnerId([a, b], { vlt_a: 'background_model' }), 'vlt_a');
  assert.equal(pickDefaultWinnerId([a, b], 'vlt_b', {}, { vlt_a: 3, vlt_b: 1 }), 'vlt_b');
  assert.equal(pickDefaultWinnerId([a, b], undefined, {}, { vlt_a: 1, vlt_b: 4 }), 'vlt_b');
});

test('parseVaultDuplicateError parses 409 vault_duplicate_detected payload', () => {
  const cand = {
    existing: makeItem({ id: 'vlt_ex', title: 'GitHub Main' }),
    matchStatus: 'conflict',
    matchReason: 'same_domain_and_username',
    conflictFields: ['password'],
  };
  const err = new APIError('Duplicate detected', 409, 'vault_duplicate_detected', undefined, undefined, {
    payload: {
      code: 'vault_duplicate_detected',
      error: 'Duplicate detected',
      matchStatus: 'conflict',
      recommendedAction: 'update_overwrite',
      candidates: [cand],
    },
  });
  const parsed = parseVaultDuplicateError(err);
  assert.ok(parsed);
  assert.equal(parsed.matchStatus, 'conflict');
  assert.equal(parsed.recommendedAction, 'update_overwrite');
  assert.equal(parsed.candidates.length, 1);
  assert.equal(parsed.candidates[0].existing.id, 'vlt_ex');

  assert.equal(parseVaultDuplicateError(new APIError('other', 409, 'already_resolved')), null);
  assert.equal(parseVaultDuplicateError(new Error('plain')), null);
});

test('buildInitialFieldSelections, labels, reasons, errors, and ref migrations format cleanly', () => {
  const sel = buildInitialFieldSelections([
    { field: 'password', sensitive: true, conflict: true, valuesByItemId: { a: '***', b: '***' }, defaultSource: 'b' },
    { field: 'note', sensitive: false, conflict: true, valuesByItemId: { a: 'x', b: 'y' } },
    { field: 'totpSecret', sensitive: true, conflict: false, valuesByItemId: { a: '', b: '***' } },
  ]);
  assert.deepEqual(sel, { password: 'b' });

  assert.equal(formatVaultFieldLabel('env:OPENAI_API_KEY', mockT), 'vaultDiffFieldEnvKey(key=OPENAI_API_KEY)');
  assert.equal(formatVaultFieldLabel('customFields:Phone', mockT), 'vaultDiffFieldCustomKey(key=Phone)');
  assert.equal(formatVaultFieldLabel('password', mockT), 'vaultFieldPassword');
  assert.equal(formatVaultMatchReason('same_env_key_and_node', mockT), 'vaultDedupReasonEnvNode');
  assert.equal(formatVaultMatchReason('unknown_reason', mockT), 'vaultDedupReasonGeneric');

  assert.equal(
    formatVaultDedupError(new APIError('x', 400, 'vault_system_managed_protected'), mockT),
    'vaultErrSystemProtected'
  );

  const parts = formatRefMigrationParts(
    {
      totalRefs: 5,
      systemConfigs: [{ slot: 'background_model', labelKey: 'vaultRefSlotBackgroundModel' }],
      bots: [{ botId: 'ops', botName: 'Ops' }],
      routines: [{ botId: 'ops', botName: 'Ops', routineId: 'r1', routineName: 'Daily' }],
      customHarnesses: [{ harnessId: 'ch1', label: 'MyACP' }],
      trashedBots: 1,
      pendingSecrets: 0,
      intraVaultRefs: 0,
    },
    mockT
  );
  assert.equal(parts.length, 5);
  assert.ok(parts[0].includes('vaultRefSlotBackgroundModel'));
  assert.ok(parts[1].includes('n=1'));
});
