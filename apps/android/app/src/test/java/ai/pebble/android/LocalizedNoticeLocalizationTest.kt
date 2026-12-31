package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubException
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LocalizedNotice
import ai.pebble.android.data.TextResp
import ai.pebble.android.data.apiErrorCodeToI18nKey
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatLocalizedNotice
import ai.pebble.android.data.formatTaskEventNoticePayload
import ai.pebble.android.data.formatTaskReasonCode
import ai.pebble.android.data.formatTaskStatusReason
import ai.pebble.android.data.localizeTaskApprovalDecision
import ai.pebble.android.data.localizeTaskReasonText
import ai.pebble.android.data.localizeTaskTakeoverState
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.formatChatErrorPill
import ai.pebble.android.ui.chat.formatChatErrorTitle
import ai.pebble.android.ui.chat.parseChatError
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class LocalizedNoticeLocalizationTest {
    private val originalLang = L.lang

    @After
    fun restoreLang() {
        L.lang = originalLang
    }

    private fun tVars(): (String, Map<String, Any>) -> String = { k, vars ->
        if (vars.isEmpty()) L.t(k) else L.t(k, vars)
    }

    @Test
    fun decodesStructuredNoticeAndStatusReasonAcrossModels() {
        val msg = HubJson.decodeFromString<ChatMessage>(
            """{"id":"m1","botId":"alpha","role":"system","from":"system","text":"Session reset (previous: ses_9). Workspace and memory/ preserved.","notice":{"code":"session_reset","params":{"sessionId":"ses_9"}}}"""
        )
        assertEquals("session_reset", msg.notice?.code)
        assertEquals("ses_9", msg.notice?.params?.get("sessionId"))

        val task = HubJson.decodeFromString<BotTask>(
            """{"id":"tsk_1","botId":"alpha","kind":"worker","prompt":"run","status":"queued","currentAction":"waiting_deps","statusReason":{"code":"waiting_deps"}}"""
        )
        assertTrue(task.isWaitingOnDeps)
        assertEquals("waiting_deps", task.statusReason?.code)

        val resp = HubJson.decodeFromString<TextResp>(
            """{"text":"No active session to reset.","notice":{"code":"session_reset_none"}}"""
        )
        assertEquals("session_reset_none", resp.notice?.code)
    }

    @Test
    fun localizesApiErrorsNoticesTaskReasonsAndChatErrorsInZhCN() {
        L.lang = "zh-CN"
        val t = tVars()

        assertEquals("apiErrBotQueueFull", apiErrorCodeToI18nKey("bot_queue_full"))
        assertEquals(L.t("apiErrHubDraining"), errText(HubException("draining", status = 503, code = "hub_draining"), L.t("opFailed")))
        assertEquals(L.t("apiErrBotNotFound"), errText(HubException("not found", status = 404, code = "bot_not_found"), L.t("opFailed")))

        assertEquals(
            L.t("noticeSessionReset", mapOf("sessionId" to "ses_9")),
            formatLocalizedNotice(LocalizedNotice("session_reset", mapOf("sessionId" to "ses_9")), "fallback", t),
        )
        assertEquals(L.t("noticeTurnStopped"), formatLocalizedNotice(null, "Stopped", t))
        assertEquals(L.t("noticeNoResponse"), formatLocalizedNotice(null, "No response returned.", t))
        assertEquals(
            L.t("noticeSessionCleared", mapOf("sessionId" to "ses_7")),
            formatLocalizedNotice(null, "Session cleared (previous: ses_7). No handoff carried forward.", t),
        )

        assertEquals(
            L.t("taskReasonHostOfflineBranch", mapOf("host" to "mac-mini", "branch" to "feat/z")),
            formatTaskStatusReason(LocalizedNotice("host_offline", mapOf("host" to "mac-mini", "branch" to "feat/z")), null, t),
        )
        assertEquals(
            L.t("taskReasonAutoStoppedSilentAction", mapOf("duration" to "30m", "action" to "bash")),
            formatTaskReasonCode("auto_stopped_silent", mapOf("duration" to "30m", "action" to "bash"), t),
        )
        assertEquals(L.t("taskReasonCancelledByUser"), localizeTaskReasonText("Cancelled by user", t))
        assertEquals(L.t("taskApprovalDecisionAllowAlways"), localizeTaskApprovalDecision("allow_always", t))
        assertEquals(L.t("taskTakeoverStateRevoked"), localizeTaskTakeoverState("revoked", t))
        assertEquals(
            L.t("taskEventDeliveryGuardrail", mapOf("from" to "silent", "to" to "wake")),
            formatTaskEventNoticePayload(buildJsonObject {
                put("kind", "delivery_guardrail")
                put("requestedDelivery", "silent")
                put("effectiveDelivery", "wake")
            }, t),
        )

        val parsed = parseChatError("Task failed: task runner fenced out without an active replacement runner")
        assertEquals("failed", parsed.taskKind)
        assertEquals(L.t("chatErrorTaskFailedTitle"), formatChatErrorTitle(parsed, t))
        assertEquals(
            L.t("chatErrorTaskFailed", mapOf("summary" to L.t("taskReasonFencedOrphan"))),
            formatChatErrorPill(parsed, t),
        )

        val shutdownParsed = parseChatError("Execution failed: interrupted by hub shutdown")
        assertTrue(shutdownParsed.interruptedShutdown)
        assertEquals(L.t("chatErrorInterruptedShutdown"), formatChatErrorPill(shutdownParsed, t))
    }

    @Test
    fun allNineLocalesResolveAllStructuredKeys() {
        val keys = listOf(
            "apiErrHubDraining",
            "apiErrBotQueueFull",
            "noticeSessionReset",
            "noticeSessionResetNone",
            "noticeSessionCleared",
            "noticeTurnStopped",
            "noticeNoResponse",
            "chatErrorTaskFailedTitle",
            "chatErrorTaskCancelledTitle",
            "chatErrorInterruptedShutdown",
            "taskStatus_waiting_deps",
            "taskReasonWaitingDeps",
            "taskReasonHostOffline",
            "taskReasonQuotaPaused",
            "taskReasonCancelledByUser",
            "taskReasonFencedOrphan",
            "taskEventNotice",
            "taskApprovalDecisionAllowOnce",
            "taskTakeoverStateRequested",
        )
        for (loc in L.supportedLangs) {
            L.lang = loc
            for (k in keys) {
                val resolved = L.t(k)
                assertTrue("empty value for $k in $loc", resolved.isNotBlank())
                assertNotEquals("missing key $k in $loc", k, resolved)
            }
        }
    }
}
