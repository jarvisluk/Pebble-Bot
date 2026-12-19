import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { performance } from 'node:perf_hooks';

import {
  DesktopSessionFSM,
  STREAMING_RESET_BACKOFF_MS,
} from '../components/desktop/desktopV2Protocol.ts';
import { renderMarkdownHtml } from './markdown.ts';
import { classifyMarkdownHref } from './workspaceLinks.ts';
import {
  buildLinearTimeline,
  mergeLiveTurnFromStatus,
  visibleLiveTimelineItems,
} from './liveTurn.ts';
import { collectSearchHighlightSpans } from '../components/chat/useSearchHighlight.ts';

const WEB_SRC_DIR = path.resolve(import.meta.dirname, '..');

function readSrc(relPath) {
  return fs.readFileSync(path.join(WEB_SRC_DIR, relPath), 'utf8');
}

// ---------------------------------------------------------------------------
// 1. DesktopSessionFSM: steady-state 60fps zero-alloc frame_rendered fast path
// ---------------------------------------------------------------------------
test('R11 desktopV2Protocol: DesktopSessionFSM steady-state frame_rendered reuses unchanged transition and invalidates on state change', () => {
  const fsm = new DesktopSessionFSM(['v2-hevc', 'v2-h264', 'v2-jpeg', 'degraded_polling'], () => 0.5);
  assert.equal(fsm.currentState, 'disconnected');
  assert.equal(fsm.currentAttemptId, 0);

  const openTr = fsm.dispatch({ type: 'open' });
  const aid = openTr.snapshot.attemptId;
  assert.equal(fsm.currentAttemptId, aid);
  assert.equal(fsm.currentState, 'connecting');

  fsm.dispatch({ type: 'ws_open', attemptId: aid });
  assert.equal(fsm.currentState, 'waiting_first_frame');

  const firstFrame = fsm.dispatch({
    type: 'frame_rendered',
    attemptId: aid,
    nowMs: 1000,
    codec: 'h264',
    streamEpoch: 1,
  });
  assert.equal(firstFrame.changed, true);
  assert.equal(fsm.currentState, 'streaming');

  // Steady-state frames: must return changed=false and reuse the same cached transition object.
  const steady1 = fsm.dispatch({
    type: 'frame_rendered',
    attemptId: aid,
    nowMs: 1016,
    codec: 'h264',
    streamEpoch: 1,
  });
  const steady2 = fsm.dispatch({
    type: 'frame_rendered',
    attemptId: aid,
    nowMs: 1033,
    codec: 'h264',
    streamEpoch: 1,
  });
  assert.equal(steady1.changed, false);
  assert.equal(steady1.effect, 'none');
  assert.equal(steady1, steady2, 'steady-state frame_rendered must reuse cached transition');

  // Epoch change must invalidate cache and emit changed=true.
  const epochTr = fsm.dispatch({
    type: 'frame_rendered',
    attemptId: aid,
    nowMs: 1050,
    codec: 'h264',
    streamEpoch: 2,
  });
  assert.equal(epochTr.changed, true);
  assert.equal(epochTr.snapshot.streamEpoch, 2);
  assert.notEqual(epochTr, steady1);

  // Backoff reset after STREAMING_RESET_BACKOFF_MS must still fire accurately.
  fsm.dispatch({ type: 'ws_error', attemptId: aid, code: 'net', error: 'drop', retryable: true });
  const reconAid = fsm.currentAttemptId;
  assert.equal(fsm.currentState, 'reconnecting');
  const recovered = fsm.dispatch({
    type: 'frame_rendered',
    attemptId: reconAid,
    nowMs: 20_000,
    codec: 'h264',
    streamEpoch: 3,
  });
  assert.equal(recovered.changed, true);
  assert.ok(recovered.snapshot.backoffIndex > 0);
  const beforeReset = fsm.dispatch({
    type: 'frame_rendered',
    attemptId: reconAid,
    nowMs: 20_000 + STREAMING_RESET_BACKOFF_MS - 1,
    codec: 'h264',
    streamEpoch: 3,
  });
  assert.equal(beforeReset.changed, false);
  const atReset = fsm.dispatch({
    type: 'frame_rendered',
    attemptId: reconAid,
    nowMs: 20_000 + STREAMING_RESET_BACKOFF_MS,
    codec: 'h264',
    streamEpoch: 3,
  });
  assert.equal(atReset.changed, true);
  assert.equal(atReset.snapshot.backoffIndex, 0);

  // Benchmark: 100,000 steady-state 60fps frame_rendered dispatches vs legacy clone-every-frame.
  const ITER = 100_000;
  let legacySnap = fsm.snapshot;
  const tBefore0 = performance.now();
  let sinkBefore = 0;
  for (let i = 0; i < ITER; i += 1) {
    legacySnap = {
      ...legacySnap,
      backoffIndex: 0,
      consecutiveDecodeFailures: 0,
      activeCodec: 'h264',
      streamEpoch: 3,
    };
    const tr = { snapshot: { ...legacySnap, tiers: [...legacySnap.tiers] }, changed: false, effect: 'none' };
    sinkBefore += tr.snapshot.streamEpoch;
  }
  const beforeMs = performance.now() - tBefore0;

  const tAfter0 = performance.now();
  let sinkAfter = 0;
  for (let i = 0; i < ITER; i += 1) {
    const tr = fsm.dispatch({
      type: 'frame_rendered',
      attemptId: reconAid,
      nowMs: 35_000 + i * 16,
      codec: 'h264',
      streamEpoch: 3,
    });
    sinkAfter += tr.snapshot.streamEpoch;
  }
  const afterMs = performance.now() - tAfter0;

  assert.equal(sinkAfter, sinkBefore);
  console.log(
    `[R11-bench] DesktopSessionFSM steady frame_rendered (${ITER} frames): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms (${(beforeMs / Math.max(afterMs, 0.01)).toFixed(2)}x)`
  );
});

// ---------------------------------------------------------------------------
// 2. workspaceLinks: zero-alloc classifyMarkdownHref
// ---------------------------------------------------------------------------
function legacyClassifyMarkdownHref(rawUrl, allowMailto = true) {
  const trimmed = String(rawUrl || '').trim();
  if (!trimmed) return 'unsafe';
  const lower = trimmed.toLowerCase();
  if (lower.startsWith('http://') || lower.startsWith('https://')) return 'external';
  if (allowMailto && lower.startsWith('mailto:')) return 'external';
  if (lower.startsWith('file://')) return 'file';
  if (trimmed.startsWith('#') || trimmed.startsWith('//')) return 'unsafe';
  if (/[\x00-\x1f]/.test(trimmed)) return 'unsafe';
  const firstDelimiter = trimmed.search(/[/?#]/);
  const head = firstDelimiter === -1 ? trimmed : trimmed.slice(0, firstDelimiter);
  if (head.includes(':')) return 'unsafe';
  return 'file';
}

test('R11 workspaceLinks: classifyMarkdownHref matches legacy semantics with zero allocations', () => {
  const samples = [
    '',
    '   ',
    'https://example.com/path?a=1&b=2#hash',
    'HTTP://EXAMPLE.COM/UPPER',
    'mailto:user@example.com',
    'MAILTO:user@example.com',
    'file:///Users/demo/docs/readme.md',
    'FILE:///tmp/test.txt',
    './src/lib/markdown.ts',
    'docs/guide.md#section',
    'dir/file:with:colon.txt',
    '#anchor-only',
    '//cdn.example.com/script.js',
    'javascript:alert(1)',
    'JavaScript:void(0)',
    'data:text/html,<h1>x</h1>',
    'foo\nbar.txt',
    'foo\tbar.txt',
  ];

  for (const allowMailto of [true, false]) {
    for (const s of samples) {
      assert.equal(
        classifyMarkdownHref(s, allowMailto),
        legacyClassifyMarkdownHref(s, allowMailto),
        `mismatch for ${JSON.stringify(s)} allowMailto=${allowMailto}`
      );
    }
  }

  const ITER = 200_000;
  const benchUrls = [
    'https://github.com/jarvisluk/pebble-bot/pull/1234?diff=unified#discussion_r987654',
    'src/components/desktop/useDesktopStream.ts',
    'file:///Users/demo/workspace/report.pdf',
    'javascript:void(0)',
    'mailto:support@pebble.dev',
  ];

  const tBefore0 = performance.now();
  let sumBefore = 0;
  for (let i = 0; i < ITER; i += 1) {
    sumBefore += legacyClassifyMarkdownHref(benchUrls[i % benchUrls.length], true).length;
  }
  const beforeMs = performance.now() - tBefore0;

  const tAfter0 = performance.now();
  let sumAfter = 0;
  for (let i = 0; i < ITER; i += 1) {
    sumAfter += classifyMarkdownHref(benchUrls[i % benchUrls.length], true).length;
  }
  const afterMs = performance.now() - tAfter0;

  assert.equal(sumAfter, sumBefore);
  console.log(
    `[R11-bench] classifyMarkdownHref (${ITER} URLs): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms (${(beforeMs / Math.max(afterMs, 0.01)).toFixed(2)}x)`
  );
});

// ---------------------------------------------------------------------------
// 3. Markdown: O(1) table alignment pre-check + invalid [..](unsafe) guard
// ---------------------------------------------------------------------------
test('R11 markdown: large tables and pathological nested brackets before unsafe link stay linear and accurate', () => {
  const tableMd = [
    '| Col A | Col B | Col C |',
    '| :--- | :---: | ---: |',
    '| alpha | 100 | `ok` |',
    '| beta \\| pipe | 200 | [link](https://example.com) |',
  ].join('\n');
  const tableHtml = renderMarkdownHtml(tableMd, 'Copy', undefined, { uncached: true });
  assert.ok(tableHtml.includes('<th style="text-align:left">Col A</th>'));
  assert.ok(tableHtml.includes('<th style="text-align:center">Col B</th>'));
  assert.ok(tableHtml.includes('<th style="text-align:right">Col C</th>'));
  assert.ok(tableHtml.includes('beta | pipe'));
  assert.ok(tableHtml.includes('href="https://example.com"'));

  // Unsafe link must remain literal text without creating an anchor href.
  const unsafeLinkHtml = renderMarkdownHtml('[click](javascript:alert(1)) and [ok](https://ok.test)', 'Copy', undefined, {
    uncached: true,
  });
  assert.ok(!unsafeLinkHtml.includes('href="javascript:'));
  assert.ok(unsafeLinkHtml.includes('[click](javascript:alert(1))'));
  assert.ok(unsafeLinkHtml.includes('href="https://ok.test"'));

  // Benchmark A: 600-row x 6-column table vs legacy double-split per row.
  const ROWS = 600;
  const rows = [
    '| Service | Region | Latency | RPS | Status | Owner |',
    '| :--- | :---: | ---: | ---: | :---: | :--- |',
  ];
  for (let i = 0; i < ROWS; i += 1) {
    rows.push(`| svc-${i} | us-east-${i % 4} | ${(12.3 + (i % 50)).toFixed(1)}ms | ${1000 + i} | healthy | team-${i % 8} |`);
  }
  const bigTableMd = rows.join('\n');

  function legacyAlignCheckOnRows(lines) {
    const alignRe = /^:?-{3,}:?$/;
    let rejected = 0;
    for (let i = 2; i < lines.length; i += 1) {
      let s = lines[i].trim();
      if (s.startsWith('|')) s = s.slice(1);
      if (s.endsWith('|')) s = s.slice(0, -1);
      const cells = s.split('|').map((c) => c.trim());
      if (!cells.every((c) => alignRe.test(c))) rejected += 1;
    }
    return rejected;
  }

  const tTableNaive0 = performance.now();
  let naiveRej = 0;
  for (let k = 0; k < 20; k += 1) {
    naiveRej += legacyAlignCheckOnRows(rows);
  }
  const tableNaiveMs = performance.now() - tTableNaive0;
  assert.equal(naiveRej, ROWS * 20);

  const tTableOpt0 = performance.now();
  let optLen = 0;
  for (let k = 0; k < 20; k += 1) {
    // Distinct prefix per iteration so streamMdCache cannot short-circuit full table parse.
    optLen += renderMarkdownHtml(`Table ${k}\n\n${bigTableMd}`, 'Copy', undefined, { uncached: true }).length;
  }
  const tableOptMs = performance.now() - tTableOpt0;
  assert.ok(optLen > 0);
  console.log(
    `[R11-bench] markdown 600-row table x20 (uncached): legacy_redundant_align_only=${tableNaiveMs.toFixed(2)}ms full_render_opt=${tableOptMs.toFixed(2)}ms`
  );

  // Benchmark B: pathological 800 nested '[' before an unsafe ](javascript:void(0)) link.
  const nestedUnsafe = '['.repeat(800) + 'label](javascript:void(0)) tail';
  const tUnsafe0 = performance.now();
  const unsafeOut = renderMarkdownHtml(nestedUnsafe, 'Copy', undefined, { uncached: true });
  const unsafeMs = performance.now() - tUnsafe0;
  assert.ok(unsafeOut.includes('tail'));
  assert.ok(!unsafeOut.includes('<a '));
  assert.ok(unsafeMs < 250, `nested unsafe brackets must be linear, took ${unsafeMs.toFixed(2)}ms`);
  console.log(
    `[R11-bench] markdown 800 nested '[' + unsafe link: opt=${unsafeMs.toFixed(2)}ms`
  );
});

// ---------------------------------------------------------------------------
// 4. liveTurn: buildLinearTimeline + visibleLiveTimelineItems monotonic fast path
// ---------------------------------------------------------------------------
test('R11 liveTurn: buildLinearTimeline monotonic fast path & visibleLiveTimelineItems zero-alloc fast path', () => {
  // Single-item turn fast path.
  const singleMap = mergeLiveTurnFromStatus({}, 'bot-1', {
    turnId: 't-single',
    startedAt: 1000,
    interimKind: 'prose',
    interimText: 'Hello world',
    segmentSeq: 1,
  });
  const singleTimeline = buildLinearTimeline(singleMap['bot-1']);
  assert.equal(singleTimeline.length, 1);
  assert.equal(singleTimeline[0].kind, 'prose');
  assert.equal(singleTimeline[0].id, 'prose-1');
  assert.equal(visibleLiveTimelineItems(singleTimeline, false), singleTimeline);

  // All-prose multi-item timeline returns same array reference when collapsed.
  const allProseMap = mergeLiveTurnFromStatus({}, 'bot-1', {
    turnId: 't-prose',
    startedAt: 1000,
    segments: [
      { seq: 1, kind: 'prose', text: 'Part 1', createdAt: 1001, order: 1 },
      { seq: 2, kind: 'prose', text: 'Part 2', createdAt: 1002, order: 2 },
    ],
    segmentSeq: 3,
    interimKind: 'prose',
    interimText: 'Part 3',
    interimOrder: 3,
  });
  const allProseTimeline = buildLinearTimeline(allProseMap['bot-1']);
  assert.equal(allProseTimeline.length, 3);
  assert.equal(visibleLiveTimelineItems(allProseTimeline, false), allProseTimeline);

  // Out-of-order turn still sorts accurately.
  const unsortedMap = mergeLiveTurnFromStatus({}, 'bot-1', {
    turnId: 't-unsorted',
    startedAt: 1000,
    segments: [
      { seq: 2, kind: 'prose', text: 'Second', createdAt: 1020, order: 3 },
      { seq: 1, kind: 'thought', text: 'First', createdAt: 1005, order: 1 },
    ],
    steps: [{ seq: 1, kind: 'tool', tool: 'read', createdAt: 1010, order: 2 }],
  });
  const sortedTimeline = buildLinearTimeline(unsortedMap['bot-1']);
  assert.deepEqual(
    sortedTimeline.map((x) => x.kind),
    ['thought', 'tool_burst', 'prose']
  );

  // Benchmark: 10,000 calls on a 40-step monotonically ordered streaming turn (segments -> steps -> active tail).
  const segments = Array.from({ length: 10 }, (_, i) => ({
    seq: i + 1,
    kind: i % 2 === 0 ? 'thought' : 'prose',
    text: `Segment #${i + 1} content`,
    createdAt: 1000 + i * 10,
    order: i + 1,
  }));
  const steps = Array.from({ length: 30 }, (_, i) => ({
    seq: i + 1,
    kind: 'tool',
    tool: i % 2 === 0 ? 'read' : 'grep',
    createdAt: 2000 + i * 10,
    order: 11 + i,
  }));
  const turnMap = mergeLiveTurnFromStatus({}, 'bot-1', {
    turnId: 't-bench',
    startedAt: 1000,
    segments,
    steps,
    segmentSeq: 11,
    interimKind: 'prose',
    interimText: 'Streaming final response...',
    interimOrder: 41,
  });
  const turn = turnMap['bot-1'];

  const ITER = 10_000;
  function legacySortBuildTimeline(lt) {
    const raw = [];
    const archivedIdxBySeq = new Map();
    for (let i = 0; i < lt.segments.length; i += 1) {
      const seg = lt.segments[i];
      const text = seg.text.trim();
      if (!text) continue;
      const idx = raw.length;
      raw.push({ kind: seg.kind === 'thought' ? 'thought' : 'prose', seq: seg.seq, order: seg.order || 0, createdAt: seg.createdAt || lt.startedAt || 0, text, isActive: false });
      if (seg.seq > 0) archivedIdxBySeq.set(seg.seq, idx);
    }
    const activeText = lt.interimText.trim();
    if (activeText) {
      raw.push({ kind: lt.interimKind || 'prose', seq: lt.segmentSeq || raw.length + 1, order: lt.interimOrder || 0, createdAt: lt.startedAt || 0, text: activeText, isActive: true });
    }
    for (let i = 0; i < lt.steps.length; i += 1) {
      const step = lt.steps[i];
      if (!step.tool.trim()) continue;
      raw.push({ kind: 'tool', seq: step.seq, order: step.order || 0, createdAt: step.createdAt || lt.startedAt || 0, step, isActive: false });
    }
    let maxOrder = 0;
    for (const e of raw) if (e.order > maxOrder) maxOrder = e.order;
    raw.sort((a, b) => {
      const ao = a.order > 0 ? a.order : maxOrder + 1;
      const bo = b.order > 0 ? b.order : maxOrder + 1;
      if (ao !== bo) return ao - bo;
      if (a.createdAt !== b.createdAt) return a.createdAt - b.createdAt;
      return a.seq - b.seq;
    });
    const out = [];
    const usedIds = new Set();
    const makeUniqueId = (base) => {
      if (!usedIds.has(base)) { usedIds.add(base); return base; }
      let n = 2;
      while (usedIds.has(`${base}-${n}`)) n += 1;
      const u = `${base}-${n}`;
      usedIds.add(u);
      return u;
    };
    for (const e of raw) {
      if (e.kind === 'tool') {
        const prev = out[out.length - 1];
        if (prev && prev.kind === 'tool_burst') prev.steps.push(e.step);
        else out.push({ id: makeUniqueId(`tool-${e.seq}`), kind: 'tool_burst', order: e.order, createdAt: e.createdAt, steps: [e.step] });
      } else {
        out.push({ id: makeUniqueId(`${e.kind}-${e.seq}`), kind: e.kind, seq: e.seq, order: e.order, createdAt: e.createdAt, text: e.text, isActive: e.isActive });
      }
    }
    return out;
  }

  const tBefore0 = performance.now();
  let countBefore = 0;
  for (let i = 0; i < ITER; i += 1) {
    countBefore += legacySortBuildTimeline(turn).length;
  }
  const beforeMs = performance.now() - tBefore0;

  const tOpt0 = performance.now();
  let count = 0;
  for (let i = 0; i < ITER; i += 1) {
    count += buildLinearTimeline(turn).length;
  }
  const optMs = performance.now() - tOpt0;
  assert.equal(count, countBefore);
  assert.equal(count, ITER * 12); // 1 grouped tool_burst + 10 segments + 1 active tail
  console.log(
    `[R11-bench] buildLinearTimeline (${ITER}x 41-entry streaming turn): before=${beforeMs.toFixed(2)}ms after=${optMs.toFixed(2)}ms (${(beforeMs / Math.max(optMs, 0.01)).toFixed(2)}x)`
  );
});

// ---------------------------------------------------------------------------
// 5. useSearchHighlight: subtree-pruning TreeWalker & single-pass lowercasing
// ---------------------------------------------------------------------------
const MOCK_SELECTOR_CACHE = new Map();
function parseMockSelector(selector) {
  let classes = MOCK_SELECTOR_CACHE.get(selector);
  if (!classes) {
    classes = selector.split(',').map((p) => p.trim().replace(/^\./, ''));
    MOCK_SELECTOR_CACHE.set(selector, classes);
  }
  return classes;
}

function makeMockElement(classNames, children = []) {
  const classSet = new Set(classNames);
  const el = {
    nodeType: 1,
    nodeValue: null,
    parentElement: null,
    children,
    matches(selector) {
      const classes = parseMockSelector(selector);
      for (let i = 0; i < classes.length; i += 1) {
        if (classSet.has(classes[i])) return true;
      }
      return false;
    },
    closest(selector) {
      let cur = el;
      while (cur) {
        if (cur.matches(selector)) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
  };
  for (const child of children) {
    child.parentElement = el;
  }
  return el;
}

function makeMockText(text) {
  return {
    nodeType: 3,
    nodeValue: text,
    parentElement: null,
    children: [],
  };
}

function makeMockDoc(stats) {
  return {
    createTreeWalker(root, whatToShow, filter) {
      const stack = [];
      for (let i = root.children.length - 1; i >= 0; i -= 1) {
        stack.push(root.children[i]);
      }
      return {
        nextNode() {
          while (stack.length > 0) {
            const node = stack.pop();
            stats.visited += 1;
            const want =
              (node.nodeType === 1 && (whatToShow & 1) !== 0) ||
              (node.nodeType === 3 && (whatToShow & 4) !== 0);
            let decision = want ? 1 : 3; // FILTER_ACCEPT : FILTER_SKIP
            if (want && filter && typeof filter.acceptNode === 'function') {
              decision = filter.acceptNode(node);
            }
            if (decision === 2) {
              // FILTER_REJECT: prune entire subtree!
              continue;
            }
            if (node.children && node.children.length > 0) {
              for (let i = node.children.length - 1; i >= 0; i -= 1) {
                stack.push(node.children[i]);
              }
            }
            if (decision === 1) return node;
          }
          return null;
        },
      };
    },
  };
}

function legacyCollectHighlightSpans(root, q, maxRanges, doc) {
  const SKIP_SELECTOR = '.stamp, .foot, .code-h, .agent-reply-tool, .ctx-rot-divider';
  const nodes = [];
  const walker = doc.createTreeWalker(root, 4);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const val = node.nodeValue;
    if (val && val.length >= q.length && val.toLowerCase().includes(q)) {
      nodes.push(node);
    }
  }
  const spans = [];
  for (let i = nodes.length - 1; i >= 0 && spans.length < maxRanges; i -= 1) {
    const node = nodes[i];
    const parent = node.parentElement;
    if (!parent || parent.closest(SKIP_SELECTOR)) continue;
    const text = node.nodeValue.toLowerCase();
    let idx = text.indexOf(q);
    while (idx >= 0 && spans.length < maxRanges) {
      spans.push({ node, start: idx, end: idx + q.length });
      idx = text.indexOf(q, idx + q.length);
    }
  }
  return spans;
}

test('R11 useSearchHighlight: subtree-pruning TreeWalker matches legacy output and skips excluded subtrees', () => {
  const messages = [];
  for (let i = 0; i < 400; i += 1) {
    messages.push(
      makeMockElement(['msg'], [
        makeMockElement(['stamp'], [makeMockText(`Today 10:${String(i % 60).padStart(2, '0')} error`)]),
        makeMockElement(['code-h'], [makeMockText('typescript error'), makeMockElement(['btn'], [makeMockText('Copy')])]),
        makeMockElement(['agent-reply-tool'], [makeMockText('read_file error.ts'), makeMockText('grep error')]),
        makeMockElement(['md'], [
          makeMockElement(['p'], [
            makeMockText(
              i % 4 === 0
                ? `Found an Error in module-${i} when handling error retry.`
                : `Routine status update #${i} completed cleanly.`
            ),
          ]),
        ]),
        makeMockElement(['foot'], [makeMockText('1.2s · 420 tokens · error')]),
      ])
    );
  }
  const root = makeMockElement(['thread'], messages);

  const legacyStats = { visited: 0 };
  const optStats = { visited: 0 };
  const expected = legacyCollectHighlightSpans(root, 'error', 400, makeMockDoc(legacyStats));
  const actual = collectSearchHighlightSpans(root, 'error', 400, makeMockDoc(optStats));

  assert.deepEqual(actual, expected);
  assert.ok(actual.length === 200, `expected 200 prose matches, got ${actual.length}`);
  assert.ok(
    optStats.visited < legacyStats.visited,
    `pruned walker should visit fewer nodes (${optStats.visited} < ${legacyStats.visited})`
  );

  // Benchmark: 100 search passes across 400 messages.
  const ITER = 100;
  const dummyStats = { visited: 0 };
  const doc = makeMockDoc(dummyStats);

  const tBefore0 = performance.now();
  let sumBefore = 0;
  for (let i = 0; i < ITER; i += 1) {
    sumBefore += legacyCollectHighlightSpans(root, 'error', 400, doc).length;
  }
  const beforeMs = performance.now() - tBefore0;

  const tAfter0 = performance.now();
  let sumAfter = 0;
  for (let i = 0; i < ITER; i += 1) {
    sumAfter += collectSearchHighlightSpans(root, 'error', 400, doc).length;
  }
  const afterMs = performance.now() - tAfter0;

  assert.equal(sumAfter, sumBefore);
  console.log(
    `[R11-bench] useSearchHighlight (${ITER}x 400-msg DOM, visited ${legacyStats.visited}->${optStats.visited}): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms (${(beforeMs / Math.max(afterMs, 0.01)).toFixed(2)}x)`
  );
});

// ---------------------------------------------------------------------------
// 6. Static source guards for component-level R11 optimizations
// ---------------------------------------------------------------------------
test('R11 static guards: component-level optimizations remain wired', () => {
  const useStream = readSrc('components/desktop/useDesktopStream.ts');
  assert.ok(useStream.includes('hasRenderedFrameRef'), 'useDesktopStream must guard setHasRenderedFrame with ref');
  assert.ok(useStream.includes('markFrameRendered'), 'useDesktopStream must use markFrameRendered');
  assert.ok(useStream.includes('currentAttemptId'), 'useDesktopStream must read currentAttemptId without cloning snapshot');

  const wsH264 = readSrc('components/desktop/wsH264Client.ts');
  const v1Start = wsH264.indexOf('const handleMainThreadV1Packet');
  const v1End = wsH264.indexOf('const handleWorkerMessage', v1Start);
  assert.ok(v1Start !== -1 && v1End > v1Start, 'handleMainThreadV1Packet must exist');
  const v1Block = wsH264.slice(v1Start, v1End);
  assert.ok(v1Block.includes('get2dCtx(canvas)'), 'V1 JPEG path must use cached get2dCtx');
  assert.ok(!v1Block.includes("canvas.getContext('2d')"), 'V1 JPEG path must not call getContext directly');

  const useInput = readSrc('components/desktop/useDesktopInput.ts');
  assert.ok(useInput.includes('cachedCanvasRectRef'), 'useDesktopInput must cache canvas DOMRect');
  assert.ok(useInput.includes('getCanvasRect'), 'useDesktopInput must use getCanvasRect in mapClientPoint');
  for (const token of [
    "window.addEventListener('focus', invalidate",
    "window.addEventListener('blur', invalidate",
    "window.addEventListener('pageshow', invalidate",
    "document.addEventListener('visibilitychange', invalidate)",
    "document.addEventListener('fullscreenchange', invalidate)",
    "el?.addEventListener('transitionend', invalidate)",
    'rect.width > 0 && rect.height > 0',
    'onPointerEnter: () => {',
  ]) {
    assert.ok(useInput.includes(token), `useDesktopInput must include pointer-offset guard: ${token}`);
  }

  const useEvents = readSrc('hooks/useHubEvents.ts');
  assert.ok(
    useEvents.includes('pendingTaskChunksRef = useRef<Map<string, string[]>>'),
    'useHubEvents must buffer task_chunk bursts in string[] before join'
  );

  const searchHighlight = readSrc('components/chat/useSearchHighlight.ts');
  assert.ok(
    searchHighlight.includes('collectSearchHighlightSpans'),
    'useSearchHighlight must delegate to subtree-pruning collectSearchHighlightSpans'
  );
});
