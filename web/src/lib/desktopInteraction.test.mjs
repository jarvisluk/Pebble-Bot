import assert from 'node:assert/strict';
import test from 'node:test';
import {
  INITIAL_VIEWPORT,
  applyViewportPan,
  applyViewportZoom,
  clampViewport,
  extractShortcutKeyDelta,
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
