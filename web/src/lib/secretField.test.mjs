import assert from 'node:assert/strict';
import test from 'node:test';
import {
  canPrefillSecretField,
  canSubmitSecretRequest,
  initialSecretFieldValues,
  isSecretFieldMasked,
  mergeSecretFieldPrefills,
  secretFieldAutoComplete,
} from './secretField.ts';

test('isSecretFieldMasked treats username/email/text as plaintext even with legacy secret:true', () => {
  assert.equal(isSecretFieldMasked({ kind: 'email' }), false);
  assert.equal(isSecretFieldMasked({ kind: 'email', secret: true }), false);
  assert.equal(isSecretFieldMasked({ kind: ' EMAIL ', secret: true }), false);
  assert.equal(isSecretFieldMasked({ kind: 'username' }), false);
  assert.equal(isSecretFieldMasked({ kind: 'username', secret: true }), false);
  assert.equal(isSecretFieldMasked({ kind: 'text' }), false);
  assert.equal(isSecretFieldMasked({ kind: 'text', secret: true }), false);
});

test('isSecretFieldMasked defaults password/otp/token and unknown kinds to masked', () => {
  assert.equal(isSecretFieldMasked({ kind: 'password' }), true);
  assert.equal(isSecretFieldMasked({ kind: 'password', secret: true }), true);
  assert.equal(isSecretFieldMasked({ kind: 'password', secret: false }), false);
  assert.equal(isSecretFieldMasked({ kind: 'otp' }), true);
  assert.equal(isSecretFieldMasked({ kind: 'token' }), true);
  assert.equal(isSecretFieldMasked({ kind: undefined }), true);
  assert.equal(isSecretFieldMasked({ kind: undefined, secret: false }), false);
});

test('secretFieldAutoComplete preserves semantic autofill values', () => {
  assert.equal(secretFieldAutoComplete({ kind: 'email' }, true), 'email');
  assert.equal(secretFieldAutoComplete({ kind: 'username' }, true), 'username');
  assert.equal(secretFieldAutoComplete({ kind: 'password' }, true), 'current-password');
  assert.equal(secretFieldAutoComplete({ kind: 'otp' }, true), 'one-time-code');
  assert.equal(secretFieldAutoComplete({ kind: 'text' }, true), 'off');
  assert.equal(secretFieldAutoComplete({ kind: 'email' }, false), 'off');
});

test('canPrefillSecretField allows non-sensitive fields and blocks all sensitive fields', () => {
  assert.equal(canPrefillSecretField({ name: 'username', kind: 'username', secret: false }), true);
  assert.equal(canPrefillSecretField({ name: 'email', kind: 'email' }), true);
  assert.equal(canPrefillSecretField({ name: 'host', kind: 'text', secret: false }), true);
  assert.equal(canPrefillSecretField({ name: 'email', kind: 'email', secret: true }), false);
  assert.equal(canPrefillSecretField({ name: 'password', kind: 'password', secret: false }), false);
  assert.equal(canPrefillSecretField({ name: 'otp', kind: 'otp', secret: false }), false);
  assert.equal(canPrefillSecretField({ name: 'token', kind: 'token', secret: false }), false);
  assert.equal(canPrefillSecretField({ name: 'api_key', kind: 'text', secret: false }), false);
  assert.equal(canPrefillSecretField({ name: 'custom', kind: undefined }), false);
});

test('initialSecretFieldValues prefills non-sensitive value/defaultValue and Vault match username while stripping sensitive values', () => {
  assert.deepEqual(
    initialSecretFieldValues({
      fields: [
        { name: 'username', label: 'Username', kind: 'username', value: '  octocat  ', required: true },
        { name: 'email', label: 'Email', kind: 'email', defaultValue: 'octo@example.com', required: true },
        { name: 'password', label: 'Password', kind: 'password', value: 'MUST-NOT-LEAK', required: true },
        { name: 'token', label: 'Token', kind: 'token', defaultValue: 'ALSO-NO', secret: false, required: true },
      ],
      providerMatches: [{ provider: 'vault', itemId: 'vlt_1', title: 'GitHub', username: 'vault-user' }],
    }),
    { username: 'octocat', email: 'octo@example.com' },
  );

  // Falls back to Vault match username over 1Password when account field has no explicit value.
  assert.deepEqual(
    initialSecretFieldValues({
      fields: [
        { name: 'account', label: 'Account', kind: 'text', secret: false, required: true },
        { name: 'password', label: 'Password', kind: 'password', required: true },
      ],
      providerMatches: [
        { provider: 'onepassword', itemId: 'op_1', title: '1P', username: 'op-user' },
        { provider: 'vault', itemId: 'vlt_2', title: 'Vault', username: 'vault-user' },
      ],
    }),
    { account: 'vault-user' },
  );
});

test('mergeSecretFieldPrefills fills untouched empty fields without overwriting user edits or clears', () => {
  const prev = { username: '', note: 'custom' };
  const dirty = new Set(['username']);
  const merged = mergeSecretFieldPrefills(prev, { username: 'vault-user', host: 'srv-1', note: 'default-note' }, dirty);
  assert.deepEqual(merged, { username: '', note: 'custom', host: 'srv-1' });

  const unchanged = mergeSecretFieldPrefills(merged, { username: 'vault-user', host: 'srv-1' }, dirty);
  assert.equal(unchanged, merged);
});

test('canSubmitSecretRequest allows direct submission when required fields are prefilled', () => {
  const singlePrefilledCard = {
    fields: [{ name: 'username', label: 'Username', kind: 'username', value: 'octocat', required: true }],
  };
  const initSingle = initialSecretFieldValues(singlePrefilledCard);
  assert.equal(canSubmitSecretRequest(singlePrefilledCard, '', initSingle), true);

  const loginCard = {
    fields: [
      { name: 'email', label: 'Email', kind: 'email', value: 'alice@acme.com', required: true },
      { name: 'password', label: 'Password', kind: 'password', required: true },
    ],
  };
  const initLogin = initialSecretFieldValues(loginCard);
  assert.equal(canSubmitSecretRequest(loginCard, '', initLogin), false);
  assert.equal(canSubmitSecretRequest(loginCard, '', { ...initLogin, password: 'pw' }), true);

  // Traditional single-field secret card (no fields array) still requires non-blank singleValue.
  assert.equal(canSubmitSecretRequest({ fields: [] }, '', {}), false);
  assert.equal(canSubmitSecretRequest({ fields: [] }, '  ', {}), false);
  assert.equal(canSubmitSecretRequest({ fields: [] }, 'secret-val', {}), true);
});
