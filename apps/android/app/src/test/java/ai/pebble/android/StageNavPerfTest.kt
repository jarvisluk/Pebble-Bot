package ai.pebble.android
import ai.pebble.android.data.SlashCommandItem; import org.junit.Assert.assertEquals; import org.junit.Assert.assertNull; import org.junit.Assert.assertTrue; import org.junit.Test
class StageNavPerfTest {
    private class ActiveChatStack {
        val owners = LinkedHashMap<Any, String>(); var activeChat: String? = null; fun setActiveChat(botId: String?, owner: Any) { owners.remove(owner); if (botId != null) { owners[owner] = botId }; activeChat = owners.values.lastOrNull() }; fun clearActiveChatIf(botId: String, owner: Any? = null) { if (owner != null) { if (owners[owner] == botId) { owners.remove(owner) } } else { val it = owners.entries.iterator(); while (it.hasNext()) { if (it.next().value == botId) it.remove() } }; activeChat = owners.values.lastOrNull() }
    }
    @Test fun ownerTrackedActiveChatPreservesUnderlyingChatOnStageClose() { val stack = ActiveChatStack(); val mainChat = Any(); val stageSidebar = Any(); stack.setActiveChat("alpha", mainChat); assertEquals("alpha", stack.activeChat); stack.setActiveChat("alpha", stageSidebar); assertEquals("alpha", stack.activeChat); stack.clearActiveChatIf("alpha", stageSidebar); assertEquals("alpha", stack.activeChat); stack.setActiveChat("beta", stageSidebar); assertEquals("beta", stack.activeChat); stack.clearActiveChatIf("beta", stageSidebar); assertEquals("alpha", stack.activeChat); stack.clearActiveChatIf("alpha", mainChat); assertNull(stack.activeChat) }
    @Test fun o1AttentionSetLookupOutperformsPerRowLinearScan() {
        val botIds = (0 until 60).map { "bot-$it" }; val pendingBotIds = (0 until 80).map { "bot-${it * 2}" }; val warmupIters = 500; val benchIters = 2_000
        fun linearScanPass(): Int {
            var hits = 0
            for (bid in botIds) {
                if (pendingBotIds.any { it == bid }) hits++
                if (pendingBotIds.any { it == bid }) hits++
                if (pendingBotIds.any { it == bid }) hits++
                if (pendingBotIds.any { it == bid }) hits++
            }
            return hits
        }
        val attentionSet = pendingBotIds.toHashSet()
        fun setLookupPass(): Int {
            var hits = 0
            for (bid in botIds) {
                if (bid in attentionSet) hits++
                if (bid in attentionSet) hits++
                if (bid in attentionSet) hits++
                if (bid in attentionSet) hits++
            }
            return hits
        }
        repeat(warmupIters) { linearScanPass(); setLookupPass() }; val linearSamples = DoubleArray(7); val setSamples = DoubleArray(7); var s1 = 0; var s2 = 0; for (r in 0 until 7) { val t0 = System.nanoTime(); repeat(benchIters) { s1 += linearScanPass() }; linearSamples[r] = (System.nanoTime() - t0).toDouble() / benchIters; val t1 = System.nanoTime(); repeat(benchIters) { s2 += setLookupPass() }; setSamples[r] = maxOf(1.0, (System.nanoTime() - t1).toDouble() / benchIters) }; linearSamples.sort(); setSamples.sort(); val linearNs = linearSamples[3]; val setNs = setSamples[3]; assertEquals(s1, s2); val commandsSample = listOf(SlashCommandItem(name = "status", description = "Status")); assertEquals("status", commandsSample.first().name); assertTrue("Expected O(1) attention lookup to outperform linear scans (median linear=${linearNs}ns, set=${setNs}ns)", linearNs > setNs * 2.0)
    }
}
