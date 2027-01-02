import test from 'node:test';
import assert from 'node:assert/strict';
import {
  WIN_DRAG_THRESHOLD_PX,
  createWinShellController,
  cursorForWinResizeEdge,
  detectWinResizeEdge,
  isWinDragTarget,
  showWinSystemMenu,
  startWinDrag,
  startWinResize,
  toggleWinMaximize,
} from './winShell.ts';

function fakeEl(matches) {
  return {
    closest(selector) {
      return matches.some((m) => selector.includes(m)) ? {} : null;
    },
  };
}

test('winShell: entire .win-titlebar-drag span drags across left, center, and right at any DPI/viewport', () => {
  const viewports = [
    { name: 'narrow 100%', viewportWidth: 680, viewportHeight: 520 },
    { name: 'default 150% CSS', viewportWidth: 1100, viewportHeight: 760 },
    { name: 'wide 200% CSS', viewportWidth: 1280, viewportHeight: 800 },
    { name: 'ultrawide', viewportWidth: 1920, viewportHeight: 1080 },
  ];

  for (const vp of viewports) {
    let drags = 0;
    const ctrl = createWinShellController({
      getViewport: () => ({
        ...vp,
        docClientWidth: vp.viewportWidth,
        docClientHeight: vp.viewportHeight,
        maximized: false,
        fullscreen: false,
        resizingInternal: false,
        captionRightWidth: 138,
      }),
      startDrag: () => {
        drags += 1;
      },
      startResize: () => {
        assert.fail(`unexpected resize in ${vp.name}`);
      },
      toggleMaximize: () => {},
      showSystemMenu: () => {},
      setResizeCursor: () => {},
    });

    const dragEl = fakeEl(['.win-titlebar-drag']);
    const sampleXs = [
      24, // top-left near brand
      Math.floor(vp.viewportWidth * 0.35), // left-center blank area
      Math.floor(vp.viewportWidth * 0.65), // right-center blank area
      vp.viewportWidth - 150, // right edge right beside caption controls
    ];

    for (const x of sampleXs) {
      const before = drags;
      ctrl.onMouseDown({ button: 0, buttons: 1, detail: 1, clientX: x, clientY: 16, target: dragEl });
      // Sub-threshold jitter (1px) must not start a drag so double-click remains crisp.
      ctrl.onMouseMove({ button: 0, buttons: 1, detail: 0, clientX: x + 1, clientY: 16, target: dragEl });
      assert.equal(drags, before, `${vp.name} x=${x}: 1px jitter should not trigger drag`);

      // Crossing threshold triggers native drag and disarms even without mouseup.
      ctrl.onMouseMove({
        button: 0,
        buttons: 1,
        detail: 0,
        clientX: x + WIN_DRAG_THRESHOLD_PX,
        clientY: 16,
        target: dragEl,
      });
      assert.equal(drags, before + 1, `${vp.name} x=${x}: drag must trigger`);

      // Subsequent mousemove without mouseup (Windows modal move loop eats mouseup) must not re-fire.
      ctrl.onMouseMove({
        button: 0,
        buttons: 1,
        detail: 0,
        clientX: x + 40,
        clientY: 20,
        target: dragEl,
      });
      assert.equal(drags, before + 1, `${vp.name} x=${x}: must not re-trigger after disarm`);
    }
  }
});

test('winShell: double-click and right-click on titlebar work without arming drag, and caption buttons are excluded', () => {
  let drags = 0;
  let maximizes = 0;
  let sysMenus = 0;
  const ctrl = createWinShellController({
    getViewport: () => ({
      viewportWidth: 1100,
      viewportHeight: 760,
      docClientWidth: 1100,
      docClientHeight: 760,
      maximized: false,
      fullscreen: false,
      resizingInternal: false,
      captionRightWidth: 138,
    }),
    startDrag: () => {
      drags += 1;
    },
    startResize: () => {},
    toggleMaximize: () => {
      maximizes += 1;
    },
    showSystemMenu: () => {
      sysMenus += 1;
    },
    setResizeCursor: () => {},
  });

  const dragEl = fakeEl(['.win-titlebar-drag']);
  const captionBtn = fakeEl(['.win-caption-controls', 'button']);
  const interactiveInTitlebar = fakeEl(['.win-titlebar-drag', 'button']);

  assert.equal(isWinDragTarget(dragEl), true);
  assert.equal(isWinDragTarget(captionBtn), false);
  assert.equal(isWinDragTarget(interactiveInTitlebar), false);

  // Second click of double-click (detail === 2) must not arm drag even if pointer shifts slightly.
  ctrl.onMouseDown({ button: 0, buttons: 1, detail: 2, clientX: 600, clientY: 16, target: dragEl });
  ctrl.onMouseMove({ button: 0, buttons: 1, detail: 0, clientX: 610, clientY: 16, target: dragEl });
  assert.equal(drags, 0);

  let prevented = false;
  ctrl.onDoubleClick({
    button: 0,
    buttons: 0,
    detail: 2,
    clientX: 600,
    clientY: 16,
    target: dragEl,
    preventDefault: () => {
      prevented = true;
    },
  });
  assert.equal(maximizes, 1);
  assert.equal(prevented, true);

  // Right-click on titlebar opens native system menu.
  let ctxPrevented = false;
  ctrl.onContextMenu({
    button: 2,
    buttons: 0,
    detail: 1,
    clientX: 500,
    clientY: 16,
    target: dragEl,
    preventDefault: () => {
      ctxPrevented = true;
    },
  });
  assert.equal(sysMenus, 1);
  assert.equal(ctxPrevented, true);

  // Caption buttons and interactive controls never drag, maximize via dblclick, or open titlebar sysmenu.
  for (const blocked of [captionBtn, interactiveInTitlebar]) {
    ctrl.onMouseDown({ button: 0, buttons: 1, detail: 1, clientX: 1000, clientY: 16, target: blocked });
    ctrl.onMouseMove({ button: 0, buttons: 1, detail: 0, clientX: 1020, clientY: 16, target: blocked });
    ctrl.onDoubleClick({ button: 0, buttons: 0, detail: 2, clientX: 1000, clientY: 16, target: blocked });
    ctrl.onContextMenu({ button: 2, buttons: 0, detail: 1, clientX: 1000, clientY: 16, target: blocked });
  }
  assert.equal(drags, 0);
  assert.equal(maximizes, 1);
  assert.equal(sysMenus, 1);
});

test('winShell: 8-way resize borders work on normal windows, yield on maximized/fullscreen, and protect Close button', () => {
  const base = { viewportWidth: 1100, viewportHeight: 760, docClientWidth: 1100, docClientHeight: 760 };

  assert.equal(detectWinResizeEdge({ ...base, clientX: 2, clientY: 2 }), 'nw');
  assert.equal(detectWinResizeEdge({ ...base, clientX: 500, clientY: 2 }), 'n');
  assert.equal(detectWinResizeEdge({ ...base, clientX: 1098, clientY: 2 }), 'ne');
  assert.equal(detectWinResizeEdge({ ...base, clientX: 1098, clientY: 300 }), 'e');
  assert.equal(detectWinResizeEdge({ ...base, clientX: 1095, clientY: 755 }), 'se');
  assert.equal(detectWinResizeEdge({ ...base, clientX: 500, clientY: 758 }), 's');
  assert.equal(detectWinResizeEdge({ ...base, clientX: 8, clientY: 755 }), 'sw');
  assert.equal(detectWinResizeEdge({ ...base, clientX: 2, clientY: 300 }), 'w');

  // Inside titlebar below top 5px border -> not resize, so dragging owns it.
  assert.equal(detectWinResizeEdge({ ...base, clientX: 500, clientY: 16 }), '');

  // Close button interior (10px from top-right edge) must NOT be stolen by NE resize.
  assert.equal(detectWinResizeEdge({ ...base, clientX: 1090, clientY: 10, captionRightWidth: 138 }), '');

  // Maximized and fullscreen disable all resize edges (preserves Fitts's Law on Close button).
  assert.equal(detectWinResizeEdge({ ...base, clientX: 0, clientY: 0, maximized: true }), '');
  assert.equal(detectWinResizeEdge({ ...base, clientX: 1099, clientY: 0, maximized: true }), '');
  assert.equal(detectWinResizeEdge({ ...base, clientX: 500, clientY: 0, fullscreen: true }), '');

  // Scrollbar exclusion: clicking inside a 17px classic scrollbar strip is not east-edge resize.
  assert.equal(
    detectWinResizeEdge({ viewportWidth: 1100, viewportHeight: 760, docClientWidth: 1083, docClientHeight: 760, clientX: 1095, clientY: 300 }),
    '',
  );

  assert.equal(cursorForWinResizeEdge('n'), 'ns-resize');
  assert.equal(cursorForWinResizeEdge('w'), 'ew-resize');
  assert.equal(cursorForWinResizeEdge('nw'), 'nwse-resize');
  assert.equal(cursorForWinResizeEdge('ne'), 'nesw-resize');
  assert.equal(cursorForWinResizeEdge(''), '');

  // Top edge over .win-titlebar-drag prioritizes north resize over drag.
  const resized = [];
  const cursors = [];
  let drags = 0;
  const ctrl = createWinShellController({
    getViewport: () => ({
      ...base,
      maximized: false,
      fullscreen: false,
      resizingInternal: false,
      captionRightWidth: 138,
    }),
    startDrag: () => {
      drags += 1;
    },
    startResize: (edge) => {
      resized.push(edge);
    },
    toggleMaximize: () => {},
    showSystemMenu: () => {},
    setResizeCursor: (c) => {
      cursors.push(c);
    },
  });

  const dragEl = fakeEl(['.win-titlebar-drag']);
  ctrl.onMouseMove({ button: 0, buttons: 0, detail: 0, clientX: 500, clientY: 2, target: dragEl });
  assert.equal(cursors.at(-1), 'ns-resize');
  ctrl.onMouseDown({ button: 0, buttons: 1, detail: 1, clientX: 500, clientY: 2, target: dragEl });
  assert.deepEqual(resized, ['n']);
  assert.equal(drags, 0);
});

test('winShell: bridge messages prefer pebble:win:* when native drag flag is set and fall back to wails:*', () => {
  const sent = [];
  const nativeWin = {
    __pebbleWinNativeDrag: true,
    chrome: { webview: { postMessage: (msg) => sent.push(msg) } },
  };
  assert.equal(startWinDrag(nativeWin), true);
  assert.equal(startWinResize('se', nativeWin), true);
  assert.equal(toggleWinMaximize(nativeWin), true);
  assert.equal(showWinSystemMenu(nativeWin), true);
  assert.deepEqual(sent, [
    'wails:event:emit:pebble:win:drag',
    'wails:event:emit:pebble:win:resize:se',
    'wails:event:emit:pebble:win:maximize',
    'wails:event:emit:pebble:win:sysmenu',
  ]);

  const legacySent = [];
  const legacyWin = {
    _wails: { invoke: (msg) => legacySent.push(msg) },
  };
  assert.equal(startWinDrag(legacyWin), true);
  assert.equal(startWinResize('nw', legacyWin), true);
  assert.equal(showWinSystemMenu(legacyWin), false);
  assert.deepEqual(legacySent, ['wails:drag', 'wails:resize:nw-resize']);
});
