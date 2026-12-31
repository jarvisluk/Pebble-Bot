import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import {
  APIError,
  SEND_MESSAGE_TIMEOUT_MS,
  isAttachmentExpiredError,
  sendBotMessage,
} from './api.ts';
import { postRippleBoard, sendToTask } from './apiStage.ts';
import { areMessagesEquivalent, mergeCachedWithInMemory, prepareMessagesForCache } from './chatCache.ts';
import {
  ChatOutboxStore,
  buildOutboxAttachments,
  classifySendResponse,
  extractConfirmedClientMsgIds,
  extractConfirmedTaskClientMsgIds,
  getMessageContextMenuActions,
  isAuthoritativeQueueSnapshot,
  isForwardableChatMessage,
  isAcceptedOutboxStatus,
  isPendingOutboxMediaId,
  localOutboxMessageId,
  mergeOutboxIntoMessages,
  outboxAttachmentsToMedia,
  outboxItemToChatMessage,
  projectChatMessages,
  projectTaskOutboxItems,
  resolveUserSendStatusView,
} from './chatOutbox.ts';
import { computeUserMessageStatuses } from './chatTimeline.ts';
import {
  isSyntheticLocalMessage,
  mergeFetchedMessages,
  removeLocalPlaceholderByClientMsgId,
  upsertIncomingMessage,
} from './hubSync.ts';

function createMemoryStorage() {
  const map = new Map();
  return {
    getItem(key) {
      return map.has(key) ? map.get(key) : null;
    },
    setItem(key, value) {
      map.set(key, String(value));
    },
    removeItem(key) {
      map.delete(key);
    },
    dump() {
      return Object.fromEntries(map.entries());
    },
  };
}

function createMemoryBlobStore() {
  const map = new Map();
  return {
    map,
    async put(key, blob, name, mimeType) {
      map.set(key, { blob, name, mimeType: mimeType || blob.type || 'application/octet-stream' });
    },
    async get(key) {
      return map.get(key) || null;
    },
    async delete(key) {
      map.delete(key);
    },
    async deleteMany(keys) {
      for (const k of keys) map.delete(k);
    },
  };
}

test('ChatOutboxStore persists bot, task, and ripple items by scope and downgrades sending -> failed on reload', () => {
  const storage = createMemoryStorage();
  const blobStore = createMemoryBlobStore();
  const store1 = new ChatOutboxStore({ scope: 'hub:host-a', storage, blobStore });

  store1.upsertBotItem({
    clientMsgId: 'c1',
    id: localOutboxMessageId('c1'),
    botId: 'bot-1',
    text: 'hello bot',
    createdAt: '2026-12-26T10:00:00Z',
    sendStatus: 'sending',
  });
  store1.upsertBotItem({
    clientMsgId: 'c2',
    id: localOutboxMessageId('c2'),
    botId: 'bot-1',
    text: 'failed bot msg',
    createdAt: '2026-12-26T10:01:00Z',
    sendStatus: 'failed',
    sendError: 'network down',
  });
  store1.upsertTaskItem({
    clientMsgId: 'tc1',
    id: localOutboxMessageId('tc1'),
    taskId: 'task-9',
    botId: 'bot-1',
    text: 'follow up task',
    createdAt: '2026-12-26T10:02:00Z',
    sendStatus: 'sending',
  });
  store1.upsertRippleItem({
    id: 'rp1',
    rippleId: 'rip-7',
    body: 'steer ripple',
    createdAt: '2026-12-26T10:03:00Z',
    sendStatus: 'sending',
  });

  // Simulate full page reload with a brand new store instance reading the same storage
  const store2 = new ChatOutboxStore({ scope: 'hub:host-a', storage, blobStore });
  const reloadedBot = store2.getBotItems('bot-1');
  assert.equal(reloadedBot.length, 2);
  assert.equal(reloadedBot[0].clientMsgId, 'c1');
  assert.equal(reloadedBot[0].sendStatus, 'failed');
  assert.equal(reloadedBot[1].clientMsgId, 'c2');
  assert.equal(reloadedBot[1].sendStatus, 'failed');
  assert.equal(reloadedBot[1].sendError, 'network down');

  const reloadedTask = store2.getTaskItems('task-9');
  assert.equal(reloadedTask.length, 1);
  assert.equal(reloadedTask[0].sendStatus, 'failed');

  const reloadedRipple = store2.getRippleItems('rip-7');
  assert.equal(reloadedRipple.length, 1);
  assert.equal(reloadedRipple[0].sendStatus, 'failed');

  // Different cacheScope is isolated
  const otherScopeStore = new ChatOutboxStore({ scope: 'hub:host-b', storage, blobStore });
  assert.equal(otherScopeStore.getBotItems('bot-1').length, 0);
  assert.equal(otherScopeStore.getTaskItems('task-9').length, 0);
  assert.equal(otherScopeStore.getRippleItems('rip-7').length, 0);
});

test('outbox reconciliation clears confirmed clientMsgIds from messages, queuedItems, and task events and cleans blobs', async () => {
  const storage = createMemoryStorage();
  const blobStore = createMemoryBlobStore();
  const store = new ChatOutboxStore({ scope: 'hub:s1', storage, blobStore });

  const fileA = new Blob(['png-bytes'], { type: 'image/png' });
  const { attachments, filesByBlobKey } = buildOutboxAttachments('cid-att', ['m1'], [
    {
      id: 'tmp1',
      name: 'shot.png',
      kind: 'image',
      media: { id: 'm1', kind: 'image', url: '/api/media/m1', name: 'shot.png', mimeType: 'image/png', size: 9 },
      file: fileA,
    },
  ]);

  store.upsertBotItem(
    {
      clientMsgId: 'cid-att',
      id: localOutboxMessageId('cid-att'),
      botId: 'bot-1',
      text: 'check image',
      mediaIds: ['m1'],
      attachments,
      createdAt: '2026-12-26T10:00:00Z',
      sendStatus: 'failed',
      sendError: 'timeout',
    },
    filesByBlobKey,
  );
  store.upsertBotItem({
    clientMsgId: 'cid-queued',
    id: localOutboxMessageId('cid-queued'),
    botId: 'bot-1',
    text: 'queued one',
    createdAt: '2026-12-26T10:01:00Z',
    sendStatus: 'failed',
  });
  store.upsertBotItem({
    clientMsgId: 'cid-keep',
    id: localOutboxMessageId('cid-keep'),
    botId: 'bot-1',
    text: 'still failed',
    createdAt: '2026-12-26T10:02:00Z',
    sendStatus: 'failed',
  });

  assert.equal(blobStore.map.size, 1);

  const serverMessages = [
    {
      id: 'srv-101',
      botId: 'bot-1',
      role: 'user',
      text: 'check image',
      clientMsgId: 'cid-att',
      createdAt: '2026-12-26T10:00:01Z',
    },
  ];
  const queuedItems = [
    { id: 12, text: 'queued one', mode: 'queue', priority: 0, clientMsgId: 'cid-queued' },
  ];

  const confirmed = extractConfirmedClientMsgIds(serverMessages, queuedItems);
  assert.equal(confirmed.has('cid-att'), true);
  assert.equal(confirmed.has('cid-queued'), true);
  assert.equal(confirmed.has('cid-keep'), false);

  const removed = store.reconcileBotItems('bot-1', confirmed);
  assert.equal(removed, true);
  assert.equal(blobStore.map.size, 0);
  assert.deepEqual(
    store.getBotItems('bot-1').map((i) => i.clientMsgId),
    ['cid-keep'],
  );

  // Merge outbox into fetched server messages preserves unconfirmed failed item and excludes confirmed one
  const merged = mergeOutboxIntoMessages(serverMessages, store.getBotItems('bot-1'));
  assert.deepEqual(
    merged.map((m) => m.id),
    ['srv-101', 'local_cid-keep'],
  );
  assert.equal(merged[1].sendStatus, 'failed');

  // Task reconciliation via task_event + queuedItems
  store.upsertTaskItem({
    clientMsgId: 'tk-1',
    id: localOutboxMessageId('tk-1'),
    taskId: 't-1',
    botId: 'bot-1',
    text: 'task msg 1',
    createdAt: '2026-12-26T10:05:00Z',
    sendStatus: 'failed',
  });
  store.upsertTaskItem({
    clientMsgId: 'tk-2',
    id: localOutboxMessageId('tk-2'),
    taskId: 't-1',
    botId: 'bot-1',
    text: 'task msg 2',
    createdAt: '2026-12-26T10:06:00Z',
    sendStatus: 'failed',
  });
  const taskConfirmed = extractConfirmedTaskClientMsgIds(
    [{ seq: 5, taskId: 't-1', botId: 'bot-1', eventType: 'message', payload: { role: 'user', text: 'task msg 1', clientMsgId: 'tk-1' }, createdAt: '2026-12-26T10:05:01Z' }],
    [],
  );
  store.reconcileTaskItems('t-1', taskConfirmed);
  assert.deepEqual(
    store.getTaskItems('t-1').map((i) => i.clientMsgId),
    ['tk-2'],
  );
});

test('upsertIncomingMessage and mergeFetchedMessages deduplicate and replace local_<clientMsgId> in-place', () => {
  const localMsg = outboxItemToChatMessage({
    clientMsgId: 'abc-1',
    id: localOutboxMessageId('abc-1'),
    botId: 'bot-1',
    text: 'hi there',
    createdAt: '2026-12-26T10:00:00Z',
    sendStatus: 'sending',
  });
  const earlier = { id: 'm0', botId: 'bot-1', role: 'assistant', text: 'welcome', createdAt: '2026-12-26T09:59:00Z' };
  const later = { id: 'm2', botId: 'bot-1', role: 'assistant', text: 'next', createdAt: '2026-12-26T10:01:00Z' };

  // Local synthetic messages are excluded from durable chatHistoryCache
  assert.equal(isSyntheticLocalMessage(localMsg), true);
  assert.deepEqual(
    prepareMessagesForCache([earlier, localMsg]).map((m) => m.id),
    ['m0'],
  );

  // Sending/failed/queued/pending outbox user messages are skipped by computeUserMessageStatuses
  assert.equal(computeUserMessageStatuses([localMsg, later]).has(localMsg.id), false);

  // areMessagesEquivalent detects sendStatus / sendError transitions
  const failedCopy = { ...localMsg, sendStatus: 'failed', sendError: 'timeout' };
  assert.equal(areMessagesEquivalent(localMsg, failedCopy), false);

  // SSE incoming message replaces local placeholder in-place
  const serverMsg = {
    id: 'srv-1',
    botId: 'bot-1',
    role: 'user',
    text: 'hi there',
    clientMsgId: 'abc-1',
    sessionId: 'sess-1',
    turn: 2,
    createdAt: '2026-12-26T10:00:01Z',
  };
  const upserted = upsertIncomingMessage([earlier, localMsg, later], serverMsg);
  assert.equal(upserted.replacedPlaceholder, true);
  assert.equal(upserted.changed, true);
  assert.deepEqual(
    upserted.list.map((m) => m.id),
    ['m0', 'srv-1', 'm2'],
  );
  assert.equal(upserted.list[1].sendStatus, undefined);

  // Duplicate SSE arrival with same id is a no-op
  const dup = upsertIncomingMessage(upserted.list, serverMsg);
  assert.equal(dup.changed, false);

  // mergeFetchedMessages drops local_<clientMsgId> when fetched already has matching clientMsgId,
  // while keeping another unconfirmed local failed message intact
  const stillFailed = outboxItemToChatMessage({
    clientMsgId: 'abc-2',
    id: localOutboxMessageId('abc-2'),
    botId: 'bot-1',
    text: 'unsent',
    createdAt: '2026-12-26T10:02:00Z',
    sendStatus: 'failed',
  });
  const merged = mergeFetchedMessages(
    [earlier, serverMsg],
    [earlier, localMsg, stillFailed],
    new Set(['m0', localMsg.id, stillFailed.id]),
  );
  assert.deepEqual(
    merged.map((m) => m.id),
    ['m0', 'srv-1', stillFailed.id],
  );

  // removeLocalPlaceholderByClientMsgId removes queued placeholder cleanly
  const afterQueued = removeLocalPlaceholderByClientMsgId([earlier, localMsg], 'abc-1');
  assert.deepEqual(
    afterQueued.map((m) => m.id),
    ['m0'],
  );
});

test('sendBotMessage, sendToTask, and postRippleBoard enforce timeout (default 20s) and transmit clientMsgId', async () => {
  assert.equal(SEND_MESSAGE_TIMEOUT_MS, 20_000);

  const origFetch = globalThis.fetch;
  try {
    // 1. Timeout rejection turns into APIError(408, 'send_timeout')
    globalThis.fetch = (_url, init) =>
      new Promise((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => {
          reject(init.signal.reason || new DOMException('Aborted', 'AbortError'));
        });
      });

    await assert.rejects(
      () => sendBotMessage('bot-1', { message: 'hello', clientMsgId: 'cid-timeout' }, { timeoutMs: 25 }),
      (err) => err instanceof APIError && err.status === 408 && err.code === 'send_timeout',
    );
    await assert.rejects(
      () => sendToTask('task-1', 'hello task', undefined, undefined, { clientMsgId: 'cid-t-timeout', timeoutMs: 25 }),
      (err) => err instanceof APIError && err.status === 408 && err.code === 'send_timeout',
    );
    await assert.rejects(
      () => postRippleBoard('rip-1', { body: 'hello ripple' }, { timeoutMs: 25 }),
      (err) => err instanceof APIError && err.status === 408 && err.code === 'send_timeout',
    );

    // 2. Successful 202 response transmits clientMsgId and parses receipt fields
    let capturedBody = null;
    globalThis.fetch = async (_url, init) => {
      capturedBody = JSON.parse(String(init?.body || '{}'));
      return new Response(
        JSON.stringify({ async: true, accepted: true, messageId: 'm-202', appliedMode: 'started', deduplicated: false }),
        { status: 202, headers: { 'Content-Type': 'application/json' } },
      );
    };
    const res = await sendBotMessage('bot-1', { message: 'hi', clientMsgId: 'cid-ok', mode: 'steer' });
    assert.equal(capturedBody.clientMsgId, 'cid-ok');
    assert.equal(capturedBody.async, true);
    assert.equal(capturedBody.mode, 'steer');
    assert.equal(res.messageId, 'm-202');
    assert.equal(res.appliedMode, 'started');

    // 3. HTTP 410 attachment_expired parses missingMediaIds and matches isAttachmentExpiredError
    globalThis.fetch = async () =>
      new Response(
        JSON.stringify({ error: 'attachment expired', code: 'attachment_expired', missingMediaIds: ['m2'] }),
        { status: 410, headers: { 'Content-Type': 'application/json' } },
      );
    await assert.rejects(
      () => sendBotMessage('bot-1', { message: 'retry', mediaIds: ['m1', 'm2'], clientMsgId: 'cid-410' }),
      (err) => isAttachmentExpiredError(err) && err.status === 410 && JSON.stringify(err.missingMediaIds) === '["m2"]',
    );
  } finally {
    globalThis.fetch = origFetch;
  }
});

test('sendWithAttachmentRetry retries with original mediaIds first, then re-uploads only missingMediaIds on 410 and resends with same clientMsgId', async () => {
  const storage = createMemoryStorage();
  const blobStore = createMemoryBlobStore();
  const store = new ChatOutboxStore({ scope: 'hub:r1', storage, blobStore });

  const blob1 = new Blob(['img-1'], { type: 'image/png' });
  const blob2 = new Blob(['doc-2'], { type: 'text/plain' });
  const { attachments, filesByBlobKey } = buildOutboxAttachments('cid-retry-att', ['m1', 'm2'], [
    {
      id: 'p1',
      name: 'a.png',
      kind: 'image',
      media: { id: 'm1', kind: 'image', url: '/api/media/m1', name: 'a.png', mimeType: 'image/png', size: 5 },
      file: blob1,
    },
    {
      id: 'p2',
      name: 'b.txt',
      kind: 'file',
      media: { id: 'm2', kind: 'file', url: '/api/media/m2', name: 'b.txt', mimeType: 'text/plain', size: 5 },
      file: blob2,
    },
  ]);

  store.upsertBotItem(
    {
      clientMsgId: 'cid-retry-att',
      id: localOutboxMessageId('cid-retry-att'),
      botId: 'bot-1',
      text: 'with files',
      mediaIds: ['m1', 'm2'],
      attachments,
      createdAt: '2026-12-26T10:10:00Z',
      sendStatus: 'failed',
    },
    filesByBlobKey,
  );

  // Reload into a new store sharing the persisted blobStore (simulates reload before retry)
  const reloaded = new ChatOutboxStore({ scope: 'hub:r1', storage, blobStore });
  const item = reloaded.getBotItem('bot-1', 'cid-retry-att');
  assert.ok(item);

  const sendCalls = [];
  const uploadedFiles = [];
  let updatedSnapshot = null;

  const result = await reloaded.sendWithAttachmentRetry({
    botId: 'bot-1',
    mediaIds: item.mediaIds,
    attachments: item.attachments,
    send: async (mediaIds) => {
      sendCalls.push([...(mediaIds || [])]);
      if (sendCalls.length === 1) {
        throw new APIError('attachment expired', 410, 'attachment_expired', undefined, undefined, {
          missingMediaIds: ['m2'],
        });
      }
      return { accepted: true, messageId: 'srv-after-reupload', appliedMode: 'started' };
    },
    upload: async (_botId, file) => {
      uploadedFiles.push(file.name);
      return {
        media: {
          id: 'm2_new',
          kind: 'file',
          url: '/api/media/m2_new',
          name: file.name,
          mimeType: file.type,
          size: file.size,
        },
      };
    },
    onAttachmentsUpdated: (newMediaIds, newAttachments) => {
      updatedSnapshot = { newMediaIds, newAttachments };
      reloaded.updateBotItem('bot-1', 'cid-retry-att', {
        mediaIds: newMediaIds,
        attachments: newAttachments,
      });
    },
  });

  assert.equal(result.messageId, 'srv-after-reupload');
  assert.deepEqual(sendCalls, [
    ['m1', 'm2'],
    ['m1', 'm2_new'],
  ]);
  assert.deepEqual(uploadedFiles, ['b.txt']);
  assert.deepEqual(updatedSnapshot.newMediaIds, ['m1', 'm2_new']);
  assert.equal(updatedSnapshot.newAttachments[1].url, '/api/media/m2_new');
  // Local blob key stays intact until final confirmation removes the item
  assert.ok(updatedSnapshot.newAttachments[1].localBlobKey);
});

test('MessageRow and MessageContextMenu expose failed/sending states, block Reply on failed, and meet native UI contracts', () => {
  // 1. Context menu action resolution
  assert.deepEqual(
    getMessageContextMenuActions({ sendStatus: 'failed', text: 'oops' }, 'oops'),
    ['retry', 'copy', 'delete_failed'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ sendStatus: 'failed', text: '' }, ''),
    ['retry', 'delete_failed'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ sendStatus: 'sending', text: 'in flight' }, 'in'),
    ['copy'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ sendStatus: 'sending', text: '' }, ''),
    [],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ text: 'normal' }, ''),
    ['reply', 'copy'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ text: 'normal' }, 'norm'),
    ['quote', 'reply', 'copy'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ role: 'assistant', text: 'normal' }, '', { canForward: true }),
    ['reply', 'forward', 'copy'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ role: 'assistant', text: 'subtask summary' }, '', { canForward: true, canViewSubsession: true }),
    ['reply', 'forward', 'copy', 'view_subsession'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ role: 'user', text: 'normal user' }, '', { canForward: true, canViewSubsession: true }),
    ['reply', 'forward', 'copy'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ role: 'user', text: '', media: [{ id: 'm1', url: '/api/media/m1' }] }, '', { canForward: true }),
    ['reply', 'forward'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ role: 'system', text: 'reset' }, '', { canForward: true }),
    ['reply', 'copy'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ role: 'user', sendStatus: 'failed', text: 'oops' }, '', { canForward: true }),
    ['retry', 'copy', 'delete_failed'],
  );
  // Criterion 4: accepted_queued NEVER exposes normal message actions (reply / quote / forward)
  assert.deepEqual(
    getMessageContextMenuActions({ role: 'user', sendStatus: 'accepted_queued', text: 'queued msg' }, 'queued', { canForward: true }),
    ['copy'],
  );
  assert.deepEqual(
    getMessageContextMenuActions({ role: 'user', sendStatus: 'accepted_queued', text: '' }, '', { canForward: true }),
    [],
  );
  assert.equal(isForwardableChatMessage({ role: 'user', text: 'hi' }), true);
  assert.equal(isForwardableChatMessage({ role: 'assistant', text: '', media: [{ id: 'm1', url: '/api/media/m1' }] }), true);
  assert.equal(isForwardableChatMessage({ role: 'system', text: 'sys' }), false);
  assert.equal(isForwardableChatMessage({ role: 'user', sendStatus: 'sending', text: 'hi' }), false);
  assert.equal(isForwardableChatMessage({ role: 'user', sendStatus: 'accepted_queued', text: 'queued' }), false);

  // 2. MessageRow send-state view model
  assert.deepEqual(resolveUserSendStatusView({ sendStatus: 'sending' }), {
    kind: 'sending',
    showRetryButton: false,
    showHoverReply: false,
    statusLabelKey: 'msgSending',
  });
  assert.deepEqual(resolveUserSendStatusView({ sendStatus: 'failed' }), {
    kind: 'failed',
    showRetryButton: true,
    showHoverReply: false,
    statusLabelKey: 'msgSendFailedTapRetry',
  });
  assert.deepEqual(resolveUserSendStatusView({ sendStatus: 'accepted_queued' }), {
    kind: 'queued',
    showRetryButton: false,
    showHoverReply: false,
    statusLabelKey: 'queueItemQueued',
  });
  assert.deepEqual(resolveUserSendStatusView({ sendStatus: 'accepted_queued', appliedMode: 'queued_front' }), {
    kind: 'queued',
    showRetryButton: false,
    showHoverReply: false,
    statusLabelKey: 'msgStatusQueuedFront',
  });
  assert.deepEqual(resolveUserSendStatusView({}), {
    kind: 'sent',
    showRetryButton: false,
    showHoverReply: true,
    statusLabelKey: null,
  });

  // 3. Component & CSS wiring contracts
  const rowSrc = readFileSync(new URL('../components/chat/MessageRow.tsx', import.meta.url), 'utf8');
  assert.ok(rowSrc.includes('msg-failed-retry-btn'), 'MessageRow must render left red retry icon button');
  assert.ok(rowSrc.includes("aria-label={t('msgRetrySend')}"), 'Retry button must have aria-label msgRetrySend');
  assert.ok(rowSrc.includes("t('msgSending')"), 'MessageRow must render msgSending in msg-steer-status');
  assert.ok(rowSrc.includes("t('msgSendFailedTapRetry')"), 'MessageRow must render msgSendFailedTapRetry in msg-steer-status');
  assert.ok(!rowSrc.includes('msg-task-footer'), 'MessageRow must not render legacy msg-task-footer bar');
  assert.ok(rowSrc.includes('foot-subtask-cue'), 'MessageRow must render subtle foot-subtask-cue branch icon');
  assert.ok(rowSrc.includes('foot-tail'), 'MessageRow must bind subtask cue inline with trailing metadata token');

  const menuSrc = readFileSync(new URL('../components/chat/MessageContextMenu.tsx', import.meta.url), 'utf8');
  assert.ok(menuSrc.includes("t('msgRetrySend')"), 'MessageContextMenu must offer msgRetrySend');
  assert.ok(menuSrc.includes("t('msgDeleteFailed')"), 'MessageContextMenu must offer msgDeleteFailed');
  assert.ok(menuSrc.includes("t('msgViewSubsession')"), 'MessageContextMenu must offer msgViewSubsession');
  assert.ok(menuSrc.includes('msg-ctx-sep'), 'MessageContextMenu must separate view_subsession with a divider');
  assert.ok(menuSrc.includes('getMessageContextMenuActions'), 'MessageContextMenu must use getMessageContextMenuActions');

  const chatCss = readFileSync(new URL('../styles/features/chat.css', import.meta.url), 'utf8');
  assert.ok(chatCss.includes('.msg-failed-retry-btn') && chatCss.includes('var(--danger)'), 'Retry button must use --danger token');
  assert.ok(chatCss.includes('.msg-failed-retry-btn:focus-visible'), 'Retry button must style :focus-visible');
  assert.ok(chatCss.includes('min-width: 44px; min-height: 44px'), 'Touch target must be >= 44x44px');

  // 4. Main chat failure no longer injects duplicate from: 'error' system cards
  const actionsSrc = readFileSync(new URL('../hooks/useHubActions.ts', import.meta.url), 'utf8');
  assert.equal(actionsSrc.includes("pushLocal('error'"), false, 'Send failures must not push duplicate from: error cards');

  // 5. StageRipplePane never overwrites draft on failure
  const rippleSrc = readFileSync(new URL('../components/stage/StageRipplePane.tsx', import.meta.url), 'utf8');
  assert.ok(rippleSrc.includes('ripple-outbox-list'), 'StageRipplePane must render outbox retry/discard list');
  assert.ok(rippleSrc.includes("t('msgRetrySend')") && rippleSrc.includes("t('msgDeleteFailed')"), 'StageRipplePane must offer retry and delete actions');
});

test('legacy backend without clientMsgId deduplicates SSE-before-HTTP, HTTP-before-SSE, fetch, cache, and task outbox without swallowing real failures', () => {
  const storage = createMemoryStorage();
  const blobStore = createMemoryBlobStore();
  const store = new ChatOutboxStore({ scope: 'hub:legacy', storage, blobStore });

  // 1. SSE arrives BEFORE HTTP response on legacy backend (server message has NO clientMsgId)
  const sendingItem = {
    clientMsgId: 'cmsg_voice_1',
    id: localOutboxMessageId('cmsg_voice_1'),
    botId: 'bot-1',
    text: 'why does voice recognition start on release',
    createdAt: '2026-12-27T10:00:00.000Z',
    sendStatus: 'sending',
  };
  store.upsertBotItem(sendingItem);
  const localSending = outboxItemToChatMessage(sendingItem);
  const legacySseMsg = {
    id: 'srv_legacy_1',
    botId: 'bot-1',
    role: 'user',
    text: 'why does voice recognition start on release',
    createdAt: '2026-12-27T10:00:01.000Z',
    // clientMsgId intentionally omitted (legacy v0.3.102 backend)
  };

  const matchedStoreCid = store.reconcileIncomingBotMessage('bot-1', legacySseMsg);
  assert.equal(matchedStoreCid, 'cmsg_voice_1');
  assert.equal(store.getBotItems('bot-1').length, 0);

  const sseUpsert = upsertIncomingMessage([localSending], legacySseMsg);
  assert.equal(sseUpsert.replacedPlaceholder, true);
  assert.equal(sseUpsert.matchedClientMsgId, 'cmsg_voice_1');
  assert.equal(sseUpsert.list.length, 1);
  assert.equal(sseUpsert.list[0].id, 'srv_legacy_1');
  assert.equal(sseUpsert.list[0].sendStatus, undefined);

  // 2. HTTP arrives BEFORE SSE (local upgraded to srv_legacy_2, then SSE without clientMsgId arrives)
  const upgradedLocal = {
    id: 'srv_legacy_2',
    botId: 'bot-1',
    role: 'user',
    text: 'http first',
    clientMsgId: 'cmsg_http_first',
    createdAt: '2026-12-27T10:01:00.000Z',
  };
  const laterSse = {
    id: 'srv_legacy_2',
    botId: 'bot-1',
    role: 'user',
    text: 'http first',
    sessionId: 'sess_9',
    turn: 4,
    createdAt: '2026-12-27T10:01:00.500Z',
  };
  const mergedSse = upsertIncomingMessage([upgradedLocal], laterSse);
  assert.equal(mergedSse.list.length, 1);
  assert.equal(mergedSse.list[0].id, 'srv_legacy_2');
  assert.equal(mergedSse.list[0].sessionId, 'sess_9');
  assert.equal(mergedSse.list[0].turn, 4);

  // 3. History fetch + cache hydration + mergeOutboxIntoMessages drop legacy-matched sending placeholder
  const fetchedMerged = mergeFetchedMessages([legacySseMsg], [localSending], new Set([localSending.id]));
  assert.deepEqual(fetchedMerged.map((m) => m.id), ['srv_legacy_1']);

  const cacheMerged = mergeCachedWithInMemory([legacySseMsg], [localSending]);
  assert.deepEqual(cacheMerged.messages.map((m) => m.id), ['srv_legacy_1']);

  const outboxMerged = mergeOutboxIntoMessages([localSending, legacySseMsg], []);
  assert.deepEqual(outboxMerged.map((m) => m.id), ['srv_legacy_1']);

  // 4. Orphaned failed placeholder (already removed from outbox) is dropped on reconcile
  const orphanedFailed = outboxItemToChatMessage({
    clientMsgId: 'cmsg_orphan',
    id: localOutboxMessageId('cmsg_orphan'),
    botId: 'bot-1',
    text: 'deleted failed msg',
    createdAt: '2026-12-27T10:02:00.000Z',
    sendStatus: 'failed',
    sendError: 'Network error',
  });
  const afterOrphan = mergeOutboxIntoMessages([legacySseMsg, orphanedFailed], []);
  assert.deepEqual(afterOrphan.map((m) => m.id), ['srv_legacy_1']);

  // 5. Real failure MUST NOT be falsely swallowed:
  // 5a. Pre-existing earlier identical message already in history before a second send failed
  const oldServerMsg = {
    id: 'srv_old_1',
    botId: 'bot-1',
    role: 'user',
    text: 'ping',
    createdAt: '2026-12-27T10:00:00.000Z',
  };
  const secondFailedEntry = {
    clientMsgId: 'cmsg_ping_2',
    id: localOutboxMessageId('cmsg_ping_2'),
    botId: 'bot-1',
    text: 'ping',
    createdAt: '2026-12-27T10:00:10.000Z',
    sendStatus: 'failed',
    sendError: 'Offline',
  };
  const secondFailedMsg = outboxItemToChatMessage(secondFailedEntry);
  const keepFailedFetch = mergeFetchedMessages(
    [oldServerMsg],
    [oldServerMsg, secondFailedMsg],
    new Set([oldServerMsg.id, secondFailedMsg.id]),
  );
  assert.deepEqual(keepFailedFetch.map((m) => m.id), ['srv_old_1', 'local_cmsg_ping_2']);
  const keepFailedOutbox = mergeOutboxIntoMessages([oldServerMsg, secondFailedMsg], [secondFailedEntry]);
  assert.deepEqual(keepFailedOutbox.map((m) => m.id), ['srv_old_1', 'local_cmsg_ping_2']);
  assert.equal(keepFailedOutbox[1].sendStatus, 'failed');

  // 5b. Server message with a DIFFERENT non-empty clientMsgId must NOT swallow failed message
  const otherClientIdServer = {
    id: 'srv_other_cid',
    botId: 'bot-1',
    role: 'user',
    text: 'ping',
    clientMsgId: 'cmsg_ping_1',
    createdAt: '2026-12-27T10:00:10.500Z',
  };
  const noCrossMatch = upsertIncomingMessage([secondFailedMsg], otherClientIdServer);
  assert.equal(noCrossMatch.replacedPlaceholder, false);
  assert.equal(noCrossMatch.list.length, 2);

  // 5c. Different attachments must NOT match
  const failedWithAtt = outboxItemToChatMessage({
    clientMsgId: 'cmsg_att_fail',
    id: localOutboxMessageId('cmsg_att_fail'),
    botId: 'bot-1',
    text: 'look',
    attachments: [{ mediaId: 'm1', name: 'a.png', kind: 'image' }],
    createdAt: '2026-12-27T10:05:00.000Z',
    sendStatus: 'failed',
    sendError: 'Timeout',
  });
  const serverNoAtt = {
    id: 'srv_no_att',
    botId: 'bot-1',
    role: 'user',
    text: 'look',
    createdAt: '2026-12-27T10:05:01.000Z',
  };
  const noAttMatch = upsertIncomingMessage([failedWithAtt], serverNoAtt);
  assert.equal(noAttMatch.replacedPlaceholder, false);
  assert.equal(noAttMatch.list.length, 2);

  // 6. Legacy task event without clientMsgId reconciles matching sending task outbox item
  const taskItem = {
    clientMsgId: 'tc_legacy_1',
    id: localOutboxMessageId('tc_legacy_1'),
    taskId: 'task-1',
    botId: 'bot-1',
    text: 'continue work',
    createdAt: '2026-12-27T10:10:00.000Z',
    sendStatus: 'sending',
  };
  const legacyTaskConfirmed = extractConfirmedTaskClientMsgIds(
    [{ seq: 9, taskId: 'task-1', botId: 'bot-1', eventType: 'message', payload: { role: 'user', text: 'continue work' }, createdAt: '2026-12-27T10:10:02.000Z' }],
    [],
    [taskItem],
  );
  assert.equal(legacyTaskConfirmed.has('tc_legacy_1'), true);

  // 7. Regression guard: useHubActions catch handler must not resurrect outbox items already confirmed or accepted
  const actionsSrc = readFileSync(new URL('../hooks/useHubActions.ts', import.meta.url), 'utf8');
  assert.ok(
    actionsSrc.includes('chatOutboxStore.getBotItem(botId, clientMsgId)') &&
      actionsSrc.includes('isAcceptedOutboxStatus'),
    'useHubActions catch must check outbox and accepted monotonic state before resurrecting failed bubble'
  );
});

test('pending-upload images send optimistically with in-flight handoff, retry on failure, and expose sending visual contracts', async () => {
  const storage = createMemoryStorage();
  const blobStore = createMemoryBlobStore();
  const store = new ChatOutboxStore({ scope: 'hub:pending', storage, blobStore });

  const img1 = new Blob(['png-1'], { type: 'image/png' });
  const img2 = new Blob(['png-2'], { type: 'image/png' });
  let resolveInFlight;
  const inFlightPromise = new Promise((resolve) => {
    resolveInFlight = resolve;
  });

  const built = buildOutboxAttachments('cid-img-opt', [], [
    {
      id: 'att-1',
      name: 'first.png',
      kind: 'image',
      uploading: true,
      file: img1,
      uploadPromise: inFlightPromise,
    },
    {
      id: 'att-2',
      name: 'second.png',
      kind: 'image',
      uploading: true,
      file: img2,
    },
  ]);

  assert.equal(built.attachments.length, 2);
  assert.equal(built.mediaIds.length, 2);
  assert.equal(isPendingOutboxMediaId(built.mediaIds[0]), true);
  assert.equal(isPendingOutboxMediaId(built.mediaIds[1]), true);
  assert.equal(built.inFlightUploads.size, 1);

  const item = store.upsertBotItem(
    {
      clientMsgId: 'cid-img-opt',
      id: localOutboxMessageId('cid-img-opt'),
      botId: 'bot-1',
      text: '',
      mediaIds: built.mediaIds,
      attachments: built.attachments,
      createdAt: '2026-12-27T11:00:00.000Z',
      sendStatus: 'sending',
    },
    built.filesByBlobKey,
    built.inFlightUploads,
  );

  // First attempt: in-flight upload 1 succeeds, upload 2 fails -> partial progress preserved, send not called
  resolveInFlight({
    media: { id: 'm_srv_1', kind: 'image', url: '/api/media/m_srv_1', name: 'first.png', mimeType: 'image/png', size: 5 },
  });
  let sendCalls = [];
  let uploadCalls = [];
  let latestItem = item;

  await assert.rejects(
    () =>
      store.sendWithAttachmentRetry({
        botId: 'bot-1',
        mediaIds: latestItem.mediaIds,
        attachments: latestItem.attachments,
        send: async (mediaIds) => {
          sendCalls.push([...(mediaIds || [])]);
          return { accepted: true, messageId: 'm-ok' };
        },
        upload: async (_botId, file) => {
          uploadCalls.push(file.name);
          throw new Error('upload network blip');
        },
        onAttachmentsUpdated: (newMediaIds, newAttachments) => {
          latestItem = store.updateBotItem('bot-1', 'cid-img-opt', { mediaIds: newMediaIds, attachments: newAttachments }) || latestItem;
        },
      }),
    /upload network blip/,
  );

  assert.deepEqual(sendCalls, []);
  assert.deepEqual(uploadCalls, ['second.png']);
  assert.equal(latestItem.mediaIds[0], 'm_srv_1');
  assert.equal(isPendingOutboxMediaId(latestItem.mediaIds[1]), true);

  // Retry: only second.png uploads, then send receives both server mediaIds
  uploadCalls = [];
  const resp = await store.sendWithAttachmentRetry({
    botId: 'bot-1',
    mediaIds: latestItem.mediaIds,
    attachments: latestItem.attachments,
    send: async (mediaIds) => {
      sendCalls.push([...(mediaIds || [])]);
      return { accepted: true, messageId: 'm-ok' };
    },
    upload: async (_botId, file) => {
      uploadCalls.push(file.name);
      return {
        media: { id: 'm_srv_2', kind: 'image', url: '/api/media/m_srv_2', name: file.name, mimeType: 'image/png', size: 5 },
      };
    },
    onAttachmentsUpdated: (newMediaIds, newAttachments) => {
      latestItem = store.updateBotItem('bot-1', 'cid-img-opt', { mediaIds: newMediaIds, attachments: newAttachments }) || latestItem;
    },
  });

  assert.equal(resp.messageId, 'm-ok');
  assert.deepEqual(uploadCalls, ['second.png']);
  assert.deepEqual(sendCalls, [['m_srv_1', 'm_srv_2']]);

  // preferServerUrl never returns blob: URLs when upgrading confirmed messages
  const serverMedia = outboxAttachmentsToMedia(latestItem.attachments, {
    preferServerUrl: true,
    resolvePreviewUrl: () => 'blob:mock-local-url',
  });
  assert.deepEqual(
    serverMedia.map((m) => m.url),
    ['/api/media/m_srv_1', '/api/media/m_srv_2'],
  );
  const localMedia = outboxAttachmentsToMedia(latestItem.attachments, {
    resolvePreviewUrl: () => 'blob:mock-local-url',
  });
  assert.deepEqual(
    localMedia.map((m) => m.url),
    ['blob:mock-local-url', 'blob:mock-local-url'],
  );

  // Visual sending contracts for image thumbnails & inline spinner
  const chatCss = readFileSync(new URL('../styles/features/chat.css', import.meta.url), 'utf8');
  assert.ok(chatCss.includes('.msg.me.is-sending .user-img-thumbs'), 'chat.css must dim user image thumbs while sending');
  assert.ok(chatCss.includes('.msg-sending-spin'), 'chat.css must style inline sending spinner');
  const tasksCss = readFileSync(new URL('../styles/features/tasks.css', import.meta.url), 'utf8');
  assert.ok(tasksCss.includes('.subchat-turn.me.is-sending .user-img-thumbs'), 'tasks.css must dim sub-bot image thumbs while sending');
  const rowSrc = readFileSync(new URL('../components/chat/MessageRow.tsx', import.meta.url), 'utf8');
  assert.ok(rowSrc.includes('msg-sending-spin'), 'MessageRow must render inline sending spinner');
  const taskRowSrc = readFileSync(new URL('../components/stage/StageTaskStreamRow.tsx', import.meta.url), 'utf8');
  assert.ok(taskRowSrc.includes('msg-sending-spin'), 'StageTaskStreamRow must render inline sending spinner');
});

test('monotonic outbox state machine & pure view projection guarantee zero-bubble disappearance across queued/dequeued/durable', () => {
  const storage = createMemoryStorage();
  const blobStore = createMemoryBlobStore();
  const store = new ChatOutboxStore({ scope: 'hub:monotonic', storage, blobStore });

  // 1. Unified classifySendResponse predicate
  assert.deepEqual(classifySendResponse({ accepted: true, appliedMode: 'queued', queueItemId: 42 }), {
    isQueued: true,
    isInstantCommand: false,
    queueItemId: 42,
    serverMsgId: '',
  });
  assert.deepEqual(classifySendResponse({ accepted: true, appliedMode: 'queued_front', queueItemId: 43 }), {
    isQueued: true,
    isInstantCommand: false,
    queueItemId: 43,
    serverMsgId: '',
  });
  assert.deepEqual(classifySendResponse({ accepted: true, queueItemId: 7 }), {
    isQueued: true,
    isInstantCommand: false,
    queueItemId: 7,
    serverMsgId: '',
  });
  assert.deepEqual(classifySendResponse({ accepted: false }), {
    isQueued: false,
    isInstantCommand: true,
    queueItemId: 0,
    serverMsgId: '',
  });
  assert.deepEqual(classifySendResponse({ accepted: true, appliedMode: 'started', messageId: 'm_srv_1' }), {
    isQueued: false,
    isInstantCommand: false,
    queueItemId: 0,
    serverMsgId: 'm_srv_1',
  });

  // 2. Queued flow: sending -> accepted_queued(42) -> QueuedTray -> dequeued gap -> durable retired
  store.upsertBotItem({
    clientMsgId: 'cid-q1',
    id: localOutboxMessageId('cid-q1'),
    botId: 'bot-1',
    text: 'follow up while busy',
    createdAt: '2026-12-27T11:00:00.000Z',
    sendStatus: 'sending',
  });

  // Before HTTP 202: visible in message list
  let projected = projectChatMessages([], [], store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 1);
  assert.equal(projected[0].sendStatus, 'sending');

  // HTTP 202 queued(queueItemId=42), bot_status NOT arrived yet -> STILL visible in message list as queued!
  store.markBotItemAcceptedQueued('bot-1', 'cid-q1', 42, 'queued_front');
  assert.equal(isAcceptedOutboxStatus(store.getBotItem('bot-1', 'cid-q1')?.sendStatus), true);
  projected = projectChatMessages([], [], store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 1);
  assert.equal(projected[0].sendStatus, 'accepted_queued');
  assert.equal(projected[0].appliedMode, 'queued_front');
  assert.equal(projected[0].steered, undefined);
  assert.deepEqual(resolveUserSendStatusView(projected[0]), {
    kind: 'queued',
    showRetryButton: false,
    showHoverReply: false,
    statusLabelKey: 'msgStatusQueuedFront',
  });

  // bot_status arrives with queuedItems containing id=42 -> QueuedTray renders it, message list hides duplicate
  const serverQueue = [{ id: 42, clientMsgId: 'cid-q1', text: 'follow up while busy', mode: 'queue', kind: 'user' }];
  projected = projectChatMessages([], serverQueue, store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 0);
  // Outbox item MUST still exist in memory!
  assert.ok(store.getBotItem('bot-1', 'cid-q1'));

  // Item is dequeued from bot_status BEFORE durable message arrives -> seamlessly falls back into message list!
  projected = projectChatMessages([], [], store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 1);
  assert.equal(projected[0].clientMsgId, 'cid-q1');

  // Monotonic guard: late error cannot regress accepted_queued back to failed
  const regressed = store.updateBotItem('bot-1', 'cid-q1', { sendStatus: 'failed', sendError: 'stale timeout' });
  assert.equal(regressed?.sendStatus, 'accepted_queued');

  // Cold reload must NOT persist accepted_queued as failed retry item
  const reloaded = new ChatOutboxStore({ scope: 'hub:monotonic', storage, blobStore });
  assert.equal(reloaded.getBotItems('bot-1').length, 0);

  // Durable message arrives -> retires outbox entry and only durable message is projected
  const durableMsg = {
    id: 'm_q1_durable',
    botId: 'bot-1',
    role: 'user',
    text: 'follow up while busy',
    clientMsgId: 'cid-q1',
    createdAt: '2026-12-27T11:00:05.000Z',
  };
  store.reconcileBotDurableMessages('bot-1', [durableMsg], { serverSupportsClientMsgIDEcho: true });
  assert.equal(store.getBotItems('bot-1').length, 0);
  projected = projectChatMessages([durableMsg], [], store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 1);
  assert.equal(projected[0].id, 'm_q1_durable');

  // 3. Direct/steered flow: sending -> accepted_durable_pending(m_srv_2) -> retired by serverMsgId even without clientMsgId echo
  store.upsertBotItem({
    clientMsgId: 'cid-d2',
    id: localOutboxMessageId('cid-d2'),
    botId: 'bot-1',
    text: 'direct msg',
    createdAt: '2026-12-27T11:01:00.000Z',
    sendStatus: 'sending',
  });
  store.markBotItemAcceptedDurablePending('bot-1', 'cid-d2', 'm_srv_2');
  const pendingIds = store.getAcceptedPendingIds('bot-1');
  assert.equal(pendingIds.serverMsgIds.has('m_srv_2'), true);
  assert.equal(pendingIds.clientMsgIds.has('cid-d2'), true);
  projected = projectChatMessages([], [], store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 1);
  assert.equal(projected[0].id, 'm_srv_2');

  const durableById = {
    id: 'm_srv_2',
    botId: 'bot-1',
    role: 'user',
    text: 'direct msg',
    createdAt: '2026-12-27T11:01:01.000Z',
  };
  store.reconcileBotDurableMessages('bot-1', [durableById], { serverSupportsClientMsgIDEcho: true });
  assert.equal(store.getBotItems('bot-1').length, 0);

  // 4. User cancels queued item -> removeBotItemByQueueId retires accepted_queued entry
  store.upsertBotItem({
    clientMsgId: 'cid-cancel',
    id: localOutboxMessageId('cid-cancel'),
    botId: 'bot-1',
    text: 'cancel me',
    createdAt: '2026-12-27T11:02:00.000Z',
    sendStatus: 'sending',
  });
  store.markBotItemAcceptedQueued('bot-1', 'cid-cancel', 99);
  assert.equal(store.removeBotItemByQueueId('bot-1', 99), true);
  assert.equal(store.getBotItems('bot-1').length, 0);

  // 5. Sub-bot Task Outbox: queued -> tray -> dequeued fallback -> durable event retirement
  store.upsertTaskItem({
    clientMsgId: 'tc-1',
    id: localOutboxMessageId('tc-1'),
    taskId: 'task-1',
    botId: 'bot-1',
    text: 'subbot follow-up',
    createdAt: '2026-12-27T11:03:00.000Z',
    sendStatus: 'sending',
  });
  store.markTaskItemAcceptedQueued('task-1', 'tc-1', 77);
  // While in task queuedItems, hidden from stream list
  assert.equal(
    projectTaskOutboxItems([], [{ id: 77, clientMsgId: 'tc-1', text: 'subbot follow-up', mode: 'queue', kind: 'user' }], store.getTaskItems('task-1')).length,
    0,
  );
  // Once dequeued before durable event arrives, immediately falls back into stream list!
  assert.equal(projectTaskOutboxItems([], [], store.getTaskItems('task-1')).length, 1);
  // Durable task message event arrives -> retires
  const durableEv = {
    seq: 12,
    taskId: 'task-1',
    botId: 'bot-1',
    eventType: 'message',
    payload: { role: 'user', text: 'subbot follow-up', clientMsgId: 'tc-1' },
    createdAt: '2026-12-27T11:03:05.000Z',
  };
  store.reconcileTaskDurableEvents('task-1', [durableEv], { serverSupportsClientMsgIDEcho: true });
  assert.equal(store.getTaskItems('task-1').length, 0);

  // QueuedTray 0ms reveal contract check
  const traySrc = readFileSync(new URL('../components/chat/QueuedTray.tsx', import.meta.url), 'utf8');
  assert.ok(traySrc.includes('const QUEUE_REVEAL_DELAY_MS = 0;'), 'QueuedTray must use 0ms reveal delay for user queued items');
});

test('Item 6 addendum: local delete, cross-device delete via seenInServerQueue, queue edit writeback, promote handoff, and context menu exclusion', () => {
  const storage = createMemoryStorage();
  const blobStore = createMemoryBlobStore();
  const store = new ChatOutboxStore({ scope: 'hub:item6-addendum', storage, blobStore });

  // 1. Authoritative queue snapshot check (non-authoritative legacy count-only payloads must not retire items)
  assert.equal(isAuthoritativeQueueSnapshot([], 0), true);
  assert.equal(isAuthoritativeQueueSnapshot(undefined, 0), true);
  assert.equal(isAuthoritativeQueueSnapshot(undefined, undefined), true);
  assert.equal(isAuthoritativeQueueSnapshot([], 2), false);
  assert.equal(isAuthoritativeQueueSnapshot(undefined, 2), false);
  assert.equal(isAuthoritativeQueueSnapshot([{ id: 1, text: 'a', mode: 'queue', priority: 0 }], 1), true);

  // 2. Cross-device delete via seenInServerQueue (Bot):
  //    sending -> accepted_queued (not yet seen in serverQueue -> stays visible in stream)
  //    -> observed in serverQueue (seenInServerQueue=true -> hidden from stream, rendered in QueuedTray)
  //    -> removed from subsequent authoritative serverQueue without durable message -> retired immediately, ZERO ghost bubble!
  store.upsertBotItem({
    clientMsgId: 'cid-xdel',
    id: localOutboxMessageId('cid-xdel'),
    botId: 'bot-1',
    text: 'original text',
    mode: 'steer',
    createdAt: '2026-12-29T12:00:00.000Z',
    sendStatus: 'sending',
  });
  store.markBotItemAcceptedQueued('bot-1', 'cid-xdel', 101, 'queued');
  assert.equal(store.getBotItem('bot-1', 'cid-xdel')?.seenInServerQueue, undefined);

  // Before bot_status observes item, empty serverQueuedItems must NOT retire it
  assert.equal(store.reconcileBotServerQueue('bot-1', [], { queuedCount: 0 }), false);
  assert.ok(store.getBotItem('bot-1', 'cid-xdel'));
  let projected = projectChatMessages([], [], store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 1);
  assert.equal(projected[0].sendStatus, 'accepted_queued');
  assert.equal(projected[0].steered, undefined);
  assert.equal(resolveUserSendStatusView(projected[0]).kind, 'queued');

  // bot_status arrives with item 101 -> marks seenInServerQueue=true
  const q101 = [{ id: 101, clientMsgId: 'cid-xdel', text: 'original text', mode: 'queue', kind: 'user', priority: 20 }];
  assert.equal(store.reconcileBotServerQueue('bot-1', q101, { queuedCount: 1 }), true);
  assert.equal(store.getBotItem('bot-1', 'cid-xdel')?.seenInServerQueue, true);
  projected = projectChatMessages([], q101, store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 0);

  // Defense-in-depth: even before reconcileBotServerQueue runs, projectChatMessages refuses to project
  // a seenInServerQueue=true accepted_queued item as a ghost bubble once absent from serverQueuedItems
  projected = projectChatMessages([], [], store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 0);

  // Non-authoritative count-only snapshot does NOT retire seenInServerQueue item
  assert.equal(store.reconcileBotServerQueue('bot-1', undefined, { queuedCount: 1 }), false);
  assert.ok(store.getBotItem('bot-1', 'cid-xdel'));

  // Authoritative empty snapshot (cross-device delete) immediately retires outbox item
  assert.equal(store.reconcileBotServerQueue('bot-1', [], { queuedCount: 0 }), true);
  assert.equal(store.getBotItem('bot-1', 'cid-xdel'), undefined);
  projected = projectChatMessages([], [], store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 0);

  // 3. Queue edit writeback (Bot): local edit updates outbox text by clientMsgId or queueItemId so stale text never flashes back
  store.upsertBotItem({
    clientMsgId: 'cid-edit',
    id: localOutboxMessageId('cid-edit'),
    botId: 'bot-1',
    text: 'draft v1',
    createdAt: '2026-12-29T12:01:00.000Z',
    sendStatus: 'sending',
  });
  store.markBotItemAcceptedQueued('bot-1', 'cid-edit', 102, 'queued');
  // Writeback by clientMsgId
  store.updateBotItemByQueueId('bot-1', 102, { text: 'draft v2' }, 'cid-edit');
  assert.equal(store.getBotItem('bot-1', 'cid-edit')?.text, 'draft v2');
  // Writeback by queueItemId fallback (no clientMsgId passed)
  store.updateBotItemByQueueId('bot-1', 102, { text: 'draft v3', appliedMode: 'queued_front' });
  assert.equal(store.getBotItem('bot-1', 'cid-edit')?.text, 'draft v3');
  assert.equal(store.getBotItem('bot-1', 'cid-edit')?.appliedMode, 'queued_front');
  // Cross-device server queue edit syncs updated text too
  store.reconcileBotServerQueue(
    'bot-1',
    [{ id: 102, clientMsgId: 'cid-edit', text: 'draft v4 remote', mode: 'queued_front', kind: 'user', priority: 10 }],
    { queuedCount: 1 },
  );
  assert.equal(store.getBotItem('bot-1', 'cid-edit')?.text, 'draft v4 remote');
  // Local promote transitions to accepted_durable_pending with updated text and survives queue removal until durable arrives
  store.markBotItemAcceptedDurablePendingByQueueId('bot-1', 102, 'srv_promoted_102', 'cid-edit');
  assert.equal(store.getBotItem('bot-1', 'cid-edit')?.sendStatus, 'accepted_durable_pending');
  assert.equal(store.reconcileBotServerQueue('bot-1', [], { queuedCount: 0 }), false);
  projected = projectChatMessages([], [], store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true });
  assert.equal(projected.length, 1);
  assert.equal(projected[0].id, 'srv_promoted_102');
  assert.equal(projected[0].text, 'draft v4 remote');
  // Compute user statuses skips accepted_durable_pending and accepted_queued
  assert.equal(computeUserMessageStatuses(projected, { botBusy: true }).size, 0);
  // Durable message arrives -> retires
  store.reconcileBotDurableMessages('bot-1', [{ id: 'srv_promoted_102', botId: 'bot-1', role: 'user', text: 'draft v4 remote', clientMsgId: 'cid-edit', createdAt: '2026-12-29T12:01:05.000Z' }], { serverSupportsClientMsgIDEcho: true });
  assert.equal(store.getBotItems('bot-1').length, 0);

  // 4. Local delete (Bot): removes outbox entry immediately even if seenInServerQueue was not yet true
  store.upsertBotItem({
    clientMsgId: 'cid-ldel',
    id: localOutboxMessageId('cid-ldel'),
    botId: 'bot-1',
    text: 'delete me locally',
    createdAt: '2026-12-29T12:02:00.000Z',
    sendStatus: 'sending',
  });
  store.markBotItemAcceptedQueued('bot-1', 'cid-ldel', 103, 'queued');
  assert.equal(store.removeBotItemByQueueId('bot-1', 103, 'cid-ldel'), true);
  assert.equal(store.getBotItems('bot-1').length, 0);
  assert.equal(projectChatMessages([], [], store.getBotItems('bot-1'), { serverSupportsClientMsgIDEcho: true }).length, 0);

  // 5. Sub-bot Task Outbox: cross-device delete via seenInServerQueue + edit writeback + local delete
  store.upsertTaskItem({
    clientMsgId: 'tc-xdel',
    id: localOutboxMessageId('tc-xdel'),
    taskId: 'task-9',
    botId: 'bot-1',
    text: 'task original',
    createdAt: '2026-12-29T12:03:00.000Z',
    sendStatus: 'sending',
  });
  store.markTaskItemAcceptedQueued('task-9', 'tc-xdel', 201, 'queued');
  // Edit writeback on task outbox
  store.updateTaskItemByQueueId('task-9', 201, { text: 'task edited' }, 'tc-xdel');
  assert.equal(store.getTaskItem('task-9', 'tc-xdel')?.text, 'task edited');
  // Observe in task server queue -> seenInServerQueue=true
  const tq201 = [{ id: 201, clientMsgId: 'tc-xdel', text: 'task edited', mode: 'queue', kind: 'user', priority: 20 }];
  assert.equal(store.reconcileTaskServerQueue('task-9', tq201, { queuedCount: 1 }), true);
  assert.equal(store.getTaskItem('task-9', 'tc-xdel')?.seenInServerQueue, true);
  // Defense-in-depth projection check before reconcile removes it
  assert.equal(projectTaskOutboxItems([], [], store.getTaskItems('task-9')).length, 0);
  // Cross-device delete retires task outbox item immediately
  assert.equal(store.reconcileTaskServerQueue('task-9', [], { queuedCount: 0 }), true);
  assert.equal(store.getTaskItems('task-9').length, 0);

  // Local delete on task outbox
  store.upsertTaskItem({
    clientMsgId: 'tc-ldel',
    id: localOutboxMessageId('tc-ldel'),
    taskId: 'task-9',
    botId: 'bot-1',
    text: 'task local delete',
    createdAt: '2026-12-29T12:04:00.000Z',
    sendStatus: 'sending',
  });
  store.markTaskItemAcceptedQueued('task-9', 'tc-ldel', 202, 'queued');
  assert.equal(store.removeTaskItemByQueueId('task-9', 202, 'tc-ldel'), true);
  assert.equal(store.getTaskItems('task-9').length, 0);

  // 6. Wiring contracts across QueuedTray, ChatView, StageTaskPane, useHubEvents, useHubData
  const traySrc = readFileSync(new URL('../components/chat/QueuedTray.tsx', import.meta.url), 'utf8');
  assert.ok(traySrc.includes('isQueuedItemInHandoff'), 'QueuedTray must check isQueuedItemInHandoff');
  assert.ok(traySrc.includes('if (isHandoff) return null;'), 'QueuedTray must hide actions immediately during dequeue/promote/delete handoff');
  const chatViewSrc = readFileSync(new URL('../components/ChatView.tsx', import.meta.url), 'utf8');
  assert.ok(chatViewSrc.includes('chatOutboxStore.updateBotItemByQueueId'), 'ChatView must write edited queue text back to outbox');
  assert.ok(chatViewSrc.includes('chatOutboxStore.reconcileBotServerQueue'), 'ChatView must sync server queue for seenInServerQueue');
  const taskPaneSrc = readFileSync(new URL('../components/stage/StageTaskPane.tsx', import.meta.url), 'utf8');
  assert.ok(taskPaneSrc.includes('chatOutboxStore.updateTaskItemByQueueId'), 'StageTaskPane must write edited queue text back to task outbox');
  assert.ok(taskPaneSrc.includes('chatOutboxStore.reconcileTaskServerQueue'), 'StageTaskPane must sync task server queue for seenInServerQueue');
  const eventsSrc = readFileSync(new URL('../hooks/useHubEvents.ts', import.meta.url), 'utf8');
  assert.ok(eventsSrc.includes('chatOutboxStore.reconcileBotServerQueue'), 'useHubEvents bot_status must reconcile server queue');
  assert.ok(eventsSrc.includes('chatOutboxStore.reconcileTaskServerQueue'), 'useHubEvents task events must reconcile task server queue');
});
