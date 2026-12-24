import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  applyToolUseEvent,
  applyTurnChunkEvent,
  clearLiveTurn,
} from './liveTurn.ts';
import { LiveTurnStore } from './liveTurnStore.ts';

const HERE = dirname(fileURLToPath(import.meta.url));

test('LiveTurnStore isolates streaming turn_chunk notifications to target bot and skips sidebar', () => {
  const store = new LiveTurnStore();
  let botACalls = 0;
  let botBCalls = 0;
  let sidebarCalls = 0;

  const unsubA = store.subscribeBot('bot-a', () => {
    botACalls += 1;
  });
  const unsubB = store.subscribeBot('bot-b', () => {
    botBCalls += 1;
  });
  const unsubSidebar = store.subscribeSidebar(() => {
    sidebarCalls += 1;
  });

  // Start a turn for bot-a with a tool
  store.update((prev) =>
    applyToolUseEvent(prev, 'bot-a', {
      turnId: 't1',
      tool: 'read',
      seq: 1,
      createdAt: 100,
    }),
  );
  assert.equal(botACalls, 1);
  assert.equal(botBCalls, 0);
  assert.equal(sidebarCalls, 1);

  // Seed the initial prose chunk (transitions interimKind '' -> 'prose')
  store.update((prev) =>
    applyTurnChunkEvent(prev, 'bot-a', {
      turnId: 't1',
      chunk: 'start ',
    }),
  );
  assert.equal(store.getSidebarSnapshot()['bot-a']?.interimKind, 'prose');
  const sidebarAfterStart = store.getSidebarSnapshot();

  // Stream multiple pure text turn_chunks for bot-a
  botACalls = 0;
  botBCalls = 0;
  sidebarCalls = 0;

  for (let i = 0; i < 25; i += 1) {
    store.update((prev) =>
      applyTurnChunkEvent(prev, 'bot-a', {
        turnId: 't1',
        chunk: `tok-${i} `,
      }),
    );
  }

  assert.equal(botACalls, 25);
  assert.equal(botBCalls, 0);
  assert.equal(sidebarCalls, 0);
  assert.equal(store.getSidebarSnapshot(), sidebarAfterStart);
  assert.ok(store.getLiveTurn('bot-a')?.text.includes('tok-24'));

  unsubA();
  unsubB();
  unsubSidebar();
});

test('LiveTurnStore notifies sidebar on lastTool and interimKind changes and preserves unchanged summaries', () => {
  const store = new LiveTurnStore();
  let botACalls = 0;
  let botBCalls = 0;
  let sidebarCalls = 0;

  const unsubA = store.subscribeBot('bot-a', () => {
    botACalls += 1;
  });
  const unsubB = store.subscribeBot('bot-b', () => {
    botBCalls += 1;
  });
  const unsubSidebar = store.subscribeSidebar(() => {
    sidebarCalls += 1;
  });

  store.update((prev) =>
    applyToolUseEvent(prev, 'bot-a', { turnId: 'ta', tool: 'read', seq: 1, createdAt: 10 }),
  );
  store.update((prev) =>
    applyToolUseEvent(prev, 'bot-b', { turnId: 'tb', tool: 'grep', seq: 1, createdAt: 20 }),
  );
  const prevSidebar = store.getSidebarSnapshot();
  const prevBotBSummary = prevSidebar['bot-b'];

  botACalls = 0;
  botBCalls = 0;
  sidebarCalls = 0;

  // Change lastTool on bot-a only
  store.update((prev) =>
    applyToolUseEvent(prev, 'bot-a', { turnId: 'ta', tool: 'bash', seq: 2, createdAt: 30 }),
  );
  assert.equal(botACalls, 1);
  assert.equal(botBCalls, 0);
  assert.equal(sidebarCalls, 1);

  const nextSidebar = store.getSidebarSnapshot();
  assert.notEqual(nextSidebar, prevSidebar);
  assert.equal(nextSidebar['bot-a']?.lastTool, 'bash');
  assert.equal(nextSidebar['bot-b'], prevBotBSummary);

  // Change interimKind on bot-a ('' -> 'thought')
  sidebarCalls = 0;
  store.update((prev) =>
    applyTurnChunkEvent(prev, 'bot-a', {
      turnId: 'ta',
      interimText: 'thinking...',
      interimKind: 'thought',
    }),
  );
  assert.equal(sidebarCalls, 1);
  assert.equal(store.getSidebarSnapshot()['bot-a']?.interimKind, 'thought');
  assert.equal(botBCalls, 0);

  // Clear bot-a -> notifies bot-a and sidebar, not bot-b
  botACalls = 0;
  botBCalls = 0;
  sidebarCalls = 0;
  store.update((prev) => clearLiveTurn(prev, 'bot-a'));
  assert.equal(botACalls, 1);
  assert.equal(botBCalls, 0);
  assert.equal(sidebarCalls, 1);
  assert.equal(store.getLiveTurn('bot-a'), undefined);
  assert.equal(store.getSidebarSnapshot()['bot-a'], undefined);
  assert.equal(store.getSidebarSnapshot()['bot-b'], prevBotBSummary);

  // Clearing absent bot causes zero notifications
  botACalls = 0;
  sidebarCalls = 0;
  store.clearBot('bot-a');
  assert.equal(botACalls, 0);
  assert.equal(sidebarCalls, 0);

  unsubA();
  unsubB();
  unsubSidebar();
});

test('LiveTurnStore supports no-op update, unsubscribe, replaceAll, and clearAll', () => {
  const store = new LiveTurnStore();
  let calls = 0;
  let sidebarCalls = 0;

  const unsubBot = store.subscribeBot('bot-x', () => {
    calls += 1;
  });
  const unsubSidebar = store.subscribeSidebar(() => {
    sidebarCalls += 1;
  });

  // No-op updater
  store.update((prev) => prev);
  assert.equal(calls, 0);
  assert.equal(sidebarCalls, 0);

  // replaceAll notifies
  store.replaceAll({
    'bot-x': {
      turnId: 't1',
      text: 'hello',
      steps: [],
      segments: [],
      toolCount: 0,
      lastTool: 'edit',
    },
  });
  assert.equal(calls, 1);
  assert.equal(sidebarCalls, 1);
  assert.equal(store.getSnapshot()['bot-x']?.text, 'hello');

  // clearAll notifies and resets snapshots
  store.clearAll();
  assert.equal(calls, 2);
  assert.equal(sidebarCalls, 2);
  assert.deepEqual(store.getSnapshot(), {});
  assert.deepEqual(store.getSidebarSnapshot(), {});

  // Unsubscribe stops notifications
  unsubBot();
  unsubSidebar();
  store.clearAll();
  store.setBot('bot-x', {
    turnId: 't2',
    text: 'world',
    steps: [],
    segments: [],
    toolCount: 0,
  });
  assert.equal(calls, 2);
  assert.equal(sidebarCalls, 2);
});

test('App does not hold liveTurnMap state and ChatView/SidebarBotList subscribe via liveTurnStore', () => {
  const appSrc = readFileSync(join(HERE, '..', 'App.tsx'), 'utf8');
  const chatViewSrc = readFileSync(join(HERE, '..', 'components', 'ChatView.tsx'), 'utf8');
  const sidebarListSrc = readFileSync(join(HERE, '..', 'components', 'SidebarBotList.tsx'), 'utf8');

  assert.equal(appSrc.includes('useState<Record<string, LiveTurnState>>'), false);
  assert.equal(appSrc.includes('sidebarLiveTurns'), false);
  assert.equal(appSrc.includes('liveTurnMap'), false);
  assert.equal(chatViewSrc.includes('useLiveTurn('), true);
  assert.equal(sidebarListSrc.includes('useSidebarLiveTurns('), true);
});
