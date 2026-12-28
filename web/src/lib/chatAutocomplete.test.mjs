import assert from 'node:assert/strict';
import test from 'node:test';
import { isImmediateSlashCommand } from './chatAutocomplete.ts';

test('isImmediateSlashCommand distinguishes instant hub commands from queued turns', () => {
  for (const cmd of ['/status', '/new', '/reset', '/clear', '/bots', '/mode', '/mode plan', '/project foo', '/ripple', '  /STATUS  ']) {
    assert.equal(isImmediateSlashCommand(cmd), true, `expected immediate: ${cmd}`);
  }
  for (const cmd of ['/compact', '/compact keep decisions', '/review', '/', 'hello /status', '']) {
    assert.equal(isImmediateSlashCommand(cmd), false, `expected non-immediate: ${cmd}`);
  }
});
