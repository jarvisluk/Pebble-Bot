import assert from 'node:assert/strict';
import test from 'node:test';
import { mergeMessageUpdate, upsertIncomingMessage } from './hubSync.ts';
import { applyTurnChunkBatch, applyToolUseEvent } from './liveTurn.ts';
import { highlightMatchesInHtml } from './syntaxHighlight.ts';

test('mergeMessageUpdate preserves fields and strips synthetic properties only when present', () => {
  const clean = {
    id: 'm1',
    botId: 'b1',
    role: 'assistant',
    text: 'hello',
    botReadAt: '2026-12-28T00:00:00Z',
    sessionId: 's1',
    turn: 1,
    createdAt: '2026-12-28T00:00:00Z',
  };
  const updated = mergeMessageUpdate(clean, { id: 'm1', botId: 'b1', role: 'assistant', text: '', sessionId: 's1', turn: 1 });
  assert.equal(updated.text, 'hello');
  assert.equal(updated.botReadAt, '2026-12-28T00:00:00Z');
  assert.equal('sendStatus' in updated, false);
  assert.equal('sendError' in updated, false);
  assert.equal('localRetryPayload' in updated, false);

  const synthetic = {
    id: 'local_c1',
    clientMsgId: 'c1',
    botId: 'b1',
    role: 'user',
    text: 'hi',
    sendStatus: 'failed',
    sendError: 'timeout',
    localRetryPayload: { text: 'hi' },
  };
  const confirmed = mergeMessageUpdate(synthetic, {
    id: 'm2',
    clientMsgId: 'c1',
    botId: 'b1',
    role: 'user',
    text: 'hi',
  });
  assert.equal(confirmed.id, 'm2');
  assert.equal('sendStatus' in confirmed, false);
  assert.equal('sendError' in confirmed, false);
  assert.equal('localRetryPayload' in confirmed, false);
});

test('upsertIncomingMessage fast paths avoid unnecessary work and preserve semantics', () => {
  const base = [
    {
      id: 'm1',
      botId: 'b1',
      role: 'user',
      text: 'question',
      sessionId: 's1',
      turn: 1,
      createdAt: '2026-12-28T00:00:00Z',
      botReadAt: '2026-12-28T00:00:01Z',
    },
    {
      id: 'm2',
      botId: 'b1',
      role: 'assistant',
      text: 'answer',
      sessionId: 's1',
      turn: 1,
      createdAt: '2026-12-28T00:00:02Z',
    },
  ];

  // Exact duplicate replay returns original list reference with changed=false.
  const noop = upsertIncomingMessage(base, { ...base[1] });
  assert.equal(noop.changed, false);
  assert.equal(noop.replacedPlaceholder, false);
  assert.equal(noop.list, base);

  // Incoming with empty text keeps existing text and stays a no-op when everything else matches.
  const emptyTextReplay = upsertIncomingMessage(base, { ...base[0], text: '' });
  assert.equal(emptyTextReplay.changed, false);
  assert.equal(emptyTextReplay.list, base);

  // Incoming without id still appends cleanly.
  const appended = upsertIncomingMessage(
    base,
    { id: '', botId: 'b1', role: 'assistant', text: 'tail', sessionId: 's1', createdAt: '2026-12-28T00:00:03Z' },
    { serverSupportsClientMsgIDEcho: true },
  );
  assert.equal(appended.changed, true);
  assert.equal(appended.list.length, 3);
  assert.equal(appended.list[2].text, 'tail');

  // Matching existing id AND distinct synthetic placeholder removes placeholder and updates message.
  const withPlaceholder = [
    { id: 'local_c9', clientMsgId: 'c9', botId: 'b1', role: 'user', text: 'hi', sendStatus: 'sending' },
    { id: 'm9', clientMsgId: 'c9', botId: 'b1', role: 'user', text: 'hi' },
  ];
  const deduped = upsertIncomingMessage(withPlaceholder, {
    id: 'm9',
    clientMsgId: 'c9',
    botId: 'b1',
    role: 'user',
    text: 'hi',
  });
  assert.equal(deduped.changed, true);
  assert.equal(deduped.replacedPlaceholder, true);
  assert.equal(deduped.list.length, 1);
  assert.equal(deduped.list[0].id, 'm9');
});

test('applyTurnChunkBatch fast path preserves prose streaming and does not clobber thought interimText', () => {
  let map = {};
  map = applyTurnChunkBatch(map, 'b1', [
    { botId: 'b1', turnId: 't1', sessionId: 's1', turn: 1, chunk: '  Hello ' },
    { botId: 'b1', turnId: 't1', sessionId: 's1', turn: 1, chunk: 'world!  ' },
  ], 1000);
  assert.equal(map.b1.text, '  Hello world!  ');
  assert.equal(map.b1.interimText, 'Hello world!');
  assert.equal(map.b1.interimKind, 'prose');
  assert.equal(map.b1.segmentSeq, 1);

  // When existing interimKind is thought, plain chunk deltas must not overwrite interimText with prose.
  const thoughtMap = {
    b1: {
      ...map.b1,
      interimKind: 'thought',
      interimText: 'Thinking...',
      segmentSeq: 2,
    },
  };
  const nextThought = applyTurnChunkBatch(thoughtMap, 'b1', [
    { botId: 'b1', turnId: 't1', sessionId: 's1', turn: 1, chunk: 'Final answer' },
  ], 1010);
  assert.equal(nextThought.b1.interimKind, 'thought');
  assert.equal(nextThought.b1.interimText, 'Thinking...');
  assert.ok(nextThought.b1.text.endsWith('Final answer'));

  // Empty segments from tool use reuse a valid array without throwing.
  const afterTool = applyToolUseEvent({}, 'b1', { botId: 'b1', turnId: 't2', tool: 'read', seq: 1 }, 2000);
  assert.deepEqual(afterTool.b1.segments, []);
});

test('highlightMatchesInHtml does not corrupt HTML entities or tags', () => {
  const html = '<span class="tok-kw">if</span> (a &lt; b &amp;&amp; c &gt; d) &quot;ok&quot;';

  // Searching for entity names must NOT match inside &lt; / &amp; / &gt; / &quot;.
  assert.equal(highlightMatchesInHtml(html, 'lt', false), html);
  assert.equal(highlightMatchesInHtml(html, 'amp', false), html);
  assert.equal(highlightMatchesInHtml(html, 'quot', false), html);
  // Searching for HTML tag class name must NOT match inside <span ...>.
  assert.equal(highlightMatchesInHtml(html, 'tok-kw', false), html);

  // Searching for decoded characters highlights the entity atomically without splitting it.
  assert.equal(
    highlightMatchesInHtml(html, '<', true),
    '<span class="tok-kw">if</span> (a <mark class="fp-find-hit is-current">&lt;</mark> b &amp;&amp; c &gt; d) &quot;ok&quot;',
  );
  assert.equal(
    highlightMatchesInHtml(html, '&&', false),
    '<span class="tok-kw">if</span> (a &lt; b <mark class="fp-find-hit">&amp;&amp;</mark> c &gt; d) &quot;ok&quot;',
  );
  assert.equal(
    highlightMatchesInHtml(html, '"ok"', true),
    '<span class="tok-kw">if</span> (a &lt; b &amp;&amp; c &gt; d) <mark class="fp-find-hit is-current">&quot;ok&quot;</mark>',
  );

  // Normal plain text matching still works with activeLineMatch on the first hit only.
  assert.equal(
    highlightMatchesInHtml('foo bar Foo', 'foo', true),
    '<mark class="fp-find-hit is-current">foo</mark> bar <mark class="fp-find-hit">Foo</mark>',
  );

  // UTF-16 offset alignment when entities or raw characters expand on toLowerCase() or form surrogate pairs.
  assert.equal(
    highlightMatchesInHtml('&#x0130; &amp; foo', 'foo', true),
    '&#x0130; &amp; <mark class="fp-find-hit is-current">foo</mark>',
  );
  assert.equal(
    highlightMatchesInHtml('&#x1F600; &amp; foo', 'foo', true),
    '&#x1F600; &amp; <mark class="fp-find-hit is-current">foo</mark>',
  );
  assert.equal(
    highlightMatchesInHtml('&#x0130; &amp; foo bar', 'foo', true),
    '&#x0130; &amp; <mark class="fp-find-hit is-current">foo</mark> bar',
  );
  assert.equal(
    highlightMatchesInHtml('&#x1F600; &amp; foo bar', 'foo', true),
    '&#x1F600; &amp; <mark class="fp-find-hit is-current">foo</mark> bar',
  );
  assert.equal(
    highlightMatchesInHtml('😀 &amp; foo bar', 'foo', true),
    '😀 &amp; <mark class="fp-find-hit is-current">foo</mark> bar',
  );
});
