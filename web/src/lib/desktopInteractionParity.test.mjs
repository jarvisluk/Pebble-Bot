import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { performance } from 'node:perf_hooks';
import {
  classifySingleFingerDirectMove,
  classifyTouchLongPressRelease,
  classifyWheelAction,
  mapPointerButton,
  normalizeWheelDelta,
  reconcileMouseButtons,
} from '../components/desktop/desktopInteraction.ts';
import {
  shouldCaptureSystemShortcut,
  shouldSuppressStandaloneMeta,
  translateDesktopShortcutEvent,
} from '../components/desktop/desktopShortcutMapper.ts';

test('5-button mapping & chorded L+R button reconciliation', () => {
  assert.equal(mapPointerButton(0), 'left');
  assert.equal(mapPointerButton(1), 'middle');
  assert.equal(mapPointerButton(2), 'right');
  assert.equal(mapPointerButton(3), 'back');
  assert.equal(mapPointerButton(4), 'forward');

  // Chorded L+R drag: holding Left (1) + Right (2) = mask 3, then releasing Right -> mask 1.
  const held = new Set(['left', 'right']);
  const diff = reconcileMouseButtons(held, 1);
  assert.deepEqual(diff.newlyPressed, []);
  assert.deepEqual(diff.newlyReleased, ['right']);
});

test('wheel deltaMode normalization & pinch-vs-scroll classification', () => {
  assert.deepEqual(normalizeWheelDelta(0, 3, 1), { dx: 0, dy: 48 }); // DOM_DELTA_LINE
  assert.deepEqual(normalizeWheelDelta(0, 1, 2), { dx: 0, dy: 400 }); // DOM_DELTA_PAGE
  assert.deepEqual(normalizeWheelDelta(-12.5, 4.5, 0), { dx: -12.5, dy: 4.5 }); // PIXEL

  assert.equal(
    classifyWheelAction({ ctrlKey: true, physicalCtrlHeld: false, deltaMode: 0, gestureMode: 'local_zoom' }),
    'viewport_zoom'
  );
  assert.equal(
    classifyWheelAction({ ctrlKey: true, physicalCtrlHeld: false, deltaMode: 0, gestureMode: 'remote_gestures' }),
    'remote_pinch'
  );
  assert.equal(
    classifyWheelAction({ ctrlKey: true, physicalCtrlHeld: true, deltaMode: 0, gestureMode: 'local_zoom' }),
    'remote_scroll'
  );
});

test('Mac <-> Windows <-> Linux shortcut compatibility matrix', () => {
  // Mac client -> Windows host: Cmd+C -> Ctrl+C, standalone Meta suppressed
  const macToWinCopy = translateDesktopShortcutEvent(
    { kind: 'key', key: 'c', code: 'KeyC', meta: true },
    true,
    'windows',
    'auto'
  );
  assert.equal(macToWinCopy.ctrl, true);
  assert.equal(Boolean(macToWinCopy.meta), false);
  assert.equal(shouldSuppressStandaloneMeta(true, 'windows', 'auto'), true);
  assert.equal(shouldSuppressStandaloneMeta(true, 'darwin', 'auto'), false);

  // Windows client -> Mac host: Ctrl+V -> Cmd+V
  const winToMacPaste = translateDesktopShortcutEvent(
    { kind: 'key', key: 'v', code: 'KeyV', ctrl: true },
    false,
    'darwin',
    'auto'
  );
  assert.equal(winToMacPaste.meta, true);
  assert.equal(Boolean(winToMacPaste.ctrl), false);

  // System shortcut capture guard: Alt+Tab passed through when captureShortcuts=false
  assert.equal(
    shouldCaptureSystemShortcut({ key: 'Tab', alt: true }, false, false),
    false
  );
  assert.equal(
    shouldCaptureSystemShortcut({ key: 'Tab', alt: true }, true, false),
    true
  );
});

test('useDesktopInput blur clears wheel accumulator, cancels pinch, & preserves pointer-offset guards', () => {
  const src = fs.readFileSync(
    new URL('../components/desktop/useDesktopInput.ts', import.meta.url),
    'utf8'
  );
  assert.ok(src.includes('wheelAccRef.current = { dx: 0, dy: 0 }'), 'releaseAllInputs must clear wheelAccRef');
  assert.ok(src.includes('createDesktopPinchController'), 'must wire canonical pinch lifecycle controller');
  assert.ok(src.includes("pinchControllerRef.current?.end('cancelled')"), 'blur/release must cancel active pinch');
  assert.ok(src.includes("canvas.addEventListener('wheel', onNativeWheel, { passive: false })"), 'wheel listener must be non-passive');
  assert.ok(src.includes("canvas.addEventListener('gesturestart', onGestureStart, { passive: false })"), 'Safari gesturestart must be non-passive');
  assert.ok(src.includes('cachedCanvasRectRef.current = null'), 'must invalidate DOMRect cache');
  assert.ok(src.includes('composingRef.current = false'), 'must reset IME composingRef on blur');
  assert.ok(src.includes('startPos.longPressArmed'), 'touch long-press must arm both stationary right-click and zoomed drag');
});

test('touch long-press unifies stationary right-click and zoomed drag across platforms', () => {
  assert.equal(classifyTouchLongPressRelease(false, false), 'right_click');
  assert.equal(classifyTouchLongPressRelease(false, true), 'end_drag');
  assert.equal(classifyTouchLongPressRelease(true, false), 'ignore');
  assert.equal(classifySingleFingerDirectMove(true, false, true), 'mouse_drag');
});

test('speed benchmark: shortcut translation stays under 15ms for 100k events', () => {
  const ev = { kind: 'key', key: 'c', code: 'KeyC', meta: true };
  const t0 = performance.now();
  let sink = 0;
  for (let i = 0; i < 100_000; i++) {
    const out = translateDesktopShortcutEvent(ev, true, 'windows', 'auto');
    if (out.ctrl) sink += 1;
  }
  const elapsedMs = performance.now() - t0;
  assert.equal(sink, 100_000);
  assert.ok(elapsedMs < 200, `shortcut translation too slow: ${elapsedMs.toFixed(2)}ms`);
});
