import assert from 'node:assert/strict';
import test from 'node:test';
import { pebbleFrame, pebbleParams, resolvePebbleSeed } from './pebbleAvatar.ts';

test('resolvePebbleSeed maps pebble variants and legacy aliases and falls back to bot id', () => {
  assert.equal(resolvePebbleSeed('assistant', 'pebble-1'), 'pebble-v6');
  assert.equal(resolvePebbleSeed('assistant', 'pebble-2'), 'pebble-v1');
  assert.equal(resolvePebbleSeed('assistant', 'pebble-7'), 'pebble-v15');
  assert.equal(resolvePebbleSeed('assistant', 'cat'), 'pebble-v1');
  assert.equal(resolvePebbleSeed('assistant', 'sprout'), 'pebble-v15');
  assert.equal(resolvePebbleSeed('assistant', 'blob'), 'assistant');
  assert.equal(resolvePebbleSeed('assistant', undefined), 'assistant');
  assert.equal(resolvePebbleSeed('assistant', 'nonexistent'), 'assistant');
  assert.equal(resolvePebbleSeed('', 'blob'), '?');
});

test('pebbleParams is deterministic, cached, and satisfies geometry invariants across seeds', () => {
  const p1 = pebbleParams('assistant');
  const p2 = pebbleParams('assistant');
  assert.equal(p1, p2, 'repeated lookups should return cached params');
  assert.equal(pebbleParams(''), pebbleParams('?'));

  const seeds = ['assistant', 'coder', 'pebble-v1', 'pebble-v6', 'pebble-v15', 'pebble-v30', 'alpha', 'beta', 'gamma'];
  for (const seed of seeds) {
    const p = pebbleParams(seed);
    assert.ok([4, 5, 6].includes(p.n), `unexpected vertex count ${p.n} for ${seed}`);
    assert.equal(p.verts.length, p.n);
    assert.ok(p.sx >= 0.95 && p.sx <= 1.08, `sx out of bounds for ${seed}`);
    assert.ok(p.corner >= 0.36 && p.corner <= 0.44, `corner out of bounds for ${seed}`);
    assert.ok(p.side === -1 || p.side === 1);
    assert.equal(p.side, -Math.sign(p.tilt));
    assert.ok(Math.abs(p.tilt * 57.3) >= 6 && Math.abs(p.tilt * 57.3) <= 12);
    assert.ok(p.breath >= 0.5 && p.breath <= 0.9);
    assert.ok(p.blinkEvery >= 2.8 && p.blinkEvery <= 6.3);
    assert.ok(p.lookEvery >= 2.2 && p.lookEvery <= 5.2);
  }
});

test('pebbleFrame produces valid closed SVG path and consistent eye geometry', () => {
  const params = pebbleParams('assistant');
  const frame = pebbleFrame(params, 1.25, false);

  assert.match(frame.pathD, /^M-?\d+\.\d{2} -?\d+\.\d{2}.*Z$/);
  assert.equal(frame.pathD.includes('NaN'), false);
  assert.equal(frame.pathD.includes('Infinity'), false);
  assert.equal((frame.pathD.match(/Q/g) || []).length, params.n);
  assert.equal(Number.isFinite(frame.bodyRotDeg), true);

  const [eyeL, eyeR] = frame.eyes;
  assert.equal(eyeL.width, 10);
  assert.equal(eyeR.width, 10);
  assert.ok(Math.abs(eyeR.cx - eyeL.cx - 19) < 1e-9, 'eye gap should be 19 units');
  assert.equal(eyeL.cy, eyeR.cy);
  assert.equal(eyeL.height, eyeR.height);
  assert.ok(Math.abs(eyeL.x - (eyeL.cx - 5)) < 1e-9);
  assert.ok(Math.abs(eyeL.y - (eyeL.cy - eyeL.height / 2)) < 1e-9);
  assert.ok(Math.abs(eyeL.rx - Math.min(5, eyeL.height / 2)) < 1e-9);
});

test('pebbleFrame handles busy scan, blink clamp, and pointer gaze override', () => {
  const params = pebbleParams('pebble-v6');

  const busyA = pebbleFrame(params, 0.35, true);
  const busyB = pebbleFrame(params, 1.05, true);
  assert.notEqual(busyA.eyes[0].cx, busyB.eyes[0].cx);

  const tBlink = params.blinkEvery * 10 + 0.9825 * params.blinkEvery - params.blinkOff;
  const blinked = pebbleFrame(params, tBlink, false);
  assert.ok(Math.abs(blinked.eyes[0].height - 9.5 * 0.12 * 2) < 1e-6);

  const tOpen = params.blinkEvery * 10 + 0.5 * params.blinkEvery - params.blinkOff;
  const gazed = pebbleFrame(params, tOpen, false, { k: 1, gx: 8, gy: -4, eye: 0.5 });
  const expectedCenterX = 50 + 8;
  assert.ok(Math.abs((gazed.eyes[0].cx + gazed.eyes[1].cx) / 2 - expectedCenterX) < 1e-9);
  assert.equal(Math.abs(gazed.eyes[0].lean), 0, 'full gaze should zero idle eye lean');
  assert.ok(Math.abs(gazed.eyes[0].height - 9.5 * 0.5 * 1.08 * 2) < 1e-6);
});
