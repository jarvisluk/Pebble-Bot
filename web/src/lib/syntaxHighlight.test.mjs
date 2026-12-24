import assert from 'node:assert/strict';
import test from 'node:test';
import {
  highlightCodeHtml,
  highlightLinesHtml,
  inferLanguageFromPath,
  normalizeHighlightLang,
  parseCsvRows,
} from './syntaxHighlight.ts';

test('normalizeHighlightLang and inferLanguageFromPath cover common extensions and filenames', () => {
  assert.equal(normalizeHighlightLang('py'), 'python');
  assert.equal(normalizeHighlightLang('TSX'), 'typescript');
  assert.equal(normalizeHighlightLang('golang'), 'go');
  assert.equal(normalizeHighlightLang('yml'), 'yaml');
  assert.equal(normalizeHighlightLang('patch'), 'diff');
  assert.equal(normalizeHighlightLang('unknownlang'), '');

  assert.equal(inferLanguageFromPath('cmd/server/main.go'), 'go');
  assert.equal(inferLanguageFromPath('web/src/App.tsx'), 'typescript');
  assert.equal(inferLanguageFromPath('Dockerfile'), 'dockerfile');
  assert.equal(inferLanguageFromPath('Dockerfile.prod'), 'dockerfile');
  assert.equal(inferLanguageFromPath('Makefile'), 'makefile');
  assert.equal(inferLanguageFromPath('changes.diff'), 'diff');
  assert.equal(inferLanguageFromPath('config', 'application/json'), 'json');
  assert.equal(inferLanguageFromPath('icon', 'image/svg+xml'), 'xml');
});

test('highlightCodeHtml safely escapes HTML/XSS across languages', () => {
  const xss = 'const x = "<script>alert(1)</script>"; // <b>hi</b>';
  const out = highlightCodeHtml(xss, 'ts');
  assert.ok(!out.includes('<script>'));
  assert.ok(!out.includes('<b>hi</b>'));
  assert.ok(out.includes('&lt;script&gt;alert(1)&lt;/script&gt;'));
  assert.ok(out.includes('<span class="tok-kw">const</span>'));
  assert.ok(out.includes('<span class="tok-com">// &lt;b&gt;hi&lt;/b&gt;</span>'));
});

test('highlightCodeHtml highlights Python, Go, Rust, JSON, YAML, TOML, SQL, CSS, HTML, Shell, Dockerfile, Makefile, Diff', () => {
  const py = highlightCodeHtml('@decorator\ndef greet(name: str) -> int:\n    return 42 # ok', 'python');
  assert.ok(py.includes('<span class="tok-attr">@decorator</span>'));
  assert.ok(py.includes('<span class="tok-kw">def</span>'));
  assert.ok(py.includes('<span class="tok-fn">greet</span>'));
  assert.ok(py.includes('<span class="tok-num">42</span>'));
  assert.ok(py.includes('<span class="tok-com"># ok</span>'));

  const go = highlightCodeHtml('func main() {\n\tfmt.Println("hi")\n}', 'go');
  assert.ok(go.includes('<span class="tok-kw">func</span>'));
  assert.ok(go.includes('<span class="tok-fn">main</span>'));
  assert.ok(go.includes('<span class="tok-str">&quot;hi&quot;</span>'));

  const rs = highlightCodeHtml('pub fn add(a: i32) -> i32 { a + 1 }', 'rust');
  assert.ok(rs.includes('<span class="tok-kw">pub</span>'));
  assert.ok(rs.includes('<span class="tok-type">i32</span>'));

  const json = highlightCodeHtml('{"ok": true, "count": 3, "msg": "hi"}', 'json');
  assert.ok(json.includes('<span class="tok-attr">&quot;ok&quot;</span>'));
  assert.ok(json.includes('<span class="tok-kw">true</span>'));
  assert.ok(json.includes('<span class="tok-num">3</span>'));

  const yaml = highlightCodeHtml('host: "localhost"\nport: 8080\n# comment', 'yaml');
  assert.ok(yaml.includes('<span class="tok-attr">host</span>'));
  assert.ok(yaml.includes('<span class="tok-num">8080</span>'));
  assert.ok(yaml.includes('<span class="tok-com"># comment</span>'));

  const toml = highlightCodeHtml('[server]\nport = 3000\nenabled = true', 'toml');
  assert.ok(toml.includes('<span class="tok-tag">[server]</span>'));
  assert.ok(toml.includes('<span class="tok-attr">port </span>'));
  assert.ok(toml.includes('<span class="tok-kw">true</span>'));

  const sql = highlightCodeHtml("SELECT id FROM users WHERE name = 'alice'", 'sql');
  assert.ok(sql.includes('<span class="tok-kw">SELECT</span>'));
  assert.ok(sql.includes('<span class="tok-str">&#39;alice&#39;</span>'));

  const css = highlightCodeHtml('.btn { color: var(--text); font-size: 1rem; }', 'css');
  assert.ok(css.includes('<span class="tok-attr">color</span>'));
  assert.ok(css.includes('<span class="tok-num">1rem</span>'));

  const html = highlightCodeHtml('<div class="box"><!-- note -->hi</div>', 'html');
  assert.ok(html.includes('<span class="tok-tag">div</span>'));
  assert.ok(html.includes('<span class="tok-attr">class</span>'));
  assert.ok(html.includes('<span class="tok-com">&lt;!-- note --&gt;</span>'));

  const sh = highlightCodeHtml('export FOO="bar"\n# end', 'bash');
  assert.ok(sh.includes('<span class="tok-kw">export</span>'));
  assert.ok(sh.includes('<span class="tok-str">&quot;bar&quot;</span>'));

  const df = highlightCodeHtml('FROM golang:1.22 AS builder\nRUN echo ok', 'dockerfile');
  assert.ok(df.includes('<span class="tok-kw">FROM</span>'));
  assert.ok(df.includes('<span class="tok-kw">RUN</span>'));

  const mk = highlightCodeHtml('.PHONY: build\n# target', 'makefile');
  assert.ok(mk.includes('<span class="tok-kw">.PHONY</span>'));
  assert.ok(mk.includes('<span class="tok-com"># target</span>'));

  const diff = highlightCodeHtml('@@ -1,2 +1,2 @@\n-old\n+new\n ctx', 'diff');
  assert.ok(diff.includes('<span class="tok-hunk">@@ -1,2 +1,2 @@</span>'));
  assert.ok(diff.includes('<span class="tok-del">-old</span>'));
  assert.ok(diff.includes('<span class="tok-add">+new</span>'));
});

test('highlightLinesHtml keeps multi-line comment spans balanced per line', () => {
  const lines = highlightLinesHtml('/* line1\nline2 */\nconst a = 1;', 'ts');
  assert.equal(lines.length, 3);
  assert.equal(lines[0], '<span class="tok-com">/* line1</span>');
  assert.equal(lines[1], '<span class="tok-com">line2 */</span>');
  assert.ok(lines[2].includes('<span class="tok-kw">const</span>'));
});

test('parseCsvRows handles RFC-4180 quotes, escaped quotes, embedded commas and newlines', () => {
  const csv = 'name,note\r\n"Alice","hello, ""world"""\r\n"Bob","line1\nline2"\r\n';
  const rows = parseCsvRows(csv);
  assert.deepEqual(rows, [
    ['name', 'note'],
    ['Alice', 'hello, "world"'],
    ['Bob', 'line1\nline2'],
  ]);

  const tsv = 'a\tb\n1\t2\n';
  assert.deepEqual(parseCsvRows(tsv, '\t'), [
    ['a', 'b'],
    ['1', '2'],
  ]);
});

test('syntaxHighlight and parseCsvRows handle large inputs within generous throughput budget', () => {
  const tsLine =
    'export async function fetchUserProfile(id: string, opts: Record<string, unknown> = {}): Promise<UserProfile> { const res = await fetch("/api/users/" + id); return res.json() as Promise<UserProfile>; } // comment 12345';
  const tsCode = Array.from({ length: 5000 }, (_, i) =>
    i % 200 === 0 ? `/* block comment line ${i}` : i % 200 === 2 ? 'end block */' : tsLine
  ).join('\n');

  const pyBlock =
    '@cache\ndef compute_score(name: str, items: list[int], threshold: float = 0.75) -> int: # check 42\n    return sum(x for x in items if x > threshold) if name else 0';
  const pyCode = Array.from({ length: 2500 }, () => pyBlock).join('\n');

  const csvRow =
    '12345,"Alice Smith, Jr.","Notes about ""project"" alpha",2026-12-24T12:00:00Z,98.76,active';
  const csv =
    'id,name,notes,updated,score,status\n' +
    Array.from({ length: 10000 }, () => csvRow).join('\n');

  const t0 = performance.now();
  const tsLines = highlightLinesHtml(tsCode, 'ts');
  const t1 = performance.now();
  const pyLines = highlightLinesHtml(pyCode, 'python');
  const t2 = performance.now();
  const csvRows = parseCsvRows(csv);
  const t3 = performance.now();

  assert.equal(tsLines.length, 5000);
  assert.equal(pyLines.length, 7500);
  assert.equal(csvRows.length, 10001);
  assert.equal(csvRows[1][1], 'Alice Smith, Jr.');
  assert.equal(csvRows[1][2], 'Notes about "project" alpha');
  assert.ok(t1 - t0 < 2000, `TS 5000-line highlight too slow: ${(t1 - t0).toFixed(1)}ms`);
  assert.ok(t2 - t1 < 2000, `Python 7500-line highlight too slow: ${(t2 - t1).toFixed(1)}ms`);
  assert.ok(t3 - t2 < 2000, `CSV 10000-row parse too slow: ${(t3 - t2).toFixed(1)}ms`);
});
