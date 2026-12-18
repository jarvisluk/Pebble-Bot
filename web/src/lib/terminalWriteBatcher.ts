// GENERATED FROM pebble-kit/sdk/web/terminalWriteBatcher.ts
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-web-desktop.sh to update.

export interface TerminalWriteScheduler {
  schedule: (cb: () => void) => number;
  cancel: (handle: number) => void;
}

export interface TerminalWriteBatcherOptions {
  /** Maximum queued bytes before flushing synchronously to bound memory. Default: 256 KiB. */
  maxBatchBytes?: number;
  /** Optional custom frame/timer scheduler (defaults to requestAnimationFrame / setTimeout). */
  scheduler?: TerminalWriteScheduler;
}

const DEFAULT_MAX_BATCH_BYTES = 256 * 1024;

function createDefaultScheduler(): TerminalWriteScheduler {
  if (
    typeof window !== 'undefined' &&
    typeof window.requestAnimationFrame === 'function' &&
    typeof window.cancelAnimationFrame === 'function'
  ) {
    return {
      schedule: (cb) => window.requestAnimationFrame(cb),
      cancel: (id) => window.cancelAnimationFrame(id),
    };
  }
  return {
    schedule: (cb) => Number(setTimeout(cb, 16)),
    cancel: (id) => clearTimeout(id),
  };
}

/**
 * Decodes a base64 string into a Uint8Array. Uses native Uint8Array.fromBase64
 * when available in modern runtimes, falling back to atob + charCodeAt loop.
 */
const EMPTY_BYTES = new Uint8Array(0);
const NATIVE_FROM_BASE64: ((input: string) => Uint8Array) | undefined =
  typeof (Uint8Array as unknown as { fromBase64?: (input: string) => Uint8Array }).fromBase64 === 'function'
    ? (Uint8Array as unknown as { fromBase64: (input: string) => Uint8Array }).fromBase64.bind(Uint8Array)
    : undefined;

export function decodeBase64Bytes(b64: string): Uint8Array {
  if (!b64) return EMPTY_BYTES;
  if (NATIVE_FROM_BASE64 !== undefined) {
    try {
      return NATIVE_FROM_BASE64(b64);
    } catch {
      // Fall back to atob for any non-standard padding/whitespace.
    }
  }
  const bin = atob(b64);
  const len = bin.length;
  const bytes = new Uint8Array(len);
  for (let i = 0; i < len; i += 1) {
    bytes[i] = bin.charCodeAt(i);
  }
  return bytes;
}

/**
 * Coalesces bursts of incoming terminal output chunks into a single Uint8Array
 * write per animation frame (or immediately when queued bytes reach maxBatchBytes).
 * This avoids calling xterm.js `write()` hundreds of times per frame during heavy PTY output.
 */
export class TerminalWriteBatcher {
  private readonly writeFn: (chunk: Uint8Array) => void;
  private readonly maxBatchBytes: number;
  private readonly scheduler: TerminalWriteScheduler;
  private chunks: Uint8Array[] = [];
  private queuedBytes = 0;
  private scheduledHandle: number | null = null;
  private disposed = false;
  private readonly onScheduledFlush = (): void => {
    this.scheduledHandle = null;
    this.flushNow();
  };

  constructor(writeFn: (chunk: Uint8Array) => void, opts?: TerminalWriteBatcherOptions) {
    this.writeFn = writeFn;
    this.maxBatchBytes = Math.max(1024, opts?.maxBatchBytes ?? DEFAULT_MAX_BATCH_BYTES);
    this.scheduler = opts?.scheduler ?? createDefaultScheduler();
  }

  get pendingBytes(): number {
    return this.queuedBytes;
  }

  get pendingChunks(): number {
    return this.chunks.length;
  }

  enqueue(chunk: Uint8Array): void {
    if (this.disposed || chunk.byteLength === 0) return;
    this.chunks.push(chunk);
    this.queuedBytes += chunk.byteLength;
    if (this.queuedBytes >= this.maxBatchBytes) {
      this.flushNow();
      return;
    }
    if (this.scheduledHandle === null) {
      this.scheduledHandle = this.scheduler.schedule(this.onScheduledFlush);
    }
  }

  flushNow(): void {
    if (this.scheduledHandle !== null) {
      this.scheduler.cancel(this.scheduledHandle);
      this.scheduledHandle = null;
    }
    const count = this.chunks.length;
    if (count === 0) return;
    let payload: Uint8Array;
    if (count === 1) {
      payload = this.chunks[0];
    } else {
      payload = new Uint8Array(this.queuedBytes);
      let offset = 0;
      for (let i = 0; i < count; i += 1) {
        const part = this.chunks[i];
        payload.set(part, offset);
        offset += part.byteLength;
      }
    }
    this.chunks.length = 0;
    this.queuedBytes = 0;
    if (!this.disposed) {
      this.writeFn(payload);
    }
  }

  reset(): void {
    if (this.scheduledHandle !== null) {
      this.scheduler.cancel(this.scheduledHandle);
      this.scheduledHandle = null;
    }
    this.chunks.length = 0;
    this.queuedBytes = 0;
  }

  dispose(): void {
    this.disposed = true;
    this.reset();
  }
}
