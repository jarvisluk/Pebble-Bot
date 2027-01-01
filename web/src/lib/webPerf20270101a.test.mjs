import assert from 'node:assert/strict';
import { test } from 'node:test';
import { highlightCodeHtml, highlightLinesHtml } from './syntaxHighlight.ts';
import { clearMarkdownCache, renderMarkdownHtml } from './markdown.ts';

function naiveBalanceLines(highlighted) {
  const rawLines = highlighted.split('\n');
  const openStack = [];
  const closeTag = '</span>';
  return rawLines.map((line) => {
    if (openStack.length === 0 && line.indexOf('<') === -1) return line;
    const prefix = openStack.join('');
    let pos = line.indexOf('<', 0);
    while (pos !== -1) {
      if (line.startsWith(closeTag, pos)) {
        openStack.pop();
        pos = line.indexOf('<', pos + 7);
      } else if (line.startsWith('<span class="tok-', pos)) {
        const gt = line.indexOf('>', pos + 17);
        if (gt === -1) break;
        openStack.push(line.slice(pos, gt + 1));
        pos = line.indexOf('<', gt + 1);
      } else {
        pos = line.indexOf('<', pos + 1);
      }
    }
    const suffix = openStack.length > 0 ? closeTag.repeat(openStack.length) : '';
    return prefix + line + suffix;
  });
}

test('highlightLinesHtml single-line fast path matches naive balancing across languages', () => {
  const cases = [
    ['ts', 'export const count = 42;\nfunction greet(name: string): string { return "hi " + name; }'],
    ['go', 'func Add(a, b int) int {\n\treturn a + b\n}'],
    ['json', '{\n  "ok": true,\n  "count": 12,\n  "empty": null\n}'],
    ['yaml', 'name: pebble\nenabled: true\ncount: 3'],
    ['toml', '[server]\nport = 8080\nhost = "127.0.0.1"'],
    ['diff', '--- a/x\n+++ b/x\n@@ -1 +1 @@\n-old\n+new'],
    ['html', '<div class="box" data-id="1"><span>hi &amp; bye</span></div>'],
    ['css', '.btn { color: #fff; font-size: 14px; }'],
    ['c', '#include <stdio.h>\nint main() { return 0; }'],
    ['makefile', '.PHONY: build test\nbuild:\n\tgo build ./...'],
    ['', 'plain <script>alert("x")</script>\nline 2 & \'quote\''],
    ['unknown-lang', 'a < b && c > d\n"quoted"'],
  ];

  for (const [lang, code] of cases) {
    const html = highlightCodeHtml(code, lang);
    const expected = naiveBalanceLines(html);
    const actual = highlightLinesHtml(code, lang);
    assert.deepEqual(actual, expected, `mismatch for lang=${lang}`);
  }
});

test('highlightLinesHtml balances multi-line comments, template literals, and markup comments', () => {
  const cases = [
    ['ts', '/* line 1\nline 2\nline 3 */\nconst x = 1;'],
    ['ts', 'const s = `alpha\nbeta\ngamma`;\nreturn s;'],
    ['python', 'doc = """line 1\nline 2\nline 3"""\nprint(doc)'],
    ['html', '<!-- comment 1\ncomment 2 -->\n<div>ok</div>'],
    ['json', '{\n  "bad": "line1\nline2"\n}'],
  ];

  for (const [lang, code] of cases) {
    const html = highlightCodeHtml(code, lang);
    const expected = naiveBalanceLines(html);
    const actual = highlightLinesHtml(code, lang);
    assert.deepEqual(actual, expected, `multiline mismatch for lang=${lang}`);
    // Every line must have balanced <span> and </span> counts.
    for (let i = 0; i < actual.length; i += 1) {
      const opens = (actual[i].match(/<span class="tok-/g) || []).length;
      const closes = (actual[i].match(/<\/span>/g) || []).length;
      assert.equal(opens, closes, `unbalanced span on line ${i} for lang=${lang}: ${actual[i]}`);
    }
  }
});

test('highlightLinesHtml resets multiline state between consecutive calls', () => {
  const multi = highlightLinesHtml('/* a\nb */', 'ts');
  assert.equal(multi.length, 2);
  assert.match(multi[0], /<\/span>$/);
  assert.match(multi[1], /^<span class="tok-com">/);

  const single = highlightLinesHtml('const a = 1;\nconst b = 2;', 'ts');
  assert.deepEqual(single, naiveBalanceLines(highlightCodeHtml('const a = 1;\nconst b = 2;', 'ts')));

  // Calling highlightCodeHtml with multiline then highlightLinesHtml with single-line.
  highlightCodeHtml('/* x\ny */', 'ts');
  const singleAfter = highlightLinesHtml('let z = 3;', 'ts');
  assert.deepEqual(singleAfter, [highlightCodeHtml('let z = 3;', 'ts')]);
});

test('highlightCodeHtml safely escapes HTML-special characters around wrapRaw tokens', () => {
  const ts = 'const msg = "<script>&\\"\'</script>"; if (a < b && c > d) { return FooBar(123); }';
  const html = highlightCodeHtml(ts, 'ts');
  assert.ok(!html.includes('<script>'), 'raw script tag must be escaped');
  assert.ok(html.includes('&lt;script&gt;'));
  assert.ok(html.includes('<span class="tok-kw">const</span>'));
  assert.ok(html.includes('<span class="tok-fn">FooBar</span>'));
  assert.ok(html.includes('<span class="tok-num">123</span>'));

  assert.deepEqual(highlightLinesHtml('', 'ts'), ['']);
});

test('markdown inline trigger LUT preserves all inline constructs and CJK text', () => {
  clearMarkdownCache();
  const input = [
    'Plain **bold** *italic* ***both*** ~~del~~ `code` \\*escaped\\*',
    'Link [Docs](https://example.com/a?b=1&c=2) and bare https://example.org/test.',
    'Image ![alt](https://example.com/pic.png) and <b>tag</b> and footnote[^1]',
    'Math $x + y$ and dollar $100 and CJK \u4e2d\u6587\u6d4b\u8bd5 with __under__ and _em_.',
    '[^1]: note body',
  ].join('\n\n');

  const html = renderMarkdownHtml(input, 'Copy');
  assert.ok(html.includes('<strong>bold</strong>'));
  assert.ok(html.includes('<em>italic</em>'));
  assert.ok(html.includes('<strong><em>both</em></strong>'));
  assert.ok(html.includes('<del>del</del>'));
  assert.ok(html.includes('<code>code</code>'));
  assert.ok(html.includes('*escaped*'));
  assert.ok(html.includes('<a href="https://example.com/a?b=1&amp;c=2"'));
  assert.ok(html.includes('<a href="https://example.org/test"'));
  assert.ok(html.includes('<img class="md-img" src="https://example.com/pic.png"'));
  assert.ok(html.includes('<b>tag</b>'));
  assert.ok(html.includes('<sup class="md-fn-ref">1</sup>'));
  assert.ok(html.includes('<span class="md-math-inline">x + y</span>'));
  assert.ok(html.includes('$100'));
  assert.ok(html.includes('\u4e2d\u6587\u6d4b\u8bd5'));
  assert.ok(html.includes('<strong>under</strong>'));
  assert.ok(html.includes('<em>em</em>'));
});
