package ai.pebble.android.data
import androidx.compose.runtime.Immutable; import kotlinx.serialization.SerialName; import kotlinx.serialization.Serializable; import kotlinx.serialization.json.Json; import kotlinx.serialization.json.JsonArray; import kotlinx.serialization.json.JsonElement; import kotlinx.serialization.json.JsonNull; import kotlinx.serialization.json.JsonObject; import kotlinx.serialization.json.JsonPrimitive; import kotlinx.serialization.json.booleanOrNull; import kotlinx.serialization.json.contentOrNull; import kotlinx.serialization.json.doubleOrNull; import kotlinx.serialization.json.intOrNull; const val CLIENT_PROTOCOL = 2
val HubJson = Json { ignoreUnknownKeys = true; isLenient = true; coerceInputValues = true; explicitNulls = false }
@Immutable @Serializable data class ServerInfo(val protocolVersion: Int = 1, val minClientProtocol: Int? = null, val minNodeProtocol: Int? = null, val minPeerVersion: String? = null, val minNodeVersion: String? = null, val minClientVersion: String? = null, val version: String? = null, val commit: String? = null, val hostId: String? = null, val clientSameHost: Boolean? = null, val capabilities: List<String>? = null)
@Immutable @Serializable data class ModelOptionChoice(val value: String, val label: String? = null)
@Immutable @Serializable data class ModelOptionDescriptor(val id: String, val label: String? = null, val kind: String = "select", val choices: List<ModelOptionChoice>? = null, val options: List<ModelOptionChoice>? = null, val defaultValue: String? = null) {
    val effectiveChoices: List<ModelOptionChoice>
        get() = choices?.takeIf { it.isNotEmpty() } ?: options.orEmpty()
}
@Immutable @Serializable data class SessionContextConfig(val autoRotate: Boolean? = null, val harnessAutoRotate: Map<String, Boolean>? = null, val recentMessages: Int? = null, val minRotateTokens: Int? = null, val seedMaxChars: Int? = null, val fallbackTtlSec: Int? = null, val harnessDefaultTtlSec: Map<String, Int>? = null, val showContextStats: Boolean? = null, val contextWindowTokens: Int? = null, val autoCompactThresholdPct: Int? = null)
@Immutable @Serializable data class SessionRecord(val sessionId: String? = null, val turnCount: Int? = null, val totalCostUsd: Double? = null, val lastCacheReadTokens: Int? = null, val lastCacheWriteTokens: Int? = null, val lastContextTokens: Int? = null, val lastContextWindowTokens: Int? = null, val contextWindowTokens: Int? = null, val lastCacheTouchAt: String? = null, val provider: String? = null, val effectiveTtlSec: Int? = null, val effectiveTtlSource: String? = null, val id: String? = null)
@Immutable @Serializable data class ContextRotationRecord(val id: String = "", val botId: String = "", val oldSessionId: String = "", val newSessionId: String = "", val harness: String = "", val provider: String = "", val model: String = "", val reason: String = "", val ttlSource: String = "", val idleSec: Int = 0, val effectiveTtlSec: Int = 0, val hitProb: Double = 0.0, val prevContextTokens: Int = 0, val seedMessages: Int = 0, val seedChars: Int = 0, val memorySnapshotChars: Int = 0, val estSeedTokens: Int = 0, val actualFirstTurnContextTokens: Int = 0, val savedTokens: Int = 0, val warmHit: Boolean? = null, val recalledAfter: Boolean = false, val createdAt: String = "", val completedAt: String = "")
@Immutable @Serializable data class HarnessCacheEval(val harness: String = "", val firstTurnCount: Int = 0, val avgFirstTurnTokens: Int = 0, val p90FirstTurnTokens: Int = 0, val estBasePromptTokens: Int = 0, val avgFirstTurnDurationMs: Int = 0, val warmTurnCount: Int = 0, val avgCacheHitRate: Double = 0.0, val passiveEvalCount: Int = 0, val passiveHitRate: Double = 0.0, val totalCacheReadTokens: Long = 0, val totalCacheWriteTokens: Long = 0, val startupHealth: String = "no_data", val cacheHealth: String = "no_data", val overallHealth: String = "no_data")
@Immutable @Serializable data class ContextRotationDiagnostic(val code: String = "", val severity: String = "info", val count: Int = 0, val rate: Double = 0.0, val tokens: Int = 0)
@Immutable @Serializable data class ContextStatsSummary(val days: Int = 30, val botId: String = "", val totalCacheHitRate: Double = 0.0, val cacheHitCount: Int = 0, val cacheEvalCount: Int = 0, val rotationCount: Int = 0, val completedRotationCount: Int = 0, val avgFirstTurnContextTokens: Int = 0, val totalSavedTokens: Int = 0, val platformPromptChars: Int = 0, val platformPromptEstTokens: Int = 0, val harnessEvaluations: List<HarnessCacheEval> = emptyList(), val effectiveSavingsRatio: Double = 0.0, val missedColdTurns: Int = 0, val missedColdTokens: Int = 0, val prematureRotationCount: Int = 0, val warmActionCount: Int = 0, val warmTooLateCount: Int = 0, val warmHitRate: Double = 0.0, val postRotationRecallCount: Int = 0, val postRotationRecallRate: Double = 0.0, val negativeSavingsCount: Int = 0, val diagnostics: List<ContextRotationDiagnostic> = emptyList(), val recentRotations: List<ContextRotationRecord> = emptyList())
@Immutable @Serializable data class MessageReplyTo(val messageId: String, val role: String? = null, val senderName: String? = null, val excerpt: String? = null, val quote: String? = null) {
    val displayExcerpt: String
        get() = quote?.trim().takeIf { !it.isNullOrEmpty() } ?: excerpt?.trim().orEmpty()
    fun toBodyMap(): Map<String, Any?> = buildMap { put("messageId", messageId); role?.takeIf { it.isNotBlank() }?.let { put("role", it) }; senderName?.takeIf { it.isNotBlank() }?.let { put("senderName", it) }; excerpt?.takeIf { it.isNotBlank() }?.let { put("excerpt", it) }; quote?.takeIf { it.isNotBlank() }?.let { put("quote", it) } }
}
@Immutable @Serializable data class ForwardedMessageItem(
    val messageId: String? = null,
    val role: String? = null,
    val senderName: String? = null,
    val createdAt: String? = null,
    val text: String? = null,
    val mediaIds: List<String>? = null,
)
@Immutable @Serializable data class MessageForwardedFrom(
    val botId: String,
    val botName: String? = null,
    val messageId: String = "",
    val role: String? = null,
    val senderName: String? = null,
    val createdAt: String? = null,
    val text: String? = null,
    val mediaIds: List<String>? = null,
    val comment: String? = null,
    val hasPayload: Boolean? = null,
    val merged: Boolean? = null,
    val items: List<ForwardedMessageItem>? = null,
) {
    val isMerged: Boolean get() = merged == true || !items.isNullOrEmpty()
}
@Immutable @Serializable data class PendingForwardItem(
    val messageId: String,
    val role: String? = null,
    val senderName: String? = null,
    val createdAt: String? = null,
    val text: String = "",
    val media: List<MessageMedia>? = null,
)
@Immutable @Serializable data class PendingForward(
    val sourceBotId: String,
    val sourceBotName: String,
    val messageId: String,
    val messageIds: List<String>? = null,
    val role: String? = null,
    val senderName: String? = null,
    val createdAt: String? = null,
    val text: String = "",
    val media: List<MessageMedia>? = null,
    val merged: Boolean? = null,
    val items: List<PendingForwardItem>? = null,
) {
    val isMerged: Boolean get() = merged == true || !items.isNullOrEmpty()
}
@Serializable data class ForwardMessageResp(val ok: Boolean? = null, val async: Boolean? = null, val accepted: Boolean? = null, val targetBotId: String? = null, val messageId: String? = null, val clientMsgId: String? = null, val appliedMode: String? = null, val queueItemId: Long? = null, val mediaCount: Int? = null, val deduplicated: Boolean? = null, val forwardedFrom: MessageForwardedFrom? = null)
@Immutable @Serializable data class QueuedItem(val id: Long, val text: String = "", val preview: String? = null, val kind: String? = null, val editable: Boolean? = null, val mode: String = "queue", val priority: Int = 20, val source: String? = null, val fromBotId: String? = null, val createdAt: String? = null, val mediaCount: Int = 0, val replyTo: MessageReplyTo? = null, val forwardedFrom: MessageForwardedFrom? = null, val clientMsgId: String? = null, val status: String? = null) {
    val resolvedKind: String
        get() {
            val explicit = kind?.trim()?.lowercase().orEmpty(); if (explicit.isNotEmpty()) return explicit; if (!fromBotId.isNullOrBlank()) return "bot"; val src = source?.trim()?.lowercase().orEmpty()
            return when {
                src.startsWith("bot:") || src.startsWith("bot_reply:") -> "bot"; src == "task" || src.startsWith("task:") -> "task"; src == "ripple" || src.startsWith("ripple:") -> "ripple"; src == "routine" || src.startsWith("routine:") -> "routine"
                src == "system" || src.startsWith("system:") ||
                    src == "card" || src.startsWith("card:") ||
                    src == "terminal" || src.startsWith("terminal:") ||
                    src == "webhook" || src == "auto_compact" -> "system"
                else -> "user"
            }
        }
    val isUserItem: Boolean get() = resolvedKind == "user"; val isEditable: Boolean get() = editable ?: isUserItem
    val isInHandoff: Boolean
        get() = when (status?.trim()?.lowercase()) {
            "in_flight", "dequeuing", "promoting", "steering", "deleting" -> true
            else -> false
        }
}
@Immutable @Serializable data class WakeupWaitTarget(
    val kind: String = "",
    val id: String = "",
    val label: String = "",
    val botId: String = "",
    val done: Boolean = false,
)
@Immutable @Serializable data class DeferredWakeup(
    val id: String = "",
    val targetKind: String = "",
    val targetId: String = "",
    val waitTargets: List<WakeupWaitTarget> = emptyList(),
    val waitMode: String = "all",
    val fireAt: String = "",
    val timeoutAt: String = "",
    val prompt: String = "",
    val passSummary: Boolean = true,
    val status: String = "pending",
    val triggerReason: String = "",
    val createdByBotId: String = "",
    val createdByTaskId: String = "",
    val createdAt: String = "",
    val updatedAt: String = "",
)
@Serializable data class WakeupsListResp(val wakeups: List<DeferredWakeup> = emptyList())
@Serializable data class WakeupEnvelopeResp(val wakeup: DeferredWakeup)
@Serializable data class WakeupDeleteResp(val ok: Boolean = false, val id: String = "")
@Serializable data class WakeupUpdatedEvent(
    val targetKind: String = "",
    val targetId: String = "",
    val wakeups: List<DeferredWakeup> = emptyList(),
)
@Immutable @Serializable data class ComposerPrediction(val botId: String = "", val sessionId: String? = null, val messageId: String? = null, val text: String = "", val epoch: Long = 0L, val createdAt: String? = null)
@Immutable @Serializable data class ComposerPredictionTriggerResp(val status: String = "", val reason: String? = null, val prediction: ComposerPrediction? = null)
@Immutable @Serializable data class BotStatus(val id: String, val name: String? = null, val tag: String? = null, val description: String? = null, val avatar: String? = null, val color: String? = null, val workspace: String? = null, val harness: String? = null, val harnessInherited: Boolean? = null, val model: String? = null, val modelOptions: Map<String, String>? = null, val subagentHarness: String? = null, val subagentModel: String? = null, val isPrimary: Boolean = false, val modelInherited: Boolean? = null, val privateSessions: Boolean? = null, val desktopTarget: String? = null, val projectTarget: String? = null, val browserMode: String? = null, val permissionMode: String? = null, val permissionModeInherited: Boolean = false, val workspaceSandbox: Boolean = false, val coordinatorCanApprove: Boolean? = null, val effectiveCoordinatorCanApprove: Boolean? = null, val archivedSessions: Int? = null, val busy: Boolean? = null, val activeTaskCount: Int? = null, val compacting: Boolean = false, val supportsSteer: Boolean = false, val queued: Int? = null, val queueHeld: Boolean = false, val queuedItems: List<QueuedItem>? = null, val pendingWakeups: List<DeferredWakeup> = emptyList(), val allowedProjects: List<String>? = null, val envRefs: List<String>? = null, val requiresBins: List<String>? = null, val setupCommand: String? = null, val session: SessionRecord? = null, val sessionContext: SessionContextConfig? = null, val instructions: String? = null, val latestStage: StageRef? = null, val lastMessage: ChatMessage? = null, val composerPrediction: ComposerPrediction? = null, val liveTurn: LiveTurn? = null, val routineErrorCount: Int = 0, val unreadCount: Int = 0, val lastReadAt: String? = null, val lastReadMsgId: String? = null, val firstUnreadMsgId: String? = null, val manualUnread: Boolean = false) {
    val displayName: String get() = if (name.isNullOrEmpty()) id else name; val trimmedTag: String get() = tag?.trim().orEmpty(); val isBusy: Boolean get() = busy == true
}
@Serializable data class CreateBotRequest(val id: String, val name: String, val harness: String = "", val tag: String? = null, val description: String? = null, val avatar: String? = null, val color: String? = null, val model: String? = null, val instructions: String? = null, val permissionMode: String? = null, val workspaceSandbox: Boolean? = null, val privateSessions: Boolean? = null, val desktopTarget: String? = null, val browserMode: String? = null, val allowedProjects: List<String>? = null, val envRefs: List<String>? = null, val requiresBins: List<String>? = null, val setupCommand: String? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap {
        put("id", id.trim()); put("name", name.trim()); put("harness", harness.trim())
        tag?.trim()?.takeIf { it.isNotEmpty() }?.let { put("tag", it) }
        description?.trim()?.takeIf { it.isNotEmpty() }?.let { put("description", it) }
        avatar?.trim()?.takeIf { it.isNotEmpty() }?.let { put("avatar", it) }
        color?.trim()?.takeIf { it.isNotEmpty() }?.let { put("color", it) }
        model?.let { put("model", it.trim()) }
        instructions?.trim()?.takeIf { it.isNotEmpty() }?.let { put("instructions", it) }
        permissionMode?.let { put("permissionMode", it.trim()) }
        workspaceSandbox?.let { put("workspaceSandbox", it) }
        privateSessions?.let { put("privateSessions", it) }
        desktopTarget?.trim()?.takeIf { it.isNotEmpty() }?.let { put("desktopTarget", it) }
        browserMode?.trim()?.takeIf { it.isNotEmpty() }?.let { put("browserMode", it) }
        if (!allowedProjects.isNullOrEmpty()) { put("allowedProjects", allowedProjects.map { it.trim() }.filter { it.isNotEmpty() }.distinct()) }
        if (!envRefs.isNullOrEmpty()) { put("envRefs", envRefs.map { it.trim() }.filter { it.isNotEmpty() }.distinct()) }
        if (!requiresBins.isNullOrEmpty()) { put("requiresBins", requiresBins.map { it.trim() }.filter { it.isNotEmpty() }.distinct()) }
        setupCommand?.trim()?.takeIf { it.isNotEmpty() }?.let { put("setupCommand", it) }
    }
}
@Serializable data class BotUpdate(val name: String? = null, val tag: String? = null, val description: String? = null, val avatar: String? = null, val color: String? = null, val harness: String? = null, val model: String? = null, val instructions: String? = null, val privateSessions: Boolean? = null, val desktopTarget: String? = null, val browserMode: String? = null, val permissionMode: String? = null, val workspaceSandbox: Boolean? = null, val coordinatorCanApprove: Boolean? = null, val clearCoordinatorCanApprove: Boolean? = null, val allowedProjects: List<String>? = null, val envRefs: List<String>? = null, val requiresBins: List<String>? = null, val setupCommand: String? = null, val clearSessionContext: Boolean? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap { name?.let { put("name", it.trim()) }; description?.let { put("description", it.trim()) }; avatar?.let { put("avatar", it) }; color?.let { put("color", it) }; harness?.let { put("harness", it.trim()) }; model?.let { put("model", it.trim()) }; instructions?.let { put("instructions", it) }; privateSessions?.let { put("privateSessions", it) }; desktopTarget?.let { put("desktopTarget", it) }; browserMode?.let { put("browserMode", it) }; permissionMode?.let { put("permissionMode", it.trim()) }; workspaceSandbox?.let { put("workspaceSandbox", it) }; if (clearCoordinatorCanApprove == true) { put("clearCoordinatorCanApprove", true) } else { coordinatorCanApprove?.let { put("coordinatorCanApprove", it) } }; if (allowedProjects != null) { put("allowedProjects", allowedProjects.map { it.trim() }.filter { it.isNotEmpty() }.distinct()) }; if (envRefs != null) { put("envRefs", envRefs.map { it.trim() }.filter { it.isNotEmpty() }.distinct()) }; if (requiresBins != null) { put("requiresBins", requiresBins.map { it.trim() }.filter { it.isNotEmpty() }.distinct()) }; setupCommand?.let { put("setupCommand", it.trim()) }; clearSessionContext?.let { put("clearSessionContext", it) } }
}
@Immutable @Serializable data class LiveTurnStep(val seq: Long = 0L, val kind: String = "tool", val tool: String = "", val createdAt: Long = 0L, val order: Long = 0L)
@Immutable @Serializable data class LiveTurnSegment(val seq: Long = 0L, val kind: String = "prose", val text: String = "", val createdAt: Long = 0L, val order: Long = 0L)
@Immutable @Serializable data class LiveTurnPlan(val done: Int = 0, val total: Int = 0, val current: String? = null)
@Immutable @Serializable data class LiveTurnRetry(val attempt: Int = 0, val reason: String? = null, val delayMs: Long = 0L)
@Immutable @Serializable data class LiveTurn(val turnId: String = "", val sessionId: String? = null, val turn: Int? = null, val startedAt: Long = 0L, val afterMessageId: String? = null, val steps: List<LiveTurnStep>? = null, val tools: List<String>? = null, val toolCount: Int = 0, val lastTool: String? = null, val text: String? = null, val segmentSeq: Long = 0L, val interimKind: String? = null, val interimText: String? = null, val segments: List<LiveTurnSegment>? = null, val plan: LiveTurnPlan? = null, val retry: LiveTurnRetry? = null, val interimOrder: Long = 0L, val textOffset: Int? = null, val interimOffset: Int? = null)
@Immutable @Serializable data class MessageMedia(val id: String, val kind: String? = null, val url: String, val mimeType: String? = null, val name: String? = null, val alt: String? = null, val size: Long? = null, val workspacePath: String? = null) {
    companion object {
        internal val PREVIEWABLE_IMAGE_EXTENSIONS: Set<String> = setOf(
            "png", "jpg", "jpeg", "gif", "webp", "bmp", "avif", "heic", "heif", "ico",
        )
    }
    val isImage: Boolean
        get() {
            if (kind == "image") return true
            val mimeBase = mimeType?.substringBefore(';')?.trim()?.lowercase().orEmpty()
            if (mimeBase.startsWith("image/") && !mimeBase.contains("svg")) return true
            val candidates = listOf(
                name.orEmpty(),
                url.substringBefore('?').substringBefore('#'),
                id,
            )
            for (raw in candidates) {
                val base = raw.trim().substringAfterLast('/').substringAfterLast('\\')
                val dot = base.lastIndexOf('.')
                if (dot > 0 && dot < base.lastIndex) {
                    val ext = base.substring(dot + 1).lowercase()
                    if (ext in PREVIEWABLE_IMAGE_EXTENSIONS) return true
                }
            }
            return false
        }
    val isHtmlAttachment: Boolean
        get() {
            if (isImage) return false
            val cleanId = id.trim()
            val cleanUrl = url.trim()
            if (cleanId.isEmpty() || cleanId.startsWith("pending_") || !cleanUrl.startsWith("/api/media/")) return false
            val mimeBase = mimeType?.substringBefore(';')?.trim()?.lowercase().orEmpty()
            if (mimeBase == "text/html" || mimeBase == "application/xhtml+xml") return true
            val candidates = listOf(name.orEmpty(), cleanUrl.substringBefore('?'), cleanId)
            return candidates.any { raw ->
                val lower = raw.trim().lowercase()
                lower.endsWith(".html") || lower.endsWith(".htm") || lower.endsWith(".xhtml")
            }
        }
    val isXlsxAttachment: Boolean
        get() {
            if (isImage) return false
            val cleanId = id.trim()
            val cleanUrl = url.trim()
            if (cleanId.isEmpty() || cleanId.startsWith("pending_") || !cleanUrl.startsWith("/api/media/")) return false
            val mimeBase = mimeType?.substringBefore(';')?.trim()?.lowercase().orEmpty()
            if (mimeBase == "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" || mimeBase == "application/vnd.ms-excel.sheet.macroenabled.12") return true
            val candidates = listOf(name.orEmpty(), cleanUrl.substringBefore('?'), cleanId)
            return candidates.any { raw -> raw.trim().lowercase().endsWith(".xlsx") }
        }
    val isPreviewableTextAttachment: Boolean
        get() {
            if (isImage || isHtmlAttachment || isXlsxAttachment) return false
            val cleanId = id.trim()
            val cleanUrl = url.trim()
            if (cleanId.isEmpty() || cleanId.startsWith("pending_") || !cleanUrl.startsWith("/api/media/")) return false
            val resolvedName = name?.trim()?.takeIf { it.isNotEmpty() }
                ?: cleanUrl.substringBefore('?').substringAfterLast('/').ifEmpty { cleanId }
            return ai.pebble.android.ui.chat.isPreviewableTextAttachment(
                name = resolvedName,
                mimeType = mimeType,
                isImage = false,
                isHtml = false,
            )
        }
    fun thumbUrl(size: Int = 480): String { if (!url.startsWith("/api/media/")) return url; val sep = if (url.contains("?")) "&" else "?"; return "$url${sep}thumb=$size" }
}
@Immutable @Serializable data class ChatCardField(val label: String, val value: String, val mono: Boolean? = null)
@Immutable @Serializable data class ChatCardOption(val id: String, val label: String, val description: String? = null, val badge: String? = null)
@Immutable @Serializable data class ChatCardChoice(val value: String, val labelKey: String? = null, val label: String? = null)
@Immutable @Serializable data class ChatCardSetting(val key: String, val target: String? = null, val scope: String? = null, val targetName: String? = null, val control: String? = null, val labelKey: String? = null, val label: String? = null, val harnessKey: String? = null, val harness: String? = null, val allowEmpty: Boolean? = null, val min: Int? = null, val max: Int? = null, val unit: String? = null, val choices: List<ChatCardChoice>? = null, val currentValue: JsonElement? = null, val hasCurrent: Boolean? = null, val value: JsonElement? = null, val applied: JsonElement? = null) {
    val slotKey: String
        get() { val t = target?.trim().orEmpty(); val k = key.trim(); return if (t.isEmpty()) k else "$t::$k" }
}
@Immutable @Serializable data class ChatCardAction(val id: String, val label: String, val style: String? = null, val kind: String? = null, val payload: JsonObject? = null)
@Immutable @Serializable data class ChatCardItem(val id: String, val title: String, val description: String? = null, val badge: String? = null, val actions: List<ChatCardAction>? = null, val status: String? = null, val resolvedActionId: String? = null, val resolvedActionKind: String? = null, val resolvedLabel: String? = null, val resultSummary: String? = null, val errorText: String? = null, val resolvedAt: String? = null)
@Immutable @Serializable data class ChatCard(val id: String, val kind: String? = null, val code: String? = null, val badge: String? = null, val scope: String? = null, val targetHostId: String? = null, val targetHostName: String? = null, val title: String, val description: String? = null, val fields: List<ChatCardField>? = null, val settings: List<ChatCardSetting>? = null, val options: List<ChatCardOption>? = null, val items: List<ChatCardItem>? = null, val selectedOption: String? = null, val actions: List<ChatCardAction>? = null, val status: String, val revision: Int? = null, val resolvedActionId: String? = null, val resolvedLabel: String? = null, val resolvedReason: String? = null, val resultSummary: String? = null, val errorText: String? = null, val resolvedAt: String? = null, val wakeOnResolve: Boolean? = null, val continuePrompt: String? = null, val taskId: String? = null, val taskAlias: String? = null, val taskTitle: String? = null, val rippleId: String? = null)
@Immutable @Serializable data class NextStepOption(val id: String = "", val label: String = "", val description: String = "", val prompt: String = "", val style: String = "")
@Immutable @Serializable data class NextStepCard(val title: String = "", val options: List<NextStepOption> = emptyList(), val selectedOptionId: String = "", val selectedLabel: String = "", val selectedAt: String = "")
@Serializable enum class MessageSendStatus {
    @SerialName("sending") SENDING,
    @SerialName("failed") FAILED,
    @SerialName("accepted_queued") ACCEPTED_QUEUED,
    @SerialName("accepted_durable_pending") ACCEPTED_DURABLE_PENDING,
    ;

    val isAccepted: Boolean
        get() = this == ACCEPTED_QUEUED || this == ACCEPTED_DURABLE_PENDING
}
@Immutable @Serializable data class ModelFallbackInfo(
    val fromHarness: String? = null,
    val fromModel: String? = null,
    val fromDisplayName: String? = null,
    val toHarness: String? = null,
    val toModel: String? = null,
    val toDisplayName: String? = null,
    val tier: String? = null,
    val routineName: String? = null,
) {
    val hasContent: Boolean
        get() = !fromModel.isNullOrBlank() ||
            !fromDisplayName.isNullOrBlank() ||
            !toModel.isNullOrBlank() ||
            !toDisplayName.isNullOrBlank() ||
            !fromHarness.isNullOrBlank() ||
            !toHarness.isNullOrBlank() ||
            !tier.isNullOrBlank()
}
@Immutable @Serializable data class LocalizedNotice(val code: String = "", val params: Map<String, String>? = null)
@Immutable @Serializable data class ChatMessage(val id: String, val botId: String? = null, val sessionId: String? = null, val turn: Int? = null, val role: String, val from: String? = null, val to: String? = null, val text: String? = null, val media: List<MessageMedia>? = null, val stage: StageRef? = null, val card: ChatCard? = null, val nextSteps: NextStepCard? = null, val replyTo: MessageReplyTo? = null, val forwardedFrom: MessageForwardedFrom? = null, val modelFallback: ModelFallbackInfo? = null, val notice: LocalizedNotice? = null, val createdAt: String? = null, val tools: List<String>? = null, val durationMs: Double? = null, val generationDurationMs: Double? = null, val costUsd: Double? = null, val outputTokens: Int? = null, val contextTokens: Int? = null, val cacheReadTokens: Int? = null, val cacheWriteTokens: Int? = null, val cacheHitRate: Double? = null, val coldReason: String? = null, val rotation: ContextRotationRecord? = null, val steered: Boolean? = null, val botReadAt: String? = null, val originHost: String? = null, val clientMsgId: String? = null, val sendStatus: MessageSendStatus? = null, val sendError: String? = null, val appliedMode: String? = null, val queueItemId: Long? = null, val taskId: String? = null, val interrupted: Boolean? = null, val interruptedReason: String? = null) { val body: String get() = text ?: ""; val isForwardable: Boolean get() = sendStatus == null && !id.startsWith("local_") && (role == "user" || role == "assistant") && forwardedFrom?.isMerged != true && (body.isNotBlank() || !media.isNullOrEmpty()) }
@Immutable @Serializable data class MemoryItem(val id: String, val path: String? = null, val scope: String? = null, val botId: String? = null, val kind: String? = null, val title: String? = null, val text: String? = null, val snippet: String? = null, val why: String? = null, val tags: List<String>? = null, val status: String? = null, val pin: Boolean? = null, val confidence: Double? = null, val validFrom: String? = null, val validUntil: String? = null, val supersededBy: String? = null, val sourceSession: String? = null, val sourceAuthor: String? = null, val origin: String? = null, val score: Double? = null, val createdAt: String? = null, val updatedAt: String? = null)
@Immutable @Serializable data class MemoryMagpieStatus(val installed: Boolean? = null, val hasLegacyItems: Boolean? = null, val legacyCount: Int? = null, val injectedHarnesses: List<String>? = null)
@Immutable @Serializable data class MemoryCounts(val total: Int = 0, val active: Int = 0, val candidate: Int = 0, val superseded: Int = 0, val archived: Int = 0, val global: Int = 0, val bot: Int = 0, val project: Int = 0, val scopeAll: Int? = null, val scopeGlobal: Int? = null, val scopeBot: Int? = null)
@Immutable @Serializable data class LocalEmbedModelInfo(val id: String, val name: String, val filename: String = "", val sizeBytes: Long = 0L, val dims: Int = 0, val contextLen: Int = 0, val recommended: Boolean = false, val installed: Boolean = false, val active: Boolean = false)
@Immutable @Serializable data class LocalEmbedInstallState(val active: Boolean = false, val modelId: String? = null, val stage: String? = null, val bytesDone: Long = 0L, val bytesTotal: Long = 0L, val error: String? = null)
@Immutable @Serializable data class LocalEmbedStatus(val supported: Boolean = false, val platform: String? = null, val runtimeTag: String? = null, val runtimeInstalled: Boolean = false, val runtimeBytes: Long = 0L, val running: Boolean = false, val runningModel: String? = null, val idleTimeoutSec: Int = 300, val install: LocalEmbedInstallState? = null, val models: List<LocalEmbedModelInfo> = emptyList())
@Immutable @Serializable data class LocalEmbedActionResp(val ok: Boolean? = null, val cancelled: Boolean? = null, val stopped: Boolean? = null, val status: LocalEmbedStatus? = null)
@Immutable @Serializable data class MeshEmbedPeerInfo(val peerId: String = "", val name: String = "", val isLocal: Boolean = false, val warm: Boolean = false, val models: List<String> = emptyList(), val onBattery: Boolean? = null, val hasDiscreteGpu: Boolean? = null, val gpuName: String? = null, val computeScore: Int? = null)
@Immutable @Serializable data class MemorySemanticStatus(val enabled: Boolean? = null, val provider: String? = null, val modelReady: Boolean? = null, val indexReady: Boolean? = null, val active: Boolean? = null, val model: String? = null, val embeddedChunks: Int? = null, val totalChunks: Int? = null, val error: String? = null, val local: LocalEmbedStatus? = null, val routePeerId: String? = null, val routePeerName: String? = null, val routeIsLocal: Boolean? = null, val preferredHost: String? = null, val ownerHostId: String? = null, val ownerHostName: String? = null, val recommendedHostId: String? = null, val sharedVectorsReused: Int? = null, val meshPeers: List<MeshEmbedPeerInfo> = emptyList()) {
    val isEffectiveReady: Boolean
        get() = active == true || (enabled == true && modelReady == true)
    val isWaitingForProvider: Boolean
        get() = enabled == true && !isEffectiveReady
    val remoteMeshPeers: List<MeshEmbedPeerInfo>
        get() = meshPeers.filter { !it.isLocal && it.models.isNotEmpty() }
    fun remotePeersForModel(modelId: String): List<MeshEmbedPeerInfo> { val want = modelId.trim().lowercase(); if (want.isEmpty()) return emptyList(); return remoteMeshPeers.filter { peer -> peer.models.any { it.trim().lowercase() == want } } }
    fun isBuiltinModelSelected(modelId: String): Boolean { if (enabled != true) return false; if (provider?.trim()?.lowercase() != "local") return false; return model?.trim()?.lowercase() == modelId.trim().lowercase() }
    fun installedDeviceLabels(modelId: String, localReady: Boolean, thisDeviceLabel: String): List<String> { val out = mutableListOf<String>(); if (localReady && thisDeviceLabel.isNotBlank()) { out.add(thisDeviceLabel) }; for (peer in remotePeersForModel(modelId)) { val label = peer.name.ifBlank { peer.peerId }.trim(); if (label.isNotEmpty() && label !in out) { out.add(label) } }; return out }
}
@Immutable @Serializable data class MemoryList(val backend: String? = null, val installed: Boolean? = null, val available: Boolean? = null, val error: String? = null, val magpie: MemoryMagpieStatus? = null, val semantic: MemorySemanticStatus? = null, val counts: MemoryCounts? = null, val items: List<MemoryItem>? = null)
@Immutable @Serializable data class MemoryIndexDoc(val ok: Boolean? = null, val path: String? = null, val content: String = "", val lines: Int = 0, val maxLines: Int = 0)
@Immutable @Serializable data class MemoryDreamConfig(val enabled: Boolean? = null, val dailyAt: String? = null, val model: String? = null, val minNewMessages: Int? = null)
@Immutable @Serializable data class MemoryEmbeddingConfig(val enabled: Boolean? = null, val provider: String? = null, val localModel: String? = null, val preferredHost: String? = null, val ownerHostId: String? = null, val idleTimeoutSec: Int? = null, val mirrorUrl: String? = null, val baseUrl: String? = null, val apiKey: String? = null, val hasApiKey: Boolean? = null, val apiKeyEnvRef: String? = null, val apiKeySynced: Boolean = false, val model: String? = null)
@Immutable @Serializable data class MemoryConfig(val enabled: Boolean? = null, val coexistence: String? = null, val snapshotMaxChars: Int? = null, val disableClaudeAutoMemory: Boolean? = null, val dream: MemoryDreamConfig? = null, val embedding: MemoryEmbeddingConfig? = null)
@Immutable @Serializable data class MemoryDreamEntry(val botId: String? = null, val date: String? = null, val path: String? = null, val summary: String? = null, val updatedAt: String? = null)
@Immutable @Serializable data class MemoryStatusResp(val backend: String? = null, val config: MemoryConfig? = null, val docCount: Int = 0, val chunkCount: Int = 0, val counts: MemoryCounts? = null, val semantic: MemorySemanticStatus? = null, val localEmbed: LocalEmbedStatus? = null, val magpie: MemoryMagpieStatus? = null, val recentDreams: List<MemoryDreamEntry>? = null)
@Serializable data class MemorySaveResp(val ok: Boolean? = null, val id: String? = null, val item: MemoryItem? = null, val similarExisting: JsonElement? = null)
@Serializable data class MemoryPatchResp(val ok: Boolean? = null, val item: MemoryItem? = null)
@Serializable data class MemoryReindexResp(val ok: Boolean? = null, val docsIndexed: Int = 0, val chunksIndexed: Int = 0)
@Serializable data class MemoryImportResp(val ok: Boolean? = null, val imported: Int = 0, val skipped: Int = 0)
@Serializable data class MemoryImportDiffCounts(val parsed: Int = 0, val add: Int = 0, val duplicate: Int = 0, val blocked: Int = 0, val mergeSkip: Int = 0)
@Serializable data class MemoryImportCandidate(
    val index: Int = 0,
    val kind: String = "fact",
    val title: String = "",
    val text: String = "",
    val why: String? = null,
    val tags: List<String>? = null,
    val action: String = "add",
    val reason: String? = null,
    val secretKind: String? = null,
    val secretField: String? = null,
    val matchesId: String? = null,
    val matchesPin: Boolean? = null,
)
@Serializable data class MemoryImportPreviewResp(
    val ok: Boolean = false,
    val source: String = "other",
    val strategy: String = "append",
    val scope: String = "global",
    val botId: String? = null,
    val parseMode: String? = null,
    val warnings: List<String>? = null,
    val counts: MemoryImportDiffCounts = MemoryImportDiffCounts(),
    val items: List<MemoryImportCandidate> = emptyList(),
    val protectedRef: Boolean = true,
)
@Serializable data class MemoryImportCommitResp(
    val ok: Boolean = false,
    val snapshotId: String? = null,
    val source: String = "other",
    val strategy: String = "append",
    val strategyUsed: String = "append",
    val fallbackUsed: Boolean = false,
    val fallbackReason: String? = null,
    val imported: Int = 0,
    val skipped: Int = 0,
    val blocked: Int = 0,
    val warnings: List<String>? = null,
    val counts: MemoryImportDiffCounts = MemoryImportDiffCounts(),
)
@Serializable data class MemoryImportRollbackResp(
    val ok: Boolean = false,
    val snapshotId: String = "",
    val removed: Int = 0,
)
@Serializable data class MemoryDreamRunResp(val ok: Boolean? = null, val results: JsonElement? = null)
@Immutable @Serializable data class PermissionCapabilities(val modes: List<String>? = null, val interactiveApproval: Boolean? = null, val supportsAllowAlways: Boolean? = null, val supportsNativeSandbox: Boolean = false)
@Immutable @Serializable data class HarnessInstallInfo(val command: String? = null, val url: String? = null)
@Immutable @Serializable data class HarnessPeerRef(val id: String, val name: String, val isSelf: Boolean = false, val online: Boolean = false)
@Immutable @Serializable data class CustomHarnessConfig(
    val id: String,
    val label: String = "",
    val command: String,
    val args: List<String> = emptyList(),
    val env: Map<String, String> = emptyMap(),
    val configDirFlag: String = "",
    val configDir: String = "",
    val defaultModels: List<String> = emptyList(),
    val summary: String = "",
) {
    val displayLabel: String get() = label.trim().ifEmpty { id }
    fun toBodyMap(): Map<String, Any?> = mapOf(
        "id" to id,
        "label" to label,
        "command" to command,
        "args" to args,
        "env" to env,
        "configDirFlag" to configDirFlag,
        "configDir" to configDir,
        "defaultModels" to defaultModels,
        "summary" to summary,
    )
}
@Immutable @Serializable data class HarnessInfo(val id: String, val label: String? = null, val defaultModel: String? = null, val installed: Boolean? = null, val binaryPath: String? = null, val authStatus: String? = null, val authDetail: String? = null, val requiresLogin: Boolean? = null, val canAutoInstall: Boolean? = null, val category: String? = null, val summary: String? = null, val supportsCompact: Boolean? = null, val install: HarnessInstallInfo? = null, val permissions: PermissionCapabilities? = null, val permissionCapabilities: PermissionCapabilities? = null, val modelOptions: List<ModelOptionDescriptor>? = null, val meshReadyPeers: List<HarnessPeerRef>? = null, val meshInstalledPeers: List<HarnessPeerRef>? = null, val custom: Boolean = false) {
    val title: String get() = if (label.isNullOrEmpty()) id else label
    val isAvailableInMesh: Boolean
        get() = installed == true || !meshInstalledPeers.isNullOrEmpty()
    val supportedModes: List<String>
        get() = normalizeSupportedPermissionModes(permissions?.modes ?: permissionCapabilities?.modes)
    val supportsNativeSandbox: Boolean
        get() = permissions?.supportsNativeSandbox == true || permissionCapabilities?.supportsNativeSandbox == true
}
@Serializable data class PeerHarnessesResponse(val peerId: String = "", val harnesses: List<HarnessInfo> = emptyList())
@Serializable data class PeerHarnessInstallResult(val peerId: String, val peerName: String, val isSelf: Boolean = false, val online: Boolean = false, val state: String, val error: String? = null, val logs: List<String>? = null)
@Serializable data class BatchHarnessInstallStatus(val target: String, val results: List<PeerHarnessInstallResult> = emptyList())
@Serializable data class SetupTaskStatus(val target: String, val kind: String, val state: String, val logs: List<String>? = null, val error: String? = null, val loginUrl: String? = null, val authStatus: String? = null, val authDetail: String? = null)
@Immutable @Serializable data class NodeSettings(val id: String = "", val name: String = "", val priorityTier: String = "standard", val priorityWeight: Int = 50, val restrictWorkspaces: Boolean = false, val permissions: List<String>? = null, val permissionsExplicit: Boolean = false, val maxPermissionMode: String? = null)
@Immutable @Serializable data class IPv6DirectWarning(val code: String = "", val severity: String = "warn", val summary: String = "", val detail: String = "", val fixCommand: String = "")
@Immutable @Serializable data class MeshStatus(val enabled: Boolean = false, val peerId: String = "", val listenAddrs: List<String> = emptyList(), val relayAddr: String = "", val connectedPeers: List<String> = emptyList(), val eventLogCount: Long = 0L, val error: String = "", val ipv6DirectWarnings: List<IPv6DirectWarning> = emptyList())
@Serializable data class MeshLeaveResponse(val ok: Boolean = false, val roleState: String = "", val disconnectedPeers: Int = 0, val removedSyncPeers: Int = 0, val removedNodes: Int = 0, val removedMobileClients: Int = 0, val revokedInvites: Int = 0, val clearedJoinRequests: Int = 0, val mesh: MeshStatus? = null)
@Immutable @Serializable data class DesktopSharingSettings(val allowPeerView: Boolean = true, val allowPeerControl: Boolean = true)
@Immutable @Serializable data class IntranetSharingSettings(val allowPeerAccess: Boolean = true)
@Immutable @Serializable data class TrashedBotSummary(val id: String, val name: String, val tag: String? = null, val description: String? = null, val avatar: String? = null, val color: String? = null, val harness: String? = null, val model: String? = null, val workspace: String? = null, val privateSessions: Boolean = false, val deletedAt: String = "", val expiresAt: String = "", val deletedBy: String? = null, val remainingSec: Long = 0L)
@Serializable data class TrashedBotsResp(val bots: List<TrashedBotSummary> = emptyList(), val retentionDays: Int = 7)
@Immutable @Serializable data class BackgroundModelConfig(val provider: String = "harness", val harness: String? = null, val model: String? = null, val baseUrl: String? = null, val hasApiKey: Boolean = false, val apiKeyEnvRef: String? = null, val apiKeySynced: Boolean = false, val configured: Boolean = false, val effectiveLabel: String? = null, val legacyDreamModel: String? = null)
@Serializable data class BackgroundModelTestResp(val ok: Boolean = false, val provider: String? = null, val harness: String? = null, val model: String? = null, val reply: String? = null, val latencyMs: Long? = null, val error: String? = null)
@Immutable @Serializable data class VoicePolishModelConfig(val provider: String = "harness", val harness: String? = null, val model: String? = null, val baseUrl: String? = null, val hasApiKey: Boolean = false, val apiKeyEnvRef: String? = null, val apiKeySynced: Boolean = false, val configured: Boolean = false, val inheritsBackground: Boolean = false, val effectiveLabel: String? = null)
@Immutable @Serializable data class VoicePolishResult(val text: String = "", val rawText: String = "", val changed: Boolean = false, val provider: String? = null, val harness: String? = null, val model: String? = null, val durationMs: Long? = null)
@Immutable @Serializable data class VoicePrefsConfig(val language: String? = null, val polishEnabled: Boolean? = null, val customVocabulary: List<String>? = null, val updatedAt: String? = null)
@Immutable @Serializable data class MeshASRPeerInfo(val peerId: String = "", val name: String = "", val isLocal: Boolean = false, val warm: Boolean = false, val models: List<String> = emptyList(), val onBattery: Boolean? = null, val hasDiscreteGpu: Boolean? = null, val gpuName: String? = null, val computeScore: Int? = null)
@Immutable @Serializable data class LocalASRModelInfo(val id: String, val name: String = "", val filename: String = "", val sizeBytes: Long = 0L, val recommended: Boolean = false, val installed: Boolean = false, val active: Boolean = false)
@Immutable @Serializable data class LocalASRInstallState(val active: Boolean = false, val modelId: String? = null, val stage: String? = null, val bytesDone: Long = 0L, val bytesTotal: Long = 0L, val error: String? = null)
@Immutable @Serializable data class LocalASRStatus(val supported: Boolean = false, val platform: String? = null, val runtimeTag: String? = null, val runtimeInstalled: Boolean = false, val runtimeBytes: Long = 0L, val running: Boolean = false, val runningModel: String? = null, val idleTimeoutSec: Int = 300, val install: LocalASRInstallState? = null, val models: List<LocalASRModelInfo> = emptyList())
@Immutable @Serializable data class LocalASRActionResp(val ok: Boolean? = null, val cancelled: Boolean? = null, val stopped: Boolean? = null, val status: LocalASRStatus? = null, val error: String? = null)
@Immutable @Serializable data class VoiceASRConfig(val provider: String? = null, val localModel: String? = null, val preferredHost: String? = null, val ownerHostId: String? = null, val ownerHostName: String? = null, val baseUrl: String? = null, val model: String? = null, val hasApiKey: Boolean = false, val apiKeyEnvRef: String? = null, val apiKeySynced: Boolean = false, val idleTimeoutSec: Int? = null, val mirrorUrl: String? = null, val configured: Boolean = false, val available: Boolean? = null, val hostOffline: Boolean = false, val effectiveLabel: String? = null, val routePeerId: String? = null, val routePeerName: String? = null, val routeIsLocal: Boolean? = null, val recommendedHostId: String? = null, val meshPeers: List<MeshASRPeerInfo> = emptyList(), val local: LocalASRStatus? = null)
@Immutable @Serializable data class HostLocalEmbedSettings(val enabled: Boolean? = null, val baseUrl: String? = null, val model: String? = null, val hasApiKey: Boolean? = null, val apiKeyEnvRef: String? = null, val idleTimeoutSec: Int? = null, val mirrorUrl: String? = null, val configured: Boolean? = null, val active: Boolean? = null)
@Immutable @Serializable data class HostLocalASRSettings(val enabled: Boolean? = null, val baseUrl: String? = null, val model: String? = null, val hasApiKey: Boolean? = null, val apiKeyEnvRef: String? = null, val idleTimeoutSec: Int? = null, val mirrorUrl: String? = null, val configured: Boolean? = null, val active: Boolean? = null)
@Immutable @Serializable data class HostSettingsResponse(
    val peerId: String = "",
    val isSelf: Boolean = false,
    val online: Boolean = true,
    val node: NodeSettings? = null,
    val desktop: DesktopSharingSettings? = null,
    val intranet: IntranetSharingSettings? = null,
    val localEmbedPrefs: HostLocalEmbedSettings? = null,
    val localEmbed: HostLocalEmbedSettings? = null,
    val memoryLocalEmbed: HostLocalEmbedSettings? = null,
    val localAsrPrefs: HostLocalASRSettings? = null,
    val localAsr: HostLocalASRSettings? = null,
    val name: String? = null,
    val priorityTier: String? = null,
    val priorityWeight: Int? = null,
    val allowPeerView: Boolean? = null,
    val allowPeerControl: Boolean? = null,
    val allowPeerAccess: Boolean? = null,
    val idleTimeoutSec: Int? = null,
    val mirrorUrl: String? = null,
) {
    val effectiveName: String get() = node?.name?.takeIf { it.isNotBlank() } ?: name.orEmpty()
    val effectivePriorityTier: String get() = node?.priorityTier?.takeIf { it.isNotBlank() } ?: priorityTier?.takeIf { it.isNotBlank() } ?: "standard"
    val effectivePriorityWeight: Int get() = node?.priorityWeight ?: priorityWeight ?: 50
    val effectiveAllowPeerView: Boolean get() = desktop?.allowPeerView ?: allowPeerView ?: true
    val effectiveAllowPeerControl: Boolean get() = desktop?.allowPeerControl ?: allowPeerControl ?: true
    val effectiveAllowPeerAccess: Boolean get() = intranet?.allowPeerAccess ?: allowPeerAccess ?: true
    val effectiveIdleTimeoutSec: Int get() = localEmbed?.idleTimeoutSec ?: localEmbedPrefs?.idleTimeoutSec ?: memoryLocalEmbed?.idleTimeoutSec ?: idleTimeoutSec ?: 300
    val effectiveMirrorUrl: String get() = localEmbed?.mirrorUrl ?: localEmbedPrefs?.mirrorUrl ?: memoryLocalEmbed?.mirrorUrl ?: mirrorUrl.orEmpty()
    val effectiveAsrIdleTimeoutSec: Int get() = localAsr?.idleTimeoutSec ?: localAsrPrefs?.idleTimeoutSec ?: 300
    val effectiveAsrMirrorUrl: String get() = localAsr?.mirrorUrl ?: localAsrPrefs?.mirrorUrl.orEmpty()
}
data class HostSettingsPatch(
    val name: String? = null,
    val priorityTier: String? = null,
    val priorityWeight: Int? = null,
    val allowPeerView: Boolean? = null,
    val allowPeerControl: Boolean? = null,
    val allowPeerAccess: Boolean? = null,
    val idleTimeoutSec: Int? = null,
    val mirrorUrl: String? = null,
    val asrEnabled: Boolean? = null,
    val asrBaseUrl: String? = null,
    val asrModel: String? = null,
    val asrApiKey: String? = null,
    val asrClearApiKey: Boolean? = null,
    val asrIdleTimeoutSec: Int? = null,
    val asrMirrorUrl: String? = null,
) {
    fun toBodyMap(): Map<String, Any?> = buildMap {
        val nodeMap = buildMap<String, Any?> {
            name?.let { put("name", it.trim()) }
            priorityTier?.let { put("priorityTier", it.trim()) }
            priorityWeight?.let { put("priorityWeight", it) }
        }
        if (nodeMap.isNotEmpty()) put("node", nodeMap)
        val desktopMap = buildMap<String, Any?> {
            allowPeerView?.let { put("allowPeerView", it) }
            allowPeerControl?.let { put("allowPeerControl", it) }
        }
        if (desktopMap.isNotEmpty()) put("desktop", desktopMap)
        allowPeerAccess?.let { put("intranet", mapOf("allowPeerAccess" to it)) }
        val embedMap = buildMap<String, Any?> {
            idleTimeoutSec?.let { put("idleTimeoutSec", it) }
            mirrorUrl?.let { put("mirrorUrl", it.trim()) }
        }
        if (embedMap.isNotEmpty()) put("localEmbedPrefs", embedMap)
        val asrPrefsMap = buildMap<String, Any?> {
            asrIdleTimeoutSec?.let { put("idleTimeoutSec", it) }
            asrMirrorUrl?.let { put("mirrorUrl", it.trim()) }
        }
        if (asrPrefsMap.isNotEmpty()) put("localAsrPrefs", asrPrefsMap)
        val asrLocalMap = buildMap<String, Any?> {
            asrEnabled?.let { put("enabled", it) }
            asrBaseUrl?.let { put("baseUrl", it.trim()) }
            asrModel?.let { put("model", it.trim()) }
            asrApiKey?.takeIf { it.isNotBlank() }?.let { put("apiKey", it.trim()) }
            if (asrClearApiKey == true) put("clearApiKey", true)
            asrIdleTimeoutSec?.let { put("idleTimeoutSec", it) }
            asrMirrorUrl?.let { put("mirrorUrl", it.trim()) }
        }
        if (asrLocalMap.isNotEmpty()) put("localAsr", asrLocalMap)
    }
}
@Immutable @Serializable data class VoiceASRTestResp(val ok: Boolean = false, val endpoint: String? = null, val model: String? = null, val latencyMs: Long? = null, val routePeerId: String? = null, val routePeerName: String? = null, val error: String? = null)
@Immutable @Serializable data class VoiceTranscribeResult(val text: String = "", val model: String? = null, val language: String? = null, val durationMs: Long? = null, val provider: String? = null, val routePeerId: String? = null, val routePeerName: String? = null, val routeIsLocal: Boolean? = null, val fallbackUsed: Boolean = false)
@Immutable @Serializable data class OnboardingInfo(val completed: Boolean? = null, val needsSetup: Boolean? = null, val meshInitialized: Boolean? = null, val localSetupCompleted: Boolean? = null, val needsLocalSetup: Boolean? = null, val deviceName: String? = null, val priorityTier: String? = null, val meshId: String? = null)
@Immutable @Serializable data class UIModeNodeOverride(
    val mode: String? = null,
    val chatDetail: String? = null,
    val chatFlags: Map<String, Boolean>? = null,
    val categories: Map<String, Boolean>? = null,
    val updatedAt: String? = null,
) {
    fun toBodyMap(): Map<String, Any?> = buildMap {
        mode?.takeIf { it.isNotBlank() }?.let { put("mode", it) }
        chatDetail?.takeIf { it.isNotBlank() }?.let { put("chatDetail", it) }
        chatFlags?.let { put("chatFlags", it) }
        categories?.let { put("categories", it) }
        updatedAt?.takeIf { it.isNotBlank() }?.let { put("updatedAt", it) }
    }
}
@Immutable @Serializable data class UIModeConfig(
    val mode: String? = null,
    val chatDetail: String? = null,
    val chatFlags: Map<String, Boolean>? = null,
    val categories: Map<String, Boolean>? = null,
    val nodeOverrides: Map<String, UIModeNodeOverride>? = null,
    val explicitlyChosen: Boolean = false,
    val legacyAutoDetected: Boolean = false,
    val updatedAt: String? = null,
    val updatedBy: String? = null,
) {
    fun toBodyMap(): Map<String, Any?> = buildMap {
        mode?.takeIf { it.isNotBlank() }?.let { put("mode", it) }
        chatDetail?.takeIf { it.isNotBlank() }?.let { put("chatDetail", it) }
        chatFlags?.let { put("chatFlags", it) }
        categories?.let { put("categories", it) }
        nodeOverrides?.let { map -> put("nodeOverrides", map.mapValues { it.value.toBodyMap() }) }
        if (explicitlyChosen) put("explicitlyChosen", true)
        if (legacyAutoDetected) put("legacyAutoDetected", true)
        updatedAt?.takeIf { it.isNotBlank() }?.let { put("updatedAt", it) }
        updatedBy?.takeIf { it.isNotBlank() }?.let { put("updatedBy", it) }
    }
}
@Immutable @Serializable data class LocalChatDetailPref(
    val chatDetail: String,
    val chatFlags: Map<String, Boolean>? = null,
    val baseGlobalUpdatedAt: String = "",
)

@Immutable @Serializable data class ResolvedUIMode(
    val mode: String = "focus",
    val showDeveloperSettings: Boolean = false,
    val chatDetail: String = "compact",
    val chatFlags: Map<String, Boolean> = emptyMap(),
    val chatCustom: Boolean = false,
    val categories: Map<String, Boolean> = emptyMap(),
    val isOverridden: Boolean = false,
    val legacyAutoDetected: Boolean = false,
    val globalUpdatedAt: String? = null,
    val isLocalOverride: Boolean = false,
) {
    fun chatFlag(key: String): Boolean {
        chatFlags[key]?.let { return it }
        return presetChatFlags(chatDetail)[key] == true
    }

    fun applyingLocalOverride(pref: LocalChatDetailPref?): ResolvedUIMode {
        if (pref == null || pref.chatDetail !in ALL_CHAT_DETAIL_LEVELS) return this
        val serverAt = globalUpdatedAt.orEmpty().trim()
        if (isGlobalTimestampNewer(serverAt, pref.baseGlobalUpdatedAt)) return this
        val nextFlags = LinkedHashMap<String, Boolean>(presetChatFlags(pref.chatDetail))
        pref.chatFlags?.forEach { (k, v) -> if (k in nextFlags) nextFlags[k] = v }
        val preset = presetChatFlags(pref.chatDetail)
        val custom = preset.any { (k, v) -> nextFlags[k] != v }
        val nextCats = LinkedHashMap(categories)
        nextCats["usageCost"] = (nextFlags["usageMetrics"] == true) || (nextFlags["contextCache"] == true)
        nextCats["chat"] = nextFlags["devChips"] == true
        return copy(
            chatDetail = pref.chatDetail,
            chatFlags = nextFlags,
            chatCustom = custom,
            categories = nextCats,
            isLocalOverride = true,
        )
    }

    companion object {
        val ALL_CHAT_DETAIL_LEVELS = setOf("minimal", "compact", "standard", "detailed")

        fun presetChatFlags(level: String): Map<String, Boolean> = when (level) {
            "minimal" -> mapOf("tools" to false, "thinking" to false, "subagents" to false, "usageMetrics" to false, "contextCache" to false, "devChips" to false)
            "standard" -> mapOf("tools" to true, "thinking" to true, "subagents" to true, "usageMetrics" to true, "contextCache" to true, "devChips" to false)
            "detailed" -> mapOf("tools" to true, "thinking" to true, "subagents" to true, "usageMetrics" to true, "contextCache" to true, "devChips" to true)
            else -> mapOf("tools" to true, "thinking" to false, "subagents" to true, "usageMetrics" to false, "contextCache" to false, "devChips" to false)
        }

        fun isGlobalTimestampNewer(serverUpdatedAt: String, baseGlobalUpdatedAt: String): Boolean {
            val srv = serverUpdatedAt.trim()
            val base = baseGlobalUpdatedAt.trim()
            if (srv.isEmpty()) return false
            if (base.isEmpty()) return true
            if (srv == base) return false
            val srvInst = runCatching { java.time.Instant.parse(srv) }.getOrNull()
            val baseInst = runCatching { java.time.Instant.parse(base) }.getOrNull()
            if (srvInst != null && baseInst != null) {
                return srvInst.isAfter(baseInst)
            }
            return srv > base
        }
    }
}
internal object ChatDetailVisibility {
    fun showContextCache(uiMode: ResolvedUIMode): Boolean = uiMode.chatFlag("contextCache")
    fun showRotationDividerMetrics(uiMode: ResolvedUIMode): Boolean = uiMode.chatFlag("contextCache")
    fun showRotationDebugTelemetry(uiMode: ResolvedUIMode): Boolean = uiMode.chatFlag("devChips")
    fun showThinking(uiMode: ResolvedUIMode): Boolean = uiMode.chatFlag("thinking")
}
@Immutable @Serializable data class RoutineTimezoneCount(val timezone: String = "", val count: Int = 0, val utcOffsetSec: Int = 0)
@Immutable @Serializable data class RoutineTimezoneSummary(val totalClockRoutines: Int = 0, val inheritCount: Int = 0, val pinned: List<RoutineTimezoneCount> = emptyList(), val defaultTimezoneOffsetSec: Int = 0)
@Immutable @Serializable data class SharedUserMDStats(val chars: Int = 0, val recommendedMax: Int = 4000, val estimatedTokens: Int = 0, val overLimit: Boolean = false)
@Immutable @Serializable data class SettingsData(val primaryBotId: String? = null, val pinnedBots: List<String>? = null, val pinnedBotsUpdatedAt: String? = null, val onboarding: OnboardingInfo? = null, val desktopHarness: String? = null, val desktopModel: String? = null, val subagentHarness: String? = null, val subagentModel: String? = null, val backgroundModel: BackgroundModelConfig? = null, val voicePolishModel: VoicePolishModelConfig? = null, val voiceAsr: VoiceASRConfig? = null, val voicePrefs: VoicePrefsConfig? = null, val desktop: DesktopSharingSettings? = null, val intranet: IntranetSharingSettings? = null, val defaultHarness: String? = null, val defaultPermissionMode: String? = null, val coordinatorCanApprove: Boolean? = null, val defaultRunningSendMode: String? = null, val defaultTimezone: String? = null, val defaultTimezoneUpdatedAt: String? = null, val routineTimezones: RoutineTimezoneSummary? = null, val strictHarnessIsolation: Boolean? = null, val composerPredictionsEnabled: Boolean? = null, val defaultModel: String? = null, val defaultModels: Map<String, String>? = null, val sharedUserMd: String? = null, val sharedUserMdStats: SharedUserMDStats? = null, val harnesses: List<HarnessInfo>? = null, val customHarnesses: List<CustomHarnessConfig> = emptyList(), val memory: MemoryConfig? = null, val sessionContext: SessionContextConfig? = null, val node: NodeSettings? = null, val mesh: MeshStatus? = null, val uiMode: UIModeConfig? = null, val resolvedUiMode: ResolvedUIMode? = null)
@Immutable @Serializable data class CacheWindowProfile(val profileKey: String, val harness: String = "", val provider: String = "", val model: String = "", val status: String = "unknown", val lowerBoundSec: Int = 0, val upperBoundSec: Int = 0, val estimatedTtlSec: Int = 0, val confidence: Double = 0.0, val sampleCount: Int = 0, val lastProbedAt: String? = null, val lastObservedAt: String? = null, val updatedAt: String? = null)
@Immutable @Serializable data class CacheProbeJob(val profileKey: String, val harness: String = "", val provider: String = "", val model: String = "", val phase: String = "smoke", val step: Int = 0, val lowerBoundSec: Int = 0, val upperBoundSec: Int = 0, val startedAt: String = "", val message: String? = null, val error: String? = null) {
    val isTerminal: Boolean
        get() = phase == "done" || phase == "error" || phase == "cancelled"
}
@Serializable data class CacheWindowsResponse(val profiles: List<CacheWindowProfile> = emptyList(), val activeProbes: List<CacheProbeJob> = emptyList())
@Serializable data class CacheProbeCancelResp(val cancelled: Boolean = false)
@Serializable data class CacheProfileDeleteResp(val deleted: Boolean = false)
@Immutable @Serializable data class TailcatStatus(val state: String? = null, val link: String? = null, val error: String? = null, val hasToken: Boolean? = null, val tokenEnvRef: String? = null, val apiToken: String? = null)
@Immutable @Serializable data class TailscalePeer(val id: String, val hostname: String, val dnsName: String? = null, val ip: String? = null, val os: String? = null, val address: String, val online: Boolean = false, val isBotHub: Boolean = false)
@Immutable @Serializable data class MobileTailscaleStatus(val state: String, val authUrl: String? = null, val hostname: String? = null, val dnsName: String? = null, val ip: String? = null, val tailnet: String? = null, val account: String? = null, val link: String? = null, val error: String? = null, val peers: List<TailscalePeer>? = null)
@Immutable @Serializable data class HostTailscaleStatus(val mode: String? = null, val installed: Boolean? = null, val enabled: Boolean? = null, val state: String? = null, val authUrl: String? = null, val hostname: String? = null, val dnsName: String? = null, val ip: String? = null, val tailnet: String? = null, val account: String? = null, val link: String? = null, val installUrl: String? = null, val controlUrl: String? = null, val error: String? = null, val hasToken: Boolean? = null, val tokenEnvRef: String? = null, val apiToken: String? = null, val authKeyEnvRef: String? = null)
@Immutable @Serializable data class NodeHarnessInfo(val kind: String, val label: String? = null, val installed: Boolean? = null, val authStatus: String? = null, val authDetail: String? = null, val permissionCapabilities: PermissionCapabilities? = null) { val title: String get() = if (label.isNullOrEmpty()) kind else label }
@Immutable @Serializable data class NodeWorkspace(val id: String, val name: String = "", val path: String = "", val displayPath: String? = null, val isGit: Boolean? = null, val defaultBranch: String? = null, val projectId: String? = null, val exists: Boolean? = null, val syncEnabled: Boolean? = null, val autoFastForward: String? = null, val shadowWip: Boolean? = null, val rootCommit: String? = null, val canonicalOrigin: String? = null)
@Immutable @Serializable data class NodeAuthorizedWorkspace(
    val id: String = "",
    val name: String = "",
    val path: String = "",
    val displayPath: String? = null,
    val projectId: String? = null,
    val exists: Boolean? = null,
) {
    val displayLabel: String
        get() = displayPath?.trim()?.takeIf { it.isNotEmpty() } ?: path
    val isSyncedProject: Boolean
        get() = !projectId.isNullOrBlank()
    val isMissing: Boolean
        get() = exists == false
}
@Immutable @Serializable data class NodeWorkspacesResponse(
    val homeDir: String = "",
    val workspaces: List<NodeAuthorizedWorkspace> = emptyList(),
    val restrictWorkspaces: Boolean = false,
)
@Immutable @Serializable data class AddNodeWorkspaceResponse(
    val workspace: NodeAuthorizedWorkspace? = null,
    val workspaces: List<NodeAuthorizedWorkspace> = emptyList(),
    val restrictWorkspaces: Boolean? = null,
)
@Immutable @Serializable data class RemoveNodeWorkspaceResponse(
    val ok: Boolean = false,
    val workspaces: List<NodeAuthorizedWorkspace> = emptyList(),
    val restrictWorkspaces: Boolean? = null,
)
fun fallbackAuthorizedWorkspaces(workspaces: List<NodeWorkspace>?): List<NodeAuthorizedWorkspace> =
    workspaces.orEmpty().map { ws ->
        NodeAuthorizedWorkspace(
            id = ws.id,
            name = ws.name,
            path = ws.path,
            displayPath = ws.displayPath,
            projectId = ws.projectId,
            exists = ws.exists,
        )
    }
fun canEditPeerWorkspaces(peer: MeshPeerItem?): Boolean {
    if (peer == null) return false
    if (peer.scheduleMode == "client_only") return false
    return peer.isSelf || peer.online
}
@Immutable @Serializable data class NodeInfo(val id: String, val name: String? = null, val os: String? = null, val arch: String? = null, val hostname: String? = null, val homeDir: String? = null, val permissions: List<String>? = null, val protocolVersion: Int? = null, val capabilities: List<String>? = null, val version: String? = null, val installKind: String? = null, val selfUpdateSupported: Boolean? = null, val updateState: String? = null, val compatStatus: String? = null, val compatReason: String? = null, val requiredVersion: String? = null, val connected: Boolean? = null, val reconnecting: Boolean? = null, val transport: String? = null, val lastSeenAt: String? = null, val harnesses: List<NodeHarnessInfo>? = null, val workspaces: List<NodeWorkspace>? = null, val restrictWorkspaces: Boolean = false, val maxPermissionMode: String? = null, val activeTaskIds: List<String>? = null, val priorityTier: String? = null, val priorityWeight: Int? = null, val activeTaskCount: Int? = null, val onBattery: Boolean? = null, val rttMs: Int? = null) {
    val isOutdated: Boolean get() = (protocolVersion ?: 1) < CLIENT_PROTOCOL
    val effectiveActiveTaskCount: Int
        get() = maxOf(activeTaskCount ?: 0, activeTaskIds?.size ?: 0)
}
@Immutable @Serializable data class ScreenState(val target: String? = null, val owner: String? = null, val ownerClientId: String? = null, val ownerClientName: String? = null, val botId: String? = null, val botName: String? = null, val taskId: String? = null, val originHostId: String? = null, val since: String? = null)
@Immutable @Serializable data class TakeoverRequest(val id: String, val target: String? = null, val targetName: String? = null, val botId: String? = null, val botName: String? = null, val taskId: String? = null, val deviceId: String? = null, val reason: String? = null, val app: String? = null, val createdAt: String? = null)
@Immutable @Serializable data class DesktopTarget(val id: String, val canonicalId: String? = null, val name: String? = null, val local: Boolean? = null, val isSelf: Boolean? = null, val selfControl: Boolean? = null, val hostId: String? = null, val slot: String? = null, val os: String? = null, val arch: String? = null, val supported: Boolean? = null, val virtual: Boolean? = null, val virtualSupported: Boolean? = null, val protocolVersion: Int? = null, val outdated: Boolean? = null, val powerState: String? = null, val backend: String? = null, val allowPeerView: Boolean? = null, val allowPeerControl: Boolean? = null, val screen: ScreenState? = null) {
    val displayName: String get() = name?.takeIf { it.isNotBlank() } ?: id; val isOnline: Boolean get() = supported != false; val isSleeping: Boolean get() = powerState == "frozen" || powerState == "stopped"
}
@Serializable data class DesktopFrame(val jpegBase64: String = "", val imageWidth: Double? = null, val imageHeight: Double? = null, val logicalX: Double? = null, val logicalY: Double? = null, val logicalWidth: Double? = null, val logicalHeight: Double? = null)
@Immutable @Serializable data class DesktopStatus(val screenRecording: String? = null, val accessibility: String? = null, val virtual: Boolean? = null, val powerState: String? = null)
@Immutable @Serializable data class DesktopState(val target: String? = null, val isSelf: Boolean? = null, val allowPeerView: Boolean? = null, val allowPeerControl: Boolean? = null, val screen: ScreenState? = null, val takeovers: List<TakeoverRequest>? = null, val status: DesktopStatus? = null, val virtualScreens: List<DesktopMachineVirtualScreen>? = null)
@Immutable @Serializable data class FallbackHost(val label: String? = null, val address: String, val token: String? = null)
@Immutable @Serializable data class ServerProfile(val id: String, val label: String, val address: String, val token: String = "", val standbyAddress: String? = null, val standbyToken: String? = null, val fallbackHosts: List<FallbackHost>? = null)
@Immutable @Serializable data class RoutineRun(val id: String, val routineId: String? = null, val routineName: String? = null, val trigger: String? = null, val status: String? = null, val delivery: String? = null, val harness: String? = null, val model: String? = null, val modelFallback: ModelFallbackInfo? = null, val output: String? = null, val error: String? = null, val durationMs: Double? = null, val costUsd: Double? = null, val inputTokens: Int? = null, val outputTokens: Int? = null, val startedAt: String? = null, val finishedAt: String? = null)
@Immutable @Serializable data class RoutineWatchState(val botId: String? = null, val routineId: String? = null, val lastHash: String? = null, val lastExitCode: Int? = null, val lastCheckedAt: String? = null, val lastTriggeredAt: String? = null)
@Immutable @Serializable data class WorkloadLeaseView(val key: String, val botId: String? = null, val ownerHostId: String, val ownerHostName: String? = null, val pid: Int? = null, val summary: String? = null, val state: String = "active", val updatedAt: String? = null, val expiresAt: String? = null) {
    val displayHost: String get() = ownerHostName?.trim().takeUnless { it.isNullOrEmpty() } ?: ownerHostId
}
@Immutable @Serializable data class RuntimePreflightResult(val ready: Boolean = true, val missingBins: List<String>? = null, val missingEnvRefs: List<String>? = null, val bootstrapPending: Boolean? = null, val effectiveSetupCommand: String? = null, val workspaceBinDirs: List<String>? = null, val checkedAt: String? = null)
@Immutable @Serializable data class RuntimeBootstrapResult(val botId: String? = null, val ran: Boolean = false, val cached: Boolean = false, val skipped: Boolean? = null, val command: String? = null, val fingerprint: String? = null, val output: String? = null, val durationMs: Long? = null, val completedAt: String? = null)
@Immutable @Serializable data class RoutinePortabilityIssue(val code: String = "", val field: String = "", val severity: String = "", val match: String? = null, val message: String = "")
@Immutable @Serializable data class RoutineItem(val id: String, val botId: String? = null, val botName: String? = null, val name: String? = null, val everyMinutes: Int? = null, val dailyAt: String? = null, val cron: String? = null, val runAt: String? = null, val timezone: String? = null, val webhookTrigger: Boolean? = null, val webhookPath: String? = null, val webhookSecretSet: Boolean? = null, val webhookUrl: String? = null, val watchCommand: String? = null, val watchTimeoutSec: Int? = null, val prompt: String? = null, val harness: String? = null, val model: String? = null, val mainDelivery: String? = null, val permissionMode: String? = null, val onError: String? = null, val targetDevice: String? = null, val targetDeviceName: String? = null, val targetDeviceOffline: Boolean? = null, val failoverPolicy: String? = null, val portabilityWarnings: List<RoutinePortabilityIssue>? = null, val envRefs: List<String>? = null, val requiresBins: List<String>? = null, val setupCommand: String? = null, val workloadKey: String? = null, val activeWorkload: WorkloadLeaseView? = null, val enabled: Boolean? = null, val running: Boolean? = null, val nextRunAt: String? = null, val lastRun: RoutineRun? = null, val watchState: RoutineWatchState? = null, val hasActiveError: Boolean? = null, val errorAcked: Boolean? = null, val errorAckedAt: String? = null) {
    val isRawError: Boolean
        get() { if (running == true) return false; if (lastRun?.status == "error") return true; val hasWatch = !watchCommand.isNullOrBlank(); return hasWatch && (watchState?.lastExitCode ?: 0) != 0 }
    val isErrorActive: Boolean
        get() = if (running == true) false else (hasActiveError ?: isRawError)
    val isErrorAcked: Boolean
        get() = isRawError && !isErrorActive && (errorAcked == true)
    val isTargetOffline: Boolean
        get() = enabled == true && running != true && targetDeviceOffline == true && (failoverPolicy ?: "auto") != "auto"
    val latestTaskId: String?
        get() = lastRun?.id?.takeIf { it.startsWith("tsk_") }
}
@Immutable @Serializable data class QuestionOption(val value: String, val label: String? = null, val description: String? = null)
@Immutable @Serializable data class QuestionField(val key: String, val title: String? = null, val description: String? = null, val type: String, val required: Boolean? = null, val placeholder: String? = null, @SerialName("default") val defaultValue: JsonElement? = null, val options: List<QuestionOption>? = null, val custom: Boolean? = null)
@Immutable @Serializable data class PendingQuestion(val id: String, val botId: String, val botName: String? = null, val taskId: String? = null, val taskAlias: String? = null, val taskTitle: String? = null, val rippleId: String? = null, val deviceId: String? = null, val title: String? = null, val fields: List<QuestionField> = emptyList(), val createdAt: String? = null)
@Immutable @Serializable data class SecretFieldSpec(val name: String, val label: String, val kind: String? = null, val secret: Boolean? = null, val placeholder: String? = null, val value: String? = null, val defaultValue: String? = null, val required: Boolean = true) {
    val isMasked: Boolean
        get() = when (kind?.trim()?.lowercase()) {
            "username", "email", "text" -> false
            else -> secret ?: true
        }
    val canPrefill: Boolean
        get() {
            if (isMasked || secret == true) return false
            when (kind?.trim()?.lowercase()) {
                "password", "otp", "token" -> return false
            }
            when (name.trim().lowercase()) {
                "password", "passwd", "passphrase", "pwd", "secret", "token", "otp", "totp", "pin", "cvv", "cvc",
                "api_key", "apikey", "access_token", "refresh_token", "private_key", "privatekey", "client_secret" -> return false
            }
            return true
        }
    val isAccountField: Boolean
        get() {
            if (!canPrefill) return false
            val k = kind?.trim()?.lowercase()
            if (k == "username" || k == "email") return true
            return when (name.trim().lowercase()) {
                "username", "user", "account", "email", "login" -> true
                else -> false
            }
        }
    val prefillValue: String?
        get() {
            if (!canPrefill) return null
            value?.trim()?.takeIf { it.isNotEmpty() }?.let { return it }
            defaultValue?.trim()?.takeIf { it.isNotEmpty() }?.let { return it }
            return null
        }
}
@Immutable @Serializable data class SecretProviderMatch(val provider: String, val itemId: String, val title: String, val username: String? = null, val vault: String? = null)
@Immutable @Serializable data class VaultApprovalCandidate(val itemId: String, val title: String, val kind: String? = null, val subkind: String? = null, val host: String? = null, val url: String? = null, val username: String? = null, val hasOtp: Boolean = false)
@Immutable @Serializable data class PendingSecretRequest(val id: String, val botId: String, val botName: String? = null, val taskId: String? = null, val taskAlias: String? = null, val taskTitle: String? = null, val rippleId: String? = null, val nodeId: String? = null, val nodeName: String? = null, val label: String, val reason: String? = null, val preset: String? = null, val delivery: String = "file", val url: String? = null, val host: String? = null, val placeholder: String? = null, val multiline: Boolean? = null, val fields: List<SecretFieldSpec>? = null, val canTakeover: Boolean? = null, val mode: String? = null, val vaultCandidates: List<VaultApprovalCandidate>? = null, val providerMatches: List<SecretProviderMatch>? = null, val vaultSave: String? = null, val defaultSaveToVault: Boolean? = null, val ttlSec: Int? = null, val timeoutSec: Int? = null, val expiresAt: String? = null, val createdAt: String? = null) {
    val defaultProviderMatchUsername: String?
        get() {
            val matches = providerMatches.orEmpty()
            if (matches.isEmpty()) return null
            matches.firstOrNull {
                it.provider.trim().equals("vault", ignoreCase = true) && !it.username.isNullOrBlank()
            }?.username?.trim()?.takeIf { it.isNotEmpty() }?.let { return it }
            return matches.firstNotNullOfOrNull { it.username?.trim()?.takeIf { u -> u.isNotEmpty() } }
        }
    fun initialFieldValues(): Map<String, String> {
        val list = fields.orEmpty()
        if (list.isEmpty()) return emptyMap()
        val out = LinkedHashMap<String, String>()
        for (f in list) {
            f.prefillValue?.let { out[f.name] = it }
        }
        val matchUser = defaultProviderMatchUsername
        if (!matchUser.isNullOrEmpty()) {
            val accountField = list.firstOrNull { it.isAccountField }
            if (accountField != null && out[accountField.name].isNullOrBlank()) {
                out[accountField.name] = matchUser
            }
        }
        return out
    }
    fun canSubmit(singleValue: String, fieldValues: Map<String, String>): Boolean {
        val list = fields.orEmpty()
        return if (list.isNotEmpty()) {
            list.all { f -> !f.required || !fieldValues[f.name].isNullOrBlank() }
        } else {
            singleValue.trim().isNotEmpty()
        }
    }
}
@Immutable @Serializable data class ActiveDesktopTarget(val target: String, val name: String? = null, val temporary: Boolean = false, val expiresAt: String? = null)
@Immutable @Serializable data class SlashCommandItem(val name: String, val description: String? = null, val argumentHint: String? = null, val source: String? = null) {
    val id: String get() = "${source ?: "h"}:$name"
}
@Immutable @Serializable data class MentionCandidate(val kind: String, val value: String, val label: String, val description: String? = null) { val id: String get() = "$kind:$value" }
@Serializable data class InboundAttachmentResponse(val media: MessageMedia, val workspacePath: String? = null, val deduplicated: Boolean? = null)
@Serializable data class AttachmentHashCheckResponse(val hit: Boolean = false, val attachment: InboundAttachmentResponse? = null)
@Serializable data class ChunkedUploadSessionResponse(val uploadId: String = "", val chunkSize: Int? = null, val receivedBytes: Int? = null)
data class PendingAttachment(val id: String, val name: String, val isImage: Boolean, val mimeType: String = "application/octet-stream", val media: MessageMedia? = null, val previewBytes: ByteArray? = null, val uploadBytes: ByteArray? = null, val uploading: Boolean = true, val progress: Int? = null, val error: String? = null, val pastedText: String? = null, val charCount: Int? = null, val lineCount: Int? = null)
@Serializable data class DesktopPermissionItem(val id: String, val name: String, val description: String, val status: String, val canPrompt: Boolean? = null, val canOpenSettings: Boolean? = null, val needsRestart: Boolean? = null)
@Serializable data class DesktopPermissionsResp(val target: String? = null, val platform: String? = null, val items: List<DesktopPermissionItem>? = null, val needsRestart: Boolean? = null, val translocated: Boolean? = null, val bundlePath: String? = null)
@Serializable data class DesktopPermissionRequestResp(val ok: Boolean? = null, val prompted: Boolean? = null, val openedSettings: Boolean? = null, val reset: Boolean? = null, val needsRestart: Boolean? = null, val item: DesktopPermissionItem? = null, val items: List<DesktopPermissionItem>? = null)
@Immutable @Serializable data class PermissionOption(val id: String, val kind: String, val label: String = "", val description: String? = null)
@Immutable @Serializable data class PendingApproval(val id: String, val botId: String, val botName: String? = null, val taskId: String? = null, val taskAlias: String? = null, val taskTitle: String? = null, val rippleId: String? = null, val deviceId: String? = null, val toolName: String, val kind: String? = null, val title: String? = null, val summary: String? = null, val rawInput: JsonElement? = null, val options: List<PermissionOption>? = null, val mode: String? = null, val createdAt: String? = null, val expiresAt: String? = null)
@Immutable @Serializable data class TaskPlacementView(val mode: String = "", val agentHostId: String? = null, val agentHostName: String? = null, val targetDeviceId: String? = null, val targetDeviceName: String? = null, val reason: String? = null)
private val TASK_WRAPPER_BRACKET_PREFIXES = listOf(
    "[message from ", "[message from bot", "[user-facing handoff from ", "[user-facing handoff note:",
    "[async reply from ", "[reply from ",
    "[routine notification:", "[scheduled routine:", "[task completed:", "[task failed:",
    "[task cancelled:", "[coalesced task completions", "[deferred wakeup", "[system note:",
    "[cross-bot routing", "[cross-bot handoff", "[coordinator action:", "[coordinator note:",
    "[previous session handoff note]", "[session handoff", "[supplemental project context]"
)
private val TASK_WRAPPER_PLAIN_PREFIXES = listOf("message from bot", "user-facing handoff from bot", "async reply from bot", "reply from bot")

private fun stripTaskDisplayWrappers(raw: String): String {
    var s = raw.trim()
    if (s.isEmpty()) return ""
    for (i in 0 until 8) {
        if (s.isEmpty()) break
        val lower = s.lowercase()
        if (lower.startsWith("[pebble platform instructions]")) {
            val end = lower.indexOf("[/pebble platform instructions]")
            if (end >= 0) {
                s = s.substring(end + "[/pebble platform instructions]".length).trimStart()
                continue
            }
        }
        if (lower.startsWith("<pebble_memory_snapshot")) {
            val end = lower.indexOf("</pebble_memory_snapshot>")
            if (end >= 0) {
                s = s.substring(end + "</pebble_memory_snapshot>".length).trimStart()
                continue
            }
        }
        if (s.startsWith("[") && TASK_WRAPPER_BRACKET_PREFIXES.any { lower.startsWith(it) }) {
            val end = s.indexOf(']')
            if (end >= 0) {
                s = s.substring(end + 1).trimStart().trimStart(':', '-', '\uFF1A', '\u2014', '\u2013', '|').trimStart()
                continue
            }
        }
        val plainPfx = TASK_WRAPPER_PLAIN_PREFIXES.firstOrNull { lower.startsWith(it) }
        if (plainPfx != null) {
            var rest = s.substring(plainPfx.length)
            if (rest.startsWith(":")) {
                var idx = 1
                while (idx < rest.length && (rest[idx].isLetterOrDigit() || rest[idx] == '_' || rest[idx] == '-' || rest[idx] == '.')) idx++
                rest = rest.substring(idx)
            }
            val trimmedRest = rest.trimStart(' ', '\t')
            if (rest.isEmpty() || rest[0] == '\n' || rest[0] == '\r' || trimmedRest.isEmpty() || trimmedRest[0] in listOf(':', '-', '\uFF1A', '\u2014', '\u2013', '|')) {
                s = trimmedRest.trimStart(':', '-', '\uFF1A', '\u2014', '\u2013', '|').trimStart()
                continue
            }
        }
        break
    }
    return s.trim()
}

@Immutable @Serializable data class PermissionClampInfo(val requestedMode: String = "", val effectiveMode: String = "", val ceilingMode: String? = null, val deviceId: String? = null, val deviceName: String? = null, val reason: String? = null)

@Immutable @Serializable data class TaskStallAlertView(val cardId: String = "", val status: String = "", val reason: String? = null, val label: String? = null, val summary: String? = null, val taskTitle: String? = null, val createdAt: String? = null, val resolvedAt: String? = null)

@Immutable @Serializable data class WorktreeSyncStatus(val state: String? = null, val source: String? = null, val originHostId: String? = null, val originHostName: String? = null, val originOffline: Boolean? = null, val syncedAt: String? = null, val headSha: String? = null, val snapshotSha: String? = null, val hasUncommittedWip: Boolean? = null, val mayHaveUnsyncedTail: Boolean? = null, val warningCode: String? = null, val warning: String? = null)

@Immutable @Serializable data class BotTask(
    val id: String, val botId: String, val kind: String, val title: String? = null, val prompt: String = "", val status: String = "queued", val deviceId: String? = null, val placement: TaskPlacementView? = null, val harness: String? = null, val model: String? = null, val permissionMode: String? = null, val permissionClamp: PermissionClampInfo? = null, val statusReason: LocalizedNotice? = null, val workdir: String? = null, val workspaceId: String? = null, val isolation: String? = null, val branch: String? = null, val worktreeBranch: String? = null, val baseRef: String? = null, val worktreePath: String? = null, val checkpointRef: String? = null, val delivery: String? = null, val dependsOn: List<String>? = null, val parentTaskId: String? = null, val rippleId: String? = null, val alias: String? = null, val role: String? = null, val groupName: String? = null, val lastReadSeq: Long? = null, val forkedFrom: String? = null, val routineId: String? = null, val routineName: String? = null, val trigger: String? = null, val slotKey: String? = null, val runtimeSessionId: String? = null, val output: String? = null, val liveText: String? = null, val error: String? = null, val tools: List<String>? = null, val durationMs: Double? = null, val costUsd: Double? = null, val inputTokens: Int? = null, val outputTokens: Int? = null, val createdAt: String? = null, val startedAt: String? = null, val finishedAt: String? = null, val injectedAt: String? = null, val lastProgressAt: String? = null, val currentAction: String? = null, val stalledAt: String? = null, val stallAlertCardId: String? = null, val stallAlert: TaskStallAlertView? = null, val recoveryState: String? = null, val recoverySummary: String? = null, val pendingSummary: Boolean = false, val supportsSteer: Boolean = false, val queued: Int? = null, val queueHeld: Boolean = false, val queuedItems: List<QueuedItem>? = null,
    val appliedMode: String? = null, val queueItemId: Long? = null, val deduplicated: Boolean? = null,
    val lastContextTokens: Int? = null, val lastContextWindowTokens: Int? = null, val contextWindowTokens: Int? = null,
    val replyToBotId: String? = null, val replyDelivery: String? = null,
    val projectId: String? = null, val targetBranch: String? = null, val landToMain: Boolean? = null, val dependsOnAliases: List<String>? = null, val waitingOnDeps: List<String>? = null,
    val worktreeSync: WorktreeSyncStatus? = null
) {
    val displayTitle: String
        get() {
            val rawTitle = title.orEmpty().trim()
            val cleanedTitle = stripTaskDisplayWrappers(rawTitle).lineSequence().firstOrNull { it.isNotBlank() }?.trim().orEmpty()
            if (cleanedTitle.isNotEmpty()) return if (cleanedTitle.length > 64) cleanedTitle.take(64) + "…" else cleanedTitle
            val rn = routineName.orEmpty().trim()
            if (rn.isNotEmpty()) return rn
            val line = stripTaskDisplayWrappers(prompt).lineSequence().firstOrNull { it.isNotBlank() }?.trim().orEmpty().ifEmpty { rawTitle.ifEmpty { id } }
            return if (line.length > 64) line.take(64) + "…" else line
        }
    val isCrossBotCollab: Boolean
        get() = !replyToBotId.isNullOrBlank()
    val isStalled: Boolean
        get() = status == "running" && !stalledAt.isNullOrBlank()
    val isPendingSummary: Boolean
        get() = status == "completed" && pendingSummary
    val isWaitingOnDeps: Boolean
        get() = status == "queued" && (currentAction == "waiting_deps" || !waitingOnDeps.isNullOrEmpty())
    val isTerminal: Boolean
        get() = status == "completed" || status == "failed" || status == "cancelled"
    val isWaiting: Boolean
        get() = status == "waiting_approval" || status == "waiting_question" || status == "waiting_secret" || status == "waiting_takeover" || status == "waiting_confirm" || status == "paused_quota" || status == "paused_offline"
    val isStandingBy: Boolean
        get() = status == "waiting"
    val isActive: Boolean
        get() = !isTerminal
    val canAcceptMessages: Boolean
        get() = when (kind.trim()) {
            "desktop" -> isActive
            "", "worker" -> status != "cancelled"
            else -> false
        }
    val effectiveWorktreeBranch: String?
        get() = worktreeBranch?.takeIf { it.isNotBlank() } ?: branch?.takeIf { it.isNotBlank() }
}
@Immutable @Serializable data class BotTaskEvent(val seq: Long, val taskId: String, val botId: String, val eventType: String, val payload: JsonElement? = null, val createdAt: String? = null)
@Serializable data class BotsResp(val bots: List<BotStatus>? = null, val server: ServerInfo? = null, val botPreviewsIncluded: Boolean? = null)
@Serializable data class MessagesResp(val messages: List<ChatMessage>? = null, val delta: Boolean? = null, val afterId: String? = null, val hasMoreBefore: Boolean = false, val hasMoreAfter: Boolean = false, val oldestId: String? = null, val newestId: String? = null, val anchorFound: Boolean? = null)
@Serializable data class BootstrapResp(
    val bots: List<BotStatus>? = null,
    val server: ServerInfo? = null,
    val botPreviewsIncluded: Boolean? = null,
    val directMeshLink: String? = null,
    val meshEntryLinks: List<String>? = null,
    val tasksByBot: Map<String, List<BotTask>>? = null,
    val ripplesByBot: Map<String, List<Ripple>>? = null,
    val settings: SettingsData? = null,
    val nodes: List<NodeInfo>? = null,
    val takeovers: List<TakeoverRequest>? = null,
    val desktopTargets: TargetsResp? = null,
    val questions: List<PendingQuestion>? = null,
    val secrets: List<PendingSecretRequest>? = null,
    val approvals: List<PendingApproval>? = null,
    val tailcat: TailcatStatus? = null,
    val tailscale: HostTailscaleStatus? = null,
    val update: UpdateStatus? = null,
    val lanJoinRequests: List<LANJoinRequestView>? = null,
    val systemAlerts: List<SystemAlert>? = null,
    val activeBotId: String? = null,
    val activeMessages: List<ChatMessage>? = null,
    val activeMessagesEtag: String? = null,
    val activeMessagesNotModified: Boolean? = null,
    val activeMessagesDelta: Boolean? = null,
    val activeMessagesHasMoreBefore: Boolean? = null,
    val canUpgradeDeviceToken: Boolean? = null,
    val eventSeq: Long? = null,
    val eventCursor: String? = null,
)
@Serializable data class UpgradeDeviceTokenResp(
    val ok: Boolean = false,
    val alreadyUpgraded: Boolean = false,
    val token: String? = null,
    val tokenId: String? = null,
)
@Immutable @Serializable data class HistoryHit(val messageId: String = "", val sessionId: String? = null, val botId: String? = null, val turn: Int? = null, val role: String = "", val from: String? = null, val to: String? = null, val excerpt: String? = null, val createdAt: String? = null)
@Serializable data class HistorySearchResp(val query: String? = null, val total: Int? = null, val returned: Int? = null, val hasMore: Boolean? = null, val nextBefore: String? = null, val hits: List<HistoryHit>? = null)
@Serializable data class NodesResp(val nodes: List<NodeInfo>? = null)
@Serializable data class TakeoversResp(val ok: Boolean? = null, val items: List<TakeoverRequest>? = null)
@Serializable data class QuestionsResp(val ok: Boolean? = null, val items: List<PendingQuestion>? = null)
@Serializable data class SecretsResp(val ok: Boolean? = null, val items: List<PendingSecretRequest>? = null)
@Serializable data class ApprovalsResp(val ok: Boolean? = null, val items: List<PendingApproval>? = null)
@Serializable data class CardRespondResp(val message: ChatMessage? = null, val resultSummary: String? = null, val wokeBot: Boolean? = null, val mutatedBots: Boolean? = null, val mutatedSettings: Boolean? = null)
@Serializable data class NextStepSelectResp(val message: ChatMessage? = null, val wokeBot: Boolean = false)
@Serializable data class RoutinesResp(val routines: List<RoutineItem>? = null)
@Serializable data class RunsResp(val runs: List<RoutineRun>? = null)
@Serializable data class TasksResp(val tasks: List<BotTask>? = null)
@Serializable data class TaskEventsResp(val events: List<BotTaskEvent>? = null)
@Immutable @Serializable data class TaskDiffFile(val path: String, val status: String? = null, val additions: Int? = null, val deletions: Int? = null, val binary: Boolean? = null)
@Serializable data class TaskDiffResult(val taskId: String, val branch: String? = null, val worktreePath: String? = null, val checkpointRef: String? = null, val files: List<TaskDiffFile> = emptyList(), val patch: String = "", val truncated: Boolean? = null, val worktreeSync: WorktreeSyncStatus? = null)
@Serializable data class TaskRollbackResult(val taskId: String, val rolledBack: Boolean = false, val removedWorktree: Boolean? = null, val branch: String? = null, val worktreePath: String? = null)
@Serializable data class TaskLandResult(val taskId: String, val landed: Boolean = false, val clean: Boolean? = null, val branch: String? = null, val targetBranch: String? = null, val commitSha: String? = null, val appliedFiles: List<String>? = null, val conflicts: List<String>? = null, val removedWorktree: Boolean? = null, val error: String? = null, val worktreeSync: WorktreeSyncStatus? = null)
@Immutable @Serializable data class Ripple(val id: String, val botId: String, val title: String? = null, val goal: String? = null, val status: String = "active", val workdir: String? = null, val repoRoot: String? = null, val targetBranch: String? = null, val targetWorktreePath: String? = null, val setupCmd: String? = null, val coordinatorReadSeq: Long? = null, val maxTurns: Int? = null, val totalTurns: Int? = null, val totalCostUsd: Double? = null, val stallTimeoutSec: Int? = null, val postCount: Int? = null, val activeCount: Int? = null, val waitingCount: Int? = null, val pausedCount: Int? = null, val retiredCount: Int? = null, val latestPost: RipplePost? = null, val members: List<BotTask>? = null, val createdAt: String? = null, val updatedAt: String? = null, val finishedAt: String? = null, val projectId: String? = null, val landToMain: Boolean? = null, val waitingDepsCount: Int? = null) {
    val displayTitle: String
        get() { val t = title.orEmpty().trim(); if (t.isNotEmpty()) return t; val g = goal.orEmpty().trim(); if (g.isNotEmpty()) { val line = g.lineSequence().firstOrNull().orEmpty().trim(); return if (line.length > 48) line.take(48) + "…" else line }; return id }
    val isActive: Boolean
        get() = status == "active" || status == "paused"
}
@Immutable @Serializable data class RipplePost(val seq: Long, val rippleId: String, val botId: String? = null, val authorKind: String = "worker", val authorId: String? = null, val authorAlias: String? = null, val kind: String? = null, val body: String = "", val mentions: List<String>? = null, val hop: Int? = null, val createdAt: String? = null)
@Serializable data class RipplesResp(val ripples: List<Ripple>? = null)
@Serializable data class RipplePostsResp(val posts: List<RipplePost>? = null)
@Serializable data class RippleMembersResp(val members: List<BotTask>? = null)
@Serializable data class ModelsResp(val models: List<String>? = null, val modelNames: Map<String, String>? = null)
@Serializable data class TextResp(val text: String? = null, val notice: LocalizedNotice? = null, val accepted: Boolean? = null, val messageId: String? = null, val clientMsgId: String? = null, val appliedMode: String? = null, val queueItemId: Long? = null, val deduplicated: Boolean? = null)
@Serializable data class TaskQueueUpdateResp(val task: BotTask)
@Serializable data class InterruptResp(val interrupted: Boolean? = null)
@Serializable data class OkResp(val ok: Boolean? = null, val output: String? = null, val error: String? = null)
@Serializable data class TicketResp(val ticket: String? = null)
@Immutable @Serializable data class DesktopMachineVirtualScreen(val id: String, val canonicalId: String? = null, val slot: String? = null, val name: String? = null, val powerState: String? = null, val boundBotIds: List<String>? = null, val screen: ScreenState? = null)
object DesktopTargetHelpers {
    fun isVirtualTarget(raw: String?): Boolean {
        val lower = raw.orEmpty().trim().lowercase()
        return lower.startsWith("virtual:") || lower.contains(":virtual:")
    }
    fun extractVirtualSlot(raw: String?): String {
        val clean = raw.orEmpty().trim()
        val lower = clean.lowercase()
        if (lower.startsWith("virtual:")) {
            return clean.substring("virtual:".length).trim()
        }
        val idx = lower.indexOf(":virtual:")
        if (idx >= 0) {
            return clean.substring(idx + ":virtual:".length).trim()
        }
        return ""
    }
    fun stripVirtualTarget(raw: String?, localFallback: String = "local"): String {
        val clean = raw.orEmpty().trim()
        if (clean.isEmpty()) return localFallback
        val lower = clean.lowercase()
        if (lower.startsWith("virtual:") || lower.startsWith("local:virtual:")) {
            return localFallback
        }
        val idx = lower.indexOf(":virtual:")
        if (idx >= 0) {
            val base = clean.substring(0, idx).trim()
            return if (base.isEmpty() || base.equals("local", ignoreCase = true)) localFallback else base
        }
        return clean
    }
    fun filterPhysicalTargets(targets: List<DesktopTarget>): List<DesktopTarget> =
        targets.filter { it.virtual != true && !isVirtualTarget(it.id) }
    fun isActiveVirtualPowerState(raw: String?): Boolean {
        val ps = raw.orEmpty().trim().lowercase()
        return ps == "running" || ps == "frozen"
    }
    fun filterActiveVirtualScreens(items: List<DesktopMachineVirtualScreen>?): List<DesktopMachineVirtualScreen> {
        if (items.isNullOrEmpty()) return emptyList()
        val out = ArrayList<DesktopMachineVirtualScreen>(items.size)
        val seen = HashSet<String>(items.size)
        for (item in items) {
            if (!isActiveVirtualPowerState(item.powerState)) continue
            val key = (item.slot?.takeIf { it.isNotBlank() } ?: item.id).trim()
            if (key.isEmpty() || !seen.add(key)) continue
            out.add(item)
        }
        return out
    }
    fun resolveBasePhysicalTarget(raw: String?, targets: List<DesktopTarget>, selfHostId: String): String {
        val physical = filterPhysicalTargets(targets)
        val localMatch = physical.firstOrNull { it.local == true } ?: targets.firstOrNull { it.local == true }
        val cleanSelf = selfHostId.trim()
        val localFallback = localMatch?.id ?: if (cleanSelf.isNotEmpty()) "host:$cleanSelf" else "local"
        val stripped = stripVirtualTarget(raw, localFallback)
        if (stripped.equals("local", ignoreCase = true)) return localFallback
        val lower = stripped.lowercase()
        val bare = when {
            lower.startsWith("host:") -> stripped.substring(5)
            lower.startsWith("node:") -> stripped.substring(5)
            else -> stripped
        }
        physical.firstOrNull { tr ->
            tr.id == stripped ||
                tr.canonicalId == stripped ||
                tr.id == bare ||
                tr.id == "host:$bare" ||
                tr.canonicalId == "host:$bare" ||
                tr.canonicalId == "node:$bare"
        }?.let { return it.id }
        if (cleanSelf.isNotEmpty() && bare == cleanSelf) return localFallback
        return stripped
    }
    fun findMachineForTarget(target: String?, machines: List<DesktopMachine>, selfHostId: String): DesktopMachine? {
        if (machines.isEmpty()) return null
        val cleanSelf = selfHostId.trim()
        val localFallback = if (cleanSelf.isNotEmpty()) "host:$cleanSelf" else "local"
        val base = stripVirtualTarget(target, localFallback)
        val lower = base.lowercase()
        val bare = when {
            lower.startsWith("host:") -> base.substring(5)
            lower.startsWith("node:") -> base.substring(5)
            else -> base
        }
        for (m in machines) {
            val candidates = listOfNotNull(m.primaryTargetId, m.machineId, m.canonicalId, m.hostId, m.nodeId)
                .map { it.trim() }
                .filter { it.isNotEmpty() }
            if (base in candidates || bare in candidates || "host:$bare" in candidates || "node:$bare" in candidates) {
                return m
            }
        }
        if (lower == "local") return machines.firstOrNull()
        return null
    }
}
@Immutable @Serializable data class DesktopMachine(val machineId: String, val kind: String? = null, val hostId: String? = null, val nodeId: String? = null, val priority: Int? = null, val roleState: String? = null, val name: String? = null, val os: String? = null, val arch: String? = null, val online: Boolean? = null, val powerState: String? = null, val capabilities: List<String>? = null, val primaryTargetId: String? = null, val canonicalId: String? = null, val boundBotIds: List<String>? = null, val screen: ScreenState? = null, val virtualScreens: List<DesktopMachineVirtualScreen>? = null) {
    val resolvedId: String get() = primaryTargetId?.takeIf { it.isNotBlank() } ?: machineId; val displayName: String get() = name?.takeIf { it.isNotBlank() } ?: resolvedId
}
@Immutable @Serializable data class TargetsResp(val clusterActiveHostId: String? = null, val machines: List<DesktopMachine>? = null, val targets: List<DesktopTarget>? = null, val activeTarget: ActiveDesktopTarget? = null, val takeovers: List<TakeoverRequest>? = null)
@Immutable @Serializable data class ClusterBotBadge(val id: String, val name: String? = null, val avatar: String? = null, val color: String? = null)
@Immutable @Serializable data class ClusterHostView(val hostId: String, val name: String, val os: String? = null, val arch: String? = null, val version: String? = null, val commit: String? = null, val installKind: String? = null, val minPeerVersion: String? = null, val updateState: String? = null, val selfBundleSupported: Boolean? = null, val compatStatus: String? = null, val compatReason: String? = null, val requiredVersion: String? = null, val priority: Int = 10, val rank: Int = 1, val isSelf: Boolean = false, val roleState: String = "active", val online: Boolean = true, val lastSyncAt: String? = null, val allowPeerView: Boolean = true, val allowPeerControl: Boolean = true, val allowPeerIntranet: Boolean = true, val priorityTier: String? = null, val priorityWeight: Int? = null, val restrictWorkspaces: Boolean = false, val permissions: List<String>? = null, val maxPermissionMode: String? = null, val activeBots: List<ClusterBotBadge>? = null)
@Immutable @Serializable data class ClusterNodeView(val id: String, val name: String? = null, val os: String? = null, val arch: String? = null, val version: String? = null, val installKind: String? = null, val selfUpdateSupported: Boolean? = null, val updateState: String? = null, val compatStatus: String? = null, val compatReason: String? = null, val requiredVersion: String? = null, val online: Boolean = false, val priorityTier: String? = null, val priorityWeight: Int? = null, val activeTaskCount: Int? = null, val onBattery: Boolean? = null, val rttMs: Int? = null, val permissions: List<String>? = null, val workspaces: List<NodeWorkspace>? = null, val restrictWorkspaces: Boolean = false, val maxPermissionMode: String? = null, val activeBots: List<ClusterBotBadge>? = null) {
    val displayName: String get() = name?.takeIf { it.isNotBlank() } ?: id
}
@Immutable @Serializable data class ClusterMobileView(val deviceId: String, val name: String, val platform: String, val connectedHost: String? = null, val lastSeenAt: String? = null)
@Immutable @Serializable data class SyncConflictDetail(val conflictId: String, val path: String, val localHost: String? = null, val remoteHost: String? = null, val winnerHost: String? = null, val conflictHost: String? = null, val conflictPath: String = "", val status: String = "unresolved", val resolution: String? = null, val resolvedBy: String? = null, val createdAt: String = "", val localPreview: String? = null, val conflictPreview: String? = null, val localMissing: Boolean? = null, val conflictMissing: Boolean? = null)
@Serializable data class SyncConflictsResp(val items: List<SyncConflictDetail>? = null)
@Immutable @Serializable data class MeshPeerItem(val id: String, val name: String, val isSelf: Boolean = false, val isClientDevice: Boolean? = null, val online: Boolean = false, val os: String? = null, val arch: String? = null, val version: String? = null, val commit: String? = null, val installKind: String? = null, val minPeerVersion: String? = null, val updateState: String? = null, val selfBundleSupported: Boolean? = null, val compatStatus: String? = null, val compatReason: String? = null, val requiredVersion: String? = null, val scheduleMode: String = "auto", val scheduleRank: Int = 0, val priorityTier: String? = null, val priorityWeight: Int? = null, val onBattery: Boolean? = null, val activeTaskCount: Int? = null, val rttMs: Int? = null, val allowPeerView: Boolean = true, val allowPeerControl: Boolean = true, val allowPeerIntranet: Boolean = true, val desktopTarget: String? = null, val sourceKind: String? = null, val canRemove: Boolean = false, val workspaces: List<NodeWorkspace>? = null, val restrictWorkspaces: Boolean = false, val harnesses: List<String>? = null, val embeddingModels: List<String>? = null, val embeddingWarm: Boolean? = null, val asrModels: List<String>? = null, val asrWarm: Boolean? = null, val cpuCores: Int? = null, val memoryGb: Int? = null, val hasDiscreteGpu: Boolean? = null, val gpuName: String? = null, val gpuMemoryGb: Int? = null, val computeScore: Int? = null, val recommendedModelHost: Boolean? = null, val permissions: List<String>? = null, val maxPermissionMode: String? = null, val activeBots: List<ClusterBotBadge>? = null, val lastSyncAt: String? = null)
@Serializable data class MeshDeviceScheduleResp(val deviceOrder: List<String> = emptyList(), val onDemandDevices: List<String> = emptyList(), val updatedAt: String? = null, val peers: List<MeshPeerItem>? = null)
@Immutable @Serializable data class PrimaryHostOfflineAlert(val hostId: String = "", val hostName: String = "", val offlineSince: String = "", val alertedAt: String = "", val durationSec: Long = 0L, val priorityTier: String? = null)
@Immutable @Serializable data class SystemAlertActionTarget(val kind: String = "settings", val tab: String = "devices", val subTab: String? = null, val deepLink: String? = null)
@Immutable @Serializable data class SystemAlertMeta(
    val projectId: String? = null,
    val projectName: String? = null,
    val branches: List<String>? = null,
    val failures: Int? = null,
    val accountKey: String? = null,
    val harnessId: String? = null,
    val bucketId: String? = null,
    val level: String? = null,
    val remainingPercent: Int? = null,
    val pausedTasks: Int? = null,
    val count: Int? = null,
    val paths: List<String>? = null,
    val titles: List<String>? = null,
    val fromVersion: String? = null,
    val toVersion: String? = null,
    val reason: String? = null,
)
@Immutable @Serializable data class SystemAlert(
    val id: String = "",
    val code: String = "",
    val severity: String = "warning",
    val title: String? = null,
    val message: String? = null,
    val occurredAt: String? = null,
    val count: Int? = null,
    val fingerprint: String? = null,
    val dismissible: Boolean = false,
    val meta: SystemAlertMeta? = null,
    val actionTarget: SystemAlertActionTarget? = null,
)
@Serializable data class SystemAlertsResp(val alerts: List<SystemAlert>? = null)
@Immutable @Serializable data class PushErrorInfo(val code: String? = null, val message: String? = null, val provider: String? = null, val occurredAt: String? = null)
@Immutable @Serializable data class PushStatusInfo(val configured: Boolean = false, val mode: String = "disabled", val deviceCount: Int = 0, val lastPushError: PushErrorInfo? = null)
@Immutable @Serializable data class ClusterStatus(val selfHostId: String = "", val activeHostId: String = "", val roleState: String = "standalone", val recommendedModelHostId: String? = null, val version: String? = null, val minPeerVersion: String? = null, val minNodeVersion: String? = null, val minClientVersion: String? = null, val offline: Boolean? = null, val hosts: List<ClusterHostView> = emptyList(), val nodes: List<ClusterNodeView> = emptyList(), val peers: List<MeshPeerItem>? = null, val deviceOrder: List<String>? = null, val onDemandDevices: List<String>? = null, val deviceOrderUpdatedAt: String? = null, val mobileClients: List<ClusterMobileView> = emptyList(), val conflicts: List<SyncConflictDetail>? = null, val offlinePrimaryHosts: List<PrimaryHostOfflineAlert>? = null, val lastMergeSummary: String? = null, val lastMergedAt: String? = null, val mesh: MeshStatus? = null)
@Immutable @Serializable data class ClusterManifestHost(val hostId: String = "", val name: String = "", val os: String? = null, val arch: String? = null, val priority: Int = 10, val url: String? = null, val addresses: List<String>? = null, val pubKey: String? = null)
@Immutable @Serializable data class ClusterManifest(val clusterId: String = "", val epoch: Long = 0L, val prevHash: String? = null, val rootPubKey: String? = null, val updatedAt: String? = null, val hosts: List<ClusterManifestHost> = emptyList(), val revokedHostIds: List<String>? = null, val signature: String? = null)
@Serializable data class BotMergeItem(val botId: String = "", val classification: String = "", val localName: String? = null, val remoteName: String? = null, val localDescription: String? = null, val remoteDescription: String? = null, val localScheduleCount: Int = 0, val remoteScheduleCount: Int = 0, val remoteUpdatedAt: String? = null, val suggestedRenameId: String? = null, val defaultStrategy: String? = null, val strategyOptions: List<String>? = null, val diffFields: List<String>? = null) {
    val requiresResolution: Boolean
        get() = classification == "collision" || !strategyOptions.isNullOrEmpty()
}
@Serializable data class ProjectMergeItem(val projectId: String = "", val localProjectId: String? = null, val remoteProjectId: String? = null, val classification: String = "", val localName: String? = null, val remoteName: String? = null, val localRootCommit: String? = null, val remoteRootCommit: String? = null, val suggestion: String? = null, val suggestedRenameId: String? = null, val defaultStrategy: String? = null, val strategyOptions: List<String>? = null) {
    val resolutionKey: String
        get() = if (classification == "same_repo_different_id") { remoteProjectId?.takeIf { it.isNotBlank() } ?: localProjectId?.takeIf { it.isNotBlank() } ?: projectId } else { projectId }
    val requiresResolution: Boolean
        get() = classification == "id_collision_different_repo" ||
            classification == "same_repo_different_id" ||
            !strategyOptions.isNullOrEmpty()
}
@Serializable data class JoinMergeSummary(val botsAddFromRemote: Int = 0, val botsKeepLocalOnly: Int = 0, val botsIdentical: Int = 0, val botsCollision: Int = 0, val projectsAddFromRemote: Int = 0, val projectsKeepLocalOnly: Int = 0, val projectsIdentical: Int = 0, val projectsUpdateFromRemote: Int = 0, val projectsIdCollisionDifferentRepo: Int = 0, val projectsSameRepoDifferentId: Int = 0, val requiresResolution: Boolean = false) {
    val totalNew: Int get() = botsAddFromRemote + projectsAddFromRemote + projectsUpdateFromRemote; val totalLocal: Int get() = botsKeepLocalOnly + projectsKeepLocalOnly; val totalIdentical: Int get() = botsIdentical + projectsIdentical; val totalConflicts: Int get() = botsCollision + projectsIdCollisionDifferentRepo + projectsSameRepoDifferentId
}
@Serializable data class JoinMergePlan(val localHostId: String = "", val remoteHostId: String? = null, val generatedAt: String = "", val bots: List<BotMergeItem> = emptyList(), val projects: List<ProjectMergeItem> = emptyList(), val summary: JoinMergeSummary = JoinMergeSummary())
@Serializable data class JoinResolutionChoice(val strategy: String, val newId: String? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap { put("strategy", strategy.trim()); newId?.trim()?.takeIf { it.isNotEmpty() }?.let { put("newId", it) } }
}
@Serializable data class ClusterJoinPreviewRequest(val peerUrl: String, val peerToken: String? = null, val peerId: String? = null, val peerLabel: String? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap { put("peerUrl", peerUrl.trim()); peerToken?.trim()?.takeIf { it.isNotEmpty() }?.let { put("peerToken", it) }; peerId?.trim()?.takeIf { it.isNotEmpty() }?.let { put("peerId", it) }; peerLabel?.trim()?.takeIf { it.isNotEmpty() }?.let { put("peerLabel", it) } }
}
@Serializable data class ClusterJoinPreviewResponse(val ok: Boolean = false, val dryRun: Boolean = true, val remoteHostId: String = "", val remoteVersion: String? = null, val remoteMinPeerVersion: String? = null, val compatStatus: String? = null, val compatReason: String? = null, val requiredVersion: String? = null, val plan: JoinMergePlan = JoinMergePlan(), val remoteManifest: ClusterManifest? = null)
@Serializable data class ClusterJoinPeerSummary(val id: String? = null, val label: String? = null, val url: String = "", val priority: Int? = null)
@Serializable data class ClusterProjectCollision(val projectId: String = "", val localRootCommit: String? = null, val remoteRootCommit: String? = null, val reason: String? = null)
@Serializable data class ClusterJoinAppliedSummary(val changed: Boolean = false, val added: List<String>? = null, val updated: List<String>? = null, val deleted: List<String>? = null, val skippedBots: List<String>? = null, val projectCollisions: List<ClusterProjectCollision>? = null)
@Serializable data class ClusterSyncSummary(val direction: String = "", val peerUrl: String? = null, val portableBots: Int = 0, val configChanged: Boolean = false, val filesChecked: Int = 0, val filesSynced: Int = 0, val messagesSynced: Int = 0, val sessionsSynced: Int = 0, val routineRunsSynced: Int = 0, val conflicts: List<JsonElement>? = null, val completedAt: String? = null)
@Serializable data class ClusterJoinRequest(val peerUrl: String, val peerToken: String? = null, val peerId: String? = null, val peerLabel: String? = null, val priority: Int? = null, val botResolutions: Map<String, JoinResolutionChoice> = emptyMap(), val projectResolutions: Map<String, JoinResolutionChoice> = emptyMap()) {
    fun toBodyMap(): Map<String, Any?> = buildMap { put("peerUrl", peerUrl.trim()); peerToken?.trim()?.takeIf { it.isNotEmpty() }?.let { put("peerToken", it) }; peerId?.trim()?.takeIf { it.isNotEmpty() }?.let { put("peerId", it) }; peerLabel?.trim()?.takeIf { it.isNotEmpty() }?.let { put("peerLabel", it) }; priority?.takeIf { it > 0 }?.let { put("priority", it) }; if (botResolutions.isNotEmpty()) { put("botResolutions", botResolutions.mapValues { (_, v) -> v.toBodyMap() }) }; if (projectResolutions.isNotEmpty()) { put("projectResolutions", projectResolutions.mapValues { (_, v) -> v.toBodyMap() }) } }
}
@Serializable data class ClusterJoinResponse(val ok: Boolean = false, val peer: ClusterJoinPeerSummary? = null, val plan: JoinMergePlan = JoinMergePlan(), val applied: ClusterJoinAppliedSummary? = null, val pull: ClusterSyncSummary? = null, val push: ClusterSyncSummary? = null, val manifest: ClusterManifest? = null)
@Serializable data class ActiveTargetResp(val activeTarget: ActiveDesktopTarget? = null)
@Serializable data class CommandsResp(val commands: List<SlashCommandItem>? = null)
@Serializable data class MentionsResp(val items: List<MentionCandidate>? = null)
@Serializable data class TunnelStartResp(val url: String? = null, val token: String? = null, val matchedLink: String? = null, val error: String? = null, val errorCode: String? = null, val detail: String? = null, val peerId: String? = null, val retryable: Boolean? = null, val httpStatus: Int? = null)
@Serializable data class TunnelRaceCandidate(val link: String, val token: String = "")
@Serializable data class TunnelRaceSpec(val candidates: List<TunnelRaceCandidate>, val directTimeoutMs: Int = 1000, val staggerMs: Int = 150, val directOnly: Boolean = false, val onCellular: Boolean = false, val probePath: String = "", val primaryPeerId: String = "")
enum class StageKind(val raw: String) {
    NEW("new"),
    FILES("files"),
    FILE("file"),
    DESKTOP("desktop"),
    DESKTOP_GRID("desktop_grid"),
    TASK("task"),
    RIPPLE("ripple"),
    TERMINAL("terminal"),
    BROWSER("browser"),
    ARTIFACT("artifact"),
    MCP_APP("mcp_app");
    companion object {
        fun fromRaw(raw: String?): StageKind {
            val clean = raw?.trim()?.lowercase().orEmpty()
            return when (clean) {
                "mcp-app", "mcp_app" -> MCP_APP
                else -> entries.firstOrNull { it.raw == clean } ?: FILES
            }
        }
    }
}
@Immutable @Serializable data class StageRef(val id: String? = null, val kind: String = "files", val title: String? = null, val subtitle: String? = null, val path: String? = null, val url: String? = null, val resourceUri: String? = null, val target: String? = null, val taskId: String? = null, val rippleId: String? = null, val terminalId: String? = null, val closable: Boolean? = null, val createdAt: String? = null) {
    val resolvedKind: StageKind get() = StageKind.fromRaw(kind)
    val resolvedId: String
        get() {
            val explicit = id?.trim().orEmpty(); if (explicit.isNotEmpty()) return explicit
            return when (resolvedKind) {
                StageKind.FILES -> "files"; StageKind.FILE -> "file:${path.orEmpty()}"
                StageKind.DESKTOP -> { val dest = target?.trim().orEmpty().ifEmpty { "local" }; if (dest == "local") "desktop" else "desktop:$dest" }
                StageKind.DESKTOP_GRID -> "desktop_grid"; StageKind.TASK -> "task:${taskId.orEmpty().ifEmpty { "default" }}"; StageKind.RIPPLE -> "ripple:${rippleId.orEmpty().ifEmpty { "default" }}"; StageKind.TERMINAL -> "terminal:${terminalId.orEmpty().ifEmpty { "default" }}"; StageKind.NEW -> "new"
                StageKind.BROWSER -> {
                    val dest = target?.trim().orEmpty().ifEmpty { "local" }; val parsed = parseLoopbackHttpLink(url.orEmpty())
                    val portFromColon = url?.trim()?.takeIf { it.startsWith(":") }
                        ?.drop(1)?.takeWhile { it.isDigit() }?.toIntOrNull() ?: 0
                    val port = parsed?.port ?: portFromColon; if (port > 0) "browser:$dest:$port" else "browser:${url.orEmpty().ifEmpty { "default" }}"
                }
                StageKind.ARTIFACT -> "artifact:${path.orEmpty().ifEmpty { title.orEmpty().ifEmpty { "default" } }}"; StageKind.MCP_APP -> "mcp_app:${resourceUri.orEmpty().ifEmpty { title.orEmpty().ifEmpty { "default" } }}"
            }
        }
}
@Immutable data class StageTab(val id: String, val kind: StageKind, val rawKind: String, val title: String, val subtitle: String? = null, val botId: String? = null, val path: String? = null, val url: String? = null, val resourceUri: String? = null, val target: String? = null, val taskId: String? = null, val rippleId: String? = null, val terminalId: String? = null, val closable: Boolean = true) { val isDesktop: Boolean get() = kind == StageKind.DESKTOP; val isMediaFile: Boolean get() = kind == StageKind.FILE && url?.trim().orEmpty().startsWith("/api/media/") }
@Immutable @Serializable data class TerminalSession(val id: String = "", val botId: String = "", val taskId: String? = null, val title: String = "", val target: String = "local", val targetName: String? = null, val cwd: String = "", val shell: String = "", val status: String = "running", val disconnectReason: String? = null, val exitCode: Int? = null, val cols: Int = 80, val rows: Int = 24, val createdAt: String = "", val lastActivityAt: String = "")
@Immutable @Serializable data class TerminalTarget(val id: String = "", val name: String = "", val local: Boolean = false, val kind: String = "", val os: String? = null, val arch: String? = null, val online: Boolean = true) {
    val displayName: String get() = name.takeIf { it.isNotBlank() } ?: id
}
@Serializable data class TerminalTargetsResponse(val targets: List<TerminalTarget>? = null)
@Serializable data class TerminalSessionEnvelope(val terminal: TerminalSession = TerminalSession())
@Serializable data class TerminalListResponse(val terminals: List<TerminalSession>? = null)
@Serializable data class HandbackTerminalResponse(val terminalId: String = "", val botId: String = "", val taskId: String? = null, val lineCount: Int = 0, val truncated: Boolean? = null, val wokeBot: Boolean = false)
@Immutable @Serializable data class WorkspaceFileEntry(val name: String, val path: String, val isDir: Boolean = false, val isShared: Boolean? = null, val size: Long = 0L, val modTime: String? = null, val mimeType: String? = null) { val id: String get() = path }
@Serializable data class WorkspaceListResult(val botId: String = "", val path: String = "", val parent: String? = null, val root: String? = null, val truncated: Boolean? = null, val entries: List<WorkspaceFileEntry> = emptyList())
@Serializable data class WorkspaceFileContent(val botId: String = "", val path: String = "", val name: String = "", val size: Long = 0L, val modTime: String? = null, val mimeType: String = "application/octet-stream", val kind: String = "binary", val language: String = "", val content: String? = null, val truncated: Boolean? = null)
@Immutable @Serializable data class XlsxSheet(val name: String = "", val rows: List<List<String>> = emptyList(), val totalRows: Int = 0, val totalCols: Int = 0, val truncated: Boolean = false)
@Immutable @Serializable data class XlsxWorkbook(val sheets: List<XlsxSheet> = emptyList(), val sheetCount: Int = 0, val truncated: Boolean = false)
@Immutable @Serializable data class PinnedArtifact(
    val botId: String = "",
    val path: String = "",
    val title: String? = null,
    val mimeType: String? = null,
    val pinnedBy: String? = null,
    val pinnedAt: String? = null,
    val updatedAt: String = "",
    val deleted: Boolean = false,
    val originHost: String? = null,
    val fileModTime: String? = null,
    val fileSize: Long = 0L,
    val missing: Boolean = false,
) {
    val displayTitle: String get() = title?.trim()?.takeIf { it.isNotEmpty() } ?: path.substringAfterLast('/').ifEmpty { path }
}
@Serializable data class PinnedArtifactsResp(val botId: String = "", val artifacts: List<PinnedArtifact> = emptyList())
@Serializable data class WorkspaceFileTicketResp(val ticket: String = "", val expiresIn: Int? = null)
@Serializable data class StageOpenEvent(val id: String? = null, val kind: String = "files", val title: String? = null, val subtitle: String? = null, val botId: String? = null, val path: String? = null, val url: String? = null, val resourceUri: String? = null, val target: String? = null, val taskId: String? = null, val rippleId: String? = null, val closable: Boolean? = null, val autoOpen: Boolean? = null, val createdAt: String? = null)
@Immutable data class PendingChatInsert(val seq: Int, val text: String, val botId: String? = null)
@Immutable @Serializable data class UpdateConfig(val autoCheck: Boolean = true, val autoApply: Boolean = true, val autoFollowPeers: Boolean = true, val interval: String = "6h", val channel: String = "stable", val proxy: String? = null)
@Immutable @Serializable data class UpdateCompatInfo(val minClientVersion: String? = null, val hardGate: Boolean? = null)
@Immutable @Serializable data class UpdateReleaseInfo(val version: String = "", val build: Long? = null, val tag: String = "", val name: String? = null, val url: String = "", val notes: String? = null, val publishedAt: String? = null, val prerelease: Boolean? = null, val minClientVersion: String? = null, val compat: UpdateCompatInfo? = null, val rolloutPercent: Int? = null, val yanked: Boolean? = null, val fallbackUrls: List<String>? = null)
@Immutable @Serializable data class UpdateDrainStatus(val activeTurns: Int = 0, val queuedTurns: Int = 0, val activeTasks: Int = 0, val pendingInputs: Int = 0, val startedAt: String? = null, val idleSeconds: Int = 0) { val total: Int get() = activeTurns + queuedTurns + activeTasks }
@Immutable @Serializable data class UpdateStatus(val currentVersion: String = "", val state: String = "idle", val hasUpdate: Boolean = false, val latest: UpdateReleaseInfo? = null, val checkedAt: String? = null, val error: String? = null, val errorCode: String? = null, val config: UpdateConfig = UpdateConfig(), val selfUpdateSupported: Boolean = false, val selfUpdateReason: String? = null, val installKind: String? = null, val targetVersion: String? = null, val sourcePeer: String? = null, val localSource: Boolean = false, val progress: Int = 0, val drain: UpdateDrainStatus? = null, val rolledBackFrom: String? = null, val rollbackReason: String? = null, val approvalId: String? = null, val approvalBotId: String? = null, val approvalTaskId: String? = null, val hostId: String? = null, val hostName: String? = null, val applyMode: String? = null) {
    val isApplying: Boolean
        get() = state == "downloading" || state == "verifying" || state == "waiting_idle" || state == "draining" || state == "restarting"
    val activeJobCount: Int
        get() = drain?.total ?: 0
}
@Immutable @Serializable data class ProjectRelay(val mode: String = "hub_mirror", val url: String = "", val refNamespace: String = "refs/nodes", val credEnvVar: String = "") {
    val effectiveMode: String
        get() = if (mode.trim().lowercase() == "external") "external" else "hub_mirror"
    val effectiveRefNamespace: String
        get() = refNamespace.trim().ifEmpty { "refs/nodes" }
    fun toBodyMap(): Map<String, Any?> = buildMap { put("mode", effectiveMode); if (url.trim().isNotEmpty()) put("url", url.trim()); put("refNamespace", effectiveRefNamespace); if (credEnvVar.trim().isNotEmpty()) put("credEnvVar", credEnvVar.trim()) }
}
@Immutable @Serializable data class ProjectUpstream(val url: String = "", val mirrorFetch: Boolean? = null, val intervalSec: Int = 0, val credEnvVar: String = "") {
    val shouldMirrorFetch: Boolean
        get() = url.trim().isNotEmpty() && (mirrorFetch != false)
    val effectiveIntervalSec: Int
        get() = if (intervalSec > 0) intervalSec else 300
    fun toBodyMap(): Map<String, Any?> = buildMap { put("url", url.trim()); mirrorFetch?.let { put("mirrorFetch", it) }; if (intervalSec > 0) put("intervalSec", intervalSec); if (credEnvVar.trim().isNotEmpty()) put("credEnvVar", credEnvVar.trim()) }
}
@Immutable @Serializable data class ProjectSyncPolicy(val autoPush: Boolean? = null, val autoFetch: Boolean? = null, val intervalSec: Int = 0, val shadowWip: Boolean = false, val autoFastForward: String = "clean_current") {
    val isAutoPush: Boolean get() = autoPush != false; val isAutoFetch: Boolean get() = autoFetch != false; val effectiveIntervalSec: Int get() = if (intervalSec > 0) intervalSec else 60
    val effectiveAutoFastForward: String
        get() = when (autoFastForward.trim().lowercase()) {
            "off" -> "off"; "non_current" -> "non_current"
            "clean_current" -> "clean_current"
            else -> "clean_current"
        }
    fun toBodyMap(): Map<String, Any?> = buildMap { put("autoPush", isAutoPush); put("autoFetch", isAutoFetch); put("intervalSec", effectiveIntervalSec); put("shadowWip", shadowWip); put("autoFastForward", effectiveAutoFastForward) }
}
@Immutable @Serializable data class ProjectConfig(val id: String = "", val name: String = "", val description: String = "", val defaultBranch: String = "", val rootCommit: String = "", val canonicalOrigin: String = "", val relay: ProjectRelay = ProjectRelay(), val upstream: ProjectUpstream? = null, val sync: ProjectSyncPolicy = ProjectSyncPolicy(), val createdAt: String = "", val updatedAt: String = "") {
    val displayName: String get() = name.trim().ifEmpty { id }; val hasUpstream: Boolean get() = upstream?.url?.trim()?.isNotEmpty() == true
}
@Immutable @Serializable data class ProjectMount(val nodeId: String = "", val nodeName: String = "", val online: Boolean = false, val workspaceId: String = "", val path: String = "", val currentBranch: String = "", val dirty: Boolean = false, val syncEnabled: Boolean = true, val lastSyncAt: String = "", val lastError: String = "", val autoFastForward: String? = null, val shadowWip: Boolean? = null) {
    val displayNodeName: String get() = nodeName.trim().ifEmpty { nodeId }
}
@Immutable @Serializable data class ProjectBranchRef(val name: String = "", val fullRef: String = "", val sha: String = "", val shortSha: String = "", val author: String = "", val subject: String = "", val committedAt: String = "") {
    val displayShortSha: String get() = shortSha.ifEmpty { sha.take(7) }
}
@Immutable @Serializable data class ProjectNodeStatus(val nodeId: String = "", val branches: List<ProjectBranchRef> = emptyList(), val tags: List<ProjectBranchRef> = emptyList(), val wipRefs: List<ProjectBranchRef> = emptyList(), val updatedAt: String = "")
@Immutable @Serializable data class ProjectUpstreamMirrorState(val url: String = "", val defaultBranch: String = "", val branches: List<ProjectBranchRef> = emptyList(), val tags: List<ProjectBranchRef> = emptyList(), val updatedAt: String = "")
@Immutable @Serializable data class ProjectBranchNodeComparison(val nodeId: String = "", val fullRef: String = "", val sha: String = "", val shortSha: String = "", val ahead: Int = 0, val behind: Int = 0, val status: String = "synced", val committedAt: String = "") {
    val displayShortSha: String get() = shortSha.ifEmpty { sha.take(7) }
}
@Immutable @Serializable data class ProjectBranchComparison(val branch: String = "", val baselineRef: String = "", val baselineName: String = "", val baselineSha: String = "", val diverged: Boolean = false, val nodes: List<ProjectBranchNodeComparison> = emptyList())
@Immutable @Serializable data class ProjectStatus(val projectId: String = "", val exists: Boolean = false, val defaultBranch: String = "", val rootCommit: String = "", val updatedAt: String = "", val upstream: ProjectUpstreamMirrorState? = null, val nodes: List<ProjectNodeStatus> = emptyList(), val comparisons: List<ProjectBranchComparison> = emptyList())
@Immutable @Serializable data class ProjectView(val config: ProjectConfig = ProjectConfig(), val mounts: List<ProjectMount> = emptyList(), val mirror: ProjectStatus? = null) { val id: String get() = config.id }
@Serializable data class ProjectsResp(val projects: List<ProjectView> = emptyList())
@Serializable data class ProjectLogEntry(val sha: String = "", val shortSha: String = "", val author: String = "", val email: String = "", val date: String = "", val subject: String = "") {
    val displayShortSha: String get() = shortSha.ifEmpty { sha.take(7) }
}
@Serializable data class ProjectLogResp(val projectId: String = "", val ref: String = "", val commits: List<ProjectLogEntry> = emptyList())
@Serializable data class ProjectDiffFile(val path: String = "", val status: String = "", val additions: Int = 0, val deletions: Int = 0)
@Serializable data class ProjectDiffResult(val projectId: String = "", val fromRef: String = "", val toRef: String = "", val files: List<ProjectDiffFile> = emptyList(), val patch: String = "", val truncated: Boolean = false)
@Serializable data class ProjectUpstreamFetchResult(val projectId: String = "", val upstreamUrl: String = "", val defaultBranch: String = "", val rootCommit: String = "", val branchCount: Int = 0, val tagCount: Int = 0, val changed: Boolean = false, val updatedAt: String = "")
@Serializable data class ProjectPushResult(val pushed: Boolean = false, val deferred: Boolean = false, val busyOp: String = "", val refsDigest: String = "", val pushedRefs: List<String> = emptyList(), val wipRef: String = "", val wipSkippedSensitive: Int = 0, val rootCommit: String = "")
@Serializable data class ProjectFastForwardAction(val branch: String = "", val fromSha: String = "", val toSha: String = "", val source: String = "")
@Serializable data class ProjectFetchResult(val fetched: Boolean = false, val deferred: Boolean = false, val busyOp: String = "", val updatedRefs: List<String> = emptyList(), val fastForwarded: List<ProjectFastForwardAction> = emptyList(), val skippedFf: List<String> = emptyList())
@Serializable data class ProjectNodeSyncResult(val nodeId: String = "", val ok: Boolean = false, val push: ProjectPushResult? = null, val fetch: ProjectFetchResult? = null, val error: String = "")
@Serializable data class ProjectSyncResult(val projectId: String = "", val upstream: ProjectUpstreamFetchResult? = null, val nodes: List<ProjectNodeSyncResult> = emptyList())
@Serializable data class ProjectRepoProbe(val isGit: Boolean = false, val repoRoot: String = "", val commonDir: String = "", val gitDir: String = "", val rootCommit: String = "", val canonicalOrigin: String = "", val originUrl: String = "", val defaultBranch: String = "", val currentBranch: String = "", val headSha: String = "", val dirty: Boolean = false, val busyOp: String = "")
@Serializable data class ProjectAttachResult(val attached: Boolean? = null, val workspaceId: String = "", val probe: ProjectRepoProbe? = null, val config: ProjectConfig? = null, val mounts: List<ProjectMount>? = null, val mirror: ProjectStatus? = null)
@Serializable data class ProjectCheckoutResult(val targetDir: String = "", val clonedFrom: String = "", val originUrl: String = "", val relayUrl: String = "", val currentBranch: String = "", val headSha: String = "", val rootCommit: String = "", val workspaceId: String = "")
@Serializable data class ProjectInitialMountRequest(val nodeId: String = "local", val workspaceId: String = "", val path: String = "") {
    fun toBodyMap(): Map<String, Any?> = buildMap { put("nodeId", nodeId.trim().ifEmpty { "local" }); if (workspaceId.trim().isNotEmpty()) put("workspaceId", workspaceId.trim()); if (path.trim().isNotEmpty()) put("path", path.trim()) }
}
@Serializable data class CreateProjectRequest(val id: String, val name: String = "", val description: String = "", val defaultBranch: String = "", val relay: ProjectRelay = ProjectRelay(), val upstream: ProjectUpstream? = null, val sync: ProjectSyncPolicy = ProjectSyncPolicy(), val initialMount: ProjectInitialMountRequest? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap { put("id", id.trim()); if (name.trim().isNotEmpty()) put("name", name.trim()); if (description.trim().isNotEmpty()) put("description", description.trim()); if (defaultBranch.trim().isNotEmpty()) put("defaultBranch", defaultBranch.trim()); put("relay", relay.toBodyMap()); upstream?.let { u -> if (u.url.trim().isNotEmpty()) { put("upstream", u.toBodyMap()) } }; put("sync", sync.toBodyMap()); initialMount?.let { put("initialMount", it.toBodyMap()) } }
}
@Serializable data class UpdateProjectRequest(val name: String? = null, val description: String? = null, val defaultBranch: String? = null, val relay: ProjectRelay? = null, val upstream: ProjectUpstream? = null, val sync: ProjectSyncPolicy? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap { name?.let { put("name", it.trim()) }; description?.let { put("description", it.trim()) }; defaultBranch?.let { put("defaultBranch", it.trim()) }; relay?.let { put("relay", it.toBodyMap()) }; upstream?.let { put("upstream", it.toBodyMap()) }; sync?.let { put("sync", it.toBodyMap()) } }
}
@Serializable data class AttachProjectRequest(val nodeId: String = "local", val workspaceId: String = "", val path: String = "", val syncEnabled: Boolean = true, val autoFastForward: String = "", val shadowWip: Boolean? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap { put("nodeId", nodeId.trim().ifEmpty { "local" }); if (workspaceId.trim().isNotEmpty()) put("workspaceId", workspaceId.trim()); if (path.trim().isNotEmpty()) put("path", path.trim()); put("syncEnabled", syncEnabled); if (autoFastForward.trim().isNotEmpty()) put("autoFastForward", autoFastForward.trim()); shadowWip?.let { put("shadowWip", it) } }
}
@Serializable data class CheckoutProjectRequest(val nodeId: String = "local", val targetDir: String, val workspaceName: String = "", val fromRef: String = "", val branch: String = "", val allowUpstream: Boolean = true, val registerWorkspace: Boolean = true) {
    fun toBodyMap(): Map<String, Any?> = buildMap { put("nodeId", nodeId.trim().ifEmpty { "local" }); put("targetDir", targetDir.trim()); if (workspaceName.trim().isNotEmpty()) put("workspaceName", workspaceName.trim()); if (fromRef.trim().isNotEmpty()) put("fromRef", fromRef.trim()); if (branch.trim().isNotEmpty()) put("branch", branch.trim()); put("allowUpstream", allowUpstream); put("registerWorkspace", registerWorkspace) }
}
@Serializable data class SyncProjectRequest(val nodeIds: List<String> = emptyList(), val direction: String = "both", val fetchUpstream: Boolean? = null, val autoFastForward: String = "") {
    fun toBodyMap(): Map<String, Any?> = buildMap { if (nodeIds.isNotEmpty()) put("nodeIds", nodeIds); put("direction", direction.trim().ifEmpty { "both" }); fetchUpstream?.let { put("fetchUpstream", it) }; if (autoFastForward.trim().isNotEmpty()) put("autoFastForward", autoFastForward.trim()) }
}
fun JsonElement?.asDisplayString(): String? {
    val p = this as? JsonPrimitive ?: return null
    if (p is JsonNull) return null
    if (p.isString) return p.content
    val c = p.content
    if (c == "true" || c == "false") return c
    var hasFloatChar = false
    for (i in 0 until c.length) {
        val ch = c[i]
        if (ch == '.' || ch == 'e' || ch == 'E') {
            hasFloatChar = true
            break
        }
    }
    if (!hasFloatChar && c.isNotEmpty()) {
        p.intOrNull?.let { return c }
    }
    p.doubleOrNull?.let { d -> return if (d % 1.0 == 0.0) d.toLong().toString() else d.toString() }
    return p.contentOrNull
}
fun JsonElement?.asBoolValue(): Boolean? = (this as? JsonPrimitive)?.booleanOrNull
fun JsonElement?.asStringList(): List<String>? { val arr = this as? JsonArray ?: return null; return arr.mapNotNull { it.asDisplayString() } }
fun anyToJsonElement(value: Any?): JsonElement = when (value) {
    null -> JsonNull; is JsonElement -> value; is Boolean -> JsonPrimitive(value); is Number -> JsonPrimitive(value); is String -> JsonPrimitive(value); is Map<*, *> -> JsonObject(value.entries.associate { (k, v) -> k.toString() to anyToJsonElement(v) }); is Iterable<*> -> JsonArray(value.map { anyToJsonElement(it) })
    is Array<*> -> JsonArray(value.map { anyToJsonElement(it) })
    else -> JsonPrimitive(value.toString())
}
fun mapToJsonObject(map: Map<String, Any?>): JsonObject = JsonObject(map.mapValues { (_, v) -> anyToJsonElement(v) })
@Immutable @Serializable data class VaultSecretPayload(val password: String? = null, val env: Map<String, String>? = null, val privateKey: String? = null, val passphrase: String? = null, val totpSecret: String? = null, val customFields: Map<String, String>? = null, val note: String? = null, val passkeyPrivateKey: String? = null, val recoveryCodes: List<String>? = null, val otpType: String? = null, val otpCounter: Long? = null, val otpAlgorithm: String? = null, val otpDigits: Int? = null, val otpPeriod: Int? = null)
@Immutable @Serializable data class VaultItemSummary(val id: String, val kind: String, val subkind: String? = null, val title: String, val subtitle: String? = null, val url: String? = null, val hosts: List<String> = emptyList(), val username: String? = null, val envKeys: List<String> = emptyList(), val customFieldKeys: List<String> = emptyList(), val sshPublicKey: String? = null, val sshFingerprint: String? = null, val sshAlgorithm: String? = null, val sshHost: String? = null, val sshPort: Int? = null, val targetNodeId: String? = null, val tags: List<String> = emptyList(), val autoApprove: Boolean = true, val allowedBots: List<String> = emptyList(), val hasTotp: Boolean = false, val hasNote: Boolean = false, val passkeyRpId: String? = null, val passkeyRpName: String? = null, val passkeyCredentialId: String? = null, val passkeyUserHandle: String? = null, val passkeyUserDisplayName: String? = null, val passkeyAlgorithm: Int? = null, val passkeySignCount: Long? = null, val passkeyTransports: List<String> = emptyList(), val passkeyBackupEligible: Boolean = false, val passkeyBackupState: Boolean = false, val otpType: String? = null, val otpCounter: Long? = null, val hasRecoveryCodes: Boolean = false, val externalSource: String? = null, val keyId: String = "", val pqProtected: Boolean = true, val originHost: String? = null, val originPeerId: String? = null, val lastUsedAt: String? = null, val lastUsedBy: String? = null, val usageCount: Int = 0, val createdAt: String = "", val updatedAt: String = "")
@Immutable @Serializable data class VaultRevealedItem(val item: VaultItemSummary, val secret: VaultSecretPayload = VaultSecretPayload(), val totpCode: String? = null, val totpNextCode: String? = null, val totpRemainingSec: Int? = null, val otpType: String? = null) {
    fun normalizedOtpType(): String {
        val raw = (otpType ?: secret.otpType ?: item.otpType ?: "totp").trim().lowercase()
        return raw.ifEmpty { "totp" }
    }

    fun isHotp(): Boolean = normalizedOtpType() == "hotp"

    fun isTimeBasedOtp(): Boolean = (item.hasTotp || !totpCode.isNullOrBlank()) && !isHotp()

    fun resolvedOtpPeriod(): Int = (secret.otpPeriod ?: 30).coerceAtLeast(1)

    fun resolvedOtpCounter(): Long = maxOf(item.otpCounter ?: 0L, secret.otpCounter ?: 0L)

    fun applyingOTPResult(result: VaultOTPResult, advancedCounter: Boolean): VaultRevealedItem {
        val resolvedType = (result.otpType.ifBlank { otpType ?: secret.otpType ?: item.otpType ?: "totp" })
            .trim()
            .lowercase()
            .ifEmpty { "totp" }
        val baseCounter = resolvedOtpCounter()
        return if (resolvedType == "hotp" && advancedCounter) {
            val hasNext = !result.nextCode.isNullOrEmpty()
            val nextCode = if (hasNext) result.nextCode else result.code
            val nextCounter = if (hasNext) {
                (result.counter ?: baseCounter) + 1L
            } else {
                result.counter ?: (baseCounter + 1L)
            }
            copy(
                item = item.copy(otpType = resolvedType, otpCounter = nextCounter),
                secret = secret.copy(otpType = resolvedType, otpCounter = nextCounter),
                totpCode = nextCode,
                totpNextCode = if (hasNext) null else result.nextCode,
                totpRemainingSec = null,
                otpType = resolvedType,
            )
        } else {
            val nextPeriod = result.period?.takeIf { it > 0 } ?: secret.otpPeriod
            val nextCounter = if (resolvedType == "hotp" && result.counter != null) result.counter else item.otpCounter
            val nextSecretCounter = if (resolvedType == "hotp" && result.counter != null) result.counter else secret.otpCounter
            copy(
                item = item.copy(otpType = resolvedType, otpCounter = nextCounter),
                secret = secret.copy(otpType = resolvedType, otpPeriod = nextPeriod, otpCounter = nextSecretCounter),
                totpCode = result.code,
                totpNextCode = result.nextCode,
                totpRemainingSec = result.remainingSec,
                otpType = resolvedType,
            )
        }
    }
}
data class VaultOTPRequest(val itemId: String? = null, val url: String? = null, val domain: String? = null, val username: String? = null, val advanceCounter: Boolean? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap {
        itemId?.takeIf { it.isNotBlank() }?.let { put("itemId", it) }
        url?.takeIf { it.isNotBlank() }?.let { put("url", it) }
        domain?.takeIf { it.isNotBlank() }?.let { put("domain", it) }
        username?.takeIf { it.isNotBlank() }?.let { put("username", it) }
        if (advanceCounter == true) put("advanceCounter", true)
    }
}
@Immutable @Serializable data class VaultOTPResult(val itemId: String = "", val title: String = "", val otpType: String = "", val code: String = "", val nextCode: String? = null, val remainingSec: Int? = null, val period: Int? = null, val counter: Long? = null, val recoveryCodesCount: Int = 0)
@Immutable data class VaultOTPCountdownAnchor(val initialRemainingSec: Int, val period: Int = 30, val fetchedAtMs: Long, val retryAfterMs: Long? = null) {
    private val safeInitialRemainingSec: Int get() = initialRemainingSec.coerceAtLeast(0)
    val safePeriod: Int get() = period.coerceAtLeast(1)

    fun remainingSeconds(nowMs: Long): Int {
        if (nowMs < fetchedAtMs) return 0
        val elapsedSec = ((nowMs - fetchedAtMs) / 1000L).toInt()
        return (safeInitialRemainingSec - elapsedSec).coerceAtLeast(0)
    }

    fun progress(nowMs: Long): Float {
        val rem = remainingSeconds(nowMs)
        return (rem.toFloat() / safePeriod.toFloat()).coerceIn(0f, 1f)
    }

    fun needsRefresh(nowMs: Long): Boolean {
        if (remainingSeconds(nowMs) > 0) return false
        val retry = retryAfterMs
        if (retry != null && nowMs < retry) return false
        return true
    }
}
@Immutable @Serializable data class VaultAuditEntry(val id: Long = 0, val itemId: String = "", val itemTitle: String = "", val actorKind: String = "", val actorId: String = "", val callerCwd: String? = null, val action: String = "", val createdAt: String = "")
@Immutable @Serializable data class VaultStatus(val unlocked: Boolean = true, val suite: String = "pqc-v1", val activeKeyId: String = "", val keyCount: Int = 0, val kemPublicFingerprint: String = "", val totalItems: Int = 0, val systemKeyCount: Int = 0, val sshKeyCount: Int = 0, val websiteLoginCount: Int = 0, val passkeyCount: Int = 0, val personalInfoCount: Int = 0, val externalAgentEnabled: Boolean = true, val externalAgentTokenPath: String? = null, val sshAgentSockEnabled: Boolean = false, val sshAgentSockPath: String? = null, val pendingConflictCount: Int = 0, val recentAudit: List<VaultAuditEntry> = emptyList())
@Immutable @Serializable data class VaultConflictVersionView(val revision: String = "", val originHost: String? = null, val originPeerId: String? = null, val updatedAt: String = "", val deletedAt: String? = null, val isDeleted: Boolean = false, val isLocalOrigin: Boolean = false, val summary: VaultItemSummary = VaultItemSummary(id = "", kind = "", title = ""))
@Immutable @Serializable data class VaultSyncConflict(val conflictId: String = "", val itemId: String = "", val kind: String = "", val subkind: String? = null, val title: String = "", val baseRevision: String? = null, val detectedAt: String = "", val localVersion: VaultConflictVersionView = VaultConflictVersionView(), val remoteVersion: VaultConflictVersionView = VaultConflictVersionView(), val conflictFields: List<String> = emptyList(), val fieldDiffs: List<VaultFieldDiff> = emptyList())
@Serializable data class VaultConflictsListResp(val conflicts: List<VaultSyncConflict> = emptyList(), val pendingConflictCount: Int = 0)
@Serializable data class VaultGetConflictResp(val conflict: VaultSyncConflict = VaultSyncConflict())
data class VaultResolveConflictRequest(val strategy: String, val keepRevision: String? = null, val fieldSelections: Map<String, String>? = null, val copyTitle: String? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap {
        put("strategy", strategy)
        keepRevision?.takeIf { it.isNotBlank() }?.let { put("keepRevision", it) }
        fieldSelections?.takeIf { it.isNotEmpty() }?.let { put("fieldSelections", it) }
        copyTitle?.takeIf { it.isNotBlank() }?.let { put("copyTitle", it) }
    }
}
@Serializable data class VaultResolveConflictResult(val conflictId: String = "", val itemId: String = "", val strategy: String = "", val resolvedItem: VaultItemSummary? = null, val deleted: Boolean = false, val copyItem: VaultItemSummary? = null, val mergedFields: List<String> = emptyList())
@Serializable data class VaultResolveConflictResp(val ok: Boolean = true, val result: VaultResolveConflictResult = VaultResolveConflictResult(), val pendingConflictCount: Int = 0)
@Serializable data class VaultInstallAgentResult(val skillPath: String = "", val tokenPath: String = "", val mcpCommand: String = "", val mcpConfigJson: String = "")
data class VaultUpsertInput(val kind: String, val subkind: String? = null, val title: String, val url: String? = null, val hosts: List<String>? = null, val username: String? = null, val password: String? = null, val env: Map<String, String>? = null, val generateSsh: Boolean? = null, val privateKey: String? = null, val passphrase: String? = null, val sshHost: String? = null, val sshPort: Int? = null, val totpSecret: String? = null, val otpType: String? = null, val otpCounter: Long? = null, val otpAlgorithm: String? = null, val otpDigits: Int? = null, val otpPeriod: Int? = null, val recoveryCodes: List<String>? = null, val generatePasskey: Boolean? = null, val passkeyRpId: String? = null, val passkeyRpName: String? = null, val passkeyCredentialId: String? = null, val passkeyUserHandle: String? = null, val passkeyUserDisplayName: String? = null, val passkeyAlgorithm: Int? = null, val passkeySignCount: Long? = null, val passkeyTransports: List<String>? = null, val passkeyBackupEligible: Boolean? = null, val passkeyBackupState: Boolean? = null, val passkeyPrivateKey: String? = null, val externalSource: String? = null, val customFields: Map<String, String>? = null, val note: String? = null, val targetNodeId: String? = null, val tags: List<String>? = null, val autoApprove: Boolean? = null, val allowedBots: List<String>? = null, val checkDuplicate: Boolean? = null, val dedupMode: String? = null, val dedupTargetId: String? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap { put("kind", kind); if (!subkind.isNullOrBlank()) put("subkind", subkind); put("title", title); url?.let { put("url", it) }; hosts?.let { put("hosts", it) }; username?.let { put("username", it) }; password?.let { put("password", it) }; env?.let { put("env", it) }; generateSsh?.let { put("generateSsh", it) }; privateKey?.let { put("privateKey", it) }; passphrase?.let { put("passphrase", it) }; sshHost?.let { put("sshHost", it) }; sshPort?.let { put("sshPort", it) }; totpSecret?.let { put("totpSecret", it) }; otpType?.takeIf { it.isNotBlank() }?.let { put("otpType", it) }; otpCounter?.let { put("otpCounter", it) }; otpAlgorithm?.takeIf { it.isNotBlank() }?.let { put("otpAlgorithm", it) }; otpDigits?.let { put("otpDigits", it) }; otpPeriod?.let { put("otpPeriod", it) }; recoveryCodes?.let { put("recoveryCodes", it) }; generatePasskey?.let { put("generatePasskey", it) }; passkeyRpId?.takeIf { it.isNotBlank() }?.let { put("passkeyRpId", it) }; passkeyRpName?.takeIf { it.isNotBlank() }?.let { put("passkeyRpName", it) }; passkeyCredentialId?.takeIf { it.isNotBlank() }?.let { put("passkeyCredentialId", it) }; passkeyUserHandle?.takeIf { it.isNotBlank() }?.let { put("passkeyUserHandle", it) }; passkeyUserDisplayName?.takeIf { it.isNotBlank() }?.let { put("passkeyUserDisplayName", it) }; passkeyAlgorithm?.let { put("passkeyAlgorithm", it) }; passkeySignCount?.let { put("passkeySignCount", it) }; passkeyTransports?.let { put("passkeyTransports", it) }; passkeyBackupEligible?.let { put("passkeyBackupEligible", it) }; passkeyBackupState?.let { put("passkeyBackupState", it) }; passkeyPrivateKey?.takeIf { it.isNotBlank() }?.let { put("passkeyPrivateKey", it) }; externalSource?.takeIf { it.isNotBlank() }?.let { put("externalSource", it) }; customFields?.let { put("customFields", it) }; note?.let { put("note", it) }; targetNodeId?.let { put("targetNodeId", it) }; tags?.let { put("tags", it) }; autoApprove?.let { put("autoApprove", it) }; allowedBots?.let { put("allowedBots", it) }; checkDuplicate?.let { put("checkDuplicate", it) }; dedupMode?.takeIf { it.isNotBlank() }?.let { put("dedupMode", it) }; dedupTargetId?.takeIf { it.isNotBlank() }?.let { put("dedupTargetId", it) } }
}
data class VaultImportRequest(val format: String? = null, val source: String? = null, val content: String, val filename: String? = null, val passphrase: String? = null, val keyPassphrase: String? = null, val title: String? = null, val targetNodeId: String? = null, val dotEnvMode: String? = null, val selectedKeys: List<String>? = null, val onConflict: String? = null, val autoApprove: Boolean? = null, val dryRun: Boolean? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap { format?.takeIf { it.isNotBlank() }?.let { put("format", it) }; source?.takeIf { it.isNotBlank() }?.let { put("source", it) }; put("content", content); filename?.takeIf { it.isNotBlank() }?.let { put("filename", it) }; passphrase?.takeIf { it.isNotEmpty() }?.let { put("passphrase", it) }; keyPassphrase?.takeIf { it.isNotEmpty() }?.let { put("keyPassphrase", it) }; title?.takeIf { it.isNotBlank() }?.let { put("title", it) }; targetNodeId?.takeIf { it.isNotBlank() }?.let { put("targetNodeId", it) }; dotEnvMode?.takeIf { it.isNotBlank() }?.let { put("dotEnvMode", it) }; selectedKeys?.let { put("selectedKeys", it) }; onConflict?.takeIf { it.isNotBlank() }?.let { put("onConflict", it) }; autoApprove?.let { put("autoApprove", it) }; dryRun?.let { put("dryRun", it) } }
}
@Serializable data class VaultImportPreviewItem(val title: String = "", val kind: String = "", val subkind: String? = null, val subtitle: String? = null, val envKeys: List<String> = emptyList(), val conflict: Boolean = false, val existingId: String? = null, val matchStatus: String? = null, val conflictReason: String? = null, val mergedFields: List<String> = emptyList())
@Serializable data class VaultImportResult(val detectedFormat: String = "", val dryRun: Boolean = false, val total: Int = 0, val added: Int = 0, val updated: Int = 0, val skipped: Int = 0, val conflicts: Int = 0, val identical: Int = 0, val enriched: Int = 0, val availableKeys: List<String> = emptyList(), val preview: List<VaultImportPreviewItem> = emptyList())
@Immutable @Serializable data class VaultBrowserProfile(val browser: String = "", val profileId: String = "", val displayName: String = "", val hasLoginData: Boolean = false)
@Immutable @Serializable data class VaultBrowserAvailability(val browser: String = "", val displayName: String = "", val installed: Boolean = false, val profiles: List<VaultBrowserProfile> = emptyList(), val keychainHint: String? = null)
@Immutable @Serializable data class VaultLocalBrowsersStatus(val supported: Boolean = false, val os: String = "", val browsers: List<VaultBrowserAvailability> = emptyList())
data class VaultBrowserImportRequest(val browser: String, val profileId: String? = null, val onConflict: String? = null, val autoApprove: Boolean? = null, val dryRun: Boolean? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap { put("browser", browser); profileId?.takeIf { it.isNotBlank() }?.let { put("profileId", it) }; onConflict?.takeIf { it.isNotBlank() }?.let { put("onConflict", it) }; autoApprove?.let { put("autoApprove", it) }; dryRun?.let { put("dryRun", it) } }
}
@Serializable data class VaultBrowserImportResult(
    val detectedFormat: String = "browser", val dryRun: Boolean = false, val total: Int = 0, val added: Int = 0, val updated: Int = 0, val skipped: Int = 0, val conflicts: Int = 0, val identical: Int = 0, val enriched: Int = 0, val availableKeys: List<String> = emptyList(), val preview: List<VaultImportPreviewItem> = emptyList(),
    val browser: String = "", val profileId: String = "", val profileName: String = "", val scannedRows: Int = 0, val decryptedRows: Int = 0, val skippedEmpty: Int = 0, val decryptFailed: Int = 0, val appBoundSkipped: Int = 0,
) {
    fun toImportResult(): VaultImportResult = VaultImportResult(
        detectedFormat = detectedFormat, dryRun = dryRun, total = total, added = added, updated = updated, skipped = skipped, conflicts = conflicts, identical = identical, enriched = enriched, availableKeys = availableKeys, preview = preview,
    )
}
data class VaultExportRequest(val format: String, val mode: String? = null, val passphrase: String? = null, val itemIds: List<String>? = null) {
    fun toBodyMap(): Map<String, Any?> = buildMap { put("format", format); mode?.takeIf { it.isNotBlank() }?.let { put("mode", it) }; passphrase?.takeIf { it.isNotEmpty() }?.let { put("passphrase", it) }; itemIds?.let { put("itemIds", it) } }
}
@Serializable data class VaultExportResult(val filename: String = "backup.pebble-vault", val mimeType: String = "application/json", val format: String = "pebble_vault", val mode: String? = null, val count: Int = 0, val content: String = "")
@Serializable data class VaultItemsResp(val items: List<VaultItemSummary> = emptyList(), val protectedItemIds: Map<String, String> = emptyMap(), val boundRefCounts: Map<String, Int> = emptyMap())
@Serializable data class VaultItemUpsertResp(val ok: Boolean = true, val reused: Boolean = false, val dedupMode: String? = null, val item: VaultItemSummary)
@Immutable @Serializable data class IntranetServiceItem(val id: String = "", val target: String = "local", val deviceName: String = "", val isSelf: Boolean? = null, val port: Int = 0, val title: String? = null, val process: String? = null, val scheme: String? = null, val url: String? = null)
@Immutable @Serializable data class IntranetForwardView(val id: String = "", val name: String? = null, val target: String = "", val deviceName: String? = null, val remotePort: Int = 0, val localPort: Int = 0, val enabled: Boolean = true, val status: String = "listening", val code: String? = null, val error: String? = null, val localUrl: String? = null, val activeConns: Int? = null)
@Serializable data class IntranetServicesResponse(val selfHostId: String? = null, val selfDeviceName: String? = null, val allowPeerAccess: Boolean? = null, val hiddenPorts: List<Int>? = null, val services: List<IntranetServiceItem>? = null, val forwards: List<IntranetForwardView>? = null)
@Serializable data class IntranetSuggestedPort(val port: Int = 0, val title: String? = null, val process: String? = null, val scheme: String? = null)
@Serializable data class IntranetSessionView(val id: String = "", val target: String = "local", val deviceName: String? = null, val remotePort: Int = 0, val localPort: Int = 0, val url: String = "")
@Serializable data class IntranetCreateSessionResponse(val session: IntranetSessionView = IntranetSessionView(), val target: String = "local", val deviceName: String? = null, val isSelf: Boolean? = null, val reachable: Boolean = false, val code: String? = null, val suggestedPorts: List<IntranetSuggestedPort>? = null)
@Serializable data class IntranetHiddenPortsResponse(val ok: Boolean? = null, val hiddenPorts: List<Int>? = null)
@Serializable data class IntranetForwardsResponse(val forwards: List<IntranetForwardView>? = null)
@Serializable data class IntranetForwardMutationResponse(val ok: Boolean? = null, val forward: IntranetForwardView? = null, val forwards: List<IntranetForwardView>? = null)
@Serializable data class IntranetDeleteForwardResponse(val ok: Boolean? = null, val removed: Boolean? = null, val forwards: List<IntranetForwardView>? = null)
@Immutable data class ParsedLoopbackLink(val port: Int, val path: String, val url: String)
@Immutable data class PendingIntranetDevicePick(val botId: String, val port: Int, val path: String, val services: List<IntranetServiceItem>)
fun parseLoopbackHttpLink(rawHref: String): ParsedLoopbackLink? {
    val trimmed = rawHref.trim()
    val len = trimmed.length
    if (len <= 7 || !trimmed.regionMatches(0, "http://", 0, 7, ignoreCase = true)) return null
    var authEnd = 7
    var hasAt = false
    while (authEnd < len) {
        val ch = trimmed[authEnd]
        if (ch == '/' || ch == '?' || ch == '#') break
        if (ch == '@') hasAt = true
        authEnd += 1
    }
    if (authEnd == 7) return null
    if (hasAt) {
        val uri = runCatching { java.net.URI(trimmed) }.getOrNull() ?: return null
        val rawHost = uri.host?.trim()?.lowercase().orEmpty()
        val cleanHost = rawHost.removeSurrounding("[", "]")
        val isLoopback = cleanHost == "localhost" || cleanHost == "127.0.0.1" || cleanHost == "::1" || cleanHost == "0.0.0.0"
        if (!isLoopback) return null
        val port = if (uri.port > 0) uri.port else 80
        if (port !in 1..65535) return null
        val rawPath = uri.rawPath?.takeIf { it.isNotEmpty() } ?: "/"
        val normalizedPath = buildString {
            if (!rawPath.startsWith("/")) append("/")
            append(rawPath)
            uri.rawQuery?.takeIf { it.isNotEmpty() }?.let { append("?").append(it) }
            uri.rawFragment?.takeIf { it.isNotEmpty() }?.let { append("#").append(it) }
        }
        return ParsedLoopbackLink(port = port, path = normalizedPath, url = trimmed)
    }
    val port: Int
    if (trimmed[7] == '[') {
        val closeBracket = trimmed.indexOf(']', 8)
        if (closeBracket < 0 || closeBracket >= authEnd) return null
        if (closeBracket - 8 != 3 || trimmed[8] != ':' || trimmed[9] != ':' || trimmed[10] != '1') return null
        val portStart = closeBracket + 1
        if (portStart == authEnd) {
            port = 80
        } else {
            if (trimmed[portStart] != ':') return null
            if (portStart + 1 == authEnd) {
                port = 80
            } else {
                var p = 0
                for (i in (portStart + 1) until authEnd) {
                    val d = trimmed[i] - '0'
                    if (d !in 0..9) return null
                    p = p * 10 + d
                    if (p > 65535) return null
                }
                if (p < 1) return null
                port = p
            }
        }
    } else {
        var colonIdx = -1
        for (i in 7 until authEnd) {
            if (trimmed[i] == ':') {
                colonIdx = i
                break
            }
        }
        val hostEnd = if (colonIdx >= 0) colonIdx else authEnd
        val hostLen = hostEnd - 7
        val isLoopback = when (hostLen) {
            9 -> trimmed.regionMatches(7, "localhost", 0, 9, ignoreCase = true) ||
                trimmed.regionMatches(7, "127.0.0.1", 0, 9, ignoreCase = false)
            7 -> trimmed.regionMatches(7, "0.0.0.0", 0, 7, ignoreCase = false)
            else -> false
        }
        if (!isLoopback) return null
        if (colonIdx < 0 || colonIdx + 1 == authEnd) {
            port = 80
        } else {
            var p = 0
            for (i in (colonIdx + 1) until authEnd) {
                val d = trimmed[i] - '0'
                if (d !in 0..9) return null
                p = p * 10 + d
                if (p > 65535) return null
            }
            if (p < 1) return null
            port = p
        }
    }
    var qIdx = -1
    var fIdx = -1
    for (i in authEnd until len) {
        val ch = trimmed[i]
        if (ch <= ' ' || ch == '"' || ch == '<' || ch == '>' || ch == '\\' || ch == '^' || ch == '`' || ch == '{' || ch == '|' || ch == '}') {
            return null
        }
        if (ch == '?' && qIdx < 0 && fIdx < 0) qIdx = i
        else if (ch == '#' && fIdx < 0) fIdx = i
    }
    val pathEnd = when {
        qIdx >= 0 -> qIdx
        fIdx >= 0 -> fIdx
        else -> len
    }
    val qEnd = if (fIdx >= 0) fIdx else len
    val hasQuery = qIdx >= 0 && qIdx + 1 < qEnd
    val hasFrag = fIdx >= 0 && fIdx + 1 < len
    val hasPath = pathEnd > authEnd
    val normalizedPath = if (!hasPath && !hasQuery && !hasFrag) {
        "/"
    } else if (hasPath && trimmed[authEnd] == '/' && (qIdx < 0 || hasQuery) && (fIdx < 0 || hasFrag)) {
        trimmed.substring(authEnd)
    } else {
        buildString(len - authEnd + 1) {
            if (!hasPath) {
                append('/')
            } else {
                if (trimmed[authEnd] != '/') append('/')
                append(trimmed, authEnd, pathEnd)
            }
            if (hasQuery) {
                append('?')
                append(trimmed, qIdx + 1, qEnd)
            }
            if (hasFrag) {
                append('#')
                append(trimmed, fIdx + 1, len)
            }
        }
    }
    return ParsedLoopbackLink(port = port, path = normalizedPath, url = trimmed)
}

@Immutable @Serializable data class QuotaHistoryPoint(
    val ts: String = "",
    val remainingPercent: Double = 0.0,
)
@Immutable @Serializable data class QuotaBucket(
    val id: String = "",
    val label: String = "",
    val window: String? = null,
    val windowMinutes: Int? = null,
    val usedPercent: Double? = null,
    val remainingPercent: Double? = null,
    val resetAt: String? = null,
    val disabled: Boolean = false,
    val note: String? = null,
    val syntheticReset: Boolean = false,
    val history: List<QuotaHistoryPoint>? = null,
)
@Immutable @Serializable data class QuotaGroup(
    val id: String? = null,
    val name: String = "",
    val description: String? = null,
    val buckets: List<QuotaBucket> = emptyList(),
)
@Immutable @Serializable data class QuotaCreditBalance(
    val currency: String? = null,
    val balance: Double? = null,
    val used: Double? = null,
    val limit: Double? = null,
    val unlimited: Boolean = false,
    val hasCredits: Boolean = false,
    val displayValue: String? = null,
)
@Immutable @Serializable data class HarnessQuota(
    val harnessId: String = "",
    val label: String = "",
    val installed: Boolean = false,
    val authStatus: String? = null,
    val status: String = "",
    val errorCode: String? = null,
    val error: String? = null,
    val source: String? = null,
    val plan: String? = null,
    val account: String? = null,
    val groups: List<QuotaGroup>? = null,
    val credits: QuotaCreditBalance? = null,
    val fetchedAt: String? = null,
    val cached: Boolean = false,
    val peerId: String? = null,
    val peerName: String? = null,
)
@Immutable @Serializable data class HarnessQuotasResp(
    val peerId: String? = null,
    val peerName: String? = null,
    val fetchedAt: String = "",
    val quotas: List<HarnessQuota> = emptyList(),
    val accountAliases: Map<String, String>? = null,
)
