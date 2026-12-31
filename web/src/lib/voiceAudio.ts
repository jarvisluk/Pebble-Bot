export type WebVoiceLanguage = 'auto' | 'zh' | 'en';

export interface WebVoicePrefs {
  language: WebVoiceLanguage;
  polishEnabled: boolean;
  customVocabularyRaw: string;
}

const STORAGE_LANG_KEY = 'pebble.web.voice.language';
const STORAGE_POLISH_KEY = 'pebble.web.voice.polishEnabled';
const STORAGE_VOCAB_KEY = 'pebble.web.voice.customVocabulary';

export const MAX_VOICE_VOCABULARY_TERMS = 64;
export const MAX_VOICE_VOCABULARY_TERM_LEN = 80;
const VOCAB_SPLIT_RE = /[\n\r,，、;；]+/; // i18n:allow-cjk (CJK punctuation delimiters)

export function parseVoiceVocabularyTerms(raw: string): string[] {
  if (!raw || !raw.trim()) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(VOCAB_SPLIT_RE)) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    const term =
      trimmed.length > MAX_VOICE_VOCABULARY_TERM_LEN
        ? trimmed.slice(0, MAX_VOICE_VOCABULARY_TERM_LEN).trim()
        : trimmed;
    if (!term) continue;
    const key = term.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(term);
    if (out.length >= MAX_VOICE_VOCABULARY_TERMS) break;
  }
  return out;
}

export function mergeVoiceHotwords(custom: string[], contextual: string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of [...custom, ...contextual]) {
    const trimmed = raw.trim();
    if (!trimmed) continue;
    const term =
      trimmed.length > MAX_VOICE_VOCABULARY_TERM_LEN
        ? trimmed.slice(0, MAX_VOICE_VOCABULARY_TERM_LEN).trim()
        : trimmed;
    if (!term) continue;
    const key = term.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(term);
    if (out.length >= MAX_VOICE_VOCABULARY_TERMS) break;
  }
  return out;
}

export function loadWebVoicePrefs(): WebVoicePrefs {
  try {
    const rawLang = window.localStorage.getItem(STORAGE_LANG_KEY);
    const language: WebVoiceLanguage =
      rawLang === 'zh' || rawLang === 'en' ? rawLang : 'auto';
    const polishEnabled = window.localStorage.getItem(STORAGE_POLISH_KEY) === '1';
    const customVocabularyRaw = window.localStorage.getItem(STORAGE_VOCAB_KEY) || '';
    return { language, polishEnabled, customVocabularyRaw };
  } catch {
    return { language: 'auto', polishEnabled: false, customVocabularyRaw: '' };
  }
}

export function saveWebVoicePrefs(next: WebVoicePrefs): void {
  try {
    window.localStorage.setItem(STORAGE_LANG_KEY, next.language);
    window.localStorage.setItem(STORAGE_POLISH_KEY, next.polishEnabled ? '1' : '0');
    window.localStorage.setItem(STORAGE_VOCAB_KEY, next.customVocabularyRaw);
  } catch {
    // Ignore storage quota or private-browsing errors.
  }
}

export function resampleLinear(
  samples: Float32Array,
  srcRate: number,
  dstRate: number,
): Float32Array {
  if (samples.length === 0 || srcRate <= 0 || dstRate <= 0 || srcRate === dstRate) {
    return samples;
  }
  const ratio = srcRate / dstRate;
  const outLen = Math.max(1, Math.round(samples.length / ratio));
  const out = new Float32Array(outLen);
  for (let i = 0; i < outLen; i += 1) {
    const pos = i * ratio;
    const idx = Math.floor(pos);
    const frac = pos - idx;
    const a = samples[Math.min(idx, samples.length - 1)];
    const b = samples[Math.min(idx + 1, samples.length - 1)];
    out[i] = a + (b - a) * frac;
  }
  return out;
}

const IS_LITTLE_ENDIAN = new Uint8Array(new Uint16Array([1]).buffer)[0] === 1;

export function encodePcm16WavBuffer(samples: Float32Array, sampleRate = 16000): ArrayBuffer {
  const numChannels = 1;
  const bitsPerSample = 16;
  const dataBytes = samples.length * 2;
  const buf = new ArrayBuffer(44 + dataBytes);
  const view = new DataView(buf);

  const writeStr = (offset: number, s: string) => {
    for (let i = 0; i < s.length; i += 1) {
      view.setUint8(offset + i, s.charCodeAt(i));
    }
  };

  writeStr(0, 'RIFF');
  view.setUint32(4, 36 + dataBytes, true);
  writeStr(8, 'WAVE');
  writeStr(12, 'fmt ');
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true); // PCM
  view.setUint16(22, numChannels, true);
  view.setUint32(24, sampleRate, true);
  view.setUint32(28, sampleRate * numChannels * (bitsPerSample / 8), true);
  view.setUint16(32, numChannels * (bitsPerSample / 8), true);
  view.setUint16(34, bitsPerSample, true);
  writeStr(36, 'data');
  view.setUint32(40, dataBytes, true);

  if (IS_LITTLE_ENDIAN) {
    const out = new Int16Array(buf, 44, samples.length);
    for (let i = 0; i < samples.length; i += 1) {
      const x = samples[i];
      if (x <= -1) out[i] = -32768;
      else if (x >= 1) out[i] = 32767;
      else out[i] = x < 0 ? Math.round(x * 0x8000) : Math.round(x * 0x7fff);
    }
  } else {
    let offset = 44;
    for (let i = 0; i < samples.length; i += 1) {
      const x = samples[i];
      const int16 = x <= -1 ? -32768 : x >= 1 ? 32767 : x < 0 ? Math.round(x * 0x8000) : Math.round(x * 0x7fff);
      view.setInt16(offset, int16, true);
      offset += 2;
    }
  }
  return buf;
}

export function inferAudioFilename(mimeType: string): string {
  const lower = (mimeType || '').toLowerCase();
  if (lower.includes('wav')) return 'dictation.wav';
  if (lower.includes('mp4') || lower.includes('m4a')) return 'dictation.m4a';
  if (lower.includes('ogg')) return 'dictation.ogg';
  if (lower.includes('mpeg') || lower.includes('mp3')) return 'dictation.mp3';
  return 'dictation.webm';
}

export interface VoiceDraftPolishAnchor {
  insertionStartOffset: number;
  rawText: string;
}

/**
 * Safely replaces the exact inserted raw transcript span ONLY if the user has
 * not manually edited, cleared, or sent the draft while AI polish was running.
 */
export function applyVoicePolishReplacement(
  draft: string,
  anchor: VoiceDraftPolishAnchor,
  polishedText: string,
): string | null {
  const cleaned = polishedText.trim();
  if (!cleaned || cleaned === anchor.rawText) return null;
  const start = anchor.insertionStartOffset;
  const end = start + anchor.rawText.length;
  if (start < 0 || end > draft.length) return null;
  if (draft.slice(start, end) !== anchor.rawText) return null;
  return draft.slice(0, start) + cleaned + draft.slice(end);
}

export type VoiceHoldAction =
  | { type: 'none' }
  | { type: 'pressStarted'; pressId: number }
  | { type: 'promotedToHold'; isCancelPending: boolean }
  | { type: 'cancelPendingChanged'; isCancelPending: boolean }
  | { type: 'tapLocked' }
  | { type: 'tapStop' }
  | { type: 'holdEnded'; shouldCancel: boolean }
  | { type: 'cancelled' };

export interface VoiceHoldMachine {
  readonly isPressingOrHolding: boolean;
  readonly isHolding: boolean;
  onPressDown: (canStartHold: boolean) => VoiceHoldAction;
  onMove: (dx: number, dy: number) => VoiceHoldAction;
  onHoldTimerFired: (pressId: number, canPromoteToHold: boolean) => VoiceHoldAction;
  onRelease: () => VoiceHoldAction;
  onInterrupted: () => VoiceHoldAction;
}

export const VOICE_HOLD_DURATION_MS = 200;
export const VOICE_CANCEL_THRESHOLD_PX = 60;
export const VOICE_TAP_SLOP_PX = 24;

export function createVoiceHoldMachine(
  cancelThresholdPx = VOICE_CANCEL_THRESHOLD_PX,
  tapSlopPx = VOICE_TAP_SLOP_PX,
): VoiceHoldMachine {
  type Phase =
    | { kind: 'idle' }
    | { kind: 'pressing'; pressId: number; startedCapture: boolean }
    | { kind: 'holding'; pressId: number; isCancelPending: boolean };

  let phase: Phase = { kind: 'idle' };
  let nextPressId = 0;
  let totalDx = 0;
  let totalDy = 0;
  let maxDist = 0;

  const reset = () => {
    phase = { kind: 'idle' };
    totalDx = 0;
    totalDy = 0;
    maxDist = 0;
  };

  return {
    get isPressingOrHolding() {
      return phase.kind !== 'idle';
    },
    get isHolding() {
      return phase.kind === 'holding';
    },
    onPressDown(canStartHold: boolean): VoiceHoldAction {
      if (phase.kind !== 'idle') return { type: 'none' };
      nextPressId += 1;
      const pid = nextPressId;
      totalDx = 0;
      totalDy = 0;
      maxDist = 0;
      phase = { kind: 'pressing', pressId: pid, startedCapture: canStartHold };
      return canStartHold ? { type: 'pressStarted', pressId: pid } : { type: 'none' };
    },
    onMove(dx: number, dy: number): VoiceHoldAction {
      totalDx = dx;
      totalDy = dy;
      const dist = Math.hypot(dx, dy);
      if (dist > maxDist) maxDist = dist;
      if (phase.kind === 'idle') return { type: 'none' };
      if (phase.kind === 'pressing') {
        if (phase.startedCapture && totalDy < -cancelThresholdPx) {
          phase = { kind: 'holding', pressId: phase.pressId, isCancelPending: true };
          return { type: 'cancelPendingChanged', isCancelPending: true };
        }
        return { type: 'none' };
      }
      const nextCancel = totalDy < -cancelThresholdPx;
      if (nextCancel !== phase.isCancelPending) {
        phase = { kind: 'holding', pressId: phase.pressId, isCancelPending: nextCancel };
        return { type: 'cancelPendingChanged', isCancelPending: nextCancel };
      }
      return { type: 'none' };
    },
    onHoldTimerFired(pressId: number, canPromoteToHold: boolean): VoiceHoldAction {
      if (phase.kind !== 'pressing' || phase.pressId !== pressId || !phase.startedCapture) {
        return { type: 'none' };
      }
      if (!canPromoteToHold) {
        phase = { kind: 'pressing', pressId: phase.pressId, startedCapture: false };
        return { type: 'none' };
      }
      const isCancel = totalDy < -cancelThresholdPx;
      phase = { kind: 'holding', pressId: phase.pressId, isCancelPending: isCancel };
      return { type: 'promotedToHold', isCancelPending: isCancel };
    },
    onRelease(): VoiceHoldAction {
      const cur = phase;
      const moved = maxDist;
      const finalDy = totalDy;
      reset();
      if (cur.kind === 'idle') return { type: 'none' };
      if (cur.kind === 'pressing') {
        if (cur.startedCapture) {
          if (finalDy < -cancelThresholdPx) return { type: 'holdEnded', shouldCancel: true };
          if (moved <= tapSlopPx) return { type: 'tapLocked' };
          return { type: 'holdEnded', shouldCancel: false };
        }
        return moved <= tapSlopPx ? { type: 'tapStop' } : { type: 'cancelled' };
      }
      return { type: 'holdEnded', shouldCancel: finalDy < -cancelThresholdPx };
    },
    onInterrupted(): VoiceHoldAction {
      const cur = phase;
      reset();
      if (cur.kind === 'idle') return { type: 'none' };
      if (cur.kind === 'pressing') {
        return cur.startedCapture ? { type: 'holdEnded', shouldCancel: true } : { type: 'cancelled' };
      }
      return { type: 'holdEnded', shouldCancel: true };
    },
  };
}

export async function blobToWav16kHz(
  rawBlob: Blob,
): Promise<{ blob: Blob; filename: string }> {
  if (typeof AudioContext === 'undefined' && typeof (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext === 'undefined') {
    return { blob: rawBlob, filename: inferAudioFilename(rawBlob.type) };
  }
  const AudioCtx =
    typeof AudioContext !== 'undefined'
      ? AudioContext
      : (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
  let ctx: AudioContext | null = null;
  try {
    ctx = new AudioCtx();
    const arrayBuf = await rawBlob.arrayBuffer();
    const decoded = await ctx.decodeAudioData(arrayBuf);
    const channels = decoded.numberOfChannels;
    let mono: Float32Array;
    if (channels <= 1) {
      mono = decoded.getChannelData(0);
    } else {
      const len = decoded.length;
      const invCh = 1 / channels;
      mono = new Float32Array(len);
      const ch0 = decoded.getChannelData(0);
      for (let i = 0; i < len; i += 1) {
        mono[i] = ch0[i] * invCh;
      }
      for (let ch = 1; ch < channels; ch += 1) {
        const data = decoded.getChannelData(ch);
        for (let i = 0; i < len; i += 1) {
          mono[i] += data[i] * invCh;
        }
      }
    }
    const resampled = resampleLinear(mono, decoded.sampleRate, 16000);
    const wavBuf = encodePcm16WavBuffer(resampled, 16000);
    return {
      blob: new Blob([wavBuf], { type: 'audio/wav' }),
      filename: 'dictation.wav',
    };
  } catch {
    return { blob: rawBlob, filename: inferAudioFilename(rawBlob.type) };
  } finally {
    if (ctx) {
      void ctx.close().catch(() => {});
    }
  }
}

export type VoiceASRErrorKind =
  | 'host_offline'
  | 'timeout'
  | 'network'
  | 'audio_too_large'
  | 'not_configured'
  | 'no_speech'
  | 'permission'
  | 'generic';

export function classifyVoiceASRError(err: unknown): VoiceASRErrorKind {
  if (!err) return 'generic';
  const obj = err as { code?: unknown; status?: unknown; name?: unknown; message?: unknown };
  const code = typeof obj.code === 'string' ? obj.code.trim().toLowerCase() : '';
  const status = typeof obj.status === 'number' ? obj.status : 0;
  const name = typeof obj.name === 'string' ? obj.name.trim() : '';
  const msg = typeof obj.message === 'string' ? obj.message.trim().toLowerCase() : '';

  if (code === 'voice_asr_host_offline' || status === 503) return 'host_offline';
  if (code === 'voice_asr_timeout' || status === 408 || status === 504 || name === 'TimeoutError') return 'timeout';
  if (code === 'voice_asr_not_configured') return 'not_configured';
  if (code === 'voice_asr_audio_too_large' || status === 413) return 'audio_too_large';
  if (code === 'voice_asr_audio_empty' || msg.includes('no speech')) return 'no_speech';
  if (name === 'NotAllowedError' || name === 'PermissionDeniedError' || code === 'permission_denied') return 'permission';
  if (
    status === 502 ||
    code === 'tunnel_timeout' ||
    code === 'tunnel_unreachable' ||
    code === 'tunnel_transient' ||
    msg.includes('failed to fetch') ||
    msg.includes('networkerror') ||
    msg.includes('network error') ||
    msg.includes('load failed') ||
    msg.includes('offline')
  ) {
    return 'network';
  }
  if (msg.includes('timed out') || msg.includes('timeout')) return 'timeout';
  return 'generic';
}

export function isOfflineOrTimeoutVoiceError(kind: VoiceASRErrorKind): boolean {
  return kind === 'host_offline' || kind === 'timeout' || kind === 'network' || kind === 'not_configured';
}

export function voiceASRErrorI18nKey(kind: VoiceASRErrorKind): string {
  switch (kind) {
    case 'host_offline':
      return 'voiceErrHostOffline';
    case 'timeout':
      return 'voiceErrTimeout';
    case 'network':
      return 'voiceErrNetwork';
    case 'audio_too_large':
      return 'voiceErrAudioTooLarge';
    case 'not_configured':
      return 'voiceAsrNotConfigured';
    case 'no_speech':
      return 'voiceNoSpeechDetected';
    case 'permission':
      return 'voicePermissionRequired';
    default:
      return 'voiceErrGeneric';
  }
}

export function formatVoiceDuration(durationSec: number): string {
  const rounded = Math.max(1, Math.round(Number.isFinite(durationSec) ? durationSec : 1));
  if (rounded < 60) return `${rounded}s`;
  const mins = Math.floor(rounded / 60);
  const secs = rounded % 60;
  return `${mins}:${String(secs).padStart(2, '0')}`;
}

export function estimateWavDurationSec(blob: Blob, fallbackSec = 1): number {
  if (blob.type.toLowerCase().includes('wav') && blob.size > 44) {
    // 16 kHz mono 16-bit PCM = 32,000 bytes/sec
    return Math.max(0.5, (blob.size - 44) / 32000);
  }
  return Math.max(0.5, fallbackSec);
}

export interface PendingVoiceRecording {
  id: string;
  blob: Blob;
  filename: string;
  durationSec: number;
  language: WebVoiceLanguage;
  hotwords: string[];
  createdAt: number;
  errorKind: VoiceASRErrorKind;
}

export interface PendingVoiceRecordingMeta {
  id: string;
  durationSec: number;
  errorKind: VoiceASRErrorKind;
  createdAt: number;
}

export const PENDING_VOICE_MAX_AGE_MS = 24 * 60 * 60 * 1000;
const PENDING_VOICE_DB_NAME = 'pebble-voice-pending';
const PENDING_VOICE_STORE_NAME = 'recordings';
const PENDING_VOICE_SINGLETON_KEY = 'latest';

function openPendingVoiceDB(): Promise<IDBDatabase | null> {
  if (typeof indexedDB === 'undefined') return Promise.resolve(null);
  return new Promise((resolve) => {
    try {
      const req = indexedDB.open(PENDING_VOICE_DB_NAME, 1);
      req.onupgradeneeded = () => {
        const db = req.result;
        if (!db.objectStoreNames.contains(PENDING_VOICE_STORE_NAME)) {
          db.createObjectStore(PENDING_VOICE_STORE_NAME);
        }
      };
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => resolve(null);
    } catch {
      resolve(null);
    }
  });
}

export async function persistPendingVoiceRecording(rec: PendingVoiceRecording): Promise<void> {
  const db = await openPendingVoiceDB();
  if (!db) return;
  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(PENDING_VOICE_STORE_NAME, 'readwrite');
      tx.objectStore(PENDING_VOICE_STORE_NAME).put(rec, PENDING_VOICE_SINGLETON_KEY);
      tx.oncomplete = () => {
        db.close();
        resolve();
      };
      tx.onerror = () => {
        db.close();
        resolve();
      };
    } catch {
      db.close();
      resolve();
    }
  });
}

export async function clearPersistedPendingVoiceRecording(): Promise<void> {
  const db = await openPendingVoiceDB();
  if (!db) return;
  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(PENDING_VOICE_STORE_NAME, 'readwrite');
      tx.objectStore(PENDING_VOICE_STORE_NAME).delete(PENDING_VOICE_SINGLETON_KEY);
      tx.oncomplete = () => {
        db.close();
        resolve();
      };
      tx.onerror = () => {
        db.close();
        resolve();
      };
    } catch {
      db.close();
      resolve();
    }
  });
}

export async function loadPersistedPendingVoiceRecording(
  nowMs = Date.now(),
): Promise<PendingVoiceRecording | null> {
  const db = await openPendingVoiceDB();
  if (!db) return null;
  const rec = await new Promise<PendingVoiceRecording | null>((resolve) => {
    try {
      const tx = db.transaction(PENDING_VOICE_STORE_NAME, 'readonly');
      const req = tx.objectStore(PENDING_VOICE_STORE_NAME).get(PENDING_VOICE_SINGLETON_KEY);
      req.onsuccess = () => {
        db.close();
        resolve((req.result as PendingVoiceRecording | undefined) ?? null);
      };
      req.onerror = () => {
        db.close();
        resolve(null);
      };
    } catch {
      db.close();
      resolve(null);
    }
  });
  if (!rec || !(rec.blob instanceof Blob) || rec.blob.size === 0) {
    return null;
  }
  if (nowMs - rec.createdAt > PENDING_VOICE_MAX_AGE_MS) {
    await clearPersistedPendingVoiceRecording();
    return null;
  }
  return rec;
}

export interface PendingVoiceStore {
  get: (nowMs?: number) => PendingVoiceRecording | null;
  save: (rec: PendingVoiceRecording) => void;
  clear: () => void;
}

export function createPendingVoiceMemoryStore(): PendingVoiceStore {
  let current: PendingVoiceRecording | null = null;
  return {
    get(nowMs = Date.now()) {
      if (!current) return null;
      if (nowMs - current.createdAt > PENDING_VOICE_MAX_AGE_MS) {
        current = null;
        return null;
      }
      return current;
    },
    save(rec: PendingVoiceRecording) {
      current = rec;
    },
    clear() {
      current = null;
    },
  };
}
