import test from 'node:test';
import assert from 'node:assert/strict';

import {
  DesktopCanvasWorkerRegistry,
  extractAvcCodecFromAnnexB,
  workerSupportsDecodeCodec,
} from '../components/desktop/desktopVideoWorkerProtocol.ts';
import { DesktopPingRttTracker, parsePongFieldsFast } from '../components/desktop/desktopVideoWorkerCore.ts';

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

test('desktopVideoWorker sends throttled PLI keyframe requests when waiting for keyframe', async () => {
  const posted = [];
  const prevSelf = globalThis.self;
  const prevVideoDecoder = globalThis.VideoDecoder;
  const prevEncodedVideoChunk = globalThis.EncodedVideoChunk;
  const prevPerfNow = performance.now.bind(performance);
  let fakeNow = 10_000;

  class MockVideoDecoder {
    constructor(init) {
      this.init = init;
      this.state = 'unconfigured';
      this.decodeQueueSize = 0;
    }
    static async isConfigSupported() {
      return { supported: true };
    }
    configure() {
      this.state = 'configured';
    }
    decode() {}
    close() {
      this.state = 'closed';
    }
  }
  class MockEncodedVideoChunk {
    constructor(init) {
      Object.assign(this, init);
    }
  }

  const fakeScope = {
    postMessage(msg) {
      posted.push(msg);
    },
    onmessage: null,
  };
  globalThis.self = fakeScope;
  globalThis.VideoDecoder = MockVideoDecoder;
  globalThis.EncodedVideoChunk = MockEncodedVideoChunk;
  performance.now = () => fakeNow;

  try {
    const {
      DesktopV2Codec,
      DesktopV2MsgType,
      encodeDesktopV2CodecConfig,
      encodeDesktopV2Packet,
    } = await import('../components/desktop/desktopV2Protocol.ts');
    await import('../components/desktop/desktopVideoWorker.ts');
    assert.equal(typeof fakeScope.onmessage, 'function');

    fakeScope.onmessage({
      data: { type: 'start_session', sessionId: 7, mode: 'v2', codec: 'h264' },
    });

    const cfgPayload = encodeDesktopV2CodecConfig({
      codecStr: 'avc1.640028',
      description: new Uint8Array([0x01, 0x64, 0x00, 0x28]),
      paramSets: [],
    });
    const cfgPkt = encodeDesktopV2Packet(
      {
        msgType: DesktopV2MsgType.CodecConfig,
        codec: DesktopV2Codec.H264,
        flags: 0x02,
        streamEpoch: 1,
        ptsUs: 1000,
        seq: 1,
        width: 1920,
        height: 1080,
        logicalW: 1920,
        logicalH: 1080,
        logicalX: 0,
        logicalY: 0,
      },
      cfgPayload
    );
    fakeScope.onmessage({ data: { type: 'v2_packet', sessionId: 7, buf: cfgPkt.buffer } });
    // Flush microtasks for async VideoDecoder.isConfigSupported
    await new Promise((r) => setTimeout(r, 10));

    const deltaPayload = new Uint8Array([0x00, 0x00, 0x00, 0x02, 0x41, 0x9a]);
    const makeDelta = (seq) =>
      encodeDesktopV2Packet(
        {
          msgType: DesktopV2MsgType.VideoFrame,
          codec: DesktopV2Codec.H264,
          flags: 0,
          streamEpoch: 1,
          ptsUs: seq * 16_000,
          seq,
          width: 1920,
          height: 1080,
          logicalW: 1920,
          logicalH: 1080,
          logicalX: 0,
          logicalY: 0,
        },
        deltaPayload
      ).buffer;

    const countPli = () => posted.filter((m) => m.type === 'request_keyframe' && m.sessionId === 7).length;
    assert.equal(countPli(), 0);

    // First delta while waiting for keyframe triggers PLI immediately
    fakeScope.onmessage({ data: { type: 'v2_packet', sessionId: 7, buf: makeDelta(2) } });
    assert.equal(countPli(), 1);

    // Second delta 50ms later is throttled (default PLI throttle is 150ms)
    fakeNow += 50;
    fakeScope.onmessage({ data: { type: 'v2_packet', sessionId: 7, buf: makeDelta(3) } });
    assert.equal(countPli(), 1);

    // Third delta >= 150ms later triggers another PLI
    fakeNow += 200;
    fakeScope.onmessage({ data: { type: 'v2_packet', sessionId: 7, buf: makeDelta(4) } });
    assert.equal(countPli(), 2);
  } finally {
    performance.now = prevPerfNow;
    globalThis.self = prevSelf;
    globalThis.VideoDecoder = prevVideoDecoder;
    globalThis.EncodedVideoChunk = prevEncodedVideoChunk;
  }
});

test('DesktopPingRttTracker computes true local RTT from seq/clientTs and ignores skewed host ts', () => {
  const tracker = new DesktopPingRttTracker();
  assert.equal(tracker.rttMs, null);

  // Skewed host-only pong without any pending ping must stay null
  assert.equal(tracker.handlePong('{"type":"pong","ts":1734500060000}', 1000, 1734500000000), null);
  assert.equal(tracker.rttMs, null);

  const p1 = tracker.nextPing(2000, 1734500000000);
  assert.equal(p1.seq, 1);
  assert.match(p1.payload, /"seq":1/);
  assert.match(p1.payload, /"clientTs":1734500000000/);

  const parsed = parsePongFieldsFast('{"type":"pong","seq":1,"ts":1734500099999,"clientTs":1734500000000}');
  assert.deepEqual(parsed, { seq: 1, clientTs: 1734500000000, serverTs: 1734500099999 });

  const r1 = tracker.handlePong(
    '{"type":"pong","seq":1,"ts":1734500099999,"clientTs":1734500000000}',
    2029,
    1734500000029
  );
  assert.equal(r1, 29);
  assert.equal(tracker.rttMs, 29);

  // Echoed clientTs without seq works despite skewed host ts
  const r2 = tracker.handlePong(
    '{"type":"pong","ts":1734500999999,"clientTs":1734500005000}',
    7044,
    1734500005044
  );
  assert.equal(r2, 44);
  assert.equal(tracker.rttMs, 44);

  // Legacy server without seq/clientTs falls back to FIFO pending monotonic ping
  tracker.nextPing(8000, 1734500010000);
  const r3 = tracker.handlePong('{"type":"pong","ts":1734500999999}', 8063, 1734500010063);
  assert.equal(r3, 63);
  assert.equal(tracker.rttMs, 63);

  tracker.reset();
  assert.equal(tracker.rttMs, null);
});
