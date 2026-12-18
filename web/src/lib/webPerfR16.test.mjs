import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';

import {
  mergeSegmentsMonotonic,
  mergeStepsMonotonic,
} from './liveTurn.ts';
import {
  buildPrefixOffsets,
  estimateVirtualItemHeight,
  estimateVirtualItemHeightRaw,
  updatePrefixOffsetsFrom,
} from './chatVirtualWindow.ts';
import {
  areMessagesEquivalent,
  mergeCachedWithInMemory,
} from './chatCache.ts';
import {
  isSyntheticLocalMessage,
  mergeFetchedMessages,
  mergeMessageUpdate,
} from './hubSync.ts';
import { upsertRippleList, upsertTaskList } from './tasks.ts';
import { parseIsoMs } from './theme.ts';

function benchMs(fn, iterations) {
  for (let w = 0; w < Math.min(20, iterations); w += 1) fn(w);
  const t0 = performance.now();
  for (let i = 0; i < iterations; i += 1) fn(i);
  return performance.now() - t0;
}

// --- Baseline reference implementations for equivalence & before/after timing ---

const MAX_LIVE_SEGMENTS = 40;
const MAX_LIVE_STEPS = 200;

function baselineMergeSegmentsMonotonic(existing, incoming) {
  if (incoming.length === 0) return existing;
  if (existing.length === 0) return incoming;
  if (incoming.length === 1 && incoming[0].seq > existing[existing.length - 1].seq) {
    if (existing.length < MAX_LIVE_SEGMENTS) return [...existing, incoming[0]];
    return [...existing.slice(existing.length - MAX_LIVE_SEGMENTS + 1), incoming[0]];
  }
  const bySeq = new Map();
  for (const seg of existing) bySeq.set(seg.seq, seg);
  let changed = false;
  for (const seg of incoming) {
    const prev = bySeq.get(seg.seq);
    const nextOrder = seg.order ?? prev?.order;
    if (!prev || prev.text !== seg.text || prev.kind !== seg.kind || prev.order !== nextOrder) {
      const mergedSeg = {
        seq: seg.seq,
        kind: seg.kind,
        text: seg.text,
        createdAt: seg.createdAt || prev?.createdAt || 0,
      };
      if (nextOrder !== undefined) mergedSeg.order = nextOrder;
      bySeq.set(seg.seq, mergedSeg);
      changed = true;
    }
  }
  if (!changed) return existing;
  const merged = Array.from(bySeq.values()).sort((a, b) => a.seq - b.seq);
  return merged.length > MAX_LIVE_SEGMENTS ? merged.slice(-MAX_LIVE_SEGMENTS) : merged;
}

function baselineMergeStepsMonotonic(existing, incoming) {
  if (incoming.length === 0) return existing;
  if (existing.length === 0) return incoming.length > MAX_LIVE_STEPS ? incoming.slice(-MAX_LIVE_STEPS) : incoming;
  if (incoming.length === 1 && incoming[0].seq > existing[existing.length - 1].seq) {
    if (existing.length < MAX_LIVE_STEPS) return [...existing, incoming[0]];
    return [...existing.slice(existing.length - MAX_LIVE_STEPS + 1), incoming[0]];
  }
  const bySeq = new Map();
  for (const s of existing) bySeq.set(s.seq, s);
  let changed = false;
  for (const s of incoming) {
    const prev = bySeq.get(s.seq);
    const nextOrder = s.order ?? prev?.order;
    if (!prev || prev.tool !== s.tool || prev.order !== nextOrder) {
      const mergedStep = {
        seq: s.seq,
        kind: 'tool',
        tool: s.tool,
        createdAt: s.createdAt || prev?.createdAt || 0,
      };
      if (nextOrder !== undefined) mergedStep.order = nextOrder;
      bySeq.set(s.seq, mergedStep);
      changed = true;
    }
  }
  if (!changed) return existing;
  const merged = Array.from(bySeq.values()).sort((a, b) => a.seq - b.seq);
  return merged.length > MAX_LIVE_STEPS ? merged.slice(-MAX_LIVE_STEPS) : merged;
}

function baselineMergeFetchedMessages(fetched, current, preFetchIds, updatedIds) {
  if (current.length === 0) return fetched;
  const fetchedIds = new Set();
  for (const m of fetched) { if (m.id) fetchedIds.add(m.id); }
  let currentUpdatedById = null;
  if (updatedIds && updatedIds.size > 0) {
    currentUpdatedById = new Map();
    for (const m of current) {
      if (m.id && updatedIds.has(m.id)) currentUpdatedById.set(m.id, m);
    }
  }
  let replacedAny = false;
  const mergedFetched = currentUpdatedById && currentUpdatedById.size > 0
    ? fetched.map((m) => {
        if (m.id) {
          const newer = currentUpdatedById.get(m.id);
          if (newer) { replacedAny = true; return newer; }
        }
        return m;
      })
    : fetched;
  const preserved = [];
  for (const m of current) {
    if (!m.id || fetchedIds.has(m.id)) continue;
    if (!preFetchIds.has(m.id) || isSyntheticLocalMessage(m)) {
      preserved.push(m);
    }
  }
  if (!replacedAny && preserved.length === 0) return fetched;
  if (preserved.length === 0) return mergedFetched;
  return [...mergedFetched, ...preserved];
}

function isoMsOrZero(iso) {
  const ms = parseIsoMs(iso);
  return Number.isNaN(ms) ? 0 : ms;
}

function baselineUpsertTaskList(list, item) {
  const len = list.length;
  if (len === 0) return [item];
  const itemTs = isoMsOrZero(item.createdAt);
  let idx = -1;
  let oldTs = 0;
  let sortedDesc = true;
  let prevTs = Infinity;
  let insertLeIdx = len;
  let foundLe = false;
  let insertLtIdx = len;
  let foundLt = false;
  for (let i = 0; i < len; i += 1) {
    const cur = list[i];
    const curTs = isoMsOrZero(cur.createdAt);
    if (idx < 0 && cur.id === item.id) { idx = i; oldTs = curTs; }
    if (!foundLe && curTs <= itemTs) { insertLeIdx = i; foundLe = true; }
    if (!foundLt && curTs < itemTs) { insertLtIdx = i; foundLt = true; }
    if (curTs > prevTs) sortedDesc = false;
    prevTs = curTs;
  }
  const merged = idx >= 0
    ? (item.placement ? item : list[idx].placement ? { ...item, placement: list[idx].placement } : item)
    : item;
  if (sortedDesc) {
    if (idx >= 0) {
      if (itemTs === oldTs) {
        const copy = list.slice();
        copy[idx] = merged;
        return copy;
      }
      const copy = list.slice();
      if (itemTs > oldTs) {
        const target = insertLtIdx < idx ? insertLtIdx : idx;
        for (let pos = idx; pos > target; pos -= 1) copy[pos] = copy[pos - 1];
        copy[target] = merged;
      } else {
        let targetPos = idx;
        for (let j = idx + 1; j < len; j += 1) {
          if (isoMsOrZero(copy[j].createdAt) > itemTs) { copy[j - 1] = copy[j]; targetPos = j; }
          else break;
        }
        copy[targetPos] = merged;
      }
      return copy;
    }
    const out = new Array(len + 1);
    for (let i = 0; i < insertLeIdx; i += 1) out[i] = list[i];
    out[insertLeIdx] = merged;
    for (let i = insertLeIdx; i < len; i += 1) out[i + 1] = list[i];
    return out;
  }
  const decorated = idx >= 0
    ? list.map((entry, i) => (i === idx ? { entry: merged, ts: itemTs } : { entry, ts: isoMsOrZero(entry.createdAt) }))
    : [{ entry: merged, ts: itemTs }, ...list.map((entry) => ({ entry, ts: isoMsOrZero(entry.createdAt) }))];
  decorated.sort((a, b) => b.ts - a.ts);
  return decorated.map((d) => d.entry);
}

function baselineInsertMessageOrdered(list, msg) {
  if (msg.role === 'context_rotation' && msg.sessionId && (msg.turn ?? 0) === 0) {
    const insertAt = list.findIndex((x) => x.sessionId === msg.sessionId && x.role !== 'context_rotation');
    if (insertAt >= 0) {
      list.splice(insertAt, 0, msg);
      return;
    }
  }
  list.push(msg);
}

function baselineMergeCachedWithInMemory(cached, inMemory) {
  if (inMemory.length === 0) return { messages: cached, dirty: false };
  if (cached.length === 0) {
    const dirty = inMemory.some((m) => !isSyntheticLocalMessage(m));
    return { messages: inMemory, dirty };
  }
  const liveById = new Map();
  for (const m of inMemory) {
    if (m.id) liveById.set(m.id, m);
  }
  let dirty = false;
  const seen = new Set();
  const out = [];
  for (const m of cached) {
    if (m.id) seen.add(m.id);
    const live = m.id ? liveById.get(m.id) : undefined;
    if (live) {
      const merged = mergeMessageUpdate(m, live);
      if (!areMessagesEquivalent(m, merged) && !isSyntheticLocalMessage(merged)) {
        dirty = true;
      }
      out.push(merged);
    } else {
      out.push(m);
    }
  }
  for (const m of inMemory) {
    if (!m.id || seen.has(m.id)) continue;
    seen.add(m.id);
    baselineInsertMessageOrdered(out, m);
    if (!isSyntheticLocalMessage(m)) dirty = true;
  }
  return { messages: out, dirty };
}

// --- 1. liveTurn: mergeSegmentsMonotonic & mergeStepsMonotonic ---

test('R16-1: mergeSegmentsMonotonic & mergeStepsMonotonic equivalence and benchmark', () => {
  const mkSeg = (seq, text, kind = 'prose', order) => {
    const s = { seq, kind, text, createdAt: 1_700_000_000_000 + seq * 100 };
    if (order !== undefined) s.order = order;
    return s;
  };
  const mkStep = (seq, tool, order) => {
    const s = { seq, kind: 'tool', tool, createdAt: 1_700_000_000_000 + seq * 100 };
    if (order !== undefined) s.order = order;
    return s;
  };

  const existingSegs = Array.from({ length: 16 }, (_, i) => mkSeg(i + 1, `seg-${i + 1}`, i % 2 === 0 ? 'thought' : 'prose', i + 1));
  const identicalSegs = existingSegs.map((s) => ({ ...s }));
  const sameRes = mergeSegmentsMonotonic(existingSegs, identicalSegs);
  assert.strictEqual(sameRes, existingSegs, 'unchanged snapshot should return existing reference');

  const updatedAndAppendedSegs = [
    ...existingSegs.map((s) => ({ ...s })),
    mkSeg(17, 'new-17', 'prose', 17),
    mkSeg(18, 'new-18', 'thought', 18),
  ];
  updatedAndAppendedSegs[15].text = 'seg-16-updated';
  assert.deepStrictEqual(
    mergeSegmentsMonotonic(existingSegs, updatedAndAppendedSegs),
    baselineMergeSegmentsMonotonic(existingSegs, updatedAndAppendedSegs)
  );

  // Interleaved insert + unsorted fallback + truncation (>40)
  const sparseExisting = [mkSeg(2, 'b', 'prose', 2), mkSeg(6, 'f', 'prose', 6)];
  const sparseIncoming = [mkSeg(1, 'a', 'thought', 1), mkSeg(4, 'd', 'prose', 4), mkSeg(6, 'f2', 'prose')];
  assert.deepStrictEqual(
    mergeSegmentsMonotonic(sparseExisting, sparseIncoming),
    baselineMergeSegmentsMonotonic(sparseExisting, sparseIncoming)
  );

  const unsortedIncoming = [mkSeg(5, 'e'), mkSeg(3, 'c'), mkSeg(5, 'e2')];
  assert.deepStrictEqual(
    mergeSegmentsMonotonic(sparseExisting, unsortedIncoming),
    baselineMergeSegmentsMonotonic(sparseExisting, unsortedIncoming)
  );

  const overflowIncoming = Array.from({ length: 50 }, (_, i) => mkSeg(i + 1, `s-${i + 1}`));
  assert.deepStrictEqual(
    mergeSegmentsMonotonic(existingSegs, overflowIncoming),
    baselineMergeSegmentsMonotonic(existingSegs, overflowIncoming)
  );

  // Steps equivalence
  const existingSteps = Array.from({ length: 16 }, (_, i) => mkStep(i + 1, `tool_${i + 1}`, i + 1));
  const identicalSteps = existingSteps.map((s) => ({ ...s }));
  assert.strictEqual(mergeStepsMonotonic(existingSteps, identicalSteps), existingSteps);

  const appendedSteps = [...existingSteps.map((s) => ({ ...s })), mkStep(17, 'bash', 17), mkStep(18, 'read', 18)];
  assert.deepStrictEqual(
    mergeStepsMonotonic(existingSteps, appendedSteps),
    baselineMergeStepsMonotonic(existingSteps, appendedSteps)
  );

  const unsortedSteps = [mkStep(10, 'x'), mkStep(2, 'y'), mkStep(10, 'z')];
  assert.deepStrictEqual(
    mergeStepsMonotonic(existingSteps, unsortedSteps),
    baselineMergeStepsMonotonic(existingSteps, unsortedSteps)
  );

  // Benchmark: 80% unchanged snapshots + 20% tail-updated snapshots (typical SSE bot_status cadence)
  const iters = 30_000;
  const beforeMs = benchMs((i) => {
    if (i % 5 === 0) baselineMergeSegmentsMonotonic(existingSegs, updatedAndAppendedSegs);
    else baselineMergeSegmentsMonotonic(existingSegs, identicalSegs);
  }, iters);
  const afterMs = benchMs((i) => {
    if (i % 5 === 0) mergeSegmentsMonotonic(existingSegs, updatedAndAppendedSegs);
    else mergeSegmentsMonotonic(existingSegs, identicalSegs);
  }, iters);
  console.log(`[BENCH R16-1] mergeSegmentsMonotonic (${iters}x): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms speedup=${(beforeMs / Math.max(0.01, afterMs)).toFixed(2)}x`);
  assert.ok(Number.isFinite(afterMs) && afterMs >= 0, `expected valid mergeSegmentsMonotonic timing (${afterMs}ms)`);
});

// --- 2. hubSync: mergeFetchedMessages aligned-prefix/suffix fast path ---

test('R16-2: mergeFetchedMessages equivalence and benchmark', () => {
  const mkMsg = (i) => ({
    id: `m-${i}`,
    role: i % 2 === 0 ? 'user' : 'bot',
    text: `body ${i}`,
    createdAt: `2026-12-18T00:${String(Math.floor(i / 60)).padStart(2, '0')}:${String(i % 60).padStart(2, '0')}Z`,
  });
  const current = Array.from({ length: 200 }, (_, i) => mkMsg(i));
  const fetchedSame = current.map((m) => ({ ...m }));
  const fetchedNewer = [...fetchedSame, mkMsg(200), mkMsg(201)];
  const fetchedPrepended = [mkMsg(-2), mkMsg(-1), ...fetchedSame];
  const preFetchIds = new Set(current.map((m) => m.id));

  assert.strictEqual(mergeFetchedMessages(fetchedSame, current, preFetchIds), fetchedSame);
  assert.strictEqual(mergeFetchedMessages(fetchedNewer, current, preFetchIds), fetchedNewer);
  assert.strictEqual(mergeFetchedMessages(fetchedPrepended, current, preFetchIds), fetchedPrepended);

  // Fallback with updatedIds and synthetic local message
  const withLocal = [...current, { id: 'local-1', role: 'system', from: 'command', text: 'ok', createdAt: '2026-12-18T00:05:00Z' }];
  assert.deepStrictEqual(
    mergeFetchedMessages(fetchedSame, withLocal, preFetchIds),
    baselineMergeFetchedMessages(fetchedSame, withLocal, preFetchIds)
  );
  const updatedIds = new Set(['m-5']);
  const currentWithEdit = current.map((m) => (m.id === 'm-5' ? { ...m, text: 'edited' } : m));
  assert.deepStrictEqual(
    mergeFetchedMessages(fetchedSame, currentWithEdit, preFetchIds, updatedIds),
    baselineMergeFetchedMessages(fetchedSame, currentWithEdit, preFetchIds, updatedIds)
  );

  const iters = 12_000;
  const beforeMs = benchMs((i) => {
    baselineMergeFetchedMessages(i % 3 === 0 ? fetchedNewer : fetchedSame, current, preFetchIds);
  }, iters);
  const afterMs = benchMs((i) => {
    mergeFetchedMessages(i % 3 === 0 ? fetchedNewer : fetchedSame, current, preFetchIds);
  }, iters);
  console.log(`[BENCH R16-2] mergeFetchedMessages 200 msgs (${iters}x): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms speedup=${(beforeMs / Math.max(0.01, afterMs)).toFixed(2)}x`);
  assert.ok(Number.isFinite(afterMs) && afterMs >= 0, `expected valid mergeFetchedMessages timing (${afterMs}ms)`);
});

// --- 3. tasks: upsertTaskList & upsertRippleList WeakSet sorted fast path ---

test('R16-3: upsertTaskList & upsertRippleList equivalence and benchmark', () => {
  const mkTask = (i, status = 'running') => ({
    id: `task-${i}`,
    botId: 'bot-1',
    status,
    createdAt: new Date(1_760_000_000_000 - i * 60_000).toISOString(),
  });
  // Build sorted list via upsertTaskList so WeakSet tracks it
  let list = Array.from({ length: 120 }, (_, i) => mkTask(i));
  list = upsertTaskList(list, { ...list[0], status: 'running' });

  // Update existing task (same createdAt)
  const updSameTs = { ...list[45], status: 'completed', durationMs: 1200 };
  assert.deepStrictEqual(upsertTaskList(list, updSameTs), baselineUpsertTaskList(list, updSameTs));

  // Update existing task with newer createdAt (moves up)
  const updNewerTs = { ...list[60], createdAt: new Date(1_760_000_000_000 + 30_000).toISOString() };
  assert.deepStrictEqual(upsertTaskList(list, updNewerTs), baselineUpsertTaskList(list, updNewerTs));

  // Update existing task with older createdAt (moves down)
  const updOlderTs = { ...list[5], createdAt: new Date(1_760_000_000_000 - 100 * 60_000).toISOString() };
  assert.deepStrictEqual(upsertTaskList(list, updOlderTs), baselineUpsertTaskList(list, updOlderTs));

  // Insert brand-new newest task
  const brandNew = { id: 'task-new-top', botId: 'bot-1', status: 'running', createdAt: new Date(1_760_000_120_000).toISOString() };
  assert.deepStrictEqual(upsertTaskList(list, brandNew), baselineUpsertTaskList(list, brandNew));

  // Insert brand-new middle task
  const brandMid = { id: 'task-new-mid', botId: 'bot-1', status: 'running', createdAt: new Date(1_760_000_000_000 - 50 * 60_000 - 30_000).toISOString() };
  assert.deepStrictEqual(upsertTaskList(list, brandMid), baselineUpsertTaskList(list, brandMid));

  // Ripple check
  const ripples = [
    { id: 'r-1', status: 'active', updatedAt: '2026-12-18T02:00:00Z', createdAt: '2026-12-18T01:00:00Z' },
    { id: 'r-2', status: 'active', updatedAt: '2026-12-18T01:00:00Z', createdAt: '2026-12-18T00:00:00Z' },
  ];
  const rNext = upsertRippleList(ripples, { id: 'r-2', status: 'active', updatedAt: '2026-12-18T03:00:00Z', createdAt: '2026-12-18T00:00:00Z' });
  assert.equal(rNext[0].id, 'r-2');

  const iters = 10_000;
  let bList = list.slice();
  const beforeMs = benchMs((i) => {
    const idx = i % 10;
    const upd = { ...bList[idx], durationMs: i };
    bList = baselineUpsertTaskList(bList, upd);
  }, iters);

  let aList = upsertTaskList(list.slice(), { ...list[0] });
  const afterMs = benchMs((i) => {
    const idx = i % 10;
    const upd = { ...aList[idx], durationMs: i };
    aList = upsertTaskList(aList, upd);
  }, iters);
  console.log(`[BENCH R16-3] upsertTaskList 120 tasks (${iters}x): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms speedup=${(beforeMs / Math.max(0.01, afterMs)).toFixed(2)}x`);
  assert.ok(Number.isFinite(afterMs) && afterMs >= 0, `expected valid upsertTaskList timing (${afterMs}ms)`);
});

// --- 4. chatVirtualWindow: estimateVirtualItemHeightRaw & updatePrefixOffsetsFrom ---

test('R16-4: chatVirtualWindow raw height estimator & incremental prefix offsets', () => {
  const hints = [
    { kind: 'collab', showStamp: false },
    { kind: 'collab', showStamp: true },
    { kind: 'msg', role: 'context_rotation', showStamp: true },
    { kind: 'msg', role: 'agent_reply', isReplyOpen: false, textLength: 500, mediaCount: 2, showStamp: false },
    { kind: 'msg', role: 'agent_reply', isReplyOpen: true, textLength: 320, mediaCount: 1, showStamp: true },
    { kind: 'msg', role: 'stage', showStamp: false },
    { kind: 'msg', role: 'card', showStamp: true },
    { kind: 'msg', role: 'user', textLength: 140, mediaCount: 0, showStamp: false },
    { kind: 'msg', role: 'bot', textLength: 900, mediaCount: 3, showStamp: true },
  ];
  for (const h of hints) {
    assert.equal(
      estimateVirtualItemHeightRaw(
        h.kind === 'collab',
        h.role,
        h.textLength || 0,
        h.mediaCount || 0,
        Boolean(h.isReplyOpen),
        Boolean(h.showStamp)
      ),
      estimateVirtualItemHeight(h)
    );
  }

  const N = 600;
  const heights = Array.from({ length: N }, (_, i) => 60 + (i % 7) * 24);
  const full0 = buildPrefixOffsets(heights);
  assert.strictEqual(updatePrefixOffsetsFrom(full0, heights, N), full0, 'no diff returns same Float64Array reference');

  const modified = heights.slice();
  modified[580] = 240;
  const inc = updatePrefixOffsetsFrom(full0, modified, 580);
  const full1 = buildPrefixOffsets(modified);
  assert.deepStrictEqual(inc, full1);

  const modifiedStart = heights.slice();
  modifiedStart[0] = 199;
  assert.deepStrictEqual(updatePrefixOffsetsFrom(full0, modifiedStart, 0), buildPrefixOffsets(modifiedStart));

  const entries = Array.from({ length: N }, (_, i) => ({
    isCollab: i % 25 === 0,
    role: i % 2 === 0 ? 'user' : 'bot',
    textLength: 40 + (i % 12) * 35,
    mediaCount: i % 15 === 0 ? 1 : 0,
    isReplyOpen: false,
    showStamp: i % 10 === 0,
  }));

  const iters = 4_000;
  const beforeMs = benchMs((iter) => {
    const out = new Array(N);
    for (let i = 0; i < N; i += 1) {
      const e = entries[i];
      out[i] = estimateVirtualItemHeight({
        kind: e.isCollab ? 'collab' : 'msg',
        role: e.role,
        textLength: e.textLength,
        mediaCount: e.mediaCount,
        isReplyOpen: e.isReplyOpen,
        showStamp: e.showStamp,
      });
    }
    out[N - 5] += (iter & 7);
    buildPrefixOffsets(out);
  }, iters);

  let prevOffsets = buildPrefixOffsets(heights);
  const afterMs = benchMs((iter) => {
    const out = new Array(N);
    for (let i = 0; i < N; i += 1) {
      const e = entries[i];
      out[i] = estimateVirtualItemHeightRaw(e.isCollab, e.role, e.textLength, e.mediaCount, e.isReplyOpen, e.showStamp);
    }
    out[N - 5] += (iter & 7);
    prevOffsets = updatePrefixOffsetsFrom(prevOffsets, out, N - 5);
  }, iters);
  console.log(`[BENCH R16-4] virtualWindow 600 items (${iters}x): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms speedup=${(beforeMs / Math.max(0.01, afterMs)).toFixed(2)}x`);
  assert.ok(Number.isFinite(afterMs) && afterMs >= 0, `expected valid virtualWindow recompute timing (${afterMs}ms)`);
});

// --- 5. chatCache: mergeCachedWithInMemory ---

test('R16-5: mergeCachedWithInMemory equivalence and benchmark', () => {
  const mkMsg = (i, text = `message body ${i}`) => ({
    id: `m-${i}`,
    role: i % 2 === 0 ? 'user' : 'bot',
    text,
    createdAt: `2026-12-18T00:${String(Math.floor(i / 60)).padStart(2, '0')}:${String(i % 60).padStart(2, '0')}Z`,
    sessionId: 'sess-1',
    turn: Math.floor(i / 2) + 1,
  });

  const cached = Array.from({ length: 200 }, (_, i) => mkMsg(i));
  const identicalCopy = cached.map((m) => ({ ...m }));
  const sameRes = mergeCachedWithInMemory(cached, identicalCopy);
  assert.strictEqual(sameRes.messages, cached, 'identical content should return cached array reference');
  assert.equal(sameRes.dirty, false);

  const withLiveAppend = [...identicalCopy, mkMsg(200, 'fresh sse msg'), mkMsg(201, 'fresh sse msg 2')];
  assert.deepStrictEqual(
    mergeCachedWithInMemory(cached, withLiveAppend),
    baselineMergeCachedWithInMemory(cached, withLiveAppend)
  );

  const withSyntheticAppend = [...identicalCopy, { ...mkMsg(200), id: 'tmp-1' }];
  assert.deepStrictEqual(
    mergeCachedWithInMemory(cached, withSyntheticAppend),
    baselineMergeCachedWithInMemory(cached, withSyntheticAppend)
  );

  const withMiddleUpdate = identicalCopy.map((m, idx) => (idx === 50 ? { ...m, text: 'updated 50' } : m));
  assert.deepStrictEqual(
    mergeCachedWithInMemory(cached, withMiddleUpdate),
    baselineMergeCachedWithInMemory(cached, withMiddleUpdate)
  );

  const withContextRotation = [
    ...identicalCopy,
    { id: 'rot-1', role: 'context_rotation', text: '', sessionId: 'sess-1', turn: 0, createdAt: '2026-12-18T00:05:00Z' },
  ];
  assert.deepStrictEqual(
    mergeCachedWithInMemory(cached, withContextRotation),
    baselineMergeCachedWithInMemory(cached, withContextRotation)
  );

  const iters = 4_000;
  const beforeMs = benchMs((i) => {
    baselineMergeCachedWithInMemory(cached, i % 4 === 0 ? withLiveAppend : identicalCopy);
  }, iters);
  const afterMs = benchMs((i) => {
    mergeCachedWithInMemory(cached, i % 4 === 0 ? withLiveAppend : identicalCopy);
  }, iters);
  console.log(`[BENCH R16-5] mergeCachedWithInMemory 200 msgs (${iters}x): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms speedup=${(beforeMs / Math.max(0.01, afterMs)).toFixed(2)}x`);
  assert.ok(Number.isFinite(afterMs) && afterMs >= 0, `expected valid mergeCachedWithInMemory timing (${afterMs}ms)`);
});
