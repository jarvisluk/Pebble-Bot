import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  MOBILE_ATTACHMENT_SHEET_MEDIA_QUERY,
  canReadBrowserClipboard,
  getStagedMediaThumbnails,
  readBrowserClipboardPayload,
  resolveAttachmentSheetGridActions,
  resolveComposerPlusMode,
  shouldShowStagedMediaStrip,
} from './composerAttachmentSheet.ts';

const __dirname = dirname(fileURLToPath(import.meta.url));
const WEB_SRC = dirname(__dirname);

test('resolveComposerPlusMode selects sheet on narrow viewports and keeps desktop popover/direct file', () => {
  assert.equal(MOBILE_ATTACHMENT_SHEET_MEDIA_QUERY, '(max-width: 820px)');
  assert.equal(resolveComposerPlusMode({ isNarrowViewport: true, hasWakeup: true }), 'sheet');
  assert.equal(resolveComposerPlusMode({ isNarrowViewport: true, hasWakeup: false }), 'sheet');
  assert.equal(resolveComposerPlusMode({ isNarrowViewport: false, hasWakeup: true }), 'popover');
  assert.equal(resolveComposerPlusMode({ isNarrowViewport: false, hasWakeup: false }), 'direct_file');
});

test('resolveAttachmentSheetGridActions aligns with Plan 1 4-tile / 3-tile grid', () => {
  assert.deepEqual(resolveAttachmentSheetGridActions({ hasWakeup: true }), [
    'photos',
    'camera',
    'files',
    'wakeup',
  ]);
  assert.deepEqual(resolveAttachmentSheetGridActions({ hasWakeup: false }), [
    'photos',
    'camera',
    'files',
  ]);
});

test('staged media strip stays completely hidden when no staged images exist (no empty placeholder)', () => {
  assert.equal(shouldShowStagedMediaStrip([]), false);
  assert.deepEqual(getStagedMediaThumbnails([]), []);

  const fileOnly = [
    { id: 'f1', name: 'notes.md', kind: 'file', uploading: false },
    { id: 'f2', name: 'archive.zip', kind: 'file', uploading: false },
  ];
  assert.equal(shouldShowStagedMediaStrip(fileOnly), false);
  assert.deepEqual(getStagedMediaThumbnails(fileOnly), []);

  const imageWithoutSrc = [
    { id: 'i0', name: 'loading.png', kind: 'image', uploading: true },
  ];
  assert.equal(shouldShowStagedMediaStrip(imageWithoutSrc), false);
});

test('getStagedMediaThumbnails extracts renderable staged images with consistent 1-based image indices', () => {
  const attachments = [
    { id: 'f1', name: 'doc.pdf', kind: 'file', uploading: false },
    { id: 'i1', name: 'shot-1.png', kind: 'image', previewUrl: 'blob:shot-1', uploading: false },
    { id: 'i2', name: 'pending.png', kind: 'image', uploading: true },
    {
      id: 'i3',
      name: 'shot-3.jpg',
      kind: 'image',
      uploading: false,
      media: { id: 'm3', kind: 'image', name: 'shot-3.jpg', url: '/media/m3.jpg' },
    },
  ];
  assert.equal(shouldShowStagedMediaStrip(attachments), true);
  const thumbs = getStagedMediaThumbnails(attachments);
  assert.equal(thumbs.length, 2);
  assert.equal(thumbs[0].att.id, 'i1');
  assert.equal(thumbs[0].previewSrc, 'blob:shot-1');
  assert.equal(thumbs[0].imageIndex, 1);
  assert.equal(thumbs[1].att.id, 'i3');
  assert.equal(thumbs[1].previewSrc, '/media/m3.jpg');
  assert.equal(thumbs[1].imageIndex, 3);
});

test('canReadBrowserClipboard detects async clipboard read availability', () => {
  assert.equal(canReadBrowserClipboard(undefined), false);
  assert.equal(canReadBrowserClipboard({}), false);
  assert.equal(canReadBrowserClipboard({ clipboard: {} }), false);
  assert.equal(canReadBrowserClipboard({ clipboard: { read: async () => [] } }), true);
  assert.equal(canReadBrowserClipboard({ clipboard: { readText: async () => '' } }), true);
});

test('readBrowserClipboardPayload extracts image files preferring PNG over other image formats', async () => {
  const pngBytes = new Uint8Array([137, 80, 78, 71]);
  const jpgBytes = new Uint8Array([255, 216, 255]);
  const nav = {
    clipboard: {
      async read() {
        return [
          {
            types: ['image/jpeg', 'image/png'],
            async getType(type) {
              return new Blob([type === 'image/png' ? pngBytes : jpgBytes], { type });
            },
          },
        ];
      },
    },
  };
  const payload = await readBrowserClipboardPayload(nav);
  assert.equal(payload.kind, 'files');
  assert.equal(payload.files.length, 1);
  assert.equal(payload.files[0].type, 'image/png');
  assert.match(payload.files[0].name, /^image-.*\.png$/);
});

test('readBrowserClipboardPayload falls back to text and handles empty or denied clipboard', async () => {
  const textNav = {
    clipboard: {
      async read() {
        return [
          {
            types: ['text/plain'],
            async getType() {
              return new Blob(['hello clipboard'], { type: 'text/plain' });
            },
          },
        ];
      },
    },
  };
  assert.deepEqual(await readBrowserClipboardPayload(textNav), {
    kind: 'text',
    text: 'hello clipboard',
  });

  const readTextFallbackNav = {
    clipboard: {
      async read() {
        throw new Error('not_supported');
      },
      async readText() {
        return 'fallback text';
      },
    },
  };
  assert.deepEqual(await readBrowserClipboardPayload(readTextFallbackNav), {
    kind: 'text',
    text: 'fallback text',
  });

  const emptyNav = {
    clipboard: {
      async read() {
        return [];
      },
    },
  };
  assert.deepEqual(await readBrowserClipboardPayload(emptyNav), { kind: 'empty' });

  const deniedNav = {
    clipboard: {
      async read() {
        throw new Error('NotAllowedError');
      },
    },
  };
  await assert.rejects(() => readBrowserClipboardPayload(deniedNav), /NotAllowedError/);
});

test('ComposerAttachmentSheet and ChatComposer preserve mobile sheet / desktop popover contracts', () => {
  const sheetSrc = readFileSync(join(WEB_SRC, 'components', 'chat', 'ComposerAttachmentSheet.tsx'), 'utf8');
  const composerSrc = readFileSync(join(WEB_SRC, 'components', 'chat', 'ChatComposer.tsx'), 'utf8');
  const cssSrc = readFileSync(join(WEB_SRC, 'styles', 'features', 'chat-attach-sheet.css'), 'utf8');

  assert.match(sheetSrc, /role="dialog"/);
  assert.match(sheetSrc, /aria-modal="true"/);
  assert.match(sheetSrc, /stagedMedia\.length > 0 &&/);
  assert.match(sheetSrc, /e\.key === 'Escape'/);
  assert.match(sheetSrc, /e\.target === e\.currentTarget/);
  assert.match(sheetSrc, /data-testid="chat\.attach\.sheet"/);
  assert.match(sheetSrc, /data-testid="chat\.attach\.grid"/);
  assert.match(sheetSrc, /data-testid="chat\.attach\.close"/);

  assert.match(composerSrc, /plusMode === 'popover'/);
  assert.match(composerSrc, /plusMode === 'sheet'/);
  assert.match(composerSrc, /accept="image\/\*" multiple hidden/);
  assert.match(composerSrc, /accept="image\/\*" capture="environment" hidden/);

  assert.match(cssSrc, /env\(safe-area-inset-bottom\)/);
  assert.match(cssSrc, /prefers-reduced-motion:\s*reduce/);
  assert.match(cssSrc, /border-radius:\s*32px 32px 0 0;/);
  assert.match(cssSrc, /width:\s*108px;\s*height:\s*108px;/);
  assert.match(cssSrc, /min-height:\s*92px;/);
  assert.match(cssSrc, /border-radius:\s*24px;/);
  assert.match(cssSrc, /border-radius:\s*20px;/);
});
