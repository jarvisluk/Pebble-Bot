import assert from 'node:assert/strict';
import test from 'node:test';
import { clearMarkdownCache, renderMarkdownHtml, renderStreamingMarkdownParts } from './markdown.ts';

function assertStreamingParity(doc, step = 5, label = 'doc') {
  clearMarkdownCache();
  for (let len = 1; len <= doc.length; len += step) {
    const prefix = doc.slice(0, len);
    const parts = renderStreamingMarkdownParts(prefix, 'Copy');
    const streamed = `<div class="md">${parts.stableHtml}${parts.tailHtml}</div>`;
    const full = renderMarkdownHtml(prefix, 'Copy');
    assert.equal(streamed, full, `${label}: mismatch at prefix length ${len}`);
  }
  const endParts = renderStreamingMarkdownParts(doc, 'Copy');
  const endStreamed = `<div class="md">${endParts.stableHtml}${endParts.tailHtml}</div>`;
  const endFull = renderMarkdownHtml(doc, 'Copy');
  assert.equal(endStreamed, endFull, `${label}: mismatch at end`);
}

test('renderStreamingMarkdownParts matches full render across multiline lexer transitions', () => {
  const cases = [
    [
      'ts-template-and-jsdoc',
      [
        '```ts',
        '/** Multi-line JSDoc',
        ' * with "quote" and // fake slash',
        ' */',
        'export function greet(name: string): string {',
        '  // glob src/*.ts and /* not a block comment',
        '  const s = "literal /* not comment";',
        '  const msg = `hello',
        'world ${name}`;',
        '  return msg + s;',
        '}',
        '```',
      ].join('\n'),
    ],
    [
      'py-triple-quotes',
      [
        '```python',
        'def demo():',
        '    """Line one',
        '    # not a comment',
        '    escaped \\""" still in string',
        '    Line two"""',
        "    alt = '''single",
        "    triple'''",
        '    return alt',
        '```',
      ].join('\n'),
    ],
    [
      'bash-quoting-and-backticks',
      [
        '```bash',
        'echo foo#bar # trailing comment with \'apostrophe\'',
        'VER=`cat VERSION`',
        "SQ='line one",
        "line two'",
        'DQ="alpha',
        'beta"',
        'echo "$VER $SQ $DQ"',
        '```',
      ].join('\n'),
    ],
    [
      'rust-lifetimes-and-block-comment',
      [
        '```rust',
        '/* start',
        ' * middle',
        ' */',
        "fn first<'a>(x: &'a str) -> &'a str {",
        '    x',
        '}',
        '```',
      ].join('\n'),
    ],
    [
      'sql-comments',
      [
        '```sql',
        '-- header with /* not block',
        '/* block',
        '   comment */',
        'SELECT id FROM items WHERE active = true;',
        '```',
      ].join('\n'),
    ],
    [
      'html-multiline-tag',
      [
        '```html',
        '<div',
        '  class="card"',
        '  data-x="1"',
        '>Hello</div>',
        '<!-- comment',
        '   end -->',
        '```',
      ].join('\n'),
    ],
    [
      'json-multiline-string',
      [
        '```json',
        '{',
        '  "key": "value",',
        '  "count": 42',
        '}',
        '```',
      ].join('\n'),
    ],
    [
      'ts-blank-lines-and-close',
      [
        '```ts',
        '',
        '/* open',
        'close */',
        '',
        'const x = 1;',
        '```',
      ].join('\n'),
    ],
  ];

  for (const [label, doc] of cases) {
    assertStreamingParity(doc, 3, label);
  }
});

test('renderStreamingMarkdownParts handles unclosed block comment up to closing fence', () => {
  const doc = [
    '```ts',
    'const a = 1;',
    '/* unclosed comment',
    '   still inside',
    '```',
  ].join('\n');
  assertStreamingParity(doc, 2, 'unclosed-block-comment');
});
