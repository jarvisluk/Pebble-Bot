package ai.pebble.android.ui.settings
import ai.pebble.android.data.ClientDiagnosticsLogger; import ai.pebble.android.data.DiagLogEntry; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.clearDebugLogs; import ai.pebble.android.data.fetchDebugLogs; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.TagPill; import ai.pebble.android.ui.theme.copyToClipboard; import androidx.compose.foundation.horizontalScroll; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxHeight; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.lazy.LazyColumn; import androidx.compose.foundation.lazy.items; import androidx.compose.foundation.rememberScrollState; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.FilterChip; import androidx.compose.material3.ModalBottomSheet; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.unit.dp; import kotlinx.coroutines.launch; import java.util.TimeZone
internal fun formatDiagTime(ts: Long): String {
    val offsetMs = TimeZone.getDefault().getOffset(ts).toLong()
    val dayMs = Math.floorMod(ts + offsetMs, 86_400_000L).toInt()
    val h = dayMs / 3_600_000
    val rem1 = dayMs - h * 3_600_000
    val m = rem1 / 60_000
    val rem2 = rem1 - m * 60_000
    val s = rem2 / 1_000
    val ms = rem2 - s * 1_000
    val chars = CharArray(12)
    chars[0] = ((h / 10) + '0'.code).toChar()
    chars[1] = ((h % 10) + '0'.code).toChar()
    chars[2] = ':'
    chars[3] = ((m / 10) + '0'.code).toChar()
    chars[4] = ((m % 10) + '0'.code).toChar()
    chars[5] = ':'
    chars[6] = ((s / 10) + '0'.code).toChar()
    chars[7] = ((s % 10) + '0'.code).toChar()
    chars[8] = '.'
    chars[9] = ((ms / 100) + '0'.code).toChar()
    chars[10] = (((ms / 10) % 10) + '0'.code).toChar()
    chars[11] = ((ms % 10) + '0'.code).toChar()
    return String(chars)
}
internal fun filterLocalDiagEntries(
    all: List<DiagLogEntry>,
    sourceFilter: String,
    levelFilter: String,
    searchQuery: String,
    limit: Int = 250,
): List<DiagLogEntry> {
    if (limit <= 0 || all.isEmpty()) return emptyList()
    val q = searchQuery.trim()
    val anySource = sourceFilter == "all"
    val anyLevel = levelFilter == "all"
    val rev = ArrayList<DiagLogEntry>(minOf(all.size, limit))
    for (i in all.size - 1 downTo 0) {
        val e = all[i]
        if ((anySource || e.source.equals(sourceFilter, ignoreCase = true)) &&
            (anyLevel || e.level.equals(levelFilter, ignoreCase = true)) &&
            (q.isEmpty() ||
                e.message.contains(q, ignoreCase = true) ||
                e.category.contains(q, ignoreCase = true) ||
                e.source.contains(q, ignoreCase = true) ||
                e.fields?.values?.any { it.contains(q, ignoreCase = true) } == true)
        ) {
            rev.add(e)
            if (rev.size >= limit) break
        }
    }
    rev.reverse()
    return rev
}
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class) @Composable
fun DiagnosticsLogsSheet(store: PebbleStore, initialSourceId: String? = null, onDismiss: () -> Unit) {
    val p = LocalPalette.current; val context = LocalContext.current; val scope = rememberCoroutineScope(); var entries by remember { mutableStateOf<List<DiagLogEntry>>(emptyList()) }; var loading by remember { mutableStateOf(false) }; var uploading by remember { mutableStateOf(false) }; var sourceFilter by remember { mutableStateOf("all") }; var levelFilter by remember { mutableStateOf("all") }; var searchQuery by remember { mutableStateOf("") }; var notice by remember { mutableStateOf("") }; var errorMsg by remember { mutableStateOf("") }
    fun filterLocalEntries(): List<DiagLogEntry> =
        filterLocalDiagEntries(ClientDiagnosticsLogger.localEntries(), sourceFilter, levelFilter, searchQuery, limit = 250)
    val canSyncDebugLogs = store.isConnected && store.supports("debug.logs")
    suspend fun loadLogs() {
        loading = true
        errorMsg = ""
        if (!canSyncDebugLogs) {
            entries = filterLocalEntries()
            loading = false
            return
        }
        try {
            val res = store.fetchDebugLogs(source = sourceFilter, level = levelFilter, query = searchQuery, limit = 250, sourceId = initialSourceId)
            entries = res.entries
        } catch (t: Throwable) {
            errorMsg = t.message?.takeIf { it.isNotBlank() } ?: store.t("connFailed")
            entries = filterLocalEntries()
        } finally {
            loading = false
        }
    }
    LaunchedEffect(sourceFilter, levelFilter, searchQuery, initialSourceId) { loadLogs() }; val sources = remember(store.resolvedLang) { listOf("all" to store.t("debugLogsSourceAll"), "peer" to store.t("debugLogsSrcHub"), "node" to store.t("debugLogsSrcNode"), "ios" to store.t("debugLogsSrcIOS"), "ipados" to store.t("debugLogsSrcIPadOS"), "macos" to store.t("debugLogsSrcMacOS"), "android" to store.t("debugLogsSrcAndroid"), "web" to store.t("debugLogsSrcWeb")) }; val levels = remember(store.resolvedLang) { listOf("all" to store.t("debugLogsLevelAll"), "debug" to "DEBUG", "info" to "INFO", "warn" to "WARN", "error" to "ERROR") }
    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true), containerColor = p.card) {
        Column(modifier = Modifier .fillMaxWidth() .fillMaxHeight(0.88f) .imePadding() .padding(horizontal = 16.dp) .padding(bottom = 16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Text(store.t("debugLogsTitle"), color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f)); TextButton(onClick = onDismiss) { Text(store.t("close"), fontSize = PebbleFont.secondary) } }
            OutlinedTextField(value = searchQuery, onValueChange = { searchQuery = it }, singleLine = true, placeholder = { Text(store.t("debugLogsSearchPh"), fontSize = PebbleFont.secondary) }, modifier = Modifier.fillMaxWidth())
            Row(modifier = Modifier .fillMaxWidth() .horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) { sources.forEach { (key, label) -> FilterChip(selected = sourceFilter == key, onClick = { sourceFilter = key }, label = { Text(label, fontSize = PebbleFont.caption) }) } }
            Row(modifier = Modifier .fillMaxWidth() .horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) { levels.forEach { (key, label) -> FilterChip(selected = levelFilter == key, onClick = { levelFilter = key }, label = { Text(label, fontSize = PebbleFont.caption) }) } }
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                OutlinedButton(onClick = { scope.launch { loadLogs() } }, enabled = !loading) { Text(store.t("debugLogsRefresh"), fontSize = PebbleFont.secondary) }
                Button(onClick = { scope.launch { uploading = true; notice = ""; val n = ClientDiagnosticsLogger.flushNow(includeRecentIfEmpty = true); notice = store.t("debugLogsUploaded", mapOf("n" to n)); uploading = false; loadLogs() } }, enabled = canSyncDebugLogs && !uploading, colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent)) { Text(store.t("debugLogsUploadBtn"), fontSize = PebbleFont.secondary) }
                OutlinedButton(
                    onClick = {
                        val text = entries.joinToString("\n") { e -> val ts = formatDiagTime(e.ts)
                            val src = formatDiagSource(store, e)
                            val fieldStr = e.fields?.entries?.sortedBy { it.key }
                                ?.joinToString(" ") { "${it.key}=${it.value}" }
                                .orEmpty()
                            val suffix = if (fieldStr.isNotEmpty()) " $fieldStr" else ""
                            "[$ts] [${e.level.uppercase()}] [$src] [${e.category}] ${e.message}$suffix"
                        }
                        copyToClipboard(context, text); notice = store.t("debugLogsCopied")
                    },
                    enabled = entries.isNotEmpty(),
                ) { Text(store.t("debugLogsCopy"), fontSize = PebbleFont.secondary) }
                TextButton(onClick = { scope.launch { loading = true; notice = ""; if (canSyncDebugLogs) { runCatching { store.clearDebugLogs() } } else { ClientDiagnosticsLogger.clearLocal() }; entries = emptyList(); loading = false } }, enabled = !loading && (canSyncDebugLogs || entries.isNotEmpty())) { Text(store.t("debugLogsClear"), color = if (!loading && (canSyncDebugLogs || entries.isNotEmpty())) p.danger else p.danger.copy(alpha = 0.38f), fontSize = PebbleFont.secondary) }
            }
            if (notice.isNotEmpty()) { Text(notice, color = p.text2, fontSize = PebbleFont.caption) }; if (errorMsg.isNotEmpty()) { Text(errorMsg, color = p.danger, fontSize = PebbleFont.caption) }; CardDivider()
            if (loading && entries.isEmpty()) { Row(modifier = Modifier.padding(vertical = 12.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { CircularProgressIndicator(strokeWidth = 2.dp); Text(store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary) } } else if (entries.isEmpty()) { Text(store.t("debugLogsEmpty"), color = p.mute, fontSize = PebbleFont.secondary) } else { Unit;
                val reversedEntries = remember(entries) { entries.asReversed() }
                LazyColumn(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(8.dp)) { Unit;
                    items(reversedEntries, key = { "${it.seq}-${it.ts}-${it.category}" }, contentType = { "log" }) { entry ->
                        val tsText = remember(entry.ts) { formatDiagTime(entry.ts) }
                        val fieldStr = remember(entry.fields) {
                            entry.fields?.entries?.sortedBy { it.key }
                                ?.joinToString("  ") { "${it.key}=${it.value}" }
                                .orEmpty()
                        }
                        val isError = entry.level.equals("error", ignoreCase = true)
                        val isWarn = !isError && entry.level.equals("warn", ignoreCase = true)
                        Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                Text(tsText, color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont); TagPill(text = formatDiagSource(store, entry), bg = p.s2, fg = p.text2)
                                val lvlBg = when {
                                    isError -> p.danger.copy(alpha = 0.16f)
                                    isWarn -> p.busy.copy(alpha = 0.18f)
                                    else -> p.s2
                                }
                                val lvlFg = when {
                                    isError -> p.danger
                                    isWarn -> p.busyInk
                                    else -> p.text2
                                }
                                TagPill(text = entry.level.uppercase(), bg = lvlBg, fg = lvlFg); Text(entry.category, color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                            }
                            Text(entry.message, color = p.text, fontSize = PebbleFont.secondary)
                            if (fieldStr.isNotEmpty()) { Text(fieldStr, color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont) }; CardDivider()
                        }
                    }
                }
            }
        }
    }
}
private fun formatDiagSource(store: PebbleStore, entry: DiagLogEntry): String {
    val base = when (entry.source.lowercase()) {
        "peer", "hub" -> store.t("debugLogsSrcHub"); "node" -> store.t("debugLogsSrcNode"); "ios" -> store.t("debugLogsSrcIOS"); "ipados" -> store.t("debugLogsSrcIPadOS"); "macos" -> store.t("debugLogsSrcMacOS"); "android" -> store.t("debugLogsSrcAndroid")
        "web" -> store.t("debugLogsSrcWeb")
        else -> entry.source
    }
    val name = entry.sourceName?.trim().orEmpty(); return if (name.isNotEmpty() && !name.equals(entry.source, ignoreCase = true)) "$base·$name" else base
}
