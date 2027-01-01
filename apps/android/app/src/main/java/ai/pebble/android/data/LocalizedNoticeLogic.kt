package ai.pebble.android.data

import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull

private val API_ERROR_CODE_I18N: Map<String, String> = mapOf(
    "hub_draining" to "apiErrHubDraining",
    "bot_not_found" to "apiErrBotNotFound",
    "bot_queue_full" to "apiErrBotQueueFull",
    "task_not_found" to "apiErrTaskNotFound",
    "ripple_not_found" to "apiErrRippleNotFound",
    "routine_not_found" to "apiErrRoutineNotFound",
    "routine_already_running" to "apiErrRoutineAlreadyRunning",
    "node_offline" to "apiErrNodeOffline",
    "target_device_offline" to "apiErrTargetDeviceOffline",
    "remote_task_unavailable" to "apiErrRemoteTaskUnavailable",
    "remote_control_unavailable" to "apiErrRemoteControlUnavailable",
    "attachment_expired" to "apiErrAttachmentExpired",
    "forbidden" to "apiErrForbidden",
    "peer_unreachable" to "apiErrPeerUnreachable",
    "secret_origin_unavailable" to "apiErrSecretOriginUnavailable",
    "worktree_unlanded_changes" to "apiErrWorktreeUnlanded",
    "land_conflict" to "apiErrLandConflict",
    "warm_route_ambiguous" to "apiErrWarmRouteAmbiguous",
    "harness_auto_install_unsupported" to "apiErrHarnessAutoInstallUnsupported",
    "webhook_secret_required" to "apiErrWebhookSecretRequired",
    "message_required" to "apiErrMessageRequired",
    "invalid_client_msg_id" to "apiErrInvalidClientMsgId",
    "project_not_found" to "apiErrProjectNotFound",
    "project_exists" to "apiErrProjectExists",
    "repo_busy" to "apiErrRepoBusy",
    "payload_too_large" to "apiErrPayloadTooLarge",
    "message_too_large" to "messageTooLarge",
    "update_approval_superseded" to "apiErrUpdateApprovalSuperseded",
    "update_approval_timeout" to "apiErrUpdateApprovalExpired",
    "update_approval_cancelled" to "apiErrUpdateApprovalCancelled",
    "update_human_only" to "apiErrUpdateHumanOnly",
)

fun apiErrorCodeToI18nKey(code: String?): String? {
    val norm = code.orEmpty().trim().lowercase()
    if (norm.isEmpty()) return null
    return API_ERROR_CODE_I18N[norm]
}

private fun asciiLower(ch: Char): Char = if (ch in 'A'..'Z') (ch.code + 32).toChar() else ch

private val RE_SESSION_RESET = Regex("""^Session reset \(previous:\s*([^)]+)\)\.\s*Workspace (?:and|&) memory/ (?:are )?preserved\.?$""", RegexOption.IGNORE_CASE)
private val RE_SESSION_CLEARED = Regex("""^Session cleared \(previous:\s*([^)]+)\)\.\s*No handoff carried forward\.?$""", RegexOption.IGNORE_CASE)
private val RE_SESSION_ERR_ARCHIVED = Regex("""^Session error detected;\s*archived previous session \(([^)]+)\) and retrying in a new session\.?$""", RegexOption.IGNORE_CASE)
private val RE_HARNESS_SWITCHED_FROM = Regex("""^Switched harness from ([^\s]+) to ([^\s]+) \(continuing session ([^)]+)\)\.?$""", RegexOption.IGNORE_CASE)
private val RE_HARNESS_SWITCHED_TO = Regex("""^Switched harness to ([^\s]+) \(continuing session ([^)]+)\)\.?$""", RegexOption.IGNORE_CASE)
private val RE_MODE_SWITCHED = Regex("""^Switched (.+) permission mode to ([^\s.]+)\.?$""", RegexOption.IGNORE_CASE)
private val RE_APPROVAL_SESSION = Regex("""^Always allowed for this session:\s*(.+)$""", RegexOption.IGNORE_CASE)
private val RE_APPROVAL_ALLOWED = Regex("""^Approved\s+([^:]+?)(?::\s*(.+))?$""", RegexOption.IGNORE_CASE)
private val RE_APPROVAL_REJECTED = Regex("""^Rejected\s+([^:(]+?)(?::\s*(.+?))?(?:\s*\(([^)]+)\))?$""", RegexOption.IGNORE_CASE)
private val RE_BG_TASK_ONE = Regex("""^Background task "(.+)" completed\.\s*Open the task card to view full details\.?$""", RegexOption.IGNORE_CASE)
private val RE_BG_TASK_MANY = Regex("""^(\d+) background tasks completed \((.+)\)\.\s*Open task details to view full output\.?$""", RegexOption.IGNORE_CASE)

private val RE_AUTO_STOPPED_SILENT = Regex("""^Auto-stopped after ([^\s]+) with no progress(?:\s*\(last action:\s*([^)]+)\))?$""", RegexOption.IGNORE_CASE)
private val RE_HOST_OFFLINE_ERR = Regex("""^Origin/execution host "([^"]+)" went offline""", RegexOption.IGNORE_CASE)
private val RE_HOST_OFFLINE_SUMMARY = Regex("""^Interrupted when host ([^\s(]+) went offline(?:\s*\(may have unlanded worktree changes(?: on branch ([^)]+))?\))?""", RegexOption.IGNORE_CASE)
private val RE_DEP_OFFLINE = Regex("""^Paused waiting on offline-interrupted upstream ([^\s(]+)\s*\(([^)]+)\)""", RegexOption.IGNORE_CASE)
private val RE_DEP_FAILED = Regex("""^dependency (?:(@[^\s]+)\s*\([^)]+\)|task ([^\s]+)) failed\b""", RegexOption.IGNORE_CASE)
private val RE_DEP_CANCELLED = Regex("""^dependency (?:(@[^\s]+)\s*\([^)]+\)|task ([^\s]+)) cancelled\b""", RegexOption.IGNORE_CASE)
private val RE_DEP_NOT_FOUND = Regex("""^dependency task ([^\s]+) not found\b""", RegexOption.IGNORE_CASE)

fun formatLocalizedNotice(
    notice: LocalizedNotice?,
    fallbackText: String,
    t: (String, Map<String, Any>) -> String,
): String {
    if (notice != null && notice.code.isNotBlank()) {
        val p = notice.params.orEmpty()
        when (notice.code.trim()) {
            "session_reset" -> return t("noticeSessionReset", mapOf("sessionId" to p["sessionId"].orEmpty()))
            "session_reset_none" -> return t("noticeSessionResetNone", emptyMap())
            "session_cleared" -> return t("noticeSessionCleared", mapOf("sessionId" to p["sessionId"].orEmpty()))
            "session_cleared_none" -> return t("noticeSessionClearedNone", emptyMap())
            "session_error_archived" -> return t("noticeSessionErrorArchived", mapOf("sessionId" to p["sessionId"].orEmpty()))
            "turn_stopped" -> return t("noticeTurnStopped", emptyMap())
            "no_response" -> return t("noticeNoResponse", emptyMap())
            "execution_interrupted_shutdown" -> return t("noticeExecutionInterruptedShutdown", emptyMap())
            "harness_switched" -> {
                val from = p["from"].orEmpty()
                return if (from.isNotEmpty()) {
                    t("noticeHarnessSwitched", mapOf("from" to from, "to" to p["to"].orEmpty(), "sessionId" to p["sessionId"].orEmpty()))
                } else {
                    t("noticeHarnessSwitchedTo", mapOf("to" to p["to"].orEmpty(), "sessionId" to p["sessionId"].orEmpty()))
                }
            }
            "mode_switched" -> return t("noticeModeSwitched", mapOf("name" to p["name"].orEmpty(), "mode" to p["mode"].orEmpty()))
            "approval_allowed_once" -> {
                val summary = p["summary"].orEmpty()
                return if (summary.isNotEmpty()) {
                    t("noticeApprovalAllowedOnceSummary", mapOf("tool" to p["tool"].orEmpty(), "summary" to summary))
                } else {
                    t("noticeApprovalAllowedOnce", mapOf("tool" to p["tool"].orEmpty()))
                }
            }
            "approval_allowed_session" -> return t("noticeApprovalAllowedSession", mapOf("tool" to p["tool"].orEmpty()))
            "approval_rejected" -> {
                val reason = p["reason"].orEmpty()
                if (reason.isNotEmpty()) return t("noticeApprovalRejectedReason", mapOf("tool" to p["tool"].orEmpty(), "reason" to reason))
                val summary = p["summary"].orEmpty()
                if (summary.isNotEmpty()) return t("noticeApprovalRejectedSummary", mapOf("tool" to p["tool"].orEmpty(), "summary" to summary))
                return t("noticeApprovalRejected", mapOf("tool" to p["tool"].orEmpty()))
            }
            "update_approval_superseded" -> return t("updateNoticeSuperseded", emptyMap())
            "update_approval_expired" -> return t("updateNoticeExpired", emptyMap())
            "update_approval_cancelled" -> return t("updateNoticeCancelled", emptyMap())
            "update_apply_cancelled" -> return t("updateNoticeApplyCancelled", emptyMap())
            "background_tasks_completed" -> {
                val count = p["count"].orEmpty()
                return if (count.isEmpty() || count == "1") {
                    t("noticeBackgroundTaskCompletedOne", mapOf("labels" to p["labels"].orEmpty()))
                } else {
                    t("noticeBackgroundTasksCompletedMany", mapOf("count" to count, "labels" to p["labels"].orEmpty()))
                }
            }
            "task_failed" -> {
                val detail = p["detail"].orEmpty()
                return if (detail.isEmpty()) t("chatErrorTaskFailedTitle", emptyMap()) else t("chatErrorTaskFailed", mapOf("summary" to detail))
            }
            "task_cancelled" -> {
                val detail = p["detail"].orEmpty()
                return if (detail.isEmpty()) t("chatErrorTaskCancelledTitle", emptyMap()) else t("chatErrorTaskCancelled", mapOf("summary" to detail))
            }
            "routine_failed" -> {
                val name = p["name"].orEmpty()
                if (name.isNotEmpty()) {
                    val detail = p["detail"].orEmpty()
                    return if (detail.isEmpty()) t("chatErrorRoutineFailedTitle", mapOf("name" to name)) else t("chatErrorRoutineFailed", mapOf("name" to name, "summary" to detail))
                }
            }
        }
    }
    val raw = fallbackText.trim()
    if (raw.isEmpty()) return ""
    when (raw) {
        "Stopped" -> return t("noticeTurnStopped", emptyMap())
        "No response returned." -> return t("noticeNoResponse", emptyMap())
        "No active session to reset." -> return t("noticeSessionResetNone", emptyMap())
        "No active session to clear." -> return t("noticeSessionClearedNone", emptyMap())
        "Execution failed: interrupted by hub shutdown", "interrupted by hub shutdown" -> return t("noticeExecutionInterruptedShutdown", emptyMap())
    }
    when (asciiLower(raw[0])) {
        's' -> {
            if (raw.startsWith("Session ", ignoreCase = true)) {
                if (raw.startsWith("Session reset", ignoreCase = true)) {
                    RE_SESSION_RESET.matchEntire(raw)?.let { return t("noticeSessionReset", mapOf("sessionId" to it.groupValues[1].trim())) }
                } else if (raw.startsWith("Session cleared", ignoreCase = true)) {
                    RE_SESSION_CLEARED.matchEntire(raw)?.let { return t("noticeSessionCleared", mapOf("sessionId" to it.groupValues[1].trim())) }
                } else if (raw.startsWith("Session error detected;", ignoreCase = true)) {
                    RE_SESSION_ERR_ARCHIVED.matchEntire(raw)?.let { return t("noticeSessionErrorArchived", mapOf("sessionId" to it.groupValues[1].trim())) }
                }
            } else if (raw.startsWith("Switched ", ignoreCase = true)) {
                if (raw.startsWith("Switched harness from ", ignoreCase = true)) {
                    RE_HARNESS_SWITCHED_FROM.matchEntire(raw)?.let { return t("noticeHarnessSwitched", mapOf("from" to it.groupValues[1], "to" to it.groupValues[2], "sessionId" to it.groupValues[3].trim())) }
                } else if (raw.startsWith("Switched harness to ", ignoreCase = true)) {
                    RE_HARNESS_SWITCHED_TO.matchEntire(raw)?.let { return t("noticeHarnessSwitchedTo", mapOf("to" to it.groupValues[1], "sessionId" to it.groupValues[2].trim())) }
                }
                RE_MODE_SWITCHED.matchEntire(raw)?.let { return t("noticeModeSwitched", mapOf("name" to it.groupValues[1].trim(), "mode" to it.groupValues[2].trim())) }
            }
        }
        'a' -> {
            if (raw.startsWith("Always allowed for this session:", ignoreCase = true)) {
                RE_APPROVAL_SESSION.matchEntire(raw)?.let { return t("noticeApprovalAllowedSession", mapOf("tool" to it.groupValues[1].trim())) }
            } else if (raw.startsWith("Approved", ignoreCase = true)) {
                RE_APPROVAL_ALLOWED.matchEntire(raw)?.let { m ->
                    val sum = m.groupValues[2].trim()
                    return if (sum.isEmpty()) t("noticeApprovalAllowedOnce", mapOf("tool" to m.groupValues[1].trim()))
                    else t("noticeApprovalAllowedOnceSummary", mapOf("tool" to m.groupValues[1].trim(), "summary" to sum))
                }
            }
        }
        'r' -> {
            if (raw.startsWith("Rejected", ignoreCase = true)) {
                RE_APPROVAL_REJECTED.matchEntire(raw)?.let { m ->
                    val tool = m.groupValues[1].trim()
                    val sum = m.groupValues[2].trim()
                    val reason = m.groupValues[3].trim()
                    if (reason.isNotEmpty()) return t("noticeApprovalRejectedReason", mapOf("tool" to tool, "reason" to reason))
                    if (sum.isNotEmpty()) return t("noticeApprovalRejectedSummary", mapOf("tool" to tool, "summary" to sum))
                    return t("noticeApprovalRejected", mapOf("tool" to tool))
                }
            }
        }
        'b' -> {
            if (raw.startsWith("Background task \"", ignoreCase = true)) {
                RE_BG_TASK_ONE.matchEntire(raw)?.let { return t("noticeBackgroundTaskCompletedOne", mapOf("labels" to it.groupValues[1].trim())) }
            }
        }
        in '0'..'9' -> {
            RE_BG_TASK_MANY.matchEntire(raw)?.let { return t("noticeBackgroundTasksCompletedMany", mapOf("count" to it.groupValues[1], "labels" to it.groupValues[2].trim())) }
        }
    }
    return fallbackText
}

fun formatTaskReasonCode(
    code: String?,
    params: Map<String, String>?,
    t: (String, Map<String, Any>) -> String,
): String? {
    val norm = code.orEmpty().trim()
    if (norm.isEmpty()) return null
    val p = params.orEmpty()
    return when (norm) {
        "waiting_deps" -> t("taskReasonWaitingDeps", emptyMap())
        "waiting_dep_offline" -> {
            val host = p["host"].orEmpty()
            val up = p["upstream"].orEmpty().ifEmpty { p["taskId"].orEmpty() }
            if (host.isNotEmpty()) t("taskReasonWaitingDepOfflineHost", mapOf("upstream" to up, "host" to host))
            else t("taskReasonWaitingDepOffline", mapOf("upstream" to up))
        }
        "host_offline" -> {
            val branch = p["branch"].orEmpty()
            val host = p["host"].orEmpty()
            if (branch.isNotEmpty()) t("taskReasonHostOfflineBranch", mapOf("host" to host, "branch" to branch))
            else t("taskReasonHostOffline", mapOf("host" to host))
        }
        "cluster_restart_reconcile" -> t("taskReasonClusterRestartReconcile", emptyMap())
        "quota_paused" -> {
            val model = p["model"].orEmpty().ifEmpty { p["harness"].orEmpty() }
            if (model.isNotEmpty()) t("taskReasonQuotaPausedModel", mapOf("model" to model))
            else t("taskReasonQuotaPaused", emptyMap())
        }
        "cancelled_by_user" -> t("taskReasonCancelledByUser", emptyMap())
        "cancelled_stalled" -> t("taskReasonCancelledStalled", emptyMap())
        "auto_stopped_silent" -> {
            val act = p["action"].orEmpty()
            val dur = p["duration"].orEmpty()
            if (act.isNotEmpty()) t("taskReasonAutoStoppedSilentAction", mapOf("duration" to dur, "action" to act))
            else t("taskReasonAutoStoppedSilent", mapOf("duration" to dur))
        }
        "fenced_orphan" -> t("taskReasonFencedOrphan", emptyMap())
        "dep_failed" -> t("taskReasonDepFailed", mapOf("dep" to p["dep"].orEmpty().ifEmpty { p["taskId"].orEmpty() }))
        "dep_cancelled" -> t("taskReasonDepCancelled", mapOf("dep" to p["dep"].orEmpty().ifEmpty { p["taskId"].orEmpty() }))
        "dep_not_found" -> t("taskReasonDepNotFound", mapOf("taskId" to p["taskId"].orEmpty()))
        "interrupted_shutdown" -> t("taskReasonInterruptedShutdown", emptyMap())
        else -> null
    }
}

fun localizeTaskReasonText(
    rawText: String?,
    t: (String, Map<String, Any>) -> String,
): String {
    val raw = rawText.orEmpty().trim()
    if (raw.isEmpty()) return ""
    when (raw) {
        "Cancelled by user" -> return t("taskReasonCancelledByUser", emptyMap())
        "Cancelled by user (suspected stalled)" -> return t("taskReasonCancelledStalled", emptyMap())
        "task runner fenced out without an active replacement runner" -> return t("taskReasonFencedOrphan", emptyMap())
        "interrupted by hub shutdown" -> return t("taskReasonInterruptedShutdown", emptyMap())
    }
    when (asciiLower(raw[0])) {
        'a' -> {
            if (raw.startsWith("Auto-stopped after ", ignoreCase = true)) {
                RE_AUTO_STOPPED_SILENT.matchEntire(raw)?.let { m ->
                    val act = m.groupValues[2].trim()
                    return if (act.isEmpty()) t("taskReasonAutoStoppedSilent", mapOf("duration" to m.groupValues[1]))
                    else t("taskReasonAutoStoppedSilentAction", mapOf("duration" to m.groupValues[1], "action" to act))
                }
            }
        }
        'n' -> {
            if (raw.startsWith("node restarted in cluster; paused for cluster sync reconciliation", ignoreCase = true)) {
                val prefix = t("taskReasonClusterRestartReconcile", emptyMap())
                val sep = raw.indexOf(" · ")
                return if (sep >= 0) "$prefix${raw.substring(sep)}" else prefix
            }
        }
        'o' -> {
            if (raw.startsWith("Origin/execution host \"", ignoreCase = true)) {
                RE_HOST_OFFLINE_ERR.find(raw)?.let { return t("taskReasonHostOffline", mapOf("host" to it.groupValues[1])) }
            }
        }
        'i' -> {
            if (raw.startsWith("Interrupted when host ", ignoreCase = true)) {
                RE_HOST_OFFLINE_SUMMARY.find(raw)?.let { m ->
                    val br = m.groupValues[2].trim()
                    val prefix = if (br.isEmpty()) t("taskReasonHostOffline", mapOf("host" to m.groupValues[1]))
                    else t("taskReasonHostOfflineBranch", mapOf("host" to m.groupValues[1], "branch" to br))
                    val sep = raw.indexOf(" · ")
                    return if (sep >= 0) "$prefix${raw.substring(sep)}" else prefix
                }
            }
        }
        'p' -> {
            if (raw.startsWith("Paused waiting on offline-interrupted upstream ", ignoreCase = true)) {
                RE_DEP_OFFLINE.find(raw)?.let { m ->
                    val inner = m.groupValues[2]
                    val onIdx = inner.indexOf(" on ")
                    return if (onIdx >= 0) {
                        t("taskReasonWaitingDepOfflineHost", mapOf("upstream" to m.groupValues[1], "host" to inner.substring(onIdx + 4).trim()))
                    } else {
                        t("taskReasonWaitingDepOffline", mapOf("upstream" to m.groupValues[1]))
                    }
                }
            }
        }
        'd' -> {
            if (raw.startsWith("dependency ", ignoreCase = true)) {
                RE_DEP_FAILED.find(raw)?.let { return t("taskReasonDepFailed", mapOf("dep" to it.groupValues[1].ifEmpty { it.groupValues[2] })) }
                RE_DEP_CANCELLED.find(raw)?.let { return t("taskReasonDepCancelled", mapOf("dep" to it.groupValues[1].ifEmpty { it.groupValues[2] })) }
                RE_DEP_NOT_FOUND.find(raw)?.let { return t("taskReasonDepNotFound", mapOf("taskId" to it.groupValues[1])) }
            }
        }
    }
    return raw
}

fun formatTaskStatusReason(
    statusReason: LocalizedNotice?,
    fallbackText: String?,
    t: (String, Map<String, Any>) -> String,
): String {
    if (statusReason != null && statusReason.code.isNotBlank()) {
        formatTaskReasonCode(statusReason.code, statusReason.params, t)?.let { return it }
    }
    return localizeTaskReasonText(fallbackText, t)
}

fun localizeTaskApprovalDecision(decision: String?, t: (String, Map<String, Any>) -> String): String =
    when (decision.orEmpty().trim()) {
        "allow_once" -> t("taskApprovalDecisionAllowOnce", emptyMap())
        "allow_always" -> t("taskApprovalDecisionAllowAlways", emptyMap())
        "reject" -> t("taskApprovalDecisionReject", emptyMap())
        else -> decision.orEmpty().trim()
    }

fun localizeTaskTakeoverState(state: String?, t: (String, Map<String, Any>) -> String): String =
    when (state.orEmpty().trim().lowercase()) {
        "requested", "pending", "" -> t("taskTakeoverStateRequested", emptyMap())
        "resolved", "completed" -> t("taskTakeoverStateResolved", emptyMap())
        "cancelled", "dismissed" -> t("taskTakeoverStateCancelled", emptyMap())
        "revoked" -> t("taskTakeoverStateRevoked", emptyMap())
        else -> state.orEmpty().trim()
    }

fun extractReasonParamsFromJson(payload: JsonElement?): Map<String, String>? {
    val rp = (payload as? JsonObject)?.get("reasonParams") as? JsonObject ?: return null
    val out = LinkedHashMap<String, String>()
    for ((k, v) in rp) {
        val sv = (v as? JsonPrimitive)?.contentOrNull
        if (!sv.isNullOrEmpty()) out[k] = sv
    }
    return out.ifEmpty { null }
}

fun formatTaskEventNoticePayload(payload: JsonElement?, t: (String, Map<String, Any>) -> String): String {
    val obj = payload as? JsonObject ?: return t("taskEventNotice", emptyMap())
    fun field(k: String): String = (obj[k] as? JsonPrimitive)?.contentOrNull.orEmpty().trim()
    val kind = field("kind").ifEmpty { field("action") }.ifEmpty { field("code") }
    if (kind == "delivery_guardrail") {
        val from = field("requestedDelivery")
        val to = field("effectiveDelivery")
        if (from.isNotEmpty() && to.isNotEmpty()) return t("taskEventDeliveryGuardrail", mapOf("from" to from, "to" to to))
    }
    if (kind == "worktree_takeover") {
        val br = field("branch")
        if (br.isNotEmpty()) return t("taskEventWorktreeTakeover", mapOf("branch" to br))
    }
    val msg = field("message").ifEmpty { field("warning") }
    return if (msg.isNotEmpty()) "${t("taskEventNotice", emptyMap())}: $msg" else t("taskEventNotice", emptyMap())
}
