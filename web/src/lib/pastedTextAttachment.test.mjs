import assert from 'node:assert/strict';
import test from 'node:test';
import {
  COMPOSER_REVERT_MAX_CHARS,
  MAX_TEXT_ATTACHMENT_BYTES,
  MAX_TEXT_PREVIEW_CHARS,
  PASTE_TO_ATTACHMENT_THRESHOLD,
  buildPastedTextFileName,
  canRevertPastedTextToDraft,
  countTextLines,
  detectPastedTextFormat,
  formatCompactCharCount,
  getTextAttachmentBadgeLabel,
  isMarkdownAttachment,
  isPreviewableTextAttachment,
  mergeRevertedTextIntoDraft,
  mimeTypeForPastedTextExt,
  shouldConvertPastedTextToAttachment,
} from './pastedTextAttachment.ts';

test('shared constants match cross-platform specification', () => {
  assert.equal(PASTE_TO_ATTACHMENT_THRESHOLD, 4000);
  assert.equal(COMPOSER_REVERT_MAX_CHARS, 24000);
  assert.equal(MAX_TEXT_PREVIEW_CHARS, 200000);
  assert.equal(MAX_TEXT_ATTACHMENT_BYTES, 50 * 1024 * 1024);
});

test('shouldConvertPastedTextToAttachment enforces threshold, non-blank guard, and combined ceiling', () => {
  assert.equal(shouldConvertPastedTextToAttachment(''), false);
  assert.equal(shouldConvertPastedTextToAttachment('   \n\t  '.repeat(1000)), false);
  assert.equal(shouldConvertPastedTextToAttachment('a'.repeat(3999), 0), false);
  assert.equal(shouldConvertPastedTextToAttachment('a'.repeat(4000), 0), true);

  // Combined draft + paste exceeds 24000: convert when paste >= 200 chars, not when tiny.
  assert.equal(shouldConvertPastedTextToAttachment('x'.repeat(199), 23900), false);
  assert.equal(shouldConvertPastedTextToAttachment('x'.repeat(200), 23800), false);
  assert.equal(shouldConvertPastedTextToAttachment('x'.repeat(200), 23801), true);
  assert.equal(shouldConvertPastedTextToAttachment(' '.repeat(300), 23900), false);
});

test('detectPastedTextFormat identifies markdown documents accurately', () => {
  const mdDoc = [
    '# Architecture Overview',
    '',
    'See [Design Doc](https://example.com/design) for details.',
    '',
    '## Components',
    '- Router',
    '- Worker',
    '- Storage',
  ].join('\n');
  assert.equal(detectPastedTextFormat(mdDoc), 'md');

  const frontmatterDoc = ['---', 'title: Release Plan', 'owner: forge', '---', 'Plain summary text.'].join('\n');
  assert.equal(detectPastedTextFormat(frontmatterDoc), 'md');

  const tableDoc = ['| Name | Value |', '| --- | --- |', '| A | 1 |'].join('\n');
  assert.equal(detectPastedTextFormat(tableDoc), 'md');

  const fencedCodeDoc = ['Here is a snippet:', '```ts', 'const x = 1;', '```'].join('\n');
  assert.equal(detectPastedTextFormat(fencedCodeDoc), 'md');

  const taskListWithHeading = ['# Todo', '- [x] Done', '- [ ] Next'].join('\n');
  assert.equal(detectPastedTextFormat(taskListWithHeading), 'md');
});

test('detectPastedTextFormat guards against plain text, JSON, XML/HTML, and logs', () => {
  const plainProse = 'This is a long plain text paragraph.\n'.repeat(100);
  assert.equal(detectPastedTextFormat(plainProse), 'txt');

  const jsonPayload = JSON.stringify(
    {
      title: '# Not a heading',
      body: 'Use **bold** and `code` with [link](https://example.com)',
      items: [1, 2, 3],
    },
    null,
    2,
  );
  assert.equal(detectPastedTextFormat(jsonPayload), 'txt');

  const xmlDoc = '<?xml version="1.0"?>\n<root>\n# Heading inside xml\n**bold** `code`\n</root>';
  assert.equal(detectPastedTextFormat(xmlDoc), 'txt');

  const htmlDoc = '<!DOCTYPE html>\n<html><body>\n# Heading\n[link](https://example.com)\n</body></html>';
  assert.equal(detectPastedTextFormat(htmlDoc), 'txt');

  const logDump = [
    '2026-04-12T10:00:01Z INFO starting worker',
    '2026-04-12T10:00:02Z WARN retrying connection [docs](https://example.com)',
    '2026-04-12T10:00:03Z ERROR failed to connect',
    '    at Worker.run(worker.ts:42)',
    '    at main(index.ts:10)',
  ].join('\n');
  assert.equal(detectPastedTextFormat(logDump), 'txt');

  // Inside fenced code block, markdown syntax does not leak out, while closed fence alone is +3.
  const unclosedFenceOnly = '~~~\n# fake heading\n| a | b |\n| --- | --- |\n';
  assert.equal(detectPastedTextFormat(unclosedFenceOnly), 'txt');
});

test('buildPastedTextFileName extracts markdown heading slug, falls back to local timestamp, and deduplicates', () => {
  const fixedNow = new Date(2026, 3, 12, 9, 5, 7);

  assert.equal(
    buildPastedTextFileName('# Release **Notes**: v1.2 / API?\n\nDetails...', 'md', [], fixedNow),
    'Release-Notes-v1.2-API.md',
  );

  // Cap at 36 chars and strip trailing dashes.
  const longHeading = `# ${'abcdefghij'.repeat(5)}\nbody`;
  const longName = buildPastedTextFileName(longHeading, 'md', [], fixedNow);
  assert.equal(longName.endsWith('.md'), true);
  assert.ok(longName.length <= 36 + 3);

  // Fallback for md without heading and for txt.
  assert.equal(buildPastedTextFileName('no heading here', 'md', [], fixedNow), 'pasted-note-090507.md');
  assert.equal(buildPastedTextFileName('# Heading ignored for txt', 'txt', [], fixedNow), 'pasted-text-090507.txt');

  // Deduplication against existing names (case-insensitive).
  assert.equal(
    buildPastedTextFileName('# Summary\ncontent', 'md', ['summary.md', 'Summary-2.md'], fixedNow),
    'Summary-3.md',
  );
  assert.equal(
    buildPastedTextFileName('plain text', 'txt', ['pasted-text-090507.txt'], fixedNow),
    'pasted-text-090507-2.txt',
  );
});

test('countTextLines, formatCompactCharCount, and badge/mime helpers work as expected', () => {
  assert.equal(countTextLines(''), 0);
  assert.equal(countTextLines('single line'), 1);
  assert.equal(countTextLines('a\nb\nc'), 3);
  assert.equal(countTextLines('a\r\nb\r\n'), 3);

  assert.equal(formatCompactCharCount(850), '850');
  assert.equal(formatCompactCharCount(8400), '8.4K');
  assert.equal(formatCompactCharCount(8000), '8K');
  assert.equal(formatCompactCharCount(12000), '12K');
  assert.equal(formatCompactCharCount(1_250_000), '1.3M');

  assert.equal(mimeTypeForPastedTextExt('md'), 'text/markdown; charset=utf-8');
  assert.equal(mimeTypeForPastedTextExt('txt'), 'text/plain; charset=utf-8');
  assert.equal(getTextAttachmentBadgeLabel('note.md'), 'MD');
  assert.equal(getTextAttachmentBadgeLabel('note.txt'), 'TXT');
  assert.equal(isMarkdownAttachment({ name: 'README.markdown' }), true);
  assert.equal(isMarkdownAttachment({ mimeType: 'text/markdown; charset=utf-8' }), true);
  assert.equal(isMarkdownAttachment({ name: 'log.txt', mimeType: 'text/plain' }), false);
});

test('isPreviewableTextAttachment distinguishes text/code from html, images, and binaries', () => {
  assert.equal(isPreviewableTextAttachment({ name: 'note.txt' }), true);
  assert.equal(isPreviewableTextAttachment({ name: 'spec.md' }), true);
  assert.equal(isPreviewableTextAttachment({ name: 'data.json' }), true);
  assert.equal(isPreviewableTextAttachment({ name: 'server.log' }), true);
  assert.equal(isPreviewableTextAttachment({ name: 'unknown', mimeType: 'text/plain; charset=utf-8' }), true);
  assert.equal(isPreviewableTextAttachment({ name: 'payload', mimeType: 'application/json' }), true);

  // HTML keeps its dedicated Stage HTML preview.
  assert.equal(isPreviewableTextAttachment({ name: 'report.html', mimeType: 'text/html' }), false);
  assert.equal(isPreviewableTextAttachment({ name: 'page.htm' }), false);

  // Images and binaries are not text-previewable.
  assert.equal(isPreviewableTextAttachment({ name: 'shot.png', kind: 'image', mimeType: 'image/png' }), false);
  assert.equal(isPreviewableTextAttachment({ name: 'archive.zip', mimeType: 'application/zip' }), false);
  assert.equal(isPreviewableTextAttachment({ name: 'doc.pdf', mimeType: 'application/pdf' }), false);
});

test('canRevertPastedTextToDraft and mergeRevertedTextIntoDraft enforce safe ceiling and spacing', () => {
  assert.deepEqual(canRevertPastedTextToDraft('hello', 0), {
    allowed: true,
    totalChars: 5,
    limit: COMPOSER_REVERT_MAX_CHARS,
  });
  assert.deepEqual(canRevertPastedTextToDraft('a'.repeat(24000), 0), {
    allowed: true,
    totalChars: 24000,
    limit: COMPOSER_REVERT_MAX_CHARS,
  });
  assert.deepEqual(canRevertPastedTextToDraft('a'.repeat(24001), 0), {
    allowed: false,
    totalChars: 24001,
    limit: COMPOSER_REVERT_MAX_CHARS,
  });
  assert.deepEqual(canRevertPastedTextToDraft('a'.repeat(5000), 20000), {
    allowed: false,
    totalChars: 25000,
    limit: COMPOSER_REVERT_MAX_CHARS,
  });
  assert.equal(canRevertPastedTextToDraft('', 0).allowed, false);

  assert.equal(mergeRevertedTextIntoDraft('', 'pasted'), 'pasted');
  assert.equal(mergeRevertedTextIntoDraft('intro', 'pasted'), 'intro\n\npasted');
  assert.equal(mergeRevertedTextIntoDraft('intro\n', 'pasted'), 'intro\n\npasted');
  assert.equal(mergeRevertedTextIntoDraft('intro\n\n', 'pasted'), 'intro\n\npasted');
});
