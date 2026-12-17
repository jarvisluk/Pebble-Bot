import assert from 'node:assert/strict'; import test from 'node:test'; import { IndexedDBChatCache, areMessageListsEquivalent, areMessagesEquivalent, mergeCachedWithInMemory, prepareMessagesForCache, readCachedBotsSnapshot, resolveWebCacheScope, sanitizeCachedBots, writeCachedBotsSnapshot } from './chatCache.ts'; function msg(id, extra = {}) { return { id, botId: 'alpha', role: 'assistant', text: `text-${id}`, createdAt: '2026-12-01T00:00:00Z', ...extra }; } test('resolveWebCacheScope prefers server hostId and falls back to origin', () => { assert.equal(resolveWebCacheScope({ protocolVersion: 2, hostId: 'mac-mini-01' }, 'http://127.0.0.1:3789'), 'hub:mac-mini-01'); assert.equal(resolveWebCacheScope({ protocolVersion: 2, hostId: '  ' }, 'http://127.0.0.1:3789'), 'origin:http://127.0.0.1:3789'); assert.equal(resolveWebCacheScope(null, 'http://localhost:3790'), 'origin:http://localhost:3790'); }); test('prepareMessagesForCache strips synthetic local messages and trims to limit', () => { const list = [msg('m1'), { id: 'command_123', botId: 'alpha', role: 'system', from: 'command', text: 'status', createdAt: '2026-12-01T00:00:01Z' }, msg('m2'), { id: 'error_456', botId: 'alpha', role: 'system', from: 'error', text: 'failed', createdAt: '2026-12-01T00:00:02Z' }, msg('m3'), msg('m4')]; const prepared = prepareMessagesForCache(list, 2); assert.deepEqual(prepared.map((m) => m.id), ['m3', 'm4']); });
test('mergeCachedWithInMemory preserves cached history and overlays newer SSE messages and updates', () => { const cached = [msg('m1', { sessionId: 's1', turn: 1 }), msg('m2', { sessionId: 's1', turn: 1, durationMs: 0 })]; const inMem = [msg('m2', { sessionId: 's1', turn: 1, durationMs: 420, costUsd: 0.01 }), msg('m3', { sessionId: 's2', turn: 1, role: 'user' }), msg('rot1', { sessionId: 's2', turn: 0, role: 'context_rotation', text: 'rotated' })]; const { messages, dirty } = mergeCachedWithInMemory(cached, inMem); assert.equal(dirty, true); assert.deepEqual(messages.map((m) => m.id), ['m1', 'm2', 'rot1', 'm3']); assert.equal(messages[1].durationMs, 420); assert.equal(messages[1].costUsd, 0.01); });
test('mergeCachedWithInMemory marks clean when inMemory has no durable diffs', () => { const cached = [msg('m1'), msg('m2')]; assert.deepEqual(mergeCachedWithInMemory(cached, []), { messages: cached, dirty: false }); const synthetic = { id: 'command_1', botId: 'alpha', role: 'system', from: 'command', text: 'ok', createdAt: '2026-12-01T00:00:03Z' }; const res = mergeCachedWithInMemory(cached, [synthetic]); assert.equal(res.dirty, false); assert.deepEqual(res.messages.map((m) => m.id), ['m1', 'm2', 'command_1']); }); test('areMessageListsEquivalent detects metadata changes and matches identical snapshots', () => { const a = [msg('m1', { durationMs: 100, tools: ['bash'] })]; const b = [msg('m1', { durationMs: 100, tools: ['bash'] })]; const c = [msg('m1', { durationMs: 250, tools: ['bash'] })]; const d = [msg('m1', { durationMs: 100, tools: ['bash', 'read'] })]; const e = [msg('m1', { durationMs: 100, tools: ['bash'], coldReason: 'provider_ttl_expired' })]; const f = [msg('m1', { durationMs: 100, tools: ['bash'], botReadAt: '2026-12-01T00:01:00Z' })]; const g = [msg('m1', { durationMs: 100, tools: ['bash'], card: { id: 'c1', title: 'Approve', status: 'pending' } })]; const h = [msg('m1', { durationMs: 100, tools: ['bash'], card: { id: 'c1', title: 'Approve', status: 'confirmed' } })]; assert.equal(areMessagesEquivalent(a[0], b[0]), true); assert.equal(areMessageListsEquivalent(a, b), true); assert.equal(areMessageListsEquivalent(a, c), false); assert.equal(areMessageListsEquivalent(a, d), false); assert.equal(areMessageListsEquivalent(a, e), false); assert.equal(areMessageListsEquivalent(a, f), false); assert.equal(areMessageListsEquivalent(g, h), false); });
test('bot snapshot cache sanitizes runtime fields, deduplicates identical writes, and filters stale/synthetic previews', () => {
  const mem = new Map();
  let setCalls = 0;
  const storage = { getItem: (k) => (mem.has(k) ? mem.get(k) : null), setItem: (k, v) => { setCalls += 1; mem.set(k, v); }, removeItem: (k) => mem.delete(k) };
  const bots = [{ id: 'alpha', name: 'Alpha', busy: true, compacting: true, queued: 3, liveTurn: { turnId: 't1', lastTool: 'bash' } }];
  const sanitized = sanitizeCachedBots(bots); assert.equal(sanitized[0].busy, false); assert.equal(sanitized[0].compacting, false); assert.equal(sanitized[0].queued, 0); assert.equal(sanitized[0].liveTurn, undefined);
  writeCachedBotsSnapshot(bots, { alpha: msg('m2'), ghost: msg('g1'), cmd: { id: 'command_1', botId: 'alpha', role: 'system', from: 'command', text: 'ok' } }, 'http://127.0.0.1:3789', storage);
  assert.equal(setCalls, 1);
  // Identical payload (even with different runtime busy/queued fields) skips localStorage.setItem
  writeCachedBotsSnapshot([{ id: 'alpha', name: 'Alpha', busy: false, compacting: false, queued: 0 }], { alpha: msg('m2') }, 'http://127.0.0.1:3789', storage);
  assert.equal(setCalls, 1);
  // Changed last preview writes again
  writeCachedBotsSnapshot(bots, { alpha: msg('m3') }, 'http://127.0.0.1:3789', storage);
  assert.equal(setCalls, 2);
  const loaded = readCachedBotsSnapshot('http://127.0.0.1:3789', storage); assert.ok(loaded); assert.deepEqual(loaded.bots.map((b) => b.id), ['alpha']); assert.equal(loaded.bots[0].busy, false); assert.deepEqual(Object.keys(loaded.last), ['alpha']); assert.equal(loaded.last.alpha.id, 'm3'); assert.equal(readCachedBotsSnapshot('http://127.0.0.1:9999', storage), null);
});

function installMockIndexedDB() {
  const rows = new Map();
  const stats = { puts: 0, deletes: 0, counts: 0, readwriteTxs: 0, readonlyTxs: 0 };
  const prevIndexedDB = globalThis.indexedDB;
  const prevIDBKeyRange = globalThis.IDBKeyRange;

  function makeReq(executor) {
    const req = { result: undefined, onsuccess: null, onerror: null };
    queueMicrotask(() => {
      try {
        req.result = executor();
        req.onsuccess?.();
      } catch (err) {
        req.error = err;
        req.onerror?.();
      }
    });
    return req;
  }

  const db = {
    objectStoreNames: { contains: () => true },
    close() {},
    transaction(_storeName, mode) {
      if (mode === 'readwrite') stats.readwriteTxs += 1;
      else stats.readonlyTxs += 1;
      const tx = { oncomplete: null, onerror: null, onabort: null };
      let pendingOps = 0;
      const finishOp = () => {
        pendingOps -= 1;
        if (pendingOps === 0) {
          queueMicrotask(() => tx.oncomplete?.());
        }
      };
      const track = (executor) => {
        pendingOps += 1;
        const req = { result: undefined, onsuccess: null, onerror: null };
        queueMicrotask(() => {
          try {
            req.result = executor();
            req.onsuccess?.();
          } catch (err) {
            req.error = err;
            req.onerror?.();
          } finally {
            finishOp();
          }
        });
        return req;
      };
      const store = {
        put(record) {
          return track(() => {
            stats.puts += 1;
            rows.set(record.key, structuredClone(record));
            return record.key;
          });
        },
        get(key) {
          return track(() => (rows.has(key) ? structuredClone(rows.get(key)) : undefined));
        },
        delete(key) {
          return track(() => {
            stats.deletes += 1;
            rows.delete(key);
          });
        },
        count() {
          return track(() => {
            stats.counts += 1;
            return rows.size;
          });
        },
        getAll() {
          return track(() => Array.from(rows.values(), (r) => structuredClone(r)));
        },
        index() {
          return {
            getAll(range) {
              const scope = range?.value;
              return track(() => Array.from(rows.values()).filter((r) => r.scope === scope).map((r) => structuredClone(r)));
            },
          };
        },
      };
      tx.objectStore = () => store;
      return tx;
    },
  };

  globalThis.IDBKeyRange = { only: (value) => ({ value }) };
  globalThis.indexedDB = {
    open() {
      const req = makeReq(() => db);
      req.onupgradeneeded = null;
      req.onblocked = null;
      return req;
    },
  };

  return {
    rows,
    stats,
    restore() {
      globalThis.indexedDB = prevIndexedDB;
      globalThis.IDBKeyRange = prevIDBKeyRange;
    },
  };
}

test('IndexedDBChatCache deduplicates identical writes, throttles cap checks, and invalidates on delete/prune', async () => {
  const mock = installMockIndexedDB();
  try {
    const cache = new IndexedDBChatCache();
    const list1 = [msg('m1'), msg('m2')];

    // First write persists and triggers cap check once for the new key
    await cache.writeBot('hub:s1', 'alpha', list1, '"e1"');
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(mock.stats.puts, 1);
    assert.equal(mock.stats.counts, 1);

    // Identical write (even with synthetic local messages appended) is a zero-I/O no-op
    await cache.writeBot('hub:s1', 'alpha', [...list1, { id: 'command_9', botId: 'alpha', role: 'system', from: 'command', text: '/status', createdAt: '2026-12-01T00:00:05Z' }], '"e1"');
    assert.equal(mock.stats.puts, 1);
    assert.equal(mock.stats.counts, 1);

    // Changed etag persists, and does NOT trigger enforceEntryCap on existing key
    await cache.writeBot('hub:s1', 'alpha', list1, '"e2"');
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(mock.stats.puts, 2);
    assert.equal(mock.stats.counts, 1);

    // Changed message text persists, still throttled for cap check
    const list2 = [msg('m1'), msg('m2', { text: 'updated' })];
    await cache.writeBot('hub:s1', 'alpha', list2, '"e2"');
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(mock.stats.puts, 3);
    assert.equal(mock.stats.counts, 1);

    // deleteBot invalidates dedup cache so writing list2 again persists
    await cache.deleteBot('hub:s1', 'alpha');
    assert.equal(await cache.readBot('hub:s1', 'alpha'), null);
    await cache.writeBot('hub:s1', 'alpha', list2, '"e2"');
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(mock.stats.puts, 4);
    assert.equal(mock.stats.counts, 2);

    // pruneScope invalidates removed bots so re-writing them persists
    await cache.writeBot('hub:s1', 'beta', [msg('b1')], '"eb1"');
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(mock.stats.puts, 5);
    await cache.pruneScope('hub:s1', new Set(['alpha']));
    assert.equal(await cache.readBot('hub:s1', 'beta'), null);
    await cache.writeBot('hub:s1', 'beta', [msg('b1')], '"eb1"');
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(mock.stats.puts, 6);

    // Concurrent writes to the same key coalesce while resolving with the latest payload
    const putsBeforeBurst = mock.stats.puts;
    await Promise.all([
      cache.writeBot('hub:s1', 'alpha', [msg('m1'), msg('m3')], '"e3"'),
      cache.writeBot('hub:s1', 'alpha', [msg('m1'), msg('m4')], '"e4"'),
      cache.writeBot('hub:s1', 'alpha', [msg('m1'), msg('m5')], '"e5"'),
    ]);
    assert.ok(mock.stats.puts - putsBeforeBurst <= 2, `expected coalesced writes <= 2, got ${mock.stats.puts - putsBeforeBurst}`);
    const latest = await cache.readBot('hub:s1', 'alpha');
    assert.equal(latest?.etag, '"e5"');
    assert.deepEqual(latest?.messages.map((m) => m.id), ['m1', 'm5']);
  } finally {
    mock.restore();
  }
});
