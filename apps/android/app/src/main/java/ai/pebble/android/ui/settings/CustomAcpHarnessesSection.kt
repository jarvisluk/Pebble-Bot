package ai.pebble.android.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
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
import ai.pebble.android.data.CustomHarnessConfig
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.data.saveCustomHarnesses
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

private fun isAcpRegexWs(c: Char): Boolean = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000B' || c == '\u000C'

internal fun parseCustomAcpArgs(raw: String): List<String> {
    val n = raw.length
    var s = 0
    var e = n
    while (s < e && raw[s].isWhitespace()) s += 1
    while (e > s && raw[e - 1].isWhitespace()) e -= 1
    if (s >= e) return emptyList()
    val out = ArrayList<String>(4)
    var i = s
    while (i < e) {
        while (i < e && isAcpRegexWs(raw[i])) i += 1
        val tokStart = i
        while (i < e && !isAcpRegexWs(raw[i])) i += 1
        if (i > tokStart) {
            out.add(if (tokStart == 0 && i == n) raw else raw.substring(tokStart, i))
        }
    }
    return out
}

internal fun parseCustomAcpEnv(raw: String): Map<String, String> = buildMap {
    raw.lineSequence().forEach { line ->
        val trimmed = line.trim()
        if (trimmed.isEmpty()) return@forEach
        val eqIdx = trimmed.indexOf('=')
        if (eqIdx <= 0) return@forEach
        val key = trimmed.substring(0, eqIdx).trim()
        val value = trimmed.substring(eqIdx + 1).trim()
        if (key.isNotEmpty()) {
            put(key, value)
        }
    }
}

internal fun formatCustomAcpEnv(env: Map<String, String>): String =
    env.entries.sortedBy { it.key }.joinToString("\n") { (k, v) -> "$k=$v" }

@Composable
internal fun CustomAcpHarnessesSection(
    store: PebbleStore,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val customHarnesses = store.settings?.customHarnesses.orEmpty()
    var showEditor by remember { mutableStateOf(false) }
    var editingTarget by remember { mutableStateOf<CustomHarnessConfig?>(null) }
    var deleteTarget by remember { mutableStateOf<CustomHarnessConfig?>(null) }
    var deleting by remember { mutableStateOf(false) }

    SectionHeader(
        title = store.t("customAcpTitle"),
        trailing = {
            TextButton(
                onClick = {
                    editingTarget = null
                    showEditor = true
                },
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
            ) {
                Text(
                    text = store.t("customAcpAdd"),
                    color = p.accent,
                    fontSize = PebbleFont.secondary,
                )
            }
        },
    )
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (customHarnesses.isEmpty()) {
                Text(
                    text = store.t("customAcpEmpty"),
                    color = p.mute,
                    fontSize = PebbleFont.secondary,
                )
            } else {
                customHarnesses.forEachIndexed { idx, cfg ->
                    if (idx > 0) CardDivider()
                    val cmdLine = (listOf(cfg.command) + cfg.args).joinToString(" ").trim()
                    val subtitle = if (cfg.label.isNotBlank() && cfg.label.trim() != cfg.id) {
                        "${cfg.id} · $cmdLine"
                    } else {
                        cmdLine
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Column(
                            modifier = Modifier.weight(1f),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                Text(
                                    text = cfg.displayLabel,
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f, fill = false),
                                )
                                TagPill(store.t("customAcpBadge"), p.s1, p.text2)
                            }
                            if (subtitle.isNotEmpty()) {
                                Text(
                                    text = subtitle,
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = MonoFont,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        TextButton(
                            onClick = {
                                editingTarget = cfg
                                showEditor = true
                            },
                            contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
                        ) {
                            Text(
                                text = store.t("edit"),
                                color = p.accent,
                                fontSize = PebbleFont.secondary,
                            )
                        }
                        IconButton(
                            onClick = { deleteTarget = cfg },
                            enabled = !deleting,
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.DeleteOutline),
                                contentDescription = store.t("delete"),
                                tint = p.danger,
                            )
                        }
                    }
                }
            }
        }
    }
    SectionFooter(store.t("customAcpHint"))

    if (showEditor) {
        CustomAcpHarnessEditorSheet(
            store = store,
            initial = editingTarget,
            existingList = customHarnesses,
            onDismiss = {
                showEditor = false
                editingTarget = null
            },
            onSavedSuccess = {
                showEditor = false
                editingTarget = null
                onError("")
                onSaved(store.t("customAcpSaved"))
            },
        )
    }

    deleteTarget?.let { target ->
        AlertDialog(
            onDismissRequest = { if (!deleting) deleteTarget = null },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Text(
                    text = store.t("delete"),
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                )
            },
            text = {
                Text(
                    text = store.t("customAcpDeleteConfirm", mapOf("label" to target.displayLabel)),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        deleting = true
                        onError("")
                        onSaved("")
                        val nextList = customHarnesses.filterNot { it.id == target.id }
                        scope.launch {
                            val res = store.saveCustomHarnesses(nextList)
                            deleting = false
                            res.onSuccess {
                                deleteTarget = null
                                onSaved(store.t("customAcpDeleted"))
                            }.onFailure { err ->
                                deleteTarget = null
                                onError(errText(err, store.t("opFailed")))
                            }
                        }
                    },
                    enabled = !deleting,
                    colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                ) {
                    LoadingContent(loading = deleting, color = p.danger) {
                        Text(
                            text = store.t("delete"),
                            fontSize = PebbleFont.body,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            },
            dismissButton = {
                TextButton(
                    onClick = { deleteTarget = null },
                    enabled = !deleting,
                ) {
                    Text(
                        text = store.t("cancel"),
                        color = p.text2,
                        fontSize = PebbleFont.body,
                    )
                }
            },
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun CustomAcpHarnessEditorSheet(
    store: PebbleStore,
    initial: CustomHarnessConfig?,
    existingList: List<CustomHarnessConfig>,
    onDismiss: () -> Unit,
    onSavedSuccess: () -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val isEdit = initial != null

    var id by remember(initial?.id) { mutableStateOf(initial?.id.orEmpty()) }
    var label by remember(initial?.id) { mutableStateOf(initial?.label.orEmpty()) }
    var command by remember(initial?.id) { mutableStateOf(initial?.command.orEmpty()) }
    var argsText by remember(initial?.id) { mutableStateOf(initial?.args?.joinToString(" ").orEmpty()) }
    var envText by remember(initial?.id) { mutableStateOf(formatCustomAcpEnv(initial?.env.orEmpty())) }
    var configDirFlag by remember(initial?.id) { mutableStateOf(initial?.configDirFlag.orEmpty()) }
    var configDir by remember(initial?.id) { mutableStateOf(initial?.configDir.orEmpty()) }
    var submitting by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf("") }

    fun submit() {
        err = ""
        val trimmedId = id.trim()
        val trimmedCommand = command.trim()
        if (trimmedId.isEmpty() || trimmedCommand.isEmpty()) {
            err = store.t("customAcpValidationRequired")
            return
        }
        val nextCfg = CustomHarnessConfig(
            id = trimmedId,
            label = label.trim(),
            command = trimmedCommand,
            args = parseCustomAcpArgs(argsText),
            env = parseCustomAcpEnv(envText),
            configDirFlag = configDirFlag.trim(),
            configDir = configDir.trim(),
            defaultModels = initial?.defaultModels.orEmpty(),
            summary = initial?.summary.orEmpty(),
        )
        val nextList = buildList {
            var replaced = false
            existingList.forEach { item ->
                if (item.id == trimmedId) {
                    add(nextCfg)
                    replaced = true
                } else {
                    add(item)
                }
            }
            if (!replaced) add(nextCfg)
        }
        submitting = true
        scope.launch {
            val res = store.saveCustomHarnesses(nextList)
            submitting = false
            res.onSuccess {
                onSavedSuccess()
            }.onFailure { e ->
                err = errText(e, store.t("opFailed"))
            }
        }
    }

    ModalBottomSheet(
        onDismissRequest = { if (!submitting) onDismiss() },
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = p.page,
    ) {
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
                    .padding(horizontal = 16.dp),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(bottom = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t(if (isEdit) "customAcpEdit" else "customAcpAdd"),
                        color = p.text,
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(
                        onClick = onDismiss,
                        enabled = !submitting,
                    ) {
                        Text(
                            text = store.t("cancel"),
                            color = p.text2,
                            fontSize = PebbleFont.body,
                        )
                    }
                    Button(
                        onClick = ::submit,
                        enabled = !submitting,
                        colors = ButtonDefaults.buttonColors(
                            containerColor = p.accent,
                            contentColor = p.onAccent,
                        ),
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                    ) {
                        LoadingContent(loading = submitting, color = p.onAccent) {
                            Text(
                                text = store.t("save"),
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                    }
                }
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .verticalScroll(rememberScrollState())
                        .padding(bottom = 24.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    if (err.isNotEmpty()) {
                        StatusTextBanner(err, error = true)
                    }
                    SectionCard {
                        Column(
                            modifier = Modifier.padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            OutlinedTextField(
                                value = id,
                                onValueChange = { id = it },
                                enabled = !isEdit && !submitting,
                                label = { Text(store.t("customAcpIdLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("customAcpIdPlaceholder"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = label,
                                onValueChange = { label = it },
                                enabled = !submitting,
                                label = { Text(store.t("customAcpLabelLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("customAcpLabelPlaceholder"), fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                textStyle = TextStyle(fontSize = PebbleFont.body),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = command,
                                onValueChange = { command = it },
                                enabled = !submitting,
                                label = { Text(store.t("customAcpCommandLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("customAcpCommandPlaceholder"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = argsText,
                                onValueChange = { argsText = it },
                                enabled = !submitting,
                                label = { Text(store.t("customAcpArgsLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("customAcpArgsPlaceholder"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = envText,
                                onValueChange = { envText = it },
                                enabled = !submitting,
                                label = { Text(store.t("customAcpEnvLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("customAcpEnvPlaceholder"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                minLines = 2,
                                maxLines = 5,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = configDirFlag,
                                onValueChange = { configDirFlag = it },
                                enabled = !submitting,
                                label = { Text(store.t("customAcpConfigDirFlagLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("customAcpConfigDirFlagPlaceholder"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = configDir,
                                onValueChange = { configDir = it },
                                enabled = !submitting,
                                label = { Text(store.t("customAcpConfigDirLabel"), fontSize = PebbleFont.caption) },
                                placeholder = { Text(store.t("customAcpConfigDirPlaceholder"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                                singleLine = true,
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = PebbleDimens.rowShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                    }
                }
            }
        }
    }
}
