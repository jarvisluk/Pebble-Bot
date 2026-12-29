import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { renderMarkdownHtml, renderStreamingMarkdownParts } from './markdown.ts';
import { projectChatMessages, mergeOutboxIntoMessages } from './chatOutbox.ts';

const LABELS = { copy: 'Copy', copied: 'Copied', run: 'Run' };

function streamInChunks(text, chunkSize) {
  let parts = { stableHtml: '', tailHtml: '' };
  for (let pos = chunkSize; pos < text.length; pos += chunkSize) {
    parts = renderStreamingMarkdownParts(text.slice(0, pos), 'Copy', LABELS);
  }
  return renderStreamingMarkdownParts(text, 'Copy', LABELS);
}

test('incremental markup fence streaming matches full renderMarkdown byte-for-byte', () => {
  const cases = [
    {
      name: 'html tags and attributes',
      md: [
        '```html',
        '<!doctype html>',
        '<div class="root" data-id="1">',
        '  <span class=\'label\'>Hello &amp; world</span>',
        '  <button type="button" disabled>Run</button>',
        '</div>',
        '```',
      ].join('\n'),
    },
    {
      name: 'html multiline comment and tag spanning lines',
      md: [
        '```html',
        '<!-- line 1 of comment',
        '     still comment with <fake tag="1">',
        '     end of comment -->',
        '<section',
        '  id="hero"',
        '  data-desc="line 1',
        'line 2">',
        '  <p>After multiline tag</p>',
        '</section>',
        '```',
      ].join('\n'),
    },
    {
      name: 'svg self-closing tags and single-quoted attrs',
      md: [
        '```svg',
        '<svg viewBox="0 0 24 24" fill=\'none\'>',
        '  <path d="M1 2L3 4" stroke="currentColor" />',
        '  <!-- comment',
        '       inside svg -->',
        '  <circle cx="12" cy="12" r="10" />',
        '</svg>',
        '```',
      ].join('\n'),
    },
    {
      name: 'xml with processing instruction and malformed angle brackets',
      md: [
        '```xml',
        '<?xml version="1.0" encoding="UTF-8"?>',
        '<root>',
        '  <item>a < b && c > d</item>',
        '  <',
        '  <!',
        '  <end/>',
        '</root>',
        '```',
      ].join('\n'),
    },
  ];

  for (const tc of cases) {
    const expected = renderMarkdownHtml(tc.md, 'Copy', LABELS);
    for (const chunkSize of [7, 13, 29]) {
      const streamed = streamInChunks(tc.md, chunkSize);
      assert.equal(
        `<div class="md">${streamed.stableHtml}${streamed.tailHtml}</div>`,
        expected,
        `${tc.name} mismatch with chunkSize=${chunkSize}`,
      );
    }
  }
});

test('markdown.ts uses incremental markup lexer instead of FENCE_MODE_ALWAYS_MULTILINE for MARKUP_LANGS', () => {
  const src = readFileSync(new URL('./markdown.ts', import.meta.url), 'utf8');
  assert.ok(src.includes('function advanceMarkupLexMode('), 'markdown.ts must define advanceMarkupLexMode');
  assert.ok(
    src.includes('if (MARKUP_LANGS.has(lower)) {\n    return advanceMarkupLexMode(src, start, end, initialMode);'),
    'advanceFenceLexMode must delegate MARKUP_LANGS to advanceMarkupLexMode',
  );
  assert.ok(
    !src.includes('if (MARKUP_LANGS.has(lower)) return FENCE_MODE_ALWAYS_MULTILINE;'),
    'MARKUP_LANGS must not short-circuit to FENCE_MODE_ALWAYS_MULTILINE',
  );
});

test('projectChatMessages reuses precomputed confirmedIds without calling extractConfirmedClientMsgIds twice', () => {
  const src = readFileSync(new URL('./chatOutbox.ts', import.meta.url), 'utf8');
  const fnStart = src.indexOf('export function projectChatMessages(');
  const fnEnd = src.indexOf('\n/**\n * Pure view projection for Sub-bot task outbox items.');
  assert.ok(fnStart !== -1 && fnEnd > fnStart, 'projectChatMessages body must be locatable');
  const body = src.slice(fnStart, fnEnd);
  assert.ok(
    body.includes('mergeOutboxIntoMessagesWithConfirmed(durableMsgs, visibleOutbox, durableConfirmed, opts)'),
    'projectChatMessages must pass durableConfirmed to mergeOutboxIntoMessagesWithConfirmed',
  );

  // Functional parity with direct mergeOutboxIntoMessages
  const durable = [
    { id: 'm1', role: 'user', text: 'first', createdAt: '2026-12-29T00:00:00Z', clientMsgId: 'c1' },
    { id: 'm2', role: 'assistant', text: 'reply', createdAt: '2026-12-29T00:00:05Z' },
  ];
  const outbox = [
    { clientMsgId: 'c1', botId: 'b1', text: 'first', status: 'accepted_durable_pending', createdAt: '2026-12-29T00:00:00Z' },
    { clientMsgId: 'c2', botId: 'b1', text: 'queued-in-tray', status: 'accepted_queued', createdAt: '2026-12-29T00:00:10Z' },
    { clientMsgId: 'c3', botId: 'b1', text: 'sending-now', status: 'sending', createdAt: '2026-12-29T00:00:12Z' },
  ];
  const queued = [{ id: 'q1', clientMsgId: 'c2', text: 'queued-in-tray', createdAt: '2026-12-29T00:00:10Z' }];

  const projected = projectChatMessages(durable, queued, outbox, { serverSupportsClientMsgIDEcho: true });
  const visibleOnly = outbox.filter((x) => x.clientMsgId === 'c3');
  const merged = mergeOutboxIntoMessages(durable, visibleOnly, { serverSupportsClientMsgIDEcho: true });
  assert.deepEqual(projected, merged);
  assert.equal(projected.length, 3);
  assert.equal(projected[2].clientMsgId, 'c3');
});
