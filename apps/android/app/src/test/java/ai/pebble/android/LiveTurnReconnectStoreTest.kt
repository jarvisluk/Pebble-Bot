package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.handleEvent
import ai.pebble.android.data.hasTerminalAssistantReplyForTurn
import ai.pebble.android.data.reconcileLiveTurnWithDurableMessages
import android.content.Context
import androidx.test.core.app.ApplicationProvider
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class LiveTurnReconnectStoreTest {

    private fun jsonObj(raw: String): JsonObject = HubJson.parseToJsonElement(raw).jsonObject

    private fun newStore(bot: BotStatus): PebbleStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        return PebbleStore(ctx).apply {
            updateLangPref("en")
            inForeground = true
            setActiveChat(bot.id)
            bots = listOf(bot)
            if (bot.isBusy) {
                activeBusyBots.add(bot.id)
                cloneActivity.setMainBusy(bot.id, true)
            }
            bot.liveTurn?.let { liveTurns[bot.id] = it }
        }
    }

    @Test
    fun reconcileLiveTurnWithDurableMessagesClearsLiveTurnAndConvergesStaleBusyEvenWhenBotIsBusyTrue() {
        val live = LiveTurn(
            turnId = "s1:3:1000",
            sessionId = "s1",
            turn = 3,
            startedAt = 1000L,
            afterMessageId = "u3",
            text = "Streaming answer",
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = "Streaming answer",
        )
        val store = newStore(BotStatus(id = "alpha", name = "Alpha", busy = true, liveTurn = live))
        store.tools["alpha"] = "read_file"

        val durableMessages = listOf(
            ChatMessage(id = "u3", botId = "alpha", sessionId = "s1", turn = 3, role = "user", text = "hi"),
            ChatMessage(
                id = "a3",
                botId = "alpha",
                sessionId = "s1",
                turn = 3,
                role = "assistant",
                text = "Final durable answer",
                durationMs = 1400.0,
            ),
        )
        store.msgs["alpha"] = durableMessages

        // Even though bot.isBusy is still true, durable reply reconciliation must clear liveTurn AND converge busy=false.
        val converged = store.reconcileLiveTurnWithDurableMessages("alpha", durableMessages)
        assertTrue(converged)
        assertNull(store.liveTurns["alpha"])
        assertNull(store.tools["alpha"])
        assertFalse(store.bots.first { it.id == "alpha" }.isBusy)
        assertNull(store.bots.first { it.id == "alpha" }.liveTurn)
        assertFalse("alpha" in store.activeBusyBots)
        assertFalse(store.cloneActivity.isMainBusy("alpha"))
    }

    @Test
    fun terminalAssistantEventClearsLiveTurnAndConvergesBusyAndBlocksSubsequentResurrectionEvents() {
        val live = LiveTurn(
            turnId = "s1:7:1000",
            sessionId = "s1",
            turn = 7,
            startedAt = 1000L,
            afterMessageId = "u7",
            text = "Halfway",
            textOffset = 7,
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = "Halfway",
            interimOffset = 7,
        )
        val store = newStore(BotStatus(id = "alpha", name = "Alpha", busy = true, liveTurn = live))
        store.msgs["alpha"] = listOf(
            ChatMessage(id = "u7", botId = "alpha", sessionId = "s1", turn = 7, role = "user", text = "run"),
        )
        store.tools["alpha"] = "bash"

        // 1. Mid-turn progress assistant message (no duration/cost/tokens/tools) does NOT clear liveTurn or busy.
        store.handleEvent(
            type = "message",
            p = jsonObj("""{"id":"a7_mid","botId":"alpha","sessionId":"s1","turn":7,"role":"assistant","text":"Still checking..."}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertNotNull(store.liveTurns["alpha"])
        assertTrue(store.bots.first { it.id == "alpha" }.isBusy)

        // 2. Terminal assistant message arrives -> clears liveTurn AND converges stale busy=false.
        store.handleEvent(
            type = "message",
            p = jsonObj("""{"id":"a7_final","botId":"alpha","sessionId":"s1","turn":7,"role":"assistant","text":"All done.","durationMs":1500}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertNull(store.liveTurns["alpha"])
        assertNull(store.tools["alpha"])
        assertFalse(store.bots.first { it.id == "alpha" }.isBusy)
        assertFalse("alpha" in store.activeBusyBots)
        assertFalse(store.cloneActivity.isMainBusy("alpha"))

        // 3. Stale replayed turn_chunk / tool_use / turn_plan / bot_status(busy=true) for turn 7 are ALL ignored.
        store.handleEvent(
            type = "turn_chunk",
            p = jsonObj("""{"botId":"alpha","turnId":"s1:7:1000","sessionId":"s1","turn":7,"afterMessageId":"u7","segmentSeq":1,"interimKind":"prose","chunk":"zombie","textOffset":7,"interimOffset":7}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertNull(store.liveTurns["alpha"])

        store.handleEvent(
            type = "tool_use",
            p = jsonObj("""{"botId":"alpha","turnId":"s1:7:1000","sessionId":"s1","turn":7,"afterMessageId":"u7","seq":2,"tool":"bash","toolCount":2}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertNull(store.liveTurns["alpha"])
        assertNull(store.tools["alpha"])
        assertFalse("alpha" in store.activeBusyBots)
        assertFalse(store.cloneActivity.isMainBusy("alpha"))

        store.handleEvent(
            type = "turn_plan",
            p = jsonObj("""{"botId":"alpha","turnId":"s1:7:1000","sessionId":"s1","turn":7,"afterMessageId":"u7","plan":{"done":1,"total":2,"current":"stale"}}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertNull(store.liveTurns["alpha"])

        store.handleEvent(
            type = "bot_status",
            p = jsonObj("""{"id":"alpha","name":"Alpha","busy":true,"liveTurn":{"turnId":"s1:7:1000","sessionId":"s1","turn":7,"startedAt":1000,"afterMessageId":"u7","text":"zombie"}}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertFalse(store.bots.first { it.id == "alpha" }.isBusy)
        assertNull(store.liveTurns["alpha"])

        // 4. Genuine new turn 8 bot_status(busy=true) and turn_chunk ARE accepted normally.
        store.handleEvent(
            type = "bot_status",
            p = jsonObj("""{"id":"alpha","name":"Alpha","busy":true,"liveTurn":{"turnId":"s1:8:2000","sessionId":"s1","turn":8,"startedAt":2000,"text":"Start ","textOffset":6,"segmentSeq":1,"interimKind":"prose","interimText":"Start ","interimOffset":6}}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertTrue(store.bots.first { it.id == "alpha" }.isBusy)
        assertEquals("s1:8:2000", store.liveTurns["alpha"]?.turnId)

        // Overlapping replay chunk on turn 8 with Chinese + emoji appends only uncovered suffix.
        store.handleEvent(
            type = "turn_chunk",
            p = jsonObj("""{"botId":"alpha","turnId":"s1:8:2000","sessionId":"s1","turn":8,"segmentSeq":1,"interimKind":"prose","chunk":"rt 中文🎉","textOffset":3,"interimOffset":3}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertEquals("Start 中文🎉", store.liveTurns["alpha"]?.text)
        assertEquals("Start 中文🎉", store.liveTurns["alpha"]?.interimText)
    }

    @Test
    fun crossTurnIsolationClearsStaleProseAcrossHandoffToolUseAndSteer() {
        val store = newStore(BotStatus(id = "alpha", name = "Alpha", busy = true))
        store.msgs["alpha"] = listOf(
            ChatMessage(id = "u1", botId = "alpha", sessionId = "s1", turn = 1, role = "user", text = "status?")
        )
        val turn1 = LiveTurn(
            turnId = "s1:1:1000",
            sessionId = "s1",
            turn = 1,
            startedAt = 1000L,
            afterMessageId = "u1",
            text = "Dispatching background check now.",
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = "Dispatching background check now.",
        )
        store.liveTurns["alpha"] = turn1

        // 1. bot_status(busy=false) ahead of durable reply -> enters handoff grace.
        store.handleEvent(
            type = "bot_status",
            p = jsonObj("""{"id":"alpha","name":"Alpha","busy":false}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertTrue(store.liveTurns.containsKey("alpha"))
        assertTrue(store.liveTurnHandoffJobs["alpha"]?.isActive == true)

        // 2. Next turn begins with bot_status(busy=true, liveTurn=null) -> must clear held Turn 1 immediately.
        store.handleEvent(
            type = "bot_status",
            p = jsonObj("""{"id":"alpha","name":"Alpha","busy":true}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertNull(store.liveTurns["alpha"])

        // 3. Re-enter handoff grace, then Turn 2 begins with minimal tool_use (empty turnId).
        store.liveTurns["alpha"] = turn1
        store.handleEvent(
            type = "bot_status",
            p = jsonObj("""{"id":"alpha","name":"Alpha","busy":false}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        store.handleEvent(
            type = "tool_use",
            p = jsonObj("""{"botId":"alpha","tool":"task_spawn","seq":1,"startedAt":9000}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertEquals("task_spawn", store.liveTurns["alpha"]?.lastTool)
        assertEquals("", store.liveTurns["alpha"]?.text.orEmpty())
        assertTrue(store.liveTurns["alpha"]?.interimText.isNullOrEmpty())
        assertEquals(9000L, store.liveTurns["alpha"]?.startedAt)

        // 4. turn_steered moving anchor u1 -> u2 even with matching turnId resets prose & timer.
        store.liveTurns["alpha"] = turn1
        store.handleEvent(
            type = "turn_steered",
            p = jsonObj("""{"botId":"alpha","messageId":"u2","sessionId":"s1","turn":1,"turnId":"s1:1:1000","afterMessageId":"u2","startedAt":15000}"""),
            url = "http://localhost:3789",
            tok = "tok",
            seq = store.connSeq,
        )
        assertEquals("u2", store.liveTurns["alpha"]?.afterMessageId)
        assertTrue(store.liveTurns["alpha"]?.text.isNullOrEmpty())
        assertTrue(store.liveTurns["alpha"]?.interimText.isNullOrEmpty())
        assertEquals(15000L, store.liveTurns["alpha"]?.startedAt)

        // 5. Post-steer :s1 event must NOT be dropped by pre-steer checkpoint assistant message before u2 lands.
        val ckpt = ChatMessage(
            id = "a1_ckpt",
            botId = "alpha",
            sessionId = "s1",
            turn = 1,
            role = "assistant",
            text = "Pre-steer reply",
            durationMs = 800.0,
        )
        assertFalse(
            hasTerminalAssistantReplyForTurn(
                messages = listOf(store.msgs["alpha"]!![0], ckpt),
                sessionId = "s1",
                turn = 1,
                afterMessageId = "u2_not_yet_landed",
                turnId = "s1:1:2000:s1",
            )
        )
    }
}
