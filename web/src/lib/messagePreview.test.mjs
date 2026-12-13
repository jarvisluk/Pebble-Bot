import assert from 'node:assert/strict';
import test from 'node:test';
import {
  isAgentReplyShadowedByAssistant,
  isSameTurnAndSession,
  messageTurnKey,
  pickLastPreviewMessage,
} from './messagePreview.ts';

function msg(overrides) {
  return {
    id: 'm1',
    botId: 'bot-a',
    sessionId: 'sess-1',
    turn: 1,
    role: 'assistant',
    text: 'hello',
    createdAt: '2026-11-30T10:00:00Z',
    ...overrides,
  };
}

test('isSameTurnAndSession matches only positive same turn within same session', () => {
  assert.equal(isSameTurnAndSession(msg({}), msg({ role: 'agent_reply' })), true);
  assert.equal(isSameTurnAndSession(msg({ turn: 1 }), msg({ turn: 2 })), false);
  assert.equal(isSameTurnAndSession(msg({ sessionId: 's1' }), msg({ sessionId: 's2' })), false);
  assert.equal(isSameTurnAndSession(msg({ sessionId: '' }), msg({ sessionId: '' })), false);
  assert.equal(isSameTurnAndSession(msg({ turn: 0 }), msg({ turn: 0 })), false);
  assert.equal(isSameTurnAndSession(msg({ turn: undefined }), msg({ turn: undefined })), false);
});

test('pickLastPreviewMessage prefers same-turn assistant over trailing agent_reply', () => {
  const user1 = msg({ id: 'u1', role: 'user', turn: 1, text: 'hi' });
  const assistant1 = msg({ id: 'a1', role: 'assistant', turn: 1, text: 'Formal reply' });
  const reply1 = msg({ id: 'r1', role: 'agent_reply', turn: 1, text: 'Raw turn output' });
  const rot = msg({ id: 'c1', role: 'context_rotation', sessionId: 'sess-2', turn: 0, text: '' });

  assert.equal(pickLastPreviewMessage([user1, assistant1, reply1]), assistant1);
  assert.equal(pickLastPreviewMessage([user1, assistant1, reply1, rot]), assistant1);

  const cmd = msg({ id: 'command_1', role: 'system', from: 'command', text: 'Session reset.' });
  assert.equal(pickLastPreviewMessage([user1, assistant1, cmd]), assistant1);
});

test('pickLastPreviewMessage keeps agent_reply when turn has no assistant message', () => {
  const assistant1 = msg({ id: 'a1', role: 'assistant', turn: 1, text: 'Turn 1 formal' });
  const user2 = msg({ id: 'u2', role: 'user', turn: 2, text: 'next' });
  const reply2 = msg({ id: 'r2', role: 'agent_reply', turn: 2, text: 'Turn 2 native output' });

  assert.equal(pickLastPreviewMessage([assistant1, user2, reply2]), reply2);
  assert.equal(pickLastPreviewMessage([user2, reply2]), reply2);

  const userFail = msg({ id: 'u_fail', role: 'user', turn: 3, text: 'first try' });
  const partialAssistant = msg({ id: 'a_partial', role: 'assistant', turn: 3, text: 'partial progress' });
  const sysErr = msg({ id: 'err1', role: 'system', from: 'error', turn: 3, text: 'interrupted by hub shutdown' });
  const userRetry = msg({ id: 'u_retry', role: 'user', turn: 3, text: 'continue' });
  const retryReply = msg({ id: 'r_retry', role: 'agent_reply', turn: 3, text: 'retry complete' });
  const afterRetry = [userFail, partialAssistant, sysErr, userRetry, retryReply];
  assert.equal(pickLastPreviewMessage(afterRetry), retryReply);
  assert.equal(
    isAgentReplyShadowedByAssistant(retryReply, {
      currentLast: userRetry,
      existingMessages: afterRetry,
    }),
    false
  );
});

test('isAgentReplyShadowedByAssistant detects assistant across currentLast, history, and seen turn keys', () => {
  const assistant1 = msg({ id: 'a1', role: 'assistant', turn: 2, text: 'Formal' });
  const replySameTurn = msg({ id: 'r1', role: 'agent_reply', turn: 2, text: 'Raw' });
  const replyNextTurn = msg({ id: 'r2', role: 'agent_reply', turn: 3, text: 'Standalone' });

  assert.equal(
    isAgentReplyShadowedByAssistant(replySameTurn, { currentLast: assistant1 }),
    true
  );
  assert.equal(
    isAgentReplyShadowedByAssistant(replyNextTurn, { currentLast: assistant1 }),
    false
  );
  assert.equal(
    isAgentReplyShadowedByAssistant(replySameTurn, { existingMessages: [assistant1] }),
    true
  );

  const seen = new Set();
  const key = messageTurnKey(assistant1);
  assert.ok(key);
  seen.add(key);
  assert.equal(
    isAgentReplyShadowedByAssistant(replySameTurn, { seenAssistantTurnKeys: seen }),
    true
  );
  assert.equal(
    isAgentReplyShadowedByAssistant(replyNextTurn, { seenAssistantTurnKeys: seen }),
    false
  );
  assert.equal(
    isAgentReplyShadowedByAssistant(assistant1, { seenAssistantTurnKeys: seen }),
    false
  );
});
