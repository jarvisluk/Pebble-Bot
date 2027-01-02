import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  startDeadlineCountdown,
  startVisibilityAwarePoll,
} from '../src/lib/timerLifecycleCore.ts';

const __dirname = dirname(fileURLToPath(import.meta.url));
const webRoot = dirname(__dirname);

function createFakeEnv(startNowMs = 1_000_000) {
  let nowMs = startNowMs;
  let hidden = false;
  let nextTimerId = 1;
  const intervals = new Map();
  const visListeners = new Set();

  return {
    env: {
      now: () => nowMs,
      isHidden: () => hidden,
      setInterval: (cb, ms) => {
        const id = nextTimerId++;
        intervals.set(id, { cb, ms });
        return id;
      },
      clearInterval: (id) => {
        intervals.delete(id);
      },
      addVisibilityListener: (cb) => {
        visListeners.add(cb);
      },
      removeVisibilityListener: (cb) => {
        visListeners.delete(cb);
      },
    },
    advance(ms) {
      nowMs += ms;
    },
    setHidden(nextHidden) {
      hidden = nextHidden;
      for (const cb of Array.from(visListeners)) cb();
    },
    fireIntervals() {
      for (const entry of Array.from(intervals.values())) entry.cb();
    },
    intervalCount: () => intervals.size,
    listenerCount: () => visListeners.size,
    lastIntervalMs: () => Array.from(intervals.values())[0]?.ms ?? null,
  };
}

test('StageBrowserPane gates mount effect on active and uses startVisibilityAwarePoll', () => {
  const src = readFileSync(
    join(webRoot, 'src/components/stage/StageBrowserPane.tsx'),
    'utf8',
  );
  assert.match(src, /import\s*\{[^}]*createBrowserTimerLifecycleEnv[^}]*\}\s*from\s*'\.\.\/\.\.\/lib\/timerLifecycleCore'/);
  assert.match(src, /import\s*\{[^}]*startVisibilityAwarePoll[^}]*\}\s*from\s*'\.\.\/\.\.\/lib\/timerLifecycleCore'/);
  assert.match(
    src,
    /useEffect\(\(\)\s*=>\s*\{\s*if\s*\(!active\)\s*return;\s*void ensureSession\(false\);\s*void loadDiscovery\(false\);\s*\},\s*\[active,\s*ensureSession,\s*loadDiscovery\]\);/,
  );
  assert.match(src, /startVisibilityAwarePoll\(\{/);
  assert.match(src, /createBrowserTimerLifecycleEnv\(\)/);
  assert.doesNotMatch(src, /window\.setInterval\(/);
  assert.doesNotMatch(src, /window\.clearInterval\(/);
});

test('CacheWindowsCard uses startVisibilityAwarePoll and inFlightRef re-entry guard', () => {
  const src = readFileSync(
    join(webRoot, 'src/components/settings/CacheWindowsCard.tsx'),
    'utf8',
  );
  assert.match(src, /import\s*\{[^}]*createBrowserTimerLifecycleEnv[^}]*\}\s*from\s*'\.\.\/\.\.\/lib\/timerLifecycleCore'/);
  assert.match(src, /import\s*\{[^}]*startVisibilityAwarePoll[^}]*\}\s*from\s*'\.\.\/\.\.\/lib\/timerLifecycleCore'/);
  assert.match(src, /const\s+inFlightRef\s*=\s*useRef\(false\);/);
  assert.match(src, /if\s*\(inFlightRef\.current\)\s*return;\s*inFlightRef\.current\s*=\s*true;/);
  assert.match(src, /finally\s*\{\s*inFlightRef\.current\s*=\s*false;/);
  assert.match(src, /startVisibilityAwarePoll\(\{\s*intervalMs:\s*4000,/);
  assert.match(src, /createBrowserTimerLifecycleEnv\(\)/);
  assert.doesNotMatch(src, /window\.setInterval\(/);
  assert.doesNotMatch(src, /window\.clearInterval\(/);
});

test('HostDisconnectBanner uses startVisibilityAwarePoll and inFlightRef re-entry guard', () => {
  const src = readFileSync(
    join(webRoot, 'src/components/HostDisconnectBanner.tsx'),
    'utf8',
  );
  assert.match(src, /import\s*\{[^}]*createBrowserTimerLifecycleEnv[^}]*\}\s*from\s*'\.\.\/lib\/timerLifecycleCore'/);
  assert.match(src, /import\s*\{[^}]*startVisibilityAwarePoll[^}]*\}\s*from\s*'\.\.\/lib\/timerLifecycleCore'/);
  assert.match(src, /const\s+inFlightRef\s*=\s*useRef\(false\);/);
  assert.match(src, /if\s*\(inFlightRef\.current\)\s*return;\s*inFlightRef\.current\s*=\s*true;/);
  assert.match(src, /finally\s*\{\s*inFlightRef\.current\s*=\s*false;/);
  assert.match(src, /startVisibilityAwarePoll\(\{\s*intervalMs:\s*8000,/);
  assert.match(src, /createBrowserTimerLifecycleEnv\(\)/);
  assert.doesNotMatch(src, /window\.setInterval\(/);
  assert.doesNotMatch(src, /window\.clearInterval\(/);
});

test('MeshInviteCard uses startDeadlineCountdown instead of raw interval and visibility listener', () => {
  const src = readFileSync(
    join(webRoot, 'src/components/settings/MeshInviteCard.tsx'),
    'utf8',
  );
  assert.match(src, /import\s*\{[^}]*createBrowserTimerLifecycleEnv[^}]*\}\s*from\s*'\.\.\/\.\.\/lib\/timerLifecycleCore'/);
  assert.match(src, /import\s*\{[^}]*startDeadlineCountdown[^}]*\}\s*from\s*'\.\.\/\.\.\/lib\/timerLifecycleCore'/);
  assert.match(src, /if\s*\(!Number\.isFinite\(expAt\)\)\s*return;/);
  assert.match(src, /startDeadlineCountdown\(\{\s*deadlineMs:\s*expAt,\s*intervalMs:\s*1000,/);
  assert.match(src, /createBrowserTimerLifecycleEnv\(\)/);
  assert.doesNotMatch(src, /window\.setInterval\(/);
  assert.doesNotMatch(src, /window\.clearInterval\(/);
  assert.doesNotMatch(src, /addEventListener\('visibilitychange'/);
  assert.doesNotMatch(src, /removeEventListener\('visibilitychange'/);
});

test('startVisibilityAwarePoll skips hidden ticks, catches up on resume, and guards in-flight overlap', async () => {
  const fake = createFakeEnv(1000);
  let started = 0;
  let inFlight = false;
  let resolveCurrent = null;

  const trigger = () => {
    if (inFlight) return;
    inFlight = true;
    started += 1;
    void new Promise((resolve) => {
      resolveCurrent = resolve;
    }).finally(() => {
      inFlight = false;
    });
  };

  const stop = startVisibilityAwarePoll({
    intervalMs: 4000,
    env: fake.env,
    onPoll: trigger,
  });

  assert.equal(fake.intervalCount(), 1);
  assert.equal(fake.listenerCount(), 1);
  assert.equal(fake.lastIntervalMs(), 4000);

  // First tick starts request
  fake.fireIntervals();
  assert.equal(started, 1);

  // Second tick while first is still in flight must be skipped by guard
  fake.fireIntervals();
  assert.equal(started, 1);

  // Finish first request
  resolveCurrent?.();
  await Promise.resolve();
  await Promise.resolve();

  // Hidden ticks must not trigger requests
  fake.setHidden(true);
  fake.fireIntervals();
  fake.fireIntervals();
  assert.equal(started, 1);

  // Becoming visible catches up immediately
  fake.setHidden(false);
  assert.equal(started, 2);

  // Stop cleans up timer and listener and is idempotent
  stop();
  stop();
  assert.equal(fake.intervalCount(), 0);
  assert.equal(fake.listenerCount(), 0);
  fake.fireIntervals();
  fake.setHidden(false);
  assert.equal(started, 2);
});

test('startDeadlineCountdown skips expired deadlines and auto-cleans timer and visibility listener on expiry', () => {
  const expiredFake = createFakeEnv(50_000);
  const expiredRemaining = [];
  let expiredCalls = 0;

  const stopExpired = startDeadlineCountdown({
    deadlineMs: 49_000,
    intervalMs: 1000,
    env: expiredFake.env,
    onRemaining: (rem) => expiredRemaining.push(rem),
    onExpire: () => { expiredCalls += 1; },
  });

  assert.deepEqual(expiredRemaining, [0]);
  assert.equal(expiredCalls, 1);
  assert.equal(expiredFake.intervalCount(), 0);
  assert.equal(expiredFake.listenerCount(), 0);
  stopExpired();

  const liveFake = createFakeEnv(10_000);
  const liveRemaining = [];
  let liveExpired = 0;

  const stopLive = startDeadlineCountdown({
    deadlineMs: 13_000,
    intervalMs: 1000,
    env: liveFake.env,
    onRemaining: (rem) => liveRemaining.push(rem),
    onExpire: () => { liveExpired += 1; },
  });

  assert.deepEqual(liveRemaining, [3]);
  assert.equal(liveFake.intervalCount(), 1);
  assert.equal(liveFake.listenerCount(), 1);

  liveFake.setHidden(true);
  liveFake.advance(3000);
  liveFake.fireIntervals();
  assert.deepEqual(liveRemaining, [3]);
  assert.equal(liveExpired, 0);

  liveFake.setHidden(false);
  assert.deepEqual(liveRemaining, [3, 0]);
  assert.equal(liveExpired, 1);
  assert.equal(liveFake.intervalCount(), 0);
  assert.equal(liveFake.listenerCount(), 0);

  liveFake.advance(2000);
  liveFake.fireIntervals();
  liveFake.setHidden(false);
  assert.deepEqual(liveRemaining, [3, 0]);
  assert.equal(liveExpired, 1);
  stopLive();
});
