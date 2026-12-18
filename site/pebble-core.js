// GENERATED FROM pebble-kit/sdk/web/pebble-core.js
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-theme.sh to update.

export const PEBBLE_LEGACY_SEEDS = { 'pebble-1': 'pebble-v6', 'pebble-2': 'pebble-v1', 'pebble-3': 'pebble-v30', 'pebble-4': 'pebble-v11', 'pebble-5': 'pebble-v21', 'pebble-6': 'pebble-v17', 'pebble-7': 'pebble-v15', }; const LEGACY_ALIASES = { squircle: 'pebble-1', cat: 'pebble-2', bear: 'pebble-3', cloud: 'pebble-4', ghost: 'pebble-5', star: 'pebble-6', sprout: 'pebble-7', }; const CUSTOM_AVATAR = /^pebble:[a-z0-9]{4,24}$/; const TOKEN_CHARS = 'abcdefghijklmnopqrstuvwxyz0123456789';
export function normalizePebbleAvatar(avatar) { const s = String(avatar || '').trim().toLowerCase(); if (!s || s === 'blob') return ''; const alias = LEGACY_ALIASES[s]; if (alias) return alias; if (s in PEBBLE_LEGACY_SEEDS || CUSTOM_AVATAR.test(s)) return s; return ''; }
export function resolvePebbleSeed(id, avatar) { const kind = normalizePebbleAvatar(avatar); if (!kind) return id || '?'; return PEBBLE_LEGACY_SEEDS[kind] || kind; }
export function randomPebbleAvatar(random = Math.random) { let token = ''; for (let i = 0; i < 8; i++) token += TOKEN_CHARS[Math.floor(random() * TOKEN_CHARS.length) % TOKEN_CHARS.length]; return 'pebble:' + token; }
export function pebbleHash(s) { let h = 2166136261; for (const c of String(s)) { h = Math.imul(h ^ (c.codePointAt(0) || 0), 16777619); }
return h >>> 0; }
export function pebbleRandom(seed) { let a = seed >>> 0; return () => { a = (a + 0x6d2b79f5) >>> 0; let t = a; t = Math.imul(t ^ (t >>> 15), t | 1); t ^= t + Math.imul(t ^ (t >>> 7), t | 61); return ((t ^ (t >>> 14)) >>> 0) / 4294967296; }; }
const lerp = (a, b, t) => a + (b - a) * t;
export const PEBBLE_SHAPE = { radius: { 4: 49, 5: 46, 6: 45 }, radialJitter: 0.7, angleJitter: 0.45, maxAspect: 1.25, area: 4223, curveSteps: 16, };
function pickSides(q) { if (q < 0.6) return 4; if (q < 0.85) return 5; return 6; }
function smoothCorner(n, corner) { if (n === 5) return corner + (0.5 - corner) * 0.6; if (n === 6) return 0.5; return corner; }
function cut(a, b, k) { return [a[0] + (b[0] - a[0]) * k, a[1] + (b[1] - a[1]) * k]; }
function cornersOf(V, c) { const n = V.length; return V.map((v, i) => { const a = cut(v, V[(i - 1 + n) % n], c); const b = cut(v, V[(i + 1) % n], c); return [a[0], a[1], v[0], v[1], b[0], b[1]]; }); }
function curvePoints(V, c) { const pts = []; const steps = PEBBLE_SHAPE.curveSteps; for (const [ax, ay, vx, vy, bx, by] of cornersOf(V, c)) { for (let k = 0; k < steps; k++) { const t = k / steps; const u = 1 - t; pts.push([u * u * ax + 2 * u * t * vx + t * t * bx, u * u * ay + 2 * u * t * vy + t * t * by]); }
}
return pts; }
function moments(pts) { let a = 0; let cx = 0; let cy = 0; for (let i = 0; i < pts.length; i++) { const [x0, y0] = pts[i]; const [x1, y1] = pts[(i + 1) % pts.length]; const c = x0 * y1 - x1 * y0; a += c; cx += (x0 + x1) * c; cy += (y0 + y1) * c; }
return { area: Math.abs(a / 2), cx: cx / (3 * a), cy: cy / (3 * a) }; }
function baseOutline(n, verts, rot0, sx, corner) { let V = verts.map((v, i) => { const a = rot0 + (i / n) * Math.PI * 2 + v.d * PEBBLE_SHAPE.angleJitter; const r = PEBBLE_SHAPE.radius[n] * (1 + (v.s - 1) * PEBBLE_SHAPE.radialJitter); return [Math.cos(a) * r * sx, (Math.sin(a) * r) / sx]; }); const pts = curvePoints(V, corner); const xs = pts.map((p) => p[0]); const ys = pts.map((p) => p[1]); const w = Math.max(...xs) - Math.min(...xs); const h = Math.max(...ys) - Math.min(...ys);
const limit = PEBBLE_SHAPE.maxAspect; if (w > h * limit) { const k = (h * limit) / w; V = V.map(([x, y]) => [x * k, y]); } else if (h > w * limit) { const k = (w * limit) / h; V = V.map(([x, y]) => [x, y * k]); }
const m = moments(curvePoints(V, corner)); const k = Math.sqrt(PEBBLE_SHAPE.area / m.area); return V.map(([x, y]) => [(x - m.cx) * k, (y - m.cy) * k]); }
const paramsCache = new Map();
export function pebbleParams(id) { const key = id || '?'; const cached = paramsCache.get(key); if (cached) return cached; const r = pebbleRandom(pebbleHash(key)); const n = pickSides(r()); const verts = Array.from({ length: n }, () => ({ s: 0.86 + r() * 0.24, d: (r() - 0.5) * 0.35, p: r() * 6.28, })); r(); const sign = r() < 0.5 ? -1 : 1; const tilt = (sign * lerp(6, 12, r())) / 57.3; r(); const rot0 = Math.PI / 2 - Math.PI / n; const sx = lerp(0.92, 1.1, r());
const corner = smoothCorner(n, lerp(0.34, 0.45, r())); const P = { n, outline: baseOutline(n, verts, rot0, sx, corner), corner, tilt, side: -sign, breath: 0.5 + r() * 0.4, blinkEvery: 2.8 + r() * 3.5, blinkOff: r() * 10, lookEvery: 2.2 + r() * 3, lookOff: r() * 10, lookSeed: pebbleHash(key + '#l'), bob: r() * 6.28, }; if (paramsCache.size > 256) paramsCache.clear(); paramsCache.set(key, P); return P; }
export const PEBBLE_MOODS = ['think', 'read', 'write', 'run', 'reply', 'wait']; const MOOD_TOOL_WORDS = [
['write', ['edit', 'write', 'patch', 'replace', 'insert', 'create', 'apply', 'notebook', 'rename', 'move', 'delete', 'remove']], ['run', ['bash', 'shell', 'exec', 'command', 'terminal', 'run', 'process', 'script', 'test', 'build', 'install']], ['read', ['read', 'view', 'cat', 'open', 'grep', 'search', 'find', 'glob', 'list', 'ls', 'fetch', 'web', 'browse', 'get', 'query', 'lookup', 'inspect', 'scan']], ];
export function pebbleMoodFor(tool, interimKind, waiting) { if (waiting) return 'wait'; if (interimKind === 'prose') return 'reply'; const name = String(tool || '').toLowerCase(); if (!name) return 'think'; for (const [mood, words] of MOOD_TOOL_WORDS) { if (words.some((w) => name.includes(w))) return mood; }
return 'run'; }
const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
const smoothstep = (t) => { const x = clamp(t, 0, 1); return x * x * (3 - 2 * x); };
function moodPose(P, t, mood) {
  const s = Math.sin; const c = Math.cos;
  if (mood === 'think') {
    const ph = t * 1.15; const sway = s(ph); const lift = s(ph * 0.7 + 0.8);
    return { tx: sway * 1.1, ty: -0.9 + lift * 1.4, rot: P.side * (5.2 + sway * 3.2), sx: 1 - 0.035 * lift, sy: 1 + 0.035 * lift, lx: P.side * (6.2 + sway * 1.6), ly: -6.0 + s(ph * 1.3) * 0.8, eyeL: 0.82, eyeR: 0.94, eyeLDy: -1.1, eyeRDy: 0.7, eyeLeanExtra: P.side * -4, deformKind: 1, deformA: ph, deformB: lift };
  }
  if (mood === 'read') {
    const lineDur = 1.35; const u = (t % lineDur) / lineDur; const lineIdx = Math.floor(t / lineDur) % 3;
    let scanX; let returnPulse = 0;
    if (u < 0.76) { const p = u / 0.76; scanX = lerp(-8.2, 8.2, p + 0.06 * s(p * Math.PI * 2)); }
    else { const p = smoothstep((u - 0.76) / 0.24); scanX = lerp(8.2, -8.2, p); returnPulse = s(p * Math.PI); }
    const eyeS = (1 - 0.55 * returnPulse) * 0.92;
    return { tx: scanX * 0.14, ty: 1.0 - returnPulse * 0.8, rot: scanX * 0.36, sx: 1.025, sy: 0.975, lx: scanX, ly: -0.2 + lineIdx * 2.0, eyeL: eyeS, eyeR: eyeS, eyeLDy: 0, eyeRDy: 0, eyeLeanExtra: scanX * 0.45, deformKind: 2, deformA: 0, deformB: 0 };
  }
  if (mood === 'write') {
    const cyc = 1.55; const u = (t % cyc) / cyc;
    const tap = (start, dur) => (u < start || u > start + dur ? 0 : Math.pow(s(((u - start) / dur) * Math.PI), 1.4));
    const t1 = tap(0.06, 0.17); const t2 = tap(0.27, 0.17); const t3 = tap(0.48, 0.19);
    const hit = Math.max(t1, t2, t3); const tiltDir = t1 > 0 ? -1 : t2 > 0 ? 1 : t3 > 0 ? -0.7 : 0;
    const eyeS = 0.82 - hit * 0.14;
    return { tx: tiltDir * hit * 1.2, ty: 1.2 + hit * 1.8, rot: tiltDir * hit * 6.0 + P.side * 2.0, sx: 1 + 0.06 * hit, sy: 1 - 0.06 * hit, lx: lerp(-4.5, 4.5, clamp(u / 0.72, 0, 1)) * (u < 0.76 ? 1 : 0.4), ly: 5.2 + hit * 0.9, eyeL: eyeS, eyeR: eyeS, eyeLDy: 0, eyeRDy: 0, eyeLeanExtra: tiltDir * hit * 5, deformKind: 3, deformA: tiltDir * hit, deformB: hit };
  }
  if (mood === 'run') {
    const cyc = 0.92; const u = (t % cyc) / cyc; const amp = 0.62;
    let dy = 0; let sx = 1; let sy = 1; let rot = 0; let eyeS = 0.86;
    if (u < 0.18) { const p = s((u / 0.18) * Math.PI * 0.5); dy = 2.6 * p * amp; sx = 1 + 0.08 * p * amp; sy = 1 - 0.08 * p * amp; eyeS = 0.76; }
    else if (u < 0.62) { const p = (u - 0.18) / 0.44; const arc = s(p * Math.PI); dy = -6.0 * arc * amp + 2.6 * (1 - arc) * (1 - p); const stretch = s(p * Math.PI * 2) * 0.05 * amp; sx = 1 - Math.abs(stretch) - 0.03 * arc; sy = 1 + Math.abs(stretch) + 0.035 * arc; rot = c(p * Math.PI) * 5.0 * (Math.floor(t / cyc) % 2 ? 1 : -1); eyeS = 0.82; }
    else { const p = (u - 0.62) / 0.38; const damp = Math.exp(-5.5 * p) * s(p * Math.PI * 1.4); dy = 2.6 * damp * amp; sx = 1 + 0.085 * damp * amp; sy = 1 - 0.085 * damp * amp; eyeS = 0.84; }
    return { tx: 0, ty: dy, rot, sx, sy, lx: s(t * 2.2) * 3.4, ly: -1.6 + dy * 0.25, eyeL: eyeS, eyeR: eyeS, eyeLDy: 0, eyeRDy: 0, eyeLeanExtra: rot * 0.6, deformKind: 4, deformA: dy, deformB: 0 };
  }
  if (mood === 'reply') {
    const ph = t * 2.7; const nod = s(ph); const lift = Math.max(0, nod); const eyeS = 1.06 + 0.04 * lift;
    return { tx: 0, ty: -nod * 1.6, rot: s(ph * 0.5) * 3.4, sx: 1 - 0.038 * nod, sy: 1 + 0.038 * nod, lx: s(ph * 0.45) * 1.8, ly: -1.2 - nod * 1.4, eyeL: eyeS, eyeR: eyeS, eyeLDy: 0, eyeRDy: 0, eyeLeanExtra: 0, deformKind: 5, deformA: ph, deformB: 0 };
  }
  if (mood === 'wait') {
    const cyc = 2.3; const u = (t % cyc) / cyc;
    let hop = 0; let crouch = 0; let tilt = 0; let eyeOpen = 1.12;
    if (u < 0.08) crouch = s((u / 0.08) * Math.PI * 0.5);
    else if (u < 0.24) hop = s(((u - 0.08) / 0.16) * Math.PI);
    else if (u < 0.38) hop = s(((u - 0.24) / 0.14) * Math.PI) * 0.72;
    else if (u < 0.86) { const p = (u - 0.38) / 0.48; const env = smoothstep(p / 0.18) * (1 - smoothstep((p - 0.82) / 0.18)); tilt = P.side * 9.0 * env; eyeOpen = 1.16 + 0.04 * env; }
    return { tx: tilt * 0.1, ty: crouch * 1.8 - hop * 3.8, rot: tilt + hop * P.side * 3.2, sx: 1 + crouch * 0.065 - hop * 0.045, sy: 1 - crouch * 0.065 + hop * 0.045, lx: 0, ly: -1.6 - hop * 1.5, eyeL: eyeOpen, eyeR: eyeOpen, eyeLDy: -tilt * 0.08, eyeRDy: tilt * 0.08, eyeLeanExtra: -tilt * 0.3, deformKind: 6, deformA: tilt, deformB: 0 };
  }
  return null;
}
function applySoftDeform(px, py, pose) {
  if (!pose) return [px, py];
  const k = pose.deformKind;
  if (k === 1) { const top = clamp(-py / 45, 0, 1); return [px + Math.sin(pose.deformA + py * 0.05) * 1.3, py - top * (1.4 + 0.9 * pose.deformB)]; }
  if (k === 2) { const bot = clamp(py / 45, 0, 1); return [px * (1 + 0.025 * bot), py + bot * 1.0]; }
  if (k === 3) { const top = clamp(-py / 45, 0, 1); return [px + pose.deformA * top * 3.2, py + pose.deformB * top * 2.2]; }
  if (k === 4) { const bot = clamp(py / 45, 0, 1); const sq = clamp(pose.deformA / 3.5, 0, 1); return [px * (1 + 0.07 * sq * bot), py - 1.6 * sq * bot]; }
  if (k === 5) { return [px, py + Math.sin(pose.deformA + px * 0.04) * 1.0]; }
  if (k === 6) { const top = clamp(-py / 45, 0, 1); return [px + pose.deformA * 0.14 * top, py]; }
  return [px, py];
}
function lookTarget(P, i) { const q = pebbleRandom((P.lookSeed ^ Math.imul(i + 1, 2654435761)) >>> 0); const r1 = q(); const r2 = q(); const r3 = q(); return [P.side * (3 + r1 * 6) - (r2 < 0.2 ? P.side * 8 : 0), -2 + r3 * 4]; }
export function pebbleFrame(P, t, busy, g = { k: 0, gx: 0, gy: 0, eye: 1 }, subBot = false, mood = '') {
  const activeMood = mood || (busy ? 'think' : '');
  const pose = activeMood ? moodPose(P, t, activeMood) : null;
  const subScale = subBot ? 0.84 : 1;
  const breathe = pose ? 1 : 1 + 0.018 * Math.sin(t * P.breath * Math.PI);
  const tx = (pose ? pose.tx : 0) * subScale;
  const ty = (pose ? pose.ty : Math.sin(t * 1.2 + P.bob) * 0.6) * subScale;
  const scaleX = subScale * breathe * (pose ? pose.sx : 1);
  const scaleY = subScale * breathe * (pose ? pose.sy : 1);
  const V = P.outline.map(([x, y]) => {
    const [dx, dy] = applySoftDeform(x * scaleX, y * scaleY, pose);
    return [50 + tx + dx, 50 + ty + dy];
  });
  const c = subBot ? Math.min(0.5, Math.max(0.4, P.corner)) : P.corner;
  const bp = ((t + P.blinkOff) % P.blinkEvery) / P.blinkEvery;
  const blink = t > 0 && bp > 0.965 ? Math.max(0.12, Math.abs(Math.cos(((bp - 0.965) / 0.035) * Math.PI))) : 1;
  let lx; let ly;
  if (pose) { lx = pose.lx; ly = pose.ly; }
  else {
    const seg = (t + P.lookOff) / P.lookEvery; const k = Math.floor(seg); const f = seg - k;
    const a = lookTarget(P, k); const b = lookTarget(P, k + 1);
    const e = f < 0.85 ? 0 : (1 - Math.cos(((f - 0.85) / 0.15) * Math.PI)) / 2;
    lx = lerp(a[0], b[0], e); ly = lerp(a[1], b[1], e);
  }
  lx = lerp(lx, g.gx, g.k) * (subBot ? 0.85 : 1); ly = lerp(ly, g.gy, g.k) * (subBot ? 0.85 : 1);
  const w = subBot ? 4.4 : 5;
  const baseH = subBot ? 7.6 : 9.5;
  const hL = baseH * clamp(blink * (g.eye ?? 1) * (pose ? pose.eyeL : 1), 0.12, 1.25) * (1 + 0.08 * g.k);
  const hR = baseH * clamp(blink * (g.eye ?? 1) * (pose ? pose.eyeR : 1), 0.12, 1.25) * (1 + 0.08 * g.k);
  const gap = subBot ? 17.6 : 19;
  const lean = (-P.side * (subBot ? 10 : 14) + (pose ? pose.eyeLeanExtra : 0)) * (1 - g.k);
  const ex = 50 + tx + lx;
  const ey = (subBot ? 48.5 : 47) + ty + ly;
  const eyeL = (cx, cy, h) => ({ x: cx - w, y: cy - h, width: w * 2, height: h * 2, rx: Math.min(w, h), cx, cy, lean });
  const corners = cornersOf(V, c);
  return {
    corners,
    pathD: pebblePath(corners),
    bodyRotDeg: P.tilt * 57.3 + (pose ? pose.rot : Math.sin(t * 0.6 + P.bob) * 1.5),
    eyes: [eyeL(ex - gap / 2, ey + (pose ? pose.eyeLDy : 0) * subScale, hL), eyeL(ex + gap / 2, ey + (pose ? pose.eyeRDy : 0) * subScale, hR)],
  };
}
export function pebblePath(corners) { const f = (v) => v.toFixed(2); let d = ''; corners.forEach(([ax, ay, vx, vy, bx, by], i) => { d += `${i ? 'L' : 'M'}${f(ax)} ${f(ay)}Q${f(vx)} ${f(vy)} ${f(bx)} ${f(by)}`; }); return d + 'Z'; }
