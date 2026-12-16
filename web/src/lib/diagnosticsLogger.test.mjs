import assert from 'node:assert/strict';
import test from 'node:test';

const origFetch = globalThis.fetch;
const origWindow = globalThis.window;

function makeMockWindow(initialStorage = {}) {
  const store = new Map(Object.entries(initialStorage));
  const listeners = new Map();
  return {
    store,
    listeners,
    window: {
      localStorage: {
        getItem: (k) => (store.has(k) ? store.get(k) : null),
        setItem: (k, v) => {
          store.set(k, String(v));
        },
        removeItem: (k) => {
          store.delete(k);
        },
      },
      setTimeout: () => 1,
      clearTimeout: () => {},
      addEventListener: (type, fn) => {
        const list = listeners.get(type) || [];
        list.push(fn);
        listeners.set(type, list);
      },
    },
  };
}

test('diagLogger.flushNow sends a single-encoded JSON object to /api/debug/logs', async (t) => {
  const calls = [];
  const mock = makeMockWindow({ 'pebble.diag.web_device_id': 'web-test-id' });
  globalThis.window = mock.window;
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

  const { WebDiagnosticsLogger } = await import('./diagnosticsLogger.ts');
  const logger = new WebDiagnosticsLogger();
  logger.setUploadEnabled(true);
  logger.log('info', 'ui', 'stress test log entry', { step: 'flush' });
  const accepted = await logger.flushNow(false);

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

test('flushNow does not drop overflow pending entries beyond 80', async (t) => {
  const batches = [];
  const mock = makeMockWindow({ 'pebble.diag.web_device_id': 'web-batch-id' });
  globalThis.window = mock.window;
  globalThis.fetch = async (_url, init) => {
    const parsed = JSON.parse(init.body);
    batches.push(parsed.entries);
    return new Response(JSON.stringify({ accepted: parsed.entries.length }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };
  t.after(() => {
    globalThis.fetch = origFetch;
    globalThis.window = origWindow;
  });

  const { WebDiagnosticsLogger } = await import('./diagnosticsLogger.ts');
  const logger = new WebDiagnosticsLogger();
  logger.setUploadEnabled(true);
  for (let i = 1; i <= 100; i += 1) {
    logger.log('info', 'ui', `entry-${i}`);
  }

  const first = await logger.flushNow(false);
  const second = await logger.flushNow(false);
  const third = await logger.flushNow(false);

  assert.equal(first, 80);
  assert.equal(second, 20);
  assert.equal(third, 0);
  assert.equal(batches.length, 2);
  assert.equal(batches[0][0].message, 'entry-1');
  assert.equal(batches[0][79].message, 'entry-80');
  assert.equal(batches[1][0].message, 'entry-81');
  assert.equal(batches[1][19].message, 'entry-100');
});

test('persists warn/error/crash entries in localStorage capped at 50 and restores with prevSession', async (t) => {
  const mock = makeMockWindow({ 'pebble.diag.web_device_id': 'web-persist-id' });
  globalThis.window = mock.window;
  globalThis.fetch = async (_url, init) => {
    const parsed = JSON.parse(init.body);
    return new Response(JSON.stringify({ accepted: parsed.entries.length }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };
  t.after(() => {
    globalThis.fetch = origFetch;
    globalThis.window = origWindow;
  });

  const { WebDiagnosticsLogger, PENDING_STORAGE_KEY } = await import('./diagnosticsLogger.ts');
  const logger1 = new WebDiagnosticsLogger();
  logger1.log('info', 'ui', 'ignored-info');
  for (let i = 1; i <= 60; i += 1) {
    logger1.log(i % 2 === 0 ? 'error' : 'warn', 'crash', `err-${i}`);
  }

  const savedRaw = mock.store.get(PENDING_STORAGE_KEY);
  assert.ok(savedRaw);
  const saved = JSON.parse(savedRaw);
  assert.equal(saved.length, 50);
  assert.equal(saved[0].message, 'err-11');
  assert.equal(saved[49].message, 'err-60');

  const logger2 = new WebDiagnosticsLogger();
  const restored = logger2.getLocalEntries();
  assert.equal(restored.length, 50);
  assert.equal(restored[0].fields?.prevSession, 'true');
  assert.equal(restored[49].message, 'err-60');

  logger2.setUploadEnabled(true);
  const accepted = await logger2.flushNow(false);
  assert.equal(accepted, 50);
  assert.equal(mock.store.has(PENDING_STORAGE_KEY), false);
});

test('fetchDebugLogs passes scope=mesh and pagehide uses keepalive fetch', async (t) => {
  const calls = [];
  const mock = makeMockWindow({ 'pebble.diag.web_device_id': 'web-mesh-id' });
  globalThis.window = mock.window;
  globalThis.fetch = async (url, init) => {
    calls.push({ url, init });
    return new Response(JSON.stringify({ entries: [], latestSeq: 0, sources: [] }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };
  t.after(() => {
    globalThis.fetch = origFetch;
    globalThis.window = origWindow;
  });

  const { WebDiagnosticsLogger, fetchDebugLogs } = await import('./diagnosticsLogger.ts');
  await fetchDebugLogs({ source: 'android', level: 'error', query: 'crash', limit: 100 });
  assert.equal(calls.length, 1);
  assert.ok(calls[0].url.includes('scope=mesh'));
  assert.ok(calls[0].url.includes('source=android'));
  assert.ok(calls[0].url.includes('level=error'));
  assert.ok(calls[0].url.includes('q=crash'));

  const logger = new WebDiagnosticsLogger();
  logger.setUploadEnabled(true);
  logger.log('error', 'crash', 'pagehide crash entry');
  const pagehideHandlers = mock.listeners.get('pagehide') || [];
  assert.ok(pagehideHandlers.length >= 1);
  pagehideHandlers[0]();

  assert.equal(calls.length, 2);
  assert.equal(calls[1].url, '/api/debug/logs');
  assert.equal(calls[1].init.method, 'POST');
  assert.equal(calls[1].init.keepalive, true);
});

test('clearDebugLogs sends DELETE /api/debug/logs?scope=mesh', async (t) => {
  const calls = [];
  const mock = makeMockWindow({ 'pebble.diag.web_device_id': 'web-clear-id' });
  globalThis.window = mock.window;
  globalThis.fetch = async (url, init) => {
    calls.push({ url, init });
    return new Response(JSON.stringify({ ok: true }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };
  t.after(() => {
    globalThis.fetch = origFetch;
    globalThis.window = origWindow;
  });

  const { clearDebugLogs } = await import('./diagnosticsLogger.ts');
  await clearDebugLogs();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, '/api/debug/logs?scope=mesh');
  assert.equal(calls[0].init.method, 'DELETE');
});
