import assert from 'node:assert/strict';
import { performance } from 'node:perf_hooks';
import test from 'node:test';

import { renderMarkdownHtml } from './markdown.ts';
import { appendBoundedTaskChunk, mergeTaskEventsBySeq } from './hubSync.ts';
import { aggregateToolChips, classifyToolName, normalizeToolLabel, summarizeToolCounts } from './toolSummary.ts';

function naiveMergeTaskEventsBySeq(prev, more) {
  if (more.length === 0) return prev;
  const indexBySeq = new Map();
  for (let i = 0; i < prev.length; i += 1) indexBySeq.set(prev[i].seq, i);
  let changed = false;
  let needsSort = false;
  let lastSeq = prev.length > 0 ? prev[prev.length - 1].seq : -Infinity;
  const merged = [...prev];
  for (const ev of more) {
    const existingIdx = indexBySeq.get(ev.seq);
    if (existingIdx === undefined) {
      indexBySeq.set(ev.seq, merged.length);
      if (ev.seq < lastSeq) needsSort = true;
      else lastSeq = ev.seq;
      merged.push(ev);
      changed = true;
    } else {
      const curRead = typeof merged[existingIdx].payload?.botReadAt === 'string' ? merged[existingIdx].payload.botReadAt : '';
      const nextRead = typeof ev.payload?.botReadAt === 'string' ? ev.payload.botReadAt : '';
      if (!curRead && nextRead) {
        merged[existingIdx] = ev;
        changed = true;
      }
    }
  }
  if (!changed) return prev;
  if (needsSort) merged.sort((a, b) => a.seq - b.seq);
  return merged;
}

function naiveAppendBoundedTaskChunk(prev, taskId, chunk, maxChars = 131072, maxEntries = 32) {
  if (!taskId || !chunk) return prev;
  const existing = prev[taskId];
  const combined = (existing || '') + chunk;
  const bounded = combined.length > maxChars ? combined.slice(combined.length - maxChars) : combined;
  const keys = Object.keys(prev);
  const hasKey = existing !== undefined;
  const otherCount = hasKey ? keys.length - 1 : keys.length;
  let skip = Math.max(0, otherCount - (maxEntries - 1));
  const next = {};
  for (let i = 0; i < keys.length; i += 1) {
    const k = keys[i];
    if (k === taskId) continue;
    if (skip > 0) { skip -= 1; continue; }
    next[k] = prev[k];
  }
  next[taskId] = bounded;
  return next;
}

function naiveScanUnclosedTags(src) {
  const re = /<(sup|sub|u|s|del|b|strong|i|em|code|kbd|mark)>([\s\S]*?)<\/\1>/iy;
  let hits = 0;
  for (let i = 0; i < src.length; i += 1) {
    if (src[i] === '<') {
      re.lastIndex = i;
      if (re.exec(src)) hits += 1;
    }
  }
  return hits;
}

function naiveScanUnclosedDetails(lines) {
  const openRe = /^<details(\s+open)?\s*>(.*)$/i;
  const closeRe = /<\/details>/i;
  let scans = 0;
  for (let i = 0; i < lines.length; i += 1) {
    if (openRe.test(lines[i])) {
      for (let k = i; k < lines.length; k += 1) {
        scans += 1;
        if (closeRe.test(lines[k])) break;
      }
    }
  }
  return scans;
}

test('R8 markdown: unclosed HTML tags, unclosed link parens, and unclosed details stay linear and preserve valid markup', () => {
  // Correctness: valid inline tags & mixed unclosed + valid tags
  const mixedTags = renderMarkdownHtml('<b>unclosed <i>valid italic</i> and <a href="https://example.com">ok</a>');
  assert.match(mixedTags, /<i>valid italic<\/i>/);
  assert.match(mixedTags, /<a href="https:\/\/example\.com"/);
  assert.doesNotMatch(mixedTags, /<b>/);

  // Correctness: unclosed [a]( on line 1 must not break valid link on line 2
  const mixedLinks = renderMarkdownHtml('[broken](https://example.com/unclosed\n[good](https://example.com/ok)');
  assert.match(mixedLinks, /<a href="https:\/\/example\.com\/ok"/);

  // Correctness: valid <details> still renders
  const validDetails = renderMarkdownHtml('<details><summary>More</summary>\nHello\n</details>');
  assert.match(validDetails, /<details class="md-details"><summary>More<\/summary>/);

  // Benchmark 1: 2500 unclosed <b> tags (O(N^2) -> O(N))
  const unclosedTagsSrc = '<b>x '.repeat(2500);
  const tNaiveTags0 = performance.now();
  const naiveTagHits = naiveScanUnclosedTags(unclosedTagsSrc);
  const naiveTagsMs = performance.now() - tNaiveTags0;
  assert.equal(naiveTagHits, 0);

  const tOptTags0 = performance.now();
  const optTagsHtml = renderMarkdownHtml(unclosedTagsSrc, 'Copy', {}, false);
  const optTagsMs = performance.now() - tOptTags0;
  assert.ok(optTagsHtml.length > 0);
  assert.ok(optTagsMs < 100, `Expected linear unclosed-tag markdown <100ms, got ${optTagsMs.toFixed(2)}ms`);

  // Benchmark 2: 2500 unclosed [a](x links on one line (O(N^2) -> O(N))
  const unclosedParensSrc = '[a](x '.repeat(2500);
  const tOptParens0 = performance.now();
  const optParensHtml = renderMarkdownHtml(unclosedParensSrc, 'Copy', {}, false);
  const optParensMs = performance.now() - tOptParens0;
  assert.ok(optParensHtml.length > 0);
  assert.ok(optParensMs < 100, `Expected linear unclosed-paren markdown <100ms, got ${optParensMs.toFixed(2)}ms`);

  // Benchmark 3: 2500 unclosed <details> lines (O(N^2) -> O(N))
  const detailsLines = Array.from({ length: 2500 }, () => '<details>');
  const unclosedDetailsSrc = detailsLines.join('\n');
  const tNaiveDet0 = performance.now();
  const naiveDetScans = naiveScanUnclosedDetails(detailsLines);
  const naiveDetMs = performance.now() - tNaiveDet0;
  assert.ok(naiveDetScans > 3_000_000);

  const tOptDet0 = performance.now();
  const optDetHtml = renderMarkdownHtml(unclosedDetailsSrc, 'Copy', {}, false);
  const optDetMs = performance.now() - tOptDet0;
  assert.ok(optDetHtml.length > 0);
  assert.ok(optDetMs < 100, `Expected linear unclosed-details markdown <100ms, got ${optDetMs.toFixed(2)}ms`);

  console.log(
    `[R8 bench] markdown unclosed <b> (2.5k): naive=${naiveTagsMs.toFixed(2)}ms vs opt=${optTagsMs.toFixed(2)}ms (${(naiveTagsMs / Math.max(optTagsMs, 0.01)).toFixed(1)}x) | unclosed [a]( (2.5k): opt=${optParensMs.toFixed(2)}ms | unclosed <details> (2.5k): naive=${naiveDetMs.toFixed(2)}ms vs opt=${optDetMs.toFixed(2)}ms (${(naiveDetMs / Math.max(optDetMs, 0.01)).toFixed(1)}x)`
  );
});

test('R8 hubSync: mergeTaskEventsBySeq fast paths and appendBoundedTaskChunk hot path', () => {
  const mkEv = (seq, botReadAt) => ({
    seq,
    taskId: 't1',
    botId: 'b1',
    eventType: 'tool_use',
    payload: botReadAt ? { tool: 'read_file', botReadAt } : { tool: 'read_file' },
    createdAt: '2026-01-01T00:00:00Z',
  });

  // Correctness: monotonic append + duplicate no-op identity + botReadAt upgrade + unsorted input
  let state = mergeTaskEventsBySeq([], [mkEv(1), mkEv(2), mkEv(3)]);
  assert.deepEqual(state.map((e) => e.seq), [1, 2, 3]);

  const sameRef = mergeTaskEventsBySeq(state, [mkEv(2), mkEv(3)]);
  assert.equal(sameRef, state, 'Duplicate tail events without botReadAt upgrade must return exact prev ref');

  const upgraded = mergeTaskEventsBySeq(state, [mkEv(2, '2026-01-01T00:01:00Z')]);
  assert.notEqual(upgraded, state);
  assert.equal(upgraded[1].payload.botReadAt, '2026-01-01T00:01:00Z');

  const outOfOrder = mergeTaskEventsBySeq([mkEv(5), mkEv(2)], [mkEv(4), mkEv(2), mkEv(1)]);
  assert.deepEqual(outOfOrder.map((e) => e.seq), [1, 2, 4, 5]);

  // Correctness: appendBoundedTaskChunk eviction & hot-key update
  let chunks = {};
  for (let i = 0; i < 4; i += 1) {
    chunks = appendBoundedTaskChunk(chunks, `t${i}`, `c${i}`, 10, 3);
  }
  assert.deepEqual(Object.keys(chunks), ['t1', 't2', 't3']);
  chunks = appendBoundedTaskChunk(chunks, 't3', '-more', 10, 3);
  assert.equal(chunks.t3, 'c3-more');

  // Benchmark: 500 base events + 400 monotonic appends + 400 duplicate tail bursts
  const base = Array.from({ length: 500 }, (_, i) => mkEv(i + 1));
  const dupTail = base.slice(-8);

  const tNaive0 = performance.now();
  let nState = base;
  for (let i = 0; i < 400; i += 1) {
    nState = naiveMergeTaskEventsBySeq(nState, [mkEv(501 + i)]);
    nState = naiveMergeTaskEventsBySeq(nState, dupTail);
  }
  const naiveMergeMs = performance.now() - tNaive0;

  const tOpt0 = performance.now();
  let oState = mergeTaskEventsBySeq([], base);
  for (let i = 0; i < 400; i += 1) {
    oState = mergeTaskEventsBySeq(oState, [mkEv(501 + i)]);
    oState = mergeTaskEventsBySeq(oState, dupTail);
  }
  const optMergeMs = performance.now() - tOpt0;
  assert.equal(oState.length, nState.length);

  // Benchmark: appendBoundedTaskChunk 2000 hot-key flushes with 32 entries
  const initChunks = {};
  for (let i = 0; i < 32; i += 1) initChunks[`task-${i}`] = 'seed';
  const tNaiveCh0 = performance.now();
  let nCh = initChunks;
  for (let i = 0; i < 2000; i += 1) nCh = naiveAppendBoundedTaskChunk(nCh, 'task-31', 'abcd');
  const naiveChMs = performance.now() - tNaiveCh0;

  const tOptCh0 = performance.now();
  let oCh = initChunks;
  for (let i = 0; i < 2000; i += 1) oCh = appendBoundedTaskChunk(oCh, 'task-31', 'abcd');
  const optChMs = performance.now() - tOptCh0;
  assert.equal(oCh['task-31'], nCh['task-31']);

  console.log(
    `[R8 bench] mergeTaskEventsBySeq (500+400x2): naive=${naiveMergeMs.toFixed(2)}ms vs opt=${optMergeMs.toFixed(2)}ms (${(naiveMergeMs / Math.max(optMergeMs, 0.01)).toFixed(1)}x) | appendBoundedTaskChunk (2k hot): naive=${naiveChMs.toFixed(2)}ms vs opt=${optChMs.toFixed(2)}ms (${(naiveChMs / Math.max(optChMs, 0.01)).toFixed(1)}x)`
  );
});

test('R8 toolSummary: bounded caches for classifyToolName & normalizeToolLabel', () => {
  assert.equal(classifyToolName('mcp__fs__read_file'), 'read');
  assert.equal(classifyToolName('edit-file'), 'edit');
  assert.equal(classifyToolName('run_command'), 'run');
  assert.equal(classifyToolName('grep_search'), 'search');
  assert.equal(classifyToolName('custom_unknown_xyz'), 'other');
  assert.equal(normalizeToolLabel('  read_file   '), 'read_file');

  // Verify bounded cache survives >512 distinct keys without error
  for (let i = 0; i < 600; i += 1) {
    assert.equal(classifyToolName(`custom_tool_${i}`), 'other');
    assert.equal(normalizeToolLabel(`  tool_${i}  `), `tool_${i}`);
  }

  const sampleTools = [
    'mcp__workspace__read_file',
    'mcp__workspace__edit_file',
    'mcp__workspace__run_command',
    'mcp__workspace__grep_search',
    'view_file',
    'write_to_file',
    'bash',
    'ripgrep',
  ];
  const steps = Array.from({ length: 200 }, (_, i) => ({ tool: sampleTools[i % sampleTools.length] }));

  // Warmup
  const chips = aggregateToolChips(steps);
  const counts = summarizeToolCounts(chips);
  assert.equal(counts.total, 200);
  assert.equal(counts.read, 50);
  assert.equal(counts.edit, 50);
  assert.equal(counts.run, 50);
  assert.equal(counts.search, 50);

  // Naive uncached baseline for comparison
  const naiveNormalize = (raw) => raw.trim().replace(/\s+/g, ' ');
  const naiveAggregate = (list) => {
    const order = [];
    const map = new Map();
    for (const step of list) {
      const tool = naiveNormalize(step.tool);
      if (!tool) continue;
      if (!map.has(tool)) order.push(tool);
      map.set(tool, (map.get(tool) || 0) + 1);
    }
    return order.map((tool) => {
      const n = map.get(tool) || 1;
      return n > 1 ? `${tool} \u00d7${n}` : tool;
    });
  };
  const READ = new Set(['read', 'read_file', 'view_file', 'view_file_outline', 'view_code_item', 'cat', 'ls', 'list_dir', 'list_directory', 'read_memory', 'recall_session', 'recall_memory', 'node_file', 'read_terminal', 'command_status', 'get_file', 'fetch', 'web_fetch', 'read_resource']);
  const EDIT = new Set(['edit', 'edit_file', 'write', 'write_file', 'write_to_file', 'multi_edit', 'replace_file_content', 'multi_replace_file_content', 'notebook_edit', 'file_change', 'apply_patch', 'save_memory', 'patch', 'create_file', 'delete_file']);
  const RUN = new Set(['run_command', 'bash', 'shell', 'shell_command', 'exec', 'exec_command', 'terminal', 'node_exec', 'run_in_terminal', 'send_command_input', 'command']);
  const SEARCH = new Set(['grep', 'grep_search', 'search', 'search_web', 'web_search', 'search_history', 'find', 'find_by_name', 'glob', 'ripgrep', 'rg', 'fd', 'list_resources']);
  const naiveClassify = (raw) => {
    let s = raw.trim().toLowerCase();
    const mulIdx = s.lastIndexOf('\u00d7');
    if (mulIdx >= 0) s = s.slice(0, mulIdx).trim();
    const dunderIdx = s.lastIndexOf('__');
    if (dunderIdx >= 0) s = s.slice(dunderIdx + 2);
    const slashIdx = Math.max(s.lastIndexOf('/'), s.lastIndexOf(':'), s.lastIndexOf('.'));
    if (slashIdx >= 0) s = s.slice(slashIdx + 1);
    s = s.replace(/[-\s]+/g, '_');
    if (READ.has(s)) return 'read';
    if (EDIT.has(s)) return 'edit';
    if (RUN.has(s)) return 'run';
    if (SEARCH.has(s)) return 'search';
    return 'other';
  };

  const tNaive0 = performance.now();
  for (let i = 0; i < 500; i += 1) {
    const c = naiveAggregate(steps);
    for (const item of c) naiveClassify(item);
  }
  const naiveMs = performance.now() - tNaive0;

  const t0 = performance.now();
  for (let i = 0; i < 500; i += 1) {
    const c = aggregateToolChips(steps);
    summarizeToolCounts(c);
  }
  const optMs = performance.now() - t0;
  assert.ok(optMs < 200, `Expected 500x200 toolSummary <200ms, got ${optMs.toFixed(2)}ms`);
  console.log(`[R8 bench] toolSummary aggregate+summarize (500x200 steps): naive=${naiveMs.toFixed(2)}ms vs opt=${optMs.toFixed(2)}ms (${(naiveMs / Math.max(optMs, 0.01)).toFixed(1)}x)`);
});
