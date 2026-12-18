export const DESKTOP_AUDIO_HEADER_SIZE = 16;
export const DESKTOP_AUDIO_VERSION = 2;
export const DESKTOP_AUDIO_CODEC_PCM16LE = 1;

const IS_LITTLE_ENDIAN = new Uint8Array(new Uint16Array([1]).buffer)[0] === 1;
const INV_32768 = 1 / 32768;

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

export interface ParseDesktopAudioFrameOptions {
  /**
   * When true, returns a zero-copy Int16Array view over the input buffer on
   * little-endian hosts whenever the payload offset is 2-byte aligned.
   * Only enable when the caller will not mutate or reuse the input buffer.
   */
  zeroCopy?: boolean;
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

class ParsedDesktopAudioFrame implements DesktopAudioFrame {
  readonly ver: number;
  readonly codec: number;
  readonly channels: number;
  readonly sampleRate: number;
  readonly ptsUs: number;
  readonly samples: Int16Array;
  readonly frameCount: number;
  private readonly _ptsHi: number;
  private readonly _ptsLo: number;

  constructor(
    ver: number,
    codec: number,
    channels: number,
    sampleRate: number,
    ptsHi: number,
    ptsLo: number,
    samples: Int16Array,
    frameCount: number
  ) {
    this.ver = ver;
    this.codec = codec;
    this.channels = channels;
    this.sampleRate = sampleRate;
    this._ptsHi = ptsHi;
    this._ptsLo = ptsLo;
    this.ptsUs = ptsHi * 4294967296 + ptsLo;
    this.samples = samples;
    this.frameCount = frameCount;
  }

  get ptsUsBigInt(): bigint {
    return (BigInt(this._ptsHi) << 32n) | BigInt(this._ptsLo);
  }
}

export function parseDesktopAudioFrame(
  input: ArrayBuffer | Uint8Array,
  opts?: ParseDesktopAudioFrameOptions
): DesktopAudioFrame | null {
  const bytes = input instanceof Uint8Array ? input : new Uint8Array(input);
  const byteLen = bytes.byteLength;
  if (byteLen < DESKTOP_AUDIO_HEADER_SIZE) return null;
  const ver = bytes[0];
  if (ver !== DESKTOP_AUDIO_VERSION) return null;
  const codec = bytes[1];
  if (codec !== DESKTOP_AUDIO_CODEC_PCM16LE) return null;
  const channels = bytes[2];
  if (channels < 1 || channels > 8) return null;
  const sampleRate =
    ((bytes[4] << 24) | (bytes[5] << 16) | (bytes[6] << 8) | bytes[7]) >>> 0;
  if (sampleRate < 8000 || sampleRate > 192000) return null;
  const ptsHi = ((bytes[8] << 24) | (bytes[9] << 16) | (bytes[10] << 8) | bytes[11]) >>> 0;
  const ptsLo = ((bytes[12] << 24) | (bytes[13] << 16) | (bytes[14] << 8) | bytes[15]) >>> 0;
  const payloadBytes = byteLen - DESKTOP_AUDIO_HEADER_SIZE;
  const totalInt16 = payloadBytes >> 1;
  const frameCount = Math.floor(totalInt16 / channels);
  const alignedSamples = frameCount * channels;
  let samples: Int16Array;
  if (alignedSamples === 0) {
    samples = new Int16Array(0);
  } else if (opts?.zeroCopy && IS_LITTLE_ENDIAN && ((bytes.byteOffset + DESKTOP_AUDIO_HEADER_SIZE) & 1) === 0) {
    samples = new Int16Array(bytes.buffer, bytes.byteOffset + DESKTOP_AUDIO_HEADER_SIZE, alignedSamples);
  } else {
    samples = new Int16Array(alignedSamples);
    const alignedBytes = alignedSamples * 2;
    if (IS_LITTLE_ENDIAN) {
      new Uint8Array(samples.buffer).set(
        bytes.subarray(DESKTOP_AUDIO_HEADER_SIZE, DESKTOP_AUDIO_HEADER_SIZE + alignedBytes)
      );
    } else {
      for (let i = 0, off = DESKTOP_AUDIO_HEADER_SIZE; i < alignedSamples; i += 1, off += 2) {
        const u = bytes[off] | (bytes[off + 1] << 8);
        samples[i] = u >= 0x8000 ? u - 0x10000 : u;
      }
    }
  }
  return new ParsedDesktopAudioFrame(
    ver,
    codec,
    channels,
    sampleRate,
    ptsHi,
    ptsLo,
    samples,
    frameCount
  );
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
  const sampleCount = opts.samples.length;
  const payloadBytes = sampleCount * 2;
  const out = new Uint8Array(DESKTOP_AUDIO_HEADER_SIZE + payloadBytes);
  out[0] = (opts.ver ?? DESKTOP_AUDIO_VERSION) & 0xff;
  out[1] = (opts.codec ?? DESKTOP_AUDIO_CODEC_PCM16LE) & 0xff;
  out[2] = opts.channels & 0xff;
  out[3] = 0;
  const sr = opts.sampleRate >>> 0;
  out[4] = (sr >>> 24) & 0xff;
  out[5] = (sr >>> 16) & 0xff;
  out[6] = (sr >>> 8) & 0xff;
  out[7] = sr & 0xff;
  let ptsHi: number;
  let ptsLo: number;
  if (opts.ptsUsBigInt !== undefined) {
    ptsHi = Number((opts.ptsUsBigInt >> 32n) & 0xffffffffn);
    ptsLo = Number(opts.ptsUsBigInt & 0xffffffffn);
  } else {
    const pts = Math.max(0, Math.trunc(opts.ptsUs ?? 0));
    ptsHi = Math.floor(pts / 4294967296) >>> 0;
    ptsLo = pts >>> 0;
  }
  out[8] = (ptsHi >>> 24) & 0xff;
  out[9] = (ptsHi >>> 16) & 0xff;
  out[10] = (ptsHi >>> 8) & 0xff;
  out[11] = ptsHi & 0xff;
  out[12] = (ptsLo >>> 24) & 0xff;
  out[13] = (ptsLo >>> 16) & 0xff;
  out[14] = (ptsLo >>> 8) & 0xff;
  out[15] = ptsLo & 0xff;

  if (sampleCount > 0) {
    if (IS_LITTLE_ENDIAN) {
      out.set(
        new Uint8Array(opts.samples.buffer, opts.samples.byteOffset, payloadBytes),
        DESKTOP_AUDIO_HEADER_SIZE
      );
    } else {
      for (let i = 0, off = DESKTOP_AUDIO_HEADER_SIZE; i < sampleCount; i += 1, off += 2) {
        const v = opts.samples[i];
        out[off] = v & 0xff;
        out[off + 1] = (v >> 8) & 0xff;
      }
    }
  }
  return out;
}

/**
 * Deinterleaves PCM16 samples directly into caller-provided Float32Array channel
 * buffers (such as AudioBuffer.getChannelData(ch)), avoiding per-packet temporary
 * allocations and extra copyToChannel() passes. Returns the number of frames written.
 */
export function deinterleavePcm16Into(
  samples: Int16Array,
  channels: number,
  targets: readonly Float32Array[]
): number {
  const safeChannels = Math.max(1, Math.trunc(channels));
  let frames = Math.floor(samples.length / safeChannels);
  if (frames <= 0 || targets.length < safeChannels) return 0;
  for (let ch = 0; ch < safeChannels; ch += 1) {
    if (targets[ch].length < frames) frames = targets[ch].length;
  }
  if (frames <= 0) return 0;
  if (safeChannels === 2) {
    const ch0 = targets[0];
    const ch1 = targets[1];
    for (let f = 0, s = 0; f < frames; f += 1, s += 2) {
      ch0[f] = samples[s] * INV_32768;
      ch1[f] = samples[s + 1] * INV_32768;
    }
    return frames;
  }
  if (safeChannels === 1) {
    const ch0 = targets[0];
    for (let f = 0; f < frames; f += 1) {
      ch0[f] = samples[f] * INV_32768;
    }
    return frames;
  }
  for (let f = 0, base = 0; f < frames; f += 1, base += safeChannels) {
    for (let ch = 0; ch < safeChannels; ch += 1) {
      targets[ch][f] = samples[base + ch] * INV_32768;
    }
  }
  return frames;
}

export function deinterleavePcm16ToFloat32(samples: Int16Array, channels: number): Float32Array<ArrayBuffer>[] {
  const safeChannels = Math.max(1, Math.trunc(channels));
  const frames = Math.floor(samples.length / safeChannels);
  const out: Float32Array<ArrayBuffer>[] = new Array(safeChannels);
  for (let ch = 0; ch < safeChannels; ch += 1) {
    out[ch] = new Float32Array(frames);
  }
  deinterleavePcm16Into(samples, safeChannels, out);
  return out;
}
