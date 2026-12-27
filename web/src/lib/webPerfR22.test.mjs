import assert from 'node:assert/strict';
import test from 'node:test';
import { findTimelineOverlayInsertIndex, groupTimelineOverlays } from './chatTimeline.ts';
import { findFallbackMatchedLocalIndices } from './hubSync.ts';
import { clearMarkdownCache, renderMarkdownHtml } from './markdown.ts';

test('groupTimelineOverlays matches findTimelineOverlayInsertIndex on monotonic and non-monotonic timelines', () => {
  const baseMs = Date.parse('2026-12-27T00:00:00.000Z');
  const iso = (sec) => new Date(baseMs + sec * 1000).toISOString();

  // Monotonic timeline with a gap entry lacking createdAt
  const monoEntries = [
    { kind: 'msg', msg: { id: 'm0', role: 'user', text: '0', createdAt: iso(10) } },
    { kind: 'msg', msg: { id: 'm1', role: 'assistant', text: '1', createdAt: iso(20) } },
    { kind: 'msg', msg: { id: 'm2', role: 'internal', text: 'x' } },
    { kind: 'msg', msg: { id: 'm3', role: 'user', text: '3', createdAt: iso(40) } },
    { kind: 'msg', msg: { id: 'm4', role: 'assistant', text: '4', createdAt: iso(50) } },
  ];
  const monoRender = [
    { origIdx: 0 },
    { origIdx: 1 },
    { origIdx: 3 },
    { origIdx: 4 },
  ];
  const overlays = [
    { key: 'o-before', createdAt: iso(5), isBlockingPrompt: false, payload: 'before' },
    { key: 'o-block', createdAt: iso(5), isBlockingPrompt: true, payload: 'block' },
    { key: 'o-mid-b', createdAt: iso(25), isBlockingPrompt: false, payload: 'mid-b' },
    { key: 'o-mid-a', createdAt: iso(25), isBlockingPrompt: false, payload: 'mid-a' },
    { key: 'o-exact', createdAt: iso(40), isBlockingPrompt: false, payload: 'exact' },
    { key: 'o-after', createdAt: iso(99), isBlockingPrompt: false, payload: 'after' },
    { key: 'o-nodate', isBlockingPrompt: false, payload: 'nodate' },
  ];
  const plan = groupTimelineOverlays(monoEntries, monoRender, 1, overlays);
  // o-before dropped (< clampedMin=1); o-block clamped to renderIdx 1
  assert.deepEqual(plan.byRenderIndex.get(1)?.map((x) => x.key), ['o-block']);
  // o-mid-a, o-mid-b at origIdx 2 -> renderIdx 2 (origIdx 3), sorted by key
  assert.deepEqual(plan.byRenderIndex.get(2)?.map((x) => x.key), ['o-mid-a', 'o-mid-b']);
  // o-exact at origIdx 4 -> renderIdx 3 (origIdx 4)
  assert.deepEqual(plan.byRenderIndex.get(3)?.map((x) => x.key), ['o-exact']);
  // o-after (finite) before o-nodate (NaN) in trailing
  assert.deepEqual(plan.trailing.map((x) => x.key), ['o-after', 'o-nodate']);

  // Non-monotonic timeline
  const nonMono = [
    { kind: 'msg', msg: { id: 'a', role: 'user', text: 'a', createdAt: iso(10) } },
    { kind: 'msg', msg: { id: 'b', role: 'user', text: 'b', createdAt: iso(50) } },
    { kind: 'msg', msg: { id: 'c', role: 'user', text: 'c', createdAt: iso(30) } },
  ];
  const nonMonoRender = [{ origIdx: 0 }, { origIdx: 1 }, { origIdx: 2 }];
  const nmOverlays = [
    { key: 't20', createdAt: iso(20), isBlockingPrompt: false, payload: 20 },
    { key: 't40', createdAt: iso(40), isBlockingPrompt: false, payload: 40 },
    { key: 't5', createdAt: iso(5), isBlockingPrompt: false, payload: 5 },
  ];
  const nmPlan = groupTimelineOverlays(nonMono, nonMonoRender, 0, nmOverlays);
  for (const ov of nmOverlays) {
    const expectedSlot = findTimelineOverlayInsertIndex(nonMono, ov.createdAt);
    const actualList = expectedSlot >= nonMonoRender.length ? nmPlan.trailing : nmPlan.byRenderIndex.get(expectedSlot);
    assert.ok(actualList?.some((x) => x.key === ov.key), `expected ${ov.key} at slot ${expectedSlot}`);
  }

  // Empty overlays
  const emptyPlan = groupTimelineOverlays(monoEntries, monoRender, 0, []);
  assert.equal(emptyPlan.byRenderIndex.size, 0);
  assert.equal(emptyPlan.trailing.length, 0);
});

test('findFallbackMatchedLocalIndices preserves priority, ordering, and exclusions', () => {
  const baseMs = Date.parse('2026-12-27T00:00:00.000Z');
  const iso = (sec) => new Date(baseMs + sec * 1000).toISOString();

  // Clean list fast-exit
  const clean = [
    { id: 's1', botId: 'b1', role: 'user', text: 'hello', createdAt: iso(10) },
    { id: 's2', botId: 'b1', role: 'assistant', text: 'hi', createdAt: iso(12) },
  ];
  assert.equal(findFallbackMatchedLocalIndices(clean, clean).size, 0);

  // Pending beats failed for the same server message
  const candidates = [
    { id: 'local-failed', botId: 'b1', role: 'user', text: 'hello', sendStatus: 'failed', createdAt: iso(10) },
    { id: 'local-pending', botId: 'b1', role: 'user', text: 'hello', sendStatus: 'sending', createdAt: iso(11) },
    { id: 'local-nodate-failed', botId: 'b1', role: 'user', text: 'nodate', sendStatus: 'failed' },
    { id: 'local-nodate-pending', botId: 'b1', role: 'user', text: 'nodate', sendStatus: 'sending' },
  ];
  const servers = [
    { id: 'srv-1', botId: 'b1', role: 'user', text: 'hello', createdAt: iso(10) },
    { id: 'srv-2', botId: 'b1', role: 'user', text: 'nodate' },
    { id: 'srv-cid', botId: 'b1', role: 'user', text: 'hello', clientMsgId: 'cid-1', createdAt: iso(10) },
  ];
  const matched = findFallbackMatchedLocalIndices(candidates, servers);
  assert.deepEqual([...matched].sort((a, b) => a - b), [1, 3]);

  // preExistingServerIds excludes failed match
  const failedOnly = [
    { id: 'local-f', botId: 'b1', role: 'user', text: 'dup', sendStatus: 'failed', createdAt: iso(10) },
  ];
  const dupServers = [
    { id: 'srv-old', botId: 'b1', role: 'user', text: 'dup', createdAt: iso(10) },
    { id: 'srv-new', botId: 'b1', role: 'user', text: 'dup', createdAt: iso(15) },
  ];
  assert.equal(
    findFallbackMatchedLocalIndices(failedOnly, dupServers, {
      preExistingServerIds: new Set(['srv-old', 'srv-new']),
    }).size,
    0
  );
  assert.equal(
    findFallbackMatchedLocalIndices(failedOnly, dupServers, {
      preExistingServerIds: new Set(['srv-old']),
    }).has(0),
    true
  );
});

test('markdown closing fence check handles indentation, trailing whitespace, and short fences', () => {
  clearMarkdownCache();
  const md = [
    '```js',
    '  const x = 1;',
    '  ``',
    '   ```   ',
    'after',
  ].join('\n');
  const html = renderMarkdownHtml(md, 'Copy');
  const plainCode = html.replace(/<[^>]+>/g, '');
  assert.ok(plainCode.includes('const x = 1;'));
  assert.ok(plainCode.includes('``'));
  assert.ok(html.includes('<p>after</p>'));
  assert.equal((html.match(/<pre><code>/g) || []).length, 1);

  // Inline emphasis with escaped marker and backtick span
  clearMarkdownCache();
  const inlineHtml = renderMarkdownHtml('**a `**` b \\** c**', 'Copy');
  assert.ok(inlineHtml.includes('<strong>a <code>**</code> b ** c</strong>'));
});
