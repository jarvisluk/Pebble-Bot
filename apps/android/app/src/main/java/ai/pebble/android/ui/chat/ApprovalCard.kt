package ai.pebble.android.ui.chat

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingApproval
import ai.pebble.android.data.PermissionOption
import ai.pebble.android.data.UpdateStatus
import ai.pebble.android.data.errText
import ai.pebble.android.data.parseIsoInstant
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlin.math.ceil

private val approvalPrettyJson = Json { prettyPrint = true }
private val approvalButtonShape = RoundedCornerShape(12.dp)

@Immutable
internal data class WorkspaceAuthDetails(
    val deviceId: String = "",
    val deviceName: String = "",
    val path: String = "",
    val taskTitle: String = "",
    val taskSummary: String = "",
) {
    val hasContent: Boolean
        get() = deviceName.isNotEmpty() || path.isNotEmpty() || taskTitle.isNotEmpty() || taskSummary.isNotEmpty()
}

@Immutable
internal data class UpdateApprovalDetails(
    val hostLabel: String = "",
    val hostPlatform: String = "",
    val currentVersion: String = "",
    val targetVersion: String = "",
    val versionChange: String = "",
    val source: String = "",
    val sourceDetail: String = "",
    val localPath: String = "",
    val installPath: String = "",
    val installKind: String = "",
    val sha256: String = "",
    val requester: String = "",
) {
    val hasTechnicalDetails: Boolean
        get() = source.isNotEmpty() || sourceDetail.isNotEmpty() || localPath.isNotEmpty() ||
            installPath.isNotEmpty() || sha256.isNotEmpty() || requester.isNotEmpty()
}

@Immutable
internal data class ResolvedApprovalActions(
    val isUpdate: Boolean = false,
    val allowOnceLabel: String,
    val allowAlwaysLabel: String,
    val rejectLabel: String,
    val immediateLabel: String = "",
    val allowOnceOpt: PermissionOption?,
    val allowAlwaysOpt: PermissionOption?,
    val immediateOpt: PermissionOption? = null,
    val rejectOpt: PermissionOption?,
    val showAllowAlways: Boolean,
)

@Immutable
internal data class ApprovalExpiryLabel(
    val text: String,
    val expired: Boolean,
)

internal fun isUpdateApproval(approval: PendingApproval): Boolean {
    val k = approval.kind.orEmpty().trim().lowercase()
    val t = approval.toolName.trim().lowercase()
    return k == "update" || t == "pebble.update.apply"
}

internal fun isHighRiskApproval(approval: PendingApproval): Boolean {
    if (isUpdateApproval(approval)) return true
    val k = approval.kind.orEmpty().trim().lowercase()
    return k == "shell"
}

internal fun parseApprovalRawInput(rawInput: JsonElement?): JsonObject? {
    if (rawInput == null || rawInput is JsonNull) return null
    if (rawInput is JsonObject) return rawInput
    if (rawInput is JsonPrimitive && rawInput.isString) {
        val trimmed = rawInput.content.trim()
        if (trimmed.isEmpty()) return null
        return runCatching { HubJson.parseToJsonElement(trimmed) as? JsonObject }.getOrNull()
    }
    return null
}

internal fun hasApprovalRawInput(rawInput: JsonElement?): Boolean {
    if (rawInput == null || rawInput is JsonNull) return false
    if (rawInput is JsonObject) return rawInput.isNotEmpty()
    if (rawInput is JsonPrimitive && rawInput.isString) return rawInput.content.trim().isNotEmpty()
    return false
}

internal fun formatApprovalRawInput(rawInput: JsonElement?): String {
    if (rawInput == null || rawInput is JsonNull) return ""
    val parsed = parseApprovalRawInput(rawInput)
    if (parsed != null) {
        if (parsed.isEmpty()) return ""
        return runCatching { approvalPrettyJson.encodeToString(JsonObject.serializer(), parsed) }.getOrDefault("")
    }
    if (rawInput is JsonPrimitive && rawInput.isString) {
        return rawInput.content.trim()
    }
    return ""
}

private fun JsonObject?.readTrimmedString(key: String): String {
    val prim = this?.get(key) as? JsonPrimitive ?: return ""
    return if (prim.isString) prim.content.trim() else ""
}

internal fun extractWorkspaceAuthDetails(approval: PendingApproval): WorkspaceAuthDetails? {
    if (approval.kind != "workspace_auth") return null
    val obj = parseApprovalRawInput(approval.rawInput)
    val deviceId = obj.readTrimmedString("deviceId").ifEmpty { approval.deviceId.orEmpty().trim() }
    val deviceName = obj.readTrimmedString("deviceName").ifEmpty { deviceId }
    val path = obj.readTrimmedString("path")
    val taskTitle = obj.readTrimmedString("taskTitle").ifEmpty { approval.taskTitle.orEmpty().trim() }
    val taskSummary = obj.readTrimmedString("taskSummary")
    return WorkspaceAuthDetails(
        deviceId = deviceId,
        deviceName = deviceName,
        path = path,
        taskTitle = taskTitle,
        taskSummary = taskSummary,
    )
}

internal fun extractUpdateApprovalDetails(approval: PendingApproval): UpdateApprovalDetails? {
    if (!isUpdateApproval(approval)) return null
    val obj = parseApprovalRawInput(approval.rawInput)
    val hostName = obj.readTrimmedString("hostName")
    val hostId = obj.readTrimmedString("hostId")
    val fallbackHost = approval.deviceId.orEmpty().trim()
    val hostLabel = hostName.ifEmpty { hostId.ifEmpty { fallbackHost } }
    val hostPlatform = obj.readTrimmedString("hostPlatform")
    val currentVersion = obj.readTrimmedString("currentVersion")
    val targetVersion = obj.readTrimmedString("targetVersion")
    val versionChange = when {
        currentVersion.isNotEmpty() && targetVersion.isNotEmpty() -> "$currentVersion -> $targetVersion"
        targetVersion.isNotEmpty() -> targetVersion
        else -> currentVersion
    }
    val source = obj.readTrimmedString("source")
    val sourceDetail = obj.readTrimmedString("sourceDetail")
    val localPath = obj.readTrimmedString("localPath")
    val installPath = obj.readTrimmedString("installPath")
    val installKind = obj.readTrimmedString("installKind")
    val sha256 = obj.readTrimmedString("sha256")
    val requester = listOf(
        obj.readTrimmedString("requestedByBot"),
        obj.readTrimmedString("requestedByTask"),
    ).filter { it.isNotEmpty() }.joinToString(" / ")
    return UpdateApprovalDetails(
        hostLabel = hostLabel,
        hostPlatform = hostPlatform,
        currentVersion = currentVersion,
        targetVersion = targetVersion,
        versionChange = versionChange,
        source = source,
        sourceDetail = sourceDetail,
        localPath = localPath,
        installPath = installPath,
        installKind = installKind,
        sha256 = sha256,
        requester = requester,
    )
}

internal fun formatApprovalExpiry(
    expiresAt: String?,
    nowMs: Long,
    translate: (String, Map<String, Any>) -> String,
): ApprovalExpiryLabel? {
    val instant = parseIsoInstant(expiresAt) ?: return null
    val remainingMs = instant.toEpochMilli() - nowMs
    if (remainingMs <= 0L) {
        return ApprovalExpiryLabel(text = translate("approvalExpired", emptyMap()), expired = true)
    }
    val totalSec = ceil(remainingMs / 1000.0).toInt()
    if (totalSec < 60) {
        return ApprovalExpiryLabel(
            text = translate("approvalExpiresInSec", mapOf("sec" to maxOf(1, totalSec))),
            expired = false,
        )
    }
    val mins = ceil(remainingMs / 60_000.0).toInt()
    return ApprovalExpiryLabel(
        text = translate("approvalExpiresInMin", mapOf("min" to mins)),
        expired = false,
    )
}

internal fun formatUpgradePhaseText(
    status: UpdateStatus,
    translate: (String, Map<String, Any>) -> String,
): String {
    val verLabel = status.targetVersion.orEmpty().trim()
        .ifEmpty { status.latest?.version.orEmpty().trim() }
        .ifEmpty { "Pebble" }
    return when (status.state) {
        "downloading" -> translate("updateBarDownloading", mapOf("version" to verLabel, "pct" to status.progress))
        "verifying" -> translate("updateBarVerifying", mapOf("version" to verLabel))
        "draining" -> {
            val active = status.activeJobCount
            if (active > 0) {
                translate("updateBarDrainingCount", mapOf("count" to active))
            } else {
                translate("updateBarDrainingZero", emptyMap())
            }
        }
        "waiting_idle" -> {
            val active = status.activeJobCount
            if (active > 0) {
                translate("updateBarDrainingCount", mapOf("count" to active))
            } else {
                translate("updateBarWaitingIdle", mapOf("version" to verLabel))
            }
        }
        "restarting" -> translate("updateBarRestarting", mapOf("version" to verLabel))
        else -> translate("updateBarWaitingIdle", mapOf("version" to verLabel))
    }
}

internal fun resolveApprovalActions(
    approval: PendingApproval,
    translate: (String) -> String,
): ResolvedApprovalActions {
    val opts = approval.options.orEmpty()
    val rejectOpt = opts.firstOrNull { it.kind == "reject" }

    if (isUpdateApproval(approval)) {
        val gracefulOpt = opts.firstOrNull { it.id == "upgrade_graceful" }
            ?: opts.firstOrNull { it.kind == "allow_once" && it.id != "upgrade_immediate" }
        val immediateOpt = opts.firstOrNull { it.id == "upgrade_immediate" }
            ?: opts.firstOrNull { it.kind == "allow_once" && it.id != gracefulOpt?.id }
        return ResolvedApprovalActions(
            isUpdate = true,
            allowOnceLabel = translate("approvalUpgradeGraceful"),
            allowAlwaysLabel = "",
            rejectLabel = translate("approvalReject"),
            immediateLabel = translate("approvalUpgradeImmediate"),
            allowOnceOpt = gracefulOpt,
            allowAlwaysOpt = null,
            immediateOpt = immediateOpt,
            rejectOpt = rejectOpt,
            showAllowAlways = false,
        )
    }

    val allowOnceOpt = opts.firstOrNull { it.kind == "allow_once" }
    val allowAlwaysOpt = opts.firstOrNull { it.kind == "allow_always" }
    val showAllowAlways = allowAlwaysOpt != null || (approval.kind == "workspace_auth" && opts.isEmpty())

    if (approval.kind == "workspace_auth") {
        return ResolvedApprovalActions(
            isUpdate = false,
            allowOnceLabel = translate("approvalWorkspaceAllowOnce"),
            allowAlwaysLabel = translate("approvalWorkspaceAllowAlways"),
            rejectLabel = translate("approvalReject"),
            allowOnceOpt = allowOnceOpt,
            allowAlwaysOpt = allowAlwaysOpt,
            rejectOpt = rejectOpt,
            showAllowAlways = showAllowAlways,
        )
    }

    fun localizeStandardLabel(raw: String?, fallbackKey: String): String {
        val trimmed = raw?.trim().orEmpty()
        if (trimmed.isEmpty()) return translate(fallbackKey)
        return when (trimmed.lowercase()) {
            "allow once", "allow", "approve", "approve once", "allow this time" -> translate("approvalAllowOnce")
            "allow always", "always allow", "always", "allow for session", "allow session" -> translate("approvalAllowAlways")
            "reject", "deny", "decline", "cancel" -> translate("approvalReject")
            else -> trimmed
        }
    }

    return ResolvedApprovalActions(
        isUpdate = false,
        allowOnceLabel = localizeStandardLabel(allowOnceOpt?.label, "approvalAllowOnce"),
        allowAlwaysLabel = localizeStandardLabel(allowAlwaysOpt?.label, "approvalAllowAlways"),
        rejectLabel = localizeStandardLabel(rejectOpt?.label, "approvalReject"),
        allowOnceOpt = allowOnceOpt,
        allowAlwaysOpt = allowAlwaysOpt,
        rejectOpt = rejectOpt,
        showAllowAlways = showAllowAlways,
    )
}

internal fun cloneAttributionBadgeText(
    taskAlias: String?,
    taskTitle: String?,
    taskId: String?,
    translate: (String, Map<String, Any>) -> String,
): String? {
    val alias = taskAlias?.trim()?.removePrefix("@")?.trim().orEmpty()
    if (alias.isNotEmpty()) {
        return translate("cloneFromBadge", mapOf("name" to alias))
    }
    val source = taskTitle?.trim().orEmpty().ifEmpty { taskId?.trim().orEmpty() }
    if (source.isNotEmpty()) {
        return translate("cloneSourceBadge", mapOf("name" to source))
    }
    return null
}

@Composable
internal fun CloneAttributionPill(text: String, modifier: Modifier = Modifier) {
    val p = LocalPalette.current
    Surface(modifier = modifier, color = p.s1, shape = CircleShape) {
        Text(
            text = text,
            color = p.text2,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ApprovalCardView(store: PebbleStore, approval: PendingApproval, pal: BotAccent) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val haptic = LocalHapticFeedback.current
    var reason by remember(approval.id) { mutableStateOf("") }
    var showNote by remember(approval.id) { mutableStateOf(false) }
    var showDetails by remember(approval.id) { mutableStateOf(false) }
    var submitting by remember(approval.id) { mutableStateOf(false) }
    var err by remember(approval.id) { mutableStateOf("") }
    var nowMs by remember(approval.id) { mutableLongStateOf(System.currentTimeMillis()) }

    LaunchedEffect(approval.id, approval.expiresAt) {
        val targetMs = parseIsoInstant(approval.expiresAt)?.toEpochMilli() ?: return@LaunchedEffect
        while (true) {
            val currentMs = System.currentTimeMillis()
            val remainingMs = targetMs - currentMs
            if (remainingMs <= 0L) {
                if (nowMs < targetMs) nowMs = currentMs
                break
            }
            delay(minOf(15_000L, remainingMs))
            nowMs = System.currentTimeMillis()
        }
    }

    val kind = approval.kind.orEmpty().ifEmpty { "other" }
    val isWorkspaceAuth = kind == "workspace_auth"
    val isUpdate = isUpdateApproval(approval)
    val isHighRisk = isHighRiskApproval(approval)

    val kindKey = "permKind_$kind"
    val kindLabel = if (isWorkspaceAuth) {
        store.t("permKind_workspace_auth")
    } else {
        val translated = store.t(kindKey)
        if (translated == kindKey) kind else translated
    }

    val actions = remember(approval.id, approval.kind, approval.toolName, approval.options, store.langRevision) {
        resolveApprovalActions(approval) { key -> store.t(key) }
    }
    val wsDetails = remember(approval.id, approval.kind, approval.rawInput, approval.deviceId, approval.taskTitle) {
        extractWorkspaceAuthDetails(approval)
    }
    val updateDetails = remember(approval.id, approval.kind, approval.toolName, approval.rawInput, approval.deviceId) {
        extractUpdateApprovalDetails(approval)
    }
    val displayWsDeviceName = remember(wsDetails, store.nodes) {
        if (wsDetails == null) {
            ""
        } else if (wsDetails.deviceName.isNotEmpty() && wsDetails.deviceName != wsDetails.deviceId) {
            wsDetails.deviceName
        } else {
            taskDeviceLabel(wsDetails.deviceId, store.nodes) ?: wsDetails.deviceName
        }
    }
    val rawPretty = remember(approval.id, approval.rawInput, isWorkspaceAuth) {
        if (isWorkspaceAuth || !hasApprovalRawInput(approval.rawInput)) {
            ""
        } else {
            formatApprovalRawInput(approval.rawInput)
        }
    }

    val displayTitle = remember(approval.id, approval.title, approval.toolName, isUpdate, kindLabel, store.langRevision) {
        if (isUpdate) {
            store.t("approvalUpdateTitle")
        } else {
            val raw = approval.title.orEmpty().trim()
            if (raw.isNotEmpty() && raw != approval.toolName) {
                raw
            } else {
                kindLabel.ifBlank { store.t("approvalTitle") }
            }
        }
    }

    val summary = approval.summary.orEmpty().trim()
    val showSummary = !isUpdate && summary.isNotEmpty() &&
        (wsDetails == null || (summary != wsDetails.taskSummary && summary != wsDetails.path))

    val hasDetailsSection = if (isWorkspaceAuth) {
        false
    } else if (isUpdate) {
        (updateDetails?.hasTechnicalDetails == true) || rawPretty.isNotEmpty()
    } else {
        approval.toolName.isNotBlank() || rawPretty.isNotEmpty()
    }

    val expiryLabel = remember(approval.expiresAt, nowMs, store.langRevision) {
        formatApprovalExpiry(approval.expiresAt, nowMs, store::t)
    }

    fun submit(decision: String, optionId: String?, denyReason: String?) {
        if (submitting) return
        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
        submitting = true
        err = ""
        scope.launch {
            try {
                store.replyApproval(id = approval.id, decision = decision, optionId = optionId, reason = denyReason)
            } catch (e: Throwable) {
                err = errText(e, store.t("updateFailed"))
            } finally {
                submitting = false
            }
        }
    }

    val devLabel = if ((!isWorkspaceAuth && !isUpdate) || (isWorkspaceAuth && displayWsDeviceName.isEmpty())) {
        taskDeviceLabel(approval.deviceId, store.nodes)
    } else {
        null
    }
    val cloneOrigin = cloneAttributionBadgeText(
        taskAlias = approval.taskAlias,
        taskTitle = approval.taskTitle,
        taskId = approval.taskId,
        translate = store::t,
    )
    val eyebrowText = listOfNotNull(
        store.t("approvalWaitingBadge"),
        kindLabel.takeIf { it.isNotBlank() },
        devLabel,
        cloneOrigin,
    ).joinToString(" \u00b7 ")
    val eyebrowDotColor = if (isHighRisk) p.danger else p.busy
    val eyebrowTextColor = if (isHighRisk) p.pinkInk else p.busyInk

    L4DecisionCardShell(
        warn = isHighRisk,
        modifier = Modifier.testTag("chat.approval.l4"),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = 15.dp, vertical = 14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            L4EyebrowRow(
                dotColor = eyebrowDotColor,
                text = eyebrowText,
                textColor = eyebrowTextColor,
                trailing = expiryLabel?.let { exp ->
                    {
                        Text(
                            text = exp.text,
                            color = if (exp.expired) p.pinkInk else p.mute,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                        )
                    }
                },
            )

            Text(
                text = displayTitle,
                color = p.text,
                fontSize = PebbleFont.cardTitle,
                fontWeight = FontWeight.SemiBold,
            )

            if (updateDetails != null) {
                UpdateSummaryGrid(store = store, details = updateDetails)
            } else if (wsDetails != null && (displayWsDeviceName.isNotEmpty() || wsDetails.hasContent)) {
                WorkspaceAuthDetailsBlock(store = store, wsDetails = wsDetails, displayWsDeviceName = displayWsDeviceName)
            }

            if (showSummary) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .background(p.s1)
                        .padding(horizontal = 12.dp, vertical = 10.dp),
                ) {
                    Text(
                        text = summary,
                        color = p.text,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.secondary,
                    )
                }
            }

            if (hasDetailsSection) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    TextButton(
                        onClick = { showDetails = !showDetails },
                        modifier = Modifier.heightIn(min = 48.dp),
                        contentPadding = PaddingValues(horizontal = 4.dp, vertical = 6.dp),
                    ) {
                        Icon(
                            painter = painterResource(if (showDetails) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                            contentDescription = null,
                            tint = p.text2,
                            modifier = Modifier.size(16.dp),
                        )
                        Text(
                            text = store.t("approvalViewDetails"),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                            modifier = Modifier.padding(start = 4.dp),
                        )
                    }
                    AnimatedVisibility(visible = showDetails) {
                        ApprovalDetailsBody(
                            store = store,
                            approval = approval,
                            updateDetails = updateDetails,
                            rawPretty = rawPretty,
                        )
                    }
                }
            }

            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                TextButton(
                    onClick = { showNote = !showNote },
                    enabled = !submitting,
                    modifier = Modifier
                        .heightIn(min = 48.dp)
                        .testTag("chat.approval.noteToggle"),
                    contentPadding = PaddingValues(horizontal = 4.dp, vertical = 6.dp),
                ) {
                    Text(
                        text = store.t(if (showNote) "approvalHideNote" else "approvalAddNote"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                }
                AnimatedVisibility(visible = showNote) {
                    TextField(
                        value = reason,
                        onValueChange = { reason = it },
                        enabled = !submitting,
                        placeholder = { Text(store.t("approvalReasonPh"), color = p.mute, fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                        shape = PebbleDimens.rowShape,
                        colors = TextFieldDefaults.colors(
                            focusedContainerColor = p.s1,
                            unfocusedContainerColor = p.s1,
                            disabledContainerColor = p.s1,
                            focusedIndicatorColor = Color.Transparent,
                            unfocusedIndicatorColor = Color.Transparent,
                            disabledIndicatorColor = Color.Transparent,
                            cursorColor = p.accent,
                            focusedTextColor = p.text,
                            unfocusedTextColor = p.text,
                        ),
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            }

            if (err.isNotEmpty()) {
                Text(err, color = p.danger, fontSize = PebbleFont.secondary)
            }

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                OutlinedButton(
                    onClick = { submit("reject", actions.rejectOpt?.id, reason.trim().ifEmpty { null }) },
                    enabled = !submitting,
                    shape = approvalButtonShape,
                    modifier = Modifier.heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                ) {
                    Text(actions.rejectLabel, color = p.text, fontSize = PebbleFont.body)
                }
                if (actions.isUpdate) {
                    OutlinedButton(
                        onClick = {
                            submit(
                                "allow_once",
                                actions.immediateOpt?.id ?: "upgrade_immediate",
                                reason.trim().ifEmpty { null },
                            )
                        },
                        enabled = !submitting,
                        shape = approvalButtonShape,
                        border = BorderStroke(1.dp, p.danger.copy(alpha = 0.55f)),
                        modifier = Modifier.heightIn(min = 48.dp),
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                    ) {
                        Text(actions.immediateLabel, color = p.pinkInk, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
                    }
                    Button(
                        onClick = {
                            submit(
                                "allow_once",
                                actions.allowOnceOpt?.id ?: "upgrade_graceful",
                                reason.trim().ifEmpty { null },
                            )
                        },
                        enabled = !submitting,
                        shape = approvalButtonShape,
                        modifier = Modifier.heightIn(min = 48.dp),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = pal.accent,
                            contentColor = pal.onAccent,
                        ),
                        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                    ) {
                        Text(actions.allowOnceLabel, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                    }
                } else {
                    if (actions.showAllowAlways) {
                        OutlinedButton(
                            onClick = { submit("allow_always", actions.allowAlwaysOpt?.id, reason.trim().ifEmpty { null }) },
                            enabled = !submitting,
                            shape = approvalButtonShape,
                            modifier = Modifier.heightIn(min = 48.dp),
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                        ) {
                            Text(actions.allowAlwaysLabel, color = p.text, fontSize = PebbleFont.body)
                        }
                    }
                    Button(
                        onClick = { submit("allow_once", actions.allowOnceOpt?.id, reason.trim().ifEmpty { null }) },
                        enabled = !submitting,
                        shape = approvalButtonShape,
                        modifier = Modifier.heightIn(min = 48.dp),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = pal.accent,
                            contentColor = pal.onAccent,
                        ),
                        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                    ) {
                        Text(actions.allowOnceLabel, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        }
    }
}

@Composable
private fun UpdateSummaryGrid(store: PebbleStore, details: UpdateApprovalDetails) {
    val p = LocalPalette.current
    val hostText = listOf(details.hostLabel, details.hostPlatform).filter { it.isNotBlank() }.joinToString(" \u00b7 ")
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(PebbleDimens.rowShape)
            .background(p.s1)
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        ApprovalKvRow(label = store.t("approvalUpdateHostLabel"), value = hostText.ifEmpty { "\u2014" }, mono = false)
        ApprovalKvRow(label = store.t("approvalUpdateVersionLabel"), value = details.versionChange.ifEmpty { "\u2014" }, mono = true)
        ApprovalKvRow(label = store.t("approvalUpdateTimingLabel"), value = store.t("approvalUpdateTimingGraceful"), mono = false)
    }
}

@Composable
private fun ApprovalKvRow(label: String, value: String, mono: Boolean) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.Top,
    ) {
        Text(
            text = label,
            color = p.mute,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.SemiBold,
            modifier = Modifier.widthIn(min = 76.dp),
        )
        Text(
            text = value,
            color = p.text,
            fontFamily = if (mono) MonoFont else null,
            fontSize = PebbleFont.secondary,
            fontWeight = FontWeight.Medium,
            modifier = Modifier.weight(1f),
        )
    }
}

@Composable
private fun ApprovalDetailsBody(
    store: PebbleStore,
    approval: PendingApproval,
    updateDetails: UpdateApprovalDetails?,
    rawPretty: String,
) {
    val p = LocalPalette.current
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(PebbleDimens.rowShape)
            .background(p.s1)
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        if (updateDetails != null) {
            val localizedSource = when (updateDetails.source.lowercase()) {
                "local" -> store.t("approvalUpdateSourceLocal")
                "peer" -> store.t("approvalUpdateSourcePeer")
                "release" -> store.t("approvalUpdateSourceRelease")
                else -> updateDetails.source
            }
            val sourceText = listOf(localizedSource, updateDetails.sourceDetail).filter { it.isNotBlank() }.joinToString(" \u00b7 ")
            if (sourceText.isNotEmpty()) {
                ApprovalDetailField(label = store.t("approvalUpdateSourceLabel"), value = sourceText, mono = false)
            }
            if (updateDetails.localPath.isNotEmpty()) {
                ApprovalDetailField(label = store.t("approvalUpdatePathLabel"), value = updateDetails.localPath, mono = true)
            }
            if (updateDetails.installPath.isNotEmpty()) {
                val installText = if (updateDetails.installKind.isNotEmpty()) {
                    "${updateDetails.installPath} (${updateDetails.installKind})"
                } else {
                    updateDetails.installPath
                }
                ApprovalDetailField(label = store.t("approvalUpdateTargetPathLabel"), value = installText, mono = true)
            }
            if (updateDetails.sha256.isNotEmpty()) {
                ApprovalDetailField(label = store.t("approvalUpdateChecksumLabel"), value = updateDetails.sha256, mono = true)
            }
            if (updateDetails.requester.isNotEmpty()) {
                ApprovalDetailField(label = store.t("approvalUpdateRequesterLabel"), value = updateDetails.requester, mono = true)
            }
        } else if (approval.toolName.isNotBlank()) {
            ApprovalDetailField(label = store.t("approvalToolLabel"), value = approval.toolName, mono = true)
        }
        if (rawPretty.isNotEmpty()) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    text = store.t("approvalUpdateRawParamsLabel"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 200.dp)
                        .verticalScroll(rememberScrollState()),
                ) {
                    Text(
                        text = rawPretty,
                        color = p.text2,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.caption,
                    )
                }
            }
        }
    }
}

@Composable
private fun ApprovalDetailField(label: String, value: String, mono: Boolean) {
    val p = LocalPalette.current
    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(
            text = label,
            color = p.mute,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.SemiBold,
        )
        Text(
            text = value,
            color = p.text,
            fontFamily = if (mono) MonoFont else null,
            fontSize = if (mono) PebbleFont.caption else PebbleFont.secondary,
        )
    }
}

@Composable
private fun WorkspaceAuthDetailsBlock(
    store: PebbleStore,
    wsDetails: WorkspaceAuthDetails,
    displayWsDeviceName: String,
) {
    val p = LocalPalette.current
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(PebbleDimens.rowShape)
            .background(p.s1)
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        if (displayWsDeviceName.isNotEmpty()) {
            ApprovalDetailField(label = store.t("approvalWorkspaceDeviceLabel"), value = displayWsDeviceName, mono = false)
        }
        if (wsDetails.path.isNotEmpty()) {
            ApprovalDetailField(label = store.t("approvalWorkspacePathLabel"), value = wsDetails.path, mono = true)
        }
        if (wsDetails.taskTitle.isNotEmpty() || wsDetails.taskSummary.isNotEmpty()) {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = store.t("approvalWorkspaceTaskLabel"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
                if (wsDetails.taskTitle.isNotEmpty()) {
                    Text(
                        text = wsDetails.taskTitle,
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
                if (wsDetails.taskSummary.isNotEmpty()) {
                    Text(
                        text = wsDetails.taskSummary,
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun UpgradeInlineStatusCardView(store: PebbleStore, status: UpdateStatus) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var busyAction by remember { mutableStateOf<String?>(null) }

    val canControl = status.state != "restarting"
    val isDraining = status.state == "draining" || status.state == "waiting_idle"
    val targetVer = status.targetVersion.orEmpty().trim()
    val baseTitle = store.t("updateBarTitle")
    val titleText = if (targetVer.isNotEmpty()) "$baseTitle \u00b7 $targetVer" else baseTitle
    val hostText = status.hostName.orEmpty().trim().ifEmpty { status.hostId.orEmpty().trim() }
    val eyebrowText = listOf(titleText, hostText).filter { it.isNotBlank() }.joinToString(" \u00b7 ")
    val phaseText = formatUpgradePhaseText(status, store::t)

    L4DecisionCardShell(
        warn = false,
        modifier = Modifier.testTag("chat.upgrade.inline"),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = 15.dp, vertical = 14.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            L4EyebrowRow(
                dotColor = p.busy,
                text = eyebrowText,
                textColor = p.busyInk,
            )

            Text(
                text = phaseText,
                color = p.text,
                fontSize = PebbleFont.body,
                fontWeight = FontWeight.SemiBold,
            )

            if (isDraining) {
                Text(
                    text = store.t("updateBarDrainHint"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                )
            }

            if (canControl) {
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    OutlinedButton(
                        onClick = {
                            if (busyAction != null) return@OutlinedButton
                            busyAction = "cancel"
                            scope.launch {
                                try {
                                    store.cancelUpdate()
                                } finally {
                                    busyAction = null
                                }
                            }
                        },
                        enabled = busyAction == null,
                        shape = approvalButtonShape,
                        modifier = Modifier.heightIn(min = 48.dp),
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                    ) {
                        Text(store.t("updateBarCancel"), color = p.text, fontSize = PebbleFont.body)
                    }
                    Button(
                        onClick = {
                            if (busyAction != null) return@Button
                            busyAction = "restart"
                            scope.launch {
                                try {
                                    store.restartUpdateNow()
                                } finally {
                                    busyAction = null
                                }
                            }
                        },
                        enabled = busyAction == null,
                        shape = approvalButtonShape,
                        modifier = Modifier.heightIn(min = 48.dp),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = p.danger,
                            contentColor = Color.White,
                        ),
                        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                    ) {
                        Text(store.t("updateBarRestartNow"), fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun GlobalUpgradeBannerView(store: PebbleStore, status: UpdateStatus) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var busyAction by remember { mutableStateOf<String?>(null) }

    val canControl = status.state != "restarting"
    val targetVer = status.targetVersion.orEmpty().trim()
    val baseTitle = store.t("updateBarTitle")
    val titleText = if (targetVer.isNotEmpty()) "$baseTitle \u00b7 $targetVer" else baseTitle
    val phaseText = formatUpgradePhaseText(status, store::t)

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .background(p.busy.copy(alpha = if (p.dark) 0.16f else 0.10f))
            .statusBarsPadding()
            .testTag("global.upgrade.banner"),
    ) {
        FlowRow(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 14.dp, vertical = 8.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                modifier = Modifier.weight(1f, fill = false),
            ) {
                Box(
                    modifier = Modifier
                        .size(7.dp)
                        .clip(CircleShape)
                        .background(p.busy),
                )
                Text(
                    text = "$titleText \u00b7 $phaseText",
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }

            if (canControl) {
                Row(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    OutlinedButton(
                        onClick = {
                            if (busyAction != null) return@OutlinedButton
                            busyAction = "cancel"
                            scope.launch {
                                try {
                                    store.cancelUpdate()
                                } finally {
                                    busyAction = null
                                }
                            }
                        },
                        enabled = busyAction == null,
                        shape = approvalButtonShape,
                        modifier = Modifier.heightIn(min = 48.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("updateBarCancel"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                    Button(
                        onClick = {
                            if (busyAction != null) return@Button
                            busyAction = "restart"
                            scope.launch {
                                try {
                                    store.restartUpdateNow()
                                } finally {
                                    busyAction = null
                                }
                            }
                        },
                        enabled = busyAction == null,
                        shape = approvalButtonShape,
                        modifier = Modifier.heightIn(min = 48.dp),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = p.danger,
                            contentColor = Color.White,
                        ),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Text(store.t("updateBarRestartNow"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        }
        HorizontalDivider(thickness = 0.5.dp, color = p.busy.copy(alpha = if (p.dark) 0.34f else 0.28f))
    }
}
