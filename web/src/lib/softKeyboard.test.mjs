import test from 'node:test';
import assert from 'node:assert/strict';
import { evaluateSoftKeyboardMetrics, shouldShowTouchAccessoryBar } from './softKeyboard.ts';

test('detects iOS Safari soft keyboard via visualViewport shrink and reports bottom offset', () => {
  const res = evaluateSoftKeyboardMetrics({
    isCoarsePointer: true,
    pageVisible: true,
    windowFocused: true,
    layoutHeight: 844,
    baselineHeight: 844,
    visualHeight: 508,
    visualOffsetTop: 0,
    wasOpen: false,
  });
  assert.equal(res.open, true);
  assert.equal(res.offsetBottom, 336);
});

test('detects Android Chrome resizes-content soft keyboard without double-offsetting', () => {
  const res = evaluateSoftKeyboardMetrics({
    isCoarsePointer: true,
    pageVisible: true,
    windowFocused: true,
    layoutHeight: 520,
    baselineHeight: 860,
    visualHeight: 520,
    visualOffsetTop: 0,
    wasOpen: false,
  });
  assert.equal(res.open, true);
  assert.equal(res.offsetBottom, 0);
});

test('treats external hardware keyboard shortcut strip (<120px) and dismissed keyboard as closed', () => {
  const shortcutStrip = evaluateSoftKeyboardMetrics({
    isCoarsePointer: true,
    pageVisible: true,
    windowFocused: true,
    layoutHeight: 834,
    baselineHeight: 834,
    visualHeight: 774,
    visualOffsetTop: 0,
    wasOpen: false,
  });
  assert.equal(shortcutStrip.open, false);
  assert.equal(shortcutStrip.offsetBottom, 0);

  const dismissed = evaluateSoftKeyboardMetrics({
    isCoarsePointer: true,
    pageVisible: true,
    windowFocused: true,
    layoutHeight: 844,
    baselineHeight: 844,
    visualHeight: 844,
    visualOffsetTop: 0,
    wasOpen: true,
  });
  assert.equal(dismissed.open, false);
  assert.equal(dismissed.offsetBottom, 0);
});

test('forces closed when desktop pointer, page hidden, or window blurred', () => {
  for (const patch of [
    { isCoarsePointer: false },
    { pageVisible: false },
    { windowFocused: false },
  ]) {
    const res = evaluateSoftKeyboardMetrics({
      isCoarsePointer: true,
      pageVisible: true,
      windowFocused: true,
      layoutHeight: 844,
      baselineHeight: 844,
      visualHeight: 500,
      visualOffsetTop: 0,
      wasOpen: true,
      ...patch,
    });
    assert.equal(res.open, false);
    assert.equal(res.offsetBottom, 0);
  }
});

test('shouldShowTouchAccessoryBar enforces strict active + focus + soft keyboard gating', () => {
  assert.equal(
    shouldShowTouchAccessoryBar({
      isCoarsePointer: true,
      isActive: true,
      isReadOnly: false,
      isPageVisible: true,
      isSoftKeyboardOpen: true,
      isInputFocused: true,
    }),
    true
  );
  assert.equal(
    shouldShowTouchAccessoryBar({
      isCoarsePointer: true,
      isActive: true,
      isReadOnly: false,
      isPageVisible: true,
      isSoftKeyboardOpen: false,
      isInputFocused: true,
    }),
    false
  );
  assert.equal(
    shouldShowTouchAccessoryBar({
      isCoarsePointer: true,
      isActive: true,
      isReadOnly: false,
      isPageVisible: true,
      isSoftKeyboardOpen: true,
      isInputFocused: false,
    }),
    false
  );
  assert.equal(
    shouldShowTouchAccessoryBar({
      isCoarsePointer: true,
      isActive: false,
      isReadOnly: false,
      isPageVisible: true,
      isSoftKeyboardOpen: true,
      isInputFocused: true,
    }),
    false
  );
  assert.equal(
    shouldShowTouchAccessoryBar({
      isCoarsePointer: true,
      isActive: true,
      isReadOnly: true,
      isPageVisible: true,
      isSoftKeyboardOpen: true,
      isInputFocused: true,
    }),
    false
  );
});
