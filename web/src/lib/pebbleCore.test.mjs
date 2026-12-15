import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  PEBBLE_SHAPE,
  normalizePebbleAvatar,
  pebbleMoodFor,
  pebbleFrame,
  pebbleHash,
  pebbleParams,
  randomPebbleAvatar,
  resolvePebbleSeed,
} from './pebbleCore.js';

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, '../../..');
const golden = JSON.parse(readFileSync(resolve(root, 'testdata/pebble/golden.json'), 'utf8'));
const near = (a, b, label) => assert.ok(Math.abs(a - b) <= 1e-3, `${label}: ${a} vs ${b}`);
const nearAll = (a, b, label) => {
  assert.equal(a.length, b.length, `${label} length`);
  a.forEach((v, i) => (Array.isArray(v) ? nearAll(v, b[i], `${label}[${i}]`) : near(v, b[i], `${label}[${i}]`)));
};

test('site copy of the pebble core is identical to the web core', () => {
  assert.equal(readFileSync(resolve(root, 'site/pebble-core.js'), 'utf8'), readFileSync(resolve(here, 'pebbleCore.js'), 'utf8'));
});

test('avatar values normalize and resolve like the golden data', () => {
  for (const c of golden.avatars) {
    assert.equal(normalizePebbleAvatar(c.avatar), c.normalized, c.avatar);
    assert.equal(resolvePebbleSeed(c.id, c.avatar), c.seed, c.avatar);
  }
});

test('work moods are classified like the golden data', () => {
  for (const c of golden.moods) assert.equal(pebbleMoodFor(c.tool, c.interimKind, c.waiting), c.mood, c.tool);
});

test('generated stones match the golden data', () => {
  for (const c of golden.cases) {
    assert.equal(pebbleHash(c.seed), c.hash, c.seed);
    const P = pebbleParams(c.seed);
    for (const k of ['n', 'side', 'lookSeed']) assert.equal(P[k], c.params[k], `${c.seed} ${k}`);
    for (const k of ['corner', 'tilt', 'breath', 'blinkEvery', 'blinkOff', 'lookEvery', 'lookOff', 'bob']) near(P[k], c.params[k], `${c.seed} ${k}`);
    nearAll(P.outline, c.params.outline, `${c.seed} outline`);
    for (const f of c.frames) {
      const got = pebbleFrame(P, f.t, f.busy, f.gaze ?? undefined, f.subBot, f.mood);
      const label = `${c.seed} t=${f.t} busy=${f.busy} sub=${f.subBot}`;
      nearAll(got.corners, f.corners, `${label} corners`);
      near(got.bodyRotDeg, f.bodyRotDeg, `${label} rot`);
      nearAll(got.eyes.map((e) => [e.cx, e.cy, e.width, e.height, e.rx, e.lean]), f.eyes, `${label} eyes`);
    }
  }
});

test('random avatars are valid custom values', () => {
  let i = 0;
  const seq = [0, 0.5, 0.999, 0.25, 0.75, 0.1, 0.9, 0.33];
  const v = randomPebbleAvatar(() => seq[i++ % seq.length]);
  assert.match(v, /^pebble:[a-z0-9]{8}$/);
  assert.equal(normalizePebbleAvatar(v), v);
  assert.notEqual(resolvePebbleSeed('bot-a', v), 'bot-a');
});

function outlineStats(seed) {
  const f = pebbleFrame(pebbleParams(seed), 0, false);
  const r = (f.bodyRotDeg * Math.PI) / 180;
  const C = Math.cos(r);
  const S = Math.sin(r);
  const pts = [];
  for (const [ax, ay, vx, vy, bx, by] of f.corners) {
    for (let k = 0; k < 16; k++) {
      const t = k / 16;
      const u = 1 - t;
      const x = u * u * ax + 2 * u * t * vx + t * t * bx;
      const y = u * u * ay + 2 * u * t * vy + t * t * by;
      pts.push([50 + C * (x - 50) - S * (y - 50), 50 + S * (x - 50) + C * (y - 50)]);
    }
  }
  let area = 0;
  let cx = 0;
  let cy = 0;
  let turn = 0;
  for (let i = 0; i < pts.length; i++) {
    const [x0, y0] = pts[i];
    const [x1, y1] = pts[(i + 1) % pts.length];
    const [x2, y2] = pts[(i + 2) % pts.length];
    const c = x0 * y1 - x1 * y0;
    area += c;
    cx += (x0 + x1) * c;
    cy += (y0 + y1) * c;
    const cross = (x1 - x0) * (y2 - y1) - (y1 - y0) * (x2 - x1);
    if (cross < -1e-6) turn++;
  }
  const xs = pts.map((p) => p[0]);
  const ys = pts.map((p) => p[1]);
  const w = Math.max(...xs) - Math.min(...xs);
  const h = Math.max(...ys) - Math.min(...ys);
  return {
    area: Math.abs(area / 2),
    cx: cx / (3 * area),
    cy: cy / (3 * area),
    concave: turn,
    aspect: Math.max(w, h) / Math.min(w, h),
    margin: Math.min(...xs, ...ys, 100 - Math.max(...xs), 100 - Math.max(...ys)),
  };
}

test('generated outlines stay centered, same size, convex and inside the frame', () => {
  for (let i = 0; i < 3000; i++) {
    const seed = `bot-${i}`;
    const s = outlineStats(seed);
    assert.ok(Math.abs(s.area - PEBBLE_SHAPE.area) < PEBBLE_SHAPE.area * 0.01, `${seed} area ${s.area}`);
    assert.ok(Math.hypot(s.cx - 50, s.cy - 50) < 0.65, `${seed} centroid ${s.cx},${s.cy}`);
    assert.equal(s.concave, 0, `${seed} concave`);
    assert.ok(s.aspect <= 1.36, `${seed} aspect ${s.aspect}`);
    assert.ok(s.margin >= 4, `${seed} margin ${s.margin}`);
  }
});

test('every work mood keeps the stone and eyes inside the frame', () => {
  for (let i = 0; i < 300; i++) {
    const P = pebbleParams(`bot-${i}`);
    for (const mood of ['think', 'read', 'write', 'run', 'reply', 'wait']) {
      for (let t = 0; t < 6; t += 0.13) {
        const f = pebbleFrame(P, t, true, undefined, false, mood);
        const r = (f.bodyRotDeg * Math.PI) / 180;
        for (const [ax, ay, vx, vy, bx, by] of f.corners) {
          for (let k = 0; k <= 8; k++) {
            const q = k / 8;
            const u = 1 - q;
            const x = u * u * ax + 2 * u * q * vx + q * q * bx - 50;
            const y = u * u * ay + 2 * u * q * vy + q * q * by - 50;
            const X = 50 + Math.cos(r) * x - Math.sin(r) * y;
            const Y = 50 + Math.sin(r) * x + Math.cos(r) * y;
            assert.ok(X > 0.5 && X < 99.5 && Y > 0.5 && Y < 99.5, `bot-${i} ${mood} t=${t} ${X},${Y}`);
          }
        }
        for (const e of f.eyes) assert.ok(e.y > 15 && e.y + e.height < 85, `bot-${i} ${mood} eyes`);
      }
    }
  }
});

test('resting stones never freeze mid-blink', () => {
  for (let i = 0; i < 3000; i++) {
    const f = pebbleFrame(pebbleParams(`bot-${i}`), 0, false);
    assert.equal(f.eyes[0].height, 19, `bot-${i}`);
  }
});
