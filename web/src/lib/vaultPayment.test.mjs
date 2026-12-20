import test from 'node:test';
import assert from 'node:assert/strict';
import {
  normalizeDigits,
  validateLuhn,
  currencyExponent,
  formatAmountMinor,
  computeBufferedAmountMinor,
  formatRemainingTTL,
} from './vaultPayment.ts';

test('normalizeDigits strips spaces and hyphens', () => {
  assert.equal(normalizeDigits('4242-4242 4242 4242'), '4242424242424242');
});

test('validateLuhn accepts valid PANs and rejects invalid ones', () => {
  assert.equal(validateLuhn('4242 4242 4242 4242'), true);
  assert.equal(validateLuhn('4242 4242 4242 4243'), false);
  assert.equal(validateLuhn('123'), false);
});

test('currencyExponent and formatAmountMinor handle 0, 2, and 3 decimal ISO-4217 currencies', () => {
  assert.equal(currencyExponent('USD'), 2);
  assert.equal(currencyExponent('JPY'), 0);
  assert.equal(currencyExponent('KWD'), 3);
  assert.equal(formatAmountMinor(1234, 'USD'), 'USD 12.34');
  assert.equal(formatAmountMinor(1500, 'JPY'), 'JPY 1500');
  assert.equal(formatAmountMinor(1234, 'KWD'), 'KWD 1.234');
});

test('computeBufferedAmountMinor rounds up fee buffers', () => {
  assert.equal(computeBufferedAmountMinor(1000, 0), 1000);
  assert.equal(computeBufferedAmountMinor(1000, 10), 1100);
  assert.equal(computeBufferedAmountMinor(1001, 20), 1202);
  assert.equal(computeBufferedAmountMinor(0, 10), 0);
});

test('formatRemainingTTL formats seconds, minutes, hours, and expired', () => {
  const base = Date.parse('2026-12-20T00:00:00Z');
  assert.equal(formatRemainingTTL('2026-12-19T23:59:59Z', base), 'expired');
  assert.equal(formatRemainingTTL('2026-12-20T00:00:45Z', base), '45s');
  assert.equal(formatRemainingTTL('2026-12-20T00:05:12Z', base), '5m 12s');
  assert.equal(formatRemainingTTL('2026-12-20T02:30:00Z', base), '2h 30m');
});
