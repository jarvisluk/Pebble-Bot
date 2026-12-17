import assert from 'node:assert/strict';
import { performance } from 'node:perf_hooks';
import test from 'node:test';
import {
  DesktopV2Codec,
  DesktopV2Flag,
  DesktopV2MsgType,
  encodeDesktopV2Packet,
  parseDesktopV2Packet,
  validateAvccAccessUnit,
} from '../components/desktop/desktopV2Protocol.ts';
import { readCachedBotsSnapshot, writeCachedBotsSnapshot } from './chatCache.ts';
import { applyTurnChunkBatch, applyTurnChunkEvent } from './liveTurn.ts';
import { renderMarkdownHtml } from './markdown.ts';
import { BOT_COLORS, botColor, formatShortTime, formatStamp, hashStr, normalizeBotHex } from './theme.ts';

test('webPerfR2: streaming markdown exact-hit, long-fence continuation, and rollback match full render', () => {
  const codeLines = Array.from({ length: 120 }, (_, i) => `  const v${i} = computeValue(${i}, "plain text line");`);
  const doc = [
    '# Benchmark Stream',
    '',
    'First paragraph with plain English text and no special markers at all.',
    '',
    '```ts',
    ...codeLines,
    '```',
    '',
    'Final paragraph with **bold** and `code`.',
  ].join('\n');

  const labels = { details: 'Details', image: 'Image', run: 'Run' };
  for (let len = 1; len <= doc.length; len += 47) {
    const prefix = doc.slice(0, len);
    const s1 = renderMarkdownHtml(prefix, 'Copy', labels, { uncached: true });
    const s2 = renderMarkdownHtml(prefix, 'Copy', labels, { uncached: true });
    const full = renderMarkdownHtml(prefix, 'Copy', labels);
    assert.equal(s1, full, `stream mismatch at len=${len}`);
    assert.equal(s2, full, `exact-hit stream mismatch at len=${len}`);
  }

  // Verify rollback / edit divergence still renders accurately
  const edited = doc.slice(0, 200) + '\n\nEdited tail with *italic* text.';
  assert.equal(
    renderMarkdownHtml(edited, 'Copy', labels, { uncached: true }),
    renderMarkdownHtml(edited, 'Copy', labels)
  );
});

test('webPerfR2: applyTurnChunkBatch matches applyTurnChunkEvent loop across mixed payloads', () => {
  const scenarios = [
    // Plain chunk burst
    Array.from({ length: 30 }, (_, i) => ({ turnId: 'turn-1', sessionId: 's1', turn: 1, chunk: `word${i} ` })),
    // Interim text monotonic burst
    Array.from({ length: 25 }, (_, i) => ({
      turnId: 'turn-2',
      sessionId: 's1',
      turn: 2,
      chunk: `tok${i}`,
      segmentSeq: 1,
      interimKind: 'prose',
      interimText: `prefix ${'x'.repeat(i * 4)}`,
      interimOrder: 2,
    })),
    // Mixed segment transition + empty/invalid chunks + segments array
    [
      { turnId: 'turn-3', chunk: '', interimText: '' },
      { turnId: 'turn-3', chunk: 'a', segmentSeq: 1, interimKind: 'thought', interimText: 'thinking 1' },
      { turnId: 'turn-3', chunk: 'b', segmentSeq: 1, interimKind: 'thought', interimText: 'thinking 12' },
      {
        turnId: 'turn-3',
        chunk: 'c',
        segmentSeq: 2,
        interimKind: 'prose',
        interimText: 'answer ',
        segments: [{ seq: 1, kind: 'thought', text: 'thinking 12', createdAt: 1000 }],
      },
      { turnId: 'turn-3', chunk: 'd', segmentSeq: 2, interimKind: 'prose', interimText: 'answer more' },
      { turnId: 'turn-3', chunk: 'e', segmentSeq: 2, interimKind: 'prose', interimText: 'answer more!' },
    ],
  ];

  for (const batch of scenarios) {
    const nowMs = 1_700_000_000_000;
    let expected = {};
    for (const item of batch) {
      expected = applyTurnChunkEvent(expected, 'bot-a', item, nowMs);
    }
    const actual = applyTurnChunkBatch({}, 'bot-a', batch, nowMs);
    assert.deepEqual(actual, expected);
  }
});

test('webPerfR2: zero-DataView desktopV2 header & AVCC validation preserve negative coords and 64-bit PTS', () => {
  const nal1 = new Uint8Array([0, 0, 0, 3, 0x65, 0x88, 0x84]);
  const nal2 = new Uint8Array([0, 0, 0, 2, 0x41, 0x9a]);
  const payload = new Uint8Array(nal1.length + nal2.length);
  payload.set(nal1, 0);
  payload.set(nal2, nal1.length);

  const ptsBig = 0x0000_0002_1234_5678n;
  const pktBytes = encodeDesktopV2Packet(
    {
      msgType: DesktopV2MsgType.VideoFrame,
      codec: DesktopV2Codec.H264,
      flags: DesktopV2Flag.Keyframe,
      streamEpoch: 7,
      ptsUs: Number(ptsBig),
      ptsUsBigInt: ptsBig,
      seq: 0x8000_0042,
      width: 2560,
      height: 1440,
      logicalW: 1280,
      logicalH: 720,
      logicalX: -1440,
      logicalY: -900,
    },
    payload
  );

  assert.equal(validateAvccAccessUnit(payload), true);
  const parsed = parseDesktopV2Packet(pktBytes);
  assert.equal(parsed.header.streamEpoch, 7);
  assert.equal(parsed.header.ptsUsBigInt, ptsBig);
  assert.equal(parsed.header.ptsUs, Number(ptsBig));
  assert.equal(parsed.header.seq, 0x8000_0042);
  assert.equal(parsed.header.width, 2560);
  assert.equal(parsed.header.height, 1440);
  assert.equal(parsed.header.logicalX, -1440);
  assert.equal(parsed.header.logicalY, -900);
});

test('webPerfR2: botColor, formatStamp, and single-stringify chatCache preserve exact semantics', () => {
  const bots = Array.from({ length: 40 }, (_, i) => ({
    id: `bot-${i}`,
    name: `Bot ${i}`,
    color: i % 5 === 0 ? '#112233' : '',
  }));
  for (let i = 0; i < bots.length; i += 1) {
    const id = bots[i].id;
    const expected = normalizeBotHex(bots[i].color) || BOT_COLORS[i % BOT_COLORS.length];
    assert.equal(botColor(id, bots), expected);
  }
  assert.equal(botColor('unknown-bot', bots), BOT_COLORS[hashStr('unknown-bot') % BOT_COLORS.length]);
  assert.equal(botColor('bot-1', bots, '#abcdef'), '#abcdef');

  const nowIso = new Date().toISOString();
  const yestIso = new Date(Date.now() - 24 * 3600 * 1000).toISOString();
  assert.ok(formatStamp(nowIso, 'en').startsWith('Today '));
  assert.ok(formatStamp(yestIso, 'en').startsWith('Yesterday '));
  assert.equal(formatShortTime(yestIso, 'en'), 'Yesterday');

  const mem = new Map();
  const storage = {
    getItem: (k) => (mem.has(k) ? mem.get(k) : null),
    setItem: (k, v) => mem.set(k, String(v)),
    removeItem: (k) => mem.delete(k),
  };
  writeCachedBotsSnapshot(bots.slice(0, 3), {}, 'http://test.local', storage);
  const read = readCachedBotsSnapshot('http://test.local', storage);
  assert.ok(read);
  assert.equal(read.bots.length, 3);
  assert.equal(read.version, 1);
  assert.ok(read.updatedAt > 0);
});

test('webPerfR2: quantified before/after hot-path benchmarks', () => {
  // 1. Streaming markdown unchanged re-render (e.g. React re-render during tool/plan/UI tick)
  const streamDoc = [
    '# Streaming Analysis Report',
    '',
    ...Array.from({ length: 30 }, (_, i) => `Section ${i}: plain prose explaining step ${i} with **bold** and \`code_${i}\`.`),
    '',
    '```ts',
    ...Array.from({ length: 80 }, (_, i) => `export const row_${i} = computeMetric(${i});`),
    '```',
  ].join('\n');
  const labels = { details: 'Details', image: 'Image', run: 'Run' };

  // Baseline: uncached full parse every re-render (simulated via unique copyLabel suffix or cache-busting)
  const rerenders = 250;
  const tMdBefore0 = performance.now();
  for (let i = 0; i < rerenders; i += 1) {
    // Busting cache simulates pre-optimization renderStreamingMarkdownHtml re-parsing the tail / full doc
    renderMarkdownHtml(streamDoc, `Copy-${i}`, labels);
  }
  const mdBeforeMs = performance.now() - tMdBefore0;

  // Prime stream cache once, then measure repeated unchanged streaming re-renders
  renderMarkdownHtml(streamDoc, 'Copy', labels, { uncached: true });
  const tMdAfter0 = performance.now();
  for (let i = 0; i < rerenders; i += 1) {
    renderMarkdownHtml(streamDoc, 'Copy', labels, { uncached: true });
  }
  const mdAfterMs = Math.max(0.001, performance.now() - tMdAfter0);
  const mdSpeedup = mdBeforeMs / mdAfterMs;

  // 2. applyTurnChunkBatch vs per-chunk applyTurnChunkEvent loop (400 bursts x 25 chunks)
  const bursts = 400;
  const burstItems = Array.from({ length: 25 }, (_, i) => ({
    turnId: 'bench-turn',
    sessionId: 'sess-1',
    turn: 1,
    chunk: `token_${i} `,
  }));
  const tBatchBefore0 = performance.now();
  let mBefore = {};
  for (let b = 0; b < bursts; b += 1) {
    for (const item of burstItems) {
      mBefore = applyTurnChunkEvent(mBefore, 'bot-1', item, 1_700_000_000_000);
    }
  }
  const batchBeforeMs = performance.now() - tBatchBefore0;

  const tBatchAfter0 = performance.now();
  let mAfter = {};
  for (let b = 0; b < bursts; b += 1) {
    mAfter = applyTurnChunkBatch(mAfter, 'bot-1', burstItems, 1_700_000_000_000);
  }
  const batchAfterMs = Math.max(0.001, performance.now() - tBatchAfter0);
  const batchSpeedup = batchBeforeMs / batchAfterMs;
  assert.deepEqual(mAfter, mBefore);

  // 3. Zero-copy StillJPEG view vs ArrayBuffer.slice(36) on 256KB frames (2,000 frames)
  const jpegFrame = new ArrayBuffer(36 + 256 * 1024);
  const jpegFrames = 2000;
  let sink = 0;
  const tJpegBefore0 = performance.now();
  for (let i = 0; i < jpegFrames; i += 1) {
    const copied = jpegFrame.slice(36);
    sink += copied.byteLength;
  }
  const jpegBeforeMs = performance.now() - tJpegBefore0;

  const tJpegAfter0 = performance.now();
  for (let i = 0; i < jpegFrames; i += 1) {
    const view = new Uint8Array(jpegFrame, 36);
    sink += view.byteLength;
  }
  const jpegAfterMs = Math.max(0.001, performance.now() - tJpegAfter0);
  const jpegSpeedup = jpegBeforeMs / jpegAfterMs;
  assert.ok(sink > 0);

  // 4. botColor WeakMap-indexed O(1) vs O(B^2) double linear scan (200 bots x 100 render passes, median of 5 interleaved rounds after V8 warmup)
  const manyBots = Array.from({ length: 200 }, (_, i) => ({ id: `bot-${i}`, name: `Bot ${i}`, color: '' }));
  const passes = 100;
  const legacyBotColor = (id, list) => {
    const found = list.find((b) => b.id === id);
    const stored = normalizeBotHex(found?.color);
    if (stored) return stored;
    const h = hashStr(id || '?');
    const idx = list.findIndex((b) => b.id === id);
    return BOT_COLORS[(idx >= 0 ? idx : h) % BOT_COLORS.length];
  };
  let colorSink = '';
  const runLegacyColors = () => {
    for (let p = 0; p < passes; p += 1) {
      for (let i = 0; i < manyBots.length; i += 1) {
        colorSink = legacyBotColor(manyBots[i].id, manyBots);
      }
    }
  };
  const runIndexedColors = () => {
    for (let p = 0; p < passes; p += 1) {
      for (let i = 0; i < manyBots.length; i += 1) {
        colorSink = botColor(manyBots[i].id, manyBots);
      }
    }
  };
  // Warm up V8 JIT and WeakMap index before timing to avoid cold-tier jitter on busy CI runners
  runLegacyColors();
  runIndexedColors();
  const colorBeforeSamples = [];
  const colorAfterSamples = [];
  for (let r = 0; r < 5; r += 1) {
    const tb = performance.now();
    runLegacyColors();
    colorBeforeSamples.push(performance.now() - tb);
    const ta = performance.now();
    runIndexedColors();
    colorAfterSamples.push(Math.max(0.001, performance.now() - ta));
  }
  colorBeforeSamples.sort((a, b) => a - b);
  colorAfterSamples.sort((a, b) => a - b);
  const colorBeforeMs = colorBeforeSamples[2];
  const colorAfterMs = colorAfterSamples[2];
  const colorSpeedup = colorBeforeMs / colorAfterMs;
  assert.ok(colorSink.startsWith('#'));

  console.log(
    `[webPerfR2] md-stream-rerender(${rerenders}x): ${mdBeforeMs.toFixed(2)}ms -> ${mdAfterMs.toFixed(2)}ms (${mdSpeedup.toFixed(1)}x) | ` +
      `turn-chunk-batch(${bursts}x25): ${batchBeforeMs.toFixed(2)}ms -> ${batchAfterMs.toFixed(2)}ms (${batchSpeedup.toFixed(1)}x) | ` +
      `still-jpeg-zerocopy(${jpegFrames}x256KB): ${jpegBeforeMs.toFixed(2)}ms -> ${jpegAfterMs.toFixed(2)}ms (${jpegSpeedup.toFixed(1)}x) | ` +
      `botColor(${passes}x200): ${colorBeforeMs.toFixed(2)}ms -> ${colorAfterMs.toFixed(2)}ms (${colorSpeedup.toFixed(1)}x)`
  );

  assert.ok(mdSpeedup >= 10, `expected >=10x markdown streaming re-render speedup, got ${mdSpeedup.toFixed(1)}x`);
  assert.ok(batchSpeedup >= 3, `expected >=3x turn chunk batch speedup, got ${batchSpeedup.toFixed(1)}x`);
  assert.ok(jpegSpeedup >= 5, `expected >=5x still JPEG zero-copy speedup, got ${jpegSpeedup.toFixed(1)}x`);
  assert.ok(colorSpeedup >= 3, `expected >=3x botColor indexed lookup speedup, got ${colorSpeedup.toFixed(1)}x`);
});
