import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';
import { highlightMatchesInHtml } from './syntaxHighlight.ts';

test('highlightMatchesInHtml handles non-entity Unicode case-folding expansion (U+0130)', () => {
  // Single expanding character match (raw len 1, lowerQ len 2: "i\u0307").
  assert.equal(
    highlightMatchesInHtml('İzmir', 'İ', false),
    '<mark class="fp-find-hit">İ</mark>zmir',
  );

  // Prefix match starting with expanding character.
  assert.equal(
    highlightMatchesInHtml('İzmir', 'İz', false),
    '<mark class="fp-find-hit">İz</mark>mir',
  );

  // Full word match with expanding character.
  assert.equal(
    highlightMatchesInHtml('İzmir test', 'İzmir', false),
    '<mark class="fp-find-hit">İzmir</mark> test',
  );

  // Match occurring after expanding characters must not shift offsets.
  assert.equal(
    highlightMatchesInHtml('İstanbul İle test ve test', 'test', false),
    'İstanbul İle <mark class="fp-find-hit">test</mark> ve <mark class="fp-find-hit">test</mark>',
  );

  // Surrogate pair + U+0130 before match.
  assert.equal(
    highlightMatchesInHtml('🚀 İzmir test!', 'test', false),
    '🚀 İzmir <mark class="fp-find-hit">test</mark>!',
  );

  // Surrogate pair + U+0130 inside match.
  assert.equal(
    highlightMatchesInHtml('🚀 İzmir test!', 'İzmir', false),
    '🚀 <mark class="fp-find-hit">İzmir</mark> test!',
  );

  // Non-matching expanded text returns untouched input.
  assert.equal(
    highlightMatchesInHtml('İzmir İstanbul', 'ankara', false),
    'İzmir İstanbul',
  );
});

test('highlightMatchesInHtml preserves is-current on first match across U+0130 chunks', () => {
  // First match in non-entity U+0130 chunk receives is-current; subsequent matches do not.
  assert.equal(
    highlightMatchesInHtml('İzmir İle', 'İ', true),
    '<mark class="fp-find-hit is-current">İ</mark>zmir <mark class="fp-find-hit">İ</mark>le',
  );

  // Once consumed by a non-entity U+0130 chunk, later tagged/entity chunks must not get is-current.
  assert.equal(
    highlightMatchesInHtml('İzmir <span>İzmir &amp; test</span>', 'İzmir', true),
    '<mark class="fp-find-hit is-current">İzmir</mark> <span><mark class="fp-find-hit">İzmir</mark> &amp; test</span>',
  );

  // Non-entity and entity branches produce identical highlight output for U+0130.
  assert.equal(
    highlightMatchesInHtml('İzmir &amp; test', 'İz', false),
    '<mark class="fp-find-hit">İz</mark>mir &amp; test',
  );
});

test('R27 benchmark: highlightMatchesInHtml expanded Unicode and ASCII no-match fast path', () => {
  const unicodeLong = 'İzmir İstanbul '.repeat(200) + 'target needle';
  const qLong = 'İzmir İstanbul İzmir İstanbul İzmir';
  const t0 = performance.now();
  let unicodeHits = 0;
  for (let i = 0; i < 500; i += 1) {
    if (highlightMatchesInHtml(unicodeLong, qLong, false).includes('fp-find-hit')) {
      unicodeHits += 1;
    }
  }
  const unicodeLongMs = performance.now() - t0;
  assert.equal(unicodeHits, 500);

  const noMatchAscii = 'const fooBar = computeValue(alpha, beta, gamma); '.repeat(40);
  const t1 = performance.now();
  let unchanged = 0;
  for (let i = 0; i < 2000; i += 1) {
    if (highlightMatchesInHtml(noMatchAscii, 'zzzzNotFound', false) === noMatchAscii) {
      unchanged += 1;
    }
  }
  const noMatchAsciiMs = performance.now() - t1;
  assert.equal(unchanged, 2000);

  assert.ok(Number.isFinite(unicodeLongMs) && unicodeLongMs >= 0);
  assert.ok(Number.isFinite(noMatchAsciiMs) && noMatchAsciiMs >= 0);
});
