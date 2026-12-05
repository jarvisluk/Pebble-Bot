import assert from 'node:assert/strict';
import test from 'node:test';
import {
  dedupeAndNameFiles,
  extractClipboardFiles,
  extractDroppedFiles,
  isImageFile,
} from './composerFiles.ts';

class FakeDataTransferItem {
  constructor(kind, file) {
    this.kind = kind;
    this._file = file;
  }
  getAsFile() {
    return this._file;
  }
}

class FakeDataTransfer {
  constructor({ items = [], files = [] } = {}) {
    this.items = items;
    this._files = files;
  }
  get files() {
    return this._files;
  }
}

function fakeClipboardEvent(dt) {
  return { clipboardData: dt };
}

function fakeDragEvent(dt) {
  return { dataTransfer: dt };
}

function mkFile(name, type = 'image/png', size = 10, lastModified = 1000) {
  return new File([new Uint8Array(size)], name, { type, lastModified });
}

test('isImageFile detects by mime and by extension fallback', () => {
  assert.equal(isImageFile(mkFile('a.png', '')), true);
  assert.equal(isImageFile(mkFile('a.JPG', '')), true);
  assert.equal(isImageFile(mkFile('a.txt', 'text/plain')), false);
  assert.equal(isImageFile(mkFile('a.png', 'application/octet-stream')), true);
  assert.equal(isImageFile(mkFile('noext', '')), false);
});

test('extractClipboardFiles reads items first and ignores non-file items', () => {
  const img = mkFile('shot.png');
  const txt = mkFile('note.txt', 'text/plain');
  const dt = new FakeDataTransfer({
    items: [new FakeDataTransferItem('string', null), new FakeDataTransferItem('file', img), new FakeDataTransferItem('file', txt)],
    files: [],
  });
  const files = extractClipboardFiles(fakeClipboardEvent(dt));
  assert.equal(files.length, 2);
  assert.equal(files[0].name, 'shot.png');
  assert.equal(files[1].name, 'note.txt');
});

test('extractClipboardFiles falls back to files when items yield nothing', () => {
  const dt = new FakeDataTransfer({ items: [], files: [mkFile('f.png')] });
  const files = extractClipboardFiles(fakeClipboardEvent(dt));
  assert.equal(files.length, 1);
  assert.equal(files[0].name, 'f.png');
});

test('extractClipboardFiles returns empty when no clipboardData', () => {
  assert.deepEqual(extractClipboardFiles({}), []);
});

test('dedupeAndNameFiles removes duplicates by name+size+mtime', () => {
  const a = mkFile('same.png', 'image/png', 5, 100);
  const b = mkFile('same.png', 'image/png', 5, 100);
  const c = mkFile('same.png', 'image/png', 6, 100);
  const out = dedupeAndNameFiles([a, b, c]);
  assert.equal(out.length, 2);
});

test('dedupeAndNameFiles names unnamed blobs uniquely as image-<ts>-<n>', () => {
  const blob1 = mkFile('', 'image/png');
  const blob2 = mkFile('', 'image/png');
  const out = dedupeAndNameFiles([blob1, blob2]);
  assert.equal(out.length, 2);
  assert.match(out[0].name, /^image-\d+-1\.png$/);
  assert.match(out[1].name, /^image-\d+-2\.png$/);
  assert.notEqual(out[0].name, out[1].name);
});

test('dedupeAndNameFiles renames name collisions with -N suffix', () => {
  const a = mkFile('a.png', 'image/png', 5, 100);
  const b = mkFile('a.png', 'image/png', 6, 100);
  const out = dedupeAndNameFiles([a, b]);
  assert.equal(out[0].name, 'a.png');
  assert.equal(out[1].name, 'a-2.png');
});

test('extractDroppedFiles prefers files over items', () => {
  const fromFiles = mkFile('drop.txt', 'text/plain');
  const fromItems = mkFile('item.txt', 'text/plain');
  const dt = new FakeDataTransfer({
    items: [new FakeDataTransferItem('file', fromItems)],
    files: [fromFiles],
  });
  const files = extractDroppedFiles(fakeDragEvent(dt));
  assert.equal(files.length, 1);
  assert.equal(files[0].name, 'drop.txt');
});

test('extractDroppedFiles falls back to items when files is empty', () => {
  const fromItems = mkFile('item.png');
  const dt = new FakeDataTransfer({
    items: [new FakeDataTransferItem('file', fromItems)],
    files: [],
  });
  const files = extractDroppedFiles(fakeDragEvent(dt));
  assert.equal(files.length, 1);
  assert.equal(files[0].name, 'item.png');
});
