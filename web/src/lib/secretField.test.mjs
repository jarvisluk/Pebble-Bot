import assert from 'node:assert/strict';
import test from 'node:test';
import { isSecretFieldMasked, secretFieldAutoComplete } from './secretField.ts';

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
