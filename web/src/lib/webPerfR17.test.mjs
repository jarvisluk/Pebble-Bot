import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';

import { renderMarkdownHtml } from './markdown.ts';
import {
  formatTimeOnly,
  formatMonthDayTime,
  formatStamp,
  formatShortTime,
  plainPreviewText,
} from './theme.ts';
import {
  groupIdForBot,
  flattenedManualBotIds,
  resolveBotList,
} from './botListLayout.ts';
import {
  ALL_PERMISSION_MODES,
  splitThinkingLevelSuffix,
  groupModelVariants,
  findGroupedModel,
  resolveHarnessDefaultModel,
  resolveHarnessPermissionModes,
  harnessSupportsNativeSandbox,
  normalizePermissionMode,
  clampPermissionMode,
} from './composerModel.ts';
import {
  parseLoopbackHttpLink,
  classifyMarkdownHref,
  resolveWorkspaceLink,
} from './workspaceLinks.ts';
import {
  classifyToolName,
  summarizeToolCounts,
  normalizeToolLabel,
} from './toolSummary.ts';
import { shallowPropsEqual } from './reactMemo.ts';
import {
  EMPTY_BOT_STAGE_STATE,
  createFileTab,
  createBrowserTab,
  upsertTab,
} from './stageTabs.ts';
import {
  decodeBase64Bytes,
  TerminalWriteBatcher,
} from './terminalWriteBatcher.ts';

function benchMs(fn, iterations) {
  for (let w = 0; w < Math.min(20, iterations); w += 1) fn(w);
  const t0 = performance.now();
  for (let i = 0; i < iterations; i += 1) fn(i);
  return performance.now() - t0;
}

// ---------------------------------------------------------------------------
// Baseline reference implementations for equivalence & before/after timing
// ---------------------------------------------------------------------------

function baselineShallowPropsEqual(prev, next) {
  const prevKeys = Object.keys(prev);
  const nextKeys = Object.keys(next);
  if (prevKeys.length !== nextKeys.length) return false;
  for (let i = 0; i < prevKeys.length; i += 1) {
    const k = prevKeys[i];
    if (!Object.prototype.hasOwnProperty.call(next, k) || !Object.is(prev[k], next[k])) {
      return false;
    }
  }
  return true;
}

const BASELINE_PREVIEW_CODE_FENCE_RE = /```[\s\S]*?```/g;
const BASELINE_PREVIEW_MD_LINK_RE = /\[([^\]]+)\]\((?:<[^>\n]+>|[^)\s]+(?:\s+"[^"]*")?)\)/g;
const BASELINE_PREVIEW_MD_PUNCT_RE = /[#>*`_\[\]]/g;
const BASELINE_PREVIEW_WS_RE = /\s+/g;

function baselinePlainPreviewText(raw, lang = 'en') {
  const s = String(raw || '');
  if (!s) return '';
  let out = s;
  if (out.includes('```')) {
    out = out.replace(BASELINE_PREVIEW_CODE_FENCE_RE, lang === 'zh-CN' ? '[代码]' : '[code]');
  }
  if (out.includes('](')) {
    out = out.replace(BASELINE_PREVIEW_MD_LINK_RE, '$1');
  }
  return out
    .replace(BASELINE_PREVIEW_MD_PUNCT_RE, '')
    .replace(BASELINE_PREVIEW_WS_RE, ' ')
    .trim();
}

function baselineGroupIdForBot(state, botId) {
  for (const g of state.groups) {
    if (g.botIds.includes(botId)) return g.id;
  }
  return null;
}

function baselineResolveBotList(state, bots, lastTimestamps, query) {
  const q = query.trim().toLowerCase();
  const pinnedSet = new Set(state.pinnedIds);
  const pinnedRank = new Map(state.pinnedIds.map((id, i) => [id, i]));
  const botMap = new Map(bots.map((b) => [b.id, b]));
  const groupMap = new Map(state.groups.map((g) => [g.id, g]));

  if (q) {
    const matched = bots.filter((b) => {
      const name = b.name.toLowerCase();
      const tag = (b.tag || '').toLowerCase();
      const desc = (b.description || '').toLowerCase();
      return name.includes(q) || tag.includes(q) || desc.includes(q);
    });
    const flatManualRank = new Map(flattenedManualBotIds(state).map((id, i) => [id, i]));
    const byId = new Map(bots.map((b, i) => [b.id, i]));
    matched.sort((a, b) => {
      const aPin = pinnedSet.has(a.id);
      const bPin = pinnedSet.has(b.id);
      if (aPin !== bPin) return aPin ? -1 : 1;
      if (aPin && bPin) return (pinnedRank.get(a.id) ?? 9999) - (pinnedRank.get(b.id) ?? 9999);
      if (state.sortMode === 'manual') {
        const ra = flatManualRank.get(a.id) ?? 999999;
        const rb = flatManualRank.get(b.id) ?? 999999;
        if (ra !== rb) return ra - rb;
      } else {
        const ta = lastTimestamps[a.id] || '';
        const tb = lastTimestamps[b.id] || '';
        if (ta !== tb) return tb.localeCompare(ta);
      }
      return (byId.get(a.id) ?? 0) - (byId.get(b.id) ?? 0);
    });
    return {
      pinned: [],
      recentUnpinned: [],
      manualItems: [],
      searchResults: matched,
      isSearching: true,
      showPinnedDivider: false,
      isEmpty: matched.length === 0,
    };
  }

  const pinned = [];
  for (const id of state.pinnedIds) {
    const b = botMap.get(id);
    if (b) pinned.push(b);
  }
  if (state.sortMode === 'recent') {
    const unpinned = bots.filter((b) => !pinnedSet.has(b.id));
    const recentUnpinned = [...unpinned].sort((a, b) => {
      const ta = lastTimestamps[a.id] || '';
      const tb = lastTimestamps[b.id] || '';
      if (ta !== tb) return tb.localeCompare(ta);
      return 0;
    });
    return {
      pinned,
      recentUnpinned,
      manualItems: [],
      searchResults: [],
      isSearching: false,
      showPinnedDivider: pinned.length > 0 && recentUnpinned.length > 0,
      isEmpty: bots.length === 0,
    };
  }

  const groupedSet = new Set();
  for (const g of state.groups) {
    for (const id of g.botIds) {
      if (botMap.has(id) && !pinnedSet.has(id)) groupedSet.add(id);
    }
  }
  const manualItems = [];
  const emittedBots = new Set();
  const emittedGroups = new Set();
  for (const entry of state.entries) {
    if (entry.type === 'group') {
      const g = groupMap.get(entry.id);
      if (!g || emittedGroups.has(g.id)) continue;
      emittedGroups.add(g.id);
      const members = [];
      for (const bid of g.botIds) {
        if (pinnedSet.has(bid) || emittedBots.has(bid)) continue;
        const b = botMap.get(bid);
        if (b) {
          emittedBots.add(bid);
          members.push(b);
        }
      }
      if (members.length > 0) manualItems.push({ kind: 'group', group: g, members });
    } else {
      if (pinnedSet.has(entry.id) || groupedSet.has(entry.id) || emittedBots.has(entry.id)) continue;
      const b = botMap.get(entry.id);
      if (b) {
        emittedBots.add(b.id);
        manualItems.push({ kind: 'bot', bot: b });
      }
    }
  }
  for (const g of state.groups) {
    if (emittedGroups.has(g.id)) continue;
    emittedGroups.add(g.id);
    const members = [];
    for (const bid of g.botIds) {
      if (pinnedSet.has(bid) || emittedBots.has(bid)) continue;
      const b = botMap.get(bid);
      if (b) {
        emittedBots.add(bid);
        members.push(b);
      }
    }
    if (members.length > 0) manualItems.push({ kind: 'group', group: g, members });
  }
  for (const b of bots) {
    if (pinnedSet.has(b.id) || emittedBots.has(b.id)) continue;
    emittedBots.add(b.id);
    manualItems.push({ kind: 'bot', bot: b });
  }
  return {
    pinned,
    recentUnpinned: [],
    manualItems,
    searchResults: [],
    isSearching: false,
    showPinnedDivider: pinned.length > 0 && manualItems.length > 0,
    isEmpty: bots.length === 0,
  };
}

const LOOPBACK_HOSTS = new Set(['localhost', '127.0.0.1', '0.0.0.0', '::1', '[::1]']);

function baselineParseLoopbackHttpLink(rawHref) {
  const trimmed = String(rawHref || '').trim();
  if (!/^https?:\/\//i.test(trimmed)) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null;
    const host = parsed.hostname.toLowerCase();
    if (!LOOPBACK_HOSTS.has(host)) return null;
    if (!parsed.port) return null;
    const portNum = Number(parsed.port);
    if (!Number.isInteger(portNum) || portNum < 1 || portNum > 65535) return null;
    const path = `${parsed.pathname || '/'}${parsed.search || ''}${parsed.hash || ''}`;
    return {
      port: portNum,
      path: path.startsWith('/') ? path : `/${path}`,
      hostname: host.replace(/^\[|\]$/g, ''),
      rawUrl: trimmed,
    };
  } catch {
    return null;
  }
}

function baselineSummarizeToolCounts(tools) {
  const counts = { read: 0, edit: 0, run: 0, search: 0, other: 0, total: 0 };
  if (!tools || tools.length === 0) return counts;
  for (const item of tools) {
    const idx = item.lastIndexOf('\u00d7');
    let name = item.trim();
    let count = 1;
    if (idx >= 0) {
      const n = Number.parseInt(item.slice(idx + 1), 10);
      if (Number.isFinite(n) && n > 0) {
        name = item.slice(0, idx).trim();
        count = n;
      }
    }
    const cat = classifyToolName(name);
    counts[cat] += count;
    counts.total += count;
  }
  return counts;
}

function baselineUpsertTab(prev, tab, activate = true) {
  const idx = prev.tabs.findIndex((t) => t.id === tab.id);
  const nextTabs = idx >= 0
    ? prev.tabs.map((t, i) => (i === idx ? tab : t))
    : [...prev.tabs, tab];
  return {
    tabs: nextTabs,
    activeTabId: activate ? tab.id : (prev.activeTabId || tab.id),
  };
}

// ---------------------------------------------------------------------------
// 1. markdown.ts: streaming split + 2-level LRU cache
// ---------------------------------------------------------------------------

test('R17 markdown: streaming split boundaries & 2-level LRU cache', () => {
  const streamingDoc = [
    '# Streaming Report',
    '',
    'Paragraph one with **bold** and `code`.',
    '',
    '```bash',
    'echo "hello"',
    '```',
    '',
    '$$',
    'E = mc^2',
    '$$',
    '',
    '<details>',
    'Hidden body without summary',
    '</details>',
    '',
    'Final paragraph after blocks.',
  ].join('\n');

  const labelsA = { details: 'Details', image: 'Image', run: 'Run' };
  const labelsB = { details: '详情', image: '图片', run: '运行' };

  const htmlA1 = renderMarkdownHtml(streamingDoc, undefined, labelsA);
  const htmlA2 = renderMarkdownHtml(streamingDoc, undefined, labelsA);
  const htmlB1 = renderMarkdownHtml(streamingDoc, undefined, labelsB);
  assert.equal(htmlA1, htmlA2);
  assert.ok(htmlA1.includes('Details'));
  assert.ok(htmlB1.includes('详情'));
  assert.ok(htmlA1.includes('Final paragraph after blocks.'));

  const chunked = streamingDoc + '\n\nAppended tail line.';
  const htmlChunked = renderMarkdownHtml(chunked, undefined, labelsA);
  assert.ok(htmlChunked.includes('Appended tail line.'));

  // Benchmark repeated cache hits (2-level Map vs concatenated-key Map)
  const largeDoc = streamingDoc.repeat(20);
  renderMarkdownHtml(largeDoc, undefined, labelsA); // prime
  const flatCache = new Map();
  const labelsKey = `${labelsA.details}\u0000${labelsA.image}\u0000${labelsA.run}`;
  flatCache.set(`${labelsKey}\u0000${largeDoc}`, htmlA1);

  const iters = 20000;
  const beforeMs = benchMs(() => flatCache.get(`${labelsKey}\u0000${largeDoc}`), iters);
  const afterMs = benchMs(() => renderMarkdownHtml(largeDoc, undefined, labelsA), iters);
  console.log(`[R17 bench] markdown cache hit (${iters}x ~4KB doc): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms`);
});

// ---------------------------------------------------------------------------
// 2. theme.ts: per-lang date caches & single-pass plainPreviewText
// ---------------------------------------------------------------------------

test('R17 theme: per-lang date format caches and single-pass plainPreviewText parity', () => {
  const iso = '2026-12-18T09:30:45Z';
  assert.equal(formatTimeOnly(iso, 'en'), formatTimeOnly(iso, 'en'));
  assert.equal(formatTimeOnly(iso, 'zh-CN'), formatTimeOnly(iso, 'zh-CN'));
  assert.equal(formatMonthDayTime(iso, 'en'), formatMonthDayTime(iso, 'en'));
  assert.equal(formatStamp(iso, 'en'), formatStamp(iso, 'en'));
  assert.equal(formatShortTime(iso, 'en'), formatShortTime(iso, 'en'));
  assert.equal(formatTimeOnly(iso, 'en', true), formatTimeOnly(iso, 'en', true));

  const samples = [
    '',
    'Plain text without markdown',
    '**Bold** and *italic* with `inline` and ~~strike~~',
    '> Quote line\n\n### Heading\n\nCheck [docs](https://example.com) and ![img](a.png)',
    'Before\n```js\nconst a = 1;\n```\nAfter\u00a0with\u3000unicode   spaces',
    '___under___ ***stars*** ### hash >>> quote [brackets]',
  ];
  for (const s of samples) {
    assert.equal(plainPreviewText(s, 'en'), baselinePlainPreviewText(s, 'en'), `en mismatch for: ${JSON.stringify(s)}`);
    assert.equal(plainPreviewText(s, 'zh-CN'), baselinePlainPreviewText(s, 'zh-CN'), `zh mismatch for: ${JSON.stringify(s)}`);
  }

  // Long (>2048 chars) uncached benchmark comparing single-pass char loop vs double-regex baseline
  const longUncached = '### Update\n> **Build** passed with `0` errors — see [report](https://example.com/r) and ***details***   here.\n'.repeat(30);
  assert.equal(plainPreviewText(longUncached, 'en'), baselinePlainPreviewText(longUncached, 'en'));

  const iters = 10000;
  const beforeCachedMs = benchMs(() => baselinePlainPreviewText(samples[3], 'en'), iters);
  const afterCachedMs = benchMs(() => plainPreviewText(samples[3], 'en'), iters);
  const beforeLongMs = benchMs(() => baselinePlainPreviewText(longUncached, 'en'), 1000);
  const afterLongMs = benchMs(() => plainPreviewText(longUncached, 'en'), 1000);
  console.log(`[R17 bench] plainPreviewText cached (${iters}x): before=${beforeCachedMs.toFixed(2)}ms after=${afterCachedMs.toFixed(2)}ms`);
  console.log(`[R17 bench] plainPreviewText long uncached (1000x 3KB): before=${beforeLongMs.toFixed(2)}ms after=${afterLongMs.toFixed(2)}ms`);
});

// ---------------------------------------------------------------------------
// 3. botListLayout.ts: WeakMap-cached layout index
// ---------------------------------------------------------------------------

test('R17 botListLayout: parity & O(1) groupIdForBot / resolveBotList', () => {
  const bots = Array.from({ length: 120 }, (_, i) => ({
    id: `bot-${i}`,
    name: `Assistant ${i}`,
    tag: i % 3 === 0 ? 'code' : 'ops',
    description: `Handles workflow ${i}`,
  }));
  const lastTimestamps = {};
  for (let i = 0; i < bots.length; i += 1) {
    lastTimestamps[bots[i].id] = `2026-12-${String((i % 28) + 1).padStart(2, '0')}T10:00:00Z`;
  }
  const state = {
    sortMode: 'manual',
    pinnedIds: ['bot-5', 'bot-12', 'bot-0'],
    groups: Array.from({ length: 12 }, (_, g) => ({
      id: `grp-${g}`,
      name: `Group ${g}`,
      botIds: Array.from({ length: 6 }, (_, j) => `bot-${10 + g * 6 + j}`),
      collapsed: false,
    })),
    entries: [
      { type: 'group', id: 'grp-0' },
      { type: 'bot', id: 'bot-1' },
      { type: 'group', id: 'grp-1' },
      { type: 'bot', id: 'bot-2' },
    ],
  };

  for (const b of bots) {
    assert.equal(groupIdForBot(state, b.id), baselineGroupIdForBot(state, b.id));
  }
  assert.deepEqual(resolveBotList(state, bots, lastTimestamps, ''), baselineResolveBotList(state, bots, lastTimestamps, ''));
  assert.deepEqual(resolveBotList(state, bots, lastTimestamps, 'assistant 1'), baselineResolveBotList(state, bots, lastTimestamps, 'assistant 1'));
  const recentState = { ...state, sortMode: 'recent' };
  assert.deepEqual(resolveBotList(recentState, bots, lastTimestamps, ''), baselineResolveBotList(recentState, bots, lastTimestamps, ''));

  const iters = 3000;
  const beforeGroupMs = benchMs((i) => baselineGroupIdForBot(state, `bot-${(i * 7) % 120}`), iters * 10);
  const afterGroupMs = benchMs((i) => groupIdForBot(state, `bot-${(i * 7) % 120}`), iters * 10);
  const beforeResolveMs = benchMs(() => baselineResolveBotList(state, bots, lastTimestamps, 'assistant 1'), iters);
  const afterResolveMs = benchMs(() => resolveBotList(state, bots, lastTimestamps, 'assistant 1'), iters);
  console.log(`[R17 bench] groupIdForBot (${iters * 10}x): before=${beforeGroupMs.toFixed(2)}ms after=${afterGroupMs.toFixed(2)}ms`);
  console.log(`[R17 bench] resolveBotList search (${iters}x 120 bots): before=${beforeResolveMs.toFixed(2)}ms after=${afterResolveMs.toFixed(2)}ms`);
});

// ---------------------------------------------------------------------------
// 4. composerModel.ts: WeakMap indices + thinking suffix fast-reject
// ---------------------------------------------------------------------------

test('R17 composerModel: WeakMap indices, suffix fast-reject, permission modes', () => {
  assert.deepEqual(splitThinkingLevelSuffix('claude-opus-4-6-high'), {
    base: 'claude-opus-4-6',
    level: 'high',
  });
  assert.equal(splitThinkingLevelSuffix('gpt-5.4'), null);
  assert.deepEqual(splitThinkingLevelSuffix('gemini-2.5-pro-minimal'), {
    base: 'gemini-2.5-pro',
    level: 'minimal',
  });

  const catalog = Array.from({ length: 60 }, (_, i) => [`model-${i}-low`, `model-${i}-high`]).flat();
  const grouped = groupModelVariants(catalog);
  const target = findGroupedModel(grouped, 'model-55-high');
  assert.ok(target);
  assert.equal(target.group.id, 'model-55');

  const harnesses = Array.from({ length: 15 }, (_, i) => ({
    id: `harness-${i}`,
    label: `Harness ${i}`,
    defaultModel: `model-${i}`,
    permissions: { modes: i % 2 === 0 ? ['default', 'plan', 'auto'] : ALL_PERMISSION_MODES, supportsNativeSandbox: i % 3 === 0 },
  }));
  assert.equal(resolveHarnessDefaultModel('harness-10', { harnesses }), 'model-10');
  assert.equal(harnessSupportsNativeSandbox('harness-9', harnesses), true);
  assert.equal(harnessSupportsNativeSandbox('harness-10', harnesses), false);
  const modesA = resolveHarnessPermissionModes('harness-10', harnesses);
  const modesB = resolveHarnessPermissionModes('harness-10', harnesses);
  assert.equal(modesA, modesB); // stable cached array reference
  assert.equal(normalizePermissionMode('auto'), 'auto');
  assert.equal(clampPermissionMode('auto', ALL_PERMISSION_MODES), 'auto');
  assert.equal(clampPermissionMode('full', ['auto', 'plan']), 'auto');

  const iters = 30000;
  const beforeFindMs = benchMs(() => grouped.find((g) => g.id === 'model-55'), iters);
  const afterFindMs = benchMs(() => findGroupedModel(grouped, 'model-55-high'), iters);
  console.log(`[R17 bench] findGroupedModel (${iters}x 60 groups): before=${beforeFindMs.toFixed(2)}ms after=${afterFindMs.toFixed(2)}ms`);
});

// ---------------------------------------------------------------------------
// 5. workspaceLinks.ts: zero-URL-alloc parseLoopbackHttpLink + fast paths
// ---------------------------------------------------------------------------

test('R17 workspaceLinks: parseLoopbackHttpLink parity & workspace resolution', () => {
  const cases = [
    'http://localhost:3000',
    'http://localhost:3000/',
    'http://localhost:5173/dashboard?tab=1#top',
    'https://127.0.0.1:8443/api/v1/status',
    'http://0.0.0.0:8080/health',
    'http://[::1]:4000/test',
    'http://localhost:80/default-port',
    'https://localhost:443/default-port',
    'http://localhost:3000/a/../b',
    'http://user@localhost:3000/auth',
    'http://example.com:3000/nope',
    'http://localhost:99999/bad-port',
    'http://localhost:0/zero-port',
    'mailto:test@example.com',
    'javascript:alert(1)',
    '',
  ];
  for (const href of cases) {
    assert.deepEqual(
      parseLoopbackHttpLink(href),
      baselineParseLoopbackHttpLink(href),
      `parseLoopbackHttpLink mismatch for ${href}`,
    );
  }

  assert.equal(classifyMarkdownHref('https://example.com'), 'external');
  assert.equal(classifyMarkdownHref('javascript:void(0)'), 'unsafe');
  assert.equal(classifyMarkdownHref('./src/app.ts'), 'file');

  const resolved = resolveWorkspaceLink('file:///workspace/proj/src/index.ts', {
    botWorkspace: '/workspace/proj',
  });
  assert.deepEqual(resolved, { kind: 'file', relPath: 'src/index.ts' });

  const urls = [
    'http://localhost:3000/app/chat?id=42#bottom',
    'http://127.0.0.1:5173/preview',
    'https://[::1]:8443/status',
    'http://0.0.0.0:9000/',
  ];
  const iters = 30000;
  const beforeMs = benchMs((i) => baselineParseLoopbackHttpLink(urls[i & 3]), iters);
  const afterMs = benchMs((i) => parseLoopbackHttpLink(urls[i & 3]), iters);
  console.log(`[R17 bench] parseLoopbackHttpLink (${iters}x): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms`);
});

// ---------------------------------------------------------------------------
// 6. toolSummary.ts: WeakMap cache + regex-guarded label normalization
// ---------------------------------------------------------------------------

test('R17 toolSummary: summarizeToolCounts WeakMap cache & parity', () => {
  const tools = ['read_file ×4', 'edit_file ×2', 'run_command ×3', 'grep_search ×5', 'custom_tool'];
  const c1 = summarizeToolCounts(tools);
  const c2 = summarizeToolCounts(tools);
  assert.equal(c1, c2); // cached reference hit
  assert.deepEqual(c1, baselineSummarizeToolCounts(tools));
  assert.equal(normalizeToolLabel('read_file'), 'read_file');
  assert.equal(normalizeToolLabel('  read   file  '), 'read file');

  const iters = 30000;
  const beforeMs = benchMs(() => baselineSummarizeToolCounts(tools), iters);
  const afterMs = benchMs(() => summarizeToolCounts(tools), iters);
  console.log(`[R17 bench] summarizeToolCounts (${iters}x): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms`);
});

// ---------------------------------------------------------------------------
// 7. reactMemo.ts: zero-alloc shallowPropsEqual
// ---------------------------------------------------------------------------

test('R17 reactMemo: shallowPropsEqual edge cases & zero-alloc benchmark', () => {
  const fn = () => {};
  const a = { id: '1', count: 42, active: true, onClick: fn, nan: Number.NaN, z: 0, extra: 'ok' };
  const b = { id: '1', count: 42, active: true, onClick: fn, nan: Number.NaN, z: 0, extra: 'ok' };
  const negZero = { ...a, z: -0 };
  const extraKey = { ...a, more: 1 };
  const diffVal = { ...a, count: 43 };

  assert.equal(shallowPropsEqual(a, b), true);
  assert.equal(shallowPropsEqual(a, negZero), false);
  assert.equal(shallowPropsEqual(a, extraKey), false);
  assert.equal(shallowPropsEqual(extraKey, a), false);
  assert.equal(shallowPropsEqual(a, diffVal), false);

  const iters = 200000;
  const beforeMs = benchMs(() => baselineShallowPropsEqual(a, b), iters);
  const afterMs = benchMs(() => shallowPropsEqual(a, b), iters);
  console.log(`[R17 bench] shallowPropsEqual (${iters}x 7-prop objects): before=${beforeMs.toFixed(2)}ms after=${afterMs.toFixed(2)}ms`);
});

// ---------------------------------------------------------------------------
// 8. stageTabs.ts: upsertTab no-op reference stability
// ---------------------------------------------------------------------------

test('R17 stageTabs: upsertTab returns prev on identical active tab', () => {
  const t1 = createFileTab('src/app.ts');
  const t2 = createBrowserTab({ port: 3000, path: '/home' });
  let state = upsertTab(EMPTY_BOT_STAGE_STATE, t1, true);
  for (let i = 0; i < 8; i += 1) {
    state = upsertTab(state, createFileTab(`src/mod${i}.ts`), false);
  }
  state = upsertTab(state, t2, true);

  // Identical active tab -> exact same state reference (0 downstream re-renders)
  const sameRef = upsertTab(state, createBrowserTab({ port: 3000, path: '/home' }), true);
  assert.equal(sameRef, state);

  // Changed field -> new state
  const updated = upsertTab(state, { ...t2, title: 'Updated' }, true);
  assert.notEqual(updated, state);
  assert.equal(updated.tabs[updated.tabs.length - 1].title, 'Updated');

  // Inactive tab re-activated -> new state
  const activated = upsertTab(state, createFileTab('src/app.ts'), true);
  assert.notEqual(activated, state);
  assert.equal(activated.activeTabId, t1.id);

  let beforeChurn = 0;
  let afterChurn = 0;
  const twin = createBrowserTab({ port: 3000, path: '/home' });
  for (let i = 0; i < 1000; i += 1) {
    if (baselineUpsertTab(state, twin, true) !== state) beforeChurn += 1;
    if (upsertTab(state, twin, true) !== state) afterChurn += 1;
  }
  assert.equal(beforeChurn, 1000);
  assert.equal(afterChurn, 0);
  console.log(`[R17 bench] upsertTab state churn (1000x no-op): before=${beforeChurn} allocs after=${afterChurn} allocs`);
});

// ---------------------------------------------------------------------------
// 9. terminalWriteBatcher.ts: hoisted decoder + pre-bound flush callback
// ---------------------------------------------------------------------------

test('R17 terminalWriteBatcher: decodeBase64Bytes & batched flush', () => {
  const empty = decodeBase64Bytes('');
  assert.equal(empty.byteLength, 0);
  const decoded = decodeBase64Bytes(Buffer.from('hello terminal').toString('base64'));
  assert.equal(Buffer.from(decoded).toString('utf8'), 'hello terminal');

  const written = [];
  let scheduledFn = null;
  const batcher = new TerminalWriteBatcher(
    (chunk) => written.push(Buffer.from(chunk).toString('utf8')),
    {
      scheduler: {
        schedule: (cb) => {
          scheduledFn = cb;
          return 1;
        },
        cancel: () => {
          scheduledFn = null;
        },
      },
    },
  );
  batcher.enqueue(Buffer.from('foo'));
  batcher.enqueue(Buffer.from('bar'));
  assert.ok(scheduledFn);
  const firstCb = scheduledFn;
  scheduledFn();
  assert.deepEqual(written, ['foobar']);

  // Second enqueue reuses exact same pre-bound callback reference
  batcher.enqueue(Buffer.from('baz'));
  assert.equal(scheduledFn, firstCb);
  batcher.flushNow();
  assert.deepEqual(written, ['foobar', 'baz']);
});
