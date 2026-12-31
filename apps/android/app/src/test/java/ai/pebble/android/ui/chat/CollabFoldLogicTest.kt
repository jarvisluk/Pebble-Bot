package ai.pebble.android.ui.chat

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.ContextRotationRecord
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.QueuedItem
import ai.pebble.android.data.StageRef
import ai.pebble.android.i18n.L
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class CollabFoldLogicTest {
    private val originalLang = L.lang

    @After
    fun restoreLang() {
        L.lang = originalLang
    }

    private fun msg(
        id: String,
        role: String,
        from: String? = null,
        to: String? = null,
        text: String? = null,
        card: ChatCard? = null,
        stage: StageRef? = null,
        createdAt: String? = "2026-12-31T02:00:00Z",
        taskId: String? = null,
        sessionId: String? = "s1",
        turn: Int? = 1,
        tools: List<String>? = null,
        rotation: ContextRotationRecord? = null,
    ): ChatMessage = ChatMessage(
        id = id,
        role = role,
        from = from,
        to = to,
        text = text,
        card = card,
        stage = stage,
        createdAt = createdAt,
        taskId = taskId,
        sessionId = sessionId,
        turn = turn,
        tools = tools,
        rotation = rotation,
    )

    private fun task(
        id: String,
        botId: String,
        status: String,
        replyToBotId: String? = null,
        createdAt: String? = "2026-12-31T02:00:00Z",
    ): BotTask = BotTask(
        id = id,
        botId = botId,
        kind = "worker",
        status = status,
        replyToBotId = replyToBotId,
        createdAt = createdAt,
    )

    @Test
    fun chatMessageSerializesAndDeserializesTaskId() {
        val raw = """{"id":"m1","role":"bot_out","from":"bot:prism","to":"bot:coder","text":"hi","taskId":"tsk_123"}"""
        val decoded = HubJson.decodeFromString<ChatMessage>(raw)
        assertEquals("tsk_123", decoded.taskId)

        val encoded = HubJson.encodeToString(decoded)
        assertTrue(encoded.contains("\"taskId\":\"tsk_123\""))

        val withoutTaskId = HubJson.decodeFromString<ChatMessage>("""{"id":"m2","role":"bot_in","text":"ok"}""")
        assertNull(withoutTaskId.taskId)
    }

    @Test
    fun buildTimelineEntries_mergesConsecutiveSamePeerAndSkipsInternalAndHiddenAgentReply() {
        val messages = listOf(
            msg(id = "c1", role = "bot_out", from = "bot:prism", to = "bot:coder", text = "Run tests"),
            msg(id = "int1", role = "internal", text = "hidden internal"),
            msg(id = "ar_empty", role = "agent_reply", text = "", tools = emptyList()),
            msg(id = "c2", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "Tests passed"),
            msg(id = "c3", role = "bot_out", from = "bot:prism", to = "bot:ops", text = "Deploy now"),
        )
        val entries = buildTimelineEntries(messages, showContextStats = false)
        assertEquals(2, entries.size)

        val first = entries[0] as TimelineEntry.Collab
        assertEquals("coder", first.peerId)
        assertEquals(listOf("c1", "c2"), first.items.map { it.id })

        val second = entries[1] as TimelineEntry.Collab
        assertEquals("ops", second.peerId)
        assertEquals(listOf("c3"), second.items.map { it.id })
    }

    @Test
    fun buildTimelineEntries_neverFoldsInteractiveCardsAndSegmentsOnAllVisibleBarriers() {
        val sampleCard = ChatCard(id = "card_1", title = "Confirm action", status = "pending")
        val messages = listOf(
            msg(id = "c1", role = "bot_out", from = "bot:prism", to = "bot:coder", text = "Step 1"),
            // Interactive card attached directly to bot_in must NEVER be folded.
            msg(id = "c_card", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "Need approval", card = sampleCard),
            msg(id = "c2", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "Step 2"),
            // Explicit role="card" segments immediately.
            msg(id = "card_role", role = "card", card = sampleCard),
            msg(id = "c3", role = "bot_out", from = "bot:prism", to = "bot:coder", text = "Step 3"),
            // Visible stage segments immediately.
            msg(id = "st1", role = "stage", stage = StageRef(id = "f1", kind = "file", title = "diff.patch")),
            msg(id = "c4", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "Step 4"),
            // User message segments immediately.
            msg(id = "u1", role = "user", text = "Looks good", turn = 2),
            msg(id = "c5", role = "bot_out", from = "bot:prism", to = "bot:coder", text = "Step 5", turn = 2),
            // Visible agent_reply (not reordered ahead of c5, not followed by same-turn assistant) segments immediately.
            msg(id = "ar_vis", role = "agent_reply", text = "Working on it", turn = 3),
            msg(id = "c6", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "Step 6", turn = 4),
            // System message segments immediately.
            msg(id = "sys1", role = "system", text = "Session notice", turn = 4),
            msg(id = "c7", role = "bot_out", from = "bot:prism", to = "bot:coder", text = "Step 7", turn = 4),
            // Context rotation segments immediately.
            msg(id = "rot1", role = "context_rotation", rotation = ContextRotationRecord(id = "r1", reason = "auto_compact"), turn = 4),
            msg(id = "c8", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "Step 8", turn = 4),
            // Assistant message segments immediately.
            msg(id = "a1", role = "assistant", text = "Done!", turn = 5),
            msg(id = "c9", role = "bot_out", from = "bot:prism", to = "bot:coder", text = "Step 9", turn = 5),
        )

        assertFalse(isFoldableCollabMessage(messages[1]))
        val entries = buildTimelineEntries(messages, showContextStats = true)
        val summary = entries.map { e ->
            when (e) {
                is TimelineEntry.Collab -> "collab:${e.items.map { it.id }.joinToString(",")}"
                is TimelineEntry.Message -> "msg:${e.msg.id}"
            }
        }
        assertEquals(
            listOf(
                "collab:c1",
                "msg:c_card",
                "collab:c2",
                "msg:card_role",
                "collab:c3",
                "msg:st1",
                "collab:c4",
                "msg:u1",
                "collab:c5",
                "msg:ar_vis",
                "collab:c6",
                "msg:sys1",
                "collab:c7",
                "msg:rot1",
                "collab:c8",
                "msg:a1",
                "collab:c9",
            ),
            summary,
        )
    }

    @Test
    fun buildTimelineEntries_skipsHiddenCrossBotStageTaskIds() {
        val messages = listOf(
            msg(id = "c1", role = "bot_out", from = "bot:prism", to = "bot:coder", text = "Run check"),
            msg(id = "st_hidden", role = "stage", stage = StageRef(id = "task:tsk_x", kind = "task", taskId = "tsk_x")),
            msg(id = "c2", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "Check done"),
        )
        val entries = buildTimelineEntries(messages, showContextStats = false, hiddenStageTaskIds = setOf("tsk_x"))
        assertEquals(1, entries.size)
        val collab = entries[0] as TimelineEntry.Collab
        assertEquals(listOf("c1", "c2"), collab.items.map { it.id })
    }

    @Test
    fun resolveCollabGroupStatus_step1MatchesAllActiveStatusesAndLatestTerminalPriority() {
        val activeStatuses = listOf(
            "queued",
            "running",
            "waiting",
            "paused_quota",
            "waiting_approval",
            "waiting_question",
            "waiting_secret",
            "waiting_takeover",
            "waiting_confirm",
        )
        for (st in activeStatuses) {
            val items = listOf(msg(id = "m1", role = "bot_out", from = "bot:prism", to = "bot:coder", taskId = "tsk_1"))
            val tasksMap = mapOf("coder" to listOf(task(id = "tsk_1", botId = "coder", status = st)))
            assertEquals(
                "Expected RUNNING for status=$st",
                CollabGroupStatus.RUNNING,
                resolveCollabGroupStatus(items, activeBotId = "prism", peerId = "coder", tasksMap = tasksMap),
            )
        }

        // Any active task wins even when a later task completed.
        val mixedActiveItems = listOf(
            msg(id = "m1", role = "bot_out", from = "bot:prism", to = "bot:coder", taskId = "tsk_active"),
            msg(id = "m2", role = "bot_in", from = "bot:coder", to = "bot:prism", taskId = "tsk_done"),
        )
        val mixedTasks = mapOf(
            "prism" to listOf(task(id = "tsk_active", botId = "prism", status = "running")),
            "coder" to listOf(task(id = "tsk_done", botId = "coder", status = "completed")),
        )
        assertEquals(
            CollabGroupStatus.RUNNING,
            resolveCollabGroupStatus(mixedActiveItems, activeBotId = "prism", peerId = "coder", tasksMap = mixedTasks),
        )

        // Latest item taskId priority when none are active: earlier failed + later completed => COMPLETED.
        val recoveredItems = listOf(
            msg(id = "m1", role = "bot_out", from = "bot:prism", to = "bot:coder", taskId = "tsk_fail"),
            msg(id = "m2", role = "bot_in", from = "bot:coder", to = "bot:prism", taskId = "tsk_ok", text = "Error: false alarm"),
        )
        val recoveredTasks = mapOf(
            "coder" to listOf(
                task(id = "tsk_fail", botId = "coder", status = "failed"),
                task(id = "tsk_ok", botId = "coder", status = "completed"),
            ),
        )
        assertEquals(
            CollabGroupStatus.COMPLETED,
            resolveCollabGroupStatus(recoveredItems, activeBotId = "prism", peerId = "coder", tasksMap = recoveredTasks),
        )

        // Latest item failed or cancelled => FAILED.
        for (term in listOf("failed", "cancelled")) {
            val failedItems = listOf(
                msg(id = "m1", role = "bot_out", from = "bot:prism", to = "bot:coder", taskId = "tsk_ok"),
                msg(id = "m2", role = "bot_in", from = "bot:coder", to = "bot:prism", taskId = "tsk_bad"),
            )
            val failedTasks = mapOf(
                "coder" to listOf(
                    task(id = "tsk_ok", botId = "coder", status = "completed"),
                    task(id = "tsk_bad", botId = "coder", status = term),
                ),
            )
            assertEquals(
                "Expected FAILED for latest terminal status=$term",
                CollabGroupStatus.FAILED,
                resolveCollabGroupStatus(failedItems, activeBotId = "prism", peerId = "coder", tasksMap = failedTasks),
            )
        }
    }

    @Test
    fun resolveCollabGroupStatus_step2FallbackMutualTasksQueueAndErrorText() {
        val baseItems = listOf(
            msg(id = "m1", role = "bot_out", from = "bot:prism", to = "bot:coder", text = "Check build", createdAt = "2026-12-31T02:00:10Z"),
        )

        // Mutual replyToBotId active task within 5s before firstItemMs => RUNNING when last group for peer.
        val peerTaskInWindow = mapOf(
            "coder" to listOf(task(id = "t1", botId = "coder", status = "running", replyToBotId = "prism", createdAt = "2026-12-31T02:00:05Z")),
        )
        assertEquals(
            CollabGroupStatus.RUNNING,
            resolveCollabGroupStatus(baseItems, activeBotId = "prism", peerId = "coder", tasksMap = peerTaskInWindow, isLastGroupForPeer = true),
        )
        // Same task does NOT mark earlier historical group as RUNNING.
        assertEquals(
            CollabGroupStatus.COMPLETED,
            resolveCollabGroupStatus(baseItems, activeBotId = "prism", peerId = "coder", tasksMap = peerTaskInWindow, isLastGroupForPeer = false),
        )

        // Active task created more than 5s before firstItemMs => ignored (COMPLETED).
        val peerTaskTooOld = mapOf(
            "coder" to listOf(task(id = "t_old", botId = "coder", status = "running", replyToBotId = "prism", createdAt = "2026-12-31T02:00:04Z")),
        )
        assertEquals(
            CollabGroupStatus.COMPLETED,
            resolveCollabGroupStatus(baseItems, activeBotId = "prism", peerId = "coder", tasksMap = peerTaskTooOld, isLastGroupForPeer = true),
        )

        // Reverse direction: activeBot has active task replying to peerId => RUNNING.
        val activeTaskReplyingToPeer = mapOf(
            "prism" to listOf(task(id = "t_rev", botId = "prism", status = "waiting_approval", replyToBotId = "coder", createdAt = "2026-12-31T02:00:11Z")),
        )
        assertEquals(
            CollabGroupStatus.RUNNING,
            resolveCollabGroupStatus(baseItems, activeBotId = "prism", peerId = "coder", tasksMap = activeTaskReplyingToPeer, isLastGroupForPeer = true),
        )

        // Last item bot_out + peer queuedItems has fromBotId == activeBotId => RUNNING (only for last group).
        val queuedFromPrism = listOf(QueuedItem(id = 1L, text = "Check build", fromBotId = "prism"))
        assertEquals(
            CollabGroupStatus.RUNNING,
            resolveCollabGroupStatus(baseItems, activeBotId = "prism", peerId = "coder", tasksMap = emptyMap(), peerQueuedItems = queuedFromPrism, isLastGroupForPeer = true),
        )
        assertEquals(
            CollabGroupStatus.COMPLETED,
            resolveCollabGroupStatus(baseItems, activeBotId = "prism", peerId = "coder", tasksMap = emptyMap(), peerQueuedItems = queuedFromPrism, isLastGroupForPeer = false),
        )
        // Last item bot_in should NOT trigger queued fallback.
        val botInLast = listOf(msg(id = "m2", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "All good"))
        assertEquals(
            CollabGroupStatus.COMPLETED,
            resolveCollabGroupStatus(botInLast, activeBotId = "prism", peerId = "coder", tasksMap = emptyMap(), peerQueuedItems = queuedFromPrism, isLastGroupForPeer = true),
        )

        // Error prefix detection (plain & wrapped header, even for historical non-last group).
        val errWrapped = listOf(
            msg(id = "m1", role = "bot_out", from = "bot:prism", to = "bot:coder", text = "Run job", taskId = "tsk_pruned"),
            msg(id = "m2", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "[Async reply from bot:coder]\nError: timeout"),
        )
        assertEquals(
            CollabGroupStatus.FAILED,
            resolveCollabGroupStatus(errWrapped, activeBotId = "prism", peerId = "coder", tasksMap = emptyMap(), isLastGroupForPeer = false),
        )
        assertEquals(
            CollabGroupStatus.FAILED,
            resolveCollabGroupStatus(
                listOf(msg(id = "e2", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "Task failed: exit 1")),
                activeBotId = "prism",
                peerId = "coder",
                tasksMap = emptyMap(),
            ),
        )
        assertEquals(
            CollabGroupStatus.FAILED,
            resolveCollabGroupStatus(
                listOf(msg(id = "e3", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "Task cancelled by user")),
                activeBotId = "prism",
                peerId = "coder",
                tasksMap = emptyMap(),
            ),
        )
    }

    @Test
    fun summarizeCollabGroup_stripsWrapperHeadersAndMarkdownAndFallsBack() {
        val items1 = listOf(
            msg(id = "m1", role = "bot_in", text = "[Message from bot:prism]\n## Check **CI** status\n> See [logs](https://ci.example.com) and `main.go`"),
        )
        assertEquals(
            "Check CI status See logs and main.go",
            summarizeCollabGroup(items1, fallback = "Bot collaboration"),
        )

        val items2 = listOf(
            msg(id = "m1", role = "bot_in", text = "[Async reply from bot:coder]\n   "),
            msg(id = "m2", role = "bot_in", text = "[User-facing handoff from bot:coder]\n![chart](https://img.example.com/a.png) ~~old~~ ```kt\nval ok = true\n```"),
        )
        assertEquals(
            "chart old val ok = true",
            summarizeCollabGroup(items2, fallback = "Bot collaboration"),
        )

        val emptyItems = listOf(
            msg(id = "m1", role = "bot_out", text = "[Message from bot:prism]"),
            msg(id = "m2", role = "bot_in", text = "   ***   "),
        )
        assertEquals(
            "Bot collaboration",
            summarizeCollabGroup(emptyItems, fallback = "Bot collaboration"),
        )

        // Regular bracket text is preserved.
        assertEquals("[Notice] keep me", stripCollabWrapperHeader("[Notice] keep me"))
        assertEquals("Body text", cleanCollabDisplayText("[User-facing handoff from bot:prism]\nBody text"))
    }

    @Test
    fun formatCollabParticipantsLabel_usesFirstSenderThenFirstTarget() {
        val outFirst = msg(id = "m1", role = "bot_out", from = "bot:prism", to = "bot:coder", text = "hi")
        val inFirst = msg(id = "m2", role = "bot_in", from = "bot:coder", to = "bot:prism", text = "hello")

        assertEquals("Prism ↔ Coder", formatCollabParticipantsLabel(outFirst, activeBotName = "Prism", peerName = "Coder"))
        assertEquals("Coder ↔ Prism", formatCollabParticipantsLabel(inFirst, activeBotName = "Prism", peerName = "Coder"))
    }

    @Test
    fun collabFoldI18nKeysExistAcrossAllNineLocales() {
        val keys = listOf(
            "collabStatusRunning",
            "collabStatusCompleted",
            "collabStatusFailed",
            "collabCount",
            "collabCountParens",
            "collabExpandHint",
            "collabCollapseHint",
            "collabFallbackSummary",
        )
        for (loc in L.supportedLangs) {
            L.lang = loc
            for (k in keys) {
                val resolved = L.t(k)
                assertTrue("Expected non-blank $k for $loc", resolved.isNotBlank())
                assertNotEquals("Expected $k to be translated in $loc", k, resolved)
            }
            val formattedCount = L.t("collabCountParens", mapOf("count" to 3))
            assertTrue("Expected formatted count to include 3 in $loc, got '$formattedCount'", formattedCount.contains("3"))
            assertFalse("Expected placeholder to be replaced in $loc, got '$formattedCount'", formattedCount.contains("{count}"))
            val formattedExpandedCount = L.t("collabCount", mapOf("count" to 3))
            assertTrue("Expected expanded count to include 3 in $loc, got '$formattedExpandedCount'", formattedExpandedCount.contains("3"))
            assertFalse("Expected expanded count placeholder replaced in $loc, got '$formattedExpandedCount'", formattedExpandedCount.contains("{count}"))
        }

        L.lang = "zh-CN"
        assertEquals("处理中…", L.t("collabStatusRunning"))
        assertEquals("已完成", L.t("collabStatusCompleted"))
        assertEquals("异常", L.t("collabStatusFailed"))
        assertEquals("（3 条）", L.t("collabCountParens", mapOf("count" to 3)))
        assertEquals("展开协作记录", L.t("collabExpandHint"))
        assertEquals("收起协作记录", L.t("collabCollapseHint"))
        assertEquals("跨 Bot 协作", L.t("collabFallbackSummary"))

        L.lang = "en"
        assertEquals("Processing…", L.t("collabStatusRunning"))
        assertEquals("Completed", L.t("collabStatusCompleted"))
        assertEquals("Error", L.t("collabStatusFailed"))
        assertEquals("(3)", L.t("collabCountParens", mapOf("count" to 3)))
        assertEquals("Expand collaboration", L.t("collabExpandHint"))
        assertEquals("Collapse collaboration", L.t("collabCollapseHint"))
        assertEquals("Bot collaboration", L.t("collabFallbackSummary"))
    }
}
