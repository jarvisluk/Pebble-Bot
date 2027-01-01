import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { classifyAndNormalizeWheel } from '../components/desktop/desktopInputCoalescer.ts';
import {
  encodeWrappedInputEventControl,
  encodeWrappedMouseWheelControl,
} from '../components/desktop/desktopVideoWorkerCore.ts';
import {
  INITIAL_VIEWPORT,
  LONG_PRESS_RIGHT_CLICK_DELAY_MS,
  applyViewportPan,
  applyViewportZoom,
  buildRemoteQuickShortcut,
  buttonsFromBitmask,
  clampViewport,
  classifySingleFingerDirectMove,
  classifyTwoFingerGesture,
  classifyWheelAction,
  computeNextClickCount,
  computeTwoFingerWheelDelta,
  computeWheelZoomFactor,
  createDesktopPinchController,
  extractShortcutKeyDelta,
  formatDesktopBitrate,
  formatDesktopFps,
  getActiveDragButton,
  isDragMovement,
  isTapAndDragStart,
  isTwoFingerRightClickTap,
  isViewportZoomed,
  mapPointerButton,
  normalizeWheelDelta,
  reconcileMouseButtons,
  resolveInitialDesktopGestureMode,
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
  const maxZoom = applyViewportZoom(INITIAL_VIEWPORT, 10, 200, 300, 0, 0, 400, 600);
  assert.equal(maxZoom.scale, 6);
  const resetFrom6x = applyViewportZoom(maxZoom, 1 / 6, 200, 300, 0, 0, 400, 600);
  assert.deepEqual(resetFrom6x, INITIAL_VIEWPORT);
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

test('single-finger move pans zoomed viewport and requires long press or tap-drag for mouse drag', () => {
  assert.equal(classifySingleFingerDirectMove(true, false, false), 'viewport_pan');
  assert.equal(classifySingleFingerDirectMove(true, true, false), 'viewport_pan');
  assert.equal(classifySingleFingerDirectMove(true, false, true), 'mouse_drag');
  assert.equal(classifySingleFingerDirectMove(false, false, false), 'mouse_drag');
  assert.equal(classifySingleFingerDirectMove(false, true, false), 'ignore');
  assert.equal(LONG_PRESS_RIGHT_CLICK_DELAY_MS, 500);
  assert.equal(isTapAndDragStart({ at: 1000, x: 100, y: 100 }, 110, 108, 1200), true);
  assert.equal(isTapAndDragStart({ at: 1000, x: 100, y: 100 }, 140, 100, 1200), false);
  assert.equal(isTapAndDragStart({ at: 1000, x: 100, y: 100 }, 105, 105, 1450), false);
  assert.equal(isTapAndDragStart(null, 100, 100, 1200), false);
});

test('telemetry formats fps and bitrate cleanly', () => {
  assert.equal(formatDesktopFps(60, false), '—');
  assert.equal(formatDesktopFps(60, true), '60 fps');
  assert.equal(formatDesktopBitrate(2400, false), '—');
  assert.equal(formatDesktopBitrate(0, true), '0 kbps');
  assert.equal(formatDesktopBitrate(480, true), '480 kbps');
  assert.equal(formatDesktopBitrate(2400, true), '2.4 Mbps');
});

test('mouse button mapping supports left, middle, right, back (X1), and forward (X2) with chord reconciliation', () => {
  assert.equal(mapPointerButton(0), 'left');
  assert.equal(mapPointerButton(1), 'middle');
  assert.equal(mapPointerButton(2), 'right');
  assert.equal(mapPointerButton(3), 'back');
  assert.equal(mapPointerButton(4), 'forward');
  assert.deepEqual(buttonsFromBitmask(1 | 2 | 8 | 16), ['left', 'right', 'back', 'forward']);
  assert.deepEqual(buttonsFromBitmask(0), []);

  // Holding left, then pressing right (chorded drag)
  const held = new Set(['left']);
  assert.deepEqual(reconcileMouseButtons(held, 1 | 2), {
    newlyPressed: ['right'],
    newlyReleased: [],
  });
  held.add('right');
  assert.equal(getActiveDragButton(held), 'left');

  // Releasing left while right stays held
  assert.deepEqual(reconcileMouseButtons(held, 2), {
    newlyPressed: [],
    newlyReleased: ['left'],
  });
  held.delete('left');
  assert.equal(getActiveDragButton(held), 'right');

  // Blur / outside-window release (buttons === 0)
  assert.deepEqual(reconcileMouseButtons(held, 0), {
    newlyPressed: [],
    newlyReleased: ['right'],
  });
  held.delete('right');
  assert.equal(getActiveDragButton(held), undefined);
});

test('multi-click counter tracks single, double, and triple clicks and drag threshold separates click from drag', () => {
  const init = { at: 0, x: 0, y: 0, button: 'left', count: 0 };
  const c1 = computeNextClickCount(init, { at: 1000, x: 50, y: 50, button: 'left' });
  assert.equal(c1.count, 1);
  const c2 = computeNextClickCount(c1.meta, { at: 1180, x: 53, y: 48, button: 'left' });
  assert.equal(c2.count, 2);
  const c3 = computeNextClickCount(c2.meta, { at: 1350, x: 52, y: 51, button: 'left' });
  assert.equal(c3.count, 3);
  const c4 = computeNextClickCount(c3.meta, { at: 1500, x: 52, y: 51, button: 'left' });
  assert.equal(c4.count, 3);
  const diffBtn = computeNextClickCount(c3.meta, { at: 1550, x: 52, y: 51, button: 'right' });
  assert.equal(diffBtn.count, 1);
  const tooSlow = computeNextClickCount(c1.meta, { at: 1600, x: 50, y: 50, button: 'left' });
  assert.equal(tooSlow.count, 1);

  assert.equal(isDragMovement(10, 10, 12, 11), false);
  assert.equal(isDragMovement(10, 10, 15, 10), true);
});

test('2D wheel normalization distinguishes trackpad pinch-to-zoom from physical Ctrl+wheel remote scroll', () => {
  assert.deepEqual(normalizeWheelDelta(12, -24, 0), { dx: 12, dy: -24 });
  assert.deepEqual(normalizeWheelDelta(2, 3, 1), { dx: 32, dy: 48 });
  assert.deepEqual(normalizeWheelDelta(0, 1, 2), { dx: 0, dy: 400 });

  // Trackpad pinch synthesizes ctrlKey without physical Ctrl key held:
  // defaults to remote host pinch on desktop, and local viewport zoom on touch or explicit opt-in.
  assert.equal(
    classifyWheelAction({ ctrlKey: true, physicalCtrlHeld: false, altKey: false, metaKey: false, deltaMode: 0 }),
    'remote_pinch'
  );
  assert.equal(
    classifyWheelAction({
      ctrlKey: true,
      physicalCtrlHeld: false,
      altKey: false,
      metaKey: false,
      deltaMode: 0,
      isTouchDevice: true,
    }),
    'viewport_zoom'
  );
  assert.equal(
    classifyWheelAction({
      ctrlKey: true,
      physicalCtrlHeld: false,
      altKey: false,
      metaKey: false,
      deltaMode: 0,
      gestureMode: 'local_zoom',
    }),
    'viewport_zoom'
  );
  assert.equal(resolveInitialDesktopGestureMode(null, false), 'remote_gestures');
  assert.equal(resolveInitialDesktopGestureMode(null, true), 'local_zoom');
  assert.equal(resolveInitialDesktopGestureMode('local_zoom', false), 'local_zoom');
  assert.equal(resolveInitialDesktopGestureMode('remote_gestures', true), 'remote_gestures');
  // Physical Ctrl+wheel forwards to remote desktop
  assert.equal(
    classifyWheelAction({ ctrlKey: true, physicalCtrlHeld: true, altKey: false, metaKey: false, deltaMode: 0 }),
    'remote_scroll'
  );
  // Normal 2D scroll
  assert.equal(
    classifyWheelAction({ ctrlKey: false, physicalCtrlHeld: false, altKey: false, metaKey: false, deltaMode: 0 }),
    'remote_scroll'
  );

  assert.ok(computeWheelZoomFactor(-20) > 1);
  assert.ok(computeWheelZoomFactor(20) < 1);
  assert.equal(computeWheelZoomFactor(0), 1);

  // Pinch controller emits began -> changed -> ended lifecycle phases.
  const emitted = [];
  let pendingTimer = null;
  const ctrl = createDesktopPinchController({
    endDelayMs: 140,
    onEmit: (s) => emitted.push(s),
    schedule: (fn) => {
      pendingTimer = fn;
      return fn;
    },
    cancel: (h) => {
      if (pendingTimer === h) pendingTimer = null;
    },
  });
  ctrl.handleWheelPinch(-15, { nx: 0.4, ny: 0.6 });
  ctrl.handleWheelPinch(-10, { nx: 0.4, ny: 0.6 });
  assert.equal(emitted.length, 2);
  assert.equal(emitted[0].phase, 'began');
  assert.equal(emitted[1].phase, 'changed');
  assert.ok(emitted[0].scale > 1);
  assert.ok(pendingTimer);
  pendingTimer();
  assert.equal(emitted.length, 3);
  assert.equal(emitted[2].phase, 'ended');
  ctrl.dispose();
});

test('quick remote shortcuts map accurately for macOS and non-macOS hosts', () => {
  assert.deepEqual(buildRemoteQuickShortcut('esc', true), { kind: 'key', key: 'Escape', code: 'Escape' });
  assert.deepEqual(buildRemoteQuickShortcut('tab', false), { kind: 'key', key: 'Tab', code: 'Tab' });
  assert.deepEqual(buildRemoteQuickShortcut('spotlight', true), { kind: 'key', key: ' ', code: 'Space', meta: true });
  assert.deepEqual(buildRemoteQuickShortcut('spotlight', false), { kind: 'key', key: ' ', code: 'Space', ctrl: true });
  assert.deepEqual(buildRemoteQuickShortcut('switch_window', true), { kind: 'key', key: 'Tab', code: 'Tab', meta: true });
  assert.deepEqual(buildRemoteQuickShortcut('switch_window', false), { kind: 'key', key: 'Tab', code: 'Tab', alt: true });
  assert.deepEqual(buildRemoteQuickShortcut('ctrl_alt_del', false), {
    kind: 'key',
    key: 'Delete',
    code: 'Delete',
    ctrl: true,
    alt: true,
  });
  assert.deepEqual(buildRemoteQuickShortcut('lock_screen', true), {
    kind: 'key',
    key: 'q',
    code: 'KeyQ',
    ctrl: true,
    meta: true,
  });
  assert.deepEqual(buildRemoteQuickShortcut('lock_screen', false), { kind: 'key', key: 'l', code: 'KeyL', meta: true });
  assert.deepEqual(buildRemoteQuickShortcut('copy', true), { kind: 'key', key: 'c', code: 'KeyC', meta: true });
  assert.deepEqual(buildRemoteQuickShortcut('paste', false), { kind: 'key', key: 'v', code: 'KeyV', ctrl: true });
});

test('discrete line vs continuous pixel wheel classification and wrapped encoding', () => {
  // Discrete vertical mouse wheel (DOM_DELTA_LINE) -> line unit, immediate
  const lineV = classifyAndNormalizeWheel({ deltaX: 0, deltaY: 3, deltaMode: 1 });
  assert.deepEqual(lineV, {
    dx: 0,
    dy: 3,
    scrollUnit: 'line',
    immediate: true,
    shift: false,
    ctrl: false,
    alt: false,
    meta: false,
  });

  // Discrete horizontal mouse wheel with Shift held -> strips shift so macOS does not double-transpose
  const lineHShift = classifyAndNormalizeWheel({ deltaX: -120, deltaY: 0, deltaMode: 0, shiftKey: true });
  assert.deepEqual(lineHShift, {
    dx: -3,
    dy: 0,
    scrollUnit: 'line',
    immediate: true,
    shift: false,
    ctrl: false,
    alt: false,
    meta: false,
  });

  // Continuous trackpad pixel deltas -> pixel unit, coalesced
  const trackpad = classifyAndNormalizeWheel({ deltaX: -2.5, deltaY: 7.5, deltaMode: 0 });
  assert.deepEqual(trackpad, {
    dx: -2.5,
    dy: 7.5,
    scrollUnit: 'pixel',
    immediate: false,
    shift: false,
    ctrl: false,
    alt: false,
    meta: false,
  });

  // Wrapped input encoder preserves scrollUnit, phase, and momentumPhase
  assert.deepEqual(
    JSON.parse(encodeWrappedMouseWheelControl(9, 0, 0, 0.5, 0.5, 'pixel', 'ended', 'none')),
    {
      type: 'input',
      id: 9,
      event: { kind: 'wheel', nx: 0.5, ny: 0.5, dx: 0, dy: 0, scrollUnit: 'pixel', phase: 'ended', momentumPhase: 'none' },
    }
  );
  assert.deepEqual(
    JSON.parse(
      encodeWrappedInputEventControl(10, {
        kind: 'wheel',
        nx: 0.5,
        ny: 0.5,
        dx: 3,
        dy: 0,
        scrollUnit: 'line',
      })
    ),
    {
      type: 'input',
      id: 10,
      event: { kind: 'wheel', nx: 0.5, ny: 0.5, dx: 3, dy: 0, scrollUnit: 'line' },
    }
  );

  // Guard: useDesktopInput wires classifyAndNormalizeWheel and forwards scrollUnit
  const here = path.dirname(fileURLToPath(import.meta.url));
  const inputSrc = fs.readFileSync(path.resolve(here, '../components/desktop/useDesktopInput.ts'), 'utf8');
  assert.ok(inputSrc.includes('classifyAndNormalizeWheel('), 'useDesktopInput must use classifyAndNormalizeWheel');
  assert.ok(inputSrc.includes('scrollUnit: normalized.scrollUnit'), 'useDesktopInput must pass discrete scrollUnit');
  assert.ok(inputSrc.includes("scrollUnit: 'pixel'"), 'useDesktopInput must tag continuous scroll as pixel');
});
