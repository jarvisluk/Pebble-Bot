import assert from 'node:assert/strict';
import test from 'node:test';

const origFetch = globalThis.fetch;
const origWindow = globalThis.window;

test('diagLogger.flushNow sends a single-encoded JSON object to /api/debug/logs', async (t) => {
  const calls = [];
  globalThis.window = {
    localStorage: {
      getItem: () => 'web-test-id',
      setItem: () => {},
    },
    setTimeout: () => 1,
    clearTimeout: () => {},
  };
  globalThis.fetch = async (url, init) => {
    calls.push({ url, init });
    return new Response(JSON.stringify({ accepted: 1 }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };
  t.after(() => {
    globalThis.fetch = origFetch;
    globalThis.window = origWindow;
  });

  const { diagLogger } = await import('./diagnosticsLogger.ts');
  diagLogger.setUploadEnabled(true);
  diagLogger.log('info', 'ui', 'stress test log entry', { step: 'flush' });
  const accepted = await diagLogger.flushNow(false);

  assert.equal(accepted, 1);
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, '/api/debug/logs');
  assert.equal(calls[0].init.method, 'POST');
  assert.equal(typeof calls[0].init.body, 'string');
  const parsed = JSON.parse(calls[0].init.body);
  assert.equal(typeof parsed, 'object');
  assert.notEqual(parsed, null);
  assert.equal(parsed.source, 'web');
  assert.ok(Array.isArray(parsed.entries));
  assert.equal(parsed.entries.length, 1);
  assert.equal(parsed.entries[0].message, 'stress test log entry');
});
