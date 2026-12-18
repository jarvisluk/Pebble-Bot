package ai.pebble.android.ui.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.WakeupWaitTarget
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.launch
import java.time.Instant

private data class WakeupCandidate(
    val key: String,
    val kind: String,
    val id: String,
    val label: String,
    val botId: String,
    val badge: String,
    val active: Boolean,
)

private val DELAY_PRESETS_MIN = listOf(5, 15, 30, 60, 120)
private val TIMEOUT_PRESETS_MIN = listOf<Int?>(null, 10, 30, 60, 120)

private fun formatMinutesChip(minutes: Int): String =
    if (minutes >= 60 && minutes % 60 == 0) "${minutes / 60}h" else "${minutes}m"

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun WakeupSheet(
    store: PebbleStore,
    targetKind: String,
    targetId: String,
    pal: BotAccent,
    initialPrompt: String = "",
    onDismiss: () -> Unit,
    onCreated: (() -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    val candidates = remember(store.bots, store.tasks, targetKind, targetId) {
        buildList {
            for (b in store.bots) {
                if (targetKind == "bot" && b.id == targetId) continue
                add(
                    WakeupCandidate(
                        key = "bot:${b.id}",
                        kind = "bot",
                        id = b.id,
                        label = b.displayName,
                        botId = b.id,
                        badge = if (b.isBusy || b.compacting) store.t("processing") else "",
                        active = b.isBusy || b.compacting,
                    ),
                )
            }
            for (b in store.bots) {
                val botTasks = store.tasks[b.id].orEmpty()
                for (tk in botTasks) {
                    if (targetKind == "task" && tk.id == targetId) continue
                    if (!tk.isActive) continue
                    val taskLabel = tk.alias?.trim()?.takeIf { it.isNotEmpty() }?.let {
                        if (it.startsWith("@")) it else "@$it"
                    } ?: tk.displayTitle.ifBlank { tk.id }
                    add(
                        WakeupCandidate(
                            key = "task:${tk.id}",
                            kind = "task",
                            id = tk.id,
                            label = "${b.displayName} · $taskLabel",
                            botId = b.id,
                            badge = tk.status,
                            active = true,
                        ),
                    )
                }
            }
        }
    }

    var mode by remember { mutableStateOf(if (candidates.isNotEmpty()) "dep" else "timer") }
    var selectedKeys by remember { mutableStateOf<Set<String>>(emptySet()) }
    var waitMode by remember { mutableStateOf("all") }
    var timeoutMin by remember { mutableStateOf<Int?>(30) }
    var delayMin by remember { mutableIntStateOf(15) }
    var prompt by remember { mutableStateOf(initialPrompt) }
    var submitting by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf("") }

    val selectedCandidates = remember(candidates, selectedKeys) {
        candidates.filter { it.key in selectedKeys }
    }
    val canSubmit = !submitting && prompt.trim().isNotEmpty() && (mode == "timer" || selectedCandidates.isNotEmpty())

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = p.page,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .navigationBarsPadding()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.Schedule),
                    contentDescription = null,
                    tint = p.text2,
                    modifier = Modifier.size(20.dp),
                )
                Text(
                    text = store.t("wakeupTitle"),
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.SemiBold,
                    modifier = Modifier.weight(1f),
                )
                IconButton(onClick = onDismiss) {
                    Icon(
                        painter = painterResource(PebbleIcons.Close),
                        contentDescription = store.t("close"),
                        tint = p.text2,
                        modifier = Modifier.size(20.dp),
                    )
                }
            }

            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                val modes = listOf("dep" to store.t("wakeupModeDep"), "timer" to store.t("wakeupModeTimer"))
                modes.forEachIndexed { idx, (key, label) ->
                    SegmentedButton(
                        selected = mode == key,
                        onClick = { mode = key; err = "" },
                        shape = SegmentedButtonDefaults.itemShape(index = idx, count = modes.size),
                    ) {
                        Text(text = label, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
            }

            if (mode == "dep") {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        text = store.t("wakeupSelectTargets"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                    )
                    if (candidates.isEmpty()) {
                        Text(
                            text = store.t("wakeupNoTargets"),
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(12.dp))
                                .background(p.card)
                                .padding(horizontal = 12.dp, vertical = 14.dp),
                        )
                    } else {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(14.dp))
                                .background(p.card)
                                .border(0.5.dp, p.s2, RoundedCornerShape(14.dp)),
                        ) {
                            candidates.forEachIndexed { idx, cand ->
                                val checked = cand.key in selectedKeys
                                if (idx > 0) {
                                    HorizontalDivider(color = p.s2)
                                }
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .heightIn(min = 48.dp)
                                        .clickable {
                                            selectedKeys = if (checked) selectedKeys - cand.key else selectedKeys + cand.key
                                        }
                                        .padding(horizontal = 12.dp, vertical = 6.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Checkbox(
                                        checked = checked,
                                        onCheckedChange = null,
                                    )
                                    Text(
                                        text = cand.label,
                                        color = p.text,
                                        fontSize = PebbleFont.body,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f),
                                    )
                                    if (cand.badge.isNotEmpty()) {
                                        TagPill(
                                            text = cand.badge,
                                            bg = if (cand.active) p.busy.copy(alpha = 0.16f) else p.s1,
                                            fg = if (cand.active) p.busyInk else p.text2,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }

                if (selectedCandidates.size > 1) {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(
                            text = store.t("wakeupWaitRule"),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                        )
                        SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                            val rules = listOf("all" to store.t("wakeupWaitAll"), "any" to store.t("wakeupWaitAny"))
                            rules.forEachIndexed { idx, (key, label) ->
                                SegmentedButton(
                                    selected = waitMode == key,
                                    onClick = { waitMode = key },
                                    shape = SegmentedButtonDefaults.itemShape(index = idx, count = rules.size),
                                ) {
                                    Text(text = label, fontSize = PebbleFont.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                    }
                }

                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        text = store.t("wakeupTimeout"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                    )
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        TIMEOUT_PRESETS_MIN.forEach { preset ->
                            val label = if (preset == null) store.t("wakeupTimeoutNone") else formatMinutesChip(preset)
                            FilterChip(
                                selected = timeoutMin == preset,
                                onClick = { timeoutMin = preset },
                                label = { Text(text = label, fontSize = PebbleFont.secondary) },
                            )
                        }
                    }
                }
            } else {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        text = store.t("wakeupDelayLabel"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                    )
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        DELAY_PRESETS_MIN.forEach { preset ->
                            FilterChip(
                                selected = delayMin == preset,
                                onClick = { delayMin = preset },
                                label = { Text(text = formatMinutesChip(preset), fontSize = PebbleFont.secondary) },
                            )
                        }
                    }
                }
            }

            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(
                    text = store.t("wakeupPromptLabel"),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                )
                OutlinedTextField(
                    value = prompt,
                    onValueChange = { prompt = it; if (err.isNotEmpty()) err = "" },
                    placeholder = { Text(store.t("wakeupPromptPlaceholder"), color = p.mute, fontSize = PebbleFont.secondary) },
                    minLines = 2,
                    maxLines = 4,
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            if (err.isNotEmpty()) {
                StatusTextBanner(text = err, error = true)
            }

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(top = 4.dp, bottom = 8.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                TextButton(
                    onClick = onDismiss,
                    enabled = !submitting,
                ) {
                    Text(text = store.t("cancel"), fontSize = PebbleFont.secondary)
                }
                Button(
                    onClick = {
                        val trimmed = prompt.trim()
                        if (trimmed.isEmpty() || submitting) return@Button
                        submitting = true
                        err = ""
                        scope.launch {
                            runCatching {
                                val now = Instant.now()
                                if (mode == "dep") {
                                    val targets = selectedCandidates.map { c ->
                                        WakeupWaitTarget(
                                            kind = c.kind,
                                            id = c.id,
                                            label = c.label,
                                            botId = c.botId,
                                        )
                                    }
                                    val timeoutIso = timeoutMin?.let { m -> now.plusSeconds(m * 60L).toString() }
                                    store.createWakeup(
                                        targetKind = targetKind,
                                        targetId = targetId,
                                        waitTargets = targets,
                                        waitMode = if (targets.size > 1) waitMode else "all",
                                        timeoutAt = timeoutIso,
                                        prompt = trimmed,
                                    )
                                } else {
                                    val fireIso = now.plusSeconds(delayMin * 60L).toString()
                                    store.createWakeup(
                                        targetKind = targetKind,
                                        targetId = targetId,
                                        fireAt = fireIso,
                                        prompt = trimmed,
                                    )
                                }
                            }.onSuccess {
                                onCreated?.invoke()
                                onDismiss()
                            }.onFailure { e ->
                                err = errText(e, store.t("sendFailed"))
                                submitting = false
                            }
                        }
                    },
                    enabled = canSubmit,
                    colors = ButtonDefaults.buttonColors(containerColor = pal.accent, contentColor = pal.onAccent),
                    contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp),
                ) {
                    Text(text = store.t("wakeupConfirm"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                }
            }
        }
    }
}
