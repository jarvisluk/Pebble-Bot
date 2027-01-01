package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.SseCursorTracker
import ai.pebble.android.data.SseObserveAction
import ai.pebble.android.data.mergeChunkWithUtf16Offset
import ai.pebble.android.data.reconcileBotsAgainstTerminalReplies
import java.io.File
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class LiveTurnGoldenTest {
    private fun loadGoldenJson(): String {
        val candidates = listOf(
            File("../../testdata/live_turn/golden_traces.json"),
            File("../../../testdata/live_turn/golden_traces.json"),
            File("testdata/live_turn/golden_traces.json"),
        )
        val file = candidates.firstOrNull { it.isFile }
            ?: error("golden_traces.json not found from cwd=${File(".").absolutePath}")
        return file.readText()
    }

    @Test
    fun goldenTracesCursorReconnectAndUtf16AndAntiResurrection() {
        val root = HubJson.parseToJsonElement(loadGoldenJson()).jsonObject
        assertEquals(1, root["schemaVersion"]!!.jsonPrimitive.int)

        // 1. Cursor reconnect cases
        for (el in root["cursorReconnectCases"]!!.jsonArray) {
            val tc = el.jsonObject
            val tracker = SseCursorTracker()
            tracker.seedFromBootstrap(
                eventCursor = tc["bootstrapCursor"]!!.jsonPrimitive.content,
                eventSeq = tc["bootstrapSeq"]!!.jsonPrimitive.long,
            )
            for (evEl in tc["events"]!!.jsonArray) {
                val ev = evEl.jsonObject
                val action = tracker.observeEvent(
                    ev["type"]!!.jsonPrimitive.content,
                    ev["id"]!!.jsonPrimitive.content,
                    ev["seq"]!!.jsonPrimitive.long,
                )
                val want = when (ev["wantAction"]!!.jsonPrimitive.content) {
                    "drop_stale" -> SseObserveAction.DROP_STALE
                    "deliver" -> SseObserveAction.DELIVER
                    "deliver_and_resync" -> SseObserveAction.DELIVER_AND_RESYNC
                    else -> error("unknown wantAction")
                }
                assertEquals(want, action)
            }
            assertEquals(tc["wantFinalEpoch"]!!.jsonPrimitive.content, tracker.lastEpoch)
            assertEquals(tc["wantFinalSeq"]!!.jsonPrimitive.long, tracker.lastSeq)
        }

        // 2. UTF-16 chunk offset merge cases
        for (el in root["utf16ChunkMergeCases"]!!.jsonArray) {
            val tc = el.jsonObject
            if (tc.containsKey("incoming")) {
                val (text, off) = mergeChunkWithUtf16Offset(
                    tc["existing"]!!.jsonPrimitive.content,
                    tc["existingOffset"]!!.jsonPrimitive.int,
                    tc["incoming"]!!.jsonPrimitive.content,
                    tc["incomingOffset"]!!.jsonPrimitive.int,
                )
                assertEquals(tc["wantText"]!!.jsonPrimitive.content, text)
                assertEquals(tc["wantOffset"]!!.jsonPrimitive.int, off)
                continue
            }
            var text = ""
            var textOff: Int? = 0
            var interim = ""
            var interimOff: Int? = 0
            var lastSeg = 0
            for (chEl in tc["chunks"]!!.jsonArray) {
                val ch = chEl.jsonObject
                val chunkStr = ch["chunk"]!!.jsonPrimitive.content
                val seg = ch["segmentSeq"]!!.jsonPrimitive.int
                val tOff = ch["textOffset"]!!.jsonPrimitive.int
                val iOff = ch["interimOffset"]!!.jsonPrimitive.int
                val mText = mergeChunkWithUtf16Offset(text, textOff, chunkStr, tOff)
                text = mText.first
                textOff = mText.second
                if (seg != lastSeg) {
                    lastSeg = seg
                    val it = ch["interimText"]?.jsonPrimitive?.content.orEmpty()
                    if (it.isNotEmpty()) {
                        interim = it
                        interimOff = it.length
                    } else {
                        val mInt = mergeChunkWithUtf16Offset("", 0, chunkStr, iOff)
                        interim = mInt.first
                        interimOff = mInt.second
                    }
                } else {
                    val mInt = mergeChunkWithUtf16Offset(interim, interimOff, chunkStr, iOff)
                    interim = mInt.first
                    interimOff = mInt.second
                }
            }
            assertEquals(tc["wantText"]!!.jsonPrimitive.content, text)
            assertEquals(tc["wantTextUtf16Len"]!!.jsonPrimitive.int, text.length)
            assertEquals(tc["wantInterimText"]!!.jsonPrimitive.content, interim)
            assertEquals(tc["wantInterimUtf16Len"]!!.jsonPrimitive.int, interim.length)
        }

        // 3. Stale remote status anti-resurrection cases
        for (el in root["staleStatusAntiResurrectionCases"]!!.jsonArray) {
            val tc = el.jsonObject
            val botId = tc["botId"]!!.jsonPrimitive.content
            val incoming = tc["incomingStaleStatus"]!!.jsonObject
            val staleBot = BotStatus(
                id = botId,
                name = botId,
                busy = incoming["busy"]!!.jsonPrimitive.content.toBoolean(),
                liveTurn = LiveTurn(
                    turnId = incoming["turnId"]!!.jsonPrimitive.content,
                    sessionId = "ses_1",
                    turn = 1,
                ),
            )
            val settledMsg = ChatMessage(
                id = tc["settledAssistantMsgId"]!!.jsonPrimitive.content,
                botId = botId,
                role = "assistant",
                sessionId = "ses_1",
                turn = 1,
                text = tc["settledAssistantText"]!!.jsonPrimitive.content,
                createdAt = "2027-01-01T00:00:02Z",
                durationMs = 950.0,
            )
            val reconciled = reconcileBotsAgainstTerminalReplies(
                listOf(staleBot),
                mapOf(botId to listOf(settledMsg)),
            )
            assertEquals(tc["wantBusy"]!!.jsonPrimitive.content.toBoolean(), reconciled[0].busy)
            if (tc["wantLiveTurnCleared"]!!.jsonPrimitive.content.toBoolean()) {
                assertNull(reconciled[0].liveTurn)
            }
        }
        assertTrue(true)
    }
}
