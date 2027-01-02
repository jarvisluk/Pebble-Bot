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

test('startDeadlineCountdown skips scheduling when already expired', () => {
  const fake = createFakeEnv(10_000);
  const remaining = [];
  let expiredCount = 0;

  const stop = startDeadlineCountdown({
    deadlineMs: 10_000,
    env: fake.env,
    onRemaining: (rem) => remaining.push(rem),
    onExpire: () => { expiredCount += 1; },
  });

  assert.deepEqual(remaining, [0]);
  assert.equal(expiredCount, 1);
  assert.equal(fake.intervalCount(), 0);
  assert.equal(fake.listenerCount(), 0);

  // Idempotent stop
  stop();
  stop();
  assert.equal(expiredCount, 1);
});

test('startDeadlineCountdown stops interval and listener immediately upon expiry', () => {
  const fake = createFakeEnv(10_000);
  const remaining = [];
  let expiredCount = 0;

  const stop = startDeadlineCountdown({
    deadlineMs: 12_000,
    intervalMs: 1000,
    env: fake.env,
    onRemaining: (rem) => remaining.push(rem),
    onExpire: () => { expiredCount += 1; },
  });

  assert.deepEqual(remaining, [2]);
  assert.equal(expiredCount, 0);
  assert.equal(fake.intervalCount(), 1);
  assert.equal(fake.listenerCount(), 1);
  assert.equal(fake.lastIntervalMs(), 1000);

  fake.advance(1000);
  fake.fireIntervals();
  assert.deepEqual(remaining, [2, 1]);
  assert.equal(expiredCount, 0);
  assert.equal(fake.intervalCount(), 1);

  fake.advance(1000);
  fake.fireIntervals();
  assert.deepEqual(remaining, [2, 1, 0]);
  assert.equal(expiredCount, 1);
  assert.equal(fake.intervalCount(), 0);
  assert.equal(fake.listenerCount(), 0);

  // Further ticks or visibility changes must not fire again
  fake.advance(5000);
  fake.fireIntervals();
  fake.setHidden(false);
  assert.deepEqual(remaining, [2, 1, 0]);
  assert.equal(expiredCount, 1);

  stop();
});

test('startDeadlineCountdown pauses ticks while hidden and catches up immediately on visibility resume', () => {
  const fake = createFakeEnv(10_000);
  const remaining = [];
  let expiredCount = 0;

  const stop = startDeadlineCountdown({
    deadlineMs: 15_000,
    intervalMs: 1000,
    env: fake.env,
    onRemaining: (rem) => remaining.push(rem),
    onExpire: () => { expiredCount += 1; },
  });

  assert.deepEqual(remaining, [5]);

  fake.setHidden(true);
  fake.advance(2000);
  fake.fireIntervals();
  // Hidden tick must be skipped
  assert.deepEqual(remaining, [5]);
  assert.equal(fake.intervalCount(), 1);

  // Resume visible while still active -> immediate catch-up tick
  fake.setHidden(false);
  assert.deepEqual(remaining, [5, 3]);
  assert.equal(expiredCount, 0);
  assert.equal(fake.intervalCount(), 1);

  // Hide again and let deadline elapse -> resume visible triggers expire & teardown
  fake.setHidden(true);
  fake.advance(4000);
  fake.fireIntervals();
  assert.deepEqual(remaining, [5, 3]);
  fake.setHidden(false);
  assert.deepEqual(remaining, [5, 3, 0]);
  assert.equal(expiredCount, 1);
  assert.equal(fake.intervalCount(), 0);
  assert.equal(fake.listenerCount(), 0);

  stop();
});

test('startVisibilityAwarePoll skips when hidden and polls immediately on resume', () => {
  const fake = createFakeEnv(1000);
  let polls = 0;

  const stop = startVisibilityAwarePoll({
    intervalMs: 1200,
    env: fake.env,
    onPoll: () => { polls += 1; },
  });

  assert.equal(fake.intervalCount(), 1);
  assert.equal(fake.listenerCount(), 1);
  assert.equal(fake.lastIntervalMs(), 1200);

  fake.fireIntervals();
  assert.equal(polls, 1);

  fake.setHidden(true);
  fake.fireIntervals();
  fake.fireIntervals();
  assert.equal(polls, 1);

  fake.setHidden(false);
  assert.equal(polls, 2);

  stop();
  assert.equal(fake.intervalCount(), 0);
  assert.equal(fake.listenerCount(), 0);
  fake.fireIntervals();
  fake.setHidden(false);
  assert.equal(polls, 2);

  // Idempotent stop
  stop();
});

test('LanJoinApprovalModal and HostMaintenanceSection wire timerLifecycleCore', () => {
  const modalSrc = readFileSync(
    join(webRoot, 'src/components/LanJoinApprovalModal.tsx'),
    'utf8',
  );
  assert.match(modalSrc, /startDeadlineCountdown\(/);
  assert.match(modalSrc, /createBrowserTimerLifecycleEnv\(/);
  assert.doesNotMatch(modalSrc, /window\.setInterval\(tick,\s*1000\)/);

  const maintSrc = readFileSync(
    join(webRoot, 'src/components/settings/HostMaintenanceSection.tsx'),
    'utf8',
  );
  assert.match(maintSrc, /startVisibilityAwarePoll\(/);
  assert.match(maintSrc, /intervalMs:\s*1200/);
  assert.match(maintSrc, /createBrowserTimerLifecycleEnv\(/);
});

test('SystemAlertsBanner covers all 6 alert codes and action/i18n keys', () => {
  const bannerSrc = readFileSync(
    join(webRoot, 'src/components/SystemAlertsBanner.tsx'),
    'utf8',
  );

  const expectedCases = [
    ['project_diverged', 'systemAlertProjectDiverged', 'systemAlertActionProjects'],
    ['project_sync_failed', 'systemAlertProjectSyncFailed', 'systemAlertActionProjects'],
    ['model_quota_warning', 'systemAlertModelQuotaWarn', 'systemAlertActionQuota'],
    ['file_conflict', 'systemAlertFileConflict', 'systemAlertActionConflicts'],
    ['vault_conflict', 'systemAlertVaultConflict', 'systemAlertActionVault'],
    ['update_rollback', 'systemAlertUpdateRollback', 'systemAlertActionUpdates'],
  ];

  for (const [code, msgKey, actionKey] of expectedCases) {
    assert.match(bannerSrc, new RegExp(`case '${code}':`), `missing alert code case: ${code}`);
    assert.match(bannerSrc, new RegExp(`'${msgKey}'`), `missing message key: ${msgKey}`);
    assert.match(bannerSrc, new RegExp(`'${actionKey}'`), `missing action key: ${actionKey}`);
  }
  assert.match(bannerSrc, /'systemAlertModelQuotaPaused'/);
  assert.match(bannerSrc, /'systemAlertActionResolve'/);

  const requiredKeys = [
    'systemAlertProjectDiverged',
    'systemAlertProjectSyncFailed',
    'systemAlertModelQuotaPaused',
    'systemAlertModelQuotaWarn',
    'systemAlertFileConflict',
    'systemAlertVaultConflict',
    'systemAlertUpdateRollback',
    'systemAlertActionProjects',
    'systemAlertActionQuota',
    'systemAlertActionConflicts',
    'systemAlertActionVault',
    'systemAlertActionUpdates',
    'systemAlertActionResolve',
    'systemAlertBannerTitleMulti',
    'systemAlertDismiss',
  ];

  const locales = ['en', 'zh-CN', 'zh-TW', 'ja', 'ko', 'de', 'es', 'fr', 'ru'];
  for (const locale of locales) {
    const src = readFileSync(join(webRoot, `src/lib/i18n/${locale}.ts`), 'utf8');
    for (const key of requiredKeys) {
      assert.match(src, new RegExp(`\\b${key}:`), `missing ${key} in locale ${locale}`);
    }
  }
});
