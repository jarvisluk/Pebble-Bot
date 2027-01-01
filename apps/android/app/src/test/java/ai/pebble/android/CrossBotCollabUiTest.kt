package ai.pebble.android

import ai.pebble.android.data.BotActivityNotificationPlan
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.CloneActivityTracker
import ai.pebble.android.data.HubJson
import ai.pebble.android.i18n.enStrings
import ai.pebble.android.ui.chat.blockedTasksForDock
import ai.pebble.android.ui.chat.subBotHeaderSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class CrossBotCollabUiTest {
    private fun fakeTranslate(key: String, vars: Map<String, Any> = emptyMap()): String {
        var s = enStrings[key] ?: key
        for ((k, v) in vars) {
            s = s.replace("{$k}", v.toString())
        }
        return s
    }

    @Test
    fun botTaskCrossBotDeserializationAndPredicate() {
        val collab = HubJson.decodeFromString<BotTask>(
            """
            {
              "id": "tsk_cb_1",
              "botId": "worker",
              "kind": "worker",
              "prompt": "Check logs",
              "status": "running",
              "replyToBotId": "flint",
              "replyDelivery": "wake"
            }
            """.trimIndent(),
        )
        assertEquals("flint", collab.replyToBotId)
        assertEquals("wake", collab.replyDelivery)
        assertTrue(collab.isCrossBotCollab)

        val blankReply = HubJson.decodeFromString<BotTask>(
            """
            {
              "id": "tsk_reg_blank",
              "botId": "worker",
              "kind": "worker",
              "prompt": "Regular subtask",
              "status": "running",
              "replyToBotId": "   "
            }
            """.trimIndent(),
        )
        assertFalse(blankReply.isCrossBotCollab)

        val regular = HubJson.decodeFromString<BotTask>(
            """
            {
              "id": "tsk_reg_1",
              "botId": "worker",
              "kind": "worker",
              "prompt": "Regular subtask",
              "status": "running"
            }
            """.trimIndent(),
        )
        assertNull(regular.replyToBotId)
        assertNull(regular.replyDelivery)
        assertFalse(regular.isCrossBotCollab)
    }

    @Test
    fun subBotSummaryAndBlockedDockExcludeCrossBotCollabTasks() {
        val tasks = listOf(
            BotTask(id = "cb_run", botId = "w", kind = "worker", status = "running", replyToBotId = "flint", replyDelivery = "wake"),
            BotTask(id = "cb_blk", botId = "w", kind = "worker", status = "waiting_approval", replyToBotId = "flint", replyDelivery = "record"),
            BotTask(id = "cb_done", botId = "w", kind = "worker", status = "completed", replyToBotId = "prism"),
            BotTask(id = "reg_worker", botId = "w", kind = "worker", status = "running"),
            BotTask(id = "reg_desktop", botId = "w", kind = "desktop", status = "waiting_takeover"),
            BotTask(id = "reg_routine", botId = "w", kind = "routine", status = "queued"),
            BotTask(id = "reg_ripple", botId = "w", kind = "worker", rippleId = "rpl_1", status = "running"),
            BotTask(id = "reg_done", botId = "w", kind = "worker", status = "completed"),
        )

        val summary = subBotHeaderSummary(tasks)
        assertEquals(2, summary.runningCount)
        assertEquals(1, summary.blockedCount)
        assertEquals(3, summary.totalLiveCount)

        val blocked = blockedTasksForDock(tasks)
        assertEquals(listOf("reg_desktop"), blocked.map { it.id })

        val crossBotOnly = tasks.filter { it.isCrossBotCollab }
        val emptySummary = subBotHeaderSummary(crossBotOnly)
        assertEquals(0, emptySummary.runningCount)
        assertEquals(0, emptySummary.blockedCount)
        assertEquals(0, emptySummary.totalLiveCount)
        assertTrue(blockedTasksForDock(crossBotOnly).isEmpty())
    }

    @Test
    fun cloneActivityTrackerExcludesCrossBotTasksAndPreventsToolUseResurrection() {
        val tracker = CloneActivityTracker()
        val cbTask = BotTask(
            id = "tsk_cb_1",
            botId = "worker",
            kind = "worker",
            status = "running",
            replyToBotId = "coordinator",
            replyDelivery = "wake",
        )
        val regTask = BotTask(
            id = "tsk_reg_1",
            botId = "worker",
            kind = "worker",
            status = "running",
        )

        // syncTasksForBot ignores cross-bot tasks and records them as ignored.
        tracker.syncTasksForBot("worker", listOf(cbTask))
        assertEquals(0, tracker.activeCloneCount("worker"))
        assertFalse(tracker.isBotActive("worker"))
        assertNull(tracker.onTaskToolUse("tsk_cb_1", "worker", "bash"))
        assertEquals(0, tracker.activeCloneCount("worker"))
        assertFalse(tracker.isBotActive("worker"))
        assertEquals(
            BotActivityNotificationPlan.Cancel,
            tracker.resolveNotificationPlan(
                botId = "worker",
                inForeground = false,
                compacting = false,
                mainTool = null,
                mainSteps = 0,
                translate = ::fakeTranslate,
            ),
        )

        // onTaskUpserted / onTaskCompleted also ignore cross-bot tasks and keep them blocked from onTaskToolUse.
        val cbTask2 = cbTask.copy(id = "tsk_cb_2")
        assertFalse(tracker.onTaskUpserted(cbTask2))
        assertNull(tracker.onTaskToolUse("tsk_cb_2", "worker", "read_file"))
        assertFalse(tracker.isBotActive("worker"))
        assertFalse(tracker.onTaskCompleted(cbTask2.copy(status = "completed")))
        assertNull(tracker.onTaskToolUse("tsk_cb_2", "worker", "bash"))

        // Regular sub-tasks still activate ongoing notification and report tools normally.
        assertTrue(tracker.onTaskUpserted(regTask))
        assertEquals(1, tracker.activeCloneCount("worker"))
        assertTrue(tracker.isBotActive("worker"))
        assertEquals("worker", tracker.onTaskToolUse("tsk_reg_1", "worker", "rg"))
        assertEquals(
            BotActivityNotificationPlan.Update("1 sub-bot working · Running rg…", 0, showInterruptAction = false),
            tracker.resolveNotificationPlan(
                botId = "worker",
                inForeground = false,
                compacting = false,
                mainTool = null,
                mainSteps = 0,
                preferredCloneTaskId = "tsk_reg_1",
                translate = ::fakeTranslate,
            ),
        )
    }

    @Test
    fun runningCountAndCloneTrackerExcludeQueuedWaitingDepsTasks() {
        val queuedDeps = (1..8).map { i ->
            BotTask(
                id = "q_$i",
                botId = "forge",
                kind = "worker",
                status = "queued",
                currentAction = "waiting_deps",
                dependsOn = listOf("r_1"),
            )
        }
        val running = listOf(
            BotTask(id = "r_1", botId = "forge", kind = "worker", status = "running"),
            BotTask(id = "r_2", botId = "forge", kind = "worker", status = "running"),
        )
        val mixed = running + queuedDeps

        // 2 running + 8 queued (waiting_deps) MUST report runningCount = 2 (never 10).
        val summary = subBotHeaderSummary(mixed)
        assertEquals(2, summary.runningCount)
        assertEquals(0, summary.blockedCount)
        assertEquals(2, summary.totalLiveCount)

        val queuedOnlySummary = subBotHeaderSummary(queuedDeps)
        assertEquals(0, queuedOnlySummary.runningCount)
        assertEquals(0, queuedOnlySummary.totalLiveCount)

        val tracker = CloneActivityTracker()
        tracker.syncTasksForBot("forge", queuedDeps)
        assertEquals(0, tracker.activeCloneCount("forge"))
        assertFalse(tracker.isBotActive("forge"))

        tracker.syncTasksForBot("forge", mixed)
        assertEquals(2, tracker.activeCloneCount("forge"))
        assertTrue(tracker.isBotActive("forge"))
        assertEquals(
            BotActivityNotificationPlan.Update("2 sub-bots working", 0, showInterruptAction = false),
            tracker.resolveNotificationPlan(
                botId = "forge",
                inForeground = false,
                compacting = false,
                mainTool = null,
                mainSteps = 0,
                translate = ::fakeTranslate,
            ),
        )

        val queuedRipple = ai.pebble.android.data.Ripple(
            id = "rpl_dep",
            botId = "forge",
            title = "Dep Ripple",
            status = "active",
            activeCount = 0,
            waitingDepsCount = 8,
        )
        assertFalse(
            ai.pebble.android.ui.chat.isRippleIdle(
                queuedRipple,
                listOf(queuedDeps.first().copy(rippleId = "rpl_dep")),
            ),
        )
        assertFalse(ai.pebble.android.ui.chat.isRippleIdle(queuedRipple, emptyList()))

        val rippleMembers = listOf(
            BotTask(id = "rw1", botId = "forge", kind = "worker", role = "worker", status = "running"),
            BotTask(id = "rw2", botId = "forge", kind = "worker", role = "worker", status = "running", stalledAt = "2027-01-01T01:40:00Z"),
            BotTask(id = "rw3", botId = "forge", kind = "worker", role = "worker", status = "queued", currentAction = "waiting_deps", dependsOn = listOf("rw1")),
            BotTask(id = "rr1", botId = "forge", kind = "worker", role = "reviewer", status = "queued", currentAction = "waiting_deps", dependsOn = listOf("rw1")),
        )
        val rippleSummary = ai.pebble.android.ui.desktop.summarizeRippleMembers(rippleMembers)
        assertEquals(1, rippleSummary.runningAnyCount)
        assertEquals(0, rippleSummary.runningReviewsCount)
        assertEquals(listOf("rw2"), rippleSummary.blockedMembers.map { it.id })
    }
}
