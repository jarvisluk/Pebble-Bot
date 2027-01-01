import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { performance } from 'node:perf_hooks';
import { mergeSegmentsMonotonic, mergeStepsMonotonic } from './liveTurn.ts';

const libDir = dirname(fileURLToPath(import.meta.url));
const webRoot = dirname(dirname(libDir));

function refMergeSegments(existing, incoming, maxLen = 40) {
  if (incoming.length === 0) return existing;
  if (existing.length === 0) return incoming;
  if (incoming.length === 1 && incoming[0].seq > existing[existing.length - 1].seq) {
    return existing.length < maxLen
      ? [...existing, incoming[0]]
      : [...existing.slice(existing.length - maxLen + 1), incoming[0]];
  }
  const bySeq = new Map();
  for (const seg of existing) bySeq.set(seg.seq, seg);
  let changed = false;
  for (const seg of incoming) {
    const prev = bySeq.get(seg.seq);
    const nextOrder = seg.order ?? prev?.order;
    if (!prev || prev.text !== seg.text || prev.kind !== seg.kind || prev.order !== nextOrder) {
      const mergedSeg = {
        seq: seg.seq,
        kind: seg.kind,
        text: seg.text,
        createdAt: seg.createdAt || prev?.createdAt || 0,
      };
      if (nextOrder !== undefined) mergedSeg.order = nextOrder;
      bySeq.set(seg.seq, mergedSeg);
      changed = true;
    }
  }
  if (!changed) return existing;
  const merged = Array.from(bySeq.values()).sort((a, b) => a.seq - b.seq);
  return merged.length > maxLen ? merged.slice(-maxLen) : merged;
}

function refMergeSteps(existing, incoming, maxLen = 60) {
  if (incoming.length === 0) return existing;
  if (existing.length === 0) return incoming.length > maxLen ? incoming.slice(-maxLen) : incoming;
  if (incoming.length === 1 && incoming[0].seq > existing[existing.length - 1].seq) {
    return existing.length < maxLen
      ? [...existing, incoming[0]]
      : [...existing.slice(existing.length - maxLen + 1), incoming[0]];
  }
  const bySeq = new Map();
  for (const s of existing) bySeq.set(s.seq, s);
  let changed = false;
  for (const s of incoming) {
    const prev = bySeq.get(s.seq);
    const nextOrder = s.order ?? prev?.order;
    if (!prev || prev.tool !== s.tool || prev.order !== nextOrder) {
      const mergedStep = {
        seq: s.seq,
        kind: 'tool',
        tool: s.tool,
        createdAt: s.createdAt || prev?.createdAt || 0,
      };
      if (nextOrder !== undefined) mergedStep.order = nextOrder;
      bySeq.set(s.seq, mergedStep);
      changed = true;
    }
  }
  if (!changed) return existing;
  const merged = Array.from(bySeq.values()).sort((a, b) => a.seq - b.seq);
  return merged.length > maxLen ? merged.slice(-maxLen) : merged;
}

test('pb-web-01e: mergeSegmentsMonotonic ordered two-pointer merge matches Map+sort semantics', () => {
  const existing = [
    { seq: 2, kind: 'thought', text: 't2', createdAt: 100, order: 1 },
    { seq: 5, kind: 'prose', text: 'p5', createdAt: 200, order: 2 },
    { seq: 9, kind: 'prose', text: 'p9', createdAt: 300 },
  ];
  const incoming = [
    { seq: 11, kind: 'prose', text: 'p11', createdAt: 400, order: 4 },
    { seq: 5, kind: 'prose', text: 'p5-v1', createdAt: 0 },
    { seq: 1, kind: 'thought', text: 't1', createdAt: 50 },
    { seq: 5, kind: 'prose', text: 'p5-v2', createdAt: 0 },
    { seq: 9, kind: 'prose', text: 'p9', createdAt: 999 },
  ];
  const actual = mergeSegmentsMonotonic(existing, incoming);
  const expected = refMergeSegments(existing, incoming);
  assert.deepEqual(actual, expected);

  // Unsorted unchanged snapshot preserves reference identity (zero alloc).
  const unchanged = [
    { seq: 9, kind: 'prose', text: 'p9', createdAt: 999 },
    { seq: 2, kind: 'thought', text: 't2', createdAt: 888, order: 1 },
  ];
  assert.equal(mergeSegmentsMonotonic(existing, unchanged), existing);

  // Unsorted existing array also matches Map+sort semantics.
  const unsortedExisting = [
    { seq: 8, kind: 'prose', text: 'p8', createdAt: 80 },
    { seq: 3, kind: 'thought', text: 't3', createdAt: 30 },
    { seq: 3, kind: 'thought', text: 't3-dup', createdAt: 35 },
  ];
  assert.deepEqual(
    mergeSegmentsMonotonic(unsortedExisting, incoming),
    refMergeSegments(unsortedExisting, incoming),
  );
});

test('pb-web-01e: mergeStepsMonotonic ordered two-pointer merge matches Map+sort semantics', () => {
  const existing = [
    { seq: 2, kind: 'tool', tool: 'read_a', createdAt: 100, order: 1 },
    { seq: 5, kind: 'tool', tool: 'grep_b', createdAt: 200, order: 2 },
    { seq: 8, kind: 'tool', tool: 'bash_c', createdAt: 300 },
  ];
  const incoming = [
    { seq: 10, kind: 'tool', tool: 'write_d', createdAt: 400, order: 4 },
    { seq: 5, kind: 'tool', tool: 'grep_b1', createdAt: 0 },
    { seq: 1, kind: 'tool', tool: 'ls_0', createdAt: 50 },
    { seq: 5, kind: 'tool', tool: 'grep_b2', createdAt: 0 },
    { seq: 8, kind: 'tool', tool: 'bash_c', createdAt: 999 },
  ];
  const actual = mergeStepsMonotonic(existing, incoming);
  const expected = refMergeSteps(existing, incoming);
  assert.deepEqual(actual, expected);

  // Unsorted unchanged snapshot preserves reference identity (zero alloc).
  const unchanged = [
    { seq: 8, kind: 'tool', tool: 'bash_c', createdAt: 999 },
    { seq: 2, kind: 'tool', tool: 'read_a', createdAt: 777, order: 1 },
  ];
  assert.equal(mergeStepsMonotonic(existing, unchanged), existing);
});

test('pb-web-01e: liveTurn.ts removes Map+Array.from.sort fallback and LiveTurnCard decouples static timeline', () => {
  const liveTurnSrc = readFileSync(join(webRoot, 'src/lib/liveTurn.ts'), 'utf8');
  assert.doesNotMatch(liveTurnSrc, /Array\.from\(bySeq\.values\(\)\)\.sort/);
  assert.match(liveTurnSrc, /function mergeSortedUniqueBySeq/);

  const cardSrc = readFileSync(join(webRoot, 'src/components/chat/LiveTurnCard.tsx'), 'utf8');
  assert.match(cardSrc, /const displayStaticTimeline = useMemo/);
  assert.match(cardSrc, /const visibleStaticTimeline = useMemo/);
  assert.match(cardSrc, /const tailResolution = useMemo/);
});

test('pb-web-01e: microbenchmark unsorted+duplicate merge beats Map+sort baseline', () => {
  const existing = Array.from({ length: 40 }, (_, i) => ({
    seq: i + 1,
    kind: i % 3 === 0 ? 'thought' : 'prose',
    text: `seg-${i + 1}`,
    createdAt: 1000 + i,
    order: i + 1,
  }));
  const incoming = [
    { seq: 42, kind: 'prose', text: 'seg-42', createdAt: 2042, order: 42 },
    { seq: 38, kind: 'prose', text: 'seg-38-v1', createdAt: 2038, order: 38 },
    { seq: 41, kind: 'thought', text: 'seg-41', createdAt: 2041, order: 41 },
    { seq: 38, kind: 'prose', text: 'seg-38-v2', createdAt: 2039, order: 38 },
  ];
  const ITERS = 20_000;
  for (let i = 0; i < 2_000; i += 1) {
    mergeSegmentsMonotonic(existing, incoming);
    refMergeSegments(existing, incoming);
  }
  const tRef0 = performance.now();
  let refSink = 0;
  for (let i = 0; i < ITERS; i += 1) refSink += refMergeSegments(existing, incoming).length;
  const refMs = performance.now() - tRef0;

  const tOpt0 = performance.now();
  let optSink = 0;
  for (let i = 0; i < ITERS; i += 1) optSink += mergeSegmentsMonotonic(existing, incoming).length;
  const optMs = performance.now() - tOpt0;

  assert.equal(optSink, refSink);
  assert.ok(optMs < refMs, `expected opt (${optMs.toFixed(2)}ms) < ref (${refMs.toFixed(2)}ms)`);
});
