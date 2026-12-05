import assert from 'node:assert/strict';
import test from 'node:test';
import {
  applyToolUseEvent,
  applyTurnChunkEvent,
  clearLiveTurn,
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
  // clearing again is a no-op (same reference)
  const again = mergeLiveTurnFromStatus(map, BOT, undefined);
  assert.equal(again, map);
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

test('applyTurnChunkEvent appends text and starts a turn when missing', () => {
  let map = {};
  map = applyTurnChunkEvent(map, BOT, { turnId: 't1', chunk: 'Hello ', startedAt: 100 });
  map = applyTurnChunkEvent(map, BOT, { turnId: 't1', chunk: 'world' });
  assert.equal(map[BOT].text, 'Hello world');
  assert.equal(map[BOT].startedAt, 100);
  map = applyTurnChunkEvent(map, BOT, { turnId: 't2', chunk: 'next' });
  assert.equal(map[BOT].turnId, 't2');
  assert.equal(map[BOT].text, 'next');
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
