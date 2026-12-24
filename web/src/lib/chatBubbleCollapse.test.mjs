import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  BUBBLE_COLLAPSE_CHAR_THRESHOLD,
  BUBBLE_COLLAPSE_MAX_HEIGHT_PX,
  BUBBLE_COLLAPSE_NEWLINE_THRESHOLD,
  shouldCollapseBubbleText,
} from './chatBubbleCollapse.ts';

test('thresholds match shared cross-platform spec', () => {
  assert.equal(BUBBLE_COLLAPSE_CHAR_THRESHOLD, 450);
  assert.equal(BUBBLE_COLLAPSE_NEWLINE_THRESHOLD, 12);
  assert.equal(BUBBLE_COLLAPSE_MAX_HEIGHT_PX, 240);
});

test('shouldCollapseBubbleText handles empty and short messages', () => {
  assert.equal(shouldCollapseBubbleText(''), false);
  assert.equal(shouldCollapseBubbleText('Hello, world!'), false);
  assert.equal(shouldCollapseBubbleText('Done. All checks passed.'), false);
});

test('shouldCollapseBubbleText enforces 450 Unicode code-point boundary', () => {
  assert.equal(shouldCollapseBubbleText('a'.repeat(450)), false);
  assert.equal(shouldCollapseBubbleText('a'.repeat(451)), true);
  assert.equal(shouldCollapseBubbleText('测'.repeat(450)), false);
  assert.equal(shouldCollapseBubbleText('测'.repeat(451)), true);
  // Surrogate-pair emoji counts as 1 code point each.
  assert.equal(shouldCollapseBubbleText('😀'.repeat(450)), false);
  assert.equal(shouldCollapseBubbleText('😀'.repeat(451)), true);
});

test('shouldCollapseBubbleText enforces 12 newline boundary', () => {
  const elevenNewlines = Array.from({ length: 12 }, (_, i) => `L${i + 1}`).join('\n');
  const twelveNewlines = Array.from({ length: 13 }, (_, i) => `L${i + 1}`).join('\n');
  assert.equal(shouldCollapseBubbleText(elevenNewlines), false);
  assert.equal(shouldCollapseBubbleText(twelveNewlines), true);
});

test('shouldCollapseBubbleText collapses long routine reports', () => {
  const report = Array.from({ length: 18 }, (_, i) => `Line ${i + 1}: ASR metric ok`).join('\n');
  assert.equal(shouldCollapseBubbleText(report), true);
});
