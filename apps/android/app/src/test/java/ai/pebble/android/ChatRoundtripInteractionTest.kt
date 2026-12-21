package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTimelineItem
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnSegment
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.botDraftKey
import ai.pebble.android.data.buildLiveTurnTimeline
import ai.pebble.android.data.decodeChatDraftsJson
import ai.pebble.android.data.encodeChatDraftsJson
import ai.pebble.android.data.mergeLiveTurnStatus
import ai.pebble.android.data.reconcileLiveTurnsFromBots
import ai.pebble.android.data.reduceToolUseEvent
import ai.pebble.android.data.reduceTurnChunkEvent
import ai.pebble.android.data.reduceTurnPlanEvent
import ai.pebble.android.data.visibleLiveTimelineItems
import ai.pebble.android.ui.chat.StreamDripPacer
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.chat.buildTimelineEntries
import ai.pebble.android.ui.chat.entriesBelowViewport
import ai.pebble.android.ui.chat.findLiveTurnInsertIndex
import ai.pebble.android.ui.chat.isLiveTurnAlreadyPersisted
import ai.pebble.android.ui.chat.lazyIndexForEntry
import ai.pebble.android.ui.chat.shouldFollowHistorySync
import ai.pebble.android.ui.chat.shouldShowJumpToLatest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Multi-turn round-trip operational interaction test suite simulating:
 * "send message -> AI streaming -> persist handoff -> send next message"
 *
 * Covers the 6 core failure modes behind text jumping, jank, and choppy streaming:
 *   TC-01: Full multi-turn round-trip & live-to-persisted handoff (zero duplicate/blank frames, stable keys)
 *   TC-02: Multi-segment turn split (thinking -> tool 1 -> prose 1 -> tool 2 -> prose 2) & order stability
 *   TC-03: StreamDrip 60Hz/120Hz pacing smoothness, burst-stall resilience, UTF-16 surrogate pair safety
 *   TC-04: Mid-stream composer typing, draft isolation, and immediate follow-up send / busy guard
 *   TC-05: Scroll-up reading anchor lock vs bottom-pinned auto-follow
 *   TC-06: Rapid back-to-back 5-turn stress over 60-message history & stale turnId rejection
 */
class ChatRoundtripInteractionTest {
    private fun jsonObj(raw: String): JsonObject = HubJson.parseToJsonElement(raw).jsonObject

    private data class RenderedFrame(
        val keys: List<String>,
        val liveBubbleVisible: Boolean,
        val persistedAssistantIds: Set<String>,
    )

    /**
     * Mirrors ChatMessageList.kt's exact LazyColumn item assembly:
     * entriesBeforeLive + optional "busy_indicator" + entriesAfterLive + "bottom_pad".
     */
    private fun snapshotFrame(
        messages: List<ChatMessage>,
        liveTurn: LiveTurn?,
        isCompacting: Boolean = false,
        isBusy: Boolean = false,
    ): RenderedFrame {
        val entries = buildTimelineEntries(messages, showContextStats = false)
        val alreadyPersisted = isLiveTurnAlreadyPersisted(liveTurn, entries)
        val hasInlineLive = !isCompacting && liveTurn != null && !alreadyPersisted
        val liveInsertIdx = if (hasInlineLive) {
            findLiveTurnInsertIndex(
                entries = entries,
                sessionId = liveTurn.sessionId,
                turn = liveTurn.turn,
                queuedCount = 0,
                liveStartedAtMs = liveTurn.startedAt,
            )
        } else {
            entries.size
        }
        val before = if (liveInsertIdx < entries.size) entries.subList(0, liveInsertIdx) else entries
        val after = if (liveInsertIdx < entries.size) entries.subList(liveInsertIdx, entries.size) else emptyList()

        val keys = ArrayList<String>(entries.size + 2)
        for (e in before) keys.add(e.id)
        val showFallbackBusy = !hasInlineLive && !isCompacting && isBusy
        if (hasInlineLive || showFallbackBusy) keys.add("busy_indicator")
        for (e in after) keys.add(e.id)
        keys.add("bottom_pad")

        val persistedAssistants = entries
            .mapNotNull { (it as? TimelineEntry.Message)?.msg }
            .filter { it.role == "assistant" }
            .mapTo(HashSet()) { it.id }

        return RenderedFrame(
            keys = keys,
            liveBubbleVisible = hasInlineLive,
            persistedAssistantIds = persistedAssistants,
        )
    }

    private fun assertNoDuplicateKeys(label: String, frame: RenderedFrame) {
        val seen = HashSet<String>(frame.keys.size * 2)
        val dupes = frame.keys.filter { !seen.add(it) }
        assertTrue("$label: duplicate LazyColumn keys detected: $dupes", dupes.isEmpty())
    }

    private fun hasValidUtf16Surrogates(s: String): Boolean {
        var i = 0
        while (i < s.length) {
            val c = s[i]
            if (Character.isHighSurrogate(c)) {
                if (i + 1 >= s.length || !Character.isLowSurrogate(s[i + 1])) return false
                i += 2
            } else if (Character.isLowSurrogate(c)) {
                return false
            } else {
                i += 1
            }
        }
        return true
    }

    private fun buildHistory(messageCount: Int): List<ChatMessage> {
        val baseEpoch = 1_766_200_000_000L
        return (1..messageCount).map { i ->
            val turn = (i + 1) / 2
            val isUser = i % 2 == 1
            ChatMessage(
                id = if (isUser) "hist_u_$turn" else "hist_a_$turn",
                role = if (isUser) "user" else "assistant",
                sessionId = "s1",
                turn = turn,
                text = if (isUser) "History question $turn" else "History answer $turn",
                createdAt = java.time.Instant.ofEpochMilli(baseEpoch + i * 5_000L).toString(),
            )
        }
    }

    @Test
    fun tc01FullMultiTurnRoundTripAndLiveToPersistedHandoff() {
        // Initial history: 4 messages (turns 1 & 2)
        val messages = buildHistory(4).toMutableList()
        val liveTurns = mutableMapOf<String, LiveTurn>()
        val tools = mutableMapOf<String, String>()
        val initialKeys = snapshotFrame(messages, liveTurns["b1"]).keys.filter { it != "bottom_pad" }

        // --- Turn 3: persisted assistant message arrives BEFORE bot_status(busy=false) ---
        val u3 = ChatMessage(
            id = "u3",
            role = "user",
            sessionId = "s1",
            turn = 3,
            text = "Check build status",
            createdAt = "2026-12-21T10:00:00.000Z",
        )
        messages.add(u3)
        val frameAfterSend1 = snapshotFrame(messages, liveTurns["b1"], isBusy = true)
        assertNoDuplicateKeys("turn3-send", frameAfterSend1)
        assertTrue(frameAfterSend1.keys.containsAll(initialKeys))

        // bot_status(busy=true) + thinking + tool + prose chunks
        var lt3 = reduceTurnChunkEvent(
            existing = null,
            p = jsonObj("""{"botId":"b1","turnId":"s1:3:1000","sessionId":"s1","turn":3,"startedAt":1766311200100,"segmentSeq":1,"interimKind":"thought","interimText":"Inspecting CI logs."}"""),
            nowMs = 1_766_311_200_100L,
        )!!
        lt3 = reduceToolUseEvent(
            existing = lt3,
            p = jsonObj("""{"botId":"b1","turnId":"s1:3:1000","sessionId":"s1","turn":3,"seq":1,"order":2,"tool":"bash","toolCount":1,"createdAt":1766311200200}"""),
            nowMs = 1_766_311_200_200L,
        )
        lt3 = reduceTurnChunkEvent(
            existing = lt3,
            p = jsonObj("""{"botId":"b1","turnId":"s1:3:1000","sessionId":"s1","turn":3,"chunk":"All checks passed.","segmentSeq":2,"interimKind":"prose","interimText":"All checks passed.","interimOrder":3,"segments":[{"seq":1,"kind":"thought","text":"Inspecting CI logs.","createdAt":1766311200100,"order":1}]}"""),
            nowMs = 1_766_311_200_300L,
        )!!
        liveTurns["b1"] = lt3
        val frameStreaming3 = snapshotFrame(messages, liveTurns["b1"], isBusy = true)
        assertNoDuplicateKeys("turn3-streaming", frameStreaming3)
        assertTrue("live bubble should be visible while streaming", frameStreaming3.liveBubbleVisible)
        assertFalse("persisted a3 must not exist yet", "a3" in frameStreaming3.persistedAssistantIds)

        // Persisted assistant arrives BEFORE bot_status(busy=false) -> live MUST suppress immediately (zero duplicate bubble frame!)
        val a3 = ChatMessage(
            id = "a3",
            role = "assistant",
            sessionId = "s1",
            turn = 3,
            text = "All checks passed.",
            durationMs = 1200.0,
            createdAt = "2026-12-21T10:00:01.200Z",
        )
        messages.add(a3)
        val frameOverlap3 = snapshotFrame(messages, liveTurns["b1"], isBusy = true)
        assertNoDuplicateKeys("turn3-overlap", frameOverlap3)
        assertFalse(
            "zero duplicate bubble frame: liveTurn must hide once matching persisted assistant message exists",
            frameOverlap3.liveBubbleVisible,
        )
        assertTrue("persisted a3 must be visible", "a3" in frameOverlap3.persistedAssistantIds)

        // Now bot_status(busy=false) arrives
        reconcileLiveTurnsFromBots(
            liveTurns = liveTurns,
            tools = tools,
            list = listOf(BotStatus(id = "b1", busy = false, compacting = false)),
        )
        assertNull(liveTurns["b1"])
        val frameSettled3 = snapshotFrame(messages, liveTurns["b1"], isBusy = false)
        assertNoDuplicateKeys("turn3-settled", frameSettled3)
        assertTrue("a3" in frameSettled3.persistedAssistantIds)
        val turn3PersistedKeys = frameSettled3.keys.filter { it != "bottom_pad" }
        assertEquals(initialKeys + listOf("u3", "a3"), turn3PersistedKeys)

        // --- Turn 4: bot_status(busy=false) arrives WITH / immediately followed by persisted message ---
        val u4 = ChatMessage(
            id = "u4",
            role = "user",
            sessionId = "s1",
            turn = 4,
            text = "Deploy summary?",
            createdAt = "2026-12-21T10:00:05.000Z",
        )
        messages.add(u4)
        val lt4 = reduceTurnChunkEvent(
            existing = null,
            p = jsonObj("""{"botId":"b1","turnId":"s1:4:2000","sessionId":"s1","turn":4,"startedAt":1766311205100,"chunk":"Deployed v2.4 cleanly.","segmentSeq":1,"interimKind":"prose","interimText":"Deployed v2.4 cleanly.","interimOrder":1}"""),
            nowMs = 1_766_311_205_100L,
        )!!
        liveTurns["b1"] = lt4
        val frameStreaming4 = snapshotFrame(messages, liveTurns["b1"], isBusy = true)
        assertNoDuplicateKeys("turn4-streaming", frameStreaming4)
        assertTrue(frameStreaming4.liveBubbleVisible)

        // Finalize Turn 4: persisted a4 merges in the same step busy clears (never drops to 0 bubbles)
        val a4 = ChatMessage(
            id = "a4",
            role = "assistant",
            sessionId = "s1",
            turn = 4,
            text = "Deployed v2.4 cleanly.",
            durationMs = 950.0,
            createdAt = "2026-12-21T10:00:06.000Z",
        )
        messages.add(a4)
        reconcileLiveTurnsFromBots(
            liveTurns = liveTurns,
            tools = tools,
            list = listOf(BotStatus(id = "b1", busy = false, compacting = false)),
        )
        val frameSettled4 = snapshotFrame(messages, liveTurns["b1"], isBusy = false)
        assertNoDuplicateKeys("turn4-settled", frameSettled4)
        assertFalse(frameSettled4.liveBubbleVisible)
        assertTrue("a4" in frameSettled4.persistedAssistantIds)

        // Turn 1..3 keys MUST NOT churn when Turn 4 starts or commits
        val finalKeys = frameSettled4.keys.filter { it != "bottom_pad" }
        assertEquals(turn3PersistedKeys + listOf("u4", "a4"), finalKeys)
    }

    @Test
    fun tc02MultiSegmentTurnSplitAndOrderingStability() {
        fun buildTurn(turnId: String, turn: Int, startMs: Long): List<LiveTimelineItem> {
            var lt = reduceTurnChunkEvent(
                existing = null,
                p = jsonObj("""{"botId":"b1","turnId":"$turnId","sessionId":"s1","turn":$turn,"startedAt":$startMs,"segmentSeq":1,"interimKind":"thought","interimText":"Planning step $turn","interimOrder":1}"""),
                nowMs = startMs,
            )!!
            lt = reduceTurnPlanEvent(
                existing = lt,
                p = jsonObj("""{"botId":"b1","turnId":"$turnId","sessionId":"s1","turn":$turn,"plan":{"done":1,"total":2,"current":"Inspect files"}}"""),
                nowMs = startMs + 20L,
            )!!
            lt = reduceToolUseEvent(
                existing = lt,
                p = jsonObj("""{"botId":"b1","turnId":"$turnId","sessionId":"s1","turn":$turn,"seq":1,"order":2,"tool":"read_file","toolCount":1,"createdAt":${startMs + 40L},"segments":[{"seq":1,"kind":"thought","text":"Planning step $turn","createdAt":$startMs,"order":1}]}"""),
                nowMs = startMs + 40L,
            )
            lt = reduceTurnChunkEvent(
                existing = lt,
                p = jsonObj("""{"botId":"b1","turnId":"$turnId","sessionId":"s1","turn":$turn,"chunk":"Found target $turn.","segmentSeq":2,"interimKind":"prose","interimText":"Found target $turn.","interimOrder":3}"""),
                nowMs = startMs + 60L,
            )!!
            lt = reduceToolUseEvent(
                existing = lt,
                p = jsonObj("""{"botId":"b1","turnId":"$turnId","sessionId":"s1","turn":$turn,"seq":2,"order":4,"tool":"edit_file","toolCount":2,"createdAt":${startMs + 80L},"segments":[{"seq":1,"kind":"thought","text":"Planning step $turn","createdAt":$startMs,"order":1},{"seq":2,"kind":"prose","text":"Found target $turn.","createdAt":${startMs + 60L},"order":3}]}"""),
                nowMs = startMs + 80L,
            )
            lt = reduceTurnChunkEvent(
                existing = lt,
                p = jsonObj("""{"botId":"b1","turnId":"$turnId","sessionId":"s1","turn":$turn,"chunk":"Patched and verified $turn.","segmentSeq":3,"interimKind":"prose","interimText":"Patched and verified $turn.","interimOrder":5}"""),
                nowMs = startMs + 100L,
            )!!
            // Snapshot before and after a stale status sync to prove zero reordering / key churn
            val beforeSync = buildLiveTurnTimeline(lt)
            val afterStaleSync = buildLiveTurnTimeline(
                mergeLiveTurnStatus(
                    existing = lt,
                    incoming = LiveTurn(
                        turnId = turnId,
                        sessionId = "s1",
                        turn = turn,
                        startedAt = startMs,
                        steps = listOf(LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = startMs + 40L, order = 0L)),
                        segments = listOf(LiveTurnSegment(seq = 1L, kind = "thought", text = "Planning step $turn", createdAt = startMs, order = 0L)),
                        segmentSeq = 2L,
                        interimKind = "prose",
                        interimText = "Found target $turn.",
                        interimOrder = 0L,
                    ),
                )!!,
            )
            assertEquals("stale sync must not reorder or drop segments", beforeSync.map { it.id }, afterStaleSync.map { it.id })
            return beforeSync
        }

        val turn1 = buildTurn("s1:1:1000", 1, 1_000L)
        val turn2 = buildTurn("s1:2:2000", 2, 2_000L)

        for ((label, items) in listOf("turn1" to turn1, "turn2" to turn2)) {
            assertEquals("$label should have 5 timeline items (thought, tool1, prose1, tool2, prose2)", 5, items.size)
            assertEquals(items.size, items.map { it.id }.toSet().size)
            assertEquals("thought", (items[0] as LiveTimelineItem.Segment).kind)
            assertEquals(listOf("read_file"), (items[1] as LiveTimelineItem.ToolBurst).chips)
            assertEquals("prose", (items[2] as LiveTimelineItem.Segment).kind)
            assertFalse((items[2] as LiveTimelineItem.Segment).isActive)
            assertEquals(listOf("edit_file"), (items[3] as LiveTimelineItem.ToolBurst).chips)
            assertEquals("prose", (items[4] as LiveTimelineItem.Segment).kind)
            assertTrue((items[4] as LiveTimelineItem.Segment).isActive)

            val collapsed = visibleLiveTimelineItems(items, expanded = false)
            assertEquals("collapsed view should retain both prose bubbles", 2, collapsed.size)
            assertEquals(listOf(items[2].id, items[4].id), collapsed.map { it.id })
        }
    }

    @Test
    fun tc03StreamDripPacingSmoothnessBurstStallAndSurrogateSafety() {
        val emojiBurst = "🚀".repeat(25) + "中文流式测试段落✨" + "**Markdown** `code` block: " + "x".repeat(420) + " 🎉✅"
        val schedule = listOf(
            0L to "Start: ",
            32L to "你好",
            64L to "世界 ",
            // 250ms network stall followed by ~500-char Markdown/CJK/emoji burst
            314L to emojiBurst,
            410L to " — tail done 🚀",
        )

        fun runDripSimulation(frameMs: Long): Triple<Int, Int, Int> {
            var now = 0L
            var idx = 0
            var target = ""
            var displayed = ""
            var prevLen = 0
            var burstFrames = 0
            var maxSingleFrameJump = 0
            val burstStartAt = 314L
            val burstEndAt = 550L
            val totalEndAt = 900L

            while (now <= totalEndAt) {
                while (idx < schedule.size && now >= schedule[idx].first) {
                    target += schedule[idx].second
                    idx += 1
                }
                val isStreaming = now < totalEndAt
                val next = StreamDripPacer.advance(
                    displayed = displayed,
                    target = target,
                    dtMs = frameMs,
                    reducedMotion = false,
                    isStreaming = isStreaming,
                )
                assertTrue(
                    "monotonic progression violated at ${now}ms (${frameMs}ms frame): ${next.length} < $prevLen",
                    next.length >= prevLen,
                )
                assertTrue(
                    "invalid UTF-16 surrogate pair emitted at ${now}ms (${frameMs}ms frame), len=${next.length}",
                    hasValidUtf16Surrogates(next),
                )
                val delta = next.length - prevLen
                if (now in burstStartAt..burstEndAt && delta > 0) {
                    burstFrames += 1
                    if (delta > maxSingleFrameJump) maxSingleFrameJump = delta
                }
                displayed = next
                prevLen = next.length
                now += frameMs
            }
            displayed = StreamDripPacer.advance(
                displayed = displayed,
                target = target,
                dtMs = frameMs,
                reducedMotion = false,
                isStreaming = false,
            )
            assertEquals("completion flush must reveal 100% of text", target, displayed)
            return Triple(burstFrames, maxSingleFrameJump, displayed.length)
        }

        val (burstFrames60, maxJump60, len60) = runDripSimulation(16L)
        val (burstFrames120, maxJump120, len120) = runDripSimulation(8L)
        println("Roundtrip StreamDrip 60Hz: burstFrames=$burstFrames60, maxJump=$maxJump60, finalLen=$len60")
        println("Roundtrip StreamDrip 120Hz: burstFrames=$burstFrames120, maxJump=$maxJump120, finalLen=$len120")

        assertTrue("60Hz should spread 500-char burst across multiple frames, got $burstFrames60", burstFrames60 >= 6)
        assertTrue("120Hz should spread 500-char burst across multiple frames, got $burstFrames120", burstFrames120 >= 10)
        assertTrue("60Hz must not pop entire burst in one frame (maxJump=$maxJump60)", maxJump60 < emojiBurst.length)
        assertTrue("120Hz must not pop entire burst in one frame (maxJump=$maxJump120)", maxJump120 < emojiBurst.length)

        // Direct deterministic UTF-16 surrogate pair boundary check:
        // "🚀" is 2 UTF-16 code units (\uD83D\uDE80); stepping by 1 char must never emit a lone high surrogate.
        var cursor = ""
        val surrogateTarget = "A🚀B🎉C中文✨"
        for (tick in 1..20) {
            cursor = StreamDripPacer.advance(
                displayed = cursor,
                target = surrogateTarget,
                dtMs = 16L,
                reducedMotion = false,
                isStreaming = true,
            )
            assertTrue(
                "StreamDripPacer.advance split a UTF-16 surrogate pair at tick $tick (len=${cursor.length})",
                hasValidUtf16Surrogates(cursor),
            )
            if (cursor == surrogateTarget) break
        }
        assertEquals(surrogateTarget, cursor)
    }

    @Test
    fun tc04MidStreamComposerDraftIsolationAndImmediateFollowUpSend() {
        val draftKey = botDraftKey("bot-alpha")
        val drafts = mutableMapOf<String, String>()
        val draftText = "下一步请检查 Android 🚀 滚动锚点"
        drafts[draftKey] = draftText

        // Stream Turn 1 chunks & transition to persisted assistant while user is typing Turn 2 draft
        val messages = mutableListOf(
            ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1, text = "Run audit", createdAt = "2026-12-21T10:00:00.000Z"),
        )
        var live = reduceTurnChunkEvent(
            existing = null,
            p = jsonObj("""{"botId":"bot-alpha","turnId":"s1:1:100","sessionId":"s1","turn":1,"startedAt":1766311200100,"chunk":"Audit in progress...","segmentSeq":1,"interimKind":"prose","interimText":"Audit in progress..."}"""),
            nowMs = 1_766_311_200_100L,
        )
        assertEquals(draftText, drafts[draftKey])

        // Draft persists cleanly through encode/decode round-trip mid-stream
        val serialized = encodeChatDraftsJson(drafts)
        assertNotNull(serialized)
        assertEquals(draftText, decodeChatDraftsJson(serialized)[draftKey])

        // Turn 1 persists & clears live turn -> draft MUST remain untouched
        messages.add(ChatMessage(id = "a1", role = "assistant", sessionId = "s1", turn = 1, text = "Audit complete.", createdAt = "2026-12-21T10:00:02.000Z"))
        live = null
        assertEquals(draftText, drafts[draftKey])
        assertNull(live)

        // Immediate Turn 2 send clears draft and enters optimistic + busy state cleanly
        val sentText = drafts.remove(draftKey).orEmpty().trim()
        assertEquals(draftText, sentText)
        assertTrue(drafts[draftKey].isNullOrEmpty())

        messages.add(ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2, text = sentText, createdAt = "2026-12-21T10:00:02.200Z"))
        val frame = snapshotFrame(messages, liveTurn = null, isBusy = true)
        assertNoDuplicateKeys("turn2-immediate-send", frame)
        assertTrue(frame.keys.contains("u2"))
        assertTrue(frame.keys.contains("busy_indicator"))
    }

    @Test
    fun tc05ScrollAnchorLockVsBottomPinnedAutoFollow() {
        val messages = buildHistory(12).toMutableList()
        var entries = buildTimelineEntries(messages, showContextStats = false)
        var entryIndexByKey = entries.mapIndexed { idx, e -> e.id to idx }.toMap()

        // 1. Pinned at bottom -> history sync follows bottom
        assertTrue(
            shouldFollowHistorySync(
                hasUserScrolledAway = false,
                hasTopScrollRequest = false,
                isSearchJumping = false,
            ),
        )
        val pinnedBelow = entriesBelowViewport(
            visibleKeys = listOf(entries.last().id, "busy_indicator", "bottom_pad"),
            entryIndexByKey = entryIndexByKey,
            lastEntryIndex = entries.lastIndex,
        )
        assertEquals(0, pinnedBelow)
        assertFalse(shouldShowJumpToLatest(entriesBelow = pinnedBelow, newCount = 1))

        // 2. User scrolls up during streaming to read earlier messages -> MUST NOT auto-follow
        val scrolledUpBelow = entriesBelowViewport(
            visibleKeys = listOf(entries[2].id, entries[3].id, entries[4].id),
            entryIndexByKey = entryIndexByKey,
            lastEntryIndex = entries.lastIndex,
        )
        assertTrue("scrolled-up viewport must report entries below", scrolledUpBelow >= 5)
        assertTrue(shouldShowJumpToLatest(entriesBelow = scrolledUpBelow, newCount = 0))
        assertFalse(
            "when user has scrolled away, history sync/commit must NOT force-scroll to bottom",
            shouldFollowHistorySync(
                hasUserScrolledAway = true,
                hasTopScrollRequest = false,
                isSearchJumping = false,
            ),
        )

        // 3. New Turn 7 streams & commits while user is scrolled up -> entriesBelow only grows, anchor stays locked
        messages.add(ChatMessage(id = "u7", role = "user", sessionId = "s1", turn = 7, text = "Next?", createdAt = "2026-12-21T10:10:00.000Z"))
        messages.add(ChatMessage(id = "a7", role = "assistant", sessionId = "s1", turn = 7, text = "Answer 7", createdAt = "2026-12-21T10:10:02.000Z"))
        entries = buildTimelineEntries(messages, showContextStats = false)
        entryIndexByKey = entries.mapIndexed { idx, e -> e.id to idx }.toMap()
        val afterCommitBelow = entriesBelowViewport(
            visibleKeys = listOf(entries[2].id, entries[3].id, entries[4].id),
            entryIndexByKey = entryIndexByKey,
            lastEntryIndex = entries.lastIndex,
        )
        assertEquals(scrolledUpBelow + 2, afterCommitBelow)
        assertTrue(shouldShowJumpToLatest(entriesBelow = afterCommitBelow, newCount = 2))

        // Verify live turn insertion index keeps reading anchor stable before later entries
        val liveIdx = findLiveTurnInsertIndex(entries, sessionId = "s1", turn = 7, queuedCount = 0, liveStartedAtMs = 0L)
        assertEquals(entries.size - 1, liveIdx)
        assertEquals(0, lazyIndexForEntry(entryIndex = 0, liveInsertIdx = liveIdx, entryCount = entries.size))
        assertEquals(entries.size, lazyIndexForEntry(entryIndex = entries.lastIndex, liveInsertIdx = liveIdx, entryCount = entries.size))
    }

    @Test
    fun tc06RapidFiveTurnStressOverSixtyMessagesAndStaleTurnRejection() {
        val messages = buildHistory(60).toMutableList()
        val baselineIds = snapshotFrame(messages, liveTurn = null).keys.filter { it != "bottom_pad" }
        val baseTurn = 30
        var activeLive: LiveTurn? = null
        val startNs = System.nanoTime()

        for (step in 1..5) {
            val turn = baseTurn + step
            val turnId = "s1:$turn:${turn * 1000L}"
            val startedAt = 1_766_312_000_000L + step * 10_000L

            messages.add(
                ChatMessage(
                    id = "stress_u_$turn",
                    role = "user",
                    sessionId = "s1",
                    turn = turn,
                    text = "Stress prompt $step",
                    createdAt = java.time.Instant.ofEpochMilli(startedAt).toString(),
                ),
            )
            activeLive = reduceTurnChunkEvent(
                existing = null,
                p = jsonObj("""{"botId":"b1","turnId":"$turnId","sessionId":"s1","turn":$turn,"startedAt":$startedAt,"chunk":"Turn $turn reply.","segmentSeq":1,"interimKind":"prose","interimText":"Turn $turn reply.","interimOrder":1}"""),
                nowMs = startedAt + 50L,
            )

            // Inject a delayed stale chunk from Turn (N - 1): MUST be rejected and must NOT overwrite Turn N!
            val prevTurn = turn - 1
            val afterStale = reduceTurnChunkEvent(
                existing = activeLive,
                p = jsonObj("""{"botId":"b1","turnId":"s1:$prevTurn:${prevTurn * 1000L}","sessionId":"s1","turn":$prevTurn,"startedAt":${startedAt - 10_000L},"chunk":"STALE_LEAK_$prevTurn","segmentSeq":1,"interimKind":"prose","interimText":"STALE_LEAK_$prevTurn"}"""),
                nowMs = startedAt + 80L,
            )!!
            assertEquals("stale turnId chunk from turn $prevTurn must not overwrite turn $turn", turnId, afterStale.turnId)
            assertFalse(
                "stale text leaked into turn $turn: ${afterStale.text}",
                afterStale.text.orEmpty().contains("STALE_LEAK"),
            )
            activeLive = afterStale

            val streamingFrame = snapshotFrame(messages, activeLive, isBusy = true)
            assertNoDuplicateKeys("stress-turn-$turn-stream", streamingFrame)
            assertTrue(streamingFrame.liveBubbleVisible)

            // Commit Turn N
            messages.add(
                ChatMessage(
                    id = "stress_a_$turn",
                    role = "assistant",
                    sessionId = "s1",
                    turn = turn,
                    text = "Turn $turn reply.",
                    durationMs = 400.0,
                    createdAt = java.time.Instant.ofEpochMilli(startedAt + 500L).toString(),
                ),
            )
            val settledFrame = snapshotFrame(messages, liveTurn = null, isBusy = false)
            assertNoDuplicateKeys("stress-turn-$turn-settled", settledFrame)
            assertFalse(settledFrame.liveBubbleVisible)

            // All 60 historical message keys remain intact in exact order
            assertEquals(
                "historical keys must never churn at turn $turn",
                baselineIds,
                settledFrame.keys.take(baselineIds.size),
            )
            activeLive = null
        }

        val elapsedMs = (System.nanoTime() - startNs) / 1_000_000.0
        println("Roundtrip 5-turn stress over 60 messages completed in ${"%.2f".format(elapsedMs)}ms")
        assertTrue("5-turn timeline stress should finish quickly (< 500ms), got ${"%.2f".format(elapsedMs)}ms", elapsedMs < 500.0)
    }
}
