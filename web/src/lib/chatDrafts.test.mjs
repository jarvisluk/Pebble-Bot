import assert from 'node:assert/strict'; import test from 'node:test'; import { ChatDraftStore, botDraftKey, rippleDraftKey, taskDraftKey } from './chatDrafts.ts'; function createMemoryStorage() { const map = new Map(); return { getItem(key) { return map.has(key) ? map.get(key) : null; }, setItem(key, value) { map.set(key, String(value)); }, removeItem(key) { map.delete(key); }, dump() { return Object.fromEntries(map.entries()); } }; } test('draft keys normalize ids and return null for empty', () => { assert.equal(botDraftKey('alpha'), 'bot:alpha'); assert.equal(botDraftKey('  '), null); assert.equal(taskDraftKey('t-1'), 'task:t-1'); assert.equal(rippleDraftKey('r-9'), 'ripple:r-9'); });
test('ChatDraftStore preserves drafts across conversation switches and reloads', () => {
  const storage = createMemoryStorage(); const store1 = new ChatDraftStore({ scope: 'http://localhost:3789', storage, persistDelayMs: 0 }); store1.setText(botDraftKey('bot-a'), 'draft for a'); store1.setText(botDraftKey('bot-b'), 'draft for b'); store1.setText(taskDraftKey('task-1'), 'task note'); store1.setText(rippleDraftKey('rip-1'), 'ripple post'); assert.equal(store1.getText(botDraftKey('bot-a')), 'draft for a'); assert.equal(store1.getText(botDraftKey('bot-b')), 'draft for b'); const store2 = new ChatDraftStore({ scope: 'http://localhost:3789', storage, persistDelayMs: 0 }); assert.equal(store2.getText(botDraftKey('bot-a')), 'draft for a'); assert.equal(store2.getText(botDraftKey('bot-b')), 'draft for b'); assert.equal(store2.getText(taskDraftKey('task-1')), 'task note'); assert.equal(store2.getText(rippleDraftKey('rip-1')), 'ripple post'); const otherScope = new ChatDraftStore({ scope: 'http://other:3789', storage, persistDelayMs: 0 }); assert.equal(otherScope.getText(botDraftKey('bot-a')), '');
});
test('ChatDraftStore notifies only subscribers of the updated key and cleans empty entries', () => { const storage = createMemoryStorage(); const store = new ChatDraftStore({ scope: 'test', storage, persistDelayMs: 0 }); let callsA = 0; let callsB = 0; const unsubA = store.subscribe('bot:a', () => { callsA += 1; }); const unsubB = store.subscribe('bot:b', () => { callsB += 1; }); store.setText('bot:a', 'hello'); assert.equal(callsA, 1); assert.equal(callsB, 0); store.setText('bot:a', (prev) => `${prev} world`); assert.equal(store.getText('bot:a'), 'hello world'); assert.equal(callsA, 2); store.setText('bot:a', ''); assert.equal(store.getText('bot:a'), ''); assert.deepEqual(storage.dump(), {}); unsubA(); unsubB(); });
test('ChatDraftStore preserves in-memory attachments per key and clears them on clear()', () => { const store = new ChatDraftStore({ scope: 'test', storage: null }); const att = { localId: '1', name: 'pic.png', mime: 'image/png', size: 12, status: 'ready' }; store.setAttachments('bot:a', [att]); assert.equal(store.getAttachments('bot:a').length, 1); assert.equal(store.getAttachments('bot:b').length, 0); store.clear('bot:a'); assert.equal(store.getAttachments('bot:a').length, 0); });
test('ChatDraftStore keeps oversized drafts (>64000 chars) in memory without persisting them to localStorage', () => {
  const storage = createMemoryStorage();
  const store = new ChatDraftStore({ scope: 'http://localhost:3789', storage, persistDelayMs: 0 });
  store.setText('bot:small', 'short draft');
  const huge = 'x'.repeat(65_000);
  store.setText('bot:huge', huge);
  assert.equal(store.getText('bot:huge'), huge);
  const reloaded = new ChatDraftStore({ scope: 'http://localhost:3789', storage, persistDelayMs: 0 });
  assert.equal(reloaded.getText('bot:small'), 'short draft');
  assert.equal(reloaded.getText('bot:huge'), '');
  // Replacing a previously persisted draft with an oversized draft removes it from storage.
  store.setText('bot:small', huge);
  const reloaded2 = new ChatDraftStore({ scope: 'http://localhost:3789', storage, persistDelayMs: 0 });
  assert.equal(reloaded2.getText('bot:small'), '');
  assert.deepEqual(storage.dump(), {});
});
