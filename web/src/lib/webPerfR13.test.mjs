import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';

import { renderMarkdownHtml } from './markdown.ts';
import {
  findLiveTurnInsertIndex,
  findSubBotLiveInsertIndex,
  orderMessagesForDisplay,
} from './chatTimeline.ts';
import { extractAvcCodecFromAnnexB } from '../components/desktop/desktopVideoWorkerProtocol.ts';
import {
  harnessDisplayLabel,
  harnessSelectionLabel,
  installedHarnesses,
} from './harnesses.ts';
import { humanizeModelSlug, modelOptionsEqual, normalizeModelOptionsMap } from './composerModel.ts';
import { parseLoopbackHttpLink, resolveWorkspaceLink } from './workspaceLinks.ts';
import { annotateHits, splitHighlight } from './chatSearch.ts';
import { computeCacheThermalState, pickLatestSession } from './contextStats.ts';
import { deriveProjectOverallStatus, latestProjectSyncTime } from './projects.ts';

function benchMs(fn, iterations) {
  fn(0);
  const t0 = performance.now();
  for (let i = 0; i < iterations; i += 1) fn(i);
  return performance.now() - t0;
}

// --- Baseline reference implementations (for before/after timing & equivalence checks) ---

function baselineExtractAvcCodecFromAnnexB(data) {
  const n = data.length;
  for (let i = 0; i + 4 < n; i++) {
    let scLen = 0;
    if (data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 1) {
      scLen = 3;
    } else if (i + 5 < n && data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 0 && data[i + 3] === 1) {
      scLen = 4;
    }
    if (!scLen) continue;
    const start = i + scLen;
    if (start + 3 < n && (data[start] & 0x1f) === 7) {
      const hex = (b) => b.toString(16).padStart(2, '0').toUpperCase();
      return `avc1.${hex(data[start + 1])}${hex(data[start + 2])}${hex(data[start + 3])}`;
    }
    i = start;
  }
  return null;
}

function baselineFindLiveTurnInsertIndex(entries, sessionId, turn, queuedCount = 0) {
  const hasTurn = typeof turn === 'number' && turn > 0;
  let remainingQueued = Math.max(0, Math.floor(queuedCount || 0));
  if (!hasTurn && remainingQueued === 0) return entries.length;
  const targetSession = sessionId ?? '';
  const matchesSession = (msg) => !targetSession || (msg.sessionId ?? '') === targetSession;
  const matchesSessionOrEmpty = (msg) => !targetSession || !msg.sessionId || msg.sessionId === targetSession;
  const hasEarlierCurrentTurnEntry = (beforeIdx) => {
    for (let i = beforeIdx - 1; i >= 0; i -= 1) {
      const entry = entries[i];
      if (entry.kind !== 'msg' || !entry.msg) return false;
      const m = entry.msg;
      if (m.role !== 'user' && m.role !== 'assistant' && m.role !== 'stage' && m.role !== 'card') return false;
      if (!matchesSessionOrEmpty(m)) return false;
      if (!hasTurn) return m.role === 'user';
      const mTurn = m.turn ?? 0;
      if (mTurn === turn) return true;
      if ((mTurn > turn || mTurn === 0) && m.role === 'user') continue;
      return false;
    }
    return false;
  };
  let idx = entries.length;
  while (idx > 0) {
    const entry = entries[idx - 1];
    if (entry.kind !== 'msg' || !entry.msg) break;
    const msg = entry.msg;
    const msgTurn = msg.turn ?? 0;
    if (msg.role === 'assistant' || msg.role === 'stage' || msg.role === 'card') {
      if (hasTurn && msgTurn === turn && matchesSession(msg)) { idx -= 1; continue; }
      break;
    }
    if (msg.role === 'user') {
      if (msg.steered) break;
      if (hasTurn && msgTurn > turn && matchesSession(msg)) { idx -= 1; if (remainingQueued > 0) remainingQueued -= 1; continue; }
      if (matchesSessionOrEmpty(msg) && (!hasTurn || msgTurn === 0 || msgTurn === turn)) {
        const queuedByCount = remainingQueued > 0 && hasEarlierCurrentTurnEntry(idx - 1);
        if (queuedByCount) { idx -= 1; if (remainingQueued > 0) remainingQueued -= 1; continue; }
      }
    }
    break;
  }
  return idx;
}

function baselineFindMatchingParenAll(src) {
  let matches = 0;
  for (let i = 0; i < src.length; i += 1) {
    if (src[i] === '[' && i + 2 < src.length && src[i + 1] === 'a' && src[i + 2] === ']' && src[i + 3] === '(') {
      let depth = 0;
      let k = i + 3;
      while (k < src.length) {
        if (src[k] === '(') depth += 1;
        else if (src[k] === ')') { depth -= 1; if (depth === 0) { matches += 1; break; } }
        else if (src[k] === '\n') break;
        k += 1;
      }
    }
  }
  return matches;
}

function baselineModelOptionsEqual(a, b) {
  const na = normalizeModelOptionsMap(a);
  const nb = normalizeModelOptionsMap(b);
  const keysA = Object.keys(na);
  const keysB = Object.keys(nb);
  if (keysA.length !== keysB.length) return false;
  return keysA.every((k) => na[k] === nb[k]);
}

function baselineParseLoopbackHttpLink(rawHref) {
  const trimmed = String(rawHref || '').trim();
  if (!trimmed) return null;
  const lower = trimmed.toLowerCase();
  if (!lower.startsWith('http://') && !lower.startsWith('https://')) return null;
  try {
    const u = new URL(trimmed);
    const host = u.hostname.toLowerCase();
    if (host !== 'localhost' && host !== '127.0.0.1' && host !== '0.0.0.0' && host !== '::1' && host !== '[::1]') return null;
    if (!u.port) return null;
    const port = Number(u.port);
    if (!Number.isInteger(port) || port < 1 || port > 65535) return null;
    return { port, path: `${u.pathname || '/'}${u.search || ''}${u.hash || ''}`, hostname: host.replace(/^\[|\]$/g, ''), rawUrl: trimmed };
  } catch {
    return null;
  }
}

function baselineAnnotateHits(hits, messages) {
  const ids = new Set();
  for (const m of messages) {
    if (m.id && m.role !== 'context_rotation') ids.add(m.id);
  }
  return hits.map((h) => ({ ...h, loaded: ids.has(h.messageId) }));
}

function baselineHarnessDisplayLabel(id, settings) {
  const key = (id || '').trim();
  if (!key) return '';
  return (
    settings?.harnesses?.find((h) => h.id === key)?.label ||
    settings?.customHarnesses?.find((c) => c.id === key)?.label ||
    key
  );
}

// --- Tests & Benchmarks ---

test('r13: markdown unbalanced parens, unclosed inline math, and blockquotes stay O(N) and exact', () => {
  // Correctness: nested parens, escaped parens, math, blockquotes
  const nested = renderMarkdownHtml('[wiki](https://en.wikipedia.org/wiki/Foo_(bar))', 'Copy', undefined, { uncached: true });
  assert.ok(nested.includes('href="https://en.wikipedia.org/wiki/Foo_(bar)"'));
  assert.ok(nested.includes('>wiki</a>'));

  const mathOk = renderMarkdownHtml('Value $x^2 + y^2$ and $100 and $unclosed', 'Copy', undefined, { uncached: true });
  assert.ok(mathOk.includes('<span class="md-math-inline">x<sup>2</sup> + y<sup>2</sup></span>'));
  assert.ok(mathOk.includes('$100'));
  assert.ok(mathOk.includes('$unclosed'));

  const quoteOk = renderMarkdownHtml('> line 1\n>line 2\n> **bold**', 'Copy', undefined, { uncached: true });
  assert.ok(quoteOk.includes('<blockquote><p>line 1<br>line 2<br><strong>bold</strong></p></blockquote>'));

  // Pathological unbalanced `[a](` with a trailing `)` on the same line
  const pathologicalParens = '[a]('.repeat(1500) + 'tail)';
  const beforeParensMs = benchMs(() => baselineFindMatchingParenAll(pathologicalParens), 5);
  const afterParensMs = benchMs(() => renderMarkdownHtml(pathologicalParens, 'Copy', undefined, { uncached: true }), 5);
  const htmlParens = renderMarkdownHtml(pathologicalParens, 'Copy', undefined, { uncached: true });
  assert.ok(htmlParens.includes('tail'));

  // Pathological unclosed `$` tokens on a single line
  const pathologicalMath = '$a '.repeat(2000) + 'end';
  const afterMathMs = benchMs(() => renderMarkdownHtml(pathologicalMath, 'Copy', undefined, { uncached: true }), 10);
  assert.ok(renderMarkdownHtml(pathologicalMath, 'Copy', undefined, { uncached: true }).includes('$a'));

  console.log(
    `[r13-bench] markdown unbalanced parens (1500x, 5 iters): baseline-scan=${beforeParensMs.toFixed(2)}ms full-opt=${afterParensMs.toFixed(2)}ms | unclosed-math(10 iters)=${afterMathMs.toFixed(2)}ms`
  );
});

test('r13: chatTimeline monotone cursor eliminates O(K^2) scans in queued turns', () => {
  const entries = [
    { kind: 'msg', msg: { id: 'u0', role: 'user', text: 'start', sessionId: 's1', turn: 5 } },
    { kind: 'msg', msg: { id: 'a0', role: 'assistant', text: 'working', sessionId: 's1', turn: 5 } },
  ];
  for (let i = 0; i < 600; i += 1) {
    entries.push({ kind: 'msg', msg: { id: `q${i}`, role: 'user', text: `queued ${i}`, sessionId: 's1', turn: 0 } });
  }

  const expectedIdx = baselineFindLiveTurnInsertIndex(entries, 's1', 5, 600);
  const actualIdx = findLiveTurnInsertIndex(entries, 's1', 5, 600, 0);
  assert.equal(actualIdx, expectedIdx);
  assert.equal(actualIdx, 1);

  const beforeMs = benchMs(() => baselineFindLiveTurnInsertIndex(entries, 's1', 5, 600), 20);
  const afterMs = benchMs(() => findLiveTurnInsertIndex(entries, 's1', 5, 600, 0), 20);

  // orderMessagesForDisplay equivalence
  const msgs = entries.map((e) => e.msg);
  msgs.push({ id: 'rep1', role: 'agent_reply', text: 'done', sessionId: 's1', turn: 5 });
  const ordered = orderMessagesForDisplay(msgs);
  assert.equal(ordered[1].id, 'rep1');

  // findSubBotLiveInsertIndex edge cases
  assert.equal(findSubBotLiveInsertIndex([]), 0);
  assert.equal(findSubBotLiveInsertIndex([{ kind: 'user' }]), 1);
  assert.equal(findSubBotLiveInsertIndex([{ kind: 'user' }, { kind: 'user' }]), 1);
  assert.equal(findSubBotLiveInsertIndex([{ kind: 'steps' }, { kind: 'user' }, { kind: 'user' }]), 1);
  assert.equal(findSubBotLiveInsertIndex([{ kind: 'assistant' }, { kind: 'user' }, { kind: 'user' }]), 2);
  assert.equal(findSubBotLiveInsertIndex([{ kind: 'steps' }, { kind: 'status' }, { kind: 'user' }]), 2);

  console.log(
    `[r13-bench] chatTimeline findLiveTurnInsertIndex (600 queued, 20 iters): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms`
  );
});

test('r13: extractAvcCodecFromAnnexB SIMD indexOf matches baseline and accelerates large frames', () => {
  // Exact edge cases
  assert.equal(extractAvcCodecFromAnnexB(new Uint8Array([0, 0, 1, 0x67, 0x64, 0x00, 0x1f])), 'avc1.64001F');
  assert.equal(extractAvcCodecFromAnnexB(new Uint8Array([0, 0, 0, 1, 0x67, 0x42, 0xe0, 0x28])), 'avc1.42E028');
  assert.equal(extractAvcCodecFromAnnexB(new Uint8Array([0, 0, 1, 0x67, 0x64, 0x00])), null);
  assert.equal(extractAvcCodecFromAnnexB(new Uint8Array([0, 0, 1, 0x65, 0x00, 0x00, 0x01, 0x67, 0x4d, 0x40, 0x2a])), 'avc1.4D402A');

  // 128KB frame with non-SPS NALs and SPS near the end
  const buf = new Uint8Array(128 * 1024);
  buf.fill(0xaa);
  buf[0] = 0; buf[1] = 0; buf[2] = 0; buf[3] = 1; buf[4] = 0x65;
  const spsOff = buf.length - 16;
  buf[spsOff] = 0; buf[spsOff + 1] = 0; buf[spsOff + 2] = 1;
  buf[spsOff + 3] = 0x67; buf[spsOff + 4] = 0x64; buf[spsOff + 5] = 0x00; buf[spsOff + 6] = 0x33;

  assert.equal(extractAvcCodecFromAnnexB(buf), baselineExtractAvcCodecFromAnnexB(buf));
  assert.equal(extractAvcCodecFromAnnexB(buf), 'avc1.640033');

  const beforeMs = benchMs(() => baselineExtractAvcCodecFromAnnexB(buf), 200);
  const afterMs = benchMs(() => extractAvcCodecFromAnnexB(buf), 200);
  console.log(
    `[r13-bench] extractAvcCodecFromAnnexB (128KB, 200 iters): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms`
  );
});

test('r13: harnesses closure-free lookup, composerModel caches, and zero-alloc modelOptionsEqual', () => {
  const settings = {
    harnesses: Array.from({ length: 30 }, (_, i) => ({
      id: `h${i}`,
      label: `Harness ${i}`,
      installed: i % 3 === 0,
    })),
    customHarnesses: Array.from({ length: 10 }, (_, i) => ({
      id: `c${i}`,
      label: `Custom ${i}`,
    })),
  };

  assert.equal(harnessDisplayLabel('h25', settings), 'Harness 25');
  assert.equal(harnessDisplayLabel('c7', settings), 'Custom 7');
  assert.equal(harnessSelectionLabel('h1', settings, 'not installed'), 'Harness 1 (not installed)');
  assert.equal(harnessSelectionLabel('h3', settings, 'not installed'), 'Harness 3');
  assert.equal(installedHarnesses(settings).length, 10);

  const beforeHarnessMs = benchMs(() => {
    for (let i = 0; i < 30; i += 1) baselineHarnessDisplayLabel(`h${i}`, settings);
    baselineHarnessDisplayLabel('c9', settings);
  }, 500);
  const afterHarnessMs = benchMs(() => {
    for (let i = 0; i < 30; i += 1) harnessDisplayLabel(`h${i}`, settings);
    harnessDisplayLabel('c9', settings);
  }, 500);

  // composerModel
  assert.equal(humanizeModelSlug('anthropic/claude-sonnet-4-6-20250514'), 'Claude Sonnet 4.6');
  assert.equal(humanizeModelSlug('openai/gpt-5-mini@128k'), 'GPT-5 Mini (128K)');

  const optA = { effort: 'high', verbosity: 'low' };
  const optB = { effort: 'high', verbosity: 'low' };
  const optC = { effort: 'high', verbosity: 'medium' };
  assert.equal(modelOptionsEqual(optA, optB), true);
  assert.equal(modelOptionsEqual(optA, optC), false);
  assert.equal(modelOptionsEqual({ ' effort ': 'high' }, { effort: 'high' }), true);
  assert.equal(modelOptionsEqual(null, { effort: '  ' }), true);

  const beforeOptMs = benchMs(() => baselineModelOptionsEqual(optA, optB), 10000);
  const afterOptMs = benchMs(() => modelOptionsEqual(optA, optB), 10000);

  const slugs = [
    'anthropic/claude-sonnet-4-6-20250514',
    'openai/gpt-5-mini@128k',
    'google/gemini-2-5-pro-20260101',
    'deepseek/deepseek-r1-70b',
  ];
  const afterSlugMs = benchMs(() => {
    for (const s of slugs) humanizeModelSlug(s);
  }, 5000);

  console.log(
    `[r13-bench] harnessDisplayLabel (31x500): before=${beforeHarnessMs.toFixed(2)}ms after=${afterHarnessMs.toFixed(2)}ms | humanizeModelSlug (4x5k cached)=${afterSlugMs.toFixed(2)}ms | modelOptionsEqual (10k): before=${beforeOptMs.toFixed(2)}ms after=${afterOptMs.toFixed(2)}ms`
  );
});

test('r13: workspaceLinks fast-reject, chatSearch WeakMap cache, contextStats & projects', () => {
  // workspaceLinks
  assert.deepEqual(parseLoopbackHttpLink('http://localhost:3000/app?x=1#top'), {
    port: 3000,
    path: '/app?x=1#top',
    hostname: 'localhost',
    rawUrl: 'http://localhost:3000/app?x=1#top',
  });
  assert.equal(parseLoopbackHttpLink('https://github.com/jarvisluk/pebble'), null);
  assert.equal(parseLoopbackHttpLink('http://user:pass@127.0.0.1:8080/ok')?.port, 8080);
  assert.deepEqual(resolveWorkspaceLink('src/lib/markdown.ts', { currentFilePath: 'README.md' }), {
    kind: 'file',
    relPath: 'src/lib/markdown.ts',
  });

  const externalUrls = [
    'https://github.com/org/repo/pull/123',
    'https://docs.example.com/guide/getting-started',
    'https://api.openai.com/v1/responses',
    'http://example.org/status',
  ];
  const beforeUrlMs = benchMs(() => {
    for (const u of externalUrls) baselineParseLoopbackHttpLink(u);
  }, 5000);
  const afterUrlMs = benchMs(() => {
    for (const u of externalUrls) parseLoopbackHttpLink(u);
  }, 5000);

  // chatSearch
  const messages = Array.from({ length: 1500 }, (_, i) => ({
    id: `m${i}`,
    role: i % 2 === 0 ? 'user' : 'assistant',
    text: `Message ${i}`,
  }));
  const hits = Array.from({ length: 30 }, (_, i) => ({
    messageId: `m${i * 40}`,
    sessionId: 's1',
    turn: i,
    role: 'assistant',
    excerpt: 'hit',
    createdAt: '2026-01-01T00:00:00Z',
  }));
  assert.deepEqual(annotateHits(hits, messages), baselineAnnotateHits(hits, messages));
  assert.deepEqual(splitHighlight('hi', 'longerquery'), [{ text: 'hi', hit: false }]);

  const beforeSearchMs = benchMs(() => baselineAnnotateHits(hits, messages), 200);
  const afterSearchMs = benchMs(() => annotateHits(hits, messages), 200);

  // contextStats
  const nowMs = Date.parse('2026-06-01T12:05:00Z');
  const s1 = { lastContextTokens: 50000, effectiveTtlSec: 600, lastCacheTouchAt: '2026-06-01T12:00:00Z', turnCount: 3 };
  const s2 = { lastContextTokens: 60000, effectiveTtlSec: 600, lastCacheTouchAt: '2026-06-01T12:04:00Z', turnCount: 2 };
  const thermal = computeCacheThermalState(s1, 300, nowMs);
  assert.equal(thermal?.isHot, true);
  assert.equal(thermal?.remainingSec, 300);
  assert.equal(pickLatestSession(s1, s2), s2);

  // projects
  const summary = {
    config: { id: 'p1', sync: {} },
    mounts: [
      { nodeId: 'n1', online: true, lastSyncAt: '2026-06-01T10:00:00Z' },
      { nodeId: 'n2', online: true, lastSyncAt: '2026-06-01T11:30:00Z' },
    ],
    mirror: {
      updatedAt: '2026-06-01T11:00:00Z',
      comparisons: [
        { branch: 'main', diverged: false, nodes: [{ nodeId: 'n1', status: 'synced' }, { nodeId: 'n2', status: 'behind' }] },
      ],
    },
  };
  assert.equal(deriveProjectOverallStatus(summary), 'behind');
  assert.equal(latestProjectSyncTime(summary), '2026-06-01T11:30:00Z');

  console.log(
    `[r13-bench] parseLoopbackHttpLink (4x5k external): before=${beforeUrlMs.toFixed(2)}ms after=${afterUrlMs.toFixed(2)}ms | annotateHits (1500 msgs, 200 iters): before=${beforeSearchMs.toFixed(2)}ms after=${afterSearchMs.toFixed(2)}ms`
  );
});
