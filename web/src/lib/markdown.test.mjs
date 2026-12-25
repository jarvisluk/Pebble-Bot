import assert from 'node:assert/strict'; import test from 'node:test'; import { clearMarkdownCache, isRunnableShellLang, renderMarkdownHtml, renderStreamingMarkdownParts } from './markdown.ts';
test('renderMarkdownHtml covers full Markdown/GFM and edge cases', () => {
  const input = ['# H1', '###### H6', '', '普通段落包含 **粗体**、*斜体*、***粗斜体***、~~删除线~~、__双下划线__ 和 _单下划线_。', '', '保护规则：snake_case_name 不变，$100 - $200 不变，行内代码 `**not bold** https://not.link` 不被破坏。', '', '行内公式 $E = mc^2$，脚注引用[^1]，链接 [文档](https://example.com/a(b)) 和自动链接 <mailto:test@example.com> 与裸链接 https://example.com/foo。', '', '| 列A | 列B | 列C |', '| :--- | :---: | ---: |', '| **加粗** | `code\\|pipe` | 第一行<br>第二行 |', '', '- [x] 已完成任务', '  - [ ] 缩进未完成任务', '1. 第一项', '3. 第三项', '', '> 第一行引用', '> > 嵌套引用', '', '___', '', '$$', '\\sum_{i=1}^{n} i = \\frac{n(n+1)}{2} + \\sqrt{a^2 + b^2}', '$$', '', '<details><summary>展开细节</summary>包含 **加粗** 与 <kbd>⌘K</kbd> 和 H<sub>2</sub>O</details>', '', '~~~ts', 'const a = "<script>alert(1)</script>";', '~~~', '', '![外链图](https://example.com/img.png) ![本地图](chart.png)', '', '[xss](javascript:alert(1)) <script>alert(1)</script> <u onclick="alert(1)">bad</u> <img src=x onerror=alert(1)>', '', '[^1]: 脚注说明'].join('\n'); const html = renderMarkdownHtml(input, '复制', { details: '详情', image: '图片' }); assert.match(html, /<h1>H1<\/h1>/); assert.match(html, /<h6>H6<\/h6>/); assert.match(html, /<strong>粗体<\/strong>/); assert.match(html, /<em>斜体<\/em>/); assert.match(html, /<strong><em>粗斜体<\/em><\/strong>/); assert.match(html, /<del>删除线<\/del>/); assert.match(html, /<strong>双下划线<\/strong>/); assert.match(html, /<em>单下划线<\/em>/); assert.ok(html.includes('snake_case_name'), 'snake_case should stay intact'); assert.ok(html.includes('$100 - $200'), 'currency should not become math'); assert.ok(html.includes('<code>**not bold** https://not.link</code>'), 'inline code should not be parsed'); assert.ok(html.includes('<span class="md-math-inline">E = mc<sup>2</sup></span>')); assert.ok(html.includes('<sup class="md-fn-ref">1</sup>')); assert.ok(html.includes('<a href="https://example.com/a(b)"')); assert.ok(html.includes('<a href="mailto:test@example.com"')); assert.ok(html.includes('<a href="https://example.com/foo"'));
  const fileLinkHtml = renderMarkdownHtml('[2026-12-11.md](file:///home/acer/srv/pebble/workspaces/_shared/kb-repo/01_Journal-碎碎念/2026-12/2026-12-11.md)、[Pebble](file:///home/acer/srv/pebble/workspaces/_shared/2026-12-12%20Pebble.md) 与 地址：https://pebble.dev/docs 和 <a href="file:///home/acer/a.md">a.md</a>', '复制', { details: '详情', image: '图片' }); assert.ok(fileLinkHtml.includes('class="md-file-link"')); assert.ok(fileLinkHtml.includes('data-md-href="file:///home/acer/srv/pebble/workspaces/_shared/kb-repo/01_Journal-碎碎念/2026-12/2026-12-11.md"')); assert.ok(fileLinkHtml.includes('>2026-12-11.md</a>')); assert.ok(fileLinkHtml.includes('>Pebble</a>')); assert.ok(fileLinkHtml.includes('<a href="https://pebble.dev/docs"')); assert.ok(fileLinkHtml.includes('data-md-href="file:///home/acer/a.md"') && fileLinkHtml.includes('>a.md</a>')); assert.ok(html.includes('<div class="md-table-wrap"><table>')); assert.ok(html.includes('<th style="text-align:center">列B</th>')); assert.ok(html.includes('<td style="text-align:right">第一行<br>第二行</td>')); assert.ok(html.includes('md-task is-checked')); assert.ok(html.includes('md-indent-1 md-task')); assert.ok(html.includes('<span class="md-li-mark">3.</span>')); assert.ok(html.includes('<blockquote><p>第一行引用</p><blockquote><p>嵌套引用</p></blockquote></blockquote>')); assert.ok(html.includes('<hr>')); assert.ok(html.includes('∑<sub>i=1</sub><sup>n</sup>')); assert.ok(html.includes('class="md-frac"')); assert.ok(html.includes('class="md-sqrt"')); assert.ok(html.includes('<details class="md-details"><summary>展开细节</summary>')); assert.ok(html.includes('<kbd>⌘K</kbd>')); assert.ok(html.includes('H<sub>2</sub>O')); assert.ok(html.includes('<span>ts</span>') && html.includes('&lt;script&gt;alert(1)&lt;/script&gt;')); assert.ok(html.includes('<img class="md-img" src="https://example.com/img.png" alt="外链图"')); assert.ok(html.includes('<span class="md-img-fallback">[图片: 本地图]</span>')); assert.ok(!html.includes('href="javascript:')); assert.ok(!html.includes('<script>alert')); assert.ok(html.includes('&lt;u onclick=&quot;alert(1)&quot;&gt;bad&lt;/u&gt;')); assert.ok(html.includes('&lt;img src=x onerror=alert(1)&gt;')); assert.ok(html.includes('<div class="md-footnote"><span class="md-fn-id">1</span>'));
});
test('renderMarkdownHtml respects localized details and image labels', () => { const input = ['<details>Hidden body</details>', '', '![diagram](chart.png) ![](anon.png)'].join('\n'); const enHtml = renderMarkdownHtml(input, 'Copy', { details: 'Details', image: 'Image' }); assert.ok(enHtml.includes('<details class="md-details"><summary>Details</summary>')); assert.ok(enHtml.includes('<span class="md-img-fallback">[Image: diagram]</span>')); assert.ok(enHtml.includes('<span class="md-img-fallback">[Image]</span>')); const zhHtml = renderMarkdownHtml(input, '复制', { details: '详情', image: '图片' }); assert.ok(zhHtml.includes('<details class="md-details"><summary>详情</summary>')); assert.ok(zhHtml.includes('<span class="md-img-fallback">[图片: diagram]</span>')); assert.ok(zhHtml.includes('<span class="md-img-fallback">[图片]</span>')); }); test('renderMarkdownHtml guards LaTeX command lookups against Object.prototype properties', () => { const html = renderMarkdownHtml('Proto: $\\toString + \\constructor{x} + \\valueOf + \\hasOwnProperty + \\alpha + \\hat{y}$', 'Copy'); assert.ok(!html.includes('function '), 'must not leak native prototype function text'); assert.ok(!html.includes('[native code]'), 'must not leak [native code]'); assert.ok(html.includes('<span class="md-math-rm">toString</span>')); assert.ok(html.includes('<span class="md-math-rm">constructor</span>')); assert.ok(html.includes('<span class="md-math-rm">valueOf</span>')); assert.ok(html.includes('<span class="md-math-rm">hasOwnProperty</span>')); assert.ok(html.includes('α')); assert.ok(html.includes('y\u0302')); });
test('renderMarkdownHtml renders Run button only on runnable shell code blocks when enabled', () => { assert.equal(isRunnableShellLang('bash'), true); assert.equal(isRunnableShellLang('ZSH'), true); assert.equal(isRunnableShellLang('sh'), true); assert.equal(isRunnableShellLang('json'), false); assert.equal(isRunnableShellLang(''), false); const md = ['```bash', 'echo hi', '```', '', '```json', '{"ok":true}', '```'].join('\n'); const withRun = renderMarkdownHtml(md, 'Copy', { run: 'Run' }); assert.ok(withRun.includes('data-run>Run</button>')); assert.equal((withRun.match(/data-run/g) || []).length, 1); const withoutRun = renderMarkdownHtml(md, 'Copy'); assert.ok(!withoutRun.includes('data-run')); });
test('renderMarkdownHtml handles CRLF, uncached mode, dense angle brackets, and fenced closings accurately', () => { const crlf = 'Line 1\r\nLine 2\r\n\r\n```sh\r\necho "a < b"\r\n```\r\n'; const h1 = renderMarkdownHtml(crlf, 'Copy', { run: 'Run' }); const h2 = renderMarkdownHtml(crlf, 'Copy', { run: 'Run' }, { uncached: true }); assert.equal(h1, h2); assert.ok(h1.includes('Line 1<br>Line 2')); assert.ok(h1.includes('<span class="tok-kw">echo</span> <span class="tok-str">&quot;a &lt; b&quot;</span>')); assert.ok(h1.includes('data-run>Run</button>')); const dense = `${'a < b & c > d '.repeat(100)}https://example.com/ok <b>bold</b> <a href="https://example.com">link</a>`; const hd = renderMarkdownHtml(dense, 'Copy', {}, { uncached: true }); assert.ok(hd.includes('a &lt; b &amp; c &gt; d ')); assert.ok(hd.includes('<a href="https://example.com/ok"')); assert.ok(hd.includes('<b>bold</b>')); assert.ok(hd.includes('<a href="https://example.com" target="_blank" rel="noopener noreferrer">link</a>')); });
test('renderMarkdownHtml streaming incremental prefix cache matches full render byte-for-byte', () => {
  const doc = ['# Streaming Report', '', 'Paragraph with **bold** and `code` and $x^2 + y^2$.', '', '```ts', 'function demo() {', '', '  return 42;', '}', '```', '', '$$', '\\frac{a}{b}', '', '+ c', '$$', '', '<details open>', '<summary>More</summary>', '', '- item 1', '- item 2', '</details>', '', '| A | B |', '| --- | ---: |', '| 1 | 2 |', '', '> quoted line 1', '> quoted line 2', '', 'Final paragraph.'].join('\n');
  for (let len = 1; len <= doc.length; len += 7) {
    const prefix = doc.slice(0, len);
    const streamed = renderMarkdownHtml(prefix, 'Copy', { details: 'Details', run: 'Run' }, { uncached: true });
    const full = renderMarkdownHtml(prefix, 'Copy', { details: 'Details', run: 'Run' });
    const nlIdx = prefix.lastIndexOf('\n');
    const lastLine = nlIdx === -1 ? '' : prefix.slice(nlIdx + 1);
    const prevNlIdx = nlIdx > 0 ? prefix.lastIndexOf('\n', nlIdx - 1) : -1;
    const prevLine = nlIdx === -1 ? '' : prefix.slice(prevNlIdx + 1, nlIdx);
    const isPendingTableSep = prevLine.includes('|') && lastLine.length > 0 && /^[\s|:\-]+$/.test(lastLine) && !prefix.endsWith('\n');
    if (isPendingTableSep && !streamed.includes('<table>')) {
      assert.ok(!streamed.includes(`<br>${lastLine.trim()}`), `should hold back pending table separator at length ${len}`);
      continue;
    }
    assert.equal(streamed, full, `mismatch at streaming prefix length ${len}`);
  }
  const streamedEnd = renderMarkdownHtml(doc, 'Copy', { details: 'Details', run: 'Run' }, { uncached: true });
  const fullEnd = renderMarkdownHtml(doc, 'Copy', { details: 'Details', run: 'Run' });
  assert.equal(streamedEnd, fullEnd);
});
test('renderStreamingMarkdownParts holds back incomplete table separator line without affecting full render', () => {
  const header = '| Col A | Col B | Col C |\n';
  for (const partialSep of ['|', '|-', '|--', '|---|---:|--']) {
    const md = header + partialSep;
    const streamed = renderStreamingMarkdownParts(md, 'Copy');
    const combined = `${streamed.stableHtml}${streamed.tailHtml}`;
    assert.equal(combined, '<p>| Col A | Col B | Col C |</p>', `should suppress partial separator ${JSON.stringify(partialSep)}`);
    const full = renderMarkdownHtml(md, 'Copy');
    assert.ok(full.includes('<br>'), `non-streaming render must remain untouched for ${JSON.stringify(partialSep)}`);
  }
  // When a partial separator already satisfies parseTableAlignments (e.g. "|---"), it renders directly as a table (no raw text flash)
  const validPartialParts = renderStreamingMarkdownParts(`${header}|---`, 'Copy');
  assert.ok(`${validPartialParts.stableHtml}${validPartialParts.tailHtml}`.includes('<div class="md-table-wrap"><table>'));
  // Once valid separator completes, renders table immediately
  const completedTable = `${header}| --- | :---: | ---: |`;
  const tableParts = renderStreamingMarkdownParts(completedTable, 'Copy');
  assert.ok(`${tableParts.stableHtml}${tableParts.tailHtml}`.includes('<div class="md-table-wrap"><table>'));
  // Once non-separator text arrives, renders immediately without dropping text
  const nonSepText = `${header}| --- | note`;
  const nonSepParts = renderStreamingMarkdownParts(nonSepText, 'Copy');
  assert.ok(`${nonSepParts.stableHtml}${nonSepParts.tailHtml}`.includes('| --- | note'));
  // Once trailing newline closes the incomplete separator line, renders immediately without dropping text
  const closedIncomplete = `${header}| --- | --\n`;
  const closedParts = renderStreamingMarkdownParts(closedIncomplete, 'Copy');
  assert.ok(`${closedParts.stableHtml}${closedParts.tailHtml}`.includes('| --- | --'));
  // Inside an existing table body, partial negative cell text must not be suppressed
  const inBody = '| A | B |\n| --- | --- |\n| 1 | 2 |\n| -';
  const bodyParts = renderStreamingMarkdownParts(inBody, 'Copy');
  assert.ok(`${bodyParts.stableHtml}${bodyParts.tailHtml}`.includes('<td>-</td>') || `${bodyParts.stableHtml}${bodyParts.tailHtml}`.includes('style="text-align:left">-</td>'));
});
test('clearMarkdownCache clears cached renders safely without altering subsequent output', () => {
  const doc = '# Title\n\nSome **bold** and `code`.';
  const before = renderMarkdownHtml(doc, 'Copy');
  const streamedBefore = renderStreamingMarkdownParts(doc, 'Copy');
  clearMarkdownCache();
  const after = renderMarkdownHtml(doc, 'Copy');
  const streamedAfter = renderStreamingMarkdownParts(doc, 'Copy');
  assert.equal(after, before);
  assert.deepEqual(streamedAfter, streamedBefore);
});
test('renderStreamingMarkdownParts matches full render with apostrophes in line comments and multiline strings', () => {
  const cases = [
    [
      '```ts',
      "// don't mutate caller state",
      'const a = "hello";',
      "// it's safe to reuse",
      'const b = 42;',
      '```',
    ].join('\n'),
    [
      '```py',
      "# don't mutate caller state",
      'a = "hello"',
      "# it's safe to reuse",
      'b = 42',
      '```',
    ].join('\n'),
    [
      '```sh',
      'echo "line one',
      'line two"',
      '# keep going',
      'echo done',
      '```',
    ].join('\n'),
  ];
  for (const doc of cases) {
    clearMarkdownCache();
    for (let len = 1; len <= doc.length; len += 5) {
      const prefix = doc.slice(0, len);
      const streamed = renderMarkdownHtml(prefix, 'Copy', {}, { uncached: true });
      const full = renderMarkdownHtml(prefix, 'Copy');
      assert.equal(streamed, full, `mismatch at length ${len} for:\n${prefix}`);
    }
    assert.equal(
      renderMarkdownHtml(doc, 'Copy', {}, { uncached: true }),
      renderMarkdownHtml(doc, 'Copy'),
    );
  }
});
