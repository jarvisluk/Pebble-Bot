import test from 'node:test';
import assert from 'node:assert/strict';
import { findLiveTurnInsertIndex, findSubBotLiveInsertIndex, orderMessagesForDisplay } from './chatTimeline.ts';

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

test('findLiveTurnInsertIndex anchors active live turn above trailing queued user messages', () => {
  const singleQueued = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'first', createdAt: '' } },
    { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(singleQueued, 's1', 3, 1), 1);
  assert.equal(findLiveTurnInsertIndex(singleQueued, 's1', 3, 0), 2);

  const outboundThenTwoQueued = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'first', createdAt: '' } },
    { kind: 'msg', msg: { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'interim', createdAt: '' } },
    { kind: 'msg', msg: { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 3, text: '', createdAt: '' } },
    { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued 1', createdAt: '' } },
    { kind: 'msg', msg: { id: 'u3', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued 2', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(outboundThenTwoQueued, 's1', 3, 2), 1);

  const interleavedOutbound = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'first', createdAt: '' } },
    { kind: 'msg', msg: { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'msg 1', createdAt: '' } },
    { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '' } },
    { kind: 'msg', msg: { id: 'a2', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'msg 2', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(interleavedOutbound, 's1', 3, 1), 1);

  const higherTurnQueued = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'first', createdAt: '' } },
    { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 4, text: 'next turn', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(higherTurnQueued, 's1', 3, 1), 1);
  assert.equal(findLiveTurnInsertIndex(higherTurnQueued, 's1', 3, 0), 1);
});

test('findLiveTurnInsertIndex never jumps above Turn N prompt when queued job is non-user or crosses error/session', () => {
  const nonUserQueued = [
    { kind: 'msg', msg: { id: 'u0', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: 'prev', createdAt: '' } },
    { kind: 'msg', msg: { id: 'a0', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 2, text: 'done', createdAt: '' } },
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'active', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(nonUserQueued, 's1', 3, 1), 3);

  const afterFailedAttempt = [
    { kind: 'msg', msg: { id: 'u_fail', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'failed', createdAt: '2026-12-12T09:01:00.000Z' } },
    { kind: 'msg', msg: { id: 'err1', botId: 'b1', role: 'system', from: 'error', sessionId: 's1', turn: 3, text: 'err', createdAt: '2026-12-12T09:02:00.000Z' } },
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'retry', createdAt: '2026-12-12T10:00:00.000Z' } },
  ];
  const liveStartMs = Date.parse('2026-12-12T10:00:00.500Z');
  assert.equal(findLiveTurnInsertIndex(afterFailedAttempt, 's1', 3, 0, liveStartMs), 3);
  assert.equal(findLiveTurnInsertIndex(afterFailedAttempt, 's1', 3, 1, liveStartMs), 3);
  assert.equal(
    findLiveTurnInsertIndex(
      [
        ...afterFailedAttempt,
        { kind: 'msg', msg: { id: 'uq1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '2026-12-12T10:00:03.000Z' } },
      ],
      's1',
      3,
      1,
      liveStartMs
    ),
    3
  );

  const sseRace = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'active', createdAt: '2026-12-12T10:00:00.000Z' } },
    { kind: 'msg', msg: { id: 'uq1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '2026-12-12T10:00:02.000Z' } },
  ];
  assert.equal(findLiveTurnInsertIndex(sseRace, 's1', 3, 0, liveStartMs), 1);

  const routinePlusQueued = [
    { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: 'prev', createdAt: '2026-12-12T09:55:00.000Z' } },
    { kind: 'msg', msg: { id: 'a2', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 2, text: 'done', createdAt: '2026-12-12T09:56:00.000Z' } },
    { kind: 'msg', msg: { id: 'uq1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '2026-12-12T10:00:03.000Z' } },
  ];
  assert.equal(findLiveTurnInsertIndex(routinePlusQueued, 's1', 3, 1, liveStartMs), 2);

  const differentSessionTail = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 's1', createdAt: '' } },
    { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's2', turn: 1, text: 's2', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(differentSessionTail, 's1', 3, 1), 2);
});

test('orderMessagesForDisplay and findLiveTurnInsertIndex keep role=card standalone like stage', () => {
  const msgs = [
    { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'go', createdAt: '' },
    { id: 'c1', botId: 'b1', role: 'card', sessionId: 's1', turn: 1, text: 'Pick model', createdAt: '' },
    { id: 'r1', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: '', createdAt: '' },
  ];
  assert.deepEqual(
    orderMessagesForDisplay(msgs).map((m) => m.id),
    ['u1', 'r1', 'c1']
  );

  const entries = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: '', createdAt: '' } },
    { kind: 'msg', msg: { id: 'c1', botId: 'b1', role: 'card', sessionId: 's1', turn: 2, text: 'Pick model', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(entries, 's1', 2), 1);
});

test('orderMessagesForDisplay floats agent_reply above queued user messages and same-turn collab without crossing barriers or turn=0', () => {
  const interleaved = [
    { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'first', createdAt: '' },
    { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'interim', createdAt: '' },
    { id: 'uq', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '' },
    { id: 'a2', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'final', createdAt: '' },
    { id: 'r1', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 3, text: '', createdAt: '' },
  ];
  assert.deepEqual(
    orderMessagesForDisplay(interleaved).map((m) => m.id),
    ['u1', 'r1', 'a1', 'uq', 'a2']
  );

  const afterInterrupted = [
    { id: 'u_fail', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'failed', createdAt: '' },
    { id: 'a_fail', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'partial', createdAt: '' },
    { id: 'err', botId: 'b1', role: 'system', from: 'error', sessionId: 's1', turn: 3, text: 'interrupted', createdAt: '' },
    { id: 'u_retry', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'retry', createdAt: '' },
    { id: 'a_retry', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'done', createdAt: '' },
    { id: 'r_retry', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 3, text: '', createdAt: '' },
  ];
  assert.deepEqual(
    orderMessagesForDisplay(afterInterrupted).map((m) => m.id),
    ['u_fail', 'a_fail', 'err', 'u_retry', 'r_retry', 'a_retry']
  );

  const turnZero = [
    { id: 'a0', botId: 'b1', role: 'assistant', sessionId: '', turn: 0, text: 'old', createdAt: '' },
    { id: 'r0', botId: 'b1', role: 'agent_reply', sessionId: '', turn: 0, text: 'unnumbered', createdAt: '' },
  ];
  assert.deepEqual(
    orderMessagesForDisplay(turnZero).map((m) => m.id),
    ['a0', 'r0']
  );
});

test('findLiveTurnInsertIndex handles same-turn collab and fallback without turn, and findSubBotLiveInsertIndex anchors above queued follow-ups', () => {
  const withCollab = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'go', createdAt: '' } },
    { kind: 'collab', items: [{ id: 'c1', botId: 'b1', role: 'bot_out', sessionId: 's1', turn: 3, text: 'ask', createdAt: '' }] },
    { kind: 'msg', msg: { id: 'uq1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(withCollab, 's1', 3, 1), 1);

  const noTurnQueued = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 0, text: 'first', createdAt: '' } },
    { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 0, text: 'queued', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(noTurnQueued, 's1', 0, 1), 1);

  assert.equal(findSubBotLiveInsertIndex([{ kind: 'user' }]), 1);
  assert.equal(findSubBotLiveInsertIndex([{ kind: 'user' }, { kind: 'steps' }, { kind: 'user' }]), 2);
  assert.equal(findSubBotLiveInsertIndex([{ kind: 'user' }, { kind: 'assistant' }, { kind: 'user' }]), 3);
  assert.equal(findSubBotLiveInsertIndex([{ kind: 'user' }, { kind: 'error' }, { kind: 'user' }]), 3);
});
