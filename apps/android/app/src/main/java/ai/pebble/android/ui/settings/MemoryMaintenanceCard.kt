package ai.pebble.android.ui.settings

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.LocalEmbedInstallState
import ai.pebble.android.data.LocalEmbedModelInfo
import ai.pebble.android.data.LocalEmbedStatus
import ai.pebble.android.data.MemoryEmbeddingConfig
import ai.pebble.android.data.MemoryMagpieStatus
import ai.pebble.android.data.MemorySemanticStatus
import ai.pebble.android.data.MemoryStatusResp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.pebbleFieldColors
import java.util.Locale
import kotlin.math.roundToInt

internal fun resolveEmbeddingMode(emb: MemoryEmbeddingConfig?): String {
    if (emb?.enabled != true) return "off"
    return if (emb.provider?.trim()?.lowercase() == "local") "local" else "custom"
}

internal fun formatLocalEmbedModelSpecs(model: LocalEmbedModelInfo): String {
    val sizePart = when {
        model.sizeBytes >= 1024L * 1024L * 1024L ->
            String.format(Locale.US, "~%.1f GB", model.sizeBytes / (1024.0 * 1024.0 * 1024.0))
        model.sizeBytes > 0L ->
            "~${(model.sizeBytes.toDouble() / (1024.0 * 1024.0)).roundToInt().coerceAtLeast(1)} MB"
        else -> ""
    }
    val dimsPart = if (model.dims > 0) "${model.dims}d" else ""
    val ctxPart = when {
        model.contextLen >= 1024 && model.contextLen % 1024 == 0 -> "${model.contextLen / 1024}K"
        model.contextLen >= 1000 && model.contextLen % 1000 == 0 -> "${model.contextLen / 1000}K"
        model.contextLen > 0 -> "${model.contextLen}"
        else -> ""
    }
    return listOf(sizePart, dimsPart, ctxPart).filter { it.isNotEmpty() }.joinToString(" · ")
}

internal fun formatLocalEmbedProgress(done: Long, total: Long): String {
    if (total <= 0L) return ""
    val safeDone = done.coerceAtLeast(0L)
    val pct = ((safeDone.toDouble() / total.toDouble()).coerceIn(0.0, 1.0) * 100.0).roundToInt()
    return when {
        total >= 1024L * 1024L -> {
            val mb = 1024.0 * 1024.0
            String.format(Locale.US, "%.1f / %.1f MB (%d%%)", safeDone / mb, total / mb, pct)
        }
        total >= 1024L ->
            String.format(Locale.US, "%d / %d KB (%d%%)", safeDone / 1024L, total / 1024L, pct)
        else -> "$safeDone / $total B ($pct%)"
    }
}

internal fun localEmbedStageKey(stage: String?): String = when (stage?.trim()?.lowercase()) {
    "runtime" -> "memLocalStageRuntime"
    "extracting" -> "memLocalStageExtracting"
    "model" -> "memLocalStageModel"
    "verifying" -> "memLocalStageVerifying"
    "indexing" -> "memLocalStageIndexing"
    else -> "memLocalStageWorking"
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun MemoryMaintenanceCard(
    store: PebbleStore,
    status: MemoryStatusResp?,
    magpie: MemoryMagpieStatus?,
    semantic: MemorySemanticStatus?,
    localStatus: LocalEmbedStatus?,
    coexistence: String,
    disableClaudeAutoMemory: Boolean,
    dreamEnabled: Boolean,
    dreamDailyAt: String,
    embeddingMode: String,
    embeddingIdleTimeoutSec: String,
    embeddingMirrorUrl: String,
    embeddingBaseUrl: String,
    embeddingModel: String,
    embeddingApiKey: String,
    hasSavedEmbeddingApiKey: Boolean,
    configDirty: Boolean,
    busy: String,
    onCoexistenceChange: (String) -> Unit,
    onDisableClaudeAutoChange: (Boolean) -> Unit,
    onDreamEnabledChange: (Boolean) -> Unit,
    onDreamDailyAtChange: (String) -> Unit,
    onOpenModelsSettings: () -> Unit,
    onEmbeddingModeChange: (String) -> Unit,
    onEmbeddingIdleTimeoutChange: (String) -> Unit,
    onEmbeddingMirrorUrlChange: (String) -> Unit,
    onEmbeddingBaseUrlChange: (String) -> Unit,
    onEmbeddingModelChange: (String) -> Unit,
    onEmbeddingApiKeyChange: (String) -> Unit,
    onInstallLocalModel: (String, Boolean) -> Unit,
    onUseLocalModel: (String, String) -> Unit,
    onCancelLocalInstall: () -> Unit,
    onUninstallLocalModel: (String) -> Unit,
    onStopLocalServer: () -> Unit,
    onSaveConfig: () -> Unit,
    onRunDream: () -> Unit,
    onReindex: () -> Unit,
    onImportMagpie: (String) -> Unit,
) {
    val p = LocalPalette.current
    val installActive = localStatus?.install?.active == true
    var embeddingOpen by remember { mutableStateOf(embeddingMode != "off" || installActive) }
    var advOpen by remember { mutableStateOf(false) }
    var importMenuOpen by remember { mutableStateOf(false) }
    var dreamsOpen by remember { mutableStateOf(false) }
    var showApiKey by remember { mutableStateOf(false) }
    var pendingUninstallModel by remember { mutableStateOf<LocalEmbedModelInfo?>(null) }

    LaunchedEffect(embeddingMode, installActive) {
        if (embeddingMode != "off" || installActive) {
            embeddingOpen = true
        }
    }

    pendingUninstallModel?.let { target ->
        val isSelected = semantic?.isBuiltinModelSelected(target.id) == true || target.active
        val remotePeers = semantic?.remotePeersForModel(target.id).orEmpty()
        val peerNames = remotePeers.joinToString(", ") { it.name.ifBlank { it.peerId } }
        val confirmMessage = when {
            isSelected && remotePeers.isNotEmpty() ->
                store.t("memEmbedRemoveLocalKeepPeer", mapOf("name" to target.name, "peers" to peerNames))
            isSelected ->
                store.t("memEmbedRemoveLocalTurnOff", mapOf("name" to target.name))
            else ->
                store.t("memEmbedRemoveLocalUnused", mapOf("name" to target.name))
        }
        AlertDialog(
            onDismissRequest = { pendingUninstallModel = null },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Text(
                    text = store.t("memLocalUninstallTitle", mapOf("name" to target.name)),
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Text(
                    text = confirmMessage,
                    fontSize = PebbleFont.body,
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        val id = target.id
                        pendingUninstallModel = null
                        onUninstallLocalModel(id)
                    },
                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                ) {
                    Text(
                        text = store.t("memEmbedRemoveLocal"),
                        fontSize = PebbleFont.body,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingUninstallModel = null }) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
                }
            },
        )
    }

    SectionHeader(store.t("memSettingsTitle"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                TagPill(
                    text = store.t("memBackendNative"),
                    bg = p.sage,
                    fg = p.sageInk,
                )
                val semOn = semantic?.isEffectiveReady == true
                val semWaiting = semantic?.isWaitingForProvider == true
                val semLabel = when {
                    semWaiting -> store.t("memSemanticWaiting")
                    !semOn -> store.t("memFtsOnly")
                    semantic.provider?.lowercase() == "local" && !semantic.routePeerName.isNullOrBlank() && semantic.routeIsLocal != true ->
                        store.t("memSemanticOnPeer", mapOf("peer" to semantic.routePeerName))
                    semantic.provider?.lowercase() == "local" && semantic.routeIsLocal == true ->
                        store.t("memSemanticOnLocal")
                    else -> store.t("memSemanticOn")
                }
                TagPill(
                    text = semLabel,
                    bg = when {
                        semOn -> p.sage
                        semWaiting -> p.busy.copy(alpha = 0.16f)
                        else -> p.s1
                    },
                    fg = when {
                        semOn -> p.sageInk
                        semWaiting -> p.busyInk
                        else -> p.text2
                    },
                )
            }
            if (status != null) {
                Text(
                    text = store.t(
                        "memStatsSummary",
                        mapOf("docs" to status.docCount, "chunks" to status.chunkCount),
                    ),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            CardDivider()

            Text(
                text = store.t("memDreamSection"),
                color = p.text,
                fontSize = PebbleFont.body,
                fontWeight = FontWeight.Medium,
            )
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = store.t("memDreamEnabled"),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    modifier = Modifier.weight(1f),
                )
                PebbleSwitch(checked = dreamEnabled, onCheckedChange = onDreamEnabledChange)
            }
            Text(store.t("memDreamDailyAt"), color = p.text2, fontSize = PebbleFont.caption)
            OutlinedTextField(
                value = dreamDailyAt,
                onValueChange = onDreamDailyAtChange,
                placeholder = { Text(store.t("memDreamDailyAtPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                singleLine = true,
                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )
            val effBgLabel = store.settings?.backgroundModel?.effectiveLabel.orEmpty().trim()
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PebbleDimens.rowShape)
                    .background(p.s1)
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("bgModelSection"), color = p.text2, fontSize = PebbleFont.caption)
                    Text(
                        text = effBgLabel.ifEmpty { store.t("bgModelNotConfigured") },
                        color = if (effBgLabel.isEmpty()) p.mute else p.text,
                        fontSize = PebbleFont.secondary,
                        fontFamily = if (effBgLabel.isEmpty()) null else MonoFont,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                OutlinedButton(onClick = onOpenModelsSettings) {
                    Text(store.t("bgModelOpenModelsSettings"), color = p.text, fontSize = PebbleFont.secondary)
                }
            }

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                OutlinedButton(
                    onClick = onRunDream,
                    enabled = busy.isEmpty(),
                ) {
                    if (busy == "mem:dream") {
                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                        Spacer(Modifier.width(6.dp))
                        Text(store.t("memDreamRunning"), color = p.text, fontSize = PebbleFont.secondary)
                    } else {
                        Text(store.t("memRunDream"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
                OutlinedButton(
                    onClick = onReindex,
                    enabled = busy.isEmpty(),
                ) {
                    if (busy == "mem:reindex") {
                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                        Spacer(Modifier.width(6.dp))
                        Text(store.t("memReindexing"), color = p.text, fontSize = PebbleFont.secondary)
                    } else {
                        Text(store.t("memReindex"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
            }

            val recentDreams = status?.recentDreams.orEmpty()
            if (recentDreams.isNotEmpty()) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .clickable { dreamsOpen = !dreamsOpen }
                        .padding(vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = "${store.t("memRecentDreams")} (${recentDreams.size})",
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.weight(1f),
                    )
                    Icon(
                        painter = painterResource(if (dreamsOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                        contentDescription = null,
                        tint = p.mute,
                    )
                }
                AnimatedVisibility(visible = dreamsOpen) {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        recentDreams.take(6).forEach { entry ->
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .background(p.s1)
                                    .padding(10.dp),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                val head = listOfNotNull(
                                    entry.date?.takeIf { it.isNotBlank() },
                                    entry.botId?.takeIf { it.isNotBlank() }?.let { "@$it" },
                                ).joinToString(" · ")
                                if (head.isNotEmpty()) {
                                    Text(head, color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                                }
                                if (!entry.summary.isNullOrBlank()) {
                                    Text(
                                        text = entry.summary,
                                        color = p.text,
                                        fontSize = PebbleFont.secondary,
                                        maxLines = 3,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            CardDivider()

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PebbleDimens.rowShape)
                    .clickable { embeddingOpen = !embeddingOpen }
                    .padding(vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("memEmbeddingSection"),
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Icon(
                    painter = painterResource(if (embeddingOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                    contentDescription = null,
                    tint = p.mute,
                )
            }
            AnimatedVisibility(visible = embeddingOpen) {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    val embedModes = listOf(
                        "off" to store.t("memEmbedModeOff"),
                        "local" to store.t("memEmbedModeLocal"),
                        "custom" to store.t("memEmbedModeCustom"),
                    )
                    SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                        embedModes.forEachIndexed { idx, (mode, label) ->
                            SegmentedButton(
                                selected = embeddingMode == mode,
                                onClick = { onEmbeddingModeChange(mode) },
                                shape = SegmentedButtonDefaults.itemShape(idx, embedModes.size),
                                label = {
                                    Text(
                                        text = label,
                                        fontSize = PebbleFont.secondary,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                },
                            )
                        }
                    }

                    when (embeddingMode) {
                        "local" -> {
                            LocalEmbeddingContent(
                                store = store,
                                semantic = semantic,
                                localStatus = localStatus,
                                idleTimeoutSec = embeddingIdleTimeoutSec,
                                mirrorUrl = embeddingMirrorUrl,
                                busy = busy,
                                onIdleTimeoutChange = onEmbeddingIdleTimeoutChange,
                                onMirrorUrlChange = onEmbeddingMirrorUrlChange,
                                onInstallModel = onInstallLocalModel,
                                onUseModel = onUseLocalModel,
                                onCancelInstall = onCancelLocalInstall,
                                onRequestUninstall = { pendingUninstallModel = it },
                                onStopServer = onStopLocalServer,
                            )
                        }
                        "custom" -> {
                            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                Text(store.t("memEmbeddingBaseUrl"), color = p.text2, fontSize = PebbleFont.caption)
                                OutlinedTextField(
                                    value = embeddingBaseUrl,
                                    onValueChange = onEmbeddingBaseUrlChange,
                                    placeholder = { Text(store.t("memEmbeddingBaseUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                    singleLine = true,
                                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                    shape = PebbleDimens.rowShape,
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.fillMaxWidth(),
                                )
                                Text(store.t("memEmbeddingModel"), color = p.text2, fontSize = PebbleFont.caption)
                                OutlinedTextField(
                                    value = embeddingModel,
                                    onValueChange = onEmbeddingModelChange,
                                    placeholder = { Text(store.t("memEmbeddingModelPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                    singleLine = true,
                                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                    shape = PebbleDimens.rowShape,
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.fillMaxWidth(),
                                )
                                Text(store.t("memEmbeddingApiKey"), color = p.text2, fontSize = PebbleFont.caption)
                                OutlinedTextField(
                                    value = embeddingApiKey,
                                    onValueChange = onEmbeddingApiKeyChange,
                                    placeholder = {
                                        Text(
                                            store.t(if (hasSavedEmbeddingApiKey) "memEmbeddingApiKeySetPh" else "memEmbeddingApiKeyPh"),
                                            fontSize = PebbleFont.secondary,
                                        )
                                    },
                                    singleLine = true,
                                    visualTransformation = if (showApiKey) VisualTransformation.None else PasswordVisualTransformation(),
                                    trailingIcon = {
                                        IconButton(onClick = { showApiKey = !showApiKey }) {
                                            Icon(
                                                painter = painterResource(if (showApiKey) PebbleIcons.VisibilityOff else PebbleIcons.Visibility),
                                                contentDescription = store.t(if (showApiKey) "hide" else "show"),
                                                tint = p.mute,
                                            )
                                        }
                                    },
                                    shape = PebbleDimens.rowShape,
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.fillMaxWidth(),
                                )
                            }
                        }
                        else -> {
                            Text(
                                text = store.t("memEmbedOffHint"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                }
            }

            CardDivider()

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PebbleDimens.rowShape)
                    .clickable { advOpen = !advOpen }
                    .padding(vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("memAdvSection"),
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Icon(
                    painter = painterResource(if (advOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                    contentDescription = null,
                    tint = p.mute,
                )
            }
            AnimatedVisibility(visible = advOpen) {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = store.t("memDisableClaudeAuto"),
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            modifier = Modifier.weight(1f),
                        )
                        PebbleSwitch(
                            checked = disableClaudeAutoMemory,
                            onCheckedChange = onDisableClaudeAutoChange,
                        )
                    }

                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = store.t("memDedupExternal"),
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                modifier = Modifier.weight(1f),
                            )
                            PebbleSwitch(
                                checked = coexistence == "auto",
                                onCheckedChange = { onCoexistenceChange(if (it) "auto" else "isolated") },
                            )
                        }
                        Text(
                            text = store.t("memDedupExternalHint"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }

                    val legacyCount = magpie?.legacyCount ?: 0
                    if (magpie?.hasLegacyItems == true || legacyCount > 0) {
                        CardDivider()
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Text(
                                    text = store.t("memLegacyImportLabel"),
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                )
                                if (legacyCount > 0) {
                                    Text(
                                        text = store.t("memLegacyImportCount", mapOf("n" to legacyCount)),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        fontFamily = MonoFont,
                                    )
                                }
                            }
                            Box {
                                val importing = busy.startsWith("mem:import:")
                                OutlinedButton(
                                    onClick = { importMenuOpen = true },
                                    enabled = busy.isEmpty(),
                                ) {
                                    if (importing) {
                                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                                        Spacer(Modifier.width(6.dp))
                                        Text(store.t("memImporting"), color = p.text, fontSize = PebbleFont.secondary)
                                    } else {
                                        Text(store.t("memImportBtn"), color = p.text, fontSize = PebbleFont.secondary)
                                    }
                                }
                                DropdownMenu(
                                    expanded = importMenuOpen,
                                    onDismissRequest = { importMenuOpen = false },
                                    containerColor = p.card,
                                ) {
                                    DropdownMenuItem(
                                        text = { Text(store.t("memImportBotsOnly"), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            importMenuOpen = false
                                            onImportMagpie("bots_only")
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(store.t("memImportAll"), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            importMenuOpen = false
                                            onImportMagpie("all")
                                        },
                                    )
                                }
                            }
                        }
                    }
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.End,
            ) {
                Button(
                    onClick = onSaveConfig,
                    enabled = configDirty && busy.isEmpty(),
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    if (busy == "mem:config") {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.onAccent)
                    } else {
                        Text(store.t("save"), fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun LocalEmbeddingContent(
    store: PebbleStore,
    semantic: MemorySemanticStatus?,
    localStatus: LocalEmbedStatus?,
    idleTimeoutSec: String,
    mirrorUrl: String,
    busy: String,
    onIdleTimeoutChange: (String) -> Unit,
    onMirrorUrlChange: (String) -> Unit,
    onInstallModel: (String, Boolean) -> Unit,
    onUseModel: (String, String) -> Unit,
    onCancelInstall: () -> Unit,
    onRequestUninstall: (LocalEmbedModelInfo) -> Unit,
    onStopServer: () -> Unit,
) {
    val p = LocalPalette.current

    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Text(
            text = store.t("memLocalHint"),
            color = p.mute,
            fontSize = PebbleFont.caption,
        )

        if (localStatus == null) {
            Text(
                text = store.t("loading"),
                color = p.mute,
                fontSize = PebbleFont.secondary,
            )
        } else {
            val install = localStatus.install
            val anyInstallActive = install?.active == true
            localStatus.models.forEach { model ->
                LocalEmbedModelCard(
                    store = store,
                    semantic = semantic,
                    model = model,
                    supported = localStatus.supported,
                    runtimeInstalled = localStatus.runtimeInstalled,
                    install = install,
                    anyInstallActive = anyInstallActive,
                    busy = busy,
                    onInstall = { activate -> onInstallModel(model.id, activate) },
                    onUse = { onUseModel(model.id, model.name) },
                    onCancel = onCancelInstall,
                    onRequestUninstall = { onRequestUninstall(model) },
                )
            }

            val installError = install?.error?.trim().orEmpty()
            if (installError.isNotEmpty()) {
                Text(
                    text = installError,
                    color = p.danger,
                    fontSize = PebbleFont.secondary,
                )
            }

            CardDivider()

            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = store.t("memEmbedDeviceSection"),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                )
                Text(
                    text = store.t("memEmbedDeviceHint"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                TagPill(
                    text = store.t(if (localStatus.runtimeInstalled) "memLocalRuntimeReady" else "memLocalRuntimeMissing"),
                    bg = if (localStatus.runtimeInstalled) p.sage else p.s1,
                    fg = if (localStatus.runtimeInstalled) p.sageInk else p.text2,
                    modifier = Modifier.align(Alignment.CenterVertically),
                )
                TagPill(
                    text = store.t(if (localStatus.running) "memLocalRunning" else "memLocalIdle"),
                    bg = if (localStatus.running) p.sage else p.s1,
                    fg = if (localStatus.running) p.sageInk else p.text2,
                    modifier = Modifier.align(Alignment.CenterVertically),
                )
                if (localStatus.running) {
                    OutlinedButton(
                        onClick = onStopServer,
                        enabled = busy.isEmpty(),
                        modifier = Modifier.align(Alignment.CenterVertically),
                    ) {
                        LoadingContent(loading = busy == "mem:local:stop", color = p.accent) {
                            Text(store.t("memLocalUnload"), color = p.text, fontSize = PebbleFont.secondary)
                        }
                    }
                }
            }

            if (!localStatus.supported) {
                Surface(
                    modifier = Modifier.fillMaxWidth(),
                    color = p.pink,
                    shape = PebbleDimens.rowShape,
                ) {
                    Text(
                        text = store.t("memLocalUnsupported"),
                        color = p.pinkInk,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.padding(10.dp),
                    )
                }
            }
        }

        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(store.t("memLocalIdleTimeout"), color = p.text2, fontSize = PebbleFont.caption)
            OutlinedTextField(
                value = idleTimeoutSec,
                onValueChange = { next ->
                    if (next.all { it.isDigit() } && next.length <= 4) {
                        onIdleTimeoutChange(next)
                    }
                },
                placeholder = { Text("300", fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )
            Text(store.t("memLocalIdleHint"), color = p.mute, fontSize = PebbleFont.caption)
        }

        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(store.t("memLocalMirrorUrl"), color = p.text2, fontSize = PebbleFont.caption)
            OutlinedTextField(
                value = mirrorUrl,
                onValueChange = onMirrorUrlChange,
                placeholder = { Text(store.t("memLocalMirrorUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                singleLine = true,
                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun LocalEmbedModelCard(
    store: PebbleStore,
    semantic: MemorySemanticStatus?,
    model: LocalEmbedModelInfo,
    supported: Boolean,
    runtimeInstalled: Boolean,
    install: LocalEmbedInstallState?,
    anyInstallActive: Boolean,
    busy: String,
    onInstall: (Boolean) -> Unit,
    onUse: () -> Unit,
    onCancel: () -> Unit,
    onRequestUninstall: () -> Unit,
) {
    val p = LocalPalette.current
    val activeInstall = install?.takeIf { it.active && it.modelId == model.id }
    val specs = formatLocalEmbedModelSpecs(model)
    val canAct = busy.isEmpty() && !anyInstallActive
    val isLocalReady = model.installed && runtimeInstalled
    val remotePeers = semantic?.remotePeersForModel(model.id).orEmpty()
    val hasAnyProvider = isLocalReady || remotePeers.isNotEmpty()
    val isSelected = semantic?.isBuiltinModelSelected(model.id) == true || model.active
    val semanticReady = semantic?.isEffectiveReady == true
    val routePeer = semantic?.routePeerName?.takeIf { it.isNotBlank() }
        ?: remotePeers.firstOrNull()?.let { it.name.ifBlank { it.peerId } }.orEmpty()
    val installedLabels = semantic?.installedDeviceLabels(
        modelId = model.id,
        localReady = isLocalReady,
        thisDeviceLabel = store.t("memEmbedThisDevice"),
    ) ?: if (isLocalReady) listOf(store.t("memEmbedThisDevice")) else emptyList()

    Surface(
        modifier = Modifier.fillMaxWidth(),
        color = p.s1,
        shape = PebbleDimens.rowShape,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = model.name,
                color = p.text,
                fontSize = PebbleFont.body,
                fontWeight = FontWeight.SemiBold,
            )

            if (model.recommended || isSelected || installedLabels.isNotEmpty()) {
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (model.recommended) {
                        TagPill(
                            text = store.t("memLocalRecommended"),
                            bg = p.s2,
                            fg = p.text,
                        )
                    }
                    if (isSelected) {
                        if (semanticReady) {
                            val activeLabel = if (semantic.routeIsLocal != true && routePeer.isNotEmpty()) {
                                store.t("memEmbedActivePeer", mapOf("peer" to routePeer))
                            } else {
                                store.t("memEmbedActiveLocal")
                            }
                            TagPill(
                                text = activeLabel,
                                bg = p.sage,
                                fg = p.sageInk,
                            )
                        } else {
                            TagPill(
                                text = store.t("memEmbedActiveWaiting"),
                                bg = p.busy.copy(alpha = 0.16f),
                                fg = p.busyInk,
                            )
                        }
                    }
                    if (installedLabels.isNotEmpty()) {
                        TagPill(
                            text = store.t("memEmbedInstalledOn", mapOf("devices" to installedLabels.joinToString(", "))),
                            bg = p.card,
                            fg = p.text2,
                        )
                    }
                }
            }

            if (specs.isNotEmpty()) {
                Text(
                    text = specs,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontFamily = MonoFont,
                )
            }

            if (activeInstall != null) {
                val stageLabel = store.t(localEmbedStageKey(activeInstall.stage))
                val progressText = formatLocalEmbedProgress(activeInstall.bytesDone, activeInstall.bytesTotal)
                val determinate = activeInstall.bytesTotal > 0L && (activeInstall.stage == "runtime" || activeInstall.stage == "model")

                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    Text(
                        text = stageLabel,
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                    if (progressText.isNotEmpty()) {
                        Text(
                            text = progressText,
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            fontFamily = MonoFont,
                            modifier = Modifier.align(Alignment.CenterVertically),
                        )
                    }
                }

                if (determinate) {
                    val fraction = (activeInstall.bytesDone.toFloat() / activeInstall.bytesTotal.toFloat()).coerceIn(0f, 1f)
                    LinearProgressIndicator(
                        progress = { fraction },
                        modifier = Modifier.fillMaxWidth(),
                        color = p.accent,
                        trackColor = p.s2,
                    )
                } else {
                    LinearProgressIndicator(
                        modifier = Modifier.fillMaxWidth(),
                        color = p.accent,
                        trackColor = p.s2,
                    )
                }

                OutlinedButton(
                    onClick = onCancel,
                    enabled = busy.isEmpty(),
                ) {
                    LoadingContent(loading = busy == "mem:local:cancel", color = p.accent) {
                        Text(store.t("cancel"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
            } else {
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (!isSelected && hasAnyProvider) {
                        Button(
                            onClick = onUse,
                            enabled = canAct,
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        ) {
                            LoadingContent(loading = busy == "mem:local:use:${model.id}", color = p.onAccent) {
                                Text(store.t("memEmbedEnableBtn"), fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                    if (!hasAnyProvider) {
                        Button(
                            onClick = { onInstall(true) },
                            enabled = canAct && (supported || runtimeInstalled),
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        ) {
                            LoadingContent(loading = busy == "mem:local:install:${model.id}", color = p.onAccent) {
                                Text(
                                    store.t(if (isSelected) "memEmbedDownloadLocal" else "memLocalInstallEnable"),
                                    fontSize = PebbleFont.secondary,
                                )
                            }
                        }
                    } else if (!isLocalReady) {
                        OutlinedButton(
                            onClick = { onInstall(false) },
                            enabled = canAct && (supported || runtimeInstalled),
                        ) {
                            LoadingContent(loading = busy == "mem:local:install:${model.id}", color = p.accent) {
                                Text(store.t("memEmbedDownloadLocal"), color = p.text, fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                    if (model.installed) {
                        TextButton(
                            onClick = onRequestUninstall,
                            enabled = canAct,
                            colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                        ) {
                            LoadingContent(loading = busy == "mem:local:uninstall:${model.id}", color = p.danger) {
                                Text(store.t("memEmbedRemoveLocal"), fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                }
            }
        }
    }
}
