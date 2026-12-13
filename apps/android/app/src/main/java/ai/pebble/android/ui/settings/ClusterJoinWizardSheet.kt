package ai.pebble.android.ui.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotMergeItem
import ai.pebble.android.data.ClusterJoinPreviewRequest
import ai.pebble.android.data.ClusterJoinPreviewResponse
import ai.pebble.android.data.ClusterJoinRequest
import ai.pebble.android.data.ClusterJoinResponse
import ai.pebble.android.data.JoinResolutionChoice
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.ProjectMergeItem
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebblePalette
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

internal fun clusterJoinStatusLabel(classification: String, translate: (String) -> String): String {
    val clean = classification.trim()
    val key = "clusterJoinStatus_$clean"
    val localized = translate(key)
    return if (localized == key) clean else localized
}

internal fun clusterJoinStrategyLabel(strategy: String, translate: (String) -> String): String {
    val clean = strategy.trim()
    val key = "clusterJoinStrategy_$clean"
    val localized = translate(key)
    return if (localized == key) clean else localized
}

internal fun strategyNeedsRenameId(strategy: String): Boolean {
    val clean = strategy.trim().lowercase()
    return clean == "rename_local" || clean == "rename_remote"
}

internal fun formatClusterJoinSuccessMessage(
    resp: ClusterJoinResponse,
    fallbackHost: String,
    translate: (String, Map<String, Any>) -> String,
): String {
    val host = resp.peer?.label?.takeIf { it.isNotBlank() }
        ?: resp.peer?.id?.takeIf { it.isNotBlank() }
        ?: resp.plan.remoteHostId?.takeIf { it.isNotBlank() }
        ?: fallbackHost.ifBlank { "peer" }
    val messages = (resp.pull?.messagesSynced ?: 0) + (resp.push?.messagesSynced ?: 0)
    val files = (resp.pull?.filesSynced ?: 0) + (resp.push?.filesSynced ?: 0)
    return if (messages > 0 || files > 0) {
        translate(
            "clusterJoinSuccessSummary",
            mapOf("messages" to messages, "files" to files, "host" to host),
        )
    } else {
        translate("clusterJoinSuccessToast", mapOf("host" to host))
    }
}

private fun classificationBadgeColors(classification: String, p: PebblePalette): Pair<Color, Color> = when (classification) {
    "add_from_remote", "update_from_remote" -> p.sage to p.sageInk
    "collision", "id_collision_different_repo", "same_repo_different_id" -> p.busy.copy(alpha = 0.16f) to p.busyInk
    else -> p.s1 to p.text2
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ClusterJoinWizardSheet(
    store: PebbleStore,
    onDismiss: () -> Unit,
    onJoined: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    var peerUrl by remember { mutableStateOf("") }
    var peerToken by remember { mutableStateOf("") }
    var showToken by remember { mutableStateOf(false) }
    var peerLabel by remember { mutableStateOf("") }
    var preview by remember { mutableStateOf<ClusterJoinPreviewResponse?>(null) }
    var previewing by remember { mutableStateOf(false) }
    var joining by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }

    val botStrategies = remember { mutableStateMapOf<String, String>() }
    val botRenames = remember { mutableStateMapOf<String, String>() }
    val projectStrategies = remember { mutableStateMapOf<String, String>() }
    val projectRenames = remember { mutableStateMapOf<String, String>() }

    fun seedResolutions(resp: ClusterJoinPreviewResponse) {
        botStrategies.clear()
        botRenames.clear()
        projectStrategies.clear()
        projectRenames.clear()
        for (item in resp.plan.bots) {
            if (!item.requiresResolution) continue
            val defaultStrat = item.defaultStrategy?.takeIf { it.isNotBlank() }
                ?: item.strategyOptions?.firstOrNull()
                ?: "merge"
            botStrategies[item.botId] = defaultStrat
            botRenames[item.botId] = item.suggestedRenameId.orEmpty()
        }
        for (item in resp.plan.projects) {
            if (!item.requiresResolution) continue
            val key = item.resolutionKey
            val defaultStrat = item.defaultStrategy?.takeIf { it.isNotBlank() }
                ?: item.strategyOptions?.firstOrNull()
                ?: if (item.classification == "same_repo_different_id") "unify_remote_id" else "keep_local"
            projectStrategies[key] = defaultStrat
            projectRenames[key] = item.suggestedRenameId.orEmpty()
        }
    }

    fun runPreview() {
        val url = peerUrl.trim()
        if (url.isEmpty()) {
            error = store.t("clusterJoinUrlRequired")
            return
        }
        if (previewing || joining) return
        error = ""
        previewing = true
        scope.launch {
            try {
                val resp = store.previewClusterJoin(
                    ClusterJoinPreviewRequest(
                        peerUrl = url,
                        peerToken = peerToken.trim().ifEmpty { null },
                        peerLabel = peerLabel.trim().ifEmpty { null },
                    ),
                )
                seedResolutions(resp)
                preview = resp
            } catch (e: Throwable) {
                error = errText(e, store.t("clusterJoinFailed"))
            } finally {
                previewing = false
            }
        }
    }

    fun runJoin() {
        val curPreview = preview ?: return
        if (joining || previewing) return
        error = ""
        joining = true
        val botRes = LinkedHashMap<String, JoinResolutionChoice>()
        for (item in curPreview.plan.bots) {
            if (!item.requiresResolution) continue
            val strat = botStrategies[item.botId]?.takeIf { it.isNotBlank() }
                ?: item.defaultStrategy?.takeIf { it.isNotBlank() }
                ?: "merge"
            val newId = if (strategyNeedsRenameId(strat)) {
                botRenames[item.botId]?.trim()?.takeIf { it.isNotEmpty() }
                    ?: item.suggestedRenameId?.trim()?.takeIf { it.isNotEmpty() }
            } else {
                null
            }
            botRes[item.botId] = JoinResolutionChoice(strategy = strat, newId = newId)
        }
        val projRes = LinkedHashMap<String, JoinResolutionChoice>()
        for (item in curPreview.plan.projects) {
            if (!item.requiresResolution) continue
            val key = item.resolutionKey
            val strat = projectStrategies[key]?.takeIf { it.isNotBlank() }
                ?: item.defaultStrategy?.takeIf { it.isNotBlank() }
                ?: "keep_local"
            val newId = if (strategyNeedsRenameId(strat)) {
                projectRenames[key]?.trim()?.takeIf { it.isNotEmpty() }
                    ?: item.suggestedRenameId?.trim()?.takeIf { it.isNotEmpty() }
            } else {
                null
            }
            projRes[key] = JoinResolutionChoice(strategy = strat, newId = newId)
        }
        scope.launch {
            try {
                val resp = store.joinCluster(
                    ClusterJoinRequest(
                        peerUrl = peerUrl.trim(),
                        peerToken = peerToken.trim().ifEmpty { null },
                        peerLabel = peerLabel.trim().ifEmpty { null },
                        botResolutions = botRes,
                        projectResolutions = projRes,
                    ),
                )
                val fallbackHost = curPreview.remoteHostId.ifBlank { peerLabel.trim() }
                val message = formatClusterJoinSuccessMessage(resp, fallbackHost, store::t)
                onJoined(message)
            } catch (e: Throwable) {
                error = errText(e, store.t("clusterJoinFailed"))
            } finally {
                joining = false
            }
        }
    }

    Box(
        modifier = Modifier
            .fillMaxWidth()
            .imePadding()
            .navigationBarsPadding(),
        contentAlignment = Alignment.TopCenter,
    ) {
        Column(
            modifier = Modifier
                .widthIn(max = 640.dp)
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 20.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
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
                        text = store.t("clusterJoinTitle"),
                        color = p.text,
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                    )
                    Text(
                        text = store.t("clusterJoinDesc"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                }
                IconButton(
                    onClick = onDismiss,
                    enabled = !previewing && !joining,
                    modifier = Modifier.size(48.dp),
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.Close),
                        contentDescription = store.t("close"),
                        tint = p.text2,
                    )
                }
            }

            if (error.isNotEmpty()) {
                SectionCard {
                    Box(modifier = Modifier.padding(14.dp)) {
                        StatusTextBanner(text = error, error = true)
                    }
                }
            }

            val curPreview = preview
            if (curPreview == null) {
                SectionCard {
                    Column(
                        modifier = Modifier.padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        OutlinedTextField(
                            value = peerUrl,
                            onValueChange = {
                                peerUrl = it
                                if (error.isNotEmpty()) error = ""
                            },
                            enabled = !previewing,
                            label = { Text(store.t("clusterJoinUrlLabel"), fontSize = PebbleFont.secondary) },
                            placeholder = { Text(store.t("clusterJoinUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                            singleLine = true,
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body, color = p.text),
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            value = peerToken,
                            onValueChange = { peerToken = it },
                            enabled = !previewing,
                            label = { Text(store.t("clusterJoinTokenLabel"), fontSize = PebbleFont.secondary) },
                            placeholder = { Text(store.t("clusterJoinTokenPh"), fontSize = PebbleFont.secondary) },
                            singleLine = true,
                            visualTransformation = if (showToken) VisualTransformation.None else PasswordVisualTransformation(),
                            trailingIcon = {
                                IconButton(
                                    onClick = { showToken = !showToken },
                                    modifier = Modifier.size(48.dp),
                                ) {
                                    Icon(
                                        painter = painterResource(if (showToken) PebbleIcons.VisibilityOff else PebbleIcons.Visibility),
                                        contentDescription = store.t(if (showToken) "hide" else "show"),
                                        tint = p.text2,
                                        modifier = Modifier.size(20.dp),
                                    )
                                }
                            },
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body, color = p.text),
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            value = peerLabel,
                            onValueChange = { peerLabel = it },
                            enabled = !previewing,
                            label = { Text(store.t("clusterJoinLabelField"), fontSize = PebbleFont.secondary) },
                            placeholder = { Text(store.t("clusterJoinLabelPh"), fontSize = PebbleFont.secondary) },
                            singleLine = true,
                            textStyle = TextStyle(fontSize = PebbleFont.body, color = p.text),
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(10.dp, Alignment.End),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    TextButton(
                        onClick = onDismiss,
                        enabled = !previewing,
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
                    }
                    Button(
                        onClick = { runPreview() },
                        enabled = !previewing && peerUrl.trim().isNotEmpty(),
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        contentPadding = PaddingValues(horizontal = 20.dp, vertical = 12.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        if (previewing) {
                            CircularProgressIndicator(
                                modifier = Modifier
                                    .padding(end = 8.dp)
                                    .size(16.dp),
                                strokeWidth = 2.dp,
                                color = p.onAccent,
                            )
                            Text(store.t("clusterJoinPreviewing"), fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                        } else {
                            Text(store.t("clusterJoinPreviewBtn"), fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
            } else {
                val plan = curPreview.plan
                val summary = plan.summary
                val remoteHostLabel = curPreview.remoteHostId
                    .ifBlank { plan.remoteHostId.orEmpty() }
                    .ifBlank { peerLabel.trim() }
                    .ifBlank { peerUrl.trim() }
                val remoteHostDisplay = if (!curPreview.remoteVersion.isNullOrBlank()) {
                    "$remoteHostLabel (v${curPreview.remoteVersion})"
                } else {
                    remoteHostLabel
                }
                val isCompatBlocked = curPreview.compatStatus == "incompatible"
                val compatBlockedMessage = if (isCompatBlocked) {
                    val minVer = curPreview.requiredVersion.orEmpty()
                    if (curPreview.compatReason == "local_version_too_old") {
                        store.t("clusterJoinCompatBlockedLocal", mapOf("min" to minVer))
                    } else {
                        store.t(
                            "clusterJoinCompatBlockedPeer",
                            mapOf("version" to (curPreview.remoteVersion?.ifBlank { "?" } ?: "?"), "min" to minVer),
                        )
                    }
                } else {
                    ""
                }

                if (isCompatBlocked) {
                    SectionCard {
                        Box(modifier = Modifier.padding(14.dp)) {
                            StatusTextBanner(text = compatBlockedMessage, error = true)
                        }
                    }
                }

                SectionCard {
                    Column(
                        modifier = Modifier.padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = store.t("clusterJoinRemoteHost", mapOf("host" to remoteHostDisplay)),
                            color = p.text,
                            fontSize = PebbleFont.cardTitle,
                            fontWeight = FontWeight.SemiBold,
                        )
                        Text(
                            text = store.t(
                                "clusterJoinPreviewSummary",
                                mapOf(
                                    "new" to summary.totalNew,
                                    "local" to summary.totalLocal,
                                    "identical" to summary.totalIdentical,
                                    "conflicts" to summary.totalConflicts,
                                ),
                            ),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                        )
                        val hasConflicts = summary.totalConflicts > 0 || summary.requiresResolution
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(10.dp))
                                .background(if (hasConflicts) p.busy.copy(alpha = 0.14f) else p.sage)
                                .padding(horizontal = 12.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Icon(
                                painter = painterResource(if (hasConflicts) PebbleIcons.Warning else PebbleIcons.CheckCircle),
                                contentDescription = null,
                                tint = if (hasConflicts) p.busyInk else p.sageInk,
                                modifier = Modifier.size(16.dp),
                            )
                            Text(
                                text = store.t(if (hasConflicts) "clusterJoinCollisionsHint" else "clusterJoinNoCollisions"),
                                color = if (hasConflicts) p.text else p.sageInk,
                                fontSize = PebbleFont.caption,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                }

                if (plan.bots.isEmpty() && plan.projects.isEmpty()) {
                    SectionCard {
                        Text(
                            text = store.t("clusterJoinEmptyPlan"),
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                            modifier = Modifier.padding(14.dp),
                        )
                    }
                }

                if (plan.bots.isNotEmpty()) {
                    SectionHeader(store.t("clusterJoinBotsSection"))
                    SectionCard {
                        Column(modifier = Modifier.fillMaxWidth()) {
                            plan.bots.forEachIndexed { idx, item ->
                                if (idx > 0) CardDivider()
                                BotMergePreviewRow(
                                    store = store,
                                    item = item,
                                    selectedStrategy = botStrategies[item.botId]
                                        ?: item.defaultStrategy
                                        ?: item.strategyOptions?.firstOrNull()
                                        ?: "",
                                    renameValue = botRenames[item.botId].orEmpty(),
                                    enabled = !joining,
                                    onSelectStrategy = { botStrategies[item.botId] = it },
                                    onRenameChange = { botRenames[item.botId] = it },
                                )
                            }
                        }
                    }
                }

                if (plan.projects.isNotEmpty()) {
                    SectionHeader(store.t("clusterJoinProjectsSection"))
                    SectionCard {
                        Column(modifier = Modifier.fillMaxWidth()) {
                            plan.projects.forEachIndexed { idx, item ->
                                if (idx > 0) CardDivider()
                                val key = item.resolutionKey
                                ProjectMergePreviewRow(
                                    store = store,
                                    item = item,
                                    selectedStrategy = projectStrategies[key]
                                        ?: item.defaultStrategy
                                        ?: item.strategyOptions?.firstOrNull()
                                        ?: "",
                                    renameValue = projectRenames[key].orEmpty(),
                                    enabled = !joining,
                                    onSelectStrategy = { projectStrategies[key] = it },
                                    onRenameChange = { projectRenames[key] = it },
                                )
                            }
                        }
                    }
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(10.dp, Alignment.End),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    OutlinedButton(
                        onClick = {
                            error = ""
                            preview = null
                        },
                        enabled = !joining,
                        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(store.t("clusterJoinBackBtn"), color = p.text, fontSize = PebbleFont.body)
                    }
                    Button(
                        onClick = { runJoin() },
                        enabled = !joining && !isCompatBlocked,
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        contentPadding = PaddingValues(horizontal = 20.dp, vertical = 12.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        if (joining) {
                            CircularProgressIndicator(
                                modifier = Modifier
                                    .padding(end = 8.dp)
                                    .size(16.dp),
                                strokeWidth = 2.dp,
                                color = p.onAccent,
                            )
                            Text(store.t("clusterJoinJoining"), fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                        } else {
                            Text(store.t("clusterJoinConfirmBtn"), fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
            }

            Spacer(Modifier.height(12.dp))
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun BotMergePreviewRow(
    store: PebbleStore,
    item: BotMergeItem,
    selectedStrategy: String,
    renameValue: String,
    enabled: Boolean,
    onSelectStrategy: (String) -> Unit,
    onRenameChange: (String) -> Unit,
) {
    val p = LocalPalette.current
    val (badgeBg, badgeFg) = classificationBadgeColors(item.classification, p)
    val displayTitle = item.localName?.takeIf { it.isNotBlank() }
        ?: item.remoteName?.takeIf { it.isNotBlank() }
        ?: item.botId
    val options = item.strategyOptions.orEmpty()

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = displayTitle,
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = "@${item.botId}",
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontFamily = MonoFont,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            Surface(color = badgeBg, shape = CircleShape) {
                Text(
                    text = clusterJoinStatusLabel(item.classification, store::t),
                    color = badgeFg,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                )
            }
        }

        if (!item.diffFields.isNullOrEmpty()) {
            Text(
                text = store.t("clusterJoinDiffFields", mapOf("fields" to item.diffFields.joinToString(", "))),
                color = p.text2,
                fontSize = PebbleFont.caption,
            )
        }

        if (item.requiresResolution && options.isNotEmpty()) {
            Text(
                text = store.t("clusterJoinStrategyLabel"),
                color = p.mute,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.Medium,
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                options.forEach { strat ->
                    val selected = selectedStrategy == strat
                    FilterChip(
                        selected = selected,
                        enabled = enabled,
                        onClick = { onSelectStrategy(strat) },
                        label = {
                            Text(
                                text = clusterJoinStrategyLabel(strat, store::t),
                                fontSize = PebbleFont.caption,
                                fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                            )
                        },
                        colors = FilterChipDefaults.filterChipColors(
                            selectedContainerColor = p.accent,
                            selectedLabelColor = p.onAccent,
                            containerColor = p.s1,
                            labelColor = p.text,
                        ),
                    )
                }
            }
            if (strategyNeedsRenameId(selectedStrategy)) {
                val suggested = item.suggestedRenameId?.takeIf { it.isNotBlank() } ?: "${item.botId}-local"
                OutlinedTextField(
                    value = renameValue,
                    onValueChange = onRenameChange,
                    enabled = enabled,
                    label = { Text(store.t("clusterJoinRenameIdLabel"), fontSize = PebbleFont.caption) },
                    placeholder = {
                        Text(
                            text = store.t("clusterJoinRenameIdPh", mapOf("id" to suggested)),
                            fontFamily = MonoFont,
                            fontSize = PebbleFont.secondary,
                        )
                    },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary, color = p.text),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ProjectMergePreviewRow(
    store: PebbleStore,
    item: ProjectMergeItem,
    selectedStrategy: String,
    renameValue: String,
    enabled: Boolean,
    onSelectStrategy: (String) -> Unit,
    onRenameChange: (String) -> Unit,
) {
    val p = LocalPalette.current
    val (badgeBg, badgeFg) = classificationBadgeColors(item.classification, p)
    val displayTitle = item.localName?.takeIf { it.isNotBlank() }
        ?: item.remoteName?.takeIf { it.isNotBlank() }
        ?: item.projectId
    val idSubtitle = remember(item.projectId, item.localProjectId, item.remoteProjectId) {
        val localId = item.localProjectId?.trim().orEmpty()
        val remoteId = item.remoteProjectId?.trim().orEmpty()
        when {
            localId.isNotEmpty() && remoteId.isNotEmpty() && localId != remoteId -> "$localId \u2194 $remoteId"
            else -> item.projectId.ifBlank { localId.ifBlank { remoteId } }
        }
    }
    val options = item.strategyOptions.orEmpty()

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = displayTitle,
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (idSubtitle.isNotEmpty()) {
                    Text(
                        text = idSubtitle,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontFamily = MonoFont,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            Surface(color = badgeBg, shape = CircleShape) {
                Text(
                    text = clusterJoinStatusLabel(item.classification, store::t),
                    color = badgeFg,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                )
            }
        }

        if (item.requiresResolution && options.isNotEmpty()) {
            Text(
                text = store.t("clusterJoinStrategyLabel"),
                color = p.mute,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.Medium,
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                options.forEach { strat ->
                    val selected = selectedStrategy == strat
                    FilterChip(
                        selected = selected,
                        enabled = enabled,
                        onClick = { onSelectStrategy(strat) },
                        label = {
                            Text(
                                text = clusterJoinStrategyLabel(strat, store::t),
                                fontSize = PebbleFont.caption,
                                fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                            )
                        },
                        colors = FilterChipDefaults.filterChipColors(
                            selectedContainerColor = p.accent,
                            selectedLabelColor = p.onAccent,
                            containerColor = p.s1,
                            labelColor = p.text,
                        ),
                    )
                }
            }
            if (strategyNeedsRenameId(selectedStrategy)) {
                val suggested = item.suggestedRenameId?.takeIf { it.isNotBlank() } ?: "${item.projectId}-local"
                OutlinedTextField(
                    value = renameValue,
                    onValueChange = onRenameChange,
                    enabled = enabled,
                    label = { Text(store.t("clusterJoinRenameIdLabel"), fontSize = PebbleFont.caption) },
                    placeholder = {
                        Text(
                            text = store.t("clusterJoinRenameIdPh", mapOf("id" to suggested)),
                            fontFamily = MonoFont,
                            fontSize = PebbleFont.secondary,
                        )
                    },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary, color = p.text),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
        }
    }
}
