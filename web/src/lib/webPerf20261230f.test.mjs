import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { performance } from 'node:perf_hooks';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { hasDurableReplyForLiveTurn } from './hubSync.ts';

const DIR = dirname(fileURLToPath(import.meta.url));
const SRC_ROOT = join(DIR, '..');

test('hasDurableReplyForLiveTurn stops at afterMessageId anchor to avoid clearing liveTurn on prior turns', () => {
  const msgs = [
    { id: 'u1', role: 'user', turn: 1, sessionId: 's1', text: 'first', createdAt: '2026-12-30T00:00:01Z', botId: 'b1' },
    { id: 'a1', role: 'assistant', turn: 1, sessionId: 's1', text: 'reply 1', createdAt: '2026-12-30T00:00:02Z', botId: 'b1' },
    { id: 'u2', role: 'user', turn: 2, sessionId: 's1', text: 'second', createdAt: '2026-12-30T00:00:03Z', botId: 'b1' },
  ];

  // Cross-node handoff race: turn/session unscoped or matching prior assistant before anchor.
  assert.equal(
    hasDurableReplyForLiveTurn(msgs, { turn: 0, sessionId: 's1', afterMessageId: 'u2' }),
    false,
  );
  assert.equal(
    hasDurableReplyForLiveTurn(msgs, { turn: 2, sessionId: 's1', afterMessageId: 'u2' }),
    false,
  );

  // Once the reply after anchor arrives, it returns true.
  const withReply = [
    ...msgs,
    { id: 'a2', role: 'assistant', turn: 2, sessionId: 's1', text: 'reply 2', createdAt: '2026-12-30T00:00:04Z', botId: 'b1' },
  ];
  assert.equal(
    hasDurableReplyForLiveTurn(withReply, { turn: 2, sessionId: 's1', afterMessageId: 'u2' }),
    true,
  );
  assert.equal(
    hasDurableReplyForLiveTurn(withReply, { turn: 0, sessionId: 's1', afterMessageId: 'u2' }),
    true,
  );
});

test('hasDurableReplyForLiveTurn bounds scan by context_rotation and earlier turn in same session', () => {
  const msgs = [
    { id: 'a1', role: 'assistant', turn: 1, sessionId: 's1', text: 'old reply', createdAt: '2026-12-30T00:00:01Z', botId: 'b1' },
    { id: 'rot', role: 'context_rotation', sessionId: 's1', text: '', createdAt: '2026-12-30T00:00:02Z', botId: 'b1' },
    { id: 'u2', role: 'user', turn: 2, sessionId: 's1', text: 'new q', createdAt: '2026-12-30T00:00:03Z', botId: 'b1' },
  ];
  assert.equal(hasDurableReplyForLiveTurn(msgs, { turn: 0, sessionId: 's1' }), false);

  const sameSessionEarlierTurn = [
    { id: 'a0', role: 'assistant', sessionId: 's1', text: 'untagged', createdAt: '2026-12-30T00:00:00Z', botId: 'b1' },
    { id: 'u1', role: 'user', turn: 1, sessionId: 's1', text: 'q1', createdAt: '2026-12-30T00:00:01Z', botId: 'b1' },
    { id: 'u2', role: 'user', turn: 2, sessionId: 's1', text: 'q2', createdAt: '2026-12-30T00:00:02Z', botId: 'b1' },
  ];
  assert.equal(hasDurableReplyForLiveTurn(sameSessionEarlierTurn, { turn: 2, sessionId: 's1' }), false);
});

test('hasDurableReplyForLiveTurn handles empty inputs and session/turn mismatches', () => {
  assert.equal(hasDurableReplyForLiveTurn(undefined, { turn: 1 }), false);
  assert.equal(hasDurableReplyForLiveTurn([], { turn: 1 }), false);
  assert.equal(hasDurableReplyForLiveTurn([{ id: 'a1', role: 'assistant', turn: 1, sessionId: 's1', text: 'x', createdAt: '', botId: 'b1' }], null), false);
  assert.equal(
    hasDurableReplyForLiveTurn(
      [{ id: 'a1', role: 'agent_reply', turn: 3, sessionId: 's2', text: 'x', createdAt: '', botId: 'b1' }],
      { turn: 3, sessionId: 's1' },
    ),
    false,
  );
  assert.equal(
    hasDurableReplyForLiveTurn(
      [{ id: 'a1', role: 'agent_reply', turn: 3, sessionId: 's1', text: 'x', createdAt: '', botId: 'b1' }],
      { turn: 3, sessionId: 's1' },
    ),
    true,
  );
});

test('hasDurableReplyForLiveTurn outperforms unbounded full-history backward scan', () => {
  const n = 200;
  const list = [];
  for (let i = 0; i < n; i += 1) {
    const isUser = i % 2 === 0;
    list.push({
      id: `m-${i}`,
      role: isUser ? 'user' : 'assistant',
      turn: Math.floor(i / 2) + 1,
      sessionId: 'sess-1',
      text: isUser ? `q${i}` : `a${i}`,
      createdAt: '',
      botId: 'b1',
    });
  }
  const anchorIdx = n - 2;
  list[anchorIdx].id = 'anchor-msg';
  list[anchorIdx].role = 'user';
  for (let i = anchorIdx + 1; i < n; i += 1) {
    list[i].role = 'internal';
  }
  const lt = { turn: Math.floor(n / 2) + 5, sessionId: 'sess-1', afterMessageId: 'anchor-msg' };

  const legacyFullScan = () => {
    for (let i = list.length - 1; i >= 0; i -= 1) {
      const m = list[i];
      if (
        (m.role === 'assistant' || m.role === 'agent_reply') &&
        (!lt.turn || !m.turn || m.turn === lt.turn) &&
        (!lt.sessionId || !m.sessionId || m.sessionId === lt.sessionId)
      ) {
        return true;
      }
    }
    return false;
  };

  const iters = 20_000;
  const t0 = performance.now();
  for (let i = 0; i < iters; i += 1) {
    assert.equal(legacyFullScan(), false);
  }
  const legacyMs = performance.now() - t0;

  const t1 = performance.now();
  for (let i = 0; i < iters; i += 1) {
    assert.equal(hasDurableReplyForLiveTurn(list, lt), false);
  }
  const boundedMs = performance.now() - t1;

  // Keep assertion resilient to CI jitter while guaranteeing clear speedup.
  assert.ok(boundedMs < legacyMs, `expected boundedMs (${boundedMs.toFixed(2)}) < legacyMs (${legacyMs.toFixed(2)})`);
});

test('interactive chat cards are wrapped in React.memo and useHubEvents uses hasDurableReplyForLiveTurn', () => {
  const eventsSrc = readFileSync(join(SRC_ROOT, 'hooks/useHubEvents.ts'), 'utf8');
  assert.equal(eventsSrc.includes('hasDurableReplyForLiveTurn(msgsList, activeLt)'), true);

  for (const rel of [
    'components/ActionCard.tsx',
    'components/ApprovalCard.tsx',
    'components/QuestionCard.tsx',
  ]) {
    const src = readFileSync(join(SRC_ROOT, rel), 'utf8');
    assert.equal(src.includes('React.memo('), true, `${rel} should use React.memo`);
  }
});
