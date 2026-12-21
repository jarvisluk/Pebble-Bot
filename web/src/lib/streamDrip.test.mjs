import assert from 'node:assert/strict';
import test from 'node:test';
import { advanceDripText, computeDripStep, shouldBypassDripAnimation } from './streamDrip.ts';

test('computeDripStep returns 0 for empty backlog', () => {
  assert.deepEqual(computeDripStep(0, 16.67, 0.5), { count: 0, nextCarry: 0 });
});

test('computeDripStep accelerates smoothly when backlog grows', () => {
  const normal = computeDripStep(10, 16.67, 0, 54);
  const medium = computeDripStep(50, 16.67, 0, 54);
  const burst = computeDripStep(200, 16.67, 0, 54);
  assert.ok(medium.count >= normal.count, 'medium backlog should not drain slower than normal');
  assert.ok(burst.count > medium.count, 'large burst backlog should accelerate catch-up');
});

test('advanceDripText flushes immediately when inactive or reducedMotion', () => {
  const inactive = advanceDripText('Hel', 'Hello world!', 16.67, 0, {
    isActive: false,
    reducedMotion: false,
  });
  assert.equal(inactive.displayed, 'Hello world!');
  assert.equal(inactive.done, true);

  const reduced = advanceDripText('Hel', 'Hello world!', 16.67, 0, {
    isActive: true,
    reducedMotion: true,
  });
  assert.equal(reduced.displayed, 'Hello world!');
  assert.equal(reduced.done, true);
});

test('advanceDripText resets cleanly on non-prefix target and preserves surrogate pairs', () => {
  const reset = advanceDripText('Old text', 'New', 16.67, 0.4, {
    isActive: true,
    reducedMotion: false,
  });
  assert.equal(reset.displayed, 'New');
  assert.equal(reset.done, true);

  const emojiTarget = 'Hi 😀 ok';
  const step = advanceDripText('Hi ', emojiTarget, 20, 0, {
    isActive: true,
    reducedMotion: false,
    baseCharsPerSec: 54,
  });
  assert.ok(step.displayed === 'Hi ' || step.displayed.startsWith('Hi 😀'), 'must not split surrogate pair');
});

test('shouldBypassDripAnimation flushes when document is hidden or reducedMotion is active', () => {
  assert.equal(shouldBypassDripAnimation(false, false), false);
  assert.equal(shouldBypassDripAnimation(true, false), true);
  assert.equal(shouldBypassDripAnimation(false, true), true);
  assert.equal(shouldBypassDripAnimation(true, true), true);
});
