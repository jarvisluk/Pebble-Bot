import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const libDir = dirname(fileURLToPath(import.meta.url));
const webRoot = dirname(dirname(libDir));

test('pb-web-01d: MessageRow memoizes hasFencedCode and avoids redundant renderedHtml deps', () => {
  const src = readFileSync(join(webRoot, 'src/components/chat/MessageRow.tsx'), 'utf8');
  assert.match(src, /const effectiveText = m\.role === 'assistant' \? displayText : m\.text;/);
  assert.match(src, /const hasFencedCode = useMemo\(\(\) =>/);
  assert.match(src, /\[needsMarkdown, effectiveText, lang, canUseTerminal, hlVer\]/);
});

test('pb-web-01d: useDesktopStream deduplicates polling telemetry and guards recovery probes', () => {
  const src = readFileSync(join(webRoot, 'src/components/desktop/useDesktopStream.ts'), 'utf8');
  assert.match(src, /if \(measuredKbps !== lastMeasuredKbps\)/);
  assert.match(src, /if \(nextRes !== lastRes\)/);
  assert.match(src, /if \(nextRtt !== lastRtt\)/);
  assert.match(src, /let inFlight = false;/);
  assert.match(src, /if \(cancelled \|\| inFlight \|\| !openRef\.current/);
});

test('pb-web-01d: vite.config.ts splits chat-view and markdown-core chunks out of main entry bundle', () => {
  const src = readFileSync(join(webRoot, 'vite.config.ts'), 'utf8');
  assert.match(src, /return 'markdown-core';/);
  assert.match(src, /return 'chat-view';/);
});
