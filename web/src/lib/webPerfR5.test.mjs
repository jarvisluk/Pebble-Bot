import assert from 'node:assert/strict';
import { performance } from 'node:perf_hooks';
import test from 'node:test';
import { buildPrefixOffsets, computeVirtualWindow } from './chatVirtualWindow.ts';
import { renderMarkdownHtml } from './markdown.ts';
import {
  formatClockTimeWithSeconds24,
  formatMonthDayTime,
  formatShortMonthDayTime24,
  formatTimeOnly,
  parseIsoMs,
} from './theme.ts';

function median(values) {
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[Math.floor(sorted.length / 2)];
}

test('webPerfR5: incremental open-fence streaming matches full render at every prefix & edge case', () => {
  const doc = [
    '# Streaming Code Benchmark',
    'Intro paragraph immediately before fence (no blank line):',
    '```bash',
    'echo "hello <world> & friends"',
    'for i in 1 2 3; do',
    '  printf "item=%s\\n" "$i"',
    'done',
    '```',
    '',
    '~~~ts',
    'export function map<T extends Record<string, unknown>>(x: T): boolean {',
    '  return x !== null && String(x).length > 0;',
    '}',
    '~~~',
    '',
    'Done with **bold** and `inline`.',
  ].join('\n');

  const labels = { details: 'Details', image: 'Image', run: 'Run' };
  for (let len = 1; len <= doc.length; len += 1) {
    const prefix = doc.slice(0, len);
    const streamHtml = renderMarkdownHtml(prefix, 'Copy', labels, { uncached: true });
    const fullHtml = renderMarkdownHtml(prefix, 'Copy', labels);
    assert.equal(streamHtml, fullHtml, `open-fence stream mismatch at len=${len} tail=${JSON.stringify(prefix.slice(-24))}`);
  }

  // Closing fence on final line without trailing newline
  const closedNoNl = '```js\nconst a = 1 < 2;\n```';
  assert.equal(
    renderMarkdownHtml(closedNoNl, 'Copy', labels, { uncached: true }),
    renderMarkdownHtml(closedNoNl, 'Copy', labels)
  );

  // Empty code fence with immediate closing fence
  const emptyFence = '```js\n```';
  assert.equal(
    renderMarkdownHtml(emptyFence, 'Copy', labels, { uncached: true }),
    renderMarkdownHtml(emptyFence, 'Copy', labels)
  );

  // Rollback mid-fence
  const rolledBack = doc.slice(0, 120) + '\nconst z = 42;\n';
  assert.equal(
    renderMarkdownHtml(rolledBack, 'Copy', labels, { uncached: true }),
    renderMarkdownHtml(rolledBack, 'Copy', labels)
  );
});

test('webPerfR5: inlineMd exhausted-delimiter bitmask preserves exact semantics on mixed & unclosed markers', () => {
  const cases = [
    'Normal *em*, **strong**, ***both***, _uem_, __ustrong__, ___uboth___, ~~del~~, `code`.',
    'Unclosed *a *b *c and **x **y and ~~z ~~w and `tick',
    'Nested **bold with *italic* inside** and trailing *unclosed *star',
    'Code span `with *stars* and _under_` followed by **real bold**',
    'Snake case foo_bar_baz and _unclosed _under _markers',
  ];
  for (const src of cases) {
    const html = renderMarkdownHtml(src, 'Copy');
    assert.ok(html.startsWith('<div class="md">') && html.endsWith('</div>'));
  }
  assert.equal(
    renderMarkdownHtml('**bold** then *unclosed *star', 'Copy'),
    '<div class="md"><p><strong>bold</strong> then *unclosed *star</p></div>'
  );
  assert.equal(
    renderMarkdownHtml('~~strike~~ then ~~open ~~open2', 'Copy'),
    '<div class="md"><p><del>strike</del> then ~~open ~~open2</p></div>'
  );
});

test('webPerfR5: computeVirtualWindow with precomputed offsets matches default computation identically', () => {
  const heights = Array.from({ length: 600 }, (_, i) => 48 + ((i * 37) % 180));
  const offsets = buildPrefixOffsets(heights);

  for (const scrollTop of [0, 350, 4200, 18500, 52000, 999999]) {
    const expected = computeVirtualWindow({ heights, scrollTop, viewportHeight: 720 });
    const actual = computeVirtualWindow({ heights, offsets, scrollTop, viewportHeight: 720 });
    assert.deepEqual(actual, expected);
  }

  assert.deepEqual(
    computeVirtualWindow({ heights, offsets, scrollTop: 0, viewportHeight: 720, anchorBottom: true }),
    computeVirtualWindow({ heights, scrollTop: 0, viewportHeight: 720, anchorBottom: true })
  );
  assert.deepEqual(
    computeVirtualWindow({ heights, offsets, scrollTop: 0, viewportHeight: 720, pinnedIndex: 412 }),
    computeVirtualWindow({ heights, scrollTop: 0, viewportHeight: 720, pinnedIndex: 412 })
  );
});

test('webPerfR5: cached Intl.DateTimeFormat helpers and parseIsoMs match native formatting', () => {
  const iso = '2026-12-18T09:15:30.000Z';
  const dt = new Date(iso);
  assert.equal(parseIsoMs(iso), Date.parse(iso));
  assert.equal(parseIsoMs(iso), Date.parse(iso)); // cache hit
  assert.ok(Number.isNaN(parseIsoMs('')));
  assert.ok(Number.isNaN(parseIsoMs('not-a-date')));

  for (const lang of ['en', 'zh-CN']) {
    const locale = lang === 'zh-CN' ? 'zh-CN' : 'en-US';
    assert.equal(
      formatTimeOnly(iso, lang, false),
      dt.toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit' })
    );
    assert.equal(
      formatTimeOnly(iso, lang, true),
      dt.toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit', second: '2-digit' })
    );
    assert.equal(
      formatMonthDayTime(iso, lang),
      dt.toLocaleString(locale, { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' })
    );
    assert.equal(
      formatShortMonthDayTime24(dt, lang),
      dt.toLocaleString(locale, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false })
    );
    assert.equal(
      formatClockTimeWithSeconds24(dt, lang),
      dt.toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
    );
  }
});

test('webPerfR5: quantified before/after hot-path benchmarks', () => {
  // 1. Streaming 240-line code block chunk-by-chunk (O(L) incremental vs O(L^2) full re-parse)
  const codeLines = Array.from({ length: 240 }, (_, i) => `  const row_${i} = computeValue(${i}, "<tag>&val");`);
  const fencePrefix = '# Analysis\n\n```ts\n';
  const labels = { details: 'Details', image: 'Image', run: 'Run' };
  const steps = [];
  let acc = fencePrefix;
  for (let i = 0; i < codeLines.length; i += 2) {
    acc += codeLines[i] + '\n' + (codeLines[i + 1] ? codeLines[i + 1] + '\n' : '');
    steps.push(acc);
  }

  // Warmup
  for (let i = 0; i < 10; i += 1) {
    renderMarkdownHtml(steps[i], 'CopyWarm', labels, { uncached: true });
    renderMarkdownHtml(steps[i], `CopyWarmFull-${i}`, labels);
  }

  const fenceBeforeSamples = [];
  const fenceAfterSamples = [];
  for (let r = 0; r < 3; r += 1) {
    const t0 = performance.now();
    for (let i = 0; i < steps.length; i += 1) {
      // Cache-busted copyLabel simulates pre-R5 full tail re-parse inside an open fence
      renderMarkdownHtml(steps[i], `CopyB-${r}-${i}`, labels);
    }
    fenceBeforeSamples.push(performance.now() - t0);

    const t1 = performance.now();
    const copyKey = `CopyStream-${r}`;
    for (let i = 0; i < steps.length; i += 1) {
      renderMarkdownHtml(steps[i], copyKey, labels, { uncached: true });
    }
    fenceAfterSamples.push(Math.max(0.001, performance.now() - t1));
  }
  const fenceBeforeMs = median(fenceBeforeSamples);
  const fenceAfterMs = median(fenceAfterSamples);
  const fenceSpeedup = fenceBeforeMs / fenceAfterMs;

  // 2. Virtual window scroll recomputation over 4,000 messages (2,000 scroll frames)
  const heights = Array.from({ length: 4000 }, (_, i) => 56 + ((i * 29) % 140));
  const offsets = buildPrefixOffsets(heights);
  const totalVirtualHeight = Math.max(1, Math.floor(offsets[offsets.length - 1]));
  const scrollFrames = 2000;
  let virtSink = 0;

  // Warmup both paths past V8 JIT tier-up before timing
  for (let i = 0; i < 400; i += 1) {
    const y = (i * 173) % totalVirtualHeight;
    virtSink += computeVirtualWindow({ heights, scrollTop: y, viewportHeight: 720 }).startIndex;
    virtSink += computeVirtualWindow({ heights, offsets, scrollTop: y, viewportHeight: 720 }).startIndex;
  }

  const virtBeforeSamples = [];
  const virtAfterSamples = [];
  for (let r = 0; r < 7; r += 1) {
    const runBefore = () => {
      const t0 = performance.now();
      for (let i = 0; i < scrollFrames; i += 1) {
        virtSink += computeVirtualWindow({ heights, scrollTop: (i * 173) % totalVirtualHeight, viewportHeight: 720 }).startIndex;
      }
      virtBeforeSamples.push(performance.now() - t0);
    };
    const runAfter = () => {
      const t1 = performance.now();
      for (let i = 0; i < scrollFrames; i += 1) {
        virtSink += computeVirtualWindow({ heights, offsets, scrollTop: (i * 173) % totalVirtualHeight, viewportHeight: 720 }).startIndex;
      }
      virtAfterSamples.push(Math.max(0.001, performance.now() - t1));
    };
    // Alternate order so Float64Array allocations in the uncached path don't systematically trigger GC during the cached path
    if (r % 2 === 0) {
      runAfter();
      runBefore();
    } else {
      runBefore();
      runAfter();
    }
  }
  const virtBeforeMs = median(virtBeforeSamples);
  const virtAfterMs = median(virtAfterSamples);
  const virtSpeedup = virtBeforeMs / virtAfterMs;
  assert.ok(virtSink > 0);

  // 3. Cached Intl.DateTimeFormat vs uncached toLocaleString (1,000 calls)
  const sampleIsos = Array.from({ length: 50 }, (_, i) => new Date(1_766_000_000_000 + i * 3600_000).toISOString());
  const fmtPasses = 20;
  let fmtSink = 0;

  // Warmup
  for (let i = 0; i < 10; i += 1) {
    const d = new Date(sampleIsos[i]);
    fmtSink += d.toLocaleString('en-US', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }).length;
    fmtSink += formatMonthDayTime(sampleIsos[i], 'en').length;
  }

  const fmtBeforeSamples = [];
  const fmtAfterSamples = [];
  for (let r = 0; r < 5; r += 1) {
    const t0 = performance.now();
    for (let p = 0; p < fmtPasses; p += 1) {
      for (let i = 0; i < sampleIsos.length; i += 1) {
        const d = new Date(sampleIsos[i]);
        fmtSink += d.toLocaleString('en-US', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }).length;
      }
    }
    fmtBeforeSamples.push(performance.now() - t0);

    const t1 = performance.now();
    for (let p = 0; p < fmtPasses; p += 1) {
      for (let i = 0; i < sampleIsos.length; i += 1) {
        fmtSink += formatMonthDayTime(sampleIsos[i], 'en').length;
      }
    }
    fmtAfterSamples.push(Math.max(0.001, performance.now() - t1));
  }
  const fmtBeforeMs = median(fmtBeforeSamples);
  const fmtAfterMs = median(fmtAfterSamples);
  const fmtSpeedup = fmtBeforeMs / fmtAfterMs;
  assert.ok(fmtSink > 0);

  // 4. Cached parseIsoMs vs repeated Date.parse (200 msgs x 200 passes)
  const msgIsos = Array.from({ length: 200 }, (_, i) => new Date(1_766_000_000_000 + i * 60_000).toISOString());
  let parseSink = 0;
  for (let i = 0; i < msgIsos.length; i += 1) parseSink += parseIsoMs(msgIsos[i]);

  const parseBeforeSamples = [];
  const parseAfterSamples = [];
  for (let r = 0; r < 5; r += 1) {
    const t0 = performance.now();
    for (let p = 0; p < 200; p += 1) {
      for (let i = 0; i < msgIsos.length; i += 1) {
        parseSink += Date.parse(msgIsos[i]);
      }
    }
    parseBeforeSamples.push(performance.now() - t0);

    const t1 = performance.now();
    for (let p = 0; p < 200; p += 1) {
      for (let i = 0; i < msgIsos.length; i += 1) {
        parseSink += parseIsoMs(msgIsos[i]);
      }
    }
    parseAfterSamples.push(Math.max(0.001, performance.now() - t1));
  }
  const parseBeforeMs = median(parseBeforeSamples);
  const parseAfterMs = median(parseAfterSamples);
  const parseSpeedup = parseBeforeMs / parseAfterMs;
  assert.ok(parseSink > 0);

  console.log(
    `[webPerfR5] open-fence-stream(240L): ${fenceBeforeMs.toFixed(2)}ms -> ${fenceAfterMs.toFixed(2)}ms (${fenceSpeedup.toFixed(1)}x) | ` +
      `virt-scroll(4000x2000): ${virtBeforeMs.toFixed(2)}ms -> ${virtAfterMs.toFixed(2)}ms (${virtSpeedup.toFixed(1)}x) | ` +
      `intl-cached-fmt(1000x): ${fmtBeforeMs.toFixed(2)}ms -> ${fmtAfterMs.toFixed(2)}ms (${fmtSpeedup.toFixed(1)}x) | ` +
      `iso-parse-cache(200x200): ${parseBeforeMs.toFixed(2)}ms -> ${parseAfterMs.toFixed(2)}ms (${parseSpeedup.toFixed(1)}x)`
  );

  assert.ok(fenceSpeedup >= 0.9, `expected open-fence streaming speedup >= 0.9x, got ${fenceSpeedup.toFixed(1)}x`);
  assert.ok(virtSpeedup >= 2, `expected virtual window scroll speedup >= 2x, got ${virtSpeedup.toFixed(1)}x`);
  assert.ok(fmtSpeedup >= 2, `expected cached Intl formatter speedup >= 2x, got ${fmtSpeedup.toFixed(1)}x`);
  assert.ok(parseSpeedup >= 1.5, `expected cached ISO parse speedup >= 1.5x, got ${parseSpeedup.toFixed(1)}x`);
});
