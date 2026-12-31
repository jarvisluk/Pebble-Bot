import assert from 'node:assert/strict';
import test from 'node:test';
import { BubbleExpandStore, resolveLiveTurnTailProseExpandKey } from './bubbleExpandStore.ts';
import { liveProseExpandKey, liveProseTurnKey } from './chatBubbleCollapse.ts';
import { findDurableAssistantForLiveTurn, hasDurableReplyForLiveTurn, scheduleLiveTurnHandoff } from './hubSync.ts';
import { applyToolUseEvent, applyTurnChunkEvent, clearLiveTurn } from './liveTurn.ts';
import { LiveTurnStore } from './liveTurnStore.ts';

test('BubbleExpandStore toggles, deduplicates no-op writes, and notifies subscribers', () => {
  const store = new BubbleExpandStore();
  let calls = 0;
  const unsub = store.subscribe(() => {
    calls += 1;
  });

  assert.equal(store.isExpanded('m-1'), false);
  assert.equal(store.toggle('m-1'), true);
  assert.equal(store.isExpanded('m-1'), true);
  assert.equal(calls, 1);

  // No-op write does not notify.
  store.setExpanded('m-1', true);
  assert.equal(calls, 1);

  // Collapsing removes the key and notifies.
  assert.equal(store.toggle('m-1'), false);
  assert.equal(store.isExpanded('m-1'), false);
  assert.equal(calls, 2);
  assert.deepEqual(store.getSnapshot(), {});

  unsub();
  store.setExpanded('m-2', true);
  assert.equal(calls, 2);
});

test('resolveLiveTurnTailProseExpandKey picks the final prose segment across tools and thoughts', () => {
  const botId = 'bot-1';
  let map = {};
  map = applyTurnChunkEvent(map, botId, {
    turnId: 'sess-1:4',
    sessionId: 'sess-1',
    turn: 4,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: 'a'.repeat(500),
    interimOrder: 1,
  });
  assert.equal(
    resolveLiveTurnTailProseExpandKey(map[botId], botId),
    liveProseExpandKey(liveProseTurnKey('sess-1:4', botId), 'prose-1'),
  );

  // Intermediate prose archived, tool runs, then a second trailing prose segment streams.
  map = applyToolUseEvent(map, botId, {
    turnId: 'sess-1:4',
    sessionId: 'sess-1',
    turn: 4,
    tool: 'read_file',
    seq: 1,
    order: 2,
    segments: [{ seq: 1, kind: 'prose', text: 'a'.repeat(500), order: 1, createdAt: 100 }],
  });
  // Before second prose starts, tail prose is still prose-1.
  assert.equal(
    resolveLiveTurnTailProseExpandKey(map[botId], botId),
    'live:sess-1:4:prose-1',
  );

  map = applyTurnChunkEvent(map, botId, {
    turnId: 'sess-1:4',
    sessionId: 'sess-1',
    turn: 4,
    segmentSeq: 2,
    interimKind: 'prose',
    interimText: 'b'.repeat(600),
    interimOrder: 3,
    segments: [{ seq: 1, kind: 'prose', text: 'a'.repeat(500), order: 1, createdAt: 100 }],
  });
  assert.equal(
    resolveLiveTurnTailProseExpandKey(map[botId], botId),
    'live:sess-1:4:prose-2',
  );
});

test('carryoverLiveTurn atomically transfers manual tail expansion to settled assistant.id and cleans up live keys', () => {
  const store = new BubbleExpandStore();
  const botId = 'bot-1';
  let map = {};
  map = applyTurnChunkEvent(map, botId, {
    turnId: 'sess-1:5',
    sessionId: 'sess-1',
    turn: 5,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: 'x'.repeat(520),
    interimOrder: 1,
  });
  map = applyTurnChunkEvent(map, botId, {
    turnId: 'sess-1:5',
    sessionId: 'sess-1',
    turn: 5,
    segmentSeq: 2,
    interimKind: 'prose',
    interimText: 'y'.repeat(520),
    interimOrder: 2,
    segments: [{ seq: 1, kind: 'prose', text: 'x'.repeat(520), order: 1, createdAt: 100 }],
  });

  // User manually expands both prose-1 and tail prose-2 during streaming.
  store.setExpanded('live:sess-1:5:prose-1', true);
  store.setExpanded('live:sess-1:5:prose-2', true);

  let notifications = 0;
  store.subscribe(() => {
    notifications += 1;
  });

  const carried = store.carryoverLiveTurn(botId, map[botId], 'asst-500');
  assert.equal(carried, true);
  assert.equal(notifications, 1, 'carryover must commit in one atomic notification');
  assert.equal(store.isExpanded('asst-500'), true);
  assert.equal(store.isExpanded('live:sess-1:5:prose-1'), false);
  assert.equal(store.isExpanded('live:sess-1:5:prose-2'), false);
});

test('carryoverLiveTurn keeps settled assistant collapsed when tail prose was not expanded (even if earlier prose was)', () => {
  const store = new BubbleExpandStore();
  const botId = 'bot-1';
  let map = {};
  map = applyTurnChunkEvent(map, botId, {
    turnId: 'sess-1:6',
    sessionId: 'sess-1',
    turn: 6,
    segmentSeq: 2,
    interimKind: 'prose',
    interimText: 'y'.repeat(520),
    interimOrder: 2,
    segments: [{ seq: 1, kind: 'prose', text: 'x'.repeat(520), order: 1, createdAt: 100 }],
  });

  // Only earlier intermediate prose-1 was expanded; tail prose-2 remained collapsed.
  store.setExpanded('live:sess-1:6:prose-1', true);

  const carried = store.carryoverLiveTurn(botId, map[botId], 'asst-600');
  assert.equal(carried, false);
  assert.equal(store.isExpanded('asst-600'), false);
  assert.equal(store.isExpanded('live:sess-1:6:prose-1'), false, 'stale live keys should be cleaned up');
});

test('carryoverLiveTurn preserves pending carryover when liveTurn clears before assistant SSE arrives', () => {
  const store = new BubbleExpandStore();
  const botId = 'bot-2';
  const map = applyTurnChunkEvent({}, botId, {
    turnId: 'sess-2:9',
    sessionId: 'sess-2',
    turn: 9,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: 'z'.repeat(600),
    afterMessageId: 'user-8',
  });

  store.setExpanded('live:sess-2:9:prose-1', true);
  // agent_reply clears liveTurn before assistant arrives -> assistantId is undefined.
  assert.equal(store.carryoverLiveTurn(botId, map[botId], undefined), false);
  assert.equal(store.isExpanded('live:sess-2:9:prose-1'), false);

  // Unrelated older turn message does not consume pending carryover.
  assert.equal(
    store.consumePendingCarryover(botId, { id: 'asst-old', role: 'assistant', sessionId: 'sess-2', turn: 8 }),
    false,
  );
  assert.equal(store.isExpanded('asst-old'), false);

  // Matching assistant arrives moments later -> inherits expansion.
  assert.equal(
    store.consumePendingCarryover(botId, { id: 'asst-9', role: 'assistant', sessionId: 'sess-2', turn: 9 }),
    true,
  );
  assert.equal(store.isExpanded('asst-9'), true);

  // Subsequent assistant cannot re-consume the already-used pending carryover.
  assert.equal(
    store.consumePendingCarryover(botId, { id: 'asst-9b', role: 'assistant', sessionId: 'sess-2', turn: 9 }),
    false,
  );
  assert.equal(store.isExpanded('asst-9b'), false);
});

test('delayed bot_status(busy=false) handoff carries over tail prose expansion when refreshMessages loads assistant', async () => {
  const liveStore = new LiveTurnStore();
  const expandStore = new BubbleExpandStore();
  const botId = 'bot-handoff';
  const messagesByBot = {
    [botId]: [{ id: 'user-10', botId, role: 'user', text: 'explain in detail', createdAt: '2026-12-31T10:00:00Z' }],
  };

  liveStore.update((prev) =>
    applyTurnChunkEvent(prev, botId, {
      turnId: 'sess-h:10',
      sessionId: 'sess-h',
      turn: 10,
      segmentSeq: 1,
      interimKind: 'prose',
      interimText: 'long answer '.repeat(60),
      afterMessageId: 'user-10',
    }),
  );

  // User manually expands the streaming prose before bot_status(busy=false) arrives.
  const tailKey = resolveLiveTurnTailProseExpandKey(liveStore.getLiveTurn(botId), botId);
  assert.equal(tailKey, 'live:sess-h:10:prose-1');
  expandStore.toggle(tailKey);
  assert.equal(expandStore.isExpanded(tailKey), true);

  const heldTurnId = liveStore.getLiveTurn(botId)?.turnId;
  let donePromiseResolve;
  const donePromise = new Promise((resolve) => {
    donePromiseResolve = resolve;
  });

  scheduleLiveTurnHandoff({
    delaysMs: [1],
    isStillHolding: () => liveStore.getLiveTurn(botId)?.turnId === heldTurnId,
    hasDurableReply: () => hasDurableReplyForLiveTurn(messagesByBot[botId], liveStore.getLiveTurn(botId)),
    refreshMessages: async () => {
      messagesByBot[botId] = [
        ...messagesByBot[botId],
        {
          id: 'asst-10',
          botId,
          role: 'assistant',
          sessionId: 'sess-h',
          turn: 10,
          text: 'long answer '.repeat(60),
          createdAt: '2026-12-31T10:00:05Z',
        },
      ];
    },
    onClear: () => {
      const latest = liveStore.getLiveTurn(botId);
      if (latest && latest.turnId === heldTurnId) {
        const durableAssistant = findDurableAssistantForLiveTurn(messagesByBot[botId], latest);
        expandStore.carryoverLiveTurn(botId, latest, durableAssistant?.id);
        liveStore.update((prev) => clearLiveTurn(prev, botId));
      }
    },
    onDone: () => donePromiseResolve(),
  });

  await donePromise;
  assert.equal(liveStore.getLiveTurn(botId), undefined);
  assert.equal(expandStore.isExpanded('asst-10'), true);
  assert.equal(expandStore.isExpanded('live:sess-h:10:prose-1'), false);
});
