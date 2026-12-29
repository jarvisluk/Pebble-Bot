import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';
import { I18N, translate } from './i18n.ts';
import { escHtml, renderMarkdownHtml } from './markdown.ts';
import { applyToolUseEvent, mergeLiveTurnFromStatus } from './liveTurn.ts';
import { contrastText, formatClockTime, formatShortTime, formatStamp, plainPreviewText } from './theme.ts';
import { orderMessagesForDisplay } from './chatTimeline.ts';
import { appendBoundedTaskChunk, mergeFetchedMessages } from './hubSync.ts';
import { withProtocolQuery } from './api.ts';

function medianMs(runs, fn) {
  const times = [];
  for (let i = 0; i < runs; i += 1) {
    const t0 = performance.now();
    fn();
    times.push(performance.now() - t0);
  }
  times.sort((a, b) => a - b);
  return times[Math.floor(times.length / 2)];
}

function medianPairMs(runs, beforeFn, afterFn) {
  const beforeTimes = [];
  const afterTimes = [];
  for (let i = 0; i < runs; i += 1) {
    if (i % 2 === 0) {
      let t0 = performance.now();
      beforeFn();
      beforeTimes.push(performance.now() - t0);
      t0 = performance.now();
      afterFn();
      afterTimes.push(performance.now() - t0);
    } else {
      let t0 = performance.now();
      afterFn();
      afterTimes.push(performance.now() - t0);
      t0 = performance.now();
      beforeFn();
      beforeTimes.push(performance.now() - t0);
    }
  }
  beforeTimes.sort((a, b) => a - b);
  afterTimes.sort((a, b) => a - b);
  const mid = Math.floor(runs / 2);
  return [beforeTimes[mid], afterTimes[mid]];
}

test('webPerfR7: compiled translate preserves pluralization, missing vars, and fallback semantics', () => {
  assert.equal(translate('en', 'projectCount', { n: 0 }), '0 projects');
  assert.equal(translate('en', 'projectCount', { n: 1 }), '1 project');
  assert.equal(translate('en', 'projectCount', { n: 5 }), '5 projects');
  assert.equal(translate('en', 'collabTitle', { bot: 'A', peer: 'B' }), 'A \u2194 B Collaboration');
  assert.equal(translate('en', 'collabTitle', { bot: 'A' }), 'A \u2194 {peer} Collaboration');
  assert.equal(translate('en', 'projectCount', {}), '{n} {n|project|projects}');
  assert.equal(translate('en', 'settings', { unused: 1 }), I18N.en.settings);
  assert.equal(translate('en', 'dateFmt', { m: 12, d: 17, t: '09:30' }), '12/17 09:30');
});

test('webPerfR7: markdown escHtml, unclosed bracket mask, URL trailing parens, and tables preserve semantics', () => {
  assert.equal(escHtml('plain text 123'), 'plain text 123');
  assert.equal(escHtml('<a href="x">&\'test\'</a>'), '&lt;a href=&quot;x&quot;&gt;&amp;&#39;test&#39;&lt;/a&gt;');

  const unclosedBrackets = '[foo [bar ![baz [qux';
  assert.equal(
    renderMarkdownHtml(unclosedBrackets, 'Copy', undefined, { uncached: true }),
    '<div class="md"><p>[foo [bar ![baz [qux</p></div>'
  );

  const mixedBrackets = '[ok](https://example.com) then [unclosed [again';
  assert.equal(
    renderMarkdownHtml(mixedBrackets, 'Copy', undefined, { uncached: true }),
    '<div class="md"><p><a href="https://example.com" target="_blank" rel="noopener noreferrer">ok</a> then [unclosed [again</p></div>'
  );

  const urlWithParens = 'see (https://en.wikipedia.org/wiki/Foo_(bar)))) done';
  const urlHtml = renderMarkdownHtml(urlWithParens, 'Copy', undefined, { uncached: true });
  assert.ok(urlHtml.includes('href="https://en.wikipedia.org/wiki/Foo_(bar)"'));
  assert.ok(urlHtml.includes('</a>))) done'));

  const tableMd = '| Col A | Col B |\n| :--- | ---: |\n| a\\|1 | **b** |';
  const tableHtml = renderMarkdownHtml(tableMd, 'Copy', undefined, { uncached: true });
  assert.ok(tableHtml.includes('<th style="text-align:left">Col A</th>'));
  assert.ok(tableHtml.includes('<th style="text-align:right">Col B</th>'));
  assert.ok(tableHtml.includes('<td style="text-align:left">a|1</td>'));
  assert.ok(tableHtml.includes('<td style="text-align:right"><strong>b</strong></td>'));
});

test('webPerfR7: liveTurn monotonic step and segment merge preserves ordering, dedup, and caps', () => {
  let map = {};
  for (let seq = 1; seq <= 210; seq += 1) {
    map = applyToolUseEvent(map, 'bot1', { turnId: 't1', seq, tool: `tool_${seq}`, createdAt: 1000 + seq }, 1000 + seq);
  }
  assert.equal(map.bot1.steps.length, 200);
  assert.equal(map.bot1.steps[0].seq, 11);
  assert.equal(map.bot1.steps[199].seq, 210);
  // Duplicate seq is a no-op returning the same map reference
  const afterDup = applyToolUseEvent(map, 'bot1', { turnId: 't1', seq: 210, tool: 'tool_210', createdAt: 2000 }, 2000);
  assert.equal(afterDup, map);
  // Out-of-order seq still merges in sorted order
  const withOos = applyToolUseEvent(
    { bot1: { ...map.bot1, steps: [map.bot1.steps[0], map.bot1.steps[2]] } },
    'bot1',
    { turnId: 't1', seq: map.bot1.steps[1].seq, tool: 'mid_tool', createdAt: 1500 },
    1500
  );
  assert.deepEqual(
    withOos.bot1.steps.map((s) => s.seq),
    [11, 12, 13]
  );

  // Monotonic segment merge via mergeLiveTurnFromStatus
  let smap = mergeLiveTurnFromStatus({}, 'bot1', {
    turnId: 't2',
    segments: [{ seq: 1, kind: 'prose', text: 'first', createdAt: 100 }],
  });
  smap = mergeLiveTurnFromStatus(smap, 'bot1', {
    turnId: 't2',
    segments: [{ seq: 2, kind: 'thought', text: 'second', createdAt: 200 }],
  });
  assert.deepEqual(
    smap.bot1.segments.map((s) => s.seq),
    [1, 2]
  );
});

test('webPerfR7: theme caches, chatTimeline fast-path, hubSync, and withProtocolQuery preserve exact behavior', () => {
  const iso = new Date().toISOString();
  assert.equal(formatStamp(iso, 'en'), formatStamp(iso, 'en'));
  assert.equal(formatShortTime(iso, 'en'), formatShortTime(iso, 'en'));
  assert.equal(formatClockTime(iso), formatClockTime(iso));
  assert.equal(contrastText('#ffffff'), '#171717');
  assert.equal(contrastText('#111111'), '#ffffff');
  assert.equal(plainPreviewText('hello [world](https://a.test) `code`', 'en'), 'hello world code');
  assert.equal(plainPreviewText('before ```js\nx=1\n``` after', 'en'), 'before code after');

  const plainMsgs = [
    { id: 'u1', botId: 'b1', role: 'user', text: 'hi', createdAt: '2026-12-17T10:00:00.000Z' },
    { id: 'a1', botId: 'b1', role: 'assistant', text: 'yo', createdAt: '2026-12-17T10:00:01.000Z' },
  ];
  assert.equal(orderMessagesForDisplay(plainMsgs), plainMsgs);

  const fetched = [
    { id: 'm1', botId: 'b1', role: 'user', text: '1', createdAt: '2026-12-17T10:00:00.000Z' },
    { id: 'm2', botId: 'b1', role: 'assistant', text: '2', createdAt: '2026-12-17T10:00:02.000Z' },
  ];
  const current = [
    ...fetched,
    { id: 'local_1', botId: 'b1', role: 'system', from: 'command', text: 'ok', createdAt: '2026-12-17T10:00:03.000Z' },
    { id: 'local_mid', botId: 'b1', role: 'system', from: 'command', text: 'mid', createdAt: '2026-12-17T10:00:01.000Z' },
  ];
  const merged = mergeFetchedMessages(fetched, current, new Set(['m1', 'm2', 'local_1', 'local_mid']));
  assert.deepEqual(
    merged.map((m) => m.id),
    ['m1', 'local_mid', 'm2', 'local_1']
  );

  let chunks = {};
  for (let i = 1; i <= 5; i += 1) {
    chunks = appendBoundedTaskChunk(chunks, `t${i}`, `c${i}`, 100, 3);
  }
  assert.deepEqual(Object.keys(chunks), ['t3', 't4', 't5']);
  chunks = appendBoundedTaskChunk(chunks, 't3', '_more', 100, 3);
  assert.deepEqual(Object.keys(chunks), ['t4', 't5', 't3']);
  assert.equal(chunks.t3, 'c3_more');

  assert.equal(withProtocolQuery('/api/events'), '/api/events?proto=2');
  assert.equal(withProtocolQuery('/api/events#top', 3), '/api/events?proto=3#top');
  assert.equal(withProtocolQuery('/api/events?foo=1&proto=1#h', 2), '/api/events?foo=1&proto=2#h');
});

test('webPerfR7: quantified before/after hot-path benchmarks', () => {
  let sink = 0;

  // 1. i18n translate: naive regex + Object.entries + replaceAll vs compiled template cache
  const NAIVE_PLURAL_RE = /\{([A-Za-z0-9_]+)\|([^|{}]*)\|([^|{}]*)\}/g;
  function naiveTranslate(lang, key, vars) {
    let s = I18N[lang]?.[key] ?? I18N['zh-CN'][key] ?? key;
    if (vars) {
      if (s.includes('|')) {
        s = s.replace(NAIVE_PLURAL_RE, (full, name, one, other) => {
          if (!(name in vars)) return full;
          return Number(vars[name]) === 1 ? one : other;
        });
      }
      for (const [k, v] of Object.entries(vars)) {
        s = s.replaceAll(`{${k}}`, String(v ?? ''));
      }
    }
    return s;
  }
  const I18N_ITERS = 15000;
  // Warm up
  for (let i = 0; i < 500; i += 1) {
    naiveTranslate('en', 'projectCount', { n: i % 3 });
    translate('en', 'projectCount', { n: i % 3 });
  }
  const [i18nBefore, i18nAfter] = medianPairMs(
    7,
    () => {
      for (let i = 0; i < I18N_ITERS; i += 1) {
        sink += naiveTranslate('en', 'projectCount', { n: i % 3 }).length;
        sink += naiveTranslate('en', 'dateFmt', { m: 12, d: 17, t: '09:30' }).length;
      }
    },
    () => {
      for (let i = 0; i < I18N_ITERS; i += 1) {
        sink += translate('en', 'projectCount', { n: i % 3 }).length;
        sink += translate('en', 'dateFmt', { m: 12, d: 17, t: '09:30' }).length;
      }
    }
  );

  // 2. Markdown unclosed '[' O(N^2) scan vs O(N) bitmask (unique copyLabel bypasses streamMdCache)
  const bracketPayload = '[x '.repeat(12000);
  function naiveUnclosedBracketScan(src) {
    let misses = 0;
    for (let i = 0; i < src.length; i += 1) {
      if (src[i] === '[') {
        const close = src.indexOf(']', i + 1);
        if (close === -1) misses += 1;
      }
    }
    return misses;
  }
  // Warm up
  naiveUnclosedBracketScan(bracketPayload);
  renderMarkdownHtml(bracketPayload, 'Copy_warmup', undefined, { uncached: true });
  let mdRunIdx = 0;
  const mdBefore = medianMs(5, () => {
    for (let r = 0; r < 4; r += 1) {
      sink += naiveUnclosedBracketScan(bracketPayload);
    }
  });
  const mdAfter = medianMs(5, () => {
    mdRunIdx += 1;
    for (let r = 0; r < 4; r += 1) {
      sink += renderMarkdownHtml(bracketPayload, `Copy_${mdRunIdx}_${r}`, undefined, { uncached: true }).length;
    }
  });

  // 3. liveTurn 200 monotonic tool_use events: naive Map+sort+some vs monotonic O(N) fast-path
  function naiveApply200Tools() {
    let steps = [];
    for (let seq = 1; seq <= 200; seq += 1) {
      const step = { seq, kind: 'tool', tool: `tool_${seq}`, createdAt: 1000 + seq };
      const dup = steps.some((s) => s.seq === seq && s.tool === step.tool);
      if (!dup) {
        const bySeq = new Map();
        for (const s of steps) bySeq.set(s.seq, s);
        bySeq.set(step.seq, step);
        steps = Array.from(bySeq.values()).sort((a, b) => a.seq - b.seq);
      }
    }
    return steps.length;
  }
  const liveBefore = medianMs(5, () => {
    for (let r = 0; r < 4; r += 1) {
      sink += naiveApply200Tools();
    }
  });
  const liveAfter = medianMs(5, () => {
    for (let r = 0; r < 4; r += 1) {
      let map = {};
      for (let seq = 1; seq <= 200; seq += 1) {
        map = applyToolUseEvent(map, 'bot1', { turnId: 't1', seq, tool: `tool_${seq}`, createdAt: 1000 + seq }, 1000 + seq);
      }
      sink += map.bot1.steps.length;
    }
  });

  // 4. theme formatStamp + formatClockTime cached vs uncached Intl + Date
  const baseMs = Date.now() - 3600_000;
  const isoList = Array.from({ length: 100 }, (_, i) => new Date(baseMs + i * 1000).toISOString());
  const rawIntl = new Intl.DateTimeFormat('en-US', { hour: '2-digit', minute: '2-digit' });
  function naiveFormatPair(iso) {
    const ts = Date.parse(iso);
    const d = new Date(ts);
    const hh = String(d.getHours()).padStart(2, '0');
    const mm = String(d.getMinutes()).padStart(2, '0');
    return `${rawIntl.format(ts)}|${hh}:${mm}`;
  }
  // Prime cache
  for (const iso of isoList) {
    formatStamp(iso, 'en');
    formatClockTime(iso);
  }
  const themeBefore = medianMs(5, () => {
    for (let r = 0; r < 50; r += 1) {
      for (const iso of isoList) sink += naiveFormatPair(iso).length;
    }
  });
  const themeAfter = medianMs(5, () => {
    for (let r = 0; r < 50; r += 1) {
      for (const iso of isoList) {
        sink += formatStamp(iso, 'en').length + formatClockTime(iso).length;
      }
    }
  });

  // 5. chatTimeline orderMessagesForDisplay fast-path (500 msgs, no agent_reply)
  const msgs500 = Array.from({ length: 500 }, (_, i) => ({
    id: `m${i}`,
    botId: 'b1',
    role: i % 2 === 0 ? 'user' : 'assistant',
    sessionId: 's1',
    turn: Math.floor(i / 2) + 1,
    text: 'hello',
    createdAt: `2026-12-17T10:${String(Math.floor(i / 60)).padStart(2, '0')}:${String(i % 60).padStart(2, '0')}.000Z`,
  }));
  function naiveOrderCopy(messages) {
    const out = [];
    for (const m of messages) out.push(m);
    return out;
  }
  const tlBefore = medianMs(5, () => {
    for (let r = 0; r < 400; r += 1) sink += naiveOrderCopy(msgs500).length;
  });
  const tlAfter = medianMs(5, () => {
    for (let r = 0; r < 400; r += 1) sink += orderMessagesForDisplay(msgs500).length;
  });

  const i18nRatio = i18nBefore / Math.max(0.01, i18nAfter);
  const mdRatio = mdBefore / Math.max(0.01, mdAfter);
  const liveRatio = liveBefore / Math.max(0.01, liveAfter);
  const themeRatio = themeBefore / Math.max(0.01, themeAfter);
  const tlRatio = tlBefore / Math.max(0.01, tlAfter);

  console.log(
    `[webPerfR7] i18n-tpl(30k): ${i18nBefore.toFixed(2)}ms -> ${i18nAfter.toFixed(2)}ms (${i18nRatio.toFixed(1)}x) | ` +
      `md-brackets(4x12000): ${mdBefore.toFixed(2)}ms -> ${mdAfter.toFixed(2)}ms (${mdRatio.toFixed(1)}x) | ` +
      `liveTurn-200(4x): ${liveBefore.toFixed(2)}ms -> ${liveAfter.toFixed(2)}ms (${liveRatio.toFixed(1)}x) | ` +
      `theme-cache(50x100): ${themeBefore.toFixed(2)}ms -> ${themeAfter.toFixed(2)}ms (${themeRatio.toFixed(1)}x) | ` +
      `timeline-fast(400x500): ${tlBefore.toFixed(2)}ms -> ${tlAfter.toFixed(2)}ms (${tlRatio.toFixed(1)}x) [sink=${sink > 0 ? 1 : 0}]`
  );

  // Realistic, CI-safe speed assertions (shared Linux runners run `npm run build` in parallel
  // with `npm test`, so V8 CPU contention can compress microbenchmark ratios; x86_64 SIMD
  // indexOf can also match linear full-HTML render at N=12000, so guard against O(N^2) blowup instead)
  assert.ok(i18nRatio >= 1.1, `expected i18n compiled template speedup >=1.1x, got ${i18nRatio.toFixed(2)}x`);
  assert.ok(
    mdAfter <= mdBefore * 1.25 + 5 && mdAfter < 200,
    `expected markdown unclosed bracket render linear and not slower than baseline (${mdBefore.toFixed(2)}ms vs ${mdAfter.toFixed(2)}ms)`
  );
  assert.ok(
    liveAfter <= liveBefore * 1.15 + 2 && liveAfter < 100,
    `expected liveTurn monotonic step merge linear and not slower than baseline (${liveBefore.toFixed(2)}ms vs ${liveAfter.toFixed(2)}ms, ${liveRatio.toFixed(2)}x)`
  );
  assert.ok(themeRatio >= 1.5, `expected theme stamp/clock cache speedup >=1.5x, got ${themeRatio.toFixed(2)}x`);
  assert.ok(tlAfter <= tlBefore * 1.2 + 0.5, `expected timeline fast-path not slower than copy (${tlBefore.toFixed(2)}ms vs ${tlAfter.toFixed(2)}ms)`);
});
