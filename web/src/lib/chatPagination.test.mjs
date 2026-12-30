import assert from 'node:assert/strict';
import fs from 'node:fs';
import test from 'node:test';
import {
  appendNewerMessages,
  computePrependScrollTop,
  firstDurableMessageId,
  isMessageLoaded,
  lastDurableMessageId,
  prependOlderMessages,
  resolvePaginationFromAround,
  resolvePaginationFromLatest,
  shouldTriggerLoadNewer,
  shouldTriggerLoadOlder,
} from './chatPagination.ts';

const msg = (id, role = 'assistant', extra = {}) => ({
  id,
  botId: 'alpha',
  role,
  text: `text ${id}`,
  createdAt: `2026-12-30T00:00:00Z`,
  ...extra,
});

test('firstDurableMessageId and lastDurableMessageId skip synthetic local messages', () => {
  const list = [
    msg('local_c1', 'user', { sendStatus: 'sending' }),
    msg('m1', 'user'),
    msg('m2', 'assistant'),
    msg('local_c2', 'user', { sendStatus: 'failed' }),
  ];
  assert.equal(firstDurableMessageId(list), 'm1');
  assert.equal(lastDurableMessageId(list), 'm2');
  assert.equal(firstDurableMessageId([]), '');
  assert.equal(lastDurableMessageId([]), '');
});

test('isMessageLoaded detects visible loaded messages and ignores internal/rotation rows', () => {
  const list = [msg('m1'), msg('rot1', 'context_rotation'), msg('int1', 'internal')];
  assert.equal(isMessageLoaded(list, 'm1'), true);
  assert.equal(isMessageLoaded(list, 'rot1'), false);
  assert.equal(isMessageLoaded(list, 'int1'), false);
  assert.equal(isMessageLoaded(list, 'm999'), false);
});

test('resolvePaginationFromLatest honors capability flag and legacy fallback', () => {
  const msgs = [msg('m40'), msg('m59')];
  const supported = resolvePaginationFromLatest(
    msgs,
    { hasMoreBefore: true, hasMoreAfter: false, oldestId: 'm40', newestId: 'm59' },
    true,
  );
  assert.equal(supported.hasMoreBefore, true);
  assert.equal(supported.hasMoreAfter, false);
  assert.equal(supported.detached, false);
  assert.equal(supported.oldestId, 'm40');
  assert.equal(supported.newestId, 'm59');

  const legacy = resolvePaginationFromLatest(
    msgs,
    { hasMoreBefore: true, hasMoreAfter: false },
    false,
  );
  assert.equal(legacy.hasMoreBefore, false);
  assert.equal(legacy.hasMoreAfter, false);
  assert.equal(legacy.detached, false);
});

test('resolvePaginationFromAround sets detached=true when hasMoreAfter is true', () => {
  const pageDetached = resolvePaginationFromAround({
    messages: [msg('m25'), msg('m30'), msg('m35')],
    hasMoreBefore: true,
    hasMoreAfter: true,
    oldestId: 'm25',
    newestId: 'm35',
  });
  assert.equal(pageDetached.detached, true);
  assert.equal(pageDetached.hasMoreBefore, true);
  assert.equal(pageDetached.hasMoreAfter, true);

  const pageAtTail = resolvePaginationFromAround({
    messages: [msg('m50'), msg('m59')],
    hasMoreBefore: true,
    hasMoreAfter: false,
  });
  assert.equal(pageAtTail.detached, false);
  assert.equal(pageAtTail.oldestId, 'm50');
  assert.equal(pageAtTail.newestId, 'm59');
});

test('prependOlderMessages deduplicates without capping at 200', () => {
  const current = Array.from({ length: 200 }, (_, i) => msg(`m${i + 50}`));
  const older = Array.from({ length: 55 }, (_, i) => msg(`m${i}`)); // m50..m54 overlap
  const res = prependOlderMessages(current, older);
  assert.equal(res.addedCount, 50);
  assert.equal(res.messages.length, 250);
  assert.equal(res.messages[0].id, 'm0');
  assert.equal(res.messages[49].id, 'm49');
  assert.equal(res.messages[50].id, 'm50');
  assert.equal(res.messages[249].id, 'm249');
});

test('appendNewerMessages deduplicates and preserves chronological order', () => {
  const current = [msg('m10'), msg('m11'), msg('m12')];
  const newer = [msg('m12'), msg('m13'), msg('m14'), msg('m13')];
  const res = appendNewerMessages(current, newer);
  assert.equal(res.addedCount, 2);
  assert.deepEqual(res.messages.map((m) => m.id), ['m10', 'm11', 'm12', 'm13', 'm14']);
});

test('computePrependScrollTop preserves visual anchor position stably', () => {
  assert.equal(computePrependScrollTop(120, 2000, 3400), 1520);
  assert.equal(computePrependScrollTop(0, 2000, 2850), 850);
  assert.equal(computePrependScrollTop(300, 2000, 1900), 300);
});

test('shouldTriggerLoadOlder and shouldTriggerLoadNewer enforce threshold and loading locks', () => {
  assert.equal(shouldTriggerLoadOlder(80, true, false, false, 160), true);
  assert.equal(shouldTriggerLoadOlder(240, true, false, false, 160), false);
  assert.equal(shouldTriggerLoadOlder(10, false, false, false, 160), false);
  assert.equal(shouldTriggerLoadOlder(10, true, true, false, 160), false);
  assert.equal(shouldTriggerLoadOlder(10, true, false, true, 160), false);

  // dist = scrollHeight - scrollTop - clientHeight = 3000 - 2300 - 600 = 100 <= 160
  assert.equal(shouldTriggerLoadNewer(2300, 600, 3000, true, false, false, 160), true);
  assert.equal(shouldTriggerLoadNewer(1500, 600, 3000, true, false, false, 160), false);
  assert.equal(shouldTriggerLoadNewer(2300, 600, 3000, false, false, false, 160), false);
  assert.equal(shouldTriggerLoadNewer(2300, 600, 3000, true, true, false, 160), false);
});

test('useHubData computes addedCount synchronously outside setMsgsMap updater for deferred React 19 batching', () => {
  const src = fs.readFileSync(new URL('../hooks/useHubData.ts', import.meta.url), 'utf8');
  assert.match(src, /const snapRes = prependOlderMessages\(baseSnap \|\| \[\], incoming\);\s*const addedCount = snapRes\.addedCount;/);
  assert.match(src, /const snapRes = appendNewerMessages\(baseSnap \|\| \[\], incoming\);\s*const addedCount = snapRes\.addedCount;/);
  assert.doesNotMatch(src, /setMsgsMap\(\(prev\)\s*=>\s*\{[\s\S]{0,220}addedCount = res\.addedCount;/);
});
