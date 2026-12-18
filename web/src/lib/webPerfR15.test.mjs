import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';

import {
  prepareMessagesForCache,
  readCachedBotsSnapshot,
  sanitizeCachedBots,
  writeCachedBotsSnapshot,
} from './chatCache.ts';
import { ChatDraftStore } from './chatDrafts.ts';
import {
  applyToolUseEvent,
  buildLinearTimeline,
} from './liveTurn.ts';
import {
  INITIAL_STICKY_MODS,
  applyStickyModifiersToKeyEvent,
  clampViewport,
  computeEdgePanDelta,
  computeEdgePanVelocity,
  consumeStickyModifiers,
  extractPointerStylusFields,
  isDragMovement,
  isTapAndDragStart,
} from '../components/desktop/desktopInteraction.ts';
import {
  removeImageTokenFromDraft,
  splitUserTextWithImageRefs,
} from './inlineImages.ts';
import {
  filterSlashCommands,
  resolveAutocompleteContext,
} from './chatAutocomplete.ts';

function benchMs(fn, iterations) {
  fn(0);
  const t0 = performance.now();
  for (let i = 0; i < iterations; i += 1) fn(i);
  return performance.now() - t0;
}

// --- Baseline reference implementations for equivalence & before/after timing ---

function baselineWriteCachedBotsSnapshot(bots, last, origin, storage, cacheMap) {
  const key = `pebble.botsSnapshot.v1.${origin}`;
  const cleanBots = sanitizeCachedBots(bots);
  const validIds = new Set(cleanBots.map((b) => b.id));
  const cleanLast = {};
  for (const [bid, msg] of Object.entries(last || {})) {
    if (validIds.has(bid) && msg && msg.id && !msg.id.startsWith('tmp-')) {
      cleanLast[bid] = msg;
    }
  }
  const canonical = JSON.stringify({ version: 1, origin, bots: cleanBots, last: cleanLast });
  if (cacheMap.get(key) === canonical) return;
  storage.setItem(key, `{"updatedAt":${Date.now()},${canonical.slice(1)}`);
  cacheMap.set(key, canonical);
}

function baselineFlushDrafts(texts, storage, storageKey) {
  if (texts.size === 0) {
    storage.removeItem(storageKey);
    return;
  }
  const entries = Array.from(texts.entries());
  const trimmed = entries.length > 100 ? entries.slice(entries.length - 100) : entries;
  const obj = {};
  for (const [k, v] of trimmed) obj[k] = v;
  storage.setItem(storageKey, JSON.stringify(obj));
}

function baselineResolveAutocompleteContext(draft, cursorPos) {
  const before = draft.slice(0, Math.min(cursorPos, draft.length));
  const slashMatch = /^\/([^\s]*)$/.exec(before);
  if (slashMatch) {
    return { kind: 'slash', query: slashMatch[1], start: 0, end: before.length };
  }
  const mentionMatch = /(?:^|\s)@([^\s]*)$/.exec(before);
  if (mentionMatch) {
    const tokenStart = before.length - mentionMatch[1].length - 1;
    return { kind: 'mention', query: mentionMatch[1], start: tokenStart, end: before.length };
  }
  return null;
}

function baselineFilterSlashCommands(commands, query) {
  const q = query.toLowerCase();
  return commands.filter(
    (c) => !q || c.name.toLowerCase().includes(q) || (c.description && c.description.toLowerCase().includes(q))
  );
}

const BASELINE_INLINE_RE = /\[(?:Image|\u56fe\u7247)\s*#(\d+)\]/gi;
function baselineSplitUserTextWithImageRefs(text, images) {
  if (!text.trim()) return [];
  if (images.length === 0) return [{ kind: 'text', value: text }];
  const segments = [];
  const referenced = new Set();
  let lastEnd = 0;
  BASELINE_INLINE_RE.lastIndex = 0;
  let match;
  while ((match = BASELINE_INLINE_RE.exec(text)) !== null) {
    const idx = Number.parseInt(match[1], 10);
    if (idx < 1 || idx > images.length) continue;
    if (match.index > lastEnd) segments.push({ kind: 'text', value: text.slice(lastEnd, match.index) });
    segments.push({ kind: 'image', index: idx, media: images[idx - 1] });
    referenced.add(idx);
    lastEnd = match.index + match[0].length;
  }
  if (lastEnd < text.length) segments.push({ kind: 'text', value: text.slice(lastEnd) });
  const unreferenced = [];
  for (let i = 0; i < images.length; i += 1) {
    if (!referenced.has(i + 1)) unreferenced.push({ index: i + 1, media: images[i] });
  }
  if (unreferenced.length > 0) {
    const endsWithSpace = segments.length > 0 && segments[segments.length - 1].kind === 'text' && /\s$/.test(segments[segments.length - 1].value);
    if (segments.length > 0 && !endsWithSpace) segments.push({ kind: 'text', value: ' ' });
    unreferenced.forEach((u, i) => {
      if (i > 0) segments.push({ kind: 'text', value: ' ' });
      segments.push({ kind: 'image', index: u.index, media: u.media });
    });
  }
  return segments;
}

function baselineDesktopHotTick(x, y, mods, ev) {
  const drag = Math.hypot(x - 100, y - 100) >= 4;
  const rawType = ('mouse' || '').toLowerCase();
  const stylus = { pointerType: rawType === 'pen' ? 'pen' : rawType === 'touch' ? 'touch' : 'mouse', pressure: 0.5 };
  const vp = { scale: 2, offsetX: 10, offsetY: 20 };
  const clamped = { scale: vp.scale, offsetX: vp.offsetX, offsetY: vp.offsetY };
  const edge = { vx: 0, vy: 0 };
  const keyed = {
    ...ev,
    ...(mods.ctrl || ev.ctrl ? { ctrl: true } : {}),
    ...(mods.alt || ev.alt ? { alt: true } : {}),
    ...(mods.meta || ev.meta ? { meta: true } : {}),
    ...(mods.shift || ev.shift ? { shift: true } : {}),
  };
  return { drag, stylus, clamped, edge, keyed };
}

function baselineBuildLinearTimelineSingle(liveTurn) {
  const raw = [];
  const activeText = liveTurn.interimText.trim();
  const fallbackText = !activeText ? liveTurn.text.trim() : '';
  const tailText = activeText || fallbackText;
  const tailKind = activeText ? liveTurn.interimKind || 'prose' : fallbackText ? 'prose' : '';
  if (tailText && tailKind) {
    raw.push({
      kind: tailKind,
      seq: liveTurn.segmentSeq > 0 ? liveTurn.segmentSeq : 1,
      order: liveTurn.interimOrder || 0,
      createdAt: liveTurn.startedAt || 0,
      text: tailText,
      isActive: true,
    });
  }
  if (raw.length === 0) return [];
  const entry = raw[0];
  return [
    {
      id: `${entry.kind}-${entry.seq}`,
      kind: entry.kind,
      seq: entry.seq,
      order: entry.order,
      createdAt: entry.createdAt,
      text: entry.text,
      isActive: entry.isActive,
    },
  ];
}

// --- Correctness unit tests ---

test('R15: writeCachedBotsSnapshot skips JSON.stringify/setItem on transient-only bot_status churn and writes on persisted changes', () => {
  const backing = new Map();
  let setCalls = 0;
  const storage = {
    getItem: (k) => backing.get(k) ?? null,
    setItem: (k, v) => {
      setCalls += 1;
      backing.set(k, v);
    },
    removeItem: (k) => backing.delete(k),
  };

  const makeBots = (busy, queued, text) =>
    Array.from({ length: 20 }, (_, i) => ({
      id: `bot-${i}`,
      name: `Bot ${i}`,
      harness: 'claude',
      workspace: `/ws/${i}`,
      busy: i === 0 ? busy : false,
      compacting: false,
      queued: i === 0 ? queued : 0,
      liveTurn: i === 0 && busy ? { turnId: 't1', text } : undefined,
    }));

  const last = {
    'bot-0': { id: 'm1', role: 'assistant', text: 'hello', createdAt: '2026-01-01T00:00:00Z' },
  };

  writeCachedBotsSnapshot(makeBots(false, 0, ''), last, 'https://r15.test', storage);
  assert.equal(setCalls, 1);

  // Transient-only updates (new array + new bot objects, only busy/queued/liveTurn changed)
  writeCachedBotsSnapshot(makeBots(true, 1, 'streaming chunk 1'), last, 'https://r15.test', storage);
  writeCachedBotsSnapshot(makeBots(true, 2, 'streaming chunk 2'), last, 'https://r15.test', storage);
  writeCachedBotsSnapshot(makeBots(false, 0, ''), last, 'https://r15.test', storage);
  assert.equal(setCalls, 1, 'transient-only updates must not trigger storage writes');

  // Persisted field change (name changed) MUST write
  const renamed = makeBots(false, 0, '');
  renamed[3] = { ...renamed[3], name: 'Bot 3 Renamed' };
  writeCachedBotsSnapshot(renamed, last, 'https://r15.test', storage);
  assert.equal(setCalls, 2);
  const hydrated = readCachedBotsSnapshot('https://r15.test', storage);
  assert.equal(hydrated?.bots[3].name, 'Bot 3 Renamed');

  // prepareMessagesForCache returns original array ref when all durable and <= limit
  const durableMsgs = Array.from({ length: 50 }, (_, i) => ({
    id: `msg-${i}`,
    role: 'assistant',
    text: `body ${i}`,
  }));
  assert.equal(prepareMessagesForCache(durableMsgs, 200), durableMsgs);
  assert.equal(prepareMessagesForCache(durableMsgs, 10).length, 10);
  const withSynthetic = [...durableMsgs, { id: 'local-1', role: 'user', text: 'x', pending: true }];
  assert.equal(prepareMessagesForCache(withSynthetic, 200).length, 50);
});

test('R15: ChatDraftStore skips clean flushPersist calls and caps persisted entries to 100 without Array.from', () => {
  const backing = new Map();
  let setCalls = 0;
  let removeCalls = 0;
  const storage = {
    getItem: (k) => backing.get(k) ?? null,
    setItem: (k, v) => {
      setCalls += 1;
      backing.set(k, v);
    },
    removeItem: (k) => {
      removeCalls += 1;
      backing.delete(k);
    },
  };
  const store = new ChatDraftStore({ scope: 'r15-drafts', storage, persistDelayMs: 5000 });
  // Initial clean flush is a no-op
  store.flushPersist();
  assert.equal(setCalls, 0);
  assert.equal(removeCalls, 0);

  for (let i = 0; i < 110; i += 1) {
    store.setText(`bot:b${i}`, `draft text ${i}`);
  }
  store.flushPersist();
  assert.equal(setCalls, 1);
  // Repeated clean flushes do not re-serialize
  store.flushPersist();
  store.flushPersist();
  assert.equal(setCalls, 1);

  const saved = JSON.parse(backing.get('pebble.chatDrafts.v1.r15-drafts'));
  assert.equal(Object.keys(saved).length, 100);
  assert.equal(saved['bot:b0'], undefined);
  assert.equal(saved['bot:b10'], 'draft text 10');
  assert.equal(saved['bot:b109'], 'draft text 109');
});

test('R15: buildLinearTimeline & applyToolUseEvent preserve exact ordering, deduplication, and monotonic appends', () => {
  const emptyTurn = {
    turnId: 't1',
    text: '',
    steps: [],
    lastTool: '',
    toolCount: 0,
    startedAt: 1000,
    segmentSeq: 0,
    interimKind: '',
    interimText: '',
    segments: [],
  };
  assert.deepEqual(buildLinearTimeline(emptyTurn), []);

  const proseOnly = {
    ...emptyTurn,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: 'Streaming reply token by token...',
  };
  assert.deepEqual(buildLinearTimeline(proseOnly), baselineBuildLinearTimelineSingle(proseOnly));

  let map = {};
  for (let s = 1; s <= 15; s += 1) {
    map = applyToolUseEvent(map, 'bot-1', {
      turnId: 't1',
      tool: `Read file_${s}.ts`,
      seq: s,
      order: s,
      createdAt: 1000 + s * 10,
    });
  }
  assert.equal(map['bot-1'].steps.length, 15);
  assert.equal(map['bot-1'].steps[14].seq, 15);

  const timeline = buildLinearTimeline({
    ...map['bot-1'],
    segments: [
      { seq: 1, kind: 'thought', text: 'Inspecting files', createdAt: 1005, order: 1 },
      { seq: 2, kind: 'prose', text: 'Found root cause', createdAt: 1200, order: 20 },
    ],
    segmentSeq: 3,
    interimKind: 'prose',
    interimText: 'Applying patch now',
    interimOrder: 21,
  });
  assert.equal(timeline.length, 4);
  assert.equal(timeline[0].kind, 'thought');
  assert.equal(timeline[1].kind, 'tool_burst');
  assert.equal(timeline[1].steps.length, 15);
  assert.equal(timeline[2].kind, 'prose');
  assert.equal(timeline[3].isActive, true);
});

test('R15: desktopInteraction hot-path helpers preserve exact semantics and reference stability', () => {
  assert.equal(isDragMovement(0, 0, 3, 4, 5), true);
  assert.equal(isDragMovement(0, 0, 2, 2, 5), false);
  assert.equal(isDragMovement(0, 0, 0, 0, 0), true);

  const tap = { at: 1000, x: 50, y: 50 };
  assert.equal(isTapAndDragStart(tap, 60, 60, 1100), true);
  assert.equal(isTapAndDragStart(tap, 100, 100, 1100), false);
  assert.equal(isTapAndDragStart(tap, 50, 50, 1500), false);

  assert.deepEqual(extractPointerStylusFields({ pointerType: 'mouse', pressure: 0.5 }), {
    pointerType: 'mouse',
    pressure: 0.5,
  });
  assert.deepEqual(extractPointerStylusFields({ pointerType: 'PEN', tiltX: 12.4, tiltY: -95 }), {
    pointerType: 'pen',
    tiltX: 12,
    tiltY: -90,
  });

  const vp = { scale: 2, offsetX: 10, offsetY: -20 };
  assert.equal(clampViewport(vp, 1000, 600), vp, 'already-clamped viewport preserves object reference');

  const zeroVel1 = computeEdgePanVelocity(500, 300, 1000, 600);
  const zeroVel2 = computeEdgePanVelocity(500, 300, 1000, 600);
  assert.equal(zeroVel1, zeroVel2);
  assert.deepEqual(zeroVel1, { vx: 0, vy: 0 });
  assert.equal(
    computeEdgePanDelta(500, 300, 1000, 600, 16),
    computeEdgePanDelta(500, 300, 1000, 600, 16)
  );

  const keyEv = { kind: 'key', key: 'a', code: 'KeyA' };
  assert.equal(applyStickyModifiersToKeyEvent(keyEv, INITIAL_STICKY_MODS), keyEv);
  assert.deepEqual(
    applyStickyModifiersToKeyEvent(keyEv, { ctrl: true, alt: false, meta: false, shift: false }),
    { kind: 'key', key: 'a', code: 'KeyA', ctrl: true }
  );
  assert.equal(consumeStickyModifiers(INITIAL_STICKY_MODS), consumeStickyModifiers(INITIAL_STICKY_MODS));
});

test('R15: inlineImages fast paths match baseline on plain text, inline tokens, and unreferenced images', () => {
  const imgs = [
    { id: 'i1', url: '/img/1.png', mime: 'image/png' },
    { id: 'i2', url: '/img/2.png', mime: 'image/png' },
  ];
  const samples = [
    '',
    '   \t\n ',
    'Please inspect these two screenshots carefully',
    'Trailing space ',
    'Compare [Image #1] with [Image #2] please',
    'Only first [Image #1] referenced',
  ];
  for (const s of samples) {
    assert.deepEqual(splitUserTextWithImageRefs(s, imgs), baselineSplitUserTextWithImageRefs(s, imgs));
    assert.deepEqual(splitUserTextWithImageRefs(s, []), baselineSplitUserTextWithImageRefs(s, []));
  }
  assert.equal(removeImageTokenFromDraft('no tokens at all here', 1), 'no tokens at all here');
  assert.equal(removeImageTokenFromDraft('Look at [Image #1] and [Image #2]', 1), 'Look at and [Image #1]');
});

test('R15: chatAutocomplete resolveAutocompleteContext & filterSlashCommands match baseline across all edge cases', () => {
  const cases = [
    ['', 0],
    ['hello world', 11],
    ['/st', 3],
    ['/status extra', 13],
    ['/status extra', 4],
    ['@alice', 6],
    ['hi @bob', 7],
    ['hi @bob ', 8],
    ['email test@example.com', 22],
    ['foo @a@b', 8],
    ['multiline\n@carol', 16],
    ['just typing a long paragraph without any triggers at all', 56],
  ];
  for (const [draft, pos] of cases) {
    assert.deepEqual(
      resolveAutocompleteContext(draft, pos),
      baselineResolveAutocompleteContext(draft, pos),
      `mismatch for draft=${JSON.stringify(draft)} pos=${pos}`
    );
  }

  const cmds = Array.from({ length: 60 }, (_, i) => ({
    name: i === 12 ? 'compact' : `cmd-${i}`,
    description: i === 25 ? 'Compact conversation context window' : `Description for command ${i}`,
  }));
  for (const q of ['', 'com', 'COMPACT', 'cmd-4', 'nonexistent']) {
    assert.deepEqual(filterSlashCommands(cmds, q), baselineFilterSlashCommands(cmds, q));
  }
  assert.equal(filterSlashCommands(cmds, ''), cmds, 'empty query returns original array ref');
});

// --- Before vs After micro-benchmarks ---

test('R15 micro-benchmarks: before vs after timings', () => {
  const rows = [];
  const record = (name, beforeMs, afterMs) => {
    const speedup = beforeMs / Math.max(afterMs, 0.0001);
    rows.push({ name, beforeMs, afterMs, speedup });
  };

  // 1. writeCachedBotsSnapshot transient bot_status churn
  const backingA = new Map();
  const backingB = new Map();
  const storageA = { setItem: (k, v) => backingA.set(k, v) };
  const storageB = { setItem: (k, v) => backingB.set(k, v) };
  const baseCacheMap = new Map();
  const baseBots = Array.from({ length: 40 }, (_, i) => ({
    id: `bot-${i}`,
    name: `Bot ${i}`,
    harness: 'claude',
    workspace: `/Users/dev/project-${i}`,
    model: 'claude-sonnet-4',
    busy: false,
    compacting: false,
    queued: 0,
  }));
  const lastMap = Object.fromEntries(
    baseBots.map((b, i) => [b.id, { id: `m-${i}`, role: 'assistant', text: `Last message from ${b.name}` }])
  );
  baselineWriteCachedBotsSnapshot(baseBots, lastMap, 'https://bench.local', storageA, baseCacheMap);
  writeCachedBotsSnapshot(baseBots, lastMap, 'https://bench.local', storageB);
  const churnSnapshots = Array.from({ length: 10 }, (_, k) =>
    baseBots.map((b, idx) => (idx === 0 ? { ...b, busy: true, queued: k, liveTurn: { turnId: 't1', text: 'chunk ' + k } } : b))
  );
  const snapBefore = benchMs(
    (i) => baselineWriteCachedBotsSnapshot(churnSnapshots[i % 10], lastMap, 'https://bench.local', storageA, baseCacheMap),
    3_000
  );
  const snapAfter = benchMs(
    (i) => writeCachedBotsSnapshot(churnSnapshots[i % 10], lastMap, 'https://bench.local', storageB),
    3_000
  );
  record('writeCachedBotsSnapshot churn (3k)', snapBefore, snapAfter);

  // 2. ChatDraftStore clean flushPersist (blur / visibilitychange / unmount)
  const draftMap = new Map();
  const draftBacking = new Map();
  const draftStorage = {
    getItem: (k) => draftBacking.get(k) ?? null,
    setItem: (k, v) => draftBacking.set(k, v),
    removeItem: (k) => draftBacking.delete(k),
  };
  const draftStore = new ChatDraftStore({ scope: 'bench-drafts', storage: draftStorage, persistDelayMs: 5000 });
  for (let i = 0; i < 60; i += 1) {
    draftMap.set(`bot:b${i}`, `Working draft message content for bot ${i}`);
    draftStore.setText(`bot:b${i}`, `Working draft message content for bot ${i}`);
  }
  draftStore.flushPersist();
  const draftBefore = benchMs(() => baselineFlushDrafts(draftMap, draftStorage, 'pebble.chatDrafts.v1.bench'), 5_000);
  const draftAfter = benchMs(() => draftStore.flushPersist(), 5_000);
  record('ChatDraftStore clean flush (5k)', draftBefore, draftAfter);

  // 3. buildLinearTimeline streaming prose fast path
  const liveTurn = {
    turnId: 't-bench',
    text: 'Streaming assistant output...',
    steps: [],
    lastTool: '',
    toolCount: 0,
    startedAt: 1700000000000,
    segmentSeq: 1,
    interimKind: 'prose',
    interimText: 'Streaming assistant output with plenty of markdown text and code blocks',
    segments: [],
  };
  const ltBefore = benchMs(() => baselineBuildLinearTimelineSingle(liveTurn), 100_000);
  const ltAfter = benchMs(() => buildLinearTimeline(liveTurn), 100_000);
  record('buildLinearTimeline prose (100k)', ltBefore, ltAfter);

  // 4. desktopInteraction 120Hz pointer/key hot path
  const keyEv = { kind: 'key', key: 'a', code: 'KeyA' };
  const vp = { scale: 2, offsetX: 10, offsetY: 20 };
  const dtBefore = benchMs((i) => baselineDesktopHotTick(100 + (i & 7), 100 + (i & 7), INITIAL_STICKY_MODS, keyEv), 200_000);
  const dtAfter = benchMs((i) => {
    const drag = isDragMovement(100, 100, 100 + (i & 7), 100 + (i & 7), 4);
    const stylus = extractPointerStylusFields({ pointerType: 'mouse', pressure: 0.5 });
    const clamped = clampViewport(vp, 1000, 600);
    const edge = computeEdgePanVelocity(500, 300, 1000, 600);
    const keyed = applyStickyModifiersToKeyEvent(keyEv, INITIAL_STICKY_MODS);
    return { drag, stylus, clamped, edge, keyed };
  }, 200_000);
  record('desktopInteraction tick (200k)', dtBefore, dtAfter);

  // 5. splitUserTextWithImageRefs (plain prompt + 2 attached images)
  const longPrompt = 'Please review the attached architecture screenshots and summarize the differences. '.repeat(8);
  const twoImgs = [
    { id: 'img-1', url: '/m/1.png', mime: 'image/png' },
    { id: 'img-2', url: '/m/2.png', mime: 'image/png' },
  ];
  const imgBefore = benchMs(() => baselineSplitUserTextWithImageRefs(longPrompt, twoImgs), 50_000);
  const imgAfter = benchMs(() => splitUserTextWithImageRefs(longPrompt, twoImgs), 50_000);
  record('splitUserTextWithImageRefs (50k)', imgBefore, imgAfter);

  // 6. chatAutocomplete (keystroke context + slash command filter)
  const longDraft = 'Writing a normal message in the chat composer without slash or mention triggers '.repeat(6);
  const cmdList = Array.from({ length: 80 }, (_, i) => ({
    name: `command-${i}`,
    description: `Execute workflow action number ${i} on the active workspace`,
  }));
  const acBefore = benchMs((i) => {
    baselineResolveAutocompleteContext(longDraft, longDraft.length - (i & 15));
    baselineFilterSlashCommands(cmdList, 'action');
  }, 20_000);
  const acAfter = benchMs((i) => {
    resolveAutocompleteContext(longDraft, longDraft.length - (i & 15));
    filterSlashCommands(cmdList, 'action');
  }, 20_000);
  record('chatAutocomplete keystroke (20k)', acBefore, acAfter);

  console.log('\n[R15 Web Perf Benchmarks]');
  for (const r of rows) {
    console.log(
      `  ${r.name.padEnd(38)} before=${r.beforeMs.toFixed(2)}ms  after=${r.afterMs.toFixed(2)}ms  speedup=${r.speedup.toFixed(2)}x`
    );
  }
  assert.ok(rows.every((r) => Number.isFinite(r.afterMs) && r.afterMs >= 0));
});
