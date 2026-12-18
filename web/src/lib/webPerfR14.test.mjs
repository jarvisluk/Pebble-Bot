import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';

import { countLines, parseTagsInput } from './memoryApi.ts';
import { base64ToUint8Array, uint8ArrayToBase64 } from '../components/desktop/desktopFiles.ts';
import {
  DesktopV2Codec,
  DesktopV2Flag,
  DesktopV2MsgType,
  DesktopV2ProtocolError,
  createV2FrameHeader,
  encodeDesktopV2Packet,
  parseDesktopV2FrameHot,
  parseDesktopV2Packet,
} from '../components/desktop/desktopV2Protocol.ts';
import { renderMarkdownHtml } from './markdown.ts';
import { isRippleIdle, taskDisplayTitle } from './tasks.ts';
import { basenameOf, createTaskTab } from './stageTabs.ts';
import { resolveBotList } from './botListLayout.ts';

function benchMs(fn, iterations) {
  fn(0);
  const t0 = performance.now();
  for (let i = 0; i < iterations; i += 1) fn(i);
  return performance.now() - t0;
}

// --- Baseline reference implementations (for equivalence & before/after timing) ---

function baselineCountLines(text) {
  if (!text) return 0;
  return text.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n').length;
}

function baselineParseTagsInput(raw) {
  const seen = new Set();
  const out = [];
  for (const part of raw.split(/[,，]/)) { // i18n:allow-cjk
    const tag = part.trim();
    if (!tag || seen.has(tag)) continue;
    seen.add(tag);
    out.push(tag);
  }
  return out;
}

function baselineBase64ToUint8Array(b64) {
  const clean = b64.replace(/^data:[^;]+;base64,/, '').replace(/\s+/g, '');
  const bin = atob(clean);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i += 1) out[i] = bin.charCodeAt(i);
  return out;
}

function baselineUint8ArrayToBase64(bytes) {
  let bin = '';
  const chunkSize = 0x8000;
  for (let i = 0; i < bytes.length; i += chunkSize) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunkSize));
  }
  return btoa(bin);
}

function baselineIsRippleIdle(ripple, tasks) {
  if (ripple.status !== 'active' && ripple.status !== 'paused') return false;
  const linked = tasks.filter((tk) => tk.rippleId === ripple.id);
  const members = linked.length > 0 ? linked : ripple.members || [];
  if (
    members.some(
      (m) =>
        m.status === 'running' ||
        m.status === 'queued' ||
        m.status === 'waiting_approval' ||
        m.status === 'waiting_question' ||
        m.status === 'waiting_secret' ||
        m.status === 'waiting_takeover' ||
        m.status === 'paused_quota'
    )
  ) {
    return false;
  }
  if (linked.length === 0 && (ripple.activeCount || 0) > 0) return false;
  return true;
}

function baselineTaskDisplayTitle(task) {
  const title = (task.title || task.routineName || '').trim();
  if (title) return title;
  const line = (task.prompt || '').trim().split(/\r?\n/)[0] || task.id;
  return line.length > 80 ? `${line.slice(0, 77)}…` : line;
}

function baselineBasenameOf(rawPath) {
  const clean = (rawPath || '').replace(/\/+$/, '');
  if (!clean) return '';
  const idx = clean.lastIndexOf('/');
  return idx >= 0 ? clean.slice(idx + 1) : clean;
}

function baselineResolveManualGroups(bots, state) {
  const byId = new Map(bots.map((b) => [b.id, b]));
  const pinned = [];
  const pinnedSet = new Set();
  for (const id of state.pinnedIds) {
    const b = byId.get(id);
    if (b) {
      pinned.push(b);
      pinnedSet.add(b.id);
    }
  }
  const groupMap = new Map(state.groups.map((g) => [g.id, g]));
  const groupedSet = new Set();
  for (const g of state.groups) {
    for (const bid of g.botIds) groupedSet.add(bid);
  }
  const emittedGroups = new Set();
  const emittedBots = new Set();
  const manualItems = [];
  for (const e of state.entries) {
    if (e.type === 'group') {
      const g = groupMap.get(e.id);
      if (!g || emittedGroups.has(g.id)) continue;
      emittedGroups.add(g.id);
      const members = g.botIds
        .filter((bid) => !pinnedSet.has(bid) && !emittedBots.has(bid))
        .map((bid) => {
          const b = byId.get(bid);
          if (b) emittedBots.add(bid);
          return b;
        })
        .filter(Boolean);
      manualItems.push({ kind: 'group', group: g, members });
    } else {
      if (pinnedSet.has(e.id) || groupedSet.has(e.id) || emittedBots.has(e.id)) continue;
      const b = byId.get(e.id);
      if (b) {
        emittedBots.add(e.id);
        manualItems.push({ kind: 'bot', bot: b });
      }
    }
  }
  for (const g of state.groups) {
    if (emittedGroups.has(g.id)) continue;
    emittedGroups.add(g.id);
    const members = g.botIds
      .filter((bid) => !pinnedSet.has(bid) && !emittedBots.has(bid))
      .map((bid) => {
        const b = byId.get(bid);
        if (b) emittedBots.add(bid);
        return b;
      })
      .filter(Boolean);
    manualItems.push({ kind: 'group', group: g, members });
  }
  for (const b of bots) {
    if (!pinnedSet.has(b.id) && !emittedBots.has(b.id)) {
      emittedBots.add(b.id);
      manualItems.push({ kind: 'bot', bot: b });
    }
  }
  return { pinned, manualItems };
}

// --- Tests & Benchmarks ---

test('R14: parseDesktopV2FrameHot strict parity & 60fps hot-path benchmark', () => {
  // Valid 4-byte length-prefixed AVCC access unit (1020-byte IDR NAL)
  const payload = new Uint8Array(1024);
  new DataView(payload.buffer).setUint32(0, 1020, false);
  payload[4] = 0x65;
  for (let i = 5; i < payload.length; i += 1) payload[i] = i & 0xff;
  const validBuf = encodeDesktopV2Packet(
    {
      msgType: DesktopV2MsgType.VideoFrame,
      codec: DesktopV2Codec.H264,
      flags: DesktopV2Flag.Key,
      streamEpoch: 3,
      ptsUs: 123_456_789,
      seq: 42,
      width: 1920,
      height: 1080,
      logicalW: 1440,
      logicalH: 900,
      logicalX: -1440,
      logicalY: 0,
    },
    payload
  );

  const expected = parseDesktopV2Packet(validBuf);
  const hotHeader = createV2FrameHeader();
  const hotPayload = parseDesktopV2FrameHot(validBuf, hotHeader);

  assert.equal(hotHeader.version, expected.header.ver);
  assert.equal(hotHeader.msgType, expected.header.msgType);
  assert.equal(hotHeader.codec, expected.header.codec);
  assert.equal(hotHeader.flags, expected.header.flags);
  assert.equal(hotHeader.streamEpoch, expected.header.streamEpoch);
  assert.equal(hotHeader.ptsUs, expected.header.ptsUs);
  assert.equal(hotHeader.seq, expected.header.seq);
  assert.equal(hotHeader.payloadLen, expected.header.payloadLen);
  assert.equal(hotHeader.width, expected.header.width);
  assert.equal(hotHeader.height, expected.header.height);
  assert.equal(hotHeader.logicalW, expected.header.logicalW);
  assert.equal(hotHeader.logicalH, expected.header.logicalH);
  assert.equal(hotHeader.logicalX, expected.header.logicalX);
  assert.equal(hotHeader.logicalY, expected.header.logicalY);
  assert.deepEqual(hotPayload, expected.payload);

  // Strict error parity on malformed frames
  const malformedCases = [
    new Uint8Array(10), // truncated header
    (() => {
      const b = validBuf.slice();
      b[0] = 0x99;
      return b;
    })(), // invalid version
    (() => {
      const b = validBuf.slice();
      b[1] = 0x77;
      return b;
    })(), // invalid msgType
    (() => {
      const b = validBuf.slice();
      b[2] = 0x77;
      return b;
    })(), // invalid codec
    (() => {
      const b = validBuf.slice();
      b[1] = DesktopV2MsgType.StillJPEG;
      return b;
    })(), // StillJPEG with H264 codec mismatch
    (() => {
      const b = validBuf.slice();
      b[24] = 0;
      b[25] = 0;
      return b;
    })(), // zero width
    validBuf.subarray(0, validBuf.length - 4), // truncated payload
    (() => {
      const b = validBuf.slice();
      b[36] = 0xff; // corrupt AVCC NAL length
      return b;
    })(), // invalid AVCC access unit
  ];

  for (const bad of malformedCases) {
    let expectedErr = null;
    try {
      parseDesktopV2Packet(bad);
    } catch (err) {
      expectedErr = err;
    }
    assert.ok(expectedErr instanceof DesktopV2ProtocolError);
    assert.throws(
      () => parseDesktopV2FrameHot(bad, hotHeader),
      (err) =>
        err instanceof DesktopV2ProtocolError &&
        err.code === expectedErr.code &&
        err.message === expectedErr.message
    );
  }

  const iters = 100_000;
  const beforeMs = benchMs(() => {
    parseDesktopV2Packet(validBuf);
  }, iters);
  const afterMs = benchMs(() => {
    parseDesktopV2FrameHot(validBuf, hotHeader);
  }, iters);
  console.log(
    `[r14-bench] parseDesktopV2FrameHot (${iters} frames): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms`
  );
});

test('R14: desktopFiles base64 encode/decode equivalence & benchmark', () => {
  const bytes = new Uint8Array(96 * 1024);
  for (let i = 0; i < bytes.length; i += 1) bytes[i] = (i * 31 + 17) & 0xff;

  const encoded = uint8ArrayToBase64(bytes);
  const baselineEncoded = baselineUint8ArrayToBase64(bytes);
  assert.equal(encoded, baselineEncoded);

  const decoded = base64ToUint8Array(encoded);
  assert.deepEqual(decoded, bytes);

  // Data URI & whitespace edge cases
  const withPrefix = `data:image/png;base64,${encoded.slice(0, 64)}\n  ${encoded.slice(64, 128)}`;
  assert.deepEqual(base64ToUint8Array(withPrefix), baselineBase64ToUint8Array(withPrefix));
  assert.equal(uint8ArrayToBase64(new Uint8Array(0)), '');
  assert.equal(base64ToUint8Array('').length, 0);

  const iters = 80;
  const encBeforeMs = benchMs(() => {
    baselineUint8ArrayToBase64(bytes);
  }, iters);
  const encAfterMs = benchMs(() => {
    uint8ArrayToBase64(bytes);
  }, iters);
  const decBeforeMs = benchMs(() => {
    baselineBase64ToUint8Array(encoded);
  }, iters);
  const decAfterMs = benchMs(() => {
    base64ToUint8Array(encoded);
  }, iters);
  console.log(
    `[r14-bench] uint8ArrayToBase64 (96KB x ${iters}): before=${encBeforeMs.toFixed(2)}ms after=${encAfterMs.toFixed(2)}ms`
  );
  console.log(
    `[r14-bench] base64ToUint8Array (96KB x ${iters}): before=${decBeforeMs.toFixed(2)}ms after=${decAfterMs.toFixed(2)}ms`
  );
});

test('R14: memoryApi countLines & parseTagsInput equivalence & benchmark', () => {
  const lineCases = [
    '',
    'single',
    'single\n',
    'single\r\n',
    'a\nb\nc',
    'a\nb\nc\n',
    'a\r\nb\r\nc\r\n',
    '\n',
    '\r\n',
    '\n\n',
  ];
  for (const s of lineCases) {
    assert.equal(countLines(s), baselineCountLines(s), `countLines mismatch for ${JSON.stringify(s)}`);
  }

  const tagCases = [
    '',
    '  ',
    'alpha, beta, alpha, gamma',
    '中文，英文, 标签，中文,  ', // i18n:allow-cjk
    ',,,a,,,b,,,',
  ];
  for (const s of tagCases) {
    assert.deepEqual(parseTagsInput(s), baselineParseTagsInput(s));
  }

  const bigDoc = `${'line of memory index text with metadata\r\n'.repeat(2000)}`;
  const tagLine = 'perf, web, desktop, terminal, markdown, memory, vault, routines, perf, web';
  const itersLines = 3_000;
  const linesBeforeMs = benchMs(() => baselineCountLines(bigDoc), itersLines);
  const linesAfterMs = benchMs(() => countLines(bigDoc), itersLines);
  const itersTags = 40_000;
  const tagsBeforeMs = benchMs(() => baselineParseTagsInput(tagLine), itersTags);
  const tagsAfterMs = benchMs(() => parseTagsInput(tagLine), itersTags);
  console.log(
    `[r14-bench] countLines (2000 lines x ${itersLines}): before=${linesBeforeMs.toFixed(2)}ms after=${linesAfterMs.toFixed(2)}ms`
  );
  console.log(
    `[r14-bench] parseTagsInput (${itersTags} calls): before=${tagsBeforeMs.toFixed(2)}ms after=${tagsAfterMs.toFixed(2)}ms`
  );
});

test('R14: tasks (isRippleIdle, taskDisplayTitle) & stageTabs (basenameOf, createTaskTab) equivalence & benchmark', () => {
  const tasks = Array.from({ length: 120 }, (_, i) => ({
    id: `t-${i}`,
    rippleId: i % 10 === 0 ? 'rip-1' : `rip-${i % 10}`,
    status: i === 60 ? 'running' : 'completed',
    prompt: `${'First line of a very long multi-line task prompt for benchmark testing purposes '.repeat(2)}\r\n${'Detail line\n'.repeat(30)}`,
  }));
  const rippleActive = { id: 'rip-1', status: 'active', activeCount: 0, members: [] };
  const rippleIdle = { id: 'rip-2', status: 'active', activeCount: 0, members: [] };
  const rippleNoLinks = { id: 'rip-99', status: 'active', activeCount: 1, members: [] };

  for (const r of [rippleActive, rippleIdle, rippleNoLinks]) {
    assert.equal(isRippleIdle(r, tasks), baselineIsRippleIdle(r, tasks));
  }

  for (const tk of tasks.slice(0, 5)) {
    assert.equal(taskDisplayTitle(tk), baselineTaskDisplayTitle(tk));
  }

  const paths = ['', '/', '///', 'foo/bar/baz.ts', 'foo/bar/dir///', 'plain.md', '/single/'];
  for (const p of paths) {
    assert.equal(basenameOf(p), baselineBasenameOf(p));
  }

  const tab = createTaskTab({
    id: 'tk-1',
    prompt: 'Fix hot path\r\nMore details here\nEven more',
    kind: 'worker',
    deviceId: 'mac-mini',
  });
  assert.equal(tab.title, 'Fix hot path');
  assert.equal(tab.subtitle, 'worker · mac-mini');

  const iters = 30_000;
  const rippleBeforeMs = benchMs(() => baselineIsRippleIdle(rippleActive, tasks), iters);
  const rippleAfterMs = benchMs(() => isRippleIdle(rippleActive, tasks), iters);
  const titleBeforeMs = benchMs(() => baselineTaskDisplayTitle(tasks[0]), iters);
  const titleAfterMs = benchMs(() => taskDisplayTitle(tasks[0]), iters);
  const baseBeforeMs = benchMs(() => baselineBasenameOf('web/src/components/desktop/wsH264Client.ts///'), iters);
  const baseAfterMs = benchMs(() => basenameOf('web/src/components/desktop/wsH264Client.ts///'), iters);
  console.log(
    `[r14-bench] isRippleIdle (120 tasks x ${iters}): before=${rippleBeforeMs.toFixed(2)}ms after=${rippleAfterMs.toFixed(2)}ms`
  );
  console.log(
    `[r14-bench] taskDisplayTitle (${iters} calls): before=${titleBeforeMs.toFixed(2)}ms after=${titleAfterMs.toFixed(2)}ms`
  );
  console.log(
    `[r14-bench] basenameOf (${iters} calls): before=${baseBeforeMs.toFixed(2)}ms after=${baseAfterMs.toFixed(2)}ms`
  );
});

test('R14: botListLayout manual mode equivalence & benchmark', () => {
  const bots = Array.from({ length: 80 }, (_, i) => ({
    id: `bot-${i}`,
    name: `Bot ${i}`,
  }));
  const state = {
    sortMode: 'manual',
    pinnedIds: ['bot-0', 'bot-1'],
    groups: Array.from({ length: 10 }, (_, g) => ({
      id: `grp-${g}`,
      name: `Group ${g}`,
      collapsed: false,
      botIds: Array.from({ length: 6 }, (_, j) => `bot-${g * 6 + j + 2}`),
    })),
    entries: [
      ...Array.from({ length: 8 }, (_, g) => ({ type: 'group', id: `grp-${g}` })),
      { type: 'bot', id: 'bot-70' },
      { type: 'bot', id: 'bot-71' },
    ],
  };

  const resolved = resolveBotList(state, bots, {}, '');
  const expected = baselineResolveManualGroups(bots, state);
  assert.deepEqual(resolved.pinned, expected.pinned);
  assert.deepEqual(resolved.manualItems, expected.manualItems);

  const iters = 10_000;
  const beforeMs = benchMs(() => baselineResolveManualGroups(bots, state), iters);
  const afterMs = benchMs(() => resolveBotList(state, bots, {}, ''), iters);
  console.log(
    `[r14-bench] resolveBotList manual (80 bots, 10 groups x ${iters}): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms`
  );
});

test('R14: markdown math, underscore boundaries, tables & bare URLs non-regression & benchmark', () => {
  const sample = [
    '# Math & Table Benchmark',
    '',
    'Inline math: $\\frac{\\sin(\\alpha) + \\cos(\\beta)}{\\sqrt[3]{x^2 + \\hat{y}_i}} \\leq \\infty$ and snake_case_ident with _italic_ and __bold__.',
    '',
    'See https://example.com/docs/path_(v2). and https://example.com/test, plus [link](https://example.com).',
    '',
    '| Metric | Before | After |',
    '|:---|---:|:---:|',
    '| Frame parse | 12.0ms | 1.5ms |',
    '| Line count | 8.4ms | 0.6ms |',
    '',
    '  - Nested item _one_ with `code`',
    '    - Deeper item **two**',
    '',
    '$$',
    '\\sum_{i=1}^{n} \\log(x_i) \\approx \\int_0^1 \\exp(-t) \\, dt',
    '$$',
  ].join('\n');

  const html = renderMarkdownHtml(sample, 'Copy');
  assert.ok(html.includes('md-frac'));
  assert.ok(html.includes('md-sqrt'));
  assert.ok(html.includes('snake_case_ident'));
  assert.ok(html.includes('<em>italic</em>'));
  assert.ok(html.includes('<strong>bold</strong>'));
  assert.ok(html.includes('text-align:left'));
  assert.ok(html.includes('text-align:right'));
  assert.ok(html.includes('text-align:center'));
  assert.ok(html.includes('href="https://example.com/docs/path_(v2)"'));
  assert.ok(html.includes('md-indent-1'));
  assert.ok(html.includes('md-indent-2'));

  const iters = 1_500;
  const renderMs = benchMs((i) => {
    renderMarkdownHtml(`${sample}\n<!-- ${i} -->`, 'Copy');
  }, iters);
  console.log(`[r14-bench] renderMarkdownHtml math+table+inline (${iters} docs): ${renderMs.toFixed(2)}ms`);
});
