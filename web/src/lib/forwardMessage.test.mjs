import test from 'node:test';
import assert from 'node:assert/strict';
import {
  buildForwardPreviewSnippet,
  buildPendingForward,
  resolveForwardedMessageParts,
} from './forwardMessage.ts';
import { ChatDraftStore } from './chatDrafts.ts';
import { outboxItemToChatMessage } from './chatOutbox.ts';

test('buildForwardPreviewSnippet collapses whitespace and truncates', () => {
  assert.equal(buildForwardPreviewSnippet('  line 1 \n\n  line 2  '), 'line 1 line 2');
  const long = 'a'.repeat(250);
  const clipped = buildForwardPreviewSnippet(long, 20);
  assert.equal(clipped.length, 21);
  assert.ok(clipped.endsWith('…'));
});

test('buildPendingForward captures source bot metadata and clones media', () => {
  const media = [{ id: 'med_1', kind: 'file', url: '/api/media/med_1', name: 'spec.md' }];
  const pending = buildPendingForward('alpha', 'Alpha Bot', {
    id: 'msg_100',
    role: 'assistant',
    text: '  Deployment checklist  ',
    media,
    createdAt: '2026-12-29T10:00:00Z',
  });
  assert.equal(pending.sourceBotId, 'alpha');
  assert.equal(pending.sourceBotName, 'Alpha Bot');
  assert.equal(pending.messageId, 'msg_100');
  assert.equal(pending.role, 'assistant');
  assert.equal(pending.senderName, 'Alpha Bot');
  assert.equal(pending.text, 'Deployment checklist');
  assert.equal(pending.media?.length, 1);
  assert.notEqual(pending.media?.[0], media[0]);

  const userPending = buildPendingForward('alpha', 'Alpha Bot', {
    id: 'msg_101',
    role: 'user',
    text: 'User note',
    createdAt: '2026-12-29T10:01:00Z',
  });
  assert.equal(userPending.senderName, 'user');
});

test('resolveForwardedMessageParts splits v2 forwarded and comment payloads and handles v1 fallback', () => {
  const v2 = resolveForwardedMessageParts({
    text: 'Please review\n\nOriginal spec',
    media: [
      { id: 'med_fwd_img', kind: 'image', url: '/api/media/med_fwd_img', name: 'chart.png' },
      { id: 'med_fwd_doc', kind: 'file', url: '/api/media/med_fwd_doc', name: 'spec.pdf' },
      { id: 'med_comment_txt', kind: 'file', url: '/api/media/med_comment_txt', name: 'notes.txt' },
    ],
    forwardedFrom: {
      botId: 'alpha',
      botName: 'Alpha',
      messageId: 'msg_1',
      role: 'assistant',
      text: 'Original spec',
      comment: 'Please review',
      mediaIds: ['med_fwd_img', 'med_fwd_doc'],
      hasPayload: true,
    },
  });
  assert.equal(v2.isStructured, true);
  assert.equal(v2.forwardedText, 'Original spec');
  assert.equal(v2.commentText, 'Please review');
  assert.deepEqual(v2.forwardedMedia.map((m) => m.id), ['med_fwd_img', 'med_fwd_doc']);
  assert.deepEqual(v2.commentMedia.map((m) => m.id), ['med_comment_txt']);

  const v1 = resolveForwardedMessageParts({
    text: 'Legacy forwarded body',
    media: [{ id: 'med_legacy', kind: 'file', url: '/api/media/med_legacy', name: 'a.txt' }],
    forwardedFrom: {
      botId: 'alpha',
      botName: 'Alpha',
      messageId: 'msg_legacy',
      role: 'assistant',
    },
  });
  assert.equal(v1.isStructured, false);
  assert.equal(v1.forwardedText, '');
  assert.equal(v1.commentText, '');
  assert.equal(v1.forwardedMedia.length, 0);
  assert.equal(v1.commentMedia.length, 0);
});

test('ChatDraftStore tracks pendingForward per draft key and notifies subscribers', () => {
  const store = new ChatDraftStore({ storage: null, persistDelayMs: 0 });
  let hits = 0;
  const unsub = store.subscribe('bot:beta', () => {
    hits += 1;
  });
  assert.equal(store.getPendingForward('bot:beta'), null);
  const pending = buildPendingForward('alpha', 'Alpha', {
    id: 'msg_9',
    role: 'assistant',
    text: 'Hello from Alpha',
    createdAt: '2026-12-29T10:00:00Z',
  });
  store.setPendingForward('bot:beta', pending);
  assert.deepEqual(store.getPendingForward('bot:beta'), pending);
  assert.equal(hits, 1);

  store.clear('bot:beta');
  assert.equal(store.getPendingForward('bot:beta'), null);
  assert.equal(hits, 2);
  unsub();
});

test('outboxItemToChatMessage projects structured v2 forwarded message with merged media and retry payload', () => {
  const pending = buildPendingForward('alpha', 'Alpha', {
    id: 'msg_src',
    role: 'assistant',
    text: 'Spec body',
    media: [{ id: 'med_src_1', kind: 'file', url: '/api/media/med_src_1', name: 'spec.md' }],
    createdAt: '2026-12-29T10:00:00Z',
  });
  const msg = outboxItemToChatMessage({
    clientMsgId: 'cli_fwd_1',
    id: 'local_cli_fwd_1',
    botId: 'beta',
    text: 'Check section 2',
    mediaIds: ['med_comment_1'],
    attachments: [{ mediaId: 'med_comment_1', name: 'extra.txt', kind: 'file', url: '/api/media/med_comment_1' }],
    forward: pending,
    createdAt: '2026-12-29T10:05:00Z',
    sendStatus: 'failed',
    sendError: 'Network error',
  });
  assert.equal(msg.text, 'Check section 2\n\nSpec body');
  assert.equal(msg.forwardedFrom?.hasPayload, true);
  assert.equal(msg.forwardedFrom?.botId, 'alpha');
  assert.equal(msg.forwardedFrom?.text, 'Spec body');
  assert.equal(msg.forwardedFrom?.comment, 'Check section 2');
  assert.deepEqual(msg.forwardedFrom?.mediaIds, ['med_src_1']);
  assert.deepEqual(msg.media?.map((m) => m.id), ['med_src_1', 'med_comment_1']);
  assert.deepEqual(msg.localRetryPayload?.forward, pending);

  const parts = resolveForwardedMessageParts(msg);
  assert.equal(parts.isStructured, true);
  assert.equal(parts.forwardedText, 'Spec body');
  assert.equal(parts.commentText, 'Check section 2');
  assert.deepEqual(parts.forwardedMedia.map((m) => m.id), ['med_src_1']);
  assert.deepEqual(parts.commentMedia.map((m) => m.id), ['med_comment_1']);
});
