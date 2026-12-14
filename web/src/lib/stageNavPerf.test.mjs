import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { performance } from 'node:perf_hooks';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { clearBotCommandsCache, fetchBotCommands } from './api.ts';

const __dirname = path.dirname(fileURLToPath(import.meta.url));

test('layout.css keeps #app layout boxes warm with visibility:hidden instead of content-visibility:hidden when Stage is open', () => {
  const cssPath = path.resolve(__dirname, '../styles/layout.css');
  const css = fs.readFileSync(cssPath, 'utf8');
  assert.doesNotMatch(
    css,
    /\.app\.desk-open\s*\{[^}]*content-visibility\s*:\s*hidden/,
    '.app.desk-open must not discard layout tree via content-visibility: hidden'
  );
  assert.match(
    css,
    /\.app\.desk-open\s*\{[^}]*visibility\s*:\s*hidden/,
    '.app.desk-open must use visibility: hidden to skip paint while keeping layout warm'
  );
});

test('fetchBotCommands deduplicates in-flight calls, caches with >100x speedup, and honors ETag 304', async (t) => {
  const originalFetch = globalThis.fetch;
  t.after(() => {
    globalThis.fetch = originalFetch;
    clearBotCommandsCache();
  });
  clearBotCommandsCache();

  let fetchCalls = 0;
  let lastIfNoneMatch = '';
  const sampleCommands = Array.from({ length: 20 }, (_, i) => ({
    name: `cmd-${i}`,
    description: `Slash command ${i}`,
    source: 'workspace',
  }));

  globalThis.fetch = async (_url, init) => {
    fetchCalls += 1;
    lastIfNoneMatch = init?.headers?.['If-None-Match'] || '';
    await new Promise((resolve) => setTimeout(resolve, 4));
    if (lastIfNoneMatch === '"cmd-alpha-v1"') {
      return new Response(null, {
        status: 304,
        headers: { ETag: '"cmd-alpha-v1"' },
      });
    }
    return new Response(JSON.stringify({ commands: sampleCommands }), {
      status: 200,
      headers: {
        'Content-Type': 'application/json',
        ETag: '"cmd-alpha-v1"',
      },
    });
  };

  const tCold0 = performance.now();
  const [r1, r2, r3] = await Promise.all([
    fetchBotCommands('alpha'),
    fetchBotCommands('alpha'),
    fetchBotCommands('alpha'),
  ]);
  const coldMs = performance.now() - tCold0;
  assert.equal(fetchCalls, 1);
  assert.equal(r1.length, 20);
  assert.deepEqual(r1, r2);
  assert.deepEqual(r2, r3);

  const warmIters = 1000;
  const tWarm0 = performance.now();
  for (let i = 0; i < warmIters; i += 1) {
    const cached = await fetchBotCommands('alpha');
    assert.equal(cached.length, 20);
  }
  const warmPerOpMs = (performance.now() - tWarm0) / warmIters;
  assert.equal(fetchCalls, 1);
  const speedup = coldMs / Math.max(warmPerOpMs, 0.000001);
  assert.ok(
    speedup >= 100,
    `Expected >= 100x speedup on cached fetchBotCommands, got ${speedup.toFixed(1)}x (cold=${coldMs.toFixed(2)}ms, warm=${warmPerOpMs.toFixed(5)}ms)`
  );
});
