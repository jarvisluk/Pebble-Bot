// Telegram-inspired whole-bubble dust vaporization on HiDPI Canvas 2D.
// Samples both the rounded bubble surface and the actual rendered text glyphs,
// sweeping a left-to-right disintegration mask while releasing fine ash motes.

export const DEFAULT_VAPORIZE_DURATION_MS = 600;
export const DEFAULT_VAPORIZE_SWAP_AT = 0.9;
export const DEFAULT_VAPORIZE_BREATH_MS = 90;

interface DustParticle {
  x0: number;
  y0: number;
  vx: number;
  vy: number;
  curlFreq: number;
  curlAmp: number;
  curlPhase: number;
  size: number;
  delay: number;
  life: number;
  alpha0: number;
  rgb: [number, number, number];
}

function parseRGB(cssColor: string, fallback: [number, number, number]): [number, number, number] {
  const m = cssColor.match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/i);
  if (!m) return fallback;
  return [Number(m[1]), Number(m[2]), Number(m[3])];
}

function wrapLines(
  ctx: CanvasRenderingContext2D,
  text: string,
  maxWidth: number,
  maxLines: number
): string[] {
  const lines: string[] = [];
  let line = '';
  for (let i = 0; i < text.length; i += 1) {
    const ch = text[i];
    if (ch === '\n') {
      lines.push(line);
      line = '';
      if (lines.length >= maxLines) break;
      continue;
    }
    const test = line + ch;
    if (ctx.measureText(test).width > maxWidth && line.length > 0) {
      lines.push(line);
      line = ch;
      if (lines.length >= maxLines) {
        lines[maxLines - 1] = `${lines[maxLines - 1].slice(0, -1)}…`;
        return lines;
      }
    } else {
      line = test;
    }
  }
  if (line && lines.length < maxLines) lines.push(line);
  return lines;
}

export function prefersReducedMotion(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  );
}

export interface BubbleVaporizeOptions {
  slotEl: HTMLElement;
  bubbleEl: HTMLElement;
  bodyEl: HTMLElement | null;
  durationMs?: number;
  swapAt?: number;
  breathMs?: number;
  includeSurfaceMotes?: boolean;
  onSwap?: () => void;
  onDone?: () => void;
}

export function runBubbleVaporize({
  slotEl,
  bubbleEl,
  bodyEl,
  durationMs = DEFAULT_VAPORIZE_DURATION_MS,
  swapAt = DEFAULT_VAPORIZE_SWAP_AT,
  breathMs = DEFAULT_VAPORIZE_BREATH_MS,
  includeSurfaceMotes = false,
  onSwap,
  onDone,
}: BubbleVaporizeOptions): () => void {
  let cancelled = false;
  let rafId = 0;
  let timerId = 0;
  let breathTimerId = 0;
  let canvas: HTMLCanvasElement | null = null;

  const cleanupBubbleStyles = () => {
    bubbleEl.style.transition = '';
    bubbleEl.style.opacity = '';
    bubbleEl.style.webkitMaskImage = '';
    bubbleEl.style.maskImage = '';
  };

  const cancel = () => {
    cancelled = true;
    if (rafId) window.cancelAnimationFrame(rafId);
    if (timerId) window.clearTimeout(timerId);
    if (breathTimerId) window.clearTimeout(breathTimerId);
    if (canvas) {
      canvas.remove();
      canvas = null;
    }
    cleanupBubbleStyles();
  };

  const slotRect = slotEl.getBoundingClientRect();
  const bubRect = bubbleEl.getBoundingClientRect();
  const bodyRect = bodyEl ? bodyEl.getBoundingClientRect() : bubRect;
  const textStr = ((bodyEl?.textContent || bubbleEl.textContent) ?? '').trim();

  if (!textStr || bubRect.width < 20 || bubRect.height < 12 || prefersReducedMotion()) {
    bubbleEl.style.transition = 'opacity 160ms ease';
    bubbleEl.style.opacity = '0';
    timerId = window.setTimeout(() => {
      if (cancelled) return;
      cleanupBubbleStyles();
      onSwap?.();
      onDone?.();
    }, 170);
    return cancel;
  }

  const dpr = Math.min(window.devicePixelRatio || 1, 2);
  const padL = 16;
  const padT = 22;
  const padR = 54;
  const padB = 22;

  const canvasW = Math.ceil(slotRect.width + padL + padR);
  const canvasH = Math.ceil(Math.max(slotRect.height, bubRect.height) + padT + padB);

  const themeAttr = document.documentElement.dataset.theme;
  const isDark =
    themeAttr === 'dark' ||
    (themeAttr !== 'light' && Boolean(window.matchMedia?.('(prefers-color-scheme: dark)').matches));
  const textCS = getComputedStyle(bodyEl || bubbleEl);
  const bubCS = getComputedStyle(bubbleEl);
  const textRGB = parseRGB(textCS.color, isDark ? [230, 226, 220] : [30, 30, 34]);
  const ashRGB: [number, number, number] = isDark ? [156, 152, 146] : [138, 138, 148];
  const bgDustRGB: [number, number, number] = isDark ? [92, 90, 88] : [188, 188, 196];

  const particles: DustParticle[] = [];
  const wNorm = Math.max(1, bubRect.width);
  const hNorm = Math.max(1, bubRect.height);
  const bodyOffX = bodyRect.left - slotRect.left + padL;
  const bodyOffY = bodyRect.top - slotRect.top + padT;
  const bubOffX = bubRect.left - slotRect.left + padL;
  const bubOffY = bubRect.top - slotRect.top + padT;

  // 1. Sample rendered text glyphs on an offscreen HiDPI canvas
  const off = document.createElement('canvas');
  off.width = Math.max(1, Math.ceil(bodyRect.width * dpr));
  off.height = Math.max(1, Math.ceil(bodyRect.height * dpr));
  const octx = off.getContext('2d');
  if (octx && bodyRect.width > 4 && bodyRect.height > 4) {
    octx.scale(dpr, dpr);
    const fontSize = Number.parseFloat(textCS.fontSize) || 14;
    const lineHeight = Number.parseFloat(textCS.lineHeight) || fontSize * 1.6;
    octx.font = `${textCS.fontWeight} ${fontSize}px ${textCS.fontFamily}`;
    octx.fillStyle = textCS.color;
    octx.textBaseline = 'top';
    const lines = wrapLines(octx, textStr, bodyRect.width, 3);
    const topOffset = Math.max(0, (lineHeight - fontSize) * 0.45);
    lines.forEach((ln, li) => octx.fillText(ln, 0, li * lineHeight + topOffset));

    const img = octx.getImageData(0, 0, off.width, off.height).data;
    const rawTextPts: Array<{ x: number; y: number; a: number }> = [];
    const stride = Math.max(2, Math.round(2 * dpr));
    for (let py = 0; py < off.height; py += stride) {
      for (let px = 0; px < off.width; px += stride) {
        const a = img[(py * off.width + px) * 4 + 3];
        if (a > 72) rawTextPts.push({ x: px / dpr, y: py / dpr, a: a / 255 });
      }
    }

    const maxTextPts = 920;
    const pick = rawTextPts.length > maxTextPts ? rawTextPts.length / maxTextPts : 1;
    for (let i = 0; i < rawTextPts.length; i += pick) {
      const pt = rawTextPts[Math.floor(i)];
      const gx = bodyOffX + pt.x;
      const gy = bodyOffY + pt.y;
      const nx = (gx - bubOffX) / wNorm;
      const ny = (gy - bubOffY) / hNorm;
      const delay = nx * 0.36 + (Math.random() - 0.5) * 0.1 + ny * 0.04;
      const speed = 16 + Math.random() * 28;
      const angle = -0.32 - Math.random() * 0.72;
      particles.push({
        x0: gx,
        y0: gy,
        vx: Math.cos(angle) * speed + (Math.random() - 0.3) * 8,
        vy: Math.sin(angle) * speed - 4 - Math.random() * 10,
        curlFreq: 2.4 + Math.random() * 4.4,
        curlAmp: 1.5 + Math.random() * 3.5,
        curlPhase: Math.random() * Math.PI * 2,
        size: 1.1 + Math.random() * 1.1,
        delay: Math.max(0, Math.min(0.46, delay)),
        life: 0.46 + Math.random() * 0.24,
        alpha0: Math.min(0.95, pt.a * 0.92),
        rgb: textRGB,
      });
    }
  }

  if (includeSurfaceMotes) {
    const bgCount = 160;
    const rCorner = Number.parseFloat(bubCS.borderTopLeftRadius) || 20;
    for (let i = 0; i < bgCount; i += 1) {
      const lx = Math.random() * bubRect.width;
      const ly = Math.random() * bubRect.height;
      const cx =
        lx < rCorner ? rCorner - lx : lx > bubRect.width - rCorner ? lx - (bubRect.width - rCorner) : 0;
      const cy =
        ly < rCorner ? rCorner - ly : ly > bubRect.height - rCorner ? ly - (bubRect.height - rCorner) : 0;
      if (cx > 0 && cy > 0 && cx * cx + cy * cy > rCorner * rCorner) continue;

      const nx = lx / wNorm;
      const ny = ly / hNorm;
      const delay = nx * 0.36 + (Math.random() - 0.5) * 0.12 + ny * 0.04;
      const speed = 12 + Math.random() * 22;
      const angle = -0.28 - Math.random() * 0.65;
      particles.push({
        x0: bubOffX + lx,
        y0: bubOffY + ly,
        vx: Math.cos(angle) * speed,
        vy: Math.sin(angle) * speed - 2 - Math.random() * 8,
        curlFreq: 2.0 + Math.random() * 3.6,
        curlAmp: 1.2 + Math.random() * 2.8,
        curlPhase: Math.random() * Math.PI * 2,
        size: 1.15 + Math.random() * 1.1,
        delay: Math.max(0, Math.min(0.46, delay)),
        life: 0.44 + Math.random() * 0.24,
        alpha0: isDark ? 0.36 : 0.44,
        rgb: bgDustRGB,
      });
    }
  }

  slotEl.querySelectorAll('.vapor-canvas').forEach((c) => c.remove());
  canvas = document.createElement('canvas');
  canvas.className = 'vapor-canvas';
  canvas.width = canvasW * dpr;
  canvas.height = canvasH * dpr;
  canvas.style.width = `${canvasW}px`;
  canvas.style.height = `${canvasH}px`;
  const ctx = canvas.getContext('2d');
  if (!ctx) {
    cleanupBubbleStyles();
    onSwap?.();
    onDone?.();
    return cancel;
  }
  ctx.scale(dpr, dpr);
  slotEl.appendChild(canvas);

  const t0 = performance.now();
  let swapped = false;
  let swapScheduled = false;
  let animDone = false;
  let finished = false;

  const maybeFinish = () => {
    if (cancelled || finished) return;
    if (animDone && swapped) {
      finished = true;
      onDone?.();
    }
  };

  const triggerSwap = () => {
    if (cancelled || swapScheduled) return;
    swapScheduled = true;
    if (breathMs > 0) {
      bubbleEl.style.opacity = '0';
      breathTimerId = window.setTimeout(() => {
        if (cancelled) return;
        swapped = true;
        cleanupBubbleStyles();
        onSwap?.();
        maybeFinish();
      }, breathMs);
    } else {
      swapped = true;
      cleanupBubbleStyles();
      onSwap?.();
      maybeFinish();
    }
  };

  const frame = (now: number) => {
    if (cancelled) return;
    const p = Math.min(1, (now - t0) / durationMs);

    if (p < 0.48) {
      const front = Math.min(118, (p / 0.44) * 118);
      const mask = `linear-gradient(90deg, transparent ${Math.max(0, front - 20)}%, #000 ${front}%)`;
      bubbleEl.style.webkitMaskImage = mask;
      bubbleEl.style.maskImage = mask;
    } else if (!swapped) {
      bubbleEl.style.opacity = '0';
    }

    ctx.clearRect(0, 0, canvasW, canvasH);
    for (let i = 0; i < particles.length; i += 1) {
      const pt = particles[i];
      const local = (p - pt.delay) / pt.life;
      if (local <= 0 || local >= 1) continue;

      const ease = 1 - Math.pow(1 - local, 2);
      const swirl = Math.sin(local * pt.curlFreq + pt.curlPhase) * pt.curlAmp * local;
      const x = pt.x0 + pt.vx * ease + swirl * 0.5;
      const y = pt.y0 + pt.vy * ease + swirl * 0.35;

      const ashMix = Math.min(1, local * 1.35);
      const r = Math.round(pt.rgb[0] + (ashRGB[0] - pt.rgb[0]) * ashMix);
      const g = Math.round(pt.rgb[1] + (ashRGB[1] - pt.rgb[1]) * ashMix);
      const b = Math.round(pt.rgb[2] + (ashRGB[2] - pt.rgb[2]) * ashMix);
      const alpha = pt.alpha0 * (1 - local * local);
      const sz = pt.size * (1 - local * 0.4);

      ctx.fillStyle = `rgba(${r},${g},${b},${alpha.toFixed(3)})`;
      ctx.fillRect(x, y, sz, sz);
    }

    if (p >= swapAt && !swapScheduled) {
      triggerSwap();
    }
    if (p < 1) {
      rafId = window.requestAnimationFrame(frame);
    } else {
      if (canvas) {
        canvas.remove();
        canvas = null;
      }
      animDone = true;
      if (!swapScheduled) {
        triggerSwap();
      }
      maybeFinish();
    }
  };

  rafId = window.requestAnimationFrame(frame);
  return cancel;
}
