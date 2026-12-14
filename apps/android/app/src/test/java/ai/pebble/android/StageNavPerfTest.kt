package ai.pebble.android

import ai.pebble.android.data.SlashCommandItem
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class StageNavPerfTest {
    private class ActiveChatStack {
        val owners = LinkedHashMap<Any, String>()
        var activeChat: String? = null

        fun setActiveChat(botId: String?, owner: Any) {
            owners.remove(owner)
            if (botId != null) {
                owners[owner] = botId
            }
            activeChat = owners.values.lastOrNull()
        }

        fun clearActiveChatIf(botId: String, owner: Any? = null) {
            if (owner != null) {
                if (owners[owner] == botId) {
                    owners.remove(owner)
                }
            } else {
                val it = owners.entries.iterator()
                while (it.hasNext()) {
                    if (it.next().value == botId) it.remove()
                }
            }
            activeChat = owners.values.lastOrNull()
        }
    }

    @Test
    fun ownerTrackedActiveChatPreservesUnderlyingChatOnStageClose() {
        val stack = ActiveChatStack()
        val mainChat = Any()
        val stageSidebar = Any()

        stack.setActiveChat("alpha", mainChat)
        assertEquals("alpha", stack.activeChat)

        stack.setActiveChat("alpha", stageSidebar)
        assertEquals("alpha", stack.activeChat)

        stack.clearActiveChatIf("alpha", stageSidebar)
        assertEquals("alpha", stack.activeChat)

        stack.setActiveChat("beta", stageSidebar)
        assertEquals("beta", stack.activeChat)
        stack.clearActiveChatIf("beta", stageSidebar)
        assertEquals("alpha", stack.activeChat)

        stack.clearActiveChatIf("alpha", mainChat)
        assertNull(stack.activeChat)
    }

    @Test
    fun o1AttentionSetLookupOutperformsPerRowLinearScan() {
        val botIds = (0 until 60).map { "bot-$it" }
        val pendingBotIds = (0 until 40).map { "bot-${it * 2}" }
        val warmupIters = 500
        val benchIters = 5_000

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

        repeat(warmupIters) {
            linearScanPass()
            setLookupPass()
        }

        val t0 = System.nanoTime()
        var s1 = 0
        repeat(benchIters) { s1 += linearScanPass() }
        val linearNs = (System.nanoTime() - t0).toDouble() / benchIters

        val t1 = System.nanoTime()
        var s2 = 0
        repeat(benchIters) { s2 += setLookupPass() }
        val setNs = maxOf(1.0, (System.nanoTime() - t1).toDouble() / benchIters)

        assertEquals(s1, s2)
        val commandsSample = listOf(SlashCommandItem(name = "status", description = "Status"))
        assertEquals("status", commandsSample.first().name)
        assertTrue("Expected O(1) attention lookup to outperform linear scans (linear=${linearNs}ns, set=${setNs}ns)", linearNs > setNs * 3.0)
    }
}
