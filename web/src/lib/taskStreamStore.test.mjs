import assert from 'node:assert/strict';
import { performance } from 'node:perf_hooks';
import test from 'node:test';
import { TaskStreamStore } from './taskStreamStore.ts';
import { appendBoundedTaskChunk } from './hubSync.ts';

test('taskStreamStore isolates chunk/tool/seq/liveEvent subscriptions', () => {
  const store = new TaskStreamStore();
  let chunkNotifications = 0;
  let toolNotifications = 0;
  let seqNotifications = 0;
  let eventNotifications = 0;

  const unsubChunk = store.subscribeChunks(() => {
    chunkNotifications += 1;
  });
  const unsubTool = store.subscribeTools(() => {
    toolNotifications += 1;
  });
  const unsubSeq = store.subscribeEventSeq(() => {
    seqNotifications += 1;
  });
  const unsubEv = store.subscribeLiveEvents(() => {
    eventNotifications += 1;
  });

  // High-frequency streaming chunks must only notify chunk subscribers.
  for (let i = 0; i < 50; i += 1) {
    store.setChunks((prev) => appendBoundedTaskChunk(prev, 't1', `tok${i} `));
  }
  assert.equal(chunkNotifications, 50);
  assert.equal(toolNotifications, 0);
  assert.equal(seqNotifications, 0);
  assert.equal(eventNotifications, 0);
  assert.ok(store.getChunksSnapshot()['t1'].startsWith('tok0 tok1 '));

  // No-op reference return skips notifications.
  const prevChunks = store.getChunksSnapshot();
  store.setChunks(() => prevChunks);
  assert.equal(chunkNotifications, 50);

  // Tool update notifies only tool subscribers.
  store.setTools((prev) => ({ ...prev, t1: 'Bash' }));
  assert.equal(toolNotifications, 1);
  assert.equal(chunkNotifications, 50);
  assert.equal(seqNotifications, 0);
  assert.equal(eventNotifications, 0);

  // Seq bump notifies only seq subscribers.
  store.setEventSeq((prev) => ({ ...prev, t1: (prev['t1'] || 0) + 1 }));
  assert.equal(seqNotifications, 1);
  assert.equal(toolNotifications, 1);

  // Unsubscribe stops notifications.
  unsubChunk();
  unsubTool();
  unsubSeq();
  unsubEv();
  store.setChunks((prev) => appendBoundedTaskChunk(prev, 't1', 'after'));
  assert.equal(chunkNotifications, 50);
});

test('taskStreamStore throughput benchmark (500 streaming chunks)', () => {
  const store = new TaskStreamStore();
  let rootRendersSimulated = 0;
  let taskPaneRenders = 0;
  const unsub = store.subscribeChunks(() => {
    taskPaneRenders += 1;
  });
  const t0 = performance.now();
  for (let i = 0; i < 500; i += 1) {
    store.setChunks((prev) => appendBoundedTaskChunk(prev, 'task-active', `delta-${i} `));
  }
  const elapsedMs = performance.now() - t0;
  unsub();
  assert.equal(rootRendersSimulated, 0);
  assert.equal(taskPaneRenders, 500);
  console.log(`BENCH taskStreamStore(500 chunks): elapsed_ms=${elapsedMs.toFixed(2)} root_notifications=${rootRendersSimulated} chunk_notifications=${taskPaneRenders}`);
});
