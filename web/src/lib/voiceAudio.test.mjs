import assert from 'node:assert/strict';
import test from 'node:test';
import {
  encodePcm16WavBuffer,
  inferAudioFilename,
  mergeVoiceHotwords,
  parseVoiceVocabularyTerms,
  resampleLinear,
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
