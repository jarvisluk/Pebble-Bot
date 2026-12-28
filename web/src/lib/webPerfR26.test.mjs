import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';
import { buildCaseFoldMap, splitHighlight } from './chatSearch.ts';
import { collectSearchHighlightSpans } from '../components/chat/useSearchHighlight.ts';

function makeSingleNodeDoc(nodes) {
  return {
    createTreeWalker() {
      let i = 0;
      return {
        nextNode() {
          if (i >= nodes.length) return null;
          const n = nodes[i];
          i += 1;
          return n;
        },
      };
    },
  };
}

test('buildCaseFoldMap maps expanded Unicode code units back to exact raw UTF-16 ranges', () => {
  const raw = 'İzmir';
  const folded = buildCaseFoldMap(raw);
  assert.equal(folded.lower, raw.toLowerCase());
  assert.equal(folded.lower.length, 6);
  assert.equal(raw.length, 5);
  assert.equal(folded.rawStarts.length, 6);
  assert.equal(folded.rawEnds.length, 6);
  assert.deepEqual(folded.rawStarts, [0, 0, 1, 2, 3, 4]);
  assert.deepEqual(folded.rawEnds, [1, 1, 2, 3, 4, 5]);
});

test('splitHighlight handles Unicode case-folding length expansion (U+0130) accurately', () => {
  // Match after U+0130 (previously shifted/truncated to "est").
  assert.deepEqual(splitHighlight('İzmir test', 'test'), [
    { text: 'İzmir ', hit: false },
    { text: 'test', hit: true },
  ]);

  // Match containing U+0130 (previously over-highlighted "İz").
  assert.deepEqual(splitHighlight('İzmir', 'İ'), [
    { text: 'İ', hit: true },
    { text: 'zmir', hit: false },
  ]);

  // Single-character expansion match (raw len 1, query len 2 after toLowerCase).
  assert.deepEqual(splitHighlight('İ', 'İ'), [
    { text: 'İ', hit: true },
  ]);

  // Multiple U+0130 before and between matches.
  assert.deepEqual(splitHighlight('İstanbul İle test ve test', 'test'), [
    { text: 'İstanbul İle ', hit: false },
    { text: 'test', hit: true },
    { text: ' ve ', hit: false },
    { text: 'test', hit: true },
  ]);

  // Surrogate pair before match + U+0130.
  assert.deepEqual(splitHighlight('🚀 İzmir test!', 'test'), [
    { text: '🚀 İzmir ', hit: false },
    { text: 'test', hit: true },
    { text: '!', hit: false },
  ]);

  // Non-matching expanded text returns untouched single segment.
  assert.deepEqual(splitHighlight('İzmir', 'ankara'), [
    { text: 'İzmir', hit: false },
  ]);

  // Standard ASCII fast path preserved.
  assert.deepEqual(splitHighlight('Foo bar foo', 'FOO'), [
    { text: 'Foo', hit: true },
    { text: ' bar ', hit: false },
    { text: 'foo', hit: true },
  ]);
});

test('collectSearchHighlightSpans never emits out-of-bounds or shifted offsets on U+0130 text', () => {
  const n1 = { nodeType: 3, nodeValue: 'İzmir test' };
  const n2 = { nodeType: 3, nodeValue: 'İstanbul İle test ve test' };
  const n3 = { nodeType: 3, nodeValue: '🚀 İzmir test!' };

  const spans = collectSearchHighlightSpans({}, 'test', 400, makeSingleNodeDoc([n1, n2, n3]));
  assert.equal(spans.length, 4);

  for (const s of spans) {
    const raw = s.node.nodeValue;
    assert.ok(s.start >= 0 && s.end <= raw.length && s.start < s.end, `out-of-bounds span [${s.start}, ${s.end}] for len ${raw.length}`);
    assert.equal(raw.slice(s.start, s.end), 'test');
  }

  // Query containing U+0130 lowercased ("i\u0307z").
  const n4 = { nodeType: 3, nodeValue: 'İzmir İstanbul' };
  const iSpans = collectSearchHighlightSpans({}, 'İ'.toLowerCase(), 400, makeSingleNodeDoc([n4]));
  assert.equal(iSpans.length, 2);
  for (const s of iSpans) {
    assert.equal(s.node.nodeValue.slice(s.start, s.end), 'İ');
  }

  // Verify maxRanges cap is respected on expanded Unicode path.
  const capped = collectSearchHighlightSpans({}, 'test', 1, makeSingleNodeDoc([n2]));
  assert.equal(capped.length, 1);
  assert.equal(capped[0].node.nodeValue.slice(capped[0].start, capped[0].end), 'test');
});

test('R26 benchmark: splitHighlight and collectSearchHighlightSpans ASCII fast path and Unicode fallback', () => {
  const asciiText = 'errorCode=42 while processing request errorCode=99 in gateway worker';
  const unicodeText = 'İstanbul İle errorCode=42 while processing errorCode=99';

  const t0 = performance.now();
  let sum = 0;
  for (let i = 0; i < 20000; i += 1) {
    sum += splitHighlight(asciiText, 'errorcode').length;
  }
  const asciiMs = performance.now() - t0;

  const t1 = performance.now();
  for (let i = 0; i < 2000; i += 1) {
    sum += splitHighlight(unicodeText, 'errorcode').length;
  }
  const unicodeMs = performance.now() - t1;

  const asciiNode = { nodeType: 3, nodeValue: asciiText.repeat(4) };
  const unicodeNode = { nodeType: 3, nodeValue: unicodeText.repeat(4) };
  const t2 = performance.now();
  for (let i = 0; i < 500; i += 1) {
    sum += collectSearchHighlightSpans({}, 'errorcode', 400, makeSingleNodeDoc([asciiNode])).length;
    sum += collectSearchHighlightSpans({}, 'errorcode', 400, makeSingleNodeDoc([unicodeNode])).length;
  }
  const spansMs = performance.now() - t2;

  assert.ok(sum > 0);
  console.log(`[R26 bench] splitHighlight ascii(20k)=${asciiMs.toFixed(2)}ms unicode(2k)=${unicodeMs.toFixed(2)}ms collectSpans(500x2)=${spansMs.toFixed(2)}ms`);
});
