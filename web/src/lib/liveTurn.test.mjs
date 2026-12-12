import assert from 'node:assert/strict';
import test from 'node:test';
import {
  applyToolUseEvent,
  applyTurnChunkEvent,
  applyTurnPlanEvent,
  clearLiveTurn,
  hydrateLiveTurnsFromBots,
  mergeLiveTurnFromStatus,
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
      liveTurn: { turnId: 'tb1', startedAt: 100, steps: [{ seq: 1, kind: 'tool', tool: 'read', createdAt: 101 }], toolCount: 1 },
    },
    {
      id: 'busy2',
      busy: true,
      liveTurn: { turnId: 'tb2', startedAt: 200, steps: [{ seq: 1, kind: 'tool', tool: 'bash', createdAt: 205 }], text: 'working' },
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
    startedAt: 100,
  });
  assert.equal(map[BOT].segmentSeq, 1);
  assert.equal(map[BOT].interimKind, 'thought');
  assert.equal(map[BOT].interimText, 'Checking catalog entries.');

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
    segments: [{ seq: 1, kind: 'thought', text: 'Checking catalog entries.', createdAt: 105 }],
  });
  assert.equal(map[BOT].segmentSeq, 2);
  assert.equal(map[BOT].interimKind, 'prose');
  assert.equal(map[BOT].interimText, 'Missing module registration found.');
  assert.equal(map[BOT].segments.length, 1);
  assert.equal(map[BOT].segments[0].kind, 'thought');
});
