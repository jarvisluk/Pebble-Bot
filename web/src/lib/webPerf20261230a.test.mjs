import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { buildForwardPreviewSnippet, resolveForwardedMessageParts } from './forwardMessage.ts';
import { areMessagesEquivalent } from './chatCache.ts';

function refBuildForwardPreviewSnippet(text, maxLen = 220) {
  const singleLine = (text || '')
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean)
    .join(' ');
  return singleLine.length > maxLen ? `${singleLine.slice(0, maxLen)}…` : singleLine;
}

test('buildForwardPreviewSnippet matches reference output across edge cases', () => {
  const cases = [
    '',
    '   ',
    '\n\r\n\t  \n',
    'hello',
    '  hello  ',
    '  line1  \r\n\r\n\tline2\n   line3  ',
    '\u00a0unicode\u3000space\n\u2003next line\u00a0',
    'a'.repeat(220),
    'a'.repeat(221),
    'a'.repeat(219) + '\n' + 'b',
    'a'.repeat(220) + '\n' + 'b',
    'a'.repeat(219) + '\n\n   \n   ' + 'b',
    Array.from({ length: 2000 }, (_, i) => (i % 4 === 0 ? '  ' : `row-${i} some content here`)).join('\n'),
  ];

  for (const tc of cases) {
    for (const maxLen of [5, 50, 200, 220]) {
      assert.equal(
        buildForwardPreviewSnippet(tc, maxLen),
        refBuildForwardPreviewSnippet(tc, maxLen),
        `mismatch for maxLen=${maxLen} textLen=${tc.length}`,
      );
    }
  }
});

test('buildForwardPreviewSnippet handles large 200KB text in bounded time', () => {
  const huge = '  alpha beta gamma delta  \n'.repeat(8000);
  const res = buildForwardPreviewSnippet(huge, 220);
  assert.equal(res, refBuildForwardPreviewSnippet(huge, 220));
  assert.equal(res.length, 221);
  assert.ok(res.endsWith('…'));
});

test('resolveForwardedMessageParts avoids Set allocation on empty media and preserves partitioning', () => {
  const noMedia = resolveForwardedMessageParts({
    text: 'c\n\nf',
    media: [],
    forwardedFrom: {
      botId: 'b1',
      botName: 'B1',
      messageId: 'm1',
      role: 'assistant',
      senderName: 'B1',
      text: ' f ',
      comment: ' c ',
      mediaIds: ['x1'],
      hasPayload: true,
    },
  });
  assert.equal(noMedia.isStructured, true);
  assert.equal(noMedia.forwardedText, 'f');
  assert.equal(noMedia.commentText, 'c');
  assert.deepEqual(noMedia.forwardedMedia, []);
  assert.deepEqual(noMedia.commentMedia, []);

  const allMedia = [
    { id: 'f1', kind: 'image', url: '/api/media/f1' },
    { id: 'c1', kind: 'file', url: '/api/media/c1' },
  ];
  const noIds = resolveForwardedMessageParts({
    text: 'c\n\nf',
    media: allMedia,
    forwardedFrom: {
      botId: 'b1',
      botName: 'B1',
      messageId: 'm2',
      role: 'assistant',
      senderName: 'B1',
      text: 'f',
      comment: 'c',
      mediaIds: [],
      hasPayload: true,
    },
  });
  assert.deepEqual(noIds.forwardedMedia, []);
  assert.equal(noIds.commentMedia, allMedia);

  const blankIds = resolveForwardedMessageParts({
    text: 'c\n\nf',
    media: allMedia,
    forwardedFrom: {
      botId: 'b1',
      botName: 'B1',
      messageId: 'm3',
      role: 'assistant',
      senderName: 'B1',
      text: 'f',
      comment: 'c',
      mediaIds: ['  ', ''],
      hasPayload: true,
    },
  });
  assert.deepEqual(blankIds.forwardedMedia, []);
  assert.equal(blankIds.commentMedia, allMedia);

  const mixed = resolveForwardedMessageParts({
    text: 'c\n\nf',
    media: allMedia,
    forwardedFrom: {
      botId: 'b1',
      botName: 'B1',
      messageId: 'm4',
      role: 'assistant',
      senderName: 'B1',
      text: 'f',
      comment: 'c',
      mediaIds: [' f1 '],
      hasPayload: true,
    },
  });
  assert.deepEqual(mixed.forwardedMedia, [allMedia[0]]);
  assert.deepEqual(mixed.commentMedia, [allMedia[1]]);
});

test('areMessagesEquivalent detects forwardedFrom changes', () => {
  const base = {
    id: 'm1',
    role: 'user',
    text: 'hello',
    createdAt: '2026-12-30T00:00:00Z',
  };
  const withFwd = {
    ...base,
    forwardedFrom: {
      botId: 'b1',
      botName: 'Bot 1',
      messageId: 'orig-1',
      role: 'assistant',
      senderName: 'Bot 1',
      text: 'orig text',
      comment: 'note',
      mediaIds: ['a1'],
      hasPayload: true,
    },
  };
  assert.equal(areMessagesEquivalent(base, withFwd), false);
  assert.equal(areMessagesEquivalent(withFwd, { ...withFwd, forwardedFrom: { ...withFwd.forwardedFrom, mediaIds: ['a1'] } }), true);
  assert.equal(areMessagesEquivalent(withFwd, { ...withFwd, forwardedFrom: { ...withFwd.forwardedFrom, comment: 'edited' } }), false);
  assert.equal(areMessagesEquivalent(withFwd, { ...withFwd, forwardedFrom: { ...withFwd.forwardedFrom, mediaIds: ['a2'] } }), false);
  assert.equal(areMessagesEquivalent(withFwd, { ...withFwd, forwardedFrom: { ...withFwd.forwardedFrom, hasPayload: false } }), false);
});

test('static perf contracts for MessageReplyUi, ForwardMessageModal, and SubBotCard', () => {
  const replySrc = readFileSync(new URL('../components/chat/MessageReplyUi.tsx', import.meta.url), 'utf8');
  assert.ok(replySrc.includes('buildForwardPreviewSnippet(source, 200)'));
  assert.ok(!replySrc.includes('.split(/\\r?\\n/)'));

  const modalSrc = readFileSync(new URL('../components/chat/ForwardMessageModal.tsx', import.meta.url), 'utf8');
  assert.ok(modalSrc.includes('indexedCandidates'));
  assert.ok(modalSrc.includes('useMemo(\n    () => (open && !merged && firstMsg ? buildForwardPreviewSnippet(firstMsg.text) : \'\')'));

  const subCardSrc = readFileSync(new URL('../components/chat/SubBotCard.tsx', import.meta.url), 'utf8');
  assert.ok(!subCardSrc.includes('effectiveMembers.filter('));
  assert.ok(!subCardSrc.includes('tasks.filter((tk) => tk.rippleId === rippleId)'));
});
