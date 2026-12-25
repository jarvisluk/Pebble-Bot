import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import {
  BUBBLE_BODY_INTERACTIVE_SELECTOR,
  BUBBLE_COLLAPSE_CHAR_THRESHOLD,
  BUBBLE_COLLAPSE_MAX_HEIGHT_PX,
  BUBBLE_COLLAPSE_NEWLINE_THRESHOLD,
  shouldCollapseBubbleText,
  shouldToggleBubbleOnBodyClick,
} from './chatBubbleCollapse.ts';

function makeMockElement(tags) {
  const tagSet = new Set(tags.map((t) => t.toLowerCase()));
  return {
    closest(selector) {
      const parts = selector.split(',').map((s) => s.trim().toLowerCase());
      for (const part of parts) {
        if (tagSet.has(part)) return { matched: part };
        // Support compound selector like "pre button" when both tags are present in ancestor chain.
        if (part.includes(' ')) {
          const tokens = part.split(/\s+/);
          if (tokens.every((tok) => tagSet.has(tok))) return { matched: part };
        }
      }
      return null;
    },
  };
}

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

test('shouldToggleBubbleOnBodyClick toggles on plain body click in both collapsed and expanded states', () => {
  let expanded = false;
  const plainParagraph = makeMockElement(['p', 'div']);
  const onBodyClick = (ctx) => {
    if (shouldToggleBubbleOnBodyClick(ctx)) expanded = !expanded;
  };

  onBodyClick({ target: plainParagraph, selectionText: '' });
  assert.equal(expanded, true, 'plain click in collapsed state expands bubble');

  onBodyClick({ target: plainParagraph, selectionText: '' });
  assert.equal(expanded, false, 'plain click in expanded state collapses bubble');

  // Text-node-like target (no closest method, delegates to parentElement)
  onBodyClick({ target: { parentElement: plainParagraph }, selectionText: '   ' });
  assert.equal(expanded, true, 'whitespace-only selection does not block toggle');
});

test('shouldToggleBubbleOnBodyClick ignores non-empty text selection', () => {
  const plainParagraph = makeMockElement(['p']);
  assert.equal(
    shouldToggleBubbleOnBodyClick({ target: plainParagraph, selectionText: 'copied text' }),
    false,
  );
  assert.equal(
    shouldToggleBubbleOnBodyClick({ target: plainParagraph, selectionText: '  hello  ' }),
    false,
  );
});

test('shouldToggleBubbleOnBodyClick ignores interactive child elements and modifiers', () => {
  const interactiveTags = [
    ['a'],
    ['span', 'a'],
    ['button'],
    ['svg', 'button'],
    ['pre', 'button'],
    ['input'],
    ['textarea'],
    ['select'],
    ['summary', 'details'],
    ['p', 'details'],
    ['[role="button"]'],
    ['img'],
  ];
  for (const chain of interactiveTags) {
    assert.equal(
      shouldToggleBubbleOnBodyClick({ target: makeMockElement(chain), selectionText: '' }),
      false,
      `must ignore clicks inside ${chain.join(' > ')}`,
    );
  }
  assert.equal(
    shouldToggleBubbleOnBodyClick({ target: { parentElement: makeMockElement(['a']) }, selectionText: '' }),
    false,
    'text node inside anchor must not toggle',
  );
  assert.equal(
    shouldToggleBubbleOnBodyClick({ target: makeMockElement(['p']), defaultPrevented: true }),
    false,
  );
  assert.equal(
    shouldToggleBubbleOnBodyClick({ target: makeMockElement(['p']), hasModifierKey: true }),
    false,
  );
  for (const required of ['a', 'button', 'input', 'textarea', 'select', 'summary', 'details', '[role="button"]', 'pre button', 'img']) {
    assert.ok(BUBBLE_BODY_INTERACTIVE_SELECTOR.includes(required), `selector must include ${required}`);
  }
});

test('MessageRow wires body click handler without nesting toggle button or disabling selection', () => {
  const rowSrc = readFileSync(new URL('../components/chat/MessageRow.tsx', import.meta.url), 'utf8');
  const cssSrc = readFileSync(new URL('../styles/features/chat.css', import.meta.url), 'utf8');
  assert.ok(rowSrc.includes('shouldToggleBubbleOnBodyClick'), 'MessageRow must use shouldToggleBubbleOnBodyClick');
  assert.ok(rowSrc.includes('window.getSelection()?.toString()'), 'MessageRow must guard against active text selection');
  assert.ok(
    rowSrc.includes('onClick={handleBubbleBodyClick}') && rowSrc.includes('className={`bubble-fold-body'),
    'MessageRow must attach body click handler to .bubble-fold-body',
  );
  // Ensure the toggle button stays a sibling of .bubble-fold-body (self-closing body div before <button>) so button click cannot double-toggle.
  assert.match(
    rowSrc,
    /<div className=\{`bubble-fold-body\$\{collapsed \? ' is-collapsed' : ''\}`\}[^>]*\/>\s*<button[^>]*className="bubble-fold-toggle"/,
    'toggle button must remain a sibling of .bubble-fold-body to avoid double toggle',
  );
  const foldBodyRule = cssSrc.match(/\.bubble-fold-body\s*\{[^}]*\}/)?.[0] ?? '';
  const foldBodyCollapsedRule = cssSrc.match(/\.bubble-fold-body\.is-collapsed\s*\{[^}]*\}/)?.[0] ?? '';
  assert.ok(!foldBodyRule.includes('user-select: none'), '.bubble-fold-body must keep text selectable');
  assert.ok(!foldBodyCollapsedRule.includes('user-select: none'), '.bubble-fold-body.is-collapsed must keep text selectable');
});
