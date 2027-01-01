import assert from 'node:assert/strict';
import test from 'node:test';
import {
  applyToolUseEvent,
  applyTurnChunkBatch,
  applyTurnChunkEvent,
  applyTurnChunkState,
  applyTurnPlanEvent,
  applyTurnRetryEvent,
  applyTurnSteeredEvent,
  buildLinearTimeline,
  clearLiveTurn,
  hydrateLiveTurnsFromBots,
  isStaleLiveTurnEvent,
  MAX_LIVE_TEXT_CHARS,
  mergeChunkByOffset,
  mergeLiveTurnFromStatus,
  parseTurnSteerEpoch,
  visibleLiveTimelineItems,
} from './liveTurn.ts';

const BOT = 'bot1';

test('mergeLiveTurnFromStatus creates a turn from status liveTurn', () => {
  const map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't1',
    startedAt: 1000,
    tools: ['read', 'bash'],
    lastTool: 'bash',
    text: 'hi',
  });
  assert.equal(map[BOT].turnId, 't1');
  assert.equal(map[BOT].toolCount, 2);
  assert.equal(map[BOT].steps.length, 2);
  assert.equal(map[BOT].steps[1].tool, 'bash');
  assert.equal(map[BOT].text, 'hi');
  assert.equal(map[BOT].startedAt, 1000);
});

test('mergeLiveTurnFromStatus merges monotonically and never regresses newer SSE state', () => {
  let map = {};
  map = applyToolUseEvent(map, BOT, { turnId: 't1', tool: 'read', seq: 1, createdAt: 10, startedAt: 5 });
  map = applyToolUseEvent(map, BOT, { turnId: 't1', tool: 'bash', seq: 2, createdAt: 20, toolCount: 2 });
  map = applyTurnChunkEvent(map, BOT, { turnId: 't1', chunk: 'partial streamed text' });
  const same = mergeLiveTurnFromStatus(map, BOT, {
    turnId: 't1',
    startedAt: 5,
    steps: [{ seq: 1, kind: 'tool', tool: 'read', createdAt: 10 }],
    toolCount: 1,
    lastTool: 'read',
    text: 'partial',
  });
  assert.equal(same, map);
  assert.equal(same[BOT].steps.length, 2);
  assert.equal(same[BOT].text, 'partial streamed text');
  assert.equal(same[BOT].lastTool, 'bash');
  assert.equal(same[BOT].toolCount, 2);

  const advanced = mergeLiveTurnFromStatus(map, BOT, {
    turnId: 't1',
    steps: [
      { seq: 1, kind: 'tool', tool: 'read', createdAt: 10 },
      { seq: 2, kind: 'tool', tool: 'bash', createdAt: 20 },
      { seq: 3, kind: 'tool', tool: 'grep', createdAt: 30 },
    ],
    toolCount: 3,
    lastTool: 'grep',
    text: 'partial streamed text and more',
  });
  assert.equal(advanced[BOT].steps.length, 3);
  assert.equal(advanced[BOT].lastTool, 'grep');
  assert.equal(advanced[BOT].toolCount, 3);
  assert.equal(advanced[BOT].text, 'partial streamed text and more');
});

test('mergeLiveTurnFromStatus merges same turnId and preserves steps when omitted', () => {
  let map = {};
  map = applyToolUseEvent(map, BOT, { turnId: 't1', tool: 'read', seq: 1, createdAt: 10 });
  map = applyTurnChunkEvent(map, BOT, { turnId: 't1', chunk: 'partial' });
  map = mergeLiveTurnFromStatus(map, BOT, { turnId: 't1', lastTool: 'grep', toolCount: 3 });
  assert.equal(map[BOT].steps.length, 1);
  assert.equal(map[BOT].text, 'partial');
  assert.equal(map[BOT].lastTool, 'grep');
  assert.equal(map[BOT].toolCount, 3);
});

test('mergeLiveTurnFromStatus replaces older turn with newer turnId', () => {
  let map = {};
  map = applyToolUseEvent(map, BOT, { turnId: 't1', tool: 'read', seq: 1 });
  map = mergeLiveTurnFromStatus(map, BOT, { turnId: 't2', startedAt: 5000, tools: ['grep'] });
  assert.equal(map[BOT].turnId, 't2');
  assert.equal(map[BOT].steps.length, 1);
  assert.equal(map[BOT].lastTool, 'grep');
});

test('mergeLiveTurnFromStatus clears entry when liveTurn omitted', () => {
  let map = {};
  map = applyToolUseEvent(map, BOT, { turnId: 't1', tool: 'read' });
  map = mergeLiveTurnFromStatus(map, BOT, undefined);
  assert.equal(BOT in map, false);
  const again = mergeLiveTurnFromStatus(map, BOT, undefined);
  assert.equal(again, map);
});

test('hydrateLiveTurnsFromBots hydrates busy bots, clears idle/compacting, and prunes deleted bots', () => {
  let map = applyToolUseEvent({}, 'gone', { turnId: 'tg', tool: 'bash', seq: 1 });
  map = applyToolUseEvent(map, 'idle', { turnId: 'ti', tool: 'read', seq: 1 });
  map = applyToolUseEvent(map, 'busy1', { turnId: 'tb1', tool: 'read', seq: 1, startedAt: 100 });
  map = applyToolUseEvent(map, 'busy1', { turnId: 'tb1', tool: 'grep', seq: 2, startedAt: 100 });
  const hydrated = hydrateLiveTurnsFromBots(map, [
    { id: 'idle', busy: false },
    { id: 'compacting', busy: true, compacting: true, liveTurn: { turnId: 'tc', lastTool: 'read' } },
    {
      id: 'busy1',
      busy: true,
      liveTurn: {
        turnId: 'tb1',
        startedAt: 100,
        steps: [{ seq: 1, kind: 'tool', tool: 'read', createdAt: 101 }],
        toolCount: 1,
      },
    },
    {
      id: 'busy2',
      busy: true,
      liveTurn: {
        turnId: 'tb2',
        startedAt: 200,
        steps: [{ seq: 1, kind: 'tool', tool: 'bash', createdAt: 205 }],
        text: 'working',
      },
    },
  ]);
  assert.equal('gone' in hydrated, false);
  assert.equal('idle' in hydrated, false);
  assert.equal('compacting' in hydrated, false);
  assert.equal(hydrated.busy1.steps.length, 2);
  assert.equal(hydrated.busy1.lastTool, 'grep');
  assert.equal(hydrated.busy2.turnId, 'tb2');
  assert.equal(hydrated.busy2.text, 'working');
  assert.equal(hydrated.busy2.lastTool, 'bash');
});

test('applyToolUseEvent appends steps within the same turn and dedupes by seq+tool', () => {
  let map = {};
  map = applyToolUseEvent(map, BOT, { turnId: 't1', tool: 'read', seq: 1, createdAt: 10, startedAt: 5 });
  map = applyToolUseEvent(map, BOT, { turnId: 't1', tool: 'bash', seq: 2, createdAt: 20 });
  map = applyToolUseEvent(map, BOT, { turnId: 't1', tool: 'bash', seq: 2, createdAt: 20 });
  assert.equal(map[BOT].steps.length, 2);
  assert.equal(map[BOT].lastTool, 'bash');
  assert.equal(map[BOT].toolCount, 2);
  assert.equal(map[BOT].startedAt, 5);
});

test('applyToolUseEvent resets state when turnId changes', () => {
  let map = {};
  map = applyToolUseEvent(map, BOT, { turnId: 't1', tool: 'read', seq: 1 });
  map = applyToolUseEvent(map, BOT, { turnId: 't2', tool: 'grep', seq: 1, createdAt: 50, toolCount: 9 });
  assert.equal(map[BOT].turnId, 't2');
  assert.equal(map[BOT].steps.length, 1);
  assert.equal(map[BOT].text, '');
  assert.equal(map[BOT].toolCount, 9);
});

test('applyToolUseEvent without turnId appends to existing turn (legacy payload)', () => {
  let map = {};
  map = applyToolUseEvent(map, BOT, { turnId: 't1', tool: 'read', seq: 1 });
  map = applyToolUseEvent(map, BOT, { tool: 'grep' });
  assert.equal(map[BOT].turnId, 't1');
  assert.equal(map[BOT].steps.length, 2);
});

test('applyTurnChunkEvent appends text, defaults startedAt safely, and starts a turn when missing', () => {
  let map = {};
  map = applyTurnChunkEvent(map, BOT, { turnId: 't1', chunk: 'Hello ', startedAt: 100 });
  map = applyTurnChunkEvent(map, BOT, { turnId: 't1', chunk: 'world' });
  assert.equal(map[BOT].text, 'Hello world');
  assert.equal(map[BOT].startedAt, 100);
  map = applyTurnChunkEvent(map, BOT, { turnId: 't2', chunk: 'next' }, 9999);
  assert.equal(map[BOT].turnId, 't2');
  assert.equal(map[BOT].text, 'next');
  assert.equal(map[BOT].startedAt, 9999);
});

test('applyTurnChunkEvent ignores empty payloads', () => {
  const map = {};
  assert.equal(applyTurnChunkEvent(map, BOT, {}), map);
  assert.equal(applyTurnChunkEvent(map, BOT, { turnId: 't1' }), map);
});

test('clearLiveTurn removes only the target bot', () => {
  let map = {};
  map = applyToolUseEvent(map, 'a', { turnId: 't1', tool: 'read' });
  map = applyToolUseEvent(map, 'b', { turnId: 't1', tool: 'read' });
  map = clearLiveTurn(map, 'a');
  assert.equal('a' in map, false);
  assert.equal('b' in map, true);
  assert.equal(clearLiveTurn(map, 'a'), map);
});

test('applyTurnChunkEvent handles thought-only updates, segment transitions, and applyTurnPlanEvent', () => {
  let map = {};
  map = applyTurnChunkEvent(map, BOT, {
    turnId: 't1',
    chunk: '',
    segmentSeq: 1,
    interimKind: 'thought',
    interimText: 'Checking catalog entries.',
    interimOrder: 1,
    startedAt: 100,
  });
  assert.equal(map[BOT].segmentSeq, 1);
  assert.equal(map[BOT].interimKind, 'thought');
  assert.equal(map[BOT].interimText, 'Checking catalog entries.');
  assert.equal(map[BOT].interimOrder, 1);

  map = applyTurnPlanEvent(map, BOT, {
    turnId: 't1',
    plan: { done: 2, total: 4, current: 'Register study' },
  });
  assert.deepEqual(map[BOT].plan, { done: 2, total: 4, current: 'Register study' });

  map = applyTurnChunkEvent(map, BOT, {
    turnId: 't1',
    chunk: 'Missing module registration found.',
    segmentSeq: 2,
    interimKind: 'prose',
    interimText: 'Missing module registration found.',
    interimOrder: 3,
    segments: [{ seq: 1, kind: 'thought', text: 'Checking catalog entries.', createdAt: 105, order: 1 }],
  });
  assert.equal(map[BOT].segmentSeq, 2);
  assert.equal(map[BOT].interimKind, 'prose');
  assert.equal(map[BOT].interimText, 'Missing module registration found.');
  assert.equal(map[BOT].interimOrder, 3);
  assert.equal(map[BOT].segments.length, 1);
  assert.equal(map[BOT].segments[0].kind, 'thought');
  assert.equal(map[BOT].segments[0].order, 1);
});

test('preserves order and interimOrder across status merge and SSE events without regression', () => {
  let map = {};
  map = applyTurnChunkEvent(map, BOT, {
    turnId: 't1',
    segmentSeq: 1,
    interimKind: 'thought',
    interimText: 'Inspecting files',
    interimOrder: 1,
    startedAt: 1000,
  });
  map = applyToolUseEvent(map, BOT, {
    turnId: 't1',
    tool: 'read',
    seq: 1,
    order: 2,
    createdAt: 1010,
    segments: [{ seq: 1, kind: 'thought', text: 'Inspecting files', createdAt: 1005, order: 1 }],
  });
  // Status payload missing order fields should not erase existing order values
  map = mergeLiveTurnFromStatus(map, BOT, {
    turnId: 't1',
    startedAt: 1000,
    steps: [{ seq: 1, kind: 'tool', tool: 'read', createdAt: 1010 }],
    segments: [{ seq: 1, kind: 'thought', text: 'Inspecting files', createdAt: 1005 }],
    segmentSeq: 1,
    interimKind: 'thought',
    interimText: 'Inspecting files',
  });
  assert.equal(map[BOT].steps[0].order, 2);
  assert.equal(map[BOT].segments[0].order, 1);
  assert.equal(map[BOT].interimOrder, 1);
});

test('propagates afterMessageId across status merge, tool_use, turn_chunk, and turn_plan events', () => {
  let map = {};
  map = mergeLiveTurnFromStatus(map, BOT, {
    turnId: 's1:2:1000:s1',
    sessionId: 's1',
    turn: 2,
    startedAt: 1000,
    afterMessageId: 'msg_stage_1',
  });
  assert.equal(map[BOT].afterMessageId, 'msg_stage_1');

  // Subsequent tool_use without afterMessageId preserves existing afterMessageId
  map = applyToolUseEvent(map, BOT, {
    turnId: 's1:2:1000:s1',
    tool: 'grep',
    seq: 1,
    createdAt: 1010,
  });
  assert.equal(map[BOT].afterMessageId, 'msg_stage_1');

  // New turnId from turn_chunk carries its own afterMessageId
  map = applyTurnChunkEvent(map, BOT, {
    turnId: 's1:2:2000:s2',
    sessionId: 's1',
    turn: 2,
    startedAt: 2000,
    afterMessageId: 'msg_stage_2',
    chunk: 'Continuing after second subagent',
  });
  assert.equal(map[BOT].afterMessageId, 'msg_stage_2');

  // turn_plan preserves existing afterMessageId
  map = applyTurnPlanEvent(map, BOT, {
    turnId: 's1:2:2000:s2',
    plan: { done: 1, total: 2, current: 'Verify' },
  });
  assert.equal(map[BOT].afterMessageId, 'msg_stage_2');
});

test('applyTurnRetryEvent sets, deduplicates, and clears retry state', () => {
  let map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-retry',
    sessionId: 's1',
    turn: 1,
    startedAt: 1000,
    retry: { attempt: 1, reason: 'timeout', delayMs: 500 },
  });
  assert.deepEqual(map[BOT].retry, { attempt: 1, reason: 'timeout', delayMs: 500 });

  const prev = map;
  map = applyTurnRetryEvent(map, BOT, {
    turnId: 't-retry',
    retry: { attempt: 1, reason: 'timeout', delayMs: 500 },
  });
  assert.equal(map, prev);

  map = applyTurnRetryEvent(map, BOT, {
    turnId: 't-retry',
    retry: { attempt: 2, reason: 'EOF', delayMs: 1500 },
  });
  assert.deepEqual(map[BOT].retry, { attempt: 2, reason: 'EOF', delayMs: 1500 });

  map = applyTurnRetryEvent(map, BOT, {
    turnId: 't-retry',
    retry: null,
  });
  assert.equal(map[BOT].retry, undefined);
});

test('buildLinearTimeline interleaves thoughts, grouped tool bursts, and prose by order', () => {
  let map = {};
  map = mergeLiveTurnFromStatus(map, BOT, {
    turnId: 't1',
    startedAt: 1000,
    segments: [
      { seq: 1, kind: 'thought', text: 'Need to check layout and CSS.', createdAt: 1001, order: 1 },
      { seq: 2, kind: 'prose', text: 'I found two files to update.', createdAt: 1040, order: 4 },
    ],
    steps: [
      { seq: 1, kind: 'tool', tool: 'read', createdAt: 1010, order: 2 },
      { seq: 2, kind: 'tool', tool: 'grep', createdAt: 1020, order: 3 },
      { seq: 3, kind: 'tool', tool: 'edit', createdAt: 1050, order: 5 },
    ],
    segmentSeq: 3,
    interimKind: 'prose',
    interimText: 'Applying the changes now...',
    interimOrder: 6,
  });

  const timeline = buildLinearTimeline(map[BOT]);
  assert.equal(timeline.length, 5);

  assert.equal(timeline[0].kind, 'thought');
  assert.equal(timeline[0].id, 'thought-1');
  assert.equal(timeline[0].isActive, false);

  assert.equal(timeline[1].kind, 'tool_burst');
  assert.equal(timeline[1].id, 'tool-1');
  assert.deepEqual(
    timeline[1].steps.map((s) => s.tool),
    ['read', 'grep']
  );

  assert.equal(timeline[2].kind, 'prose');
  assert.equal(timeline[2].id, 'prose-2');
  assert.equal(timeline[2].isActive, false);
  assert.equal(timeline[2].text, 'I found two files to update.');

  assert.equal(timeline[3].kind, 'tool_burst');
  assert.equal(timeline[3].id, 'tool-3');
  assert.deepEqual(
    timeline[3].steps.map((s) => s.tool),
    ['edit']
  );

  assert.equal(timeline[4].kind, 'prose');
  assert.equal(timeline[4].id, 'prose-3');
  assert.equal(timeline[4].isActive, true);
  assert.equal(timeline[4].text, 'Applying the changes now...');
});

test('buildLinearTimeline falls back to createdAt then seq when order is absent (legacy server)', () => {
  const map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-legacy',
    startedAt: 1000,
    segments: [
      { seq: 1, kind: 'thought', text: 'Thinking first', createdAt: 1001 },
      { seq: 2, kind: 'prose', text: 'Middle update', createdAt: 1030 },
    ],
    steps: [
      { seq: 1, kind: 'tool', tool: 'read', createdAt: 1010 },
      { seq: 2, kind: 'tool', tool: 'grep', createdAt: 1020 },
      { seq: 3, kind: 'tool', tool: 'bash', createdAt: 1040 },
    ],
    segmentSeq: 3,
    interimKind: 'prose',
    interimText: 'Streaming tail',
  });

  const timeline = buildLinearTimeline(map[BOT]);
  assert.deepEqual(
    timeline.map((item) => item.kind),
    ['thought', 'tool_burst', 'prose', 'tool_burst', 'prose']
  );
  assert.equal(timeline[1].kind === 'tool_burst' ? timeline[1].steps.length : 0, 2);
  assert.equal(timeline[4].kind === 'prose' ? timeline[4].isActive : false, true);
});

test('buildLinearTimeline deduplicates active interim against archived segment with same seq', () => {
  const map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-dedup',
    startedAt: 1000,
    segments: [
      { seq: 1, kind: 'thought', text: 'Initial thought', createdAt: 1001, order: 1 },
      { seq: 2, kind: 'prose', text: 'Draft', createdAt: 1010, order: 2 },
    ],
    segmentSeq: 2,
    interimKind: 'prose',
    interimText: 'Draft extended',
    interimOrder: 2,
  });

  const timeline = buildLinearTimeline(map[BOT]);
  assert.equal(timeline.length, 2);
  assert.equal(timeline[0].kind, 'thought');
  assert.equal(timeline[1].kind, 'prose');
  assert.equal(timeline[1].text, 'Draft extended');
  assert.equal(timeline[1].isActive, true);
});

test('buildLinearTimeline places active tail after ordered items when interimOrder is omitted', () => {
  const map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-tail',
    startedAt: 1000,
    segments: [{ seq: 1, kind: 'thought', text: 'Checking', createdAt: 1001, order: 1 }],
    steps: [{ seq: 1, kind: 'tool', tool: 'read', createdAt: 1005, order: 2 }],
    segmentSeq: 2,
    interimKind: 'prose',
    interimText: 'Final answer streaming',
  });

  const timeline = buildLinearTimeline(map[BOT]);
  assert.deepEqual(
    timeline.map((item) => item.kind),
    ['thought', 'tool_burst', 'prose']
  );
  assert.equal(timeline[2].kind === 'prose' ? timeline[2].isActive : false, true);
});

test('visibleLiveTimelineItems folds historical thoughts and tool bursts when collapsed', () => {
  const map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-fold',
    startedAt: 1000,
    segments: [
      { seq: 1, kind: 'thought', text: 'Thought 1', createdAt: 1001, order: 1 },
      { seq: 2, kind: 'prose', text: 'Interim reply', createdAt: 1003, order: 3 },
      { seq: 3, kind: 'thought', text: 'Thought 2', createdAt: 1004, order: 4 },
    ],
    steps: [
      { seq: 1, kind: 'tool', tool: 'read', createdAt: 1002, order: 2 },
      { seq: 2, kind: 'tool', tool: 'bash', createdAt: 1005, order: 5 },
    ],
  });
  const timeline = buildLinearTimeline(map[BOT]);
  assert.deepEqual(
    timeline.map((item) => item.kind),
    ['thought', 'tool_burst', 'prose', 'thought', 'tool_burst']
  );
  assert.deepEqual(
    visibleLiveTimelineItems(timeline, false).map((item) => item.kind),
    ['prose', 'thought', 'tool_burst']
  );
  assert.equal(visibleLiveTimelineItems(timeline, true).length, 5);
});

test('visibleLiveTimelineItems pairs trailing tool burst with latest thought when collapsed', () => {
  const map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-pair',
    startedAt: 1000,
    segments: [
      { seq: 1, kind: 'thought', text: 'First thought', createdAt: 1001, order: 1 },
      { seq: 2, kind: 'thought', text: 'Checking magpie config', createdAt: 1003, order: 3 },
    ],
    steps: [
      { seq: 1, kind: 'tool', tool: 'read', createdAt: 1002, order: 2 },
      { seq: 2, kind: 'tool', tool: 'grep -rn "magpie" /tmp/foo | head -n 35', createdAt: 1004, order: 4 },
    ],
  });
  const timeline = buildLinearTimeline(map[BOT]);
  assert.deepEqual(
    timeline.map((item) => item.kind),
    ['thought', 'tool_burst', 'thought', 'tool_burst']
  );
  const collapsed = visibleLiveTimelineItems(timeline, false);
  assert.deepEqual(
    collapsed.map((item) => item.kind),
    ['thought', 'tool_burst']
  );
  assert.equal(collapsed[0].kind === 'thought' ? collapsed[0].text : '', 'Checking magpie config');
});

test('buildLinearTimeline suppresses standalone NO_REPLY prose markers', () => {
  const onlyNoReply = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-nr-1',
    startedAt: 1000,
    interimKind: 'prose',
    interimText: '`NO_REPLY`',
    segmentSeq: 1,
    interimOrder: 1,
  });
  assert.deepEqual(buildLinearTimeline(onlyNoReply[BOT]), []);

  const withTool = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-nr-2',
    startedAt: 1000,
    steps: [{ seq: 1, kind: 'tool', tool: 'MCP Tool call_tool', createdAt: 1001, order: 1 }],
    segments: [{ seq: 1, kind: 'prose', text: 'NO_REPLY', createdAt: 1002, order: 2 }],
    interimKind: 'prose',
    interimText: 'NO_REPLY.',
    segmentSeq: 2,
    interimOrder: 3,
  });
  const tl = buildLinearTimeline(withTool[BOT]);
  assert.deepEqual(
    tl.map((item) => item.kind),
    ['tool_burst']
  );

  const normal = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-nr-3',
    startedAt: 1000,
    interimKind: 'prose',
    interimText: 'NO_REPLY is a sentinel token.',
    segmentSeq: 1,
    interimOrder: 1,
  });
  assert.equal(buildLinearTimeline(normal[BOT]).length, 1);
});

test('turn_steered transitions anchor smoothly and rejects stale pre-steer epochs', () => {
  assert.equal(parseTurnSteerEpoch('s1:2:1000'), 0);
  assert.equal(parseTurnSteerEpoch('s1:2:2000:s1'), 1);
  assert.equal(parseTurnSteerEpoch('s1:2:3000:s12'), 12);

  let map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 's1:2:1000',
    sessionId: 's1',
    turn: 2,
    startedAt: 1000,
    afterMessageId: 'u1',
    text: 'Pre-steer output',
  });

  // turn_steered advances turnId and anchors under steered user message u2.
  map = applyTurnSteeredEvent(map, BOT, {
    botId: BOT,
    messageId: 'u2',
    sessionId: 's1',
    turn: 2,
    turnId: 's1:2:2000:s1',
    afterMessageId: 'u2',
    startedAt: 2000,
  });
  assert.equal(map[BOT].turnId, 's1:2:2000:s1');
  assert.equal(map[BOT].afterMessageId, 'u2');

  // Delayed pre-steer chunk / tool / status from epoch 0 must NOT jump back to u1.
  assert.equal(isStaleLiveTurnEvent(map[BOT], 's1:2:1000', 's1', 2), true);
  map = applyTurnChunkEvent(map, BOT, {
    botId: BOT,
    turnId: 's1:2:1000',
    sessionId: 's1',
    turn: 2,
    afterMessageId: 'u1',
    chunk: 'stale chunk',
  });
  assert.equal(map[BOT].turnId, 's1:2:2000:s1');
  assert.equal(map[BOT].afterMessageId, 'u2');
  assert.equal(map[BOT].text, '');

  // Same-epoch turn_steered preserves accumulated post-steer streaming text.
  map = applyTurnChunkEvent(map, BOT, {
    botId: BOT,
    turnId: 's1:2:2000:s1',
    sessionId: 's1',
    turn: 2,
    chunk: 'Post-steer stream',
  });
  map = applyTurnSteeredEvent(map, BOT, {
    botId: BOT,
    messageId: 'u2',
    sessionId: 's1',
    turn: 2,
    turnId: 's1:2:2000:s1',
    afterMessageId: 'u2',
  });
  assert.equal(map[BOT].text, 'Post-steer stream');
  assert.equal(map[BOT].afterMessageId, 'u2');

  // Task steer events must not touch bot liveTurn.
  const untouched = applyTurnSteeredEvent(map, BOT, {
    botId: BOT,
    taskId: 'tsk_1',
    messageId: 'u9',
    turnId: 's1:2:9999:s9',
  });
  assert.equal(untouched, map);
});

test('mergeChunkByOffset and applyTurnChunkState merge UTF-16 offsets idempotently across CJK and emoji boundaries', () => {
  // Exact duplicate replay is a no-op
  let state = applyTurnChunkState(undefined, {
    turnId: 't-off-1',
    sessionId: 's1',
    turn: 1,
    chunk: '你好',
    textOffset: 0,
    segmentSeq: 1,
    interimKind: 'prose',
    interimOffset: 0,
    startedAt: 1000,
  });
  assert.equal(state?.text, '你好');
  assert.equal(state?.textOffset, 2);
  assert.equal(state?.interimText, '你好');
  assert.equal(state?.interimOffset, 2);

  const dup = applyTurnChunkState(state, {
    turnId: 't-off-1',
    sessionId: 's1',
    turn: 1,
    chunk: '你好',
    textOffset: 0,
    segmentSeq: 1,
    interimKind: 'prose',
    interimOffset: 0,
  });
  assert.equal(dup, state);

  // Partial overlap after bootstrap snapshot containing 2-code-unit emoji '😀'
  // '你好😀' has UTF-16 length 4 ('你':1, '好':1, '😀':2).
  let map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-off-2',
    sessionId: 's1',
    turn: 2,
    startedAt: 2000,
    text: '你好😀',
    textOffset: 4,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: '你好😀',
    interimOffset: 4,
  });
  // Replay chunk starting at offset 2: '😀世界🚀' (UTF-16 len = 2 + 2 + 2 = 6)
  map = applyTurnChunkEvent(map, BOT, {
    turnId: 't-off-2',
    sessionId: 's1',
    turn: 2,
    chunk: '😀世界🚀',
    textOffset: 2,
    segmentSeq: 1,
    interimKind: 'prose',
    interimOffset: 2,
  });
  assert.equal(map[BOT].text, '你好😀世界🚀');
  assert.equal(map[BOT].textOffset, 8);
  assert.equal(map[BOT].interimText, '你好😀世界🚀');
  assert.equal(map[BOT].interimOffset, 8);

  // Replaying the same overlapping chunk again is completely ignored
  const afterDup = applyTurnChunkEvent(map, BOT, {
    turnId: 't-off-2',
    sessionId: 's1',
    turn: 2,
    chunk: '😀世界🚀',
    textOffset: 2,
    segmentSeq: 1,
    interimKind: 'prose',
    interimOffset: 2,
  });
  assert.equal(afterDup, map);

  // Multi-segment turn: textOffset is cumulative, interimOffset resets per segmentSeq
  let segMap = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-off-3',
    sessionId: 's1',
    turn: 3,
    startedAt: 3000,
    text: 'First.\nSecond ',
    textOffset: 14,
    segmentSeq: 2,
    interimKind: 'prose',
    interimText: 'Second ',
    interimOffset: 7,
    segments: [{ seq: 1, kind: 'prose', text: 'First.', createdAt: 3001, order: 1 }],
  });
  segMap = applyTurnChunkEvent(segMap, BOT, {
    turnId: 't-off-3',
    sessionId: 's1',
    turn: 3,
    chunk: 'cond part!',
    textOffset: 9,
    segmentSeq: 2,
    interimKind: 'prose',
    interimOffset: 2,
  });
  assert.equal(segMap[BOT].text, 'First.\nSecond part!');
  assert.equal(segMap[BOT].textOffset, 19);
  assert.equal(segMap[BOT].interimText, 'Second part!');
  assert.equal(segMap[BOT].interimOffset, 12);

  // Legacy server without offsets still appends normally
  const legacy = mergeChunkByOffset('Hello ', undefined, 'world', undefined);
  assert.equal(legacy.text, 'Hello world');
  assert.equal(legacy.offset, undefined);
});

test('applyTurnChunkBatch deduplicates overlapping/duplicate offset chunks within the same batch and preserves contiguous coalescing', () => {
  const initial = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-batch-off',
    sessionId: 's1',
    turn: 1,
    startedAt: 1000,
    text: 'Hello ',
    textOffset: 6,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: 'Hello ',
    interimOffset: 6,
  });
  const afterBatch = applyTurnChunkBatch(initial, BOT, [
    // Duplicate replay
    { turnId: 't-batch-off', chunk: 'Hello ', textOffset: 0, segmentSeq: 1, interimKind: 'prose', interimOffset: 0 },
    // Partial overlap
    { turnId: 't-batch-off', chunk: 'lo wo', textOffset: 3, segmentSeq: 1, interimKind: 'prose', interimOffset: 3 },
    // Contiguous chunks that can safely coalesce
    { turnId: 't-batch-off', chunk: 'rl', textOffset: 8, segmentSeq: 1, interimKind: 'prose', interimOffset: 8 },
    { turnId: 't-batch-off', chunk: 'd!', textOffset: 10, segmentSeq: 1, interimKind: 'prose', interimOffset: 10 },
  ]);
  assert.equal(afterBatch[BOT].text, 'Hello world!');
  assert.equal(afterBatch[BOT].textOffset, 12);
  assert.equal(afterBatch[BOT].interimText, 'Hello world!');
  assert.equal(afterBatch[BOT].interimOffset, 12);
});

test('sliding-window >64KB textOffset deduplicates replays and prevents stale status regressions', () => {
  const tail = 'X'.repeat(MAX_LIVE_TEXT_CHARS);
  let map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 't-big-off',
    sessionId: 's1',
    turn: 1,
    startedAt: 1000,
    text: tail,
    textOffset: 70000,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: tail,
    interimOffset: 70000,
  });
  // Replay ending at 70000 is ignored
  const replay = applyTurnChunkEvent(map, BOT, {
    turnId: 't-big-off',
    chunk: 'XXX',
    textOffset: 69997,
    segmentSeq: 1,
    interimKind: 'prose',
    interimOffset: 69997,
  });
  assert.equal(replay, map);
  // New chunk at 70000 advances offset to 70004
  map = applyTurnChunkEvent(map, BOT, {
    turnId: 't-big-off',
    chunk: 'NEW!',
    textOffset: 70000,
    segmentSeq: 1,
    interimKind: 'prose',
    interimOffset: 70000,
  });
  assert.equal(map[BOT].text.endsWith('NEW!'), true);
  assert.equal(map[BOT].textOffset, 70004);
  // Older status snapshot with textOffset 70000 must not overwrite newer 70004 tail
  const staleStatus = mergeLiveTurnFromStatus(map, BOT, {
    turnId: 't-big-off',
    sessionId: 's1',
    turn: 1,
    text: tail,
    textOffset: 70000,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: tail,
    interimOffset: 70000,
  });
  assert.equal(staleStatus[BOT].text.endsWith('NEW!'), true);
  assert.equal(staleStatus[BOT].textOffset, 70004);
});

test('cross-turn isolation: busy without liveTurn clears old buffer and anchor/turn change resets prose and timer', () => {
  let map = mergeLiveTurnFromStatus({}, BOT, {
    turnId: 's1:1:1000',
    sessionId: 's1',
    turn: 1,
    startedAt: 1000,
    afterMessageId: 'u1',
    text: 'Turn 1 prose',
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: 'Turn 1 prose',
  });

  // hydrateLiveTurnsFromBots with busy=true and liveTurn omitted must clear stale previous turn
  const hydrated = hydrateLiveTurnsFromBots(map, [{ id: BOT, busy: true, compacting: false, liveTurn: undefined }]);
  assert.equal(hydrated[BOT], undefined);

  // tool_use with different afterMessageId (even if turnId omitted) must reset text and timer
  const afterTool = applyToolUseEvent(
    map,
    BOT,
    {
      botId: BOT,
      tool: 'task_spawn',
      afterMessageId: 'u2',
      startedAt: 9000,
    },
    9000,
  );
  assert.equal(afterTool[BOT].afterMessageId, 'u2');
  assert.equal(afterTool[BOT].text, '');
  assert.equal(afterTool[BOT].interimText, '');
  assert.equal(afterTool[BOT].startedAt, 9000);
  assert.equal(afterTool[BOT].lastTool, 'task_spawn');

  // turn_steered changing afterMessageId u1 -> u2 even with matching/empty turnId must clear pre-steer prose and timer
  const afterSteer = applyTurnSteeredEvent(
    map,
    BOT,
    {
      botId: BOT,
      messageId: 'u2',
      sessionId: 's1',
      turn: 1,
      turnId: 's1:1:1000',
      afterMessageId: 'u2',
      startedAt: 15000,
    },
    15000,
  );
  assert.equal(afterSteer[BOT].afterMessageId, 'u2');
  assert.equal(afterSteer[BOT].text, '');
  assert.equal(afterSteer[BOT].interimText, '');
  assert.equal(afterSteer[BOT].startedAt, 15000);
});
