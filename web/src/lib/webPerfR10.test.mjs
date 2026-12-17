import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { performance } from 'node:perf_hooks';

import {
  DESKTOP_AUDIO_HEADER_SIZE,
  deinterleavePcm16Into,
  deinterleavePcm16ToFloat32,
  encodeDesktopAudioFrame,
  parseDesktopAudioFrame,
} from '../components/desktop/desktopAudio.ts';
import {
  MOUSE_BUTTON_PRIORITY,
  buttonsFromBitmask,
  reconcileMouseButtons,
} from '../components/desktop/desktopInteraction.ts';
import { renderMarkdownHtml } from './markdown.ts';
import {
  buildRoutineSearchIndex,
  filterRoutineSearchEntries,
  isRoutineFailing,
} from './routineSearch.ts';
import { harnessDisplayLabel } from './harnesses.ts';

const WEB_SRC_DIR = path.resolve(import.meta.dirname, '..');

function readSrc(relPath) {
  return fs.readFileSync(path.join(WEB_SRC_DIR, relPath), 'utf8');
}

// ---------------------------------------------------------------------------
// 1. Desktop Audio: zero-copy PCM16 view + in-place deinterleavePcm16Into
// ---------------------------------------------------------------------------
test('R10 desktopAudio: zero-copy parse + deinterleavePcm16Into matches copy path and avoids intermediate allocs', () => {
  const frames = 960;
  const channels = 2;
  const srcSamples = new Int16Array(frames * channels);
  for (let i = 0; i < srcSamples.length; i += 1) {
    srcSamples[i] = ((i * 7919) % 65536) - 32768;
  }
  const packet = encodeDesktopAudioFrame({
    channels,
    sampleRate: 48000,
    ptsUs: 12345678,
    samples: srcSamples,
  });

  // Aligned packet: zeroCopy returns a view over packet.buffer without copying.
  const zFrame = parseDesktopAudioFrame(packet, { zeroCopy: true });
  const cFrame = parseDesktopAudioFrame(packet);
  assert.ok(zFrame && cFrame);
  assert.equal(zFrame.frameCount, frames);
  assert.equal(zFrame.samples.buffer, packet.buffer);
  assert.equal(zFrame.samples.byteOffset, packet.byteOffset + DESKTOP_AUDIO_HEADER_SIZE);
  assert.notEqual(cFrame.samples.buffer, packet.buffer);
  assert.deepEqual(zFrame.samples, cFrame.samples);

  // Unaligned byteOffset: zeroCopy must safely fall back to a copy without throwing.
  const unalignedBuf = new Uint8Array(packet.byteLength + 1);
  unalignedBuf.set(packet, 1);
  const unalignedView = unalignedBuf.subarray(1);
  const uFrame = parseDesktopAudioFrame(unalignedView, { zeroCopy: true });
  assert.ok(uFrame);
  assert.equal(uFrame.frameCount, frames);
  assert.deepEqual(uFrame.samples, cFrame.samples);

  // Deinterleave correctness: stereo, mono, and 4-channel.
  for (const chCount of [1, 2, 4]) {
    const chSamples = new Int16Array(64 * chCount);
    for (let i = 0; i < chSamples.length; i += 1) {
      chSamples[i] = ((i * 1021) % 65536) - 32768;
    }
    const expected = deinterleavePcm16ToFloat32(chSamples, chCount);
    const targets = Array.from({ length: chCount }, () => new Float32Array(64));
    const written = deinterleavePcm16Into(chSamples, chCount, targets);
    assert.equal(written, 64);
    for (let ch = 0; ch < chCount; ch += 1) {
      assert.deepEqual(targets[ch], expected[ch]);
    }
  }

  // Benchmark: 5,000 stereo 960-frame audio packets (~100 seconds of 48kHz audio).
  const ITER = 5000;
  const dst0 = new Float32Array(frames);
  const dst1 = new Float32Array(frames);
  const targets = [dst0, dst1];

  const tBefore0 = performance.now();
  let sinkBefore = 0;
  for (let i = 0; i < ITER; i += 1) {
    const f = parseDesktopAudioFrame(packet);
    const planar = deinterleavePcm16ToFloat32(f.samples, f.channels);
    dst0.set(planar[0]);
    dst1.set(planar[1]);
    sinkBefore += dst0[0] + dst1[frames - 1];
  }
  const beforeMs = performance.now() - tBefore0;

  const tAfter0 = performance.now();
  let sinkAfter = 0;
  for (let i = 0; i < ITER; i += 1) {
    const f = parseDesktopAudioFrame(packet, { zeroCopy: true });
    deinterleavePcm16Into(f.samples, f.channels, targets);
    sinkAfter += dst0[0] + dst1[frames - 1];
  }
  const afterMs = performance.now() - tAfter0;

  assert.equal(sinkAfter, sinkBefore);
  console.log(
    `[R10-bench] desktopAudio (${ITER}x stereo 960f): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms (${(beforeMs / Math.max(afterMs, 0.01)).toFixed(2)}x)`
  );
});

// ---------------------------------------------------------------------------
// 2. Desktop HID: zero-alloc reconcileMouseButtons on high-rate pointermove
// ---------------------------------------------------------------------------
function legacyReconcileMouseButtons(held, buttonsMask) {
  const present = new Set(buttonsFromBitmask(buttonsMask));
  const newlyPressed = [];
  const newlyReleased = [];
  for (const btn of MOUSE_BUTTON_PRIORITY) {
    if (present.has(btn) && !held.has(btn)) newlyPressed.push(btn);
    if (!present.has(btn) && held.has(btn)) newlyReleased.push(btn);
  }
  return { newlyPressed, newlyReleased };
}

test('R10 desktopInteraction: reconcileMouseButtons matches legacy semantics and avoids per-move Set/array allocs', () => {
  const emptyHeld = new Set();
  const hoverRes1 = reconcileMouseButtons(emptyHeld, 0);
  const hoverRes2 = reconcileMouseButtons(emptyHeld, 0);
  assert.deepEqual(hoverRes1, { newlyPressed: [], newlyReleased: [] });
  assert.equal(hoverRes1, hoverRes2, 'steady hover returns shared empty singleton');

  const cases = [
    [new Set(), 0],
    [new Set(), -1],
    [new Set(), Number.NaN],
    [new Set(), 1],
    [new Set(['left']), 1],
    [new Set(['left']), 3],
    [new Set(['left', 'right']), 2],
    [new Set(['left', 'right', 'middle']), 0],
    [new Set(['back']), 24],
    [new Set(['left', 'forward']), 5],
  ];
  for (const [held, mask] of cases) {
    assert.deepEqual(reconcileMouseButtons(held, mask), legacyReconcileMouseButtons(held, mask));
  }

  // Benchmark: 200,000 pointermove events (mix of 80% hover, 15% steady left drag, 5% transitions).
  const ITER = 200_000;
  const dragHeld = new Set(['left']);

  const tBefore0 = performance.now();
  let sumBefore = 0;
  for (let i = 0; i < ITER; i += 1) {
    const mod = i % 20;
    const r =
      mod < 16
        ? legacyReconcileMouseButtons(emptyHeld, 0)
        : mod < 19
          ? legacyReconcileMouseButtons(dragHeld, 1)
          : legacyReconcileMouseButtons(dragHeld, 3);
    sumBefore += r.newlyPressed.length + r.newlyReleased.length;
  }
  const beforeMs = performance.now() - tBefore0;

  const tAfter0 = performance.now();
  let sumAfter = 0;
  for (let i = 0; i < ITER; i += 1) {
    const mod = i % 20;
    const r =
      mod < 16
        ? reconcileMouseButtons(emptyHeld, 0)
        : mod < 19
          ? reconcileMouseButtons(dragHeld, 1)
          : reconcileMouseButtons(dragHeld, 3);
    sumAfter += r.newlyPressed.length + r.newlyReleased.length;
  }
  const afterMs = performance.now() - tAfter0;

  assert.equal(sumAfter, sumBefore);
  console.log(
    `[R10-bench] reconcileMouseButtons (${ITER} pointermoves): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms (${(beforeMs / Math.max(afterMs, 0.01)).toFixed(2)}x)`
  );
});

// ---------------------------------------------------------------------------
// 3. Markdown: linear-time handling of unmatched multi-backtick runs
// ---------------------------------------------------------------------------
test('R10 markdown: unmatched multi-backtick runs scale linearly without breaking valid code spans', () => {
  // Valid multi-backtick code spans must still render accurately.
  assert.equal(
    renderMarkdownHtml('Use ``code `with` ticks`` and ```triple `tick` span``` here.'),
    '<div class="md"><p>Use <code>code `with` ticks</code> and <code>triple `tick` span</code> here.</p></div>'
  );
  assert.equal(
    renderMarkdownHtml('Bold **with ``inline`` code** end.'),
    '<div class="md"><p>Bold <strong>with <code>inline</code> code</strong> end.</p></div>'
  );

  // Pathological long unmatched backtick runs (e.g. decorative divider or unclosed fence inside a paragraph).
  // Legacy inlineMd / findClosingDelimiter incremented i += 1 on unmatched multi-backtick runs, causing O(N^2)
  // char scans and O(N^2) string allocations via '`'.repeat(ticks).
  const longTicksInput = 'prefix ' + '`'.repeat(3000) + ' suffix';
  const emphasisTicksInput = '* ' + '`'.repeat(3000) + ' tail';

  function legacyUnmatchedTicksScan(src) {
    let literalTicks = 0;
    let i = 0;
    while (i < src.length) {
      if (src.charCodeAt(i) === 96) {
        let ticks = 1;
        while (src.charCodeAt(i + ticks) === 96) ticks += 1;
        const delim = '`'.repeat(ticks);
        const found = src.indexOf(delim, i + ticks);
        if (found !== -1) {
          i = found + ticks;
          continue;
        }
        literalTicks += 1;
        i += 1;
        continue;
      }
      i += 1;
    }
    return literalTicks;
  }

  const tNaive0 = performance.now();
  const naiveCount = legacyUnmatchedTicksScan(longTicksInput);
  const naiveMs = performance.now() - tNaive0;
  assert.equal(naiveCount, 3000);

  const t1 = performance.now();
  const html1 = renderMarkdownHtml(longTicksInput);
  const ms1 = performance.now() - t1;

  const t2 = performance.now();
  const html2 = renderMarkdownHtml(emphasisTicksInput);
  const ms2 = performance.now() - t2;

  assert.ok(html1.includes('prefix '));
  assert.ok(!html1.includes('<code>'));
  assert.ok(html2.includes(' tail'));
  assert.ok(!html2.includes('<em>'));
  // Generous CI-safe ceiling (O(N^2) scales quadratically; linear takes <5ms).
  assert.ok(ms1 < 250, `long backtick run should be linear, took ${ms1.toFixed(2)}ms`);
  assert.ok(ms2 < 250, `emphasis + long backtick run should be linear, took ${ms2.toFixed(2)}ms`);

  console.log(
    `[R10-bench] markdown unmatched multi-backticks (3000 ticks): naive=${naiveMs.toFixed(2)}ms opt_inline=${ms1.toFixed(2)}ms (${(naiveMs / Math.max(ms1, 0.01)).toFixed(2)}x) opt_emphasis=${ms2.toFixed(2)}ms`
  );
});

// ---------------------------------------------------------------------------
// 4. RoutinesTab: precomputed routine search index
// ---------------------------------------------------------------------------
function legacyFilterRoutines(routines, botNameById, settings, botFilter, statusFilter, query) {
  const q = query.trim().toLowerCase();
  return routines.filter((rt) => {
    const bid = rt.botId || '';
    if (botFilter && bid !== botFilter) return false;
    if (statusFilter === 'enabled' && !rt.enabled) return false;
    if (statusFilter === 'disabled' && rt.enabled) return false;
    if (statusFilter === 'error' && !isRoutineFailing(rt)) return false;
    if (!q) return true;
    const bname = rt.botName || botNameById.get(bid) || bid;
    const hay = [
      rt.name,
      rt.id,
      bid,
      bname,
      rt.prompt,
      rt.cron,
      rt.dailyAt,
      rt.watchCommand,
      rt.harness,
      rt.harness ? harnessDisplayLabel(rt.harness, settings) : '',
      rt.model,
      rt.lastRun?.error,
    ]
      .filter(Boolean)
      .join(' ')
      .toLowerCase();
    return hay.includes(q);
  });
}

test('R10 routineSearch: precomputed index matches legacy filter and speeds up search keystrokes', () => {
  const botNameById = new Map([
    ['bot-1', 'Alpha Bot'],
    ['bot-2', 'Beta Ops'],
    ['bot-3', 'Gamma Deploy'],
  ]);
  const settings = {
    harnesses: [
      { id: 'codex', label: 'Codex CLI' },
      { id: 'claude', label: 'Claude Code' },
    ],
  };
  const routines = Array.from({ length: 500 }, (_, i) => ({
    id: `rt-${i}`,
    botId: `bot-${(i % 3) + 1}`,
    name: `Nightly Sync Job #${i}`,
    prompt: `Check repository health and summarize recent commits for service-${i % 25}`,
    enabled: i % 5 !== 0,
    cron: '0 9 * * *',
    harness: i % 2 === 0 ? 'codex' : 'claude',
    model: i % 2 === 0 ? 'gpt-5.4' : 'claude-sonnet-4',
    lastRun: i % 7 === 0 ? { status: 'error', error: 'timeout waiting for worker' } : { status: 'ok' },
  }));

  const index = buildRoutineSearchIndex(routines, botNameById, settings);

  const queries = [
    ['', 'all', ''],
    ['bot-2', 'enabled', 'service-12'],
    ['', 'error', 'timeout'],
    ['', 'disabled', 'codex cli'],
    ['', 'all', 'nightly sync job #499'],
  ];
  for (const [botFilter, statusFilter, q] of queries) {
    assert.deepEqual(
      filterRoutineSearchEntries(index, botFilter, statusFilter, q),
      legacyFilterRoutines(routines, botNameById, settings, botFilter, statusFilter, q)
    );
  }

  // Benchmark: 50 keystrokes over 500 routines.
  const keystrokes = Array.from({ length: 50 }, (_, k) =>
    k % 2 === 0 ? 'timeout worker'.slice(0, (k % 14) + 1) : 'service-1'.slice(0, (k % 9) + 1)
  );

  const tBefore0 = performance.now();
  let countBefore = 0;
  for (const q of keystrokes) {
    countBefore += legacyFilterRoutines(routines, botNameById, settings, '', 'all', q).length;
  }
  const beforeMs = performance.now() - tBefore0;

  const tAfter0 = performance.now();
  let countAfter = 0;
  const benchIndex = buildRoutineSearchIndex(routines, botNameById, settings);
  for (const q of keystrokes) {
    countAfter += filterRoutineSearchEntries(benchIndex, '', 'all', q).length;
  }
  const afterMs = performance.now() - tAfter0;

  assert.equal(countAfter, countBefore);
  console.log(
    `[R10-bench] routineSearch (500 routines x 50 keystrokes): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms (${(beforeMs / Math.max(afterMs, 0.01)).toFixed(2)}x)`
  );
});

// ---------------------------------------------------------------------------
// 5. Static source guards for component-level R10 optimizations
// ---------------------------------------------------------------------------
test('R10 static guards: hot-path optimizations remain wired in components', () => {
  const wsH264 = readSrc('components/desktop/wsH264Client.ts');
  const drawStart = wsH264.indexOf('export function drawJpegBase64ToDesktopCanvas');
  const drawEnd = wsH264.indexOf('export function getCachedClientHwHevc', drawStart);
  assert.ok(drawStart !== -1 && drawEnd > drawStart, 'drawJpegBase64ToDesktopCanvas must exist');
  const drawJpegBlock = wsH264.slice(drawStart, drawEnd);
  assert.ok(drawJpegBlock.includes('get2dCtx(canvas)'), 'drawJpegBase64ToDesktopCanvas must use cached get2dCtx');
  assert.ok(!drawJpegBlock.includes("canvas.getContext('2d')"), 'drawJpegBase64ToDesktopCanvas must not call getContext directly');

  const useAudio = readSrc('components/desktop/useDesktopAudio.ts');
  assert.ok(useAudio.includes('zeroCopy: true'), 'useDesktopAudio must parse audio frames with zeroCopy: true');
  assert.ok(useAudio.includes('deinterleavePcm16Into'), 'useDesktopAudio must deinterleave directly into AudioBuffer channels');

  const pebbleAvatar = readSrc('lib/pebbleAvatar.ts');
  assert.ok(pebbleAvatar.includes('visibleEntriesScratch'), 'pebbleAvatar tick must reuse visibleEntriesScratch');
  assert.ok(pebbleAvatar.includes('hitSetScratch'), 'pebbleAvatar tick must reuse hitSetScratch');

  const botAvatar = readSrc('components/BotAvatar.tsx');
  assert.ok(botAvatar.includes('BOT_LOOKUP_CACHE'), 'BotAvatar must cache O(1) bot lookups per bots array');

  const routinesTab = readSrc('components/settings/RoutinesTab.tsx');
  assert.ok(routinesTab.includes('buildRoutineSearchIndex'), 'RoutinesTab must use buildRoutineSearchIndex');
  assert.ok(routinesTab.includes('filterRoutineSearchEntries'), 'RoutinesTab must use filterRoutineSearchEntries');
  assert.ok(routinesTab.includes('todayDateStr'), 'RoutinesTab must hoist todayDateStr outside routine list map');

  const projectsTab = readSrc('components/settings/ProjectsTab.tsx');
  assert.ok(projectsTab.includes('activeDetailDerived'), 'ProjectsTab must memoize activeDetailDerived');
  assert.ok(projectsTab.includes('mountNameByNode'), 'ProjectsTab must use O(1) mountNameByNode Map');
});
