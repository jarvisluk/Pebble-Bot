package ai.pebble.android.ui.bots

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotUpdate
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.RuntimePreflightResult
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

internal fun normalizeRequiredBins(bins: List<String>?): List<String> {
    if (bins.isNullOrEmpty()) return emptyList()
    val out = mutableListOf<String>()
    val seen = HashSet<String>()
    for (raw in bins) {
        val trimmed = raw.trim()
        if (trimmed.isNotEmpty() && seen.add(trimmed)) {
            out.add(trimmed)
        }
    }
    return out
}

internal fun parseRequiredBinsCSV(raw: String): List<String> {
    if (raw.trim().isEmpty()) return emptyList()
    return normalizeRequiredBins(raw.split(","))
}

internal fun formatRequiredBinsCSV(bins: List<String>?): String = normalizeRequiredBins(bins).joinToString(", ")

@Composable
internal fun BotRuntimeEnvSection(
    store: PebbleStore,
    botId: String,
    serverBins: List<String>,
    serverSetupCommand: String,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val normalizedServerBins = remember(serverBins) { normalizeRequiredBins(serverBins) }
    val normalizedServerCmd = remember(serverSetupCommand) { serverSetupCommand.trim() }
    var expanded by remember(botId) { mutableStateOf(false) }
    var binsText by remember(botId, normalizedServerBins) { mutableStateOf(formatRequiredBinsCSV(normalizedServerBins)) }
    var setupCmdText by remember(botId, normalizedServerCmd) { mutableStateOf(normalizedServerCmd) }
    var preflight by remember(botId) { mutableStateOf<RuntimePreflightResult?>(null) }
    var saving by remember(botId) { mutableStateOf(false) }
    var bootstrapping by remember(botId) { mutableStateOf(false) }
    var bootErr by remember(botId) { mutableStateOf("") }
    var bootDone by remember(botId) { mutableStateOf(false) }

    suspend fun reloadPreflight() {
        if (!store.isConnected) return
        runCatching { store.fetchBotPreflight(botId) }.onSuccess { preflight = it }
    }

    LaunchedEffect(botId, store.isConnected) {
        reloadPreflight()
    }

    val currentBins = parseRequiredBinsCSV(binsText)
    val dirty = currentBins != normalizedServerBins || setupCmdText.trim() != normalizedServerCmd
    val canBootstrap = setupCmdText.trim().isNotEmpty() || !preflight?.effectiveSetupCommand.isNullOrBlank()
    val statusPair = preflight?.let { pf ->
        when {
            pf.ready -> store.t("runtimePreflightReady") to p.sageInk
            !pf.missingBins.isNullOrEmpty() -> store.t("runtimePreflightMissingBins", mapOf("bins" to pf.missingBins.joinToString(", "))) to p.danger
            !pf.missingEnvRefs.isNullOrEmpty() -> store.t("runtimePreflightMissingEnv", mapOf("refs" to pf.missingEnvRefs.joinToString(", "))) to p.danger
            else -> store.t("runtimePreflightBootstrapPending") to p.busyInk
        }
    }

    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        SectionHeader(
            title = store.t("runtimeEnvTitle"),
            trailing = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (saving || bootstrapping) {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.accent)
                    }
                    statusPair?.let { (label, color) ->
                        Surface(color = p.s1, shape = CircleShape) {
                            Text(
                                text = label,
                                color = color,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                            )
                        }
                    }
                }
            },
        )
        SectionCard {
            Column(modifier = Modifier.fillMaxWidth()) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clickable { expanded = !expanded }
                        .padding(horizontal = 14.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("runtimeEnvTitle"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    Icon(
                        painterResource(if (expanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                        contentDescription = null,
                        tint = p.mute,
                        modifier = Modifier.size(20.dp),
                    )
                }
                AnimatedVisibility(visible = expanded) {
                    Column(
                        modifier = Modifier.fillMaxWidth().padding(start = 14.dp, end = 14.dp, bottom = 14.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        CardDivider()
                        OutlinedTextField(
                            value = binsText,
                            onValueChange = { binsText = it },
                            label = { Text(store.t("rtRequiresBins"), fontSize = PebbleFont.secondary) },
                            placeholder = { Text(store.t("rtRequiresBinsPh"), fontSize = PebbleFont.secondary) },
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary, color = p.text),
                            singleLine = true,
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            value = setupCmdText,
                            onValueChange = { setupCmdText = it },
                            label = { Text(store.t("rtSetupCommand"), fontSize = PebbleFont.secondary) },
                            placeholder = { Text(store.t("rtSetupCommandPh"), fontSize = PebbleFont.secondary) },
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary, color = p.text),
                            singleLine = true,
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                            if (dirty) {
                                OutlinedButton(
                                    onClick = {
                                        if (saving) return@OutlinedButton
                                        saving = true
                                        bootErr = ""
                                        scope.launch {
                                            try {
                                                store.updateBot(botId, BotUpdate(requiresBins = currentBins, setupCommand = setupCmdText.trim()))
                                                reloadPreflight()
                                            } catch (e: Throwable) {
                                                onError(errText(e, store.t("saveFailed")))
                                            } finally {
                                                saving = false
                                            }
                                        }
                                    },
                                    enabled = !saving,
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                                ) {
                                    Text(store.t("save"), fontSize = PebbleFont.secondary, color = p.accent)
                                }
                            }
                            if (canBootstrap) {
                                OutlinedButton(
                                    onClick = {
                                        if (bootstrapping) return@OutlinedButton
                                        bootstrapping = true
                                        bootErr = ""
                                        bootDone = false
                                        scope.launch {
                                            try {
                                                val cmd = setupCmdText.trim().ifEmpty { null }
                                                store.runBotBootstrap(botId, setupCommand = cmd, force = true)
                                                bootDone = true
                                                reloadPreflight()
                                            } catch (e: Throwable) {
                                                bootErr = errText(e, store.t("opFailed"))
                                            } finally {
                                                bootstrapping = false
                                            }
                                        }
                                    },
                                    enabled = !bootstrapping,
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                                ) {
                                    Text(
                                        text = if (bootstrapping) store.t("runtimeBootstrapRunning") else store.t("runtimeBootstrapBtn"),
                                        fontSize = PebbleFont.secondary,
                                        color = p.text,
                                    )
                                }
                            }
                            if (bootDone) {
                                Text(store.t("runtimeBootstrapDone"), color = p.sageInk, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
                            }
                        }
                        if (bootErr.isNotEmpty()) {
                            StatusTextBanner(text = bootErr, error = true)
                        }
                    }
                }
            }
        }
        SectionFooter(text = store.t("runtimeEnvHint"))
    }
}
