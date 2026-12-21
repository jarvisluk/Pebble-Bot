import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  applyToolUseEvent,
  applyTurnChunkBatch,
  applyTurnChunkEvent,
  applyTurnPlanEvent,
  buildLinearTimeline,
  clearLiveTurn,
  isStaleLiveTurnEvent,
  mergeLiveTurnFromStatus,
  visibleLiveTimelineItems,
} from './liveTurn.ts';
import { advanceDripText, computeDripStep } from './streamDrip.ts';
import { findLiveTurnInsertIndex, orderMessagesForDisplay } from './chatTimeline.ts';
import {
  buildPrefixOffsets,
  computeHeightChangeScrollDelta,
  computeVirtualWindow,
  updatePrefixOffsetsFrom,
} from './chatVirtualWindow.ts';

test('roundtrip: 2-turn optimistic user -> live stream -> persist -> next turn stays isolated', () => {
  const botId = 'roundtrip-bot';
  const sessionId = 'ses-rt-1';
  let liveMap = {};
  const messages = [
    { id: 'u1', role: 'user', text: 'Turn 1 prompt', sessionId, turn: 1, createdAt: '2026-12-21T10:00:00.000Z' },
  ];

  // Turn 1: thinking -> tool -> multi-segment prose
  liveMap = applyTurnChunkEvent(liveMap, botId, {
    turnId: 't1',
    sessionId,
    turn: 1,
    chunk: '分析请求中',
    interimKind: 'thought',
    segmentSeq: 1,
    interimOrder: 1,
  });
  liveMap = applyToolUseEvent(liveMap, botId, {
    turnId: 't1',
    sessionId,
    turn: 1,
    tool: 'read_file',
    order: 2,
  });
  liveMap = applyTurnChunkEvent(liveMap, botId, {
    turnId: 't1',
    sessionId,
    turn: 1,
    chunk: '[TURN_1_ECHO:t1] ',
    interimKind: 'prose',
    segmentSeq: 2,
    interimOrder: 3,
  });
  liveMap = applyTurnChunkBatch(liveMap, botId, [
    {
      turnId: 't1',
      sessionId,
      turn: 1,
      chunk: '第一段正文',
      interimKind: 'prose',
      segmentSeq: 2,
      interimOrder: 3,
    },
    {
      turnId: 't1',
      sessionId,
      turn: 1,
      chunk: '完成。',
      interimKind: 'prose',
      segmentSeq: 2,
      interimOrder: 3,
    },
  ]);

  const live1 = liveMap[botId];
  assert.ok(live1, 'Turn 1 live state should exist');
  const tl1 = buildLinearTimeline(live1);
  const vis1 = visibleLiveTimelineItems(tl1, false);
  assert.ok(vis1.some((item) => item.kind === 'prose' && item.text.includes('[TURN_1_ECHO:t1] 第一段正文完成。')));

  const insertIdx1 = findLiveTurnInsertIndex(
    messages.map((msg) => ({ kind: 'msg', msg })),
    sessionId,
    1,
    0,
    Date.parse('2026-12-21T10:00:00.100Z')
  );
  assert.equal(insertIdx1, 1, 'Turn 1 live card inserts directly after Turn 1 user message');

  // Commit Turn 1 persisted reply & clear live turn
  liveMap = clearLiveTurn(liveMap, botId);
  assert.equal(liveMap[botId], undefined, 'Turn 1 live state cleared on commit');
  messages.push({
    id: 'a1',
    role: 'assistant',
    text: '[TURN_1_ECHO:t1] 第一段正文完成。',
    sessionId,
    turn: 1,
    createdAt: '2026-12-21T10:00:01.000Z',
  });

  // Turn 2: immediate optimistic user message & new live stream
  messages.push({
    id: 'u2',
    role: 'user',
    text: 'Turn 2 prompt',
    sessionId,
    turn: 2,
    createdAt: '2026-12-21T10:00:01.100Z',
  });
  liveMap = applyTurnChunkEvent(liveMap, botId, {
    turnId: 't2',
    sessionId,
    turn: 2,
    chunk: '[TURN_2_ECHO:t2] 第二轮回复',
    interimKind: 'prose',
    segmentSeq: 1,
    interimOrder: 1,
  });

  const live2 = liveMap[botId];
  assert.ok(live2, 'Turn 2 live state should exist');
  assert.equal(live2.turnId, 't2');
  assert.ok(!live2.interimText.includes('TURN_1_ECHO'), 'Turn 2 must not leak Turn 1 text');

  const ordered = orderMessagesForDisplay(messages);
  assert.deepEqual(
    ordered.map((m) => m.id),
    ['u1', 'a1', 'u2']
  );

  const insertIdx2 = findLiveTurnInsertIndex(
    ordered.map((msg) => ({ kind: 'msg', msg })),
    sessionId,
    2,
    0,
    Date.parse('2026-12-21T10:00:01.200Z')
  );
  assert.equal(insertIdx2, 3, 'Turn 2 live card inserts after Turn 2 user message');
});

test('roundtrip: burst-stall drip pacing smoothly reveals 450-char payload without single-frame jump', () => {
  const burst =
    '### Adaptive Drip Stress Payload\n\n' +
    'When a backend flushes a large buffer at once, useStreamDrip must smooth the reveal ' +
    'across multiple requestAnimationFrame ticks rather than snapping the entire wall of ' +
    'text onto the screen in a single frame. 当服务端一次性返回较长段落时，前端自适应节流器' +
    '需要按帧平稳吐出文字，避免高度突变和主线程掉帧。😀 Checking smooth catch-up behavior ' +
    'across stalled frames and confirming monotonic length progression without regressions.';
  assert.ok(burst.length >= 350);

  let displayed = '';
  let carry = 0;
  let maxSingleFrameGain = 0;
  let progressFrames = 0;

  const dtSequence = [240, ...Array.from({ length: 120 }, () => 16.67)];
  for (const dt of dtSequence) {
    const prevLen = displayed.length;
    const res = advanceDripText(displayed, burst, dt, carry, {
      isActive: true,
      reducedMotion: false,
      baseCharsPerSec: 54,
    });
    assert.ok(res.displayed.length >= prevLen, 'displayed length must never regress');
    const gain = res.displayed.length - prevLen;
    if (gain > 0) {
      progressFrames += 1;
      maxSingleFrameGain = Math.max(maxSingleFrameGain, gain);
    }
    displayed = res.displayed;
    carry = res.nextCarry;
    if (res.done) break;
  }

  assert.equal(displayed, burst, 'drip should eventually reveal the full burst text');
  assert.ok(progressFrames >= 6, `expected >= 6 progress frames, got ${progressFrames}`);
  const maxGainRatio = maxSingleFrameGain / burst.length;
  assert.ok(
    maxGainRatio < 0.75,
    `single frame gain ratio ${maxGainRatio.toFixed(3)} must stay < 0.75`
  );

  const stalledStep = computeDripStep(450, 500, 0, 54);
  const clampedStep = computeDripStep(450, 50, 0, 54);
  assert.deepEqual(stalledStep, clampedStep, 'stalled dtMs > 50ms must clamp to 50ms');
});

test('roundtrip: virtual window prefix offsets and scroll anchor delta stay stable', () => {
  const count = 60;
  const heights = Array.from({ length: count }, (_, i) => (i % 2 === 0 ? 64 : 110));
  const offsets = buildPrefixOffsets(heights);

  const deltaAbove = computeHeightChangeScrollDelta({
    itemIndex: 5,
    firstVisibleIndex: 20,
    prevHeight: 110,
    nextHeight: 162,
    stickToBottom: false,
  });
  assert.equal(deltaAbove, 52);

  const deltaVisible = computeHeightChangeScrollDelta({
    itemIndex: 25,
    firstVisibleIndex: 20,
    prevHeight: 110,
    nextHeight: 210,
    stickToBottom: false,
  });
  assert.equal(deltaVisible, 0);

  const deltaPinned = computeHeightChangeScrollDelta({
    itemIndex: 5,
    firstVisibleIndex: 20,
    prevHeight: 110,
    nextHeight: 162,
    stickToBottom: true,
  });
  assert.equal(deltaPinned, 0);

  const updatedHeights = heights.slice();
  updatedHeights[count - 1] = 148;
  const incOffsets = updatePrefixOffsetsFrom(offsets, updatedHeights, count - 1);
  const fullOffsets = buildPrefixOffsets(updatedHeights);
  assert.deepEqual(Array.from(incOffsets), Array.from(fullOffsets));

  const win = computeVirtualWindow({
    heights: updatedHeights,
    offsets: incOffsets,
    scrollTop: 2600,
    viewportHeight: 760,
    minVirtualizeCount: 44,
    anchorBottom: false,
  });
  assert.equal(win.virtualized, true);
  assert.ok(win.startIndex > 0);
  assert.ok(win.endIndex <= count);
  assert.ok(win.topSpacerPx >= 0);
  assert.ok(win.bottomSpacerPx >= 0);
});

test('roundtrip: stale Turn N-1 events never overwrite active Turn N across all reducers', () => {
  const botId = 'roundtrip-bot';
  const sessionId = 'ses-rt-stale';
  const liveMap = applyTurnChunkEvent({}, botId, {
    turnId: 'ses-rt-stale:5:5000',
    sessionId,
    turn: 5,
    chunk: 'Turn 5 active reply',
    interimKind: 'prose',
    interimText: 'Turn 5 active reply',
    segmentSeq: 1,
  });

  assert.equal(
    isStaleLiveTurnEvent(liveMap[botId], 'ses-rt-stale:4:4000', sessionId, 4),
    true
  );

  const afterStaleChunk = applyTurnChunkEvent(liveMap, botId, {
    turnId: 'ses-rt-stale:4:4000',
    sessionId,
    turn: 4,
    chunk: 'STALE TURN 4',
    interimKind: 'prose',
    interimText: 'STALE TURN 4',
    segmentSeq: 1,
  });
  assert.equal(afterStaleChunk, liveMap);

  const afterStaleBatch = applyTurnChunkBatch(liveMap, botId, [
    { turnId: 'ses-rt-stale:4:4000', sessionId, turn: 4, chunk: 'A', segmentSeq: 1 },
    { turnId: 'ses-rt-stale:4:4000', sessionId, turn: 4, chunk: 'B', segmentSeq: 1 },
  ]);
  assert.equal(afterStaleBatch, liveMap);

  const afterStaleTool = applyToolUseEvent(liveMap, botId, {
    turnId: 'ses-rt-stale:4:4000',
    sessionId,
    turn: 4,
    tool: 'stale_tool',
    seq: 1,
  });
  assert.equal(afterStaleTool, liveMap);

  const afterStalePlan = applyTurnPlanEvent(liveMap, botId, {
    turnId: 'ses-rt-stale:4:4000',
    sessionId,
    turn: 4,
    plan: { done: 1, total: 2, current: 'stale' },
  });
  assert.equal(afterStalePlan, liveMap);

  const afterStaleStatus = mergeLiveTurnFromStatus(liveMap, botId, {
    turnId: 'ses-rt-stale:4:4000',
    sessionId,
    turn: 4,
    text: 'STALE STATUS',
  });
  assert.equal(afterStaleStatus, liveMap);
  assert.equal(liveMap[botId].turnId, 'ses-rt-stale:5:5000');
  assert.equal(liveMap[botId].interimText, 'Turn 5 active reply');
});

test('roundtrip: .msg and .subchat-turn never use content-visibility:auto placeholder heights that cause commit-frame bounce', () => {
  const dir = path.dirname(fileURLToPath(import.meta.url));
  const chatCss = fs.readFileSync(path.resolve(dir, '../styles/features/chat.css'), 'utf8');
  const tasksCss = fs.readFileSync(path.resolve(dir, '../styles/features/tasks.css'), 'utf8');
  assert.ok(!chatCss.includes('content-visibility: auto'), 'chat.css .msg must not set content-visibility: auto');
  assert.ok(!chatCss.includes('contain-intrinsic-size'), 'chat.css .msg must not set contain-intrinsic-size');
  assert.ok(!tasksCss.includes('content-visibility: auto'), 'tasks.css .subchat-turn must not set content-visibility: auto');
  assert.ok(!tasksCss.includes('contain-intrinsic-size'), 'tasks.css .subchat-turn must not set contain-intrinsic-size');
});
