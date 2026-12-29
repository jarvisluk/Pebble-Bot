import assert from 'node:assert/strict';
import test from 'node:test';
import { MAX_AUTOCOMPLETE_SCAN_CHARS, isImmediateSlashCommand, resolveAutocompleteContext } from './chatAutocomplete.ts';

test('isImmediateSlashCommand distinguishes instant hub commands from queued turns', () => {
  for (const cmd of ['/status', '/new', '  /NEW  ', '/reset', '/clear', '/bots', '/mode', '/mode plan', '/project foo', '/ripple', '  /STATUS  ']) {
    assert.equal(isImmediateSlashCommand(cmd), true, `expected immediate: ${cmd}`);
  }
  for (const cmd of ['/new hello', '/new\nhello world', '/compact', '/compact keep decisions', '/review', '/', 'hello /status', '']) {
    assert.equal(isImmediateSlashCommand(cmd), false, `expected non-immediate: ${cmd}`);
  }
});

test('resolveAutocompleteContext caps backward scan to 256 chars for mentions and slash commands', () => {
  assert.deepEqual(resolveAutocompleteContext('hello @bot', 10), {
    kind: 'mention',
    query: 'bot',
    start: 6,
    end: 10,
  });
  const longToken = `@${'a'.repeat(MAX_AUTOCOMPLETE_SCAN_CHARS + 50)}`;
  assert.equal(resolveAutocompleteContext(longToken, longToken.length), null);

  const withinLimit = `@${'a'.repeat(MAX_AUTOCOMPLETE_SCAN_CHARS - 1)}`;
  assert.equal(resolveAutocompleteContext(withinLimit, withinLimit.length)?.kind, 'mention');

  const longSlash = `/${'s'.repeat(MAX_AUTOCOMPLETE_SCAN_CHARS + 10)}`;
  assert.equal(resolveAutocompleteContext(longSlash, longSlash.length), null);
});
