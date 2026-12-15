export const PEBBLE_LEGACY_SEEDS = {
  'pebble-1': 'pebble-v6',
  'pebble-2': 'pebble-v1',
  'pebble-3': 'pebble-v30',
  'pebble-4': 'pebble-v11',
  'pebble-5': 'pebble-v21',
  'pebble-6': 'pebble-v17',
  'pebble-7': 'pebble-v15',
};

const LEGACY_ALIASES = {
  squircle: 'pebble-1',
  cat: 'pebble-2',
  bear: 'pebble-3',
  cloud: 'pebble-4',
  ghost: 'pebble-5',
  star: 'pebble-6',
  sprout: 'pebble-7',
};

const CUSTOM_AVATAR = /^pebble:[a-z0-9]{4,24}$/;
const TOKEN_CHARS = 'abcdefghijklmnopqrstuvwxyz0123456789';

export function normalizePebbleAvatar(avatar) {
  const s = String(avatar || '').trim().toLowerCase();
  if (!s || s === 'blob') return '';
  const alias = LEGACY_ALIASES[s];
  if (alias) return alias;
  if (s in PEBBLE_LEGACY_SEEDS || CUSTOM_AVATAR.test(s)) return s;
  return '';
}

export function resolvePebbleSeed(id, avatar) {
  const kind = normalizePebbleAvatar(avatar);
  if (!kind) return id || '?';
  return PEBBLE_LEGACY_SEEDS[kind] || kind;
}

export function randomPebbleAvatar(random = Math.random) {
  let token = '';
  for (let i = 0; i < 8; i++) token += TOKEN_CHARS[Math.floor(random() * TOKEN_CHARS.length) % TOKEN_CHARS.length];
  return 'pebble:' + token;
}

export function pebbleHash(s) {
  let h = 2166136261;
  for (const c of String(s)) {
    h = Math.imul(h ^ (c.codePointAt(0) || 0), 16777619);
  }
  return h >>> 0;
}

export function pebbleRandom(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const lerp = (a, b, t) => a + (b - a) * t;

export const PEBBLE_SHAPE = {
  radius: { 4: 49, 5: 46, 6: 45 },
  radialJitter: 0.7,
  angleJitter: 0.45,
  maxAspect: 1.25,
  area: 4223,
  curveSteps: 16,
};

function pickSides(q) {
  if (q < 0.6) return 4;
  if (q < 0.85) return 5;
  return 6;
}

function smoothCorner(n, corner) {
  if (n === 5) return corner + (0.5 - corner) * 0.6;
  if (n === 6) return 0.5;
  return corner;
}

function cut(a, b, k) {
  return [a[0] + (b[0] - a[0]) * k, a[1] + (b[1] - a[1]) * k];
}

function cornersOf(V, c) {
  const n = V.length;
  return V.map((v, i) => {
    const a = cut(v, V[(i - 1 + n) % n], c);
    const b = cut(v, V[(i + 1) % n], c);
    return [a[0], a[1], v[0], v[1], b[0], b[1]];
  });
}

function curvePoints(V, c) {
  const pts = [];
  const steps = PEBBLE_SHAPE.curveSteps;
  for (const [ax, ay, vx, vy, bx, by] of cornersOf(V, c)) {
    for (let k = 0; k < steps; k++) {
      const t = k / steps;
      const u = 1 - t;
      pts.push([u * u * ax + 2 * u * t * vx + t * t * bx, u * u * ay + 2 * u * t * vy + t * t * by]);
    }
  }
  return pts;
}

function moments(pts) {
  let a = 0;
  let cx = 0;
  let cy = 0;
  for (let i = 0; i < pts.length; i++) {
    const [x0, y0] = pts[i];
    const [x1, y1] = pts[(i + 1) % pts.length];
    const c = x0 * y1 - x1 * y0;
    a += c;
    cx += (x0 + x1) * c;
    cy += (y0 + y1) * c;
  }
  return { area: Math.abs(a / 2), cx: cx / (3 * a), cy: cy / (3 * a) };
}

function baseOutline(n, verts, rot0, sx, corner) {
  let V = verts.map((v, i) => {
    const a = rot0 + (i / n) * Math.PI * 2 + v.d * PEBBLE_SHAPE.angleJitter;
    const r = PEBBLE_SHAPE.radius[n] * (1 + (v.s - 1) * PEBBLE_SHAPE.radialJitter);
    return [Math.cos(a) * r * sx, (Math.sin(a) * r) / sx];
  });
  const pts = curvePoints(V, corner);
  const xs = pts.map((p) => p[0]);
  const ys = pts.map((p) => p[1]);
  const w = Math.max(...xs) - Math.min(...xs);
  const h = Math.max(...ys) - Math.min(...ys);
  const limit = PEBBLE_SHAPE.maxAspect;
  if (w > h * limit) {
    const k = (h * limit) / w;
    V = V.map(([x, y]) => [x * k, y]);
  } else if (h > w * limit) {
    const k = (w * limit) / h;
    V = V.map(([x, y]) => [x, y * k]);
  }
  const m = moments(curvePoints(V, corner));
  const k = Math.sqrt(PEBBLE_SHAPE.area / m.area);
  return V.map(([x, y]) => [(x - m.cx) * k, (y - m.cy) * k]);
}

const paramsCache = new Map();

export function pebbleParams(id) {
  const key = id || '?';
  const cached = paramsCache.get(key);
  if (cached) return cached;

  const r = pebbleRandom(pebbleHash(key));
  const n = pickSides(r());
  const verts = Array.from({ length: n }, () => ({
    s: 0.86 + r() * 0.24,
    d: (r() - 0.5) * 0.35,
    p: r() * 6.28,
  }));
  r();
  const sign = r() < 0.5 ? -1 : 1;
  const tilt = (sign * lerp(6, 12, r())) / 57.3;
  r();
  const rot0 = Math.PI / 2 - Math.PI / n;
  const sx = lerp(0.92, 1.1, r());
  const corner = smoothCorner(n, lerp(0.34, 0.45, r()));
  const P = {
    n,
    outline: baseOutline(n, verts, rot0, sx, corner),
    corner,
    tilt,
    side: -sign,
    breath: 0.5 + r() * 0.4,
    blinkEvery: 2.8 + r() * 3.5,
    blinkOff: r() * 10,
    lookEvery: 2.2 + r() * 3,
    lookOff: r() * 10,
    lookSeed: pebbleHash(key + '#l'),
    bob: r() * 6.28,
  };
  if (paramsCache.size > 256) paramsCache.clear();
  paramsCache.set(key, P);
  return P;
}

export const PEBBLE_MOODS = ['think', 'read', 'write', 'run', 'reply', 'wait'];

const MOOD_TOOL_WORDS = [
  ['write', ['edit', 'write', 'patch', 'replace', 'insert', 'create', 'apply', 'notebook', 'rename', 'move', 'delete', 'remove']],
  ['run', ['bash', 'shell', 'exec', 'command', 'terminal', 'run', 'process', 'script', 'test', 'build', 'install']],
  ['read', ['read', 'view', 'cat', 'open', 'grep', 'search', 'find', 'glob', 'list', 'ls', 'fetch', 'web', 'browse', 'get', 'query', 'lookup', 'inspect', 'scan']],
];

export function pebbleMoodFor(tool, interimKind, waiting) {
  if (waiting) return 'wait';
  if (interimKind === 'prose') return 'reply';
  const name = String(tool || '').toLowerCase();
  if (!name) return 'think';
  for (const [mood, words] of MOOD_TOOL_WORDS) {
    if (words.some((w) => name.includes(w))) return mood;
  }
  return 'run';
}

function moodPose(P, t, mood) {
  const s = Math.sin;
  if (mood === 'think') {
    return { lx: P.side * 5 + s(t * 0.8) * 1.5, ly: -4.5 + s(t * 1.1) * 0.6, bob: s(t * 1.2 + P.bob) * 0.6, rot: s(t * 0.7) * 4, eye: 0.92 };
  }
  if (mood === 'read') {
    const ph = (t / 1.6) % 1;
    const line = Math.floor(t / 1.6) % 3;
    const lx = ph < 0.82 ? lerp(-6, 6, ph / 0.82) : lerp(6, -6, (ph - 0.82) / 0.18);
    return { lx, ly: 1 + line * 1.4, bob: s(t * 1.2 + P.bob) * 0.4, rot: s(t * 0.6 + P.bob) * 1.5, eye: 0.95 };
  }
  if (mood === 'write') {
    return { lx: s(t * 2.4) * 2.5, ly: 4.2, bob: -Math.abs(s(t * 6.5)) * 0.9, rot: s(t * 6.5) * 1.2, eye: 0.82 };
  }
  if (mood === 'run') {
    return { lx: s(t * 2.2) * 3, ly: -1.5, bob: -Math.abs(s(t * 5.2)) * 2.6, rot: s(t * 5.2) * 2.5, eye: 0.78 };
  }
  if (mood === 'reply') {
    return { lx: s(t * 1.3) * 1.5, ly: s(t * 3.2) * 1.2 - 0.5, bob: s(t * 3.2) * 0.8, rot: s(t * 1.6) * 2, eye: 1 };
  }
  if (mood === 'wait') {
    const ph = (t / 2.2) % 1;
    const hop = ph < 0.22 ? s((ph / 0.22) * Math.PI) : 0;
    return { lx: 0, ly: -1 - hop * 1.5, bob: -hop * 3.2, rot: s(t * 0.6 + P.bob) * 1.5, eye: 1.08 };
  }
  return null;
}

function lookTarget(P, i) {
  const q = pebbleRandom((P.lookSeed ^ Math.imul(i + 1, 2654435761)) >>> 0);
  const r1 = q();
  const r2 = q();
  const r3 = q();
  return [P.side * (3 + r1 * 6) - (r2 < 0.2 ? P.side * 8 : 0), -2 + r3 * 4];
}

export function pebbleFrame(P, t, busy, g = { k: 0, gx: 0, gy: 0, eye: 1 }, subBot = false, mood = '') {
  const pose = mood ? moodPose(P, t, mood) : null;
  const breathe = 1 + 0.018 * Math.sin(t * P.breath * Math.PI * (busy || pose ? 2.6 : 1));
  const bobY = pose ? pose.bob : Math.sin(t * 1.2 + P.bob) * (busy ? 1.2 : 0.6);
  const scale = (subBot ? 0.84 : 1) * breathe;
  const V = P.outline.map(([x, y]) => [50 + x * scale, 50 + bobY + y * scale]);
  const c = subBot ? Math.min(0.5, Math.max(0.4, P.corner)) : P.corner;

  const bp = ((t + P.blinkOff) % P.blinkEvery) / P.blinkEvery;
  const blink = t > 0 && bp > 0.965 ? Math.max(0.12, Math.abs(Math.cos(((bp - 0.965) / 0.035) * Math.PI))) : 1;

  let lx;
  let ly;
  if (pose) {
    lx = pose.lx;
    ly = pose.ly;
  } else if (busy) {
    lx = Math.sin(t * 4.5) * 7;
    ly = -1;
  } else {
    const seg = (t + P.lookOff) / P.lookEvery;
    const k = Math.floor(seg);
    const f = seg - k;
    const a = lookTarget(P, k);
    const b = lookTarget(P, k + 1);
    const e = f < 0.85 ? 0 : (1 - Math.cos(((f - 0.85) / 0.15) * Math.PI)) / 2;
    lx = lerp(a[0], b[0], e);
    ly = lerp(a[1], b[1], e);
  }
  lx = lerp(lx, g.gx, g.k) * (subBot ? 0.85 : 1);
  ly = lerp(ly, g.gy, g.k) * (subBot ? 0.85 : 1);

  const w = subBot ? 4.4 : 5;
  const h = (subBot ? 7.6 : 9.5) * Math.max(0.12, blink * (g.eye ?? 1) * (pose ? pose.eye : 1)) * (1 + 0.08 * g.k);
  const gap = subBot ? 17.6 : 19;
  const lean = -P.side * (subBot ? 10 : 14) * (1 - g.k);
  const ex = 50 + lx;
  const ey = (subBot ? 48.5 : 47) + bobY + ly;
  const eye = (cx) => ({ x: cx - w, y: ey - h, width: w * 2, height: h * 2, rx: Math.min(w, h), cx, cy: ey, lean });
  const corners = cornersOf(V, c);
  return {
    corners,
    pathD: pebblePath(corners),
    bodyRotDeg: P.tilt * 57.3 + (pose ? pose.rot : Math.sin(t * 0.6 + P.bob) * (busy ? 3 : 1.5)),
    eyes: [eye(ex - gap / 2), eye(ex + gap / 2)],
  };
}

export function pebblePath(corners) {
  const f = (v) => v.toFixed(2);
  let d = '';
  corners.forEach(([ax, ay, vx, vy, bx, by], i) => {
    d += `${i ? 'L' : 'M'}${f(ax)} ${f(ay)}Q${f(vx)} ${f(vy)} ${f(bx)} ${f(by)}`;
  });
  return d + 'Z';
}
