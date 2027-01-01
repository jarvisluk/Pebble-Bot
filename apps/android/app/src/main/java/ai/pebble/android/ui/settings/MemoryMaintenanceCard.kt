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
import androidx.compose.foundation.layout.heightIn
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
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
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
import ai.pebble.android.data.HostSettingsPatch
import ai.pebble.android.data.LocalASRInstallState
import ai.pebble.android.data.LocalASRModelInfo
import ai.pebble.android.data.LocalASRStatus
import ai.pebble.android.data.LocalEmbedInstallState
import ai.pebble.android.data.LocalEmbedModelInfo
import ai.pebble.android.data.LocalEmbedStatus
import ai.pebble.android.data.MemoryEmbeddingConfig
import ai.pebble.android.data.MemoryMagpieStatus
import ai.pebble.android.data.MemorySemanticStatus
import ai.pebble.android.data.MemoryStatusResp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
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
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.roundToInt

internal fun resolveEmbeddingMode(emb: MemoryEmbeddingConfig?): String {
    if (emb?.enabled != true) return "off"
    return if (emb.provider?.trim()?.lowercase() == "local") "local" else "custom"
}

internal fun formatLocalEmbedModelSpecs(model: LocalEmbedModelInfo): String {
    val sizePart = when {
        model.sizeBytes >= 1024L * 1024L * 1024L -> "~${ai.pebble.android.data.formatTenths(model.sizeBytes / (1024.0 * 1024.0 * 1024.0), suffix = " GB")}"
        model.sizeBytes > 0L -> "~${(model.sizeBytes.toDouble() / (1024.0 * 1024.0)).roundToInt().coerceAtLeast(1)} MB"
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
            "${ai.pebble.android.data.formatTenths(safeDone / mb)} / ${ai.pebble.android.data.formatTenths(total / mb)} MB ($pct%)"
        }
        total >= 1024L -> "${safeDone / 1024L} / ${total / 1024L} KB ($pct%)"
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
    coexistence: String,
    disableClaudeAutoMemory: Boolean,
    dreamEnabled: Boolean,
    dreamDailyAt: String,
    embeddingMode: String,
    embeddingPreferredHost: String = "",
    embeddingBaseUrl: String,
    embeddingModel: String,
    embeddingApiKey: String,
    hasSavedEmbeddingApiKey: Boolean,
    apiKeySynced: Boolean = false,
    configDirty: Boolean,
    busy: String,
    onCoexistenceChange: (String) -> Unit,
    onDisableClaudeAutoChange: (Boolean) -> Unit,
    onDreamEnabledChange: (Boolean) -> Unit,
    onDreamDailyAtChange: (String) -> Unit,
    onOpenModelsSettings: () -> Unit,
    onOpenDevicesSettings: () -> Unit,
    onEmbeddingModeChange: (String) -> Unit,
    onEmbeddingPreferredHostChange: (String) -> Unit = {},
    onEmbeddingBaseUrlChange: (String) -> Unit,
    onEmbeddingModelChange: (String) -> Unit,
    onEmbeddingApiKeyChange: (String) -> Unit,
    onSaveConfig: () -> Unit,
    onRunDream: () -> Unit,
    onReindex: () -> Unit,
    onImportMagpie: (String) -> Unit,
) {
    val p = LocalPalette.current
    var embeddingOpen by remember { mutableStateOf(embeddingMode != "off") }
    var advOpen by remember { mutableStateOf(false) }
    var importMenuOpen by remember { mutableStateOf(false) }
    var dreamsOpen by remember { mutableStateOf(false) }
    var showApiKey by remember { mutableStateOf(false) }
    LaunchedEffect(embeddingMode) {
        if (embeddingMode != "off") {
            embeddingOpen = true
        }
    }

    SectionHeader(store.t("memSettingsTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                TagPill(text = store.t("memBackendNative"), bg = p.sage, fg = p.sageInk)
                val semOn = semantic?.isEffectiveReady == true
                val semWaiting = semantic?.isWaitingForProvider == true
                val semLabel = when {
                    semWaiting -> store.t("memSemanticWaiting")
                    !semOn -> store.t("memFtsOnly")
                    semantic.provider?.lowercase() == "local" -> {
                        val routeName = semantic.routePeerName?.takeIf { it.isNotBlank() } ?: store.effectiveSelfDeviceName
                        if (routeName.isNotBlank()) store.t("memSemanticOnPeer", mapOf("peer" to routeName)) else store.t("memSemanticOn")
                    }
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
                    text = store.t("memStatsSummary", mapOf("docs" to status.docCount, "chunks" to status.chunkCount)),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )
            }
            CardDivider()
            Text(text = store.t("memDreamSection"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(text = store.t("memDreamEnabled"), color = p.text, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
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
                OutlinedButton(onClick = onRunDream, enabled = busy.isEmpty()) {
                    if (busy == "mem:dream") {
                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                        Spacer(Modifier.width(6.dp))
                        Text(store.t("memDreamRunning"), color = p.text, fontSize = PebbleFont.secondary)
                    } else {
                        Text(store.t("memRunDream"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
                OutlinedButton(onClick = onReindex, enabled = busy.isEmpty()) {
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
                        .heightIn(min = 48.dp)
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
                    .heightIn(min = 48.dp)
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
                    ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                        options = embedModes,
                        selected = embeddingMode,
                        onSelect = onEmbeddingModeChange,
                    )
                    when (embeddingMode) {
                        "local" -> {
                            val recId = semantic?.recommendedHostId?.trim().orEmpty().ifBlank {
                                store.clusterStatus?.recommendedModelHostId?.trim().orEmpty()
                            }
                            val meshPeers = semantic?.meshPeers.orEmpty()
                            val recName = meshPeers.firstOrNull { it.peerId == recId }?.name
                                ?: store.clusterStatus?.peers?.firstOrNull { it.id == recId }?.name
                                ?: ""
                            val autoLabel = if (recName.isNotBlank()) {
                                store.t("modelHostAutoWithRec", mapOf("name" to recName))
                            } else {
                                store.t("modelHostAutoHighCompute")
                            }
                            val hostOptions = remember(meshPeers, store.clusterStatus?.peers, recId, autoLabel) {
                                val opts = mutableListOf("" to autoLabel)
                                val seen = HashSet<String>()
                                for (peer in meshPeers) {
                                    if (seen.add(peer.peerId)) {
                                        var lbl = peer.name.ifBlank { peer.peerId }
                                        if (peer.peerId == recId) lbl += " · ${store.t("modelHostRecommendedBadge")}"
                                        opts.add(peer.peerId to lbl)
                                    }
                                }
                                for (peer in store.clusterStatus?.peers.orEmpty()) {
                                    if (peer.scheduleMode != "client_only" && seen.add(peer.id)) {
                                        var lbl = peer.name.ifBlank { peer.id }
                                        if (peer.id == recId) lbl += " · ${store.t("modelHostRecommendedBadge")}"
                                        opts.add(peer.id to lbl)
                                    }
                                }
                                opts
                            }
                            var embedHostMenuOpen by remember { mutableStateOf(false) }
                            val curHostLabel = hostOptions.firstOrNull { it.first == embeddingPreferredHost }?.second ?: autoLabel
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .background(p.s1)
                                    .padding(12.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Box(modifier = Modifier.fillMaxWidth()) {
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .heightIn(min = 48.dp)
                                            .clip(PebbleDimens.rowShape)
                                            .clickable { embedHostMenuOpen = true }
                                            .padding(vertical = 4.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        Text(store.t("modelHostRunLocationLabel"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                                        Text(curHostLabel, color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                                    }
                                    DropdownMenu(expanded = embedHostMenuOpen, onDismissRequest = { embedHostMenuOpen = false }, containerColor = p.card) {
                                        hostOptions.forEach { (id, lbl) ->
                                            DropdownMenuItem(
                                                text = { Text(lbl, color = if (id == embeddingPreferredHost) p.accent else p.text, fontSize = PebbleFont.body) },
                                                onClick = {
                                                    embedHostMenuOpen = false
                                                    onEmbeddingPreferredHostChange(id)
                                                },
                                            )
                                        }
                                    }
                                }
                                Text(
                                    text = store.t("memSharedVectorsReusedHint"),
                                    color = p.sageInk,
                                    fontSize = PebbleFont.caption,
                                )
                                Text(
                                    text = store.t("memLocalEmbedMovedTitle"),
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.SemiBold,
                                )
                                Text(
                                    text = store.t("memLocalEmbedMovedDesc"),
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                )
                                OutlinedButton(
                                    onClick = onOpenDevicesSettings,
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text(store.t("memOpenDevicesBtn"), color = p.text, fontSize = PebbleFont.secondary)
                                }
                            }
                        }
                        "custom" -> {
                            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                val ownerHostName = semantic?.ownerHostName?.trim().orEmpty()
                                if (ownerHostName.isNotEmpty()) {
                                    Text(
                                        text = store.t("loopbackMeshOwnerHint", mapOf("host" to ownerHostName)),
                                        color = p.sageInk,
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                                Text(store.t("memSharedVectorsReusedHint"), color = p.mute, fontSize = PebbleFont.caption)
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
                                if (apiKeySynced) {
                                    Text(store.t("apiKeyVaultSyncedHint"), color = p.sageInk, fontSize = PebbleFont.caption)
                                }
                            }
                        }
                        else -> {
                            Text(text = store.t("memEmbedOffHint"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                    }
                }
            }
            CardDivider()
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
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
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(text = store.t("memDisableClaudeAuto"), color = p.text, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                        PebbleSwitch(checked = disableClaudeAutoMemory, onCheckedChange = onDisableClaudeAutoChange)
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Text(text = store.t("memDedupExternal"), color = p.text, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                            PebbleSwitch(checked = coexistence == "auto", onCheckedChange = { onCoexistenceChange(if (it) "auto" else "isolated") })
                        }
                        Text(text = store.t("memDedupExternalHint"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                    val legacyCount = magpie?.legacyCount ?: 0
                    if (magpie?.hasLegacyItems == true || legacyCount > 0) {
                        CardDivider()
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(text = store.t("memLegacyImportLabel"), color = p.text2, fontSize = PebbleFont.secondary)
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
                                OutlinedButton(onClick = { importMenuOpen = true }, enabled = busy.isEmpty()) {
                                    if (importing) {
                                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                                        Spacer(Modifier.width(6.dp))
                                        Text(store.t("memImporting"), color = p.text, fontSize = PebbleFont.secondary)
                                    } else {
                                        Text(store.t("memImportBtn"), color = p.text, fontSize = PebbleFont.secondary)
                                    }
                                }
                                DropdownMenu(expanded = importMenuOpen, onDismissRequest = { importMenuOpen = false }, containerColor = p.card) {
                                    DropdownMenuItem(
                                        text = { Text(store.t("memImportBotsOnly"), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = { importMenuOpen = false; onImportMagpie("bots_only") },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(store.t("memImportAll"), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = { importMenuOpen = false; onImportMagpie("all") },
                                    )
                                }
                            }
                        }
                    }
                }
            }
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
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
internal fun HostLocalEmbeddingSection(
    store: PebbleStore,
    peerId: String?,
    initialIdleTimeoutSec: Int = 300,
    initialMirrorUrl: String = "",
    readOnly: Boolean = false,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var localStatus by remember(peerId) { mutableStateOf<LocalEmbedStatus?>(null) }
    var idleTimeoutSec by remember(peerId, initialIdleTimeoutSec) { mutableStateOf(initialIdleTimeoutSec.toString()) }
    var mirrorUrl by remember(peerId, initialMirrorUrl) { mutableStateOf(initialMirrorUrl) }
    var busy by remember(peerId) { mutableStateOf("") }
    var pendingUninstallModel by remember(peerId) { mutableStateOf<LocalEmbedModelInfo?>(null) }

    suspend fun reload() {
        if (!store.isConnected) return
        runCatching { store.fetchLocalEmbedStatus(peerId) }
            .onSuccess {
                localStatus = it
                if (it.idleTimeoutSec > 0 && idleTimeoutSec == "300" && initialIdleTimeoutSec == 300) {
                    idleTimeoutSec = it.idleTimeoutSec.toString()
                }
            }
    }

    LaunchedEffect(peerId, store.isConnected) {
        reload()
    }
    LaunchedEffect(peerId, store.isConnected, localStatus?.install?.active) {
        if (!store.isConnected || readOnly || localStatus?.install?.active != true) return@LaunchedEffect
        while (true) {
            delay(1200)
            reload()
            if (localStatus?.install?.active != true) break
        }
    }

    fun runOp(key: String, failKey: String, op: suspend () -> String?) {
        onError("")
        onSaved("")
        busy = key
        scope.launch {
            try {
                op()?.let(onSaved)
            } catch (e: Throwable) {
                onError(errText(e, store.t(failKey)))
            } finally {
                busy = ""
            }
        }
    }

    pendingUninstallModel?.let { target ->
        AlertDialog(
            onDismissRequest = { pendingUninstallModel = null },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = { Text(text = store.t("memLocalUninstallTitle", mapOf("name" to target.name)), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
            text = { Text(text = store.t("memEmbedRemoveLocalUnused", mapOf("name" to target.name)), fontSize = PebbleFont.body) },
            confirmButton = {
                TextButton(
                    onClick = {
                        val id = target.id
                        pendingUninstallModel = null
                        runOp("mem:local:uninstall:$id", "delFailed") {
                            localStatus = store.uninstallLocalEmbed(modelId = id, removeRuntime = false, peerId = peerId)
                            store.t("memLocalUninstalled")
                        }
                    },
                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                ) {
                    Text(text = store.t("memEmbedRemoveLocal"), fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingUninstallModel = null }) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
                }
            },
        )
    }

    val resolvedHostId = peerId?.trim().orEmpty().ifBlank { store.effectiveSelfHostId }
    val isPrimaryEmbedHost = resolvedHostId.isNotEmpty() &&
        store.settings?.memory?.embedding?.preferredHost?.trim() == resolvedHostId

    SectionHeader(store.t("memEmbedDeviceSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(text = store.t("memLocalHint"), color = p.mute, fontSize = PebbleFont.caption)
            if (resolvedHostId.isNotEmpty()) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (isPrimaryEmbedHost) {
                        TagPill(text = store.t("memEmbedPrimaryHostBadge"), bg = p.sage, fg = p.sageInk)
                    } else {
                        OutlinedButton(
                            enabled = !readOnly && busy.isEmpty(),
                            onClick = {
                                runOp("mem:local:primary", "saveFailed") {
                                    val lm = store.settings?.memory?.embedding?.localModel?.trim().orEmpty().ifBlank { "embeddinggemma-300m" }
                                    store.saveMemoryConfig(
                                        mapOf(
                                            "embedding" to mapOf(
                                                "enabled" to true,
                                                "provider" to "local",
                                                "localModel" to lm,
                                                "preferredHost" to resolvedHostId,
                                            ),
                                        ),
                                    )
                                    store.t("modelHostPrimarySaved")
                                }
                            },
                        ) {
                            LoadingContent(loading = busy == "mem:local:primary", color = p.accent) {
                                Text(store.t("memEmbedSetPrimaryHostBtn"), color = p.text, fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                }
            }
            val statusSnap = localStatus
            if (statusSnap == null) {
                Text(text = store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
            } else {
                val install = statusSnap.install
                val anyInstallActive = install?.active == true
                statusSnap.models.forEach { model ->
                    LocalEmbedModelCard(
                        store = store,
                        semantic = null,
                        model = model,
                        supported = statusSnap.supported,
                        runtimeInstalled = statusSnap.runtimeInstalled,
                        install = install,
                        anyInstallActive = anyInstallActive,
                        busy = if (readOnly) "readonly" else busy,
                        onInstall = { activate ->
                            runOp("mem:local:install:${model.id}", "opFailed") {
                                localStatus = store.installLocalEmbed(modelId = model.id, mirrorUrl = mirrorUrl.trim(), activate = activate, peerId = peerId)
                                store.t("memLocalInstallStarted")
                            }
                        },
                        onUse = {
                            runOp("mem:local:use:${model.id}", "saveFailed") {
                                store.saveMemoryConfig(mapOf("embedding" to mapOf("enabled" to true, "provider" to "local", "localModel" to model.id)))
                                reload()
                                store.t("memEmbedEnabledToast", mapOf("name" to model.name.ifBlank { model.id }))
                            }
                        },
                        onCancel = {
                            runOp("mem:local:cancel", "opFailed") {
                                val res = store.cancelLocalEmbedInstall(peerId = peerId)
                                res.status?.let { localStatus = it }
                                store.t("memLocalCancelled")
                            }
                        },
                        onRequestUninstall = { pendingUninstallModel = model },
                    )
                }
                val installError = install?.error?.trim().orEmpty()
                if (installError.isNotEmpty()) {
                    Text(text = installError, color = p.danger, fontSize = PebbleFont.secondary)
                }
                CardDivider()
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    TagPill(
                        text = store.t(if (statusSnap.runtimeInstalled) "memLocalRuntimeReady" else "memLocalRuntimeMissing"),
                        bg = if (statusSnap.runtimeInstalled) p.sage else p.s1,
                        fg = if (statusSnap.runtimeInstalled) p.sageInk else p.text2,
                        modifier = Modifier.align(Alignment.CenterVertically),
                    )
                    TagPill(
                        text = store.t(if (statusSnap.running) "memLocalRunning" else "memLocalIdle"),
                        bg = if (statusSnap.running) p.sage else p.s1,
                        fg = if (statusSnap.running) p.sageInk else p.text2,
                        modifier = Modifier.align(Alignment.CenterVertically),
                    )
                    if (statusSnap.running) {
                        OutlinedButton(
                            onClick = {
                                runOp("mem:local:stop", "opFailed") {
                                    val res = store.stopLocalEmbedServer(peerId = peerId)
                                    res.status?.let { localStatus = it }
                                    store.t("memLocalUnloaded")
                                }
                            },
                            enabled = !readOnly && busy.isEmpty(),
                            modifier = Modifier.align(Alignment.CenterVertically),
                        ) {
                            LoadingContent(loading = busy == "mem:local:stop", color = p.accent) {
                                Text(store.t("memLocalUnload"), color = p.text, fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                }
                if (!statusSnap.supported) {
                    Surface(modifier = Modifier.fillMaxWidth(), color = p.pink, shape = PebbleDimens.rowShape) {
                        Text(
                            text = store.t("memLocalUnsupported"),
                            color = p.pinkInk,
                            fontSize = PebbleFont.secondary,
                            modifier = Modifier.padding(10.dp),
                        )
                    }
                }
            }
            CardDivider()
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(store.t("memLocalIdleTimeout"), color = p.text2, fontSize = PebbleFont.caption)
                OutlinedTextField(
                    value = idleTimeoutSec,
                    onValueChange = { next -> if (next.all { it.isDigit() } && next.length <= 4) idleTimeoutSec = next },
                    enabled = !readOnly,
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
                    onValueChange = { mirrorUrl = it },
                    enabled = !readOnly,
                    placeholder = { Text(store.t("memLocalMirrorUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                Button(
                    enabled = !readOnly && busy.isEmpty(),
                    onClick = {
                        val idleVal = idleTimeoutSec.trim().ifEmpty { "0" }.toIntOrNull()
                        if (idleVal == null || idleVal !in 0..3600) {
                            onError(store.t("memLocalIdleInvalid"))
                            return@Button
                        }
                        runOp("mem:local:hostcfg", "saveFailed") {
                            store.patchHostSettings(
                                peerId = peerId,
                                patch = HostSettingsPatch(idleTimeoutSec = idleVal, mirrorUrl = mirrorUrl.trim()),
                            )
                            store.t("nodeSettingsSaved")
                        }
                    },
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    LoadingContent(loading = busy == "mem:local:hostcfg", color = p.onAccent) {
                        Text(store.t("save"), fontSize = PebbleFont.secondary)
                    }
                }
            }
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
        ?: if (semantic?.routeIsLocal == true) store.effectiveSelfDeviceName else remotePeers.firstOrNull()?.let { it.name.ifBlank { it.peerId } }.orEmpty()
    val selfLabel = store.effectiveSelfDeviceName
    val installedLabels = semantic?.installedDeviceLabels(modelId = model.id, localReady = isLocalReady, thisDeviceLabel = selfLabel)
        ?: if (isLocalReady && selfLabel.isNotBlank()) listOf(selfLabel) else emptyList()

    Surface(modifier = Modifier.fillMaxWidth(), color = p.s1, shape = PebbleDimens.rowShape) {
        Column(modifier = Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(text = model.name, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
            if (model.recommended || isSelected || installedLabels.isNotEmpty()) {
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (model.recommended) {
                        TagPill(text = store.t("memLocalRecommended"), bg = p.s2, fg = p.text)
                    }
                    if (isSelected) {
                        if (semanticReady) {
                            val activePeerName = routePeer.ifBlank { selfLabel }
                            val activeLabel = if (activePeerName.isNotEmpty()) {
                                store.t("memEmbedActivePeer", mapOf("peer" to activePeerName))
                            } else {
                                store.t("memLocalActive")
                            }
                            TagPill(text = activeLabel, bg = p.sage, fg = p.sageInk)
                        } else {
                            TagPill(text = store.t("memEmbedActiveWaiting"), bg = p.busy.copy(alpha = 0.16f), fg = p.busyInk)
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
                Text(text = specs, color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont)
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
                    Text(text = stageLabel, color = p.text2, fontSize = PebbleFont.secondary)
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
                    LinearProgressIndicator(progress = { fraction }, modifier = Modifier.fillMaxWidth(), color = p.accent, trackColor = p.s2)
                } else {
                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth(), color = p.accent, trackColor = p.s2)
                }
                OutlinedButton(onClick = onCancel, enabled = busy.isEmpty()) {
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
                                Text(store.t(if (isSelected) "memEmbedDownloadLocal" else "memLocalInstallEnable"), fontSize = PebbleFont.secondary)
                            }
                        }
                    } else if (!isLocalReady) {
                        OutlinedButton(onClick = { onInstall(false) }, enabled = canAct && (supported || runtimeInstalled)) {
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

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HostLocalASRSection(
    store: PebbleStore,
    peerId: String?,
    initialIdleTimeoutSec: Int = 300,
    initialMirrorUrl: String = "",
    initialLocalAsr: ai.pebble.android.data.HostLocalASRSettings? = null,
    readOnly: Boolean = false,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var localStatus by remember(peerId) { mutableStateOf<LocalASRStatus?>(null) }
    var idleTimeoutSec by remember(peerId, initialIdleTimeoutSec) { mutableStateOf(initialIdleTimeoutSec.toString()) }
    var mirrorUrl by remember(peerId, initialMirrorUrl) { mutableStateOf(initialMirrorUrl) }
    var customEnabled by remember(peerId, initialLocalAsr) { mutableStateOf(initialLocalAsr?.enabled == true) }
    var customBaseUrl by remember(peerId, initialLocalAsr) { mutableStateOf(initialLocalAsr?.baseUrl.orEmpty()) }
    var customModel by remember(peerId, initialLocalAsr) { mutableStateOf(initialLocalAsr?.model.orEmpty()) }
    var customApiKey by remember(peerId, initialLocalAsr) { mutableStateOf("") }
    var clearCustomApiKey by remember(peerId, initialLocalAsr) { mutableStateOf(false) }
    var customTestOk by remember(peerId, initialLocalAsr) { mutableStateOf<Boolean?>(null) }
    var customTestMessage by remember(peerId, initialLocalAsr) { mutableStateOf("") }
    var busy by remember(peerId) { mutableStateOf("") }
    var pendingUninstallModel by remember(peerId) { mutableStateOf<LocalASRModelInfo?>(null) }

    suspend fun reload() {
        if (!store.isConnected) return
        runCatching { store.fetchLocalASRStatus(peerId) }
            .onSuccess {
                localStatus = it
                if (it.idleTimeoutSec > 0 && idleTimeoutSec == "300" && initialIdleTimeoutSec == 300) {
                    idleTimeoutSec = it.idleTimeoutSec.toString()
                }
            }
    }

    LaunchedEffect(peerId, store.isConnected) {
        reload()
    }
    LaunchedEffect(peerId, store.isConnected, localStatus?.install?.active) {
        if (!store.isConnected || readOnly || localStatus?.install?.active != true) return@LaunchedEffect
        while (true) {
            delay(1200)
            reload()
            if (localStatus?.install?.active != true) break
        }
    }

    fun runOp(key: String, failKey: String, op: suspend () -> String?) {
        onError("")
        onSaved("")
        busy = key
        scope.launch {
            try {
                op()?.let(onSaved)
            } catch (e: Throwable) {
                onError(errText(e, store.t(failKey)))
            } finally {
                busy = ""
            }
        }
    }

    pendingUninstallModel?.let { target ->
        AlertDialog(
            onDismissRequest = { pendingUninstallModel = null },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = { Text(text = store.t("voiceLocalAsrUninstallTitle"), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
            text = { Text(text = store.t("memEmbedRemoveLocalUnused", mapOf("name" to target.name.ifBlank { target.id })), fontSize = PebbleFont.body) },
            confirmButton = {
                TextButton(
                    onClick = {
                        val id = target.id
                        pendingUninstallModel = null
                        runOp("asr:local:uninstall:$id", "delFailed") {
                            localStatus = store.uninstallLocalASR(modelId = id, removeRuntime = false, peerId = peerId)
                            store.t("memLocalUninstalled")
                        }
                    },
                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                ) {
                    Text(text = store.t("memEmbedRemoveLocal"), fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingUninstallModel = null }) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
                }
            },
        )
    }

    val resolvedHostId = peerId?.trim().orEmpty().ifBlank { store.effectiveSelfHostId }
    val isPrimaryASRHost = resolvedHostId.isNotEmpty() &&
        store.settings?.voiceAsr?.preferredHost?.trim() == resolvedHostId

    SectionHeader(store.t("voiceLocalAsrDeviceSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(text = store.t("voiceLocalAsrHint"), color = p.mute, fontSize = PebbleFont.caption)
            if (resolvedHostId.isNotEmpty()) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (isPrimaryASRHost) {
                        TagPill(text = store.t("voiceAsrPrimaryHostBadge"), bg = p.sage, fg = p.sageInk)
                    } else {
                        OutlinedButton(
                            enabled = !readOnly && busy.isEmpty(),
                            onClick = {
                                runOp("asr:local:primary", "saveFailed") {
                                    val lm = store.settings?.voiceAsr?.localModel?.trim().orEmpty().ifBlank { "whisper-large-v3-turbo-q5" }
                                    store.saveSettings(
                                        mapOf(
                                            "voiceAsr" to mapOf(
                                                "provider" to "local",
                                                "localModel" to lm,
                                                "preferredHost" to resolvedHostId,
                                            ),
                                        ),
                                    )
                                    store.t("modelHostPrimarySaved")
                                }
                            },
                        ) {
                            LoadingContent(loading = busy == "asr:local:primary", color = p.accent) {
                                Text(store.t("voiceAsrSetPrimaryHostBtn"), color = p.text, fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                }
            }
            val statusSnap = localStatus
            if (statusSnap == null) {
                Text(text = store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
            } else {
                val install = statusSnap.install
                val anyInstallActive = install?.active == true
                statusSnap.models.forEach { model ->
                    val activeInstall = install?.takeIf { it.active && it.modelId == model.id }
                    val canAct = !readOnly && busy.isEmpty() && !anyInstallActive
                    val isLocalReady = model.installed && statusSnap.runtimeInstalled
                    val sizePart = if (model.sizeBytes > 0L) {
                        "~${(model.sizeBytes.toDouble() / (1024.0 * 1024.0)).roundToInt().coerceAtLeast(1)} MB"
                    } else {
                        ""
                    }
                    Surface(modifier = Modifier.fillMaxWidth(), color = p.s1, shape = PebbleDimens.rowShape) {
                        Column(modifier = Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text(text = model.name.ifBlank { model.id }, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                if (model.recommended) {
                                    TagPill(text = store.t("memLocalRecommended"), bg = p.s2, fg = p.text)
                                }
                                if (model.active) {
                                    TagPill(text = store.t("memLocalActive"), bg = p.sage, fg = p.sageInk)
                                }
                            }
                            if (sizePart.isNotEmpty()) {
                                Text(text = sizePart, color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                            }
                            if (activeInstall != null) {
                                val stageLabel = store.t(localEmbedStageKey(activeInstall.stage))
                                val progressText = formatLocalEmbedProgress(activeInstall.bytesDone, activeInstall.bytesTotal)
                                val determinate = activeInstall.bytesTotal > 0L && (activeInstall.stage == "runtime" || activeInstall.stage == "model")
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Text(text = stageLabel, color = p.text2, fontSize = PebbleFont.secondary)
                                    if (progressText.isNotEmpty()) {
                                        Text(text = progressText, color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                                    }
                                }
                                if (determinate) {
                                    val fraction = (activeInstall.bytesDone.toFloat() / activeInstall.bytesTotal.toFloat()).coerceIn(0f, 1f)
                                    LinearProgressIndicator(progress = { fraction }, modifier = Modifier.fillMaxWidth(), color = p.accent, trackColor = p.s2)
                                } else {
                                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth(), color = p.accent, trackColor = p.s2)
                                }
                                OutlinedButton(
                                    onClick = {
                                        runOp("asr:local:cancel", "opFailed") {
                                            val res = store.cancelLocalASRInstall(peerId = peerId)
                                            res.status?.let { localStatus = it }
                                            store.t("memLocalCancelled")
                                        }
                                    },
                                    enabled = !readOnly && busy.isEmpty(),
                                ) {
                                    LoadingContent(loading = busy == "asr:local:cancel", color = p.accent) {
                                        Text(store.t("cancel"), color = p.text, fontSize = PebbleFont.secondary)
                                    }
                                }
                            } else {
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    if (!isLocalReady) {
                                        Button(
                                            onClick = {
                                                runOp("asr:local:install:${model.id}", "opFailed") {
                                                    localStatus = store.installLocalASR(modelId = model.id, mirrorUrl = mirrorUrl.trim(), activate = true, peerId = peerId)
                                                    store.t("memLocalInstallStarted")
                                                }
                                            },
                                            enabled = canAct && (statusSnap.supported || statusSnap.runtimeInstalled),
                                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                                        ) {
                                            LoadingContent(loading = busy == "asr:local:install:${model.id}", color = p.onAccent) {
                                                Text(store.t("memEmbedDownloadLocal"), fontSize = PebbleFont.secondary)
                                            }
                                        }
                                    } else if (!model.active) {
                                        Button(
                                            onClick = {
                                                runOp("asr:local:use:${model.id}", "saveFailed") {
                                                    val body = linkedMapOf<String, Any?>("provider" to "local", "localModel" to model.id)
                                                    if (resolvedHostId.isNotEmpty()) body["preferredHost"] = resolvedHostId
                                                    store.saveSettings(mapOf("voiceAsr" to body))
                                                    reload()
                                                    store.t("voiceLocalAsrEnabledToast")
                                                }
                                            },
                                            enabled = canAct,
                                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                                        ) {
                                            LoadingContent(loading = busy == "asr:local:use:${model.id}", color = p.onAccent) {
                                                Text(store.t("memLocalUse"), fontSize = PebbleFont.secondary)
                                            }
                                        }
                                    }
                                    if (model.installed) {
                                        TextButton(
                                            onClick = { pendingUninstallModel = model },
                                            enabled = canAct,
                                            colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                                        ) {
                                            LoadingContent(loading = busy == "asr:local:uninstall:${model.id}", color = p.danger) {
                                                Text(store.t("memEmbedRemoveLocal"), fontSize = PebbleFont.secondary)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
                val installError = install?.error?.trim().orEmpty()
                if (installError.isNotEmpty()) {
                    Text(text = installError, color = p.danger, fontSize = PebbleFont.secondary)
                }
                CardDivider()
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    TagPill(
                        text = store.t(if (statusSnap.runtimeInstalled) "voiceLocalAsrRuntimeReady" else "voiceLocalAsrRuntimeMissing"),
                        bg = if (statusSnap.runtimeInstalled) p.sage else p.s1,
                        fg = if (statusSnap.runtimeInstalled) p.sageInk else p.text2,
                        modifier = Modifier.align(Alignment.CenterVertically),
                    )
                    TagPill(
                        text = store.t(if (statusSnap.running) "memLocalRunning" else "memLocalIdle"),
                        bg = if (statusSnap.running) p.sage else p.s1,
                        fg = if (statusSnap.running) p.sageInk else p.text2,
                        modifier = Modifier.align(Alignment.CenterVertically),
                    )
                    if (statusSnap.running) {
                        OutlinedButton(
                            onClick = {
                                runOp("asr:local:stop", "opFailed") {
                                    val res = store.stopLocalASRServer(peerId = peerId)
                                    res.status?.let { localStatus = it }
                                    store.t("memLocalUnloaded")
                                }
                            },
                            enabled = !readOnly && busy.isEmpty(),
                            modifier = Modifier.align(Alignment.CenterVertically),
                        ) {
                            LoadingContent(loading = busy == "asr:local:stop", color = p.accent) {
                                Text(store.t("memLocalUnload"), color = p.text, fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                }
                if (!statusSnap.supported) {
                    Surface(modifier = Modifier.fillMaxWidth(), color = p.pink, shape = PebbleDimens.rowShape) {
                        Text(
                            text = store.t("memLocalUnsupported"),
                            color = p.pinkInk,
                            fontSize = PebbleFont.secondary,
                            modifier = Modifier.padding(10.dp),
                        )
                    }
                }
            }
            CardDivider()
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(store.t("memLocalIdleTimeout"), color = p.text2, fontSize = PebbleFont.caption)
                OutlinedTextField(
                    value = idleTimeoutSec,
                    onValueChange = { next -> if (next.all { it.isDigit() } && next.length <= 4) idleTimeoutSec = next },
                    enabled = !readOnly,
                    placeholder = { Text("300", fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(store.t("memLocalMirrorUrl"), color = p.text2, fontSize = PebbleFont.caption)
                OutlinedTextField(
                    value = mirrorUrl,
                    onValueChange = { mirrorUrl = it },
                    enabled = !readOnly,
                    placeholder = { Text(store.t("memLocalMirrorUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            CardDivider()
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(store.t("hostLocalAsrCustomTitle"), color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                Text(store.t("hostLocalAsrCustomDesc"), color = p.mute, fontSize = PebbleFont.caption)
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("hostLocalAsrEnableToggle"),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    modifier = Modifier.weight(1f),
                )
                ai.pebble.android.ui.theme.PebbleSwitch(
                    checked = customEnabled,
                    enabled = !readOnly,
                    onCheckedChange = {
                        customEnabled = it
                        customTestOk = null
                        customTestMessage = ""
                    },
                )
            }
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(store.t("voiceAsrBaseUrl"), color = p.text2, fontSize = PebbleFont.caption)
                OutlinedTextField(
                    value = customBaseUrl,
                    onValueChange = {
                        customBaseUrl = it
                        customTestOk = null
                        customTestMessage = ""
                    },
                    enabled = !readOnly,
                    placeholder = { Text(store.t("hostLocalAsrBaseUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(store.t("voiceAsrModel"), color = p.text2, fontSize = PebbleFont.caption)
                OutlinedTextField(
                    value = customModel,
                    onValueChange = {
                        customModel = it
                        customTestOk = null
                        customTestMessage = ""
                    },
                    enabled = !readOnly,
                    placeholder = { Text(store.t("hostLocalAsrModelPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                val hasSavedCustomKey = initialLocalAsr?.hasApiKey == true && !clearCustomApiKey
                Text(store.t("voiceAsrApiKey"), color = p.text2, fontSize = PebbleFont.caption)
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    OutlinedTextField(
                        value = customApiKey,
                        onValueChange = {
                            customApiKey = it
                            clearCustomApiKey = false
                            customTestOk = null
                            customTestMessage = ""
                        },
                        enabled = !readOnly,
                        placeholder = { Text(store.t(if (hasSavedCustomKey) "voiceAsrApiKeySetPh" else "hostLocalAsrApiKeyPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        visualTransformation = androidx.compose.ui.text.input.PasswordVisualTransformation(),
                        textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.weight(1f),
                    )
                    if (hasSavedCustomKey) {
                        OutlinedButton(
                            enabled = !readOnly,
                            onClick = {
                                customApiKey = ""
                                clearCustomApiKey = true
                                customTestOk = null
                                customTestMessage = ""
                            },
                        ) {
                            Text(store.t("bgModelApiKeyClear"), color = p.text, fontSize = PebbleFont.secondary)
                        }
                    }
                }
            }
            if (customTestMessage.isNotEmpty()) {
                Text(
                    text = customTestMessage,
                    color = if (customTestOk == true) p.sageInk else p.danger,
                    fontSize = PebbleFont.caption,
                )
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                OutlinedButton(
                    enabled = !readOnly && busy.isEmpty() && (customBaseUrl.isNotBlank() || !initialLocalAsr?.baseUrl.isNullOrBlank()),
                    onClick = {
                        runOp("asr:local:test", "voiceAsrTestFailed") {
                            val body = buildMap<String, Any?> {
                                put("hostLocal", true)
                                put("baseUrl", customBaseUrl.trim())
                                put("model", customModel.trim())
                                if (clearCustomApiKey) {
                                    put("clearApiKey", true)
                                } else if (customApiKey.isNotBlank()) {
                                    put("apiKey", customApiKey.trim())
                                }
                            }
                            val res = store.testVoiceASR(body, peerId = peerId)
                            customTestOk = res.ok
                            customTestMessage = if (res.ok) {
                                val ms = res.latencyMs?.let { " ($it ms)" }.orEmpty()
                                "${store.t("voiceAsrTestOk")}$ms"
                            } else {
                                res.error?.takeIf { it.isNotBlank() } ?: store.t("voiceAsrTestFailed")
                            }
                            null
                        }
                    },
                ) {
                    LoadingContent(loading = busy == "asr:local:test", color = p.accent) {
                        Text(store.t("hostLocalAsrTestBtn"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
                androidx.compose.foundation.layout.Spacer(modifier = Modifier.weight(1f))
                Button(
                    enabled = !readOnly && busy.isEmpty(),
                    onClick = {
                        val idleVal = idleTimeoutSec.trim().ifEmpty { "0" }.toIntOrNull()
                        if (idleVal == null || idleVal !in 0..3600) {
                            onError(store.t("memLocalIdleInvalid"))
                            return@Button
                        }
                        runOp("asr:local:hostcfg", "saveFailed") {
                            store.patchHostSettings(
                                peerId = peerId,
                                patch = HostSettingsPatch(
                                    asrEnabled = customEnabled,
                                    asrBaseUrl = customBaseUrl.trim(),
                                    asrModel = customModel.trim(),
                                    asrApiKey = if (!clearCustomApiKey && customApiKey.isNotBlank()) customApiKey.trim() else null,
                                    asrClearApiKey = if (clearCustomApiKey) true else null,
                                    asrIdleTimeoutSec = idleVal,
                                    asrMirrorUrl = mirrorUrl.trim(),
                                ),
                            )
                            customApiKey = ""
                            clearCustomApiKey = false
                            store.t("nodeSettingsSaved")
                        }
                    },
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    LoadingContent(loading = busy == "asr:local:hostcfg", color = p.onAccent) {
                        Text(store.t("save"), fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
    }
}
