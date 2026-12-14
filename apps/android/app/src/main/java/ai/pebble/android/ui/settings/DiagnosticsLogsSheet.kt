package ai.pebble.android.ui.settings

import ai.pebble.android.data.ClientDiagnosticsLogger
import ai.pebble.android.data.DiagLogEntry
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.clearDebugLogs
import ai.pebble.android.data.fetchDebugLogs
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun DiagnosticsLogsSheet(
    store: PebbleStore,
    onDismiss: () -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var entries by remember { mutableStateOf<List<DiagLogEntry>>(emptyList()) }
    var loading by remember { mutableStateOf(false) }
    var uploading by remember { mutableStateOf(false) }
    var sourceFilter by remember { mutableStateOf("all") }
    var levelFilter by remember { mutableStateOf("all") }
    var searchQuery by remember { mutableStateOf("") }
    var notice by remember { mutableStateOf("") }
    var errorMsg by remember { mutableStateOf("") }

    suspend fun loadLogs() {
        loading = true
        errorMsg = ""
        try {
            val res = store.fetchDebugLogs(
                source = sourceFilter,
                level = levelFilter,
                query = searchQuery,
                limit = 250,
            )
            entries = res.entries
        } catch (t: Throwable) {
            errorMsg = t.message?.takeIf { it.isNotBlank() } ?: store.t("connFailed")
        } finally {
            loading = false
        }
    }

    LaunchedEffect(sourceFilter, levelFilter, searchQuery) {
        loadLogs()
    }

    val sources = remember(store.resolvedLang) {
        listOf(
            "all" to store.t("debugLogsSourceAll"),
            "hub" to store.t("debugLogsSrcHub"),
            "node" to store.t("debugLogsSrcNode"),
            "ios" to store.t("debugLogsSrcIOS"),
            "ipados" to store.t("debugLogsSrcIPadOS"),
            "macos" to store.t("debugLogsSrcMacOS"),
            "android" to store.t("debugLogsSrcAndroid"),
            "web" to store.t("debugLogsSrcWeb"),
        )
    }

    val levels = remember(store.resolvedLang) {
        listOf(
            "all" to store.t("debugLogsLevelAll"),
            "debug" to "DEBUG",
            "info" to "INFO",
            "warn" to "WARN",
            "error" to "ERROR",
        )
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = p.card,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.88f)
                .imePadding()
                .padding(horizontal = 16.dp)
                .padding(bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    store.t("debugLogsTitle"),
                    color = p.text,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                    modifier = Modifier.weight(1f),
                )
                TextButton(onClick = onDismiss) {
                    Text(store.t("close"), fontSize = PebbleFont.secondary)
                }
            }

            OutlinedTextField(
                value = searchQuery,
                onValueChange = { searchQuery = it },
                singleLine = true,
                placeholder = { Text(store.t("debugLogsSearchPh"), fontSize = PebbleFont.secondary) },
                modifier = Modifier.fillMaxWidth(),
            )

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                sources.forEach { (key, label) ->
                    FilterChip(
                        selected = sourceFilter == key,
                        onClick = { sourceFilter = key },
                        label = { Text(label, fontSize = PebbleFont.caption) },
                    )
                }
            }

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                levels.forEach { (key, label) ->
                    FilterChip(
                        selected = levelFilter == key,
                        onClick = { levelFilter = key },
                        label = { Text(label, fontSize = PebbleFont.caption) },
                    )
                }
            }

            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                OutlinedButton(
                    onClick = { scope.launch { loadLogs() } },
                    enabled = !loading,
                ) {
                    Text(store.t("debugLogsRefresh"), fontSize = PebbleFont.secondary)
                }
                Button(
                    onClick = {
                        scope.launch {
                            uploading = true
                            notice = ""
                            val n = ClientDiagnosticsLogger.flushNow(includeRecentIfEmpty = true)
                            notice = store.t("debugLogsUploaded", mapOf("n" to n))
                            uploading = false
                            loadLogs()
                        }
                    },
                    enabled = !uploading,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    Text(store.t("debugLogsUploadBtn"), fontSize = PebbleFont.secondary)
                }
                OutlinedButton(
                    onClick = {
                        val fmt = SimpleDateFormat("HH:mm:ss.SSS", Locale.US)
                        val text = entries.joinToString("\n") { e ->
                            val ts = fmt.format(Date(e.ts))
                            val src = formatDiagSource(store, e)
                            val fieldStr = e.fields?.entries?.sortedBy { it.key }
                                ?.joinToString(" ") { "${it.key}=${it.value}" }
                                .orEmpty()
                            val suffix = if (fieldStr.isNotEmpty()) " $fieldStr" else ""
                            "[$ts] [${e.level.uppercase()}] [$src] [${e.category}] ${e.message}$suffix"
                        }
                        copyToClipboard(context, text)
                        notice = store.t("debugLogsCopied")
                    },
                    enabled = entries.isNotEmpty(),
                ) {
                    Text(store.t("debugLogsCopy"), fontSize = PebbleFont.secondary)
                }
                TextButton(
                    onClick = {
                        scope.launch {
                            loading = true
                            notice = ""
                            runCatching { store.clearDebugLogs() }
                            entries = emptyList()
                            loading = false
                        }
                    },
                    enabled = !loading,
                ) {
                    Text(store.t("debugLogsClear"), color = p.danger, fontSize = PebbleFont.secondary)
                }
            }

            if (notice.isNotEmpty()) {
                Text(notice, color = p.text2, fontSize = PebbleFont.caption)
            }
            if (errorMsg.isNotEmpty()) {
                Text(errorMsg, color = p.danger, fontSize = PebbleFont.caption)
            }

            CardDivider()

            if (loading && entries.isEmpty()) {
                Row(
                    modifier = Modifier.padding(vertical = 12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    CircularProgressIndicator(strokeWidth = 2.dp)
                    Text(store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
                }
            } else if (entries.isEmpty()) {
                Text(store.t("debugLogsEmpty"), color = p.mute, fontSize = PebbleFont.secondary)
            } else {
                val fmt = remember { SimpleDateFormat("HH:mm:ss.SSS", Locale.US) }
                LazyColumn(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    items(entries.asReversed(), key = { "${it.seq}-${it.ts}-${it.category}" }) { entry ->
                        Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Text(
                                    fmt.format(Date(entry.ts)),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = MonoFont,
                                )
                                TagPill(text = formatDiagSource(store, entry), bg = p.s2, fg = p.text2)
                                val lvlBg = when (entry.level.lowercase()) {
                                    "error" -> p.danger.copy(alpha = 0.16f)
                                    "warn" -> p.busy.copy(alpha = 0.18f)
                                    else -> p.s2
                                }
                                val lvlFg = when (entry.level.lowercase()) {
                                    "error" -> p.danger
                                    "warn" -> p.busyInk
                                    else -> p.text2
                                }
                                TagPill(text = entry.level.uppercase(), bg = lvlBg, fg = lvlFg)
                                Text(
                                    entry.category,
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = MonoFont,
                                )
                            }
                            Text(
                                entry.message,
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                            )
                            val fieldStr = entry.fields?.entries?.sortedBy { it.key }
                                ?.joinToString("  ") { "${it.key}=${it.value}" }
                                .orEmpty()
                            if (fieldStr.isNotEmpty()) {
                                Text(
                                    fieldStr,
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = MonoFont,
                                )
                            }
                            CardDivider()
                        }
                    }
                }
            }
        }
    }
}

private fun formatDiagSource(store: PebbleStore, entry: DiagLogEntry): String {
    val base = when (entry.source.lowercase()) {
        "hub" -> store.t("debugLogsSrcHub")
        "node" -> store.t("debugLogsSrcNode")
        "ios" -> store.t("debugLogsSrcIOS")
        "ipados" -> store.t("debugLogsSrcIPadOS")
        "macos" -> store.t("debugLogsSrcMacOS")
        "android" -> store.t("debugLogsSrcAndroid")
        "web" -> store.t("debugLogsSrcWeb")
        else -> entry.source
    }
    val name = entry.sourceName?.trim().orEmpty()
    return if (name.isNotEmpty() && !name.equals(entry.source, ignoreCase = true)) "$base·$name" else base
}
