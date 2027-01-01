import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  APPROVAL_EXPIRY_POLL_MS,
  isApprovalExpiryElapsed,
  parseApprovalExpiryMs,
  startApprovalExpiryClock,
} from '../src/lib/approvalExpiryCore.ts';

const __dirname = dirname(fileURLToPath(import.meta.url));
const webRoot = dirname(__dirname);

function createFakeEnv(startNowMs) {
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

test('parseApprovalExpiryMs and isApprovalExpiryElapsed handle valid, missing, and invalid dates', () => {
  assert.equal(parseApprovalExpiryMs(undefined), null);
  assert.equal(parseApprovalExpiryMs('not-a-date'), null);
  const ts = Date.parse('2027-01-02T00:05:00.000Z');
  assert.equal(parseApprovalExpiryMs('2027-01-02T00:05:00.000Z'), ts);
  assert.equal(isApprovalExpiryElapsed(undefined, ts), false);
  assert.equal(isApprovalExpiryElapsed('2027-01-02T00:05:00.000Z', ts - 1), false);
  assert.equal(isApprovalExpiryElapsed('2027-01-02T00:05:00.000Z', ts), true);
  assert.equal(isApprovalExpiryElapsed('2027-01-02T00:05:00.000Z', ts + 5000), true);
});

test('startApprovalExpiryClock schedules nothing when expiresAt is absent or invalid', () => {
  const fake = createFakeEnv(1_000_000);
  const ticks = [];
  const stopMissing = startApprovalExpiryClock({
    expiresAt: undefined,
    env: fake.env,
    onTick: (ts) => ticks.push(ts),
  });
  const stopInvalid = startApprovalExpiryClock({
    expiresAt: 'invalid',
    env: fake.env,
    onTick: (ts) => ticks.push(ts),
  });

  assert.deepEqual(ticks, []);
  assert.equal(fake.intervalCount(), 0);
  assert.equal(fake.listenerCount(), 0);
  stopMissing();
  stopInvalid();
});

test('startApprovalExpiryClock emits immediate tick and skips timer when already expired', () => {
  const expMs = Date.parse('2027-01-02T00:00:00.000Z');
  const fake = createFakeEnv(expMs + 1000);
  const ticks = [];
  const stop = startApprovalExpiryClock({
    expiresAt: '2027-01-02T00:00:00.000Z',
    env: fake.env,
    onTick: (ts) => ticks.push(ts),
  });

  assert.deepEqual(ticks, [expMs + 1000]);
  assert.equal(fake.intervalCount(), 0);
  assert.equal(fake.listenerCount(), 0);
  stop();
});

test('startApprovalExpiryClock pauses while hidden, catches up on visible, and stops once expired', () => {
  const start = Date.parse('2027-01-02T00:00:00.000Z');
  const expIso = '2027-01-02T00:01:00.000Z';
  const fake = createFakeEnv(start);
  const ticks = [];

  const stop = startApprovalExpiryClock({
    expiresAt: expIso,
    env: fake.env,
    onTick: (ts) => ticks.push(ts),
  });

  assert.equal(ticks.length, 1);
  assert.equal(fake.intervalCount(), 1);
  assert.equal(fake.listenerCount(), 1);
  assert.equal(fake.lastIntervalMs(), APPROVAL_EXPIRY_POLL_MS);

  // Hidden tab skips interval ticks.
  fake.setHidden(true);
  fake.advance(15_000);
  fake.fireIntervals();
  assert.equal(ticks.length, 1);

  // Returning visible emits a catch-up tick without expiring yet.
  fake.setHidden(false);
  assert.equal(ticks.length, 2);
  assert.equal(ticks[1], start + 15_000);
  assert.equal(fake.intervalCount(), 1);
  assert.equal(fake.listenerCount(), 1);

  // Advancing past expiry emits final tick and tears down interval + listener.
  fake.advance(45_000);
  fake.fireIntervals();
  assert.equal(ticks.length, 3);
  assert.equal(ticks[2], start + 60_000);
  assert.equal(fake.intervalCount(), 0);
  assert.equal(fake.listenerCount(), 0);

  // Idempotent cleanup after auto-stop.
  stop();
  assert.equal(fake.intervalCount(), 0);
  assert.equal(fake.listenerCount(), 0);
});

test('startApprovalExpiryClock cleanup is idempotent before expiry', () => {
  const start = Date.parse('2027-01-02T00:00:00.000Z');
  const fake = createFakeEnv(start);
  const stop = startApprovalExpiryClock({
    expiresAt: '2027-01-02T00:05:00.000Z',
    env: fake.env,
    onTick: () => {},
  });

  assert.equal(fake.intervalCount(), 1);
  assert.equal(fake.listenerCount(), 1);
  stop();
  stop();
  assert.equal(fake.intervalCount(), 0);
  assert.equal(fake.listenerCount(), 0);
});

test('source contracts: test runner discovers web/tests and ApprovalCard memoizes derived data', () => {
  const testRunnerSrc = readFileSync(join(webRoot, 'scripts/test.mjs'), 'utf8');
  assert.match(testRunnerSrc, /'tests'/);
  assert.match(testRunnerSrc, /existsSync/);

  const approvalSrc = readFileSync(join(webRoot, 'src/components/ApprovalCard.tsx'), 'utf8');
  assert.match(approvalSrc, /startApprovalExpiryClock/);
  assert.doesNotMatch(approvalSrc, /window\.setInterval\(\(\) => setNowMs/);
  assert.match(approvalSrc, /useMemo\(\(\) => resolveApprovalActions\(approval, t\)/);
  assert.match(approvalSrc, /useMemo\(\(\) => extractWorkspaceAuthDetails\(approval\)/);
  assert.match(approvalSrc, /useMemo\(\(\) => extractUpdateApprovalDetails\(approval\)/);
  assert.match(approvalSrc, /useMemo\(\(\) => hasApprovalRawInput\(approval\.rawInput\)/);
  assert.match(approvalSrc, /formatApprovalRawInput\(approval\.rawInput\)/);
});
