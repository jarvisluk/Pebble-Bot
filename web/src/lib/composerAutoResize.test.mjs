import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  MAX_COMPOSER_HEIGHT_PX,
  MIN_COMPOSER_VIEWPORT_CAP_PX,
  createInitialComposerMeta,
  resolveComposerMaxHeightPx,
  syncComposerTextareaLayout,
} from './composerAutoResize.ts';

function makeMockTextarea({
  clientWidth = 680,
  minHeight = 44,
  lineHeight = 21,
  charsPerLine = 40,
  selectionStart = null,
  selectionEnd = null,
} = {}) {
  let contentText = '';
  let scrollTop = 0;
  const style = { height: '', overflowY: '' };

  const computeContentHeight = () => {
    if (!contentText) return minHeight;
    const rawLines = contentText.split('\n');
    let visualLines = 0;
    const effectiveChars = Math.max(8, Math.floor((charsPerLine * clientWidth) / 680));
    for (const line of rawLines) {
      visualLines += Math.max(1, Math.ceil(Math.max(1, line.length) / effectiveChars));
    }
    return Math.max(minHeight, visualLines * lineHeight + 4);
  };

  const ta = {
    style,
    get clientWidth() {
      return clientWidth;
    },
    set clientWidth(w) {
      clientWidth = w;
    },
    get clientHeight() {
      if (style.height && style.height.endsWith('px')) {
        return Number.parseFloat(style.height);
      }
      return minHeight;
    },
    get scrollHeight() {
      const natural = computeContentHeight();
      return Math.max(natural, ta.clientHeight);
    },
    get scrollTop() {
      return scrollTop;
    },
    set scrollTop(v) {
      const maxScroll = Math.max(0, ta.scrollHeight - ta.clientHeight);
      scrollTop = Math.max(0, Math.min(v, maxScroll));
    },
    selectionStart,
    selectionEnd,
    setText(next, caretPos = next.length) {
      contentText = next;
      ta.selectionStart = caretPos;
      ta.selectionEnd = caretPos;
    },
  };
  return ta;
}

test('resolveComposerMaxHeightPx caps at 200px on normal viewports and scales down on short viewports', () => {
  assert.equal(resolveComposerMaxHeightPx(undefined), MAX_COMPOSER_HEIGHT_PX);
  assert.equal(resolveComposerMaxHeightPx(900), MAX_COMPOSER_HEIGHT_PX);
  assert.equal(resolveComposerMaxHeightPx(600), MAX_COMPOSER_HEIGHT_PX);
  assert.equal(resolveComposerMaxHeightPx(420), 147);
  assert.equal(resolveComposerMaxHeightPx(200), MIN_COMPOSER_VIEWPORT_CAP_PX);
});

test('long multi-line draft caps height at maxHeight, switches overflowY to auto, and scrolls caret to bottom', () => {
  const ta = makeMockTextarea();
  let meta = createInitialComposerMeta(false);

  // Short text stays under cap with overflow hidden (no spurious scrollbar flicker).
  const shortText = 'Line 1\nLine 2\nLine 3';
  ta.setText(shortText);
  let res = syncComposerTextareaLayout(ta, shortText, meta, { viewportHeight: 800 });
  meta = res.meta;
  assert.equal(res.overflowing, false);
  assert.equal(meta.atMaxHeight, false);
  assert.equal(ta.style.height, '67px');
  assert.equal(ta.style.overflowY, 'hidden');

  // Crossing the 200px cap locks height to 200px, switches overflowY to auto, and keeps bottom visible.
  const longText = Array.from({ length: 16 }, (_, i) => `Line ${i + 1}: hello world`).join('\n');
  ta.setText(longText);
  res = syncComposerTextareaLayout(ta, longText, meta, { viewportHeight: 800 });
  meta = res.meta;
  assert.equal(res.overflowing, true);
  assert.equal(meta.atMaxHeight, true);
  assert.equal(ta.style.height, `${MAX_COMPOSER_HEIGHT_PX}px`);
  assert.equal(ta.style.overflowY, 'auto');
  assert.equal(ta.scrollTop, ta.scrollHeight - ta.clientHeight);

  // Subsequent typing at the end hits the atMaxHeight fast path, keeps overflowY=auto, and follows caret.
  const longerText = `${longText}\nLine 17: newest bottom line`;
  ta.setText(longerText);
  res = syncComposerTextareaLayout(ta, longerText, meta, { viewportHeight: 800 });
  meta = res.meta;
  assert.equal(res.overflowing, true);
  assert.equal(ta.style.height, `${MAX_COMPOSER_HEIGHT_PX}px`);
  assert.equal(ta.style.overflowY, 'auto');
  assert.equal(ta.scrollTop, ta.scrollHeight - ta.clientHeight);

  // Clearing resets inline height and overflowY cleanly.
  ta.setText('');
  res = syncComposerTextareaLayout(ta, '', meta, { viewportHeight: 800 });
  meta = res.meta;
  assert.equal(res.heightChanged, true);
  assert.equal(ta.style.height, '');
  assert.equal(ta.style.overflowY, '');
  assert.equal(meta.atMaxHeight, false);
});

test('editing in the middle of an overflowing draft preserves scrollTop instead of jumping to bottom', () => {
  const ta = makeMockTextarea();
  let meta = createInitialComposerMeta(false);
  const longText = Array.from({ length: 18 }, (_, i) => `Line ${i + 1}`).join('\n');
  ta.setText(longText, longText.length);
  meta = syncComposerTextareaLayout(ta, longText, meta, { viewportHeight: 800 }).meta;
  assert.equal(ta.style.overflowY, 'auto');

  // Scroll up to read/edit line 3 and type there (caret not at end).
  ta.scrollTop = 36;
  const edited = `Line 1\nLine 2\nLine 3 edited\n${Array.from({ length: 15 }, (_, i) => `Line ${i + 4}`).join('\n')}`;
  ta.setText(edited, 27);
  const res = syncComposerTextareaLayout(ta, edited, meta, { viewportHeight: 800 });
  assert.equal(res.overflowing, true);
  assert.equal(ta.style.overflowY, 'auto');
  assert.equal(ta.scrollTop, 36);
});

test('exact boundary hit does not lock overflowY in hidden when next keystroke overflows', () => {
  // Craft lineHeight so 9 lines is ~193px and 10 lines is 214px; also test exact 200px height.
  const ta = makeMockTextarea({ lineHeight: 28, minHeight: 44 });
  let meta = createInitialComposerMeta(false);
  // 7 lines * 28 + 4 = 200px exact match!
  const exactCapText = Array.from({ length: 7 }, (_, i) => `L${i + 1}`).join('\n');
  ta.setText(exactCapText);
  let res = syncComposerTextareaLayout(ta, exactCapText, meta, { viewportHeight: 800 });
  meta = res.meta;
  assert.equal(ta.style.height, '200px');
  assert.equal(meta.atMaxHeight, false, 'exact cap without overflow must not enter atMaxHeight early-return');

  // Adding 1 more line crosses 200px -> MUST switch overflowY to auto!
  const overCapText = `${exactCapText}\nL8`;
  ta.setText(overCapText);
  res = syncComposerTextareaLayout(ta, overCapText, meta, { viewportHeight: 800 });
  meta = res.meta;
  assert.equal(res.overflowing, true);
  assert.equal(meta.atMaxHeight, true);
  assert.equal(ta.style.height, '200px');
  assert.equal(ta.style.overflowY, 'auto');
  assert.equal(ta.scrollTop, ta.scrollHeight - ta.clientHeight);
});

test('narrowing container width or shortening viewport height re-measures and enables scrollbar', () => {
  const ta = makeMockTextarea({ clientWidth: 680 });
  let meta = createInitialComposerMeta(false);
  const mediumText = 'A'.repeat(160);
  ta.setText(mediumText);

  // Wide container: 4 lines (88px), not overflowing.
  let res = syncComposerTextareaLayout(ta, mediumText, meta, { viewportHeight: 800 });
  meta = res.meta;
  assert.equal(ta.style.height, '88px');
  assert.equal(ta.style.overflowY, 'hidden');

  // Container narrows (e.g. window resized or sidebar opened): wraps to >200px -> caps + overflowY=auto.
  ta.clientWidth = 220;
  res = syncComposerTextareaLayout(ta, mediumText, meta, { viewportHeight: 800 });
  meta = res.meta;
  assert.equal(res.heightChanged, true);
  assert.equal(res.overflowing, true);
  assert.equal(ta.style.height, '200px');
  assert.equal(ta.style.overflowY, 'auto');

  // Viewport height shrinks (e.g. 420px short window / 150% DPI): cap drops to 147px and stays scrollable.
  res = syncComposerTextareaLayout(ta, mediumText, meta, { viewportHeight: 420 });
  meta = res.meta;
  assert.equal(res.heightChanged, true);
  assert.equal(res.overflowing, true);
  assert.equal(ta.style.height, '147px');
  assert.equal(ta.style.overflowY, 'auto');
});

test('hidden textarea (clientWidth=0) skips 0px lockup and re-measures when revealed', () => {
  const ta = makeMockTextarea({ clientWidth: 0 });
  let meta = createInitialComposerMeta(false);
  const longText = Array.from({ length: 14 }, (_, i) => `Hidden line ${i + 1}`).join('\n');
  ta.setText(longText);

  let res = syncComposerTextareaLayout(ta, longText, meta, { viewportHeight: 800, scrollToBottom: true });
  meta = res.meta;
  assert.equal(ta.style.height, '');
  assert.equal(meta.widthPx, 0);

  // Become visible
  ta.clientWidth = 680;
  res = syncComposerTextareaLayout(ta, longText, meta, { viewportHeight: 800, scrollToBottom: true });
  assert.equal(res.overflowing, true);
  assert.equal(ta.style.height, '200px');
  assert.equal(ta.style.overflowY, 'auto');
  assert.equal(ta.scrollTop, ta.scrollHeight - ta.clientHeight);
});

test('chat.css declares explicit vertical scrolling and visible thin scrollbar styling on .composer textarea', () => {
  const here = path.dirname(fileURLToPath(import.meta.url));
  const css = fs.readFileSync(path.join(here, '../styles/features/chat.css'), 'utf8');
  const ruleMatch = css.match(/\.composer textarea\s*\{([^}]+)\}/);
  assert.ok(ruleMatch, '.composer textarea rule must exist in chat.css');
  const body = ruleMatch[1];
  assert.match(body, /max-height:\s*min\(200px,\s*35dvh\)/);
  assert.match(body, /overflow-x:\s*hidden/);
  assert.match(body, /overflow-y:\s*auto/);
  assert.match(body, /scrollbar-width:\s*thin/);
  assert.match(body, /scrollbar-color:\s*var\(--s3\)\s+transparent/);
  assert.doesNotMatch(body, /scrollbar-width:\s*none/);
});
