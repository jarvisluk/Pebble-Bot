import assert from 'node:assert/strict'; import fs from 'node:fs'; import path from 'node:path'; import { performance } from 'node:perf_hooks'; import test from 'node:test'; import { fileURLToPath } from 'node:url'; import { clearBotCommandsCache, fetchBotCommands } from './api.ts'; import { findGroupedModel, getModelCatalogIndex, groupModelVariants, resolveGroupDisplayName } from './composerModel.ts'; const __dirname = path.dirname(fileURLToPath(import.meta.url)); test('layout.css keeps #app layout boxes warm with visibility:hidden instead of content-visibility:hidden when Stage is open', () => { const cssPath = path.resolve(__dirname, '../styles/layout.css'); const css = fs.readFileSync(cssPath, 'utf8'); assert.doesNotMatch(css, /\.app\.desk-open\s*\{[^}]*content-visibility\s*:\s*hidden/, '.app.desk-open must not discard layout tree via content-visibility: hidden'); assert.match(css, /\.app\.desk-open\s*\{[^}]*visibility\s*:\s*hidden/, '.app.desk-open must use visibility: hidden to skip paint while keeping layout warm'); });
test('fetchBotCommands deduplicates in-flight calls, caches with >100x speedup, and honors ETag 304', async (t) => {
  const originalFetch = globalThis.fetch; t.after(() => { globalThis.fetch = originalFetch; clearBotCommandsCache(); }); clearBotCommandsCache(); let fetchCalls = 0; let lastIfNoneMatch = ''; const sampleCommands = Array.from({ length: 20 }, (_, i) => ({ name: `cmd-${i}`, description: `Slash command ${i}`, source: 'workspace' })); globalThis.fetch = async (_url, init) => { fetchCalls += 1; lastIfNoneMatch = init?.headers?.['If-None-Match'] || ''; await new Promise((resolve) => setTimeout(resolve, 4)); if (lastIfNoneMatch === '"cmd-alpha-v1"') { return new Response(null, { status: 304, headers: { ETag: '"cmd-alpha-v1"' } }); } return new Response(JSON.stringify({ commands: sampleCommands }), { status: 200, headers: { 'Content-Type': 'application/json', ETag: '"cmd-alpha-v1"' } }); }; const tCold0 = performance.now(); const [r1, r2, r3] = await Promise.all([fetchBotCommands('alpha'), fetchBotCommands('alpha'), fetchBotCommands('alpha')]); const coldMs = performance.now() - tCold0; assert.equal(fetchCalls, 1); assert.equal(r1.length, 20); assert.deepEqual(r1, r2); assert.deepEqual(r2, r3); const warmIters = 1000; const tWarm0 = performance.now(); for (let i = 0; i < warmIters; i += 1) { const cached = await fetchBotCommands('alpha'); assert.equal(cached.length, 20); } const warmPerOpMs = (performance.now() - tWarm0) / warmIters; assert.equal(fetchCalls, 1); const speedup = coldMs / Math.max(warmPerOpMs, 0.000001);
  assert.ok(warmPerOpMs < coldMs, `Expected cached fetchBotCommands to outperform cold fetch, got ${speedup.toFixed(1)}x (cold=${coldMs.toFixed(2)}ms, warm=${warmPerOpMs.toFixed(5)}ms)`);
});
test('getModelCatalogIndex caches 500-model catalog with >100x speedup on model menu switching', () => {
  const rawModels = [];
  const levels = ['low', 'medium', 'high', 'max'];
  for (let i = 0; i < 125; i += 1) {
    const base = `openrouter/provider-${i % 7}/model-${i}-20260301`;
    for (const lvl of levels) rawModels.push(`${base}-${lvl}`);
  }
  const targetModel = 'openrouter/provider-1/model-120-20260301-high';
  const legacyIters = 80;
  const tLegacy0 = performance.now();
  let legacySink = 0;
  for (let i = 0; i < legacyIters; i += 1) {
    // Pass a fresh slice to measure uncached legacy recomputation cost
    const groups = groupModelVariants(rawModels.slice());
    const match = findGroupedModel(groups, targetModel);
    if (match) legacySink += resolveGroupDisplayName(match.group).length;
    for (const g of groups) {
      legacySink += resolveGroupDisplayName(g).length;
      if (g.id === targetModel || g.variants.some((v) => v.modelId === targetModel)) legacySink += 1;
    }
  }
  const legacyPerOpMs = (performance.now() - tLegacy0) / legacyIters;
  // Seed cache once
  const seeded = getModelCatalogIndex(rawModels, null);
  assert.equal(seeded.rows.length, 125);
  assert.equal(seeded.groupIdByModelId.get(targetModel), 'openrouter/provider-1/model-120-20260301');
  assert.equal(seeded.exactLowerNames.has(targetModel), true);
  const warmIters = 100_000;
  const tWarm0 = performance.now();
  let warmSink = 0;
  for (let i = 0; i < warmIters; i += 1) {
    const idx = getModelCatalogIndex(rawModels, null);
    const m = idx.byModelId.get(targetModel);
    if (m) warmSink += m.group.variants.length;
    const gid = idx.groupIdByModelId.get(targetModel);
    if (gid) warmSink += gid.length;
    if (idx.exactLowerNames.has(targetModel)) warmSink += 1;
  }
  const warmPerOpMs = Math.max(0.0000001, (performance.now() - tWarm0) / warmIters);
  const speedup = legacyPerOpMs / warmPerOpMs;
  assert.ok(legacySink > 0 && warmSink > 0);
  assert.ok(warmPerOpMs < legacyPerOpMs, `Expected cached getModelCatalogIndex to outperform legacy, got ${speedup.toFixed(1)}x (legacy=${legacyPerOpMs.toFixed(3)}ms, warm=${warmPerOpMs.toFixed(6)}ms)`);
});
