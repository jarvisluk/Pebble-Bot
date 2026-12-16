import test from 'node:test';
import assert from 'node:assert/strict';

import {
  DesktopCanvasWorkerRegistry,
  extractAvcCodecFromAnnexB,
  workerSupportsDecodeCodec,
} from '../components/desktop/desktopVideoWorkerProtocol.ts';

function createMockWorker() {
  const sent = [];
  const worker = {
    sent,
    terminated: false,
    onmessage: null,
    onerror: null,
    postMessage(msg, transfer) {
      sent.push({ msg, transfer: transfer || [] });
    },
    terminate() {
      worker.terminated = true;
    },
    emit(msg) {
      worker.onmessage?.({ data: msg });
    },
    emitError(err) {
      worker.onerror?.(err);
    },
  };
  return worker;
}

test('workerSupportsDecodeCodec enforces OffscreenCanvas 2D and codec-specific APIs', () => {
  assert.equal(
    workerSupportsDecodeCodec({ hasVideoDecoder: true, hasCreateImageBitmap: true, hasOffscreen2d: true }, 'h264'),
    true
  );
  assert.equal(
    workerSupportsDecodeCodec({ hasVideoDecoder: false, hasCreateImageBitmap: true, hasOffscreen2d: true }, 'h264'),
    false
  );
  assert.equal(
    workerSupportsDecodeCodec({ hasVideoDecoder: false, hasCreateImageBitmap: true, hasOffscreen2d: true }, 'hevc'),
    false
  );
  assert.equal(
    workerSupportsDecodeCodec({ hasVideoDecoder: false, hasCreateImageBitmap: true, hasOffscreen2d: true }, 'jpeg'),
    true
  );
  assert.equal(
    workerSupportsDecodeCodec({ hasVideoDecoder: true, hasCreateImageBitmap: true, hasOffscreen2d: false }, 'h264'),
    false
  );
});

test('DesktopCanvasWorkerRegistry transfers OffscreenCanvas exactly once across reconnects and target switches', () => {
  let createdCount = 0;
  let workerRef = null;
  const registry = new DesktopCanvasWorkerRegistry(() => {
    createdCount += 1;
    workerRef = createMockWorker();
    return workerRef;
  });

  let transferCount = 0;
  const fakeOffscreen = { kind: 'offscreen' };
  const canvas = {
    transferControlToOffscreen() {
      transferCount += 1;
      if (transferCount > 1) {
        throw new Error('InvalidStateError: Cannot transfer control from a canvas more than once');
      }
      return fakeOffscreen;
    },
  };

  const fullEnv = { hasWorker: true, hasOffscreenCanvas: true, hasTransferControl: true };
  const host1 = registry.acquire(canvas, fullEnv);
  assert.ok(host1);
  assert.equal(createdCount, 1);

  let readyOk = false;
  host1.whenReady((ok) => {
    readyOk = ok;
  });
  workerRef.emit({
    type: 'ready',
    hasVideoDecoder: true,
    hasCreateImageBitmap: true,
    hasOffscreen2d: true,
  });
  assert.equal(readyOk, true);
  assert.equal(host1.canHandleCodec('h264'), true);
  assert.equal(host1.ensureCanvasTransferred(), true);
  assert.equal(transferCount, 1);
  assert.equal(workerRef.sent[0].msg.type, 'attach_canvas');
  assert.equal(workerRef.sent[0].transfer[0], fakeOffscreen);

  // Reconnect / switch target on the same canvas reuses host and never transfers again
  const host2 = registry.acquire(canvas, fullEnv);
  assert.equal(host2, host1);
  assert.equal(createdCount, 1);
  assert.equal(host2.ensureCanvasTransferred(), true);
  assert.equal(transferCount, 1);

  registry.release(canvas);
  assert.equal(workerRef.terminated, true);
});

test('DesktopCanvasWorkerRegistry falls back cleanly when env lacks Worker or OffscreenCanvas', () => {
  let created = 0;
  const registry = new DesktopCanvasWorkerRegistry(() => {
    created += 1;
    return createMockWorker();
  });
  const canvas = { transferControlToOffscreen: () => ({}) };

  assert.equal(registry.acquire(canvas, { hasWorker: false, hasOffscreenCanvas: true, hasTransferControl: true }), null);
  assert.equal(registry.acquire(canvas, { hasWorker: true, hasOffscreenCanvas: false, hasTransferControl: true }), null);
  assert.equal(registry.acquire(canvas, { hasWorker: true, hasOffscreenCanvas: true, hasTransferControl: false }), null);
  assert.equal(created, 0);
});

test('Worker without VideoDecoder leaves canvas untransferred so main thread can fall back safely', () => {
  let workerRef = null;
  const registry = new DesktopCanvasWorkerRegistry(() => {
    workerRef = createMockWorker();
    return workerRef;
  });

  let transferCount = 0;
  const canvas = {
    transferControlToOffscreen() {
      transferCount += 1;
      return {};
    },
  };

  const fullEnv = { hasWorker: true, hasOffscreenCanvas: true, hasTransferControl: true };
  const host = registry.acquire(canvas, fullEnv);
  assert.ok(host);
  workerRef.emit({
    type: 'ready',
    hasVideoDecoder: false,
    hasCreateImageBitmap: true,
    hasOffscreen2d: true,
  });

  assert.equal(host.canHandleCodec('h264'), false);
  assert.equal(host.transferred, false);
  assert.equal(transferCount, 0);

  // Marking main-thread-only disposes the untransferred worker and prevents future worker acquisition
  registry.markMainThreadOnly(canvas);
  assert.equal(workerRef.terminated, true);
  assert.equal(registry.acquire(canvas, fullEnv), null);
});

test('InvalidStateError during transferControlToOffscreen blacklists canvas and fails host cleanly', () => {
  let workerRef = null;
  const registry = new DesktopCanvasWorkerRegistry(() => {
    workerRef = createMockWorker();
    return workerRef;
  });

  const canvas = {
    transferControlToOffscreen() {
      throw new Error('InvalidStateError: Canvas already has a 2d context');
    },
  };

  const fullEnv = { hasWorker: true, hasOffscreenCanvas: true, hasTransferControl: true };
  const host = registry.acquire(canvas, fullEnv);
  workerRef.emit({
    type: 'ready',
    hasVideoDecoder: true,
    hasCreateImageBitmap: true,
    hasOffscreen2d: true,
  });

  assert.equal(host.ensureCanvasTransferred(), false);
  assert.equal(host.state, 'failed');
  assert.equal(workerRef.terminated, true);
  assert.equal(registry.acquire(canvas, fullEnv), null);
});

test('Session isolation stops prior session and ignores stale session messages', () => {
  let workerRef = null;
  const registry = new DesktopCanvasWorkerRegistry(() => {
    workerRef = createMockWorker();
    return workerRef;
  });
  const canvas = { transferControlToOffscreen: () => ({}) };
  const host = registry.acquire(canvas, { hasWorker: true, hasOffscreenCanvas: true, hasTransferControl: true });
  workerRef.emit({ type: 'ready', hasVideoDecoder: true, hasCreateImageBitmap: true, hasOffscreen2d: true });
  assert.equal(host.ensureCanvasTransferred(), true);

  const s1Msgs = [];
  const s2Msgs = [];
  const sid1 = host.allocSession({ onMessage: (m) => s1Msgs.push(m), onFallback: () => {} });
  const sid2 = host.allocSession({ onMessage: (m) => s2Msgs.push(m), onFallback: () => {} });

  // Allocating sid2 should have sent stop_session for sid1
  assert.ok(workerRef.sent.some((entry) => entry.msg.type === 'stop_session' && entry.msg.sessionId === sid1));

  // Stale message for sid1 is dropped
  workerRef.emit({
    type: 'frame_rendered',
    sessionId: sid1,
    codec: 'h264',
    streamEpoch: 1,
    isIdle: false,
    decodeMs: 2,
    queueDepth: 0,
  });
  assert.equal(s1Msgs.length, 0);
  assert.equal(s2Msgs.length, 0);

  // Active message for sid2 is delivered
  workerRef.emit({
    type: 'frame_rendered',
    sessionId: sid2,
    codec: 'hevc',
    streamEpoch: 2,
    isIdle: false,
    decodeMs: 1.5,
    queueDepth: 1,
  });
  assert.equal(s2Msgs.length, 1);
  assert.equal(s2Msgs[0].codec, 'hevc');
});

test('drawJpegBuffer resolves with decoded dimensions and worker onerror triggers onFallback', async () => {
  let workerRef = null;
  const registry = new DesktopCanvasWorkerRegistry(() => {
    workerRef = createMockWorker();
    return workerRef;
  });
  const canvas = { transferControlToOffscreen: () => ({}) };
  const host = registry.acquire(canvas, { hasWorker: true, hasOffscreenCanvas: true, hasTransferControl: true });
  workerRef.emit({ type: 'ready', hasVideoDecoder: true, hasCreateImageBitmap: true, hasOffscreen2d: true });
  host.ensureCanvasTransferred();

  let fallbackReason = '';
  host.allocSession({
    onMessage: () => {},
    onFallback: (reason) => {
      fallbackReason = reason;
    },
  });

  const buf = new Uint8Array([0xff, 0xd8, 0xff, 0xd9]).buffer;
  const drawPromise = host.drawJpegBuffer(buf);
  const drawMsg = workerRef.sent.find((e) => e.msg.type === 'draw_jpeg');
  assert.ok(drawMsg);
  workerRef.emit({ type: 'draw_jpeg_done', reqId: drawMsg.msg.reqId, ok: true, width: 1920, height: 1080 });
  const dims = await drawPromise;
  assert.deepEqual(dims, { width: 1920, height: 1080 });

  workerRef.emitError(new Error('crash'));
  assert.equal(host.state, 'failed');
  assert.equal(workerRef.terminated, true);
  assert.match(fallbackReason, /worker error/i);
});

test('extractAvcCodecFromAnnexB parses 3-byte and 4-byte Annex-B SPS headers', () => {
  const sps4 = new Uint8Array([0x00, 0x00, 0x00, 0x01, 0x67, 0x64, 0x00, 0x33, 0xac]);
  assert.equal(extractAvcCodecFromAnnexB(sps4), 'avc1.640033');

  const sps3 = new Uint8Array([0x00, 0x00, 0x01, 0x27, 0x42, 0xe0, 0x1f, 0x99]);
  assert.equal(extractAvcCodecFromAnnexB(sps3), 'avc1.42E01F');

  const noSps = new Uint8Array([0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84]);
  assert.equal(extractAvcCodecFromAnnexB(noSps), null);
});
