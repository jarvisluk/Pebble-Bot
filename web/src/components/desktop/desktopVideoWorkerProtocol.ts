import {
  extractAvcCodecFromAnnexB,
  type DesktopFrameMetricsPayload,
  type DesktopWorkerCapabilities,
  type DesktopWorkerStats,
  type DesktopWorkerToMainMessage,
  type MainToDesktopWorkerMessage,
} from './desktopVideoWorkerCore.ts';

export {
  extractAvcCodecFromAnnexB,
  type DesktopFrameMetricsPayload,
  type DesktopWorkerCapabilities,
  type DesktopWorkerStats,
  type DesktopWorkerToMainMessage,
  type MainToDesktopWorkerMessage,
};

export interface DesktopWorkerEnvCheck {
  hasWorker: boolean;
  hasOffscreenCanvas: boolean;
  hasTransferControl: boolean;
}

export function detectOffscreenWorkerEnv(canvas: { transferControlToOffscreen?: unknown } | null): DesktopWorkerEnvCheck {
  const hasWorker = typeof Worker !== 'undefined';
  const hasOffscreenCanvas = typeof OffscreenCanvas !== 'undefined';
  const hasTransferControl = Boolean(canvas && typeof canvas.transferControlToOffscreen === 'function');
  return { hasWorker, hasOffscreenCanvas, hasTransferControl };
}

export function workerSupportsDecodeCodec(
  caps: DesktopWorkerCapabilities,
  codec: 'hevc' | 'h264' | 'jpeg'
): boolean {
  if (!caps.hasOffscreen2d) return false;
  if (codec === 'jpeg') return caps.hasCreateImageBitmap;
  return caps.hasVideoDecoder;
}

export interface WorkerLike {
  postMessage(message: unknown, transfer?: Transferable[]): void;
  terminate(): void;
  onmessage: ((ev: MessageEvent) => unknown) | null;
  onerror: ((ev: ErrorEvent) => unknown) | null;
}

export interface TransferableCanvasLike {
  transferControlToOffscreen?: () => OffscreenCanvas;
}

export type CanvasHostState = 'probing' | 'ready' | 'failed';

export interface DesktopWorkerSessionListener {
  onMessage: (msg: DesktopWorkerToMainMessage) => void;
  onFallback: (reason: string) => void;
}

interface PendingDrawJpeg {
  resolve: (res: { width: number; height: number }) => void;
  reject: (err: Error) => void;
}

export class DesktopCanvasWorkerHost {
  state: CanvasHostState = 'probing';
  caps: DesktopWorkerCapabilities | null = null;
  transferred = false;
  private worker: WorkerLike | null = null;
  private canvas: TransferableCanvasLike;
  private nextSessionId = 1;
  private nextDrawReqId = 1;
  private activeSessionId = 0;
  private activeListener: DesktopWorkerSessionListener | null = null;
  private readyWaiters: Array<(ok: boolean) => void> = [];
  private pendingDraws = new Map<number, PendingDrawJpeg>();
  private disposed = false;

  constructor(canvas: TransferableCanvasLike, createWorker: () => WorkerLike) {
    this.canvas = canvas;
    try {
      const worker = createWorker();
      this.worker = worker;
      worker.onmessage = (ev) => this.handleWorkerMessage(ev.data as DesktopWorkerToMainMessage);
      worker.onerror = () => this.failHost('Desktop video worker error');
    } catch (err) {
      this.failHost(err instanceof Error ? err.message : 'Failed to create desktop video worker');
    }
  }

  private handleWorkerMessage(msg: DesktopWorkerToMainMessage): void {
    if (this.disposed || !msg || typeof msg !== 'object') return;
    if (msg.type === 'ready') {
      this.caps = {
        hasVideoDecoder: Boolean(msg.hasVideoDecoder),
        hasCreateImageBitmap: Boolean(msg.hasCreateImageBitmap),
        hasOffscreen2d: Boolean(msg.hasOffscreen2d),
      };
      if (!this.caps.hasOffscreen2d) {
        this.failHost('OffscreenCanvas 2D context unavailable in worker');
        return;
      }
      this.state = 'ready';
      const waiters = this.readyWaiters;
      this.readyWaiters = [];
      for (const fn of waiters) fn(true);
      return;
    }

    if (msg.type === 'draw_jpeg_done') {
      const pending = this.pendingDraws.get(msg.reqId);
      if (!pending) return;
      this.pendingDraws.delete(msg.reqId);
      if (msg.ok) {
        pending.resolve({ width: msg.width || 0, height: msg.height || 0 });
      } else {
        pending.reject(new Error(msg.error || 'Offscreen JPEG draw failed'));
      }
      return;
    }

    if (msg.sessionId !== this.activeSessionId) return;
    this.activeListener?.onMessage(msg);
  }

  private failHost(reason: string): void {
    if (this.state === 'failed') return;
    this.state = 'failed';
    const w = this.worker;
    this.worker = null;
    if (w) {
      w.onmessage = null;
      w.onerror = null;
      try {
        w.terminate();
      } catch {}
    }
    const waiters = this.readyWaiters;
    this.readyWaiters = [];
    for (const fn of waiters) fn(false);
    for (const [, p] of this.pendingDraws) {
      p.reject(new Error(reason));
    }
    this.pendingDraws.clear();
    const listener = this.activeListener;
    this.activeListener = null;
    this.activeSessionId = 0;
    listener?.onFallback(reason);
  }

  whenReady(cb: (ok: boolean) => void): void {
    if (this.state === 'ready') {
      cb(true);
      return;
    }
    if (this.state === 'failed') {
      cb(false);
      return;
    }
    this.readyWaiters.push(cb);
  }

  canHandleCodec(codec: 'hevc' | 'h264' | 'jpeg'): boolean {
    if (this.state !== 'ready' || !this.caps) return false;
    return workerSupportsDecodeCodec(this.caps, codec);
  }

  ensureCanvasTransferred(): boolean {
    if (this.disposed || this.state !== 'ready' || !this.worker) return false;
    if (this.transferred) return true;
    try {
      if (typeof this.canvas.transferControlToOffscreen !== 'function') {
        this.failHost('transferControlToOffscreen unavailable');
        return false;
      }
      const offscreen = this.canvas.transferControlToOffscreen();
      this.transferred = true;
      this.worker.postMessage(
        { type: 'attach_canvas', canvas: offscreen } satisfies MainToDesktopWorkerMessage,
        [offscreen as unknown as Transferable]
      );
      return true;
    } catch (err) {
      this.failHost(err instanceof Error ? err.message : 'transferControlToOffscreen failed');
      return false;
    }
  }

  allocSession(listener: DesktopWorkerSessionListener): number {
    if (this.activeSessionId > 0 && this.worker && this.state === 'ready') {
      try {
        this.worker.postMessage({ type: 'stop_session', sessionId: this.activeSessionId } satisfies MainToDesktopWorkerMessage);
      } catch {}
    }
    const sid = this.nextSessionId++;
    this.activeSessionId = sid;
    this.activeListener = listener;
    return sid;
  }

  post(msg: MainToDesktopWorkerMessage, transfer?: Transferable[]): boolean {
    if (this.disposed || this.state !== 'ready' || !this.worker) return false;
    try {
      if (transfer && transfer.length > 0) {
        this.worker.postMessage(msg, transfer);
      } else {
        this.worker.postMessage(msg);
      }
      return true;
    } catch {
      this.failHost('Failed to post message to desktop video worker');
      return false;
    }
  }

  stopSession(sessionId: number): void {
    if (this.activeSessionId === sessionId) {
      this.activeListener = null;
      this.activeSessionId = 0;
    }
    if (this.worker && this.state === 'ready') {
      try {
        this.worker.postMessage({ type: 'stop_session', sessionId } satisfies MainToDesktopWorkerMessage);
      } catch {}
    }
  }

  drawJpegBuffer(buf: ArrayBuffer): Promise<{ width: number; height: number }> {
    return new Promise((resolve, reject) => {
      if (this.disposed || this.state !== 'ready' || !this.worker) {
        reject(new Error('Desktop video worker unavailable'));
        return;
      }
      const reqId = this.nextDrawReqId++;
      this.pendingDraws.set(reqId, { resolve, reject });
      try {
        this.worker.postMessage({ type: 'draw_jpeg', reqId, buf } satisfies MainToDesktopWorkerMessage, [buf]);
      } catch (err) {
        this.pendingDraws.delete(reqId);
        reject(err instanceof Error ? err : new Error('Failed to post JPEG buffer to worker'));
      }
    });
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.state = 'failed';
    const w = this.worker;
    this.worker = null;
    if (w) {
      w.onmessage = null;
      w.onerror = null;
      try {
        w.terminate();
      } catch {}
    }
    this.readyWaiters = [];
    for (const [, p] of this.pendingDraws) {
      p.reject(new Error('Desktop video worker disposed'));
    }
    this.pendingDraws.clear();
    this.activeListener = null;
    this.activeSessionId = 0;
  }
}

export class DesktopCanvasWorkerRegistry {
  private hosts = new WeakMap<TransferableCanvasLike, DesktopCanvasWorkerHost>();
  private blacklisted = new WeakSet<TransferableCanvasLike>();
  private createWorker: () => WorkerLike;

  constructor(createWorker: () => WorkerLike) {
    this.createWorker = createWorker;
  }

  getExisting(canvas: TransferableCanvasLike | null): DesktopCanvasWorkerHost | null {
    if (!canvas) return null;
    const host = this.hosts.get(canvas);
    if (!host || host.state === 'failed') return null;
    return host;
  }

  isTransferred(canvas: TransferableCanvasLike | null): boolean {
    if (!canvas) return false;
    return Boolean(this.hosts.get(canvas)?.transferred);
  }

  acquire(
    canvas: TransferableCanvasLike | null,
    env: DesktopWorkerEnvCheck = detectOffscreenWorkerEnv(canvas)
  ): DesktopCanvasWorkerHost | null {
    if (!canvas) return null;
    if (this.blacklisted.has(canvas)) return null;
    const existing = this.hosts.get(canvas);
    if (existing) {
      if (existing.state === 'failed') {
        this.blacklisted.add(canvas);
        return null;
      }
      return existing;
    }
    if (!env.hasWorker || !env.hasOffscreenCanvas || !env.hasTransferControl) {
      return null;
    }
    const host = new DesktopCanvasWorkerHost(canvas, this.createWorker);
    if (host.state === 'failed') {
      this.blacklisted.add(canvas);
      return null;
    }
    this.hosts.set(canvas, host);
    return host;
  }

  markMainThreadOnly(canvas: TransferableCanvasLike | null): void {
    if (!canvas) return;
    const existing = this.hosts.get(canvas);
    if (existing && !existing.transferred) {
      existing.dispose();
      this.hosts.delete(canvas);
    }
    this.blacklisted.add(canvas);
  }

  release(canvas: TransferableCanvasLike | null): void {
    if (!canvas) return;
    const existing = this.hosts.get(canvas);
    if (existing) {
      existing.dispose();
      this.hosts.delete(canvas);
    }
  }
}
