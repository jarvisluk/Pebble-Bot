import assert from 'node:assert/strict';
import test from 'node:test';
import {
  areMessageListsEquivalent,
  areMessagesEquivalent,
  mergeCachedWithInMemory,
  prepareMessagesForCache,
  readCachedBotsSnapshot,
  resolveWebCacheScope,
  sanitizeCachedBots,
  writeCachedBotsSnapshot,
} from './chatCache.ts';

function msg(id, extra = {}) {
  return {
    id,
    botId: 'alpha',
    role: 'assistant',
    text: `text-${id}`,
    createdAt: '2026-12-01T00:00:00Z',
    ...extra,
  };
}

test('resolveWebCacheScope prefers server hostId and falls back to origin', () => {
  assert.equal(resolveWebCacheScope({ protocolVersion: 2, hostId: 'mac-mini-01' }, 'http://127.0.0.1:3789'), 'hub:mac-mini-01');
  assert.equal(resolveWebCacheScope({ protocolVersion: 2, hostId: '  ' }, 'http://127.0.0.1:3789'), 'origin:http://127.0.0.1:3789');
  assert.equal(resolveWebCacheScope(null, 'http://localhost:3790'), 'origin:http://localhost:3790');
});

test('prepareMessagesForCache strips synthetic local messages and trims to limit', () => {
  const list = [
    msg('m1'),
    { id: 'command_123', botId: 'alpha', role: 'system', from: 'command', text: 'status', createdAt: '2026-12-01T00:00:01Z' },
    msg('m2'),
    { id: 'error_456', botId: 'alpha', role: 'system', from: 'error', text: 'failed', createdAt: '2026-12-01T00:00:02Z' },
    msg('m3'),
    msg('m4'),
  ];
  const prepared = prepareMessagesForCache(list, 2);
  assert.deepEqual(
    prepared.map((m) => m.id),
    ['m3', 'm4']
  );
});

test('mergeCachedWithInMemory preserves cached history and overlays newer SSE messages and updates', () => {
  const cached = [
    msg('m1', { sessionId: 's1', turn: 1 }),
    msg('m2', { sessionId: 's1', turn: 1, durationMs: 0 }),
  ];
  const inMem = [
    msg('m2', { sessionId: 's1', turn: 1, durationMs: 420, costUsd: 0.01 }),
    msg('m3', { sessionId: 's2', turn: 1, role: 'user' }),
    msg('rot1', { sessionId: 's2', turn: 0, role: 'context_rotation', text: 'rotated' }),
  ];

  const { messages, dirty } = mergeCachedWithInMemory(cached, inMem);
  assert.equal(dirty, true);
  assert.deepEqual(
    messages.map((m) => m.id),
    ['m1', 'm2', 'rot1', 'm3']
  );
  assert.equal(messages[1].durationMs, 420);
  assert.equal(messages[1].costUsd, 0.01);
});

test('mergeCachedWithInMemory marks clean when inMemory has no durable diffs', () => {
  const cached = [msg('m1'), msg('m2')];
  assert.deepEqual(mergeCachedWithInMemory(cached, []), { messages: cached, dirty: false });

  const synthetic = {
    id: 'command_1',
    botId: 'alpha',
    role: 'system',
    from: 'command',
    text: 'ok',
    createdAt: '2026-12-01T00:00:03Z',
  };
  const res = mergeCachedWithInMemory(cached, [synthetic]);
  assert.equal(res.dirty, false);
  assert.deepEqual(
    res.messages.map((m) => m.id),
    ['m1', 'm2', 'command_1']
  );
});

test('areMessageListsEquivalent detects metadata changes and matches identical snapshots', () => {
  const a = [msg('m1', { durationMs: 100, tools: ['bash'] })];
  const b = [msg('m1', { durationMs: 100, tools: ['bash'] })];
  const c = [msg('m1', { durationMs: 250, tools: ['bash'] })];
  const d = [msg('m1', { durationMs: 100, tools: ['bash', 'read'] })];

  assert.equal(areMessagesEquivalent(a[0], b[0]), true);
  assert.equal(areMessageListsEquivalent(a, b), true);
  assert.equal(areMessageListsEquivalent(a, c), false);
  assert.equal(areMessageListsEquivalent(a, d), false);
});

test('bot snapshot cache sanitizes runtime fields and filters stale/synthetic previews', () => {
  const mem = new Map();
  const storage = {
    getItem: (k) => (mem.has(k) ? mem.get(k) : null),
    setItem: (k, v) => mem.set(k, v),
    removeItem: (k) => mem.delete(k),
  };
  const bots = [
    {
      id: 'alpha',
      name: 'Alpha',
      busy: true,
      compacting: true,
      queued: 3,
      liveTurn: { turnId: 't1', lastTool: 'bash' },
    },
  ];
  const sanitized = sanitizeCachedBots(bots);
  assert.equal(sanitized[0].busy, false);
  assert.equal(sanitized[0].compacting, false);
  assert.equal(sanitized[0].queued, 0);
  assert.equal(sanitized[0].liveTurn, undefined);

  writeCachedBotsSnapshot(
    bots,
    {
      alpha: msg('m2'),
      ghost: msg('g1'),
      cmd: { id: 'command_1', botId: 'alpha', role: 'system', from: 'command', text: 'ok' },
    },
    'http://127.0.0.1:3789',
    storage
  );

  const loaded = readCachedBotsSnapshot('http://127.0.0.1:3789', storage);
  assert.ok(loaded);
  assert.deepEqual(
    loaded.bots.map((b) => b.id),
    ['alpha']
  );
  assert.equal(loaded.bots[0].busy, false);
  assert.deepEqual(Object.keys(loaded.last), ['alpha']);
  assert.equal(readCachedBotsSnapshot('http://127.0.0.1:9999', storage), null);
});
