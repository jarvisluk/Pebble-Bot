import assert from 'node:assert/strict';
import test from 'node:test';
import {
  annotateHits,
  chatSearchPath,
  countNewSince,
  hitPosition,
  shouldFollowHistorySync,
  splitHighlight,
  stepHit,
} from './chatSearch.ts';

const hit = (id, extra = {}) => ({
  messageId: id,
  sessionId: 's',
  turn: 1,
  role: 'assistant',
  excerpt: id,
  createdAt: '2026-12-01T00:00:00Z',
  ...extra,
});
const msg = (id, role = 'assistant') => ({ id, botId: 'b', role, text: '', createdAt: '' });

test('chatSearchPath encodes bot and query', () => {
  assert.equal(
    chatSearchPath('a b', 'x&y'),
    '/api/bots/a%20b/history?query=x%26y&limit=50&maxChars=160'
  );
});

test('annotateHits marks hits inside the loaded window', () => {
  const out = annotateHits([hit('m1'), hit('m9'), hit('r1')], [msg('m1'), msg('r1', 'context_rotation')]);
  assert.deepEqual(
    out.map((h) => h.loaded),
    [true, false, false]
  );
});

test('stepHit walks loaded hits newest-first and clamps at ends', () => {
  const hits = annotateHits([hit('a'), hit('x'), hit('b'), hit('c')], [msg('a'), msg('b'), msg('c')]);
  assert.equal(stepHit(hits, -1, 'older'), 0);
  assert.equal(stepHit(hits, 0, 'older'), 2);
  assert.equal(stepHit(hits, 2, 'older'), 3);
  assert.equal(stepHit(hits, 3, 'older'), 3);
  assert.equal(stepHit(hits, 3, 'newer'), 2);
  assert.equal(stepHit(hits, 2, 'newer'), 0);
  assert.equal(stepHit(hits, 0, 'newer'), 0);
  assert.equal(stepHit(hits, -1, 'newer'), 3);
});

test('stepHit returns -1 when nothing is jumpable', () => {
  const hits = annotateHits([hit('x')], []);
  assert.equal(stepHit(hits, -1, 'older'), -1);
  assert.equal(stepHit([], -1, 'newer'), -1);
});

test('hitPosition counts only loaded hits', () => {
  const hits = annotateHits([hit('a'), hit('x'), hit('b')], [msg('a'), msg('b')]);
  assert.deepEqual(hitPosition(hits, 2), { index: 2, total: 2 });
  assert.deepEqual(hitPosition(hits, -1), { index: 0, total: 2 });
});

test('splitHighlight is case-insensitive and keeps original casing', () => {
  assert.deepEqual(splitHighlight('Foo bar foo', 'FOO'), [
    { text: 'Foo', hit: true },
    { text: ' bar ', hit: false },
    { text: 'foo', hit: true },
  ]);
  assert.deepEqual(splitHighlight('abc', ''), [{ text: 'abc', hit: false }]);
  assert.deepEqual(splitHighlight('abc', 'z'), [{ text: 'abc', hit: false }]);
});

test('countNewSince ignores baseline ids and hidden roles', () => {
  const base = new Set(['a']);
  assert.equal(countNewSince(base, [msg('a'), msg('b'), msg('c', 'context_rotation'), msg('d', 'user')]), 2);
  assert.equal(countNewSince(null, [msg('a')]), 0);
});

test('shouldFollowHistorySync snaps unless user scrolled away or explicitly jumped', () => {
  assert.equal(shouldFollowHistorySync(false, false, false), true);
  assert.equal(shouldFollowHistorySync(true, false, false), false);
  assert.equal(shouldFollowHistorySync(false, true, false), false);
  assert.equal(shouldFollowHistorySync(false, false, true), false);
});
