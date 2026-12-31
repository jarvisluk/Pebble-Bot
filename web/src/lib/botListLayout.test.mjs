import test from 'node:test'; import assert from 'node:assert/strict'; import { createEmptyBotListLayout, createBotGroup, dissolveBotGroup, flattenResolvedBotList, getSharedBotLastTimestamps, getSharedBotListLayout, moveBotToGroup, pinnedIdsEqual, renameBotGroup, reorderManualBot, reorderManualGroup, reorderPinnedBots, resolveBotList, resolveOrderedBots, setPinnedIds, setSharedBotListLayout, setSortMode, subscribeBotLastTimestamps, subscribeBotListLayout, syncSharedBotLastTimestamps, toggleBotGroupCollapsed, togglePinBot } from './botListLayout.ts'; const BOTS = [{ id: 'a', name: 'Alpha' }, { id: 'b', name: 'Beta' }, { id: 'c', name: 'Gamma' }, { id: 'd', name: 'Delta' }]; const ALL_IDS = BOTS.map((b) => b.id); test('pinned divider visibility and pinned manual reorder', () => { const ts = { a: '2026-01-01T00:00:01Z', b: '2026-01-01T00:00:02Z', c: '2026-01-01T00:00:03Z', d: '2026-01-01T00:00:04Z' }; let s = createEmptyBotListLayout(); assert.equal(resolveBotList(s, BOTS, ts, '').showPinnedDivider, false); s = togglePinBot(s, 'a'); const one = resolveBotList(s, BOTS, ts, ''); assert.equal(one.showPinnedDivider, true); assert.deepEqual(one.pinned.map((b) => b.id), ['a']); assert.deepEqual(one.recentUnpinned.map((b) => b.id), ['d', 'c', 'b']); s = togglePinBot(s, 'b'); s = togglePinBot(s, 'c'); assert.deepEqual(s.pinnedIds, ['c', 'b', 'a']); s = reorderPinnedBots(s, 'a', 'c', ALL_IDS); assert.deepEqual(s.pinnedIds, ['a', 'c', 'b']); assert.deepEqual(resolveBotList(s, BOTS, ts, '').pinned.map((b) => b.id), ['a', 'c', 'b']); });
test('bot group create, move, reorder, collapse, search, and dissolve', () => {
  let s = togglePinBot(createEmptyBotListLayout(), 'a'); const created = createBotGroup(s, 'Engineering', ALL_IDS, 'b', 'grp_eng'); assert.equal(created.groupId, 'grp_eng'); s = moveBotToGroup(created.state, 'c', 'grp_eng', ALL_IDS); const resolved = resolveBotList(s, BOTS, {}, ''); assert.equal(resolved.showPinnedDivider, true); assert.equal(resolved.manualItems.length, 2); assert.equal(resolved.manualItems[0].kind, 'group'); if (resolved.manualItems[0].kind === 'group') { assert.deepEqual(resolved.manualItems[0].members.map((b) => b.id), ['b', 'c']); } s = reorderManualBot(s, 'c', 'b', ALL_IDS); s = reorderManualBot(s, 'd', 'b', ALL_IDS); const afterDrag = resolveBotList(s, BOTS, {}, ''); assert.equal(afterDrag.manualItems.length, 1); if (afterDrag.manualItems[0].kind === 'group') { assert.deepEqual(afterDrag.manualItems[0].members.map((b) => b.id), ['c', 'd', 'b']); } s = renameBotGroup(s, 'grp_eng', 'Core'); s = toggleBotGroupCollapsed(s, 'grp_eng'); assert.equal(s.groups[0].name, 'Core'); assert.equal(s.groups[0].collapsed, true); const searched = resolveBotList(s, BOTS, {}, 'delta'); assert.equal(searched.isSearching, true); assert.deepEqual(searched.searchResults.map((b) => b.id), ['d']); s = dissolveBotGroup(s, 'grp_eng'); assert.equal(s.groups.length, 0); const dissolved = resolveBotList(s, BOTS, {}, ''); assert.deepEqual(dissolved.manualItems.map((it) => (it.kind === 'bot' ? it.bot.id : '')), ['c', 'd', 'b']);
});
test('group reordering relative to other groups and ungrouped bots', () => { let s = setSortMode(createEmptyBotListLayout(), 'manual'); s = createBotGroup(s, 'G1', ALL_IDS, 'a', 'g1').state; s = createBotGroup(s, 'G2', ALL_IDS, 'b', 'g2').state; s = reorderManualGroup(s, 'g2', { type: 'group', id: 'g1' }, ALL_IDS); const resolved = resolveBotList(s, BOTS, {}, ''); assert.deepEqual(resolved.manualItems.map((it) => (it.kind === 'group' ? `group:${it.group.id}` : `bot:${it.bot.id}`)), ['group:g2', 'group:g1', 'bot:c', 'bot:d']); }); test('setPinnedIds dedupes and preserves identity when unchanged', () => { let s = setPinnedIds(createEmptyBotListLayout(), ['b', 'a', 'b', '']); assert.deepEqual(s.pinnedIds, ['b', 'a']); assert.equal(pinnedIdsEqual(s.pinnedIds, ['b', 'a']), true); assert.equal(setPinnedIds(s, ['b', 'a']), s); s = setPinnedIds(s, []); assert.deepEqual(s.pinnedIds, []); });

test('resolveOrderedBots matches main chat list order (pinned order + recent activity desc + manual groups + search)', () => {
  const ts = {
    a: '2026-01-01T00:00:01Z',
    b: '2026-01-01T00:00:04Z',
    c: '2026-01-01T00:00:02Z',
    d: '2026-01-01T00:00:03Z',
  };
  let s = setPinnedIds(createEmptyBotListLayout(), ['c', 'a']);
  assert.deepEqual(resolveOrderedBots(s, BOTS, ts).map((b) => b.id), ['c', 'a', 'b', 'd']);
  assert.deepEqual(resolveOrderedBots(s, BOTS, ts).filter((b) => b.id !== 'a').map((b) => b.id), ['c', 'b', 'd']);

  // Updating recent activity reorders unpinned bots while keeping pinned order intact
  const updatedTs = { ...ts, d: '2026-01-01T00:00:10Z' };
  assert.deepEqual(resolveOrderedBots(s, BOTS, updatedTs).map((b) => b.id), ['c', 'a', 'd', 'b']);

  // Search respects pinned order first, then recent order
  assert.deepEqual(resolveOrderedBots(s, BOTS, updatedTs, 'a').map((b) => b.id), ['c', 'a', 'd', 'b']);

  // Manual mode flattens pinned first, then groups and standalone bots in sidebar order
  s = setSortMode(createEmptyBotListLayout(), 'manual');
  s = setPinnedIds(s, ['d']);
  s = createBotGroup(s, 'Core', ALL_IDS, 'b', 'grp_core').state;
  s = moveBotToGroup(s, 'c', 'grp_core', ALL_IDS);
  assert.deepEqual(
    flattenResolvedBotList(resolveBotList(s, BOTS, ts, '')).map((b) => b.id),
    ['d', 'a', 'b', 'c'],
  );
});

test('shared bot list layout and lastTimestamps stores notify subscribers only on real changes', () => {
  let layoutHits = 0;
  const unsubLayout = subscribeBotListLayout(() => { layoutHits += 1; });
  const s1 = setPinnedIds(createEmptyBotListLayout(), ['c', 'a']);
  setSharedBotListLayout(s1, false);
  assert.equal(getSharedBotListLayout(), s1);
  assert.equal(layoutHits, 1);
  setSharedBotListLayout(s1, false);
  assert.equal(layoutHits, 1);
  unsubLayout();

  let tsHits = 0;
  const unsubTs = subscribeBotLastTimestamps(() => { tsHits += 1; });
  syncSharedBotLastTimestamps({ a: { createdAt: '2026-01-01T00:00:01Z' }, b: { createdAt: '2026-01-01T00:00:05Z' } });
  assert.deepEqual(getSharedBotLastTimestamps(), { a: '2026-01-01T00:00:01Z', b: '2026-01-01T00:00:05Z' });
  assert.equal(tsHits, 1);
  // Same timestamps with new object reference should not notify
  syncSharedBotLastTimestamps({ a: { createdAt: '2026-01-01T00:00:01Z' }, b: { createdAt: '2026-01-01T00:00:05Z' } });
  assert.equal(tsHits, 1);
  // Updated timestamp should notify
  syncSharedBotLastTimestamps({ a: { createdAt: '2026-01-01T00:00:09Z' }, b: { createdAt: '2026-01-01T00:00:05Z' } });
  assert.equal(tsHits, 2);
  assert.equal(getSharedBotLastTimestamps().a, '2026-01-01T00:00:09Z');
  unsubTs();
});
