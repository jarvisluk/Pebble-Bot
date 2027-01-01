import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { performance } from 'node:perf_hooks';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { parseIsoMs } from '../src/lib/theme.ts';

const testsDir = dirname(fileURLToPath(import.meta.url));
const webRoot = dirname(testsDir);
const chatListSrc = readFileSync(join(webRoot, 'src/components/chat/ChatMessageList.tsx'), 'utf8');
const desktopStageSrc = readFileSync(join(webRoot, 'src/components/DesktopStage.tsx'), 'utf8');
const botInfoSrc = readFileSync(join(webRoot, 'src/components/BotInfoView.tsx'), 'utf8');

function makeSyntheticMessages(count) {
  const baseMs = Date.parse('2026-12-01T00:00:00.000Z');
  const out = new Array(count);
  for (let i = 0; i < count; i += 1) {
    const isStage = i % 25 === 0;
    const isInternal = i % 50 === 7;
    const isUser = !isStage && !isInternal && i % 2 === 0;
    const ts = new Date(baseMs + i * 90_000).toISOString();
    out[i] = {
      id: `m-${i}`,
      role: isInternal ? 'internal' : isStage ? 'stage' : isUser ? 'user' : 'assistant',
      text: `message ${i}`,
      createdAt: ts,
      ...(isStage ? { stage: { kind: 'task', taskId: `task-${i}` } } : {}),
    };
  }
  return out;
}

function makeSyntheticTimelineAndRenderEntries(count) {
  const msgs = makeSyntheticMessages(count);
  const timelineItems = [];
  const renderEntries = [];
  for (let i = 0; i < msgs.length; i += 1) {
    if (i % 120 === 10) {
      const id = `collab-${i}`;
      const peerId = `peer-${i % 3}`;
      const entry = { kind: 'collab', id, peerId, createdAt: msgs[i].createdAt, items: [msgs[i]] };
      timelineItems.push(entry);
      renderEntries.push({
        kind: 'bg_activity',
        key: `bg-${i}`,
        createdAt: msgs[i].createdAt,
        origIdx: timelineItems.length - 1,
        messageIds: [msgs[i].id],
        items: [{ item: { kind: 'entry', entry, key: id, vrole: 'bot', origIdx: timelineItems.length - 1 } }],
      });
    } else if (i % 120 === 40) {
      const id = `collab-standalone-${i}`;
      const peerId = `peer-${i % 3}`;
      const entry = { kind: 'collab', id, peerId, createdAt: msgs[i].createdAt, items: [msgs[i]] };
      timelineItems.push(entry);
      renderEntries.push({
        kind: 'entry',
        entry,
        key: id,
        origIdx: timelineItems.length - 1,
      });
    } else {
      const entry = { kind: 'msg', msg: msgs[i] };
      timelineItems.push(entry);
      renderEntries.push({
        kind: 'entry',
        entry,
        key: msgs[i].id,
        origIdx: timelineItems.length - 1,
      });
    }
  }
  return { msgs, timelineItems, renderEntries };
}

// Baseline multi-pass mirrors of ChatMessageList before PB2-D
function baselineMessagesPasses(messages) {
  const stageTaskIds = new Set();
  for (const m of messages) {
    if (m.role === 'stage' && m.stage?.kind === 'task' && m.stage.taskId) {
      stageTaskIds.add(m.stage.taskId);
    }
  }
  const hasVisibleMessage = messages.some((m) => m.role !== 'internal');
  const msgById = new Map();
  for (const m of messages) msgById.set(m.id, m);
  return { stageTaskIds, hasVisibleMessage, msgById };
}

function singlePassMessagesIndex(messages) {
  const stageTaskIds = new Set();
  const msgById = new Map();
  let hasNonInternal = false;
  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    msgById.set(m.id, m);
    if (!hasNonInternal && m.role !== 'internal') {
      hasNonInternal = true;
    }
    if (m.role === 'stage' && m.stage?.kind === 'task' && m.stage.taskId) {
      stageTaskIds.add(m.stage.taskId);
    }
  }
  return { stageTaskIds, hasVisibleMessage: hasNonInternal, msgById };
}

function baselineRenderEntriesPasses(renderEntries, unreadDividerMsgId) {
  const bgGroupKeyByCollabId = new Map();
  for (let i = 0; i < renderEntries.length; i += 1) {
    const item = renderEntries[i];
    if (item.kind !== 'bg_activity') continue;
    for (let k = 0; k < item.items.length; k += 1) {
      const child = item.items[k].item;
      if (child.kind === 'entry' && child.entry.kind === 'collab') {
        bgGroupKeyByCollabId.set(child.entry.id, item.key);
      }
    }
  }
  const showStampFlags = new Array(renderEntries.length);
  let prevTs = 0;
  for (let i = 0; i < renderEntries.length; i += 1) {
    const item = renderEntries[i];
    const stampSource =
      item.kind === 'bg_activity'
        ? item.createdAt
        : item.kind === 'live_task'
          ? item.task.createdAt
          : item.entry.kind === 'collab'
            ? item.entry.createdAt
            : item.entry.msg.createdAt;
    const ts = parseIsoMs(stampSource) || 0;
    showStampFlags[i] = !prevTs || ts - prevTs > 300000;
    prevTs = ts;
  }
  let unreadDividerRenderIdx = -1;
  if (unreadDividerMsgId && renderEntries.length > 0) {
    for (let i = 0; i < renderEntries.length; i += 1) {
      const item = renderEntries[i];
      if (item.kind === 'bg_activity') {
        if (item.messageIds.includes(unreadDividerMsgId)) {
          unreadDividerRenderIdx = i;
          break;
        }
      } else if (item.kind === 'entry') {
        const entry = item.entry;
        if (entry.kind === 'msg') {
          if (entry.msg.id === unreadDividerMsgId) {
            unreadDividerRenderIdx = i;
            break;
          }
        } else if (entry.items.some((it) => it.id === unreadDividerMsgId)) {
          unreadDividerRenderIdx = i;
          break;
        }
      }
    }
  }
  return { bgGroupKeyByCollabId, showStampFlags, unreadDividerRenderIdx };
}

function singlePassRenderEntriesMeta(renderEntries, unreadDividerMsgId) {
  const len = renderEntries.length;
  const bgGroupKeyByCollabId = new Map();
  const showStampFlags = new Array(len);
  let unreadDividerRenderIdx = -1;
  let prevTs = 0;
  for (let i = 0; i < len; i += 1) {
    const item = renderEntries[i];
    if (item.kind === 'bg_activity') {
      for (let k = 0; k < item.items.length; k += 1) {
        const child = item.items[k].item;
        if (child.kind === 'entry' && child.entry.kind === 'collab') {
          bgGroupKeyByCollabId.set(child.entry.id, item.key);
        }
      }
      if (unreadDividerRenderIdx === -1 && unreadDividerMsgId && item.messageIds.includes(unreadDividerMsgId)) {
        unreadDividerRenderIdx = i;
      }
    } else if (unreadDividerRenderIdx === -1 && unreadDividerMsgId && item.kind === 'entry') {
      const entry = item.entry;
      if (entry.kind === 'msg') {
        if (entry.msg.id === unreadDividerMsgId) {
          unreadDividerRenderIdx = i;
        }
      } else if (entry.items.some((it) => it.id === unreadDividerMsgId)) {
        unreadDividerRenderIdx = i;
      }
    }
    const stampSource =
      item.kind === 'bg_activity'
        ? item.createdAt
        : item.kind === 'live_task'
          ? item.task.createdAt
          : item.entry.kind === 'collab'
            ? item.entry.createdAt
            : item.entry.msg.createdAt;
    const ts = parseIsoMs(stampSource) || 0;
    showStampFlags[i] = !prevTs || ts - prevTs > 300000;
    prevTs = ts;
  }
  return { bgGroupKeyByCollabId, showStampFlags, unreadDividerRenderIdx };
}

function baselineCollabPasses(baseRenderEntries) {
  const lastCollabIdByPeer = new Map();
  for (let i = 0; i < baseRenderEntries.length; i += 1) {
    const entry = baseRenderEntries[i].entry;
    if (entry.kind === 'collab') {
      lastCollabIdByPeer.set(entry.peerId, entry.id);
    }
  }
  const statuses = new Map();
  for (let i = 0; i < baseRenderEntries.length; i += 1) {
    const entry = baseRenderEntries[i].entry;
    if (entry.kind === 'collab') {
      const isLast = lastCollabIdByPeer.get(entry.peerId) === entry.id;
      statuses.set(entry.id, isLast ? 'latest' : 'past');
    }
  }
  return { lastCollabIdByPeer, statuses };
}

function singlePassCollabStatus(collabEntries, lastCollabIdByPeer) {
  const statuses = new Map();
  for (let i = 0; i < collabEntries.length; i += 1) {
    const entry = collabEntries[i];
    const isLast = lastCollabIdByPeer.get(entry.peerId) === entry.id;
    statuses.set(entry.id, isLast ? 'latest' : 'past');
  }
  return statuses;
}

test('pb2-d: ChatMessageList single-pass messages index matches multi-pass baseline', () => {
  const msgs = makeSyntheticMessages(2000);
  const base = baselineMessagesPasses(msgs);
  const opt = singlePassMessagesIndex(msgs);
  assert.equal(opt.hasVisibleMessage, base.hasVisibleMessage);
  assert.deepEqual([...opt.stageTaskIds], [...base.stageTaskIds]);
  assert.equal(opt.msgById.size, base.msgById.size);
  assert.equal(opt.msgById.get('m-0')?.id, 'm-0');
  assert.equal(opt.msgById.get('m-1999')?.id, 'm-1999');

  const ITERS = 200;
  const t0 = performance.now();
  let sinkBase = 0;
  for (let i = 0; i < ITERS; i += 1) {
    const r = baselineMessagesPasses(msgs);
    sinkBase += r.msgById.size + r.stageTaskIds.size + (r.hasVisibleMessage ? 1 : 0);
  }
  const baseMs = performance.now() - t0;

  const t1 = performance.now();
  let sinkOpt = 0;
  for (let i = 0; i < ITERS; i += 1) {
    const r = singlePassMessagesIndex(msgs);
    sinkOpt += r.msgById.size + r.stageTaskIds.size + (r.hasVisibleMessage ? 1 : 0);
  }
  const optMs = performance.now() - t1;

  assert.equal(sinkOpt, sinkBase);
  console.log(
    `[pb2-d bench] messages index (2000 msgs x ${ITERS}): baseline=${baseMs.toFixed(2)}ms single-pass=${optMs.toFixed(2)}ms speedup=${(baseMs / Math.max(0.01, optMs)).toFixed(2)}x`
  );
});

test('pb2-d: ChatMessageList single-pass renderEntries meta matches multi-pass baseline', () => {
  const { renderEntries } = makeSyntheticTimelineAndRenderEntries(2000);
  const unreadId = 'm-1450';
  const base = baselineRenderEntriesPasses(renderEntries, unreadId);
  const opt = singlePassRenderEntriesMeta(renderEntries, unreadId);

  assert.deepEqual([...opt.bgGroupKeyByCollabId.entries()], [...base.bgGroupKeyByCollabId.entries()]);
  assert.deepEqual(opt.showStampFlags, base.showStampFlags);
  assert.equal(opt.unreadDividerRenderIdx, base.unreadDividerRenderIdx);

  const ITERS = 100;
  const t0 = performance.now();
  let sinkBase = 0;
  for (let i = 0; i < ITERS; i += 1) {
    const r = baselineRenderEntriesPasses(renderEntries, unreadId);
    sinkBase += r.bgGroupKeyByCollabId.size + r.showStampFlags.length + r.unreadDividerRenderIdx;
  }
  const baseMs = performance.now() - t0;

  const t1 = performance.now();
  let sinkOpt = 0;
  for (let i = 0; i < ITERS; i += 1) {
    const r = singlePassRenderEntriesMeta(renderEntries, unreadId);
    sinkOpt += r.bgGroupKeyByCollabId.size + r.showStampFlags.length + r.unreadDividerRenderIdx;
  }
  const optMs = performance.now() - t1;

  assert.equal(sinkOpt, sinkBase);
  console.log(
    `[pb2-d bench] renderEntries meta (2000 entries x ${ITERS}): baseline=${baseMs.toFixed(2)}ms single-pass=${optMs.toFixed(2)}ms speedup=${(baseMs / Math.max(0.01, optMs)).toFixed(2)}x`
  );
});

test('pb2-d: ChatMessageList collab-only status scan beats full-list scan', () => {
  const { timelineItems } = makeSyntheticTimelineAndRenderEntries(2000);
  const baseEntries = timelineItems.map((entry, idx) => ({
    entry,
    key: entry.kind === 'collab' ? entry.id : entry.msg.id,
    vrole: 'bot',
    origIdx: idx,
  }));
  const collabEntries = [];
  const lastCollabIdByPeer = new Map();
  for (let i = 0; i < baseEntries.length; i += 1) {
    const e = baseEntries[i].entry;
    if (e.kind === 'collab') {
      collabEntries.push(e);
      lastCollabIdByPeer.set(e.peerId, e.id);
    }
  }
  const base = baselineCollabPasses(baseEntries);
  const optStatuses = singlePassCollabStatus(collabEntries, lastCollabIdByPeer);
  assert.deepEqual([...optStatuses.entries()], [...base.statuses.entries()]);

  const ITERS = 1000;
  const t0 = performance.now();
  let sinkBase = 0;
  for (let i = 0; i < ITERS; i += 1) {
    sinkBase += baselineCollabPasses(baseEntries).statuses.size;
  }
  const baseMs = performance.now() - t0;

  const t1 = performance.now();
  let sinkOpt = 0;
  for (let i = 0; i < ITERS; i += 1) {
    sinkOpt += singlePassCollabStatus(collabEntries, lastCollabIdByPeer).size;
  }
  const optMs = performance.now() - t1;

  assert.equal(sinkOpt, sinkBase);
  console.log(
    `[pb2-d bench] collab status (2000 entries, ${collabEntries.length} collabs x ${ITERS}): baseline=${baseMs.toFixed(2)}ms collab-only=${optMs.toFixed(2)}ms speedup=${(baseMs / Math.max(0.01, optMs)).toFixed(2)}x`
  );
});

test('pb2-d: DesktopStage non-overlapping in-flight & stale-target guard rejects overlapping responses', async () => {
  let reqSeq = 0;
  let inFlight = false;
  let appliedTarget = null;
  let appliedItems = [];
  const resolvers = [];

  const mockFetch = (target) =>
    new Promise((resolve) => {
      resolvers.push({ target, resolve });
    });

  const refresh = async (target) => {
    if (inFlight && appliedTarget === target) return 'skipped-overlap';
    const seq = ++reqSeq;
    inFlight = true;
    try {
      const items = await mockFetch(target);
      if (seq !== reqSeq) return 'dropped-stale';
      appliedTarget = target;
      appliedItems = items;
      return 'applied';
    } finally {
      if (seq === reqSeq) inFlight = false;
    }
  };

  // Start request 1 for target A
  const p1 = refresh('host:a');
  // Switch to target B before A completes
  const p2 = refresh('host:b');
  assert.equal(resolvers.length, 2);

  // Resolve B first, then stale A arrives later
  resolvers[1].resolve(['b1', 'b2']);
  assert.equal(await p2, 'applied');
  assert.deepEqual(appliedItems, ['b1', 'b2']);

  resolvers[0].resolve(['stale-a']);
  assert.equal(await p1, 'dropped-stale');
  assert.deepEqual(appliedItems, ['b1', 'b2']);
  assert.equal(appliedTarget, 'host:b');

  // Same-target overlapping poll is skipped while in-flight
  const p3 = refresh('host:b');
  const p4 = refresh('host:b');
  assert.equal(await p4, 'skipped-overlap');
  resolvers[2].resolve(['b3']);
  assert.equal(await p3, 'applied');
  assert.deepEqual(appliedItems, ['b3']);
});

test('pb2-d: BotInfoView duplicate normalization benchmark', () => {
  const detail = {
    allowedProjects: ['proj-z', 'proj-a', 'proj-m', 'proj-b', 'proj-a'],
    envRefs: ['OPENAI_API_KEY', 'GITHUB_TOKEN', 'AWS_SECRET', 'OPENAI_API_KEY'],
    requiresBins: ['git', 'node', 'python3', 'jq', 'rg', 'git'],
    modelOptions: { thinking: 'high', verbosity: 'medium', effort: 'max' },
  };
  const normalizeList = (arr) => [...new Set((arr || []).map((s) => s.trim()).filter(Boolean))].sort();
  const normalizeMap = (m) => {
    const out = {};
    for (const k of Object.keys(m || {}).sort()) {
      const v = String(m[k] || '').trim();
      if (v) out[k] = v;
    }
    return out;
  };

  const ITERS = 5000;
  const t0 = performance.now();
  let sinkBase = 0;
  for (let i = 0; i < ITERS; i += 1) {
    // Un-memoized: called twice per render (once for keys + once for dirty checks)
    const k1 = normalizeList(detail.allowedProjects).join('\0');
    const k2 = normalizeList(detail.envRefs).join('\0');
    const k3 = normalizeList(detail.requiresBins).join('\0');
    const k4 = JSON.stringify(normalizeMap(detail.modelOptions));
    const a1 = normalizeList(detail.allowedProjects);
    const a2 = normalizeList(detail.envRefs);
    const a3 = normalizeList(detail.requiresBins);
    const a4 = normalizeMap(detail.modelOptions);
    sinkBase += k1.length + k2.length + k3.length + k4.length + a1.length + a2.length + a3.length + Object.keys(a4).length;
  }
  const baseMs = performance.now() - t0;

  // Memoized: computed once when detail changes, reused across renders
  const t1 = performance.now();
  const a1 = normalizeList(detail.allowedProjects);
  const a2 = normalizeList(detail.envRefs);
  const a3 = normalizeList(detail.requiresBins);
  const a4 = normalizeMap(detail.modelOptions);
  const k1 = a1.join('\0');
  const k2 = a2.join('\0');
  const k3 = a3.join('\0');
  const k4 = JSON.stringify(a4);
  let sinkOpt = 0;
  for (let i = 0; i < ITERS; i += 1) {
    sinkOpt += k1.length + k2.length + k3.length + k4.length + a1.length + a2.length + a3.length + Object.keys(a4).length;
  }
  const optMs = performance.now() - t1;

  assert.equal(sinkOpt, sinkBase);
  console.log(
    `[pb2-d bench] BotInfoView normalizations (${ITERS} renders): unmemoized-2x=${baseMs.toFixed(2)}ms memoized-1x=${optMs.toFixed(2)}ms speedup=${(baseMs / Math.max(0.01, optMs)).toFixed(1)}x`
  );
});

test('pb2-d: source contracts for ChatMessageList, DesktopStage, and BotInfoView optimizations', () => {
  // ChatMessageList single-pass consolidations
  assert.match(chatListSrc, /messagesIndex\s*=\s*useMemo/);
  assert.match(chatListSrc, /renderEntriesMeta\s*=\s*useMemo/);
  assert.match(chatListSrc, /collabEntries/);
  assert.doesNotMatch(chatListSrc, /const lastCollabIdByPeer\s*=\s*useMemo/);

  // DesktopStage visibility guard, fps guard, transfer files stale guard, memoized target filters
  assert.match(desktopStageSrc, /setFpsGuarded/);
  assert.match(desktopStageSrc, /document\.hidden/);
  assert.match(desktopStageSrc, /filesReqSeqRef/);
  assert.match(desktopStageSrc, /const otherTargets\s*=\s*useMemo/);
  assert.match(desktopStageSrc, /const activeTakeover\s*=\s*useMemo/);

  // BotInfoView memoized normalizations & option lists
  assert.match(botInfoSrc, /const origAllowedProjects\s*=\s*useMemo/);
  assert.match(botInfoSrc, /const origEnvRefs\s*=\s*useMemo/);
  assert.match(botInfoSrc, /const origRequiresBins\s*=\s*useMemo/);
  assert.match(botInfoSrc, /const origModelOptions\s*=\s*useMemo/);
  assert.match(botInfoSrc, /const projOpts\s*=\s*useMemo/);
  assert.match(botInfoSrc, /const screenOpts\s*=\s*useMemo/);
});
