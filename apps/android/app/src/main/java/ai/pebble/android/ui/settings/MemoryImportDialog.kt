package ai.pebble.android.ui.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.MemoryImportCommitResp
import ai.pebble.android.data.MemoryImportPreviewResp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun MemoryImportDialog(
    store: PebbleStore,
    onDismiss: () -> Unit,
    onMutated: suspend () -> Unit,
    onToast: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val context = LocalContext.current

    var step by remember { mutableIntStateOf(1) }
    var source by remember { mutableStateOf("chatgpt") }
    var strategy by remember { mutableStateOf("append") }
    var raw by remember { mutableStateOf("") }
    var preview by remember { mutableStateOf<MemoryImportPreviewResp?>(null) }
    var commitRes by remember { mutableStateOf<MemoryImportCommitResp?>(null) }
    var busy by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf("") }

    val steps = listOf(
        1 to store.t("memImportStep1"),
        2 to store.t("memImportStep2"),
        3 to store.t("memImportStep3"),
    )
    val sources = listOf(
        "chatgpt" to store.t("memImportSourceChatgpt"),
        "claude" to store.t("memImportSourceClaude"),
        "gemini" to store.t("memImportSourceGemini"),
        "other" to store.t("memImportSourceOther"),
    )
    val strategies = listOf(
        "append" to store.t("memImportStrategyAppend"),
        "merge" to store.t("memImportStrategyMerge"),
    )

    AlertDialog(
        onDismissRequest = { if (!busy) onDismiss() },
        containerColor = p.card,
        title = {
            Text(
                text = store.t("memImportTitle"),
                color = p.text,
                fontSize = PebbleFont.title,
                fontWeight = FontWeight.SemiBold,
            )
        },
        text = {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 460.dp)
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    steps.forEachIndexed { idx, (num, label) ->
                        SegmentedButton(
                            selected = step == num,
                            onClick = {
                                if (num != 3 || preview != null || commitRes != null) {
                                    step = num
                                }
                            },
                            shape = SegmentedButtonDefaults.itemShape(idx, steps.size),
                            label = {
                                Text(
                                    label,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            },
                        )
                    }
                }

                Text(
                    text = store.t("memImportSafetyNote"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                )

                when (step) {
                    1 -> {
                        Text(
                            text = store.t("memImportPromptTemplate"),
                            color = p.text,
                            fontSize = PebbleFont.caption,
                            fontFamily = MonoFont,
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .background(p.s1)
                                .padding(10.dp),
                        )
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Button(
                                onClick = {
                                    copyToClipboard(context, store.t("memImportPromptTemplate"))
                                    onToast(store.t("memImportPromptCopied"))
                                },
                                colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                            ) {
                                Text(store.t("memImportCopyPrompt"), fontSize = PebbleFont.secondary)
                            }
                            OutlinedButton(onClick = { step = 2 }) {
                                Text(store.t("memImportNextBtn"), fontSize = PebbleFont.secondary)
                            }
                        }
                    }

                    2 -> {
                        SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                            sources.forEachIndexed { idx, (value, label) ->
                                SegmentedButton(
                                    selected = source == value,
                                    onClick = { source = value },
                                    shape = SegmentedButtonDefaults.itemShape(idx, sources.size),
                                    label = {
                                        Text(
                                            label,
                                            fontSize = PebbleFont.caption,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    },
                                )
                            }
                        }
                        SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                            strategies.forEachIndexed { idx, (value, label) ->
                                SegmentedButton(
                                    selected = strategy == value,
                                    onClick = { strategy = value },
                                    shape = SegmentedButtonDefaults.itemShape(idx, strategies.size),
                                    label = {
                                        Text(
                                            label,
                                            fontSize = PebbleFont.caption,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    },
                                )
                            }
                        }
                        Text(
                            text = store.t(if (strategy == "append") "memImportStrategyAppendDesc" else "memImportStrategyMergeDesc"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                        OutlinedTextField(
                            value = raw,
                            onValueChange = { raw = it; err = "" },
                            label = { Text(store.t("memImportPasteLabel")) },
                            placeholder = { Text(store.t("memImportPastePh")) },
                            minLines = 5,
                            maxLines = 10,
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }

                    else -> {
                        preview?.counts?.let { counts ->
                            Text(
                                text = store.t(
                                    "memImportSummary",
                                    mapOf(
                                        "parsed" to counts.parsed,
                                        "add" to counts.add,
                                        "duplicate" to counts.duplicate,
                                        "blocked" to counts.blocked,
                                    ),
                                ),
                                color = p.text2,
                                fontSize = PebbleFont.secondary,
                            )
                        }
                        if (commitRes?.fallbackUsed == true) {
                            Text(
                                text = store.t("memImportFallbackHint"),
                                color = p.danger,
                                fontSize = PebbleFont.secondary,
                            )
                        }
                        commitRes?.let { c ->
                            Text(
                                text = store.t(
                                    "memImportCommitted",
                                    mapOf("imported" to c.imported, "skipped" to c.skipped, "blocked" to c.blocked),
                                ),
                                color = p.sageInk,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                            )
                            if (!c.snapshotId.isNullOrBlank()) {
                                Text(
                                    text = store.t("memImportSnapshotLabel", mapOf("id" to c.snapshotId)),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = MonoFont,
                                )
                            }
                        }
                        val items = preview?.items.orEmpty()
                        if (items.isEmpty()) {
                            Text(store.t("memImportNoItemsToImport"), color = p.mute, fontSize = PebbleFont.secondary)
                        } else {
                            items.forEach { it ->
                                val statusColor = when (it.action) {
                                    "add" -> p.sageInk
                                    "blocked" -> p.danger
                                    else -> p.mute
                                }
                                val statusKey = when (it.action) {
                                    "add" -> "memImportStatusAdd"
                                    "blocked" -> "memImportStatusBlocked"
                                    else -> "memImportStatusDuplicate"
                                }
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(PebbleDimens.rowShape)
                                        .background(p.s1)
                                        .padding(8.dp),
                                    verticalArrangement = Arrangement.spacedBy(2.dp),
                                ) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        Text(
                                            text = "[${localizedMemoryKind(it.kind, store)}] ${it.title}",
                                            color = p.text,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.SemiBold,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f),
                                        )
                                        val suffix = if (it.action == "blocked" && !it.secretKind.isNullOrBlank()) " (${it.secretKind})" else ""
                                        Text(
                                            text = store.t(statusKey) + suffix,
                                            color = statusColor,
                                            fontSize = PebbleFont.caption,
                                        )
                                    }
                                    Text(
                                        text = if (it.action == "blocked") store.t("memImportBlockedHint") else it.text,
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                }

                if (err.isNotEmpty()) {
                    Text(err, color = p.danger, fontSize = PebbleFont.secondary)
                }
            }
        },
        dismissButton = {
            if (step == 2) {
                TextButton(onClick = { step = 1 }, enabled = !busy) {
                    Text(store.t("memImportBackBtn"))
                }
            } else if (step == 3 && commitRes == null) {
                TextButton(onClick = { step = 2 }, enabled = !busy) {
                    Text(store.t("memImportBackBtn"))
                }
            } else if (step == 3 && !commitRes?.snapshotId.isNullOrBlank()) {
                TextButton(
                    enabled = !busy,
                    onClick = {
                        val snapId = commitRes?.snapshotId.orEmpty()
                        busy = true
                        err = ""
                        scope.launch {
                            try {
                                val res = store.rollbackMemoryImport(snapId)
                                commitRes = null
                                preview = null
                                step = 2
                                onToast(store.t("memImportRolledBack", mapOf("removed" to res.removed)))
                                onMutated()
                            } catch (e: Throwable) {
                                err = errText(e, store.t("opFailed"))
                            } finally {
                                busy = false
                            }
                        }
                    },
                ) {
                    Text(store.t("memImportRollbackBtn"))
                }
            } else {
                TextButton(onClick = onDismiss, enabled = !busy) {
                    Text(store.t("close"))
                }
            }
        },
        confirmButton = {
            if (step == 2) {
                Button(
                    enabled = !busy,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    onClick = {
                        val trimmed = raw.trim()
                        if (trimmed.isEmpty()) {
                            err = store.t("memImportEmptyErr")
                            return@Button
                        }
                        busy = true
                        err = ""
                        commitRes = null
                        scope.launch {
                            try {
                                preview = store.previewMemoryImport(trimmed, source, strategy, scope = "global")
                                step = 3
                            } catch (e: Throwable) {
                                err = errText(e, store.t("opFailed"))
                            } finally {
                                busy = false
                            }
                        }
                    },
                ) {
                    Text(store.t("memImportPreviewBtn"))
                }
            } else if (step == 3 && commitRes == null) {
                Button(
                    enabled = !busy && (preview?.counts?.add ?: 0) > 0,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    onClick = {
                        busy = true
                        err = ""
                        scope.launch {
                            try {
                                val res = store.commitMemoryImport(raw.trim(), source, strategy, scope = "global")
                                commitRes = res
                                onToast(
                                    store.t(
                                        "memImportCommitted",
                                        mapOf("imported" to res.imported, "skipped" to res.skipped, "blocked" to res.blocked),
                                    ),
                                )
                                onMutated()
                            } catch (e: Throwable) {
                                err = errText(e, store.t("opFailed"))
                            } finally {
                                busy = false
                            }
                        }
                    },
                ) {
                    Text(store.t("memImportCommitBtn"))
                }
            } else if (step == 3 && commitRes != null) {
                Button(
                    onClick = onDismiss,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    Text(store.t("memImportDoneBtn"))
                }
            }
        },
    )
}
