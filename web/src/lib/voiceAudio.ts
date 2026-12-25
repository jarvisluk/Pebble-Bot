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

  let offset = 44;
  for (let i = 0; i < samples.length; i += 1) {
    const clamped = Math.max(-1, Math.min(1, samples[i]));
    const int16 = clamped < 0 ? Math.round(clamped * 0x8000) : Math.round(clamped * 0x7fff);
    view.setInt16(offset, int16, true);
    offset += 2;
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
    const decoded = await ctx.decodeAudioData(arrayBuf.slice(0));
    const channels = decoded.numberOfChannels;
    const len = decoded.length;
    const mono = new Float32Array(len);
    if (channels <= 1) {
      mono.set(decoded.getChannelData(0));
    } else {
      for (let ch = 0; ch < channels; ch += 1) {
        const data = decoded.getChannelData(ch);
        for (let i = 0; i < len; i += 1) {
          mono[i] += data[i] / channels;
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
