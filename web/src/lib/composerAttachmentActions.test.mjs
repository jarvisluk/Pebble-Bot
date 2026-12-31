import assert from 'node:assert/strict';
import test from 'node:test';
import { ChatDraftStore, botDraftKey } from './chatDrafts.ts';
import {
  ATT_LONG_PRESS_MS,
  COMPOSER_ATT_DRAG_MIME,
  clearActiveComposerAttachmentDrag,
  copyAttachmentImage,
  createAttachmentLongPressTracker,
  cutAttachmentImage,
  getActiveComposerAttachmentDrag,
  isComposerAttachmentDrag,
  normalizeImageMime,
  populateComposerImageDragTransfer,
  resolveComposerAttachmentKeyAction,
  setActiveComposerAttachmentDrag,
  transferComposerImageToBotDraft,
} from './composerAttachmentActions.ts';

function makeFakeClipboard(opts = {}) {
  const writes = [];
  class FakeClipboardItem {
    constructor(items) {
      this.items = items;
      this.types = Object.keys(items);
    }
  }
  if (typeof opts.supports === 'function') {
    FakeClipboardItem.supports = opts.supports;
  }
  const clipboard = {
    async write(list) {
      const first = list[0];
      const types = first?.types || [];
      if (opts.rejectMimes && types.some((m) => opts.rejectMimes.includes(m))) {
        throw new Error(`Unsupported MIME: ${types.join(',')}`);
      }
      if (opts.alwaysFail) {
        throw new Error('clipboard_write_denied');
      }
      writes.push({ types, items: first?.items });
    },
  };
  return { clipboard, FakeClipboardItem, writes };
}

test('normalizeImageMime normalizes image types and infers from filename', () => {
  assert.equal(normalizeImageMime('image/jpg; charset=binary'), 'image/jpeg');
  assert.equal(normalizeImageMime('image/webp'), 'image/webp');
  assert.equal(normalizeImageMime('', 'photo.JPEG'), 'image/jpeg');
  assert.equal(normalizeImageMime('application/octet-stream', 'pic.webp'), 'image/webp');
  assert.equal(normalizeImageMime('', 'unknown'), 'image/png');
});

test('copyAttachmentImage writes PNG directly without re-encoding', async () => {
  const { clipboard, FakeClipboardItem, writes } = makeFakeClipboard();
  const pngFile = new File([new Uint8Array([137, 80, 78, 71])], 'shot.png', { type: 'image/png' });
  let convertCalls = 0;

  const res = await copyAttachmentImage(
    { name: 'shot.png', file: pngFile, mimeType: 'image/png' },
    {
      clipboard,
      ClipboardItemCtor: FakeClipboardItem,
      convertToPng: async (b) => {
        convertCalls += 1;
        return b;
      },
    },
  );

  assert.deepEqual(res, { mimeWritten: 'image/png', convertedToPng: false });
  assert.equal(convertCalls, 0);
  assert.equal(writes.length, 1);
  assert.deepEqual(writes[0].types, ['image/png']);
  assert.equal(writes[0].items['image/png'], pngFile);
});

test('copyAttachmentImage falls back to lossless PNG when browser rejects JPEG/WebP MIME', async () => {
  const { clipboard, FakeClipboardItem, writes } = makeFakeClipboard({
    rejectMimes: ['image/jpeg', 'image/webp'],
  });
  const jpegFile = new File([new Uint8Array([255, 216, 255])], 'photo.jpg', { type: 'image/jpeg' });
  const fakePng = new Blob([new Uint8Array([137, 80, 78, 71])], { type: 'image/png' });
  let convertedInput = null;

  const res = await copyAttachmentImage(
    { name: 'photo.jpg', file: jpegFile, mimeType: 'image/jpeg' },
    {
      clipboard,
      ClipboardItemCtor: FakeClipboardItem,
      convertToPng: async (blob) => {
        convertedInput = blob;
        return fakePng;
      },
    },
  );

  assert.deepEqual(res, { mimeWritten: 'image/png', convertedToPng: true });
  assert.equal(convertedInput, jpegFile);
  assert.equal(writes.length, 1);
  assert.deepEqual(writes[0].types, ['image/png']);
  assert.equal(writes[0].items['image/png'], fakePng);
});

test('copyAttachmentImage uses ClipboardItem.supports to convert unsupported WebP directly to PNG', async () => {
  const { clipboard, FakeClipboardItem, writes } = makeFakeClipboard({
    supports: (mime) => mime === 'image/png',
  });
  const webpFile = new File([new Uint8Array([82, 73, 70, 70])], 'banner.webp', { type: 'image/webp' });
  const fakePng = new Blob([new Uint8Array([137, 80, 78, 71])], { type: 'image/png' });

  const res = await copyAttachmentImage(
    { name: 'banner.webp', file: webpFile, mimeType: 'image/webp' },
    {
      clipboard,
      ClipboardItemCtor: FakeClipboardItem,
      convertToPng: async () => fakePng,
    },
  );

  assert.deepEqual(res, { mimeWritten: 'image/png', convertedToPng: true });
  assert.equal(writes.length, 1);
  assert.deepEqual(writes[0].types, ['image/png']);
  assert.equal(writes[0].items['image/png'], fakePng);
});

test('copyAttachmentImage fetches original image from media.url when local file is absent', async () => {
  const { clipboard, FakeClipboardItem, writes } = makeFakeClipboard();
  const remotePng = new Blob([new Uint8Array([1, 2, 3])], { type: 'image/png' });
  const fetched = [];

  const res = await copyAttachmentImage(
    {
      name: 'remote.png',
      media: { id: 'm1', url: '/api/media/m1', kind: 'image', mimeType: 'image/png' },
    },
    {
      clipboard,
      ClipboardItemCtor: FakeClipboardItem,
      fetchFn: async (url, init) => {
        fetched.push({ url, credentials: init?.credentials });
        return { ok: true, status: 200, blob: async () => remotePng };
      },
    },
  );

  assert.deepEqual(res, { mimeWritten: 'image/png', convertedToPng: false });
  assert.deepEqual(fetched, [{ url: '/api/media/m1', credentials: 'same-origin' }]);
  assert.equal(writes[0].items['image/png'], remotePng);
});

test('cutAttachmentImage removes attachment only after clipboard write succeeds', async () => {
  const { clipboard, FakeClipboardItem } = makeFakeClipboard();
  const pngFile = new File([new Uint8Array([1, 2])], 'cut.png', { type: 'image/png' });
  const removed = [];

  await cutAttachmentImage(
    { id: 'att-1', name: 'cut.png', file: pngFile, mimeType: 'image/png' },
    (id) => removed.push(id),
    { clipboard, ClipboardItemCtor: FakeClipboardItem },
  );

  assert.deepEqual(removed, ['att-1']);
});

test('cutAttachmentImage keeps attachment intact when clipboard write fails', async () => {
  const { clipboard, FakeClipboardItem } = makeFakeClipboard({ alwaysFail: true });
  const pngFile = new File([new Uint8Array([1, 2])], 'keep.png', { type: 'image/png' });
  const removed = [];

  await assert.rejects(
    () =>
      cutAttachmentImage(
        { id: 'att-2', name: 'keep.png', file: pngFile, mimeType: 'image/png' },
        (id) => removed.push(id),
        { clipboard, ClipboardItemCtor: FakeClipboardItem },
      ),
    /clipboard_write_denied/,
  );

  assert.deepEqual(removed, []);
});

test('cutAttachmentImage keeps attachment intact when clipboard API is unsupported', async () => {
  const pngFile = new File([new Uint8Array([1, 2])], 'keep.png', { type: 'image/png' });
  const removed = [];

  await assert.rejects(
    () =>
      cutAttachmentImage(
        { id: 'att-3', name: 'keep.png', file: pngFile, mimeType: 'image/png' },
        (id) => removed.push(id),
        { clipboard: null, ClipboardItemCtor: undefined },
      ),
    /clipboard_unsupported/,
  );

  assert.deepEqual(removed, []);
});

test('resolveComposerAttachmentKeyAction routes Cmd/Ctrl+C and Cmd/Ctrl+X only for focused thumbnail without interfering with text input', () => {
  // Focused image thumbnail with Cmd/Ctrl+C and Cmd/Ctrl+X
  assert.equal(
    resolveComposerAttachmentKeyAction(
      { key: 'c', metaKey: true },
      { hasFocusedImageAttachment: true, targetIsEditable: false, activeElementIsEditable: false, selectedText: '' },
    ),
    'copy',
  );
  assert.equal(
    resolveComposerAttachmentKeyAction(
      { key: 'X', ctrlKey: true },
      { hasFocusedImageAttachment: true, targetIsEditable: false, activeElementIsEditable: false, selectedText: '' },
    ),
    'cut',
  );

  // Textarea / editable input focused -> must NOT intercept
  assert.equal(
    resolveComposerAttachmentKeyAction(
      { key: 'c', metaKey: true },
      { hasFocusedImageAttachment: true, targetIsEditable: true, activeElementIsEditable: false, selectedText: '' },
    ),
    null,
  );
  assert.equal(
    resolveComposerAttachmentKeyAction(
      { key: 'x', ctrlKey: true },
      { hasFocusedImageAttachment: true, targetIsEditable: false, activeElementIsEditable: true, selectedText: '' },
    ),
    null,
  );

  // Active text selection -> must NOT intercept
  assert.equal(
    resolveComposerAttachmentKeyAction(
      { key: 'c', metaKey: true },
      { hasFocusedImageAttachment: true, targetIsEditable: false, activeElementIsEditable: false, selectedText: 'hello' },
    ),
    null,
  );

  // No focused attachment, IME composing, or extra modifiers -> must NOT intercept
  assert.equal(
    resolveComposerAttachmentKeyAction(
      { key: 'c', metaKey: true },
      { hasFocusedImageAttachment: false },
    ),
    null,
  );
  assert.equal(
    resolveComposerAttachmentKeyAction(
      { key: 'c', metaKey: true, isComposing: true },
      { hasFocusedImageAttachment: true },
    ),
    null,
  );
  assert.equal(
    resolveComposerAttachmentKeyAction(
      { key: 'c', metaKey: true, shiftKey: true },
      { hasFocusedImageAttachment: true },
    ),
    null,
  );
});

test('createAttachmentLongPressTracker fires after hold, suppresses synthetic click, and cancels on scroll movement', () => {
  let nowMs = 1000;
  let scheduled = null;
  let nextTimerId = 1;
  const tracker = createAttachmentLongPressTracker({
    delayMs: ATT_LONG_PRESS_MS,
    setTimer: (fn, ms) => {
      const id = nextTimerId++;
      scheduled = { id, fn, ms };
      return id;
    },
    clearTimer: (id) => {
      if (scheduled?.id === id) scheduled = null;
    },
    now: () => nowMs,
  });

  // 1) Scroll movement cancels before trigger
  const triggers = [];
  tracker.start('a1', 100, 200, (id, x, y) => triggers.push({ id, x, y }));
  assert.equal(scheduled?.ms, ATT_LONG_PRESS_MS);
  tracker.move(100, 220); // moved 20px > 10px
  assert.equal(scheduled, null);
  assert.equal(tracker.end(), false);
  assert.equal(tracker.shouldSuppressClick('a1'), false);
  assert.equal(triggers.length, 0);

  // 2) Full hold triggers menu and suppresses immediate follow-up click
  tracker.start('a2', 50, 60, (id, x, y) => triggers.push({ id, x, y }));
  tracker.move(53, 64); // small jitter 5px <= 10px
  assert.ok(scheduled);
  nowMs += ATT_LONG_PRESS_MS;
  scheduled.fn();
  assert.deepEqual(triggers, [{ id: 'a2', x: 50, y: 60 }]);
  assert.equal(tracker.end(), true);
  nowMs += 30;
  assert.equal(tracker.shouldSuppressClick('a2'), true);
  // Consumed once
  assert.equal(tracker.shouldSuppressClick('a2'), false);
});

test('populateComposerImageDragTransfer sets internal marker and external DownloadURL/Files payloads', () => {
  const data = new Map();
  const addedFiles = [];
  const dt = {
    effectAllowed: '',
    setData(fmt, val) {
      data.set(fmt, val);
    },
    items: {
      add(file) {
        addedFiles.push(file);
      },
    },
  };
  const file = new File([new Uint8Array([1, 2, 3])], 'my:shot.png', { type: 'image/png' });
  const payload = {
    attachmentId: 'tmp_1',
    sourceDraftKey: 'bot:alpha',
    sourceBotId: 'alpha',
    attachment: {
      id: 'tmp_1',
      name: 'my:shot.png',
      kind: 'image',
      file,
      mimeType: 'image/png',
      media: { id: 'm1', kind: 'image', url: '/api/media/m1' },
    },
  };

  populateComposerImageDragTransfer(dt, payload, { origin: 'http://127.0.0.1:3789' });

  assert.equal(dt.effectAllowed, 'copyMove');
  assert.deepEqual(JSON.parse(data.get(COMPOSER_ATT_DRAG_MIME)), {
    attachmentId: 'tmp_1',
    sourceDraftKey: 'bot:alpha',
    sourceBotId: 'alpha',
    name: 'my:shot.png',
  });
  assert.equal(data.get('DownloadURL'), 'image/png:my_shot.png:http://127.0.0.1:3789/api/media/m1');
  assert.equal(data.get('text/uri-list'), 'http://127.0.0.1:3789/api/media/m1');
  assert.equal(data.get('text/html'), '<img src="http://127.0.0.1:3789/api/media/m1" alt="my:shot.png">');
  assert.deepEqual(addedFiles, [file]);

  setActiveComposerAttachmentDrag(payload);
  assert.equal(isComposerAttachmentDrag(null), true);
  assert.equal(getActiveComposerAttachmentDrag()?.attachmentId, 'tmp_1');
  clearActiveComposerAttachmentDrag('tmp_1');
  assert.equal(getActiveComposerAttachmentDrag(), null);
  assert.equal(isComposerAttachmentDrag({ types: [COMPOSER_ATT_DRAG_MIME] }), true);
});

test('transferComposerImageToBotDraft moves image to target bot draft by default and renumbers source tokens', async () => {
  const store = new ChatDraftStore({ scope: 'test-move', storage: null });
  const file1 = new File([new Uint8Array([1])], 'one.png', { type: 'image/png' });
  const file2 = new File([new Uint8Array([2])], 'two.png', { type: 'image/png' });

  const att1 = { id: 'a1', name: 'one.png', kind: 'image', file: file1, previewUrl: 'blob:src-1', media: { id: 'm1', kind: 'image', url: '/api/media/m1' } };
  const att2 = { id: 'a2', name: 'two.png', kind: 'image', file: file2, previewUrl: 'blob:src-2' };
  store.setAttachments(botDraftKey('bot-a'), [att1, att2]);
  store.setText(botDraftKey('bot-a'), 'check [Image #1] and [Image #2]');
  store.setText(botDraftKey('bot-b'), 'hello');

  const deletedStaged = [];
  const revoked = [];
  const uploaded = [];

  const res = transferComposerImageToBotDraft({
    payload: {
      attachmentId: 'a1',
      sourceDraftKey: botDraftKey('bot-a'),
      sourceBotId: 'bot-a',
      attachment: att1,
    },
    targetBotId: 'bot-b',
    mode: 'move',
    store,
    generateId: () => 'target-att-1',
    createPreviewUrl: () => 'blob:dst-1',
    revokePreviewUrl: (u) => revoked.push(u),
    deleteSourceStaged: (bid, mid) => deletedStaged.push({ bid, mid }),
    uploadForTarget: async (bid, file, onProgress) => {
      uploaded.push({ bid, name: file.name });
      onProgress(60);
      return { media: { id: 'm-target-1', kind: 'image', url: '/api/media/m-target-1', name: file.name } };
    },
  });

  assert.equal(res.transferred, true);
  assert.equal(res.mode, 'move');
  assert.equal(res.targetBotId, 'bot-b');

  // Source bot had a1 removed, token #1 removed and #2 renumbered to #1
  assert.deepEqual(store.getAttachments(botDraftKey('bot-a')).map((a) => a.id), ['a2']);
  assert.equal(store.getText(botDraftKey('bot-a')), 'check and [Image #1]');
  assert.deepEqual(deletedStaged, [{ bid: 'bot-a', mid: 'm1' }]);
  assert.deepEqual(revoked, ['blob:src-1']);

  // Target bot received attachment and [Image #1] token
  assert.equal(store.getText(botDraftKey('bot-b')), 'hello [Image #1] ');
  assert.deepEqual(uploaded, [{ bid: 'bot-b', name: 'one.png' }]);

  // Wait for upload microtask to finish
  await Promise.resolve();
  await Promise.resolve();
  const targetAtts = store.getAttachments(botDraftKey('bot-b'));
  assert.equal(targetAtts.length, 1);
  assert.equal(targetAtts[0].id, 'target-att-1');
  assert.equal(targetAtts[0].previewUrl, 'blob:dst-1');
  assert.equal(targetAtts[0].uploading, false);
  assert.equal(targetAtts[0].media?.id, 'm-target-1');
});

test('transferComposerImageToBotDraft copies image when mode=copy and ignores same-bot drops', () => {
  const store = new ChatDraftStore({ scope: 'test-copy', storage: null });
  const file = new File([new Uint8Array([9])], 'keep.png', { type: 'image/png' });
  const att = { id: 'a1', name: 'keep.png', kind: 'image', file, previewUrl: 'blob:orig' };
  const existingTarget = { id: 'b0', name: 'prev.png', kind: 'image', previewUrl: 'blob:b0' };

  store.setAttachments(botDraftKey('bot-a'), [att]);
  store.setText(botDraftKey('bot-a'), 'note [Image #1]');
  store.setAttachments(botDraftKey('bot-b'), [existingTarget]);
  store.setText(botDraftKey('bot-b'), 'first [Image #1]');

  // Dropping on same bot is ignored
  const sameRes = transferComposerImageToBotDraft({
    payload: {
      attachmentId: 'a1',
      sourceDraftKey: botDraftKey('bot-a'),
      sourceBotId: 'bot-a',
      attachment: att,
    },
    targetBotId: 'bot-a',
    mode: 'move',
    store,
  });
  assert.deepEqual(sameRes, { transferred: false, reason: 'same_bot' });
  assert.equal(store.getAttachments(botDraftKey('bot-a')).length, 1);

  // Copying to bot-b preserves bot-a and appends [Image #2] to bot-b
  const copyRes = transferComposerImageToBotDraft({
    payload: {
      attachmentId: 'a1',
      sourceDraftKey: botDraftKey('bot-a'),
      sourceBotId: 'bot-a',
      attachment: att,
    },
    targetBotId: 'bot-b',
    mode: 'copy',
    store,
    generateId: () => 'copied-1',
    createPreviewUrl: () => 'blob:copied',
  });
  assert.equal(copyRes.transferred, true);
  assert.equal(copyRes.mode, 'copy');
  assert.equal(store.getAttachments(botDraftKey('bot-a')).length, 1);
  assert.equal(store.getText(botDraftKey('bot-a')), 'note [Image #1]');
  assert.deepEqual(store.getAttachments(botDraftKey('bot-b')).map((a) => a.id), ['b0', 'copied-1']);
  assert.equal(store.getText(botDraftKey('bot-b')), 'first [Image #1] [Image #2] ');
});
