import assert from 'node:assert/strict';
import test from 'node:test';
import { computeBucketAnalytics, sampleQuotaAnalytics } from './quotaAnalytics.ts';

const stubT = (key, vars) => (vars ? `${key}:${JSON.stringify(vars)}` : key);

test('computeBucketAnalytics strips pre-reset 0% V-dip when quota reset to 100% with omitted resetAt', () => {
  const nowMs = Date.parse('2026-12-21T07:40:00Z');
  const bucket = {
    id: '3p-weekly',
    label: 'Weekly Limit Remaining',
    window: 'weekly',
    windowMinutes: 10080,
    remainingPercent: 100,
    history: [
      { ts: '2026-12-18T13:05:12Z', remainingPercent: 0 },
      { ts: '2026-12-18T16:19:31Z', remainingPercent: 0 },
      { ts: '2026-12-19T04:20:53Z', remainingPercent: 100 },
      { ts: '2026-12-21T07:39:24Z', remainingPercent: 100 },
    ],
  };

  const analytics = computeBucketAnalytics(bucket, 'agy', undefined, 'Claude and GPT models', stubT, nowMs);
  assert.ok(analytics);
  assert.equal(analytics.rem, 100);
  assert.equal(analytics.used, 0);
  // Idle 100% rolling window starts at now and projects across full upcoming window.
  assert.equal(analytics.cycleStartMs, nowMs);
  assert.equal(analytics.elapsedFrac, 0.02);
  for (const pt of analytics.points) {
    assert.equal(pt.y, 100, `expected flat 100% curve without V-dip, got point ${JSON.stringify(pt)}`);
  }
  const midSample = sampleQuotaAnalytics(analytics, 0.5);
  assert.equal(midSample.valuePct, 100);
  assert.equal(midSample.isProjected, true);
});

test('computeBucketAnalytics strictly drops history points before cycleStart instead of clamping to x=0.005', () => {
  const cycleStartMs = Date.parse('2026-12-21T10:00:00Z');
  const resetAt = new Date(cycleStartMs + 300 * 60000).toISOString();
  const nowMs = cycleStartMs + 150 * 60000; // 50% elapsed
  const bucket = {
    id: 'g-5h',
    label: 'Five Hour Limit Remaining',
    window: '5h',
    windowMinutes: 300,
    remainingPercent: 80,
    resetAt,
    history: [
      // 2 minutes before cycleStart (end of previous cycle at 0%)
      { ts: new Date(cycleStartMs - 2 * 60000).toISOString(), remainingPercent: 0 },
      // Valid in-cycle points: 92% -> 80%
      { ts: new Date(cycleStartMs + 60 * 60000).toISOString(), remainingPercent: 92 },
      { ts: new Date(cycleStartMs + 120 * 60000).toISOString(), remainingPercent: 84 },
    ],
  };

  const analytics = computeBucketAnalytics(bucket, 'agy', undefined, 'Gemini Models', stubT, nowMs);
  assert.ok(analytics);
  assert.equal(analytics.points.length, 4);
  assert.deepEqual(
    analytics.points.map((p) => ({ x: Number(p.x.toFixed(3)), y: p.y })),
    [
      { x: 0, y: 100 },
      { x: 0.2, y: 92 },
      { x: 0.4, y: 84 },
      { x: 0.5, y: 80 },
    ],
  );
});

test('computeBucketAnalytics clamps minor floating-point upward jitter monotonically within a cycle', () => {
  const cycleStartMs = Date.parse('2026-12-21T00:00:00Z');
  const resetAt = new Date(cycleStartMs + 300 * 60000).toISOString();
  const nowMs = cycleStartMs + 180 * 60000;
  const bucket = {
    id: 'codex-5h',
    label: '5-Hour Limit',
    window: '5h',
    windowMinutes: 300,
    remainingPercent: 70,
    resetAt,
    history: [
      { ts: new Date(cycleStartMs + 60 * 60000).toISOString(), remainingPercent: 85 },
      { ts: new Date(cycleStartMs + 90 * 60000).toISOString(), remainingPercent: 85.4 }, // +0.4% rounding jitter
      { ts: new Date(cycleStartMs + 120 * 60000).toISOString(), remainingPercent: 69.7 }, // -0.3% below final 70%
    ],
  };

  const analytics = computeBucketAnalytics(bucket, 'codex', 'pro', 'Codex', stubT, nowMs);
  assert.ok(analytics);
  for (let i = 1; i < analytics.points.length; i += 1) {
    assert.ok(
      analytics.points[i].y <= analytics.points[i - 1].y,
      `expected monotonic non-increasing curve, got ${JSON.stringify(analytics.points)}`,
    );
  }
  assert.equal(analytics.points[analytics.points.length - 1].y, 70);
});
