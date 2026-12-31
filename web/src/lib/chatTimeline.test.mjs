import { readFileSync } from 'node:fs'; import test from 'node:test'; import assert from 'node:assert/strict'; import { buildCollabTimeline, computeUserMessageStatuses, computeUserMessageStatusesFromEntries, computeVisibleUserStatusFlags, effectiveUserQueuedCount, filterUnpersistedQueuedItems, filterUserQueuedItems, findLiveTurnInsertIndex, findSubBotLiveInsertIndex, findTimelineOverlayInsertIndex, groupTimelineOverlays, isQueuedItemInHandoff, isUserQueuedItem, orderMessagesForDisplay, resolveCollabGroupStatus, resolveCollabParticipants, resolveUserMessageStatusGroupKey, shouldDisplayAgentReply, shouldDisplayAgentReplyEntry, stripBotPrefix, stripCollabWrapper, summarizeCollabGroup } from './chatTimeline.ts'; test('orderMessagesForDisplay places same-turn agent_reply above assistant bubbles without crossing stage boundaries', () => { const msgs = [{ id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: '', createdAt: '' }, { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 1, text: '', createdAt: '' }, { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 1, text: '', createdAt: '' }, { id: 'r1', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: '', createdAt: '' }, { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: '', createdAt: '' }, { id: 'r2', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 2, text: '', createdAt: '' }, { id: 'a2', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 2, text: '', createdAt: '' }]; assert.deepEqual(orderMessagesForDisplay(msgs).map((m) => m.id), ['u1', 'a1', 'st1', 'r1', 'u2', 'r2', 'a2']); const afterStage = [{ id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: '', createdAt: '' }, { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 1, text: '', createdAt: '' }, { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 1, text: '', createdAt: '' }, { id: 'r1', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: '', createdAt: '' }]; assert.deepEqual(orderMessagesForDisplay(afterStage).map((m) => m.id), ['u1', 'st1', 'r1', 'a1']); });
test('orderMessagesForDisplay does not cross different turns or sessions', () => { const msgs = [{ id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 1, text: '', createdAt: '' }, { id: 'r2', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 2, text: '', createdAt: '' }, { id: 'a3', botId: 'b1', role: 'assistant', sessionId: 's2', turn: 2, text: '', createdAt: '' }, { id: 'r3', botId: 'b1', role: 'agent_reply', sessionId: 's2', turn: 2, text: '', createdAt: '' }]; assert.deepEqual(orderMessagesForDisplay(msgs).map((m) => m.id), ['a1', 'r2', 'r3', 'a3']); }); test('findLiveTurnInsertIndex places active live turn before same-turn outbound bubbles', () => { const entries = [{ kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: '', createdAt: '' } }, { kind: 'msg', msg: { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: '', createdAt: '' } }, { kind: 'msg', msg: { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 3, text: '', createdAt: '' } }]; assert.equal(findLiveTurnInsertIndex(entries, 's1', 3), 1); assert.equal(findLiveTurnInsertIndex(entries, 's1', 4), 3); });
test('findLiveTurnInsertIndex anchors active live turn above trailing queued user messages', () => {
  const singleQueued = [{ kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'first', createdAt: '' } }, { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '' } }]; assert.equal(findLiveTurnInsertIndex(singleQueued, 's1', 3, 1), 1); assert.equal(findLiveTurnInsertIndex(singleQueued, 's1', 3, 0), 2); const outboundThenTwoQueued = [{ kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'first', createdAt: '' } }, { kind: 'msg', msg: { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'interim', createdAt: '' } }, { kind: 'msg', msg: { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 3, text: '', createdAt: '' } }, { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued 1', createdAt: '' } }, { kind: 'msg', msg: { id: 'u3', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued 2', createdAt: '' } }]; assert.equal(findLiveTurnInsertIndex(outboundThenTwoQueued, 's1', 3, 2), 1); const interleavedOutbound = [{ kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'first', createdAt: '' } }, { kind: 'msg', msg: { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'msg 1', createdAt: '' } }, { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '' } }, { kind: 'msg', msg: { id: 'a2', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'msg 2', createdAt: '' } }];
  assert.equal(findLiveTurnInsertIndex(interleavedOutbound, 's1', 3, 1), 1); const higherTurnQueued = [{ kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'first', createdAt: '' } }, { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 4, text: 'next turn', createdAt: '' } }]; assert.equal(findLiveTurnInsertIndex(higherTurnQueued, 's1', 3, 1), 1); assert.equal(findLiveTurnInsertIndex(higherTurnQueued, 's1', 3, 0), 1);
});
test('findLiveTurnInsertIndex never jumps above Turn N prompt when queued job is non-user or crosses error/session', () => {
  const nonUserQueued = [{ kind: 'msg', msg: { id: 'u0', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: 'prev', createdAt: '' } }, { kind: 'msg', msg: { id: 'a0', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 2, text: 'done', createdAt: '' } }, { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'active', createdAt: '' } }]; assert.equal(findLiveTurnInsertIndex(nonUserQueued, 's1', 3, 1), 3); const afterFailedAttempt = [{ kind: 'msg', msg: { id: 'u_fail', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'failed', createdAt: '2026-12-12T09:01:00.000Z' } }, { kind: 'msg', msg: { id: 'err1', botId: 'b1', role: 'system', from: 'error', sessionId: 's1', turn: 3, text: 'err', createdAt: '2026-12-12T09:02:00.000Z' } }, { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'retry', createdAt: '2026-12-12T10:00:00.000Z' } }]; const liveStartMs = Date.parse('2026-12-12T10:00:00.500Z'); assert.equal(findLiveTurnInsertIndex(afterFailedAttempt, 's1', 3, 0, liveStartMs), 3); assert.equal(findLiveTurnInsertIndex(afterFailedAttempt, 's1', 3, 1, liveStartMs), 3); assert.equal(findLiveTurnInsertIndex([...afterFailedAttempt, { kind: 'msg', msg: { id: 'uq1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '2026-12-12T10:00:03.000Z' } }], 's1', 3, 1, liveStartMs), 3); const sseRace = [{ kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'active', createdAt: '2026-12-12T10:00:00.000Z' } }, { kind: 'msg', msg: { id: 'uq1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '2026-12-12T10:00:02.000Z' } }]; assert.equal(findLiveTurnInsertIndex(sseRace, 's1', 3, 0, liveStartMs), 1);
  const routinePlusQueued = [{ kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: 'prev', createdAt: '2026-12-12T09:55:00.000Z' } }, { kind: 'msg', msg: { id: 'a2', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 2, text: 'done', createdAt: '2026-12-12T09:56:00.000Z' } }, { kind: 'msg', msg: { id: 'uq1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '2026-12-12T10:00:03.000Z' } }]; assert.equal(findLiveTurnInsertIndex(routinePlusQueued, 's1', 3, 1, liveStartMs), 2); const differentSessionTail = [{ kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 's1', createdAt: '' } }, { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's2', turn: 1, text: 's2', createdAt: '' } }]; assert.equal(findLiveTurnInsertIndex(differentSessionTail, 's1', 3, 1), 2);
});
test('orderMessagesForDisplay keeps agent_reply below card boundary and findLiveTurnInsertIndex handles legacy card without afterMessageId', () => { const msgs = [{ id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'go', createdAt: '' }, { id: 'c1', botId: 'b1', role: 'card', sessionId: 's1', turn: 1, text: 'Pick model', createdAt: '' }, { id: 'r1', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: '', createdAt: '' }]; assert.deepEqual(orderMessagesForDisplay(msgs).map((m) => m.id), ['u1', 'c1', 'r1']); const entries = [{ kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: '', createdAt: '' } }, { kind: 'msg', msg: { id: 'c1', botId: 'b1', role: 'card', sessionId: 's1', turn: 2, text: 'Pick model', createdAt: '' } }]; assert.equal(findLiveTurnInsertIndex(entries, 's1', 2), 1); assert.equal(findLiveTurnInsertIndex(entries, 's1', 2, 0, 0, 'c1'), 2); });
test('orderMessagesForDisplay floats agent_reply above queued user messages and same-turn collab without crossing barriers or turn=0', () => {
  const interleaved = [{ id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'first', createdAt: '' }, { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'interim', createdAt: '' }, { id: 'uq', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '' }, { id: 'a2', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'final', createdAt: '' }, { id: 'r1', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 3, text: '', createdAt: '' }]; assert.deepEqual(orderMessagesForDisplay(interleaved).map((m) => m.id), ['u1', 'r1', 'a1', 'uq', 'a2']); const afterInterrupted = [{ id: 'u_fail', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'failed', createdAt: '' }, { id: 'a_fail', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'partial', createdAt: '' }, { id: 'err', botId: 'b1', role: 'system', from: 'error', sessionId: 's1', turn: 3, text: 'interrupted', createdAt: '' }, { id: 'u_retry', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'retry', createdAt: '' }, { id: 'a_retry', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 3, text: 'done', createdAt: '' }, { id: 'r_retry', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 3, text: '', createdAt: '' }]; assert.deepEqual(orderMessagesForDisplay(afterInterrupted).map((m) => m.id), ['u_fail', 'a_fail', 'err', 'u_retry', 'r_retry', 'a_retry']); const turnZero = [{ id: 'a0', botId: 'b1', role: 'assistant', sessionId: '', turn: 0, text: 'old', createdAt: '' }, { id: 'r0', botId: 'b1', role: 'agent_reply', sessionId: '', turn: 0, text: 'unnumbered', createdAt: '' }]; assert.deepEqual(orderMessagesForDisplay(turnZero).map((m) => m.id), ['a0', 'r0']);
});
test('findLiveTurnInsertIndex handles same-turn collab and fallback without turn, and findSubBotLiveInsertIndex anchors above queued follow-ups', () => {
  const withCollab = [{ kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'go', createdAt: '' } }, { kind: 'collab', items: [{ id: 'c1', botId: 'b1', role: 'bot_out', sessionId: 's1', turn: 3, text: 'ask', createdAt: '' }] }, { kind: 'msg', msg: { id: 'uq1', botId: 'b1', role: 'user', sessionId: 's1', turn: 3, text: 'queued', createdAt: '' } }]; assert.equal(findLiveTurnInsertIndex(withCollab, 's1', 3, 1), 1); const noTurnQueued = [{ kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 0, text: 'first', createdAt: '' } }, { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 0, text: 'queued', createdAt: '' } }]; assert.equal(findLiveTurnInsertIndex(noTurnQueued, 's1', 0, 1), 1); assert.equal(findSubBotLiveInsertIndex([{ kind: 'user' }]), 1); assert.equal(findSubBotLiveInsertIndex([{ kind: 'user' }, { kind: 'steps' }, { kind: 'user' }]), 2); assert.equal(findSubBotLiveInsertIndex([{ kind: 'user' }, { kind: 'assistant' }, { kind: 'user' }]), 3); assert.equal(findSubBotLiveInsertIndex([{ kind: 'user' }, { kind: 'error' }, { kind: 'user' }]), 3);
});
test('orderMessagesForDisplay keeps pre-steer and post-steer agent_reply on their own sides of a steered user message', () => {
  const msgs = [
    { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'first', createdAt: '' },
    { id: 'r_pre', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 5, text: 'pre trace', tools: ['shell ×5'], createdAt: '' },
    { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'cache hit', steered: true, createdAt: '' },
    { id: 'a_post', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 5, text: 'done', createdAt: '' },
    { id: 'uq', botId: 'b1', role: 'user', sessionId: 's1', turn: 6, text: 'queued next', createdAt: '' },
    { id: 'r_post', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 5, text: 'post trace', tools: ['read_file'], createdAt: '' },
  ];
  assert.deepEqual(orderMessagesForDisplay(msgs).map((m) => m.id), ['u1', 'r_pre', 'u2', 'r_post', 'a_post', 'uq']);
});
test('mid-turn steer displays pre-steer tool history between user 1 and steered user 2 while keeping live turn at bottom', () => {
  const mid = [
    { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'first', createdAt: '2026-12-12T10:00:00.000Z' },
    { id: 'r_pre', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 5, text: 'Inspecting cache metrics', tools: ['read_file', 'shell'], createdAt: '2026-12-12T10:00:05.000Z' },
    { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'switch approach', steered: true, createdAt: '2026-12-12T10:00:06.000Z' },
  ];
  const orderedMid = orderMessagesForDisplay(mid);
  assert.deepEqual(orderedMid.map((m) => m.id), ['u1', 'r_pre', 'u2']);
  assert.equal(shouldDisplayAgentReply(orderedMid, 1), true);
  const midEntries = orderedMid.map((msg) => ({ kind: 'msg', msg }));
  assert.equal(shouldDisplayAgentReplyEntry(midEntries, 1), true);
  assert.equal(findLiveTurnInsertIndex(midEntries, 's1', 5, 0, Date.parse('2026-12-12T10:00:06.500Z')), 3);

  const completed = [
    ...orderedMid,
    { id: 'a_final', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 5, text: 'final reply', createdAt: '2026-12-12T10:00:15.000Z' },
  ];
  assert.equal(shouldDisplayAgentReply(completed, 1), true);

  const multiSteer = [
    ...orderedMid,
    { id: 'r_pre2', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 5, text: '', tools: ['grep'], createdAt: '2026-12-12T10:00:10.000Z' },
    { id: 'u3', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'one more thing', steered: true, createdAt: '2026-12-12T10:00:11.000Z' },
  ];
  assert.equal(shouldDisplayAgentReply(multiSteer, 1), true);
  assert.equal(shouldDisplayAgentReply(multiSteer, 3), true);
  const multiEntries = multiSteer.map((msg) => ({ kind: 'msg', msg }));
  assert.equal(findLiveTurnInsertIndex(multiEntries, 's1', 5, 0, Date.parse('2026-12-12T10:00:11.500Z')), 5);

  const legacyShadowed = [
    { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'first', createdAt: '' },
    { id: 'r_legacy', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 5, text: 'trace', tools: ['shell'], createdAt: '' },
    { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 5, text: 'answer', createdAt: '' },
  ];
  assert.equal(shouldDisplayAgentReply(legacyShadowed, 1), false);

  const emptyCheckpoint = [
    { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'first', createdAt: '' },
    { id: 'r_empty', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 5, text: '   ', tools: [], createdAt: '' },
    { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'steer', steered: true, createdAt: '' },
  ];
  assert.equal(shouldDisplayAgentReply(emptyCheckpoint, 1), false);
});

test('findLiveTurnInsertIndex stops at same-turn assistant and stage messages created at or before live start', () => {
  const sendMsgTime = '2026-12-21T10:00:05.000Z';
  const taskCardTime = '2026-12-21T10:00:08.000Z';
  const afterSendLiveStart = Date.parse('2026-12-21T10:00:05.050Z');
  const afterTaskLiveStart = Date.parse('2026-12-21T10:00:08.000Z');

  // Tool call -> streamed/sent assistant message -> new live segment stays below assistant message.
  const withAssistant = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'go', createdAt: '2026-12-21T10:00:00.000Z' } },
    { kind: 'msg', msg: { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 5, text: 'progress', createdAt: sendMsgTime } },
  ];
  assert.equal(findLiveTurnInsertIndex(withAssistant, 's1', 5, 0, afterSendLiveStart), 2);

  // Subagent task stage card -> new live segment stays below stage card.
  const withTaskStage = [
    ...withAssistant,
    { kind: 'msg', msg: { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 5, text: 'Worker', createdAt: taskCardTime } },
  ];
  assert.equal(findLiveTurnInsertIndex(withTaskStage, 's1', 5, 0, afterTaskLiveStart), 3);

  // Earlier liveTurn before outbound bubble (msg.createdAt > liveStartedAtMs) still anchors above outbound bubble.
  const beforeSendLiveStart = Date.parse('2026-12-21T10:00:01.000Z');
  assert.equal(findLiveTurnInsertIndex(withAssistant, 's1', 5, 0, beforeSendLiveStart), 1);
});

test('buildLinearTimeline splits alternating tool bursts and prose/thought segments cleanly', async () => {
  const { buildLinearTimeline } = await import('./liveTurn.ts');
  const items = buildLinearTimeline({
    turnId: 's1:5:1000',
    sessionId: 's1',
    turn: 5,
    text: 'done',
    steps: [
      { seq: 1, kind: 'tool', tool: 'read_file', createdAt: 1001, order: 1 },
      { seq: 2, kind: 'tool', tool: 'grep', createdAt: 1002, order: 2 },
      { seq: 3, kind: 'tool', tool: 'edit_file', createdAt: 1004, order: 4 },
      { seq: 4, kind: 'tool', tool: 'bash', createdAt: 1006, order: 6 },
    ],
    lastTool: 'bash',
    toolCount: 4,
    startedAt: 1000,
    segmentSeq: 3,
    interimKind: 'prose',
    interimText: 'done',
    interimOrder: 7,
    segments: [
      { seq: 1, kind: 'prose', text: 'first message', createdAt: 1003, order: 3 },
      { seq: 2, kind: 'thought', text: 'planning patch', createdAt: 1005, order: 5 },
    ],
  });
  assert.deepEqual(
    items.map((it) => it.kind),
    ['tool_burst', 'prose', 'tool_burst', 'thought', 'tool_burst', 'prose']
  );
  assert.deepEqual(items[0].steps.map((s) => s.tool), ['read_file', 'grep']);
  assert.deepEqual(items[2].steps.map((s) => s.tool), ['edit_file']);
  assert.deepEqual(items[4].steps.map((s) => s.tool), ['bash']);
});
test('computeUserMessageStatuses classifies mutually exclusive durable statuses and skips all sendStatus != null', () => {
  // 1. Live turn marks active non-steered message processing, skips steered without botReadAt, and marks earlier replied messages replied
  const liveStatuses = computeUserMessageStatuses(
    [
      { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'first', createdAt: '' },
      { id: 'r1', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: '', durationMs: 6800, createdAt: '' },
      { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'second', createdAt: '' },
      { id: 'u3', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'steer unread', steered: true, createdAt: '' },
      { id: 'u4', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'steer read', steered: true, botReadAt: '2026-12-29T10:00:00Z', createdAt: '' },
    ],
    { botBusy: true, botCompacting: false, liveTurn: { sessionId: 's1', turn: 1, afterMessageId: 'u2' } }
  );
  assert.equal(liveStatuses.get('u1'), 'replied');
  assert.equal(liveStatuses.get('u2'), 'processing');
  assert.equal(liveStatuses.get('u3'), 'delivered');
  assert.equal(liveStatuses.get('u4'), 'processing');

  // 2. Later assistant, card, or stage in same session marks prior durable user messages replied
  const repliedByCard = computeUserMessageStatuses(
    [
      { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'first', createdAt: '' },
      { id: 'c1', botId: 'b1', role: 'card', sessionId: 's1', turn: 1, text: 'confirm', createdAt: '' },
      { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: 'second', createdAt: '' },
      { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 2, text: 'sub-bot', createdAt: '' },
    ],
    { botBusy: false }
  );
  assert.equal(repliedByCard.get('u1'), 'replied');
  assert.equal(repliedByCard.get('u2'), 'replied');

  // 3. When botBusy && !botCompacting && liveTurn == null, only latest unreplied non-steered is processing
  const noLiveTurnBusy = computeUserMessageStatuses(
    [
      { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'older unreplied', createdAt: '' },
      { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: 'latest unreplied', createdAt: '' },
    ],
    { botBusy: true, botCompacting: false, liveTurn: null }
  );
  assert.equal(noLiveTurnBusy.get('u1'), 'delivered');
  assert.equal(noLiveTurnBusy.get('u2'), 'processing');

  // 4. Compacting suppresses processing state -> delivered
  const compacting = computeUserMessageStatuses(
    [{ id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'waiting', createdAt: '' }],
    { botBusy: true, botCompacting: true, liveTurn: { sessionId: 's1', turn: 1 } }
  );
  assert.equal(compacting.get('u1'), 'delivered');

  // 4b. botReadAt without a later assistant reply must NEVER falsely show 'replied' when idle
  const readWithoutReply = computeUserMessageStatuses(
    [
      {
        id: 'u_read_only',
        botId: 'b1',
        role: 'user',
        sessionId: 's1',
        turn: 5,
        text: 'where is my reply',
        botReadAt: '2026-12-30T14:36:46Z',
        createdAt: '',
      },
    ],
    { botBusy: false, botCompacting: false, liveTurn: null }
  );
  assert.equal(readWithoutReply.get('u_read_only'), 'delivered');

  // 5. Explicitly skips ALL messages with sendStatus != null
  const outboxSkipped = computeUserMessageStatuses(
    [
      { id: 'm_send', botId: 'b1', role: 'user', text: 'a', sendStatus: 'sending', createdAt: '' },
      { id: 'm_fail', botId: 'b1', role: 'user', text: 'b', sendStatus: 'failed', createdAt: '' },
      { id: 'm_q', botId: 'b1', role: 'user', text: 'c', sendStatus: 'accepted_queued', createdAt: '' },
      { id: 'm_p', botId: 'b1', role: 'user', text: 'd', sendStatus: 'accepted_durable_pending', createdAt: '' },
      { id: 'a1', botId: 'b1', role: 'assistant', text: 'reply', createdAt: '' },
    ],
    { botBusy: true }
  );
  assert.equal(outboxSkipped.size, 0);
  const outboxEntriesSkipped = computeUserMessageStatusesFromEntries(
    [
      { kind: 'msg', msg: { id: 'm_send', botId: 'b1', role: 'user', text: 'a', sendStatus: 'sending', createdAt: '' } },
      { kind: 'msg', msg: { id: 'm_fail', botId: 'b1', role: 'user', text: 'b', sendStatus: 'failed', createdAt: '' } },
      { kind: 'msg', msg: { id: 'm_q', botId: 'b1', role: 'user', text: 'c', sendStatus: 'accepted_queued', createdAt: '' } },
      { kind: 'msg', msg: { id: 'm_p', botId: 'b1', role: 'user', text: 'd', sendStatus: 'accepted_durable_pending', createdAt: '' } },
      { kind: 'msg', msg: { id: 'a1', botId: 'b1', role: 'assistant', text: 'reply', createdAt: '' } },
    ],
    { botBusy: true }
  );
  assert.equal(outboxEntriesSkipped.size, 0);

  // 6. filterUnpersistedQueuedItems removes queued items already persisted in durable stream, ignores synthetic outbox rows
  const queued = [
    { id: 1, text: 'already durable', mode: 'queue', priority: 0, clientMsgId: 'c1' },
    { id: 2, text: 'only in outbox', mode: 'queue', priority: 0, clientMsgId: 'c2' },
    { id: 3, text: 'still queued', mode: 'queue', priority: 0, clientMsgId: 'c3' },
  ];
  const durableAndSynthetic = [
    { id: 'srv-1', role: 'user', clientMsgId: 'c1' },
    { id: 'local_c2', role: 'user', clientMsgId: 'c2', sendStatus: 'accepted_queued' },
  ];
  assert.deepEqual(
    filterUnpersistedQueuedItems(queued, durableAndSynthetic).map((q) => q.id),
    [2, 3],
  );

  // 7. isQueuedItemInHandoff detects client handoff, server dequeuing flag, handoff modes, and locked user items
  assert.equal(isQueuedItemInHandoff({ id: 10, mode: 'queue', kind: 'user', editable: true }), false);
  assert.equal(isQueuedItemInHandoff({ id: 10, mode: 'queue', kind: 'user', editable: true }, new Set([10])), true);
  assert.equal(isQueuedItemInHandoff({ id: 11, mode: 'queue', kind: 'user', editable: true, dequeuing: true }), true);
  assert.equal(isQueuedItemInHandoff({ id: 12, mode: 'dequeuing', kind: 'user', editable: true }), true);
  assert.equal(isQueuedItemInHandoff({ id: 13, mode: 'promoting', kind: 'user', editable: true }), true);
  assert.equal(isQueuedItemInHandoff({ id: 14, mode: 'queue', kind: 'user', editable: false }), true);
  // Non-user queued item with editable: false is NOT treated as user handoff
  assert.equal(isQueuedItemInHandoff({ id: 15, mode: 'queue', kind: 'task', editable: false }), false);
});

test('findTimelineOverlayInsertIndex and groupTimelineOverlays anchor live cards chronologically without jumping below newer messages', () => {
  const timeline = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'first', createdAt: '2026-12-24T11:20:00Z' } },
    { kind: 'msg', msg: { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 1, text: 'reply', createdAt: '2026-12-24T11:25:00Z' } },
    { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: 'new question', createdAt: '2026-12-24T11:28:00Z' } },
  ];
  assert.equal(findTimelineOverlayInsertIndex(timeline, '2026-12-24T11:19:00Z'), 0);
  assert.equal(findTimelineOverlayInsertIndex(timeline, '2026-12-24T11:26:00Z'), 2);
  assert.equal(findTimelineOverlayInsertIndex(timeline, '2026-12-24T11:29:00Z'), 3);
  assert.equal(findTimelineOverlayInsertIndex(timeline, undefined), 3);

  const renderEntries = timeline.map((_, idx) => ({ origIdx: idx }));
  const plan = groupTimelineOverlays(timeline, renderEntries, 0, [
    { key: 'task_old', createdAt: '2026-12-24T11:26:00Z', isBlockingPrompt: false, payload: 'task_old' },
    { key: 'apr_mid', createdAt: '2026-12-24T11:26:30Z', isBlockingPrompt: true, payload: 'apr_mid' },
    { key: 'q_new', createdAt: '2026-12-24T11:29:00Z', isBlockingPrompt: true, payload: 'q_new' },
  ]);
  assert.deepEqual(plan.byRenderIndex.get(2)?.map((it) => it.key), ['task_old', 'apr_mid']);
  assert.deepEqual(plan.trailing.map((it) => it.key), ['q_new']);

  // Windowed history: blocking prompts older than minVisibleRenderIdx clamp to window start; old tasks stay off-window.
  const windowed = groupTimelineOverlays(timeline, renderEntries, 1, [
    { key: 'task_very_old', createdAt: '2026-12-24T11:10:00Z', isBlockingPrompt: false, payload: 'task_very_old' },
    { key: 'sec_very_old', createdAt: '2026-12-24T11:11:00Z', isBlockingPrompt: true, payload: 'sec_very_old' },
  ]);
  assert.deepEqual(windowed.byRenderIndex.get(1)?.map((it) => it.key), ['sec_very_old']);
  assert.equal(windowed.trailing.length, 0);
});

test('filterUserQueuedItems and effectiveUserQueuedCount hide subtask/bot/system callbacks while keeping user messages', () => {
  const items = [
    { id: 1, text: 'User follow-up', kind: 'user', mode: 'queue', priority: 20, source: 'web' },
    { id: 2, text: 'Full subtask reply payload...', kind: 'bot', mode: 'queue', priority: 20, source: 'bot_reply:tsk_1', fromBotId: 'forge' },
    { id: 3, text: 'Task done payload', kind: 'task', mode: 'queue', priority: 20, source: 'task:tsk_2' },
    { id: 4, text: 'Legacy bot reply without kind', mode: 'queue', priority: 20, source: 'bot_reply:tsk_3' },
    { id: 5, text: 'Ripple callback', mode: 'queue', priority: 20, source: 'ripple:r_1' },
    { id: 6, text: 'Routine prompt', mode: 'queue', priority: 20, source: 'routine:rt_1' },
    { id: 7, text: 'System notice', mode: 'queue', priority: 20, source: 'system:notice' },
  ];
  assert.equal(isUserQueuedItem(items[0]), true);
  assert.equal(isUserQueuedItem(items[1]), false);
  assert.equal(isUserQueuedItem(items[3]), false);
  assert.deepEqual(filterUserQueuedItems(items).map((it) => it.id), [1]);
  assert.equal(effectiveUserQueuedCount(items, 7), 1);
  assert.equal(effectiveUserQueuedCount(items.slice(1), 6), 0);
  // Legacy count-only server fallback when items list is empty
  assert.equal(effectiveUserQueuedCount([], 2), 2);
});

test('findLiveTurnInsertIndex enforces hard afterMessageId boundary even with skewed timestamps or queued follow-ups', () => {
  const entries = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'go', createdAt: '2026-12-26T10:00:00.000Z' } },
    { kind: 'msg', msg: { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 5, text: 'Worker 1', createdAt: '2026-12-26T10:00:05.000Z' } },
    { kind: 'msg', msg: { id: 'st2', botId: 'b1', role: 'stage', sessionId: 's1', turn: 5, text: 'Worker 2', createdAt: '2026-12-26T10:00:06.500Z' } },
  ];
  // Even if liveStartedAtMs is older than st2 (clock skew or sub-ms rounding), afterMessageId='st2' stops hard after st2.
  assert.equal(findLiveTurnInsertIndex(entries, 's1', 5, 0, Date.parse('2026-12-26T10:00:01.000Z'), 'st2'), 3);

  // Queued user message after st2 still allows LiveTurnCard to sit between st2 and the queued user message, never above st2.
  const withQueued = [
    ...entries,
    { kind: 'msg', msg: { id: 'uq1', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'follow-up', createdAt: '2026-12-26T10:00:09.000Z' } },
  ];
  assert.equal(findLiveTurnInsertIndex(withQueued, 's1', 5, 1, Date.parse('2026-12-26T10:00:06.500Z'), 'st2'), 3);

  // Independent direct receipt (turn=0) as afterMessageId boundary followed by queued user message.
  const withReceiptAndQueued = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'go', createdAt: '2026-12-26T10:00:00.000Z' } },
    { kind: 'msg', msg: { id: 'rcpt1', botId: 'b1', role: 'assistant', from: 'task:w1', sessionId: 's1', turn: 0, text: 'done', createdAt: '2026-12-26T10:00:04.000Z' } },
    { kind: 'msg', msg: { id: 'uq1', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'next', createdAt: '' } },
  ];
  assert.equal(findLiveTurnInsertIndex(withReceiptAndQueued, 's1', 5, 1, 0, 'rcpt1'), 2);
});

test('groupTimelineOverlays uses stable secondary key sort when createdAt timestamps tie', () => {
  const timeline = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'hi', createdAt: '2026-12-26T10:00:00.000Z' } },
    { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 2, text: 'later', createdAt: '2026-12-26T10:05:00.000Z' } },
  ];
  const renderEntries = timeline.map((_, origIdx) => ({ origIdx }));
  const plan = groupTimelineOverlays(timeline, renderEntries, 0, [
    { key: 'live-task-z', createdAt: '2026-12-26T10:01:00.000Z', isBlockingPrompt: false, payload: 'z' },
    { key: 'live-task-a', createdAt: '2026-12-26T10:01:00.000Z', isBlockingPrompt: false, payload: 'a' },
    { key: 'live-task-m', createdAt: '2026-12-26T10:01:00.000Z', isBlockingPrompt: false, payload: 'm' },
  ]);
  assert.deepEqual(plan.byRenderIndex.get(1)?.map((it) => it.key), ['live-task-a', 'live-task-m', 'live-task-z']);
});

test('findLiveTurnInsertIndex deterministicAnchor disables 100ms clock heuristic and falls back to tail when afterMessageId slides out of window', () => {
  const entries = [
    { kind: 'msg', msg: { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'first', createdAt: '2026-12-27T10:00:00.000Z' } },
    { kind: 'msg', msg: { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 5, text: 'mid', createdAt: '2026-12-27T10:00:02.000Z' } },
    { kind: 'msg', msg: { id: 'u2', botId: 'b1', role: 'user', sessionId: 's1', turn: 5, text: 'second', createdAt: '2026-12-27T10:00:05.000Z' } },
  ];
  // Exact afterMessageId found -> anchors immediately after it.
  assert.equal(
    findLiveTurnInsertIndex(entries, 's1', 5, 0, Date.parse('2026-12-27T10:00:00.500Z'), 'a1', { deterministicAnchor: true }),
    2,
  );
  // afterMessageId slid out of 200-msg window -> safely falls back to tail (entries.length).
  assert.equal(
    findLiveTurnInsertIndex(entries, 's1', 5, 1, Date.parse('2026-12-27T10:00:00.500Z'), 'm_evicted_0', { deterministicAnchor: true }),
    entries.length,
  );
  // Without afterMessageId, deterministicAnchor does NOT use the >100ms clock heuristic to jump above u2.
  const withoutAfterLegacy = findLiveTurnInsertIndex(entries, 's1', 5, 0, Date.parse('2026-12-27T10:00:00.500Z'), undefined, { deterministicAnchor: false });
  const withoutAfterDeterministic = findLiveTurnInsertIndex(entries, 's1', 5, 0, Date.parse('2026-12-27T10:00:00.500Z'), undefined, { deterministicAnchor: true });
  assert.equal(withoutAfterLegacy, 1);
  assert.equal(withoutAfterDeterministic, entries.length);
});

test('computeVisibleUserStatusFlags collapses consecutive same-status user bubbles while preserving transitions, failed, and visual separators', () => {
  // 1. Consecutive same-status bubbles only show status on the bottom-most bubble
  const sameReplied = [
    { isUser: true, statusKey: 'replied' },
    { isUser: true, statusKey: 'replied' },
    { isUser: true, statusKey: 'replied' },
    { isUser: false },
  ];
  assert.deepEqual(
    computeVisibleUserStatusFlags(sameReplied.length, (i) => sameReplied[i]),
    [false, false, true, false],
  );

  // 2. Adjacent user bubbles with different statuses each keep their own subscript
  const mixed = [
    { isUser: true, statusKey: 'replied' },
    { isUser: true, statusKey: 'processing' },
    { isUser: true, statusKey: 'processing' },
    { isUser: true, statusKey: 'queued' },
    { isUser: true, statusKey: 'queued_front' },
  ];
  assert.deepEqual(
    computeVisibleUserStatusFlags(mixed.length, (i) => mixed[i]),
    [true, false, true, true, true],
  );

  // 3. Failed messages ALWAYS show and NEVER merge with preceding/following user bubbles (including another failed)
  const withFailed = [
    { isUser: true, statusKey: 'delivered' },
    { isUser: true, alwaysShow: true, statusKey: null },
    { isUser: true, alwaysShow: true, statusKey: null },
    { isUser: true, statusKey: 'delivered' },
  ];
  assert.deepEqual(
    computeVisibleUserStatusFlags(withFailed.length, (i) => withFailed[i]),
    [true, true, true, true],
  );

  // 4. Timestamp / live-turn / overlay separator above item i breaks grouping with i - 1, while stamp at index 0 does not
  const withSeparators = [
    { isUser: true, statusKey: 'delivered', hasSeparatorBefore: true },
    { isUser: true, statusKey: 'delivered', hasSeparatorBefore: false },
    { isUser: true, statusKey: 'delivered', hasSeparatorBefore: true },
    { isUser: true, statusKey: 'delivered', hasSeparatorBefore: false },
  ];
  assert.deepEqual(
    computeVisibleUserStatusFlags(withSeparators.length, (i) => withSeparators[i]),
    [false, true, false, true],
  );

  // 5. Hidden rows (e.g. tools hidden in simplified UI mode) do not split adjacent user bubbles unless a separator is rendered
  const withHidden = [
    { isUser: true, statusKey: 'replied' },
    { isUser: false, hidden: true, hasSeparatorBefore: false },
    { isUser: true, statusKey: 'replied' },
    { isUser: false, hidden: true, hasSeparatorBefore: true },
    { isUser: true, statusKey: 'replied' },
  ];
  assert.deepEqual(
    computeVisibleUserStatusFlags(withHidden.length, (i) => withHidden[i]),
    [false, false, true, false, true],
  );

  // 6. resolveUserMessageStatusGroupKey aligns accepted_durable_pending with delivered, distinguishes queued vs queued_front, and returns null for failed
  assert.equal(resolveUserMessageStatusGroupKey('failed', undefined, undefined), null);
  assert.equal(resolveUserMessageStatusGroupKey('sending', undefined, undefined), 'sending');
  assert.equal(resolveUserMessageStatusGroupKey('accepted_queued', 'queue', undefined), 'queued');
  assert.equal(resolveUserMessageStatusGroupKey('accepted_queued', 'queued_front', undefined), 'queued_front');
  assert.equal(resolveUserMessageStatusGroupKey('accepted_durable_pending', undefined, undefined), 'delivered');
  assert.equal(resolveUserMessageStatusGroupKey(undefined, undefined, 'processing'), 'processing');
  assert.equal(resolveUserMessageStatusGroupKey(undefined, undefined, 'replied'), 'replied');
  assert.equal(resolveUserMessageStatusGroupKey(undefined, undefined, undefined), 'delivered');

  // 7. Processing subscript renders muted text without a yellow indicator dot in both main chat and sub-bot stream rows
  const rowSrc = readFileSync(new URL('../components/chat/MessageRow.tsx', import.meta.url), 'utf8');
  const taskRowSrc = readFileSync(new URL('../components/stage/StageTaskStreamRow.tsx', import.meta.url), 'utf8');
  const mainProcMatch = rowSrc.match(/msg-steer-status is-processing">[\s\S]*?<\/div>/);
  const taskProcMatch = taskRowSrc.match(/msg-steer-status is-inline is-processing">[\s\S]*?<\/span>\s*<\/span>/);
  assert.ok(mainProcMatch && !mainProcMatch[0].includes('dot') && mainProcMatch[0].includes("t('msgStatusProcessing')"));
  assert.ok(taskProcMatch && !taskProcMatch[0].includes('dot') && taskProcMatch[0].includes("t('msgStatusProcessing')"));
});

test('buildCollabTimeline merges adjacent same-peer bot messages across skipped internal/hidden rows and splits on visible boundaries & cards', () => {
  const base = (overrides) => ({
    id: 'm',
    botId: 'alpha',
    role: 'bot_out',
    text: 'hello',
    createdAt: '2026-12-31T10:00:00.000Z',
    ...overrides,
  });

  // 1. Consecutive same-peer bot_out/bot_in merge even when separated by internal, hidden agent_reply, or hidden cross-bot stage
  const merged = buildCollabTimeline(
    [
      base({ id: 'c1', role: 'bot_out', to: 'bot:beta', text: 'ask beta' }),
      base({ id: 'int1', role: 'internal', text: 'hidden internal' }),
      base({ id: 'ar_hidden', role: 'agent_reply', sessionId: 's1', turn: 1, tools: ['send_bot'], text: 'trace' }),
      base({ id: 'st_hidden', role: 'stage', stage: { id: 'task:t_xbot', kind: 'task', taskId: 't_xbot', title: 'hidden' } }),
      base({ id: 'c2', role: 'bot_in', from: 'bot:beta', text: 'beta reply' }),
      base({ id: 'a1', role: 'assistant', sessionId: 's1', turn: 1, text: 'summary for user' }),
    ],
    { hiddenStageTaskIds: new Set(['t_xbot']) },
  );
  assert.equal(merged.length, 2);
  assert.equal(merged[0].kind, 'collab');
  assert.equal(merged[0].id, 'collab-c1');
  assert.equal(merged[0].peerId, 'beta');
  assert.deepEqual(merged[0].items.map((m) => m.id), ['c1', 'c2']);
  assert.equal(merged[1].kind, 'msg');
  assert.equal(merged[1].msg.id, 'a1');

  // 2. Different peerIds split into separate collab groups
  const multiPeer = buildCollabTimeline([
    base({ id: 'p1', role: 'bot_out', to: 'bot:beta' }),
    base({ id: 'p2', role: 'bot_out', to: 'bot:gamma' }),
    base({ id: 'p3', role: 'bot_in', from: 'gamma' }),
    base({ id: 'p4', role: 'bot_in', from: 'bot:beta' }),
  ]);
  assert.equal(multiPeer.length, 3);
  assert.equal(multiPeer[0].peerId, 'beta');
  assert.deepEqual(multiPeer[0].items.map((m) => m.id), ['p1']);
  assert.equal(multiPeer[1].peerId, 'gamma');
  assert.deepEqual(multiPeer[1].items.map((m) => m.id), ['p2', 'p3']);
  assert.equal(multiPeer[2].peerId, 'beta');
  assert.deepEqual(multiPeer[2].items.map((m) => m.id), ['p4']);

  // 3. Every visible boundary (user, assistant, card, bot_in with card, visible stage, system, context_rotation, visible agent_reply) splits collab groups; interactive cards are never folded
  const boundaries = [
    base({ id: 'b_user', role: 'user', text: 'u' }),
    base({ id: 'b_asst', role: 'assistant', text: 'a' }),
    base({ id: 'b_card', role: 'card', card: { id: 'card1', title: 'Confirm', status: 'pending' }, text: '' }),
    base({ id: 'b_bot_card', role: 'bot_in', from: 'bot:beta', card: { id: 'card2', title: 'Approve', status: 'pending' }, text: '' }),
    base({ id: 'b_stage', role: 'stage', stage: { id: 'task:t_vis', kind: 'task', taskId: 't_vis', title: 'sub-bot' } }),
    base({ id: 'b_sys', role: 'system', text: 'sys notice' }),
    base({ id: 'b_rot', role: 'context_rotation', text: 'rotated' }),
    base({ id: 'b_ar_vis', role: 'agent_reply', tools: ['shell'], text: 'visible trace' }),
  ];
  for (const sep of boundaries) {
    const res = buildCollabTimeline([
      base({ id: 'pre', role: 'bot_out', to: 'bot:beta' }),
      sep,
      base({ id: 'post', role: 'bot_in', from: 'bot:beta' }),
    ]);
    assert.equal(res.length, 3, `expected boundary ${sep.id} (${sep.role}) to split collab group`);
    assert.equal(res[0].kind, 'collab');
    assert.equal(res[1].kind, 'msg');
    assert.equal(res[1].msg.id, sep.id);
    assert.equal(res[2].kind, 'collab');
  }
});

test('resolveCollabGroupStatus matches taskId first (last-item priority) and falls back cleanly for historical groups', () => {
  const mkTask = (overrides) => ({
    id: 't1',
    botId: 'beta',
    kind: 'worker',
    prompt: 'work',
    status: 'running',
    deviceId: 'local',
    delivery: 'wake',
    createdAt: '2026-12-31T10:00:00.000Z',
    ...overrides,
  });
  const mkEntry = (items, peerId = 'beta') => ({
    kind: 'collab',
    id: `collab-${items[0]?.id || 'x'}`,
    peerId,
    items,
    createdAt: items[0]?.createdAt || '2026-12-31T10:00:00.000Z',
  });

  // Step 1: all active statuses resolve to 'running'
  for (const activeStatus of [
    'queued',
    'running',
    'waiting',
    'paused_quota',
    'waiting_approval',
    'waiting_question',
    'waiting_secret',
    'waiting_takeover',
    'waiting_confirm',
  ]) {
    const entry = mkEntry([
      { id: 'm1', botId: 'alpha', role: 'bot_out', to: 'bot:beta', taskId: 't_act', text: 'go', createdAt: '2026-12-31T10:00:00.000Z' },
    ]);
    const st = resolveCollabGroupStatus('alpha', entry, false, { beta: [mkTask({ id: 't_act', status: activeStatus })] }, {});
    assert.equal(st, 'running', `expected task status ${activeStatus} -> running`);
  }

  // Step 1: any active task among multiple taskIds wins over terminal tasks
  const multiActive = mkEntry([
    { id: 'm1', botId: 'alpha', role: 'bot_out', to: 'bot:beta', taskId: 't_active', text: '1', createdAt: '2026-12-31T10:00:00.000Z' },
    { id: 'm2', botId: 'alpha', role: 'bot_in', from: 'bot:beta', taskId: 't_failed', text: '2', createdAt: '2026-12-31T10:00:05.000Z' },
  ]);
  assert.equal(
    resolveCollabGroupStatus('alpha', multiActive, false, {
      alpha: [mkTask({ id: 't_active', botId: 'alpha', status: 'waiting_approval' })],
      beta: [mkTask({ id: 't_failed', botId: 'beta', status: 'failed' })],
    }),
    'running',
  );

  // Step 1: when all matched tasks are terminal, last item's taskId wins
  const lastFailed = mkEntry([
    { id: 'm1', botId: 'alpha', role: 'bot_out', to: 'bot:beta', taskId: 't_ok', text: '1', createdAt: '2026-12-31T10:00:00.000Z' },
    { id: 'm2', botId: 'alpha', role: 'bot_out', to: 'bot:beta', taskId: 't_fail', text: '2', createdAt: '2026-12-31T10:00:05.000Z' },
  ]);
  assert.equal(
    resolveCollabGroupStatus('alpha', lastFailed, true, {
      beta: [mkTask({ id: 't_ok', status: 'completed' }), mkTask({ id: 't_fail', status: 'cancelled' })],
    }),
    'failed',
  );
  const lastCompleted = mkEntry([
    { id: 'm1', botId: 'alpha', role: 'bot_out', to: 'bot:beta', taskId: 't_fail', text: '1', createdAt: '2026-12-31T10:00:00.000Z' },
    { id: 'm2', botId: 'alpha', role: 'bot_in', from: 'bot:beta', taskId: 't_ok', text: '2', createdAt: '2026-12-31T10:00:05.000Z' },
  ]);
  assert.equal(
    resolveCollabGroupStatus('alpha', lastCompleted, true, {
      beta: [mkTask({ id: 't_fail', status: 'failed' }), mkTask({ id: 't_ok', status: 'completed' })],
    }),
    'completed',
  );

  // Step 2: no taskId + isLastGroupForPeer=true + mutual replyToBotId active task within [firstItemMs - 5000, +inf)
  const fallbackEntry = mkEntry([
    { id: 'f1', botId: 'alpha', role: 'bot_out', to: 'bot:beta', text: 'check logs', createdAt: '2026-12-31T10:00:10.000Z' },
  ]);
  const recentReplyTask = mkTask({
    id: 't_peer',
    botId: 'beta',
    replyToBotId: 'alpha',
    status: 'running',
    createdAt: '2026-12-31T10:00:06.000Z', // 4s before firstItemMs (within 5000ms window)
  });
  assert.equal(resolveCollabGroupStatus('alpha', fallbackEntry, true, { beta: [recentReplyTask] }), 'running');
  // Non-last group for same peer must NOT inherit running state
  assert.equal(resolveCollabGroupStatus('alpha', fallbackEntry, false, { beta: [recentReplyTask] }), 'completed');
  // Task created > 5000ms before firstItemMs must NOT match
  const staleTask = mkTask({ ...recentReplyTask, createdAt: '2026-12-31T10:00:04.000Z' });
  assert.equal(resolveCollabGroupStatus('alpha', fallbackEntry, true, { beta: [staleTask] }), 'completed');
  // Reverse direction: activeBot has active task replying to peerId
  const reverseReplyTask = mkTask({
    id: 't_self',
    botId: 'alpha',
    replyToBotId: 'bot:beta',
    status: 'queued',
    createdAt: '2026-12-31T10:00:11.000Z',
  });
  assert.equal(resolveCollabGroupStatus('alpha', fallbackEntry, true, { alpha: [reverseReplyTask] }), 'running');

  // Step 2: queuedItems fallback on peer bot when last item is bot_out and isLastGroupForPeer=true
  const botsById = {
    beta: { id: 'beta', queuedItems: [{ id: 1, text: 'hi', mode: 'queue', priority: 0, fromBotId: 'alpha' }] },
  };
  assert.equal(resolveCollabGroupStatus('alpha', fallbackEntry, true, {}, botsById), 'running');
  assert.equal(resolveCollabGroupStatus('alpha', fallbackEntry, false, {}, botsById), 'completed');
  const lastInEntry = mkEntry([
    { id: 'f1', botId: 'alpha', role: 'bot_out', to: 'bot:beta', text: 'ask', createdAt: '2026-12-31T10:00:10.000Z' },
    { id: 'f2', botId: 'alpha', role: 'bot_in', from: 'bot:beta', text: 'replied', createdAt: '2026-12-31T10:00:12.000Z' },
  ]);
  assert.equal(resolveCollabGroupStatus('alpha', lastInEntry, true, {}, botsById), 'completed');

  // Step 2: failure prefix detection (with or without wrapper header)
  for (const errText of [
    'Error: connection refused',
    '[Async reply from bot:beta]\nTask failed: exit code 1',
    '[Message from bot:beta]\nTask cancelled by operator',
  ]) {
    const errEntry = mkEntry([
      { id: 'e1', botId: 'alpha', role: 'bot_in', from: 'bot:beta', text: errText, createdAt: '2026-12-31T10:00:12.000Z' },
    ]);
    assert.equal(resolveCollabGroupStatus('alpha', errEntry, false, {}, {}), 'failed', `expected failed for ${errText}`);
  }
});

test('summarizeCollabGroup strips wrapper headers & markdown, collapses to single line, and resolves participants', () => {
  assert.equal(stripBotPrefix('bot:prism'), 'prism');
  assert.equal(stripBotPrefix('  prism  '), 'prism');
  assert.equal(stripCollabWrapper('[Message from bot:alpha]\nHello'), 'Hello');
  assert.equal(stripCollabWrapper('[Async reply from bot:beta] Done'), 'Done');
  assert.equal(stripCollabWrapper('[User-facing handoff from bot:gamma]\nReady'), 'Ready');

  assert.equal(
    summarizeCollabGroup([
      { text: '[Message from bot:alpha]\n## Check **build_web**\n> See [CI log](https://ci.example/1) and `npm test`\n- step 1' },
    ]),
    'Check build_web See CI log and npm test step 1',
  );
  assert.equal(
    summarizeCollabGroup([
      { text: '[Async reply from bot:beta]\n   ' },
      { text: '[User-facing handoff from bot:beta]\n```sh\ngo test ./...\n```' },
    ]),
    'go test ./...',
  );
  assert.equal(summarizeCollabGroup([{ text: '[Message from bot:alpha]' }], 'Bot collaboration'), 'Bot collaboration');
  assert.equal(summarizeCollabGroup([], 'fallback'), 'fallback');

  assert.deepEqual(
    resolveCollabParticipants('alpha', 'Alpha', 'beta', 'Beta', [{ role: 'bot_out' }]),
    { firstSenderName: 'Alpha', firstTargetName: 'Beta' },
  );
  assert.deepEqual(
    resolveCollabParticipants('alpha', 'Alpha', 'beta', 'Beta', [{ role: 'bot_in' }, { role: 'bot_out' }]),
    { firstSenderName: 'Beta', firstTargetName: 'Alpha' },
  );
});
