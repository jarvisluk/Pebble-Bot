import test from 'node:test';
import assert from 'node:assert/strict';

import {
  buildPrefixOffsets,
  computeHeightChangeScrollDelta,
  computeJumpScrollTop,
  computeVirtualWindow,
  estimateVirtualItemHeight,
  findIndexAtOffset,
} from './chatVirtualWindow.ts';

test('buildPrefixOffsets and spacer math preserve exact total height across slices', () => {
  const heights = [100, 200, 300];
  const gap = 6;
  const offsets = buildPrefixOffsets(heights, gap);
  assert.equal(offsets[0], 0);
  assert.equal(offsets[1], 106);
  assert.equal(offsets[2], 312);
  assert.equal(offsets[3], 612);

  // Middle slice [1, 2): topSpacer + gap + item1 + gap + bottomSpacer === totalHeight
  const topSpacer = offsets[1] - gap;
  const bottomSpacer = offsets[3] - offsets[2];
  assert.equal(topSpacer + gap + heights[1] + gap + bottomSpacer, 612);
});

test('computeVirtualWindow disables virtualization for short lists and when search forceAll is active', () => {
  const shortHeights = Array.from({ length: 30 }, () => 80);
  const resShort = computeVirtualWindow({
    heights: shortHeights,
    scrollTop: 500,
    viewportHeight: 600,
    minVirtualizeCount: 44,
  });
  assert.equal(resShort.virtualized, false);
  assert.equal(resShort.startIndex, 0);
  assert.equal(resShort.endIndex, 30);
  assert.equal(resShort.topSpacerPx, 0);
  assert.equal(resShort.bottomSpacerPx, 0);

  const longHeights = Array.from({ length: 300 }, () => 80);
  const resSearch = computeVirtualWindow({
    heights: longHeights,
    scrollTop: 0,
    viewportHeight: 600,
    forceAll: true,
  });
  assert.equal(resSearch.virtualized, false);
  assert.equal(resSearch.startIndex, 0);
  assert.equal(resSearch.endIndex, 300);
});

test('computeVirtualWindow bounds mounted DOM window bidirectionally in long sessions', () => {
  const heights = Array.from({ length: 500 }, () => 90);
  const gap = 6;

  // At bottom
  const atBottom = computeVirtualWindow({
    heights,
    gap,
    scrollTop: 999999,
    viewportHeight: 700,
    overscanPx: 400,
    overscanItems: 4,
    anchorBottom: true,
  });
  assert.equal(atBottom.virtualized, true);
  assert.equal(atBottom.endIndex, 500);
  assert.equal(atBottom.bottomSpacerPx, 0);
  assert.ok(atBottom.topSpacerPx > 0);
  const bottomCount = atBottom.endIndex - atBottom.startIndex;
  assert.ok(bottomCount < 40, `expected bounded window at bottom, got ${bottomCount}`);

  // Scrolled into middle of history: both topSpacer and bottomSpacer are positive
  const midScrollTop = Math.round(atBottom.totalHeight * 0.45);
  const inMiddle = computeVirtualWindow({
    heights,
    gap,
    scrollTop: midScrollTop,
    viewportHeight: 700,
    overscanPx: 400,
    overscanItems: 4,
  });
  assert.equal(inMiddle.virtualized, true);
  assert.ok(inMiddle.startIndex > 150);
  assert.ok(inMiddle.endIndex < 300);
  assert.ok(inMiddle.topSpacerPx > 0);
  assert.ok(inMiddle.bottomSpacerPx > 0);
  const midCount = inMiddle.endIndex - inMiddle.startIndex;
  assert.ok(midCount < 40, `expected bounded window in middle, got ${midCount}`);

  // Verify exact total height invariant for middle slice
  let renderedSum = 0;
  for (let i = inMiddle.startIndex; i < inMiddle.endIndex; i += 1) {
    renderedSum += heights[i];
    if (i < inMiddle.endIndex - 1) renderedSum += gap;
  }
  const reconstructedTotal = inMiddle.topSpacerPx + gap + renderedSum + gap + inMiddle.bottomSpacerPx;
  assert.equal(reconstructedTotal, inMiddle.totalHeight);

  // Scrolled to top
  const atTop = computeVirtualWindow({
    heights,
    gap,
    scrollTop: 0,
    viewportHeight: 700,
    overscanPx: 400,
    overscanItems: 4,
  });
  assert.equal(atTop.startIndex, 0);
  assert.equal(atTop.topSpacerPx, 0);
  assert.ok(atTop.bottomSpacerPx > 0);
  assert.ok(atTop.endIndex < 40);
});

test('computeVirtualWindow pins distant jump target into window and computeJumpScrollTop centers it', () => {
  const heights = Array.from({ length: 400 }, () => 100);
  const win = computeVirtualWindow({
    heights,
    scrollTop: 35000,
    viewportHeight: 600,
    pinnedIndex: 42,
  });
  assert.ok(win.startIndex <= 42 && win.endIndex > 42);
  assert.ok(win.endIndex - win.startIndex < 60);

  const jumpTop = computeJumpScrollTop(win.offsets, heights, 42, 600);
  const idx = findIndexAtOffset(win.offsets, jumpTop + 300);
  assert.equal(idx, 42);
});

test('computeHeightChangeScrollDelta compensates only for above-viewport items when not stuck to bottom', () => {
  // Above viewport while reading history -> compensate scrollTop
  assert.equal(
    computeHeightChangeScrollDelta({
      itemIndex: 10,
      firstVisibleIndex: 15,
      prevHeight: 80,
      nextHeight: 220,
      stickToBottom: false,
    }),
    140
  );

  // At or below viewport -> no scrollTop shift
  assert.equal(
    computeHeightChangeScrollDelta({
      itemIndex: 15,
      firstVisibleIndex: 15,
      prevHeight: 80,
      nextHeight: 220,
      stickToBottom: false,
    }),
    0
  );

  // Stuck to bottom -> let bottom anchor handle it without shifting
  assert.equal(
    computeHeightChangeScrollDelta({
      itemIndex: 10,
      firstVisibleIndex: 15,
      prevHeight: 80,
      nextHeight: 220,
      stickToBottom: true,
    }),
    0
  );
});

test('estimateVirtualItemHeight distinguishes collapsed vs expanded agent_reply and media messages', () => {
  const collapsed = estimateVirtualItemHeight({ kind: 'msg', role: 'agent_reply', textLength: 500, isReplyOpen: false });
  const expanded = estimateVirtualItemHeight({ kind: 'msg', role: 'agent_reply', textLength: 500, isReplyOpen: true });
  assert.ok(expanded > collapsed + 100);

  const plain = estimateVirtualItemHeight({ kind: 'msg', role: 'user', textLength: 20, mediaCount: 0 });
  const withImg = estimateVirtualItemHeight({ kind: 'msg', role: 'user', textLength: 20, mediaCount: 2 });
  assert.ok(withImg > plain + 200);

  const collapsedLongAssistant = estimateVirtualItemHeight({
    kind: 'msg',
    role: 'assistant',
    textLength: 2000,
    isBubbleExpanded: false,
  });
  const expandedLongAssistant = estimateVirtualItemHeight({
    kind: 'msg',
    role: 'assistant',
    textLength: 2000,
    isBubbleExpanded: true,
  });
  assert.ok(collapsedLongAssistant <= 280, `expected collapsed assistant estimate <= 280, got ${collapsedLongAssistant}`);
  assert.ok(expandedLongAssistant > collapsedLongAssistant + 200);

  const collapsedLongUser = estimateVirtualItemHeight({
    kind: 'msg',
    role: 'user',
    textLength: 2000,
    isBubbleExpanded: false,
  });
  const expandedLongUser = estimateVirtualItemHeight({
    kind: 'msg',
    role: 'user',
    textLength: 2000,
    isBubbleExpanded: true,
  });
  assert.ok(collapsedLongUser <= 280, `expected collapsed user estimate <= 280, got ${collapsedLongUser}`);
  assert.ok(expandedLongUser > collapsedLongUser + 200);

  // Threshold alignment: textLength > 450 (e.g. 550 chars, which previously fell below 600) clamps to 276 when collapsed.
  const collapsedMidAssistant = estimateVirtualItemHeight({
    kind: 'msg',
    role: 'assistant',
    textLength: 550,
    isBubbleExpanded: false,
  });
  const expandedMidAssistant = estimateVirtualItemHeight({
    kind: 'msg',
    role: 'assistant',
    textLength: 550,
    isBubbleExpanded: true,
  });
  assert.equal(collapsedMidAssistant, 276);
  assert.ok(expandedMidAssistant > collapsedMidAssistant);
});
