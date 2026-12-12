import test from 'node:test';
import assert from 'node:assert/strict';
import { findLiveTurnInsertIndex, orderMessagesForDisplay } from './chatTimeline.ts';

test('orderMessagesForDisplay places same-turn agent_reply above assistant and stage bubbles', () => {
  const msgs = [
    { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: '', createdAt: '' },
    { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 1, text: '', createdAt: '' },
    { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 1, text: '', createdAt: '' },
    { id: 'r1', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: '', createdAt: '' },
    { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: '', createdAt: '' },
    { id: 'r2', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 2, text: '', createdAt: '' },
    { id: 'a2', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 2, text: '', createdAt: '' },
  ];
  assert.deepEqual(
    orderMessagesForDisplay(msgs).map((m) => m.id),
    ['u1', 'r1', 'a1', 'st1', 'u2', 'r2', 'a2']
  );
});

test('orderMessagesForDisplay does not cross different turns or sessions', () => {
  const msgs = [
    { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 1, text: '', createdAt: '' },
    { id: 'r2', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 2, text: '', createdAt: '' },
    { id: 'a3', botId: 'b1', role: 'assistant', sessionId: 's2', turn: 2, text: '', createdAt: '' },
    { id: 'r3', botId: 'b1', role: 'agent_reply', sessionId: 's2', turn: 2, text: '', createdAt: '' },
  ];
  assert.deepEqual(
    orderMessagesForDisplay(msgs).map((m) => m.id),
    ['a1', 'r2', 'r3', 'a3']
  );
});

test('findLiveTurnInsertIndex places active live turn before same-turn outbound bubbles', () => {
  const entries = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: '', createdAt: '' } },
    { kind: 'msg', msg: { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: '', createdAt: '' } },
    { kind: 'msg', msg: { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 3, text: '', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(entries, 's1', 3), 1);
  assert.equal(findLiveTurnInsertIndex(entries, 's1', 4), 3);
});
