import test from 'node:test';
import assert from 'node:assert/strict';

import {
  INITIAL_DESKTOP_FULLSCREEN_STATE,
  exitDocumentFullscreen,
  getFullscreenElement,
  isDisplayFullscreenSupported,
  reduceDesktopFullscreen,
  requestElementFullscreen,
} from './desktopFullscreen.ts';

test('desktop fullscreen: toggle page fullscreen on and off', () => {
  const enter = reduceDesktopFullscreen(INITIAL_DESKTOP_FULLSCREEN_STATE, 'toggle_page');
  assert.deepEqual(enter, {
    next: { mode: 'page', pendingAfterDisplayExit: null },
    effect: 'none',
  });

  const exit = reduceDesktopFullscreen(enter.next, 'toggle_page');
  assert.deepEqual(exit, {
    next: { mode: 'none', pendingAfterDisplayExit: null },
    effect: 'none',
  });
});

test('desktop fullscreen: enter display fullscreen from normal or page and exit cleanly', () => {
  const reqFromPage = reduceDesktopFullscreen(
    { mode: 'page', pendingAfterDisplayExit: null },
    'toggle_display',
    { supportsDisplay: true, displayActive: false }
  );
  assert.equal(reqFromPage.effect, 'enter_display');
  assert.equal(reqFromPage.next.mode, 'page');

  const entered = reduceDesktopFullscreen(reqFromPage.next, 'display_entered');
  assert.deepEqual(entered, {
    next: { mode: 'display', pendingAfterDisplayExit: null },
    effect: 'none',
  });

  const escExited = reduceDesktopFullscreen(entered.next, 'display_exited');
  assert.deepEqual(escExited, {
    next: { mode: 'none', pendingAfterDisplayExit: null },
    effect: 'none',
  });
});

test('desktop fullscreen: switch directly from display fullscreen to page fullscreen', () => {
  const toPage = reduceDesktopFullscreen(
    { mode: 'display', pendingAfterDisplayExit: null },
    'toggle_page',
    { supportsDisplay: true, displayActive: true }
  );
  assert.deepEqual(toPage, {
    next: { mode: 'page', pendingAfterDisplayExit: 'page' },
    effect: 'exit_display',
  });

  const afterBrowserExit = reduceDesktopFullscreen(toPage.next, 'display_exited');
  assert.deepEqual(afterBrowserExit, {
    next: { mode: 'page', pendingAfterDisplayExit: null },
    effect: 'none',
  });
});

test('desktop fullscreen: failed display request preserves prior page mode', () => {
  const failed = reduceDesktopFullscreen(
    { mode: 'page', pendingAfterDisplayExit: null },
    'display_failed'
  );
  assert.deepEqual(failed, {
    next: { mode: 'page', pendingAfterDisplayExit: null },
    effect: 'none',
  });
});

test('desktop fullscreen: reset exits display fullscreen when active', () => {
  const resetActive = reduceDesktopFullscreen(
    { mode: 'display', pendingAfterDisplayExit: null },
    'reset',
    { displayActive: true }
  );
  assert.deepEqual(resetActive, {
    next: { mode: 'none', pendingAfterDisplayExit: null },
    effect: 'exit_display',
  });
});

test('desktop fullscreen: browser capability and webkit fallbacks', async () => {
  let reqCalled = false;
  let exitCalled = false;
  const fakeEl = {
    webkitRequestFullscreen: () => {
      reqCalled = true;
    },
  };
  const fakeDoc = {
    webkitFullscreenElement: fakeEl,
    webkitFullscreenEnabled: true,
    webkitExitFullscreen: () => {
      exitCalled = true;
    },
  };

  assert.equal(getFullscreenElement(fakeDoc), fakeEl);
  assert.equal(isDisplayFullscreenSupported(fakeDoc, fakeEl), true);
  assert.equal(
    isDisplayFullscreenSupported({ fullscreenEnabled: false }, { requestFullscreen: () => {} }),
    false
  );
  assert.equal(isDisplayFullscreenSupported({}, {}), false);

  assert.equal(await requestElementFullscreen(fakeEl), true);
  assert.equal(reqCalled, true);

  assert.equal(await exitDocumentFullscreen(fakeDoc), true);
  assert.equal(exitCalled, true);

  const rejectingEl = {
    requestFullscreen: () => Promise.reject(new Error('blocked')),
  };
  assert.equal(await requestElementFullscreen(rejectingEl), false);
});
