import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  buildForwardPreviewSnippet,
  buildMergedPendingForward,
  buildPendingForward,
  formatSelectedMessagesForCopy,
  resolveForwardedMessageParts,
  toggleMultiSelectRange,
} from './forwardMessage.ts';
import { ChatDraftStore } from './chatDrafts.ts';
import {
  getMessageContextMenuActions,
  isForwardableChatMessage,
  outboxItemToChatMessage,
} from './chatOutbox.ts';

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

test('buildMergedPendingForward, outboxItemToChatMessage, and resolveForwardedMessageParts handle merged forwards with per-item media', () => {
  const pending = buildMergedPendingForward(
    'alpha',
    'Alpha',
    [
      {
        id: 'm1',
        role: 'user',
        text: 'First question',
        media: [{ id: 'med_1', kind: 'image', url: '/api/media/med_1', name: 'img.png' }],
        createdAt: '2026-12-30T10:00:00Z',
      },
      {
        id: 'm2',
        role: 'assistant',
        text: 'Detailed answer',
        createdAt: '2026-12-30T10:01:00Z',
      },
    ],
    'You',
    '[Attachment]',
  );
  assert.equal(pending.merged, true);
  assert.deepEqual(pending.messageIds, ['m1', 'm2']);
  assert.equal(pending.items?.length, 2);
  assert.equal(pending.media?.length, 1);

  const projected = outboxItemToChatMessage({
    clientMsgId: 'cli_merged_1',
    id: 'local_cli_merged_1',
    botId: 'beta',
    text: 'Please review these two',
    mediaIds: ['med_comment'],
    attachments: [{ mediaId: 'med_comment', name: 'note.txt', kind: 'file', url: '/api/media/med_comment' }],
    forward: pending,
    createdAt: '2026-12-30T10:05:00Z',
    sendStatus: 'sending',
  });
  assert.equal(projected.forwardedFrom?.merged, true);
  assert.equal(projected.forwardedFrom?.items?.length, 2);
  assert.equal(projected.media?.length, 2);

  const parts = resolveForwardedMessageParts(projected);
  assert.equal(parts.isStructured, true);
  assert.equal(parts.isMerged, true);
  assert.equal(parts.mergedItems.length, 2);
  assert.deepEqual(parts.mergedItems[0].media.map((m) => m.id), ['med_1']);
  assert.deepEqual(parts.mergedItems[1].media.map((m) => m.id), []);
  assert.deepEqual(parts.forwardedMedia.map((m) => m.id), ['med_1']);
  assert.deepEqual(parts.commentMedia.map((m) => m.id), ['med_comment']);
  assert.equal(parts.commentText, 'Please review these two');

  // Merged-forward cards MUST NOT be forwardable or selectable (no nested re-forwarding)
  const settledMerged = { ...projected, sendStatus: undefined };
  assert.equal(isForwardableChatMessage(settledMerged), false);
  const ctxActions = getMessageContextMenuActions(settledMerged, '', { canForward: true, canSelect: true });
  assert.equal(ctxActions.includes('forward'), false);
  assert.equal(ctxActions.includes('select'), false);
});

test('formatSelectedMessagesForCopy formats chronological speaker-labeled transcript', () => {
  const text = formatSelectedMessagesForCopy(
    [
      { role: 'user', text: 'Single line question' },
      { role: 'assistant', text: 'Line 1\nLine 2' },
      { role: 'user', text: '', media: [{ id: 'm1', url: '/api/media/m1', name: 'report.pdf' }] },
    ],
    'Alpha',
    'You',
    '[Attachment]',
  );
  assert.equal(text, 'You: Single line question\n\nAlpha:\nLine 1\nLine 2\n\nYou: [report.pdf]');
});

test('toggleMultiSelectRange supports toggle, Shift+Click range select, and maxCount cap', () => {
  const ids = ['m1', 'm2', 'm3', 'm4', 'm5'];
  let sel = new Set(['m2']);
  const r1 = toggleMultiSelectRange(ids, sel, 'm4', 'm2', true, 50);
  assert.deepEqual([...r1.next].sort(), ['m2', 'm3', 'm4']);
  assert.equal(r1.anchorId, 'm4');
  assert.equal(r1.hitLimit, false);

  const r2 = toggleMultiSelectRange(ids, r1.next, 'm3', r1.anchorId, false, 50);
  assert.deepEqual([...r2.next].sort(), ['m2', 'm4']);

  const r3 = toggleMultiSelectRange(ids, new Set(['m1', 'm2']), 'm5', 'm2', true, 3);
  assert.equal(r3.next.size, 3);
  assert.equal(r3.hitLimit, true);
});

test('multi-select handles user messages with clientMsgId, bot replies, full toggle/deselect lifecycle, and rejects local placeholders', () => {
  const userWithCid = {
    id: 'msg_user_1',
    clientMsgId: 'cmsg_user_1',
    role: 'user',
    text: 'Can you check the release notes?',
    createdAt: '2026-12-31T08:00:00Z',
  };
  const botReply = {
    id: 'msg_bot_1',
    role: 'assistant',
    text: 'Sure, here is the summary.',
    createdAt: '2026-12-31T08:00:05Z',
  };
  const userMediaOnly = {
    id: 'msg_user_2',
    clientMsgId: 'cmsg_user_2',
    role: 'user',
    text: '',
    media: [{ id: 'med_u2', kind: 'image', url: '/api/media/med_u2', name: 'shot.png' }],
    createdAt: '2026-12-31T08:00:10Z',
  };
  const localPlaceholder = {
    id: 'local_cmsg_pending',
    clientMsgId: 'cmsg_pending',
    role: 'user',
    text: 'Still in flight',
    sendStatus: 'accepted_durable_pending',
    createdAt: '2026-12-31T08:00:15Z',
  };
  const failedUser = {
    id: 'local_cmsg_fail',
    role: 'user',
    text: 'Failed message',
    sendStatus: 'failed',
    createdAt: '2026-12-31T08:00:20Z',
  };

  assert.equal(isForwardableChatMessage(userWithCid), true);
  assert.equal(isForwardableChatMessage(botReply), true);
  assert.equal(isForwardableChatMessage(userMediaOnly), true);
  assert.equal(isForwardableChatMessage(localPlaceholder), false);
  assert.equal(isForwardableChatMessage(failedUser), false);

  const ordered = [userWithCid, botReply, userMediaOnly, localPlaceholder, failedUser];
  const selectableIds = ordered.filter((m) => isForwardableChatMessage(m)).map((m) => m.id);
  assert.deepEqual(selectableIds, ['msg_user_1', 'msg_bot_1', 'msg_user_2']);

  // Enter multi-select from user's own message, add bot reply, then toggle user message off and back on.
  let selected = new Set([userWithCid.id]);
  let anchor = userWithCid.id;

  const afterBot = toggleMultiSelectRange(selectableIds, selected, botReply.id, anchor, false);
  selected = afterBot.next;
  anchor = afterBot.anchorId;
  assert.equal(selected.has(userWithCid.id), true);
  assert.equal(selected.has(botReply.id), true);

  const afterUserDeselect = toggleMultiSelectRange(selectableIds, selected, userWithCid.id, anchor, false);
  selected = afterUserDeselect.next;
  anchor = afterUserDeselect.anchorId;
  assert.equal(selected.has(userWithCid.id), false);
  assert.equal(selected.has(botReply.id), true);

  const afterRange = toggleMultiSelectRange(selectableIds, selected, userMediaOnly.id, userWithCid.id, true);
  selected = afterRange.next;
  assert.deepEqual([...selected].sort(), ['msg_bot_1', 'msg_user_1', 'msg_user_2']);

  const chronological = ordered.filter((m) => selected.has(m.id) && isForwardableChatMessage(m));
  assert.deepEqual(chronological.map((m) => m.id), ['msg_user_1', 'msg_bot_1', 'msg_user_2']);
  assert.equal(
    formatSelectedMessagesForCopy(chronological, 'Alpha', 'You', '[Attachment]'),
    'You: Can you check the release notes?\n\nAlpha: Sure, here is the summary.\n\nYou: [shot.png]',
  );
});

test('Web multi-select UI wiring matches m.id (not clientMsgId), provides full-row hit target and unified layout/highlight', () => {
  const rowSrc = readFileSync(new URL('../components/chat/MessageRow.tsx', import.meta.url), 'utf8');
  const listSrc = readFileSync(new URL('../components/chat/ChatMessageList.tsx', import.meta.url), 'utf8');
  const chatCss = readFileSync(new URL('../styles/features/chat.css', import.meta.url), 'utf8');

  assert.ok(rowSrc.includes('{wrapSelectable(userRow)}'), 'User message row must be wrapped by wrapSelectable');
  assert.ok(rowSrc.includes('{wrapSelectable(botRow)}'), 'Assistant message row must be wrapped by wrapSelectable');
  assert.ok(rowSrc.includes('data-testid={`chat.select.row.${m.id}`}'), 'Full-row shell must expose chat.select.row.<id>');
  assert.ok(rowSrc.includes('data-selected={isSelected ? \'true\' : \'false\'}'), 'Full-row shell must reflect selected state');
  assert.ok(rowSrc.includes('role="checkbox"'), 'Checkbox indicator button must expose role=checkbox');
  assert.ok(
    listSrc.includes('isSelected={Boolean(multiSelectMode && selectedMessageIds?.has(m.id))}'),
    'ChatMessageList must match selection against m.id rather than item.key/clientMsgId',
  );
  assert.ok(
    chatCss.includes('.msg-select-shell { display: flex; align-items: flex-start; gap: 10px; width: auto;'),
    'msg-select-shell must use width: auto with negative margin bleed so user bubbles stay right-aligned',
  );
  assert.ok(chatCss.includes('.msg-select-shell.is-selected { background: var(--sel); }'), 'Selected row must highlight with --sel');
  assert.ok(
    chatCss.includes('.msg-select-content { flex: 1 1 auto; min-width: 0; pointer-events: none; user-select: none;'),
    'Inner content must pass pointer events through to the full-row hit target without triggering text selection',
  );
  assert.ok(chatCss.includes('.msg-select-shell { min-height: 44px;'), 'Touch devices must enforce >= 44px full-row hit height');
});
