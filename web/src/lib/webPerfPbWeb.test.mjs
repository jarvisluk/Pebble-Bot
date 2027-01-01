import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { performance } from 'node:perf_hooks';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  MAX_LIVE_TEXT_CHARS,
  applyTurnChunkState,
} from './liveTurn.ts';
import { LiveTurnStore } from './liveTurnStore.ts';

const libDir = dirname(fileURLToPath(import.meta.url));
const webRoot = dirname(dirname(libDir));

test('pb-web: vite.config.ts splits chat-view into chat-view, chat-composer, and chat-message-list', () => {
  const src = readFileSync(join(webRoot, 'vite.config.ts'), 'utf8');
  assert.match(src, /return 'markdown-core';/);
  assert.match(src, /return 'chat-view';/);
  assert.match(src, /return 'chat-composer';/);
  assert.match(src, /return 'chat-message-list';/);
});

test('pb-web: applyTurnChunkState prose-append fast path matches text.trim() across edge cases', () => {
  const sequences = [
    ['hello', ' world', '!', '   ', 'next'],
    ['  leading', ' text', ' trailing  ', 'more'],
    ['中文', '流式', '输出', '。'],
    ['a'.repeat(MAX_LIVE_TEXT_CHARS - 5), '12345', '67890'],
  ];
  for (const seq of sequences) {
    let state;
    let offset = 0;
    for (const chunk of seq) {
      state = applyTurnChunkState(state, { turnId: 't1', chunk, textOffset: offset }, 1000);
      offset += chunk.length;
      assert.equal(state.interimText, state.text.trim());
    }
  }

  // Offset overlap (duplicate chunk) preserves reference equality
  let st = applyTurnChunkState(undefined, { turnId: 't2', chunk: 'abcdef', textOffset: 0 }, 1000);
  const stDup = applyTurnChunkState(st, { turnId: 't2', chunk: 'bcd', textOffset: 1 }, 1000);
  assert.equal(stDup, st);
});

test('pb-web: LiveTurnStore setBot single-bot fast path isolates notifications & keeps sidebar ref stable', () => {
  const store = new LiveTurnStore();
  let targetCalls = 0;
  let otherCalls = 0;
  let sidebarCalls = 0;
  let metaCalls = 0;

  for (let i = 0; i < 30; i += 1) {
    store.setBot(`bot-${i}`, {
      turnId: `t-${i}`,
      text: 'start',
      steps: [],
      lastTool: 'read',
      toolCount: 1,
      startedAt: 1000,
      segmentSeq: 1,
      interimKind: 'prose',
      interimText: 'start',
      segments: [],
    });
  }

  const sidebarBefore = store.getSidebarSnapshot();
  const metaBefore = store.getLiveTurnMeta('bot-0');

  const unsubTarget = store.subscribeBot('bot-0', () => { targetCalls += 1; });
  const unsubOther = store.subscribeBot('bot-1', () => { otherCalls += 1; });
  const unsubSidebar = store.subscribeSidebar(() => { sidebarCalls += 1; });
  const unsubMeta = store.subscribeBotMeta('bot-0', () => { metaCalls += 1; });

  const chunks = 1000;
  const t0 = performance.now();
  let state = store.getLiveTurn('bot-0');
  for (let i = 0; i < chunks; i += 1) {
    state = applyTurnChunkState(state, { turnId: 't-0', chunk: `tok${i}` }, 1000);
    store.setBot('bot-0', state);
  }
  const elapsedMs = performance.now() - t0;

  unsubTarget();
  unsubOther();
  unsubSidebar();
  unsubMeta();

  assert.equal(targetCalls, chunks);
  assert.equal(otherCalls, 0);
  assert.equal(sidebarCalls, 0);
  assert.equal(metaCalls, 0);
  assert.equal(store.getSidebarSnapshot(), sidebarBefore);
  assert.equal(store.getLiveTurnMeta('bot-0'), metaBefore);
  console.log(`[pb-web bench] LiveTurnStore.setBot + applyTurnChunkState (1000 chunks, 30 active bots): ${elapsedMs.toFixed(2)}ms`);
});
