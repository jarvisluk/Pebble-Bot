import assert from 'node:assert/strict';
import test from 'node:test';
import {
  PENDING_VOICE_MAX_AGE_MS,
  applyVoicePolishReplacement,
  blobToWav16kHz,
  classifyVoiceASRError,
  createPendingVoiceMemoryStore,
  createVoiceHoldMachine,
  encodePcm16WavBuffer,
  estimateWavDurationSec,
  formatVoiceDuration,
  inferAudioFilename,
  isOfflineOrTimeoutVoiceError,
  mergeVoiceHotwords,
  parseVoiceVocabularyTerms,
  resampleLinear,
  voiceASRErrorI18nKey,
} from './voiceAudio.ts';

test('parseVoiceVocabularyTerms splits CJK and ASCII delimiters, dedupes, and caps at 64', () => {
  const got = parseVoiceVocabularyTerms('Pebble Hub, CoreML\nQwen3-ASR，whisper.cpp；SenseVoice、pebble hub');
  assert.deepEqual(got, ['Pebble Hub', 'CoreML', 'Qwen3-ASR', 'whisper.cpp', 'SenseVoice']);

  const many = Array.from({ length: 80 }, (_, i) => `term-${i}`).join(', ');
  assert.equal(parseVoiceVocabularyTerms(many).length, 64);
});

test('mergeVoiceHotwords preserves order and dedupes case-insensitively', () => {
  const merged = mergeVoiceHotwords(['Pebble Hub', 'CoreML'], ['coreml', 'BotAlpha']);
  assert.deepEqual(merged, ['Pebble Hub', 'CoreML', 'BotAlpha']);
});

test('resampleLinear downsamples 48kHz to 16kHz cleanly', () => {
  const src = new Float32Array(4800);
  src.fill(0.5);
  const dst = resampleLinear(src, 48000, 16000);
  assert.equal(dst.length, 1600);
  assert.ok(Math.abs(dst[0] - 0.5) < 1e-5);
  assert.ok(Math.abs(dst[dst.length - 1] - 0.5) < 1e-5);
});

test('encodePcm16WavBuffer emits valid 16kHz mono 16-bit RIFF/WAVE header and samples', () => {
  const samples = new Float32Array([0, 0.5, -0.5, 1.0, -1.0]);
  const buf = encodePcm16WavBuffer(samples, 16000);
  assert.equal(buf.byteLength, 44 + samples.length * 2);
  const view = new DataView(buf);
  const riff = String.fromCharCode(view.getUint8(0), view.getUint8(1), view.getUint8(2), view.getUint8(3));
  const wave = String.fromCharCode(view.getUint8(8), view.getUint8(9), view.getUint8(10), view.getUint8(11));
  assert.equal(riff, 'RIFF');
  assert.equal(wave, 'WAVE');
  assert.equal(view.getUint16(20, true), 1); // PCM
  assert.equal(view.getUint16(22, true), 1); // mono
  assert.equal(view.getUint32(24, true), 16000); // sampleRate
  assert.equal(view.getUint16(34, true), 16); // bitsPerSample
  assert.equal(view.getUint32(40, true), samples.length * 2);
  assert.equal(view.getInt16(44, true), 0);
  assert.equal(view.getInt16(46, true), 16384);
  assert.equal(view.getInt16(48, true), -16384);
});

test('inferAudioFilename maps common MIME types', () => {
  assert.equal(inferAudioFilename('audio/wav'), 'dictation.wav');
  assert.equal(inferAudioFilename('audio/mp4'), 'dictation.m4a');
  assert.equal(inferAudioFilename('audio/ogg;codecs=opus'), 'dictation.ogg');
  assert.equal(inferAudioFilename('audio/webm;codecs=opus'), 'dictation.webm');
});

test('applyVoicePolishReplacement replaces exact span and ignores user edits or cleared draft', () => {
  const anchor = { insertionStartOffset: 6, rawText: 'um check logs' };
  assert.equal(
    applyVoicePolishReplacement('Hello um check logs', anchor, 'check logs.'),
    'Hello check logs.',
  );
  // User edited span manually -> must NOT overwrite
  assert.equal(
    applyVoicePolishReplacement('Hello um check server logs', anchor, 'check logs.'),
    null,
  );
  // User already sent/cleared draft -> must NOT resurrect
  assert.equal(applyVoicePolishReplacement('', anchor, 'check logs.'), null);
  // Identical or blank polish -> no-op
  assert.equal(applyVoicePolishReplacement('Hello um check logs', anchor, '   '), null);
  assert.equal(applyVoicePolishReplacement('Hello um check logs', anchor, 'um check logs'), null);
});

test('createVoiceHoldMachine starts immediately on touch-down and handles tap-lock, hold-commit, and slide-cancel', () => {
  const m = createVoiceHoldMachine(60, 24);
  assert.equal(m.isPressingOrHolding, false);

  // Quick tap starts immediately on press-down and locks on quick release
  const down = m.onPressDown(true);
  assert.equal(down.type, 'pressStarted');
  assert.deepEqual(m.onMove(4, -6), { type: 'none' });
  assert.deepEqual(m.onRelease(), { type: 'tapLocked' });
  assert.equal(m.isPressingOrHolding, false);

  // Tap while already recording emits tapStop
  assert.deepEqual(m.onPressDown(false), { type: 'none' });
  assert.deepEqual(m.onRelease(), { type: 'tapStop' });

  // Hold >= 200ms promotes to hold and commits on release
  const holdDown = m.onPressDown(true);
  assert.equal(holdDown.type, 'pressStarted');
  if (holdDown.type === 'pressStarted') {
    assert.deepEqual(m.onHoldTimerFired(holdDown.pressId, true), {
      type: 'promotedToHold',
      isCancelPending: false,
    });
  }
  assert.equal(m.isHolding, true);
  assert.deepEqual(m.onRelease(), { type: 'holdEnded', shouldCancel: false });

  // Fast slide-up before 200ms cancels cleanly
  m.onPressDown(true);
  assert.deepEqual(m.onMove(0, -80), { type: 'cancelPendingChanged', isCancelPending: true });
  assert.deepEqual(m.onRelease(), { type: 'holdEnded', shouldCancel: true });
});

test('encodePcm16WavBuffer clamps out-of-range samples identically', () => {
  const samples = new Float32Array([-1.5, -1.0, -0.5, 0, 0.5, 1.0, 1.5]);
  const buf = encodePcm16WavBuffer(samples, 16000);
  const view = new DataView(buf);
  assert.equal(view.getInt16(44, true), -32768);
  assert.equal(view.getInt16(46, true), -32768);
  assert.equal(view.getInt16(48, true), -16384);
  assert.equal(view.getInt16(50, true), 0);
  assert.equal(view.getInt16(52, true), 16384);
  assert.equal(view.getInt16(54, true), 32767);
  assert.equal(view.getInt16(56, true), 32767);
});

test('blobToWav16kHz decodes without extra buffer clone and downmixes stereo accurately', async () => {
  const origAudioContext = globalThis.AudioContext;
  let receivedBuf = null;
  let closed = false;
  const inputBuf = new ArrayBuffer(16);
  const fakeBlob = {
    type: 'audio/webm',
    arrayBuffer: async () => inputBuf,
  };
  globalThis.AudioContext = class {
    async decodeAudioData(buf) {
      receivedBuf = buf;
      const ch0 = new Float32Array([0.5, -0.5, 1.0, -1.0]);
      const ch1 = new Float32Array([0.5, 0.5, 0.0, -1.0]);
      return {
        numberOfChannels: 2,
        length: 4,
        sampleRate: 16000,
        getChannelData: (ch) => (ch === 0 ? ch0 : ch1),
      };
    }
    async close() {
      closed = true;
    }
  };
  try {
    const res = await blobToWav16kHz(fakeBlob);
    assert.equal(receivedBuf, inputBuf);
    assert.equal(closed, true);
    assert.equal(res.filename, 'dictation.wav');
    const outBuf = await res.blob.arrayBuffer();
    const view = new DataView(outBuf);
    assert.equal(view.getUint32(40, true), 8);
    assert.equal(view.getInt16(44, true), 16384); // (0.5 + 0.5) / 2
    assert.equal(view.getInt16(46, true), 0);     // (-0.5 + 0.5) / 2
    assert.equal(view.getInt16(48, true), 16384); // (1.0 + 0.0) / 2
    assert.equal(view.getInt16(50, true), -32768);// (-1.0 + -1.0) / 2
  } finally {
    globalThis.AudioContext = origAudioContext;
  }
});

test('classifyVoiceASRError maps structured backend codes and network errors cleanly without raw codes', () => {
  assert.equal(classifyVoiceASRError({ code: 'voice_asr_host_offline', status: 503 }), 'host_offline');
  assert.equal(classifyVoiceASRError({ code: 'voice_asr_timeout', status: 504 }), 'timeout');
  assert.equal(classifyVoiceASRError({ status: 408 }), 'timeout');
  assert.equal(classifyVoiceASRError({ code: 'voice_asr_audio_too_large', status: 413 }), 'audio_too_large');
  assert.equal(classifyVoiceASRError({ code: 'voice_asr_not_configured' }), 'not_configured');
  assert.equal(classifyVoiceASRError({ name: 'NotAllowedError' }), 'permission');
  assert.equal(classifyVoiceASRError(new TypeError('Failed to fetch')), 'network');
  assert.equal(classifyVoiceASRError(new Error('unexpected backend error')), 'generic');

  assert.equal(isOfflineOrTimeoutVoiceError('host_offline'), true);
  assert.equal(isOfflineOrTimeoutVoiceError('timeout'), true);
  assert.equal(isOfflineOrTimeoutVoiceError('network'), true);
  assert.equal(isOfflineOrTimeoutVoiceError('generic'), false);

  assert.equal(voiceASRErrorI18nKey('host_offline'), 'voiceErrHostOffline');
  assert.equal(voiceASRErrorI18nKey('timeout'), 'voiceErrTimeout');
  assert.equal(voiceASRErrorI18nKey('network'), 'voiceErrNetwork');
  assert.equal(voiceASRErrorI18nKey('generic'), 'voiceErrGeneric');
});

test('formatVoiceDuration and estimateWavDurationSec compute human readable audio durations', () => {
  assert.equal(formatVoiceDuration(0.3), '1s');
  assert.equal(formatVoiceDuration(4.2), '4s');
  assert.equal(formatVoiceDuration(65), '1:05');

  const twoSecWav = encodePcm16WavBuffer(new Float32Array(32000), 16000);
  const blob = new Blob([twoSecWav], { type: 'audio/wav' });
  assert.ok(Math.abs(estimateWavDurationSec(blob, 5) - 2.0) < 0.05);
});

test('createPendingVoiceMemoryStore retains failed recordings, cleans up on clear, and expires stale entries', () => {
  const store = createPendingVoiceMemoryStore();
  const wavBlob = new Blob([encodePcm16WavBuffer(new Float32Array(16000), 16000)], { type: 'audio/wav' });
  const now = 1_700_000_000_000;
  store.save({
    id: 'rec_1',
    blob: wavBlob,
    filename: 'dictation.wav',
    durationSec: 1.0,
    language: 'zh',
    hotwords: ['Pebble'],
    createdAt: now,
    errorKind: 'host_offline',
  });
  assert.equal(store.get(now + 1000)?.id, 'rec_1');
  assert.equal(store.get(now + PENDING_VOICE_MAX_AGE_MS + 1), null);

  store.save({
    id: 'rec_2',
    blob: wavBlob,
    filename: 'dictation.wav',
    durationSec: 1.0,
    language: 'auto',
    hotwords: [],
    createdAt: now,
    errorKind: 'timeout',
  });
  assert.equal(store.get(now)?.id, 'rec_2');
  store.clear();
  assert.equal(store.get(now), null);
});
