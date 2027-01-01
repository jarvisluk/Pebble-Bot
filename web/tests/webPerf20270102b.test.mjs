import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { createSharedSecondTickClock } from '../src/hooks/useSharedSecondTick.ts';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webRoot = path.resolve(__dirname, '..');

test('createSharedSecondTickClock shares one interval across subscribers and stops at zero', () => {
  let now = 1000;
  let hidden = false;
  let nextId = 1;
  const intervals = new Map();
  const visListeners = new Set();
  let setIntervalCalls = 0;
  let clearIntervalCalls = 0;

  const clock = createSharedSecondTickClock(
    {
      now: () => now,
      setInterval: (cb) => {
        setIntervalCalls += 1;
        const id = nextId++;
        intervals.set(id, cb);
        return id;
      },
      clearInterval: (id) => {
        clearIntervalCalls += 1;
        intervals.delete(id);
      },
      isHidden: () => hidden,
      addVisibilityListener: (cb) => visListeners.add(cb),
      removeVisibilityListener: (cb) => visListeners.delete(cb),
    },
    1000,
  );

  let ticksA = 0;
  let ticksB = 0;
  const unsubA = clock.subscribe(() => {
    ticksA += 1;
  });
  const unsubB = clock.subscribe(() => {
    ticksB += 1;
  });

  assert.equal(setIntervalCalls, 1);
  assert.equal(intervals.size, 1);
  assert.equal(visListeners.size, 1);
  assert.equal(clock.getSubscriberCount(), 2);
  assert.equal(clock.isRunning(), true);

  now = 2000;
  for (const cb of Array.from(intervals.values())) cb();
  assert.equal(ticksA, 1);
  assert.equal(ticksB, 1);
  assert.equal(clock.getSnapshot(), 2000);

  unsubA();
  assert.equal(clearIntervalCalls, 0);
  assert.equal(intervals.size, 1);
  assert.equal(clock.getSubscriberCount(), 1);

  // Double unsubscribe is a no-op
  unsubA();
  assert.equal(clock.getSubscriberCount(), 1);

  unsubB();
  assert.equal(clearIntervalCalls, 1);
  assert.equal(intervals.size, 0);
  assert.equal(visListeners.size, 0);
  assert.equal(clock.isRunning(), false);
});

test('createSharedSecondTickClock pauses while hidden and emits catch-up tick when visible', () => {
  let now = 5000;
  let hidden = false;
  let nextId = 1;
  const intervals = new Map();
  const visListeners = new Set();

  const clock = createSharedSecondTickClock(
    {
      now: () => now,
      setInterval: (cb) => {
        const id = nextId++;
        intervals.set(id, cb);
        return id;
      },
      clearInterval: (id) => {
        intervals.delete(id);
      },
      isHidden: () => hidden,
      addVisibilityListener: (cb) => visListeners.add(cb),
      removeVisibilityListener: (cb) => visListeners.delete(cb),
    },
    1000,
  );

  let ticks = 0;
  const unsub = clock.subscribe(() => {
    ticks += 1;
  });
  assert.equal(intervals.size, 1);

  hidden = true;
  for (const cb of Array.from(visListeners)) cb();
  assert.equal(intervals.size, 0);
  assert.equal(clock.isRunning(), false);
  assert.equal(ticks, 0);

  // Becoming visible emits catch-up tick and restarts interval
  now = 12000;
  hidden = false;
  for (const cb of Array.from(visListeners)) cb();
  assert.equal(ticks, 1);
  assert.equal(clock.getSnapshot(), 12000);
  assert.equal(intervals.size, 1);
  assert.equal(clock.isRunning(), true);

  unsub();
  assert.equal(intervals.size, 0);
});

test('LiveTurnCard and QueuedTray use shared second tick instead of local setInterval', () => {
  const liveTurnSrc = fs.readFileSync(
    path.join(webRoot, 'src/components/chat/LiveTurnCard.tsx'),
    'utf8',
  );
  const queuedTraySrc = fs.readFileSync(
    path.join(webRoot, 'src/components/chat/QueuedTray.tsx'),
    'utf8',
  );

  assert.match(liveTurnSrc, /useSharedSecondTick\(/);
  assert.doesNotMatch(liveTurnSrc, /window\.setInterval\(tick,\s*1000\)/);
  assert.match(queuedTraySrc, /useSharedSecondTick\(/);
  assert.doesNotMatch(queuedTraySrc, /window\.setInterval\(tick,\s*1000\)/);
});

test('useHubEvents deduplicates concurrent resync_required loadMessages for the same active bot', () => {
  const src = fs.readFileSync(path.join(webRoot, 'src/hooks/useHubEvents.ts'), 'utf8');
  assert.match(src, /export function shouldDispatchResyncRequiredLoad\(/);
  assert.match(src, /resyncMessagesInFlightBotRef/);
  assert.match(src, /shouldDispatchResyncRequiredLoad\(resyncMessagesInFlightBotRef\.current,\s*activeId\)/);
});
