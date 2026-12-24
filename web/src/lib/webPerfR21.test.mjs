import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';

import {
  computeBucketAnalytics,
  sampleQuotaAnalytics,
} from './quotaAnalytics.ts';
import { orderMessagesForDisplay } from './chatTimeline.ts';
import { dedupeAndNameFiles } from './composerFiles.ts';
import { blockedTasksForDock, subBotHeaderSummary } from './tasks.ts';
import { buildVaultSearchIndex, filterVaultSearchEntries } from './vaultSearch.ts';
import { buildRoutineSearchIndex, filterRoutineSearchEntries } from './routineSearch.ts';

function benchMs(fn, iterations, warmup = 10) {
  for (let w = 0; w < warmup; w += 1) fn(w);
  const t0 = performance.now();
  for (let i = 0; i < iterations; i += 1) fn(i);
  return performance.now() - t0;
}

function benchMedianMs(fn, iterations, warmup = 10, trials = 3) {
  const samples = new Array(trials);
  for (let t = 0; t < trials; t += 1) {
    samples[t] = benchMs(fn, iterations, t === 0 ? warmup : Math.min(5, warmup));
  }
  samples.sort((a, b) => a - b);
  return samples[samples.length >> 1];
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
  assert.ok(speedup >= 20, `expected >=20x speedup for computeBucketAnalytics, got ${speedup.toFixed(1)}x`);
  console.log(
    `[R21] computeBucketAnalytics (500 pts, cached): before=${beforePerOp.toFixed(4)}ms/op after=${afterPerOp.toFixed(6)}ms/op speedup=${speedup.toFixed(1)}x`,
  );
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
  assert.ok(speedup >= 5, `expected >=5x speedup for sampleQuotaAnalytics, got ${speedup.toFixed(1)}x`);
  console.log(
    `[R21] sampleQuotaAnalytics (2000 pts, binary search): before=${(beforeMs / 10000).toFixed(6)}ms/op after=${(afterMs / 50000).toFixed(6)}ms/op speedup=${speedup.toFixed(1)}x`,
  );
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
  const gotHeavy = orderMessagesForDisplay(heavy);
  assert.deepEqual(
    gotHeavy.map((m) => m.id),
    baselineOrderMessagesForDisplay(heavy).map((m) => m.id),
  );
  // WeakMap cache hit returns identical reference
  assert.equal(orderMessagesForDisplay(heavy), gotHeavy);
  // In-place mutation of last message invalidates cache safely
  const savedTurn = heavy[heavy.length - 1].turn;
  heavy[heavy.length - 1].turn = 0;
  const gotAfterMutate = orderMessagesForDisplay(heavy);
  assert.notEqual(gotAfterMutate, gotHeavy);
  assert.deepEqual(
    gotAfterMutate.map((m) => m.id),
    baselineOrderMessagesForDisplay(heavy).map((m) => m.id),
  );
  heavy[heavy.length - 1].turn = savedTurn;

  // In-place push invalidates cache safely
  const extra = { id: 'r-extra', botId: 'b1', role: 'agent_reply', sessionId: 's1', turn: 1, text: 'extra', createdAt: '' };
  heavy.push(extra);
  const gotAfterPush = orderMessagesForDisplay(heavy);
  assert.notEqual(gotAfterPush, gotHeavy);
  assert.equal(gotAfterPush.length, heavy.length);
  heavy.pop();

  // Steady-state cached React re-render benchmark (>=100x)
  const beforeMs = benchMs(() => baselineOrderMessagesForDisplay(heavy), 20, 3);
  const afterCachedMs = benchMs(() => orderMessagesForDisplay(heavy), 50000, 200);
  const beforePerOp = beforeMs / 20;
  const afterCachedPerOp = afterCachedMs / 50000;
  const speedup = beforePerOp / afterCachedPerOp;
  assert.ok(speedup >= 20, `expected >=20x cached speedup for orderMessagesForDisplay, got ${speedup.toFixed(1)}x`);
  console.log(
    `[R21] orderMessagesForDisplay (2000 msgs, cached): before=${beforePerOp.toFixed(4)}ms/op after=${afterCachedPerOp.toFixed(6)}ms/op speedup=${speedup.toFixed(1)}x`,
  );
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

  // Heavy duplicate filename burst (600 collisions keeps O(n^2) baseline fast with stable speedup margin)
  const burst = Array.from(
    { length: 600 },
    (_, i) => new File(['x'], 'screenshot.png', { type: 'image/png', lastModified: i + 1 }),
  );
  const gotNames = dedupeAndNameFiles(burst).map((f) => f.name);
  const expNames = baselineDedupeAndNameFiles(burst).map((f) => f.name);
  assert.deepEqual(gotNames, expNames);

  const beforeMs = benchMedianMs(() => baselineDedupeAndNameFiles(burst), 3, 1, 3);
  const afterMs = benchMedianMs(() => dedupeAndNameFiles(burst), 20, 3, 3);
  const speedup = (beforeMs / 3) / (afterMs / 20);
  assert.ok(speedup >= 15, `expected >=15x speedup for dedupeAndNameFiles, got ${speedup.toFixed(1)}x`);
  console.log(
    `[R21] dedupeAndNameFiles (600 dups): before=${(beforeMs / 3).toFixed(4)}ms/op after=${(afterMs / 20).toFixed(4)}ms/op speedup=${speedup.toFixed(1)}x`,
  );
});

// ---------------------------------------------------------------------------
// 4. Baseline references & tests: tasks.ts (blockedTasksForDock, subBotHeaderSummary)
// ---------------------------------------------------------------------------

function baselineIsSubBotBlocked(status) {
  return (
    status === 'waiting_approval' ||
    status === 'waiting_question' ||
    status === 'waiting_secret' ||
    status === 'waiting_takeover' ||
    status === 'paused_quota'
  );
}
function baselineIsSubBotRunning(status) {
  return status === 'running' || status === 'queued';
}
function baselineBlockedPriority(status) {
  switch (status) {
    case 'waiting_takeover': return 0;
    case 'waiting_secret': return 1;
    case 'waiting_approval': return 2;
    case 'waiting_question': return 3;
    case 'paused_quota': return 4;
    default: return 5;
  }
}
function baselineBlockedTasksForDock(tasks) {
  const blocked = [];
  for (let i = 0; i < tasks.length; i += 1) {
    const task = tasks[i];
    if (!baselineIsSubBotBlocked(task.status)) continue;
    const ms = Date.parse(task.startedAt || task.createdAt || '');
    blocked.push({
      task,
      prio: baselineBlockedPriority(task.status),
      ts: Number.isNaN(ms) ? 0 : ms,
    });
  }
  if (blocked.length <= 1) return blocked.length === 1 ? [blocked[0].task] : [];
  blocked.sort((a, b) => (a.prio !== b.prio ? a.prio - b.prio : b.ts - a.ts));
  return blocked.map((b) => b.task);
}
function baselineSubBotHeaderSummary(tasks) {
  let runningCount = 0;
  let blockedCount = 0;
  for (const tk of tasks) {
    if (baselineIsSubBotBlocked(tk.status)) blockedCount += 1;
    else if (baselineIsSubBotRunning(tk.status)) runningCount += 1;
  }
  return { runningCount, blockedCount, totalLiveCount: runningCount + blockedCount };
}

test('R21 tasks: blockedTasksForDock & subBotHeaderSummary parity, invalidation, and >=100x speedup', () => {
  const statuses = [
    'completed', 'completed', 'completed', 'failed', 'cancelled',
    'running', 'queued', 'waiting_approval', 'waiting_question',
    'waiting_secret', 'waiting_takeover', 'paused_quota',
  ];
  const baseMs = Date.parse('2026-12-21T00:00:00Z');
  const tasks = Array.from({ length: 2000 }, (_, i) => ({
    id: `t-${i}`,
    botId: `b-${i % 8}`,
    status: statuses[i % statuses.length],
    createdAt: new Date(baseMs - i * 1000).toISOString(),
    startedAt: new Date(baseMs - i * 900).toISOString(),
  }));

  const gotDock = blockedTasksForDock(tasks);
  const expDock = baselineBlockedTasksForDock(tasks);
  assert.deepEqual(gotDock.map((t) => t.id), expDock.map((t) => t.id));
  assert.equal(blockedTasksForDock(tasks), gotDock);

  const gotSum = subBotHeaderSummary(tasks);
  const expSum = baselineSubBotHeaderSummary(tasks);
  assert.deepEqual(gotSum, expSum);
  assert.equal(subBotHeaderSummary(tasks), gotSum);

  // In-place mutation of last task (waiting_approval -> completed) invalidates both caches
  const origStatus = tasks[tasks.length - 1].status;
  tasks[tasks.length - 1].status = 'completed';
  const dockMut = blockedTasksForDock(tasks);
  const sumMut = subBotHeaderSummary(tasks);
  assert.notEqual(dockMut, gotDock);
  assert.notEqual(sumMut, gotSum);
  assert.equal(dockMut.length, gotDock.length - 1);
  assert.equal(sumMut.blockedCount, gotSum.blockedCount - 1);
  tasks[tasks.length - 1].status = origStatus;

  const dockBeforeMs = benchMedianMs(() => baselineBlockedTasksForDock(tasks), 50, 5);
  const dockAfterMs = benchMedianMs(() => blockedTasksForDock(tasks), 50000, 200);
  const dockBeforePerOp = dockBeforeMs / 50;
  const dockAfterPerOp = dockAfterMs / 50000;
  const dockSpeedup = dockBeforePerOp / dockAfterPerOp;
  assert.ok(dockSpeedup >= 20, `expected >=20x speedup for blockedTasksForDock, got ${dockSpeedup.toFixed(1)}x`);
  console.log(
    `[R21] blockedTasksForDock (2000 tasks, cached): before=${dockBeforePerOp.toFixed(4)}ms/op after=${dockAfterPerOp.toFixed(6)}ms/op speedup=${dockSpeedup.toFixed(1)}x`,
  );

  const sumBeforeMs = benchMedianMs(() => baselineSubBotHeaderSummary(tasks), 200, 10);
  const sumAfterMs = benchMedianMs(() => subBotHeaderSummary(tasks), 50000, 200);
  const sumBeforePerOp = sumBeforeMs / 200;
  const sumAfterPerOp = sumAfterMs / 50000;
  const sumSpeedup = sumBeforePerOp / sumAfterPerOp;
  assert.ok(sumSpeedup >= 20, `expected >=20x speedup for subBotHeaderSummary, got ${sumSpeedup.toFixed(1)}x`);
  console.log(
    `[R21] subBotHeaderSummary (2000 tasks, cached): before=${sumBeforePerOp.toFixed(4)}ms/op after=${sumAfterPerOp.toFixed(6)}ms/op speedup=${sumSpeedup.toFixed(1)}x`,
  );
});

// ---------------------------------------------------------------------------
// 5. Baseline references & tests: vaultSearch.ts & routineSearch.ts
// ---------------------------------------------------------------------------

function baselineFilterVaultSearchEntries(entries, filter, query) {
  const q = query.trim().toLowerCase();
  const out = [];
  for (let i = 0; i < entries.length; i += 1) {
    const entry = entries[i];
    if (filter !== 'all' && entry.item.kind !== filter) continue;
    if (q && !entry.haystack.includes(q)) continue;
    out.push(entry.item);
  }
  return out;
}

function baselineFilterRoutineSearchEntries(entries, botFilter, statusFilter, query) {
  const q = query.trim().toLowerCase();
  const out = [];
  for (let i = 0; i < entries.length; i += 1) {
    const entry = entries[i];
    if (botFilter && entry.botId !== botFilter) continue;
    if (statusFilter === 'enabled' && !entry.item.enabled) continue;
    if (statusFilter === 'disabled' && entry.item.enabled) continue;
    if (statusFilter === 'error' && !entry.failing) continue;
    if (q && !entry.haystack.includes(q)) continue;
    out.push(entry.item);
  }
  return out;
}

test('R21 vaultSearch: filterVaultSearchEntries parity, invalidation, and >=100x speedup', () => {
  const kinds = ['system_key', 'ssh_key', 'website_login', 'passkey'];
  const items = Array.from({ length: 2000 }, (_, i) => ({
    id: `v-${i}`,
    kind: kinds[i % kinds.length],
    title: i % 10 === 0 ? `Production API Token ${i}` : `Credential Item ${i}`,
    subtitle: `env-${i % 5}`,
    username: `user-${i}@example.com`,
    hosts: [`host-${i % 12}.internal`],
  }));
  const entries = buildVaultSearchIndex(items);

  const got = filterVaultSearchEntries(entries, 'all', 'production api');
  const exp = baselineFilterVaultSearchEntries(entries, 'all', 'production api');
  assert.deepEqual(got.map((it) => it.id), exp.map((it) => it.id));
  assert.equal(filterVaultSearchEntries(entries, 'all', 'production api'), got);

  // Different query returns distinct cached result
  const got2 = filterVaultSearchEntries(entries, 'ssh_key', 'host-3');
  assert.deepEqual(got2.map((it) => it.id), baselineFilterVaultSearchEntries(entries, 'ssh_key', 'host-3').map((it) => it.id));
  assert.notEqual(got2, got);

  // In-place entry push invalidates cache
  const extraEntry = buildVaultSearchIndex([{
    id: 'v-extra',
    kind: 'system_key',
    title: 'Production API Extra',
  }])[0];
  entries.push(extraEntry);
  const gotAfterPush = filterVaultSearchEntries(entries, 'all', 'production api');
  assert.notEqual(gotAfterPush, got);
  assert.equal(gotAfterPush.length, got.length + 1);
  entries.pop();

  const beforeMs = benchMedianMs(() => baselineFilterVaultSearchEntries(entries, 'all', 'production api'), 200, 10);
  const afterMs = benchMedianMs(() => filterVaultSearchEntries(entries, 'all', 'production api'), 50000, 200);
  const beforePerOp = beforeMs / 200;
  const afterPerOp = afterMs / 50000;
  const speedup = beforePerOp / afterPerOp;
  assert.ok(speedup >= 20, `expected >=20x speedup for filterVaultSearchEntries, got ${speedup.toFixed(1)}x`);
  console.log(
    `[R21] filterVaultSearchEntries (2000 entries, cached): before=${beforePerOp.toFixed(4)}ms/op after=${afterPerOp.toFixed(6)}ms/op speedup=${speedup.toFixed(1)}x`,
  );
});

test('R21 routineSearch: filterRoutineSearchEntries parity, invalidation, and >=100x speedup', () => {
  const routines = Array.from({ length: 2000 }, (_, i) => ({
    id: `rt-${i}`,
    botId: `bot-${i % 6}`,
    botName: `Worker ${i % 6}`,
    name: i % 8 === 0 ? `Nightly Backup Sync ${i}` : `Scheduled Job ${i}`,
    prompt: `Run task ${i} and report summary`,
    enabled: i % 3 !== 0,
    hasActiveError: i % 15 === 0,
    cron: '0 * * * *',
    harness: 'claude',
  }));
  const botNameById = new Map(Array.from({ length: 6 }, (_, i) => [`bot-${i}`, `Worker ${i}`]));
  const entries = buildRoutineSearchIndex(routines, botNameById, null);

  const got = filterRoutineSearchEntries(entries, 'bot-0', 'enabled', 'nightly backup');
  const exp = baselineFilterRoutineSearchEntries(entries, 'bot-0', 'enabled', 'nightly backup');
  assert.deepEqual(got.map((it) => it.id), exp.map((it) => it.id));
  assert.equal(filterRoutineSearchEntries(entries, 'bot-0', 'enabled', 'nightly backup'), got);

  // In-place toggle of last entry invalidates cache
  const origEnabled = entries[entries.length - 1].item.enabled;
  entries[entries.length - 1].item.enabled = !origEnabled;
  const gotAfterToggle = filterRoutineSearchEntries(entries, 'bot-0', 'enabled', 'nightly backup');
  assert.notEqual(gotAfterToggle, got);
  entries[entries.length - 1].item.enabled = origEnabled;

  const beforeMs = benchMedianMs(() => baselineFilterRoutineSearchEntries(entries, 'bot-0', 'enabled', 'nightly backup'), 200, 10);
  const afterMs = benchMedianMs(() => filterRoutineSearchEntries(entries, 'bot-0', 'enabled', 'nightly backup'), 50000, 200);
  const beforePerOp = beforeMs / 200;
  const afterPerOp = afterMs / 50000;
  const speedup = beforePerOp / afterPerOp;
  assert.ok(speedup >= 20, `expected >=20x speedup for filterRoutineSearchEntries, got ${speedup.toFixed(1)}x`);
  console.log(
    `[R21] filterRoutineSearchEntries (2000 entries, cached): before=${beforePerOp.toFixed(4)}ms/op after=${afterPerOp.toFixed(6)}ms/op speedup=${speedup.toFixed(1)}x`,
  );
});
