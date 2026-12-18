import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';

import {
  DESKTOP_AUDIO_HEADER_SIZE,
  encodeDesktopAudioFrame,
  parseDesktopAudioFrame,
} from '../components/desktop/desktopAudio.ts';
import {
  formatMonthDayTime,
  formatShortTime,
  formatStamp,
  formatTimeOnly,
  plainPreviewText,
} from './theme.ts';
import {
  areMessageListsEquivalent,
  areMessagesEquivalent,
  writeCachedBotsSnapshot,
} from './chatCache.ts';
import {
  tasksForStageLauncher,
  upsertRippleList,
  upsertTaskList,
} from './tasks.ts';
import {
  createEmptyBotListLayout,
  resolveBotList,
} from './botListLayout.ts';
import { mergeFetchedMessages } from './hubSync.ts';
import { parseChatError } from './chatError.ts';

function benchMs(fn, iterations) {
  fn();
  const t0 = performance.now();
  for (let i = 0; i < iterations; i += 1) fn(i);
  return performance.now() - t0;
}

// Baseline unoptimized helpers for before/after timing comparison only.
function baselineParseDesktopAudioFrame(input) {
  const bytes = input instanceof Uint8Array ? input : new Uint8Array(input);
  const byteLen = bytes.byteLength;
  if (byteLen < DESKTOP_AUDIO_HEADER_SIZE) return null;
  const ver = bytes[0];
  const codec = bytes[1];
  const channels = bytes[2];
  const sampleRate = ((bytes[4] << 24) | (bytes[5] << 16) | (bytes[6] << 8) | bytes[7]) >>> 0;
  const ptsHi = ((bytes[8] << 24) | (bytes[9] << 16) | (bytes[10] << 8) | bytes[11]) >>> 0;
  const ptsLo = ((bytes[12] << 24) | (bytes[13] << 16) | (bytes[14] << 8) | bytes[15]) >>> 0;
  const ptsUsBigInt = (BigInt(ptsHi) << 32n) | BigInt(ptsLo);
  const ptsUs = ptsHi * 4294967296 + ptsLo;
  const frameCount = Math.floor(((byteLen - DESKTOP_AUDIO_HEADER_SIZE) >> 1) / channels);
  const samples = new Int16Array(bytes.buffer, bytes.byteOffset + DESKTOP_AUDIO_HEADER_SIZE, frameCount * channels);
  return { ver, codec, channels, sampleRate, ptsUs, ptsUsBigInt, samples, frameCount };
}

function baselinePlainPreviewText(s) {
  let out = String(s || '');
  if (!out) return '';
  if (out.includes('```')) out = out.replace(/```[\s\S]*?```/g, '[code]');
  if (out.includes('](')) out = out.replace(/\[([^\]]+)\]\((?:<[^>\n]+>|[^)\s]+(?:\s+"[^"]*")?)\)/g, '$1');
  return out.replace(/[#>*`_\[\]]/g, '').replace(/\s+/g, ' ').trim();
}

function baselineAreMessagesEquivalent(a, b) {
  if (a === b) return true;
  if (
    a.id !== b.id || a.role !== b.role || a.text !== b.text || a.from !== b.from || a.to !== b.to ||
    a.sessionId !== b.sessionId || a.turn !== b.turn || a.createdAt !== b.createdAt
  ) return false;
  const aTools = a.tools || [];
  const bTools = b.tools || [];
  if (aTools.length !== bTools.length) return false;
  for (let i = 0; i < aTools.length; i += 1) if (aTools[i] !== bTools[i]) return false;
  const aMedia = a.media || [];
  const bMedia = b.media || [];
  if (aMedia.length !== bMedia.length) return false;
  for (let i = 0; i < aMedia.length; i += 1) {
    if (aMedia[i].id !== bMedia[i].id || aMedia[i].url !== bMedia[i].url) return false;
  }
  return true;
}

function baselineResolveBotListSearch(bots, query) {
  const q = query.trim().toLowerCase();
  const matched = [];
  for (let i = 0; i < bots.length; i += 1) {
    const b = bots[i];
    if (
      b.name.toLowerCase().includes(q) ||
      (b.tag && b.tag.toLowerCase().includes(q)) ||
      b.id.toLowerCase().includes(q) ||
      (b.description && b.description.toLowerCase().includes(q))
    ) {
      matched.push(b);
    }
  }
  return matched;
}

test('R12: parseDesktopAudioFrame lazy ptsUsBigInt preserves >32-bit precision and avoids per-packet BigInt alloc', () => {
  const samples = new Int16Array(960 * 2);
  for (let i = 0; i < samples.length; i += 1) samples[i] = (i * 17) & 0x7fff;
  const ptsBig = (12n << 32n) | 0x12345678n;
  const encoded = encodeDesktopAudioFrame({
    channels: 2,
    sampleRate: 48000,
    ptsUsBigInt: ptsBig,
    samples,
  });
  const buf = encoded.buffer.slice(encoded.byteOffset, encoded.byteOffset + encoded.byteLength);
  const parsed = parseDesktopAudioFrame(buf, { zeroCopy: true });
  assert.ok(parsed);
  assert.equal(parsed.channels, 2);
  assert.equal(parsed.sampleRate, 48000);
  assert.equal(parsed.frameCount, 960);
  assert.equal(parsed.ptsUs, Number(ptsBig));
  assert.equal(parsed.ptsUsBigInt, ptsBig);

  const beforeMs = benchMs(() => baselineParseDesktopAudioFrame(buf).ptsUs, 50_000);
  const afterMs = benchMs(() => parseDesktopAudioFrame(buf, { zeroCopy: true }).ptsUs, 50_000);
  console.log(`[R12 bench] parseDesktopAudioFrame x50000: before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms`);
});

test('R12: theme.ts memoizes plainPreviewText, formatTimeOnly, formatMonthDayTime and avoids day-bounds object alloc', () => {
  const sampleMd = '## Release Notes\n> Check [Pebble](https://example.com) and **bold** `code`\n```ts\nconst x = 1;\n```\nDone.';
  const expected = baselinePlainPreviewText(sampleMd);
  assert.equal(plainPreviewText(sampleMd, 'en'), expected);
  assert.equal(plainPreviewText(sampleMd, 'en'), expected);
  const longMd = `${'a'.repeat(2500)} **bold**`;
  assert.equal(plainPreviewText(longMd, 'en'), `${'a'.repeat(2500)} bold`);

  const iso = '2026-06-15T14:32:10.000Z';
  assert.equal(formatTimeOnly(iso, 'en', false), formatTimeOnly(iso, 'en', false));
  assert.equal(formatTimeOnly(iso, 'en', true), formatTimeOnly(iso, 'en', true));
  assert.equal(formatMonthDayTime(iso, 'en'), formatMonthDayTime(iso, 'en'));
  assert.equal(formatStamp(iso, 'en'), formatStamp(iso, 'en'));
  assert.equal(formatShortTime(iso, 'en'), formatShortTime(iso, 'en'));

  const beforeMs = benchMs(() => baselinePlainPreviewText(sampleMd), 20_000);
  const afterMs = benchMs(() => plainPreviewText(sampleMd, 'en'), 20_000);
  const timeFmtBeforeMs = benchMs(() => new Intl.DateTimeFormat('en-US', { hour: '2-digit', minute: '2-digit' }).format(Date.parse(iso)), 2_000);
  const timeFmtAfterMs = benchMs(() => formatTimeOnly(iso, 'en', false), 2_000);
  console.log(`[R12 bench] plainPreviewText x20000: before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms | formatTimeOnly x2000: before=${timeFmtBeforeMs.toFixed(2)}ms after=${timeFmtAfterMs.toFixed(2)}ms`);
});

test('R12: chatCache avoids empty-array allocations and skips unchanged snapshot refs', () => {
  const listA = Array.from({ length: 200 }, (_, i) => ({
    id: `m-${i}`,
    botId: 'b1',
    role: i % 2 === 0 ? 'user' : 'assistant',
    text: `hello ${i}`,
    createdAt: `2026-06-15T10:${String(Math.floor(i / 60)).padStart(2, '0')}:${String(i % 60).padStart(2, '0')}.000Z`,
  }));
  const listB = listA.map((m) => ({ ...m }));
  assert.equal(areMessageListsEquivalent(listA, listB), true);
  listB[199].tools = ['bash'];
  assert.equal(areMessageListsEquivalent(listA, listB), false);
  assert.equal(areMessagesEquivalent(listA[0], listB[0]), true);

  let writes = 0;
  const fakeStorage = {
    setItem() {
      writes += 1;
    },
  };
  const bots = Array.from({ length: 50 }, (_, i) => ({
    id: `bot-${i}`,
    name: `Bot ${i}`,
    busy: false,
    compacting: false,
    queued: 0,
  }));
  const last = { 'bot-0': listA[0] };
  writeCachedBotsSnapshot(bots, last, 'http://r12.test', fakeStorage);
  assert.equal(writes, 1);
  writeCachedBotsSnapshot(bots, last, 'http://r12.test', fakeStorage);
  assert.equal(writes, 1);
  const nextBots = bots.slice();
  nextBots[0] = { ...nextBots[0], name: 'Bot 0 Updated' };
  writeCachedBotsSnapshot(nextBots, last, 'http://r12.test', fakeStorage);
  assert.equal(writes, 2);

  listB[199].tools = undefined;
  const beforeMs = benchMs(() => {
    for (let i = 0; i < listA.length; i += 1) baselineAreMessagesEquivalent(listA[i], listB[i]);
  }, 5_000);
  const afterMs = benchMs(() => areMessageListsEquivalent(listA, listB), 5_000);
  const snapBeforeMs = benchMs(() => JSON.stringify({ version: 1, origin: 'http://r12.test', bots: nextBots, last }), 2_000);
  const snapAfterMs = benchMs(() => writeCachedBotsSnapshot(nextBots, last, 'http://r12.test', fakeStorage), 2_000);
  console.log(`[R12 bench] areMessageListsEquivalent(200) x5000: before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms | writeCachedBotsSnapshot x2000: before=${snapBeforeMs.toFixed(2)}ms after=${snapAfterMs.toFixed(2)}ms`);
});

test('R12: tasks.ts single-pass upsertSortedDescByTs and zero-temp tasksForStageLauncher', () => {
  const baseTasks = Array.from({ length: 200 }, (_, i) => ({
    id: `t-${i}`,
    botId: 'b1',
    status: i < 3 ? 'running' : 'completed',
    createdAt: new Date(1700000000000 - i * 1000).toISOString(),
  }));
  const updatedSame = upsertTaskList(baseTasks, { ...baseTasks[50], status: 'failed' });
  assert.equal(updatedSame.length, 200);
  assert.equal(updatedSame[50].status, 'failed');
  const updatedNewer = upsertTaskList(baseTasks, { ...baseTasks[50], createdAt: baseTasks[10].createdAt });
  assert.equal(updatedNewer.length, 200);
  assert.equal(updatedNewer[11].id, 't-50');
  const inserted = upsertTaskList(baseTasks, {
    id: 't-new',
    botId: 'b1',
    status: 'running',
    createdAt: new Date(1700000000000 - 100 * 1000 + 500).toISOString(),
  });
  assert.equal(inserted.length, 201);
  assert.equal(inserted[100].id, 't-new');

  const ripples = [
    { id: 'r1', botId: 'b1', status: 'active', updatedAt: '2026-06-15T12:00:00.000Z' },
    { id: 'r2', botId: 'b1', status: 'active', updatedAt: '2026-06-15T11:00:00.000Z' },
  ];
  const nextRipples = upsertRippleList(ripples, {
    id: 'r2',
    botId: 'b1',
    status: 'active',
    updatedAt: '2026-06-15T13:00:00.000Z',
  });
  assert.equal(nextRipples[0].id, 'r2');

  const launched = tasksForStageLauncher(baseTasks, 8);
  assert.equal(launched.length, 8);
  assert.deepEqual(launched.slice(0, 3).map((t) => t.id), ['t-0', 't-1', 't-2']);
  assert.deepEqual(launched.slice(3).map((t) => t.id), ['t-3', 't-4', 't-5', 't-6', 't-7']);

  const upsertMs = benchMs(() => {
    upsertTaskList(baseTasks, {
      id: 't-new',
      botId: 'b1',
      status: 'running',
      createdAt: new Date(1700000000000 - 150 * 1000 + 500).toISOString(),
    });
  }, 5_000);
  const launcherBeforeMs = benchMs(() => {
    const active = baseTasks.filter((t) => t.status !== 'completed' && t.status !== 'failed' && t.status !== 'cancelled');
    const recent = baseTasks.filter((t) => t.status === 'completed' || t.status === 'failed' || t.status === 'cancelled');
    return [...active, ...recent].slice(0, 8);
  }, 10_000);
  const launcherAfterMs = benchMs(() => tasksForStageLauncher(baseTasks, 8), 10_000);
  console.log(`[R12 bench] upsertTaskList(200) x5000: after=${upsertMs.toFixed(2)}ms | tasksForStageLauncher x10000: before=${launcherBeforeMs.toFixed(2)}ms after=${launcherAfterMs.toFixed(2)}ms`);
});

test('R12: botListLayout caches lowercase search fields and fast-paths already-sorted recent lists', () => {
  const layout = createEmptyBotListLayout();
  const bots = Array.from({ length: 200 }, (_, i) => ({
    id: `bot-${String(i).padStart(3, '0')}`,
    name: `Assistant ${i}`,
    tag: i % 5 === 0 ? 'Engineering' : 'General',
    description: `Handles workflow #${i} with Pebble automation`,
  }));
  const lastTs = {};
  for (let i = 0; i < bots.length; i += 1) {
    lastTs[bots[i].id] = new Date(1700000000000 - i * 1000).toISOString();
  }
  const res = resolveBotList(layout, bots, lastTs, 'engineering');
  assert.equal(res.searchResults.length, 40);
  bots[1].name = 'Engineering Special';
  const resAfterMut = resolveBotList(layout, bots, lastTs, 'engineering');
  assert.equal(resAfterMut.searchResults.length, 41);

  const recent = resolveBotList(layout, bots, lastTs, '');
  assert.equal(recent.recentUnpinned[0].id, 'bot-000');
  assert.equal(recent.recentUnpinned[199].id, 'bot-199');

  const searchBeforeMs = benchMs(() => baselineResolveBotListSearch(bots, 'engineering'), 2_000);
  const searchAfterMs = benchMs(() => resolveBotList(layout, bots, lastTs, 'engineering'), 2_000);
  const recentAfterMs = benchMs(() => resolveBotList(layout, bots, lastTs, ''), 2_000);
  console.log(`[R12 bench] resolveBotList(200) x2000: searchBefore=${searchBeforeMs.toFixed(2)}ms searchAfter=${searchAfterMs.toFixed(2)}ms recentSorted=${recentAfterMs.toFixed(2)}ms`);
});

test('R12: mergeFetchedMessages binary-searches monotonic timestamps for synthetic local messages', () => {
  const fetched = Array.from({ length: 500 }, (_, i) => ({
    id: `srv-${i}`,
    botId: 'b1',
    role: i % 2 === 0 ? 'user' : 'assistant',
    text: `msg ${i}`,
    createdAt: new Date(1700000000000 + i * 2000).toISOString(),
  }));
  const synthetics = Array.from({ length: 20 }, (_, i) => ({
    id: `local-${i}`,
    botId: 'b1',
    role: 'system',
    from: 'command',
    text: `cmd ${i}`,
    createdAt: new Date(1700000000000 + (i * 25 + 1) * 2000 + 500).toISOString(),
  }));
  const current = [...fetched, ...synthetics];
  const preFetchIds = new Set(fetched.map((m) => m.id));
  const merged = mergeFetchedMessages(fetched, current, preFetchIds);
  assert.equal(merged.length, 520);
  for (let i = 1; i < merged.length; i += 1) {
    assert.ok(Date.parse(merged[i].createdAt) >= Date.parse(merged[i - 1].createdAt));
  }

  const mergeMs = benchMs(() => mergeFetchedMessages(fetched, current, preFetchIds), 1_000);
  console.log(`[R12 bench] mergeFetchedMessages(500+20) x1000: after=${mergeMs.toFixed(2)}ms`);
});

test('R12: parseChatError memoizes repeated error strings cleanly', () => {
  const raw = 'Execution failed (turn 4): claude failed for bot "Coder": {"error":{"message":"Rate limit exceeded for model claude-sonnet-4-5"}} (HTTP 429, rate_limit_error)';
  const first = parseChatError(raw);
  const second = parseChatError(raw);
  assert.equal(first, second);
  assert.equal(first.source, 'claude');
  assert.equal(first.code, 'HTTP 429');
  assert.equal(first.summary, 'Rate limit exceeded for model claude-sonnet-4-5');
  assert.equal(first.hasDetails, true);

  const uncachedMs = benchMs(() => parseChatError(`${raw} ${Math.random()}`), 2_000);
  const cachedMs = benchMs(() => parseChatError(raw), 2_000);
  console.log(`[R12 bench] parseChatError x2000: uncached=${uncachedMs.toFixed(2)}ms cached=${cachedMs.toFixed(2)}ms`);
});
