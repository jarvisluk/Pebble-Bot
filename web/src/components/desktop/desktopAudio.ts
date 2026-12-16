export const DESKTOP_AUDIO_HEADER_SIZE = 16;
export const DESKTOP_AUDIO_VERSION = 2;
export const DESKTOP_AUDIO_CODEC_PCM16LE = 1;

export interface DesktopAudioFrame {
  ver: number;
  codec: number;
  channels: number;
  sampleRate: number;
  ptsUs: number;
  ptsUsBigInt: bigint;
  samples: Int16Array;
  frameCount: number;
}

export function buildDesktopAudioWsUrl(
  target: string,
  loc?: { protocol: string; host: string },
  proto = 2
): string {
  const protocol = loc?.protocol ?? (typeof window !== 'undefined' ? window.location.protocol : 'http:');
  const host = loc?.host ?? (typeof window !== 'undefined' ? window.location.host : 'localhost');
  const wsProto = protocol === 'https:' ? 'wss:' : 'ws:';
  const params = new URLSearchParams({ target, proto: String(proto) });
  return `${wsProto}//${host}/api/desktop/v2/audio/ws?${params.toString()}`;
}

export function parseDesktopAudioFrame(input: ArrayBuffer | Uint8Array): DesktopAudioFrame | null {
  const bytes = input instanceof Uint8Array ? input : new Uint8Array(input);
  if (bytes.byteLength < DESKTOP_AUDIO_HEADER_SIZE) return null;
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const ver = view.getUint8(0);
  if (ver !== DESKTOP_AUDIO_VERSION) return null;
  const codec = view.getUint8(1);
  if (codec !== DESKTOP_AUDIO_CODEC_PCM16LE) return null;
  const channels = view.getUint8(2);
  if (channels < 1 || channels > 8) return null;
  const sampleRate = view.getUint32(4, false);
  if (sampleRate < 8000 || sampleRate > 192000) return null;
  const ptsUsBigInt = view.getBigUint64(8, false);
  const ptsUs = Number(ptsUsBigInt);
  const payloadBytes = bytes.byteLength - DESKTOP_AUDIO_HEADER_SIZE;
  const totalInt16 = Math.floor(payloadBytes / 2);
  const frameCount = Math.floor(totalInt16 / channels);
  const alignedSamples = frameCount * channels;
  const samples = new Int16Array(alignedSamples);
  for (let i = 0; i < alignedSamples; i++) {
    samples[i] = view.getInt16(DESKTOP_AUDIO_HEADER_SIZE + i * 2, true);
  }
  return {
    ver,
    codec,
    channels,
    sampleRate,
    ptsUs,
    ptsUsBigInt,
    samples,
    frameCount,
  };
}

export function encodeDesktopAudioFrame(opts: {
  channels: number;
  sampleRate: number;
  ptsUs?: number;
  ptsUsBigInt?: bigint;
  samples: Int16Array;
  ver?: number;
  codec?: number;
}): Uint8Array {
  const payloadBytes = opts.samples.length * 2;
  const out = new Uint8Array(DESKTOP_AUDIO_HEADER_SIZE + payloadBytes);
  const view = new DataView(out.buffer);
  view.setUint8(0, opts.ver ?? DESKTOP_AUDIO_VERSION);
  view.setUint8(1, opts.codec ?? DESKTOP_AUDIO_CODEC_PCM16LE);
  view.setUint8(2, opts.channels);
  view.setUint8(3, 0);
  view.setUint32(4, opts.sampleRate, false);
  view.setBigUint64(8, opts.ptsUsBigInt ?? BigInt(Math.max(0, Math.trunc(opts.ptsUs ?? 0))), false);
  for (let i = 0; i < opts.samples.length; i++) {
    view.setInt16(DESKTOP_AUDIO_HEADER_SIZE + i * 2, opts.samples[i], true);
  }
  return out;
}

export function deinterleavePcm16ToFloat32(samples: Int16Array, channels: number): Float32Array<ArrayBuffer>[] {
  const safeChannels = Math.max(1, Math.trunc(channels));
  const frames = Math.floor(samples.length / safeChannels);
  const out: Float32Array<ArrayBuffer>[] = [];
  for (let ch = 0; ch < safeChannels; ch++) {
    out.push(new Float32Array(frames));
  }
  for (let f = 0; f < frames; f++) {
    const base = f * safeChannels;
    for (let ch = 0; ch < safeChannels; ch++) {
      out[ch][f] = samples[base + ch] / 32768;
    }
  }
  return out;
}
