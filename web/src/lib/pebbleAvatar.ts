import { pebbleFrame } from './pebbleCore.js';
import type { PebbleEyeRect, PebbleGaze, PebbleMood, PebbleParams } from './pebbleCore.js';

export { pebbleFrame, pebbleParams, resolvePebbleSeed } from './pebbleCore.js';
export { pebbleMoodFor } from './pebbleCore.js';
export type { PebbleEyeRect, PebbleFrameData, PebbleGaze, PebbleMood, PebbleParams } from './pebbleCore.js';

interface CachedRect {
  left: number;
  right: number;
  top: number;
  bottom: number;
  width: number;
  height: number;
}

interface LiveEntry {
  key: string;
  el: HTMLDivElement;
  zoneEl: HTMLElement;
  fxGroup: SVGGElement;
  bodyGroup: SVGGElement;
  pathEl: SVGPathElement;
  eyeL: SVGRectElement;
  eyeR: SVGRectElement;
  params: PebbleParams;
  color: string;
  busy: boolean;
  subBot: boolean;
  visible: boolean;
  hovered: boolean;
  targetGx: number;
  targetGy: number;
  rectGen: number;
  zoneRect: CachedRect | null;
  elRect: CachedRect | null;
  g: PebbleGaze;
  mood: PebbleMood;
  styleSig?: string;
}

function moving(a: LiveEntry): boolean {
  return a.busy || Boolean(a.mood);
}

interface PressState {
  down: boolean;
  t0: number;
  t1: number;
}

const live = new Set<LiveEntry>();
const entryByEl = new WeakMap<Element, LiveEntry>();
const press = new Map<string, PressState>();
const mouse = { x: 0, y: 0, on: false };
let visibilityObserver: IntersectionObserver | null = null;
let listenersBound = false;
let rectGeneration = 1;
let rafId = 0;
let moveCheckRaf = 0;
let clock = 0;
let lastNow = 0;
let lastBusyDrawNow = 0;

const reduceQuery = typeof window !== 'undefined' && window.matchMedia
  ? window.matchMedia('(prefers-reduced-motion: reduce)')
  : null;

function isReducedMotion(): boolean {
  return Boolean(reduceQuery && reduceQuery.matches);
}

function isDocumentHidden(): boolean {
  return typeof document !== 'undefined' && Boolean(document.hidden);
}

function getVisibilityObserver(): IntersectionObserver | null {
  if (visibilityObserver || typeof IntersectionObserver === 'undefined') return visibilityObserver;
  visibilityObserver = new IntersectionObserver((records) => {
    let shouldWake = false;
    for (const rec of records) {
      const entry = entryByEl.get(rec.target);
      if (!entry) continue;
      const r = rec.boundingClientRect;
      const nowVisible = rec.isIntersecting && r.width > 0 && r.height > 0;
      const wasVisible = entry.visible;
      entry.visible = nowVisible;
      if (nowVisible) {
        entry.elRect = {
          left: r.left,
          right: r.right,
          top: r.top,
          bottom: r.bottom,
          width: r.width,
          height: r.height,
        };
        if (!wasVisible && moving(entry)) shouldWake = true;
      } else {
        entry.hovered = false;
        entry.g.k = 0;
      }
    }
    if (shouldWake) ensureTick();
  });
  return visibilityObserver;
}

function ensureEntryRects(a: LiveEntry): boolean {
  if (!a.visible || !a.el.isConnected) return false;
  if (a.rectGen !== rectGeneration || !a.zoneRect || !a.elRect) {
    const z = a.zoneEl.getBoundingClientRect();
    const r = a.zoneEl === a.el ? z : a.el.getBoundingClientRect();
    a.zoneRect = {
      left: z.left,
      right: z.right,
      top: z.top,
      bottom: z.bottom,
      width: z.width,
      height: z.height,
    };
    a.elRect = {
      left: r.left,
      right: r.right,
      top: r.top,
      bottom: r.bottom,
      width: r.width,
      height: r.height,
    };
    a.rectGen = rectGeneration;
  }
  return a.zoneRect.width > 0 && a.zoneRect.height > 0;
}

function hitCachedZone(a: LiveEntry, x: number, y: number): boolean {
  if (!ensureEntryRects(a) || !a.zoneRect) return false;
  const z = a.zoneRect;
  return x >= z.left && x <= z.right && y >= z.top && y <= z.bottom;
}

function bindGlobalListeners(): void {
  if (listenersBound || typeof window === 'undefined') return;
  listenersBound = true;

  const invalidateRects = () => {
    rectGeneration += 1;
    for (const a of live) {
      if (a.hovered) a.hovered = false;
    }
  };
  window.addEventListener('scroll', invalidateRects, { capture: true, passive: true });
  window.addEventListener('resize', invalidateRects, { passive: true });

  window.addEventListener(
    'pointermove',
    (e) => {
      mouse.x = e.clientX;
      mouse.y = e.clientY;
      mouse.on = true;
      if (isReducedMotion() || isDocumentHidden() || moveCheckRaf !== 0) return;
      moveCheckRaf = requestAnimationFrame(() => {
        moveCheckRaf = 0;
        if (isReducedMotion() || isDocumentHidden() || !mouse.on) return;
        let needsTick = false;
        for (const a of live) {
          if (!a.visible || !a.el.isConnected) {
            a.hovered = false;
            continue;
          }
          const hit = hitCachedZone(a, mouse.x, mouse.y);
          a.hovered = hit;
          if (hit && a.elRect && a.elRect.width > 0) {
            const r = a.elRect;
            const s = 100 / r.width;
            const dx = (mouse.x - (r.left + r.width / 2)) * s;
            const dy = (mouse.y - (r.top + r.height / 2)) * s;
            const d = Math.hypot(dx, dy) || 1;
            const m = Math.min(1, d / 60);
            a.targetGx = (dx / d) * 9 * m;
            a.targetGy = (dy / d) * 6 * m;
            needsTick = true;
          } else if (a.g.k > 0.001) {
            needsTick = true;
          }
        }
        if (needsTick) ensureTick();
      });
    },
    { passive: true }
  );

  document.documentElement.addEventListener('pointerleave', () => {
    mouse.on = false;
    for (const a of live) {
      a.hovered = false;
    }
  });

  document.addEventListener('visibilitychange', () => {
    if (isDocumentHidden()) {
      if (rafId !== 0) {
        cancelAnimationFrame(rafId);
        rafId = 0;
      }
      if (moveCheckRaf !== 0) {
        cancelAnimationFrame(moveCheckRaf);
        moveCheckRaf = 0;
      }
    } else {
      rectGeneration += 1;
      ensureTick();
    }
  });

  window.addEventListener('pointerdown', (e) => {
    const now = performance.now() / 1000;
    for (const entry of live) {
      if (hitCachedZone(entry, e.clientX, e.clientY)) {
        press.set(entry.key, { down: true, t0: now, t1: 0 });
        ensureTick();
      }
    }
  });

  const release = () => {
    const now = performance.now() / 1000;
    let changed = false;
    for (const st of press.values()) {
      if (st.down) {
        st.down = false;
        st.t1 = now;
        changed = true;
      }
    }
    if (changed) ensureTick();
  };
  window.addEventListener('pointerup', release);
  window.addEventListener('pointercancel', release);
}

function fxOf(key: string): { sx: number; sy: number; dy: number; eye: number } | null {
  const st = press.get(key);
  if (!st) return null;
  const now = performance.now() / 1000;
  const d = st.down ? Math.min(1, (now - st.t0) / 0.08) : 0;
  const r = st.down ? 0 : now - st.t1;
  if (!st.down && r > 1.4) {
    press.delete(key);
    return null;
  }
  const b = st.down ? 0 : Math.exp(-5 * r) * Math.sin(r * 22);
  const hop = !st.down && r < 0.32 ? Math.sin((r / 0.32) * Math.PI) : 0;
  const eye = st.down ? 0 : r < 0.14 ? r / 0.14 : 1;
  return {
    sx: 1 + 0.08 * d - 0.07 * b,
    sy: 1 - 0.1 * d + 0.09 * b,
    dy: -5 * hop,
    eye,
  };
}

function updateGaze(dt: number, visibleEntries: LiveEntry[], hitSet: Set<LiveEntry>): boolean {
  let moving = false;
  const gazeAlpha = Math.min(1, dt * 14);
  const kAlpha = Math.min(1, dt * 8);
  for (const a of visibleEntries) {
    const g = a.g;
    const hit = mouse.on && a.hovered;
    if (hit) {
      hitSet.add(a);
      g.gx += (a.targetGx - g.gx) * gazeAlpha;
      g.gy += (a.targetGy - g.gy) * gazeAlpha;
    }
    const tk = hit ? 1 : 0;
    const nk = g.k + (tk - g.k) * kAlpha;
    const nextK = !hit && nk < 1e-3 ? 0 : nk;
    if (nextK > 0 || g.k > 0 || hit) moving = true;
    g.k = nextK;
  }
  return moving;
}

function applyEye(el: SVGRectElement, eye: PebbleEyeRect): void {
  el.setAttribute('x', eye.x.toFixed(2));
  el.setAttribute('y', eye.y.toFixed(2));
  el.setAttribute('width', eye.width.toFixed(2));
  el.setAttribute('height', eye.height.toFixed(2));
  el.setAttribute('rx', eye.rx.toFixed(2));
  el.setAttribute('transform', `rotate(${eye.lean.toFixed(2)} ${eye.cx.toFixed(2)} ${eye.cy.toFixed(2)})`);
}

function drawEntry(a: LiveEntry, t: number): void {
  const fx = fxOf(a.key);
  a.g.eye = fx ? fx.eye : 1;
  const f = pebbleFrame(a.params, t, a.busy, a.g, a.subBot, a.mood);
  if (fx) {
    a.fxGroup.setAttribute(
      'transform',
      `translate(0 ${fx.dy.toFixed(2)}) translate(50 90) scale(${fx.sx.toFixed(3)} ${fx.sy.toFixed(3)}) translate(-50 -90)`
    );
  } else if (a.fxGroup.hasAttribute('transform')) {
    a.fxGroup.removeAttribute('transform');
  }
  a.bodyGroup.setAttribute('transform', `rotate(${f.bodyRotDeg.toFixed(1)} 50 50)`);
  a.pathEl.setAttribute('d', f.pathD);
  const sig = `${a.color}|${a.subBot ? 1 : 0}|${a.busy ? 1 : 0}`;
  if (a.styleSig !== sig) {
    a.styleSig = sig;
    a.pathEl.setAttribute('fill', a.color);
    if (a.subBot) {
      a.pathEl.setAttribute('fill-opacity', a.busy ? '0.22' : '0.15');
      a.pathEl.setAttribute('stroke', a.color);
      a.pathEl.setAttribute('stroke-opacity', a.busy ? '1' : '0.88');
      a.pathEl.setAttribute('stroke-width', '8');
      a.pathEl.setAttribute('stroke-linecap', 'round');
      a.pathEl.setAttribute('stroke-linejoin', 'round');
      if (a.busy) {
        a.pathEl.removeAttribute('stroke-dasharray');
      } else {
        a.pathEl.setAttribute('stroke-dasharray', '17 11');
      }
      const eyeOpacity = a.busy ? '1' : '0.9';
      a.eyeL.setAttribute('fill', a.color);
      a.eyeL.setAttribute('fill-opacity', eyeOpacity);
      a.eyeR.setAttribute('fill', a.color);
      a.eyeR.setAttribute('fill-opacity', eyeOpacity);
    } else {
      a.pathEl.removeAttribute('fill-opacity');
      a.pathEl.removeAttribute('stroke');
      a.pathEl.removeAttribute('stroke-opacity');
      a.pathEl.removeAttribute('stroke-width');
      a.pathEl.removeAttribute('stroke-linecap');
      a.pathEl.removeAttribute('stroke-linejoin');
      a.pathEl.removeAttribute('stroke-dasharray');
      a.eyeL.setAttribute('fill', 'var(--eye)');
      a.eyeL.removeAttribute('fill-opacity');
      a.eyeR.setAttribute('fill', 'var(--eye)');
      a.eyeR.removeAttribute('fill-opacity');
    }
  }
  applyEye(a.eyeL, f.eyes[0]);
  applyEye(a.eyeR, f.eyes[1]);
}

function hasAnyActiveAnimation(reduce: boolean): boolean {
  if (press.size > 0) return true;
  if (reduce) return false;
  for (const a of live) {
    if (!a.visible || !a.el.isConnected) continue;
    if (moving(a) || a.hovered || a.g.k > 0) return true;
  }
  return false;
}

function tick(now: number): void {
  if (live.size === 0 || isDocumentHidden()) {
    rafId = 0;
    return;
  }
  const dt = lastNow ? Math.min(0.05, (now - lastNow) / 1000) : 0.016;
  lastNow = now;
  const reduce = isReducedMotion();

  const visibleEntries: LiveEntry[] = [];
  let anyBusy = false;
  for (const a of live) {
    if (a.visible && a.el.isConnected) {
      visibleEntries.push(a);
      if (moving(a)) anyBusy = true;
    } else if (a.g.k !== 0 || a.hovered) {
      a.g.k = 0;
      a.hovered = false;
    }
  }

  const hitSet = new Set<LiveEntry>();
  const gazing = !reduce && updateGaze(dt, visibleEntries, hitSet);
  const hasHighRate = gazing || press.size > 0;

  if (!reduce) {
    clock += dt;
    const drawBusyThisFrame = anyBusy && (hasHighRate || now - lastBusyDrawNow >= 48);
    if (drawBusyThisFrame) lastBusyDrawNow = now;
    for (const a of visibleEntries) {
      const isGazingEntry = a.g.k > 0 || hitSet.has(a);
      const isPressedEntry = press.has(a.key);
      if (isPressedEntry || isGazingEntry || (moving(a) && drawBusyThisFrame)) {
        drawEntry(a, clock);
      }
    }
  } else if (press.size > 0) {
    for (const a of visibleEntries) {
      if (press.has(a.key)) drawEntry(a, 0);
    }
  }

  if (gazing || hasAnyActiveAnimation(reduce)) {
    rafId = requestAnimationFrame(tick);
  } else {
    rafId = 0;
  }
}

function ensureTick(): void {
  if (rafId !== 0 || live.size === 0 || typeof requestAnimationFrame === 'undefined' || isDocumentHidden()) return;
  const reduce = isReducedMotion();
  if (!hasAnyActiveAnimation(reduce)) return;
  lastNow = performance.now();
  rafId = requestAnimationFrame(tick);
}

let seqCounter = 0;

export interface PebbleAvatarRegistration {
  el: HTMLDivElement;
  fxGroup: SVGGElement;
  bodyGroup: SVGGElement;
  pathEl: SVGPathElement;
  eyeL: SVGRectElement;
  eyeR: SVGRectElement;
  params: PebbleParams;
  color: string;
  busy: boolean;
  subBot: boolean;
  mood?: PebbleMood;
}

export function registerPebbleAvatar(entry: PebbleAvatarRegistration): {
  update: (params: PebbleParams, color: string, busy: boolean, subBot?: boolean, mood?: PebbleMood) => void;
  destroy: () => void;
} {
  bindGlobalListeners();
  const key = `${entry.el.dataset.botId || '?'}|${++seqCounter}`;
  const zoneEl = (
    entry.el.closest('.item, .sub-item, .chat-hd, .subchat-hd, .ripple-member-row, .empty, .av') ||
    entry.el
  ) as HTMLElement;
  const full: LiveEntry = {
    ...entry,
    key,
    zoneEl,
    visible: true,
    hovered: false,
    targetGx: 0,
    targetGy: 0,
    rectGen: 0,
    zoneRect: null,
    elRect: null,
    g: { k: 0, gx: 0, gy: 0, eye: 1 },
    mood: entry.mood ?? '',
  };
  live.add(full);
  const io = getVisibilityObserver();
  if (io) {
    entryByEl.set(full.el, full);
    io.observe(full.el);
  }
  drawEntry(full, !isReducedMotion() && moving(full) ? clock : 0);
  ensureTick();

  return {
    update(params: PebbleParams, color: string, busy: boolean, subBot = false, mood: PebbleMood = '') {
      if (
        full.params === params &&
        full.color === color &&
        full.busy === busy &&
        full.subBot === subBot &&
        full.mood === mood
      ) {
        return;
      }
      const wasMoving = moving(full);
      full.params = params;
      full.color = color;
      full.busy = busy;
      full.subBot = subBot;
      full.mood = mood;
      drawEntry(full, !isReducedMotion() && (moving(full) || full.g.k > 0) ? clock : 0);
      if (!wasMoving && moving(full)) ensureTick();
    },
    destroy() {
      live.delete(full);
      press.delete(key);
      if (visibilityObserver) {
        visibilityObserver.unobserve(full.el);
        entryByEl.delete(full.el);
      }
      if (live.size === 0 && rafId !== 0) {
        cancelAnimationFrame(rafId);
        rafId = 0;
      }
    },
  };
}
