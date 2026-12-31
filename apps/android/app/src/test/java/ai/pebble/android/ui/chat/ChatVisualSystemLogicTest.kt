package ai.pebble.android.ui.chat

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.ContextRotationRecord
import ai.pebble.android.data.NextStepCard
import ai.pebble.android.data.NextStepOption
import ai.pebble.android.data.PendingApproval
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.StageRef
import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.unit.dp
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Test

class ChatVisualSystemLogicTest {

    @Test
    fun spacingAndCardGeometryTokensMatchCrossPlatformSpec() {
        assertEquals(6.dp, CHAT_GAP_TIGHT)
        assertEquals(12.dp, CHAT_GAP_NORMAL)
        assertEquals(22.dp, CHAT_GAP_TURN)

        assertEquals(14.dp, CHAT_L3_RADIUS)
        assertEquals(460.dp, CHAT_L3_MAX_WIDTH)
        assertEquals(1.dp, CHAT_L3_BORDER_WIDTH)

        assertEquals(16.dp, CHAT_L4_RADIUS)
        assertEquals(480.dp, CHAT_L4_MAX_WIDTH)
        assertEquals(1.dp, CHAT_L4_BORDER_WIDTH)
    }

    @Test
    fun subBotTaskAndRippleDemoteFromL3ToL1WhenSettled() {
        for (activeStatus in listOf("queued", "running", "waiting", "waiting_approval", "waiting_question", "waiting_secret", "waiting_takeover", "waiting_confirm", "paused_quota")) {
            assertEquals(
                "Expected L3 for active task status=$activeStatus",
                ChatCardTier.L3_ACTIVE_CARD,
                resolveSubBotTaskTier(activeStatus),
            )
        }
        assertEquals(
            ChatCardTier.L3_ACTIVE_CARD,
            resolveSubBotTaskTier("running", stalled = true),
        )
        assertEquals(
            ChatCardTier.L3_ACTIVE_CARD,
            resolveSubBotTaskTier("completed", pendingSummary = true),
        )
        for (terminalStatus in listOf("completed", "failed", "cancelled")) {
            assertEquals(
                "Expected L1 for terminal task status=$terminalStatus",
                ChatCardTier.L1_LIGHT_ROW,
                resolveSubBotTaskTier(terminalStatus),
            )
        }

        assertEquals(ChatCardTier.L3_ACTIVE_CARD, resolveRippleTier(active = true))
        assertEquals(ChatCardTier.L1_LIGHT_ROW, resolveRippleTier(active = false))
    }

    @Test
    fun actionCardsAndNextStepsDemoteToL1WhenResolved() {
        val pendingConfirm = ChatCard(id = "c1", kind = "confirm", title = "Push TestFlight?", status = "pending")
        assertEquals(ChatCardTier.L4_DECISION_CARD, resolveActionCardTier(pendingConfirm))
        assertEquals(ChatCardTier.L1_LIGHT_ROW, resolveActionCardTier(pendingConfirm.copy(status = "confirmed")))
        assertEquals(ChatCardTier.L1_LIGHT_ROW, resolveActionCardTier(pendingConfirm.copy(status = "dismissed")))

        val pendingStall = ChatCard(id = "c2", kind = "confirm", code = "task_stalled", title = "Stalled", status = "pending")
        assertEquals(ChatCardTier.L4_DECISION_CARD, resolveActionCardTier(pendingStall))
        assertEquals(ChatCardTier.L1_LIGHT_ROW, resolveActionCardTier(pendingStall.copy(status = "dismissed", resolvedReason = "resumed")))

        val pendingTakeover = ChatCard(id = "c3", kind = "info", code = "takeover_progress", title = "Takeover", status = "pending")
        assertEquals(ChatCardTier.L4_DECISION_CARD, resolveActionCardTier(pendingTakeover))
        assertEquals(ChatCardTier.L1_LIGHT_ROW, resolveActionCardTier(pendingTakeover.copy(status = "resolved")))

        val vaultAutoReuse = ChatCard(id = "c4", kind = "secret_receipt", code = "vault_auto_reused", title = "GitHub", status = "confirmed")
        assertEquals(ChatCardTier.L1_LIGHT_ROW, resolveActionCardTier(vaultAutoReuse))

        val nextStepActive = NextStepCard(
            title = "Next steps",
            options = listOf(NextStepOption(id = "opt1", label = "Open Stage")),
        )
        assertEquals(ChatCardTier.L3_ACTIVE_CARD, resolveNextStepCardTier(nextStepActive))
        assertEquals(
            ChatCardTier.L1_LIGHT_ROW,
            resolveNextStepCardTier(nextStepActive.copy(selectedOptionId = "opt1", selectedLabel = "Open Stage")),
        )
    }

    @Test
    fun forgeBenchmarkTimelineProducesExact6_12_22GapRhythm() {
        val t0 = "2026-12-31T10:14:00Z"
        val entries = listOf<TimelineEntry>(
            // 0: User Bubble (L2)
            TimelineEntry.Message(ChatMessage(id = "u1", role = "user", text = "Investigate stream fold", turn = 1, createdAt = t0)),
            // 1: L1 Tool History (agent_reply)
            TimelineEntry.Message(ChatMessage(id = "ar1", role = "agent_reply", tools = listOf("rg", "git"), turn = 1, createdAt = t0), switchedSide = true),
            // 2: L1 Completed Sub-task
            TimelineEntry.Message(ChatMessage(id = "st_done", role = "stage", stage = StageRef(id = "task:t_done", kind = "task", taskId = "t_done", title = "Root cause", subtitle = "completed"), turn = 1, createdAt = t0)),
            // 3: L2 Bot Bubble 1
            TimelineEntry.Message(ChatMessage(id = "a1", role = "assistant", text = "Dispatched worker.", turn = 1, createdAt = t0)),
            // 4: L1 Cross-Bot Row 1
            TimelineEntry.Collab(id = "cb1", peerId = "prism", items = listOf(ChatMessage(id = "m_cb1", role = "bot_out", from = "bot:forge", to = "bot:prism", text = "Closed both items", turn = 2, createdAt = t0)), createdAt = t0),
            // 5: L2 Bot Bubble 2
            TimelineEntry.Message(ChatMessage(id = "a2", role = "assistant", text = "Cross-bot refactor merged.", turn = 2, createdAt = t0)),
            // 6: L1 Cross-Bot Row 2
            TimelineEntry.Collab(id = "cb2", peerId = "prism", items = listOf(ChatMessage(id = "m_cb2", role = "bot_in", from = "bot:prism", to = "bot:forge", text = "Launch Ripple", turn = 3, createdAt = t0)), createdAt = t0),
            // 7: L3 Active Ripple Card
            TimelineEntry.Message(ChatMessage(id = "st_rip", role = "stage", stage = StageRef(id = "ripple:r1", kind = "ripple", rippleId = "r1", title = "Fix 3 clients"), turn = 3, createdAt = t0)),
            // 8: L2 Bot Bubble 3
            TimelineEntry.Message(ChatMessage(id = "a3", role = "assistant", text = "Root cause located across 3 clients.", turn = 3, createdAt = t0)),
            // 9: L3 Active Running Sub-task
            TimelineEntry.Message(ChatMessage(id = "st_run", role = "stage", stage = StageRef(id = "task:t_run", kind = "task", taskId = "t_run", title = "CI monitor", subtitle = "running"), turn = 3, createdAt = t0)),
            // 10: User Bubble 2 (L2)
            TimelineEntry.Message(ChatMessage(id = "u2", role = "user", text = "Push TestFlight when green", turn = 4, createdAt = t0), switchedSide = true),
            // 11: L4 Blocking Decision Card
            TimelineEntry.Message(ChatMessage(id = "c_l4", role = "card", card = ChatCard(id = "c_tf", kind = "confirm", title = "Push TestFlight?", status = "pending"), turn = 4, createdAt = t0), switchedSide = true),
            // 12: L3 Stage Jump Card
            TimelineEntry.Message(ChatMessage(id = "st_jump", role = "stage", stage = StageRef(id = "term:1", kind = "terminal", title = "Open Stage terminal"), turn = 4, createdAt = t0)),
        )
        val liveTasks = listOf(
            BotTask(id = "t_done", botId = "forge", kind = "worker", status = "completed"),
            BotTask(id = "t_run", botId = "forge", kind = "worker", status = "running"),
        )
        val liveRipples = listOf(
            Ripple(id = "r1", botId = "forge", status = "active"),
        )

        val gaps = computeTimelineGapTiers(entries, botTasks = liveTasks, botRipples = liveRipples)
        assertEquals(
            listOf(
                ChatGapTier.TIGHT,  // 0: first item
                ChatGapTier.TURN,   // 1: User -> L1 Tool History (22dp)
                ChatGapTier.TIGHT,  // 2: L1 Tool History -> L1 Completed Task (6dp)
                ChatGapTier.NORMAL, // 3: L1 Completed Task -> L2 Bot Bubble 1 (12dp)
                ChatGapTier.TURN,   // 4: L2 Bot Bubble 1 -> L1 Cross-Bot Row 1 (22dp)
                ChatGapTier.NORMAL, // 5: L1 Cross-Bot Row 1 -> L2 Bot Bubble 2 (12dp)
                ChatGapTier.TURN,   // 6: L2 Bot Bubble 2 -> L1 Cross-Bot Row 2 (22dp)
                ChatGapTier.TIGHT,  // 7: L1 Cross-Bot Row 2 -> L3 Active Ripple (6dp)
                ChatGapTier.NORMAL, // 8: L3 Active Ripple -> L2 Bot Bubble 3 (12dp)
                ChatGapTier.NORMAL, // 9: L2 Bot Bubble 3 -> L3 Active Task (12dp)
                ChatGapTier.TURN,   // 10: L3 Active Task -> User Bubble 2 (22dp)
                ChatGapTier.TURN,   // 11: User Bubble 2 -> L4 Decision Card (22dp)
                ChatGapTier.NORMAL, // 12: L4 Decision Card -> L3 Stage Card (12dp)
            ),
            gaps,
        )
    }

    @Test
    fun consecutiveL3TasksTightenAndLiveDemotionUpdatesGapTier() {
        val t0 = "2026-12-31T10:20:00Z"
        val entries = listOf(
            TimelineEntry.Message(ChatMessage(id = "st1", role = "stage", stage = StageRef(id = "task:t1", kind = "task", taskId = "t1"), turn = 1, createdAt = t0)),
            TimelineEntry.Message(ChatMessage(id = "st2", role = "stage", stage = StageRef(id = "task:t2", kind = "task", taskId = "t2"), turn = 1, createdAt = t0)),
        )
        // Both active (L3 -> L3) => TIGHT (6dp)
        val bothRunning = listOf(
            BotTask(id = "t1", botId = "forge", kind = "worker", status = "running"),
            BotTask(id = "t2", botId = "forge", kind = "worker", status = "running"),
        )
        assertEquals(ChatGapTier.TIGHT, computeTimelineGapTiers(entries, botTasks = bothRunning)[1])

        // First finishes (L1 -> L3) => NORMAL (12dp)
        val mixed = listOf(
            BotTask(id = "t1", botId = "forge", kind = "worker", status = "completed"),
            BotTask(id = "t2", botId = "forge", kind = "worker", status = "running"),
        )
        assertEquals(ChatGapTier.NORMAL, computeTimelineGapTiers(entries, botTasks = mixed)[1])

        // Both finish (L1 -> L1) => TIGHT (6dp)
        val bothDone = listOf(
            BotTask(id = "t1", botId = "forge", kind = "worker", status = "completed"),
            BotTask(id = "t2", botId = "forge", kind = "worker", status = "completed"),
        )
        assertEquals(ChatGapTier.TIGHT, computeTimelineGapTiers(entries, botTasks = bothDone)[1])
    }

    @Test
    fun contextRotationAndOverlaySpacingFollow3TierRhythm() {
        val userEntry = TimelineEntry.Message(ChatMessage(id = "u1", role = "user", text = "hi", turn = 1))
        val botEntry = TimelineEntry.Message(ChatMessage(id = "a1", role = "assistant", text = "hello", turn = 1))
        val rotEntry = TimelineEntry.Message(
            ChatMessage(id = "rot1", role = "context_rotation", rotation = ContextRotationRecord(id = "r1", reason = "auto_compact")),
        )
        assertEquals(
            ChatGapTier.TURN,
            resolveTimelineGapTier(botEntry, rotEntry, ChatCardTier.L2_PRIMARY_BUBBLE, ChatCardTier.L1_LIGHT_ROW),
        )

        val approvalOverlay = TimelineAnchoredOverlay.Approval(
            PendingApproval(id = "ap1", botId = "forge", toolName = "bash", kind = "shell"),
        )
        val taskOverlay1 = TimelineAnchoredOverlay.Task(BotTask(id = "tk1", botId = "forge", kind = "worker", status = "running"))
        val taskOverlay2 = TimelineAnchoredOverlay.Task(BotTask(id = "tk2", botId = "forge", kind = "worker", status = "running"))

        // User -> Approval overlay = TURN (22dp => 16dp extra above 6dp LazyColumn spacing)
        assertEquals(16.dp, resolveOverlayExtraTopDp(prevEntry = userEntry, prevOverlay = null, curOverlay = approvalOverlay))
        // Bot L2 -> Approval overlay = NORMAL (12dp => 6dp extra)
        assertEquals(6.dp, resolveOverlayExtraTopDp(prevEntry = botEntry, prevOverlay = null, curOverlay = approvalOverlay))
        // Consecutive L3 task overlays = TIGHT (6dp => 0dp extra)
        assertEquals(0.dp, resolveOverlayExtraTopDp(prevEntry = null, prevOverlay = taskOverlay1, curOverlay = taskOverlay2))
    }

    @Test
    fun darkAndLightTierSurfacesAreDistinctFromPageAndBubble() {
        for (dark in listOf(true, false)) {
            val p = PebblePalette.of(dark)
            val l3 = chatL3Surface(p)
            val l3Warn = chatL3Surface(p, warn = true)
            val l4 = chatL4Surface(p)
            assertNotEquals("L3 surface should differ from L2 bubble card (dark=$dark)", p.card, l3)
            assertNotEquals("L3 warn surface should differ from normal L3 (dark=$dark)", l3, l3Warn)
            assertNotEquals("L4 surface should differ from L2 bubble card (dark=$dark)", p.card, l4)
            assertNotEquals("L4 warn border should differ from normal border (dark=$dark)", chatL4Border(p, warn = false), chatL4Border(p, warn = true))
        }
    }
}
