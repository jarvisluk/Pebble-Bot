import assert from 'node:assert/strict';
import test from 'node:test';
import { shallowPropsEqual } from './reactMemo.ts';

test('shallowPropsEqual compares top-level keys with Object.is semantics', () => {
  const obj = { a: 1, b: 'x', c: Number.NaN };
  assert.equal(shallowPropsEqual(obj, obj), true);
  assert.equal(shallowPropsEqual(obj, { a: 1, b: 'x', c: Number.NaN }), true);
  assert.equal(shallowPropsEqual({ a: 1, b: 2 }, { a: 1, b: 3 }), false);
  assert.equal(shallowPropsEqual({ a: 1 }, { a: 1, b: undefined }), false);
  assert.equal(shallowPropsEqual({ a: +0 }, { a: -0 }), false);
});
