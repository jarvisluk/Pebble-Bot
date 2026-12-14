import assert from 'node:assert/strict';
import test from 'node:test';
import {
  INITIAL_VIEWPORT,
  applyViewportPan,
  applyViewportZoom,
  clampViewport,
  classifySingleFingerDirectMove,
  classifyTwoFingerGesture,
  computeTwoFingerWheelDelta,
  extractShortcutKeyDelta,
  formatDesktopBitrate,
  formatDesktopFps,
  isTwoFingerRightClickTap,
  isViewportZoomed,
  snapViewportAfterGesture,
} from '../components/desktop/desktopInteraction.ts';

test('viewport zoom clamps bounds and snaps near 1x', () => {
  const z = applyViewportZoom(INITIAL_VIEWPORT, 2.5, 120, 260, 0, 0, 400, 800);
  assert.equal(isViewportZoomed(z), true);
  assert.equal(z.scale, 2.5);

  const clamped = clampViewport({ scale: 2, offsetX: 999, offsetY: -999 }, 400, 600);
  assert.equal(clamped.offsetX, 200);
  assert.equal(clamped.offsetY, -300);

  const panned = applyViewportPan(clamped, -50, 50, 400, 600);
  assert.equal(panned.offsetX, 150);
  assert.equal(panned.offsetY, -250);

  const snapped = snapViewportAfterGesture({ scale: 1.02, offsetX: 12, offsetY: -8 }, 400, 600);
  assert.deepEqual(snapped, INITIAL_VIEWPORT);
});

test('extractShortcutKeyDelta matches single ASCII letter or digit', () => {
  assert.deepEqual(extractShortcutKeyDelta('', 'c'), { key: 'c', code: 'KeyC' });
  assert.deepEqual(extractShortcutKeyDelta('ab', 'abZ'), { key: 'z', code: 'KeyZ' });
  assert.deepEqual(extractShortcutKeyDelta('', '7'), { key: '7', code: 'Digit7' });
  assert.equal(extractShortcutKeyDelta('', 'xy'), null);
  assert.equal(extractShortcutKeyDelta('a', ''), null);
});

test('two-finger gestures classify scroll, pinch, right-click tap, and natural wheel delta', () => {
  assert.equal(classifyTwoFingerGesture(4, 5), 'pending');
  assert.equal(classifyTwoFingerGesture(3, 14), 'scroll');
  assert.equal(classifyTwoFingerGesture(18, 6), 'pinch');
  assert.equal(classifyTwoFingerGesture(14, 30), 'scroll');

  assert.equal(isTwoFingerRightClickTap(180), true);
  assert.equal(isTwoFingerRightClickTap(400), true);
  assert.equal(isTwoFingerRightClickTap(450), false);

  const deltaUp = computeTwoFingerWheelDelta(-10, -20);
  assert.ok(deltaUp.dx > 0);
  assert.ok(deltaUp.dy > 0);
  const deltaClamped = computeTwoFingerWheelDelta(0, -500);
  assert.equal(deltaClamped.dy, 120);
});

test('single-finger move pans zoomed viewport and requires long press for mouse drag', () => {
  assert.equal(classifySingleFingerDirectMove(true, false, false), 'viewport_pan');
  assert.equal(classifySingleFingerDirectMove(true, true, false), 'viewport_pan');
  assert.equal(classifySingleFingerDirectMove(true, false, true), 'mouse_drag');
  assert.equal(classifySingleFingerDirectMove(false, false, false), 'mouse_drag');
  assert.equal(classifySingleFingerDirectMove(false, true, false), 'ignore');
});

test('telemetry formats fps and bitrate cleanly', () => {
  assert.equal(formatDesktopFps(60, false), '—');
  assert.equal(formatDesktopFps(60, true), '60 fps');
  assert.equal(formatDesktopBitrate(2400, false), '—');
  assert.equal(formatDesktopBitrate(0, true), '0 kbps');
  assert.equal(formatDesktopBitrate(480, true), '480 kbps');
  assert.equal(formatDesktopBitrate(2400, true), '2.4 Mbps');
});
