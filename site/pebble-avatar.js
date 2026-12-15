import { pebbleFrame, pebbleParams as coreParams, resolvePebbleSeed } from './pebble-core.js';

// Zero-FPS when idle, off-screen, or hidden; animates on pointer gaze, click hop, or busy state.

const PEBBLE_PALETTE = [
  '#7aaa98',
  '#5b8bb5',
  '#d9774b',
  '#9a7bc0',
  '#7fa14a',
  '#e0a23a',
  '#c4605e',
];

function pebbleParams(seed) {
  return coreParams(resolvePebbleSeed(seed || 'pebble', seed));
}

const SVG_NS = 'http://www.w3.org/2000/svg';
const entries = new Set();
const pressMap = new Map();
const mouse = { x: 0, y: 0, on: false };
let rafId = 0;
let clock = 0;
let lastNow = 0;
let listenersBound = false;
let seq = 0;

const reduceQuery =
  typeof window !== 'undefined' && window.matchMedia
    ? window.matchMedia('(prefers-reduced-motion: reduce)')
    : null;

function isReduced() {
  return Boolean(reduceQuery && reduceQuery.matches);
}

function applyEye(el, eye) {
  el.setAttribute('x', eye.x.toFixed(2));
  el.setAttribute('y', eye.y.toFixed(2));
  el.setAttribute('width', eye.width.toFixed(2));
  el.setAttribute('height', eye.height.toFixed(2));
  el.setAttribute('rx', eye.rx.toFixed(2));
  el.setAttribute(
    'transform',
    `rotate(${eye.lean.toFixed(2)} ${eye.cx.toFixed(2)} ${eye.cy.toFixed(2)})`
  );
}

function fxOf(key) {
  const st = pressMap.get(key);
  if (!st) return null;
  const now = performance.now() / 1000;
  const d = st.down ? Math.min(1, (now - st.t0) / 0.08) : 0;
  const r = st.down ? 0 : now - st.t1;
  if (!st.down && r > 1.4) {
    pressMap.delete(key);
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

function draw(a, t) {
  const fx = fxOf(a.key);
  a.g.eye = fx ? fx.eye : 1;
  const f = pebbleFrame(a.params, t, a.busy, a.g, a.subBot);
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
  applyEye(a.eyeL, f.eyes[0]);
  applyEye(a.eyeR, f.eyes[1]);
}

function styleEntry(a) {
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
    a.eyeL.setAttribute('fill', a.color);
    a.eyeR.setAttribute('fill', a.color);
  } else {
    a.pathEl.removeAttribute('fill-opacity');
    a.pathEl.removeAttribute('stroke');
    a.pathEl.removeAttribute('stroke-dasharray');
    a.eyeL.setAttribute('fill', 'var(--eye)');
    a.eyeR.setAttribute('fill', 'var(--eye)');
  }
}

function needsLoop() {
  if (document.hidden) return false;
  if (pressMap.size > 0) return true;
  if (isReduced()) return false;
  for (const a of entries) {
    if (!a.el.isConnected) continue;
    if (a.busy || a.hovered || a.g.k > 0.001) return true;
  }
  return false;
}

function tick(now) {
  if (!needsLoop()) {
    rafId = 0;
    return;
  }
  const dt = lastNow ? Math.min(0.05, (now - lastNow) / 1000) : 0.016;
  lastNow = now;
  const reduce = isReduced();
  if (!reduce) clock += dt;

  const gazeAlpha = Math.min(1, dt * 14);
  const kAlpha = Math.min(1, dt * 8);

  for (const a of entries) {
    if (!a.el.isConnected) continue;
    if (!reduce) {
      const hit = mouse.on && a.hovered;
      if (hit) {
        a.g.gx += (a.targetGx - a.g.gx) * gazeAlpha;
        a.g.gy += (a.targetGy - a.g.gy) * gazeAlpha;
      }
      const nk = a.g.k + ((hit ? 1 : 0) - a.g.k) * kAlpha;
      a.g.k = !hit && nk < 1e-3 ? 0 : nk;
      if (a.busy || a.g.k > 0 || pressMap.has(a.key)) {
        draw(a, clock);
      }
    } else if (pressMap.has(a.key)) {
      draw(a, 0);
    }
  }

  rafId = needsLoop() ? requestAnimationFrame(tick) : 0;
}

function ensureTick() {
  if (rafId !== 0 || !needsLoop()) return;
  lastNow = performance.now();
  rafId = requestAnimationFrame(tick);
}

function bindListeners() {
  if (listenersBound) return;
  listenersBound = true;

  window.addEventListener(
    'pointermove',
    (e) => {
      mouse.x = e.clientX;
      mouse.y = e.clientY;
      mouse.on = true;
      if (isReduced() || document.hidden) return;
      let wake = false;
      for (const a of entries) {
        if (!a.el.isConnected) continue;
        const r = a.el.getBoundingClientRect();
        if (r.width <= 0 || r.height <= 0) continue;
        const zone = a.gazeRadius || Math.max(120, r.width * 3.2);
        const cx = r.left + r.width / 2;
        const cy = r.top + r.height / 2;
        const dxRaw = mouse.x - cx;
        const dyRaw = mouse.y - cy;
        const dist = Math.hypot(dxRaw, dyRaw);
        const hit = dist <= zone;
        a.hovered = hit;
        if (hit) {
          const s = 100 / r.width;
          const dx = dxRaw * s;
          const dy = dyRaw * s;
          const d = Math.hypot(dx, dy) || 1;
          const m = Math.min(1, d / 65);
          a.targetGx = (dx / d) * 9 * m;
          a.targetGy = (dy / d) * 6 * m;
          wake = true;
        } else if (a.g.k > 0.001) {
          wake = true;
        }
      }
      if (wake) ensureTick();
    },
    { passive: true }
  );

  document.documentElement.addEventListener('pointerleave', () => {
    mouse.on = false;
    for (const a of entries) a.hovered = false;
  });

  window.addEventListener('pointerup', () => {
    const now = performance.now() / 1000;
    let changed = false;
    for (const st of pressMap.values()) {
      if (st.down) {
        st.down = false;
        st.t1 = now;
        changed = true;
      }
    }
    if (changed) ensureTick();
  });

  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) ensureTick();
  });
}

export function mountPebbleAvatar(container, opts = {}) {
  bindListeners();
  const seed = opts.seed || container.dataset.pebbleSeed || 'pebble-1';
  const color = opts.color || container.dataset.pebbleColor || PEBBLE_PALETTE[0];
  const size = Number(opts.size || container.dataset.pebbleSize || 44);
  const busy = opts.busy ?? container.dataset.pebbleBusy === 'true';
  const subBot = opts.subBot ?? container.dataset.pebbleSub === 'true';
  const gazeRadius = Number(opts.gazeRadius || container.dataset.pebbleGaze || 0);

  container.innerHTML = '';
  container.style.width = `${size}px`;
  container.style.height = `${size}px`;
  container.style.display = 'inline-flex';
  container.style.alignItems = 'center';
  container.style.justifyContent = 'center';
  container.style.flexShrink = '0';

  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 100 100');
  svg.setAttribute('width', String(size));
  svg.setAttribute('height', String(size));
  svg.setAttribute('aria-hidden', 'true');
  svg.style.overflow = 'visible';

  const fxGroup = document.createElementNS(SVG_NS, 'g');
  const bodyGroup = document.createElementNS(SVG_NS, 'g');
  const pathEl = document.createElementNS(SVG_NS, 'path');
  const eyeL = document.createElementNS(SVG_NS, 'rect');
  const eyeR = document.createElementNS(SVG_NS, 'rect');

  bodyGroup.append(pathEl, eyeL, eyeR);
  fxGroup.append(bodyGroup);
  svg.append(fxGroup);
  container.append(svg);

  const entry = {
    key: `p-${++seq}`,
    el: container,
    fxGroup,
    bodyGroup,
    pathEl,
    eyeL,
    eyeR,
    params: pebbleParams(seed),
    color,
    busy,
    subBot,
    gazeRadius,
    hovered: false,
    targetGx: 0,
    targetGy: 0,
    g: { k: 0, gx: 0, gy: 0, eye: 1 },
  };

  styleEntry(entry);
  draw(entry, 0);
  entries.add(entry);

  container.addEventListener('pointerdown', () => {
    pressMap.set(entry.key, { down: true, t0: performance.now() / 1000, t1: 0 });
    ensureTick();
  });

  if (busy) ensureTick();

  return {
    update(next) {
      if (next.seed) entry.params = pebbleParams(next.seed);
      if (next.color) entry.color = next.color;
      if (typeof next.busy === 'boolean') entry.busy = next.busy;
      if (typeof next.subBot === 'boolean') entry.subBot = next.subBot;
      styleEntry(entry);
      draw(entry, clock);
      if (entry.busy) ensureTick();
    },
  };
}

export function mountAllPebbles(root = document) {
  root.querySelectorAll('[data-pebble-seed]').forEach((el) => {
    if (el.dataset.pebbleMounted === '1') return;
    el.dataset.pebbleMounted = '1';
    mountPebbleAvatar(el);
  });
}

export { PEBBLE_PALETTE };
