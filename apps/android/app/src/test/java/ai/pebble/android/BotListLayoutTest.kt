package ai.pebble.android
import ai.pebble.android.data.BotListLayoutState; import ai.pebble.android.data.BotManualEntry; import ai.pebble.android.data.BotSortMode; import ai.pebble.android.data.BotStatus; import ai.pebble.android.data.ResolvedManualItem; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertNotNull; import org.junit.Assert.assertTrue; import org.junit.Test
class BotListLayoutTest {
    private fun bot(id: String, name: String = id) = BotStatus(id = id, name = name); @Test fun pinnedDividerVisibilityAndOrder() { val bots = listOf(bot("a"), bot("b"), bot("c")); val ts = mapOf("a" to "2026-01-01T00:00:01Z", "b" to "2026-01-01T00:00:02Z", "c" to "2026-01-01T00:00:03Z"); var layout = BotListLayoutState(); assertFalse(layout.resolve(bots, ts, BotSortMode.RECENT, "").showPinnedDivider); layout = layout.togglePin("a"); val one = layout.resolve(bots, ts, BotSortMode.RECENT, ""); assertTrue(one.showPinnedDivider); assertEquals(listOf("a"), one.pinned.map { it.id }); assertEquals(listOf("c", "b"), one.recentUnpinned.map { it.id }); layout = layout.togglePin("b").togglePin("c"); val all = layout.resolve(bots, ts, BotSortMode.RECENT, ""); assertFalse(all.showPinnedDivider); assertEquals(listOf("c", "b", "a"), all.pinned.map { it.id }) }; @Test fun pinnedManualReorderWorksInRecentAndManual() { val bots = listOf(bot("a"), bot("b"), bot("c"), bot("d")); var layout = BotListLayoutState(pinnedIds = listOf("a", "b", "c")); layout = layout.reorderPinned("c", "a", bots.map { it.id }); assertEquals(listOf("c", "a", "b"), layout.pinnedIds); assertEquals(listOf("c", "a", "b"), layout.resolve(bots, emptyMap(), BotSortMode.RECENT, "").pinned.map { it.id }); assertEquals(listOf("c", "a", "b"), layout.resolve(bots, emptyMap(), BotSortMode.MANUAL, "").pinned.map { it.id }) }
    @Test fun groupCreateMoveReorderDissolve() {
        val bots = listOf(bot("a"), bot("b"), bot("c"), bot("d")); val ids = bots.map { it.id }; var layout = BotListLayoutState(pinnedIds = listOf("a")); val (afterCreate, gid) = layout.createGroup("Engineering", "b", ids); assertNotNull(gid); layout = afterCreate.moveBotToGroup("c", gid, ids); val resolved = layout.resolve(bots, emptyMap(), BotSortMode.MANUAL, ""); assertTrue(resolved.showPinnedDivider); assertEquals(2, resolved.manualItems.size); val gEntry = resolved.manualItems[0] as ResolvedManualItem.GroupEntry; assertEquals("Engineering", gEntry.group.name); assertEquals(listOf("b", "c"), gEntry.members.map { it.id }); layout = layout.reorderManualBot("c", "b", ids); layout = layout.reorderManualBot("d", "b", ids); val afterDrag = layout.resolve(bots, emptyMap(), BotSortMode.MANUAL, ""); val updatedGroup = afterDrag.manualItems[0] as ResolvedManualItem.GroupEntry
        assertEquals(listOf("c", "d", "b"), updatedGroup.members.map { it.id }); layout = layout.renameGroup(gid!!, "Core").toggleGroupCollapsed(gid); assertTrue(layout.groups.first().collapsed); val search = layout.resolve(bots, emptyMap(), BotSortMode.MANUAL, "d"); assertTrue(search.isSearching); assertEquals(listOf("d"), search.searchResults.map { it.id }); layout = layout.dissolveGroup(gid); assertTrue(layout.groups.isEmpty()); val afterDissolve = layout.resolve(bots, emptyMap(), BotSortMode.MANUAL, ""); assertEquals(listOf("c", "d", "b"), afterDissolve.manualItems.map { (it as ResolvedManualItem.BotEntry).item.id })
    }
    @Test fun groupReorderRelativeToEntries() { val bots = listOf(bot("a"), bot("b"), bot("c")); val ids = bots.map { it.id }; val (s1, g1) = BotListLayoutState().createGroup("G1", "a", ids); val (s2, g2) = s1.createGroup("G2", "b", ids); val reordered = s2.reorderManualGroup(g2!!, BotManualEntry.group(g1!!), ids); val resolved = reordered.resolve(bots, emptyMap(), BotSortMode.MANUAL, ""); assertEquals(listOf("group:$g2", "group:$g1", "bot:c"), resolved.manualItems.map { it.key }) }
    @Test fun orderedBotsMatchesMainListOrderForForwardTargets() {
        val bots = listOf(bot("a", "Alpha"), bot("b", "Beta"), bot("c", "Gamma"), bot("d", "Delta"))
        val ts = mapOf(
            "a" to "2026-01-01T00:00:01Z",
            "b" to "2026-01-01T00:00:04Z",
            "c" to "2026-01-01T00:00:02Z",
            "d" to "2026-01-01T00:00:03Z",
        )
        val layout = BotListLayoutState(pinnedIds = listOf("c", "a"))
        assertEquals(listOf("c", "a", "b", "d"), layout.orderedBots(bots, ts, BotSortMode.RECENT).map { it.id })
        assertEquals(
            listOf("c", "b", "d"),
            layout.orderedBots(bots, ts, BotSortMode.RECENT).filter { it.id != "a" }.map { it.id },
        )
        val updatedTs = ts + ("d" to "2026-01-01T00:00:10Z")
        assertEquals(listOf("c", "a", "d", "b"), layout.orderedBots(bots, updatedTs, BotSortMode.RECENT).map { it.id })
        val (grouped, gid) = BotListLayoutState(pinnedIds = listOf("d")).createGroup("Core", "b", bots.map { it.id })
        val withTwo = grouped.moveBotToGroup("c", gid, bots.map { it.id })
        assertEquals(listOf("d", "a", "b", "c"), withTwo.orderedBots(bots, ts, BotSortMode.MANUAL).map { it.id })
    }
}
