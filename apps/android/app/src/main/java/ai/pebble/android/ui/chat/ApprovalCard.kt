package ai.pebble.android.ui.chat

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingApproval
import ai.pebble.android.data.PermissionOption
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive

private val approvalPrettyJson = Json { prettyPrint = true }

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
internal data class ResolvedApprovalActions(
    val allowOnceLabel: String,
    val allowAlwaysLabel: String,
    val rejectLabel: String,
    val allowOnceOpt: PermissionOption?,
    val allowAlwaysOpt: PermissionOption?,
    val rejectOpt: PermissionOption?,
    val showAllowAlways: Boolean,
)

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

internal fun resolveApprovalActions(
    approval: PendingApproval,
    translate: (String) -> String,
): ResolvedApprovalActions {
    val opts = approval.options.orEmpty()
    val allowOnceOpt = opts.firstOrNull { it.kind == "allow_once" }
    val allowAlwaysOpt = opts.firstOrNull { it.kind == "allow_always" }
    val rejectOpt = opts.firstOrNull { it.kind == "reject" }
    val showAllowAlways = allowAlwaysOpt != null || (approval.kind == "workspace_auth" && opts.isEmpty())

    if (approval.kind == "workspace_auth") {
        return ResolvedApprovalActions(
            allowOnceLabel = translate("approvalWorkspaceAllowOnce"),
            allowAlwaysLabel = translate("approvalWorkspaceAllowAlways"),
            rejectLabel = translate("approvalReject"),
            allowOnceOpt = allowOnceOpt,
            allowAlwaysOpt = allowAlwaysOpt,
            rejectOpt = rejectOpt,
            showAllowAlways = showAllowAlways,
        )
    }

    return ResolvedApprovalActions(
        allowOnceLabel = allowOnceOpt?.label?.trim().orEmpty().ifEmpty { translate("approvalAllowOnce") },
        allowAlwaysLabel = allowAlwaysOpt?.label?.trim().orEmpty().ifEmpty { translate("approvalAllowAlways") },
        rejectLabel = rejectOpt?.label?.trim().orEmpty().ifEmpty { translate("approvalReject") },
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
    var showRaw by remember(approval.id) { mutableStateOf(false) }
    var submitting by remember(approval.id) { mutableStateOf(false) }
    var err by remember(approval.id) { mutableStateOf("") }

    val kind = approval.kind.orEmpty().ifEmpty { "other" }
    val isWorkspaceAuth = kind == "workspace_auth"
    val kindKey = "permKind_$kind"
    val kindLabel = if (isWorkspaceAuth) {
        store.t("permKind_workspace_auth")
    } else {
        val translated = store.t(kindKey)
        if (translated == kindKey) kind else translated
    }
    val (kindBg, kindFg) = when (kind) {
        "shell", "update" -> p.pink to p.pinkInk
        "write" -> p.lilac to p.lilacInk
        "read" -> p.sage to p.sageInk
        "workspace_auth" -> p.busy.copy(alpha = 0.16f) to p.busyInk
        else -> p.s1 to p.text2
    }

    val actions = remember(approval.id, approval.kind, approval.options, store.langRevision) {
        resolveApprovalActions(approval) { key -> store.t(key) }
    }
    val wsDetails = remember(approval.id, approval.kind, approval.rawInput, approval.deviceId, approval.taskTitle) {
        extractWorkspaceAuthDetails(approval)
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
    val showToolName = approval.toolName.isNotBlank() && (!isWorkspaceAuth || approval.toolName != "workspace_auth")
    val title = approval.title.orEmpty().trim()
    val showTitle = title.isNotEmpty() && title != approval.toolName && title != kindLabel
    val summary = approval.summary.orEmpty().trim()
    val showSummary = summary.isNotEmpty() &&
        (wsDetails == null || (summary != wsDetails.taskSummary && summary != wsDetails.path))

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

    Surface(color = p.card, shape = PebbleDimens.cardShape, modifier = Modifier.fillMaxWidth()) {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                TagPill(text = kindLabel, bg = kindBg, fg = kindFg)
                if (showToolName) {
                    Text(
                        text = approval.toolName,
                        color = p.text,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.cardTitle,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                } else {
                    Spacer(modifier = Modifier.weight(1f))
                }
                if (!isWorkspaceAuth || displayWsDeviceName.isEmpty()) {
                    taskDeviceLabel(approval.deviceId, store.nodes)?.let { devLabel ->
                        TagPill(text = devLabel, bg = p.lilac, fg = p.lilacInk)
                    }
                }
                TagPill(
                    text = store.t("approvalWaitingBadge"),
                    bg = p.busy.copy(alpha = 0.16f),
                    fg = p.busyInk,
                )
            }

            cloneAttributionBadgeText(
                taskAlias = approval.taskAlias,
                taskTitle = approval.taskTitle,
                taskId = approval.taskId,
                translate = store::t,
            )?.let { badge ->
                CloneAttributionPill(text = badge)
            }

            if (showTitle) {
                Text(
                    text = title,
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.Medium,
                )
            }

            if (wsDetails != null && (displayWsDeviceName.isNotEmpty() || wsDetails.hasContent)) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .background(p.s1)
                        .border(0.5.dp, p.s2, PebbleDimens.rowShape)
                        .padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (displayWsDeviceName.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                text = store.t("approvalWorkspaceDeviceLabel"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                text = displayWsDeviceName,
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                    }
                    if (wsDetails.path.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                text = store.t("approvalWorkspacePathLabel"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                text = wsDetails.path,
                                color = p.text,
                                fontFamily = MonoFont,
                                fontSize = PebbleFont.secondary,
                            )
                        }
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

            if (showSummary) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .background(p.s1)
                        .border(0.5.dp, p.s2, PebbleDimens.rowShape)
                        .horizontalScroll(rememberScrollState())
                        .padding(10.dp),
                ) {
                    Text(text = summary, color = p.text, fontFamily = MonoFont, fontSize = PebbleFont.secondary)
                }
            }

            if (rawPretty.isNotEmpty()) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Row(
                        modifier = Modifier
                            .clip(PebbleDimens.rowShape)
                            .clickable { showRaw = !showRaw }
                            .padding(vertical = 2.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Icon(
                            painter = painterResource(if (showRaw) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                            contentDescription = null,
                            tint = p.text2,
                            modifier = Modifier.size(16.dp),
                        )
                        Text(store.t("approvalParams"), color = p.text2, fontSize = PebbleFont.secondary)
                    }
                    AnimatedVisibility(visible = showRaw) {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .background(p.s1)
                                .border(0.5.dp, p.s2, PebbleDimens.rowShape)
                                .horizontalScroll(rememberScrollState())
                                .padding(10.dp),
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

            OutlinedTextField(
                value = reason,
                onValueChange = { reason = it },
                enabled = !submitting,
                placeholder = { Text(store.t("approvalReasonPh"), fontSize = PebbleFont.secondary) },
                singleLine = true,
                textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body),
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )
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
                    modifier = Modifier.heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                ) {
                    Text(actions.rejectLabel, color = p.text, fontSize = PebbleFont.body)
                }
                if (actions.showAllowAlways) {
                    OutlinedButton(
                        onClick = { submit("allow_always", actions.allowAlwaysOpt?.id, null) },
                        enabled = !submitting,
                        modifier = Modifier.heightIn(min = 48.dp),
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                    ) {
                        Text(actions.allowAlwaysLabel, color = p.text, fontSize = PebbleFont.body)
                    }
                }
                Button(
                    onClick = { submit("allow_once", actions.allowOnceOpt?.id, null) },
                    enabled = !submitting,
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
