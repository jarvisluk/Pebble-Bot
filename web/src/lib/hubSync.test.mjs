import assert from 'node:assert/strict'; import { readFileSync } from 'node:fs'; import test from 'node:test'; import { advanceBootstrapCursorState, advanceEventSeqCursor, advanceSseCursorString, appendBoundedTaskChunk, convergeBotBusyForDurableMessages, convergeBotBusyOnTerminalMessage, extractBoundedChunkDelta, extractPersistedTurnChunks, hasTerminalAssistantReplyForTurn, isSyntheticLocalMessage, isTerminalAssistantMessage, mergeFetchedMessages, mergeMessageUpdate, mergeTaskEventsBySeq, nextSseReconnectDelayMs, parseSseEventCursor, parseSseEventSeq, reconcileBotStatusesAgainstMessages, reconcileLiveTailWithPersisted, scheduleLiveTurnHandoff, shouldDropStaleReplayEvent, upsertIncomingMessage } from './hubSync.ts'; import { MAX_LIVE_TEXT_CHARS, mergeLiveTurnFromStatus } from './liveTurn.ts'; function msg(id, text = id) { return { id, botId: 'bot1', role: 'assistant', text, createdAt: '2026-01-01T00:00:00Z' }; } test('mergeFetchedMessages preserves concurrently arrived SSE messages without resurrecting pre-fetch trimmed/reset messages', () => { const fetched = [msg('m2'), msg('m3')]; const current = [msg('m1'), msg('m2'), msg('m3'), msg('m4')]; const preFetchIds = new Set(['m1', 'm2']); const merged = mergeFetchedMessages(fetched, current, preFetchIds); assert.deepEqual(merged.map((m) => m.id), ['m2', 'm3', 'm4']); const noConcurrent = mergeFetchedMessages(fetched, [msg('m1'), msg('m2')], preFetchIds); assert.equal(noConcurrent, fetched); });
test('mergeFetchedMessages preserves synthetic local command/error replies even when in preFetchIds', () => {
  const cmd = { id: 'command_1700000000_1', botId: 'bot1', role: 'system', from: 'command', text: 'Session reset.', createdAt: '2026-01-01T00:00:01Z' }; const err = { id: 'error_1700000000_2', botId: 'bot1', role: 'system', from: 'error', text: 'Network error', createdAt: '2026-01-01T00:00:02Z' }; const localPrefixed = { id: 'local-ephemeral-1', botId: 'bot1', role: 'system', text: 'Mode switched', createdAt: '2026-01-01T00:00:03Z' }; assert.equal(isSyntheticLocalMessage(cmd), true); assert.equal(isSyntheticLocalMessage(err), true); assert.equal(isSyntheticLocalMessage(localPrefixed), true); assert.equal(isSyntheticLocalMessage(msg('m1')), false); const fetched = [msg('m2')]; const current = [msg('m1'), msg('m2'), cmd, err, localPrefixed]; const preFetchIds = new Set(['m1', 'm2', cmd.id, err.id, localPrefixed.id]); const merged = mergeFetchedMessages(fetched, current, preFetchIds); assert.deepEqual(merged.map((m) => m.id), ['m2', cmd.id, err.id, localPrefixed.id]); const newerServer = { ...msg('m3', 'later'), createdAt: '2026-01-01T00:05:00Z' }; const mergedChrono = mergeFetchedMessages([msg('m2'), newerServer], [msg('m2'), cmd, newerServer], new Set(['m2', cmd.id])); assert.deepEqual(mergedChrono.map((m) => m.id), ['m2', cmd.id, 'm3']); const rot = { id: 'rot1', botId: 'bot1', sessionId: 's2', turn: 0, role: 'context_rotation', text: 'Rotated', createdAt: '2026-01-01T00:06:00Z' }; const s2Msg = { ...msg('m_s2', 'hello'), sessionId: 's2', turn: 1, createdAt: '2026-01-01T00:05:30Z' }; const mergedRot = mergeFetchedMessages([msg('m2'), s2Msg], [msg('m2'), s2Msg, rot], new Set(['m2'])); assert.deepEqual(mergedRot.map((m) => m.id), ['m2', 'm_s2', 'rot1']);
});
test('mergeFetchedMessages keeps newer SSE message_updated payloads over stale fetched snapshots', () => { const stale = { ...msg('m2', 'Answer'), durationMs: 0, outputTokens: 0 }; const updated = { ...msg('m2', 'Answer'), durationMs: 1420, outputTokens: 512 }; const fetched = [msg('m1'), stale]; const current = [msg('m1'), updated]; const preFetchIds = new Set(['m1', 'm2']); const updatedIds = new Set(['m2']); const merged = mergeFetchedMessages(fetched, current, preFetchIds, updatedIds); assert.equal(merged.length, 2); assert.equal(merged[1].durationMs, 1420); assert.equal(merged[1].outputTokens, 512); }); test('mergeMessageUpdate preserves existing text when incoming update has empty text', () => { const existing = { ...msg('m1', 'Streamed answer'), durationMs: 0 }; const metaOnly = { ...msg('m1', ''), durationMs: 900 }; const merged = mergeMessageUpdate(existing, metaOnly); assert.equal(merged.text, 'Streamed answer'); assert.equal(merged.durationMs, 900); const fullUpdate = { ...msg('m1', 'Final answer'), durationMs: 950 }; assert.equal(mergeMessageUpdate(existing, fullUpdate).text, 'Final answer'); const readMsg = { ...msg('u1', 'Hello'), role: 'user', botReadAt: '2026-12-14T10:00:05Z' }; const staleMsg = { ...msg('u1', 'Hello'), role: 'user', botReadAt: undefined }; assert.equal(mergeMessageUpdate(readMsg, staleMsg).botReadAt, '2026-12-14T10:00:05Z'); });
test('appendBoundedTaskChunk caps per-task buffer length and evicts oldest task entries', () => { let map = {}; map = appendBoundedTaskChunk(map, 't1', 'abcdef', 8, 2); map = appendBoundedTaskChunk(map, 't1', 'ghij', 8, 2); assert.equal(map.t1, 'cdefghij'); map = appendBoundedTaskChunk(map, 't2', 'hello', 8, 2); assert.deepEqual(Object.keys(map), ['t1', 't2']); map = appendBoundedTaskChunk(map, 't3', 'world', 8, 2); assert.deepEqual(Object.keys(map), ['t2', 't3']); assert.equal(map.t1, undefined); }); test('mergeTaskEventsBySeq deduplicates overlapping sequences and preserves order', () => { const prev = [{ seq: 1, eventType: 'status', payload: {} }, { seq: 2, eventType: 'tool_use', payload: {} }]; const more = [{ seq: 2, eventType: 'tool_use', payload: {} }, { seq: 3, eventType: 'message', payload: {} }]; const merged = mergeTaskEventsBySeq(prev, more); assert.deepEqual(merged.map((e) => e.seq), [1, 2, 3]); assert.equal(mergeTaskEventsBySeq(merged, more), merged); });
test('advanceEventSeqCursor advances monotonically and flags hub-restart sequence regressions', () => { assert.deepEqual(advanceEventSeqCursor(0, 10), { nextCursor: 10, regressed: false }); assert.deepEqual(advanceEventSeqCursor(10, 15), { nextCursor: 15, regressed: false }); assert.deepEqual(advanceEventSeqCursor(15, 15), { nextCursor: 15, regressed: false }); assert.deepEqual(advanceEventSeqCursor(15, 1), { nextCursor: 1, regressed: true }); assert.deepEqual(advanceEventSeqCursor(15, 0), { nextCursor: 15, regressed: false }); assert.deepEqual(advanceEventSeqCursor(15, Number.NaN), { nextCursor: 15, regressed: false }); assert.deepEqual(advanceEventSeqCursor(10, 'a1b2c3d4:18'), { nextCursor: 18, regressed: false }); assert.deepEqual(advanceEventSeqCursor(18, 'newepoch:2'), { nextCursor: 2, regressed: true }); assert.equal(parseSseEventSeq('a1b2c3d4:0'), 0); assert.equal(parseSseEventSeq('42'), 42); assert.equal(Number.isNaN(parseSseEventSeq('a1b2c3d4:bad')), true); assert.equal(Number.isNaN(parseSseEventSeq(':5')), true); assert.equal(Number.isNaN(parseSseEventSeq('')), true); });
test('nextSseReconnectDelayMs applies capped exponential backoff', () => { assert.equal(nextSseReconnectDelayMs(0), 3000); assert.equal(nextSseReconnectDelayMs(1), 6000); assert.equal(nextSseReconnectDelayMs(2), 12000); assert.equal(nextSseReconnectDelayMs(3), 24000); assert.equal(nextSseReconnectDelayMs(4), 30000); assert.equal(nextSseReconnectDelayMs(20), 30000); assert.equal(nextSseReconnectDelayMs(-1), 3000); }); test('mergeTaskEventsBySeq keeps ascending seq order when initial fetch settles after incremental', () => { const incremental = [{ seq: 4, eventType: 'tool_use', payload: {} }]; const initial = [{ seq: 1, eventType: 'status', payload: {} }, { seq: 2, eventType: 'chunk', payload: { chunk: 'hi' } }, { seq: 3, eventType: 'chunk', payload: { chunk: '!' } }]; const merged = mergeTaskEventsBySeq(incremental, initial); assert.deepEqual(merged.map((e) => e.seq), [1, 2, 3, 4]); }); test('extractBoundedChunkDelta extracts only newly appended delta across sliding-window trims', () => { assert.deepEqual(extractBoundedChunkDelta('', 'hello'), { delta: 'hello', reset: false }); assert.deepEqual(extractBoundedChunkDelta('hello', 'hello world'), { delta: ' world', reset: false }); assert.deepEqual(extractBoundedChunkDelta('hello', 'hello'), { delta: '', reset: false }); assert.deepEqual(extractBoundedChunkDelta('hello', ''), { delta: '', reset: true }); assert.deepEqual(extractBoundedChunkDelta('abcdef', 'cdefghij'), { delta: 'ghij', reset: false }); const base = Array.from({ length: 120 }, (_, i) => String.fromCharCode(65 + (i % 26))).join(''); const trimmedNext = (base + 'NEW_DELTA_123').slice(-base.length); assert.deepEqual(extractBoundedChunkDelta(base, trimmedNext), { delta: 'NEW_DELTA_123', reset: false }); });
test('extractPersistedTurnChunks and reconcileLiveTailWithPersisted eliminate duplicate streamed output', () => { const events = [{ seq: 1, eventType: 'chunk', payload: { chunk: 'old turn' } }, { seq: 2, eventType: 'message', payload: { role: 'assistant', text: 'old turn' } }, { seq: 3, eventType: 'chunk', payload: { chunk: 'Hello ' } }, { seq: 4, eventType: 'chunk', payload: { chunk: 'world' } }, { seq: 5, eventType: 'tool_use', payload: { tool: 'bash' } }]; const turnChunks = extractPersistedTurnChunks(events); assert.equal(turnChunks, 'Hello world'); assert.equal(reconcileLiveTailWithPersisted('Hello world', turnChunks, true), ''); assert.equal(reconcileLiveTailWithPersisted('Hello world!', turnChunks, true), '!'); assert.equal(reconcileLiveTailWithPersisted('world!', turnChunks, true), '!'); assert.equal(reconcileLiveTailWithPersisted('stale', turnChunks, true), ''); assert.equal(reconcileLiveTailWithPersisted('brand-new', turnChunks, false), 'brand-new'); });
test('mergeFetchedMessages inserts concurrently arrived durable SSE messages chronologically instead of blindly appending at tail', () => {
  const m1 = { ...msg('m1', 'first'), createdAt: '2026-12-26T10:00:00.000Z' };
  const m2Stage = { ...msg('m2_stage', 'Worker'), role: 'stage', createdAt: '2026-12-26T10:00:05.000Z' };
  const m3Later = { ...msg('m3', 'later'), createdAt: '2026-12-26T10:00:10.000Z' };
  const fetched = [m1, m3Later];
  const current = [m1, m2Stage];
  const preFetchIds = new Set(['m1']);
  const merged = mergeFetchedMessages(fetched, current, preFetchIds);
  assert.deepEqual(merged.map((m) => m.id), ['m1', 'm2_stage', 'm3']);
});

test('mergeFetchedMessages protects accepted_durable_pending IDs and respects serverSupportsClientMsgIDEcho exact matching', () => {
  const m1 = { ...msg('m1', 'old'), role: 'user', createdAt: '2026-12-27T10:00:00.000Z' };
  const acceptedDurable = { ...msg('m_srv_pending', 'just sent'), role: 'user', clientMsgId: 'cid-p1', createdAt: '2026-12-27T10:00:05.000Z' };
  // Stale fetched snapshot does not contain m_srv_pending yet, even though it was in preFetchIds.
  const merged = mergeFetchedMessages(
    [m1],
    [m1, acceptedDurable],
    new Set(['m1', 'm_srv_pending']),
    undefined,
    {
      serverSupportsClientMsgIDEcho: true,
      protectedIds: new Set(['m_srv_pending']),
      protectedClientMsgIds: new Set(['cid-p1']),
    },
  );
  assert.deepEqual(merged.map((m) => m.id), ['m1', 'm_srv_pending']);

  // With serverSupportsClientMsgIDEcho=true, fuzzy text+time fallback is disabled in upsertIncomingMessage.
  const localSending = {
    id: 'local_cid_strict',
    botId: 'bot1',
    role: 'user',
    text: 'same text',
    clientMsgId: 'cid_strict',
    sendStatus: 'sending',
    createdAt: '2026-12-27T10:00:10.000Z',
  };
  const incomingNoEcho = {
    id: 'm_other_user',
    botId: 'bot1',
    role: 'user',
    text: 'same text',
    createdAt: '2026-12-27T10:00:11.000Z',
  };
  const strictRes = upsertIncomingMessage([localSending], incomingNoEcho, { serverSupportsClientMsgIDEcho: true });
  assert.equal(strictRes.replacedPlaceholder, false);
  assert.equal(strictRes.list.length, 2);

  // With exact clientMsgId echo, it replaces in-place.
  const exactRes = upsertIncomingMessage([localSending], { ...incomingNoEcho, clientMsgId: 'cid_strict' }, { serverSupportsClientMsgIDEcho: true });
  assert.equal(exactRes.replacedPlaceholder, true);
  assert.equal(exactRes.list.length, 1);
  assert.equal(exactRes.list[0].id, 'm_other_user');
});

test('mergeLiveTurnFromStatus accepts >64KB sliding tail updates without freezing', () => {
  const firstTail = 'A'.repeat(MAX_LIVE_TEXT_CHARS);
  const nextTail = 'A'.repeat(MAX_LIVE_TEXT_CHARS - 8) + 'TAIL_END';
  const existing = {
    turnId: 't-long',
    sessionId: 's1',
    turn: 1,
    text: firstTail,
    steps: [],
    toolCount: 0,
    startedAt: 1000,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: firstTail,
    interimOrder: 1,
    segments: [],
  };
  const mergedMap = mergeLiveTurnFromStatus({ bot1: existing }, 'bot1', {
    turnId: 't-long',
    sessionId: 's1',
    turn: 1,
    text: nextTail,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: nextTail,
    interimOrder: 1,
  });
  const merged = mergedMap.bot1;
  assert.ok(merged);
  assert.equal(merged.text.endsWith('TAIL_END'), true);
  assert.equal(merged.interimText.endsWith('TAIL_END'), true);
});

test('upsertIncomingMessage and mergeFetchedMessages deduplicate cross-host durable messages sharing clientMsgId', () => {
  const mA = {
    id: 'msg_predator_1',
    botId: 'slate',
    role: 'user',
    text: 'do',
    clientMsgId: 'cmsg_dup_xhost',
    originHost: 'predator-a0c1',
    createdAt: '2026-12-28T05:11:45.599Z',
  };
  const mB = {
    id: 'msg_macmini_2',
    botId: 'slate',
    role: 'user',
    text: 'do',
    clientMsgId: 'cmsg_dup_xhost',
    originHost: 'junrongs-mac-mini-local-5c08',
    botReadAt: '2026-12-28T05:11:51.000Z',
    createdAt: '2026-12-28T05:11:50.507Z',
  };
  const up = upsertIncomingMessage([mA], mB, { serverSupportsClientMsgIDEcho: true });
  assert.equal(up.list.length, 1);
  assert.equal(up.list[0].id, 'msg_predator_1');
  assert.equal(up.list[0].botReadAt, '2026-12-28T05:11:51.000Z');

  const merged = mergeFetchedMessages([mA, mB], [], new Set());
  assert.equal(merged.length, 1);
  assert.equal(merged[0].id, 'msg_predator_1');
  assert.equal(merged[0].botReadAt, '2026-12-28T05:11:51.000Z');
});

test('scheduleLiveTurnHandoff refreshes messages before clearing liveTurn and bounds zombie turns', async () => {
  const runFakeClock = async (opts) => {
    const queue = [];
    let cleared = 0;
    let done = 0;
    let refreshes = 0;
    const cancel = scheduleLiveTurnHandoff({
      delaysMs: opts.delaysMs,
      isStillHolding: opts.isStillHolding,
      hasDurableReply: opts.hasDurableReply,
      refreshMessages: async () => {
        refreshes += 1;
        await opts.onRefresh(refreshes);
      },
      onClear: () => {
        cleared += 1;
        opts.onClear?.();
      },
      onDone: () => {
        done += 1;
      },
      setTimer: (fn) => {
        const entry = { fn, cancelled: false };
        queue.push(entry);
        return entry;
      },
      clearTimer: (entry) => {
        if (entry) entry.cancelled = true;
      },
    });
    const flushAll = async () => {
      while (queue.length > 0) {
        const next = queue.shift();
        if (!next.cancelled) {
          next.fn();
          await Promise.resolve();
          await Promise.resolve();
          await Promise.resolve();
        }
      }
    };
    return { cancel, flushAll, getCleared: () => cleared, getDone: () => done, getRefreshes: () => refreshes, queue };
  };

  // Case 1: Reply missing at 1200ms, arrives on probe 2 via refreshMessages -> liveTurn stays visible until probe 2 succeeds.
  let replyArrived = false;
  let clearedAtRefresh = -1;
  const c1 = await runFakeClock({
    delaysMs: [1200, 2500, 5000],
    isStillHolding: () => true,
    hasDurableReply: () => replyArrived,
    onRefresh: async (n) => {
      if (n === 2) replyArrived = true;
    },
    onClear: () => {
      clearedAtRefresh = c1.getRefreshes();
    },
  });
  await c1.flushAll();
  assert.equal(c1.getRefreshes(), 2);
  assert.equal(c1.getCleared(), 1);
  assert.equal(clearedAtRefresh, 2);
  assert.equal(c1.getDone(), 1);

  // Case 2: Aborted turn where durable reply never arrives -> probes all steps then clears at final safety ceiling.
  const c2 = await runFakeClock({
    delaysMs: [1200, 2500, 5000],
    isStillHolding: () => true,
    hasDurableReply: () => false,
    onRefresh: async () => {},
  });
  await c2.flushAll();
  assert.equal(c2.getRefreshes(), 3);
  assert.equal(c2.getCleared(), 1);
  assert.equal(c2.getDone(), 1);

  // Case 3: New turn starts mid-handoff (cancel called) -> never clears the new turn.
  const c3 = await runFakeClock({
    delaysMs: [1200, 2500],
    isStillHolding: () => true,
    hasDurableReply: () => false,
    onRefresh: async () => {},
  });
  c3.cancel();
  await c3.flushAll();
  assert.equal(c3.getRefreshes(), 0);
  assert.equal(c3.getCleared(), 0);
});

test('advanceBootstrapCursorState and shouldDropStaleReplayEvent advance reconnect cursor and drop stale replay frames', () => {
  assert.deepEqual(parseSseEventCursor('ep1:120'), { epoch: 'ep1', seq: 120 });
  assert.deepEqual(parseSseEventCursor('42'), { epoch: '', seq: 42 });

  // Resync after backgrounding advances cursor from ep1:50 -> ep1:120 (must NOT stay stuck on ep1:50)
  const initial = {
    lastEventCursor: 'ep1:50',
    lastEventId: 50,
    bootstrapFloorEpoch: 'ep1',
    bootstrapFloorSeq: 50,
  };
  const advanced = advanceBootstrapCursorState(initial, { eventCursor: 'ep1:120', eventSeq: 120 });
  assert.equal(advanced.lastEventCursor, 'ep1:120');
  assert.equal(advanced.lastEventId, 120);
  assert.equal(advanced.bootstrapFloorEpoch, 'ep1');
  assert.equal(advanced.bootstrapFloorSeq, 120);

  // Stale replay frames seq <= 120 in ep1 are dropped; seq > 120 pass through
  assert.equal(shouldDropStaleReplayEvent(advanced.bootstrapFloorEpoch, advanced.bootstrapFloorSeq, 'ep1:80', 80), true);
  assert.equal(shouldDropStaleReplayEvent(advanced.bootstrapFloorEpoch, advanced.bootstrapFloorSeq, 'ep1:120', 120), true);
  assert.equal(shouldDropStaleReplayEvent(advanced.bootstrapFloorEpoch, advanced.bootstrapFloorSeq, '', 119), true);
  assert.equal(shouldDropStaleReplayEvent(advanced.bootstrapFloorEpoch, advanced.bootstrapFloorSeq, 'ep1:121', 121), false);
  // Different epoch after hub restart is NOT dropped by old floor
  assert.equal(shouldDropStaleReplayEvent(advanced.bootstrapFloorEpoch, advanced.bootstrapFloorSeq, 'ep2:3', 3), false);

  // Stale bootstrap with lower seq in same epoch does not regress cursor or floor
  const staleBoot = advanceBootstrapCursorState(advanced, { eventCursor: 'ep1:90', eventSeq: 90 });
  assert.equal(staleBoot, advanced);

  // Hub restart with new epoch replaces cursor and floor
  const restarted = advanceBootstrapCursorState(advanced, { eventCursor: 'ep2:5', eventSeq: 5 });
  assert.equal(restarted.lastEventCursor, 'ep2:5');
  assert.equal(restarted.lastEventId, 5);
  assert.equal(restarted.bootstrapFloorEpoch, 'ep2');
  assert.equal(restarted.bootstrapFloorSeq, 5);

  // advanceSseCursorString never regresses backwards in the same epoch
  assert.equal(advanceSseCursorString('ep1:120', 120, 'ep1:80'), 'ep1:120');
  assert.equal(advanceSseCursorString('ep1:120', 120, 'ep1:125'), 'ep1:125');
  assert.equal(advanceSseCursorString('ep1:120', 120, 'ep2:1'), 'ep2:1');
});

test('hasTerminalAssistantReplyForTurn blocks stale turn resurrection without blocking new turns or mid-turn send_message', () => {
  const u1 = { id: 'u1', botId: 'bot1', role: 'user', sessionId: 's1', turn: 1, text: 'q1', createdAt: '2026-12-31T10:00:00Z' };
  const a1 = { id: 'a1', botId: 'bot1', role: 'assistant', sessionId: 's1', turn: 1, text: 'ans1', durationMs: 800, createdAt: '2026-12-31T10:00:02Z' };
  const u2 = { id: 'u2', botId: 'bot1', role: 'user', sessionId: 's1', turn: 2, text: 'q2', createdAt: '2026-12-31T10:01:00Z' };
  const a2Mid = { id: 'a2_mid', botId: 'bot1', role: 'assistant', sessionId: 's1', turn: 2, text: 'working...', createdAt: '2026-12-31T10:01:01Z' };
  const a2Routine = { id: 'a2_rt', botId: 'bot1', role: 'assistant', from: 'routine:daily', sessionId: 's1', turn: 2, text: 'ok', durationMs: 200, createdAt: '2026-12-31T10:01:02Z' };
  const a2Final = { id: 'a2', botId: 'bot1', role: 'assistant', sessionId: 's1', turn: 2, text: 'ans2', durationMs: 1200, createdAt: '2026-12-31T10:01:05Z' };

  assert.equal(isTerminalAssistantMessage(a2Mid), false);
  assert.equal(isTerminalAssistantMessage(a2Routine), false);
  assert.equal(isTerminalAssistantMessage(a2Final), true);

  // Mid-turn send_message and routine receipts must NOT block turn 2
  assert.equal(
    hasTerminalAssistantReplyForTurn([u1, a1, u2, a2Mid, a2Routine], { turnId: 's1:2:1', sessionId: 's1', turn: 2, afterMessageId: 'u2' }),
    false,
  );
  // Once terminal assistant lands, stale replay of turn 2 is blocked
  assert.equal(
    hasTerminalAssistantReplyForTurn([u1, a1, u2, a2Mid, a2Final], { turnId: 's1:2:1', sessionId: 's1', turn: 2, afterMessageId: 'u2' }),
    true,
  );
  // Single-element lastMap preview also blocks stale turn 2 when turn matches
  assert.equal(
    hasTerminalAssistantReplyForTurn([a2Final], { turnId: 's1:2:1', sessionId: 's1', turn: 2, afterMessageId: 'u2' }),
    true,
  );
  // Brand-new turn 3 is NOT blocked
  assert.equal(
    hasTerminalAssistantReplyForTurn([u1, a1, u2, a2Final], { turnId: 's1:3:1', sessionId: 's1', turn: 3, afterMessageId: 'u3' }),
    false,
  );
  // Unnumbered prior assistant must NOT falsely block turn 2 when u2 is not yet in msgsList
  const a1NoTurn = { id: 'a1', botId: 'bot1', role: 'assistant', text: 'ans1', durationMs: 500, createdAt: '2026-12-31T10:00:02Z' };
  assert.equal(
    hasTerminalAssistantReplyForTurn([u1, a1NoTurn], { turnId: 's1:2:1', sessionId: 's1', turn: 2, afterMessageId: 'u2' }),
    false,
  );
  // Unnumbered assistant AFTER u2 IS matched when u2 is present in msgsList
  const a2NoTurn = { id: 'a2', botId: 'bot1', role: 'assistant', text: 'ans2', durationMs: 500, createdAt: '2026-12-31T10:01:05Z' };
  assert.equal(
    hasTerminalAssistantReplyForTurn([u1, a1NoTurn, u2, a2NoTurn], { turnId: 's1:2:1', sessionId: 's1', turn: 2, afterMessageId: 'u2' }),
    true,
  );
});

test('convergeBotBusyForDurableMessages and convergeBotBusyOnTerminalMessage clear stale busy even when bot.busy is true', () => {
  const u2 = { id: 'u2', botId: 'bot1', role: 'user', sessionId: 's1', turn: 2, text: 'q2', createdAt: '2026-12-31T10:01:00Z' };
  const a2 = { id: 'a2', botId: 'bot1', role: 'assistant', sessionId: 's1', turn: 2, text: 'ans2', durationMs: 900, createdAt: '2026-12-31T10:01:05Z' };
  const lt2 = { turnId: 's1:2:1000', sessionId: 's1', turn: 2, afterMessageId: 'u2' };
  const lt3 = { turnId: 's1:3:2000', sessionId: 's1', turn: 3, afterMessageId: 'u3' };

  const staleBusyBot = { id: 'bot1', name: 'Bot 1', busy: true, liveTurn: lt2 };
  const converged = convergeBotBusyForDurableMessages([staleBusyBot], 'bot1', [u2, a2], lt2);
  assert.equal(converged[0].busy, false);
  assert.equal(converged[0].liveTurn, undefined);

  // Compacting bot must not be cleared
  const compactingBot = { id: 'bot1', name: 'Bot 1', busy: true, compacting: true, liveTurn: lt2 };
  const compactingArr = [compactingBot];
  assert.equal(convergeBotBusyForDurableMessages(compactingArr, 'bot1', [u2, a2], lt2), compactingArr);

  // Newer running turn 3 must not be cleared by turn 2 reply
  const newerBusyArr = [{ id: 'bot1', name: 'Bot 1', busy: true, liveTurn: lt3 }];
  assert.equal(convergeBotBusyForDurableMessages(newerBusyArr, 'bot1', [u2, a2], lt2), newerBusyArr);

  // reconcileBotStatusesAgainstMessages cleans stale remoteLiveBots busy state in bootstrap list
  const reconciled = reconcileBotStatusesAgainstMessages([staleBusyBot], { bot1: [u2, a2] });
  assert.equal(reconciled[0].busy, false);
  assert.equal(reconciled[0].liveTurn, undefined);

  // Terminal assistant message converges stale busy=true even if bot_status(busy=false) was dropped
  const termConverged = convergeBotBusyOnTerminalMessage([staleBusyBot], a2);
  assert.equal(termConverged[0].busy, false);
  assert.equal(termConverged[0].liveTurn, undefined);

  // Terminal assistant message for turn 2 must NOT clear newer running turn 3
  assert.equal(convergeBotBusyOnTerminalMessage(newerBusyArr, a2, { activeLiveTurn: lt3 }), newerBusyArr);

  // Non-terminal assistant message (mid-turn send_message) must NOT clear busy
  const midMsg = { id: 'a2_mid', botId: 'bot1', role: 'assistant', sessionId: 's1', turn: 2, text: 'interim', createdAt: '2026-12-31T10:01:02Z' };
  const busyArr = [staleBusyBot];
  assert.equal(convergeBotBusyOnTerminalMessage(busyArr, midMsg), busyArr);
});

test('useHubEvents and useHubData wire reconnect cursor floor, durable reconciliation, and anti-resurrection gates', () => {
  const eventsSrc = readFileSync(new URL('../hooks/useHubEvents.ts', import.meta.url), 'utf8');
  const dataSrc = readFileSync(new URL('../hooks/useHubData.ts', import.meta.url), 'utf8');

  assert.ok(eventsSrc.includes('advanceBootstrapCursorState('), 'useHubEvents must advance bootstrap cursor state');
  assert.ok(eventsSrc.includes('shouldDropStaleReplayEvent('), 'useHubEvents must drop stale SSE replay frames <= bootstrapEventSeq');
  assert.ok(eventsSrc.includes('seedCursorFromBootstrap(boot)'), 'useHubEvents triggerResync/runBoot must seed cursor from bootstrap');
  assert.ok(eventsSrc.includes('hasTerminalReplyForBotTurn(st.id, st.liveTurn)'), 'bot_status must guard against stale turn resurrection');
  assert.ok(eventsSrc.includes('hasTerminalReplyForBotTurn(p.botId, p)'), 'turn_chunk/tool_use must guard against stale turn resurrection');
  assert.ok(eventsSrc.includes('convergeBotBusyOnTerminalMessage('), 'message handler must converge stale busy on terminal assistant reply');

  assert.ok(dataSrc.includes('reconcileLoadedMessagesLiveState(id, curSnap)'), 'loadMessages notModified branch must reconcile durable reply');
  assert.ok(dataSrc.includes('reconcileLoadedMessagesLiveState(id, finalMerged)'), 'loadMessages modified branch must reconcile durable reply');
  assert.ok(dataSrc.includes('convergeBotBusyForDurableMessages('), 'loadMessages must converge stale busy without gating on !bot.busy');
  assert.ok(dataSrc.includes('reconcileBotStatusesAgainstMessages('), 'loadBots must reconcile stale busy bots against cached messages');
});

test('hasTerminalAssistantReplyForTurn does not drop post-steer :s1 events before steered anchor lands', () => {
  const u1 = { id: 'u1', botId: 'bot1', role: 'user', sessionId: 's1', turn: 1, text: 'first', createdAt: '2026-12-31T10:00:00Z' };
  const preSteerCkpt = {
    id: 'a1_ckpt',
    botId: 'bot1',
    role: 'assistant',
    sessionId: 's1',
    turn: 1,
    text: 'Pre-steer reply',
    durationMs: 900,
    createdAt: '2026-12-31T10:00:03Z',
  };
  // Before steered user message u2 lands in messages, post-steer :s1 turn events must NOT be dropped.
  assert.equal(
    hasTerminalAssistantReplyForTurn([u1, preSteerCkpt], {
      turnId: 's1:1:2000:s1',
      sessionId: 's1',
      turn: 1,
      afterMessageId: 'u2',
    }),
    false,
  );
  // Once u2 and a post-steer terminal reply land, stale :s1 replays ARE blocked.
  const u2 = { id: 'u2', botId: 'bot1', role: 'user', sessionId: 's1', turn: 1, steered: true, text: 'steer', createdAt: '2026-12-31T10:00:05Z' };
  const postSteerReply = {
    id: 'a1_post',
    botId: 'bot1',
    role: 'assistant',
    sessionId: 's1',
    turn: 1,
    text: 'Post-steer reply',
    durationMs: 1200,
    createdAt: '2026-12-31T10:00:08Z',
  };
  assert.equal(
    hasTerminalAssistantReplyForTurn([u1, preSteerCkpt, u2, postSteerReply], {
      turnId: 's1:1:2000:s1',
      sessionId: 's1',
      turn: 1,
      afterMessageId: 'u2',
    }),
    true,
  );
});
