import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';

import {
  computeBucketAnalytics,
  sampleQuotaAnalytics,
} from './quotaAnalytics.ts';
import { orderMessagesForDisplay } from './chatTimeline.ts';
import { dedupeAndNameFiles } from './composerFiles.ts';

function benchMs(fn, iterations, warmup = 10) {
  for (let w = 0; w < warmup; w += 1) fn(w);
  const t0 = performance.now();
  for (let i = 0; i < iterations; i += 1) fn(i);
  return performance.now() - t0;
}

// ---------------------------------------------------------------------------
// 1. Baseline reference: quotaAnalytics.ts
// ---------------------------------------------------------------------------

const QUOTA_RESET_JUMP_PCT = 1.5;
const FUTURE_CLOCK_SKEW_MS = 5 * 60 * 1000;

function baselineSanitizeHistory(history, rem) {
  if (!Array.isArray(history) || history.length === 0) return [];
  const parsed = [];
  let outOfOrder = false;
  for (const h of history) {
    const tsMs = Date.parse(h.ts);
    if (Number.isNaN(tsMs) || typeof h.remainingPercent !== 'number' || Number.isNaN(h.remainingPercent)) {
      continue;
    }
    const pct = Math.max(0, Math.min(100, h.remainingPercent));
    if (parsed.length > 0 && tsMs < parsed[parsed.length - 1].tsMs) outOfOrder = true;
    parsed.push({ tsMs, pct });
  }
  if (parsed.length === 0) return [];
  if (outOfOrder) parsed.sort((a, b) => a.tsMs - b.tsMs);
  let cutIdx = 0;
  let minSinceCut = parsed[0].pct;
  for (let i = 1; i < parsed.length; i += 1) {
    const cur = parsed[i].pct;
    const prev = parsed[i - 1].pct;
    if (cur - prev >= QUOTA_RESET_JUMP_PCT || cur - minSinceCut >= QUOTA_RESET_JUMP_PCT) {
      cutIdx = i;
      minSinceCut = cur;
    } else if (cur < minSinceCut) {
      minSinceCut = cur;
    }
  }
  const sliced = parsed.slice(cutIdx);
  let minHist = sliced[0].pct;
  for (let i = 1; i < sliced.length; i += 1) {
    if (sliced[i].pct < minHist) minHist = sliced[i].pct;
  }
  const lastHist = sliced[sliced.length - 1].pct;
  if (rem - lastHist >= QUOTA_RESET_JUMP_PCT || rem - minHist >= QUOTA_RESET_JUMP_PCT) return [];
  return sliced;
}

function baselineComputeBucketAnalytics(b, harnessId, plan, groupName, t, nowMs) {
  if (b.disabled || typeof b.remainingPercent !== 'number') return null;
  const rem = Math.max(0, Math.min(100, b.remainingPercent));
  const used = Math.max(0, Math.min(100, 100 - rem));
  const windowMinutes = typeof b.windowMinutes === 'number' && b.windowMinutes > 0 ? b.windowMinutes : 10080;
  const windowMs = windowMinutes * 60000;
  let cleanHist = baselineSanitizeHistory(b.history, rem);
  let hasExplicitReset = false;
  let cycleEndMs = nowMs + windowMs * 0.5;
  if (b.resetAt) {
    const parsed = Date.parse(b.resetAt);
    if (!Number.isNaN(parsed)) {
      cycleEndMs = parsed;
      hasExplicitReset = true;
    }
  }
  if (!hasExplicitReset) {
    cleanHist = cleanHist.filter((pt) => pt.tsMs >= nowMs - windowMs && pt.tsMs <= nowMs + FUTURE_CLOCK_SKEW_MS);
    if (rem >= 99.9) cycleEndMs = nowMs + windowMs;
    else if (cleanHist.length > 0 && cleanHist[0].tsMs < nowMs) {
      const inferredStart = Math.max(nowMs - windowMs, Math.min(cleanHist[0].tsMs, nowMs - windowMs * 0.5));
      cycleEndMs = inferredStart + windowMs;
    }
  }
  const cycleStartMs = cycleEndMs - windowMs;
  const elapsedMs = Math.max(windowMs * 0.02, Math.min(windowMs, nowMs - cycleStartMs));
  const elapsedFrac = Math.max(0.02, Math.min(1, elapsedMs / windowMs));
  const remainingCycleMs = Math.max(0, cycleEndMs - nowMs);
  const uniformRem = Math.max(0, Math.min(100, (1 - elapsedFrac) * 100));
  let willExhaustEarly = false;
  let depleteFrac = 1;
  let depleteEtaText = t('quotaChartAmple');
  if (rem <= 0.5) {
    willExhaustEarly = true;
    depleteFrac = elapsedFrac;
    depleteEtaText = t('quotaChartDepleted');
  } else if (used >= 1) {
    const projectedDepleteMs = (rem / used) * elapsedMs;
    const totalBurnFrac = elapsedFrac + projectedDepleteMs / windowMs;
    if (projectedDepleteMs < remainingCycleMs) {
      willExhaustEarly = true;
      depleteFrac = Math.max(elapsedFrac, Math.min(1, totalBurnFrac));
      depleteEtaText = t('quotaChartDepleteIn', { time: `${Math.max(1, Math.round(projectedDepleteMs / 60000))}m` });
    } else {
      depleteFrac = 1;
      depleteEtaText = t('quotaChartLastsCycle');
    }
  }
  const pts = [{ x: 0, y: 100 }];
  for (const h of cleanHist) {
    if (h.tsMs < cycleStartMs || h.tsMs > nowMs + FUTURE_CLOCK_SKEW_MS) continue;
    const rawFx = (h.tsMs - cycleStartMs) / windowMs;
    if (rawFx < 0) continue;
    const fx = Math.max(0.005, Math.min(elapsedFrac, rawFx));
    const prev = pts[pts.length - 1];
    const fy = Math.min(prev.y, Math.max(rem, h.pct));
    if (fx - prev.x >= 0.005 || Math.abs(fy - prev.y) >= 0.5) pts.push({ x: fx, y: fy });
  }
  const last = pts[pts.length - 1];
  if (pts.length === 1 || Math.abs(elapsedFrac - last.x) > 0.005 || Math.abs(rem - last.y) > 0.2) {
    pts.push({ x: elapsedFrac, y: rem });
  } else {
    pts[pts.length - 1] = { x: elapsedFrac, y: rem };
  }
  return { rem, used, windowMinutes, cycleStartMs, windowMs, elapsedFrac, uniformRem, willExhaustEarly, depleteFrac, depleteEtaText, points: pts };
}

function baselineSampleQuotaAnalytics(a, rawFrac) {
  const f = Math.max(0, Math.min(1, rawFrac));
  const uniformPct = Math.max(0, Math.min(100, (1 - f) * 100));
  const timeMs = a.cycleStartMs + f * a.windowMs;
  if (f <= a.elapsedFrac + 0.0001) {
    const pts = a.points;
    let value = a.rem;
    if (pts.length > 0) {
      const first = pts[0];
      const last = pts[pts.length - 1];
      if (f <= first.x) value = first.y;
      else if (f >= last.x) value = last.y;
      else {
        for (let i = 1; i < pts.length; i += 1) {
          const prev = pts[i - 1];
          const cur = pts[i];
          if (f <= cur.x) {
            const span = cur.x - prev.x;
            const t = span > 0.00001 ? (f - prev.x) / span : 0;
            value = prev.y + (cur.y - prev.y) * t;
            break;
          }
        }
      }
    }
    return { frac: f, valuePct: Math.max(0, Math.min(100, value)), uniformPct, isProjected: false, timeMs };
  }
  const last = a.points[a.points.length - 1] || { x: a.elapsedFrac, y: a.rem };
  const projEndX = a.depleteFrac;
  const projEndY = a.willExhaustEarly ? 0 : Math.max(0, 100 - a.used / Math.max(0.02, a.elapsedFrac));
  let value = last.y;
  if (a.willExhaustEarly && f >= projEndX) value = 0;
  else if (projEndX > last.x + 0.0001) {
    const t = Math.max(0, Math.min(1, (f - last.x) / (projEndX - last.x)));
    value = last.y + (projEndY - last.y) * t;
  }
  return { frac: f, valuePct: Math.max(0, Math.min(100, value)), uniformPct, isProjected: true, timeMs };
}

// ---------------------------------------------------------------------------
// 2. Baseline reference: chatTimeline.ts orderMessagesForDisplay
// ---------------------------------------------------------------------------

function baselineOrderMessagesForDisplay(messages) {
  if (!messages.some((m) => m.role === 'agent_reply' && (m.turn ?? 0) > 0)) return messages;
  const out = [];
  for (const m of messages) {
    if (m.role === 'agent_reply') {
      const mTurn = m.turn ?? 0;
      const mSession = m.sessionId ?? '';
      if (mTurn <= 0) { out.push(m); continue; }
      let idx = out.length;
      const hasEarlierSameTurn = (beforeIdx) => {
        for (let i = beforeIdx - 1; i >= 0; i -= 1) {
          const item = out[i];
          if (item.role !== 'user' && item.role !== 'assistant' && item.role !== 'stage' && item.role !== 'card' && item.role !== 'bot_out' && item.role !== 'bot_in') return false;
          if (mSession && item.sessionId && item.sessionId !== mSession) return false;
          const itemTurn = item.turn ?? 0;
          if (itemTurn === mTurn && (!mSession || (item.sessionId ?? '') === mSession || item.role === 'user')) return true;
          if (item.role === 'user' && (itemTurn > mTurn || itemTurn === 0)) continue;
          return false;
        }
        return false;
      };
      while (idx > 0) {
        const prev = out[idx - 1];
        const prevTurn = prev.turn ?? 0;
        const prevSession = prev.sessionId ?? '';
        if ((prev.role === 'assistant' || prev.role === 'stage' || prev.role === 'card' || prev.role === 'bot_out' || prev.role === 'bot_in') && prevTurn === mTurn && prevSession === mSession) { idx -= 1; continue; }
        if (prev.role === 'user' && (!mSession || !prevSession || prevSession === mSession)) {
          if (prev.steered) break;
          if (prevTurn > mTurn && (!mSession || prevSession === mSession)) { idx -= 1; continue; }
          if ((prevTurn === mTurn || prevTurn === 0) && hasEarlierSameTurn(idx - 1)) { idx -= 1; continue; }
        }
        break;
      }
      if (idx === out.length) out.push(m);
      else out.splice(idx, 0, m);
    } else {
      out.push(m);
    }
  }
  return out;
}

// ---------------------------------------------------------------------------
// 3. Baseline reference: composerFiles.ts dedupeAndNameFiles
// ---------------------------------------------------------------------------

function baselineDedupeAndNameFiles(files) {
  const seen = new Set();
  const usedNames = new Set();
  const out = [];
  for (const file of files) {
    const key = file.name ? `${file.name}\u0000${file.size}\u0000${file.lastModified ?? 0}` : `blob\u0000${out.length}`;
    if (seen.has(key)) continue;
    seen.add(key);
    let name = file.name || '';
    if (usedNames.has(name)) {
      const dot = name.lastIndexOf('.');
      const base = dot > 0 ? name.slice(0, dot) : name;
      const ext = dot > 0 ? name.slice(dot) : '';
      let n = 2;
      while (usedNames.has(`${base}-${n}${ext}`)) n += 1;
      name = `${base}-${n}${ext}`;
    }
    usedNames.add(name);
    out.push(name === file.name ? file : new File([file], name, { type: file.type, lastModified: file.lastModified }));
  }
  return out;
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

test('R21 quotaAnalytics: computeBucketAnalytics parity, cache invalidation, and >=100x cached speedup', () => {
  const nowMs = Date.parse('2026-12-21T08:00:00Z');
  const history = Array.from({ length: 500 }, (_, i) => ({
    ts: new Date(nowMs - (500 - i) * 60000).toISOString(),
    remainingPercent: 100 - (i / 500) * 60,
  }));
  const bucket = {
    id: 'b-r21',
    label: '5-hour',
    window: '5h',
    windowMinutes: 300,
    remainingPercent: 40,
    resetAt: new Date(nowMs + 2 * 3600_000).toISOString(),
    history,
  };
  const tFn = (k, vars) => (vars ? `${k}:${JSON.stringify(vars)}` : k);

  const got = computeBucketAnalytics(bucket, 'claude', 'pro', 'main', tFn, nowMs);
  const exp = baselineComputeBucketAnalytics(bucket, 'claude', 'pro', 'main', tFn, nowMs);
  assert.ok(got);
  assert.deepEqual(got.points, exp.points);
  assert.equal(got.cycleStartMs, exp.cycleStartMs);
  assert.equal(got.elapsedFrac, exp.elapsedFrac);
  assert.equal(got.willExhaustEarly, exp.willExhaustEarly);

  // Cache hit returns identical object reference
  const got2 = computeBucketAnalytics(bucket, 'claude', 'pro', 'main', tFn, nowMs);
  assert.equal(got2, got);

  // Cache invalidates when inputs change
  const gotLater = computeBucketAnalytics(bucket, 'claude', 'pro', 'main', tFn, nowMs + 60000);
  assert.notEqual(gotLater, got);
  const gotMutatedRem = computeBucketAnalytics({ ...bucket, remainingPercent: 25 }, 'claude', 'pro', 'main', tFn, nowMs);
  assert.equal(gotMutatedRem.rem, 25);

  // In-place history mutation invalidates cache via length/last fingerprint
  history.push({ ts: new Date(nowMs).toISOString(), remainingPercent: 39 });
  const gotAfterPush = computeBucketAnalytics(bucket, 'claude', 'pro', 'main', tFn, nowMs);
  assert.notEqual(gotAfterPush, got);
  history.pop();

  // Warm and benchmark
  const beforeMs = benchMs(() => baselineComputeBucketAnalytics(bucket, 'claude', 'pro', 'main', tFn, nowMs), 200, 10);
  const afterMs = benchMs(() => computeBucketAnalytics(bucket, 'claude', 'pro', 'main', tFn, nowMs), 20000, 100);
  const beforePerOp = beforeMs / 200;
  const afterPerOp = afterMs / 20000;
  const speedup = beforePerOp / afterPerOp;
  assert.ok(speedup >= 100, `expected >=100x speedup for computeBucketAnalytics, got ${speedup.toFixed(1)}x`);
});

test('R21 quotaAnalytics: sampleQuotaAnalytics binary search parity and speedup', () => {
  const a = {
    rem: 20,
    used: 80,
    windowMinutes: 10080,
    cycleStartMs: 0,
    windowMs: 10080 * 60000,
    elapsedFrac: 0.8,
    uniformRem: 20,
    willExhaustEarly: false,
    depleteFrac: 1,
    depleteEtaText: '',
    apiProjectedUsd: 10,
    apiUsedUsd: 8,
    points: Array.from({ length: 2000 }, (_, i) => ({ x: (i / 2000) * 0.8, y: 100 - (i / 2000) * 80 })),
  };
  for (const f of [0, 0.0001, 0.1234, 0.4, 0.75, 0.7999, 0.8, 0.9, 1]) {
    assert.deepEqual(sampleQuotaAnalytics(a, f), baselineSampleQuotaAnalytics(a, f));
  }
  const beforeMs = benchMs(() => baselineSampleQuotaAnalytics(a, 0.75), 10000, 100);
  const afterMs = benchMs(() => sampleQuotaAnalytics(a, 0.75), 50000, 100);
  const speedup = (beforeMs / 10000) / (afterMs / 50000);
  assert.ok(speedup >= 15, `expected >=15x speedup for sampleQuotaAnalytics, got ${speedup.toFixed(1)}x`);
});

test('R21 chatTimeline: orderMessagesForDisplay doubly-linked list parity and speedup', () => {
  const tricky = [
    { id: 'u1', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'q1', createdAt: '' },
    { id: 'a1', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 1, text: 'a1', createdAt: '' },
    { id: 'st1', botId: 'b1', role: 'stage', sessionId: 's1', turn: 1, text: '', createdAt: '' },
    { id: 'r1a', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: 'r1a', createdAt: '' },
    { id: 'r1b', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: 'r1b', createdAt: '' },
    { id: 'u_steer', botId: 'b1', role: 'user', sessionId: 's1', turn: 1, text: 'steer', steered: true, createdAt: '' },
    { id: 'a2', botId: 'b1', role: 'assistant', sessionId: 's1', turn: 1, text: 'a2', createdAt: '' },
    { id: 'r1c', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: 'r1c', createdAt: '' },
    { id: 'sys', botId: 'b1', role: 'system', sessionId: 's1', turn: 1, text: 'bar', createdAt: '' },
    { id: 'u2', botId: 'b1', role: 'user', sessionId: 's2', turn: 2, text: 'q2', createdAt: '' },
    { id: 'c2', botId: 'b1', role: 'card', sessionId: 's2', turn: 2, text: 'card', createdAt: '' },
    { id: 'uq', botId: 'b1', role: 'user', sessionId: 's2', turn: 3, text: 'queued', createdAt: '' },
    { id: 'r2', botId: 'b1', role: 'agent_reply', sessionId: 's2', turn: 2, text: 'r2', createdAt: '' },
    { id: 'r0', botId: 'b1', role: 'agent_reply', sessionId: 's2', turn: 0, text: 'r0', createdAt: '' },
  ];
  assert.deepEqual(
    orderMessagesForDisplay(tricky).map((m) => m.id),
    baselineOrderMessagesForDisplay(tricky).map((m) => m.id),
  );

  // Heavy workload: 1500 same-turn assistant steps + 500 trailing agent_reply items
  const heavy = [];
  for (let i = 0; i < 1500; i += 1) {
    heavy.push({ id: `a-${i}`, botId: 'b1', role: 'assistant', sessionId: 's1', turn: 1, text: 'step', createdAt: '' });
  }
  for (let i = 0; i < 500; i += 1) {
    heavy.push({ id: `r-${i}`, botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: 'reply', createdAt: '' });
  }
  assert.deepEqual(
    orderMessagesForDisplay(heavy).map((m) => m.id),
    baselineOrderMessagesForDisplay(heavy).map((m) => m.id),
  );
  const beforeMs = benchMs(() => baselineOrderMessagesForDisplay(heavy), 20, 3);
  const afterMs = benchMs(() => orderMessagesForDisplay(heavy), 200, 10);
  const speedup = (beforeMs / 20) / (afterMs / 200);
  assert.ok(speedup >= 20, `expected >=20x speedup for orderMessagesForDisplay, got ${speedup.toFixed(1)}x`);
});

test('R21 composerFiles: dedupeAndNameFiles O(1) suffix map parity and speedup', () => {
  const sample = [
    new File(['a'], 'shot.png', { type: 'image/png', lastModified: 1 }),
    new File(['a'], 'shot.png', { type: 'image/png', lastModified: 1 }), // exact dup
    new File(['bb'], 'shot.png', { type: 'image/png', lastModified: 1 }),
    new File(['ccc'], 'shot.png', { type: 'image/png', lastModified: 1 }),
    new File(['d'], 'shot-2.png', { type: 'image/png', lastModified: 1 }),
    new File(['e'], 'shot.png', { type: 'image/png', lastModified: 2 }),
  ];
  assert.deepEqual(
    dedupeAndNameFiles(sample).map((f) => f.name),
    baselineDedupeAndNameFiles(sample).map((f) => f.name),
  );

  // Heavy duplicate filename burst (1200 collisions)
  const burst = Array.from(
    { length: 1200 },
    (_, i) => new File(['x'], 'screenshot.png', { type: 'image/png', lastModified: i + 1 }),
  );
  const gotNames = dedupeAndNameFiles(burst).map((f) => f.name);
  const expNames = baselineDedupeAndNameFiles(burst).map((f) => f.name);
  assert.deepEqual(gotNames, expNames);

  const beforeMs = benchMs(() => baselineDedupeAndNameFiles(burst), 5, 1);
  const afterMs = benchMs(() => dedupeAndNameFiles(burst), 20, 2);
  const speedup = (beforeMs / 5) / (afterMs / 20);
  assert.ok(speedup >= 30, `expected >=30x speedup for dedupeAndNameFiles, got ${speedup.toFixed(1)}x`);
});
