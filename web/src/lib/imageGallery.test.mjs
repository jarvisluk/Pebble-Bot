import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  buildChatImageGallery,
  buildDownloadHref,
  buildStagedImageGallery,
  buildTaskStreamImageGallery,
  clampPanOffset,
  clampZoomScale,
  extractMarkdownImages,
  findGalleryIndexByMedia,
  findGalleryIndexByUrl,
  isPreviewableImageMedia,
} from './imageGallery.ts';

test('isPreviewableImageMedia recognizes kind=image, kind=file with image mime, and image extensions', () => {
  assert.equal(isPreviewableImageMedia({ id: 'm1', kind: 'image', url: '/api/media/m1' }), true);
  assert.equal(
    isPreviewableImageMedia({ id: 'm2', kind: 'file', mimeType: 'image/png', name: 'chart.png', url: '/api/media/m2' }),
    true,
  );
  assert.equal(
    isPreviewableImageMedia({ id: 'm3', kind: 'file', mimeType: 'application/octet-stream', name: 'photo.HEIC', url: '/api/media/m3' }),
    true,
  );
  assert.equal(
    isPreviewableImageMedia({ id: 'm4', kind: 'file', name: 'diagram.webp', url: '/api/media/m4' }),
    true,
  );
  assert.equal(
    isPreviewableImageMedia({ id: 'm5', kind: 'file', mimeType: 'application/pdf', name: 'report.pdf', url: '/api/media/m5' }),
    false,
  );
  assert.equal(
    isPreviewableImageMedia({ id: 'm6', kind: 'file', mimeType: 'text/plain', name: 'notes.txt', url: '/api/media/m6' }),
    false,
  );
});

test('extractMarkdownImages ignores fenced and inline code while extracting safe http(s) and /api/media images', () => {
  const md = [
    'Before ![first](https://example.com/a.png "title") and `![code](https://example.com/nope.png)`',
    '```md',
    '![fenced](https://example.com/fenced.png)',
    '```',
    'Media ![shot](/api/media/abc123) and unsafe ![bad](javascript:alert(1)) and relative ![rel](chart.png)',
  ].join('\n');
  const imgs = extractMarkdownImages(md);
  assert.deepEqual(imgs, [
    { url: 'https://example.com/a.png', alt: 'first' },
    { url: '/api/media/abc123', alt: 'shot' },
  ]);
});

test('buildChatImageGallery collects attachments, file-kind images, and markdown images across messages in order', () => {
  const messages = [
    {
      id: 'msg-1',
      role: 'user',
      text: 'Check [Image #1]',
      media: [
        { id: 'u1', kind: 'image', name: 'u1.png', url: '/api/media/u1', mimeType: 'image/png' },
        { id: 'f1', kind: 'file', name: 'doc.pdf', url: '/api/media/f1', mimeType: 'application/pdf' },
      ],
      createdAt: '2026-12-30T10:00:00Z',
    },
    {
      id: 'msg-2',
      role: 'assistant',
      text: 'Here is ![chart](https://example.com/chart.png)',
      media: [
        { id: 'b1', kind: 'file', name: 'export.jpg', url: '/api/media/b1', mimeType: 'image/jpeg' },
      ],
      createdAt: '2026-12-30T10:01:00Z',
    },
    {
      id: 'msg-3',
      role: 'system',
      text: 'System notice',
      createdAt: '2026-12-30T10:02:00Z',
    },
  ];
  const gallery = buildChatImageGallery(messages, { allowForward: true });
  assert.equal(gallery.length, 3);
  assert.deepEqual(
    gallery.map((g) => ({ id: g.id, sourceKind: g.sourceKind, url: g.url, canForward: g.canForward })),
    [
      { id: 'media:msg-1:u1', sourceKind: 'message_media', url: '/api/media/u1', canForward: true },
      { id: 'media:msg-2:b1', sourceKind: 'message_media', url: '/api/media/b1', canForward: true },
      { id: 'md:msg-2:0', sourceKind: 'markdown_inline', url: 'https://example.com/chart.png', canForward: true },
    ],
  );
  assert.equal(findGalleryIndexByMedia(gallery, { id: 'b1', kind: 'file', url: '/api/media/b1' }), 1);
  assert.equal(findGalleryIndexByUrl(gallery, 'https://example.com/chart.png', 'msg-2'), 2);
});

test('buildStagedImageGallery disables forwarding and keeps local preview URLs', () => {
  const staged = buildStagedImageGallery([
    { id: 'a1', name: 'paste.png', kind: 'image', previewUrl: 'blob:1', uploading: false },
    { id: 'a2', name: 'readme.txt', kind: 'file', uploading: false },
    { id: 'a3', name: 'scan.jpg', kind: 'file', mimeType: 'image/jpeg', media: { id: 'm9', kind: 'file', url: '/api/media/m9', name: 'scan.jpg' }, uploading: false },
  ]);
  assert.equal(staged.length, 2);
  assert.equal(staged[0].canForward, false);
  assert.equal(staged[0].url, 'blob:1');
  assert.equal(staged[1].canForward, false);
  assert.equal(staged[1].url, '/api/media/m9');
});

test('buildTaskStreamImageGallery collects sub-bot images without forwarding', () => {
  const items = [
    { id: 'u1', kind: 'user', text: 'Look', media: [{ id: 'm1', kind: 'image', url: '/api/media/m1' }] },
    { id: 's1', kind: 'steps', text: '![ignored](https://example.com/x.png)' },
    { id: 'a1', kind: 'assistant', text: '![result](https://example.com/r.png)' },
  ];
  const gallery = buildTaskStreamImageGallery(items);
  assert.equal(gallery.length, 2);
  assert.equal(gallery[0].canForward, false);
  assert.equal(gallery[1].url, 'https://example.com/r.png');
});

test('zoom and pan clamping stays within bounds', () => {
  assert.equal(clampZoomScale(0.2), 1);
  assert.equal(clampZoomScale(8), 5);
  assert.equal(clampZoomScale(2.5), 2.5);
  assert.deepEqual(clampPanOffset({ x: 50, y: -50 }, 1, 800, 600, 400, 300), { x: 0, y: 0 });
  assert.deepEqual(clampPanOffset({ x: 999, y: -999 }, 3, 800, 600, 400, 300), { x: 200, y: -150 });
  assert.equal(
    buildDownloadHref({ url: '/api/media/m1', fileName: 'my photo.png' }),
    '/api/media/m1?download=1&name=my%20photo.png',
  );
});

test('chat/collab/task views build image galleries lazily on open and ImageLightbox coalesces gesture updates', () => {
  const srcRoot = dirname(dirname(fileURLToPath(import.meta.url)));
  const chatView = readFileSync(join(srcRoot, 'components/ChatView.tsx'), 'utf8');
  const collabPanel = readFileSync(join(srcRoot, 'components/CollabPanel.tsx'), 'utf8');
  const stageTaskPane = readFileSync(join(srcRoot, 'components/stage/StageTaskPane.tsx'), 'utf8');
  const lightbox = readFileSync(join(srcRoot, 'components/chat/ImageLightbox.tsx'), 'utf8');

  assert.doesNotMatch(chatView, /useMemo\(\(\)\s*=>\s*buildChatImageGallery\(/);
  assert.doesNotMatch(collabPanel, /useMemo\(\(\)\s*=>\s*buildChatImageGallery\(/);
  assert.doesNotMatch(stageTaskPane, /useMemo\(\(\)\s*=>\s*buildTaskStreamImageGallery\(/);
  assert.match(chatView, /orderedMessagesRef\.current/);
  assert.match(collabPanel, /itemsRef\.current/);
  assert.match(stageTaskPane, /chatItemsRef\.current/);
  assert.match(lightbox, /scheduleGestureUpdate/);
  assert.match(lightbox, /requestAnimationFrame/);
  assert.match(lightbox, /flushPendingGesture/);
});
