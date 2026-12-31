package ai.pebble.android.ui.chat

import android.content.res.Configuration
import androidx.annotation.StringRes
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.R
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.ChatCardAction
import ai.pebble.android.data.ChatCardItem
import ai.pebble.android.data.DesktopTarget
import ai.pebble.android.data.HubException
import ai.pebble.android.data.NodeInfo
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.TakeoverRequest
import ai.pebble.android.data.errText
import ai.pebble.android.ui.desktop.StageStateOps
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.scaledIconDp
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import java.util.Locale

private val CardShape = RoundedCornerShape(16.dp)
private val OptionShape = RoundedCornerShape(10.dp)
private val CompactReceiptShape = RoundedCornerShape(12.dp)

internal fun payloadString(payload: JsonObject?, key: String): String =
    (payload?.get(key) as? JsonPrimitive)?.contentOrNull?.trim().orEmpty()

internal fun payloadBool(payload: JsonObject?, key: String): Boolean =
    (payload?.get(key) as? JsonPrimitive)?.contentOrNull?.trim()?.equals("true", ignoreCase = true) == true

internal fun isVaultSaveCardCode(code: String?): Boolean =
    code == "vault_save_proposal" || code == "vault_save_overwrite"

internal fun isTaskLifecycleCardCode(code: String?): Boolean =
    code == "task_stalled" || code == "task_recovery_confirm" || code == "task_recovery_offline"

internal enum class TaskCardTerminalTone {
    POSITIVE,
    DANGER,
    NEUTRAL,
}

internal enum class TaskCardTerminalOutcome(
    @StringRes val resId: Int,
    val tone: TaskCardTerminalTone,
) {
    RESUMED(R.string.card_task_status_resumed, TaskCardTerminalTone.POSITIVE),
    COMPLETED(R.string.card_task_status_completed, TaskCardTerminalTone.POSITIVE),
    FAILED(R.string.card_task_status_failed, TaskCardTerminalTone.DANGER),
    AUTO_ABORTED(R.string.card_task_status_auto_aborted, TaskCardTerminalTone.DANGER),
    KEEP_WAITING(R.string.card_task_status_keep_waiting, TaskCardTerminalTone.POSITIVE),
    STOPPED(R.string.card_task_status_stopped, TaskCardTerminalTone.NEUTRAL),
    REDISPATCHED(R.string.card_task_status_redispatched, TaskCardTerminalTone.POSITIVE),
    CANCELLED(R.string.card_task_status_cancelled, TaskCardTerminalTone.NEUTRAL),
}

private val redundantTaskTerminalSummaries = setOf(
    "kept waiting",
    "continuing to wait",
    "stopped",
    "task stopped",
    "task cancelled",
    "task canceled",
    "completed",
    "task completed",
    "resumed",
    "failed",
    "auto-aborted",
    "auto-stopped",
    "cancelled",
    "canceled",
)

internal fun resolveTaskCardTerminalOutcome(card: ChatCard): TaskCardTerminalOutcome? {
    if (!isTaskLifecycleCardCode(card.code)) return null
    val st = card.status.trim().lowercase(Locale.ROOT)
    if (st != "confirmed" && st != "dismissed") return null

    fun mapToken(raw: String): TaskCardTerminalOutcome? = when (raw) {
        "resumed", "resume", "task_resume" -> TaskCardTerminalOutcome.RESUMED
        "completed", "done" -> TaskCardTerminalOutcome.COMPLETED
        "failed", "error" -> TaskCardTerminalOutcome.FAILED
        "auto_aborted", "auto-aborted", "auto_stopped", "auto-stopped", "auto_stop", "timed_out", "timeout" ->
            TaskCardTerminalOutcome.AUTO_ABORTED
        "keep_waiting", "keep waiting", "kept waiting", "task_keep_waiting" -> TaskCardTerminalOutcome.KEEP_WAITING
        "stop", "stopped", "task_cancel" -> TaskCardTerminalOutcome.STOPPED
        "redispatch", "redispatched", "re-dispatch", "re-dispatched", "task_redispatch" ->
            TaskCardTerminalOutcome.REDISPATCHED
        "cancelled", "canceled", "cancel", "dismiss", "dismissed" -> TaskCardTerminalOutcome.CANCELLED
        else -> null
    }

    val reasonToken = card.resolvedReason?.trim()?.lowercase(Locale.ROOT).orEmpty()
    if (reasonToken.isNotEmpty()) {
        mapToken(reasonToken)?.let { return it }
    }
    val actionToken = card.resolvedActionId?.trim()?.lowercase(Locale.ROOT).orEmpty()
    if (actionToken.isNotEmpty()) {
        mapToken(actionToken)?.let { return it }
    }
    val labelToken = card.resolvedLabel?.trim()?.lowercase(Locale.ROOT).orEmpty()
    if (labelToken.isNotEmpty()) {
        mapToken(labelToken)?.let { return it }
    }
    val summary = card.resultSummary?.trim()?.lowercase(Locale.ROOT).orEmpty()
    if (summary.isNotEmpty()) {
        when {
            summary.startsWith("auto-stopped") || summary.startsWith("auto-aborted") ->
                return TaskCardTerminalOutcome.AUTO_ABORTED
            summary.startsWith("task resumed") || summary.startsWith("resumed") ->
                return TaskCardTerminalOutcome.RESUMED
            summary.startsWith("task completed") || summary.startsWith("task turn completed") ->
                return TaskCardTerminalOutcome.COMPLETED
            summary.startsWith("task failed") || summary.startsWith("task ended with error") || summary.startsWith("task paused due to") ->
                return TaskCardTerminalOutcome.FAILED
            summary.startsWith("re-dispatched") ->
                return TaskCardTerminalOutcome.REDISPATCHED
            summary.startsWith("continuing to wait") || summary.startsWith("kept waiting") ->
                return TaskCardTerminalOutcome.KEEP_WAITING
            summary.startsWith("task stopped") || summary == "stopped" ->
                return TaskCardTerminalOutcome.STOPPED
        }
    }
    return if (st == "dismissed") TaskCardTerminalOutcome.CANCELLED else null
}

internal fun resolveCardTaskLabel(card: ChatCard): String? {
    val alias = card.taskAlias?.trim()?.takeIf { it.isNotEmpty() }?.let { "@$it" }
    val explicitTitle = card.taskTitle?.trim()?.takeIf { it.isNotEmpty() }
    val fieldTitle = card.fields.orEmpty()
        .firstOrNull { it.label.trim().equals("Task", ignoreCase = true) }
        ?.value?.trim()?.takeIf { it.isNotEmpty() }
    val taskName = explicitTitle ?: fieldTitle
    return when {
        alias != null && taskName != null -> {
            if (taskName.equals(alias, ignoreCase = true) || taskName.startsWith("$alias ", ignoreCase = true)) {
                taskName
            } else {
                "$alias · $taskName"
            }
        }
        taskName != null -> taskName
        alias != null -> alias
        else -> card.taskId?.trim()?.takeIf { it.isNotEmpty() }
    }
}

internal fun resolveTaskCardTerminalDetail(card: ChatCard, localizedStatusText: String): String {
    val summary = card.resultSummary?.trim().orEmpty()
    if (summary.isEmpty()) return ""
    if (summary.equals(localizedStatusText.trim(), ignoreCase = true)) return ""
    if (summary.lowercase(Locale.ROOT) in redundantTaskTerminalSummaries) return ""
    return summary
}

internal fun androidLocaleForPebbleLang(lang: String): Locale = when (lang) {
    "zh-CN" -> Locale.SIMPLIFIED_CHINESE
    "zh-TW" -> Locale.forLanguageTag("zh-Hant-TW")
    "ja" -> Locale.JAPANESE
    "ko" -> Locale.KOREAN
    "ru" -> Locale.forLanguageTag("ru")
    "es" -> Locale.forLanguageTag("es")
    "fr" -> Locale.FRENCH
    "de" -> Locale.GERMAN
    else -> Locale.ENGLISH
}

@Composable
private fun localizedXmlString(@StringRes resId: Int, lang: String): String {
    val context = LocalContext.current
    val localizedContext = remember(context, lang) {
        val config = Configuration(context.resources.configuration)
        config.setLocale(androidLocaleForPebbleLang(lang))
        context.createConfigurationContext(config)
    }
    return localizedContext.getString(resId)
}

internal fun resolveVaultSaveTerminalKey(code: String?, status: String, resolvedActionId: String?): Pair<String, Boolean>? {
    if (!isVaultSaveCardCode(code)) return null
    val st = status.trim().lowercase()
    if (st != "confirmed" && st != "dismissed") return null
    return when (resolvedActionId?.trim()?.lowercase().orEmpty()) {
        "updated" -> "cardVaultStatusUpdated" to true
        "saved" -> "cardVaultStatusSaved" to true
        "rejected" -> "cardVaultStatusRejected" to false
        "expired" -> "cardVaultStatusExpired" to false
        "cancelled" -> "cardVaultStatusCancelled" to false
        else -> if (st == "confirmed") {
            (if (code == "vault_save_overwrite") "cardVaultStatusUpdated" else "cardVaultStatusSaved") to true
        } else {
            "cardVaultStatusRejected" to false
        }
    }
}

internal fun resolveVaultKindLabelKey(rawKind: String): String? =
    when (rawKind.trim()) {
        "website_login" -> "cardVaultKindWebsiteLogin"
        "api_env" -> "cardVaultKindApiEnv"
        "os_password" -> "cardVaultKindOsPassword"
        "ssh_key" -> "cardVaultKindSshKey"
        "personal_info" -> "cardVaultKindPersonalInfo"
        else -> null
    }

internal fun resolveVaultCardErrorKey(errCode: String?): String? =
    when (errCode?.trim().orEmpty()) {
        "vault_proposal_expired" -> "cardVaultErrExpired"
        "vault_system_managed_protected" -> "cardVaultErrSystemProtected"
        else -> null
    }

internal fun resolveActionCardItems(card: ChatCard): List<ChatCardItem> {
    val explicit = card.items.orEmpty()
    if (explicit.isNotEmpty()) return explicit
    if (card.code == "dream_global_rule" && card.status != "confirmed" && card.status != "dismissed") {
        val opts = card.options.orEmpty()
        if (opts.isNotEmpty()) {
            return opts.map { opt ->
                val projectId = opt.badge?.trim().orEmpty()
                val acts = buildList {
                    if (projectId.isNotEmpty()) {
                        add(
                            ChatCardAction(
                                id = "demote",
                                label = "Keep in project only",
                                style = "secondary",
                                kind = "memory_demote_to_project",
                            ),
                        )
                    }
                    add(
                        ChatCardAction(
                            id = "revert",
                            label = "Revert",
                            style = "danger",
                            kind = "memory_revert_global",
                        ),
                    )
                }
                ChatCardItem(
                    id = opt.id,
                    title = opt.label,
                    description = opt.description,
                    badge = projectId.ifEmpty { null },
                    actions = acts,
                    status = "pending",
                )
            }
        }
    }
    return emptyList()
}

internal fun isCardItemResolved(item: ChatCardItem): Boolean =
    item.status == "confirmed" || item.status == "dismissed"

internal fun resolveCardItemStatusKey(item: ChatCardItem): String? {
    val kind = item.resolvedActionKind?.trim().orEmpty()
    val actionId = item.resolvedActionId?.trim().orEmpty()
    return when {
        kind == "memory_revert_global" || actionId == "revert" -> "cardDreamGlobalRuleStatusReverted"
        kind == "memory_demote_to_project" || actionId == "demote" -> "cardDreamGlobalRuleStatusDemoted"
        else -> null
    }
}

internal fun hasDreamDemoteAction(card: ChatCard, items: List<ChatCardItem>): Boolean {
    if (items.isNotEmpty()) {
        return items.any { item ->
            item.actions.orEmpty().any { it.kind == "memory_demote_to_project" } ||
                !item.badge.isNullOrBlank()
        }
    }
    return card.actions.orEmpty().any { it.kind == "memory_demote_to_project" }
}

internal fun resolveTakeoverProgressTerminalKey(status: String, resolvedActionId: String?): String? {
    val action = resolvedActionId?.trim()?.lowercase().orEmpty()
    val st = status.trim().lowercase()
    return when (action) {
        "resolved", "resolve", "resumed", "done" -> "cardTakeoverResolved"
        "revoked", "revoke", "redirected" -> "cardTakeoverRevoked"
        "superseded", "supersede" -> "cardTakeoverSuperseded"
        "cancelled", "canceled", "cancel" -> "cardTakeoverCancelled"
        else -> when (st) {
            "resolved", "confirmed" -> "cardTakeoverResolved"
            "revoked" -> "cardTakeoverRevoked"
            "superseded" -> "cardTakeoverSuperseded"
            "cancelled", "canceled", "dismissed" -> "cardTakeoverCancelled"
            else -> null
        }
    }
}

internal fun resolveTakeoverActionDesktopTarget(
    payload: JsonObject?,
    fallbackTakeover: TakeoverRequest? = null,
    fallbackTask: BotTask? = null,
    messageOriginHost: String? = null,
    desktopTargets: List<DesktopTarget> = emptyList(),
    selfHostId: String? = null,
): String {
    val rawTarget = payloadString(payload, "target")
    val rawDeviceId = payloadString(payload, "deviceId")
    val rawOriginHost = payloadString(payload, "originHostId").ifEmpty { messageOriginHost?.trim().orEmpty() }
    val cleanSelf = selfHostId?.trim().orEmpty()

    fun resolveHostId(hostId: String): String {
        val stripped = hostId.removePrefix("host:").removePrefix("node:")
        if (cleanSelf.isNotEmpty() && (hostId == cleanSelf || stripped == cleanSelf)) {
            return "local"
        }
        val matched = desktopTargets.firstOrNull { dt ->
            dt.id == hostId ||
                dt.id == "host:$stripped" ||
                dt.canonicalId == hostId ||
                dt.canonicalId == stripped ||
                dt.hostId == stripped
        }
        if (matched != null) {
            return if (matched.local == true || matched.isSelf == true) "local" else matched.id
        }
        return if (hostId.startsWith("host:") || hostId.startsWith("node:")) hostId else "host:$hostId"
    }

    if (rawTarget.isNotEmpty() && !rawTarget.equals("local", ignoreCase = true)) {
        if (rawTarget.startsWith("local:virtual:", ignoreCase = true) && rawOriginHost.isNotEmpty() && !rawOriginHost.equals("local", ignoreCase = true)) {
            val resolvedHost = resolveHostId(rawOriginHost)
            if (resolvedHost != "local") {
                val suffix = rawTarget.substring("local:".length)
                return "$resolvedHost:$suffix"
            }
        }
        return rawTarget
    }
    if (rawDeviceId.isNotEmpty() && !rawDeviceId.equals("local", ignoreCase = true)) {
        return rawDeviceId
    }
    if (rawOriginHost.isNotEmpty() && !rawOriginHost.equals("local", ignoreCase = true)) {
        return resolveHostId(rawOriginHost)
    }
    if (fallbackTakeover != null || fallbackTask != null) {
        return StageStateOps.resolveTakeoverTarget(fallbackTakeover, fallbackTask)
    }
    return "local"
}

internal fun resolveTakeoverActionBotId(
    payload: JsonObject?,
    fallbackTakeover: TakeoverRequest? = null,
    fallbackBotId: String = "",
): String =
    payloadString(payload, "botId")
        .ifEmpty { fallbackTakeover?.botId?.trim().orEmpty() }
        .ifEmpty { fallbackBotId }

internal fun resolveTakeoverCardDeviceName(
    card: ChatCard,
    fallbackTakeover: TakeoverRequest? = null,
    fallbackTask: BotTask? = null,
    messageOriginHost: String? = null,
    desktopTargets: List<DesktopTarget> = emptyList(),
    nodes: List<NodeInfo> = emptyList(),
    selfHostId: String? = null,
    selfDeviceName: String? = null,
    localizedBadge: String = "",
): String {
    card.fields.orEmpty()
        .firstOrNull { it.label.trim().equals("Device", ignoreCase = true) }
        ?.value?.trim()
        ?.takeIf { it.isNotEmpty() && it != "This Device" }
        ?.let { return it }

    val openAct = card.actions.orEmpty().firstOrNull { it.kind == "takeover_open_desktop" }
    val payload = openAct?.payload
    val explicitName = payloadString(payload, "targetName").ifEmpty { payloadString(payload, "deviceName") }
    if (explicitName.isNotEmpty() && explicitName != "This Device") {
        return explicitName
    }
    if (payload != null || fallbackTakeover != null || fallbackTask != null) {
        val resolvedTarget = resolveTakeoverActionDesktopTarget(
            payload = payload,
            fallbackTakeover = fallbackTakeover,
            fallbackTask = fallbackTask,
            messageOriginHost = messageOriginHost,
            desktopTargets = desktopTargets,
            selfHostId = selfHostId,
        )
        val syntheticTakeover = TakeoverRequest(
            id = payloadString(payload, "takeoverId").ifEmpty { fallbackTakeover?.id.orEmpty() },
            target = resolvedTarget,
            targetName = fallbackTakeover?.targetName,
            deviceId = payloadString(payload, "deviceId").ifEmpty { fallbackTakeover?.deviceId.orEmpty() }.ifEmpty { null },
        )
        val resolvedName = StageStateOps.resolveTakeoverDeviceName(
            takeover = syntheticTakeover,
            task = fallbackTask,
            desktopTargets = desktopTargets,
            nodes = nodes,
            selfDeviceName = selfDeviceName,
        )
        if (resolvedName.isNotEmpty()) {
            return resolvedName
        }
    }

    val rawBadge = card.badge?.trim().orEmpty()
    if (rawBadge.isNotEmpty() &&
        !rawBadge.equals("Takeover", ignoreCase = true) &&
        !rawBadge.equals("Human takeover", ignoreCase = true) &&
        (localizedBadge.isEmpty() || !rawBadge.equals(localizedBadge, ignoreCase = true))
    ) {
        return rawBadge
    }
    return ""
}

internal fun resolveCardEyebrow(card: ChatCard, badge: String?): String? {
    val cleanBadge = badge?.trim()?.takeIf { it.isNotEmpty() }
    val alias = card.taskAlias?.trim().orEmpty()
    val taskField = card.fields.orEmpty().firstOrNull { it.label.trim().equals("Task", ignoreCase = true) }
    val origin = when {
        alias.isNotEmpty() -> {
            val atAlias = "@$alias"
            if (taskField == null || !taskField.value.trim().equals(atAlias, ignoreCase = true)) atAlias else null
        }
        taskField == null -> card.taskTitle?.trim()?.takeIf { it.isNotEmpty() }
        else -> null
    }
    return listOfNotNull(origin, cleanBadge).joinToString(" · ").takeIf { it.isNotEmpty() }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ActionCardView(
    store: PebbleStore,
    card: ChatCard,
    botId: String,
    inSidebar: Boolean = false,
    messageOriginHost: String? = null,
    onOpenDesktop: ((String, String?) -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val items = resolveActionCardItems(card)
    val hasItems = items.isNotEmpty()
    val options = if (hasItems) emptyList() else card.options.orEmpty()
    val fields = card.fields.orEmpty()
    val settingsItems = card.settings.orEmpty()
    val actions = if (hasItems) emptyList() else card.actions.orEmpty()
    val isSettingsCard = card.kind == "settings" || settingsItems.isNotEmpty()
    val isTakeoverProgress = card.code == "takeover_progress"
    val isVaultSaveProposal = isVaultSaveCardCode(card.code)
    val isVaultSaveOverwrite = card.code == "vault_save_overwrite"
    val isTaskLifecycleCard = isTaskLifecycleCardCode(card.code)
    val cardBg = p.card
    val takeoverTerminalKey = if (isTakeoverProgress) {
        resolveTakeoverProgressTerminalKey(card.status, card.resolvedActionId)
    } else {
        null
    }
    val vaultSaveTerminal = resolveVaultSaveTerminalKey(card.code, card.status, card.resolvedActionId)
    val isTerminal = !hasItems && (card.status == "confirmed" || card.status == "dismissed" || takeoverTerminalKey != null)
    val isWarnCard = isTakeoverProgress || isVaultSaveOverwrite || card.code == "task_stalled" || card.code == "task_recovery_confirm" || card.code == "task_recovery_offline"
    val openDesktopAction = if (isTakeoverProgress) actions.firstOrNull { it.kind == "takeover_open_desktop" } else null
    val takeoverPayload = openDesktopAction?.payload
    val lookupTakeoverId = payloadString(takeoverPayload, "takeoverId")
    val lookupTaskId = payloadString(takeoverPayload, "taskId").ifEmpty { card.taskId?.trim().orEmpty() }
    val matchedTakeover = if (isTakeoverProgress) {
        store.takeovers.firstOrNull { it.id == lookupTakeoverId && lookupTakeoverId.isNotEmpty() }
            ?: store.takeovers.firstOrNull { lookupTaskId.isNotEmpty() && it.taskId == lookupTaskId }
    } else {
        null
    }
    val matchedTask = if (isTakeoverProgress && lookupTaskId.isNotEmpty()) {
        store.tasks[botId]?.firstOrNull { it.id == lookupTaskId }
            ?: store.tasks.values.firstNotNullOfOrNull { list -> list.firstOrNull { it.id == lookupTaskId } }
    } else {
        null
    }
    val takeoverBadgeLabel = if (isTakeoverProgress) store.t("cardTakeoverBadge") else ""
    val takeoverDeviceName = if (isTakeoverProgress) {
        resolveTakeoverCardDeviceName(
            card = card,
            fallbackTakeover = matchedTakeover,
            fallbackTask = matchedTask,
            messageOriginHost = messageOriginHost,
            desktopTargets = store.desktopTargets,
            nodes = store.nodes,
            selfHostId = store.effectiveSelfHostId,
            selfDeviceName = store.effectiveSelfDeviceName,
            localizedBadge = takeoverBadgeLabel,
        )
    } else {
        ""
    }
    val displayTitle = when (card.code) {
        "vault_save_proposal" -> store.t("cardVaultSaveTitle")
        "vault_save_overwrite" -> store.t("cardVaultOverwriteTitle")
        "takeover_progress" -> store.t("cardTakeoverTitle")
        "task_stalled" -> store.t("cardTaskStalledTitle")
        "task_recovery_confirm" -> store.t("cardTaskRecoveryConfirmTitle")
        "task_recovery_offline" -> store.t("cardTaskRecoveryOfflineTitle")
        "dream_global_rule" -> store.t("cardDreamGlobalRuleTitle")
        else -> card.title
    }
    val displayDescription = when (card.code) {
        "vault_save_proposal", "vault_save_overwrite" -> card.description
        "takeover_progress" -> card.description
        "task_stalled" -> store.t("cardTaskStalledDesc")
        "task_recovery_confirm" -> store.t("cardTaskRecoveryConfirmDesc")
        "task_recovery_offline" -> store.t("cardTaskRecoveryOfflineDesc")
        "dream_global_rule" -> store.t(
            if (hasDreamDemoteAction(card, items)) "cardDreamGlobalRuleDesc" else "cardDreamGlobalRuleDescRevertOnly",
        )
        else -> card.description
    }
    val explicitBadge = when (card.code) {
        "vault_save_proposal" -> store.t("cardVaultSaveBadge")
        "vault_save_overwrite" -> store.t("cardVaultOverwriteBadge")
        "takeover_progress" -> listOfNotNull(
            takeoverBadgeLabel.takeIf { it.isNotEmpty() },
            takeoverDeviceName.takeIf { it.isNotEmpty() },
        ).joinToString(" · ").takeIf { it.isNotEmpty() }
        "task_stalled" -> store.t("cardTaskStalledBadge")
        "task_recovery_confirm" -> store.t("cardTaskRecoveryConfirmBadge")
        "task_recovery_offline" -> store.t("cardTaskRecoveryOfflineBadge")
        "dream_global_rule" -> store.t("cardDreamGlobalRuleBadge")
        else -> card.badge?.trim().takeIf { !it.isNullOrEmpty() }
    }
    val taskOrigin = card.taskAlias?.trim()?.takeIf { it.isNotEmpty() }?.let { "@$it" }
        ?: card.taskTitle?.trim()?.takeIf { it.isNotEmpty() }
    val eyebrowText = resolveCardEyebrow(card, explicitBadge)

    if (card.kind == "secret_receipt" && card.code == "vault_auto_reused") {
        val itemName = card.resultSummary?.trim()?.takeIf { it.isNotEmpty() } ?: card.title.trim()
        val receiptText = store.t("secretReceiptVaultAuto", mapOf("name" to itemName))
        Surface(
            color = MaterialTheme.colorScheme.surfaceContainerLow,
            shape = CompactReceiptShape,
            modifier = modifier.then(if (inSidebar) Modifier.fillMaxWidth() else Modifier.widthIn(max = 400.dp)),
        ) {
            Row(
                modifier = Modifier.padding(horizontal = 12.dp, vertical = 7.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.VpnKey),
                    contentDescription = null,
                    tint = p.mute,
                    modifier = Modifier.size(scaledIconDp(14.dp)),
                )
                Text(
                    text = receiptText,
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    lineHeight = PebbleFont.caption * 1.4f,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (taskOrigin != null) {
                    Text(
                        text = taskOrigin,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
        return
    }

    if (card.kind == "secret_receipt") {
        val saved = card.resolvedActionId == "saved"
        val receiptKey = when (card.resolvedActionId) {
            "saved" -> "secretReceiptSaved"
            "declined" -> "secretReceiptDeclined"
            "takeover_requested" -> "secretReceiptTakeover"
            "timed_out" -> "secretReceiptTimedOut"
            else -> "secretReceiptCancelled"
        }
        Surface(
            color = cardBg,
            shape = CardShape,
            modifier = modifier.then(if (inSidebar) Modifier.fillMaxWidth() else Modifier.widthIn(max = 400.dp)),
        ) {
            Row(
                modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Box(modifier = Modifier.size(6.dp).clip(CircleShape).background(if (saved) p.sageInk else p.mute))
                Text(
                    text = card.title,
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                    lineHeight = PebbleFont.secondary * 1.4f,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (explicitBadge != null) {
                    Surface(color = p.s1, shape = CircleShape) {
                        Text(
                            text = explicitBadge,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                            modifier = Modifier.padding(horizontal = 7.dp, vertical = 1.dp),
                        )
                    }
                }
                Text(
                    text = store.t(receiptKey),
                    color = if (saved) p.sageInk else p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    modifier = Modifier.padding(start = 4.dp),
                )
            }
        }
        return
    }

    if (isTerminal) {
        val taskLifecycleTerminal = resolveTaskCardTerminalOutcome(card)
        val taskTerminalAttribution = if (isTaskLifecycleCard) resolveCardTaskLabel(card) else null
        val isPositive = when {
            vaultSaveTerminal != null -> vaultSaveTerminal.second
            takeoverTerminalKey != null -> takeoverTerminalKey == "cardTakeoverResolved"
            taskLifecycleTerminal != null -> taskLifecycleTerminal.tone == TaskCardTerminalTone.POSITIVE
            else -> card.status == "confirmed"
        }
        val statusDotColor = when {
            taskLifecycleTerminal != null -> when (taskLifecycleTerminal.tone) {
                TaskCardTerminalTone.POSITIVE -> p.sageInk
                TaskCardTerminalTone.DANGER -> p.danger
                TaskCardTerminalTone.NEUTRAL -> p.mute
            }
            isPositive -> p.sageInk
            else -> p.mute
        }
        val statusTextColor = when {
            taskLifecycleTerminal != null -> when (taskLifecycleTerminal.tone) {
                TaskCardTerminalTone.POSITIVE -> p.sageInk
                TaskCardTerminalTone.DANGER -> p.pinkInk
                TaskCardTerminalTone.NEUTRAL -> p.mute
            }
            isPositive -> p.sageInk
            else -> p.mute
        }
        val statusText = when {
            vaultSaveTerminal != null -> store.t(vaultSaveTerminal.first)
            takeoverTerminalKey != null -> store.t(takeoverTerminalKey)
            taskLifecycleTerminal != null -> localizedXmlString(taskLifecycleTerminal.resId, store.resolvedLang)
            card.status == "confirmed" -> store.t(if (isSettingsCard) "cardStatusApplied" else "cardStatusConfirmed")
            else -> store.t("cardStatusDismissed")
        }
        val detail = when {
            vaultSaveTerminal != null -> (card.resultSummary?.takeIf { it.isNotBlank() } ?: card.title).trim()
            takeoverTerminalKey != null -> card.resultSummary?.trim().orEmpty()
            taskLifecycleTerminal != null -> resolveTaskCardTerminalDetail(card, statusText)
            card.status == "confirmed" -> {
                val settingsDetail = if (settingsItems.isNotEmpty()) {
                    formatAppliedCardSettingsSummary(settingsItems, store)
                } else {
                    ""
                }
                (settingsDetail.takeIf { it.isNotBlank() } ?: card.resultSummary?.takeIf { it.isNotBlank() } ?: card.resolvedLabel.orEmpty()).trim()
            }
            else -> ""
        }
        Surface(
            color = cardBg,
            shape = CardShape,
            modifier = modifier.then(if (inSidebar) Modifier.fillMaxWidth() else Modifier.widthIn(max = 400.dp)),
        ) {
            Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                if (isVaultSaveProposal && eyebrowText != null) {
                    Text(
                        text = eyebrowText,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                } else if (taskTerminalAttribution != null) {
                    Text(
                        text = taskTerminalAttribution,
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Box(modifier = Modifier.size(6.dp).clip(CircleShape).background(statusDotColor))
                    Text(
                        text = displayTitle,
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                        lineHeight = PebbleFont.secondary * 1.4f,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    if (isTakeoverProgress && takeoverDeviceName.isNotEmpty()) {
                        Text(
                            text = takeoverDeviceName,
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    Text(
                        text = statusText,
                        color = statusTextColor,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        softWrap = false,
                        modifier = Modifier.padding(start = 4.dp),
                    )
                }
                if (detail.isNotEmpty()) {
                    Text(
                        text = detail,
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        lineHeight = PebbleFont.caption * 1.4f,
                        maxLines = if (taskLifecycleTerminal != null) 2 else Int.MAX_VALUE,
                        overflow = if (taskLifecycleTerminal != null) TextOverflow.Ellipsis else TextOverflow.Clip,
                        modifier = Modifier.padding(start = 14.dp),
                    )
                }
            }
        }
        return
    }

    // Defer interactive state allocations and store.bots snapshot subscriptions
    // until after settled/receipt cards have returned early.
    val scope = rememberCoroutineScope()
    val haptic = LocalHapticFeedback.current
    val initialOption = card.selectedOption?.takeIf { it.isNotBlank() } ?: options.firstOrNull()?.id.orEmpty()
    var selectedOpt by remember(card.id, card.selectedOption, card.status) { mutableStateOf(initialOption) }
    var draftValues by remember(card.id, card.status) { mutableStateOf(buildInitialCardSettingValues(settingsItems)) }
    var submittingActionId by remember(card.id) { mutableStateOf<String?>(null) }
    var submittingItemKey by remember(card.id) { mutableStateOf<String?>(null) }
    var localError by remember(card.id, card.errorText, card.status) { mutableStateOf("") }
    var itemErrors by remember(card.id) { mutableStateOf<Map<String, String>>(emptyMap()) }
    val botIdx = store.botIndexOf(botId).coerceAtLeast(0)
    val botObj = store.botById(botId)
    val pal = p.bot(botId, botIdx, botObj?.color)
    val effectiveError = localError.ifEmpty { if (!hasItems && card.status == "failed") card.errorText.orEmpty() else "" }

    Surface(
        color = cardBg,
        shape = CardShape,
        modifier = modifier
            .then(if (inSidebar) Modifier.fillMaxWidth() else Modifier.widthIn(max = 420.dp).fillMaxWidth())
            .then(if (isWarnCard) Modifier.border(1.dp, p.busy.copy(alpha = 0.5f), CardShape) else Modifier),
    ) {
        Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            eyebrowText?.let { eyebrow ->
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (isTakeoverProgress) {
                        Icon(
                            painter = painterResource(PebbleIcons.PanTool),
                            contentDescription = null,
                            tint = p.busyInk,
                            modifier = Modifier.size(scaledIconDp(14.dp)),
                        )
                    } else if (isVaultSaveProposal) {
                        Icon(
                            painter = painterResource(PebbleIcons.VpnKey),
                            contentDescription = null,
                            tint = if (isWarnCard) p.busyInk else p.mute,
                            modifier = Modifier.size(scaledIconDp(14.dp)),
                        )
                    }
                    Text(
                        text = eyebrow,
                        color = if (isWarnCard) p.busyInk else p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = displayTitle,
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.SemiBold,
                    lineHeight = PebbleFont.body * 1.35f,
                    modifier = Modifier.weight(1f),
                )
                if (card.status == "failed") {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                        Box(modifier = Modifier.size(6.dp).clip(CircleShape).background(p.danger))
                        Text(
                            text = store.t("cardStatusFailed"),
                            color = p.pinkInk,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
            }
            if (isVaultSaveOverwrite) {
                Surface(
                    color = p.busy.copy(alpha = 0.14f),
                    shape = OptionShape,
                    modifier = Modifier
                        .fillMaxWidth()
                        .border(0.75.dp, p.busy.copy(alpha = 0.45f), OptionShape),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 10.dp, vertical = 8.dp),
                        verticalAlignment = Alignment.Top,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Warning),
                            contentDescription = null,
                            tint = p.busyInk,
                            modifier = Modifier.padding(top = 1.dp).size(scaledIconDp(14.dp)),
                        )
                        Text(
                            text = store.t("cardVaultOverwriteWarning"),
                            color = p.busyInk,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                            lineHeight = PebbleFont.caption * 1.4f,
                        )
                    }
                }
            }
            displayDescription?.takeIf { it.isNotBlank() }?.let { desc ->
                Text(
                    text = desc,
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    lineHeight = PebbleFont.secondary * 1.45f,
                )
            }
            if (fields.isNotEmpty()) {
                Column(modifier = Modifier.fillMaxWidth().padding(top = 2.dp)) {
                    HorizontalDivider(thickness = 0.5.dp, color = p.s2)
                    Column(
                        modifier = Modifier.fillMaxWidth().padding(vertical = 6.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        fields.forEach { field ->
                            val trimmedLbl = field.label.trim()
                            val fieldLbl = if (!card.code.isNullOrBlank()) {
                                if (isVaultSaveProposal) {
                                    when (trimmedLbl) {
                                        "Item" -> store.t("cardFieldVaultItem")
                                        "Type" -> store.t("cardFieldVaultKind")
                                        "Source" -> store.t("cardFieldVaultSource")
                                        "Existing item" -> store.t("cardFieldVaultTarget")
                                        "Summary" -> store.t("cardFieldVaultSummary")
                                        else -> field.label
                                    }
                                } else {
                                    when (trimmedLbl) {
                                        "Task" -> store.t("cardFieldTask")
                                        "Silent" -> store.t("cardFieldSilent")
                                        "Last action" -> store.t("cardFieldLastAction")
                                        "Reason" -> store.t("cardFieldReason")
                                        "Progress", "Summary" -> store.t("cardFieldProgress")
                                        "Device" -> store.t("cardFieldDevice")
                                        "App" -> store.t("cardFieldApp")
                                        "Rule" -> store.t("cardFieldRule")
                                        "Source" -> store.t("cardFieldSource")
                                        "Project" -> store.t("cardFieldProject")
                                        else -> field.label
                                    }
                                }
                            } else {
                                field.label
                            }
                            val fieldVal = if (isVaultSaveProposal && trimmedLbl == "Type") {
                                resolveVaultKindLabelKey(field.value)?.let { store.t(it) } ?: field.value
                            } else {
                                field.value
                            }
                            val isTaskField = trimmedLbl.equals("Task", ignoreCase = true)
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                                verticalAlignment = Alignment.Top,
                            ) {
                                Text(text = fieldLbl, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1)
                                Text(
                                    text = fieldVal,
                                    color = if (field.mono == true) p.text else p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = if (field.mono == true) MonoFont else null,
                                    textAlign = TextAlign.End,
                                    maxLines = if (isTaskField) 2 else Int.MAX_VALUE,
                                    overflow = if (isTaskField) TextOverflow.Ellipsis else TextOverflow.Clip,
                                    modifier = Modifier.weight(1f),
                                )
                            }
                        }
                    }
                    HorizontalDivider(thickness = 0.5.dp, color = p.s2)
                }
            }
            if (settingsItems.isNotEmpty()) {
                ActionCardSettingsSection(
                    store = store,
                    items = settingsItems,
                    values = draftValues,
                    disabled = submittingActionId != null,
                    inSidebar = inSidebar,
                    accentColor = pal.accent,
                    onAccentColor = pal.onAccent,
                    onChange = { slot, nextVal ->
                        draftValues = draftValues + (slot to nextVal)
                        if (localError.isNotEmpty()) localError = ""
                    },
                )
            }
            if (hasItems) {
                Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    items.forEach { item ->
                        val resolved = isCardItemResolved(item)
                        val itemActs = item.actions.orEmpty()
                        val itemErr = itemErrors[item.id]
                            ?: if (item.status == "failed") item.errorText.orEmpty() else ""
                        val itemStatusLabel = if (resolved) {
                            resolveCardItemStatusKey(item)?.let { store.t(it) }
                                ?: item.resolvedLabel?.takeIf { it.isNotBlank() }
                                ?: store.t(if (item.status == "dismissed") "cardStatusDismissed" else "cardStatusConfirmed")
                        } else {
                            ""
                        }
                        Surface(
                            color = if (resolved) p.s1.copy(alpha = 0.62f) else p.s1,
                            shape = OptionShape,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(
                                modifier = Modifier.padding(horizontal = 11.dp, vertical = 9.dp),
                                verticalArrangement = Arrangement.spacedBy(5.dp),
                            ) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    FlowRow(
                                        modifier = Modifier.weight(1f),
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        verticalArrangement = Arrangement.spacedBy(4.dp),
                                    ) {
                                        Text(
                                            text = item.title,
                                            color = if (resolved) p.mute else p.text,
                                            fontSize = PebbleFont.secondary,
                                            fontWeight = if (resolved) FontWeight.Medium else FontWeight.SemiBold,
                                            lineHeight = PebbleFont.secondary * 1.4f,
                                        )
                                        item.badge?.trim()?.takeIf { it.isNotEmpty() }?.let { badge ->
                                            Surface(color = p.s2, shape = CircleShape) {
                                                Text(
                                                    text = badge,
                                                    color = if (resolved) p.mute else p.text2,
                                                    fontSize = PebbleFont.caption,
                                                    fontWeight = FontWeight.Medium,
                                                    modifier = Modifier.padding(horizontal = 7.dp, vertical = 1.dp),
                                                )
                                            }
                                        }
                                    }
                                    if (resolved) {
                                        Surface(color = p.s2, shape = CircleShape) {
                                            Text(
                                                text = itemStatusLabel,
                                                color = p.text2,
                                                fontSize = PebbleFont.caption,
                                                fontWeight = FontWeight.Medium,
                                                modifier = Modifier.padding(horizontal = 7.dp, vertical = 1.dp),
                                            )
                                        }
                                    }
                                }
                                item.description?.trim()?.takeIf { it.isNotEmpty() }?.let { desc ->
                                    Text(
                                        text = desc,
                                        color = if (resolved) p.mute else p.text2,
                                        fontSize = PebbleFont.caption,
                                        lineHeight = PebbleFont.caption * 1.45f,
                                    )
                                }
                                if (itemErr.isNotEmpty()) {
                                    Surface(color = p.pink, shape = OptionShape, modifier = Modifier.fillMaxWidth()) {
                                        Text(
                                            text = store.t("cardFailedPrefix") + itemErr,
                                            color = p.pinkInk,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.SemiBold,
                                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 6.dp),
                                        )
                                    }
                                }
                                if (!resolved && itemActs.isNotEmpty()) {
                                    val itemBusy = submittingItemKey != null
                                    FlowRow(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End),
                                        verticalArrangement = Arrangement.spacedBy(4.dp),
                                    ) {
                                        itemActs.forEach { act ->
                                            val itemKey = "${item.id}::${act.id}"
                                            val thisBusy = submittingItemKey == itemKey
                                            val actLabel = when (act.kind) {
                                                "memory_revert_global" -> store.t("cardActionRevertGlobalRule")
                                                "memory_demote_to_project" -> store.t("cardActionDemoteToProject")
                                                else -> act.label
                                            }
                                            val btnLabel = if (thisBusy) store.t("cardSubmitting") else actLabel
                                            TextButton(
                                                onClick = {
                                                    if (itemBusy) return@TextButton
                                                    itemErrors = itemErrors - item.id
                                                    submittingItemKey = itemKey
                                                    if (act.kind != "dismiss") {
                                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                                    }
                                                    scope.launch {
                                                        try {
                                                            store.respondCard(card.id, act.id, itemId = item.id)
                                                        } catch (t: Throwable) {
                                                            val codeKey = (t as? HubException)?.let { resolveVaultCardErrorKey(it.code) }
                                                            val msg = codeKey?.let { store.t(it) } ?: errText(t, store.t("cardStatusFailed"))
                                                            itemErrors = itemErrors + (item.id to msg)
                                                        } finally {
                                                            submittingItemKey = null
                                                        }
                                                    }
                                                },
                                                enabled = !itemBusy,
                                                colors = ButtonDefaults.textButtonColors(
                                                    contentColor = if (act.style == "danger") p.danger else p.text2,
                                                ),
                                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                                                modifier = Modifier.defaultMinSize(minHeight = 48.dp),
                                            ) {
                                                Text(
                                                    text = btnLabel,
                                                    fontSize = PebbleFont.caption,
                                                    fontWeight = FontWeight.Medium,
                                                )
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            if (options.isNotEmpty()) {
                Column(modifier = Modifier.fillMaxWidth().selectableGroup(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    options.forEach { opt ->
                        val selected = selectedOpt == opt.id
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .defaultMinSize(minHeight = 48.dp)
                                .clip(OptionShape)
                                .background(if (selected) pal.soft else Color.Transparent)
                                .selectable(
                                    selected = selected,
                                    enabled = submittingActionId == null,
                                    role = Role.RadioButton,
                                    onClick = {
                                        selectedOpt = opt.id
                                        if (localError.isNotEmpty()) localError = ""
                                    },
                                )
                                .padding(horizontal = 10.dp, vertical = 7.dp),
                            horizontalArrangement = Arrangement.spacedBy(9.dp),
                            verticalAlignment = Alignment.Top,
                        ) {
                            Box(
                                contentAlignment = Alignment.Center,
                                modifier = Modifier
                                    .padding(top = 3.dp)
                                    .size(14.dp)
                                    .border(1.5.dp, if (selected) pal.collabInk else p.mute, CircleShape),
                            ) {
                                if (selected) {
                                    Box(modifier = Modifier.size(7.dp).clip(CircleShape).background(pal.collabInk))
                                }
                            }
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                    Text(
                                        text = opt.label,
                                        color = p.text,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                                    )
                                    opt.badge?.takeIf { it.isNotBlank() }?.let { badge ->
                                        Text(
                                            text = badge,
                                            color = p.sageInk,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.Medium,
                                        )
                                    }
                                }
                                opt.description?.takeIf { it.isNotBlank() }?.let { desc ->
                                    Text(
                                        text = desc,
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        lineHeight = PebbleFont.caption * 1.4f,
                                    )
                                }
                            }
                        }
                    }
                }
            }
            if (effectiveError.isNotEmpty()) {
                Surface(color = p.pink, shape = OptionShape, modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(horizontal = 10.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(
                            text = store.t("cardFailedPrefix") + effectiveError,
                            color = p.pinkInk,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                        )
                        Text(text = store.t("cardRetryHint"), color = p.pinkInk, fontSize = PebbleFont.caption)
                    }
                }
            }
            if (actions.isNotEmpty()) {
                val busy = submittingActionId != null
                FlowRow(
                    modifier = Modifier.fillMaxWidth().padding(top = 2.dp),
                    horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    actions.forEach { act: ChatCardAction ->
                        val isOpenDesktopAct = act.kind == "takeover_open_desktop"
                        val isThisBusy = !isOpenDesktopAct && submittingActionId == act.id
                        val resolvedLabel = when {
                            act.kind == "vault_save_approve" -> store.t(
                                if (payloadBool(act.payload, "overwrite") || isVaultSaveOverwrite) {
                                    "cardVaultOverwriteApproveAction"
                                } else {
                                    "cardVaultSaveApproveAction"
                                },
                            )
                            act.kind == "vault_save_reject" -> store.t("cardVaultSaveRejectAction")
                            isOpenDesktopAct -> store.t("cardTakeoverOpenAction")
                            act.kind == "takeover_resolve" -> store.t("resumeShort")
                            act.kind == "takeover_cancel" -> store.t("cancel")
                            act.kind == "apply_settings" && act.label.trim() == "Apply" -> store.t("cardApplyAction")
                            act.kind == "dismiss" && act.label.trim() == "Dismiss" -> store.t("cardDismissAction")
                            act.kind == "task_keep_waiting" -> store.t("taskActionKeepWaiting")
                            act.kind == "task_cancel" -> store.t("taskActionStop")
                            act.kind == "task_redispatch" -> store.t("taskActionRedispatch")
                            act.kind == "task_resume" -> store.t("taskActionResume")
                            act.kind == "memory_revert_global" -> store.t("cardActionRevertGlobalRule")
                            act.kind == "memory_demote_to_project" -> store.t("cardActionDemoteToProject")
                            else -> act.label
                        }
                        val btnLabel = if (isThisBusy) store.t("cardSubmitting") else resolvedLabel
                        val onTrigger: () -> Unit = {
                            if (isOpenDesktopAct) {
                                haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                val actTakeoverId = payloadString(act.payload, "takeoverId")
                                val actTaskId = payloadString(act.payload, "taskId").ifEmpty { card.taskId?.trim().orEmpty() }
                                val actTakeover = store.takeovers.firstOrNull { actTakeoverId.isNotEmpty() && it.id == actTakeoverId }
                                    ?: store.takeovers.firstOrNull { actTaskId.isNotEmpty() && it.taskId == actTaskId }
                                    ?: matchedTakeover
                                val actTask = if (actTaskId.isNotEmpty()) {
                                    store.tasks[botId]?.firstOrNull { it.id == actTaskId }
                                        ?: store.tasks.values.firstNotNullOfOrNull { list -> list.firstOrNull { it.id == actTaskId } }
                                } else {
                                    matchedTask
                                }
                                val target = resolveTakeoverActionDesktopTarget(
                                    payload = act.payload,
                                    fallbackTakeover = actTakeover,
                                    fallbackTask = actTask,
                                    messageOriginHost = messageOriginHost,
                                    desktopTargets = store.desktopTargets,
                                    selfHostId = store.effectiveSelfHostId,
                                )
                                val targetBot = resolveTakeoverActionBotId(
                                    payload = act.payload,
                                    fallbackTakeover = actTakeover,
                                    fallbackBotId = botId,
                                )
                                onOpenDesktop?.invoke(target, targetBot.ifEmpty { null })
                            } else if (!busy) {
                                localError = ""
                                submittingActionId = act.id
                                if (act.kind != "dismiss") {
                                    haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                }
                                val chosen = if (options.isEmpty()) null else selectedOpt.ifBlank { null }
                                val sendValues = if (act.kind == "apply_settings" && settingsItems.isNotEmpty()) draftValues else null
                                scope.launch {
                                    try {
                                        store.respondCard(card.id, act.id, chosen, sendValues)
                                    } catch (t: Throwable) {
                                        val codeKey = (t as? HubException)?.let { resolveVaultCardErrorKey(it.code) }
                                        localError = codeKey?.let { store.t(it) } ?: errText(t, store.t("cardStatusFailed"))
                                    } finally {
                                        submittingActionId = null
                                    }
                                }
                            }
                        }
                        when {
                            isOpenDesktopAct -> {
                                Button(
                                    onClick = onTrigger,
                                    enabled = !busy && onOpenDesktop != null,
                                    colors = ButtonDefaults.buttonColors(containerColor = p.busy, contentColor = p.onBusy),
                                    contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                                    modifier = Modifier.defaultMinSize(minHeight = 48.dp),
                                ) {
                                    Text(text = btnLabel, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                }
                            }
                            act.style == "primary" -> {
                                Button(
                                    onClick = onTrigger,
                                    enabled = !busy,
                                    colors = ButtonDefaults.buttonColors(containerColor = pal.accent, contentColor = pal.onAccent),
                                    contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                                    modifier = Modifier.defaultMinSize(minHeight = 48.dp),
                                ) {
                                    Text(text = btnLabel, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                }
                            }
                            act.style == "danger" -> {
                                TextButton(
                                    onClick = onTrigger,
                                    enabled = !busy,
                                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                                    modifier = Modifier.defaultMinSize(minHeight = 48.dp),
                                ) {
                                    Text(text = btnLabel, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                                }
                            }
                            else -> {
                                TextButton(
                                    onClick = onTrigger,
                                    enabled = !busy,
                                    colors = ButtonDefaults.textButtonColors(contentColor = p.text2),
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                                    modifier = Modifier.defaultMinSize(minHeight = 48.dp),
                                ) {
                                    Text(text = btnLabel, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
