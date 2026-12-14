import assert from 'node:assert/strict';
import test from 'node:test';
import {
  advanceEventSeqCursor,
  appendBoundedTaskChunk,
  extractBoundedChunkDelta,
  extractPersistedTurnChunks,
  isSyntheticLocalMessage,
  mergeFetchedMessages,
  mergeMessageUpdate,
  mergeTaskEventsBySeq,
  nextSseReconnectDelayMs,
  parseSseEventSeq,
  reconcileLiveTailWithPersisted,
} from './hubSync.ts';

function msg(id, text = id) {
  return {
    id,
    botId: 'bot1',
    role: 'assistant',
    text,
    createdAt: '2026-01-01T00:00:00Z',
  };
}

test('mergeFetchedMessages preserves concurrently arrived SSE messages without resurrecting pre-fetch trimmed/reset messages', () => {
  const fetched = [msg('m2'), msg('m3')];
  const current = [msg('m1'), msg('m2'), msg('m3'), msg('m4')];
  const preFetchIds = new Set(['m1', 'm2']);

  const merged = mergeFetchedMessages(fetched, current, preFetchIds);
  assert.deepEqual(
    merged.map((m) => m.id),
    ['m2', 'm3', 'm4']
  );

  const noConcurrent = mergeFetchedMessages(fetched, [msg('m1'), msg('m2')], preFetchIds);
  assert.equal(noConcurrent, fetched);
});

test('mergeFetchedMessages preserves synthetic local command/error replies even when in preFetchIds', () => {
  const cmd = {
    id: 'command_1700000000_1',
    botId: 'bot1',
    role: 'system',
    from: 'command',
    text: 'Session reset.',
    createdAt: '2026-01-01T00:00:01Z',
  };
  const err = {
    id: 'error_1700000000_2',
    botId: 'bot1',
    role: 'system',
    from: 'error',
    text: 'Network error',
    createdAt: '2026-01-01T00:00:02Z',
  };
  const localPrefixed = {
    id: 'local-ephemeral-1',
    botId: 'bot1',
    role: 'system',
    text: 'Mode switched',
    createdAt: '2026-01-01T00:00:03Z',
  };
  assert.equal(isSyntheticLocalMessage(cmd), true);
  assert.equal(isSyntheticLocalMessage(err), true);
  assert.equal(isSyntheticLocalMessage(localPrefixed), true);
  assert.equal(isSyntheticLocalMessage(msg('m1')), false);

  const fetched = [msg('m2')];
  const current = [msg('m1'), msg('m2'), cmd, err, localPrefixed];
  const preFetchIds = new Set(['m1', 'm2', cmd.id, err.id, localPrefixed.id]);

  const merged = mergeFetchedMessages(fetched, current, preFetchIds);
  assert.deepEqual(
    merged.map((m) => m.id),
    ['m2', cmd.id, err.id, localPrefixed.id]
  );

  const newerServer = { ...msg('m3', 'later'), createdAt: '2026-01-01T00:05:00Z' };
  const mergedChrono = mergeFetchedMessages(
    [msg('m2'), newerServer],
    [msg('m2'), cmd, newerServer],
    new Set(['m2', cmd.id])
  );
  assert.deepEqual(
    mergedChrono.map((m) => m.id),
    ['m2', cmd.id, 'm3']
  );

  const rot = {
    id: 'rot1',
    botId: 'bot1',
    sessionId: 's2',
    turn: 0,
    role: 'context_rotation',
    text: 'Rotated',
    createdAt: '2026-01-01T00:06:00Z',
  };
  const s2Msg = {
    ...msg('m_s2', 'hello'),
    sessionId: 's2',
    turn: 1,
    createdAt: '2026-01-01T00:05:30Z',
  };
  const mergedRot = mergeFetchedMessages(
    [msg('m2'), s2Msg],
    [msg('m2'), s2Msg, rot],
    new Set(['m2'])
  );
  assert.deepEqual(
    mergedRot.map((m) => m.id),
    ['m2', 'rot1', 'm_s2']
  );
});

test('mergeFetchedMessages keeps newer SSE message_updated payloads over stale fetched snapshots', () => {
  const stale = { ...msg('m2', 'Answer'), durationMs: 0, outputTokens: 0 };
  const updated = { ...msg('m2', 'Answer'), durationMs: 1420, outputTokens: 512 };
  const fetched = [msg('m1'), stale];
  const current = [msg('m1'), updated];
  const preFetchIds = new Set(['m1', 'm2']);
  const updatedIds = new Set(['m2']);

  const merged = mergeFetchedMessages(fetched, current, preFetchIds, updatedIds);
  assert.equal(merged.length, 2);
  assert.equal(merged[1].durationMs, 1420);
  assert.equal(merged[1].outputTokens, 512);
});

test('mergeMessageUpdate preserves existing text when incoming update has empty text', () => {
  const existing = { ...msg('m1', 'Streamed answer'), durationMs: 0 };
  const metaOnly = { ...msg('m1', ''), durationMs: 900 };
  const merged = mergeMessageUpdate(existing, metaOnly);
  assert.equal(merged.text, 'Streamed answer');
  assert.equal(merged.durationMs, 900);

  const fullUpdate = { ...msg('m1', 'Final answer'), durationMs: 950 };
  assert.equal(mergeMessageUpdate(existing, fullUpdate).text, 'Final answer');

  const readMsg = { ...msg('u1', 'Hello'), role: 'user', botReadAt: '2026-12-14T10:00:05Z' };
  const staleMsg = { ...msg('u1', 'Hello'), role: 'user', botReadAt: undefined };
  assert.equal(mergeMessageUpdate(readMsg, staleMsg).botReadAt, '2026-12-14T10:00:05Z');
});

test('appendBoundedTaskChunk caps per-task buffer length and evicts oldest task entries', () => {
  let map = {};
  map = appendBoundedTaskChunk(map, 't1', 'abcdef', 8, 2);
  map = appendBoundedTaskChunk(map, 't1', 'ghij', 8, 2);
  assert.equal(map.t1, 'cdefghij');

  map = appendBoundedTaskChunk(map, 't2', 'hello', 8, 2);
  assert.deepEqual(Object.keys(map), ['t1', 't2']);

  map = appendBoundedTaskChunk(map, 't3', 'world', 8, 2);
  assert.deepEqual(Object.keys(map), ['t2', 't3']);
  assert.equal(map.t1, undefined);
});

test('mergeTaskEventsBySeq deduplicates overlapping sequences and preserves order', () => {
  const prev = [
    { seq: 1, eventType: 'status', payload: {} },
    { seq: 2, eventType: 'tool_use', payload: {} },
  ];
  const more = [
    { seq: 2, eventType: 'tool_use', payload: {} },
    { seq: 3, eventType: 'message', payload: {} },
  ];
  const merged = mergeTaskEventsBySeq(prev, more);
  assert.deepEqual(
    merged.map((e) => e.seq),
    [1, 2, 3]
  );

  assert.equal(mergeTaskEventsBySeq(merged, more), merged);
});

test('advanceEventSeqCursor advances monotonically and flags hub-restart sequence regressions', () => {
  assert.deepEqual(advanceEventSeqCursor(0, 10), { nextCursor: 10, regressed: false });
  assert.deepEqual(advanceEventSeqCursor(10, 15), { nextCursor: 15, regressed: false });
  assert.deepEqual(advanceEventSeqCursor(15, 15), { nextCursor: 15, regressed: false });
  assert.deepEqual(advanceEventSeqCursor(15, 1), { nextCursor: 1, regressed: true });
  assert.deepEqual(advanceEventSeqCursor(15, 0), { nextCursor: 15, regressed: false });
  assert.deepEqual(advanceEventSeqCursor(15, Number.NaN), { nextCursor: 15, regressed: false });
  assert.deepEqual(advanceEventSeqCursor(10, 'a1b2c3d4:18'), { nextCursor: 18, regressed: false });
  assert.deepEqual(advanceEventSeqCursor(18, 'newepoch:2'), { nextCursor: 2, regressed: true });
  assert.equal(parseSseEventSeq('a1b2c3d4:0'), 0);
  assert.equal(parseSseEventSeq('42'), 42);
  assert.equal(Number.isNaN(parseSseEventSeq('a1b2c3d4:bad')), true);
  assert.equal(Number.isNaN(parseSseEventSeq(':5')), true);
  assert.equal(Number.isNaN(parseSseEventSeq('')), true);
});

test('nextSseReconnectDelayMs applies capped exponential backoff', () => {
  assert.equal(nextSseReconnectDelayMs(0), 3000);
  assert.equal(nextSseReconnectDelayMs(1), 6000);
  assert.equal(nextSseReconnectDelayMs(2), 12000);
  assert.equal(nextSseReconnectDelayMs(3), 24000);
  assert.equal(nextSseReconnectDelayMs(4), 30000);
  assert.equal(nextSseReconnectDelayMs(20), 30000);
  assert.equal(nextSseReconnectDelayMs(-1), 3000);
});

test('mergeTaskEventsBySeq keeps ascending seq order when initial fetch settles after incremental', () => {
  const incremental = [{ seq: 4, eventType: 'tool_use', payload: {} }];
  const initial = [
    { seq: 1, eventType: 'status', payload: {} },
    { seq: 2, eventType: 'chunk', payload: { chunk: 'hi' } },
    { seq: 3, eventType: 'chunk', payload: { chunk: '!' } },
  ];
  const merged = mergeTaskEventsBySeq(incremental, initial);
  assert.deepEqual(
    merged.map((e) => e.seq),
    [1, 2, 3, 4]
  );
});

test('extractBoundedChunkDelta extracts only newly appended delta across sliding-window trims', () => {
  assert.deepEqual(extractBoundedChunkDelta('', 'hello'), { delta: 'hello', reset: false });
  assert.deepEqual(extractBoundedChunkDelta('hello', 'hello world'), { delta: ' world', reset: false });
  assert.deepEqual(extractBoundedChunkDelta('hello', 'hello'), { delta: '', reset: false });
  assert.deepEqual(extractBoundedChunkDelta('hello', ''), { delta: '', reset: true });

  assert.deepEqual(extractBoundedChunkDelta('abcdef', 'cdefghij'), { delta: 'ghij', reset: false });

  const base = Array.from({ length: 120 }, (_, i) => String.fromCharCode(65 + (i % 26))).join('');
  const trimmedNext = (base + 'NEW_DELTA_123').slice(-base.length);
  assert.deepEqual(extractBoundedChunkDelta(base, trimmedNext), {
    delta: 'NEW_DELTA_123',
    reset: false,
  });
});

test('extractPersistedTurnChunks and reconcileLiveTailWithPersisted eliminate duplicate streamed output', () => {
  const events = [
    { seq: 1, eventType: 'chunk', payload: { chunk: 'old turn' } },
    { seq: 2, eventType: 'message', payload: { role: 'assistant', text: 'old turn' } },
    { seq: 3, eventType: 'chunk', payload: { chunk: 'Hello ' } },
    { seq: 4, eventType: 'chunk', payload: { chunk: 'world' } },
    { seq: 5, eventType: 'tool_use', payload: { tool: 'bash' } },
  ];
  const turnChunks = extractPersistedTurnChunks(events);
  assert.equal(turnChunks, 'Hello world');

  assert.equal(reconcileLiveTailWithPersisted('Hello world', turnChunks, true), '');
  assert.equal(reconcileLiveTailWithPersisted('Hello world!', turnChunks, true), '!');
  assert.equal(reconcileLiveTailWithPersisted('world!', turnChunks, true), '!');
  assert.equal(reconcileLiveTailWithPersisted('stale', turnChunks, true), '');
  assert.equal(reconcileLiveTailWithPersisted('brand-new', turnChunks, false), 'brand-new');
});
