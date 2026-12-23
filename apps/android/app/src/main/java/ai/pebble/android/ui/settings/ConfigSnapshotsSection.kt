package ai.pebble.android.ui.settings

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmAlertDialog
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable

@Serializable
private data class ConfigSnapshotEntryDto(
    val rev: String = "",
    val shortRev: String = "",
    val timestamp: String = "",
    val subject: String = "",
    val trigger: String = "",
    val actor: String = "",
    val contentHash: String = "",
    val files: List<String> = emptyList(),
)

@Serializable
private data class ConfigSnapshotStatusDto(
    val enabled: Boolean = false,
    val repoDir: String = "",
    val items: List<ConfigSnapshotEntryDto> = emptyList(),
)

@Serializable
private data class ConfigSnapshotBotDiffDto(
    val id: String = "",
    val changes: List<String> = emptyList(),
)

@Serializable
private data class ConfigSnapshotDiffDto(
    val rev: String = "",
    val shortRev: String = "",
    val timestamp: String = "",
    val subject: String = "",
    val hasChanges: Boolean = false,
    val settingsChanged: Boolean = false,
    val meshScheduleChanged: Boolean = false,
    val projectsChanged: Boolean = false,
    val botsAdded: List<String> = emptyList(),
    val botsRemoved: List<String> = emptyList(),
    val botsChanged: List<ConfigSnapshotBotDiffDto> = emptyList(),
    val unifiedDiff: String = "",
)

@Serializable
private data class ConfigSnapshotCreateDto(
    val ok: Boolean = false,
    val created: Boolean = false,
    val snapshot: ConfigSnapshotEntryDto? = null,
)

@Serializable
private data class ConfigRollbackResultDto(
    val applied: Boolean = false,
    val dryRun: Boolean = false,
    val rev: String = "",
    val shortRev: String = "",
    val changed: Boolean = false,
)

@OptIn(ExperimentalLayoutApi::class, ExperimentalMaterial3Api::class)
@Composable
fun ConfigSnapshotsSection(store: PebbleStore) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var enabled by remember { mutableStateOf<Boolean?>(null) }
    var items by remember { mutableStateOf<List<ConfigSnapshotEntryDto>>(emptyList()) }
    var loading by remember { mutableStateOf(false) }
    var loadFailed by remember { mutableStateOf(false) }
    var creating by remember { mutableStateOf(false) }
    var rollingRev by remember { mutableStateOf<String?>(null) }

    var diffTarget by remember { mutableStateOf<ConfigSnapshotEntryDto?>(null) }
    var diffLoading by remember { mutableStateOf(false) }
    var diffError by remember { mutableStateOf("") }
    var diffData by remember { mutableStateOf<ConfigSnapshotDiffDto?>(null) }
    var confirmItem by remember { mutableStateOf<ConfirmItem?>(null) }

    suspend fun reload() {
        if (!store.isConnected) return
        loading = true
        loadFailed = false
        try {
            val resp = store.api.call<ConfigSnapshotStatusDto>("/api/config/snapshots?limit=20")
            enabled = resp.enabled
            items = resp.items
        } catch (_: Throwable) {
            loadFailed = true
        } finally {
            loading = false
        }
    }

    suspend fun executeRollback(item: ConfigSnapshotEntryDto) {
        rollingRev = item.rev
        try {
            val enc = URLEncoder.encode(item.rev, StandardCharsets.UTF_8.name())
            val resp = store.api.call<ConfigRollbackResultDto>(
                path = "/api/config/snapshots/$enc/rollback",
                method = "POST",
                body = mapOf("dryRun" to false),
            )
            val revLabel = resp.shortRev.ifBlank { item.shortRev }
            if (resp.changed) {
                store.showToast(store.t("cfgSnapRollbackSuccess", mapOf("rev" to revLabel)))
            } else {
                store.showToast(store.t("cfgSnapRollbackUnchanged", mapOf("rev" to revLabel)))
            }
            diffTarget = null
            reload()
            runCatching { store.loadSettings(fresh = true) }
            runCatching { store.refreshBots() }
        } catch (_: Throwable) {
            store.showToast(store.t("cfgSnapRollbackFailed"))
        } finally {
            rollingRev = null
        }
    }

    fun requestRollback(item: ConfigSnapshotEntryDto) {
        confirmItem = ConfirmItem(
            title = store.t("cfgSnapRollbackConfirmTitle"),
            message = store.t("cfgSnapRollbackConfirmMsg", mapOf("rev" to item.shortRev)),
            destructive = true,
            onConfirm = { scope.launch { executeRollback(item) } },
        )
    }

    fun openDiff(item: ConfigSnapshotEntryDto) {
        diffTarget = item
        diffLoading = true
        diffError = ""
        diffData = null
        scope.launch {
            try {
                val enc = URLEncoder.encode(item.rev, StandardCharsets.UTF_8.name())
                val resp = store.api.call<ConfigSnapshotDiffDto>("/api/config/snapshots/$enc/diff")
                diffData = resp
            } catch (_: Throwable) {
                diffError = store.t("cfgSnapDiffFailed")
            } finally {
                diffLoading = false
            }
        }
    }

    LaunchedEffect(store.isConnected) {
        reload()
    }

    ConfirmAlertDialog(item = confirmItem, onDismiss = { confirmItem = null })

    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        SectionHeader(store.t("cfgSnapTitle"))
        Row(horizontalArrangement = Arrangement.spacedBy(2.dp)) {
            TextButton(
                onClick = {
                    scope.launch {
                        creating = true
                        try {
                            val resp = store.api.call<ConfigSnapshotCreateDto>(
                                path = "/api/config/snapshots",
                                method = "POST",
                                body = mapOf("note" to ""),
                            )
                            if (resp.created) {
                                store.showToast(store.t("cfgSnapCreated", mapOf("rev" to (resp.snapshot?.shortRev ?: ""))))
                            } else {
                                store.showToast(store.t("cfgSnapNoChanges"))
                            }
                            reload()
                        } catch (_: Throwable) {
                            store.showToast(store.t("cfgSnapCreateFailed"))
                        } finally {
                            creating = false
                        }
                    }
                },
                enabled = !creating && !loading && enabled != false,
                contentPadding = PaddingValues(horizontal = 8.dp),
            ) {
                Text(
                    text = store.t(if (creating) "cfgSnapCreating" else "cfgSnapCreateBtn"),
                    color = p.accent,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
            }
            TextButton(
                onClick = { scope.launch { reload() } },
                enabled = !loading,
                contentPadding = PaddingValues(horizontal = 8.dp),
            ) {
                Text(
                    text = store.t("cfgSnapRefreshBtn"),
                    color = p.accent,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
            }
        }
    }

    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            when {
                loadFailed -> Text(store.t("cfgSnapLoadFailed"), color = p.danger, fontSize = PebbleFont.secondary)
                enabled == false -> Text(store.t("cfgSnapDisabled"), color = p.mute, fontSize = PebbleFont.secondary)
                items.isEmpty() -> Text(
                    text = store.t(if (loading) "loading" else "cfgSnapEmpty"),
                    color = p.mute,
                    fontSize = PebbleFont.secondary,
                )
                else -> {
                    items.forEachIndexed { idx, item ->
                        if (idx > 0) CardDivider()
                        val trigLabel = when (item.trigger) {
                            "manual", "auto", "rollback", "startup" -> store.t("cfgSnapTrigger_${item.trigger}")
                            else -> item.trigger
                        }
                        val metaParts = buildList {
                            if (item.timestamp.isNotBlank()) add(formatCheckedAt(item.timestamp))
                            if (item.actor.isNotBlank()) add(item.actor)
                            if (item.files.isNotEmpty()) add(store.t("cfgSnapFilesCount", mapOf("count" to item.files.size)))
                        }
                        val isRolling = rollingRev == item.rev
                        Column(
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                TagPill(text = item.shortRev, bg = p.s2, fg = p.text2)
                                if (trigLabel.isNotBlank()) {
                                    TagPill(text = trigLabel, bg = p.s1, fg = p.text2)
                                }
                                Text(
                                    text = item.subject,
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            if (metaParts.isNotEmpty()) {
                                Text(
                                    text = metaParts.joinToString(" · "),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                OutlinedButton(
                                    onClick = { openDiff(item) },
                                    enabled = !isRolling,
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                                ) {
                                    Text(store.t("cfgSnapDiffBtn"), fontSize = PebbleFont.caption)
                                }
                                OutlinedButton(
                                    onClick = { requestRollback(item) },
                                    enabled = rollingRev == null,
                                    colors = ButtonDefaults.outlinedButtonColors(contentColor = p.danger),
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                                ) {
                                    Text(
                                        text = store.t(if (isRolling) "cfgSnapRollingBack" else "cfgSnapRollbackBtn"),
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    SectionFooter(store.t("cfgSnapDesc"))

    val target = diffTarget
    if (target != null) {
        ModalBottomSheet(
            onDismissRequest = { diffTarget = null },
            containerColor = p.card,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = 16.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(
                    text = store.t("cfgSnapDiffTitle", mapOf("rev" to target.shortRev)),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
                when {
                    diffLoading -> Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                        Text(store.t("cfgSnapDiffLoading"), color = p.mute, fontSize = PebbleFont.secondary)
                    }
                    diffError.isNotEmpty() -> Text(diffError, color = p.danger, fontSize = PebbleFont.secondary)
                    diffData != null && !diffData!!.hasChanges -> Text(
                        text = store.t("cfgSnapDiffNoChanges"),
                        color = p.mute,
                        fontSize = PebbleFont.secondary,
                    )
                    diffData != null -> {
                        val d = diffData!!
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            if (d.settingsChanged) TagPill(store.t("cfgSnapDiffSettings"), bg = p.s2, fg = p.text2)
                            if (d.meshScheduleChanged) TagPill(store.t("cfgSnapDiffMesh"), bg = p.s2, fg = p.text2)
                            if (d.projectsChanged) TagPill(store.t("cfgSnapDiffProjects"), bg = p.s2, fg = p.text2)
                        }
                        if (d.botsAdded.isNotEmpty()) {
                            Text(
                                text = store.t("cfgSnapDiffBotsAdded", mapOf("ids" to d.botsAdded.joinToString(", "))),
                                color = p.sageInk,
                                fontSize = PebbleFont.caption,
                            )
                        }
                        if (d.botsRemoved.isNotEmpty()) {
                            Text(
                                text = store.t("cfgSnapDiffBotsRemoved", mapOf("ids" to d.botsRemoved.joinToString(", "))),
                                color = p.danger,
                                fontSize = PebbleFont.caption,
                            )
                        }
                        if (d.botsChanged.isNotEmpty()) {
                            Text(
                                text = store.t("cfgSnapDiffBotsChanged", mapOf("ids" to d.botsChanged.joinToString(", ") { it.id })),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                            )
                        }
                        if (d.unifiedDiff.isNotBlank()) {
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .background(p.s1)
                                    .horizontalScroll(rememberScrollState())
                                    .padding(10.dp),
                                verticalArrangement = Arrangement.spacedBy(1.dp),
                            ) {
                                d.unifiedDiff.lines().forEach { line ->
                                    val color = when {
                                        line.startsWith("+++") || line.startsWith("---") || line.startsWith("diff ") || line.startsWith("index ") -> p.mute
                                        line.startsWith("@@") -> p.accent
                                        line.startsWith("+") -> p.sageInk
                                        line.startsWith("-") -> p.danger
                                        else -> p.text2
                                    }
                                    Text(
                                        text = line.ifEmpty { " " },
                                        color = color,
                                        fontSize = PebbleFont.caption,
                                        fontFamily = MonoFont,
                                    )
                                }
                            }
                        }
                        Button(
                            onClick = { requestRollback(target) },
                            enabled = rollingRev == null,
                            colors = ButtonDefaults.buttonColors(containerColor = p.danger, contentColor = p.onAccent),
                            shape = PebbleDimens.rowShape,
                            modifier = Modifier.fillMaxWidth().padding(bottom = 16.dp),
                        ) {
                            Text(
                                text = store.t(if (rollingRev == target.rev) "cfgSnapRollingBack" else "cfgSnapRollbackBtn"),
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                    }
                }
            }
        }
    }
}
