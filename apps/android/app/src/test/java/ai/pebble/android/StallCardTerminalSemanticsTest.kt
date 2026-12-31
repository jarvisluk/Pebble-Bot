package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.ChatCardField
import ai.pebble.android.data.HubJson
import ai.pebble.android.ui.chat.TaskCardTerminalOutcome
import ai.pebble.android.ui.chat.TaskCardTerminalTone
import ai.pebble.android.ui.chat.androidLocaleForPebbleLang
import ai.pebble.android.ui.chat.resolveCardTaskLabel
import ai.pebble.android.ui.chat.resolveTaskCardTerminalDetail
import ai.pebble.android.ui.chat.resolveTaskCardTerminalOutcome
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class StallCardTerminalSemanticsTest {

    @Test
    fun decodesChatCardResolvedReasonAndBotTaskStallAlert() {
        val cardJson = """
            {
              "id": "card_stall_1",
              "kind": "confirm",
              "code": "task_stalled",
              "badge": "May be stalled",
              "title": "Sub-bot has no new progress",
              "status": "dismissed",
              "resolvedActionId": "resumed",
              "resolvedLabel": "Resumed",
              "resolvedReason": "resumed",
              "resultSummary": "Task resumed progress (git status)",
              "taskId": "tsk_100",
              "taskTitle": "Audit database migration indexes"
            }
        """.trimIndent()
        val card = HubJson.decodeFromString<ChatCard>(cardJson)
        assertEquals("resumed", card.resolvedReason)
        assertEquals("resumed", card.resolvedActionId)
        assertEquals("Audit database migration indexes", card.taskTitle)
        assertEquals("Task resumed progress (git status)", card.resultSummary)

        val legacyCardJson = """
            {
              "id": "card_legacy_1",
              "kind": "confirm",
              "code": "task_stalled",
              "title": "Sub-bot has no new progress",
              "status": "dismissed",
              "resolvedActionId": "auto_stopped",
              "resolvedLabel": "Auto-stopped",
              "fields": [{"label": "Task", "value": "Legacy Build Job"}]
            }
        """.trimIndent()
        val legacyCard = HubJson.decodeFromString<ChatCard>(legacyCardJson)
        assertNull(legacyCard.resolvedReason)
        assertNull(legacyCard.taskTitle)
        assertEquals("Legacy Build Job", resolveCardTaskLabel(legacyCard))
        assertEquals(TaskCardTerminalOutcome.AUTO_ABORTED, resolveTaskCardTerminalOutcome(legacyCard))

        val taskJson = """
            {
              "id": "tsk_100",
              "botId": "dev",
              "kind": "worker",
              "title": "Audit database migration indexes",
              "status": "running",
              "stallAlert": {
                "cardId": "card_stall_1",
                "status": "dismissed",
                "reason": "resumed",
                "label": "Resumed",
                "summary": "Task resumed progress (git status)",
                "taskTitle": "Audit database migration indexes",
                "createdAt": "2026-12-31T06:00:00Z",
                "resolvedAt": "2026-12-31T06:12:00Z"
              }
            }
        """.trimIndent()
        val task = HubJson.decodeFromString<BotTask>(taskJson)
        assertEquals("card_stall_1", task.stallAlert?.cardId)
        assertEquals("dismissed", task.stallAlert?.status)
        assertEquals("resumed", task.stallAlert?.reason)
        assertEquals("Audit database migration indexes", task.stallAlert?.taskTitle)
        assertEquals("Task resumed progress (git status)", task.stallAlert?.summary)
    }

    @Test
    fun mapsAllStructuredTerminalReasonsToDistinctOutcomesAndTones() {
        fun stalledCard(
            status: String,
            resolvedReason: String? = null,
            resolvedActionId: String? = null,
            resolvedLabel: String? = null,
            resultSummary: String? = null,
        ) = ChatCard(
            id = "c1",
            kind = "confirm",
            code = "task_stalled",
            title = "Sub-bot has no new progress",
            status = status,
            resolvedReason = resolvedReason,
            resolvedActionId = resolvedActionId,
            resolvedLabel = resolvedLabel,
            resultSummary = resultSummary,
            taskId = "tsk_1",
            taskTitle = "Build Release Archive",
        )

        val resumed = resolveTaskCardTerminalOutcome(stalledCard("dismissed", resolvedReason = "resumed"))
        assertEquals(TaskCardTerminalOutcome.RESUMED, resumed)
        assertEquals(R.string.card_task_status_resumed, resumed?.resId)
        assertEquals(TaskCardTerminalTone.POSITIVE, resumed?.tone)

        val completed = resolveTaskCardTerminalOutcome(stalledCard("dismissed", resolvedReason = "completed"))
        assertEquals(TaskCardTerminalOutcome.COMPLETED, completed)
        assertEquals(R.string.card_task_status_completed, completed?.resId)
        assertEquals(TaskCardTerminalTone.POSITIVE, completed?.tone)

        val failed = resolveTaskCardTerminalOutcome(stalledCard("dismissed", resolvedReason = "failed"))
        assertEquals(TaskCardTerminalOutcome.FAILED, failed)
        assertEquals(R.string.card_task_status_failed, failed?.resId)
        assertEquals(TaskCardTerminalTone.DANGER, failed?.tone)

        val autoAborted = resolveTaskCardTerminalOutcome(stalledCard("dismissed", resolvedReason = "auto_aborted"))
        assertEquals(TaskCardTerminalOutcome.AUTO_ABORTED, autoAborted)
        assertEquals(R.string.card_task_status_auto_aborted, autoAborted?.resId)
        assertEquals(TaskCardTerminalTone.DANGER, autoAborted?.tone)

        val keepWaiting = resolveTaskCardTerminalOutcome(stalledCard("confirmed", resolvedReason = "keep_waiting"))
        assertEquals(TaskCardTerminalOutcome.KEEP_WAITING, keepWaiting)
        assertEquals(R.string.card_task_status_keep_waiting, keepWaiting?.resId)
        assertEquals(TaskCardTerminalTone.POSITIVE, keepWaiting?.tone)

        val stopped = resolveTaskCardTerminalOutcome(stalledCard("confirmed", resolvedReason = "stop"))
        assertEquals(TaskCardTerminalOutcome.STOPPED, stopped)
        assertEquals(R.string.card_task_status_stopped, stopped?.resId)
        assertEquals(TaskCardTerminalTone.NEUTRAL, stopped?.tone)

        val redispatched = resolveTaskCardTerminalOutcome(stalledCard("confirmed", resolvedReason = "redispatch"))
        assertEquals(TaskCardTerminalOutcome.REDISPATCHED, redispatched)
        assertEquals(R.string.card_task_status_redispatched, redispatched?.resId)
        assertEquals(TaskCardTerminalTone.POSITIVE, redispatched?.tone)

        val cancelled = resolveTaskCardTerminalOutcome(stalledCard("dismissed", resolvedReason = "cancelled"))
        assertEquals(TaskCardTerminalOutcome.CANCELLED, cancelled)
        assertEquals(R.string.card_task_status_cancelled, cancelled?.resId)
        assertEquals(TaskCardTerminalTone.NEUTRAL, cancelled?.tone)

        assertNull(resolveTaskCardTerminalOutcome(stalledCard("pending")))
        assertNull(resolveTaskCardTerminalOutcome(stalledCard("failed")))
        assertNull(
            resolveTaskCardTerminalOutcome(
                ChatCard(id = "c_other", kind = "confirm", code = "custom_card", title = "Confirm", status = "dismissed"),
            ),
        )
    }

    @Test
    fun supportsLegacyCardsAndRecoveryCardsWithoutResolvedReason() {
        val legacyAutoStopped = ChatCard(
            id = "c_old_auto",
            code = "task_stalled",
            title = "Sub-bot has no new progress",
            status = "dismissed",
            resolvedActionId = "auto_stopped",
            resolvedLabel = "Auto-stopped",
        )
        assertEquals(TaskCardTerminalOutcome.AUTO_ABORTED, resolveTaskCardTerminalOutcome(legacyAutoStopped))

        val legacyResumedBySummary = ChatCard(
            id = "c_old_summary",
            code = "task_stalled",
            title = "Sub-bot has no new progress",
            status = "dismissed",
            resultSummary = "Task resumed producing progress",
        )
        assertEquals(TaskCardTerminalOutcome.RESUMED, resolveTaskCardTerminalOutcome(legacyResumedBySummary))

        val legacyKeepWaitingByLabel = ChatCard(
            id = "c_old_label",
            code = "task_stalled",
            title = "Sub-bot has no new progress",
            status = "confirmed",
            resolvedLabel = "Keep waiting",
        )
        assertEquals(TaskCardTerminalOutcome.KEEP_WAITING, resolveTaskCardTerminalOutcome(legacyKeepWaitingByLabel))

        val recoveryResumed = ChatCard(
            id = "c_rec_1",
            code = "task_recovery_confirm",
            title = "Confirm resuming interrupted task",
            status = "confirmed",
            resolvedActionId = "resume",
        )
        assertEquals(TaskCardTerminalOutcome.RESUMED, resolveTaskCardTerminalOutcome(recoveryResumed))

        val offlineRedispatched = ChatCard(
            id = "c_rec_2",
            code = "task_recovery_offline",
            title = "Interrupted task could not auto-resume",
            status = "confirmed",
            resolvedReason = "redispatch",
        )
        assertEquals(TaskCardTerminalOutcome.REDISPATCHED, resolveTaskCardTerminalOutcome(offlineRedispatched))
    }

    @Test
    fun resolvesTaskAttributionFromTaskTitleFieldsAliasOrTaskId() {
        val withTitle = ChatCard(
            id = "c1",
            code = "task_stalled",
            title = "Sub-bot has no new progress",
            status = "dismissed",
            taskId = "tsk_1",
            taskTitle = "Sync Remote Artifacts",
        )
        assertEquals("Sync Remote Artifacts", resolveCardTaskLabel(withTitle))

        val withAliasAndTitle = withTitle.copy(taskAlias = "builder")
        assertEquals("@builder · Sync Remote Artifacts", resolveCardTaskLabel(withAliasAndTitle))

        val withMatchingAliasTitle = withTitle.copy(taskAlias = "builder", taskTitle = "@builder")
        assertEquals("@builder", resolveCardTaskLabel(withMatchingAliasTitle))

        val legacyFieldOnly = ChatCard(
            id = "c2",
            code = "task_stalled",
            title = "Sub-bot has no new progress",
            status = "dismissed",
            fields = listOf(
                ChatCardField(label = "Task", value = "Compile Android APK"),
                ChatCardField(label = "Silent", value = "12m"),
            ),
        )
        assertEquals("Compile Android APK", resolveCardTaskLabel(legacyFieldOnly))

        val idFallback = ChatCard(
            id = "c3",
            code = "task_stalled",
            title = "Sub-bot has no new progress",
            status = "dismissed",
            taskId = "tsk_fallback_42",
        )
        assertEquals("tsk_fallback_42", resolveCardTaskLabel(idFallback))

        val noAttribution = ChatCard(
            id = "c4",
            code = "task_stalled",
            title = "Sub-bot has no new progress",
            status = "dismissed",
        )
        assertNull(resolveCardTaskLabel(noAttribution))
    }

    @Test
    fun filtersRedundantTerminalSummariesWhilePreservingRecoveryNotes() {
        fun cardWithSummary(summary: String?) = ChatCard(
            id = "c1",
            code = "task_stalled",
            title = "Sub-bot has no new progress",
            status = "dismissed",
            resultSummary = summary,
        )

        assertEquals(
            "Task resumed progress (git status)",
            resolveTaskCardTerminalDetail(cardWithSummary("Task resumed progress (git status)"), "Resumed"),
        )
        assertEquals(
            "Task resumed producing progress",
            resolveTaskCardTerminalDetail(cardWithSummary("Task resumed producing progress"), "Resumed"),
        )
        assertEquals(
            "Task failed: upstream compile failed",
            resolveTaskCardTerminalDetail(cardWithSummary("Task failed: upstream compile failed"), "Failed"),
        )
        assertEquals(
            "Continuing to wait (+20m)",
            resolveTaskCardTerminalDetail(cardWithSummary("Continuing to wait (+20m)"), "Kept waiting"),
        )
        assertEquals(
            "Re-dispatched (tsk_new_2)",
            resolveTaskCardTerminalDetail(cardWithSummary("Re-dispatched (tsk_new_2)"), "Re-dispatched"),
        )
        assertEquals("", resolveTaskCardTerminalDetail(cardWithSummary("Task completed"), "Completed"))
        assertEquals("", resolveTaskCardTerminalDetail(cardWithSummary("Stopped"), "Stopped"))
        assertEquals("", resolveTaskCardTerminalDetail(cardWithSummary("Kept waiting"), "Kept waiting"))
        assertEquals("", resolveTaskCardTerminalDetail(cardWithSummary("Resumed"), "Resumed"))
        assertEquals("", resolveTaskCardTerminalDetail(cardWithSummary(null), "Cancelled"))
    }

    @Test
    fun mapsAllNinePebbleLanguagesToAndroidLocales() {
        assertEquals("en", androidLocaleForPebbleLang("en").language)
        assertEquals("zh", androidLocaleForPebbleLang("zh-CN").language)
        assertEquals("CN", androidLocaleForPebbleLang("zh-CN").country)
        assertEquals("zh", androidLocaleForPebbleLang("zh-TW").language)
        assertEquals("Hant", androidLocaleForPebbleLang("zh-TW").script)
        assertEquals("ja", androidLocaleForPebbleLang("ja").language)
        assertEquals("ko", androidLocaleForPebbleLang("ko").language)
        assertEquals("ru", androidLocaleForPebbleLang("ru").language)
        assertEquals("es", androidLocaleForPebbleLang("es").language)
        assertEquals("fr", androidLocaleForPebbleLang("fr").language)
        assertEquals("de", androidLocaleForPebbleLang("de").language)
    }
}
