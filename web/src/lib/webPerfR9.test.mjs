import assert from 'node:assert/strict';
import { performance } from 'node:perf_hooks';
import test from 'node:test';

import { renderMarkdownHtml } from './markdown.ts';
import { appendBoundedTaskLiveEvent } from './hubSync.ts';
import { decodeBase64Bytes } from './terminalWriteBatcher.ts';

function naiveAppendBoundedTaskLiveEvent(prev, taskId, liveEv, maxEvents = 200, maxEntries = 32) {
  const list = prev[taskId] || [];
  for (let i = list.length - 1; i >= 0; i -= 1) {
    if (list[i].seq === liveEv.seq) return prev;
  }
  const updated = [...list, liveEv];
  const bounded = updated.length > maxEvents ? updated.slice(-maxEvents) : updated;
  const existingKeys = Object.keys(prev);
  if (existingKeys.length < maxEntries || taskId in prev) {
    return { ...prev, [taskId]: bounded };
  }
  const next = {};
  let kept = 0;
  const startIdx = existingKeys.length - (maxEntries - 1);
  for (let i = Math.max(0, startIdx); i < existingKeys.length; i += 1) {
    const k = existingKeys[i];
    if (k === taskId) continue;
    next[k] = prev[k];
    kept += 1;
    if (kept >= maxEntries - 1) break;
  }
  next[taskId] = bounded;
  return next;
}

function naiveDecodeBase64ToBytes(b64) {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i += 1) {
    out[i] = bin.charCodeAt(i);
  }
  return out;
}

function naiveScanUnclosedBrackets(src) {
  let scans = 0;
  for (let i = 0; i < src.length; i += 1) {
    if (src[i] === '[') {
      const idx = src.indexOf(']', i + 1);
      if (idx !== -1) scans += idx - i;
    }
  }
  return scans;
}

function naiveScanMalformedAnchors(src) {
  const re = /<a\s+[^>]*href\s*=\s*(?:"([^">]+)"|'([^'>]+)')[^>]*>([\s\S]*?)<\/a>/iy;
  let checks = 0;
  for (let i = 0; i < src.length; i += 1) {
    if (src[i] === '<' && (src.charCodeAt(i + 1) | 32) === 97) {
      re.lastIndex = i;
      if (!re.exec(src)) {
        if (src.indexOf('</', i + 2) !== -1 && /<\/a>/i.test(src.slice(i + 2))) {
          checks += 1;
        }
      }
    }
  }
  return checks;
}

function naiveScanUnclosedAngles(src) {
  let misses = 0;
  for (let i = 0; i < src.length; i += 1) {
    if (src[i] === '<' && i + 2 < src.length) {
      const gt = src.indexOf('>', i + 2);
      if (gt === -1) misses += 1;
    }
  }
  return misses;
}

test('R9 markdown: unclosed brackets with trailing ], malformed <a with trailing </a>, and unclosed <tag without > stay linear', () => {
  // Correctness: valid anchors, links, images, and mixed malformed prefixes
  const mixedAnchor = renderMarkdownHtml('<a x <a href="https://example.com/a">ok</a>', 'Copy', {}, false);
  assert.match(mixedAnchor, /<a href="https:\/\/example\.com\/a" target="_blank" rel="noopener noreferrer">ok<\/a>/);

  const mixedBracket = renderMarkdownHtml('[unclosed [still] and [good](https://example.com/ok) and ![pic](https://example.com/p.png)', 'Copy', {}, false);
  assert.match(mixedBracket, /<a href="https:\/\/example\.com\/ok" target="_blank" rel="noopener noreferrer">good<\/a>/);
  assert.match(mixedBracket, /<img class="md-img" src="https:\/\/example\.com\/p\.png" alt="pic"/);

  const nonAnchorTag = renderMarkdownHtml('<abbr>x</abbr> and <a href="https://example.com/b">b</a>', 'Copy', {}, false);
  assert.match(nonAnchorTag, /&lt;abbr&gt;x&lt;\/abbr&gt;/);
  assert.match(nonAnchorTag, /<a href="https:\/\/example\.com\/b"/);

  // Benchmark 1: 3000 unclosed [a with a single trailing ] (O(N^2) -> O(N))
  const unclosedBracketsSrc = '[a '.repeat(3000) + ']';
  const tNaiveBr0 = performance.now();
  const naiveBrScans = naiveScanUnclosedBrackets(unclosedBracketsSrc);
  const naiveBrMs = performance.now() - tNaiveBr0;
  assert.ok(naiveBrScans > 10_000_000);

  const tOptBr0 = performance.now();
  const optBrHtml = renderMarkdownHtml(unclosedBracketsSrc, 'Copy', {}, false);
  const optBrMs = performance.now() - tOptBr0;
  assert.ok(optBrHtml.length > 0);
  assert.ok(optBrMs < 150, `Expected linear unclosed-bracket markdown <150ms, got ${optBrMs.toFixed(2)}ms`);

  // Benchmark 2: 3000 malformed <a x with a single trailing </a> (O(N^2) -> O(N))
  const malformedAnchorsSrc = '<a x '.repeat(3000) + '</a>';
  const tNaiveAn0 = performance.now();
  const naiveAnChecks = naiveScanMalformedAnchors(malformedAnchorsSrc);
  const naiveAnMs = performance.now() - tNaiveAn0;
  assert.equal(naiveAnChecks, 3000);

  const tOptAn0 = performance.now();
  const optAnHtml = renderMarkdownHtml(malformedAnchorsSrc, 'Copy', {}, false);
  const optAnMs = performance.now() - tOptAn0;
  assert.ok(optAnHtml.length > 0);
  assert.ok(optAnMs < 150, `Expected linear malformed-anchor markdown <150ms, got ${optAnMs.toFixed(2)}ms`);

  // Benchmark 3: 3000 unclosed <a without any > (O(N^2) -> O(N))
  const unclosedAnglesSrc = '<a '.repeat(3000);
  const tNaiveAg0 = performance.now();
  const naiveAgMisses = naiveScanUnclosedAngles(unclosedAnglesSrc);
  const naiveAgMs = performance.now() - tNaiveAg0;
  assert.equal(naiveAgMisses, 3000);

  const tOptAg0 = performance.now();
  const optAgHtml = renderMarkdownHtml(unclosedAnglesSrc, 'Copy', {}, false);
  const optAgMs = performance.now() - tOptAg0;
  assert.ok(optAgHtml.length > 0);
  assert.ok(optAgMs < 150, `Expected linear unclosed-angle markdown <150ms, got ${optAgMs.toFixed(2)}ms`);

  console.log(
    `[R9 bench] markdown unclosed [ + ] (3k): naive=${naiveBrMs.toFixed(2)}ms vs opt=${optBrMs.toFixed(2)}ms (${(naiveBrMs / Math.max(optBrMs, 0.01)).toFixed(1)}x) | malformed <a + </a> (3k): naive=${naiveAnMs.toFixed(2)}ms vs opt=${optAnMs.toFixed(2)}ms (${(naiveAnMs / Math.max(optAnMs, 0.01)).toFixed(1)}x) | unclosed <a (3k): naive=${naiveAgMs.toFixed(2)}ms vs opt=${optAgMs.toFixed(2)}ms (${(naiveAgMs / Math.max(optAgMs, 0.01)).toFixed(1)}x)`
  );
});

test('R9 hubSync: appendBoundedTaskLiveEvent correctness and hot-path benchmark', () => {
  const mkEv = (taskId, seq) => ({
    seq,
    taskId,
    botId: 'b1',
    eventType: 'tool_use',
    payload: { tool: 'read_file' },
    createdAt: '2026-01-01T00:00:00Z',
  });

  // Correctness: append, tail dedupe, out-of-order dedupe, maxEvents cap, maxEntries eviction
  let state = {};
  state = appendBoundedTaskLiveEvent(state, 't1', mkEv('t1', 1), 3, 2);
  state = appendBoundedTaskLiveEvent(state, 't1', mkEv('t1', 2), 3, 2);
  assert.equal(appendBoundedTaskLiveEvent(state, 't1', mkEv('t1', 2), 3, 2), state, 'tail duplicate must return exact prev ref');
  assert.equal(appendBoundedTaskLiveEvent(state, 't1', mkEv('t1', 1), 3, 2), state, 'older duplicate must return exact prev ref');
  state = appendBoundedTaskLiveEvent(state, 't1', mkEv('t1', 3), 3, 2);
  state = appendBoundedTaskLiveEvent(state, 't1', mkEv('t1', 4), 3, 2);
  assert.deepEqual(state.t1.map((e) => e.seq), [2, 3, 4]);

  state = appendBoundedTaskLiveEvent(state, 't2', mkEv('t2', 1), 3, 2);
  state = appendBoundedTaskLiveEvent(state, 't3', mkEv('t3', 1), 3, 2);
  assert.deepEqual(Object.keys(state), ['t2', 't3']);

  // Benchmark: 5000 hot-key appends at maxEvents=200 with 32 active tasks
  const seed = {};
  for (let i = 0; i < 32; i += 1) {
    const tid = `task-${i}`;
    seed[tid] = Array.from({ length: 200 }, (_, k) => mkEv(tid, k + 1));
  }

  const tNaive0 = performance.now();
  let nState = seed;
  for (let i = 0; i < 5000; i += 1) {
    nState = naiveAppendBoundedTaskLiveEvent(nState, 'task-31', mkEv('task-31', 201 + i));
  }
  const naiveMs = performance.now() - tNaive0;

  const tOpt0 = performance.now();
  let oState = seed;
  for (let i = 0; i < 5000; i += 1) {
    oState = appendBoundedTaskLiveEvent(oState, 'task-31', mkEv('task-31', 201 + i));
  }
  const optMs = performance.now() - tOpt0;

  assert.equal(oState['task-31'].length, 200);
  assert.equal(oState['task-31'][199].seq, nState['task-31'][199].seq);
  assert.equal(oState['task-31'][0].seq, nState['task-31'][0].seq);
  assert.ok(optMs < 500, `Expected bounded live-event hot path <500ms, got ${optMs.toFixed(2)}ms`);

  console.log(
    `[R9 bench] appendBoundedTaskLiveEvent (5k @ cap 200): naive=${naiveMs.toFixed(2)}ms vs opt=${optMs.toFixed(2)}ms (${(naiveMs / Math.max(optMs, 0.01)).toFixed(1)}x)`
  );
});

test('R9 decodeBase64Bytes: desktop JPEG base64 decode correctness and throughput', () => {
  const payload = new Uint8Array(64 * 1024);
  for (let i = 0; i < payload.length; i += 1) payload[i] = (i * 31 + 17) & 0xff;
  const b64 = Buffer.from(payload).toString('base64');

  const decoded = decodeBase64Bytes(b64);
  assert.equal(decoded.length, payload.length);
  assert.equal(decoded[0], payload[0]);
  assert.equal(decoded[12345], payload[12345]);
  assert.equal(decoded[payload.length - 1], payload[payload.length - 1]);

  const iterations = 200;
  const tNaive0 = performance.now();
  let naiveChecksum = 0;
  for (let i = 0; i < iterations; i += 1) {
    const bytes = naiveDecodeBase64ToBytes(b64);
    naiveChecksum += bytes[i & 1023];
  }
  const naiveMs = performance.now() - tNaive0;

  const tOpt0 = performance.now();
  let optChecksum = 0;
  for (let i = 0; i < iterations; i += 1) {
    const bytes = decodeBase64Bytes(b64);
    optChecksum += bytes[i & 1023];
  }
  const optMs = performance.now() - tOpt0;

  assert.equal(optChecksum, naiveChecksum);
  assert.ok(optMs < 1000, `Expected decodeBase64Bytes 200x64KB <1000ms, got ${optMs.toFixed(2)}ms`);

  console.log(
    `[R9 bench] decodeBase64Bytes (200x64KB): naive(atob+loop)=${naiveMs.toFixed(2)}ms vs opt=${optMs.toFixed(2)}ms (${(naiveMs / Math.max(optMs, 0.01)).toFixed(1)}x)`
  );
});
